package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/vndroid/iXoSS/internal/auximageprovider"
	"github.com/vndroid/iXoSS/internal/processing"
	"github.com/vndroid/iXoSS/internal/security"
)

func TestSignedMessage(t *testing.T) {
	tests := []struct {
		path  string
		chain string
		want  string
	}{
		{"/photo.jpg", "", "/ixoss-signature-v2\x0010:/photo.jpg0:"},
		{"/photo.jpg", "image/resize,w_800", "/ixoss-signature-v2\x0010:/photo.jpg18:image/resize,w_800"},
		{"/a/b/c.png", "image/info", "/ixoss-signature-v2\x0010:/a/b/c.png10:image/info"},
		{"//a///b.png", "image/info", "/ixoss-signature-v2\x008:/a/b.png10:image/info"},
	}

	for _, tt := range tests {
		if got := SignedMessage(tt.path, tt.chain); got != tt.want {
			t.Errorf("SignedMessage(%q, %q) = %q, want %q", tt.path, tt.chain, got, tt.want)
		}
	}
}

// recordingVerifier captures what the server asked it to check.
type recordingVerifier struct {
	enabled bool
	err     error

	gotSignature string
	gotMessage   string
	calls        int
}

func (v *recordingVerifier) SignatureEnabled() bool { return v.enabled }

func (v *recordingVerifier) VerifySignature(_ context.Context, signature, message string) error {
	v.calls++
	v.gotSignature = signature
	v.gotMessage = message
	return v.err
}

// New must drop a verifier that reports signing is unconfigured, so the
// unsigned deployment does not pay for — or answer 403 from — a check it never
// asked for.
func TestNewDropsADisabledVerifier(t *testing.T) {
	newServer := func(v SignatureVerifier) *Server {
		t.Helper()
		s, err := New(
			Config{Root: t.TempDir(), Verifier: v},
			func(auximageprovider.Provider) (*processing.Processor, error) { return nil, nil },
		)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}

	disabled := &recordingVerifier{enabled: false}
	s := newServer(disabled)
	if s.verifier != nil {
		t.Error("a disabled verifier was kept")
	}
	if err := s.verifySignature(httptest.NewRequest(http.MethodGet, "/photo.jpg", nil)); err != nil {
		t.Errorf("verifySignature: %v", err)
	}
	if disabled.calls != 0 {
		t.Errorf("a disabled verifier was called %d times", disabled.calls)
	}

	if s := newServer(&recordingVerifier{enabled: true}); s.verifier == nil {
		t.Error("an enabled verifier was dropped")
	}

	if s := newServer(nil); s.verifier != nil {
		t.Error("a nil verifier produced a non-nil check")
	}
}

func TestVerifySignatureMessage(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		wantSig string
		wantMsg string
	}{
		{
			name:    "path only",
			target:  "/photo.jpg?x-ixoss-signature=abc",
			wantSig: "abc",
			wantMsg: "/ixoss-signature-v2\x0010:/photo.jpg0:",
		},
		{
			name:    "path and chain",
			target:  "/photo.jpg?x-oss-process=image/resize,w_800&x-ixoss-signature=abc",
			wantSig: "abc",
			wantMsg: "/ixoss-signature-v2\x0010:/photo.jpg18:image/resize,w_800",
		},
		{
			name:    "signature first",
			target:  "/photo.jpg?x-ixoss-signature=abc&x-oss-process=image/info",
			wantSig: "abc",
			wantMsg: "/ixoss-signature-v2\x0010:/photo.jpg10:image/info",
		},
		{
			// Unrelated parameters are outside the signature on purpose: a
			// cache-buster is added by things that do not have the key.
			name:    "other parameters ignored",
			target:  "/photo.jpg?v=3&x-oss-process=image/info&utm_source=x&x-ixoss-signature=abc",
			wantSig: "abc",
			wantMsg: "/ixoss-signature-v2\x0010:/photo.jpg10:image/info",
		},
		{
			name:    "no signature supplied",
			target:  "/photo.jpg",
			wantSig: "",
			wantMsg: "/ixoss-signature-v2\x0010:/photo.jpg0:",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := &recordingVerifier{enabled: true}
			s := &Server{verifier: v}

			if err := s.verifySignature(httptest.NewRequest(http.MethodGet, tt.target, nil)); err != nil {
				t.Fatalf("verifySignature: %v", err)
			}
			if v.gotSignature != tt.wantSig {
				t.Errorf("signature = %q, want %q", v.gotSignature, tt.wantSig)
			}
			if v.gotMessage != tt.wantMsg {
				t.Errorf("message = %q, want %q", v.gotMessage, tt.wantMsg)
			}
		})
	}
}

func TestInvalidSignatureDoesNotRedirect(t *testing.T) {
	s := newLimitedServer(t, t.TempDir(), 1024)
	s.verifier = &recordingVerifier{enabled: true, err: errors.New("invalid signature")}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "//photo.jpg?x-ixoss-signature=invalid", nil))
	if w.Code != http.StatusForbidden || w.Header().Get("Location") != "" {
		t.Errorf("status=%d Location=%q", w.Code, w.Header().Get("Location"))
	}
}

// The message the server builds has to be the one cmd/sign would produce for the
// same URL, or every signed request fails. This pins the two together.
func TestSignedRequestVerifies(t *testing.T) {
	c := security.NewDefaultConfig()
	c.Keys = [][]byte{[]byte("the key")}
	c.Salts = [][]byte{[]byte("the salt")}

	checker, err := security.New(&c)
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{verifier: checker}

	target := "/photo.jpg?x-oss-process=image/resize,m_fill,w_200,h_200"
	sig, err := checker.Sign(SignedMessage("/photo.jpg", "image/resize,m_fill,w_200,h_200"))
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest(http.MethodGet, target+"&x-ixoss-signature="+sig, nil)
	if err := s.verifySignature(r); err != nil {
		t.Errorf("a correctly signed request was rejected: %v", err)
	}

	legacy, err := checker.Sign(target)
	if err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest(http.MethodGet, target+"&x-ixoss-signature="+legacy, nil)
	if err := s.verifySignature(r); err == nil {
		t.Error("a legacy signature was accepted")
	}

	// Same signature, one character of the chain changed.
	tampered := httptest.NewRequest(http.MethodGet,
		"/photo.jpg?x-oss-process=image/resize,m_fill,w_2000,h_200&x-ixoss-signature="+sig, nil)
	if err := s.verifySignature(tampered); err == nil {
		t.Error("a tampered chain was accepted")
	}
}

// A rejected signature answers 403 with a body that does not say which way it
// was wrong.
func TestFailSignatureIsOpaque(t *testing.T) {
	s := &Server{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/photo.jpg", nil)

	s.failSignature(w, r, errors.New("signature for /other.jpg, key #2"))

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
	if body := w.Body.String(); body != `{"Code":"AccessDenied","Message":"Forbidden"}` {
		t.Errorf("body = %s", body)
	}
}

// A proxy that keys on the last of two values would cache a result the
// signature never covered, so repeating either parameter is refused before
// the verifier runs.
func TestRepeatedSignedParametersAreRejected(t *testing.T) {
	s := newLimitedServer(t, t.TempDir(), 1024)
	v := &recordingVerifier{enabled: true}
	s.verifier = v
	for _, target := range []string{
		"/photo.jpg?x-oss-process=image/info&x-oss-process=image/resize,w_10&x-ixoss-signature=abc",
		"/photo.jpg?x-oss-process=&x-oss-process=image/info&x-ixoss-signature=abc",
		"/photo.jpg?x-ixoss-signature=abc&x-ixoss-signature=def",
		"/photo.jpg?x-oss-process=image/info&x%2Doss%2Dprocess=image/format,png&x-ixoss-signature=abc",
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", target, w.Code)
		}
	}
	if v.calls != 0 {
		t.Errorf("verifier ran %d times for rejected queries", v.calls)
	}

	// Other parameters may still repeat.
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/photo.jpg?v=1&v=2&x-ixoss-signature=abc", nil))
	if w.Code == http.StatusBadRequest {
		t.Errorf("repeated unrelated parameter rejected: %s", w.Body)
	}
}
