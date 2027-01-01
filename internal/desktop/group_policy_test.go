package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func groupPolicyFixture(t *testing.T, transport func(*http.Request) (*http.Response, error)) *network {
	t.Helper()
	testSocialState(t)
	resetThreadPolicies()
	t.Cleanup(resetThreadPolicies)
	if transport == nil {
		transport = func(r *http.Request) (*http.Response, error) {
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
		}
	}
	c := newSyncP2Client(t, "100", "999", transport)
	s := inbox.NewPrivate()
	s.Describe("11", "First", 6)
	s.Describe("12", "Second", 7)
	live = true
	installGroups(s, 4)
	selected = 0
	ctx, cancel := context.WithCancel(t.Context())
	wg := &sync.WaitGroup{}
	n := startNetwork(ctx, c, wg)
	n.hidden = knownHiddenState()
	online = n
	t.Cleanup(func() {
		cancel()
		n.close()
		wg.Wait()
		_ = s.Close()
	})
	return n
}

func TestGroupRolePolicyDirectoryToUIAndSend(t *testing.T) {
	var calls atomic.Int32
	n := groupPolicyFixture(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/group/getlg/v4":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridVerMap":{"g12":"1"},"gridInfoMap":{"g11":{"name":"One","creatorId":55,"version":9007199254740993,"setting":{"lockSendMsg":1,"setTopicOnly":1},"visibility":1,"topMember":[{"id":"100","isAdmin":false}]}}}}`), nil
		case "/api/group/getmg-v2":
			calls.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridInfoMap":{"12":{"name":"Two","creatorId":56,"version":1,"setting":{"lockSendMsg":1},"topMember":[{"id":100,"isAdmin":1}]}}}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	state := directoryState.Load()
	defer directoryState.Store(state)
	setBlockSharingPolicy("11", true)
	loadGroups(n.ctx, n.c, groups.store)
	if policyForThread("11").KnownGroup {
		t.Fatal("background loader mutated the live UI map")
	}
	if !n.drainGroupPolicies() || calls.Load() != 1 {
		t.Fatalf("no policy from directory, getmg-v2=%d", calls.Load())
	}
	p := policyForThread("11")
	if !p.KnownGroup || !p.BlockSharing || p.Role != roleMember || p.Visibility != 1 || p.Setting.SetTopicOnly != 1 || !selectedSendLocked() {
		t.Fatalf("directory role missing or overwrote privacy: %+v", p)
	}
	if !chatAccess("11") || n.submit(operation{action: "send", id: "11", text: "blocked"}) || len(n.outbox) > 0 {
		t.Fatal("read-only member could enqueue a message")
	}
	selected = 1
	if p := policyForThread("12"); p.Role != roleDeputy || selectedSendLocked() {
		t.Fatalf("topMember deputy blocked: %+v", p)
	}
	n.stageGroupPolicy("11", model.GroupInfo{GroupID: "11", Name: "Summary", Raw: []byte(`{"name":"Summary","creatorId":100}`)}, 0)
	if n.drainGroupPolicies() || policyForThread("11").Role != roleMember {
		t.Fatal("summary row overwrote full settings")
	}
}

func TestGroupRolePolicyTracksControlEventsAndRejectsLateReplies(t *testing.T) {
	n := groupPolicyFixture(t, nil)
	publishVisibleGroupPolicy(&model.GroupInfo{GroupID: "g11", CreatorID: "55", AdminIDs: []model.ID{"100"}, Version: "500", Setting: model.GroupSetting{LockSendMsg: 1, SetTopicOnly: 1}}, "100")
	rightPanel.threadID = "11"
	rightPanel.admin.isAdmin = true
	before := n.groupPolicyEpoch()
	send := func(e event.GroupControl) {
		t.Helper()
		if err := n.c.Handle.Dispatch(n.ctx, e); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 2*time.Second, func() bool {
			n.activityTick(time.Now())
			return policyForThread("11").groupVersion == e.Version.String()
		}, "group event was not delivered to the composer")
	}
	send(event.GroupControl{Type: event.GroupAdminRemoved, GroupID: "g11", Version: "501", UpdateMembers: []event.EventMember{{UID: "100"}}})
	if !selectedSendLocked() || rightPanel.admin.isAdmin {
		t.Fatal("revocation did not update open panel and composer")
	}
	n.stageGroupPolicy("11", model.GroupInfo{GroupID: "11", CreatorID: "100"}, before)
	publishVisibleGroupPolicy(&model.GroupInfo{GroupID: "11", CreatorID: "100", Version: "500"}, "100")
	if n.drainGroupPolicies() || !selectedSendLocked() {
		t.Fatal("old response restored owner after revocation")
	}
	send(event.GroupControl{Type: event.GroupSettingUpdate, GroupID: "11", Version: "502", GroupSetting: []byte(`{"lockSendMsg":0}`)})
	if selectedSendLocked() || policyForThread("11").Setting.SetTopicOnly != 1 {
		t.Fatal("partial server setting cleared unrelated restrictions")
	}
	send(event.GroupControl{Type: event.GroupSettingUpdate, GroupID: "11", Version: "503", GroupSetting: []byte(`{"lockSendMsg":1}`)})
	send(event.GroupControl{Type: event.GroupAdminAdded, GroupID: "11", Version: "504", CreatorID: "100"})
	if selectedSendLocked() || !rightPanel.admin.isOwner {
		t.Fatal("owner notification without members was lost")
	}
	send(event.GroupControl{Type: event.GroupOwnerChanged, GroupID: "11", Version: "505", CreatorID: "55"})
	if !selectedSendLocked() || rightPanel.admin.isOwner {
		t.Fatal("old owner retained permission")
	}
	send(event.GroupControl{Type: event.GroupAdminAdded, GroupID: "11", Version: "506", UpdateMembers: []event.EventMember{{UID: "100"}}})
	if selectedSendLocked() || policyForThread("11").Role != roleDeputy {
		t.Fatal("new deputy did not receive permissions")
	}
	n.stageGroupPolicy("12", model.GroupInfo{CreatorID: "100"}, n.groupPolicyEpoch())
	online = &network{}
	resetThreadPolicies()
	if n.drainGroupPolicies() || policyForThread("12").KnownGroup || n.applyGroupControl(&event.GroupControl{Type: event.GroupAdminAdded, GroupID: "11", CreatorID: "100"}) {
		t.Fatal("previous account changed session permissions")
	}
}

func TestGroupRolePolicyFetchesMissingInfoOnceOnEntry(t *testing.T) {
	var reqs atomic.Int32
	n := groupPolicyFixture(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/group/getgi/v2" {
			reqs.Add(1)
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"groupId":"g11","creatorId":55,"version":"4","setting":{"lockSendMsg":1}}}`), nil
		}
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
	})
	n.connected.Store(true)
	n.schedule("11")
	for range 12 {
		n.requestUnknownGroupPolicy("11")
	}
	waitUntil(t, 2*time.Second, func() bool { n.drainGroupPolicies(); return selectedSendLocked() }, "could not hydrate empty summary")
	n.requestUnknownGroupPolicy("11")
	n.requestUnknownGroupPolicy("u11")
	if reqs.Load() != 1 {
		t.Fatalf("wanted one group request, got %d", reqs.Load())
	}
}

func TestLeaveOnlyAffectsTheMemberWhoLeft(t *testing.T) {
	n := groupPolicyFixture(t, nil)
	publishVisibleGroupPolicy(&model.GroupInfo{GroupID: "11", CreatorID: "100"}, "100")
	for _, ev := range []event.GroupControl{
		{Type: event.GroupMemberLeft, GroupID: "11", SourceID: "100", UpdateMembers: []event.EventMember{{UID: "33"}}},
		{Type: event.GroupSettingUpdate, GroupID: "11", Version: "2", GroupSetting: []byte(`{"lockSendMsg":0}`)},
	} {
		if err := n.c.Handle.Dispatch(n.ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, 2*time.Second, func() bool { n.activityTick(time.Now()); return policyForThread("11").groupVersion == "2" }, "missing ordering marker")
	if n.left("11") || selected != 0 {
		t.Fatal("removing somebody else closed the owner's conversation")
	}
	if err := n.c.Handle.Dispatch(n.ctx, event.GroupControl{Type: event.GroupMemberLeft, GroupID: "g11", SourceID: "98", UpdateMembers: []event.EventMember{{UID: "100"}}}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool { n.activityTick(time.Now()); return n.left("11") }, "did not remove departed group")
	if policyForThread("11").KnownGroup || selected == 0 {
		t.Fatal("stale membership permissions or chat survived departure")
	}
}

func TestGroupMentionDirectoryRejectsStalePermissions(t *testing.T) {
	n := groupPolicyFixture(t, nil)
	const id model.ID = "11"
	detail := func(version string, locked bool) model.GroupInfo {
		raw := []byte(`{"groupId":"11","creatorId":"500","setting":{"lockViewMember":0},"topMember":[{"id":"88","dName":"Deputy","isAdmin":true},{"id":"99","dName":"Member"}]}`)
		var g model.GroupInfo
		if err := json.Unmarshal(raw, &g); err != nil {
			t.Fatal(err)
		}
		if locked {
			g.Setting.LockViewMember = 1
		}
		g.Raw = raw
		g.Version = version
		return g
	}
	epoch := n.groupPolicyEpoch()
	n.stageGroupPolicy(id, detail("11", false), epoch)
	if len(n.mentionDirectory.lookup(id).people) != 2 {
		t.Fatal("missing initial names")
	}
	n.groupPolicyChanged(id)
	n.stageGroupPolicy(id, detail("11", false), epoch)
	if len(n.mentionDirectory.lookup(id).people) != 0 {
		t.Fatal("late response restored old member names")
	}
	epoch = n.groupPolicyEpoch()
	n.stageGroupPolicy(id, detail("13", true), epoch)
	n.drainGroupPolicies()
	n.stageGroupPolicy(id, detail("12", false), epoch)
	got := n.mentionDirectory.lookup(id)
	if !got.locked || len(got.people) != 1 || got.people[0].id != "88" || got.people[0].role != "Phó nhóm" {
		t.Fatal("older response replaced hidden roster or dropped topMember role")
	}
	n.forgetGroupPolicy(id)
	n.stageGroupPolicy(id, detail("15", false), epoch)
	if len(n.mentionDirectory.lookup(id).people) != 0 {
		t.Fatal("late response restored member list after leave")
	}
}
