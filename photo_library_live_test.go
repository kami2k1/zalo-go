package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Opt-in, hidden SDL library. Only outgoing photos from the selected local
// thread qualify. No inbox socket, receipts, external redirects or image exports.
func TestLivePhotoLibraryReadOnly(t *testing.T) {
	name := os.Getenv("LIVE_PHOTO_CHAT")
	if name == "" || os.Getenv("LIVE_PHOTO_LIBRARY_PROBE") != "1" || os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires an explicit outgoing gallery selection")
	}
	a, id := readOnlyPhotoThread(t, name)
	const maxPhotos = 36
	var photos []inbox.Message
	var cursor inbox.Message
	allow := make(map[string]bool)
	now := time.Now().UnixMilli()
	for n := 0; n < 64 && len(photos) < maxPhotos; n++ {
		page, err := a.page(t.Context(), id, cursor)
		if err != nil {
			t.Fatal("local history unavailable")
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			if !m.Self || m.Recalled || m.DeletedForMe || m.Expired || m.Expire(now) || m.Image != 0 {
				continue
			}
			c := m.Card()
			if c.Type != model.MsgTypePhoto {
				continue
			}
			thumb := rpMediaThumbURL(m)
			if !avatarURL(thumb) || allow[thumb] {
				continue
			}
			if os.Getenv("LIVE_PHOTO_COMPAT_ONLY") == "1" && photoCompatibilityURL(thumb) == thumb {
				continue
			}
			for _, link := range []string{thumb, c.URL, c.Thumbnail, c.HDURL, c.OriginalURL} {
				if avatarURL(link) {
					allow[link] = true
					allow[photoCompatibilityURL(link)] = true
				}
			}
			photos = append(photos, m)
			if len(photos) == maxPhotos {
				break
			}
		}
		cursor = page[len(page)-1]
	}
	if len(photos) < 2 {
		t.Skip("not enough outgoing photos in this thread")
	}

	// Count only known field names. Never print values or persist the links.
	fields := map[string]int{}
	for _, m := range photos {
		var root, params, ext object
		c := m.Card()
		if avatarURL(c.OriginalURL) {
			fields["distinct_original"]++
		}
		_ = json.Unmarshal(decodeObject(m.Details().Payload), &root)
		_ = json.Unmarshal(decodeObject(root["params"]), &params)
		_ = json.Unmarshal(decodeObject(root["extMsgProp"]), &ext)
		for i, o := range []object{root, params, ext} {
			for _, key := range []string{"hd", "hdUrl", "rawUrl", "normalUrl", "convertible", "oriUrl", "previewThumb", "preview_thumb", "thumb", "href", "cloudUrl", "filePath", "localPath"} {
				if _, ok := o[key]; ok {
					fields[fmt.Sprintf("%d_%s", i, key)]++
				}
			}
		}
		if avatarURL(field(root, "params")) {
			fields["paramsURL"]++
		}
		if field(params, "convertible") == "jxl" {
			fields["convertible_jxl"]++
		}
		if u, err := url.Parse(m.Card().URL); err == nil {
			if strings.Contains(u.Path, "/jpg/") && strings.HasSuffix(u.Path, ".jpg") {
				fields["jpg_path"]++
				if field(params, "convertible") == "jxl" {
					fields["jpg_path_convertible_jxl"]++
				}
			}
			if strings.Contains(u.Path, "/jxl/") && strings.HasSuffix(u.Path, ".jxl") {
				fields["jxl_path"]++
				if u.Query().Has("jxlstatus") {
					fields["jxl_format_flag"]++
				}
				if u.Query().Has("e2esession") {
					fields["jxl_session_bound"]++
				}
			}
		}
		if m.At > 0 && now-m.At > 14*24*60*60*1000 {
			fields["over14d"]++
		}
		if m.Details().PayloadOmitted {
			fields["omitted"]++
		}
	}
	t.Logf("gallery metadata total=%d %v", len(photos), fields)
	if os.Getenv("LIVE_PHOTO_FORMAT_PROBE") == "1" {
		probeOutgoingPhotoFormats(t, photos)
		return
	}
	if os.Getenv("LIVE_PHOTO_METADATA_ONLY") == "1" {
		return
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	timelineTestReset(t)
	W, H = 980, 1120
	live, local, online = false, nil, nil
	initSDL(true)
	defer shutdown()
	oldPreviews, oldPref := previews, settingsUI.prefs.PreloadImages
	settingsUI.prefs.PreloadImages = false
	defer func() { previews, settingsUI.prefs.PreloadImages = oldPreviews, oldPref }()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	var workers sync.WaitGroup
	var denied, requests, unavailable atomic.Int32
	var statsMu sync.Mutex
	stats := map[string]int{}
	statusBySource := map[string]int{}
	record := func(category string) {
		statsMu.Lock()
		stats[category]++
		statsMu.Unlock()
	}
	for _, m := range photos {
		c := m.Card()
		if c.HDURL != "" && c.HDURL != c.URL {
			record("distinct_HD")
		}
		if c.URL != "" && c.URL != rpMediaThumbURL(m) {
			record("distinct_normal")
		}
		if avatarURLExpired(rpMediaThumbURL(m), time.Now()) {
			record("expiry_in_url")
		}
		if m.At > 0 && m.At > now-int64(7*24*time.Hour/time.Millisecond) {
			record("last_7d")
		}
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	defer base.CloseIdleConnections()
	type parentURL struct{}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) == 0 || !allow[via[0].URL.String()] {
			return http.ErrUseLastResponse
		}
		if e := imageRedirectPolicy(false)(r, via); e != nil {
			return e
		}
		*r = *r.WithContext(context.WithValue(r.Context(), parentURL{}, via[0].URL.String()))
		return nil
	},
		Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			// Follow the same bounded Zalo CDN redirects as the normal client.
			// Every initial URL must come from a selected photo.
			src, _ := r.Context().Value(parentURL{}).(string)
			if src == "" {
				src = r.URL.String()
			}
			if r.Method != http.MethodGet || !avatarURL(r.URL.String()) || !allow[src] || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
				denied.Add(1)
				return nil, fmt.Errorf("outside selected gallery")
			}
			requests.Add(1)
			res, err := base.RoundTrip(r)
			if err != nil || res.StatusCode >= 400 {
				unavailable.Add(1)
			}
			status := 0
			if err == nil {
				status = res.StatusCode
			}
			statsMu.Lock()
			statusBySource[src] = status
			stats[fmt.Sprintf("HTTP_%d", status)]++
			statsMu.Unlock()
			return res, err
		})}
	previews = startImagesWithClient(ctx, &workers, true, client, nil)
	defer func() { cancel(); workers.Wait() }()
	const columns, tile, step, top = 3, 98, 106, 24
	marked := make(map[int]bool)
	height := step * min(9, max(1, (len(photos)+columns-1)/columns-1))
	bottom := step*((len(photos)+columns-1)/columns) - height
	for phase, offset := range []int{0, bottom, 0} {
		var panel rightPanelState
		stable := 0
		var lastRequests int32
		ready, small, shown := 0, 0, 0
		for ctx.Err() == nil && stable < 7 {
			previews.collect()
			frame++
			evict()
			fill(0, 0, W, H, theme.bg)
			clip(0, top, 340, height)
			panel.hits = panel.hits[:0]
			ready, small, shown = 0, 0, 0
			for i, m := range photos {
				x, y := 8+step*(i%columns), top+step*(i/columns)-offset
				panel.drawMediaTile(x, y, tile, m, false, false, top, height, nil, nil)
				if y+tile <= top || y >= top+height {
					continue
				}
				shown++
				c := m.Card()
				var active *tex
				for _, link := range []string{rpMediaThumbURL(m), c.URL, c.HDURL, c.OriginalURL} {
					if link == "" {
						continue
					}
					if tx := textures[previews.key(link)]; link != "" && tx != nil && tx.frame == frame {
						active = tx
						break
					}
				}
				if active != nil {
					ready++
					if min(active.w, active.h) < tile-1 {
						small++
					}
					marked[i] = true
				} else if marked[i] {
					t.Fatal("a previously rendered photo disappeared")
				}
			}
			unclip()
			api.RenderPresent(renderer)
			if len(previews.pending) == 0 && previews.previewRetryAt.IsZero() && lastRequests == requests.Load() && (ready == shown || len(previews.failures) > 0) {
				stable++
			} else {
				stable = 0
			}
			lastRequests = requests.Load()
			time.Sleep(time.Millisecond * 7)
		}
		t.Logf("gallery phase=%d total=%d visible=%d shown=%d small_crops=%d requests=%d unavailable=%d denied=%d stable_frames=%d", phase, len(photos), shown, ready, small, requests.Load(), unavailable.Load(), denied.Load(), stable)
		statsMu.Lock()
		t.Logf("gallery sources %v", stats)
		statsMu.Unlock()
		if stable < 7 || denied.Load() != 0 {
			t.Fatal("gallery failed to settle safely")
		}
	}
	statsMu.Lock()
	defer statsMu.Unlock()
	unavailablePhotos, clientMisses := 0, 0
	for i, m := range photos {
		if marked[i] {
			continue
		}
		c := m.Card()
		tried, received := false, false
		for _, link := range []string{rpMediaThumbURL(m), c.URL, c.HDURL, c.OriginalURL} {
			if !allow[link] {
				continue
			}
			status, ok := statusBySource[photoCompatibilityURL(link)]
			if !ok {
				t.Error("untried photo source")
			}
			tried = tried || ok
			received = received || status == http.StatusOK
		}
		if tried && !received {
			unavailablePhotos++
		} else {
			clientMisses++
		}
	}
	t.Logf("gallery total=%d rendered=%d unavailable_from_server=%d missed_by_client=%d", len(photos), len(marked), unavailablePhotos, clientMisses)
	if clientMisses > 0 || len(marked) == 0 {
		t.Error("client missed available photos")
	}
	if unavailablePhotos > 0 && os.Getenv("LIVE_PHOTO_REQUIRE_ALL") == "1" {
		t.Error("server did not return every photo")
	}
}
