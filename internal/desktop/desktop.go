package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unsafe"

	"github.com/ebitengine/purego"
	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

func jumpNextUnreadConversation() bool {
	if groups == nil {
		if len(people) == 0 {
			return false
		}
		base := selected
		if base < 0 || base >= len(people) {
			base = -1
		}
		for step := 1; step <= len(people); step++ {
			idx := (base + step) % len(people)
			if people[idx].pending {
				choose(idx)
				return true
			}
		}
		return false
	}
	vis := groups.visible()
	if len(vis) == 0 {
		return false
	}
	startPos := 0
	for j, idx := range vis {
		if idx == selected {
			startPos = j + 1
			break
		}
	}
	for step := 0; step < len(vis); step++ {
		j := (startPos + step) % len(vis)
		idx := vis[j]
		if idx < 0 || idx >= len(groups.rows) {
			continue
		}
		r := groups.rows[idx]
		if r.Unread > 0 || r.MarkOnly {
			choose(idx)
			convY := convListTopY()
			offset = max(0, max((j+1)*rowH-H+convY, min(offset, j*rowH)))
			if isCompactLayout(W) {
				compactShowChat = true
			}
			return true
		}
	}
	return false
}

func openCloudShortcut() {
	navPopover = ""
	setActiveNavTab(TabMessages)
	closeGlobalSearch()
	if openCloudOfMe() {
		if isCompactLayout(W) {
			compactShowChat = true
		}
		return
	}
	if online != nil && online.c != nil && groups != nil && groups.store != nil {
		if cid := online.ensureCloudOfMe(groups.store); cid != "" {
			if openConversationByID(cid) {
				if isCompactLayout(W) {
					compactShowChat = true
				}
				return
			}
		}
	}
	notice("Chưa có hội thoại Cloud của tôi")
}

func timelineIncomingAvatarClick(x, y int) bool {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	for i := len(timelineAvatarHits) - 1; i >= 0; i-- {
		ah := timelineAvatarHits[i]
		if x >= ah.x && x < ah.x+ah.w && y >= ah.y && y < ah.y+ah.h {
			openTimelineSenderProfile(ah.m)
			return true
		}
	}
	cl := chatLeft()
	ax := cl + chatPad
	if groups.picking() {
		ax = cl + timelineSelectGutter
	}
	if x < ax || x >= ax+avaM {
		return false
	}
	for _, b := range timelineBubbles {
		if !b.hasAvatar || b.self || y < b.y || y >= b.y+avaM {
			continue
		}
		if groups == nil || selected < 0 || selected >= len(groups.rows) {
			return false
		}
		row := groups.rows[selected]
		if row.Direct {
			if !isCloudThreadSlot(selected) {
				openPeerProfile(selected)
			}
			return true
		}
		for _, h := range hits {
			if (b.msgID != "" && h.m.ID == b.msgID) || h.y == b.y {
				openTimelineSenderProfile(h.m)
				return true
			}
		}
		return false
	}
	return false
}

func desktopClick(x, y int) bool {
	return desktopClickOpts(x, y, 1, false)
}

func desktopClickOpts(x, y, clicks int, shift bool) bool {
	if filter || convMoreMenuOpen {
		return false
	}
	if networkBannerClick(x, y) {
		return true
	}
	bodyTop := mainContentTopY()
	listTop := listY + networkBannerHeight()
	chatTop := top + networkBannerHeight()
	if !isFullWidthNavTab(currentNavTab()) && panelOverlay() && y >= bodyTop {
		if x < detailsLeft() || y < chatTop && x >= W-48 {
			infoOpen = false
			return true
		}
		return rightPanelClick(x, y) || true
	}
	shell := computeShellLayout(W, H, infoOpen)
	if x < navW {
		hit := func(r shellRect) bool { return r.H > 0 && y >= r.Y-4 && y < r.Y+r.H+4 }
		switch {
		case hit(shell.NavSettings):
			navPopover = "settings"
			settingsMenu()
			return true
		case hit(shell.NavTools):
			navPopover = "tools"
			openBizToolsPopover(shellRectToRect(shell.NavTools))
			return true
		case hit(shell.NavScreenshot):
			navPopover = ""
			startSidebarCapture()
			return true
		case hit(shell.NavCloud):
			openCloudShortcut()
			return true
		case hit(shell.NavZCloud):
			navPopover = "zcloud"
			openZCloudPopover(shellRectToRect(shell.NavZCloud))
			return true
		case hit(shell.NavOverflow):
			navPopover = "overflow"
			popupAt(70, max(titleH+8, shell.NavOverflow.Y),
				menuEntry{"zCloud_24_Line", "Zalo Cloud", func() { navPopover = "zcloud"; openZCloudPopover(shellRectToRect(shell.NavOverflow)) }},
				menuEntry{"MyDocs_24_Line", "Cloud của tôi", openCloudShortcut},
			)
			return true
		case hit(shell.SelfAvatar) || y < shell.NavMessages.Y-4:
			navPopover = "self"
			openUserStatusPopover(shellRectToRect(shell.SelfAvatar))
			return true
		case hit(shell.NavMessages):
			now := time.Now()
			isDoubleMsg := !navLastMsgClick.IsZero() && now.Sub(navLastMsgClick) <= 450*time.Millisecond
			navLastMsgClick = now
			navPopover = ""
			if isDoubleMsg && currentNavTab() == TabMessages && !searchActive() {
				if jumpNextUnreadConversation() {
					return true
				}
			}
			compactShowChat = false
			setActiveNavTab(TabMessages)
			closeGlobalSearch()
			offset = 0
			if groups != nil {
				groups.other = false
				groups.clearFilterLabelsAndStatus()
				groups.filter()
			}
			return true
		case hit(shell.NavContacts):
			navPopover = ""
			compactShowChat = false
			closeGlobalSearch()
			setActiveNavTab(TabContacts)
			offset = 0
			if groups != nil {
				groups.other = false
				groups.clearFilterLabelsAndStatus()
				groups.filter()
			}
			return true
		case hit(shell.NavTodo):
			navPopover = ""
			compactShowChat = false
			closeGlobalSearch()
			openTodoWorkspace()
			return true
		}
		return true
	}

	curTab := currentNavTab()
	if curTab == TabContacts && x >= navW && y >= bodyTop {
		if x < navEnd && y < bodyTop+searchH {
			contactsWorkspace.blurSearch()
			if searchActive() {
				closeBtn := shellRect{navEnd - pcSearchPadX - 64, bodyTop + (searchH-fieldH)/2, 64, fieldH}
				clearBtn := shellRect{closeBtn.X - 4 - 26, bodyTop + (searchH-fieldH)/2 + 4, 24, 24}
				if closeBtn.contains(x, y) {
					closeGlobalSearch()
					return true
				}
				if query != "" && clearBtn.contains(x, y) {
					query = ""
					searchPreedit = ""
					offset = 0
					focus = "search"
					globalSearch.active = true
					globalSearch.selIdx = 0
					globalSearch.scrollOff = 0
					if groups != nil {
						groups.filter()
					}
					globalSearch.recompute(true)
					return true
				}
				openGlobalSearch()
				return true
			}
			grpBtn := shellRect{navEnd - pcSearchPadX - 30, bodyTop + (searchH-pcSearchBtnSz)/2, pcSearchBtnSz, pcSearchBtnSz}
			addBtn := shellRect{navEnd - pcSearchPadX - 30 - 7 - 30, bodyTop + (searchH-pcSearchBtnSz)/2, pcSearchBtnSz, pcSearchBtnSz}
			if grpBtn.contains(x, y) {
				openSocial("create", -1)
				return true
			}
			if addBtn.contains(x, y) {
				openSocial("lookup", -1)
				return true
			}
			openGlobalSearch()
			return true
		}
		if globalSearch.active && x < navEnd {
			return globalSearch.click(x, y) || true
		}
		contactsWorkspace.clickAt(x, y, false)
		return true
	}
	if curTab == TabCatalog && x >= navW && y >= bodyTop {
		catalogWorkspaceClick(x, y)
		return true
	}
	if curTab == TabZCloud && x >= navW && y >= bodyTop {
		zcloudWorkspaceClick(x, y)
		return true
	}

	paneVisible := !isCompactLayout(W) || !compactShowChat
	chatVisible := !isCompactLayout(W) || compactShowChat
	paneR := shell.ConvPane.right()

	if isDockedSidebarNavTab(curTab) && paneVisible && x >= navW && x < paneR && y >= bodyTop {
		todoWorkspaceClick(x, y)
		return true
	}

	if paneVisible && x >= navW && x < paneR && y >= bodyTop {
		if y < bodyTop+searchH {
			if searchActive() {
				if shell.CloseSearchBtn.contains(x, y) {
					closeGlobalSearch()
					return true
				}
				if query != "" && shell.SearchClearBtn.contains(x, y) {
					query = ""
					searchPreedit = ""
					offset = 0
					focus = "search"
					globalSearch.active = true
					globalSearch.selIdx = 0
					globalSearch.scrollOff = 0
					if groups != nil {
						groups.filter()
					}
					globalSearch.recompute(true)
					return true
				}
				openGlobalSearch()
				return true
			}
			if shell.CreateGroupBtn.contains(x, y) {
				openSocial("create", -1)
				return true
			}
			if shell.AddFriendBtn.contains(x, y) {
				openSocial("lookup", -1)
				return true
			}
			openGlobalSearch()
			return true
		}
		if globalSearch.active {
			return globalSearch.click(x, y) || true
		}
		if !contactsOnly && y < listTop {
			switch {
			case shell.PriorityTab.contains(x, y):
				convMoreMenuOpen = false
				filter = false
				selectConversationTab(false)
			case shell.OtherTab.contains(x, y):
				convMoreMenuOpen = false
				filter = false
				selectConversationTab(true)
			case shell.LabelFilterClearBtn.H > 0 && shell.LabelFilterClearBtn.contains(x, y):
				clearConversationPill()
				filter = false
			case shell.LabelFilterBtn.contains(x, y):
				convMoreMenuOpen = false
				filter = !filter
			case shell.MoreFilterBtn.contains(x, y):
				filter = false
				convMoreMenuOpen = !convMoreMenuOpen
			}
			return true
		}
		if syncBannerRect.contains(x, y) {
			activateSyncV2Banner()
			return true
		}
		if convListEmptyCTAClick(x, y) {
			return true
		}
		if contactsOnly {
			return true
		}
		// Let the normal row handler select on single and double clicks.
		// Opening a separate window requires the menu or Ctrl+Shift+O.
	}

	if !chatVisible {
		return false
	}
	return chatContentClickOpts(x, y, clicks, shift)
}

// The standalone chat has no navigation rail, conversation list or network
// banner. Its leftmost pixels belong to the timeline and composer.
func chatContentClickOpts(x, y, clicks int, shift bool) bool {
	bodyTop := mainContentTopY()
	chatTop := bodyTop + headerH
	cl := chatLeft()
	if len(people) == 0 || selected < 0 {
		if y >= bodyTop && x >= cl {
			return welcomeCarouselClick(x, y)
		}
		return false
	}
	if groups == nil || selected >= len(groups.rows) {
		return y >= bodyTop && x >= cl
	}
	if selectedBlocked() && x >= cl && y >= bodyTop {
		hiddenConversations()
		return true
	}
	if y >= bodyTop && y < chatTop && x >= cl && x < split() {
		if chatHeaderClick(x, y) {
			return true
		}
		return true
	}
	if (panel() || panelOverlay()) && x >= detailsLeft() && y >= bodyTop {
		if rightPanelClick(x, y) {
			return true
		}
		return true
	}
	if x < cl || x >= split() || y < chatTop {
		return false
	}
	if timelineBannerOrPinClick(x, y) {
		return true
	}
	compH := composerHeight()
	r := split()
	if groups.picking() {
		focus = ""
		if !groups.atLatest() && timelineFabRect.W > 0 && timelineRectContains(timelineFabRect, x, y) {
			groups.latest()
			return true
		}
		groups.selection.clickWithShift(x, y, shift)
		return true
	}
	if composerReadOnly() && y >= H-compH {
		composerLockBarClick(x, y)
		return true
	}
	if y >= H-compH && y < H-compH+composerToolH {
		for _, btn := range composerToolbarButtons(cl, H-compH, r) {
			if btn.rect.right() > r-4 {
				break
			}
			if !btn.rect.contains(x, y) {
				continue
			}
			switch btn.id {
			case "sticker":
				closeAllComposerPopovers()
				stickerPicker(selected, "")
			case "photo":
				closeAllComposerPopovers()
				if local != nil {
					var items []menuEntry
					for i := 0; i < 8; i++ {
						idx := i
						items = append(items, menuEntry{"icon-outline-photo", fmt.Sprintf("Ảnh %d", idx+1), func() { local.post(selected, "[Hình ảnh]", "", idx) }})
					}
					popupAt(x, y, items...)
				} else if online != nil {
					selectAttachments(true)
				}
			case "attach":
				openComposerAttachPopover(btn.rect)
			case "contact":
				closeAllComposerPopovers()
				openSocial("contact", selected)
			case "screenshot":
				closeAllComposerPopovers()
				startCropWithMode(screenshotWithZalo)
			case "screenshot_opt":
				openScreenshotModePopover(btn.rect)
			case "rtf":
				currentDraft().toggleRTFMode()
			case "quickmsg":
				openInlineQuickToolbarPopover(btn.rect)
			case "bankcard":
				closeAllComposerPopovers()
				openBankCardPopover(shellRectToRect(btn.rect))
			case "more":
				openComposerMorePopover(selected, btn.rect)
			}
			return true
		}
		return true
	}
	if y >= H-compH {
		if composerHeadingClick(x, y) {
			return true
		}
		if composerTrayClick(x, y) {
			return true
		}
		if rtfToolsClick(x, y) {
			return true
		}
		emojiR, _ := composerActionRects(cl, r, H)
		if emojiR.contains(x, y) {
			closeAllComposerPopovers()
			emojiPicker(x, y)
			return true
		}
		return false
	}
	if timelineClick(x, y) {
		return true
	}
	if timelineIncomingAvatarClick(x, y) {
		return true
	}
	if timelineTextMouseDown(x, y, clicks) {
		return true
	}
	if clicks == 2 && timelineDoubleClickReply(x, y) {
		return true
	}
	for _, h := range reactionHits {
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			showReactors(h.m)
			return true
		}
	}
	for _, q := range quotedHits {
		if x >= q.x && x < q.x+q.w && y >= q.y && y < q.y+34 {
			if groups != nil && selected >= 0 && selected < len(groups.rows) {
				jumpMessage(selected, groups.rows[selected].ID, q.mid, "")
			}
			return true
		}
	}
	if activateCardHit(x, y) {
		return true
	}
	if timelineTextSel.dragging {
		return true
	}
	for _, h := range hits {
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			if h.m.LocalID != "" && online != nil {
				online.pendingMenu(h.m.LocalID, x, y)
				return true
			}
			if activateMessageCardAt(h.m, x, y) {
				return true
			}
			if (h.m.Text == "[Video]" || h.m.Text == "[Tin nhắn thoại]") && avatarURL(h.m.Details().URL) {
				m := h.m
				openClip(m, m.Details().URL, nil, func() { attachmentMenu(m) })
				return true
			}
			if (h.m.Text == "[Hình ảnh]" || h.m.Text == "[GIF]") && mediaURL(h.m.Details().URL) {
				openPhoto(h.m)
				return true
			}
			if h.m.Extra != "" && h.m.Details().URL != "" && h.m.Thumb == "" {
				attachmentMenu(h.m)
				return true
			}
			if strings.HasPrefix(h.m.Text, "[Bình chọn] ") && groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Direct {
				for _, p := range personal().Polls[groups.rows[selected].ID] {
					if strings.TrimPrefix(h.m.Text, "[Bình chọn] ") == p.Question {
						openPoll(selected, p)
						return true
					}
				}
			}
			if mediaURL(h.m.Thumb) {
				openPhoto(h.m)
				return true
			}
			if h.m.Image > 0 {
				gallery = h.m.Image - 1
				return true
			}
		}
	}
	return false
}

const (
	desktopPrefsKey      = "desktop-os/v1"
	accountSettingsKey   = "account-settings/v1"
	recentSearchStoreKey = "recent-search/v1"
	serviceMetaStoreKey  = "service-meta/v1"
	maxProtocolQueue     = 16
	maxRecentKeywords    = 20
	windowsRunRegPath    = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	windowsRunRegValue   = "ZaloGo"
	windowsProtoRegPath  = `HKCU\Software\Classes\zalo`
	windowsToastAUMID    = "com.zalo.go"
)

type trayAction string

const (
	trayActionOpen trayAction = "open"
	trayActionHide trayAction = "hide"
	trayActionLock trayAction = "lock"
	trayActionQuit trayAction = "quit"
)

type trayMenuItem struct {
	ID      trayAction
	Label   string
	Enabled bool
}

type trayState struct {
	Tooltip      string
	BadgeCount   uint64
	BadgeText    string
	HiddenToTray bool
	Locked       bool
	Menu         []trayMenuItem
}

type trayBackend interface {
	Start(onAction func(trayAction)) error
	Update(state trayState) error
	Close() error
}

type desktopWindowHost interface {
	Hide()
	Show()
	Restore()
	Minimize()
	Raise()
	PulseOnTop()
	SetTitle(title string)
	Flash(op int32)
	IsFocused() bool
	IsMinimized() bool
	RequestQuit()
}

type osNotification struct {
	ID            string
	Tag           string
	Title         string
	TitlePrefix   string
	Body          string
	LabelColor    uint32
	Avatar        *image.NRGBA
	AvatarKind    notifAvatarKind
	AvatarKey     string
	Dark          bool
	NoAutoClose   bool
	dismissAfter  time.Duration
	PrivacyMasked bool
	Silent        bool
	ReplacesID    string
}

type osNotifyDriver interface {
	Show(ctx context.Context, n osNotification) (string, error)
	Close(ctx context.Context, id string) error
}

type inPlaceNotifyDriver interface {
	replacesInPlace() bool
}

type shutdownNotifyDriver interface {
	shutdown()
}

type desktopPrefs struct {
	CloseToTray         bool `json:"closeToTray"`
	NativeNotifications bool `json:"nativeNotifications"`
	AutoStart           bool `json:"autoStart"`
}

func defaultDesktopPrefs() desktopPrefs {
	return desktopPrefs{
		CloseToTray:         true,
		NativeNotifications: true,
	}
}

type activeNotifRecord struct {
	id         string
	externalID string
	tag        string
	threadID   model.ID
	msgID      string
	createdAt  time.Time
	expiresAt  time.Time
}

type badgeGateKey struct {
	groupsPtr    uintptr
	groupsRev    uint64
	rowCount     int
	hiddenGen    uint64
	hiddenReady  bool
	muteGen      uint64
	muteDue      int64
	muteCount    int
	lockOpen     bool
	lockEnabled  bool
	hiddenToTray bool
	winFocused   bool
	quiet        bool
	noFlash      bool
	trayActive   bool
}

type desktopSDLFuncs struct {
	once           sync.Once
	showWindow     func(uintptr)
	raiseWindow    func(uintptr)
	setAlwaysOnTop func(uintptr, int32)
	pushEvent      func(*[64]byte) int32
}

var desktopSDL desktopSDLFuncs

func bindDesktopSDL() {
	desktopSDL.once.Do(func() {
		if sdlHandle == 0 {
			return
		}
		bind := func(fn any, sym string) {
			defer func() { _ = recover() }()
			purego.RegisterLibFunc(fn, sdlHandle, sym)
		}
		bind(&desktopSDL.showWindow, "SDL_ShowWindow")
		bind(&desktopSDL.raiseWindow, "SDL_RaiseWindow")
		bind(&desktopSDL.setAlwaysOnTop, "SDL_SetWindowAlwaysOnTop")
		bind(&desktopSDL.pushEvent, "SDL_PushEvent")
	})
}

type sdlWindowHost struct{}

func (sdlWindowHost) Hide() {
	mw := mainWindowPtr()
	if mw == 0 || api.HideWindow == nil {
		return
	}
	// The Windows close-to-tray path leaves maximized mode before hiding.
	// A taskbar minimize must preserve the previous state for the next restore.
	if runtime.GOOS == "windows" && api.GetWindowFlags != nil && api.RestoreWindow != nil {
		flags := api.GetWindowFlags(mw)
		if flags&(sdlWindowFlagMaximized|sdlWindowFlagMinimized|sdlWindowFlagHidden) == sdlWindowFlagMaximized {
			api.RestoreWindow(mw)
			windowMaximized = false
		}
	}
	api.HideWindow(mw)
}
func (sdlWindowHost) Show() {
	bindDesktopSDL()
	if mw := mainWindowPtr(); mw != 0 && desktopSDL.showWindow != nil {
		desktopSDL.showWindow(mw)
	}
}
func (sdlWindowHost) Restore() {
	if mw := mainWindowPtr(); mw != 0 && api.RestoreWindow != nil {
		api.RestoreWindow(mw)
	}
}
func (sdlWindowHost) Minimize() {
	if mw := mainWindowPtr(); mw != 0 && api.MinimizeWindow != nil {
		api.MinimizeWindow(mw)
	}
}
func (sdlWindowHost) Raise() {
	bindDesktopSDL()
	if mw := mainWindowPtr(); mw != 0 && desktopSDL.raiseWindow != nil {
		desktopSDL.raiseWindow(mw)
	}
}
func (sdlWindowHost) PulseOnTop() {
	bindDesktopSDL()
	if mw := mainWindowPtr(); mw != 0 && desktopSDL.setAlwaysOnTop != nil {
		desktopSDL.setAlwaysOnTop(mw, 1)
		desktopSDL.setAlwaysOnTop(mw, 0)
	}
}
func (sdlWindowHost) SetTitle(title string) {
	if mw := mainWindowPtr(); mw != 0 && api.SetWindowTitle != nil {
		api.SetWindowTitle(mw, title)
	}
}
func (sdlWindowHost) Flash(op int32) {
	if mw := mainWindowPtr(); mw != 0 && flashWindow != nil {
		flashWindow(mw, op)
	}
}
func (sdlWindowHost) IsFocused() bool {
	mw := mainWindowPtr()
	if mw == 0 || api.GetWindowFlags == nil {
		return false
	}
	return api.GetWindowFlags(mw)&0x200 != 0
}
func (sdlWindowHost) IsMinimized() bool {
	mw := mainWindowPtr()
	if mw == 0 || api.GetWindowFlags == nil {
		return false
	}
	return api.GetWindowFlags(mw)&0x40 != 0
}
func (sdlWindowHost) RequestQuit() {
	bindDesktopSDL()
	if desktopSDL.pushEvent != nil {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[:], 0x100)
		desktopSDL.pushEvent(&ev)
	}
}

type desktopManager struct {
	mu                 sync.Mutex
	active             bool
	prefs              desktopPrefs
	window             desktopWindowHost
	tray               trayBackend
	trayActive         bool
	notifier           osNotifyDriver
	autostart          autostartManager
	hiddenToTray       bool
	quitting           bool
	lastUnread         uint64
	lastTitle          string
	lastFlash          time.Time
	flashing           bool
	lastTrayState      trayState
	trayStateSet       bool
	actions            chan trayAction
	notifClicks        chan string
	notifSeq           uint64
	activeNotifs       map[string]activeNotifRecord
	nextNotifExpiry    time.Time
	tagToNotif         map[string]string
	pendingNotifThread model.ID
	pendingNotifMsgID  string
	pendingURIs        []string
	observedAlertID    model.ID
	observedAlertCount int
	badgeGateValid     bool
	lastBadgeKey       badgeGateKey
	pendingNotifAvatar *notificationAvatarRefresh
	onShowFromTray     func()
	onProtocolDispatch func(zaloLink) bool
	nowFn              func() time.Time
	accountSettings    accountSettingsStore
	recentSearch       desktopRecentSearchStore
	serviceMeta        serviceMetaStore
}

var desktopOS = newDesktopManager()

func newDesktopManager() *desktopManager {
	return &desktopManager{
		prefs:        defaultDesktopPrefs(),
		window:       sdlWindowHost{},
		autostart:    defaultAutostartManager(),
		actions:      make(chan trayAction, 16),
		notifClicks:  make(chan string, 16),
		activeNotifs: map[string]activeNotifRecord{},
		tagToNotif:   map[string]string{},
		nowFn:        time.Now,
	}
}

func (m *desktopManager) now() time.Time {
	if m != nil && m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *desktopManager) init(tray trayBackend, notifier osNotifyDriver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.window == nil {
		m.window = sdlWindowHost{}
	}
	if m.actions == nil {
		m.actions = make(chan trayAction, 16)
	}
	if m.notifClicks == nil {
		m.notifClicks = make(chan string, 16)
	}
	if m.activeNotifs == nil {
		m.activeNotifs = map[string]activeNotifRecord{}
	}
	if m.tagToNotif == nil {
		m.tagToNotif = map[string]string{}
	}
	m.quitting = false
	m.hiddenToTray = false
	m.trayStateSet = false
	m.badgeGateValid = false
	m.notifier = notifier
	m.active = true
	if tray != nil {
		m.tray = tray
		if err := tray.Start(func(act trayAction) {
			select {
			case m.actions <- act:
			default:
			}
			wakeUI()
		}); err == nil {
			m.trayActive = true
		} else {
			m.trayActive = false
		}
	}
}

func (m *desktopManager) startRuntime() {
	if os.Getenv("TEST_GPU") == "1" {
		m.init(nil, nil)
		return
	}
	initAlertSound()
	m.init(newNativeTray(), newNativePopupDriver())
}

func (m *desktopManager) shutdown() {
	m.mu.Lock()
	tray := m.tray
	notifier := m.notifier
	notifs := maps.Clone(m.activeNotifs)
	m.tray = nil
	m.trayActive = false
	m.notifier = nil
	m.active = false
	m.hiddenToTray = false
	m.quitting = false
	m.badgeGateValid = false
	clear(m.activeNotifs)
	clear(m.tagToNotif)
	m.nextNotifExpiry = time.Time{}
	m.pendingNotifAvatar = nil
	m.pendingNotifThread = ""
	m.pendingNotifMsgID = ""
	m.pendingURIs = nil
	m.mu.Unlock()

	if notifier != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		for _, rec := range notifs {
			if rec.externalID != "" {
				_ = notifier.Close(ctx, rec.externalID)
			}
		}
		cancel()
		if sd, ok := notifier.(shutdownNotifyDriver); ok {
			sd.shutdown()
		}
	}
	if tray != nil {
		_ = tray.Close()
	}
}

func (m *desktopManager) loadPrefs(a *archive) error {
	p := defaultDesktopPrefs()
	if a != nil {
		// A missing row leaves defaults intact. A stored all-false value is valid.
		if err := a.readSetting(desktopPrefsKey, &p); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.prefs = p
	m.mu.Unlock()
	return nil
}

func (m *desktopManager) savePrefs(a *archive, p desktopPrefs) error {
	if a != nil {
		if err := a.writeSetting(desktopPrefsKey, p); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.prefs = p
	m.mu.Unlock()
	return nil
}

func (m *desktopManager) buildTrayMenu(locked bool) []trayMenuItem {
	items := []trayMenuItem{
		{ID: trayActionOpen, Label: "Mở Zalo", Enabled: true},
		{ID: trayActionHide, Label: "Ẩn xuống khay hệ thống", Enabled: !m.hiddenToTray},
	}
	if screenLock.enabled() && !locked {
		items = append(items, trayMenuItem{ID: trayActionLock, Label: "Khóa màn hình", Enabled: true})
	}
	items = append(items, trayMenuItem{ID: trayActionQuit, Label: "Thoát", Enabled: true})
	return items
}

func desktopFormatUnreadBadge(unread uint64) string {
	switch {
	case unread == 0:
		return ""
	case unread > 5:
		return "5+"
	default:
		return strconv.FormatUint(unread, 10)
	}
}

func visibleUnreadCountAt(n *network, opt alertOptions, now time.Time) uint64 {
	if screenLock.open() || opt.Silent || opt.snoozedAt(now) || groups == nil {
		return 0
	}
	nowSec := now.Unix()
	var total uint64
	for _, r := range groups.rows {
		if r.Left {
			continue
		}
		if n != nil {
			if n.isHiddenChat(r.ID) || n.isMutedAt(r.ID, nowSec) {
				continue
			}
		} else if hiddenChat(r.ID) || r.Muted {
			continue
		}
		total += r.Unread
	}
	return total
}

func visibleUnreadCount() uint64 {
	return visibleUnreadCountAt(online, alertSettingsSnapshot(), desktopOS.now())
}

func (m *desktopManager) isHiddenToTray() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	h := m.hiddenToTray
	m.mu.Unlock()
	return h
}

func mainWindowFocused() bool {
	if desktopOS.isHiddenToTray() {
		return false
	}
	desktopOS.mu.Lock()
	w := desktopOS.window
	desktopOS.mu.Unlock()
	if w != nil {
		if _, isSDL := w.(sdlWindowHost); !isSDL {
			return w.IsFocused() && !w.IsMinimized()
		}
	}
	if sdlWindowLive {
		return windowFocused && !windowHidden && !windowMinimized && win != 0
	}
	if win != 0 && api.GetWindowFlags != nil {
		flags := api.GetWindowFlags(win)
		return flags&0x200 != 0 && flags&0x40 == 0 && flags&0x8 == 0
	}
	return windowFocused && !windowHidden && !windowMinimized && win != 0
}

func (m *desktopManager) computeTrayState(unread uint64, locked bool) trayState {
	if locked {
		unread = 0
	}
	tooltip := "Zalo"
	if unread > 0 {
		tooltip = fmt.Sprintf("Zalo (%d tin nhắn chưa đọc)", unread)
	}
	return trayState{
		Tooltip:      tooltip,
		BadgeCount:   unread,
		BadgeText:    desktopFormatUnreadBadge(unread),
		HiddenToTray: m.hiddenToTray,
		Locked:       locked,
		Menu:         m.buildTrayMenu(locked),
	}
}

func sameTrayState(a, b trayState) bool {
	if a.Tooltip != b.Tooltip || a.BadgeCount != b.BadgeCount || a.BadgeText != b.BadgeText || a.HiddenToTray != b.HiddenToTray || a.Locked != b.Locked || len(a.Menu) != len(b.Menu) {
		return false
	}
	for i := range a.Menu {
		if a.Menu[i] != b.Menu[i] {
			return false
		}
	}
	return true
}

func (m *desktopManager) syncTitleAt(n *network, opt alertOptions, now time.Time, prevAlertTitle string) string {
	unread := visibleUnreadCountAt(n, opt, now)
	m.mu.Lock()
	prevUnread := m.lastUnread
	prevTitle := m.lastTitle
	m.mu.Unlock()

	title := "Zalo"
	if unread > 0 {
		if unread == prevUnread && prevTitle != "" && prevTitle != "Zalo" {
			title = prevTitle
		} else {
			title = fmt.Sprintf("(%d) Zalo", unread)
		}
	}
	if title != prevAlertTitle || title != prevTitle {
		if win != 0 && api.SetWindowTitle != nil {
			api.SetWindowTitle(win, title)
		}
		m.mu.Lock()
		m.lastTitle = title
		m.mu.Unlock()
	}
	return title
}

func (m *desktopManager) syncUnreadBadge(now time.Time) bool {
	locked := screenLock.open()
	lockEnabled := screenLock.enabled()
	opt := alertSettingsSnapshot()
	quiet := locked || opt.Silent || opt.snoozedAt(now)
	noFlash := opt.NoFlash

	var groupsPtr uintptr
	var groupsRev uint64
	var rowCount int
	if groups != nil {
		groupsPtr = uintptr(unsafe.Pointer(groups))
		groupsRev = groups.rev
		rowCount = len(groups.rows)
	}
	var hiddenGen, muteGen uint64
	var muteDue int64
	var muteCount int
	hiddenReady := true
	if online != nil {
		hiddenGen = online.hidden.generation
		hiddenReady = online.hidden.ready
		muteGen = online.muteGeneration
		muteDue = online.muteDue
		muteCount = len(online.mutes)
	}

	m.mu.Lock()
	w := m.window
	tray := m.tray
	trayActive := m.trayActive
	hidden := m.hiddenToTray
	var focused bool
	if !hidden && w != nil {
		if _, isSDL := w.(sdlWindowHost); isSDL {
			focused = windowFocused && !windowHidden && !windowMinimized
		} else {
			focused = w.IsFocused() && !w.IsMinimized()
		}
	}
	gateKey := badgeGateKey{
		groupsPtr:    groupsPtr,
		groupsRev:    groupsRev,
		rowCount:     rowCount,
		hiddenGen:    hiddenGen,
		hiddenReady:  hiddenReady,
		muteGen:      muteGen,
		muteDue:      muteDue,
		muteCount:    muteCount,
		lockOpen:     locked,
		lockEnabled:  lockEnabled,
		hiddenToTray: hidden,
		winFocused:   focused,
		quiet:        quiet,
		noFlash:      noFlash,
		trayActive:   trayActive,
	}
	// Fast-path dirty-version gate: zero allocations and zero FFI when unchanged.
	if m.badgeGateValid && m.lastBadgeKey == gateKey {
		if rowCount > 32 {
			m.mu.Unlock()
			return false
		}
		prevUnread := m.lastUnread
		m.mu.Unlock()
		if visibleUnreadCountAt(online, opt, now) == prevUnread {
			return false
		}
		m.mu.Lock()
	}

	unread := visibleUnreadCountAt(online, opt, now)
	prevUnread := m.lastUnread
	prevTitle := m.lastTitle
	flashing := m.flashing
	lastFlash := m.lastFlash

	title := "Zalo"
	if !locked && unread > 0 {
		if unread == prevUnread && prevTitle != "" && prevTitle != "Zalo" {
			title = prevTitle
		} else {
			title = fmt.Sprintf("(%d) Zalo", unread)
		}
	}

	var state trayState
	stateChanged := false
	if trayActive && tray != nil {
		state = m.computeTrayState(unread, locked)
		stateChanged = !m.trayStateSet || !sameTrayState(m.lastTrayState, state)
		if stateChanged {
			m.lastTrayState = state
			m.trayStateSet = true
		}
	}
	m.lastUnread = unread
	m.lastTitle = title
	m.lastBadgeKey = gateKey
	m.badgeGateValid = true
	m.mu.Unlock()

	changed := false
	if w != nil {
		if title != prevTitle {
			w.SetTitle(title)
			changed = true
		}
		if locked || noFlash || unread == 0 || focused {
			if flashing {
				w.Flash(0)
				m.mu.Lock()
				m.flashing = false
				m.mu.Unlock()
				changed = true
			}
		} else if unread > prevUnread && !noFlash && (lastFlash.IsZero() || now.Sub(lastFlash) >= 4*time.Second || now.Before(lastFlash)) {
			w.Flash(1)
			m.mu.Lock()
			m.lastFlash = now
			m.flashing = true
			m.mu.Unlock()
			changed = true
		}
	}
	if trayActive && tray != nil && stateChanged {
		_ = tray.Update(state)
		changed = true
	}
	return changed
}

// handleCloseRequest mirrors Zalo PC window-manager.ts:195-201: closing the
// window hides to tray when tray is active and CloseToTray is enabled; actual
// process exit happens via tray "Thoát" or explicit logout/forget.
func (m *desktopManager) handleCloseRequest() bool {
	m.mu.Lock()
	shouldQuit := m.quitting || !m.prefs.CloseToTray || !m.trayActive
	m.mu.Unlock()
	if shouldQuit {
		return true
	}
	m.hideToTray()
	return false
}

func desktopHandleClose() bool {
	return desktopOS.handleCloseRequest()
}

// Start can complete before Explorer accepts the icon. Other backends
// with synchronous registration continue to use trayActive alone.
func (m *desktopManager) trayReadyLocked() bool {
	if !m.trayActive {
		return false
	}
	if t, ok := m.tray.(interface{ Ready() bool }); ok {
		return t.Ready()
	}
	return true
}

// Called on the SDL thread after the shell reports losing a registered
// icon. Keep a taskbar entry without activating a background conversation.
func (m *desktopManager) recoverLostTray() bool {
	m.mu.Lock()
	if !m.hiddenToTray || m.quitting || m.trayReadyLocked() {
		m.mu.Unlock()
		return false
	}
	m.hiddenToTray = false
	w := m.window
	m.mu.Unlock()
	if w != nil {
		w.Show()
		w.Minimize()
	}
	return true
}

func (m *desktopManager) hideToTray() {
	m.mu.Lock()
	w := m.window
	ready := m.trayReadyLocked()
	wasHidden := m.hiddenToTray
	m.hiddenToTray = ready
	m.mu.Unlock()
	if w != nil {
		if ready {
			w.Hide()
		} else {
			if wasHidden {
				w.Show()
			}
			w.Minimize()
		}
	}
	if online != nil {
		online.onPresenceBackground(m.now())
	} else {
		notifyBackgroundState(online)
	}
	m.syncUnreadBadge(m.now())
}

// notifyBackgroundState reports background transition to Zalo via
// ProfileService.ChangeFgToBg (CORE-0435) asynchronously when online.
func notifyBackgroundState(n *network) {
	if n == nil || n.c == nil || n.wg == nil || n.ctx == nil || connectionDown.Load() {
		return
	}
	c := n.c
	parent := n.ctx
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		_ = c.Profile.ChangeFgToBg(ctx, 1)
	})
}

func (m *desktopManager) showFromTray() {
	m.mu.Lock()
	w := m.window
	cb := m.onShowFromTray
	m.hiddenToTray = false
	wasFlashing := m.flashing
	m.flashing = false
	m.mu.Unlock()
	if w != nil {
		if w.IsMinimized() {
			w.Restore()
		}
		w.Show()
		if runtime.GOOS == "windows" {
			w.PulseOnTop()
		}
		w.Raise()
		if wasFlashing {
			w.Flash(0)
		}
	}
	m.syncUnreadBadge(m.now())
	if online != nil && !screenLock.open() {
		online.onPresenceForeground(m.now())
	}
	if cb != nil {
		cb()
	}
}

func (m *desktopManager) quitFromTray() {
	m.mu.Lock()
	m.quitting = true
	w := m.window
	m.mu.Unlock()
	if online != nil {
		online.sendDeactiveSync(800 * time.Millisecond)
	}
	// Push SDL_QUIT instead of setting exitRequested so saved session and
	// encrypted history are preserved (exitRequested wipes local data).
	if w != nil {
		w.RequestQuit()
	}
}

func (m *desktopManager) triggerTrayAction(act trayAction) bool {
	switch act {
	case trayActionOpen:
		m.showFromTray()
		return true
	case trayActionHide:
		m.hideToTray()
		return true
	case trayActionLock:
		if screenLock.enabled() && !screenLock.open() {
			screenLock.start("unlock")
			return true
		}
	case trayActionQuit:
		m.quitFromTray()
		return true
	}
	return false
}

func (m *desktopManager) onLockStateChanged(locked bool) {
	if locked {
		m.clearActiveNotifications()
	}
	if online != nil {
		online.onAppLockChanged(locked)
	}
	m.syncUnreadBadge(m.now())
	if !locked {
		m.flushAfterUnlock()
	}
}

func (m *desktopManager) clearActiveNotifications() {
	m.mu.Lock()
	notifier := m.notifier
	notifs := maps.Clone(m.activeNotifs)
	clear(m.activeNotifs)
	clear(m.tagToNotif)
	m.nextNotifExpiry = time.Time{}
	m.pendingNotifAvatar = nil
	m.mu.Unlock()
	if notifier == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, rec := range notifs {
		if rec.externalID != "" {
			_ = notifier.Close(ctx, rec.externalID)
		}
	}
}

func alertSettingsSnapshot() alertOptions {
	if groups != nil && groups.personal != nil {
		return groups.personal.Alerts
	}
	return alertOptions{}
}

func threadTitleForNotification(id model.ID) string {
	if groups != nil {
		for i, r := range groups.rows {
			if r.ID == id && i < len(people) && people[i].name != "" {
				return people[i].name
			}
		}
	}
	return "Zalo"
}

func notifLabelColorForThread(id model.ID) uint32 {
	if groups == nil || id == "" {
		return 0
	}
	if online != nil {
		if c := groups.accountLabelColor(id); c != 0 {
			return c
		}
	}
	if groups.personal != nil {
		if c := labelColor(groups.personal.Labels[id]); c != 0 {
			return c
		}
	}
	for i, r := range groups.rows {
		if r.ID == id && i < len(people) {
			return people[i].tag
		}
	}
	return 0
}

func notifAvatarForThread(id model.ID) (*image.NRGBA, notifAvatarKind) {
	if groups != nil && photos != nil && id != "" {
		for _, r := range groups.rows {
			if r.ID == id {
				link := r.Avatar
				if link == "" && r.Direct {
					link = groups.senderPhotos[strings.TrimPrefix(id.String(), "u")]
				}
				if !photos.allowed(link) {
					break
				}
				if im := photos.getCPUAvatar(link); im != nil {
					return im, notifAvatarPhoto
				}
				// The CPU notification cache is smaller than the texture cache.
				// Reuse decoded pixels after CPU eviction before fetching again.
				if tx := textures[photos.key(link)]; tx != nil && tx.srcNRGBA != nil {
					photos.storeCPUAvatar(link, tx.srcNRGBA)
					if im := photos.getCPUAvatar(link); im != nil {
						return im, notifAvatarPhoto
					}
				}
				// Notifications also arrive for chats outside the list viewport.
				// The regular two-worker queue handles retries and deduplication.
				photos.enqueue(link)
				break
			}
		}
	}
	return nil, notifAvatarZaloLogo
}

func isUnrespondedStranger(id model.ID, alert incomingAlert) bool {
	if groups == nil || id == "" {
		return false
	}
	if online != nil && isCloudOfMeThread(online.c, id) {
		return false
	}
	for _, r := range groups.rows {
		if r.ID != id {
			continue
		}
		if !r.Direct || r.Friend {
			return false
		}
		// Received counts all messages (self + incoming); Incoming counts non-self.
		// If we have sent at least one reply (Received > Incoming), no longer unresponded.
		if r.Received > r.Incoming {
			return false
		}
		return r.Incoming > 0 || alert.MsgID != "" || alert.Preview != ""
	}
	return false
}

func resolveAlertSenderName(uid model.ID, fallback string) string {
	if name := strings.TrimSpace(fallback); name != "" {
		return name
	}
	if uid == "" || groups == nil {
		return ""
	}
	directID := model.ID("u" + strings.TrimPrefix(uid.String(), "u"))
	for i, r := range groups.rows {
		if r.ID == directID {
			if r.Name != "" {
				return r.Name
			}
			if i < len(people) && people[i].name != "" {
				return people[i].name
			}
			break
		}
	}
	return ""
}

func notifUrgencyPrefix(urgency int) string {
	switch urgency {
	case int(model.UrgencyImportant):
		return "Quan trọng - "
	case int(model.UrgencyUrgent):
		return "Khẩn cấp - "
	default:
		return ""
	}
}

func (m *desktopManager) canEmitNotification(threadID model.ID, now time.Time) (alertOptions, bool) {
	if threadID == "" {
		return alertOptions{}, false
	}
	m.mu.Lock()
	enabled := m.prefs.NativeNotifications
	m.mu.Unlock()
	if !enabled {
		return alertOptions{}, false
	}
	opt := alertSettingsSnapshot()
	if opt.Silent || opt.Until > now.Unix() {
		return alertOptions{}, false
	}
	if online != nil {
		if online.isMutedAt(threadID, now.Unix()) || online.isHiddenChat(threadID) {
			return alertOptions{}, false
		}
	}
	// Hidden chats MUST NEVER emit OS/popup notification metadata or content.
	if hiddenChat(threadID) {
		return alertOptions{}, false
	}
	if groups != nil {
		for _, r := range groups.rows {
			if r.ID == threadID {
				if r.Left || (online == nil && r.Muted) {
					return alertOptions{}, false
				}
				break
			}
		}
	}
	return opt, true
}

// buildNotification enforces zero content leak when locked, hidden, muted, or
// under HideName/DND. Preserves desktop_test.go fallback when Preview == "".
func (m *desktopManager) buildNotification(threadID model.ID, count int, now time.Time) (osNotification, bool) {
	opt, ok := m.canEmitNotification(threadID, now)
	if !ok {
		return osNotification{}, false
	}
	if count <= 0 {
		count = 1
	}
	dark := theme == night
	// Exact Zalo PC locked behavior (compact-app-pc.pretty.js:229298-229309):
	// generic "Zalo" / "Bạn có tin nhắn mới" with opaque locked tag so
	// neither sender, group, content, nor thread ID leaks to OS history.
	if screenLock.open() {
		return osNotification{
			Tag:           "zalo-locked",
			Title:         "Zalo",
			Body:          "Bạn có tin nhắn mới",
			AvatarKind:    notifAvatarZaloLogo,
			Dark:          dark,
			PrivacyMasked: true,
		}, true
	}
	body := "Bạn có tin nhắn mới"
	if count > 1 {
		body = fmt.Sprintf("%d tin nhắn mới", count)
	}
	if opt.HideName {
		return osNotification{
			Tag:           "zalo-private",
			Title:         "Zalo",
			Body:          body,
			AvatarKind:    notifAvatarZaloLogo,
			Dark:          dark,
			PrivacyMasked: true,
		}, true
	}
	ava, avaKind := notifAvatarForThread(threadID)
	return osNotification{
		Tag:        "conv:" + threadID.String(),
		Title:      threadTitleForNotification(threadID),
		Body:       body,
		LabelColor: notifLabelColorForThread(threadID),
		Avatar:     ava,
		AvatarKind: avaKind,
		AvatarKey:  threadID.String(),
		Dark:       dark,
	}, true
}

// buildNotificationFromAlert formats a rich Real Zalo PC bottom-right corner
// notification card (Group "Nhóm: <Name>" + "<Sender>: <preview>", Stranger
// "NGƯỜI LẠ" / "Đã gửi tin nhắn cho bạn", App-Lock & HideName masking,
// urgency prefix, category label bar, and 52x52 circular avatar).
func (m *desktopManager) buildNotificationFromAlert(alert incomingAlert, count int, now time.Time) (osNotification, bool) {
	threadID := alert.ThreadID
	opt, ok := m.canEmitNotification(threadID, now)
	if !ok {
		return osNotification{}, false
	}
	if count <= 0 {
		count = 1
	}
	dark := theme == night
	if screenLock.open() {
		return osNotification{
			Tag:           "zalo-locked",
			Title:         "Zalo",
			Body:          "Bạn có tin nhắn mới",
			AvatarKind:    notifAvatarZaloLogo,
			Dark:          dark,
			PrivacyMasked: true,
		}, true
	}
	fallbackBody := "Bạn có tin nhắn mới"
	if count > 1 {
		fallbackBody = fmt.Sprintf("%d tin nhắn mới", count)
	}
	if opt.HideName {
		return osNotification{
			Tag:           "zalo-private",
			Title:         "Zalo",
			Body:          fallbackBody,
			AvatarKind:    notifAvatarZaloLogo,
			Dark:          dark,
			PrivacyMasked: true,
		}, true
	}
	if isUnrespondedStranger(threadID, alert) {
		return osNotification{
			Tag:           "conv:" + threadID.String(),
			Title:         "NGƯỜI LẠ",
			Body:          "Đã gửi tin nhắn cho bạn",
			AvatarKind:    notifAvatarStranger,
			Dark:          dark,
			PrivacyMasked: true,
		}, true
	}

	isDirect := alert.Direct || strings.HasPrefix(threadID.String(), "u")
	if groups != nil {
		for _, r := range groups.rows {
			if r.ID == threadID {
				isDirect = r.Direct
				break
			}
		}
	}

	title := threadTitleForNotification(threadID)
	preview := collapseSingleLine(alert.Preview)
	body := fallbackBody
	if !isDirect {
		if title != "Zalo" && !strings.HasPrefix(title, "Nhóm:") {
			title = "Nhóm: " + title
		}
		if preview != "" {
			sender := resolveAlertSenderName(alert.SenderUID, alert.SenderName)
			switch {
			case alert.MentionMe && sender != "":
				body = sender + " nhắc đến bạn: " + preview
			case alert.MentionMe:
				body = "Nhắc đến bạn: " + preview
			case alert.MentionAll && sender != "":
				body = sender + " nhắc cả nhóm: " + preview
			case alert.MentionAll:
				body = "Nhắc cả nhóm: " + preview
			case sender != "":
				body = sender + ": " + preview
			default:
				body = preview
			}
		}
	} else if preview != "" {
		body = preview
	}

	ava, avaKind := notifAvatarForThread(threadID)
	return osNotification{
		Tag:         "conv:" + threadID.String(),
		Title:       title,
		TitlePrefix: notifUrgencyPrefix(alert.Urgency),
		Body:        body,
		LabelColor:  notifLabelColorForThread(threadID),
		Avatar:      ava,
		AvatarKind:  avaKind,
		AvatarKey:   threadID.String(),
		Dark:        dark,
	}, true
}

func (m *desktopManager) dispatchNotification(n osNotification, threadID model.ID, msgID string, now time.Time) (string, bool) {
	n.dismissAfter = currentPopupDuration()
	until := time.Time{}
	if d := n.lifetime(); d > 0 {
		until = now.Add(d)
	}
	m.mu.Lock()
	m.expireNotificationsLocked(now)
	notifier := m.notifier
	m.notifSeq++
	id := fmt.Sprintf("znoti-%d", m.notifSeq)
	n.ID = id
	var prev activeNotifRecord
	var hadPrev bool
	if n.Tag != "" {
		if prevID, exists := m.tagToNotif[n.Tag]; exists {
			prev, hadPrev = m.activeNotifs[prevID]
			delete(m.activeNotifs, prevID)
			delete(m.tagToNotif, n.Tag)
			if hadPrev && prev.externalID != "" {
				n.ReplacesID = prev.externalID
			}
		}
	}
	m.mu.Unlock()

	if notifier == nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	replacesInPlace := false
	if ip, ok := notifier.(inPlaceNotifyDriver); ok && ip.replacesInPlace() {
		replacesInPlace = true
	}
	if !replacesInPlace && hadPrev && prev.externalID != "" {
		_ = notifier.Close(ctx, prev.externalID)
	}
	extID, err := notifier.Show(ctx, n)
	if err != nil {
		return "", false
	}
	if extID == "" {
		extID = id
	}
	m.mu.Lock()
	m.activeNotifs[id] = activeNotifRecord{
		id:         id,
		externalID: extID,
		tag:        n.Tag,
		threadID:   threadID,
		msgID:      msgID,
		createdAt:  now,
		expiresAt:  until,
	}
	if !until.IsZero() && (m.nextNotifExpiry.IsZero() || until.Before(m.nextNotifExpiry)) {
		m.nextNotifExpiry = until
	}
	if n.Tag != "" {
		m.tagToNotif[n.Tag] = id
	}
	m.pendingNotifAvatar = nil
	if _, ok := notifier.(avatarNotifyDriver); ok && !n.PrivacyMasked && n.Avatar == nil && photos != nil {
		if until.IsZero() {
			// Keep the image retry bounded even for a sticky notification.
			until = now.Add(notifAutoDismissDuration)
		}
		m.pendingNotifAvatar = &notificationAvatarRefresh{id: id, externalID: extID, threadID: threadID, cache: photos, until: until}
	}
	m.mu.Unlock()
	return id, true
}

func (m *desktopManager) notifyIncoming(threadID model.ID, count int) (string, bool) {
	now := m.now()
	n, ok := m.buildNotification(threadID, count, now)
	if !ok {
		return "", false
	}
	return m.dispatchNotification(n, threadID, "", now)
}

func (m *desktopManager) notifyIncomingAlert(alert incomingAlert, count int) (string, bool) {
	now := m.now()
	n, ok := m.buildNotificationFromAlert(alert, count, now)
	if !ok {
		return "", false
	}
	return m.dispatchNotification(n, alert.ThreadID, alert.MsgID, now)
}

func desktopNotifyIncoming(threadID model.ID, count int) (string, bool) {
	return desktopOS.notifyIncoming(threadID, count)
}

func desktopSyncUnread() bool {
	return desktopOS.syncUnreadBadge(desktopOS.now())
}

func (m *desktopManager) queueNotificationClick(notiID string) {
	if notiID == "" {
		return
	}
	select {
	case m.notifClicks <- notiID:
	default:
	}
	wakeUI()
}

// A notification can take over a prior message lookup in this window.
// Leave unrelated dialogs and pending writes intact.
func prepareNotificationJump() bool {
	if sheet == nil {
		return true
	}
	if !sheet.jumpRead || sheet.write || sheet.pending == nil {
		return false
	}
	dismissSheet()
	return true
}

// A notification carries the exact server message ID. A global/client
// alias must never redirect a click to another row of the conversation.
func (m *desktopManager) openNotificationTarget(id model.ID, mid string, raiseMain bool) bool {
	slot := slotByThreadID(id)
	if !jumpTargetAvailable(slot, id) || slot >= len(people) || !jumpAccountMatches(online) ||
		screenLock.open() || online != nil && online.closed.Load() {
		return false
	}
	// A chat may have been hidden since the notification was delivered.
	if !chatAccess(id) {
		return false
	}
	if pc := findPopoutChatByThreadID(id); pc != nil {
		if !pc.sameSession() {
			return false
		}
		pc.slot = slot
		if !pc.canDisplay() {
			return false
		}
		pc.sub.raise()
		if mid != "" {
			withChildChatContext(pc, func() {
				if prepareNotificationJump() {
					pc.jumpToExactMessage(slot, id, mid, true)
				}
			})
		}
		return true
	}
	if raiseMain {
		m.showFromTray()
	}
	if !prepareNotificationJump() {
		return true
	}
	switchMainNavTabByName("messages")
	compactShowChat = isCompactLayout(W)
	// Reselecting the same row discards its RAM-only history and anchor.
	if selected != slot || mid == "" {
		focusConversation(slot)
	}
	if selected != slot || !jumpTargetAvailable(slot, id) || !chatAccess(id) {
		return false
	}
	if mid != "" {
		jumpSearchResult(slot, id, mid)
	}
	return true
}

func (m *desktopManager) handleNotificationClick(notiID string) bool {
	m.mu.Lock()
	rec, ok := m.activeNotifs[notiID]
	if ok {
		delete(m.activeNotifs, notiID)
		if rec.tag != "" && m.tagToNotif[rec.tag] == notiID {
			delete(m.tagToNotif, rec.tag)
		}
	}
	m.mu.Unlock()
	if !ok {
		return false
	}
	if screenLock.open() {
		m.showFromTray()
		// Defer navigation strictly in memory until App Lock is unlocked.
		m.mu.Lock()
		m.pendingNotifThread = rec.threadID
		m.pendingNotifMsgID = rec.msgID
		m.mu.Unlock()
		return true
	}
	return m.openNotificationTarget(rec.threadID, rec.msgID, true)
}

func focusConversationByID(id model.ID) bool {
	if id == "" || groups == nil {
		return false
	}
	for i, r := range groups.rows {
		if r.ID == id {
			focusConversation(i)
			return true
		}
	}
	return false
}

func openConversationByID(id model.ID) bool {
	if id == "" || groups == nil {
		return false
	}
	if hiddenChat(id) && !chatAccess(id) {
		if online != nil {
			requireHiddenPIN(directoryMenu, func() {
				if chatAccess(id) {
					focusConversationByID(id)
				}
			})
		}
		return false
	}
	return focusConversationByID(id)
}

func (m *desktopManager) flushAfterUnlock() bool {
	m.mu.Lock()
	target := m.pendingNotifThread
	msgID := m.pendingNotifMsgID
	m.pendingNotifThread = ""
	m.pendingNotifMsgID = ""
	m.mu.Unlock()
	changed := false
	if target != "" {
		changed = m.openNotificationTarget(target, msgID, false)
	}
	if m.flushProtocolURIs() {
		changed = true
	}
	return changed
}

func (m *desktopManager) tick(now time.Time) bool {
	changed := drainLinkUIActions()
	m.mu.Lock()
	active := m.active
	hasQueuedURIs := len(m.pendingURIs) > 0
	hidden := m.hiddenToTray
	m.mu.Unlock()
	if !active && !hasQueuedURIs {
		return changed
	}
	if hidden && m.recoverLostTray() {
		changed = true
	}
drainActions:
	for range 16 {
		select {
		case act := <-m.actions:
			if m.triggerTrayAction(act) {
				changed = true
			}
		default:
			break drainActions
		}
	}
drainClicks:
	for range 16 {
		select {
		case id := <-m.notifClicks:
			if m.handleNotificationClick(id) {
				changed = true
			}
		default:
			break drainClicks
		}
	}
	m.mu.Lock()
	m.expireNotificationsLocked(now)
	m.mu.Unlock()
	if online != nil {
		popups := online.alerts.takePendingPopups()
		if len(popups) > 0 {
			opt := alertSettingsSnapshot()
			focused := mainWindowFocused()
			lockedNow := screenLock.open()
			for _, p := range popups {
				if (focused || isThreadFocusedInAnyWindow(p.alert.ThreadID)) && !lockedNow {
					continue
				}
				if _, ok := m.notifyIncomingAlert(p.alert, p.count); ok {
					changed = true
					if p.locked && lockedNow {
						if !opt.NoFlash {
							online.alerts.flashAt(now)
						}
						if !opt.NoSound {
							online.alerts.soundLockedAt(p.alert.ThreadID, now)
						}
					}
				}
			}
			m.observedAlertID, m.observedAlertCount = online.alerts.current, online.alerts.count
		} else if online.alerts.current != "" {
			cur, cnt := online.alerts.current, online.alerts.count
			if cur != m.observedAlertID || cnt != m.observedAlertCount {
				m.observedAlertID, m.observedAlertCount = cur, cnt
				if (!mainWindowFocused() && !isThreadFocusedInAnyWindow(model.ID(cur))) || screenLock.open() {
					if _, ok := m.notifyIncoming(cur, cnt); ok {
						changed = true
					}
				}
			}
		} else {
			m.observedAlertID, m.observedAlertCount = "", 0
		}
	} else {
		m.observedAlertID, m.observedAlertCount = "", 0
	}
	if active && m.syncUnreadBadge(now) {
		changed = true
	}
	if active && m.refreshNotificationAvatar(now) {
		changed = true
	}
	if hasQueuedURIs && !screenLock.open() && groups != nil && len(groups.rows) > 0 {
		if m.flushProtocolURIs() {
			changed = true
		}
	}
	return changed
}

// --- OS Native Notification Driver (Windows / Linux, injectable for tests) ---

type osCommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

func defaultRunCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	hideExecWindow(cmd)
	return cmd.CombinedOutput()
}

type execNotifyDriver struct {
	goos   string
	runCmd osCommandRunner
}

func desktopXMLEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(strings.ReplaceAll(s, "\x00", ""))
}

func buildWindowsToastScript(title, body, tag string) string {
	xml := fmt.Sprintf(`<toast><visual><binding template="ToastGeneric"><text>%s</text><text>%s</text></binding></visual></toast>`, desktopXMLEscape(title), desktopXMLEscape(body))
	b64 := base64.StdEncoding.EncodeToString([]byte(xml))
	safeTag := base64.StdEncoding.EncodeToString([]byte(tag))
	return fmt.Sprintf(
		"$xmlText=[System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('%s'));"+
			"$tag=[System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('%s'));"+
			"[Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime]|Out-Null;"+
			"[Windows.Data.Xml.Dom.XmlDocument,Windows.Data.Xml.Dom.XmlDocument,ContentType=WindowsRuntime]|Out-Null;"+
			"$doc=New-Object Windows.Data.Xml.Dom.XmlDocument;$doc.LoadXml($xmlText);"+
			"$toast=New-Object Windows.UI.Notifications.ToastNotification $doc;"+
			"if($tag.Length -gt 0 -and $tag.Length -le 64){$toast.Tag=$tag};"+
			"[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('%s').Show($toast)",
		b64, safeTag, windowsToastAUMID,
	)
}

func (d execNotifyDriver) Show(ctx context.Context, n osNotification) (string, error) {
	run := d.runCmd
	if run == nil {
		run = defaultRunCommand
	}
	switch d.goos {
	case "linux":
		replaceID := uint32(0)
		if v, err := strconv.ParseUint(n.ReplacesID, 10, 32); err == nil {
			replaceID = uint32(v)
		}
		out, err := run(ctx, "gdbus", "call", "--session",
			"--dest", "org.freedesktop.Notifications",
			"--object-path", "/org/freedesktop/Notifications",
			"--method", "org.freedesktop.Notifications.Notify",
			"Zalo Go", strconv.FormatUint(uint64(replaceID), 10), "zalo-go",
			n.Title, n.Body, "[]", "{}", "4000")
		if err == nil {
			if parsed := parseGDBusUint32(string(out)); parsed != "" {
				return parsed, nil
			}
			return n.ID, nil
		}
		if _, err2 := run(ctx, "notify-send", "-a", "Zalo Go", "-t", "4000", "--", n.Title, n.Body); err2 != nil {
			return "", err2
		}
		return n.ID, nil
	case "windows":
		// Production Windows notifications ALWAYS use winPopupNotifyDriver (native Win32
		// layered popup). Never invoke synchronous powershell.exe in production; only
		// allow explicit test mock runners (desktop_test.go).
		if d.runCmd == nil {
			return "", errors.New("windows notifications use native layered popup driver")
		}
		script := buildWindowsToastScript(n.Title, n.Body, n.Tag)
		if _, err := d.runCmd(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script); err != nil {
			return "", err
		}
		return n.ID, nil
	default:
		return "", fmt.Errorf("unsupported notification platform: %s", d.goos)
	}
}

func (d execNotifyDriver) Close(ctx context.Context, id string) error {
	run := d.runCmd
	if run == nil {
		run = defaultRunCommand
	}
	if d.goos == "linux" {
		if v, err := strconv.ParseUint(id, 10, 32); err == nil && v > 0 {
			_, err = run(ctx, "gdbus", "call", "--session",
				"--dest", "org.freedesktop.Notifications",
				"--object-path", "/org/freedesktop/Notifications",
				"--method", "org.freedesktop.Notifications.CloseNotification",
				strconv.FormatUint(v, 10))
			return err
		}
	}
	return nil
}

func parseGDBusUint32(out string) string {
	// gdbus returns "(uint32 42,)"
	s := strings.TrimSpace(out)
	_, rest, ok := strings.Cut(s, "uint32 ")
	if !ok {
		return ""
	}
	var digits strings.Builder
	for _, r := range rest {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		} else {
			break
		}
	}
	return digits.String()
}

// --- Autostart & Protocol Handler Registration (F-126) ---

type autostartManager struct {
	goos      string
	execPath  func() (string, error)
	configDir func() (string, error)
	dataDir   func() (string, error)
	runCmd    osCommandRunner
}

func defaultAutostartManager() autostartManager {
	return autostartManager{
		goos:     runtime.GOOS,
		execPath: os.Executable,
		configDir: func() (string, error) {
			if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
				return xdg, nil
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			return filepath.Join(home, ".config"), nil
		},
		dataDir: func() (string, error) {
			if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
				return xdg, nil
			}
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			return filepath.Join(home, ".local", "share"), nil
		},
		runCmd: defaultRunCommand,
	}
}

func validateExecPath(raw string) (string, error) {
	return validateExecPathForOS(runtime.GOOS, raw)
}

func validateExecPathForOS(goos, raw string) (string, error) {
	if raw == "" || len(raw) > 1024 {
		return "", errors.New("invalid executable path")
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return r == 0 || r == '\r' || r == '\n' || unicode.IsControl(r)
	}) >= 0 {
		return "", errors.New("control character in executable path")
	}
	if goos == "linux" {
		return path.Clean(raw), nil
	}
	if goos == runtime.GOOS {
		return filepath.Clean(raw), nil
	}
	return strings.TrimSpace(raw), nil
}

func escapeDesktopExec(path string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`", "%", "%%")
	return `"` + r.Replace(path) + `"`
}

func (a autostartManager) desktopEntryPath() (string, error) {
	if a.configDir == nil {
		return "", errors.New("missing config dir")
	}
	base, err := a.configDir()
	if err != nil || strings.TrimSpace(base) == "" {
		return "", errors.New("unavailable config dir")
	}
	return filepath.Join(base, "autostart", "zalo-go.desktop"), nil
}

func (a autostartManager) IsEnabled(ctx context.Context) (bool, error) {
	switch a.goos {
	case "linux":
		p, err := a.desktopEntryPath()
		if err != nil {
			return false, err
		}
		raw, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		text := string(raw)
		if strings.Contains(text, "Hidden=true") || strings.Contains(text, "X-GNOME-Autostart-enabled=false") {
			return false, nil
		}
		return strings.Contains(text, "[Desktop Entry]") && strings.Contains(text, "Exec="), nil
	case "windows":
		run := a.runCmd
		if run == nil {
			return false, errors.New("missing command runner")
		}
		out, err := run(ctx, "reg.exe", "query", windowsRunRegPath, "/v", windowsRunRegValue)
		if err != nil {
			if isRegNotFound(out, err) {
				return false, nil
			}
			return false, err
		}
		return strings.Contains(string(out), windowsRunRegValue), nil
	default:
		return false, fmt.Errorf("unsupported autostart platform: %s", a.goos)
	}
}

func (a autostartManager) SetEnabled(ctx context.Context, enable bool) error {
	switch a.goos {
	case "linux":
		p, err := a.desktopEntryPath()
		if err != nil {
			return err
		}
		if !enable {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			return nil
		}
		exe, err := a.execPath()
		if err != nil {
			return err
		}
		exe, err = validateExecPathForOS(a.goos, exe)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return err
		}
		content := strings.Join([]string{
			"[Desktop Entry]",
			"Type=Application",
			"Name=Zalo Go",
			"Comment=Khởi động Zalo khi mở máy",
			"Exec=" + escapeDesktopExec(exe),
			"Icon=zalo-go",
			"Terminal=false",
			"StartupNotify=false",
			"X-GNOME-Autostart-enabled=true",
			"",
		}, "\n")
		return desktopWriteFileAtomic(p, []byte(content), 0600)
	case "windows":
		run := a.runCmd
		if run == nil {
			return errors.New("missing command runner")
		}
		if !enable {
			out, err := run(ctx, "reg.exe", "delete", windowsRunRegPath, "/v", windowsRunRegValue, "/f")
			if err != nil && !isRegNotFound(out, err) {
				return err
			}
			return nil
		}
		exe, err := a.execPath()
		if err != nil {
			return err
		}
		exe, err = validateExecPathForOS(a.goos, exe)
		if err != nil {
			return err
		}
		if strings.Contains(exe, `"`) {
			return errors.New("unsupported quote in executable path")
		}
		_, err = run(ctx, "reg.exe", "add", windowsRunRegPath, "/v", windowsRunRegValue, "/t", "REG_SZ", "/d", `"`+exe+`"`, "/f")
		return err
	default:
		return fmt.Errorf("unsupported autostart platform: %s", a.goos)
	}
}

func (a autostartManager) RegisterProtocolHandler(ctx context.Context) error {
	exe, err := a.execPath()
	if err != nil {
		return err
	}
	exe, err = validateExecPathForOS(a.goos, exe)
	if err != nil {
		return err
	}
	switch a.goos {
	case "windows":
		run := a.runCmd
		if run == nil {
			return errors.New("missing command runner")
		}
		if strings.Contains(exe, `"`) {
			return errors.New("unsupported quote in executable path")
		}
		if _, err := run(ctx, "reg.exe", "add", windowsProtoRegPath, "/ve", "/t", "REG_SZ", "/d", "URL:Zalo Protocol", "/f"); err != nil {
			return err
		}
		if _, err := run(ctx, "reg.exe", "add", windowsProtoRegPath, "/v", "URL Protocol", "/t", "REG_SZ", "/d", "", "/f"); err != nil {
			return err
		}
		cmdVal := fmt.Sprintf(`"%s" -- "%%1"`, exe)
		_, err = run(ctx, "reg.exe", "add", windowsProtoRegPath+`\shell\open\command`, "/ve", "/t", "REG_SZ", "/d", cmdVal, "/f")
		return err
	case "linux":
		if a.dataDir == nil {
			return errors.New("missing data dir")
		}
		base, err := a.dataDir()
		if err != nil || strings.TrimSpace(base) == "" {
			return errors.New("unavailable data dir")
		}
		appsDir := filepath.Join(base, "applications")
		if err := os.MkdirAll(appsDir, 0700); err != nil {
			return err
		}
		desktopFile := filepath.Join(appsDir, "zalo-go-url.desktop")
		content := strings.Join([]string{
			"[Desktop Entry]",
			"Type=Application",
			"Name=Zalo Go",
			"Exec=" + escapeDesktopExec(exe) + " -- %u",
			"NoDisplay=true",
			"Terminal=false",
			"MimeType=x-scheme-handler/zalo;",
			"",
		}, "\n")
		if err := desktopWriteFileAtomic(desktopFile, []byte(content), 0600); err != nil {
			return err
		}
		if a.runCmd != nil {
			_, _ = a.runCmd(ctx, "xdg-mime", "default", "zalo-go-url.desktop", "x-scheme-handler/zalo")
		}
		return nil
	default:
		return fmt.Errorf("unsupported protocol registration platform: %s", a.goos)
	}
}

func isRegNotFound(out []byte, err error) bool {
	s := strings.ToLower(string(out) + " " + err.Error())
	return strings.Contains(s, "unable to find") || strings.Contains(s, "cannot find") || strings.Contains(s, "not found")
}

func desktopWriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".zalo-go-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// --- zalo:// Protocol Links (F-126, mirror of app/src/main/index.ts:110-146) ---

type zaloLink struct {
	Raw        string
	Kind       string // "conversation", "group_invite", "phone", "username", "alias", "creategroup", "zalo_uri"
	Term       string // "phone", "username", "id"
	Value      string
	IsGroup    bool
	IsOA       bool
	HTTPSURL   string
	InviteCode string
}

func extractProtocolURI(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" && i+1 < len(args) {
			if strings.HasPrefix(strings.ToLower(args[i+1]), "zalo://") {
				return args[i+1]
			}
			break
		}
		if strings.HasPrefix(strings.ToLower(args[i]), "zalo://") {
			return args[i]
		}
	}
	return ""
}

func parseZaloURI(raw string) (zaloLink, error) {
	if raw == "" || len(raw) > 2048 {
		return zaloLink{}, errors.New("invalid zalo URI length")
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		return zaloLink{}, errors.New("invalid characters in zalo URI")
	}
	if isDangerousURL(raw) {
		return zaloLink{}, errors.New("unsafe zalo URI")
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "zalo") || u.User != nil || u.Opaque != "" {
		return zaloLink{}, errors.New("invalid zalo URI")
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "conversation":
		q := u.Query()
		for _, term := range []string{"id", "phone", "username"} {
			val := strings.TrimSpace(q.Get(term))
			if val == "" {
				continue
			}
			switch term {
			case "phone":
				var digits strings.Builder
				for _, r := range val {
					if r >= '0' && r <= '9' {
						digits.WriteRune(r)
					}
				}
				d := digits.String()
				if len(d) < 6 || len(d) > 15 {
					return zaloLink{}, errors.New("invalid phone in zalo URI")
				}
				return zaloLink{Raw: raw, Kind: "conversation", Term: "phone", Value: d}, nil
			case "username":
				user := strings.TrimPrefix(val, "@")
				if len(user) == 0 || len(user) > 64 || strings.ContainsAny(user, "/\\?#&") {
					return zaloLink{}, errors.New("invalid username in zalo URI")
				}
				return zaloLink{Raw: raw, Kind: "conversation", Term: "username", Value: user}, nil
			case "id":
				isGroup := strings.HasPrefix(val, "g")
				isOA := strings.HasPrefix(val, "o") || strings.HasPrefix(val, "O")
				clean := val
				switch {
				case isGroup:
					clean = strings.TrimPrefix(val, "g")
				case isOA:
					clean = val[1:]
				default:
					clean = strings.TrimPrefix(val, "u")
				}
				if len(clean) == 0 || len(clean) > 32 || strings.Trim(clean, "0123456789") != "" {
					return zaloLink{}, errors.New("invalid conversation ID in zalo URI")
				}
				norm := clean
				if isOA {
					norm = "o" + clean
				} else if !isGroup {
					norm = "u" + clean
				}
				return zaloLink{Raw: raw, Kind: "conversation", Term: "id", Value: norm, IsGroup: isGroup, IsOA: isOA}, nil
			}
		}
		return zaloLink{}, errors.New("missing conversation target in zalo URI")
	case "phone":
		trimmed := strings.Trim(u.Path, "/")
		if trimmed == "" || strings.Contains(trimmed, "/") {
			return zaloLink{}, errors.New("invalid phone path in zalo URI")
		}
		var digits strings.Builder
		for _, r := range trimmed {
			if r >= '0' && r <= '9' {
				digits.WriteRune(r)
			} else if r != '+' {
				return zaloLink{}, errors.New("invalid phone characters in zalo URI")
			}
		}
		d := digits.String()
		if len(d) < 6 || len(d) > 15 {
			return zaloLink{}, errors.New("invalid phone length in zalo URI")
		}
		return zaloLink{Raw: raw, Kind: "phone", Term: "phone", Value: d}, nil
	case "username":
		user := strings.TrimPrefix(strings.Trim(u.Path, "/"), "@")
		if user == "" || len(user) > 64 || strings.ContainsAny(user, "/\\?#&") {
			return zaloLink{}, errors.New("invalid username in zalo URI")
		}
		return zaloLink{Raw: raw, Kind: "username", Term: "username", Value: user}, nil
	case "zalo.me", "www.zalo.me", "chat.zalo.me", "zaloapp.com", "www.zaloapp.com", "chat.zaloapp.com":
		httpsURL := "https://" + host + u.EscapedPath()
		if u.RawQuery != "" {
			httpsURL += "?" + u.RawQuery
		}
		if u.Path == "" || u.Path == "/" {
			return zaloLink{}, errors.New("missing path in zalo domain URI")
		}
		if strings.HasPrefix(strings.ToLower(u.Path), "/g/") {
			canonical, code, ok := parseZaloGroupInviteLink(raw)
			if !ok {
				return zaloLink{}, errors.New("invalid group invite code in zalo URI")
			}
			return zaloLink{
				Raw:        raw,
				Kind:       "group_invite",
				HTTPSURL:   canonical,
				InviteCode: code,
			}, nil
		}
		trimmed := strings.Trim(u.Path, "/")
		trimmedLower := strings.ToLower(trimmed)
		if strings.HasPrefix(trimmedLower, "phone/") {
			sub := strings.Trim(trimmed[len("phone/"):], "/")
			if sub == "" || strings.Contains(sub, "/") {
				return zaloLink{}, errors.New("invalid phone path in zalo domain URI")
			}
			clean := strings.TrimPrefix(sub, "+")
			if len(clean) < 6 || len(clean) > 15 || strings.Trim(clean, "0123456789") != "" {
				return zaloLink{}, errors.New("invalid phone in zalo domain URI")
			}
			return zaloLink{Raw: raw, Kind: "phone", Term: "phone", Value: clean, HTTPSURL: httpsURL}, nil
		}
		if strings.HasPrefix(trimmedLower, "alias/") {
			alias := strings.Trim(trimmed[len("alias/"):], "/")
			if alias == "" || strings.Contains(alias, "/") || len(alias) > 128 {
				return zaloLink{}, errors.New("invalid alias in zalo domain URI")
			}
			return zaloLink{Raw: raw, Kind: "alias", Value: alias, HTTPSURL: httpsURL}, nil
		}
		if trimmedLower == "creategroup" {
			return zaloLink{Raw: raw, Kind: "creategroup", HTTPSURL: httpsURL}, nil
		}
		if !strings.Contains(trimmed, "/") && (host == "zalo.me" || host == "www.zalo.me" || host == "zaloapp.com" || host == "www.zaloapp.com") {
			clean := strings.TrimPrefix(trimmed, "+")
			if len(clean) >= 8 && len(clean) <= 15 && strings.Trim(clean, "0123456789") == "" {
				return zaloLink{Raw: raw, Kind: "phone", Term: "phone", Value: clean, HTTPSURL: httpsURL}, nil
			}
		}
		return zaloLink{Raw: raw, Kind: "zalo_uri", HTTPSURL: httpsURL}, nil
	default:
		return zaloLink{}, fmt.Errorf("unsupported zalo URI host: %s", host)
	}
}

func (m *desktopManager) enqueueProtocolURI(raw string) error {
	if _, err := parseZaloURI(raw); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.Contains(m.pendingURIs, raw) {
		return nil
	}
	if len(m.pendingURIs) >= maxProtocolQueue {
		m.pendingURIs = m.pendingURIs[1:]
	}
	m.pendingURIs = append(m.pendingURIs, raw)
	return nil
}

func (m *desktopManager) dispatchProtocolLink(link zaloLink) bool {
	m.mu.Lock()
	hook := m.onProtocolDispatch
	m.mu.Unlock()
	if hook != nil {
		return hook(link)
	}
	return routeParsedZaloLink(link)
}

func (m *desktopManager) flushProtocolURIs() bool {
	if screenLock.open() {
		return false
	}
	m.mu.Lock()
	if len(m.pendingURIs) == 0 {
		m.mu.Unlock()
		return false
	}
	batch := slices.Clone(m.pendingURIs)
	m.pendingURIs = nil
	m.mu.Unlock()

	dispatched := false
	for _, raw := range batch {
		link, err := parseZaloURI(raw)
		if err != nil {
			continue
		}
		m.showFromTray()
		if m.dispatchProtocolLink(link) {
			dispatched = true
		}
	}
	return dispatched
}

// --- Account Settings & Recent Searches (F-128, CORE-0495..CORE-0502) ---

type accountSettingsSnapshot struct {
	Raw     map[string]json.RawMessage `json:"raw"`
	Version int64                      `json:"version,omitempty"`
}

type accountSettingsStore struct {
	mu       sync.Mutex
	loaded   bool
	err      error
	snapshot accountSettingsSnapshot
}

func (s *accountSettingsStore) loadCache(a *archive) error {
	if a == nil {
		return nil
	}
	var snap accountSettingsSnapshot
	if err := a.readSetting(accountSettingsKey, &snap); err != nil {
		return err
	}
	if snap.Raw != nil {
		s.mu.Lock()
		s.snapshot = snap
		s.loaded = true
		s.mu.Unlock()
	}
	return nil
}

func (s *accountSettingsStore) refresh(ctx context.Context, c *zalo.Client, a *archive) error {
	if c == nil {
		return errors.New("setting client unavailable")
	}
	raw, err := c.Setting.GetMe(ctx)
	if err != nil {
		// Preserve previously loaded snapshot on error.
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		return err
	}
	obj, err := desktopParseJSONObject(raw)
	if err != nil {
		s.mu.Lock()
		s.err = err
		s.mu.Unlock()
		return err
	}
	next := accountSettingsSnapshot{Raw: obj}
	if v, ok := desktopJSONInt64(obj["version"]); ok {
		next.Version = v
	}
	if a != nil {
		if err := a.writeSetting(accountSettingsKey, next); err != nil {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Lock()
	s.snapshot = next
	s.loaded = true
	s.err = nil
	s.mu.Unlock()
	return nil
}

func (s *accountSettingsStore) update(ctx context.Context, c *zalo.Client, a *archive, key string, value any) error {
	if c == nil {
		return errors.New("setting client unavailable")
	}
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 128 {
		return errors.New("invalid setting key")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := c.Setting.Update(ctx, key, value); err != nil {
		return err
	}
	// Commit only after server ACK, preserving all unknown keys verbatim.
	s.mu.Lock()
	next := accountSettingsSnapshot{
		Raw:     maps.Clone(s.snapshot.Raw),
		Version: s.snapshot.Version,
	}
	s.mu.Unlock()
	if next.Raw == nil {
		next.Raw = map[string]json.RawMessage{}
	}
	next.Raw[key] = encoded
	if a != nil {
		if err := a.writeSetting(accountSettingsKey, next); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.snapshot = next
	s.loaded = true
	s.err = nil
	s.mu.Unlock()
	return nil
}

func (s *accountSettingsStore) getSnapshot() accountSettingsSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return accountSettingsSnapshot{
		Raw:     maps.Clone(s.snapshot.Raw),
		Version: s.snapshot.Version,
	}
}

type desktopRecentSearchSnapshot = searchRecentSnapshot
type desktopRecentSearchStore = recentSearchStore

type serviceMetaSnapshot struct {
	Seasonal map[string]json.RawMessage `json:"seasonal,omitempty"`
	Banner   map[string]json.RawMessage `json:"banner,omitempty"`
}

type serviceMetaStore struct {
	mu       sync.Mutex
	loaded   bool
	err      error
	snapshot serviceMetaSnapshot
}

func (s *serviceMetaStore) refresh(ctx context.Context, c *zalo.Client, a *archive) error {
	if c == nil {
		return errors.New("setting client unavailable")
	}
	s.mu.Lock()
	next := serviceMetaSnapshot{
		Seasonal: maps.Clone(s.snapshot.Seasonal),
		Banner:   maps.Clone(s.snapshot.Banner),
	}
	s.mu.Unlock()
	var firstErr error
	if raw, err := c.Setting.GetSeasonalSetting(ctx); err != nil {
		firstErr = err
	} else if obj, err := desktopParseJSONObject(raw); err != nil {
		firstErr = err
	} else {
		next.Seasonal = obj
	}
	if raw, err := c.Setting.GetBannerInfo(ctx); err != nil {
		if firstErr == nil {
			firstErr = err
		}
	} else if obj, err := desktopParseJSONObject(raw); err != nil {
		if firstErr == nil {
			firstErr = err
		}
	} else {
		next.Banner = obj
	}
	if firstErr != nil {
		s.mu.Lock()
		s.err = firstErr
		s.mu.Unlock()
		return firstErr
	}
	if a != nil {
		if err := a.writeSetting(serviceMetaStoreKey, next); err != nil {
			s.mu.Lock()
			s.err = err
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Lock()
	s.snapshot = next
	s.loaded = true
	s.err = nil
	s.mu.Unlock()
	return nil
}

func (s *serviceMetaStore) counts() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.snapshot.Seasonal), len(s.snapshot.Banner)
}

func submitAppRating(ctx context.Context, c *zalo.Client, questionID, rating int, comment string) error {
	if c == nil {
		return errors.New("setting client unavailable")
	}
	if rating < 1 || rating > 5 {
		return errors.New("rating must be between 1 and 5")
	}
	comment = strings.TrimSpace(comment)
	if len([]rune(comment)) > 1000 {
		return errors.New("rating comment too long")
	}
	_, err := c.Setting.Rating(ctx, map[string]any{
		"question_id": questionID,
		"rating":      rating,
		"comment":     comment,
	})
	return err
}

func updateAccountLanguage(ctx context.Context, c *zalo.Client, lang string) error {
	if c == nil {
		return errors.New("profile client unavailable")
	}
	lang = strings.ToUpper(strings.TrimSpace(lang))
	if lang != "VI" && lang != "EN" {
		return errors.New("unsupported language code")
	}
	return c.Profile.UpdateLanguage(ctx, lang)
}

func submitAppFeedback(ctx context.Context, c *zalo.Client, description string) error {
	if c == nil {
		return errors.New("setting client unavailable")
	}
	description = strings.TrimSpace(description)
	if description == "" || len([]rune(description)) > 2000 {
		return errors.New("invalid feedback description")
	}
	_, err := c.Setting.SendFeedback(ctx, map[string]any{"description": description})
	return err
}

func desktopParseJSONObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	data := decodeObject(raw)
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return nil, errors.New("expected JSON object response")
	}
	return obj, nil
}

func desktopJSONInt64(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return v, err == nil
	}
	return 0, false
}

// --- Sync Banner & OS Settings Sheets ---

func activateSyncV2Banner() {
	switch currentSyncV2Banner().kind {
	case "preload":
		if online != nil {
			online.showReloadSheet()
		}
	case "transfer":
		phoneTransferMenu()
	case "background":
		backgroundPanel()
	default:
		syncMenu()
	}
}

func osIntegrationSettings() {
	d := newSheet("Tích hợp hệ thống", nil)
	desktopOS.mu.Lock()
	p := desktopOS.prefs
	desktopOS.mu.Unlock()
	checkIcon := func(on bool) string {
		if on {
			return "ic_checkbox_circle_selected"
		}
		return "ic_checkbox_circle_normal"
	}
	var a *archive
	if online != nil {
		a = online.archive
	}
	d.add(checkIcon(p.CloseToTray), "Đóng cửa sổ xuống khay hệ thống", "Nhấn X để ẩn xuống khay thay vì thoát ứng dụng", func() {
		p.CloseToTray = !p.CloseToTray
		if err := desktopOS.savePrefs(a, p); err != nil {
			d.status = "Không lưu được cài đặt hệ thống"
			return
		}
		osIntegrationSettings()
	})
	d.add(checkIcon(p.NativeNotifications), "Thông báo hệ điều hành", "Ẩn nội dung khi khóa màn hình hoặc hội thoại ẩn", func() {
		p.NativeNotifications = !p.NativeNotifications
		if err := desktopOS.savePrefs(a, p); err != nil {
			d.status = "Không lưu được cài đặt hệ thống"
			return
		}
		osIntegrationSettings()
	})
	autoOn, autoErr := desktopOS.autostart.IsEnabled(context.Background())
	autoDetail := "Khởi động Zalo khi mở máy"
	if autoErr != nil {
		autoDetail = "Chưa kiểm tra được trạng thái trên máy này"
	}
	d.add(checkIcon(autoOn), "Khởi động Zalo khi mở máy", autoDetail, func() {
		next := !autoOn
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := desktopOS.autostart.SetEnabled(ctx, next); err != nil {
			d.status = "Không thay đổi được cài đặt tự khởi động"
			return
		}
		p.AutoStart = next
		_ = desktopOS.savePrefs(a, p)
		osIntegrationSettings()
	})
	d.add("icon-outline-link", "Đăng ký liên kết giao thức zalo://", "Cho phép mở hội thoại và nhóm từ trình duyệt", func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := desktopOS.autostart.RegisterProtocolHandler(ctx); err != nil {
			d.status = "Không đăng ký được giao thức zalo://"
			return
		}
		notice("Đã đăng ký liên kết zalo://")
	})
	d.add("icon-outline-link", "Mở liên kết zalo://", "zalo://conversation?id=… hoặc zalo://zalo.me/g/…", func() {
		form("Mở liên kết zalo://", "zalo://conversation?phone=…", "", "Mở", osIntegrationSettings, func(raw string) {
			link, err := parseZaloURI(strings.TrimSpace(raw))
			if err != nil {
				sheet.status = "Liên kết zalo:// không hợp lệ"
				return
			}
			dismissSheet()
			desktopOS.dispatchProtocolLink(link)
		})
	})
	if live && remember && online != nil && online.archive != nil {
		d.add("icon-lock-24", "Khóa màn hình Zalo", "Ctrl+L · Mã khóa 6 chữ số trên máy này", lockSettings)
	}
}
