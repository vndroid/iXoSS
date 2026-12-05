package httpserver

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"github.com/vndroid/iXoSS/internal/imagedata"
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
	var body io.WriterTo = obj
	info, _ := imageinfo.Read(bytes.NewReader(header), obj.Size)
	if info != nil {
		width, height = info.ImageWidth, info.ImageHeight
	}
	if chain.NeedsSourceSize() && (width <= 0 || height <= 0) {
		// Formats without a header parser need a metadata load, not a transcode.
		// Keep the original bytes for transmission because ReadAll consumes obj.
		if err := s.acquireWithin(r.Context()); err != nil {
			s.failBusy(w, r)
			return true
		}
		width, height, err = s.measure(obj)
		if err != nil {
			var big errSourceTooLarge
			if errors.As(err, &big) {
				s.failTooLarge(w, r, big)
				return true
			}
			return false
		}
		// Measuring consumed the object. Reopen rather than keep the bytes in
		// memory while a client downloads them without holding a slot.
		again, err := s.src.Open(r.Context(), r.URL.Path)
		if err != nil {
			s.failSource(w, r, err)
			return true
		}
		defer again.Close()
		if again.Size != obj.Size || again.ModTime != obj.ModTime {
			return false
		}
		body = again
	}
	if !chain.MatchesOriginal(width, height, format, negotiated) {
		return false
	}
	if s.cfg.HeaderChecker != nil && width > 0 && height > 0 {
		// No animation frames are decoded, but preserve the source pixel limit.
		if err := s.cfg.HeaderChecker.CheckDimensions(options.New(), width, height, 1); err != nil {
			s.failProcess(w, r, err)
			return true
		}
	}
	s.writeOriginal(w, r, &obj.Info, format.Mime(), body)
	return true
}

// measure reads obj for its dimensions and releases the processing slot the
// caller acquired.
func (s *Server) measure(obj *source.Object) (int, int, error) {
	defer s.release()
	data, err := readAll(obj, s.cfg.MaxSourceBytes)
	if err != nil {
		return 0, 0, err
	}
	src, err := imagedata.NewFromBytes(data)
	if err != nil {
		return 0, 0, err
	}
	defer src.Close()
	return s.sourceSize(data, src)
}
