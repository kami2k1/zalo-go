package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

type activityEvent struct {
	membershipMS int64
	groupControl *event.GroupControl
	peers        []model.ID
	id, mid      model.ID
	uid          model.ID
	cliID        string
	name         string
	action       string
	isGroup      bool
	isPC         bool
	kind         byte
}

type typingPeer struct {
	UID       model.ID
	Name      string
	IsGroup   bool
	IsPC      bool
	Action    string
	ExpiresAt time.Time
}

const (
	composing byte = iota + 1
	clearTyping
	delivered
	readByPeer
	leftGroup
	rejoined
	newName
	echoConfirmed
	groupPermissions
	groupPeerMembership
)

type activityState struct {
	byMessage      map[receiptKey]receiptDetail
	ledger         outboxLedger
	events         chan activityEvent
	unbind         []func()
	typing         model.ID
	until          time.Time
	typingByThread map[model.ID][]typingPeer
	receipts       map[model.ID]activityEvent
}

func activityID(id model.ID, group bool) model.ID {
	if id == "" || id == "0" {
		return ""
	}
	if group || strings.HasPrefix(id.String(), "g") {
		return model.ID(id.StripGroupPrefix())
	}
	return model.ID("u" + strings.TrimPrefix(id.String(), "u"))
}

func (n *network) stopActivity() {
	if n == nil {
		return
	}
	for _, off := range n.activity.unbind {
		if off != nil {
			off()
		}
	}
	n.activity.unbind = nil
}

func (n *network) listenActivity() {
	if n == nil || n.c == nil {
		return
	}
	n.stopActivity()
	a := &n.activity
	a.events = make(chan activityEvent, 128)
	if groups != nil && groups.store != nil {
		n.ensureCloudOfMe(groups.store)
	}
	offer := func(ev activityEvent) {
		if ev.id == "" || len(ev.id) > 128 || len(ev.mid) > 128 || len(ev.cliID) > 128 {
			return
		}
		select {
		case a.events <- ev:
		default:
		}
	}
	self := n.c.SelfID()
	resolveDirect := func(id model.ID) model.ID {
		send2Me := cloudOfMeUID(n.c)
		if send2Me != "" && (id == "" || id == "0" || id == self || id == send2Me) {
			return activityID(send2Me, false)
		}
		return activityID(id, false)
	}
	a.unbind = append(a.unbind, n.c.Handle.OnTyping(func(_ context.Context, v event.Typing) {
		send2Me := cloudOfMeUID(n.c)
		if v.UID == self || v.UID == "0" || (send2Me != "" && v.UID == send2Me) {
			return
		}
		isGroup := v.IsGroup || v.GroupID != ""
		id := activityID(v.UID, false)
		if isGroup {
			id = activityID(v.GroupID, true)
		}
		act := strings.ToLower(strings.TrimSpace(v.Action))
		if act == "" {
			act = "typing"
		}
		offer(activityEvent{
			id:      id,
			uid:     model.ID(strings.TrimPrefix(strings.TrimSpace(v.UID.String()), "u")),
			isGroup: isGroup,
			isPC:    v.IsPC,
			action:  act,
			kind:    composing,
		})
	}))
	a.unbind = append(a.unbind, n.c.Handle.OnDelivered(func(_ context.Context, v event.Delivered) {
		if v.GlobalOnly || v.MsgID == "" && v.CliMsgID == "" {
			return
		}
		id := activityID(v.ConvID, true)
		if !v.IsGroup && !strings.HasPrefix(v.ConvID.String(), "g") {
			id = resolveDirect(v.ConvID)
		}
		offer(activityEvent{
			id:    id,
			kind:  delivered,
			mid:   v.MsgID,
			cliID: v.CliMsgID,
			peers: slices.Clone(v.DeliveredUIDs[:min(512, len(v.DeliveredUIDs))]),
		})
	}))
	a.unbind = append(a.unbind, n.c.Handle.OnSeen(func(_ context.Context, v event.Seen) {
		if v.GlobalOnly || v.MsgID == "" && v.CliMsgID == "" {
			return
		}
		id := activityID(v.ConvID, true)
		if !v.IsGroup && !strings.HasPrefix(v.ConvID.String(), "g") {
			id = resolveDirect(v.ConvID)
		}
		offer(activityEvent{
			id:    id,
			kind:  readByPeer,
			mid:   v.MsgID,
			cliID: v.CliMsgID,
			peers: slices.Clone(v.SeenUIDs[:min(512, len(v.SeenUIDs))]),
		})
	}))
	a.unbind = append(a.unbind, n.c.Handle.OnMessage(func(_ context.Context, v event.Message) {
		if v.MsgType.IsHistoryControl() {
			return
		}
		send2Me := cloudOfMeUID(n.c)
		target := v.UIDFrom
		if v.IsSelf {
			target = v.IDTo
			if send2Me != "" && (target == "" || target == "0" || target == self) {
				target = send2Me
			}
		}
		tid := activityID(target, false)
		if tid == "" {
			return
		}
		if send2Me != "" && target == send2Me {
			offer(activityEvent{id: tid, kind: newName, name: cloudOfMeTitle})
		}
		if (v.IsSelf || (send2Me != "" && target == send2Me)) && v.MsgID != "" {
			offer(activityEvent{id: tid, kind: echoConfirmed, mid: v.MsgID, cliID: v.CliMsgID})
		} else if !v.IsSelf {
			offer(activityEvent{id: tid, uid: model.ID(strings.TrimPrefix(strings.TrimSpace(v.UIDFrom.String()), "u")), kind: clearTyping})
		}
	}))
	a.unbind = append(a.unbind, n.c.Handle.OnGroupMessage(func(_ context.Context, v event.GroupMessage) {
		if v.MsgType.IsHistoryControl() {
			return
		}
		tid := activityID(v.GroupID, true)
		if tid == "" {
			return
		}
		if !v.IsSelf {
			offer(activityEvent{id: tid, uid: model.ID(strings.TrimPrefix(strings.TrimSpace(v.UIDFrom.String()), "u")), isGroup: true, kind: clearTyping})
			return
		}
		if v.MsgID == "" {
			return
		}
		offer(activityEvent{id: tid, kind: echoConfirmed, mid: v.MsgID, cliID: v.CliMsgID})
	}))
	a.unbind = append(a.unbind, n.c.Handle.OnGroupControl(func(_ context.Context, v event.GroupControl) {
		id := activityID(v.GroupID, true)
		if !validID(id) {
			return
		}
		kind := byte(0)
		var ctrl *event.GroupControl
		switch v.Type {
		case event.GroupSettingUpdate, event.GroupAdminAdded, event.GroupAdminRemoved, event.GroupOwnerChanged:
			kind = groupPermissions
			v.Raw = nil
			v.GroupSetting = cloneBoundedRaw(v.GroupSetting)
			v.UpdateMembers = slices.Clone(v.UpdateMembers)
			ctrl = &v
		case event.GroupDispersed:
			kind = leftGroup
		case event.GroupRenamed, "update":
			if v.GroupName != "" {
				offer(activityEvent{id: id, kind: newName, name: v.GroupName})
			}
			return
		case event.GroupMemberLeft, event.GroupMemberRemoved, event.GroupMemberBlocked, event.GroupMemberKicked, event.GroupMemberAdded, event.GroupMemberJoined:
			if len(v.UpdateMembers) == 0 {
				return
			}
			for _, person := range v.UpdateMembers {
				if person.UID == self {
					kind = leftGroup
					if v.Type == event.GroupMemberAdded || v.Type == event.GroupMemberJoined {
						kind = rejoined
					}
					break
				}
			}
			// sourceId is the actor, not the member who left. A group
			// leader removing another user must keep their own conversation.
			if kind != leftGroup && n.peerExtras.hasEntries() {
				// A membership update to somebody else only affects existing
				// profile cards. Never block the stream on their presentation.
				ctrl = &event.GroupControl{GroupID: id, Type: v.Type, Version: v.Version, Timestamp: v.Timestamp}
				for _, m := range v.UpdateMembers {
					if m.UID != self && validID(m.UID) {
						ctrl.UpdateMembers = append(ctrl.UpdateMembers, event.EventMember{UID: m.UID})
					}
				}
				if kind == 0 && len(ctrl.UpdateMembers) > 0 {
					offer(activityEvent{id: id, kind: groupPeerMembership, groupControl: ctrl})
					wakeUI()
					return
				}
			}
		}
		if kind != 0 {
			var at int64
			if !v.Timestamp.IsZero() {
				at = v.Timestamp.UnixMilli()
			}
			var done <-chan struct{}
			if n.ctx != nil {
				done = n.ctx.Done()
			}
			select {
			case a.events <- activityEvent{id: id, kind: kind, groupControl: ctrl, membershipMS: at}:
				wakeUI()
			case <-done:
			}
		}
	}))
}

func (n *network) resolveTypingPeerName(uid model.ID) string {
	bare := model.ID(strings.TrimPrefix(strings.TrimSpace(uid.String()), "u"))
	if bare == "" || bare == "0" {
		return ""
	}
	if n != nil && n.senders.entries != nil {
		if entry, ok := n.senders.entries[bare]; ok && strings.TrimSpace(entry.person.name) != "" {
			return contactAliases.resolveName(bare, strings.TrimSpace(entry.person.name))
		}
	}
	if groups != nil {
		want := model.ID("u" + bare.String())
		for i, r := range groups.rows {
			if r.Direct && r.ID == want {
				name := strings.TrimSpace(r.Name)
				if i < len(people) && strings.TrimSpace(people[i].name) != "" {
					name = strings.TrimSpace(people[i].name)
				}
				if name != "" {
					return contactAliases.resolveName(bare, name)
				}
			}
		}
	}
	if alias := strings.TrimSpace(contactAliases.resolveName(bare, "")); alias != "" {
		return alias
	}
	return ""
}

func (n *network) syncTypingMirrors(now time.Time) {
	if n == nil {
		return
	}
	a := &n.activity
	if len(a.typingByThread[n.current]) > 0 {
		a.typing = n.current
	} else if len(a.typingByThread) > 0 || !a.until.IsZero() && !now.Before(a.until) {
		a.typing = ""
	}
	var earliest time.Time
	for _, list := range a.typingByThread {
		for _, tp := range list {
			if !tp.ExpiresAt.IsZero() && (earliest.IsZero() || tp.ExpiresAt.Before(earliest)) {
				earliest = tp.ExpiresAt
			}
		}
	}
	a.until = earliest
}

func (n *network) clearThreadTyping(threadID, uid model.ID) bool {
	if n == nil || threadID == "" {
		return false
	}
	a := &n.activity
	removed := false
	bare := model.ID(strings.TrimPrefix(strings.TrimSpace(uid.String()), "u"))
	if list := a.typingByThread[threadID]; len(list) > 0 {
		if bare == "" {
			delete(a.typingByThread, threadID)
			removed = true
		} else {
			kept := list[:0]
			for _, tp := range list {
				if tp.UID == bare {
					removed = true
					continue
				}
				kept = append(kept, tp)
			}
			if len(kept) == 0 {
				delete(a.typingByThread, threadID)
			} else {
				a.typingByThread[threadID] = kept
			}
		}
	}
	if a.typing == threadID && len(a.typingByThread[threadID]) == 0 {
		a.typing = ""
		removed = true
	}
	n.syncTypingMirrors(time.Now())
	return removed
}

func (n *network) typingPeers(threadID model.ID, now time.Time) []typingPeer {
	if n == nil || threadID == "" {
		return nil
	}
	a := &n.activity
	list := a.typingByThread[threadID]
	if len(list) == 0 {
		if a.typing == threadID && (a.until.IsZero() || now.Before(a.until)) {
			return []typingPeer{{
				UID:       model.ID(strings.TrimPrefix(threadID.String(), "u")),
				IsGroup:   !strings.HasPrefix(threadID.String(), "u"),
				Action:    "typing",
				ExpiresAt: a.until,
			}}
		}
		return nil
	}
	var out []typingPeer
	for _, tp := range list {
		if tp.ExpiresAt.IsZero() || now.Before(tp.ExpiresAt) {
			out = append(out, tp)
		}
	}
	return out
}

func (n *network) nextTypingExpiry() time.Time {
	if n == nil {
		return time.Time{}
	}
	a := &n.activity
	var earliest time.Time
	for _, list := range a.typingByThread {
		for _, tp := range list {
			if !tp.ExpiresAt.IsZero() && (earliest.IsZero() || tp.ExpiresAt.Before(earliest)) {
				earliest = tp.ExpiresAt
			}
		}
	}
	if earliest.IsZero() && a.typing != "" && !a.until.IsZero() {
		return a.until
	}
	return earliest
}

func formatTypingPeersLabel(peers []typingPeer) (text string, isFile bool) {
	if len(peers) == 0 {
		return "", false
	}
	fileAction := false
	for _, tp := range peers {
		if strings.EqualFold(tp.Action, "fsending") {
			fileAction = true
			break
		}
	}
	verb := "đang soạn tin..."
	verbCap := "Đang soạn tin..."
	if fileAction {
		verb = "đang gửi file..."
		verbCap = "Đang gửi file..."
	}
	isGroup := peers[0].IsGroup
	if !isGroup {
		return verbCap, fileAction
	}
	var names []string
	for _, tp := range peers {
		if nm := strings.TrimSpace(tp.Name); nm != "" {
			names = append(names, nm)
		}
	}
	switch {
	case len(names) == 0:
		return verbCap, fileAction
	case len(peers) == 1:
		return names[0] + " " + verb, fileAction
	case len(peers) == 2 && len(names) >= 2:
		return names[0] + ", " + names[1] + " " + verb, fileAction
	default:
		others := len(peers) - 1
		if others <= 0 {
			return names[0] + " " + verb, fileAction
		}
		return names[0] + " và " + itoaSmall(others) + " người khác " + verb, fileAction
	}
}

func itoaSmall(n int) string {
	if n <= 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// PC z_tptm governs received indicators only. Outgoing typing is a
// separate privacy choice and must not change when this row is clicked.
func (s *settingsModalState) toggleIncomingTyping() {
	s.prefs.HideIncomingTyping = !s.prefs.HideIncomingTyping
	if n := online; n != nil && s.prefs.HideIncomingTyping {
		n.activity.typingByThread = nil
		n.activity.typing = ""
		n.activity.until = time.Time{}
	}
	saveSettingsModalPrefs()
	wakeUI()
}

func typingIndicatorForThread(threadID model.ID, now time.Time) (text string, isFile bool, peers []typingPeer) {
	if online == nil || threadID == "" || settingsUI.prefs.HideIncomingTyping {
		return "", false, nil
	}
	peers = online.typingPeers(threadID, now)
	if len(peers) == 0 {
		return "", false, nil
	}
	text, isFile = formatTypingPeersLabel(peers)
	return text, isFile, peers
}

func (n *network) activityTick(now time.Time) bool {
	n.ensureOutboxLoaded()
	a := &n.activity
	changed := false
	ledgerDirty := false
	if a.typing != "" && len(a.typingByThread) == 0 && !a.until.IsZero() && !now.Before(a.until) {
		a.typing = ""
		a.until = time.Time{}
		changed = true
	}
	for tid, list := range a.typingByThread {
		kept := list[:0]
		for _, tp := range list {
			if !tp.ExpiresAt.IsZero() && !now.Before(tp.ExpiresAt) {
				changed = true
				continue
			}
			kept = append(kept, tp)
		}
		if len(kept) == 0 {
			delete(a.typingByThread, tid)
		} else {
			a.typingByThread[tid] = kept
		}
	}
drain:
	for range 64 {
		select {
		case v := <-a.events:
			switch v.kind {
			case composing:
				if settingsUI.prefs.HideIncomingTyping {
					continue
				}
				if a.typingByThread == nil {
					a.typingByThread = make(map[model.ID][]typingPeer)
				}
				if _, exists := a.typingByThread[v.id]; !exists && len(a.typingByThread) >= 64 {
					for k := range a.typingByThread {
						delete(a.typingByThread, k)
						break
					}
				}
				uid := v.uid
				if uid == "" {
					uid = model.ID(strings.TrimPrefix(v.id.String(), "u"))
				}
				name := v.name
				if name == "" {
					name = n.resolveTypingPeerName(uid)
				}
				act := v.action
				if act == "" {
					act = "typing"
				}
				entry := typingPeer{
					UID:       uid,
					Name:      name,
					IsGroup:   v.isGroup || !strings.HasPrefix(v.id.String(), "u"),
					IsPC:      v.isPC,
					Action:    act,
					ExpiresAt: now.Add(4 * time.Second),
				}
				list := a.typingByThread[v.id]
				updated := false
				for idx := range list {
					if list[idx].UID == entry.UID {
						if list[idx].Name != entry.Name || list[idx].Action != entry.Action {
							changed = true
						}
						list[idx] = entry
						updated = true
						break
					}
				}
				if !updated {
					if len(list) >= 16 {
						list = list[1:]
					}
					list = append(list, entry)
					changed = true
				}
				a.typingByThread[v.id] = list
				if v.id == n.current && a.typing != v.id {
					changed = true
				}
			case clearTyping:
				if n.clearThreadTyping(v.id, v.uid) {
					changed = true
				}
			case echoConfirmed:
				if n.reconcileServerLocked(v.id, v.mid, v.cliID, deliverySent, nil, 0) {
					ledgerDirty = true
				}
				if v.cliID != "" {
					for {
						i := n.findOutbox(v.cliID, v.cliID, v.id)
						if i < 0 {
							break
						}
						p := n.outbox[i]
						if p.op.clientID != "" && p.op.clientID != v.cliID {
							n.reconcileServerLocked(v.id, v.mid, p.op.clientID, deliverySent, nil, 0)
						}
						n.outbox = slices.Delete(n.outbox, i, i+1)
						ledgerDirty = true
						changed = true
					}
				}
				if v.id == n.current {
					changed = true
				}
			case delivered, readByPeer:
				if v.mid == "" && v.cliID != "" {
					v.mid = n.reconciledServerID(v.id, v.cliID)
				}
				if v.mid == "" {
					if n.recordReceipt(v.id, "", v.cliID, v.kind, v.peers) {
						changed = true
					}
					continue
				}
				st := deliveryDelivered
				if v.kind == readByPeer {
					st = deliverySeen
				}
				if n.reconcileServerLocked(v.id, v.mid, v.cliID, st, v.peers, v.kind) {
					ledgerDirty = true
				}
				if v.cliID != "" {
					if i := n.findOutbox(v.cliID, v.cliID, v.id); i >= 0 {
						n.outbox = slices.Delete(n.outbox, i, i+1)
						ledgerDirty = true
						changed = true
					}
				}
				a.trackReceipt(v)
				v.peers = nil
				if a.receipts == nil {
					a.receipts = map[model.ID]activityEvent{}
				}
				if prev := a.receipts[v.id]; prev.mid == v.mid && prev.kind >= v.kind {
					continue
				}
				if len(a.receipts) >= 4096 {
					clear(a.receipts)
				}
				a.receipts[v.id] = v
				if v.id == n.current {
					changed = true
				}
			case groupPermissions:
				if n.applyGroupControl(v.groupControl) {
					changed = true
				}
			case groupPeerMembership:
				if n.applyPeerMembership(v.groupControl) {
					changed = true
				}
			case leftGroup, rejoined:
				if n != online || !n.membership.accept(v.id, v.kind == rejoined, v.membershipMS) {
					continue
				}
				if v.kind == leftGroup {
					markLeft(v.id)
				} else if groups != nil && groups.store != nil {
					dismissGroupDeparture(v.id)
					n.forgetGroupPolicy(v.id)
					groups.store.SetLeft(v.id, false)
					n.applyPeerMembership(v.groupControl)
				}
				changed = true
			case newName:
				if groups != nil && groups.store != nil {
					groups.store.Describe(v.id, v.name, 0)
				}
				changed = true
			}
		default:
			break drain
		}
	}
	n.syncTypingMirrors(now)
	if ledgerDirty && n.archive != nil {
		_ = n.saveOutbox()
	}
	return changed
}

func (n *network) receipt(id model.ID, mid string) string {
	if n == nil || mid == "" {
		return ""
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(id)
	k := receiptKey{tid, model.ID(mid)}
	best := deliveryNone
	if rec, ok := n.activity.ledger.byServer[k]; ok && rec.State > best {
		best = rec.State
	}
	if r, ok := n.activity.byMessage[k]; ok {
		if r.seen && deliverySeen > best {
			best = deliverySeen
		} else if deliveryDelivered > best {
			best = deliveryDelivered
		}
	}
	if ev := n.activity.receipts[tid]; ev.mid.String() == mid {
		if ev.kind == readByPeer && deliverySeen > best {
			best = deliverySeen
		} else if ev.kind == delivered && deliveryDelivered > best {
			best = deliveryDelivered
		}
	}
	return deliveryLabel(best)
}

func (n *network) left(id model.ID) bool {
	return groups != nil && groups.store != nil && groups.store.Left(id)
}
