// Derived from imgproxy (Copyright imgproxy contributors), Apache-2.0.
// Modified by iXoSS, including import paths and/or implementation.
// See LICENSE-imgproxy, NOTICE and third_party/imgproxy/UPSTREAM.json.

package security

import (
	"context"
	"fmt"
	"net/http"

	"github.com/vndroid/iXoSS/internal/errctx"
)

type (
	SignatureError       struct{ *errctx.TextError }
	ImageResolutionError struct{ *errctx.TextError }
	AnimationFramesError struct{ *errctx.TextError }
)

// newAnimationFramesError reports a source animation longer than the cap.
//
// The public message carries both numbers, unlike its resolution sibling which
// says only "Invalid source image". Nothing is given away by that: the frame
// count is exactly what `image/info` returns for the same object, and the caller
// cannot act on "invalid" — they can act on "this is 500 frames and the limit is
// 300".
func newAnimationFramesError(frames, limit int) error {
	msg := fmt.Sprintf("Source animation has %d frames, limit is %d", frames, limit)

	return AnimationFramesError{errctx.NewTextError(
		msg,
		1,
		errctx.WithStatusCode(http.StatusUnprocessableEntity),
		errctx.WithPublicMessage(msg),
		errctx.WithShouldReport(false),
	)}
}

// The errors link iXoSS's README. imgproxy's site, which they pointed at,
// documents a URL grammar and variables iXoSS does not have.
const (
	signingDocsURL = "https://github.com/vndroid/iXoSS#request-signing"
	limitsDocsURL  = "https://github.com/vndroid/iXoSS#configuration"
)

func newSignatureError(msg string) error {
	return SignatureError{errctx.NewTextError(
		msg,
		1,
		errctx.WithStatusCode(http.StatusForbidden),
		errctx.WithPublicMessage("Forbidden"),
		errctx.WithShouldReport(false),
		errctx.WithDocsURL(signingDocsURL),
	)}
}

func newMalformedSignatureError(ctx context.Context) error {
	msg := "The signature appears to be a processing option. The signature section should always be present in the URL."

	return SignatureError{errctx.NewTextError(
		msg,
		1,
		errctx.WithStatusCode(http.StatusForbidden),
		errctx.WithPublicMessage(msg),
		errctx.WithShouldReport(false),
		errctx.WithDocsURL(errctx.DocsBaseURL(ctx, signingDocsURL)),
	)}
}

// newResultResolutionError reports a requested output over the pixel budget.
// Unlike a source that is too large, the caller can fix this by asking for a
// smaller result, so the public message says what was asked for.
func newResultResolutionError(width, height, frames, limit int) error {
	msg := fmt.Sprintf("Result image of %dx%d", width, height)
	if frames > 1 {
		msg += fmt.Sprintf(" with %d frames", frames)
	}
	msg += fmt.Sprintf(" exceeds the limit of %d pixels", limit)
	return ImageResolutionError{errctx.NewTextError(
		msg,
		1,
		errctx.WithStatusCode(http.StatusUnprocessableEntity),
		errctx.WithPublicMessage(msg),
		errctx.WithShouldReport(false),
	)}
}

func newImageResolutionError(msg string) error {
	return ImageResolutionError{errctx.NewTextError(
		msg,
		1,
		errctx.WithStatusCode(http.StatusUnprocessableEntity),
		errctx.WithPublicMessage("Invalid source image"),
		errctx.WithShouldReport(false),
		errctx.WithDocsURL(limitsDocsURL),
	)}
}
