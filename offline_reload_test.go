package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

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
	W, H = 1100, 800
	initSDL(true)
	defer shutdown()
	defer closeSettingsModal()
	save := func(label string) {
		if folder := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); folder != "" {
			snap(filepath.Join(folder, label+".png"))
		}
	}
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		if mode == ModePhoneTransferV2 && len(libzprotoWasmBytes) == 0 {
			t.Log("V2 needs optional WASM")
			continue
		}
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
			clickHit("sync:version:" + transferProtocol(mode))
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
			dismissSheet()
		}()
	}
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
