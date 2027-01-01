package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestFriendChoicesAndMemberProfiles(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeWithAvatar("u20", "Người nhắn tin", 0, "")
	s.DescribeFriend("22", "Bạn trong danh bạ", "")
	s.DescribeWithAvatar("u22", "Tên cập nhật", 0, "")
	s.Describe("42", "Nhóm", 3)
	installGroups(s, 3)
	online = &network{hidden: knownHiddenState(), ctx: context.Background(), wg: &sync.WaitGroup{}}
	contactsOnly = true
	groups.filter()
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "u22" {
		t.Fatal("stranger listed in contacts")
	}
	for _, mode := range []string{"create", "contact"} {
		openSocial(mode, 0)
		if len(social.choices) != 1 || social.choices[0].id != "22" || len(social.picked) != 0 {
			t.Fatal("stranger offered for invite", mode)
		}
		social.close()
	}
	ids := []model.ID{"20", "22"}
	m := memberProfiles(json.RawMessage(`{"data":{"20":{"userId":20,"displayName":"Mai"},"21":{"displayName":"unexpected"},"22":{"userId":23,"zaloName":"wrong"}}}`), ids)
	if len(m) != 1 || m["20"].name != "Mai" {
		t.Fatal("returned profile mismatch")
	}
	m = memberProfiles(json.RawMessage(`[{"id":"20","dName":"Hùng"},{"userId":22,"zaloName":"My"}]`), ids)
	if len(m) != 2 || m["20"].name != "Hùng" || m["22"].name != "My" {
		t.Fatal("list profiles")
	}
}

func TestVisibleMemberBatch(t *testing.T) {
	testSocialState(t)
	sess := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{"profile": "https://mock.invalid"}}
	buf, _ := json.Marshal(sess)
	path := filepath.Join(t.TempDir(), "mock.json")
	if e := os.WriteFile(path, buf, 0600); e != nil {
		t.Fatal(e)
	}
	var calls atomic.Int32
	c, e := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.Host != "mock.invalid" || r.Method != "POST" || r.URL.Path != "/api/social/friend/getminiprofiles" || r.FormValue("params") == "" {
			t.Error("unexpected profile request")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"27":{"displayName":"Huy"},"88":{"displayName":"Ngoài trang"}}}`))}, nil
	})}})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c, wg: wg}
	d := &socialDialog{mode: "members"}
	for i := 0; i < 80; i++ {
		d.choices = append(d.choices, personChoice{id: model.ID(strconv.Itoa(1000 + i)), missing: true, slot: -1})
	}
	d.choices[0].id = "27"
	d.choices[70].id = "88"
	d.filter()
	social = d
	d.poll()
	wg.Wait()
	if !d.poll() || d.choices[0].name != "Huy" || d.choices[70].name != "" || !d.choices[32].missing || d.choices[31].missing {
		t.Fatal("out of bounds lookup")
	}
	d.poll()
	if d.profiles != nil || calls.Load() != 1 {
		t.Fatal("repeated missing profiles")
	}
	d.offset = 62
	d.poll()
	wg.Wait()
	if !d.poll() || d.choices[70].name != "Ngoài trang" || calls.Load() != 2 {
		t.Fatal("next viewport")
	}
	d.close()
}

func TestMemberProfileGroupMembersFallbackAndProfilesV2Parsing(t *testing.T) {
	testSocialState(t)
	var miniCalls, groupMemCalls, v2Calls atomic.Int32
	c := newMockProfileClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/social/friend/getminiprofiles":
			miniCalls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":-1,"error_message":"unsupported"}`))}, nil
		case "/api/social/group/members":
			groupMemCalls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{"27_0":{"id":"27","dName":"Huy Nhóm","avatar":"https://avatar.zadn.vn/27.jpg"},"999_0":{"id":"999","dName":"Extra"}}}}`))}, nil
		case "/api/social/friend/getprofiles/v2":
			v2Calls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"changed_profiles":{"90071992547409931234_3":{"userId":"90071992547409931234","displayName":"Lớn","avatar":"https://avatar.zadn.vn/big.jpg"}},"unchanged_profiles":{"44_1":{"userId":"44","zaloName":"Giữ","avatar":"http://evil.example/bad.jpg"}}}}`))}, nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c, wg: wg}
	d := &socialDialog{mode: "members", choices: []personChoice{{id: "27", missing: true, slot: -1}}}
	d.filter()
	social = d
	d.poll()
	wg.Wait()
	if !d.poll() || miniCalls.Load() != 1 || groupMemCalls.Load() != 1 {
		t.Fatalf("expected GetMiniProfiles -> GetGroupMembers fallback, mini=%d groupMem=%d", miniCalls.Load(), groupMemCalls.Load())
	}
	if d.choices[0].name != "Huy Nhóm" || d.choices[0].avatar != "https://avatar.zadn.vn/27.jpg" {
		t.Fatalf("fallback member hydration mismatch: %+v", d.choices[0])
	}
	d.close()

	// Direct fetchGroupMemberProfiles respects batch cap and versioned keys.
	var bigBatch []string
	for i := 0; i < 50; i++ {
		bigBatch = append(bigBatch, strconv.Itoa(100+i)+"_2")
	}
	bigBatch[0] = "27_0"
	gotMembers, err := fetchGroupMemberProfiles(t.Context(), c, bigBatch)
	if err != nil || gotMembers["27"].avatar != "https://avatar.zadn.vn/27.jpg" || gotMembers["999"].name != "" {
		t.Fatalf("fetchGroupMemberProfiles mismatch: err=%v got=%+v", err, gotMembers)
	}

	// Direct fetchProfilesV2 handles >2^53 UIDs, changed+unchanged containers, and URL sanitization.
	bigUID := model.ID("90071992547409931234")
	gotV2, err := fetchProfilesV2(t.Context(), c, []model.ID{bigUID, "44"}, map[model.ID]string{bigUID: "3", "44": "1"}, 10)
	if err != nil || v2Calls.Load() != 1 {
		t.Fatalf("fetchProfilesV2 failed: err=%v calls=%d", err, v2Calls.Load())
	}
	if gotV2[bigUID].name != "Lớn" || gotV2[bigUID].avatar != "https://avatar.zadn.vn/big.jpg" {
		t.Fatalf("big UID lost in GetProfilesV2: %+v", gotV2[bigUID])
	}
	if gotV2["44"].name != "Giữ" || gotV2["44"].avatar != "" {
		t.Fatalf("unsafe avatar URL was not stripped in GetProfilesV2: %+v", gotV2["44"])
	}
}
