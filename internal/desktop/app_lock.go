package desktop

import (
	"bytes"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

const (
	screenLockKey  = "screen-lock/v1"
	appLockPassLen = 4
)

// Production PBKDF2 work factor (600,000 HMAC-SHA256 iterations).
var screenLockPBKDF2Iterations = 600000

type screenLockPrefs struct {
	Salt, Verifier []byte
	Minutes        int
	RetryUntil     int64 `json:"retryUntil,omitempty"`
	LockMultiplier int   `json:"lockMultiplier,omitempty"`
	PassLen        int   `json:"passLen,omitempty"` // 4 for 4-char ASCII passcodes; 0 for legacy 6-digit hashes
}
type screenLockState struct {
	prefs               screenLockPrefs
	mode, warning       string
	cooldownTimer       string
	digits, first       []byte
	lastInput, retry    time.Time
	firstFail           time.Time
	failures            int
	multiplier          int
	confirmLogout       bool
	logoutDeleteHistory bool // ALWAYS defaults to false (unchecked)
	lastCooldownSec     int
	hoverTitleBtn       int // -1, 0=min, 1=max, 2=close
	nowFn               func() time.Time
}

var screenLock = screenLockState{hoverTitleBtn: -1}

func isAppLockASCIIChar(b byte) bool {
	return b >= 0x20 && b <= 0x7E
}

func formatAppLockCountdown(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d : %02d : %02d", h, m, s)
}

func (l *screenLockState) maxInputLen() int {
	if l.mode == "new" || l.mode == "verify" {
		return appLockPassLen
	}
	// Legacy stored hashes (PassLen == 0) may be 6 digits; allow up to 6 chars
	// so existing accounts and legacy tests unlock without migration lockout.
	if l.prefs.PassLen == 0 && l.enabled() {
		return 6
	}
	return appLockPassLen
}

func (l *screenLockState) validInputLen(n int) bool {
	if l.mode == "new" || l.mode == "verify" {
		return n == appLockPassLen
	}
	if l.prefs.PassLen == 0 && l.enabled() {
		return n == appLockPassLen || n == 6
	}
	return n == appLockPassLen
}

// openAppLockSetupOrLock handles Ctrl+L and Titlebar padlock clicks:
// if passcode is set -> lock immediately; otherwise -> open 404px Create modal.
func openAppLockSetupOrLock() {
	if screenLock.enabled() {
		screenLock.start("unlock")
		return
	}
	openAppLockCreateModal(true)
}

func (l *screenLockState) now() time.Time {
	if l != nil && l.nowFn != nil {
		return l.nowFn()
	}
	return time.Now()
}
func (l *screenLockState) enabled() bool { return len(l.prefs.Verifier) == 32 }
func (l *screenLockState) open() bool    { return l.mode != "" }
func (l *screenLockState) lockedOut(now time.Time) bool {
	return !l.retry.IsZero() && now.Before(l.retry)
}
func (l *screenLockState) cooldownRemaining(now time.Time) int {
	if !l.lockedOut(now) {
		return 0
	}
	rem := int((l.retry.Sub(now) + time.Second - 1) / time.Second)
	if rem < 1 {
		rem = 1
	}
	return rem
}
func (l *screenLockState) load(a *archive) error {
	now := l.now()
	nowFn := l.nowFn
	*l = screenLockState{lastInput: now, nowFn: nowFn, hoverTitleBtn: -1}
	if a == nil {
		return nil
	}
	if err := a.readSetting(screenLockKey, &l.prefs); err != nil {
		return err
	}
	if len(l.prefs.Verifier) != 0 || len(l.prefs.Salt) != 0 {
		if !l.enabled() || len(l.prefs.Salt) != 16 || l.prefs.Minutes < 0 || l.prefs.Minutes > 24*60 {
			return fmt.Errorf("invalid screen lock preference")
		}
		l.multiplier = max(0, l.prefs.LockMultiplier)
		if l.prefs.RetryUntil > now.Unix() {
			l.retry = time.Unix(l.prefs.RetryUntil, 0)
		}
		l.start("unlock")
	}
	_ = desktopOS.loadPrefs(a)
	_ = desktopOS.accountSettings.loadCache(a)
	_ = desktopOS.recentSearch.loadCache(a)
	return nil
}
func (l *screenLockState) start(mode string) {
	if activeCall != nil || sheet != nil && sheet.recording != nil {
		notice("Kết thúc cuộc gọi hoặc ghi âm trước khi khóa")
		return
	}
	closeMenu()
	closeUserStatusPopover()
	// Always relock 4-digit hidden chats when app lock engages.
	if online != nil {
		online.hidden.unlockedUntil = time.Time{}
		online.alerts.current = ""
		online.alerts.title = "Zalo"
	}
	if win != 0 && api.SetWindowTitle != nil {
		api.SetWindowTitle(win, "Zalo")
	}
	toast = ""
	modalTitle, modalText = "", ""
	modalAction = nil
	if sheet != nil && sheet.hidden && !sheet.write {
		dismissSheet()
	}
	if sheet != nil && sheet.player != nil && !sheet.player.track.paused.Load() {
		sheet.player.toggle()
	}
	editor.selecting, dragging = false, false
	if sheet != nil {
		sheet.entry.selecting = false
	}
	if viewer != nil {
		viewer.dragging = false
	}
	closeCrop()
	collectingFiles, droppedFiles = false, nil
	l.clear()
	l.mode = mode
	l.lastInput = l.now()
	if mode == "unlock" {
		closePhotoSubWindow()
		hideSubWindowsForAppLock()
		if rem := l.cooldownRemaining(l.lastInput); rem > 0 {
			l.lastCooldownSec = rem
			l.warning = "Nhập sai quá số lần quy định. Vui lòng nhập lại sau"
			l.cooldownTimer = formatAppLockCountdown(rem)
		}
		notifyBackgroundState(online)
		desktopOS.onLockStateChanged(true)
	}
}
func (l *screenLockState) clear() {
	clear(l.digits)
	clear(l.first)
	l.digits, l.first = nil, nil
	l.mode, l.warning, l.cooldownTimer = "", "", ""
	l.confirmLogout = false
	l.logoutDeleteHistory = false
	l.lastCooldownSec = 0
	l.hoverTitleBtn = -1
}

func (l *screenLockState) resetLockoutState() {
	l.failures = 0
	l.multiplier = 0
	l.firstFail = time.Time{}
	l.retry = time.Time{}
	l.lastCooldownSec = 0
	l.cooldownTimer = ""
	l.warning = ""
}
func (l *screenLockState) idle(now time.Time) bool {
	dirty := desktopOS.tick(now)
	if l.mode == "unlock" {
		if rem := l.cooldownRemaining(now); rem > 0 {
			if rem != l.lastCooldownSec {
				l.lastCooldownSec = rem
				l.warning = "Nhập sai quá số lần quy định. Vui lòng nhập lại sau"
				l.cooldownTimer = formatAppLockCountdown(rem)
				return true
			}
		} else if l.lastCooldownSec > 0 || l.cooldownTimer != "" {
			l.lastCooldownSec = 0
			l.retry = time.Time{}
			l.warning = ""
			l.cooldownTimer = ""
			return true
		}
		return dirty
	}
	if !l.enabled() || l.prefs.Minutes <= 0 {
		return dirty
	}
	// Pause auto-lock idle countdown during active calls or voice recording.
	if activeCall != nil || sheet != nil && sheet.recording != nil {
		l.lastInput = now
		return dirty
	}
	if now.Sub(l.lastInput) < time.Duration(l.prefs.Minutes)*time.Minute {
		return dirty
	}
	l.start("unlock")
	return true
}
func (l *screenLockState) store(p screenLockPrefs) bool {
	if online == nil || online.archive == nil || online.archive.writeSetting(screenLockKey, p) != nil {
		l.warning = "Không lưu được cài đặt trên máy"
		return false
	}
	l.prefs = p
	return true
}
func pinVerifier(digits, salt []byte) []byte {
	iters := screenLockPBKDF2Iterations
	if iters < 10000 {
		iters = 10000
	}
	key, err := pbkdf2.Key(sha256.New, string(digits), salt, iters, 32)
	if err != nil {
		return nil
	}
	return key
}
func (l *screenLockState) submit() {
	now := l.now()
	if rem := l.cooldownRemaining(now); rem > 0 {
		clear(l.digits)
		l.digits = nil
		l.lastCooldownSec = rem
		l.warning = "Nhập sai quá số lần quy định. Vui lòng nhập lại sau"
		l.cooldownTimer = formatAppLockCountdown(rem)
		return
	}
	if !l.validInputLen(len(l.digits)) {
		l.warning = "Nhập đủ 4 ký tự"
		return
	}
	defer func() { clear(l.digits); l.digits = nil }()
	switch l.mode {
	case "unlock", "disable", "change":
		derived := pinVerifier(l.digits, l.prefs.Salt)
		ok := hmac.Equal(l.prefs.Verifier, derived)
		clear(derived)
		if !ok {
			if !l.firstFail.IsZero() && now.Sub(l.firstFail) >= 5*time.Minute {
				l.failures = 0
			}
			if l.failures == 0 {
				l.firstFail = now
			}
			l.failures++
			l.warning = "Sai mã khóa. Vui lòng nhập lại"
			l.cooldownTimer = ""
			if l.failures >= 5 {
				l.failures = 0
				l.firstFail = time.Time{}
				l.multiplier++
				waitSec := 180 * l.multiplier
				l.retry = now.Add(time.Duration(waitSec) * time.Second)
				l.lastCooldownSec = waitSec
				l.warning = "Nhập sai quá số lần quy định. Vui lòng nhập lại sau"
				l.cooldownTimer = formatAppLockCountdown(waitSec)
				p := l.prefs
				p.RetryUntil = l.retry.Unix()
				p.LockMultiplier = l.multiplier
				if online != nil && online.archive != nil {
					_ = online.archive.writeSetting(screenLockKey, p)
				}
				l.prefs = p
			}
			return
		}
		l.failures, l.multiplier, l.firstFail, l.retry, l.lastCooldownSec = 0, 0, time.Time{}, time.Time{}, 0
		l.cooldownTimer = ""
		if l.prefs.RetryUntil != 0 || l.prefs.LockMultiplier != 0 {
			p := l.prefs
			p.RetryUntil, p.LockMultiplier = 0, 0
			if online != nil && online.archive != nil {
				_ = online.archive.writeSetting(screenLockKey, p)
			}
			l.prefs = p
		}
		if l.mode == "change" {
			l.mode, l.warning = "new", ""
			return
		}
		if l.mode == "disable" {
			if !l.store(screenLockPrefs{}) {
				return
			}
			l.clear()
			notice("Xóa mã khóa thành công")
			return
		}
		l.clear()
		l.lastInput = now
		if online != nil {
			online.alerts.current = ""
			online.alerts.title = ""
		}
		toast = ""
		desktopOS.onLockStateChanged(false)
		restoreSubWindowsAfterAppLock()
	case "new":
		l.first = bytes.Clone(l.digits)
		l.mode, l.warning = "verify", ""
	case "verify":
		if !hmac.Equal(l.digits, l.first) {
			clear(l.first)
			l.first = nil
			l.mode, l.warning = "new", "Mã khóa xác nhận không đúng"
			return
		}
		salt := make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			l.warning = "Không tạo được mã khóa"
			return
		}
		next := screenLockPrefs{
			Salt:     salt,
			Verifier: pinVerifier(l.digits, salt),
			Minutes:  l.prefs.Minutes,
			PassLen:  appLockPassLen,
		}
		if len(next.Verifier) != 32 || !l.store(next) {
			return
		}
		l.clear()
		notice("Đặt mã khóa thành công. Bạn có thể dùng phím tắt Ctrl + L để khóa Zalo PC")
	}
}
func (l *screenLockState) cancel() {
	if l.confirmLogout {
		l.confirmLogout = false
		l.logoutDeleteHistory = false
		return
	}
	if l.mode != "unlock" {
		l.clear()
	}
}

const (
	appLockInputW    = 178 // 9.4rem (150px) content + 28px horizontal padding
	appLockButtonW   = 56  // compact "MỞ" button matching upstream Zalo PC
	appLockBarW      = appLockInputW + appLockButtonW
	appLockBarH      = 40
	appLockBarOffset = 10
)

func appLockBarRect() (x, y, inputW, btnW, h int) {
	bw := appLockButtonW
	if screenLock.mode != "" && screenLock.mode != "unlock" {
		bw = 88
	}
	totalW := appLockInputW + bw
	return W/2 - totalW/2, H/2 + appLockBarOffset, appLockInputW, bw, appLockBarH
}

func appLockLogoutModalRects() (bx, by, bw, bh int, closeR, checkR, cancelR, confirmR rect) {
	bw, bh = min(400, max(320, W-32)), 222
	bx, by = (W-bw)/2, (H-bh)/2
	closeR = rr(bx+bw-40, by+8, 32, 32)
	checkR = rr(bx+16, by+104, bw-32, 30)
	cancelR = rr(bx+bw-208, by+bh-52, 86, 36)
	confirmR = rr(bx+bw-114, by+bh-52, 98, 36)
	return
}

func (l *screenLockState) commitLockedLogout() {
	del := l.logoutDeleteHistory
	l.confirmLogout = false
	l.logoutDeleteHistory = false
	if del {
		requestForgetLocalData()
	} else {
		requestSessionLogout()
	}
}

func (l *screenLockState) event(ev *[64]byte) bool {
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }
	switch val(0) {
	case 0x100:
		return false
	case 0x1000, 0x1001:
		releaseDropText(ev)
	case 0x200:
		// A locked window still receives frame events. Keep the renderer and
		// title buttons in logical coordinates, including after monitor changes.
		switch ev[12] {
		case sdlWindowEventClose:
			return !desktopOS.handleCloseRequest()
		case sdlWindowEventHidden:
			windowHidden, windowFocused, dragging = true, false, false
		case sdlWindowEventMinimized:
			windowMinimized, windowFocused, dragging = true, false, false
		case sdlWindowEventShown, sdlWindowEventExposed:
			windowHidden = false
		case sdlWindowEventMaximized, sdlWindowEventRestored:
			windowMaximized = ev[12] == sdlWindowEventMaximized
			windowHidden, windowMinimized = false, false
			syncWindowSize()
		case sdlWindowEventResized, sdlWindowEventSizeChanged:
			syncWindowSize()
		case sdlWindowEventDisplayChanged, sdlWindowEventMoved:
			syncWindowDisplayDPI()
		case sdlWindowEventFocusGained:
			windowFocused, windowHidden, windowMinimized = true, false, false
		case sdlWindowEventFocusLost:
			windowFocused, dragging = false, false
			l.hoverTitleBtn = -1
		case sdlWindowEventLeave:
			l.hoverTitleBtn = -1
		}
	case 0x302:
		clear(ev[12:44])
	case 0x303:
		defer clear(ev[12:44])
		if l.confirmLogout || l.lockedOut(l.now()) {
			return true
		}
		raw := sdlCString(ev[12:44])
		maxLen := l.maxInputLen()
		badChar := false
		for i := 0; i < len(raw); i++ {
			v := raw[i]
			if isAppLockASCIIChar(v) {
				if len(l.digits) < maxLen {
					l.digits = append(l.digits, v)
					l.warning = ""
				}
			} else {
				badChar = true
			}
		}
		if badChar && len(l.digits) < maxLen {
			l.warning = "Vui lòng chỉ nhập ký tự ASCII không dấu"
		}
	case 0x300:
		code := val(20)
		ctrl := ev[24]&0xc0 != 0
		if l.confirmLogout {
			switch code {
			case 27:
				l.confirmLogout = false
				l.logoutDeleteHistory = false
			case 32: // Space toggles delete-history checkbox
				l.logoutDeleteHistory = !l.logoutDeleteHistory
			case 13, 1073741912:
				l.commitLockedLogout()
				return false
			}
			return true
		}
		// Explicitly block clipboard copy/cut/paste/select-all on masked password input.
		if ctrl {
			switch code {
			case 'c', 'C', 'x', 'X', 'v', 'V', 'a', 'A':
				return true
			}
			return true
		}
		switch code {
		case 27:
			l.cancel()
		case 13, 1073741912:
			l.submit()
		case 8, 127:
			if n := len(l.digits); n > 0 {
				l.digits[n-1] = 0
				l.digits = l.digits[:n-1]
			}
		}
	case 0x400:
		x, y := windowToLogicalPx(val(20)), windowToLogicalPx(val(24))
		next := -1
		if y >= 0 && y < titleH && x >= 0 && x < W {
			switch {
			case x >= W-pcTitleBtnW:
				next = 2
			case x >= W-2*pcTitleBtnW:
				next = 1
			case x >= W-3*pcTitleBtnW:
				next = 0
			}
		}
		l.hoverTitleBtn = next
	case 0x401:
		if ev[16] != 1 {
			return true
		}
		x, y := windowToLogicalPx(val(20)), windowToLogicalPx(val(24))
		if x < 0 || y < 0 || x >= W || y >= H {
			return true
		}
		cx, cy := W/2, H/2
		if l.confirmLogout {
			bx, by, bw, bh, closeR, checkR, cancelR, confirmR := appLockLogoutModalRects()
			switch {
			case rectHas(checkR, x, y):
				l.logoutDeleteHistory = !l.logoutDeleteHistory
			case rectHas(confirmR, x, y):
				l.commitLockedLogout()
				return false
			case rectHas(cancelR, x, y), rectHas(closeR, x, y), x < bx || x >= bx+bw || y < by || y >= by+bh:
				l.confirmLogout = false
				l.logoutDeleteHistory = false
			}
			return true
		}
		switch {
		case y < titleH && x >= W-pcTitleBtnW:
			if desktopOS.handleCloseRequest() {
				return false
			}
			return true
		case y < titleH && x >= W-2*pcTitleBtnW:
			if win != 0 {
				maximize()
			}
		case y < titleH && x >= W-3*pcTitleBtnW:
			if win != 0 && api.MinimizeWindow != nil {
				api.MinimizeWindow(win)
			}
		case y < titleH && x < W-3*pcTitleBtnW && ev[18] == 2:
			if win != 0 {
				maximize()
			}
		case func() bool {
			bx, by, iw, bw, bh := appLockBarRect()
			return x >= bx+iw && x < bx+iw+bw && y >= by && y < by+bh
		}():
			if l.validInputLen(len(l.digits)) && !l.lockedOut(l.now()) {
				l.submit()
			} else if !l.validInputLen(len(l.digits)) && !l.lockedOut(l.now()) {
				l.warning = "Nhập đủ 4 ký tự"
			}
		case l.mode == "unlock" && x >= cx-76 && x < cx+76 && y >= min(H-56, cy+172) && y <= min(H-12, cy+216):
			l.confirmLogout = true
			l.logoutDeleteHistory = false // ALWAYS default unchecked
		case l.mode != "unlock" && x >= cx-76 && x < cx+76 && y >= cy+88 && y <= cy+130:
			l.cancel()
		}
	}
	return true
}

// Render exact Zalo PC .app-lock full-window overlay:
// 24px .titlebar.locked (Zalo - <Name>, 52px Min/Max/Close without Lock icon),
// 380px centered column, logo-new.svg, 96x96 (pcAvaXXXL) circular user avatar
// with 2.5px border ring + username, fused 4-char password input + attached "MỞ"
// button (60% alpha blue when disabled), 2-line HH : MM : SS lockout timer, and
// bottom "Đăng xuất" link opening safe logout modal with unchecked delete checkbox.
func (l *screenLockState) draw() {
	p := theme
	cx, cy := W/2, H/2
	fill(0, 0, W, H, p.bg)

	tbTitle := "Zalo"
	if strings.TrimSpace(profileName) != "" {
		tbTitle = "Zalo - " + strings.TrimSpace(profileName)
	}
	l.drawWindowCaption(tbTitle)
	l.drawLockBody(cx, cy)
}

// The pre-unlock window never offers a second padlock control.
func (l *screenLockState) drawWindowCaption(tbTitle string) {
	p := theme
	fill(0, 0, W, titleH, p.titleBar)
	str(12, titleH/2, 12, trim(tbTitle, max(80, W-3*pcTitleBtnW-24), 12, 1), p.fg, 1)

	minX := W - 3*pcTitleBtnW
	maxX := W - 2*pcTitleBtnW
	clsX := W - pcTitleBtnW
	if l.hoverTitleBtn == 0 {
		fill(minX, 0, pcTitleBtnW, titleH, p.tileHover)
	}
	ico("Minus_24_Line", minX+pcTitleBtnW/2, titleH/2, pcTitleIconSz, p.fg)
	if l.hoverTitleBtn == 1 {
		fill(maxX, 0, pcTitleBtnW, titleH, p.tileHover)
	}
	maxIco := "Minimize_24_Line"
	if windowMaximized {
		maxIco = "Maximize_24_Line"
	}
	ico(maxIco, maxX+pcTitleBtnW/2, titleH/2, pcTitleIconSz, p.fg)
	clsInk := p.fg
	if l.hoverTitleBtn == 2 {
		fill(clsX, 0, pcTitleBtnW, titleH, p.badgeRed)
		clsInk = p.onColor
	}
	ico("Close_24_Line", clsX+pcTitleBtnW/2, titleH/2, pcTitleIconSz, clsInk)
}

func (l *screenLockState) drawLockBody(cx, cy int) {
	p := theme
	// .app-lock__logo
	k := key{5, 85, 32, "logo-new.svg"}
	logo := textures[k]
	if logo == nil {
		logo = upload(k, wordmark())
	}
	logo.draw(cx-42, cy-224, white)

	// .app-lock__main
	if l.mode == "unlock" {
		// Circular xxxl avatar (96x96 = pcAvaXXXL) with 2.5px outer border ring (--border).
		const avaSz = pcAvaXXXL
		const ringPad = 3
		avaX, avaY := cx-avaSz/2, cy-154
		box(avaX-ringPad, avaY-ringPad, avaSz+ringPad*2, avaSz+ringPad*2, (avaSz+ringPad*2)/2, p.border)
		box(avaX, avaY, avaSz, avaSz, avaSz/2, p.selected)
		shown := false
		if live && photos != nil && profileAvatar != "" {
			shown = photos.show(profileAvatar, avaX, avaY, avaSz)
		}
		if !shown {
			if profileName != "" {
				socialFallbackAvatar("self", profileName, avaX, avaY, avaSz)
			} else {
				ico("tab-contact", cx, avaY+avaSz/2, 40, p.accent)
			}
		}
		name := profileName
		if name == "" {
			name = "Zalo"
		}
		center(cx, cy-28, 16, trim(name, 340, 16, 0), p.fg, 0)
	} else {
		title, subtitle := "Tạo mã khóa màn hình Zalo", "Tạo mã khóa 4 ký tự giúp bảo mật tài khoản Zalo của bạn"
		switch l.mode {
		case "change":
			title, subtitle = "Nhập mã khóa hiện tại", "Xác nhận mã khóa đang dùng trên máy này"
		case "disable":
			title, subtitle = "Xóa mã khóa màn hình", "Để xóa mã khóa, vui lòng nhập mã khóa hiện tại"
		case "verify":
			title, subtitle = "Nhập lại mã khóa mới", "Xác nhận lại 4 ký tự vừa nhập"
		}
		center(cx, cy-82, 18, title, p.fg, 1)
		center(cx, cy-48, 14, subtitle, p.sub, 0)
	}

	// .app-lock__main__input: fused password input (left) + attached CTA button (right).
	bx, by, iw, bw, bh := appLockBarRect()
	hasErr := l.warning != ""
	border := p.line
	if hasErr {
		border = p.err
	}
	// Left password input with 6px left radius and flush right seam.
	box(bx, by, iw, bh, 6, border)
	fill(bx+iw-6, by, 6, bh, border)
	box(bx+1, by+1, iw-2, bh-2, 5, p.bg)
	fill(bx+iw-6, by+1, 6, bh-2, p.bg)

	// Masked password dots (plaintext characters are NEVER rendered).
	if len(l.digits) == 0 {
		placeholder := "Nhập mã khóa"
		if l.mode == "new" {
			placeholder = "Mã khóa (4 ký tự)"
		} else if l.mode == "verify" {
			placeholder = "Nhập lại mã khóa"
		}
		str(bx+14, by+bh/2, 14, placeholder, p.soft, 0)
	} else {
		for j := range len(l.digits) {
			dotX := bx + 16 + j*16
			box(dotX, by+bh/2-4, 8, 8, 4, p.fg)
		}
		if len(l.digits) < l.maxInputLen() && !l.lockedOut(l.now()) {
			fill(bx+16+len(l.digits)*16, by+10, 1, bh-20, p.accent)
		}
	}

	// Attached right CTA button (.app-lock__main__input a / .disableBtn) with 6px right radius.
	button := "MỞ"
	danger := false
	switch l.mode {
	case "change":
		button = "XÁC NHẬN"
	case "disable":
		button = "XÓA MÃ"
		danger = true
	case "new":
		button = "TIẾP TỤC"
	case "verify":
		button = "LƯU MÃ"
	}
	ready := l.validInputLen(len(l.digits)) && !l.lockedOut(l.now())
	btnColor := p.accent
	if danger {
		btnColor = p.err
	}
	if ready {
		box(bx+iw, by, bw, bh, 6, btnColor)
		fill(bx+iw, by, 6, bh, btnColor)
	} else {
		// 60% alpha blue (.disableBtn { opacity: 0.6 }) matching upstream Zalo PC.
		boxAlpha(bx+iw, by, bw, bh, 6, btnColor, 153)
		tint(bx+iw, by, 6, bh, btnColor, 153)
	}
	center(bx+iw+bw/2, by+bh/2, 14, button, white, 1)

	// .app-lock__main__alert + 2-line HH : MM : SS cooldown timer
	if l.warning != "" {
		center(cx, by+bh+22, 14, l.warning, p.err, 0)
	}
	if l.cooldownTimer != "" {
		center(cx, by+bh+46, 16, l.cooldownTimer, p.fg, 1)
	}

	// .app-lock__logout or cancel action
	if l.mode == "unlock" {
		ly := min(H-34, cy+194)
		center(cx, ly, 14, "Đăng xuất", p.accent, 0)
		w := width("Đăng xuất", 14, 0)
		fill(cx-w/2, ly+9, w, 1, p.accent)
	} else {
		center(cx, by+bh+66, 14, "Hủy", p.accent, 1)
	}

	// In-lock logout confirmation modal with explicit UNCHECKED delete-history checkbox.
	if l.confirmLogout {
		tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
		bx, by, bw, bh, closeR, checkR, cancelR, confirmR := appLockLogoutModalRects()
		drawOverlayShadow(bx, by, bw, bh, 4)
		box(bx-1, by-1, bw+2, bh+2, 5, p.line)
		box(bx, by, bw, bh, 4, p.bg)
		str(bx+16, by+24, 16, "Đăng xuất", p.fg, 1)
		ico("Close_24_Line", int(closeR.X+closeR.W/2), int(closeR.Y+closeR.H/2), 18, p.fg)
		fill(bx, by+47, bw, 1, p.line)
		str(bx+16, by+74, 14, "Bạn có muốn đăng xuất khỏi Zalo?", p.fg, 0)

		chkIcon := "ic_checkbox_normal"
		chkInk := p.sub
		if l.logoutDeleteHistory {
			chkIcon = "ic_checkbox_selected"
			chkInk = p.accent
		}
		ico(chkIcon, int(checkR.X)+10, int(checkR.Y+checkR.H/2), 18, chkInk)
		str(int(checkR.X)+28, int(checkR.Y+checkR.H/2), 14, "Xóa lịch sử trò chuyện khi đăng xuất", p.fg, 0)
		if l.logoutDeleteHistory {
			str(bx+44, by+144, 12, "Toàn bộ lịch sử đã lưu trên máy này sẽ bị xóa.", p.err, 0)
		}

		fill(bx, by+bh-64, bw, 1, p.line)
		box(int(cancelR.X), int(cancelR.Y), int(cancelR.W), int(cancelR.H), 4, p.tile)
		center(int(cancelR.X+cancelR.W/2), int(cancelR.Y+cancelR.H/2), 14, "Không", p.fg, 1)
		box(int(confirmR.X), int(confirmR.Y), int(confirmR.W), int(confirmR.H), 4, p.btnDanger)
		center(int(confirmR.X+confirmR.W/2), int(confirmR.Y+confirmR.H/2), 14, "Đăng xuất", p.btnDangerFG, 1)
	}
}

// lockSettings opens the Settings modal directly on Tài khoản và bảo mật -> Khóa màn hình Zalo.
func lockSettings() {
	dismissSheet()
	openSettingsModal(settingsTabSecurity)
	if screenLock.enabled() {
		settingsUI.subpage = "LOCK_MAIN"
	} else {
		settingsUI.subpage = "LOCK_COMP"
		settingsUI.activeField = "lock1"
	}
}
