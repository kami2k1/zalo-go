package desktop

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

type delayedInitialVideoGateSession struct {
	*r4VideoToggleSession
	first   sync.Once
	entered chan struct{}
	proceed chan struct{}
}

func (s *delayedInitialVideoGateSession) SetVideoEnabled(on bool) {
	if on {
		s.first.Do(func() { close(s.entered); <-s.proceed })
	}
	s.r4VideoToggleSession.SetVideoEnabled(on)
}

func TestCameraOffCannotBeOverwrittenBySessionInitialization(t *testing.T) {
	oldPrepare, oldSub := callMediaPrepareFn, callSubWin
	callSubWin = nil
	callMediaPrepareFn = func(*mediaBridge, *zalo.MediaCallConfig) error { return nil }
	t.Cleanup(func() { callMediaPrepareFn, callSubWin = oldPrepare, oldSub })
	ctx, cancel := context.WithCancel(context.Background())
	sess := &delayedInitialVideoGateSession{r4VideoToggleSession: newR4VideoToggleSession(99301), entered: make(chan struct{}), proceed: make(chan struct{})}
	tr := &r4MockCallTransport{mockCallTransport: newMockCallTransport("10001"), dialSess: sess}
	b := &mediaBridge{ctx: ctx, stop: cancel, failed: make(chan struct{}, 1)}
	a := &callState{sample: true, phase: callDialing, video: true, bridge: b, events: make(chan string, 16), eventCh: make(chan callEvent, 16), selfID: "10001"}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.runLiveCall(ctx, zalo.MediaCallConfig{CalleeID: "20001", IsVideo: true}, nil, tr)
	}()
	var release sync.Once
	unblock := func() { release.Do(func() { close(sess.proceed) }) }
	defer func() { unblock(); cancel(); <-done }()
	select {
	case <-sess.entered:
	case <-time.After(time.Second):
		t.Fatal("initial camera-ON gate was not reached")
	}
	clicked := make(chan struct{})
	go func() { a.pauseCamera(); close(clicked) }()
	// Permit the OFF event to run while the initial sender setter is delayed.
	select {
	case <-clicked:
	case <-time.After(30 * time.Millisecond):
	}
	unblock()
	select {
	case <-clicked:
	case <-time.After(time.Second):
		t.Fatal("camera OFF did not complete")
	}
	if !b.paused.Load() {
		t.Fatal("camera resumed after an OFF click")
	}
	if on, ok := sess.lastVideoEnabled(); !ok || on {
		t.Fatalf("delayed session initialization reopened video TX: on=%v history=%v", on, sess.history())
	}
	// Another connected-state reconciliation must retain the latest OFF request.
	a.reconcileVideoGate()
	if on, _ := sess.lastVideoEnabled(); on {
		t.Fatal("reconciliation used stale camera-ON state")
	}
}

func TestIncomingGroupStartsWithCameraSenderDisabled(t *testing.T) {
	relay, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	frames := make(chan []byte, 4)
	frames <- []byte{0, 0, 0, 1, 0x65, 1, 2, 3}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := zalo.MediaCallConfig{IsVideo: true, StartCameraPaused: true, H264Input: frames}
	session, err := connectIncomingGroupMedia(ctx, &zalo.IncomingCall{CallID: 99302}, cfg, []groupRelayEndpoint{{RTP: relay.LocalAddr().String(), RTCP: relay.LocalAddr().String()}})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	s := session.(*incomingGroupRTPSession)
	if s.VideoEnabled() {
		t.Fatal("incoming group ignored StartCameraPaused before callState binding")
	}
	time.Sleep(100 * time.Millisecond)
	if got := s.Stats().VideoTxPackets; got != 0 {
		t.Fatalf("camera-OFF incoming group transmitted %d queued video packets before binding", got)
	}
	s.SetVideoEnabled(true)
	until := time.Now().Add(time.Second)
	for s.Stats().VideoTxPackets == 0 && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	if s.Stats().VideoTxPackets == 0 {
		t.Fatal("explicit camera ON did not resume group video")
	}
}
