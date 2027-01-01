package desktop

import (
	"context"
	"slices"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Only SDL touches a window's state. Each request gets a private, buffered
// reply channel so a closed window can never update a replacement for that ID.
type popoutPinState struct {
	owner   *network
	view    *groupView
	version int64
	pending bool
	reply   <-chan popoutPinReply
	cancel  context.CancelFunc
}

type popoutPinReply struct {
	board   []inbox.Message
	version int64
	ok      bool
}

func (p *popoutPinState) stop() {
	if p.cancel != nil {
		p.cancel()
	}
	p.cancel = nil
	p.reply = nil
	p.pending = false
}

func (pc *popoutChatWindow) initPins() {
	n := online
	if n == nil || n.closed.Load() || !chatAccess(pc.threadID) {
		return
	}
	pc.pins = popoutPinState{owner: n, view: groups, pending: true}
	if groups.activeThreadID() == pc.threadID && n.current == pc.threadID && groups.board != nil {
		pc.setPins(groups.board, n.version)
	}
}

func (pc *popoutChatWindow) sameSession() bool {
	return pc.pins.owner == nil || pc.pins.owner == online && pc.pins.view == groups
}

// Resolve the slot again after a directory refresh. A slot from the previous
// account or one now occupied by another thread cannot supply a timeline.
func (pc *popoutChatWindow) canDisplay() bool {
	if !pc.sameSession() || groups == nil || pc.slot < 0 || pc.slot >= len(people) || pc.slot >= len(groups.rows) {
		return false
	}
	row := groups.rows[pc.slot]
	return row.ID == pc.threadID && !row.Left && !row.Removed && chatAccess(pc.threadID)
}

func pinVersionForWindow(n *network, id model.ID) int64 {
	if pc := childChatContext; pc != nil && pc.threadID == id && pc.acceptsPins(n) {
		return pc.pins.version
	}
	return n.version
}

func (pc *popoutChatWindow) acceptsPins(n *network) bool {
	if n == nil || online != n || n.closed.Load() || pc == nil || pc.sub == nil || pc.sub.closing ||
		pc.pins.owner != n || pc.pins.view != groups || groups == nil || !chatAccess(pc.threadID) {
		return false
	}
	slot := pc.slot
	if slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != pc.threadID {
		slot = slotByThreadID(pc.threadID)
	}
	return slot >= 0 && !groups.rows[slot].Left && !groups.rows[slot].Removed
}

func (pc *popoutChatWindow) setPins(board []inbox.Message, version int64) {
	p := &pc.pins
	if version > 0 && version < p.version {
		return
	}
	p.stop()
	p.version = version
	pc.tl.board = slices.Clone(board)
	pc.tl.boardIndex = 0
	pc.tl.pinDropScroll = 0
	if len(board) == 0 {
		pc.tl.pinOpen = false
	}
	pc.sub.dirty = true
}

// Called on SDL for both the main timeline and a detached fallback GET.
// If the main window changed chat while waiting, only the requesting child
// receives the result. Otherwise returning the chat keeps the same pins.
func applyTimelinePins(n *network, id model.ID, board []inbox.Message, version int64) {
	main := n.current == id && groups.activeThreadID() == id
	pc := findPopoutChatByThreadID(id)
	if !pc.acceptsPins(n) {
		pc = nil
	}
	if version > 0 && (main && version < n.version || pc != nil && version < pc.pins.version) {
		return
	}
	if main {
		groups.board, boardIndex, n.version = board, 0, version
	}
	if pc != nil {
		pc.setPins(board, version)
	}
}

// An empty ID means all open windows after an import or reconnect. Debounce
// bursts in the next SDL tick instead of starting an HTTP request per event.
func refreshPopoutPins(n *network, id model.ID) bool {
	changed := false
	for _, pc := range popoutChats {
		if pc != nil && (id == "" || boardNormalizeThread(pc.threadID) == boardNormalizeThread(id)) && pc.acceptsPins(n) {
			pc.pins.pending = true
			changed = true
		}
	}
	return changed
}

func refreshDirectPopoutPins(n *network, ids []model.ID) bool {
	changed := false
	for _, pc := range popoutChats {
		if !pc.acceptsPins(n) {
			continue
		}
		if _, direct := cloudTargetID(pc.threadID); direct && (len(ids) == 0 || slices.Contains(ids, resolveDirectPeer(n.c, pc.threadID))) {
			pc.pins.pending = true
			changed = true
		}
	}
	return changed
}

func (pc *popoutChatWindow) pollPins() {
	p := &pc.pins
	if p.reply == nil && !p.pending {
		return
	}
	n := p.owner
	if !pc.acceptsPins(n) {
		p.stop()
		return
	}
	if screenLock.open() || connectionDown.Load() {
		return
	}
	if p.reply != nil {
		select {
		case r := <-p.reply:
			// A newer invalidation while this GET was running supersedes it.
			again := p.pending
			p.stop()
			if !again {
				if r.ok {
					applyTimelinePins(n, pc.threadID, r.board, r.version)
				}
				return
			}
			p.pending = true
		default:
			return
		}
	}
	id := pc.threadID
	if groups.activeThreadID() == id && n.current == id && groups.syncing && n.before.ID == "" && !n.newer {
		// The selected chat is already fetching the full snapshot. If the
		// main window switches away, the next tick takes over this request.
		return
	}
	p.pending = false
	if n.c == nil || n.c.Board == nil || n.ctx == nil || n.wg == nil || n.ctx.Err() != nil {
		return
	}
	c := n.c
	cloud, oa := isCloudHistorySupported(c, id)
	if oa && !isCloudOfMeThread(c, id) {
		return
	}
	ch := make(chan popoutPinReply, 1)
	ctx, cancel := context.WithTimeout(n.ctx, 12*time.Second)
	p.reply, p.cancel = ch, cancel
	n.wg.Go(func() {
		defer cancel()
		board, version, ok := loadTimelinePins(ctx, c, id, cloud, oa)
		ch <- popoutPinReply{board: board, version: version, ok: ok && ctx.Err() == nil}
		wakeUI()
	})
}
