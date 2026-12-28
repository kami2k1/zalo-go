package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	settingsTabGeneral = iota
	settingsTabSecurity
	settingsTabPrivacy
	settingsTabSync
	settingsTabStorage
	settingsTabTheme
	settingsTabNotifications
	settingsTabMessages
	settingsTabCall
	settingsTabUtilities
	settingsTabCount
)

const (
	themeModeLight  = "light"
	themeModeDark   = "dark"
	themeModeSystem = "system"

	uiSettingsPrefsKey = "app-settings-ui/v1"
	autoSyncPrefsKey   = "auto-sync/v1"
)

type settingsTabSpec struct {
	id    int
	icon  string
	label string
}

var settingsTabs = [settingsTabCount]settingsTabSpec{
	{settingsTabGeneral, "Setting_24_Line", "Cài đặt chung"},
	{settingsTabSecurity, "Security_24_Line", "Tài khoản và bảo mật"},
	{settingsTabPrivacy, "Privacy_24_Line", "Quyền riêng tư"},
	{settingsTabSync, "Backup_24_Line", "Đồng bộ và sao lưu"},
	{settingsTabStorage, "Storage_24_Line", "Quản lý dữ liệu"},
	{settingsTabTheme, "Theme_24_Line", "Giao diện"},
	{settingsTabNotifications, "Notif_On_24_Line", "Thông báo"},
	{settingsTabMessages, "Messages_24_Line", "Tin nhắn"},
	{settingsTabCall, "Call_24_Line", "Cài đặt cuộc gọi"},
	{settingsTabUtilities, "Utility_24_Line", "Tiện ích"},
}

type settingsModalPrefs struct {
	Language                string `json:"language"`
	ThemeMode               string `json:"themeMode"`
	AvatarChatBg            bool   `json:"avatarChatBg"`
	RememberAccount         bool   `json:"rememberAccount"`
	AutoSync                bool   `json:"autoSync"`
	SuggestSticker          bool   `json:"suggestSticker"`
	SuggestLink             bool   `json:"suggestLink"`
	PriorityOtherSplit      bool   `json:"priorityOtherSplit"`
	DownloadDir             string `json:"downloadDir"`
	ExcelPasteMode          string `json:"excelPasteMode"` // "image", "text", "ask"
	DoubleClickReply        bool   `json:"doubleClickReply"`
	AutoDownload30MB        bool   `json:"autoDownload30MB"`
	PreloadImages           bool   `json:"preloadImages"`
	ShowFileThumbs          bool   `json:"showFileThumbs"`
	InlineMediaEmbeds       bool   `json:"inlineMediaEmbeds"`
	AutoplayVideo           bool   `json:"autoplayVideo"`
	MuteAutoplayVideo       bool   `json:"muteAutoplayVideo"`
	CallsDisabled           bool   `json:"callsDisabled,omitempty"`
	SkipCallsWithoutMic     bool   `json:"skipCallsWithoutMic,omitempty"`
	SkipCallsWithoutSpeaker bool   `json:"skipCallsWithoutSpeaker,omitempty"`
	ScreenshotWithoutZalo   bool   `json:"screenshotWithoutZalo,omitempty"`
	HotkeyScreenshotWithWin string `json:"hotkeyScreenshotWithWin"`
	HotkeyScreenshotNoWin   string `json:"hotkeyScreenshotNoWin"`
	MentionSuggest          bool   `json:"mentionSuggest"`
	ProxyURL                string `json:"proxyURL"`
}

func defaultSettingsModalPrefs() settingsModalPrefs {
	return settingsModalPrefs{
		Language:                "VI",
		ThemeMode:               themeModeLight,
		RememberAccount:         true,
		AutoSync:                true,
		SuggestSticker:          true,
		SuggestLink:             true,
		PriorityOtherSplit:      true,
		ExcelPasteMode:          "ask",
		DoubleClickReply:        true,
		AutoDownload30MB:        true,
		ShowFileThumbs:          true,
		InlineMediaEmbeds:       true,
		AutoplayVideo:           true,
		MuteAutoplayVideo:       true,
		HotkeyScreenshotWithWin: "Ctrl + Alt + S",
		HotkeyScreenshotNoWin:   "Ctrl + Alt + A",
		MentionSuggest:          true,
	}
}

// PrivacySettingsConfig represents the 10 mapped privacy settings from
// Zalo PC compact-app-pc.pretty.js (replacing the legacy raw JSON dump).
type privacySettingsState struct {
	ViewBirthday             int  // 0=Không hiện, 1=Đầy đủ, 2=Chỉ ngày tháng
	ShowOnlineStatus         bool // show_online_status
	DisplaySeenStatus        bool // display_seen_status
	ReceiveMessage           int  // 1=Tất cả mọi người, 2=Bạn bè
	AcceptStrangerCall       int  // 2=Bạn bè, 4=Bạn bè & người lạ từng liên hệ, 3=Tất cả
	AddFriendViaPhone        bool // add_friend_via_phone
	AddFriendViaQR           bool // add_friend_via_qr
	AddFriendViaGroup        bool // add_friend_via_group
	AddFriendViaContact      bool // add_friend_via_contact
	DisplayOnRecommendFriend bool // display_on_recommend_friend
}

func defaultPrivacySettings() privacySettingsState {
	return privacySettingsState{
		ViewBirthday:             1,
		ShowOnlineStatus:         true,
		DisplaySeenStatus:        true,
		ReceiveMessage:           1,
		AcceptStrangerCall:       2,
		AddFriendViaPhone:        true,
		AddFriendViaQR:           true,
		AddFriendViaGroup:        true,
		AddFriendViaContact:      true,
		DisplayOnRecommendFriend: true,
	}
}

type blockedUserEntry struct {
	UID    model.ID
	Name   string
	Avatar string
}

type settingsHit struct {
	r   rect
	id  string
	act func()
}

type settingsDropdownOption struct {
	value string
	label string
}

type settingsDropdownState struct {
	open    bool
	id      string
	anchor  rect
	options []settingsDropdownOption
	current string
	hover   int
	first   int
	onPick  func(value string)
}

type settingsModalState struct {
	open                    bool
	tab                     int
	subpage                 string // "", "PASSWORD", "LOCK_MAIN", "LOCK_COMP", "LOCK_REMOVE", "2FA_OTP", "DEVICES", "BLOCK_MEMBER", "CHAT_DATA"
	compactInPane           bool   // when modal width <= 406px, false = nav list, true = right content
	scroll                  int
	maxScroll               int
	navScroll, navMaxScroll int
	hoverX                  int
	hoverY                  int
	hoverNav                int
	hoverHitID              string
	hits                    []settingsHit
	dropdown                settingsDropdownState
	prefs                   settingsModalPrefs
	prefsLoaded             bool

	// Hydrated async state
	statusMsg     string
	statusErr     bool
	results       chan func()
	autoStartOn   bool
	autoStartLoad bool

	// Security tab state
	hasPassword     bool
	hasPasswordRead bool
	twoFAEnabled    bool
	twoFAKnown      bool
	twoFAPendingOn  bool
	devices         []activeDeviceView
	devicesLoaded   bool
	devicesErr      string
	pwdCurrent      string
	pwdNew          string
	pwdConfirm      string
	otpPhone        string
	otpCode         string

	// Inline App Lock subpage fields
	lockInput1 []byte
	lockInput2 []byte
	lockField  int // 0 or 1
	lockErr    string

	// Privacy tab state
	privacy       privacySettingsState
	privacyLoaded bool
	privacyErr    string
	blocked       []blockedUserEntry
	blockedLoaded bool
	blockedErr    string

	// Storage tab state
	storage       LocalStorageBreakdown
	storageLoaded bool
	storageErr    string

	// Audio devices cache
	mics     []string
	speakers []string
	cameras  cameraList

	// Inline text input & hotkey capture
	activeField   string // "", "pwdCurrent", "pwdNew", "pwdConfirm", "otpPhone", "otpCode", "proxyURL", "lock1", "lock2"
	preedit       string
	captureHotkey string // "", "withWin", "noWin"
	feedbackText  string
}

var settingsUI = settingsModalState{
	prefs:    defaultSettingsModalPrefs(),
	privacy:  defaultPrivacySettings(),
	hoverNav: -1,
	results:  make(chan func(), 32),
}

// Test seam for OS theme detection and folder opener.
var (
	osDarkThemeFn func() bool
	openDirOSFn   func(dir string) error
)

func detectOSDarkTheme() bool {
	if osDarkThemeFn != nil {
		return osDarkThemeFn()
	}
	return detectOSDarkThemeNative()
}

func resolveThemeMode(mode string) palette {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case themeModeDark:
		return night
	case themeModeSystem:
		if detectOSDarkTheme() {
			return night
		}
		return day
	default:
		return day
	}
}

func currentThemeMode() string {
	switch settingsUI.prefs.ThemeMode {
	case themeModeLight, themeModeDark, themeModeSystem:
		return settingsUI.prefs.ThemeMode
	default:
		if theme == night {
			return themeModeDark
		}
		return themeModeLight
	}
}

func setThemeMode(mode string) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case themeModeDark:
		mode = themeModeDark
	case themeModeSystem:
		mode = themeModeSystem
	default:
		mode = themeModeLight
	}
	settingsUI.prefs.ThemeMode = mode
	theme = resolveThemeMode(mode)
	saveSettingsModalPrefs()
	wakeUI()
}

func avatarChatBackgroundEnabled() bool {
	if theme == night {
		return false
	}
	return settingsUI.prefs.AvatarChatBg
}

func loadSettingsModalPrefs() {
	def := defaultSettingsModalPrefs()
	if theme == night {
		def.ThemeMode = themeModeDark
	}
	def.RememberAccount = remember
	loaded := false
	if online != nil && online.archive != nil {
		p := def
		if online.archive.readSettingQueued(uiSettingsPrefsKey, &p) == nil && p.Language != "" {
			def = mergeSettingsDefaults(p, def)
			loaded = true
		}
		autoSync := def.AutoSync
		if online.archive.readSettingQueued(autoSyncPrefsKey, &autoSync) == nil {
			def.AutoSync = autoSync
		}
	} else if local != nil {
		if raw := local.pref(uiSettingsPrefsKey); raw != "" {
			p := def
			if json.Unmarshal([]byte(raw), &p) == nil && p.Language != "" {
				def = mergeSettingsDefaults(p, def)
				loaded = true
			}
		}
	}
	settingsUI.prefs = def
	screenshotWithZalo = !def.ScreenshotWithoutZalo
	setReceiveIncomingCalls(!def.CallsDisabled)
	settingsUI.prefsLoaded = true
	if loaded && def.ThemeMode != "" {
		theme = resolveThemeMode(def.ThemeMode)
	}
}

func mergeSettingsDefaults(p, def settingsModalPrefs) settingsModalPrefs {
	if p.Language != "VI" && p.Language != "EN" {
		p.Language = def.Language
	}
	if p.ThemeMode != themeModeLight && p.ThemeMode != themeModeDark && p.ThemeMode != themeModeSystem {
		p.ThemeMode = def.ThemeMode
	}
	if p.ExcelPasteMode != "image" && p.ExcelPasteMode != "text" && p.ExcelPasteMode != "ask" {
		p.ExcelPasteMode = def.ExcelPasteMode
	}
	if strings.TrimSpace(p.HotkeyScreenshotWithWin) == "" {
		p.HotkeyScreenshotWithWin = def.HotkeyScreenshotWithWin
	}
	if strings.TrimSpace(p.HotkeyScreenshotNoWin) == "" {
		p.HotkeyScreenshotNoWin = def.HotkeyScreenshotNoWin
	}
	return p
}

func saveReceiveIncomingCalls(enabled bool) {
	setReceiveIncomingCalls(enabled)
	settingsUI.prefs.CallsDisabled = !enabled
	saveSettingsModalPrefs()
}

func saveSettingsModalPrefs() {
	if online != nil && online.archive != nil {
		_ = online.archive.QueueSetting(uiSettingsPrefsKey, settingsUI.prefs)
		_ = online.archive.QueueSetting(autoSyncPrefsKey, settingsUI.prefs.AutoSync)
	} else if local != nil {
		if raw, err := json.Marshal(settingsUI.prefs); err == nil {
			local.savePref(uiSettingsPrefsKey, string(raw))
		}
	}
}

func openFolderInOS(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return fmt.Errorf("empty directory")
	}
	if openDirOSFn != nil {
		return openDirOSFn(dir)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", filepath.Clean(dir))
	case "darwin":
		cmd = exec.Command("open", filepath.Clean(dir))
	default:
		cmd = exec.Command("xdg-open", filepath.Clean(dir))
	}
	return cmd.Start()
}

func rectHas(r rect, x, y int) bool {
	return r.W > 0 && r.H > 0 && x >= int(r.X) && x < int(r.X+r.W) && y >= int(r.Y) && y < int(r.Y+r.H)
}

// ============================================================================
// User Status Popover (280px anchored to Left-Rail Self Avatar)
// ============================================================================

type userStatusPopoverState struct {
	open   bool
	anchor rect
	hover  int // -1, 0=profile, 1=settings, 2=logout
}

var userStatusPop = userStatusPopoverState{hover: -1}

func openUserStatusPopover(anchor rect) {
	closeMenu()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	userStatusPop.open = true
	userStatusPop.anchor = anchor
	userStatusPop.hover = -1
	wakeUI()
}

func userStatusPopoverOpen() bool {
	return userStatusPop.open
}

func closeUserStatusPopover() {
	if !userStatusPop.open {
		return
	}
	userStatusPop.open = false
	userStatusPop.hover = -1
	wakeUI()
}

func userStatusPopoverBounds() (x, y, w, h int) {
	w = 280
	h = 190
	ax := int(userStatusPop.anchor.X + userStatusPop.anchor.W + 8)
	ay := int(userStatusPop.anchor.Y)
	if userStatusPop.anchor.W <= 0 {
		ax = 68
		ay = titleH + 16
	}
	x = max(8, min(ax, W-w-8))
	y = max(titleH+6, min(ay, H-h-8))
	return x, y, w, h
}

func userStatusPopoverRowRects(x, y, w int) [3]rect {
	return [3]rect{
		rr(x+6, y+56, w-12, 38),  // Hồ sơ của bạn
		rr(x+6, y+96, w-12, 38),  // Cài đặt
		rr(x+6, y+146, w-12, 38), // Đăng xuất
	}
}

func selfDisplayNameForPopover() string {
	if live && strings.TrimSpace(profileName) != "" {
		return strings.TrimSpace(profileName)
	}
	if local != nil {
		if v := strings.TrimSpace(local.pref("sample-account")); v != "" {
			return v
		}
	}
	if strings.TrimSpace(profileName) != "" {
		return strings.TrimSpace(profileName)
	}
	return "Trúc Nguyễn"
}

func drawUserStatusPopover() {
	if !userStatusPop.open {
		return
	}
	p := theme
	x, y, w, h := userStatusPopoverBounds()
	drawOverlayShadow(x, y, w, h, 8)
	box(x-1, y-1, w+2, h+2, 9, p.border)
	box(x, y, w, h, 8, p.bg)

	// Header: bold zaloName
	str(x+16, y+26, 16, trim(selfDisplayNameForPopover(), w-32, 16, 1), p.fg, 1)
	fill(x+12, y+49, w-24, 1, p.lightLine)

	rows := userStatusPopoverRowRects(x, y, w)
	items := [3]struct {
		icon   string
		label  string
		danger bool
	}{
		{"User_24_Line", "Hồ sơ của bạn", false},
		{"Setting_24_Line", "Cài đặt", false},
		{"", "Đăng xuất", true},
	}
	for i, it := range items {
		r := rows[i]
		if i == 2 {
			fill(x+12, int(r.Y)-6, w-24, 1, p.lightLine)
		}
		if userStatusPop.hover == i || rectHas(r, pointerX, pointerY) {
			box(int(r.X), int(r.Y), int(r.W), int(r.H), 6, p.hover)
		}
		cy := int(r.Y + r.H/2)
		ink := p.fg
		if it.danger {
			ink = p.err
		}
		if it.icon != "" {
			ico(it.icon, int(r.X)+18, cy, 18, p.iconPrimary)
			str(int(r.X)+38, cy, 14, it.label, ink, 0)
		} else {
			str(int(r.X)+12, cy, 14, it.label, ink, 0)
		}
	}
}

func userStatusPopoverHover(mx, my int) bool {
	if !userStatusPop.open {
		return false
	}
	x, y, w, _ := userStatusPopoverBounds()
	rows := userStatusPopoverRowRects(x, y, w)
	next := -1
	for i, r := range rows {
		if rectHas(r, mx, my) {
			next = i
			break
		}
	}
	if next != userStatusPop.hover {
		userStatusPop.hover = next
		return true
	}
	return false
}

func userStatusPopoverClick(mx, my int) bool {
	if !userStatusPop.open {
		return false
	}
	x, y, w, h := userStatusPopoverBounds()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		closeUserStatusPopover()
		return true
	}
	rows := userStatusPopoverRowRects(x, y, w)
	switch {
	case rectHas(rows[0], mx, my):
		closeUserStatusPopover()
		openSelfProfile()
	case rectHas(rows[1], mx, my):
		closeUserStatusPopover()
		openSettingsModal(settingsTabGeneral)
	case rectHas(rows[2], mx, my):
		closeUserStatusPopover()
		confirmSignOutModal()
	}
	return true
}

// ============================================================================
// Safe Sign-Out Confirmation Modal (P5B-05: Unchecked delete-history checkbox!)
// ============================================================================

type signOutConfirmState struct {
	open          bool
	deleteHistory bool // ALWAYS defaults to false!
	hoverBtn      int  // -1, 0=close, 1=checkbox, 2=cancel, 3=confirm
}

var signOutUI = signOutConfirmState{hoverBtn: -1}

// confirmSignOutModal opens the explicit Zalo PC logout confirmation dialog
// with an unchecked "Xóa lịch sử trò chuyện khi đăng xuất" checkbox.
// Unchecked -> requestSessionLogout() (preserves encrypted local DB).
// Checked -> requestForgetLocalData() (explicit user-confirmed local wipe).
func confirmSignOutModal() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	signOutUI = signOutConfirmState{
		open:          true,
		deleteHistory: false,
		hoverBtn:      -1,
	}
	wakeUI()
}

func signOutModalBounds() (x, y, w, h int) {
	w = min(400, max(320, W-32))
	h = 222
	return (W - w) / 2, (H - h) / 2, w, h
}

func signOutModalRects(x, y, w, h int) (closeR, checkR, cancelR, confirmR rect) {
	closeR = rr(x+w-40, y+8, 32, 32)
	checkR = rr(x+16, y+104, w-32, 30)
	cancelR = rr(x+w-208, y+h-52, 86, 36)
	confirmR = rr(x+w-114, y+h-52, 98, 36)
	return
}

func drawSignOutModal() {
	if !signOutUI.open {
		return
	}
	p := theme
	x, y, w, h := signOutModalBounds()
	closeR, checkR, cancelR, confirmR := signOutModalRects(x, y, w, h)
	tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
	drawOverlayShadow(x, y, w, h, 4)
	box(x-1, y-1, w+2, h+2, 5, p.line)
	box(x, y, w, h, 4, p.bg)

	str(x+16, y+24, 16, "Đăng xuất", p.fg, 1)
	if signOutUI.hoverBtn == 0 {
		box(int(closeR.X), int(closeR.Y), int(closeR.W), int(closeR.H), 16, p.hover)
	}
	ico("Close_24_Line", int(closeR.X+closeR.W/2), int(closeR.Y+closeR.H/2), 18, p.fg)
	fill(x, y+47, w, 1, p.line)

	str(x+16, y+74, 14, "Bạn có muốn đăng xuất khỏi Zalo?", p.fg, 0)

	// Explicit unchecked-by-default checkbox for deleting chat history.
	if signOutUI.hoverBtn == 1 {
		box(int(checkR.X)-4, int(checkR.Y), int(checkR.W)+8, int(checkR.H), 4, p.hover)
	}
	chkIcon := "ic_checkbox_normal"
	chkInk := p.sub
	if signOutUI.deleteHistory {
		chkIcon = "ic_checkbox_selected"
		chkInk = p.accent
	}
	ico(chkIcon, int(checkR.X)+10, int(checkR.Y+checkR.H/2), 18, chkInk)
	str(int(checkR.X)+28, int(checkR.Y+checkR.H/2), 14, "Xóa lịch sử trò chuyện khi đăng xuất", p.fg, 0)
	if signOutUI.deleteHistory {
		str(x+44, y+144, 12, "Toàn bộ lịch sử đã lưu trên máy này sẽ bị xóa.", p.err, 0)
	}

	fill(x, y+h-64, w, 1, p.line)
	cancelBg := p.tile
	if signOutUI.hoverBtn == 2 {
		cancelBg = p.tileHover
	}
	box(int(cancelR.X), int(cancelR.Y), int(cancelR.W), int(cancelR.H), 4, cancelBg)
	center(int(cancelR.X+cancelR.W/2), int(cancelR.Y+cancelR.H/2), 14, "Không", p.fg, 1)

	confirmBg := p.btnDanger
	if signOutUI.hoverBtn == 3 {
		confirmBg = p.btnDangerHover
	}
	box(int(confirmR.X), int(confirmR.Y), int(confirmR.W), int(confirmR.H), 4, confirmBg)
	center(int(confirmR.X+confirmR.W/2), int(confirmR.Y+confirmR.H/2), 14, "Đăng xuất", p.btnDangerFG, 1)
}

func commitSignOutChoice() {
	del := signOutUI.deleteHistory
	signOutUI.open = false
	signOutUI.deleteHistory = false
	if online != nil {
		online.sendDeactiveSync(800 * time.Millisecond)
	}
	if del {
		requestForgetLocalData()
	} else {
		requestSessionLogout()
	}
}

func signOutModalHover(mx, my int) bool {
	if !signOutUI.open {
		return false
	}
	x, y, w, h := signOutModalBounds()
	closeR, checkR, cancelR, confirmR := signOutModalRects(x, y, w, h)
	next := -1
	switch {
	case rectHas(closeR, mx, my):
		next = 0
	case rectHas(checkR, mx, my):
		next = 1
	case rectHas(cancelR, mx, my):
		next = 2
	case rectHas(confirmR, mx, my):
		next = 3
	}
	if next != signOutUI.hoverBtn {
		signOutUI.hoverBtn = next
		return true
	}
	return false
}

func signOutModalClick(mx, my int) bool {
	if !signOutUI.open {
		return false
	}
	x, y, w, h := signOutModalBounds()
	closeR, checkR, cancelR, confirmR := signOutModalRects(x, y, w, h)
	switch {
	case rectHas(checkR, mx, my):
		signOutUI.deleteHistory = !signOutUI.deleteHistory
	case rectHas(confirmR, mx, my):
		commitSignOutChoice()
	case rectHas(cancelR, mx, my), rectHas(closeR, mx, my), mx < x || mx >= x+w || my < y || my >= y+h:
		signOutUI.open = false
		signOutUI.deleteHistory = false
	}
	return true
}

func signOutModalKey(code int) bool {
	if !signOutUI.open {
		return false
	}
	switch code {
	case 27: // Esc
		signOutUI.open = false
		signOutUI.deleteHistory = false
	case 32: // Space toggles checkbox
		signOutUI.deleteHistory = !signOutUI.deleteHistory
	case 13, 1073741912: // Enter
		commitSignOutChoice()
	}
	return true
}

// ============================================================================
// Standalone 404px Create / 356px Remove App Lock Modals (P5B-07)
// ============================================================================

type appLockModalState struct {
	open         bool
	mode         string // "create", "remove"
	lockOnCreate bool   // true when triggered via Ctrl+L or titlebar padlock
	input1       []byte
	input2       []byte
	activeField  int // 0 or 1
	errMsg       string
	hoverBtn     int // -1, 0=cancel, 1=submit
}

var lockModalUI = appLockModalState{hoverBtn: -1}

func openAppLockCreateModal(lockOnCreate bool) {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	clear(lockModalUI.input1)
	clear(lockModalUI.input2)
	lockModalUI = appLockModalState{
		open:         true,
		mode:         "create",
		lockOnCreate: lockOnCreate,
		activeField:  0,
		hoverBtn:     -1,
	}
	wakeUI()
}

func openAppLockRemoveModal() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	clear(lockModalUI.input1)
	clear(lockModalUI.input2)
	lockModalUI = appLockModalState{
		open:        true,
		mode:        "remove",
		activeField: 0,
		hoverBtn:    -1,
	}
	wakeUI()
}

func closeAppLockModal() {
	clear(lockModalUI.input1)
	clear(lockModalUI.input2)
	lockModalUI = appLockModalState{hoverBtn: -1}
	wakeUI()
}

func appLockModalBounds() (x, y, w, h int) {
	if lockModalUI.mode == "remove" {
		w = min(356, max(300, W-32))
		h = 248
	} else {
		w = min(404, max(320, W-32))
		h = 334
	}
	return (W - w) / 2, (H - h) / 2, w, h
}

func appLockModalRects(x, y, w, h int) (in1, in2, cancelR, submitR rect) {
	if lockModalUI.mode == "remove" {
		in1 = rr(x+20, y+116, w-40, 38)
		cancelR = rr(x+w-220, y+h-52, 82, 36)
		submitR = rr(x+w-130, y+h-52, 110, 36)
		return
	}
	in1 = rr(x+20, y+124, w-40, 38)
	in2 = rr(x+20, y+196, w-40, 38)
	cancelR = rr(x+w-226, y+h-52, 82, 36)
	submitR = rr(x+w-136, y+h-52, 116, 36)
	return
}

func drawMaskedPassField(r rect, buf []byte, placeholder string, focused, hasErr bool) {
	p := theme
	edge := p.border
	if hasErr {
		edge = p.err
	} else if focused {
		edge = p.inputFocusBorder
	}
	box(int(r.X), int(r.Y), int(r.W), int(r.H), 6, edge)
	box(int(r.X)+1, int(r.Y)+1, int(r.W)-2, int(r.H)-2, 5, p.inputOutlineBg)
	cy := int(r.Y + r.H/2)
	if len(buf) == 0 {
		str(int(r.X)+12, cy, 14, placeholder, p.soft, 0)
		if focused {
			fill(int(r.X)+12, cy-9, 1, 18, p.accent)
		}
		return
	}
	for i := range len(buf) {
		box(int(r.X)+14+i*16, cy-4, 8, 8, 4, p.fg)
	}
	if focused {
		fill(int(r.X)+14+len(buf)*16, cy-9, 1, 18, p.accent)
	}
}

func drawAppLockModal() {
	if !lockModalUI.open {
		return
	}
	p := theme
	x, y, w, h := appLockModalBounds()
	in1, in2, cancelR, submitR := appLockModalRects(x, y, w, h)
	tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
	drawOverlayShadow(x, y, w, h, 4)
	box(x-1, y-1, w+2, h+2, 5, p.line)
	box(x, y, w, h, 4, p.bg)

	if lockModalUI.mode == "remove" {
		str(x+20, y+26, 16, "Xóa mã khóa màn hình", p.fg, 1)
		fill(x, y+48, w, 1, p.line)
		str(x+20, y+72, 13, "Nhập mã khóa hiện tại để tắt khóa màn hình.", p.sub, 0)
		str(x+20, y+100, 14, "Nhập mã khóa", p.fg, 0)
		drawMaskedPassField(in1, lockModalUI.input1, "Mã khóa (4 ký tự)", true, lockModalUI.errMsg != "")
		if lockModalUI.errMsg != "" {
			str(x+20, y+168, 12, trim(lockModalUI.errMsg, w-40, 12, 0), p.err, 0)
		}
		fill(x, y+h-64, w, 1, p.line)
		cbg := p.tile
		if lockModalUI.hoverBtn == 0 {
			cbg = p.tileHover
		}
		box(int(cancelR.X), int(cancelR.Y), int(cancelR.W), int(cancelR.H), 4, cbg)
		center(int(cancelR.X+cancelR.W/2), int(cancelR.Y+cancelR.H/2), 14, "Hủy", p.fg, 1)

		ready := screenLock.validInputLen(len(lockModalUI.input1))
		sbg := p.btnDangerTonal
		sfg := p.btnDangerTonalFG
		if !ready {
			sbg = p.tile
			sfg = p.fgDisabled
		} else if lockModalUI.hoverBtn == 1 {
			sbg = p.btnDangerTonalHover
		}
		box(int(submitR.X), int(submitR.Y), int(submitR.W), int(submitR.H), 4, sbg)
		center(int(submitR.X+submitR.W/2), int(submitR.Y+submitR.H/2), 14, "Xóa mã khóa", sfg, 1)
		return
	}

	// Create 404px modal with 2 simultaneous inputs
	str(x+20, y+26, 16, "Tạo mã khóa màn hình Zalo", p.fg, 1)
	fill(x, y+48, w, 1, p.line)
	for i, ln := range wrapText("Khóa màn hình Zalo của bạn bằng Ctrl + L khi không sử dụng máy tính.", w-40, 2) {
		str(x+20, y+68+i*18, 13, ln, p.sub, 0)
	}
	str(x+20, y+110, 14, "Nhập mã khóa", p.fg, 0)
	drawMaskedPassField(in1, lockModalUI.input1, "Mã khóa (4 ký tự)", lockModalUI.activeField == 0, lockModalUI.errMsg != "")

	str(x+20, y+182, 14, "Nhập lại mã khóa", p.fg, 0)
	drawMaskedPassField(in2, lockModalUI.input2, "Mã khóa (4 ký tự)", lockModalUI.activeField == 1, lockModalUI.errMsg != "")

	if lockModalUI.errMsg != "" {
		str(x+20, y+250, 12, trim(lockModalUI.errMsg, w-40, 12, 0), p.err, 0)
	}

	fill(x, y+h-64, w, 1, p.line)
	cbg := p.tile
	if lockModalUI.hoverBtn == 0 {
		cbg = p.tileHover
	}
	box(int(cancelR.X), int(cancelR.Y), int(cancelR.W), int(cancelR.H), 4, cbg)
	center(int(cancelR.X+cancelR.W/2), int(cancelR.Y+cancelR.H/2), 14, "Hủy", p.fg, 1)

	ready := len(lockModalUI.input1) == appLockPassLen && len(lockModalUI.input2) == appLockPassLen
	sbg := p.btnPrimaryOff
	sfg := p.btnPrimaryOffFG
	if ready {
		sbg = p.btnPrimary
		if lockModalUI.hoverBtn == 1 {
			sbg = p.btnPrimaryHover
		}
		sfg = p.btnPrimaryFG
	}
	box(int(submitR.X), int(submitR.Y), int(submitR.W), int(submitR.H), 4, sbg)
	center(int(submitR.X+submitR.W/2), int(submitR.Y+submitR.H/2), 14, "Tạo mã khóa", sfg, 1)
}

func submitAppLockModal() {
	if lockModalUI.mode == "remove" {
		if !screenLock.validInputLen(len(lockModalUI.input1)) {
			lockModalUI.errMsg = "Nhập đủ 4 ký tự mã khóa"
			return
		}
		derived := pinVerifier(lockModalUI.input1, screenLock.prefs.Salt)
		ok := hmac.Equal(screenLock.prefs.Verifier, derived)
		clear(derived)
		if !ok {
			clear(lockModalUI.input1)
			lockModalUI.input1 = nil
			lockModalUI.errMsg = "Sai mã khóa. Vui lòng nhập lại"
			return
		}
		if !screenLock.store(screenLockPrefs{}) {
			lockModalUI.errMsg = screenLock.warning
			return
		}
		screenLock.resetLockoutState()
		closeAppLockModal()
		if settingsUI.open && settingsUI.tab == settingsTabSecurity {
			settingsUI.subpage = ""
		}
		notice("Xóa mã khóa thành công")
		return
	}

	// Create 4-char ASCII passcode
	if len(lockModalUI.input1) != appLockPassLen || len(lockModalUI.input2) != appLockPassLen {
		lockModalUI.errMsg = "Vui lòng nhập đủ 4 ký tự"
		return
	}
	if !hmac.Equal(lockModalUI.input1, lockModalUI.input2) {
		lockModalUI.errMsg = "Mã khóa xác nhận không đúng"
		return
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		lockModalUI.errMsg = "Không tạo được mã khóa"
		return
	}
	next := screenLockPrefs{
		Salt:     salt,
		Verifier: pinVerifier(lockModalUI.input1, salt),
		Minutes:  screenLock.prefs.Minutes,
		PassLen:  appLockPassLen,
	}
	if len(next.Verifier) != 32 || !screenLock.store(next) {
		lockModalUI.errMsg = screenLock.warning
		if lockModalUI.errMsg == "" {
			lockModalUI.errMsg = "Không lưu được cài đặt trên máy"
		}
		return
	}
	screenLock.resetLockoutState()
	lockNow := lockModalUI.lockOnCreate
	closeAppLockModal()
	if settingsUI.open && settingsUI.tab == settingsTabSecurity {
		settingsUI.subpage = "LOCK_MAIN"
	}
	notice("Đặt mã khóa thành công. Bạn có thể dùng phím tắt Ctrl + L để khóa Zalo PC")
	if lockNow {
		screenLock.start("unlock")
	}
}

func appLockModalHover(mx, my int) bool {
	if !lockModalUI.open {
		return false
	}
	x, y, w, h := appLockModalBounds()
	_, _, cancelR, submitR := appLockModalRects(x, y, w, h)
	next := -1
	if rectHas(cancelR, mx, my) {
		next = 0
	} else if rectHas(submitR, mx, my) {
		next = 1
	}
	if next != lockModalUI.hoverBtn {
		lockModalUI.hoverBtn = next
		return true
	}
	return false
}

func appLockModalClick(mx, my int) bool {
	if !lockModalUI.open {
		return false
	}
	x, y, w, h := appLockModalBounds()
	in1, in2, cancelR, submitR := appLockModalRects(x, y, w, h)
	switch {
	case mx < x || mx >= x+w || my < y || my >= y+h:
		closeAppLockModal()
	case rectHas(in1, mx, my):
		lockModalUI.activeField = 0
	case lockModalUI.mode == "create" && rectHas(in2, mx, my):
		lockModalUI.activeField = 1
	case rectHas(cancelR, mx, my):
		closeAppLockModal()
	case rectHas(submitR, mx, my):
		submitAppLockModal()
	}
	return true
}

func appLockModalKey(code int, mods uint16) bool {
	if !lockModalUI.open {
		return false
	}
	ctrl := mods&0xc0 != 0
	if ctrl {
		return true // block clipboard shortcuts on password fields
	}
	switch code {
	case 27: // Esc
		closeAppLockModal()
	case 9: // Tab
		if lockModalUI.mode == "create" {
			lockModalUI.activeField = 1 - lockModalUI.activeField
		}
	case 8, 127: // Backspace / Delete
		target := &lockModalUI.input1
		if lockModalUI.mode == "create" && lockModalUI.activeField == 1 {
			target = &lockModalUI.input2
		}
		if n := len(*target); n > 0 {
			(*target)[n-1] = 0
			*target = (*target)[:n-1]
			lockModalUI.errMsg = ""
		}
	case 13, 1073741912: // Enter
		if lockModalUI.mode == "create" && lockModalUI.activeField == 0 && len(lockModalUI.input1) == appLockPassLen && len(lockModalUI.input2) == 0 {
			lockModalUI.activeField = 1
			return true
		}
		submitAppLockModal()
	}
	return true
}

func appLockModalTextInput(text string) bool {
	if !lockModalUI.open {
		return false
	}
	maxLen := appLockPassLen
	if lockModalUI.mode == "remove" {
		maxLen = screenLock.maxInputLen()
	}
	target := &lockModalUI.input1
	if lockModalUI.mode == "create" && lockModalUI.activeField == 1 {
		target = &lockModalUI.input2
	}
	bad := false
	for i := 0; i < len(text); i++ {
		ch := text[i]
		if isAppLockASCIIChar(ch) {
			if len(*target) < maxLen {
				*target = append(*target, ch)
				lockModalUI.errMsg = ""
			}
		} else {
			bad = true
		}
	}
	if bad && len(*target) < maxLen {
		lockModalUI.errMsg = "Vui lòng chỉ nhập ký tự ASCII không dấu"
	}
	return true
}

// ============================================================================
// 2-Column 10-Tab Settings Modal (#setting) — Cross-Wave Contract for 5A
// ============================================================================

// The PC settings rail includes SYNC only when a source is available
// for SETTINGS. Retain the old-session fallback until flags are loaded.
func settingsTabVisible(tab int) bool {
	return tab >= 0 && tab < settingsTabCount && (tab != settingsTabSync || canShowSyncSettings(currentPhonePolicy()))
}

func openSettingsModal(tab int) {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	if !settingsUI.prefsLoaded {
		loadSettingsModalPrefs()
	}
	if !settingsTabVisible(tab) {
		tab = settingsTabGeneral
	}
	if settingsUI.results == nil {
		settingsUI.results = make(chan func(), 32)
	}
	if settingsUI.storage.ArchiveDir != "" && (online == nil || online.archive == nil || online.archive.dir != settingsUI.storage.ArchiveDir) {
		settingsUI.storage = LocalStorageBreakdown{}
		settingsUI.storageLoaded = false
		settingsUI.storageErr = ""
	}
	settingsUI.open = true
	settingsUI.tab = tab
	settingsUI.navScroll, settingsUI.navMaxScroll = 0, 0
	settingsUI.hoverNav, settingsUI.hoverHitID = -1, ""
	settingsUI.subpage = ""
	settingsUI.compactInPane = tab != settingsTabGeneral
	settingsUI.scroll = 0
	settingsUI.dropdown.open = false
	settingsUI.activeField = ""
	settingsUI.captureHotkey = ""
	settingsUI.statusMsg = ""
	settingsUI.statusErr = false
	settingsUI.hydrateTab(tab)
	wakeUI()
}

func settingsModalOpen() bool {
	return settingsUI.open || signOutUI.open || lockModalUI.open
}

func closeSettingsModal() {
	if signOutUI.open {
		signOutUI.open = false
		signOutUI.deleteHistory = false
	}
	if lockModalUI.open {
		closeAppLockModal()
	}
	if !settingsUI.open {
		return
	}
	settingsUI.open = false
	settingsUI.cameras.close()
	settingsUI.dropdown.open = false
	settingsUI.activeField = ""
	settingsUI.preedit = ""
	settingsUI.captureHotkey = ""
	clear(settingsUI.lockInput1)
	clear(settingsUI.lockInput2)
	settingsUI.lockInput1, settingsUI.lockInput2 = nil, nil
	wakeUI()
}

func (s *settingsModalState) postAsync(fn func()) {
	ch := s.results
	if fn == nil || ch == nil {
		return
	}
	select {
	case ch <- fn:
		wakeUI()
	default:
	}
}

func settingsModalPoll() bool {
	if settingsUI.results == nil {
		return false
	}
	dirty := settingsUI.cameras.poll()
	for range 16 {
		select {
		case fn := <-settingsUI.results:
			if fn != nil {
				fn()
				dirty = true
			}
		default:
			return dirty
		}
	}
	return dirty
}

func (s *settingsModalState) selectTab(tab int) {
	if !settingsTabVisible(tab) {
		return
	}
	s.tab = tab
	s.subpage = ""
	s.compactInPane = true
	s.scroll = 0
	s.dropdown.open = false
	s.activeField = ""
	s.captureHotkey = ""
	s.statusMsg = ""
	s.hydrateTab(tab)
}

func (s *settingsModalState) hydrateTab(tab int) {
	s.cameras.close()
	switch tab {
	case settingsTabGeneral:
		if !s.autoStartLoad {
			s.autoStartLoad = true
			go func() {
				on, _ := desktopOS.autostart.IsEnabled(context.Background())
				s.postAsync(func() { s.autoStartOn = on })
			}()
		}
	case settingsTabSecurity:
		s.hydratePrivacyAndTwoFAFromCache()
		if online != nil && online.c != nil {
			c := online.c
			arch := online.archive
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				ctrl := newSessionController(c)
				hasPwd, fail := ctrl.HasPassword(ctx)
				_ = desktopOS.accountSettings.refresh(ctx, c, arch)
				snap := desktopOS.accountSettings.getSnapshot()
				s.postAsync(func() {
					if fail.Kind == authErrNone {
						s.hasPassword = hasPwd
						s.hasPasswordRead = true
					}
					s.applyAccountSettingsSnapshot(snap)
				})
			}()
		}
	case settingsTabPrivacy:
		s.hydratePrivacyAndTwoFAFromCache()
		if online != nil && online.c != nil {
			c := online.c
			arch := online.archive
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := desktopOS.accountSettings.refresh(ctx, c, arch)
				snap := desktopOS.accountSettings.getSnapshot()
				s.postAsync(func() {
					s.privacyLoaded = true
					if err != nil {
						s.privacyErr = "Chưa tải được cài đặt quyền riêng tư từ máy chủ"
					} else {
						s.privacyErr = ""
					}
					s.applyAccountSettingsSnapshot(snap)
				})
			}()
		} else {
			s.privacyLoaded = true
		}
	case settingsTabStorage:
		s.hydrateStorage()
	case settingsTabCall:
		s.mics, s.speakers = nil, nil
		var ctx context.Context
		if online != nil {
			ctx = online.ctx
		}
		if local == nil {
			s.mics, _ = audioList(true)
			s.speakers, _ = audioList(false)
		}
		s.cameras.refresh(ctx, local != nil)
	}
}

func (s *settingsModalState) hydrateStorage() {
	if online == nil || online.archive == nil {
		s.storage = LocalStorageBreakdown{}
		s.storageLoaded = true
		s.storageErr = ""
		if dlDir, err := safeDownloadDir(); err == nil {
			s.storage.DownloadsDir = dlDir
			s.storage.ExportsDir = filepath.Join(dlDir, "Exports")
		}
		return
	}
	owner, arch := online, online.archive
	if s.storage.ArchiveDir != arch.dir {
		s.storage = LocalStorageBreakdown{}
		s.storageLoaded = false
		s.storageErr = ""
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bd, err := arch.StorageBreakdown(ctx)
		s.postAsync(func() {
			if online != owner || owner.archive != arch {
				return
			}
			s.storageLoaded = true
			if err != nil {
				s.storageErr = "Không đọc được dung lượng lưu trữ"
			} else {
				s.storageErr = ""
				s.storage = bd
			}
		})
	}()
}

func (s *settingsModalState) hydrateDevices() {
	if online == nil || online.c == nil {
		s.devicesLoaded = true
		s.devicesErr = ""
		return
	}
	c := online.c
	s.devicesLoaded = false
	s.devicesErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		devs, fail := newSessionController(c).ActiveDevices(ctx)
		s.postAsync(func() {
			s.devicesLoaded = true
			if fail.Kind != authErrNone {
				s.devicesErr = fail.UserMessage
				return
			}
			s.devices = devs
		})
	}()
}

func (s *settingsModalState) hydrateBlockedList() {
	if online == nil || online.c == nil {
		s.blockedLoaded = true
		s.blockedErr = ""
		return
	}
	c := online.c
	s.blockedLoaded = false
	s.blockedErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		raw, err := c.Friend.ListBlockedV2(ctx, zalo.FriendBlockListReq{Page: 1, Count: 100})
		rows := objects(raw, "users", "blockedUsers", "blockList", "blockedList", "list", "items")
		var out []blockedUserEntry
		seen := map[model.ID]bool{}
		for _, r := range rows {
			uid := model.ID(field(r, "userId", "uid", "fid", "id"))
			uid = model.ID(uid.StripGroupPrefix())
			if !validID(uid) || seen[uid] {
				continue
			}
			seen[uid] = true
			name := field(r, "displayName", "dName", "zaloName", "name")
			if name == "" {
				name = "Người dùng " + uid.String()
			}
			ava := sanitizeProfileURL(field(r, "avatar", "avt", "avatar_25"))
			out = append(out, blockedUserEntry{UID: uid, Name: name, Avatar: ava})
		}
		s.postAsync(func() {
			s.blockedLoaded = true
			if err != nil {
				s.blockedErr = "Không tải được danh sách chặn"
				return
			}
			s.blocked = out
		})
	}()
}

func (s *settingsModalState) hydratePrivacyAndTwoFAFromCache() {
	snap := desktopOS.accountSettings.getSnapshot()
	if len(snap.Raw) > 0 {
		s.applyAccountSettingsSnapshot(snap)
	}
}

func (s *settingsModalState) applyAccountSettingsSnapshot(snap accountSettingsSnapshot) {
	if len(snap.Raw) == 0 {
		return
	}
	s.privacy = parsePrivacySettingsSnapshot(snap)
	if on, known := parseTwoFactorEnabled(snap); known {
		s.twoFAEnabled = on
		s.twoFAKnown = true
	}
	if groups != nil {
		o := personal()
		if !o.Sharing.DefaultsApplied {
			ensureDefaultSharing(o)
		}
		if !s.privacy.DisplaySeenStatus && o.Sharing.Seen {
			o.Sharing.Seen = false
			if online != nil {
				online.sharing.updateSharing(o.Sharing)
			}
		} else if online != nil {
			online.sharing.enabled.Store(o.Sharing.Seen || o.Sharing.Delivered)
		}
	}
}

// parsePrivacySettingsSnapshot maps raw server keys to the 10 typed PrivacySettingsConfig fields.
func parsePrivacySettingsSnapshot(snap accountSettingsSnapshot) privacySettingsState {
	out := defaultPrivacySettings()
	getInt := func(key string) (int, bool) {
		v, ok := desktopJSONInt64(snap.Raw[key])
		return int(v), ok
	}
	getBool := func(key string, cur bool) bool {
		raw, exists := snap.Raw[key]
		if !exists || len(raw) == 0 {
			return cur
		}
		if n, ok := desktopJSONInt64(raw); ok {
			return n != 0
		}
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			return b
		}
		return cur
	}
	if v, ok := getInt("view_birthday"); ok && v >= 0 && v <= 2 {
		out.ViewBirthday = v
	}
	out.ShowOnlineStatus = getBool("show_online_status", out.ShowOnlineStatus)
	out.DisplaySeenStatus = getBool("display_seen_status", out.DisplaySeenStatus)
	if v, ok := getInt("receive_message"); ok && (v == 1 || v == 2) {
		out.ReceiveMessage = v
	}
	if v, ok := getInt("accept_stranger_call"); ok && (v == 2 || v == 3 || v == 4) {
		out.AcceptStrangerCall = v
	}
	out.AddFriendViaPhone = getBool("add_friend_via_phone", out.AddFriendViaPhone)
	out.AddFriendViaQR = getBool("add_friend_via_qr", out.AddFriendViaQR)
	out.AddFriendViaGroup = getBool("add_friend_via_group", out.AddFriendViaGroup)
	out.AddFriendViaContact = getBool("add_friend_via_contact", out.AddFriendViaContact)
	out.DisplayOnRecommendFriend = getBool("display_on_recommend_friend", out.DisplayOnRecommendFriend)
	return out
}

func (s *settingsModalState) updatePrivacyKey(key string, val any, applyLocal func()) {
	if applyLocal != nil {
		applyLocal()
	}
	if online == nil || online.c == nil {
		s.statusMsg = "Đã cập nhật cài đặt"
		s.statusErr = false
		return
	}
	c := online.c
	arch := online.archive
	prev := s.privacy
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := desktopOS.accountSettings.update(ctx, c, arch, key, val)
		s.postAsync(func() {
			if err != nil {
				s.privacy = prev
				s.statusMsg = "Không lưu được cài đặt lên máy chủ"
				s.statusErr = true
				return
			}
			s.statusMsg = "Đã lưu cài đặt quyền riêng tư"
			s.statusErr = false
		})
	}()
}

// Responsive modal geometry: FULL 800px / SEMI_COMPACT 650px / COMPACT 406px.
func settingsModalBounds() (x, y, w, h int, compact bool) {
	switch {
	case W >= 1024:
		w = min(800, W-40)
	case W >= 700:
		w = min(650, W-40)
	default:
		w = min(406, max(320, W-24))
		compact = true
	}
	h = min(800, max(428, H-32))
	if h > H-16 {
		h = max(300, H-16)
	}
	return (W - w) / 2, (H - h) / 2, w, h, compact
}

func settingsCloseRect(mx, my, mw int) rect {
	return rr(mx+mw-42, my+10, 32, 32)
}

func drawSettingsModal() {
	if settingsUI.open {
		settingsUI.draw()
	}
	if lockModalUI.open {
		drawAppLockModal()
	}
	if signOutUI.open {
		drawSignOutModal()
	}
}

func (s *settingsModalState) addHit(r rect, id string, act func()) {
	s.hits = append(s.hits, settingsHit{r: r, id: id, act: act})
}

func (s *settingsModalState) isHover(id string, r rect) bool {
	if s.hoverHitID != "" {
		return s.hoverHitID == id
	}
	return rectHas(r, pointerX, pointerY)
}

func drawSettingsPillToggle(x, y int, on, disabled bool) {
	p := theme
	const tw, th = 36, 20
	track := p.scrollThumb
	if on {
		track = p.btnPrimary
	}
	if disabled {
		boxAlpha(x, y, tw, th, th/2, track, 110)
	} else {
		box(x, y, tw, th, th/2, track)
	}
	kx := x + 2
	if on {
		kx = x + tw - 18
	}
	if disabled {
		boxAlpha(kx, y+2, 16, 16, 8, white, 200)
	} else {
		box(kx, y+2, 16, 16, 8, white)
	}
}

func drawSettingsDropdownControl(r rect, label string, hovered bool) {
	p := theme
	border := p.border
	if hovered {
		border = p.borderHover
	}
	box(int(r.X), int(r.Y), int(r.W), int(r.H), 4, border)
	box(int(r.X)+1, int(r.Y)+1, int(r.W)-2, int(r.H)-2, 3, p.inputOutlineBg)
	cy := int(r.Y + r.H/2)
	str(int(r.X)+10, cy, 13, trim(label, int(r.W)-34, 13, 0), p.fg, 0)
	ico("Chevron_Down_24_Line", int(r.X+r.W)-14, cy, 14, p.sub)
}

func (s *settingsModalState) openDropdown(id string, anchor rect, opts []settingsDropdownOption, cur string, onPick func(string)) {
	if s.dropdown.open && s.dropdown.id == id {
		s.dropdown.open = false
		return
	}
	s.dropdown = settingsDropdownState{
		open:    true,
		id:      id,
		anchor:  anchor,
		options: opts,
		current: cur,
		hover:   -1,
		onPick:  onPick,
	}
}

func (s *settingsModalState) draw() {
	p := theme
	x, y, w, h, compact := settingsModalBounds()
	s.hits = s.hits[:0]
	if s.tab == settingsTabSync && !settingsTabVisible(s.tab) {
		// A session refresh may revoke the source while Settings is open.
		s.tab, s.subpage, s.compactInPane, s.scroll = settingsTabGeneral, "", false, 0
		s.dropdown.open = false
	}

	tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
	drawOverlayShadow(x, y, w, h, 4)
	box(x-1, y-1, w+2, h+2, 5, p.line)
	box(x, y, w, h, 4, p.surfaceSubtle)

	showNav := !compact || !s.compactInPane
	showRight := !compact || s.compactInPane

	navWidth := pcSettingMenuW
	if compact {
		navWidth = w
	}

	// Left Navigation Rail (.setting-menu)
	if showNav {
		box(x, y, navWidth, h, 4, p.bg)
		if !compact {
			fill(x+navWidth-4, y, 4, h, p.bg)
			fill(x+navWidth-1, y, 1, h, p.dividerBold)
		}
		str(x+16, y+pcSettingHdrH/2, 18, "Cài đặt", p.fg, 1)

		navTop := y + pcSettingHdrH
		navHeight := max(1, h-pcSettingHdrH)
		showSync := settingsTabVisible(settingsTabSync)
		visible := len(settingsTabs)
		if !showSync {
			visible--
		}
		const pitch = pcSettingItemH + 4
		navContent := visible*pitch + 4
		s.navMaxScroll = max(0, navContent-navHeight)
		s.navScroll = min(s.navScroll, s.navMaxScroll)
		rowIndex := 0
		clipPush(x, navTop, navWidth, navHeight)
		for _, tab := range settingsTabs {
			if tab.id == settingsTabSync && !showSync {
				continue
			}
			iy := navTop + 4 + rowIndex*pitch - s.navScroll
			rowIndex++
			if iy+pcSettingItemH <= navTop || iy >= y+h {
				continue
			}
			ir := rr(x+8, iy, navWidth-16, pcSettingItemH)
			selected := s.tab == tab.id && !compact
			if compact && s.tab == tab.id {
				selected = true
			}
			hovered := s.hoverNav == tab.id || rectHas(ir, pointerX, pointerY)
			if selected {
				box(int(ir.X), int(ir.Y), int(ir.W), int(ir.H), 6, p.selected)
			} else if hovered {
				box(int(ir.X), int(ir.Y), int(ir.W), int(ir.H), 6, p.hover)
			}
			cy := int(ir.Y + ir.H/2)
			ico(tab.icon, int(ir.X)+18, cy, 18, p.iconPrimary)
			weight := 0
			if selected {
				weight = 1
			}
			str(int(ir.X)+36, cy, 14, trim(tab.label, int(ir.W)-52, 14, weight), p.fg, weight)
			if tab.id == settingsTabStorage && s.storageLoaded {
				level := s.storage.diskWarning()
				if level != storageNormal {
					color := p.warning
					if level == storageFull {
						color = p.err
					}
					ico("Warning_24_Line", int(ir.X+ir.W)-16, cy, 15, color)
				}
			}
			tid := tab.id
			top, bot := max(navTop, iy), min(y+h, iy+pcSettingItemH)
			s.addHit(rr(int(ir.X), top, int(ir.W), bot-top), fmt.Sprintf("nav:%d", tid), func() {
				s.selectTab(tid)
			})
		}
		if s.navMaxScroll > 0 {
			drawScrollbar(x+navWidth-6, navTop, navHeight, navContent, navHeight, s.navScroll)
		}
		clipPop()
	}

	// Right Content Canvas (#setting-right)
	if showRight {
		rx := x + navWidth
		rw := w - navWidth
		if compact {
			rx = x
			rw = w
		}
		fill(rx, y, rw, h, p.surfaceSubtle)

		topPad := 48
		if compact || s.subpage != "" {
			// Subpage / compact back header bar
			fill(rx, y, rw, 48, p.bg)
			fill(rx, y+47, rw, 1, p.lightLine)
			backR := rr(rx+8, y+8, 32, 32)
			if s.isHover("subBack", backR) {
				box(int(backR.X), int(backR.Y), int(backR.W), int(backR.H), 16, p.hover)
			}
			ico("Chevron_Left_24_Line", int(backR.X+16), int(backR.Y+16), 20, p.fg)
			s.addHit(backR, "subBack", func() {
				s.dropdown.open = false
				s.activeField = ""
				if s.subpage != "" {
					s.subpage = ""
					s.scroll = 0
				} else if compact {
					s.compactInPane = false
					s.scroll = 0
				}
			})
			hdrTitle := settingsTabs[s.tab].label
			if s.subpage != "" {
				hdrTitle = s.subpageTitle()
			}
			str(rx+46, y+24, 16, trim(hdrTitle, rw-96, 16, 1), p.fg, 1)
			topPad = 56
		}

		bodyY := y + topPad
		bodyH := max(120, h-topPad-12)

		clipPush(rx, bodyY, rw, bodyH)
		curY := bodyY - s.scroll
		contentEnd := s.drawTabContent(rx+16, curY, rw-32, bodyY, bodyY+bodyH)
		totalH := contentEnd - (bodyY - s.scroll) + 16
		s.maxScroll = max(0, totalH-bodyH)
		if s.scroll > s.maxScroll {
			s.scroll = s.maxScroll
		}
		if s.maxScroll > 0 {
			drawScrollbar(rx+rw-7, bodyY+4, bodyH-8, totalH, bodyH, s.scroll)
		}
		clipPop()

		if s.statusMsg != "" {
			ink := p.success
			if s.statusErr {
				ink = p.err
			}
			str(rx+20, y+h-14, 12, trim(s.statusMsg, rw-40, 12, 0), ink, 0)
		}
	}

	// Top-right circular close button (.setting__close)
	cr := settingsCloseRect(x, y, w)
	if s.isHover("close", cr) {
		box(int(cr.X), int(cr.Y), int(cr.W), int(cr.H), 16, p.tileHover)
	}
	ico("Close_24_Line", int(cr.X+cr.W/2), int(cr.Y+cr.H/2), 18, p.fg)
	s.addHit(cr, "close", func() { closeSettingsModal() })

	// Floating dropdown menu above cards
	if s.dropdown.open {
		s.drawFloatingDropdown()
	}
}

func (s *settingsModalState) subpageTitle() string {
	switch s.subpage {
	case "PASSWORD":
		return "Đổi mật khẩu đăng nhập"
	case "LOCK_MAIN", "LOCK_COMP":
		return "Khóa màn hình Zalo"
	case "LOCK_REMOVE":
		return "Xóa mã khóa màn hình"
	case "2FA_OTP":
		return "Xác thực bảo mật 2 lớp (2FA)"
	case "DEVICES":
		return "Thiết bị đang đăng nhập"
	case "BLOCK_MEMBER":
		return "Danh sách chặn"
	case "CHAT_DATA":
		return "Dữ liệu trò chuyện"
	default:
		return settingsTabs[s.tab].label
	}
}

const settingsOptionHeight = 34

func (dd *settingsDropdownState) bounds() (region rect, visible int) {
	visible = min(len(dd.options), max(1, (H-32)/settingsOptionHeight))
	dd.first = max(0, min(dd.first, len(dd.options)-visible))
	mh := visible*settingsOptionHeight + 8
	mw := max(int(dd.anchor.W), 170)
	mx := int(dd.anchor.X + dd.anchor.W - int32(mw))
	my := int(dd.anchor.Y + dd.anchor.H + 4)
	if my+mh > H-12 {
		my = max(12, int(dd.anchor.Y)-mh-4)
	}
	mx = max(12, min(mx, W-mw-12))
	return rr(mx, my, mw, mh), visible
}

func (dd *settingsDropdownState) indexAt(x, y int) int {
	r, count := dd.bounds()
	if !rectHas(r, x, y) || y < int(r.Y)+4 || y >= int(r.Y)+4+count*settingsOptionHeight {
		return -1
	}
	return dd.first + (y-int(r.Y)-4)/settingsOptionHeight
}

func (s *settingsModalState) drawFloatingDropdown() {
	p := theme
	dd := &s.dropdown
	r, count := dd.bounds()
	mx, my, mw, mh := int(r.X), int(r.Y), int(r.W), int(r.H)
	const itemH = settingsOptionHeight

	drawOverlayShadow(mx, my, mw, mh, 6)
	box(mx-1, my-1, mw+2, mh+2, 7, p.border)
	box(mx, my, mw, mh, 6, p.bg)
	for i := dd.first; i < dd.first+count; i++ {
		opt := dd.options[i]
		ry := my + 4 + (i-dd.first)*itemH
		rrItem := rr(mx+4, ry, mw-8, itemH)
		if dd.hover == i || rectHas(rrItem, pointerX, pointerY) {
			box(int(rrItem.X), int(rrItem.Y), int(rrItem.W), int(rrItem.H), 4, p.hover)
		}
		cy := ry + itemH/2
		str(mx+14, cy, 13, trim(opt.label, mw-40, 13, 0), p.fg, 0)
		if opt.value == dd.current {
			ico("Check_24_Line", mx+mw-18, cy, 15, p.accent)
		}
	}
	if count < len(dd.options) {
		track := mh - 8
		thumb := max(14, track*count/len(dd.options))
		box(mx+mw-5, my+4+dd.first*(track-thumb)/(len(dd.options)-count), 3, thumb, 1, p.soft)
	}
}

func (s *settingsModalState) drawCardHeader(x, y, w int, title, desc string) int {
	p := theme
	str(x+4, y+12, 15, trim(title, w-8, 15, 1), p.fg, 1)
	y += 28
	if desc != "" {
		for _, ln := range wrapText(desc, w-8, 3) {
			str(x+4, y+8, 12, ln, p.sub, 0)
			y += 17
		}
		y += 4
	}
	return y
}

func (s *settingsModalState) drawCardBox(x, y, w, h int) {
	p := theme
	box(x-1, y-1, w+2, h+2, 9, p.borderSubtle)
	box(x, y, w, h, 8, p.bg)
}

func (s *settingsModalState) drawToggleRow(x, y, w int, id, label, sub string, on, disabled bool, clipTop, clipBot int, act func()) int {
	p := theme
	rowH := 46
	if sub != "" {
		rowH = 58
	}
	r := rr(x, y, w, rowH)
	if !disabled && y+rowH > clipTop && y < clipBot {
		if s.isHover(id, r) {
			box(x+4, y+2, w-8, rowH-4, 6, p.hover)
		}
		s.addHit(r, id, act)
	}
	ink := p.fg
	if disabled {
		ink = p.fgDisabled
	}
	if sub != "" {
		str(x+16, y+20, 14, trim(label, w-76, 14, 0), ink, 0)
		str(x+16, y+40, 12, trim(sub, w-76, 12, 0), p.sub, 0)
	} else {
		str(x+16, y+rowH/2, 14, trim(label, w-76, 14, 0), ink, 0)
	}
	drawSettingsPillToggle(x+w-52, y+(rowH-20)/2, on, disabled)
	return y + rowH
}

func (s *settingsModalState) drawNextPageRow(x, y, w int, id, label, rightText string, danger bool, clipTop, clipBot int, act func()) int {
	p := theme
	const rowH = 46
	r := rr(x, y, w, rowH)
	if y+rowH > clipTop && y < clipBot {
		if s.isHover(id, r) {
			box(x+4, y+2, w-8, rowH-4, 6, p.hover)
		}
		s.addHit(r, id, act)
	}
	ink := p.fg
	if danger {
		ink = p.err
	}
	rightW := 0
	if rightText != "" {
		rightW = width(rightText, 13, 0) + 12
		end(x+w-34, y+rowH/2, 13, rightText, p.sub, 0)
	}
	str(x+16, y+rowH/2, 14, trim(label, w-52-rightW, 14, 0), ink, 0)
	ico("Chevron_Right_24_Line", x+w-20, y+rowH/2, 16, p.sub)
	return y + rowH
}

func (s *settingsModalState) drawCheckboxRow(x, y, w int, id, label string, checked bool, clipTop, clipBot int, act func()) int {
	p := theme
	const rowH = 42
	r := rr(x, y, w, rowH)
	if y+rowH > clipTop && y < clipBot {
		if s.isHover(id, r) {
			box(x+4, y+2, w-8, rowH-4, 6, p.hover)
		}
		s.addHit(r, id, act)
	}
	ic := "ic_checkbox_normal"
	ink := p.sub
	if checked {
		ic = "ic_checkbox_selected"
		ink = p.accent
	}
	ico(ic, x+24, y+rowH/2, 18, ink)
	str(x+44, y+rowH/2, 14, trim(label, w-60, 14, 0), p.fg, 0)
	return y + rowH
}

func (s *settingsModalState) drawRadioRow(x, y, w int, id, label string, checked bool, clipTop, clipBot int, act func()) int {
	p := theme
	const rowH = 42
	r := rr(x, y, w, rowH)
	if y+rowH > clipTop && y < clipBot {
		if s.isHover(id, r) {
			box(x+4, y+2, w-8, rowH-4, 6, p.hover)
		}
		s.addHit(r, id, act)
	}
	ic := "radio-unchecked"
	ink := p.soft
	if checked {
		ic = "radio-checked"
		ink = p.accent
	}
	ico(ic, x+24, y+rowH/2, 18, ink)
	str(x+44, y+rowH/2, 14, trim(label, w-60, 14, 0), p.fg, 0)
	return y + rowH
}

func (s *settingsModalState) drawDropdownRow(x, y, w int, id, label string, dropW int, currentVal string, opts []settingsDropdownOption, clipTop, clipBot int, onPick func(string)) int {
	p := theme
	const rowH = 50
	str(x+16, y+rowH/2, 14, trim(label, w-dropW-36, 14, 0), p.fg, 0)
	dr := rr(x+w-dropW-16, y+(rowH-32)/2, dropW, 32)
	curLabel := currentVal
	for _, o := range opts {
		if o.value == currentVal {
			curLabel = o.label
			break
		}
	}
	drawSettingsDropdownControl(dr, curLabel, s.isHover(id, dr))
	if y+rowH > clipTop && y < clipBot {
		s.addHit(dr, id, func() {
			s.openDropdown(id, dr, opts, currentVal, onPick)
		})
	}
	return y + rowH
}

func (s *settingsModalState) drawTextBox(r rect, fieldID, val, placeholder string, secret bool) {
	p := theme
	focused := s.activeField == fieldID
	border := p.border
	if focused {
		border = p.inputFocusBorder
	}
	box(int(r.X), int(r.Y), int(r.W), int(r.H), 5, border)
	box(int(r.X)+1, int(r.Y)+1, int(r.W)-2, int(r.H)-2, 4, p.inputOutlineBg)
	cy := int(r.Y + r.H/2)
	display := val
	if secret && len(val) > 0 {
		display = strings.Repeat("•", utf8.RuneCountInString(val))
	}
	if focused && s.preedit != "" && !secret {
		display += s.preedit
	}
	if display == "" {
		str(int(r.X)+10, cy, 13, trim(placeholder, int(r.W)-20, 13, 0), p.soft, 0)
		if focused {
			fill(int(r.X)+10, cy-8, 1, 16, p.accent)
		}
	} else {
		shown := trim(display, int(r.W)-20, 13, 0)
		str(int(r.X)+10, cy, 13, shown, p.fg, 0)
		if focused {
			fill(int(r.X)+10+width(shown, 13, 0), cy-8, 1, 16, p.accent)
		}
	}
	s.addHit(r, "field:"+fieldID, func() {
		s.activeField = fieldID
		s.preedit = ""
	})
}

func (s *settingsModalState) drawTabContent(x, y, w, clipTop, clipBot int) int {
	switch s.tab {
	case settingsTabGeneral:
		return s.drawTabGeneral(x, y, w, clipTop, clipBot)
	case settingsTabSecurity:
		return s.drawTabSecurity(x, y, w, clipTop, clipBot)
	case settingsTabPrivacy:
		return s.drawTabPrivacy(x, y, w, clipTop, clipBot)
	case settingsTabSync:
		return s.drawTabSync(x, y, w, clipTop, clipBot)
	case settingsTabStorage:
		return s.drawTabStorage(x, y, w, clipTop, clipBot)
	case settingsTabTheme:
		return s.drawTabTheme(x, y, w, clipTop, clipBot)
	case settingsTabNotifications:
		return s.drawTabNotifications(x, y, w, clipTop, clipBot)
	case settingsTabMessages:
		return s.drawTabMessages(x, y, w, clipTop, clipBot)
	case settingsTabCall:
		return s.drawTabCall(x, y, w, clipTop, clipBot)
	case settingsTabUtilities:
		return s.drawTabUtilities(x, y, w, clipTop, clipBot)
	default:
		return y
	}
}

// --- Tab 0: Cài đặt chung ---
func (s *settingsModalState) drawTabGeneral(x, y, w, clipTop, clipBot int) int {
	p := theme
	y = s.drawCardHeader(x, y, w, "Ngôn ngữ", "")
	s.drawCardBox(x, y, w, 56)
	langOpts := []settingsDropdownOption{
		{value: "VI", label: "Tiếng Việt"},
		{value: "EN", label: "English"},
	}
	s.drawDropdownRow(x, y+3, w, "gen:lang", "Thay đổi ngôn ngữ", 132, s.prefs.Language, langOpts, clipTop, clipBot, func(val string) {
		s.prefs.Language = val
		saveSettingsModalPrefs()
		if online != nil && online.c != nil {
			c := online.c
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				err := updateAccountLanguage(ctx, c, val)
				s.postAsync(func() {
					if err != nil {
						s.statusMsg = "Đã lưu thay đổi ngôn ngữ"
						s.statusErr = false
					} else {
						s.statusMsg = "Đã cập nhật ngôn ngữ"
						s.statusErr = false
					}
				})
			}()
		} else {
			s.statusMsg = "Đã cập nhật ngôn ngữ"
			s.statusErr = false
		}
	})
	y += 74

	y = s.drawCardHeader(x, y, w, "Khởi động & ghi nhớ tài khoản", "")
	s.drawCardBox(x, y, w, 92)
	y = s.drawToggleRow(x, y, w, "gen:autostart", "Khởi động Zalo khi mở máy", "", s.autoStartOn, false, clipTop, clipBot, func() {
		next := !s.autoStartOn
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := desktopOS.autostart.SetEnabled(ctx, next); err != nil {
			s.statusMsg = "Không thay đổi được cài đặt tự khởi động"
			s.statusErr = true
			return
		}
		s.autoStartOn = next
		desktopOS.mu.Lock()
		dp := desktopOS.prefs
		desktopOS.mu.Unlock()
		dp.AutoStart = next
		var a *archive
		if online != nil {
			a = online.archive
		}
		_ = desktopOS.savePrefs(a, dp)
		s.statusMsg = "Đã cập nhật khởi động cùng hệ thống"
		s.statusErr = false
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawToggleRow(x, y, w, "gen:remember", "Ghi nhớ tài khoản đăng nhập", "", s.prefs.RememberAccount, false, clipTop, clipBot, func() {
		s.prefs.RememberAccount = !s.prefs.RememberAccount
		saveSettingsModalPrefs()
		if s.prefs.RememberAccount {
			s.statusMsg = "Đã bật ghi nhớ tài khoản đăng nhập"
		} else {
			s.statusMsg = "Áp dụng cho lần đăng nhập tiếp theo"
		}
		s.statusErr = false
	})
	return y + 16
}

// --- Tab 1: Tài khoản và bảo mật ---
func (s *settingsModalState) drawTabSecurity(x, y, w, clipTop, clipBot int) int {
	switch s.subpage {
	case "PASSWORD":
		return s.drawSecurityPasswordSubpage(x, y, w, clipTop, clipBot)
	case "LOCK_MAIN", "LOCK_COMP":
		return s.drawSecurityLockSubpage(x, y, w, clipTop, clipBot)
	case "LOCK_REMOVE":
		return s.drawSecurityLockRemoveSubpage(x, y, w, clipTop, clipBot)
	case "2FA_OTP":
		return s.drawSecurity2FASubpage(x, y, w, clipTop, clipBot)
	case "DEVICES":
		return s.drawSecurityDevicesSubpage(x, y, w, clipTop, clipBot)
	}

	// Main Tab 1 view
	y = s.drawCardHeader(x, y, w, "Mật khẩu đăng nhập", "")
	s.drawCardBox(x, y, w, 46)
	pwdLabel := "Đổi mật khẩu"
	if s.hasPasswordRead && !s.hasPassword {
		pwdLabel = "Tạo mật khẩu đăng nhập"
	}
	y = s.drawNextPageRow(x, y, w, "sec:pwd", pwdLabel, "", false, clipTop, clipBot, func() {
		s.subpage = "PASSWORD"
		s.pwdCurrent, s.pwdNew, s.pwdConfirm = "", "", ""
		s.activeField = "pwdCurrent"
		s.scroll = 0
	})
	y += 18

	y = s.drawCardHeader(x, y, w, "Khóa màn hình Zalo", "Khóa màn hình Zalo của bạn bằng Ctrl + L, khi bạn không sử dụng máy tính.")
	s.drawCardBox(x, y, w, 46)
	lockStatus := "Đã tắt"
	if screenLock.enabled() {
		lockStatus = "Đang bật"
	}
	y = s.drawNextPageRow(x, y, w, "sec:lock", "Khóa màn hình Zalo", lockStatus, false, clipTop, clipBot, func() {
		clear(s.lockInput1)
		clear(s.lockInput2)
		s.lockInput1, s.lockInput2, s.lockErr = nil, nil, ""
		s.lockField = 0
		if screenLock.enabled() {
			s.subpage = "LOCK_MAIN"
		} else {
			s.subpage = "LOCK_COMP"
			s.activeField = "lock1"
		}
		s.scroll = 0
	})
	y += 18

	y = s.drawCardHeader(x, y, w, "Bảo mật 2 lớp", "Tăng cường bảo vệ khi đăng nhập tài khoản trên thiết bị mới.")
	s.drawCardBox(x, y, w, 58)
	twoFASub := "Yêu cầu mã xác thực OTP khi thay đổi"
	if s.twoFAKnown {
		if s.twoFAEnabled {
			twoFASub = "Đang bật bảo mật 2 lớp"
		} else {
			twoFASub = "Đang tắt bảo mật 2 lớp"
		}
	}
	y = s.drawToggleRow(x, y, w, "sec:2fa", "Xác thực 2 lớp (2FA)", twoFASub, s.twoFAEnabled, false, clipTop, clipBot, func() {
		s.twoFAPendingOn = !s.twoFAEnabled
		s.otpCode = ""
		s.subpage = "2FA_OTP"
		s.activeField = "otpCode"
		s.scroll = 0
	})
	y += 18

	y = s.drawCardHeader(x, y, w, "Thiết bị đang đăng nhập", "")
	s.drawCardBox(x, y, w, 46)
	devRight := ""
	if s.devicesLoaded && len(s.devices) > 0 {
		devRight = fmt.Sprintf("%d thiết bị", len(s.devices))
	}
	y = s.drawNextPageRow(x, y, w, "sec:devices", "Quản lý thiết bị đang đăng nhập", devRight, false, clipTop, clipBot, func() {
		s.subpage = "DEVICES"
		s.scroll = 0
		s.hydrateDevices()
	})
	return y + 16
}

func (s *settingsModalState) drawSecurityPasswordSubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	s.drawCardBox(x, y, w, 326)
	str(x+16, y+22, 13, "Mật khẩu hiện tại", p.fg, 0)
	s.drawTextBox(rr(x+16, y+34, w-32, 34), "pwdCurrent", s.pwdCurrent, "Nhập mật khẩu hiện tại", true)
	str(x+16, y+86, 13, "Mật khẩu mới", p.fg, 0)
	s.drawTextBox(rr(x+16, y+98, w-32, 34), "pwdNew", s.pwdNew, "Nhập mật khẩu mới", true)
	str(x+16, y+150, 13, "Nhập lại mật khẩu mới", p.fg, 0)
	s.drawTextBox(rr(x+16, y+162, w-32, 34), "pwdConfirm", s.pwdConfirm, "Xác nhận mật khẩu mới", true)

	btnR := rr(x+w-136, y+208, 120, 34)
	canSave := strings.TrimSpace(s.pwdCurrent) != "" && strings.TrimSpace(s.pwdNew) != "" && s.pwdNew == s.pwdConfirm
	bg := p.btnPrimaryOff
	fg := p.btnPrimaryOffFG
	if canSave {
		bg = p.btnPrimary
		fg = p.btnPrimaryFG
	}
	box(int(btnR.X), int(btnR.Y), int(btnR.W), int(btnR.H), 4, bg)
	center(int(btnR.X+btnR.W/2), int(btnR.Y+btnR.H/2), 14, "Cập nhật", fg, 1)
	if canSave {
		s.addHit(btnR, "sec:pwdSave", func() {
			if online == nil || online.c == nil {
				s.statusMsg = "Cần kết nối tài khoản để đổi mật khẩu"
				s.statusErr = true
				return
			}
			curPwd, newPwd := s.pwdCurrent, s.pwdNew
			c := online.c
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				res := newSessionController(c).UpdatePassword(ctx, curPwd, newPwd)
				s.postAsync(func() {
					if res.Kind != authErrNone {
						s.statusMsg = res.UserMessage
						s.statusErr = true
						return
					}
					s.pwdCurrent, s.pwdNew, s.pwdConfirm = "", "", ""
					s.subpage = ""
					s.statusMsg = "Đã cập nhật mật khẩu"
					s.statusErr = false
				})
			}()
		})
	}
	return y + 274
}

func (s *settingsModalState) drawSecurityLockSubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	if !screenLock.enabled() || s.subpage == "LOCK_COMP" {
		// Inline LOCK_COMP: 2 simultaneous 4-char inputs
		s.drawCardBox(x, y, w, 232)
		str(x+16, y+22, 13, "Nhập mã khóa (4 ký tự)", p.fg, 0)
		in1 := rr(x+16, y+34, w-32, 36)
		drawMaskedPassField(in1, s.lockInput1, "Mã khóa (4 ký tự)", s.activeField == "lock1", s.lockErr != "")
		s.addHit(in1, "sec:lock1", func() { s.activeField = "lock1"; s.lockField = 0 })

		str(x+16, y+88, 13, "Nhập lại mã khóa", p.fg, 0)
		in2 := rr(x+16, y+100, w-32, 36)
		drawMaskedPassField(in2, s.lockInput2, "Mã khóa (4 ký tự)", s.activeField == "lock2", s.lockErr != "")
		s.addHit(in2, "sec:lock2", func() { s.activeField = "lock2"; s.lockField = 1 })

		if s.lockErr != "" {
			str(x+16, y+150, 12, trim(s.lockErr, w-32, 12, 0), p.err, 0)
		}

		btnR := rr(x+w-136, y+180, 120, 36)
		ready := len(s.lockInput1) == appLockPassLen && len(s.lockInput2) == appLockPassLen
		bg, fg := p.btnPrimaryOff, p.btnPrimaryOffFG
		if ready {
			bg, fg = p.btnPrimary, p.btnPrimaryFG
		}
		box(int(btnR.X), int(btnR.Y), int(btnR.W), int(btnR.H), 4, bg)
		center(int(btnR.X+btnR.W/2), int(btnR.Y+btnR.H/2), 14, "Tạo mã khóa", fg, 1)
		s.addHit(btnR, "sec:lockCreate", func() {
			s.submitInlineLockCreate()
		})
		return y + 248
	}

	// LOCK_MAIN: enabled controls (Lock Now, Auto-lock timeout dropdown, Change, Remove)
	s.drawCardBox(x, y, w, 146)
	y = s.drawNextPageRow(x, y, w, "sec:lockNow", "Khóa màn hình ngay", "Ctrl + L", false, clipTop, clipBot, func() {
		closeSettingsModal()
		screenLock.start("unlock")
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	autoOpts := []settingsDropdownOption{
		{value: "0", label: "Không tự khóa"},
		{value: "1", label: "Sau 1 phút"},
		{value: "5", label: "Sau 5 phút"},
		{value: "10", label: "Sau 10 phút"},
		{value: "15", label: "Sau 15 phút"},
		{value: "30", label: "Sau 30 phút"},
		{value: "60", label: "Sau 60 phút"},
	}
	y = s.drawDropdownRow(x, y, w, "sec:lockIdle", "Tự động khóa khi không thao tác", 156, strconv.Itoa(screenLock.prefs.Minutes), autoOpts, clipTop, clipBot, func(val string) {
		mins, _ := strconv.Atoi(val)
		np := screenLock.prefs
		np.Minutes = mins
		if screenLock.store(np) {
			screenLock.lastInput = screenLock.now()
			s.statusMsg = "Đã cập nhật thời gian tự động khóa"
			s.statusErr = false
		} else {
			s.statusMsg = screenLock.warning
			s.statusErr = true
		}
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawNextPageRow(x, y, w, "sec:lockChange", "Đổi mã khóa màn hình", "", false, clipTop, clipBot, func() {
		openAppLockCreateModal(false)
	})
	y += 16

	s.drawCardBox(x, y, w, 46)
	y = s.drawNextPageRow(x, y, w, "sec:lockDel", "Xóa mã khóa màn hình", "", true, clipTop, clipBot, func() {
		clear(s.lockInput1)
		s.lockInput1, s.lockErr = nil, ""
		s.subpage = "LOCK_REMOVE"
		s.activeField = "lock1"
	})
	return y + 16
}

func (s *settingsModalState) submitInlineLockCreate() {
	if len(s.lockInput1) != appLockPassLen || len(s.lockInput2) != appLockPassLen {
		s.lockErr = "Vui lòng nhập đủ 4 ký tự"
		return
	}
	if !hmac.Equal(s.lockInput1, s.lockInput2) {
		s.lockErr = "Mã khóa xác nhận không đúng"
		return
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		s.lockErr = "Không tạo được mã khóa"
		return
	}
	next := screenLockPrefs{
		Salt:     salt,
		Verifier: pinVerifier(s.lockInput1, salt),
		Minutes:  screenLock.prefs.Minutes,
		PassLen:  appLockPassLen,
	}
	clear(s.lockInput1)
	clear(s.lockInput2)
	s.lockInput1, s.lockInput2 = nil, nil
	if len(next.Verifier) != 32 || !screenLock.store(next) {
		s.lockErr = screenLock.warning
		return
	}
	screenLock.resetLockoutState()
	s.lockErr = ""
	s.subpage = "LOCK_MAIN"
	s.activeField = ""
	s.statusMsg = "Đặt mã khóa thành công (Ctrl + L để khóa)"
	s.statusErr = false
}

func (s *settingsModalState) drawSecurityLockRemoveSubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	s.drawCardBox(x, y, w, 166)
	str(x+16, y+22, 13, "Nhập mã khóa hiện tại để xóa khóa màn hình", p.sub, 0)
	in1 := rr(x+16, y+42, w-32, 36)
	drawMaskedPassField(in1, s.lockInput1, "Mã khóa (4 ký tự)", s.activeField == "lock1", s.lockErr != "")
	s.addHit(in1, "sec:lockRemIn", func() { s.activeField = "lock1" })
	if s.lockErr != "" {
		str(x+16, y+92, 12, trim(s.lockErr, w-32, 12, 0), p.err, 0)
	}
	btnR := rr(x+w-132, y+116, 116, 36)
	ready := screenLock.validInputLen(len(s.lockInput1))
	bg, fg := p.tile, p.fgDisabled
	if ready {
		bg, fg = p.btnDangerTonal, p.btnDangerTonalFG
	}
	box(int(btnR.X), int(btnR.Y), int(btnR.W), int(btnR.H), 4, bg)
	center(int(btnR.X+btnR.W/2), int(btnR.Y+btnR.H/2), 14, "Xóa mã khóa", fg, 1)
	s.addHit(btnR, "sec:lockRemSubmit", func() {
		s.submitInlineLockRemove()
	})
	return y + 182
}

func (s *settingsModalState) submitInlineLockRemove() {
	if !screenLock.validInputLen(len(s.lockInput1)) {
		s.lockErr = "Nhập đủ 4 ký tự mã khóa"
		return
	}
	derived := pinVerifier(s.lockInput1, screenLock.prefs.Salt)
	ok := hmac.Equal(screenLock.prefs.Verifier, derived)
	clear(derived)
	clear(s.lockInput1)
	s.lockInput1 = nil
	if !ok {
		s.lockErr = "Sai mã khóa. Vui lòng nhập lại"
		return
	}
	if !screenLock.store(screenLockPrefs{}) {
		s.lockErr = screenLock.warning
		return
	}
	screenLock.resetLockoutState()
	s.lockErr = ""
	s.subpage = ""
	s.activeField = ""
	s.statusMsg = "Đã xóa mã khóa màn hình"
	s.statusErr = false
}

func (s *settingsModalState) drawSecurity2FASubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	s.drawCardBox(x, y, w, 218)
	actionTitle := "Bật xác thực 2 lớp (2FA)"
	if !s.twoFAPendingOn {
		actionTitle = "Tắt xác thực 2 lớp (2FA)"
	}
	str(x+16, y+22, 14, actionTitle, p.fg, 1)
	str(x+16, y+44, 12, "Nhập mã OTP gửi về điện thoại để xác nhận thay đổi.", p.sub, 0)

	str(x+16, y+72, 13, "Số điện thoại (nếu yêu cầu gửi OTP)", p.fg, 0)
	s.drawTextBox(rr(x+16, y+84, w-136, 34), "otpPhone", s.otpPhone, "+84...", false)
	sendR := rr(x+w-112, y+84, 96, 34)
	box(int(sendR.X), int(sendR.Y), int(sendR.W), int(sendR.H), 4, p.btnTonal)
	center(int(sendR.X+sendR.W/2), int(sendR.Y+sendR.H/2), 13, "Gửi OTP", p.btnTonalFG, 1)
	s.addHit(sendR, "sec:sendOTP", func() {
		if online == nil || online.c == nil {
			s.statusMsg = "Cần kết nối tài khoản để yêu cầu OTP"
			s.statusErr = true
			return
		}
		phone := strings.TrimSpace(s.otpPhone)
		c := online.c
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			_, f := newSessionController(c).RequestActiveCode(ctx, otpChannelZalo, zalo.ActiveCodeReq{PhoneNumber: phone})
			s.postAsync(func() {
				if f.Kind != authErrNone {
					s.statusMsg = f.UserMessage
					s.statusErr = true
					return
				}
				s.statusMsg = "Đã gửi mã OTP xác thực"
				s.statusErr = false
			})
		}()
	})

	str(x+16, y+132, 13, "Mã xác thực OTP", p.fg, 0)
	s.drawTextBox(rr(x+16, y+144, w-152, 34), "otpCode", s.otpCode, "Nhập mã OTP", false)

	applyR := rr(x+w-128, y+144, 112, 34)
	box(int(applyR.X), int(applyR.Y), int(applyR.W), int(applyR.H), 4, p.btnPrimary)
	center(int(applyR.X+applyR.W/2), int(applyR.Y+applyR.H/2), 13, "Xác nhận", p.btnPrimaryFG, 1)
	s.addHit(applyR, "sec:apply2FA", func() {
		target := s.twoFAPendingOn
		otp := strings.TrimSpace(s.otpCode)
		if online == nil || online.c == nil {
			s.twoFAEnabled = target
			s.twoFAKnown = true
			s.subpage = ""
			s.statusMsg = "Đã cập nhật xác thực 2 lớp"
			s.statusErr = false
			return
		}
		c := online.c
		phone := strings.TrimSpace(s.otpPhone)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			ctrl := newSessionController(c)
			if phone != "" && otp != "" {
				if _, f := ctrl.ValidateActiveCode(ctx, zalo.ValidateActiveCodeReq{PhoneNumber: phone, OTPCode: otp}); f.Kind != authErrNone {
					s.postAsync(func() { s.statusMsg = f.UserMessage; s.statusErr = true })
					return
				}
			}
			enableVal := 0
			if target {
				enableVal = 1
			}
			payload := map[string]any{"enable": enableVal}
			if otp != "" {
				payload["otp"] = otp
			}
			_, f := ctrl.Update2FA(ctx, payload)
			s.postAsync(func() {
				if f.Kind != authErrNone {
					s.statusMsg = f.UserMessage
					s.statusErr = true
					return
				}
				s.twoFAEnabled = target
				s.twoFAKnown = true
				s.otpCode = ""
				s.subpage = ""
				s.statusMsg = "Đã cập nhật cài đặt bảo mật 2 lớp"
				s.statusErr = false
			})
		}()
	})
	return y + 234
}

func (s *settingsModalState) drawSecurityDevicesSubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	if !s.devicesLoaded {
		s.hydrateDevices()
		s.drawCardBox(x, y, w, 64)
		center(x+w/2, y+32, 13, "Đang tải danh sách thiết bị…", p.sub, 0)
		return y + 80
	}
	if s.devicesErr != "" {
		s.drawCardBox(x, y, w, 72)
		center(x+w/2, y+36, 13, trim(s.devicesErr, w-32, 13, 0), p.err, 0)
		return y + 88
	}
	if len(s.devices) == 0 {
		s.drawCardBox(x, y, w, 64)
		center(x+w/2, y+32, 13, "Chỉ có thiết bị hiện tại đang đăng nhập", p.sub, 0)
		return y + 80
	}
	cardH := len(s.devices)*56 + 8
	s.drawCardBox(x, y, w, cardH)
	for i, dev := range s.devices {
		ry := y + 4 + i*56
		if i > 0 {
			fill(x+16, ry, w-32, 1, p.lightLine)
		}
		name := strings.TrimSpace(dev.DeviceName)
		if name == "" {
			name = "Thiết bị Zalo"
		}
		if dev.IsCurrent {
			name += " (Thiết bị hiện tại)"
		}
		detail := strings.TrimSpace(dev.Platform)
		if dev.LoginTime > 0 {
			ts := dev.LoginTime
			if ts > 1_000_000_000_000 {
				ts /= 1000
			}
			when := time.Unix(ts, 0).Format("15:04 · 02/01/2006")
			if detail != "" {
				detail += " · " + when
			} else {
				detail = when
			}
		}
		ico("User_24_Line", x+28, ry+28, 20, p.accent)
		str(x+52, ry+19, 14, trim(name, w-72, 14, 1), p.fg, 1)
		str(x+52, ry+39, 12, trim(detail, w-72, 12, 0), p.sub, 0)
	}
	return y + cardH + 16
}

// --- Tab 2: Quyền riêng tư (10 Mapped PrivacySettingsConfig Controls + Blocked List) ---
func (s *settingsModalState) drawTabPrivacy(x, y, w, clipTop, clipBot int) int {
	if s.subpage == "BLOCK_MEMBER" {
		return s.drawPrivacyBlockedSubpage(x, y, w, clipTop, clipBot)
	}
	p := theme
	pr := &s.privacy

	// Card 1: Cá nhân (controls #1 and #2)
	y = s.drawCardHeader(x, y, w, "Cá nhân", "")
	s.drawCardBox(x, y, w, 96)
	dobOpts := []settingsDropdownOption{
		{value: "0", label: "Không hiện"},
		{value: "1", label: "Hiện đầy đủ ngày, tháng, năm"},
		{value: "2", label: "Chỉ hiện ngày, tháng"},
	}
	y = s.drawDropdownRow(x, y, w, "priv:view_birthday", "Hiện ngày sinh", 206, strconv.Itoa(pr.ViewBirthday), dobOpts, clipTop, clipBot, func(val string) {
		iv, _ := strconv.Atoi(val)
		s.updatePrivacyKey("view_birthday", iv, func() { s.privacy.ViewBirthday = iv })
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawToggleRow(x, y, w, "priv:show_online_status", "Hiển thị trạng thái truy cập", "", pr.ShowOnlineStatus, false, clipTop, clipBot, func() {
		next := !s.privacy.ShowOnlineStatus
		s.updatePrivacyKey("show_online_status", boolInt(next), func() { s.privacy.ShowOnlineStatus = next })
	})
	y += 18

	// Card 2: Tin nhắn và cuộc gọi (controls #3, #4, #5)
	y = s.drawCardHeader(x, y, w, "Tin nhắn và cuộc gọi", "")
	s.drawCardBox(x, y, w, 146)
	y = s.drawToggleRow(x, y, w, "priv:display_seen_status", "Hiện trạng thái \"Đã xem\"", "", pr.DisplaySeenStatus, false, clipTop, clipBot, func() {
		next := !s.privacy.DisplaySeenStatus
		s.updatePrivacyKey("display_seen_status", boolInt(next), func() {
			s.privacy.DisplaySeenStatus = next
			if groups != nil {
				o := personal()
				o.Sharing.Seen = next
				o.Sharing.DefaultsApplied = true
				_ = o.save()
				if online != nil {
					online.sharing.updateSharing(o.Sharing)
				}
			}
		})
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	msgOpts := []settingsDropdownOption{
		{value: "1", label: "Tất cả mọi người"},
		{value: "2", label: "Bạn bè"},
	}
	y = s.drawDropdownRow(x, y, w, "priv:receive_message", "Cho phép nhắn tin", 168, strconv.Itoa(pr.ReceiveMessage), msgOpts, clipTop, clipBot, func(val string) {
		iv, _ := strconv.Atoi(val)
		s.updatePrivacyKey("receive_message", iv, func() { s.privacy.ReceiveMessage = iv })
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	callOpts := []settingsDropdownOption{
		{value: "2", label: "Bạn bè"},
		{value: "4", label: "Bạn bè và người lạ từng liên hệ"},
		{value: "3", label: "Tất cả mọi người"},
	}
	y = s.drawDropdownRow(x, y, w, "priv:accept_stranger_call", "Cho phép gọi điện", 214, strconv.Itoa(pr.AcceptStrangerCall), callOpts, clipTop, clipBot, func(val string) {
		iv, _ := strconv.Atoi(val)
		s.updatePrivacyKey("accept_stranger_call", iv, func() { s.privacy.AcceptStrangerCall = iv })
	})
	y += 18

	// Card 3: Nguồn tìm kiếm (control #6)
	y = s.drawCardHeader(x, y, w, "Nguồn tìm kiếm", "")
	s.drawCardBox(x, y, w, 58)
	y = s.drawToggleRow(x, y, w, "priv:add_friend_via_phone", "Cho phép người lạ tìm thấy qua số điện thoại", "Người khác có thể tìm và kết bạn bằng số điện thoại của bạn", pr.AddFriendViaPhone, false, clipTop, clipBot, func() {
		next := !s.privacy.AddFriendViaPhone
		s.updatePrivacyKey("add_friend_via_phone", boolInt(next), func() { s.privacy.AddFriendViaPhone = next })
	})
	y += 18

	// Card 4: Cho phép người lạ kết bạn (controls #7, #8, #9, #10)
	y = s.drawCardHeader(x, y, w, "Cho phép người lạ kết bạn", "")
	s.drawCardBox(x, y, w, 168)
	y = s.drawCheckboxRow(x, y, w, "priv:add_friend_via_qr", "Mã QR của tôi", pr.AddFriendViaQR, clipTop, clipBot, func() {
		next := !s.privacy.AddFriendViaQR
		s.updatePrivacyKey("add_friend_via_qr", boolInt(next), func() { s.privacy.AddFriendViaQR = next })
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawCheckboxRow(x, y, w, "priv:add_friend_via_group", "Nhóm chung", pr.AddFriendViaGroup, clipTop, clipBot, func() {
		next := !s.privacy.AddFriendViaGroup
		s.updatePrivacyKey("add_friend_via_group", boolInt(next), func() { s.privacy.AddFriendViaGroup = next })
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawCheckboxRow(x, y, w, "priv:add_friend_via_contact", "Danh thiếp Zalo", pr.AddFriendViaContact, clipTop, clipBot, func() {
		next := !s.privacy.AddFriendViaContact
		s.updatePrivacyKey("add_friend_via_contact", boolInt(next), func() { s.privacy.AddFriendViaContact = next })
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawCheckboxRow(x, y, w, "priv:display_on_recommend_friend", "Gợi ý \"Có thể bạn quen\"", pr.DisplayOnRecommendFriend, clipTop, clipBot, func() {
		next := !s.privacy.DisplayOnRecommendFriend
		s.updatePrivacyKey("display_on_recommend_friend", boolInt(next), func() { s.privacy.DisplayOnRecommendFriend = next })
	})
	y += 18

	// Card 5: Chặn tin nhắn -> Danh sách chặn subpage
	y = s.drawCardHeader(x, y, w, "Chặn tin nhắn", "")
	s.drawCardBox(x, y, w, 46)
	blockedRight := ""
	if s.blockedLoaded {
		blockedRight = fmt.Sprintf("%d", len(s.blocked))
	}
	y = s.drawNextPageRow(x, y, w, "priv:blocked", "Danh sách chặn", blockedRight, false, clipTop, clipBot, func() {
		s.subpage = "BLOCK_MEMBER"
		s.scroll = 0
		s.hydrateBlockedList()
	})
	return y + 16
}

func (s *settingsModalState) drawPrivacyBlockedSubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	if !s.blockedLoaded {
		s.drawCardBox(x, y, w, 64)
		center(x+w/2, y+32, 13, "Đang tải danh sách chặn…", p.sub, 0)
		return y + 80
	}
	if s.blockedErr != "" {
		s.drawCardBox(x, y, w, 64)
		center(x+w/2, y+32, 13, trim(s.blockedErr, w-32, 13, 0), p.err, 0)
		return y + 80
	}
	if len(s.blocked) == 0 {
		s.drawCardBox(x, y, w, 72)
		center(x+w/2, y+36, 14, "Danh sách chặn đang trống", p.sub, 0)
		return y + 88
	}
	cardH := len(s.blocked)*60 + 8
	s.drawCardBox(x, y, w, cardH)
	for i, b := range s.blocked {
		ry := y + 4 + i*60
		if i > 0 {
			fill(x+16, ry, w-32, 1, p.lightLine)
		}
		if ry+60 > clipTop && ry < clipBot {
			drawMemberAvatar(-1, b.UID.String(), b.Name, b.Avatar, x+16, ry+10, 40)
			str(x+68, ry+30, 14, trim(b.Name, w-170, 14, 1), p.fg, 1)
			btnR := rr(x+w-96, ry+15, 80, 30)
			bg := p.btnTonal
			if s.isHover("unblock:"+b.UID.String(), btnR) {
				bg = p.btnTonalHover
			}
			box(int(btnR.X), int(btnR.Y), int(btnR.W), int(btnR.H), 4, bg)
			center(int(btnR.X+btnR.W/2), int(btnR.Y+btnR.H/2), 13, "Bỏ chặn", p.btnTonalFG, 1)
			entry := b
			s.addHit(btnR, "unblock:"+entry.UID.String(), func() {
				if online == nil || online.c == nil {
					s.blocked = slices.DeleteFunc(s.blocked, func(u blockedUserEntry) bool { return u.UID == entry.UID })
					s.statusMsg = "Đã bỏ chặn " + entry.Name
					s.statusErr = false
					return
				}
				c := online.c
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()
					err := c.Friend.Unblock(ctx, entry.UID)
					s.postAsync(func() {
						if err != nil {
							s.statusMsg = "Không thể bỏ chặn " + entry.Name
							s.statusErr = true
							return
						}
						s.blocked = slices.DeleteFunc(s.blocked, func(u blockedUserEntry) bool { return u.UID == entry.UID })
						s.statusMsg = "Đã bỏ chặn " + entry.Name
						s.statusErr = false
					})
				}()
			})
		}
	}
	return y + cardH + 16
}

// --- Tab 3: Đồng bộ và sao lưu ---
func (s *settingsModalState) drawTabSync(x, y, w, clipTop, clipBot int) int {
	p := theme
	if s.statusMsg != "" {
		bannerH := 34
		bg := p.infoBg
		ink := p.accent
		ic := "Info_24_Line"
		if s.statusErr {
			bg = p.surfaceSubtle
			ink = p.err
			ic = "Warning_Circle_24_Line"
		}
		box(x, y, w, bannerH, 6, bg)
		ico(ic, x+16, y+bannerH/2, 16, ink)
		str(x+32, y+bannerH/2, 12, trim(s.statusMsg, w-44, 12, 1), ink, 1)
		y += bannerH + 10
	}
	var activeSnap TransferSnapshot
	if mgr := existingPhoneTransferForNetwork(online); mgr != nil {
		activeSnap = mgr.presentationSnapshot()
		if activeSnap.State != TransferIdle || activeSnap.RecoveryPending || activeSnap.DisposePending {
			bannerH := 40
			bg := p.infoBg
			ink := p.accent
			ic := "icon-outline-sync"
			if activeSnap.State == TransferFailed {
				bg = p.surfaceSubtle
				ink = p.err
				ic = "Warning_Circle_24_Line"
			} else if activeSnap.State == TransferCompleted {
				ink = p.success
				ic = "Check_Circle_24_Filled"
			}
			bannerR := rr(x, y, w, bannerH)
			box(x, y, w, bannerH, 6, bg)
			ico(ic, x+18, y+bannerH/2, 16, ink)
			statusLine := activeSnap.StatusLabel
			if isActiveTransferState(activeSnap.State) {
				statusLine, _, _ = transferActivityText(activeSnap, mgr.IsMobileIdle())
			} else if activeSnap.State == TransferCompleted && activeSnap.ImportedMessages > 0 {
				statusLine = fmt.Sprintf("%s · %d tin nhắn", activeSnap.StatusLabel, activeSnap.ImportedMessages)
			}
			str(x+36, y+bannerH/2, 12, trim(statusLine, w-48, 12, 1), ink, 1)
			if y+bannerH > clipTop && y < clipBot {
				s.addHit(bannerR, "sync:status", func() {
					closeSettingsModal()
					openPhoneTransferStatusSheet(mgr)
				})
			}
			y += bannerH + 10
		}
	}

	// sync-msg-setting-popup has one vertical stack. The version picker is
	// opened by the sync card only, so there is no duplicate row of actions.
	cfg := currentPhonePolicy()
	showBackup := cfg.BackupEnabled
	if showBackup {
		y = s.drawCardHeader(x, y, w, "Chọn phương thức:", "")
	}
	ready := phoneTransferAvailableForNetwork(online)
	card := func(key, icon, title, desc string, backup bool) {
		const h = 176
		r := rr(x, y, w, h)
		s.drawCardBox(x, y, w, h)
		if s.isHover(key, r) {
			strokeBox(x, y, w, h, 8, p.accent)
		}
		lines := wrapText(desc, w-32, 3)
		middle := x + w/2
		top := y + (h-40-16-21-2-20*len(lines))/2
		ico(icon, middle, top+20, 40, p.accent)
		center(middle, top+66, 14, title, p.fg, 1)
		for i, line := range lines {
			center(middle, top+89+i*20, 13, line, p.sub, 0)
		}
		if y+h > clipTop && y < clipBot {
			s.addHit(rr(x, max(y, clipTop), w, min(clipBot, y+h)-max(y, clipTop)), key, func() {
				if !ready || !phoneTransferAvailableForNetwork(online) {
					s.statusMsg, s.statusErr = "Cần đăng nhập với chế độ lưu lịch sử trên máy để đồng bộ tin nhắn", true
					return
				}
				m := phoneTransferForNetwork(online)
				if m == nil {
					return
				}
				snap := m.presentationSnapshot()
				closeSettingsModal()
				if isActiveTransferState(snap.State) || snap.CanRetryAck || snap.DisposePending || snap.RecoveryPending {
					if backup != (snap.Mode == ModePCBackupUpload) {
						notice("Không thể thực hiện do đang sao lưu hoặc đồng bộ tin nhắn")
					}
					openPhoneTransferStatusSheet(m)
					return
				}
				if backup {
					showBackupConfirmation(m)
				} else {
					openPhoneProtocolSheet(m, phoneSyncSettings)
				}
			})
		}
		y += h + 12
	}
	// An old snapshot may have no flags. Keep its sync card available for
	// refreshing the config on demand. Explicit denials are respected.
	if canShowSyncSettings(cfg) {
		card("sync:phone2pc", "Backup_24_Line", "Đồng bộ tin nhắn", "Đồng bộ tin nhắn từ điện thoại sang Zalo PC", false)
	}
	if showBackup {
		card("sync:pc2phone", "CloudUpload_24_Line", "Sao lưu tin nhắn", "Tạo bản sao lưu tin nhắn văn bản trên Zalo PC để khôi phục trên điện thoại", true)
	}
	if !showBackup && !canShowSyncSettings(cfg) {
		center(x+w/2, y+22, 13, trim("Tài khoản chưa được bật đồng bộ tin nhắn", w-24, 13, 0), p.sub, 0)
		y += 44
	}
	return y
}

// The login confirmation is governed by the account and the existing
// saved preference. It is not another settings action on the PC sync tab.

// --- Tab 4: Quản lý dữ liệu ---
func (s *settingsModalState) drawTabStorage(x, y, w, clipTop, clipBot int) int {
	if s.subpage == "CHAT_DATA" {
		return s.drawStorageChatDataSubpage(x, y, w, clipTop, clipBot)
	}
	p := theme
	bd := s.storage

	y = s.drawCardHeader(x, y, w, "Dung lượng lưu trữ trên máy", "")
	s.drawCardBox(x, y, w, 258)

	// Total disk header + segmented disk bar
	str(x+16, y+22, 14, "Tổng dung lượng đang dùng", p.fg, 1)
	end(x+w-16, y+22, 14, dataSize(bd.TotalDiskBytes), p.accent, 1)

	barX, barY, barW, barH := x+16, y+40, w-32, 10
	box(barX, barY, barW, barH, 5, p.tile)
	total := bd.TotalDiskBytes
	if total > 0 {
		segs := []struct {
			bytes int64
			col   uint32
		}{
			{bd.ArchiveBytes, p.accents.blue.bg},
			{bd.DownloadsBytes, p.accents.green.bg},
			{bd.StagingBytes, p.accents.orange.bg},
			{bd.ExportsBytes, p.accents.purple.bg},
		}
		curX := barX
		for _, sg := range segs {
			if sg.bytes <= 0 {
				continue
			}
			sw := int(int64(barW) * sg.bytes / total)
			if sw < 4 {
				sw = 4
			}
			if curX+sw > barX+barW {
				sw = barX + barW - curX
			}
			if sw > 0 {
				box(curX, barY, sw, barH, 3, sg.col)
				curX += sw
			}
		}
	}

	// 4 Breakdown cards (2x2 grid)
	bGap := 8
	cw := (w - 32 - bGap) / 2
	cards := [4]struct {
		col   uint32
		label string
		val   string
	}{
		{p.accents.blue.bg, "Lịch sử mã hóa", fmt.Sprintf("%s (%d tin)", dataSize(bd.ArchiveBytes), bd.TotalMessages)},
		{p.accents.green.bg, "Tệp đã tải về", dataSize(bd.DownloadsBytes)},
		{p.accents.orange.bg, "Bộ nhớ đệm & tạm", dataSize(bd.StagingBytes + bd.WALBytes)},
		{p.accents.purple.bg, "Bản xuất dữ liệu", dataSize(bd.ExportsBytes)},
	}
	for i, c := range cards {
		cx := x + 16 + (i%2)*(cw+bGap)
		cy := y + 60 + (i/2)*48
		box(cx, cy, cw, 42, 6, p.field)
		circle(cx+10, cy+16, 8, c.col)
		str(cx+24, cy+14, 12, trim(c.label, cw-32, 12, 0), p.sub, 0)
		str(cx+24, cy+30, 13, trim(c.val, cw-32, 13, 1), p.fg, 1)
	}

	// Exact archive.dir path + Copy / Open folder buttons
	pathStr := bd.ArchiveDir
	if pathStr == "" {
		pathStr = "(Chưa lưu dữ liệu trên máy)"
	}
	str(x+16, y+170, 12, "Thư mục dữ liệu:", p.sub, 0)
	str(x+16, y+188, 12, trim(pathStr, w-196, 12, 0), p.fg, 0)

	copyR := rr(x+w-174, y+171, 74, 28)
	openR := rr(x+w-94, y+171, 78, 28)
	box(int(copyR.X), int(copyR.Y), int(copyR.W), int(copyR.H), 4, p.tile)
	center(int(copyR.X+copyR.W/2), int(copyR.Y+copyR.H/2), 12, "Sao chép", p.fg, 1)
	box(int(openR.X), int(openR.Y), int(openR.W), int(openR.H), 4, p.tile)
	center(int(openR.X+openR.W/2), int(openR.Y+openR.H/2), 12, "Mở thư mục", p.fg, 1)
	if y+200 > clipTop && y < clipBot {
		s.addHit(copyR, "sto:copyDir", func() {
			if bd.ArchiveDir != "" && copyText(bd.ArchiveDir) {
				s.statusMsg = "Đã sao chép đường dẫn thư mục dữ liệu"
				s.statusErr = false
			}
		})
		s.addHit(openR, "sto:openDir", func() {
			if bd.ArchiveDir != "" {
				if err := openFolderInOS(bd.ArchiveDir); err != nil {
					s.statusMsg = "Không mở được thư mục dữ liệu"
					s.statusErr = true
				}
			}
		})
	}

	moveR := rr(x+w-146, y+205, 130, 30)
	moveBg := p.btnTonal
	if s.isHover("sto:moveDir", moveR) {
		moveBg = p.btnTonalHover
	}
	box(int(moveR.X), int(moveR.Y), int(moveR.W), int(moveR.H), 4, moveBg)
	center(int(moveR.X+moveR.W/2), int(moveR.Y+moveR.H/2), 13, "Đổi thư mục", p.btnTonalFG, 1)
	if y+238 > clipTop && y < clipBot {
		s.addHit(moveR, "sto:moveDir", func() { openProfileDataLocationForm() })
	}

	fill(x+16, y+246, w-32, 1, p.lightLine)
	str(x+16, y+270, 14, "Dọn bộ nhớ đệm", p.fg, 0)
	cleanR := rr(x+w-146, y+255, 130, 30)
	cleanBg := p.btnTonal
	if s.isHover("sto:compact", cleanR) {
		cleanBg = p.btnTonalHover
	}
	box(int(cleanR.X), int(cleanR.Y), int(cleanR.W), int(cleanR.H), 4, cleanBg)
	center(int(cleanR.X+cleanR.W/2), int(cleanR.Y+cleanR.H/2), 13, "Dọn bộ nhớ đệm", p.btnTonalFG, 1)
	if y+314 > clipTop && y < clipBot {
		s.addHit(cleanR, "sto:compact", func() {
			if online == nil || online.archive == nil {
				s.statusMsg = "Chưa có dữ liệu trên máy để dọn"
				s.statusErr = false
				return
			}
			arch := online.archive
			go func() {
				err := arch.CompactCache()
				s.postAsync(func() {
					if err != nil {
						s.statusMsg = "Không dọn được bộ nhớ đệm"
						s.statusErr = true
						return
					}
					s.statusMsg = "Đã dọn bộ nhớ đệm thành công"
					s.statusErr = false
					s.hydrateStorage()
				})
			}()
		})
	}
	y += 344

	// Per-conversation Data & Export
	y = s.drawCardHeader(x, y, w, "Dữ liệu trò chuyện", "Quản lý và xuất dữ liệu tin nhắn đã lưu trên máy.")
	s.drawCardBox(x, y, w, 46)
	y = s.drawNextPageRow(x, y, w, "sto:chatData", "Xuất dữ liệu tin nhắn và media", fmt.Sprintf("%d hội thoại", len(bd.Threads)), false, clipTop, clipBot, func() {
		s.subpage = "CHAT_DATA"
		s.scroll = 0
	})
	return y + 16
}

func (s *settingsModalState) drawStorageChatDataSubpage(x, y, w, clipTop, clipBot int) int {
	p := theme
	threads := s.storage.Threads
	if len(threads) == 0 {
		s.drawCardBox(x, y, w, 72)
		center(x+w/2, y+36, 14, "Chưa có dữ liệu trò chuyện đã lưu trên máy", p.sub, 0)
		return y + 88
	}
	cardH := len(threads)*56 + 8
	s.drawCardBox(x, y, w, cardH)
	for i, th := range threads {
		ry := y + 4 + i*56
		if i > 0 {
			fill(x+16, ry, w-32, 1, p.lightLine)
		}
		if ry+56 > clipTop && ry < clipBot {
			name := th.Name
			if name == "" {
				if th.Cloud {
					name = myDocumentsDisplayName()
				} else if th.Direct {
					name = "Hội thoại " + strings.TrimPrefix(th.Thread.String(), "u")
				} else {
					name = "Nhóm " + th.Thread.StripGroupPrefix()
				}
			}
			str(x+16, ry+19, 14, trim(name, w-132, 14, 1), p.fg, 1)
			str(x+16, ry+39, 12, fmt.Sprintf("%d tin · %s", th.MessageCount, dataSize(th.BodyBytes)), p.sub, 0)
			expR := rr(x+w-108, ry+13, 92, 30)
			bg := p.tile
			if s.isHover("sto:exp:"+th.Thread.String(), expR) {
				bg = p.tileHover
			}
			box(int(expR.X), int(expR.Y), int(expR.W), int(expR.H), 4, bg)
			center(int(expR.X+expR.W/2), int(expR.Y+expR.H/2), 12, "Xuất dữ liệu", p.fg, 1)
			tid, tname := th.Thread, name
			s.addHit(expR, "sto:exp:"+tid.String(), func() {
				closeSettingsModal()
				exportLocalChat(tid, tname)
			})
		}
	}
	return y + cardH + 16
}

// --- Tab 5: Giao diện (3 176x120 ImageRadio Cards + OS Theme + Avatar Chat BG) ---
func (s *settingsModalState) drawTabTheme(x, y, w, clipTop, clipBot int) int {
	p := theme
	y = s.drawCardHeader(x, y, w, "Cài đặt giao diện", "")

	// Responsive card width: exact 176x120 when room allows, proportional otherwise.
	gap := 12
	availW := w - 32
	imgW := min(176, max(96, (availW-2*gap)/3))
	imgH := imgW * 120 / 176
	cardH := imgH + 64
	s.drawCardBox(x, y, w, cardH)

	mode := currentThemeMode()
	opts := [3]struct {
		mode  string
		asset string
		label string
	}{
		{themeModeLight, "light", "Sáng"},
		{themeModeDark, "dark", "Tối"},
		{themeModeSystem, "system", "Hệ Thống"},
	}
	totalRowW := imgW*3 + gap*2
	startX := x + (w-totalRowW)/2
	for i, opt := range opts {
		cx := startX + i*(imgW+gap)
		cy := y + 16
		selected := mode == opt.mode
		cardR := rr(cx-4, cy-4, imgW+8, imgH+40)
		if selected {
			box(cx-4, cy-4, imgW+8, imgH+8, 12, p.borderFocus)
			box(cx-2, cy-2, imgW+4, imgH+4, 10, p.bg)
		} else {
			box(cx-2, cy-2, imgW+4, imgH+4, 10, p.borderSubtle)
		}
		if !drawPCAsset(opt.asset, cx, cy, imgW, imgH) {
			bgFill := uint32(0xf4f5f7)
			if opt.mode == themeModeDark {
				bgFill = 0x1d2025
			}
			box(cx, cy, imgW, imgH, 8, bgFill)
		}
		radY := cy + imgH + 22
		radIcon := "radio-unchecked"
		radInk := p.soft
		if selected {
			radIcon = "radio-checked"
			radInk = p.accent
		}
		lw := width(opt.label, 14, 0)
		labelStart := cx + (imgW-(lw+24))/2
		ico(radIcon, labelStart+9, radY, 18, radInk)
		str(labelStart+24, radY, 14, opt.label, p.fg, 0)

		if cy+imgH+40 > clipTop && cy < clipBot {
			m := opt.mode
			s.addHit(cardR, "theme:"+m, func() {
				setThemeMode(m)
			})
		}
	}
	y += cardH + 18

	// Card 2: Hình nền chat ("Sử dụng Avatar làm hình nền", disabled in Dark mode)
	y = s.drawCardHeader(x, y, w, "Hình nền chat", "")
	isDark := theme == night
	sub := ""
	if isDark {
		sub = "Không áp dụng khi đang dùng giao diện Tối"
		s.drawCardBox(x, y, w, 58)
	} else {
		s.drawCardBox(x, y, w, 46)
	}
	y = s.drawToggleRow(x, y, w, "theme:avatarBg", "Sử dụng Avatar làm hình nền", sub, !isDark && s.prefs.AvatarChatBg, isDark, clipTop, clipBot, func() {
		if theme == night {
			return
		}
		s.prefs.AvatarChatBg = !s.prefs.AvatarChatBg
		saveSettingsModalPrefs()
	})
	return y + 16
}

// --- Tab 6: Thông báo ---
func (s *settingsModalState) drawTabNotifications(x, y, w, clipTop, clipBot int) int {
	p := theme
	o := personal()
	opt := o.Alerts
	desktopOS.mu.Lock()
	dp := desktopOS.prefs
	desktopOS.mu.Unlock()
	notifOn := !opt.Silent && dp.NativeNotifications

	saveNotif := func(nextAlert alertOptions, nextDP desktopPrefs) {
		o.Alerts = nextAlert
		_ = o.save()
		var a *archive
		if online != nil {
			a = online.archive
		}
		_ = desktopOS.savePrefs(a, nextDP)
	}

	y = s.drawCardHeader(x, y, w, "Cài đặt thông báo", "Nhận được thông báo mỗi khi có tin nhắn mới")
	s.drawCardBox(x, y, w, 222)

	// Two laptop ImageRadio cards (Bật / Tắt)
	cardW, cardH := 124, 96
	gap := 24
	startX := x + (w-(cardW*2+gap))/2
	for i, onChoice := range []bool{true, false} {
		cx := startX + i*(cardW+gap)
		cy := y + 14
		selected := notifOn == onChoice
		border := p.borderSubtle
		if selected {
			border = p.borderFocus
		}
		box(cx, cy, cardW, cardH-22, 8, border)
		box(cx+2, cy+2, cardW-4, cardH-26, 6, p.surfaceSubtle)
		// Stylized laptop screen with or without blue notification toast
		box(cx+18, cy+12, cardW-36, 46, 4, p.bg)
		fill(cx+10, cy+58, cardW-20, 4, p.border)
		if onChoice {
			box(cx+cardW-56, cy+36, 34, 16, 3, p.accent)
		}
		radIcon := "radio-unchecked"
		radInk := p.soft
		if selected {
			radIcon = "radio-checked"
			radInk = p.accent
		}
		lbl := "Bật"
		if !onChoice {
			lbl = "Tắt"
		}
		ico(radIcon, cx+cardW/2-18, cy+cardH-8, 18, radInk)
		str(cx+cardW/2-2, cy+cardH-8, 14, lbl, p.fg, 0)

		hitR := rr(cx, cy, cardW, cardH+6)
		if cy+cardH > clipTop && cy < clipBot {
			val := onChoice
			s.addHit(hitR, fmt.Sprintf("notif:enable:%v", val), func() {
				na, ndp := o.Alerts, dp
				na.Silent = !val
				ndp.NativeNotifications = val
				saveNotif(na, ndp)
			})
		}
	}

	ry := y + 126
	fill(x+16, ry, w-32, 1, p.lightLine)
	ry = s.drawToggleRow(x, ry, w, "notif:mask", "Ẩn nội dung và tên người gửi trong thông báo", "", opt.HideName, false, clipTop, clipBot, func() {
		na := o.Alerts
		na.HideName = !na.HideName
		saveNotif(na, dp)
	})
	fill(x+16, ry, w-32, 1, p.lightLine)
	ry = s.drawToggleRow(x, ry, w, "notif:flash", "Nháy biểu tượng cửa sổ khi có tin mới", "", !opt.NoFlash, false, clipTop, clipBot, func() {
		na := o.Alerts
		na.NoFlash = !na.NoFlash
		saveNotif(na, dp)
	})
	y = ry + 18

	y = s.drawCardHeader(x, y, w, "Âm thanh thông báo", "")
	s.drawCardBox(x, y, w, 46)
	soundDisabled := !notifOn
	y = s.drawToggleRow(x, y, w, "notif:sound", "Phát âm thanh khi có tin nhắn & thông báo mới", "", notifOn && !opt.NoSound, soundDisabled, clipTop, clipBot, func() {
		if !notifOn {
			return
		}
		na := o.Alerts
		na.NoSound = !na.NoSound
		saveNotif(na, dp)
	})
	return y + 16
}

// --- Tab 7: Tin nhắn ---
func (s *settingsModalState) drawTabMessages(x, y, w, clipTop, clipBot int) int {
	p := theme
	y = s.drawCardHeader(x, y, w, "Tin nhắn nhanh & Tự động", "")
	s.drawCardBox(x, y, w, 92)
	y = s.drawNextPageRow(x, y, w, "msg:quick", "Tin nhắn nhanh", "", false, clipTop, clipBot, func() {
		closeSettingsModal()
		quickMessagesManager(nil)
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawNextPageRow(x, y, w, "msg:autoreply", "Trả lời tự động", "", false, clipTop, clipBot, func() {
		closeSettingsModal()
		autoReplies()
	})
	y += 18

	y = s.drawCardHeader(x, y, w, "Thiết lập ẩn trò chuyện", "")
	s.drawCardBox(x, y, w, 46)
	pinStatus := "Đã tắt"
	if online != nil && online.hidden.snapshot.PIN != "" {
		pinStatus = "Đang bật"
	}
	y = s.drawNextPageRow(x, y, w, "msg:hiddenpin", "Mã PIN ẩn trò chuyện", pinStatus, false, clipTop, clipBot, func() {
		closeSettingsModal()
		hiddenConversations()
	})
	y += 18

	y = s.drawCardHeader(x, y, w, "Phân loại & Tải tệp", "")
	s.drawCardBox(x, y, w, 108)
	y = s.drawToggleRow(x, y, w, "msg:priority", "Chia mục Ưu tiên và Khác", "", s.prefs.PriorityOtherSplit, false, clipTop, clipBot, func() {
		s.prefs.PriorityOtherSplit = !s.prefs.PriorityOtherSplit
		saveSettingsModalPrefs()
		if groups != nil {
			if !s.prefs.PriorityOtherSplit {
				groups.other = false
			} else if online != nil {
				online.tabs.needPull = true
			}
			groups.filter()
		}
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	dlDir := s.prefs.DownloadDir
	if dlDir == "" {
		if d, err := safeDownloadDir(); err == nil {
			dlDir = d
		}
	}
	displayDlDir := strings.ReplaceAll(dlDir, "Downloads\\ZaloGo", "Downloads\\Zalo")
	displayDlDir = strings.ReplaceAll(displayDlDir, "Downloads/ZaloGo", "Downloads/Zalo")
	str(x+16, y+18, 13, "File được lưu tại thư mục:", p.fg, 0)
	str(x+16, y+38, 12, trim(displayDlDir, w-120, 12, 0), p.sub, 0)
	openDlR := rr(x+w-96, y+16, 80, 28)
	box(int(openDlR.X), int(openDlR.Y), int(openDlR.W), int(openDlR.H), 4, p.tile)
	center(int(openDlR.X+openDlR.W/2), int(openDlR.Y+openDlR.H/2), 12, "Mở thư mục", p.fg, 1)
	if y+58 > clipTop && y < clipBot {
		s.addHit(openDlR, "msg:openDl", func() {
			if dlDir != "" {
				_ = openFolderInOS(dlDir)
			}
		})
	}
	y += 78

	// Optional image preloading is off for new and migrated accounts.
	y = s.drawCardHeader(x, y, w, "Ảnh trong trò chuyện", "")
	s.drawCardBox(x, y, w, 58)
	y = s.drawToggleRow(x, y, w, "msg:preloadImages", "Tải ảnh trước trong cuộc trò chuyện", "Tải ngầm ảnh gần vị trí đang xem để cuộn nhanh hơn", s.prefs.PreloadImages, false, clipTop, clipBot, func() {
		setPreloadImages(!s.prefs.PreloadImages)
	})
	y += 18

	// Moved from Tab Thông báo into Tab Tin nhắn matching Real Zalo PC.
	y = s.drawCardHeader(x, y, w, "Gợi ý trong khung chat", "")
	s.drawCardBox(x, y, w, 92)
	y = s.drawToggleRow(x, y, w, "msg:sticker", "Gợi ý Sticker khi soạn tin nhắn", "", s.prefs.SuggestSticker, false, clipTop, clipBot, func() {
		s.prefs.SuggestSticker = !s.prefs.SuggestSticker
		saveSettingsModalPrefs()
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawToggleRow(x, y, w, "msg:link", "Gợi ý Link khi soạn tin nhắn", "", s.prefs.SuggestLink, false, clipTop, clipBot, func() {
		s.prefs.SuggestLink = !s.prefs.SuggestLink
		saveSettingsModalPrefs()
	})
	y += 18

	// Runtime-backed chat toggles ("Cài đặt khác")
	y = s.drawCardHeader(x, y, w, "Cài đặt khác", "")
	o := personal()
	ensureDefaultSharing(o)
	toggles := []struct {
		id    string
		label string
		val   bool
		act   func()
	}{
		{"msg:t1", "Nhấn đúp vào tin nhắn để trả lời", s.prefs.DoubleClickReply, func() { s.prefs.DoubleClickReply = !s.prefs.DoubleClickReply; saveSettingsModalPrefs() }},
		{"msg:t4", "Hiển thị trạng thái đang soạn tin", o.Sharing.Typing, func() { o.Sharing.Typing = !o.Sharing.Typing; o.Sharing.DefaultsApplied = true; _ = o.save() }},
	}
	s.drawCardBox(x, y, w, len(toggles)*46)
	for i, tg := range toggles {
		if i > 0 {
			fill(x+16, y, w-32, 1, p.lightLine)
		}
		y = s.drawToggleRow(x, y, w, tg.id, tg.label, "", tg.val, false, clipTop, clipBot, tg.act)
	}
	return y + 16
}

// --- Tab 8: Cài đặt cuộc gọi ---
func (s *settingsModalState) drawTabCall(x, y, w, clipTop, clipBot int) int {
	p := theme
	y = s.drawCardHeader(x, y, w, "Cuộc gọi đến", "")
	s.drawCardBox(x, y, w, 46)
	recvOn := receiveIncomingCallsEnabled()
	y = s.drawToggleRow(x, y, w, "call:receive", "Nhận cuộc gọi đến trên máy tính", "", recvOn, false, clipTop, clipBot, func() {
		saveReceiveIncomingCalls(!recvOn)
		s.statusMsg = "Đã cập nhật trạng thái nhận cuộc gọi"
		s.statusErr = false
	})
	y += 18

	choices := selectedAudio()
	// compact-app-pc.pretty.js:726178-726395. The desktop IPC branch uses
	// device selectors and two opt-in checks for missing audio hardware.
	y = s.drawCardHeader(x, y, w, "Micrô", "")
	s.drawCardBox(x, y, w, 92)

	// Microphone dropdown
	micOpts := []settingsDropdownOption{{value: "", label: "Mặc định của hệ thống"}}
	for _, m := range s.mics {
		micOpts = append(micOpts, settingsDropdownOption{value: m, label: m})
	}
	y = s.drawDropdownRow(x, y, w, "call:mic", "Micrô", 200, choices.Microphone, micOpts, clipTop, clipBot, func(val string) {
		s.statusMsg = chooseCallAudio(activeCall, true, val)
		s.statusErr = false
	})
	y = s.drawCheckboxRow(x, y, w, "call:noMic", "Không nhận cuộc gọi khi thiếu micrô", s.prefs.SkipCallsWithoutMic, clipTop, clipBot, func() {
		s.prefs.SkipCallsWithoutMic = !s.prefs.SkipCallsWithoutMic
		saveSettingsModalPrefs()
	})
	y = s.drawCardHeader(x, y+16, w, "Loa và tai nghe", "")
	s.drawCardBox(x, y, w, 138)

	// Speaker dropdown + Test sound
	spkOpts := []settingsDropdownOption{{value: "", label: "Mặc định của hệ thống"}}
	for _, sp := range s.speakers {
		spkOpts = append(spkOpts, settingsDropdownOption{value: sp, label: sp})
	}
	y = s.drawDropdownRow(x, y, w, "call:spk", "Thiết bị phát", 200, choices.Speaker, spkOpts, clipTop, clipBot, func(val string) {
		s.statusMsg = chooseCallAudio(activeCall, false, val)
		s.statusErr = false
	})
	y = s.drawCheckboxRow(x, y, w, "call:noSpeaker", "Không nhận cuộc gọi khi thiếu loa", s.prefs.SkipCallsWithoutSpeaker, clipTop, clipBot, func() {
		s.prefs.SkipCallsWithoutSpeaker = !s.prefs.SkipCallsWithoutSpeaker
		saveSettingsModalPrefs()
	})
	testR := rr(x+16, y+6, 138, 30)
	tbg := p.btnTonal
	if s.isHover("call:test", testR) {
		tbg = p.btnTonalHover
	}
	box(int(testR.X), int(testR.Y), int(testR.W), int(testR.H), 4, tbg)
	center(int(testR.X+testR.W/2), int(testR.Y+testR.H/2), 13, "Kiểm tra âm thanh", p.btnTonalFG, 1)
	if y+44 > clipTop && y < clipBot {
		s.addHit(testR, "call:test", func() {
			if err := playSpeakerTestSound(selectedAudio().Speaker); err != nil {
				s.statusMsg = friendlyErrorVN(err, "Không thể phát âm thanh kiểm tra")
				s.statusErr = true
			} else {
				s.statusMsg = "Đang phát âm thanh kiểm tra…"
				s.statusErr = false
			}
		})
	}
	y += 46
	y = s.drawCardHeader(x, y+16, w, "Camera", "")
	s.drawCardBox(x, y, w, 96)
	names := s.cameras.names
	if len(names) > 0 {
		opts := []settingsDropdownOption{{value: "", label: "Mặc định của hệ thống"}}
		for _, name := range names {
			opts = append(opts, settingsDropdownOption{value: name, label: name})
		}
		y = s.drawDropdownRow(x, y, w, "call:cam", "Camera", 200, choices.Camera, opts, clipTop, clipBot, func(val string) {
			s.statusMsg = chooseCallCamera(activeCall, names, val)
			s.statusErr = false
		})
	} else {
		str(x+16, y+25, 14, "Camera", p.fg, 0)
		str(x+112, y+25, 13, trim(s.cameras.status, w-128, 13, 0), p.sub, 0)
		y += 50
	}
	y = s.drawNextPageRow(x, y, w, "call:camPreview", "Xem trước và cài đặt camera", "", false, clipTop, clipBot, func() {
		if local != nil {
			s.statusMsg = "Chế độ dữ liệu mẫu không mở camera"
			return
		}
		closeSettingsModal()
		cameraSettingsWithBack(func() { openSettingsModal(settingsTabCall) })
	})
	return y + 16
}

// --- Tab 9: Tiện ích ---
func (s *settingsModalState) drawTabUtilities(x, y, w, clipTop, clipBot int) int {
	p := theme
	y = s.drawCardHeader(x, y, w, "Phím tắt chụp màn hình", "Nhấp vào ô phím tắt và nhấn tổ hợp phím mới để thay đổi.")
	s.drawCardBox(x, y, w, 100)

	drawHotkeyRow := func(ry int, keyID, label, combo string) int {
		str(x+16, ry+25, 13, trim(label, w-172, 13, 0), p.fg, 0)
		hr := rr(x+w-148, ry+9, 132, 32)
		capturing := s.captureHotkey == keyID
		border := p.border
		txt := combo
		ink := p.fg
		if capturing {
			border = p.inputFocusBorder
			txt = "Nhấn tổ hợp phím…"
			ink = p.accent
		}
		box(int(hr.X), int(hr.Y), int(hr.W), int(hr.H), 4, border)
		box(int(hr.X)+1, int(hr.Y)+1, int(hr.W)-2, int(hr.H)-2, 3, p.inputOutlineBg)
		center(int(hr.X+hr.W/2), int(hr.Y+hr.H/2), 12, trim(txt, int(hr.W)-10, 12, 1), ink, 1)
		if ry+50 > clipTop && ry < clipBot {
			s.addHit(hr, "util:hk:"+keyID, func() {
				s.activeField = ""
				if s.captureHotkey == keyID {
					s.captureHotkey = ""
				} else {
					s.captureHotkey = keyID
				}
			})
		}
		return ry + 50
	}
	y = drawHotkeyRow(y, "withWin", "Chụp màn hình kèm cửa sổ Zalo", s.prefs.HotkeyScreenshotWithWin)
	fill(x+16, y, w-32, 1, p.lightLine)
	y = drawHotkeyRow(y, "noWin", "Chụp màn hình KHÔNG kèm Zalo", s.prefs.HotkeyScreenshotNoWin)
	y += 18

	y = s.drawCardHeader(x, y, w, "Gợi ý @", "")
	s.drawCardBox(x, y, w, 46)
	y = s.drawToggleRow(x, y, w, "util:mention", "Gợi ý nhắc tên theo nội dung đang soạn", "", s.prefs.MentionSuggest, false, clipTop, clipBot, func() {
		s.prefs.MentionSuggest = !s.prefs.MentionSuggest
		saveSettingsModalPrefs()
	})
	y += 18

	// Desktop system utilities: Close-to-tray, zalo:// protocol
	desktopOS.mu.Lock()
	dp := desktopOS.prefs
	desktopOS.mu.Unlock()
	y = s.drawCardHeader(x, y, w, "Hệ thống & Kết nối", "")
	s.drawCardBox(x, y, w, 92)
	y = s.drawToggleRow(x, y, w, "util:tray", "Đóng cửa sổ xuống khay hệ thống", "", dp.CloseToTray, false, clipTop, clipBot, func() {
		dp.CloseToTray = !dp.CloseToTray
		var a *archive
		if online != nil {
			a = online.archive
		}
		if err := desktopOS.savePrefs(a, dp); err != nil {
			s.statusMsg = "Không lưu được cài đặt khay hệ thống"
			s.statusErr = true
			return
		}
		s.statusMsg = "Đã lưu cài đặt khay hệ thống"
		s.statusErr = false
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawNextPageRow(x, y, w, "util:proto", "Đăng ký giao thức liên kết zalo://", "", false, clipTop, clipBot, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := desktopOS.autostart.RegisterProtocolHandler(ctx); err != nil {
			s.statusMsg = "Không đăng ký được giao thức zalo://"
			s.statusErr = true
			return
		}
		s.statusMsg = "Đã đăng ký giao thức zalo://"
		s.statusErr = false
	})
	y += 18

	y = s.drawCardHeader(x, y, w, "Hỗ trợ & Phím tắt", "")
	s.drawCardBox(x, y, w, 92)
	y = s.drawNextPageRow(x, y, w, "util:shortcuts", "Danh sách phím tắt", "", false, clipTop, clipBot, func() {
		closeSettingsModal()
		openShortcutsModal()
	})
	fill(x+16, y, w-32, 1, p.lightLine)
	y = s.drawNextPageRow(x, y, w, "util:version", "Thông tin phiên bản", "Zalo PC", false, clipTop, clipBot, func() {
		s.statusMsg = "Zalo PC · Phiên bản " + shortBuild()
		s.statusErr = false
	})
	return y + 16
}

// ============================================================================
// Settings Modal Event Handlers (Click / Hover / Wheel / Key / Text / IME)
// ============================================================================

func settingsModalHover(mx, my int) bool {
	if signOutUI.open {
		return signOutModalHover(mx, my)
	}
	if lockModalUI.open {
		return appLockModalHover(mx, my)
	}
	if !settingsUI.open {
		return false
	}
	settingsUI.hoverX, settingsUI.hoverY = mx, my
	if settingsUI.dropdown.open {
		dd := &settingsUI.dropdown
		next := dd.indexAt(mx, my)
		if next != dd.hover {
			dd.hover = next
			return true
		}
		return false
	}
	nextID := ""
	nextNav := -1
	for i := len(settingsUI.hits) - 1; i >= 0; i-- {
		h := settingsUI.hits[i]
		if rectHas(h.r, mx, my) {
			nextID = h.id
			if strings.HasPrefix(h.id, "nav:") {
				nextNav, _ = strconv.Atoi(strings.TrimPrefix(h.id, "nav:"))
			}
			break
		}
	}
	changed := nextID != settingsUI.hoverHitID || nextNav != settingsUI.hoverNav
	settingsUI.hoverHitID = nextID
	settingsUI.hoverNav = nextNav
	return changed
}

func settingsModalClick(mx, my int) bool {
	if signOutUI.open {
		return signOutModalClick(mx, my)
	}
	if lockModalUI.open {
		return appLockModalClick(mx, my)
	}
	if !settingsUI.open {
		return false
	}
	// Handle floating dropdown click first
	if settingsUI.dropdown.open {
		dd := &settingsUI.dropdown
		if idx := dd.indexAt(mx, my); idx >= 0 {
			picked := dd.options[idx].value
			onPick := dd.onPick
			dd.open = false
			if onPick != nil {
				onPick(picked)
			}
			return true
		}
		dd.open = false
		return true
	}

	x, y, w, h, _ := settingsModalBounds()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		closeSettingsModal()
		return true
	}
	settingsUI.captureHotkey = ""
	for i := len(settingsUI.hits) - 1; i >= 0; i-- {
		hit := settingsUI.hits[i]
		if rectHas(hit.r, mx, my) {
			if hit.act != nil {
				hit.act()
			}
			return true
		}
	}
	settingsUI.activeField = ""
	return true
}

func settingsModalWheel(mx, my, dy int) bool {
	if signOutUI.open || lockModalUI.open {
		return true
	}
	if !settingsUI.open {
		return false
	}
	if dy == 0 {
		return true
	}
	if dd := &settingsUI.dropdown; dd.open {
		if r, count := dd.bounds(); rectHas(r, mx, my) && count < len(dd.options) {
			dd.first = max(0, min(dd.first-dy*3, len(dd.options)-count))
			dd.hover = dd.indexAt(mx, my)
			return true
		}
	}
	settingsUI.dropdown.open = false
	x, y, w, h, compact := settingsModalBounds()
	navWidth := pcSettingMenuW
	if compact {
		navWidth = w
	}
	if (!compact || !settingsUI.compactInPane) && mx >= x && mx < x+navWidth && my >= y && my < y+h {
		settingsUI.navScroll = max(0, min(settingsUI.navMaxScroll, settingsUI.navScroll-dy*36))
		settingsUI.hoverNav, settingsUI.hoverHitID = -1, ""
		return true
	}
	settingsUI.scroll = max(0, min(settingsUI.maxScroll, settingsUI.scroll-dy*36))
	return true
}

func (s *settingsModalState) activeStringField() *string {
	switch s.activeField {
	case "pwdCurrent":
		return &s.pwdCurrent
	case "pwdNew":
		return &s.pwdNew
	case "pwdConfirm":
		return &s.pwdConfirm
	case "otpPhone":
		return &s.otpPhone
	case "otpCode":
		return &s.otpCode
	case "proxyURL":
		return &s.prefs.ProxyURL
	default:
		return nil
	}
}

func settingsModalKey(code int, mods uint16) bool {
	if signOutUI.open {
		return signOutModalKey(code)
	}
	if lockModalUI.open {
		return appLockModalKey(code, mods)
	}
	if !settingsUI.open {
		return false
	}
	// Hotkey capture mode on Utilities tab
	if settingsUI.captureHotkey != "" {
		if code == 27 {
			settingsUI.captureHotkey = ""
			return true
		}
		if combo, ok := formatCapturedHotkey(code, mods); ok {
			if settingsUI.captureHotkey == "withWin" {
				if combo == settingsUI.prefs.HotkeyScreenshotNoWin {
					settingsUI.statusMsg = "Phím tắt bị trùng với chụp không kèm cửa sổ Zalo"
					settingsUI.statusErr = true
				} else {
					settingsUI.prefs.HotkeyScreenshotWithWin = combo
					saveSettingsModalPrefs()
					settingsUI.statusMsg = "Đã cập nhật phím tắt: " + combo
					settingsUI.statusErr = false
				}
			} else {
				if combo == settingsUI.prefs.HotkeyScreenshotWithWin {
					settingsUI.statusMsg = "Phím tắt bị trùng với chụp kèm cửa sổ Zalo"
					settingsUI.statusErr = true
				} else {
					settingsUI.prefs.HotkeyScreenshotNoWin = combo
					saveSettingsModalPrefs()
					settingsUI.statusMsg = "Đã cập nhật phím tắt: " + combo
					settingsUI.statusErr = false
				}
			}
			settingsUI.captureHotkey = ""
		}
		return true
	}

	if code == 27 { // Esc
		if settingsUI.dropdown.open {
			settingsUI.dropdown.open = false
			return true
		}
		if settingsUI.subpage != "" {
			settingsUI.subpage = ""
			settingsUI.activeField = ""
			settingsUI.scroll = 0
			return true
		}
		closeSettingsModal()
		return true
	}

	// Inline App Lock subpage inputs
	if settingsUI.activeField == "lock1" || settingsUI.activeField == "lock2" {
		if mods&0xc0 != 0 {
			return true
		}
		switch code {
		case 9:
			if settingsUI.subpage == "LOCK_COMP" {
				if settingsUI.activeField == "lock1" {
					settingsUI.activeField = "lock2"
				} else {
					settingsUI.activeField = "lock1"
				}
			}
		case 8, 127:
			target := &settingsUI.lockInput1
			if settingsUI.activeField == "lock2" {
				target = &settingsUI.lockInput2
			}
			if n := len(*target); n > 0 {
				(*target)[n-1] = 0
				*target = (*target)[:n-1]
				settingsUI.lockErr = ""
			}
		case 13, 1073741912:
			if settingsUI.subpage == "LOCK_COMP" {
				settingsUI.submitInlineLockCreate()
			} else if settingsUI.subpage == "LOCK_REMOVE" {
				settingsUI.submitInlineLockRemove()
			}
		}
		return true
	}

	if ptr := settingsUI.activeStringField(); ptr != nil {
		ctrl := mods&0xc0 != 0
		if ctrl {
			switch code {
			case 'v', 'V':
				if clip := strings.TrimSpace(clipboard()); clip != "" {
					*ptr += clip
				}
				return true
			case 'c', 'C':
				if settingsUI.activeField == "proxyURL" && *ptr != "" {
					copyText(*ptr)
				}
				return true
			}
		}
		if code == 8 {
			deleteLast(ptr)
			return true
		}
		if code == 13 && settingsUI.activeField == "proxyURL" {
			settingsUI.prefs.ProxyURL = strings.TrimSpace(settingsUI.prefs.ProxyURL)
			saveSettingsModalPrefs()
			settingsUI.activeField = ""
			settingsUI.statusMsg = "Đã lưu cấu hình Proxy"
			settingsUI.statusErr = false
			return true
		}
		return true
	}

	if _, _, _, _, compact := settingsModalBounds(); compact && !settingsUI.compactInPane {
		switch code {
		case 1073741905:
			settingsUI.navScroll = min(settingsUI.navMaxScroll, settingsUI.navScroll+44)
		case 1073741906:
			settingsUI.navScroll = max(0, settingsUI.navScroll-44)
		}
		return true
	}
	switch code {
	case 1073741905: // Down
		settingsUI.scroll = min(settingsUI.maxScroll, settingsUI.scroll+40)
	case 1073741906: // Up
		settingsUI.scroll = max(0, settingsUI.scroll-40)
	}
	return true
}

func formatCapturedHotkey(code int, mods uint16) (string, bool) {
	if code < 32 || code > 126 {
		return "", false
	}
	ctrl := mods&0xc0 != 0
	shift := mods&0x03 != 0
	alt := mods&0x0300 != 0
	if !ctrl && !alt {
		return "", false
	}
	var parts []string
	if ctrl {
		parts = append(parts, "Ctrl")
	}
	if alt {
		parts = append(parts, "Alt")
	}
	if shift {
		parts = append(parts, "Shift")
	}
	parts = append(parts, strings.ToUpper(string(rune(code))))
	return strings.Join(parts, " + "), true
}

func settingsModalTextInput(text string) bool {
	if signOutUI.open {
		return true
	}
	if lockModalUI.open {
		return appLockModalTextInput(text)
	}
	if !settingsUI.open {
		return false
	}
	if settingsUI.captureHotkey != "" {
		return true
	}
	if settingsUI.activeField == "lock1" || settingsUI.activeField == "lock2" {
		maxLen := appLockPassLen
		if settingsUI.subpage == "LOCK_REMOVE" {
			maxLen = screenLock.maxInputLen()
		}
		target := &settingsUI.lockInput1
		if settingsUI.activeField == "lock2" {
			target = &settingsUI.lockInput2
		}
		for i := 0; i < len(text); i++ {
			if isAppLockASCIIChar(text[i]) && len(*target) < maxLen {
				*target = append(*target, text[i])
				settingsUI.lockErr = ""
			}
		}
		return true
	}
	if ptr := settingsUI.activeStringField(); ptr != nil {
		settingsUI.preedit = ""
		clean := strings.NewReplacer("\n", "", "\r", "", "\t", "").Replace(text)
		if utf8.ValidString(clean) && !strings.ContainsRune(clean, 0) && utf8.RuneCountInString(*ptr)+utf8.RuneCountInString(clean) <= 200 {
			*ptr += clean
		}
		return true
	}
	return true
}

func settingsModalSetComposition(text string) bool {
	if signOutUI.open || lockModalUI.open {
		return true
	}
	if !settingsUI.open {
		return false
	}
	if settingsUI.activeStringField() != nil {
		settingsUI.preedit = strings.NewReplacer("\n", "", "\r", "").Replace(text)
		return true
	}
	return false
}

func settingsModalActiveTextRect() (rect, bool) {
	if lockModalUI.open {
		x, y, w, h := appLockModalBounds()
		in1, in2, _, _ := appLockModalRects(x, y, w, h)
		if lockModalUI.mode == "create" && lockModalUI.activeField == 1 {
			return rr(int(in2.X)+12, int(in2.Y)+8, 2, 18), true
		}
		return rr(int(in1.X)+12, int(in1.Y)+8, 2, 18), true
	}
	if !settingsUI.open || settingsUI.activeField == "" {
		return rect{}, false
	}
	keyID := "field:" + settingsUI.activeField
	if settingsUI.activeField == "lock1" {
		keyID = "sec:lock1"
	} else if settingsUI.activeField == "lock2" {
		keyID = "sec:lock2"
	}
	for _, hit := range settingsUI.hits {
		if hit.id == keyID {
			return rr(int(hit.r.X)+10, int(hit.r.Y)+8, 2, 18), true
		}
	}
	return rect{}, false
}

// Keep bytes import used when needed by helper tests.
var _ = bytes.Equal
