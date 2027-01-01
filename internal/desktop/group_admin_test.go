package desktop

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const testGroupDecryptKey = "MDEyMzQ1Njc4OWFiY2RlZg=="

type recordedRequest struct {
	Method string
	Path   string
	Params map[string]any
}

func decryptTestParams(t *testing.T, raw string) map[string]any {
	t.Helper()
	if raw == "" {
		return nil
	}
	// req.FormValue already URL-unescaped query/form encoding once; decode raw Base64
	// directly first so '+' characters are never turned into spaces by QueryUnescape.
	ct, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		if unescaped, uErr := url.PathUnescape(raw); uErr == nil && unescaped != "" {
			ct, err = base64.StdEncoding.DecodeString(unescaped)
		}
	}
	if err != nil {
		t.Fatalf("decode base64 params: %v", err)
	}
	key, err := base64.StdEncoding.DecodeString(testGroupDecryptKey)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		t.Fatalf("invalid ciphertext length %d", len(ct))
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("invalid pkcs7 pad %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

func newGroupAdminMockClient(t *testing.T, selfID model.ID, handler func(req recordedRequest) (int, string)) (*zalo.Client, *[]recordedRequest, *sync.Mutex) {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		DecryptKey: testGroupDecryptKey,
		ServiceDomains: map[string]string{
			"group":            "https://mock.invalid",
			"profile":          "https://mock.invalid",
			"friend":           "https://mock.invalid",
			"chat":             "https://mock.invalid",
			"conversation":     "https://mock.invalid",
			"auto_delete_chat": "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "group-admin-session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []recordedRequest
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient: &http.Client{
			Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "mock.invalid" {
					return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
				}
				var params map[string]any
				if p := req.FormValue("params"); p != "" {
					params = decryptTestParams(t, p)
				}
				rec := recordedRequest{Method: req.Method, Path: req.URL.Path, Params: params}
				mu.Lock()
				calls = append(calls, rec)
				mu.Unlock()
				status, body := handler(rec)
				if status == 0 {
					status = 200
				}
				return &http.Response{
					StatusCode: status,
					Header:     make(http.Header),
					Request:    req,
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, &calls, &mu
}

func waitSheetDone(t *testing.T, wg *sync.WaitGroup) {
	t.Helper()
	for range 4 {
		wg.Wait()
		if sheet == nil || !sheet.poll() {
			break
		}
	}
}

func TestGroupAdminRoleAndSettingsFlags(t *testing.T) {
	testSocialState(t)

	// 1. Verify ALL 13 model.GroupSetting fields are mapped and formatted cleanly.
	var s model.GroupSetting
	entries := groupSettingEntries(&s)
	if len(entries) != 13 {
		t.Fatalf("expected all 13 GroupSetting flags mapped, got %d", len(entries))
	}
	wantKeys := []string{
		"joinAppr", "signAdminMsg", "enableMsgHistory", "addMemberOnly",
		"blockName", "setTopicOnly", "lockCreatePost", "lockCreatePoll",
		"lockSendMsg", "lockViewMember", "bannFeature", "dirtyMedia", "banDuration",
	}
	for idx, key := range wantKeys {
		if entries[idx].key != key || entries[idx].flag == nil {
			t.Fatalf("setting[%d] = %q (flag=%v), want %q", idx, entries[idx].key, entries[idx].flag, key)
		}
	}
	// Verify inverted vs direct vs duration display labels.
	if entries[0].stateLabel() != "Tắt" {
		t.Fatalf("joinAppr=0 label = %q, want Tắt", entries[0].stateLabel())
	}
	if entries[8].stateLabel() != "Tất cả thành viên" {
		t.Fatalf("lockSendMsg=0 label = %q, want Tất cả thành viên", entries[8].stateLabel())
	}
	s.LockSendMsg = 1
	s.SignAdminMsg = 1
	s.BanDuration = 604800
	if entries[8].stateLabel() != "Chỉ trưởng/phó nhóm" || entries[1].stateLabel() != "Bật" || entries[12].stateLabel() != "7 ngày" {
		t.Fatalf("unexpected labels: lockSendMsg=%q signAdminMsg=%q banDuration=%q", entries[8].stateLabel(), entries[1].stateLabel(), entries[12].stateLabel())
	}

	// 2. Verify role resolution and posting/permission enforcement (re-notes/37).
	g := &model.GroupInfo{
		GroupID:   "500",
		Name:      "Nhóm Quản Trị",
		CreatorID: "100",
		AdminIDs:  []model.ID{"200"},
		MemberIDs: []model.ID{"100", "200", "300"},
		Setting: model.GroupSetting{
			LockSendMsg:    1,
			BlockName:      1,
			AddMemberOnly:  1,
			SetTopicOnly:   1,
			LockCreatePost: 1,
			LockCreatePoll: 1,
			LockViewMember: 1,
		},
	}
	if resolveGroupRole(g, "100") != groupAdminRoleLeader || resolveGroupRole(g, "200") != groupAdminRoleDeputy || resolveGroupRole(g, "300") != groupAdminRoleMember || resolveGroupRole(g, "999") != groupAdminRoleNone {
		t.Fatalf("role resolution mismatch")
	}
	if ok, known := canPostInGroup(g, "100"); !ok || !known {
		t.Fatalf("leader must post when lockSendMsg=1")
	}
	if ok, known := canPostInGroup(g, "200"); !ok || !known {
		t.Fatalf("deputy must post when lockSendMsg=1")
	}
	if ok, known := canPostInGroup(g, "300"); ok || !known {
		t.Fatalf("ordinary member must be blocked when lockSendMsg=1")
	}
	if _, known := canPostInGroup(&model.GroupInfo{GroupID: "500"}, "300"); known {
		t.Fatalf("missing metadata must report unknown permission")
	}
	if canChangeGroupInfo(g, "300") || canAddGroupMembers(g, "300") || canPinInGroup(g, "300") || canCreateGroupPost(g, "300") || canCreateGroupPoll(g, "300") || canViewGroupMembers(g, "300") {
		t.Fatalf("member should be denied restricted settings")
	}
	if !canManageGroupTarget(g, "100", "200") || !canManageGroupTarget(g, "200", "300") || canManageGroupTarget(g, "200", "100") || canManageGroupTarget(g, "300", "200") {
		t.Fatalf("hierarchy rules violated")
	}

	// 3. Mock server: test setting update with ALL 13 fields, mid-operation demotion,
	// concurrent setting drift, and block share (normal group vs community).
	var mu sync.Mutex
	curAdmins := []string{"200"}
	curSetting := model.GroupSetting{JoinAppr: 1}
	curType := groupTypeNormal
	var updatedPayload map[string]any
	var blockShareCalls int

	client, calls, callMu := newGroupAdminMockClient(t, "200", func(req recordedRequest) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Path {
		case "/api/group/getgi/v2":
			sb, _ := json.Marshal(curSetting)
			ab, _ := json.Marshal(curAdmins)
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"500","name":"Nhóm Quản Trị","type":%d,"creatorId":"100","adminIds":%s,"memberIds":["100","200","300"],"totalMember":3,"setting":%s}}`, curType, string(ab), string(sb))
		case "/api/group/setting/update":
			updatedPayload = req.Params
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/link/detail":
			return 200, `{"error_code":0,"data":{"link":"https://zalo.me/g/abc123","enabled":1}}`
		case "/api/group/pending-mems/list":
			return 200, `{"error_code":0,"data":{"users":[{"uid":"401","dpn":"Chờ 1"},{"uid":"402","dpn":"Chờ 2"}]}}`
		case "/api/conv/blocksharing/getConvers":
			return 200, `{"error_code":0,"data":{"convers":[{"threadId":"500","isGroup":1,"isEnabled":0}]}}`
		case "/api/conv/blocksharing/updateConvers":
			if req.Params["threadId"] != "500" || req.Params["isGroup"] != float64(1) {
				t.Errorf("unexpected UpdateBlockSharing wire payload: %+v", req.Params)
			}
			blockShareCalls++
			return 200, `{"error_code":0,"data":{}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	// Deputy updates multiple flags including signAdminMsg, lockSendMsg, bannFeature, dirtyMedia, banDuration.
	next := curSetting
	next.SignAdminMsg = 1
	next.LockSendMsg = 1
	next.BannFeature = 1
	next.DirtyMedia = 1
	next.BanDuration = 259200
	if _, err := updateGroupSettingChecked(t.Context(), client, "500", curSetting, next); err != nil {
		t.Fatalf("updateGroupSettingChecked failed: %v", err)
	}
	if updatedPayload["signAdminMsg"] != float64(1) || updatedPayload["lockSendMsg"] != float64(1) || updatedPayload["bannFeature"] != float64(1) || updatedPayload["dirtyMedia"] != float64(1) || updatedPayload["banDuration"] != float64(259200) {
		t.Fatalf("missing core setting flags on wire: %+v", updatedPayload)
	}

	// Concurrent setting change mid-operation must fail without calling UpdateSetting.
	mu.Lock()
	curSetting.BlockName = 1
	mu.Unlock()
	callMu.Lock()
	before := len(*calls)
	callMu.Unlock()
	if _, err := updateGroupSettingChecked(t.Context(), client, "500", model.GroupSetting{JoinAppr: 1}, next); !errors.Is(err, errGroupSettingsChanged) {
		t.Fatalf("expected errGroupSettingsChanged, got %v", err)
	}
	callMu.Lock()
	after := len(*calls)
	callMu.Unlock()
	if after != before+1 {
		t.Fatalf("stale setting update should only call GetInfo, calls delta=%d", after-before)
	}

	// Role change mid-operation: deputy demoted before confirming setting toggle.
	mu.Lock()
	curAdmins = []string{}
	curSetting = model.GroupSetting{JoinAppr: 1}
	mu.Unlock()
	if _, err := updateGroupSettingChecked(t.Context(), client, "500", curSetting, next); !errors.Is(err, errGroupAdminRequired) {
		t.Fatalf("expected errGroupAdminRequired after demotion, got %v", err)
	}

	// Non-admin opening groupSettings UI sees read-only rows and admin-only banner.
	store := inbox.NewPrivate()
	defer store.Close()
	live = true
	store.Describe("500", "Nhóm Quản Trị", 3)
	installGroups(store, 2)
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, drafts: map[model.ID]string{}, pins: map[model.ID]bool{}, hidden: knownHiddenState()}
	groupSettings(0)
	waitSheetDone(t, wg)
	if sheet == nil || !strings.Contains(sheet.status, "quản trị viên") {
		t.Fatalf("expected non-admin banner in groupSettings, status=%q", sheet.status)
	}
	for idx := range 13 {
		if sheet.rows[idx].pick != nil {
			t.Fatalf("non-admin setting row %d (%s) should be read-only", idx, sheet.rows[idx].title)
		}
	}

	// Re-promote to deputy and verify pending-member warning when toggling JoinAppr OFF.
	mu.Lock()
	curAdmins = []string{"200"}
	mu.Unlock()
	groupSettings(0)
	waitSheetDone(t, wg)
	sheet.selectAt(0) // JoinAppr (currently ON, 2 pending members)
	if !strings.Contains(modalText, "Toàn bộ 2 yêu cầu") {
		t.Fatalf("expected pending approval warning modal, got %q", modalText)
	}
	modalTitle, modalText, modalAction = "", "", nil

	// Block share blocked on community, allowed on normal group.
	mu.Lock()
	curType = groupTypeCommunity
	mu.Unlock()
	if err := updateGroupBlockShareChecked(t.Context(), client, "500", true); !errors.Is(err, errCommunityNoBlockShare) {
		t.Fatalf("expected errCommunityNoBlockShare on community, got %v", err)
	}
	mu.Lock()
	curType = groupTypeNormal
	mu.Unlock()
	if err := updateGroupBlockShareChecked(t.Context(), client, "500", true); err != nil || blockShareCalls != 1 {
		t.Fatalf("expected block share update on normal group: err=%v calls=%d", err, blockShareCalls)
	}
}

func TestGroupAdminCreateAndAddMembersPartialErrors(t *testing.T) {
	testSocialState(t)

	// Verify friendCandidates excludes strangers, groups, and self.
	store := inbox.NewPrivate()
	defer store.Close()
	live = true
	store.DescribeFriend("10", "An", "")
	store.DescribeFriend("20", "Bình", "")
	store.DescribeFriend("30", "Cường", "")
	store.DescribeWithAvatar("u40", "Người Lạ", 0, "") // NOT a friend!
	store.Describe("500", "Nhóm Đã Có", 4)
	installGroups(store, 6)

	var addMemberOnly int
	var joinAppr int
	var selfRole string = "member"
	var inviteHits []model.ID
	var createReqs []map[string]any

	client, calls, mu := newGroupAdminMockClient(t, "777", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/create/v2":
			createReqs = append(createReqs, req.Params)
			return 200, `{"error_code":0,"data":{"groupId":"888","name":"","totalMember":3,"sucessMembers":["10","20"],"errorMembers":["30"],"error_data":{"175":["30"]}}}`
		case "/api/group/getgi/v2":
			admins := `[]`
			if selfRole == "deputy" {
				admins = `["777"]`
			}
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"500","name":"Nhóm Đã Có","creatorId":"1","adminIds":%s,"memberIds":["1","777","20"],"totalMember":3,"setting":{"addMemberOnly":%d,"joinAppr":%d}}}`, admins, addMemberOnly, joinAppr)
		case "/api/group/invite/v2":
			rawMems, _ := req.Params["members"].([]any)
			var target model.ID
			if len(rawMems) > 0 {
				target = model.ID(fmt.Sprint(rawMems[0]))
			}
			inviteHits = append(inviteHits, target)
			switch target {
			case "30":
				return 200, `{"error_code":833,"error_message":"block sharing limit"}`
			case "99":
				return 200, `{"error_code":166,"error_message":"permission revoked"}`
			default:
				return 200, `{"error_code":0,"data":{}}`
			}
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	online = &network{ctx: t.Context(), c: client, wg: &sync.WaitGroup{}, drafts: map[model.ID]string{}, hidden: knownHiddenState()}
	cands := friendCandidates(nil)
	if len(cands) != 3 {
		t.Fatalf("expected 3 friends only (no stranger/group), got %+v", cands)
	}
	for _, p := range cands {
		if p.id == "40" {
			t.Fatalf("stranger UID 40 leaked into friendCandidates")
		}
	}

	// Create group validation: < 2 friends, duplicate, or self must fail with ZERO API calls.
	for _, bad := range [][]personChoice{
		{{id: "10", name: "An"}},
		{{id: "10", name: "An"}, {id: "10", name: "An"}},
		{{id: "10", name: "An"}, {id: "777", name: "Tôi"}},
	} {
		if _, err := createGroupChecked(t.Context(), client, "Nhóm Lỗi", bad); !errors.Is(err, errInvalidGroupMembers) {
			t.Fatalf("expected errInvalidGroupMembers for %+v, got %v", bad, err)
		}
	}
	mu.Lock()
	if len(*calls) != 0 {
		t.Fatalf("invalid create sent %d API requests", len(*calls))
	}
	mu.Unlock()

	// Create group with OPTIONAL (empty) name + partial member failure (UID 30 error 175).
	res, err := createGroupChecked(t.Context(), client, "", []personChoice{
		{id: "10", name: "An"},
		{id: "20", name: "Bình"},
		{id: "30", name: "Cường"},
	})
	if err != nil {
		t.Fatalf("createGroupChecked optional name failed: %v", err)
	}
	if res.NameChanged || res.Name != "An, Bình, Cường" || createReqs[0]["nameChanged"] != float64(0) {
		t.Fatalf("unexpected optional group name handling: %+v wire=%+v", res, createReqs[0])
	}
	if res.Report.Succeeded != 2 || res.Report.Failed != 1 || res.Report.Items[2].Code != 175 {
		t.Fatalf("partial create report mismatch: %+v", res.Report)
	}

	// Create group with explicit custom name sets nameChanged=1.
	resCustom, err := createGroupChecked(t.Context(), client, "Dự án Go", []personChoice{
		{id: "10", name: "An"},
		{id: "20", name: "Bình"},
	})
	if err != nil || !resCustom.NameChanged || createReqs[1]["nameChanged"] != float64(1) || createReqs[1]["gname"] != "Dự án Go" {
		t.Fatalf("custom name create mismatch: res=%+v err=%v wire=%+v", resCustom, err, createReqs[1])
	}

	// Add members blocked when addMemberOnly=1 for regular member.
	addMemberOnly = 1
	selfRole = "member"
	if _, err := executeGroupBatch(t.Context(), client, "500", "Nhóm Đã Có", batchInvite, []personChoice{{id: "10", name: "An"}}); !errors.Is(err, errGroupAdminRequired) {
		t.Fatalf("expected errGroupAdminRequired when addMemberOnly=1 for regular member, got %v", err)
	}
	if len(inviteHits) != 0 {
		t.Fatalf("invite called despite addMemberOnly=1")
	}

	// Ordinary member when addMemberOnly=0 & joinAppr=1 -> pending approval + already-member skipped + partial error 833.
	addMemberOnly = 0
	joinAppr = 1
	report, err := executeGroupBatch(t.Context(), client, "500", "Nhóm Đã Có", batchInvite, []personChoice{
		{id: "10", name: "An"},
		{id: "20", name: "Bình"},  // already in group -> skipped
		{id: "30", name: "Cường"}, // server error 833 -> failed
	})
	if err != nil {
		t.Fatalf("invite batch failed: %v", err)
	}
	if report.Pending != 1 || report.Skipped != 1 || report.Failed != 1 || report.Items[2].Code != 833 {
		t.Fatalf("unexpected invite partial report: %+v", report)
	}

	// Mid-operation permission revocation (166 on item 2) stops item 3 immediately.
	inviteHits = nil
	selfRole = "deputy"
	joinAppr = 0
	revokedReport, err := executeGroupBatch(t.Context(), client, "500", "Nhóm Đã Có", batchInvite, []personChoice{
		{id: "10", name: "An"},
		{id: "99", name: "Mất Quyền"},
		{id: "101", name: "Không Gọi"},
	})
	if err != nil {
		t.Fatalf("revoked invite batch error: %v", err)
	}
	if !revokedReport.Aborted || revokedReport.Succeeded != 1 || revokedReport.Denied != 2 || len(inviteHits) != 2 {
		t.Fatalf("mid-op revocation should stop remaining calls: report=%+v hits=%v", revokedReport, inviteHits)
	}
}

func TestGroupAdminLargeRosterPaginationAndNonFriendIsolation(t *testing.T) {
	testSocialState(t)

	store := inbox.NewPrivate()
	defer store.Close()
	live = true
	store.DescribeFriend("10", "Bạn Thân An", "")
	store.Describe("600", "Nhóm Lớn", 135)
	installGroups(store, 4)

	// Build a 135-member group: creator 1, deputy 2, friend 10, self 777, plus 131 non-friends (1000..1130).
	memVer := make([]string, 0, 131)
	for uid := 1000; uid < 1131; uid++ {
		memVer = append(memVer, fmt.Sprintf("%d_1", uid))
	}
	memVerJSON, _ := json.Marshal(memVer)
	rawGroup := fmt.Sprintf(`{"groupId":"600","name":"Nhóm Lớn","creatorId":"1","adminIds":["2"],"memberIds":["1","2","10","777"],"memVerList":%s,"currentMems":[{"id":"1","dName":"Trưởng Nhóm"},{"id":"2","dName":"Phó Nhóm"}],"totalMember":135,"setting":{"lockViewMember":0}}`, string(memVerJSON))

	var batchSizes []int
	var groupMembersCalls int
	client, _, _ := newGroupAdminMockClient(t, "777", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			return 200, `{"error_code":0,"data":` + rawGroup + `}`
		case "/api/social/group/members":
			groupMembersCalls++
			rawVers, _ := req.Params["friend_pversion_map"].([]any)
			batchSizes = append(batchSizes, len(rawVers))
			profiles := make(map[string]map[string]string, len(rawVers))
			for _, v := range rawVers {
				idStr, _, _ := strings.Cut(fmt.Sprint(v), "_")
				profiles[idStr] = map[string]string{
					"userId":      idStr,
					"displayName": "Thành Viên Đặc Biệt " + idStr,
					"avatar":      "https://s120-ava-talk.zadn.vn/u/" + idStr + ".jpg",
				}
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": map[string]any{"profiles": profiles}})
			return 200, string(b)
		case "/api/social/friend/getminiprofiles":
			rawIDs, _ := req.Params["friend_ids"].([]any)
			if len(rawIDs) == 0 {
				rawIDs, _ = req.Params["uids"].([]any)
			}
			batchSizes = append(batchSizes, len(rawIDs))
			profiles := make(map[string]map[string]string, len(rawIDs))
			for _, v := range rawIDs {
				idStr := fmt.Sprint(v)
				profiles[idStr] = map[string]string{
					"userId":      idStr,
					"displayName": "Thành Viên Đặc Biệt " + idStr,
					"avatar":      "https://s120-ava-talk.zadn.vn/u/" + idStr + ".jpg",
				}
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": map[string]any{"profiles": profiles}})
			return 200, string(b)
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	g, err := client.Group.GetInfo(t.Context(), "600")
	if err != nil {
		t.Fatal(err)
	}
	peers := []personChoice{{slot: 0, id: "10", name: "Bạn Thân An"}}
	list, hidden := visibleGroupRoster(g, "777", peers)
	if hidden || len(list) != 135 {
		t.Fatalf("expected 135 visible members, got len=%d hidden=%v", len(list), hidden)
	}

	// Pagination across 3 pages (50, 50, 35).
	p1, cur1, total := sliceRosterPage(list, 1, rosterPageSize)
	p2, cur2, _ := sliceRosterPage(list, 2, rosterPageSize)
	p3, cur3, _ := sliceRosterPage(list, 3, rosterPageSize)
	if total != 3 || cur1 != 1 || len(p1) != 50 || cur2 != 2 || len(p2) != 50 || cur3 != 3 || len(p3) != 35 {
		t.Fatalf("pagination mismatch: total=%d pages=%d,%d,%d", total, len(p1), len(p2), len(p3))
	}

	// Hydrate page 1 in bounded batches (<= 32) using ProfileService.GetGroupMembers (CORE-0452)
	// with GetMiniProfiles fallback, and verify non-friends NEVER enter friend store!
	memVerMap := extractGroupMemVerMap(g)
	updated, err := hydrateMissingMembersWithVersions(t.Context(), client, list, 0, rosterPageSize, memVerMap)
	if err != nil || updated == 0 || groupMembersCalls == 0 {
		t.Fatalf("hydrateMissingMembersWithVersions failed: updated=%d groupMembersCalls=%d err=%v", updated, groupMembersCalls, err)
	}
	for _, sz := range batchSizes {
		if sz > memberHydrateBatchMax {
			t.Fatalf("mini-profile batch exceeded max %d: got %d", memberHydrateBatchMax, sz)
		}
	}
	// Verify search works across hydrated names (diacritic-insensitive) AND unhydrated UIDs on page 3!
	if hits := filterRosterMembers(list, "dac biet 1005"); len(hits) != 1 || hits[0].id != "1005" {
		t.Fatalf("diacritic-insensitive search failed: %+v", hits)
	}
	if hits := filterRosterMembers(list, "1129"); len(hits) != 1 || hits[0].id != "1129" {
		t.Fatalf("cross-page UID search failed: %+v", hits)
	}

	// CRITICAL F-095: verify ZERO non-friends were turned into friends in inbox.Store!
	groups.refresh()
	friendCount := 0
	for _, r := range groups.rows {
		if r.Direct && r.Friend {
			friendCount++
			if r.ID != "u10" {
				t.Fatalf("non-friend %s was turned into a friend!", r.ID)
			}
		}
		if strings.HasPrefix(r.ID.String(), "u100") {
			t.Fatalf("non-friend member %s leaked into conversation list!", r.ID)
		}
	}
	if friendCount != 1 {
		t.Fatalf("expected exactly 1 friend, got %d", friendCount)
	}

	// Verify lockViewMember hides ordinary members from non-admins, but NOT from admins.
	g.Setting.LockViewMember = 1
	hiddenList, wasHidden := visibleGroupRoster(g, "777", peers)
	if !wasHidden || len(hiddenList) != 3 { // creator 1, deputy 2, self 777
		t.Fatalf("lockViewMember failed for ordinary member: hidden=%v len=%d", wasHidden, len(hiddenList))
	}
	adminList, adminHidden := visibleGroupRoster(g, "2", peers)
	if adminHidden || len(adminList) != 135 {
		t.Fatalf("lockViewMember should not hide roster from deputy: hidden=%v len=%d", adminHidden, len(adminList))
	}
}

func TestGroupAdminBatchModerationAndPaginatedBlocklist(t *testing.T) {
	testSocialState(t)

	var selfRole = "deputy"
	var kickCalls, blockCalls, unblockCalls, reviewCalls []model.ID
	var revokeOnKick model.ID

	client, _, _ := newGroupAdminMockClient(t, "200", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			admins := `["200","201"]`
			if selfRole == "member" {
				admins = `["201"]`
			} else if selfRole == "leader" {
				return 200, `{"error_code":0,"data":{"groupId":"700","name":"Nhóm Kiểm Duyệt","creatorId":"200","adminIds":["201"],"memberIds":["200","201","301","302","303"],"totalMember":5,"setting":{"joinAppr":1}}}`
			}
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"700","name":"Nhóm Kiểm Duyệt","creatorId":"100","adminIds":%s,"memberIds":["100","200","201","301","302","303"],"totalMember":6,"setting":{"joinAppr":1}}}`, admins)
		case "/api/group/kickout":
			mems, _ := req.Params["members"].([]any)
			uid := model.ID(fmt.Sprint(mems[0]))
			kickCalls = append(kickCalls, uid)
			if uid == revokeOnKick {
				return 200, `{"error_code":166,"error_message":"not admin"}`
			}
			if uid == "302" {
				return 200, `{"error_code":168,"error_message":"unknown"}`
			}
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/blockedmems/add":
			mems, _ := req.Params["members"].([]any)
			uid := model.ID(fmt.Sprint(mems[0]))
			blockCalls = append(blockCalls, uid)
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/blockedmems/remove":
			mems, _ := req.Params["members"].([]any)
			uid := model.ID(fmt.Sprint(mems[0]))
			unblockCalls = append(unblockCalls, uid)
			if uid == "502" {
				return 200, `{"error_code":168,"error_message":"failed"}`
			}
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/blockedmems/list":
			page := int(req.Params["page"].(float64))
			if page == 1 {
				items := make([]map[string]any, 50)
				for i := range items {
					items[i] = map[string]any{"uid": strconv.Itoa(500 + i), "dName": fmt.Sprintf("Chặn %d", i+1)}
				}
				b, _ := json.Marshal(map[string]any{"error_code": 0, "data": map[string]any{"blocked_members": items, "has_more": true, "total": 62}})
				return 200, string(b)
			}
			items := make([]map[string]any, 12)
			for i := range items {
				items[i] = map[string]any{"uid": strconv.Itoa(550 + i), "dName": fmt.Sprintf("Chặn %d", 51+i)}
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": map[string]any{"blocked_members": items, "has_more": false, "total": 62}})
			return 200, string(b)
		case "/api/group/pending-mems/list":
			return 200, `{"error_code":0,"data":{"users":[{"uid":"601","dpn":"Yêu Cầu 1","user_submit":{"uid":"301","dpn":"Người Mời"}},{"uid":"602","dpn":"Yêu Cầu 2"},{"uid":"603","dpn":"Yêu Cầu 3"}]}}`
		case "/api/group/pending-mems/review":
			mems, _ := req.Params["members"].([]any)
			uid := model.ID(fmt.Sprint(mems[0]))
			reviewCalls = append(reviewCalls, uid)
			if uid == "602" {
				return 200, `{"error_code":178,"error_message":"already approved"}`
			}
			if uid == "603" {
				return 200, `{"error_code":172,"error_message":"over member limit"}`
			}
			return 200, `{"error_code":0,"data":{}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	// 1. Deputy multi-select kick: enforces hierarchy (denies leader 100 & peer deputy 201),
	// skips already-left member 399, succeeds on 301 & 303, records partial failure on 302!
	report, err := executeGroupBatch(t.Context(), client, "700", "Nhóm Kiểm Duyệt", batchKick, []personChoice{
		{id: "100", name: "Trưởng"},
		{id: "201", name: "Phó Khác"},
		{id: "399", name: "Đã Rời"},
		{id: "301", name: "TV 1"},
		{id: "302", name: "TV 2"},
		{id: "303", name: "TV 3"},
	})
	if err != nil {
		t.Fatalf("batchKick failed: %v", err)
	}
	if report.Succeeded != 2 || report.Failed != 1 || report.Denied != 2 || report.Skipped != 1 || len(kickCalls) != 3 {
		t.Fatalf("unexpected kick batch report: %+v calls=%v", report, kickCalls)
	}

	// 2. Mid-operation permission revocation during batch kick: stops immediately on 166!
	kickCalls = nil
	revokeOnKick = "302"
	aborted, err := executeGroupBatch(t.Context(), client, "700", "Nhóm Kiểm Duyệt", batchKick, []personChoice{
		{id: "301", name: "TV 1"},
		{id: "302", name: "TV 2"},
		{id: "303", name: "TV 3"},
	})
	if err != nil {
		t.Fatalf("aborted batchKick err: %v", err)
	}
	if !aborted.Aborted || aborted.Succeeded != 1 || aborted.Denied != 2 || len(kickCalls) != 2 {
		t.Fatalf("expected immediate abort on 166: report=%+v calls=%v", aborted, kickCalls)
	}
	revokeOnKick = ""

	// 3. Multi-select block for leader can block deputy 201 + regular member 301.
	selfRole = "leader"
	blkReport, err := executeGroupBatch(t.Context(), client, "700", "Nhóm Kiểm Duyệt", batchBlock, []personChoice{
		{id: "201", name: "Phó"},
		{id: "301", name: "TV 1"},
	})
	if err != nil || blkReport.Succeeded != 2 || len(blockCalls) != 2 {
		t.Fatalf("leader batchBlock mismatch: report=%+v err=%v calls=%v", blkReport, err, blockCalls)
	}

	// 4. Paginated blocked list (page 1 = 50 + hasMore, page 2 = 12 + !hasMore) & partial unblock report.
	bp1, err := fetchBlockedMembersPage(t.Context(), client, "700", 1, 50)
	if err != nil || len(bp1.Items) != 50 || !bp1.HasMore || bp1.Total != 62 {
		t.Fatalf("blocked page 1 mismatch: %+v err=%v", bp1, err)
	}
	bp2, err := fetchBlockedMembersPage(t.Context(), client, "700", 2, 50)
	if err != nil || len(bp2.Items) != 12 || bp2.HasMore {
		t.Fatalf("blocked page 2 mismatch: %+v err=%v", bp2, err)
	}
	unblkReport, err := executeGroupBatch(t.Context(), client, "700", "Nhóm Kiểm Duyệt", batchUnblock, []personChoice{
		{id: "501", name: "Chặn 2"},
		{id: "502", name: "Chặn 3"},
	})
	if err != nil || unblkReport.Succeeded != 1 || unblkReport.Failed != 1 || len(unblockCalls) != 2 {
		t.Fatalf("unblock partial report mismatch: %+v err=%v", unblkReport, err)
	}

	// 5. Pending approval queue + multi-select approve partial errors (178, 172) & reject.
	pending, err := fetchPendingMembers(t.Context(), client, "700")
	if err != nil || len(pending) != 3 || !strings.Contains(pending[0].role, "Mời bởi Người Mời") {
		t.Fatalf("fetchPendingMembers mismatch: %+v err=%v", pending, err)
	}
	apprReport, err := executeGroupBatch(t.Context(), client, "700", "Nhóm Kiểm Duyệt", batchApprove, pending)
	if err != nil || apprReport.Succeeded != 1 || apprReport.Failed != 2 || apprReport.Items[1].Code != 178 || apprReport.Items[2].Code != 172 {
		t.Fatalf("approve partial report mismatch: %+v err=%v", apprReport, err)
	}
	if len(reviewCalls) != 3 {
		t.Fatalf("expected 3 review calls, got %d", len(reviewCalls))
	}

	// 6. Regular member denied listing/moderating pending & blocked members.
	selfRole = "member"
	if _, err := fetchPendingMembers(t.Context(), client, "700"); !errors.Is(err, errGroupAdminRequired) {
		t.Fatalf("expected errGroupAdminRequired for member listing pending, got %v", err)
	}
	if _, err := fetchBlockedMembersPage(t.Context(), client, "700", 1, 50); !errors.Is(err, errGroupAdminRequired) {
		t.Fatalf("expected errGroupAdminRequired for member listing blocked, got %v", err)
	}

	// 7. Verify MultiKick (CORE-0363): filters unauthorized groups and reports per-group status.
	mkClient, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			grid := fmt.Sprint(req.Params["grid"])
			if grid == "701" {
				return 200, `{"error_code":0,"data":{"groupId":"701","name":"Nhóm Quản Trị","creatorId":"100","adminIds":[],"memberIds":["100","301"],"totalMember":2}}`
			}
			// Group 702: caller 100 is only a regular member -> must be denied before MultiKick!
			return 200, `{"error_code":0,"data":{"groupId":"702","name":"Nhóm Thường","creatorId":"999","adminIds":[],"memberIds":["999","100","301"],"totalMember":3}}`
		case "/api/group/kickout/multi":
			grids, _ := req.Params["grids"].([]any)
			if len(grids) != 1 || fmt.Sprint(grids[0]) != "701" {
				t.Errorf("MultiKick should only include authorized group 701, got %+v", grids)
			}
			return 200, `{"error_code":0,"data":{"grid_message_map":{"701":{"error_code":0}}}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})
	mkRes, err := multiKickPeerChecked(t.Context(), mkClient, []model.ID{"701", "702"}, "301")
	if err != nil {
		t.Fatalf("multiKickPeerChecked failed: %v", err)
	}
	multiKickResults("TV 1", []personChoice{{id: "701", name: "Nhóm Quản Trị"}, {id: "702", name: "Nhóm Thường"}}, mkRes, nil)
	if sheet == nil || len(sheet.rows) != 2 || !strings.Contains(sheet.title, "1/2") || !strings.Contains(sheet.rows[1].detail, "166") {
		t.Fatalf("multiKickResults mismatch: title=%q rows=%+v", sheet.title, sheet.rows)
	}

	// 8. Verify showBatchReport renders exact per-item rows.
	showBatchReport(apprReport, nil)
	if sheet == nil || len(sheet.rows) != 3 || !sheet.rows[1].danger || !sheet.rows[2].danger {
		t.Fatalf("showBatchReport rows mismatch: %+v", sheet)
	}
}

func TestGroupAdminDeputiesAndTransferStaleGuard(t *testing.T) {
	testSocialState(t)

	creator := "100"
	admins := []string{"200"}
	members := []string{"100", "200", "300", "301"}
	groupType := groupTypeNormal
	commQualified := true
	var changeOwnerTarget string
	var addAdminCalls, removeAdminCalls, changeOwnerCalls int

	client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			ab, _ := json.Marshal(admins)
			mb, _ := json.Marshal(members)
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"800","name":"Nhóm Quyền","type":%d,"version":"10","creatorId":"%s","adminIds":%s,"memberIds":%s,"totalMember":%d}}`, groupType, creator, string(ab), string(mb), len(members))
		case "/api/group/admins/add":
			addAdminCalls++
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/admins/remove":
			removeAdminCalls++
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/quota/members-comm":
			if req.Params["grId"] != "800" || req.Params["uid"] != "200" || len(req.Params) != 3 {
				t.Errorf("wrong community successor quota request: %v", req.Params)
			}
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"canUpgr":%v,"othersCanUpgr":true}}`, commQualified)
		case "/api/group/change-owner":
			changeOwnerCalls++
			changeOwnerTarget = fmt.Sprint(req.Params["newAdminId"])
			return 200, `{"error_code":0,"data":{}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	// 1. Add / remove deputy happy paths + stale checks.
	if err := addDeputyChecked(t.Context(), client, "800", "300"); err != nil || addAdminCalls != 1 {
		t.Fatalf("addDeputyChecked failed: err=%v calls=%d", err, addAdminCalls)
	}
	if err := addDeputyChecked(t.Context(), client, "800", "200"); !errors.Is(err, errStaleMemberTarget) {
		t.Fatalf("already-deputy must fail with stale error, got %v", err)
	}
	if err := addDeputyChecked(t.Context(), client, "800", "999"); !errors.Is(err, errStaleMemberTarget) {
		t.Fatalf("departed member must fail addDeputy, got %v", err)
	}
	if err := removeDeputyChecked(t.Context(), client, "800", "200"); err != nil || removeAdminCalls != 1 {
		t.Fatalf("removeDeputyChecked failed: err=%v calls=%d", err, removeAdminCalls)
	}
	if err := removeDeputyChecked(t.Context(), client, "800", "300"); !errors.Is(err, errStaleMemberTarget) {
		t.Fatalf("non-deputy must fail removeDeputy with stale error, got %v", err)
	}

	// 2. Transfer leader with STALE-LIST GUARD: target 301 leaves before transfer confirms!
	members = []string{"100", "200", "300"} // 301 left!
	if err := transferGroupOwner(t.Context(), client, "800", "301", "10"); !errors.Is(err, errStaleMemberTarget) || changeOwnerCalls != 0 {
		t.Fatalf("stale transfer target should be rejected before API call: err=%v calls=%d", err, changeOwnerCalls)
	}

	// 3. Community leader transfer checks community member quota before ChangeOwner.
	groupType = groupTypeCommunity
	commQualified = false
	if err := transferGroupOwner(t.Context(), client, "800", "200", "10"); !errors.Is(err, errCommunityQuotaExhausted) || changeOwnerCalls != 0 {
		t.Fatalf("unqualified community transferee must be blocked: err=%v calls=%d", err, changeOwnerCalls)
	}
	commQualified = true
	if err := transferGroupOwner(t.Context(), client, "800", "200", "10"); err != nil || changeOwnerCalls != 1 || changeOwnerTarget != "200" {
		t.Fatalf("qualified community transfer failed: err=%v calls=%d target=%q", err, changeOwnerCalls, changeOwnerTarget)
	}

	// 4. Role change mid-operation: caller is no longer owner (creator became 200).
	creator = "200"
	admins = []string{"100"}
	if err := transferGroupOwner(t.Context(), client, "800", "300", "10"); !errors.Is(err, errGroupOwnerRequired) || changeOwnerCalls != 1 {
		t.Fatalf("non-owner transfer must be denied: err=%v calls=%d", err, changeOwnerCalls)
	}
	if err := memberWrite(t.Context(), client, "800", "300", "promote"); !errors.Is(err, errGroupOwnerRequired) {
		t.Fatalf("deputy must not promote via memberWrite: %v", err)
	}

	// 5. Verify Zalo PC candidate sort order: deputies first, then members alphabetically.
	sorted := sortOwnerTransferCandidates(&model.GroupInfo{CreatorID: "100", AdminIDs: []model.ID{"201", "200"}}, "100", []personChoice{
		{id: "100", name: "Chủ"},
		{id: "301", name: "An"},
		{id: "201", name: "Dũng"},
		{id: "200", name: "Bình"},
		{id: "302", name: "Cường"},
	})
	if len(sorted) != 4 || sorted[0].id != "200" || sorted[1].id != "201" || sorted[2].id != "301" || sorted[3].id != "302" {
		t.Fatalf("transfer candidate sort order mismatch: %+v", sorted)
	}
}

func TestCommunityInviteLinkLifecycleAndUpgrade(t *testing.T) {
	testSocialState(t)

	// 1. Invite link validation (unified canonical Zalo group invite normalizer).
	for _, ok := range []string{
		"https://zalo.me/g/abc123",
		"http://zalo.me/g/abc123",
		"https://zaloapp.com/g/xyz789",
		"http://zaloapp.com/g/xyz789",
		"https://chat.zalo.me/g/chat123",
		"zalo://zalo.me/g/deep123",
		"zalo://zaloapp.com/g/deep456",
	} {
		if _, err := validateGroupInviteLink(ok); err != nil {
			t.Fatalf("valid link rejected %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "https://evil.example/g/abc", "https://user@zalo.me/g/abc", "https://zalo.me/g/", "https://zalo.me/u/123", "javascript:alert(1)"} {
		if _, err := validateGroupInviteLink(bad); !errors.Is(err, errInvalidInviteLink) {
			t.Fatalf("invalid link accepted %q: %v", bad, err)
		}
	}

	// Expiration & enabled status detection.
	nowMS := time.Now().UnixMilli()
	if active, expired := linkIsActive(&model.GroupLink{Link: "https://zalo.me/g/ok", Enabled: 1, ExpirationDate: nowMS + 60000}, nowMS); !active || expired {
		t.Fatalf("active link misclassified")
	}
	if active, expired := linkIsActive(&model.GroupLink{Link: "https://zalo.me/g/old", Enabled: 1, ExpirationDate: nowMS - 60000}, nowMS); active || !expired {
		t.Fatalf("expired link misclassified")
	}
	if active, expired := linkIsActive(&model.GroupLink{Link: "https://zalo.me/g/off", Enabled: 0}, nowMS); active || expired {
		t.Fatalf("disabled link misclassified")
	}

	// 2. Link lifecycle & Community quota/upgrade over mock transport.
	creator := "100"
	admins := []string{"200"}
	groupType := groupTypeNormal
	quota, used := 3, 1
	needKYC := false
	upgradeErrCode := 0
	var resetCalls, disableCalls, upgradeCalls int
	linkSeq := 0

	client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			ab, _ := json.Marshal(admins)
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"900","name":"Nhóm Link & Cộng Đồng","type":%d,"creatorId":"%s","adminIds":%s,"memberIds":["100","200","300"],"totalMember":85,"maxMember":100}}`, groupType, creator, string(ab))
		case "/api/group/link/new":
			resetCalls++
			linkSeq++
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"link":"https://zalo.me/g/new%d","enabled":1,"expiration_date":%d}}`, linkSeq, nowMS+86400000)
		case "/api/group/link/disable":
			disableCalls++
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/link/ginfo":
			if req.Params["link"] == "https://zalo.me/g/appr" {
				return 200, `{"error_code":0,"data":{"groupId":"901","name":"Nhóm Có Duyệt","totalMember":25,"setting":{"joinAppr":1}}}`
			}
			return 200, `{"error_code":0,"data":{"groupId":"902","name":"Nhóm Mở","totalMember":12,"setting":{"joinAppr":0}}}`
		case "/api/group/link/join":
			if req.Params["link"] == "https://zalo.me/g/appr" {
				return 200, `{"error_code":0,"data":{"groupId":"901","pending":true}}`
			}
			return 200, `{"error_code":0,"data":{"groupId":"902","name":"Nhóm Mở"}}`
		case "/api/group/quota/community":
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"canUpgr":true,"quota":%d,"used":%d,"needKyc":%v,"maxMember":1000}}`, quota, used, needKYC)
		case "/api/social/profile/verification/status":
			return 200, `{"error_code":0,"data":{"status":1}}`
		case "/api/group/upgrade/community":
			upgradeCalls++
			if upgradeErrCode != 0 {
				return 200, fmt.Sprintf(`{"error_code":%d,"error_message":"cannot upgrade"}`, upgradeErrCode)
			}
			groupType = groupTypeCommunity
			return 200, `{"error_code":0,"data":{"type":2}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	// Link create/enable -> reset -> disable lifecycle.
	l1, err := toggleGroupLink(t.Context(), client, "900", true)
	if err != nil || l1.Link != "https://zalo.me/g/new1" || resetCalls != 1 {
		t.Fatalf("enable link failed: %+v err=%v", l1, err)
	}
	l2, err := resetGroupLinkChecked(t.Context(), client, "900")
	if err != nil || l2.Link != "https://zalo.me/g/new2" || resetCalls != 2 {
		t.Fatalf("reset link failed: %+v err=%v", l2, err)
	}
	off, err := toggleGroupLink(t.Context(), client, "900", false)
	if err != nil || off.Enabled != 0 || disableCalls != 1 {
		t.Fatalf("disable link failed: %+v err=%v", off, err)
	}

	// Join by link: direct join vs pending approval distinction.
	prevOpen, err := previewGroupByLink(t.Context(), client, "https://zalo.me/g/open")
	if err != nil || prevOpen.Name != "Nhóm Mở" {
		t.Fatalf("preview open group failed: %+v err=%v", prevOpen, err)
	}
	joinedOpen, err := joinGroupByLinkChecked(t.Context(), client, "https://zalo.me/g/open", prevOpen)
	if err != nil || joinedOpen.PendingApproval || joinedOpen.GroupID != "902" {
		t.Fatalf("direct join mismatch: %+v err=%v", joinedOpen, err)
	}
	prevAppr, err := previewGroupByLink(t.Context(), client, "https://zalo.me/g/appr")
	if err != nil {
		t.Fatal(err)
	}
	joinedAppr, err := joinGroupByLinkChecked(t.Context(), client, "https://zalo.me/g/appr", prevAppr)
	if err != nil || !joinedAppr.PendingApproval {
		t.Fatalf("approval-required join must report PendingApproval=true: %+v err=%v", joinedAppr, err)
	}

	// Non-admin denied toggling/resetting link & upgrading community.
	creator = "999"
	admins = []string{"200"}
	if _, err := toggleGroupLink(t.Context(), client, "900", true); !errors.Is(err, errGroupAdminRequired) || resetCalls != 2 {
		t.Fatalf("non-admin link toggle must fail: err=%v calls=%d", err, resetCalls)
	}
	if _, err := upgradeGroupToCommunity(t.Context(), client, "900"); !errors.Is(err, errGroupOwnerRequired) || upgradeCalls != 0 {
		t.Fatalf("non-owner community upgrade must fail: err=%v calls=%d", err, upgradeCalls)
	}

	// Owner quota exhausted -> blocked BEFORE calling UpgradeCommunity.
	creator = "100"
	quota, used = 1, 1
	if _, err := upgradeGroupToCommunity(t.Context(), client, "900"); !errors.Is(err, errCommunityQuotaExhausted) || upgradeCalls != 0 {
		t.Fatalf("quota exhausted must block upgrade: err=%v calls=%d", err, upgradeCalls)
	}

	// Owner KYC needed -> blocked BEFORE calling UpgradeCommunity.
	quota, used, needKYC = 3, 1, true
	if _, err := upgradeGroupToCommunity(t.Context(), client, "900"); !errors.Is(err, errCommunityUpgradeBlocked) || upgradeCalls != 0 {
		t.Fatalf("needKYC must block upgrade: err=%v calls=%d", err, upgradeCalls)
	}

	// Server error 33333 (bot in group) maps to exact Zalo PC Vietnamese message.
	needKYC = false
	upgradeErrCode = 33333
	if _, err := upgradeGroupToCommunity(t.Context(), client, "900"); err == nil || !strings.Contains(groupErrorMessage(err), "bot") {
		t.Fatalf("expected bot-block message for 33333, got err=%v msg=%q", err, groupErrorMessage(err))
	}

	// Eligible owner upgrade succeeds, then repeated upgrade returns errCommunityAlready.
	upgradeErrCode = 0
	if _, err := upgradeGroupToCommunity(t.Context(), client, "900"); err != nil {
		t.Fatalf("community upgrade failed: %v", err)
	}
	if _, err := upgradeGroupToCommunity(t.Context(), client, "900"); !errors.Is(err, errCommunityAlready) {
		t.Fatalf("already-community upgrade must fail with errCommunityAlready, got %v", err)
	}
}

func TestGroupAdminSilentLeaveAndDisbandValidation(t *testing.T) {
	testSocialState(t)

	// 1. Exact group name matching rules for disband.
	if !validateDisbandName("Nhóm Dự Án 2026", "Nhóm Dự Án 2026") {
		t.Fatal("exact match failed")
	}
	for _, bad := range []string{"", "nhóm dự án 2026", "Nhom Du An 2026", "Nhóm Dự Án 2026 ", " Nhóm Dự Án 2026", "Nhóm Dự Án"} {
		if validateDisbandName(bad, "Nhóm Dự Án 2026") {
			t.Fatalf("disband accepted non-exact name %q", bad)
		}
	}

	// 2. Mock server tests for silent leave, owner-must-transfer guard, and disband validation.
	creator := "100"
	groupName := "Nhóm Dự Án 2026"
	admins := []string{"200"}
	members := []string{"100", "200", "300"}
	var leaveSilents []float64
	var disperseCalls int

	client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			ab, _ := json.Marshal(admins)
			mb, _ := json.Marshal(members)
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"950","name":%q,"creatorId":"%s","adminIds":%s,"memberIds":%s,"totalMember":%d}}`, groupName, creator, string(ab), string(mb), len(members))
		case "/api/group/leave":
			leaveSilents = append(leaveSilents, req.Params["silent"].(float64))
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/disperse":
			disperseCalls++
			return 200, `{"error_code":0,"data":{}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	// Owner cannot leave directly while other members remain.
	if err := leaveGroupChecked(t.Context(), client, "950", true); !errors.Is(err, errOwnerMustTransfer) || len(leaveSilents) != 0 {
		t.Fatalf("owner with remaining members must transfer first: err=%v calls=%v", err, leaveSilents)
	}

	// Owner CAN leave if sole remaining member (silent=1).
	admins = []string{}
	members = []string{"100"}
	if err := leaveGroupChecked(t.Context(), client, "950", true); err != nil || len(leaveSilents) != 1 || leaveSilents[0] != 1 {
		t.Fatalf("sole owner silent leave failed: err=%v silents=%v", err, leaveSilents)
	}

	// Ordinary member / deputy can leave normally (silent=0) or silently (silent=1).
	creator = "200"
	admins = []string{"100"}
	members = []string{"200", "100", "300"}
	if err := leaveGroupChecked(t.Context(), client, "950", false); err != nil || len(leaveSilents) != 2 || leaveSilents[1] != 0 {
		t.Fatalf("normal leave failed: err=%v silents=%v", err, leaveSilents)
	}
	if err := leaveGroupChecked(t.Context(), client, "950", true); err != nil || len(leaveSilents) != 3 || leaveSilents[2] != 1 {
		t.Fatalf("silent leave failed: err=%v silents=%v", err, leaveSilents)
	}

	// Disband validation:
	// - Non-owner denied even with exact name (0 Disperse calls).
	if err := disbandGroupChecked(t.Context(), client, "950", groupName, groupName); !errors.Is(err, errGroupOwnerRequired) || disperseCalls != 0 {
		t.Fatalf("non-owner disband must fail: err=%v calls=%d", err, disperseCalls)
	}

	// - Owner with mismatched name denied before GetInfo/Disperse.
	creator = "100"
	if err := disbandGroupChecked(t.Context(), client, "950", "nhóm dự án 2026", groupName); !errors.Is(err, errDisbandNameMismatch) || disperseCalls != 0 {
		t.Fatalf("mismatched case disband must fail: err=%v calls=%d", err, disperseCalls)
	}

	// - Group renamed on server mid-operation -> errGroupNameChanged (0 Disperse calls).
	groupName = "Nhóm Đã Đổi Tên"
	if err := disbandGroupChecked(t.Context(), client, "950", "Nhóm Dự Án 2026", "Nhóm Dự Án 2026"); !errors.Is(err, errGroupNameChanged) || disperseCalls != 0 {
		t.Fatalf("drifted group name must abort disband: err=%v calls=%d", err, disperseCalls)
	}

	// - Owner with exact live name succeeds!
	groupName = "Nhóm Dự Án 2026"
	if err := disbandGroupChecked(t.Context(), client, "950", groupName, groupName); err != nil || disperseCalls != 1 {
		t.Fatalf("exact owner disband failed: err=%v calls=%d", err, disperseCalls)
	}

	// UI test for disbandGroup: wrong input keeps sheet open with status; exact input prompts confirm & marks left.
	store := inbox.NewPrivate()
	defer store.Close()
	live = true
	store.Describe("950", groupName, 3)
	store.Describe("951", "Nhóm Khác", 2)
	installGroups(store, 2)
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, drafts: map[model.ID]string{}, pins: map[model.ID]bool{}, hidden: knownHiddenState()}

	disbandGroup(0, "950", groupName)
	sheet.input = "Nhóm Dự Án 2026 " // trailing space must NOT pass exact match!
	sheet.commit()
	if modalTitle != "" || sheet.status == "" {
		t.Fatalf("disband UI accepted whitespace-drifted name: modal=%q status=%q", modalTitle, sheet.status)
	}
	sheet.input = groupName
	sheet.commit()
	if modalTitle != "Giải tán nhóm" || modalAction == nil {
		t.Fatalf("disband UI did not open confirmation for exact name")
	}
	acceptSocial(t)
	waitSheetDone(t, wg)
	if !store.Left("950") || disperseCalls != 2 {
		t.Fatalf("disband UI did not mark group left after ACK: left=%v calls=%d", store.Left("950"), disperseCalls)
	}
}

func TestGroupAdminUpstreamZaloPCRules(t *testing.T) {
	testSocialState(t)

	// 1. Group name length <= 50 runes & forbidden chars `|~|!|@|#|%|*|^|$.
	long51 := strings.Repeat("á", 51)
	if err := validateGroupName(long51); !errors.Is(err, errGroupNameTooLong) {
		t.Fatalf("expected errGroupNameTooLong for 51 runes, got %v", err)
	}
	if err := validateGroupName(strings.Repeat("á", 50)); err != nil {
		t.Fatalf("50 runes should be valid, got %v", err)
	}
	for _, ch := range []string{"`", "|", "!", "@", "#", "%", "*", "^", "$"} {
		if err := validateGroupName("Nhóm " + ch + " test"); !errors.Is(err, errGroupNameForbiddenChar) {
			t.Fatalf("forbidden char %q should be rejected, got %v", ch, err)
		}
	}
	auto := buildDefaultGroupName([]personChoice{{id: "1", name: "An@!"}, {id: "2", name: strings.Repeat("Bình ", 15)}})
	if strings.ContainsAny(auto, forbiddenGroupNameChars) || len([]rune(auto)) > maxGroupNameRunes {
		t.Fatalf("buildDefaultGroupName violated rules: %q", auto)
	}

	// 2. Community detection: type == 2 OR totalMember > 100; @All forbidden on Community or > 99 members.
	normal99 := &model.GroupInfo{GroupID: "1", Type: 1, TotalMember: 99}
	normal100 := &model.GroupInfo{GroupID: "2", Type: 1, TotalMember: 100}
	large101 := &model.GroupInfo{GroupID: "3", Type: 1, TotalMember: 101}
	comm50 := &model.GroupInfo{GroupID: "4", Type: 2, TotalMember: 50}
	if isCommunityGroup(normal99) || isCommunityGroup(normal100) || !isCommunityGroup(large101) || !isCommunityGroup(comm50) {
		t.Fatalf("isCommunityGroup mismatch")
	}
	if !canMentionAllInGroup(normal99) || canMentionAllInGroup(normal100) || canMentionAllInGroup(large101) || canMentionAllInGroup(comm50) {
		t.Fatalf("canMentionAllInGroup mismatch")
	}

	// 3. Auto silent leave for community, >100 members, or lockViewMember=1.
	var leaveSilents []float64
	curGroupType := 1
	curLockView := 0
	curE2EE := false
	curTotal := 10
	curBot := true
	client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			botJSON := `{"id":"400","dName":"ZaloBot","type":8}`
			if !curBot {
				botJSON = `{"id":"400","dName":"Thành Viên","type":0}`
			}
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"960","name":"Nhóm Quy Tắc","type":%d,"isE2EE":%v,"creatorId":"100","adminIds":["200"],"memberIds":["100","200","300","400"],"currentMems":[%s],"totalMember":%d,"setting":{"lockViewMember":%d,"enableMsgHistory":0}}}`,
				curGroupType, curE2EE, botJSON, curTotal, curLockView)
		case "/api/group/leave":
			leaveSilents = append(leaveSilents, req.Params["silent"].(float64))
			return 200, `{"error_code":0,"data":{}}`
		case "/api/group/setting/update":
			return 200, `{"error_code":0,"data":{}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	// LockViewMember blocked on normal group, allowed on community.
	if _, err := updateGroupSettingChecked(t.Context(), client, "960", model.GroupSetting{}, model.GroupSetting{LockViewMember: 1}); !errors.Is(err, errLockViewMemberCommunityOnly) {
		t.Fatalf("lockViewMember must be rejected on normal group, got %v", err)
	}
	curGroupType = 2
	if _, err := updateGroupSettingChecked(t.Context(), client, "960", model.GroupSetting{}, model.GroupSetting{LockViewMember: 1}); err != nil {
		t.Fatalf("lockViewMember must be allowed on community, got %v", err)
	}

	// EnableMsgHistory blocked on E2EE group.
	curGroupType = 1
	curE2EE = true
	if _, err := updateGroupSettingChecked(t.Context(), client, "960", model.GroupSetting{}, model.GroupSetting{EnableMsgHistory: 1}); !errors.Is(err, errE2EEHistoryUnsupported) {
		t.Fatalf("enableMsgHistory must be rejected on E2EE group, got %v", err)
	}
	curE2EE = false

	// Bot member (type: 8) cannot be appointed deputy, receive leadership, or allow community upgrade.
	if err := addDeputyChecked(t.Context(), client, "960", "400"); !errors.Is(err, errBotTargetForbidden) {
		t.Fatalf("bot deputy appointment must fail with errBotTargetForbidden, got %v", err)
	}
	if err := transferGroupOwner(t.Context(), client, "960", "400", ""); !errors.Is(err, errBotTargetForbidden) {
		t.Fatalf("bot owner transfer must fail with errBotTargetForbidden, got %v", err)
	}
	if _, err := upgradeGroupToCommunity(t.Context(), client, "960"); !errors.Is(err, errCommunityHasBot) {
		t.Fatalf("group with bot must fail community upgrade with errCommunityHasBot, got %v", err)
	}

	// Auto silent leave forces silent=1 even when caller passes silent=false for community / lockViewMember=1.
	memberClient, _, _ := newGroupAdminMockClient(t, "300", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"960","name":"Nhóm Quy Tắc","type":%d,"creatorId":"100","adminIds":["200"],"memberIds":["100","200","300"],"totalMember":%d,"setting":{"lockViewMember":%d}}}`, curGroupType, curTotal, curLockView)
		case "/api/group/leave":
			leaveSilents = append(leaveSilents, req.Params["silent"].(float64))
			return 200, `{"error_code":0,"data":{}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})
	curGroupType = 2
	curLockView = 0
	curTotal = 50
	if err := leaveGroupChecked(t.Context(), memberClient, "960", false); err != nil || len(leaveSilents) != 1 || leaveSilents[0] != 1 {
		t.Fatalf("community should force silent=1: err=%v silents=%v", err, leaveSilents)
	}
	curGroupType = 1
	curLockView = 1
	curTotal = 10
	if err := leaveGroupChecked(t.Context(), memberClient, "960", false); err != nil || len(leaveSilents) != 2 || leaveSilents[1] != 1 {
		t.Fatalf("lockViewMember=1 should force silent=1: err=%v silents=%v", err, leaveSilents)
	}
}

func TestGroupAdminSheetFlowsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)

	nowMS := time.Now().UnixMilli()
	client, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
		switch req.Path {
		case "/api/group/getgi/v2":
			return 200, `{"error_code":0,"data":{"groupId":"500","name":"Nhóm SDL","type":1,"creatorId":"100","adminIds":["200"],"memberIds":["100","200","300"],"currentMems":[{"id":"100","dName":"Trưởng"},{"id":"200","dName":"Phó"},{"id":"300","dName":"Thành Viên"}],"totalMember":3,"maxMember":100,"setting":{"joinAppr":1,"signAdminMsg":1,"lockSendMsg":0}}}`
		case "/api/group/link/detail":
			return 200, fmt.Sprintf(`{"error_code":0,"data":{"link":"https://zalo.me/g/sdltest","enabled":1,"expiration_date":%d}}`, nowMS+86400000)
		case "/api/group/quota/community":
			return 200, `{"error_code":0,"data":{"canUpgr":true,"quota":3,"used":1,"maxMember":1000}}`
		case "/api/social/profile/verification/status":
			return 200, `{"error_code":0,"data":{"status":1}}`
		case "/api/group/pending-mems/list":
			return 200, `{"error_code":0,"data":{"users":[{"uid":"401","dpn":"Chờ Duyệt"}]}}`
		case "/api/group/blockedmems/list":
			return 200, `{"error_code":0,"data":{"blocked_members":[{"uid":"501","dName":"Bị Chặn"}],"has_more":false,"total":1}}`
		case "/api/conv/blocksharing/getConvers":
			return 200, `{"error_code":0,"data":{"convers":[{"threadId":"500","isGroup":1,"isEnabled":0}]}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	store := inbox.NewPrivate()
	defer store.Close()
	live = true
	store.Describe("500", "Nhóm SDL", 3)
	store.DescribeFriend("301", "Bạn Mới", "")
	installGroups(store, 2)
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: client, wg: wg, drafts: map[model.ID]string{}, pins: map[model.ID]bool{}, hidden: knownHiddenState()}

	W, H = 960, 640
	initSDL(true)
	defer shutdown()

	for _, open := range []struct {
		name string
		fn   func()
	}{
		{"options", func() { groupOptions(0) }},
		{"roster", func() { manageRoster(0) }},
		{"settings", func() { groupSettings(0) }},
		{"ownerAdmin", func() { ownerAdminPanel(0) }},
		{"inviteLink", func() { inviteLink(0) }},
		{"community", func() { communityUpgrade(0) }},
		{"pending", func() { reviewMembers(0, false) }},
		{"blocked", func() { reviewMembers(0, true) }},
	} {
		open.fn()
		waitSheetDone(t, wg)
		if sheet == nil || len(sheet.rows) == 0 {
			t.Fatalf("sheet %s rendered empty", open.name)
		}
		scene()
		dismissSheet()
	}
}
