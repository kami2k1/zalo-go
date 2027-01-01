package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	contactFooterH    = 40
	contactAddGroupH  = 34 // 2px top margin + 32px button
	ecardWidth        = 331
	ecardBannerH      = 99
	ecardActionH      = 30
	ecardRadius       = 6
	oaBannerH         = 232
	oaChildRowH       = 70
	oaChildThumbSz    = 50
	linkCompactThumb  = 64
	zinstantErrW      = 300
	zinstantErrH      = 132
	zinstantMaxW      = 600
	remCalV2W         = 72
	remCalV2H         = 88
	remStatusBarH     = 40
	remCreatorHdrH    = 36
	transferQRBoxSize = 108
)

// richCardMeta stores structured rich-card layout and rendering state on cardView.richData
// without coupling cardView fields in message_cards.go to individual rich-card types.
type richCardMeta struct {
	// Contact / OA (CT-01..06)
	qrTex           *tex
	contactIsFriend bool
	contactIsCloud  bool
	contactIsSelf   bool
	contactAddGrpH  int

	// Call Log (CL-01..06)
	callPres callCardPresentation

	// Link (LK-01..06)
	linkNoThumb  bool
	linkBigThumb bool
	linkYouTube  bool

	// Location (LC-01..05)
	locUserMode   bool
	locTitleLines []string
	locAddrLines  []string

	// Poll (PL-01..06)
	pollPillText   string
	pollPillH      int
	pollClosed     bool
	pollUserVoted  bool
	pollHideVotes  bool
	pollMetaLines  []string
	pollVoterLabel string
	pollVoterClick bool
	pollLockedText string

	// Reminder (RM-01..06)
	remIs1on1     bool
	remAlertMode  bool
	remDemoted    bool
	remCreator    string
	remCreatorUID string
	remStartMS    int64
	remMyResp     string // "accept" | "decline" | ""
	remTimeLine   string
	remRepeatLine string
	remRespLine   string

	// Note / Pin (NP-01..04)
	noteIsPin   bool
	noteIsUnpin bool
	noteActor   string
	noteBody    []string

	// Product (PR-01..04)
	prodUnavailable bool
	prodPhotoCount  int
	prodCatalogName string

	// Transfer (TR-01..04)
	transferQRPayload string
	transferBankLogo  string
	transferShowQR    bool

	// Forward (FW-01..04)
	fwdItems    []inbox.ForwardItem
	fwdThumbs   []*tex
	fwdSingle   bool
	fwdHasThumb bool

	// System / E2EE (SY-01..05)
	sysKind        string // "" | "e2ee_banner" | "e2ee_undecipherable" | "e2ee_waiting" | "new_friend" | "sent_request" | "group_onboard"
	sysActorUID    string
	sysActorName   string
	sysActorAvatar string
	sysTargetUID   string
	sysTargetName  string
	sysInlineCTA   string
	sysCTAAction   string
	sysCTAData     string
	sysLines       []string

	// OA / Zinstant / ECard (OA-01..06)
	oaIsECard       bool
	oaECardStickers bool
	oaLoading       bool
	oaChildPreviews []*tex
	oaStickerTex    []*tex

	// Recalled / DeleteAll / Expired / TTL (RE-01..05)
	tombDeleteAll bool
	tombAudioExp  bool
	tombCloudExp  bool
	ttlBadge      string
}

func (v *cardView) richMeta() *richCardMeta {
	if v == nil {
		return nil
	}
	if m, ok := v.richData.(*richCardMeta); ok && m != nil {
		return m
	}
	m := &richCardMeta{}
	v.richData = m
	return m
}

// --- Shared Rich Card Drawing & Helper Utilities ---

func drawRichPreviewRounded(t *tex, x, y, w, h, tl, tr, br, bl int) {
	if t == nil || w < 1 || h < 1 || renderer == 0 {
		return
	}
	drawRoundedTex(t, x, y, w, h, tl, tr, br, bl, true)
}

var contactDarkBannerCache = map[string]*image.NRGBA{}

func drawContactBannerAsset(isOA bool, x, y, w, h int) bool {
	name := "contact-card--user"
	if isOA {
		name = "contact-card--OA"
	}
	if theme != night {
		return drawPCAssetRounded(name, x, y, w, h, cardR, cardR, 0, 0, true)
	}
	// Official Zalo PC dark mode CSS: filter: brightness(.65) (@2296140).
	if renderer == 0 || api.CreateTexture == nil {
		return true
	}
	scale := currentDPIScale()
	pw := min(pcAssetMaxDim, max(1, int(math.Round(float64(w)*scale))))
	ph := min(pcAssetMaxDim, max(1, int(math.Round(float64(h)*scale))))
	ck := fmt.Sprintf("pc-contact-dark:%s:%dx%d", name, pw, ph)
	dark := contactDarkBannerCache[ck]
	if dark == nil {
		src, ok := loadPCAssetNRGBA(name, pw, ph)
		if !ok || src == nil {
			return false
		}
		dark = image.NewNRGBA(src.Bounds())
		for i := 0; i < len(src.Pix); i += 4 {
			dark.Pix[i+0] = uint8(int(src.Pix[i+0]) * 65 / 100)
			dark.Pix[i+1] = uint8(int(src.Pix[i+1]) * 65 / 100)
			dark.Pix[i+2] = uint8(int(src.Pix[i+2]) * 65 / 100)
			dark.Pix[i+3] = src.Pix[i+3]
		}
		if len(contactDarkBannerCache) >= 8 {
			clear(contactDarkBannerCache)
		}
		contactDarkBannerCache[ck] = dark
	}
	drawRoundedNRGBA(ck, dark, x, y, w, h, cardR, cardR, 0, 0, true)
	return true
}

func drawTranslucentPill(x, y, w, h, r int) {
	bg := theme.sysPillAlpha
	if bg.a == 0 {
		box(x, y, w, h, r, theme.sysPillBg)
		return
	}
	// Soft translucent rounded pill matching var(--bg-message-info).
	if renderer == 0 {
		return
	}
	box(x, y, w, h, r, blendRGBOver(theme.chat, bg.rgb, bg.a))
}

func blendRGBOver(dst, src uint32, alpha uint8) uint32 {
	a := uint32(alpha)
	inv := 255 - a
	dr, dg, db := (dst>>16)&0xff, (dst>>8)&0xff, dst&0xff
	sr, sg, sb := (src>>16)&0xff, (src>>8)&0xff, src&0xff
	r := (sr*a + dr*inv + 127) / 255
	g := (sg*a + dg*inv + 127) / 255
	b := (sb*a + db*inv + 127) / 255
	return (r << 16) | (g << 8) | b
}

func recalledBA30Color(own bool) uint32 {
	// Official Zalo PC .card--undo > span color: var(--BA30)
	// (rgba(0,0,0,0.30) light / rgba(255,255,255,0.30) dark over bubble bg).
	base := cardBubbleBg(own)
	if theme == night {
		return blendRGBOver(base, 0xffffff, 77)
	}
	return blendRGBOver(base, 0x000000, 77)
}

func formatCompactTTLBadge(m inbox.Message, nowMS int64) string {
	if m.Recalled || m.Expired || m.Expires <= nowMS {
		return ""
	}
	rem := m.Expires - nowMS
	sec := rem / 1000
	if sec < 60 {
		return fmt.Sprintf("%ds", max(int64(1), sec))
	}
	mins := sec / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hrs := mins / 60
	if hrs < 24 {
		return fmt.Sprintf("%dh", hrs)
	}
	return fmt.Sprintf("%dd", hrs/24)
}

func drawRichTTLAndExpiryBadges(v *cardView, x, y, w int, cp cardPalette) {
	if v == nil || v.recalled || v.expired {
		return
	}
	rm := v.richMeta()
	if v.card.CloudExpiredSoon {
		if !drawPCAsset("media-expired-soon", x+w-23, y+6, 17, 16) {
			ico("icon-outline-expired-time", x+w-14, y+14, 14, theme.warning)
		}
		return
	}
	if rm.ttlBadge == "" && v.msg.Expires > 0 {
		rm.ttlBadge = formatCompactTTLBadge(v.msg, time.Now().UnixMilli())
	}
	if rm.ttlBadge == "" {
		return
	}
	bw := safeTextWidth(rm.ttlBadge, 10, 1) + 20
	bx := x + w - bw - 6
	by := y + 6
	if bx <= x+8 {
		return
	}
	box(bx, by, bw, 16, 8, blendRGBOver(cardBubbleBg(v.own), theme.accent, 34))
	ico("Stopwatch_16_Line", bx+9, by+8, 11, cp.accent)
	str(bx+16, by+8, 10, rm.ttlBadge, cp.accent, 1)
}

func resolveRichUserDisplay(uid model.ID, fallbackName string) (name, avatar string, slot int) {
	slot = -1
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(uid.String()), "u"))
	if !clean.IsEmpty() {
		if online != nil && online.c != nil && clean == online.c.SelfID() {
			if profileName != "" {
				return "Bạn", profileAvatar, -1
			}
			return "Bạn", "", -1
		}
		if groups != nil {
			for i, r := range groups.rows {
				if !r.Direct {
					continue
				}
				rid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
				if rid == clean {
					n := fallbackName
					if i < len(people) && people[i].name != "" {
						n = people[i].name
					}
					av := r.Avatar
					if online != nil {
						av = online.senderPhotoWithFallback(clean.String(), av)
					}
					return n, av, i
				}
			}
		}
		if online != nil {
			avatar = online.senderPhotoWithFallback(clean.String(), "")
		}
	}
	return fallbackName, avatar, slot
}

func isContactCardFriend(uid model.ID) bool {
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(uid.String()), "u"))
	if clean.IsEmpty() {
		return false
	}
	if contactRelations != nil && contactRelations.isBlocked(clean) {
		return false
	}
	if groups != nil {
		for _, r := range groups.rows {
			if !r.Direct {
				continue
			}
			rid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
			if rid == clean {
				return isFriendRow(r, live)
			}
		}
	}
	if contactRelations != nil && contactRelations.isCloseFriend(clean) {
		return true
	}
	return false
}

func isYouTubeURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	return host == "youtube.com" || host == "m.youtube.com" || host == "youtu.be" || host == "music.youtube.com"
}

func normalizeAccountNumber(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if unicode.IsDigit(r) || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return strings.TrimSpace(raw)
	}
	return b.String()
}

func formatMoney(price, currency string) string {
	price = strings.TrimSpace(price)
	if price == "" {
		return ""
	}
	// Clean decimal & integer VND/currency grouping (PR-04).
	cleaned := strings.ReplaceAll(price, ",", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	neg := strings.HasPrefix(cleaned, "-")
	if neg {
		cleaned = strings.TrimPrefix(cleaned, "-")
	}
	intPart, fracPart, hasDot := strings.Cut(cleaned, ".")
	if intPart != "" && strings.Trim(intPart, "0123456789") == "" && (!hasDot || strings.Trim(fracPart, "0123456789") == "") {
		// Detect explicit zero value ("0", "0.00").
		if strings.Trim(intPart, "0") == "" && (!hasDot || strings.Trim(fracPart, "0") == "") {
			return "Miễn phí"
		}
		intPart = strings.TrimLeft(intPart, "0")
		if intPart == "" {
			intPart = "0"
		}
		grouped := intPart
		if len(intPart) > 3 {
			var out []byte
			rem := len(intPart) % 3
			if rem > 0 {
				out = append(out, intPart[:rem]...)
			}
			for i := rem; i < len(intPart); i += 3 {
				if len(out) > 0 {
					out = append(out, '.')
				}
				out = append(out, intPart[i:i+3]...)
			}
			grouped = string(out)
		}
		formatted := grouped
		if hasDot && strings.Trim(fracPart, "0") != "" {
			formatted += "," + fracPart
		}
		if neg {
			formatted = "-" + formatted
		}
		if currency == "" {
			currency = "₫"
		}
		return strings.TrimSpace(formatted + " " + currency)
	}
	if currency == "" {
		currency = "₫"
	}
	return strings.TrimSpace(price + " " + currency)
}

func boundedRawSnippet(raw json.RawMessage, limit int) string {
	if len(raw) == 0 || limit <= 0 {
		return ""
	}
	s := strings.ToValidUTF8(strings.TrimSpace(string(raw)), "")
	rs := []rune(s)
	if len(rs) <= limit {
		return s
	}
	return string(rs[:limit]) + "…"
}

// --- Preview Preparation Hook (called by message_cards.go preparePreview) ---

func (v *cardView) prepareRichPreview() bool {
	if v == nil || v.recalled || v.expired {
		return false
	}
	rm := v.richMeta()
	switch v.card.Type {
	case model.MsgTypeLink:
		if mediaURL(v.card.Thumbnail) {
			v.preview = previewTexture(v.card.Thumbnail)
			if v.preview != nil && !v.isGroupInvite && v.preview.w >= 160 && v.preview.w > v.preview.h {
				// Keep width stable (LK-03: zero horizontal reflow jump!) and use 16:9 big-thumb aspect.
				rm.linkNoThumb = false
				rm.linkBigThumb = true
				v.mediaW = max(120, v.w-24)
				v.mediaH = clampInt(v.mediaW*9/16, 110, 172)
				v.recomputeLinkHeight()
			} else if v.preview == nil && previewFailed(v.card.Thumbnail) && !v.isGroupInvite {
				rm.linkNoThumb = true
				rm.linkBigThumb = false
				v.mediaH = 0
				v.recomputeLinkHeight()
			}
		}
		return true

	case model.MsgTypeContact:
		if v.card.Contact != nil && v.card.Contact.QRCodeURL != "" {
			if mediaURL(v.card.Contact.QRCodeURL) {
				rm.qrTex = previewTexture(v.card.Contact.QRCodeURL)
			}
			if rm.qrTex == nil {
				rm.qrTex = vietQRTexture(v.card.Contact.QRCodeURL, 56)
			}
		}
		return true

	case model.MsgTypeLocation:
		if mediaURL(v.card.Thumbnail) {
			v.preview = previewTexture(v.card.Thumbnail)
		}
		return true

	case inbox.MsgTypeProduct, inbox.MsgTypeCatalogProd:
		link := v.card.Thumbnail
		if link == "" && v.card.Product != nil && len(v.card.Product.Photos) > 0 {
			link = v.card.Product.Photos[0]
		}
		if mediaURL(link) {
			v.preview = previewTexture(link)
		}
		return true

	case inbox.MsgTypeTransfer, inbox.MsgTypeTransferCard:
		if rm.transferBankLogo != "" && mediaURL(rm.transferBankLogo) {
			v.preview = previewTexture(rm.transferBankLogo)
		}
		return true

	case inbox.MsgTypeForward, inbox.MsgTypeShareForward, inbox.MsgTypeMultiForward:
		if len(rm.fwdItems) > 0 {
			n := min(3, len(rm.fwdItems))
			rm.fwdThumbs = make([]*tex, n)
			for i := 0; i < n; i++ {
				if mediaURL(rm.fwdItems[i].Thumbnail) {
					rm.fwdThumbs[i] = previewTexture(rm.fwdItems[i].Thumbnail)
				}
			}
		}
		return true

	case inbox.MsgTypeOA, inbox.MsgTypeZinstant, inbox.MsgTypeZinstantV2, inbox.MsgTypeECard:
		tc := v.card.Template
		primary := ""
		if tc != nil && mediaURL(tc.BannerURL) {
			primary = tc.BannerURL
		}
		if t, _, _ := resolveProgressivePreview(primary, v.card.Thumbnail); t != nil {
			v.preview = t
			if !v.templateUnsupported {
				if rm.oaIsECard {
					v.mediaH = ecardBannerH
				} else if tc != nil && (tc.Format == "oa" || len(tc.Children) > 0) {
					v.mediaH = oaBannerH
				} else {
					v.mediaH = clampInt(v.w*v.preview.h/max(1, v.preview.w), 110, oaBannerH)
				}
				v.recomputeTemplateHeight()
			}
		}
		if tc != nil && len(tc.Children) > 0 {
			rm.oaChildPreviews = make([]*tex, len(tc.Children))
			for i, ch := range tc.Children {
				if mediaURL(ch.ThumbURL) {
					rm.oaChildPreviews[i] = previewTexture(ch.ThumbURL)
				}
			}
		}
		if tc != nil && len(tc.Stickers) > 0 {
			rm.oaStickerTex = make([]*tex, min(4, len(tc.Stickers)))
			for i := 0; i < len(rm.oaStickerTex); i++ {
				su := tc.Stickers[i].URL
				if su == "" {
					su = tc.Stickers[i].AnimURL
				}
				if mediaURL(su) {
					rm.oaStickerTex[i] = previewTexture(su)
				}
			}
		}
		return true
	}
	return false
}

// =============================================================================
// 13. Recalled / Deleted-for-Everyone / Expired / Audio-Expired (RE-01..04)
// =============================================================================

func tombstonePresentation(m inbox.Message, x inbox.Extra, maxWidth int, nowMS int64) *cardView {
	rm := &richCardMeta{}
	origType := x.Type
	parsed := inbox.Card{}
	if !m.Recalled && (origType == inbox.MsgTypeDeleteAll || origType == inbox.MsgTypeDelete || origType == model.MsgTypeVoice || origType == model.MsgTypePhoto || origType == model.MsgTypeVideo || origType == model.MsgTypeFile) {
		parsed = x.Card(m)
	}

	expired := m.Expired || (m.Expires > 0 && m.Expires <= nowMS) || m.Text == "Tin nhắn đã hết hạn" || parsed.CloudExpired
	isDeleteAll := origType == inbox.MsgTypeDeleteAll || parsed.DeletedForEveryone
	isAudioExpired := origType == model.MsgTypeVoice && expired
	isMediaCloudExpired := parsed.CloudExpired && !isAudioExpired

	title := "Tin nhắn đã được thu hồi"
	icon := "" // RE-01: NO Recall_24_Line icon on recalled messages!
	st := cardStateRecalled

	switch {
	case isAudioExpired:
		// RE-03: Official Zalo PC .audio-expired (24px Mic-off_24_Filled + 15px regular).
		title = "Tin nhắn thoại không tồn tại"
		icon = "Mic-off_24_Filled"
		st = cardStateExpired
		rm.tombAudioExp = true
	case isMediaCloudExpired:
		title = "Tệp phương tiện đã hết hạn"
		icon = "media-expired"
		st = cardStateExpired
		rm.tombCloudExp = true
	case expired:
		title = "Tin nhắn đã hết hạn"
		icon = "media-expired"
		st = cardStateExpired
	case isDeleteAll:
		// RE-02: Separate chat.delete.everyone from chat.undo.
		rm.tombDeleteAll = true
		actor := parsed.DeletedByName
		if actor == "" && !parsed.DeletedByUID.IsEmpty() {
			n, _, _ := resolveRichUserDisplay(parsed.DeletedByUID, "")
			actor = n
		}
		if actor == "Bạn" || (online != nil && online.c != nil && !parsed.DeletedByUID.IsEmpty() && parsed.DeletedByUID == online.c.SelfID()) {
			title = "Bạn đã xóa tin nhắn này"
		} else if actor != "" {
			title = actor + " đã xóa tin nhắn này"
		} else {
			title = "Tin nhắn đã bị xóa"
		}
	}

	padW := 28
	if icon != "" {
		padW = 54
	}
	w := min(maxWidth, max(168, safeTextWidth(title, 15, 0)+padW))

	// Wipe ALL old sensitive payload fields from the presented card.
	cleanMsg := inbox.Message{
		ID:       m.ID,
		ClientID: m.ClientID,
		UID:      m.UID,
		Sender:   m.Sender,
		At:       m.At,
		Self:     m.Self,
		Recalled: true,
		Expired:  expired,
		Text:     title,
	}
	v := &cardView{
		card: inbox.Card{
			Type:               model.MsgTypeUndo,
			Recalled:           true,
			Expired:            expired,
			DeletedForEveryone: isDeleteAll,
			DeletedByUID:       parsed.DeletedByUID,
			DeletedByName:      parsed.DeletedByName,
			CloudExpired:       parsed.CloudExpired,
		},
		msg:      cleanMsg,
		title:    title,
		icon:     icon,
		state:    st,
		own:      m.Self,
		recalled: true,
		expired:  expired,
		w:        w,
		h:        38,
		maxWidth: maxWidth,
		richData: rm,
	}
	return v
}

func (v *cardView) drawTombstone(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	// Center text vertically inside the 38px content region (even when timeline appends timestamp below).
	cy := y + 19
	switch {
	case rm.tombAudioExp:
		// Official .audio-expired: 24px Mic-off_24_Filled + 15px regular --text-disabled.
		ico("Mic-off_24_Filled", x+24, cy, 22, theme.fgDisabled)
		str(x+42, cy, 15, trim(v.title, max(40, w-54), 15, 0), theme.fgDisabled, 0)
	case v.expired || rm.tombCloudExp:
		// Official cloud/TTL expired: 16x16 assets/pc/media-expired.svg + 15px regular.
		if !drawPCAsset("media-expired", x+12, cy-8, 16, 16) {
			ico("icon-outline-expired-time", x+20, cy, 16, theme.fgDisabled)
		}
		str(x+34, cy, 15, trim(v.title, max(40, w-46), 15, 0), theme.fgDisabled, 0)
	default:
		// Official .card--undo & chat.delete.everyone: ZERO icon, 15px regular (NOT italic), --BA30.
		str(x+12, cy, 15, trim(v.title, max(40, w-24), 15, 0), recalledBA30Color(v.own), 0)
	}
}

// =============================================================================
// 1. Link Card (Compact V2 64x64, Big-Thumb 16:9, Group Invite, YouTube) (LK-01..06)
// =============================================================================

func buildLinkCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.icon = "icon-outline-link"
	v.w = min(maxWidth, 330)
	u, ok := parseWebAddress(c.URL)
	if !ok {
		v.state = cardStateError
		if v.title == "" {
			v.title = "Liên kết"
		}
		v.subtitle = "Liên kết chưa khả dụng"
		rm.linkNoThumb = true
		v.h = 68 // LK-02: compact text-only error card (zero 75x75 overflow!)
		return
	}
	domain := c.Domain
	if domain == "" {
		domain = u.Host
	}
	v.badge = domain
	if v.title == "" {
		v.title = domain
	}
	if isZaloGroupInviteURL(c.URL) {
		v.isGroupInvite = true
		v.icon = "Group_24_Line"
		v.action = "group_invite"
		v.cta = "Tham gia nhóm"
		if v.subtitle == "" {
			v.subtitle = "Lời mời tham gia nhóm Zalo"
		}
		v.h = 122
		return
	}
	if isZaloCatalogURL(c.URL) {
		v.action = "link"
		v.badge = domain
		v.cta = "Xem danh mục"
		if !mediaURL(c.Thumbnail) || previewFailed(c.Thumbnail) {
			rm.linkNoThumb = true
		}
		v.recomputeLinkHeight()
		return
	}
	rm.linkYouTube = isYouTubeURL(u)
	v.action = "link"
	v.cta = domain
	if !mediaURL(c.Thumbnail) || previewFailed(c.Thumbnail) {
		rm.linkNoThumb = true
	}
	if rm.linkYouTube && !rm.linkNoThumb {
		rm.linkBigThumb = true
		v.mediaW = max(120, v.w-24)
		v.mediaH = clampInt(v.mediaW*9/16, 110, 172)
	}
	v.recomputeLinkHeight()
}

func (v *cardView) recomputeLinkHeight() {
	rm := v.richMeta()
	innerW := max(100, v.w-24)
	if v.isGroupInvite {
		v.h = 122 // LK-05: matches buildLinkCard exactly.
		return
	}
	if v.state == cardStateError {
		v.h = 68
		return
	}
	if rm.linkBigThumb && v.mediaH > 0 {
		// V2 big-thumb: 16:9 image (r=6), 1-line title (14px/20), up to 2-line desc (14px/20), 13px domain.
		descLines := 0
		if v.subtitle != "" {
			descLines = len(safeWrapText(v.subtitle, innerW, 2))
		}
		v.h = 12 + v.mediaH + 8 + 20 + descLines*20 + 22 + 8
		return
	}
	if rm.linkNoThumb {
		descLines := 0
		if v.subtitle != "" {
			descLines = len(safeWrapText(v.subtitle, innerW, 2))
		}
		v.h = 12 + 20 + descLines*20 + 22 + 8
		return
	}
	// Compact V2: 64x64 thumbnail (r=6) + 12px top/bottom padding = 88px.
	v.h = max(88, 12+linkCompactThumb+12)
}

func (v *cardView) drawLink(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	if v.isGroupInvite {
		// LK-05: circular 48x48 group avatar clipped cleanly (zero 90° bleed).
		box(x+12, y+10, 48, 48, 24, cp.surfaceSubtle)
		if v.preview != nil {
			drawRichPreviewRounded(v.preview, x+12, y+10, 48, 48, 24, 24, 24, 24)
		} else {
			ico("Group_24_Line", x+36, y+34, 24, cp.accent)
		}
		str(x+70, y+17, 11, "NHÓM ZALO", cp.accent, 1)
		str(x+70, y+35, 14, trim(v.title, max(40, w-82), 14, 1), cp.fg, 1)
		str(x+70, y+54, 13, trim(v.subtitle, max(40, w-82), 13, 0), cp.sub, 0)
		fill(x+12, y+v.h-42, w-24, 1, cp.divider)
		box(x+12, y+v.h-34, w-24, 28, 6, theme.selected)
		center(x+w/2, y+v.h-20, 13, "Tham gia nhóm", cp.accent, 1)
		recordCardHit(cardSubHit{x: x + 12, y: y + v.h - 36, w: w - 24, h: 32, msg: v.msg, action: "group_invite", data: v.card.URL})
		recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h - 42, msg: v.msg, action: "group_invite", data: v.card.URL})
		return
	}

	// Error or no-thumb compact text-only fallback (LK-02, LK-04).
	if v.state == cardStateError || (rm.linkNoThumb && v.preview == nil) {
		if v.state != cardStateError {
			fill(x+12, y+2, w-24, 1, cp.divider)
		}
		tw := max(40, w-24)
		cy := y + 20
		titleCol := cp.fg
		if v.state == cardStateError {
			ico("icon-outline-link", x+20, cy, 15, cp.sub)
			str(x+34, cy, 14, trim(v.title, max(30, tw-22), 14, 1), titleCol, 1)
		} else {
			str(x+12, cy, 14, trim(v.title, tw, 14, 1), titleCol, 1)
		}
		cy += 20
		if v.subtitle != "" {
			subCol := cp.sub
			if v.state == cardStateError {
				subCol = cp.errRed
			}
			for _, line := range safeWrapText(v.subtitle, tw, 2) {
				str(x+12, cy, 13, line, subCol, 0)
				cy += 20
			}
		}
		if v.badge != "" && v.state != cardStateError {
			str(x+12, y+v.h-14, 13, trim(v.badge, tw, 13, 0), cp.accent, 0)
		}
		if v.action == "link" {
			recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "link", data: v.card.URL})
		}
		return
	}

	// Big-thumb Link V2 (16:9 rounded r=6, optional YouTube play overlay) (LK-03, LK-06).
	if rm.linkBigThumb && v.mediaH > 0 {
		bx, by, bw, bh := x+12, y+10, w-24, v.mediaH
		box(bx, by, bw, bh, 6, cp.surfaceSubtle)
		if v.preview != nil {
			drawRichPreviewRounded(v.preview, bx, by, bw, bh, 6, 6, 6, 6)
		} else {
			ico("icon-outline-link", bx+bw/2, by+bh/2, 26, cp.accent)
		}
		if rm.linkYouTube {
			if !drawPCAsset("Play-Circle-Opacity", bx+bw/2-20, by+bh/2-20, 40, 40) {
				box(bx+bw/2-20, by+bh/2-20, 40, 40, 20, 0x18202a)
				ico("Play_24_Filled", bx+bw/2+2, by+bh/2, 20, white)
			}
			box(bx+8, by+8, 56, 18, 4, 0xd91b1b)
			center(bx+36, by+17, 10, "YouTube", white, 1)
		}
		cy := by + bh + 16
		tw := max(40, w-24)
		str(x+12, cy, 14, trim(v.title, tw, 14, 1), cp.fg, 1)
		cy += 20
		if v.subtitle != "" {
			for _, line := range safeWrapText(v.subtitle, tw, 2) {
				str(x+12, cy, 14, line, cp.sub, 0)
				cy += 20
			}
		}
		str(x+12, y+v.h-14, 13, trim(v.badge, tw, 13, 0), cp.accent, 0)
		if v.action == "link" {
			recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "link", data: v.card.URL})
		}
		drawRichTTLAndExpiryBadges(v, x, y, w, cp)
		return
	}

	// Compact Link V2 (64x64 rounded r=6, 8px gap, 1-line title 14px, 1-line desc 14px, 13px domain).
	thumbSize := linkCompactThumb
	box(x+12, y+12, thumbSize, thumbSize, 6, cp.surfaceSubtle)
	if v.preview != nil {
		drawRichPreviewRounded(v.preview, x+12, y+12, thumbSize, thumbSize, 6, 6, 6, 6)
	} else {
		ico("icon-outline-link", x+12+thumbSize/2, y+12+thumbSize/2, 22, cp.accent)
	}
	if rm.linkYouTube {
		box(x+12+thumbSize/2-12, y+12+thumbSize/2-12, 24, 24, 12, 0x18202a)
		ico("Play_24_Filled", x+12+thumbSize/2+1, y+12+thumbSize/2, 12, white)
	}
	left := x + 12 + thumbSize + 8
	tw := max(40, w-thumbSize-32)
	str(left, y+22, 14, trim(v.title, tw, 14, 1), cp.fg, 1)
	if v.subtitle != "" {
		str(left, y+43, 14, trim(v.subtitle, tw, 14, 0), cp.sub, 0)
	}
	if v.badge != "" {
		str(left, y+65, 13, trim(v.badge, tw, 13, 0), cp.accent, 0)
	}
	if v.action == "link" {
		recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "link", data: v.card.URL})
	}
	drawRichTTLAndExpiryBadges(v, x, y, w, cp)
}

// =============================================================================
// 2. Contact / OA Card (CT-01..06)
// =============================================================================

func buildContactCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.frameless = true
	v.outsideStamp = true
	v.icon = "tab-contact"
	v.w = min(maxWidth, 306)

	name := c.Title
	if c.Contact != nil && c.Contact.Name != "" {
		name = c.Contact.Name
	}
	if name == "" {
		name = "Danh thiếp"
	}
	v.title = name

	isOA := c.Contact != nil && c.Contact.IsOA
	isSelf := online != nil && online.c != nil && validID(c.ContactID) && c.ContactID == online.c.SelfID()
	isCloud := validID(c.ContactID) && isCloudUID(c.ContactID)
	isFriend := !isOA && !isSelf && !isCloud && isContactCardFriend(c.ContactID)

	rm.contactIsSelf = isSelf
	rm.contactIsCloud = isCloud
	rm.contactIsFriend = isFriend

	switch {
	case isOA:
		v.badge = "Official Account"
		if c.Contact != nil && c.Contact.OAShortLink != "" {
			v.subtitle = c.Contact.OAShortLink
		} else {
			v.subtitle = "Zalo Official Account"
		}
	case isCloud:
		v.subtitle = "Cloud của tôi"
	case c.Contact != nil && c.Contact.Phone != "":
		v.subtitle = c.Contact.Phone
	case validID(c.ContactID):
		v.subtitle = "UID: " + c.ContactID.String()
	default:
		v.subtitle = "Danh thiếp Zalo"
	}

	// CT-02: Full 135px SVG header + 40px footer = 175px total!
	baseH := pcContactCardH + contactFooterH
	if validID(c.ContactID) {
		v.action = "contact"
		v.cta = "NHẮN TIN"
		// CT-06: Optional "Thêm vào nhóm" button below card when shared inside a group chat.
		inGroup := groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct
		if inGroup && !isOA && !isSelf && !isCloud {
			rm.contactAddGrpH = contactAddGroupH
		}
		v.h = baseH + rm.contactAddGrpH
	} else {
		v.state = cardStateError
		v.action = ""
		v.cta = ""
		v.subtitle = "Danh thiếp thiếu thông tin người dùng"
		v.h = baseH
	}
}

func (v *cardView) drawContact(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	cardH := v.h - rm.contactAddGrpH
	headerH := pcContactCardH // Exact 135px banner height (CT-02).
	if headerH > cardH-contactFooterH {
		headerH = max(80, cardH-contactFooterH)
	}
	footerH := cardH - headerH

	drawCardFrame(x, y, w, cardH, cardR, cp.surface)
	isOA := v.card.Contact != nil && v.card.Contact.IsOA

	// CT-01: Render official 306x135 SVG banner (brightness(.65) in dark mode).
	if !drawContactBannerAsset(isOA, x, y, w, headerH) {
		headerBg := cp.contactUserBg
		if isOA {
			headerBg = cp.contactOABg
		}
		box(x, y, w, headerH, cardR, headerBg)
		fill(x, y+headerH-cardR, w, cardR, headerBg)
	}

	// CT-05: 40x40 circular avatar at padding 16px, OA Verified_24_Filled.svg seal on corner.
	avaX, avaY := x+16, y+16
	avatarLink := v.card.Thumbnail
	if v.card.Contact != nil && v.card.Contact.Avatar != "" {
		avatarLink = v.card.Contact.Avatar
	}
	drawMemberAvatar(-1, v.card.ContactID.String(), v.title, avatarLink, avaX, avaY, 40)
	if isOA && (v.card.Contact == nil || v.card.Contact.OAVerified) {
		if !drawPCAsset("Verified_24_Filled", avaX+26, avaY+26, 16, 16) {
			ico("Verified_24_Filled", avaX+34, avaY+34, 14, 0xf59300)
		}
	}

	// Name (15px semibold #fff) & description/phone/oaShortLink (13px #fff @ 0.8 opacity).
	hasQR := v.card.Contact != nil && v.card.Contact.QRCodeURL != ""
	left := x + 64
	tw := max(40, w-80)
	str(left, y+27, 15, trim(v.title, tw, 15, 1), white, 1)
	if v.subtitle != "" {
		subW := tw
		if hasQR {
			subW = max(40, w-64-78)
		}
		subCol := blendRGBOver(0x0e68dd, white, 204) // ~0.8 opacity white
		str(left, y+47, 13, trim(v.subtitle, subW, 13, 0), subCol, 0)
	}

	// CT-04: 56x56 scannable QR code (r=3.5 -> 4) at bottom-right of 135px header.
	if hasQR {
		const qrSz = 56
		qrx := x + w - 16 - qrSz
		qry := y + headerH - 12 - qrSz
		box(qrx-2, qry-2, qrSz+4, qrSz+4, 4, white)
		qrTex := rm.qrTex
		if qrTex == nil {
			qrTex = vietQRTexture(v.card.Contact.QRCodeURL, qrSz)
		}
		if qrTex != nil {
			drawRichPreviewRounded(qrTex, qrx, qry, qrSz, qrSz, 4, 4, 4, 4)
		} else {
			ico("qr_code_20", qrx+qrSz/2, qry+qrSz/2, 28, 0x081b3a)
		}
		recordCardHit(cardSubHit{x: qrx - 2, y: qry - 2, w: qrSz + 4, h: qrSz + 4, msg: v.msg, action: "contact_qr", data: v.card.Contact.QRCodeURL})
	}

	// Footer (40px, 14px ALL CAPS, --BA10 top & middle dividers).
	fy := y + headerH
	fill(x, fy, w, 1, cp.divider)
	if !validID(v.card.ContactID) {
		center(x+w/2, fy+footerH/2, 12, trim(v.subtitle, w-20, 12, 0), cp.sub, 0)
		return
	}
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: headerH, msg: v.msg, action: "contact"})

	// CT-03 & CT-06: Exact CTA order & colors:
	//   LEFT (--text-primary cp.fg): GỌI ĐIỆN (friend) | KẾT BẠN (stranger) | TRUYỀN FILE (Cloud)
	//   RIGHT (--text-information cp.accent): NHẮN TIN
	if rm.contactIsSelf || isOA {
		center(x+w/2, fy+footerH/2, 14, "NHẮN TIN", cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: fy, w: w, h: footerH, msg: v.msg, action: "contact_chat"})
	} else {
		leftLabel := "KẾT BẠN"
		leftAct := "contact_add"
		if rm.contactIsCloud {
			leftLabel = "TRUYỀN FILE"
			leftAct = "contact_cloud"
		} else if rm.contactIsFriend {
			leftLabel = "GỌI ĐIỆN"
			leftAct = "contact_call"
		}
		half := w / 2
		center(x+half/2, fy+footerH/2, 14, leftLabel, cp.fg, 1)
		fill(x+half, fy+10, 1, footerH-20, cp.divider)
		center(x+half+(w-half)/2, fy+footerH/2, 14, "NHẮN TIN", cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: fy, w: half, h: footerH, msg: v.msg, action: leftAct})
		recordCardHit(cardSubHit{x: x + half, y: fy, w: w - half, h: footerH, msg: v.msg, action: "contact_chat"})
	}

	// CT-06: Optional group "Thêm vào nhóm" CTA bar below the contact card.
	if rm.contactAddGrpH > 0 {
		ay := y + cardH + 2
		ah := rm.contactAddGrpH - 2
		btnBg := blendRGBOver(theme.chat, 0x000000, 32)
		if theme == night {
			btnBg = blendRGBOver(theme.chat, 0xffffff, 26)
		}
		box(x, ay, w, ah, 4, btnBg)
		center(x+w/2, ay+ah/2, 13, "Thêm vào nhóm", cp.fg, 1)
		recordCardHit(cardSubHit{x: x, y: ay, w: w, h: ah, msg: v.msg, action: "contact_add_group"})
	}
	drawRichTTLAndExpiryBadges(v, x, y, w, cp)
}

// =============================================================================
// 3. Location Card (LC-01..05)
// =============================================================================

func buildLocationCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.frameless = true
	v.outsideStamp = true
	v.icon = "icon-outline-location"
	v.w = min(maxWidth, pcLocMaxW)
	innerW := max(80, v.w-24)

	if !c.HasLocation {
		// LC-05: Error state renders clean compact card without fake map.
		v.state = cardStateError
		v.action = ""
		v.cta = ""
		if v.title == "" {
			v.title = "Vị trí được chia sẻ"
		}
		v.subtitle = "Vị trí thiếu tọa độ"
		v.mediaH = 0
		v.h = 74
		return
	}

	v.action = "location"
	v.cta = "" // LC-01: Delete invented "Xem bản đồ" footer!
	v.badge = fmt.Sprintf("%.5f, %.5f", c.Latitude, c.Longitude)
	v.mediaH = 135

	rm.locUserMode = c.IsUserLocation
	if rm.locUserMode {
		if v.own {
			v.title = "Vị trí của tôi"
		} else if v.msg.Sender != "" {
			v.title = "Vị trí của " + v.msg.Sender
		} else {
			v.title = "Vị trí được chia sẻ"
		}
		v.subtitle = ""
		rm.locTitleLines = safeWrapText(v.title, innerW, 2)
		rm.locAddrLines = nil
	} else {
		if v.title == "" && c.Address == "" {
			v.title = v.badge
		} else if v.title == "" {
			v.title = "Vị trí được chia sẻ"
		}
		if c.Address != "" {
			v.subtitle = c.Address
		}
		rm.locTitleLines = safeWrapText(v.title, innerW, 2)
		if v.subtitle != "" {
			rm.locAddrLines = safeWrapText(v.subtitle, innerW, 2)
		}
	}

	// 12px top pad + 135px map + 10px gap + wrapped title + wrapped address + 12px bottom pad.
	h := 12 + v.mediaH + 10 + max(1, len(rm.locTitleLines))*19 + len(rm.locAddrLines)*18 + 12
	v.h = h
}

func (v *cardView) drawLocation(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	// LC-01: Padded (12px) --white-message / --blue-message bubble (zero fake footer!).
	drawCardFrame(x, y, w, v.h, cardR, cardBubbleBg(v.own))

	if v.state == cardStateError {
		ico("icon-outline-location", x+24, y+v.h/2, 22, cp.sub)
		str(x+44, y+26, 14, trim(v.title, max(40, w-56), 14, 1), cp.fg, 1)
		str(x+44, y+48, 12, trim(v.subtitle, max(40, w-56), 12, 0), cp.errRed, 0)
		return
	}

	mx, my, mw, mh := x+12, y+12, w-24, max(80, v.mediaH)
	box(mx, my, mw, mh, 4, cp.mapBg)
	if v.preview != nil {
		drawRichPreviewRounded(v.preview, mx, my, mw, mh, 4, 4, 4, 4)
	} else if !drawPCAssetRounded("chat_bubble_map", mx, my, mw, mh, 4, 4, 4, 4, true) {
		fill(mx+10, my+mh/3, mw-20, 3, cp.mapRoad)
		fill(mx+10, my+mh*2/3, mw-20, 2, cp.mapRoad)
		fill(mx+mw/3, my+8, 3, mh-16, cp.mapRoad)
		fill(mx+mw*2/3, my+8, 2, mh-16, cp.mapRoad)
		tint(mx+mw-64, my+10, 36, mh-20, cp.mapWater, 150)
	}

	cx, cyPin := mx+mw/2, my+mh/2
	if rm.locUserMode {
		// LC-03: 30x30 sender avatar inside white teardrop pin.
		box(cx-5, cyPin+11, 10, 10, 2, white) // teardrop pointer tip
		box(cx-18, cyPin-20, 36, 36, 18, white)
		uid := v.msg.UID
		name := v.msg.Sender
		avatar := ""
		if v.own && online != nil && online.c != nil {
			uid = online.c.SelfID().String()
			name = profileName
			avatar = profileAvatar
		} else if uid != "" && online != nil {
			avatar = online.senderPhotoWithFallback(uid, "")
		}
		drawMemberAvatar(-1, uid, name, avatar, cx-15, cyPin-17, 30)
	} else {
		box(cx-15, cyPin-15, 30, 30, 15, white)
		ico("icon-outline-location", cx, cyPin, 19, cp.errRed)
	}

	cy := my + mh + 18
	tw := max(40, w-24)
	if rm.locUserMode {
		for _, line := range rm.locTitleLines {
			center(x+w/2, cy, 14, trim(line, tw, 14, 1), cp.fg, 1)
			cy += 19
		}
	} else {
		for _, line := range rm.locTitleLines {
			str(x+12, cy, 14, trim(line, tw, 14, 1), cp.fg, 1)
			cy += 19
		}
		for _, line := range rm.locAddrLines {
			str(x+12, cy, 14, trim(line, tw, 14, 0), cp.sub, 0)
			cy += 18
		}
	}

	recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "location"})
	drawRichTTLAndExpiryBadges(v, x, y, w, cp)
}

// =============================================================================
// 4. Poll Card (PL-01..06)
// =============================================================================

func buildPollCard(v *cardView, c inbox.Card, maxWidth int, nowMS int64) {
	rm := v.richMeta()
	v.frameless = true
	v.centered = true
	v.noStamp = true
	v.icon = "outline-poll"

	pc := c.Poll
	if pc != nil && pc.Question != "" {
		v.title = pc.Question
	}
	if v.title == "" {
		v.title = "Bình chọn"
	}

	// PL-01: Top centered .poll-msg-info pill ("<Creator> đã tạo bình chọn").
	creator := ""
	if pc != nil {
		creator = pc.CreatorName
		if creator == "" && !pc.CreatorID.IsEmpty() {
			n, _, _ := resolveRichUserDisplay(pc.CreatorID, "")
			creator = n
		}
	}
	if creator == "" {
		if v.own {
			creator = "Bạn"
		} else if v.msg.Sender != "" {
			creator = v.msg.Sender
		} else {
			creator = "Thành viên"
		}
	}
	rm.pollPillText = creator + " đã tạo bình chọn"
	rm.pollPillH = 36 // 26px pill + 10px margin-bottom above .poll-detail.

	// PL-05: Responsive 272..360px width (fixing dead pcPollMinW clamp).
	minW := min(maxWidth, pcPollMinW)
	maxPollW := min(maxWidth, pcPollMaxW)
	wantW := max(safeTextWidth(v.title, 16, 1)+36, safeTextWidth(rm.pollPillText, 12, 0)+28)
	if pc != nil {
		for i := 0; i < min(3, len(pc.Options)); i++ {
			wantW = max(wantW, safeTextWidth(pc.Options[i].Content, 14, 0)+96)
		}
	}
	v.w = clampInt(wantW, minW, max(minW, maxPollW))

	closed := pc != nil && (pc.Closed || (pc.ExpiredAt > 0 && pc.ExpiredAt <= nowMS))
	rm.pollClosed = closed
	if closed {
		v.badge = "Đã kết thúc"
	} else if pc != nil && pc.ExpiredAt > 0 {
		v.badge = "Kết thúc lúc " + time.UnixMilli(pc.ExpiredAt).Format("15:04 02/01/2006")
	} else {
		v.badge = "Bình chọn"
	}

	// PL-02: Detect whether current user has voted on any option.
	selfID := model.ID("")
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	if pc != nil {
		for _, opt := range pc.Options {
			if opt.Voted {
				rm.pollUserVoted = true
				break
			}
			if !selfID.IsEmpty() {
				for _, vid := range opt.Voters {
					if vid == selfID {
						rm.pollUserVoted = true
						break
					}
				}
			}
			if rm.pollUserVoted {
				break
			}
		}
	}
	rm.pollHideVotes = pc != nil && pc.HideVotePreview && !closed && !rm.pollUserVoted

	// PL-04: Stacked .setting-poll metadata lines + clickable .sum-voters link.
	var metaLines []string
	if pc != nil {
		if closed {
			metaLines = append(metaLines, "Bình chọn đã kết thúc")
		} else if pc.ExpiredAt > 0 {
			metaLines = append(metaLines, "Kết thúc lúc "+time.UnixMilli(pc.ExpiredAt).Format("15:04 02/01/2006"))
		}
		if pc.AllowMulti {
			metaLines = append(metaLines, "Chọn nhiều phương án")
		}
		if pc.Anonymous {
			metaLines = append(metaLines, "Bình chọn ẩn danh")
		}
		if pc.HideVotePreview {
			metaLines = append(metaLines, "Ẩn kết quả khi chưa bình chọn")
		}
		if pc.TotalVotes > 0 {
			rm.pollVoterLabel = fmt.Sprintf("%d lượt bình chọn", pc.TotalVotes)
			rm.pollVoterClick = !pc.Anonymous && !rm.pollHideVotes
		}
	}
	rm.pollMetaLines = metaLines
	v.subtitle = strings.Join(metaLines, " · ")

	// PL-06: Closed/locked notice.
	if closed {
		rm.pollLockedText = "Bình chọn đã đóng"
	} else if pc != nil && pc.Locked {
		rm.pollLockedText = "Không thể thay đổi bình chọn"
	}

	// PL-03: Exact 3-state CTA labels: "Bình chọn" | "Đổi lựa chọn" | "Xem lựa chọn".
	if id, err := c.PollID.Int64(); err == nil && id > 0 {
		v.action = "poll"
		switch {
		case closed || (rm.pollUserVoted && pc != nil && pc.HideVotePreview):
			v.cta = "Xem lựa chọn"
		case rm.pollUserVoted:
			v.cta = "Đổi lựa chọn"
		default:
			v.cta = "Bình chọn"
		}
	} else {
		v.state = cardStateError
		v.subtitle = "Bình chọn thiếu mã định danh"
	}

	innerW := max(80, v.w-24)
	qLines := max(1, len(safeWrapText(v.title, innerW, 2)))
	h := rm.pollPillH + 14 + qLines*21
	if len(rm.pollMetaLines) > 0 {
		h += 4 + len(rm.pollMetaLines)*17
	} else if v.state == cardStateError {
		h += 20
	}
	if rm.pollVoterLabel != "" {
		h += 22
	}
	optCount := 0
	if pc != nil {
		optCount = min(3, len(pc.Options))
		barMaxW := max(60, v.w-24-34)
		for i := 0; i < optCount; i++ {
			optLines := max(1, len(safeWrapText(pc.Options[i].Content, max(40, barMaxW-32), 2)))
			h += 14 + optLines*18 + 6
		}
		if len(pc.Options) > optCount {
			h += 20
		}
	}
	if rm.pollLockedText != "" {
		h += 20
	}
	if v.cta != "" {
		h += 46
	} else {
		h += 12
	}
	v.h = h
}

func (v *cardView) drawPoll(x, y, w int, cp cardPalette) {
	rm := v.richMeta()

	// PL-01: Centered .poll-msg-info pill above .poll-detail card (no in-card header bar!).
	pillW := min(w, safeTextWidth(rm.pollPillText, 12, 0)+24)
	pillX := x + (w-pillW)/2
	drawTranslucentPill(pillX, y, pillW, 26, 13)
	center(pillX+pillW/2, y+13, 12, trim(rm.pollPillText, max(40, pillW-16), 12, 0), cp.sub, 0)

	cardY := y + rm.pollPillH
	cardH := v.h - rm.pollPillH
	drawCardFrame(x, cardY, w, cardH, pcPollCardR, cp.surface)

	innerW := max(60, w-24)
	cy := cardY + 20
	// .question__poll (16px weight 500, 2-line wrap).
	for _, line := range safeWrapText(v.title, innerW, 2) {
		str(x+12, cy, 16, line, cp.fg, 1)
		cy += 21
	}

	// .setting-poll stacked metadata lines (13px --N80).
	if v.state == cardStateError {
		str(x+12, cy+2, 13, trim(v.subtitle, innerW, 13, 0), cp.errRed, 0)
		cy += 20
	} else if len(rm.pollMetaLines) > 0 {
		cy += 2
		for _, ml := range rm.pollMetaLines {
			col := cp.sub
			if ml == "Bình chọn đã kết thúc" {
				col = cp.errRed
			}
			str(x+12, cy, 13, trim(ml, innerW, 13, 0), col, 0)
			cy += 17
		}
	}

	// PL-04: Separate clickable blue .sum-voters link + right caret.
	if rm.pollVoterLabel != "" {
		cy += 4
		col := cp.sub
		if rm.pollVoterClick {
			col = theme.link
		}
		lw := safeTextWidth(rm.pollVoterLabel, 13, 0)
		str(x+12, cy, 13, rm.pollVoterLabel, col, 0)
		if rm.pollVoterClick {
			ico("Chevron_Right_24_Line", x+12+lw+8, cy, 13, col)
			recordCardHit(cardSubHit{x: x + 10, y: cy - 9, w: lw + 22, h: 18, msg: v.msg, action: "poll_voters"})
		}
		cy += 18
	}

	pc := v.card.Poll
	selfID := model.ID("")
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	if pc != nil && len(pc.Options) > 0 {
		cy += 4
		total := max(1, pc.TotalVotes)
		shown := min(3, len(pc.Options))
		barMaxW := max(60, w-24-34)
		for i := 0; i < shown; i++ {
			opt := pc.Options[i]
			optVoted := opt.Voted
			if !optVoted && !selfID.IsEmpty() {
				for _, vid := range opt.Voters {
					if vid == selfID {
						optVoted = true
						break
					}
				}
			}
			optLines := safeWrapText(opt.Content, max(40, barMaxW-32), 2)
			if len(optLines) == 0 {
				optLines = []string{opt.Content}
			}
			rowH := 14 + len(optLines)*18

			// Option track (.detail__option, r=4).
			box(x+12, cy, barMaxW, rowH, 4, cp.pollBarTrack)
			if !rm.pollHideVotes && opt.Votes > 0 {
				fw := max(6, barMaxW*opt.Votes/total)
				box(x+12, cy, fw, rowH, 4, cp.pollBarFill)
				// PL-05: Partial progress bar has sharp right corners (4px 0 0 4px); all 4 rounded only at 100%.
				if fw < barMaxW-1 && fw > 6 {
					fill(x+12+fw-4, cy, 4, rowH, cp.pollBarFill)
				}
			}

			// PL-02: Voted checkmark (--B55) inside option bar.
			textX := x + 22
			textAvail := max(30, barMaxW-20)
			if optVoted {
				ico("ic_checkbox_circle_selected", x+24, cy+rowH/2, 16, cp.pollCheck)
				textX = x + 38
				textAvail = max(30, barMaxW-36)
			}
			ty := cy + (rowH-len(optLines)*18)/2 + 9
			for lIdx, line := range optLines {
				str(textX, ty+lIdx*18, 14, trim(line, textAvail, 14, 0), cp.fg, 0)
			}

			// Mini voter avatars (when public) + vote count on right.
			rightX := x + w - 12
			if rm.pollHideVotes {
				end(rightX, cy+rowH/2, 13, "—", cp.soft, 0)
			} else {
				cntText := strconv.Itoa(opt.Votes)
				end(rightX, cy+rowH/2, 13, cntText, cp.fg, 1)
				if !pc.Anonymous && len(opt.Voters) > 0 {
					avCount := min(2, len(opt.Voters))
					cntW := safeTextWidth(cntText, 13, 1)
					avRight := rightX - cntW - 6
					for aIdx := avCount - 1; aIdx >= 0; aIdx-- {
						vid := opt.Voters[aIdx]
						vn, vav, vslot := resolveRichUserDisplay(vid, "")
						ax := avRight - (avCount-aIdx)*13
						if ax > x+12+barMaxW-34 {
							drawMemberAvatar(vslot, vid.String(), vn, vav, ax, cy+rowH/2-8, 16)
						}
					}
				}
			}
			cy += rowH + 6
		}
		if len(pc.Options) > shown {
			str(x+12, cy+6, 12, fmt.Sprintf("+%d phương án khác", len(pc.Options)-shown), cp.sub, 0)
			cy += 20
		}
	}

	// PL-06: Closed/locked lock notice.
	if rm.pollLockedText != "" {
		ico("Lock_24_Filled", x+18, cy+6, 13, cp.soft)
		str(x+28, cy+6, 12, rm.pollLockedText, cp.soft, 0)
	}

	// PL-03: Bordered outline-tertiary-primary button (r=3, border --border-focused / cp.accent).
	if v.cta != "" {
		btnY := cardY + cardH - 42
		box(x+12, btnY, w-24, 32, 3, cp.accent)
		box(x+13, btnY+1, w-26, 30, 2, cp.surface)
		center(x+w/2, btnY+16, 14, v.cta, cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: cardY, w: w, h: cardH, msg: v.msg, action: "poll"})
	}
}

// =============================================================================
// 5. Reminder Card (Group & 1-on-1 DM, Overdue Alert, Demoted) (RM-01..06)
// =============================================================================

func isReminder1on1Message(m inbox.Message) bool {
	if strings.HasPrefix(m.ThreadID, "u") {
		return true
	}
	if m.ThreadID == "" && groups != nil && selected >= 0 && selected < len(groups.rows) {
		return groups.rows[selected].Direct
	}
	return false
}

func buildReminderCard(v *cardView, m inbox.Message, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.frameless = true
	v.centered = true
	v.noStamp = true
	v.icon = "outline-reminder"

	rc := c.Reminder
	if rc != nil && rc.Title != "" {
		v.title = rc.Title
	}
	if v.title == "" {
		v.title = "Nhắc hẹn"
	}

	// RM-06: Consistent StartMS fallback across build & draw.
	startMS := c.StartMS
	if startMS == 0 && rc != nil {
		startMS = rc.StartMS
	}
	if startMS == 0 {
		startMS = m.At
	}
	rm.remStartMS = startMS
	rm.remIs1on1 = isReminder1on1Message(m)
	rm.remCreator = reminderCreatorName(m, rc)
	if rc != nil && !rc.CreatorID.IsEmpty() {
		rm.remCreatorUID = rc.CreatorID.String()
	} else {
		rm.remCreatorUID = m.UID
	}

	if rc != nil {
		if rep := reminderRepeatLabel(rc.Repeat); rep != "" {
			v.badge = rep
			rm.remRepeatLine = rep
		}
		if rc.Completed {
			v.badge = "Đã hoàn thành"
		}
		if rc.State == "demoted" || rc.State == "deleted" || rc.State == "cancelled" {
			rm.remDemoted = true
		} else if rc.State == "alert" || rc.State == "overdue" || rc.Completed {
			rm.remAlertMode = true
		}
		if rc.AcceptCount > 0 || rc.DeclineCount > 0 {
			rm.remRespLine = fmt.Sprintf("%d người tham gia · %d từ chối", rc.AcceptCount, rc.DeclineCount)
		}
	}
	if startMS > 0 {
		rm.remTimeLine = time.UnixMilli(startMS).Format("15:04 · 02/01/2006")
	}

	var parts []string
	if rm.remTimeLine != "" {
		parts = append(parts, rm.remTimeLine)
	}
	if rm.remRepeatLine != "" {
		parts = append(parts, rm.remRepeatLine)
	}
	if rm.remRespLine != "" {
		parts = append(parts, rm.remRespLine)
	}
	v.subtitle = strings.Join(parts, " · ")

	// Resolve persisted/cached RSVP status.
	if validID(c.TopicID) {
		rm.remMyResp = reminderResponses[c.TopicID.String()]
	}
	if rm.remMyResp == "" && rc != nil && rc.MyResponse != "" {
		rm.remMyResp = rc.MyResponse
	}

	// RM-05: Demoted compact pill.
	if rm.remDemoted {
		v.w = min(maxWidth, 340)
		v.h = 38
		v.action = ""
		v.cta = ""
		return
	}

	// RM-01: 1-on-1 DM .reminder-info-v2__one (322px, red 32px alarm, "Xem chi tiết", ZERO group RSVP!).
	if rm.remIs1on1 {
		v.w = min(maxWidth, pcReminder1on1W)
		if validID(c.TopicID) {
			v.action = "reminder"
			v.cta = "Xem chi tiết"
		} else {
			v.state = cardStateError
			if v.subtitle == "" {
				v.subtitle = "Nhắc hẹn thiếu mã định danh"
			}
		}
		titleLines := max(1, len(safeWrapText(v.title, max(80, v.w-32), 2)))
		h := 14 + 36 + 8 + titleLines*20 + 20
		if rm.remRepeatLine != "" {
			h += 18
		}
		if v.cta != "" {
			h += 44
		} else {
			h += 12
		}
		v.h = h
		return
	}

	// RM-05: Overdue / completed alert card (.reminder-alert-card 400px).
	if rm.remAlertMode {
		v.w = min(maxWidth, 400)
		if validID(c.TopicID) {
			v.action = "reminder"
			v.cta = "Xem chi tiết"
		}
		titleLines := max(1, len(safeWrapText(v.title, max(80, v.w-32), 2)))
		h := 16 + 52 + 22 + titleLines*20 + 20 + 44
		v.h = h
		return
	}

	// Group Reminder Card (.reminder-info-v2 420px, 72x88 calendar, creator avatar, 3-row details, RSVP bar).
	v.w = min(maxWidth, pcReminderW)
	hdrH := 0
	if rm.remCreator != "" {
		hdrH = remCreatorHdrH
	}
	if validID(c.TopicID) {
		v.action = "reminder"
		v.cta = "Xem nhắc hẹn"
	} else {
		v.state = cardStateError
		if v.subtitle == "" {
			v.subtitle = "Nhắc hẹn thiếu mã định danh"
		}
	}
	rightW := max(80, v.w-14-remCalV2W-16-14)
	titleLines := max(1, len(safeWrapText(v.title, rightW, 2)))
	detailH := titleLines*21 + 20
	if rm.remRepeatLine != "" {
		detailH += 20
	}
	if rm.remRespLine != "" {
		detailH += 20
	}
	bodyH := max(remCalV2H+28, detailH+28)
	footerH := 0
	if v.action == "reminder" {
		footerH = 42
		if rm.remMyResp != "" {
			footerH = remStatusBarH
		}
	}
	v.h = hdrH + bodyH + footerH
}

func (v *cardView) drawReminder(x, y, w int, cp cardPalette) {
	rm := v.richMeta()

	// RM-05: Demoted pill.
	if rm.remDemoted {
		drawTranslucentPill(x, y, w, v.h, 16)
		ico("outline-reminder", x+18, y+v.h/2, 15, cp.sub)
		str(x+32, y+v.h/2, 13, trim("Nhắc hẹn đã bị hủy: "+v.title, max(40, w-44), 13, 0), cp.sub, 0)
		return
	}

	// RM-01: 1-on-1 DM .reminder-info-v2__one (322px, red 32px alarm, "Xem chi tiết", NO group RSVP!).
	if rm.remIs1on1 {
		drawCardFrame(x, y, w, v.h, cardR, cp.surface)
		cy := y + 32
		ico("outline-reminder", x+w/2, cy, 32, cp.errRed)
		cy += 26
		tw := max(60, w-32)
		for _, line := range safeWrapText(v.title, tw, 2) {
			center(x+w/2, cy, 15, line, cp.fg, 1)
			cy += 20
		}
		if rm.remTimeLine != "" {
			center(x+w/2, cy+2, 13, rm.remTimeLine, cp.sub, 0)
			cy += 19
		}
		if rm.remRepeatLine != "" {
			center(x+w/2, cy+2, 12, rm.remRepeatLine, cp.soft, 0)
		}
		if v.cta != "" {
			btnY := y + v.h - 44
			box(x+16, btnY, w-32, 32, 4, cp.accent)
			box(x+17, btnY+1, w-34, 30, 3, cp.surface)
			center(x+w/2, btnY+16, 13, v.cta, cp.accent, 1)
			recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "reminder"})
		}
		return
	}

	// RM-05: Overdue / completed alert card (.reminder-alert-card).
	if rm.remAlertMode {
		drawCardFrame(x, y, w, v.h, cardR, cp.surface)
		box(x+w/2-24, y+16, 48, 48, 24, theme.errBg)
		ico("outline-reminder", x+w/2, y+40, 26, cp.errRed)
		statusTitle := "Đến giờ nhắc hẹn"
		if v.card.Reminder != nil && v.card.Reminder.Completed {
			statusTitle = "Nhắc hẹn đã hoàn thành"
		}
		center(x+w/2, y+78, 13, statusTitle, cp.errRed, 1)
		cy := y + 98
		for _, line := range safeWrapText(v.title, max(60, w-32), 2) {
			center(x+w/2, cy, 15, line, cp.fg, 1)
			cy += 20
		}
		if rm.remTimeLine != "" {
			center(x+w/2, cy+2, 13, rm.remTimeLine, cp.sub, 0)
		}
		if v.cta != "" {
			btnY := y + v.h - 44
			box(x+16, btnY, w-32, 32, 4, cp.accent)
			box(x+17, btnY+1, w-34, 30, 3, cp.surface)
			center(x+w/2, btnY+16, 13, v.cta, cp.accent, 1)
			recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "reminder"})
		}
		return
	}

	// Group Reminder Card (.reminder-info-v2).
	drawCardFrame(x, y, w, v.h, cardR, cp.surface)

	bodyTop := y
	// RM-04: Creator circular avatar + bold creator name + "đã tạo nhắc hẹn".
	if rm.remCreator != "" {
		_, av, slot := resolveRichUserDisplay(model.ID(rm.remCreatorUID), rm.remCreator)
		drawMemberAvatar(slot, rm.remCreatorUID, rm.remCreator, av, x+14, y+8, 20)
		nameText := trim(rm.remCreator, max(40, w-150), 13, 1)
		nw := safeTextWidth(nameText, 13, 1)
		str(x+40, y+18, 13, nameText, cp.fg, 1)
		str(x+40+nw+4, y+18, 13, "đã tạo nhắc hẹn", cp.sub, 0)
		fill(x+12, y+remCreatorHdrH-1, w-24, 1, cp.divider)
		bodyTop = y + remCreatorHdrH
	}

	// RM-03: 72x88px V2 tear-off calendar widget with --shadow-overlay + 2 pinhole dots + 32px day numeral.
	calX, calY := x+14, bodyTop+14
	drawBubbleShadow(calX, calY, remCalV2W, remCalV2H, 8)
	box(calX, calY, remCalV2W, remCalV2H, 8, cp.surface)
	calHeaderCol := theme.accents.blue.bg
	box(calX, calY, remCalV2W, 24, 8, calHeaderCol)
	fill(calX, calY+16, remCalV2W, 8, calHeaderCol)
	box(calX+12, calY+9, 4, 4, 2, white)
	box(calX+remCalV2W-16, calY+9, 4, 4, 2, white)
	t := time.UnixMilli(rm.remStartMS)
	if rm.remStartMS <= 0 {
		t = time.UnixMilli(v.msg.At)
	}
	center(calX+remCalV2W/2, calY+12, 11, reminderWeekdayLabel(t.Weekday()), white, 1)
	center(calX+remCalV2W/2, calY+48, 32, strconv.Itoa(t.Day()), cp.fg, 1)
	center(calX+remCalV2W/2, calY+74, 10, fmt.Sprintf("THÁNG %d", int(t.Month())), cp.sub, 1)

	// RM-04: Stacked right-column rows (title 16px, clock+time, repeat+mode, clickable blue responder count).
	left := calX + remCalV2W + 16
	tw := max(40, w-(left-x)-14)
	cy := bodyTop + 22
	for _, line := range safeWrapText(v.title, tw, 2) {
		str(left, cy, 16, line, cp.fg, 1)
		cy += 21
	}
	if rm.remTimeLine != "" {
		ico("Clock_24_Line", left+7, cy+2, 14, cp.sub)
		str(left+20, cy+2, 13, trim(rm.remTimeLine, max(30, tw-20), 13, 0), cp.sub, 0)
		cy += 20
	}
	if rm.remRepeatLine != "" {
		ico("Retry_24_Line", left+7, cy+2, 14, cp.sub)
		str(left+20, cy+2, 13, trim(rm.remRepeatLine, max(30, tw-20), 13, 0), cp.sub, 0)
		cy += 20
	}
	if rm.remRespLine != "" {
		rLabel := trim(rm.remRespLine, max(30, tw-16), 13, 0)
		rw := safeTextWidth(rLabel, 13, 0)
		str(left, cy+2, 13, rLabel, cp.accent, 0)
		ico("Chevron_Right_24_Line", left+rw+7, cy+2, 13, cp.accent)
	} else if v.state == cardStateError {
		str(left, cy+2, 12, trim(v.subtitle, tw, 12, 0), cp.errRed, 0)
	}

	if v.action == "reminder" {
		myResp := rm.remMyResp
		if validID(v.card.TopicID) {
			if cur := reminderResponses[v.card.TopicID.String()]; cur != "" {
				myResp = cur
			}
		}
		if myResp != "" {
			// RM-02: Post-RSVP collapsed 40px .reminder-rsvp-status-bar.
			fy := y + v.h - remStatusBarH
			recordCardHit(cardSubHit{x: x, y: y, w: w, h: fy - y, msg: v.msg, action: "reminder"})
			fill(x, fy, w, 1, cp.divider)
			box(x, fy+1, w, remStatusBarH-1, cardR, cp.surfaceSubtle)
			fill(x, fy+1, w, cardR, cp.surfaceSubtle)
			statusWord := "Tham gia"
			statusCol := cp.okGreen
			if myResp == "decline" {
				statusWord = "Từ chối"
				statusCol = cp.errRed
			}
			prefix := "✓ Bạn xác nhận: " + statusWord + "."
			str(x+14, fy+remStatusBarH/2, 13, trim(prefix, max(40, w-96), 13, 1), statusCol, 1)
			changeLbl := "Thay đổi"
			cw := safeTextWidth(changeLbl, 13, 1) + 12
			end(x+w-14, fy+remStatusBarH/2, 13, changeLbl, cp.accent, 1)
			recordCardHit(cardSubHit{x: x + w - 14 - cw, y: fy, w: cw + 14, h: remStatusBarH, msg: v.msg, action: "reminder_change"})
			return
		}

		// Pre-RSVP dual footer: [Từ chối (neutral)] | [Tham gia (secondary)].
		fy := y + v.h - 42
		recordCardHit(cardSubHit{x: x, y: y, w: w, h: fy - y, msg: v.msg, action: "reminder"})
		fill(x+12, fy, w-24, 1, cp.divider)
		half := w / 2
		box(x+12, fy+6, half-18, 30, 6, cp.surfaceSubtle)
		center(x+12+(half-18)/2, fy+21, 13, "Từ chối", cp.fg, 1)
		box(x+half+6, fy+6, w-half-18, 30, 6, theme.selected)
		center(x+half+6+(w-half-18)/2, fy+21, 13, "Tham gia", cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: fy, w: half, h: 42, msg: v.msg, action: "reminder_decline"})
		recordCardHit(cardSubHit{x: x + half, y: fy, w: w - half, h: 42, msg: v.msg, action: "reminder_accept"})
	}
}

func reminderRepeatLabel(mode int) string {
	switch mode {
	case 1:
		return "Hằng ngày"
	case 2:
		return "Hằng tuần"
	case 3:
		return "Hằng tháng"
	case 4:
		return "Hằng năm"
	default:
		return ""
	}
}

func reminderCreatorName(m inbox.Message, rc *inbox.ReminderCard) string {
	if rc == nil {
		return ""
	}
	if rc.CreatorName != "" {
		return rc.CreatorName
	}
	if !rc.CreatorID.IsEmpty() {
		if online != nil && online.c != nil && rc.CreatorID == online.c.SelfID() {
			return "Bạn"
		}
		if groups != nil {
			for i, r := range groups.rows {
				if r.Direct && i < len(people) && model.ID(strings.TrimPrefix(r.ID.String(), "u")) == rc.CreatorID {
					return people[i].name
				}
			}
		}
		if m.Sender != "" && (m.UID == "" || m.UID == rc.CreatorID.String()) {
			return m.Sender
		}
		return "Thành viên"
	}
	if m.Sender != "" {
		return m.Sender
	}
	return ""
}

func reminderWeekdayLabel(w time.Weekday) string {
	switch w {
	case time.Sunday:
		return "CN"
	case time.Monday:
		return "T2"
	case time.Tuesday:
		return "T3"
	case time.Wednesday:
		return "T4"
	case time.Thursday:
		return "T5"
	case time.Friday:
		return "T6"
	case time.Saturday:
		return "T7"
	default:
		return ""
	}
}

// =============================================================================
// 6. Note / Pin Card (NP-01..04)
// =============================================================================

func buildNotePinCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	np := c.NotePin
	kind := "note"
	if np != nil && np.Kind != "" {
		kind = np.Kind
	}
	// NP-01: Both Pin/Unpin pills AND Group Notes set centered = true, matching timelineIsCenteredMessage!
	v.frameless = true
	v.centered = true
	v.noStamp = true

	if kind == "pin" || kind == "unpin" {
		rm.noteIsPin = kind == "pin"
		rm.noteIsUnpin = kind == "unpin"
		v.icon = "outline-pin"
		verb := "đã ghim tin nhắn"
		if kind == "unpin" {
			v.icon = "outline-un-pin"
			verb = "đã bỏ ghim tin nhắn"
		}
		actor := "Thành viên"
		if np != nil && np.CreatorName != "" {
			actor = np.CreatorName
		}
		rm.noteActor = actor
		v.badge = actor + " " + verb
		if np != nil && np.Title != "" {
			v.title = np.Title
		} else if v.title == "" {
			v.title = v.badge
		}
		if np != nil && !np.TargetMsgID.IsEmpty() {
			v.action, v.cta = "note_pin_jump", "Xem"
		} else {
			v.action = "note_detail"
		}
		// NP-02: Compact .event-message centered pill (r=16, inline blue "Xem").
		pillMax := min(maxWidth, max(240, maxWidth*90/100))
		summary := v.badge
		if v.title != "" && v.title != v.badge {
			summary += ": “" + v.title + "”"
		}
		ctaW := 0
		if v.cta != "" {
			ctaW = safeTextWidth(v.cta, 13, 1) + 12
		}
		lines := safeWrapText(summary, max(80, pillMax-44-ctaW), 2)
		rm.noteBody = lines
		maxLW := 0
		for _, l := range lines {
			maxLW = max(maxLW, safeTextWidth(l, 13, 0))
		}
		v.w = min(pillMax, max(160, 36+maxLW+ctaW+14))
		v.h = max(34, 14+len(lines)*18)
		return
	}

	// NP-03: Centered .gbi-outer Group Note card (r=4, 1px border, 2-line .truncate-2 preview).
	v.icon = "outline-noted"
	v.badge = "Ghi chú"
	v.w = min(maxWidth, 360)
	if np != nil && np.Title != "" {
		v.title = np.Title
	}
	if v.title == "" {
		v.title = "Ghi chú nhóm"
	}
	if np != nil && np.CreatorName != "" {
		v.subtitle = "Tạo bởi " + np.CreatorName
	}
	rm.noteBody = safeWrapText(v.title, max(80, v.w-24), 2)
	v.action, v.cta = "note_detail", "Xem ghi chú"
	h := 38 + max(1, len(rm.noteBody))*19 + 34
	if v.subtitle != "" {
		h += 16
	}
	v.h = h
}

func (v *cardView) drawNotePin(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	if rm.noteIsPin || rm.noteIsUnpin {
		// NP-02: Compact translucent .event-message pill (r=16) with inline blue "Xem" CTA.
		drawTranslucentPill(x, y, w, v.h, min(16, v.h/2))
		ico(v.icon, x+18, y+v.h/2, 15, cp.accent)
		ctaW := 0
		if v.cta != "" {
			ctaW = safeTextWidth(v.cta, 13, 1) + 10
		}
		lines := rm.noteBody
		if len(lines) == 0 {
			lines = []string{v.badge}
		}
		startY := y + (v.h-len(lines)*18)/2 + 9
		for i, line := range lines {
			avail := max(40, w-42)
			if i == len(lines)-1 && ctaW > 0 {
				avail = max(40, avail-ctaW)
			}
			// Highlight leading actor name in bold on line 0.
			if i == 0 && rm.noteActor != "" && strings.HasPrefix(line, rm.noteActor) {
				aw := safeTextWidth(rm.noteActor, 13, 1)
				str(x+30, startY, 13, rm.noteActor, cp.fg, 1)
				rest := strings.TrimPrefix(line, rm.noteActor)
				str(x+30+aw, startY, 13, trim(rest, max(20, avail-aw), 13, 0), cp.sub, 0)
			} else {
				str(x+30, startY+i*18, 13, trim(line, avail, 13, 0), cp.sub, 0)
			}
		}
		if v.cta != "" {
			end(x+w-12, y+v.h/2, 13, v.cta, cp.accent, 1)
		}
		if v.action != "" {
			recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: v.action})
		}
		return
	}

	// NP-03: Centered .gbi-outer Group Note card (1px border, r=4, padding 12px, 2-line preview).
	box(x-1, y-1, w+2, v.h+2, 5, theme.border)
	box(x, y, w, v.h, 4, cp.surface)
	noteOrange := theme.accents.orange.bg
	ico(v.icon, x+22, y+20, 18, noteOrange)
	str(x+38, y+20, 12, v.badge, noteOrange, 1)
	if v.subtitle != "" {
		end(x+w-12, y+20, 11, trim(v.subtitle, max(40, w-120), 11, 0), cp.soft, 0)
	}
	cy := y + 42
	for _, line := range rm.noteBody {
		str(x+12, cy, 14, trim(line, max(40, w-24), 14, 1), cp.fg, 1)
		cy += 19
	}
	fill(x+12, y+v.h-34, w-24, 1, cp.divider)
	center(x+w/2, y+v.h-17, 13, v.cta, cp.accent, 1)
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: v.action})
}

// =============================================================================
// 7. Product / Catalog Card (PR-01..04)
// =============================================================================

func buildProductCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.icon = "outline-product"
	v.w = min(maxWidth, 306)
	pr := c.Product
	if pr != nil && pr.Title != "" {
		v.title = pr.Title
	}
	// PR-02: Unavailable / deleted product empty state.
	emptyData := (pr == nil || (pr.Title == "" && pr.Price == "" && len(pr.Photos) == 0)) && c.Title == "" && c.ProductID.IsEmpty() && c.CatalogID.IsEmpty()
	if (pr != nil && pr.Unavailable) || emptyData {
		rm.prodUnavailable = true
		v.state = cardStateError
		v.title = "Sản phẩm không còn tồn tại"
		v.subtitle = "Sản phẩm này đã bị xóa hoặc ngừng kinh doanh"
		v.badge = ""
		v.action = ""
		v.cta = ""
		v.h = 84
		return
	}

	if v.title == "" {
		v.title = "Sản phẩm"
	}
	price := ""
	curr := "₫"
	if pr != nil {
		price = pr.Price
		if pr.Currency != "" {
			curr = pr.Currency
		}
		if pr.Description != "" {
			v.subtitle = pr.Description
		}
		rm.prodPhotoCount = len(pr.Photos)
		rm.prodCatalogName = pr.CatalogName
	}
	v.badge = formatMoney(price, curr)
	if v.badge == "" {
		v.badge = "Liên hệ"
	}
	v.action, v.cta = "product", "Xem sản phẩm"
	titleLines := max(1, len(safeWrapText(v.title, max(60, v.w-108), 2)))
	h := 12 + max(74, 18+titleLines*19+22+18) + 42
	v.h = max(132, h)
}

func (v *cardView) drawProduct(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	if rm.prodUnavailable {
		ico("outline-product", x+28, y+v.h/2, 26, cp.soft)
		str(x+52, y+30, 14, trim(v.title, max(40, w-64), 14, 1), cp.sub, 1)
		str(x+52, y+52, 12, trim(v.subtitle, max(40, w-64), 12, 0), cp.soft, 0)
		return
	}

	// PR-01: Rounded 74x74 product thumbnail (r=6) + multi-photo "+N" indicator.
	thumb := 74
	tx, ty := x+12, y+12
	box(tx, ty, thumb, thumb, 6, cp.surfaceSubtle)
	if v.preview != nil {
		drawRichPreviewRounded(v.preview, tx, ty, thumb, thumb, 6, 6, 6, 6)
	} else {
		ico("outline-product", tx+thumb/2, ty+thumb/2, 26, cp.accent)
	}
	if rm.prodPhotoCount > 1 {
		badgeTxt := fmt.Sprintf("+%d", rm.prodPhotoCount-1)
		bw := safeTextWidth(badgeTxt, 10, 1) + 10
		tint(tx+thumb-bw-3, ty+thumb-18, bw, 15, 0x000000, 165)
		center(tx+thumb-bw/2-3, ty+thumb-10, 10, badgeTxt, white, 1)
	}

	left := tx + thumb + 10
	tw := max(40, w-thumb-34)
	cy := y + 18
	// PR-03: Compact .z-biz-tag provenance label.
	catLabel := rm.prodCatalogName
	if catLabel == "" {
		catLabel = "Danh mục sản phẩm"
	}
	tagW := min(tw, safeTextWidth(catLabel, 10, 1)+10)
	box(left, cy-7, tagW, 15, 3, theme.infoBg)
	str(left+5, cy, 10, trim(catLabel, max(20, tagW-8), 10, 1), cp.accent, 1)
	cy += 18

	for _, line := range safeWrapText(v.title, tw, 2) {
		str(left, cy, 14, line, cp.fg, 1)
		cy += 19
	}
	str(left, cy+2, 15, trim(v.badge, tw, 15, 1), cp.errRed, 1)
	cy += 21
	if v.subtitle != "" {
		str(left, cy, 12, trim(v.subtitle, tw, 12, 0), cp.sub, 0)
	}

	fill(x+12, y+v.h-34, w-24, 1, cp.divider)
	center(x+w/2, y+v.h-16, 13, v.cta, cp.accent, 1)
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "product"})
	drawRichTTLAndExpiryBadges(v, x, y, w, cp)
}

// =============================================================================
// 8. Transfer / Bank Card (VietQR + Bank Logo + Dynamic Layout) (TR-01..04)
// =============================================================================

func resolveTransferBankLogo(tr *inbox.TransferCard) string {
	if tr == nil {
		return ""
	}
	if tr.BankLogo != "" {
		return tr.BankLogo
	}
	if binInt, err := strconv.Atoi(strings.TrimSpace(tr.BankBIN)); err == nil && binInt > 0 {
		snap, _, _ := currentTransferSnapshot()
		if b := findBankByBIN(snap.Banks, binInt); b != nil && b.Logo != "" {
			return b.Logo
		}
	}
	return ""
}

func buildTransferCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.icon = "Bank_24_Line"
	v.w = min(maxWidth, 320)
	tr := c.Transfer
	v.title = "Thông tin chuyển khoản"
	if tr != nil && tr.BankName != "" {
		v.badge = tr.BankName
	} else if tr != nil && tr.BankBIN != "" {
		v.badge = "BIN " + tr.BankBIN
	} else {
		v.badge = "Ngân hàng"
	}
	rm.transferBankLogo = resolveTransferBankLogo(tr)

	if tr == nil || tr.AccountNumber == "" {
		v.state = cardStateError
		v.subtitle = "Thiếu số tài khoản"
		v.action = "transfer_detail"
		v.cta = "Xem chi tiết"
		v.h = 112
		return
	}

	v.subtitle = tr.AccountNumber
	v.action = "transfer_detail"
	v.cta = "Sao chép STK"

	// TR-01: Preserve parsed tr.QRData (or build standard EMVCo VietQR payload).
	rm.transferQRPayload = buildVietQRPayload(*tr)
	rm.transferShowQR = rm.transferQRPayload != ""

	// TR-03: Dynamic height accommodating Bank logo, Account, Holder, Amount, Note & VietQR with zero overflow!
	h := 48 // Header strip (32x32 logo + title + bank name)
	// Account info container rows:
	infoH := 16 + 22 // top pad + account number
	if tr.HolderName != "" {
		infoH += 20
	}
	if tr.Amount != "" {
		infoH += 20
	}
	if tr.Note != "" {
		infoH += 22
	}
	infoH += 10 // bottom pad inside box
	h += infoH + 10
	if rm.transferShowQR {
		h += transferQRBoxSize + 24
	}
	h += 38 // CTA footer
	v.h = h
}

func (v *cardView) drawTransfer(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	tr := v.card.Transfer

	// TR-02: 32x32 r=4 bank logo + title + bank name header.
	logoX, logoY := x+12, y+10
	if v.preview != nil {
		box(logoX, logoY, 32, 32, 4, white)
		drawRichPreviewRounded(v.preview, logoX, logoY, 32, 32, 4, 4, 4, 4)
	} else {
		drawBankLogoBox(rm.transferBankLogo, logoX, logoY, 32)
	}
	str(x+52, y+18, 14, trim(v.title, max(40, w-64), 14, 1), cp.fg, 1)
	str(x+52, y+35, 12, trim(v.badge, max(40, w-64), 12, 1), cp.accent, 1)

	fy := y + v.h - 36
	boxY := y + 48
	qrAreaH := 0
	if rm.transferShowQR {
		qrAreaH = transferQRBoxSize + 24
	}
	boxH := max(48, fy-boxY-qrAreaH-8)
	box(x+12, boxY, w-24, boxH, 6, cp.surfaceSubtle)

	cy := boxY + 18
	tw := max(40, w-44)
	if tr != nil && tr.AccountNumber != "" {
		str(x+22, cy, 15, trim(tr.AccountNumber, tw, 15, 1), cp.fg, 1)
		cy += 22
	} else {
		str(x+22, cy, 13, "Thiếu số tài khoản", cp.errRed, 0)
		cy += 22
	}
	if tr != nil && tr.HolderName != "" {
		str(x+22, cy, 12, trim(strings.ToUpper(tr.HolderName), tw, 12, 0), cp.sub, 0)
		cy += 20
	}
	if tr != nil && tr.Amount != "" {
		amtStr := formatMoney(tr.Amount, "₫")
		str(x+22, cy, 13, trim("Số tiền: "+amtStr, tw, 13, 1), cp.fg, 1)
		cy += 20
	}
	if tr != nil && tr.Note != "" {
		noteW := max(40, tw-54)
		str(x+22, cy, 12, trim("Nội dung: "+tr.Note, noteW, 12, 0), cp.sub, 0)
		// TR-04: Quick inline memo copy button.
		end(x+w-20, cy, 11, "Sao chép", cp.accent, 1)
		recordCardHit(cardSubHit{x: x + w - 72, y: cy - 10, w: 54, h: 20, msg: v.msg, action: "transfer_copy_note", data: tr.Note})
	}

	// TR-01: Scannable VietQR preview rendered directly on the timeline card.
	if rm.transferShowQR {
		qy := boxY + boxH + 8
		qx := x + (w-(transferQRBoxSize+12))/2
		box(qx-1, qy-1, transferQRBoxSize+14, transferQRBoxSize+14, 7, cp.divider)
		box(qx, qy, transferQRBoxSize+12, transferQRBoxSize+12, 6, white)
		if qrTex := vietQRTexture(rm.transferQRPayload, transferQRBoxSize); qrTex != nil {
			drawPreview(qrTex, qx+6, qy+6, transferQRBoxSize, transferQRBoxSize)
		} else {
			ico("qr_code_20", qx+6+transferQRBoxSize/2, qy+6+transferQRBoxSize/2, 36, 0x081b3a)
		}
		recordCardHit(cardSubHit{x: qx, y: qy, w: transferQRBoxSize + 12, h: transferQRBoxSize + 12, msg: v.msg, action: "transfer_detail"})
	}

	// Safe dual CTA footer: Copy STK (normalized digits) | View Detail (NEVER auto-transfers!).
	fill(x+12, fy, w-24, 1, cp.divider)
	if tr != nil && tr.AccountNumber != "" {
		half := w / 2
		center(x+half/2, fy+18, 13, "Sao chép STK", cp.accent, 1)
		fill(x+half, fy+7, 1, 22, cp.divider)
		center(x+half+(w-half)/2, fy+18, 13, "Xem chi tiết", cp.fg, 1)
		recordCardHit(cardSubHit{x: x, y: fy, w: half, h: 36, msg: v.msg, action: "transfer_copy", data: tr.AccountNumber})
		recordCardHit(cardSubHit{x: x + half, y: fy, w: w - half, h: 36, msg: v.msg, action: "transfer_detail"})
	} else {
		center(x+w/2, fy+18, 13, "Xem chi tiết", cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: fy, w: w, h: 36, msg: v.msg, action: "transfer_detail"})
	}
	drawRichTTLAndExpiryBadges(v, x, y, w, cp)
}

// =============================================================================
// 9. Forward Bundle Card (FW-01..04)
// =============================================================================

// forwardItemsForCard unifies c.Forward.Items and c.Items fallback (FW-01) so
// buildForwardCard, drawForward, and forwardBundleSheet always read identical items.
func forwardItemsForCard(c inbox.Card) []inbox.ForwardItem {
	if c.Forward != nil && len(c.Forward.Items) > 0 {
		return c.Forward.Items
	}
	if len(c.Items) == 0 {
		return nil
	}
	out := make([]inbox.ForwardItem, 0, len(c.Items))
	for _, it := range c.Items {
		txt := it.Description
		if txt == "" {
			txt = it.Caption
		}
		out = append(out, inbox.ForwardItem{
			Type:       it.Type,
			AuthorName: it.Title,
			Text:       txt,
			URL:        it.URL,
			Thumbnail:  it.Thumbnail,
		})
	}
	return out
}

func isForwardThumbItem(it inbox.ForwardItem) bool {
	if mediaURL(it.Thumbnail) {
		return true
	}
	switch it.Type {
	case model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeGIF, model.MsgTypeVoice, model.MsgTypeLocation:
		return true
	}
	return false
}

func buildForwardCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.icon = "outline-multi-message"
	v.w = min(maxWidth, 320)
	fc := c.Forward
	items := forwardItemsForCard(c)
	rm.fwdItems = items
	rm.fwdSingle = fc != nil && fc.Single

	count := len(items)
	if fc != nil && fc.Count > count {
		count = fc.Count
	}
	if fc != nil && fc.Title != "" {
		v.title = fc.Title
	}
	if v.title == "" {
		if rm.fwdSingle {
			v.title = "Tin nhắn được chuyển tiếp"
		} else {
			v.title = "Tin nhắn chuyển tiếp"
		}
	}
	if rm.fwdSingle {
		v.badge = "Chuyển tiếp"
	} else if count > 0 {
		v.badge = fmt.Sprintf("%d tin nhắn", count)
	}
	if fc != nil && fc.SourceName != "" {
		v.subtitle = "Từ: " + fc.SourceName
	}

	previewN := min(3, len(items))
	rowsH := 0
	if previewN == 0 {
		rowsH = 22
	} else {
		for i := 0; i < previewN; i++ {
			if isForwardThumbItem(items[i]) {
				rm.fwdHasThumb = true
				rowsH += 46
			} else {
				rowsH += 22
			}
		}
	}
	v.action = "forward_bundle"
	if rm.fwdSingle {
		v.cta = "Xem tin nhắn"
	} else if count > 0 {
		v.cta = fmt.Sprintf("Xem tất cả (%d)", count)
	} else {
		v.cta = "Xem gói tin nhắn"
	}
	v.h = 54 + rowsH + 38
	if v.subtitle != "" {
		v.h += 18
	}
}

func (v *cardView) drawForward(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	ico("outline-multi-message", x+24, y+20, 18, cp.accent)
	// FW-04: Reserve only actual badge width (never hardcoding 120px when badge is empty!).
	badgeReserve := 16
	if v.badge != "" {
		badgeReserve = safeTextWidth(v.badge, 12, 0) + 24
	}
	str(x+40, y+20, 14, trim(v.title, max(40, w-40-badgeReserve), 14, 1), cp.fg, 1)
	if v.badge != "" {
		end(x+w-12, y+20, 12, v.badge, cp.sub, 0)
	}

	cy := y + 40
	if v.subtitle != "" {
		str(x+14, cy, 12, trim(v.subtitle, max(40, w-28), 12, 0), cp.soft, 0)
		cy += 18
	}

	items := rm.fwdItems
	if len(items) == 0 {
		items = forwardItemsForCard(v.card)
	}
	stripeTop := cy - 4
	if len(items) == 0 {
		fill(x+14, stripeTop, 3, 20, cp.accent)
		str(x+24, cy+6, 13, "Bấm để xem nội dung chuyển tiếp", cp.sub, 0)
	} else {
		shown := min(3, len(items))
		stripeH := 0
		for i := 0; i < shown; i++ {
			if isForwardThumbItem(items[i]) {
				stripeH += 46
			} else {
				stripeH += 22
			}
		}
		fill(x+14, stripeTop, 3, max(18, stripeH-2), cp.accent)
		for i := 0; i < shown; i++ {
			it := items[i]
			snippet := it.Text
			if snippet == "" {
				snippet = "[" + cardTypeLabel(inbox.Card{Type: it.Type}) + "]"
			}
			line := snippet
			if it.AuthorName != "" {
				line = it.AuthorName + ": " + snippet
			}
			if isForwardThumbItem(it) {
				// FW-02: 40x40 rounded media/video/voice/location thumbnail.
				tx, ty := x+24, cy
				box(tx, ty, 40, 40, 4, cp.surfaceSubtle)
				var thumbTex *tex
				if i < len(rm.fwdThumbs) {
					thumbTex = rm.fwdThumbs[i]
				}
				switch {
				case thumbTex != nil:
					drawRichPreviewRounded(thumbTex, tx, ty, 40, 40, 4, 4, 4, 4)
				case it.Type == model.MsgTypeLocation:
					if !drawPCAssetRounded("chat_bubble_map", tx, ty, 40, 40, 4, 4, 4, 4, true) {
						ico("icon-outline-location", tx+20, ty+20, 18, cp.errRed)
					}
				case it.Type == model.MsgTypeVoice:
					box(tx+6, ty+6, 28, 28, 14, cp.voiceBtnBg)
					ico("Play_24_Filled", tx+21, ty+20, 12, white)
				default:
					ico("Photo_24_Line", tx+20, ty+20, 18, cp.sub)
				}
				if it.Type == model.MsgTypeVideo {
					box(tx+10, ty+10, 20, 20, 10, 0x18202a)
					ico("Play_24_Filled", tx+21, ty+20, 10, white)
				}
				str(tx+48, ty+14, 13, trim(line, max(40, w-84), 13, 0), cp.fg, 0)
				str(tx+48, ty+30, 11, cardTypeLabel(inbox.Card{Type: it.Type}), cp.soft, 0)
				cy += 46
			} else {
				str(x+24, cy+8, 13, trim(line, max(40, w-36), 13, 0), cp.sub, 0)
				cy += 22
			}
		}
	}

	fill(x+12, y+v.h-34, w-24, 1, cp.divider)
	center(x+w/2, y+v.h-16, 13, v.cta, cp.accent, 1)
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "forward_bundle"})
	drawRichTTLAndExpiryBadges(v, x, y, w, cp)
}

// =============================================================================
// 10. System Event, E2EE & Onboarding Cards (SY-01..05)
// =============================================================================

func buildSystemEventCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.frameless = true
	v.centered = true
	v.noStamp = true
	v.action = ""
	v.cta = ""

	sec := c.SystemEvent
	v.icon = systemEventIcon(sec)
	v.title = formatSystemEventText(sec, c.Title)

	if sec != nil {
		rm.sysKind = sec.CardKind
		rm.sysActorUID = sec.ActorID.String()
		rm.sysActorName = sec.ActorName
		rm.sysActorAvatar = sec.ActorAvatar
		if len(sec.Targets) > 0 {
			rm.sysTargetUID = sec.Targets[0].UID.String()
			rm.sysTargetName = sec.Targets[0].Name
		}
		// SY-01: Determine inline CTA for actionable system events.
		lowAct := strings.ToLower(sec.Action)
		switch {
		case sec.InviteLink != "":
			rm.sysInlineCTA = "Copy link"
			rm.sysCTAAction = "copy_link"
			rm.sysCTAData = sec.InviteLink
		case strings.Contains(lowAct, "link_off") || strings.Contains(lowAct, "disable_link"):
			rm.sysInlineCTA = "Bật link nhóm"
			rm.sysCTAAction = "group_settings"
		case strings.Contains(lowAct, "join_appr") || strings.Contains(lowAct, "approval") || strings.Contains(lowAct, "setting"):
			rm.sysInlineCTA = "Xem chi tiết"
			rm.sysCTAAction = "group_settings"
		}
	}

	// SY-02 / SY-04: Dedicated E2EE & onboarding rich system cards.
	switch rm.sysKind {
	case "e2ee_banner":
		v.w = min(maxWidth, 400)
		if v.title == "" || v.title == "Cập nhật hệ thống nhóm" {
			v.title = "Tin nhắn đã được mã hóa đầu cuối để bảo vệ quyền riêng tư của bạn."
		}
		v.h = 88
		return
	case "e2ee_undecipherable":
		v.w = min(maxWidth, 380)
		if v.title == "" || v.title == "Cập nhật hệ thống nhóm" {
			v.title = "Tin nhắn chưa thể giải mã trên thiết bị này"
		}
		v.h = 64
		return
	case "e2ee_waiting":
		v.w = min(maxWidth, 380)
		if v.title == "" || v.title == "Cập nhật hệ thống nhóm" {
			v.title = "Đang chờ tin nhắn này. Quá trình này có thể mất một lúc."
		}
		v.h = 64
		return
	case "new_friend":
		v.w = min(maxWidth, 400)
		if v.title == "" || v.title == "Cập nhật hệ thống nhóm" {
			v.title = "Các bạn đã trở thành bạn bè trên Zalo"
		}
		v.h = 112
		return
	case "group_onboard":
		v.w = min(maxWidth, 400)
		if v.title == "" || v.title == "Cập nhật hệ thống nhóm" {
			v.title = "Nhóm đã được tạo. Bắt đầu trò chuyện cùng mọi người!"
		}
		v.h = 104
		return
	}

	// SY-03: Max-width 90% of timeline (removing rigid 440px cap) & up to 6 lines (no 3-line truncation).
	pillMax := max(160, maxWidth*90/100)
	ctaExtra := 0
	if rm.sysInlineCTA != "" {
		ctaExtra = safeTextWidth(rm.sysInlineCTA, 13, 1) + 12
	}
	leadW := 30
	if rm.sysActorUID != "" || rm.sysActorAvatar != "" {
		leadW = 34
	}
	lines := safeWrapText(v.title, max(80, pillMax-leadW-16), 6)
	rm.sysLines = lines
	textW := 0
	for i, l := range lines {
		lw := safeTextWidth(l, 13, 0)
		if i == len(lines)-1 && ctaExtra > 0 {
			lw += ctaExtra
		}
		textW = max(textW, lw)
	}
	v.w = min(pillMax, max(120, textW+leadW+16))
	v.h = max(32, 14+len(lines)*18)
}

func (v *cardView) drawSystemEvent(x, y, w int, cp cardPalette) {
	rm := v.richMeta()

	// SY-02: Official E2EE cards using assets/pc/e2ee-lock.svg.
	switch rm.sysKind {
	case "e2ee_banner":
		drawCardFrame(x, y, w, v.h, 6, cp.surfaceSubtle)
		if !drawPCAsset("e2ee-lock", x+14, y+24, 40, 40) {
			ico("e2ee-solid-lock-2", x+34, y+44, 28, cp.accent)
		}
		tw := max(60, w-76)
		lines := safeWrapText(v.title, tw, 2)
		for i, l := range lines {
			str(x+64, y+24+i*18, 13, l, cp.fg, 0)
		}
		str(x+64, y+66, 13, "Tìm hiểu thêm", cp.accent, 1)
		recordCardHit(cardSubHit{x: x + 60, y: y + 54, w: 110, h: 24, msg: v.msg, action: "e2ee_learn_more"})
		return
	case "e2ee_undecipherable", "e2ee_waiting":
		drawCardFrame(x, y, w, v.h, 8, cp.surfaceSubtle)
		if !drawPCAsset("e2ee-lock", x+14, y+(v.h-28)/2, 28, 28) {
			ico("e2ee-solid-lock-2", x+28, y+v.h/2, 20, cp.sub)
		}
		tw := max(60, w-62)
		lines := safeWrapText(v.title, tw, 2)
		sy := y + (v.h-len(lines)*18)/2 + 9
		for i, l := range lines {
			str(x+50, sy+i*18, 13, l, cp.sub, 0)
		}
		return
	case "new_friend":
		drawCardFrame(x, y, w, v.h, 6, cp.surface)
		if rm.sysActorUID != "" || rm.sysActorAvatar != "" {
			_, av, slot := resolveRichUserDisplay(model.ID(rm.sysActorUID), rm.sysActorName)
			if av == "" {
				av = rm.sysActorAvatar
			}
			drawMemberAvatar(slot, rm.sysActorUID, rm.sysActorName, av, x+w/2-20, y+14, 40)
		} else if !drawPCAsset("avatar_zalo", x+w/2-20, y+14, 40, 40) {
			ico("FriendReq_24_Line", x+w/2, y+34, 24, cp.accent)
		}
		center(x+w/2, y+68, 14, trim(v.title, max(60, w-28), 14, 1), cp.fg, 1)
		center(x+w/2, y+90, 12, "Hãy gửi lời chào đến người bạn mới", cp.sub, 0)
		return
	case "group_onboard":
		drawCardFrame(x, y, w, v.h, 6, cp.surface)
		if !drawPCAsset("system_avatar", x+16, y+16, 36, 36) {
			ico("Group_24_Line", x+34, y+34, 24, cp.accent)
		}
		str(x+62, y+26, 14, trim(v.title, max(60, w-76), 14, 1), cp.fg, 1)
		str(x+62, y+46, 12, "Mời thêm bạn bè tham gia cuộc trò chuyện", cp.sub, 0)
		fill(x+14, y+v.h-34, w-28, 1, cp.divider)
		ctaLbl := "Thêm thành viên"
		ctaAct := "group_add_member"
		if rm.sysCTAData != "" {
			ctaLbl = "Copy link nhóm"
			ctaAct = "copy_link"
		}
		center(x+w/2, y+v.h-17, 13, ctaLbl, cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: y + v.h - 34, w: w, h: 34, msg: v.msg, action: "system_cta", data: ctaAct + "|" + rm.sysCTAData})
		return
	}

	// SY-01 & SY-03: Translucent centered pill with actor avatar, bold clickable usernames & inline CTA.
	drawTranslucentPill(x, y, w, v.h, min(16, v.h/2))
	textStartX := x + 30
	if rm.sysActorUID != "" || rm.sysActorAvatar != "" {
		_, av, slot := resolveRichUserDisplay(model.ID(rm.sysActorUID), rm.sysActorName)
		if av == "" {
			av = rm.sysActorAvatar
		}
		drawMemberAvatar(slot, rm.sysActorUID, rm.sysActorName, av, x+8, y+(v.h-20)/2, 20)
		textStartX = x + 34
	} else {
		ico(v.icon, x+17, y+v.h/2, 15, cp.sub)
	}

	lines := rm.sysLines
	if len(lines) == 0 {
		lines = safeWrapText(v.title, max(40, w-(textStartX-x)-12), 6)
	}
	startY := y + (v.h-len(lines)*18)/2 + 9
	for i, l := range lines {
		ly := startY + i*18
		avail := max(40, w-(textStartX-x)-12)
		// Highlight bold clickable actor/target usernames when present on this line.
		cx := textStartX
		remaining := l
		if i == 0 && rm.sysActorName != "" && strings.HasPrefix(remaining, rm.sysActorName) {
			aw := safeTextWidth(rm.sysActorName, 13, 1)
			str(cx, ly, 13, rm.sysActorName, cp.fg, 1)
			if rm.sysActorUID != "" {
				recordCardHit(cardSubHit{x: cx, y: ly - 9, w: aw, h: 18, msg: v.msg, action: "system_user", data: rm.sysActorUID})
			}
			cx += aw
			remaining = strings.TrimPrefix(remaining, rm.sysActorName)
			avail = max(20, avail-aw)
		}
		if rm.sysTargetName != "" && strings.Contains(remaining, rm.sysTargetName) {
			before, after, found := strings.Cut(remaining, rm.sysTargetName)
			if found {
				bw := safeTextWidth(before, 13, 0)
				str(cx, ly, 13, before, cp.sub, 0)
				cx += bw
				tw := safeTextWidth(rm.sysTargetName, 13, 1)
				str(cx, ly, 13, rm.sysTargetName, cp.fg, 1)
				if rm.sysTargetUID != "" {
					recordCardHit(cardSubHit{x: cx, y: ly - 9, w: tw, h: 18, msg: v.msg, action: "system_user", data: rm.sysTargetUID})
				}
				cx += tw
				remaining = after
				avail = max(20, avail-bw-tw)
			}
		}
		if remaining != "" {
			str(cx, ly, 13, trim(remaining, avail, 13, 0), cp.sub, 0)
			cx += safeTextWidth(trim(remaining, avail, 13, 0), 13, 0)
		}
		if i == len(lines)-1 && rm.sysInlineCTA != "" {
			ctaW := safeTextWidth(rm.sysInlineCTA, 13, 1)
			ctaX := min(x+w-12-ctaW, cx+6)
			str(ctaX, ly, 13, rm.sysInlineCTA, cp.accent, 1)
			recordCardHit(cardSubHit{
				x: ctaX - 2, y: ly - 9, w: ctaW + 4, h: 18,
				msg: v.msg, action: "system_cta", data: rm.sysCTAAction + "|" + rm.sysCTAData,
			})
		}
	}
}

func systemEventIcon(sec *inbox.SystemEventCard) string {
	if sec == nil {
		return "outline-info"
	}
	act := strings.ToLower(sec.Action)
	switch {
	case strings.Contains(act, "e2ee"):
		return "e2ee-solid-lock-2"
	case strings.Contains(act, "add"), strings.Contains(act, "join"), strings.Contains(act, "invite"), strings.Contains(act, "friend"):
		return "AddUser_24_Line"
	case strings.Contains(act, "leave"), strings.Contains(act, "kick"), strings.Contains(act, "remove"), strings.Contains(act, "disperse"), strings.Contains(act, "disband"):
		return "Exit_24_Line"
	case strings.Contains(act, "rename"), strings.Contains(act, "name"):
		return "edit-name"
	case strings.Contains(act, "avatar"):
		return "Photo_24_Line"
	case strings.Contains(act, "link"):
		return "icon-outline-link"
	case strings.Contains(act, "lock") || strings.Contains(act, "mute") || strings.Contains(act, "block"):
		return "Lock_24_Line"
	case strings.Contains(act, "admin"), strings.Contains(act, "owner"), strings.Contains(act, "deputy"):
		return "crown"
	case strings.Contains(act, "pin"):
		return "outline-pin"
	default:
		return "outline-info"
	}
}

func formatSystemEventText(sec *inbox.SystemEventCard, fallback string) string {
	if sec == nil {
		if fallback != "" {
			return fallback
		}
		return "Cập nhật hệ thống nhóm"
	}
	if sec.Summary != "" && sec.Action == "" {
		return sec.Summary
	}
	actor := sec.ActorName
	if actor == "" && !sec.ActorID.IsEmpty() {
		actor = "Thành viên"
	}
	var names []string
	for _, t := range sec.Targets {
		if t.Name != "" {
			names = append(names, t.Name)
		} else if !t.UID.IsEmpty() {
			names = append(names, "thành viên")
		}
	}
	targetStr := strings.Join(names, ", ")
	act := strings.ToLower(sec.Action)
	switch {
	case strings.Contains(act, "add_admin") || strings.Contains(act, "add_deputy"):
		if actor != "" && targetStr != "" {
			return actor + " đã bổ nhiệm " + targetStr + " làm phó nhóm"
		}
	case strings.Contains(act, "remove_admin") || strings.Contains(act, "remove_deputy"):
		if actor != "" && targetStr != "" {
			return actor + " đã gỡ quyền phó nhóm của " + targetStr
		}
	case strings.Contains(act, "transfer_owner") || strings.Contains(act, "change_owner"):
		if actor != "" && targetStr != "" {
			return actor + " đã chuyển quyền trưởng nhóm cho " + targetStr
		}
	case strings.Contains(act, "add") || strings.Contains(act, "invite"):
		if actor != "" && targetStr != "" {
			return actor + " đã thêm " + targetStr + " vào nhóm"
		}
	case strings.Contains(act, "join_appr") || strings.Contains(act, "approval"):
		if actor != "" {
			return actor + " đã cập nhật chế độ duyệt thành viên"
		}
		return "Đã cập nhật chế độ duyệt thành viên"
	case strings.Contains(act, "join"):
		if targetStr != "" {
			return targetStr + " đã tham gia nhóm"
		}
		if actor != "" {
			return actor + " đã tham gia nhóm"
		}
	case strings.Contains(act, "leave"):
		if actor != "" {
			return actor + " đã rời khỏi nhóm"
		}
	case strings.Contains(act, "kick") || strings.Contains(act, "remove"):
		if actor != "" && targetStr != "" {
			return actor + " đã mời " + targetStr + " ra khỏi nhóm"
		}
		if targetStr != "" {
			return targetStr + " đã bị mời ra khỏi nhóm"
		}
	case strings.Contains(act, "rename") || strings.Contains(act, "update_name"):
		if actor != "" && sec.GroupName != "" {
			return actor + " đã đổi tên nhóm thành “" + sec.GroupName + "”"
		}
	case strings.Contains(act, "avatar"):
		if actor != "" {
			return actor + " đã thay đổi ảnh đại diện nhóm"
		}
		return "Ảnh đại diện nhóm đã được thay đổi"
	case strings.Contains(act, "link_on") || strings.Contains(act, "enable_link"):
		if actor != "" {
			return actor + " đã bật link tham gia nhóm"
		}
		return "Link tham gia nhóm đã được bật"
	case strings.Contains(act, "link_off") || strings.Contains(act, "disable_link"):
		if actor != "" {
			return actor + " đã tắt link tham gia nhóm"
		}
		return "Link tham gia nhóm đã bị tắt"
	case strings.Contains(act, "unlock_send"):
		if actor != "" {
			return actor + " đã mở quyền gửi tin nhắn cho tất cả thành viên"
		}
		return "Tất cả thành viên đã có thể gửi tin nhắn"
	case strings.Contains(act, "lock_send") || strings.Contains(act, "mute_group"):
		if actor != "" {
			return actor + " đã chỉ cho phép trưởng/phó nhóm gửi tin nhắn"
		}
		return "Chỉ trưởng/phó nhóm mới có thể gửi tin nhắn"
	case strings.Contains(act, "block_share"):
		return "Đã cập nhật thiết lập chặn chia sẻ nội dung"
	case strings.Contains(act, "community"):
		return "Nhóm đã được nâng cấp thành Cộng đồng"
	case strings.Contains(act, "disperse") || strings.Contains(act, "disband"):
		return "Nhóm đã bị giải tán"
	case strings.Contains(act, "admin") || strings.Contains(act, "deputy"):
		if actor != "" && targetStr != "" {
			return actor + " đã cập nhật quyền quản trị cho " + targetStr
		}
	case strings.Contains(act, "new_friend") || strings.Contains(act, "accept_friend"):
		return "Các bạn đã trở thành bạn bè trên Zalo"
	case strings.Contains(act, "sent_request") || strings.Contains(act, "friend_request"):
		return "Bạn đã gửi lời mời kết bạn"
	}
	if sec.Summary != "" {
		return sec.Summary
	}
	if fallback != "" {
		return fallback
	}
	return "Cập nhật hệ thống nhóm"
}

// =============================================================================
// 11. Call Log Card (CL-01..06, unified onto callCardFromInbox + 12 SVGs)
// =============================================================================

func buildCallCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	// CL-01: Single source of truth via call_ui.go:callCardFromInbox!
	pres := callCardFromInbox(c.Call, v.own)
	rm.callPres = pres

	v.frameless = true
	v.outsideStamp = true // CL-06 / RX-05: timestamp sits cleanly outside below bubble.
	v.title = pres.Title
	v.subtitle = pres.Subtitle
	v.icon = pres.Icon
	if pres.CanCallback {
		v.action = "call_redial"
		v.cta = pres.CallbackLabel // "GỌI LẠI" (CL-05)
	} else {
		v.action = ""
		v.cta = "" // CL-04: Hide divider & callback CTA when !EnableCallback.
	}

	// Active Real Zalo PC .call-msg geometry: min-width 180px, border-radius 10px, padding 8px 12px, 14px subtitle.
	titleW := safeTextWidth(v.title, 14, 1) + 24
	subW := 12 + 24 + 6 + safeTextWidth(v.subtitle, 14, 0) + 12
	needW := max(titleW, subW)
	minW := min(maxWidth, pcCallCardMinW)
	capW := min(maxWidth, max(pcCallCardMinW, min(260, needW)))
	v.w = clampInt(needW, minW, max(minW, capW))

	if pres.CanCallback {
		v.h = 106
	} else {
		v.h = 70
	}
}

func (v *cardView) drawCall(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	pres := rm.callPres
	if pres.Title == "" {
		pres = callCardFromInbox(v.card.Call, v.own)
	}

	// Active Real Zalo PC .call-msg bubble: border-radius 10px, padding 8px 12px, outside sent-time below.
	drawCardFrame(x, y, w, v.h, 10, cardBubbleBg(v.own))

	titleCol := cp.fg
	// Red title for incoming callee missed & rejected calls ("Bạn bị nhỡ", "Bạn đã từ chối") — NEVER outgoing!
	if pres.Danger {
		titleCol = cp.errRed
	}
	str(x+12, y+18, 14, trim(v.title, max(40, w-24), 14, 1), titleCol, 1)

	// Official 24x24 dual-color SVG from assets/pc/call-*.svg + 14px subtitle (padding 8px 12px).
	if pres.AssetName == "" || !drawPCAsset(pres.AssetName, x+12, y+36, 24, 24) {
		iconCol := cp.accent
		if pres.Danger {
			iconCol = cp.errRed
		} else if pres.Direction == "incoming" {
			iconCol = cp.okGreen
		}
		ico(v.icon, x+24, y+48, 18, iconCol)
	}
	str(x+42, y+48, 14, trim(v.subtitle, max(40, w-54), 14, 0), cp.sub, 0)

	// CL-04 & CL-05: Uppercase "GỌI LẠI" hidden when !EnableCallback.
	if pres.CanCallback && v.cta != "" {
		fill(x+12, y+v.h-35, w-24, 1, cp.divider)
		center(x+w/2, y+v.h-17, 14, v.cta, cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: y + v.h - 35, w: w, h: 35, msg: v.msg, action: "call_redial"})
	}
}

// =============================================================================
// 12. OA chat.list.action, Zinstant & ECard (OA-01..06)
// =============================================================================

func buildTemplateCard(v *cardView, c inbox.Card, maxWidth int) {
	rm := v.richMeta()
	v.frameless = true
	v.outsideStamp = true
	v.icon = "outline-info"

	tc := c.Template
	if tc == nil {
		// OA-04: Official .zinstant-error (300x132, 40px Warning_Circle_24_Line, "Tải nội dung không thành công" + "Thử lại").
		v.templateUnsupported = true
		v.w = min(maxWidth, zinstantErrW)
		v.title = "Tải nội dung không thành công"
		v.subtitle = "Thử lại"
		v.action, v.cta = "oa_retry", "Thử lại"
		v.h = zinstantErrH
		return
	}

	rm.oaIsECard = tc.IsECard || tc.Format == "ecard" || c.Type == inbox.MsgTypeECard
	rm.oaECardStickers = rm.oaIsECard && len(tc.Stickers) > 0

	if rm.oaIsECard {
		// OA-03: Dedicated centered 331px (r=6) .ecard renderer!
		v.centered = true
		v.noStamp = true
		v.w = min(maxWidth, ecardWidth)
		v.badge = "Thiệp Zalo"
		v.icon = "icon-outline-ecard-msg"
		v.title = tc.Title
		v.subtitle = tc.Subtitle
		if mediaURL(tc.BannerURL) {
			v.mediaH = ecardBannerH
		}
		v.action = "template_detail"
		if len(tc.Actions) > 0 && tc.Actions[0].Label != "" {
			v.cta = tc.Actions[0].Label
		}
		v.recomputeTemplateHeight()
		return
	}

	// OA / Zinstant width (360px OA; Zinstant up to 600px when wide structured rows exist).
	v.w = min(maxWidth, pcOACardW)
	switch tc.Format {
	case "zinstant", "zinstant_v2":
		v.badge = "Zinstant"
		if len(tc.Data) > 0 && maxWidth > pcOACardW {
			v.w = min(maxWidth, min(zinstantMaxW, pcOACardW+80))
		}
	default:
		v.badge = "" // OA-02: NO synthetic "Zalo OA" badge row inside card!
	}

	v.title = tc.Title
	v.subtitle = tc.Subtitle
	if len(tc.Children) == 0 {
		v.templateRows = parseTemplateRows(tc.Data)
	}
	hasStructure := v.title != "" || v.subtitle != "" || len(tc.Children) > 0 || len(v.templateRows) > 0 || len(tc.Actions) > 0 || mediaURL(tc.BannerURL)
	if !hasStructure {
		v.templateUnsupported = true
		v.w = min(maxWidth, zinstantErrW)
		v.title = "Tải nội dung không thành công"
		v.subtitle = "Thử lại"
		v.action, v.cta = "oa_retry", "Thử lại"
		v.h = zinstantErrH
		return
	}

	if mediaURL(tc.BannerURL) {
		if tc.Format == "oa" || len(tc.Children) > 0 {
			v.mediaH = oaBannerH // OA-02: 232px official OA banner height!
		} else {
			v.mediaH = 160
		}
	}
	v.action = "template_detail"
	if len(tc.Actions) > 0 {
		v.cta = tc.Actions[0].Label
	}
	if v.cta == "" && templateHasDetailFooter(tc) {
		v.cta = "Xem chi tiết"
	}
	v.recomputeTemplateHeight()
}

func templateHasDetailFooter(tc *inbox.TemplateCard) bool {
	return tc != nil && tc.Format != "zinstant" && tc.Format != "zinstant_v2" &&
		len(tc.Children) == 0 && !tc.HeaderOnly
}

func (v *cardView) recomputeTemplateHeight() {
	rm := v.richMeta()
	if v.templateUnsupported {
		v.h = zinstantErrH // OA-04: Consistent 132px (eliminates 132 vs 124 conflict).
		return
	}
	tc := v.card.Template
	if rm.oaIsECard {
		// OA-03: Centered 331px ECard height math matching drawECard 1:1.
		innerW := max(80, v.w-24)
		h := 0
		if v.mediaH > 0 {
			h += v.mediaH + 12
		} else {
			h += 14
		}
		if v.title != "" {
			h += len(safeWrapText(v.title, innerW, 2)) * 20
		}
		if v.subtitle != "" {
			h += 4 + len(safeWrapText(v.subtitle, innerW, 3))*19
		}
		if rm.oaECardStickers && tc != nil && len(tc.Stickers) > 0 {
			h += 10 + 68
		}
		h += 12 // bottom body pad
		if tc != nil && len(tc.Actions) > 0 {
			h += ecardActionH + 1
		}
		v.h = max(92, h)
		return
	}

	// OA-05: Exact height math matching drawTemplate 1:1 (zero 10px drift).
	innerW := max(100, v.w-20)
	h := 0
	if v.mediaH > 0 {
		h += v.mediaH + 10
	} else {
		h += 12
	}
	if v.title != "" {
		h += len(safeWrapText(v.title, innerW, 2)) * 20
	}
	if v.subtitle != "" {
		h += 4 + len(safeWrapText(v.subtitle, innerW, 3))*18
	}
	if v.title != "" || v.subtitle != "" {
		h += 10
	}
	if tc != nil && len(tc.Children) > 0 {
		h += len(tc.Children) * oaChildRowH
	}
	if len(v.templateRows) > 0 {
		h += 6 + len(v.templateRows)*22 + 4
	}
	actCount := 0
	if tc != nil {
		actCount = min(4, len(tc.Actions))
	}
	if actCount > 0 {
		h += actCount * 36
	} else if templateHasDetailFooter(tc) {
		h += 36
	}
	v.h = max(72, h)
}

func (v *cardView) drawTemplate(x, y, w int, cp cardPalette) {
	rm := v.richMeta()

	// OA-04: Official .zinstant-error card (300x132, 40px Warning_Circle_24_Line, no bottom footer).
	if v.templateUnsupported {
		drawCardFrame(x, y, w, v.h, cardR, cp.surface)
		ico("Warning_Circle_24_Line", x+w/2, y+38, 40, cp.sub)
		center(x+w/2, y+78, 16, trim(v.title, max(60, w-32), 16, 1), cp.fg, 1)
		retryW := safeTextWidth("Thử lại", 14, 1) + 20
		center(x+w/2, y+106, 14, "Thử lại", cp.accent, 1)
		recordCardHit(cardSubHit{x: x + (w-retryW)/2, y: y + 92, w: retryW, h: 28, msg: v.msg, action: "oa_retry"})
		return
	}

	// OA-05: 3-bar .loading-msg skeleton state when loading.
	if rm.oaLoading {
		drawCardFrame(x, y, w, max(108, v.h), cardR, cp.surface)
		box(x+14, y+16, w-28, 16, 4, cp.surfaceSubtle)
		box(x+14, y+42, (w-28)*3/4, 14, 4, cp.surfaceSubtle)
		box(x+14, y+66, (w-28)/2, 14, 4, cp.surfaceSubtle)
		return
	}

	if rm.oaIsECard {
		v.drawECard(x, y, w, cp)
		return
	}

	// OA chat.list.action / Zinstant card (NO synthetic "Zalo OA" badge row!).
	drawCardFrame(x, y, w, v.h, cardR, cp.surface)
	tc := v.card.Template
	cy := y + 12

	// OA-02: 232px header banner with top-only [8, 8, 0, 0] rounded corners.
	if v.mediaH > 0 {
		box(x, y, w, v.mediaH, cardR, cp.surfaceSubtle)
		fill(x, y+v.mediaH-cardR, w, cardR, cp.surfaceSubtle)
		if v.preview != nil {
			drawRichPreviewRounded(v.preview, x, y, w, v.mediaH, cardR, cardR, 0, 0)
		} else {
			ico("Photo_24_Line", x+w/2, y+v.mediaH/2, 28, cp.sub)
		}
		cy = y + v.mediaH + 10
	}

	headerStartY := y
	innerW := max(60, w-20)
	if v.title != "" {
		for _, l := range safeWrapText(v.title, innerW, 2) {
			str(x+10, cy+8, 15, l, cp.fg, 1)
			cy += 20
		}
	}
	if v.subtitle != "" {
		cy += 4
		for _, l := range safeWrapText(v.subtitle, innerW, 3) {
			str(x+10, cy+7, 13, l, cp.sub, 0)
			cy += 18
		}
	}
	if v.title != "" || v.subtitle != "" {
		cy += 10
	}
	if tc != nil && (tc.HeaderURL != "" || tc.HeaderActionType != "") {
		recordCardHit(cardSubHit{
			x: x, y: headerStartY, w: w, h: max(24, cy-headerStartY),
			msg: v.msg, action: "oa_cta", index: -1, data: tc.HeaderURL,
		})
	}

	// OA-02: .oa-msg-child rows (1px divider, padding 10, 50x50 rounded thumb + title).
	if tc != nil && len(tc.Children) > 0 {
		for i, ch := range tc.Children {
			fill(x+10, cy, w-20, 1, cp.divider)
			thumbX := x + w - 10 - oaChildThumbSz
			thumbY := cy + (oaChildRowH-oaChildThumbSz)/2
			box(thumbX, thumbY, oaChildThumbSz, oaChildThumbSz, 4, cp.surfaceSubtle)
			if i < len(rm.oaChildPreviews) && rm.oaChildPreviews[i] != nil {
				drawRichPreviewRounded(rm.oaChildPreviews[i], thumbX, thumbY, oaChildThumbSz, oaChildThumbSz, 4, 4, 4, 4)
			} else {
				ico("Photo_24_Line", thumbX+oaChildThumbSz/2, thumbY+oaChildThumbSz/2, 18, cp.sub)
			}
			textAvail := max(40, thumbX-(x+10)-10)
			cLines := safeWrapText(ch.Title, textAvail, 2)
			if len(cLines) == 0 && ch.Subtitle != "" {
				cLines = safeWrapText(ch.Subtitle, textAvail, 2)
			}
			ty := cy + (oaChildRowH-max(1, len(cLines))*18)/2 + 9
			for lIdx, l := range cLines {
				str(x+10, ty+lIdx*18, 14, l, cp.fg, 1)
			}
			recordCardHit(cardSubHit{
				x: x, y: cy, w: w, h: oaChildRowH,
				msg: v.msg, action: "oa_child", index: i, data: ch.URL,
			})
			cy += oaChildRowH
		}
	}

	// Structured Zinstant/OA key-value rows (when no OA child items).
	if len(v.templateRows) > 0 {
		cy += 6
		for _, row := range v.templateRows {
			if row.label != "" {
				str(x+10, cy+7, 12, trim(row.label, (w-24)/2, 12, 0), cp.sub, 0)
				end(x+w-10, cy+7, 12, trim(row.value, (w-24)/2, 12, 1), cp.fg, 1)
			} else {
				str(x+10, cy+7, 12, trim(row.value, w-20, 12, 0), cp.fg, 0)
			}
			cy += 22
		}
		cy += 4
	}

	// Action buttons.
	if tc != nil && len(tc.Actions) > 0 {
		n := min(4, len(tc.Actions))
		btnTop := y + v.h - n*36
		for i := 0; i < n; i++ {
			act := tc.Actions[i]
			by := btnTop + i*36
			fill(x+10, by, w-20, 1, cp.divider)
			lbl := act.Label
			if lbl == "" {
				lbl = "Mở"
			}
			center(x+w/2, by+18, 13, trim(lbl, w-24, 13, 1), cp.accent, 1)
			recordCardHit(cardSubHit{
				x: x, y: by, w: w, h: 36,
				msg: v.msg, action: "oa_cta", index: i, data: act.URL,
			})
		}
	} else if templateHasDetailFooter(tc) {
		by := y + v.h - 36
		fill(x+10, by, w-20, 1, cp.divider)
		lbl := v.cta
		if lbl == "" {
			lbl = "Xem chi tiết"
		}
		center(x+w/2, by+18, 13, lbl, cp.accent, 1)
		recordCardHit(cardSubHit{x: x, y: by, w: w, h: 36, msg: v.msg, action: "template_detail"})
	}
}

// drawECard renders official Zalo PC .ecard (centered 331px, r=6, 99px banner,
// centered text, sticker-carousel row, horizontal split 30px action bar) (OA-03).
func (v *cardView) drawECard(x, y, w int, cp cardPalette) {
	rm := v.richMeta()
	tc := v.card.Template
	drawCardFrame(x, y, w, v.h, ecardRadius, cp.surface)

	cy := y + 14
	if v.mediaH > 0 {
		box(x, y, w, v.mediaH, ecardRadius, cp.surfaceSubtle)
		fill(x, y+v.mediaH-ecardRadius, w, ecardRadius, cp.surfaceSubtle)
		if v.preview != nil {
			drawRichPreviewRounded(v.preview, x, y, w, v.mediaH, ecardRadius, ecardRadius, 0, 0)
		} else {
			ico("icon-outline-ecard-msg", x+w/2, y+v.mediaH/2, 28, cp.accent)
		}
		cy = y + v.mediaH + 16
	}

	innerW := max(60, w-24)
	if v.title != "" {
		for _, line := range safeWrapText(v.title, innerW, 2) {
			center(x+w/2, cy, 15, line, cp.fg, 1)
			cy += 20
		}
	}
	if v.subtitle != "" {
		cy += 4
		for _, line := range safeWrapText(v.subtitle, innerW, 3) {
			center(x+w/2, cy, 14, line, cp.sub, 0)
			cy += 19
		}
	}

	// Sticker-carousel ECard row (ecard-sticker-item).
	if rm.oaECardStickers && tc != nil && len(tc.Stickers) > 0 {
		cy += 6
		n := min(4, len(tc.Stickers))
		const stSz = 60
		gap := 8
		totalRowW := n*stSz + (n-1)*gap
		sx := x + (w-totalRowW)/2
		for i := 0; i < n; i++ {
			bx := sx + i*(stSz+gap)
			box(bx, cy, stSz, stSz, 6, cp.surfaceSubtle)
			if i < len(rm.oaStickerTex) && rm.oaStickerTex[i] != nil {
				drawRichPreviewRounded(rm.oaStickerTex[i], bx+2, cy+2, stSz-4, stSz-4, 4, 4, 4, 4)
			} else {
				ico("Sticker_24_Line", bx+stSz/2, cy+stSz/2, 24, cp.accent)
			}
			recordCardHit(cardSubHit{
				x: bx, y: cy, w: stSz, h: stSz,
				msg: v.msg, action: "ecard_sticker", index: i, data: tc.Stickers[i].StickerID.String(),
			})
		}
	}

	// Horizontal split 30px action row (.ecard.action) with vertical .ecard.line dividers.
	if tc != nil && len(tc.Actions) > 0 {
		n := min(3, len(tc.Actions))
		ay := y + v.h - ecardActionH
		fill(x, ay-1, w, 1, cp.divider)
		colW := w / n
		for i := 0; i < n; i++ {
			act := tc.Actions[i]
			ax := x + i*colW
			aw := colW
			if i == n-1 {
				aw = x + w - ax
			}
			if i > 0 {
				fill(ax, ay+6, 1, ecardActionH-12, cp.divider)
			}
			lbl := act.Label
			if lbl == "" {
				lbl = "Mở"
			}
			center(ax+aw/2, ay+ecardActionH/2, 13, trim(lbl, max(30, aw-10), 13, 1), cp.accent, 1)
			recordCardHit(cardSubHit{
				x: ax, y: ay, w: aw, h: ecardActionH,
				msg: v.msg, action: "oa_cta", index: i, data: act.URL,
			})
		}
	} else {
		recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "template_detail"})
	}
}

func parseTemplateRows(raw json.RawMessage) []templateRow {
	if len(raw) == 0 || len(raw) > inbox.MaxPayload {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	var out []templateRow
	for _, listKey := range []string{"rows", "items", "fields", "elements"} {
		var arr []map[string]json.RawMessage
		if json.Unmarshal(m[listKey], &arr) != nil || len(arr) == 0 {
			continue
		}
		for _, item := range arr {
			if len(out) >= 6 {
				return out
			}
			k := jsonStringField(item, "key", "label", "title", "name")
			val := jsonStringField(item, "value", "text", "content", "desc")
			if k != "" || val != "" {
				out = append(out, templateRow{label: k, value: val})
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		if k == "actions" || k == "banner" || k == "image" || k == "title" || k == "subtitle" || k == "templateId" || k == "template_id" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(out) >= 4 {
			break
		}
		val := strings.TrimSpace(string(m[k]))
		var s string
		if json.Unmarshal(m[k], &s) == nil {
			val = s
		}
		if val == "" || val == "null" || len(val) > 120 || strings.HasPrefix(val, "{") || strings.HasPrefix(val, "[") {
			continue
		}
		out = append(out, templateRow{label: k, value: val})
	}
	return out
}

func jsonStringField(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		raw := m[k]
		if len(raw) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// =============================================================================
// 13b. Unknown / Unsupported Card (RE-05: NEVER dump raw JSON in bubble!)
// =============================================================================

func buildUnknownCard(v *cardView, x inbox.Extra, c inbox.Card, maxWidth int) {
	v.icon = "outline-info"
	v.action = "details"
	v.w = min(maxWidth, 306)
	// RE-05: Clean official copy — NEVER expose raw JSON or internal MsgType inside chat bubble!
	v.title = "Tin nhắn chưa hỗ trợ ở phiên bản hiện tại"
	v.badge = ""
	if x.PayloadOmitted {
		v.subtitle = "Dữ liệu thẻ vượt giới hạn lưu trên máy"
		v.h = 98
	} else {
		v.subtitle = ""
		v.h = 80
	}
	v.cta = "CẬP NHẬT"
}

func (v *cardView) drawUnknown(x, y, w int, cp cardPalette) {
	tw := max(40, w-24)
	lines := safeWrapText(v.title, tw, 2)
	cy := y + 20
	for _, line := range lines {
		str(x+12, cy, 14, line, cp.sub, 0)
		cy += 18
	}
	if v.subtitle != "" {
		str(x+12, cy+2, 12, trim(v.subtitle, tw, 12, 0), cp.soft, 0)
	}
	fill(x+12, y+v.h-32, w-24, 1, cp.divider)
	center(x+w/2, y+v.h-15, 13, v.cta, cp.accent, 1)
	recordCardHit(cardSubHit{x: x, y: y, w: w, h: v.h, msg: v.msg, action: "details"})
}

// =============================================================================
// Rich Card Sub-Hit Execution, Activation & Detail Sheets
// =============================================================================

func locationMapsURL(c inbox.Card) string {
	coords := strconv.FormatFloat(c.Latitude, 'f', -1, 64) + "," + strconv.FormatFloat(c.Longitude, 'f', -1, 64)
	raw := "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(coords)
	if pid := strings.TrimSpace(c.PlaceID); pid != "" {
		raw += "&query_place_id=" + url.QueryEscape(pid)
	}
	return raw
}

// openGroupInvitePreviewModal routes directly to the unified 360px Real Zalo PC
// GROUP_PREVIEW modal (with instant jump when already a member, AXH7 + be72).
func openGroupInvitePreviewModal(m inbox.Message, rawURL string) {
	canonical, ok := normalizeZaloGroupLink(rawURL)
	if !ok {
		if !isDangerousURL(rawURL) {
			linkDetails(m, rawURL, nil)
		}
		return
	}
	openGroupPreviewModal(canonical, nil)
}

func cardSubtitleOrFallback(c inbox.Card, fb string) string {
	if c.Description != "" {
		return c.Description
	}
	return fb
}

func openUserProfileByUID(uid model.ID, name, avatar string) bool {
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(uid.String()), "u"))
	if !validID(clean) {
		return false
	}
	if online != nil && online.c != nil && clean == online.c.SelfID() {
		openSelfProfile()
		return true
	}
	if groups != nil {
		for i, r := range groups.rows {
			if r.Direct && model.ID(strings.TrimPrefix(r.ID.String(), "u")) == clean {
				openPeerProfile(i)
				return true
			}
		}
	}
	openProfileByUser(&model.UserProfile{
		UID:         clean,
		DisplayName: name,
		ZaloName:    name,
		Avatar:      avatar,
	}, "")
	return true
}

// Only explicit clicks reach here. The PC reader passes link targets directly
// as data, and clipboard and toast arguments as a JSON object. In particular
// "data" inside a clipboard command is text, not a service response envelope.
func zinstantClick(aType, raw string) bool {
	args := boardObject(json.RawMessage(strings.TrimSpace(raw)))
	value := func(key string) string {
		var s string
		if json.Unmarshal(args[key], &s) != nil || strings.ContainsRune(s, 0) {
			return ""
		}
		return s
	}
	lang := "vi"
	if settingsUI.prefs.Language == "EN" {
		lang = "en"
	}
	switch aType {
	case "action.zinstant.show.toast":
		if s := value(lang); s != "" {
			notice(s)
			return true
		}
	case "action.copy.clipboard":
		if s := value("content"); s != "" && copyText(s) {
			if lang == "en" {
				notice("Copied to clipboard")
			}
			return true
		}
	case "action.click.zinstant.clipboard.write":
		if s := value("data"); s != "" && copyText(s) {
			msg := value("toast_" + lang)
			if msg == "" {
				msg = value("toast_default")
			}
			if msg != "" {
				notice(msg)
			}
			return true
		}
	}
	return false
}

func dispatchOAAction(m inbox.Message, c inbox.Card, act inbox.TemplateAction) bool {
	aType := strings.ToLower(strings.TrimSpace(act.ActionType))
	isZinstant := c.Type == inbox.MsgTypeZinstant || c.Type == inbox.MsgTypeZinstantV2
	if m.DeletedForMe || m.Recalled || m.Expired || m.Expire(time.Now().UnixMilli()) {
		return false
	}
	if isZinstant {
		switch aType {
		case "action.copy.clipboard", "action.click.zinstant.clipboard.write", "action.zinstant.show.toast":
			return zinstantClick(aType, act.ActionData)
		case "action.group.open.rightmenu", "action.group.open.sharedmedia", "action.mediastore.open.album",
			"action.group.open.list.member", "action.group.open.admintool", "action.group.create.poll":
			// A detached sheet may outlive its chat selection. Never use the
			// active group on behalf of a different or departed conversation.
			if groups == nil || selected < 0 || selected >= len(groups.rows) || m.ThreadID == "" {
				return false
			}
			row := groups.rows[selected]
			if row.ID.String() != m.ThreadID || row.Left || row.Removed {
				return false
			}
			// ChatController opens information and images for both kinds of
			// conversation. Only members, group settings and polls need a group.
			if row.Direct {
				switch aType {
				case "action.group.open.list.member", "action.group.open.admintool":
					return false
				case "action.group.create.poll":
					if settingsUI.prefs.Language == "EN" {
						notice("You do not have permission to create a poll")
					} else {
						notice("Bạn không đủ quyền tạo bình chọn")
					}
					return false
				}
			}
			switch aType {
			case "action.group.open.rightmenu":
				openRightPanelScreen(rpGeneral)
			case "action.group.open.sharedmedia", "action.mediastore.open.album":
				openRightPanelMediaTab(libraryTabMedia)
			case "action.group.open.list.member":
				openRightPanelScreen(rpMembers)
			case "action.group.open.admintool":
				openRightPanelScreen(rpGroupSetting)
			case "action.group.create.poll":
				startCreatePoll(selected)
			}
			return true
		}
	}
	var p object
	if strings.TrimSpace(act.ActionData) != "" {
		p = boardObject(decodeObject([]byte(act.ActionData)))
	}
	switch aType {
	case "action.open.profile":
		if p != nil {
			if uid := field(p, "uid", "userId", "id"); uid != "" {
				openUserProfileByUID(model.ID(uid), act.Label, "")
				return true
			}
			if phone := field(p, "phone", "phoneNumber", "phone_number"); phone != "" {
				openProfileByPhone(phone, false, false)
				return true
			}
		}
	case "action.open.chat.v2", "oa.open.chat":
		if p != nil {
			if oaID := field(p, "oaId", "oa_id"); oaID != "" {
				return openOAConversationByID(oaID)
			}
			if cid := field(p, "convId", "conversationId", "uid", "userId", "id"); cid != "" {
				if strings.HasPrefix(cid, "o") || strings.HasPrefix(cid, "O") {
					return openOAConversationByID(cid)
				}
				if strings.HasPrefix(cid, "g") {
					return routeLink("zalo://conversation?id=" + cid)
				}
				if groups != nil {
					showConversation("u"+model.ID(strings.TrimPrefix(cid, "u")), act.Label, 0, "")
					return true
				}
			}
			if phone := field(p, "phone", "phoneNumber"); phone != "" {
				openProfileByPhone(phone, false, true)
				return true
			}
		}
	case "action.open.sticker":
		if p != nil {
			packID := model.ID(field(p, "cateId", "catId", "packId", "cate_id", "id"))
			stickerID := model.ID(field(p, "stickerId", "sticker_id", "sid"))
			if !packID.IsEmpty() || !stickerID.IsEmpty() {
				sc := inbox.Card{
					Type:  model.MsgTypeSticker,
					Title: act.Label,
					Sticker: &inbox.StickerCard{
						PackID:    packID,
						CateID:    packID,
						StickerID: stickerID,
					},
				}
				openStickerPackPreview(m, sc)
				return true
			}
		}
	case "action.open.inapp", "action.open.outapp", "open_url", "oa.open.url":
		target := strings.TrimSpace(act.URL)
		if isZinstant && strings.TrimSpace(act.ActionData) != "" {
			// A rejected explicit target must never fall through to a
			// different address embedded alongside the action.
			target = strings.TrimSpace(act.ActionData)
			if p != nil {
				target = field(p, "url", "href", "link")
			}
		} else if target == "" && p != nil {
			target = field(p, "url", "href", "link")
		}
		if aType == "action.open.outapp" {
			return openExternalLinkSafe(target)
		}
		return routeLink(target)
	case "action.open.creategroup":
		openSocial("create", -1)
		return true
	case "action.open.grouplist":
		setActiveNavTab(TabContacts)
		return true
	case "action.open.request.joingroup":
		if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
			openRightPanelScreen(rpApprovalQueue)
			return true
		}
	case "action.open.grouptopic.detail", "action.open.calendar.event":
		if p != nil && groups != nil && selected >= 0 && selected < len(groups.rows) {
			tid := model.ID(field(p, "topicId", "eventId", "reminderId", "id"))
			if validID(tid) {
				kind := 1
				if aType == "action.open.calendar.event" {
					kind = 4
				}
				topicDetails(selected, boardTopic{ID: tid, Kind: kind, Title: act.Label}, false, nil)
				return true
			}
		}
	case "action.groupchat.open.polldetail":
		if p != nil && groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
			pidStr := field(p, "pollId", "poll_id", "id")
			if pid, err := strconv.ParseInt(pidStr, 10, 64); err == nil && pid > 0 {
				openPoll(selected, model.Poll{PollID: pid, Question: act.Label})
				return true
			}
		}
	case "action.groupchat.jump.msg":
		if p != nil && groups != nil && selected >= 0 && selected < len(groups.rows) {
			mid := field(p, "msgId", "msg_id", "id")
			if mid != "" {
				jumpMessage(selected, groups.rows[selected].ID, mid, act.Label)
				return true
			}
		}
	case "action.open.pinboard":
		if groups != nil && selected >= 0 && selected < len(groups.rows) {
			openRightPanelScreen(rpBoard)
			return true
		}
	case "action.open.zbiz.feature":
		openCatalogWorkspace()
		return true
	case "oa.query.show":
		if act.Label != "" {
			notice(act.Label)
			return true
		}
	}
	// An unrecognized command is not permission to follow a bundled URL.
	// OA headers without an action type may still be explicit link buttons.
	if aType != "" {
		if settingsUI.prefs.Language == "EN" {
			notice("Please try again on your mobile device.")
		} else {
			notice("Vui lòng mở trên thiết bị di động.")
		}
		return false
	}
	if target := strings.TrimSpace(act.URL); target != "" {
		if isDangerousURL(target) {
			notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
			return false
		}
		if routeLink(target) {
			return true
		}
	}
	templateCardSheet(m, c)
	return true
}

// executeRichCardSubHit handles all rich-card sub-region clicks delegated from
// executeCardSubHit in message_cards.go.
func executeRichCardSubHit(h cardSubHit, x, y int) (handled bool, ok bool) {
	m := h.msg
	c := m.Card()
	switch h.action {
	case "group_invite":
		openGroupInvitePreviewModal(m, h.data)
		return true, true

	case "contact":
		contactCard(m, c)
		return true, true

	case "contact_chat":
		if validID(c.ContactID) && groups != nil {
			name := c.Title
			if c.Contact != nil && c.Contact.Name != "" {
				name = c.Contact.Name
			}
			showConversation("u"+c.ContactID, name, 0, c.Thumbnail)
			return true, true
		}
		contactCard(m, c)
		return true, true

	case "contact_call":
		if validID(c.ContactID) {
			if redialFromCallCard("u"+c.ContactID, false) {
				return true, true
			}
		}
		contactCard(m, c)
		return true, true

	case "contact_cloud":
		if openCloudOfMe() {
			return true, true
		}
		contactCard(m, c)
		return true, true

	case "contact_add":
		if online != nil && validID(c.ContactID) {
			name := c.Title
			if c.Contact != nil && c.Contact.Name != "" {
				name = c.Contact.Name
			}
			requestFriend(c.ContactID, name, func() { contactCard(m, c) })
			return true, true
		}
		contactCard(m, c)
		return true, true

	case "contact_add_group":
		if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct && validID(c.ContactID) {
			name := c.Title
			if c.Contact != nil && c.Contact.Name != "" {
				name = c.Contact.Name
			}
			if online != nil && online.c != nil {
				gid := groups.rows[selected].ID
				groupName := groups.rows[selected].Name
				if selected < len(people) && people[selected].name != "" {
					groupName = people[selected].name
				}
				d := newSheet("Thêm vào nhóm", nil)
				writeAction(d, "Thêm "+name+" vào nhóm", groupName, func(ctx context.Context, cli *zalo.Client) error {
					return cli.Group.Invite(ctx, zalo.GroupInviteReq{GroupID: gid, UIDs: []model.ID{c.ContactID}})
				}, func() { notice("Đã thêm " + name + " vào nhóm") })
				return true, true
			}
			notice("Đã gửi yêu cầu thêm " + name + " vào nhóm")
			return true, true
		}
		return true, false

	case "contact_qr":
		if h.data != "" {
			contactCard(m, c)
			return true, true
		}
		return true, false

	case "location":
		if c.HasLocation {
			mapsURL := locationMapsURL(c)
			if !openInlineLinkDirect(mapsURL) {
				linkDetails(m, mapsURL, nil)
			}
			return true, true
		}
		return true, false

	case "poll":
		if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
			id, _ := c.PollID.Int64()
			openPoll(selected, model.Poll{PollID: id, Question: c.Title})
			return true, true
		}
		pollCardSheet(m, c)
		return true, true

	case "poll_voters":
		pollCardSheet(m, c)
		return true, true

	case "reminder":
		if groups != nil && selected >= 0 && selected < len(groups.rows) && validID(c.TopicID) {
			t := boardTopic{ID: c.TopicID, Kind: 4, Title: c.Title, Start: c.StartMS}
			topicDetails(selected, t, false, nil)
			return true, true
		}
		confirm(c.Title, c.Description, nil)
		return true, true

	case "reminder_accept":
		return true, respondReminderCard(m, c, 1)

	case "reminder_decline":
		return true, respondReminderCard(m, c, 2)

	case "reminder_change":
		d := newSheet("Thay đổi phản hồi nhắc hẹn", nil)
		d.add("Check_24_Line", "Tham gia", c.Title, func() {
			dismissSheet()
			respondReminderCard(m, c, 1)
		})
		d.add("Close_24_Line", "Từ chối", c.Title, func() {
			dismissSheet()
			respondReminderCard(m, c, 2)
		})
		return true, true

	case "note_pin_jump":
		if c.NotePin != nil && !c.NotePin.TargetMsgID.IsEmpty() && groups != nil && selected >= 0 && selected < len(groups.rows) {
			jumpMessage(selected, groups.rows[selected].ID, c.NotePin.TargetMsgID.String(), c.NotePin.Title)
			return true, true
		}
		noteCardSheet(m, c)
		return true, true

	case "note_detail":
		noteCardSheet(m, c)
		return true, true

	case "product":
		productCardSheet(m, c)
		return true, true

	case "transfer_copy":
		if h.data != "" {
			clean := normalizeAccountNumber(h.data)
			copyText(clean)
			notice("Đã sao chép số tài khoản: " + clean)
			return true, true
		}
		transferCardSheet(m, c)
		return true, true

	case "transfer_copy_note":
		if h.data != "" {
			copyText(strings.TrimSpace(h.data))
			notice("Đã sao chép nội dung chuyển khoản")
			return true, true
		}
		return true, false

	case "transfer_detail":
		transferCardSheet(m, c)
		return true, true

	case "forward_bundle":
		forwardBundleSheet(m, c)
		return true, true

	case "call_redial":
		if c.Call != nil && !c.Call.EnableCallback {
			return true, false
		}
		if groups != nil && selected >= 0 && selected < len(groups.rows) {
			isVideo := c.Call != nil && strings.Contains(c.Call.CallType, "video")
			launchCall(selected, isVideo)
			return true, true
		}
		return true, false

	case "oa_cta":
		if c.Template != nil {
			if h.index == -1 {
				return true, dispatchOAAction(m, c, inbox.TemplateAction{
					Label:      c.Template.Title,
					ActionType: c.Template.HeaderActionType,
					ActionData: c.Template.HeaderActionData,
					URL:        c.Template.HeaderURL,
				})
			}
			if h.index >= 0 && h.index < len(c.Template.Actions) {
				return true, dispatchOAAction(m, c, c.Template.Actions[h.index])
			}
		}
		if c.Type == inbox.MsgTypeZinstant || c.Type == inbox.MsgTypeZinstantV2 {
			return true, false
		}
		if strings.TrimSpace(h.data) != "" {
			if isDangerousURL(h.data) {
				notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
				return true, false
			}
			if routeLink(h.data) {
				return true, true
			}
		}
		templateCardSheet(m, c)
		return true, true

	case "oa_child":
		if c.Template != nil && h.index >= 0 && h.index < len(c.Template.Children) {
			ch := c.Template.Children[h.index]
			return true, dispatchOAAction(m, c, inbox.TemplateAction{
				Label:      ch.Title,
				ActionType: ch.ActionType,
				ActionData: ch.ActionData,
				URL:        ch.URL,
			})
		}
		templateCardSheet(m, c)
		return true, true

	case "oa_retry":
		if previews != nil && c.Template != nil && c.Template.BannerURL != "" {
			previews.invalidate(c.Template.BannerURL)
		}
		notice("Đang thử tải lại nội dung…")
		return true, true

	case "ecard_sticker":
		if c.Template != nil && h.index >= 0 && h.index < len(c.Template.Stickers) {
			st := c.Template.Stickers[h.index]
			if !st.PackID.IsEmpty() {
				notice("Sticker bộ #" + st.PackID.String())
				return true, true
			}
		}
		templateCardSheet(m, c)
		return true, true

	case "template_detail":
		templateCardSheet(m, c)
		return true, true

	case "system_user":
		if openUserProfileByUID(model.ID(h.data), "", "") {
			return true, true
		}
		return true, false

	case "system_cta":
		kind, payload, _ := strings.Cut(h.data, "|")
		switch kind {
		case "copy_link":
			if payload != "" {
				copyText(payload)
				notice("Đã sao chép liên kết nhóm")
				return true, true
			}
		case "group_settings":
			if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
				openRightPanelScreen(rpGroupSetting)
				return true, true
			}
		case "group_add_member":
			if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
				openSocial("addMember", selected)
				return true, true
			}
		}
		return true, false

	case "e2ee_learn_more":
		confirm("Mã hóa đầu cuối", "Tin nhắn và cuộc gọi trong hội thoại này được bảo vệ bằng mã hóa đầu cuối. Chỉ bạn và người nhận mới có thể đọc nội dung.", nil)
		return true, true

	case "details":
		unknownCardSheet(m, c)
		return true, true
	}
	return false, false
}

// activateRichMessageCard handles primary-click activation for all 13 rich card
// types delegated from activateMessageCard in message_cards.go.
func activateRichMessageCard(v *cardView, m inbox.Message) (handled bool, ok bool) {
	c := v.card
	switch v.action {
	case "link":
		if isDangerousURL(c.URL) {
			notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
			return true, false
		}
		if !routeLink(c.URL) {
			linkDetails(m, c.URL, nil)
		}
		return true, true
	case "group_invite":
		openGroupPreviewModal(c.URL, nil)
		return true, true
	case "contact":
		contactCard(m, c)
		return true, true
	case "location":
		if c.HasLocation {
			mapsURL := locationMapsURL(c)
			if !openInlineLinkDirect(mapsURL) {
				linkDetails(m, mapsURL, nil)
			}
			return true, true
		}
		return true, false
	case "poll":
		if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
			id, _ := c.PollID.Int64()
			openPoll(selected, model.Poll{PollID: id, Question: v.title})
		} else {
			pollCardSheet(m, c)
		}
		return true, true
	case "reminder":
		if groups != nil && selected >= 0 && selected < len(groups.rows) && validID(c.TopicID) {
			t := boardTopic{ID: c.TopicID, Kind: 4, Title: v.title, Start: c.StartMS}
			topicDetails(selected, t, false, nil)
		} else {
			confirm(v.title, v.subtitle, nil)
		}
		return true, true
	case "note_pin_jump":
		if c.NotePin != nil && !c.NotePin.TargetMsgID.IsEmpty() && groups != nil && selected >= 0 && selected < len(groups.rows) {
			jumpMessage(selected, groups.rows[selected].ID, c.NotePin.TargetMsgID.String(), c.NotePin.Title)
		} else {
			noteCardSheet(m, c)
		}
		return true, true
	case "note_detail":
		noteCardSheet(m, c)
		return true, true
	case "product":
		productCardSheet(m, c)
		return true, true
	case "transfer_detail":
		transferCardSheet(m, c)
		return true, true
	case "forward_bundle":
		forwardBundleSheet(m, c)
		return true, true
	case "call_redial":
		if c.Call != nil && !c.Call.EnableCallback {
			return true, false
		}
		if groups != nil && selected >= 0 && selected < len(groups.rows) {
			isVideo := c.Call != nil && strings.Contains(c.Call.CallType, "video")
			launchCall(selected, isVideo)
		}
		return true, true
	case "oa_retry":
		notice("Đang thử tải lại nội dung…")
		return true, true
	case "template_detail":
		templateCardSheet(m, c)
		return true, true
	case "details":
		unknownCardSheet(m, c)
		return true, true
	}
	return false, false
}

// --- Rich Card Interactive Detail Sheets ---

func respondReminderCard(m inbox.Message, c inbox.Card, answer int) bool {
	if !validID(c.TopicID) {
		return false
	}
	label := "Tham gia"
	keyVal := "accept"
	if answer == 2 {
		label = "Từ chối"
		keyVal = "decline"
	}
	if len(reminderResponses) >= 256 {
		clear(reminderResponses)
	}
	reminderResponses[c.TopicID.String()] = keyVal
	if online != nil && groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
		r := groups.rows[selected]
		slot := selected
		groupName := r.Name
		if slot < len(people) && people[slot].name != "" {
			groupName = people[slot].name
		}
		t := boardTopic{ID: c.TopicID, Kind: 4, Title: c.Title, Start: c.StartMS}
		d := newSheet("Phản hồi nhắc hẹn", func() { topicDetails(slot, t, false, nil) })
		d.add("outline-reminder", c.Title, label, nil)
		writeAction(d, label, c.Title+"\n"+groupName, func(ctx context.Context, cli *zalo.Client) error {
			_, e := cli.Board.UpdateEventResponse(ctx, r.ID, c.TopicID.String(), answer)
			return e
		}, func() { notice("Đã gửi phản hồi: " + label) })
		return true
	}
	notice("Đã ghi nhận: " + label)
	return true
}

func contactCard(m inbox.Message, c inbox.Card) {
	name, avatar := c.Title, c.Thumbnail
	if c.Contact != nil {
		if c.Contact.Name != "" {
			name = c.Contact.Name
		}
		if c.Contact.Avatar != "" {
			avatar = c.Contact.Avatar
		}
	}
	if name == "" {
		name = "Danh thiếp"
	}
	d := newSheet("Danh thiếp", nil)
	detail := "Người dùng Zalo"
	if c.Contact != nil && c.Contact.IsOA {
		detail = "Zalo Official Account"
		if c.Contact.OAShortLink != "" {
			detail = c.Contact.OAShortLink
		}
	} else if c.Contact != nil && c.Contact.Phone != "" {
		detail = c.Contact.Phone
	} else if validID(c.ContactID) {
		detail = "UID: " + c.ContactID.String()
	}
	d.rows = append(d.rows, sheetRow{title: name, detail: detail, image: avatar, icon: "tab-contact"})
	if !validID(c.ContactID) {
		d.status = "Danh thiếp thiếu thông tin người dùng"
		return
	}
	open := func() { dismissSheet(); showConversation("u"+c.ContactID, name, 0, avatar) }
	d.add("tab-msg-act", "Nhắn tin", "", open)
	isSelf := online != nil && online.c != nil && c.ContactID == online.c.SelfID()
	isOA := c.Contact != nil && c.Contact.IsOA
	isCloud := isCloudUID(c.ContactID)
	if isCloud {
		d.add("Cloud_24_Line", "Truyền File", "Mở Cloud của tôi", func() { dismissSheet(); openCloudOfMe() })
	} else if !isSelf && !isOA {
		if isContactCardFriend(c.ContactID) {
			d.add("outline-call", "Gọi điện", "Gọi thoại Zalo", func() { dismissSheet(); redialFromCallCard("u"+c.ContactID, false) })
		} else {
			d.add("AddUser_24_Line", "Kết bạn", "Gửi lời mời kết bạn", func() {
				if online != nil {
					requestFriend(c.ContactID, name, func() { contactCard(m, c) })
				} else {
					notice("Cần kết nối tài khoản để gửi lời mời kết bạn")
				}
			})
		}
	}
	if c.Contact != nil && c.Contact.QRCodeURL != "" {
		d.add("qr_code_20", "Mã QR danh thiếp", c.Contact.QRCodeURL, func() {
			copyText(c.Contact.QRCodeURL)
			notice("Đã sao chép liên kết QR")
		})
	}
	d.add("outline-copy", "Sao chép UID", c.ContactID.String(), func() { copyText(c.ContactID.String()) })
	if online == nil || online.c == nil || isSelf {
		return
	}
	d.async(false, func(ctx context.Context, client *zalo.Client) (func(), error) {
		raw, err := client.Profile.GetMiniProfiles(ctx, []model.ID{c.ContactID})
		p, ok := memberProfiles(raw, []model.ID{c.ContactID})[c.ContactID]
		return func() {
			if !ok {
				d.status = "Chưa tải được thông tin mới nhất"
				return
			}
			if p.name != "" {
				name = p.name
				d.rows[0].title = p.name
			}
			if p.avatar != "" {
				avatar = p.avatar
				d.rows[0].image = p.avatar
			}
		}, err
	})
}

func pollCardSheet(m inbox.Message, c inbox.Card) {
	d := newSheet("Bình chọn", nil)
	pc := c.Poll
	if pc == nil {
		d.add("outline-poll", c.Title, "Thiếu dữ liệu bình chọn", nil)
		return
	}
	summary := fmt.Sprintf("%d lượt bình chọn", pc.TotalVotes)
	if pc.Closed || (pc.ExpiredAt > 0 && pc.ExpiredAt <= time.Now().UnixMilli()) {
		summary += " · Bình chọn đã đóng"
	} else if pc.Locked {
		summary += " · Không thể thay đổi bình chọn"
	}
	d.add("outline-poll", pc.Question, summary, nil)
	for _, opt := range pc.Options {
		o := opt
		ic := "Check_24_Line"
		if o.Voted {
			ic = "ic_checkbox_circle_selected"
		}
		detail := fmt.Sprintf("%d lượt chọn", o.Votes)
		if !pc.Anonymous && len(o.Voters) > 0 {
			var names []string
			for _, vid := range o.Voters {
				vn, _, _ := resolveRichUserDisplay(vid, vid.String())
				if vn != "" {
					names = append(names, vn)
				}
			}
			if len(names) > 0 {
				detail += " · " + strings.Join(names, ", ")
			}
		}
		d.add(ic, o.Content, detail, func() {
			if !pc.Closed && groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
				id, _ := c.PollID.Int64()
				dismissSheet()
				openPoll(selected, model.Poll{PollID: id, Question: pc.Question})
			}
		})
	}
}

func noteCardSheet(m inbox.Message, c inbox.Card) {
	if groups != nil && selected >= 0 && selected < len(groups.rows) && validID(c.TopicID) {
		kind := 0
		if c.NotePin != nil && c.NotePin.Kind == "pin" {
			kind = 2
		}
		t := boardTopic{ID: c.TopicID, Kind: kind, Title: c.Title}
		if c.NotePin != nil {
			t.Sender = c.NotePin.CreatorName
			t.Message = c.NotePin.TargetMsgID.String()
		}
		topicDetails(selected, t, kind == 2, nil)
		return
	}
	d := newSheet("Ghi chú", nil)
	detail := ""
	if c.NotePin != nil && c.NotePin.CreatorName != "" {
		detail = "Tạo bởi " + c.NotePin.CreatorName
	}
	d.add("outline-noted", c.Title, detail, nil)
	if c.Title != "" {
		d.add("outline-copy", "Sao chép nội dung", "", func() {
			copyText(c.Title)
			notice("Đã sao chép ghi chú")
		})
	}
	if groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
		d.add("outline-pin", "Mở bảng tin nhóm", "", func() {
			dismissSheet()
			openRightPanelScreen(rpBoard)
		})
	}
}

func productCardSheet(m inbox.Message, c inbox.Card) {
	fb := c.Product
	if fb == nil {
		var photos []string
		if mediaURL(c.Thumbnail) {
			photos = []string{c.Thumbnail}
		}
		fb = &inbox.ProductCard{
			CatalogID:   c.CatalogID,
			ProductID:   c.ProductID,
			Title:       c.Title,
			Description: c.Description,
			Photos:      photos,
			URL:         c.URL,
		}
	}
	openProductCardFromChat(c.CatalogID.String(), c.ProductID.String(), fb)
}

func transferCardSheet(m inbox.Message, c inbox.Card) {
	// Consolidated read-only & copy-only Bank Transfer detail modal (with bank logo,
	// 1-click Copy Account & scannable VietQR preview). NEVER initiates transfers!
	if c.Transfer == nil {
		notice("Thiếu dữ liệu tài khoản nhận tiền")
		return
	}
	openTransferCardDetailModal(*c.Transfer)
}

func forwardItemToSynthMessage(parent inbox.Message, item inbox.ForwardItem, idx int) inbox.Message {
	rawObj := map[string]any{
		"title":       item.Text,
		"description": item.Text,
		"href":        item.URL,
		"thumb":       item.Thumbnail,
	}
	if item.Type == model.MsgTypeFile {
		rawObj["fileName"] = item.Text
	}
	raw, _ := json.Marshal(rawObj)
	ex := (inbox.Extra{Version: 1, Type: item.Type, Payload: raw, URL: item.URL}).Encode()
	return inbox.Message{
		ID:       fmt.Sprintf("%s#fwd%d", parent.ID, idx),
		ClientID: parent.ClientID,
		UID:      item.AuthorID.String(),
		Sender:   item.AuthorName,
		At:       item.TimestampMS,
		Thumb:    item.Thumbnail,
		Text:     item.Text,
		Extra:    ex,
	}
}

func forwardBundleSheet(m inbox.Message, c inbox.Card) {
	title := "Tin nhắn chuyển tiếp"
	if c.Forward != nil && c.Forward.Title != "" {
		title = c.Forward.Title
	}
	d := newSheet(title, nil)
	d.hint, d.search = "Tìm trong gói tin nhắn", true
	items := forwardItemsForCard(c) // FW-01: unified c.Forward.Items + c.Items fallback!
	if c.Forward != nil && c.Forward.SourceName != "" {
		cnt := max(c.Forward.Count, len(items))
		d.add("outline-multi-message", "Nguồn: "+c.Forward.SourceName, fmt.Sprintf("%d tin nhắn", cnt), nil)
	}
	if len(items) > 0 {
		for idx, it := range items {
			item := it
			itemIdx := idx
			who := item.AuthorName
			if who == "" {
				who = "Thành viên"
			}
			if item.TimestampMS > 0 {
				who += " · " + time.UnixMilli(item.TimestampMS).Format("15:04 02/01")
			}
			body := item.Text
			if body == "" {
				body = "[" + cardTypeLabel(inbox.Card{Type: item.Type}) + "]"
			}
			rowIcon := "tab-msg-act"
			switch item.Type {
			case model.MsgTypePhoto, model.MsgTypeGIF:
				rowIcon = "Photo_24_Line"
			case model.MsgTypeVideo:
				rowIcon = "Video_24_Line"
			case model.MsgTypeVoice:
				rowIcon = "Play_24_Filled"
			case model.MsgTypeFile:
				rowIcon = "File_24_Line"
			case model.MsgTypeLocation:
				rowIcon = "icon-outline-location"
			case model.MsgTypeContact:
				rowIcon = "tab-contact"
			}
			d.rows = append(d.rows, sheetRow{
				title:  body,
				detail: who,
				image:  item.Thumbnail,
				icon:   rowIcon,
				pick: func() {
					// FW-03: Open real viewers/handlers for forwarded photos, videos, files, links, contacts!
					synth := forwardItemToSynthMessage(m, item, itemIdx)
					back := func() { forwardBundleSheet(m, c) }
					switch item.Type {
					case model.MsgTypePhoto, model.MsgTypeGIF:
						if mediaURL(item.URL) || mediaURL(item.Thumbnail) {
							openPhoto(synth)
							return
						}
					case model.MsgTypeVideo, model.MsgTypeVoice:
						if mediaURL(item.URL) {
							openClip(synth, item.URL, nil, back)
							return
						}
					case model.MsgTypeFile:
						if mediaURL(item.URL) {
							attachmentMenu(synth)
							return
						}
					case model.MsgTypeContact:
						if !item.AuthorID.IsEmpty() {
							contactCard(synth, inbox.Card{Type: model.MsgTypeContact, ContactID: item.AuthorID, Title: item.Text, Thumbnail: item.Thumbnail})
							return
						}
					}
					if strings.TrimSpace(item.URL) != "" {
						if isDangerousURL(item.URL) {
							notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
							return
						}
						if !routeLink(item.URL) {
							if _, ok := parseWebAddress(item.URL); ok {
								linkDetails(m, item.URL, back)
							}
						}
						return
					}
					confirm(who, body, nil)
				},
			})
		}
		return
	}
	d.status = "Gói chuyển tiếp chưa có mục xem trước"
}

func templateCardSheet(m inbox.Message, c inbox.Card) {
	tc := c.Template
	title := "Thẻ tương tác"
	if tc != nil && tc.Title != "" {
		title = tc.Title
	}
	d := newSheet(title, nil)
	if tc == nil {
		d.add("Warning_Circle_24_Line", "Tải nội dung không thành công", "Loại: "+string(c.Type), nil)
		return
	}
	if tc.Subtitle != "" {
		d.add("outline-info", tc.Title, tc.Subtitle, func() { confirm(title, tc.Subtitle, nil) })
	}
	for _, ch := range tc.Children {
		child := ch
		d.rows = append(d.rows, sheetRow{
			title:  child.Title,
			detail: child.Subtitle,
			image:  child.ThumbURL,
			icon:   "outline-info",
			pick: func() {
				dispatchOAAction(m, c, inbox.TemplateAction{
					Label:      child.Title,
					ActionType: child.ActionType,
					ActionData: child.ActionData,
					URL:        child.URL,
				})
			},
		})
	}
	for _, row := range parseTemplateRows(tc.Data) {
		d.add("outline-text-file", row.label, row.value, nil)
	}
	for _, act := range tc.Actions {
		a := act
		lbl := a.Label
		if lbl == "" {
			lbl = a.ActionType
		}
		if lbl == "" {
			lbl = "Hành động"
		}
		if strings.TrimSpace(a.URL) != "" && strings.TrimSpace(a.ActionType) == "" {
			d.add("icon-outline-link", lbl, a.URL, func() {
				if isDangerousURL(a.URL) {
					notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
					return
				}
				if !routeLink(a.URL) {
					if _, ok := parseWebAddress(a.URL); ok {
						linkDetails(m, a.URL, func() { templateCardSheet(m, c) })
					}
				}
			})
		} else {
			d.add("outline-info", lbl, a.ActionType, func() { dispatchOAAction(m, c, a) })
		}
	}
	if len(tc.Data) > 0 && c.Type != inbox.MsgTypeZinstant && c.Type != inbox.MsgTypeZinstantV2 {
		raw := boundedRawSnippet(tc.Data, rawFallbackSheetMax)
		d.add("outline-copy", "Xem dữ liệu mẫu (giới hạn)", fmt.Sprintf("%d byte", len(tc.Data)), func() { confirm("Dữ liệu thẻ", raw, nil) })
	}
}

func unknownCardSheet(m inbox.Message, c inbox.Card) {
	d := newSheet("Thông tin thẻ tin nhắn", nil)
	d.add("outline-info", "Loại tin nhắn", string(c.Type), nil)
	if c.Title != "" {
		d.add("outline-text-file", "Tiêu đề", c.Title, nil)
	}
	if c.Description != "" {
		d.add("outline-text-file", "Mô tả", c.Description, func() { confirm(c.Title, c.Description, nil) })
	}
	if c.PayloadOmitted {
		d.add("Warning_24_Line", "Dữ liệu vượt giới hạn", "Dữ liệu thẻ vượt giới hạn lưu trên máy", nil)
	} else if len(c.RawPayload) > 0 {
		bounded := boundedRawSnippet(c.RawPayload, rawFallbackSheetMax)
		d.add("outline-copy", "Dữ liệu gốc (đã giới hạn)", boundedRawSnippet(c.RawPayload, 80), func() { confirm("Dữ liệu gốc", bounded, nil) })
	}
}
