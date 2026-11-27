package iptc

import (
	"testing"
)

// Cases from imgproxy v4.0.25 (f62ffd29): a declared dataset length larger than
// the remaining data is an error. An 8-byte length with the high bit set used to
// turn negative as an int and panic.
func TestParse(t *testing.T) {
	key := TagKey{RecordID: 2, TagID: 80}

	for _, tt := range []struct {
		name    string
		in      string
		want    []string
		wantErr bool
	}{
		{name: "short dataset", in: "\x1c\x02\x50\x00\x03abc", want: []string{"abc"}},
		{
			name: "four-byte size followed by another dataset",
			in:   "\x1c\x02\x50\x80\x04\x00\x00\x00\x03abc\x1c\x02\x50\x00\x03def",
			want: []string{"abc", "def"},
		},
		{
			name: "eight-byte size followed by another dataset",
			in:   "\x1c\x02\x50\x80\x08\x00\x00\x00\x00\x00\x00\x00\x03abc\x1c\x02\x50\x00\x03def",
			want: []string{"abc", "def"},
		},
		{name: "oversized short size", in: "\x1c\x02\x50\x00\x0aabc", wantErr: true},
		{name: "oversized four-byte size", in: "\x1c\x02\x50\x80\x04\xff\xff\xff\xff\x00\x00\x00\x00", wantErr: true},
		{
			name:    "oversized eight-byte size",
			in:      "\x1c\x02\x50\x80\x08\x80\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00",
			wantErr: true,
		},
		{name: "truncated four-byte size", in: "\x1c\x02\x50\x80\x04\x00\x00\x00", wantErr: true},
		{name: "truncated eight-byte size", in: "\x1c\x02\x50\x80\x08\x00\x00\x00\x00\x00\x00\x00", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := IptcMap{}
			err := Parse([]byte(tt.in), m)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("no error, parsed %v", m)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(m[key]) != len(tt.want) {
				t.Fatalf("got %d values, want %d", len(m[key]), len(tt.want))
			}
			for i, want := range tt.want {
				if got := string(m[key][i].Raw); got != want {
					t.Errorf("value %d: got %q, want %q", i, got, want)
				}
			}
		})
	}
}
