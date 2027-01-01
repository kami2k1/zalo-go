package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func TestDirectory(t *testing.T) {
	for _, tt := range []struct {
		raw  string
		ok   bool
		n    int
		name string
	}{
		{`{"data":{"gridVerMap":{"g42":0,"43":"1"}}}`, true, 2, ""},
		{`{"gridInfoMap":{"42":{"name":"Nhóm A","totalMember":6}}}`, true, 1, "Nhóm A"},
		{`{"groupList":[{"groupId":42,"name":"Nhóm B"}]}`, true, 1, "Nhóm B"},
		{`{"gridVerMap":{"g42":0,"u99":1}}`, true, 1, ""},
		{`{"gridVerMap":{}}`, true, 0, ""},
		{`{"error":true}`, false, 0, ""},
	} {
		got, ok := directory(json.RawMessage(tt.raw))
		if ok != tt.ok || len(got) != tt.n || got["42"].Name != tt.name {
			t.Errorf("directory(%s): ok=%v, n=%d", tt.raw, ok, len(got))
		}
	}
}

func TestIncomingViaCore(t *testing.T) {
	for _, hot := range []bool{false, true} {
		c, err := zalo.NewClient(zalo.Config{HandlerWorkers: 1})
		if err != nil {
			t.Fatal(err)
		}
		s := inbox.NewPrivate()
		ids := s.Seed(2000)
		s.Select(0)
		off := s.Bind(c)
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		err = pump(ctx, c, s, ids, workload{groups: 2000, messages: 100000, hot: hot}, true)
		cancel()
		off()
		c.Close()
		c.Handle.Wait()
		if err != nil {
			t.Fatal(err)
		}
		page, _, err := s.Page(0, -1, inbox.MaxPage)
		if err != nil || len(page) == 0 {
			t.Fatal("missing latest messages", err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLiveView(t *testing.T) {
	oldPeople, oldGroups, oldLive, oldSelected, oldInfo := people, groups, live, selected, infoOpen
	defer func() {
		people, groups, live, selected, infoOpen = oldPeople, oldGroups, oldLive, oldSelected, oldInfo
		query = ""
		focus = ""
		draft = ""
		unread = false
	}()
	live = true
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 1)
	if len(people) != 0 {
		t.Fatal("demo contacts visible while loading")
	}
	s.Describe("42", "", 0)
	groups.refresh()
	s.Describe("g42", "Kiểm tra tải tên", 27)
	groups.refresh()
	if len(people) != 1 || people[0].name != "Kiểm tra tải tên" || people[0].count != 27 {
		t.Fatal("metadata not updated")
	}
	query = "TẢI"
	if len(visibleRows()) != 1 {
		t.Fatal("missing after search")
	}
	choose(0)
	click(W-120, H-30, false)
	if focus == "draft" || panel() {
		t.Fatal("mock composer or gallery active")
	}
	draft = "local test"
	submit()
	if sent[0] != "" {
		t.Fatal("message created in read-only mode")
	}
	for _, label := range []string{"Đã tải danh sách nhóm", "Chưa tải được danh sách nhóm", "Một số tên nhóm chưa tải được", "Đang tải danh sách nhóm…"} {
		if width(label, 14, 0) > 400 {
			t.Fatal("status overflow")
		}
		t.Logf("status %s width=%d", label, width(label, 14, 0))
	}
}

func TestReadOnlyPixels(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldPeople, oldGroups, oldLive, oldSelected, oldInfo := people, groups, live, selected, infoOpen
	defer func() { people, groups, live, selected, infoOpen = oldPeople, oldGroups, oldLive, oldSelected, oldInfo }()
	initSDL(true)
	defer shutdown()
	live = true
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 1)
	groups.status = "Đang tải danh sách nhóm…"
	scene()
	s.Describe("g42", strings.Repeat("Nhóm thử ", 10), 75)
	groups.refresh()
	groups.status = "Đã tải danh sách nhóm"
	scene()
	r := rr((navEnd+W)/2-220, H-52, 440, 24)
	pixels := make([]byte, 440*24*4)
	check(api.RenderReadPixels(renderer, &r, rgba32, &pixels[0], 440*4))
	first, last, ink := 440, -1, 0
	for i := 0; i < len(pixels); i += 4 {
		if pixels[i] != 255 || pixels[i+1] != 255 || pixels[i+2] != 255 {
			first = min(first, i/4%440)
			last = max(last, i/4%440)
			ink++
		}
	}
	if ink == 0 || first == 0 || last == 439 {
		t.Fatal("status missing or clipped")
	}
	t.Logf("loaded status width=%d ink=%d", last-first+1, ink)
	api.RenderPresent(renderer)
}

// --- Contacts, Friends/Strangers, Lookup, Requests, Block, Best Friends, Mutual Groups & Alias Tests ---

func newContactsMockClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	sess := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     "777",
		Send2MeID:  "888888",
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"friend":  "https://friend.mock.invalid",
			"profile": "https://profile.mock.invalid",
			"alias":   "https://alias.mock.invalid",
			"group":   "https://group.mock.invalid",
		},
	}
	buf, err := json.Marshal(sess)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, buf, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func contactsMockJSON(r *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Request:    r,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func resetContactsState(t *testing.T) {
	t.Helper()
	contactAliases.reset()
	contactRelations.reset()
	strangerDirectory.reset()
	t.Cleanup(func() {
		contactAliases.reset()
		contactRelations.reset()
		strangerDirectory.reset()
	})
}

func TestFriendStrangerIsolation(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	var apiCalls atomic.Int32
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		apiCalls.Add(1)
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "Bạn Nam", "https://s120-ava-talk.zadn.vn/22.jpg")
	s.DescribeWithAvatar("u20", "Người Lạ Nhắn Tin", 0, "https://s120-ava-talk.zadn.vn/20.jpg")
	strangerDirectory.record("21", "Thành Viên Nhóm", "https://s120-ava-talk.zadn.vn/21.jpg")
	s.DescribeWithAvatar("u21", "Thành Viên Nhóm", 0, "https://s120-ava-talk.zadn.vn/21.jpg")
	s.DescribeFriend("23", "Bạn Đã Chặn", "")
	contactRelations.setBlocked("23", true)
	s.DescribeFriend("24", "Bạn Ẩn", "")
	s.DescribeFriend("777", "Chính Mình", "")
	s.DescribeFriend("888888", "Cloud của tôi", "")
	s.Describe("42", "Nhóm Chung", 6)
	installGroups(s, 9)

	hidden := knownHiddenState()
	hidden.snapshot.Threads["u24"] = true
	online = &network{hidden: hidden, c: c, ctx: t.Context(), wg: &sync.WaitGroup{}}

	choices := friendPickerChoices(nil)
	if len(choices) != 1 || choices[0].id != "22" || choices[0].name != "Bạn Nam" {
		t.Fatalf("friendPickerChoices leaked non-friends or missed friend: %+v", choices)
	}

	// Opening direct chat with a stranger MUST NOT promote them into a friend.
	if !openDirectChat("25", "Người Lạ Mới", "https://s120-ava-talk.zadn.vn/25.jpg", false) {
		t.Fatal("openDirectChat failed for stranger")
	}
	choices = friendPickerChoices(nil)
	if len(choices) != 1 || choices[0].id != "22" {
		t.Fatalf("openDirectChat promoted stranger into friend picker: %+v", choices)
	}

	// Attempting to add a stranger to close friends MUST be rejected without API calls.
	if err := setCloseFriend(t.Context(), c, s, nil, "20", true); err == nil {
		t.Fatal("expected error adding stranger to close friends")
	}
	if apiCalls.Load() != 0 {
		t.Fatalf("stranger close-friend guard still issued %d API calls", apiCalls.Load())
	}

	// Group create & business-card pickers MUST only contain verified friend "22".
	for _, mode := range []string{"create", "contact"} {
		openSocial(mode, 0)
		if social == nil || len(social.choices) != 1 || social.choices[0].id != "22" {
			t.Fatalf("social picker %q leaked stranger: %+v", mode, social)
		}
		social.close()
	}

	// Uninitialized hidden state must still fail-closed and never leak contacts.
	online.hidden = hiddenState{}
	if got := friendPickerChoices(nil); len(got) != 0 {
		t.Fatalf("uninitialized hidden state should fail-closed, got %+v", got)
	}
}

func TestContactLookupPhoneAndUsername(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	for _, tc := range []struct {
		raw      string
		wantKey  string
		wantUser bool
		wantOK   bool
	}{
		{"0901 234 567", "84901234567", false, true},
		{"+84 901-234-567", "84901234567", false, true},
		{"@nguyenvana", "nguyenvana", true, true},
		{"zalo_dev", "zalo_dev", true, true},
		{"12345", "", false, false},
		{"   ", "", false, false},
		{"@bad user", "", true, false},
	} {
		k, u, ok := normalizeLookupInput(tc.raw)
		if k != tc.wantKey || u != tc.wantUser || ok != tc.wantOK {
			t.Errorf("normalizeLookupInput(%q) = (%q,%v,%v), want (%q,%v,%v)", tc.raw, k, u, ok, tc.wantKey, tc.wantUser, tc.wantOK)
		}
	}

	var sendReqCalls atomic.Int32
	var mode string
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/sendreq":
			sendReqCalls.Add(1)
			return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
		case "/api/friend/profile/get":
			switch mode {
			case "stranger":
				return contactsMockJSON(r, `{"error_code":0,"data":{"uid":"9007199254740995","display_name":"Trần Minh","zalo_name":"Minh Z","avatar":"https://s120-ava-talk.zadn.vn/minh.jpg","is_fr":0}}`), nil
			case "privacy-error":
				return contactsMockJSON(r, `{"error_code":216,"error_message":"not found"}`), nil
			case "rate-limit":
				return contactsMockJSON(r, `{"error_code":312,"error_message":"limit hour"}`), nil
			case "self":
				return contactsMockJSON(r, `{"error_code":0,"data":{"uid":"777","display_name":"Chính Tôi"}}`), nil
			case "blocked":
				return contactsMockJSON(r, `{"error_code":0,"data":{"uid":"888","display_name":"Người Bị Chặn","is_blocked":1}}`), nil
			}
		case "/api/friend/search/by-user-name":
			switch mode {
			case "privacy-restricted":
				return contactsMockJSON(r, `{"error_code":0,"data":{"userId":"555","displayName":"Bảo Mật","isFr":0}}`), nil
			case "already-friend":
				return contactsMockJSON(r, `{"error_code":0,"data":{"userId":"22","displayName":"Nguyễn Văn Nam","isFr":1}}`), nil
			}
		case "/api/friend/reqstatus":
			if mode == "privacy-restricted" {
				return contactsMockJSON(r, `{"error_code":0,"data":{"isFriend":0,"isRequesting":0,"isRequested":0,"addFriendPrivacy":1}}`), nil
			}
			if mode == "already-friend" {
				return contactsMockJSON(r, `{"error_code":0,"data":{"isFriend":1,"isRequesting":0,"isRequested":0,"addFriendPrivacy":0}}`), nil
			}
			return contactsMockJSON(r, `{"error_code":0,"data":{"isFriend":0,"isRequesting":0,"isRequested":0,"addFriendPrivacy":0}}`), nil
		}
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 4)
	online = &network{hidden: knownHiddenState(), c: c, ctx: t.Context(), wg: &sync.WaitGroup{}}

	// 1. Phone lookup finds stranger with >2^53 ID, never auto-sends request, allows opening direct chat as stranger.
	mode = "stranger"
	res, err := lookupContact(t.Context(), c, "0901 234 567")
	if err != nil {
		t.Fatalf("stranger phone lookup failed: %v", err)
	}
	if res.Profile == nil || res.Profile.UID != "9007199254740995" || res.DisplayName != "Trần Minh" || res.Status.IsFriend {
		t.Fatalf("unexpected lookup result: %+v", res)
	}
	if sendReqCalls.Load() != 0 {
		t.Fatal("lookup auto-sent friend request")
	}
	showLookupResult(res, nil)
	if sheet == nil {
		t.Fatal("lookup result sheet missing")
	}
	hasChat, hasAdd := false, false
	for _, r := range sheet.rows {
		if r.title == "Nhắn tin" {
			hasChat = true
			r.pick()
		}
		if r.title == "Kết bạn" {
			hasAdd = true
		}
	}
	if !hasChat || !hasAdd {
		t.Fatalf("stranger lookup actions incomplete: chat=%v add=%v", hasChat, hasAdd)
	}
	if sendReqCalls.Load() != 0 {
		t.Fatal("opening direct chat auto-sent friend request")
	}
	if len(friendPickerChoices(nil)) != 0 {
		t.Fatal("opening direct chat from lookup promoted stranger to friend")
	}

	// 2. Privacy-restricted user: allows direct chat, hides add-friend button, reports privacy status.
	mode = "privacy-restricted"
	res, err = lookupContact(t.Context(), c, "@baomat")
	if err != nil || !res.PrivacyRestricted || !strings.Contains(res.Message, "chặn nhận lời mời") {
		t.Fatalf("expected privacy-restricted lookup, got %+v err=%v", res, err)
	}
	showLookupResult(res, nil)
	for _, r := range sheet.rows {
		if r.title == "Kết bạn" {
			t.Fatal("add-friend button shown for privacy-restricted user")
		}
	}

	// 3. Privacy/unregistered & rate-limit API error mapping.
	mode = "privacy-error"
	res, err = lookupContact(t.Context(), c, "0909999999")
	if err == nil || !strings.Contains(res.Message, "không cho phép tìm kiếm") {
		t.Fatalf("expected privacy error message, got %+v err=%v", res, err)
	}
	mode = "rate-limit"
	res, err = lookupContact(t.Context(), c, "0909999999")
	if err == nil || !strings.Contains(res.Message, "giới hạn tìm kiếm trong giờ") {
		t.Fatalf("expected hourly limit error message, got %+v err=%v", res, err)
	}

	// 4. Self and blocked detection.
	mode = "self"
	res, err = lookupContact(t.Context(), c, "0901111111")
	if err != nil || !res.IsSelf {
		t.Fatalf("expected IsSelf, got %+v err=%v", res, err)
	}
	mode = "blocked"
	res, err = lookupContact(t.Context(), c, "0902222222")
	if err != nil || !res.IsBlocked {
		t.Fatalf("expected IsBlocked, got %+v err=%v", res, err)
	}
}

func TestFriendRequestsAndSuggestions(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	var acceptCalls, rejectCalls, undoCalls, removeV2Calls, removeV1Calls, readReqCalls, readTabCalls atomic.Int32
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/recommendsv2/list":
			return contactsMockJSON(r, `{"error_code":0,"data":{"recommItems":[
				{"recommItemType":1,"dataInfo":{"userId":"101","displayName":"An Incoming","recommType":2,"recommTime":1700000000,"recommInfo":{"message":"Chào bạn nhé","source":10}}},
				{"recommItemType":1,"dataInfo":{"userId":"102","displayName":"Bình Hết Hạn","recommType":2,"recommTime":-1}},
				{"recommItemType":1,"dataInfo":{"userId":"103","displayName":"Chi Gợi Ý","recommType":1,"recommSrc":20,"recommInfo":{"sourceName":"Có thể bạn quen"}}},
				{"recommItemType":2,"dataInfo":{"userId":"104","displayName":"Non-Friend-Item","recommType":1}},
				{"recommItemType":1,"dataInfo":{"userId":"777","displayName":"Self","recommType":1}}
			]}}`), nil
		case "/api/friend/requested/list":
			return contactsMockJSON(r, `{"error_code":0,"data":{"201":{"userId":"201","displayName":"Dũng Đã Gửi","fReqInfo":{"message":"Kết bạn nha","time":1700000100}}}}`), nil
		case "/api/friend/recommendsv2/read-requests":
			readReqCalls.Add(1)
		case "/api/friend/read-contact-tab":
			readTabCalls.Add(1)
		case "/api/friend/accept":
			acceptCalls.Add(1)
		case "/api/friend/reject":
			rejectCalls.Add(1)
		case "/api/friend/undo":
			undoCalls.Add(1)
		case "/api/friend/recommendsv2/remove":
			removeV2Calls.Add(1)
			return contactsMockJSON(r, `{"error_code":112,"error_message":"v2 unsupported"}`), nil
		case "/api/friend/recommends/remove":
			removeV1Calls.Add(1)
		}
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 4)
	online = &network{
		hidden:         knownHiddenState(),
		c:              c,
		ctx:            t.Context(),
		wg:             &sync.WaitGroup{},
		friendRequests: map[model.ID]string{"101": "Chào bạn nhé", "102": ""},
	}

	incoming, sentList, suggestions, err := fetchFriendCenterLists(t.Context(), c, true)
	if err != nil {
		t.Fatalf("fetchFriendCenterLists failed: %v", err)
	}
	if len(incoming) != 2 || incoming[0].UID != "101" || incoming[0].Message != "Chào bạn nhé" || !incoming[1].Expired {
		t.Fatalf("unexpected incoming list: %+v", incoming)
	}
	if len(sentList) != 1 || sentList[0].UID != "201" || sentList[0].Message != "Kết bạn nha" || sentList[0].TimeMS != 1700000100000 {
		t.Fatalf("unexpected sent list: %+v", sentList)
	}
	if len(suggestions) != 1 || suggestions[0].UID != "103" {
		t.Fatalf("unexpected suggestions list: %+v", suggestions)
	}
	if readReqCalls.Load() != 1 || readTabCalls.Load() != 1 {
		t.Fatalf("expected ReadRequests and ReadContactTab calls, got %d/%d", readReqCalls.Load(), readTabCalls.Load())
	}

	// Accept promotes 101 to Friend and clears pending request.
	if err := acceptFriendRequest(t.Context(), c, s, "101", "An Incoming", ""); err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	groups.refresh()
	if acceptCalls.Load() != 1 || !isVerifiedFriendUID(s, "101") {
		t.Fatal("accepted friend not promoted in store")
	}
	if _, stillPending := online.friendRequests["101"]; stillPending {
		t.Fatal("accepted request still pending")
	}

	// Reject does NOT promote 102 to Friend.
	if err := rejectFriendRequest(t.Context(), c, "102"); err != nil {
		t.Fatalf("reject failed: %v", err)
	}
	if rejectCalls.Load() != 1 || isVerifiedFriendUID(s, "102") {
		t.Fatal("rejected user must not become friend")
	}

	// Undo sent request and dismiss suggestion (with V2 -> V1 fallback).
	if err := undoSentFriendRequest(t.Context(), c, "201"); err != nil || undoCalls.Load() != 1 {
		t.Fatalf("undo failed: %v calls=%d", err, undoCalls.Load())
	}
	if err := dismissFriendSuggestion(t.Context(), c, "103"); err != nil || removeV2Calls.Load() != 1 || removeV1Calls.Load() != 1 {
		t.Fatalf("dismiss suggestion fallback failed: %v v2=%d v1=%d", err, removeV2Calls.Load(), removeV1Calls.Load())
	}
}

func TestContactBlockBestFriendsAndOnline(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	dir := t.TempDir()
	arch, err := openArchive(dir, "777")
	if err != nil {
		t.Fatal(err)
	}

	var blockPageCalls, closeCalls, updateCloseCalls, blockCalls, unblockCalls, onlineCalls atomic.Int32
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/blocklistv2":
			n := blockPageCalls.Add(1)
			if n == 1 {
				return contactsMockJSON(r, `{"error_code":0,"data":{"version":42,"has_more":true,"profiles":[{"userId":"501","displayName":"Chặn 1"},{"userId":"502","displayName":"Chặn 2"}]}}`), nil
			}
			return contactsMockJSON(r, `{"error_code":0,"data":{"version":42,"has_more":false,"profiles":[{"userId":"503","displayName":"Chặn 3"}]}}`), nil
		case "/api/friend/block":
			blockCalls.Add(1)
		case "/api/friend/unblock":
			unblockCalls.Add(1)
		case "/api/social/friend/getclosedfriends":
			closeCalls.Add(1)
			// Returns a real friend ("22"), a stranger ("99"), and a blocked user ("501").
			return contactsMockJSON(r, `{"error_code":0,"data":["22","99","501"]}`), nil
		case "/api/friend/closefr/update":
			updateCloseCalls.Add(1)
		case "/api/social/friend/onlines":
			onlineCalls.Add(1)
			return contactsMockJSON(r, `{"error_code":0,"data":{"onlines":[{"userId":"22","status":"online"},{"userId":"501","status":"online"}]}}`), nil
		}
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "Bạn Thân A", "https://s120-ava-talk.zadn.vn/22.jpg")
	s.DescribeFriend("25", "Bạn B", "")
	s.DescribeWithAvatar("u99", "Người Lạ 99", 0, "")
	installGroups(s, 4)

	wg := &sync.WaitGroup{}
	online = &network{hidden: knownHiddenState(), c: c, ctx: t.Context(), wg: wg, archive: arch}

	// 1. Paginated blocklist fetches all pages and persists across restart.
	blocked, err := fetchAllBlockedFriends(t.Context(), c, arch)
	if err != nil || len(blocked) != 3 || blockPageCalls.Load() != 2 {
		t.Fatalf("paginated blocklist failed: len=%d pages=%d err=%v", len(blocked), blockPageCalls.Load(), err)
	}

	// 2. Close friends filters out stranger "99" and blocked "501".
	closeList, err := fetchCloseFriends(t.Context(), c, s, arch)
	if err != nil || len(closeList) != 1 || closeList[0].UID != "22" {
		t.Fatalf("close friends leaked stranger or blocked: %+v err=%v", closeList, err)
	}

	// 3. Add friend "25" to close friends, then block "25" (must remove Friend & CloseFriend!).
	if err := setCloseFriend(t.Context(), c, s, arch, "25", true); err != nil || !contactRelations.isCloseFriend("25") {
		t.Fatalf("setCloseFriend(true) failed: %v", err)
	}
	if err := blockContact(t.Context(), c, s, arch, "25"); err != nil {
		t.Fatalf("blockContact failed: %v", err)
	}
	groups.refresh()
	if !contactRelations.isBlocked("25") || contactRelations.isCloseFriend("25") || isVerifiedFriendUID(s, "25") {
		t.Fatal("blockContact did not clear close-friend and friend flags")
	}

	// 4. Unblock "503" and verify persistence across archive restart.
	if err := unblockContact(t.Context(), c, arch, "503"); err != nil || contactRelations.isBlocked("503") {
		t.Fatalf("unblockContact failed: %v", err)
	}
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	contactRelations.reset()
	arch2, err := openArchive(dir, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	online.archive = arch2
	if err := contactRelations.restore(arch2); err != nil {
		t.Fatal(err)
	}
	if !contactRelations.isBlocked("25") || !contactRelations.isBlocked("501") || contactRelations.isBlocked("503") || !contactRelations.isCloseFriend("22") || contactRelations.isCloseFriend("25") {
		t.Fatalf("persisted relations mismatch: blocked=%v close=%v", contactRelations.blockedIDs(), contactRelations.closeFriendIDs())
	}

	// 5. UI sheet for online friends excludes blocked "501" and loads "22".
	contactDirectory(false)
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("online friends sheet did not resolve")
	}
	if onlineCalls.Load() != 1 || len(sheet.rows) != 2 || sheet.rows[1].title != "Bạn Thân A" {
		t.Fatalf("unexpected online friends rows: %+v", sheet.rows)
	}
	// 6. UI sheet for close friends includes friend-only "Thêm bạn thân" picker.
	contactDirectory(true)
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("close friends sheet did not resolve")
	}
	if blockCalls.Load() != 1 || unblockCalls.Load() != 1 || updateCloseCalls.Load() != 1 || closeCalls.Load() < 2 {
		t.Fatalf("unexpected API call counts: block=%d unblock=%d updClose=%d close=%d", blockCalls.Load(), unblockCalls.Load(), updateCloseCalls.Load(), closeCalls.Load())
	}
}

func TestContactMutualGroupsPaginationAndIDs(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	// Build 25 mutual groups plus an invalid direct user ID "u22" and a hidden group "1002".
	relIDs := []string{"u22", "g1001", "1002"}
	for i := 0; i < 24; i++ {
		relIDs = append(relIDs, fmt.Sprintf("%d", 2000+i))
	}
	relPayload, _ := json.Marshal(map[string]any{
		"error_code": 0,
		"data": map[string]any{
			"groupRelateds": map[string]any{
				"22": relIDs,
			},
		},
	})

	var multiInfoCalls atomic.Int32
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/group/related":
			return contactsMockJSON(r, string(relPayload)), nil
		case "/api/group/getmg-v2":
			multiInfoCalls.Add(1)
			info := map[string]any{}
			for i := 0; i < 24; i++ {
				id := fmt.Sprintf("%d", 2000+i)
				info[id] = map[string]any{"groupId": id, "name": fmt.Sprintf("Nhóm Chung %02d", i+1), "totalMember": 5 + i}
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": map[string]any{"gridInfoMap": info}})
			return contactsMockJSON(r, string(b)), nil
		}
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	// Register a direct user "u1001" AND a real group "1001" to verify zero UID/GroupID confusion.
	s.DescribeFriend("1001", "Người Dùng 1001", "")
	s.Describe("1001", "Nhóm Đúng 1001", 12)
	s.Describe("1002", "Nhóm Ẩn 1002", 4)
	installGroups(s, 4)

	hidden := knownHiddenState()
	hidden.snapshot.Threads["1002"] = true
	online = &network{hidden: hidden, c: c, ctx: t.Context(), wg: &sync.WaitGroup{}}

	all, err := fetchMutualGroups(t.Context(), c, "22")
	if err != nil {
		t.Fatalf("fetchMutualGroups failed: %v", err)
	}
	// 25 valid groups: 1001 + 2000..2023 (u22 rejected, 1002 hidden).
	if len(all) != 25 {
		t.Fatalf("expected 25 mutual groups, got %d", len(all))
	}
	if multiInfoCalls.Load() != 1 {
		t.Fatalf("expected 1 GetMultiInfoV2 hydration batch, got %d", multiInfoCalls.Load())
	}
	found1001 := false
	for _, g := range all {
		if g.GroupID == "22" || g.GroupID == "1002" {
			t.Fatalf("invalid or hidden ID leaked into mutual groups: %+v", g)
		}
		if g.GroupID == "1001" {
			found1001 = true
			if g.Name != "Nhóm Đúng 1001" || g.Slot < 0 || groups.rows[g.Slot].Direct {
				t.Fatalf("UID/GroupID confusion on 1001: %+v", g)
			}
		}
	}
	if !found1001 {
		t.Fatal("missing group 1001 in mutual groups")
	}

	page0, totalPages := paginateMutualGroups(all, 0, mutualGroupsPageSize)
	page1, _ := paginateMutualGroups(all, 1, mutualGroupsPageSize)
	if totalPages != 2 || len(page0) != 20 || len(page1) != 5 {
		t.Fatalf("pagination mismatch: totalPages=%d len0=%d len1=%d", totalPages, len(page0), len(page1))
	}

	// Render page 0 -> click "Trang tiếp" -> page 1 -> click a group opens group thread (not "u...").
	renderMutualGroupsPage("Bạn Nam", all, 0, nil)
	if sheet == nil || len(sheet.rows) != 21 || sheet.rows[20].title != "Trang tiếp" {
		t.Fatalf("expected 20 rows + next-page button, got %d", len(sheet.rows))
	}
	sheet.rows[20].pick()
	if sheet == nil || len(sheet.rows) != 6 || sheet.rows[0].title != "Trang trước" {
		t.Fatalf("expected prev-page button + 5 rows on page 2, got %d", len(sheet.rows))
	}
}

func TestAliasListUpdateRemoveAndPersistence(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	dir := t.TempDir()
	arch, err := openArchive(dir, "777")
	if err != nil {
		t.Fatal(err)
	}

	var listV2Calls, listV1Calls, updateCalls, removeCalls atomic.Int32
	var failMode string
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/alias/list/v2":
			listV2Calls.Add(1)
			if failMode == "sync-error" {
				return contactsMockJSON(r, `{"error_code":112,"error_message":"server busy"}`), nil
			}
			return contactsMockJSON(r, `{"error_code":0,"data":{"updateTime":1700000100,"hasMore":true,"items":[{"userId":"22","alias":"Anh Nam"},{"userId":"999","alias":"Không Có Row"}]}}`), nil
		case "/api/alias/list":
			listV1Calls.Add(1)
			if failMode == "sync-error" {
				return contactsMockJSON(r, `{"error_code":112,"error_message":"server busy"}`), nil
			}
			return contactsMockJSON(r, `{"error_code":0,"data":{"updateTime":1700000100,"hasMore":false,"items":[{"userId":"23","alias":"Chị Hà"}]}}`), nil
		case "/api/alias/update":
			updateCalls.Add(1)
			switch failMode {
			case "stranger-239":
				return contactsMockJSON(r, `{"error_code":239,"error_message":"stranger not supported"}`), nil
			case "full-237":
				return contactsMockJSON(r, `{"error_code":237,"error_message":"alias full"}`), nil
			}
			return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
		case "/api/alias/remove":
			removeCalls.Add(1)
			return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
		case "/api/social/friend/getminiprofiles":
			return contactsMockJSON(r, `{"error_code":0,"data":{"22":{"userId":"22","displayName":"Nguyễn Văn Nam"}}}`), nil
		}
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "Nguyễn Văn Nam", "")
	s.DescribeFriend("23", "Trần Thu Hà", "")
	s.DescribeFriend("24", "Lê Hoàng", "")
	installGroups(s, 4)
	online = &network{hidden: knownHiddenState(), c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, archive: arch}

	// 1. Paginated sync (ListV2 page 1 + List page 2) applies aliases and creates ZERO phantom rows for "999".
	if err := contactAliases.sync(t.Context(), c, s, arch); err != nil {
		t.Fatalf("alias sync failed: %v", err)
	}
	groups.refresh()
	if listV2Calls.Load() != 1 || listV1Calls.Load() != 1 {
		t.Fatalf("expected ListV2+List pagination, got v2=%d v1=%d", listV2Calls.Load(), listV1Calls.Load())
	}
	if len(groups.rows) != 3 {
		t.Fatalf("alias sync created phantom row for unknown UID 999: rows=%d", len(groups.rows))
	}
	if nameOf := func(id model.ID) string {
		for i, r := range groups.rows {
			if r.ID == id {
				return people[i].name
			}
		}
		return ""
	}; nameOf("u22") != "Anh Nam" || nameOf("u23") != "Chị Hà" || nameOf("u24") != "Lê Hoàng" {
		t.Fatalf("alias sync display names wrong: u22=%q u23=%q u24=%q", nameOf("u22"), nameOf("u23"), nameOf("u24"))
	}
	if contactAliases.realName("22") != "Nguyễn Văn Nam" || contactAliases.realName("23") != "Trần Thu Hà" {
		t.Fatalf("real names not preserved before alias apply: 22=%q 23=%q", contactAliases.realName("22"), contactAliases.realName("23"))
	}

	// 2. Sync failure MUST preserve cached aliases (never wipe).
	failMode = "sync-error"
	if err := contactAliases.sync(t.Context(), c, s, arch); err == nil {
		t.Fatal("expected sync error")
	}
	if contactAliases.state() != contactSyncError || contactAliases.get("22") != "Anh Nam" || contactAliases.get("23") != "Chị Hà" {
		t.Fatal("sync error wiped cached aliases")
	}

	// 3. Server error codes map cleanly and do NOT mutate local store.
	failMode = "stranger-239"
	if err := setContactAlias(t.Context(), c, s, arch, "24", "Biệt Danh"); err == nil || !strings.Contains(aliasErrorMessage(err), "người lạ") {
		t.Fatalf("expected 239 stranger error, got %v", err)
	}
	failMode = "full-237"
	if err := setContactAlias(t.Context(), c, s, arch, "24", "Biệt Danh"); err == nil || !strings.Contains(aliasErrorMessage(err), "đã đầy") {
		t.Fatalf("expected 237 full error, got %v", err)
	}
	groups.refresh()
	if contactAliases.get("24") != "" {
		t.Fatal("failed alias update mutated local cache")
	}

	// 4. Successful Update sets alias everywhere & persists across simulated restart.
	failMode = ""
	if err := setContactAlias(t.Context(), c, s, arch, "24", "Hoàng Dev"); err != nil {
		t.Fatalf("setContactAlias failed: %v", err)
	}
	groups.refresh()
	if updateCalls.Load() != 3 || contactAliases.get("24") != "Hoàng Dev" || contactAliases.realName("24") != "Lê Hoàng" {
		t.Fatalf("alias update state wrong: alias=%q real=%q", contactAliases.get("24"), contactAliases.realName("24"))
	}
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}

	// Simulated restart: clear memory, reopen encrypted archive, seed real names, restore aliases.
	contactAliases.reset()
	arch2, err := openArchive(dir, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	s2 := inbox.NewPrivate()
	defer s2.Close()
	s2.DescribeFriend("22", "Nguyễn Văn Nam", "")
	s2.DescribeFriend("23", "Trần Thu Hà", "")
	s2.DescribeFriend("24", "Lê Hoàng", "")
	installGroups(s2, 4)
	if err := contactAliases.restore(arch2, s2); err != nil {
		t.Fatalf("alias restore failed: %v", err)
	}
	groups.refresh()
	findName := func(id model.ID) string {
		for i, r := range groups.rows {
			if r.ID == id {
				return people[i].name
			}
		}
		return ""
	}
	if findName("u22") != "Anh Nam" || findName("u24") != "Hoàng Dev" {
		t.Fatalf("restored aliases missing after restart: u22=%q u24=%q", findName("u22"), findName("u24"))
	}

	// 5. Removing alias (explicit Remove AND blank Update) restores original real display names cleanly.
	if err := removeContactAlias(t.Context(), c, s2, arch2, "24"); err != nil {
		t.Fatalf("removeContactAlias failed: %v", err)
	}
	if err := setContactAlias(t.Context(), c, s2, arch2, "22", "   "); err != nil {
		t.Fatalf("blank alias remove failed: %v", err)
	}
	groups.refresh()
	if removeCalls.Load() != 2 {
		t.Fatalf("expected 2 Alias.Remove calls, got %d", removeCalls.Load())
	}
	if findName("u24") != "Lê Hoàng" || findName("u22") != "Nguyễn Văn Nam" {
		t.Fatalf("real names not restored after alias removal: u24=%q u22=%q", findName("u24"), findName("u22"))
	}
	if contactAliases.get("24") != "" || contactAliases.get("22") != "" {
		t.Fatal("removed aliases still present in alias book")
	}

	// 6. Upstream #95 guards: never alias self ("777") or Cloud của tôi ("888888"), and map error 243 cleanly.
	if !isSelfUID("777") || !isCloudUID("888888") {
		t.Fatalf("expected self=777 and cloud=888888 detection")
	}
	if contactAliases.resolveName("888888", "Cloud của tôi") != "Cloud của tôi" {
		t.Fatalf("cloud display name must always resolve to Cloud của tôi")
	}
	contactAliases.mu.Lock()
	contactAliases.aliases["777"] = "Self Alias"
	contactAliases.aliases["888888"] = "Cloud Alias"
	contactAliases.mu.Unlock()
	if got := contactAliases.resolveName("777", "Chính Mình"); got != "Chính Mình" {
		t.Fatalf("self alias must never override real name, got %q", got)
	}
	if got := contactAliases.resolveName("888888", "Tên Khác"); got != "Cloud của tôi" {
		t.Fatalf("cloud alias must never override Cloud của tôi, got %q", got)
	}
	beforeCalls := updateCalls.Load()
	if err := setContactAlias(t.Context(), c, s2, arch2, "777", "Self"); err == nil {
		t.Fatal("expected setContactAlias to reject self UID")
	}
	if err := setContactAlias(t.Context(), c, s2, arch2, "888888", "Cloud"); err == nil {
		t.Fatal("expected setContactAlias to reject Cloud của tôi UID")
	}
	if updateCalls.Load() != beforeCalls {
		t.Fatalf("self/cloud alias rejection issued unexpected API calls")
	}
	err243 := &zalo.APIError{ErrorCode: zalo.CodeStrangerLink, Message: "stranger link forbidden"}
	if msg := aliasErrorMessage(err243); !strings.Contains(msg, "người lạ") {
		t.Fatalf("aliasErrorMessage(243) = %q", msg)
	}
	if msg := lookupErrorMessage(err243); !strings.Contains(msg, "người lạ") {
		t.Fatalf("lookupErrorMessage(243) = %q", msg)
	}
}

func TestAliasSampleModeAndCommonGroups(t *testing.T) {
	path := testSampleSocial(t)
	origName := people[3].name

	// Sample mutual groups must only contain real group threads (never direct threads).
	common := local.commonGroups(3)
	if len(common) == 0 {
		t.Fatal("expected sample common groups for thread 3")
	}
	for _, cid := range common {
		if cid == 3 || groups.rows[cid].Direct {
			t.Fatalf("sample commonGroups returned direct or self thread %d", cid)
		}
	}

	// Set alias in sample mode, verify update + restart persistence, then remove and verify exact real name restoration.
	if !local.setSampleAlias(3, "Bạn Thân Mẫu") {
		t.Fatal("setSampleAlias failed")
	}
	if people[3].name != "Bạn Thân Mẫu" {
		t.Fatalf("sample alias not applied: %q", people[3].name)
	}
	// Refuse setting contact alias on a group thread (slot 0 is a group).
	if local.setSampleAlias(0, "Không Cho Phép") {
		t.Fatal("setSampleAlias must reject group thread")
	}

	// Reopen sample DB to simulate restart.
	local.Close()
	reopened, err := openSample(path)
	if err != nil {
		t.Fatal(err)
	}
	local = reopened
	t.Cleanup(func() { reopened.Close() })
	local.reload()
	alias, realName := local.sampleAlias(3)
	if people[3].name != "Bạn Thân Mẫu" || alias != "Bạn Thân Mẫu" || realName != origName {
		t.Fatalf("sample alias persistence mismatch: shown=%q alias=%q real=%q wantReal=%q", people[3].name, alias, realName, origName)
	}

	if !local.removeSampleAlias(3) {
		t.Fatal("removeSampleAlias failed")
	}
	if people[3].name != origName {
		t.Fatalf("sample real name not restored: got %q want %q", people[3].name, origName)
	}
}

func TestContactExtendedAPIs(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	var blockFeedCalls, blockOACalls, unblockOACalls, reportV2Calls, reportV1Calls, verifyCalls, activePCWebCalls atomic.Int32
	c := newContactsMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/last-read-contact-tab":
			return contactsMockJSON(r, `{"error_code":0,"data":{"ts":1700000050}}`), nil
		case "/api/friend/feed/block":
			blockFeedCalls.Add(1)
		case "/api/friend/profile/multiget":
			return contactsMockJSON(r, `{"error_code":0,"data":{"profiles":[{"uid":"301","display_name":"Minh","is_fr":0},{"uid":"302","display_name":"Lan","is_fr":1}]}}`), nil
		case "/api/friend/context/multiget":
			return contactsMockJSON(r, `{"error_code":0,"data":{"contexts":{"301":{"sourceName":"Từ nhóm chung"}}}}`), nil
		case "/api/friend/mget-qr":
			return contactsMockJSON(r, `{"error_code":0,"data":{"qrs":{"302":{"qrUrl":"https://zalo.me/qr/302"}}}}`), nil
		case "/api/social/friend/verify":
			verifyCalls.Add(1)
			return contactsMockJSON(r, `{"error_code":0,"data":{"changed_profiles":{"301":{"userId":"301","displayName":"Minh","isFr":0},"302":{"userId":"302","displayName":"Lan","isFr":1}}}}`), nil
		case "/api/social/friend/onlines":
			return contactsMockJSON(r, `{"error_code":0,"data":{"onlines":[{"userId":"302","status":"online"}]}}`), nil
		case "/api/social/friend/active-pcweb":
			activePCWebCalls.Add(1)
			return contactsMockJSON(r, `{"error_code":0,"data":{"onlines":[{"userId":"302","status":"pc"}]}}`), nil
		case "/api/social/oa/block":
			blockOACalls.Add(1)
		case "/api/social/oa/unblock":
			unblockOACalls.Add(1)
		case "/api/report/abuse-v2":
			reportV2Calls.Add(1)
			return contactsMockJSON(r, `{"error_code":112,"error_message":"fallback"}`), nil
		case "/api/social/profile/reportabuse":
			reportV1Calls.Add(1)
		}
		return contactsMockJSON(r, `{"error_code":0,"data":{}}`), nil
	})

	ts, err := fetchLastReadContactTab(t.Context(), c)
	if err != nil || ts != 1700000050000 {
		t.Fatalf("fetchLastReadContactTab = (%d, %v)", ts, err)
	}
	unreadReqs := countUnreadFriendRequests([]friendRequestEntry{
		{UID: "1", TimeMS: 1700000010000},
		{UID: "2", TimeMS: 1700000090000},
		{UID: "3", TimeMS: 1700000095000, Expired: true},
	}, ts)
	if unreadReqs != 1 {
		t.Fatalf("countUnreadFriendRequests = %d, want 1", unreadReqs)
	}

	if err := setBlockFeed(t.Context(), c, "302", true); err != nil || blockFeedCalls.Load() != 1 {
		t.Fatalf("setBlockFeed failed: %v calls=%d", err, blockFeedCalls.Load())
	}
	profs, err := lookupMultiplePhones(t.Context(), c, []string{"0901234567", "0907654321", "bad"})
	if err != nil || len(profs) != 2 {
		t.Fatalf("lookupMultiplePhones = (%d, %v)", len(profs), err)
	}
	ctxs, err := fetchFriendContexts(t.Context(), c, []model.ID{"301"})
	if err != nil || ctxs["301"] != "Từ nhóm chung" {
		t.Fatalf("fetchFriendContexts = (%v, %v)", ctxs, err)
	}
	qrs, err := fetchContactQRs(t.Context(), c, []model.ID{"302"})
	if err != nil || qrs["302"] != "https://zalo.me/qr/302" {
		t.Fatalf("fetchContactQRs = (%v, %v)", qrs, err)
	}

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeWithAvatar("u301", "Minh", 0, "")
	s.DescribeWithAvatar("u302", "Lan", 0, "")
	installGroups(s, 2)
	wg := &sync.WaitGroup{}
	online = &network{hidden: knownHiddenState(), c: c, ctx: t.Context(), wg: wg}

	isFr301, err := verifyFriendStatus(t.Context(), c, s, "301")
	if err != nil || isFr301 || isVerifiedFriendUID(s, "301") {
		t.Fatalf("verifyFriendStatus(301) = (%v, %v)", isFr301, err)
	}
	isFr302, err := verifyFriendStatus(t.Context(), c, s, "302")
	if err != nil || !isFr302 || !isVerifiedFriendUID(s, "302") {
		t.Fatalf("verifyFriendStatus(302) = (%v, %v)", isFr302, err)
	}
	groups.refresh()

	contactDirectory(false)
	wg.Wait()
	if sheet == nil || !sheet.poll() || activePCWebCalls.Load() != 1 {
		t.Fatalf("active PC/Web merge failed: calls=%d", activePCWebCalls.Load())
	}
	if len(sheet.rows) < 2 || !strings.Contains(sheet.rows[1].detail, "PC/Web") {
		t.Fatalf("expected PC/Web status detail, got %+v", sheet.rows)
	}

	if err := setOABlock(t.Context(), c, "9001", true); err != nil || blockOACalls.Load() != 1 {
		t.Fatalf("setOABlock(true) failed: %v", err)
	}
	if err := setOABlock(t.Context(), c, "9001", false); err != nil || unblockOACalls.Load() != 1 {
		t.Fatalf("setOABlock(false) failed: %v", err)
	}
	if err := reportContactAbuse(t.Context(), c, "301", 1, "spam"); err != nil || reportV2Calls.Load() != 1 || reportV1Calls.Load() != 1 || verifyCalls.Load() != 2 {
		t.Fatalf("reportContactAbuse fallback failed: %v v2=%d v1=%d", err, reportV2Calls.Load(), reportV1Calls.Load())
	}
}

func TestContactCenterPanelRender(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "An Nguyễn", "")
	s.DescribeFriend("23", "Bình Trần", "")
	s.DescribeWithAvatar("u99", "Người Lạ Không Lọt", 0, "")
	s.Describe("42", "Nhóm Thiết Kế", 8)
	installGroups(s, 4)
	contactRelations.setCloseFriend("22", true)
	online = &network{hidden: knownHiddenState(), ctx: t.Context(), wg: &sync.WaitGroup{}}

	p := newContactCenterPanel()
	p.incoming = []friendRequestEntry{{UID: "501", DisplayName: "Đức Lê", Message: "Xin chào, kết bạn nhé!", TimeMS: time.Now().UnixMilli(), IsIncoming: true}}
	p.sent = []friendRequestEntry{{UID: "502", DisplayName: "Hương Phạm", TimeMS: time.Now().UnixMilli(), IsSent: true}}
	p.suggestions = []friendRequestEntry{{UID: "503", DisplayName: "Khoa Vũ", IsSuggestion: true}}

	// Strict friend filtering: stranger u99 must never appear in Friends tab.
	friends := p.filteredFriends()
	if len(friends) != 2 || friends[0].id != "22" || friends[1].id != "23" {
		t.Fatalf("contactCenterPanel leaked stranger or wrong order: %+v", friends)
	}
	if alphaSectionKey("Ánh Dương") != "A" || alphaSectionKey("Đức") != "D" || alphaSectionKey("123") != "#" {
		t.Fatalf("alphaSectionKey Vietnamese folding mismatch")
	}

	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	W, H = 1100, 720
	p.drawRect(64, 24, W-64, H-24)
	if len(p.hits) == 0 {
		t.Fatal("expected interactive hit rects on contacts workspace")
	}
	if len(p.menuItems()) != 4 {
		t.Fatalf("expected exactly 4 Zalo PC contacts tabs, got %d", len(p.menuItems()))
	}
	// Click "Lời mời kết bạn" menu item (3rd item below 64px #contact-search bar) and re-render invitations grid.
	if !p.clickAt(64+100, 24+searchH+contactMenuItemGap+2*(contactMenuItemH+contactMenuItemGap)+20, false) {
		t.Fatal("click on Friend Requests menu item missed")
	}
	if p.section != contactSectionFriendReqs {
		t.Fatalf("expected contactSectionFriendReqs, got %v", p.section)
	}
	p.drawRect(64, 24, W-64, H-24)
	api.RenderPresent(renderer)
}
