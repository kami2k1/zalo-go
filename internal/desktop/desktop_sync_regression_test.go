package desktop

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestLoginTransferRoutesNewestHintToPhone(t *testing.T) {
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		t.Run(string(mode), func(t *testing.T) {
			testSocialState(t)
			_, _, api, m, _ := openTestTransferSetup(t, "100")
			n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 8)}
			online = n
			phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
			defer releasePhoneTransferForNetwork(n)
			old := settingsUI.prefs.AutoSync
			defer func() { settingsUI.prefs.AutoSync = old }()
			settingsUI.prefs.AutoSync = true
			n.directory.startedEmpty = true
			resolver := &reviewModeResolver{mockTransferAPI: api, mode: mode, source: make(chan phoneSyncSource, 2)}
			m.api = resolver
			got := make(chan bool, 2)
			api.onPullV1 = func(p map[string]any) (json.RawMessage, error) {
				got <- p["temp_key"] == "new"
				return nil, errors.New("stop fixture")
			}
			api.onRequestV2 = func(p map[string]any) (json.RawMessage, error) {
				got <- p["data"].(map[string]any)["tempKey"] == "new"
				return nil, errors.New("stop fixture")
			}
			now := time.Now()
			deliver := func(imei, key string, age time.Duration) {
				d, _ := json.Marshal(map[string]string{"imei": imei, "temp_key": key})
				handleNetworkSyncState(n, event.SyncState{ActType: "transfer_msg", Action: "transfer_after_login", Data: d, TimestampMS: now.Add(-age).UnixMilli()})
			}
			deliver("another", "wrong", 0)
			deliver(m.imei, "expired", 11*time.Minute)
			deliver(m.imei, "", 0)
			if !m.loginTransferDeadline().IsZero() {
				t.Fatal("wrong device, expired or empty hint accepted")
			}
			deliver(m.imei, "new", time.Second)
			deliver(m.imei, "old", 3*time.Second)
			if !n.presentLoginTransfer(now.Add(time.Second)) || sheet == nil {
				t.Fatal("no login transfer UI")
			}
			select {
			case ok := <-got:
				if !ok {
					t.Fatal("phone request lost or replaced latest hint")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("no phone request")
			}
			if <-resolver.source != phoneSyncAuto {
				t.Fatal("wrong source")
			}
			deadline := time.Now().Add(3 * time.Second)
			for !m.Snapshot().CanStart && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if !m.Snapshot().CanStart {
				t.Fatal("worker still active")
			}
			deliver(m.imei, "new", time.Second)
			if !m.loginTransferDeadline().IsZero() {
				t.Fatal("replayed login hint accepted")
			}
		})
	}
}

func TestLoginTransferPresentsChoiceForExistingHistory(t *testing.T) {
	testSocialState(t)
	_, _, _, m, _ := openTestTransferSetup(t, "100")
	n := &network{ctx: t.Context()}
	online = n
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
	defer releasePhoneTransferForNetwork(n)
	now := time.Now()
	m.acceptLoginTransfer([]byte(`{"imei":"test-imei-001","temp_key":"hint"}`), now.UnixMilli(), now)
	if !n.presentLoginTransfer(now.Add(time.Second)) || sheet == nil || len(sheet.rows) != 4 ||
		sheet.rows[1].title != "Đồng bộ V2" || sheet.rows[2].title != "Đồng bộ V1" || sheet.rows[3].title != "Để sau" || m.Snapshot().State != TransferIdle {
		t.Fatal("expected prompt, no automatic overwrite")
	}
	dismissSheet()
	openPhoneProtocolSheet(m, phoneSyncSettings)
	if len(sheet.rows) != 3 || sheet.rows[1].title != "Đồng bộ V2" || sheet.rows[2].title != "Đồng bộ V1" {
		t.Fatal("missing protocol choices")
	}
}

func TestLoginTransferExplicitVersionsKeepNewestPhoneRequest(t *testing.T) {
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		t.Run(string(mode), func(t *testing.T) {
			testSocialState(t)
			_, _, api, m, _ := openTestTransferSetup(t, "100")
			n := &network{ctx: t.Context(), bgSyncActions: make(chan func(), 8)}
			online = n
			phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
			defer releasePhoneTransferForNetwork(n)
			got := make(chan bool, 2)
			api.onPullV1 = func(p map[string]any) (json.RawMessage, error) {
				got <- mode == ModePhoneTransferV1 && p["temp_key"] == "recent"
				return nil, errors.New("end of fixture")
			}
			api.onRequestV2 = func(p map[string]any) (json.RawMessage, error) {
				got <- mode == ModePhoneTransferV2 && p["data"].(map[string]any)["tempKey"] == "recent"
				return nil, errors.New("end of fixture")
			}
			now := time.Now()
			m.acceptLoginTransfer([]byte(`{"imei":"test-imei-001","temp_key":"old"}`), now.Add(-time.Second).UnixMilli(), now)
			if !n.presentLoginTransfer(now.Add(time.Second)) || sheet == nil || len(sheet.rows) != 4 {
				t.Fatal("missing per-protocol login choices")
			}
			m.acceptLoginTransfer([]byte(`{"imei":"test-imei-001","temp_key":"recent"}`), now.UnixMilli(), now)
			i := 1
			if mode == ModePhoneTransferV1 {
				i = 2
			}
			sheet.rows[i].pick()
			select {
			case ok := <-got:
				if !ok {
					t.Fatal("wrong protocol or stale phone authorization")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("no request was made")
			}
			select {
			case <-n.bgSyncActions:
			case <-time.After(4 * time.Second):
				t.Fatal("transfer did not release its worker")
			}
			if m.phoneSyncRetrySource() != phoneSyncFirstLogin || !m.loginTransferDeadline().IsZero() || !m.Snapshot().CanStart {
				t.Fatal("incorrect source, pending hint or lingering transfer worker")
			}
			m.mu.Lock()
			m.mode, m.state, m.errCode = ModePhoneTransferV1, TransferFailed, TransferErrV1Format
			m.mu.Unlock()
			openPhoneTransferStatusSheet(m)
			for _, row := range sheet.rows {
				if row.title == "Thử đồng bộ V2" && row.pick != nil {
					return
				}
			}
			t.Fatal("unsupported legacy database offered no direct V2 retry")
		})
	}
}

func TestRestartUnreadAndVisibleGroupSeen(t *testing.T) {
	testSocialState(t)
	oldWin, oldSDL, f, h, minim := win, sdlWindowLive, windowFocused, windowHidden, windowMinimized
	oldDown := connectionDown.Swap(false)
	defer func() {
		win, sdlWindowLive, windowFocused, windowHidden, windowMinimized = oldWin, oldSDL, f, h, minim
		connectionDown.Store(oldDown)
	}()
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	s.SetSink(a)
	s.Add(event.GroupMessage{GroupID: "51", Message: model.Message{MsgID: "500", CliMsgID: "700", UIDFrom: "12", IDTo: "51", MsgType: model.MsgTypeText, TimestampMS: 1000, Content: "unread"}})
	rows, _, _ := s.Snapshot(nil, nil)
	if err := a.writeSetting(directoryKey, storedNames(rows)); err != nil {
		t.Fatal(err)
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = inbox.NewPrivate()
	defer s.Close()
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if s.Stats().Unread != 1 {
		t.Fatalf("saved unread lost on restart: %d", s.Stats().Unread)
	}
	raw := []byte(`{"groupMsgs":[{"idTo":"g51","msgId":"500","cliMsgId":"700","uidFrom":"12","ts":1000,"msgType":"webchat","content":"old"},{"idTo":"g51","msgId":"501","cliMsgId":"701","uidFrom":"12","ts":2000,"msgType":"webchat","content":"new"}]}`)
	for range 2 {
		applyPreviewsAfter(raw, "100", "999", s, map[string]string{"51_1": "500"})
	}
	rows, _, _ = s.Snapshot(nil, nil)
	if rows[0].Unread != 2 || rows[0].LastID != "501" {
		t.Fatalf("offline replay not counted once: %+v", rows)
	}
	var wg sync.WaitGroup
	sent := make(chan string, 2)
	client := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		sent <- r.URL.Path
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	n := &network{ctx: t.Context(), c: client, current: "51", wg: &wg, hidden: knownHiddenState()}
	n.sharing.enabled.Store(true)
	n.sharing.incoming = make(chan incomingReceipt, 2)
	groups = &groupView{rows: rows, store: s, personal: &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}}
	online = n
	selected = 0
	n.queueUnreadSeen(rows[0])
	if len(n.sharing.pending) != 2 || len(n.sharing.delivered) != 0 {
		t.Fatalf("missing seen candidates or spurious delivered receipt: pending=%d", len(n.sharing.pending))
	}
	s.Select(0)
	win, sdlWindowLive, windowFocused, windowHidden, windowMinimized = 1, true, false, false, false
	hits = []messageHit{{y: top + 20, h: 32, m: inbox.Message{ID: "501", ClientID: "701", ThreadID: "51"}}}
	now := time.Now()
	n.drainActivitySafely(now)
	wg.Wait()
	if len(sent) != 0 {
		t.Fatal("sent while unfocused")
	}
	windowFocused = true
	n.drainActivitySafely(now.Add(time.Second))
	wg.Wait()
	n.drainActivitySafely(now.Add(2 * time.Second))
	if len(sent) != 1 || <-sent != "/api/group/seenv2" || len(n.sharing.pending) != 0 {
		t.Fatal("visible group did not produce exactly one acknowledged seen")
	}
	if s.Stats().Unread != 0 {
		t.Fatal("badge still set after select")
	}
}

func TestQueueUnreadSeenCollectsAllUnreadStoreMessages(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	for i, id := range []string{"501", "502", "503"} {
		s.Add(event.GroupMessage{GroupID: "51", Message: model.Message{
			MsgID:       model.ID(id),
			CliMsgID:    []string{"701", "702", "703"}[i],
			UIDFrom:     "12",
			IDTo:        "51",
			MsgType:     model.MsgTypeText,
			TimestampMS: int64(2000 + i),
			Content:     "unread",
		}})
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || rows[0].Unread != 3 {
		t.Fatalf("expected three unread group messages, got %+v", rows)
	}
	n := &network{}
	n.sharing.enabled.Store(true)
	groups = &groupView{rows: rows, store: s, personal: &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}}
	n.queueUnreadSeen(rows[0])
	if len(n.sharing.pending) != 3 {
		t.Fatalf("open conversation queued %d seen candidates, want 3", len(n.sharing.pending))
	}
	for _, id := range []string{"501", "502", "503"} {
		if _, ok := n.sharing.pending[receiptKey{"51", model.ID(id)}]; !ok {
			t.Fatalf("missing seen candidate for unread message %s", id)
		}
	}
}

func TestFirstUpgradeReconcilesUnknownReadState(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	applyPreviews([]byte(`{"groupMsgs":[{"idTo":"g51","msgId":"501","cliMsgId":"701","uidFrom":"12","ts":2000,"msgType":"webchat","content":"new"}]}`), "100", s)
	if s.Stats().Unread != 0 {
		t.Fatal("first preview invented an unread")
	}
	s.ReconcileLastSeen("51", "500")
	if s.Stats().Unread != 1 {
		t.Fatal("server cursor did not recover old archive badge")
	}
	s.Select(0)
	s.Select(-1)
	s.ReconcileLastSeen("51", "500")
	if s.Stats().Unread != 0 {
		t.Fatal("stale phone cursor undid local read")
	}
}

func TestPreloadReceiptsAndExplicitSilentMessages(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	raw := []byte(`{
	"msgs":[
		{"idTo":23,"uidFrom":0,"msgId":7001,"cliMsgId":21,"ts":1000,"msgType":"webchat","content":"delivered"},
		{"idTo":24,"uidFrom":0,"msgId":7002,"cliMsgId":22,"ts":1100,"msgType":"webchat","content":"seen"},
		{"idTo":25,"uidFrom":0,"msgId":7003,"cliMsgId":23,"ts":1200,"msgType":"webchat","content":"self echo"}],
	"groupMsgs":[
		{"idTo":51,"uidFrom":0,"msgId":8001,"cliMsgId":24,"ts":1300,"msgType":"webchat","content":"group seen"},
		{"idTo":51,"uidFrom":11,"msgId":8002,"cliMsgId":25,"ts":1400,"msgType":"webchat","content":"incoming"},
		{"idTo":51,"uidFrom":11,"msgId":8003,"cliMsgId":26,"ts":1500,"msgType":"webchat","content":"silent","paramsExt":{"countUnread":0}},
		{"idTo":52,"uidFrom":11,"msgId":8010,"cliMsgId":27,"ts":1600,"msgType":"webchat","content":"silent","paramsExt":"{\"countUnread\":\"0\"}"}],
	"seens":[{"msgId":7002,"threadId":24,"seenUids":[24]}],
	"delivereds":[{"msgId":7001,"threadId":23,"deliveredUids":[23]},{"msgId":7002,"threadId":24,"deliveredUids":[24]},{"msgId":7003,"threadId":25,"deliveredUids":[100]}],
	"groupSeens":[{"msgId":8001,"groupId":51,"seenUids":[11]},null,{"bad":true}]}`)
	for range 2 {
		r := applyPreviewsAfter(raw, "100", "999", s, map[string]string{"51_1": "8000", "52_1": "8000"})
		if !r.valid {
			t.Fatal("invalid preload")
		}
	}
	s.ReconcileLastSeen("52", "8000")
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 5 || s.Stats().Unread != 1 {
		t.Fatalf("wrong preload totals: %+v", s.Stats())
	}
	for slot, r := range rows {
		page, _, err := s.Page(slot, -1, 10)
		if err != nil || len(page) == 0 {
			t.Fatalf("%s: %v", r.ID, err)
		}
		if r.ID == "51" && (r.Unread != 1 || len(r.UnreadReceipts) != 1 || r.UnreadReceipts[0].Global != "8002") {
			t.Fatal("peer receipt or silent message changed the unread count")
		}
		for _, m := range page {
			switch m.ID {
			case "7001":
				if m.Status != inbox.StatusDelivered {
					t.Fatal("missing delivered")
				}
			case "7002", "8001":
				if m.Status != inbox.StatusSeen {
					t.Fatalf("missing seen on %s", m.ID)
				}
			case "7003":
				if m.Status == inbox.StatusSeen || m.Status == inbox.StatusDelivered {
					t.Fatal("self echo")
				}
			case "8003", "8010":
				if !m.SkipUnread || !r.LastSkipUnread {
					t.Fatal("lost silent flag")
				}
			}
		}
	}
}

func TestReplayAfterWatermarkAndScopedClear(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetReplayCursors(map[model.ID]string{"51": "499"})
	s.ClearUnreadUpTo("51", "500")
	for _, mid := range []model.ID{"499", "500", "501"} {
		s.Replay(event.GroupMessage{GroupID: "51", Message: model.Message{MsgID: mid, UIDFrom: "11", IDTo: "51", MsgType: model.MsgTypeText, TimestampMS: 1000, Content: "replay"}}, "")
	}
	if s.Stats().Unread != 1 {
		t.Fatal("offline replay ignored server read cursor")
	}
	items, err := decodeUnreadLastSeen([]byte(`{"clearUnreadInfo":[{"idTo":"51","isGroup":1,"type":2,"sct":"1","lastMsgId":"999"}]}`))
	if err != nil || len(items) != 0 {
		t.Fatal("subchat leaked into parent seen status")
	}
}

func TestLoginTransferExplainsMissingArchive(t *testing.T) {
	testSocialState(t)
	c := newSyncP2Client(t, "100", "999", nil)
	n := &network{ctx: t.Context(), c: c}
	online = n
	orig, until := toast, toastUntil
	defer func() { toast, toastUntil = orig, until }()
	toast = ""
	ev := event.SyncState{ActType: "transfer_msg", Action: "transfer_after_login", TimestampMS: time.Now().UnixMilli()}
	ev.Data = []byte(`{"imei":"other","temp_key":"test"}`)
	handleNetworkSyncState(n, ev)
	if toast != "" {
		t.Fatal("prompt for another device")
	}
	ev.Data, _ = json.Marshal(map[string]string{"imei": c.Session().IMEI, "temp_key": "test"})
	handleNetworkSyncState(n, ev)
	if toast == "" || existingPhoneTransferForNetwork(n) != nil {
		t.Fatal("private session silently dropped a valid request or started a transfer")
	}
}
