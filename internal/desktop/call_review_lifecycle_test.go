package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type lifecycleMediaStateTransport struct {
	*mockCallTransport
	started chan context.Context
	fail    chan struct{}
	calls   atomic.Int32
}

func (m *lifecycleMediaStateTransport) state(ctx context.Context) (json.RawMessage, error) {
	m.calls.Add(1)
	select {
	case m.started <- ctx:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-m.fail:
		return nil, errors.New("synthetic signaling error")
	}
}

func (m *lifecycleMediaStateTransport) GetInfo(ctx context.Context, _ map[string]any) (json.RawMessage, error) {
	return m.state(ctx)
}

func (m *lifecycleMediaStateTransport) GroupCallBroadcast(ctx context.Context, _ map[string]any) (json.RawMessage, error) {
	return m.state(ctx)
}

func TestReviewMediaStateEndsWithoutRetryOrLiveRequest(t *testing.T) {
	for _, group := range []bool{false, true} {
		for _, mode := range []string{"release-cancels", "ended-before-error"} {
			name := "direct/" + mode
			if group {
				name = "group/" + mode
			}
			t.Run(name, func(t *testing.T) {
				tr := &lifecycleMediaStateTransport{mockCallTransport: newMockCallTransport("1"), started: make(chan context.Context, 4), fail: make(chan struct{})}
				a := &callState{transport: tr, phase: callConnected, bridge: &mediaBridge{}, video: true, isGroup: group, callID: 23, peerID: "2", selfID: "1"}
				t.Cleanup(func() {
					a.releaseResources()
					waitReviewMediaIdle(t, a)
				})
				a.sendLocalMediaState()
				var requestCtx context.Context
				select {
				case requestCtx = <-tr.started:
				case <-time.After(time.Second):
					t.Fatal("initial media-state request was not started")
				}
				if mode == "release-cancels" {
					// Also leave a newer state waiting behind the blocked request.
					a.bridge.paused.Store(true)
					a.sendLocalMediaState()
					a.releaseResources()
					select {
					case <-requestCtx.Done():
						if !errors.Is(requestCtx.Err(), context.Canceled) {
							t.Fatalf("release must cancel immediately, got %v", requestCtx.Err())
						}
					case <-time.After(time.Second):
						t.Fatal("media-state request retained a live context after release")
					}
				} else {
					// A reply may fail after the remote side has ended the call.
					// The next retry must independently recheck its phase.
					a.mu.Lock()
					a.phase = callEnded
					a.mu.Unlock()
					close(tr.fail)
				}
				waitReviewMediaIdle(t, a)
				a.sendLocalMediaState()
				waitReviewMediaIdle(t, a)
				if got := tr.calls.Load(); got != 1 {
					t.Fatalf("ended call sent stale retry/pending state: %d RPCs", got)
				}
				a.mu.Lock()
				warning := a.warning
				a.mu.Unlock()
				if warning != "" {
					t.Fatalf("ended call acquired a stale signaling warning: %q", warning)
				}
			})
		}
	}
}

type captureFailureToggleSession struct {
	*r4VideoToggleSession
	bridge *mediaBridge
}

func (s *captureFailureToggleSession) SetVideoEnabled(on bool) {
	if !on {
		// A capture worker may fail while the sender gate waits for an
		// in-flight datagram. Reproduce that interleaving deterministically.
		s.bridge.paused.Store(true)
	}
	s.r4VideoToggleSession.SetVideoEnabled(on)
}

func TestReviewCameraOffKeepsRequestedStateAcrossCaptureFailure(t *testing.T) {
	oldSub, oldPip, oldPipGen := callSubWin, callSelfPipImg, callSelfPipGen
	callSubWin = nil
	t.Cleanup(func() { callSubWin, callSelfPipImg, callSelfPipGen = oldSub, oldPip, oldPipGen })
	b := &mediaBridge{}
	sess := &captureFailureToggleSession{r4VideoToggleSession: newR4VideoToggleSession(24), bridge: b}
	a := &callState{sample: true, phase: callConnected, bridge: b, video: true, session: sess, selfID: "1", participants: []callParticipant{{ID: "1", IsSelf: true}}}
	a.pauseCamera()
	if !b.paused.Load() {
		t.Fatal("OFF click became ON after capture failure changed the pause flag")
	}
	for _, on := range sess.history() {
		if on {
			t.Fatal("OFF click reopened the actual session sender gate")
		}
	}
	if got, ok := sess.lastVideoEnabled(); !ok || got {
		t.Fatal("OFF click did not close the session video gate")
	}
	a.mu.Lock()
	participant := a.findParticipantLocked("1")
	camOff := participant != nil && participant.CamOff
	a.mu.Unlock()
	if !camOff {
		t.Fatal("local participant flag disagrees with stopped camera")
	}
}

func TestReviewScreenStopDrainsOldFramesBeforeCameraResume(t *testing.T) {
	for _, initiallyPaused := range []bool{false, true} {
		name := "camera-was-on"
		if initiallyPaused {
			name = "camera-was-off"
		}
		t.Run(name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			t.Cleanup(stop)
			frames := make(chan []byte, 4)
			oldCmd := &exec.Cmd{}
			b := &mediaBridge{ctx: ctx, screenCmd: oldCmd, screenFrames: frames, cameraFrames: frames, preScreenCamPaused: initiallyPaused}
			b.connected.Store(true)
			b.paused.Store(true)
			b.screenRunning.Store(true)
			b.screenAuthorized.Store(true)
			b.offerScreenPacket(oldCmd, frames, []byte("old desktop frame"))
			if len(frames) != 1 {
				t.Fatal("screen fixture did not enqueue a frame")
			}
			var wg sync.WaitGroup
			stopProducer := make(chan struct{})
			defer func() { close(stopProducer); wg.Wait() }()
			wg.Go(func() {
				for {
					select {
					case <-stopProducer:
						return
					default:
						b.offerScreenPacket(oldCmd, frames, []byte("late desktop callback"))
					}
				}
			})
			b.stopScreenCapture()
			if b.screenRunning.Load() || len(frames) != 0 {
				t.Fatalf("stopped screen retained running state or %d queued frames", len(frames))
			}
			b.offerScreenPacket(oldCmd, frames, []byte("callback after screen OFF"))
			if len(frames) != 0 {
				t.Fatal("stopped screen producer enqueued pixels after queue drain")
			}
			if b.paused.Load() != initiallyPaused {
				t.Fatal("screen stop lost the prior camera pause setting")
			}
			b.setCameraPaused(false)
			b.offerCameraPacket(b.cameraGeneration, frames, []byte("new camera frame"))
			if len(frames) != 1 || string(<-frames) != "new camera frame" {
				t.Fatal("camera resume transmitted old desktop data")
			}

			// A callback from a previous screen process cannot contaminate
			// a later screen session using the same bounded output channel.
			newCmd := &exec.Cmd{}
			b.screenMu.Lock()
			b.screenCmd = newCmd
			b.screenRunning.Store(true)
			b.screenAuthorized.Store(true)
			b.screenMu.Unlock()
			b.offerScreenPacket(oldCmd, frames, []byte("previous screen session"))
			if len(frames) != 0 {
				t.Fatal("old screen process wrote into the replacement session")
			}
			b.offerScreenPacket(newCmd, frames, []byte("new screen session"))
			if len(frames) != 1 || string(<-frames) != "new screen session" {
				t.Fatal("replacement screen process could not deliver its own frame")
			}
			b.stopScreenCapture()
		})
	}
}
