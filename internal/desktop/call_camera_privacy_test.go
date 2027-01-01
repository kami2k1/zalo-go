package desktop

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
)

func newCameraPrivacyCall(t *testing.T) (*callState, *mediaBridge, *r4VideoToggleSession) {
	t.Helper()
	b := &mediaBridge{ctx: t.Context(), cameraFrames: make(chan []byte, 4)}
	b.connected.Store(true)
	sess := newR4VideoToggleSession(833)
	a := &callState{sample: true, isGroup: true, phase: callConnected, bridge: b, video: true, session: sess, selfID: "1", hostID: "2", participants: []callParticipant{{ID: "1", IsSelf: true}}}
	a.reconcileVideoGate()
	return a, b, sess
}

func hostDisablesCamera(t *testing.T, a *callState) {
	t.Helper()
	if !a.handleGroupControlSignal("control", map[string]any{"hostCmd": "mute_video", "targetId": "1", "fromId": "2"}, "2") {
		t.Fatal("host signal not accepted")
	}
}

func assertCameraSenderStopped(t *testing.T, a *callState, b *mediaBridge, sess *r4VideoToggleSession) {
	t.Helper()
	b.offerCameraPacket(b.cameraGeneration, b.cameraFrames, []byte("synthetic frame"))
	on, ok := sess.lastVideoEnabled()
	if on || !ok || !b.paused.Load() || len(b.cameraFrames) != 0 {
		t.Fatalf("camera must remain off, paused=%v gate=%v set=%v frames=%v participant-off=%t gate-history=%v", b.paused.Load(), on, ok, len(b.cameraFrames), a.participants[0].CamOff, sess.history())
	}
}

func TestCallCameraModeratorOffSurvivesTransitions(t *testing.T) {
	for _, phase := range []string{"connected", "before-hold", "during-hold", "during-screen-stop"} {
		t.Run(phase, func(t *testing.T) {
			a, b, sess := newCameraPrivacyCall(t)
			switch phase {
			case "connected":
				hostDisablesCamera(t, a)
			case "before-hold", "during-hold":
				if phase == "before-hold" {
					hostDisablesCamera(t, a)
				}
				if err := a.setHold(true); err != nil {
					t.Fatal(err)
				}
				if phase == "during-hold" {
					hostDisablesCamera(t, a)
				}
				if err := a.setHold(false); err != nil {
					t.Fatal(err)
				}
			case "during-screen-stop":
				b.paused.Store(true)
				b.screenRunning.Store(true)
				b.screenAuthorized.Store(true)
				b.preScreenCamPaused = false
				b.screenStop = func() { hostDisablesCamera(t, a) }
				b.stopScreenCapture()
				a.reconcileVideoGate()
			}
			assertCameraSenderStopped(t, a, b, sess)
		})
	}
}

func TestCallHoldDoesNotOpenCameraOrMic(t *testing.T) {
	a, b, sess := newCameraPrivacyCall(t)
	if err := a.setHold(true); err != nil {
		t.Fatal(err)
	}
	a.pauseCamera()
	if !b.paused.Load() {
		t.Errorf("a camera click while held reopened capture")
	}
	a.muteMic()
	if !b.muted.Load() {
		t.Error("a microphone click while held reopened capture")
	}
	assertCameraSenderStopped(t, a, b, sess)
}

func TestCallCameraIgnoresCanceledProducer(t *testing.T) {
	for _, mode := range []string{"off", "off-on", "swap", "sharing"} {
		t.Run(mode, func(t *testing.T) {
			_, b, _ := newCameraPrivacyCall(t)
			producer, stop := context.WithCancel(b.ctx)
			defer stop()
			b.cameraStop = stop
			if producer.Err() != nil || b.paused.Load() {
				t.Fatal("first callback check failed")
			}
			generation := b.cameraGeneration
			b.offerCameraPacket(generation, b.cameraFrames, []byte("queued"))
			switch mode {
			case "off", "off-on":
				b.setCameraPaused(true)
				if mode == "off-on" {
					b.setCameraPaused(false)
				}
			case "swap":
				b.preparedReal.Store(true)
				b.videoStarted = true
				b.ffmpegExe = "none"
				if !b.switchCameraSource([]string{"synthetic input"}, "test") {
					t.Fatal("source switch rejected")
				}
			case "sharing":
				b.setCameraPaused(true)
				b.screenRunning.Store(true)
				b.screenAuthorized.Store(true)
			}
			if producer.Err() == nil {
				t.Fatal("old input was not canceled")
			}
			b.offerCameraPacket(generation, b.cameraFrames, []byte("late"))
			if len(b.cameraFrames) > 0 {
				t.Fatalf("canceled source queued %q", string(<-b.cameraFrames))
			}
		})
	}
}

func TestCallTaskbarMinimizeShowsMiniCall(t *testing.T) {
	a, _, _ := newCameraPrivacyCall(t)
	prev, sub := activeCall, callSubWin
	t.Cleanup(func() { activeCall, callSubWin = prev, sub })
	activeCall = a
	callSubWin = &sdlSubWindow{kind: subWinCall}
	ev := [64]byte{1: 2, 12: sdlWindowEventMinimized}
	handleSubWindowEvent(callSubWin, ev)
	if !callSubWin.minimized {
		t.Fatal("fixture did not minimize the OS window")
	}
	if !a.isMinimized() {
		t.Error("taskbar minimize did not expose the mini call")
	}
	callSubWin.raise()
	if a.isMinimized() {
		t.Error("taskbar restore retained the mini call")
	}
}

func TestCallRemoteHoldPausesSourcesUntilLastResume(t *testing.T) {
	for _, order := range []string{"remote-only", "remote-then-local", "local-then-remote", "host-off"} {
		t.Run(order, func(t *testing.T) {
			a, b, sess := newCameraPrivacyCall(t)
			generation := b.cameraGeneration
			b.offerCameraPacket(generation, b.cameraFrames, []byte("before hold"))
			local := func(hold bool) {
				t.Helper()
				if err := a.setHold(hold); err != nil {
					t.Fatal(err)
				}
			}
			remote := func(hold bool) {
				t.Helper()
				s := "holdreq"
				if !hold {
					s = "unholdreq"
				}
				if !a.handleSignal(event.CallSignal{Action: s}) {
					t.Fatal("remote hold event was ignored")
				}
			}
			assertHeld := func() {
				t.Helper()
				if b.connected.Load() || !b.muted.Load() || !b.paused.Load() || len(b.cameraFrames) != 0 {
					t.Errorf("held call connected=%t muted=%t paused=%t queued=%d", b.connected.Load(), b.muted.Load(), b.paused.Load(), len(b.cameraFrames))
				}
			}
			if order == "local-then-remote" {
				local(true)
			}
			remote(true)
			remote(true)
			assertHeld()
			if order == "remote-then-local" {
				local(true)
			}
			if order == "host-off" {
				hostDisablesCamera(t, a)
			}
			if order == "local-then-remote" {
				local(false)
				assertHeld()
			}
			remote(false)
			if order == "remote-then-local" {
				assertHeld()
				local(false)
			}
			b.offerCameraPacket(generation, b.cameraFrames, []byte("stale frame"))
			if len(b.cameraFrames) != 0 {
				t.Error("frame from before hold delivered after resume")
			}
			if !b.connected.Load() || b.muted.Load() {
				t.Error("resume did not restore original audio")
			}
			if order == "host-off" {
				assertCameraSenderStopped(t, a, b, sess)
			} else if b.paused.Load() {
				t.Error("resume lost the original camera state")
			}
		})
	}
}

func waitCallPrivacySignaling(t *testing.T, a *callState) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mediaStateMu.Lock()
		running := a.mediaStateRunning
		a.mediaStateMu.Unlock()
		if !running {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("media state signaling timed out")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestCallModeratorMuteBroadcastsState(t *testing.T) {
	a, b, _ := newCameraPrivacyCall(t)
	tr := newMockCallTransport("1")
	a.sample = false
	a.transport = tr
	if !a.handleGroupControlSignal("control", map[string]any{"hostCmd": "mute_audio", "targetId": "1", "fromId": "2"}, "2") {
		t.Fatal("ignored mute")
	}
	waitCallPrivacySignaling(t, a)
	payload, ok := tr.last("GroupCallBroadcast")
	if !ok || !b.muted.Load() || payload["audiostate"] != 0 || payload["videostate"] != 1 {
		t.Errorf("unexpected signal after host muted microphone: %v", payload)
	}
}

func TestCallCameraUpgradeCanceledDuringDeviceCheck(t *testing.T) {
	a, b, sess := newCameraPrivacyCall(t)
	tr := newMockCallTransport("1")
	a.sample = false
	a.video = false
	a.transport = tr
	b.paused.Store(true)
	orig := callCameraCheckFn
	defer func() { callCameraCheckFn = orig }()
	callCameraCheckFn = func(context.Context) error { hostDisablesCamera(t, a); return nil }
	if err := a.upgradeToVideo(); err != ErrCallInvalidState {
		t.Fatalf("canceled upgrade returned %v", err)
	}
	waitCallPrivacySignaling(t, a)
	assertCameraSenderStopped(t, a, b, sess)
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, r := range tr.calls {
		if r.Payload["videostate"] == 1 {
			t.Error("announced camera ON after moderator disabled it")
		}
	}
}
func TestCallGroupSourceChangeRetiresDequeuedFrame(t *testing.T) {
	for _, mode := range []string{"camera-off-on", "switch-camera", "stop-sharing", "switch-while-sharing"} {
		t.Run(mode, func(t *testing.T) {
			receiver, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer receiver.Close()
			sender, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer sender.Close()
			_, b, _ := newCameraPrivacyCall(t)
			s := &incomingGroupRTPSession{rtpConn: sender, rtpAddr: receiver.LocalAddr().(*net.UDPAddr)}
			s.cfg.H264Input = b.cameraFrames
			bindSessionVideoCallbacks(b, s)
			s.SetVideoEnabled(true)
			b.preparedReal.Store(true)
			b.videoStarted = true
			b.ffmpegExe = "unused"
			if mode == "stop-sharing" || mode == "switch-while-sharing" {
				b.screenFrames = b.cameraFrames
				b.screenRunning.Store(true)
				b.screenAuthorized.Store(true)
				b.paused.Store(true)
				b.screenStop = func() {}
			}
			b.cameraFrames <- []byte("old")
			f, epoch := s.takeVideoFrame()
			if string(f) != "old" || !s.writeVideoDatagram(epoch, f[:1]) {
				t.Fatal("missing first fragment")
			}
			switch mode {
			case "camera-off-on":
				s.SetVideoEnabled(false)
				s.SetVideoEnabled(true)
			case "switch-camera", "switch-while-sharing":
				if !b.switchCameraSource([]string{"synthetic source"}, "camera2") {
					t.Fatal("could not select source")
				}
			case "stop-sharing":
				b.stopScreenCapture()
			}
			if kept := s.writeVideoDatagram(epoch, f[1:]); kept != (mode == "switch-while-sharing") {
				t.Fatal("wrong source retained after switch")
			}
			b.cameraFrames <- []byte("new")
			f, next := s.takeVideoFrame()
			if string(f) != "new" || !s.writeVideoDatagram(next, f) {
				t.Fatal("replacement source did not start")
			}
		})
	}
}

func TestCallDelayedAnswerDoesNotOverrideHold(t *testing.T) {
	a, b, sess := newCameraPrivacyCall(t)
	old := activeCall
	activeCall = a
	defer func() { activeCall = old }()
	a.eventCh = make(chan callEvent, 1)
	if err := a.setHold(true); err != nil {
		t.Fatal(err)
	}
	a.connectMediaIfActive()
	if b.connected.Load() {
		t.Fatal("session answer reactivated a held call")
	}
	a.handleSignal(event.CallSignal{Action: "answer"})
	if b.connected.Load() {
		t.Fatal("signaling answer reactivated a held call")
	}
	a.eventCh <- callEvent{phase: callConnected, status: "late connected"}
	for i := 0; i < 8 && len(a.eventCh) > 0; i++ {
		tickCallInner()
	}
	if len(a.eventCh) != 0 || a.phase != callHeld || a.status == "late connected" {
		t.Fatal("delayed event replaced the active hold")
	}
	if state, mic, cam := a.groupWireMediaState(); state != 4 || mic != 0 || cam != 0 {
		t.Fatalf("unexpected heartbeat during hold %d/%d/%d", state, mic, cam)
	}
	assertCameraSenderStopped(t, a, b, sess)
}

func TestCallCameraCanceledLookupCannotOverwriteNewSource(t *testing.T) {
	orig := cameraSourceWithNameFn
	defer func() { cameraSourceWithNameFn = orig }()
	entered := make(chan struct{})
	release := make(chan struct{})
	cameraSourceWithNameFn = func(ctx context.Context, _ string) ([]string, string, error) {
		close(entered)
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-release:
		}
		return []string{"stale device"}, "stale", nil
	}
	_, b, _ := newCameraPrivacyCall(t)
	b.ctx, b.stop = context.WithCancel(t.Context())
	b.preparedReal.Store(true)
	b.videoStarted = true
	b.ffmpegExe = "unused"
	frames := b.cameraFrames
	result := make(chan error, 1)
	go func() { result <- b.cameraStreamInto(b.ffmpegExe, nil, frames) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		b.stop()
		<-result
		b.wg.Wait()
		t.Fatal("device lookup did not start")
	}
	defer func() { b.stop(); b.wg.Wait() }()
	b.setCameraPaused(true)
	if !b.switchCameraSource([]string{"new device"}, "new") {
		t.Fatal("device selection failed")
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	name, _ := b.getActiveCamera()
	if name != "new" || !b.paused.Load() || b.cameraRunning.Load() {
		t.Fatalf("stale result replaced selection: name=%s paused=%t running=%t", name, b.paused.Load(), b.cameraRunning.Load())
	}
}
