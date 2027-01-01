package desktop

import (
	"encoding/binary"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"zalo-go/internal/inbox"
)

// SDL2 window flag constants.
const (
	sdlWindowFlagHidden     uint32 = 0x0008
	sdlWindowFlagBorderless uint32 = 0x0010
	sdlWindowFlagResizable  uint32 = 0x0020
	sdlWindowFlagMinimized  uint32 = 0x0040
	sdlWindowFlagMaximized  uint32 = 0x0080
	sdlWindowFlagInputFocus uint32 = 0x0200
	sdlWindowFlagAllowHiDPI uint32 = 0x2000
)

// SDL2 SDL_WindowEventID constants (SDL_video.h).
const (
	sdlWindowEventShown          uint8 = 1
	sdlWindowEventHidden         uint8 = 2
	sdlWindowEventExposed        uint8 = 3
	sdlWindowEventMoved          uint8 = 4
	sdlWindowEventResized        uint8 = 5
	sdlWindowEventSizeChanged    uint8 = 6
	sdlWindowEventMinimized      uint8 = 7
	sdlWindowEventMaximized      uint8 = 8
	sdlWindowEventRestored       uint8 = 9
	sdlWindowEventEnter          uint8 = 10
	sdlWindowEventLeave          uint8 = 11
	sdlWindowEventFocusGained    uint8 = 12
	sdlWindowEventFocusLost      uint8 = 13
	sdlWindowEventClose          uint8 = 14
	sdlWindowEventTakeFocus      uint8 = 15
	sdlWindowEventHitTest        uint8 = 16
	sdlWindowEventICCProfChanged uint8 = 17
	sdlWindowEventDisplayChanged uint8 = 18
)

// SDL2 SDL_HitTestResult constants (SDL_video.h).
const (
	sdlHitTestNormal            uint32 = 0
	sdlHitTestDraggable         uint32 = 1
	sdlHitTestResizeTopLeft     uint32 = 2
	sdlHitTestResizeTop         uint32 = 3
	sdlHitTestResizeTopRight    uint32 = 4
	sdlHitTestResizeRight       uint32 = 5
	sdlHitTestResizeBottomRight uint32 = 6
	sdlHitTestResizeBottom      uint32 = 7
	sdlHitTestResizeBottomLeft  uint32 = 8
	sdlHitTestResizeLeft        uint32 = 9
)

// sdlPoint mirrors C struct SDL_Point { int x; int y; }.
type sdlPoint struct {
	X, Y int32
}

const (
	idleSafetyCapMS       int32 = 60_000
	loginSafetyCapMS      int32 = 30_000
	activeAnimWaitMS      int32 = 20
	pendingAsyncWaitMS    int32 = 50
	windowBoundsKey             = "window-bounds/v1"
	windowBoundsSaveDelay       = 500 * time.Millisecond

	mainWinDefaultW = 1000
	mainWinDefaultH = 720
	mainWinMinW     = 550
	mainWinMinH     = 680
	mainWinMaxW     = 10000
	mainWinMaxH     = 10000

	loginWinW    = 420
	loginWinH    = 644
	loginWinMinW = 420
	loginWinMinH = 620
)

// Window state tracked from SDL_WINDOWEVENT to avoid per-wake FFI polling.
var (
	windowMaximized     bool
	windowInLoginMode   bool
	nativeHitTestActive bool
	sdlWindowLive       bool
)

// Coalesced event-driven UI wakeup state.
var (
	wakeQueued    atomic.Bool
	wakeEventType atomic.Uint32
)

// wakeUI nudges the SDL main event loop immediately from any goroutine without
// flooding the SDL event queue. Safe no-op in headless/test mode when SDL is
// not initialized.
func wakeUI() {
	evType := wakeEventType.Load()
	if evType == 0 {
		return
	}
	if !wakeQueued.CompareAndSwap(false, true) {
		return
	}
	push := api.PushEvent
	if push == nil {
		wakeQueued.Store(false)
		return
	}
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[:], evType)
	if push(&ev) < 0 {
		wakeQueued.Store(false)
	}
}

func clearWakeUI() {
	wakeQueued.Store(false)
}

func isWakeEvent(evType uint32) bool {
	t := wakeEventType.Load()
	return t != 0 && evType == t
}

func registerWakeEvent() {
	if api.RegisterEvents == nil {
		wakeEventType.Store(0)
		wakeQueued.Store(false)
		return
	}
	evType := api.RegisterEvents(1)
	if evType == 0 || evType == ^uint32(0) {
		wakeEventType.Store(0)
		wakeQueued.Store(false)
		return
	}
	wakeQueued.Store(false)
	wakeEventType.Store(evType)
}

func unregisterWakeEvent() {
	wakeEventType.Store(0)
	wakeQueued.Store(false)
}

// waitTimeoutMS converts a deadline to a ceiling-rounded millisecond wait for
// SDL_WaitEventTimeout. Sub-millisecond positive remainders round UP to 1ms so
// early wakes never truncate to 0 and spin. Returns 0 when deadline <= now.
func waitTimeoutMS(now, deadline time.Time, maxMS int32) int32 {
	if maxMS <= 0 {
		maxMS = idleSafetyCapMS
	}
	if deadline.IsZero() {
		return maxMS
	}
	rem := deadline.Sub(now)
	if rem <= 0 {
		return 0
	}
	ms := (rem + time.Millisecond - 1) / time.Millisecond
	if ms > time.Duration(maxMS) {
		return maxMS
	}
	if ms < 1 {
		return 1
	}
	return int32(ms)
}

// mainLoopWait defends against a deadline that remains overdue after its
// owner ran (e.g. a deferred image scan). SDL wakes immediately for input,
// worker completion and window events, including during the bounded backoff.
type mainLoopWait struct{ overdue int32 }

func (w *mainLoopWait) timeout(now, deadline time.Time) int32 {
	wait := waitTimeoutMS(now, deadline, idleSafetyCapMS)
	if wait > 0 {
		w.overdue = 0
		return wait
	}
	w.overdue = min(max(1, w.overdue*2), activeAnimWaitMS)
	return w.overdue
}

func earlierDeadline(cur, cand time.Time) time.Time {
	if cand.IsZero() {
		return cur
	}
	if cur.IsZero() || cand.Before(cur) {
		return cand
	}
	return cur
}

func clipPlayerActive(p *clipPlayer) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	finished := p.finished
	closed := p.closed
	track := p.track
	p.mu.Unlock()
	if finished || closed {
		return false
	}
	if track != nil && track.paused.Load() {
		return false
	}
	return true
}

func sheetNeedsAnimationTick(s *deskSheet) bool {
	if s == nil {
		return false
	}
	if s.animation != nil && !s.animation.paused && !s.animation.ended {
		return true
	}
	if s.player != nil && clipPlayerActive(s.player) {
		return true
	}
	if activeCall != nil && activeCall.screen == s {
		return true
	}
	if s.recording != nil {
		return true
	}
	return false
}

func (n *network) hasPendingActivity() bool {
	if n == nil {
		return false
	}
	a := &n.sharing
	return a.sending != nil || len(a.pending) > 0 || len(a.delivered) > 0 || len(a.incoming) > 0
}

// hasDrainableActivity reports whether outbound_activity.drainActivity can
// actually make forward progress on the next tick. It excludes queued Seen
// receipts while the window is unfocused/minimized/hidden/occluded or while
// queued for non-selected / off-screen messages so idle loops never spin.
func (n *network) hasDrainableActivity() bool {
	if n == nil || groups == nil || connectionDown.Load() || n.c == nil || n.wg == nil || n.ctx == nil {
		return false
	}
	a := &n.sharing
	if a.incoming == nil || a.sending != nil || !a.enabled.Load() {
		return false
	}
	opt := personal().Sharing
	if opt.Delivered && (len(a.delivered) > 0 || len(a.incoming) > 0) {
		return true
	}
	if opt.Seen && (len(a.pending) > 0 || len(a.incoming) > 0) {
		view, ok := n.focusedSeenView()
		if !ok {
			return false
		}
		if len(a.incoming) > 0 {
			return true
		}
		for _, h := range view.hits {
			if _, v, ok := view.visibleSeen(a, h); ok && v.confirmedMS == 0 {
				return true
			}
		}
		for k, v := range a.pending {
			if k.thread == view.row.ID && v.opened && v.confirmedMS == 0 {
				return true
			}
		}
	}
	return false
}

func (n *network) saverStateChanged() bool {
	if n == nil || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	id := groups.rows[selected].ID
	if n.restore != "" {
		id = n.restore
	}
	s := &n.saver
	if id != s.thread || (theme == night) != s.dark || selectedAudio() != s.audio {
		return true
	}
	if n.drafts[groups.rows[selected].ID] != draft {
		return true
	}
	return false
}

func hasPendingTransientWork() bool {
	if viewer != nil && (viewer.pending != nil || viewer.dlPending != nil) {
		return true
	}
	if sheet != nil && (sheet.pending != nil || sheet.progress != nil) {
		return true
	}
	if social != nil && (social.done != nil || social.profiles != nil) {
		return true
	}
	if online != nil {
		if online.directory.loading != nil || online.directory.pending != nil {
			return true
		}
		if online.lookupReply != nil || online.search != nil || online.folders != nil || online.markResults != nil || online.muteResults != nil {
			return true
		}
		if online.saver.pending != nil || online.labels.ready != nil || online.senders.ready != nil || online.senders.renewReady != nil || online.senders.friendReady != nil {
			return true
		}
		if online.background.stop != nil {
			return true
		}
	}
	return false
}

func earliestVisibleMessageExpiryMS() int64 {
	if groups == nil {
		return 0
	}
	var earliest int64
	scan := func(list []inbox.Message) {
		for i := range list {
			m := &list[i]
			if m.Expires > 0 && !m.Recalled {
				if earliest == 0 || m.Expires < earliest {
					earliest = m.Expires
				}
			}
		}
	}
	scan(groups.page)
	scan(groups.history)
	scan(groups.board)
	return earliest
}

// nextDeadline computes the earliest real UI/runtime deadline from now so the
// main SDL event loop sleeps deeply instead of polling at 10 Hz.
func nextDeadline(now time.Time) time.Time {
	var dl time.Time
	dl = earlierDeadline(dl, inChatSearchDeadline())
	if viewer != nil {
		dl = earlierDeadline(dl, viewer.processing.due)
	}
	if viewer != nil && viewer.loadingPhoto() && !viewer.loadStarted.IsZero() {
		if due := viewer.loadStarted.Add(viewerLoadingDelay); due.After(now) {
			dl = earlierDeadline(dl, due)
		}
		if viewer.waitPreview != "" {
			dl = earlierDeadline(dl, viewer.loadStarted.Add(viewerLoadTimeout))
		}
	}
	if stickerSuggestions.pending {
		dl = earlierDeadline(dl, stickerSuggestions.due)
	}
	dl = earlierDeadline(dl, stickerSuggestions.motionDeadline())
	if previews != nil {
		dl = earlierDeadline(dl, previews.imagePrefetchDeadline(now))
		if groups != nil {
			dl = earlierDeadline(dl, previews.previewRetryAt)
		}
	}

	if !windowBoundsSaveDue.IsZero() && windowBoundsPending {
		dl = earlierDeadline(dl, windowBoundsSaveDue)
	}

	if screenLock.mode == "unlock" {
		if rem := screenLock.cooldownRemaining(now); rem > 0 {
			tickAt := screenLock.retry.Add(-time.Duration(rem-1) * time.Second)
			if !tickAt.After(now) {
				tickAt = now.Add(time.Second)
			}
			dl = earlierDeadline(dl, tickAt)
		}
	} else if screenLock.enabled() && screenLock.prefs.Minutes > 0 && activeCall == nil && (sheet == nil || sheet.recording == nil) {
		if !screenLock.lastInput.IsZero() {
			dl = earlierDeadline(dl, screenLock.lastInput.Add(time.Duration(screenLock.prefs.Minutes)*time.Minute))
		}
	}

	if groups != nil && groups.highlightID != "" && !groups.highlightUntil.IsZero() {
		dl = earlierDeadline(dl, groups.highlightUntil)
	}
	if toast != "" && !toastUntil.IsZero() {
		dl = earlierDeadline(dl, toastUntil)
	}
	if crop == nil && groups != nil && groups.personal != nil && groups.personal.next > 0 &&
		modalTitle == "" && sheet == nil && social == nil && len(menuItems) == 0 && gallery < 0 && expandedPhoto == "" {
		dl = earlierDeadline(dl, time.Unix(groups.personal.next, 0))
	}
	if local != nil && !nextSampleCheck.IsZero() {
		dl = earlierDeadline(dl, nextSampleCheck)
	}

	if online != nil && groups != nil && local == nil {
		if now.Before(online.reloadBannerUntil) {
			dl = earlierDeadline(dl, online.reloadBannerUntil)
		}
		if !online.due.IsZero() && selected >= 0 && selected < len(groups.rows) {
			dl = earlierDeadline(dl, online.due)
		}
		if online.alerts.incoming != nil && len(groups.rows) > 0 && online.alerts.current != "" && !online.alerts.until.IsZero() {
			dl = earlierDeadline(dl, online.alerts.until)
		}
		if td := online.nextTypingExpiry(); !td.IsZero() {
			dl = earlierDeadline(dl, td)
		}
		if !online.hidden.unlockedUntil.IsZero() {
			dl = earlierDeadline(dl, online.hidden.unlockedUntil)
		}
		if !online.hidden.next.IsZero() && online.hidden.pending == nil && !connectionDown.Load() && online.c != nil && online.wg != nil {
			dl = earlierDeadline(dl, online.hidden.next)
		}
		if !online.sharing.keepAliveNext.IsZero() && online.sharing.keepAliveDone == nil && !connectionDown.Load() && online.c != nil && online.wg != nil && online.ctx != nil && !online.closed.Load() && !screenLock.open() && online.sharing.presenceState != presenceDeactive {
			dl = earlierDeadline(dl, online.sharing.keepAliveNext)
		}
		if pdl := online.nextPresenceDeadline(now); !pdl.IsZero() {
			dl = earlierDeadline(dl, pdl)
		}
		if online.muteDue > 0 {
			dl = earlierDeadline(dl, time.Unix(online.muteDue, 0))
		}
		if online.c != nil && online.ctx != nil && online.wg != nil {
			// Reload progress and completion wake SDL explicitly. The only
			// timed work here is starting one deferred follow-up request.
			if online.preloadAgain && !online.preloading && groups != nil && groups.store != nil {
				dl = earlierDeadline(dl, online.lastPreload.Add(3*time.Second))
			}
			dl = earlierDeadline(dl, online.unreadRetryDeadline())
			dl = earlierDeadline(dl, online.pinListDeadline())
			if len(online.senders.want) > 0 && !online.senders.due.IsZero() && online.senders.ready == nil {
				dl = earlierDeadline(dl, online.senders.due)
			}
			if len(online.senders.renewWant) > 0 && !online.senders.renewDue.IsZero() && online.senders.renewReady == nil {
				dl = earlierDeadline(dl, online.senders.renewDue)
			}
		}
		if online.archive != nil && online.wg != nil && !online.saver.blocked && online.saver.pending == nil && !exitRequested && selected >= 0 && selected < len(groups.rows) {
			saverNeedsFlush := online.saver.dirty || online.saverStateChanged()
			if saverNeedsFlush {
				if online.saver.next.IsZero() {
					dl = earlierDeadline(dl, now.Add(1200*time.Millisecond))
				} else {
					dl = earlierDeadline(dl, online.saver.next)
				}
			}
		}
		if mgr := existingPhoneTransferForNetwork(online); mgr != nil {
			if due := mgr.loginTransferDeadline(); !due.IsZero() {
				dl = earlierDeadline(dl, due)
			}
		}
		if online.archive != nil && online.wg != nil && !online.directory.broken && online.directory.loading == nil && online.directory.pending == nil && len(groups.rows) > 0 && online.directory.lastRevision != groups.rev {
			if online.directory.next.IsZero() {
				dl = earlierDeadline(dl, now)
			} else {
				dl = earlierDeadline(dl, online.directory.next)
			}
		}
		if groups.store != nil {
			if exp := groups.store.NextExpiry(); exp > 0 {
				dl = earlierDeadline(dl, time.UnixMilli(exp))
			}
		}
		if exp := earliestVisibleMessageExpiryMS(); exp > 0 {
			if online.expiryDue > exp {
				exp = online.expiryDue
			}
			dl = earlierDeadline(dl, time.UnixMilli(exp))
		}
	}
	if online != nil && !connectionDown.Load() {
		dl = earlierDeadline(dl, online.sharing.reactions.deadline())
		dl = earlierDeadline(dl, online.seenRetryDeadline(now))
	}
	if online != nil && online.hasDrainableActivity() {
		if online.sharing.next.After(now) {
			dl = earlierDeadline(dl, online.sharing.next)
		} else if len(online.sharing.incoming) > 0 {
			dl = earlierDeadline(dl, now.Add(time.Duration(activeAnimWaitMS)*time.Millisecond))
		}
	}

	if !windowHidden && !windowMinimized {
		if sheet != nil && sheet == transferStatusSheetRef && !transferStatusNextTick.IsZero() &&
			online != nil && !online.closed.Load() && transferStatusSheetManager != nil &&
			existingPhoneTransferForNetwork(online) == transferStatusSheetManager && online.backgroundSyncContext().Err() == nil {
			dl = earlierDeadline(dl, transferStatusNextTick)
		}
		if viewer != nil && viewer.animation != nil && !viewer.animation.paused && !viewer.animation.ended {
			dl = earlierDeadline(dl, now.Add(time.Duration(activeAnimWaitMS)*time.Millisecond))
		}
		if sheetNeedsAnimationTick(sheet) {
			dl = earlierDeadline(dl, now.Add(time.Duration(activeAnimWaitMS)*time.Millisecond))
		}
	}
	if hasPendingTransientWork() {
		dl = earlierDeadline(dl, now.Add(time.Duration(pendingAsyncWaitMS)*time.Millisecond))
	}
	return dl
}

// shouldRenderFrame returns true only when a repaint is needed and the window
// is visible (not hidden to tray and not minimized).
func shouldRenderFrame(dirty, hidden, minimized bool) bool {
	return dirty && !hidden && !minimized
}

// windowHasInputFocus reports whether the main window is visible and focused.
// In a live SDL window it uses the SDL_WINDOWEVENT-tracked Go bools (0 FFI calls);
// in headless unit tests with a synthetic win handle it falls back to api.GetWindowFlags.
func windowHasInputFocus() bool {
	if windowHidden || windowMinimized || !windowFocused || win == 0 {
		return false
	}
	if sdlWindowLive {
		return true
	}
	if api.GetWindowFlags == nil {
		return false
	}
	flags := api.GetWindowFlags(win)
	if flags&sdlWindowFlagHidden != 0 || flags&sdlWindowFlagMinimized != 0 || flags&sdlWindowFlagInputFocus == 0 {
		return false
	}
	return true
}

// isVisualWindowEvent reports whether an SDL_WINDOWEVENT subtype requires a
// repaint (or size sync) on its own. Non-visual events such as HIDDEN, MOVED,
// MINIMIZED, ENTER, TAKE_FOCUS, HIT_TEST, and unhovered LEAVE must not wake
// the CPU software renderer.
func isVisualWindowEvent(sub uint8) bool {
	switch sub {
	case sdlWindowEventShown,
		sdlWindowEventExposed,
		sdlWindowEventResized,
		sdlWindowEventSizeChanged,
		sdlWindowEventMaximized,
		sdlWindowEventRestored:
		return true
	default:
		return false
	}
}

// windowCoordScale returns the ratio between SDL window-space coordinates and
// logical UI coordinates. On Windows permonitorv2 (where window coords are in
// physical pixels and SDL_RenderSetScale scales logical rendering), this equals
// currentDPIScale(). On backends that already expose logical window coords
// (e.g. Cocoa/Wayland where output pixels > window coords), this returns 1.0.
func windowCoordScale() float64 {
	s := currentDPIScale()
	if s <= 1.0 {
		return 1.0
	}
	if win != 0 && renderer != 0 && api.GetWindowSize != nil && api.GetRendererOutputSize != nil {
		var ww, wh, rw, rh int32
		api.GetWindowSize(win, &ww, &wh)
		if api.GetRendererOutputSize(renderer, &rw, &rh) == 0 && ww > 0 && rw > 0 {
			if float64(rw)/float64(ww) >= 1.2 {
				return 1.0
			}
		}
	}
	return s
}

func logicalToWindowPx(v int) int {
	s := windowCoordScale()
	if s <= 1.0 {
		return v
	}
	return int(math.Round(float64(v) * s))
}

func windowToLogicalPx(v int) int {
	s := windowCoordScale()
	if s <= 1.0 {
		return v
	}
	return int(math.Round(float64(v) / s))
}

// syncWindowSize queries SDL_GetWindowSize and updates logical W, H.
// Returns true if logical W or H changed.
func syncWindowSize() bool {
	if win == 0 || api.GetWindowSize == nil {
		return false
	}
	var w, h int32
	api.GetWindowSize(win, &w, &h)
	if w <= 0 || h <= 0 {
		return false
	}
	lw, lh := windowToLogicalPx(int(w)), windowToLogicalPx(int(h))
	if lw <= 0 || lh <= 0 {
		return false
	}
	changed := W != lw || H != lh
	W, H = lw, lh
	return changed
}

// syncDisplayDPI detects display DPI for the given display index and applies
// setDPIScale when it changes. Returns true if the DPI scale changed.
func syncDisplayDPI(display int) bool {
	if display < 0 {
		display = 0
	}
	next := detectDisplayDPI(display)
	prev := currentDPIScale()
	if math.Abs(next-prev) < 0.001 {
		return false
	}
	setDPIScale(next)
	if win != 0 {
		if windowInLoginMode {
			applyLoginWindowConstraints()
		} else {
			applyMainWindowConstraints()
		}
		if !windowMaximized && !windowMinimized && !windowHidden {
			applyLogicalWindowSize(W, H)
		} else {
			syncWindowSize()
		}
	}
	return true
}

func syncWindowDisplayDPI() bool {
	if win == 0 || renderer == 0 {
		return false
	}
	disp := 0
	if api.GetWindowDisplayIndex != nil {
		if idx := api.GetWindowDisplayIndex(win); idx >= 0 {
			disp = int(idx)
		}
	}
	return syncDisplayDPI(disp)
}

func applyLogicalWindowSize(lw, lh int) {
	if win == 0 || api.SetWindowSize == nil || lw <= 0 || lh <= 0 {
		return
	}
	pw, ph := logicalToWindowPx(lw), logicalToWindowPx(lh)
	if api.GetDisplayUsableBounds != nil {
		disp := int32(0)
		if api.GetWindowDisplayIndex != nil {
			if idx := api.GetWindowDisplayIndex(win); idx >= 0 {
				disp = idx
			}
		}
		var b rect
		if api.GetDisplayUsableBounds(disp, &b) == 0 && b.W > 0 && b.H > 0 {
			if pw > int(b.W) {
				pw = int(b.W)
			}
			if ph > int(b.H) {
				ph = int(b.H)
			}
		}
	}
	api.SetWindowSize(win, int32(pw), int32(ph))
	W, H = windowToLogicalPx(pw), windowToLogicalPx(ph)
}

func applyLoginWindowConstraints() {
	windowInLoginMode = true
	windowMaximized = false
	if win == 0 {
		return
	}
	if api.RestoreWindow != nil {
		api.RestoreWindow(win)
	}
	if api.SetWindowMinimumSize != nil {
		api.SetWindowMinimumSize(win, int32(logicalToWindowPx(loginWinMinW)), int32(logicalToWindowPx(loginWinMinH)))
	}
	if api.SetWindowMaximumSize != nil {
		api.SetWindowMaximumSize(win, int32(logicalToWindowPx(loginWinW)), int32(logicalToWindowPx(loginWinH)))
	}
	if api.SetWindowResizable != nil {
		api.SetWindowResizable(win, 0)
	}
}

func applyMainWindowConstraints() {
	windowInLoginMode = false
	if win == 0 {
		return
	}
	if api.SetWindowMaximumSize != nil {
		api.SetWindowMaximumSize(win, int32(logicalToWindowPx(mainWinMaxW)), int32(logicalToWindowPx(mainWinMaxH)))
	}
	if api.SetWindowMinimumSize != nil {
		api.SetWindowMinimumSize(win, int32(logicalToWindowPx(mainWinMinW)), int32(logicalToWindowPx(mainWinMinH)))
	}
	if api.SetWindowResizable != nil {
		api.SetWindowResizable(win, 1)
	}
}

// titleBarButtonsLeft returns the logical X where caption buttons begin.
func titleBarButtonsLeft(w int, locked bool) int {
	// Keep the native drag region out of every rendered caption control.
	// The lock screen omits the padlock but retains the three window buttons.
	n := 4
	if locked {
		n--
	}
	return max(0, w-n*pcTitleBtnW)
}

// classifyWindowHitTestState returns the SDL_HitTestResult for logical point
// (x, y) inside a window of logical dimensions (w, h).
func classifyWindowHitTestState(x, y, w, h int, loginMode, locked, maximized, overlayOpen bool) uint32 {
	if w <= 0 || h <= 0 || x < 0 || y < 0 || x >= w || y >= h {
		return sdlHitTestNormal
	}
	if loginMode {
		if overlayOpen {
			return sdlHitTestNormal
		}
		if y < pcLoginTitleH && x >= pcLoginWinBtnW && x < w-2*pcLoginWinBtnW {
			return sdlHitTestDraggable
		}
		return sdlHitTestNormal
	}

	const (
		topResizeH   = 4
		edgeResizePx = 6
		cornerPx     = 8
	)
	btnLeft := titleBarButtonsLeft(w, locked)

	if !maximized {
		inTopLeft := x < cornerPx && y < cornerPx
		inTopRight := x >= w-cornerPx && y < cornerPx
		inBottomLeft := x < cornerPx && y >= h-cornerPx
		inBottomRight := x >= w-cornerPx && y >= h-cornerPx
		switch {
		case inTopLeft:
			return sdlHitTestResizeTopLeft
		case inTopRight:
			return sdlHitTestResizeTopRight
		case inBottomLeft:
			return sdlHitTestResizeBottomLeft
		case inBottomRight:
			return sdlHitTestResizeBottomRight
		case y < topResizeH && x < btnLeft:
			return sdlHitTestResizeTop
		case x < edgeResizePx:
			return sdlHitTestResizeLeft
		case x >= w-edgeResizePx:
			return sdlHitTestResizeRight
		case y >= h-edgeResizePx:
			return sdlHitTestResizeBottom
		}
	}

	if overlayOpen {
		return sdlHitTestNormal
	}
	dragLeft := navW
	if locked {
		dragLeft = 0
	}
	dragTop := topResizeH
	if maximized {
		dragTop = 0
	}
	if y >= dragTop && y < titleH && x >= dragLeft && x < btnLeft {
		return sdlHitTestDraggable
	}
	return sdlHitTestNormal
}

func classifyWindowHitTest(rawX, rawY int) uint32 {
	lx := windowToLogicalPx(rawX)
	ly := windowToLogicalPx(rawY)
	overlayOpen := crop != nil || photoOpen() || len(menuItems) > 0 || settings || filter || rectHas(forwardCaptionOverlap(sheet, W, H), lx, ly)
	return classifyWindowHitTestState(lx, ly, W, H, windowInLoginMode, screenLock.open(), windowMaximized, overlayOpen)
}

// --- Window bounds persistence (debounced 500ms, clamped to usable bounds) ---

type windowBounds struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	W         int  `json:"w"`
	H         int  `json:"h"`
	Maximized bool `json:"maximized"`
	Valid     bool `json:"valid"`
}

var (
	windowBoundsMu      sync.Mutex
	windowBoundsState   windowBounds
	windowBoundsPending bool
	windowBoundsSaveDue time.Time
)

func clampWindowBounds(b windowBounds, usable rect, minW, minH int) windowBounds {
	if !b.Valid || b.W <= 0 || b.H <= 0 {
		return windowBounds{}
	}
	if minW <= 0 {
		minW = mainWinMinW
	}
	if minH <= 0 {
		minH = mainWinMinH
	}
	if b.W < minW {
		b.W = minW
	}
	if b.H < minH {
		b.H = minH
	}
	if usable.W > 0 && usable.H > 0 {
		maxW := int(usable.W)
		maxH := int(usable.H)
		if b.W > maxW {
			b.W = maxW
		}
		if b.H > maxH {
			b.H = maxH
		}
		minX := int(usable.X)
		minY := int(usable.Y)
		maxX := minX + max(0, maxW-b.W)
		maxY := minY + max(0, maxH-b.H)
		if b.X < minX {
			b.X = minX
		}
		if b.X > maxX {
			b.X = maxX
		}
		if b.Y < minY {
			b.Y = minY
		}
		if b.Y > maxY {
			b.Y = maxY
		}
	}
	b.Valid = true
	return b
}

func loadWindowBounds(a *archive) (windowBounds, bool) {
	if a == nil {
		return windowBounds{}, false
	}
	var b windowBounds
	if err := a.readSettingQueued(windowBoundsKey, &b); err != nil || !b.Valid || b.W <= 0 || b.H <= 0 {
		return windowBounds{}, false
	}
	return b, true
}

func saveWindowBounds(a *archive, b windowBounds) error {
	if a == nil || !b.Valid || b.W <= 0 || b.H <= 0 {
		return nil
	}
	return a.QueueSetting(windowBoundsKey, b)
}

func displayUsableLogicalBounds(display int) (rect, bool) {
	return displayUsableBoundsForOpener(display, nil)
}

func displayUsableBoundsForOpener(display int, opener *sdlSubWindow) (rect, bool) {
	if api.GetDisplayUsableBounds == nil {
		return rect{}, false
	}
	var b rect
	if api.GetDisplayUsableBounds(int32(max(0, display)), &b) != 0 || b.W <= 0 || b.H <= 0 {
		return rect{}, false
	}
	// createSubWindow converts back to SDL coordinates with the opener's scale.
	scale := subWindowCoordScale(opener)
	toLogical := func(px int32) int32 { return int32(math.Round(float64(px) / scale)) }
	return rect{X: toLogical(b.X), Y: toLogical(b.Y), W: toLogical(b.W), H: toLogical(b.H)}, true
}

func restoreMainWindowBounds(a *archive) {
	applyMainWindowConstraints()
	usable, hasUsable := displayUsableLogicalBounds(0)
	if saved, ok := loadWindowBounds(a); ok {
		clamped := saved
		if hasUsable {
			clamped = clampWindowBounds(saved, usable, mainWinMinW, mainWinMinH)
		}
		if clamped.Valid {
			W, H = clamped.W, clamped.H
			windowBoundsMu.Lock()
			windowBoundsState = clamped
			windowBoundsPending = false
			windowBoundsSaveDue = time.Time{}
			windowBoundsMu.Unlock()
			if win != 0 {
				if api.SetWindowSize != nil {
					api.SetWindowSize(win, int32(logicalToWindowPx(clamped.W)), int32(logicalToWindowPx(clamped.H)))
				}
				if api.SetWindowPosition != nil {
					api.SetWindowPosition(win, int32(logicalToWindowPx(clamped.X)), int32(logicalToWindowPx(clamped.Y)))
				}
				if clamped.Maximized && api.MaximizeWindow != nil {
					windowMaximized = true
					api.MaximizeWindow(win)
					syncWindowSize()
				} else {
					windowMaximized = false
					syncWindowSize()
				}
			}
			return
		}
	}

	W, H = mainWinDefaultW, mainWinDefaultH
	if hasUsable {
		W = min(W, int(usable.W))
		H = min(H, int(usable.H))
	}
	windowMaximized = false
	if win != 0 {
		if api.SetWindowSize != nil {
			api.SetWindowSize(win, int32(logicalToWindowPx(W)), int32(logicalToWindowPx(H)))
		}
		if api.SetWindowPosition != nil {
			api.SetWindowPosition(win, 0x2fff0000, 0x2fff0000)
		}
		syncWindowSize()
	}
}

func scheduleWindowBoundsSave() {
	scheduleWindowBoundsSaveAt(time.Now())
}

func scheduleWindowBoundsSaveAt(now time.Time) {
	if windowInLoginMode || windowMinimized || windowHidden || win == 0 {
		return
	}
	windowBoundsMu.Lock()
	b := windowBoundsState
	b.Maximized = windowMaximized
	if !windowMaximized {
		if W >= mainWinMinW && H >= mainWinMinH {
			b.W = W
			b.H = H
			b.Valid = true
		}
		if api.GetWindowPosition != nil {
			var px, py int32
			api.GetWindowPosition(win, &px, &py)
			b.X = windowToLogicalPx(int(px))
			b.Y = windowToLogicalPx(int(py))
		}
	} else if !b.Valid && W >= mainWinMinW && H >= mainWinMinH {
		b.W = W
		b.H = H
		b.Valid = true
	}
	if b.Valid {
		windowBoundsState = b
		windowBoundsPending = true
		windowBoundsSaveDue = now.Add(windowBoundsSaveDelay)
	}
	windowBoundsMu.Unlock()
}

func flushWindowBoundsIfDue(now time.Time) {
	windowBoundsMu.Lock()
	if !windowBoundsPending || now.Before(windowBoundsSaveDue) {
		windowBoundsMu.Unlock()
		return
	}
	b := windowBoundsState
	windowBoundsPending = false
	windowBoundsSaveDue = time.Time{}
	windowBoundsMu.Unlock()
	if online != nil && online.archive != nil {
		_ = saveWindowBounds(online.archive, b)
	}
}

func flushWindowBoundsNow() {
	windowBoundsMu.Lock()
	if !windowBoundsPending {
		windowBoundsMu.Unlock()
		return
	}
	b := windowBoundsState
	windowBoundsPending = false
	windowBoundsSaveDue = time.Time{}
	windowBoundsMu.Unlock()
	if online != nil && online.archive != nil {
		_ = saveWindowBounds(online.archive, b)
	}
}
