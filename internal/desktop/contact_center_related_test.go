package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestFriendCenterDeduplicatesRequestsAndSuggestions(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)
	incoming, suggestions := decodeRecommendations(json.RawMessage(`{"recommItems":[
        {"dataInfo":{"userId":"101","displayName":"Suggestion","recommType":1}},
        {"dataInfo":{"userId":"101","displayName":"Incoming","recommType":2}},
        {"dataInfo":{"userId":"101","displayName":"Later suggestion","recommType":1}},
        {"dataInfo":{"userId":"102","displayName":"Old","recommType":1,"recommInfo":{"sourceName":"Description only"}}},
        {"dataInfo":{"userId":"102","displayName":"Latest","recommType":1}},
        {"dataInfo":{"userId":"103","displayName":"Has message","recommType":1,"recommInfo":{"message":"Original message"}}},
        {"dataInfo":{"userId":"103","displayName":"Later","recommType":2}},
        {"dataInfo":{"userId":"777","displayName":"Self","recommType":1}}
    ]}`), "777")
	byID := make(map[model.ID]string)
	for _, item := range suggestions {
		byID[item.UID] = item.DisplayName
	}
	if len(incoming) != 1 || incoming[0].UID != "101" || incoming[0].DisplayName != "Incoming" || len(suggestions) != 2 || byID["102"] != "Latest" || byID["103"] != "Has message" {
		t.Fatalf("a peer should have one card, preserving an invitation or explicit message before a later entry: incoming=%+v suggestions=%+v", incoming, suggestions)
	}
}

func waitFriendCenter(t *testing.T, p *contactCenterPanel, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		p.pollWorkspace()
		if done() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Friend Center response did not arrive")
		}
		time.Sleep(time.Millisecond)
	}
}

func friendCenterFixture(t *testing.T, enabled bool, related func(*http.Request) (*http.Response, error)) *contactCenterPanel {
	t.Helper()
	testSocialState(t)
	resetContactsState(t)
	c := newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: !enabled, CommonGroupsFriendList: enabled}, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/recommendsv2/list":
			return mockJSONResp(r, `{"error_code":0,"data":{"recommItems":[
    {"dataInfo":{"userId":"101","recommType":1,"displayName":"Suggestion"}},
    {"dataInfo":{"userId":"101","recommType":2,"displayName":"An","recommInfo":{"message":"Hello","sourceName":"QR"}}},
    {"dataInfo":{"userId":"102","recommType":1,"displayName":"Bao","commonGroupCount":9,"recommInfo":{"sourceName":"Danh bạ"}}},
    {"dataInfo":{"userId":"103","recommType":1,"displayName":"Chi","commonGroupCount":2,"recommInfo":{"sourceName":"Danh bạ"}}}
   ]}}`), nil
		case "/api/friend/requested/list":
			return mockJSONResp(r, `{"error_code":0,"data":{"104":{"userId":"104","displayName":"Dung","fReqInfo":{"message":"Hello"}}}}`), nil
		case "/api/friend/group/related":
			if r.Method != "POST" {
				t.Error("expected friend/group/related POST")
			}
			return related(r)
		case "/api/social/profile/extra":
			t.Error("Friend Center must not request an individual profile to display related groups")
		}
		return mockJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
	online.hidden.snapshot.Threads["33"] = true
	live = true
	p := newContactCenterPanel()
	p.section = contactSectionFriendReqs
	return p
}

func TestFriendCenterListReadyBeforeRelatedGroups(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	defer finish()
	p := friendCenterFixture(t, true, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return mockJSONResp(r, `{"error_code":0,"data":{"groupRelateds":{"101":["42"],"102":["43"]}}}`), nil
	})
	for range 4 {
		p.loadRequestsAsync(true)
	}
	waitFriendCenter(t, p, func() bool { return p.reqsLoaded })
	if len(p.incoming) != 1 || len(p.sent) != 1 || len(p.suggestions) != 2 {
		t.Fatalf("list should paint before related request: %d/%d/%d", len(p.incoming), len(p.sent), len(p.suggestions))
	}
	waitFriendCenter(t, p, func() bool { return calls.Load() > 0 })
	if p.related.ready() {
		t.Fatal("pending groups must not display zero")
	}
	if ids := p.friendCenterIDs("777"); !slices.Equal(ids, []model.ID{"101", "102", "103"}) {
		t.Fatalf("batch must include unique requests and suggestions only, got %v", ids)
	}
	finish()
	waitFriendCenter(t, p, func() bool { return p.related.ready() })
	if calls.Load() != 1 {
		t.Fatalf("want one batch, got %d", calls.Load())
	}
}

func TestFriendCenterInlineCountCannotOverrideDisabledFlag(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	p := friendCenterFixture(t, false, func(r *http.Request) (*http.Response, error) {
		t.Error("disabled flag issued a related-group query")
		return mockJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	p.loadRequestsAsync(true)
	waitFriendCenter(t, p, func() bool { return p.reqsLoaded })
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	p.drawFriendRequestsPage(0, 0, 900, 740)
	for _, h := range p.hits {
		if h.hoverKey == "sug-mut:102" || h.hoverKey == "sug-mut:103" {
			t.Errorf("inline commonGroupCount leaked into UI while only profile flag enabled: %s", h.hoverKey)
		}
	}
}

func TestFriendCenterCardLinksUseBatchSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	var calls atomic.Int32
	p := friendCenterFixture(t, true, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		return mockJSONResp(r, `{"error_code":0,"data":{"groupRelateds":{"101":["45"],"102":["g42","42","u44","33",9007199254740993],"104":["51"],"999":["52"]}}}`), nil
	})
	groups.rows = []inbox.Row{{ID: "u42", Direct: true, Name: "Direct"}, {ID: "42", Name: "Fixture group", Members: 4}}
	people = []thread{{name: "Direct"}, {name: "Fixture group"}}
	p.loadRequestsAsync(true)
	waitFriendCenter(t, p, func() bool { return p.related.ready() })
	if len(p.related.byUID) != 2 || !slices.Equal(p.related.byUID["102"], []model.ID{"42", "33", "9007199254740993"}) {
		t.Fatalf("unexpected batch peers or group IDs: %v", p.related.byUID)
	}
	for _, tc := range []struct {
		uid   model.ID
		label string
		click bool
	}{{"101", "1 nhóm chung", true}, {"102", "2 nhóm chung", true}, {"103", "Chưa có nhóm chung", false}} {
		if label, click := p.related.label(tc.uid); label != tc.label || click != tc.click {
			t.Errorf("label %s = %q %v", tc.uid, label, click)
		}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	draw := func(w int) map[string]contactHitRect {
		p.hits = nil
		p.drawFriendRequestsPage(0, 0, w, 1024)
		out := map[string]contactHitRect{}
		for _, h := range p.hits {
			out[h.hoverKey] = h
		}
		return out
	}
	for _, w := range []int{420, 630, 920} {
		hits := draw(w)
		for _, key := range []string{"req-mut:101", "sug-mut:101", "sug-mut:103", "sug-mut:104", "req-mut:104"} {
			if _, ok := hits[key]; ok {
				t.Errorf("forbidden link: %s", key)
			}
		}
		h, ok := hits["sug-mut:102"]
		if !ok || h.w == 0 || h.h == 0 || h.y+h.h > hits["sug-add:102"].y {
			t.Fatalf("layout width=%d link=%+v button=%+v", w, h, hits["sug-add:102"])
		}
		x, y := h.x+h.w/2, h.y+h.h/2
		p.hoverAt(x, y)
		if p.hoverKey != "sug-mut:102" || !p.clickAt(x, y, false) || social == nil || social.mode != "mutualGroups" || social.target != "102" || !social.mutualLoaded || len(social.choices) != 2 || social.done != nil {
			t.Fatalf("link lost to card click or missing cached group list, hover=%s", p.hoverKey)
		}
		if social.choices[0].id != "42" || social.choices[0].name != "Fixture group" || social.choices[0].slot != 1 {
			t.Fatal("wrong group or stale direct slot")
		}
		social.close()
	}
	old := draw(900)["sug-mut:102"]
	online.hidden.snapshot.Threads["u102"] = true
	if _, ok := draw(900)["req-card:102"]; ok {
		t.Error("hidden conversation still visible as a friend suggestion")
	}
	delete(online.hidden.snapshot.Threads, "u102")
	online.hidden.snapshot.Threads["42"] = true
	online.hidden.snapshot.Threads["9007199254740993"] = true
	old.onClick(false)
	if social != nil {
		t.Fatal("a hidden group opened from a stale card")
	}
	if _, ok := draw(900)["sug-mut:102"]; ok {
		t.Fatal("hidden group left clickable link")
	}
	if calls.Load() != 1 {
		t.Fatalf("redraw or opening groups fetched %d times", calls.Load())
	}
}

func TestFriendCenterGroupsFailureEmptyAndUnrelated(t *testing.T) {
	for _, data := range []string{`{}`, `{"groupRelateds":null}`, `{"groupRelateds":false}`, `{"groupRelateds":{"101":false}}`, `{"groupIds":["42"]}`} {
		if got := decodeFriendCenterGroups(json.RawMessage(data), []model.ID{"101"}); got != nil {
			t.Errorf("invalid response became known-empty: %s", data)
		}
	}
	for _, data := range []string{`{"groupRelateds":{}}`, `{"groupRelateds":{"101":null}}`, `{"groupRelateds":{"101":[]}}`, `{"groupRelateds":{"777":["99"]}}`} {
		if got := decodeFriendCenterGroups(json.RawMessage(data), []model.ID{"101"}); got == nil || len(got["101"]) != 0 || len(got["777"]) != 0 {
			t.Errorf("empty response: %s => %v", data, got)
		}
	}
	p := friendCenterFixture(t, true, func(r *http.Request) (*http.Response, error) {
		return mockJSONResp(r, `{"error_code":112,"error_message":"unavailable"}`), nil
	})
	p.loadRequestsAsync(true)
	waitFriendCenter(t, p, func() bool { return p.related != nil && p.related.cancel == nil })
	if p.related.ready() || len(p.incoming) != 1 || len(p.suggestions) != 2 {
		t.Fatal("a failed metadata lookup must preserve cards without a fake zero")
	}
}

func TestFriendCenterLateResponseDoesNotCrossSessions(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	defer finish()
	p := friendCenterFixture(t, true, func(r *http.Request) (*http.Response, error) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return mockJSONResp(r, `{"error_code":0,"data":{"groupRelateds":{"101":["42"]}}}`), nil
	})
	p.loadRequestsAsync(true)
	waitFriendCenter(t, p, func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	old := p.related
	online = &network{hidden: knownHiddenState(), ctx: t.Context(), wg: &sync.WaitGroup{}}
	finish()
	deadline := time.Now().Add(3 * time.Second)
	for !p.pollWorkspace() {
		if time.Now().After(deadline) {
			t.Fatal("stale callback missing")
		}
		time.Sleep(time.Millisecond)
	}
	if old.byUID != nil || p.related.ready() {
		t.Fatal("old account's response applied")
	}
}

func TestFriendCenterNoBatchForEmptyOrNormalDirectory(t *testing.T) {
	p := friendCenterFixture(t, true, func(r *http.Request) (*http.Response, error) {
		t.Error("unexpected batch")
		return mockJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	p.loadFriendCenterGroups(online)
	if p.related != nil {
		t.Fatal("empty requests should not fetch related groups")
	}
	p.section = contactSectionFriends
	p.loadRequestsAsync(false)
	waitFriendCenter(t, p, func() bool { return p.reqsLoaded })
	if p.related != nil {
		t.Fatal("preloading contact counts should not fetch related groups")
	}
}

func requestUIDs(rows []friendRequestEntry) []model.ID {
	ids := make([]model.ID, 0, len(rows))
	for _, e := range rows {
		ids = append(ids, e.UID)
	}
	return ids
}

func TestFriendCenterSortSuggestionsBySourceThenVietnameseName(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)
	contactAliases.mu.Lock()
	contactAliases.aliases["104"] = "An"
	contactAliases.mu.Unlock()
	_, suggestions := decodeRecommendations(json.RawMessage(`{"recommItems":[
  {"dataInfo":{"userId":"101","displayName":"An","recommType":1,"recommSrc":90}},
  {"dataInfo":{"userId":"102","displayName":"Đạt","recommType":1,"recommSrc":31}},
  {"dataInfo":{"userId":"103","displayName":"Bình","recommType":1,"recommInfo":{"source":31}}},
  {"dataInfo":{"userId":"104","displayName":"Zed","recommType":1,"recommSrc":31}},
  {"dataInfo":{"userId":"105","displayName":"Ân","recommType":1,"recommSrc":31}},
  {"dataInfo":{"userId":"106","displayName":"Ăn","recommType":1,"recommSrc":31}},
  {"dataInfo":{"userId":"107","displayName":"Dũng","recommType":1,"recommSrc":99,"recommInfo":{"source":31}}},
  {"dataInfo":{"userId":"108","displayName":"An","recommType":1,"recommSrc":31}},
  {"dataInfo":{"userId":"109","displayName":"Zulu","recommType":1,"recommSrc":91,"recommInfo":{"source":0}}}
 ]}`), "777")
	if got, want := requestUIDs(suggestions), []model.ID{"109", "104", "108", "106", "105", "103", "107", "102", "101"}; !slices.Equal(got, want) {
		t.Fatalf("source/locale order = %v, want %v", got, want)
	}
}

func TestFriendCenterStableUnknownSourcesAndInvitationTimes(t *testing.T) {
	testSocialState(t)
	resetContactsState(t)
	_, suggestions := decodeRecommendations(json.RawMessage(`{"recommItems":[
  {"dataInfo":{"userId":"101","displayName":"Zed","recommType":1,"recommSrc":85}},
  {"dataInfo":{"userId":"102","displayName":"Đạt","recommType":1,"recommSrc":1,"recommInfo":{"description":"No source in info"}}},
  {"dataInfo":{"userId":"103","displayName":"Dũng","recommType":1}},
  {"dataInfo":{"userId":"104","displayName":"An","recommType":1,"recommSrc":21}}
 ]}`), "777")
	if got, want := requestUIDs(suggestions), []model.ID{"101", "103", "102", "104"}; !slices.Equal(got, want) {
		t.Fatalf("missing source must not become source 0 or borrow recommSrc from outside recommInfo: %v", got)
	}

	incoming, _ := decodeRecommendations(json.RawMessage(`{"recommItems":[
  {"dataInfo":{"userId":"201","displayName":"Bình","recommType":2,"recommTime":1700000010,"recommSrc":31}},
  {"dataInfo":{"userId":"202","displayName":"An","recommType":2,"recommTime":1700000010,"recommSrc":31}},
  {"dataInfo":{"userId":"203","displayName":"Đức","recommType":2,"recommTime":0,"friendRequestFetchTime":1700000030000,"recommSrc":85}},
  {"dataInfo":{"userId":"204","displayName":"Khôi","recommType":2,"recommTime":-1,"friendRequestFetchTime":1700000050000,"recommSrc":85}},
  {"dataInfo":{"userId":"205","displayName":"Hoàng","recommType":2,"recommTime":"1700000010000","recommSrc":21}},
  {"dataInfo":{"userId":"206","displayName":"Huy","recommType":2,"friendRequestFetchTime":1700000020,"recommSrc":31}}
 ]}`), "777")
	if got, want := requestUIDs(incoming), []model.ID{"203", "206", "205", "202", "201", "204"}; !slices.Equal(got, want) {
		t.Fatalf("expected newest requests, stable source/name ties and expired last: got %v", got)
	}
	if incoming[0].TimeMS != 1700000030000 || incoming[1].TimeMS != 1700000020000 || !incoming[5].Expired {
		t.Fatalf("wrong fallback ms or expiry: %+v", incoming)
	}
	incoming, _ = decodeRecommendations(json.RawMessage(`{"recommItems":[
  {"dataInfo":{"userId":"301","displayName":"An","recommType":2,"recommTime":1700000010000}},
  {"dataInfo":{"userId":"302","displayName":"Bình","recommType":2}},
  {"dataInfo":{"userId":"303","displayName":"Chi","recommType":2,"recommTime":1700000030000}}
 ]}`), "777")
	if got, want := requestUIDs(incoming), []model.ID{"301", "302", "303"}; !slices.Equal(got, want) {
		t.Fatalf("missing time changed relative order: %v", got)
	}
}

func TestFriendCenterSourceLabels(t *testing.T) {
	for k, want := range map[int]string{
		21: "Từ nhóm trò chuyện", 31: "Từ nhóm trò chuyện", 32: "Từ danh thiếp", 40: "Từ số điện thoại", 41: "Từ số điện thoại", 42: "Từ Zing Me", 43: "Từ Facebook", 44: "Từ Google", 80: "Từ tìm quanh đây", 83: "Từ quét bạn ở gần", 84: "Từ phòng cùng Wi-Fi", 85: "Từ số điện thoại", 86: "Từ username", 90: "Từ gợi ý kết bạn", 91: "Từ số điện thoại", 92: "Từ username", 93: "Từ số điện thoại", 94: "Từ số điện thoại", 95: "Bạn đồng nghiệp", 96: "Có thể bạn quen", 342: "Từ Kết Đôi", 100: "Muốn kết bạn", 0: "Muốn kết bạn",
	} {
		if got := friendSourceLabel(k, ""); got != want {
			t.Errorf("source %d = %q, want %q", k, got, want)
		}
	}
	if got := friendSourceLabel(999, "Từ liên hệ"); got != "Từ liên hệ" {
		t.Errorf("lost supplied source label %q", got)
	}
}

func TestFriendCenterSuggestionGreetingActionsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	testSocialState(t)
	resetContactsState(t)
	var accepts, rejects atomic.Int32
	c := newSocialMockClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/friend/accept":
			accepts.Add(1)
		case "/api/friend/reject":
			rejects.Add(1)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		return mockJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	installGroups(s, 0)
	online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
	p := newContactCenterPanel()
	p.section = contactSectionFriendReqs
	p.incoming, p.suggestions = decodeRecommendations(json.RawMessage(`{"recommItems":[
  {"dataInfo":{"userId":"201","displayName":"An","recommType":1,"recommInfo":{"source":31,"message":"Lời chào từ An"}}},
  {"dataInfo":{"userId":"202","displayName":"Bình","recommType":1,"recommInfo":{"source":31,"message":"Lời chào từ Bình"}}},
  {"dataInfo":{"userId":"203","displayName":"Chi","recommType":1,"recommInfo":{"source":31,"sourceName":"Nhóm chung"}}}
 ]}`), "777")
	if len(p.incoming) != 0 || len(p.suggestions) != 3 {
		t.Fatal("greeting must stay in the suggestions section")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	draw := func() map[string]contactHitRect {
		p.hits = nil
		p.drawFriendRequestsPage(0, 0, 900, 740)
		out := map[string]contactHitRect{}
		for _, h := range p.hits {
			out[h.hoverKey] = h
		}
		return out
	}
	hits := draw()
	if hits["sug-acc:201"].w == 0 || hits["sug-rej:202"].w == 0 || hits["sug-add:203"].w == 0 || hits["sug-dis:203"].w == 0 || hits["sug-add:201"].w != 0 || hits["sug-acc:203"].w != 0 {
		t.Fatal("explicit greetings need accept/reject and source-only items need normal add/dismiss")
	}
	hit := hits["sug-acc:201"]
	p.clickAt(hit.x+hit.w/2, hit.y+hit.h/2, false)
	waitFriendCenter(t, p, func() bool { return len(p.suggestions) == 2 })
	hit = draw()["sug-rej:202"]
	p.clickAt(hit.x+hit.w/2, hit.y+hit.h/2, false)
	if modalAction == nil {
		t.Fatal("reject needs confirmation")
	}
	act := modalAction
	modalTitle, modalAction = "", nil
	act()
	waitFriendCenter(t, p, func() bool { return len(p.suggestions) == 1 })
	if len(p.incoming) != 0 || accepts.Load() != 1 || rejects.Load() != 1 || p.suggestions[0].UID != "203" {
		t.Fatal("wrong source action, request count or card removed")
	}
}

func TestFriendCenterKnownFriendCanChatWithoutAddingSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	testSocialState(t)
	resetContactsState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("101", "An", "")
	s.DescribeWithAvatar("u102", "Bình", 0, "")
	s.Describe("102", "Unrelated group", 3)
	live = true
	installGroups(s, 3)
	c := newSocialMockClient(t, func(r *http.Request) (*http.Response, error) {
		t.Errorf("chat button made a request: %s", r.URL.Path)
		return mockJSONResp(r, `{"error_code":0,"data":{}}`), nil
	})
	online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
	p := newContactCenterPanel()
	p.section = contactSectionFriendReqs
	p.suggestions = []friendRequestEntry{{UID: "101", DisplayName: "An", IsSuggestion: true}, {UID: "102", DisplayName: "Bình", IsSuggestion: true}}
	contactsOnly, activeNavTab = true, TabContacts
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	p.drawFriendRequestsPage(0, 0, 740, 710)
	hits := map[string]contactHitRect{}
	for _, h := range p.hits {
		hits[h.hoverKey] = h
	}
	chat := hits["sug-chat:101"]
	if chat.w == 0 || hits["sug-dis:101"].w != 0 || hits["sug-add:101"].w != 0 || hits["sug-add:102"].w == 0 || hits["sug-chat:102"].w != 0 {
		t.Fatal("use chat only for a verified friend, not other direct conversations")
	}
	if !p.clickAt(chat.x+chat.w/2, chat.y+chat.h/2, false) || currentNavTab() != TabMessages || groups.activeThreadID() != "u101" {
		t.Fatal("chat button did not select the verified friend")
	}
}

func TestFriendCenterAcceptSelectsConversationOnlyForActiveRequests(t *testing.T) {
	for _, mode := range []string{"active", "left-tab", "other-section", "session-changed", "error"} {
		t.Run(mode, func(t *testing.T) {
			testSocialState(t)
			resetContactsState(t)
			s := inbox.NewPrivate()
			defer s.Close()
			s.Describe("51", "Previous", 2)
			live = true
			installGroups(s, 1)
			var calls atomic.Int32
			release := make(chan struct{})
			var once sync.Once
			finish := func() { once.Do(func() { close(release) }) }
			defer finish()
			c := newSocialMockClient(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/api/friend/accept" {
					t.Errorf("unexpected action %s", r.URL.Path)
				}
				calls.Add(1)
				select {
				case <-release:
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
				if mode == "error" {
					return mockJSONResp(r, `{"error_code":112,"error_message":"rejected"}`), nil
				}
				return mockJSONResp(r, `{"error_code":0,"data":{}}`), nil
			})
			online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
			p := newContactCenterPanel()
			p.section = contactSectionFriendReqs
			p.incoming = []friendRequestEntry{{UID: "101", DisplayName: "An", IsIncoming: true}}
			contactsOnly, activeNavTab = true, TabContacts
			p.inlineAcceptFriend(p.incoming[0])
			switch mode {
			case "left-tab":
				contactsOnly, activeNavTab = false, TabMessages
			case "other-section":
				p.section = contactSectionFriends
			case "session-changed":
				online = &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
			}
			finish()
			deadline := time.Now().Add(3 * time.Second)
			for !p.pollWorkspace() {
				if time.Now().After(deadline) {
					t.Fatal("accept callback missing")
				}
				time.Sleep(time.Millisecond)
			}
			if calls.Load() != 1 {
				t.Fatalf("unexpected command count %d", calls.Load())
			}
			if mode == "active" {
				if groups.activeThreadID() != "u101" || currentNavTab() != TabMessages || len(p.incoming) != 0 {
					t.Fatal("a successful acceptance in requests must open the chat")
				}
			} else if groups.activeThreadID() != "51" {
				t.Errorf("late/failed acceptance changed the selected thread in %s", mode)
			}
			if mode == "error" || mode == "session-changed" {
				if len(p.incoming) != 1 || isVerifiedFriendUID(s, "101") {
					t.Error("late/failed acceptance mutated the displayed account")
				}
			}
		})
	}
}
