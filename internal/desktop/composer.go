package desktop

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"github.com/rivo/uniseg"
	"zalo-go/internal/inbox"
)

const (
	keyHome          = 1073741898
	keyEnd           = 1073741901
	keyRight         = 1073741903
	keyLeft          = 1073741904
	keyDownArrow     = 1073741905
	keyUpArrow       = 1073741906
	draftLimit       = 4096
	typingDebounce   = 4 * time.Second
	typingMaxThreads = 256

	composerToolH        = pcComposerBarH // 40px (.chat-box-bar)
	composerInputMinH    = 50             // 10px top + 30px line/btns + 10px bottom
	composerLockBarH     = 56             // .lockSendMessageBox min-height: 56px
	composerLineH        = 22
	composerInputPadY    = pcInputPadY // 10px
	composerActionBtnSz  = 30
	composerActionBtnGap = 6
	composerHeadingGap   = 8
	composerQuoteBannerH = 52 // 8px pad + 36px content + 8px pad
	composerUrgencyChipH = 32 // 6px pad + 20px content + 6px pad
	composerLinkPreviewH = 80 // 8px pad + 64px thumb + 8px pad
	composerPreviewTrayH = 120
	composerRTFToolRowH  = 38 // 4px gap + 30px tools + 4px pad
)

func selectedSendLocked() bool {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	r := groups.rows[selected]
	if r.Direct || r.Left {
		return false
	}
	policy := policyForThread(r.ID)
	return policy.KnownGroup && policy.Setting.LockSendMsg != 0 && !isAdminRole(policy.Role)
}

func selectedPeerBlocked() bool {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	r := groups.rows[selected]
	if !r.Direct || r.Left || isCloudThreadSlot(selected) {
		return false
	}
	if r.Blocked {
		return true
	}
	uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
	return uid != "" && isPeerBlocked(uid)
}

func selectedIsCommunity() bool {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	r := groups.rows[selected]
	if r.IsCommunity {
		return true
	}
	if rightPanel.threadID == r.ID && rightPanel.admin.loaded && rightPanel.admin.isCommunity {
		return true
	}
	return false
}

func composerLockReason() string {
	if groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].Left {
		return "left"
	}
	if selectedSendLocked() {
		return "locked"
	}
	if selectedPeerBlocked() {
		return "blocked"
	}
	if live && online == nil {
		return "offline"
	}
	return ""
}

func composerReadOnly() bool {
	return selectedPopout() != nil || composerLockReason() != ""
}

// ============================================================================
// 56px .lockSendMessageBox Bar (4 Exact Upstream Variants + Clickable Links)
// ============================================================================

type lockBarLinkHit struct {
	rect    shellRect
	key     string
	onClick func()
}

var (
	composerLockLinks    []lockBarLinkHit
	composerLockHoverKey string
)

type lockBarSegment struct {
	text    string
	linkKey string
	onClick func()
}

func buildComposerLockSegments() []lockBarSegment {
	reason := composerLockReason()
	switch reason {
	case "left":
		return []lockBarSegment{
			{text: "Bạn không thể gửi tin nhắn vào nhóm được nữa"},
		}
	case "locked":
		if selectedIsCommunity() {
			return []lockBarSegment{
				{text: "Chỉ "},
				{text: "trưởng/phó cộng đồng", linkKey: "lock:members", onClick: func() { openRightPanelScreen(rpMembers) }},
				{text: " được gửi tin nhắn vào cộng đồng. "},
				{text: "Tìm hiểu thêm", linkKey: "lock:help", onClick: func() { openExternalLinkSafe("https://help.zalo.me") }},
			}
		}
		return []lockBarSegment{
			{text: "Chỉ "},
			{text: "trưởng/phó nhóm", linkKey: "lock:members", onClick: func() { openRightPanelScreen(rpMembers) }},
			{text: " được gửi tin nhắn vào nhóm. "},
			{text: "Tìm hiểu thêm", linkKey: "lock:help", onClick: func() { openExternalLinkSafe("https://help.zalo.me") }},
		}
	case "blocked":
		noun := "người này"
		var uid model.ID
		var name string
		if groups != nil && selected >= 0 && selected < len(groups.rows) {
			r := groups.rows[selected]
			if r.IsOA {
				noun = "OA này"
			}
			uid = model.ID(strings.TrimPrefix(r.ID.String(), "u"))
			if selected < len(people) {
				name = people[selected].name
			}
		}
		slot := selected
		return []lockBarSegment{
			{text: "Bỏ chặn để gửi tin nhắn tới " + noun + ". "},
			{text: "Bỏ chặn", linkKey: "lock:unblock", onClick: func() { unblockPeerFromBanner(slot, uid, name) }},
		}
	case "offline":
		detail := "Chỉ đọc · Tin mới từ lúc đăng nhập"
		if groups != nil && groups.status != "" {
			detail += " · " + groups.status
		}
		return []lockBarSegment{{text: detail}}
	default:
		return nil
	}
}

func drawComposerLockBar(cl, r, bottom, compH int) {
	p := theme
	composerLockLinks = composerLockLinks[:0]
	if composerLockReason() == "offline" {
		cx := (cl + r) / 2
		title := "Chỉ đọc · Tin mới từ lúc đăng nhập"
		const iconSz = 16
		const iconGap = 6
		tw := width(title, pcFontBody, 1)
		tot := iconSz + iconGap + tw
		sx := cx - tot/2
		ico("Info_24_Line", sx+iconSz/2, bottom+18, iconSz, p.accent)
		str(sx+iconSz+iconGap, bottom+18, pcFontBody, title, p.fg, 1)
		if groups != nil && groups.status != "" {
			center(cx, bottom+39, pcFontSmall, trim(groups.status, max(80, r-cl-32), pcFontSmall, 0), p.sub, 0)
		}
		return
	}
	segs := buildComposerLockSegments()
	if len(segs) == 0 {
		return
	}
	const iconSz = 24
	const iconGap = 8
	fontSz := pcFont16
	availW := max(80, r-cl-40)
	totalW := iconSz + iconGap
	for _, s := range segs {
		totalW += width(s.text, fontSz, 0)
	}
	// Step down to 14px cleanly only on ultra-narrow panes so interactive links stay visible.
	if totalW > availW {
		fontSz = pcFontBody
		totalW = iconSz + iconGap
		for _, s := range segs {
			totalW += width(s.text, fontSz, 0)
		}
	}
	cy := bottom + compH/2
	startX := cl + max(20, (r-cl-min(totalW, availW))/2)
	ico("Info_24_Line", startX+iconSz/2, cy, iconSz, p.accent)
	x := startX + iconSz + iconGap
	maxX := r - 16
	for _, seg := range segs {
		if x >= maxX {
			break
		}
		rem := maxX - x
		shown := trim(seg.text, rem, fontSz, 0)
		sw := width(shown, fontSz, 0)
		col := p.label
		if seg.linkKey != "" {
			col = p.link
			if composerLockHoverKey == seg.linkKey {
				col = p.linkHover
			}
		}
		str(x, cy, fontSz, shown, col, 0)
		if seg.linkKey != "" && sw > 0 {
			hr := shellRect{x, cy - 12, sw, 24}
			if composerLockHoverKey == seg.linkKey {
				fill(x, cy+9, sw, 1, col)
			}
			composerLockLinks = append(composerLockLinks, lockBarLinkHit{
				rect:    hr,
				key:     seg.linkKey,
				onClick: seg.onClick,
			})
		}
		x += sw
	}
}

func composerLockBarHover(x, y int) (string, bool) {
	if !composerReadOnly() {
		changed := composerLockHoverKey != ""
		composerLockHoverKey = ""
		return "", changed
	}
	next := ""
	for _, h := range composerLockLinks {
		if h.rect.contains(x, y) {
			next = h.key
			break
		}
	}
	changed := next != composerLockHoverKey
	composerLockHoverKey = next
	return next, changed
}

func composerLockBarClick(x, y int) bool {
	if !composerReadOnly() {
		return false
	}
	for _, h := range composerLockLinks {
		if h.rect.contains(x, y) {
			if h.onClick != nil {
				h.onClick()
			}
			return true
		}
	}
	return false
}

// ============================================================================
// Inline #linkPreview & .chat-box-input__heading (Quote + Urgency + Link)
// ============================================================================

type composerLinkPreviewState struct {
	active       bool
	loading      bool
	seq          uint64
	url          string
	fetchedURL   string
	host         string
	title        string
	desc         string
	thumb        string
	dismissedURL string
}

var (
	composerLinkPrev         composerLinkPreviewState
	composerLinkFetchSeq     uint64
	composerLinkFetchCancel  context.CancelFunc
	composerLinkFetchSvc     linkServiceAPI // optional test seam; nil uses online.c
	composerLinkFetchSync    bool           // optional test seam for deterministic sync ParseLink tests
	composerQuoteBodyRect    shellRect
	composerQuoteCloseRect   shellRect
	composerUrgencyCloseRect shellRect
	composerLinkCloseRect    shellRect
	composerHeadingHoverKey  string
)

func cancelComposerLinkFetch() {
	if composerLinkFetchCancel != nil {
		composerLinkFetchCancel()
		composerLinkFetchCancel = nil
	}
}

func applyComposerLinkPreviewResult(seq uint64, rawURL string, fetched linkPreview, err error) {
	if !composerLinkPrev.active || composerLinkPrev.url != rawURL || composerLinkPrev.seq != seq {
		return
	}
	composerLinkPrev.loading = false
	composerLinkPrev.fetchedURL = rawURL
	if err != nil || fetched.State != linkPreviewReady {
		return
	}
	if fetched.Title != "" {
		composerLinkPrev.title = fetched.Title
	}
	if fetched.Description != "" {
		composerLinkPrev.desc = fetched.Description
	}
	if fetched.Thumbnail != "" {
		composerLinkPrev.thumb = fetched.Thumbnail
	}
	if fetched.Domain != "" {
		composerLinkPrev.host = fetched.Domain
	}
}

func detectFirstDraftURL(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if strings.Contains(text, "://") {
		if raw := webAddress.FindString(text); raw != "" {
			raw = strings.TrimRight(raw, ".,!?;:…’”»'")
			for strings.HasSuffix(raw, ")") && strings.Count(raw, "(") < strings.Count(raw, ")") {
				raw = strings.TrimSuffix(raw, ")")
			}
			if _, ok := parseWebAddress(raw); ok && !isDangerousURL(raw) {
				return raw
			}
		}
	}
	for _, tok := range strings.Fields(text) {
		if _, _, _, target, ok := extractInlineLinkToken(tok); ok {
			if (strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")) && !isDangerousURL(target) {
				return target
			}
		}
	}
	return ""
}

func syncComposerLinkPreview() {
	if !settingsUI.prefs.SuggestLink {
		cancelComposerLinkFetch()
		composerLinkPrev.active = false
		composerLinkPrev.loading = false
		return
	}
	u := detectFirstDraftURL(draft)
	if u == "" {
		cancelComposerLinkFetch()
		composerLinkPrev.active = false
		composerLinkPrev.loading = false
		composerLinkPrev.url = ""
		composerLinkPrev.fetchedURL = ""
		composerLinkPrev.host = ""
		composerLinkPrev.title = ""
		composerLinkPrev.desc = ""
		composerLinkPrev.thumb = ""
		return
	}
	if u == composerLinkPrev.dismissedURL {
		cancelComposerLinkFetch()
		composerLinkPrev.active = false
		composerLinkPrev.loading = false
		return
	}
	host := u
	if parsed, err := url.Parse(u); err == nil && parsed.Host != "" {
		host = parsed.Host
	}
	if cached, fresh := linkPreviews.get(u); fresh && cached.State == linkPreviewReady {
		cancelComposerLinkFetch()
		composerLinkPrev.active = true
		composerLinkPrev.loading = false
		composerLinkPrev.url = u
		composerLinkPrev.fetchedURL = u
		composerLinkPrev.host = host
		if cached.Domain != "" {
			composerLinkPrev.host = cached.Domain
		}
		composerLinkPrev.title = cached.Title
		if composerLinkPrev.title == "" {
			composerLinkPrev.title = composerLinkPrev.host
		}
		composerLinkPrev.desc = cached.Description
		if composerLinkPrev.desc == "" {
			composerLinkPrev.desc = u
		}
		composerLinkPrev.thumb = cached.Thumbnail
		return
	}
	if composerLinkPrev.active && composerLinkPrev.url == u && (composerLinkPrev.loading || composerLinkPrev.fetchedURL == u) {
		return
	}
	cancelComposerLinkFetch()
	composerLinkFetchSeq++
	seq := composerLinkFetchSeq
	composerLinkPrev.active = true
	composerLinkPrev.loading = false
	composerLinkPrev.seq = seq
	composerLinkPrev.url = u
	composerLinkPrev.fetchedURL = ""
	composerLinkPrev.host = host
	composerLinkPrev.title = host
	composerLinkPrev.desc = u
	composerLinkPrev.thumb = ""

	svc := composerLinkFetchSvc
	if svc == nil && online != nil && online.c != nil {
		svc = zaloLinkService{c: online.c}
	}
	if svc == nil {
		return
	}
	composerLinkPrev.loading = true
	if composerLinkFetchSync {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		fetched, err := fetchLinkPreview(ctx, linkPreviews, svc, u, false)
		cancel()
		applyComposerLinkPreviewResult(seq, u, fetched, err)
		return
	}
	parentCtx := context.Background()
	if online != nil && online.ctx != nil {
		parentCtx = online.ctx
	}
	ctx, cancel := context.WithTimeout(parentCtx, 12*time.Second)
	composerLinkFetchCancel = cancel
	run := func() {
		defer cancel()
		// Debounce 250ms while user is typing URL characters.
		select {
		case <-time.After(250 * time.Millisecond):
		case <-ctx.Done():
			return
		}
		fetched, err := fetchLinkPreview(ctx, linkPreviews, svc, u, false)
		if ctx.Err() != nil {
			return
		}
		postLinkUI(func() {
			applyComposerLinkPreviewResult(seq, u, fetched, err)
		})
	}
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

func dismissComposerLinkPreview() {
	cancelComposerLinkFetch()
	if composerLinkPrev.url != "" {
		composerLinkPrev.dismissedURL = composerLinkPrev.url
	}
	composerLinkPrev.active = false
	composerLinkPrev.loading = false
}

func resetComposerLinkPreview() {
	cancelComposerLinkFetch()
	composerLinkPrev = composerLinkPreviewState{}
}

func activeComposerLinkPreview() composerLinkPreviewState {
	if composerReadOnly() || groups.picking() {
		return composerLinkPreviewState{}
	}
	syncComposerLinkPreview()
	return composerLinkPrev
}

func composerHasUrgency() bool {
	return editor.text == draft && editor.urgency > 0 && !composerReadOnly() && !groups.picking()
}

func composerHeadingHeight() int {
	if composerReadOnly() || groups.picking() {
		return 0
	}
	h := 0
	count := 0
	add := func(itemH int) {
		if count > 0 {
			h += composerHeadingGap
		}
		h += itemH
		count++
	}
	if replyTo != nil {
		add(composerQuoteBannerH)
	}
	if composerHasUrgency() {
		add(composerUrgencyChipH)
	}
	if activeComposerLinkPreview().active {
		add(composerLinkPreviewH)
	}
	if count == 0 {
		return 0
	}
	return composerInputPadY + h
}

func drawQuoteBannerThumb(tx, ty int, rCard inbox.Card) int {
	p := theme
	const thumbSz = 36
	if replyTo == nil {
		return tx
	}
	thumb := replyTo.Thumb
	if thumb == "" {
		thumb = rCard.Thumbnail
	}
	switch rCard.Type {
	case model.MsgTypeContact:
		if thumb != "" {
			if t := previewTexture(thumb); t != nil {
				drawRoundedTex(t, tx, ty, thumbSz, thumbSz, thumbSz/2, thumbSz/2, thumbSz/2, thumbSz/2, true)
				return tx + thumbSz + 10
			}
		}
		label := rCard.Title
		if label == "" {
			label = replyTo.Sender
		}
		drawFallbackAvatar("qcontact:"+replyTo.ID, label, tx, ty, thumbSz)
		return tx + thumbSz + 10
	case model.MsgTypeVoice:
		circle(tx, ty, thumbSz, p.btnTonal)
		ico("videocall_sound_on", tx+thumbSz/2, ty+thumbSz/2, 18, p.accent)
		return tx + thumbSz + 10
	case model.MsgTypeFile:
		fileName := rCard.FileName
		if fileName == "" {
			fileName = rCard.Title
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(fileName)), ".")
		svg := fileSVGAssetForExt(ext, false)
		if !drawPCAsset(svg, tx+3, ty, 30, thumbSz) {
			box(tx, ty, thumbSz, thumbSz, 4, p.tile)
			ico("File_24_Line", tx+thumbSz/2, ty+thumbSz/2, 18, p.accent)
		}
		return tx + thumbSz + 10
	case model.MsgTypeLocation:
		if !drawPCAssetRounded("chat_bubble_map.png", tx, ty, thumbSz, thumbSz, 2, 2, 2, 2, true) {
			box(tx, ty, thumbSz, thumbSz, 2, p.tile)
			ico("Location_24_Line", tx+thumbSz/2, ty+thumbSz/2, 18, p.accent)
		}
		return tx + thumbSz + 10
	case model.MsgTypeSticker:
		if thumb != "" {
			if t := previewTexture(thumb); t != nil {
				drawRoundedTex(t, tx, ty, thumbSz, thumbSz, 2, 2, 2, 2, false)
				return tx + thumbSz + 10
			}
		}
		box(tx, ty, thumbSz, thumbSz, 4, p.tile)
		ico("Sticker_24_Line", tx+thumbSz/2, ty+thumbSz/2, 18, p.accent)
		return tx + thumbSz + 10
	}
	if thumb != "" {
		if t := previewTexture(thumb); t != nil {
			drawRoundedTex(t, tx, ty, thumbSz, thumbSz, 2, 2, 2, 2, true)
			return tx + thumbSz + 10
		}
		box(tx, ty, thumbSz, thumbSz, 2, p.tile)
		ico("Photo_24_Line", tx+thumbSz/2, ty+thumbSz/2, 18, p.sub)
		return tx + thumbSz + 10
	}
	if rCard.Type == model.MsgTypeVideo {
		box(tx, ty, thumbSz, thumbSz, 2, p.tile)
		ico("Video_24_Line", tx+thumbSz/2, ty+thumbSz/2, 18, p.accent)
		return tx + thumbSz + 10
	}
	return tx
}

// drawComposerHeading renders .chat-box-input__heading BELOW .chat-box-bar and ABOVE .chat-input-container:
// .quote-banner (36px thumbs, tight 20x20 close), .assist-chip_danger urgency chip, and #linkPreview (64x64).
func drawComposerHeading(cl, r, headY int) int {
	p := theme
	composerQuoteBodyRect = shellRect{}
	composerQuoteCloseRect = shellRect{}
	composerUrgencyCloseRect = shellRect{}
	composerLinkCloseRect = shellRect{}
	timelineReplyRect = rect{}

	totalH := composerHeadingHeight()
	if totalH == 0 {
		return 0
	}
	fill(cl, headY, r-cl, totalH, p.bg)
	y := headY + composerInputPadY
	innerX := cl + 12
	innerW := max(80, r-cl-24)

	// 1. Reply Quote Banner (.chat-box-input .quote-banner)
	if replyTo != nil {
		qr := shellRect{innerX, y, innerW, composerQuoteBannerH}
		composerQuoteBodyRect = qr
		timelineReplyRect = rr(cl, y, r-cl, composerQuoteBannerH)
		box(qr.X, qr.Y, qr.W, qr.H, pcQuoteBannerR, p.surfaceSubtle)
		// 2px vertical accent bar (.quote-line)
		fill(qr.X+12, qr.Y+8, pcQuoteLineW, qr.H-16, p.mentionFG)
		tx := qr.X + 12 + pcQuoteLineW + 10
		rCard := replyTo.Card()
		tx = drawQuoteBannerThumb(tx, qr.Y+8, rCard)

		closeR := shellRect{qr.right() - 8 - 20, qr.Y + 8, 20, 20}
		composerQuoteCloseRect = closeR
		closeCol := p.label
		if composerHeadingHoverKey == "quote:close" {
			closeCol = p.accent
		}
		ico("Close_24_Line", closeR.cx(), closeR.cy(), 18, closeCol)

		avail := max(40, closeR.X-tx-8)
		isPartial := replyTo.Quote != "" && replyTo.Text != "" && replyTo.Quote != replyTo.Text && strings.HasPrefix(replyTo.Text, "“")
		quoteIcon := "Quote_24_Filled"
		prefix := "Trả lời "
		if isPartial {
			quoteIcon = "PartialQuote_24_Filled"
			prefix = "Trích dẫn "
		}
		ico(quoteIcon, tx+8, qr.Y+16, 15, p.sub)
		sender := replyTo.Sender
		if replyTo.Self {
			sender = "chính bạn"
		}
		str(tx+20, qr.Y+16, pcFontSmall, trim(prefix+sender, max(20, avail-20), pcFontSmall, 1), p.fg, 1)
		previewText := quotePreviewLabel(*replyTo)
		if previewText == "" {
			previewText = displayText(replyTo.Text)
		}
		str(tx, qr.Y+36, pcFontSmall, trim(previewText, avail, pcFontSmall, 0), p.quoteFG, 0)
		y += composerQuoteBannerH + composerHeadingGap
	}

	// 2. Active Urgency Chip (.assist-chip.assist-chip_danger)
	if composerHasUrgency() {
		urgText := "Quan trọng"
		urgIcon := "Important_24_Line"
		if editor.urgency == model.UrgencyUrgent {
			urgText = "Khẩn cấp"
			urgIcon = "Alert_24_Line"
		}
		chipBg := shade(0xebecf0, 0x293a57) // --N15
		chipFG := p.err                     // --R60 (#c31818 / #e94949)
		tw := width(urgText, pcFontBody, 1)
		chipW := min(innerW, 12+20+4+tw+6+20+8)
		cr := shellRect{innerX, y, chipW, composerUrgencyChipH}
		box(cr.X, cr.Y, cr.W, cr.H, 4, chipBg)
		ico(urgIcon, cr.X+12+10, cr.cy(), 18, chipFG)
		str(cr.X+36, cr.cy(), pcFontBody, urgText, chipFG, 1)
		dismissR := shellRect{cr.right() - 8 - 20, cr.cy() - 10, 20, 20}
		composerUrgencyCloseRect = dismissR
		if composerHeadingHoverKey == "urgency:close" {
			box(dismissR.X, dismissR.Y, dismissR.W, dismissR.H, 4, shade(0xd4d7de, 0x454e59))
		}
		ico("Close_24_Line", dismissR.cx(), dismissR.cy(), 16, p.iconPrimary)
		y += composerUrgencyChipH + composerHeadingGap
	}

	// 3. Inline Link Preview (#linkPreview, 64x64 thumb)
	if lp := activeComposerLinkPreview(); lp.active {
		lr := shellRect{innerX, y, innerW, composerLinkPreviewH}
		box(lr.X, lr.Y, lr.W, lr.H, 4, p.surfaceSubtle)
		tx, ty := lr.X+8, lr.Y+8
		if lp.thumb != "" {
			if t := previewTexture(lp.thumb); t != nil {
				drawRoundedTex(t, tx, ty, 64, 64, 4, 4, 4, 4, true)
			} else {
				box(tx, ty, 64, 64, 4, p.tile)
				ico("icon-outline-link", tx+32, ty+32, 24, p.accent)
			}
		} else {
			box(tx, ty, 64, 64, 4, p.tile)
			ico("icon-outline-link", tx+32, ty+32, 24, p.accent)
		}
		closeR := shellRect{lr.right() - 8 - 20, lr.Y + 8, 20, 20}
		composerLinkCloseRect = closeR
		closeCol := p.label
		if composerHeadingHoverKey == "link:close" {
			closeCol = p.accent
		}
		ico("Close_24_Line", closeR.cx(), closeR.cy(), 18, closeCol)

		textX := tx + 64 + 12
		avail := max(40, closeR.X-textX-8)
		descLine := lp.desc
		if lp.loading && descLine == lp.url {
			descLine = "Đang tải xem trước…"
		}
		str(textX, lr.Y+24, pcFontBody, trim(lp.title, avail, pcFontBody, 1), p.fg, 1)
		str(textX, lr.Y+44, pcFontSmall, trim(descLine, avail, pcFontSmall, 0), p.sub, 0)
		str(textX, lr.Y+62, pcFontFootnote, trim(lp.host, avail, pcFontFootnote, 0), p.accent, 0)
	}
	return totalH
}

func composerHeadingHover(x, y int) (key, tip string, anchor shellRect, changed bool) {
	next := ""
	switch {
	case composerQuoteCloseRect.contains(x, y):
		next = "quote:close"
		tip = "Đóng"
		anchor = composerQuoteCloseRect
	case composerUrgencyCloseRect.contains(x, y):
		next = "urgency:close"
		tip = "Bỏ đánh dấu"
		anchor = composerUrgencyCloseRect
	case composerLinkCloseRect.contains(x, y):
		next = "link:close"
		tip = "Đóng xem trước liên kết"
		anchor = composerLinkCloseRect
	}
	changed = next != composerHeadingHoverKey
	composerHeadingHoverKey = next
	return next, tip, anchor, changed
}

func composerHeadingClick(x, y int) bool {
	if composerQuoteCloseRect.contains(x, y) {
		replyTo = nil
		composerHeadingHoverKey = ""
		return true
	}
	if composerQuoteBodyRect.contains(x, y) {
		if replyTo != nil && replyTo.ID != "" && groups != nil && selected >= 0 && selected < len(groups.rows) {
			jumpMessage(selected, groups.rows[selected].ID, replyTo.ID, "")
		}
		return true
	}
	if composerUrgencyCloseRect.contains(x, y) {
		e := currentDraft()
		if !e.standalone {
			preserveActiveDraftOnce = false
		}
		e.undo = pushEdit(e.undo, e.editState)
		e.redo = nil
		e.urgency = model.UrgencyNormal
		composerHeadingHoverKey = ""
		focus = "draft"
		return true
	}
	if composerLinkCloseRect.contains(x, y) {
		dismissComposerLinkPreview()
		composerHeadingHoverKey = ""
		focus = "draft"
		return true
	}
	return false
}

// ============================================================================
// Per-Conversation Quick-Like Emoji (EMOJI_SETTING) & Canonical Action Rects
// ============================================================================

type quickEmojiOption struct {
	code    string
	display string
	label   string
}

// The six chat-bar presets have different meanings than some input
// shortcuts. The PC stores their exact protocol strings per conversation.
var quickEmojiPresets = []quickEmojiOption{
	{code: "/-strong", display: "👍", label: "Thích"},
	{code: ":>", display: "😂", label: "Haha"},
	{code: ":o", display: "😮", label: "Wow"},
	{code: ":-((", display: "😢", label: "Buồn"},
	{code: "/-heart", display: "❤️", label: "Yêu thích"},
	{code: ":-h", display: "😡", label: "Phẫn nộ"},
}

type quickEmojiSettingState struct {
	open                             bool
	threadID                         model.ID
	current                          string
	bounds, closeR, cancelR, updateR shellRect
	hoverIdx                         int
	hits                             []shellRect
}

var quickEmojiPop = quickEmojiSettingState{hoverIdx: -1}

func validQuickEmoji(code string) bool {
	return slices.ContainsFunc(quickEmojiPresets, func(opt quickEmojiOption) bool { return opt.code == code })
}

func quickEmojiForThread(id model.ID) string {
	if id != "" && groups != nil {
		if v := personal().QuickEmoji[id]; validQuickEmoji(v) {
			return v
		}
	}
	return "/-strong"
}

func quickEmojiForSelected() string {
	return quickEmojiForThread(activeComposerThreadID())
}

func setQuickEmojiForSelected(code string) {
	tid := activeComposerThreadID()
	if tid == "" || !validQuickEmoji(code) || code == quickEmojiForThread(tid) {
		return
	}
	o := personal()
	if code == "/-strong" {
		delete(o.QuickEmoji, tid)
	} else {
		if o.QuickEmoji == nil {
			o.QuickEmoji = make(map[model.ID]string)
		}
		o.QuickEmoji[tid] = code
	}
	o.save()
}

func quickEmojiDisplay(code string) string {
	for _, opt := range quickEmojiPresets {
		if opt.code == code {
			return opt.display
		}
	}
	return "👍"
}

func openQuickEmojiSettingPopover(_ shellRect) {
	closeAllComposerPopovers()
	tid := activeComposerThreadID()
	if tid == "" {
		return
	}
	quickEmojiPop = quickEmojiSettingState{open: true, threadID: tid, current: quickEmojiForThread(tid), hoverIdx: -1}
}

func closeQuickEmojiSettingPopover() { quickEmojiPop = quickEmojiSettingState{hoverIdx: -1} }
func quickEmojiSettingOpen() bool    { return quickEmojiPop.open }

func drawQuickEmojiSettingPopover() {
	q := &quickEmojiPop
	if !q.open {
		return
	}
	if q.threadID != activeComposerThreadID() {
		closeQuickEmojiSettingPopover()
		return
	}
	p := theme
	const contentH = 16 + 20 + 16 + 82 + 16
	const h = socialModalHdrH + contentH + 68
	w := min(540, W-24)
	x, y := (W-w)/2, max(0, (H-h)/2)
	q.bounds = shellRect{x, y, w, h}
	q.closeR = shellRect{x + w - 40, y + 8, 32, 32}
	socialCurtain()
	socialModalBox(x, y, w, h)
	socialModalHeader(x, y, w, "Cập nhật biểu tượng cảm xúc", false)
	str(x+16, y+socialModalHdrH+26, 14, trim("Chọn emoji mặc định cho hội thoại này", w-32, 14, 0), p.fg, 0)
	q.hits = q.hits[:0]
	space := w - 32 - 8*(len(quickEmojiPresets)-1)
	for i, opt := range quickEmojiPresets {
		left, right := space*i/len(quickEmojiPresets), space*(i+1)/len(quickEmojiPresets)
		r := shellRect{x + 16 + left + 8*i, y + socialModalHdrH + 52, right - left, 82}
		q.hits = append(q.hits, r)
		active := opt.code == q.current
		if active {
			box(r.X, r.Y, r.W, r.H, 4, p.btnTonal)
		} else if q.hoverIdx == i {
			box(r.X, r.Y, r.W, r.H, 4, p.hover)
		}
		drawReactionEmojiIcon(opt.display, r.cx()-12, r.Y+12, 24)
		drawZaloRadio(r.cx()-9, r.Y+61, active, false)
	}
	fill(x, y+h-68, w, 1, p.line)
	q.updateR = shellRect{x + w - 16 - 102, y + h - 52, 102, 36}
	q.cancelR = shellRect{q.updateR.X - 8 - 76, y + h - 52, 76, 36}
	cancelBg, updateBg := socialTonalBtnBg(), socialPrimaryBtnBg(true)
	if q.hoverIdx == quickEmojiCancel {
		cancelBg = p.hover
	}
	if q.hoverIdx == quickEmojiUpdate {
		updateBg = shade(0x005ae0, 0x0068ff)
	}
	box(q.cancelR.X, q.cancelR.Y, q.cancelR.W, 36, 4, cancelBg)
	center(q.cancelR.cx(), q.cancelR.cy(), 14, "Đóng", socialTonalBtnFG(), 1)
	box(q.updateR.X, q.updateR.Y, q.updateR.W, 36, 4, updateBg)
	center(q.updateR.cx(), q.updateR.cy(), 14, "Cập nhật", socialPrimaryBtnFG(), 1)
}

const (
	quickEmojiClose  = -2
	quickEmojiCancel = -3
	quickEmojiUpdate = -4
)

func quickEmojiHit(x, y int) int {
	switch {
	case quickEmojiPop.closeR.contains(x, y):
		return quickEmojiClose
	case quickEmojiPop.cancelR.contains(x, y):
		return quickEmojiCancel
	case quickEmojiPop.updateR.contains(x, y):
		return quickEmojiUpdate
	}
	for i, r := range quickEmojiPop.hits {
		if r.contains(x, y) {
			return i
		}
	}
	return -1
}
func quickEmojiSettingHover(x, y int) bool {
	if !quickEmojiPop.open {
		return false
	}
	next := quickEmojiHit(x, y)
	if next == quickEmojiPop.hoverIdx {
		return false
	}
	quickEmojiPop.hoverIdx = next
	return true
}
func quickEmojiSettingClick(x, y int) bool {
	q := &quickEmojiPop
	if !q.open {
		return false
	}
	if q.threadID != activeComposerThreadID() || !q.bounds.contains(x, y) {
		closeQuickEmojiSettingPopover()
		return true
	}
	switch hit := quickEmojiHit(x, y); hit {
	case quickEmojiCancel, quickEmojiClose:
		closeQuickEmojiSettingPopover()
	case quickEmojiUpdate:
		setQuickEmojiForSelected(q.current)
		closeQuickEmojiSettingPopover()
	default:
		if hit >= 0 && hit < len(quickEmojiPresets) {
			q.current = quickEmojiPresets[hit].code
		}
	}
	return true
}

func composerCanSend() bool {
	return strings.TrimSpace(draft) != "" || composerTrayCount() > 0
}

func composerShowQuickEmoji() bool {
	return draft == "" && !editor.composing() && composerTrayCount() == 0 && !activeComposerLinkPreview().active
}

// composerActionRects returns the SINGLE canonical Emoji (30x30) and Send/Quick-Like (30x30) rects
// shared by scene.go (draw), desktop.go (click), events.go (hover/right-click), and computeShellLayout.
func composerActionRects(cl, r, h int) (emojiR, sendR shellRect) {
	trayH := composerPreviewTrayHeight()
	btnY := h - trayH - composerInputPadY - composerActionBtnSz
	sendR = shellRect{r - 12 - composerActionBtnSz, btnY, composerActionBtnSz, composerActionBtnSz}
	emojiR = shellRect{sendR.X - composerActionBtnGap - composerActionBtnSz, btnY, composerActionBtnSz, composerActionBtnSz}
	return emojiR, sendR
}

// ============================================================================
// Core Grapheme-Safe Multi-Line Draft Editor (Normal + --rtf-mode)
// ============================================================================

// Positions count grapheme clusters, not bytes. Keep the exact source bytes
// for sending and copying, including decomposed Vietnamese and joined emoji.
type editState struct {
	richText
	text         string
	anchor, head int
}
type draftLine struct{ start, end int }
type draftEditor struct {
	editState
	standalone          bool
	cuts                []int
	lines               []draftLine
	lineWidth, first    int
	trailing, selecting bool
	undo, redo          []editState
	preedit             string
	preeditStart        int
	preeditLen          int

	// Wave 6B-1 inline RTF & multi-line wrap/scroll state.
	rtfMode         bool
	rtfExpanded     bool
	pendingStyle    charStyle
	hasPendingStyle bool
	wideLayout      bool
	scrollPinned    bool
	layoutStyleSig  int
}

var editor draftEditor

func cloneEditState(s editState) editState {
	s.styles = slices.Clone(s.styles)
	s.mentions = slices.Clone(s.mentions)
	return s
}

func (e *draftEditor) index() {
	e.cuts = append(e.cuts[:0], 0)
	g := uniseg.NewGraphemes(e.text)
	for g.Next() {
		_, end := g.Positions()
		e.cuts = append(e.cuts, end)
	}
	e.lines = e.lines[:0]
	e.trailing = false
}

func currentDraft() *draftEditor {
	if editor.text != draft {
		rtfMode, rtfExpanded := editor.rtfMode, editor.rtfExpanded
		pending, hasPending := editor.pendingStyle, editor.hasPendingStyle
		editor = draftEditor{
			editState:       editState{text: draft},
			rtfMode:         rtfMode,
			rtfExpanded:     rtfExpanded,
			pendingStyle:    pending,
			hasPendingStyle: hasPending,
		}
		editor.index()
		editor.move(editor.end(), false)
	} else if len(editor.cuts) == 0 {
		editor.index()
		editor.move(editor.end(), false)
	}
	return &editor
}
func (e *draftEditor) end() int {
	if len(e.cuts) == 0 {
		return 0
	}
	return len(e.cuts) - 1
}
func (e *draftEditor) part(a, b int) string {
	if len(e.cuts) == 0 {
		return ""
	}
	a = min(e.end(), max(0, a))
	b = min(e.end(), max(a, b))
	return e.text[e.cuts[a]:e.cuts[b]]
}
func (e *draftEditor) span() (int, int) { return min(e.anchor, e.head), max(e.anchor, e.head) }
func (e *draftEditor) composing() bool  { return e.preedit != "" }
func (e *draftEditor) clearComposition() {
	e.preedit = ""
	e.preeditStart = 0
	e.preeditLen = 0
}
func (e *draftEditor) setComposition(text string, start, length int) bool {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	if text == "" {
		e.clearComposition()
		return true
	}
	if len(e.cuts) == 0 {
		e.index()
	}
	n := uniseg.GraphemeClusterCount(text)
	start = min(n, max(0, start))
	length = min(n-start, max(0, length))
	if !e.standalone && e == &editor {
		closeInlineMentionPopover()
	}
	e.preedit = text
	e.preeditStart = start
	e.preeditLen = length
	return true
}
func (e *draftEditor) commitComposition(text string) {
	e.clearComposition()
	e.insert(text)
}
func (e *draftEditor) cancelComposition() {
	e.clearComposition()
}
func (e *draftEditor) move(n int, extend bool) {
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.clearComposition()
	e.head = min(e.end(), max(0, n))
	if !extend {
		e.anchor = e.head
	}
	e.trailing = false
	e.scrollPinned = false
	if !e.standalone {
		syncComposerInlinePopovers()
	}
}
func pushEdit(stack []editState, s editState) []editState {
	if len(stack) >= 32 {
		copy(stack, stack[1:])
		stack = stack[:len(stack)-1]
	}
	return append(stack, cloneEditState(s))
}
func (e *draftEditor) restore(back, forward *[]editState) {
	if len(*back) == 0 {
		return
	}
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.clearComposition()
	*forward = pushEdit(*forward, e.editState)
	last := len(*back) - 1
	e.editState = cloneEditState((*back)[last])
	(*back)[last] = editState{}
	*back = (*back)[:last]
	if !e.standalone {
		draft = e.text
	}
	e.index()
	e.anchor = min(e.end(), max(0, e.anchor))
	e.head = min(e.end(), max(0, e.head))
	e.scrollPinned = false
	if !e.standalone {
		syncComposerLinkPreview()
		syncComposerInlinePopovers()
		stickerSuggestionOnDraftChanged()
	}
}
func (e *draftEditor) replace(a, b int, text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return
	}
	if len(e.cuts) == 0 {
		e.index()
	}
	if a > b {
		a, b = b, a
	}
	a = min(e.end(), max(0, a))
	b = min(e.end(), max(a, b))
	i, j := e.cuts[a], e.cuts[b]
	limit := draftLimit
	if e.standalone {
		limit = 8192
	}
	if len(e.text)-(j-i)+len(text) > limit && text != "" {
		notice("Nội dung quá dài")
		return
	}
	if i == j && text == "" {
		return
	}
	if !e.standalone {
		preserveActiveDraftOnce = false
	}
	e.clearComposition()
	e.undo = pushEdit(e.undo, e.editState)
	e.redo = nil
	startU := units(e.text[:i])
	e.adjustRich(i, j, text)
	e.text = e.text[:i] + text + e.text[j:]
	if !e.standalone {
		draft = e.text
	}
	if text != "" && e.hasPendingStyle && e.pendingStyle != (charStyle{}) {
		insU := units(text)
		if insU > 0 {
			marks := e.styleMarks()
			hi := min(len(marks), startU+insU)
			for u := max(0, startU); u < hi; u++ {
				marks[u] = e.pendingStyle
			}
			if spans := encodeStyleMarks(marks); len(spans) <= 128 {
				e.styles = spans
			}
		}
	}
	e.index()
	e.snapRichToGraphemes()
	e.scrollPinned = false
	// A combining mark or ZWJ may have merged with a neighbouring cluster.
	n, _ := slices.BinarySearch(e.cuts, i+len(text))
	e.move(n, false)
	if !e.standalone {
		syncComposerLinkPreview()
		stickerSuggestionOnDraftChanged()
	}
}
func (e *draftEditor) insert(text string) {
	e.clearComposition()
	if text == "" {
		return
	}
	if len(e.cuts) == 0 {
		e.index()
	}
	a, b := e.span()
	e.replace(a, b, text)
}
func (e *draftEditor) copySelection(cut bool) {
	a, b := e.span()
	if a != b && copyText(e.part(a, b)) && cut {
		e.replace(a, b, "")
	}
}
func (e *draftEditor) class(n int) int {
	r, _ := utf8.DecodeRuneInString(e.part(n, n+1))
	switch {
	case unicode.IsSpace(r):
		return 0
	case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_':
		return 1
	default:
		return 2
	}
}
func (e *draftEditor) word(n, dir int) int {
	if dir < 0 {
		for n > 0 && e.class(n-1) == 0 {
			n--
		}
		if n == 0 {
			return 0
		}
		c := e.class(n - 1)
		for n > 0 && e.class(n-1) == c {
			n--
		}
	} else {
		if n == e.end() {
			return n
		}
		c := e.class(n)
		for n < e.end() && e.class(n) == c {
			n++
		}
		for n < e.end() && e.class(n) == 0 {
			n++
		}
	}
	return n
}

func (e *draftEditor) key(code int, ctrl, shift bool) bool {
	if len(e.cuts) == 0 {
		e.index()
	}
	if code == 27 && e.composing() {
		e.cancelComposition()
		return true
	}
	if code == 9 && e.rtfMode && !ctrl {
		if shift {
			e.adjustIndent(-1)
		} else {
			e.adjustIndent(1)
		}
		return true
	}
	a, b := e.span()
	if ctrl {
		switch code {
		case 'a':
			e.clearComposition()
			e.anchor = 0
			e.move(e.end(), true)
			return true
		case 'c', 'x':
			e.copySelection(code == 'x')
			return true
		case 'y', 'z':
			if code == 'y' || shift {
				e.restore(&e.redo, &e.undo)
			} else {
				e.restore(&e.undo, &e.redo)
			}
			return true
		}
	}
	switch code {
	case 8, 127:
		e.clearComposition()
		if a == b {
			if code == 8 {
				if ctrl {
					a = e.word(a, -1)
				} else {
					a = max(0, a-1)
				}
			} else {
				if ctrl {
					b = e.word(b, 1)
				} else {
					b = min(e.end(), b+1)
				}
			}
		}
		e.replace(a, b, "")
	case keyLeft, keyRight:
		dir := 1
		if code == keyLeft {
			dir = -1
		}
		n := e.head + dir
		if !shift && a != b {
			if dir < 0 {
				n = a
			} else {
				n = b
			}
		} else if ctrl {
			n = e.word(e.head, dir)
		}
		e.move(n, shift)
	case keyHome, keyEnd, keyUpArrow, keyDownArrow:
		row := e.layout()
		l := e.lines[row]
		switch code {
		case keyHome:
			if ctrl {
				l.start = 0
			}
			e.move(l.start, shift)
		case keyEnd:
			if ctrl {
				l.end = e.end()
			}
			e.move(l.end, shift)
			e.trailing = true
		default:
			_, _, prefW, _ := e.linePrefixAt(row)
			x := prefW + e.pixels(l.start, e.head)
			if code == keyUpArrow {
				row--
			} else {
				row++
			}
			if row < 0 {
				e.move(0, shift)
			} else if row >= len(e.lines) {
				e.move(e.end(), shift)
			} else {
				e.place(row, x, shift)
			}
		}
	case 13:
		if !shift {
			return false
		}
		e.insert("\n")
	default:
		return false
	}
	return true
}

func rtfFontStyle(bits byte) int {
	if bits&1 != 0 {
		if bits&2 != 0 {
			return 8
		}
		return 7
	}
	if bits&2 != 0 {
		return 5
	}
	return 0
}

func rtfFontSize(cs charStyle) int {
	if cs.size >= 12 && cs.size <= 40 {
		return int(cs.size)
	}
	return pcFontInput
}

func rtfIndentPx(indent uint8) int {
	if indent == 0 {
		return 0
	}
	if indent <= 10 {
		return int(indent) * 18
	}
	return min(120, int(indent))
}

func (e *draftEditor) pixels(a, b int) int {
	if a >= b {
		return 0
	}
	if len(e.styles) == 0 {
		return width(e.part(a, b), pcFontInput, 0)
	}
	marks := e.styleMarks()
	pos := units(e.part(0, a))
	w := 0
	for cur := a; cur < b; {
		var bits byte
		var sz uint8
		if pos < len(marks) {
			bits = marks[pos].bits & 3
			sz = marks[pos].size
		}
		next := cur + 1
		pos += units(e.part(cur, next))
		for next < b {
			var nb byte
			var nsz uint8
			if pos < len(marks) {
				nb = marks[pos].bits & 3
				nsz = marks[pos].size
			}
			if nb != bits || nsz != sz {
				break
			}
			pos += units(e.part(next, next+1))
			next++
		}
		fontSz := pcFontInput
		if sz >= 12 && sz <= 40 {
			fontSz = int(sz)
		}
		w += width(e.part(cur, next), fontSz, rtfFontStyle(bits))
		cur = next
	}
	return w
}

// linePrefixAt computes indentation and bullet/numbering prefix for visual line row.
func (e *draftEditor) linePrefixAt(row int) (indentPx int, marker string, totalPrefixW int, fontSz int) {
	fontSz = pcFontInput
	if row < 0 || row >= len(e.lines) {
		return 0, "", 0, fontSz
	}
	if len(e.styles) == 0 {
		if e.hasPendingStyle && e.end() == 0 {
			indentPx = rtfIndentPx(e.pendingStyle.indent)
			fontSz = rtfFontSize(e.pendingStyle)
			switch e.pendingStyle.list {
			case 1:
				marker = "• "
			case 2:
				marker = "1. "
			}
			mw := 0
			if marker != "" {
				mw = width(marker, fontSz, 0)
			}
			return indentPx, marker, indentPx + mw, fontSz
		}
		return 0, "", 0, fontSz
	}
	l := e.lines[row]
	marks := e.styleMarks()
	pos := units(e.part(0, l.start))
	if pos >= len(marks) {
		return 0, "", 0, fontSz
	}
	cs := marks[pos]
	indentPx = rtfIndentPx(cs.indent)
	fontSz = rtfFontSize(cs)
	isParaStart := l.start == 0 || e.part(l.start-1, l.start) == "\n"
	switch cs.list {
	case 1:
		mw := width("• ", fontSz, 0)
		if isParaStart {
			marker = "• "
		}
		return indentPx, marker, indentPx + mw, fontSz
	case 2:
		num := 1
		// Count contiguous ordered-list paragraphs preceding this line.
		for k := row - 1; k >= 0; k-- {
			kl := e.lines[k]
			if kl.start > 0 && e.part(kl.start-1, kl.start) != "\n" {
				continue
			}
			kp := units(e.part(0, kl.start))
			if kp >= len(marks) || marks[kp].list != 2 {
				break
			}
			num++
		}
		label := fmt.Sprintf("%d. ", num)
		mw := width(label, fontSz, 0)
		if isParaStart {
			marker = label
		}
		return indentPx, marker, indentPx + mw, fontSz
	}
	return indentPx, "", indentPx, fontSz
}

func (e *draftEditor) stylesFingerprint() int {
	h := len(e.styles)*31 + int(e.pendingStyle.bits)*7 + int(e.pendingStyle.size)*13 + int(e.pendingStyle.list)*17 + int(e.pendingStyle.indent)*19
	if e.rtfMode {
		h ^= 0x55aa
	}
	for _, s := range e.styles {
		h = h*33 + s.Start*3 + s.Len*5 + len(s.Style)*11
	}
	return h
}

func (e *draftEditor) scrollAreaHeight() int {
	if len(e.lines) == 0 {
		e.layout()
	}
	if e.rtfMode {
		if e.rtfExpanded {
			avail := H - top - composerToolH - composerHeadingHeight() - composerPreviewTrayHeight() - composerRTFToolRowH - 2*composerInputPadY
			return max(pcRTFMiniH-composerRTFToolRowH-2*composerInputPadY, avail)
		}
		return pcRTFMiniH - composerRTFToolRowH - 2*composerInputPadY // 120px
	}
	if !e.wideLayout {
		return composerActionBtnSz // 30px single-line inline with Emoji/Send
	}
	avail := H - top - composerToolH - composerHeadingHeight() - composerPreviewTrayHeight() - composerActionBtnSz - 2*composerInputPadY - 60
	capH := pcInputScrollMaxH
	if avail > 0 && avail < capH {
		capH = max(composerLineH*2, avail)
	}
	want := max(composerLineH, len(e.lines)*composerLineH)
	return min(capH, want)
}

func (e *draftEditor) visibleLines() int {
	if len(e.lines) == 0 {
		e.layout()
	}
	if !e.rtfMode && !e.wideLayout {
		return 1
	}
	sh := e.scrollAreaHeight()
	maxVis := max(1, sh/composerLineH)
	if !e.rtfMode && len(e.lines) > 0 {
		return min(maxVis, len(e.lines))
	}
	return maxVis
}

func (e *draftEditor) inputContainerHeight() int {
	if len(e.lines) == 0 {
		e.layout()
	}
	if e.rtfMode {
		if e.rtfExpanded {
			return e.scrollAreaHeight() + composerRTFToolRowH + 2*composerInputPadY
		}
		return pcRTFMiniH
	}
	if !e.wideLayout {
		return composerInputMinH
	}
	return composerInputPadY + e.scrollAreaHeight() + 4 + composerActionBtnSz + composerInputPadY
}

func (e *draftEditor) inputHeight() int {
	return composerHeadingHeight() + e.inputContainerHeight() + composerPreviewTrayHeight()
}

func (e *draftEditor) inputContainerTop() int {
	return H - composerPreviewTrayHeight() - e.inputContainerHeight()
}

func (e *draftEditor) lineY(i int) int {
	inTop := e.inputContainerTop()
	if !e.rtfMode && !e.wideLayout {
		return inTop + composerInputMinH/2
	}
	return inTop + composerInputPadY + (i-e.first)*composerLineH + composerLineH/2
}

func composerPreviewTrayHeight() int {
	if composerReadOnly() || groups.picking() || composerTrayCount() == 0 {
		return 0
	}
	return composerPreviewTrayH
}

func composerInputHeight() int {
	if groups.picking() {
		return composerInputMinH
	}
	if composerReadOnly() {
		return composerLockBarH
	}
	if draft == "" && !editor.composing() && !editor.rtfMode && composerHeadingHeight() == 0 && composerTrayCount() == 0 {
		return composerInputMinH
	}
	e := currentDraft()
	e.layout()
	return e.inputHeight()
}

func composerHeight() int {
	if groups.picking() {
		return composerToolH + composerInputMinH
	}
	if composerReadOnly() {
		return composerLockBarH
	}
	return composerToolH + composerInputHeight()
}

// composerHeightFor computes baseline composer height for arbitrary layout test dimensions.
func composerHeightFor(w, h int) int {
	if w == W && h == H {
		return composerHeight()
	}
	if composerReadOnly() {
		return composerLockBarH
	}
	return composerToolH + composerInputMinH
}

func (e *draftEditor) wheelScroll(delta int) bool {
	e.layout()
	vis := e.visibleLines()
	if len(e.lines) <= vis || delta == 0 {
		return false
	}
	maxFirst := len(e.lines) - vis
	next := max(0, min(maxFirst, e.first-delta))
	if next == e.first {
		return false
	}
	e.first = next
	e.scrollPinned = true
	return true
}

// Share the visual line breaks between rendering, mouse selection and keys.
// Width measurements never affect the text sent over the wire.
func (e *draftEditor) layout() int {
	if len(e.cuts) == 0 {
		e.index()
	}
	paneW := max(120, split()-chatLeft())
	narrowW := max(20, paneW-2*inputInset-74) // single-line reserves 74px for Emoji+Send
	fullW := max(20, paneW-2*inputInset-8)    // multi-line & RTF expand to 100% width (-8px scrollbar gutter)

	wantWide := e.rtfMode || strings.ContainsAny(e.text, "\r\n")
	if !wantWide && e.end() > 0 {
		pref := 0
		if len(e.styles) > 0 {
			sm := e.styleMarks()
			if len(sm) > 0 {
				pref = rtfIndentPx(sm[0].indent)
				if sm[0].list == 1 {
					pref += width("• ", rtfFontSize(sm[0]), 0)
				} else if sm[0].list == 2 {
					pref += width("1. ", rtfFontSize(sm[0]), 0)
				}
			}
		}
		if pref+e.pixels(0, e.end()) > narrowW {
			wantWide = true
		}
	}
	w := narrowW
	if wantWide {
		w = fullW
	}
	sig := e.stylesFingerprint()
	if len(e.lines) == 0 || w != e.lineWidth || wantWide != e.wideLayout || sig != e.layoutStyleSig {
		e.wideLayout = wantWide
		e.lineWidth = w
		e.layoutStyleSig = sig
		e.lines = e.lines[:0]
		var marks []charStyle
		if len(e.styles) > 0 {
			marks = e.styleMarks()
		}
		start := 0
		for i := 0; i <= e.end(); i++ {
			if i < e.end() && !strings.ContainsAny(e.part(i, i+1), "\r\n") {
				continue
			}
			lineW := w
			if len(marks) > 0 && start < e.end() {
				pos := units(e.part(0, start))
				if pos < len(marks) {
					pref := rtfIndentPx(marks[pos].indent)
					if marks[pos].list == 1 {
						pref += width("• ", rtfFontSize(marks[pos]), 0)
					} else if marks[pos].list == 2 {
						pref += width("99. ", rtfFontSize(marks[pos]), 0)
					}
					lineW = max(20, w-pref)
				}
			}
			for start < i {
				hi := min(i, start+lineW)
				if e.pixels(start, hi) > lineW {
					hi = start + max(1, sort.Search(hi-start, func(j int) bool { return e.pixels(start, start+j+1) > lineW }))
				}
				if hi == i {
					break
				}
				for j := hi; j > start+(hi-start)/2; j-- {
					if e.class(j-1) == 0 {
						hi = j
						break
					}
				}
				e.lines = append(e.lines, draftLine{start, hi})
				start = hi
			}
			e.lines = append(e.lines, draftLine{start, i})
			start = i + 1
		}
	}
	row := sort.Search(len(e.lines), func(i int) bool { return e.lines[i].start > e.head }) - 1
	row = min(len(e.lines)-1, max(0, row))
	if e.trailing && row > 0 && e.lines[row-1].end == e.head {
		row--
	}
	vis := e.visibleLines()
	maxFirst := max(0, len(e.lines)-vis)
	if e.scrollPinned {
		e.first = max(0, min(maxFirst, e.first))
	} else {
		e.first = max(0, min(maxFirst, min(row, max(e.first, row-vis+1))))
	}
	return row
}

func (e *draftEditor) place(row, x int, extend bool) {
	l := e.lines[row]
	_, _, prefW, _ := e.linePrefixAt(row)
	adjX := max(0, x-prefW)
	i := l.start + sort.Search(l.end-l.start, func(i int) bool {
		return e.pixels(l.start, l.start+i)+e.pixels(l.start, l.start+i+1) > adjX*2
	})
	e.move(i, extend)
	e.trailing = i == l.end
}

func draftX() int { return chatLeft() + inputInset }

func (e *draftEditor) caretRect() rect {
	row := e.layout()
	l := e.lines[row]
	cy := e.lineY(row)
	_, _, prefW, _ := e.linePrefixAt(row)
	x := draftX() + prefW + e.pixels(l.start, e.head)
	if e.composing() {
		x += width(e.preedit, pcFontInput, 0)
	}
	return rr(x, cy-10, 2, 21)
}

func (e *draftEditor) mouse(x, y int, extend, double bool) {
	e.layout()
	inTop := e.inputContainerTop()
	vis := e.visibleLines()
	var row int
	if !e.rtfMode && !e.wideLayout {
		row = 0
	} else {
		textTop := inTop + composerInputPadY
		scrollBottom := textTop + e.scrollAreaHeight()
		if extend && y < textTop {
			row = e.first - 1
		} else if extend && y >= scrollBottom {
			row = e.first + vis
		} else {
			rel := (y - textTop) / composerLineH
			rel = min(max(0, vis-1), max(0, rel))
			row = e.first + rel
		}
	}
	e.place(min(len(e.lines)-1, max(0, row)), x-draftX(), extend)
	if double && e.end() > 0 {
		a := min(e.head, e.end()-1)
		if a > 0 && e.class(a) == 0 {
			a--
		}
		c := e.class(a)
		b := a + 1
		if c == 1 {
			for a > 0 && e.class(a-1) == c {
				a--
			}
			for b < e.end() && e.class(b) == c {
				b++
			}
		}
		e.anchor = a
		e.move(b, true)
	}
	e.selecting = !double
}

func (e *draftEditor) draw() {
	row := e.layout()
	a, b := e.span()
	tx := draftX()
	inTop := e.inputContainerTop()
	sh := e.scrollAreaHeight()
	vis := e.visibleLines()
	clipY := inTop + 2
	clipH := max(1, e.inputContainerHeight()-4)
	if e.rtfMode || e.wideLayout {
		clipY = inTop + composerInputPadY - 2
		clipH = max(1, sh+4)
	}
	clipPush(tx-2, clipY, e.lineWidth+8, clipH)
	for i := e.first; i < min(e.first+vis, len(e.lines)); i++ {
		l := e.lines[i]
		cy := e.lineY(i)
		indentPx, marker, prefW, fontSz := e.linePrefixAt(i)
		if marker != "" {
			str(tx+indentPx, cy, fontSz, marker, theme.fg, 0)
		}
		lineTX := tx + prefW
		if focus == "draft" && a != b && a <= l.end && b > l.start {
			x := e.pixels(l.start, max(l.start, a))
			end := e.pixels(l.start, min(l.end, b))
			if b > l.end {
				end += 4
			}
			fill(lineTX+x, cy-10, max(1, end-x), 21, shade(0xb6d9ff, 0x285484))
		}
		e.paintLine(lineTX, cy, l)
		if focus == "draft" && i == row {
			cx := lineTX + e.pixels(l.start, e.head)
			if e.composing() {
				pw := width(e.preedit, pcFontInput, 0)
				fill(cx, cy-10, max(1, pw), 21, theme.bg)
				str(cx, cy, pcFontInput, e.preedit, theme.fg, 0)
				fill(cx, cy+9, max(1, pw), 1, theme.accent)
				cx += pw
			}
			fill(cx, cy-10, 1, 21, theme.fg)
		}
	}
	clipPop()

	// Draw 4px scrollbar thumb when text exceeds visible lines.
	if len(e.lines) > vis && (e.rtfMode || e.wideLayout) {
		trackY := inTop + composerInputPadY
		trackH := max(16, sh)
		thumbH := max(18, trackH*vis/len(e.lines))
		maxFirst := max(1, len(e.lines)-vis)
		thumbY := trackY + (trackH-thumbH)*e.first/maxFirst
		box(split()-8, thumbY, pcScrollThumbW, thumbH, pcScrollThumbR, theme.scrollThumb)
	}
}

func draftMenu(x, y int) {
	if composerReadOnly() {
		return
	}
	cl := chatLeft()
	r := split()
	emojiR, _ := composerActionRects(cl, r, H)
	if x >= emojiR.X {
		return
	}
	focus = "draft"
	e := currentDraft()
	hasSel := e.anchor != e.head
	hasText := e.end() > 0
	hasClip := clipboard() != ""
	openTextInputContextMenu(
		"draft",
		x,
		y,
		hasSel,
		hasText,
		hasClip,
		false,
		func() { e.copySelection(true) },
		func() { e.copySelection(false) },
		pasteDraft,
		func() { e.key('a', true, false) },
	)
}

func deleteLast(s *string) {
	if *s == "" {
		return
	}
	g := uniseg.NewGraphemes(*s)
	last := 0
	for g.Next() {
		last, _ = g.Positions()
	}
	*s = (*s)[:last]
}

type typingRoute byte

const (
	typingRouteNone typingRoute = iota
	typingRouteDirect
	typingRouteGroup
)

type typingRequest struct {
	Route    typingRoute
	TargetID model.ID
}

type typingContext struct {
	Enabled  bool
	Locked   bool
	Blocked  bool
	Left     bool
	Offline  bool
	Direct   bool
	ThreadID model.ID
	Text     string
}

// typingController enforces the F-026 typing indicator contract:
// opt-in default-off, per-thread debounce, stop-on-clear/send/switch/lock,
// and 1-1 (MessageService.Typing) vs group (GroupService.Typing) routing.
type typingController struct {
	active       bool
	activeThread model.ID
	lastSent     map[model.ID]time.Time
}

var composerTyping typingController

func (c *typingController) onInput(now time.Time, tc typingContext) (typingRequest, bool) {
	if !tc.Enabled || tc.Locked || tc.Blocked || tc.Left || tc.Offline || tc.ThreadID == "" || strings.TrimSpace(tc.Text) == "" {
		c.stop()
		return typingRequest{}, false
	}
	if c.active && c.activeThread != tc.ThreadID {
		c.stop()
	}
	c.active = true
	c.activeThread = tc.ThreadID
	if prev, ok := c.lastSent[tc.ThreadID]; ok && now.Sub(prev) < typingDebounce {
		return typingRequest{}, false
	}
	if c.lastSent == nil {
		c.lastSent = make(map[model.ID]time.Time)
	}
	if len(c.lastSent) >= typingMaxThreads {
		var oldestID model.ID
		var oldestAt time.Time
		for id, at := range c.lastSent {
			if oldestID == "" || at.Before(oldestAt) {
				oldestID, oldestAt = id, at
			}
		}
		if oldestID != "" {
			delete(c.lastSent, oldestID)
		}
	}
	c.lastSent[tc.ThreadID] = now
	if tc.Direct {
		target := model.ID(strings.TrimPrefix(tc.ThreadID.String(), "u"))
		if target == "" {
			c.stop()
			return typingRequest{}, false
		}
		return typingRequest{Route: typingRouteDirect, TargetID: target}, true
	}
	target := model.ID(tc.ThreadID.StripGroupPrefix())
	if target == "" {
		c.stop()
		return typingRequest{}, false
	}
	return typingRequest{Route: typingRouteGroup, TargetID: target}, true
}

func (c *typingController) stop() {
	c.active = false
	c.activeThread = ""
}

func (c *typingController) stopForClear()  { c.stop() }
func (c *typingController) stopForSwitch() { c.stop() }
func (c *typingController) stopForLock()   { c.stop() }
func (c *typingController) stopForSend(threadID model.ID) {
	c.stop()
	if c.lastSent != nil && threadID != "" {
		delete(c.lastSent, threadID)
	}
}
func (c *typingController) isActive(threadID model.ID) bool {
	return c.active && c.activeThread == threadID
}
