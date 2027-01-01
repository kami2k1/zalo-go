package desktop

import (
	"context"
	"errors"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

func savedTileFixture(t *testing.T, status int) (*avatarCache, *archive, context.Context, string) {
	t.Helper()
	cache := photoTestCache(t)
	a, ctx := openSavedPhotoFixture(t, t.TempDir(), "101")
	t.Cleanup(func() { sessionPhotos(ctx).shutdown(false); a.close() })
	cache.imageContext = ctx
	for i := 0; i < avatarMaxRetries; i++ {
		if cache.recordHTTPFailure(savedPhotoIndexURL, status == http.StatusNotFound, status, cache.clock()) {
			break
		}
	}
	if !cache.isExhausted(savedPhotoIndexURL) {
		t.Fatal("fixture must start with an unavailable remote source")
	}
	path := filepath.Join(t.TempDir(), "chosen.png")
	writeSavedPhotoFixture(t, path, makeMediaTestPNG(t, 320, 180, color.NRGBA{R: 173, B: 27, A: 255}))
	savePhotoIndexFixture(t, a, ctx, path)
	return cache, a, ctx, path
}

func queuedSavedTile(t *testing.T, cache *avatarCache) avatarRequest {
	t.Helper()
	m := savedPhotoIndexMessage()
	for range 8 {
		frame++
		libraryTilePreview(m, rpMediaThumbURL(m), 98)
	}
	if len(cache.want) != 1 {
		t.Fatalf("queued %d attempts, want one local read", len(cache.want))
	}
	req := <-cache.want
	if req.ctx == nil || req.ctx.Value(savedPhotoOnly{}) == nil || req.url != savedPhotoIndexURL {
		t.Fatal("expected local-only request")
	}
	return req
}

func finishSavedTile(t *testing.T, cache *avatarCache, req avatarRequest) bool {
	t.Helper()
	client := &http.Client{Transport: fakeTransport(func(*http.Request) (*http.Response, error) { t.Fatal("local preview attempted HTTP"); return nil, nil })}
	var native bool
	var status int
	im, permanent := fetchImageSizedStatus(req.ctx, client, req.url, true, req.previewSide, &native, &status)
	cache.done <- avatarResult{url: req.url, gen: req.gen, im: im, previewSide: req.previewSide, nativeStill: native, status: status, permanent: permanent}
	cache.collect()
	return im != nil
}

func TestSavedGalleryRecoversWithoutReopeningHTTP(t *testing.T) {
	for _, tt := range []struct {
		name string
		code int
	}{{"missing", 404}, {"gateway exhausted", 502}} {
		t.Run(tt.name, func(t *testing.T) {
			cache, _, _, _ := savedTileFixture(t, tt.code)
			failure := cache.failures[savedPhotoIndexURL]
			m := savedPhotoIndexMessage()
			other := m
			other.ThreadID, other.ID = "u108", "7913"
			if libraryTilePreview(other, rpMediaThumbURL(other), 98) != nil || len(cache.want) != 0 {
				t.Fatal("another chat inherited the saved file")
			}
			req := queuedSavedTile(t, cache)
			if !finishSavedTile(t, cache, req) {
				t.Fatal("valid saved image was not decoded")
			}
			for range 16 {
				frame++
				if libraryTilePreview(m, rpMediaThumbURL(m), 98) == nil {
					t.Fatal("valid local photo disappeared after upload")
				}
				if libraryTilePreview(other, rpMediaThumbURL(other), 98) != nil {
					t.Fatal("same URL painted scoped pixels in a different chat")
				}
			}
			if len(cache.want) != 0 || cache.failures[savedPhotoIndexURL] != failure || textures[cache.key(savedPhotoIndexURL)] != nil {
				t.Fatal("local display changed the HTTP cache or retried")
			}
			sharper := &tex{w: 900, h: 900, nativeStill: true}
			textures[cache.key(savedPhotoIndexURL)] = sharper
			if libraryTilePreview(m, rpMediaThumbURL(m), 98) != sharper {
				t.Fatal("existing sharper pixels were replaced")
			}
		})
	}
}

func TestSavedGalleryRechecksPermissionsInWorker(t *testing.T) {
	for _, tc := range []string{"hidden", "recalled", "changed file", "unsupported", "new save", "logout"} {
		t.Run(tc, func(t *testing.T) {
			cache, a, ctx, path := savedTileFixture(t, 404)
			m := savedPhotoIndexMessage()
			stored := sessionPhotos(ctx)
			if tc == "unsupported" {
				writeSavedPhotoFixture(t, path, []byte("unsupported fixture"))
				stored.rememberFor(ctx, savedPhotoIndexURL, path)
			}
			req := queuedSavedTile(t, cache)
			switch tc {
			case "hidden":
				if err := a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{"u107": true}}); err != nil {
					t.Fatal(err)
				}
			case "recalled":
				a.Forget("u107", m.ID)
				if err := a.Flush(); err != nil {
					t.Fatal(err)
				}
			case "changed file":
				writeSavedPhotoFixture(t, path, []byte("replaced"))
			case "new save":
				stored.rememberFor(ctx, savedPhotoIndexURL, path)
			case "logout":
				stored.shutdown(false)
			}
			if finishSavedTile(t, cache, req) {
				t.Fatal("old, invalid or forbidden file was decoded")
			}
			if tc == "new save" {
				if !finishSavedTile(t, cache, queuedSavedTile(t, cache)) {
					t.Fatal("old request invalidated a newer save")
				}
				return
			}
			for range 50 {
				frame++
				if libraryTilePreview(m, rpMediaThumbURL(m), 98) != nil {
					t.Fatal("rendered an unavailable local file")
				}
			}
			if len(cache.want) != 0 || !cache.isExhausted(savedPhotoIndexURL) {
				t.Fatal("failed local probe repeated or re-enabled the network")
			}
			if tc == "unsupported" {
				writeSavedPhotoFixture(t, path, makeMediaTestPNG(t, 320, 180, color.NRGBA{G: 170, A: 255}))
				stored.rememberFor(ctx, savedPhotoIndexURL, path)
				if !finishSavedTile(t, cache, queuedSavedTile(t, cache)) {
					t.Fatal("a new valid save did not reset local eligibility")
				}
			}
		})
	}
}

func TestSavedGalleryWorkerAndTileSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, _, parent, _ := savedTileFixture(t, 404)
	W, H = 900, 640
	initSDL(true)
	defer shutdown()
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	var httpCalls atomic.Int32
	client := &http.Client{Transport: fakeTransport(func(*http.Request) (*http.Response, error) {
		httpCalls.Add(1)
		return nil, errors.New("unexpected request")
	})}
	cache := startImagesWithClient(ctx, &workers, true, client, nil)
	previews = cache
	cache.recordHTTPFailure(savedPhotoIndexURL, true, 404, cache.clock())
	m := savedPhotoIndexMessage()
	var rp rightPanelState
	prev := api.RenderCopy
	defer func() { api.RenderCopy = prev }()
	var painted bool
	api.RenderCopy = func(r, tx uintptr, src, dst *rect) int32 {
		rc := prev(r, tx, src, dst)
		tile := sessionPhotos(ctx).tile(ctx, savedPhotoIndexURL)
		if rc == 0 && tile != nil {
			if tex := textures[cache.key(tile.texture)]; tex != nil && tx == tex.id {
				painted = true
			}
		}
		return rc
	}
	for until := time.Now().Add(3 * time.Second); !painted && time.Now().Before(until); {
		frame++
		cache.collect()
		rp.drawMediaTile(20, 20, 98, m, false, false, 0, H, nil, nil)
		if !painted {
			time.Sleep(3 * time.Millisecond)
		}
	}
	if !painted || httpCalls.Load() != 0 || !cache.isExhausted(savedPhotoIndexURL) {
		t.Fatalf("saved tile painted=%v HTTP attempts=%d", painted, httpCalls.Load())
	}
}

func TestGallerySourceSelectionBeforePaint(t *testing.T) {
	const url = "https://photo.zadn.vn/gallery-original.png"
	for _, field := range []string{"href", "hdUrl", "oriUrl", "rawUrl"} {
		t.Run(field, func(t *testing.T) {
			cache := photoTestCache(t)
			m := syntheticCard(model.MsgTypePhoto, `{"params":{"`+field+`":"`+url+`"}}`)
			first := rpMediaThumbURL(m)
			if first != url {
				t.Fatal("available image was filtered out before drawing the tile")
			}
			libraryTilePreview(m, first, 98)
			if len(cache.want) != 1 || (<-cache.want).url != url {
				t.Fatal("wrong gallery source")
			}
		})
	}
}

func TestGalleryThumbnailBackoffDoesNotBlockHD(t *testing.T) {
	cache := photoTestCache(t)
	m := syntheticCard(model.MsgTypePhoto, `{"thumb":"https://photo.zadn.vn/thumb.png","hdUrl":"https://photo.zadn.vn/hd.png"}`)
	c := m.Card()
	now := time.Now()
	cache.now = func() time.Time { return now }
	cache.recordHTTPFailure(c.Thumbnail, false, http.StatusBadGateway, now)
	for range 6 {
		frame++
		libraryTilePreview(m, rpMediaThumbURL(m), 98)
	}
	if len(cache.want) != 1 || (<-cache.want).url != c.HDURL {
		t.Fatal("waiting for thumb retry while HD was available")
	}
	if cache.failures[c.Thumbnail].attempts != 1 {
		t.Fatal("ignored thumbnail backoff")
	}
}

func TestSavedGalleryIsolatedWithoutEarlierFailure(t *testing.T) {
	cache, _, _, _ := savedTileFixture(t, 404)
	cache.clearFailure(savedPhotoIndexURL)
	m := savedPhotoIndexMessage()
	if !finishSavedTile(t, cache, queuedSavedTile(t, cache)) {
		t.Fatal("local file did not load")
	}
	if libraryTilePreview(m, rpMediaThumbURL(m), 98) == nil {
		t.Fatal("matching local file was not displayed")
	}
	other := m
	other.ThreadID = "u108"
	if libraryTilePreview(other, rpMediaThumbURL(other), 98) != nil || textures[cache.key(savedPhotoIndexURL)] != nil {
		t.Fatal("a second chat inherited another message's private saved copy")
	}
	if len(cache.want) != 1 {
		t.Fatal("independent remote source should still be eligible")
	}
	if req := <-cache.want; req.ctx.Value(savedPhotoOnly{}) != nil {
		t.Fatal("unrelated request was granted the previous local copy")
	}
}
