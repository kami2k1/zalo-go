package desktop

import (
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The SDL thread owns the hit list for each rendered window. A child chat
// can have focus even while the main window is hidden in the tray.
type chatReadView struct {
	slot        int
	row         inbox.Row
	hits        []messageHit
	reactions   []messageHit
	low, bottom int
	suggestions shellRect
	latest      bool
}

// Reopening a saved tab must not acknowledge the first live/offline
// arrival before the user has interacted with that conversation.
func restoreChatSelection(slot int) {
	if online == nil || groups == nil || slot < 0 || slot >= len(groups.rows) {
		return
	}
	id := groups.rows[slot].ID
	choose(slot)
	if selected == slot && online.current == id && online.restore == "" {
		online.passiveRestore = id
	}
}

func acknowledgeRestoredChatAt(x, y int) {
	if online == nil || online.passiveRestore == "" || online.passiveRestore != online.current || !mainChatExposed() {
		return
	}
	if x >= chatLeft() && x < split() && y >= presentedChatTop(top+networkBannerHeight(), timelineBannerStackRect) && y < H {
		online.passiveRestore = ""
	}
}

// drawChatBannerStack paints over the timeline after laying out the message
// hits. Its height varies with the one or two banners in this window. Read
// the rectangle saved alongside those hits, not the current board metadata,
// which may already have changed while another frame is pending.
func presentedChatTop(low int, stack rect) int {
	if stack.W > 0 && stack.H > 0 {
		return max(low, int(stack.Y+stack.H))
	}
	return low
}

// Child windows render with their own copy of the composer and pin board.
// The main window's overlay state has been restored by the time we inspect
// a presented frame, so only the focused child's controls are relevant here.
func (pc *popoutChatWindow) timelineCovered() bool {
	c := &pc.comp
	return pc.search.open || c.sheet != nil || len(c.menuItems) > 0 || c.dragDropOverlay.active ||
		pc.tl.pinOpen && len(pc.tl.board) > 0 ||
		c.mentionPop.open || c.quickPop.open || c.composerBarPop.open || c.quickEmojiPop.open || c.rtfBar.subPop != ""
}

func (n *network) focusedReadView() (chatReadView, bool) {
	if n == nil || groups == nil || screenLock.open() {
		return chatReadView{}, false
	}
	for _, pc := range popoutChats {
		if pc == nil || pc.sub == nil || pc.sub.closing || pc.sub.hidden || pc.sub.minimized || !pc.sub.focused {
			continue
		}
		if pc.slot < 0 || pc.slot >= len(groups.rows) || groups.rows[pc.slot].ID != pc.threadID ||
			!chatAccess(pc.threadID) || pc.timelineCovered() || pc.sub.dirty && pc.sub.renderer != 0 {
			return chatReadView{}, false
		}
		v := chatReadView{slot: pc.slot, row: groups.rows[pc.slot], hits: pc.hits.hits, reactions: pc.hits.reactionHits, low: presentedChatTop(top, pc.hits.bannerStackRect), bottom: pc.hits.visibleBottom, latest: pc.atLatest()}
		v.suggestions = pc.comp.suggestions.presented
		return v, !v.row.Left && !v.row.Blocked && v.bottom > v.low
	}
	if selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != n.current ||
		n.passiveRestore != "" && n.passiveRestore == n.current || !mainChatExposed() {
		return chatReadView{}, false
	}
	v := chatReadView{slot: selected, row: groups.rows[selected], hits: hits, reactions: reactionHits, low: presentedChatTop(top+networkBannerHeight(), timelineBannerStackRect), bottom: H - composerHeight(), latest: groups.atLatest()}
	v.suggestions = stickerSuggestions.presented
	return v, !v.row.Left && !v.row.Blocked && v.bottom > v.low
}

func (v chatReadView) visible(h messageHit) bool {
	// Suggestions cover only part of the timeline. A bubble entirely behind
	// the strip has not yet been presented to the reader.
	if r := v.suggestions; r.W > 0 && h.x >= r.X && h.x+h.w <= r.right() &&
		max(h.y, v.low) >= r.Y && min(h.y+h.h, v.bottom) <= r.Y+r.H {
		return false
	}
	return h.h > 0 && h.y+h.h > v.low && h.y < v.bottom &&
		(h.m.ThreadID == "" || h.m.ThreadID == v.row.ID.String()) && !h.m.Recalled && !h.m.Expired && !h.m.DeletedForMe
}

func (v chatReadView) showsUnreadHead(h messageHit) bool {
	if h.m.Self || !v.visible(h) {
		return false
	}
	mid, client := v.row.LastID, v.row.LastClientID
	if v.row.LastSelf || v.row.LastSkipUnread || v.row.LastRecalled {
		// A newer outgoing, silent or recalled preview can push the last
		// unread bubble off screen. It may only appear after scrolling up.
		if len(v.row.UnreadReceipts) == 0 {
			return false
		}
		last := v.row.UnreadReceipts[len(v.row.UnreadReceipts)-1]
		mid, client = last.Global.String(), last.Client
	} else if !v.latest {
		return false
	}
	return h.m.ID == mid && (client == "" || h.m.ClientID == client)
}

// Opening a cached conversation can precede its history query. Wait for the
// latest bubble to reach the screen before clearing badges or sending seen.
func (n *network) readPresentedChat() bool {
	v, ok := n.focusedReadView()
	if !ok || v.row.Unread == 0 || v.row.MarkOnly || v.row.LastID == "" || groups.store == nil {
		return false
	}
	for _, h := range v.hits {
		if !v.showsUnreadHead(h) {
			continue
		}
		r := groups.store.ReadDisplayed(v.slot, v.row)
		if r.ID == "" {
			return false
		}
		n.queueUnreadSeen(r)
		if connectionDown.Load() {
			n.keepOfflineDisplayed(r)
		}
		return true
	}
	return false
}

func (n *network) focusedSeenView() (chatReadView, bool) {
	v, ok := n.focusedReadView()
	return v, ok && !v.row.IsE2EE && !v.row.LastE2EE && !n.isE2EE(v.row.ID) && !isCloudOfMeThread(n.c, v.row.ID)
}

func (v chatReadView) visibleSeen(a *outgoingActivity, h messageHit) (receiptKey, incomingReceipt, bool) {
	if h.m.Self || !v.visible(h) {
		return receiptKey{}, incomingReceipt{}, false
	}
	k := receiptKey{v.row.ID, model.ID(h.m.ID)}
	pending, ok := a.pending[k]
	return k, pending, ok && h.m.ClientID == pending.msg.Client
}
