// Derived from imgproxy (Copyright imgproxy contributors), Apache-2.0.
// Modified by iXoSS, including import paths and/or implementation.
// See LICENSE-imgproxy, NOTICE and third_party/imgproxy/UPSTREAM.json.

package security

import (
	"fmt"

	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/options/keys"
)

// Checker represents the security package instance
type Checker struct {
	config *Config
}

// New creates a new Security instance
func New(config *Config) (*Checker, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}

	return &Checker{
		config: config,
	}, nil
}

// MaxSrcResolution returns the maximum allowed source image resolution
func (s *Checker) MaxSrcResolution(o *options.Options) int {
	return o.GetInt(keys.MaxSrcResolution, s.config.MaxSrcResolution)
}

// MaxAnimationFrames returns the maximum allowed animation frames
func (s *Checker) MaxAnimationFrames(o *options.Options) int {
	return o.GetInt(keys.MaxAnimationFrames, s.config.MaxAnimationFrames)
}

// MaxAnimationFrameResolution returns the maximum allowed animation frame resolution
func (s *Checker) MaxAnimationFrameResolution(o *options.Options) int {
	return o.GetInt(
		keys.MaxAnimationFrameResolution,
		s.config.MaxAnimationFrameResolution,
	)
}

// MaxResultDimension returns the maximum allowed result image dimension
func (s *Checker) MaxResultDimension(o *options.Options) int {
	return o.GetInt(keys.MaxResultDimension, s.config.MaxResultDimension)
}

// CheckAnimationFrames refuses a source with more frames than the cap allows.
//
// Separate from CheckDimensions for two reasons. It has to run *before* the
// frames are loaded, because the alternative is what this replaced: the pipeline
// loaded the first MaxAnimationFrames of them and carried on, so a 500-frame GIF
// came back as a well-formed 300-frame animation with nothing to say it had been
// cut. And the pixel check cannot catch that, because the frame count it
// multiplies by is the *loaded* one — truncating first makes the product check
// pass trivially, every time.
//
// Refusing is what OSS does with a source past its limits, and it is the only
// answer consistent with the info endpoint, which reports the source's real
// frame count. Two endpoints disagreeing about how long an animation is would be
// worse than either answer on its own.
//
// Only animated *output* gets here. The same GIF asked for as JPEG or AVIF drops
// its animation on a different path and is unaffected.
func (s *Checker) CheckAnimationFrames(o *options.Options, frames int) error {
	if limit := s.MaxAnimationFrames(o); frames > limit {
		return newAnimationFramesError(frames, limit)
	}
	return nil
}

// MaxSrcBands is the most channels a source image may have: CMYK plus alpha.
//
// The pixel budget counts pixels, not bytes, and every band multiplies the
// memory each one takes. A TIFF can declare thousands of extra samples, so a
// source well inside MaxSrcResolution could still exhaust memory once decoded.
const MaxSrcBands = 5

// CheckBands refuses a decoded source with more bands than MaxSrcBands. Call it
// after a libvips load, which reads the band count from the header without
// decoding pixels.
func CheckBands(bands int) error {
	if bands > MaxSrcBands {
		return newImageResolutionError(fmt.Sprintf(
			"Source image has %d bands, limit is %d", bands, MaxSrcBands))
	}
	return nil
}

// CheckDimensions checks if the given dimensions are within the allowed limits
func (s *Checker) CheckDimensions(o *options.Options, width, height, frames int) error {
	frames = max(frames, 1)

	maxFrameRes := s.MaxAnimationFrameResolution(o)

	// The frame limit is an additional bound, not a replacement: imgproxy
	// returned here, letting 300 frames each under the frame limit add up to
	// far more than MaxSrcResolution.
	if frames > 1 && maxFrameRes > 0 && exceedsPixelLimit(width, height, 1, maxFrameRes) {
		return newImageResolutionError("Source image frame resolution is too big")
	}

	if exceedsPixelLimit(width, height, frames, s.MaxSrcResolution(o)) {
		return newImageResolutionError("Source image resolution is too big")
	}

	return nil
}

// CheckResultDimensions refuses an output larger than the source pixel budget.
//
// The source checks bound what is decoded, not what a request asks for: a
// 1x65536 strip padded to 65536x65536 passes every source limit and still asks
// libvips for four billion pixels. Output is held to the same budget as input,
// counting every frame of an animation.
func (s *Checker) CheckResultDimensions(o *options.Options, width, height, frames int) error {
	frames = max(frames, 1)
	limit := s.MaxSrcResolution(o)
	if exceedsPixelLimit(width, height, frames, limit) {
		return newResultResolutionError(width, height, frames, limit)
	}
	return nil
}

// Compare by division before multiplication: dimensions and frame counts come
// from untrusted headers, and a wrapped product could pass the pixel budget.
func exceedsPixelLimit(width, height, frames, limit int) bool {
	if width <= 0 || height <= 0 || frames <= 0 || limit <= 0 {
		return true
	}
	if width > limit/height {
		return true
	}
	return frames > limit/(width*height)
}
