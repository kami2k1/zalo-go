package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func newMenusMockClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		Send2MeID:      "999000",
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{},
	}
	for _, k := range []string{
		"chat", "group", "group_board", "reaction", "file",
		"friend_board", "conversation", "profile", "friend", "group_cloud_message",
	} {
		snap.ServiceDomains[k] = "https://mock.invalid"
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mock-menus.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func menusJSONResp(r *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Request:    r,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func menusLabels() []string {
	out := make([]string, len(menuItems))
	for i, it := range menuItems {
		out[i] = it.label
	}
	return out
}

func menusHasLabel(label string) bool {
	return slices.Contains(menusLabels(), label)
}

func menusFindStyle(label string) (menuItemStyle, bool) {
	for i, it := range menuItems {
		if it.label == label {
			if i < len(menuMeta) {
				return menuMeta[i], true
			}
			return menuItemStyle{}, true
		}
	}
	return menuItemStyle{}, false
}

func saveMenusTestState(t *testing.T) {
	t.Helper()
	oldG, oldN, oldSel, oldPeople, oldLocal, oldLive := groups, online, selected, people, local, live
	oldW, oldH := W, H
	oldModalTitle, oldModalText, oldModalAction := modalTitle, modalText, modalAction
	oldToast, oldSheet, oldHits, oldReply, oldFocus, oldBoardIdx := toast, sheet, hits, replyTo, focus, boardIndex
	resetThreadPolicies()
	closeMenu()
	sheet = nil
	modalTitle, modalText, modalAction = "", "", nil
	toast = ""
	t.Cleanup(func() {
		closeMenu()
		resetThreadPolicies()
		groups, online, selected, people, local, live = oldG, oldN, oldSel, oldPeople, oldLocal, oldLive
		W, H = oldW, oldH
		modalTitle, modalText, modalAction = oldModalTitle, oldModalText, oldModalAction
		toast, sheet, hits, replyTo, focus, boardIndex = oldToast, oldSheet, oldHits, oldReply, oldFocus, oldBoardIdx
	})
}

func makeTypedInboxMsg(id, cliID, uid string, self bool, at int64, msgType model.MsgType, text string, payload any) inbox.Message {
	var raw json.RawMessage
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	extra := inbox.Extra{Type: msgType, Payload: raw}.Encode()
	return inbox.Message{
		ID:       id,
		ClientID: cliID,
		UID:      uid,
		Sender:   "Người gửi",
		Self:     self,
		Plain:    msgType == model.MsgTypeText,
		At:       at,
		Text:     text,
		Extra:    extra,
	}
}

func TestMenuMessagePermissionMatrix(t *testing.T) {
	saveMenusTestState(t)
	now := time.Now().UnixMilli()
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{c: c, hidden: knownHiddenState(), requests: make(chan operation, 8), version: 3, ctx: context.Background()}
	local = nil
	live = true
	W, H = 1280, 820

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "100", Name: "Nhóm Dự Án"},
			{ID: "u200", Direct: true, Name: "Minh Anh"},
			{ID: "300", Name: "Nhóm Đã Rời", Left: true},
			{ID: "u999000", Direct: true, Name: "Cloud của tôi"},
		},
		order: []int{0, 1, 2, 3},
	}
	people = []thread{{name: "Nhóm Dự Án"}, {name: "Minh Anh"}, {name: "Nhóm Đã Rời"}, {name: "Cloud của tôi"}}

	// 1. Plain text self within 24h vs >24h recall window
	selected = 0
	ownFresh := inbox.Message{ID: "10", ClientID: "c10", UID: "777", Self: true, Plain: true, At: now - 5*60*1000, Text: "Xin chào https://zalo.me"}
	groups.page = []inbox.Message{ownFresh}
	messageMenu(ownFresh, 500, 400)
	for _, want := range []string{"Trả lời", "Chia sẻ", "Copy tin nhắn", "Dịch", "Ghim tin nhắn", "Đánh dấu tin nhắn", "Chọn nhiều tin nhắn", "Xem chi tiết", "Tùy chọn khác", "Thu hồi", "Xóa chỉ ở phía tôi"} {
		if !menusHasLabel(want) {
			t.Errorf("fresh own text missing %q; got %v", want, menusLabels())
		}
	}
	if st, ok := menusFindStyle("Thu hồi"); !ok || !st.danger {
		t.Errorf("Thu hồi must be danger styled, got %+v", st)
	}
	if st, ok := menusFindStyle("Tùy chọn khác"); !ok || !st.hasSubmenu {
		t.Errorf("Tùy chọn khác must have submenu arrow, got %+v", st)
	}

	ownExpiredRecall := ownFresh
	ownExpiredRecall.At = now - 25*60*60*1000
	messageMenu(ownExpiredRecall, 500, 400)
	if menusHasLabel("Thu hồi") {
		t.Fatalf("message older than 24h must NOT show Thu hồi; got %v", menusLabels())
	}

	// 2. Media types MUST NOT show text-only actions ("Sao chép" plain text, "Tùy chọn khác")
	photoNoCap := makeTypedInboxMsg("11", "c11", "888", false, now-1000, model.MsgTypePhoto, "[Hình ảnh]", map[string]any{
		"href": "https://cdn.zadn.vn/p.jpg", "thumb": "https://cdn.zadn.vn/p_t.jpg", "width": 800, "height": 600,
	})
	photoWithCap := makeTypedInboxMsg("12", "c12", "888", false, now-1000, model.MsgTypePhoto, "[Hình ảnh]", map[string]any{
		"href": "https://cdn.zadn.vn/p2.jpg", "thumb": "https://cdn.zadn.vn/p2_t.jpg", "description": "Ảnh họp nhóm",
	})
	videoMsg := makeTypedInboxMsg("13", "c13", "888", false, now-1000, model.MsgTypeVideo, "[Video]", map[string]any{
		"href": "https://cdn.zadn.vn/v.mp4", "thumb": "https://cdn.zadn.vn/v_t.jpg",
	})
	fileMsg := makeTypedInboxMsg("14", "c14", "888", false, now-1000, model.MsgTypeFile, "[Tệp]", map[string]any{
		"href": "https://cdn.zadn.vn/spec.pdf", "title": "spec.pdf",
	})
	voiceMsg := makeTypedInboxMsg("15", "c15", "888", false, now-1000, model.MsgTypeVoice, "[Tin nhắn thoại]", map[string]any{
		"href": "https://cdn.zadn.vn/v.m4a",
	})
	stickerMsg := makeTypedInboxMsg("16", "c16", "888", false, now-1000, model.MsgTypeSticker, "[Sticker]", map[string]any{
		"id": 18009, "catId": 10130, "type": 1, "thumb": "https://cdn.zadn.vn/st.png",
	})
	gifMsg := makeTypedInboxMsg("17", "c17", "888", false, now-1000, model.MsgTypeGIF, "[GIF]", map[string]any{
		"href": "https://cdn.zadn.vn/g.gif", "thumb": "https://cdn.zadn.vn/g_t.jpg",
	})
	linkMsg := makeTypedInboxMsg("18", "c18", "888", false, now-1000, model.MsgTypeLink, "https://example.com", map[string]any{
		"href": "https://example.com", "title": "Example",
	})
	contactMsg := makeTypedInboxMsg("19", "c19", "888", false, now-1000, model.MsgTypeContact, "[Danh thiếp]", map[string]any{
		"contactId": "555", "title": "Hải Nam", "phone": "0901234567",
	})
	locMsg := makeTypedInboxMsg("20", "c20", "888", false, now-1000, model.MsgTypeLocation, "[Vị trí]", map[string]any{
		"lat": 10.77, "lon": 106.70, "title": "Quận 1, TP.HCM",
	})

	mediaCases := []struct {
		name      string
		msg       inbox.Message
		mustHave  []string
		mustAvoid []string
	}{
		{"photo_no_caption", photoNoCap, []string{"Chia sẻ", "Copy hình ảnh", "Lưu về máy", "Chỉnh sửa ảnh", "Đánh dấu tin nhắn", "Xem chi tiết", "Tùy chọn khác"}, []string{"Copy tin nhắn", "Copy chú thích", "Thu hồi"}},
		{"photo_with_caption", photoWithCap, []string{"Chia sẻ", "Copy hình ảnh", "Copy chú thích", "Dịch", "Lưu về máy", "Chỉnh sửa ảnh", "Tùy chọn khác"}, []string{"Copy tin nhắn"}},
		{"video", videoMsg, []string{"Chia sẻ", "Lưu về máy", "Tùy chọn khác"}, []string{"Copy tin nhắn", "Copy hình ảnh"}},
		{"file", fileMsg, []string{"Chia sẻ", "Lưu về máy", "Tùy chọn khác"}, []string{"Copy tin nhắn", "Copy hình ảnh"}},
		{"voice", voiceMsg, []string{"Chia sẻ", "Tùy chọn khác", "Ghim tin nhắn"}, []string{"Copy tin nhắn", "Lưu về máy"}},
		{"sticker", stickerMsg, []string{"Chia sẻ", "Xem bộ sticker", "Tùy chọn khác", "Ghim tin nhắn"}, []string{"Copy tin nhắn", "Lưu về máy"}},
		{"gif", gifMsg, []string{"Chia sẻ", "Lưu về máy", "Tùy chọn khác", "Ghim tin nhắn"}, []string{"Copy tin nhắn"}},
		{"link", linkMsg, []string{"Chia sẻ", "Copy link", "Tùy chọn khác"}, []string{"Copy tin nhắn"}},
		{"contact", contactMsg, []string{"Chia sẻ", "Copy số 0901234567", "Tùy chọn khác"}, []string{"Copy tin nhắn"}},
		{"location", locMsg, []string{"Chia sẻ", "Copy địa chỉ", "Tùy chọn khác"}, []string{"Copy tin nhắn", "Lưu về máy"}},
	}
	for _, tc := range mediaCases {
		groups.page = []inbox.Message{tc.msg}
		messageMenu(tc.msg, 500, 400)
		for _, w := range tc.mustHave {
			if !menusHasLabel(w) {
				t.Errorf("%s: missing %q; got %v", tc.name, w, menusLabels())
			}
		}
		for _, f := range tc.mustAvoid {
			if menusHasLabel(f) {
				t.Errorf("%s: forbidden %q appeared; got %v", tc.name, f, menusLabels())
			}
		}
	}

	// 3. Call card, System card, Recalled & Expired tombstones
	callMsg := makeTypedInboxMsg("21", "c21", "888", false, now-1000, inbox.MsgTypeCall, "Cuộc gọi nhỡ", map[string]any{
		"action": "recommened.misscall", "callId": "901",
	})
	messageMenu(callMsg, 500, 400)
	for _, forbidden := range []string{"Trả lời", "Chia sẻ", "Copy tin nhắn", "Dịch", "Ghim tin nhắn", "Đánh dấu tin nhắn", "Chọn nhiều tin nhắn", "Tùy chọn khác"} {
		if menusHasLabel(forbidden) {
			t.Errorf("call card must hide %q; got %v", forbidden, menusLabels())
		}
	}
	if !menusHasLabel("Xóa chỉ ở phía tôi") {
		t.Errorf("call card must allow Xóa chỉ ở phía tôi; got %v", menusLabels())
	}

	recalled := ownFresh
	recalled.Recalled = true
	messageMenu(recalled, 500, 400)
	if !slices.Equal(menusLabels(), []string{"Xóa chỉ ở phía tôi"}) {
		t.Errorf("recalled menu must ONLY contain Xóa chỉ ở phía tôi; got %v", menusLabels())
	}

	expired := ownFresh
	expired.Expires = now - 5000
	messageMenu(expired, 500, 400)
	if !slices.Equal(menusLabels(), []string{"Xóa chỉ ở phía tôi"}) {
		t.Errorf("expired menu must ONLY contain Xóa chỉ ở phía tôi; got %v", menusLabels())
	}

	// 4. Group role permission matrix: leader, deputy, regular member + LockSendMsg / SetTopicOnly
	memberMsg := inbox.Message{ID: "30", ClientID: "c30", UID: "501", Self: false, Plain: true, At: now - 1000, Text: "Tin của thành viên"}
	deputyMsg := inbox.Message{ID: "31", ClientID: "c31", UID: "502", Self: false, Plain: true, At: now - 1000, Text: "Tin của phó nhóm"}
	leaderMsg := inbox.Message{ID: "32", ClientID: "c32", UID: "503", Self: false, Plain: true, At: now - 1000, Text: "Tin của trưởng nhóm"}

	// Regular member under LockSendMsg=1 & SetTopicOnly=1: no Reply, no Pin, no Admin Delete
	setGroupRolePolicy(&model.GroupInfo{
		GroupID: "100", CreatorID: "503", AdminIDs: []model.ID{"502"},
		Setting: model.GroupSetting{LockSendMsg: 1, SetTopicOnly: 1},
	}, "777")
	messageMenu(memberMsg, 500, 400)
	for _, f := range []string{"Trả lời", "Ghim tin nhắn", "Xóa cho cả nhóm", "Thu hồi"} {
		if menusHasLabel(f) {
			t.Errorf("locked member must NOT see %q; got %v", f, menusLabels())
		}
	}

	// Deputy: CAN Reply/Pin under LockSendMsg/SetTopicOnly; CAN admin-delete regular member; CANNOT admin-delete leader or fellow deputy
	setGroupRolePolicy(&model.GroupInfo{
		GroupID: "100", CreatorID: "503", AdminIDs: []model.ID{"777", "502"},
		Setting: model.GroupSetting{LockSendMsg: 1, SetTopicOnly: 1},
	}, "777")
	messageMenu(memberMsg, 500, 400)
	for _, w := range []string{"Trả lời", "Ghim tin nhắn", "Xóa cho cả nhóm"} {
		if !menusHasLabel(w) {
			t.Errorf("deputy on member msg must see %q; got %v", w, menusLabels())
		}
	}
	messageMenu(deputyMsg, 500, 400)
	if menusHasLabel("Xóa cho cả nhóm") {
		t.Errorf("deputy must NOT admin-delete another deputy's message")
	}
	messageMenu(leaderMsg, 500, 400)
	if menusHasLabel("Xóa cho cả nhóm") {
		t.Errorf("deputy must NOT admin-delete leader's message")
	}

	// Leader: CAN admin-delete both member and deputy messages
	setGroupRolePolicy(&model.GroupInfo{
		GroupID: "100", CreatorID: "777", AdminIDs: []model.ID{"502"},
		Setting: model.GroupSetting{LockSendMsg: 1, SetTopicOnly: 1},
	}, "777")
	messageMenu(deputyMsg, 500, 400)
	if !menusHasLabel("Xóa cho cả nhóm") {
		t.Errorf("leader must be able to admin-delete deputy message")
	}

	// 5. Left group: hides Reply, React, Pin, Recall, Admin Delete
	selected = 2
	messageMenu(ownFresh, 500, 400)
	for _, f := range []string{"Trả lời", "Thả cảm xúc", "Ghim tin nhắn", "Thu hồi", "Xóa cho cả nhóm"} {
		if menusHasLabel(f) {
			t.Errorf("left group must NOT show %q; got %v", f, menusLabels())
		}
	}
	if !menusHasLabel("Xóa chỉ ở phía tôi") {
		t.Errorf("left group must still allow Xóa chỉ ở phía tôi")
	}

	// 6. Cloud of Me: hides Recall
	selected = 3
	messageMenu(ownFresh, 500, 400)
	if menusHasLabel("Thu hồi") {
		t.Errorf("Cloud of Me must NOT show Thu hồi; got %v", menusLabels())
	}
	if !menusHasLabel("Xóa") || menusHasLabel("Xóa chỉ ở phía tôi") {
		t.Errorf("Cloud of Me must use the delete-only label, got %v", menusLabels())
	}
}

func TestMenuBlockSharingEnforcement(t *testing.T) {
	saveMenusTestState(t)
	now := time.Now().UnixMilli()
	var reqCount int
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		reqCount++
		return menusJSONResp(r, `{"error_code":0,"data":{"msgId":"77","clientId":"88"}}`), nil
	})
	online = &network{c: c, hidden: knownHiddenState(), requests: make(chan operation, 8), ctx: context.Background()}
	local = nil
	live = true
	W, H = 1280, 820

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "100", Name: "Nhóm Bảo Mật"},
			{ID: "u200", Direct: true, Name: "Đối Tác"},
		},
		order: []int{0, 1},
	}
	people = []thread{{name: "Nhóm Bảo Mật"}, {name: "Đối Tác"}}
	selected = 0

	// Test applyPrivacySnapshots for both group ("100") and direct ("u200" -> destId "200")
	ttlSnap := json.RawMessage(`{"convers":[{"destId":"100","isGroup":true,"ttl":86400000},{"destId":"200","isGroup":false,"ttl":3600000}]}`)
	shareSnap := json.RawMessage(`{"convers":[{"destId":"100","isGroup":true,"isEnabled":true},{"destId":"200","isGroup":false,"isEnabled":false}]}`)
	applyPrivacySnapshots("100", true, ttlSnap, shareSnap)
	applyPrivacySnapshots("u200", false, ttlSnap, shareSnap)

	if !blockSharingActive("100") || policyForThread("100").AutoDeleteMS != 86400000 {
		t.Fatalf("group privacy snapshot failed: %+v", policyForThread("100"))
	}
	if blockSharingActive("u200") || policyForThread("u200").AutoDeleteMS != 3600000 {
		t.Fatalf("direct privacy snapshot failed: %+v", policyForThread("u200"))
	}

	// Text message under block-sharing: Copy, Forward, Translate, Tùy chọn khác MUST be hidden
	textMsg := inbox.Message{ID: "51", ClientID: "c51", UID: "888", Plain: true, At: now - 1000, Text: strings.Repeat("Nội dung mật ", 30)}
	groups.page = []inbox.Message{textMsg}
	messageMenu(textMsg, 500, 400)
	for _, f := range []string{"Copy tin nhắn", "Chia sẻ", "Dịch", "Tùy chọn khác"} {
		if menusHasLabel(f) {
			t.Errorf("block-sharing text menu leaked %q; got %v", f, menusLabels())
		}
	}

	// Photo under block-sharing: Save, Copy Image, Copy Caption, Edit, Forward blocked
	photoMsg := makeTypedInboxMsg("52", "c52", "888", false, now-1000, model.MsgTypePhoto, "[Hình ảnh]", map[string]any{
		"href": "https://cdn.zadn.vn/s.jpg", "description": "Bí mật",
	})
	messageMenu(photoMsg, 500, 400)
	for _, f := range []string{"Lưu về máy", "Copy hình ảnh", "Copy chú thích", "Chỉnh sửa ảnh", "Chia sẻ"} {
		if menusHasLabel(f) {
			t.Errorf("block-sharing photo menu leaked %q; got %v", f, menusLabels())
		}
	}

	// File under block-sharing: Zalo PC allows file download, still blocks forward!
	fileMsg := makeTypedInboxMsg("53", "c53", "888", false, now-1000, model.MsgTypeFile, "[Tệp]", map[string]any{
		"href": "https://cdn.zadn.vn/contract.pdf", "title": "contract.pdf",
	})
	messageMenu(fileMsg, 500, 400)
	if !menusHasLabel("Lưu về máy") {
		t.Errorf("block-sharing file menu must still allow Lưu về máy; got %v", menusLabels())
	}
	if menusHasLabel("Chia sẻ") {
		t.Errorf("block-sharing file menu must block Chia sẻ")
	}

	// Direct forwardMenu call refused with toast
	closeMenu()
	toast = ""
	forwardMenu(textMsg, 500, 400)
	if len(menuItems) != 0 || toast != blockSharingBlockedNotice {
		t.Errorf("forwardMenu must refuse under block-sharing, got items=%d toast=%q", len(menuItems), toast)
	}

	// Multi-select under block-sharing: Copy, Forward, Keep disabled & blocked; zero network calls
	pickMessage(textMsg)
	if !groups.picking() {
		t.Fatal("failed to enter multi-select")
	}
	btns := groups.selection.buttons()
	if !btns[0].disabled || !btns[1].disabled || !btns[2].disabled {
		t.Errorf("expected Copy/Forward/Keep disabled under block-sharing, got %+v", btns)
	}
	toast = ""
	groups.selection.copy()
	if toast != blockSharingBlockedNotice || !groups.picking() {
		t.Errorf("multi-select copy must refuse under block-sharing, toast=%q", toast)
	}
	toast = ""
	groups.selection.keep()
	if toast != blockSharingBlockedNotice {
		t.Errorf("multi-select keep must refuse under block-sharing, toast=%q", toast)
	}
	toast = ""
	groups.selection.forward()
	if toast != blockSharingBlockedNotice || sheet != nil {
		t.Errorf("multi-select forward must refuse under block-sharing, toast=%q", toast)
	}
	done, err := executeBatchMessages(context.Background(), c, nil, nil, 0, groups.rows[0], groups.rows[1], "forward", []inbox.Message{textMsg}, nil)
	if done != 0 || err == nil || reqCount != 0 {
		t.Errorf("batch forward must refuse under block-sharing without sending requests: done=%d err=%v reqs=%d", done, err, reqCount)
	}

	// Group leader-only rule for toggling block-sharing (lives in Right Panel; slim threadMenu stays free of bloat).
	setGroupRolePolicy(&model.GroupInfo{GroupID: "100", CreatorID: "503", AdminIDs: []model.ID{"777"}}, "777")
	toast = ""
	toggleBlockSharingAction(0)
	if !strings.Contains(toast, "Chỉ trưởng nhóm") {
		t.Errorf("deputy must be denied block-sharing toggle, got toast=%q", toast)
	}
	threadMenu(0, 200, 200)
	if menusHasLabel("Tắt chặn chia sẻ") || menusHasLabel("Chặn chia sẻ") {
		t.Errorf("slim threadMenu must not include Right-Panel Chặn chia sẻ; got %v", menusLabels())
	}
	setGroupRolePolicy(&model.GroupInfo{GroupID: "100", CreatorID: "777"}, "777")
	threadMenu(0, 200, 200)
	if menusHasLabel("Tắt chặn chia sẻ") || menusHasLabel("Chặn chia sẻ") {
		t.Errorf("slim threadMenu must not include Right-Panel Chặn chia sẻ even for leader; got %v", menusLabels())
	}
}

func TestMenuThreadContextAndSubmenus(t *testing.T) {
	saveMenusTestState(t)
	var routes []string
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{
		c:        c,
		hidden:   knownHiddenState(),
		requests: make(chan operation, 8),
		ctx:      context.Background(),
		wg:       &sync.WaitGroup{},
	}
	local = nil
	live = true
	W, H = 1280, 820

	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u200", Direct: true, Friend: true, Name: "Lan Anh", LastID: "555", LastClientID: "151", LastSenderID: "200", At: 100},
			{ID: "100", Name: "Nhóm Core", LastID: "777", LastClientID: "161", LastSenderID: "238", At: 200},
			{ID: "u999000", Direct: true, Name: "Cloud của tôi"},
		},
		order: []int{0, 1, 2},
	}
	people = []thread{{name: "Lan Anh"}, {name: "Nhóm Core"}, {name: "Cloud của tôi"}}

	// 1. Slim iconless upstream 1-1 conversation menu: order, separators, hover submenus, danger items, dynamic width
	setAutoDeletePolicy("u200", 24*3600000)
	threadMenu(0, 220, 200)
	for _, want := range []string{
		"Xem thông tin", "Ghim hội thoại", "Chuyển sang mục Khác", "Phân loại", "Đánh dấu chưa đọc",
		"Đặt tên gợi nhớ", "Thêm vào nhóm", "Tắt thông báo",
		"Ẩn trò chuyện", "Xóa hội thoại", "Chặn người này", "Xóa bạn", "Báo xấu",
	} {
		if !menusHasLabel(want) {
			t.Errorf("1-1 threadMenu missing %q; got %v", want, menusLabels())
		}
	}
	for _, it := range menuItems {
		if it.icon != "" {
			t.Errorf("slim upstream threadMenu top-level row %q must be iconless, got icon=%q", it.label, it.icon)
		}
	}
	if menusHasLabel("Rời nhóm") {
		t.Errorf("1-1 threadMenu must not show Rời nhóm")
	}
	if currentMenuW() < menuSubMinW || currentMenuW() > menuMaxW {
		t.Errorf("menuBoxW=%d out of Zalo PC submenu range [%d..%d]", currentMenuW(), menuSubMinW, menuMaxW)
	}
	for _, sub := range []string{"Phân loại", "Tắt thông báo"} {
		if st, ok := menusFindStyle(sub); !ok || !st.hasSubmenu {
			t.Errorf("%q must have hasSubmenu=true, got %+v", sub, st)
		}
	}
	if st, ok := menusFindStyle("Xóa hội thoại"); !ok || !st.danger || !st.sepBefore {
		t.Errorf("Xóa hội thoại must be danger with separator before, got %+v", st)
	}
	if st, ok := menusFindStyle("Xóa bạn"); !ok || !st.danger {
		t.Errorf("Xóa bạn must be danger, got %+v", st)
	}

	// Verify Auto-delete submenu options + checked state (used from Right Panel)
	autoDeleteMenu(0, 220, 200)
	wantTTL := []string{"Tắt", "1 giờ", "1 ngày", "7 ngày", "14 ngày", "30 ngày"}
	if !slices.Equal(menusLabels(), wantTTL) {
		t.Errorf("autoDeleteMenu labels=%v want %v", menusLabels(), wantTTL)
	}
	if st, ok := menusFindStyle("1 ngày"); !ok || !st.checked {
		t.Errorf("active 1 ngày TTL must have checked=true, got %+v", st)
	}

	// 2. Slim group threadMenu omits Right-Panel bloat & shows Rời nhóm + Báo xấu
	setGroupRolePolicy(&model.GroupInfo{
		GroupID: "100", CreatorID: "503",
		Setting: model.GroupSetting{LockViewMember: 1, AddMemberOnly: 1, BlockName: 1},
	}, "777")
	threadMenu(1, 220, 200)
	for _, hidden := range []string{"Xem thành viên", "Thêm thành viên", "Đổi tên nhóm", "Chặn chia sẻ", "Tìm tin nhắn", "Quyền riêng tư", "Dữ liệu trò chuyện", "Đồng bộ tin nhắn"} {
		if menusHasLabel(hidden) {
			t.Errorf("slim group threadMenu must hide Right-Panel row %q; got %v", hidden, menusLabels())
		}
	}
	if !menusHasLabel("Rời nhóm") || !menusHasLabel("Báo xấu") {
		t.Errorf("group threadMenu must show Rời nhóm & Báo xấu; got %v", menusLabels())
	}

	// 3. Cloud of Me hides Mute, Auto-delete, Hide, Block-share, Delete, Alias, Block, Unfriend, Report
	threadMenu(2, 220, 200)
	for _, forbidden := range []string{"Đánh dấu chưa đọc", "Đặt tên gợi nhớ", "Tắt thông báo", "Tin nhắn tự xóa", "Ẩn trò chuyện", "Chặn chia sẻ", "Xóa hội thoại", "Chặn người này", "Xóa bạn", "Báo xấu"} {
		if menusHasLabel(forbidden) {
			t.Errorf("Cloud of Me threadMenu must hide %q; got %v", forbidden, menusLabels())
		}
	}

	// 4. Delete conversation online routes (CORE-0399 1-1 & CORE-0327 group)
	for _, tc := range []struct {
		slot int
		want string
	}{
		{0, "POST /api/message/deleteconver"},
		{1, "POST /api/group/deleteconver"},
	} {
		routes = nil
		deleteConversationAction(tc.slot)
		if modalAction == nil {
			t.Fatalf("deleteConversationAction(%d) did not open confirm modal", tc.slot)
		}
		modalAction()
		online.wg.Wait()
		if sheet != nil {
			sheet.poll()
		}
		if !slices.Contains(routes, tc.want) {
			t.Errorf("deleteConversationAction(%d) routes=%v, want %q", tc.slot, routes, tc.want)
		}
	}
}

func TestMenuScrollingAndKeyboardNavDPI(t *testing.T) {
	saveMenusTestState(t)
	W = 1024

	// Test across window logical heights covering 100% (820), 125% (576), 150% (420), and tight (260)
	for _, height := range []int{820, 576, 420, 260} {
		H = height
		var chosen string
		var b menuBuilder
		for i := range 18 {
			if i == 5 || i == 11 || i == 15 {
				b.sep()
			}
			label := "Mục menu " + strconv.Itoa(i)
			if i == 17 {
				b.addDanger("Trash_24_Line", label, func() { chosen = label })
			} else if i == 6 {
				b.addSubmenu("More_24_Line", label, func() { chosen = label })
			} else {
				b.add("Copy_24_Line", label, func() { chosen = label })
			}
		}
		popupStyled(W-40, H-20, b.items)
		if menuX+currentMenuW() > W-6 || menuX < 6 {
			t.Fatalf("H=%d: horizontal clamp failed menuX=%d w=%d W=%d", H, menuX, currentMenuW(), W)
		}
		mh := menuHeightFor(menuStart)
		if menuY < titleH+4 || menuY+mh > H-6 {
			t.Fatalf("H=%d: vertical clamp failed menuY=%d mh=%d H=%d", H, menuY, mh, H)
		}

		// End jumps to very last item and scrolls viewport cleanly
		keyDown(keyEnd, false)
		if activeItem != 17 {
			t.Fatalf("H=%d: End activeItem=%d want 17", H, activeItem)
		}
		if _, vis := menuRowY(17); !vis {
			t.Fatalf("H=%d: last item not visible after End (menuStart=%d rows=%d)", H, menuStart, menuRows())
		}

		// Home returns to item 0
		keyDown(keyHome, false)
		if activeItem != 0 || menuStart != 0 {
			t.Fatalf("H=%d: Home failed active=%d start=%d", H, activeItem, menuStart)
		}

		// PgDn advances by visible page, PgUp steps back
		pageSize := menuRows()
		keyDown(1073741902, false)
		if activeItem != min(17, pageSize) {
			t.Fatalf("H=%d: PgDn active=%d want %d", H, activeItem, min(17, pageSize))
		}
		keyDown(1073741899, false)
		if activeItem != 0 {
			t.Fatalf("H=%d: PgUp active=%d want 0", H, activeItem)
		}

		// Separator hit-testing: mouse on separator line returns -1; every visible row returns exact index
		if menuStart == 0 && menuRows() > 6 {
			y5, ok5 := menuRowY(5)
			if !ok5 {
				t.Fatalf("H=%d: row 5 not visible", H)
			}
			// Separator sits immediately above row 5 in [y5-menuSepH .. y5-1]
			if hit := menuHit(menuX+20, y5-menuSepH/2); hit != -1 {
				t.Errorf("H=%d: clicking separator returned %d, want -1", H, hit)
			}
			if hit := menuHit(menuX+20, y5+menuH/2); hit != 5 {
				t.Errorf("H=%d: clicking row 5 returned %d, want 5", H, hit)
			}
		}

		// Wheel scroll down & up keeps viewport clamped
		menuScroll(4, menuX+20, menuY+20)
		if menuY+menuHeightFor(menuStart) > H-6 {
			t.Fatalf("H=%d: overflow after menuScroll menuY=%d h=%d", H, menuY, menuHeightFor(menuStart))
		}

		// Jump to last item via End + Up -> item 16 -> Enter executes action & clears menu
		keyDown(keyEnd, false)
		keyDown(keyUpArrow, false)
		if activeItem != 16 {
			t.Fatalf("H=%d: End+Up active=%d want 16", H, activeItem)
		}
		keyDown(13, false)
		if chosen != "Mục menu 16" || len(menuItems) != 0 || len(menuMeta) != 0 {
			t.Fatalf("H=%d: Enter failed chosen=%q remaining=%d", H, chosen, len(menuItems))
		}

		// Esc closes menu cleanly
		popupStyled(200, 200, b.items)
		keyDown(27, false)
		if len(menuItems) != 0 || len(menuMeta) != 0 || activeItem != -1 {
			t.Fatalf("H=%d: Esc did not clean menu state", H)
		}
	}
}

func TestMessageSelectCtrlACtrlCAndSampleTypedForward(t *testing.T) {
	saveMenusTestState(t)
	db, err := openSample(filepath.Join(t.TempDir(), "sample-select.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	local = db
	online = nil
	live = false
	W, H = 1280, 820
	groups = &groupView{older: -1, lastSelected: -1}
	people = nil
	local.selectThread(0)

	// Insert a styled + link extra message and a recalled message into thread 0
	linkExtra := inbox.Extra{
		Type:     model.MsgTypeLink,
		URL:      "https://zalo.me/pc",
		Payload:  json.RawMessage(`{"href":"https://zalo.me/pc","title":"Zalo PC"}`),
		Mentions: []model.Mention{{UID: "123", Offset: 0, Length: 4}},
		QuoteID:  "1",
	}.Encode()
	res, err := db.Exec("INSERT INTO messages(cid,at,sender,body,self,image_no) VALUES(0,?,'Bạn','https://zalo.me/pc',1,-1)", time.Now().UnixMilli()+1000)
	if err != nil {
		t.Fatal(err)
	}
	linkMID, _ := res.LastInsertId()
	if _, err := db.Exec("INSERT INTO message_extras(mid,data) VALUES(?,?)", linkMID, linkExtra); err != nil {
		t.Fatal(err)
	}
	local.reload()

	// Pick first message, verify non-selectable (recalled/call) are ignored
	recalledMsg := inbox.Message{ID: "99999", Recalled: true, Text: "Tin nhắn đã thu hồi"}
	pickMessage(recalledMsg)
	if groups.picking() {
		t.Fatal("recalled message must not start multi-select")
	}

	// Build viewport hits for current page and trigger Ctrl+A (addVisible)
	hits = nil
	for i, m := range groups.page {
		hits = append(hits, messageHit{x: navEnd + 40, y: top + 80 + i*50, w: 300, h: 40, m: m})
	}
	pickMessage(groups.page[0])
	if !groups.picking() {
		t.Fatal("failed to pick first message")
	}
	groups.selection.addVisible()
	ordered := groups.selection.ordered()
	if len(ordered) < 2 {
		t.Fatalf("Ctrl+A addVisible expected >=2 items, got %d", len(ordered))
	}
	for i := 1; i < len(ordered); i++ {
		if ordered[i].At < ordered[i-1].At {
			t.Fatalf("selection not chronologically ordered at %d", i)
		}
	}

	// Format check for Ctrl+C copy text
	formatted := formatSelectionCopyText(ordered)
	if !strings.Contains(formatted, "https://zalo.me/pc") {
		t.Errorf("copy text missing expected link message: %q", formatted)
	}

	// Sample batch forward into thread 1 preserves message_extras (Type/URL/Payload) while stripping Mentions & QuoteID
	linkItem := ordered[len(ordered)-1]
	if err := local.batchMessages(0, 1, []inbox.Message{linkItem}, "forward"); err != nil {
		t.Fatalf("sample batchMessages forward failed: %v", err)
	}
	var copiedExtra string
	if err := db.QueryRow("SELECT e.data FROM message_extras e JOIN messages m ON m.id=e.mid WHERE m.cid=1 ORDER BY m.id DESC LIMIT 1").Scan(&copiedExtra); err != nil {
		t.Fatalf("forwarded message_extras not preserved in sampleDB: %v", err)
	}
	var parsed inbox.Extra
	if err := json.Unmarshal([]byte(copiedExtra), &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Type != model.MsgTypeLink || parsed.URL != "https://zalo.me/pc" {
		t.Errorf("forwarded extra lost type/URL: %+v", parsed)
	}
	if len(parsed.Mentions) != 0 || parsed.QuoteID != "" {
		t.Errorf("forwarded extra leaked Mentions/QuoteID across threads: %+v", parsed)
	}
}

func TestMessageSelectBatchRecallPartialFailure(t *testing.T) {
	saveMenusTestState(t)
	now := time.Now().UnixMilli()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("100", "Nhóm Recall", 5)

	m1 := inbox.Message{ID: "1001", ClientID: "c1", UID: "777", Self: true, Plain: true, At: now - 3000, Text: "Tin 1"}
	m2 := inbox.Message{ID: "1002", ClientID: "c2", UID: "777", Self: true, Plain: true, At: now - 2000, Text: "Tin 2"}
	m3 := inbox.Message{ID: "1003", ClientID: "c3", UID: "777", Self: true, Plain: true, At: now - 1000, Text: "Tin 3"}
	row := inbox.Row{ID: "100", Name: "Nhóm Recall"}

	// Subtest A: Atomic MultiUndo succeeds in 1 call (CORE-0364)
	var multiUndoCalls int
	cAtomic := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/group/multi_undomsg" {
			multiUndoCalls++
			return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
		}
		t.Errorf("unexpected route during atomic multi-undo: %s", r.URL.Path)
		return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	completed, err := executeBatchMessages(context.Background(), cAtomic, s, nil, 0, row, row, "undo", []inbox.Message{m1, m2, m3}, nil)
	if err != nil || completed != 3 || multiUndoCalls != 1 {
		t.Fatalf("atomic multi-undo failed: completed=%d err=%v calls=%d", completed, err, multiUndoCalls)
	}

	// Subtest B: MultiUndo rejected -> sequential Undo fallback: #1 succeeds, #2 fails -> #2 & #3 remain selected!
	var seqUndoCalls int
	cPartial := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/group/multi_undomsg":
			return menusJSONResp(r, `{"error_code":500,"error_message":"partial reject"}`), nil
		case "/api/group/undomsg":
			seqUndoCalls++
			if seqUndoCalls == 1 {
				return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
			}
			return menusJSONResp(r, `{"error_code":500,"error_message":"cannot undo #2"}`), nil
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			return menusJSONResp(r, `{"error_code":500}`), nil
		}
	})
	s2 := inbox.NewPrivate()
	defer s2.Close()
	s2.Describe("100", "Nhóm Recall", 5)
	groups = &groupView{store: s2, rows: []inbox.Row{row}, order: []int{0}}
	people = []thread{{name: row.Name}}
	selected = 0
	pickMessage(m1)
	pickMessage(m2)
	pickMessage(m3)

	latest := groups.selection.ordered()
	done, batchErr := executeBatchMessages(context.Background(), cPartial, s2, nil, 0, row, row, "undo", latest, nil)
	if done != 1 || batchErr == nil {
		t.Fatalf("expected partial recall 1/3 with error, got done=%d err=%v", done, batchErr)
	}
	// Apply exact selection cleanup logic from performBatch
	for _, m := range latest[:done] {
		delete(groups.selection.items, m.ID)
	}
	if len(groups.selection.items) != 2 {
		t.Fatalf("expected 2 remaining selected items, got %d", len(groups.selection.items))
	}
	if _, stillHas1 := groups.selection.items[m1.ID]; stillHas1 {
		t.Errorf("recalled message %s should be removed from selection", m1.ID)
	}
	if _, has2 := groups.selection.items[m2.ID]; !has2 {
		t.Errorf("failed message %s must remain selected", m2.ID)
	}
	if _, has3 := groups.selection.items[m3.ID]; !has3 {
		t.Errorf("unprocessed message %s must remain selected", m3.ID)
	}

	// Subtest C: Recall button disabled when selection contains another user's message or >24h message
	otherMsg := inbox.Message{ID: "1004", ClientID: "c4", UID: "888", Self: false, Plain: true, At: now - 500, Text: "Của người khác"}
	pickMessage(otherMsg)
	if groups.selection.canRecallAll() {
		t.Errorf("canRecallAll must be false when selection includes other user's message")
	}
	toast = ""
	groups.selection.recall()
	if modalAction != nil || toast == "" {
		t.Errorf("recall() must block when selection includes other user's message")
	}
}

func TestMessageSelectMultiTypedForwardOrder(t *testing.T) {
	saveMenusTestState(t)
	now := time.Now().UnixMilli()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("100", "Nguồn", 4)
	s.Describe("200", "Đích", 4)

	var routes []string
	var nextID = 5000
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		nextID++
		switch r.URL.Path {
		case "/api/group/mforward":
			return menusJSONResp(r, `{"error_code":0,"data":{"success":[{"grid":"201","msgId":"801"},{"grid":"200","msgId":"800"}]}}`), nil
		case "/api/message/mforward":
			return menusJSONResp(r, `{"error_code":0,"data":{"success":[{"toUid":"301","msgId":"901"},{"toUid":"300","msgId":"900"}]}}`), nil
		}
		return menusJSONResp(r, `{"error_code":0,"data":{"msgId":"`+strconv.Itoa(nextID)+`","clientId":"901"}}`), nil
	})

	srcRow := inbox.Row{ID: "100", Name: "Nguồn"}
	dstRow := inbox.Row{ID: "200", Name: "Đích"}

	textMsg := inbox.Message{
		ID: "1", ClientID: "c1", UID: "777", Self: true, Plain: true, At: now - 6000, Text: "Lời mở đầu",
		Extra: inbox.Extra{Styles: []model.StyleSpan{{Start: 0, Len: 3, Style: "b"}}, Mentions: []model.Mention{{UID: "99", Offset: 0, Length: 3}}}.Encode(),
	}
	photoMsg := makeTypedInboxMsg("2", "c2", "888", false, now-5000, model.MsgTypePhoto, "[Hình ảnh]", map[string]any{
		"href": "https://cdn.zadn.vn/a.jpg", "thumb": "https://cdn.zadn.vn/a_t.jpg", "description": "Ảnh 1",
	})
	videoMsg := makeTypedInboxMsg("3", "c3", "888", false, now-4000, model.MsgTypeVideo, "[Video]", map[string]any{
		"href": "https://cdn.zadn.vn/v.mp4", "thumb": "https://cdn.zadn.vn/v_t.jpg", "duration": 15000,
	})
	fileMsg := makeTypedInboxMsg("4", "c4", "888", false, now-3000, model.MsgTypeFile, "[Tệp]", map[string]any{
		"href": "https://cdn.zadn.vn/report.pdf", "title": "report.pdf",
	})
	linkMsg := makeTypedInboxMsg("5", "c5", "888", false, now-2000, model.MsgTypeLink, "https://zalo.me", map[string]any{
		"href": "https://zalo.me", "title": "Zalo",
	})
	contactMsg := makeTypedInboxMsg("6", "c6", "888", false, now-1000, model.MsgTypeContact, "[Danh thiếp]", map[string]any{
		"contactId": "333", "title": "Hồng Ngọc", "phone": "0909",
	})

	// Pick out of order and verify chronological sorting + exact per-type forward routing
	groups = &groupView{store: s, rows: []inbox.Row{srcRow, dstRow}, order: []int{0, 1}}
	people = []thread{{name: "Nguồn"}, {name: "Đích"}}
	selected = 0
	for _, m := range []inbox.Message{contactMsg, fileMsg, textMsg, linkMsg, videoMsg, photoMsg} {
		pickMessage(m)
	}
	ordered := groups.selection.ordered()
	if len(ordered) != 6 {
		t.Fatalf("expected 6 selected messages, got %d", len(ordered))
	}
	for i, wantID := range []string{"1", "2", "3", "4", "5", "6"} {
		if ordered[i].ID != wantID {
			t.Fatalf("order[%d] = %s, want %s", i, ordered[i].ID, wantID)
		}
	}

	// Verify exact buildForwardPayload msgType codes matching Zalo PC MSGTYPE_FORWARD_*
	wantTypes := []int{forwardTypeText, forwardTypePhoto, forwardTypeVideo, forwardTypeFile, forwardTypeLink, forwardTypeContact}
	for i, m := range ordered {
		mt, info, echo, err := buildForwardPayload(m)
		if err != nil || mt != wantTypes[i] || info == "" {
			t.Fatalf("item %d (%s): got mt=%d info=%q err=%v, want mt=%d", i, m.ID, mt, info, err, wantTypes[i])
		}
		if echo.MsgType != messageKind(m) {
			t.Errorf("item %d echo.MsgType=%s, want %s", i, echo.MsgType, messageKind(m))
		}
	}

	done, err := executeBatchMessages(context.Background(), c, s, nil, 0, srcRow, dstRow, "forward", ordered, nil)
	if err != nil || done != 6 {
		t.Fatalf("multi-typed forward failed: done=%d err=%v", done, err)
	}
	wantRoutes := []string{
		"POST /api/group/sendmsg",  // text (single-target plain text)
		"POST /api/group/forward",  // photo (msgType 2)
		"POST /api/group/forward",  // video (msgType 5)
		"POST /api/group/forward",  // file (msgType 1)
		"POST /api/group/sendlink", // single-recipient link card, as in sendLinkMessage
		"POST /api/group/forward",  // contact (msgType 6)
	}
	if !slices.Equal(routes, wantRoutes) {
		t.Fatalf("typed forward routes=%v\nwant=%v", routes, wantRoutes)
	}

	// Verify MultiForward multi-target builder routes to /api/group/mforward & /api/message/mforward (CORE-0361 / CORE-0409)
	routes = nil
	multiGrpOp, err := buildMultiTargetForwardOp([]inbox.Row{{ID: "200"}, {ID: "201"}}, linkMsg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := perform(context.Background(), c, &multiGrpOp); err != nil {
		t.Fatal(err)
	}
	multiDMOp, err := buildMultiTargetForwardOp([]inbox.Row{{ID: "u300", Direct: true}, {ID: "u301", Direct: true}}, textMsg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := perform(context.Background(), c, &multiDMOp); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(routes, []string{"POST /api/group/mforward", "POST /api/message/mforward"}) {
		t.Errorf("multi-target forward routes=%v", routes)
	}
}

func TestChooserFilterKeyboardAndPinJump(t *testing.T) {
	saveMenusTestState(t)
	W, H = 1024, 540

	// 1. Chooser >12 items with Vietnamese diacritic-insensitive filter + sidebar reorder immunity + keyboard nav
	online = &network{hidden: knownHiddenState(), requests: make(chan operation, 4), ctx: context.Background()}
	local = nil
	groups = &groupView{}
	people = nil
	selected = 0
	for i := range 150 {
		name := "Nhóm thử " + strconv.Itoa(i)
		row := inbox.Row{ID: model.ID(strconv.Itoa(i + 1)), Name: name, At: int64(150 - i)}
		if i == 5 {
			row.Left = true
		}
		groups.order = append(groups.order, i)
		groups.rows = append(groups.rows, row)
		people = append(people, thread{name: name})
	}
	msg := inbox.Message{ID: "88", Plain: true, Text: "Nội dung chuyển tiếp"}
	forwardMenu(msg, 400, 460)
	p := requireForwardDialog(t)
	// The current conversation has a preview. Only the departed group is absent.
	if len(p.matches) != 149 || slices.Contains(p.matches, model.ID("6")) || p.matches[0] != "1" {
		t.Fatalf("expected 149 current previews, got %d", len(p.matches))
	}
	// Mutate sidebar order while chooser is open — chooser must keep its frozen order
	slices.Reverse(groups.order)

	// Navigate End -> Home -> PgDn -> Backspace/filter without accents
	keyDown(keyEnd, false)
	if name := p.recipients[p.matches[p.at]].name; name != "Nhóm thử 149" {
		t.Fatalf("End landed on %q, want Nhóm thử 149", name)
	}
	keyDown(keyHome, false)
	if name := p.recipients[p.matches[p.at]].name; name != "Nhóm thử 0" {
		t.Fatalf("Home landed on %q, want Nhóm thử 0", name)
	}
	appendInput("nhom thu 142")
	if len(p.matches) != 1 || p.recipients[p.matches[0]].name != "Nhóm thử 142" {
		t.Fatalf("Vietnamese accent-folded filter failed: matches=%v", p.matches)
	}
	keyDown(13, false)
	if len(p.picked) != 1 || len(online.requests) != 0 || chooser != nil {
		t.Fatal("Enter must select the recipient and wait for confirmation")
	}
	keyDown(13, true)
	select {
	case op := <-online.requests:
		if op.id != "143" || op.text != msg.Text {
			t.Fatalf("wrong forwarded target: %+v", op)
		}
	default:
		t.Fatal("forward op not submitted")
	}
	modalTitle, modalAction = "", nil

	// 2. Off-page pin jump in sample SQLite DB (90 messages spanning multiple 64-msg pages)
	db, err := openSample(filepath.Join(t.TempDir(), "sample-pins.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	local = db
	online = nil
	live = false
	groups = &groupView{older: -1, lastSelected: -1}
	people = nil
	local.selectThread(7) // thread 7 has 81 seeded messages (> 64 page size!)
	var oldPinID string
	if err := db.QueryRow("SELECT id FROM messages WHERE cid=7 ORDER BY id ASC LIMIT 1").Scan(&oldPinID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE messages SET pinned=1 WHERE id=?", oldPinID); err != nil {
		t.Fatal(err)
	}
	local.loadPage()
	if len(groups.board) == 0 || groups.board[0].ID != oldPinID {
		t.Fatalf("pin not loaded on thread 7: %+v", groups.board)
	}
	// Verify target message is NOT on the initial page (off-page!)
	for _, m := range groups.page {
		if m.ID == oldPinID {
			t.Fatalf("expected %s to be off-page on 81-message thread", oldPinID)
		}
	}
	jumpToMessage(7, groups.rows[7].ID, oldPinID, groups.board[0].Text)
	if groups.highlightID != oldPinID || groups.pageOffset >= len(groups.page) || groups.page[groups.pageOffset].ID != oldPinID {
		t.Fatalf("sample off-page pin jump failed: highlight=%q offset=%d pageLen=%d", groups.highlightID, groups.pageOffset, len(groups.page))
	}

	// 3. Online off-page jump via RangeGetV2 (/api/cm/rgetv2) + Pin Reorder & MultiUnpin SDK routes
	local = nil
	live = true
	var apiPaths []string
	c := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		apiPaths = append(apiPaths, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/api/cm/rgetv2" {
			return menusJSONResp(r, `{"error_code":0,"data":{"groupMsgs":[`+
				`{"msgId":"9002","cliMsgId":"c9002","msgType":"webchat","uidFrom":"888","idTo":"500","dName":"An","content":"Tin sau","ts":"1700000002000"},`+
				`{"msgId":"9001","cliMsgId":"c9001","msgType":"webchat","uidFrom":"777","idTo":"500","dName":"Bạn","content":"Tin ghim ở trang cũ","ts":"1700000001000"}`+
				`]}}`), nil
		}
		return menusJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{c: c, hidden: knownHiddenState(), ctx: context.Background(), wg: &sync.WaitGroup{}}
	groups = &groupView{
		rows:  []inbox.Row{{ID: "500", Name: "Nhóm Lịch Sử"}},
		order: []int{0},
		page:  []inbox.Message{{ID: "9999", Text: "Tin mới nhất"}},
	}
	people = []thread{{name: "Nhóm Lịch Sử"}}
	selected = 0

	jumpToMessage(0, "500", "9001", "Tin ghim ở trang cũ")
	online.wg.Wait()
	if sheet != nil {
		sheet.poll()
	}
	if !slices.Contains(apiPaths, "GET /api/cm/rgetv2") {
		t.Fatalf("expected GET /api/cm/rgetv2 for off-page jump, got %v", apiPaths)
	}
	if !groups.detached || groups.highlightID != "9001" || groups.pageOffset >= len(groups.page) || groups.page[groups.pageOffset].ID != "9001" {
		t.Fatalf("online off-page jump failed: detached=%v highlight=%q offset=%d", groups.detached, groups.highlightID, groups.pageOffset)
	}

	// 4. Pin reorder & multi-unpin for both group and 1-1
	apiPaths = nil
	topics := []boardTopic{
		{ID: "101", Kind: 2, Title: "Ghim 1"},
		{ID: "102", Kind: 2, Title: "Ghim 2"},
		{ID: "103", Kind: 2, Title: "Ghim 3"},
	}
	reordered, err := reorderBoardPin(context.Background(), c, inbox.Row{ID: "500"}, topics, 4, 2, 0)
	if err != nil || reordered[0].ID != "103" {
		t.Fatalf("group reorderBoardPin failed: err=%v order=%+v", err, reordered)
	}
	remaining, err := unpinBoardIndices(context.Background(), c, inbox.Row{ID: "500"}, reordered, 5, []int{0, 2})
	if err != nil || len(remaining) != 1 || remaining[0].ID != "101" {
		t.Fatalf("group unpinBoardIndices failed: err=%v rem=%+v", err, remaining)
	}
	reorderedDM, err := reorderBoardPin(context.Background(), c, inbox.Row{ID: "u600", Direct: true}, topics, 2, 1, 0)
	if err != nil || reorderedDM[0].ID != "102" {
		t.Fatalf("direct reorderBoardPin failed: err=%v", err)
	}
	remainingDM, err := unpinBoardIndices(context.Background(), c, inbox.Row{ID: "u600", Direct: true}, reorderedDM, 3, []int{0})
	if err != nil || len(remainingDM) != 2 {
		t.Fatalf("direct unpinBoardIndices failed: err=%v", err)
	}
	for _, wantRoute := range []string{
		"POST /api/board/pin/update",
		"GET /api/board/multi_unpin",
		"GET /api/friendboard/reorder",
		"GET /api/friendboard/multi_unpin",
	} {
		if !slices.Contains(apiPaths, wantRoute) {
			t.Errorf("missing expected board pin route %q in %v", wantRoute, apiPaths)
		}
	}
}

func TestActionReactMenuAndReactors(t *testing.T) {
	saveMenusTestState(t)
	now := time.Now().UnixMilli()
	online = &network{hidden: knownHiddenState(), requests: make(chan operation, 4), ctx: context.Background()}
	local = nil
	live = true
	W, H = 1280, 820
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "100", Name: "Nhóm React"},
			{ID: "200", Name: "Nhóm Rời", Left: true},
		},
		order: []int{0, 1},
	}
	people = []thread{{name: "Nhóm React"}, {name: "Nhóm Rời"}}
	selected = 0

	m := inbox.Message{ID: "70", ClientID: "c70", UID: "888", At: now - 1000, Text: "Hay quá", Reaction: "❤️"}
	reactMenu(m, 400, 400)
	if !menusHasLabel("👍 Thích") || !menusHasLabel("❤️ Yêu thích") || !menusHasLabel("Bỏ cảm xúc") || !menusHasLabel("Xem người thả cảm xúc") {
		t.Fatalf("reactMenu missing expected items: %v", menusLabels())
	}
	// Pick 👍 Thích
	for _, it := range menuItems {
		if it.label == "👍 Thích" {
			it.action()
			break
		}
	}
	select {
	case op := <-online.requests:
		if op.action != "react" || op.icon != model.ReactLike || op.m.ID != "70" {
			t.Fatalf("unexpected react op: %+v", op)
		}
	default:
		t.Fatal("react op not submitted")
	}

	// Pick Bỏ cảm xúc -> must submit model.ReactClear
	for _, it := range menuItems {
		if it.label == "Bỏ cảm xúc" {
			it.action()
			break
		}
	}
	select {
	case op := <-online.requests:
		if op.action != "react" || op.icon != model.ReactClear || op.m.ID != "70" {
			t.Fatalf("unexpected react-clear op: %+v", op)
		}
	default:
		t.Fatal("react-clear op not submitted")
	}

	// Recalled & left-group messages cannot open reactMenu
	closeMenu()
	m.Recalled = true
	reactMenu(m, 400, 400)
	if len(menuItems) != 0 {
		t.Fatalf("recalled message must not open reactMenu")
	}
	m.Recalled = false
	selected = 1
	toast = ""
	reactMenu(m, 400, 400)
	if len(menuItems) != 0 || toast == "" {
		t.Fatalf("left group must refuse reactMenu")
	}
}
