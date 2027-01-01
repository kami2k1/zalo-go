package desktop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const viewerFailureURL = "https://photo.zadn.vn/viewer-standard.jpg"

func failureViewer(t *testing.T, e photoEntry, status func(string) int) *photoViewer {
	t.Helper()
	photoTestCache(t)
	oldClient, oldViewer, oldGallery, oldOnline := http.DefaultClient, viewer, gallery, online
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() {
		cancel()
		wg.Wait()
		http.DefaultClient, viewer, gallery, online = oldClient, oldViewer, oldGallery, oldOnline
	})
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		code := status(req.URL.String())
		if code == 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})}
	online = &network{ctx: ctx, wg: &wg}
	gallery, expandedPhoto = -1, e.primaryKey()
	viewer = &photoViewer{sample: -1, link: expandedPhoto, entry: e, hdMode: e.hdURL != "", zoom: viewerMinZoom}
	return viewer
}

func TestPhotoViewerFailureHTTPAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		message string
		expired bool
	}{
		{"forbidden", http.StatusForbidden, "từ chối", false},
		{"missing", http.StatusNotFound, "tìm thấy", false},
		{"gone", http.StatusGone, "hết hạn", true},
		{"unavailable", http.StatusServiceUnavailable, "tạm thời", false},
		{"network", 0, "kết nối", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			v := failureViewer(t, photoEntry{thumb: viewerFailureURL, stdURL: viewerFailureURL}, func(string) int {
				calls++
				return tc.status
			})
			v.startFetch()
			online.wg.Wait()
			if !pollPhotoLocked() || !v.failed || v.expired != tc.expired || !strings.Contains(v.errorMsg, tc.message) {
				t.Errorf("failed=%t expired=%t error=%q", v.failed, v.expired, v.errorMsg)
			}
			for range 15 {
				v.stagePreview()
				v.railPreview(v.entry)
			}
			if len(previews.want) != 0 || calls != 1 {
				t.Errorf("redraw restarted a failed load: queued=%d HTTP=%d", len(previews.want), calls)
			}
			v.key(13)
			online.wg.Wait()
			if tc.expired {
				if calls != 1 || v.pending != nil {
					t.Fatal("retried an expired photo")
				}
			} else if calls != 2 || !pollPhotoLocked() {
				t.Fatalf("manual retry did not complete, calls=%d", calls)
			}
		})
	}
}

func TestPhotoViewerFailureUpgradeKeepsCurrentImage(t *testing.T) {
	const hd = "https://photo.zadn.vn/viewer-hd.jpg"
	var links []string
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL, hdURL: hd}, func(link string) int {
		links = append(links, link)
		return http.StatusGone
	})
	old := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	full := &tex{w: 64, h: 32, srcNRGBA: old}
	v.full, v.lastPixels, v.hdMode, v.zoom = full, old, false, 275
	v.toggleHD()
	online.wg.Wait()
	if !pollPhotoLocked() || v.failed || v.expired || v.hdMode || v.hdLoaded || v.errorMsg == "" {
		t.Errorf("failed upgrade hid current image or left HD active: failed=%t expired=%t hd=%t error=%q", v.failed, v.expired, v.hdMode, v.errorMsg)
	}
	if len(links) != 1 || links[0] != hd || v.full != full || v.lastPixels != old || v.zoom != 275 {
		t.Fatalf("unneeded fallback or image replaced: %v", links)
	}
}

func TestPhotoViewerFailureFallbackDoesNotDuplicateOrMaskRetry(t *testing.T) {
	const hd = "https://photo.zadn.vn/viewer-hd.jpg"
	var links []string
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL, hdURL: hd}, func(link string) int {
		links = append(links, link)
		if link == hd {
			return http.StatusServiceUnavailable
		}
		return http.StatusGone
	})
	v.startFetch()
	v.stagePreview()
	v.railPreview(v.entry)
	online.wg.Wait()
	if !pollPhotoLocked() || v.expired || !v.failed || !strings.Contains(v.errorMsg, "tạm thời") {
		t.Errorf("standard 410 masked retryable HD error: %q", v.errorMsg)
	}
	if len(links) != 2 || links[0] != hd || links[1] != viewerFailureURL || len(previews.want) != 0 {
		t.Fatalf("each rendition should load once, HTTP=%v queued=%d", links, len(previews.want))
	}
}

func TestPhotoViewerMixedFailuresKeepRecovery(t *testing.T) {
	const hd = "https://photo.zadn.vn/marked-hd.jpg"
	const original = "https://photo.zadn.vn/marked-original.jpg"
	for _, tc := range []struct {
		name    string
		status  [3]int
		label   string
		network bool
	}{
		{"gateway-before-missing", [3]int{502, 404, 410}, "tạm thời", false},
		{"missing-before-gateway", [3]int{404, 502, 404}, "tạm thời", false},
		{"offline-before-missing", [3]int{0, 404, 410}, "kết nối", true},
		{"all-missing", [3]int{404, 404, 410}, "tìm thấy", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			v := failureViewer(t, photoEntry{stdURL: viewerFailureURL, hdURL: hd, originalURL: original}, func(link string) int {
				code := tc.status[len(got)%3]
				got = append(got, link)
				return code
			})
			v.startFetch()
			online.wg.Wait()
			if !pollPhotoLocked() || !v.failed || v.expired || v.networkFailure != tc.network || !strings.Contains(v.errorMsg, tc.label) {
				t.Fatalf("fallback changed recovery state: failed=%t expired=%t network=%t text=%q", v.failed, v.expired, v.networkFailure, v.errorMsg)
			}
			if len(got) != 3 || got[0] != hd || got[1] != viewerFailureURL || got[2] != original {
				t.Fatalf("unexpected rendition sequence %v", got)
			}
			v.retryOnReconnect = true
			pollPhotoLocked()
			online.wg.Wait()
			if (len(got) == 6) != tc.network {
				t.Fatalf("reconnect issued %d requests after initial failures", len(got)-3)
			}
		})
	}
}

func TestPhotoViewerFailureDeadlineAndEmptyChannel(t *testing.T) {
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL}, func(string) int { return http.StatusServiceUnavailable })
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	online.ctx = ctx
	v.startFetch()
	online.wg.Wait()
	if !pollPhotoLocked() || v.pending != nil || v.cancel != nil || !v.failed || v.expired || !strings.Contains(v.errorMsg, "thời gian") {
		t.Errorf("lost deadline on channel close: %q", v.errorMsg)
	}
	ch := make(chan viewerFetchResult)
	close(ch)
	v.pending = ch
	if !pollPhotoLocked() || v.pending != nil || !v.failed || v.expired || !strings.Contains(v.errorMsg, "gián đoạn") {
		t.Errorf("empty channel failed to signal interruption: %q", v.errorMsg)
	}
}

func TestPhotoViewerFailureRailStopsAfterError(t *testing.T) {
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL}, func(string) int { return http.StatusServiceUnavailable })
	old := viewerThumbFetchFn
	t.Cleanup(func() { viewerThumbFetchFn = old })
	calls := 0
	viewerThumbFetchFn = func(context.Context, string) *image.NRGBA { calls++; return nil }
	other := photoEntry{thumb: "https://photo.zadn.vn/other.jpg"}
	for range 4 {
		v.railPreview(other)
		online.wg.Wait()
		v.collectRailThumbs()
	}
	if calls != 1 || len(v.railThumbPending) != 0 {
		t.Fatalf("failed rail thumbnail restarted on each frame: calls=%d pending=%d", calls, len(v.railThumbPending))
	}
}

func TestPhotoViewerFailureKeepsCachedPreviewAndOriginalURL(t *testing.T) {
	const jxl = "https://photo.zadn.vn/jxl/a.jxl?x=a%2Fb&jxlstatus=1"
	const jpg = "https://photo.zadn.vn/jpg/a.jpg?x=a%2Fb"
	var links []string
	v := failureViewer(t, photoEntry{stdURL: jpg, thumb: jxl, hdURL: jxl}, func(link string) int {
		links = append(links, link)
		return http.StatusForbidden
	})
	cached := &tex{w: 90, h: 62}
	textures[previews.key(jxl)] = cached
	v.startFetch()
	online.wg.Wait()
	if !pollPhotoLocked() || !v.failed || v.expired || v.link != jxl || v.stagePreview() != cached || v.railPreview(v.entry) != cached {
		t.Fatal("a failed full fetch discarded the original cached preview")
	}
	if len(links) != 1 || links[0] != jpg || len(previews.want) != 0 {
		t.Fatalf("identical JPEG aliases triggered extra traffic: %v queued=%d", links, len(previews.want))
	}
}

func TestPhotoViewerUsesCachedOriginalAfterOtherSourcesFailSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const hd = "https://photo.zadn.vn/hd-cached.jpg"
	const original = "https://photo.zadn.vn/original-cached.jpg"
	requests := 0
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL, hdURL: hd, originalURL: original}, func(string) int {
		requests++
		return http.StatusNotFound
	})
	W, H = 940, 670
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	previews.recordHTTPFailure(hd, true, http.StatusNotFound, previews.clock())
	previews.recordHTTPFailure(viewerFailureURL, true, http.StatusNotFound, previews.clock())
	im := image.NewNRGBA(image.Rect(0, 0, 32, 24))
	im.Pix[0] = 170
	tx := &tex{w: 32, h: 24, nativeStill: true, srcNRGBA: im}
	textures[previews.key(original)] = tx
	v.startFetch()
	online.wg.Wait()
	if v.pending != nil || requests != 0 || v.full == nil || v.loadedSource != original || !v.hdLoaded || v.lastPixels == nil || v.lastPixels.Pix[0] != 170 {
		t.Fatalf("ignored cached original after 404s, requests=%d source=%q full=%t", requests, v.loadedSource, v.full != nil)
	}
}

func TestPhotoViewerFailureUploadAndClosedDownload(t *testing.T) {
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL}, func(string) int { return http.StatusServiceUnavailable })
	old := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	full := &tex{w: 16, h: 16, srcNRGBA: old}
	v.full, v.lastPixels, v.hdMode = full, old, true
	ch := make(chan viewerFetchResult, 1)
	ch <- viewerFetchResult{hd: true, photoResult: photoResult{pixels: &image.NRGBA{}}}
	close(ch)
	v.pending = ch
	dl := make(chan viewerDownloadResult)
	close(dl)
	v.dlPending = dl
	if !pollPhotoLocked() || v.failed || v.hdLoaded || v.hdMode || v.lastPixels != old || v.full != full {
		t.Fatal("a failed texture upload replaced the visible image")
	}
	if v.dlPending != nil || v.lastSavedPath != "" || !strings.Contains(v.dlStatus, "thất bại") {
		t.Fatalf("empty download falsely reported success: %s", v.dlStatus)
	}
}

func TestPhotoViewerFailureClickRetryThenSwitchResolutionSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const hd = "https://photo.zadn.vn/viewer-hd.jpg"
	v := failureViewer(t, photoEntry{stdURL: viewerFailureURL, hdURL: hd}, func(string) int { return http.StatusServiceUnavailable })
	W, H = 1040, 720
	groups = nil
	initSDL(true)
	defer shutdown()
	defer v.cleanupResources()
	small := makeMediaTestPNG(t, 96, 54, color.NRGBA{R: 255, A: 255})
	large := makeMediaTestPNG(t, 256, 144, color.NRGBA{B: 255, A: 255})
	var links []string
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		links = append(links, req.URL.String())
		code := http.StatusServiceUnavailable
		var data []byte
		switch len(links) {
		case 4:
			code, data = http.StatusOK, small
		case 6:
			code, data = http.StatusOK, large
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: req}, nil
	})}
	paint := func() {
		t.Helper()
		online.wg.Wait()
		if !pollPhotoLocked() {
			t.Fatal("no completed photo result")
		}
		for range 3 {
			v.draw()
		}
		if len(previews.want) != 0 {
			t.Fatal("redraw started a redundant preview")
		}
	}
	v.startFetch()
	paint()
	if !v.failed || v.expired || !v.lastMediaRect.Empty() {
		t.Fatal("missing retry state")
	}
	v.click(W/2, viewerHeaderH+(H-viewerHeaderH-viewerFooterH)/2+50, false)
	paint()
	if v.failed || v.errorMsg != "" || v.hdMode || v.full == nil || v.full.w != 96 || v.lastMediaRect.Empty() {
		t.Fatal("retry did not display the available standard image")
	}
	standard := v.full
	v.toggleHD()
	paint()
	if v.full != standard || v.hdMode || v.failed || v.lastMediaRect.Empty() {
		t.Fatal("failed HD upgrade replaced visible pixels")
	}
	v.toggleHD()
	paint()
	if !v.hdMode || !v.hdLoaded || v.errorMsg != "" || v.failed || v.full == standard || v.full.w != 256 {
		t.Fatal("HD retry did not replace standard pixels")
	}
	if len(links) != 6 || links[0] != hd || links[1] != viewerFailureURL || links[2] != hd || links[3] != viewerFailureURL || links[4] != hd || links[5] != hd {
		t.Fatalf("wrong request order: %v", links)
	}
}
