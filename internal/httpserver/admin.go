package httpserver

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/vndroid/iXoSS/internal/cache"
)

const cachePurgePath = "/admin/v1/cache/purge"

// AdminHandler serves exclusively on the configured management listener.
func (s *Server) AdminHandler(digest [sha256.Size]byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path != cachePurgePath {
			s.fail(w, r, http.StatusNotFound, "NotFound", "unknown admin endpoint")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			s.fail(w, r, http.StatusMethodNotAllowed, "MethodNotAllowed", "only POST is supported")
			return
		}

		values := r.Header.Values("Authorization")
		scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		actual := sha256.Sum256([]byte(token))
		if len(values) != 1 || !ok || !strings.EqualFold(scheme, "Bearer") ||
			token == "" || strings.ContainsAny(token, " \t") ||
			subtle.ConstantTimeCompare(actual[:], digest[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			s.fail(w, r, http.StatusUnauthorized, "Unauthorized", "invalid admin credentials")
			return
		}

		if r.URL.ForceQuery || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			s.fail(w, r, http.StatusBadRequest, "InvalidArgument", "purge accepts an empty POST without parameters")
			return
		}
		if s.cache == nil {
			s.fail(w, r, http.StatusConflict, "CacheDisabled", "disk cache is disabled")
			return
		}
		if err := s.cache.Purge(); err != nil {
			if errors.Is(err, cache.ErrPurgeInProgress) {
				s.fail(w, r, http.StatusConflict, "PurgeInProgress", "another purge is switching the cache")
				return
			}
			slog.Error("cache purge failed", "error", err)
			s.fail(w, r, http.StatusInternalServerError, "PurgeFailed", "could not switch the cache generation")
			return
		}

		slog.Info("processed disk cache purged")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"status":"purged","scope":"processed_disk_cache","cleanup":"scheduled"}`+"\n")
	})
}
