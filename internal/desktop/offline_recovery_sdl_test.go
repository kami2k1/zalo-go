package desktop

import (
	"context"
	"encoding/binary"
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

// Exercise both the keyboard shortcut and the clickable retry row on the same
// SQLite checkpoint. The second response is terminal even though isOld=1.
func TestF5RetryTerminalHistorySDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	restore := saveSyncP2UIState()
	defer restore()
	initSDL(true)
	defer shutdown()
	focusMainSDLFixture(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("51", "Nhóm ngoại tuyến", 2)
	s.Add(unreadFixture("51", 501))
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := a.writeSetting(offlineWorkKey, offlineWork{Groups: map[model.ID]offlineGroupGap{"51": {After: "9400", Next: "9501"}}}); err != nil {
		t.Fatal(err)
	}
	var recent, old, seen atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			seen.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"51","isGroup":1,"lastMsgId":"500"}]}}`), nil
		case "/api/cm/getrecentv2":
			if recent.Add(1) == 1 {
				return syncP2JSONResp(r, 200, `{"error_code":42,"error_message":"offline"}`), nil
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
		case "/api/cm/getoldv2":
			old.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":42,"error_message":"no cursor available"}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	live = true
	installGroups(s, 4)
	selected = -1
	s.Select(-1)
	n := startNetwork(ctx, c, &wg)
	online = n
	n.hidden = knownHiddenState()
	n.attachArchive(a)
	defer func() { cancel(); n.close(); wg.Wait() }()
	dispatch := func(kind uint32, x, y int) {
		t.Helper()
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[:], kind)
		if kind == 0x300 {
			binary.LittleEndian.PutUint32(ev[20:], uint32(x))
		} else {
			ev[16], ev[18] = 1, 1
			binary.LittleEndian.PutUint32(ev[20:], uint32(logicalToWindowPx(x)))
			binary.LittleEndian.PutUint32(ev[24:], uint32(logicalToWindowPx(y)))
		}
		var dirty bool
		if running, _ := handleLoopEvent(&ev, &x, &y, &dirty); !running || !dirty {
			t.Fatalf("ignored SDL event %#x", kind)
		}
	}
	finish := func(label string) *reloadProgress {
		t.Helper()
		if !n.preloading {
			t.Fatal("reload did not start")
		}
		waitUntil(t, 4*time.Second, func() bool { n.tick(); groups.refresh(); return !n.preloading }, "F5 did not finish")
		if sheet == nil || sheet != n.reloadSheet {
			t.Fatal("missing F5 status sheet")
		}
		fill(0, 0, W, H, theme.bg)
		sheet.draw()
		if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" {
			snap(filepath.Join(dir, label+".png"))
		}
		return n.reloadProgress.Load()
	}
	dispatch(0x300, 1073741886, 0) // SDLK_F5
	p := finish("f5-disconnected")
	if !p.complete || p.pending != 1 || p.failed != 1 || p.issue == "" {
		t.Fatalf("lost failed page: %+v", p)
	}
	var work offlineWork
	if err := a.readSetting(offlineWorkKey, &work); err != nil || work.Groups["51"].Next != "9501" {
		t.Fatalf("lost checkpoint %v %+v", err, work)
	}
	b := sheet.bounds()
	for i, row := range sheet.rows {
		if row.title == "Tải lại tin mới" {
			dispatch(0x401, b.x+b.w/2, b.y+b.start+(i-sheet.scroll)*sheetRowH+sheetRowH/2)
			break
		}
	}
	p = finish("f5-reconnected")
	if recent.Load() != 2 || old.Load() != 0 || p.pending != 0 || p.failed != 0 || !p.complete {
		t.Fatalf("terminal page triggered another history fetch: recent=%d old=%d progress=%+v", recent.Load(), old.Load(), p)
	}
	work = offlineWork{}
	if err := a.readSetting(offlineWorkKey, &work); err != nil || len(work.Groups) != 0 {
		t.Fatalf("completed gap still pending: %+v %v", work, err)
	}
	if seen.Load() != 2 || s.Stats().Unread != 1 || selected != -1 {
		t.Fatalf("unopened chat changed: reads=%d unread=%d selected=%d", seen.Load(), s.Stats().Unread, selected)
	}
	unread = true
	if ids := groups.visible(); len(ids) != 1 || groups.rows[ids[0]].ID != "51" {
		t.Fatalf("wrong unread filter after F5: %v", ids)
	}
	// The error-detail and retry rows disappeared while loading. Enter must
	// not activate phone transfer just because it moved into the same slot.
	dispatch(0x300, 13, 0)
	if sheet != n.reloadSheet || n.preloading {
		t.Fatal("Enter activated a different action after the retry row moved")
	}
	dismissSheet()
}

func TestF5RemoteReadSurvivesRestart(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	// A historical import has a delivery boundary and no unread checkpoint.
	a.Put("51", inbox.Message{ID: "501", GlobalID: "9501", ClientID: "1501", UID: "12", At: 501, Text: "tin đã đọc trên điện thoại"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	last := "501"
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[{"idTo":"51","isGroup":1,"lastMsgId":"`+last+`"}]}}`), nil
		}
		t.Fatalf("unexpected request %s", r.URL.Path)
		return nil, nil
	})
	for _, cursor := range []string{"501", "500"} {
		last = cursor
		func() {
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(a)
			if err := a.restoreDirectory(t.Context(), s); err != nil {
				t.Fatal(err)
			}
			n := &network{ctx: t.Context(), c: c, archive: a}
			defer n.close()
			if !n.reloadMessages(s, a, nil) {
				t.Fatalf("reload failed %+v", n.reloadProgress.Load())
			}
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			rows, _, _ := s.Snapshot(nil, nil)
			if len(rows) != 1 || rows[0].LastID != "501" || s.Stats().Unread != 0 {
				t.Fatalf("stale server cursor %s revived an already read message after restart: unread=%d", cursor, s.Stats().Unread)
			}
		}()
	}
}

func TestF5QueuedAtReconnectUsesOnePass(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 4)
	selected = -1
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var calls atomic.Int32
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/preloadconvers/get-last-msgs" {
			calls.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	n := startNetwork(ctx, c, &wg)
	online = n
	defer func() { cancel(); n.close(); wg.Wait() }()
	// The preceding load has finished. Its queued F5 becomes eligible on
	// the same UI tick that consumes a transport reconnect notification.
	n.preloadAgain, n.reloadQueued = true, true
	n.lastPreload = time.Now().Add(-4 * time.Second)
	n.reconnectSync.Store(true)
	n.tick()
	waitUntil(t, 4*time.Second, func() bool { n.tick(); return !n.preloading }, "reconnect did not finish")
	if calls.Load() != 1 || n.preloadAgain || n.reloadQueued {
		t.Fatalf("reconnect scheduled duplicate reloads: calls=%d another=%v queued=%v", calls.Load(), n.preloadAgain, n.reloadQueued)
	}
}
