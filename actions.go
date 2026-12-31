package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"unsafe"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// friendlyErrorVN converts any Go, HTTP, JSON, SQLite, or API error into a
// clean user-facing Vietnamese message. Raw English error strings, status
// codes, URLs, and internal error details are never exposed to the UI.
func friendlyErrorVN(err error, fallback string) string {
	fb := strings.TrimSpace(fallback)
	if fb == "" {
		fb = "Đã xảy ra lỗi. Vui lòng thử lại."
	}
	if err == nil {
		return fb
	}
	if errors.Is(err, context.Canceled) {
		return "Thao tác đã bị hủy."
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Kết nối quá thời gian chờ. Vui lòng thử lại."
	}
	if errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated) {
		return "Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại."
	}
	if errors.Is(err, zalo.ErrUnsupportedOperation) {
		return "Tính năng này chưa được hỗ trợ cho tài khoản hiện tại."
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		if msg := strings.TrimSpace(apiErr.Message); msg != "" && isSafeVietnameseUserMessage(msg) {
			return msg
		}
		return fb
	}
	raw := strings.TrimSpace(err.Error())
	if raw == "" {
		return fb
	}
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "timeout") || strings.Contains(low, "timed out"):
		return "Kết nối quá thời gian chờ. Vui lòng thử lại."
	case strings.Contains(low, "connection refused") || strings.Contains(low, "no such host") ||
		strings.Contains(low, "network is unreachable") || strings.Contains(low, "dial tcp") ||
		strings.Contains(low, "reset by peer") || strings.Contains(low, "broken pipe") ||
		strings.Contains(low, "tls:") || strings.Contains(low, "x509:") || low == "eof" || strings.Contains(low, "unexpected eof"):
		return "Không thể kết nối máy chủ. Kiểm tra lại mạng và thử lại."
	case strings.Contains(low, "401") || strings.Contains(low, "403") || strings.Contains(low, "unauthorized") ||
		strings.Contains(low, "session expired") || strings.Contains(low, "not authenticated"):
		return "Phiên đăng nhập đã hết hạn hoặc không có quyền thực hiện."
	case strings.Contains(low, "429") || strings.Contains(low, "rate limit") || strings.Contains(low, "too many requests"):
		return "Thao tác quá nhanh. Vui lòng thử lại sau ít phút."
	case strings.Contains(low, "sqlite") || strings.Contains(low, "sql:") || strings.Contains(low, "database is locked") ||
		strings.Contains(low, "no such table") || strings.Contains(low, "disk i/o"):
		return "Không thể đọc hoặc lưu dữ liệu trên máy. Vui lòng thử lại."
	}
	if isSafeVietnameseUserMessage(raw) {
		return raw
	}
	return fb
}

func isSafeVietnameseUserMessage(msg string) bool {
	if msg == "" || len(msg) > 220 {
		return false
	}
	hasNonASCII := false
	for _, r := range msg {
		if r == '\n' || r == '\r' || r == '\t' {
			return false
		}
		if r > 127 {
			hasNonASCII = true
		}
	}
	if !hasNonASCII {
		return false
	}
	low := strings.ToLower(msg)
	for _, bad := range []string{
		"http://", "https://", "status ", "status=", "code=", "error_code", "api error",
		"json", "sqlite", "sql:", "unmarshal", "marshal", "eof", "tcp", "dial ", "panic",
		"runtime error", "nil pointer", "stack", "0x", "post \"", "get \"", "err=", "err:",
		"exit status", "syscall", "errno", "http ",
	} {
		if strings.Contains(low, bad) {
			return false
		}
	}
	return true
}

func activeScreenshotHotkeyLabel(withZalo bool) string {
	var raw string
	if withZalo {
		raw = strings.TrimSpace(settingsUI.prefs.HotkeyScreenshotWithWin)
		if raw == "" {
			raw = "Ctrl + Alt + S"
		}
	} else {
		raw = strings.TrimSpace(settingsUI.prefs.HotkeyScreenshotNoWin)
		if raw == "" {
			raw = "Ctrl + Alt + A"
		}
	}
	parts := strings.Split(raw, "+")
	cleaned := make([]string, 0, len(parts))
	for _, pt := range parts {
		if t := strings.TrimSpace(pt); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	if len(cleaned) == 0 {
		return raw
	}
	return strings.Join(cleaned, "+")
}

func unmuteConversationNow(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	row := groups.rows[i]
	if local != nil {
		if err := local.setMute(i, 0); err != nil {
			notice("Không lưu được cài đặt thông báo")
			return
		}
		local.reload()
		notice("Đã bật thông báo")
		return
	}
	if online != nil {
		online.startMute(row.ID, row.Direct, 0)
		notice("Đã bật thông báo")
		return
	}
	groups.rows[i].Muted = false
	notice("Đã bật thông báo")
}

func toggleBlockOAAction(slot int, oaUID model.ID, name string, wantBlock bool) {
	uid := socialStripUserID(oaUID)
	if uid == "" {
		return
	}
	if strings.TrimSpace(name) == "" {
		name = "Official Account"
	}
	title, body := "Chặn tin nhắn từ OA", "Bạn sẽ không nhận tin nhắn từ "+name+" nữa."
	if !wantBlock {
		title, body = "Bỏ chặn OA", "Cho phép "+name+" gửi tin nhắn trở lại?"
	}
	confirm(title, body, func() {
		applyLocal := func() {
			setPeerBlockedMeta(uid, wantBlock)
			if groups != nil && groups.store != nil {
				groups.store.SetBlocked("u"+uid, wantBlock)
			}
			if groups != nil && slot >= 0 && slot < len(groups.rows) && socialStripUserID(groups.rows[slot].ID) == uid {
				groups.rows[slot].Blocked = wantBlock
			}
		}
		if local != nil || online == nil || online.c == nil || online.c.Profile == nil {
			applyLocal()
			if wantBlock {
				notice("Đã chặn tin nhắn từ Official Account")
			} else {
				notice("Đã bỏ chặn Official Account")
			}
			return
		}
		c := online.c
		baseCtx := online.ctx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		go func() {
			ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
			defer cancel()
			var err error
			if wantBlock {
				err = c.Profile.BlockOA(ctx, uid)
			} else {
				err = c.Profile.UnblockOA(ctx, uid)
			}
			if err != nil {
				notice(friendlyErrorVN(err, "Không thể cập nhật trạng thái chặn Official Account"))
				wakeUI()
				return
			}
			applyLocal()
			if wantBlock {
				notice("Đã chặn tin nhắn từ Official Account")
			} else {
				notice("Đã bỏ chặn Official Account")
			}
			wakeUI()
		}()
	})
}

type menuEntry struct {
	icon, label string
	action      func()
}

type menuItemKind uint8

const (
	menuItemNormal menuItemKind = iota
	menuItemSubtitle
	menuItemMulti
	menuItemRadio
)

type menuItemStyle struct {
	sepBefore          bool
	danger             bool
	disabled           bool
	hasSubmenu         bool
	checked            bool
	checkedLeft        bool
	trailingEmptySpace bool
	large              bool
	kind               menuItemKind
	dockTop            bool
	dockBot            bool
	keepOpen           bool
	iconColor          uint32
	subItems           []styledMenuEntry
	buildSub           func() []styledMenuEntry
}

type styledMenuEntry struct {
	entry menuEntry
	style menuItemStyle
}

type menuBuilder struct {
	items      []styledMenuEntry
	pendingSep bool
}

func (b *menuBuilder) sep() {
	if len(b.items) > 0 {
		b.pendingSep = true
	}
}
func (b *menuBuilder) push(icon, label string, action func(), style menuItemStyle) {
	if b.pendingSep && len(b.items) > 0 && !style.dockTop && !style.dockBot {
		style.sepBefore = true
		b.pendingSep = false
	} else if style.dockTop || style.dockBot {
		b.pendingSep = false
	}
	b.items = append(b.items, styledMenuEntry{
		entry: menuEntry{icon: icon, label: label, action: action},
		style: style,
	})
}
func (b *menuBuilder) add(icon, label string, action func()) {
	b.push(icon, label, action, menuItemStyle{})
}
func (b *menuBuilder) addSubmenu(icon, label string, action func()) {
	b.push(icon, label, action, menuItemStyle{hasSubmenu: true})
}
func (b *menuBuilder) addSubmenuItems(icon, label string, sub []styledMenuEntry) {
	b.push(icon, label, nil, menuItemStyle{hasSubmenu: true, subItems: sub})
}
func (b *menuBuilder) addSubmenuLazy(icon, label string, fallback func(), build func() []styledMenuEntry) {
	b.push(icon, label, fallback, menuItemStyle{hasSubmenu: true, buildSub: build})
}
func (b *menuBuilder) addDanger(icon, label string, action func()) {
	b.push(icon, label, action, menuItemStyle{danger: true})
}
func (b *menuBuilder) addDisabled(icon, label string, action func()) {
	b.push(icon, label, action, menuItemStyle{disabled: true})
}
func (b *menuBuilder) addSubtitle(label string) {
	b.push("", label, nil, menuItemStyle{kind: menuItemSubtitle, disabled: true})
}
func (b *menuBuilder) addMulti(icon, label string, iconColor uint32, checked, keepOpen bool, action func()) {
	b.push(icon, label, action, menuItemStyle{
		kind:      menuItemMulti,
		iconColor: iconColor,
		checked:   checked,
		keepOpen:  keepOpen,
	})
}
func (b *menuBuilder) addRadio(label string, checked, keepOpen bool, action func()) {
	b.push("", label, action, menuItemStyle{
		kind:     menuItemRadio,
		checked:  checked,
		keepOpen: keepOpen,
	})
}
func (b *menuBuilder) addDockTop(icon, label string, style menuItemStyle, action func()) {
	style.dockTop = true
	b.push(icon, label, action, style)
}
func (b *menuBuilder) addDockBot(icon, label string, style menuItemStyle, action func()) {
	style.dockBot = true
	b.push(icon, label, action, style)
}

type threadRole uint8

const (
	roleUnknown threadRole = iota
	roleMember
	roleDeputy
	roleLeader
)

type threadPolicy struct {
	Role         threadRole
	CreatorID    model.ID
	AdminIDs     []model.ID
	Setting      model.GroupSetting
	BlockSharing bool
	AutoDeleteMS int64
	KnownPrivacy bool
	KnownGroup   bool
	IsCommunity  bool
	Visibility   int
	groupVersion string
}

var (
	policyMu       sync.RWMutex
	threadPolicies = map[model.ID]threadPolicy{}
)

const recallMaxAgeMS int64 = 24 * 60 * 60 * 1000

func resetThreadPolicies() {
	policyMu.Lock()
	threadPolicies = map[model.ID]threadPolicy{}
	policyMu.Unlock()
}

func setThreadPolicy(id model.ID, p threadPolicy) {
	if id == "" {
		return
	}
	p.AdminIDs = slices.Clone(p.AdminIDs)
	policyMu.Lock()
	threadPolicies[id] = p
	policyMu.Unlock()
}

func setGroupRolePolicy(g *model.GroupInfo, self model.ID) {
	if p, ok := groupPolicyFromInfo(g, self); ok {
		applyGroupPolicy(normalizeGroupID(g.GroupID), p)
	}
}

func setBlockSharingPolicy(id model.ID, blocked bool) {
	if id == "" {
		return
	}
	policyMu.Lock()
	p := threadPolicies[id]
	p.BlockSharing = blocked
	p.KnownPrivacy = true
	threadPolicies[id] = p
	policyMu.Unlock()
}

func setAutoDeletePolicy(id model.ID, ttlMS int64) {
	if id == "" {
		return
	}
	policyMu.Lock()
	p := threadPolicies[id]
	p.AutoDeleteMS = max(0, ttlMS)
	p.KnownPrivacy = true
	threadPolicies[id] = p
	policyMu.Unlock()
}

func setCommunityPolicy(id model.ID, isComm bool) {
	if id == "" {
		return
	}
	id = model.ID(id.StripGroupPrefix())
	policyMu.Lock()
	p := threadPolicies[id]
	p.IsCommunity = isComm
	p.KnownGroup = true
	threadPolicies[id] = p
	policyMu.Unlock()
}

func isCommunityThread(id model.ID) bool {
	if id == "" || strings.HasPrefix(id.String(), "u") {
		return false
	}
	gid := model.ID(id.StripGroupPrefix())
	if policyForThread(gid).IsCommunity {
		return true
	}
	return false
}

func applyPrivacySnapshots(id model.ID, isGroup bool, ttlRaw, shareRaw json.RawMessage) {
	if id == "" {
		return
	}
	rawID := model.ID(id.StripGroupPrefix())
	if !isGroup {
		rawID = model.ID(strings.TrimPrefix(id.String(), "u"))
	}
	if v, ok := privacySetting(ttlRaw, rawID, isGroup, "ttl"); ok {
		setAutoDeletePolicy(id, v)
	}
	if v, ok := privacySetting(shareRaw, rawID, isGroup, "isEnabled"); ok {
		setBlockSharingPolicy(id, v != 0)
	}
}

func policyForThread(id model.ID) threadPolicy {
	if id == "" {
		return threadPolicy{}
	}
	policyMu.RLock()
	p, ok := threadPolicies[id]
	policyMu.RUnlock()
	if ok {
		p.AdminIDs = slices.Clone(p.AdminIDs)
	}
	if local != nil {
		if !p.KnownGroup {
			if raw := local.pref("settings/" + id.String()); raw != "" {
				var s model.GroupSetting
				if json.Unmarshal([]byte(raw), &s) == nil {
					p.Setting = s
					p.KnownGroup = true
				}
			}
			if role := local.pref("role/" + id.String()); role != "" {
				p.KnownGroup = true
				switch role {
				case "leader":
					p.Role = roleLeader
				case "deputy":
					p.Role = roleDeputy
				case "member":
					p.Role = roleMember
				}
			} else if p.KnownGroup && p.Role == roleUnknown {
				p.Role = roleLeader
			}
		}
		if !p.KnownPrivacy {
			if bs := local.pref("block_sharing/" + id.String()); bs != "" {
				p.BlockSharing = bs == "true" || bs == "1"
				p.KnownPrivacy = true
			}
			if ad := local.pref("auto_delete/" + id.String()); ad != "" {
				if n, err := strconv.ParseInt(ad, 10, 64); err == nil && n >= 0 {
					p.AutoDeleteMS = n
					p.KnownPrivacy = true
				}
			}
		}
	}
	return p
}

func blockSharingActive(id model.ID) bool {
	return policyForThread(id).BlockSharing
}

func isCloudThread(id model.ID) bool {
	return online != nil && isCloudOfMeThread(online.c, id)
}

func isAdminRole(role threadRole) bool {
	return role == roleLeader || role == roleDeputy
}

func isDangerIcon(icon string) bool {
	switch icon {
	case "outline-trash", "Trash_24_Line", "outline-recall", "Recall_24_Line", "Exit_24_Line":
		return true
	}
	return false
}

type menuLevel struct {
	items       []menuEntry
	meta        []menuItemStyle
	x, y, w     int
	fixedH      int
	fixedForH   int
	start       int
	active      int
	parentIdx   int
	openedSubAt int
}

var menuItems []menuEntry
var menuMeta []menuItemStyle
var menuX, menuY, activeItem, menuStart int
var menuBoxW = menuW
var menuFixedH, menuFixedForH int
var menuOpenSubIdx = -1
var menuSubStack []*menuLevel
var menuKindTag string

const (
	menuMinW         = pcMenuMinW    // 140
	menuSubMinW      = pcMenuSubMinW // 184
	menuMaxW         = pcMenuMaxW    // 270
	menuW            = 248
	menuH            = pcMenuItemH // 36
	menuRowGap       = 4           // 36 + 4 = 40px vertical pitch
	menuPitch        = menuH + menuRowGap
	menuSepH         = 9 // 4px + 1px divider + 4px
	menuPadX         = 6
	menuPadY         = 6
	menuSubGap       = 4
	menuMaxSubLevels = 2 // level 0 -> level 1 -> level 2 (e.g. Dữ liệu -> Khác)
)

func menuItemNonInteractive(st menuItemStyle) bool {
	return st.disabled || st.kind == menuItemSubtitle
}

func menuItemHasCascade(st menuItemStyle) bool {
	return st.hasSubmenu && (len(st.subItems) > 0 || st.buildSub != nil)
}

func menuItemHeight(st menuItemStyle) int {
	switch {
	case st.kind == menuItemSubtitle:
		return pcMenuItemSubH
	case st.large:
		return pcMenuItemLgH
	default:
		return menuH
	}
}

func menuLevelStyle(items []menuEntry, meta []menuItemStyle, i int) menuItemStyle {
	if i >= 0 && i < len(meta) {
		return meta[i]
	}
	return menuItemStyle{}
}

func rootMenuLevel() *menuLevel {
	return &menuLevel{
		items:       menuItems,
		meta:        menuMeta,
		x:           menuX,
		y:           menuY,
		w:           currentMenuW(),
		fixedH:      menuFixedH,
		fixedForH:   menuFixedForH,
		start:       menuStart,
		active:      activeItem,
		parentIdx:   -1,
		openedSubAt: menuOpenSubIdx,
	}
}

func commitRootMenuLevel(lv *menuLevel) {
	if lv == nil {
		return
	}
	menuItems = lv.items
	menuMeta = lv.meta
	menuX = lv.x
	menuY = lv.y
	if lv.w >= menuMinW {
		menuBoxW = lv.w
	}
	menuFixedH = lv.fixedH
	menuFixedForH = lv.fixedForH
	menuStart = lv.start
	activeItem = lv.active
	menuOpenSubIdx = lv.openedSubAt
}

func menuLevelAt(depth int) *menuLevel {
	if depth <= 0 {
		return rootMenuLevel()
	}
	if depth-1 < len(menuSubStack) {
		return menuSubStack[depth-1]
	}
	return nil
}

func menuCommitDepth(depth int, lv *menuLevel) {
	if depth <= 0 {
		commitRootMenuLevel(lv)
	}
}

func menuLabelWidth(s string) int {
	if s == "" {
		return 0
	}
	if fonts[0] != nil {
		return width(s, pcFontBody, 0)
	}
	return len([]rune(s)) * 8
}

type menuVisualMetrics struct {
	hasIcon      bool
	hasLeadCtrl  bool
	hasTrailIcon bool
	hasSubmenu   bool
}

// levelVisualMetrics scans ALL items in the level (never just the visible slice)
// so scrolling a mixed-icon menu never shifts label textX horizontally.
func levelVisualMetrics(items []menuEntry, meta []menuItemStyle) menuVisualMetrics {
	var vm menuVisualMetrics
	for i, it := range items {
		st := menuLevelStyle(items, meta, i)
		if st.kind == menuItemSubtitle {
			continue
		}
		if it.icon != "" {
			vm.hasIcon = true
		}
		if st.kind == menuItemMulti || st.kind == menuItemRadio || (st.checked && st.checkedLeft) {
			vm.hasLeadCtrl = true
		}
		if st.hasSubmenu {
			vm.hasSubmenu = true
			vm.hasTrailIcon = true
		}
		if (st.checked && !st.checkedLeft) || st.trailingEmptySpace {
			vm.hasTrailIcon = true
		}
	}
	return vm
}

func computeMenuWidthFor(items []menuEntry, meta []menuItemStyle, isChooser bool) int {
	if len(items) == 0 {
		return menuW
	}
	if isChooser {
		limit := menuMaxW
		if W > 0 && W-12 < limit {
			limit = max(menuMinW, W-12)
		}
		return min(limit, max(menuW, min(menuMaxW, limit)))
	}
	vm := levelVisualMetrics(items, meta)
	minW := menuMinW
	if vm.hasSubmenu {
		minW = max(minW, menuSubMinW)
	}
	best := minW
	for i, it := range items {
		st := menuLevelStyle(items, meta, i)
		if st.kind == menuItemSubtitle {
			rowW := 32 + menuLabelWidth(it.label)
			if rowW > best {
				best = rowW
			}
			continue
		}
		rowW := 32 + menuLabelWidth(it.label)
		if vm.hasLeadCtrl {
			rowW += 24
		}
		if vm.hasIcon || it.icon != "" {
			rowW += pcMenuIconSz + pcMenuIconGap // 20px icon + 12px gap
		}
		if vm.hasTrailIcon {
			rowW += 44 // upstream 24px margin-left + 20px trailing icon
		}
		if rowW > best {
			best = rowW
		}
	}
	limit := menuMaxW
	if W > 0 && W-12 < limit {
		limit = max(menuMinW, W-12)
	}
	return max(minW, min(limit, best))
}

func computeMenuWidth() int {
	return computeMenuWidthFor(menuItems, menuMeta, chooser != nil)
}

func currentMenuW() int {
	if menuBoxW < menuMinW {
		return menuW
	}
	return menuBoxW
}

// currentMenuWidth exposes the active root menu width (cross-wave contract for 6B-1).
func currentMenuWidth() int {
	return currentMenuW()
}

type menuSections struct {
	top    []int
	scroll []int
	bot    []int
}

func splitMenuSections(items []menuEntry, meta []menuItemStyle) menuSections {
	var s menuSections
	for i := range items {
		st := menuLevelStyle(items, meta, i)
		switch {
		case st.dockTop:
			s.top = append(s.top, i)
		case st.dockBot:
			s.bot = append(s.bot, i)
		default:
			s.scroll = append(s.scroll, i)
		}
	}
	return s
}

func menuSectionGap(items []menuEntry, meta []menuItemStyle, idx int, isFirst bool) int {
	if isFirst {
		return 0
	}
	if menuLevelStyle(items, meta, idx).sepBefore {
		return menuSepH
	}
	return menuRowGap
}

func menuSliceHeight(items []menuEntry, meta []menuItemStyle, indices []int) int {
	if len(indices) == 0 {
		return 0
	}
	total := 0
	for k, idx := range indices {
		total += menuSectionGap(items, meta, idx, k == 0)
		total += menuItemHeight(menuLevelStyle(items, meta, idx))
	}
	return total
}

func menuAvailH() int { return max(menuH, H-titleH-24) }
func menuCapacity() int {
	return max(1, (menuAvailH()+menuRowGap)/menuPitch)
}

func levelScrollAvailH(lv *menuLevel) int {
	sec := splitMenuSections(lv.items, lv.meta)
	avail := menuAvailH()
	if len(sec.top) > 0 {
		avail -= menuSliceHeight(lv.items, lv.meta, sec.top) + menuSepH
	}
	if len(sec.bot) > 0 {
		avail -= menuSliceHeight(lv.items, lv.meta, sec.bot) + menuSepH
	}
	return max(menuH, avail)
}

func levelNaturalHeight(lv *menuLevel) int {
	if lv == nil || len(lv.items) == 0 {
		return 0
	}
	sec := splitMenuSections(lv.items, lv.meta)
	h := menuPadY * 2
	hasPrev := false
	if len(sec.top) > 0 {
		h += menuSliceHeight(lv.items, lv.meta, sec.top)
		hasPrev = true
	}
	if len(sec.scroll) > 0 {
		if hasPrev {
			h += menuSepH
		}
		h += menuSliceHeight(lv.items, lv.meta, sec.scroll)
		hasPrev = true
	}
	if len(sec.bot) > 0 {
		if hasPrev {
			h += menuSepH
		}
		h += menuSliceHeight(lv.items, lv.meta, sec.bot)
	}
	return h
}

func levelVisibleScrollFrom(lv *menuLevel, start int) int {
	if lv == nil {
		return 0
	}
	sec := splitMenuSections(lv.items, lv.meta)
	if len(sec.scroll) == 0 || start < 0 || start >= len(sec.scroll) {
		return 0
	}
	avail := levelScrollAvailH(lv)
	used := 0
	count := 0
	for k := start; k < len(sec.scroll); k++ {
		idx := sec.scroll[k]
		step := menuItemHeight(menuLevelStyle(lv.items, lv.meta, idx))
		if count > 0 {
			step += menuSectionGap(lv.items, lv.meta, idx, false)
		}
		if count > 0 && used+step > avail {
			break
		}
		used += step
		count++
	}
	return max(1, count)
}

func levelMaxStart(lv *menuLevel) int {
	if lv == nil {
		return 0
	}
	sec := splitMenuSections(lv.items, lv.meta)
	n := len(sec.scroll)
	if n == 0 {
		return 0
	}
	avail := levelScrollAvailH(lv)
	used := 0
	start := n
	for k := n - 1; k >= 0; k-- {
		idx := sec.scroll[k]
		step := menuItemHeight(menuLevelStyle(lv.items, lv.meta, idx))
		if start < n {
			nextIdx := sec.scroll[k+1]
			step += menuSectionGap(lv.items, lv.meta, nextIdx, false)
		}
		if start < n && used+step > avail {
			break
		}
		used += step
		start = k
	}
	return max(0, start)
}

// levelBoxHeight returns a stable outer height for the menu box. When the level
// is scrollable, it stays locked to maxBoxH across all scroll offsets so scrolling
// past a separator never jitters box height or shifts menuY (P-02).
func levelBoxHeight(lv *menuLevel) int {
	if lv == nil || len(lv.items) == 0 {
		return 0
	}
	nat := levelNaturalHeight(lv)
	maxBoxH := menuAvailH() + menuPadY*2
	if nat <= maxBoxH {
		lv.fixedH = nat
		lv.fixedForH = H
		return nat
	}
	if lv.fixedH <= 0 || lv.fixedForH != H || lv.fixedH > maxBoxH {
		lv.fixedH = maxBoxH
		lv.fixedForH = H
	}
	return lv.fixedH
}

func menuHasSep(i, start int) bool {
	return i > start && i >= 0 && i < len(menuMeta) && menuMeta[i].sepBefore
}

func menuVisibleFrom(start int) int {
	lv := rootMenuLevel()
	return levelVisibleScrollFrom(lv, start)
}

func menuRows() int {
	return menuVisibleFrom(menuStart)
}

func menuHeightFor(start int) int {
	if len(menuItems) == 0 {
		return 0
	}
	lv := rootMenuLevel()
	lv.start = start
	h := levelBoxHeight(lv)
	menuFixedH = lv.fixedH
	menuFixedForH = lv.fixedForH
	return h
}

func maxMenuStart() int {
	return levelMaxStart(rootMenuLevel())
}

func clampLevelY(lv *menuLevel) {
	h := levelBoxHeight(lv)
	if h == 0 {
		return
	}
	minY := titleH + 4
	maxY := max(minY, H-h-6)
	if lv.y < minY {
		lv.y = minY
	} else if lv.y > maxY {
		lv.y = maxY
	}
}

func clampMenuY() {
	lv := rootMenuLevel()
	clampLevelY(lv)
	commitRootMenuLevel(lv)
}

func followMenuLevel(lv *menuLevel) {
	if lv == nil || len(lv.items) == 0 || lv.active < 0 {
		return
	}
	lv.active = min(len(lv.items)-1, max(0, lv.active))
	sec := splitMenuSections(lv.items, lv.meta)
	pos := slices.Index(sec.scroll, lv.active)
	if pos >= 0 {
		if pos < lv.start {
			lv.start = pos
		}
		for lv.start < pos && pos >= lv.start+levelVisibleScrollFrom(lv, lv.start) {
			lv.start++
		}
		lv.start = min(levelMaxStart(lv), max(0, lv.start))
	}
	clampLevelY(lv)
}

func followMenu() {
	lv := rootMenuLevel()
	followMenuLevel(lv)
	commitRootMenuLevel(lv)
}

type renderedMenuRow struct {
	idx    int
	y, h   int
	sepY   int // >= 0 if a divider line sits immediately above this row
	docked bool
}

func layoutLevelRows(lv *menuLevel) ([]renderedMenuRow, bool, int, int) {
	if lv == nil || len(lv.items) == 0 {
		return nil, false, 0, 0
	}
	sec := splitMenuSections(lv.items, lv.meta)
	boxH := levelBoxHeight(lv)
	scrollable := levelMaxStart(lv) > 0
	rows := make([]renderedMenuRow, 0, len(lv.items))

	yy := lv.y + menuPadY
	hasPrev := false
	for k, idx := range sec.top {
		sepY := -1
		if k > 0 {
			gap := menuSectionGap(lv.items, lv.meta, idx, false)
			if menuLevelStyle(lv.items, lv.meta, idx).sepBefore {
				sepY = yy + gap/2
			}
			yy += gap
		}
		rh := menuItemHeight(menuLevelStyle(lv.items, lv.meta, idx))
		rows = append(rows, renderedMenuRow{idx: idx, y: yy, h: rh, sepY: sepY, docked: true})
		yy += rh
		hasPrev = true
	}

	scrollTopY := yy
	if len(sec.scroll) > 0 {
		if hasPrev {
			// Separator between dockTop and scroll viewport
			sepY := yy + menuSepH/2
			yy += menuSepH
			scrollTopY = yy
			_ = sepY
		}
		start := min(max(0, lv.start), max(0, len(sec.scroll)-1))
		vis := levelVisibleScrollFrom(lv, start)
		for k := start; k < start+vis && k < len(sec.scroll); k++ {
			idx := sec.scroll[k]
			sepY := -1
			if k == start && hasPrev {
				sepY = scrollTopY - menuSepH/2
			} else if k > start {
				gap := menuSectionGap(lv.items, lv.meta, idx, false)
				if menuLevelStyle(lv.items, lv.meta, idx).sepBefore {
					sepY = yy + gap/2
				}
				yy += gap
			}
			rh := menuItemHeight(menuLevelStyle(lv.items, lv.meta, idx))
			rows = append(rows, renderedMenuRow{idx: idx, y: yy, h: rh, sepY: sepY})
			yy += rh
		}
		hasPrev = true
	}
	scrollBotY := yy

	if len(sec.bot) > 0 {
		botH := menuSliceHeight(lv.items, lv.meta, sec.bot)
		botStartY := lv.y + boxH - menuPadY - botH
		if botStartY < yy+menuSepH {
			botStartY = yy + menuSepH
		}
		scrollBotY = botStartY - menuSepH
		curY := botStartY
		for k, idx := range sec.bot {
			sepY := -1
			if k == 0 && hasPrev {
				sepY = curY - menuSepH/2
			} else if k > 0 {
				gap := menuSectionGap(lv.items, lv.meta, idx, false)
				if menuLevelStyle(lv.items, lv.meta, idx).sepBefore {
					sepY = curY + gap/2
				}
				curY += gap
			}
			rh := menuItemHeight(menuLevelStyle(lv.items, lv.meta, idx))
			rows = append(rows, renderedMenuRow{idx: idx, y: curY, h: rh, sepY: sepY, docked: true})
			curY += rh
		}
	} else {
		scrollBotY = lv.y + boxH - menuPadY
	}
	return rows, scrollable, scrollTopY, scrollBotY
}

func levelRowRect(lv *menuLevel, index int) (int, int, bool) {
	rows, _, _, _ := layoutLevelRows(lv)
	for _, r := range rows {
		if r.idx == index {
			return r.y, r.h, true
		}
	}
	return 0, 0, false
}

func menuRowY(index int) (int, bool) {
	y, _, ok := levelRowRect(rootMenuLevel(), index)
	return y, ok
}

func levelContains(lv *menuLevel, x, y int) bool {
	if lv == nil || len(lv.items) == 0 {
		return false
	}
	h := levelBoxHeight(lv)
	return x >= lv.x && x < lv.x+lv.w && y >= lv.y && y < lv.y+h
}

func levelHitRaw(lv *menuLevel, x, y int) int {
	if !levelContains(lv, x, y) {
		return -1
	}
	rows, _, _, _ := layoutLevelRows(lv)
	for _, r := range rows {
		if y >= r.y && y < r.y+r.h {
			return r.idx
		}
	}
	return -1
}

func levelHitInteractive(lv *menuLevel, x, y int) int {
	idx := levelHitRaw(lv, x, y)
	if idx < 0 {
		return -1
	}
	if menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, idx)) {
		return -1
	}
	return idx
}

func menuScrollLevel(lv *menuLevel, step, mouseX, mouseY int) bool {
	if lv == nil || len(lv.items) == 0 {
		return false
	}
	maxS := levelMaxStart(lv)
	nextS := min(maxS, max(0, lv.start+step))
	changed := nextS != lv.start
	lv.start = nextS
	clampLevelY(lv)
	nextAct := levelHitInteractive(lv, mouseX, mouseY)
	if nextAct != lv.active {
		lv.active = nextAct
		changed = true
	}
	return changed
}

func menuScroll(step, mouseX, mouseY int) {
	if len(menuItems) == 0 {
		return
	}
	lv := rootMenuLevel()
	menuScrollLevel(lv, step, mouseX, mouseY)
	commitRootMenuLevel(lv)
}

func menuPointInAnyLevel(x, y int) bool {
	if len(menuItems) == 0 {
		return false
	}
	for d := len(menuSubStack); d >= 0; d-- {
		if levelContains(menuLevelAt(d), x, y) {
			return true
		}
	}
	return false
}

func menuInSubBridge(parent, child *menuLevel, x, y int) bool {
	if parent == nil || child == nil || parent.openedSubAt < 0 {
		return false
	}
	rowY, rowH, ok := levelRowRect(parent, parent.openedSubAt)
	if !ok {
		return false
	}
	childH := levelBoxHeight(child)
	minY := min(rowY, child.y)
	maxY := max(rowY+rowH, child.y+childH)
	if y < minY || y >= maxY {
		return false
	}
	if child.x >= parent.x+parent.w {
		return x >= parent.x+parent.w-2 && x <= child.x+2
	}
	if child.x+child.w <= parent.x {
		return x >= child.x+child.w-2 && x <= parent.x+2
	}
	return false
}

func positionSubmenuLevel(parent *menuLevel, parentRowIdx int, child *menuLevel) {
	child.w = computeMenuWidthFor(child.items, child.meta, false)
	childH := levelBoxHeight(child)
	rowY, rowH, ok := levelRowRect(parent, parentRowIdx)
	if !ok {
		rowY, rowH = parent.y+menuPadY, menuH
	}
	// AM4K horizontal flip: prefer right of parent; flip left when overflowing viewport right edge.
	sx := parent.x + parent.w + menuSubGap
	if W > 0 && sx+child.w+6 > W {
		leftX := parent.x - child.w - menuSubGap
		if leftX >= 6 {
			sx = leftX
		} else {
			sx = max(6, min(leftX, W-child.w-6))
		}
	} else if W > 0 {
		sx = max(6, min(sx, max(6, W-child.w-6)))
	} else {
		sx = max(6, sx)
	}
	// AM4K vertical flip: align top with parent row; shift upward when overflowing bottom edge.
	minY := titleH + 4
	sy := rowY - menuPadY
	if H > 0 && sy+childH+6 > H {
		upY := rowY + rowH + menuPadY - childH
		if upY >= minY && upY+childH+6 <= H {
			sy = upY
		} else {
			sy = max(minY, H-childH-6)
		}
	}
	if H > 0 {
		sy = max(minY, min(sy, max(minY, H-childH-6)))
	} else {
		sy = max(minY, sy)
	}
	child.x = sx
	child.y = sy
}

func closeSubmenusFrom(depth int) bool {
	if depth < 1 {
		depth = 1
	}
	if len(menuSubStack) < depth {
		return false
	}
	menuSubStack = menuSubStack[:depth-1]
	parent := menuLevelAt(depth - 1)
	if parent != nil {
		parent.openedSubAt = -1
		menuCommitDepth(depth-1, parent)
	}
	return true
}

func buildStyledEntries(list []styledMenuEntry) ([]menuEntry, []menuItemStyle) {
	items := make([]menuEntry, len(list))
	meta := make([]menuItemStyle, len(list))
	for i, it := range list {
		items[i] = it.entry
		st := it.style
		if i == 0 {
			st.sepBefore = false
		}
		if !st.danger && isDangerIcon(it.entry.icon) {
			st.danger = true
		}
		meta[i] = st
	}
	return items, meta
}

func openSubmenuAt(parentDepth, parentRowIdx int, focusFirst bool) bool {
	if parentDepth < 0 || parentDepth >= menuMaxSubLevels {
		return false
	}
	parent := menuLevelAt(parentDepth)
	if parent == nil || parentRowIdx < 0 || parentRowIdx >= len(parent.items) {
		return false
	}
	st := menuLevelStyle(parent.items, parent.meta, parentRowIdx)
	if menuItemNonInteractive(st) || !menuItemHasCascade(st) {
		return false
	}
	var list []styledMenuEntry
	if st.buildSub != nil {
		list = st.buildSub()
	} else {
		list = st.subItems
	}
	if len(list) == 0 {
		return false
	}
	items, meta := buildStyledEntries(list)
	child := &menuLevel{
		items:       items,
		meta:        meta,
		parentIdx:   parentRowIdx,
		active:      -1,
		openedSubAt: -1,
	}
	positionSubmenuLevel(parent, parentRowIdx, child)
	if focusFirst {
		child.active = menuFirstEnabledIn(child)
	}
	if len(menuSubStack) > parentDepth {
		menuSubStack = menuSubStack[:parentDepth]
	}
	menuSubStack = append(menuSubStack, child)
	parent.openedSubAt = parentRowIdx
	parent.active = parentRowIdx
	menuCommitDepth(parentDepth, parent)
	return true
}

func refreshSubmenuLevel(depth int) {
	if depth < 1 || depth > len(menuSubStack) {
		return
	}
	parent := menuLevelAt(depth - 1)
	child := menuSubStack[depth-1]
	if parent == nil || child == nil || child.parentIdx < 0 || child.parentIdx >= len(parent.meta) {
		return
	}
	st := parent.meta[child.parentIdx]
	if st.buildSub == nil {
		return
	}
	list := st.buildSub()
	if len(list) == 0 {
		closeSubmenusFrom(depth)
		return
	}
	items, meta := buildStyledEntries(list)
	child.items = items
	child.meta = meta
	child.fixedH = 0
	child.w = computeMenuWidthFor(child.items, child.meta, false)
	if child.active >= len(child.items) {
		child.active = -1
	}
	clampLevelY(child)
}

func menuFirstEnabledIn(lv *menuLevel) int {
	if lv == nil {
		return -1
	}
	for i := range lv.items {
		if !menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, i)) {
			return i
		}
	}
	return -1
}

func menuLastEnabledIn(lv *menuLevel) int {
	if lv == nil {
		return -1
	}
	for i := len(lv.items) - 1; i >= 0; i-- {
		if !menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, i)) {
			return i
		}
	}
	return -1
}

func menuStepEnabledIn(lv *menuLevel, from, dir int) int {
	if lv == nil || len(lv.items) == 0 {
		return -1
	}
	n := len(lv.items)
	if from < 0 || from >= n {
		if dir >= 0 {
			return menuFirstEnabledIn(lv)
		}
		return menuLastEnabledIn(lv)
	}
	cur := from
	for range n {
		cur = (cur + dir + n) % n
		if !menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, cur)) {
			return cur
		}
	}
	return -1
}

func menuPageEnabledIn(lv *menuLevel, from, delta int) int {
	if lv == nil || len(lv.items) == 0 {
		return -1
	}
	n := len(lv.items)
	if from < 0 {
		from = 0
	}
	target := min(n-1, max(0, from+delta))
	if !menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, target)) {
		return target
	}
	dir := 1
	if delta < 0 {
		dir = -1
	}
	for i := target + dir; i >= 0 && i < n; i += dir {
		if !menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, i)) {
			return i
		}
	}
	for i := target - dir; i >= 0 && i < n; i -= dir {
		if !menuItemNonInteractive(menuLevelStyle(lv.items, lv.meta, i)) {
			return i
		}
	}
	return -1
}

// menuKeyHandle handles full keyboard navigation across root + cascading submenu levels,
// skipping disabled/subtitle items (cross-wave contract for 6B-1).
func menuKeyHandle(code int, ctrl, shift, alt bool) bool {
	if len(menuItems) == 0 {
		return false
	}
	if code == 1073741912 {
		code = 13
	}
	if chooser != nil && len(menuSubStack) == 0 {
		if chooser.key(code, ctrl) {
			return true
		}
	}
	depth := len(menuSubStack)
	lv := menuLevelAt(depth)
	if lv == nil {
		return true
	}
	switch code {
	case 27: // Esc: close active submenu level before root menu
		if depth > 0 {
			closeSubmenusFrom(depth)
		} else {
			closeMenu()
		}
		return true
	case keyLeft: // ArrowLeft: close active submenu level, keep parent open
		if depth > 0 {
			closeSubmenusFrom(depth)
		}
		return true
	case keyRight: // ArrowRight: open submenu on focused parent row
		if lv.active >= 0 && lv.active < len(lv.items) {
			st := menuLevelStyle(lv.items, lv.meta, lv.active)
			if !menuItemNonInteractive(st) && st.hasSubmenu {
				if menuItemHasCascade(st) {
					openSubmenuAt(depth, lv.active, true)
				} else if lv.items[lv.active].action != nil {
					act := lv.items[lv.active].action
					closeMenu()
					act()
				}
			}
		}
		return true
	case keyUpArrow:
		lv.active = menuStepEnabledIn(lv, lv.active, -1)
		if lv.openedSubAt >= 0 && lv.openedSubAt != lv.active {
			closeSubmenusFrom(depth + 1)
		}
		followMenuLevel(lv)
		menuCommitDepth(depth, lv)
		return true
	case keyDownArrow:
		lv.active = menuStepEnabledIn(lv, lv.active, 1)
		if lv.openedSubAt >= 0 && lv.openedSubAt != lv.active {
			closeSubmenusFrom(depth + 1)
		}
		followMenuLevel(lv)
		menuCommitDepth(depth, lv)
		return true
	case keyHome:
		lv.active = menuFirstEnabledIn(lv)
		if lv.openedSubAt >= 0 && lv.openedSubAt != lv.active {
			closeSubmenusFrom(depth + 1)
		}
		followMenuLevel(lv)
		menuCommitDepth(depth, lv)
		return true
	case keyEnd:
		lv.active = menuLastEnabledIn(lv)
		if lv.openedSubAt >= 0 && lv.openedSubAt != lv.active {
			closeSubmenusFrom(depth + 1)
		}
		followMenuLevel(lv)
		menuCommitDepth(depth, lv)
		return true
	case 1073741899: // PgUp
		page := max(1, levelVisibleScrollFrom(lv, lv.start))
		lv.active = menuPageEnabledIn(lv, lv.active, -page)
		followMenuLevel(lv)
		menuCommitDepth(depth, lv)
		return true
	case 1073741902: // PgDn
		page := max(1, levelVisibleScrollFrom(lv, lv.start))
		lv.active = menuPageEnabledIn(lv, lv.active, page)
		followMenuLevel(lv)
		menuCommitDepth(depth, lv)
		return true
	case 13, 32: // Enter / Space (Space ignored for chooser text input)
		if code == 32 && chooser != nil && depth == 0 {
			return true
		}
		if lv.active >= 0 && lv.active < len(lv.items) {
			st := menuLevelStyle(lv.items, lv.meta, lv.active)
			if menuItemNonInteractive(st) {
				return true
			}
			if menuItemHasCascade(st) {
				openSubmenuAt(depth, lv.active, true)
				return true
			}
			act := lv.items[lv.active].action
			if st.keepOpen {
				if act != nil {
					act()
				}
				refreshSubmenuLevel(depth)
				return true
			}
			closeMenu()
			if act != nil {
				act()
			}
		}
		return true
	}
	return true
}

// menuHoverMotion updates hover state across root + level 1 + level 2 cascading
// submenus, ignores disabled/subtitle rows, and resets activeItem = -1 on leave
// (cross-wave contract for 6B-1).
func menuHoverMotion(x, y int) bool {
	if len(menuItems) == 0 {
		return false
	}
	// Window leave or invalid coordinates: clear active hover everywhere.
	if x < 0 || y < 0 {
		changed := activeItem != -1
		activeItem = -1
		for _, sub := range menuSubStack {
			if sub.active != -1 {
				sub.active = -1
				changed = true
			}
		}
		return changed
	}
	// Check from deepest open submenu down to root (level 0).
	for d := len(menuSubStack); d >= 0; d-- {
		lv := menuLevelAt(d)
		if !levelContains(lv, x, y) {
			continue
		}
		n := levelHitInteractive(lv, x, y)
		changed := lv.active != n
		lv.active = n
		menuCommitDepth(d, lv)

		// Keep ancestor parent rows highlighted while hovering a child submenu.
		for a := 0; a < d; a++ {
			anc := menuLevelAt(a)
			if anc != nil && anc.openedSubAt >= 0 && anc.active != anc.openedSubAt {
				anc.active = anc.openedSubAt
				menuCommitDepth(a, anc)
				changed = true
			}
		}

		if n >= 0 {
			st := menuLevelStyle(lv.items, lv.meta, n)
			if menuItemHasCascade(st) {
				if lv.openedSubAt != n {
					if openSubmenuAt(d, n, false) {
						changed = true
					}
				}
			} else if len(menuSubStack) > d {
				if closeSubmenusFrom(d + 1) {
					changed = true
				}
			}
		} else {
			// Hovering disabled row / separator / padding inside level d:
			// keep submenu open only if raw hit is on the currently opened parent row.
			raw := levelHitRaw(lv, x, y)
			if raw >= 0 && raw != lv.openedSubAt && len(menuSubStack) > d {
				if closeSubmenusFrom(d + 1) {
					changed = true
				}
			}
		}
		return changed
	}

	// Pointer is in the hover bridge between a parent row and its open submenu: keep alive.
	for d := len(menuSubStack) - 1; d >= 0; d-- {
		if menuInSubBridge(menuLevelAt(d), menuSubStack[d], x, y) {
			return false
		}
	}

	// Pointer moved completely outside all open menus: clear leaf hover (and root activeItem when no submenu).
	changed := false
	if len(menuSubStack) == 0 {
		if activeItem != -1 {
			activeItem = -1
			changed = true
		}
	} else {
		leaf := menuSubStack[len(menuSubStack)-1]
		if leaf.active != -1 {
			leaf.active = -1
			changed = true
		}
	}
	return changed
}

// menuWheelScroll scrolls the hovered menu level and blocks outside-menu wheel
// bleed into background panes (cross-wave contract for 6B-1).
func menuWheelScroll(x, y, dy int) bool {
	if len(menuItems) == 0 {
		return false
	}
	if dy == 0 {
		return true
	}
	for d := len(menuSubStack); d >= 0; d-- {
		lv := menuLevelAt(d)
		if !levelContains(lv, x, y) {
			continue
		}
		if d == 0 && chooser != nil {
			chooser.start -= dy * 3
			chooser.showWithHover(x, y, true)
			return true
		}
		menuScrollLevel(lv, -3*dy, x, y)
		menuCommitDepth(d, lv)
		return true
	}
	// Pointer is outside all open menus: consume event to block background bleed, do not scroll menu.
	return true
}

var toast string
var toastUntil time.Time
var exitRequested bool
var searchInChat bool
var wasInfoOpenBeforeSearch bool
var findText string
var searchPreedit string
var findPreedit string
var modalTitle, modalText string
var modalAction func()
var modalOffset int
var nextSampleCheck time.Time

const hoverTooltipDwell = 400 * time.Millisecond

type hoverTooltipState struct {
	mu       sync.Mutex
	key      string
	text     string
	anchor   rect
	since    time.Time
	wakeTim  *time.Timer
	lastRect rect
}

var hoverTooltip hoverTooltipState

// setTooltipHover records or clears the hovered target for the shared 400ms
// delayed tooltip renderer (used by 4A titlebar/nav and 4B header/banners).
func setTooltipHover(key, text string, anchor rect, now time.Time) {
	hoverTooltip.mu.Lock()
	defer hoverTooltip.mu.Unlock()
	if key == "" || text == "" {
		if hoverTooltip.wakeTim != nil {
			hoverTooltip.wakeTim.Stop()
			hoverTooltip.wakeTim = nil
		}
		hoverTooltip.key = ""
		hoverTooltip.text = ""
		hoverTooltip.anchor = rect{}
		hoverTooltip.since = time.Time{}
		return
	}
	if key != hoverTooltip.key {
		if hoverTooltip.wakeTim != nil {
			hoverTooltip.wakeTim.Stop()
			hoverTooltip.wakeTim = nil
		}
		hoverTooltip.key = key
		hoverTooltip.text = text
		hoverTooltip.anchor = anchor
		hoverTooltip.since = now
		if renderer != 0 {
			hoverTooltip.wakeTim = time.AfterFunc(hoverTooltipDwell+10*time.Millisecond, wakeUI)
		}
		return
	}
	hoverTooltip.text = text
	hoverTooltip.anchor = anchor
}

func clearTooltipHover() {
	setTooltipHover("", "", rect{}, time.Time{})
}

func tooltipVisibleAt(now time.Time) (string, rect, bool) {
	hoverTooltip.mu.Lock()
	key := hoverTooltip.key
	text := hoverTooltip.text
	anchor := hoverTooltip.anchor
	since := hoverTooltip.since
	hoverTooltip.mu.Unlock()
	if key == "" || text == "" || since.IsZero() {
		return "", rect{}, false
	}
	if now.Sub(since) < hoverTooltipDwell {
		return "", rect{}, false
	}
	return text, anchor, true
}

func computeTooltipRect(text string, anchor rect) rect {
	tw := width(text, pcFont12, 0) + 16
	if tw < 32 {
		tw = 32
	}
	maxW := max(80, W-16)
	if tw > maxW {
		tw = maxW
	}
	const th = 26
	tx := int(anchor.X) + int(anchor.W)/2 - tw/2
	ty := int(anchor.Y) + int(anchor.H) + 6
	if H > 0 && ty+th+6 > H && int(anchor.Y)-th-6 >= titleH+4 {
		ty = int(anchor.Y) - th - 6
	}
	if W > 0 {
		tx = max(6, min(tx, max(6, W-tw-6)))
	} else {
		tx = max(6, tx)
	}
	minY := titleH + 4
	if H > 0 {
		ty = max(minY, min(ty, max(minY, H-th-6)))
	} else {
		ty = max(minY, ty)
	}
	return rr(tx, ty, tw, th)
}

// drawHoverTooltip renders the delayed tooltip pill when dwell >= 400ms.
func drawHoverTooltip(now time.Time) {
	if len(menuItems) > 0 || modalTitle != "" || sheet != nil || social != nil || mainPhotoOverlayOpen() {
		return
	}
	text, anchor, ok := tooltipVisibleAt(now)
	if !ok {
		return
	}
	tr := computeTooltipRect(text, anchor)
	hoverTooltip.mu.Lock()
	hoverTooltip.lastRect = tr
	hoverTooltip.mu.Unlock()
	if renderer == 0 {
		return
	}
	p := theme
	bg := uint32(0x0045ad) // upstream --background-hovertips in Light theme
	if p == night {
		bg = p.toastBg
	}
	tint(int(tr.X)+1, int(tr.Y)+2, int(tr.W), int(tr.H), p.shadowOverlay.rgb, 56)
	if p == night {
		box(int(tr.X)-1, int(tr.Y)-1, int(tr.W)+2, int(tr.H)+2, 5, p.border)
	}
	box(int(tr.X), int(tr.Y), int(tr.W), int(tr.H), 4, bg)
	shown := trim(text, max(24, int(tr.W)-16), pcFont12, 0)
	center(int(tr.X)+int(tr.W)/2, int(tr.Y)+int(tr.H)/2, pcFont12, shown, white, 0)
}

func notice(text string) { toast = text; toastUntil = time.Now().Add(2500 * time.Millisecond) }

func positionPopup(x, y int) {
	menuBoxW = computeMenuWidth()
	w := currentMenuW()
	menuFixedH = 0
	h := menuHeightFor(0)
	// Upstream Jmku horizontal + vertical viewport flip (P-01):
	// flip left (x - w) when overflowing the right edge instead of spawning under the cursor.
	if W > 0 && x+w+6 > W && x-w >= 6 {
		menuX = x - w
	} else if W > 0 {
		menuX = max(6, min(x, max(6, W-w-6)))
	} else {
		menuX = max(6, x)
	}
	minY := titleH + 4
	if H > 0 && y+h+6 > H && y-h >= minY {
		menuY = y - h
	} else if H > 0 {
		menuY = max(minY, min(y, max(minY, H-h-6)))
	} else {
		menuY = max(minY, y)
	}
}

func popupAt(x, y int, items ...menuEntry) {
	if len(items) == 0 {
		closeMenu()
		return
	}
	list := make([]styledMenuEntry, len(items))
	for i, it := range items {
		list[i] = styledMenuEntry{entry: it}
	}
	popupStyled(x, y, list)
}

func popupStyled(x, y int, list []styledMenuEntry) {
	if len(list) == 0 {
		closeMenu()
		return
	}
	chooser = nil
	menuSubStack = nil
	menuOpenSubIdx = -1
	menuKindTag = ""
	menuFixedH = 0
	menuFixedForH = 0
	menuItems, menuMeta = buildStyledEntries(list)
	menuStart = 0
	activeItem = -1
	positionPopup(x, y)
}

func popupChooser(c *listChooser, x, y int, list []styledMenuEntry) {
	if c == nil || len(list) == 0 {
		closeMenu()
		return
	}
	menuSubStack = nil
	menuOpenSubIdx = -1
	menuKindTag = "chooser"
	menuFixedH = 0
	menuFixedForH = 0
	chooser = c
	menuItems, menuMeta = buildStyledEntries(list)
	menuStart = 0
	activeItem = -1
	positionPopup(x, y)
}

func menuHit(x, y int) int {
	return levelHitInteractive(rootMenuLevel(), x, y)
}

func drawMenuLevel(lv *menuLevel, isRoot bool) {
	if lv == nil || len(lv.items) == 0 {
		return
	}
	p := theme
	x, y, w := lv.x, lv.y, lv.w
	h := levelBoxHeight(lv)
	rows, scrollable, scrollTopY, scrollBotY := layoutLevelRows(lv)
	vm := levelVisualMetrics(lv.items, lv.meta)

	// Upstream popover-v3 / zmenu chrome: shadowOverlay + p.bg + 1px p.borderAlpha
	drawOverlayShadow(x, y, w, h, pcMenuR)
	box(x, y, w, h, pcMenuR, p.bg)
	strokeBoxAlpha(x, y, w, h, pcMenuR, p.borderAlpha.rgb, p.borderAlpha.a)

	choiceLimit := choiceCapacity()
	chooserScrollable := isRoot && chooser != nil && len(chooser.matches) > choiceLimit
	hasScrollbar := scrollable || chooserScrollable
	pillW := w - menuPadX*2
	if hasScrollbar {
		pillW -= 6 // clear separation from 4px scrollbar thumb at x+w-7 (P-04)
	}

	if scrollable {
		sec := splitMenuSections(lv.items, lv.meta)
		vis := levelVisibleScrollFrom(lv, lv.start)
		maxStart := max(1, levelMaxStart(lv))
		span := max(16, scrollBotY-scrollTopY)
		thumb := max(16, span*vis/max(1, len(sec.scroll)))
		pos := min(lv.start, maxStart)
		box(x+w-7, scrollTopY+(span-thumb)*pos/maxStart, pcScrollThumbW, thumb, pcScrollThumbR, p.scrollThumb)
	}

	for _, r := range rows {
		i := r.idx
		it := lv.items[i]
		st := menuLevelStyle(lv.items, lv.meta, i)
		yy := r.y
		rh := r.h

		if r.sepY >= 0 {
			fill(x+10, r.sepY, w-20, pcMenuSepH, p.lightLine)
		}

		if st.kind == menuItemSubtitle {
			str(x+16, yy+rh/2, pcFontFootnote, trim(it.label, max(24, w-32), pcFontFootnote, 1), p.sub, 1)
			continue
		}

		if isRoot && chooser != nil && i == 0 {
			box(x+menuPadX, yy, pillW, rh, pcMenuItemR, p.field)
		} else if (i == lv.active || i == lv.openedSubAt) && !menuItemNonInteractive(st) {
			box(x+menuPadX, yy, pillW, rh, pcMenuItemR, p.hover)
		}

		if chooserScrollable && i == 1 {
			count := len(chooser.matches)
			span := max(16, choiceLimit*menuPitch-menuRowGap)
			thumb := max(16, span*choiceLimit/max(1, count))
			box(x+w-7, yy+chooser.start*(span-thumb)/max(1, count-choiceLimit), pcScrollThumbW, thumb, pcScrollThumbR, p.scrollThumb)
		}

		ink := p.fg
		if st.disabled {
			if isRoot && chooser != nil && i == 0 {
				ink = p.fg
				if chooser.query == "" && chooser.preedit == "" {
					ink = p.soft
				}
			} else if p.fgDisabled != 0 {
				ink = p.fgDisabled
			} else {
				ink = p.soft
			}
		} else if st.danger || isDangerIcon(it.icon) {
			ink = p.err
		}

		cy := yy + rh/2
		curX := x + 16
		if vm.hasLeadCtrl {
			switch {
			case st.kind == menuItemMulti:
				cbIcon, cbCol := "sq-checkbox-unchecked", p.label
				if st.checked {
					cbIcon, cbCol = "sq-checkbox-checked", p.accent
				}
				if st.disabled {
					cbCol = p.iconDisabled
				}
				ico(cbIcon, curX+8, cy, 16, cbCol)
				curX += 24
			case st.kind == menuItemRadio:
				rIcon, rCol := "radio-unchecked", p.label
				if st.checked {
					rIcon, rCol = "radio-checked", p.accent
				}
				if st.disabled {
					rCol = p.iconDisabled
				}
				ico(rIcon, curX+8, cy, 16, rCol)
				curX += 24
			case st.checkedLeft:
				if st.checked {
					cCol := p.accent
					if st.disabled {
						cCol = p.iconDisabled
					}
					ico("Check_24_Line", curX+pcMenuIconSz/2, cy, pcMenuIconSz, cCol)
				}
				curX += 24
			default:
				curX += 24
			}
		}
		if vm.hasIcon {
			if it.icon != "" {
				icInk := ink
				if st.iconColor != 0 && !st.disabled {
					icInk = st.iconColor
				} else if !st.disabled && !st.danger && !isDangerIcon(it.icon) && p.iconPrimary != 0 {
					icInk = p.iconPrimary
				}
				ico(it.icon, curX+pcMenuIconSz/2, cy, pcMenuIconSz, icInk)
			}
			curX += pcMenuIconSz + pcMenuIconGap
		}

		rightEdge := x + w - 16
		if hasScrollbar {
			rightEdge -= 6
		}
		textMax := rightEdge - curX
		if vm.hasTrailIcon {
			textMax -= 28
		}
		str(curX, cy, pcFontBody, trim(it.label, max(24, textMax), pcFontBody, 0), ink, 0)

		trailX := rightEdge - pcMenuIconSz/2
		if st.hasSubmenu {
			arrowInk := p.iconPrimary
			if arrowInk == 0 {
				arrowInk = p.fg
			}
			if st.disabled {
				arrowInk = p.iconDisabled
			}
			ico("Arrow_Right_24_Line", trailX, cy, pcMenuIconSz, arrowInk)
		} else if st.checked && !st.checkedLeft {
			chkInk := p.accent
			if st.disabled {
				chkInk = p.iconDisabled
			}
			ico("Check_24_Line", trailX, cy, pcMenuIconSz, chkInk)
		}
	}
}

func confirm(title, body string, fn func()) {
	dangerDialog = nil
	modalTitle = title
	modalText = body
	modalAction = fn
	modalOffset = 0
}

func drawOverlays() {
	p := theme
	if userStatusPopoverOpen() {
		drawUserStatusPopover()
	}
	if bizToolsPopoverOpen() {
		drawBizToolsPopover()
	}
	if zcloudPopoverOpen() {
		drawZCloudPopover()
	}
	if bankCardPopoverOpen() {
		drawBankCardPopover()
	}
	if todoModalOpen() {
		drawTodoModals()
	}
	if bizOverlayOpen() {
		drawBizModals()
	}
	if settingsModalOpen() {
		drawSettingsModal()
	}
	if shortcutsModalOpen() {
		drawShortcutsModal()
	}
	if social != nil {
		social.draw()
	}
	if sheet != nil {
		sheet.draw()
	}
	if len(menuItems) > 0 {
		drawMenuLevel(rootMenuLevel(), true)
		for _, sub := range menuSubStack {
			drawMenuLevel(sub, false)
		}
	}
	if searchInChat && social == nil && sheet == nil {
		x := split() - 342
		y := top + 4
		box(x, y, 334, 46, 7, p.line)
		box(x+1, y+1, 332, 44, 6, p.bg)
		icon := "outline-search"
		if online != nil && online.search != nil {
			icon = "icon-outline-sync"
		}
		ico(icon, x+20, y+23, 17, p.sub)
		composing := focus == "find" && findPreedit != ""
		if findText == "" && !composing {
			str(x+38, y+23, 14, trim("Tìm tin nhắn", 165, 14, 0), p.soft, 0)
			if focus == "find" {
				fill(x+38, y+14, 1, 18, p.fg)
			}
		} else if composing {
			pre := trim(findPreedit, 165, 14, 0)
			preW := width(pre, 14, 0)
			base := trim(findText, max(0, 165-preW), 14, 0)
			baseW := width(base, 14, 0)
			if base != "" {
				str(x+38, y+23, 14, base, p.fg, 0)
			}
			str(x+38+baseW, y+23, 14, pre, p.fg, 0)
			fill(x+38+baseW, y+31, max(1, preW), 1, p.accent)
			fill(x+38+baseW+preW, y+14, 1, 18, p.fg)
		} else {
			shown := trim(findText, 165, 14, 0)
			str(x+38, y+23, 14, shown, p.fg, 0)
			if focus == "find" {
				fill(x+38+width(shown, 14, 0), y+14, 1, 18, p.fg)
			}
		}
		ico("outline-calendar", x+219, y+23, 18, p.fg)
		ico("caret-up", x+251, y+23, 12, p.fg)
		ico("caret-down", x+281, y+23, 12, p.fg)
		ico("Close_24_Line", x+313, y+23, 17, p.sub)
	}
	if modalTitle != "" && dangerDialog != nil {
		dangerDialog.draw()
	} else if modalTitle != "" {
		h := modalHeight()
		x := (W - 430) / 2
		y := (H - h) / 2
		tint(0, 0, W, H, 0x0b1728, 95)
		box(x, y, 430, h, 10, p.bg)
		str(x+20, y+27, pcFont16, modalTitle, p.fg, 1)
		ico("Close_24_Line", x+403, y+27, 20, p.fg)
		fill(x, y+52, 430, 1, p.line)
		lines := wrapText(modalText, 386, 4096)
		show := max(1, (h-130)/21)
		modalOffset = min(max(0, modalOffset), max(0, len(lines)-show))
		if len(lines) > show {
			span := show * 21
			thumb := max(14, span*show/len(lines))
			box(x+420, y+67+(span-thumb)*modalOffset/(len(lines)-show), 4, thumb, 2, p.line)
		}
		for i := modalOffset; i < len(lines) && i < modalOffset+show; i++ {
			str(x+22, y+79+(i-modalOffset)*21, pcFontBody, lines[i], p.fg, 0)
		}
		if modalAction != nil {
			box(x+224, y+h-52, 78, 36, 5, p.tile)
			center(x+263, y+h-34, pcFont16, "Hủy", p.fg, 1)
		}
		box(x+311, y+h-52, 99, 36, 5, p.accent)
		label := "Đóng"
		if modalAction != nil {
			label = "Xác nhận"
		}
		center(x+360, y+h-34, pcFont16, label, white, 1)
	}
	if toast != "" && time.Now().Before(toastUntil) {
		w := min(W-30, width(toast, 14, 0)+36)
		box((W-w)/2, H-92, w, 38, 19, 0x344050)
		center(W/2, H-73, 14, trim(toast, w-22, 14, 0), white, 0)
	}
	drawHoverTooltip(time.Now())
}
func modalHeight() int { return min(H-60, max(190, 140+21*len(wrapText(modalText, 386, 25)))) }
func overlayClick(x, y int) bool {
	if modalTitle != "" && dangerDialog != nil {
		dangerDialog.click(x, y)
		return true
	}
	if modalTitle != "" {
		h := modalHeight()
		xx := x - (W-430)/2
		yy := y - (H-h)/2
		if yy >= h-52 && yy <= h-16 && xx >= 311 && xx <= 410 {
			a := modalAction
			modalTitle = ""
			modalAction = nil
			if a != nil {
				a()
			}
		} else if xx < 0 || xx > 430 || yy < 0 || yy > h || yy < 48 && xx > 376 || yy >= h-54 && xx > 215 && xx < 306 {
			modalTitle = ""
			modalAction = nil
		}
		return true
	}
	if len(menuItems) > 0 {
		for d := len(menuSubStack); d >= 0; d-- {
			lv := menuLevelAt(d)
			if !levelContains(lv, x, y) {
				continue
			}
			// Scrollbar strip click jumps scroll position without closing menu (P-04).
			_, scrollable, scrollTopY, scrollBotY := layoutLevelRows(lv)
			if scrollable && x >= lv.x+lv.w-10 && y >= scrollTopY && y < scrollBotY {
				maxS := levelMaxStart(lv)
				span := max(1, scrollBotY-scrollTopY)
				pos := (y - scrollTopY) * maxS / span
				lv.start = min(maxS, max(0, pos))
				clampLevelY(lv)
				menuCommitDepth(d, lv)
				return true
			}
			n := levelHitRaw(lv, x, y)
			if n < 0 {
				// Click on separator/padding/scrollbar inside menu: keep menu open.
				return true
			}
			st := menuLevelStyle(lv.items, lv.meta, n)
			if menuItemNonInteractive(st) {
				// P6B-13: disabled/subtitle items ignore click and keep menu open.
				return true
			}
			if menuItemHasCascade(st) {
				// P6B-14: clicking a SUBMENU parent opens/keeps submenu open instead of closing.
				openSubmenuAt(d, n, false)
				return true
			}
			act := lv.items[n].action
			if st.keepOpen {
				if act != nil {
					act()
				}
				refreshSubmenuLevel(d)
				return true
			}
			closeMenu()
			if act != nil {
				act()
			}
			return true
		}
		closeMenu()
		return true
	}
	if sheet != nil {
		sheet.click(x, y)
		return true
	}
	if social != nil {
		social.click(x, y)
		return true
	}
	if shortcutsModalOpen() {
		shortcutsModalClick(x, y)
		return true
	}
	if settingsModalOpen() {
		settingsModalClick(x, y)
		return true
	}
	if bizOverlayOpen() {
		bizModalClick(x, y)
		return true
	}
	if todoModalOpen() {
		todoModalClick(x, y)
		return true
	}
	if bankCardPopoverOpen() {
		if bankCardPopoverClick(x, y) {
			return true
		}
	}
	if zcloudPopoverOpen() {
		if zcloudPopoverClick(x, y) {
			if !zcloudPopoverOpen() && navPopover == "zcloud" {
				navPopover = ""
			}
			return true
		}
		if navPopover == "zcloud" {
			navPopover = ""
		}
	}
	if bizToolsPopoverOpen() {
		if bizToolsPopoverClick(x, y) {
			if !bizToolsPopoverOpen() && navPopover == "tools" {
				navPopover = ""
			}
			return true
		}
		if navPopover == "tools" {
			navPopover = ""
		}
	}
	if userStatusPopoverOpen() {
		if userStatusPopoverClick(x, y) {
			if !userStatusPopoverOpen() && navPopover == "self" {
				navPopover = ""
			}
			return true
		}
	}
	if searchInChat && y >= top && y < top+55 && x >= split()-342 {
		switch {
		case x > split()-50:
			closeChatSearch()
		case x > split()-75:
			findNext(-1)
		case x > split()-108:
			findNext(1)
		case x > split()-140:
			openCalendar()
		default:
			focus = "find"
		}
		return true
	}
	return false
}
func copyText(s string) bool {
	if api.SetClipboardText != nil && api.SetClipboardText(strings.ReplaceAll(s, "\x00", "")) == 0 {
		notice("Đã sao chép")
		return true
	}
	notice("Không thể sao chép")
	return false
}
func clipboard() string {
	if api.GetClipboardText == nil {
		return ""
	}
	ptr := api.GetClipboardText()
	if ptr == nil {
		return ""
	}
	if api.Free != nil {
		defer api.Free(ptr)
	}
	var b []byte
	for i := 0; i < 65536; i++ {
		c := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), i))
		if c == 0 {
			break
		}
		b = append(b, c)
	}
	return strings.ToValidUTF8(string(b), "")
}

// openTextInputContextMenu opens the uniform iconless upstream text-input
// context menu (Cắt / Sao chép / Dán / Chọn tất cả) with proper disabled flags
// via menuBuilder/popupStyled (cross-wave contract for 6B-1, P6B-16).
func openTextInputContextMenu(target string, x, y int, hasSel, hasText, hasClip, readOnly bool, onCut, onCopy, onPaste, onSelectAll func()) {
	var b menuBuilder
	cutDisabled := readOnly || !hasSel || onCut == nil
	copyDisabled := !hasSel || onCopy == nil
	pasteDisabled := readOnly || !hasClip || onPaste == nil
	selAllDisabled := !hasText || onSelectAll == nil

	if cutDisabled {
		b.addDisabled("", "Cắt", nil)
	} else {
		b.add("", "Cắt", onCut)
	}
	if copyDisabled {
		b.addDisabled("", "Sao chép", nil)
	} else {
		b.add("", "Sao chép", onCopy)
	}
	if pasteDisabled {
		b.addDisabled("", "Dán", nil)
	} else {
		b.add("", "Dán", onPaste)
	}
	if selAllDisabled {
		b.addDisabled("", "Chọn tất cả", nil)
	} else {
		b.add("", "Chọn tất cả", onSelectAll)
	}
	popupStyled(x, y, b.items)
	menuKindTag = "input:" + target
}

func clipboardHasText() bool {
	return clipboard() != ""
}

func sanitizeSingleLinePaste(s string) string {
	return strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(s)
}

func openPlainStringInputContextMenu(target string, x, y int, dst *string, maxLen int, onChange func()) {
	if dst == nil {
		return
	}
	hasText := *dst != ""
	hasClip := clipboardHasText()
	openTextInputContextMenu(
		target, x, y,
		hasText, hasText, hasClip, false,
		func() {
			if *dst != "" && copyText(*dst) {
				*dst = ""
				if onChange != nil {
					onChange()
				}
			}
		},
		func() {
			if *dst != "" {
				copyText(*dst)
			}
		},
		func() {
			p := sanitizeSingleLinePaste(clipboard())
			if p == "" || !utf8.ValidString(p) || strings.ContainsRune(p, 0) {
				return
			}
			if maxLen > 0 && len(*dst)+len(p) > maxLen {
				notice("Nội dung quá dài")
				return
			}
			*dst += p
			if onChange != nil {
				onChange()
			}
		},
		func() {
			if *dst != "" {
				copyText(*dst)
			}
		},
	)
}

func openSheetInputContextMenu(x, y int) bool {
	if sheet == nil || sheet.secret {
		return false
	}
	r, ok := sheet.textInputRect()
	if !ok || x < int(r.X)-12 || x >= int(r.X+r.W)+12 || y < int(r.Y)-10 || y >= int(r.Y+r.H)+10 {
		return false
	}
	d := sheet
	e := d.entryEditor()
	hasSel := e.anchor != e.head
	hasText := d.input != ""
	hasClip := clipboardHasText()
	openTextInputContextMenu(
		"sheet", x, y,
		hasSel, hasText, hasClip, false,
		func() {
			if sheet == d {
				d.entryEditor().key('x', true, false)
				d.applyEntry()
			}
		},
		func() {
			if sheet == d {
				d.entryEditor().key('c', true, false)
			}
		},
		func() {
			if sheet == d {
				if p := sanitizeSingleLinePaste(clipboard()); p != "" {
					d.typeText(p)
				}
			}
		},
		func() {
			if sheet == d {
				d.entryEditor().key('a', true, false)
			}
		},
	)
	return true
}

func openSocialInputContextMenu(x, y int) bool {
	if social == nil {
		return false
	}
	r, ok := social.textInputRect()
	if !ok || x < int(r.X)-12 || x >= int(r.X+r.W)+12 || y < int(r.Y)-10 || y >= int(r.Y+r.H)+10 {
		return false
	}
	d := social
	var dst *string
	switch {
	case d.mode == "profile-edit":
		dst = &d.editName
	case d.field == "note":
		dst = &d.note
	case d.field == "title":
		dst = &d.title
	default:
		dst = &d.query
	}
	hasText := *dst != ""
	hasSel := hasText && d.allSelected
	hasClip := clipboardHasText()
	openTextInputContextMenu(
		"social", x, y,
		hasSel || hasText, hasText, hasClip, false,
		func() {
			if social == d && *dst != "" && copyText(*dst) {
				*dst = ""
				d.allSelected = false
			}
		},
		func() {
			if social == d && *dst != "" {
				copyText(*dst)
			}
		},
		func() {
			if social == d {
				if p := clipboard(); p != "" {
					d.input(p, true)
				}
			}
		},
		func() {
			if social == d && *dst != "" {
				d.allSelected = true
			}
		},
	)
	return true
}

func openContactsSearchContextMenu(x, y int) bool {
	if currentNavTab() != TabContacts {
		return false
	}
	r, ok := contactsWorkspace.textInputRect()
	if !ok || x < int(r.X)-12 || x >= int(r.X+r.W)+12 || y < int(r.Y)-10 || y >= int(r.Y+r.H)+10 {
		return false
	}
	focus = "contact-search"
	cur := contactsWorkspace.activeQuery()
	hasText := cur != ""
	hasClip := clipboardHasText()
	openTextInputContextMenu(
		"contact-search", x, y,
		hasText, hasText, hasClip, false,
		func() {
			if s := contactsWorkspace.activeQuery(); s != "" && copyText(s) {
				contactsWorkspace.setActiveQuery("")
			}
		},
		func() {
			if s := contactsWorkspace.activeQuery(); s != "" {
				copyText(s)
			}
		},
		func() {
			if p := sanitizeSingleLinePaste(clipboard()); p != "" {
				contactsWorkspace.typeText(p)
			}
		},
		func() {
			if s := contactsWorkspace.activeQuery(); s != "" {
				copyText(s)
			}
		},
	)
	return true
}

// openFilterLabelContextMenu opens upstream FILTER_LABEL right-click menu for a
// filter label chip, including the account-gated broadcast shortcut.
func openFilterLabelContextMenu(labelID string, x, y int) {
	key := strings.TrimSpace(labelID)
	if key == "" {
		return
	}
	var acctLabel model.Label
	hasAcct := false
	if groups != nil {
		if l, ok := groups.accountLabelByKey(key); ok {
			acctLabel, hasAcct = l, true
		} else if id, err := strconv.Atoi(strings.TrimPrefix(key, "label:")); err == nil && id > 0 {
			if l, ok := groups.accountLabelByID(id); ok {
				acctLabel, hasAcct = l, true
			}
		}
	}
	labelName := key
	if hasAcct {
		if t := resolveLabelText(acctLabel); t != "" {
			labelName = t
		}
	}

	var b menuBuilder
	b.add("", "Thêm hội thoại vào phân loại", func() {
		if online != nil && hasAcct {
			labelConversationsSheet(acctLabel.ID, -1)
			return
		}
		if online != nil || live {
			manageAccountLabels(-1)
			return
		}
		labelMenu(-1)
	})
	if hasAcct && broadcastLabelAllowed(currentBroadcastConfig(), labelName) {
		b.add("Broadcast_24_Line", "Gửi tin đồng thời", func() { openBroadcastForLabel(acctLabel.ID) })
	}
	b.add("", "Đặt lại tên phân loại", func() {
		if online != nil && hasAcct {
			lid := acctLabel.ID
			curName := labelName
			form("Đặt lại tên phân loại", "Nhập tên thẻ phân loại", curName, "Lưu", nil, func(raw string) {
				nextName, err := validateLabelName(raw, groups.accountLabels(), lid)
				if err != nil {
					if sheet != nil {
						sheet.status = friendlyErrorVN(err, "Tên phân loại không hợp lệ")
					}
					return
				}
				ver, hasVer, ok := currentLabelVersion(sheet)
				if !ok {
					return
				}
				cur := cloneAccountLabels(groups.accountLabels())
				runLabelMutation(sheet, "Đặt lại tên phân loại", curName+" → "+nextName, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
					return renameAccountLabel(ctx, c, cur, ver, hasVer, lid, nextName)
				}, func() { dismissSheet() })
			})
			return
		}
		if online != nil || live {
			manageAccountLabels(-1)
			return
		}
		notice("Chế độ mẫu không hỗ trợ đổi tên thẻ phân loại")
	})
	b.sep()
	b.addDanger("", "Xóa phân loại này", func() {
		if online != nil && hasAcct {
			lid := acctLabel.ID
			curName := labelName
			d := newSheet("Xóa phân loại", nil)
			ver, hasVer, ok := currentLabelVersion(d)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			runLabelMutation(d, "Zalo - Xác nhận gỡ bỏ", "Khi xóa các hội thoại trong mục này cũng sẽ bị gỡ phân loại. Bạn có chắc muốn xóa phân loại \""+curName+"\"?", func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return deleteAccountLabels(ctx, c, cur, ver, hasVer, []int{lid})
			}, func() {
				if groups != nil && groups.label == labelKey(acctLabel) {
					groups.label = ""
					groups.filter()
				}
				dismissSheet()
			})
			return
		}
		confirm("Zalo - Xác nhận gỡ bỏ", "Bạn có chắc muốn xóa phân loại \""+labelName+"\"?", func() {
			if groups != nil {
				if groups.label == key {
					groups.label = ""
				}
				groups.filter()
			}
			notice("Đã gỡ bộ lọc phân loại " + labelName)
		})
	})
	popupStyled(x, y, b.items)
	menuKindTag = "filter-label"
}

func openContext(x, y int) {
	// P-09: right-clicking inside an already-open menu dismisses it cleanly without
	// falling through to open a menu on obscured elements underneath.
	if len(menuItems) > 0 && menuPointInAnyLevel(x, y) {
		closeMenu()
		return
	}
	if modalTitle != "" ||
		shortcutsModalOpen() || todoModalOpen() || bizOverlayOpen() || anyWave5PopoverOpen() {
		return
	}
	if mainPhotoOverlayOpen() {
		photoViewerRightClick(x, y)
		return
	}
	if settingsModalOpen() {
		if r, ok := settingsModalActiveTextRect(); ok && x >= int(r.X)-12 && x < int(r.X+r.W)+12 && y >= int(r.Y)-10 && y < int(r.Y+r.H)+10 {
			if dst := settingsUI.activeStringField(); dst != nil {
				openPlainStringInputContextMenu("settings", x, y, dst, 160, nil)
			}
		}
		return
	}
	if sheet != nil {
		openSheetInputContextMenu(x, y)
		return
	}
	if social != nil {
		openSocialInputContextMenu(x, y)
		return
	}
	if panelOverlay() {
		return
	}
	closeMenu()

	// Sidebar Search input right-click (P6B-16) — works across Messages & Contacts tabs.
	if !isPopoutChatRenderTarget() {
		shell := computeShellLayout(W, H, infoOpen)
		if shell.SearchField.W > 0 && shell.SearchField.contains(x, y) {
			focus = "search"
			openPlainStringInputContextMenu("search", x, y, &query, 120, func() {
				searchPreedit = ""
				offset = 0
				if groups != nil {
					groups.filter()
				}
				if globalSearch.active {
					globalSearch.recompute(true)
				}
			})
			return
		}

		if currentNavTab() == TabContacts {
			if openContactsSearchContextMenu(x, y) {
				return
			}
			if x >= navEnd && y >= titleH+contactHeaderH {
				contactsWorkspace.clickAt(x, y, true)
			}
			return
		}
		if isFullWidthNavTab(currentNavTab()) {
			return
		}
	}
	cl := chatLeft()
	if selectedBlocked() && x >= cl {
		return
	}
	if groups == nil {
		return
	}
	if !isPopoutChatRenderTarget() {
		if i := rowAt(x, y); i >= 0 {
			threadMenu(i, x, y)
			return
		}
	}
	if len(people) == 0 || selected < 0 || selected >= len(groups.rows) {
		return
	}
	chatTopY := mainContentTopY() + headerH
	if x < cl || x >= split() || y < chatTopY {
		return
	}
	// In-Chat Find input right-click (P6B-16) — intercept BEFORE message bubbles!
	if searchInChat && y >= top && y < top+55 && x >= split()-342 && x < split()-140 {
		focus = "find"
		openPlainStringInputContextMenu("find", x, y, &findText, 120, func() {
			findPreedit = ""
		})
		return
	}
	if groups.picking() {
		var b menuBuilder
		for _, btn := range groups.selection.buttons() {
			if btn.disabled {
				b.addDisabled(btn.icon, btn.label, btn.pick)
			} else if btn.danger {
				b.addDanger(btn.icon, btn.label, btn.pick)
			} else {
				b.add(btn.icon, btn.label, btn.pick)
			}
		}
		b.sep()
		b.add("Close_24_Line", "Bỏ chọn tất cả", func() { groups.selection = nil })
		popupStyled(x, y, b.items)
		return
	}
	if timelinePinRightClick(x, y) {
		return
	}
	for _, h := range hits {
		if x >= h.x && y >= h.y && x < h.x+h.w && y < h.y+h.h {
			messageMenu(h.m, x, y)
			return
		}
	}
	// P6B-16: strictly exclude Emoji/Send right buttons (x < split()-100).
	if y >= H-composerInputHeight() && x < split()-100 && !composerReadOnly() {
		e := currentDraft()
		focus = "draft"
		hasSel := e.anchor != e.head
		hasText := e.end() > 0
		hasClip := clipboardHasText()
		openTextInputContextMenu(
			"draft", x, y,
			hasSel, hasText, hasClip, false,
			func() { e.copySelection(true) },
			func() { e.copySelection(false) },
			pasteDraft,
			func() { e.key('a', true, false) },
		)
	}
}

func formatAutoDeleteLabel(ttlMS int64) string {
	switch {
	case ttlMS <= 0:
		return "Tắt"
	case ttlMS%86400000 == 0:
		return fmt.Sprintf("%d ngày", ttlMS/86400000)
	case ttlMS%3600000 == 0:
		return fmt.Sprintf("%d giờ", ttlMS/3600000)
	default:
		return fmt.Sprintf("%d phút", max(1, ttlMS/60000))
	}
}

func autoDeleteMenu(i, x, y int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || i >= len(people) {
		return
	}
	r := groups.rows[i]
	if r.Left {
		notice("Bạn đã rời nhóm này")
		return
	}
	id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
	name := people[i].name
	policy := policyForThread(r.ID)
	var b menuBuilder
	for _, opt := range []struct {
		hours int64
		label string
	}{
		{0, "Tắt"},
		{1, "1 giờ"},
		{24, "1 ngày"},
		{168, "7 ngày"},
		{336, "14 ngày"},
		{720, "30 ngày"},
	} {
		ttlMS := opt.hours * 3600000
		st := menuItemStyle{checked: policy.KnownPrivacy && policy.AutoDeleteMS == ttlMS}
		b.push("Clock_24_Line", opt.label, func() {
			if local != nil {
				local.savePref("auto_delete/"+r.ID.String(), strconv.FormatInt(ttlMS, 10))
				setAutoDeletePolicy(r.ID, ttlMS)
				notice("Tin nhắn tự xóa: " + opt.label)
				return
			}
			if online == nil {
				return
			}
			d := newSheet("Tin nhắn tự xóa", nil)
			writeAction(d, "Tin nhắn tự xóa", name+"\n"+opt.label+" · Áp dụng cho cuộc trò chuyện", func(ctx context.Context, c *zalo.Client) error {
				_, e := c.Conv.UpdateAutoDelete(ctx, zalo.AutoDeleteReq{ThreadID: id, IsGroup: !r.Direct, TTL: ttlMS})
				return e
			}, func() {
				setAutoDeletePolicy(r.ID, ttlMS)
				notice("Tin nhắn tự xóa: " + opt.label)
			})
		}, st)
	}
	popupStyled(x, y, b.items)
}

func toggleBlockSharingAction(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || i >= len(people) {
		return
	}
	r := groups.rows[i]
	if r.Left {
		notice("Bạn đã rời nhóm này")
		return
	}
	policy := policyForThread(r.ID)
	if !r.Direct && policy.KnownGroup && policy.Role != roleLeader {
		notice("Chỉ trưởng nhóm mới có thể thay đổi Chặn chia sẻ")
		return
	}
	next := !policy.BlockSharing
	label := "Bật chặn chia sẻ"
	if !next {
		label = "Tắt chặn chia sẻ"
	}
	name := people[i].name
	if local != nil {
		confirm(label, name, func() {
			local.savePref("block_sharing/"+r.ID.String(), strconv.FormatBool(next))
			setBlockSharingPolicy(r.ID, next)
			notice("Đã cập nhật Chặn chia sẻ")
		})
		return
	}
	if online == nil {
		return
	}
	id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
	d := newSheet("Chặn chia sẻ", nil)
	writeAction(d, label, name, func(ctx context.Context, c *zalo.Client) error {
		_, e := c.Conv.UpdateBlockSharing(ctx, zalo.BlockSharingReq{ThreadID: id, IsGroup: !r.Direct, Enabled: next})
		return e
	}, func() {
		setBlockSharingPolicy(r.ID, next)
		notice("Đã cập nhật Chặn chia sẻ")
	})
}

func openThreadAliasEditor(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || i >= len(people) || !groups.rows[i].Direct {
		return
	}
	r := groups.rows[i]
	id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
	name := people[i].name
	form("Đặt tên gợi nhớ", "Nhập tên gợi nhớ (để trống để xóa)", name, "Lưu", nil, func(alias string) {
		alias = strings.TrimSpace(alias)
		if len([]rune(alias)) > 80 {
			if sheet != nil {
				sheet.status = "Nhập tối đa 80 ký tự"
			}
			return
		}
		if local != nil {
			if alias == "" {
				if sheet != nil {
					sheet.status = "Nhập từ 1 đến 80 ký tự"
				}
				return
			}
			if local.exec("UPDATE threads SET name=? WHERE id=?", alias, i) {
				local.reload()
				dismissSheet()
			}
			return
		}
		if online == nil || sheet == nil {
			return
		}
		if alias == "" {
			writeAction(sheet, "Xóa tên gợi nhớ", name, func(ctx context.Context, c *zalo.Client) error {
				return c.Alias.Remove(ctx, id)
			}, nil)
			return
		}
		writeAction(sheet, "Đặt tên gợi nhớ", name+" → "+alias, func(ctx context.Context, c *zalo.Client) error {
			return c.Alias.Update(ctx, id, alias)
		}, func() {
			if groups != nil && groups.store != nil {
				groups.store.Describe("u"+id, alias, 0)
			}
		})
	})
}

func deleteConversationAction(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || i >= len(people) {
		return
	}
	r := groups.rows[i]
	name := people[i].name
	if local != nil {
		confirmDanger("Xóa hội thoại", "Bạn có muốn xóa lịch sử trò chuyện với "+name+"?", "Xóa", nil, func() {
			local.exec("DELETE FROM messages WHERE cid=?", i)
			local.exec("UPDATE threads SET unread=0 WHERE id=?", i)
			groups.resetScroll()
			local.reload()
		})
		return
	}
	if online == nil {
		return
	}
	confirmConversationDeletion(i, r, name)
}

func removeFriendAction(uid model.ID, name string) {
	uid = normalizeHeaderUID(uid)
	if uid == "" {
		return
	}
	confirm("Xóa bạn", "Bạn có chắc muốn xóa "+name+" khỏi danh sách bạn bè?", func() {
		if online == nil || online.c == nil || online.ctx == nil {
			if groups != nil && groups.store != nil {
				groups.store.RemoveFriend(uid)
				groups.refresh()
			}
			notice("Đã xóa " + name + " khỏi danh sách bạn bè")
			return
		}
		c, baseCtx := online.c, online.ctx
		go func() {
			ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
			err := c.Friend.Remove(ctx, uid)
			cancel()
			runOnSDLThread(func() {
				if err != nil {
					notice("Không thể xóa bạn")
					return
				}
				if groups != nil && groups.store != nil {
					groups.store.RemoveFriend(uid)
					groups.refresh()
				}
				notice("Đã xóa " + name + " khỏi danh sách bạn bè")
			})
		}()
	})
}

func toggleThreadAccountLabelInline(slot int, label model.Label) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) {
		return
	}
	row := groups.rows[slot]
	convKey := labelConversation(row.ID)
	assigned := slices.Contains(label.Conversations, convKey)
	add, remove := []string{convKey}, []string{}
	if assigned {
		add, remove = remove, add
	}
	if online == nil || online.c == nil || online.ctx == nil {
		// Optimistic local snapshot update when offline/unit-tested.
		cur := cloneAccountLabels(groups.accountLabels())
		for idx := range cur {
			if cur[idx].ID == label.ID {
				cur[idx].Conversations = applyConversationDelta(cur[idx].Conversations, add, remove)
				break
			}
		}
		applyAccountLabelSnapshot(accountLabelSnapshot{labels: cur})
		return
	}
	n := online
	cur := cloneAccountLabels(groups.accountLabels())
	ver, hasVer := n.labels.version, n.labels.hasVersion
	c, baseCtx := n.c, n.ctx
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		snap, err := assignAccountLabel(ctx, c, cur, ver, hasVer, label.ID, add, remove)
		cancel()
		runOnSDLThread(func() {
			if online != n {
				return
			}
			if err != nil {
				notice("Không cập nhật được thẻ phân loại")
				return
			}
			applyAccountLabelSnapshot(snap)
			for d := 1; d <= len(menuSubStack); d++ {
				refreshSubmenuLevel(d)
			}
		})
	}()
}

// buildThreadLabelSubmenu builds upstream FCc4 Phân loại hover submenu:
// colored Tag_24_Filled icons + right Check_24_Line + sticky dockBot Quản lý thẻ phân loại.
func buildThreadLabelSubmenu(slot int) []styledMenuEntry {
	if groups == nil || slot < 0 || slot >= len(groups.rows) {
		return nil
	}
	row := groups.rows[slot]
	var b menuBuilder
	acct := groups.accountLabels()
	if (online != nil || live) && len(acct) > 0 {
		convKey := labelConversation(row.ID)
		for _, l := range acct {
			lbl := l
			text := resolveLabelText(lbl)
			if lbl.ID <= 0 || text == "" {
				continue
			}
			col := parseLabelColor(lbl.Color)
			if col == 0 {
				col = theme.accent
			}
			checked := slices.Contains(lbl.Conversations, convKey)
			b.push("Tag_24_Filled", text, func() {
				toggleThreadAccountLabelInline(slot, lbl)
			}, menuItemStyle{
				iconColor:          col,
				checked:            checked,
				trailingEmptySpace: true,
				keepOpen:           true,
			})
		}
	} else {
		o := personal()
		cur := o.Labels[row.ID]
		for idx, name := range labelNames {
			lblName := name
			col := uint32(0x0068ff)
			if idx < len(labelColors) {
				col = labelColors[idx]
			}
			checked := cur == lblName
			b.push("Tag_24_Filled", lblName, func() {
				p := personal()
				if p.Labels[row.ID] == lblName {
					delete(p.Labels, row.ID)
				} else {
					p.Labels[row.ID] = lblName
				}
				if p.save() {
					if slot >= 0 && slot < len(people) {
						people[slot].tag = labelColor(p.Labels[row.ID])
					}
					if groups != nil {
						groups.filter()
					}
				}
			}, menuItemStyle{
				iconColor:          col,
				checked:            checked,
				trailingEmptySpace: true,
				keepOpen:           true,
			})
		}
	}
	b.addDockBot("", "Quản lý thẻ phân loại", menuItemStyle{}, func() {
		if online != nil || live {
			manageAccountLabels(slot)
		} else {
			labelMenu(slot)
		}
	})
	return b.items
}

// threadMenu renders the slim upstream iconless Conversation Context Menu (P6B-17, z/gZ):
// top-level rows are iconless with cascading hover submenus for Phân loại and Tắt thông báo.
func threadMenu(i, x, y int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || i >= len(people) {
		return
	}
	r := groups.rows[i]
	name := people[i].name
	cloud := isCloudThread(r.ID)
	isOA := isThreadOARow(r)
	isComm := !r.Direct && (r.IsCommunity || isCommunityThread(r.ID))
	hidden := online != nil && online.hidden.ready && online.hidden.snapshot.Threads[r.ID]
	peerUID := normalizeHeaderUID(r.ID)
	var b menuBuilder

	// Section 1: View info, Open in separate window & Pin conversation (all iconless)
	if !cloud && (local != nil || online != nil) {
		b.add("", "Xem thông tin", func() {
			if r.Direct {
				openPeerProfile(i)
			} else {
				choose(i)
				openRightPanelScreen(rpGeneral)
			}
		})
	}
	if !hidden && !r.Left {
		tid := r.ID
		b.add("", "Mở cửa sổ riêng", func() {
			openPopoutChat(tid)
		})
	}
	if r.Pinned {
		b.add("", "Bỏ ghim hội thoại", func() { pinConversation(i) })
	} else if !hidden && !r.Left {
		b.add("", "Ghim hội thoại", func() { pinConversation(i) })
	}

	b.sep()

	// Section 2: Priority / Other tab, Phân loại hover submenu, Mark unread/read, Alias
	if (local != nil || online != nil) && !hidden && !r.Left {
		other := !groups.otherChat(r.ID)
		moveLabel := "Chuyển sang mục Ưu tiên"
		if other {
			moveLabel = "Chuyển sang mục Khác"
		}
		b.add("", moveLabel, func() { moveChat(i, other) })
		b.addSubmenuLazy("", "Phân loại", func() { labelMenu(i) }, func() []styledMenuEntry {
			return buildThreadLabelSubmenu(i)
		})
	}
	if !hidden && !cloud && !isOA {
		mark := "Đánh dấu chưa đọc"
		if r.Unread > 0 {
			mark = "Đánh dấu đã đọc"
		}
		b.add("", mark, func() {
			if local != nil {
				local.exec("UPDATE threads SET unread=? WHERE id=?", boolInt(r.Unread == 0), i)
				local.reload()
			} else if online != nil {
				action := "markRead"
				if r.Unread == 0 {
					action = "markUnread"
				}
				online.submit(operation{action: action, id: r.ID, direct: r.Direct, received: r.Received})
			} else if groups != nil && groups.store != nil {
				groups.store.Mark(i, r.Unread == 0)
				groups.refresh()
			}
		})
	}
	if r.Direct && !cloud && !isOA && (!live || r.Friend) && (local != nil || online != nil) {
		b.add("", "Đặt tên gợi nhớ", func() { openThreadAliasEditor(i) })
	}

	b.sep()

	// Section 3: Add to group, Tắt thông báo hover submenu / Bật thông báo, Hide chat
	if (local != nil || online != nil) && !r.Left {
		if r.Direct && !cloud && !isOA && (!live || r.Friend) && online != nil {
			b.add("", "Thêm vào nhóm", func() { multiInvitePeer(peerUID, name, nil) })
		}
		if !cloud {
			muted := r.Muted
			if local == nil && online != nil {
				muted = online.isMuted(r.ID)
			}
			if muted {
				b.add("", "Bật thông báo", func() { unmuteConversationNow(i) })
			} else {
				b.addSubmenuLazy("", "Tắt thông báo", func() { muteMenu(i, x, y) }, func() []styledMenuEntry {
					return buildMuteSubmenu(i)
				})
			}
		}
		if online != nil && !cloud {
			if hidden {
				b.add("", "Bỏ ẩn trò chuyện", hiddenConversations)
			} else {
				b.add("", "Ẩn trò chuyện", func() { hideConversation(i, nil) })
			}
		}
	}

	// Section 4: Delete conversation (danger), Contact/Group/OA moderation & Report
	if !cloud && (local != nil || online != nil) {
		b.sep()
		b.addDanger("", "Xóa hội thoại", func() { deleteConversationAction(i) })

		b.sep()
		if r.Direct && isOA {
			if isPeerBlocked(peerUID) || r.Blocked {
				b.add("", "Bỏ chặn OA", func() { toggleBlockOAAction(i, peerUID, name, false) })
			} else {
				b.add("", "Chặn tin nhắn từ OA", func() { toggleBlockOAAction(i, peerUID, name, true) })
			}
		} else if r.Direct {
			if isPeerBlocked(peerUID) || r.Blocked {
				b.add("", "Bỏ chặn", func() { unblockPeerFromBanner(i, peerUID, name) })
			} else {
				b.add("", "Chặn người này", func() { blockPeerFromBanner(i, peerUID, name) })
			}
			showUnfriend := r.Friend || !live || (groups.store == nil && !r.Blocked)
			if showUnfriend {
				b.addDanger("", "Xóa bạn", func() { removeFriendAction(peerUID, name) })
			}
		} else if !r.Left && online != nil {
			leaveTitle := "Rời nhóm"
			if isComm {
				leaveTitle = "Rời cộng đồng"
			}
			b.addDanger("", leaveTitle, func() {
				beginGroupDeparture(r.ID)
			})
		}
		b.add("", "Báo xấu", func() {
			if r.Direct {
				openBannerReportFlow(peerUID, name)
			} else {
				openBannerReportFlow(r.ID, name)
			}
		})
	}

	popupStyled(x, y, b.items)
	menuKindTag = "thread"
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
func pinConversation(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	if local != nil {
		local.exec("UPDATE threads SET pinned=1-pinned WHERE id=?", i)
		local.reload()
	} else if online != nil {
		r := groups.rows[i]
		action := "threadPin"
		if r.Pinned {
			action = "threadUnpin"
		}
		online.submit(operation{action: action, id: r.ID, direct: r.Direct, pinTab: tabIndex(groups.otherChat(r.ID))})
	} else {
		r := groups.rows[i]
		groups.store.Pin(r.ID, !r.Pinned)
		groups.refresh()
		notice("Đã cập nhật ghim trên máy")
	}
}
func muteConversation(i int) {
	if local != nil {
		var seconds int64 = -1
		if groups.rows[i].Muted {
			seconds = 0
		}
		if local.setMute(i, seconds) != nil {
			notice("Không lưu được cài đặt thông báo")
			return
		}
		local.reload()
	}
}

func messageKind(m inbox.Message) model.MsgType {
	if m.Recalled {
		return model.MsgTypeUndo
	}
	if m.Image > 0 {
		return model.MsgTypePhoto
	}
	t := m.Card().Type
	if t == inbox.MsgTypePhotoGroup {
		return model.MsgTypePhoto
	}
	return t
}

func isMessageExpired(m inbox.Message, now int64) bool {
	return m.Expires > 0 && now >= m.Expires || m.Text == "Tin nhắn đã hết hạn"
}

func isCallMessage(m inbox.Message) bool {
	c := m.Card()
	if c.Call != nil {
		return true
	}
	switch c.Action {
	case "recommened.misscall", "recommened.calling", "recommened.calltime", "recommened.receivecall":
		return true
	}
	t := strings.ToLower(string(c.Type))
	return t == "chat.call" || strings.HasPrefix(t, "call.")
}

func isSystemOrSpecialCard(m inbox.Message) bool {
	c := m.Card()
	if c.SystemEvent != nil || c.Poll != nil || c.Reminder != nil || c.NotePin != nil || c.Template != nil || c.PollID != "" {
		return true
	}
	t := strings.ToLower(string(c.Type))
	if c.TopicID != "" && c.Type != model.MsgTypeText {
		return true
	}
	switch t {
	case "group.event", "group.poll", "group.note", "group.pin", "group.topic",
		"chat.group", "chat.info", "chat.oa", "chat.ecard", "chat.poll",
		"chat.reminder", "chat.todo", "chat.todo.done", "chat.zinstant",
		"chat.list.action", "chat.webcontent", "chat.webcontent.v2",
		"chat.kick.group", "chat.disband.group", "chat.delete.everyone":
		return true
	}
	for _, kw := range []string{"zinstant", "ecard", "group.noti", "group.event", "chat.oa", "chat.poll", "chat.reminder", "chat.todo"} {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

func canSelectMessage(m inbox.Message, now int64) bool {
	if m.ID == "" || m.Recalled || isMessageExpired(m, now) || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return false
	}
	switch messageKind(m) {
	case model.MsgTypeText, model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeFile,
		model.MsgTypeVoice, model.MsgTypeSticker, model.MsgTypeGIF, model.MsgTypeLink,
		model.MsgTypeContact, model.MsgTypeLocation:
		return true
	}
	return false
}

func messageCaption(m inbox.Message) string {
	c := m.Card()
	for _, cand := range []string{c.Caption, c.Description, c.Title} {
		cand = strings.TrimSpace(cand)
		if cand != "" && cand != "[Hình ảnh]" && cand != "[Video]" && cand != "[GIF]" {
			return cand
		}
	}
	return ""
}

func messageQuoteTargetID(m inbox.Message) string {
	d := m.Details()
	if d.QuoteID != "" {
		return d.QuoteID
	}
	if d.Quote != nil && !d.Quote.GlobalMsgID.IsEmpty() {
		return d.Quote.GlobalMsgID.String()
	}
	return ""
}

func contactCardPhone(m inbox.Message) string {
	if c := m.Card(); c.Contact != nil && c.Contact.Phone != "" {
		return c.Contact.Phone
	}
	x := m.Details()
	if len(x.Payload) == 0 {
		return ""
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(x.Payload, &root) != nil {
		return ""
	}
	if p := field(root, "phone", "phoneNumber"); p != "" {
		return p
	}
	if desc := field(root, "description", "desc"); strings.HasPrefix(desc, "{") {
		var nested map[string]json.RawMessage
		if json.Unmarshal([]byte(desc), &nested) == nil {
			return field(nested, "phone", "phoneNumber")
		}
	}
	return ""
}

func canCopyMessageContent(m inbox.Message, blockShare bool, now int64) (label, value string, ok bool) {
	if blockShare || m.Recalled || isMessageExpired(m, now) || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return "", "", false
	}
	kind := messageKind(m)
	c := m.Card()
	switch kind {
	case model.MsgTypeText:
		if m.Text != "" {
			return "Copy tin nhắn", m.Text, true
		}
	case model.MsgTypeLink:
		link := c.URL
		if link == "" {
			if links := messageLinks(m); len(links) > 0 {
				link = links[0]
			}
		}
		if link != "" {
			return "Copy link", link, true
		}
	case model.MsgTypePhoto, model.MsgTypeVideo:
		if capText := messageCaption(m); capText != "" {
			return "Copy chú thích", capText, true
		}
	case model.MsgTypeContact:
		if phone := contactCardPhone(m); phone != "" {
			return "Copy số " + phone, phone, true
		}
	case model.MsgTypeLocation:
		if addr := strings.TrimSpace(c.Address); addr != "" {
			return "Copy địa chỉ", addr, true
		}
		if c.Title != "" {
			return "Copy địa chỉ", c.Title, true
		}
		if c.HasLocation {
			return "Copy tọa độ", fmt.Sprintf("%.6f, %.6f", c.Latitude, c.Longitude), true
		}
	}
	return "", "", false
}

func canSaveMedia(m inbox.Message, blockShare bool, now int64) bool {
	if m.Recalled || isMessageExpired(m, now) || m.Transient {
		return false
	}
	c := m.Card()
	switch messageKind(m) {
	case model.MsgTypeFile:
		return mediaURL(c.URL)
	case model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeGIF:
		if blockShare {
			return false
		}
		return mediaURL(c.URL) || mediaURL(c.HDURL) || mediaURL(c.AnimURL) || mediaURL(c.Thumbnail)
	}
	return false
}

func canForwardMessage(m inbox.Message, blockShare bool, now int64) bool {
	if blockShare || m.LocalID != "" || m.Recalled || isMessageExpired(m, now) || m.Transient || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return false
	}
	c := m.Card()
	switch messageKind(m) {
	case model.MsgTypeText:
		return (m.Plain || m.Extra == "") && strings.TrimSpace(m.Text) != ""
	case model.MsgTypePhoto:
		return m.Image > 0 || mediaURL(c.URL) || mediaURL(c.HDURL) || mediaURL(c.Thumbnail)
	case model.MsgTypeVideo, model.MsgTypeFile:
		return mediaURL(c.URL) || mediaURL(c.Thumbnail)
	case model.MsgTypeVoice:
		return mediaURL(c.URL) || (c.Voice != nil && mediaURL(c.Voice.URL))
	case model.MsgTypeGIF:
		return mediaURL(c.URL) || mediaURL(c.AnimURL) || mediaURL(c.Thumbnail)
	case model.MsgTypeSticker:
		return (c.Sticker != nil && (c.Sticker.StickerID != "" || mediaURL(c.Sticker.URL))) || mediaURL(c.Thumbnail) || len(m.Details().Payload) > 0
	case model.MsgTypeLink:
		return c.URL != "" || len(messageLinks(m)) > 0
	case model.MsgTypeContact:
		return c.ContactID != "" || (c.Contact != nil && c.Contact.UID != "")
	case model.MsgTypeLocation:
		return c.HasLocation
	}
	return false
}

func canReplyMessage(m inbox.Message, row inbox.Row, policy threadPolicy, now int64) bool {
	if row.Left || m.Recalled || isMessageExpired(m, now) || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return false
	}
	if !row.Direct && policy.KnownGroup && policy.Setting.LockSendMsg != 0 && !isAdminRole(policy.Role) {
		return false
	}
	return canQuote(m)
}

// Match the server message ID first. A pin imported without one must also
// match its sender, since two clients can generate the same client_msg_id.
func pinReferencesMessage(pin, m inbox.Message) bool {
	if pinnedTopicType(pin) != topicKindMessage {
		return false
	}
	if pin.ID != "" && pin.ID != "0" {
		return pin.ID == m.ID
	}
	if pin.ClientID == "" || pin.ClientID == "0" || m.ClientID != pin.ClientID || pin.UID == "" {
		return false
	}
	sender := m.UID
	if m.Self && (sender == "0" || sender == "") && online != nil && online.c != nil {
		sender = online.c.SelfID().String()
	}
	return sender != "" && sender != "0" && sender == pin.UID
}

func messageWithPin(m inbox.Message, row inbox.Row) inbox.Message {
	if groups == nil || selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != row.ID {
		return m
	}
	for _, p := range groups.board {
		if pinReferencesMessage(p, m) {
			m.TopicID, m.Pinned = p.TopicID, true
			break
		}
	}
	return m
}

func canPinMessage(m inbox.Message, row inbox.Row, policy threadPolicy, now int64) (pinned bool, allowed bool) {
	if m.TopicID == "" {
		m = messageWithPin(m, row)
	}
	pinned = m.Pinned || m.TopicID != ""
	if row.Left || row.Blocked || row.Direct && !canManagePinnedTopics(row) || m.Recalled || isMessageExpired(m, now) ||
		m.Transient || isCallMessage(m) || isSystemOrSpecialCard(m) || m.Kind() == inbox.MsgTypePhotoGroup {
		return pinned, false
	}
	if !row.Direct && policy.KnownGroup && policy.Setting.SetTopicOnly != 0 && !isAdminRole(policy.Role) {
		return pinned, false
	}
	if local != nil {
		return pinned, m.ID != ""
	}
	if online == nil {
		return pinned, false
	}
	if pinned {
		return true, m.TopicID != "" && m.TopicID != "0"
	}
	switch messageKind(m) {
	case model.MsgTypeText, model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeFile, model.MsgTypeContact,
		model.MsgTypeVoice, model.MsgTypeSticker, model.MsgTypeGIF, model.MsgTypeLocation, model.MsgTypeLink, model.MsgTypeDoodle:
		return false, m.ID != "" && m.ID != "0" && m.ClientID != "" && (m.UID != "" && m.UID != "0" || m.Self)
	default:
		return false, false
	}
}

func canRecallMessage(m inbox.Message, row inbox.Row, now int64) bool {
	if !m.Self || row.Left || m.Recalled || isMessageExpired(m, now) || m.Transient || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return false
	}
	if m.At > 0 && now-m.At > recallMaxAgeMS {
		return false
	}
	if local != nil {
		return m.ID != ""
	}
	if online != nil {
		return m.ID != "" && m.ClientID != "" && validID(model.ID(m.ID)) && !isCloudThread(row.ID)
	}
	return false
}

func canAdminDeleteMessage(m inbox.Message, row inbox.Row, policy threadPolicy, now int64) bool {
	if row.Direct || row.Left || m.Self || m.Recalled || isMessageExpired(m, now) || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return false
	}
	if !policy.KnownGroup || m.ID == "" {
		return false
	}
	if local == nil && (online == nil || m.ClientID == "") {
		return false
	}
	switch policy.Role {
	case roleLeader:
		return true
	case roleDeputy:
		uid := model.ID(m.UID)
		if uid == "" || uid == policy.CreatorID || slices.Contains(policy.AdminIDs, uid) {
			return false
		}
		return true
	default:
		return false
	}
}

func canDeleteForMe(m inbox.Message) bool {
	if m.ID == "" {
		return false
	}
	if local != nil {
		return true
	}
	return online != nil && m.ClientID != ""
}

// The PC menu labels deleteOnlyMe as Delete in SendToMe. It never sends
// a recall there, even when the item was created by the owner.
func messageDeleteLabel(id model.ID) string {
	if isCloudThread(id) {
		return "Xóa"
	}
	return "Xóa chỉ ở phía tôi"
}

func confirmMessageDelete(row inbox.Row, name string, m inbox.Message, after func()) {
	n := online
	if n == nil || !canDeleteForMe(m) || row.ID == "" {
		return
	}
	body := "Xóa tin này ở phía bạn trong " + name + "?"
	if isCloudThread(row.ID) {
		body = "Bạn có muốn xóa tin nhắn này?"
	}
	op := operation{action: "delete", id: row.ID, direct: row.Direct, m: m, encrypted: row.IsE2EE || row.LastE2EE}
	confirm(messageDeleteLabel(row.ID), body, func() {
		if online != n || n.closed.Load() {
			return
		}
		n.submit(op)
		if after != nil {
			after()
		}
	})
}

func canReactMessage(m inbox.Message, row inbox.Row, now int64) bool {
	if row.Left || m.Recalled || isMessageExpired(m, now) || isCallMessage(m) || isSystemOrSpecialCard(m) {
		return false
	}
	if local != nil {
		return m.ID != ""
	}
	return online != nil && m.ID != "" && m.ClientID != ""
}

func adminDeleteForEveryone(row inbox.Row, m inbox.Message) {
	if local != nil {
		confirm("Xóa cho cả nhóm", "Xóa tin nhắn này khỏi cuộc trò chuyện nhóm?", func() {
			local.exec("UPDATE messages SET body='Tin nhắn đã thu hồi',pinned=0,reaction='',quote='',image_no=-1 WHERE id=?", m.ID)
			local.reload()
		})
		return
	}
	if online == nil {
		return
	}
	name := ""
	if selected >= 0 && selected < len(people) {
		name = people[selected].name
	}
	encrypted := row.IsE2EE || row.LastE2EE || online != nil && online.isE2EE(row.ID)
	d := newSheet("Xóa cho cả nhóm", nil)
	writeAction(d, "Xóa cho cả nhóm", "Xóa tin nhắn của "+m.Sender+" cho tất cả thành viên trong "+name+"?", func(ctx context.Context, c *zalo.Client) error {
		_, e := c.Group.DeleteMsg(ctx, zalo.GroupDeleteMsgReq{
			Encrypted: encrypted,
			GroupID:   row.ID,
			MsgID:     model.ID(m.ID),
			CliMsgID:  m.ClientID,
			OwnerID:   model.ID(m.UID),
			OnlyMe:    0,
		})
		return e
	}, func() {
		if groups != nil && groups.store != nil {
			groups.store.Recall(row.ID, model.ID(m.ID))
		}
		notice("Đã xóa tin nhắn cho cả nhóm")
	})
}

var copyImageToClipboardFn func(m inbox.Message) bool

func rawSelectedTextForMessage(m inbox.Message) string {
	mk := messageStateKey(m)
	if mk == "" || timelineTextSel.msgKey != mk {
		return ""
	}
	return timelineSelectedSubstring()
}

func extractFirstEmail(s string) string {
	for _, tok := range strings.Fields(s) {
		tok = strings.Trim(tok, "()[]<>\"'.,;:!?")
		at := strings.IndexByte(tok, '@')
		if at <= 0 || at >= len(tok)-3 {
			continue
		}
		domain := tok[at+1:]
		dot := strings.LastIndexByte(domain, '.')
		if dot > 0 && dot < len(domain)-1 && !strings.ContainsAny(tok, " \t\r\n") {
			return tok
		}
	}
	return ""
}

func extractFirstPhone(s string) string {
	var best string
	var cur strings.Builder
	digits := 0
	flush := func() {
		if digits >= 9 && digits <= 15 && best == "" {
			best = strings.TrimSpace(cur.String())
		}
		cur.Reset()
		digits = 0
	}
	for _, r := range s {
		if unicode.IsDigit(r) {
			cur.WriteRune(r)
			digits++
		} else if (r == '+' && cur.Len() == 0) || (digits > 0 && (r == '-' || r == '.' || r == ' ')) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return best
}

func downloadedFilePathForMessage(m inbox.Message) string {
	if st := getFileTransfer(messageStateKey(m)); st != nil && strings.TrimSpace(st.localPath) != "" {
		return st.localPath
	}
	c := m.Card()
	if c.URL != "" && !mediaURL(c.URL) {
		if info, err := os.Stat(c.URL); err == nil && !info.IsDir() {
			return c.URL
		}
	}
	return ""
}

func copyMessageImageAction(m inbox.Message) {
	if copyImageToClipboardFn != nil {
		if copyImageToClipboardFn(m) {
			notice("Đã sao chép hình ảnh")
		} else {
			notice("Không thể sao chép hình ảnh")
		}
		return
	}
	if p := downloadedFilePathForMessage(m); p != "" {
		if api.SetClipboardText(strings.ReplaceAll(p, "\x00", "")) == 0 {
			notice("Đã sao chép hình ảnh")
			return
		}
	}
	c := m.Card()
	for _, cand := range []string{c.HDURL, c.URL, c.Thumbnail} {
		if strings.TrimSpace(cand) != "" {
			if api.SetClipboardText(strings.ReplaceAll(cand, "\x00", "")) == 0 {
				notice("Đã sao chép hình ảnh")
				return
			}
		}
	}
	if m.Image > 0 {
		if api.SetClipboardText(fmt.Sprintf("image:%d", m.Image)) == 0 {
			notice("Đã sao chép hình ảnh")
			return
		}
	}
	notice("Không thể sao chép hình ảnh")
}

func openPhotoEditAction(m inbox.Message) {
	if m.Image > 0 && local != nil {
		gallery = m.Image - 1
		notice("Mở ảnh để chỉnh sửa")
		return
	}
	openPhoto(m)
}

func saveMessageToCloudAction(src model.ID, m inbox.Message) {
	if !chatAccess(src) || blockSharingActive(src) || !canForwardMessage(m, false, time.Now().UnixMilli()) {
		notice("Tin nhắn không còn khả dụng để lưu")
		return
	}
	if groups != nil && groups.store != nil {
		list := []inbox.Message{m}
		groups.store.ApplyChanges(callSlot(src), list)
		if !canForwardMessage(list[0], false, time.Now().UnixMilli()) {
			notice("Tin nhắn không còn khả dụng để lưu")
			return
		}
		m = list[0]
	}
	if online != nil && online.c != nil {
		if uid := cloudOfMeUID(online.c); uid != "" {
			cloudRow := inbox.Row{ID: "u" + uid, Direct: true, Name: cloudOfMeTitle}
			if op, _, err := buildForwardOperation(cloudRow, m); err == nil {
				if online.submit(op) {
					notice("Đang lưu vào Cloud của tôi…")
					return
				}
			}
		}
	}
	if local != nil {
		text := strings.TrimSpace(m.Text)
		if text == "" {
			text = strings.TrimSpace(m.Card().Title)
		}
		if text == "" {
			text = "[Tin nhắn]"
		}
		if keepItem(itemFor("saved", text)) {
			notice("Đã lưu vào Cloud của tôi")
			return
		}
	}
	notice("Chưa thể lưu vào Cloud của tôi")
}

func createReminderFromMessageAction(slot int, m inbox.Message) {
	title := strings.TrimSpace(m.Text)
	if title == "" {
		title = messageCaption(m)
	}
	if title == "" {
		title = strings.TrimSpace(m.Card().Title)
	}
	if title == "" {
		title = "Nhắc hẹn"
	}
	if online != nil && groups != nil && slot >= 0 && slot < len(groups.rows) {
		editBoardTopic(slot, boardTopic{
			Kind:  topicKindReminder,
			Title: title,
			Start: reminderQuickTime("in30Minutes", time.Now(), time.Local).UnixMilli(),
		}, nil)
		return
	}
	if local != nil {
		remindItem(-1, itemFor("task", title), nil)
		return
	}
	notice("Chưa kết nối để tạo nhắc hẹn")
}

// buildMessageMoreSubmenu constructs upstream s0Wb Tùy chọn khác hover submenu
// across ALL non-call/non-system message types (P6B-18):
// Giao việc / Lưu vào Cloud của tôi / Tạo nhắc hẹn.
func buildMessageMoreSubmenu(m inbox.Message, row inbox.Row, slot, x, y int) []styledMenuEntry {
	var b menuBuilder
	b.add("AddTodo_24_Line", "Giao việc", func() {
		openTodoEditorForThread(slot, m)
	})
	if !isCloudThread(row.ID) && canForwardMessage(m, blockSharingActive(row.ID), time.Now().UnixMilli()) {
		b.add("Cloud_24_Line", "Lưu vào Cloud của tôi", func() {
			saveMessageToCloudAction(row.ID, m)
		})
	}
	b.add("Reminder_24_Line", "Tạo nhắc hẹn", func() {
		createReminderFromMessageAction(slot, m)
	})
	return b.items
}

func hoveredMessageLinkTarget(m inbox.Message, x, y int) string {
	if h, ok := cardHitAt(x, y); ok && h.action == "link" {
		if target := strings.TrimSpace(h.data); target != "" && (m.ID == "" || h.msg.ID == "" || h.msg.ID == m.ID) {
			return target
		}
	}
	for i := len(timelineTextBoxes) - 1; i >= 0; i-- {
		tb := timelineTextBoxes[i]
		if m.ID != "" && tb.msg.ID != "" && tb.msg.ID != m.ID {
			continue
		}
		for _, sp := range tb.spans {
			if sp.isLink && x >= sp.x && x < sp.x+sp.w && y >= sp.y && y < sp.y+sp.h {
				if target := strings.TrimSpace(sp.linkURL); target != "" {
					return target
				}
			}
		}
	}
	return ""
}

// messageMenu builds the 5-group upstream Zalo PC message context menu (P6B-18).
func messageMenu(m inbox.Message, x, y int) {
	if m.LocalID != "" && online != nil {
		online.pendingMenu(m.LocalID, x, y)
		return
	}
	if m.ID == "" && m.Text == "" {
		return
	}
	now := time.Now().UnixMilli()
	var row inbox.Row
	var rowName string
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		row = groups.rows[selected]
		if selected < len(people) {
			rowName = people[selected].name
		}
	}
	if online != nil && groups != nil && groups.store != nil && row.ID != "" && groups.store.Left(row.ID) {
		row.Left = true
	}
	expired := isMessageExpired(m, now)
	if m.Recalled || expired {
		if !canDeleteForMe(m) {
			return
		}
		var b menuBuilder
		b.addDanger("Trash_24_Line", messageDeleteLabel(row.ID), func() {
			if local != nil {
				confirm("Xóa tin nhắn", "Xóa tin nhắn này khỏi cuộc trò chuyện trên máy?", func() {
					local.exec("DELETE FROM messages WHERE id=?", m.ID)
					local.reload()
				})
			} else if online != nil {
				confirmMessageDelete(row, rowName, m, nil)
			}
		})
		popupStyled(x, y, b.items)
		menuKindTag = "message"
		return
	}

	if online != nil {
		m = messageWithPin(m, row)
	}

	policy := policyForThread(row.ID)
	blockShare := policy.BlockSharing
	kind := messageKind(m)
	c := m.Card()
	slot := selected
	selText := rawSelectedTextForMessage(m)
	var b menuBuilder

	// Group 1: Quick Actions (Trả lời, Trích dẫn, Chia sẻ, Copy variants)
	if (local != nil || online != nil) && canReplyMessage(m, row, policy, now) {
		b.add("Quote_24_Line", "Trả lời", func() {
			if online != nil {
				online.cancelReply()
			}
			replyTo = &m
			focus = "draft"
		})
		if !blockShare && strings.TrimSpace(selText) != "" {
			b.add("PartialQuote_24_Line", "Trích dẫn", func() {
				timelineQuoteSelectedExcerpt()
			})
		}
	}
	if (local != nil || online != nil) && canForwardMessage(m, blockShare, now) {
		b.add("Share_24_Line", "Chia sẻ", func() { forwardMenu(m, x, y) })
	}
	if !blockShare && strings.TrimSpace(selText) != "" {
		excerptSel := selText
		b.add("Copy_24_Line", "Copy nội dung đã chọn", func() { copyText(excerptSel) })
	}
	if kind == model.MsgTypePhoto && !blockShare && !isCallMessage(m) && !isSystemOrSpecialCard(m) &&
		(m.Image > 0 || mediaURL(c.URL) || mediaURL(c.HDURL) || mediaURL(c.Thumbnail)) {
		b.add("Photo_24_Line", "Copy hình ảnh", func() { copyMessageImageAction(m) })
	}
	// The renderer selects one copy target from the element under the
	// pointer. Scanning the entire body would copy an unrelated link or
	// number when the user clicked a different part of the same bubble.
	var target string
	if !blockShare && !m.Recalled && !isMessageExpired(m, now) && !isCallMessage(m) && !isSystemOrSpecialCard(m) {
		target = hoveredMessageLinkTarget(m, x, y)
	}
	if target != "" {
		switch low := strings.ToLower(target); {
		case strings.HasPrefix(low, "mailto:"):
			if email := strings.TrimSpace(target[7:]); email != "" {
				b.add("Copy_24_Line", "Copy email", func() { copyText(email) })
			}
		case strings.HasPrefix(low, "tel:"):
			if phone := strings.TrimSpace(target[4:]); phone != "" {
				b.add("Copy_24_Line", "Copy số "+phone, func() { copyText(phone) })
			}
		default:
			b.add("Copy_24_Line", "Copy link", func() { copyText(target) })
			b.add("Link_24_Line", "Mở bằng trình duyệt", func() { openInlineLinkDirect(target) })
		}
	} else if copyLabel, copyVal, ok := canCopyMessageContent(m, blockShare, now); ok && (strings.TrimSpace(selText) == "" || copyLabel != "Copy tin nhắn") {
		b.add("Copy_24_Line", copyLabel, func() { copyText(copyVal) })
	}

	// Group 2: Translate (promoted top-level Dịch with Translate_24_Line)
	transText := ""
	if !blockShare && !isCallMessage(m) && !isSystemOrSpecialCard(m) {
		switch kind {
		case model.MsgTypeText:
			transText = strings.TrimSpace(m.Text)
		case model.MsgTypePhoto, model.MsgTypeVideo:
			transText = messageCaption(m)
		}
	}
	if transText != "" {
		b.sep()
		tt := transText
		b.add("Translate_24_Line", "Dịch", func() { translateMenu(tt) })
	}

	// Group 3: Common Actions (Ghim, Đánh dấu, Sticker pack, Lưu về máy, Chỉnh sửa ảnh,
	// Hiển thị trong thư mục, Xem tin nhắn gốc, Chọn nhiều tin nhắn, Xem chi tiết, Tùy chọn khác ▸)
	b.sep()
	if pinned, ok := canPinMessage(m, row, policy, now); ok {
		label, action := "Ghim tin nhắn", "pin"
		if pinned {
			label, action = "Bỏ ghim tin nhắn", "unpin"
		}
		if local != nil {
			b.add("Pin_24_Line", label, func() {
				local.exec("UPDATE messages SET pinned=1-pinned WHERE id=?", m.ID)
				boardIndex = 0
				local.loadPage()
			})
		} else if online != nil {
			owner, view := online, groups
			op := operation{action: action, id: row.ID, direct: row.Direct, m: m, version: pinVersionForWindow(owner, row.ID)}
			caption := label + " trong cuộc trò chuyện với " + rowName + "?"
			if !op.direct {
				caption = label + " trong nhóm " + rowName + "? Tất cả thành viên sẽ thấy thay đổi này."
			}
			b.add("Pin_24_Line", label, func() {
				confirm(label, caption, func() {
					if pinBoardStillActive(owner, view, row.ID) && canManagePinnedTopics(view.rows[selected]) {
						owner.submit(op)
					}
				})
			})
		}
	}
	if (local != nil || online != nil) && !isCallMessage(m) && !isSystemOrSpecialCard(m) && m.ID != "" && row.ID != "" {
		starred := isMessageStarred(row.ID, m.ID)
		starIcon, starLabel := "Star_24_Line", "Đánh dấu tin nhắn"
		if starred {
			starIcon, starLabel = "Star_24_Filled", "Bỏ đánh dấu tin nhắn"
		}
		b.add(starIcon, starLabel, func() {
			starMessageToggle(row.ID, rowName, m)
		})
	}
	if kind == model.MsgTypeSticker && (local != nil || online != nil) && slot >= 0 {
		b.add("Sticker_24_Line", "Xem bộ sticker", func() { openStickerPackPreview(m, c) })
	}
	if canSaveMedia(m, blockShare, now) {
		b.add("Download_24_Line", "Lưu về máy", func() { attachmentMenu(m) })
	}
	if kind == model.MsgTypePhoto && !blockShare && !isCallMessage(m) && !isSystemOrSpecialCard(m) &&
		(m.Image > 0 || mediaURL(c.URL) || mediaURL(c.HDURL) || mediaURL(c.Thumbnail)) {
		b.add("solid-edit-2", "Chỉnh sửa ảnh", func() { openPhotoEditAction(m) })
	}
	if dlPath := downloadedFilePathForMessage(m); dlPath != "" {
		p := dlPath
		b.add("Folder_24_Line", "Hiển thị trong thư mục", func() {
			if err := revealInFileManager(p); err != nil {
				notice("Không mở được thư mục chứa tệp")
			}
		})
	}
	if m.Pinned && m.ID != "" && groups != nil && slot >= 0 && slot < len(groups.rows) {
		b.add("Jumpmsg_24_Line", "Xem tin nhắn gốc", func() { jumpToMessage(slot, row.ID, m.ID, m.Text) })
		if online != nil && (!row.Direct || canManagePinnedTopics(row)) {
			owner, view := online, groups
			b.add("Pin_24_Line", "Quản lý ghim", func() {
				if pinBoardStillActive(owner, view, row.ID) && (!row.Direct || canManagePinnedTopics(view.rows[selected])) {
					managePins(selected)
				}
			})
		}
	} else if qid := messageQuoteTargetID(m); qid != "" && qid != m.ID && groups != nil && slot >= 0 && slot < len(groups.rows) {
		b.add("Jumpmsg_24_Line", "Xem tin nhắn gốc", func() { jumpToMessage(slot, row.ID, qid, m.Quote) })
	}
	if (local != nil || online != nil) && canSelectMessage(m, now) && groups != nil {
		for _, msg := range groups.page {
			if msg.ID == m.ID && !msg.Recalled && !isMessageExpired(msg, now) {
				b.add("Multicheck_24_Line", "Chọn nhiều tin nhắn", func() { pickMessage(msg) })
				break
			}
		}
	}
	if m.ID != "" && m.At > 0 {
		b.add("Info_24_Line", "Xem chi tiết", func() { messageInfo(m) })
	}
	// Enable Tùy chọn khác cascading hover submenu across ALL non-call/non-system message types (P6B-18).
	if (local != nil || online != nil) && !isCallMessage(m) && !isSystemOrSpecialCard(m) && !blockShare {
		b.addSubmenuLazy("", "Tùy chọn khác", func() { messageTools(m) }, func() []styledMenuEntry {
			return buildMessageMoreSubmenu(m, row, slot, x, y)
		})
	}

	// Group 4: Danger actions (Thu hồi, Xóa cho cả nhóm, Xóa chỉ ở phía tôi)
	hasRecall := canRecallMessage(m, row, now)
	hasAdminDel := canAdminDeleteMessage(m, row, policy, now)
	hasDelMe := canDeleteForMe(m)
	if hasRecall || hasAdminDel || hasDelMe {
		b.sep()
	}
	if hasRecall {
		if local != nil {
			b.addDanger("Recall_24_Line", "Thu hồi", func() {
				local.exec("UPDATE messages SET body='Tin nhắn đã thu hồi',pinned=0,reaction='',quote='',image_no=-1 WHERE id=? AND self=1", m.ID)
				local.reload()
			})
		} else if online != nil {
			op := operation{action: "undo", id: row.ID, direct: row.Direct, m: m}
			b.addDanger("Recall_24_Line", "Thu hồi", func() {
				confirm("Thu hồi tin nhắn", "Thu hồi tin nhắn này với tất cả mọi người trong "+rowName+"?", func() {
					if online != nil {
						online.submit(op)
					}
				})
			})
		}
	}
	if hasAdminDel {
		b.addDanger("Trash_24_Line", "Xóa cho cả nhóm", func() { adminDeleteForEveryone(row, m) })
	}
	if hasDelMe {
		if local != nil {
			b.addDanger("Trash_24_Line", "Xóa chỉ ở phía tôi", func() {
				confirm("Xóa tin nhắn", "Xóa tin nhắn này khỏi cuộc trò chuyện trên máy?", func() {
					local.exec("DELETE FROM messages WHERE id=?", m.ID)
					local.reload()
				})
			})
		} else if online != nil {
			b.addDanger("Trash_24_Line", messageDeleteLabel(row.ID), func() {
				confirmMessageDelete(row, rowName, m, nil)
			})
		}
	}

	popupStyled(x, y, b.items)
	menuKindTag = "message"
}

// showActionForPhotoViewItem opens the upstream PTV right-click / More (...) menu
// for either the active viewer media or a right-rail thumbnail (P6C-01, P6C-02).
func showActionForPhotoViewItem(entry photoEntry, x, y int) {
	m := entry.message
	now := viewerNowFn().UnixMilli()
	var row inbox.Row
	var rowName string
	slot := conversationSlotForMessage(m)
	if m.ThreadID != "" && (slot < 0 || !chatAccess(groups.rows[slot].ID)) {
		return
	}
	if groups != nil && slot >= 0 && slot < len(groups.rows) {
		row = groups.rows[slot]
		if slot < len(people) {
			rowName = people[slot].name
		}
	}
	tid := row.ID
	blockShare := tid != "" && blockSharingActive(tid)
	sampleMode := viewer != nil && viewer.sample >= 0

	var b menuBuilder
	// Group 1: Copy, Forward, Download, OCR
	if !entry.isVideo() {
		if blockShare {
			b.addDisabled("Copy_24_Line", "Copy", nil)
		} else {
			b.add("Copy_24_Line", "Copy", func() {
				if viewer != nil && (sampleMode || viewer.entry.primaryKey() == entry.primaryKey()) {
					viewer.copyCurrentImage()
					return
				}
				copyMessageImageAction(m)
			})
		}
	}
	if !sampleMode {
		canFwd := !blockShare && (local != nil || online != nil) && canForwardMessage(m, blockShare, now)
		if blockShare {
			b.addDisabled("Share_24_Line", "Chia sẻ", nil)
		} else if canFwd || m.ID != "" {
			b.add("Share_24_Line", "Chia sẻ", func() {
				if blockSharingActive(tid) {
					notice("Cuộc trò chuyện này đang bật chặn chia sẻ")
					return
				}
				openForwardMessageSheet(m, tid)
			})
		}

		canDL := !blockShare && !m.Transient && !m.Recalled && !m.Expire(now) && mediaURL(entry.downloadURL(viewer != nil && viewer.hdMode))
		if blockShare {
			b.addDisabled("Download_24_Line", "Lưu về máy", nil)
		} else if canDL {
			b.add("Download_24_Line", "Lưu về máy", func() {
				if viewer != nil {
					viewer.startDownloadEntry(entry)
				}
			})
		} else {
			b.addDisabled("Download_24_Line", "Lưu về máy", nil)
		}
	}
	if !entry.isVideo() {
		if blockShare {
			b.addDisabled("ScanText_24_Line", "Trích xuất văn bản", nil)
		} else {
			b.add("ScanText_24_Line", "Trích xuất văn bản", func() {
				if viewer != nil {
					viewer.runOCR()
				}
			})
		}
	}

	// Group 2: Jump to original message, Show in Folder
	dlPath := viewerDownloadedPath(entry)
	canJump := !sampleMode && m.ID != "" && groups != nil && slot >= 0 && slot < len(groups.rows)
	if canJump || dlPath != "" {
		b.sep()
	}
	if canJump {
		jumpID := m.ID
		jumpText := m.Text
		rowID := row.ID
		b.add("Jumpmsg_24_Line", "Xem tin nhắn gốc", func() {
			closePhoto()
			jumpToMessage(slot, rowID, jumpID, jumpText)
		})
	}
	if dlPath != "" {
		p := dlPath
		b.add("Folder_24_Line", "Hiển thị trong thư mục", func() {
			if err := revealInFileManager(p); err != nil {
				notice("Không mở được thư mục chứa tệp")
			}
		})
	}

	// Group 3: Danger actions (Recall, Delete for me)
	if !sampleMode {
		hasRecall := canRecallMessage(m, row, now)
		hasDelMe := canDeleteForMe(m)
		if hasRecall || hasDelMe {
			b.sep()
		}
		if hasRecall {
			if local != nil {
				b.addDanger("Recall_24_Line", "Thu hồi", func() {
					local.exec("UPDATE messages SET body='Tin nhắn đã thu hồi',pinned=0,reaction='',quote='',image_no=-1 WHERE id=? AND self=1", m.ID)
					local.reload()
					closePhoto()
				})
			} else if online != nil {
				op := operation{action: "undo", id: row.ID, direct: row.Direct, m: m}
				b.addDanger("Recall_24_Line", "Thu hồi", func() {
					confirm("Thu hồi tin nhắn", "Thu hồi tin nhắn này với tất cả mọi người trong "+rowName+"?", func() {
						if online != nil {
							online.submit(op)
						}
						closePhoto()
					})
				})
			}
		}
		if hasDelMe {
			if local != nil {
				b.addDanger("Trash_24_Line", "Xóa chỉ ở phía tôi", func() {
					confirm("Xóa tin nhắn", "Xóa tin nhắn này khỏi cuộc trò chuyện trên máy?", func() {
						local.exec("DELETE FROM messages WHERE id=?", m.ID)
						local.reload()
						closePhoto()
					})
				})
			} else if online != nil {
				b.addDanger("Trash_24_Line", messageDeleteLabel(row.ID), func() {
					confirmMessageDelete(row, rowName, m, closePhoto)
				})
			}
		}
	}

	if len(b.items) == 0 {
		return
	}
	popupStyled(x, y, b.items)
	menuKindTag = "ptv"
}

func syncSelected() {
	if local != nil {
		local.reload()
		notice("Đã đồng bộ dữ liệu mẫu trên máy")
	} else if online != nil {
		if online.preloading && online.reloadQueued {
			online.showReloadSheet()
			return
		}
		online.recentChecked.Clear()
		if online.preloading {
			online.preloadAgain, online.reloadQueued = true, true
		} else {
			online.lastPreload = time.Time{}
			online.refreshPreviews()
		}
		if groups != nil && selected >= 0 && selected < len(groups.rows) {
			online.schedule(groups.rows[selected].ID)
		}
		online.showReloadSheet()
	}
}
func reactMenu(m inbox.Message, x, y int) {
	now := time.Now().UnixMilli()
	if m.Recalled || isMessageExpired(m, now) || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	row := groups.rows[selected]
	if row.Left || (online != nil && groups.store != nil && groups.store.Left(row.ID)) {
		notice("Bạn đã rời nhóm này")
		return
	}
	var b menuBuilder
	for _, r := range []string{"👍 Thích", "❤️ Yêu thích", "😂 Haha", "😮 Wow", "😢 Buồn", "😡 Phẫn nộ", "Bỏ cảm xúc"} {
		icon, _, _ := strings.Cut(r, " ")
		if r == "Bỏ cảm xúc" {
			icon = ""
		}
		b.add("", r, func() {
			sendTimelineReaction(m, icon)
		})
	}
	if m.Reaction != "" {
		b.sep()
		b.add("Info_24_Line", "Xem người thả cảm xúc", func() { showReactors(m) })
	}
	popupStyled(x, y, b.items)
}
func openExportDataAction() {
	if online != nil && online.archive != nil {
		openSettingsModal(settingsTabStorage)
		settingsUI.subpage = "CHAT_DATA"
		settingsUI.scroll = 0
		return
	}
	openSettingsModal(settingsTabStorage)
	notice("Mở Quản lý dữ liệu để xuất lịch sử trò chuyện")
}

func openImportDataAction() {
	openSettingsModal(settingsTabSync)
}

func openContactSupportForm() {
	form("Liên hệ hỗ trợ", "Nhập nội dung cần hỗ trợ hoặc phản hồi", "", "Gửi", nil, func(desc string) {
		if strings.TrimSpace(desc) == "" {
			if sheet != nil {
				sheet.status = "Nhập nội dung cần hỗ trợ"
			}
			return
		}
		if online == nil || online.c == nil {
			dismissSheet()
			notice("Cần kết nối tài khoản để gửi yêu cầu hỗ trợ")
			return
		}
		cur := sheet
		cur.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			err := submitAppFeedback(ctx, c, desc)
			return func() { dismissSheet(); notice("Đã gửi yêu cầu hỗ trợ") }, err
		})
	})
}

func openSendLogAction() {
	summary := aboutBuild()
	if online != nil && online.archive != nil && online.archive.dir != "" {
		summary += "\nThư mục dữ liệu: " + online.archive.dir
	}
	confirm("Gửi file log", "Xuất thông tin chẩn đoán ứng dụng để gửi hỗ trợ?\n\n"+summary, func() {
		home, err := os.UserHomeDir()
		if err == nil && home != "" {
			dir := filepath.Join(home, "Downloads", "Zalo")
			if os.MkdirAll(dir, 0755) == nil {
				logPath := filepath.Join(dir, fmt.Sprintf("zalo-diagnostic-%s.log", time.Now().Format("20060102-150405")))
				if os.WriteFile(logPath, []byte(summary+"\n"), 0600) == nil {
					notice("Đã lưu file log: " + filepath.Base(logPath))
					return
				}
			}
		}
		copyText(summary)
		notice("Đã sao chép thông tin chẩn đoán")
	})
}

func buildSettingsDataMoreSubmenu() []styledMenuEntry {
	var b menuBuilder
	b.add("", "Xuất dữ liệu", openExportDataAction)
	b.add("", "Nhập dữ liệu", openImportDataAction)
	return b.items
}

func buildSettingsDataSubmenu() []styledMenuEntry {
	var b menuBuilder
	if settingsTabVisible(settingsTabSync) {
		b.add("", "Đồng bộ và sao lưu", func() { openSettingsModal(settingsTabSync) })
	}
	b.add("", "Quản lý dữ liệu", func() { openSettingsModal(settingsTabStorage) })
	b.sep()
	b.addSubmenuLazy("", "Khác", openExportDataAction, buildSettingsDataMoreSubmenu)
	return b.items
}

func buildSettingsLanguageSubmenu() []styledMenuEntry {
	var b menuBuilder
	curLang := settingsUI.prefs.Language
	if curLang == "" {
		curLang = "VI"
	}
	for _, opt := range []struct {
		code, apiCode, label string
	}{
		{"VI", "VI", "Tiếng Việt"},
		{"EN", "EN", "English"},
	} {
		o := opt
		b.push("", o.label, func() {
			settingsUI.prefs.Language = o.code
			saveSettingsModalPrefs()
			if online != nil && online.c != nil && online.ctx != nil {
				c, baseCtx := online.c, online.ctx
				go func() {
					ctx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
					_ = updateAccountLanguage(ctx, c, o.apiCode)
					cancel()
				}()
			}
			notice("Ngôn ngữ: " + o.label)
		}, menuItemStyle{
			checked:            strings.EqualFold(curLang, o.code),
			trailingEmptySpace: true,
		})
	}
	return b.items
}

func buildSettingsSupportSubmenu() []styledMenuEntry {
	var b menuBuilder
	b.add("", "Thông tin phiên bản", func() { confirm("Zalo PC", aboutBuild(), nil) })
	b.add("", "Liên hệ", openContactSupportForm)
	b.add("", "Gửi file log", openSendLogAction)
	b.sep()
	b.add("", "Phím tắt", openShortcutsModal)
	return b.items
}

func openSettingsLanguageSubmenu() {
	popupStyled(70, H-120, buildSettingsLanguageSubmenu())
}

func openSettingsSupportSubmenu() {
	popupStyled(70, H-120, buildSettingsSupportSubmenu())
}

func settingsMenuOpen() bool {
	return len(menuItems) > 0 && menuKindTag == "settings"
}

// settingsMenu renders the unified upstream Settings Gear Menu with 2-level
// cascading hover submenus (P6B-15: Dữ liệu -> Khác -> {Xuất dữ liệu, Nhập dữ liệu},
// Ngôn ngữ, Hỗ trợ, iconless red Đăng xuất, Thoát).
func settingsMenu() {
	var b menuBuilder
	b.add("User_24_Line", "Thông tin tài khoản", openSelfProfile)
	b.add("Setting_24_Line", "Cài đặt", func() { openSettingsModal(settingsTabGeneral) })
	b.sep()
	b.addSubmenuLazy("Storage_24_Line", "Dữ liệu", func() { openSettingsModal(settingsTabStorage) }, buildSettingsDataSubmenu)
	b.addSubmenuLazy("Internet_24_Line", "Ngôn ngữ", openSettingsLanguageSubmenu, buildSettingsLanguageSubmenu)
	b.addSubmenuLazy("ChatHelp_24_Line", "Hỗ trợ", openSettingsSupportSubmenu, buildSettingsSupportSubmenu)
	b.sep()
	b.addDanger("", "Đăng xuất", confirmSignOutModal)
	b.add("", "Thoát", desktopOS.quitFromTray)
	popupStyled(70, H-44, b.items)
	menuKindTag = "settings"
	navPopover = "settings"
}
func startFind() {
	if groups == nil || len(people) == 0 {
		return
	}
	if searchActive() {
		closeGlobalSearch()
	}
	if online != nil {
		online.cancelSearch()
	}
	resetInChatSearchState()
	findPreedit = ""
	groups.selection = nil
	if !searchInChat {
		wasInfoOpenBeforeSearch = infoOpen
		infoOpen = false
	}
	searchInChat = true
	focus = "find"
	findText = ""
}

func closeChatSearch() {
	if !searchInChat {
		return
	}
	if online != nil {
		online.cancelSearch()
	}
	resetInChatSearchState()
	searchInChat = false
	findPreedit = ""
	if focus == "find" {
		focus = ""
	}
	if wasInfoOpenBeforeSearch {
		infoOpen = true
		wasInfoOpenBeforeSearch = false
	}
}

func toggleChatSearch() {
	if searchInChat {
		closeChatSearch()
		return
	}
	startFind()
}

func canManagePinnedTopics(row inbox.Row) bool {
	if row.Left || row.Blocked {
		return false
	}
	if row.Direct {
		var c *zalo.Client
		if online != nil {
			c = online.c
		}
		return canWriteMessageBoard(c, row) && !isThreadOARow(row)
	}
	policy := policyForThread(row.ID)
	if policy.KnownGroup && policy.Setting.SetTopicOnly != 0 && !isAdminRole(policy.Role) {
		return false
	}
	return true
}

func openPinnedTopicItem(slot, idx int) {
	if groups == nil || slot != selected || slot < 0 || slot >= len(groups.rows) || idx < 0 || idx >= len(groups.board) {
		return
	}
	pinOpen = false
	boardIndex = idx
	m := groups.board[idx]
	kind := m.Details().Kind(m)
	switch kind {
	case inbox.MsgTypePoll:
		card := m.Card()
		if card.PollID != "" {
			if pid, err := card.PollID.Int64(); err == nil && pid > 0 {
				q := strings.TrimSpace(displayText(m.Text))
				if card.Poll != nil && strings.TrimSpace(card.Poll.Question) != "" {
					q = card.Poll.Question
				}
				openPoll(slot, model.Poll{PollID: pid, Question: q})
				return
			}
		}
		if m.TopicID != "" {
			if pid, err := model.ID(m.TopicID).Int64(); err == nil && pid > 0 {
				openPoll(slot, model.Poll{PollID: pid, Question: strings.TrimSpace(displayText(m.Text))})
				return
			}
		}
		openRightPanelScreen(rpBoard)
		return
	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		openRightPanelScreen(rpReminders)
		return
	case inbox.MsgTypeNotePin:
		openRightPanelScreen(rpBoard)
		return
	}
	if m.ID == "" && m.ClientID != "" && selected == slot {
		for _, page := range [][]inbox.Message{groups.page, groups.history} {
			if j := slices.IndexFunc(page, func(v inbox.Message) bool { return !v.Recalled && pinReferencesMessage(m, v) }); j >= 0 {
				m.ID = page[j].ID
				break
			}
		}
	}
	if m.ID != "" && (local != nil || online != nil) {
		jumpToMessage(slot, groups.rows[slot].ID, m.ID, m.Text)
		return
	}
	if online != nil {
		openRightPanelScreen(rpBoard)
		return
	}
	confirm("Tin nhắn đã ghim", displayText(m.Text), nil)
}

func matchesPinnedBoardTopic(item inbox.Message, t boardTopic) bool {
	if pinnedTopicType(item) != t.pinTopicType() {
		return false
	}
	if item.TopicID != "" {
		return item.TopicID == t.ID.String()
	}
	// A legacy entry may have the original message ID but no topic ID.
	// Neither a title nor a position in the list uniquely identifies a pin.
	return t.Kind == topicKindMessage && item.ID != "" && item.ID != "0" && item.ID == t.Message
}

func pinBoardStillActive(owner *network, view *groupView, id model.ID) bool {
	return online == owner && (owner == nil || !owner.closed.Load()) && groups == view &&
		view != nil && selected >= 0 && selected < len(view.rows) && view.rows[selected].ID == id
}

// A menu, confirmation or HTTP callback may outlive its chat or snapshot.
// Re-resolve the captured topic instead of acting on the old row number.
func currentPinIndex(owner *network, view *groupView, id model.ID, item inbox.Message) int {
	if !pinBoardStillActive(owner, view, id) {
		return -1
	}
	return slices.IndexFunc(view.board, func(p inbox.Message) bool {
		if item.TopicID != "" {
			return item.TopicID == p.TopicID && pinnedTopicType(item) == pinnedTopicType(p)
		}
		return item.ID != "" && item.ID != "0" && item.ID == p.ID
	})
}

func applyPinChange(idx int, remove bool) {
	item := groups.board[idx]
	groups.board = slices.Delete(groups.board, idx, idx+1)
	if !remove {
		groups.board = slices.Insert(groups.board, 0, item)
		boardIndex = 0
	} else if len(groups.board) == 0 {
		pinOpen, boardIndex = false, 0
	} else {
		boardIndex = min(boardIndex, len(groups.board)-1)
	}
}

func movePinnedTopicToTop(slot, idx int) {
	if idx > 0 {
		mutatePinnedTopic(slot, idx, false)
	}
}

func unpinPinnedTopic(slot, idx int) {
	mutatePinnedTopic(slot, idx, true)
}

func mutatePinnedTopic(slot, idx int, remove bool) {
	if groups == nil || selected != slot || slot < 0 || slot >= len(groups.rows) || idx < 0 || idx >= len(groups.board) {
		return
	}
	owner, view := online, groups
	row, item := view.rows[slot], view.board[idx]
	if !canManagePinnedTopics(row) {
		return
	}
	success, failure := "Đã đưa lên đầu danh sách ghim", "Không thể sắp xếp lại ghim"
	if remove {
		success, failure = "Đã bỏ ghim", "Không thể bỏ ghim"
	}
	if local != nil || (owner == nil && !live) {
		if local != nil && remove && item.ID != "" {
			local.exec("UPDATE messages SET pinned=0 WHERE id=?", item.ID)
		}
		applyPinChange(idx, remove)
		if local != nil && remove {
			local.loadPage()
		}
		notice(success)
		return
	}
	if owner == nil || owner.c == nil || owner.ctx == nil || owner.closed.Load() {
		notice(failure)
		return
	}
	client, parent := owner.c, owner.ctx
	work := func() {
		ctx, cancel := context.WithTimeout(parent, 12*time.Second)
		defer cancel()
		topics, version, err := fetchPinTopics(ctx, client, row)
		if err == nil {
			target := slices.IndexFunc(topics, func(t boardTopic) bool { return matchesPinnedBoardTopic(item, t) })
			switch {
			case target < 0 || version < 0:
				err = errors.New("missing pin or board version")
			case remove:
				err = executePinMutation(ctx, client, row, topics, version, -1, -1, map[int]bool{target: true})
			case target > 0:
				err = executePinMutation(ctx, client, row, topics, version, target, 0, nil)
			}
		}
		runOnSDLThread(func() {
			if !pinBoardStillActive(owner, view, row.ID) {
				if err == nil && groups == view {
					refreshPopoutPins(owner, row.ID)
				}
				return
			}
			if err != nil {
				notice(failure)
			} else if current := currentPinIndex(owner, view, row.ID, item); current >= 0 {
				applyPinChange(current, remove)
				notice(success)
			}
			owner.schedule(row.ID)
		})
	}
	if owner.wg != nil {
		owner.wg.Go(work)
	} else {
		go work()
	}
}

// openPinnedTopicMenu opens the dedicated upstream topic quick-action menu for
// pinned row idx (P4B-04): Đưa lên đầu / Copy / Sửa ghi chú|nhắc hẹn / Mở bảng tin nhóm / Bỏ ghim.
func openPinnedTopicMenu(idx, x, y int) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) || idx < 0 || idx >= len(groups.board) {
		return
	}
	slot := selected
	row := groups.rows[slot]
	pin := groups.board[idx]
	owner, view := online, groups
	locate := func() int { return currentPinIndex(owner, view, row.ID, pin) }
	canManage := canManagePinnedTopics(row)
	kind := pin.Details().Kind(pin)

	var b menuBuilder
	if idx > 0 && canManage {
		b.add("Pin_24_Line", "Đưa lên đầu", func() {
			movePinnedTopicToTop(selected, locate())
		})
		b.sep()
	}
	copyPayload := strings.TrimSpace(displayText(pin.Text))
	if copyPayload != "" {
		b.add("Copy_24_Line", "Copy", func() {
			copyText(copyPayload)
		})
	}
	if canManage && (kind == inbox.MsgTypeNotePin || kind == inbox.MsgTypeReminder || kind == inbox.MsgTypeReminderDone) {
		original := parseTopic(boardObject(pin.Details().Payload))
		if validID(original.ID) && original.ID.String() == pin.TopicID && original.pinTopicType() == pinnedTopicType(pin) {
			label := "Sửa ghi chú"
			if original.isReminder() {
				label = "Sửa nhắc hẹn"
			}
			b.add("edit-name", label, func() {
				if locate() < 0 {
					return
				}
				pinOpen = false
				editBoardTopic(selected, original, func() {
					if original.isReminder() {
						openRightPanelScreen(rpReminders)
					} else {
						openRightPanelScreen(rpBoard)
					}
				})
			})
		}
	}
	if row.Direct || kind == inbox.MsgTypeReminder || kind == inbox.MsgTypeReminderDone {
		b.add("Reminder_24_Line", "Mở danh sách nhắc hẹn", func() {
			pinOpen = false
			openRightPanelScreen(rpReminders)
		})
	} else {
		b.add("TextDoc_24_Line", "Mở bảng tin nhóm", func() {
			pinOpen = false
			openRightPanelScreen(rpBoard)
		})
	}
	if canManage {
		b.sep()
		b.addDanger("Unpin_24_Line", "Bỏ ghim", func() {
			title := "Bỏ ghim?"
			body := "Bạn có chắc muốn bỏ ghim mục này khỏi đầu cuộc trò chuyện?"
			if copyPayload != "" {
				body = copyPayload
			}
			confirm(title, body, func() {
				unpinPinnedTopic(selected, locate())
			})
		})
	}
	popupStyled(x, y, b.items)
}
func findNext(dir int) {
	if findText == "" || (dir != 1 && dir != -1) {
		return
	}
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	q := searchFold(findText)
	if online != nil && online.archive != nil {
		online.searchHistory(q, dir)
		return
	}
	if len(groups.page) == 0 {
		notice("Không tìm thấy tin nhắn")
		return
	}
	if local != nil {
		var ids []int
		rows, err := local.Query("SELECT body FROM messages WHERE cid=? ORDER BY id DESC", selected)
		if err != nil {
			return
		}
		for j := 0; rows.Next(); j++ {
			var s string
			if rows.Scan(&s) == nil && strings.Contains(searchFold(s), q) {
				ids = append(ids, j)
			}
		}
		rows.Close()
		if len(ids) > 0 {
			i := groups.dbOffset + groups.pageOffset
			target := ids[0]
			if dir < 0 {
				target = ids[len(ids)-1]
			}
			for j := 0; j < len(ids); j++ {
				k := j
				if dir < 0 {
					k = len(ids) - 1 - j
				}
				if (ids[k]-i)*dir > 0 {
					target = ids[k]
					break
				}
			}
			groups.dbOffset = target / 64 * 64
			groups.pageOffset = target % 64
			groups.cursors = make([]int64, groups.dbOffset/64)
			local.loadPage()
			if groups.pageOffset < len(groups.page) {
				groups.highlight(groups.page[groups.pageOffset].ID)
			}
			notice(fmt.Sprintf("%d kết quả", len(ids)))
			return
		}
	} else {
		now := time.Now().UnixMilli()
		for j := 1; j <= len(groups.page); j++ {
			i := (groups.pageOffset + j*dir + len(groups.page)) % len(groups.page)
			if messageSearchable(groups.page[i], now) && strings.Contains(searchFold(groups.page[i].Text), q) {
				groups.pageOffset = i
				groups.highlight(groups.page[i].ID)
				return
			}
		}
	}
	notice("Không tìm thấy tin nhắn")
}
func appendInput(s string) {
	if modalTitle != "" || quickEmojiSettingOpen() {
		return
	}
	if len(menuItems) > 0 {
		if chooser != nil {
			chooser.text(s)
		}
		return
	}
	if sheet != nil {
		sheet.typeText(s)
		return
	}
	if social != nil {
		social.input(s, false)
		return
	}
	if shortcutsModalOpen() {
		return
	}
	if settingsModalOpen() {
		settingsModalTextInput(s)
		return
	}
	if bizOverlayOpen() {
		bizModalTextInput(s)
		return
	}
	if todoModalOpen() {
		todoModalTextInput(s)
		return
	}
	if anyWave5PopoverOpen() || mainPhotoOverlayOpen() {
		return
	}
	if focus == "contact-search" {
		contactsWorkspace.typeText(s)
		return
	}
	if isDockedSidebarNavTab(currentNavTab()) && todoWorkspaceTextInput(s) {
		return
	}
	if currentNavTab() == TabCatalog && catalogWorkspaceTextInput(s) {
		return
	}
	if isFullWidthNavTab(currentNavTab()) && focus != "search" {
		return
	}
	var dst *string
	if focus == "search" {
		searchPreedit = ""
		dst = &query
		offset = 0
	} else if focus == "find" {
		findPreedit = ""
		dst = &findText
	} else if len(people) == 0 || selected < 0 || selectedBlocked() || groups.picking() || composerReadOnly() {
		return
	} else {
		focus = "draft"
		currentDraft().insert(s)
		return
	}
	s = strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(s)
	if s == "" || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return
	}
	if len(*dst)+len(s) > 120 {
		notice("Nội dung quá dài")
		return
	}
	*dst += s
}
