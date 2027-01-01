package desktop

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
	defer cancel()
	// Include only copies saved explicitly from this exact outgoing
	// message. The worker checks file identity and current visibility again.
	ctx = withSavedPhotoSession(ctx)
	cache := sessionPhotos(ctx)
	cache.attach(a, nil)
	defer cache.shutdown(false)
	saved := make(map[int]map[string]string)
	for i, m := range photos {
		ref := withSavedPhotoMessage(ctx, id, m)
		for _, link := range galleryLinks(m) {
			if link == "" {
				continue
			}
			if tile := cache.tile(ref, link); tile != nil {
				if saved[i] == nil {
					saved[i] = make(map[string]string)
				}
				saved[i][tile.texture] = link
			}
		}
	}
	savedRendered := make(map[int]bool)
	var workers sync.WaitGroup
	stats := map[string]int{}
	record := func(category string) { stats[category]++ }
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
	probe := newGalleryProbe()
	client := probe.client(allow, base)
	previews = startImagesWithClient(ctx, &workers, true, client, nil)
	defer func() { cancel(); workers.Wait() }()
	const columns, tile, step, top = 3, 98, 106, 24
	marked := make(map[int]bool)
	decoded, drawn := map[string]bool{}, map[string]bool{}
	// A frame touch may only keep a fallback alive. Observe successful SDL
	// copies for each tile separately, excluding placeholders and unrelated UI.
	renderCopy := api.RenderCopy
	if renderCopy == nil || renderer == 0 {
		t.Fatal("gallery renderer unavailable")
	}
	copied := map[uintptr]bool{}
	api.RenderCopy = func(r, tx uintptr, src, dst *rect) int32 {
		rc := renderCopy(r, tx, src, dst)
		if rc == 0 && tx != 0 && r == renderer {
			copied[tx] = true
		}
		return rc
	}
	defer func() { api.RenderCopy = renderCopy }()
	height := step * min(9, max(1, (len(photos)+columns-1)/columns-1))
	bottom := step*((len(photos)+columns-1)/columns) - height
	for phase, offset := range []int{0, bottom, 0} {
		var panel rightPanelState
		stable := 0
		var lastRequests int
		ready, small, shown := 0, 0, 0
		for ctx.Err() == nil && stable < 7 {
			previews.collect()
			for link := range allow {
				if textures[previews.key(link)] != nil {
					decoded[photoCompatibilityURL(link)] = true
				}
			}
			frame++
			evict()
			fill(0, 0, W, H, theme.bg)
			clip(0, top, 340, height)
			panel.hits = panel.hits[:0]
			ready, small, shown = 0, 0, 0
			for i, m := range photos {
				x, y := 8+step*(i%columns), top+step*(i/columns)-offset
				clear(copied)
				panel.drawMediaTile(x, y, tile, m, false, false, top, height, nil, nil)
				if y+tile <= top || y >= top+height {
					continue
				}
				shown++
				var active *tex
				for _, link := range galleryLinks(m) {
					if link == "" {
						continue
					}
					if tx := textures[previews.key(link)]; tx != nil && copied[tx.id] {
						active = tx
						drawn[photoCompatibilityURL(link)] = true
						break
					}
				}
				for texture, link := range saved[i] {
					if tx := textures[previews.key(texture)]; tx != nil {
						decoded[photoCompatibilityURL(link)] = true
						if copied[tx.id] {
							active = tx
							drawn[photoCompatibilityURL(link)] = true
							savedRendered[i] = true
						}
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
			if len(previews.pending) == 0 && previews.previewRetryAt.IsZero() && lastRequests == probe.count("requests") && (ready == shown || len(previews.failures) > 0) {
				stable++
			} else {
				stable = 0
			}
			lastRequests = probe.count("requests")
			time.Sleep(time.Millisecond * 7)
		}
		t.Logf("gallery phase=%d total=%d visible=%d shown=%d small_crops=%d requests=%d failed_hops=%d denied=%d stable_frames=%d", phase, len(photos), shown, ready, small, probe.count("requests"), probe.count("failed_hops"), probe.count("denied"), stable)
		if stable < 7 || probe.count("denied") != 0 {
			t.Error("gallery failed to settle safely")
			break
		}
	}
	cancel()
	workers.Wait()
	counts := probe.summarize(photos, allow, marked, decoded, drawn, previews.failures)
	missing := counts.photos["not_found_or_gone"]
	missed := counts.photos["decoded_not_painted"] + counts.photos["decode_or_size_rejected"]
	unresolved := len(photos) - len(marked) - missing - missed
	t.Logf("gallery sources %v hops=%v", stats, probe.snapshotHops())
	t.Logf("gallery terminal_photos=%v source_outcomes=%v roles=%v", counts.photos, counts.terminal, counts.roles)
	t.Logf("gallery saved_candidates=%d saved_rendered=%d", len(saved), len(savedRendered))
	t.Logf("gallery total=%d rendered=%d unavailable_from_server=%d unresolved=%d missed_by_client=%d", len(photos), len(marked), missing, unresolved, missed)
	if counts.roles["untried_when_missing"] > 0 {
		t.Error("missing photo with an untried candidate")
	}
	if missed > 0 {
		t.Error("photo reached the client but was rejected or not rendered")
	}
	if len(marked) == 0 {
		t.Error("no selected photos rendered")
	}
	if len(marked) != len(photos) && os.Getenv("LIVE_PHOTO_REQUIRE_ALL") == "1" {
		t.Error("not all selected photos rendered")
	}
}
