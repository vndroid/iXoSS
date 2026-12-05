package httpserver

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const corsRequestHeaders = "accept, content-type, range, if-range, if-match, if-none-match, if-modified-since, if-unmodified-since"
const corsExposedHeaders = "Accept-Ranges, Content-Range, ETag, X-IXoSS-Cache"

var corsRequestHeaderNames = strings.Split(corsRequestHeaders, ", ")

type corsPolicy struct {
	any     bool
	origins map[string]struct{}
}

func parseCORSOrigins(raw string) (corsPolicy, error) {
	raw = strings.TrimSpace(raw)
	switch raw {
	case "":
		return corsPolicy{}, nil
	case "*":
		return corsPolicy{any: true}, nil
	}
	policy := corsPolicy{origins: make(map[string]struct{})}
	for value := range strings.SplitSeq(raw, ",") {
		value = strings.TrimSpace(value)
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
			u.User != nil || u.Path != "" || strings.ContainsAny(value, "?#") || strings.HasSuffix(u.Host, ":") {
			return corsPolicy{}, fmt.Errorf("IXOSS_CORS_ORIGINS: invalid origin %q", value)
		}
		host := strings.ToLower(u.Host)
		if port := u.Port(); port != "" {
			if _, err := strconv.ParseUint(port, 10, 16); err != nil {
				return corsPolicy{}, fmt.Errorf("IXOSS_CORS_ORIGINS: invalid port in %q", value)
			}
			if u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
				host = strings.TrimSuffix(host, ":"+port)
			}
		}
		policy.origins[u.Scheme+"://"+host] = struct{}{}
	}
	return policy, nil
}

// handleCORS adds response headers for reads and handles preflights without
// looking up the image. Real reads continue through the normal signature check.
func (s *Server) handleCORS(w http.ResponseWriter, r *http.Request) bool {
	if !s.cors.any && len(s.cors.origins) == 0 {
		return false
	}
	h := w.Header()
	origin := r.Header.Get("Origin")
	allowedOrigin := ""
	if s.cors.any {
		allowedOrigin = "*"
	} else {
		// An allowlist varies even for requests without Origin, so that a CDN
		// does not reuse a response without CORS headers for an allowed origin.
		h.Add("Vary", "Origin")
		if _, ok := s.cors.origins[origin]; ok && len(r.Header.Values("Origin")) == 1 {
			allowedOrigin = origin
		}
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if allowedOrigin != "" {
			h.Set("Access-Control-Allow-Origin", allowedOrigin)
			h.Set("Access-Control-Expose-Headers", corsExposedHeaders)
		}
		return false
	}
	method := r.Header.Get("Access-Control-Request-Method")
	if r.Method != http.MethodOptions || origin == "" || method == "" {
		return false
	}
	h.Add("Vary", "Access-Control-Request-Method")
	h.Add("Vary", "Access-Control-Request-Headers")
	if s.cors.any {
		h.Add("Vary", "Origin")
	}
	if allowedOrigin == "" || len(r.Header.Values("Origin")) != 1 ||
		len(r.Header.Values("Access-Control-Request-Method")) != 1 ||
		(method != http.MethodGet && method != http.MethodHead) || !corsHeadersAllowed(r.Header) {
		s.fail(w, r, http.StatusForbidden, "AccessDenied", "CORS preflight denied")
		return true
	}
	h.Set("Access-Control-Allow-Origin", allowedOrigin)
	h.Set("Access-Control-Allow-Methods", "GET, HEAD")
	h.Set("Access-Control-Allow-Headers", corsRequestHeaders)
	h.Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
	return true
}

func corsHeadersAllowed(h http.Header) bool {
	for _, line := range h.Values("Access-Control-Request-Headers") {
		for header := range strings.SplitSeq(line, ",") {
			if !slices.Contains(corsRequestHeaderNames, strings.ToLower(strings.TrimSpace(header))) {
				return false
			}
		}
	}
	return true
}
