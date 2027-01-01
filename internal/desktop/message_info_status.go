package desktop

import (
	"context"
	"encoding/json"
	"slices"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The background status request and the message detail popup have distinct
// group size limits in PC (385819–385860 and 814655–814664).
func groupReceiptsAllowed(cfg zalo.ChatDisplayConfig, community bool, count int, detail bool) bool {
	if cfg.CommunityEnabled && (community || count > cfg.CommunityThreshold) {
		return false
	}
	return detail && cfg.CommunityEnabled || count <= cfg.MaxGroupSeen
}

func canShowReceiptPeers(n *network, row inbox.Row) bool {
	if row.Left || row.Removed || row.IsOA {
		return false
	}
	if row.Direct {
		return true
	}
	var c *zalo.Client
	if n != nil {
		c = n.c
	}
	if !groupReceiptsAllowed(c.ChatDisplayConfig(), row.IsCommunity, row.Members, true) {
		return false
	}
	policy := policyForThread(row.ID)
	return policy.Setting.LockViewMember == 0 || isAdminRole(policy.Role)
}

func messageReceiptDetail(n *network, row inbox.Row, m inbox.Message) receiptDetail {
	if n == nil || !m.Self || m.HasProvisionalID() || !validID(model.ID(m.ID)) || !canShowReceiptPeers(n, row) {
		return receiptDetail{}
	}
	tid := normalizeOutboxThread(row.ID)
	d, ok := n.activity.byMessage[receiptKey{tid, model.ID(m.ID)}]
	if !ok && tid != row.ID {
		d = n.activity.byMessage[receiptKey{row.ID, model.ID(m.ID)}]
	}
	out := receiptDetail{seen: d.seen, peers: make(map[model.ID]byte, len(d.peers))}
	for id, level := range d.peers {
		if validID(id) && (!row.Direct || normalizeUserID(row.ID) == id) {
			out.peers[id] = level
		}
	}
	for _, id := range n.threadWatermarkSeenPeers(tid, m) {
		if validID(id) && (!row.Direct || normalizeUserID(row.ID) == id) {
			out.peers[id] = readByPeer
		}
	}
	return out
}

type messageStatusResult struct {
	maxDelivered, maxSeen string
	seenPeers             map[model.ID]string
	levels                map[model.ID]byte
	info                  *model.GroupInfo
	restricted            bool
}

// An empty mid requests thread cursors. Otherwise filter each member's own
// cursor against the selected message, never against a group-wide maximum.
func queryMessageStatus(ctx context.Context, c *zalo.Client, tid model.ID, direct bool, mid string) *messageStatusResult {
	if c == nil || tid == "" || (mid != "" && !validID(model.ID(mid))) {
		return nil
	}
	self := c.SelfID()
	result := &messageStatusResult{seenPeers: make(map[model.ID]string), levels: make(map[model.ID]byte)}
	consume := func(raw json.RawMessage, thread model.ID, ids []model.ID) {
		allow := make(map[model.ID]bool, len(ids))
		for _, uid := range ids {
			allow[uid] = true
		}
		if mid != "" {
			readStatus(raw, thread, mid, allow, result.levels)
			return
		}
		d, s, peers := extractStatusWatermarks(raw, thread, allow, self)
		if result.maxDelivered == "" || reachedMessage(d, result.maxDelivered) {
			result.maxDelivered = d
		}
		if result.maxSeen == "" || reachedMessage(s, result.maxSeen) {
			result.maxSeen = s
		}
		for uid, id := range peers {
			result.seenPeers[uid] = id
		}
	}
	if direct {
		peer := resolveDirectPeer(c, tid)
		if !validID(peer) || peer == self {
			return nil
		}
		st, err := c.Message.GetStatus(ctx, peer, "", "")
		if err != nil || st == nil {
			return nil
		}
		consume(st.Raw, peer, []model.ID{peer})
		return result
	}
	if c.Group == nil {
		return nil
	}
	info, err := c.Group.GetInfo(ctx, tid)
	if err != nil || info == nil || info.GroupID.StripGroupPrefix() != tid.StripGroupPrefix() {
		return nil
	}
	members := groupMemberSet(info)
	for _, p := range info.CurrentMems {
		if validID(p.UID) {
			members[p.UID] = true
		}
	}
	if !groupReceiptsAllowed(c.ChatDisplayConfig(), info.Type == groupTypeCommunity, max(info.TotalMember, len(members)), mid != "") ||
		info.Setting.LockViewMember != 0 && !resolveGroupRole(info, self).isAdmin() {
		return &messageStatusResult{restricted: true}
	}
	result.info = info
	delete(members, self)
	ids := make([]model.ID, 0, len(members))
	for uid := range members {
		ids = append(ids, uid)
	}
	slices.Sort(ids)
	for part := range slices.Chunk(ids, 100) {
		raw, err := c.Group.GetMemberStatus(ctx, tid, part)
		if err != nil {
			return nil
		}
		consume(raw, tid, part)
	}
	return result
}
