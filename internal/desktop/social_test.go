package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func testSocialState(t *testing.T) {
	oldG, oldP, oldL, oldN, oldLive, oldSel, oldInfo := groups, people, local, online, live, selected, infoOpen
	oldD, oldF, oldQ, oldOff, oldTheme, oldW, oldH := draft, focus, query, offset, theme, W, H
	oldU, oldC, oldR, oldFind := unread, contactsOnly, replyTo, searchInChat
	oldProfName, oldProfAvt := profileName, profileAvatar
	oldTab, oldNavPop, oldCompact, oldMoreMenu, oldFilter, oldSettings := activeNavTab, navPopover, compactShowChat, convMoreMenuOpen, filter, settings
	resetOverlays := func() {
		dismissSheet()
		closeMenu()
		closeGlobalSearch()
		closeSettingsModal()
		closeShortcutsModal()
		closeUserStatusPopover()
		closeBizToolsPopover()
		closeZCloudPopover()
		closeBankCardPopover()
		closeTodoModals()
		closeBizModals()
		resetRightPanel()
		social = nil
		modalAction = nil
		modalText = ""
		modalTitle = ""
		toast = ""
		hits = nil
	}
	resetOverlays()
	t.Cleanup(func() {
		resetOverlays()
		groups, people, local, online, live, selected, infoOpen = oldG, oldP, oldL, oldN, oldLive, oldSel, oldInfo
		draft, focus, query, offset, theme, W, H = oldD, oldF, oldQ, oldOff, oldTheme, oldW, oldH
		unread, contactsOnly, replyTo, searchInChat = oldU, oldC, oldR, oldFind
		profileName, profileAvatar = oldProfName, oldProfAvt
		activeNavTab, navPopover, compactShowChat, convMoreMenuOpen, filter, settings = oldTab, oldNavPop, oldCompact, oldMoreMenu, oldFilter, oldSettings
	})
	groups = &groupView{older: -1, lastSelected: -1}
	people, online, local = nil, nil, nil
	live, unread, contactsOnly, searchInChat = false, false, false, false
	activeNavTab, navPopover, compactShowChat, convMoreMenuOpen, filter, settings = TabMessages, "", false, false, false, false
	selected, offset, infoOpen = 3, 0, true
	W, H = 1352, 824
	draft, focus, query = "", "", ""
	profileName, profileAvatar = "", ""
	theme = day
}
func testSampleSocial(t *testing.T) string {
	t.Helper()
	testSocialState(t)
	path := filepath.Join(t.TempDir(), "social.db")
	var err error
	local, err = openSample(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { local.Close() })
	local.selectThread(3)
	return path
}
func acceptSocial(t *testing.T) {
	t.Helper()
	if modalTitle == "" || modalAction == nil {
		t.Fatal("missing confirmation")
	}
	click(W/2+140, (H+modalHeight())/2-33, false)
	if modalTitle != "" || modalAction != nil {
		t.Fatal("confirmation not dismissed")
	}
}

func newSocialMockClient(t *testing.T, handler func(req *http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	return newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{}, handler)
}

func newSocialClientWithDisplay(t *testing.T, display zalo.ChatDisplayConfig, handler func(req *http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		ChatDisplay: display,
		Version:     1,
		SelfID:      "777",
		DecryptKey:  "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"friend":  "https://mock.invalid",
			"group":   "https://mock.invalid",
			"profile": "https://mock.invalid",
			"alias":   "https://mock.invalid",
			"file":    "https://mock.invalid",
		},
	}
	raw, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "mock-social.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(handler)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func mockJSONResp(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Request:    req,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestSocialSamplePersistence(t *testing.T) {
	path := testSampleSocial(t)
	draft = "Bản nháp 💬"
	click(375, 56, false)
	if social == nil || social.mode != "create" {
		t.Fatal("create button")
	}
	appendInput("Thử nhóm")
	keyDown(9, false)
	appendInput("my phan")
	keyDown(13, false)
	keyDown(13, true)
	if modalTitle != "" || social.msg == "" {
		t.Fatal("accepted a single member")
	}
	for range 7 {
		keyDown(8, false)
	}
	appendInput("giang ngô")
	keyDown(13, false)
	keyDown(13, true)
	if len(people) != 12 || draft != "Bản nháp 💬" {
		t.Fatal("premature mutation")
	}
	keyDown(27, false)
	if social == nil || len(social.picked) != 2 {
		t.Fatal("selection lost on cancel")
	}
	keyDown(13, true)
	acceptSocial(t)
	if selected != 12 || social != nil || people[selected].name != "Thử nhóm" || len(local.memberList(selected)) != 2 || people[selected].count != 3 {
		t.Fatal("create group")
	}
	// Click Add Member action button in Chat Header V2 (opens invite modal).
	var addBtn *headerActionBtn
	for _, b := range headerActionButtons(selected, split()) {
		if b.kind == hdrActAddMember {
			bb := b
			addBtn = &bb
			break
		}
	}
	if addBtn == nil {
		t.Fatal("missing hdrActAddMember on group header")
	}
	click(addBtn.cx, addBtn.cy, false)
	if social == nil || social.mode != "invite" {
		t.Fatal("invite button")
	}
	for _, p := range social.choices {
		if p.slot == 1 || p.slot == 3 {
			t.Fatal("can invite existing member")
		}
	}
	social.selectAt(0)
	social.commit()
	acceptSocial(t)
	if len(local.memberList(12)) != 3 || people[12].count != 4 {
		t.Fatal("invite")
	}
	openSocial("rename", selected)
	appendInput(" mới")
	keyDown(13, false)
	acceptSocial(t)
	if people[12].name != "Thử nhóm mới" {
		t.Fatal("rename")
	}
	// Member list now opens docked rpMembers sub-view in Right Panel (Wave 4B+4C).
	openRightPanelScreen(rpMembers)
	if rightPanel.current() != rpMembers || len(local.roster(12)) != 4 {
		t.Fatal("member list")
	}
	rightPanelBack()
	if rightPanel.current() != rpGeneral {
		t.Fatal("member list back")
	}
	draft = "Chưa gửi"
	click(navEnd+156, H-composerH+20, false)
	if social == nil || social.mode != "contact" {
		t.Fatal("business card")
	}
	social.selectAt(0)
	if modalTitle != "" || len(social.picked) != 1 {
		t.Fatal("contact click must toggle a selection, not send")
	}
	social.commit()
	if draft != "Chưa gửi" || !strings.HasPrefix(groups.page[0].Text, "[Danh thiếp]") {
		t.Fatal("draft lost while sharing")
	}
	muteMenu(selected, detailsLeft()+52, top+145)
	if len(menuItems) != 4 {
		t.Fatal("durations")
	}
	click(menuX+31, menuY+18, false)
	if !groups.rows[12].Muted {
		t.Fatal("mute")
	}
	choose(3)
	if draft != "Bản nháp 💬" {
		t.Fatal("old draft changed")
	}
	click(338, 56, false)
	appendInput("Ngọc Anh")
	keyDown(13, false)
	if selected != 13 || people[13].name != "Ngọc Anh" || !groups.rows[13].Direct {
		t.Fatal("add sample contact")
	}
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	other, e := openSample(path)
	if e != nil {
		t.Fatal(e)
	}
	local = other
	local.selectThread(12)
	if !groups.rows[12].Muted || len(local.roster(12)) != 4 || people[12].name != "Thử nhóm mới" || draft != "Chưa gửi" {
		t.Fatal("settings did not persist")
	}
	if !local.expireMutes(time.Now().Add(2 * time.Hour).Unix()) {
		t.Fatal("expiry")
	}
	local.reload()
	if groups.rows[12].Muted {
		t.Fatal("did not unmute")
	}
}

func TestSocialSDK(t *testing.T) {
	testSocialState(t)
	var requests []string
	client := newSocialMockClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "mock.invalid" || req.FormValue("params") == "" {
			t.Error("unexpected transport request")
		}
		requests = append(requests, req.Method+" "+req.URL.Path)
		body := `{"error_code":0,"data":{"userId":"25","displayName":"An","groupId":"42","totalMember":5,"creatorId":"1","adminIds":["2"],"memVerList":["3_4","2_8","4_6"],"currentMems":[{"id":3,"dName":"Minh"},{"id":5,"dName":"Hà"}]}}`
		return mockJSONResp(req, body), nil
	})
	ctx := t.Context()
	for _, tc := range []struct {
		job  socialTask
		want string
	}{
		{socialTask{action: "lookup", name: "0900 000 000"}, "GET /api/friend/profile/get"},
		{socialTask{action: "lookup", name: "@fixture"}, "GET /api/friend/search/by-user-name"},
		{socialTask{action: "friend", target: "24", note: "Xin chào"}, "POST /api/friend/sendreq"},
		{socialTask{action: "create", members: []model.ID{"23", "25"}, name: "Nhóm mới"}, "GET /api/group/create/v2"},
		{socialTask{action: "invite", target: "42", members: []model.ID{"23"}}, "POST /api/group/invite/v2"},
		{socialTask{action: "rename", target: "42", name: "Tên mới"}, "POST /api/group/updateinfo"},
		{socialTask{action: "members", target: "42"}, "GET /api/group/getgi/v2"},
	} {
		n := len(requests)
		res := runSocial(ctx, client, tc.job)
		if res.err != nil || len(requests) != n+1 || requests[n] != tc.want {
			t.Fatal(tc.want, res.err, requests)
		}
		if tc.job.action == "members" {
			list := groupRoster(res.group, nil)
			if len(list) != 5 || list[0].role != "Trưởng nhóm" || list[1].role != "Phó nhóm" || list[2].name != "Minh" {
				t.Fatalf("bad members %+v", list)
			}
		}
	}
	before := len(requests)
	for _, ids := range [][]model.ID{{"23"}, {"23", "23"}, {"23", "777"}} {
		if runSocial(ctx, client, socialTask{action: "create", members: ids, name: "Nhóm"}).err == nil {
			t.Fatal("invalid create")
		}
	}
	if len(requests) != before {
		t.Fatal("attempted invalid write")
	}
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 2)
	wg := &sync.WaitGroup{}
	online = &network{ctx: ctx, c: client, wg: wg, drafts: map[model.ID]string{}}
	openSocial("lookup", -1)
	appendInput("@fixture")
	keyDown(13, false)
	wg.Wait()
	if !social.poll() || social.person == nil {
		t.Fatal("lookup")
	}
	appendInput("Lời nhắn kết bạn")
	social.commit()
	if len(requests) != before+1 || modalAction == nil {
		t.Fatal("unconfirmed friend invite")
	}
	keyDown(27, false)
	social.message()
	if len(groups.rows) != 1 || groups.rows[selected].ID != "u25" || len(requests) != before+1 {
		t.Fatal("open chat inadvertently sent a request")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if runSocial(canceled, client, socialTask{action: "friend", target: "45"}).err == nil || len(requests) != before+1 {
		t.Fatal("canceled operation ran")
	}
}

func TestSocialSelfProfileAndEdit(t *testing.T) {
	testSocialState(t)
	var mu sync.Mutex
	var routes []string
	failUpdate := false
	mismatchMe := false
	currentName := "Trúc Nguyễn"
	currentStatus := "Làm việc tại Hà Nội"
	currentGender := 1
	currentSDob := "15/08/1996"

	client := newSocialMockClient(t, func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, req.Method+" "+req.URL.Path)
		doFail := failUpdate
		doMismatch := mismatchMe
		nm, st, gd, sd := currentName, currentStatus, currentGender, currentSDob
		mu.Unlock()
		switch req.URL.Path {
		case "/api/social/profile/me-v2":
			uid := "777"
			if doMismatch {
				uid = "999"
			}
			body := `{"error_code":0,"data":{"userId":"` + uid + `","displayName":"` + nm + `","zaloName":"` + nm + `","status":"` + st + `","gender":` + string(rune('0'+gd)) + `,"sdob":"` + sd + `","phoneNumber":"+84900111222","avatar":"https://s120-ava-talk.zadn.vn/self.jpg","cover":"https://evil.example/cover.jpg"}}`
			return mockJSONResp(req, body), nil
		case "/api/social/profile/update":
			if doFail {
				return mockJSONResp(req, `{"error_code":216,"error_message":"Tên hiển thị không hợp lệ"}`), nil
			}
			mu.Lock()
			currentName = "Trúc Minh"
			currentGender = 0
			currentSDob = "20/10/1994"
			mu.Unlock()
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		case "/api/social/profile/status":
			if doFail {
				return mockJSONResp(req, `{"error_code":500,"error_message":"Lỗi cập nhật Bio"}`), nil
			}
			mu.Lock()
			currentStatus = "Bio mới đã cập nhật"
			mu.Unlock()
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		default:
			t.Errorf("unexpected route %s", req.URL.Path)
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		}
	})

	ctx := t.Context()
	// Verify mismatched self UID is rejected before touching UI state.
	mismatchMe = true
	if res := runSocial(ctx, client, socialTask{action: "selfProfile"}); res.err == nil {
		t.Fatal("accepted mismatched self UID")
	}
	mismatchMe = false

	// Setup live store & open self profile modal.
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 2)
	wg := &sync.WaitGroup{}
	online = &network{ctx: ctx, c: client, wg: wg, drafts: map[model.ID]string{}}

	openSocial("selfProfile", -1)
	if social == nil || social.mode != "profile" || !social.profileSelf {
		t.Fatal("selfProfile did not open")
	}
	wg.Wait()
	if !social.poll() || social.profile == nil {
		t.Fatal("selfProfile did not hydrate")
	}
	if social.profile.bestName() != "Trúc Nguyễn" || social.profile.genderLabel() != "Nữ" || social.profile.dobLabel() != "15/08/1996" || social.profile.phoneLabel() != "+84900111222" {
		t.Fatalf("unexpected self profile: %+v", social.profile)
	}
	if social.profile.Cover != "" || social.profile.Avatar != "https://s120-ava-talk.zadn.vn/self.jpg" {
		t.Fatalf("URL sanitization failed: avatar=%q cover=%q", social.profile.Avatar, social.profile.Cover)
	}

	// Click "Cập nhật" CTA button to enter editProfile.
	b := social.bounds()
	lay := social.computeProfileLayout(b)
	click(b.x+lay.updateBtn.x+lay.updateBtn.w/2, b.y+lay.updateBtn.y+lay.updateBtn.h/2, false)
	if social.mode != "editProfile" || social.editName != "Trúc Nguyễn" || social.editDOB != "15/08/1996" || social.editGender != 1 {
		t.Fatalf("editProfile state mismatch: mode=%s name=%q dob=%q gender=%d", social.mode, social.editName, social.editDOB, social.editGender)
	}

	// Client-side validation rejects empty name, bad DOB, and unset gender without hitting server.
	mu.Lock()
	reqBefore := len(routes)
	mu.Unlock()
	social.editName = "   "
	social.editDOB = "31/02/2000"
	social.editGender = -1
	social.submitEditProfile()
	if social.editNameErr == "" || social.editDOBErr == "" || social.msg == "" || modalTitle != "" {
		t.Fatalf("expected validation errors, got nameErr=%q dobErr=%q msg=%q modal=%q", social.editNameErr, social.editDOBErr, social.msg, modalTitle)
	}
	social.editName = "Trúc Minh"
	social.editDOB = "01/01/2099"
	social.editGender = 0
	social.submitEditProfile()
	if social.editDOBErr == "" || modalTitle != "" {
		t.Fatal("accepted future DOB")
	}
	mu.Lock()
	if len(routes) != reqBefore {
		mu.Unlock()
		t.Fatal("validation failure triggered HTTP write")
	}
	mu.Unlock()

	// Dirty cancel prompts confirmation before discarding unsaved edits.
	social.editDOB = "20/10/1994"
	keyDown(27, false)
	if modalTitle != "Hủy thay đổi?" || social.mode != "editProfile" {
		t.Fatalf("expected dirty cancel confirm, got modal=%q mode=%s", modalTitle, social.mode)
	}
	// Dismiss confirmation -> stays in editProfile with draft preserved.
	keyDown(27, false)
	if social.mode != "editProfile" || social.editName != "Trúc Minh" {
		t.Fatal("edit draft lost after dismissing discard confirmation")
	}

	// Server failure on Profile.Update must NOT mutate profileName and must display error state.
	failUpdate = true
	social.submitEditProfile()
	if modalTitle != "Cập nhật thông tin tài khoản?" {
		t.Fatalf("missing update confirmation: %q", modalTitle)
	}
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "editProfile" || social.msg == "" || profileName != "Trúc Nguyễn" {
		t.Fatalf("server error handling failed: mode=%s msg=%q profileName=%q", social.mode, social.msg, profileName)
	}

	// Server ACK succeeds, updates profileName, returns to profile, and refreshes via GetMe.
	failUpdate = false
	social.submitEditProfile()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "profile" || profileName != "Trúc Minh" {
		t.Fatalf("profile update ACK failed: mode=%s profileName=%q", social.mode, profileName)
	}
	// Drain follow-up GetMe refresh triggered after update ACK.
	wg.Wait()
	social.poll()
	if social.profile.bestName() != "Trúc Minh" || social.profile.genderLabel() != "Nam" || social.profile.dobLabel() != "20/10/1994" {
		t.Fatalf("profile did not refresh after edit: %+v", social.profile)
	}

	// Bio / Status edit: error preserves editStatus, ACK updates Bio.
	social.enterEditStatus()
	social.note = "Bio mới đã cập nhật"
	failUpdate = true
	social.commit()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "editStatus" || social.msg == "" || social.profile.Status == "Bio mới đã cập nhật" {
		t.Fatalf("status update error leaked mutation: mode=%s msg=%q status=%q", social.mode, social.msg, social.profile.Status)
	}
	failUpdate = false
	social.commit()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "profile" || social.profile.Status != "Bio mới đã cập nhật" {
		t.Fatalf("status update ACK failed: mode=%s status=%q", social.mode, social.profile.Status)
	}
}

func TestSocialSampleProfilePersistence(t *testing.T) {
	path := testSampleSocial(t)
	openSocial("selfProfile", -1)
	if social == nil || social.mode != "profile" || social.profile.bestName() != "Trúc Nguyễn" {
		t.Fatal("sample self profile open failed")
	}
	social.enterEditProfile()
	social.editName = "Minh Thư"
	social.editDOB = "10/03/1998"
	social.editGender = 1
	social.submitEditProfile()
	acceptSocial(t)
	if social.mode != "profile" || social.profile.bestName() != "Minh Thư" || social.profile.dobLabel() != "10/03/1998" {
		t.Fatalf("sample self edit failed: %+v", social.profile)
	}
	social.enterEditStatus()
	social.note = "Xin chào Zalo Go"
	social.commit()
	acceptSocial(t)
	social.close()

	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openSample(path)
	if err != nil {
		t.Fatal(err)
	}
	local = reopened
	local.selectThread(3)
	openSocial("selfProfile", -1)
	if social.profile.bestName() != "Minh Thư" || social.profile.Status != "Xin chào Zalo Go" || social.profile.dobLabel() != "10/03/1998" {
		t.Fatalf("sample profile did not persist: %+v", social.profile)
	}
}

func TestSocialAvatarHistoryReuseAndDelete(t *testing.T) {
	testSocialState(t)
	var mu sync.Mutex
	var routes []string
	avatarsJSON := `{"photos":[{"photoId":"p1","thumb":"https://s120-ava-talk.zadn.vn/p1_t.jpg","hdUrl":"https://s120-ava-talk.zadn.vn/p1.jpg"},{"photoId":"p2","thumb":"https://s120-ava-talk.zadn.vn/p2_t.jpg","hdUrl":"https://s120-ava-talk.zadn.vn/p2.jpg"},{"photoId":"p2","thumb":"https://s120-ava-talk.zadn.vn/dup.jpg"},{"photoId":"p3","thumb":"https://evil.example/bad.jpg"}]}`
	failList := false
	failReuse := false
	failDelete := false
	deleteSoftReject := false
	activeAvatar := "https://s120-ava-talk.zadn.vn/p1.jpg"

	client := newSocialMockClient(t, func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, req.Method+" "+req.URL.Path)
		fL, fR, fD, dSoft := failList, failReuse, failDelete, deleteSoftReject
		avList, actAv := avatarsJSON, activeAvatar
		mu.Unlock()
		switch req.URL.Path {
		case "/api/social/profile/me-v2":
			return mockJSONResp(req, `{"error_code":0,"data":{"userId":"777","displayName":"An","avatar":"`+actAv+`"}}`), nil
		case "/api/social/avatar-list":
			if fL {
				return mockJSONResp(req, `{"error_code":500,"error_message":"Không tải được album"}`), nil
			}
			return mockJSONResp(req, `{"error_code":0,"data":`+avList+`}`), nil
		case "/api/social/reuse-avatar":
			if fR {
				return mockJSONResp(req, `{"error_code":403,"error_message":"Không thể đổi ảnh"}`), nil
			}
			mu.Lock()
			activeAvatar = "https://s120-ava-talk.zadn.vn/p2.jpg"
			mu.Unlock()
			return mockJSONResp(req, `{"error_code":0,"data":{"avatar":"https://s120-ava-talk.zadn.vn/p2.jpg"}}`), nil
		case "/api/social/del-avatars":
			if fD {
				return mockJSONResp(req, `{"error_code":500,"error_message":"Lỗi xóa ảnh"}`), nil
			}
			if dSoft {
				return mockJSONResp(req, `{"error_code":0,"data":{"failed":[{"photoId":"p1"}]}}`), nil
			}
			mu.Lock()
			avatarsJSON = `{"photos":[{"photoId":"p2","thumb":"https://s120-ava-talk.zadn.vn/p2_t.jpg","hdUrl":"https://s120-ava-talk.zadn.vn/p2.jpg"}]}`
			mu.Unlock()
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		default:
			t.Errorf("unexpected route %s", req.URL.Path)
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		}
	})

	ctx := t.Context()
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 2)
	wg := &sync.WaitGroup{}
	online = &network{ctx: ctx, c: client, wg: wg, drafts: map[model.ID]string{}}

	// Test load error -> retry flow first.
	failList = true
	openSocial("avatarHistory", -1)
	wg.Wait()
	if !social.poll() || social.avatarErr == "" || len(social.avatars) != 0 {
		t.Fatalf("expected avatar load error, got err=%q len=%d", social.avatarErr, len(social.avatars))
	}
	failList = false
	b := social.bounds()
	lay := social.computeAvatarLayout(b)
	click(b.x+lay.retryBtn.x+lay.retryBtn.w/2, b.y+lay.retryBtn.y+lay.retryBtn.h/2, false)
	wg.Wait()
	if !social.poll() || social.avatarErr != "" || len(social.avatars) != 2 {
		t.Fatalf("retry avatar list failed: err=%q items=%+v", social.avatarErr, social.avatars)
	}
	// Verify deduplication and untrusted URL filtering.
	if social.avatars[0].PhotoID != "p1" || social.avatars[1].PhotoID != "p2" {
		t.Fatalf("bad avatar history items: %+v", social.avatars)
	}

	// Select second avatar and test reuse error (must NOT update profileAvatar).
	social.selectAvatar(1)
	profileAvatar = "https://s120-ava-talk.zadn.vn/p1.jpg"
	failReuse = true
	social.reuseSelectedAvatar()
	if modalTitle != "Đặt lại ảnh đại diện" {
		t.Fatal("missing reuse confirmation")
	}
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.msg == "" || profileAvatar != "https://s120-ava-talk.zadn.vn/p1.jpg" {
		t.Fatalf("reuse error mutated avatar: msg=%q avatar=%q", social.msg, profileAvatar)
	}

	// Reuse succeeds -> updates profileAvatar and reloads list.
	failReuse = false
	social.avatarPostFeed = true
	social.reuseSelectedAvatar()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || profileAvatar != "https://s120-ava-talk.zadn.vn/p2.jpg" {
		t.Fatalf("reuse ACK failed: avatar=%q msg=%q", profileAvatar, social.msg)
	}
	// Drain list reload triggered after standalone reuse.
	wg.Wait()
	social.poll()

	// Delete soft-rejection in data.failed must be treated as error (do NOT remove item).
	deleteSoftReject = true
	social.deleteAvatarAt(0)
	if modalTitle != "Xóa ảnh đại diện?" {
		t.Fatal("missing delete confirmation")
	}
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.msg == "" || len(social.avatars) != 2 {
		t.Fatalf("soft-rejected delete wrongly removed avatar: len=%d msg=%q", len(social.avatars), social.msg)
	}

	// Delete server error must NOT remove item.
	deleteSoftReject = false
	failDelete = true
	social.deleteAvatarAt(0)
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.msg == "" || len(social.avatars) != 2 {
		t.Fatalf("failed delete wrongly removed avatar: len=%d msg=%q", len(social.avatars), social.msg)
	}

	// Delete ACK removes item AND refreshes list from server.
	failDelete = false
	social.deleteAvatarAt(0)
	acceptSocial(t)
	wg.Wait()
	if !social.poll() {
		t.Fatal("delete ACK poll")
	}
	// Wait for post-delete listAvatars refresh!
	wg.Wait()
	social.poll()
	if len(social.avatars) != 1 || social.avatars[0].PhotoID != "p2" {
		t.Fatalf("delete did not refresh avatar list: %+v", social.avatars)
	}

	// Also verify entering avatarHistory from Self Profile camera badge returns to Self Profile on reuse.
	social.close()
	openSocial("selfProfile", -1)
	wg.Wait()
	social.poll()
	pb := social.bounds()
	play := social.computeProfileLayout(pb)
	click(pb.x+play.avatarEdit.x+play.avatarEdit.w/2, pb.y+play.avatarEdit.y+play.avatarEdit.h/2, false)
	if social.mode != "avatarHistory" || social.backMode != "profile" {
		t.Fatalf("camera badge did not enter avatarHistory: mode=%s back=%s", social.mode, social.backMode)
	}
	wg.Wait()
	social.poll()
	social.selectAvatar(0)
	social.reuseSelectedAvatar()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "profile" {
		t.Fatalf("reuse from self profile did not return to profile: mode=%s", social.mode)
	}
	wg.Wait()
	social.poll()
}

func TestSocialMultiGroupInviteStatuses(t *testing.T) {
	testSocialState(t)

	// 1. Unit tests for parseMultiInviteResult — strict ACK verification!
	targets := []personChoice{
		{id: "101", name: "Nhóm Alpha"},
		{id: "102", name: "Nhóm Beta"},
		{id: "103", name: "Nhóm Gamma"},
		{id: "104", name: "Nhóm Delta"},
		{id: "105", name: "Nhóm Epsilon"},
	}
	raw := json.RawMessage(`{
		"grid_message_map": {
			"101": {"error_code": 0},
			"g102": {"error_code": 170, "error_message": "Không có quyền"},
			"103": {},
			"104": {"error_code": 0}
		},
		"grid_error_map": {
			"104": 174
		}
	}`)
	entries := parseMultiInviteResult(raw, targets)
	if len(entries) != 5 {
		t.Fatalf("expected 5 entries, got %d", len(entries))
	}
	if entries[0].Status != inviteSucceeded {
		t.Fatalf("101 should succeed: %+v", entries[0])
	}
	if entries[1].Status != inviteFailed || entries[1].ErrorCode != 170 {
		t.Fatalf("g102 should fail with 170: %+v", entries[1])
	}
	if entries[2].Status != inviteUnconfirmed {
		t.Fatalf("103 empty object without error_code MUST be unconfirmed, got %+v", entries[2])
	}
	if entries[3].Status != inviteFailed || entries[3].ErrorCode != 174 {
		t.Fatalf("104 in grid_error_map MUST fail (error overrides ambiguous message map): %+v", entries[3])
	}
	if entries[4].Status != inviteUnconfirmed {
		t.Fatalf("105 omitted by server MUST be unconfirmed, got %+v", entries[4])
	}
	okC, failC, unconfC := multiInviteCounts(entries)
	if okC != 1 || failC != 2 || unconfC != 2 {
		t.Fatalf("bad counts: ok=%d fail=%d unconf=%d", okC, failC, unconfC)
	}
	// Empty response -> EVERY group unconfirmed (never confirmed!).
	emptyEntries := parseMultiInviteResult(json.RawMessage(`{}`), targets[:2])
	okC, failC, unconfC = multiInviteCounts(emptyEntries)
	if okC != 0 || failC != 0 || unconfC != 2 {
		t.Fatalf("empty server data must be all unconfirmed: ok=%d fail=%d unconf=%d", okC, failC, unconfC)
	}

	// 2. End-to-end UI flow: partial ACK + unconfirmed + retry only non-succeeded + transport error.
	var mu sync.Mutex
	attempt := 0
	var multiCalls int
	client := newSocialMockClient(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/group/invite/multi" {
			t.Errorf("unexpected route %s", req.URL.Path)
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		}
		mu.Lock()
		attempt++
		cur := attempt
		multiCalls++
		mu.Unlock()
		switch cur {
		case 1:
			// Group 101 ACKed, 102 failed, 103 omitted (unconfirmed)
			return mockJSONResp(req, `{"error_code":0,"data":{"grid_message_map":{"101":{"error_code":0},"102":{"error_code":170}}}}`), nil
		case 2:
			// Retry of 102 and 103 succeeds
			return mockJSONResp(req, `{"error_code":0,"data":{"grid_message_map":{"102":{"error_code":0},"103":{"error_code":0}}}}`), nil
		default:
			// Simulated transport/network error -> must report unconfirmed!
			return nil, errors.New("network timeout")
		}
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("25", "An", "")
	s.Describe("101", "Nhóm Alpha", 4)
	s.Describe("102", "Nhóm Beta", 5)
	s.Describe("103", "Nhóm Gamma", 6)
	s.Describe("104", "Nhóm Đã Rời", 3)
	s.SetLeft("104", true)
	installGroups(s, 6)
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, hidden: knownHiddenState(), drafts: map[model.ID]string{}}

	// Stranger & blocked guards on peer profile.
	dBlocked := &socialDialog{mode: "profile", profile: &profileRecord{UID: "25", DisplayName: "An", IsFriend: true, IsBlocked: true}}
	dBlocked.enterMultiInvite()
	if dBlocked.mode != "profile" || !strings.Contains(dBlocked.msg, "bỏ chặn") {
		t.Fatalf("blocked peer allowed multiInvite: mode=%s msg=%q", dBlocked.mode, dBlocked.msg)
	}
	dStranger := &socialDialog{mode: "profile", profile: &profileRecord{UID: "25", DisplayName: "An", IsFriend: false}}
	dStranger.enterMultiInvite()
	if dStranger.mode != "profile" || !strings.Contains(dStranger.msg, "kết bạn") {
		t.Fatalf("stranger peer allowed multiInvite: mode=%s msg=%q", dStranger.mode, dStranger.msg)
	}

	// Open multiInvite for friend slot (find u25).
	friendSlot := -1
	for i, r := range groups.rows {
		if r.Direct && r.ID == "u25" {
			friendSlot = i
			break
		}
	}
	if friendSlot < 0 {
		t.Fatal("missing friend slot")
	}
	openSocial("multiInvite", friendSlot)
	if social == nil || social.mode != "multiInvite" || len(social.choices) != 3 {
		t.Fatalf("expected 3 eligible groups (excluding left/direct), got %+v", social)
	}
	// Select all 3 groups and commit.
	for i := range social.choices {
		social.selectAt(i)
	}
	social.commit()
	if modalTitle != "Thêm vào nhóm" {
		t.Fatalf("missing multiInvite confirmation: %q", modalTitle)
	}
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "multiInviteResult" {
		t.Fatalf("expected multiInviteResult, got mode=%s", social.mode)
	}
	okC, failC, unconfC = multiInviteCounts(social.inviteResults)
	if okC != 1 || failC != 1 || unconfC != 1 {
		t.Fatalf("expected 1/1/1 partial result, got %d/%d/%d (%+v)", okC, failC, unconfC, social.inviteResults)
	}
	// Only confirmed group 101 should be added to mutualGroups.
	if len(social.mutualGroups) != 1 || social.mutualGroups[0].GroupID != "101" {
		t.Fatalf("unconfirmed or failed group added to mutualGroups: %+v", social.mutualGroups)
	}

	// Retry only failed + unconfirmed (2 groups).
	social.retryMultiInvite()
	if modalTitle != "Thử mời lại vào nhóm" {
		t.Fatalf("missing retry confirmation: %q", modalTitle)
	}
	acceptSocial(t)
	wg.Wait()
	if !social.poll() {
		t.Fatal("retry poll failed")
	}
	okC, failC, unconfC = multiInviteCounts(social.inviteResults)
	if okC != 3 || failC != 0 || unconfC != 0 || len(social.job.groups) != 2 {
		t.Fatalf("retry merge failed: ok=%d fail=%d unconf=%d retried=%d", okC, failC, unconfC, len(social.job.groups))
	}
	if multiCalls != 2 {
		t.Fatalf("expected 2 multiInvite HTTP calls before transport-error phase, got %d", multiCalls)
	}
	social.close()

	// Network timeout during multiInvite MUST mark all attempted groups unconfirmed (never confirmed!).
	openSocial("multiInvite", friendSlot)
	social.selectAt(0)
	social.commit()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "multiInviteResult" {
		t.Fatal("network error did not show unconfirmed result screen")
	}
	okC, failC, unconfC = multiInviteCounts(social.inviteResults)
	if okC != 0 || failC != 0 || unconfC != 1 || social.msg == "" {
		t.Fatalf("network error must mark unconfirmed: ok=%d fail=%d unconf=%d msg=%q", okC, failC, unconfC, social.msg)
	}
	if multiCalls < 3 {
		t.Fatalf("expected at least 3 multiInvite HTTP calls (including transport-error phase), got %d", multiCalls)
	}
}

func TestSocialPeerProfileAndMutualGroupsNoIDConfusion(t *testing.T) {
	testSocialState(t)

	var mu sync.Mutex
	var routes []string
	var lastAlias string
	mismatchPeer := false

	client := newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: true}, func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, req.Method+" "+req.URL.Path)
		doMismatch := mismatchPeer
		mu.Unlock()
		switch req.URL.Path {
		case "/api/social/friend/getprofiles/v2":
			if doMismatch {
				return mockJSONResp(req, `{"error_code":0,"data":{"changed_profiles":{"25":{"userId":"999","displayName":"Wrong Person"}}}}`), nil
			}
			return mockJSONResp(req, `{"error_code":0,"data":{"changed_profiles":{"25":{"userId":"25","displayName":"An Nguyễn","zaloName":"An Nguyễn","status":"Xin chào","gender":0,"sdob":"12/05/1995","phoneNumber":"+84912345678","avatar":"https://s120-ava-talk.zadn.vn/25.jpg","cover":"https://cover-talk.zadn.vn/25.jpg","isFr":1}}}}`), nil
		case "/api/social/profile/extra":
			if req.Method != http.MethodGet {
				t.Error("expected profile extra GET")
			}
			// Deliberately include:
			// - "g42" (matches GROUP 42, collides numerically with DIRECT u42!)
			// - "99" (not yet in store, collides numerically with DIRECT u99!)
			// - "u25" (invalid user-prefixed ID that must be filtered out!)
			// - unrelated peer "88" with group "777" (must NEVER leak into peer 25!)
			return mockJSONResp(req, `{"error_code":0,"data":{"groupIds":["g42","99","u25"],"88":{"groupIds":["777"]},"photos":["https://photo.zadn.vn/p1","https://photo.zadn.vn/p2"]}}`), nil
		case "/api/alias/update":
			mu.Lock()
			lastAlias = "updated"
			mu.Unlock()
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		case "/api/alias/remove":
			mu.Lock()
			lastAlias = "removed"
			mu.Unlock()
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		case "/api/friend/block", "/api/friend/unblock", "/api/friend/remove", "/api/friend/closefr/update":
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		default:
			t.Errorf("unexpected route %s", req.URL.Path)
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		}
	})

	// Mismatched UID in GetProfilesV2 must be rejected cleanly.
	mismatchPeer = true
	if res := runSocial(t.Context(), client, socialTask{action: "peerProfile", target: "25"}); res.err == nil {
		t.Fatal("accepted mismatched peer profile UID")
	}
	mismatchPeer = false

	// Setup store with deliberate numeric collisions between direct UIDs (u42, u99) and group IDs (42, 99).
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("42", "Lan Direct", "")
	s.Describe("42", "Nhóm Kế Hoạch 42", 8)
	s.DescribeFriend("99", "Minh Direct", "")
	s.DescribeFriend("25", "An Nguyễn", "https://s120-ava-talk.zadn.vn/25.jpg")
	installGroups(s, 5)
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, hidden: knownHiddenState(), drafts: map[model.ID]string{}}

	// Trying to open peer profile on a group slot must be ignored (no UID/groupId confusion!).
	group42Slot, peer25Slot := -1, -1
	for i, r := range groups.rows {
		if !r.Direct && r.ID == "42" {
			group42Slot = i
		}
		if r.Direct && r.ID == "u25" {
			peer25Slot = i
		}
	}
	openPeerProfile(group42Slot)
	if social != nil {
		t.Fatal("opened peer profile for a group slot")
	}

	// Open peer profile for u25.
	openSocial("profile", peer25Slot)
	if social == nil || social.mode != "profile" || social.profileSelf {
		t.Fatal("peer profile did not open")
	}
	wg.Wait()
	if !social.poll() || social.profile == nil || social.profile.bestName() != "An Nguyễn" {
		t.Fatalf("peer profile load failed: %+v", social)
	}
	if len(social.sharedPhotos) != 2 || social.sharedPhotos[1].Full != "https://photo.zadn.vn/p2" {
		t.Error("profile did not use the peer's photos returned by profile/extra")
	}
	if len(social.mutualGroups) != 2 {
		t.Fatalf("expected exactly 2 mutual groups (42 and 99, never u25 or peer 88's 777), got %+v", social.mutualGroups)
	}
	if social.mutualGroups[0].GroupID != "42" || social.mutualGroups[0].Slot != group42Slot || social.mutualGroups[0].Name != "Nhóm Kế Hoạch 42" {
		t.Fatalf("group 42 collided with direct u42: %+v", social.mutualGroups[0])
	}
	if social.mutualGroups[1].GroupID != "99" || social.mutualGroups[1].Slot != -1 {
		t.Fatalf("group 99 wrongly matched direct u99 slot: %+v", social.mutualGroups[1])
	}

	// Alias update & removal (revert to original ZaloName).
	social.enterEditAlias()
	social.title = "An Team Lead"
	social.commit()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.mode != "profile" || social.profile.bestName() != "An Team Lead" || lastAlias != "updated" {
		t.Fatalf("alias update failed: mode=%s name=%q last=%s", social.mode, social.profile.bestName(), lastAlias)
	}
	social.enterEditAlias()
	social.title = ""
	social.commit()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.profile.bestName() != "An Nguyễn" || lastAlias != "removed" {
		t.Fatalf("alias removal did not revert to ZaloName: name=%q last=%s", social.profile.bestName(), lastAlias)
	}

	// Block -> Unblock -> CloseFriend -> RemoveFriend with confirmations.
	social.toggleBlockPeer()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || !social.profile.IsBlocked || social.profile.IsFriend {
		t.Fatalf("block failed: %+v", social.profile)
	}
	social.toggleBlockPeer()
	acceptSocial(t)
	wg.Wait()
	if !social.poll() || social.profile.IsBlocked {
		t.Fatalf("unblock failed: %+v", social.profile)
	}

	// Mutual groups navigation: open group 42 -> must focus GROUP 42, never direct u42!
	social.enterMutualGroups()
	if social.mode != "mutualGroups" || len(social.filtered) != 2 {
		t.Fatalf("mutualGroups screen failed: mode=%s len=%d", social.mode, len(social.filtered))
	}
	social.selectAt(0)
	if social != nil || groups.rows[selected].Direct || groups.rows[selected].ID != "42" {
		t.Fatalf("mutual group 42 opened wrong thread: selected=%d row=%+v", selected, groups.rows[selected])
	}

	// Mutual groups navigation: open group 99 (not yet in store) -> must create/focus GROUP 99 (!Direct), NEVER direct u99!
	openSocial("mutualGroups", peer25Slot)
	wg.Wait()
	if !social.poll() || len(social.filtered) != 2 {
		t.Fatalf("standalone mutualGroups load failed: len=%d err=%q", len(social.filtered), social.mutualErr)
	}
	social.selectAt(1)
	if social != nil || groups.rows[selected].Direct || groups.rows[selected].ID != "99" {
		t.Fatalf("mutual group 99 confused with direct u99: selected=%d row=%+v", selected, groups.rows[selected])
	}
}

func TestMuteRefreshAndExpiry(t *testing.T) {
	testSocialState(t)
	now := time.Now().Unix()
	d := decodeMutes(json.RawMessage(`{"chatEntries":[{"id":"42","duration":"-1"}],"groupChatEntries":[{"id":42,"duration":3600,"startTime":"10000"},{"id":45,"duration":3600,"startTime":"1"}]}`), 11999)
	if len(d) != 2 || d["u42"] != -1 || d["42"] != 13600 {
		t.Fatal("bad mute snapshot", d)
	}
	groups.rows = []inbox.Row{{ID: "u42", Direct: true}, {ID: "42"}}
	n := &network{muteResults: make(chan muteSnapshot, 1)}
	n.muteResults <- muteSnapshot{entries: map[model.ID]int64{"u42": -1, "42": now + 100}}
	if !n.tickMutes() || !groups.rows[0].Muted || !groups.rows[1].Muted {
		t.Fatal("mute snapshot")
	}
	n.finishMute(operation{action: "unmute", id: "u42"})
	n.muteResults = make(chan muteSnapshot, 1)
	n.muteResults <- muteSnapshot{entries: d, generation: 0}
	n.tickMutes()
	if groups.rows[0].Muted {
		t.Fatal("old fetch overwrote unmute")
	}
	n.applyMutes(now + 101)
	if groups.rows[1].Muted {
		t.Fatal("mute timer")
	}
	morning := time.Date(2026, 12, 17, 7, 50, 0, 0, time.Local)
	if untilMorning(morning) != 600 || untilMorning(morning.Add(10*time.Minute)) != 86400 {
		t.Fatal("8am timer")
	}
}

func TestSocialSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSampleSocial(t)
	W, H = 880, 600
	initSDL(true)
	defer shutdown()
	for _, style := range []palette{day, night} {
		theme = style
		for _, mode := range []string{"create", "rename", "invite", "members", "contact", "lookup"} {
			openSocial(mode, 0)
			b := social.bounds()
			if b.y < 0 || b.y+b.h > H || b.list+b.count*50 > b.h-65 && social.listMode() {
				t.Fatal("dialog bounds", mode)
			}
			scene()
			if mode == "create" {
				click(b.x+52, b.y+b.list+25, false)
				if len(social.picked) != 1 {
					t.Fatal("member click failed")
				}
				scene()
			}
			keyDown(27, false)
			if social != nil {
				t.Fatal("modal stayed open", mode)
			}
		}
		social = &socialDialog{mode: "lookup", field: "note", query: "@fixture", person: &model.UserProfile{UID: "222", DisplayName: "Hà Nguyễn"}}
		scene()
		keyDown(27, false)

		// Render all Zalo PC Profile, Edit Profile, Avatar History, Mutual Groups, and Multi-Group Invite modals in both themes.
		openSocial("selfProfile", -1)
		if social == nil {
			t.Fatal("selfProfile failed to open")
		}
		pb := social.bounds()
		play := social.computeProfileLayout(pb)
		if pb.w != 400 || pb.list != 48 || play.cover.h != 171 || play.avatar.w != 80 || play.avatar.h != 80 || play.avatar.y != play.cover.y+play.cover.h-16 {
			t.Fatalf("selfProfile layout drifted from Zalo PC spec: bounds=%+v cover=%+v avatar=%+v", pb, play.cover, play.avatar)
		}
		scene()
		social.enterEditProfile()
		scene()
		social.goBack()
		social.enterEditStatus()
		scene()
		social.goBack()
		social.enterAvatarHistory(0)
		alay := social.computeAvatarLayout(social.bounds())
		if len(alay.cells) >= 2 && (alay.cells[0].w != 68 || alay.cells[0].h != 68 || alay.cells[1].x-(alay.cells[0].x+alay.cells[0].w) != 24) {
			t.Fatalf("avatar history grid drifted from Zalo PC 68x68 / 24px gap spec: %+v", alay.cells)
		}
		social.selectAvatar(1)
		scene()
		social.close()

		// Peer profile + alias + mutual groups + multi-invite picker & partial/unconfirmed results
		openSocial("profile", 3)
		if social == nil || social.bounds().w != 400 {
			t.Fatal("peer profile modal width must match Zalo PC 400px")
		}
		scene()
		social.enterEditAlias()
		scene()
		social.goBack()
		social.enterMutualGroups()
		scene()
		social.goBack()
		social.enterMultiInvite()
		social.selectAt(0)
		scene()
		social.inviteResults = []multiInviteEntry{
			{GroupID: "101", GroupName: "Nhóm Alpha", Status: inviteSucceeded, Detail: "Đã mời vào nhóm"},
			{GroupID: "102", GroupName: "Nhóm Beta", Status: inviteFailed, ErrorCode: 170, Detail: "Không có quyền thêm thành viên (Mã 170)"},
			{GroupID: "103", GroupName: "Nhóm Gamma", Status: inviteUnconfirmed, Detail: "Chưa xác nhận từ máy chủ"},
		}
		social.mode = "multiInviteResult"
		scene()
		social.close()
	}
}

func TestSocialGroupNameValidation(t *testing.T) {
	testSampleSocial(t)

	// Exact upstream Zalo PC group_config rules: max 50 runes + forbidden chars `|~|!|@|#|%|*|^|$
	ok50 := strings.Repeat("ệ", 50)
	if got, errMsg := validateSocialGroupName("  " + ok50 + "  "); errMsg != "" || got != ok50 {
		t.Fatalf("expected 50-rune Vietnamese name valid, got %q err=%q", got, errMsg)
	}
	if _, errMsg := validateSocialGroupName(strings.Repeat("a", 51)); errMsg == "" {
		t.Fatal("51-rune group name must be rejected")
	}
	for _, ch := range socialGroupForbiddenChars {
		if _, errMsg := validateSocialGroupName("Nhóm " + string(ch) + " mới"); errMsg == "" {
			t.Fatalf("forbidden char %q was not rejected", string(ch))
		}
	}
	auto := sanitizeAutoGroupName([]string{"An@1", "Bình#2", strings.Repeat("Dài ", 20)})
	if strings.ContainsAny(auto, socialGroupForbiddenChars) || len([]rune(auto)) > socialGroupMaxNameRunes {
		t.Fatalf("auto group name violated group_config rules: %q", auto)
	}

	// Dialog input & commit guards on create and rename
	openSocial("rename", 0)
	social.title = "Nhóm @invalid"
	social.commit()
	if modalTitle != "" || social.msg == "" {
		t.Fatalf("rename allowed forbidden char: modal=%q msg=%q", modalTitle, social.msg)
	}
	social.title = strings.Repeat("b", 48)
	social.input("1234", false)
	if len([]rune(social.title)) > 50 || social.msg == "" {
		t.Fatalf("input exceeded 50 runes: len=%d msg=%q", len([]rune(social.title)), social.msg)
	}
	social.close()

	openSocial("create", -1)
	social.selectAt(0)
	social.selectAt(1)
	social.title = "Nhóm $Test"
	social.commit()
	if modalTitle != "" || social.msg == "" {
		t.Fatalf("create allowed forbidden char: modal=%q msg=%q", modalTitle, social.msg)
	}
	social.title = "Nhóm hợp lệ 2026"
	social.commit()
	if modalTitle != "Tạo nhóm" {
		t.Fatalf("valid group name did not reach confirmation: modal=%q msg=%q", modalTitle, social.msg)
	}
	modalTitle, modalText, modalAction = "", "", nil
	social.close()
}
