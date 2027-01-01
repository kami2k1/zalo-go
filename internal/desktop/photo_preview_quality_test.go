package desktop

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func photoTestCache(t *testing.T) *avatarCache {
	t.Helper()
	prefetchTestState(t)
	prevFrame, oldExpanded := frame, expandedPhoto
	t.Cleanup(func() { frame, expandedPhoto = prevFrame, oldExpanded })
	frame, expandedPhoto = 100, ""
	previews = &avatarCache{media: true, want: make(chan avatarRequest, 64), done: make(chan avatarResult, 64),
		uploadFn: func(_ key, im *image.NRGBA) *tex { return &tex{w: im.Rect.Dx(), h: im.Rect.Dy(), frame: frame} }}
	return previews
}

func TestPhotoFastScrollPrioritizesCurrentViewport(t *testing.T) {
	photoTestCache(t)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	const last = "https://photo.zadn.vn/last.png"
	var oldCalls, newCalls atomic.Int32
	started := make(chan struct{}, 40)
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != last {
			oldCalls.Add(1)
			started <- struct{}{}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		newCalls.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data.Bytes()))}, nil
	})}
	a := startImagesWithClient(ctx, &wg, true, client, nil)
	a.uploadFn = previews.uploadFn
	previews = a
	for i := 0; i < 4; i++ {
		previewTexture(fmt.Sprintf("https://photo.zadn.vn/old/%d.png", i))
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("worker did not start")
		}
	}
	for i := 0; i < cap(a.want); i++ {
		previewTexture(fmt.Sprintf("https://photo.zadn.vn/queued/%d.png", i))
	}
	frame++
	previewTexture(last)
	for timeout := time.Now().Add(1500 * time.Millisecond); time.Now().Before(timeout); {
		if a.collect() {
			frame++
			if previewTexture(last) != nil {
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Logf("stalled_get=%d latest_get=%d pending=%d stale_failures=%d", oldCalls.Load(), newCalls.Load(), len(a.pending), len(a.failures))
	if textures[a.key(last)] == nil || newCalls.Load() != 1 || len(a.pending) != 0 || len(a.failures) != 0 {
		t.Fatal("current viewport waited behind stale images")
	}
}

func TestPhotoVisibleSetDoesNotRotate(t *testing.T) {
	for _, n := range []int{10, 32, 72} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			a := photoTestCache(t)
			// Model a tall gallery or two adjacent albums. The same pixels can
			// be shared in this fixture as uploadFn never mutates them.
			side := 720
			if n > 20 {
				side = 180
			}
			im := image.NewNRGBA(image.Rect(0, 0, side, side))
			requests, missing := 0, 0
			for round := 0; round < 18; round++ {
				frame++
				missing = 0
				for i := 0; i < n; i++ {
					if previewTexture(fmt.Sprintf("https://photo.zadn.vn/%d.jpg", i)) == nil {
						missing++
					}
				}
				for len(a.want) > 0 && len(a.done) < 8 {
					req := <-a.want
					requests++
					a.done <- avatarResult{url: req.url, gen: req.gen, im: im}
				}
				a.collect()
			}
			t.Logf("onscreen=%d fetches=%d missing=%d", n, requests, missing)
			if requests != n || missing != 0 {
				t.Errorf("unchanged gallery kept reloading, pending=%d", len(a.pending))
			}
			// Scrolling away releases the live set, even if no other image loads.
			frame++
			a.collect()
			pixels := 0
			for k, tx := range textures {
				if k.typ == 7 {
					pixels += tx.w * tx.h
				}
			}
			if len(a.recentlyUsed) > previewTextureLimit || pixels > previewMaxTotalPixels {
				t.Errorf("old entries retained after scrolling: count=%d pixels=%d", len(a.recentlyUsed), pixels)
			}
		})
	}
}

func TestPhotoPanoramaKeepsSourceDetail(t *testing.T) {
	const w, h = 994, 187
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	im := decodePreview(buf.Bytes())
	if im == nil || im.Rect.Dx() != w || im.Rect.Dy() != h {
		t.Fatalf("modest panorama resampled before display: %v", im.Bounds())
	}
}

func TestPhotoThumbnailDoesNotMoveHistory(t *testing.T) {
	a := photoTestCache(t)
	const thumb = "https://photo.zadn.vn/thumbnail.jpg"
	const standard = "https://photo.zadn.vn/standard.jpg"
	const hd = "https://photo.zadn.vn/hd.jpg"
	c := inbox.Card{Type: model.MsgTypePhoto, URL: standard, Thumbnail: thumb, HDURL: hd, Width: 994, Height: 187}
	makeCard := func() *cardView {
		v := &cardView{card: c, maxWidth: 420}
		buildPhotoCard(v, inbox.Message{}, c, 420)
		return v
	}
	first := makeCard()
	low := &tex{w: 140, h: 26}
	textures[a.key(thumb)] = low
	v := makeCard()
	v.preparePreview()
	if v.preview != low || v.w != first.w || v.h != first.h {
		t.Errorf("thumbnail changed bubble from %dx%d to %dx%d", first.w, first.h, v.w, v.h)
	}
	detail := &tex{w: 994, h: 187}
	textures[a.key(hd)] = detail
	textures[a.key(standard)] = &tex{w: 160, h: 30}
	v = makeCard()
	v.preparePreview()
	if v.preview != detail {
		t.Errorf("cached HD ignored in favor of low resolution")
	}
	delete(textures, a.key(standard))
	a.recordFailure(standard, true, a.clock())
	v = makeCard()
	v.preparePreview()
	if v.preview != detail {
		t.Errorf("valid HD unavailable after standard failed")
	}
}

func TestPhotoFailedDownloadRedraws(t *testing.T) {
	a := photoTestCache(t)
	const link = "https://photo.zadn.vn/missing.jpg"
	previewTexture(link)
	req := <-a.want
	a.done <- avatarResult{url: link, gen: req.gen, permanent: true}
	if !a.collect() {
		t.Fatal("a failed visible photo did not trigger a redraw and fallback")
	}
}

func TestPhotoTransientRetryWithoutScrolling(t *testing.T) {
	a := photoTestCache(t)
	now := time.Unix(1700000000, 0)
	a.now = func() time.Time { return now }
	const link = "https://photo.zadn.vn/network.png"
	for attempt := 1; attempt <= avatarMaxRetries; attempt++ {
		previewTexture(link)
		if len(a.want) != 1 {
			t.Fatalf("request %d not scheduled", attempt)
		}
		req := <-a.want
		a.done <- avatarResult{url: link, gen: req.gen}
		if !a.collect() {
			t.Fatal("network error left a loading indicator")
		}
		frame++
		previewTexture(link)
		if len(a.want) != 0 {
			t.Fatal("unbounded immediate retry")
		}
		if attempt == avatarMaxRetries {
			if !a.previewRetryAt.IsZero() {
				t.Fatal("exhausted source would wake the UI forever")
			}
			break
		}
		if !a.previewRetryAt.Equal(now.Add(avatarRetryDelay(attempt))) || a.collect() {
			t.Fatal("retry deadline did not match backoff")
		}
		now = a.previewRetryAt
		if !a.collect() || !a.previewRetryAt.IsZero() || a.collect() {
			t.Fatal("expected exactly one redraw at retry time")
		}
	}
}
