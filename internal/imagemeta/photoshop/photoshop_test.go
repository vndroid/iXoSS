package photoshop

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func block(id string, name []byte, data []byte) []byte {
	var b bytes.Buffer
	b.Write(ps3BlockHeader)
	b.WriteString(id)
	b.Write(name)
	binary.Write(&b, binary.BigEndian, uint32(len(data))) //nolint:errcheck
	b.Write(data)
	return b.Bytes()
}

func ps3(blocks ...[]byte) []byte {
	return append(append([]byte(nil), ps3Header...), bytes.Join(blocks, nil)...)
}

func TestParseNames(t *testing.T) {
	for _, tc := range []struct {
		label string
		name  []byte
	}{
		{"empty", []byte{0, 0}},
		// One character: two bytes, already even.
		{"odd length", []byte{1, 'A'}},
		// Two characters: three bytes, padded to four.
		{"even length", []byte{2, 'A', 'B', 0}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			m := PhotoshopMap{}
			Parse(ps3(block(IptcKey, tc.name, []byte("iptc")), block(ResolutionKey, []byte{0, 0}, []byte("res!"))), m)
			if string(m[IptcKey]) != "iptc" || string(m[ResolutionKey]) != "res!" {
				t.Fatalf("parsed %q", m)
			}
		})
	}
}

// A block cut off inside its name used to index past the end of the buffer.
func TestParseTruncatedNameDoesNotPanic(t *testing.T) {
	good := block(IptcKey, []byte{0, 0}, []byte("iptc"))
	for _, tail := range [][]byte{
		// Header and ID, then a name whose bytes never contain a zero and
		// leave one byte over: the old two-byte loop read past the end.
		append([]byte("8BIM\x04\x04"), bytes.Repeat([]byte{0xff}, 7)...),
		// Name length claims more bytes than remain.
		append([]byte("8BIM\x04\x04\x40"), bytes.Repeat([]byte{'x'}, 5)...),
	} {
		m := PhotoshopMap{}
		Parse(ps3(good, tail), m)
		if string(m[IptcKey]) != "iptc" {
			t.Fatalf("blocks before the truncation were lost: %q", m)
		}
	}
}

func TestDumpRoundTrips(t *testing.T) {
	m := PhotoshopMap{IptcKey: []byte("iptc data")}
	out := PhotoshopMap{}
	Parse(m.Dump(), out)
	if string(out[IptcKey]) != "iptc data" {
		t.Fatalf("round trip: %q", out)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(ps3(block(IptcKey, []byte{0, 0}, []byte("iptc"))))
	f.Add(ps3([]byte("8BIM\x04\x04\xff\xff\xff\xff\xff\xff\xff")))
	f.Add([]byte("Photoshop 3.0\x008BIM"))
	f.Fuzz(func(t *testing.T, data []byte) {
		Parse(data, PhotoshopMap{})
	})
}
