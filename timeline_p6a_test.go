package main

import (
	"image"
	"image/color"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestP6AMaskImageRoundedCornersAndNonMutation(t *testing.T) {
	// Source 40x30 opaque RGBA image.
	src := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	origCorner := src.RGBAAt(0, 0)

	// Album outer-only corners: TL=8, TR=0, BR=0, BL=8.
	masked := maskImageRoundedCorners(src, 8, 0, 0, 8)
	if masked == nil {
		t.Fatal("maskImageRoundedCorners returned nil")
	}
	// Must NOT mutate src.
	if got := src.RGBAAt(0, 0); got != origCorner {
		t.Fatalf("src was mutated at (0,0): got %+v want %+v", got, origCorner)
	}
	// Top-left & bottom-left corners (0,0) and (0,29) must be transparent (A==0, R=G=B=0 premultiplied).
	if tl := masked.RGBAAt(0, 0); tl.A != 0 || tl.R != 0 || tl.G != 0 || tl.B != 0 {
		t.Fatalf("TL rounded corner must be zeroed premultiplied RGBA, got %+v", tl)
	}
	if bl := masked.RGBAAt(0, 29); bl.A != 0 || bl.R != 0 || bl.G != 0 || bl.B != 0 {
		t.Fatalf("BL rounded corner must be zeroed premultiplied RGBA, got %+v", bl)
	}
	// Top-right & bottom-right corners (39,0) and (39,29) have radius=0 -> stay fully opaque!
	if tr := masked.RGBAAt(39, 0); tr.A != 255 || tr.R != 200 {
		t.Fatalf("TR radius=0 corner must remain opaque, got %+v", tr)
	}
	if br := masked.RGBAAt(39, 29); br.A != 255 || br.R != 200 {
		t.Fatalf("BR radius=0 corner must remain opaque, got %+v", br)
	}
	// Interior pixels remain fully opaque.
	if mid := masked.RGBAAt(20, 15); mid != origCorner {
		t.Fatalf("interior pixel changed: got %+v want %+v", mid, origCorner)
	}
	// Smooth AA pixels exist along the TL arc (0 < A < 255) and satisfy premultiplied invariant (RGB <= A).
	hasAA := false
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			c := masked.RGBAAt(x, y)
			if c.R > c.A || c.G > c.A || c.B > c.A {
				t.Fatalf("premultiplied alpha invariant violated at (%d,%d): %+v", x, y, c)
			}
			if c.A > 0 && c.A < 255 {
				hasAA = true
			}
		}
	}
	if !hasAA {
		t.Fatal("expected smooth anti-aliased edge pixels along TL rounded corner")
	}

	// Oversized radii clamp safely without overlap panic.
	clamped := maskImageRoundedCorners(src, 100, 100, 100, 100)
	if clamped.RGBAAt(20, 15).A != 255 {
		t.Fatalf("clamped oversized radii cleared center pixel: %+v", clamped.RGBAAt(20, 15))
	}
}

func TestP6AInlineLinkDetectionAndDirectOpen(t *testing.T) {
	cases := []struct {
		tok      string
		wantOK   bool
		wantPre  string
		wantLink string
		wantSuf  string
		wantURL  string
	}{
		{
			tok:      `(https://zalo.me/g/abc123).`,
			wantOK:   true,
			wantPre:  "(",
			wantLink: "https://zalo.me/g/abc123",
			wantSuf:  ").",
			wantURL:  "https://zalo.me/g/abc123",
		},
		{
			tok:      `"https://en.wikipedia.org/wiki/Go_(programming_language)"`,
			wantOK:   true,
			wantPre:  `"`,
			wantLink: "https://en.wikipedia.org/wiki/Go_(programming_language)",
			wantSuf:  `"`,
			wantURL:  "https://en.wikipedia.org/wiki/Go_(programming_language)",
		},
		{
			tok:      `www.google.com,`,
			wantOK:   true,
			wantPre:  "",
			wantLink: "www.google.com",
			wantSuf:  ",",
			wantURL:  "https://www.google.com",
		},
		{
			tok:      `[zalo.me/pc]`,
			wantOK:   true,
			wantPre:  "[",
			wantLink: "zalo.me/pc",
			wantSuf:  "]",
			wantURL:  "https://zalo.me/pc",
		},
		{
			tok:      `<user@example.com>;`,
			wantOK:   true,
			wantPre:  "<",
			wantLink: "user@example.com",
			wantSuf:  ">;",
			wantURL:  "mailto:user@example.com",
		},
		{
			tok:      `mailto:hi@zalo.vn`,
			wantOK:   true,
			wantPre:  "",
			wantLink: "mailto:hi@zalo.vn",
			wantSuf:  "",
			wantURL:  "mailto:hi@zalo.vn",
		},
		{
			tok:      `tel:+84901234567`,
			wantOK:   true,
			wantPre:  "",
			wantLink: "tel:+84901234567",
			wantSuf:  "",
			wantURL:  "tel:+84901234567",
		},
		{
			tok:      `+84901-234-567.`,
			wantOK:   true,
			wantPre:  "",
			wantLink: "+84901-234-567",
			wantSuf:  ".",
			wantURL:  "tel:+84901234567",
		},
		// Non-links must NOT false-positive.
		{tok: "report.pdf", wantOK: false},
		{tok: "2026-12-18", wantOK: false},
		{tok: "192.168.1.1", wantOK: false},
		{tok: "javascript:alert(1)", wantOK: false},
	}
	for _, tc := range cases {
		pre, link, suf, target, ok := extractInlineLinkToken(tc.tok)
		if ok != tc.wantOK {
			t.Fatalf("extractInlineLinkToken(%q): ok=%v want %v (got pre=%q link=%q suf=%q url=%q)",
				tc.tok, ok, tc.wantOK, pre, link, suf, target)
		}
		if ok && (pre != tc.wantPre || link != tc.wantLink || suf != tc.wantSuf || target != tc.wantURL) {
			t.Fatalf("extractInlineLinkToken(%q) = (%q,%q,%q,%q), want (%q,%q,%q,%q)",
				tc.tok, pre, link, suf, target, tc.wantPre, tc.wantLink, tc.wantSuf, tc.wantURL)
		}
	}

	// Direct open works in BOTH live and local modes without linkMenu/confirm detour.
	origOpen := browserOpen
	origLocal := local
	defer func() {
		browserOpen = origOpen
		local = origLocal
	}()
	var opened []string
	browserOpen = func(u string) int32 {
		opened = append(opened, u)
		return 0
	}
	local = &sampleDB{} // simulate local/sample mode
	if !openInlineLinkDirect("https://zalo.me/pc") {
		t.Fatal("openInlineLinkDirect failed in local mode")
	}
	if !openInlineLinkDirect("mailto:team@zalo.vn") {
		t.Fatal("openInlineLinkDirect failed for mailto:")
	}
	// R3: tel: / phone links route in-app (NEVER launching OS tel: picker / browserOpen!).
	if !openInlineLinkDirect("tel:+84901234567") {
		t.Fatal("openInlineLinkDirect failed for tel:")
	}
	if openInlineLinkDirect("javascript:alert(1)") {
		t.Fatal("openInlineLinkDirect must reject javascript: scheme")
	}
	if len(opened) != 2 || opened[0] != "https://zalo.me/pc" || opened[1] != "mailto:team@zalo.vn" {
		t.Fatalf("unexpected browserOpen calls (tel: must stay in-app): %v", opened)
	}
}

func TestP6ATimelineHoverQuickActionsV2QuickReactAndPopup(t *testing.T) {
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
	s.DescribeFriend("200", "Minh Anh", "")
	base := time.Date(2026, 12, 18, 14, 0, 0, 0, time.Local).UnixMilli()
	s.Add(event.GroupMessage{
		GroupID: "u200",
		Message: model.Message{
			MsgID:       "m-friend-last",
			CliMsgID:    "cli-fl-1",
			UIDFrom:     "200",
			SenderName:  "Minh Anh",
			TimestampMS: base,
			MsgType:     model.MsgTypeText,
			Content:     "Cuối tuần đi cà phê nhé!",
		},
	})
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 780
	groups.refresh()

	// 1. Without hover: last incoming friend message MUST pin the bottom-right thumbs-up quick-react circle,
	// while hover quick-action strip stays hidden.
	groups.drawChat(split(), H-composerH)
	b, ok := timelineFindBubble("m-friend-last")
	if !ok {
		t.Fatal("m-friend-last bubble not rendered")
	}
	if len(timelineQuickReactHits) != 1 || timelineQuickReactHits[0].m.ID != "m-friend-last" {
		t.Fatalf("expected pinned quick-react button on last incoming friend message, got %+v", timelineQuickReactHits)
	}
	if len(timelineQuickActions) != 0 {
		t.Fatalf("expected 0 side quick-actions without hover, got %+v", timelineQuickActions)
	}

	// 2. Hover bubble -> v2 quick-actions strip exposes [quote, forward, more] as 24x24 circles at bottom:8px!
	setTimelineHover(b.x+b.w/2, b.y+b.h/2)
	groups.drawChat(split(), H-composerH)
	var qaQuote, qaForward, qaMore *timelineQuickAction
	for i := range timelineQuickActions {
		qa := &timelineQuickActions[i]
		switch qa.kind {
		case "quote":
			qaQuote = qa
		case "forward":
			qaForward = qa
		case "more":
			qaMore = qa
		}
	}
	if qaQuote == nil || qaForward == nil || qaMore == nil {
		t.Fatalf("expected v2 [quote, forward, more] quick-actions, got %+v", timelineQuickActions)
	}
	if qaQuote.w != timelineQuickV2BtnSz || qaQuote.h != timelineQuickV2BtnSz {
		t.Fatalf("v2 quick-action circle must be 24x24, got %dx%d", qaQuote.w, qaQuote.h)
	}

	// 3. Moving cursor onto the FARTHEST quick-action button (More) MUST NOT collapse the strip!
	setTimelineHover(qaMore.x+qaMore.w/2, qaMore.y+qaMore.h/2)
	groups.drawChat(split(), H-composerH)
	if len(timelineQuickActions) < 3 {
		t.Fatalf("quick-action strip collapsed when cursor moved onto More button: %+v", timelineQuickActions)
	}

	// 4. Hovering the bottom-right quick-react button opens floating .reaction-emoji-list with 6 official emojis.
	qr := timelineQuickReactHits[0]
	setTimelineHover(qr.x+qr.w/2, qr.y+qr.h/2)
	groups.drawChat(split(), H-composerH)
	if !timelineReactPopup.open || len(timelineReactPopup.emojiHits) < 6 {
		t.Fatalf("hovering quick-react button must open 6-emoji picker popup, got %+v", timelineReactPopup)
	}
	// Clicking Heart (index 1) sends reaction and closes popup.
	heartHit := timelineReactPopup.emojiHits[1]
	if !timelineClick(heartHit.x+heartHit.w/2, heartHit.y+heartHit.h/2) {
		t.Fatal("clicking Heart in hover emoji picker did not register")
	}
	if timelineReactPopup.open {
		t.Fatal("hover emoji picker must close after selecting emoji")
	}
	groups.drawChat(split(), H-composerH)
	if len(reactionHits) == 0 {
		t.Fatal("expected reaction pill after clicking Heart in hover emoji picker")
	}

	// 5. Clicking quick-react circle directly performs 1-click reaction (no vertical menu opened!).
	menuItems = nil
	qr = timelineQuickReactHits[0]
	if !timelineClick(qr.x+qr.w/2, qr.y+qr.h/2) {
		t.Fatal("1-click quick-react did not register")
	}
	if len(menuItems) != 0 {
		t.Fatalf("1-click quick-react must not open vertical context menu, got %d items", len(menuItems))
	}

	// 6. Outgoing reaction container flips to left-aligned (x + 12).
	s.Add(event.GroupMessage{
		GroupID: "u200",
		Message: model.Message{
			MsgID:       "m-out-react",
			CliMsgID:    "cli-or-1",
			UIDFrom:     "self",
			SenderName:  "Bạn",
			TimestampMS: base + 5000,
			MsgType:     model.MsgTypeText,
			Content:     "Ok luôn, hẹn 9h sáng mai nhé!",
		},
	})
	s.ReactBy("u200", "m-out-react", "u200", "👍", time.UnixMilli(base+6000))
	groups.refresh()
	if len(groups.page) > 0 && groups.page[0].ID == "m-out-react" {
		groups.page[0].Self = true
	}
	clearTimelineHover()
	groups.drawChat(split(), H-composerH)
	bOut, okOut := timelineFindBubble("m-out-react")
	if !okOut {
		t.Fatal("m-out-react bubble not rendered")
	}
	var outReactHit *messageHit
	for i := range reactionHits {
		if reactionHits[i].m.ID == "m-out-react" {
			outReactHit = &reactionHits[i]
			break
		}
	}
	if outReactHit == nil {
		t.Fatal("outgoing message reaction pill missing")
	}
	// Real Zalo PC v2 CSS (.message-reaction-container-v2.me { right: 4px; bottom: -13px; left: auto }):
	// outgoing reaction pill is right-aligned so it never overlaps the bottom-left timestamp.
	wantRight := bOut.x + bOut.w - 4
	if outReactHit.x+outReactHit.w != wantRight {
		t.Fatalf("outgoing reaction pill must be right-aligned at right:4px (%d), got right=%d (hit=%+v bubble=%+v)", wantRight, outReactHit.x+outReactHit.w, outReactHit, bOut)
	}
	if outReactHit.x < bOut.x+48 {
		t.Fatalf("outgoing reaction pill overlaps bottom-left timestamp area: hit=%+v bubble=%+v", outReactHit, bOut)
	}
}

func TestP6ATextSelectionDragDoubleTripleClickCtrlCAndPartialQuote(t *testing.T) {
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
	s.DescribeFriend("201", "Tuấn", "")
	base := time.Date(2026, 12, 18, 15, 0, 0, 0, time.Local).UnixMilli()
	groupsMsg := inbox.Message{
		ID:     "m-sel-1",
		UID:    "201",
		Sender: "Tuấn",
		Plain:  true,
		Text:   "Mã chuyển khoản 1234567890 Vietcombank nhé",
		At:     base,
	}
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 780
	groups.page = []inbox.Message{groupsMsg}
	groups.drawChat(split(), H-composerH)

	if len(timelineTextBoxes) == 0 {
		t.Fatal("expected timelineTextBoxes to be registered during drawChat")
	}
	tb := timelineTextBoxes[0]
	if len(tb.spans) == 0 {
		t.Fatal("expected non-empty text spans in timelineTextBox")
	}
	sp := tb.spans[0]

	// 1. Click-drag across middle of text -> selects substring & shows .partial-quote-popper on mouseup.
	startX := sp.x + 12
	endX := sp.x + sp.w - 12
	midY := sp.y + sp.h/2
	timelineTextMouseDown(startX, midY, 1)
	if !timelineTextSel.dragging {
		t.Fatal("mousedown on text span must start dragging selection")
	}
	if !timelineTextMouseMove(endX, midY) {
		t.Fatal("dragging across text span must update focus offset")
	}
	if !timelineTextMouseUp(endX, midY) {
		t.Fatal("mouseup after drag must consume event and show popper")
	}
	sub := timelineSelectedSubstring()
	if sub == "" || !strings.Contains(groupsMsg.Text, sub) {
		t.Fatalf("unexpected selected substring %q from %q", sub, groupsMsg.Text)
	}
	if !timelineTextSel.showPopper {
		t.Fatal("partial-quote-popper must be enabled after drag selection")
	}

	// Re-draw to paint --B30 selection highlight + popper geometry.
	groups.drawChat(split(), H-composerH)
	if timelineTextSel.quoteBtnRect.W <= 0 || timelineTextSel.copyBtnRect.W <= 0 {
		t.Fatalf("partial-quote-popper buttons not laid out: quote=%+v copy=%+v",
			timelineTextSel.quoteBtnRect, timelineTextSel.copyBtnRect)
	}

	// 2. Click "Trích dẫn" in popper -> sets replyTo with selected excerpt & focuses draft!
	qx := int(timelineTextSel.quoteBtnRect.X + timelineTextSel.quoteBtnRect.W/2)
	qy := int(timelineTextSel.quoteBtnRect.Y + timelineTextSel.quoteBtnRect.H/2)
	if !timelineClick(qx, qy) {
		t.Fatal("clicking Trích dẫn in partial-quote-popper failed")
	}
	if replyTo == nil || replyTo.Text != strings.TrimSpace(sub) || focus != "draft" {
		t.Fatalf("partial quote mismatch: replyTo=%+v want excerpt=%q focus=%q", replyTo, strings.TrimSpace(sub), focus)
	}
	replyTo = nil
	focus = ""

	// 3. Double-click word selects word; triple-click selects full paragraph; Esc clears.
	timelineTextMouseDown(sp.x+sp.w/2, midY, 2)
	wordSel := timelineSelectedSubstring()
	if wordSel == "" || strings.Contains(wordSel, " ") {
		t.Fatalf("double-click should select single word, got %q", wordSel)
	}
	timelineTextMouseDown(sp.x+sp.w/2, midY, 3)
	paraSel := timelineSelectedSubstring()
	if paraSel != groupsMsg.Text {
		t.Fatalf("triple-click should select full paragraph %q, got %q", groupsMsg.Text, paraSel)
	}
	keyWithMods(27, false, false)
	if timelineSelectedSubstring() != "" {
		t.Fatal("Esc must clear active timeline text selection")
	}
}

func TestP6ABubbleLinkNoHijackAvatar40Seen4SlotsFABAndMultiSelect(t *testing.T) {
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
	s.DescribeFriend("300", "Lan", "")
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 820
	base := time.Date(2026, 12, 18, 16, 0, 0, 0, time.Local).UnixMilli()

	// 1. Clicking non-link text in a bubble containing a URL MUST NOT open linkMenu!
	msgWithURL := inbox.Message{
		ID:     "m-url-1",
		UID:    "300",
		Sender: "Lan",
		Plain:  true,
		Text:   "Xem trang này nhé https://zalo.me/pc cảm ơn nhiều",
		At:     base,
	}
	groups.page = []inbox.Message{msgWithURL}
	groups.drawChat(split(), H-composerH)
	bURL, ok := timelineFindBubble("m-url-1")
	if !ok {
		t.Fatal("m-url-1 bubble missing")
	}
	// Incoming avatar must be 40px (avaM) and clickable!
	if len(timelineAvatarHits) != 1 || timelineAvatarHits[0].w != avaM || timelineAvatarHits[0].h != avaM {
		t.Fatalf("expected 40x40 (avaM) clickable incoming avatar hit, got %+v", timelineAvatarHits)
	}
	dismissSheet()
	desktopClick(bURL.x+16, bURL.y+16)
	if sheet != nil {
		t.Fatalf("clicking plain text in bubble containing URL hijacked click into sheet: %+v", sheet.title)
	}

	// 2. 1-1 Seen fallback renders peer's 15x15 avatar even without explicit detail.peers map.
	groups.page = []inbox.Message{
		{ID: "m-1on1-seen", Self: true, Plain: true, Text: "Nhận được chưa?", SendState: "Đã xem", At: base + 1000},
	}
	groups.drawChat(split(), H-composerH)
	if len(timelineStatusPills) != 1 || timelineStatusPills[0].state != "seen" || len(timelineStatusPills[0].seenUIDs) != 1 {
		t.Fatalf("1-1 seen status must fall back to peer avatar, got %+v", timelineStatusPills)
	}

	// 3. Scroll-to-bottom FAB is 40x40 and does NOT have the old 65x65 click trap outside its bounds!
	groups.page = []inbox.Message{
		{ID: "m-2", UID: "300", Sender: "Lan", Plain: true, Text: "Tin 2", At: base + 2000},
		{ID: "m-1", UID: "300", Sender: "Lan", Plain: true, Text: "Tin 1", At: base + 1000},
	}
	groups.pageOffset = 1
	groups.captureScrollAnchor()
	timelineState.unreadExtra = 4
	groups.drawChat(split(), H-composerH)
	if int(timelineFabRect.W) != 40 || int(timelineFabRect.H) != 40 {
		t.Fatalf("expected 40x40 FAB, got %+v", timelineFabRect)
	}
	// Clicking inside the old 65x65 trap (just left of the 40x40 FAB) MUST NOT jump to latest!
	trapX := int(timelineFabRect.X) - 6
	trapY := int(timelineFabRect.Y) + 10
	desktopClick(trapX, trapY)
	if groups.atLatest() {
		t.Fatal("old 65x65 click trap outside 40x40 FAB still hijacked click to groups.latest()")
	}
	// Clicking inside actual 40x40 FAB jumps to latest!
	desktopClick(int(timelineFabRect.X)+20, int(timelineFabRect.Y)+20)
	if !groups.atLatest() {
		t.Fatal("clicking actual 40x40 FAB must jump to latest")
	}

	// 4. Multi-select: single-row toolbar, no "Lưu", has "Tải về", hides "Thu hồi" in Cloud,
	// guards disabled clicks, keeps avatar visible, supports Shift+Click range select!
	groups.page = []inbox.Message{
		{ID: "ms-3", UID: "300", Sender: "Lan", Plain: true, Text: "Tin 3", At: base + 3000},
		{ID: "ms-2", UID: "300", Sender: "Lan", Plain: true, Text: "Tin 2", At: base + 2000},
		{ID: "ms-1", UID: "300", Sender: "Lan", Plain: true, Text: "Tin 1", At: base + 1000},
	}
	pickMessage(groups.page[0])
	groups.drawChat(split(), H-composerH)
	groups.selection.draw(split())

	// Avatar stays visible in multi-select (ms-1 is first in block).
	bFirst, ok := timelineFindBubble("ms-1")
	if !ok || !bFirst.hasAvatar {
		t.Fatalf("incoming avatar must remain visible in multi-select mode: %+v", bFirst)
	}
	// Verify button set: Sao chép, Chuyển tiếp, Tải về, Thu hồi, Xóa (NO "Lưu"!).
	btns := groups.selection.buttons()
	labels := make([]string, len(btns))
	for i, b := range btns {
		labels[i] = b.label
		if b.label == "Lưu" {
			t.Fatalf("improvised Lưu button must be removed from multi-select toolbar: %+v", btns)
		}
	}
	if len(btns) != 5 || labels[0] != "Sao chép" || labels[1] != "Chuyển tiếp" || labels[2] != "Tải về" || labels[3] != "Thu hồi" || labels[4] != "Xóa" {
		t.Fatalf("unexpected multi-select buttons: %v", labels)
	}
	// Clicking disabled "Tải về" (plain text messages have no media) must be a no-op (no toast!).
	toast = ""
	for _, bh := range groups.selection.btnHits {
		if bh.btn.label == "Tải về" {
			if !bh.btn.disabled {
				t.Fatal("Tải về should be disabled when only plain text is selected")
			}
			groups.selection.click(int(bh.r.X+bh.r.W/2), int(bh.r.Y+bh.r.H/2))
		}
	}
	if toast != "" {
		t.Fatalf("clicking disabled multi-select button must be guarded, got toast=%q", toast)
	}
	// Shift+Click range select from ms-3 to ms-1 selects all 3 messages!
	groups.selection.clickWithShift(bFirst.x+10, bFirst.y+10, true)
	if len(groups.selection.items) != 3 {
		t.Fatalf("Shift+Click range select expected 3 items, got %d", len(groups.selection.items))
	}
	// Cancel ("Hủy") closes multi-select cleanly.
	groups.selection.click(int(groups.selection.cancelRect.X+10), int(groups.selection.cancelRect.Y+10))
	if groups.picking() {
		t.Fatal("clicking Hủy must exit multi-select mode")
	}

	// Verify "Thu hồi" is hidden in Cloud của tôi.
	sCloud := inbox.NewPrivate()
	defer sCloud.Close()
	sCloud.DescribeFriend("999", "Cloud của tôi", "")
	installGroups(sCloud, 1)
	groups.rows[0].ID = "u999"
	groups.selection = &messageSelection{
		thread: "u999",
		items:  map[string]inbox.Message{"c1": {ID: "c1", Self: true, Plain: true, Text: "Ghi chú", At: base}},
	}
	for _, b := range groups.selection.buttons() {
		if b.label == "Thu hồi" {
			t.Fatalf("Thu hồi must be hidden in Cloud của tôi, got %+v", groups.selection.buttons())
		}
	}
}

func TestP6ALockViewMemberSeenFallbackAndSignAdminMsgAndCenteredECard(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)
	resetThreadPolicies()
	t.Cleanup(resetThreadPolicies)

	// Centered alignment check for ECard and NotePin.
	ecardMsg := inbox.Message{ID: "ec-1", Extra: `{"type":"chat.ecard","text":"Chúc mừng"}`}
	if !timelineIsCenteredMessage(ecardMsg, ecardMsg.Details()) {
		t.Fatal("timelineIsCenteredMessage must return true for inbox.MsgTypeECard")
	}
	noteMsg := inbox.Message{ID: "np-1", Extra: `{"type":"group.note","text":"Ghi chú"}`}
	if !timelineIsCenteredMessage(noteMsg, noteMsg.Details()) {
		t.Fatal("timelineIsCenteredMessage must return true for inbox.MsgTypeNotePin")
	}

	// Location quote thumb hasThumb=true and height=52 (cliMsgType 6 -> MsgTypeLocation).
	locQuote := inbox.FromModel(model.Message{
		MsgID:       "q-loc",
		CliMsgID:    "cli-q-loc",
		UIDFrom:     "u2",
		SenderName:  "Lan",
		TimestampMS: time.Date(2026, 12, 18, 17, 0, 0, 0, time.Local).UnixMilli(),
		MsgType:     model.MsgTypeText,
		Content:     "Ở đây nhé",
		Quote: &model.QuoteData{
			GlobalMsgID: "loc-orig",
			OwnerID:     "u1",
			FromD:       "An",
			CliMsgType:  6,
			Msg:         "Hồ Hoàn Kiếm",
		},
	}, "4900", false)
	qv := buildTimelineQuote(nil, locQuote, locQuote.Details(), nil)
	if !qv.show || !qv.hasThumb || qv.h != 52 || qv.kind != model.MsgTypeLocation {
		t.Fatalf("location quote should reserve thumbnail geometry: %+v", qv)
	}

	// Group LockViewMember hides seen avatars for non-admin member + signAdminMsg highlights leader msg.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("4900", "Cộng đồng", 120)
	installGroups(s, 1)
	live, infoOpen = true, false
	local = nil
	W, H = 1120, 820
	setThreadPolicy("4900", threadPolicy{
		KnownGroup: true,
		Role:       roleMember,
		CreatorID:  "1001",
		AdminIDs:   []model.ID{"1002"},
		Setting: model.GroupSetting{
			LockViewMember: 1,
			SignAdminMsg:   1,
		},
	})
	online = &network{
		hidden: knownHiddenState(),
		activity: activityState{
			byMessage: map[receiptKey]receiptDetail{
				{normalizeOutboxThread("4900"), "m-seen-lock"}: {
					peers: map[model.ID]byte{"2001": readByPeer, "2002": readByPeer},
				},
			},
		},
	}
	base := time.Date(2026, 12, 18, 17, 0, 0, 0, time.Local).UnixMilli()
	groups.page = []inbox.Message{
		{ID: "m-seen-lock", Self: true, Plain: true, Text: "Test lockViewMember", SendState: "Đã xem", At: base + 1000},
		{ID: "m-leader", UID: "1001", Sender: "Trưởng nhóm", Plain: true, Text: "Thông báo quan trọng", At: base},
	}
	groups.drawChat(split(), H-composerH)
	if len(timelineStatusPills) != 1 || len(timelineStatusPills[0].seenUIDs) != 0 || timelineStatusPills[0].label != "Đã xem" {
		t.Fatalf("LockViewMember must hide individual seen avatars for non-admins and fall back to Đã xem pill: %+v", timelineStatusPills)
	}
	if !isAdminHighlightedMessage(groups, groups.page[1]) {
		t.Fatal("leader message must trigger signAdminMsg highlight")
	}
	if timelineSenderGroupRole(groups, groups.page[1]) != "Trưởng nhóm" {
		t.Fatalf("expected Trưởng nhóm role badge for creator, got %q", timelineSenderGroupRole(groups, groups.page[1]))
	}
}

func TestP6ACursorZeroSpinHoverGraceDoubleClickReplyAndLinkText(t *testing.T) {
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
	s.DescribeFriend("401", "Hải", "")
	base := time.Date(2026, 12, 18, 18, 0, 0, 0, time.Local).UnixMilli()
	installGroups(s, 1)
	live, infoOpen = true, false
	online, local = nil, nil
	W, H = 1120, 820

	linkMsg := inbox.Message{
		ID:     "m-link-with-text",
		UID:    "401",
		Sender: "Hải",
		Plain:  true,
		Text:   "Xem bài viết này nè https://zalo.me/pc hay lắm",
		At:     base,
	}
	groups.page = []inbox.Message{linkMsg}
	groups.drawChat(split(), H-composerH)

	b, ok := timelineFindBubble("m-link-with-text")
	if !ok {
		t.Fatal("m-link-with-text bubble missing")
	}
	// Cursor over plain text span -> IBEAM; over inline link -> HAND; over incoming avatar -> HAND; empty -> ARROW.
	if len(timelineTextBoxes) == 0 || len(timelineTextBoxes[0].spans) == 0 {
		t.Fatal("expected text spans registered for linkMsg")
	}
	foundPlain, foundLink := false, false
	for _, sp := range timelineTextBoxes[0].spans {
		cx, cy := sp.x+sp.w/2, sp.y+sp.h/2
		cur := resolveTimelineCursor(cx, cy)
		if sp.isLink {
			foundLink = true
			if cur != sdlCursorHand {
				t.Fatalf("expected HAND cursor over inline link %q, got %d", sp.linkURL, cur)
			}
		} else if strings.TrimSpace(sp.text) != "" {
			foundPlain = true
			if cur != sdlCursorIBeam {
				t.Fatalf("expected IBEAM cursor over plain text %q, got %d", sp.text, cur)
			}
		}
	}
	if !foundPlain || !foundLink {
		t.Fatalf("expected both plain and link spans in textView: plain=%v link=%v spans=%+v", foundPlain, foundLink, timelineTextBoxes[0].spans)
	}
	if len(timelineAvatarHits) == 0 || resolveTimelineCursor(timelineAvatarHits[0].x+20, timelineAvatarHits[0].y+20) != sdlCursorHand {
		t.Fatalf("expected HAND cursor over clickable 40px avatar")
	}
	if cur := resolveTimelineCursor(chatLeft()+8, top+8); cur != sdlCursorArrow {
		t.Fatalf("expected ARROW cursor over empty timeline space, got %d", cur)
	}

	// Hover grace timer keeps bubble hovered for 100ms after leaving band and expires cleanly.
	updateTimelineHoverGrace("m-link-with-text", time.Now())
	if !timelineHoverGraceActive("m-link-with-text", time.Now()) {
		t.Fatal("expected hover grace active immediately after update")
	}
	if timelineHoverGraceActive("m-link-with-text", time.Now().Add(150*time.Millisecond)) {
		t.Fatal("expected hover grace expired after 150ms")
	}

	// Double-click bubble padding -> quick-reply sets replyTo & focuses draft.
	replyTo = nil
	focus = ""
	if !timelineDoubleClickReply(b.x+4, b.y+4) || replyTo == nil || replyTo.ID != "m-link-with-text" || focus != "draft" {
		t.Fatalf("double-click reply failed: replyTo=%+v focus=%q", replyTo, focus)
	}
	replyTo = nil

	// Unread boundary capture survives zeroing row.Unread (simulating markRead).
	groups.rows[0].Unread = 1
	captureThreadUnreadBoundary(groups.rows[0].ID, groups.rows[0].Unread)
	groups.rows[0].Unread = 0
	if bid := groups.resolveUnreadBoundary(groups.page); bid != "m-link-with-text" {
		t.Fatalf("unread boundary did not survive markRead zeroing Unread: got %q", bid)
	}

	// LK-01: MsgTypeLink card renders sender m.Text above the link preview card (both text box and link bubble present).
	linkCardMsg := inbox.FromModel(model.Message{
		MsgID:       "m-link-card-1",
		CliMsgID:    "cli-lc-1",
		UIDFrom:     "401",
		SenderName:  "Hải",
		TimestampMS: base + 5000,
		MsgType:     model.MsgTypeLink,
		Content:     "Gửi bạn link tài liệu mới nhất nhé https://go.dev/doc",
		Attachment: &model.Attachment{
			Href:        "https://go.dev/doc",
			Title:       "Go Documentation",
			Description: "Official Go docs",
		},
	}, "u401", false)
	linkCardMsg.Text = "Gửi bạn link tài liệu mới nhất nhé https://go.dev/doc"
	groups.page = []inbox.Message{linkCardMsg}
	groups.drawChat(split(), H-composerH)
	if len(timelineTextBoxes) == 0 || !strings.Contains(timelineTextBoxes[0].fullText, "tài liệu mới nhất") {
		t.Fatalf("MsgTypeLink must render sender m.Text above link preview card, got textBoxes=%+v", timelineTextBoxes)
	}

	// Rounded RGBA + PC asset live SDL2 blit smoke test (zero panic, caches texture).
	src := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 30, G: 120, B: 240, A: 255})
		}
	}
	drawRoundedRGBA("p6a-smoke-rgba", src, 10, 10, 32, 32, 8, 0, 0, 8, true)
	if !drawPCAssetRounded("chat_bubble_map.png", 50, 10, 40, 40, 4, 4, 4, 4, true) {
		t.Fatal("drawPCAssetRounded(chat_bubble_map.png) failed")
	}
	for _, def := range pcReactions {
		if !drawPCAsset(def.assetName, 100, 10, 16, 16) {
			t.Fatalf("drawPCAsset failed for official reaction SVG %q", def.assetName)
		}
	}
}

func TestP6ASysCursorSessionResetAndStaleBannerHoverGuard(t *testing.T) {
	// 1. Verify bindSystemCursors() does not burn cursorBindOnce when sdlHandle == 0,
	//    and setSystemCursor() invalidates cached SDL_Cursor* across SDL sessions.
	oldHandle := sdlHandle
	oldLive := sdlWindowLive
	oldWin, oldRen, oldFrame := win, renderer, frame
	oldCreate, oldSet, oldDef := sdlCreateSysCursor, sdlSetCursor, sdlGetDefaultCur
	oldCursors := sysCursors
	oldCurWin, oldCurRen, oldCurDef, oldCurFrame := sysCursorsWin, sysCursorsRenderer, sysCursorsDefCur, sysCursorsFrame
	oldActive := activeSystemCursor
	t.Cleanup(func() {
		sdlHandle = oldHandle
		sdlWindowLive = oldLive
		win, renderer, frame = oldWin, oldRen, oldFrame
		sdlCreateSysCursor, sdlSetCursor, sdlGetDefaultCur = oldCreate, oldSet, oldDef
		sysCursors = oldCursors
		sysCursorsWin, sysCursorsRenderer, sysCursorsDefCur, sysCursorsFrame = oldCurWin, oldCurRen, oldCurDef, oldCurFrame
		activeSystemCursor = oldActive
		cursorBindOnce = sync.Once{}
	})

	cursorBindOnce = sync.Once{}
	sdlHandle = 0
	bindSystemCursors()
	ranAfterZeroHandle := false
	cursorBindOnce.Do(func() { ranAfterZeroHandle = true })
	if !ranAfterZeroHandle {
		t.Fatal("bindSystemCursors() burned cursorBindOnce when sdlHandle == 0")
	}

	var nextCur uintptr = 0x5000
	var setLog []uintptr
	sdlCreateSysCursor = func(kind int32) uintptr {
		nextCur++
		return nextCur
	}
	sdlSetCursor = func(cur uintptr) {
		setLog = append(setLog, cur)
	}
	var defCur uintptr = 0x9001
	sdlGetDefaultCur = func() uintptr { return defCur }
	sysCursors = [12]uintptr{}
	sysCursorsWin, sysCursorsRenderer, sysCursorsDefCur, sysCursorsFrame = 0, 0, 0, 0
	activeSystemCursor = -1

	// Session 1: live SDL window allocates and caches cursor.
	sdlWindowLive = true
	win, renderer, frame = 0x1001, 0x2001, 10
	setSystemCursor(sdlCursorHand)
	if len(setLog) != 1 || setLog[0] != 0x5001 {
		t.Fatalf("session 1 expected cursor 0x5001, got log=%x", setLog)
	}
	// Same session + same cursor -> no-op.
	setSystemCursor(sdlCursorHand)
	if len(setLog) != 1 {
		t.Fatalf("repeat setSystemCursor in same session should not call SDL_SetCursor again: log=%x", setLog)
	}

	// Session 2: simulated shutdown() -> initSDL() with new window pointer must invalidate cache!
	win, renderer, frame = 0x1002, 0x2002, 1
	defCur = 0x9002
	setSystemCursor(sdlCursorHand)
	if len(setLog) != 2 || setLog[1] == setLog[0] {
		t.Fatalf("session 2 reused freed cursor across window restart: log=%x", setLog)
	}

	// Shutdown state (!sdlWindowLive): clears cache and does not invoke SDL_SetCursor.
	sdlWindowLive = false
	win, renderer, frame = 0, 0, 0
	setSystemCursor(sdlCursorArrow)
	if len(setLog) != 2 || sysCursors[sdlCursorHand] != 0 || sysCursorsWin != 0 {
		t.Fatalf("shutdown state must clear sysCursors without calling SDL_SetCursor: log=%x cached=%x win=%x",
			setLog, sysCursors[sdlCursorHand], sysCursorsWin)
	}

	// 2. Verify stale timelineBannerStackRect / pinOpen do not swallow resolveUIHover when groups == nil.
	resetP1TestState(t)
	oldPinOpen := pinOpen
	t.Cleanup(func() { pinOpen = oldPinOpen })

	timelineBannerStackRect = rr(navEnd, top, 600, 180)
	timelineBannerHits = []timelineBannerHit{{r: rr(navEnd+10, top+10, 200, 40), kind: "pin"}}
	pinMoreRect = rr(navEnd+500, top+10, 24, 24)
	pinExpandRect = rr(navEnd+460, top+10, 36, 24)
	pinDropRows = []pinDropRowHit{{idx: 0, rowRect: rr(navEnd+10, top+50, 300, 40)}}
	pinOpen = true
	groups = nil
	timelineBubbles = []timelineBubbleMeta{
		{msgID: "m-stale-guard", x: navEnd + 70, y: top + 120, w: 180, h: 48, self: false},
	}

	got := resolveUIHover(navEnd+100, top+140)
	if got.zone != hoverTimelineBubble || got.msg != "m-stale-guard" {
		t.Fatalf("stale banner/pin state with groups==nil swallowed bubble hover: got %+v", got)
	}

	clearTimelineHover()
	if timelineBannerStackRect.W != 0 || len(timelineBannerHits) != 0 || len(pinDropRows) != 0 || pinMoreRect.W != 0 || pinExpandRect.W != 0 {
		t.Fatalf("clearTimelineHover() must clear banner/pin hit state: stack=%+v hits=%d rows=%d more=%+v exp=%+v",
			timelineBannerStackRect, len(timelineBannerHits), len(pinDropRows), pinMoreRect, pinExpandRect)
	}
}
