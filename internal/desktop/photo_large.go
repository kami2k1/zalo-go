package desktop

import (
	"image"
	"io"

	xdraw "golang.org/x/image/draw"
)

// Process only one full phone-sized decode at a time across the preview
// workers. A cancelled scroll must not start decoding another large photo.
var largePreviewSlot = make(chan struct{}, 1)

// Leave avatars, GIFs, 16-bit PNGs and other formats at the ordinary
// thumbnail limits. An extended still must also pass image.DecodeConfig.
func largeStillHeader(h []byte) bool {
	switch {
	case len(h) >= 3 && h[0] == 0xff && h[1] == 0xd8 && h[2] == 0xff:
		return true
	case len(h) >= 25 && string(h[:8]) == "\x89PNG\r\n\x1a\n":
		return h[24] <= 8
	case len(h) >= 30 && string(h[:4]) == "RIFF" && string(h[8:12]) == "WEBP":
		return !isAnimatedPhotoWebP(h)
	}
	return false
}

func readStaticPreview(r io.Reader, size int64, header []byte) ([]byte, error) {
	limit := previewMaxBytes
	if largeStillHeader(header) {
		limit = maxViewerBytes
	}
	if size > int64(limit) {
		return nil, errAttachmentTooLarge
	}
	// Large known responses can be read without a chain of growing buffers.
	if size > previewMaxBytes {
		data := make([]byte, int(size))
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		return data, nil
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if len(data) > limit {
		return nil, errAttachmentTooLarge
	}
	return data, err
}

// Scale straight from the decoder's YCbCr or RGB image. The first pass
// needs at most four times the output pixels, avoiding a
// second full-resolution NRGBA allocation for every 12–24 MP photograph.
func scalePhonePreview(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	mid := image.NewNRGBA(image.Rect(0, 0, min(2*w, b.Dx()), min(2*h, b.Dy())))
	xdraw.ApproxBiLinear.Scale(mid, mid.Bounds(), src, b, xdraw.Src, nil)
	if mid.Rect.Dx() == w && mid.Rect.Dy() == h {
		return mid
	}
	if mid.Rect.Dx() == 2*w && mid.Rect.Dy() == 2*h {
		return boxHalveNRGBA(mid, true, true)
	}
	return scaleImageHighQuality(mid, mid.Rect, w, h)
}
