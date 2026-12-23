package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestShutdownGraceCoversTheProcessTimeout(t *testing.T) {
	for timeout, want := range map[time.Duration]time.Duration{
		0:                15 * time.Second,
		5 * time.Second:  15 * time.Second,
		20 * time.Second: 25 * time.Second,
		time.Minute:      65 * time.Second,
	} {
		if got := shutdownGrace(timeout); got != want {
			t.Errorf("shutdownGrace(%v) = %v, want %v", timeout, got, want)
		}
	}
}

// serve starts h on a loopback port and returns the server and its URL.
func serve(t *testing.T, h http.Handler) (*http.Server, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	return srv, "http://" + ln.Addr().String()
}

// A request still running when the grace ends is still inside libvips, which
// must then not be shut down under it.
func TestStopServersReportsARequestLeftRunning(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	srv, url := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.Get(url); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	drained, err := stopServers(ctx, srv, nil, nil)
	if drained || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("drained = %v, err = %v; want a running request reported", drained, err)
	}
	close(release)
	<-done
}

func TestStopServersDrainsIdleServers(t *testing.T) {
	image, _ := serve(t, http.NotFoundHandler())
	admin, _ := serve(t, http.NotFoundHandler())
	metrics, _ := serve(t, http.NotFoundHandler())
	drained, err := stopServers(context.Background(), image, admin, metrics)
	if !drained || err != nil {
		t.Errorf("drained = %v, err = %v; want idle servers drained", drained, err)
	}
}
