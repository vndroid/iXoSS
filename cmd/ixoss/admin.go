package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type adminConfig struct {
	addr   string
	digest [sha256.Size]byte
}

func loadAdminConfig(cacheDir string) (adminConfig, error) {
	addr := strings.TrimSpace(env("IXOSS_ADMIN_BIND", ""))
	value := strings.TrimSpace(env("IXOSS_ADMIN_TOKEN_SHA256", ""))
	path := env("IXOSS_ADMIN_TOKEN_SHA256_FILE", "")

	cfg := adminConfig{addr: addr}
	switch {
	case addr == "" && value == "" && path == "":
		return cfg, nil
	case addr == "":
		return cfg, errors.New("admin credentials require IXOSS_ADMIN_BIND")
	case (value == "") == (path == ""):
		return cfg, errors.New("set exactly one of IXOSS_ADMIN_TOKEN_SHA256 and IXOSS_ADMIN_TOKEN_SHA256_FILE")
	case cacheDir == "":
		return cfg, errors.New("IXOSS_ADMIN_BIND requires IXOSS_CACHE_DIR")
	}

	if path != "" {
		info, err := os.Stat(path)
		if err != nil {
			return cfg, fmt.Errorf("stat IXOSS_ADMIN_TOKEN_SHA256_FILE: %w", err)
		}
		if !info.Mode().IsRegular() {
			return cfg, errors.New("IXOSS_ADMIN_TOKEN_SHA256_FILE must name a regular file")
		}
		file, err := os.Open(path)
		if err != nil {
			return cfg, fmt.Errorf("read IXOSS_ADMIN_TOKEN_SHA256_FILE: %w", err)
		}
		defer file.Close()
		content, err := io.ReadAll(io.LimitReader(file, 257))
		if err != nil {
			return cfg, fmt.Errorf("read IXOSS_ADMIN_TOKEN_SHA256_FILE: %w", err)
		}
		if len(content) > 256 {
			return cfg, errors.New("IXOSS_ADMIN_TOKEN_SHA256_FILE is too large")
		}
		value = strings.TrimSpace(string(content))
	}
	if len(value) != hex.EncodedLen(len(cfg.digest)) {
		return cfg, errors.New("admin token SHA-256 must contain 64 hexadecimal characters")
	}
	if _, err := hex.Decode(cfg.digest[:], []byte(value)); err != nil {
		return cfg, errors.New("admin token SHA-256 must contain 64 hexadecimal characters")
	}
	return cfg, nil
}
