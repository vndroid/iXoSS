package env

import "testing"

// A wildcard must not reach into the query string or fragment: otherwise
// http://*.mycdn.dev/ also matches http://evil.dev?.mycdn.dev/ (imgproxy 1d8e164).
func TestRegexpFromPatternWildcardStopsAtQueryAndFragment(t *testing.T) {
	re := RegexpFromPattern("http://*.mycdn.dev/")
	for _, ok := range []string{
		"http://images.mycdn.dev/a.jpg",
		"http://a-1.b-2.mycdn.dev/a.jpg",
		"http://.mycdn.dev/a.jpg",
	} {
		if !re.MatchString(ok) {
			t.Errorf("%q should match", ok)
		}
	}
	for _, bad := range []string{
		"http://images.dev?.mycdn.dev/a.jpg",
		"http://images.dev#.mycdn.dev/a.jpg",
		"http://images/x.mycdn.dev/a.jpg",
		"https://images.mycdn.dev/a.jpg",
	} {
		if re.MatchString(bad) {
			t.Errorf("%q must not match", bad)
		}
	}
}
