package desktop

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	photocodec "zalo-go/internal/photo"
)

// Synthetic baseline scans. Each restart interval starts with quantized
// DC values Y=16, Cb=-8 and Cr=8. All AC terms and later DC deltas are zero.
// The second scan uses four 4:2:0 MCUs and the third uses four 4:4:4 MCUs.
func embeddedPhotoTestPayload(version byte) []byte {
	var width, height byte
	var entropy string
	switch version {
	case 1:
		width, height = 12, 9
		entropy = "\xd0\xa2\x8a\x2b\x9c\xe8\x3f"
	case 2:
		width, height = 24, 23
		pair := "\xd0\xa2\x8a\x2b\x9c\xe8\x0a\x28\xa2\x80\x3f"
		entropy = pair + "\xff\xd0" + pair
	case 3:
		width, height = 15, 13
		entropy = "\xd0\xae\x73\xa0\x28\x00\xa0\x02\x80\x3f"
	}
	data := []byte{version, 0, height, 0, width}
	data = append(data, 0xff, 0xda, 0, 12, 3, 1, 0, 2, 17, 3, 17, 0, 63, 0)
	data = append(data, entropy...)
	return append(data, 0xff, 0xd9)
}

func TestEmbeddedPhotoProfiles(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version byte
		y, c    byte
	}{
		{"mobile", 1, 148, 11},
		{"restart", 2, 146, 11},
		{"desktop", 3, 172, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			data := embeddedPhotoTestPayload(tc.version)
			wantRect := image.Rect(0, 0, int(data[4]), int(data[2]))
			r, g, b := color.YCbCrToRGB(tc.y, 128-tc.c, 128+tc.c)
			want := color.NRGBA{R: r, G: g, B: b, A: 255}
			for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
				img := photocodec.DecodeEmbedded(enc.EncodeToString(data))
				if img == nil || img.Bounds() != wantRect {
					t.Fatalf("expected a %v thumbnail", wantRect)
				}
				for y := 0; y < wantRect.Dy(); y++ {
					for x := 0; x < wantRect.Dx(); x++ {
						if got := img.NRGBAAt(x, y); got != want {
							t.Fatalf("pixel %d,%d = %v, want %v", x, y, got, want)
						}
					}
				}
				img.SetNRGBA(0, 0, color.NRGBA{})
			}
		})
	}
}

func TestEmbeddedPhotoStandardJPEG(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 24, 17))
	for y := 0; y < src.Bounds().Dy(); y++ {
		for x := 0; x < src.Bounds().Dx(); x++ {
			src.SetRGBA(x, y, color.RGBA{R: byte(x * 10), G: byte(y * 15), B: byte(x*y + 4), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 69}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	sos := bytes.Index(data, []byte{0xff, 0xda})
	if sos < 0 {
		t.Fatal("encoder produced no scan")
	}
	packed := append([]byte{1, 0, 17, 0, 24}, data[sos:]...)
	got := photocodec.DecodeEmbedded(base64.StdEncoding.EncodeToString(packed))
	if got == nil || got.Bounds() != src.Bounds() {
		t.Fatal("lost standard JPEG preview")
	}
	want, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for y := 0; y < got.Bounds().Dy(); y++ {
		for x := 0; x < got.Bounds().Dx(); x++ {
			if got.NRGBAAt(x, y) != color.NRGBAModel.Convert(want.At(x, y)) {
				t.Fatalf("wrong pixel at %d,%d", x, y)
			}
		}
	}
}

func TestEmbeddedPhotoRejectInvalid(t *testing.T) {
	encode := base64.StdEncoding.EncodeToString
	good := embeddedPhotoTestPayload(1)
	raw := encode(good)
	for _, s := range []string{
		"", "https://example.invalid/thumb", "data:image/jpeg;base64," + raw,
		raw[:6] + "\n" + raw[6:], raw[:5] + "!" + raw[6:], strings.Repeat("A", 401),
	} {
		if photocodec.DecodeEmbedded(s) != nil {
			t.Errorf("accepted invalid text of length %d", len(s))
		}
	}
	for n := range good {
		if photocodec.DecodeEmbedded(encode(good[:n])) != nil {
			t.Fatalf("accepted truncated payload at byte %d", n)
		}
	}
	for name, mutate := range map[string]func([]byte){
		"unknown version": func(b []byte) { b[0] = 4 },
		"zero height":     func(b []byte) { b[2] = 0 },
		"wide frame":      func(b []byte) { b[3] = 255 },
		"tall frame":      func(b []byte) { b[2] = 65 },
		"missing SOS":     func(b []byte) { b[6] = 0xc0 },
		"bad SOS":         func(b []byte) { b[8]++ },
		"early EOI":       func(b []byte) { b[19], b[20] = 0xff, 0xd9 },
		"second frame":    func(b []byte) { b[19], b[20] = 0xff, 0xc0 },
		"extra restart":   func(b []byte) { b[19], b[20] = 0xff, 0xd0 },
	} {
		data := bytes.Clone(good)
		mutate(data)
		if photocodec.DecodeEmbedded(encode(data)) != nil {
			t.Errorf("accepted %s", name)
		}
	}
	restart := embeddedPhotoTestPayload(2)
	i := bytes.Index(restart, []byte{0xff, 0xd0})
	restart[i+1] = 0xd1
	if photocodec.DecodeEmbedded(encode(restart)) != nil {
		t.Error("accepted an out-of-order restart marker")
	}
}
