package desktop

import (
	"bytes"
	"context"
	"image/color"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestPhotoCompatibilityKeepsSignedQueryAndScope(t *testing.T) {
	const host = "https://photo.zadn.vn/"
	for _, tc := range []struct{ from, to string }{
		{"jxl/id/p.jxl?jxlstatus=1", "jpg/id/p.jpg"},
		{"a/jxl/id/p.jxl?ts=7&x=x%2By&jxlstatus=1&time=1&x=a+b#ok", "a/jpg/id/p.jpg?ts=7&x=x%2By&time=1&x=a+b#ok"},
		{"a/jxl/p.jxl?e2esession=1&jxlstatus=1", "a/jxl/p.jxl?e2esession=1&jxlstatus=1"},
		{"jxl/item.jxl?x=jxlstatus%3D1", "jpg/item.jpg?x=jxlstatus%3D1"},
		{"jxl/item.jxl.bin", "jxl/item.jxl.bin"},
		{"photo.jpg?url=/jxl/p.jxl", "photo.jpg?url=/jxl/p.jxl"},
		{"jxl/a%2fb.jxl", "jxl/a%2fb.jxl"},
	} {
		if got := photoCompatibilityURL(host + tc.from); got != host+tc.to {
			t.Errorf("got %q, want %q", got, host+tc.to)
		}
	}
	for _, link := range []string{"http://photo.zadn.vn/jxl/a.jxl", "https://outside.example/jxl/a.jxl", "https://photo.zadn.vn@outside.example/jxl/a.jxl"} {
		if photoCompatibilityURL(link) != link {
			t.Fatal("rewrote non-CDN source")
		}
	}
}

func TestPhotoSavedSessionDownloadReuseAndIsolation(t *testing.T) {
	dir := t.TempDir()
	raw := makeSolidPNG(t, 320, 120, color.NRGBA{R: 4, G: 147, B: 73, A: 255})
	ctx := withSavedPhotoSession(t.Context())
	const input = "https://photo.zadn.vn/jxl/unit.jxl?jxlstatus=1&v=1"
	const jpg = "https://photo.zadn.vn/jpg/unit.jpg?v=1"
	calls := 0
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != jpg || r.Method != "GET" {
			t.Fatal("incorrect rendition")
		}
		status, data := http.StatusOK, raw
		if calls > 1 {
			status, data = http.StatusNotFound, nil
		}
		return &http.Response{StatusCode: status, ContentLength: int64(len(data)), Request: r, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	path, err := downloadMediaFile(ctx, client, dir, "photo.png", input, model.MsgTypePhoto, "", nil)
	if err != nil || path == "" || calls != 1 {
		t.Fatalf("save calls=%d err=%v", calls, err)
	}
	thumb, permanent := fetchImageSized(ctx, client, input, true, 128, nil)
	if thumb == nil || thumb.Bounds().Dx() != 128 || permanent || calls != 1 {
		t.Fatalf("preview failed to reuse explicit save; GETs=%d", calls)
	}
	res := fetchViewerPhoto(ctx, client, jpg, true)
	if res.pixels == nil || res.pixels.Bounds().Dx() != 320 || res.pixels.NRGBAAt(1, 1).G != 147 || calls != 1 {
		t.Fatal("viewer failed to reuse the same original")
	}
	other := withSavedPhotoSession(ctx)
	if got := fetchViewerPhoto(other, client, input, false); got.pixels != nil || got.status != 404 || calls != 2 {
		t.Fatal("a different login saw the saved image")
	}
	if err := os.WriteFile(path, []byte("file was replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := fetchViewerPhoto(ctx, client, input, false); got.pixels != nil || got.status != 404 || calls != 3 {
		t.Fatal("modified file passed as an original")
	}
	list, err := os.ReadDir(dir)
	if err != nil || len(list) != 1 {
		t.Fatal("automatic local copies created")
	}
}

func TestPhotoNonImageAndRejectedSaveNotRemembered(t *testing.T) {
	ctx := withSavedPhotoSession(context.Background())
	const src = "https://photo.zadn.vn/photo.jpg"
	data := makeSolidPNG(t, 32, 20, color.NRGBA{A: 255})
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Request: r, ContentLength: int64(len(data)), Header: make(http.Header)}, nil
	})}
	dir := t.TempDir()
	if _, err := downloadMediaFile(ctx, client, dir, "file.bin", src, model.MsgTypeFile, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadMediaFile(ctx, client, dir, "photo.jpg", src, model.MsgTypePhoto, "intentionally-wrong", nil); err == nil {
		t.Fatal("checksum error not detected")
	}
	if sessionPhotos(ctx).load(ctx, src) != nil {
		t.Fatal("unexpected saved photo record")
	}
}
