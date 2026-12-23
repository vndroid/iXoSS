package main

import (
	"log/slog"
	"os"
	"strings"
	"testing"
)

func TestEnvReaderRefusesWhatDoesNotParse(t *testing.T) {
	t.Setenv("IXOSS_TEST_INT", "10G")
	t.Setenv("IXOSS_TEST_BOOL", "yes")
	t.Setenv("IXOSS_TEST_EMPTY", " ")

	var ev envReader
	if got := ev.int("IXOSS_TEST_INT", 7); got != 7 {
		t.Errorf("bad integer gave %d, want the default", got)
	}
	ev.bool("IXOSS_TEST_BOOL", false)
	if got := ev.int("IXOSS_TEST_EMPTY", 3); got != 3 {
		t.Errorf("empty value gave %d, want the default", got)
	}
	if got := ev.bool("IXOSS_TEST_UNSET", true); !got {
		t.Error("unset boolean did not keep its default")
	}

	err := ev.err()
	if err == nil {
		t.Fatal("no error for values that do not parse")
	}
	for _, name := range []string{"IXOSS_TEST_INT", "IXOSS_TEST_BOOL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "IXOSS_TEST_EMPTY") {
		t.Errorf("an empty value was reported as an error: %q", err)
	}
}

func TestEnvReaderParses(t *testing.T) {
	t.Setenv("IXOSS_TEST_INT", "42")
	t.Setenv("IXOSS_TEST_BOOL", "false")

	var ev envReader
	if got := ev.int("IXOSS_TEST_INT", 7); got != 42 {
		t.Errorf("got %d, want 42", got)
	}
	if got := ev.bool("IXOSS_TEST_BOOL", true); got {
		t.Error("got true, want false")
	}
	if err := ev.err(); err != nil {
		t.Errorf("valid values: %v", err)
	}
}

func TestLogLevel(t *testing.T) {
	for v, want := range map[string]slog.Level{
		"":        slog.LevelInfo,
		"info":    slog.LevelInfo,
		"DEBUG":   slog.LevelDebug,
		" Warn ":  slog.LevelWarn,
		"error":   slog.LevelError,
		"debug\n": slog.LevelDebug,
	} {
		t.Setenv("IXOSS_LOG_LEVEL", v)
		if got, err := logLevel(); err != nil || got != want {
			t.Errorf("IXOSS_LOG_LEVEL=%q: %v, %v; want %v", v, got, err, want)
		}
	}

	t.Setenv("IXOSS_LOG_LEVEL", "verbose")
	if _, err := logLevel(); err == nil {
		t.Error("an unknown level was accepted")
	}

	os.Unsetenv("IXOSS_LOG_LEVEL")
	if got, err := logLevel(); err != nil || got != slog.LevelInfo {
		t.Errorf("unset: %v, %v; want info", got, err)
	}
}

// IXOSS_BIND= used to listen on a port the system picked, which the startup
// log did not even show.
func TestEnvReaderStringKeepsItsDefaultWhenEmpty(t *testing.T) {
	var ev envReader
	for _, v := range []string{"", " "} {
		t.Setenv("IXOSS_TEST_ADDR", v)
		if got := ev.str("IXOSS_TEST_ADDR", ":8080"); got != ":8080" {
			t.Errorf("IXOSS_TEST_ADDR=%q gave %q, want the default", v, got)
		}
	}
	t.Setenv("IXOSS_TEST_ADDR", "127.0.0.1:9000")
	if got := ev.str("IXOSS_TEST_ADDR", ":8080"); got != "127.0.0.1:9000" {
		t.Errorf("got %q, want the value set", got)
	}
	os.Unsetenv("IXOSS_TEST_ADDR")
	if got := ev.str("IXOSS_TEST_ADDR", ":8080"); got != ":8080" {
		t.Errorf("unset gave %q, want the default", got)
	}
	if err := ev.err(); err != nil {
		t.Errorf("a string reported an error: %v", err)
	}
}
