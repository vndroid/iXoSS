// Package httpserver wires the OSS grammar, the source, the cache and the
// ported imgproxy pipeline into an HTTP handler.
//
// Request shape:
//
//	GET /path/to/image.jpg                              -> the source, untouched
//	GET /path/to/image.jpg?x-oss-process=image/format,avif
//	GET /path/to/image.jpg?x-oss-process=image/info     -> JSON
//
// Source images and watermarks are read from the configured root directory.
package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/cache"
	"github.com/vndroid/iXoSS/internal/decode"
	"github.com/vndroid/iXoSS/internal/imagedata"
	"github.com/vndroid/iXoSS/internal/imageinfo"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/options/keys"
	"github.com/vndroid/iXoSS/internal/ossprocess"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
	"github.com/vndroid/iXoSS/internal/singleflight"
	"github.com/vndroid/iXoSS/internal/source"
	"github.com/vndroid/iXoSS/internal/vips"
	"github.com/vndroid/iXoSS/internal/vips/color"
	"github.com/vndroid/iXoSS/internal/watermark"
)

// The info handler asks the source for exactly imageinfo's header window, so
// the source's buffer has to be able to hold it. Both are 64 KiB; this fails
// the build rather than the request if one of them ever moves.
const _ = uint(source.HeaderWindow - imageinfo.HeaderBytes)

// Config holds the knobs the HTTP layer itself needs. Image-processing config
// lives in processing.Config / vips.Config.
type Config struct {
	// AllowOriginalPassthrough requires both metadata/profile stripping disabled.
	AllowOriginalPassthrough bool
	// CacheVariant identifies processing settings that affect output.
	CacheVariant string
	// Root is the directory images are served from. Required.
	Root string

	// CacheDir stores transcoded results. Empty disables caching, which is only
	// sensible for testing — see the package comment in internal/cache.
	CacheDir string
	// PassthroughNonImages allows the original-object endpoint to serve bytes
	// that are not a registered image format. Disabled by default.
	PassthroughNonImages bool
	// StylesFile is a JSON object mapping style names to image processing chains.
	// It is loaded and validated once at startup; changes require a restart.
	StylesFile string
	// MaxSourceBytes rejects source objects larger than this.
	MaxSourceBytes int64

	// MaxWatermarkBytes rejects a watermark file larger than this.
	// Separate from MaxSourceBytes because a watermark is a decoration
	// composited onto an image, not the image, and giving it the source's
	// budget is what made 64 cached watermarks worth 6.25 GiB.
	MaxWatermarkBytes int64
	// MaxWatermarkResolution rejects a watermark of more pixels than this,
	// counted as width x height x frames and checked from the header before
	// anything is decoded. This is the bound that protects the process: bytes
	// and pixels are only loosely related, and a 440 KB PNG that decodes to
	// 144 MP cost a measured 444 MB of RSS for one request.
	MaxWatermarkResolution int
	// WatermarkCacheBytes bounds every retained watermark added together.
	WatermarkCacheBytes int64
	// FixedWatermark supplies a startup-loaded default for transformed images.
	FixedWatermark auximageprovider.StaticConfig
	// Concurrency caps simultaneous image processing. Zero means GOMAXPROCS.
	Concurrency int
	// AccessLog writes one log line per request.
	AccessLog bool
	// Version and Revision identify the build in the metrics.
	Version, Revision string
	// MaxQueue caps requests waiting for a processing slot; more are answered
	// 503. Zero or less leaves the queue unbounded.
	MaxQueue int
	// ProcessTimeout bounds one transcode, not counting the local file read.
	ProcessTimeout time.Duration
	// CacheControl is sent with successful image responses. Empty sends none.
	CacheControl string
	// CORSOrigins is a comma-separated list of browser origins, or * for public reads.
	CORSOrigins string
	// SourceArchive is a trusted, operator-provided archive of this build's source.
	// When set, SourceArchivePath serves it without an image-request signature.
	SourceArchive string
	// SourceURL offers corresponding source externally when no archive is supplied.
	SourceURL string
	// Evict sets the write budget and optional sweep interval.
	Evict cache.EvictConfig
	// Verifier checks request signatures. Nil, or one that reports signing is
	// unconfigured, serves every request unsigned.
	Verifier SignatureVerifier
	// HeaderChecker applies the size limits where the server measures an image
	// outside the processor: average hue and original-byte shortcuts.
	HeaderChecker HeaderChecker
}

// HeaderChecker is the subset of the processing security policy the server
// applies itself. *security.Checker implements it.
type HeaderChecker interface {
	CheckDimensions(*options.Options, int, int, int) error
	MaxResultDimension(*options.Options) int
}

// SignatureVerifier checks that a request was issued by someone holding the
// shared key. *security.Checker implements it.
type SignatureVerifier interface {
	// SignatureEnabled reports whether a key and salt are configured. When it is
	// false the server does not ask for a signature at all.
	SignatureEnabled() bool
	// VerifySignature returns nil if signature is valid for message.
	VerifySignature(ctx context.Context, signature, message string) error
}

// SignatureQueryKey is the query parameter carrying a request's signature.
//
// imgproxy signs in the path, because its path *is* the request: options and
// source URL are both segments of it. iXoSS's path is the object key and
// nothing else, so a signature segment would have to be spliced in front of a
// real filename. A query parameter leaves the key alone.
const SignatureQueryKey = "x-ixoss-signature"

// NewDefaultConfig returns usable defaults.
func NewDefaultConfig() Config {
	return Config{
		AccessLog:      true,
		MaxQueue:       DefaultMaxQueue,
		MaxSourceBytes: 100 << 20,
		ProcessTimeout: 20 * time.Second,
		CacheControl:   "public, max-age=300",
		Evict:          cache.EvictConfig{MaxBytes: cache.DefaultMaxBytes, Interval: 10 * time.Minute},

		MaxWatermarkBytes:      watermark.DefaultMaxBytes,
		MaxWatermarkResolution: watermark.DefaultMaxResolution,
		WatermarkCacheBytes:    watermark.DefaultCacheBytes,
	}
}

// Server is the HTTP handler.
type Server struct {
	cfg    Config
	src    source.Source
	cache  *cache.Disk
	proc   *processing.Processor
	styles map[string]string
	cors   corsPolicy

	// sem bounds concurrent encodes. libvips is happy to use every core for one
	// image; letting N requests each do that turns a small box into a queue with
	// extra steps.
	sem     chan struct{}
	queued  atomic.Int64 // requests waiting for sem
	holdMu  sync.Mutex
	holds   map[*hold]struct{} // slots in use
	metrics metrics
	flight  singleflight.Group

	// watermarks is handed to the processor at construction time; it reads the
	// requested object key out of each request's options.
	watermarks           *watermark.Provider
	fixedWatermarkDigest string

	// verifier is nil unless a key and salt are configured, so the check costs
	// one nil comparison on the unsigned deployment.
	verifier SignatureVerifier

	stop chan struct{}

	// stuck is closed, once, when the watchdog finds libvips no longer giving
	// back what it was handed; stuckReason then says what it found.
	stuck       chan struct{}
	stuckOnce   sync.Once
	stuckReason atomic.Pointer[string]
}

// New builds a Server.
//
// newProcessor is called with the watermark provider once the source is open,
// because the provider needs the source: an OSS watermark names an object key,
// and that key is fetched exactly the way the image being served is — through
// the same traversal and symlink checks on disk.
func New(cfg Config, newProcessor func(auximageprovider.Provider) (*processing.Processor, error)) (*Server, error) {
	if err := validateSourceOffer(cfg); err != nil {
		return nil, err
	}
	cors, err := parseCORSOrigins(cfg.CORSOrigins)
	if err != nil {
		return nil, err
	}
	// A policy of only spaces is as empty as none.
	cfg.CacheControl = strings.TrimSpace(cfg.CacheControl)
	stop := make(chan struct{})
	styles, err := loadStyles(cfg.StylesFile)
	if err != nil {
		return nil, err
	}

	src, err := source.NewLocal(cfg.Root)
	if err != nil {
		return nil, err
	}

	owned := false
	defer func() {
		if !owned {
			src.Close()
		}
	}()
	watermarks := watermark.New(src, watermark.Config{
		MaxBytes:      cfg.MaxWatermarkBytes,
		MaxResolution: cfg.MaxWatermarkResolution,
		CacheBytes:    cfg.WatermarkCacheBytes,
		Timeout:       cfg.ProcessTimeout,
	})
	fixedDigest, err := watermarks.LoadFixed(cfg.FixedWatermark)
	if err != nil {
		return nil, fmt.Errorf("load fixed watermark: %w", err)
	}
	proc, err := newProcessor(watermarks)
	if err != nil {
		watermarks.Close()
		return nil, err
	}

	var c *cache.Disk
	if cfg.CacheDir != "" {
		if c, err = cache.NewBoundedDisk(cfg.CacheDir, cfg.Evict.MaxBytes); err != nil {
			watermarks.Close()
			return nil, err
		}
		c.StartEvictor(cfg.Evict, stop)
		c.StartReclaimer(stop)
	}

	n := cfg.Concurrency
	if n <= 0 {
		n = 1
	}

	var verifier SignatureVerifier
	if cfg.Verifier != nil && cfg.Verifier.SignatureEnabled() {
		verifier = cfg.Verifier
	}

	owned = true
	s := &Server{
		cfg:                  cfg,
		src:                  src,
		cache:                c,
		proc:                 proc,
		styles:               styles,
		cors:                 cors,
		sem:                  make(chan struct{}, n),
		watermarks:           watermarks,
		fixedWatermarkDigest: fixedDigest,
		verifier:             verifier,
		stop:                 stop,
		stuck:                make(chan struct{}),
	}
	s.startWatchdog(stop)
	return s, nil
}

// SourceDescription names where objects come from, for the startup log.
func (s *Server) SourceDescription() string { return s.src.Describe() }

// Close stops the cache evictor and releases cached watermarks and the
// source root.
func (s *Server) Close() error {
	close(s.stop)
	return errors.Join(s.watermarks.Close(), s.src.Close())
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.setSourceOffer(w)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	normalizedPath := collapseSlashes(r.URL.Path)
	sourceArchive := s.cfg.SourceArchive != "" && normalizedPath == SourceArchivePath
	if !isProbe(normalizedPath) && !sourceArchive && s.handleCORS(w, r) {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		s.fail(w, r, http.StatusMethodNotAllowed, "MethodNotAllowed", "only GET and HEAD are supported")
		return
	}

	// Probes are exempt from signing: they reveal nothing about the objects
	// being served, and a load balancer has no key.
	query, err := filterQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", "invalid URL query: "+err.Error())
		return
	}
	if sourceArchive {
		s.serveSourceArchive(w, r)
		return
	}
	if !isProbe(normalizedPath) {
		if err := s.verifySignature(r); err != nil {
			s.failSignature(w, r, err)
			return
		}
	}
	var chain *ossprocess.Chain
	var effective string
	if !isProbe(normalizedPath) {
		raw := r.URL.Query().Get(ossprocess.QueryKey)
		// Signatures cover the public alias, not the configured expansion. Keep the
		// effective chain separate so a style edit changes the cache key on restart.
		effective, err = expandStyle(raw, s.styles)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "InvalidArgument", err.Error())
			return
		}
		chain, err = ossprocess.Parse(effective)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, "InvalidArgument", err.Error())
			return
		}
		if err := chain.Validate(); err != nil {
			s.fail(w, r, http.StatusBadRequest, "InvalidArgument", err.Error())
			return
		}
	}
	if normalizedPath != r.URL.Path {
		// Escape the path, but retain validated query fragments verbatim. The
		// origin-relative Location cannot redirect to a different host.
		target := &url.URL{Path: normalizedPath, RawQuery: query}
		w.Header().Set("Location", target.RequestURI())
		w.WriteHeader(http.StatusPermanentRedirect)
		return
	}
	switch normalizedPath {
	case healthPath:
		s.health(w)
		return
	case readyPath:
		s.ready(w)
		return
	}

	switch {
	case chain.IsInfo():
		s.serveInfo(w, r)
	case chain.IsAverageHue():
		s.serveAverageHue(w, r)
	case chain.IsEmpty():
		s.serveOriginal(w, r)
	default:
		s.serveProcessed(w, r, chain, effective)
	}
}

// filterQuery validates query syntax while preserving all raw parameters.
// Unknown parameters do not affect processing, signing or cache identity.
func filterQuery(raw string) (string, error) {
	for i := range len(raw) {
		c := raw[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			strings.ContainsRune("-._~!$&'()*+,;=:@/?%", rune(c))) {
			return "", fmt.Errorf("invalid query character")
		}
	}
	values, err := url.ParseQuery(raw)
	if err != nil {
		return "", err
	}
	// The server and the signature read the first value. A proxy or CDN that
	// keys on the last one would cache a different result under the same URL.
	for _, key := range []string{ossprocess.QueryKey, SignatureQueryKey} {
		if len(values[key]) > 1 {
			return "", fmt.Errorf("repeated %s parameter", key)
		}
	}
	return raw, nil
}

// collapseSlashes preserves all path segments, including dots and a trailing
// slash, while reducing each run of slashes to a single separator.
func collapseSlashes(path string) string {
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	return path
}

// ----------------------------------------------------------------- signature

// SignedMessage encodes the decoded path and processing chain for v2 HMACs.
// Lengths count UTF-8 bytes. The version prefix separates this encoding from
// the original concatenation scheme.
func SignedMessage(path, chain string) string {
	path = collapseSlashes(path)
	return "/ixoss-signature-v2\x00" + strconv.Itoa(len(path)) + ":" + path +
		strconv.Itoa(len(chain)) + ":" + chain
}

// verifySignature checks the request's x-ixoss-signature parameter.
//
// It is a no-op until IXOSS_KEY and IXOSS_SALT are both set: New leaves
// s.verifier nil otherwise, so an unsigned deployment behaves exactly as it did
// before signing existed.
func (s *Server) verifySignature(r *http.Request) error {
	if s.verifier == nil {
		return nil
	}

	q := r.URL.Query()
	msg := SignedMessage(r.URL.Path, q.Get(ossprocess.QueryKey))

	return s.verifier.VerifySignature(r.Context(), q.Get(SignatureQueryKey), msg)
}

// failSignature answers a rejected signature.
//
// The body says only "Forbidden". Which of "no signature", "wrong key" and
// "signature for a different path" it was is information a prober would use to
// work out what iXoSS signs, and the operator gets the real reason in the log.
func (s *Server) failSignature(w http.ResponseWriter, r *http.Request, err error) {
	slog.Debug("signature rejected", "path", r.URL.Path, "error", err)

	status := http.StatusForbidden
	var coded interface{ StatusCode() int }
	if errors.As(err, &coded) {
		status = coded.StatusCode()
	}

	s.fail(w, r, status, "AccessDenied", "Forbidden")
}

// ------------------------------------------------------------------ original

// originalSniffBytes uses the detector's full window so an SVG with a long
// preamble is not mistaken for a non-image in strict mode.
const originalSniffBytes = 32 << 10

func (s *Server) serveOriginal(w http.ResponseWriter, r *http.Request) {
	// Opening a file is cheap; Peek below reads only the format detection window.
	obj, err := s.src.Open(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	defer obj.Close()

	// Detect the format from the bytes. Peek preserves them for the copy below.
	b, perr := obj.Peek(originalSniffBytes)
	if perr != nil {
		s.failSource(w, r, perr)
		return
	}
	mime := "application/octet-stream"
	if t, terr := imagetype.Detect(bytes.NewReader(b), "", ""); terr == nil {
		mime = t.Mime()
	} else if !s.cfg.PassthroughNonImages {
		s.fail(w, r, http.StatusUnsupportedMediaType, "InvalidArgument", "source is not a supported image")
		return
	}
	s.writeOriginal(w, r, obj, mime)
}

// writeOriginal shares headers and conditional requests between the original
// endpoint and resize/format requests that can transmit the source unchanged.
func (s *Server) writeOriginal(w http.ResponseWriter, r *http.Request, obj *source.Object, mime string) {
	w.Header().Set("X-IXoSS-Cache", "BYPASS")
	w.Header().Set("Content-Type", mime)
	s.setCachePolicy(w)
	// File identity is a weak validator. ServeContent uses strong comparison for If-Range.
	w.Header().Set("ETag", `W/"`+s.cacheKey(&obj.Info, "original").Hash()+`"`)
	tags := r.Header.Values("If-None-Match")
	rangeHeader := r.Header.Get("Range")
	unit, ranges, hasUnit := strings.Cut(rangeHeader, "=")
	if r.Method == http.MethodHead || hasUnit && !strings.EqualFold(unit, "bytes") {
		rangeHeader = ""
	} else if hasUnit {
		rangeHeader = "bytes=" + ranges
	}
	if rangeHeader != r.Header.Get("Range") || len(tags) > 1 {
		r = r.Clone(r.Context())
		// Range applies only to GET and unsupported units are ignored.
		if rangeHeader == "" {
			r.Header.Del("Range")
		} else {
			r.Header.Set("Range", rangeHeader)
		}
		// Combine list fields for ServeContent.
		if len(tags) > 1 {
			r.Header.Set("If-None-Match", strings.Join(tags, ","))
		}
	}
	modTime := time.Unix(0, obj.ModTime)
	if modTime.After(time.Now()) {
		// Avoid advertising a future modification date for a clock-skewed file.
		modTime = time.Time{}
	}
	response := &originalResponse{ResponseWriter: w, server: s, request: r}
	http.ServeContent(response, r, "", modTime, obj.Section())
}

// originalResponse keeps the service's JSON error and cache policy for failed
// preconditions and invalid ranges. ServeContent supplies Content-Range on 416.
type originalResponse struct {
	http.ResponseWriter
	server  *Server
	request *http.Request
	failed  bool
}

func (w *originalResponse) WriteHeader(status int) {
	var code, message string
	switch status {
	case http.StatusRequestedRangeNotSatisfiable:
		code, message = "InvalidRange", "requested range is not satisfiable"
	case http.StatusPreconditionFailed:
		code, message = "PreconditionFailed", "request precondition failed"
	default:
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.failed = true
	w.Header().Del("Last-Modified")
	w.Header().Del("X-IXoSS-Cache")
	w.server.fail(w.ResponseWriter, w.request, status, code, message)
}

func (w *originalResponse) Write(p []byte) (int, error) {
	if w.failed {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

// --------------------------------------------------------------- average-hue

// serveAverageHue answers `x-oss-process=image/average-hue` with the image's
// mean colour as `0xRRGGBB` in plain text — OSS returns it bare, not wrapped in
// JSON the way info is.
//
// Unlike info this needs the pixels, so it takes a concurrency slot and decodes
// the image. That is one decode, no resize and no encode, but a decode is most
// of what a transform costs, and pages ask for the colour of every image they
// show as a placeholder. So the answer is cached and concurrent requests for it
// coalesce, the way a transform's are: the body is eight bytes, and the decode
// behind it is not.
func (s *Server) serveAverageHue(w http.ResponseWriter, r *http.Request) {
	// The decode reads the whole object into memory, so this endpoint is
	// bounded by the same limit as a transform. It used to have no bound at all,
	// which made it the cheapest way to ask the process to allocate 2 GB.
	info, err := s.src.Stat(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	if overLimit(info.Size, s.cfg.MaxSourceBytes) {
		s.failTooLarge(w, r, errSourceTooLarge{size: info.Size, limit: s.cfg.MaxSourceBytes})
		return
	}

	// The variant carries the source limits: a colour cached under looser ones
	// must not outlive a tightened limit that would now refuse the source.
	key := s.cacheKey(info, "average-hue-v1\x00"+s.cfg.CacheVariant)
	flightKey := key.Hash()
	var generation cache.Generation
	if s.cache != nil {
		generation = s.cache.Snapshot()
		flightKey = generation.FlightKey(flightKey)
		if e, err := generation.Get(key); err == nil {
			defer e.Close()
			s.writeImage(w, r, e, e.Size, hueMime, "HIT")
			return
		} else if !errors.Is(err, cache.ErrMiss) {
			slog.Warn("cache read failed", "error", err)
		}
	}

	res, err, shared := s.flight.DoContext(r.Context(), flightKey, func(ctx context.Context) (any, error) {
		return s.hue(ctx, r.URL.Path)
	})
	if err != nil {
		s.failHue(w, r, err)
		return
	}
	out := res.(*processed)
	status := "MISS"
	if shared {
		status = "COALESCED"
	}
	if s.cache != nil && !shared {
		// A symlink may have changed between Stat and Open.
		key = s.cacheKey(&out.sourceInfo, key.Chain)
		if err := generation.Put(key, out.data); err != nil {
			s.metrics.cacheWriteErrors.Add(1)
			slog.Warn("cache write failed", "error", err)
		}
	}
	s.writeImageBytes(w, r, out.data, out.mime, status)
}

const hueMime = "text/plain; charset=utf-8"

// errUnreadableImage marks a source that was read but could not be decoded,
// or that a limit refused once decoded, apart from a source that could not be
// read at all.
var errUnreadableImage = errors.New("the image could not be read")

// hue reads and decodes the source while holding a processing slot. It runs on
// the flight's context, so it stops only when every request waiting for it has
// gone.
func (s *Server) hue(ctx context.Context, urlPath string) (_ *processed, err error) {
	ctx, cancel := s.processingContext(ctx)
	defer cancel()
	h, err := s.acquire(ctx, "average-hue "+urlPath)
	if err != nil {
		return nil, err
	}
	defer s.release(h)

	obj, err := s.openSource(ctx, urlPath)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer obj.Close()
	defer func() { err = changedInstead(obj, err) }()
	data, err := newFileData(obj.Section(), obj.Size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnreadableImage, err)
	}
	defer data.Close()

	hue, err := s.averageHue(ctx, data)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", errUnreadableImage, err)
	}
	if err := sourceUnchanged(obj); err != nil {
		return nil, err
	}
	body := fmt.Sprintf("0x%02x%02x%02x", hue.R, hue.G, hue.B)
	return &processed{sourceInfo: obj.Info, data: []byte(body), mime: hueMime}, nil
}

// failHue answers a failed average-hue: 503 without a slot, 504 or 503 when
// time or the clients ran out, 422 for an image that could not be decoded, and
// otherwise whatever reading the source failed with.
func (s *Server) failHue(w http.ResponseWriter, r *http.Request, err error) {
	var panicErr singleflight.PanicError
	switch {
	case errors.As(err, &panicErr),
		errors.Is(err, errBusy),
		errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):
		s.failProcess(w, r, err)
	case errors.Is(err, errSourceChanged):
		s.failSourceChanged(w, r)
	case errors.Is(err, errUnreadableImage):
		s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", errUnreadableImage.Error())
	default:
		s.failFetch(w, r, err)
	}
}

// averageHue decodes one frame and returns its mean colour. The caller holds a
// processing slot.
func (s *Server) averageHue(ctx context.Context, data imagedata.ImageData) (color.RGB, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer vips.Cleanup()

	img := new(vips.Image)
	defer img.Clear()

	// One frame is enough: an animation's mean colour is not worth decoding
	// every frame for, and OSS reports a single value too.
	if err := decode.LoadFrame(ctx, img, data, s.checkHueDimensions); err != nil {
		return color.RGB{}, err
	}

	return img.AverageHue(ctx)
}

// maxResultDimension is the most pixels a side of a result may have, or 0.
func (s *Server) maxResultDimension() int {
	if s.cfg.HeaderChecker == nil {
		return 0
	}
	return s.cfg.HeaderChecker.MaxResultDimension(options.New())
}

func (s *Server) checkHueDimensions(width, height int) error {
	if s.cfg.HeaderChecker != nil {
		return s.cfg.HeaderChecker.CheckDimensions(options.New(), width, height, 1)
	}
	if height <= 0 || width <= 0 || width > security.DefaultMaxSrcResolution/height {
		return errors.New("source image resolution is too large")
	}
	return nil
}

// ---------------------------------------------------------------------- info

func (s *Server) serveInfo(w http.ResponseWriter, r *http.Request) {
	obj, err := s.src.Open(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	defer obj.Close()

	head, herr := obj.Peek(imageinfo.HeaderBytes)
	if herr != nil {
		s.failInfo(w, r, obj, errUnreadableImage)
		return
	}

	info, err := imageinfo.Read(bytes.NewReader(head), obj.Size)
	if info == nil {
		s.failInfo(w, r, obj, errUnreadableImage)
		return
	}

	// imageinfo parses JPEG, PNG, GIF and WebP headers directly, which is the
	// cheap path and answers most requests outright. Three things send a request
	// to libvips instead, and they are three different situations:
	//
	//   - a container imageinfo has no walk for (AVIF, HEIC, JXL, TIFF, BMP);
	//   - a JPEG whose SOF sits past the 64 KiB window, which a big EXIF
	//     thumbnail or a segmented ICC profile is enough to cause;
	//   - an animated WebP, or a GIF whose blocks outrun the window, where the
	//     geometry is known but the frame count is only a floor.
	//
	// The first two have no answer without libvips. The third has a usable one
	// already, so where the file itself rules the fallback out, as one over
	// MaxSourceBytes does, the floor is still served. A server too busy to run
	// it answers 503 like any other request.
	//
	// Note what is *not* on that list: a missing Exif map. It is tempting to add
	// it — that is where AVIF's EXIF comes from — but "this image has no EXIF" is
	// indistinguishable from "EXIF has not been looked for yet", and a JPEG
	// without EXIF is the single most common request there is. Sending those to
	// libvips reads every one of them off disk in full: measured at +80 MB of RSS
	// across five info requests for one 40 MB JPEG that the header walk had
	// already answered from its first 64 KiB. So EXIF is only ever filled in on a
	// trip that was happening anyway, inside infoViaVips.
	var unsupported imageinfo.ErrUnsupportedContainer
	needsGeometry := errors.As(err, &unsupported) || errors.Is(err, imageinfo.ErrHeaderTooShort)

	if needsGeometry || !info.FrameCountKnown {
		refined, rerr := s.infoViaVips(r.Context(), r.URL.Path, obj, info)
		switch {
		case rerr == nil:
			info, err = refined, nil
		case errors.Is(rerr, errBusy), errors.Is(rerr, context.DeadlineExceeded), errors.Is(rerr, context.Canceled):
			// The next try may well succeed, and a floor sent now would be
			// cached as the answer.
			s.failProcess(w, r, rerr)
			return
		case needsGeometry:
			// Nothing else was going to supply the dimensions.
			err = rerr
		default:
			// Keep what the header walk found and drop the refinement.
			slog.Debug("info refinement failed", "path", r.URL.Path, "error", rerr)
			err = nil
		}
	}
	if err == nil {
		err = sourceUnchanged(obj)
	}
	if err != nil {
		s.failInfo(w, r, obj, err)
		return
	}

	body, err := json.Marshal(info)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "InternalError", "encoding failed")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	s.setCachePolicy(w)
	if notModified(w, r, contentETag(body)) {
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}

// failInfo answers an info request whose source could not be described.
func (s *Server) failInfo(w http.ResponseWriter, r *http.Request, obj *source.Object, err error) {
	err = changedInstead(obj, err)
	var big errSourceTooLarge
	switch {
	case errors.Is(err, errSourceChanged):
		s.failSourceChanged(w, r)
	case errors.As(err, &big):
		s.failTooLarge(w, r, big)
	default:
		s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", err.Error())
	}
}

// infoViaVips fills in whatever the header walk could not, and only that.
//
// Each field is taken from libvips on its own condition, because the three
// callers want different subsets and there is no reason to overwrite a value
// that was read from the container itself. `partial` already carries the two
// fields that are right regardless — file size, and the format from the magic
// bytes — so they are never touched here.
//
// libvips reads the open file in place, as much of it as its loader needs, so
// MaxSourceBytes bounds what is read rather than how large the file is. Only
// where the loader reads the whole file, as for WebP, GIF and JPEG XL, does the
// size decide, and then before anything is read.
func (s *Server) infoViaVips(ctx context.Context, urlPath string, obj *source.Object, partial *imageinfo.Info) (*imageinfo.Info, error) {
	limit := s.cfg.MaxSourceBytes

	var r io.ReaderAt = obj.Section()
	var budget *readBudget
	if limit > 0 {
		budget = &readBudget{r: r, limit: limit}
		r = budget
	}
	data, err := newFileData(r, obj.Size)
	if err != nil {
		if budget != nil && budget.exceeded() {
			return nil, errSourceTooLarge{size: -1, limit: limit}
		}
		return nil, err
	}
	defer data.Close()
	if readsWholeFile(data.Format()) && overLimit(obj.Size, limit) {
		return nil, errSourceTooLarge{size: obj.Size, limit: limit}
	}

	ctx, cancel := s.processingContext(ctx)
	defer cancel()
	h, err := s.acquire(ctx, "info "+urlPath)
	if err != nil {
		return nil, err
	}
	defer s.release(h)

	head, err := decode.ReadHeader(ctx, data, partial.Exif == nil)
	if err != nil {
		if budget != nil && budget.exceeded() {
			return nil, errSourceTooLarge{size: -1, limit: limit}
		}
		return nil, err
	}

	out := *partial

	// Zero width is how Read reports that it never got as far as the geometry.
	if out.ImageWidth == 0 {
		out.ImageWidth = head.Width
		out.ImageHeight = head.Height
	}

	// The header's page count is the container's own, not the number of frames
	// a load pulls in, so it is the real answer for an animated WebP or a GIF
	// longer than the header window.
	if !out.FrameCountKnown {
		out.FrameCount = head.Pages
		out.FrameCountKnown = true
	}

	// The EXIF libvips found, for the containers whose walk this package does
	// not have: AVIF and HEIC keep it in an ISOBMFF item, JXL in a box, and both
	// come back here as the same bare TIFF block a PNG carries in eXIf. Without
	// this the response has eight fields and — worse — reports the *defaults*
	// for XResolution, YResolution and ResolutionUnit, which is not a gap in the
	// answer but a wrong one.
	if out.Exif == nil && len(head.EXIF) > 0 {
		imageinfo.ApplyEXIF(&out, head.EXIF)
	}

	return &out, ctx.Err()
}

// ----------------------------------------------------------------- processed

func (s *Server) serveProcessed(w http.ResponseWriter, r *http.Request, chain *ossprocess.Chain, raw string) {
	info, err := s.src.Stat(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	if overLimit(info.Size, s.cfg.MaxSourceBytes) {
		s.failTooLarge(w, r, errSourceTooLarge{size: info.Size, limit: s.cfg.MaxSourceBytes})
		return
	}

	// format,auto makes the output depend on the client, so the negotiated
	// choice has to be part of the cache key — otherwise the first visitor's
	// format is served to everyone.
	auto := chain.IsAutoFormat()
	accept := ""
	var negotiated negotiation
	if auto {
		negotiated = negotiateFormat(strings.Join(r.Header.Values("Accept"), ","), vips.SupportsSave)
		accept = acceptKey(negotiated)
		varyOnAccept(w)
	}

	variant := s.cfg.CacheVariant
	fixed := s.usesFixedWatermark(chain)
	if fixed {
		variant += "\x00fixed-watermark-v1:" + s.fixedWatermarkDigest
	}
	paths, err := chain.WatermarkPaths()
	if err != nil {
		s.failProcess(w, r, watermark.ErrBad)
		return
	}
	marks := make(map[string]source.Info, len(paths))
	for _, path := range paths {
		mark, err := s.src.Stat(r.Context(), "/"+path)
		if err != nil {
			s.failProcess(w, r, watermark.ErrBad)
			return
		}
		marks[path] = *mark
		variant += "\x00image-watermark-v1:" + watermark.Identity(*mark)
	}
	if hasWatermark(chain) {
		variant += s.watermarks.LimitsIdentity(len(paths) > 0)
	}
	// v3 for chains that depend on the size of the image or on the order of their
	// actions. Until 0.8.0 the size was the one in the source header, so what v2
	// holds for a turned, trimmed or cropped image may be out of proportion, and
	// the order was always the pipeline's.
	//
	// v4 for chains whose result came out in the wrong size, up to 0.8.0, where
	// IXOSS_MAX_RESULT_DIMENSION is set.
	//
	// v5 for chains that got a format other than the one they ask for, up to
	// 0.8.1.
	version := "processed-v2"
	bound := s.maxResultDimension()
	switch {
	case chain.AutoReplacesFormat(), auto && negotiated.still == imagetype.Unknown && chain.MayCutTransparency():
		version = "processed-v5"
	case bound > 0 && (chain.ChangesScaledSize() || chain.FillsUnderAPixel(bound)):
		version = "processed-v4"
	case chain.NeedsSourceSize() || chain.Reordered():
		version = "processed-v3"
	}
	key := s.cacheKey(info, version+"\x00"+variant+"\x00"+raw+"\x00"+accept)
	flightKey := key.Hash()
	var generation cache.Generation

	if s.cache != nil {
		generation = s.cache.Snapshot()
		flightKey = generation.FlightKey(flightKey)
		if e, err := generation.Get(key); err == nil {
			defer e.Close()
			s.writeImage(w, r, e, e.Size, "", "HIT")
			return
		} else if !errors.Is(err, cache.ErrMiss) {
			slog.Warn("cache read failed", "error", err)
		}
	}
	if !fixed && s.cfg.AllowOriginalPassthrough && chain.CanPassthrough() && s.tryServeOriginal(w, r, chain, negotiated.still) {
		return
	}
	if err := chain.CheckEncoders(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", err.Error())
		return
	}
	// HEAD takes the same path as GET, minus the body: a separate cheap check
	// for HEAD would have to repeat every limit the pipeline applies, and each
	// copy has drifted from GET before. Doing the work also gives HEAD the real
	// ETag and length, and leaves the result cached for the GET that follows.

	// Collapse duplicate work: a page referencing the same transform twelve
	// times should cost one encode, not twelve.
	// The work runs on the flight's context, not this request's: it is cancelled
	// only when every request waiting for it has gone.
	res, err, shared := s.flight.DoContext(r.Context(), flightKey, func(ctx context.Context) (any, error) {
		ctx = watermark.WithSources(ctx, marks)
		return s.process(ctx, r.URL.Path, chain, negotiated)
	})
	if err != nil {
		s.failProcess(w, r, err)
		return
	}

	out := res.(*processed)
	status := "MISS"
	if shared {
		status = "COALESCED"
	}

	if s.cache != nil && !shared {
		// A symlink may have changed between Stat and Open.
		key = s.cacheKey(&out.sourceInfo, key.Chain)
		if err := generation.Put(key, out.data); err != nil {
			// Serving is not blocked by a cache write failure.
			s.metrics.cacheWriteErrors.Add(1)
			slog.Warn("cache write failed", "error", err)
		}
	}

	s.writeImageBytes(w, r, out.data, out.mime, status)
}

// cacheKey preserves the local cache identity: path, size, mtime and chain.
func (s *Server) cacheKey(info *source.Info, chain string) cache.Key {
	return cache.Key{
		SourcePath: info.Key,
		SourceSize: info.Size,
		SourceMod:  info.ModTime,
		Chain:      chain,
	}
}

type processed struct {
	sourceInfo source.Info
	data       []byte
	mime       string
}

// process fetches the source and runs the pipeline over it.
//
// ProcessTimeout covers queueing, reading and encoding.
func (s *Server) process(ctx context.Context, urlPath string, chain *ossprocess.Chain, negotiated negotiation) (_ *processed, err error) {
	// The deadline covers the wait for a slot as well as the work, and nothing
	// is read until the slot is held.
	ctx, cancel := s.processingContext(ctx)
	defer cancel()
	h, err := s.acquire(ctx, "transform "+urlPath)
	if err != nil {
		return nil, err
	}
	defer s.release(h)
	defer func(held time.Time) { s.metrics.processingTime.observe(time.Since(held)) }(time.Now())

	// The source is read in place, as much of it as libvips needs and as often
	// as the pipeline loads it, instead of into memory first: a slot then holds
	// the decoded pixels and not a copy of the compressed file as well, which
	// for a large JPEG shrunk on load was most of what it held.
	obj, err := s.openSource(ctx, urlPath)
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	defer func() { err = changedInstead(obj, err) }()
	src, err := newFileData(obj.Section(), obj.Size)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	var srcW, srcH int
	if chain.NeedsSourceSize() {
		if srcW, srcH, _, err = s.sourceSize(ctx, src); err != nil {
			return nil, err
		}
	}

	o := options.New()
	if err := chain.Apply(o, srcW, srcH, src.Format()); err != nil {
		return nil, err
	}
	if chain.IsAutoFormat() {
		setAutoFormat(o, src.Format(), negotiated, chain.MayCutTransparency())
	}
	if s.usesFixedWatermark(chain) {
		// On the finished image, so in the last pass.
		last := processing.LastPass(o)
		last.Set(keys.WatermarkOpacity, 1.0)
		last.Set(keys.WatermarkPosition, processing.GravitySouthEast)
		last.Set(keys.WatermarkScale, 0.25)
	}

	res, err := s.proc.ProcessImage(ctx, src, o)
	if err != nil {
		return nil, err
	}
	defer res.OutData.Close()

	// Copy out of the libvips-owned buffer: OutData.Close() frees it, and the
	// bytes outlive this function in the cache and the response. Where the
	// pipeline passes the source through unprocessed, OutData is the open file,
	// read here before it is closed.
	out := append([]byte(nil), imagedata.Bytes(res.OutData)...)
	if err := sourceUnchanged(obj); err != nil {
		return nil, err
	}

	return &processed{sourceInfo: obj.Info, data: out, mime: res.OutData.Format().Mime()}, nil
}

func (s *Server) usesFixedWatermark(chain *ossprocess.Chain) bool {
	return s.fixedWatermarkDigest != "" && !hasWatermark(chain)
}

func hasWatermark(chain *ossprocess.Chain) bool {
	return slices.ContainsFunc(chain.Actions, func(action ossprocess.Action) bool {
		return action.Name == "watermark"
	})
}

// setAutoFormat resolves format,auto for one request. mayCut says that it may
// leave transparent parts; the pipeline goes back to the source format if not.
func setAutoFormat(o *options.Options, source imagetype.Type, negotiated negotiation, mayCut bool) {
	if negotiated.still == imagetype.Unknown {
		// With no acceptable modern format, format,auto means preserve the
		// source format rather than fall through to process-wide preferences
		// — but only when this build can write it.
		if f := autoFallbackFormat(source, mayCut, vips.SupportsSave); f != imagetype.Unknown {
			o.Set(keys.Format, f)
			if opaque := autoFallbackFormat(source, false, vips.SupportsSave); opaque != imagetype.Unknown {
				o.Set(keys.OpaqueFormat, opaque)
			}
		}
		return
	}
	applyAutoFormat(o, negotiated)
}

// sourceSize reads the source's pixel dimensions as cheaply as the format
// allows: a header parse for JPEG/PNG/GIF/WebP, a libvips header load otherwise.
// They are the stored ones; turned reports an orientation tag that swaps them.
// The caller holds a processing slot.
func (s *Server) sourceSize(ctx context.Context, data imagedata.ImageData) (w, h int, turned bool, err error) {
	size, err := data.Size()
	if err != nil {
		return 0, 0, false, err
	}
	info, err := imageinfo.Read(data.Reader(), int64(size))

	// Same two fallback conditions as the info handler, for the same reasons: a
	// container with no header walk, or a JPEG whose SOF is past the window.
	// Missing the second one here was worse than missing it there — it turned a
	// plain `resize` on an ordinary camera JPEG into a 422, because resize is
	// exactly the action that needs the source dimensions.
	var unsupported imageinfo.ErrUnsupportedContainer
	if errors.As(err, &unsupported) || errors.Is(err, imageinfo.ErrHeaderTooShort) {
		head, lerr := decode.ReadHeader(ctx, data, false)
		return head.Width, head.Height, head.Turned, lerr
	}
	if err != nil {
		return 0, 0, false, err
	}
	return info.ImageWidth, info.ImageHeight, sidesSwapped(info), nil
}

// sidesSwapped reports whether info's EXIF orientation shows the image with its
// width and height exchanged.
func sidesSwapped(info *imageinfo.Info) bool {
	switch info.Exif["Orientation"] {
	case "5", "6", "7", "8":
		return true
	}
	return false
}

// ------------------------------------------------------------------- helpers

// openSource opens an object to be read in place, refusing one over
// MaxSourceBytes. Reads go through Section, which is bounded by the size
// recorded at open, so a file that grows afterwards is not read past it.
func (s *Server) openSource(ctx context.Context, urlPath string) (*source.Object, error) {
	obj, err := s.src.Open(ctx, urlPath)
	if err != nil {
		return nil, err
	}
	if overLimit(obj.Size, s.cfg.MaxSourceBytes) {
		obj.Close()
		return nil, errSourceTooLarge{size: obj.Size, limit: s.cfg.MaxSourceBytes}
	}
	return obj, nil
}

// errSourceChanged reports a source rewritten in place while it was read.
var errSourceChanged = errors.New("the source changed while it was read")

// sourceUnchanged refuses a result read from a file rewritten in place
// meanwhile. A JPEG cut short by the rewrite decodes without an error to part
// of an image, which would be served, and cached under the version the key
// names. Writing a new file and renaming it over the old one does not trip
// this: the open file stays the old version, read whole.
func sourceUnchanged(obj *source.Object) error {
	changed, err := obj.Changed()
	if err != nil {
		return err
	}
	if changed {
		return errSourceChanged
	}
	return nil
}

// changedInstead returns errSourceChanged in place of err where the source was
// rewritten while it was read: parts of two versions may be no image at all, or
// break a limit neither breaks, and the next attempt may well succeed. Running
// out of time or losing the client is not about the source and stays.
func changedInstead(obj *source.Object, err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(sourceUnchanged(obj), errSourceChanged) {
		return errSourceChanged
	}
	return err
}

// failSourceChanged answers errSourceChanged: the next attempt reads the
// version now on disk.
func (s *Server) failSourceChanged(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "1")
	s.fail(w, r, http.StatusServiceUnavailable, "ServiceUnavailable",
		"the source changed while it was read, try again")
}

// overLimit reports whether a declared size is over the bound. Zero or negative
// means no bound.
func overLimit(size, limit int64) bool {
	return limit > 0 && size > limit
}

func (s *Server) failTooLarge(w http.ResponseWriter, r *http.Request, e errSourceTooLarge) {
	s.fail(w, r, http.StatusRequestEntityTooLarge, "SourceTooLarge", e.Error())
}

// failFetch answers an error that could have come from either the fetch or the
// size bound, which is the shape every whole-object handler has.
func (s *Server) failFetch(w http.ResponseWriter, r *http.Request, err error) {
	var big errSourceTooLarge
	if errors.As(err, &big) {
		s.failTooLarge(w, r, big)
		return
	}
	s.failSource(w, r, err)
}

// errSourceTooLarge carries the refusal out of a helper that cannot write the
// response itself. failProcess and the info handler turn it back into a 413.
// A negative size means the object never declared one.
type errSourceTooLarge struct{ size, limit int64 }

func (e errSourceTooLarge) Error() string {
	if e.size < 0 {
		return fmt.Sprintf("source exceeds the %d byte limit", e.limit)
	}
	return fmt.Sprintf("source is %d bytes, limit is %d", e.size, e.limit)
}

func (e errSourceTooLarge) StatusCode() int { return http.StatusRequestEntityTooLarge }

func (s *Server) writeImage(w http.ResponseWriter, r *http.Request, e *cache.Entry, size int64, mime, cacheStatus string) {
	if mime == "" {
		if t, err := imagetype.Detect(e, "", ""); err == nil {
			mime = t.Mime()
		}
		e.Seek(0, 0)
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	s.setCachePolicy(w)
	w.Header().Set("X-IXoSS-Cache", cacheStatus)
	if notModified(w, r, e.ETag) {
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	e.WriteTo(w)
}

func (s *Server) writeImageBytes(w http.ResponseWriter, r *http.Request, b []byte, mime, cacheStatus string) {
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	s.setCachePolicy(w)
	w.Header().Set("X-IXoSS-Cache", cacheStatus)
	if notModified(w, r, contentETag(b)) {
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(b)
}

// setCachePolicy sends IXOSS_CACHE_CONTROL on a successful response. An empty
// policy sends no Cache-Control at all, which leaves the choice to the caches in
// front. It removes the header rather than skipping it: serve starts every
// response as no-store, which must not survive onto one meant to be cached.
func (s *Server) setCachePolicy(w http.ResponseWriter) {
	if s.cfg.CacheControl == "" {
		w.Header().Del("Cache-Control")
		return
	}
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
}

func (s *Server) health(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if reason := s.stuckReason.Load(); reason != nil {
		http.Error(w, "libvips is stuck: "+*reason, http.StatusServiceUnavailable)
		return
	}
	if err := vips.Health(); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("ok\n"))
}

// ossError mirrors the error envelope OSS returns, so a client written against
// OSS can parse iXoSS's failures with the same code.
type ossError struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	slog.Debug("request failed", "path", r.URL.Path, "status", status, "code", code, "message", msg)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Del("ETag")
	body, _ := json.Marshal(ossError{Code: code, Message: msg})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

func (s *Server) failSource(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, source.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "NoSuchKey", "the specified key does not exist")
	case errors.Is(err, source.ErrOutsideRoot), errors.Is(err, source.ErrNotRegular):
		// Deliberately indistinguishable from a miss: telling a prober that a
		// path exists but is out of bounds maps the filesystem for them.
		s.fail(w, r, http.StatusNotFound, "NoSuchKey", "the specified key does not exist")
	default:
		slog.Error("source error", "path", r.URL.Path, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "InternalError", "could not read the source object")
	}
}

func (s *Server) failProcess(w http.ResponseWriter, r *http.Request, err error) {
	var panicErr singleflight.PanicError
	if errors.As(err, &panicErr) {
		slog.Error("coalesced image processing panicked", "path", r.URL.Path, "error", err,
			"stack", string(panicErr.Stack))
		s.fail(w, r, http.StatusInternalServerError, "InternalError", "image processing failed")
		return
	}
	// An argument the parser could only check against the source (indexcrop's
	// slice index) is still the caller's mistake, so it gets 400 and the real
	// message rather than a generic "could not be processed".
	var argErr ossprocess.ArgumentError
	if errors.As(err, &argErr) {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", argErr.Error())
		return
	}
	// So is a resize to more than OSS allows, which is known only once the
	// pipeline has worked out the shape it is resizing.
	var limitErr processing.ResizeLimitError
	if errors.As(err, &limitErr) {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", limitErr.Error())
		return
	}
	if errors.Is(err, watermark.ErrBad) {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", watermark.ErrBad.Error())
		return
	}
	if errors.Is(err, watermark.ErrTooLarge) {
		// 413 rather than 400: the request is well-formed, the object it names
		// is simply bigger than this deployment will composite. Same status a
		// too-large source gets, for the same reason.
		s.fail(w, r, http.StatusRequestEntityTooLarge, "SourceTooLarge", watermark.ErrTooLarge.Error())
		return
	}
	// Canceled means every client waiting for the work has gone; it is not an
	// image failure and not worth an error log.
	if errors.Is(err, errBusy) || errors.Is(err, context.Canceled) {
		s.failBusy(w, r)
		return
	}
	if errors.Is(err, errSourceChanged) {
		s.failSourceChanged(w, r)
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		s.fail(w, r, http.StatusGatewayTimeout, "RequestTimeout", "image processing timed out")
		return
	}
	// A failure to get the bytes at all is not a processing failure, and its
	// status comes from the source rather than the pipeline.
	var big errSourceTooLarge
	if errors.As(err, &big) || errors.Is(err, source.ErrNotFound) {
		s.failFetch(w, r, err)
		return
	}
	// The pipeline's own errors carry a status code and a public message;
	// anything else is ours and gets a generic 422.
	var coded interface{ StatusCode() int }
	if errors.As(err, &coded) {
		var pub interface{ PublicMessage() string }
		msg := "the image could not be processed"
		if errors.As(err, &pub) && pub.PublicMessage() != "" {
			msg = pub.PublicMessage()
		}
		s.fail(w, r, coded.StatusCode(), "InvalidImage", msg)
		return
	}
	slog.Error("processing failed", "path", r.URL.Path, "error", err)
	s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", "the image could not be processed")
}
