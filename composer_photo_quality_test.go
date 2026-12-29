package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Alternating three-pixel strokes have enough contrast to show when an
// ultrawide screenshot is reduced before its center is cropped for the tray.
func wideComposerPNG(t *testing.T) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, 994, 187))
	for y := 0; y < 187; y++ {
		for x := 0; x < 994; x++ {
			v := uint8((x / 3) % 2 * 255)
			im.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestComposerPanoramaClipboardSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	screenshotFixture(t)
	live = false
	initSDL(true)
	live = true
	defer shutdown()
	defer clearComposerTray()
	src := wideComposerPNG(t)
	const pngType = 0xc001
	m := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{101: {data: src}}}
	im, err := readClipboardImages(pngType, func(f uintptr) uintptr {
		if f == pngType {
			return 101
		}
		return 0
	}, m.api(), maxClipboardImageBytes)
	if err != nil || im == nil {
		t.Fatalf("clipboard: %v", err)
	}
	previewPastedImage(im)
	if composerTrayCount() != 1 {
		t.Fatal("paste did not stage a photo")
	}
	drawComposerPreviewTray(0, W, 120)
	tr := composerTray.hits[0].tileRect
	side := logicalToWindowPx(tr.W)
	thumb := readRendererRectNRGBA(t, renderer, logicalToWindowPx(tr.X), logicalToWindowPx(tr.Y), side, side)
	if path := os.Getenv("PHOTO_QA_PROOF"); path != "" {
		saveProofPNG(t, thumb, path)
	}
	transitions := 0
	for x := 2; x < side-2; x++ {
		if (thumb.NRGBAAt(x-1, side/2).R > 127) != (thumb.NRGBAAt(x, side/2).R > 127) {
			transitions++
		}
	}
	texture := composerTray.items[0].thumbTex
	if texture == nil {
		t.Fatal("no paste thumbnail")
	}
	t.Logf("source 994x187, texture %dx%d, tile %dx%d, transitions %d", texture.w, texture.h, side, side, transitions)
	if transitions < 45 {
		t.Errorf("preview lost fine detail: %d transitions", transitions)
	}

	type posted struct {
		path, params string
		data         []byte
		err          error
	}
	got := make(chan posted, 1)
	online.c = makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		sent := posted{path: r.URL.Path, params: r.URL.Query().Get("params")}
		f, _, err := r.FormFile("fileContent")
		if err == nil {
			sent.data, err = io.ReadAll(f)
			f.Close()
		}
		sent.err = err
		got <- sent
		return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"555","clientId":"123"}}`), nil
	})
	toast = ""
	if !sendComposerStagedMedia() {
		t.Fatal("staged image not submitted")
	}
	deadline := time.Now().Add(5 * time.Second)
	for toast == "" && time.Now().Before(deadline) {
		drainSDLQueue()
		time.Sleep(time.Millisecond)
	}
	if toast != "Đã gửi ảnh" {
		t.Fatalf("mock send status %q", toast)
	}
	select {
	case sent := <-got:
		if sent.err != nil || sent.path != "/api/group/sendpt" || !bytes.Equal(sent.data, src) {
			t.Fatalf("paste changed the PNG: path=%s, %d vs %d bytes, err=%v", sent.path, len(sent.data), len(src), sent.err)
		}
		p := decryptBizParams(t, sent.params)
		if p["width"] != float64(994) || p["height"] != float64(187) || p["is_original"] != nil {
			t.Fatalf("wrong direct dimensions or quality: %v", p)
		}
		t.Logf("paste multipart %s: %d bytes unchanged, %.0fx%.0f", sent.path, len(sent.data), p["width"], p["height"])
	default:
		t.Fatal("no multipart request")
	}
}

func TestAttachmentHDPreservesPhoto(t *testing.T) {
	src := wideComposerPNG(t)
	path := filepath.Join(t.TempDir(), "wide.png")
	if err := os.WriteFile(path, src, 0600); err != nil {
		t.Fatal(err)
	}
	b := &fileBatch{}
	if n, msg := b.addPaths([]string{path}, true); n != 1 || !b.toggleOriginalHD(0) {
		t.Fatalf("HD selection: %s", msg)
	}
	var uploaded []byte
	var params map[string]any
	client := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/message/photo_original/upload":
			f, _, err := r.FormFile("chunkContent")
			if err != nil {
				return nil, err
			}
			defer f.Close()
			uploaded, err = io.ReadAll(f)
			return bizJSONResponse(r, `{"error_code":0,"data":{"photoId":"555","normalUrl":"https://photo.zadn.vn/normal.jpg","hdUrl":"https://photo.zadn.vn/hd.jpg","oriUrl":"https://photo.zadn.vn/original.png"}}`), err
		case "/api/message/photo_original/send":
			params = bizRequestParams(t, r)
			return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"556","clientId":"124"}}`), nil
		default:
			t.Fatalf("unexpected route %s", r.URL.Path)
			return nil, nil
		}
	})
	op := operation{action: "upload", id: "u15", direct: true, file: b.items[0]}
	if id, err := sendAttachment(t.Context(), client, &op); err != nil || id != "556" {
		t.Fatalf("HD send: %s %v", id, err)
	}
	if !bytes.Equal(uploaded, src) || params["width"] != float64(994) || params["height"] != float64(187) || params["oriUrl"] != "https://photo.zadn.vn/original.png" {
		t.Fatalf("HD data mismatch: %d bytes, %v", len(uploaded), params)
	}
	// PC 26.12.20 uses photo_original/upload for legacy HD. Only the
	// separately gated zcloud-upload/photo mode sets is_original.
	jcp, _ := params["jcp"].(string)
	var meta map[string]any
	if jcp != "" && json.Unmarshal([]byte(jcp), &meta) != nil {
		t.Fatalf("invalid HD metadata: %q", jcp)
	}
	if params["is_original"] != nil || meta["is_original"] != nil {
		t.Errorf("HD upload must not claim cloud original quality, jcp=%q", jcp)
	}
	t.Logf("HD multipart %d bytes unchanged, %.0fx%.0f", len(uploaded), params["width"], params["height"])
}
