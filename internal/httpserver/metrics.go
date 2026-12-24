package httpserver

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	vipsstats "github.com/vndroid/iXoSS/internal/vips/stats"
)

// MetricsPath is served by MetricsHandler, which the command binds to its own
// address: the image port never exposes it.
const MetricsPath = "/metrics"

// durationBuckets are the histogram bounds in seconds. The top ones bracket the
// default processing deadline.
var durationBuckets = [...]float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 20, 30}

type histogram struct {
	mu      sync.Mutex
	buckets [len(durationBuckets) + 1]uint64 // not cumulative; the last one is +Inf
	sum     float64
}

func (h *histogram) observe(d time.Duration) {
	v := d.Seconds()
	i, _ := slices.BinarySearch(durationBuckets[:], v)
	h.mu.Lock()
	h.buckets[i]++
	h.sum += v
	h.mu.Unlock()
}

func (h *histogram) write(w io.Writer, name, help string) {
	h.mu.Lock()
	buckets, sum := h.buckets, h.sum
	h.mu.Unlock()
	// Writing to a slow scraper must not hold up requests recording metrics.
	header(w, name, "histogram", help)
	var n uint64
	for i, le := range durationBuckets {
		n += buckets[i]
		fmt.Fprintf(w, "%s_bucket{le=%q} %d\n", name, strconv.FormatFloat(le, 'g', -1, 64), n)
	}
	n += buckets[len(durationBuckets)]
	fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n%s_sum %g\n%s_count %d\n", name, n, name, sum, name, n)
}

type requestLabel struct {
	method string
	code   int
}

// metrics holds the counters. The zero value is ready to use.
type metrics struct {
	mu       sync.Mutex
	requests map[requestLabel]uint64
	cache    map[string]uint64

	responseBytes    atomic.Uint64
	rejectedFull     atomic.Uint64
	rejectedTimeout  atomic.Uint64
	cacheWriteErrors atomic.Uint64

	requestTime    histogram
	processingTime histogram
}

func (m *metrics) request(method string, code int, cacheStatus string, bytes int64, d time.Duration) {
	// Methods are client input; keep the label set closed.
	if method != http.MethodGet && method != http.MethodHead {
		method = "OTHER"
	}
	m.mu.Lock()
	if m.requests == nil {
		m.requests, m.cache = map[requestLabel]uint64{}, map[string]uint64{}
	}
	m.requests[requestLabel{method, code}]++
	if cacheStatus != "" {
		m.cache[cacheStatus]++
	}
	m.mu.Unlock()
	m.responseBytes.Add(uint64(max(bytes, 0)))
	m.requestTime.observe(d)
}

func header(w io.Writer, name, kind, help string) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

func single(w io.Writer, name, kind, help string, v float64) {
	header(w, name, kind, help)
	fmt.Fprintf(w, "%s %s\n", name, strconv.FormatFloat(v, 'f', -1, 64))
}

func (s *Server) writeMetrics(w io.Writer) {
	m := &s.metrics

	header(w, "ixoss_build_info", "gauge", "Always 1; the labels identify the build.")
	fmt.Fprintf(w, "ixoss_build_info{version=%q,revision=%q,goversion=%q} 1\n",
		s.cfg.Version, s.cfg.Revision, runtime.Version())

	m.mu.Lock()
	requests, cached := maps.Clone(m.requests), maps.Clone(m.cache)
	m.mu.Unlock()
	header(w, "ixoss_http_requests_total", "counter", "Requests answered, probes excluded.")
	for _, l := range slices.SortedFunc(maps.Keys(requests), func(a, b requestLabel) int {
		if a.method != b.method {
			if a.method < b.method {
				return -1
			}
			return 1
		}
		return a.code - b.code
	}) {
		fmt.Fprintf(w, "ixoss_http_requests_total{method=%q,code=\"%d\"} %d\n", l.method, l.code, requests[l])
	}
	header(w, "ixoss_cache_responses_total", "counter", "Responses by X-IXoSS-Cache status.")
	for _, k := range slices.Sorted(maps.Keys(cached)) {
		fmt.Fprintf(w, "ixoss_cache_responses_total{status=%q} %d\n", k, cached[k])
	}

	single(w, "ixoss_http_response_bytes_total", "counter", "Response body bytes written.", float64(m.responseBytes.Load()))
	m.requestTime.write(w, "ixoss_http_request_duration_seconds", "Time to answer a request.")
	m.processingTime.write(w, "ixoss_processing_duration_seconds", "Time a processing slot was held by a transform.")

	single(w, "ixoss_processing_slots", "gauge", "Configured processing slots.", float64(cap(s.sem)))
	single(w, "ixoss_processing_slots_in_use", "gauge", "Processing slots currently held.", float64(len(s.sem)))
	single(w, "ixoss_processing_slots_stuck", "gauge", "Processing slots held so far past the processing timeout that libvips is not giving them back.", float64(s.stuckSlots(time.Now())))
	single(w, "ixoss_processing_queue_length", "gauge", "Requests waiting for a slot.", float64(s.queued.Load()))
	header(w, "ixoss_processing_rejections_total", "counter", "Requests that got no processing slot.")
	fmt.Fprintf(w, "ixoss_processing_rejections_total{reason=\"queue_full\"} %d\n", m.rejectedFull.Load())
	fmt.Fprintf(w, "ixoss_processing_rejections_total{reason=\"wait_timeout\"} %d\n", m.rejectedTimeout.Load())
	single(w, "ixoss_cache_write_errors_total", "counter", "Results that could not be written to the cache.", float64(m.cacheWriteErrors.Load()))

	single(w, "ixoss_vips_memory_bytes", "gauge", "Memory tracked by libvips.", vipsstats.Memory())
	single(w, "ixoss_vips_memory_highwater_bytes", "gauge", "Peak memory tracked by libvips.", vipsstats.MemoryHighwater())
	single(w, "ixoss_vips_allocations", "gauge", "Live libvips allocations.", vipsstats.Allocs())
	single(w, "go_goroutines", "gauge", "Number of goroutines.", float64(runtime.NumGoroutine()))
}

// MetricsHandler serves the counters in the Prometheus text format.
func (s *Server) MetricsHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != MetricsPath {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		s.writeMetrics(w)
	})
}
