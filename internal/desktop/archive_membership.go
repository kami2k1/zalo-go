package desktop

import (
	"github.com/kami2k1/zalo-api/model"
	"maps"
)

const membershipPrefKey = "group-membership/v1"

func (a *archive) MembershipChanges() map[model.ID]bool {
	a.membershipMu.Lock()
	defer a.membershipMu.Unlock()
	return maps.Clone(a.membership)
}

func (a *archive) SaveMembership(id model.ID, left bool) {
	a.membershipMu.Lock()
	defer a.membershipMu.Unlock()
	if a.membership == nil {
		a.membership = make(map[model.ID]bool)
	}
	if v, ok := a.membership[id]; ok && v == left {
		return
	}
	a.membership[id] = left
	// QueueSetting seals a snapshot before returning. SQLite runs on the
	// archive worker, including when a group is left from the UI thread.
	if err := a.QueueSetting(membershipPrefKey, a.membership); err != nil {
		a.failed.Store(true)
	}
}
