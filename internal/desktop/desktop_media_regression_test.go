package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCaptureWithoutZaloHidesVisibleWindowsOnly(t *testing.T) {
	oldWin, oldMain, oldSub := win, mainWinRef, activePaintSub
	oldOrder, oldHidden, oldMin := subWindowOrder, windowHidden, windowMinimized
	oldHide, oldShow, oldFlags := api.HideWindow, api.ShowWindow, api.GetWindowFlags
	defer func() {
		win, mainWinRef, activePaintSub = oldWin, oldMain, oldSub
		subWindowOrder, windowHidden, windowMinimized = oldOrder, oldHidden, oldMin
		api.HideWindow, api.ShowWindow, api.GetWindowFlags = oldHide, oldShow, oldFlags
	}()
	subWindowOrder = []*sdlSubWindow{
		{win: 2, kind: subWinChat}, {win: 3, kind: subWinPhoto},
		{win: 4, kind: subWinChat, hidden: true}, {win: 5, kind: subWinCall, minimized: true},
		{win: 6, kind: subWinChat, closing: true}, {win: 7, kind: subWinChat, hiddenByLock: true},
		{win: 8, kind: subWinCall},
	}
	win, mainWinRef, activePaintSub = 2, 1, subWindowOrder[0]
	windowHidden, windowMinimized = false, false
	var hidden, shown []uintptr
	api.HideWindow = func(w uintptr) { hidden = append(hidden, w) }
	api.ShowWindow = func(w uintptr) { shown = append(shown, w) }
	api.GetWindowFlags = func(w uintptr) uint32 {
		if w == 8 {
			return sdlWindowFlagMinimized
		}
		return 0
	}
	restore, err := hideWindowsForCapture(false)
	if err != nil || restore == nil || !slices.Equal(hidden, []uintptr{2, 3, 1}) || len(shown) != 0 {
		t.Fatalf("hidden=%v shown=%v err=%v", hidden, shown, err)
	}
	restore()
	if !slices.Equal(shown, []uintptr{1, 3, 2}) {
		t.Fatalf("restored %v", shown)
	}
	windowHidden = true
	subWindowOrder = subWindowOrder[2:]
	if restore, err = hideWindowsForCapture(false); err != nil || restore != nil {
		t.Fatal("hidden-to-tray session would be restored")
	}
}

func TestDesktopPickerVirtualCoordinates(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	initSDL(true)
	defer shutdown()
	defer closeCrop()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	main := win
	bounds := image.Rect(-900, -120, 1200, 700)
	pix := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	pix.Pix[pix.PixOffset(125, 140)] = 231
	pix.SetNRGBA(2047, 580, color.NRGBA{R: 111, A: 255})
	pix.SetNRGBA(2048, 580, color.NRGBA{R: 222, A: 255})
	if !openDesktopPicker(bounds, pix) {
		t.Fatal("could not create native picker")
	}
	sub := crop.overlay
	if sub.win == main || sub.dpiScale != 1 || !crop.selection().Empty() {
		t.Fatal("picker is not a separate pixel-accurate surface")
	}
	if len(crop.tiles) != 2 {
		t.Fatalf("unexpected tile count %d", len(crop.tiles))
	}
	crop.monitors = []image.Rectangle{image.Rect(0, 0, 900, 780), image.Rect(900, 120, 2100, 820)}
	crop.selectMonitor(1)
	sub.draw(crop.draw)
	seam := readRendererRectNRGBA(t, sub.renderer, 2047, 580, 2, 1)
	if seam.NRGBAAt(0, 0).R != 111 || seam.NRGBAAt(1, 0).R != 222 {
		t.Fatal("a tile boundary shifted or resampled desktop pixels")
	}
	crop.start, crop.end = image.Point{}, image.Point{}
	mouse := func(kind, x, y int) {
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[:], uint32(kind))
		binary.LittleEndian.PutUint32(ev[8:], sub.windowID)
		ev[16] = 1
		binary.LittleEndian.PutUint32(ev[20:], uint32(x))
		binary.LittleEndian.PutUint32(ev[24:], uint32(y))
		handleSubWindowEvent(sub, ev)
	}
	mouse(0x401, 125, 140)
	mouse(0x400, 530, 460)
	mouse(0x402, 530, 460)
	im, err := crop.compositeSelection()
	if err != nil || im.Bounds().Size() != image.Pt(405, 320) || im.Pix[0] != 231 {
		t.Fatal("captured pixel was rescaled or shifted")
	}
	mouse(0x401, 978, 180)
	mouse(0x400, 1660, 560)
	mouse(0x402, 1660, 560)
	if crop.focusMonitor() != crop.monitors[1] || crop.selection() != image.Rect(978, 180, 1660, 560) {
		t.Fatal("second monitor selection failed")
	}
	mouse(0x401, 1980, 620)
	mouse(0x400, 600, 240)
	mouse(0x402, 600, 240)
	if crop.focusMonitor() != crop.monitors[0] || crop.selection() != image.Rect(600, 240, 1980, 620) {
		t.Fatal("reverse cross-monitor drag moved toolbar away from release point")
	}
	mouse(0x401, 120, 160)
	mouse(0x402, 120, 160)
	if crop.selection() != crop.monitors[0] {
		t.Fatal("single click failed to select the monitor under the pointer")
	}
	crop.keyWithMods('2', true, false)
	if crop.selection() != crop.monitors[1] || crop.focusMonitor() != crop.monitors[1] {
		t.Fatal("Ctrl+2 failed to select the second display")
	}
	var stale [64]byte
	binary.LittleEndian.PutUint32(stale[:], 0x401)
	binary.LittleEndian.PutUint32(stale[8:], mainWindowID())
	stale[16] = 3
	var x, y int
	var dirty bool
	handleLoopEvent(&stale, &x, &y, &dirty)
	if crop == nil || crop.selection() != crop.monitors[1] {
		t.Fatal("stale chat input closed the desktop picker")
	}
	sub.draw(crop.draw)
	sub.present()
	var ev [64]byte
	binary.LittleEndian.PutUint32(ev[:], 0x300)
	ev[20] = 27
	handleSubWindowEvent(sub, ev)
	if crop != nil || !sub.closing || win != main || pix.Pix[pix.PixOffset(125, 140)] != 0 {
		t.Fatal("picker cleanup or renderer restore failed")
	}
}

func TestDesktopFrameAndX11Layout(t *testing.T) {
	displays := []image.Rectangle{image.Rect(-3840, -200, 0, 1960), image.Rect(0, 0, 3840, 2160), image.Rect(3840, 0, 7680, 2160)}
	bounds := displayUnion(displays)
	if bounds.Size() != image.Pt(11520, 2360) || !validDesktopSize(bounds.Size()) ||
		!validDesktopSize(image.Pt(15360, 2160)) || validDesktopSize(image.Pt(16384, 16384)) || validDesktopSize(image.Pt(-1, 1)) {
		t.Fatal("incorrect size limits for virtual desktop")
	}
	sources := x11ShareSources(":1.0", displays)
	if len(sources) != 4 || !strings.Contains(strings.Join(sources[2].args, " "), "-video_size 3840x2160 -i :1.0+3840,200") ||
		!strings.Contains(strings.Join(x11SnapshotArgs(":1.0", bounds), " "), "-draw_mouse 0 -video_size 11520x2360 -i :1.0+0,0 -frames:v 1") {
		t.Fatal("X11 root window coordinates were not translated")
	}
	im := image.NewNRGBA(image.Rect(0, 0, 9, 6))
	im.SetNRGBA(8, 5, color.NRGBA{R: 10, G: 9, B: 7, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	for _, encoded := range []bool{false, true} {
		data := im.Pix
		if encoded {
			data = buf.Bytes()
		}
		dst, err := readDesktopFrame(bytes.NewReader(data), im.Rect.Size(), encoded)
		if err != nil || !bytes.Equal(dst.Pix, im.Pix) {
			t.Fatalf("provider: PNG=%t err=%v", encoded, err)
		}
		for _, invalid := range [][]byte{data[:3], data[:len(data)-1], append(bytes.Clone(data), 0)} {
			if _, err := readDesktopFrame(bytes.NewReader(invalid), im.Rect.Size(), encoded); err == nil {
				t.Error("invalid screenshot accepted")
			}
		}
		if _, err := readDesktopFrame(bytes.NewReader(data), image.Pt(10, 6), encoded); err == nil {
			t.Fatal("stale resolution")
		}
	}
}

func TestScreenVideoUsesFullHD(t *testing.T) {
	ff, err := findFFmpeg()
	if err != nil {
		t.Skip("FFmpeg unavailable")
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe unavailable")
	}
	args := screenVideoArgs([]string{"-f", "lavfi", "-i", "testsrc2=size=1920x1080:rate=24:duration=1"})
	raw, err := mediaCommand(t.Context(), ff, args...).Output()
	if err != nil || len(raw) == 0 {
		t.Fatalf("screen encoder failed: %v", err)
	}
	c := mediaCommand(t.Context(), probe, "-v", "error", "-f", "h264", "-count_frames", "-show_entries", "stream=width,height,nb_read_frames", "-of", "csv=p=0", "pipe:0")
	c.Stdin = bytes.NewReader(raw)
	out, err := c.Output()
	if err != nil || strings.TrimSpace(string(out)) != "1920,1080,24" {
		t.Fatalf("screen metadata %q (%v)", out, err)
	}
	t.Logf("synthetic H.264 desktop: %s", out)
}

func TestScreenAudioConsentAndMicMute(t *testing.T) {
	testSocialState(t)
	b := &mediaBridge{}
	a := &callState{phase: callConnected, video: true, bridge: b}
	a.screenShareAction()
	if sheet == nil || len(sheet.rows) < 3 || a.screenSharing || b.systemAudio.Load() != nil {
		t.Fatal("started without consent")
	}
	if sheet.rows[1].control != sheetControlCheckbox || sheet.rows[1].checked || sheet.rows[2].control != sheetControlRadio || !sheet.rows[2].checked {
		t.Fatal("audio choice must be visible, separate and initially off")
	}
	if runtime.GOOS == "windows" {
		sheet.selectAt(1)
		if !sheet.rows[1].checked || b.systemAudio.Load() != nil || a.screenSharing {
			t.Fatal("checkbox started the stream before confirmation")
		}
	}
	var out bytes.Buffer
	w := shareAudioWriter{b, &out}
	b.connected.Store(true)
	b.screenRunning.Store(true)
	_, cancel := context.WithCancel(t.Context())
	s := &shareAudioStream{cancel: cancel}
	b.systemAudio.Store(s)
	b.muted.Store(true)
	_, _ = w.Write([]byte{99, 0, 77, 0})
	if !bytes.Equal(out.Bytes(), []byte{0, 0, 0, 0}) {
		t.Fatal("muted input leaked before authorization")
	}
	out.Reset()
	b.screenAuthorized.Store(true)
	s.push([]byte{7, 0, 9, 0})
	_, _ = w.Write([]byte{99, 0, 77, 0})
	if !bytes.Equal(out.Bytes(), []byte{7, 0, 9, 0}) {
		t.Fatal("mic mixed despite mute")
	}
	b.muted.Store(false)
	out.Reset()
	s.push([]byte{255, 127})
	_, _ = w.Write([]byte{2, 0})
	if !bytes.Equal(out.Bytes(), []byte{255, 127}) {
		t.Fatal("mix overflow")
	}
	b.stopSystemAudio()
	if b.systemAudio.Load() != nil {
		t.Fatal("loopback retained on stop")
	}
	b.muted.Store(true)
	out.Reset()
	_, _ = w.Write([]byte{11, 0})
	if !bytes.Equal(out.Bytes(), []byte{0, 0}) {
		t.Fatal("stopping system audio exposed the muted mic")
	}
}

func TestSharePickerUnavailableSourceAndStopOnLoss(t *testing.T) {
	testSocialState(t)
	old := activeCall
	defer func() { activeCall = old }()
	b := &mediaBridge{ctx: t.Context()}
	a := &callState{phase: callConnected, video: true, bridge: b, sample: true}
	activeCall = a
	valid := true
	window := screenShareSource{label: "Cửa sổ thử", args: []string{"-i", "hwnd=0x42"}, available: func() bool { return valid }}
	a.openSharePicker([]screenShareSource{{label: "Toàn màn hình"}, window}, true)
	sheet.selectAt(3)
	if sheet.rows[2].checked || !sheet.rows[3].checked || a.screenSharing {
		t.Fatal("radio selection started capture or selected wrong source")
	}
	valid = false
	sheet.commit()
	if sheet == nil || sheet.status == "" || a.screenSharing {
		t.Fatal("unavailable window fell back to desktop")
	}
	valid = true
	sheet.commit()
	if sheet != nil || !a.screenSharing || !strings.Contains(strings.Join(a.screenSource.args, " "), "hwnd=0x42") {
		t.Fatal("lost chosen source")
	}
	a.sample = false
	b.preparedReal.Store(true)
	b.screenRunning.Store(true)
	b.paused.Store(true)
	b.connected.Store(true)
	b.screenFrames = make(chan []byte, 2)
	b.offerScreenPacket(nil, b.screenFrames, []byte{1})
	if len(b.screenFrames) != 0 {
		t.Fatal("emitted screen pixels before consent and signaling")
	}
	b.screenAuthorized.Store(true)
	b.offerScreenPacket(nil, b.screenFrames, []byte{2})
	if len(b.screenFrames) != 1 {
		t.Fatal("authorized stream silent")
	}
	valid = false
	if !a.checkScreenSource(time.Now()) || a.screenSharing || b.screenRunning.Load() || b.screenAuthorized.Load() || !b.paused.Load() || len(b.screenFrames) != 0 {
		t.Fatal("stale window did not stop cleanly")
	}
}

func TestShareMonitorOffsetsAndEmbeddedCancel(t *testing.T) {
	testSocialState(t)
	r := rr(-1600, -100, 1600, 900)
	source := monitorShareSource(1, r)
	if s := strings.Join(source.args, " "); !strings.Contains(s, "-offset_x -1600 -offset_y -100 -video_size 1600x900 -i desktop") {
		t.Fatal(s)
	}
	old, oldForce := activeCall, forceMultiWindowForTest
	defer func() { activeCall, forceMultiWindowForTest = old, oldForce }()
	forceMultiWindowForTest = false
	t.Setenv("SDL_VIDEODRIVER", "dummy")
	a := &callState{sample: true, phase: callConnected, video: true, bridge: &mediaBridge{}}
	activeCall = a
	a.screen = newSheet("Gọi video", nil)
	a.openSharePicker([]screenShareSource{{label: "Toàn màn hình"}}, true)
	if sheet == a.screen {
		t.Fatal("missing picker")
	}
	sheet.key(27, false)
	if sheet == nil || sheet != a.screen || a.screenSharing || a.minimized {
		t.Fatal("cancel did not return to the call")
	}
}
