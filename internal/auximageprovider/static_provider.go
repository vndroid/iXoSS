// Derived from imgproxy (Copyright imgproxy contributors), Apache-2.0.
// Modified by iXoSS, including import paths and/or implementation.
// See LICENSE-imgproxy, NOTICE and third_party/imgproxy/UPSTREAM.json.

package auximageprovider

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ReadStaticWatermark loads a single operator-configured watermark at startup.
func ReadStaticWatermark(c StaticConfig, maxBytes int64) ([]byte, error) {
	configured := 0
	for _, value := range []string{c.Base64Data, c.Path, c.URL} {
		if value != "" {
			configured++
		}
	}
	if configured == 0 {
		return nil, nil
	}
	if configured > 1 {
		return nil, errors.New("set only one of IXOSS_WATERMARK_DATA, IXOSS_WATERMARK_PATH and IXOSS_WATERMARK_URL")
	}

	r, err := openStaticWatermark(c)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	b, err := io.ReadAll(io.LimitReader(r, min(maxBytes, math.MaxInt64-1)+1))
	if err != nil {
		return nil, fmt.Errorf("read fixed watermark: %w", err)
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("fixed watermark exceeds %d bytes", maxBytes)
	}
	if len(b) == 0 {
		return nil, errors.New("fixed watermark is empty")
	}
	return b, nil
}

func openStaticWatermark(c StaticConfig) (io.ReadCloser, error) {
	switch {
	case c.Base64Data != "":
		return io.NopCloser(base64.NewDecoder(base64.StdEncoding, strings.NewReader(c.Base64Data))), nil
	case c.Path != "":
		info, err := os.Stat(c.Path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("IXOSS_WATERMARK_PATH must name a regular file")
		}
		return os.Open(c.Path)
	default:
		u, err := url.Parse(c.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
			u.Hostname() == "" || u.User != nil || u.Fragment != "" {
			return nil, errors.New("IXOSS_WATERMARK_URL must be an absolute HTTP(S) URL without credentials or a fragment")
		}
		client := http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := client.Get(u.String())
		if err != nil {
			var requestErr *url.Error
			if errors.As(err, &requestErr) {
				err = requestErr.Err
			}
			return nil, fmt.Errorf("fetch fixed watermark: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("fixed watermark URL returned HTTP %d", resp.StatusCode)
		}
		return resp.Body, nil
	}
}
