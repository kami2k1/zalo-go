package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func newMockOutboxClient(t *testing.T, selfID, send2MeID model.ID, rt fakeTransport) *zalo.Client {
	t.Helper()
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         selfID,
		Send2MeID:      send2MeID,
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{},
	}
	for _, k := range []string{"chat", "group", "group_board", "reaction", "file", "friend_board", "conversation", "profile", "friend", "group_cloud_message"} {
		snap.ServiceDomains[k] = "https://mock.invalid"
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mock-session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if rt == nil {
		rt = func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: 200,
				Header:     make(http.Header),
				Request:    r,
				Body:       io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"clientId":"99","msgId":"9007199254740993"}}`)),
			}, nil
		}
	}
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: rt},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestPendingSendFailureRetryAndReceipt(t *testing.T) {
	testSocialState(t)
	online = &network{hidden: knownHiddenState(), requests: make(chan operation, 4)}
	n := online
	op := operation{action: "send", id: "u42", direct: true, text: "Dữ liệu gửi thử"}
	if !n.submit(op) {
		t.Fatal("send not queued")
	}
	queued := <-n.requests
	if queued.localID == "" || queued.clientID == "" || len(n.outbox) != 1 {
		t.Fatal("send identity missing before request")
	}
	page := n.pendingPage("u42", nil)
	if len(page) != 1 || page[0].ID != "" || page[0].SendState != "Đang gửi…" || canQuote(page[0]) {
		t.Fatal("pending state treated as server receipt")
	}
	if len(n.pendingPage("u43", nil)) != 0 {
		t.Fatal("pending leaked into other conversation")
	}
	n.finishPending(result{op: queued, err: errors.New("timeout")})
	page = n.pendingPage("u42", nil)
	if len(page) != 1 || page[0].SendState != "Gửi chưa thành công" {
		t.Fatal("failure disappeared")
	}
	if !n.submit(op) {
		t.Fatal("retry rejected")
	}
	retry := <-n.requests
	if retry.localID != queued.localID || retry.clientID != queued.clientID || len(n.outbox) != 1 || n.outbox[0].failed {
		t.Fatal("retry generated another identity")
	}
	n.finishPending(result{op: retry, id: "123"})
	if len(n.outbox) != 0 || len(n.pendingPage("u42", []inbox.Message{{ID: "123"}})) != 1 {
		t.Fatal("ACK left duplicate pending bubble")
	}
}

func TestPendingQueueDoesNotAcceptUnlimitedRequests(t *testing.T) {
	testSocialState(t)
	n := &network{hidden: knownHiddenState(), requests: make(chan operation, 1)}
	online = n
	if !n.submit(operation{action: "send", id: "u42", direct: true, text: "Một"}) {
		t.Fatal("first send")
	}
	if n.submit(operation{action: "send", id: "u42", direct: true, text: "Hai"}) || len(n.outbox) != 1 {
		t.Fatal("queue-full created phantom send")
	}
	for i := 0; i < 20; i++ {
		q := <-n.requests
		n.finishPending(result{op: q, err: errors.New("offline")})
		if !n.submit(operation{action: "send", id: "u42", direct: true, text: string(rune('A' + i))}) {
			t.Fatal("new send")
		}
	}
	if len(n.outbox) > 12 {
		t.Fatal("unbounded failed send history")
	}
}

func TestOutboxFourStateLifecycleAndMonotonicity(t *testing.T) {
	testSocialState(t)
	const largeServerID = model.ID("9007199254740993")
	cases := []struct {
		name   string
		thread model.ID
		direct bool
		peers  []model.ID
	}{
		{"direct-1-1", "u42", true, []model.ID{"42"}},
		{"group", "23", false, []model.ID{"55", "56"}},
		{"cloud-of-me", "u999888777123456789", true, []model.ID{"999888777123456789"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := &network{
				hidden:   knownHiddenState(),
				requests: make(chan operation, 4),
				current:  tc.thread,
				activity: activityState{events: make(chan activityEvent, 16)},
			}
			online = n
			op := operation{action: "send", id: tc.thread, direct: tc.direct, text: "Xin chào " + tc.name}
			if !n.submit(op) {
				t.Fatal("submit rejected")
			}
			queued := <-n.requests

			// State 1: pending — NEVER marked sent before ACK.
			page := n.pendingPage(tc.thread, nil)
			if len(page) != 1 || page[0].ID != "" || page[0].SendState != "Đang gửi…" || page[0].Status != inbox.StatusPending || page[0].ClientID != queued.clientID {
				t.Fatalf("bad pending row: %+v", page)
			}
			if got := n.deliveryStatus(tc.thread, page[0]); got != deliveryPending {
				t.Fatalf("deliveryStatus = %v, want pending", got)
			}
			if got := n.receipt(tc.thread, largeServerID.String()); got != "" {
				t.Fatalf("premature receipt before ACK: %q", got)
			}

			// Missing receipt (err==nil, id=="") MUST NOT mark as sent.
			n.finishPending(result{op: queued, err: nil, id: ""})
			if len(n.outbox) != 1 || !n.outbox[0].failed || n.outbox[0].errKind != sendErrMissingReceipt {
				t.Fatalf("empty ACK should fail, got %+v", n.outbox)
			}
			page = n.pendingPage(tc.thread, nil)
			if len(page) != 1 || page[0].SendState != "Gửi chưa thành công" || page[0].Status != inbox.StatusFailed {
				t.Fatalf("expected failed bubble, got %+v", page)
			}

			// Retry preserves exact localID and clientID.
			if !n.submit(op) {
				t.Fatal("retry rejected")
			}
			retry := <-n.requests
			if retry.localID != queued.localID || retry.clientID != queued.clientID || n.outbox[0].attempts != 2 {
				t.Fatalf("retry identity/attempts mismatch: orig=%+v retry=%+v attempts=%d", queued, retry, n.outbox[0].attempts)
			}

			// State 2: ACK arrives with >2^53 serverMsgId -> sent ("Đã gửi").
			n.finishPending(result{op: retry, id: largeServerID})
			if len(n.outbox) != 0 {
				t.Fatalf("outbox not cleared after ACK: %+v", n.outbox)
			}
			if got := n.reconciledServerID(tc.thread, retry.clientID); got != largeServerID {
				t.Fatalf("reconciledServerID = %q, want %q", got, largeServerID)
			}
			if got := n.receipt(tc.thread, largeServerID.String()); got != "Đã gửi" {
				t.Fatalf("receipt after ACK = %q, want Đã gửi", got)
			}
			sentRow := inbox.Message{ID: largeServerID.String(), ClientID: retry.clientID, Self: true, Text: op.text}
			page = n.pendingPage(tc.thread, []inbox.Message{sentRow})
			if len(page) != 1 || page[0].Status != inbox.StatusSent || page[0].ID != largeServerID.String() {
				t.Fatalf("post-ACK page mismatch: %+v", page)
			}

			// State 3: delivered ("Đã nhận").
			n.activity.events <- activityEvent{id: tc.thread, mid: largeServerID, cliID: retry.clientID, kind: delivered, peers: tc.peers}
			if !n.activityTick(time.Now()) {
				t.Fatal("activityTick did not report delivered change")
			}
			if got := n.receipt(tc.thread, largeServerID.String()); got != "Đã nhận" {
				t.Fatalf("receipt after delivered = %q, want Đã nhận", got)
			}
			if got := n.deliveryStatus(tc.thread, sentRow); got != deliveryDelivered {
				t.Fatalf("deliveryStatus = %v, want delivered", got)
			}

			// State 4: seen ("Đã xem").
			n.activity.events <- activityEvent{id: tc.thread, mid: largeServerID, cliID: retry.clientID, kind: readByPeer, peers: tc.peers[:1]}
			if !n.activityTick(time.Now()) {
				t.Fatal("activityTick did not report seen change")
			}
			if got := n.receipt(tc.thread, largeServerID.String()); got != "Đã xem" {
				t.Fatalf("receipt after seen = %q, want Đã xem", got)
			}
			page = n.pendingPage(tc.thread, []inbox.Message{sentRow})
			if len(page) != 1 || page[0].Status != inbox.StatusSeen {
				t.Fatalf("seen status not merged into history row: %+v", page)
			}

			// Monotonicity: late delivered & late echo MUST NEVER downgrade seen.
			n.activity.events <- activityEvent{id: tc.thread, mid: largeServerID, cliID: retry.clientID, kind: delivered, peers: tc.peers}
			n.activity.events <- activityEvent{id: tc.thread, mid: largeServerID, cliID: retry.clientID, kind: echoConfirmed}
			n.activityTick(time.Now())
			if got := n.receipt(tc.thread, largeServerID.String()); got != "Đã xem" {
				t.Fatalf("receipt downgraded from seen to %q", got)
			}
			if got := n.deliveryStatus(tc.thread, sentRow); got != deliverySeen {
				t.Fatalf("deliveryStatus downgraded to %v", got)
			}
		})
	}
}

func TestOutboxACKBeforeEchoAndDuplicateEcho(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("23", "Nhóm thử", 5)
	installGroups(s, 4)

	n := &network{
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
		current:  "23",
		activity: activityState{events: make(chan activityEvent, 16)},
	}
	online = n
	op := operation{action: "send", id: "23", text: "Kiểm tra ACK trước echo"}
	if !n.submit(op) {
		t.Fatal("submit failed")
	}
	queued := <-n.requests

	const sid = model.ID("9007199254740995")
	// 1) HTTP ACK arrives first.
	n.finishPending(result{op: queued, id: sid})
	now := time.Now().UnixMilli()
	s.Echo(event.GroupMessage{
		GroupID: "23",
		IsSelf:  true,
		Message: model.Message{MsgID: sid, CliMsgID: queued.clientID, Content: op.text, MsgType: model.MsgTypeText, TimestampMS: now, UIDFrom: "777", SenderName: "Bạn"},
	})

	// 2) Real WS echo arrives, then duplicate echo arrives.
	realMsg := event.GroupMessage{
		GroupID: "23",
		IsSelf:  true,
		Message: model.Message{MsgID: sid, CliMsgID: queued.clientID, Content: op.text, MsgType: model.MsgTypeText, TimestampMS: now + 1, UIDFrom: "777", SenderName: "Bạn"},
	}
	s.Add(realMsg)
	s.Add(realMsg)
	n.reconcileEcho("23", sid, queued.clientID)
	n.reconcileEcho("23", sid, queued.clientID)

	storePage, _, err := s.Page(0, -1, 32)
	if err != nil || len(storePage) != 1 || storePage[0].ID != sid.String() || storePage[0].Transient {
		t.Fatalf("expected 1 permanent store row, got %+v err=%v", storePage, err)
	}

	// 3) Even if caller passes duplicate transient + permanent history slices, pendingPage yields 1 row.
	dupHistory := []inbox.Message{
		{ID: sid.String(), ClientID: queued.clientID, Self: true, Transient: true, Text: op.text},
		storePage[0],
		storePage[0],
	}
	page := n.pendingPage("23", dupHistory)
	if len(page) != 1 || page[0].ID != sid.String() || page[0].Transient || page[0].Status != inbox.StatusSent {
		t.Fatalf("duplicate echo produced %d rows or kept transient: %+v", len(page), page)
	}
}

func TestOutboxEchoBeforeACKAndLateTimeout(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u42", "Bạn thử", 0)
	installGroups(s, 4)

	n := &network{
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
		current:  "u42",
		activity: activityState{events: make(chan activityEvent, 16)},
	}
	online = n

	// Subcase A: WS echo arrives via activity before HTTP finishes with timeout.
	op1 := operation{action: "send", id: "u42", direct: true, text: "Echo trước ACK"}
	if !n.submit(op1) {
		t.Fatal("submit op1 failed")
	}
	q1 := <-n.requests
	const sid1 = model.ID("9007199254740999")
	s.Add(event.GroupMessage{
		GroupID: "u42",
		IsSelf:  true,
		Message: model.Message{MsgID: sid1, CliMsgID: q1.clientID, Content: op1.text, MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli(), UIDFrom: "777"},
	})
	n.activity.events <- activityEvent{id: "u42", mid: sid1, cliID: q1.clientID, kind: echoConfirmed}
	n.activityTick(time.Now())

	if len(n.outbox) != 0 || !n.isConfirmedClient("u42", q1.clientID) {
		t.Fatalf("echo before ACK did not reconcile outbox: outbox=%+v", n.outbox)
	}
	// Late HTTP timeout arrives AFTER echo already confirmed the message.
	n.finishPending(result{op: q1, err: context.DeadlineExceeded})
	if len(n.outbox) != 0 {
		t.Fatalf("late timeout after echo recreated failed row: %+v", n.outbox)
	}
	if got := n.receipt("u42", sid1.String()); got != "Đã gửi" {
		t.Fatalf("receipt = %q, want Đã gửi", got)
	}
	// Late HTTP ACK after echo must also be idempotent and never duplicate.
	n.finishPending(result{op: q1, id: sid1})
	hist, _, _ := s.Page(0, -1, 32)
	page := n.pendingPage("u42", hist)
	if len(page) != 1 || page[0].ID != sid1.String() {
		t.Fatalf("expected 1 row after echo-before-ACK, got %+v", page)
	}

	// Subcase B: history already contains WS echo BEFORE reconcileEcho ran -> pendingPage reconciles on the fly.
	op2 := operation{action: "send", id: "u42", direct: true, text: "Echo thẳng vào history"}
	if !n.submit(op2) {
		t.Fatal("submit op2 failed")
	}
	q2 := <-n.requests
	const sid2 = model.ID("9007199254741000")
	page = n.pendingPage("u42", []inbox.Message{
		{ID: sid2.String(), ClientID: q2.clientID, Self: true, Text: op2.text},
	})
	if len(page) != 1 || page[0].ID != sid2.String() || len(n.outbox) != 0 || !n.isConfirmedClient("u42", q2.clientID) {
		t.Fatalf("pendingPage did not reconcile echoed message in history: page=%+v outbox=%+v", page, n.outbox)
	}
	// Late network drop after on-the-fly reconciliation still must NOT mark failed.
	n.finishPending(result{op: q2, err: zalo.ErrSocketClosed})
	if len(n.outbox) != 0 || n.receipt("u42", sid2.String()) != "Đã gửi" {
		t.Fatalf("network drop after reconciled echo corrupted state: outbox=%+v receipt=%q", n.outbox, n.receipt("u42", sid2.String()))
	}
}

func TestOutboxEarlyReceiptByClientIDBeforeACK(t *testing.T) {
	testSocialState(t)
	n := &network{
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
		current:  "23",
		activity: activityState{events: make(chan activityEvent, 16)},
	}
	online = n
	op := operation{action: "send", id: "23", text: "Biên nhận sớm theo cliMsgId"}
	if !n.submit(op) {
		t.Fatal("submit failed")
	}
	q := <-n.requests

	// Delivered and Seen arrive carrying ONLY cliMsgId before serverMsgId ACK arrives.
	n.activity.events <- activityEvent{id: "23", cliID: q.clientID, kind: delivered, peers: []model.ID{"55", "56"}}
	n.activity.events <- activityEvent{id: "23", cliID: q.clientID, kind: readByPeer, peers: []model.ID{"55"}}
	n.activityTick(time.Now())

	// Still pending in timeline until serverMsgId ACK arrives (never fake sent without server ID).
	page := n.pendingPage("23", nil)
	if len(page) != 1 || page[0].SendState != "Đang gửi…" {
		t.Fatalf("early client receipt without server ID should keep pending: %+v", page)
	}

	// Now HTTP ACK arrives with serverMsgId -> early receipts immediately apply!
	const sid = model.ID("9007199254741001")
	n.finishPending(result{op: q, id: sid})
	if got := n.receipt("23", sid.String()); got != "Đã xem" {
		t.Fatalf("receipt after ACK with buffered early seen = %q, want Đã xem", got)
	}
	detail := n.activity.byMessage[receiptKey{"23", sid}]
	if !detail.seen || detail.peers["55"] != readByPeer || detail.peers["56"] != delivered {
		t.Fatalf("early peer receipt lost or smeared: %+v", detail)
	}
}

func TestOutboxErrorClassificationAndRetryMenu(t *testing.T) {
	testSocialState(t)
	checks := []struct {
		err      error
		wantKind sendFailureKind
		wantSub  string
	}{
		{context.DeadlineExceeded, sendErrTimeout, "Hết thời gian"},
		{zalo.ErrSocketClosed, sendErrNetwork, "Mất kết nối"},
		{io.EOF, sendErrNetwork, "Mất kết nối"},
		{zalo.ErrGroupChatLocked, sendErrPermission, "khóa quyền"},
		{zalo.ErrBlockedByUser, sendErrPermission, "bị chặn"},
		{zalo.ErrStrangerLinkForbidden, sendErrPermission, "người lạ"},
		{&zalo.APIError{ErrorCode: zalo.CodeGroupLocked}, sendErrPermission, "khóa quyền"},
		{zalo.ErrRateLimited, sendErrRateLimit, "quá nhanh"},
		{zalo.ErrSessionExpired, sendErrAuth, "hết hạn"},
		{errors.New("missing send receipt"), sendErrMissingReceipt, "xác nhận"},
	}
	for _, tc := range checks {
		kind, detail := classifySendError(tc.err)
		if kind != tc.wantKind || !strings.Contains(detail, tc.wantSub) {
			t.Errorf("classifySendError(%v) = (%v, %q), want (%v, containing %q)", tc.err, kind, detail, tc.wantKind, tc.wantSub)
		}
		if noticeText := sendErrorNotice(tc.err); !strings.Contains(noticeText, tc.wantSub) {
			t.Errorf("sendErrorNotice(%v) = %q, missing %q", tc.err, noticeText, tc.wantSub)
		}
	}

	// Verify pendingMenu retry, reason inspection, discard, and already-confirmed guard.
	n := &network{hidden: knownHiddenState(), requests: make(chan operation, 4), current: "23"}
	online = n
	op := operation{action: "send", id: "23", text: "Thử quyền nhóm"}
	if !n.submit(op) {
		t.Fatal("submit")
	}
	q := <-n.requests
	// Pending click notifies without opening retry menu.
	n.pendingMenu(q.localID, 10, 10)
	if len(menuItems) != 0 || !strings.Contains(toast, "đang được gửi") {
		t.Fatalf("pending click unexpectedly opened menu: items=%d toast=%q", len(menuItems), toast)
	}

	// Fail with permission error -> menu exposes Retry, Discard, and Reason.
	n.finishPending(result{op: q, err: zalo.ErrGroupChatLocked})
	n.pendingMenu(q.localID, 10, 10)
	if len(menuItems) < 3 {
		t.Fatalf("expected retry/discard/reason menu items, got %d", len(menuItems))
	}
	// Click "Xem lý do lỗi"
	menuItems[2].action()
	if !strings.Contains(toast, "khóa quyền") {
		t.Fatalf("expected permission reason toast, got %q", toast)
	}
	// Click "Gửi lại" -> reuses exact localID & clientID.
	draft = op.text
	menuItems[0].action()
	retry := <-n.requests
	if retry.localID != q.localID || retry.clientID != q.clientID || draft != "" {
		t.Fatalf("menu retry mismatch: retry=%+v draft=%q", retry, draft)
	}

	// Fail again, then discard via menu -> outbox empty.
	n.finishPending(result{op: retry, err: errors.New("network drop")})
	n.pendingMenu(retry.localID, 10, 10)
	menuItems[1].action()
	if len(n.outbox) != 0 {
		t.Fatalf("discard failed: %+v", n.outbox)
	}

	// If echo confirms before user clicks Retry in an already-open menu, refuse duplicate send.
	op2 := operation{action: "send", id: "23", text: "Trùng sau echo"}
	if !n.submit(op2) {
		t.Fatal("submit op2")
	}
	q2 := <-n.requests
	n.finishPending(result{op: q2, err: context.DeadlineExceeded})
	n.pendingMenu(q2.localID, 10, 10)
	retryFn := menuItems[0].action
	n.reconcileEcho("23", "9007199254741005", q2.clientID)
	retryFn()
	if len(n.requests) != 0 || len(n.outbox) != 0 {
		t.Fatalf("confirmed message was resent: queued=%d outbox=%d", len(n.requests), len(n.outbox))
	}
}

func TestOutboxPersistenceAcrossRestartAndAccountIsolation(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	a1, err := openArchive(root, "1001")
	if err != nil {
		t.Fatal(err)
	}

	const secretText = "Nội dung hàng đợi bí mật chưa gửi"
	const inflightText = "Tin đang gửi khi tắt đột ngột"
	n1 := &network{
		hidden:   knownHiddenState(),
		archive:  a1,
		requests: make(chan operation, 8),
		activity: activityState{events: make(chan activityEvent, 16)},
	}
	online = n1

	// 1) Sent 1-1 message (>2^53 ID).
	opSent := operation{action: "send", id: "u42", direct: true, text: "Đã gửi 1-1"}
	n1.submit(opSent)
	qSent := <-n1.requests
	n1.finishPending(result{op: qSent, id: "9007199254742001"})

	// 2) Delivered group message with peer list.
	opDeliv := operation{action: "send", id: "23", text: "Đã nhận nhóm"}
	n1.submit(opDeliv)
	qDeliv := <-n1.requests
	n1.finishPending(result{op: qDeliv, id: "9007199254742002"})
	n1.recordReceipt("23", "9007199254742002", qDeliv.clientID, delivered, []model.ID{"88"})

	// 3) Seen group message with mixed seen/delivered peers.
	opSeen := operation{action: "send", id: "23", text: "Đã xem nhóm"}
	n1.submit(opSeen)
	qSeen := <-n1.requests
	n1.finishPending(result{op: qSeen, id: "9007199254742003"})
	n1.recordReceipt("23", "9007199254742003", qSeen.clientID, delivered, []model.ID{"88", "89"})
	n1.recordReceipt("23", "9007199254742003", qSeen.clientID, readByPeer, []model.ID{"88"})

	// 4) Failed outbox message with quote, styles, mentions, urgency.
	opFail := operation{
		action: "send",
		id:     "23",
		text:   secretText,
		m:      inbox.Message{ID: "9007199254740010", UID: "88", ClientID: "77", Text: "Tin trích dẫn", At: 12345, Plain: true},
		richText: richText{
			styles:   []model.StyleSpan{{Start: 0, Len: 8, Style: "b"}},
			mentions: []model.Mention{{UID: "88", Offset: 0, Length: 8}},
			urgency:  model.UrgencyImportant,
		},
	}
	n1.submit(opFail)
	qFail := <-n1.requests
	n1.finishPending(result{op: qFail, err: zalo.ErrGroupChatLocked})

	// 5) Still-pending in-flight message when app closes without ACK.
	opPending := operation{action: "send", id: "u42", direct: true, text: inflightText}
	n1.submit(opPending)
	qPending := <-n1.requests

	if err := a1.close(); err != nil {
		t.Fatal(err)
	}

	// Encrypted on disk: plaintext outbox content must not appear in history.db.
	disk, err := os.ReadFile(filepath.Join(a1.dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(disk, []byte(secretText)) || bytes.Contains(disk, []byte(inflightText)) {
		t.Fatal("outbox text stored unencrypted in history.db")
	}

	// Reopen account 1001 in a brand-new network instance.
	a1Reopen, err := openArchive(root, "1001")
	if err != nil {
		t.Fatal(err)
	}
	defer a1Reopen.close()
	n2 := &network{
		hidden:   knownHiddenState(),
		archive:  a1Reopen,
		requests: make(chan operation, 8),
		activity: activityState{events: make(chan activityEvent, 16)},
	}
	online = n2

	// Verify persisted 4-state receipts survive restart (loaded automatically on first access).
	if got := n2.receipt("u42", "9007199254742001"); got != "Đã gửi" {
		t.Fatalf("persisted sent receipt = %q, want Đã gửi", got)
	}
	if got := n2.receipt("23", "9007199254742002"); got != "Đã nhận" {
		t.Fatalf("persisted delivered receipt = %q, want Đã nhận", got)
	}
	if got := n2.receipt("23", "9007199254742003"); got != "Đã xem" {
		t.Fatalf("persisted seen receipt = %q, want Đã xem", got)
	}
	// Verify per-peer seen vs delivered distinction survived restart.
	detail := n2.activity.byMessage[receiptKey{"23", "9007199254742003"}]
	if !detail.seen || detail.peers["88"] != readByPeer || detail.peers["89"] != delivered {
		t.Fatalf("persisted peer breakdown wrong: %+v", detail)
	}
	// Verify clientId <-> serverId mapping survived restart.
	if got := n2.reconciledServerID("u42", qSent.clientID); got != "9007199254742001" {
		t.Fatalf("persisted client mapping lost: %q", got)
	}

	// Verify failed and interrupted-pending outbox items restored cleanly as retryable failures (NEVER sent!).
	pageGroup := n2.pendingPage("23", nil)
	if len(pageGroup) != 1 || pageGroup[0].LocalID != qFail.localID || pageGroup[0].ClientID != qFail.clientID || pageGroup[0].SendState != "Gửi chưa thành công" || pageGroup[0].Quote != "Tin trích dẫn" {
		t.Fatalf("restored failed group outbox mismatch: %+v", pageGroup)
	}
	x := pageGroup[0].Details()
	if len(x.Styles) != 1 || len(x.Mentions) != 1 || x.Urgency != model.UrgencyImportant {
		t.Fatalf("restored rich metadata lost: %+v", x)
	}
	pageDirect := n2.pendingPage("u42", nil)
	if len(pageDirect) != 1 || pageDirect[0].LocalID != qPending.localID || pageDirect[0].SendState != "Gửi chưa thành công" || pageDirect[0].ID != "" {
		t.Fatalf("interrupted pending must restore as retryable failed (never sent): %+v", pageDirect)
	}

	// Retrying restored item after restart reuses exact localID & clientID and succeeds without duplicate!
	if !n2.submit(opPending) {
		t.Fatal("retry restored pending failed")
	}
	qRetry := <-n2.requests
	if qRetry.localID != qPending.localID || qRetry.clientID != qPending.clientID {
		t.Fatalf("post-restart retry minted duplicate identity: got (%q,%q) want (%q,%q)", qRetry.localID, qRetry.clientID, qPending.localID, qPending.clientID)
	}
	n2.finishPending(result{op: qRetry, id: "9007199254742004"})
	if len(n2.pendingPage("u42", []inbox.Message{{ID: "9007199254742004", ClientID: qRetry.clientID, Self: true}})) != 1 {
		t.Fatal("post-restart retry ACK left duplicate row")
	}

	// Verify strict account isolation: account 2002 sees ZERO outbox or delivery records from 1001.
	a2, err := openArchive(root, "2002")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()
	nOther := &network{hidden: knownHiddenState(), archive: a2}
	if nOther.receipt("u42", "9007199254742001") != "" || len(nOther.pendingPage("23", nil)) != 0 || len(nOther.pendingPage("u42", nil)) != 0 {
		t.Fatal("account isolation violated across archives")
	}
}

func TestCloudOfMeLifecycleOpenSendReceiveDisplay(t *testing.T) {
	testSocialState(t)
	const selfUID = model.ID("777000111")
	const cloudUID = model.ID("999888777123456789") // >2^53 dynamic SendToMeID, never hardcoded

	// 1) Client without Send2MeID MUST NOT hardcode any ID.
	noCloudClient := newMockOutboxClient(t, selfUID, "", nil)
	if cloudOfMeUID(noCloudClient) != "" || cloudOfMeThreadID(noCloudClient) != "" {
		t.Fatalf("empty Send2MeID resolved non-empty ID: %q", cloudOfMeUID(noCloudClient))
	}
	if _, err := cloudOfMeOperation(noCloudClient, "hi"); err == nil {
		t.Fatal("expected error when Send2MeID is empty")
	}
	sEmpty := inbox.NewPrivate()
	defer sEmpty.Close()
	installGroups(sEmpty, 4)
	online = &network{c: noCloudClient, hidden: knownHiddenState()}
	if openCloudOfMe() {
		t.Fatal("openCloudOfMe succeeded without Send2MeID")
	}

	// 2) Client WITH dynamic Send2MeID.
	var routes []string
	client := newMockOutboxClient(t, selfUID, cloudUID, func(r *http.Request) (*http.Response, error) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		body := `{"error_code":0,"data":{"clientId":"5001","msgId":"9007199254743001"}}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if cloudOfMeUID(client) != cloudUID || cloudOfMeThreadID(client) != "u"+cloudUID {
		t.Fatalf("bad cloud resolution: uid=%q thread=%q", cloudOfMeUID(client), cloudOfMeThreadID(client))
	}
	if !isCloudOfMeThread(client, "u"+cloudUID) || !isCloudOfMeThread(client, cloudUID) || isCloudOfMeThread(client, "u42") {
		t.Fatal("isCloudOfMeThread mismatch")
	}

	root := t.TempDir()
	arch, err := openArchive(root, selfUID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = arch.close() })
	oldLive, oldGroups, oldOnline, oldSel, oldPeople, oldInfo, oldW, oldH := live, groups, online, selected, people, infoOpen, W, H
	defer func() {
		live, groups, online, selected, people, infoOpen, W, H = oldLive, oldGroups, oldOnline, oldSel, oldPeople, oldInfo, oldW, oldH
	}()
	s := inbox.NewPrivate()
	defer s.Close()
	unbind := s.Bind(client)
	defer unbind()
	installGroups(s, 8)
	live = true
	n := &network{
		ctx:      t.Context(),
		c:        client,
		archive:  arch,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
	}
	online = n
	n.listenActivity()
	defer n.stopActivity()
	n.initSharing()

	// Verify syncMenu offers "Cloud của tôi" and opens it cleanly.
	syncMenu()
	if sheet == nil || len(sheet.rows) == 0 || sheet.rows[0].title != cloudOfMeTitle {
		t.Fatalf("syncMenu missing Cloud of Me entry: %+v", sheet)
	}
	sheetPick(t, cloudOfMeTitle)
	if sheet != nil {
		t.Fatal("openCloudOfMe did not dismiss sheet")
	}
	if selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != "u"+cloudUID {
		t.Fatalf("Cloud of Me not selected: selected=%d rows=%+v", selected, groups.rows)
	}
	if !groups.rows[selected].Direct || groups.rows[selected].Friend || people[selected].name != cloudOfMeTitle || focus != "draft" {
		t.Fatalf("Cloud of Me display/friend state wrong: row=%+v name=%q focus=%q", groups.rows[selected], people[selected].name, focus)
	}

	// Send text to Cloud of Me -> pending -> perform -> ACK -> "Đã gửi".
	op, err := cloudOfMeOperation(client, "Ghi chú Cloud của tôi")
	if err != nil {
		t.Fatal(err)
	}
	if !n.submit(op) {
		t.Fatal("submit to Cloud of Me failed")
	}
	queued := <-n.requests
	if page := n.pendingPage("u"+cloudUID, nil); len(page) != 1 || page[0].SendState != "Đang gửi…" {
		t.Fatalf("expected pending before ACK, got %+v", page)
	}
	mid, err := perform(t.Context(), client, &queued)
	if err != nil || mid != "9007199254743001" {
		t.Fatalf("perform Cloud send failed: mid=%q err=%v", mid, err)
	}
	if len(routes) != 1 || routes[0] != "POST /api/message/sms" {
		t.Fatalf("unexpected Cloud route: %v", routes)
	}
	n.finishPending(result{op: queued, id: mid})
	if got := n.receipt("u"+cloudUID, mid.String()); got != "Đã gửi" {
		t.Fatalf("Cloud receipt after ACK = %q, want Đã gửi", got)
	}

	// Receive echo / cross-device message on Cloud of Me via Dispatcher.OnMessage.
	if err := client.Handle.Dispatch(t.Context(), event.Message{
		IsSelf: true,
		Message: model.Message{
			MsgID:       mid,
			CliMsgID:    queued.clientID,
			UIDFrom:     selfUID,
			IDTo:        cloudUID,
			Content:     "Ghi chú Cloud của tôi",
			MsgType:     model.MsgTypeText,
			TimestampMS: time.Now().UnixMilli(),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.Handle.Dispatch(t.Context(), event.Message{
		IsSelf: false,
		Message: model.Message{
			MsgID:       "9007199254743002",
			CliMsgID:    "ext-cloud-2",
			UIDFrom:     cloudUID,
			IDTo:        selfUID,
			SenderName:  "Thiết bị khác",
			Content:     "Gửi từ điện thoại lên Cloud",
			MsgType:     model.MsgTypeText,
			TimestampMS: time.Now().UnixMilli() + 10,
		},
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		n.activityTick(time.Now())
		groups.refresh()
		if p, _, _ := s.Page(selected, -1, 32); len(p) == 2 && people[selected].name == cloudOfMeTitle {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if people[selected].name != cloudOfMeTitle {
		t.Fatalf("Cloud title overwritten by incoming sender name: %q", people[selected].name)
	}
	page, _, err := s.Page(selected, -1, 32)
	if err != nil || len(page) != 2 {
		t.Fatalf("expected 2 Cloud messages, got %d err=%v", len(page), err)
	}
	merged := n.pendingPage("u"+cloudUID, page)
	if len(merged) != 2 {
		t.Fatalf("duplicate Cloud rows after echo: %+v", merged)
	}

	// Outbound delivered/seen receipts & typing MUST skip Cloud of Me.
	personal().Sharing = shareActivity{Typing: true, Delivered: true, Seen: true}
	n.sharing.enabled.Store(true)
	n.queueReceipt("u"+cloudUID, model.Message{MsgID: "9007199254743002", UIDFrom: cloudUID, IDTo: selfUID, CliMsgID: "ext-cloud-2", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()})
	if len(n.sharing.incoming) != 0 {
		t.Fatal("queued receipt for Cloud of Me")
	}

	// Restart persistence for Cloud of Me delivery status.
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	arch2, err := openArchive(root, selfUID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	nRestart := &network{c: client, archive: arch2, hidden: knownHiddenState()}
	if got := nRestart.receipt("u"+cloudUID, mid.String()); got != "Đã gửi" {
		t.Fatalf("Cloud status lost across restart: %q", got)
	}
}
