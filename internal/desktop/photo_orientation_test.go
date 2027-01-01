package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	photocodec "zalo-go/internal/photo"
)

func orientedTestJPEG(t *testing.T, value uint16, order binary.ByteOrder) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 48, 24))
	for y := range 24 {
		for x := range 48 {
			im.SetNRGBA(x, y, color.NRGBA{uint8(40 + x*4), uint8(10 + y*8), 100, 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, nil); err != nil {
		t.Fatal(err)
	}
	tiff := make([]byte, 26)
	copy(tiff, "II")
	if order == binary.BigEndian {
		copy(tiff, "MM")
	}
	order.PutUint16(tiff[2:], 42)
	order.PutUint32(tiff[4:], 8)
	order.PutUint16(tiff[8:], 1)
	order.PutUint16(tiff[10:], 0x112)
	order.PutUint16(tiff[12:], 3)
	order.PutUint32(tiff[14:], 1)
	order.PutUint16(tiff[18:], value)
	header := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 4, 11, 22, 0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0}
	return append(append(header, tiff...), b.Bytes()[2:]...)
}

func TestPhotoOrientationEightTransformsAndWireFlags(t *testing.T) {
	im := image.NewNRGBA(image.Rect(3, 4, 6, 6))
	for i := range 6 {
		im.Pix[i*4] = byte('1' + i)
	}
	for i, test := range []struct {
		rotation int
		flip     bool
		want     string
	}{
		{0, false, "123456"}, {0, true, "321654"}, {180, false, "654321"}, {180, true, "456123"},
		{-90, true, "142536"}, {90, false, "415263"}, {90, true, "635241"}, {-90, false, "362514"},
	} {
		t.Run(fmt.Sprint(i+1), func(t *testing.T) {
			m := syntheticCard(model.MsgTypePhoto, fmt.Sprintf(`{"href":%q,"params":{"rotation":%d,"flip":%t}}`, syncPhotoNormal, test.rotation, test.flip))
			code := m.Card().PhotoOrientation
			if code != uint8(i+1) {
				t.Fatalf("orientation %d", code)
			}
			got := photocodec.OrientPixels(t.Context(), im, code)
			values := make([]byte, 0, 6)
			for k := 0; k < len(got.Pix); k += 4 {
				values = append(values, got.Pix[k])
			}
			if string(values) != test.want || (got.Bounds().Dx() == 2) != (code >= 5) {
				t.Fatalf("pixels=%s bounds=%v", values, got.Bounds())
			}
		})
	}
}

func TestPhotoOrientationWorkerOverrideAndMalformedEXIF(t *testing.T) {
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		data := orientedTestJPEG(t, 6, order)
		original := bytes.Clone(data)
		for _, tc := range []struct {
			override uint8
			want     image.Point
		}{{0, image.Pt(24, 48)}, {1, image.Pt(48, 24)}, {6, image.Pt(24, 48)}, {3, image.Pt(48, 24)}} {
			ctx := photocodec.WithOrientation(t.Context(), tc.override)
			full := loadPhotoResultContext(ctx, data).pixels
			preview := decodePreviewContext(ctx, data, 0, nil)
			if full == nil || preview == nil || full.Bounds().Size() != tc.want || preview.Bounds().Size() != tc.want {
				t.Fatalf("orientation %d disagrees", tc.override)
			}
			if !bytes.Equal(original, data) {
				t.Fatal("worker rewrote source JPEG")
			}
		}
		for i := 0; i < 44; i++ {
			if photocodec.JPEGOrientation(data[:i]) != 1 {
				t.Fatalf("truncated header at %d", i)
			}
		}
		for _, i := range []int{10, 11, 22, 23, 24, 25, 26, 27, 28, 30, 32, 35, 36, 37} {
			bad := bytes.Clone(data)
			bad[i] = 0xff
			if i == 11 {
				bad[i] = 1 // shorter than the two-byte APP1 length itself
			}
			if photocodec.JPEGOrientation(bad) != 1 {
				t.Errorf("bad header accepted at %d", i)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if decodeViewerImageContext(ctx, orientedTestJPEG(t, 6, binary.BigEndian)) != nil {
		t.Fatal("cancelled worker produced pixels")
	}
}

func TestPhotoOrientationPreviewBindingPrefetchAndAlbum(t *testing.T) {
	m := railAlbumUpdate(`{"href":"https://photo.zadn.vn/1.jpg","params":{"rotation":0}}`, `{"href":"https://photo.zadn.vn/2.jpg","rotation":-90,"flip":1}`)
	cache := &avatarCache{media: true}
	links, orientations := imagePrefetchPhotos([]inbox.Message{m}, 0, m.At)
	if len(links) != 2 {
		t.Fatalf("links=%d", len(links))
	}
	for i, want := range []uint8{1, 5} {
		e, ok := buildPhotoEntry(m, i)
		if !ok || e.orientation != want || orientations[e.stdURL] != want {
			t.Fatalf("album %d transform lost", i)
		}
		cache.bindSavedPhotoMessage(m, e.previewCard())
		other := cache.savedPreview.contextFor(t.Context(), links[1-i])
		ctx := cache.savedPreview.contextFor(t.Context(), e.stdURL)
		cache.clearPhotoBinding()
		if photocodec.SuppliedOrientation(ctx) != want || photocodec.SuppliedOrientation(other) != 0 {
			t.Fatal("orientation leaked to sibling or depended on an archive")
		}
	}
}

func TestPhotoOrientationCopyDownloadAndAttachmentOriginal(t *testing.T) {
	p := setupAlbumFolder(t)
	p.photo = orientedTestJPEG(t, 6, binary.LittleEndian)
	original := bytes.Clone(p.photo)
	var copied image.Point
	viewerCopyPixelsFn = func(im *image.NRGBA) error { copied = im.Bounds().Size(); return nil }
	m := saveAsFixture()
	e, ok := buildPhotoEntry(m, -1)
	if !ok || !copyPhotoEntry(e, nil) {
		t.Fatal("copy did not start")
	}
	waitAlbumDownload(t)
	if copied != image.Pt(24, 48) {
		t.Fatalf("clipboard got %v", copied)
	}
	m = syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/no-rotate.jpg","params":{"rotation":0}}`)
	m.ThreadID = "u400"
	e, ok = buildPhotoEntry(m, -1)
	if !ok || !copyPhotoEntry(e, nil) {
		t.Fatal("explicit upright copy did not start")
	}
	waitAlbumDownload(t)
	if copied != image.Pt(48, 24) {
		t.Fatalf("explicit zero was overridden by EXIF: %v", copied)
	}
	path := filepath.Join(p.dir, "unchanged.jpg")
	pickMediaSaveFile = func(_, _ string, done func(string, error)) { done(path, nil) }
	executeCardSubHit(cardSubHit{action: "photo_download", msg: m}, 0, 0)
	waitAlbumDownload(t)
	att, err := inspectAttachment(path, true)
	if err != nil {
		t.Fatal(err)
	}
	upload, err := att.read()
	if err != nil || !bytes.Equal(upload, original) || !bytes.Equal(original, p.photo) {
		t.Fatalf("upload input changed: %v", err)
	}
	im := decodeViewerImage(upload)
	saved, err := os.ReadFile(path)
	if err != nil || im == nil || im.Bounds().Size() != image.Pt(24, 48) || !bytes.Equal(upload, original) || !bytes.Equal(saved, original) {
		t.Fatal("preview damaged file, upload data or metadata")
	}
}
