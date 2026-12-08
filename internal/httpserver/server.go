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
	"log/slog"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/cache"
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
	// CacheControl is sent with successful image responses.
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
	// HeaderChecker applies source limits when a cold HEAD can determine the
	// geometry from its bounded header window.
	HeaderChecker HeaderChecker
}

// HeaderChecker is the subset of the processing security policy needed by a
// cheap processed HEAD. *security.Checker implements it.
type HeaderChecker interface {
	MaxAnimationFrames(*options.Options) int
	CheckAnimationFrames(*options.Options, int) error
	CheckDimensions(*options.Options, int, int, int) error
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

// Watermark budgets. See the watermarkProvider doc comment for why there are
// three of them and what each one actually stops.
const (
	// DefaultMaxWatermarkBytes is one watermark on the wire. Generous for a
	// logo, and small enough that the cache budget below holds several.
	DefaultMaxWatermarkBytes = 16 << 20

	// DefaultMaxWatermarkResolution is one watermark in pixels.
	//
	// 8 MP is a 2828x2828 square or a 4000x2000 banner — far more than any
	// real watermark needs, and 31x below the source image's 250 MP budget,
	// which is the ceiling this replaces. Measured cost scales at roughly
	// 3 MB of RSS per megapixel, so 8 MP is about 25 MB per concurrent use;
	// the 144 MP image that prompted this was 444 MB. Raise it if a deployment
	// genuinely composites something huge, and multiply by IXOSS_CONCURRENCY
	// when deciding how far.
	DefaultMaxWatermarkResolution = 8_000_000

	// DefaultWatermarkCacheBytes is every retained watermark added together.
	DefaultWatermarkCacheBytes = 64 << 20
)

// NewDefaultConfig returns usable defaults.
func NewDefaultConfig() Config {
	return Config{
		AccessLog:      true,
		MaxQueue:       DefaultMaxQueue,
		MaxSourceBytes: 100 << 20,
		ProcessTimeout: 20 * time.Second,
		CacheControl:   "public, max-age=300",
		Evict:          cache.EvictConfig{MaxBytes: cache.DefaultMaxBytes, Interval: 10 * time.Minute},

		MaxWatermarkBytes:      DefaultMaxWatermarkBytes,
		MaxWatermarkResolution: DefaultMaxWatermarkResolution,
		WatermarkCacheBytes:    DefaultWatermarkCacheBytes,
	}
}

// Server is the HTTP handler.
type Server struct {
	cfg    Config
	src    source.Source
	local  *source.Local
	cache  *cache.Disk
	proc   *processing.Processor
	styles map[string]string
	cors   corsPolicy

	// sem bounds concurrent encodes. libvips is happy to use every core for one
	// image; letting N requests each do that turns a small box into a queue with
	// extra steps.
	sem     chan struct{}
	queued  atomic.Int64 // requests waiting for sem
	metrics metrics
	flight  singleflight.Group

	// watermarks is handed to the processor at construction time; it reads the
	// requested object key out of each request's options.
	watermarks           *watermarkProvider
	fixedWatermarkDigest string

	// verifier is nil unless a key and salt are configured, so the check costs
	// one nil comparison on the unsigned deployment.
	verifier SignatureVerifier

	stop chan struct{}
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
	watermarks := newWatermarkProvider(src, cfg)
	fixedDigest, err := watermarks.loadFixed(cfg.FixedWatermark)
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
	return &Server{
		local:                src,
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
	}, nil
}

// SourceDescription names where objects come from, for the startup log.
func (s *Server) SourceDescription() string { return s.src.Describe() }

// Close stops the cache evictor and releases cached watermarks.
func (s *Server) Close() error {
	close(s.stop)
	return errors.Join(s.watermarks.Close(), s.local.Close())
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
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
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
// the image. It is still far cheaper than a transform: one decode, no resize, no
// encode, and a seven-byte body.
func (s *Server) serveAverageHue(w http.ResponseWriter, r *http.Request) {
	// The decode below reads the whole object into memory, so this endpoint is
	// bounded by the same limit as a transform. It used to have no bound at all,
	// which made it the cheapest way to ask the process to allocate 2 GB.
	obj, err := s.src.Open(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	defer obj.Close()
	if overLimit(obj.Size, s.cfg.MaxSourceBytes) {
		s.failTooLarge(w, r, errSourceTooLarge{size: obj.Size, limit: s.cfg.MaxSourceBytes})
		return
	}

	hue, ok := s.hueOf(w, r, obj)
	if !ok {
		return
	}

	body := fmt.Sprintf("0x%02x%02x%02x", hue.R, hue.G, hue.B)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
	if notModified(w, r, contentETag([]byte(body))) {
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write([]byte(body))
}

// hueOf reads and decodes obj while holding a processing slot, which is given
// back before the answer is written. It reports false after writing a failure.
func (s *Server) hueOf(w http.ResponseWriter, r *http.Request, obj *source.Object) (color.RGB, bool) {
	ctx, cancel := s.processingContext(r.Context())
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		s.failBusy(w, r)
		return color.RGB{}, false
	}
	defer s.release()

	b, err := readAllContext(ctx, obj, s.cfg.MaxSourceBytes)
	if err != nil {
		if ctx.Err() != nil {
			s.failProcess(w, r, ctx.Err())
		} else {
			s.failFetch(w, r, err)
		}
		return color.RGB{}, false
	}
	hue, err := s.averageHue(ctx, b)
	if err != nil {
		if ctx.Err() != nil {
			s.failProcess(w, r, ctx.Err())
		} else {
			s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", "the image could not be read")
		}
		return color.RGB{}, false
	}
	return hue, true
}

// averageHue decodes one frame and returns its mean colour. The caller holds a
// processing slot.
func (s *Server) averageHue(ctx context.Context, b []byte) (color.RGB, error) {
	// Refuse oversized geometry before entering a native loader when the
	// bounded header parser understands the format.
	head, _ := imageinfo.Read(bytes.NewReader(b[:min(len(b), imageinfo.HeaderBytes)]), int64(len(b)))
	if head != nil && head.ImageWidth > 0 && head.ImageHeight > 0 {
		if err := s.checkHueDimensions(head.ImageWidth, head.ImageHeight); err != nil {
			return color.RGB{}, err
		}
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer vips.Cleanup()

	data, err := imagedata.NewFromBytes(b)
	if err != nil {
		return color.RGB{}, err
	}
	defer data.Close()

	img := new(vips.Image)
	defer img.Clear()

	// One frame is enough: an animation's mean colour is not worth decoding
	// every frame for, and OSS reports a single value too.
	if err := img.LoadContext(ctx, data, 1.0, 0, 1); err != nil {
		return color.RGB{}, err
	}
	if err := s.checkHueDimensions(img.Width(), img.PageHeight()); err != nil {
		return color.RGB{}, err
	}

	return img.AverageHue(ctx)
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
		s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", "the image could not be read")
		return
	}

	info, err := imageinfo.Read(bytes.NewReader(head), obj.Size)
	if info == nil {
		s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", "the image could not be read")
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
	// already, so its fallback is best-effort: if it cannot run, the floor is
	// still served.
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
		refined, rerr := s.infoViaVips(r.Context(), obj, info)
		switch {
		case rerr == nil:
			info, err = refined, nil
		case errors.Is(rerr, context.DeadlineExceeded), errors.Is(rerr, context.Canceled):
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
	var big errSourceTooLarge
	if errors.As(err, &big) {
		s.failTooLarge(w, r, big)
		return
	}
	if errors.Is(err, errBusy) {
		s.failBusy(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", err.Error())
		return
	}

	body, err := json.Marshal(info)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "InternalError", "encoding failed")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
	if notModified(w, r, contentETag(body)) {
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}

// infoViaVips fills in whatever the header walk could not, and only that.
//
// Each field is taken from libvips on its own condition, because the three
// callers want different subsets and there is no reason to overwrite a value
// that was read from the container itself. `partial` already carries the two
// fields that are right regardless — file size, and the format from the magic
// bytes — so they are never touched here.
//
// This reads the open file under MaxSourceBytes when its header is insufficient.
func (s *Server) infoViaVips(ctx context.Context, obj *source.Object, partial *imageinfo.Info) (*imageinfo.Info, error) {
	limit := s.cfg.MaxSourceBytes

	if overLimit(obj.Size, limit) {
		return nil, errSourceTooLarge{size: obj.Size, limit: limit}
	}

	ctx, cancel := s.processingContext(ctx)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()

	b, err := readAllContext(ctx, obj, limit)
	if err != nil {
		return nil, err
	}

	data, err := imagedata.NewFromBytes(b)
	if err != nil {
		return nil, err
	}
	defer data.Close()

	img := new(vips.Image)
	defer img.Clear()

	if err := img.LoadContext(ctx, data, 1.0, 0, 1); err != nil {
		return nil, err
	}

	out := *partial

	// Zero width is how Read reports that it never got as far as the geometry.
	if out.ImageWidth == 0 {
		out.ImageWidth = img.Width()
		out.ImageHeight = img.PageHeight()
	}

	// Pages() reads the container's own page count, not the number of frames
	// this load pulled in — the load above asks for one — so it is the real
	// answer for an animated WebP or a GIF longer than the header window.
	if !out.FrameCountKnown {
		out.FrameCount = img.Pages()
		out.FrameCountKnown = true
	}

	// The EXIF libvips found, for the containers whose walk this package does
	// not have: AVIF and HEIC keep it in an ISOBMFF item, JXL in a box, and both
	// come back here as the same bare TIFF block a PNG carries in eXIf. Without
	// this the response has eight fields and — worse — reports the *defaults*
	// for XResolution, YResolution and ResolutionUnit, which is not a gap in the
	// answer but a wrong one.
	if out.Exif == nil {
		if b, err := img.GetBlob(vips.MetaEXIF); err == nil && len(b) > 0 {
			imageinfo.ApplyEXIF(&out, b)
		}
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
	negotiated := imagetype.Unknown
	if auto {
		negotiated = negotiateFormat(r.Header.Get("Accept"), vips.SupportsSave)
		accept = acceptKey(negotiated)
		varyOnAccept(w)
	}

	variant := s.cfg.CacheVariant
	fixed := s.usesFixedWatermark(chain)
	if fixed {
		variant += "\x00fixed-watermark-v1:" + s.fixedWatermarkDigest
	}
	path, err := chain.WatermarkPath()
	if err != nil {
		s.failProcess(w, r, ErrBadWatermark)
		return
	}
	var mark *source.Info
	if path != "" {
		mark, err = s.src.Stat(r.Context(), "/"+path)
		if err != nil {
			s.failProcess(w, r, ErrBadWatermark)
			return
		}
		variant += "\x00image-watermark-v1:" + watermarkIdentity(*mark)
	}
	key := s.cacheKey(info, "processed-v2\x00"+variant+"\x00"+raw+"\x00"+accept)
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
	if !fixed && s.cfg.AllowOriginalPassthrough && chain.CanPassthrough() && s.tryServeOriginal(w, r, chain, negotiated) {
		return
	}
	if err := chain.CheckEncoders(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", err.Error())
		return
	}
	if r.Method == http.MethodHead {
		s.serveProcessedHeadMiss(w, r, chain, negotiated)
		return
	}

	// Collapse duplicate work: a page referencing the same transform twelve
	// times should cost one encode, not twelve.
	// The work runs on the flight's context, not this request's: it is cancelled
	// only when every request waiting for it has gone.
	res, err, shared := s.flight.DoContext(r.Context(), flightKey, func(ctx context.Context) (any, error) {
		if mark != nil {
			ctx = context.WithValue(ctx, watermarkSourceKey{}, *mark)
		}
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

// A cache miss on HEAD must not turn into an entire fetch and encode just to
// discover Content-Length. Only advertise a type when the chain fixes it;
// otherwise it depends on decoded alpha/animation and encoder preferences.
func (s *Server) serveProcessedHeadMiss(w http.ResponseWriter, r *http.Request, chain *ossprocess.Chain, negotiated imagetype.Type) {
	obj, err := s.src.Open(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	defer obj.Close()
	if overLimit(obj.Size, s.cfg.MaxSourceBytes) {
		s.failTooLarge(w, r, errSourceTooLarge{size: obj.Size, limit: s.cfg.MaxSourceBytes})
		return
	}
	b, err := obj.Peek(originalSniffBytes)
	if err != nil {
		s.failSource(w, r, err)
		return
	}
	if _, err := imagetype.Detect(bytes.NewReader(b), "", ""); err != nil {
		s.fail(w, r, http.StatusUnprocessableEntity, "InvalidArgument", "source is not a supported image")
		return
	}
	if !s.preflightProcessedHead(w, r, obj, b, chain, negotiated) {
		return
	}
	if t, ok := chain.FixedOutputFormat(); ok {
		w.Header().Set("Content-Type", t.Mime())
	}
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
	w.Header().Set("X-IXoSS-Cache", "MISS")
	if notModified(w, r, "") {
		return
	}
	w.WriteHeader(http.StatusOK)
}

// preflightProcessedHead rejects only facts established by the available
// prefix. A missing JPEG SOF is not a failure while source bytes remain, and
// an incomplete GIF count is only a lower bound.
func (s *Server) preflightProcessedHead(w http.ResponseWriter, r *http.Request, obj *source.Object, header []byte, chain *ossprocess.Chain, negotiated imagetype.Type) bool {
	info, err := imageinfo.Read(bytes.NewReader(header), obj.Size)
	if err != nil {
		if info != nil && info.Format == imagetype.JPEG &&
			errors.Is(err, imageinfo.ErrHeaderTooShort) &&
			obj.Size >= 0 && obj.Size <= int64(len(header)) {
			s.fail(w, r, http.StatusUnprocessableEntity, "InvalidImage", "the JPEG header is incomplete")
			return false
		}
		return true
	}
	if info == nil || s.cfg.HeaderChecker == nil || info.ImageWidth <= 0 || info.ImageHeight <= 0 {
		return true
	}
	o := options.New()
	if err := chain.Apply(o, info.ImageWidth, info.ImageHeight, info.Format); err != nil {
		s.failProcess(w, r, err)
		return false
	}
	if chain.IsAutoFormat() {
		setAutoFormat(o, info.Format, negotiated)
	}
	// A format the operator has GET pass through untouched is still measured,
	// but only as the single frame GET loaded to decide that: no frame cap, and
	// a pixel budget of width × height. So skipping turns off the animation
	// accounting below and nothing else — returning early here would let HEAD
	// wave through a source whose first frame alone is over budget.
	skipped := s.proc != nil && s.proc.SkipsProcessing(o, info.Format)
	frames := 1
	if !skipped && info.FrameCount > 1 && s.cfg.HeaderChecker.MaxAnimationFrames(o) > 1 &&
		decodesAnimation(info.Format) && s.producesAnimation(o, info.Format) {
		if err := s.cfg.HeaderChecker.CheckAnimationFrames(o, info.FrameCount); err != nil {
			s.failProcess(w, r, err)
			return false
		}
		frames = info.FrameCount
	}
	if !info.Format.IsVector() {
		if err := s.cfg.HeaderChecker.CheckDimensions(o, info.ImageWidth, info.ImageHeight, frames); err != nil {
			s.failProcess(w, r, err)
			return false
		}
	}
	return true
}

// producesAnimation asks the processor whether GET would write this source as
// an animation. That depends on more than a named format — with none, or with
// format,auto, it follows the source and IXOSS_PREFERRED_FORMATS — so the
// processor answers rather than a second copy of its rules living here. The
// fallback, for a server built without a processor, only trusts a named format.
func (s *Server) producesAnimation(o *options.Options, source imagetype.Type) bool {
	if s.proc != nil {
		return s.proc.ProducesAnimation(o, source)
	}
	return options.Get(o, keys.Format, imagetype.Unknown).SupportsAnimationSave()
}

// decodesAnimation reports whether libvips reads a container's frames. Only for
// those does GET hold the source to the frame cap and multiply its pixel budget
// by the frame count. APNG is the case that matters: iXoSS's header parser sees
// its frames and this libvips does not, so GET treats it as a still (or refuses
// it for a different reason), and counting its frames here could refuse what
// GET would serve.
func decodesAnimation(t imagetype.Type) bool {
	return t == imagetype.GIF || t == imagetype.WEBP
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
func (s *Server) process(ctx context.Context, urlPath string, chain *ossprocess.Chain, negotiated imagetype.Type) (*processed, error) {
	// The deadline covers the wait for a slot as well as the work, and nothing
	// is read until the slot is held.
	ctx, cancel := s.processingContext(ctx)
	defer cancel()
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	defer s.release()
	defer func(held time.Time) { s.metrics.processingTime.observe(time.Since(held)) }(time.Now())

	b, info, err := s.fetchAll(ctx, urlPath, s.cfg.MaxSourceBytes)
	if err != nil {
		return nil, err
	}

	src, err := imagedata.NewFromBytes(b)
	if err != nil {
		return nil, err
	}
	defer src.Close()

	// Resolve resize rules from the bytes already in memory.
	var srcW, srcH int
	if chain.NeedsSourceSize() {
		if srcW, srcH, err = s.sourceSize(ctx, b, src); err != nil {
			return nil, err
		}
	}

	o := options.New()
	if err := chain.Apply(o, srcW, srcH, src.Format()); err != nil {
		return nil, err
	}
	if chain.IsAutoFormat() {
		setAutoFormat(o, src.Format(), negotiated)
	}
	if s.usesFixedWatermark(chain) {
		o.Set(keys.WatermarkOpacity, 1.0)
		o.Set(keys.WatermarkPosition, processing.GravitySouthEast)
		o.Set(keys.WatermarkScale, 0.25)
	}

	res, err := s.proc.ProcessImage(ctx, src, o)
	if err != nil {
		return nil, err
	}
	defer res.OutData.Close()

	// Copy out of the libvips-owned buffer: OutData.Close() frees it, and the
	// bytes outlive this function in the cache and the response.
	out := append([]byte(nil), imagedata.Bytes(res.OutData)...)

	return &processed{sourceInfo: info, data: out, mime: res.OutData.Format().Mime()}, nil
}

func (s *Server) usesFixedWatermark(chain *ossprocess.Chain) bool {
	return s.fixedWatermarkDigest != "" && !slices.ContainsFunc(chain.Actions, func(action ossprocess.Action) bool {
		return action.Name == "watermark"
	})
}

// setAutoFormat resolves format,auto for one request. The processed HEAD calls
// it too, so that what it predicts about the output is what GET will encode.
func setAutoFormat(o *options.Options, source, negotiated imagetype.Type) {
	if negotiated == imagetype.Unknown {
		// With no acceptable modern format, format,auto means preserve the
		// source format rather than fall through to process-wide preferences
		// — but only when this build can write it.
		if f := autoFallbackFormat(source, vips.SupportsSave); f != imagetype.Unknown {
			o.Set(keys.Format, f)
		}
		return
	}
	applyAutoFormat(o, negotiated)
}

// sourceSize reads the source's pixel dimensions as cheaply as the format
// allows: a header parse for JPEG/PNG/GIF/WebP, a libvips header load otherwise.
// The caller holds a processing slot.
func (s *Server) sourceSize(ctx context.Context, b []byte, data imagedata.ImageData) (int, int, error) {
	info, err := imageinfo.Read(bytes.NewReader(b), int64(len(b)))

	// Same two fallback conditions as the info handler, for the same reasons: a
	// container with no header walk, or a JPEG whose SOF is past the window.
	// Missing the second one here was worse than missing it there — it turned a
	// plain `resize` on an ordinary camera JPEG into a 422, because resize is
	// exactly the action that needs the source dimensions.
	var unsupported imageinfo.ErrUnsupportedContainer
	if errors.As(err, &unsupported) || errors.Is(err, imageinfo.ErrHeaderTooShort) {
		img := new(vips.Image)
		defer img.Clear()
		if lerr := img.LoadContext(ctx, data, 1.0, 0, 1); lerr != nil {
			return 0, 0, lerr
		}
		return img.Width(), img.PageHeight(), nil
	}
	if err != nil {
		return 0, 0, err
	}
	return info.ImageWidth, info.ImageHeight, nil
}

// ------------------------------------------------------------------- helpers

// fetchAll opens an object and reads it into memory under a hard bound.
//
// Check the stat size before reading and enforce the bound again while reading,
// in case the file grows after stat.
func (s *Server) fetchAll(ctx context.Context, urlPath string, limit int64) ([]byte, source.Info, error) {
	obj, err := s.src.Open(ctx, urlPath)
	if err != nil {
		return nil, source.Info{}, err
	}
	defer obj.Close()
	b, err := readAllContext(ctx, obj, limit)
	return b, obj.Info, err
}

// overLimit reports whether a declared size is over the bound. Zero or negative
// means no bound.
func overLimit(size, limit int64) bool {
	return limit > 0 && size > limit
}

// readAllContext drains an already-open object under the same bound, translating the
// source's refusal into the one the HTTP layer knows how to answer with.
func readAllContext(ctx context.Context, obj *source.Object, limit int64) ([]byte, error) {
	if overLimit(obj.Size, limit) {
		return nil, errSourceTooLarge{size: obj.Size, limit: limit}
	}

	b, err := obj.ReadAllContext(ctx, limit)
	if errors.Is(err, source.ErrTooLarge) {
		// The file grew after stat; report the read limit without a stale size.
		return nil, errSourceTooLarge{size: -1, limit: limit}
	}
	if err != nil {
		return nil, err
	}
	return b, nil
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
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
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
	w.Header().Set("Cache-Control", s.cfg.CacheControl)
	w.Header().Set("X-IXoSS-Cache", cacheStatus)
	if notModified(w, r, contentETag(b)) {
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(b)
}

func (s *Server) health(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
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
	if errors.Is(err, ErrBadWatermark) {
		s.fail(w, r, http.StatusBadRequest, "InvalidArgument", ErrBadWatermark.Error())
		return
	}
	if errors.Is(err, ErrWatermarkTooLarge) {
		// 413 rather than 400: the request is well-formed, the object it names
		// is simply bigger than this deployment will composite. Same status a
		// too-large source gets, for the same reason.
		s.fail(w, r, http.StatusRequestEntityTooLarge, "SourceTooLarge", ErrWatermarkTooLarge.Error())
		return
	}
	// Canceled means every client waiting for the work has gone; it is not an
	// image failure and not worth an error log.
	if errors.Is(err, errBusy) || errors.Is(err, context.Canceled) {
		s.failBusy(w, r)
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
