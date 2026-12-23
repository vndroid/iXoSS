package env

import (
	"strings"
	"testing"
)

// A configuration error points at iXoSS's table of variables. imgproxy's
// options page, which it used to link, has no entry for an IXOSS_ variable.
func TestParseErrorLinksIXoSSConfiguration(t *testing.T) {
	t.Setenv("IXOSS_TEST_NUMBER", "many")
	d, n := Int("IXOSS_TEST_NUMBER"), 0
	err := d.Parse(&n)
	if err == nil {
		t.Fatal("a value that does not parse was accepted")
	}
	if msg := err.Error(); !strings.Contains(msg, "IXOSS_TEST_NUMBER") ||
		!strings.Contains(msg, "https://github.com/vndroid/iXoSS#configuration") ||
		strings.Contains(msg, "imgproxy") {
		t.Errorf("error %q, want one naming the variable and linking iXoSS's configuration", msg)
	}
}

func TestParseTreatsEmptyAsUnset(t *testing.T) {
	t.Setenv("IXOSS_TEST_NUMBER", " ")
	d, n := Int("IXOSS_TEST_NUMBER"), 7
	if err := d.Parse(&n); err != nil || n != 7 {
		t.Errorf("empty value: n = %d, err = %v; want the default kept", n, err)
	}
}
