package httpserver

import (
	"bytes"
	"context"
	"net/http"

	"github.com/vndroid/iXoSS/internal/imageinfo"
	"github.com/vndroid/iXoSS/internal/imagetype"
	"github.com/vndroid/iXoSS/internal/options"
	"github.com/vndroid/iXoSS/internal/ossprocess"
	"github.com/vndroid/iXoSS/internal/source"
)

// tryServeOriginal runs only after a disk cache miss. Returning false leaves
// processing unchanged when the request changes the image or cannot be proven
// to be an identity operation. The opened object is reused for transmission.
func (s *Server) tryServeOriginal(w http.ResponseWriter, r *http.Request, chain *ossprocess.Chain, negotiated imagetype.Type) bool {
	obj, err := s.src.Open(r.Context(), r.URL.Path)
	if err != nil {
		s.failSource(w, r, err)
		return true
	}
	defer obj.Close()
	if overLimit(obj.Size, s.cfg.MaxSourceBytes) {
		s.failTooLarge(w, r, errSourceTooLarge{size: obj.Size, limit: s.cfg.MaxSourceBytes})
		return true
	}
	header, err := obj.Peek(imageinfo.HeaderBytes)
	if err != nil {
		s.failSource(w, r, err)
		return true
	}
	format, err := imagetype.Detect(bytes.NewReader(header), "", "")
	if err != nil || !chain.PreservesOriginalFormat(format, negotiated) {
		return false
	}
	var width, height int
	var turned bool
	info, _ := imageinfo.Read(bytes.NewReader(header), obj.Size)
	if info != nil {
		width, height, turned = info.ImageWidth, info.ImageHeight, sidesSwapped(info)
	}
	bound := s.maxResultDimension()
	if (chain.NeedsSourceSize() || bound > 0) && (width <= 0 || height <= 0) {
		// Formats without a header parser need a metadata load, not a transcode.
		// It reads obj in place, so the bytes measured are the bytes sent.
		ctx, cancel := s.processingContext(r.Context())
		defer cancel()
		h, busy := s.acquire(ctx, "measure "+r.URL.Path)
		if busy != nil {
			s.failBusy(w, r)
			return true
		}
		width, height, turned, err = s.measure(ctx, h, obj)
		if err != nil {
			if ctx.Err() != nil {
				s.failProcess(w, r, ctx.Err())
				return true
			}
			return false
		}
	}
	if !chain.MatchesOriginal(width, height, format, negotiated) {
		return false
	}
	// Shown on its side, the image has the other proportions, unless
	// IXOSS_AUTO_ROTATE is off. Only a chain that changes nothing either way is
	// sure to change nothing.
	if turned && !chain.MatchesOriginal(height, width, format, negotiated) {
		return false
	}
	// Only the processor scales a result down to IXOSS_MAX_RESULT_DIMENSION.
	if bound > 0 && max(width, height) > bound {
		return false
	}
	if s.cfg.HeaderChecker != nil && width > 0 && height > 0 {
		// No animation frames are decoded, but preserve the source pixel limit.
		if err := s.cfg.HeaderChecker.CheckDimensions(options.New(), width, height, 1); err != nil {
			s.failProcess(w, r, err)
			return true
		}
	}
	s.writeOriginal(w, r, obj, format.Mime())
	return true
}

// measure reads obj's dimensions in place and releases h, the processing slot
// the caller acquired.
func (s *Server) measure(ctx context.Context, h *hold, obj *source.Object) (width, height int, turned bool, err error) {
	defer s.release(h)
	data, err := newFileData(obj.Section(), obj.Size)
	if err != nil {
		return 0, 0, false, err
	}
	defer data.Close()
	return s.sourceSize(ctx, data)
}
