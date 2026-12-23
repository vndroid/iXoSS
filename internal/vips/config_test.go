package vips

import (
	"strings"
	"testing"
)

// An empty value keeps the default, as it does for every other IXOSS_ number
// and switch; VAR= is how Compose files leave a setting unset.
func TestLoadConfigFromEnvTreatsEmptyAsUnset(t *testing.T) {
	for _, name := range []string{"IXOSS_AVIF_SPEED", "IXOSS_PNG_QUANTIZE", "IXOSS_WEBP_PRESET"} {
		t.Setenv(name, "")
	}
	t.Setenv("IXOSS_JXL_EFFORT", " ")

	c, err := LoadConfigFromEnv(nil)
	if err != nil {
		t.Fatalf("empty values stopped the load: %v", err)
	}
	if def := NewDefaultConfig(); *c != def {
		t.Errorf("empty values changed the config: got %+v, want %+v", *c, def)
	}
}

func TestLoadConfigFromEnvRefusesWhatDoesNotParse(t *testing.T) {
	t.Setenv("IXOSS_AVIF_SPEED", "fast")
	t.Setenv("IXOSS_PNG_QUANTIZE", "yes")
	t.Setenv("IXOSS_WEBP_PRESET", "nope")

	_, err := LoadConfigFromEnv(nil)
	if err == nil {
		t.Fatal("values that do not parse were accepted")
	}
	for _, name := range []string{"IXOSS_AVIF_SPEED", "IXOSS_PNG_QUANTIZE", "IXOSS_WEBP_PRESET"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}
