package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"sync"
	"testing"
	"time"
)

type mediaStateReviewTransport struct {
	*mockCallTransport
	stateMu   sync.Mutex
	started   chan bool
	release   chan struct{}
	values    []bool
	calls     int
	failUntil int
}

func TestReviewGroupVideoStopsDatagrams(t *testing.T) {
	receiver, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	s := &incomingGroupRTPSession{rtpConn: sender, rtpAddr: receiver.LocalAddr().(*net.UDPAddr)}
	s.SetVideoEnabled(true)
	_, epoch := s.takeVideoFrame()
	if !s.writeVideoDatagram(epoch, []byte("frame")) {
		t.Fatal("enabled group video blocked")
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				s.writeVideoDatagram(epoch, []byte("frame"))
				runtime.Gosched()
			}
		})
	}
	s.SetVideoEnabled(false)
	afterOff := s.txVid.Load()
	for i := 0; i < 1000; i++ {
		if s.writeVideoDatagram(epoch, []byte("stale")) {
			t.Error("group video sent after OFF")
			break
		}
		runtime.Gosched()
	}
	close(stop)
	wg.Wait()
	if s.txVid.Load() != afterOff {
		t.Fatal("group video counter advanced after OFF returned")
	}
}

func TestReviewCameraOffClearsQueuedFrames(t *testing.T) {
	frames := make(chan []byte, 3)
	b := &mediaBridge{cameraFrames: frames}
	b.connected.Store(true)
	generation := b.cameraGeneration
	b.offerCameraPacket(generation, frames, []byte("first"))
	b.offerCameraPacket(generation, frames, []byte("second"))
	b.setCameraPaused(true)
	if len(frames) != 0 {
		t.Fatalf("camera OFF retained %d old frames", len(frames))
	}
	b.offerCameraPacket(generation, frames, []byte("late encoder callback"))
	if len(frames) != 0 {
		t.Fatal("paused camera enqueued a frame")
	}
	b.setCameraPaused(false)
	if len(frames) != 0 {
		t.Fatal("camera ON resurrected an old frame")
	}
	b.offerCameraPacket(b.cameraGeneration, frames, []byte("new capture"))
	if len(frames) != 1 {
		t.Fatal("camera did not resume enqueue")
	}
}

func (m *mediaStateReviewTransport) state(ctx context.Context, payload map[string]any, key string) (json.RawMessage, error) {
	on := payload[key] == 1
	m.stateMu.Lock()
	m.calls++
	index := m.calls
	m.stateMu.Unlock()
	m.started <- on
	if index == 1 && m.release != nil {
		select {
		case <-m.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	m.stateMu.Lock()
	m.values = append(m.values, on)
	m.stateMu.Unlock()
	if index <= m.failUntil {
		return nil, errors.New("offline signaling failure")
	}
	return json.RawMessage("{}"), nil
}
func (m *mediaStateReviewTransport) GetInfo(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	return m.state(ctx, p, "isOnCam")
}
func (m *mediaStateReviewTransport) GroupCallBroadcast(ctx context.Context, p map[string]any) (json.RawMessage, error) {
	return m.state(ctx, p, "videostate")
}

func waitReviewMediaIdle(t *testing.T, a *callState) {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		a.mediaStateMu.Lock()
		busy := a.mediaStateRunning
		a.mediaStateMu.Unlock()
		if !busy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("media state worker did not finish")
}

func TestReviewCameraSignalsStayOrderedAndCoalesce(t *testing.T) {
	for _, group := range []bool{false, true} {
		t.Run(map[bool]string{false: "direct", true: "group"}[group], func(t *testing.T) {
			tr := &mediaStateReviewTransport{mockCallTransport: newMockCallTransport("1"), started: make(chan bool, 10), release: make(chan struct{})}
			a := &callState{transport: tr, phase: callConnected, bridge: &mediaBridge{}, video: true, isGroup: group, callID: 22, peerID: "2", selfID: "1"}
			a.sendLocalMediaState()
			select {
			case <-tr.started:
			case <-time.After(time.Second):
				t.Fatal("first state was not sent")
			}
			a.bridge.paused.Store(true)
			a.sendLocalMediaState()
			a.bridge.paused.Store(false)
			a.sendLocalMediaState()
			a.bridge.paused.Store(true)
			a.sendLocalMediaState()
			overlapping := false
			select {
			case <-tr.started:
				overlapping = true
			case <-time.After(30 * time.Millisecond):
			}
			close(tr.release)
			waitReviewMediaIdle(t, a)
			if overlapping {
				t.Fatal("camera toggles were sent concurrently, allowing old ON to overtake OFF")
			}
			tr.stateMu.Lock()
			defer tr.stateMu.Unlock()
			if len(tr.values) != 2 || !tr.values[0] || tr.values[1] {
				t.Fatalf("want serialized ON then latest OFF, got %v", tr.values)
			}
		})
	}
}

func TestReviewMediaStateFailureRetriesAndRecovers(t *testing.T) {
	tr := &mediaStateReviewTransport{mockCallTransport: newMockCallTransport("1"), started: make(chan bool, 10), failUntil: 2}
	a := &callState{transport: tr, phase: callConnected, bridge: &mediaBridge{}, video: true, callID: 22, peerID: "2"}
	a.sendLocalMediaState()
	waitReviewMediaIdle(t, a)
	a.mu.Lock()
	warning := a.warning
	a.mu.Unlock()
	if warning != mediaStateSyncWarning {
		t.Fatalf("missing failed sync status %q", warning)
	}
	tr.stateMu.Lock()
	calls := tr.calls
	tr.stateMu.Unlock()
	if calls != 2 {
		t.Fatalf("want bounded retry, got %d calls", calls)
	}
	a.bridge.paused.Store(true)
	a.sendLocalMediaState()
	waitReviewMediaIdle(t, a)
	a.mu.Lock()
	warning = a.warning
	a.mu.Unlock()
	if warning != "" {
		t.Fatalf("warning did not clear after successful OFF: %q", warning)
	}
	a.mu.Lock()
	a.phase = callEnded
	a.mu.Unlock()
	a.sendLocalMediaState()
	waitReviewMediaIdle(t, a)
	tr.stateMu.Lock()
	defer tr.stateMu.Unlock()
	if tr.calls != 3 {
		t.Fatal("ended call sent media state")
	}
}

func TestReviewMediaStateMissingBridge(t *testing.T) {
	a := &callState{transport: newMockCallTransport("1"), phase: callConnected}
	a.sendLocalMediaState()
	waitReviewMediaIdle(t, a)
}
