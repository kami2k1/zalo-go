package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestFriendExtraProfileScopedCache(t *testing.T) {
	testSocialState(t)
	var calls atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.URL.Path != "/api/social/profile/extra" || req.URL.Query().Get("params") == "" {
			t.Errorf("unexpected %s %s", req.Method, req.URL.Path)
		}
		count := calls.Add(1)
		if count == 2 {
			return syncP2JSONResp(req, 200, `{"error_code":108}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"photos":["https://photo.zadn.vn/one","https://photo.zadn.vn/two","https://photo.zadn.vn/three","https://photo.zadn.vn/more"]}}`), nil
	})
	n := &network{ctx: t.Context(), c: c, wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "u201"}
	online = n
	now := time.Now()
	for range 100 {
		n.friendCardExtra("u201", now)
	}
	n.current = "u202"
	n.wg.Wait()
	if !n.friendCards.poll(now) || calls.Load() != 1 {
		t.Fatalf("duplicate or missing request %d", calls.Load())
	}
	e := n.friendCards.entries["u201"]
	if e.photos[2] != "https://photo.zadn.vn/three" || e.expires.Before(now.Add(299*time.Second)) {
		t.Fatalf("bad cache %+v", e)
	}
	if got := n.friendCardExtra("u202", now); got.photos[0] != "" {
		t.Fatal("switched conversation received previous photos")
	}
	n.wg.Wait()
	n.friendCards.poll(now)
	n.friendCardExtra("u202", now.Add(5*time.Second))
	n.current = "u201"
	n.friendCardExtra("u201", now.Add(4*time.Minute))
	n.wg.Wait()
	if calls.Load() != 2 {
		t.Fatal("redraw bypassed cooldown")
	}
	n.friendCardExtra("u201", now.Add(6*time.Minute))
	n.wg.Wait()
	if calls.Load() != 3 {
		t.Fatal("old cache never refreshed")
	}
	for _, id := range []model.ID{"u0", "u999", "u100"} {
		n.current = id
		n.friendCardExtra(id, now)
	}
	n.wg.Wait()
	if calls.Load() != 3 {
		t.Fatal("looked up cloud or self")
	}
	bad := decodeFriendExtras(json.RawMessage(`{"photos":["https://photo.zadn.vn/a","https://bad.invalid/p","https://photo.zadn.vn/3"],"cover":"//photo.zadn.vn/back"}`))
	if bad.photos[0] != "" || bad.cover != "https://photo.zadn.vn/back" {
		t.Fatal("bad photo list was retained")
	}
}

func TestFriendCardVisibilityAndHitsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	live = false
	initSDL(true)
	defer shutdown()
	online = &network{ctx: t.Context(), c: newSyncP2Client(t, "100", "999", func(*http.Request) (*http.Response, error) { t.Error("unexpected HTTP"); return nil, nil }), wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "u201"}
	g := &groupView{older: -1, noOlder: true, rows: []inbox.Row{{ID: "u201", Direct: true, Friend: true, Name: "Bạn bè"}, {ID: "u202", Direct: true, Friend: true, Name: "Bạn khác"}}}
	groups, selected, people = g, 0, nil
	if !friendStartEligible(g, 0, 5) || friendStartEligible(g, 0, 6) {
		t.Fatal("five message boundary")
	}
	online.friendCards.entries = map[model.ID]friendExtras{"u201": {expires: time.Now().Add(time.Minute), photos: [3]string{"https://photo.zadn.vn/1", "https://photo.zadn.vn/2", "https://photo.zadn.vn/3"}}}
	oldPreviews, oldHits := previews, timelineFriendPhotos
	previews, timelineFriendPhotos = nil, nil
	defer func() { previews, timelineFriendPhotos = oldPreviews, oldHits }()
	fill(0, 0, W, H, theme.field)
	if !g.drawFriendStartCard(W/2, W-20, H-20, 20, 0) || len(timelineFriendPhotos) != 3 {
		t.Fatal("three previews missing")
	}
	if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
		snap(filepath.Join(folder, "friend-start.png"))
	}
	r := timelineFriendPhotos[0].bounds
	if hit, ok := friendPhotoAt(int(r.X+2), int(r.Y+2)); !ok || hit.id != "u201" {
		t.Fatal("missed friend photo")
	}
	selected = 1
	if _, ok := friendPhotoAt(int(r.X+2), int(r.Y+2)); ok {
		t.Fatal("stale click opened another friend's photo")
	}
}
