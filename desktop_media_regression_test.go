package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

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
	if !openDesktopPicker(bounds, pix) {
		t.Fatal("could not create native picker")
	}
	sub := crop.overlay
	if sub.win == main || sub.dpiScale != 1 || !crop.selection().Empty() {
		t.Fatal("picker is not a separate pixel-accurate surface")
	}
	crop.monitors = []image.Rectangle{image.Rect(0, 0, 900, 780), image.Rect(900, 120, 2100, 820)}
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
	var stale [64]byte
	binary.LittleEndian.PutUint32(stale[:], 0x401)
	binary.LittleEndian.PutUint32(stale[8:], mainWindowID())
	stale[16] = 3
	var x, y int
	var dirty bool
	handleLoopEvent(&stale, &x, &y, &dirty)
	if crop == nil || crop.selection() != image.Rect(978, 180, 1660, 560) {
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
	var out bytes.Buffer
	w := shareAudioWriter{b, &out}
	b.connected.Store(true)
	b.screenRunning.Store(true)
	_, cancel := context.WithCancel(t.Context())
	s := &shareAudioStream{cancel: cancel}
	b.systemAudio.Store(s)
	b.muted.Store(true)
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
}
