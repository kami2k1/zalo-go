package desktop

import (
	"bytes"
	"encoding/json"
	"image/color"
	"io"
	"net/http"
	"os"
	"runtime"
	"testing"

	"zalo-go/internal/inbox"
)

func TestPhotoViewerRefreshDoesNotDuplicateRailEntry(t *testing.T) {
	local, server := libraryPhotoPair(t)
	e, ok := buildPhotoEntry(local, -1)
	if !ok {
		t.Fatal("missing local fixture")
	}
	refreshed := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{server})
	if len(refreshed) != 1 || refreshed[0].Thumb == local.Thumb {
		t.Fatal("fixture should include a new thumbnail for the same photo")
	}
	rail, at := collectPhotoEntries(refreshed, e)
	if len(rail) != 1 || at != 0 || rail[at].thumb != refreshed[0].Thumb {
		t.Fatalf("new thumbnail duplicated the current photo: length=%d, selected=%d", len(rail), at)
	}
}

func TestPhotoViewerRetryUsesCurrentMessageMetadata(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		otherThread, otherSender bool
	}{
		{"refreshed", false, false}, {"switched-chat", true, false}, {"different-owner", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, server := libraryPhotoPair(t)
			e, ok := buildPhotoEntry(local, -1)
			if !ok {
				t.Fatal("missing local fixture")
			}
			var requests []string
			v := failureViewer(t, e, func(link string) int {
				requests = append(requests, link)
				return http.StatusNotFound
			})
			v.message = local
			online.hidden = knownHiddenState()
			groups.rows = []inbox.Row{{ID: "g88"}, {ID: "g99"}}
			groups.page = []inbox.Message{local}
			selected = 0
			v.startFetch()
			online.wg.Wait()
			if !pollPhotoLocked() || !v.failed || len(requests) != 2 {
				t.Fatal("failed to reproduce old URLs returning 404")
			}
			refreshed := mergeLibraryItems([]inbox.Message{local}, []inbox.Message{server})[0]
			want := refreshed.Card()
			if tc.otherThread {
				refreshed.ThreadID = "g99"
				selected = 1
				want = local.Card()
			}
			if tc.otherSender {
				refreshed.UID = "123456"
				want = local.Card()
			}
			groups.page = []inbox.Message{refreshed}
			v.key(13)
			online.wg.Wait()
			if len(requests) != 4 || requests[2] != want.HDURL || requests[3] != want.URL {
				t.Fatalf("retry used incorrect sources: %v", requests)
			}
			if !pollPhotoLocked() || viewer != v || v.message.ID != local.ID || v.message.ThreadID != local.ThreadID {
				t.Fatal("refresh detached the viewer from the original message")
			}
		})
	}
}

func TestPhotoViewerRetryNewPanelHDSourceSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	local, server := libraryPhotoPair(t)
	x := local.Details()
	x.Payload = json.RawMessage(`{"href":"https://photo.zadn.vn/old","title":"Local caption"}`)
	local.Extra = x.Encode()
	e, ok := buildPhotoEntry(local, -1)
	if !ok || e.hdURL != "" {
		t.Fatal("expected only the original standard link")
	}
	v := failureViewer(t, e, func(string) int { return http.StatusNotFound })
	v.message = local
	online.hidden = knownHiddenState()
	groups.rows = []inbox.Row{{ID: "g88"}}
	selected = 0
	oldPanel := rightPanel
	t.Cleanup(func() { rightPanel = oldPanel })
	rightPanel = newRightPanelState()
	rightPanel.threadID = "g88"
	page := []inbox.Message{local}
	v.panelSource = &panelPhotoSource{thread: "g88", page: page}
	W, H = 940, 670
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	v.startFetch()
	online.wg.Wait()
	if !pollPhotoLocked() || !v.failed {
		t.Fatal("initial request should fail")
	}
	rightPanel.mediaPrev = []inbox.Message{server}
	target := server.Card().HDURL
	data := makeMediaTestPNG(t, 320, 160, color.NRGBA{B: 225, A: 255})
	var requests []string
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
	})}
	v.key(13)
	online.wg.Wait()
	if !pollPhotoLocked() || len(requests) != 1 || requests[0] != target || v.failed || !v.hdLoaded ||
		v.full == nil || v.full.w != 320 || v.loadedSource != target {
		t.Fatalf("retry ignored the newly available HD source: requests=%v hd=%t full=%t", requests, v.hdLoaded, v.full != nil)
	}
	rail, at := v.neighborEntries()
	if len(rail) != 1 || at != 0 || rail[at].hdURL != target || v.message.ID != local.ID || v.message.Card().Title != "Local caption" || page[0] != local {
		t.Fatal("refresh changed the original page or detached the panel's current item")
	}
}
