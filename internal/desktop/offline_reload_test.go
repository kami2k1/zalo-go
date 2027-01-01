package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPreloadRecoversColdAndNewGroupsOutsideRequestWindow(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	for i := 1; i <= 205; i++ {
		a.Put(model.ID(fmt.Sprint(i)), inbox.Message{ID: "500", At: int64(1000 + i), UID: "9", Text: "cached"})
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	// Start the request before the directory has restored any sidebar rows.
	history := make(map[string]int)
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			params := decryptSyncP2QueryParams(t, r)
			var wire map[string]string
			if err := json.Unmarshal([]byte(fmt.Sprint(params["threadIdLocalMsgId"])), &wire); err != nil ||
				len(wire) != 40 || wire["205_1"] != "500" || wire["1_1"] != "" {
				t.Fatalf("preload window=%v err=%v", wire, err)
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"data":{"groupMsgs":[
				{"idTo":"1","msgId":"503","cliMsgId":"703","uidFrom":"9","ts":4000,"msgType":"webchat","content":"new head"},
				{"idTo":"301","msgId":"602","cliMsgId":"802","uidFrom":"9","ts":5500,"msgType":"webchat","content":"unknown group"}
			]}}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/cm/getrecentv2":
			params := decryptSyncP2QueryParams(t, r)
			id := fmt.Sprint(params["grid"])
			if params["grid"] == nil {
				id = fmt.Sprint(params["groupId"])
			}
			history[id]++
			switch id {
			case "1":
				if params["globalMsgId"] == "502" {
					return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"1","groupMsgs":[
						{"msgId":"501","uidFrom":"9","idTo":"1","ts":2000,"content":"missing"},
						{"msgId":"500","uidFrom":"9","idTo":"1","ts":1001,"content":"prior"}
					],"lastMsgId":"500","hasMore":true}}`), nil
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"1","groupMsgs":[
					{"msgId":"503","uidFrom":"9","idTo":"1","ts":4000,"content":"new head"},
					{"msgId":"502","uidFrom":"9","idTo":"1","ts":3000,"content":"middle"}
				],"lastMsgId":"502","hasMore":true}}`), nil
			case "301":
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"301","groupMsgs":[
					{"msgId":"602","uidFrom":"9","idTo":"301","ts":5500,"content":"unknown group"},
					{"msgId":"601","uidFrom":"9","idTo":"301","ts":5100,"content":"previous"}
				],"lastMsgId":"601","hasMore":true}}`), nil
			}
		}
		t.Fatalf("unexpected route %s", r.URL.Path)
		return nil, errors.New("unexpected route")
	})
	n := &network{ctx: t.Context(), c: c, archive: a, isE2EEThread: func(model.ID) bool { return false }}
	defer n.close()
	if !n.reloadMessages(s, a, nil) {
		t.Fatalf("reload failed: %+v", n.reloadProgress.Load())
	}
	if history["1"] != 2 || history["301"] != 1 || len(history) != 2 || s.Stats().Unread != 3 {
		t.Fatalf("history=%v unread=%d", history, s.Stats().Unread)
	}
	for id, want := range map[model.ID]int{"1": 4, "301": 2} {
		page, err := a.page(t.Context(), id, inbox.Message{})
		if err != nil || len(page) != want {
			t.Fatalf("group %s got %d archived messages, want %d, err=%v", id, len(page), want, err)
		}
	}
	if p := n.reloadProgress.Load(); p == nil || p.total != 2 || p.pages != 3 || p.added != 5 || !p.complete || p.failed != 0 {
		t.Fatalf("unexpected progress %+v", p)
	}
}

func TestOfflineReloadDoesNotMarkUnopenedMessagesSeen(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("51", "Nhóm chưa mở", 2)
	s.Add(unreadFixture("51", 500))
	if s.Stats().Unread != 1 {
		t.Fatalf("fixture unread=%d, want 1", s.Stats().Unread)
	}

	var paths []string
	last := 499
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, fmt.Sprintf(`{"error_code":0,"data":{"clearUnreadInfo":[
				{"idTo":"51","isGroup":1,"lastMsgId":"%d"},
				{"idTo":"51","isGroup":1,"msgId":"501"},
				{"idTo":"51","isGroup":1,"lastMsgId":"999","type":2,"sct":1},
				{"idTo":"52","isGroup":1,"lastMsgId":"999"}
			]}}`, last)), nil
		}
		t.Fatalf("F5 sent an unexpected request to %s", r.URL.Path)
		return nil, errors.New("unexpected route")
	})
	n := &network{ctx: t.Context(), c: c, archive: a}
	defer n.close()
	if !n.reloadMessages(s, a, nil) {
		t.Fatalf("reload failed: %+v", n.reloadProgress.Load())
	}
	if s.Stats().Unread != 1 {
		t.Fatalf("unopened message was marked seen during reload: unread=%d", s.Stats().Unread)
	}
	if len(paths) != 2 || paths[1] != "/api/preloadconvers/get-last-seen" {
		t.Fatalf("unexpected reload requests: %v", paths)
	}
	s.Add(unreadFixture("52", 501))
	if s.Stats().Unread != 2 {
		t.Fatal("unsolicited server clear leaked outside the requested batch")
	}
	last = 500
	if !n.reloadMessages(s, a, nil) || s.Stats().Unread != 0 {
		t.Fatal("confirmed remote read did not reach both requested conversations")
	}
}

func TestReloadRetainsMessagesAndReportsMissingReadCursors(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Backfill(event.GroupMessage{GroupID: "u31", Message: model.Message{MsgID: "600", IDTo: "100", UIDFrom: "31", CliMsgID: "900", TimestampMS: 3000, Content: "old"}})
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"msgs":[{"msgId":"601","uidFrom":"31","idTo":"100","cliMsgId":"901","ts":4000,"msgType":"webchat","content":"new"}]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":42,"error_message":"unavailable"}`), nil
		}
		t.Fatalf("unexpected request %s", r.URL.Path)
		return nil, errors.New("unexpected request")
	})
	n := &network{ctx: t.Context(), c: c, archive: a}
	defer n.close()
	if n.reloadMessages(s, a, nil) {
		t.Fatal("unknown read cursors reported as full success")
	}
	p := n.reloadProgress.Load()
	if !p.complete || !p.seenPending || p.added != 1 || p.failed != 0 || s.Stats().Unread != 1 {
		t.Fatalf("read failure discarded a message: %+v %+v", p, s.Stats())
	}
	n.showReloadSheet()
	defer dismissSheet()
	for _, r := range sheet.rows {
		if strings.Contains(r.detail, "get-last-seen") {
			return
		}
	}
	t.Fatal("read status failure not shown")
}

func TestOfflineReloadLongHistoryYieldsAndContinuesPastTwentyPages(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	for _, id := range []model.ID{"51", "52"} {
		s.Backfill(unreadFixture(id, 500))
	}
	var long, short int
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[
				{"idTo":"51","msgId":"525","globalMsgId":"9525","uidFrom":"9","ts":525,"content":"long"},
				{"idTo":"52","msgId":"501","globalMsgId":"9501","uidFrom":"9","ts":501,"content":"short"}
			]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/cm/getrecentv2":
			params := decryptSyncP2QueryParams(t, r)
			if params["groupId"] == "52" || params["grid"] == "52" {
				short++
				if long > offlinePagesPerTurn {
					t.Fatalf("short history blocked for %d pages", long)
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"52","groupMsgs":[],"hasMore":false}}`), nil
			}
			if long > 25 || long > 0 && fmt.Sprint(params["globalMsgId"]) != fmt.Sprint(9526-long) {
				t.Fatalf("stale or repeated cursor on page %d", long+1)
			}
			mid := 525 - long
			long++
			return syncP2JSONResp(r, 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"51","groupMsgs":[
				{"idTo":"51","msgId":"%d","globalMsgId":"%d","uidFrom":"9","ts":%d,"content":"history"}
			],"lastMsgId":"%d","hasMore":true}}`, mid, 9000+mid, mid, 9000+mid)), nil
		}
		t.Fatalf("unexpected route %s", r.URL.Path)
		return nil, errors.New("unexpected request")
	})
	n := &network{ctx: t.Context(), c: c, archive: a}
	defer n.close()
	if !n.reloadMessages(s, a, nil) || long != 26 || short != 1 || s.Stats().Unread != 26 {
		t.Fatalf("long=%d short=%d unread=%d progress=%+v", long, short, s.Stats().Unread, n.reloadProgress.Load())
	}
	var work offlineWork
	if err := a.readSetting(offlineWorkKey, &work); err != nil || len(work.Groups) != 0 {
		t.Fatalf("finished work still pending: %+v %v", work, err)
	}
}

func TestOfflineRestartRecoversUnopenedGroupsAndResumes(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	a, e := openArchive(root, "100")
	if e != nil {
		t.Fatal(e)
	}
	for _, id := range []model.ID{"51", "52"} {
		a.Put(id, inbox.Message{ID: "500", GlobalID: "500", UID: "9", Text: "prior", At: 1000, ClientID: "700"})
		if err := a.UpsertCloudSegment(id, cloudSegment{StartMID: "481", EndMID: "500"}); err != nil {
			t.Fatal(err)
		}
	}
	if a.Flush() != nil {
		t.Fatal("fixture flush")
	}
	a.close()
	var calls int
	var first = true
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			if !first {
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[{"msgId":"503","uidFrom":"9","cliMsgId":"703","idTo":"g51","ts":4000,"msgType":"webchat","content":"head"}]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/conv/cm/grOfl":
			req := decryptSyncP2QueryParams(t, r)
			if req["queueInfo"] != "511_0" || req["lastMsgId"] != "-1" || req["lastActId"] != "701" {
				t.Error("wrong pre-overflow cursor")
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"grids":["52","g52"],"evict":false}}`), nil
		case "/api/cm/getrecentv2":
			calls++
			req := decryptSyncP2QueryParams(t, r)
			if req["grid"] == "52" || req["groupId"] == "52" {
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"52","groupMsgs":[{"msgId":"510","uidFrom":"9","cliMsgId":"710","idTo":"g52","ts":2000,"msgType":"webchat","content":"only from overflow"}],"hasMore":false}}`), nil
			}
			if req["globalMsgId"] == "502" {
				if first {
					return syncP2JSONResp(r, 200, `{"error_code":500}`), nil
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[{"msgId":"501","uidFrom":"9","cliMsgId":"701","idTo":"g51","ts":2000,"msgType":"webchat","content":"missing"},{"msgId":"500","uidFrom":"9","cliMsgId":"700","idTo":"g51","ts":1000,"msgType":"webchat","content":"prior"}],"hasMore":false}}`), nil
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[{"msgId":"503","uidFrom":"9","cliMsgId":"703","idTo":"g51","ts":4000,"msgType":"webchat","content":"head"},{"msgId":"502","uidFrom":"9","cliMsgId":"702","idTo":"g51","ts":3000,"msgType":"webchat","content":"middle"}],"lastMsgId":"502","hasMore":true}}`), nil
		}
		t.Errorf("unexpected route %s", r.URL.Path)
		return nil, errors.New("unexpected route")
	})
	for pass := 0; pass < 2; pass++ {
		func() {
			ar, err := openArchive(root, "100")
			if err != nil {
				t.Fatal(err)
			}
			defer ar.close()
			s := inbox.NewPrivate()
			defer s.Close()
			s.SetSink(ar)
			if err := ar.restoreDirectory(t.Context(), s); err != nil {
				t.Fatal(err)
			}
			n := &network{ctx: t.Context(), c: c, archive: ar, isE2EEThread: func(model.ID) bool { return false }}
			defer n.close()
			online = n
			var overflow map[string]string
			if first {
				overflow = map[string]string{"511_0": "701"}
			}
			ok := n.reloadMessages(s, ar, overflow)
			p := n.reloadProgress.Load()
			if p == nil || !p.complete || ok == first || n.current != "" {
				t.Fatalf("pass %d state=%+v ok=%v", pass, p, ok)
			}
			if first && (p.total != 2 || p.added != 3 || p.failed != 1) {
				t.Fatalf("partial recovery %+v", p)
			}
			if !first && (p.total != 1 || p.added != 1 || p.failed != 0) {
				t.Fatalf("resume %+v", p)
			}
			if !first && s.Stats().Unread != 4 {
				t.Fatalf("resume lost an unread message below the restored head: %+v", s.Stats())
			}
			if err := ar.Flush(); err != nil {
				t.Fatal(err)
			}
			page, err := ar.page(t.Context(), "51", inbox.Message{})
			if err != nil || len(page) != 3+pass {
				t.Fatalf("pass %d reconstructed %d messages, err=%v", pass, len(page), err)
			}
			other, err := ar.page(t.Context(), "52", inbox.Message{})
			if err != nil || len(other) != 2 {
				t.Fatalf("overflow did not load unopened group, n=%d err=%v", len(other), err)
			}
			n.showReloadSheet()
			if sheet == nil || !strings.Contains(sheet.rows[0].title, p.stage) {
				t.Fatal("missing progress result")
			}
			dismissSheet()
		}()
		first = false
	}
	if calls != 4 {
		t.Fatalf("expected only failed page to retry, got %d requests", calls)
	}
}

type halfChunkAPI struct {
	*mockTransferAPI
	inspect func()
	total   int64
}

func (a halfChunkAPI) DownloadChunkProgress(_ context.Context, _ string, report func(int64, int64)) ([]byte, error) {
	report(1<<20, a.total)
	a.inspect()
	return nil, errors.New("end of partial download fixture")
}

func TestSyncButtonsSDLChooseProtocolsAndShowReception(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restore := saveSyncP2UIState()
	defer restore()
	resetSettingsProfP5TestState(t)
	oldSheetRef, oldManager := transferStatusSheetRef, transferStatusSheetManager
	defer func() { transferStatusSheetRef, transferStatusSheetManager = oldSheetRef, oldManager }()
	oldTick, hidden, minimized := transferStatusNextTick, windowHidden, windowMinimized
	defer func() { transferStatusNextTick, windowHidden, windowMinimized = oldTick, hidden, minimized }()
	W, H = 1100, 800
	wasLive := live
	live = false
	initSDL(true)
	live = wasLive
	// A hidden SDL renderer is used for screenshots. Exercise the same
	// scheduling path as a visible desktop window.
	windowHidden, windowMinimized = false, false
	defer shutdown()
	defer closeSettingsModal()
	save := func(label string) {
		if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
			snap(filepath.Join(folder, label+".png"))
		}
	}
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		func() {
			_, _, api, m, _ := openTestTransferSetup(t, "100")
			n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 8)}
			online = n
			phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
			defer releasePhoneTransferForNetwork(n)
			n.publishReload(reloadProgress{complete: true, stage: "Đã cập nhật · 3 tin mới", added: 3, received: 4})
			n.showReloadSheet()
			if sheet == nil || !strings.Contains(sheet.rows[0].detail, "4 tin") {
				t.Fatal("missing F5 count")
			}
			n.publishReload(reloadProgress{stage: "Đang tải bù lịch sử nhóm", received: 12356, added: 12354, done: 14, total: 60, pages: 249})
			n.offlineReceived.Store(398)
			n.updateReloadSheet()
			fill(0, 0, W, H, theme.bg)
			sheet.draw()
			save("sync-history")
			dismissSheet()
			clickHit := func(id string) {
				t.Helper()
				for _, hit := range settingsUI.hits {
					if hit.id == id {
						if !settingsModalClick(int(hit.r.X+hit.r.W/2), int(hit.r.Y+hit.r.H/2)) {
							t.Fatal("button rejected")
						}
						return
					}
				}
				t.Fatal("missing " + id)
			}
			draw := func() { openSettingsModal(settingsTabSync); fill(0, 0, W, H, theme.bg); drawSettingsModal() }
			draw()
			save("sync-options")
			clickHit("sync:phone2pc")
			if settingsModalOpen() || sheet == nil || len(sheet.rows) != 3 || sheet.rows[1].title != "Đồng bộ V2" || sheet.rows[2].title != "Đồng bộ V1" {
				t.Fatal("settings did not open protocol picker")
			}
			fill(0, 0, W, H, theme.bg)
			sheet.draw()
			save("sync-versions")
			dismissSheet()
			started := make(chan TransferMode, 1)
			release := make(chan struct{})
			var once sync.Once
			done := func() { once.Do(func() { close(release) }) }
			defer done()
			handler := func(m TransferMode) (json.RawMessage, error) {
				started <- m
				select {
				case <-release:
				case <-time.After(5 * time.Second):
				}
				return nil, errors.New("mock stop")
			}
			api.onPullV1 = func(map[string]any) (json.RawMessage, error) { return handler(ModePhoneTransferV1) }
			api.onRequestV2 = func(map[string]any) (json.RawMessage, error) { return handler(ModePhoneTransferV2) }
			draw()
			clickHit("sync:phone2pc")
			if sheet == nil {
				t.Fatal("missing protocol picker")
			}
			clicked := false
			for _, row := range sheet.rows {
				if row.title == "Đồng bộ "+transferProtocol(mode) {
					row.pick()
					clicked = true
					break
				}
			}
			if !clicked {
				t.Fatalf("missing %s choice", mode)
			}
			if sheet == nil || sheet != transferStatusSheetRef || settingsModalOpen() {
				t.Fatal("no immediate status dialog")
			}
			select {
			case got := <-started:
				if got != mode {
					t.Fatal("wrong selected protocol")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("no request")
			}
			refreshPhoneTransferUI(n)
			if len(sheet.rows) < 2 || !strings.Contains(sheet.rows[1].title, "0 byte") || !strings.Contains(sheet.rows[1].title, transferProtocol(mode)) {
				t.Fatal("status did not identify mode and zero bytes")
			}
			fill(0, 0, W, H, theme.bg)
			sheet.draw()
			save("sync-wait-" + transferProtocol(mode))
			done()
			until := time.Now().Add(3 * time.Second)
			for !m.Snapshot().CanStart && time.Now().Before(until) {
				time.Sleep(time.Millisecond)
			}
			if !m.Snapshot().CanStart {
				t.Fatal("test transfer did not finish")
			}
			refreshPhoneTransferUI(n)
			if !strings.Contains(sheet.rows[0].title, "không thành công") {
				t.Fatal("transport error not visible")
			}
			m.mu.Lock()
			m.setStateLocked(TransferReceiving, TransferErrNone, "")
			m.mobileConfirmed = true
			m.waitStarted = time.Now().Add(-156 * time.Second)
			m.waitDeadline = m.waitStarted.Add(10 * time.Minute)
			if mode == ModePhoneTransferV1 {
				m.recordControlLocked("syncmsgmb", "user_confirm", "1")
				m.crossDBPending = true
			} else {
				m.recordControlLocked("transfer_sync2", "transfer_status", "4")
			}
			m.mu.Unlock()
			openPhoneTransferStatusSheet(m)
			prev := sheet
			sheet.hoverRow = 4
			transferStatusNextTick = time.Now().Add(-time.Millisecond)
			if !refreshPhoneTransferUI(n) || prev != sheet || sheet.hoverRow != 4 || len(sheet.rows) < 7 ||
				!strings.Contains(sheet.rows[0].detail, "đóng gói") || strings.Contains(sheet.rows[0].title, "%") ||
				!strings.Contains(sheet.rows[2].title, "Còn") || !strings.Contains(sheet.rows[3].title, "Tín hiệu cuối") {
				t.Fatalf("waiting timer: same=%v hover=%d rows=%d hidden=%v next=%v head=%q detail=%q", prev == sheet, sheet.hoverRow, len(sheet.rows), windowHidden, transferStatusNextTick, sheet.rows[0].title, sheet.rows[0].detail)
			}
			sheet.hoverRow = -1
			fill(0, 0, W, H, theme.bg)
			sheet.draw()
			save("sync-pack-" + transferProtocol(mode))
			if mode == ModePhoneTransferV2 {
				m.mu.Lock()
				m.mobileStatus = MobileStatusBypassConfirmed
				m.waitStarted = time.Now().Add(-2 * time.Second)
				m.waitDeadline = m.waitStarted.Add(10 * time.Second)
				m.recordControlLocked("transfer_sync2", "transfer_status", "5")
				m.mu.Unlock()
				openPhoneTransferStatusSheet(m)
				fill(0, 0, W, H, theme.bg)
				sheet.draw()
				if !strings.Contains(sheet.rows[0].title, "Không cần xác nhận") || !strings.Contains(sheet.rows[2].detail, "upload_batch") {
					t.Fatal("V2 bypass must still wait for a batch")
				}
				save("sync-status-5")
			}
			m.mu.Lock()
			m.setStateLocked(TransferFailed, TransferErrReceiveTimeout, "")
			m.mu.Unlock()
			openPhoneTransferStatusSheet(m)
			expectedLimit := "10:00"
			if mode == ModePhoneTransferV2 {
				expectedLimit = "00:10"
			}
			if !transferStatusNextTick.IsZero() || !strings.Contains(sheet.rows[2].title, expectedLimit) {
				t.Fatal("failed transfer kept ticking or hid the wait limit")
			}
			fill(0, 0, W, H, theme.bg)
			sheet.draw()
			save("sync-timeout-" + transferProtocol(mode))
			m.finishTransferWait()
			// Check the live transport callback while the read is in progress.
			// A server without Content-Length must never produce a guessed %.
			for _, total := range []int64{2 << 20, 0} {
				m.mu.Lock()
				m.setStateLocked(TransferReceiving, TransferErrNone, "")
				m.api = halfChunkAPI{api, func() {
					if !refreshPhoneTransferUI(n) || sheet == nil || len(sheet.rows) < 2 {
						t.Fatal("chunk progress did not refresh the open sheet")
					}
					first, count := sheet.rows[0], sheet.rows[1]
					if !strings.Contains(count.title, "1.0 MiB") || !strings.Contains(count.detail, "Đang nhận gói 1") || strings.Contains(first.title, "%") != (total > 0) || (first.progressPercent != 0) != (total > 0) {
						t.Fatalf("bad byte progress: %s / %s / %s", first.title, count.title, count.detail)
					}
					if total > 0 {
						if !strings.Contains(first.title, "50%") || first.progressPercent != 50 || !strings.Contains(first.detail, "2.0 MiB") {
							t.Fatalf("missing progress: %s, %s", first.title, first.detail)
						}
						fill(0, 0, W, H, theme.bg)
						sheet.draw()
						save("sync-receiving-" + transferProtocol(mode))
					}
				}, total}
				m.mu.Unlock()
				_, _ = m.downloadWithProgress(t.Context(), "https://test.invalid/mock")
			}
			m.transition(TransferCompleted)
			dismissSheet()
		}()
	}
}

func TestOfflineNewHeadWhileResumingGap(t *testing.T) {
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	// 502..503 were received on the previous run. A crash before the
	// next page checkpoint can leave 502 on disk and in a retried page.
	prior := inbox.NewPrivate()
	prior.SetSink(a)
	for _, mid := range []int{500, 502, 503} {
		ev := unreadFixture("51", mid)
		ev.GlobalMsgID = ev.MsgID
		if mid == 500 {
			prior.Backfill(ev)
		} else {
			prior.Replay(ev, "500")
		}
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	prior.Close()
	old := offlineWork{Groups: map[model.ID]offlineGroupGap{"51": {After: "500", Next: "503"}}}
	if err := a.writeSetting(offlineWorkKey, old); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if got := s.Stats().Unread; got != 2 {
		t.Fatalf("restored unread=%d", got)
	}
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[{"idTo":"51","msgId":"505","uidFrom":"9","ts":50500,"content":"newest"}]}}`), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/cm/getrecentv2":
			req := decryptSyncP2QueryParams(t, r)
			calls++
			if calls == 1 && req["globalMsgId"] != "503" {
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[
					{"idTo":"51","msgId":"505","uidFrom":"9","ts":50500,"content":"newest"},
					{"idTo":"51","msgId":"504","uidFrom":"9","ts":50400,"content":"new"},
					{"idTo":"51","msgId":"503","uidFrom":"9","ts":503,"content":"old head"}],"hasMore":true,"lastMsgId":"503"}}`), nil
			}
			if calls == 2 && req["globalMsgId"] == "503" {
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"51","groupMsgs":[
					{"idTo":"51","msgId":"502","uidFrom":"9","ts":502,"content":"already archived"},
					{"idTo":"51","msgId":"501","uidFrom":"9","ts":501,"content":"gap"},
					{"idTo":"51","msgId":"500","uidFrom":"9","ts":500,"content":"old"}],"hasMore":false}}`), nil
			}
		}
		return nil, errors.New("unexpected gap page")
	})
	n := &network{ctx: t.Context(), c: c, archive: a}
	defer n.close()
	ok := n.reloadMessages(s, a, nil)
	p := n.reloadProgress.Load()
	if !ok || calls != 2 || p.added != 3 || p.done != 1 || s.Stats().Unread != 5 {
		t.Fatalf("new preview hid pending history or duplicate counted: calls=%d progress=%+v unread=%d", calls, p, s.Stats().Unread)
	}
	page, err := a.page(t.Context(), "51", inbox.Message{})
	if err != nil || len(page) != 6 {
		t.Fatalf("history length %d err=%v", len(page), err)
	}
}

func TestReloadF5CoalescesRepeatedRequestsWhileLoading(t *testing.T) {
	testSocialState(t)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var calls atomic.Int32
	first, release := make(chan struct{}), make(chan struct{})
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/preloadconvers/get-last-msgs" {
			if calls.Add(1) == 1 {
				close(first)
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupMsgs":[]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 4)
	selected = -1
	n := startNetwork(ctx, c, &wg)
	online = n
	defer func() { cancel(); n.close(); wg.Wait() }()
	keyDown(1073741886, false)
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("F5 did not start")
	}
	prev := sheet
	for range 8 {
		keyDown(1073741886, false)
	}
	if !n.reloadQueued || !n.preloadAgain || sheet != prev || calls.Load() != 1 {
		t.Fatal("duplicate F5 did not queue exactly one pass")
	}
	found := false
	for _, r := range sheet.rows {
		found = found || strings.Contains(r.title, "Đã nhận yêu cầu F5")
	}
	if !found {
		t.Fatal("queued F5 was not visible")
	}
	n.lastPreload = time.Now().Add(-4 * time.Second)
	close(release)
	waitUntil(t, 4*time.Second, func() bool { n.tick(); return !n.preloading && !n.preloadAgain && calls.Load() >= 2 }, "queued F5 did not finish")
	if calls.Load() != 2 || n.reloadQueued || sheet != prev {
		t.Fatalf("calls=%d queued=%v", calls.Load(), n.reloadQueued)
	}
	dismissSheet()
}

func TestReloadNoFocusCanRefreshWithoutSelecting(t *testing.T) {
	testSocialState(t)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/preloadconvers/get-last-msgs" {
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"msgs":[{"msgId":"601","uidFrom":"31","idTo":"100","cliMsgId":"901","ts":4000,"msgType":"webchat","content":"direct"}]}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 4)
	selected = -1
	n := startNetwork(ctx, c, &wg)
	online = n
	defer func() { cancel(); n.close(); wg.Wait() }()
	keyDown(1073741886, false)
	if sheet == nil || !strings.Contains(sheet.title, "máy tắt") {
		t.Fatal("F5 did not report work")
	}
	until := time.Now().Add(3 * time.Second)
	for n.preloading && time.Now().Before(until) {
		n.tick()
		time.Sleep(time.Millisecond)
	}
	if n.current != "" || n.preloading || !strings.Contains(sheet.rows[0].title, "1 tin mới") {
		t.Fatal("startup refresh did not show received count")
	}
	_ = c.Handle.Dispatch(ctx, event.RawFrame{Cmd: 511, Payload: json.RawMessage(`{"groupMsgs":[{"msgId":"101"},{"msgId":"102"}]}`)})
	until = time.Now().Add(time.Second)
	for n.offlineReceived.Load() == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	n.tick()
	if !strings.Contains(sheet.rows[1].title, "2 tin") {
		t.Fatal("offline queue count did not update")
	}
	dismissSheet()
	n.tick()
	if sheet != nil {
		t.Fatal("dismissed progress reopened")
	}
}
