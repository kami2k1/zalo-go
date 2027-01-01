package desktop

import (
	"bytes"
	"encoding/binary"
	"image/color"
	"testing"
	"time"
)

func testPhotoAnimation(t *testing.T, large bool) []byte {
	t.Helper()
	raw := buildTestAnimatedWebP(24, 20, color.NRGBA{}, 1, []testANMFFrame{
		{x: 4, y: 2, w: 12, h: 14, durMS: 80, col: color.NRGBA{R: 220, A: 255}},
		{x: 4, y: 2, w: 12, h: 14, durMS: 120, col: color.NRGBA{B: 215, A: 255}},
	})
	if !large {
		return raw
	}
	// A syntactically valid ancillary chunk raises compressed size without
	// requiring a large pixel buffer in the fixture.
	raw = append(raw, []byte("EXIF")...)
	raw = binary.LittleEndian.AppendUint32(raw, 4<<20)
	raw = append(raw, make([]byte, 4<<20)...)
	binary.LittleEndian.PutUint32(raw[4:8], uint32(len(raw)-8))
	return raw
}

func TestPhotoAnimatedWebPFirstFrameAndViewer(t *testing.T) {
	for _, large := range []bool{false, true} {
		raw := testPhotoAnimation(t, large)
		native := true
		preview := decodePreviewSized(raw, 192, &native)
		if preview == nil || preview.Bounds().Dx() != 24 || preview.Bounds().Dy() != 20 || preview.NRGBAAt(0, 0).A != 0 || preview.NRGBAAt(5, 3).R < 210 || native {
			t.Errorf("animated WebP thumbnail rendered incorrectly, over4MiB=%t", large)
		}
		full := loadPhotoResult(raw)
		if full.pixels == nil || full.animation == nil || full.animation.frameCount() != 2 {
			t.Errorf("viewer lost animated WebP, over4MiB=%t", large)
			continue
		}
		a := full.animation
		deadline := a.next
		if a.advance(deadline.Add(-time.Millisecond)) || !a.advance(deadline) || full.pixels.NRGBAAt(5, 3).B < 210 || full.pixels.NRGBAAt(0, 0).A != 0 {
			t.Fatal("wrong animation timing, offset or compositing")
		}
		if a.advance(a.next) || !a.ended {
			t.Fatal("finite WebP ignored its loop count")
		}
	}
}

func TestPhotoAnimatedWebPBounds(t *testing.T) {
	raw := testPhotoAnimation(t, false)
	index := bytes.Index(raw, []byte("ANMF"))
	if index < 0 {
		t.Fatal("invalid test data")
	}
	// The embedded image must fit the canvas and match its frame header.
	for _, off := range []int{0, 6, 9} {
		bad := bytes.Clone(raw)
		bad[index+8+off] = 0xf7
		if im := decodePreview(bad); im != nil {
			t.Fatalf("accepted invalid ANMF field at %d", off)
		}
	}
	if im := decodePreview(raw[:index+15]); im != nil {
		t.Fatal("truncated photo produced a thumbnail")
	}
}

func TestPhotoWebPPosterWhenPlaybackExceedsLimits(t *testing.T) {
	large := buildTestAnimatedWebP(1440, 720, color.NRGBA{}, 0, []testANMFFrame{
		{x: 4, y: 2, w: 12, h: 14, durMS: 80, col: color.NRGBA{R: 225, A: 255}},
	})
	poster := loadViewerWebP(large)
	if poster.animation != nil || poster.pixels == nil || poster.pixels.Bounds().Dx() != 1440 || poster.pixels.NRGBAAt(4, 2).R < 211 {
		t.Fatal("large photo did not degrade to a single bounded frame")
	}
	if _, ok := decodeAnimatedWebP(large); ok {
		t.Fatal("changed the sticker frame budget")
	}
	raw := testPhotoAnimation(t, false)
	i := bytes.LastIndex(raw, []byte("ANMF"))
	copy(raw[i+8+16:], "JUNK")
	res := loadViewerWebP(raw)
	if res.pixels == nil || res.animation != nil || res.pixels.NRGBAAt(5, 3).R < 210 {
		t.Fatal("a damaged later frame should retain just the poster")
	}
}

func TestPhotoStaticWebPReusableAtNativeResolution(t *testing.T) {
	frame := encodeSolidVP8L(48, 20, color.NRGBA{R: 190, A: 255})
	raw := append([]byte("RIFF\x00\x00\x00\x00WEBPVP8L"), binary.LittleEndian.AppendUint32(nil, uint32(len(frame)))...)
	raw = append(raw, frame...)
	if len(frame)%2 != 0 {
		raw = append(raw, 0)
	}
	binary.LittleEndian.PutUint32(raw[4:8], uint32(len(raw)-8))
	var native bool
	if im := decodePreviewSized(raw, 128, &native); im == nil || !native || im.Bounds().Dx() != 48 {
		t.Fatal("native WebP not reusable")
	}
	if im := decodePreviewSized(raw, 24, &native); im == nil || native || im.Bounds().Dx() != 24 {
		t.Fatal("reduced WebP mistaken for full image")
	}
}

func TestPhotoAnimatedWebPReadsOneFrameForGrid(t *testing.T) {
	raw := testPhotoAnimation(t, true)
	in := bytes.NewReader(raw)
	poster, err := readPhotoPreviewBody(in, int64(len(raw)))
	if err != nil || len(poster) >= 2048 || in.Len() < 4<<19 || decodePreview(poster) == nil {
		t.Fatalf("preview downloaded the full animation or lost the first frame: bytes=%d remaining=%d err=%v", len(poster), in.Len(), err)
	}
	if _, err := readPhotoPreviewBody(bytes.NewReader(raw), maxViewerBytes+1); err == nil {
		t.Fatal("accepted a container beyond the full viewer limit")
	}
	if _, err := readPhotoPreviewBody(bytes.NewReader([]byte("static")), previewMaxBytes+1); err == nil {
		t.Fatal("changed the ordinary static image limit")
	}
}
