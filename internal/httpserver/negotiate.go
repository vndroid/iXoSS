package httpserver

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/options/keys"
)

// negotiatedFormats are the candidates for `format,auto`, best first.
//
// AVIF before WebP because it is both smaller and, at 95% global support
// (caniuse), no longer the narrower target. JPEG XL is deliberately absent: at
// ~15% support, with Chrome behind a flag and Edge not supporting it at all,
// serving it from `auto` would mean encoding a format almost nobody can read —
// and it is the slowest of the three to produce. Ask for it explicitly with
// `format,jxl` if you want it.
var negotiatedFormats = []struct {
	mime string
	typ  imagetype.Type
	key  string
}{
	{"image/avif", imagetype.AVIF, keys.PreferAvif},
	{"image/webp", imagetype.WEBP, keys.PreferWebP},
}

// negotiation is what format,auto comes to for one client: the format for a
// still image, and the one for an animation. Unknown means that no modern format
// will do. They differ where the client likes AVIF best, which holds stills only.
type negotiation struct{ still, animated imagetype.Type }

// applyAutoFormat sets the preference flags for the negotiated formats. The
// pipeline, which knows whether the image is animated, passes over AVIF if so.
func applyAutoFormat(o *options.Options, n negotiation) {
	for _, f := range negotiatedFormats {
		if f.typ == n.still || f.typ == n.animated {
			o.Set(f.key, true)
		}
	}
}

// negotiateFormat returns the supported modern formats with the highest client
// quality. Ties use the server preference order in negotiatedFormats.
func negotiateFormat(accept string, supports func(imagetype.Type) bool) negotiation {
	var best negotiation
	var stillQ, animatedQ float64
	for _, f := range negotiatedFormats {
		q := mimeQuality(accept, f.mime)
		if !supports(f.typ) {
			continue
		}
		if q > stillQ {
			best.still, stillQ = f.typ, q
		}
		if q > animatedQ && f.typ.SupportsAnimationSave() {
			best.animated, animatedQ = f.typ, q
		}
	}
	return best
}

// mimeQuality returns the highest valid quality for an exact media type.
// Wildcards are deliberately ignored: */* is not evidence that a client can
// decode AVIF. A malformed q value makes that media range unacceptable.
func mimeQuality(accept, mime string) float64 {
	best := 0.0
	for part := range strings.SplitSeq(accept, ",") {
		pieces := strings.Split(part, ";")
		if !strings.EqualFold(strings.TrimSpace(pieces[0]), mime) {
			continue
		}
		q := 1.0
		for _, param := range pieces[1:] {
			key, val, ok := strings.Cut(strings.TrimSpace(param), "=")
			if !ok || !strings.EqualFold(key, "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
			if err != nil || parsed < 0 || parsed > 1 {
				q = 0
			} else {
				q = parsed
			}
			break
		}
		if q > best {
			best = q
		}
	}
	return best
}

// acceptKey names a negotiation in the cache key. A client that takes AVIF
// nearly always takes WebP too, so that case has the plain name: the results
// cached before the two were told apart stay in use.
func acceptKey(n negotiation) string {
	switch {
	case n.still == imagetype.Unknown:
		return "source"
	case n.animated == imagetype.Unknown:
		return n.still.Mime() + ";stills-only"
	}
	return n.still.Mime()
}

// varyOnAccept marks a response as depending on the Accept header, so shared
// caches downstream do not serve an AVIF to a client that cannot read it.
func varyOnAccept(w http.ResponseWriter) {
	w.Header().Add("Vary", "Accept")
}

// autoFallbackFormat is what format,auto writes into the options bag when the
// client accepted no modern format: the source's own format, so a JPEG comes
// back a JPEG instead of falling through to a process-wide preference. Where the
// request cuts transparent parts out of the image, a source format that cannot
// hold them gives way to PNG, which every client reads.
//
// It returns Unknown — meaning "leave the format unset and let the pipeline
// choose" — when this build cannot write that format. Pinning a format the
// saver does not have turns an ordinary request into a 422 from
// determineOutputFormat, and the case is not hypothetical: libheif decodes AVIF
// on a stock Debian or Ubuntu build but cannot encode it without the aomenc
// plugin, so `format,auto` with a plain `Accept: */*` on an AVIF source would
// fail for every browser.
func autoFallbackFormat(source imagetype.Type, cutsTransparency bool, supports func(imagetype.Type) bool) imagetype.Type {
	if cutsTransparency && !source.SupportsAlpha() && supports(imagetype.PNG) {
		return imagetype.PNG
	}
	if source != imagetype.Unknown && supports(source) {
		return source
	}
	return imagetype.Unknown
}
