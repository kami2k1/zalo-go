package desktop

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"
)

// Toolbar-only fixtures have neither an HTTP worker nor an SDL renderer.
// Supply the successfully decoded pixels they are meant to operate on.
func seedViewerControlFixture(t *testing.T, side int) {
	t.Helper()
	if viewer == nil || viewer.pending != nil || viewer.waitPreview != "" || viewer.isVideo() {
		t.Fatal("expected a static viewer without an active request")
	}
	viewer.lastPixels = image.NewNRGBA(image.Rect(0, 0, side, side))
	viewer.failed, viewer.expired, viewer.errorMsg = false, false, ""
}

// A tiny tile left by the chat must not become a scaled-up "full" photo
// or consume the pointer event meant for a failed viewer load.
func TestViewerSmallImageAndCachedFailureSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	e := photoEntry{stdURL: viewerFailureURL, thumb: "https://photo.zadn.vn/tile.jpg"}
	v := failureViewer(t, e, func(string) int { return http.StatusBadGateway })
	W, H = 1040, 720
	groups = nil
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	pixels := makeMediaTestPNG(t, 160, 96, color.NRGBA{G: 230, A: 255})
	calls := 0
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		status := http.StatusOK
		if calls == 1 {
			status = http.StatusBadGateway
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(pixels))}, nil
	})}
	previews.uploadFn = nil
	previews.uploadImage(previews.key(e.thumb), image.NewNRGBA(image.Rect(0, 0, 48, 30)))
	tx := textures[previews.key(e.thumb)]
	if tx == nil {
		t.Fatal("missing preview texture")
	}
	v.startFetch()
	online.wg.Wait()
	if !pollPhotoLocked() || !v.failed {
		t.Fatal("missing transient failure")
	}
	for range 4 {
		v.draw()
	}
	if !v.lastMediaRect.Empty() {
		t.Errorf("rendered a cached tile at full viewer size after failure: %v", v.lastMediaRect)
	}
	if calls != 1 || len(previews.want) != 0 || v.railPreview(e) != tx {
		t.Fatalf("redraw discarded the rail preview or triggered a new request: %d", calls)
	}
	x, y := W/2, viewerHeaderH+(H-viewerHeaderH-viewerFooterH)/2
	photoViewerHover(x, y)
	if v.hoverKind != "retry" || v.lastTooltipText == "" {
		t.Errorf("no retry target above the cached tile: %s", v.hoverKind)
	}
	v.click(x, y, false)
	online.wg.Wait()
	if !pollPhotoLocked() || v.full == nil || v.failed || calls != 2 {
		t.Fatalf("retry after cached tile failed: calls=%d", calls)
	}
	for _, test := range []struct{ rotation, zoom, width, height int }{
		{0, 100, 160, 96}, {1, 100, 96, 160}, {2, 150, 240, 144}, {3, 125, 120, 200},
	} {
		v.rotation, v.zoom = test.rotation, test.zoom
		v.draw()
		r := v.lastMediaRect
		if r.Dx() != test.width || r.Dy() != test.height || (r.Min.X+r.Max.X)/2 != x || (r.Min.Y+r.Max.Y)/2 != y {
			t.Errorf("rotation=%d zoom=%d: got %v, want centered %dx%d", test.rotation, test.zoom, r, test.width, test.height)
		}
	}
}

func TestViewerNoImplicitUpscaleSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL}, func(string) int { return http.StatusNotFound })
	W, H = 1040, 720
	groups = nil
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 160, 96)))
	v.draw()
	if r := v.lastMediaRect; r.Dx() != 160 || r.Dy() != 96 {
		t.Errorf("160x96 photo at 100%% became %dx%d", r.Dx(), r.Dy())
	}
}

func TestViewerSpinnerDeadlineAndFailureControls(t *testing.T) {
	now := time.Now()
	oldClock := viewerNowFn
	t.Cleanup(func() { viewerNowFn = oldClock })
	viewerNowFn = func() time.Time { return now }
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL}, func(string) int { return http.StatusOK })
	v.message.ID = "428"
	previews.pending = map[string]uint64{viewerFailureURL: 1}
	v.startFetch()
	if v.waitPreview == "" || v.loadingIndicator(now.Add(399*time.Millisecond)) ||
		!v.loadingIndicator(now.Add(400*time.Millisecond)) {
		t.Fatal("expected one delayed indicator for the pending preview")
	}
	now = now.Add(30 * time.Second)
	if !pollPhotoLocked() || !v.failed || v.loadingIndicator(now) || v.waitPreview != "" {
		t.Fatal("a stalled thumbnail left the viewer waiting indefinitely")
	}
	v.scale(25, 1, 1)
	v.rotateBy(1)
	if v.zoom != 100 || v.rotation != 0 {
		t.Fatal("shortcuts transformed a failed photo")
	}
	for _, a := range v.toolbar() {
		switch a.id {
		case "rot_left", "zoom_in", "zoom_out", "ocr":
			if !a.disabled {
				t.Fatalf("enabled on failure: %s", a.id)
			}
		}
	}
	if _, _, _, react, _ := v.layoutFooterRight(400, 1); react {
		t.Fatal("reaction enabled on a failed picture")
	}
}

func TestViewerReconnectOnlyRetriesCurrentNetworkError(t *testing.T) {
	for _, tc := range []struct{ first, calls int }{
		{0, 2}, {http.StatusNotFound, 1}, {http.StatusGone, 1}, {http.StatusForbidden, 1},
	} {
		calls := 0
		v := failureViewer(t, photoEntry{stdURL: viewerFailureURL}, func(string) int {
			calls++
			if calls == 1 {
				return tc.first
			}
			return http.StatusNotFound
		})
		v.startFetch()
		online.wg.Wait()
		if !pollPhotoLocked() || !v.failed {
			t.Fatal("expected failed first fetch")
		}
		online.connEvents = make(chan connectionEvent, 2)
		for range 2 {
			online.connEvents <- connectionEvent{connected: true, reconnected: true}
		}
		online.drainEvents(time.Now())
		pollPhotoLocked()
		online.wg.Wait()
		pollPhotoLocked()
		for range 3 {
			pollPhotoLocked()
		}
		if calls != tc.calls {
			t.Fatalf("status=%d got %d attempts want %d", tc.first, calls, tc.calls)
		}
	}
}
