package desktop

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func TestPhotoViewerRefreshHDFromStandardFallbackSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	local, server := libraryPhotoPair(t)
	e, ok := buildPhotoEntry(local, -1)
	if !ok || !e.hasDistinctHD() {
		t.Fatal("expected both standard and HD sources")
	}
	v := failureViewer(t, e, nil)
	v.message = local
	online.hidden = knownHiddenState()
	groups.rows, groups.page, selected = []inbox.Row{{ID: "g88"}}, []inbox.Message{local}, 0
	oldPanel := rightPanel
	t.Cleanup(func() { rightPanel = oldPanel })
	rightPanel = newRightPanelState()
	rightPanel.threadID = "g88"
	W, H = 940, 670
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	standard := makeMediaTestPNG(t, 80, 40, color.NRGBA{R: 230, A: 255})
	hd := makeMediaTestPNG(t, 640, 320, color.NRGBA{G: 225, A: 255})
	fresh := server.Card()
	var requests []string
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		link := r.URL.String()
		requests = append(requests, link)
		code, data := http.StatusOK, standard
		switch link {
		case e.stdURL, fresh.URL:
		case fresh.HDURL:
			data = hd
		default:
			code, data = http.StatusNotFound, nil
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
	})}
	v.startFetch()
	online.wg.Wait()
	if !pollPhotoLocked() || v.failed || v.hdLoaded || v.hdMode || v.full == nil || v.full.w != 80 || v.loadedSource != e.stdURL {
		t.Fatal("expected low-resolution fallback after the original HD returned 404")
	}
	v.zoom, v.dx, v.dy = 275, 31, -20
	original := v.full
	rightPanel.mediaPrev = []inbox.Message{server}
	v.click(W-71, viewerHeaderH/2, false)
	online.wg.Wait()
	if v.full != original || v.zoom != 275 || v.dx != 31 || v.dy != -20 {
		t.Fatal("image or viewport disappeared before the refreshed HD pixels were ready")
	}
	if !pollPhotoLocked() || v.failed || !v.hdLoaded || !v.hdMode || v.full == nil || v.full.w != 640 ||
		v.loadedSource != fresh.HDURL || v.lastPixels.NRGBAAt(1, 1).G != 225 ||
		!slices.Equal(requests, []string{e.hdURL, e.stdURL, fresh.HDURL}) {
		t.Fatalf("HD upgrade retried a stale source or failed to swap pixels, requests=%v", requests)
	}
	if v.zoom != 275 || v.dx != 31 || v.dy != -20 || v.message.ID != local.ID || v.message.Card().Caption != "Caption" || groups.page[0] != local {
		t.Fatal("HD upgrade changed the viewport, caption or underlying conversation")
	}
	v.click(W-71, viewerHeaderH/2, false)
	online.wg.Wait()
	if !pollPhotoLocked() || v.failed || v.hdMode || v.hdLoaded || v.full == nil || v.full.w != 80 ||
		v.loadedSource != fresh.URL || len(requests) != 4 || requests[3] != fresh.URL {
		t.Fatalf("standard selection unexpectedly upgraded or fetched a stale URL: %v", requests)
	}
}

func TestPhotoViewerRefreshHDCancelKeepsVisiblePixels(t *testing.T) {
	local, server := libraryPhotoPair(t)
	e, ok := buildPhotoEntry(local, -1)
	if !ok {
		t.Fatal("missing photo fixture")
	}
	v := failureViewer(t, e, nil)
	v.message = local
	online.hidden = knownHiddenState()
	groups.rows, selected = []inbox.Row{{ID: "g88"}}, 0
	groups.page = mergeLibraryItems([]inbox.Message{local}, []inbox.Message{server})
	oldPanel := rightPanel
	t.Cleanup(func() { rightPanel = oldPanel })
	rightPanel = newRightPanelState()
	img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	full := &tex{w: 64, h: 32, srcNRGBA: img}
	v.full, v.lastPixels, v.hdMode, v.loadedSource = full, img, false, e.stdURL
	v.zoom, v.dx, v.dy = 250, 10, 17
	fresh := server.Card()
	started, canceled := make(chan struct{}), make(chan struct{})
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == fresh.HDURL {
			close(started)
			<-r.Context().Done()
			close(canceled)
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: http.NoBody, Request: r}, nil
	})}
	v.toggleHD()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no new HD request")
	}
	first := v.pending
	v.toggleHD()
	online.wg.Wait()
	select {
	case <-canceled:
	default:
		t.Fatal("switching back to standard left HD running")
	}
	if first == v.pending || !pollPhotoLocked() || v.pending != nil || v.failed || v.hdLoaded || v.hdMode ||
		v.full != full || v.lastPixels != img || v.loadedSource != e.stdURL || v.zoom != 250 || v.dx != 10 || v.dy != 17 {
		t.Fatal("a canceled HD upgrade displaced the visible fallback")
	}
}

func TestPhotoViewerRefreshHDAttributionAndFailure(t *testing.T) {
	for _, tc := range []string{"same", "timeline-thumb-only", "different-thread", "different-sender", "different-client", "expired", "ambiguous", "removed"} {
		t.Run(tc, func(t *testing.T) {
			local, server := libraryPhotoPair(t)
			e, ok := buildPhotoEntry(local, -1)
			if !ok {
				t.Fatal("missing photo fixture")
			}
			var requests []string
			v := failureViewer(t, e, func(link string) int {
				requests = append(requests, link)
				return http.StatusBadGateway
			})
			v.message = local
			online.hidden = knownHiddenState()
			groups.rows, selected = []inbox.Row{{ID: "g88"}, {ID: "g99"}}, 0
			oldPanel := rightPanel
			t.Cleanup(func() { rightPanel = oldPanel })
			rightPanel = newRightPanelState()
			m := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{server})[0]
			want := e.hdURL
			switch tc {
			case "same":
				want = server.Card().HDURL
			case "timeline-thumb-only":
				m = local
				m.Thumb = "https://photo.zadn.vn/changed-thumb"
				rightPanel.threadID = "g88"
				rightPanel.mediaPrev = []inbox.Message{server}
				want = server.Card().HDURL
			case "different-thread":
				m.ThreadID, selected = "g99", 1
			case "different-sender":
				m.UID = "999"
			case "different-client":
				m.ClientID = "998"
			case "expired":
				m.Expired = true
			case "removed":
				groups.rows[0].Removed = true
			}
			groups.page = []inbox.Message{m}
			if tc == "ambiguous" {
				groups.page = append(groups.page, m)
			}
			img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
			full := &tex{w: 64, h: 32, srcNRGBA: img}
			v.full, v.lastPixels, v.hdMode, v.loadedSource = full, img, false, e.stdURL
			v.zoom, v.dx, v.dy = 245, 1, 15
			v.toggleHD()
			online.wg.Wait()
			if !pollPhotoLocked() || v.failed || v.expired || v.hdMode || v.hdLoaded || v.full != full || v.lastPixels != img || v.errorMsg == "" ||
				v.zoom != 245 || v.dx != 1 || v.dy != 15 || v.loadedSource != e.stdURL || !slices.Equal(requests, []string{want}) {
				t.Fatalf("wrong source or missing standard pixels after failed upgrade: requests=%v", requests)
			}
		})
	}
}
