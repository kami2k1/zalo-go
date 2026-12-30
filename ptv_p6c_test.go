package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeP6CTestPhotoMsg(id, tid, sender, thumb, stdURL, hdURL, caption string, at int64) inbox.Message {
	raw, _ := json.Marshal(map[string]string{
		"title": caption,
		"thumb": thumb,
		"href":  stdURL,
		"hdUrl": hdURL,
	})
	return inbox.Message{
		ID:       id,
		ThreadID: tid,
		UID:      "99",
		Sender:   sender,
		At:       at,
		Thumb:    thumb,
		Extra: inbox.Metadata(model.Message{
			MsgID:      model.ID(id),
			MsgType:    model.MsgTypePhoto,
			RawContent: raw,
		}),
	}
}

func makeP6CTestVideoMsg(id, tid, sender, thumb, videoURL, caption string, durMS int64, at int64) inbox.Message {
	raw, _ := json.Marshal(map[string]any{
		"title":    caption,
		"thumb":    thumb,
		"videoUrl": videoURL,
		"duration": durMS,
	})
	return inbox.Message{
		ID:       id,
		ThreadID: tid,
		UID:      "100",
		Sender:   sender,
		At:       at,
		Thumb:    thumb,
		Text:     "[Video]",
		Extra: inbox.Metadata(model.Message{
			MsgID:      model.ID(id),
			MsgType:    model.MsgTypeVideo,
			RawContent: raw,
		}),
	}
}

func TestPTVP6CBlockSharingPolicyBlocksDownloadForwardCopyAndShortcut(t *testing.T) {
	oldW, oldH, oldGroups, oldSelected, oldOnline := W, H, groups, selected, online
	oldCopyPixels := viewerCopyPixelsFn
	defer func() {
		setBlockSharingPolicy("g555", false)
		closePhoto()
		closeMenu()
		W, H, groups, selected, online = oldW, oldH, oldGroups, oldSelected, oldOnline
		viewerCopyPixelsFn = oldCopyPixels
	}()

	W, H = 1200, 800
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("g555", "Nhóm bảo mật", 3)
	msg := makeP6CTestPhotoMsg("7001", "g555", "An", "https://photo.zadn.vn/t.jpg", "https://photo.zadn.vn/s.jpg", "https://photo.zadn.vn/h.jpg", "Tài liệu nội bộ", time.Now().UnixMilli())
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "g555", Name: "Nhóm bảo mật"}},
		page:  []inbox.Message{msg},
	}
	setBlockSharingPolicy("g555", true)
	selected = 0
	online = &network{hidden: knownHiddenState()}

	openPhoto(msg)
	if !photoOpen() || viewer == nil {
		t.Fatal("viewer did not open")
	}
	seedViewerControlFixture(t, 16)

	// 1. Footer toolbar must disable Forward, Download, and OCR when BlockSharing is active.
	acts := viewer.toolbar()
	actMap := map[string]viewerAction{}
	for _, a := range acts {
		actMap[a.id] = a
	}
	for _, id := range []string{"forward", "download", "ocr"} {
		if !actMap[id].disabled {
			t.Fatalf("expected footer action %q disabled under BlockSharing", id)
		}
	}

	// 2. 's' and Shift+S shortcut must be blocked by BlockSharing.
	photoViewerKeyWithMods('s', false, false)
	if viewer.dlPending != nil || !strings.Contains(viewer.dlStatus, "chặn chia sẻ") {
		t.Fatalf("expected 's' download blocked under BlockSharing, dlPending=%v status=%q", viewer.dlPending, viewer.dlStatus)
	}
	photoViewerKeyWithMods('s', false, true)
	if viewer.dlPending != nil {
		t.Fatal("expected Shift+S download blocked under BlockSharing")
	}

	// 3. Ctrl+C copy image must be blocked under BlockSharing.
	var copied atomic.Bool
	viewerCopyPixelsFn = func(im *image.NRGBA) error {
		copied.Store(true)
		return nil
	}
	photoViewerKeyWithMods('c', true, false)
	if copied.Load() {
		t.Fatal("Ctrl+C copied image despite BlockSharing")
	}

	// 4. Right-click context menu must disable Copy, Forward, Download, OCR under BlockSharing.
	if !photoViewerRightClick(W/2, H/2) {
		t.Fatal("photoViewerRightClick returned false")
	}
	if len(menuItems) == 0 || menuKindTag != "ptv" {
		t.Fatalf("expected PTV right-click menu, got len=%d tag=%q", len(menuItems), menuKindTag)
	}
	for i, it := range menuItems {
		switch it.label {
		case "Copy", "Chia sẻ", "Lưu về máy", "Trích xuất văn bản":
			if i >= len(menuMeta) || !menuMeta[i].disabled {
				t.Fatalf("expected PTV context menu item %q disabled under BlockSharing", it.label)
			}
		}
	}
	closeMenu()

	// 5. Turning off BlockSharing re-enables Forward, Download, OCR, and Ctrl+C copy.
	setBlockSharingPolicy("g555", false)
	for _, a := range viewer.toolbar() {
		if (a.id == "forward" || a.id == "download" || a.id == "ocr") && a.disabled {
			t.Fatalf("expected %q enabled after disabling BlockSharing", a.id)
		}
	}
	photoViewerKeyWithMods('c', true, false)
	if !copied.Load() {
		t.Fatal("expected Ctrl+C to copy image when BlockSharing is off")
	}
}

func TestPTVP6CV2ChromeThreeGroupFooterReactionsOCRAndOuterBackdrop(t *testing.T) {
	oldW, oldH, oldGroups, oldSelected, oldOnline, oldPeople := W, H, groups, selected, online, people
	oldOCR := photoViewerOCRFn
	oldReveal := revealFileStartFn
	defer func() {
		closePhoto()
		closeMenu()
		modalTitle = ""
		modalAction = nil
		W, H, groups, selected, online, people = oldW, oldH, oldGroups, oldSelected, oldOnline, oldPeople
		photoViewerOCRFn = oldOCR
		revealFileStartFn = oldReveal
	}()

	// Verify v2 chrome constants match upstream MediaViewer v2 spec.
	if viewerHeaderH != 32 || viewerFooterH != 56 || viewerSliderW != 120 || viewerThumbSide != 88 {
		t.Fatalf("v2 chrome metrics mismatch: hdr=%d ftr=%d slider=%d thumb=%d", viewerHeaderH, viewerFooterH, viewerSliderW, viewerThumbSide)
	}
	if viewerCanvasBg != 0x141414 || viewerHeaderBg != 0x333333 || viewerFooterBg != 0x333333 || viewerCloseDanger != 0xc31818 {
		t.Fatalf("v2 chrome colors mismatch")
	}

	W, H = 1100, 760
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("g88", "Team Thiết Kế", 5)
	longCap := strings.Repeat("Đây là mô tả nhiều dòng rất dài để kiểm tra khung chú thích có thể mở rộng và thu gọn trong PTV v2. ", 4)
	msg1 := makeP6CTestPhotoMsg("8001", "g88", "Mai", "https://photo.zadn.vn/m1.jpg", "https://photo.zadn.vn/m1-std.jpg", "https://photo.zadn.vn/m1-hd.jpg", longCap, time.Now().UnixMilli()-5000)
	msg2 := makeP6CTestPhotoMsg("8002", "g88", "Linh", "https://photo.zadn.vn/m2.jpg", "https://photo.zadn.vn/m2-std.jpg", "", "Ảnh 2", time.Now().UnixMilli())
	msg1.Self = true
	s.Add(event.GroupMessage{GroupID: "g88", IsSelf: true, Message: model.Message{
		UIDFrom: "99", MsgID: "8001", SenderName: "Mai", MsgType: model.MsgTypePhoto, TimestampMS: msg1.At,
		Attachment: &model.Attachment{Thumb: "https://photo.zadn.vn/m1.jpg", Href: "https://photo.zadn.vn/m1-std.jpg", Title: longCap},
	}})
	s.Add(event.GroupMessage{GroupID: "g88", Message: model.Message{
		UIDFrom: "99", MsgID: "8002", SenderName: "Linh", MsgType: model.MsgTypePhoto, TimestampMS: msg2.At,
		Attachment: &model.Attachment{Thumb: "https://photo.zadn.vn/m2.jpg", Href: "https://photo.zadn.vn/m2-std.jpg", Title: "Ảnh 2"},
	}})
	online = nil
	installGroups(s, 2)
	groups.page = []inbox.Message{msg2, msg1}
	selected = 0

	// Seed a real temporary downloaded file for "Hiển thị trong thư mục" -> revealInFileManager.
	tmpFile := filepath.Join(t.TempDir(), "saved.jpg")
	if err := os.WriteFile(tmpFile, []byte("jpg"), 0600); err != nil {
		t.Fatal(err)
	}
	viewerSavedPaths["https://photo.zadn.vn/m1.jpg"] = tmpFile
	defer delete(viewerSavedPaths, "https://photo.zadn.vn/m1.jpg")

	openPhoto(msg1)
	if !photoOpen() || viewer == nil {
		t.Fatal("openPhoto failed")
	}
	seedViewerControlFixture(t, 16)

	// 1. Verify exact 3-group center footer with 2 group dividers.
	fy := H - viewerFooterH
	acts, dividers := viewer.layoutFooterCenter(fy)
	if len(acts) != 6 || len(dividers) != 2 {
		t.Fatalf("expected 6 center actions with 2 group dividers, got %d actions / %d dividers", len(acts), len(dividers))
	}
	wantIDs := []string{"forward", "download", "rot_left", "ocr", "zoom_in", "zoom_out"}
	for i, id := range wantIDs {
		if acts[i].id != id {
			t.Fatalf("footer[%d]=%q want %q", i, acts[i].id, id)
		}
	}

	// 2. Verify header close hover triggers close state (viewerCloseDanger red hover).
	if !photoViewerHover(W-20, 12) || viewer.hoverKind != "close" {
		t.Fatalf("expected header close hover, got kind=%q", viewer.hoverKind)
	}

	// 3. Click OCR center action -> runs photoViewerOCRFn and opens OCR modal.
	var ocrCalled atomic.Bool
	photoViewerOCRFn = func(context.Context, *image.NRGBA) (string, error) {
		ocrCalled.Store(true)
		return "Số hóa đơn: 12345", nil
	}
	ocrRect := acts[3].rect
	viewer.click((ocrRect.Min.X+ocrRect.Max.X)/2, (ocrRect.Min.Y+ocrRect.Max.Y)/2, false)
	for until := time.Now().Add(2 * time.Second); viewer.ocr != nil && time.Now().Before(until); {
		pollPhotoLocked()
		time.Sleep(time.Millisecond)
	}
	if !ocrCalled.Load() || modalTitle != "Trích xuất văn bản (OCR)" || !strings.Contains(modalText, "12345") {
		t.Fatalf("OCR action failed: called=%v modal=%q text=%q", ocrCalled.Load(), modalTitle, modalText)
	}
	photoViewerKeyWithMods(27, false, false) // Esc closes OCR modal without closing PTV!
	if modalTitle != "" || !photoOpen() {
		t.Fatalf("Esc on OCR modal should keep PTV open: modal=%q open=%v", modalTitle, photoOpen())
	}

	// 4. Right-side footer: [Inline Reaction, Toggle Slider, More_24_Line (...)].
	reactR, sliderR, moreR, hasReact, hasSlider := viewer.layoutFooterRight(fy, 2)
	if !hasReact || !hasSlider || !(reactR.Max.X < sliderR.Min.X && sliderR.Max.X < moreR.Min.X) {
		t.Fatalf("unexpected right footer geometry: react=%v slider=%v more=%v", reactR, sliderR, moreR)
	}

	// Click Inline Reaction button -> opens popup; click ❤️ -> reacts cleanly.
	viewer.click((reactR.Min.X+reactR.Max.X)/2, (reactR.Min.Y+reactR.Max.Y)/2, false)
	if !viewer.reactPopupOpen {
		t.Fatal("inline reaction popup did not open")
	}
	// Populate emoji hitboxes (headless without SDL draw) and select ❤️.
	viewer.reactEmojiHits = []timelineReactEmojiHit{{x: 100, y: 100, w: 28, h: 28, emoji: "❤️"}}
	viewer.click(110, 110, false)
	if viewer.reactPopupOpen || viewer.message.Reaction != "❤️" {
		t.Fatalf("inline reaction click failed: open=%v react=%q", viewer.reactPopupOpen, viewer.message.Reaction)
	}

	// Click More (...) -> opens showActionForPhotoViewItem with Show in Folder, Jump, Recall, Delete.
	var revealedArgs []string
	revealFileStartFn = func(exe string, args ...string) error {
		revealedArgs = append([]string{exe}, args...)
		return nil
	}
	viewer.click((moreR.Min.X+moreR.Max.X)/2, (moreR.Min.Y+moreR.Max.Y)/2, false)
	if len(menuItems) == 0 || menuKindTag != "ptv" {
		t.Fatalf("More menu failed to open: len=%d tag=%q", len(menuItems), menuKindTag)
	}
	var labels []string
	var showFolderAct func()
	for _, it := range menuItems {
		labels = append(labels, it.label)
		if it.label == "Hiển thị trong thư mục" {
			showFolderAct = it.action
		}
	}
	for _, want := range []string{"Copy", "Chia sẻ", "Lưu về máy", "Xem tin nhắn gốc", "Hiển thị trong thư mục"} {
		if !slices.Contains(labels, want) {
			t.Fatalf("More menu missing %q; got %v", want, labels)
		}
	}
	if showFolderAct == nil {
		t.Fatal("missing Hiển thị trong thư mục action")
	}
	showFolderAct()
	if len(revealedArgs) == 0 || !strings.Contains(strings.Join(revealedArgs, " "), filepath.Base(tmpFile)) {
		t.Fatalf("revealInFileManager got %v want path containing %q", revealedArgs, filepath.Base(tmpFile))
	}
	closeMenu()

	// 5. Expandable caption auto-collapses on rotate/zoom.
	viewer.captionExpanded = true
	viewer.rotateBy(-1)
	if viewer.captionExpanded {
		t.Fatal("expected caption to auto-collapse on rotate")
	}

	// 6. Outer backdrop click at 100% zoom outside lastMediaRect closes PTV!
	viewer.zoom = viewerMinZoom
	viewer.lastMediaRect = image.Rect(300, 180, 700, 560)
	viewer.click(120, 120, false)
	if photoOpen() {
		t.Fatal("outer backdrop click at 100% zoom should close PTV")
	}
}

func TestPTVP6CRightClickRoutingInActionsGo(t *testing.T) {
	oldW, oldH, oldGroups, oldSelected := W, H, groups, selected
	defer func() {
		closePhoto()
		closeMenu()
		W, H, groups, selected = oldW, oldH, oldGroups, oldSelected
	}()
	W, H = 1040, 720
	now := time.Now().UnixMilli()
	m1 := makeP6CTestPhotoMsg("9101", "g1", "An", "https://photo.zadn.vn/a1.jpg", "https://photo.zadn.vn/a1.jpg", "", "One", now-2000)
	m2 := makeP6CTestPhotoMsg("9102", "g1", "Bình", "https://photo.zadn.vn/a2.jpg", "https://photo.zadn.vn/a2.jpg", "", "Two", now)
	groups = &groupView{
		rows: []inbox.Row{{ID: "g1", Name: "Nhóm test"}},
		page: []inbox.Message{m2, m1},
	}
	selected = 0
	openPhoto(m1)

	// Calling openContext (which previously returned early at actions.go:769) must now open PTV menu!
	openContext(400, 320)
	if len(menuItems) == 0 || menuKindTag != "ptv" {
		t.Fatalf("openContext during PTV must open showActionForPhotoViewItem, got len=%d tag=%q", len(menuItems), menuKindTag)
	}
	closeMenu()

	// Right-clicking the second thumbnail in the right rail must also open PTV menu!
	cw := viewer.canvasWidth(2)
	railItems, _ := viewer.layoutRail([]photoEntry{viewer.entry, {message: m2, thumb: m2.Thumb, stdURL: m2.Thumb}}, 2)
	var targetY int
	for _, it := range railItems {
		if !it.isHeader && it.idx == 1 {
			targetY = viewerHeaderH + it.y + it.h/2
			break
		}
	}
	openContext(cw+40, targetY)
	if len(menuItems) == 0 || menuKindTag != "ptv" {
		t.Fatalf("right-click on rail thumbnail failed to open PTV menu, got len=%d tag=%q", len(menuItems), menuKindTag)
	}
}

func TestPTVP6CShortcutsShiftRCtrlCCtrlWArrowUpDownAndCenterZoom(t *testing.T) {
	oldW, oldH, oldGroups, oldSelected := W, H, groups, selected
	oldCopy := viewerCopyPixelsFn
	defer func() {
		closePhoto()
		W, H, groups, selected = oldW, oldH, oldGroups, oldSelected
		viewerCopyPixelsFn = oldCopy
	}()
	W, H = 1200, 800
	now := time.Now().UnixMilli()
	m1 := makeP6CTestPhotoMsg("9201", "g2", "A", "https://photo.zadn.vn/p1.jpg", "https://photo.zadn.vn/p1-std.jpg", "https://photo.zadn.vn/p1-hd.jpg", "", now-2000)
	m2 := makeP6CTestPhotoMsg("9202", "g2", "B", "https://photo.zadn.vn/p2.jpg", "https://photo.zadn.vn/p2-std.jpg", "https://photo.zadn.vn/p2-hd.jpg", "", now)
	groups = &groupView{
		rows: []inbox.Row{{ID: "g2", Name: "Nhóm phím tắt"}},
		page: []inbox.Message{m2, m1},
	}
	selected = 0
	openPhoto(m1)
	seedViewerControlFixture(t, 8)

	// R (no shift) -> CW; Shift+R -> CCW (previously unreachable!).
	photoViewerKeyWithMods('r', false, false)
	if viewer.rotation != 1 {
		t.Fatalf("R CW got %d want 1", viewer.rotation)
	}
	photoViewerKeyWithMods('r', false, true)
	if viewer.rotation != 0 {
		t.Fatalf("Shift+R CCW got %d want 0", viewer.rotation)
	}

	// Keyboard '+' zooms around canvas center (cw/2) with ZERO dx drift even when right rail is open!
	photoViewerKeyWithMods('+', false, false)
	if viewer.zoom != 125 || viewer.dx != 0 || viewer.dy != 0 {
		t.Fatalf("keyboard zoom drifted off canvas center: zoom=%d dx=%d dy=%d", viewer.zoom, viewer.dx, viewer.dy)
	}
	photoViewerKeyWithMods('-', false, false)
	photoViewerKeyWithMods('-', false, false)
	if viewer.zoom != viewerMinZoom {
		t.Fatalf("min zoom clamp got %d want %d", viewer.zoom, viewerMinZoom)
	}

	// H (with shift) toggles HD; T (with shift) toggles slider.
	wasHD := viewer.hdMode
	photoViewerKeyWithMods('h', false, true)
	if viewer.hdMode == wasHD {
		t.Fatal("Shift+H did not toggle HD")
	}
	photoViewerKeyWithMods('t', false, true)
	if !viewer.hideSlider {
		t.Fatal("Shift+T did not toggle slider")
	}
	photoViewerKeyWithMods('t', false, false)
	if viewer.hideSlider {
		t.Fatal("T did not restore slider")
	}

	// ArrowDown / ArrowUp navigate next / prev media.
	photoViewerKeyWithMods(keyDownArrow, false, false)
	if viewer.link != "https://photo.zadn.vn/p2.jpg" {
		t.Fatalf("ArrowDown got %q want p2", viewer.link)
	}
	photoViewerKeyWithMods(keyUpArrow, false, false)
	if viewer.link != "https://photo.zadn.vn/p1.jpg" {
		t.Fatalf("ArrowUp got %q want p1", viewer.link)
	}

	// Ctrl+C copies image pixels; Ctrl+W closes PTV.
	viewer.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	var copied bool
	viewerCopyPixelsFn = func(im *image.NRGBA) error {
		copied = im != nil && im.Bounds().Dx() == 8
		return nil
	}
	photoViewerKeyWithMods('c', true, false)
	if !copied {
		t.Fatal("Ctrl+C did not invoke copy pixels")
	}
	photoViewerKeyWithMods('w', true, false)
	if photoOpen() {
		t.Fatal("Ctrl+W did not close PTV")
	}
}

func TestPTVP6CVideoIntegratedInPTVControlsAndUnblockedDuringCall(t *testing.T) {
	oldW, oldH, oldGroups, oldSelected, oldOnline, oldCall := W, H, groups, selected, online, activeCall
	oldLauncher := viewerVideoLauncher
	oldNow := viewerNowFn
	oldVol := viewerVideoVolume
	defer func() {
		closePhoto()
		dismissSheet()
		W, H, groups, selected, online, activeCall = oldW, oldH, oldGroups, oldSelected, oldOnline, oldCall
		viewerVideoLauncher = oldLauncher
		viewerNowFn = oldNow
		viewerVideoVolume = oldVol
	}()

	// 1. MsgTypeVideo is in isViewerMediaType + clockTime formats HH:MM:SS >= 1h.
	if !isViewerMediaType(model.MsgTypeVideo) {
		t.Fatal("MsgTypeVideo must be included in isViewerMediaType")
	}
	if got := clockTime(65*time.Minute + 5*time.Second); got != "01:05:05" {
		t.Fatalf("clockTime(65m5s)=%q want 01:05:05", got)
	}
	if got := clockTime(75 * time.Second); got != "01:15" {
		t.Fatalf("clockTime(75s)=%q want 01:15", got)
	}

	// 2. openClip unblocked during active call and opens video directly inside PTV (NOT deskSheet!).
	W, H = 1200, 800
	nowTS := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
	viewerNowFn = func() time.Time { return nowTS }
	vidMsg := makeP6CTestVideoMsg("9301", "g9", "Huy", "https://video.zadn.vn/thumb.jpg", "https://video.zadn.vn/clip.mp4", "Phụ đề thử nghiệm", 60_000, nowTS.UnixMilli())
	photoMsg := makeP6CTestPhotoMsg("9300", "g9", "Huy", "https://photo.zadn.vn/p0.jpg", "https://photo.zadn.vn/p0.jpg", "", "", nowTS.UnixMilli()-10000)
	groups = &groupView{
		rows: []inbox.Row{{ID: "g9", Name: "Nhóm Video"}},
		page: []inbox.Message{vidMsg, photoMsg},
	}
	selected = 0
	online = &network{hidden: knownHiddenState()}
	// Simulate an active call to confirm openClip is no longer blocked!
	activeCall = &callState{}

	var launchedLink string
	viewerVideoLauncher = func(v *photoViewer, m inbox.Message, link string) {
		launchedLink = link
		cp := newClipPlayer(context.Background(), m, nil, nil)
		cp.duration = 60 * time.Second
		cp.track.setDuration(60 * time.Second)
		cp.data = []byte{1, 2, 3, 4} // allow seek() without FFmpeg subprocess
		v.videoPlayer = cp
	}

	// Note: openClip requires online.wg != nil unless recorded is set; set a real WaitGroup.
	var wg sync.WaitGroup
	online.wg = &wg
	openClip(vidMsg, "https://video.zadn.vn/clip.mp4", nil, nil)
	if !photoOpen() || viewer == nil || !viewer.isVideo() || sheet != nil {
		t.Fatalf("openClip video should open inside PTV even during active call: photoOpen=%v sheet=%v", photoOpen(), sheet)
	}
	if launchedLink != "https://video.zadn.vn/clip.mp4" {
		t.Fatalf("video launcher got link=%q", launchedLink)
	}

	// Verify mixed photo+video rail entries include BOTH photo and video.
	entries, curIdx := viewer.neighborEntries()
	if len(entries) != 2 || curIdx != 1 || !entries[1].isVideo() {
		t.Fatalf("expected 2 mixed photo+video rail entries with video at index 1, got len=%d idx=%d", len(entries), curIdx)
	}

	// 3. Auto-hiding video control bar hides after 3000ms while playing and reappears on hover.
	viewer.videoPlayer.video = nil // simulate frames already started (not loading)
	viewer.videoPlayer.track.setPaused(false)
	viewer.videoControlsAt = nowTS
	if !viewer.videoControlsVisible(nowTS.Add(2500 * time.Millisecond)) {
		t.Fatal("video controls should remain visible before 3000ms")
	}
	if viewer.videoControlsVisible(nowTS.Add(3500 * time.Millisecond)) {
		t.Fatal("video controls should auto-hide after 3000ms while playing")
	}
	viewerNowFn = func() time.Time { return nowTS.Add(4 * time.Second) }
	photoViewerHover(W/2, H/2)
	if !viewer.videoControlsVisible(viewerNowFn()) {
		t.Fatal("photoViewerHover should reveal auto-hidden video controls")
	}

	// 4. Drag-to-scrub & hover vertical volume slider & captions & fullscreen toggles.
	viewer.videoBarRect = image.Rect(200, 680, 780, 720)
	viewer.videoScrubRect = image.Rect(290, 684, 620, 716)
	viewer.videoVolBtnRect = image.Rect(670, 684, 702, 716)
	viewer.videoVolPopRect = image.Rect(674, 594, 698, 674)
	viewer.videoCaptionBtnRect = image.Rect(704, 684, 736, 716)
	viewer.videoFullBtnRect = image.Rect(738, 684, 770, 716)

	// Start scrub click then drag via photoViewerMotion
	viewer.click(290+165, 700, false)
	if !viewer.videoScrubbing {
		t.Fatal("click on video scrub bar did not start scrubbing")
	}
	photoViewerMotion(290+248, 700, true)
	if pos := viewer.videoPlayer.position(); pos < 40*time.Second || pos > 50*time.Second {
		t.Fatalf("drag-to-scrub position got %v want ~45s", pos)
	}
	photoViewerMouseUp()
	if viewer.videoScrubbing {
		t.Fatal("mouseUp did not clear videoScrubbing")
	}

	// Hover speaker opens vertical volume slider; drag adjusts volume 0..100%.
	photoViewerHover(686, 700)
	if !viewer.videoVolHover {
		t.Fatal("hovering speaker button did not open vertical volume slider")
	}
	viewer.click(686, 634, false) // midpoint of track (604..664) -> ~50%
	if vol := viewer.videoPlayer.volume(); vol < 40 || vol > 60 {
		t.Fatalf("volume slider click got %d want ~50", vol)
	}
	photoViewerMouseUp()

	// Verify pcmVolumeReader scales s16le samples accurately at 50% and 0%.
	tr := &transport{}
	tr.setVolume(50)
	pcmIn := make([]byte, 4)
	posSample, negSample := int16(10000), int16(-10000)
	binary.LittleEndian.PutUint16(pcmIn[0:2], uint16(posSample))
	binary.LittleEndian.PutUint16(pcmIn[2:4], uint16(negSample))
	vr := &pcmVolumeReader{src: bytes.NewReader(pcmIn), track: tr}
	outBuf := make([]byte, 4)
	n, err := vr.Read(outBuf)
	if err != nil || n != 4 {
		t.Fatalf("pcmVolumeReader read err=%v n=%d", err, n)
	}
	s0 := int16(binary.LittleEndian.Uint16(outBuf[0:2]))
	s1 := int16(binary.LittleEndian.Uint16(outBuf[2:4]))
	if s0 != 5000 || s1 != -5000 {
		t.Fatalf("pcmVolumeReader 50%% got (%d,%d) want (5000,-5000)", s0, s1)
	}

	// Captions & Fullscreen toggles + Esc exits fullscreen before closing PTV.
	viewer.click(720, 700, false)
	if !viewer.videoCaptionsOn {
		t.Fatal("captions button did not enable captions")
	}
	viewer.click(754, 700, false)
	if !viewer.videoFullscreen {
		t.Fatal("fullscreen button did not enter fullscreen")
	}
	photoViewerKeyWithMods(27, false, false)
	if viewer.videoFullscreen || !photoOpen() {
		t.Fatalf("first Esc in fullscreen should exit fullscreen and keep PTV open: fs=%v open=%v", viewer.videoFullscreen, photoOpen())
	}
	photoViewerKeyWithMods(27, false, false)
	if photoOpen() {
		t.Fatal("second Esc should close PTV")
	}
}

func TestPTVP6CRailWheelScrollDateHeadersAlbumGroupingBgThumbAndLoadMore(t *testing.T) {
	oldW, oldH, oldGroups, oldSelected := W, H, groups, selected
	oldLoadMore := viewerLoadMoreFn
	oldThumbFetch := viewerThumbFetchFn
	oldNow := viewerNowFn
	defer func() {
		closePhoto()
		W, H, groups, selected = oldW, oldH, oldGroups, oldSelected
		viewerLoadMoreFn = oldLoadMore
		viewerThumbFetchFn = oldThumbFetch
		viewerNowFn = oldNow
	}()

	W, H = 1100, 560 // deliberately compact height so 12 entries overflow rail & scroll!
	baseNow := time.Date(2026, 12, 18, 15, 0, 0, 0, time.Local)
	viewerNowFn = func() time.Time { return baseNow }

	// Build 12 mixed photo+video messages newest -> oldest across 3 dates, with an album of 3 photos.
	var page []inbox.Message
	for i := 11; i >= 0; i-- {
		dayOff := 0
		if i < 8 {
			dayOff = -1
		}
		if i < 4 {
			dayOff = -5
		}
		ts := baseNow.AddDate(0, 0, dayOff).Add(time.Duration(i) * time.Minute).UnixMilli()
		id := "94" + string(rune('a'+i))
		if i == 10 || i == 3 {
			page = append(page, makeP6CTestVideoMsg(id, "g12", "An", "https://video.zadn.vn/v"+id+".jpg", "https://video.zadn.vn/v"+id+".mp4", "", 15000, ts))
			continue
		}
		if i >= 5 && i <= 7 {
			raw, _ := json.Marshal(map[string]string{
				"thumb":  "https://photo.zadn.vn/alb-" + id + ".jpg",
				"href":   "https://photo.zadn.vn/alb-" + id + ".jpg",
				"params": `{"group_layout_id":"alb-99","id_in_group":` + string(rune('0'+(i-5))) + `,"total_item_in_group":3}`,
			})
			page = append(page, inbox.Message{
				ID: id, ThreadID: "g12", UID: "10", Sender: "An", At: ts,
				Thumb: "https://photo.zadn.vn/alb-" + id + ".jpg",
				Extra: inbox.Metadata(model.Message{MsgID: model.ID(id), MsgType: model.MsgTypePhoto, RawContent: raw}),
			})
			continue
		}
		page = append(page, makeP6CTestPhotoMsg(id, "g12", "An", "https://photo.zadn.vn/p"+id+".jpg", "https://photo.zadn.vn/p"+id+".jpg", "", "", ts))
	}
	groups = &groupView{
		rows: []inbox.Row{{ID: "g12", Name: "Nhóm Album"}},
		page: page,
	}
	selected = 0

	// Open newest entry (index 11)
	openPhoto(page[0])
	seedViewerControlFixture(t, 16)
	entries, curIdx := viewer.neighborEntries()
	if len(entries) != 12 || curIdx != 11 {
		t.Fatalf("expected 12 entries with curIdx=11, got len=%d idx=%d", len(entries), curIdx)
	}

	// Verify date group headers ("Hôm nay", "Hôm qua", "13/12/2026") and album grouping!
	railItems, contentH := viewer.layoutRail(entries, len(entries))
	var dateHeaders []string
	albumGrouped := 0
	for _, it := range railItems {
		if it.isHeader {
			dateHeaders = append(dateHeaders, it.dateLabel)
		} else if it.sameAlbum {
			albumGrouped++
		}
	}
	if len(dateHeaders) != 3 || dateHeaders[2] != "Hôm nay" || dateHeaders[1] != "Hôm qua" {
		t.Fatalf("unexpected rail date headers: %v", dateHeaders)
	}
	if albumGrouped < 2 {
		t.Fatalf("expected album siblings grouped tightly, got sameAlbum count=%d", albumGrouped)
	}
	bodyH := H - viewerHeaderH - viewerFooterH
	if contentH <= bodyH {
		t.Fatalf("expected rail contentH (%d) > bodyH (%d) to test scrolling", contentH, bodyH)
	}

	// Scroll wheel over right rail (mx >= cw) must scroll railScroll and NEVER zoom photo!
	cw := viewer.canvasWidth(len(entries))
	viewer.railScroll = 0
	if !photoViewerWheel(cw+40, H/2, -3) {
		t.Fatal("photoViewerWheel over rail returned false")
	}
	if viewer.railScroll <= 0 || viewer.zoom != viewerMinZoom {
		t.Fatalf("wheel over rail should scroll rail (got %d) and NOT zoom photo (got %d)", viewer.railScroll, viewer.zoom)
	}

	// Scroll wheel over main canvas (mx < cw) must zoom photo and leave railScroll untouched!
	savedScroll := viewer.railScroll
	if !photoViewerWheel(cw/2, H/2, 1) {
		t.Fatal("photoViewerWheel over canvas returned false")
	}
	if viewer.zoom != 125 || viewer.railScroll != savedScroll {
		t.Fatalf("wheel over canvas should zoom photo (got %d) without changing railScroll (%d vs %d)", viewer.zoom, viewer.railScroll, savedScroll)
	}

	// Scrolling near top of rail (<= 100px) triggers lazy loadMore pagination!
	var loadMoreCalled atomic.Bool
	viewerLoadMoreFn = func(oldest inbox.Message) bool {
		loadMoreCalled.Store(oldest.ID == page[len(page)-1].ID)
		return true
	}
	photoViewerWheel(cw+40, H/2, 10)
	if !loadMoreCalled.Load() {
		t.Fatal("scrolling near top of rail did not trigger lazy loadMore pagination")
	}

	// Background rail thumbnail enqueue calls viewerThumbFetchFn for uncached entry.
	fetched := make(chan string, 1)
	viewerThumbFetchFn = func(ctx context.Context, link string) *image.NRGBA {
		select {
		case fetched <- link:
		default:
		}
		return image.NewNRGBA(image.Rect(0, 0, 32, 32))
	}
	viewer.enqueueRailThumb("https://photo.zadn.vn/uncached-rail.jpg")
	select {
	case got := <-fetched:
		if got != "https://photo.zadn.vn/uncached-rail.jpg" {
			t.Fatalf("unexpected background thumb fetch URL: %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("background rail thumbnail fetch did not execute")
	}
}

func TestCropP6CInteractiveHandlesMoveAnnotationsCopyAndDesktopCapture(t *testing.T) {
	oldW, oldH, oldCrop, oldOnline := W, H, crop, online
	oldCap := captureDesktopScreenFn
	oldCopy := copyCropPixelsFn
	oldWithZalo := screenshotWithZalo
	defer func() {
		closeCrop()
		W, H, crop, online = oldW, oldH, oldCrop, oldOnline
		captureDesktopScreenFn = oldCap
		copyCropPixelsFn = oldCopy
		screenshotWithZalo = oldWithZalo
	}()

	W, H = 900, 640
	online = nil

	// 1. OS desktop capture hook honors screenshotWithZalo=false ("Chụp KHÔNG kèm cửa sổ Zalo")
	var gotIncludeZalo bool = true
	desktopImg := image.NewNRGBA(image.Rect(0, 0, 900, 640))
	for y := 0; y < 640; y++ {
		for x := 0; x < 900; x++ {
			desktopImg.SetNRGBA(x, y, color.NRGBA{R: 40, G: 80, B: 120, A: 255})
		}
	}
	captureDesktopScreenFn = func(includeZalo bool) (*image.NRGBA, error) {
		gotIncludeZalo = includeZalo
		return desktopImg, nil
	}
	startCropWithMode(false)
	if crop == nil || !crop.osCaptured || gotIncludeZalo {
		t.Fatalf("OS desktop capture failed: crop=%v osCaptured=%v includeZalo=%v", crop != nil, crop != nil && crop.osCaptured, gotIncludeZalo)
	}

	// Set a 200x120 selection at (100,100)..(300,220)
	crop.start = image.Pt(100, 100)
	crop.end = image.Pt(300, 220)

	// 2. Interactive corner SE handle resize -> drag SE from (300,220) to (360,260) => 260x160!
	crop.click(300, 220)
	if crop.dragMode != cropDragSE {
		t.Fatalf("SE handle click got mode=%v want cropDragSE", crop.dragMode)
	}
	cropMotion(360, 260, true)
	cropMouseUp(360, 260)
	if sel := crop.selection(); sel != image.Rect(100, 100, 360, 260) {
		t.Fatalf("SE handle resize got %v want (100,100)-(360,260)", sel)
	}

	// 3. Interactive edge N handle resize -> drag N midpoint (230,100) to y=80 => height 180!
	crop.click(230, 100)
	if crop.dragMode != cropDragN {
		t.Fatalf("N edge handle click got mode=%v want cropDragN", crop.dragMode)
	}
	cropMotion(230, 80, true)
	cropMouseUp(230, 80)
	if sel := crop.selection(); sel != image.Rect(100, 80, 360, 260) {
		t.Fatalf("N edge resize got %v want (100,80)-(360,260)", sel)
	}

	// 4. Interactive interior move drag preserves exact 260x180 size!
	crop.click(200, 170)
	if crop.dragMode != cropDragMove {
		t.Fatalf("interior click got mode=%v want cropDragMove", crop.dragMode)
	}
	cropMotion(250, 200, true) // +50, +30
	cropMouseUp(250, 200)
	if sel := crop.selection(); sel != image.Rect(150, 110, 410, 290) {
		t.Fatalf("interior move got %v want (150,110)-(410,290)", sel)
	}

	// 5. Annotation tool (Rect + Mosaic) draws, composites into output pixels, and Ctrl+Z undoes!
	cropKeyWithMods('2', false, false) // Rect tool
	if crop.tool != cropToolRect {
		t.Fatalf("key '2' should activate cropToolRect, got %v", crop.tool)
	}
	crop.click(170, 130)
	cropMotion(230, 190, true)
	cropMouseUp(230, 190)
	if len(crop.annotations) != 1 {
		t.Fatalf("expected 1 rect annotation, got %d", len(crop.annotations))
	}
	comp, err := crop.compositeSelection()
	if err != nil {
		t.Fatalf("compositeSelection failed: %v", err)
	}
	// Top-left border of rect at local (20,20) must be red (229,57,53)
	px := comp.NRGBAAt(20, 20)
	if px.R != 229 || px.G != 57 || px.B != 53 {
		t.Fatalf("expected red annotation border at (20,20), got %+v", px)
	}
	// Ctrl+Z undoes annotation cleanly!
	cropKeyWithMods('z', true, false)
	if len(crop.annotations) != 0 {
		t.Fatalf("Ctrl+Z did not undo annotation: len=%d", len(crop.annotations))
	}

	// 6. Ctrl+C copies selection pixels to clipboard and closes crop!
	var copiedImg *image.NRGBA
	copyCropPixelsFn = func(im *image.NRGBA) error {
		copiedImg = im
		return nil
	}
	cropKeyWithMods('c', true, false)
	if crop != nil {
		t.Fatal("Ctrl+C did not close crop")
	}
	if copiedImg == nil || copiedImg.Bounds().Dx() != 260 || copiedImg.Bounds().Dy() != 180 {
		t.Fatalf("Ctrl+C copied unexpected bounds: %v", copiedImg)
	}
}

func TestPTVAndCropP6CSDLRenderLive(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	oldW, oldH, oldGroups, oldSelected, oldLive, oldOnline, oldPeople := W, H, groups, selected, live, online, people
	oldThumbFetch := viewerThumbFetchFn
	oldLauncher := viewerVideoLauncher
	defer func() {
		closePhoto()
		closeCrop()
		closeMenu()
		previews = nil
		viewerThumbFetchFn = oldThumbFetch
		viewerVideoLauncher = oldLauncher
		W, H, groups, selected, live, online, people = oldW, oldH, oldGroups, oldSelected, oldLive, oldOnline, oldPeople
	}()

	W, H = 1040, 720
	initSDL(true)
	defer shutdown()

	live = true
	online = &network{hidden: knownHiddenState()}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("77", "PTV SDL Live", 4)
	now := time.Now().UnixMilli()
	s.Add(event.GroupMessage{GroupID: "77", Message: model.Message{
		UIDFrom: "9", MsgID: "501", SenderName: "An", MsgType: model.MsgTypePhoto, TimestampMS: now - 86400_000,
		Attachment: &model.Attachment{Thumb: "https://photo.zadn.vn/s1.jpg", Href: "https://photo.zadn.vn/s1-std.jpg", Title: strings.Repeat("Mô tả dài nhiều dòng cho PTV v2 ", 5)},
	}})
	s.Add(event.GroupMessage{GroupID: "77", Message: model.Message{
		UIDFrom: "10", MsgID: "502", SenderName: "Bình", MsgType: model.MsgTypeVideo, TimestampMS: now,
		RawContent: json.RawMessage(`{"thumb":"https://video.zadn.vn/s2.jpg","videoUrl":"https://video.zadn.vn/s2.mp4","title":"Video PTV","duration":95000}`),
	}})
	installGroups(s, 2)

	good := makeMediaTestPNG(t, 160, 120, color.NRGBA{R: 20, G: 130, B: 220, A: 255})
	im := decodePreview(good)
	previews = &avatarCache{media: true, recentlyUsed: map[string]int{}}
	upload(previews.key("https://photo.zadn.vn/s1.jpg"), im)

	// Background rail thumb fetch populates railThumbs on pollPhoto()!
	viewerThumbFetchFn = func(ctx context.Context, link string) *image.NRGBA {
		return decodePreview(good)
	}
	viewerVideoLauncher = func(v *photoViewer, m inbox.Message, link string) {
		cp := newClipPlayer(context.Background(), m, nil, nil)
		cp.duration = 95 * time.Second
		cp.track.setDuration(95 * time.Second)
		v.videoPlayer = cp
	}

	// Render photo with expanded caption, close hover, inline reaction bar, and right-click menu on top!
	openPhoto(groups.page[1])
	viewer.setPixels(decodeViewerImage(good))
	viewer.captionExpanded = true
	photoViewerHover(W-20, 12)
	scene()

	viewer.reactPopupOpen = true
	scene()

	photoViewerRightClick(W/2, H/2)
	scene()
	closeMenu()

	// Switch to video entry inside PTV and render zvideo-player bar + vertical volume slider + captions!
	photoViewerKeyWithMods(keyRight, false, false)
	if !viewer.isVideo() {
		t.Fatal("failed to switch to video inside PTV")
	}
	viewer.videoVolHover = true
	viewer.videoCaptionsOn = true
	scene()

	// Toggle video fullscreen and render!
	viewer.videoFullscreen = true
	scene()
	closePhoto()

	// Render interactive crop.go with 8 handles and live annotations on SDL2!
	oldCapture := captureDesktopScreenFn
	defer func() { captureDesktopScreenFn = oldCapture }()
	captureDesktopScreenFn = func(bool) (*image.NRGBA, error) {
		return image.NewNRGBA(image.Rect(0, 0, W, H)), nil
	}
	startCrop()
	if crop == nil || !crop.osCaptured {
		t.Fatal("startCrop failed in SDL2")
	}
	crop.start = image.Pt(120, 100)
	crop.end = image.Pt(420, 320)
	crop.annotations = []cropAnnotation{
		{kind: cropToolRect, start: image.Pt(140, 120), end: image.Pt(220, 180), col: color.NRGBA{R: 229, G: 57, B: 53, A: 255}},
		{kind: cropToolArrow, start: image.Pt(240, 140), end: image.Pt(340, 220), col: color.NRGBA{R: 229, G: 57, B: 53, A: 255}},
		{kind: cropToolMosaic, start: image.Pt(150, 210), end: image.Pt(250, 280)},
	}
	cropMotion(420, 320, false) // hover SE handle
	scene()
	closeCrop()
}
