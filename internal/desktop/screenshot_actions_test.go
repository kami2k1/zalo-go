package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

func screenshotFixture(t *testing.T) {
	t.Helper()
	forwardFixture(t)
	people = make([]thread, len(groups.rows))
	for i, r := range groups.rows {
		people[i].name = r.Name
	}
	prevCrop, prevTray, prevFn, prevMode, prevFocus, prevSettings := crop, composerTray, captureDesktopScreenFn, screenshotWithZalo, focus, settingsUI
	crop = nil
	composerTray = composerMediaTrayState{hoverIdx: -1}
	t.Cleanup(func() {
		closeCrop()
		clearComposerTray()
		crop, composerTray, captureDesktopScreenFn, screenshotWithZalo, focus, settingsUI = prevCrop, prevTray, prevFn, prevMode, prevFocus, prevSettings
	})
	captureDesktopScreenFn = func(bool) (*image.NRGBA, error) {
		im := image.NewNRGBA(image.Rect(0, 0, W, H))
		im.SetNRGBA(83, 89, color.NRGBA{R: 76, G: 54, B: 32, A: 255})
		im.SetNRGBA(82, 89, color.NRGBA{R: 200, A: 255})
		return im, nil
	}
}

func screenshotButton(c *chatCrop, id string) *cropBtnSpec {
	_, btns := c.toolbarButtons()
	for i := range btns {
		if btns[i].id == id {
			return &btns[i]
		}
	}
	return nil
}

func TestScreenshotModeAndSidebarKeepAccountChoice(t *testing.T) {
	screenshotFixture(t)
	archive, err := openArchive(t.TempDir(), "capture-pref")
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	online.archive = archive
	settingsUI.prefs = defaultSettingsModalPrefs()
	loadSettingsModalPrefs()
	if !screenshotWithZalo {
		t.Fatal("new account should include the app")
	}
	prev := captureDesktopScreenFn
	var requests []bool
	captureDesktopScreenFn = func(include bool) (*image.NRGBA, error) { requests = append(requests, include); return prev(include) }
	startSidebarCapture()
	if crop == nil || screenshotButton(crop, "accept") != nil || !screenshotWithZalo || len(requests) != 1 || requests[0] {
		t.Fatal("sidebar must hide the app and cannot submit to the open conversation")
	}
	startCropWithMode(true)
	if len(requests) != 1 {
		t.Fatal("a second request interrupted a live selection")
	}
	closeCrop()
	chooseScreenshotMode(false)
	if crop == nil || screenshotButton(crop, "accept") == nil || screenshotWithZalo {
		t.Fatal("composer mode did not take effect")
	}
	closeCrop()
	startCropWithMode(true)
	if len(requests) != 3 || !requests[2] || screenshotWithZalo {
		t.Fatal("keyboard shortcut changed the persistent mode")
	}
	closeCrop()
	screenshotWithZalo = true
	loadSettingsModalPrefs()
	if screenshotWithZalo {
		t.Fatal("account preference was lost on restart")
	}
	online.archive = nil
	loadSettingsModalPrefs()
	if !screenshotWithZalo {
		t.Fatal("previous choice leaked into a new user")
	}
}

func TestScreenshotAcceptanceKeepsSelectedPixelsUntilExplicitSend(t *testing.T) {
	screenshotFixture(t)
	startCrop()
	crop.start, crop.end = image.Pt(83, 89), image.Pt(200, 163)
	raw := crop.pixels.Pix
	button := screenshotButton(crop, "accept")
	if button == nil {
		t.Fatal("no accept button in composer")
	}
	crop.click(button.rect.Min.X+1, button.rect.Min.Y+1)
	if crop != nil || sheet != nil || focus != "draft" || len(online.requests) != 0 || composerTrayCount() != 1 || composerTray.threadID != "100" {
		t.Fatal("acceptance must only stage an image for the current conversation")
	}
	it := composerTray.items[0]
	if it.name != "screenshot.png" || it.pngW != 117 || it.pngH != 74 || it.thumbTried || it.thumbTex != nil || raw[(89*W+83)*4] != 0 {
		t.Fatal("wrong crop bounds, stale desktop texture or uncleared pixels")
	}
	got, err := png.Decode(bytes.NewReader(it.pngBytes))
	if err != nil || got.Bounds().Size() != image.Pt(117, 74) || color.NRGBAModel.Convert(got.At(0, 0)).(color.NRGBA).R != 76 {
		t.Fatalf("selection pixels shifted: %v", err)
	}
	it.caption = "ghi chú"
	online.requests <- operation{action: "busy"}
	if sendComposerStagedMedia() || composerTrayCount() != 1 || len(it.pngBytes) == 0 {
		t.Fatal("a busy send queue discarded the image")
	}
	<-online.requests
	if !sendComposerStagedMedia() || composerTrayCount() != 0 || len(online.requests) != 1 {
		t.Fatal("explicit submit did not queue the photo")
	}
	op := <-online.requests
	if op.id != "100" || op.direct || op.action != "upload" || op.file == nil || len(op.file.capturePNG) == 0 || op.file.caption != "ghi chú" || op.file.path != "" || op.file.width != 117 || op.file.height != 74 {
		t.Fatal("wrong screenshot destination or payload")
	}
	clear(op.file.capturePNG)
}

func TestScreenshotNoLateAttachmentOrLeakAfterCancel(t *testing.T) {
	screenshotFixture(t)
	startCrop()
	owner := online
	selected = 1
	crop.acceptScreenshot()
	selected = 0
	groups.rows[0].Left = true
	crop.acceptScreenshot()
	groups.rows[0].Left = false
	online = &network{hidden: knownHiddenState()}
	crop.acceptScreenshot()
	online = owner
	online.isE2EEThread = func(model.ID) bool { return true }
	crop.acceptScreenshot()
	if crop == nil || len(composerTray.items) != 0 || len(online.requests) != 0 {
		t.Fatal("stale, departed, encrypted or other-account destination accepted the capture")
	}
	online.isE2EEThread = nil
	crop.acceptScreenshot()
	if composerTrayCount() != 1 {
		t.Fatal("capture could not be retried")
	}
	data := composerTray.items[0].pngBytes
	removeComposerTrayItem(0)
	if len(online.requests) != 0 || !bytes.Equal(data, make([]byte, len(data))) {
		t.Fatal("cancel sent a photo or retained its PNG")
	}
}

func TestScreenshotSendToMeUsesItsOwnDestinationAndGate(t *testing.T) {
	screenshotFixture(t)
	cfg := zalo.SessionSnapshot{Version: 1, SelfID: "9", Send2MeID: "888", DecryptKey: testSyncP2Key, ZPWVersion: 694, ZPWType: 24, LoginType: 24}
	setGate := func(enabled bool) {
		cfg.ChatDisplay.SendToMeEnabled = enabled
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "session.json")
		if os.WriteFile(path, raw, 0600) != nil {
			t.Fatal("fixture session")
		}
		c, err := zalo.NewClient(zalo.Config{SessionFile: path, HandlerWorkers: 1, HTTPClient: &http.Client{Transport: fakeTransport(func(*http.Request) (*http.Response, error) { t.Fatal("no network request expected"); return nil, nil })}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		online.c = c
	}
	setGate(false)
	startSidebarCapture()
	if screenshotButton(crop, "send2me") != nil {
		t.Fatal("disabled action was visible")
	}
	crop.sendScreenshotToMe()
	if len(online.requests) != 0 {
		t.Fatal("disabled action submitted")
	}
	closeCrop()
	setGate(true)
	startSidebarCapture()
	btn := screenshotButton(crop, "send2me")
	if btn == nil || screenshotButton(crop, "accept") != nil {
		t.Fatal("unexpected sidebar buttons")
	}
	crop.click(btn.rect.Min.X+1, btn.rect.Min.Y+1)
	if crop != nil || len(online.requests) != 1 || composerTrayCount() != 0 {
		t.Fatal("send2me must bypass only composer preview")
	}
	op := <-online.requests
	if op.id != "u888" || !op.direct || op.file == nil || len(op.file.capturePNG) == 0 || selected != 0 {
		t.Fatal("send2me followed the selected chat instead of its configured cloud id")
	}
	clear(op.file.capturePNG)
}

func TestScreenshotUnevenDisplaysAndCoalescedRelease(t *testing.T) {
	// Virtual origins are negative and screen 2 is higher than the primary.
	bounds := image.Rect(-1200, -480, 1920, 1080)
	left := image.Rect(-1200, -480, 0, 320).Sub(bounds.Min)
	primary := image.Rect(0, 0, 1920, 1080).Sub(bounds.Min)
	c := &chatCrop{area: image.Rectangle{Max: bounds.Size()}, monitors: []image.Rectangle{primary, left}, overlay: &sdlSubWindow{}}
	c.start, c.end = image.Pt(70, 60), image.Pt(370, 270)
	c.click(370, 270)
	c.mouseUp(708, 1010)
	if c.selection() != image.Rect(70, 60, 708, 1010) || c.focusMonitor() != left {
		t.Fatalf("toolbar jumped to the wrong display on release: %v %v", c.selection(), c.focusMonitor())
	}
	c.start, c.end = image.Pt(70, 60), image.Pt(370, 270)
	c.click(100, 120)
	c.mouseUp(1440, 750)
	if c.selection() != image.Rect(1410, 690, 1710, 900) || c.focusMonitor() != primary {
		t.Fatalf("move ignored final mouse-up without motion: %v", c.selection())
	}
}

func TestScreenshotProtectedWindowsRestoredOnReadFailure(t *testing.T) {
	screenshotFixture(t)
	prevWin, prevMain, prevPaint, prevOrder, prevHidden, prevMin := win, mainWinRef, activePaintSub, subWindowOrder, windowHidden, windowMinimized
	prevHide, prevShow, prevFlags := api.HideWindow, api.ShowWindow, api.GetWindowFlags
	prevPolicies := threadPolicies
	prevViewer := viewer
	defer func() {
		win, mainWinRef, activePaintSub, subWindowOrder, windowHidden, windowMinimized = prevWin, prevMain, prevPaint, prevOrder, prevHidden, prevMin
		api.HideWindow, api.ShowWindow, api.GetWindowFlags = prevHide, prevShow, prevFlags
		threadPolicies = prevPolicies
		viewer = prevViewer
	}()
	threadPolicies = map[model.ID]threadPolicy{}
	viewer = nil
	win, mainWinRef, activePaintSub = 1, 1, nil
	windowHidden, windowMinimized = false, false
	subWindowOrder = []*sdlSubWindow{{win: 2, kind: subWinChat, threadID: "u102"}, {win: 3, kind: subWinChat, threadID: "103"}, {win: 4, kind: subWinPhoto, threadID: "103", hidden: true}}
	setBlockSharingPolicy("100", true)
	setBlockSharingPolicy("103", true)
	var hidden, shown []uintptr
	api.HideWindow = func(w uintptr) { hidden = append(hidden, w) }
	api.ShowWindow = func(w uintptr) { shown = append(shown, w) }
	api.GetWindowFlags = func(uintptr) uint32 { return 0 }
	fail := errors.New("injected read failure")
	pc := newPopoutChatWindow(subWindowOrder[0], "u102", 1, "", 0, 0)
	withChildChatContext(pc, func() {
		_, err := captureVisibleDesktop(true, func() (*image.NRGBA, error) {
			if !slices.Equal(hidden, []uintptr{3, 1}) || len(shown) != 0 {
				t.Fatal("protected windows were not selectively hidden before capture")
			}
			return nil, fail
		})
		if !errors.Is(err, fail) {
			t.Fatalf("read error=%v", err)
		}
	})
	if !slices.Equal(shown, []uintptr{1, 3}) || captureMainThread != "" {
		t.Fatalf("incomplete restore: %v", shown)
	}
	api.HideWindow = nil
	if _, err := captureVisibleDesktop(true, func() (*image.NRGBA, error) { t.Fatal("read despite unavailable privacy control"); return nil, nil }); err == nil {
		t.Fatal("capture must stop when a protected window cannot be hidden")
	}
}

func TestScreenshotPopoutReturnsOnlyToSourceWindow(t *testing.T) {
	screenshotFixture(t)
	prevChats, prevDirty, prevWin, prevMain := popoutChats, popoutMainDirty, win, mainWinRef
	prevHide := subWindowHiddenForTest
	defer func() {
		popoutChats, popoutMainDirty, win, mainWinRef = prevChats, prevDirty, prevWin, prevMain
		subWindowHiddenForTest = prevHide
	}()
	subWindowHiddenForTest = true
	win, mainWinRef = 0, 0
	sub := &sdlSubWindow{kind: subWinChat, threadID: "u102"}
	pc := newPopoutChatWindow(sub, "u102", 1, "", 0, 0)
	popoutChats = []*popoutChatWindow{pc}
	popoutMainDirty = false
	withChildChatContext(pc, func() {
		startCrop()
		if crop == nil {
			t.Fatal("capture not opened")
		}
		crop.overlay = &sdlSubWindow{kind: subWinCrop}
	})
	if crop == nil || popoutMainDirty || !crop.origin.canAccept() || selected != 0 {
		t.Fatal("a separate picker was promoted to the main chat or lost its owner")
	}
	crop.overlay = nil // No real window was registered.
	crop.start, crop.end = image.Pt(83, 89), image.Pt(180, 140)
	crop.acceptScreenshot()
	if crop != nil || len(composerTray.items) != 0 || len(pc.comp.composerTray.items) != 1 || pc.comp.composerTray.threadID != "u102" || selected != 0 {
		t.Fatal("the image did not return to the source popout")
	}
	pc.comp.composerTray.items[0].release()
	withChildChatContext(pc, func() { startCrop() })
	pc.sub.closing = true
	crop.acceptScreenshot()
	if crop == nil || composerTrayCount() != 0 || len(online.requests) != 0 {
		t.Fatal("closed popout leaked to main conversation")
	}
}
