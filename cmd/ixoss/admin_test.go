package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestAdminConfigTokenSources(t *testing.T) {
	digest := sha256.Sum256([]byte("test credential"))
	hash := fmt.Sprintf("%x", digest)
	path := filepath.Join(t.TempDir(), "digest")
	if err := os.WriteFile(path, []byte(hash+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, bind, value, path, cache string
		invalid                        bool
	}{
		{name: "disabled"},
		{name: "env", bind: "127.0.0.1:9091", value: hash, cache: "/cache"},
		{name: "file", bind: "127.0.0.1:9091", path: path, cache: "/cache"},
		{name: "both", bind: "127.0.0.1:9091", value: hash, path: path, cache: "/cache", invalid: true},
		{name: "no bind", value: hash, cache: "/cache", invalid: true},
		{name: "no digest", bind: "127.0.0.1:9091", cache: "/cache", invalid: true},
		{name: "no cache", bind: "127.0.0.1:9091", value: hash, invalid: true},
		{name: "invalid hex", bind: "127.0.0.1:9091", value: hash[:63] + "z", cache: "/cache", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("IXOSS_ADMIN_BIND", tc.bind)
			t.Setenv("IXOSS_ADMIN_TOKEN_SHA256", tc.value)
			t.Setenv("IXOSS_ADMIN_TOKEN_SHA256_FILE", tc.path)
			cfg, err := loadAdminConfig(tc.cache)
			if (err != nil) != tc.invalid {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.invalid && (cfg.addr != tc.bind || (tc.bind != "" && cfg.digest != digest)) {
				t.Fatal("incorrect admin configuration")
			}
		})
	}
}
