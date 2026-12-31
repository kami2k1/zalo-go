package inbox

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/kami2k1/zalo-api/model"
)

// Only receipt metadata is retained, never message bodies. Keep the latest
// 50 actual unread arrivals, even when the RAM journal has rotated or newer
// history pages have been loaded. Slices published in Row snapshots are immutable.
const MaxSeenBatch = 50

type ReceiptInfo struct {
	Client    string        `json:"cmi"`
	Global    model.ID      `json:"gmi"`
	Sender    model.ID      `json:"si"`
	Dest      model.ID      `json:"di"`
	Type      model.MsgType `json:"mt"`
	St        int64         `json:"st"`
	At        int64         `json:"at"`
	Cmd       int64         `json:"cmd"`
	Timestamp int64         `json:"ts"`
}

type UnreadReceipt struct {
	ReceiptInfo
	Cursor string `json:"cursor,omitempty"`
}

func (v UnreadReceipt) Watermark() string {
	if v.Cursor != "" {
		return v.Cursor
	}
	return v.Global.String()
}

// ReceiptFromModel matches the fields in the PC sendSeen and sendDelivered
// paths. The original message ID goes on the wire even when a separate cloud
// pagination cursor is present.
func ReceiptFromModel(thread model.ID, m model.Message) ReceiptInfo {
	dest := m.IDTo
	if !strings.HasPrefix(thread.String(), "u") {
		dest = model.ID(thread.StripGroupPrefix())
	} else if dest == "" || dest == m.UIDFrom {
		dest = "0"
	}
	var meta struct {
		St, At, Cmd   *int64
		OriginMsgType model.MsgType `json:"originMsgType"`
	}
	if len(m.Raw) > 0 && len(m.Raw) < 65536 {
		_ = json.Unmarshal(m.Raw, &meta)
	}
	val := func(v *int64) int64 {
		if v == nil {
			return -1
		}
		return *v
	}
	typ := meta.OriginMsgType
	if typ == "" {
		typ = m.MsgType
	}
	if typ == "" {
		typ = model.MsgTypeText
	}
	return ReceiptInfo{m.CliMsgID, m.MsgID, m.UIDFrom, dest, typ, val(meta.St), val(meta.At), val(meta.Cmd), m.TimestampMS}
}

func (g *group) rememberUnread(v UnreadReceipt) {
	refs := g.UnreadReceipts
	for _, prev := range refs {
		if prev.Global == v.Global {
			return
		}
	}
	// Never edit the backing array of an earlier snapshot. Most arrivals
	// append in order. A delayed offline page can insert in the middle.
	i, _ := slices.BinarySearchFunc(refs, v, func(a, b UnreadReceipt) int {
		return compareMsgID(a.Global.String(), b.Global.String())
	})
	if i == 0 && len(refs) == MaxSeenBatch {
		return
	}
	if i == len(refs) {
		refs = append(refs, v)
	} else {
		next := make([]UnreadReceipt, len(refs)+1)
		copy(next, refs[:i])
		next[i] = v
		copy(next[i+1:], refs[i:])
		refs = next
	}
	g.UnreadReceipts = refs[max(0, len(refs)-MaxSeenBatch):]
}

func (s *Store) removeUnreadBefore(g *group, last string) {
	refs := g.UnreadReceipts
	if len(refs) == 0 || g.markOnly {
		return
	}
	i := 0
	for i < len(refs) && compareMsgID(refs[i].Global.String(), last) <= 0 {
		i++
	}
	if i == 0 {
		return
	}
	// When the cursor covers any of the newest 50, it also covers older
	// messages that were outside the retained batch.
	left := uint64(len(refs) - i)
	if left < g.Unread {
		s.stats.Unread -= g.Unread - left
		g.Unread = left
		g.temporaryUnread = 0
	}
	g.UnreadReceipts = refs[i:]
	if left == 0 {
		g.UnreadReceipts = nil
		g.HasMention = false
		g.LastUrgency = 0
	}
	s.change()
}

func (g *group) originalMessageID(id model.ID) model.ID {
	if g.LastID == id.String() {
		return id
	}
	for _, ref := range g.UnreadReceipts {
		if ref.Global == id {
			return id
		}
	}
	if g.LastGlobalID == id.String() && g.LastID != "" {
		return model.ID(g.LastID)
	}
	for _, ref := range g.UnreadReceipts {
		if ref.Cursor == id.String() && ref.Global != "" {
			return ref.Global
		}
	}
	return id
}

func (s *Store) removeRecalledUnread(g *group, id model.ID) {
	for i, v := range g.UnreadReceipts {
		if v.Global != id {
			continue
		}
		g.UnreadReceipts = slices.Delete(slices.Clone(g.UnreadReceipts), i, i+1)
		if g.Unread > 0 && !g.markOnly {
			g.Unread--
			s.stats.Unread--
		}
		if g.Unread == 0 {
			g.HasMention = false
			g.LastUrgency = 0
		}
		return
	}
}

// WasRecalled checks a queued acknowledgement again after the chat opened.
func (s *Store) WasRecalled(id, mid model.ID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[id]
	if !ok {
		return false
	}
	_, recalled := s.recalled[identity{i, mid}]
	return recalled
}

// SeenRetryAllowed distinguishes a directory which has not been restored yet
// from a known conversation where an old read receipt must be discarded.
func (s *Store) SeenRetryAllowed(id, mid model.ID, at int64) (known, allowed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.lookup[id]
	if !ok {
		return false, false
	}
	g := &s.groups[i]
	_, recalled := s.recalled[identity{i, mid}]
	return true, !g.Left && !g.Blocked && !g.IsE2EE && !g.LastE2EE && !recalled &&
		!g.deleted.Covers(at, mid.String()) && !s.deletedForMe(i, mid)
}
