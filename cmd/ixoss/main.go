// Command ixoss serves images from a local directory, transcoding on demand
// through the Alibaba Cloud OSS `x-oss-process` grammar.
//
//	GET /photo.jpg
//	GET /photo.jpg?x-oss-process=image/format,avif
//	GET /photo.jpg?x-oss-process=image/info
//
// Configuration is environment-only; see README.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/cache"
	"github.com/vndroid/iXoSS/internal/httpserver"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/ossprocess"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/vips"
)

func main() {
	var showVersion bool
	flag.BoolVar(&showVersion, "version", false, "show version and exit")
	flag.BoolVar(&showVersion, "v", false, "show version and exit")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "unexpected argument: %q\n", flag.Arg(0))
		flag.Usage()
		os.Exit(2)
	}
	if showVersion {
		fmt.Print(versionInfo(colorEnabled(os.Stdout)))
		return
	}

	level, err := logLevel()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: level,
	})))
	if err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}

	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

// cacheLimits are the security.Config fields that decide whether a result may
// be served and how large it is.
type cacheLimits struct {
	MaxSrcResolution            int
	MaxAnimationFrames          int
	MaxAnimationFrameResolution int
	MaxResultDimension          int
	// MaxSrcBands is a constant, keyed so results made before it existed are
	// not served for sources it now refuses.
	MaxSrcBands int
}

// cacheVariant includes pipeline and encoder configuration so restarts cannot
// reuse output produced with different settings.
//
// Settings that cannot change the bytes of a successful result are cleared on
// this copy, so toggling them keeps existing cache entries; the defaults are
// all false, so default deployments keep their keys. Diagnostics never touch
// output. The TIFF limit only decides whether a file loads, and failures are
// not cached; SVG input is never processed. The PNG limit also caps how many
// text chunks are read (20 of more), which reaches the output only when
// metadata is kept, so it stays in the key then.
//
// The security limits are included because a cache hit is served before any of
// them is checked: without them, results made under looser limits outlive a
// tightened one, and a new IXOSS_MAX_RESULT_DIMENSION returns the old size.
// They are named one by one because security.Config also holds the signing
// keys, which must not reach the key and may be rotated without losing it.
func cacheVariant(pc processing.Config, vc vips.Config, sc security.Config) (string, error) {
	vc.LeakCheck, vc.CacheTrace = false, false
	vc.TiffUnlimited, vc.SvgUnlimited = false, false
	if pc.StripMetadata {
		vc.PngUnlimited = false
	}
	variant, err := json.Marshal(struct {
		Processing processing.Config
		Vips       vips.Config
		Limits     cacheLimits
	}{Processing: pc, Vips: vc, Limits: cacheLimits{
		MaxSrcResolution:            sc.MaxSrcResolution,
		MaxAnimationFrames:          sc.MaxAnimationFrames,
		MaxAnimationFrameResolution: sc.MaxAnimationFrameResolution,
		MaxResultDimension:          sc.MaxResultDimension,
		MaxSrcBands:                 security.MaxSrcBands,
	}})
	return string(variant), err
}

func run() error {
	root := env("IXOSS_ROOT", "")
	if root == "" {
		return errors.New("IXOSS_ROOT is required: the directory images are served from")
	}

	vc := vips.NewDefaultConfig()
	if _, err := vips.LoadConfigFromEnv(&vc); err != nil {
		return err
	}
	if err := vips.Init(&vc); err != nil {
		return err
	}
	// libvips is shut down only once every image request has returned:
	// vips_shutdown frees its global state, and a request still inside libvips
	// would touch freed memory as the process exits. Every other way out of run
	// is the process exiting too, and the OS reclaims what libvips holds.
	drained := false
	defer func() {
		if drained {
			vips.Shutdown()
		}
	}()

	// Init has just tried a real encode of every format, so this is the true
	// list, not the list of savers that happen to be compiled in. Worth a line
	// at startup: "avif is missing" is much easier to act on here than as a 400
	// from production, and the two builds that produce it — libheif without an
	// AV1 encoder, libvips without libjxl — look identical from the outside.
	slog.Info("encodable formats", "formats", formatNames(vips.SaveableTypes()))

	sc := security.NewDefaultConfig()
	if _, err := security.LoadConfigFromEnv(&sc); err != nil {
		return err
	}
	checker, err := security.New(&sc)
	if err != nil {
		return err
	}

	pc := processing.NewDefaultConfig()
	if _, err := processing.LoadConfigFromEnv(&pc); err != nil {
		return err
	}
	hc := httpserver.NewDefaultConfig()
	if _, err := auximageprovider.LoadWatermarkStaticConfigFromEnv(&hc.FixedWatermark); err != nil {
		return err
	}
	hc.AllowOriginalPassthrough = !pc.StripMetadata && !pc.StripColorProfile
	variant, err := cacheVariant(pc, vc, sc)
	if err != nil {
		return err
	}
	hc.CacheVariant = variant
	hc.Root = root
	var ev envReader
	hc.MaxWatermarkBytes = int64(ev.int("IXOSS_MAX_WATERMARK_BYTES", int(hc.MaxWatermarkBytes)))
	hc.WatermarkCacheBytes = int64(ev.int("IXOSS_WATERMARK_CACHE_BYTES", int(hc.WatermarkCacheBytes)))
	// Megapixels, to match IXOSS_MAX_SRC_RESOLUTION's units rather than sit
	// next to it meaning something else.
	hc.MaxWatermarkResolution = ev.int("IXOSS_MAX_WATERMARK_RESOLUTION",
		hc.MaxWatermarkResolution/1_000_000) * 1_000_000
	hc.CacheDir = env("IXOSS_CACHE_DIR", "")
	admin, err := loadAdminConfig(hc.CacheDir)
	if err != nil {
		return err
	}
	hc.StylesFile = env("IXOSS_STYLES", "")
	hc.PassthroughNonImages = ev.bool("IXOSS_PASSTHROUGH_NON_IMAGES", false)
	hc.Concurrency = ev.int("IXOSS_CONCURRENCY", runtime.GOMAXPROCS(0))
	hc.MaxQueue = ev.int("IXOSS_MAX_QUEUE", hc.MaxQueue)
	hc.AccessLog = ev.bool("IXOSS_ACCESS_LOG", hc.AccessLog)
	hc.Version, hc.Revision = Version, buildRevision()
	hc.MaxSourceBytes = int64(ev.int("IXOSS_MAX_SOURCE_BYTES", int(hc.MaxSourceBytes)))
	hc.ProcessTimeout = time.Duration(ev.int("IXOSS_PROCESS_TIMEOUT_MS", int(hc.ProcessTimeout/time.Millisecond))) * time.Millisecond
	hc.CacheControl = env("IXOSS_CACHE_CONTROL", hc.CacheControl)
	hc.CORSOrigins = env("IXOSS_CORS_ORIGINS", "")
	hc.SourceArchive = env("IXOSS_SOURCE_ARCHIVE", "")
	hc.SourceURL = env("IXOSS_SOURCE_URL", "")
	hc.Verifier = checker
	hc.HeaderChecker = checker
	hc.Evict = cache.EvictConfig{
		MaxBytes: int64(ev.int("IXOSS_CACHE_MAX_BYTES", int(cache.DefaultMaxBytes))),
		MaxAge:   time.Duration(ev.int("IXOSS_CACHE_MAX_AGE_HOURS", 0)) * time.Hour,
		Interval: time.Duration(ev.int("IXOSS_CACHE_EVICT_INTERVAL_MIN", 10)) * time.Minute,
	}
	maxConns := ev.int("IXOSS_MAX_CONNECTIONS", httpserver.DefaultMaxConnections)
	if err := ev.err(); err != nil {
		return err
	}
	if maxConns < 0 {
		return fmt.Errorf("IXOSS_MAX_CONNECTIONS must be 0 (unlimited) or positive, got %d", maxConns)
	}

	if hc.CacheDir == "" {
		slog.Warn("IXOSS_CACHE_DIR is unset: every request re-encodes its image. " +
			"One AVIF encode of a 2400x1350 frame costs roughly 150ms of CPU.")
	} else if hc.Evict.MaxBytes <= 0 && hc.Evict.MaxAge <= 0 {
		slog.Warn("IXOSS_CACHE_MAX_BYTES and IXOSS_CACHE_MAX_AGE_HOURS are unset: " +
			"nothing is ever evicted, so the cache grows until the disk is full.")
	}

	if !checker.SignatureEnabled() {
		slog.Warn("IXOSS_KEY / IXOSS_SALT are unset: requests are not signed, " +
			"so anyone who can reach this port can ask for any transform of any object under IXOSS_ROOT.")
	}

	srv, err := httpserver.New(hc, func(wm auximageprovider.Provider) (*processing.Processor, error) {
		return processing.New(&pc, checker, wm)
	})
	if err != nil {
		return err
	}
	defer srv.Close()

	addr := ev.str("IXOSS_BIND", ":8080")
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Metrics get a listener of their own, so that publishing the image port
	// never publishes them with it.
	metricsAddr := env("IXOSS_METRICS_BIND", "")
	var metricsSrv *http.Server
	if metricsAddr != "" {
		metricsSrv = &http.Server{
			Addr:              metricsAddr,
			Handler:           srv.MetricsHandler(),
			ReadHeaderTimeout: 10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	errCh := make(chan error, 3)
	var adminSrv *http.Server
	if admin.addr != "" {
		adminSrv = &http.Server{
			Addr:              admin.addr,
			Handler:           srv.AdminHandler(admin.digest),
			ReadHeaderTimeout: 5 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       30 * time.Second,
			MaxHeaderBytes:    8 << 10,
		}
		go func() {
			slog.Info("serving admin API", "addr", admin.addr)
			if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("admin listener: %w", err)
			}
		}()
	}
	if metricsSrv != nil {
		go func() {
			slog.Info("serving metrics", "addr", metricsAddr, "path", httpserver.MetricsPath)
			if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("metrics listener: %w", err)
			}
		}()
	}
	go func() {
		slog.Info("listening",
			"addr", addr,
			"source", srv.SourceDescription(),
			"cache", orNone(hc.CacheDir),
			"concurrency", hc.Concurrency,
			"max_connections", maxConns)
		if err := httpSrv.Serve(httpserver.LimitListener(ln, maxConns)); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		return err
	case <-srv.Stuck():
		// The watchdog has logged what is stuck. Nothing that needs libvips can
		// finish, so the rest get only a moment, and the exit status is an error
		// so that a restart policy brings up a new process. drained stays false
		// whatever the stop reports: the stuck work is still inside libvips.
		ctx, cancel := context.WithTimeout(context.Background(), stuckGrace)
		defer cancel()
		_, _ = stopServers(ctx, httpSrv, adminSrv, metricsSrv)
		return errStuck
	case <-stop:
		grace := shutdownGrace(hc.ProcessTimeout)
		slog.Info("shutting down", "grace", grace)
		ctx, cancel := context.WithTimeout(context.Background(), grace)
		defer cancel()
		var err error
		drained, err = stopServers(ctx, httpSrv, adminSrv, metricsSrv)
		if errors.Is(err, context.DeadlineExceeded) {
			// The stop was asked for and has happened; requests still running are
			// cut off. That is worth a warning, not a fatal exit status.
			slog.Warn("shutdown grace ended with requests still running", "grace", grace)
			return nil
		}
		return err
	}
}

// stopServers shuts the listeners down within ctx: admin first, then images,
// and metrics last, so the drain can still be scraped. drained reports whether
// every image request returned in time, which is when nothing is left inside
// libvips. admin and metrics may be nil.
func stopServers(ctx context.Context, image, admin, metrics *http.Server) (drained bool, err error) {
	if admin != nil {
		err = admin.Shutdown(ctx)
	}
	imageErr := image.Shutdown(ctx)
	err = errors.Join(err, imageErr)
	if metrics != nil {
		err = errors.Join(err, metrics.Shutdown(ctx))
	}
	return imageErr == nil, err
}

// stuckGrace is how long a stop forced by stuck libvips work waits for the
// requests that need no processing slot.
const stuckGrace = 5 * time.Second

var errStuck = errors.New("libvips is stuck: exiting so the process can be restarted")

// shutdownGrace is how long a stop waits for requests in flight: the longest
// a transform may run, plus time to send its result. A grace shorter than the
// processing timeout cut off work the timeout still allowed.
func shutdownGrace(processTimeout time.Duration) time.Duration {
	const minGrace, send = 15 * time.Second, 5 * time.Second
	return max(minGrace, processTimeout+send)
}

// formatNames spells a list of types the way a request would, so what the log
// prints is what a caller would put after `format,`.
func formatNames(types []imagetype.Type) []string {
	out := make([]string, len(types))
	for i, t := range types {
		out[i] = ossprocess.OSSFormatName(t)
	}
	return out
}

func env(name, def string) string {
	if v, ok := os.LookupEnv(name); ok {
		return v
	}
	return def
}

// envReader reads the numbers and switches main parses itself, with the rule
// internal/env applies to the rest: an empty value means unset, and a value
// that does not parse is an error. Every error is kept, so one failed start
// names every bad variable, and none of them runs with its default instead:
// IXOSS_CACHE_MAX_BYTES=10G quietly becoming 1 GiB is the failure this stops.
type envReader struct{ errs []error }

func (e *envReader) lookup(name string) (string, bool) {
	v, ok := os.LookupEnv(name)
	return v, ok && strings.TrimSpace(v) != ""
}

func (e *envReader) int(name string, def int) int {
	v, ok := e.lookup(name)
	if !ok {
		return def
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: expected an integer, got %q", name, v))
		return def
	}
	return i
}

func (e *envReader) bool(name string, def bool) bool {
	v, ok := e.lookup(name)
	if !ok {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		e.errs = append(e.errs, fmt.Errorf("%s: expected a boolean, got %q", name, v))
		return def
	}
	return b
}

// str reads a string with a default of its own, which an empty value keeps,
// as it does for a number: IXOSS_BIND= used to listen on whatever port the
// system picked. Strings whose empty value means none, such as IXOSS_CACHE_DIR,
// are read with env instead.
func (e *envReader) str(name, def string) string {
	if v, ok := e.lookup(name); ok {
		return v
	}
	return def
}

func (e *envReader) err() error { return errors.Join(e.errs...) }

// logLevel reads IXOSS_LOG_LEVEL, in any case. An unknown level is an error
// rather than info, which is what a misspelt "debug" used to give silently.
func logLevel() (slog.Level, error) {
	v, _ := os.LookupEnv("IXOSS_LOG_LEVEL")
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("IXOSS_LOG_LEVEL: expected debug, info, warn or error, got %q", v)
	}
}

func orNone(s string) string {
	if s == "" {
		return "(disabled)"
	}
	return s
}
