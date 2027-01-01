package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"testing"
	"time"
)

func largePhoneJPEG(t *testing.T) []byte {
	t.Helper()
	pic := image.NewGray(image.Rect(0, 0, 4032, 3024))
	for y := 0; y < 3024; y++ {
		row := pic.Pix[y*pic.Stride:][:4032]
		for x := 0; x < 4032; x++ {
			row[x] = uint8(20 + 170*(x/2016))
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, pic, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPhotoPhoneSizePreviewBounded(t *testing.T) {
	if testing.Short() {
		t.Skip("large photo")
	}
	data := largePhoneJPEG(t)
	var native bool
	im := decodePreviewSized(data, 192, &native)
	if im == nil || im.Rect != image.Rect(0, 0, 192, 144) || native || im.NRGBAAt(36, 47).R > 35 || im.NRGBAAt(155, 86).R < 170 {
		t.Fatal("12 MP phone JPEG was missing or incorrectly reduced")
	}
	t.Logf("source=4032x3024 preview=%dx%d native=%t", im.Rect.Dx(), im.Rect.Dy(), native)
}

func TestPhotoLargeStaticPreviewTransport(t *testing.T) {
	data := makeSolidPNG(t, 760, 388, color.NRGBA{G: 183, A: 255})
	// Large, valid ancillary chunk before IEND, as with an embedded profile.
	pad := make([]byte, previewMaxBytes+12)
	binary.BigEndian.PutUint32(pad, uint32(len(pad)-12))
	copy(pad[4:8], "npAd")
	binary.BigEndian.PutUint32(pad[len(pad)-4:], crc32.ChecksumIEEE(pad[4:len(pad)-4]))
	body := append(append(bytes.Clone(data[:len(data)-12]), pad...), data[len(data)-12:]...)
	for _, n := range []int64{int64(len(body)), -1} {
		client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, ContentLength: n, Body: io.NopCloser(bytes.NewReader(body)), Request: r, Header: make(http.Header)}, nil
		})}
		got, perm := fetchImageSized(t.Context(), client, "https://photo.zadn.vn/large.png", true, 192, nil)
		if got == nil || perm || got.Rect.Dx() != 192 || got.NRGBAAt(8, 8).G < 177 {
			t.Errorf("image above 4 MiB lost, content length=%d", n)
		}
		if got, _ = fetchImageSized(t.Context(), client, "https://photo.zadn.vn/profile.png", false, 192, nil); got != nil {
			t.Fatal("avatar limits changed")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := decodePreviewContext(ctx, body, 192, nil); got != nil {
		t.Fatal("cancelled gallery decoded a large photo")
	}
}

func TestPhotoLargeStaticPreviewGuards(t *testing.T) {
	header := makeSolidPNG(t, 4, 4, color.NRGBA{A: 255})
	binary.BigEndian.PutUint32(header[16:20], 6000)
	binary.BigEndian.PutUint32(header[20:24], 5000)
	binary.BigEndian.PutUint32(header[29:33], crc32.ChecksumIEEE(header[12:29]))
	if decodePreview(header) != nil {
		t.Fatal("preview exceeded full viewer's pixel cap")
	}
	if data, e := readPhotoPreviewBody(bytes.NewReader(header), maxViewerBytes+1); e == nil || len(data) != 0 {
		t.Fatal("preview exceeded full viewer's compressed cap")
	}
}

func TestPhotoLargeJobsStopWhileWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	largePreviewSlot <- struct{}{}
	defer func() { <-largePreviewSlot }()
	data := largePhoneJPEG(t)
	done := make(chan bool, 1)
	go func() {
		done <- decodePreviewContext(ctx, data, 128, nil) == nil
	}()
	cancel()
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("decoded after cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled request stuck behind another phone photo")
	}
}
