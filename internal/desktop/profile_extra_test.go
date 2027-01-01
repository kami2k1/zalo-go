package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const peerExtraFixture = `{"error_code":0,"data":{"groupIds":["g101","101",9007199254740993,"u101","102"],"photos":["https://photo.zadn.vn/a","https://photo.zadn.vn/b","https://photo.zadn.vn/c","https://photo.zadn.vn/d","https://photo.zadn.vn/e"]}}`

func TestPeerExtraStrictResponseAndOwner(t *testing.T) {
	for _, s := range []string{`null`, `[]`, `{"userId":"28","groupIds":["101"]}`, `{"groupRelateds":{"25":["101"]}}`, `{"groupIds":{"25":[100]}}`, `{"groupIds":"broken"}`, `{"groupIds":[],"uid":"u0"}`, `{"25":{"groupIds":["42"]}}`} {
		if v, err := decodePeerExtra(json.RawMessage(s), "25"); err == nil || v.groups != nil || v.photos != nil {
			t.Errorf("invalid profile interpreted as a count or unrelated photos: %s", s)
		}
	}
	for _, s := range []string{`{}`, `{"data":"{\"groupIds\":[]}"}`, `{"groupIds":null}`, `{"photos":[]}`} {
		if v, err := decodePeerExtra(json.RawMessage(s), "25"); err != nil || v.groups == nil || len(v.groups) != 0 {
			t.Errorf("valid empty profile: %s", s)
		}
	}
	v, err := decodePeerExtra(json.RawMessage(peerExtraFixture), "25")
	if err != nil || len(v.groups) != 3 || v.groups[0].GroupID != "101" || v.groups[1].GroupID != "9007199254740993" || v.groups[2].GroupID != "102" || len(v.photos) != 4 || v.card.photos[2] != "https://photo.zadn.vn/c" {
		t.Fatal("profile ID precision, ordering or photo limits changed")
	}
}

func TestPeerExtraJoinsRequestsAndKeepsPrivateCopies(t *testing.T) {
	testSocialState(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)
	var count atomic.Int32
	gate, started := make(chan struct{}), make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(gate) })
	c := newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: true}, func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.URL.Path != "/api/social/profile/extra" {
			t.Error("unexpected profile request")
		}
		if count.Add(1) == 1 {
			close(started)
			select {
			case <-gate:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
		}
		return mockJSONResp(req, peerExtraFixture), nil
	})
	n := &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: "u25"}
	online = n
	now := time.Now()
	requestStrangerMutualGroups("u25")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("header did not request metadata")
	}
	n.friendCardExtra("u25", now)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			got, err := n.peerExtras.get(t.Context(), c, "25", now)
			if err != nil || len(got.groups) != 3 || len(got.photos) != 4 || got.groups[0].GroupID != "101" || got.photos[0].Thumb != "https://photo.zadn.vn/a" {
				t.Errorf("lost profile data in reader %d", i)
				return
			}
			got.groups[0].GroupID = "19"
			got.photos[0].Thumb = "mutated"
		})
	}
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := n.peerExtras.get(cancelCtx, c, "25", now); !errors.Is(err, context.Canceled) {
		t.Fatal("a closed waiter used an active profile")
	}
	release.Do(func() { close(gate) })
	wg.Wait()
	n.wg.Wait()
	if !n.friendCards.poll(now) || n.friendCards.entries["u25"].photos[1] != "https://photo.zadn.vn/b" {
		t.Fatal("card did not share profile response")
	}
	rp := &rightPanelState{threadID: "u25"}
	rp.loadMutualAsync(0, inbox.Row{ID: "u25", Direct: true})
	n.wg.Wait()
	select {
	case r := <-rp.mutualCh:
		if r.err != "" || len(r.items) != 3 || r.items[0].GroupID != "101" {
			t.Fatal("panel received the wrong items")
		}
	default:
		t.Fatal("panel did not complete")
	}
	if count.Load() != 1 {
		t.Errorf("duplicate fetches across 4 views: %d", count.Load())
	}
	if _, err := n.peerExtras.get(t.Context(), c, "25", now.Add(6*time.Minute)); err != nil || count.Load() != 2 {
		t.Fatal("did not refresh stale profile")
	}
}

func TestPeerExtraMembershipAndBatchedUpdates(t *testing.T) {
	testSocialState(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)
	oldRP := rightPanel
	t.Cleanup(func() { rightPanel = oldRP })
	var calls atomic.Int32
	c := newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: true}, func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return mockJSONResp(req, peerExtraFixture), nil
	})
	n := &network{c: c, ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
	online = n
	now := time.Now()
	for _, id := range []model.ID{"25", "26"} {
		if _, err := n.peerExtras.get(t.Context(), c, id, now); err != nil {
			t.Fatal(err)
		}
	}
	requestStrangerMutualGroups("25")
	n.wg.Wait()
	rightPanel = &rightPanelState{threadID: "u25", mutualKnown: true}
	social = &socialDialog{mode: "profile", target: "25", mutualLoaded: true, slot: -1}
	n.refreshPeerGroups(map[model.ID][]model.ID{"25": {"42", "g43", "42", "u25"}, "27": {"1"}})
	if len(n.peerExtras.entries) != 2 || len(social.mutualGroups) != 2 || len(rightPanel.mutualSource) != 2 {
		t.Fatal("directory update changed the wrong peer or missed an open view")
	}
	if count, ok := strangerMutualGroupsCount("25"); !ok || count != 2 {
		t.Fatal("header did not reflect directory updates")
	}
	get := func(uid model.ID) []model.ID {
		x, err := n.peerExtras.get(t.Context(), c, uid, now)
		if err != nil || len(x.photos) != 4 || x.card.expires != now.Add(peerMutualGroupsTTL) {
			t.Fatal("group refresh replaced photos or TTL")
		}
		ids := make([]model.ID, 0, len(x.groups))
		for _, g := range x.groups {
			ids = append(ids, g.GroupID)
		}
		return ids
	}
	if !slices.Equal(get("25"), []model.ID{"42", "43"}) || len(get("26")) != 3 {
		t.Fatal("unrelated member changed")
	}
	for _, typ := range []event.GroupEventType{event.GroupMemberRemoved, event.GroupMemberJoined} {
		if !n.applyPeerMembership(&event.GroupControl{Type: typ, SourceID: "26", GroupID: "g42", UpdateMembers: []event.EventMember{{UID: "25"}}}) {
			t.Fatal("missing membership update")
		}
		if slices.Contains(get("25"), "42") != (typ == event.GroupMemberJoined) || len(get("26")) != 3 {
			t.Fatal("actor was used as member")
		}
	}
	n.removePeerGroup("42")
	if !slices.Equal(get("25"), []model.ID{"43"}) || calls.Load() != 2 {
		t.Fatal("departed group still present or redundant network lookup")
	}
	n.refreshPeerGroups(map[model.ID][]model.ID{"25": {}})
	if len(get("25")) != 0 || len(get("26")) != 3 {
		t.Fatal("explicit empty group map ignored")
	}
}

func TestPeerGroupsDisabledAndHiddenAreNotShown(t *testing.T) {
	testSocialState(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)
	var count atomic.Int32
	handler := func(req *http.Request) (*http.Response, error) {
		count.Add(1)
		return mockJSONResp(req, peerExtraFixture), nil
	}
	n := &network{c: newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsFriendList: true}, handler), ctx: t.Context(), wg: &sync.WaitGroup{}, hidden: knownHiddenState()}
	online = n
	row := inbox.Row{ID: "u25", Direct: true, Friend: true}
	rp := rightPanelState{mutualKnown: true, mutualSource: []mutualGroupItem{{GroupID: "150"}}}
	if label, _ := rp.mutualAction(row); label != "" {
		t.Fatal("friend-center switch enabled profile groups")
	}
	requestStrangerMutualGroups(row.ID)
	rp.loadMutualAsync(0, row)
	n.wg.Wait()
	if count.Load() != 0 {
		t.Fatal("disabled profile made a group request")
	}
	n.c = newSocialClientWithDisplay(t, zalo.ChatDisplayConfig{CommonGroupsProfile: true}, handler)
	if label, invite := rp.mutualAction(row); label != "1 nhóm chung" || invite {
		t.Fatal("visible group action missing")
	}
	n.hidden.snapshot.Threads["150"] = true
	if label, _ := rp.mutualAction(row); label != "" {
		t.Fatal("all-hidden membership exposed")
	}
	rp.mutualSource = []mutualGroupItem{}
	if label, invite := rp.mutualAction(row); label != "Thêm vào nhóm" || !invite {
		t.Fatal("friend with empty list has no invite")
	}
	row.Friend = false
	if label, _ := rp.mutualAction(row); label != "" {
		t.Fatal("stranger was shown a zero-count row")
	}
	for _, id := range []model.ID{"777", "u0", "g25"} {
		requestStrangerMutualGroups(id)
	}
	n.wg.Wait()
	if count.Load() != 0 {
		t.Fatal("wrong profile lookup")
	}
}
