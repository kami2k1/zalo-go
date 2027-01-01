package desktop

import (
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
)

func TestPCRemoveMemberDetachesOnlySelf(t *testing.T) {
	n := groupPolicyFixture(t, nil)
	dispatch := func(v event.GroupControl) {
		if err := n.c.Handle.Dispatch(n.ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(event.GroupControl{Type: "remove_member", GroupID: "g11", SourceID: "100", UpdateMembers: []event.EventMember{{UID: "52"}}})
	dispatch(event.GroupControl{Type: event.GroupSettingUpdate, GroupID: "11", Version: "7", GroupSetting: []byte(`{"lockSendMsg":0}`)})
	waitUntil(t, 2*time.Second, func() bool { n.activityTick(time.Now()); return policyForThread("11").groupVersion == "7" }, "missing group activity")
	if n.left("11") || selected != 0 {
		t.Fatal("removed the actor instead of the listed member")
	}
	dispatch(event.GroupControl{Type: "remove_member", GroupID: "g11", SourceID: "88", UpdateMembers: []event.EventMember{{UID: "52"}, {UID: "100"}}})
	waitUntil(t, 2*time.Second, func() bool { n.activityTick(time.Now()); return n.left("11") }, "remove_member for this account left the group visible")
	if selected == 0 || policyForThread("11").KnownGroup {
		t.Fatal("removed group retained focus or permissions")
	}
}
