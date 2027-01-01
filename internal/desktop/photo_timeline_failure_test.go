package desktop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const timelineFailureURL = "https://photo.zadn.vn/failure.png"

func TestPhotoMixedFailuresShowTransientSource(t *testing.T) {
	c := inbox.Card{URL: timelineFailureURL, HDURL: "https://photo.zadn.vn/hd-missing.png", OriginalURL: "https://photo.zadn.vn/original-gone.png"}
	a := photoTestCache(t)
	a.recordHTTPFailure(c.URL, false, http.StatusBadGateway, a.clock())
	a.recordHTTPFailure(c.HDURL, true, http.StatusNotFound, a.clock())
	a.recordHTTPFailure(c.OriginalURL, true, http.StatusGone, a.clock())
	for _, album := range []bool{true, false} {
		if label, retry := photoPreviewFailure(inbox.Message{}, c, album); !retry || !strings.Contains(strings.ToLower(label), "tạm thời") {
			t.Fatalf("album=%t, a 404 hid a temporary failure: %q, retry=%t", album, label, retry)
		}
	}
}

func TestPhotoTimelineFailureStates(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		text string
	}{
		{"denied", http.StatusForbidden, "từ chối"},
		{"missing", http.StatusNotFound, "tìm thấy"},
		{"gone", http.StatusGone, "hết hạn"},
		{"gateway", http.StatusBadGateway, "tạm thời"},
		{"network", 0, "kết nối"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := photoTestCache(t)
			m := syntheticCard(model.MsgTypePhoto, `{"href":"`+timelineFailureURL+`","width":640,"height":480}`)
			v := cardPresentation(m, m.Details(), 420)
			v.preparePreview()
			if len(a.want) != 1 {
				t.Fatal("missing first request")
			}
			req := <-a.want
			a.done <- avatarResult{url: req.url, gen: req.gen, status: tc.code, permanent: tc.code >= 400 && tc.code < 500}
			a.collect()
			v.preparePreview()
			if v.state != cardStateError || !strings.Contains(strings.ToLower(v.subtitle), tc.text) {
				t.Fatalf("wrong failure state for status %d: state=%v label=%q", tc.code, v.state, v.subtitle)
			}
			if len(a.want) != 0 {
				t.Fatal("unbounded repeat during backoff")
			}
		})
	}
}

func TestPhotoTimelineRetryPreservesOtherRenditions(t *testing.T) {
	a := photoTestCache(t)
	m := syntheticAlbumPhoto("only", "album", 0, 2, 840, 420, false, "", false, true)
	c := m.Card()
	small := &tex{w: 96, h: 48}
	textures[a.key(c.Thumbnail)] = small
	a.recordHTTPFailure(c.HDURL, true, http.StatusForbidden, a.clock())
	previewTexture(c.URL)
	gen := a.pending[c.URL]
	if !executeCardSubHit(cardSubHit{msg: m, action: "media_retry"}, 0, 0) {
		t.Fatal("retry rejected")
	}
	if textures[a.key(c.Thumbnail)] != small || a.pending[c.URL] != gen || gen == 0 || previewFailed(c.HDURL) {
		t.Fatal("retry discarded healthy pixels, cancelled an active load or retained a failed source")
	}
}

func TestPhotoTimelineRetryClickReopensSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	photoTestCache(t)
	oldGallery, oldViewer := gallery, viewer
	defer func() { gallery, viewer = oldGallery, oldViewer }()
	gallery, viewer = -1, nil
	W, H = 1040, 720
	initSDL(true)
	defer shutdown()
	groups, online = nil, nil
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	data := makeMediaTestPNG(t, 160, 96, color.NRGBA{B: 255, A: 255})
	var calls atomic.Int32
	hc := &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != timelineFailureURL {
			return nil, io.ErrUnexpectedEOF
		}
		n := calls.Add(1)
		code := http.StatusOK
		if n == 1 {
			code = http.StatusForbidden
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
	})}
	previews = startImagesWithClient(ctx, &wg, true, hc, nil)
	m := syntheticCard(model.MsgTypePhoto, `{"href":"`+timelineFailureURL+`","width":640,"height":384}`)
	const left, top = 22, 30
	draw := func() *cardView {
		frame++
		resetCardHits()
		previews.collect()
		v := cardPresentation(m, m.Details(), 420)
		v.preparePreview()
		v.draw(left, top, v.w)
		return v
	}
	waitFor := func(state cardState) *cardView {
		t.Helper()
		until := time.Now().Add(3 * time.Second)
		for {
			v := draw()
			if v.state == state {
				return v
			}
			if time.Now().After(until) {
				t.Fatalf("waiting for %v: state=%v subtitle=%q calls=%d", state, v.state, v.subtitle, calls.Load())
			}
			time.Sleep(time.Millisecond)
		}
	}
	v := waitFor(cardStateError)
	for range 5 {
		draw()
	}
	x, y := left+v.w/2, top+v.mediaH/2+37
	if h, ok := cardHitAt(x, y); !ok || h.action != "media_retry" {
		t.Fatalf("retry target was covered by %q", h.action)
	}
	if !activateMessageCardAt(m, x, y) || photoOpen() {
		t.Fatal("retry opened the viewer")
	}
	if v = waitFor(cardStateReady); v.preview == nil || calls.Load() != 2 {
		t.Fatal("retry did not restore the image in place")
	}
	if h, ok := cardHitAt(x, y); !ok || h.action != "photo" {
		t.Fatal("recovered image lost its open action")
	}
}

func TestPhotoTimelineFailureAlbumTargetsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := photoTestCache(t)
	W, H = 1040, 720
	initSDL(true)
	defer shutdown()
	online, groups = nil, nil
	noURL := syntheticCard(model.MsgTypePhoto, `{"description":"no source"}`)
	noURL.ID = "no-url"
	gone := syntheticAlbumPhoto("gone", "group", 1, 3, 400, 400, false, "", false, false)
	retry := syntheticAlbumPhoto("one", "group", 2, 3, 400, 400, false, "", false, false)
	for _, m := range []inbox.Message{gone, retry} {
		c := m.Card()
		a.recordHTTPFailure(c.URL, true, http.StatusGone, a.clock())
		code := http.StatusGone
		if m.ID == retry.ID {
			code = http.StatusNotFound
		}
		a.recordHTTPFailure(c.Thumbnail, true, code, a.clock())
	}
	v := albumPresentation([]inbox.Message{noURL, gone, retry}, 3, 420)
	frame++
	resetCardHits()
	v.draw(20, 20, v.w)
	for i, tile := range v.albumTiles {
		x, y := 20+tile.x+tile.w/2, 20+tile.y+tile.h/2
		h, ok := cardHitAt(x, y)
		if i != 2 {
			if ok && (h.action == "media_retry" || h.action == "album_photo") {
				t.Errorf("tile %d without a usable link offered %s", i, h.action)
			}
			continue
		}
		if !ok || h.action != "media_retry" || h.msg.ID != retry.ID || !activateCardHit(x, y) {
			t.Fatal("failed tile did not route to its own retry")
		}
	}
	if !previewFailed(gone.Card().URL) || previewFailed(retry.Card().Thumbnail) {
		t.Fatal("retry cleared the wrong tile")
	}
}

func TestPhotoTimelineOriginalBeforeThumbnail(t *testing.T) {
	const standard = "https://photo.zadn.vn/normal.jpg"
	const hd = "https://photo.zadn.vn/full.jpg"
	const original = "https://photo.zadn.vn/original.jpg"
	const thumb = "https://photo.zadn.vn/tiny.jpg"
	const item = `{"normalUrl":"` + standard + `","thumb":"` + thumb + `","params":{"hdUrl":"` + hd + `","oriUrl":"` + original + `"}}`
	for _, group := range []bool{false, true} {
		name := "single"
		if group {
			name = "album"
		}
		t.Run(name, func(t *testing.T) {
			a := photoTestCache(t)
			msg := syntheticCard(model.MsgTypePhoto, item)
			side := 0
			if group {
				parent := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[`+item+`,{"href":"https://photo.zadn.vn/next.jpg"}]}`)
				view := cardPresentation(parent, parent.Details(), 420)
				if len(view.albumTiles) != 2 {
					t.Fatal("missing album children")
				}
				msg = view.albumTiles[0].msg
				side = 192
			}
			c := msg.Card()
			if c.OriginalURL != original || c.URL != standard || c.HDURL != hd || c.Thumbnail != thumb {
				t.Fatal("photo lost a rendition while decoding params or rebuilding the album child")
			}
			a.recordHTTPFailure(standard, true, http.StatusNotFound, a.clock())
			a.recordHTTPFailure(hd, true, http.StatusForbidden, a.clock())
			for range 4 {
				if img, failed, _ := resolvePhotoPreview(c, side); img != nil || failed {
					t.Fatal("did not await the original")
				}
			}
			if len(a.want) != 1 {
				t.Fatalf("queued %d sources", len(a.want))
			}
			req := <-a.want
			if req.url != original {
				t.Fatal("thumbnail was preferred to a separate original")
			}
			a.done <- avatarResult{url: req.url, gen: req.gen, status: http.StatusBadGateway}
			a.collect()
			resolvePhotoPreview(c, side)
			if len(a.want) != 1 || (<-a.want).url != thumb {
				t.Fatal("missing final thumbnail fallback")
			}
			if !executeCardSubHit(cardSubHit{msg: msg, action: "media_retry"}, 0, 0) || previewFailed(original) {
				t.Fatal("manual retry left the original blocked")
			}
		})
	}
}

func TestPhotoTimelineSavedArchiveReopenSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	photoTestCache(t)
	W, H = 1000, 720
	initSDL(true)
	defer shutdown()
	groups, online = nil, nil
	const first = "https://photo.zadn.vn/old-one.png"
	const second = "https://photo.zadn.vn/old-two.png"
	const single = "https://photo.zadn.vn/old-chat.png"
	album := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[{"href":"`+first+`","width":320,"height":180},{"href":"`+second+`","width":320,"height":180}]}`)
	album.ThreadID, album.ID = "42", "42"
	one := syntheticCard(model.MsgTypePhoto, `{"href":"`+single+`","width":320,"height":180}`)
	one.ThreadID, one.ID = "u104", "73"
	root := t.TempDir()
	a, err := openArchive(root, "103")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a != nil && !a.closedDB.Load() {
			a.close()
		}
	}()
	if err = a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{}}); err != nil {
		t.Fatal(err)
	}
	a.Put("42", album)
	a.Put("u104", one)
	if err = a.Flush(); err != nil {
		t.Fatal(err)
	}
	ctx := withSavedPhotoSession(t.Context())
	sessionPhotos(ctx).attach(a, nil)
	for i, link := range []string{first, second, single} {
		m := album
		if link == single {
			m = one
		}
		path := filepath.Join(t.TempDir(), "chosen.png")
		writeSavedPhotoFixture(t, path, makeMediaTestPNG(t, 320, 180, color.NRGBA{R: uint8(65 + i*30), A: 255}))
		scoped := withSavedPhotoMessage(ctx, model.ID(m.ThreadID), m)
		sessionPhotos(ctx).rememberFor(scoped, link, path)
	}
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(root, "103")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(withSavedPhotoSession(t.Context()))
	sessionPhotos(ctx).attach(a, nil)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	var attempts atomic.Int32
	hc := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		attempts.Add(1)
		return &http.Response{StatusCode: http.StatusForbidden, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})}
	previews = startImagesWithClient(ctx, &wg, true, hc, nil)
	var views []*cardView
	for _, id := range []model.ID{"42", "u104"} {
		rows, err := a.page(ctx, id, inbox.Message{})
		if err != nil || len(rows) != 1 {
			t.Fatalf("missing restored message: %v", err)
		}
		views = append(views, cardPresentation(rows[0], rows[0].Details(), 420))
	}
	until := time.Now().Add(3 * time.Second)
	for {
		frame++
		resetCardHits()
		previews.collect()
		for i, v := range views {
			v.preparePreview()
			v.draw(20+i*455, 30, v.w)
		}
		if attempts.Load() != 0 {
			t.Fatal("restored chat reached the CDN for a photo already saved locally")
		}
		if len(previews.pending) == 0 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("timed out restoring saved photo previews")
		}
		time.Sleep(time.Millisecond)
	}
	for i, link := range []string{first, second, single} {
		tx := textures[previews.key(link)]
		if tx == nil || tx.srcNRGBA == nil || tx.srcNRGBA.Pix[0] != uint8(65+i*30) {
			t.Fatalf("photo %d missing or showed another item", i)
		}
	}
}

func TestPhotoTimelineAlbumUpgradesSmallCachedThumbnail(t *testing.T) {
	a := photoTestCache(t)
	c := inbox.Card{Type: model.MsgTypePhoto, URL: "https://photo.zadn.vn/std.jpg", HDURL: "https://photo.zadn.vn/hd.jpg", OriginalURL: "https://photo.zadn.vn/ori.jpg", Thumbnail: "https://photo.zadn.vn/thumb.jpg"}
	small := &tex{w: 48, h: 32, nativeStill: true}
	textures[a.key(c.Thumbnail)] = small
	a.recordHTTPFailure(c.HDURL, true, http.StatusForbidden, a.clock())
	a.recordHTTPFailure(c.URL, true, http.StatusNotFound, a.clock())
	for range 8 {
		img, failed, _ := resolvePhotoPreview(c, 192)
		if failed || img != small {
			t.Fatal("lost the visible thumbnail during an upgrade")
		}
	}
	if len(a.want) != 1 {
		t.Fatalf("queued %d upgrades", len(a.want))
	}
	req := <-a.want
	if req.url != c.OriginalURL || req.previewSide != 192 {
		t.Fatal("did not choose a bounded decode of the original")
	}
	a.done <- avatarResult{url: req.url, gen: req.gen, im: image.NewNRGBA(image.Rect(0, 0, 192, 120)), previewSide: 192}
	a.collect()
	img, failed, _ := resolvePhotoPreview(c, 192)
	if failed || img == small || img == nil || img.w != 192 || len(a.want) != 0 {
		t.Fatal("the upgraded album tile did not settle")
	}
}
