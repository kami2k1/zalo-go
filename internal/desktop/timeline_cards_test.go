package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func timelineTestReset(t *testing.T) {
	t.Helper()
	oldLive := live
	oldInfo := infoOpen
	oldTheme := theme
	oldReply := replyTo
	oldOnline := online
	oldLocal := local
	oldGroups := groups
	oldPeople := people
	oldSelected := selected
	oldBoardIdx := boardIndex
	oldPinOpen := pinOpen
	oldW, oldH := W, H
	oldState := timelineState
	oldExpanded := expandedPhoto
	oldGallery := gallery
	oldModal := modalTitle
	oldSocial := social

	clearTimelineHover()
	replyTo = nil
	boardIndex = 0
	pinOpen = false
	dismissSheet()
	menuItems = nil
	viewer = nil
	expandedPhoto = ""
	gallery = -1
	modalTitle = ""
	social = nil
	timelineState = timelineAnchorState{}

	t.Cleanup(func() {
		clearTimelineHover()
		dismissSheet()
		menuItems = nil
		viewer = nil
		expandedPhoto = oldExpanded
		gallery = oldGallery
		modalTitle = oldModal
		social = oldSocial
		live = oldLive
		infoOpen = oldInfo
		theme = oldTheme
		replyTo = oldReply
		online = oldOnline
		local = oldLocal
		groups = oldGroups
		people = oldPeople
		selected = oldSelected
		boardIndex = oldBoardIdx
		pinOpen = oldPinOpen
		W, H = oldW, oldH
		timelineState = oldState
	})
}

func timelineFindBubble(msgID string) (timelineBubbleMeta, bool) {
	for _, b := range timelineBubbles {
		if b.msgID == msgID {
			return b, true
		}
	}
	return timelineBubbleMeta{}, false
}

func TestTimelineThemeTokensLightAndDark(t *testing.T) {
	oldTheme := theme
	defer func() { theme = oldTheme }()

	if timelineGapSameSender != pcSpaceXXS || pcSpaceXXS != 4 {
		t.Fatalf("same-sender gap mismatch: got %d want 4 (pcSpaceXXS)", timelineGapSameSender)
	}
	if timelineGapDiffSender != pcSpaceXS || pcSpaceXS != 8 {
		t.Fatalf("diff-sender gap mismatch: got %d want 8 (pcSpaceXS)", timelineGapDiffSender)
	}
	if timelineGapDivider != pcSpaceMD || pcSpaceMD != 16 {
		t.Fatalf("divider gap mismatch: got %d want 16 (pcSpaceMD)", timelineGapDivider)
	}
	if timelineStatusPillH != pcStatusPillH || timelineReactionPillH != pcReactListH || timelineQuickBarH != pcHoverActH || timelineQuickBarW != 92 {
		t.Fatalf("unexpected pill/action metrics: status=%d react=%d quick=%dx%d",
			timelineStatusPillH, timelineReactionPillH, timelineQuickBarW, timelineQuickBarH)
	}

	theme = day
	light := currentTimelinePalette()
	if light.quoteIncoming != day.recvQuoteBg || light.quoteOutgoing != day.sentQuoteBg ||
		light.reactionBg != day.reactBg || light.jumpBg != day.jumpHighlight ||
		light.jumpPulseBg != day.accents.green.bgSubtle || light.errorPillBg != day.btnDangerTonal {
		t.Fatalf("light palette does not match style_gen.go day tokens: %+v", light)
	}

	theme = night
	dark := currentTimelinePalette()
	if dark.quoteIncoming != night.recvQuoteBg || dark.quoteOutgoing != night.sentQuoteBg ||
		dark.reactionBg != night.reactBg || dark.jumpBg != night.jumpHighlight ||
		dark.jumpPulseBg != night.accents.green.bgSubtle || dark.errorPillBg != night.btnDangerTonal {
		t.Fatalf("dark palette does not match style_gen.go night tokens: %+v", dark)
	}

	if light.quoteIncoming == dark.quoteIncoming || light.quoteOutgoing == dark.quoteOutgoing ||
		light.reactionBg == dark.reactionBg || light.jumpBg == dark.jumpBg ||
		light.selectedIncoming == dark.selectedIncoming || light.selectedOutgoing == dark.selectedOutgoing {
		t.Fatalf("light and dark timeline palettes must diverge: light=%+v dark=%+v", light, dark)
	}
}

func TestTimelineGroupingSpacingAndUIDIdentity(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4201", "Nhóm Thiết Kế", 5)
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 920

	// Newest-first page:
	// [0] self-2 (t0+7m20s) - same self block as self-1 (4px gap)
	// [1] self-1 (t0+7m00s) - different sender from inc-late (8px gap)
	// [2] inc-late (UID 1001 "Minh", t0+6m30s) - >5m after inc-a2 -> breaks block (8px gap)
	// [3] inc-b1 (UID 1002 "Minh", t0+1m00s) - same display name, DIFFERENT UID -> must NOT merge (8px gap)
	// [4] inc-a2 (UID 1001 "Minh", t0+0m30s) - same UID within 5m -> merges with inc-a1 (4px gap, no repeated avatar/name)
	// [5] inc-a1 (UID 1001 "Minh", t0+0m00s) - first in block (avatar + sender name shown)
	base := time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local).UnixMilli()
	groups.page = []inbox.Message{
		{ID: "self-2", UID: "me", Sender: "Bạn", Self: true, Plain: true, Text: "Nhắn tiếp theo", At: base + 440_000},
		{ID: "self-1", UID: "me", Sender: "Bạn", Self: true, Plain: true, Text: "Mình đã xem qua", At: base + 420_000},
		{ID: "inc-late", UID: "1001", Sender: "Minh", Plain: true, Text: "Tin sau 6 phút", At: base + 390_000},
		{ID: "inc-b1", UID: "1002", Sender: "Minh", Plain: true, Text: "Cùng tên nhưng khác UID", At: base + 60_000},
		{ID: "inc-a2", UID: "1001", Sender: "Minh", Plain: true, Text: "Tin thứ 2 cùng người", At: base + 30_000},
		{ID: "inc-a1", UID: "1001", Sender: "Minh", Plain: true, Text: "Tin đầu tiên trong nhóm", At: base},
	}

	for _, mode := range []palette{day, night} {
		theme = mode
		groups.drawChat(split(), H-composerH)

		a1, ok1 := timelineFindBubble("inc-a1")
		a2, ok2 := timelineFindBubble("inc-a2")
		b1, ok3 := timelineFindBubble("inc-b1")
		late, ok4 := timelineFindBubble("inc-late")
		s1, ok5 := timelineFindBubble("self-1")
		s2, ok6 := timelineFindBubble("self-2")
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
			t.Fatalf("missing rendered bubbles: a1=%v a2=%v b1=%v late=%v s1=%v s2=%v", ok1, ok2, ok3, ok4, ok5, ok6)
		}

		// Consecutive same-UID incoming run: avatar & sender shown ONLY on first (oldest/top) bubble.
		if !a1.hasAvatar || !a1.hasSender {
			t.Fatalf("first incoming bubble in group must show avatar & sender name: %+v", a1)
		}
		if a2.hasAvatar || a2.hasSender {
			t.Fatalf("second consecutive incoming bubble must hide avatar & sender name: %+v", a2)
		}
		// Exact same-sender gap (--s1 = 4px).
		if got := a2.y - (a1.y + a1.h); got != timelineGapSameSender {
			t.Fatalf("same-sender incoming gap = %d, want %d", got, timelineGapSameSender)
		}

		// Different UID with IDENTICAL display name MUST start a new block with its own avatar & name.
		if !b1.hasAvatar || !b1.hasSender {
			t.Fatalf("different UID with same display name must not merge into previous sender block: %+v", b1)
		}
		if got := b1.y - (a2.y + a2.h); got != timelineGapDiffSender {
			t.Fatalf("diff-sender gap = %d, want %d", got, timelineGapDiffSender)
		}

		// >5 minute gap breaks block even for same UID.
		if !late.hasAvatar || !late.hasSender {
			t.Fatalf("incoming bubble after >5m gap must start a new block: %+v", late)
		}

		// Outgoing bubbles: right-aligned, no avatar, no sender name, 4px same-sender gap.
		if s1.hasAvatar || s1.hasSender || s2.hasAvatar || s2.hasSender {
			t.Fatalf("outgoing bubbles must never show incoming avatar/sender: s1=%+v s2=%+v", s1, s2)
		}
		if s1.x <= a1.x || s2.x <= a1.x {
			t.Fatalf("outgoing bubbles must align right of incoming bubbles: inX=%d s1X=%d s2X=%d", a1.x, s1.x, s2.x)
		}
		if got := s2.y - (s1.y + s1.h); got != timelineGapSameSender {
			t.Fatalf("same-sender outgoing gap = %d, want %d", got, timelineGapSameSender)
		}
		if s1.x+s1.w > split() || a1.x < navEnd {
			t.Fatalf("bubbles escaped chat bounds [%d..%d]: a1=%+v s1=%+v", navEnd, split(), a1, s1)
		}
	}
}

func TestTimelineDeliveryStatusPillsAndSeenAvatars(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4202", "Nhóm Báo Cáo", 8)
	installGroups(s, 1)
	live, infoOpen = true, false
	local = nil
	W, H = 1080, 820
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local).UnixMilli()

	// Case 1: failed older message + newest sending message -> BOTH show status pills,
	// while middle "Đã gửi" message hides its pill (matching Zalo PC isShowMessageStatus).
	groups.page = []inbox.Message{
		{ID: "", LocalID: "loc-sending", Self: true, Plain: true, Text: "Đang gửi mới nhất", SendState: "Đang gửi", At: base + 30_000},
		{ID: "m-sent-old", Self: true, Plain: true, Text: "Tin cũ đã gửi", SendState: "Đã gửi", At: base + 20_000},
		{ID: "m-failed", LocalID: "loc-fail", Self: true, Plain: true, Text: "Tin lỗi mạng", SendState: "Chưa gửi thành công", At: base + 10_000},
	}
	groups.drawChat(split(), H-composerH)

	var gotSending, gotFailed, gotOldSent bool
	for _, st := range timelineStatusPills {
		switch st.state {
		case "sending":
			gotSending = true
		case "failed":
			gotFailed = true
			fb, ok := timelineFindBubble("m-failed")
			if !ok || st.y < fb.y+fb.h {
				t.Fatalf("failed status pill must sit below bubble: pill=%+v bubble=%+v", st, fb)
			}
		case "sent":
			gotOldSent = true
		}
	}
	if !gotSending || !gotFailed || gotOldSent {
		t.Fatalf("unexpected status pills: sending=%v failed=%v oldSent=%v pills=%+v", gotSending, gotFailed, gotOldSent, timelineStatusPills)
	}
	hasRetryBtn := false
	for _, qa := range timelineQuickActions {
		if qa.kind == "retry" && qa.m.LocalID == "loc-fail" {
			hasRetryBtn = true
		}
	}
	if !hasRetryBtn {
		t.Fatalf("failed outgoing message must expose side retry button in timelineQuickActions: %+v", timelineQuickActions)
	}

	// Case 2: delivered state pill on newest outgoing message.
	groups.page = []inbox.Message{
		{ID: "m-deliv", Self: true, Plain: true, Text: "Đã tới máy bạn", SendState: "Đã nhận", At: base + 40_000},
	}
	groups.drawChat(split(), H-composerH)
	if len(timelineStatusPills) != 1 || timelineStatusPills[0].state != "delivered" || timelineStatusPills[0].label != "Đã nhận" {
		t.Fatalf("expected single delivered pill, got %+v", timelineStatusPills)
	}

	// Case 3: seen state with 6 peer readers -> compact 15x15 seen avatars + "+2" overflow,
	// and clicking the seen pill opens messageInfo sheet.
	online = &network{
		hidden: knownHiddenState(),
		activity: activityState{
			byMessage: map[receiptKey]receiptDetail{
				{normalizeOutboxThread("4202"), "m-seen"}: {
					peers: map[model.ID]byte{
						"u1": readByPeer, "u2": readByPeer, "u3": readByPeer,
						"u4": readByPeer, "u5": readByPeer, "u6": readByPeer,
					},
				},
			},
		},
	}
	groups.page = []inbox.Message{
		{ID: "m-seen", Self: true, Plain: true, Text: "Mọi người đã xem", SendState: "Đã xem", At: base + 50_000},
	}
	groups.drawChat(split(), H-composerH)
	if len(timelineStatusPills) != 1 || timelineStatusPills[0].state != "seen" || len(timelineStatusPills[0].seenUIDs) != 6 {
		t.Fatalf("expected seen-avatars pill with 6 readers, got %+v", timelineStatusPills)
	}
	st := timelineStatusPills[0]
	if !timelineClick(st.x+st.w/2, st.y+st.h/2) || sheet == nil {
		t.Fatalf("clicking seen status pill must open message info / seen sheet, pill=%+v sheet=%v", st, sheet)
	}
}

func TestTimelineQuoteJumpMediaAndRecalledTombstone(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4203", "Nhóm Trích Dẫn", 4)
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1100, 960
	base := time.Date(2026, 12, 18, 11, 0, 0, 0, time.Local).UnixMilli()

	// Helper to encode a Zalo message with QuoteData metadata.
	makeQuoted := func(id, text string, q model.QuoteData) inbox.Message {
		mm := model.Message{
			MsgID:       model.ID(id),
			CliMsgID:    "cli-" + id,
			UIDFrom:     "u2",
			SenderName:  "Lan",
			TimestampMS: base + 60_000,
			MsgType:     model.MsgTypeText,
			Content:     text,
			Quote:       &q,
		}
		return inbox.FromModel(mm, "4203", false)
	}

	// Verify all 6 media quote types compute thumbnail geometry (hasThumb=true, h=52).
	mediaQuoteCases := []struct {
		name     string
		cliType  int
		attach   string
		wantText string
	}{
		{"photo", 32, `{"thumb":"https://f1-zpg.zdn.vn/thumb.jpg","title":""}`, "[Hình ảnh]"},
		{"video", 44, `{"thumb":"https://f1-zpg.zdn.vn/thumb.jpg","title":""}`, "[Video]"},
		{"sticker", 36, `{"thumb":"https://f1-zpg.zdn.vn/thumb.jpg","title":""}`, "[Sticker]"},
		{"gif", 49, `{"thumb":"https://f1-zpg.zdn.vn/thumb.jpg","title":""}`, "[GIF]"},
		{"file", 46, `{"thumb":"https://f1-zpg.zdn.vn/thumb.jpg","title":"report.pdf"}`, "[Tệp] report.pdf"},
		{"voice", 31, `{"thumb":"https://f1-zpg.zdn.vn/thumb.jpg","title":""}`, "[Tin nhắn thoại]"},
	}
	for _, tc := range mediaQuoteCases {
		qm := makeQuoted("q-"+tc.name, "Trả lời "+tc.name, model.QuoteData{
			GlobalMsgID: model.ID("orig-" + tc.name),
			OwnerID:     "u1",
			FromD:       "Nam",
			CliMsgType:  tc.cliType,
			Attach:      tc.attach,
		})
		qv := buildTimelineQuote(groups, qm, qm.Details(), nil)
		if !qv.show || qv.vanished || !qv.hasThumb || qv.h != 52 || !strings.Contains(qv.body, tc.wantText) {
			t.Fatalf("media quote %s mismatch: %+v", tc.name, qv)
		}
	}

	// Build a live timeline with:
	// - target text message ("orig-1")
	// - recalled target message ("orig-recalled")
	// - reply quoting "orig-1" -> clickable jump + highlight animation
	// - reply quoting "orig-recalled" -> recalled quote tombstone, NOT clickable
	// - reply quoting photo ("orig-photo") -> thumbnail quote
	origMsg := inbox.Message{ID: "orig-1", UID: "u1", Sender: "Nam", Plain: true, Text: "Nội dung gốc cần nhảy tới", At: base}
	recalledOrig := inbox.Message{ID: "orig-recalled", UID: "u1", Sender: "Nam", Recalled: true, Text: "Tin nhắn đã thu hồi", At: base + 5_000}
	replyValid := makeQuoted("rep-1", "Đồng ý với Nam nhé", model.QuoteData{
		GlobalMsgID: "orig-1",
		OwnerID:     "u1",
		FromD:       "Nam",
		CliMsgType:  1,
		Msg:         "Nội dung gốc cần nhảy tới",
	})
	replyValid.At = base + 30_000

	replyToRecalled := makeQuoted("rep-2", "Ủa tin kia đâu rồi", model.QuoteData{
		GlobalMsgID: "orig-recalled",
		OwnerID:     "u1",
		FromD:       "Nam",
		CliMsgType:  1,
		Msg:         "Nội dung cũ trước khi thu hồi",
	})
	replyToRecalled.At = base + 40_000

	replyToPhoto := makeQuoted("rep-3", "Ảnh này đẹp quá", model.QuoteData{
		GlobalMsgID: "orig-photo",
		OwnerID:     "u1",
		FromD:       "Nam",
		CliMsgType:  32,
		Attach:      `{"thumb":"https://f1-zpg.zdn.vn/sample.jpg","description":"Ảnh biển"}`,
	})
	replyToPhoto.At = base + 50_000

	groups.page = []inbox.Message{replyToPhoto, replyToRecalled, replyValid, recalledOrig, origMsg}
	replyTo = &origMsg

	groups.drawChat(split(), H-composerH)
	online = &network{}
	drawComposerHeading(chatLeft(), split(), H-composerHeight()+composerToolH)
	online = nil

	if timelineReplyRect.H != timelineReplyBarH {
		t.Fatalf("expected reply composer bar height %d, got %+v", timelineReplyBarH, timelineReplyRect)
	}

	// Verify recalled quote is NOT registered as a clickable target, while valid & photo quotes are.
	var validBox timelineQuoteBox
	foundValid := false
	for _, qb := range timelineQuoteBoxes {
		if qb.mid == "orig-recalled" {
			t.Fatalf("recalled quote tombstone must NOT be clickable: %+v", qb)
		}
		if qb.mid == "orig-1" {
			validBox = qb
			foundValid = true
		}
	}
	if !foundValid {
		t.Fatalf("valid quote box for orig-1 not found in %+v", timelineQuoteBoxes)
	}
	if len(quotedHits) != len(timelineQuoteBoxes) {
		t.Fatalf("legacy quotedHits (%d) out of sync with timelineQuoteBoxes (%d)", len(quotedHits), len(timelineQuoteBoxes))
	}

	// Click the quote box -> jumps and highlights target message "orig-1".
	if !timelineClick(validBox.x+validBox.w/2, validBox.y+validBox.h/2) {
		t.Fatalf("timelineClick missed quote box %+v", validBox)
	}
	if groups.highlightID != "orig-1" || !time.Now().Before(groups.highlightUntil) {
		t.Fatalf("quote click must highlight target orig-1, got id=%q until=%v", groups.highlightID, groups.highlightUntil)
	}
	// Re-draw during highlight pulse window to confirm highlight paint path runs cleanly.
	groups.drawChat(split(), H-composerH)
}

func TestTimelineReactionsHoverQuickActionsAndRightClick(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4204", "Nhóm Tương Tác", 6)
	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local).UnixMilli()
	s.Add(event.GroupMessage{
		GroupID: "4204",
		Message: model.Message{
			MsgID:       "m-react",
			CliMsgID:    "cli-react",
			UIDFrom:     "u1",
			SenderName:  "An",
			TimestampMS: base,
			MsgType:     model.MsgTypeText,
			Content:     "Chúc mừng ra mắt phiên bản mới!",
		},
	})
	// Add 4 distinct emojis from 5 reactors so top-3 ordering + total count (5) are exercised.
	s.ReactBy("4204", "m-react", "u2", "❤️", time.UnixMilli(base+1000))
	s.ReactBy("4204", "m-react", "u3", "❤️", time.UnixMilli(base+2000))
	s.ReactBy("4204", "m-react", "u4", "👍", time.UnixMilli(base+3000))
	s.ReactBy("4204", "m-react", "u5", "😂", time.UnixMilli(base+4000))
	s.ReactBy("4204", "m-react", "u6", "😮", time.UnixMilli(base+5000))

	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1100, 760
	groups.refresh()

	// Draw first without hover to discover bubble & reaction pill geometry.
	groups.drawChat(split(), H-composerH)
	b, ok := timelineFindBubble("m-react")
	if !ok {
		t.Fatalf("m-react bubble not rendered")
	}
	emojis, total := collectReactionSummary(groups, groups.page[0])
	if len(emojis) != 3 || emojis[0] != "❤️" || total != 5 {
		t.Fatalf("expected top-3 emojis starting with ❤️ and total 5, got %v (%d)", emojis, total)
	}
	if len(reactionHits) != 1 {
		t.Fatalf("expected 1 reaction pill hit, got %+v", reactionHits)
	}
	rh := reactionHits[0]
	if rh.y < b.y+b.h-timelineReactionPillH || rh.x+rh.w > b.x+b.w {
		t.Fatalf("reaction pill not anchored at bottom corner of bubble: pill=%+v bubble=%+v", rh, b)
	}
	if len(timelineQuickActions) != 0 {
		t.Fatalf("hover quick actions must be hidden when cursor is not over bubble, got %+v", timelineQuickActions)
	}

	// Click reaction pill -> opens reactor list sheet.
	if !timelineClick(rh.x+rh.w/2, rh.y+rh.h/2) || sheet == nil || !strings.Contains(sheet.title, "Cảm xúc") {
		t.Fatalf("clicking reaction pill must open reactor sheet, got sheet=%+v", sheet)
	}
	dismissSheet()

	// Hover over bubble -> v2 3-button quick-action strip (quote, forward, more as 24x24 circles) + bottom-right quick-react trigger appear.
	setTimelineHover(b.x+b.w/2, b.y+b.h/2)
	groups.drawChat(split(), H-composerH)

	var qaQuote, qaForward, qaMore *timelineQuickAction
	for i := range timelineQuickActions {
		qa := &timelineQuickActions[i]
		switch qa.kind {
		case "quote":
			qaQuote = qa
		case "forward":
			if qa.h == timelineQuickV2BtnSz && qa.w == timelineQuickV2BtnSz {
				qaForward = qa
			}
		case "more":
			qaMore = qa
		}
	}
	if qaQuote == nil || qaForward == nil || qaMore == nil {
		t.Fatalf("expected v2 quote/forward/more 24x24 hover quick actions, got %+v", timelineQuickActions)
	}
	if len(timelineQuickReactHits) == 0 {
		t.Fatalf("expected bottom-right quick-react trigger on hover")
	}

	// 1. Click quote quick action -> sets replyTo and focuses draft.
	if !timelineClick(qaQuote.x+qaQuote.w/2, qaQuote.y+qaQuote.h/2) || replyTo == nil || replyTo.ID != "m-react" || focus != "draft" {
		t.Fatalf("quote quick action failed: replyTo=%+v focus=%q", replyTo, focus)
	}
	replyTo = nil

	// 2. Click forward quick action -> invokes forwardMenu cleanly.
	toast = ""
	if !timelineClick(qaForward.x+qaForward.w/2, qaForward.y+qaForward.h/2) {
		t.Fatalf("forward quick action did not register")
	}
	menuItems = nil
	toast = ""

	// 3. Click bottom-right quick-react circle -> 1-click reaction (no vertical menu opened).
	qr := timelineQuickReactHits[0]
	if !timelineClick(qr.x+qr.w/2, qr.y+qr.h/2) || len(menuItems) != 0 {
		t.Fatalf("1-click quick-react failed or unexpectedly opened vertical menu: items=%d", len(menuItems))
	}

	// 4. Click more quick action -> opens message context menu.
	if !timelineClick(qaMore.x+qaMore.w/2, qaMore.y+qaMore.h/2) || len(menuItems) == 0 {
		t.Fatalf("more quick action must open message menu")
	}
	menuItems = nil

	// 4. Right-click bubble -> openContext opens message menu.
	clearTimelineHover()
	groups.drawChat(split(), H-composerH)
	if len(hits) == 0 {
		t.Fatalf("expected bubble hit")
	}
	openContext(hits[0].x+hits[0].w/2, hits[0].y+hits[0].h/2)
	if len(menuItems) == 0 {
		t.Fatalf("right-click on bubble must open context menu")
	}
}

func TestTimelineAlbumGridAndItemClicks(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4205", "Nhóm Ảnh", 3)
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 860
	base := time.Date(2026, 12, 18, 13, 0, 0, 0, time.Local).UnixMilli()

	makeAlbumPhoto := func(id string, idx int) inbox.Message {
		raw := fmt.Sprintf(`{"href":"https://f1-zpg.zdn.vn/photo-%d.jpg","thumb":"https://f1-zpg.zdn.vn/thumb-%d.jpg","params":"{\"width\":800,\"height\":600,\"group_layout_id\":\"alb-99\",\"total_item_in_group\":3,\"id_in_group\":%d}"}`, idx, idx, idx)
		mm := model.Message{
			MsgID:       model.ID(id),
			CliMsgID:    "cli-" + id,
			UIDFrom:     "u5",
			SenderName:  "Khoa",
			TimestampMS: base + int64(idx)*1000,
			MsgType:     model.MsgTypePhoto,
			RawContent:  json.RawMessage(raw),
		}
		return inbox.FromModel(mm, "4205", false)
	}

	// Newest-first page with 3 contiguous album items.
	groups.page = []inbox.Message{
		makeAlbumPhoto("alb-m3", 2),
		makeAlbumPhoto("alb-m2", 1),
		makeAlbumPhoto("alb-m1", 0),
	}
	runs := inbox.GroupAlbums(groups.page)
	if len(runs) != 1 || len(runs[0].Indices) != 3 {
		t.Fatalf("expected 1 album run of 3 photos, got %+v", runs)
	}

	frame++
	groups.drawChat(split(), H-composerH)

	if len(timelineBubbles) != 1 || !timelineBubbles[0].isAlbum || timelineBubbles[0].albumCount != 3 {
		t.Fatalf("expected 1 rendered album bubble with 3 tiles, got %+v", timelineBubbles)
	}
	if len(hits) != 3 {
		t.Fatalf("expected 3 individual album tile hits, got %d (%+v)", len(hits), hits)
	}
	seenIDs := map[string]bool{}
	for i, h := range hits {
		seenIDs[h.m.ID] = true
		if h.w < 40 || h.h < 40 {
			t.Fatalf("album tile %d degenerate bounds: %+v", i, h)
		}
		// Ensure tiles do not overlap each other.
		for j := i + 1; j < len(hits); j++ {
			o := hits[j]
			overlapX := h.x < o.x+o.w && o.x < h.x+h.w
			overlapY := h.y < o.y+o.h && o.y < h.y+h.h
			if overlapX && overlapY {
				t.Fatalf("album tiles %d and %d overlap: %+v vs %+v", i, j, h, o)
			}
		}
		cx, cy := h.x+h.w/2, h.y+h.h/2
		sub, ok := cardHitAt(cx, cy)
		if !ok || sub.action != "album_photo" || sub.msg.ID != h.m.ID {
			t.Fatalf("cardHitAt tile %d mismatch: hit=%+v sub=%+v ok=%v", i, h, sub, ok)
		}
	}
	if !seenIDs["alb-m1"] || !seenIDs["alb-m2"] || !seenIDs["alb-m3"] {
		t.Fatalf("missing per-photo hit IDs: %+v", seenIDs)
	}

	// Clicking individual tile 2 activates exact card sub-hit without panic.
	target := hits[1]
	if !timelineClick(target.x+target.w/2, target.y+target.h/2) {
		t.Fatalf("clicking album tile 1 did not activate card hit")
	}
	// Close any viewer/sheet opened by tile click before testing right-click context menu on tile 3.
	dismissSheet()
	viewer = nil
	expandedPhoto = ""
	gallery = -1
	menuItems = nil
	openContext(hits[2].x+hits[2].w/2, hits[2].y+hits[2].h/2)
	if len(menuItems) == 0 {
		t.Fatalf("right-clicking album tile 2 must open message context menu")
	}
}

func TestTimelineDividersPinBannerFabAndMultiSelect(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4206", "Nhóm Thông Báo", 4)
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 960

	day1 := time.Date(2026, 12, 17, 14, 0, 0, 0, time.Local).UnixMilli()
	day2 := time.Date(2026, 12, 18, 9, 30, 0, 0, time.Local).UnixMilli()
	savedPage := []inbox.Message{
		{ID: "d2-new", UID: "u1", Sender: "Hà", Plain: true, Text: "Tin chưa đọc mới nhất", At: day2 + 60_000},
		{ID: "d2-unread-first", UID: "u1", Sender: "Hà", Plain: true, Text: "Bắt đầu tin chưa đọc", At: day2 + 30_000},
		{ID: "d2-read", UID: "u1", Sender: "Hà", Plain: true, Text: "Tin đã đọc hôm nay", At: day2},
		{ID: "d1-old", UID: "u1", Sender: "Hà", Plain: true, Text: "Tin từ hôm qua", At: day1},
	}
	groups.page = savedPage
	groups.noOlder = true
	groups.older = -1
	groups.board = []inbox.Message{
		{ID: "pin-1", Sender: "Hà", Text: "Lịch họp thứ 6 lúc 10h"},
		{ID: "pin-2", Sender: "Nam", Text: "Checklist phát hành v2"},
	}
	groups.setUnreadBoundary("d2-unread-first")

	groups.drawChat(split(), H-composerH)

	// 1. Pinned banner at top of chat (54px).
	if timelinePinRect.H != timelinePinBannerH || int(timelinePinRect.Y) != top {
		t.Fatalf("pinned banner geometry mismatch: %+v", timelinePinRect)
	}

	// 2. Date dividers + unread divider both rendered.
	dateCount, unreadCount := 0, 0
	for _, dv := range timelineDividers {
		if dv.kind == "date" {
			dateCount++
		}
		if dv.kind == "unread" && dv.label == "Tin nhắn chưa đọc" {
			unreadCount++
		}
	}
	if dateCount < 2 || unreadCount != 1 {
		t.Fatalf("expected >=2 date dividers and 1 unread divider, got date=%d unread=%d (%+v)", dateCount, unreadCount, timelineDividers)
	}
	// Unread boundary must split sender grouping so d2-unread-first gets avatar/name again.
	bUnread, ok := timelineFindBubble("d2-unread-first")
	if !ok || !bUnread.hasAvatar || !bUnread.hasSender {
		t.Fatalf("unread divider must break consecutive sender block: %+v", bUnread)
	}

	// 3. Scroll-to-bottom FAB is hidden at latest, shown when scrolled up with unread count, and returns to latest on click.
	if timelineFabRect.W != 0 {
		t.Fatalf("FAB must be hidden at latest: %+v", timelineFabRect)
	}
	groups.pageOffset = 1
	groups.captureScrollAnchor()
	timelineState.unreadExtra = 3
	groups.drawChat(split(), H-composerH)
	if int(timelineFabRect.W) != timelineFabSize || int(timelineFabRect.H) != timelineFabSize {
		t.Fatalf("expected 36x36 FAB when scrolled up, got %+v", timelineFabRect)
	}
	if timelineUnreadBelow != 3 {
		t.Fatalf("expected FAB unread count 3, got %d", timelineUnreadBelow)
	}
	if !timelineClick(int(timelineFabRect.X)+timelineFabSize/2, int(timelineFabRect.Y)+timelineFabSize/2) {
		t.Fatalf("clicking FAB did not register")
	}
	if !groups.atLatest() {
		t.Fatalf("clicking FAB must jump back to latest, offset=%d", groups.pageOffset)
	}

	// 4. Multi-select mode shifts incoming bubbles right of left checkbox gutter and hides hover actions.
	groups.page = savedPage
	groups.selection = &messageSelection{
		thread: groups.rows[selected].ID,
		items:  map[string]inbox.Message{"d2-new": savedPage[0]},
	}
	groups.drawChat(split(), H-composerH)
	bPick, ok := timelineFindBubble("d2-new")
	if !ok {
		t.Fatalf("bubble missing in multi-select mode")
	}
	// Hover over bubble while picking to confirm hover quick actions stay suppressed.
	setTimelineHover(bPick.x+20, bPick.y+10)
	groups.drawChat(split(), H-composerH)
	bPick, ok = timelineFindBubble("d2-new")
	if !ok {
		t.Fatalf("bubble missing in multi-select mode on hover")
	}
	wantLeft := navEnd + timelineSelectGutter + avaM + timelineAvatarGap
	if bPick.x != wantLeft {
		t.Fatalf("multi-select incoming bubble x=%d, want %d (clear of checkbox gutter + 40px avatar)", bPick.x, wantLeft)
	}
	bPickFirst, okFirst := timelineFindBubble("d2-unread-first")
	if !okFirst || !bPickFirst.hasAvatar {
		t.Fatalf("multi-select mode must keep 40px incoming avatar visible on first-in-block bubble: %+v", bPickFirst)
	}
	if len(timelineQuickActions) != 0 {
		t.Fatalf("hover quick actions must be suppressed during multi-select: %+v", timelineQuickActions)
	}
}

func TestTimelineScrollAnchorStability(t *testing.T) {
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4207", "Nhóm Lịch Sử", 3)
	installGroups(s, 1)
	live = true
	online, local = nil, nil

	base := time.Date(2026, 12, 18, 8, 0, 0, 0, time.Local).UnixMilli()
	// Newest-first initial page: m-10 (newest) .. m-5 (oldest).
	groups.page = []inbox.Message{
		{ID: "m-10", UID: "u1", Text: "10", At: base + 10_000},
		{ID: "m-9", UID: "u1", Text: "9", At: base + 9_000},
		{ID: "m-8", UID: "u1", Text: "8", At: base + 8_000},
		{ID: "m-7", UID: "u1", Text: "7", At: base + 7_000},
		{ID: "m-6", UID: "u1", Text: "6", At: base + 6_000},
		{ID: "m-5", UID: "u1", Text: "5", At: base + 5_000},
	}

	// User scrolls up to anchor on "m-7" (index 3).
	groups.pageOffset = 3
	groups.captureScrollAnchor()
	if timelineState.anchorID != "m-7" {
		t.Fatalf("expected anchor m-7, got %q", timelineState.anchorID)
	}

	// 1. Prepending/merging older history page (tail of newest-first page, with 1 duplicate "m-5")
	// MUST keep exact anchor "m-7" at pageOffset 3.
	older := []inbox.Message{
		{ID: "m-5", UID: "u1", Text: "5-dup", At: base + 5_000},
		{ID: "m-4", UID: "u1", Text: "4", At: base + 4_000},
		{ID: "m-3", UID: "u1", Text: "3", At: base + 3_000},
	}
	if added := groups.mergeOlderHistory(older); added != 2 {
		t.Fatalf("expected 2 deduplicated older messages added, got %d", added)
	}
	if groups.pageOffset != 3 || groups.page[groups.pageOffset].ID != "m-7" {
		t.Fatalf("anchor drifted after older history merge: offset=%d id=%q", groups.pageOffset, groups.page[groups.pageOffset].ID)
	}

	// 2. Receiving 2 live incoming messages while scrolled up MUST shift pageOffset from 3 -> 5
	// to keep "m-7" pinned AND increment unreadExtra by 2.
	incoming := []inbox.Message{
		{ID: "m-12", UID: "u2", Text: "12", At: base + 12_000},
		{ID: "m-11", UID: "u2", Text: "11", At: base + 11_000},
	}
	if added := groups.mergeLiveMessages(incoming); added != 2 {
		t.Fatalf("expected 2 live messages merged, got %d", added)
	}
	if groups.pageOffset != 5 || groups.page[groups.pageOffset].ID != "m-7" {
		t.Fatalf("anchor drifted after live incoming while scrolled up: offset=%d id=%q", groups.pageOffset, groups.page[groups.pageOffset].ID)
	}
	if timelineState.unreadExtra != 2 {
		t.Fatalf("expected unreadExtra=2, got %d", timelineState.unreadExtra)
	}

	// 3. Receiving a self message while scrolled up keeps anchor pinned without incrementing unreadExtra.
	groups.mergeLiveMessages([]inbox.Message{{ID: "m-13", Self: true, Text: "13", At: base + 13_000}})
	if groups.pageOffset != 6 || groups.page[groups.pageOffset].ID != "m-7" || timelineState.unreadExtra != 2 {
		t.Fatalf("self live message broke anchor or unread count: offset=%d id=%q unread=%d",
			groups.pageOffset, groups.page[groups.pageOffset].ID, timelineState.unreadExtra)
	}

	// 4. External slice replacement (simulating store refresh prepending 2 more messages) -> reconcileScrollAnchor restores exact anchor.
	groups.page = append([]inbox.Message{
		{ID: "m-15", UID: "u2", Text: "15", At: base + 15_000},
		{ID: "m-14", UID: "u2", Text: "14", At: base + 14_000},
	}, groups.page...)
	groups.reconcileScrollAnchor()
	if groups.pageOffset != 8 || groups.page[groups.pageOffset].ID != "m-7" {
		t.Fatalf("reconcileScrollAnchor failed to relocate m-7: offset=%d id=%q", groups.pageOffset, groups.page[groups.pageOffset].ID)
	}

	// 5. Returning to latest resets anchor & unreadExtra; subsequent live messages stay anchored at 0.
	groups.resetScroll()
	if !groups.atLatest() || timelineState.anchorID != "" || timelineState.unreadExtra != 0 {
		t.Fatalf("resetScroll left stale anchor state: %+v", timelineState)
	}
	groups.mergeLiveMessages([]inbox.Message{{ID: "m-16", UID: "u2", Text: "16", At: base + 16_000}})
	if groups.pageOffset != 0 || groups.page[0].ID != "m-16" || timelineState.unreadExtra != 0 {
		t.Fatalf("live message at latest should remain anchored at 0: offset=%d top=%q unread=%d",
			groups.pageOffset, groups.page[0].ID, timelineState.unreadExtra)
	}
}

func TestTimelineRecalledExpiredFramelessEmojiAndEmptyStates(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4208", "Nhóm Trạng Thái", 3)
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1040, 740

	// 1. Empty states (syncing, live empty, offline empty) and pageError render cleanly with zero hits.
	groups.page = nil
	groups.syncing = true
	groups.drawChat(split(), H-composerH)
	if len(hits) != 0 || len(timelineBubbles) != 0 {
		t.Fatalf("syncing empty state produced unexpected hits: %d", len(hits))
	}
	groups.syncing = false
	groups.drawChat(split(), H-composerH)
	live = false
	groups.drawChat(split(), H-composerH)
	groups.pageError = errors.New("mock db error")
	groups.drawChat(split(), H-composerH)
	if len(hits) != 0 {
		t.Fatalf("error state produced unexpected hits: %d", len(hits))
	}
	groups.pageError = nil
	live = true

	// 2. Recalled tombstone, expired TTL message, and frameless 1..3 emoji-only message.
	now := time.Now().UnixMilli()
	groups.page = []inbox.Message{
		{ID: "m-emoji", UID: "u1", Sender: "Tùng", Plain: true, Text: "🎉🔥", At: now - 10_000},
		{ID: "m-expired", UID: "u1", Sender: "Tùng", Self: true, Plain: true, Text: "Tin bí mật", Expires: now - 5_000, Reaction: "❤️", ReactionCount: 2, SendState: "Đã gửi", At: now - 20_000},
		{ID: "m-recalled", UID: "u1", Sender: "Tùng", Self: true, Recalled: true, Text: "Nội dung cũ đã bị thu hồi", Quote: "Trích dẫn cũ", Reaction: "👍", ReactionCount: 3, SendState: "Đã xem", At: now - 30_000},
	}

	groups.drawChat(split(), H-composerH)

	bEmoji, okE := timelineFindBubble("m-emoji")
	bExp, okX := timelineFindBubble("m-expired")
	bRec, okR := timelineFindBubble("m-recalled")
	if !okE || !okX || !okR {
		t.Fatalf("expected all 3 edge bubbles rendered: emoji=%v expired=%v recalled=%v", okE, okX, okR)
	}
	if !bRec.recalled || bRec.hasQuote {
		t.Fatalf("recalled bubble must be marked recalled with quote stripped: %+v", bRec)
	}
	if !bExp.expired || bExp.hasQuote {
		t.Fatalf("expired bubble must be marked expired with quote stripped: %+v", bExp)
	}
	if len(reactionHits) != 0 {
		t.Fatalf("recalled and expired messages must suppress reactions: %+v", reactionHits)
	}
	if len(timelineStatusPills) != 0 {
		t.Fatalf("recalled and expired messages must suppress delivery status pills: %+v", timelineStatusPills)
	}

	// Hovering over recalled/expired bubbles must NOT show hover quick-action strips.
	setTimelineHover(bRec.x+bRec.w/2, bRec.y+bRec.h/2)
	groups.drawChat(split(), H-composerH)
	if len(timelineQuickActions) != 0 {
		t.Fatalf("recalled bubble must not show hover quick actions: %+v", timelineQuickActions)
	}
	setTimelineHover(bExp.x+bExp.w/2, bExp.y+bExp.h/2)
	groups.drawChat(split(), H-composerH)
	if len(timelineQuickActions) != 0 {
		t.Fatalf("expired bubble must not show hover quick actions: %+v", timelineQuickActions)
	}

	// Hovering over frameless emoji-only message DOES show hover quick actions cleanly.
	setTimelineHover(bEmoji.x+bEmoji.w/2, bEmoji.y+bEmoji.h/2)
	groups.drawChat(split(), H-composerH)
	if len(timelineQuickActions) < 3 {
		t.Fatalf("frameless emoji message should expose hover quick actions, got %+v", timelineQuickActions)
	}
}
