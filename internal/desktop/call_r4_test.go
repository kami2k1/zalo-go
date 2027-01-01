package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

type r4VideoToggleSession struct {
	*mockCallSession
	mu          sync.Mutex
	videoStates []bool
}

func newR4VideoToggleSession(callID int) *r4VideoToggleSession {
	return &r4VideoToggleSession{mockCallSession: newMockCallSession(callID)}
}

func (s *r4VideoToggleSession) SetVideoEnabled(on bool) {
	s.mu.Lock()
	s.videoStates = append(s.videoStates, on)
	s.mu.Unlock()
}

func (s *r4VideoToggleSession) lastVideoEnabled() (bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.videoStates) == 0 {
		return false, false
	}
	return s.videoStates[len(s.videoStates)-1], true
}

func (s *r4VideoToggleSession) history() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]bool, len(s.videoStates))
	copy(out, s.videoStates)
	return out
}

type r4MockCallTransport struct {
	*mockCallTransport
	dialSess   callMediaSession
	acceptSess callMediaSession
}

func (m *r4MockCallTransport) DialMediaCall(ctx context.Context, cfg zalo.MediaCallConfig) (callMediaSession, error) {
	if _, err := m.mockCallTransport.DialMediaCall(ctx, cfg); err != nil {
		return nil, err
	}
	if m.dialSess != nil {
		return m.dialSess, nil
	}
	return m.mockCallTransport.dialSession, nil
}

func (m *r4MockCallTransport) AcceptMediaCall(ctx context.Context, ic *zalo.IncomingCall, cfg zalo.MediaCallConfig) (callMediaSession, error) {
	if _, err := m.mockCallTransport.AcceptMediaCall(ctx, ic, cfg); err != nil {
		return nil, err
	}
	if m.acceptSess != nil {
		return m.acceptSess, nil
	}
	return m.mockCallTransport.acceptSession, nil
}

func setupR4CallEnv(t *testing.T, tr *r4MockCallTransport) (*network, func()) {
	t.Helper()
	n, cleanup := setupMockCallEnv(t, tr.mockCallTransport, nil)
	callTransportFactory = func(*zalo.Client) callTransport { return tr }
	return n, cleanup
}

func waitR4Cond(t *testing.T, desc string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if online != nil {
			online.tickCalls()
		}
		tickCall()
		if onSDLThread() {
			drainSDLQueue()
		}
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestCallR4CameraToggleRuntimeMatrix(t *testing.T) {
	exe, err := findFFmpeg()
	if err != nil {
		t.Skipf("ffmpeg unavailable for real mediaBridge runtime test: %v", err)
	}

	origCamFn := cameraSourceWithNameFn
	origPrepareFn := callMediaPrepareFn
	t.Cleanup(func() {
		cameraSourceWithNameFn = origCamFn
		callMediaPrepareFn = origPrepareFn
		if activeCall != nil {
			activeCall.hangup()
		}
		dismissAfterCall()
	})

	makeVideoOnlyPrepare := func() func(*mediaBridge, *zalo.MediaCallConfig) error {
		return func(b *mediaBridge, cfg *zalo.MediaCallConfig) error {
			b.ctx, b.stop = context.WithCancel(context.Background())
			b.ffmpegExe = exe
			b.ensureVideoChannels(cfg)
			b.paused.Store(cfg.StartCameraPaused)
			var cam []string
			if cfg.IsVideo {
				var camName string
				var camErr error
				cam, camName, camErr = cameraSourceWithNameFn(b.ctx, exe)
				if camErr != nil {
					if !cfg.StartCameraPaused || errors.Is(camErr, context.Canceled) {
						return camErr
					}
					cam = nil
				} else {
					b.setActiveCamera(camName)
				}
				if err := b.cameraStreamInto(exe, cam, b.videoOut); err != nil {
					return err
				}
				b.videoMu.Lock()
				b.videoStarted = true
				b.videoMu.Unlock()
			}
			b.preparedReal.Store(true)
			b.connected.Store(true)
			return nil
		}
	}

	// -------------------------------------------------------------------------
	// Case A: StartCameraPaused ("Trả lời không mở camera") -> ON -> OFF -> ON -> OFF
	// with real FFmpeg lavfi fake camera pipeline + videoToggleMediaSession + 12006 conf.
	// -------------------------------------------------------------------------
	t.Run("StartCameraPaused_FullToggleCycle_RealFFmpeg", func(t *testing.T) {
		cameraSourceWithNameFn = func(ctx context.Context, _ string) ([]string, string, error) {
			return []string{"-re", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=20"}, "Mock Physical Cam", nil
		}

		trBase := newMockCallTransport("10001")
		sess := newR4VideoToggleSession(95101)
		tr := &r4MockCallTransport{mockCallTransport: trBase, acceptSess: sess}
		n, _ := setupR4CallEnv(t, tr)

		callMediaPrepareFn = makeVideoOnlyPrepare()

		// Incoming video offer accepted with "Trả lời không mở camera" (StartCameraPaused=true).
		n.callSignals <- event.CallSignal{
			Action: "request",
			Data:   []byte(`{"callId":95101,"uidN":"20001","callType":1}`),
		}
		if !n.tickCalls() || n.offer == nil {
			t.Fatal("expected incoming video offer")
		}
		if !n.acceptIncomingOfferOpts(n.offer, true, true) {
			t.Fatal("acceptIncomingOfferOpts(withVideo=true, startCameraPaused=true) failed")
		}
		waitR4Cond(t, "session attached", 5*time.Second, func() bool {
			return activeCall != nil && activeCall.session != nil
		})
		sess.triggerAnswered()
		waitR4Cond(t, "call connected", 5*time.Second, func() bool {
			return activeCall != nil && activeCall.phase == callConnected
		})

		// Initially paused: 0 camera ffmpeg processes, SetVideoEnabled(false), no self preview!
		if !activeCall.bridge.paused.Load() {
			t.Fatal("expected camera initially paused after StartCameraPaused accept")
		}
		if got, ok := sess.lastVideoEnabled(); !ok || got {
			t.Fatalf("expected initial SetVideoEnabled(false), got ok=%v on=%v hist=%v", ok, got, sess.history())
		}
		if procs := activeMediaProcs.Load(); procs != 0 {
			t.Fatalf("expected 0 active camera ffmpeg procs while StartCameraPaused, got %d", procs)
		}
		if _, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0); ok {
			t.Fatal("expected no self preview frame while StartCameraPaused")
		}
		waitR4Cond(t, "initial 12006 GetInfo isOnCam=0", 3*time.Second, func() bool {
			p, ok := trBase.last("GetInfo")
			return ok && p["isOnCam"] == 0
		})

		// Toggle 1: OFF -> ON (must lazily spawn FFmpeg camera, produce H.264 & preview, signal isOnCam=1).
		activeCall.pauseCamera()
		if activeCall.bridge.paused.Load() {
			t.Fatal("expected camera ON after first pauseCamera() toggle")
		}
		if got, ok := sess.lastVideoEnabled(); !ok || !got {
			t.Fatalf("expected SetVideoEnabled(true) after cam ON, got ok=%v on=%v", ok, got)
		}
		waitR4Cond(t, "12006 GetInfo isOnCam=1", 3*time.Second, func() bool {
			p, ok := trBase.last("GetInfo")
			return ok && p["isOnCam"] == 1
		})
		// Drain real H.264 packets from bridge.videoOut AND wait for live self preview pixels.
		gotPacket := false
		waitR4Cond(t, "real H.264 packet & self preview frame on cam ON", 8*time.Second, func() bool {
			select {
			case pkt := <-activeCall.bridge.videoOut:
				if len(pkt) > 0 {
					gotPacket = true
				}
			default:
			}
			img, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0)
			return gotPacket && ok && img != nil && len(img.Pix) > 0
		})

		// Toggle 2: ON -> OFF (must kill FFmpeg camera, wipe self preview & surface, signal isOnCam=0).
		activeCall.pauseCamera()
		if !activeCall.bridge.paused.Load() {
			t.Fatal("expected camera OFF after second pauseCamera() toggle")
		}
		if got, ok := sess.lastVideoEnabled(); !ok || got {
			t.Fatalf("expected SetVideoEnabled(false) after cam OFF, got ok=%v on=%v", ok, got)
		}
		if _, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0); ok {
			t.Fatal("stale self preview remained readable immediately after cam OFF")
		}
		waitR4Cond(t, "12006 GetInfo isOnCam=0 after cam OFF", 3*time.Second, func() bool {
			p, ok := trBase.last("GetInfo")
			return ok && p["isOnCam"] == 0
		})
		waitR4Cond(t, "camera ffmpeg proc stopped after cam OFF", 5*time.Second, func() bool {
			return activeMediaProcs.Load() == 0
		})
		// Verify late dying decoder frames NEVER repopulate selfPreviewPix after cam OFF.
		time.Sleep(150 * time.Millisecond)
		if _, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0); ok {
			t.Fatal("dying decoder repopulated self preview after cam OFF")
		}

		// Toggle 3: OFF -> ON again (must cleanly re-open FFmpeg and stream fresh preview frames!).
		activeCall.pauseCamera()
		if activeCall.bridge.paused.Load() {
			t.Fatal("expected camera ON after third pauseCamera() toggle")
		}
		if got, ok := sess.lastVideoEnabled(); !ok || !got {
			t.Fatalf("expected SetVideoEnabled(true) on second cam ON, got ok=%v on=%v", ok, got)
		}
		gotPacket2 := false
		waitR4Cond(t, "fresh H.264 & preview frame after re-enabling camera", 8*time.Second, func() bool {
			select {
			case pkt := <-activeCall.bridge.videoOut:
				if len(pkt) > 0 {
					gotPacket2 = true
				}
			default:
			}
			img, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0)
			return gotPacket2 && ok && img != nil && len(img.Pix) > 0
		})

		// Toggle 4: ON -> OFF + hangup -> zero leaked ffmpeg processes!
		activeCall.pauseCamera()
		activeCall.hangup()
		waitR4Cond(t, "all ffmpeg procs exited cleanly", 5*time.Second, func() bool {
			return activeMediaProcs.Load() == 0
		})
	})

	// -------------------------------------------------------------------------
	// Case B: StartCameraPaused on a PC with 0 cameras (no abort + graceful warning on cam ON).
	// -------------------------------------------------------------------------
	t.Run("StartCameraPaused_NoCamera_GracefulWarning", func(t *testing.T) {
		cameraSourceWithNameFn = func(ctx context.Context, _ string) ([]string, string, error) {
			return nil, "", ErrCameraUnavailable
		}

		trBase := newMockCallTransport("10001")
		sess := newR4VideoToggleSession(95102)
		tr := &r4MockCallTransport{mockCallTransport: trBase, acceptSess: sess}
		n, _ := setupR4CallEnv(t, tr)

		callMediaPrepareFn = makeVideoOnlyPrepare()

		n.callSignals <- event.CallSignal{
			Action: "request",
			Data:   []byte(`{"callId":95102,"uidN":"20001","callType":1}`),
		}
		if !n.tickCalls() || n.offer == nil {
			t.Fatal("expected incoming video offer")
		}
		if !n.acceptIncomingOfferOpts(n.offer, true, true) {
			t.Fatal("acceptIncomingOfferOpts should succeed with 0 cameras when StartCameraPaused=true")
		}
		waitR4Cond(t, "call connected with 0 cameras", 5*time.Second, func() bool {
			if activeCall != nil && activeCall.session != nil {
				sess.triggerAnswered()
			}
			return activeCall != nil && activeCall.phase == callConnected
		})

		// User clicks Camera ON with 0 cameras: must NOT kill the call; must re-pause cleanly and warn!
		activeCall.pauseCamera()
		waitR4Cond(t, "camera auto-repaused with warning without killing call", 5*time.Second, func() bool {
			if activeCall == nil || activeCall.phase != callConnected {
				return false
			}
			activeCall.mu.Lock()
			warn := activeCall.warning
			activeCall.mu.Unlock()
			return activeCall.bridge.paused.Load() && warn != ""
		})
		select {
		case <-activeCall.bridge.failed:
			t.Fatal("camera open failure during StartCameraPaused resume must NOT fail/kill the active call")
		default:
		}
		activeCall.hangup()
	})

	// -------------------------------------------------------------------------
	// Case C: Virtual camera (VTubeStudioCam #7FFF00 standby) + cam-off clears placeholder
	// + transient reopen error retries and recovers cleanly.
	// -------------------------------------------------------------------------
	t.Run("VirtualCamPlaceholder_ClearOnOff_AndRetryReopen", func(t *testing.T) {
		var attempts atomic.Int32
		cameraSourceWithNameFn = func(ctx context.Context, _ string) ([]string, string, error) {
			n := attempts.Add(1)
			if n == 1 {
				// First open: UnityCapture #7FFF00 neon-green standby screen on VTubeStudioCam.
				return []string{"-re", "-f", "lavfi", "-i", "color=c=0x7FFF00:s=320x240:r=20"}, "VTubeStudioCam", nil
			}
			// Subsequent opens: real testsrc feed.
			return []string{"-re", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=20"}, "VTubeStudioCam", nil
		}

		trBase := newMockCallTransport("10001")
		sess := newR4VideoToggleSession(95103)
		tr := &r4MockCallTransport{mockCallTransport: trBase, dialSess: sess}
		setupR4CallEnv(t, tr)

		callMediaPrepareFn = makeVideoOnlyPrepare()

		beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: true}, nil)
		waitR4Cond(t, "virtual cam call connected", 5*time.Second, func() bool {
			if activeCall != nil && activeCall.session != nil {
				sess.triggerAnswered()
			}
			return activeCall != nil && activeCall.phase == callConnected
		})

		waitR4Cond(t, "VTubeStudioCam placeholder detected", 8*time.Second, func() bool {
			ph, _ := activeCall.bridge.isSelfCamPlaceholder()
			return ph
		})

		// Turning camera OFF MUST immediately clear selfCamPlaceholder and stop capture!
		activeCall.pauseCamera()
		if ph, _ := activeCall.bridge.isSelfCamPlaceholder(); ph {
			t.Fatal("expected selfCamPlaceholder cleared immediately on cam OFF")
		}
		if !activeCall.bridge.paused.Load() {
			t.Fatal("expected paused=true after virtual cam OFF")
		}
		waitR4Cond(t, "virtual cam ffmpeg proc stopped", 5*time.Second, func() bool {
			return activeMediaProcs.Load() == 0
		})

		// Turn camera back ON -> verify virtual cam cleanly re-opens & re-detects placeholder!
		activeCall.pauseCamera()
		waitR4Cond(t, "virtual cam reopened and placeholder re-detected", 8*time.Second, func() bool {
			ph, _ := activeCall.bridge.isSelfCamPlaceholder()
			return !activeCall.bridge.paused.Load() && ph
		})
		// Hot-swap to a live feed (simulating user switching camera or VTube Studio starting)
		// and verify real frames populate selfPreviewPix and clear placeholder!
		if !activeCall.bridge.hotSwapCamera() {
			t.Fatal("hotSwapCamera returned false")
		}
		waitR4Cond(t, "live feed after virtual cam hotSwap", 8*time.Second, func() bool {
			ph, _ := activeCall.bridge.isSelfCamPlaceholder()
			img, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0)
			return !ph && ok && img != nil && len(img.Pix) > 0
		})
		activeCall.hangup()
		waitR4Cond(t, "virtual cam procs cleaned up", 5*time.Second, func() bool {
			return activeMediaProcs.Load() == 0
		})
	})

	// -------------------------------------------------------------------------
	// Case D: Dialing cam-off before connect + screen-share stop while cam paused + group videostate.
	// -------------------------------------------------------------------------
	t.Run("DialingCamOff_ScreenShareStop_GroupVideoState", func(t *testing.T) {
		trBase := newMockCallTransport("10001")
		sess := newR4VideoToggleSession(95104)
		tr := &r4MockCallTransport{mockCallTransport: trBase, dialSess: sess}
		setupR4CallEnv(t, tr)

		// Dial outgoing video call; toggle cam OFF while still dialing (before Answered!).
		beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: true}, nil)
		waitR4Cond(t, "dialing video call session attached", 5*time.Second, func() bool {
			return activeCall != nil && activeCall.session != nil
		})
		activeCall.pauseCamera()
		if !activeCall.bridge.paused.Load() {
			t.Fatal("expected paused=true while dialing")
		}
		// Now peer answers -> on connect, VideoEnabled MUST remain false & CallMediaState MUST sync isOnCam=0!
		sess.triggerAnswered()
		waitR4Cond(t, "dialing call connected with cam OFF", 5*time.Second, func() bool {
			return activeCall != nil && activeCall.phase == callConnected
		})
		if got, ok := sess.lastVideoEnabled(); !ok || got {
			t.Fatalf("expected SetVideoEnabled(false) preserved across connect, got ok=%v on=%v hist=%v", ok, got, sess.history())
		}
		waitR4Cond(t, "12006 GetInfo isOnCam=0 synced on connect", 3*time.Second, func() bool {
			p, ok := trBase.last("GetInfo")
			return ok && p["isOnCam"] == 0
		})

		// Screen share enable -> disable while camera is paused MUST keep camera paused & VideoEnabled=false!
		if err := activeCall.setScreenShare(true); err != nil {
			t.Fatalf("setScreenShare(true): %v", err)
		}
		if got, ok := sess.lastVideoEnabled(); !ok || !got {
			t.Fatalf("expected SetVideoEnabled(true) during screen share, got ok=%v on=%v", ok, got)
		}
		if err := activeCall.setScreenShare(false); err != nil {
			t.Fatalf("setScreenShare(false): %v", err)
		}
		if !activeCall.bridge.paused.Load() {
			t.Fatal("stopping screen share must NOT unpause a paused camera")
		}
		if got, ok := sess.lastVideoEnabled(); !ok || got {
			t.Fatalf("expected SetVideoEnabled(false) after stopping screen share with paused camera, got ok=%v on=%v", ok, got)
		}
		activeCall.hangup()

		// Group call videostate 0 -> 1 -> 0 verification.
		grpSess := newR4VideoToggleSession(95105)
		tr.dialSess = grpSess
		beginCall("Nhóm R4", zalo.MediaCallConfig{
			GroupID:  "g95105",
			IsVideo:  true,
			Invitees: []model.ID{"20001", "20002"},
		}, nil)
		waitR4Cond(t, "group call connected", 5*time.Second, func() bool {
			if activeCall != nil && activeCall.session != nil {
				grpSess.triggerAnswered()
			}
			return activeCall != nil && activeCall.phase == callConnected
		})
		activeCall.pauseCamera()
		waitR4Cond(t, "group videostate=0", 3*time.Second, func() bool {
			p, ok := trBase.last("GroupCallBroadcast")
			return ok && p["videostate"] == 0
		})
		activeCall.pauseCamera()
		waitR4Cond(t, "group videostate=1", 3*time.Second, func() bool {
			p, ok := trBase.last("GroupCallBroadcast")
			return ok && p["videostate"] == 1
		})
		activeCall.hangup()
	})
}

func makeR4SyntheticPortraitRGBA(w, h int, topRGB, botRGB, headRGB, shirtRGB [3]byte) []byte {
	buf := make([]byte, w*h*4)
	cx, headY := float64(w)*0.5, float64(h)*0.36
	headR := float64(min(w, h)) * 0.16
	bodyY := float64(h) * 0.90
	bodyRX, bodyRY := float64(w)*0.28, float64(h)*0.36
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(1, h-1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(1, w-1))
			r := uint8(float64(topRGB[0])*(1-ty) + float64(botRGB[0])*ty + 18*tx)
			g := uint8(float64(topRGB[1])*(1-ty) + float64(botRGB[1])*ty)
			b := uint8(float64(topRGB[2])*(1-ty) + float64(botRGB[2])*ty)
			dx, dy := float64(x)-cx, float64(y)-headY
			if dx*dx+dy*dy <= headR*headR {
				r, g, b = headRGB[0], headRGB[1], headRGB[2]
			} else {
				bx := (float64(x) - cx) / bodyRX
				by := (float64(y) - bodyY) / bodyRY
				if bx*bx+by*by <= 1.0 {
					r, g, b = shirtRGB[0], shirtRGB[1], shirtRGB[2]
				}
			}
			off := (y*w + x) * 4
			buf[off], buf[off+1], buf[off+2], buf[off+3] = r, g, b, 255
		}
	}
	return buf
}

func readRendererRectNRGBA(t *testing.T, targetRend uintptr, x, y, w, h int) *image.NRGBA {
	t.Helper()
	if targetRend == 0 || api.RenderReadPixels == nil {
		t.Fatal("SDL_RenderReadPixels unavailable")
	}
	pix := make([]byte, w*h*4)
	src := rr(x, y, w, h)
	if rc := api.RenderReadPixels(targetRend, &src, rgba32, &pix[0], int32(w*4)); rc != 0 {
		t.Fatalf("SDL_RenderReadPixels(%d,%d,%d,%d) failed rc=%d", x, y, w, h, rc)
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	copy(im.Pix, pix)
	return im
}

func saveProofPNG(t *testing.T, im *image.NRGBA, outPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(outPath), err)
	}
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, im); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
}

func assertNoBlackEdgeStrips(t *testing.T, im *image.NRGBA, label string) {
	t.Helper()
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	// Check rightmost 32px column band (mid-stage) is NOT pure unrendered black (0,0,0).
	rightPureBlack := 0
	rightTotal := 0
	for y := h / 4; y < (h*3)/4; y += 4 {
		for x := max(0, w-32); x < w; x += 4 {
			c := im.NRGBAAt(x, y)
			rightTotal++
			if c.R == 0 && c.G == 0 && c.B == 0 {
				rightPureBlack++
			}
		}
	}
	if rightTotal > 0 && rightPureBlack == rightTotal {
		t.Fatalf("%s has pure-black strip on right edge (last 32px of %dx%d all rgb(0,0,0))", label, w, h)
	}
	// Check bottommost 24px band is NOT pure unrendered black (0,0,0) (bar is #0A0A0A = rgb(10,10,10)).
	botPureBlack := 0
	botTotal := 0
	for y := max(0, h-24); y < h; y += 3 {
		for x := 24; x < w-24; x += 8 {
			c := im.NRGBAAt(x, y)
			botTotal++
			if c.R == 0 && c.G == 0 && c.B == 0 {
				botPureBlack++
			}
		}
	}
	if botTotal > 0 && botPureBlack == botTotal {
		t.Fatalf("%s has pure-black strip on bottom edge (last 24px of %dx%d all rgb(0,0,0))", label, w, h)
	}
}

func makeSubWinMouseDownEvent(windowID uint32, lx, ly int, sub *sdlSubWindow) [64]byte {
	var ev [64]byte
	px := logicalToSubWindowPx(sub, lx)
	py := logicalToSubWindowPx(sub, ly)
	binary.LittleEndian.PutUint32(ev[0:4], 0x401) // SDL_MOUSEBUTTONDOWN
	binary.LittleEndian.PutUint32(ev[8:12], windowID)
	ev[16] = 1 // SDL_BUTTON_LEFT
	ev[17] = 1 // SDL_PRESSED
	ev[18] = 1 // clicks = 1
	binary.LittleEndian.PutUint32(ev[20:24], uint32(int32(px)))
	binary.LittleEndian.PutUint32(ev[24:28], uint32(int32(py)))
	return ev
}

func TestVideoCallInitialSizesByDisplay(t *testing.T) {
	for _, tc := range []struct{ w, h, wantW, wantH int }{
		{1920, 1040, 960, 540}, {2560, 1400, 1280, 720}, {1024, 748, 640, 360},
		{1440, 800, 720, 405}, {2560, 450, 800, 450}, {520, 720, 520, 360},
	} {
		if w, h := videoCallWindowSize(tc.w, tc.h); w != tc.wantW || h != tc.wantH {
			t.Fatalf("%dx%d display: got %dx%d, want %dx%d", tc.w, tc.h, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestCallR4DetachedSDL2WindowsAndProofPNGs(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("set TEST_GPU=1 to run real detached SDL2 Call & Incoming Call window verification")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	resetMultiWinTestState(t)
	initSDL(true)
	forceMultiWindowForTest = true
	subWindowHiddenForTest = true

	defer func() {
		if activeCall != nil {
			activeCall.hangup()
		}
		dismissAfterCall()
		closeIncomingCallSubWindow()
		closeCallSubWindow()
		destroyAllSubWindows()
		forceMultiWindowForTest = false
		subWindowHiddenForTest = false
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Errorf("SDL texture leak after detached call windows teardown: sdlTexAlive=%d, want 0", alive)
		}
	}()

	testSampleSocial(t)
	resetFloatingCallDragState()
	dismissAfterCall()

	proofDir := `E:\tmp\windows\swarm-tmp\r4-call`

	trBase := newMockCallTransport("10001")
	voiceSess := newR4VideoToggleSession(95201)
	tr := &r4MockCallTransport{mockCallTransport: trBase, dialSess: voiceSess}
	n, _ := setupR4CallEnv(t, tr)

	// =========================================================================
	// 1. Real Detached 452x695 Voice Call OS Window -> r4-call-voice.png
	// =========================================================================
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	waitR4Cond(t, "voice call connected", 5*time.Second, func() bool {
		if activeCall != nil && activeCall.session != nil {
			voiceSess.triggerAnswered()
		}
		return activeCall != nil && activeCall.phase == callConnected
	})
	if callSubWin == nil || callSubWin.closing || callSubWin.renderer == 0 {
		t.Fatal("expected REAL detached callSubWin OS window for 1-1 voice call")
	}
	var vrw, vrh int32
	if api.GetRendererOutputSize(callSubWin.renderer, &vrw, &vrh) != 0 || vrw <= 0 || vrh <= 0 {
		t.Fatalf("GetRendererOutputSize failed on detached voice callSubWin: %dx%d", vrw, vrh)
	}
	wantVoiceW := int(math.Ceil(float64(vrw) / normalizeDPIScale(callSubWin.dpiScale)))
	wantVoiceH := int(math.Ceil(float64(vrh) / normalizeDPIScale(callSubWin.dpiScale)))
	if callSubWin.w != wantVoiceW || callSubWin.h != wantVoiceH {
		t.Fatalf("detached voice callSubWin logical size (%d,%d) != renderer output logical (%d,%d)",
			callSubWin.w, callSubWin.h, wantVoiceW, wantVoiceH)
	}
	_, _, voiceW, voiceH, _, _ := computeCallInitialBoundsFor(activeCall, callSubWin.openerWinID)
	if callSubWin.w != voiceW || callSubWin.h != voiceH {
		t.Fatalf("detached voice callSubWin size=(%d,%d), want (%d,%d)",
			callSubWin.w, callSubWin.h, voiceW, voiceH)
	}
	callSubWin.dirty = true
	renderAllDirtySubWindows()
	voiceImg := readRendererRectNRGBA(t, callSubWin.renderer, 0, 0, int(vrw), int(vrh))
	assertNoBlackEdgeStrips(t, voiceImg, "r4-call-voice.png")
	saveProofPNG(t, voiceImg, filepath.Join(proofDir, "r4-call-voice.png"))

	// Verify bottom bar reaches bottom pixel row (no black gap below bar!).
	botBarC := voiceImg.NRGBAAt(20, int(vrh)-4)
	if absInt(int(botBarC.R)-0x0a) > 4 || absInt(int(botBarC.G)-0x0a) > 4 || absInt(int(botBarC.B)-0x0a) > 4 {
		t.Fatalf("detached voice bottom bar at bottom edge expected #0A0A0A, got rgb(%d,%d,%d)", botBarC.R, botBarC.G, botBarC.B)
	}

	// Verify upgrading an existing portrait 452x695 detached voice OS window to video
	// resizes the OS window to the monitor-specific video size with matching renderer output and 0 black strips!
	if err := activeCall.upgradeToVideo(); err != nil {
		t.Fatalf("upgradeToVideo on detached voice callSubWin failed: %v", err)
	}
	_, _, videoW, videoH, _, _ := computeCallInitialBoundsFor(activeCall, callSubWin.openerWinID)
	if callSubWin.w != videoW || callSubWin.h != videoH {
		t.Fatalf("upgraded detached callSubWin size=(%d,%d), want (%d,%d)",
			callSubWin.w, callSubWin.h, videoW, videoH)
	}
	var upRW, upRH int32
	if api.GetRendererOutputSize(callSubWin.renderer, &upRW, &upRH) != 0 || upRW <= 0 || upRH <= 0 {
		t.Fatalf("GetRendererOutputSize failed after voice->video upgrade: %dx%d", upRW, upRH)
	}
	callSubWin.dirty = true
	renderAllDirtySubWindows()
	upImg := readRendererRectNRGBA(t, callSubWin.renderer, 0, 0, int(upRW), int(upRH))
	assertNoBlackEdgeStrips(t, upImg, "upgraded-voice-to-video")

	// =========================================================================
	// 2. Real Detached Landscape Video Call OS Window (Cam ON + Muted Mic PTT Toast)
	//    -> r4-call-video-cam-on.png
	// =========================================================================
	activeCall.hangup()
	dismissAfterCall()

	vidSess := newR4VideoToggleSession(95202)
	tr.dialSess = vidSess
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: true}, nil)
	waitR4Cond(t, "video call connected", 5*time.Second, func() bool {
		if activeCall != nil && activeCall.session != nil {
			vidSess.triggerAnswered()
		}
		return activeCall != nil && activeCall.phase == callConnected
	})
	if callSubWin == nil || callSubWin.closing || callSubWin.renderer == 0 {
		t.Fatal("expected REAL detached callSubWin OS window for 1-1 video call")
	}
	var rw, rh int32
	if api.GetRendererOutputSize(callSubWin.renderer, &rw, &rh) != 0 || rw <= 0 || rh <= 0 {
		t.Fatalf("GetRendererOutputSize failed on detached video callSubWin: %dx%d", rw, rh)
	}
	if callSubWin.w != videoW || callSubWin.h != videoH {
		t.Fatalf("detached video callSubWin size=(%d,%d), want (%d,%d)",
			callSubWin.w, callSubWin.h, videoW, videoH)
	}

	// Inject vivid synthetic remote & self camera frames into the real mediaBridge surfaces.
	if activeCall.bridge.surface == nil {
		activeCall.bridge.surface = newVideoSurface()
	}
	if activeCall.bridge.selfSurface == nil {
		activeCall.bridge.selfSurface = newVideoSurface()
	}
	remoteRGBA := makeR4SyntheticPortraitRGBA(videoWidth, videoHeight, [3]byte{22, 74, 118}, [3]byte{28, 48, 128}, [3]byte{188, 178, 168}, [3]byte{48, 88, 146})
	selfRGBA := makeR4SyntheticPortraitRGBA(videoWidth, videoHeight, [3]byte{185, 58, 92}, [3]byte{46, 134, 118}, [3]byte{224, 186, 162}, [3]byte{56, 116, 206})
	activeCall.bridge.surface.setPoster(remoteRGBA)
	activeCall.bridge.lastRemoteVideoNS.Store(time.Now().UnixNano())
	activeCall.bridge.selfSurface.setPoster(selfRGBA)
	activeCall.bridge.updateSelfPreviewFrame(selfRGBA, videoWidth, videoHeight)

	// Mute mic so the muted-mic PTT toast is visible AND verify 0 overlaps!
	activeCall.muteMic()
	activeCall.update()

	// Check overlap at the actual detached window dimensions:
	withRenderTarget(callSubWin, func() {
		bx, by, bw, bh := activeCall.bounds()
		if bx != 0 || by != 0 || bw != callSubWin.w || bh != callSubWin.h {
			t.Fatalf("detached callState.bounds()=(%d,%d,%d,%d), want (0,0,%d,%d)", bx, by, bw, bh, callSubWin.w, callSubWin.h)
		}
		stageY, stageH := by, bh-callBottomBarH
		px, py, pw, ph := activeCall.selfPipRect(bx, stageY, bw, stageH)
		pipRect := rr(px, py, pw, ph)
		cbRect := activeCall.selfPipCollapseBtnRect(bx, stageY, bw, stageH)
		if callRectsOverlap(cbRect, pipRect) || int(cbRect.X+cbRect.W) > px-2 {
			t.Fatalf("collapse › toggle %+v overlaps or touches Self-PiP %+v", cbRect, pipRect)
		}
		pillRect := activeCall.localStatusPillRect(bx, by, bw, bh, stageY, "Bạn đang tắt mic. Nhấn và giữ phím cách để mở mic tạm thời")
		if callRectsOverlap(pillRect, pipRect) {
			t.Fatalf("muted-mic PTT toast %+v overlaps Self-PiP %+v (\"Bạn\" strip!)", pillRect, pipRect)
		}
		if callRectsOverlap(pillRect, cbRect) {
			t.Fatalf("muted-mic PTT toast %+v overlaps › collapse toggle %+v", pillRect, cbRect)
		}
		// Even if Self-PiP is dragged all the way left, › toggle MUST NOT overlap Self-PiP!
		activeCall.mu.Lock()
		activeCall.selfPipCustom = true
		activeCall.selfPipX, activeCall.selfPipY = 0, py
		activeCall.mu.Unlock()
		dpx, dpy, dpw, dph := activeCall.selfPipRect(bx, stageY, bw, stageH)
		dcb := activeCall.selfPipCollapseBtnRect(bx, stageY, bw, stageH)
		if callRectsOverlap(dcb, rr(dpx, dpy, dpw, dph)) {
			t.Fatalf("dragged-left Self-PiP (%d,%d,%d,%d) overlaps › toggle %+v", dpx, dpy, dpw, dph, dcb)
		}
		// Restore default bottom-right Self-PiP position for proof PNGs.
		activeCall.mu.Lock()
		activeCall.selfPipCustom = false
		activeCall.mu.Unlock()
	})

	callSubWin.dirty = true
	renderAllDirtySubWindows()
	vidOnImg := readRendererRectNRGBA(t, callSubWin.renderer, 0, 0, int(rw), int(rh))
	assertNoBlackEdgeStrips(t, vidOnImg, "r4-call-video-cam-on.png")
	saveProofPNG(t, vidOnImg, filepath.Join(proofDir, "r4-call-video-cam-on.png"))

	// Sample inside Self-PiP top-left area to prove live colorful self camera frame rendered!
	var pipX, pipY int
	var camBtn callBarBtn
	withRenderTarget(callSubWin, func() {
		bx, by, bw, bh := activeCall.bounds()
		pipX, pipY, _, _ = activeCall.selfPipRect(bx, by, bw, bh-callBottomBarH)
		bl := activeCall.barLayout(bx, by, bw, bh)
		for _, b := range bl.buttons {
			if b.id == "cam" {
				camBtn = b
				break
			}
		}
	})
	if camBtn.id != "cam" {
		t.Fatal("missing cam button in detached video barLayout")
	}
	scale := normalizeDPIScale(callSubWin.dpiScale)
	sampleSX := int(math.Round(float64(pipX+36) * scale))
	sampleSY := int(math.Round(float64(pipY+28) * scale))
	onC := vidOnImg.NRGBAAt(sampleSX, sampleSY)
	if onC.R < 110 {
		t.Fatalf("expected live reddish self-camera pixels in Self-PiP while cam ON, got rgb(%d,%d,%d)", onC.R, onC.G, onC.B)
	}

	// =========================================================================
	// 3. REAL Synthetic Mouse Click on Detached callSubWin "cam" Button -> OFF
	//    -> r4-call-video-cam-off.png (red slash + clean cam-off Self-PiP, NO stale frame!)
	// =========================================================================
	callSubWin.dirty = false
	clickEv := makeSubWinMouseDownEvent(callSubWin.windowID, camBtn.cx, camBtn.cy, callSubWin)
	if !handleSubWindowEvent(callSubWin, clickEv) {
		t.Fatal("handleSubWindowEvent returned false for cam button click on detached callSubWin")
	}
	if !activeCall.bridge.paused.Load() {
		t.Fatal("clicking cam button in detached callSubWin did NOT pause camera!")
	}
	if !callSubWin.dirty {
		t.Fatal("clicking cam button in detached callSubWin did NOT mark callSubWin.dirty=true!")
	}
	if got, ok := vidSess.lastVideoEnabled(); !ok || got {
		t.Fatalf("expected SetVideoEnabled(false) on detached cam click, got ok=%v on=%v", ok, got)
	}
	if _, _, ok := activeCall.bridge.copySelfPreviewInto(nil, 0); ok {
		t.Fatal("expected self preview cleared immediately after detached cam click")
	}
	if activeCall.bridge.selfSurface.texture != 0 || len(activeCall.bridge.selfSurface.last.pixels) != 0 {
		t.Fatalf("expected selfSurface cleared on cam OFF, got tex=%d lastRGBA=%d",
			activeCall.bridge.selfSurface.texture, len(activeCall.bridge.selfSurface.last.pixels))
	}

	renderAllDirtySubWindows()
	vidOffImg := readRendererRectNRGBA(t, callSubWin.renderer, 0, 0, int(rw), int(rh))
	assertNoBlackEdgeStrips(t, vidOffImg, "r4-call-video-cam-off.png")
	saveProofPNG(t, vidOffImg, filepath.Join(proofDir, "r4-call-video-cam-off.png"))

	// Verify Self-PiP interior switched cleanly from live reddish camera to dark #24262B tile (NO stale frame!).
	offC := vidOffImg.NRGBAAt(sampleSX, sampleSY)
	if absInt(int(offC.R)-0x24) > 8 || absInt(int(offC.G)-0x26) > 8 || absInt(int(offC.B)-0x2b) > 8 {
		t.Fatalf("Self-PiP after cam OFF expected clean #24262B tile (no stale frame!), got rgb(%d,%d,%d)", offC.R, offC.G, offC.B)
	}
	// Verify red diagonal slash #DB342E rendered on the "cam" button!
	camPhysX := int(math.Round(float64(camBtn.cx) * scale))
	camPhysY := int(math.Round(float64(camBtn.cy) * scale))
	foundCamSlash := false
	for dy := -12; dy <= 12 && !foundCamSlash; dy++ {
		for dx := -12; dx <= 12; dx++ {
			c := vidOffImg.NRGBAAt(camPhysX+dx, camPhysY+dy)
			if c.R >= 180 && c.G <= 80 && c.B <= 75 {
				foundCamSlash = true
				break
			}
		}
	}
	if !foundCamSlash {
		t.Fatal("cam button after clicking OFF did NOT render #DB342E red diagonal slash!")
	}

	// Click "cam" button a SECOND time -> verifies toggling back ON works cleanly!
	if !handleSubWindowEvent(callSubWin, clickEv) {
		t.Fatal("second cam button click returned false")
	}
	if activeCall.bridge.paused.Load() {
		t.Fatal("second cam button click did NOT toggle camera back ON!")
	}
	if got, ok := vidSess.lastVideoEnabled(); !ok || !got {
		t.Fatalf("expected SetVideoEnabled(true) on second cam click, got ok=%v on=%v", ok, got)
	}

	// =========================================================================
	// 4. Minimized Mini-PiP -> r4-call-minipip.png
	// =========================================================================
	activeCall.minimize()
	mg := minimizedCallBarGeometry(activeCall)
	scene()
	drawFloatingCallWidgets()
	mScale := normalizeDPIScale(dpiScale)
	mx := int(math.Round(float64(mg.card.X) * mScale))
	my := int(math.Round(float64(mg.card.Y) * mScale))
	mw := int(math.Round(float64(mg.card.W) * mScale))
	mh := int(math.Round(float64(mg.card.H) * mScale))
	miniImg := readRendererRectNRGBA(t, renderer, mx, my, mw, mh)
	saveProofPNG(t, miniImg, filepath.Join(proofDir, "r4-call-minipip.png"))

	activeCall.hangup()
	dismissAfterCall()
	closeCallSubWindow()

	// =========================================================================
	// 5. Real Detached Separate Always-On-Top Incoming Call OS Window (ZCalleeWindow)
	//    -> r4-call-incoming.png (NO white square! Crisp videocall_video_on glyph!)
	// =========================================================================
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":95205,"uidN":"20001","callType":1}`),
	}
	if !n.tickCalls() || n.offer == nil {
		t.Fatal("expected incoming video offer")
	}
	if incomingCallSubWin == nil || incomingCallSubWin.closing || incomingCallSubWin.renderer == 0 {
		t.Fatal("expected REAL detached separate OS window incomingCallSubWin (ZCalleeWindow)!")
	}
	if incomingCallSubWin == callSubWin {
		t.Fatal("incomingCallSubWin must be distinct from callSubWin")
	}
	if incomingCallSubWin.w != incomingCallWinW || incomingCallSubWin.h != incomingCallVideoH {
		t.Fatalf("incomingCallSubWin size=(%d,%d), want (%d,%d)",
			incomingCallSubWin.w, incomingCallSubWin.h, incomingCallWinW, incomingCallVideoH)
	}
	// Verify bottom-right desktop positioning (10px inset when displayUsableLogicalBounds is available).
	if usable, ok := displayUsableLogicalBounds(0); ok && usable.W > 0 && usable.H > 0 && api.GetWindowPosition != nil {
		var wx, wy int32
		api.GetWindowPosition(incomingCallSubWin.win, &wx, &wy)
		lx := subWindowToLogicalPx(incomingCallSubWin, int(wx))
		ly := subWindowToLogicalPx(incomingCallSubWin, int(wy))
		wantX := int(usable.X) + int(usable.W) - incomingCallWinW - incomingCallMargin
		wantY := int(usable.Y) + int(usable.H) - incomingCallVideoH - incomingCallMargin
		if absInt(lx-wantX) > 4 || absInt(ly-wantY) > 4 {
			t.Fatalf("incomingCallSubWin position=(%d,%d), want bottom-right (%d,%d) +/-4px", lx, ly, wantX, wantY)
		}
	}
	// Verify Main window does NOT double-draw the incoming popup inside Main!
	scene()
	drawFloatingCallWidgets()
	mainBR := readRendererRectNRGBA(t, renderer, max(0, W-40), max(0, H-40), 20, 20)
	mainBRC := mainBR.NRGBAAt(10, 10)
	if absInt(int(mainBRC.R)-0x39) <= 4 && absInt(int(mainBRC.G)-0x89) <= 4 && absInt(int(mainBRC.B)-0xff) <= 4 {
		t.Fatalf("Main window double-drew #3989FF incoming popup while detached incomingCallSubWin is open!")
	}

	var irw, irh int32
	if api.GetRendererOutputSize(incomingCallSubWin.renderer, &irw, &irh) != 0 || irw <= 0 || irh <= 0 {
		t.Fatalf("GetRendererOutputSize failed on incomingCallSubWin: %dx%d", irw, irh)
	}
	incomingCallSubWin.dirty = true
	renderAllDirtySubWindows()
	inImg := readRendererRectNRGBA(t, incomingCallSubWin.renderer, 0, 0, int(irw), int(irh))
	assertNoBlackEdgeStrips(t, inImg, "r4-call-incoming.png")
	saveProofPNG(t, inImg, filepath.Join(proofDir, "r4-call-incoming.png"))

	// Verify #3989FF background at corners/body of detached incoming OS window.
	inBG := inImg.NRGBAAt(16, 40)
	if absInt(int(inBG.R)-0x39) > 6 || absInt(int(inBG.G)-0x89) > 6 || absInt(int(inBG.B)-0xff) > 6 {
		t.Fatalf("detached incoming window bg expected #3989FF, got rgb(%d,%d,%d)", inBG.R, inBG.G, inBG.B)
	}

	// Verify green Accept Video button has crisp white camera icon (videocall_video_on)
	// and NOT the broken 98%-solid white square (Video_24_Filled):
	// 1. Left camera body (dx=-10..+2, dy=-5..+5) is bright white,
	// 2. Right lens tip (dx=+6..+11, dy=-3..+3) is bright white, AND
	// 3. Top & bottom lens-neck cutouts (dx=+4..+10, dy=-8..-5 and +5..+8) show green #00C578!
	var gi incomingPopupGeom
	withRenderTarget(incomingCallSubWin, func() {
		gi = incomingPopupGeometry(n.offer)
	})
	inScale := normalizeDPIScale(incomingCallSubWin.dpiScale)
	acx := int(math.Round(float64(gi.acceptCX) * inScale))
	acy := int(math.Round(float64(gi.acceptCY) * inScale))
	isWhite := func(c color.NRGBA) bool { return c.R >= 215 && c.G >= 215 && c.B >= 215 }
	isGreen := func(c color.NRGBA) bool { return c.G >= 150 && c.R <= 90 }
	bodyWhite, lensWhite, topNeckGreen, botNeckGreen := 0, 0, 0, 0
	for dy := -5; dy <= 5; dy++ {
		for dx := -10; dx <= 2; dx++ {
			if isWhite(inImg.NRGBAAt(acx+int(math.Round(float64(dx)*inScale)), acy+int(math.Round(float64(dy)*inScale)))) {
				bodyWhite++
			}
		}
	}
	for dy := -3; dy <= 3; dy++ {
		for dx := 6; dx <= 11; dx++ {
			if isWhite(inImg.NRGBAAt(acx+int(math.Round(float64(dx)*inScale)), acy+int(math.Round(float64(dy)*inScale)))) {
				lensWhite++
			}
		}
	}
	for dx := 4; dx <= 10; dx++ {
		for dy := -8; dy <= -5; dy++ {
			if isGreen(inImg.NRGBAAt(acx+int(math.Round(float64(dx)*inScale)), acy+int(math.Round(float64(dy)*inScale)))) {
				topNeckGreen++
			}
		}
		for dy := 5; dy <= 8; dy++ {
			if isGreen(inImg.NRGBAAt(acx+int(math.Round(float64(dx)*inScale)), acy+int(math.Round(float64(dy)*inScale)))) {
				botNeckGreen++
			}
		}
	}
	if bodyWhite < 80 || lensWhite < 12 || topNeckGreen < 4 || botNeckGreen < 4 {
		t.Fatalf("incoming Accept Video icon failed crisp camera silhouette check (bodyWhite=%d lensWhite=%d topNeckGreen=%d botNeckGreen=%d) — looks like a solid white square or missing icon!",
			bodyWhite, lensWhite, topNeckGreen, botNeckGreen)
	}

	// Click top-right Dismiss × via real synthetic event on incomingCallSubWin -> cleanly destroys OS window!
	disEv := makeSubWinMouseDownEvent(incomingCallSubWin.windowID, int(gi.dismissBtn.X+11), int(gi.dismissBtn.Y+11), incomingCallSubWin)
	if !handleSubWindowEvent(incomingCallSubWin, disEv) {
		t.Fatal("dismiss click on detached incomingCallSubWin returned false")
	}
	if incomingCallSubWin != nil {
		t.Fatal("incomingCallSubWin was NOT closed after clicking Dismiss ×")
	}
	if n.offer != nil {
		t.Fatal("incoming offer was NOT cleared after clicking Dismiss ×")
	}

	// Verify all 5 required proof PNGs exist and are non-empty.
	for _, fn := range []string{
		"r4-call-voice.png",
		"r4-call-video-cam-on.png",
		"r4-call-video-cam-off.png",
		"r4-call-incoming.png",
		"r4-call-minipip.png",
	} {
		st, err := os.Stat(filepath.Join(proofDir, fn))
		if err != nil || st.Size() < 1024 {
			t.Fatalf("missing or empty proof PNG %s: err=%v", fn, err)
		}
	}
	// Guard against unused color import in case compiler checks.
	_ = color.NRGBA{}
	_ = strings.TrimSpace
}
