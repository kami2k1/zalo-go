package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const relatedFixture = `{"groupRelateds":{"25":["g42","42",9007199254740993,"u44",{"groupId":"33","name":"Group three"}],"26":["101"]}}`

func TestRelatedGroupViewsMatchRenderer(t *testing.T) {
	testSocialState(t)
	raw := json.RawMessage(relatedFixture)
	items := parseMutualGroups(raw, "25", []inbox.Row{{ID: "u42", Direct: true, Name: "Direct"}, {ID: "42", Name: "Group"}}, nil)
	if len(items) != 3 || items[0].GroupID != "42" || items[0].Slot != 1 || items[0].Name != "Group" || items[1].GroupID != "9007199254740993" || items[2].GroupID != "33" {
		t.Errorf("profile/sidebar got %d groups from groupRelateds, expected three distinct groups", len(items))
	}
	if other := parseMutualGroups(raw, "26", nil, nil); len(other) != 1 || other[0].GroupID != "101" {
		t.Error("wrong peer response in profile")
	}
	if extra := parseMutualGroups(raw, "27", nil, nil); len(extra) != 0 {
		t.Error("inherited other member's groups")
	}
	header := knownHiddenState()
	header.snapshot.Threads["33"] = true
	online = &network{hidden: header}
	if rows, ok := captureRelatedDirectory().decode(raw, "25"); !ok || len(rows) != 2 {
		t.Errorf("contacts view count=%d, valid=%t", len(rows), ok)
	}
}

func TestRelatedGroupHeaderReadsProfileExtra(t *testing.T) {
	testSocialState(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)
	var count atomic.Int32
	c := newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: true}, func(r *http.Request) (*http.Response, error) {
		count.Add(1)
		if r.Method != "GET" || r.URL.Path != "/api/social/profile/extra" {
			t.Error("unexpected lookup")
		}
		return mockJSONResp(r, `{"error_code":0,"data":{"groupIds":["g42","42",9007199254740993,"u44","33"]}}`), nil
	})
	var wg sync.WaitGroup
	online = &network{hidden: knownHiddenState(), ctx: t.Context(), c: c, wg: &wg}
	online.hidden.snapshot.Threads["33"] = true
	for range 40 {
		requestStrangerMutualGroups("u25")
	}
	wg.Wait()
	got, ok := strangerMutualGroupsCount("u25")
	if !ok || got != 2 || count.Load() != 1 {
		t.Fatalf("header got count=%d known=%t requests=%d, expected 2 visible groups in one request", got, ok, count.Load())
	}
}

func TestRelatedGroupClickResolvesCurrentDirectory(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.Describe("51", "Old slot", 3)
	s.Describe("52", "Target", 4)
	s.DescribeFriend("52", "Same numeric id", "")
	installGroups(s, 3)
	online = &network{hidden: knownHiddenState(), ctx: t.Context(), wg: &sync.WaitGroup{}}
	old := slotByThreadID("51")
	selected = old
	renderMutualGroupsPage("Peer", []mutualGroupEntry{{GroupID: "52", Slot: old, Name: "Target"}}, 0, nil)
	sheet.rows[0].pick()
	if groups.activeThreadID() != "52" {
		t.Error("stale slot or direct ID opened instead of target group")
	}
	online.hidden.snapshot.Threads["51"] = true
	openRelatedGroup("51", "Old slot", 3, "")
	if groups.activeThreadID() != "52" {
		t.Error("newly hidden group opened from stale results")
	}
}

func TestRelatedGroupEmptyAndUnexpectedData(t *testing.T) {
	for _, raw := range []string{`{"groupRelateds":{}}`, `{"groupRelateds":{"25":[]}}`, `{"groupIdMap":{"25":[]}}`, `{"groupIds":[]}`, `[]`} {
		if list := parseMutualGroups(json.RawMessage(raw), "25", nil, nil); list == nil || len(list) != 0 {
			t.Fatalf("valid empty map: %s", raw)
		}
	}
	for _, raw := range []string{`{"groupRelateds":{"25":123}}`, `{"groupRelateds":null}`, `{"irrelevant":[42]}`, `{"groupRelateds":[]}`} {
		if list := parseMutualGroups(json.RawMessage(raw), "25", nil, nil); list != nil {
			t.Fatalf("unsupported response was treated as a count: %s", raw)
		}
	}
}

func TestRelatedGroupDelayedHeaderAfterLogout(t *testing.T) {
	testSocialState(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)
	var wg sync.WaitGroup
	entered, release := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: true}, func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-release
		return mockJSONResp(r, `{"error_code":0,"data":{"groupIds":["901"]}}`), nil
	})
	online = &network{hidden: knownHiddenState(), ctx: ctx, c: c, wg: &wg}
	requestStrangerMutualGroups(model.ID("u25"))
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("header lookup did not start")
	}
	resetPeerHeaderCaches()
	setStrangerMutualGroupsCount("25", 3)
	close(release)
	wg.Wait()
	if n, ok := strangerMutualGroupsCount("25"); !ok || n != 3 {
		t.Fatal("an older response replaced the new session's header")
	}
}
