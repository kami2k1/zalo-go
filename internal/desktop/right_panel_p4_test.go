package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestRightPanelMemberAvatarHydrationAndWireParsing(t *testing.T) {
	testSocialState(t)
	live = true
	profileName = "Tôi Tự Seed"
	profileAvatar = "//s120-ava-talk.zadn.vn/self-seed.jpg"

	var getGroupMembersCalls, getMiniCalls atomic.Int32
	client := newSocialMockClient(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/social/group/members":
			getGroupMembersCalls.Add(1)
			// Real Zalo wire typo key "unchangeds_profile" + http:// CDN URL + avatar_25 key.
			return mockJSONResp(req, `{
				"error_code": 0,
				"data": {
					"changed_profiles": {
						"103_9": {"uid": "103", "dName": "Linh Phạm", "avatar_25": "http://s120-ava-talk.zadn.vn/103.jpg"}
					},
					"unchangeds_profile": {
						"104_2": {"userId": "104", "displayName": "Đức Nguyễn", "fullAvt": "//s120-ava-talk.zadn.vn/104.jpg"},
						"105_1": {"id": "105", "zaloName": "Không Ảnh", "avatar": "http://evil.example/reject.jpg"}
					}
				}
			}`), nil
		case "/api/social/friend/getminiprofiles":
			getMiniCalls.Add(1)
			return mockJSONResp(req, `{
				"error_code": 0,
				"data": {
					"106": {"id": "106", "dName": "Minh Mini", "avt": "https://s120-ava-talk.zadn.vn/106.jpg"}
				}
			}`), nil
		default:
			return mockJSONResp(req, `{"error_code":0,"data":{}}`), nil
		}
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, hidden: knownHiddenState()}

	// 1. groupRoster: flexible decode (id/uid/userId, dName/displayName/zaloName, avatar/avt/avatar_25/fullAvt),
	//    merge missing avatar onto existing known[uid], seed self UID, and flag p.missing whenever avatar=="" && slot<0.
	info := &model.GroupInfo{
		GroupID:   "888",
		Name:      "Nhóm Audit",
		CreatorID: "777",
		AdminIDs:  []model.ID{"101"},
		MemberIDs: []model.ID{"777", "101", "102", "103", "104", "105", "106"},
		Raw: json.RawMessage(`{
			"currentMems": [
				{"uid": "101", "displayName": "Phó Nhóm An", "avt": "http://s120-ava-talk.zadn.vn/101.jpg"},
				{"userId": "102", "dName": "Thành Viên Thiếu Ảnh"}
			],
			"topMember": [
				{"id": "101", "avatar_25": "https://s120-ava-talk.zadn.vn/101-top.jpg"}
			],
			"memVerList": ["103_9", "104_2", "105_1"]
		}`),
	}
	// Pre-seeded contact for 101 WITHOUT avatar must be enriched by currentMems instead of discarding avatar!
	preSeeded := []personChoice{{id: "101", slot: -1, name: "Phó Nhóm An", avatar: ""}}
	roster := groupRoster(info, preSeeded)

	byID := map[model.ID]personChoice{}
	for _, m := range roster {
		byID[m.id] = m
	}
	if byID["777"].name != "Tôi Tự Seed" || byID["777"].avatar != "https://s120-ava-talk.zadn.vn/self-seed.jpg" || byID["777"].missing {
		t.Fatalf("self UID was not seeded with profileName/profileAvatar: %+v", byID["777"])
	}
	if byID["101"].avatar != "https://s120-ava-talk.zadn.vn/101.jpg" || byID["101"].missing {
		t.Fatalf("existing known[101] did not merge avatar from currentMems: %+v", byID["101"])
	}
	if !byID["102"].missing || byID["102"].name != "Thành Viên Thiếu Ảnh" {
		t.Fatalf("member 102 with name!=empty and avatar==empty must have missing=true: %+v", byID["102"])
	}

	// 2. Direct wire parsing of "unchangeds_profile" typo key + untrusted URL rejection.
	parsed := memberProfiles(json.RawMessage(`{
		"unchangeds_profile": {
			"104_2": {"userId": "104", "displayName": "Đức Nguyễn", "fullAvt": "//s120-ava-talk.zadn.vn/104.jpg"},
			"105_1": {"id": "105", "zaloName": "Không Ảnh", "avatar": "http://evil.example/reject.jpg"}
		}
	}`), []model.ID{"104", "105"})
	if parsed["104"].avatar != "https://s120-ava-talk.zadn.vn/104.jpg" || parsed["104"].name != "Đức Nguyễn" {
		t.Fatalf("unchangeds_profile failed to parse 104: %+v", parsed["104"])
	}
	if parsed["105"].avatar != "" || parsed["105"].name != "Không Ảnh" {
		t.Fatalf("untrusted avatar host was not stripped for 105: %+v", parsed["105"])
	}

	// 3. collectMemberHydrateIDs + avatarTried guard + versioned MemVerList hydration.
	filtered := make([]int, len(roster))
	for i := range roster {
		filtered[i] = i
	}
	tried := map[model.ID]bool{}
	batchIDs := collectMemberHydrateIDs(roster, filtered, 0, tried)
	if len(batchIDs) == 0 {
		t.Fatal("expected members lacking avatars to be queued for hydration")
	}
	// Second pass must NOT re-queue already attempted IDs (prevents infinite retry loop on no-avatar users).
	if second := collectMemberHydrateIDs(roster, filtered, 0, tried); len(second) != 0 {
		t.Fatalf("avatarTried guard failed, re-queued: %v", second)
	}

	versions := extractGroupMemVerMap(info)
	got := fetchMemberProfileBatch(t.Context(), client, batchIDs, versions)
	if getGroupMembersCalls.Load() == 0 || getMiniCalls.Load() == 0 {
		t.Fatalf("expected both versioned GetGroupMembers and fallback GetMiniProfiles calls, got gm=%d mini=%d", getGroupMembersCalls.Load(), getMiniCalls.Load())
	}
	if got["103"].avatar != "https://s120-ava-talk.zadn.vn/103.jpg" {
		t.Fatalf("103 avatar_25 http->https upgrade failed: %+v", got["103"])
	}
	if got["104"].avatar != "https://s120-ava-talk.zadn.vn/104.jpg" {
		t.Fatalf("104 unchangeds_profile //->https upgrade failed: %+v", got["104"])
	}
	if got["106"].avatar != "https://s120-ava-talk.zadn.vn/106.jpg" {
		t.Fatalf("106 mini-profile avt failed: %+v", got["106"])
	}

	// 4. Static guarantee: neither right_panel.go nor social_ui.go calls initialAvatar (pale-blue letter circles).
	for _, fname := range []string{"right_panel.go", "social_ui.go"} {
		raw, err := os.ReadFile(desktopTestPath("internal/desktop/"+fname))
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		if strings.Contains(string(raw), "initialAvatar(") {
			t.Fatalf("%s still references pale-blue initialAvatar()", fname)
		}
	}
}

func TestRightPanelMemberUpstreamSortAndPrivacy(t *testing.T) {
	testSocialState(t)
	live = true
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("30", "An Bạn Bè", "https://s120-ava-talk.zadn.vn/30.jpg")
	installGroups(s, 2)

	g := &model.GroupInfo{
		GroupID:   "900",
		CreatorID: "1",
		AdminIDs:  []model.ID{"2", "3"},
		MemberIDs: []model.ID{"1", "2", "3", "20", "21", "30", "40", "777"},
		Raw: json.RawMessage(`{
			"currentMems": [
				{"id": "1", "dName": "Trưởng Nhóm"},
				{"id": "2", "dName": "Tùng Phó"},
				{"id": "3", "dName": "Anh Phó"},
				{"id": "20", "dName": "Đạt Lạ"},
				{"id": "21", "dName": "Bình Lạ"},
				{"id": "30", "dName": "An Bạn Bè"},
				{"id": "40", "dName": "Zalo Helper Bot", "type": 8},
				{"id": "777", "dName": "Chính Mình"}
			]
		}`),
	}
	peers := []personChoice{{id: "30", slot: 0, name: "An Bạn Bè", avatar: "https://s120-ava-talk.zadn.vn/30.jpg"}}
	sorted := sortGroupMembersUpstream(groupRoster(g, peers), g, "777")
	wantOrder := []model.ID{"1", "3", "2", "21", "20", "30", "777", "40"}
	if len(sorted) != len(wantOrder) {
		t.Fatalf("unexpected sorted len %d: %+v", len(sorted), sorted)
	}
	for i, want := range wantOrder {
		if sorted[i].id != want {
			t.Fatalf("sort position %d: got %s (%s), want %s (full=%+v)", i, sorted[i].id, sorted[i].name, want, sorted)
		}
	}

	// Verify lockViewMember privacy hiding for non-admin vs admin.
	g.Setting.LockViewMember = 1
	visMember, hiddenMember := visibleGroupRoster(g, "21", peers)
	if !hiddenMember || len(visMember) != 4 { // creator 1, deputies 2 & 3, self 21
		t.Fatalf("expected non-admin lockViewMember to hide others: hidden=%v len=%d", hiddenMember, len(visMember))
	}
	visAdmin, hiddenAdmin := visibleGroupRoster(g, "2", peers)
	if hiddenAdmin || len(visAdmin) != len(wantOrder) {
		t.Fatalf("expected deputy to see full roster: hidden=%v len=%d", hiddenAdmin, len(visAdmin))
	}
}

func TestRightPanelThreadVariantsCloudAndQuickActions(t *testing.T) {
	testSocialState(t)
	resetRightPanel()
	live = true

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("500", "Nhóm Dev", 8)
	s.DescribeFriend("200", "Bạn Thân", "https://s120-ava-talk.zadn.vn/200.jpg")
	s.DescribeWithAvatar("u300", "Người Lạ", 0, "")
	s.DescribeWithAvatar("u999", "Cloud của tôi", 0, "")
	installGroups(s, 4)

	findSlot := func(id model.ID) int {
		for i, r := range groups.rows {
			if r.ID == id {
				return i
			}
		}
		t.Fatalf("missing row %s", id)
		return -1
	}

	// Group: exactly 4 quick actions (Mute, Pin, Add member, Quản lý nhóm).
	grpSlot := findSlot("500")
	grpActs := rightPanel.generalQuickActions(grpSlot, groups.rows[grpSlot])
	if len(grpActs) != 4 || grpActs[3].line1 != "Quản lý" || grpActs[3].line2 != "nhóm" {
		t.Fatalf("group must have 4 quick actions ending with Quản lý nhóm, got %+v", grpActs)
	}

	// 1-1 Friend: exactly 3 quick actions (Mute, Pin, Tạo nhóm).
	frSlot := findSlot("u200")
	frActs := rightPanel.generalQuickActions(frSlot, groups.rows[frSlot])
	if len(frActs) != 3 || frActs[2].line1 != "Tạo nhóm" {
		t.Fatalf("1-1 friend must have 3 quick actions, got %+v", frActs)
	}

	// 1-1 Stranger: 0 quick actions.
	stSlot := findSlot("u300")
	if stActs := rightPanel.generalQuickActions(stSlot, groups.rows[stSlot]); len(stActs) != 0 {
		t.Fatalf("1-1 stranger must have 0 quick actions, got %+v", stActs)
	}

	// Cloud của tôi: 0 quick actions.
	cloudSlot := findSlot("u999")
	if !isCloudThreadSlot(cloudSlot) {
		t.Fatal("expected Cloud của tôi slot to be detected")
	}
	if clActs := rightPanel.generalQuickActions(cloudSlot, groups.rows[cloudSlot]); len(clActs) != 0 {
		t.Fatalf("Cloud của tôi must have 0 quick actions, got %+v", clActs)
	}
}

func TestRightPanelDockedNavigationWheelBoardPinsAndInstantCheckboxes(t *testing.T) {
	testSocialState(t)
	resetRightPanel()

	var updateSettingCalls, pinListCalls atomic.Int32
	client := newSocialMockClient(t, func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/group/getgi/v2":
			return mockJSONResp(req, `{
				"error_code": 0,
				"data": {
					"groupId": "700",
					"name": "Nhóm Tích Hợp",
					"creatorId": "777",
					"adminIds": ["201"],
					"memberIds": ["777", "201", "202"],
					"totalMember": 3,
					"setting": {"blockName": 0, "setTopicOnly": 0, "lockCreatePost": 0, "lockCreatePoll": 0, "lockSendMsg": 0, "joinAppr": 1}
				}
			}`), nil
		case "/api/group/setting/update":
			updateSettingCalls.Add(1)
			return mockJSONResp(req, `{"error_code": 0, "data": {}}`), nil
		case "/api/group/link/detail":
			return mockJSONResp(req, `{"error_code": 0, "data": {"link": "https://zalo.me/g/testlink", "enabled": 1}}`), nil
		case "/api/group/pending-mems/list":
			return mockJSONResp(req, `{"error_code": 0, "data": {"users": [{"uid": "301", "dName": "Người Chờ", "avatar": "https://s120-ava-talk.zadn.vn/301.jpg"}]}}`), nil
		case "/api/board/topic/list", "/api/board/list":
			return mockJSONResp(req, `{"error_code": 0, "data": {"items": [{"id": "901", "type": 0, "title": "Ghi chú Sprint", "creatorId": "777"}]}}`), nil
		case "/api/board/pin/list", "/api/board/list/pin":
			pinListCalls.Add(1)
			return mockJSONResp(req, `{"error_code": 0, "data": {"boardVersion": 5, "items": [{"id": "902", "type": 2, "title": "Tin ghim quan trọng", "msgId": "55555"}]}}`), nil
		default:
			return mockJSONResp(req, `{"error_code": 0, "data": {}}`), nil
		}
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.Describe("700", "Nhóm Tích Hợp", 3)
	installGroups(s, 2)
	selected = 0

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, hidden: knownHiddenState(), drafts: map[model.ID]string{}}

	// 1. Open docked rpMembers (NO socialDialog modal opened!).
	openRightPanelScreen(rpMembers)
	if !infoOpen || rightPanel.current() != rpMembers || social != nil {
		t.Fatalf("expected docked rpMembers with nil social modal: infoOpen=%v screen=%v social=%v", infoOpen, rightPanel.current(), social)
	}
	wg.Wait()
	rightPanelPoll()
	if len(rightPanel.members.all) != 3 {
		t.Fatalf("expected 3 loaded members in rpMembers, got %d", len(rightPanel.members.all))
	}

	// 2. Search input + IME caret rect + accent-folded filter.
	rightPanel.search.focused = true
	focus = "rpSearch"
	rightPanel.search.box = shellRect{X: 1020, Y: 180, W: 312, H: 32}
	if !rightPanelTextInput("201") {
		t.Fatal("rightPanelTextInput rejected valid input")
	}
	if len(rightPanel.members.filtered) != 1 || rightPanel.members.all[rightPanel.members.filtered[0]].id != "201" {
		t.Fatalf("rpMembers search failed: filtered=%v", rightPanel.members.filtered)
	}
	if r, ok := rightPanelActiveTextRect(); !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("rightPanelActiveTextRect failed: rect=%+v ok=%v", r, ok)
	}
	// Esc clears query first, then blurs focus, then pops screen back to rpGeneral!
	rightPanelKey(27, 0)
	if rightPanel.search.query != "" {
		t.Fatalf("expected Esc to clear query, got %q", rightPanel.search.query)
	}
	if !rightPanelBack() { // blurs search focus
		t.Fatal("expected first rightPanelBack to blur search")
	}
	if !rightPanelBack() || rightPanel.current() != rpGeneral {
		t.Fatalf("expected second rightPanelBack to pop back to rpGeneral, got %v", rightPanel.current())
	}

	// 3. Wheel scroll clamping.
	rightPanel.bounds = shellRect{X: 1008, Y: 24, W: 344, H: 700}
	rightPanel.viewH = 600
	rightPanel.contentH = 1200
	if !rightPanelWheel(1100, 300, -3) || rightPanel.scrollOffset() != 144 {
		t.Fatalf("wheel scroll down failed: offset=%d", rightPanel.scrollOffset())
	}
	rightPanelWheel(1100, 300, 10)
	if rightPanel.scrollOffset() != 0 {
		t.Fatalf("wheel scroll up did not clamp to 0: offset=%d", rightPanel.scrollOffset())
	}

	// 4. Docked rpBoard: switching to "Tin ghim" tab stays IN-PLACE (zero managePins/deskSheet jump!).
	openRightPanelScreen(rpBoard)
	wg.Wait()
	rightPanelPoll()
	rightPanel.board.tab = boardTabPins
	rightPanel.loadBoardAsync(0, groups.rows[0], boardTabPins, false)
	wg.Wait()
	rightPanelPoll()
	if rightPanel.current() != rpBoard || rightPanel.board.tab != boardTabPins || sheet != nil {
		t.Fatalf("Tin ghim tab did not stay in-place in rpBoard: screen=%v tab=%d sheet=%v", rightPanel.current(), rightPanel.board.tab, sheet)
	}

	// 5. Docked rpMedia: opening directly on File tab + multi-select toggle.
	openRightPanelMediaTab(libraryTabFile)
	if rightPanel.current() != rpMedia || rightPanel.media.tab != libraryTabFile {
		t.Fatalf("openRightPanelMediaTab(File) mismatch: screen=%v tab=%d", rightPanel.current(), rightPanel.media.tab)
	}
	wg.Wait()
	rightPanelPoll()

	// 6. Docked rpGroupSetting: instant checkbox toggle (NO confirm() modal!) + nested stack push/pop.
	openRightPanelScreen(rpGroupSetting)
	wg.Wait()
	rightPanelPoll()
	if !rightPanel.admin.isOwner || !rightPanel.admin.isAdmin {
		t.Fatalf("expected owner/admin role in rpGroupSetting, got owner=%v admin=%v", rightPanel.admin.isOwner, rightPanel.admin.isAdmin)
	}
	modalTitle = ""
	rightPanel.toggleSettingInstant(0, groups.rows[0], "lockSendMsg", func(s *model.GroupSetting) { s.LockSendMsg = 1 })
	if modalTitle != "" {
		t.Fatalf("checkbox toggle should be instant with NO confirm modal, got modalTitle=%q", modalTitle)
	}
	if rightPanel.admin.setting.LockSendMsg != 1 {
		t.Fatal("optimistic LockSendMsg update did not apply")
	}
	wg.Wait()
	rightPanelPoll()
	if updateSettingCalls.Load() != 1 {
		t.Fatalf("expected 1 UpdateSetting call, got %d", updateSettingCalls.Load())
	}
	// Turning JoinAppr OFF with pendingCnt > 0 DOES prompt confirmation.
	rightPanel.admin.pendingCnt = 2
	rightPanel.toggleSettingInstant(0, groups.rows[0], "joinAppr", func(s *model.GroupSetting) { s.JoinAppr = 0 })
	if !strings.Contains(modalText, "2 yêu cầu") {
		t.Fatalf("expected pending approval confirmation modal when turning JoinAppr OFF, got %q", modalText)
	}
	modalTitle, modalText, modalAction = "", "", nil

	// Nested sub-view stack: rpGroupSetting -> rpOwnerAdmin -> Back -> rpGroupSetting -> Back -> rpGeneral.
	rightPanel.push(rpOwnerAdmin)
	if rightPanel.current() != rpOwnerAdmin {
		t.Fatalf("expected rpOwnerAdmin, got %v", rightPanel.current())
	}
	if !rightPanelBack() || rightPanel.current() != rpGroupSetting {
		t.Fatalf("expected pop back to rpGroupSetting, got %v", rightPanel.current())
	}
	resetRightPanel()
	if rightPanel.current() != rpGeneral || rightPanel.scrollOffset() != 0 {
		t.Fatalf("resetRightPanel did not reset stack/scroll: screen=%v scroll=%d", rightPanel.current(), rightPanel.scrollOffset())
	}
}

func TestRightPanelMediaPreviewsMergeLocalAndServer(t *testing.T) {
	testSocialState(t)
	calls := 0
	client := makeMockFileClient(t, func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.Path != "/api/mediastore/preview" {
			t.Errorf("unexpected preview %s %s", req.Method, req.URL.Path)
		}
		return mockJSONResp(req, `{"error_code":0,"data":[
 {"id":"1","global_msg_id":"2001","type":"media","sub_type":1,"created_time":1700000100000,"src_url":"https://f.zadn.vn/2001.jpg","thumb_url":"https://f.zadn.vn/2001_t.jpg"},
 {"id":"2","global_msg_id":"2002","type":"file","title":"2.pdf","src_url":"https://f.zadn.vn/2.pdf"},
 {"id":"3","global_msg_id":"2003","type":"link","src_url":"https://zalo.me/pc"}
 ]}`), nil
	})
	nowMS := time.Now().UnixMilli()
	page := []inbox.Message{
		{ID: "1001", At: nowMS - 1000, Text: "[Hình ảnh]", Thumb: "https://f.zadn.vn/1001.jpg", Extra: inbox.Metadata(model.Message{MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(`{"href":"https://f.zadn.vn/1001.jpg","thumb":"https://f.zadn.vn/1001.jpg"}`)})},
		{ID: "1002", At: nowMS - 2000, Text: "[Tệp] spec.pdf", Extra: inbox.Metadata(model.Message{MsgType: model.MsgTypeFile, RawContent: json.RawMessage(`{"fileName":"spec.pdf","fileSize":2048,"href":"https://f.zadn.vn/spec.pdf"}`)})},
		{ID: "1003", At: nowMS - 3000, Text: "https://zalo.me/pc", Extra: inbox.Metadata(model.Message{MsgType: model.MsgTypeLink, Link: &model.LinkCard{URL: "https://zalo.me/pc", Title: "Zalo PC"}})},
		{ID: "1004", At: nowMS - 4000, Recalled: true, Text: "[Hình ảnh]", Thumb: "https://f.zadn.vn/recalled.jpg"},
	}

	media, files, links := loadThreadMediaPreviews(t.Context(), client, nil, "500", false, page)
	if calls != 1 || len(media) != 2 || len(files) != 2 || len(links) != 2 || media[1].ID != "2001" || files[1].ID != "2002" || links[1].ID != "2003" {
		t.Fatalf("unexpected previews: media=%d files=%d links=%d", len(media), len(files), len(links))
	}
	for _, m := range media {
		if m.ID == "1004" {
			t.Fatal("recalled media leaked into right panel preview")
		}
	}
}

func TestRightPanelSDLRenderAllScreensLightAndDark(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("set TEST_GPU=1 to run SDL rendering verification")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSampleSocial(t)
	W, H = 1352, 824
	initSDL(true)
	defer shutdown()

	resetRightPanel()
	rightPanel.productDetail = &catalogProductDetail{
		req: zalo.ProductReq{
			ProductID:    "123",
			ProductName:  "Sản phẩm thử nghiệm",
			Price:        "250000",
			CurrencyUnit: "₫",
			Description:  "Mô tả sản phẩm hiển thị trong Right Panel 344px.",
		},
		path: "?p=123",
	}

	screens := []rightPanelScreen{
		rpGeneral,
		rpMembers,
		rpMedia,
		rpBoard,
		rpReminders,
		rpGroupSetting,
		rpApprovalQueue,
		rpBlockedMembers,
		rpOwnerAdmin,
		rpMutualGroups,
		rpProductDetail,
	}
	for _, pal := range []palette{day, night} {
		theme = pal
		for _, scr := range screens {
			openRightPanelScreen(scr)
			drawRightPanel(W-rightW, titleH, rightW, H-titleH)
			if len(rightPanel.hits) == 0 {
				t.Fatalf("screen %v rendered zero hit rects", scr)
			}
			rightPanelHover(W-rightW+40, titleH+34)
			rightPanelWheel(W-rightW+40, titleH+120, -1)
		}
	}
}
