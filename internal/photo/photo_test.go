package photo

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"testing"
)

func TestEmbeddedPreviewStrictInput(t *testing.T) {
	// A single encoded scan for a 12x9 profile-1 placeholder.
	data := []byte{1, 0, 9, 0, 12, 0xff, 0xda, 0, 12, 3, 1, 0, 2, 17, 3, 17, 0, 63, 0, 0xd0, 0xa2, 0x8a, 0x2b, 0x9c, 0xe8, 0x3f, 0xff, 0xd9}
	encode := base64.StdEncoding.EncodeToString
	im := DecodeEmbedded(encode(data))
	if im == nil || im.Rect != image.Rect(0, 0, 12, 9) {
		t.Fatal("missing preview")
	}
	for _, bad := range [][]byte{data[:len(data)-1], append(bytes.Clone(data), 0), append([]byte{4}, data[1:]...), append([]byte{1, 0, 65}, data[3:]...)} {
		if DecodeEmbedded(encode(bad)) != nil {
			t.Fatal("accepted malformed preview")
		}
	}
}
func TestRotationMetadataAndSubimage(t *testing.T) {
	// APP1, little endian TIFF IFD0, one orientation tag with value 6.
	data := []byte{0xff, 0xd8, 0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xd9}
	if FileOrientation(t.Context(), data) != 6 || FileOrientation(WithOrientation(t.Context(), 1), data) != 1 {
		t.Fatal("explicit upright must override EXIF")
	}
	base := image.NewNRGBA(image.Rect(0, 0, 8, 9))
	src := base.SubImage(image.Rect(2, 4, 5, 6)).(*image.NRGBA)
	for i, v := range []byte("abcdef") {
		src.SetNRGBA(2+i%3, 4+i/3, color.NRGBA{R: v, A: 255})
	}
	before := bytes.Clone(base.Pix)
	for i, want := range []string{"abcdef", "cbafed", "fedcba", "defabc", "adbecf", "daebfc", "fcebda", "cfbead"} {
		dst := OrientPixels(t.Context(), src, uint8(i+1))
		if dst == nil || dst.Rect.Min != (image.Point{}) {
			t.Fatalf("orientation %d has wrong origin", i+1)
		}
		var b []byte
		for j := 0; j < len(dst.Pix); j += 4 {
			b = append(b, dst.Pix[j])
		}
		if string(b) != want {
			t.Fatalf("orientation %d maps to %q, want %q", i+1, b, want)
		}
	}
	if !bytes.Equal(before, base.Pix) {
		t.Fatal("rotated in place")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if OrientPixels(ctx, src, 6) != nil {
		t.Fatal("ignored cancellation")
	}
}
func TestOrientationRejectsLargeHeadersBeforeReadingPixels(t *testing.T) {
	for _, r := range []image.Rectangle{image.Rect(0, 0, MaxDimension+1, 1), image.Rect(0, 0, 5000, 5000)} {
		im := &image.NRGBA{Rect: r}
		if OrientPixels(t.Context(), im, 6) != nil {
			t.Fatal("accepted oversized frame")
		}
	}
}
