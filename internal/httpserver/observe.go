package httpserver

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/vndroid/iXoSS/internal/ossprocess"
	"github.com/vndroid/iXoSS/internal/vips"
)

// Probe paths. Both are exempt from signing and left out of the request
// metrics, so that a balancer polling them does not drown the real traffic.
const (
	healthPath = "/healthz"
	readyPath  = "/readyz"
)

func isProbe(path string) bool { return path == healthPath || path == readyPath }

// maxLoggedValue bounds the client-controlled strings in an access log line.
const maxLoggedValue = 512

// responseRecorder notes what was sent.
type responseRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

// Bound a stalled transfer without charging processing or a whole download
// against one deadline. Reset it before each bounded write.
const writeChunk = 64 << 10
const writeTimeout = 30 * time.Second

func (w *responseRecorder) armWriteDeadline() {
	_ = http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Now().Add(writeTimeout))
}

func (w *responseRecorder) WriteHeader(code int) {
	w.armWriteDeadline()
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if len(b) == 0 {
		w.armWriteDeadline()
		return w.ResponseWriter.Write(b)
	}
	written := 0
	for len(b) > 0 {
		w.armWriteDeadline()
		size := min(len(b), writeChunk)
		n, err := w.ResponseWriter.Write(b[:size])
		written += n
		w.bytes += int64(n)
		if err != nil {
			return written, err
		}
		if n != size {
			return written, io.ErrShortWrite
		}
		b = b[n:]
	}
	return written, nil
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *responseRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ServeHTTP answers a request, counts it and writes the access log line.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &responseRecorder{ResponseWriter: w}
	completed := false
	// Deferred so that a panicking handler is still recorded; net/http recovers
	// it afterwards and the client gets no response.
	defer func() {
		status := rec.status
		switch {
		case !completed:
			status = http.StatusInternalServerError
		case status == 0:
			status = http.StatusOK
		}
		s.observe(r, rec, status, time.Since(start))
	}()
	s.serve(rec, r)
	completed = true
}

func (s *Server) observe(r *http.Request, rec *responseRecorder, status int, d time.Duration) {
	path := collapseSlashes(r.URL.Path)
	probe := isProbe(path)
	cacheStatus := rec.Header().Get("X-IXoSS-Cache")
	if !probe {
		s.metrics.request(r.Method, status, cacheStatus, rec.bytes, d)
	}
	if !s.cfg.AccessLog {
		return
	}
	level := slog.LevelInfo
	if probe {
		level = slog.LevelDebug
	}
	if !slog.Default().Enabled(r.Context(), level) {
		return
	}
	// The query is not logged as a whole: x-ixoss-signature is a credential for
	// the object it signs.
	attrs := []slog.Attr{
		slog.String("method", clip(r.Method)),
		slog.String("path", clip(r.URL.EscapedPath())),
		slog.Int("status", status),
		slog.Int64("bytes", rec.bytes),
		slog.Float64("duration_ms", float64(d.Microseconds())/1000),
		slog.String("remote", r.RemoteAddr),
	}
	if v := r.URL.Query().Get(ossprocess.QueryKey); v != "" {
		attrs = append(attrs, slog.String("process", clip(v)))
	}
	if cacheStatus != "" {
		attrs = append(attrs, slog.String("cache", cacheStatus))
	}
	// Reported as received: whether to believe it depends on the proxy in front.
	if v := r.Header.Get("X-Forwarded-For"); v != "" {
		attrs = append(attrs, slog.String("forwarded_for", clip(v)))
	}
	if r.Context().Err() != nil {
		attrs = append(attrs, slog.Bool("client_gone", true))
	}
	if slog.Default().Enabled(r.Context(), slog.LevelDebug) {
		attrs = append(attrs, requestDetails(r, rec)...)
	}
	slog.LogAttrs(r.Context(), level, "request", attrs...)
}

// debugHeaders are the request headers added to the access log at debug level,
// under their lower-case names. It is a fixed list rather than every header so
// that Authorization, Cookie and whatever credentials a proxy adds stay out.
var debugHeaders = []string{
	"User-Agent", "Referer", "Accept", "Accept-Encoding", "Origin",
	"Range", "If-None-Match", "If-Modified-Since",
	"Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Port",
	"X-Real-IP", "Via",
}

// requestDetails describes where a request arrived and what the client sent,
// for tracing a request through proxies and CDNs. Query values other than
// x-oss-process are not logged, only their names: x-ixoss-signature is a
// credential, and so may be the tokens other systems append. The page a request
// came from has a query of its own, which is left out for the same reason.
func requestDetails(r *http.Request, rec *responseRecorder) []slog.Attr {
	attrs := []slog.Attr{
		slog.String("host", clip(r.Host)),
		slog.String("proto", r.Proto),
	}
	if a, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		attrs = append(attrs, slog.String("local", a.String()))
	}
	var keys []string
	for k := range r.URL.Query() {
		if k != ossprocess.QueryKey {
			keys = append(keys, k)
		}
	}
	if len(keys) > 0 {
		slices.Sort(keys)
		attrs = append(attrs, slog.String("query_keys", clip(strings.Join(keys, ","))))
	}
	for _, h := range debugHeaders {
		if v := r.Header.Values(h); len(v) > 0 {
			if h == "Referer" {
				v = []string{redactReferer(v[0])}
			}
			attrs = append(attrs, slog.String(strings.ToLower(h), clip(strings.Join(v, ", "))))
		}
	}
	for _, h := range []string{"Content-Type", "ETag"} {
		if v := rec.Header().Get(h); v != "" {
			attrs = append(attrs, slog.String("resp_"+strings.ToLower(h), clip(v)))
		}
	}
	return attrs
}

// redactReferer keeps the scheme, host and path of a Referer header.
func redactReferer(v string) string {
	u, err := url.Parse(v)
	if err != nil {
		return "(invalid)"
	}
	if u.Opaque != "" {
		return u.Scheme + ":"
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
}

func clip(s string) string {
	if len(s) > maxLoggedValue {
		return s[:maxLoggedValue] + "..."
	}
	return s
}

// readiness reports the first thing that would make requests fail. The names
// are all a client is told; the error goes to the log.
func (s *Server) readiness() (string, error) {
	if reason := s.stuckReason.Load(); reason != nil {
		return "libvips", errors.New("stuck: " + *reason)
	}
	if err := vips.Health(); err != nil {
		return "libvips", err
	}
	if src, ok := s.src.(interface{ Ready() error }); ok {
		if err := src.Ready(); err != nil {
			return "source", err
		}
	}
	if s.cache != nil {
		if err := s.cache.Writable(); err != nil {
			return "cache", err
		}
	}
	return "", nil
}

// ready answers /readyz. Unlike /healthz, which says the process is worth
// keeping, this says whether it should be sent traffic.
func (s *Server) ready(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if what, err := s.readiness(); err != nil {
		slog.Warn("not ready", "check", what, "error", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, "not ready: %s\n", what)
		return
	}
	io.WriteString(w, "ok\n")
}
