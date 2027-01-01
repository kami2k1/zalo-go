package desktop

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func (b *mediaBridge) updateRemotePreviewFrame(rgba []byte, w, h int) {
	if b == nil || len(rgba) < w*h*4 {
		return
	}
	tmp := make([]byte, pipPreviewWidth*pipPreviewHeight*4)
	downsampleRGBAForPiP(rgba, w, h, tmp, pipPreviewWidth, pipPreviewHeight, false)
	b.previewMu.Lock()
	b.remotePreviewPix = tmp
	b.remotePreviewW = pipPreviewWidth
	b.remotePreviewH = pipPreviewHeight
	b.remotePreviewGen++
	b.previewMu.Unlock()
}

// Synthetic RGBA frames only. No call session, camera or desktop capture.
func TestCallSharingMiniPiPFramesSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	W, H = 1000, 720
	initSDL(true)
	defer shutdown()
	prevFloating := floatingCallUI
	oldSelf, oldSelfGen := callSelfPipImg, callSelfPipGen
	oldRemote, oldRemoteGen := callMiniPipImg, callMiniPipGen
	oldSelfSource, oldRemoteSource := selfPipSource, remotePipSource
	defer func() {
		floatingCallUI = prevFloating
		callSelfPipImg, callSelfPipGen = oldSelf, oldSelfGen
		callMiniPipImg, callMiniPipGen = oldRemote, oldRemoteGen
		selfPipSource, remotePipSource = oldSelfSource, oldRemoteSource
	}()
	resetFloatingCallDragState()
	type rgb [3]byte
	remote, self := rgb{13, 225, 27}, rgb{229, 15, 23}
	pixels := func(c rgb) []byte {
		return []byte{c[0], c[1], c[2], 255}
	}
	makeCall := func(r, s rgb) *callState {
		b := &mediaBridge{}
		b.updateRemotePreviewFrame(pixels(r), 1, 1)
		b.updateSelfPreviewFrame(pixels(s), 1, 1)
		b.lastRemoteVideoNS.Store(time.Now().UnixNano())
		b.connected.Store(true)
		return &callState{phase: callConnected, bridge: b, name: "Peer", peerID: "55", thread: "u55",
			video: true, since: time.Now(), minimized: true}
	}
	read := func(a *callState) rgb {
		t.Helper()
		g := minimizedCallBarGeometry(a)
		fill(0, 0, W, H, 0x222222)
		drawFloatingMinimizedCallBar(a)
		// Between the timer, avatar and bottom strip, with no overlaid text.
		r := rr(int(g.card.X)+55, int(g.card.Y)+82, 1, 1)
		var p [4]byte
		check(api.RenderReadPixels(renderer, &r, rgba32, &p[0], 4))
		return rgb{p[0], p[1], p[2]}
	}
	a := makeCall(remote, self)
	if c := read(a); c != remote {
		t.Fatalf("ordinary video did not render remote pixels, got %v", c)
	}
	a.remoteCamOff, a.remoteScreenShare = true, true
	if c := read(a); c != remote {
		t.Errorf("camera-off hid an active remote share, got %v", c)
	}
	a.video = false
	if c := read(a); c != remote {
		t.Errorf("audio call receiving a screen showed the wrong source, got %v", c)
	}
	a.video = true
	a.remoteScreenShare = false
	if c := read(a); c != self {
		t.Errorf("stopped share exposed a stale remote frame, got %v", c)
	}
	a.remoteScreenShare = true
	a.bridge.lastRemoteVideoNS.Store(0)
	if c := read(a); c == remote || c == self {
		t.Errorf("share with no decoded video timestamp reused old pixels %v", c)
	}
	a.bridge.lastRemoteVideoNS.Store(time.Now().Add(-4 * time.Second).UnixNano())
	if c := read(a); c == remote || c == self {
		t.Errorf("stale share exposed an old screen or the local camera, got %v", c)
	}
	a.bridge.lastRemoteVideoNS.Store(time.Now().UnixNano())
	a.phase, a.remoteHold = callHeld, true
	if c := read(a); c == remote || c == self {
		t.Errorf("held call still shows media pixels, got %v", c)
	}
	// Per-session decoders both count their first frame as 1. Neither
	// the cached CPU image nor the SDL texture may survive that collision.
	b := makeCall(self, remote)
	if c := read(b); c != self {
		t.Errorf("frame from the previous conversation leaked to remote PiP, got %v", c)
	}
	b.remoteCamOff = true
	if c := read(b); c != remote {
		t.Errorf("frame from the previous camera leaked to local PiP, got %v", c)
	}
	b.bridge.paused.Store(true)
	if c := read(b); c == remote || c == self {
		t.Errorf("both cameras are off but PiP still showed media pixels %v", c)
	}
	b.remoteScreenShare = true
	b.bridge.previewMu.Lock()
	b.bridge.remotePreviewPix = nil
	b.bridge.previewMu.Unlock()
	b.bridge.surface = newVideoSurface()
	defer b.bridge.surface.destroy()
	buf := make([]byte, videoBytes)
	for i := 0; i < len(buf); i += 4 {
		buf[i], buf[i+1], buf[i+2], buf[i+3] = self[0], self[1], self[2], 255
	}
	if !b.bridge.surface.setPoster(buf) || !b.bridge.surface.collect() || read(b) != self {
		t.Error("remote share with a surface but no small preview was lost")
	}
	b.remoteScreenShare = false
	if c := read(b); c == self {
		t.Error("stopped share retained its last SDL texture in PiP")
	}
	// In a group the member state can be the only camera/share update.
	b.remoteCamOff, b.isGroup = false, true
	b.participants = []callParticipant{
		{ID: "1", IsSelf: true, State: "connected", CamOff: true},
		{ID: "55", State: "connected", CamOff: true, SharingScreen: true},
	}
	if c := read(b); c != self {
		t.Errorf("group screen disappeared with its sender's camera off: %v", c)
	}
	b.participants[1].SharingScreen = false
	if c := read(b); c == self {
		t.Error("group PiP kept the last screen when no participant was transmitting video")
	}
}
