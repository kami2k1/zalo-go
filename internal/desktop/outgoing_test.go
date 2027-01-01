package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// This transport never dials. Exercise the actual SDK's routing, serialization,
// and multipart upload code without contacting a real account.
type fakeTransport func(*http.Request) (*http.Response, error)

func (fn fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestOutgoingSDKRoutes(t *testing.T) {
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{}}
	for _, k := range []string{"chat", "group", "group_board", "reaction", "file", "friend_board", "conversation", "profile", "friend"} {
		snap.ServiceDomains[k] = "https://mock.invalid"
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mock.json")
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var route string
	var calls int
	client, err := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "mock.invalid" {
			t.Errorf("unmapped service for %s", r.URL.Path)
		}
		route = r.Method + " " + r.URL.Path
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			f, h, err := r.FormFile("fileContent")
			if err != nil {
				t.Error(err)
			} else {
				defer f.Close()
				if h.Filename != "mẫu.png" || h.Size == 0 {
					t.Error("wrong upload")
				}
			}
		} else if r.FormValue("params") == "" {
			t.Error("missing encrypted request")
		}
		body := "{\"error_code\":0,\"data\":{\"clientId\":\"99\",\"msgId\":\"66\"}}"
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	file := filepath.Join(dir, "mẫu.png")
	b, err := files.ReadFile("assets/app.png")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	photo, err := inspectAttachment(file, true)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := inspectAttachment(file, false)
	if err != nil {
		t.Fatal(err)
	}
	m := inbox.Message{ID: "17", UID: "777", ClientID: "20", Self: true, Plain: true, Text: "Nội dung mẫu", TopicID: "54"}
	for _, tc := range []struct {
		route string
		op    operation
	}{
		{"POST /api/social/profile/setmute", operation{action: "mute", id: "12", duration: 3600}},
		{"POST /api/social/profile/setmute", operation{action: "unmute", id: "u15", direct: true}},
		{"POST /api/group/contact", operation{action: "contact", id: "12", contact: "85"}},
		{"POST /api/message/contact", operation{action: "contact", id: "u12", direct: true, contact: "85"}},
		{"POST /api/group/sendmsg", operation{action: "send", id: "12", text: "abc"}},
		{"POST /api/message/sms", operation{action: "forward", direct: true, id: "u12", text: "abc"}},
		{"POST /api/group/quote", operation{action: "send", id: "12", m: m, text: "abc"}},
		{"POST /api/message/quote", operation{action: "send", id: "u12", direct: true, m: m, text: "abc"}},
		{"POST /api/board/topic/createv2", operation{action: "pin", id: "12", m: m}},
		{"GET /api/board/unpinv2", operation{action: "unpin", id: "12", m: m, version: 33}},
		{"GET /api/friendboard/create", operation{action: "pin", direct: true, id: "u12", m: m}},
		{"GET /api/friendboard/multi_unpin", operation{action: "unpin", direct: true, id: "u12", m: m, version: 42}},
		{"POST /api/conv/addUnreadMark", operation{action: "markUnread", id: "12"}},
		{"POST /api/conv/removeUnreadMark", operation{action: "markRead", id: "u12", direct: true}},
		{"POST /api/pinconvers/updatev2", operation{action: "threadPin", id: "12"}},
		{"POST /api/pinconvers/updatev2", operation{action: "threadUnpin", id: "u12", direct: true}},
		{"POST /api/group/reaction", operation{action: "react", id: "12", m: m, icon: model.ReactHeart}},
		{"POST /api/message/reaction", operation{action: "react", id: "u12", direct: true, m: m, icon: model.ReactLike}},
		{"POST /api/group/undomsg", operation{action: "undo", id: "12", m: m}},
		{"POST /api/message/undo", operation{action: "undo", id: "u12", direct: true, m: m}},
		{"POST /api/group/sendpt", operation{action: "upload", id: "12", file: photo}},
		{"POST /api/message/sharefile_full", operation{action: "upload", id: "u12", direct: true, file: doc}},
	} {
		route = ""
		before := calls
		id, e := perform(t.Context(), client, &tc.op)
		if e != nil || route != tc.route || calls != before+1 {
			t.Errorf("%s got %s err=%v", tc.route, route, e)
		}
		if tc.op.action == "send" || tc.op.action == "upload" || tc.op.action == "forward" || tc.op.action == "contact" {
			if id != "66" || tc.op.clientID != "99" {
				t.Error("lost message identity")
			}
		}
	}
	before := calls
	m.Self = false
	if _, e := perform(t.Context(), client, &operation{action: "undo", m: m, id: "12"}); e == nil || calls != before {
		t.Fatal("accepted undo of someone else's message")
	}
	if err = os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := perform(t.Context(), client, &operation{action: "upload", file: doc, id: "12"}); e == nil || calls != before {
		t.Fatal("wrong file sent")
	}
	if _, e := inspectAttachment(dir, false); e == nil {
		t.Fatal("accepted a directory")
	}
}

func TestLiveMenuActions(t *testing.T) {
	prior, previous, sel, oldPeople, oldLocal := online, groups, selected, people, local
	defer func() {
		online, groups, selected, people, local = prior, previous, sel, oldPeople, oldLocal
		menuItems = nil
		modalTitle = ""
		modalAction = nil
		toast = ""
	}()
	local = nil
	online = &network{hidden: knownHiddenState(), requests: make(chan operation, 4), version: 7, ctx: context.Background()}
	groups = &groupView{rows: []inbox.Row{{ID: "42"}, {ID: "u23", Direct: true, At: 10}}, order: []int{0, 1}}
	people = []thread{{name: "Nhóm thử"}, {name: "Bạn"}}
	selected = 0
	m := inbox.Message{ID: "1", ClientID: "2", UID: "12", Plain: true, Text: "thử", Self: true}
	pick := func(label string) {
		t.Helper()
		for _, it := range menuItems {
			if it.label == label {
				menuItems = nil
				it.action()
				return
			}
		}
		t.Fatalf("missing %q", label)
	}
	checkQueued := func(want string, id model.ID) {
		t.Helper()
		select {
		case op := <-online.requests:
			if op.action != want || op.id != id {
				t.Fatal("wrong destination")
			}
		case <-time.After(time.Second):
			t.Fatal("missing action")
		}
	}
	approve := func() {
		t.Helper()
		if modalAction == nil || len(online.requests) != 0 {
			t.Fatal("confirmation was skipped")
		}
		fn := modalAction
		modalAction = nil
		modalTitle = ""
		fn()
	}
	threadMenu(1, 50, 130)
	pick("Đánh dấu chưa đọc")
	checkQueued("markUnread", "u23")
	groups.rows[1].Unread = 1
	threadMenu(1, 50, 130)
	pick("Đánh dấu đã đọc")
	checkQueued("markRead", "u23")
	messageMenu(m, 30, 40)
	pick("Ghim tin nhắn")
	approve()
	checkQueued("pin", "42")
	messageMenu(m, 30, 40)
	pick("Thu hồi")
	approve()
	checkQueued("undo", "42")
	reactMenu(m, 30, 40)
	pick("👍 Thích")
	checkQueued("react", "42")
	messageMenu(m, 30, 40)
	pick("Chia sẻ")
	p := requireForwardDialog(t)
	if len(p.matches) != 1 || p.recipients[p.matches[0]].name != "Bạn" {
		t.Fatal("wrong recipients")
	}
	p.toggle(p.matches[0])
	if len(online.requests) != 0 {
		t.Fatal("confirmation was skipped")
	}
	p.confirm()
	checkQueued("forward", "u23")
	groups.board = []inbox.Message{{ID: "1", TopicID: "9", Pinned: true}}
	messageMenu(m, 30, 40)
	pick("Bỏ ghim tin nhắn")
	approve()
	checkQueued("unpin", "42")
}

func TestOutgoingT03CoreRoutesAndReceipts(t *testing.T) {
	testSocialState(t)
	var mu sync.Mutex
	var routes []string
	client := newMockOutboxClient(t, "777", "999888777123456789", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/api/group/getgi/v2" {
			return mockJSONResponse(r, `{"error_code":0,"data":{"groupId":"23","memberIds":["777","55","56"]}}`), nil
		}
		body := `{"error_code":0,"data":{"clientId":"7001","msgId":"9007199254745001","statusInfos":[{"tId":"23","ids":[{"id":"55","seen":"9007199254745005","deliver":"9007199254745005"},{"id":"56","deliver":"9007199254745001","seen":"9007199254744999"}]}]}}`
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})

	item := receiptMessage{Client: "7001", Global: "9007199254745001", Sender: "55", Dest: "23", Type: model.MsgTypeText, Timestamp: 1700000000000}

	// V2 receipts (CORE-0406, CORE-0408, CORE-0357, CORE-0359)
	for _, b := range []receiptBatch{
		{thread: "u42", seen: false, items: []receiptMessage{item}},
		{thread: "u42", seen: true, items: []receiptMessage{item}},
		{thread: "23", seen: false, items: []receiptMessage{item}},
		{thread: "23", seen: true, items: []receiptMessage{item}},
	} {
		if err := sendReceipts(t.Context(), client, b); err != nil {
			t.Fatalf("sendReceipts(%+v) failed: %v", b, err)
		}
	}

	// V1 receipts (CORE-0405, CORE-0407, CORE-0356, CORE-0358)
	for _, b := range []receiptBatch{
		{thread: "u42", seen: false, items: []receiptMessage{item}},
		{thread: "u42", seen: true, items: []receiptMessage{item}},
		{thread: "23", seen: false, items: []receiptMessage{item}},
		{thread: "23", seen: true, items: []receiptMessage{item}},
	} {
		if err := sendReceiptsV1(t.Context(), client, b); err != nil {
			t.Fatalf("sendReceiptsV1(%+v) failed: %v", b, err)
		}
	}

	// Status APIs (CORE-0403, CORE-0340, CORE-0343) + KeepAlive (CORE-0404)
	if st, err := client.Message.GetStatus(t.Context(), "42", "9007199254745001", "7001"); err != nil || st == nil {
		t.Fatalf("Message.GetStatus failed: %v", err)
	}
	rawMember, err := client.Group.GetMemberStatus(t.Context(), "23", []model.ID{"55", "56"})
	if err != nil {
		t.Fatalf("Group.GetMemberStatus failed: %v", err)
	}
	out := map[model.ID]byte{}
	readStatus(rawMember, "g23", "9007199254745001", map[model.ID]bool{"55": true, "56": true}, out)
	if out["55"] != readByPeer || out["56"] != delivered {
		t.Fatalf("readStatus >2^53 cursor parse wrong: %+v", out)
	}
	if _, err := client.Group.GetStatus(t.Context(), "23", "9007199254745001", "7001"); err != nil {
		t.Fatalf("Group.GetStatus failed: %v", err)
	}
	if err := keepAliveOnce(t.Context(), client); err != nil {
		t.Fatalf("keepAliveOnce failed: %v", err)
	}

	// Cloud of Me + 1-1 + Group SendText (CORE-0142, CORE-0422, CORE-0378)
	cloudOp, err := cloudOfMeOperation(client, "Cloud ping")
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []operation{
		{action: "send", id: "u42", direct: true, text: "1-1"},
		{action: "send", id: "23", text: "Group"},
		cloudOp,
	} {
		if id, err := perform(t.Context(), client, &op); err != nil || id != "9007199254745001" {
			t.Fatalf("perform(%+v) failed: id=%q err=%v", op, id, err)
		}
	}

	want := []string{
		"POST /api/message/deliveredv2",
		"POST /api/message/seenv2",
		"POST /api/group/deliveredv2",
		"POST /api/group/seenv2",
		"POST /api/message/delivered",
		"POST /api/message/seen",
		"POST /api/group/delivered",
		"POST /api/group/seen",
		"POST /api/message/getStatusMsg",
		"POST /api/group/getStatusMsg",
		"GET /api/group/getgi/v2",
		"POST /api/group/getStatusMsg",
		"GET /keepalive",
		"POST /api/message/sms",
		"POST /api/group/sendmsg",
		"POST /api/message/sms",
	}
	mu.Lock()
	gotRoutes := strings.Join(routes, "\n")
	mu.Unlock()
	if gotRoutes != strings.Join(want, "\n") {
		t.Fatalf("routes mismatch:\ngot:\n%s\nwant:\n%s", gotRoutes, strings.Join(want, "\n"))
	}

	// Verify tickKeepAlive fires cleanly on schedule.
	connectionDown.Store(false)
	var wg sync.WaitGroup
	n := &network{ctx: t.Context(), c: client, wg: &wg}
	n.sharing.keepAliveNext = time.Now().Add(-time.Second)
	n.tickKeepAlive(time.Now())
	wg.Wait()
	if n.sharing.keepAliveDone == nil {
		t.Fatal("tickKeepAlive did not schedule keepalive call")
	}
	n.tickKeepAlive(time.Now())
	if n.sharing.keepAliveDone != nil {
		t.Fatal("tickKeepAlive did not collect completed keepalive")
	}
	mu.Lock()
	routeCount := len(routes)
	lastRoute := ""
	if routeCount > 0 {
		lastRoute = routes[routeCount-1]
	}
	mu.Unlock()
	if routeCount != len(want)+1 || lastRoute != "GET /keepalive" {
		t.Fatalf("tickKeepAlive did not hit GET /keepalive: count=%d last=%q", routeCount, lastRoute)
	}
}

func TestActivityDispatcherReconciliationAndCloudRouting(t *testing.T) {
	testSocialState(t)
	const selfUID = model.ID("777")
	const cloudUID = model.ID("999888777555444333")
	client := newMockOutboxClient(t, selfUID, cloudUID, nil)
	arch, err := openArchive(t.TempDir(), selfUID)
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("23", "Nhóm thử", 3)
	s.Describe("u42", "Bạn thử", 0)
	installGroups(s, 8)

	n := &network{
		ctx:      t.Context(),
		c:        client,
		archive:  arch,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 8),
		current:  "23",
	}
	online = n
	// Calling listenActivity twice must unbind previous handlers (no duplicate delivery).
	n.listenActivity()
	n.listenActivity()
	defer n.stopActivity()

	// Queue pending sends for group and 1-1.
	n.submit(operation{action: "send", id: "23", text: "Group echo"})
	qGroup := <-n.requests
	n.submit(operation{action: "send", id: "u42", direct: true, text: "Direct echo"})
	qDirect := <-n.requests

	// Dispatch self echoes + delivered + seen + typing through core Dispatcher.
	for _, ev := range []any{
		event.GroupMessage{GroupID: "g23", IsSelf: true, Message: model.Message{MsgID: "9007199254746001", CliMsgID: qGroup.clientID, UIDFrom: selfUID, MsgType: model.MsgTypeText, Content: "Group echo"}},
		event.Message{IsSelf: true, Message: model.Message{MsgID: "9007199254746002", CliMsgID: qDirect.clientID, UIDFrom: selfUID, IDTo: "42", MsgType: model.MsgTypeText, Content: "Direct echo"}},
		event.Delivered{ConvID: "23", IsGroup: true, MsgID: "9007199254746001", CliMsgID: qGroup.clientID, DeliveredUIDs: []model.ID{"55"}},
		event.Seen{ConvID: "42", IsGroup: false, MsgID: "9007199254746002", CliMsgID: qDirect.clientID, SeenUIDs: []model.ID{"42"}},
		event.Typing{UID: cloudUID, IsGroup: false}, // Cloud typing must be ignored
		event.Typing{UID: "55", GroupID: "g23", IsGroup: true},
	} {
		if err := client.Handle.Dispatch(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	changed := false
	for time.Now().Before(deadline) {
		if n.activityTick(time.Now()) {
			changed = true
		}
		if len(n.outbox) == 0 && n.receipt("23", "9007199254746001") == "Đã nhận" && n.receipt("u42", "9007199254746002") == "Đã xem" && n.activity.typing == "23" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !changed {
		t.Fatal("activityTick expected change")
	}
	if len(n.outbox) != 0 {
		t.Fatalf("dispatcher echoes did not clear outbox: %+v", n.outbox)
	}
	if n.receipt("23", "9007199254746001") != "Đã nhận" {
		t.Fatalf("group receipt = %q, want Đã nhận", n.receipt("23", "9007199254746001"))
	}
	if n.receipt("u42", "9007199254746002") != "Đã xem" {
		t.Fatalf("direct receipt = %q, want Đã xem", n.receipt("u42", "9007199254746002"))
	}
	if n.activity.typing != "23" {
		t.Fatalf("typing = %q, want 23", n.activity.typing)
	}

	// Verify outbound receipt gating: E2EE and Cloud of Me are never queued.
	n.initSharing()
	n.sharing.enabled.Store(true)
	n.queueReceipt("u42", model.Message{MsgID: "100", UIDFrom: "42", CliMsgID: "c100", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli(), IsE2EE: true})
	n.queueReceipt("u"+cloudUID, model.Message{MsgID: "101", UIDFrom: cloudUID, CliMsgID: "c101", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()})
	if len(n.sharing.incoming) != 0 {
		t.Fatalf("disallowed receipts queued: %d", len(n.sharing.incoming))
	}
	n.queueReceipt("u42", model.Message{MsgID: "102", UIDFrom: "42", CliMsgID: "c102", MsgType: model.MsgTypeText, TimestampMS: time.Now().UnixMilli()})
	if len(n.sharing.incoming) != 1 {
		t.Fatalf("valid incoming receipt not queued: %d", len(n.sharing.incoming))
	}
}
