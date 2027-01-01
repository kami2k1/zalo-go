package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sync"
	"testing"
	"time"
)

type delayedScreenTransport struct {
	*mockCallTransport
	entered   chan struct{}
	unblock   chan struct{}
	cancelled chan struct{}
	signalErr error
}

func (tr *delayedScreenTransport) RequestShareScreen(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	if payload["status"] == 1 {
		close(tr.entered)
		if tr.cancelled != nil {
			<-ctx.Done()
			close(tr.cancelled)
			return nil, ctx.Err()
		}
		select {
		case <-tr.unblock: // Simulate an ON reply already in flight when OFF is pressed.
		case <-time.After(6 * time.Second):
			return nil, context.DeadlineExceeded
		}
		if tr.signalErr != nil {
			_, _ = tr.mockCallTransport.RequestShareScreen(ctx, payload)
			return nil, tr.signalErr
		}
	}
	return tr.mockCallTransport.RequestShareScreen(ctx, payload)
}

func TestScreenShareAsyncRechecksSourceBeforeFirstPacket(t *testing.T) {
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("requires FFmpeg")
	}
	for _, scenario := range []string{"confirmed", "window-closed", "encoder-exited", "cancel", "hold", "local-hold", "camera-off", "signal-error", "hangup"} {
		t.Run(scenario, func(t *testing.T) {
			testSocialState(t)
			ctx, cancel := context.WithCancel(t.Context())
			b := &mediaBridge{ctx: ctx, stop: cancel, ffmpegExe: exe}
			b.connected.Store(true)
			b.paused.Store(true)
			b.preparedReal.Store(true)
			valid := true
			tr := &delayedScreenTransport{mockCallTransport: newMockCallTransport("11"), entered: make(chan struct{}), unblock: make(chan struct{})}
			if scenario == "hangup" {
				tr.cancelled = make(chan struct{})
			}
			if scenario == "signal-error" {
				tr.signalErr = errors.New("response lost")
				// Simulate an active camera without opening a physical device.
				b.paused.Store(false)
			}
			a := &callState{phase: callConnected, video: true, bridge: b, transport: tr, peerID: "22", selfID: "11", callID: 42}
			a.screenSource = screenShareSource{args: []string{"-re", "-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24"}, available: func() bool { return valid }}
			var once sync.Once
			release := func() { once.Do(func() { close(tr.unblock) }) }
			defer func() { release(); a.releaseResources() }()
			start := time.Now()
			if err := a.changeScreenShare(true, false, true); err != nil {
				t.Fatal(err)
			}
			if time.Since(start) > time.Second || a.screenChange == nil || a.screenSharing {
				t.Fatal("UI blocked or prematurely announced sharing")
			}
			select {
			case <-tr.entered:
			case <-time.After(8 * time.Second):
				t.Fatal("missing share request")
			}
			if b.screenAuthorized.Load() || len(b.videoOut) != 0 {
				t.Fatal("screen leaked before signal")
			}
			switch scenario {
			case "window-closed":
				valid = false
			case "encoder-exited":
				b.stopScreenCapturePaused()
			case "cancel":
				a.screenShareAction()
			case "hold":
				a.mu.Lock()
				a.remoteHold, a.phase = true, callHeld
				a.mu.Unlock()
				b.connected.Store(false)
				a.stopSharingKeepCameraOff()
			case "local-hold":
				if err := a.setHold(true); err != nil {
					t.Fatal(err)
				}
			case "camera-off":
				a.pauseCamera()
			case "hangup":
				a.releaseResources()
				select {
				case <-tr.cancelled:
				default:
					t.Fatal("hangup returned before canceling the pending request")
				}
				if a.screenChange != nil || b.screenAuthorized.Load() || b.screenRunning.Load() || a.screenSharing || len(b.videoOut) != 0 {
					t.Fatal("hangup left an active screen transition")
				}
				return
			}
			release()
			poll := func() {
				t.Helper()
				deadline := time.Now().Add(4 * time.Second)
				for a.screenChange != nil && time.Now().Before(deadline) {
					a.pollScreenChange()
					time.Sleep(time.Millisecond)
				}
				if a.screenChange != nil {
					t.Fatal("screen transition did not settle")
				}
			}
			poll()
			if scenario == "confirmed" {
				if !a.screenSharing || !b.screenAuthorized.Load() {
					t.Fatal("confirmed share did not start")
				}
				select {
				case <-b.videoOut:
				case <-time.After(2 * time.Second):
					t.Fatal("confirmed encoder did not deliver frames")
				}
				a.screenShareAction()
				if b.screenAuthorized.Load() || a.screenSharing || len(b.videoOut) != 0 {
					t.Fatal("OFF waited for the server")
				}
				poll()
			}
			last, ok := tr.last("RequestShareScreen")
			if !ok || tr.count("RequestShareScreen") != 2 || last["status"] != 0 {
				t.Fatalf("missing compensating stop: %v", last)
			}
			if a.screenSharing || b.screenRunning.Load() || b.screenAuthorized.Load() || !b.paused.Load() || len(b.videoOut) != 0 {
				t.Fatal("share or camera resumed after cancellation")
			}
		})
	}
}

func TestSystemAudioLateReadyCannotReopenStoppedShare(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	b := &mediaBridge{ctx: ctx, stop: cancel}
	b.connected.Store(true)
	b.screenRunning.Store(true)
	b.screenAuthorized.Store(true)
	b.paused.Store(true)
	b.preScreenCamPaused = true
	entered, resume := make(chan struct{}), make(chan struct{})
	result := b.startSystemAudioWith(func(ctx context.Context, s *shareAudioStream, ready func()) error {
		close(entered)
		<-resume
		ready()
		return ctx.Err()
	})
	<-entered
	done := make(chan struct{})
	go func() { b.stopScreenCapture(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		close(resume)
		b.close()
		t.Fatal("stop blocked on loopback initialization")
	}
	close(resume)
	b.close()
	if <-result || b.systemAudio.Load() != nil || b.pendingSystemAudio != nil {
		t.Fatal("late loopback initialization restored system audio")
	}
}
