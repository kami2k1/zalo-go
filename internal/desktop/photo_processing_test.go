package desktop

import (
	"bytes"
	"context"
	"image/color"
	"io"
	"net/http"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const processingPhotoURL = "https://fixture.zadn.vn/processing.png"

func processingPhotoMessage(now time.Time) inbox.Message {
	m := syntheticCard(model.MsgTypePhoto, `{"href":"`+processingPhotoURL+`","width":240,"height":120}`)
	m.ThreadID = "g44"
	m.At = now.Add(-time.Second).UnixMilli()
	return m
}

func TestPhotoProcessingScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		change func(*inbox.Message)
		retry  bool
	}{
		{"new", 404, nil, true},
		{"send-to-me", 404, func(m *inbox.Message) { m.ThreadID = "u999000"; m.Self = true }, true},
		{"group", 404, func(m *inbox.Message) { m.ThreadID = "44" }, true},
		{"old", 404, func(m *inbox.Message) { m.At -= int64(24 * time.Hour / time.Millisecond) }, false},
		{"unknown", 404, func(m *inbox.Message) { m.At = 0 }, false},
		{"arrival-clock", 404, func(m *inbox.Message) {
			m.Extra = inbox.Metadata(model.Message{MsgType: model.MsgTypePhoto, RawContent: []byte(`{"href":"` + processingPhotoURL + `"}`)})
		}, false},
		{"clock-future", 404, func(m *inbox.Message) { m.At += 3000 }, false},
		{"unknown-sender-time", 404, func(m *inbox.Message) { m.ThreadID = "" }, false},
		{"undated-replay", 404, func(m *inbox.Message) { m.ID = "" }, false},
		{"transient", 404, func(m *inbox.Message) { m.Transient = true }, false},
		{"recalled", 404, func(m *inbox.Message) { m.Recalled = true }, false},
		{"deleted", 404, func(m *inbox.Message) { m.DeletedForMe = true }, false},
		{"gone", 410, nil, false},
		{"denied", 403, nil, false},
		{"decode", 200, nil, false},
		{"before-window-closes", 404, func(m *inbox.Message) { m.At -= 110000 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := photoTestCache(t)
			now := time.Now().Truncate(time.Millisecond)
			a.now = func() time.Time { return now }
			m := processingPhotoMessage(now)
			if tc.change != nil {
				tc.change(&m)
			}
			a.recordHTTPFailure(processingPhotoURL, true, tc.status, now)
			for range 50 {
				frame++
				libraryTilePreview(m, processingPhotoURL, 98)
			}
			if len(a.want) != 0 {
				t.Fatal("redraw bypassed backoff")
			}
			if tc.retry != !a.previewRetryAt.IsZero() {
				t.Fatal("wrong retry eligibility")
			}
			if tc.retry && !a.previewRetryAt.Equal(now.Add(9*time.Second)) {
				t.Fatal("wrong first deadline")
			}
			now = now.Add(9 * time.Second)
			a.collect()
			for range 100 {
				frame++
				libraryTilePreview(m, processingPhotoURL, 98)
			}
			if tc.retry && len(a.want) != 1 || !tc.retry && len(a.want) != 0 {
				t.Fatalf("unexpected request count %d", len(a.want))
			}
		})
	}
}

func TestPhotoProcessingUntilDeadline(t *testing.T) {
	a := photoTestCache(t)
	now := time.Now().Truncate(time.Millisecond)
	a.now = func() time.Time { return now }
	m := processingPhotoMessage(now)
	v := cardPresentation(m, m.Details(), 420)
	v.preparePreview()
	for _, wait := range []time.Duration{9, 10, 11, 13, 16, 21, 29, 0} {
		if len(a.want) != 1 {
			t.Fatalf("got %d requests", len(a.want))
		}
		req := <-a.want
		a.done <- avatarResult{url: req.url, gen: req.gen, status: 404, permanent: true}
		a.collect()
		frame++
		v.preparePreview()
		if wait == 0 {
			if !a.previewRetryAt.IsZero() || v.state != cardStateError || len(a.want) != 0 {
				t.Fatal("retry extends beyond server processing window")
			}
			break
		}
		if v.state != cardStateLoading || !a.previewRetryAt.Equal(now.Add(wait*time.Second)) {
			t.Fatalf("expected loading with %d second delay", wait)
		}
		for range 250 {
			if a.collect() {
				t.Fatal("redraw requested before retry deadline")
			}
			frame++
			v.preparePreview()
		}
		if len(a.want) != 0 {
			t.Fatal("redraw repeated a request")
		}
		now = a.previewRetryAt
		if !a.collect() {
			t.Fatal("deadline did not wake the preview")
		}
		frame++
		v.preparePreview()
	}
}

func TestPhotoProcessingNoOffscreenRetry(t *testing.T) {
	a := photoTestCache(t)
	now := time.Now().Truncate(time.Millisecond)
	a.now = func() time.Time { return now }
	m := processingPhotoMessage(now)
	a.recordHTTPFailure(processingPhotoURL, true, 404, now)
	libraryTilePreview(m, processingPhotoURL, 98)
	if a.previewRetryAt.IsZero() {
		t.Fatal("no retry deadline")
	}
	now = now.Add(10 * time.Second)
	frame++
	a.collect()
	a.enqueueImageRequest(processingPhotoURL, t.Context())
	for range 100 {
		frame++
		a.collect()
		previewTexture(processingPhotoURL)
	}
	if len(a.want) != 0 || !a.previewRetryAt.IsZero() {
		t.Fatal("unscoped or offscreen image retried")
	}
	now = now.Add(2 * time.Minute)
	frame++
	libraryTilePreview(m, processingPhotoURL, 98)
	if len(a.want) != 0 || !a.previewRetryAt.IsZero() {
		t.Fatal("late wake repeated an old photo")
	}
}

func TestPhotoProcessingRecoversSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	photoTestCache(t)
	W, H = 940, 670
	initSDL(true)
	defer shutdown()
	now := time.Now().Truncate(time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	m := processingPhotoMessage(now)
	data := makeMediaTestPNG(t, 240, 120, color.NRGBA{R: 232, A: 255})
	var calls atomic.Int32
	client := &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != processingPhotoURL {
			return nil, io.ErrUnexpectedEOF
		}
		code := http.StatusOK
		if calls.Add(1) == 1 {
			code = http.StatusNotFound
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
	})}
	a := startImagesWithClient(ctx, &wg, true, client, func() time.Time { return now })
	previews = a
	v := cardPresentation(m, m.Details(), 420)
	draw := func() {
		frame++
		a.collect()
		resetCardHits()
		v.preparePreview()
		v.draw(20, 20, v.w)
		api.RenderPresent(renderer)
	}
	for stage := 0; stage < 2; stage++ {
		end := time.Now().Add(2 * time.Second)
		for {
			draw()
			if stage == 0 && !a.previewRetryAt.IsZero() || stage == 1 && v.state == cardStateReady {
				break
			}
			if v.state == cardStateError || time.Now().After(end) {
				t.Fatalf("state %v, calls %d", v.state, calls.Load())
			}
			time.Sleep(time.Millisecond)
		}
		if stage == 0 {
			for range 30 {
				draw()
			}
			if calls.Load() != 1 || v.state != cardStateLoading {
				t.Fatal("repaints retried the photo")
			}
			now = a.previewRetryAt
		}
	}
	if v.preview == nil || v.preview.id == 0 || calls.Load() != 2 || len(a.failures) != 0 || !a.previewRetryAt.IsZero() {
		t.Fatal("successful retry did not restore a stable texture")
	}
}

func TestPhotoProcessingViewerRetriesOnlyMissingRendition(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	old := viewerNowFn
	defer func() { viewerNowFn = old }()
	viewerNowFn = func() time.Time { return now }
	m := processingPhotoMessage(now)
	e, ok := buildPhotoEntry(m, -1)
	if !ok {
		t.Fatal("missing test image")
	}
	e.hdURL = "https://fixture.zadn.vn/gone"
	hd, std := 0, 0
	v := failureViewer(t, e, func(link string) int {
		if link == e.hdURL {
			hd++
			return 410
		}
		std++
		return 404
	})
	v.message = m
	v.startFetch()
	online.wg.Wait()
	pollPhotoLocked()
	for range 30 {
		pollPhotoLocked()
	}
	if hd != 1 || std != 1 || v.failed || photoViewerAnimating() {
		t.Fatal("viewer did not wait quietly for a recent photo")
	}
	now = now.Add(9 * time.Second)
	pollPhotoLocked()
	online.wg.Wait()
	pollPhotoLocked()
	if hd != 1 || std != 2 {
		t.Fatal("repeated a gone rendition or missed retry")
	}
	now = now.Add(2 * time.Minute)
	pollPhotoLocked()
	online.wg.Wait()
	if hd != 1 || std != 2 || !v.failed {
		t.Fatal("viewer did not stop at the deadline")
	}
}

func TestPhotoProcessingDoesNotLeakAcrossSameFrame(t *testing.T) {
	a := photoTestCache(t)
	now := time.Now().Truncate(time.Millisecond)
	a.now = func() time.Time { return now }
	m := processingPhotoMessage(now)
	m.Thumb = "https://fixture.zadn.vn/adequate.png"
	textures[a.key(m.Thumb)] = &tex{w: 512, h: 512, nativeStill: true}
	a.recordHTTPFailure(processingPhotoURL, true, http.StatusNotFound, now)
	now = now.Add(9 * time.Second)
	if tx := libraryTilePreview(m, m.Thumb, 98); tx == nil || len(a.want) != 0 {
		t.Fatal("an adequate cached thumbnail must not trigger a hidden request")
	}
	// A non-photo element can reference the same URL later in this frame.
	previewTexture(processingPhotoURL)
	if len(a.want) != 0 {
		t.Fatal("a different UI element inherited a photo's permission to retry")
	}
}

func TestPhotoProcessingViewerRecoversSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now().Truncate(time.Millisecond)
	old := viewerNowFn
	defer func() { viewerNowFn = old }()
	viewerNowFn = func() time.Time { return now }
	m := processingPhotoMessage(now)
	e, ok := buildPhotoEntry(m, -1)
	if !ok {
		t.Fatal("invalid viewer fixture")
	}
	v := failureViewer(t, e, func(string) int { return http.StatusNotFound })
	v.message = m
	W, H = 940, 670
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	var calls atomic.Int32
	data := makeMediaTestPNG(t, 240, 120, color.NRGBA{R: 163, A: 255})
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != processingPhotoURL {
			return nil, io.ErrUnexpectedEOF
		}
		code := http.StatusOK
		if calls.Add(1) == 1 {
			code = http.StatusNotFound
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
	})}
	v.startFetch()
	online.wg.Wait()
	pollPhotoLocked()
	if v.failed || v.processing.due.IsZero() || photoViewerAnimating() {
		t.Fatal("viewer failed instead of waiting for an image")
	}
	for range 60 {
		v.stagePreview()
		v.railPreview(e)
		if pollPhotoLocked() {
			t.Fatal("viewer busy-looped during backoff")
		}
	}
	if calls.Load() != 1 || len(previews.want) != 0 {
		t.Fatal("stage or rail started a second load")
	}
	now = now.Add(9 * time.Second)
	pollPhotoLocked()
	online.wg.Wait()
	pollPhotoLocked()
	if v.failed || v.full == nil || v.full.id == 0 || v.lastPixels == nil || calls.Load() != 2 || !v.processing.due.IsZero() {
		t.Fatal("viewer failed to paint a recovered image")
	}
}
