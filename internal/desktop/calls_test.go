package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"zalo-go/internal/inbox"
)

// NOTE ON VERIFICATION SCOPE:
// All tests in calls_test.go are OFFLINE / SIMULATED verification using mock
// signaling transports, mock media sessions, and dummy audio/headless SDL.
// No real Zalo calls are placed and no physical microphone, speaker, or camera
// devices are opened. Real-device audio/video call verification must be
// tracked separately on an authorized test account and hardware.

type mockCallSession struct {
	mu       sync.Mutex
	callID   int
	ringCh   chan struct{}
	answerCh chan struct{}
	doneCh   chan struct{}
	ringOnce sync.Once
	ansOnce  sync.Once
	doneOnce sync.Once
	closed   atomic.Int32
	stats    zalo.MediaCallStats
}

func newMockCallSession(callID int) *mockCallSession {
	return &mockCallSession{
		callID:   callID,
		ringCh:   make(chan struct{}),
		answerCh: make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
}

func (m *mockCallSession) CallID() int               { return m.callID }
func (m *mockCallSession) Ringing() <-chan struct{}  { return m.ringCh }
func (m *mockCallSession) Answered() <-chan struct{} { return m.answerCh }
func (m *mockCallSession) Done() <-chan struct{}     { return m.doneCh }
func (m *mockCallSession) Stats() zalo.MediaCallStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stats
}
func (m *mockCallSession) setStats(s zalo.MediaCallStats) {
	m.mu.Lock()
	m.stats = s
	m.mu.Unlock()
}
func (m *mockCallSession) triggerRinging()  { m.ringOnce.Do(func() { close(m.ringCh) }) }
func (m *mockCallSession) triggerAnswered() { m.ansOnce.Do(func() { close(m.answerCh) }) }
func (m *mockCallSession) triggerDone()     { m.doneOnce.Do(func() { close(m.doneCh) }) }
func (m *mockCallSession) Close() error {
	m.closed.Add(1)
	m.triggerDone()
	return nil
}

type recordedCallRPC struct {
	Method  string
	Payload map[string]any
}

type mockCallTransport struct {
	mu            sync.Mutex
	selfID        model.ID
	calls         []recordedCallRPC
	dialSession   *mockCallSession
	dialErr       error
	acceptSession *mockCallSession
	acceptErr     error
	acceptCount   atomic.Int32
	dialCount     atomic.Int32
	groupInfoRaw  json.RawMessage
	failMethod    map[string]error
}

func newMockCallTransport(selfID model.ID) *mockCallTransport {
	return &mockCallTransport{
		selfID:     selfID,
		failMethod: map[string]error{},
	}
}

func (m *mockCallTransport) record(method string, payload map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := map[string]any{}
	for k, v := range payload {
		cp[k] = v
	}
	m.calls = append(m.calls, recordedCallRPC{Method: method, Payload: cp})
	if err, ok := m.failMethod[method]; ok {
		return err
	}
	return nil
}

func (m *mockCallTransport) count(method string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		if c.Method == method {
			n++
		}
	}
	return n
}

func (m *mockCallTransport) last(method string) (map[string]any, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.calls) - 1; i >= 0; i-- {
		if m.calls[i].Method == method {
			return m.calls[i].Payload, true
		}
	}
	return nil, false
}

func (m *mockCallTransport) SelfID() model.ID { return m.selfID }
func (m *mockCallTransport) DialMediaCall(_ context.Context, cfg zalo.MediaCallConfig) (callMediaSession, error) {
	m.dialCount.Add(1)
	if err := m.record("DialMediaCall", map[string]any{"calleeId": cfg.CalleeID.String(), "groupId": cfg.GroupID.String(), "isVideo": cfg.IsVideo, "invitees": len(cfg.Invitees)}); err != nil {
		return nil, err
	}
	if m.dialErr != nil {
		return nil, m.dialErr
	}
	if m.dialSession == nil {
		m.dialSession = newMockCallSession(9001)
	}
	return m.dialSession, nil
}
func (m *mockCallTransport) AcceptMediaCall(_ context.Context, ic *zalo.IncomingCall, cfg zalo.MediaCallConfig) (callMediaSession, error) {
	m.acceptCount.Add(1)
	if err := m.record("AcceptMediaCall", map[string]any{"callId": ic.CallID, "isGroup": ic.IsGroup, "isVideo": cfg.IsVideo, "startCameraPaused": cfg.StartCameraPaused}); err != nil {
		return nil, err
	}
	if ic != nil && ic.IsGroup {
		return nil, errors.New("zalo: only 1-1 incoming calls are supported")
	}
	if m.acceptErr != nil {
		return nil, m.acceptErr
	}
	if m.acceptSession == nil {
		m.acceptSession = newMockCallSession(ic.CallID)
	}
	return m.acceptSession, nil
}
func (m *mockCallTransport) NotifyIncomingRinging(_ context.Context, ic *zalo.IncomingCall) error {
	if ic == nil {
		return errors.New("nil incoming call")
	}
	err := m.record("NotifyIncomingRinging", map[string]any{"callId": ic.CallID, "callerId": ic.CallerID.String()})
	if err == nil {
		ic.RingRingSent = true
	}
	return err
}
func (m *mockCallTransport) CancelCall(_ context.Context, calleeID model.ID, callID int, callType int) (json.RawMessage, error) {
	err := m.record("CancelCall", map[string]any{"calleeId": calleeID.String(), "callId": callID, "callType": callType})
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) EndCall(_ context.Context, calleeID model.ID, callID int) (json.RawMessage, error) {
	err := m.record("EndCall", map[string]any{"calleeId": calleeID.String(), "callId": callID})
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GetInfo(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GetInfo", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) HoldReq(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("HoldReq", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) HoldResp(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("HoldResp", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) UnholdReq(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("UnholdReq", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) UnholdResp(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("UnholdResp", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) RequestAudioToVideo(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("RequestAudioToVideo", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) RequestShareScreen(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("RequestShareScreen", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) LogEndCall(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("LogEndCall", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallRingRing(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallRingRing", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallReply(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallReply", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallJoin(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallJoin", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallInvite(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallInvite", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallCancel(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallCancel", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallEnd(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallEnd", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallFinish(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallFinish", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallBroadcast(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallBroadcast", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallInfo(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallInfo", payload)
	if len(m.groupInfoRaw) > 0 {
		return m.groupInfoRaw, err
	}
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallNotify(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallNotify", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallPing(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallPing", payload)
	return json.RawMessage(`{"status":0}`), err
}
func (m *mockCallTransport) GroupCallShareScreen(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	err := m.record("GroupCallShareScreen", payload)
	return json.RawMessage(`{"status":0}`), err
}

func setupMockCallEnv(t *testing.T, tr *mockCallTransport, prepErr error) (*network, func()) {
	t.Helper()
	// Reset global UI state cleanly without touching real account files.
	if activeCall != nil {
		activeCall.hangup()
	}
	dismissSheet()
	modalTitle, modalText, modalAction = "", "", nil
	closeMenu()

	origLocal := local
	origOnline := online
	origGroups := groups
	origPeople := people
	origLive := live
	origSel, origInfo, origOff, origHov, origQ, origU := selected, infoOpen, offset, hovering, query, unread
	origFactory := callTransportFactory
	origPrepare := callMediaPrepareFn
	origCamCheck := callCameraCheckFn
	origRingTimeout := callRingTimeout
	origOfferTimeout := callOfferTimeout
	origReconnectTimeout := callReconnectTimeout
	origStaleWindow := callStaleOfferWindow
	origLogRetryDelays := callLogEndRetryDelays
	origReceiveDisabled := callReceiveDisabled.Load()
	origConnDown := connectionDown.Load()

	// Seed isolated in-memory store with direct & group rows.
	store := inbox.NewPrivate()
	store.Describe("u20001", "My Phan", 0)
	store.Describe("u20002", "Giang Ngô", 0)
	store.Describe("g90001", "Nhóm Sản Phẩm", 14)
	installGroups(store, 4)
	g := groups
	for i := range g.rows {
		if strings.HasPrefix(string(g.rows[i].ID), "u") {
			g.rows[i].Direct = true
		}
	}
	local = nil
	live = true
	callReceiveDisabled.Store(false)
	connectionDown.Store(false)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := &network{
		ctx:         ctx,
		stop:        cancel,
		wg:          &wg,
		c:           &zalo.Client{},
		callSignals: make(chan event.CallSignal, 32),
	}
	online = n
	callTransportFactory = func(*zalo.Client) callTransport { return tr }
	callMediaPrepareFn = func(b *mediaBridge, cfg *zalo.MediaCallConfig) error {
		return prepErr
	}
	callCameraCheckFn = func(context.Context) error { return nil }

	cleanup := func() {
		stopCallTone()
		stopIncomingRingtone()
		dismissAfterCall()
		resetCallRejectTracker()
		resetFloatingCallDragState()
		if activeCall != nil {
			activeCall.hangup()
		}
		cancel()
		wg.Wait()
		dismissSheet()
		modalTitle, modalText, modalAction = "", "", nil
		local = origLocal
		online = origOnline
		groups = origGroups
		people = origPeople
		live = origLive
		selected, infoOpen, offset, hovering, query, unread = origSel, origInfo, origOff, origHov, origQ, origU
		callTransportFactory = origFactory
		callMediaPrepareFn = origPrepare
		callCameraCheckFn = origCamCheck
		callRingTimeout = origRingTimeout
		callOfferTimeout = origOfferTimeout
		callReconnectTimeout = origReconnectTimeout
		callStaleOfferWindow = origStaleWindow
		callLogEndRetryDelays = origLogRetryDelays
		callReceiveDisabled.Store(origReceiveDisabled)
		connectionDown.Store(origConnDown)
	}
	t.Cleanup(cleanup)
	return n, cleanup
}

func waitCallCond(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if online != nil {
			online.tickCalls()
		}
		tickCall()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestCallStateMachine1v1OutgoingAndIncoming(t *testing.T) {
	tr := newMockCallTransport("10001")
	sess := newMockCallSession(41001)
	tr.dialSession = sess
	n, _ := setupMockCallEnv(t, tr, nil)

	// 1. Outgoing 1-1 voice call lifecycle: Preparing -> Dialing -> Ringing -> Connected -> Mute/Speaker -> Hangup.
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	if activeCall == nil {
		t.Fatal("expected activeCall")
	}
	waitCallCond(t, "dialing session attached", func() bool {
		return tr.dialCount.Load() == 1 && activeCall != nil && activeCall.callID == 41001
	})

	sess.triggerRinging()
	waitCallCond(t, "ringing phase", func() bool {
		return activeCall != nil && activeCall.phase == callRinging
	})
	if activeCall.status != "Đang đổ chuông…" {
		t.Fatalf("unexpected ringing status: %q", activeCall.status)
	}

	sess.triggerAnswered()
	waitCallCond(t, "connected phase", func() bool {
		return activeCall != nil && activeCall.phase == callConnected && !activeCall.since.IsZero()
	})

	// Mute mic -> Zalo 12006 polarity: isOnMic=1 means MUTED, 0 means UNMUTED.
	activeCall.muteMic()
	if !activeCall.bridge.muted.Load() {
		t.Fatal("expected mic muted")
	}
	waitCallCond(t, "GetInfo mute signal", func() bool {
		p, ok := tr.last("GetInfo")
		return ok && p["isOnMic"] == 1
	})
	activeCall.muteMic()
	waitCallCond(t, "GetInfo unmute signal", func() bool {
		p, ok := tr.last("GetInfo")
		return ok && p["isOnMic"] == 0
	})

	// Toggle speaker mute.
	activeCall.muteSpeaker()
	if !activeCall.bridge.audio.muted.Load() {
		t.Fatal("expected speaker muted")
	}

	// Hangup -> guaranteed session close, EndCall + LogEndCall, cleanup, call history log.
	callRef := activeCall
	activeCall.hangup()
	if activeCall != nil {
		t.Fatal("activeCall should be nil after hangup")
	}
	if !callRef.released.Load() || sess.closed.Load() != 1 {
		t.Fatalf("expected clean single release: released=%v closed=%d", callRef.released.Load(), sess.closed.Load())
	}
	waitCallCond(t, "EndCall and LogEndCall RPCs", func() bool {
		return tr.count("EndCall") == 1 && tr.count("LogEndCall") == 1
	})
	logs := callHistoryEntries(false, "")
	if len(logs) == 0 || logs[0].Direction != "Cuộc gọi đi" || logs[0].Seconds < 1 || logs[0].Result != "Đã kết nối" {
		t.Fatalf("unexpected call log after outgoing call: %+v", logs)
	}

	// 2. Incoming 1-1 video call: STRICT NO-AUTO-ANSWER invariant!
	inSess := newMockCallSession(41002)
	tr.acceptSession = inSess
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":41002,"uidN":"20001","callType":1}`),
	}
	for range 5 {
		n.tickCalls()
		tickCall()
	}
	if activeCall != nil {
		t.Fatal("INVARIANT VIOLATION: incoming call auto-answered!")
	}
	if tr.acceptCount.Load() != 0 {
		t.Fatalf("INVARIANT VIOLATION: AcceptMediaCall invoked %d times without user consent", tr.acceptCount.Load())
	}
	if n.offer == nil || !n.offer.presented || sheet != nil || incomingCallTypeLabel(n.offer) != "Cuộc gọi video đến" {
		t.Fatalf("expected floating dark incoming video popup without light sheet, got offer=%+v sheet=%v", n.offer, sheet)
	}

	// User explicitly clicks Accept Video on the dark floating incoming call popup.
	g := incomingPopupGeometry(n.offer)
	if !g.hasVideoAccept || !floatingCallClick(g.videoCX, g.videoCY) {
		t.Fatal("failed to click Accept Video on floating incoming call popup")
	}
	if activeCall == nil || !activeCall.incoming || !activeCall.video {
		t.Fatalf("expected incoming video activeCall after user answer: %+v", activeCall)
	}
	waitCallCond(t, "AcceptMediaCall invoked", func() bool { return tr.acceptCount.Load() == 1 })
	inSess.triggerAnswered()
	waitCallCond(t, "incoming call connected", func() bool {
		return activeCall != nil && activeCall.phase == callConnected
	})

	// Pause camera then hangup.
	activeCall.pauseCamera()
	if !activeCall.bridge.paused.Load() {
		t.Fatal("expected camera paused")
	}
	inRef := activeCall
	activeCall.hangup()
	if activeCall != nil || !inRef.released.Load() || inSess.closed.Load() != 1 {
		t.Fatalf("expected clean incoming call teardown: active=%v released=%v closed=%d", activeCall, inRef.released.Load(), inSess.closed.Load())
	}
}

func TestCallIncomingRejectCancelTimeoutAndBusy(t *testing.T) {
	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)

	// A. Explicit user reject sends CancelCall and logs "Đã từ chối".
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":42001,"uidN":"20001","callType":0}`),
	}
	if !n.tickCalls() || n.offer == nil || !n.offer.presented || sheet != nil || activeCall != nil {
		t.Fatal("expected floating dark incoming voice offer popup")
	}
	g := incomingPopupGeometry(n.offer)
	if !floatingCallClick(g.declineCX, g.declineCY) {
		t.Fatal("failed to click Decline on floating incoming call popup")
	}
	if n.offer != nil || activeCall != nil || sheet != nil {
		t.Fatal("offer should be cleared on reject")
	}
	waitCallCond(t, "CancelCall on reject", func() bool { return tr.count("CancelCall") == 1 })
	if logs := callHistoryEntries(false, ""); len(logs) == 0 || logs[0].Result != "Đã từ chối" || logs[0].Reason != "rejected" {
		t.Fatalf("expected rejected log, got %+v", logs)
	}

	// B. Incoming offer ring timeout -> logs Gọi nhỡ, NEVER auto-answers.
	callOfferTimeout = 25 * time.Millisecond
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":42002,"uidN":"20002","callType":1}`),
	}
	n.tickCalls()
	if n.offer == nil || activeCall != nil {
		t.Fatal("expected pending offer before timeout")
	}
	time.Sleep(40 * time.Millisecond)
	if !n.tickCalls() || n.offer != nil || activeCall != nil || sheet != nil {
		t.Fatal("expected expired offer dismissed without auto-answer")
	}
	if tr.acceptCount.Load() != 0 {
		t.Fatal("timed-out offer must never auto-answer")
	}
	if missed := callHistoryEntries(true, ""); len(missed) == 0 || missed[0].CallID != 42002 {
		t.Fatalf("expected missed call log for 42002, got %+v", missed)
	}
	callOfferTimeout = 45 * time.Second

	// C. Busy handling: incoming 1-1 and group offers while already on a call must NOT interrupt activeCall.
	sess := newMockCallSession(42003)
	tr.dialSession = sess
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001"}, nil)
	waitCallCond(t, "active call dialing", func() bool { return activeCall != nil && activeCall.callID == 42003 })
	sess.triggerAnswered()
	waitCallCond(t, "active call connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })

	beforeCancel := tr.count("CancelCall")
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":42004,"uidN":"20002","callType":0}`),
	}
	n.callSignals <- event.CallSignal{
		Action:  "group_request",
		GroupID: "g90001",
		Data:    []byte(`{"callId":42005,"uidN":"20002","groupId":"90001","groupName":"Nhóm Sản Phẩm","callType":1}`),
	}
	n.tickCalls()
	if activeCall == nil || activeCall.callID != 42003 || activeCall.phase != callConnected {
		t.Fatal("incoming calls while busy must not disrupt active call")
	}
	waitCallCond(t, "busy rejection RPCs", func() bool {
		return tr.count("CancelCall") == beforeCancel+1 && tr.count("GroupCallReply") == 1
	})
	activeCall.hangup()

	// D. Outgoing peer busy (answer status=1), peer rejected (status=3), and ring timeout.
	cases := []struct {
		name       string
		callID     int
		signal     *event.CallSignal
		timeout    time.Duration
		wantReason callEndReason
	}{
		{
			name:       "peer_busy",
			callID:     42010,
			signal:     &event.CallSignal{Action: "answer", CallID: 42010, Data: []byte(`{"callId":42010,"status":1}`)},
			wantReason: callEndBusy,
		},
		{
			name:       "peer_rejected",
			callID:     42011,
			signal:     &event.CallSignal{Action: "answer", CallID: 42011, Data: []byte(`{"callId":42011,"status":3}`)},
			wantReason: callEndRejected,
		},
		{
			name:       "ring_timeout",
			callID:     42012,
			timeout:    30 * time.Millisecond,
			wantReason: callEndTimeout,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newMockCallSession(tc.callID)
			tr.dialSession = s
			if tc.timeout > 0 {
				callRingTimeout = tc.timeout
				defer func() { callRingTimeout = 50 * time.Second }()
			}
			beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001"}, nil)
			waitCallCond(t, "call started", func() bool { return activeCall != nil && activeCall.callID == tc.callID })
			ref := activeCall
			if tc.signal != nil {
				n.callSignals <- *tc.signal
			}
			waitCallCond(t, "call ended", func() bool { return activeCall == nil })
			if ref.endReason != tc.wantReason {
				t.Fatalf("endReason=%v want %v", ref.endReason, tc.wantReason)
			}
			if !ref.released.Load() || s.closed.Load() != 1 {
				t.Fatalf("expected session & bridge released on %s", tc.name)
			}
		})
	}
}

func TestCallHoldUpgradeToVideoAndScreenShare(t *testing.T) {
	tr := newMockCallTransport("10001")
	sess := newMockCallSession(43001)
	tr.dialSession = sess
	n, _ := setupMockCallEnv(t, tr, nil)

	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	waitCallCond(t, "dialing", func() bool { return activeCall != nil && activeCall.callID == 43001 })
	sess.triggerAnswered()
	waitCallCond(t, "connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })

	// 1. Screen share ON -> OFF via RequestShareScreen (12064).
	if err := activeCall.toggleScreenShare(); err != nil {
		t.Fatalf("toggleScreenShare on failed: %v", err)
	}
	if !activeCall.screenSharing {
		t.Fatal("expected screenSharing=true")
	}
	if p, ok := tr.last("RequestShareScreen"); !ok || p["status"] != 1 {
		t.Fatalf("expected RequestShareScreen status=1, got %v", p)
	}
	// Remote share screen event updates remoteScreenShare.
	n.callSignals <- event.CallSignal{Action: "requestsharescreen", CallID: 43001, Data: []byte(`{"callId":43001,"status":1}`)}
	n.tickCalls()
	if !activeCall.remoteScreenShare {
		t.Fatal("expected remoteScreenShare=true")
	}

	// 2. Local Hold -> HoldReq (11307), auto-mutes mic, turns off screenShare; Unhold -> UnholdReq (11309), restores pre-hold mic.
	if err := activeCall.setHold(true); err != nil {
		t.Fatalf("setHold(true) failed: %v", err)
	}
	if activeCall.phase != callHeld || !activeCall.localHold || !activeCall.bridge.muted.Load() || activeCall.screenSharing {
		t.Fatalf("unexpected state while held: phase=%v localHold=%v muted=%v share=%v", activeCall.phase, activeCall.localHold, activeCall.bridge.muted.Load(), activeCall.screenSharing)
	}
	if tr.count("HoldReq") != 1 {
		t.Fatalf("expected HoldReq RPC, got %d", tr.count("HoldReq"))
	}
	waitCallCond(t, "share OFF sent on hold", func() bool {
		last, ok := tr.last("RequestShareScreen")
		return ok && last["status"] == 0
	})
	if err := activeCall.setHold(false); err != nil {
		t.Fatalf("setHold(false) failed: %v", err)
	}
	if activeCall.phase != callConnected || activeCall.localHold || activeCall.bridge.muted.Load() {
		t.Fatalf("expected mic and connected state restored after unhold")
	}
	if tr.count("UnholdReq") != 1 {
		t.Fatalf("expected UnholdReq RPC, got %d", tr.count("UnholdReq"))
	}

	// 3. Remote Hold / Unhold -> sends HoldResp (11308) / UnholdResp (11310).
	n.callSignals <- event.CallSignal{Action: "holdreq", CallID: 43001, Data: []byte(`{"callId":43001}`)}
	n.tickCalls()
	if activeCall.phase != callHeld || !activeCall.remoteHold {
		t.Fatal("expected callHeld on remote holdreq")
	}
	waitCallCond(t, "HoldResp sent", func() bool { return tr.count("HoldResp") == 1 })

	n.callSignals <- event.CallSignal{Action: "unholdreq", CallID: 43001, Data: []byte(`{"callId":43001}`)}
	n.tickCalls()
	if activeCall.phase != callConnected || activeCall.remoteHold {
		t.Fatal("expected callConnected on remote unholdreq")
	}
	waitCallCond(t, "UnholdResp sent", func() bool { return tr.count("UnholdResp") == 1 })

	// 4. Voice -> Video upgrade:
	// First simulate peer request: must NOT auto-enable camera!
	n.callSignals <- event.CallSignal{Action: "requestaudio2video", CallID: 43001, Data: []byte(`{"callId":43001}`)}
	n.tickCalls()
	if activeCall.video || !activeCall.pendingVideoUpgrade {
		t.Fatalf("peer upgrade request must require explicit consent: video=%v pending=%v", activeCall.video, activeCall.pendingVideoUpgrade)
	}
	activeCall.declineVideoUpgrade()
	if activeCall.pendingVideoUpgrade || activeCall.video {
		t.Fatal("declineVideoUpgrade should clear pending upgrade without enabling video")
	}

	// Missing camera during upgrade must fail cleanly while keeping voice call alive!
	callCameraCheckFn = func(context.Context) error { return ErrCameraUnavailable }
	if err := activeCall.upgradeToVideo(); !errors.Is(err, ErrCameraUnavailable) {
		t.Fatalf("expected ErrCameraUnavailable, got %v", err)
	}
	if activeCall.video || activeCall.phase != callConnected || !strings.Contains(activeCall.warning, "camera") {
		t.Fatalf("voice call must stay connected with camera warning on failed upgrade: video=%v phase=%v warn=%q", activeCall.video, activeCall.phase, activeCall.warning)
	}

	// Camera available -> upgrades cleanly via RequestAudioToVideo (12056) + GetInfo (12006).
	callCameraCheckFn = func(context.Context) error { return nil }
	if err := activeCall.upgradeToVideo(); err != nil {
		t.Fatalf("upgradeToVideo failed: %v", err)
	}
	if !activeCall.video || activeCall.bridge.surface == nil {
		t.Fatal("expected video=true and videoSurface created after upgrade")
	}
	if tr.count("RequestAudioToVideo") < 1 {
		t.Fatal("expected RequestAudioToVideo RPC")
	}
	activeCall.hangup()
}

func TestCallGroupStateMachine12ParticipantsAndHostPermissions(t *testing.T) {
	tr := newMockCallTransport("10001")
	sess := newMockCallSession(44001)
	tr.dialSession = sess
	n, _ := setupMockCallEnv(t, tr, nil)

	// 1. Outgoing group call as HOST with 10 initial invitees + 2 invited mid-call = 13 total participants!
	invitees := make([]model.ID, 10)
	names := map[model.ID]string{}
	for i := range 10 {
		id := model.ID(fmt.Sprintf("300%02d", i+1))
		invitees[i] = id
		names[id] = fmt.Sprintf("Thành viên %d", i+1)
	}
	beginCallWithNames("Nhóm Sản Phẩm", zalo.MediaCallConfig{
		GroupID:  "g90001",
		IsVideo:  true,
		Invitees: invitees,
	}, nil, names)
	if activeCall == nil || !activeCall.isGroup || !activeCall.isHost {
		t.Fatalf("expected host group call: %+v", activeCall)
	}
	waitCallCond(t, "group dial connected", func() bool { return tr.dialCount.Load() == 1 && activeCall.callID == 44001 })
	sess.triggerAnswered()
	waitCallCond(t, "group connected", func() bool { return activeCall.phase == callConnected })

	// Invite 2 additional members -> 13 active participants (>10!).
	if err := activeCall.inviteParticipants([]model.ID{"30011", "30012"}, map[model.ID]string{"30011": "Minh Anh", "30012": "Quốc Bảo"}); err != nil {
		t.Fatalf("inviteParticipants failed: %v", err)
	}
	if tr.count("GroupCallInvite") != 1 {
		t.Fatalf("expected GroupCallInvite RPC, got %d", tr.count("GroupCallInvite"))
	}
	activeList := activeCall.activeParticipants()
	if len(activeList) != 13 {
		t.Fatalf("expected 13 active participants (self + 12 peers), got %d", len(activeList))
	}

	// Verify pagination layout for 13 participants: page 0 = 12 tiles, page 1 = 1 tile.
	tiles0, page0, totalPages := activeCall.groupTileRects(0, 0, 840, 420)
	if totalPages != 2 || page0 != 0 || len(tiles0) != 12 {
		t.Fatalf("unexpected page 0 grid: tiles=%d page=%d total=%d", len(tiles0), page0, totalPages)
	}
	activeCall.participantPage = 1
	tiles1, page1, _ := activeCall.groupTileRects(0, 0, 840, 420)
	if page1 != 1 || len(tiles1) != 1 {
		t.Fatalf("unexpected page 1 grid: tiles=%d page=%d", len(tiles1), page1)
	}

	// Group screen share uses GroupCallShareScreen (12044).
	if err := activeCall.setScreenShare(true); err != nil {
		t.Fatalf("group screen share failed: %v", err)
	}
	if tr.count("GroupCallShareScreen") != 1 {
		t.Fatal("expected GroupCallShareScreen RPC")
	}

	// Host controls: mute participant, kick participant, cannot kick self, end call for all!
	if err := activeCall.muteParticipant("30001"); err != nil {
		t.Fatalf("host muteParticipant failed: %v", err)
	}
	if p := activeCall.findParticipantLocked("30001"); p == nil || !p.MicMuted {
		t.Fatal("expected participant 30001 muted")
	}
	if err := activeCall.kickParticipant("10001"); !errors.Is(err, ErrCallInvalidTarget) {
		t.Fatalf("host kicking self should fail with ErrCallInvalidTarget, got %v", err)
	}
	if err := activeCall.kickParticipant("30002"); err != nil {
		t.Fatalf("host kickParticipant failed: %v", err)
	}
	if len(activeCall.activeParticipants()) != 12 {
		t.Fatalf("expected 12 active participants after kick, got %d", len(activeCall.activeParticipants()))
	}
	if err := activeCall.refreshGroupCallInfo(); err != nil {
		t.Fatalf("refreshGroupCallInfo failed: %v", err)
	}
	if tr.count("GroupCallInfo") != 1 {
		t.Fatal("expected GroupCallInfo RPC")
	}

	// Single member busy/rejected in group must NOT kill the whole group call!
	n.callSignals <- event.CallSignal{Action: "group_answer", CallID: 44001, Data: []byte(`{"callId":44001,"userId":"30003","status":1}`)}
	n.tickCalls()
	if activeCall == nil || activeCall.phase != callConnected {
		t.Fatal("single busy participant must not end group call")
	}

	// Host ends call for all.
	hostRef := activeCall
	if err := activeCall.endGroupCallForAll(); err != nil {
		t.Fatalf("endGroupCallForAll failed: %v", err)
	}
	if activeCall != nil || hostRef.endReason != callEndHostEnded || !hostRef.released.Load() {
		t.Fatalf("expected group call ended for all and cleaned up")
	}
	if tr.count("GroupCallEnd") < 1 || tr.count("GroupCallFinish") < 1 {
		t.Fatalf("expected GroupCallEnd and GroupCallFinish RPCs")
	}

	// 2. Incoming group call as NON-HOST: never auto-answers, joins via group signaling (never 1-1 AcceptMediaCall),
	//    and strictly denies host commands!
	tr.groupInfoRaw = json.RawMessage(`{"hostCall":"20001","partners":["20001","20002","10001"]}`)
	n.callSignals <- event.CallSignal{
		Action:  "group_request",
		GroupID: "g90001",
		Data:    []byte(`{"callId":44002,"uidN":"20001","hostCall":"20001","groupId":"90001","groupName":"Nhóm Sản Phẩm","callType":1,"partners":["20001","20002"]}`),
	}
	for range 4 {
		n.tickCalls()
		tickCall()
	}
	if activeCall != nil || n.offer == nil || !n.offer.presented || sheet != nil || incomingCallTypeLabel(n.offer) != "Cuộc gọi video nhóm đến" {
		t.Fatalf("expected floating incoming group video offer without light sheet or auto-answer: active=%v offer=%+v sheet=%v", activeCall, n.offer, sheet)
	}
	// Click Accept Video ("Tham gia video") on the floating incoming popup.
	gg := incomingPopupGeometry(n.offer)
	if !gg.hasVideoAccept || !floatingCallClick(gg.videoCX, gg.videoCY) {
		t.Fatal("failed to click Accept Video on floating incoming group call popup")
	}
	waitCallCond(t, "incoming group call joined", func() bool {
		return activeCall != nil && activeCall.phase == callConnected && activeCall.signalingOnly
	})
	if tr.acceptCount.Load() != 0 {
		t.Fatal("incoming group call must NOT call 1-1 AcceptMediaCall")
	}
	if tr.count("GroupCallRingRing") != 1 || tr.count("GroupCallReply") < 1 || tr.count("GroupCallJoin") != 1 {
		t.Fatalf("expected GroupCallRingRing/Reply/Join RPCs, got ring=%d reply=%d join=%d",
			tr.count("GroupCallRingRing"), tr.count("GroupCallReply"), tr.count("GroupCallJoin"))
	}

	// Non-host permission enforcement: all host controls MUST return ErrCallPermissionDenied!
	if activeCall.canHostControl() {
		t.Fatal("non-host must not have host control permission")
	}
	if err := activeCall.muteParticipant("20002"); !errors.Is(err, ErrCallPermissionDenied) {
		t.Fatalf("non-host muteParticipant must fail with ErrCallPermissionDenied, got %v", err)
	}
	if err := activeCall.kickParticipant("20002"); !errors.Is(err, ErrCallPermissionDenied) {
		t.Fatalf("non-host kickParticipant must fail with ErrCallPermissionDenied, got %v", err)
	}
	if err := activeCall.endGroupCallForAll(); !errors.Is(err, ErrCallPermissionDenied) {
		t.Fatalf("non-host endGroupCallForAll must fail with ErrCallPermissionDenied, got %v", err)
	}

	// Host force-mutes us via group_broadcast -> local mic muted with warning.
	n.callSignals <- event.CallSignal{
		Action: "group_broadcast",
		CallID: 44002,
		Data:   []byte(`{"callId":44002,"hostCall":"20001","hostCmd":"mute_audio","targetId":"10001"}`),
	}
	n.tickCalls()
	if !activeCall.bridge.muted.Load() || !strings.Contains(activeCall.warning, "tắt mic") {
		t.Fatalf("expected host force-mute applied: muted=%v warn=%q", activeCall.bridge.muted.Load(), activeCall.warning)
	}

	// Host kicks us -> immediate termination with callEndKicked and cleanup!
	guestRef := activeCall
	n.callSignals <- event.CallSignal{
		Action: "group_notify",
		CallID: 44002,
		Data:   []byte(`{"callId":44002,"hostCall":"20001","hostCmd":"kick","targetId":"10001"}`),
	}
	n.tickCalls()
	if activeCall != nil || guestRef.endReason != callEndKicked || !guestRef.released.Load() {
		t.Fatalf("expected call terminated by host kick: active=%v reason=%v released=%v", activeCall, guestRef.endReason, guestRef.released.Load())
	}

	// 3. Join-by-link validation & honest unsupported error in live mode (no deprecated stub calls, no fake join!).
	if _, err := parseGroupCallLink("http://bad.example/foo"); !errors.Is(err, ErrCallInvalidLink) {
		t.Fatalf("expected ErrCallInvalidLink, got %v", err)
	}
	if err := joinGroupCallByLink("https://call.zalo.me/abc12345"); !errors.Is(err, zalo.ErrUnsupportedOperation) {
		t.Fatalf("expected explicit ErrUnsupportedOperation in live mode, got %v", err)
	}
	if activeCall != nil {
		t.Fatal("unsupported live join-by-link must not create fake activeCall")
	}
}

func TestCallMissingDevicesAndAbruptDisconnectCleanup(t *testing.T) {
	// A. Missing devices (FFmpeg, mic, speaker, camera) all fail cleanly with exact Zalo PC messages & zero leaks.
	deviceCases := []struct {
		name      string
		err       error
		video     bool
		wantMatch string
	}{
		{"missing_ffmpeg", ErrFFmpegUnavailable, false, "FFmpeg"},
		{"missing_mic", ErrMicUnavailable, false, "micro"},
		{"missing_speaker", ErrSpeakerUnavailable, false, "loa/tai nghe"},
		{"missing_camera", ErrCameraUnavailable, true, "camera"},
	}
	for _, tc := range deviceCases {
		t.Run(tc.name, func(t *testing.T) {
			tr := newMockCallTransport("10001")
			setupMockCallEnv(t, tr, tc.err)
			beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: tc.video}, nil)
			ref := activeCall
			waitCallCond(t, "device error teardown", func() bool { return activeCall == nil })
			if ref.endReason != callEndDeviceError || !strings.Contains(ref.status, tc.wantMatch) {
				t.Fatalf("unexpected device error state: reason=%v status=%q", ref.endReason, ref.status)
			}
			if !ref.released.Load() {
				t.Fatal("expected bridge/resources released after device error")
			}
			if tr.dialCount.Load() != 0 {
				t.Fatal("DialMediaCall must not be called when device preparation fails")
			}
			if activeMediaProcs.Load() != 0 {
				t.Fatalf("leaked media processes: %d", activeMediaProcs.Load())
			}
		})
	}

	// B. Abrupt disconnect & session telemetry stats (CORE-0397).
	tr := newMockCallTransport("10001")
	sess := newMockCallSession(45001)
	tr.dialSession = sess
	setupMockCallEnv(t, tr, nil)

	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: true}, nil)
	waitCallCond(t, "call dialing", func() bool { return activeCall != nil && activeCall.callID == 45001 })
	sess.triggerAnswered()
	waitCallCond(t, "call connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })

	// Verify MediaCallSession.Stats() quality classification: healthy -> unstable -> recovered.
	t0 := time.Now()
	sess.setStats(zalo.MediaCallStats{AudioTxPackets: 50, AudioRxPackets: 48, RTCPRxPackets: 2})
	activeCall.sampleSessionStats(t0)
	if activeCall.sessionStats().AudioTxPackets != 50 {
		t.Fatal("sessionStats did not read mock stats")
	}
	sess.setStats(zalo.MediaCallStats{AudioTxPackets: 120, AudioRxPackets: 48, RTCPRxPackets: 2})
	if !activeCall.sampleSessionStats(t0.Add(3 * time.Second)) {
		t.Fatal("expected quality degradation change")
	}
	if activeCall.signalQuality != 1 || activeCall.warning != "Kết nối không ổn định" {
		t.Fatalf("expected degraded quality=1 & warning, got q=%d warn=%q", activeCall.signalQuality, activeCall.warning)
	}
	sess.setStats(zalo.MediaCallStats{AudioTxPackets: 170, AudioRxPackets: 96, RTCPRxPackets: 4})
	activeCall.sampleSessionStats(t0.Add(6 * time.Second))
	if activeCall.signalQuality != 3 || activeCall.warning != "" {
		t.Fatalf("expected recovered quality=3 & cleared warning, got q=%d warn=%q", activeCall.signalQuality, activeCall.warning)
	}

	// Abrupt network disconnect -> reconnect timeout -> clean teardown!
	callReconnectTimeout = 25 * time.Millisecond
	ref := activeCall
	connectionDown.Store(true)
	tickCall()
	if ref.phase != callReconnecting {
		t.Fatalf("expected callReconnecting on connectionDown, got %v", ref.phase)
	}
	time.Sleep(40 * time.Millisecond)
	waitCallCond(t, "disconnect teardown", func() bool { return activeCall == nil })
	if ref.endReason != callEndDisconnected || !ref.released.Load() || sess.closed.Load() != 1 {
		t.Fatalf("expected clean disconnect cleanup: reason=%v released=%v closed=%d", ref.endReason, ref.released.Load(), sess.closed.Load())
	}
	if logs := callHistoryEntries(false, ""); len(logs) == 0 || logs[0].Reason != "disconnected" {
		t.Fatalf("expected disconnected log entry, got %+v", logs)
	}
}

func TestCallHistoryCRUDAndTimelineCardProviderF053(t *testing.T) {
	testSampleSocial(t)
	clearCallHistory()

	// Pick the first direct, non-left conversation in sampleDB for redial testing.
	directIdx := -1
	for i, r := range groups.rows {
		if r.Direct && !r.Left {
			directIdx = i
			break
		}
	}
	if directIdx < 0 {
		t.Fatal("sampleDB missing a direct conversation")
	}
	directID := groups.rows[directIdx].ID

	// 1. Insert 265 entries -> capped at exactly 250, newest first!
	base := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC).UnixMilli()
	for i := range 265 {
		res := "Đã kết nối"
		sec := 30 + i
		reason := "normal"
		dir := "Cuộc gọi đi"
		if i%5 == 0 {
			dir = "Cuộc gọi đến"
			res = "Gọi nhỡ"
			sec = 0
			reason = "missed"
		}
		addCallLog(callLogEntry{
			Thread:    directID,
			Name:      fmt.Sprintf("Peer %03d", i),
			Direction: dir,
			Result:    res,
			Video:     i%2 == 0,
			When:      base + int64(i)*60_000,
			Seconds:   sec,
			CallID:    50000 + i,
			Reason:    reason,
		})
	}
	all := callHistoryEntries(false, "")
	if len(all) != callHistoryCap {
		t.Fatalf("expected call history cap=%d, got %d", callHistoryCap, len(all))
	}
	if all[0].Name != "Peer 264" || all[len(all)-1].Name != "Peer 015" {
		t.Fatalf("expected newest=Peer 264 oldest=Peer 015, got %q..%q", all[0].Name, all[len(all)-1].Name)
	}

	// 2. Missed filter & search query filter.
	missed := callHistoryEntries(true, "")
	if len(missed) != 50 {
		t.Fatalf("expected 50 missed entries in 15..264, got %d", len(missed))
	}
	found := callHistoryEntries(false, "Peer 260")
	if len(found) != 1 || found[0].CallID != 50260 {
		t.Fatalf("expected search match Peer 260, got %+v", found)
	}

	// 3. Delete single row and verify persistence across organizer reload.
	target := all[0]
	if !deleteCallLog(target) {
		t.Fatal("deleteCallLog failed")
	}
	groups.personal = nil // force reload from sample DB
	reloaded := callHistoryEntries(false, "")
	if len(reloaded) != callHistoryCap-1 || reloaded[0].Name != "Peer 263" {
		t.Fatalf("delete did not persist: len=%d first=%q", len(reloaded), reloaded[0].Name)
	}

	// 4. Redial from call card dials 1-1 directly (no extra confirm modal per P6C-21+), rejects empty/unknown.
	if redialFromCallCard("", false) {
		t.Fatal("redial with empty thread should return false")
	}
	if !redialFromCallCard(directID, true) || modalTitle != "" || activeCall == nil || !activeCall.video {
		t.Fatalf("expected direct 1-1 redial without confirm modal, got modal=%q activeCall=%+v", modalTitle, activeCall)
	}
	activeCall.hangup()
	dismissSheet()

	// 5. F-053 Timeline Call Card Data Provider (exact Zalo PC r6Qt/MpDm strings + inbox.CallCard round-trip).
	if got := formatCallDurationVN(0); got != "0 phút 0 giây" {
		t.Fatalf("formatCallDurationVN(0)=%q", got)
	}
	if got := formatCallDurationVN(3725); got != "1 giờ 2 phút 5 giây" {
		t.Fatalf("formatCallDurationVN(3725)=%q", got)
	}

	cardCases := []struct {
		entry      callLogEntry
		wantTitle  string
		wantSub    string
		wantDanger bool
		wantMissed bool
	}{
		{
			entry:     callLogEntry{Thread: "u1", Name: "An", Direction: "Cuộc gọi đi", Result: "Đã kết nối", Seconds: 95, Video: false},
			wantTitle: "Cuộc gọi thoại đi",
			wantSub:   "1 phút 35 giây",
		},
		{
			entry:     callLogEntry{Thread: "u1", Name: "An", Direction: "Cuộc gọi đi", Result: "Người nhận bận", Reason: "busy", Video: true},
			wantTitle: "Người nhận bận",
			wantSub:   "Cuộc gọi video",
		},
		{
			entry:     callLogEntry{Thread: "u1", Name: "An", Direction: "Cuộc gọi đi", Result: "Bạn đã hủy", Reason: "canceled", Video: false},
			wantTitle: "Bạn đã hủy",
			wantSub:   "Cuộc gọi thoại",
		},
		{
			entry:      callLogEntry{Thread: "u1", Name: "An", Direction: "Cuộc gọi đến", Result: "Gọi nhỡ", Reason: "missed", Video: true},
			wantTitle:  "Bạn bị nhỡ",
			wantSub:    "Cuộc gọi video",
			wantDanger: true,
			wantMissed: true,
		},
		{
			entry:     callLogEntry{Thread: "g1", Name: "Team", Direction: "Cuộc gọi đi", Result: "Đã kết nối", Seconds: 120, Video: true, Group: true, Participants: 5},
			wantTitle: "Cuộc gọi video nhóm",
			wantSub:   "2 phút 0 giây · 5 người",
		},
	}
	for _, tc := range cardCases {
		pres := callCardFromLog(tc.entry)
		if pres.Title != tc.wantTitle || pres.Subtitle != tc.wantSub || pres.Danger != tc.wantDanger || pres.CallbackLabel != "GỌI LẠI" || pres.AssetName == "" {
			t.Fatalf("callCardFromLog(%+v) = %+v; want title=%q sub=%q danger=%v", tc.entry, pres, tc.wantTitle, tc.wantSub, tc.wantDanger)
		}
		msg := callLogToInboxMessage(tc.entry)
		card := msg.Card()
		if card.Type != inbox.MsgTypeCall || card.Call == nil {
			t.Fatalf("callLogToInboxMessage did not round-trip to inbox.MsgTypeCall: %+v", card)
		}
		if card.Call.Missed != tc.wantMissed || card.Call.GroupCall != tc.entry.Group || card.Call.DurationSec != int64(tc.entry.Seconds) {
			t.Fatalf("round-trip CallCard mismatch: got %+v for %+v", card.Call, tc.entry)
		}
		fromInbox := callCardFromInbox(card.Call, msg.Self)
		if fromInbox.CallbackLabel != "GỌI LẠI" || fromInbox.Missed != tc.wantMissed {
			t.Fatalf("callCardFromInbox mismatch: %+v", fromInbox)
		}
	}
}

func TestCallWindowUIControlsShortcutsAndSampleSimulation(t *testing.T) {
	testSampleSocial(t)
	// Ensure sample mode NEVER invokes device preparation or live transport!
	origPrepare := callMediaPrepareFn
	origFactory := callTransportFactory
	defer func() {
		callMediaPrepareFn = origPrepare
		callTransportFactory = origFactory
		if activeCall != nil {
			activeCall.hangup()
		}
		dismissSheet()
	}()
	prepareCalled := false
	callMediaPrepareFn = func(*mediaBridge, *zalo.MediaCallConfig) error {
		prepareCalled = true
		return errors.New("sample mode must never open devices")
	}
	callTransportFactory = func(*zalo.Client) callTransport {
		t.Fatal("sample mode must never create live call transport")
		return nil
	}

	// Start sample 1-1 voice call.
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "u1", IsVideo: false}, nil)
	if activeCall == nil || !activeCall.sample || activeCall.phase != callConnected {
		t.Fatalf("expected active sample call: %+v", activeCall)
	}
	if prepareCalled {
		t.Fatal("sample call opened media devices!")
	}

	// Test keyboard shortcuts via sheet.keyMods: M (mic), S (speaker), Esc (minimize), restore, Ctrl+Enter (hangup).
	sheet.keyMods('m', false, false)
	if !activeCall.bridge.muted.Load() {
		t.Fatal("M shortcut did not toggle mic")
	}
	sheet.keyMods('s', false, false)
	if !activeCall.bridge.audio.muted.Load() {
		t.Fatal("S shortcut did not toggle speaker")
	}
	// Upgrade to video in sample mode without opening real camera!
	if err := activeCall.upgradeToVideo(); err != nil || !activeCall.video {
		t.Fatalf("sample upgradeToVideo failed: err=%v video=%v", err, activeCall.video)
	}
	sheet.keyMods('v', false, false)
	if !activeCall.bridge.paused.Load() {
		t.Fatal("V shortcut did not pause camera")
	}
	// Toggle screen share and check floating mini-bar indicator on Esc minimize!
	if err := activeCall.toggleScreenShare(); err != nil || !activeCall.screenSharing {
		t.Fatalf("sample screen share failed: %v", err)
	}
	sheet.keyMods(27, false, false) // Esc minimizes call window
	if sheet != nil || activeCall == nil {
		t.Fatalf("Esc must minimize call window while keeping call active: sheet=%v active=%v", sheet, activeCall)
	}
	ind := activeCall.indicator()
	if !strings.Contains(ind, "My Phan") || !strings.Contains(ind, "Chia sẻ màn hình") {
		t.Fatalf("unexpected minimized indicator: %q", ind)
	}

	// Restore via left-rail callDirectory() then hangup via Ctrl+Enter!
	callDirectory()
	if sheet == nil || sheet != activeCall.screen {
		t.Fatal("callDirectory while in call should restore call window")
	}
	sheet.keyMods(13, true, false) // Ctrl+Enter hangup
	if activeCall != nil || sheet != nil {
		t.Fatal("Ctrl+Enter should hangup active call")
	}

	// Optional SDL render verification (headless/dummy audio when TEST_GPU=1).
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	// 1. Render Real Zalo PC portrait 1-1 voice call window with blurred avatar backdrop,
	//    50px #0A0A0A 3-zone bottom bar (ZERO Hold/Speaker buttons!), pending video upgrade + screen share banners.
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "u1", IsVideo: false}, nil)
	activeCall.pendingVideoUpgrade = true
	activeCall.screenSharing = true
	scene()
	if snapDir := os.Getenv("CALL_SNAP_DIR"); snapDir != "" {
		snap(filepath.Join(snapDir, "call-1v1-dark.png"))
	}
	// Verify Real Zalo PC bottom bar: NO "Giữ máy" (Hold) and NO "Tắt loa" (Speaker),
	// Camera disabled on 1-1 voice, End Call centered between Camera & Mic, clicking Mic mutes!
	x, y, w, h := activeCall.bounds()
	bl := activeCall.barLayout(x, y, w, h)
	var micBtn, camBtn, endBtn *callBarBtn
	for i := range bl.buttons {
		b := &bl.buttons[i]
		if strings.Contains(b.tooltip, "Giữ") || strings.Contains(b.tooltip, "Tắt loa") {
			t.Fatalf("invented button leaked into bottom bar: %+v", *b)
		}
		switch b.id {
		case "mic":
			micBtn = b
		case "cam":
			camBtn = b
		case "end":
			endBtn = b
		}
	}
	if micBtn == nil || camBtn == nil || endBtn == nil {
		t.Fatalf("missing core center buttons (cam/end/mic): %+v", bl.buttons)
	}
	if !camBtn.disabled {
		t.Fatal("Camera button must be disabled on 1-1 voice call")
	}
	if !(camBtn.cx < endBtn.cx && endBtn.cx < micBtn.cx) {
		t.Fatalf("Center button order wrong: cam=%d end=%d mic=%d (want cam < end < mic)", camBtn.cx, endBtn.cx, micBtn.cx)
	}
	activeCall.click(micBtn.cx, micBtn.cy) // mic toggle
	if !activeCall.bridge.muted.Load() {
		t.Fatal("clicking mic button did not mute")
	}
	activeCall.hangup()

	// 2. Render 13-participant dark group call tile grid & verify overlay minimize / More menu!
	inv := make([]model.ID, 12)
	nm := map[model.ID]string{}
	for i := range 12 {
		id := model.ID(fmt.Sprintf("gmem-%d", i+1))
		inv[i] = id
		nm[id] = fmt.Sprintf("Thành viên %d", i+1)
	}
	beginCallWithNames("Ăn vật hội", zalo.MediaCallConfig{GroupID: groups.rows[0].ID, IsVideo: true, Invitees: inv}, nil, nm)
	activeCall.participants[1].Speaking = true
	activeCall.participants[2].MicMuted = true
	activeCall.participants[3].SharingScreen = true
	scene()
	if snapDir := os.Getenv("CALL_SNAP_DIR"); snapDir != "" {
		snap(filepath.Join(snapDir, "call-group-13-dark.png"))
	}
	// Verify overlay corner minimize button minimizes call cleanly (no fake 48px header!).
	gx, gy, gw, _ := activeCall.bounds()
	minBtn, _ := activeCall.overlayCornerBtns(gx, gy, gw)
	activeCall.click(int(minBtn.X+minBtn.W/2), int(minBtn.Y+minBtn.H/2))
	if sheet != nil || activeCall == nil || !activeCall.isMinimized() {
		t.Fatal("overlay minimize click should minimize call window")
	}
	scene() // draw 300x200 Mini-PiP + green dot on left rail!
	activeCall.hangup()

	// 3. Render Call History sheet.
	callHistory()
	scene()
	if snapDir := os.Getenv("CALL_SNAP_DIR"); snapDir != "" {
		snap(filepath.Join(snapDir, "call-history.png"))
	}
	dismissSheet()
}

// TestCallUpstreamParityStaleRetryAndWireRules verifies upstream Zalo PC
// compact-app-pc.pretty.js parity (audit #98):
//   - 60s stale window for BOTH 1-1 request and group_request
//   - !getSettingNotifyCall() (receiveIncomingCallsEnabled()==false) drops offers
//   - inCallStatus: "zalo" on incoming busy offer while already calling
//   - logendcall Fibonacci [1,1,2,3,5,8,13]s retry on network error and API code 112,
//     and non-retry on permanent API errors
//   - exact upstream typo'd recommened.{misscall,calltime,calling,receivecall} actions
func TestCallUpstreamParityStaleRetryAndWireRules(t *testing.T) {
	// 1. Default Fibonacci retry schedule must match upstream [1, 1, 2, 3, 5, 8, 13]s.
	wantFib := []time.Duration{
		1 * time.Second, 1 * time.Second, 2 * time.Second,
		3 * time.Second, 5 * time.Second, 8 * time.Second, 13 * time.Second,
	}
	if len(callLogEndRetryDelays) != len(wantFib) {
		t.Fatalf("unexpected retry schedule len=%d want=%d", len(callLogEndRetryDelays), len(wantFib))
	}
	for i, d := range wantFib {
		if callLogEndRetryDelays[i] != d {
			t.Fatalf("retry delay[%d]=%v want=%v", i, callLogEndRetryDelays[i], d)
		}
	}

	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)

	// 2. 60s stale drop for BOTH 1-1 request and group_request.
	staleTS := time.Now().Add(-65 * time.Second).UnixMilli()
	freshTS := time.Now().Add(-15 * time.Second).UnixMilli()

	stale1v1 := event.CallSignal{
		Action: "request",
		CallID: 8801,
		Data: json.RawMessage(fmt.Sprintf(
			`{"callId":8801,"uidN":"20001","ts":%d,"servers":[{"rtp":"127.0.0.1:4000","rtcp":"127.0.0.1:4001"}]}`,
			staleTS,
		)),
	}
	if _, err := parseIncomingOfferSignal(stale1v1); err == nil {
		t.Fatal("1-1 request older than 60s must be dropped")
	}

	staleGrp := event.CallSignal{
		Action:  "group_request",
		CallID:  8802,
		GroupID: "g90001",
		Data: json.RawMessage(fmt.Sprintf(
			`{"callId":8802,"groupId":"90001","hostCall":"20001","ts":%d,"callType":5}`,
			staleTS,
		)),
	}
	if _, err := parseIncomingOfferSignal(staleGrp); err == nil {
		t.Fatal("group_request older than 60s must be dropped")
	}

	freshGrp := event.CallSignal{
		Action:  "group_request",
		CallID:  8803,
		GroupID: "g90001",
		Data: json.RawMessage(fmt.Sprintf(
			`{"callId":8803,"groupId":"90001","hostCall":"20001","ts":%d,"callType":5}`,
			freshTS,
		)),
	}
	if _, err := parseIncomingOfferSignal(freshGrp); err != nil {
		t.Fatalf("fresh group_request (<60s) should parse, got %v", err)
	}

	// 3. !receiveIncomingCallsEnabled() drops incoming request & group_request.
	setReceiveIncomingCalls(false)
	n.callSignals <- freshGrp
	n.tickCalls()
	if n.offer != nil {
		t.Fatal("incoming call offer must be ignored when incoming call notifications are disabled")
	}
	setReceiveIncomingCalls(true)

	// 4. Incoming group offer while already calling tags inCallStatus="zalo".
	n.callSignals <- event.CallSignal{
		Action: "request",
		CallID: 8810,
		Data: json.RawMessage(fmt.Sprintf(
			`{"callId":8810,"uidN":"20001","ts":%d,"servers":[{"rtp":"127.0.0.1:4000","rtcp":"127.0.0.1:4001"}]}`,
			freshTS,
		)),
	}
	n.tickCalls()
	if n.offer == nil {
		t.Fatal("expected initial incoming offer to be queued")
	}
	n.callSignals <- freshGrp
	n.tickCalls()
	waitCallCond(t, "GroupCallReply busy with inCallStatus", func() bool { return tr.count("GroupCallReply") >= 1 })
	replyPayload, ok := tr.last("GroupCallReply")
	if !ok {
		t.Fatal("expected GroupCallReply payload")
	}
	gotInCall, _ := replyPayload["inCallStatus"].(string)
	if gotInCall != "zalo" {
		t.Fatalf("busy GroupCallReply inCallStatus=%q want %q", gotInCall, "zalo")
	}
	n.offer = nil
	stopIncomingRingtone()
	dismissSheet()

	// 5. sendLogEndCallWithRetry: API code 112 retries and succeeds on 3rd attempt.
	callLogEndRetryDelays = []time.Duration{
		time.Millisecond, time.Millisecond, time.Millisecond,
		time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond,
	}
	attempts := 0
	// Wrap via custom transport that clears failure after 2 errors.
	retryTr := &retryLogEndTransport{
		mockCallTransport: tr,
		onLogEnd: func(n int) error {
			attempts = n
			if n < 3 {
				return &zalo.APIError{ErrorCode: zalo.CodeRetryLater, Message: "retry 112"}
			}
			return nil
		},
	}
	if err := sendLogEndCallWithRetry(context.Background(), retryTr, map[string]any{"call_id": 8810}); err != nil {
		t.Fatalf("expected LogEndCall to succeed on 3rd attempt after 112, got %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts on 112 retry, got %d", attempts)
	}

	// 6. Network error exhausts initial + 7 Fibonacci retries = 8 total attempts.
	netAttempts := 0
	netTr := &retryLogEndTransport{
		mockCallTransport: tr,
		onLogEnd: func(n int) error {
			netAttempts = n
			return errors.New("dial tcp: i/o timeout")
		},
	}
	if err := sendLogEndCallWithRetry(context.Background(), netTr, map[string]any{"call_id": 8811}); err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if netAttempts != 8 {
		t.Fatalf("expected 8 attempts (1 initial + 7 Fibonacci retries), got %d", netAttempts)
	}

	// 7. Permanent non-112 API error stops immediately after 1 attempt.
	permAttempts := 0
	permTr := &retryLogEndTransport{
		mockCallTransport: tr,
		onLogEnd: func(n int) error {
			permAttempts = n
			return &zalo.APIError{ErrorCode: 400, Message: "bad request"}
		},
	}
	if err := sendLogEndCallWithRetry(context.Background(), permTr, map[string]any{"call_id": 8812}); err == nil {
		t.Fatal("expected permanent API error to be returned")
	}
	if permAttempts != 1 {
		t.Fatalf("permanent non-112 API error should not retry, got %d attempts", permAttempts)
	}

	// 8. Verify all 4 upstream typo'd recommened.* call actions round-trip.
	for _, tc := range []struct {
		action string
		self   bool
		dur    int64
		missed bool
	}{
		{"recommened.misscall", false, 0, true},
		{"recommened.calltime", true, 42, false},
		{"recommened.calling", true, 0, false},
		{"recommened.receivecall", false, 18, false},
	} {
		payloadRaw, _ := json.Marshal(map[string]any{
			"action":   tc.action,
			"duration": tc.dur,
			"params":   fmt.Sprintf(`{"callId":9101,"durationSec":%d,"callType":"voice"}`, tc.dur),
		})
		extraRaw, _ := json.Marshal(inbox.Extra{Type: inbox.MsgTypeCall, Payload: payloadRaw})
		msg := inbox.Message{ID: "m-" + tc.action, Self: tc.self, Extra: string(extraRaw)}
		card := msg.Card()
		if card.Call == nil || card.Call.Action != tc.action {
			t.Fatalf("action %s did not parse into inbox.CallCard: %+v", tc.action, card.Call)
		}
		pres := callCardFromInbox(card.Call, tc.self)
		if pres.Missed != tc.missed {
			t.Fatalf("action %s missed=%v want=%v (pres=%+v)", tc.action, pres.Missed, tc.missed, pres)
		}
	}
}

type retryLogEndTransport struct {
	*mockCallTransport
	n        int
	onLogEnd func(attempt int) error
}

func (r *retryLogEndTransport) LogEndCall(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	r.n++
	if err := r.onLogEnd(r.n); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"status":0}`), nil
}

// TestCallR3RealZaloPCWireSixTonesAndUI verifies all R3 Wave 2A-3 deliverables:
//   - Immediate 407 NotifyIncomingRinging on incoming ring & ringtone decoupled from Alerts.NoSound
//   - All 6 Real Zalo PC call tones (Connecting/Ringback/Ringtone/Disconnect/Busy/EndCall + stopCallTone)
//   - Lowercase group call keys (callstate/audiostate/videostate)
//   - ZCalleeWindow Zalo Blue bottom-right popup (344x232 voice / 344x291 video+group, 22x22 × "Bỏ qua",
//     300x40 "Trả lời không mở camera" -> StartCameraPaused: true staying in full video call!)
//   - 300x200 ZCallMiniMainWindow top-right Mini-PiP
//   - 50px #0A0A0A 3-zone bottom bar (ZERO Hold/Speaker, Camera disabled on 1-1 voice, End centered)
//   - Spacebar Push-to-Talk, Split-Screen toggle, 35x35 collapsible Self-PiP, 50px After-Call bar
//   - Timeline .call-msg min-width 180px, red title on callee "Bạn đã từ chối", "0 phút 0 giây" on caller missed reason==0
func TestCallR3RealZaloPCWireSixTonesAndUI(t *testing.T) {
	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)
	W, H = 1280, 800

	// 1. Incoming 1-1 video call triggers 407 NotifyIncomingRinging IMMEDIATELY on ring,
	//    AND plays ToneRingtone even when message Alerts.NoSound == true!
	personal().Alerts.NoSound = true
	t.Cleanup(func() { personal().Alerts.NoSound = false })

	inSess := newMockCallSession(93001)
	tr.acceptSession = inSess
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":93001,"uidN":"20001","callType":1}`),
	}
	if !n.tickCalls() || n.offer == nil || !n.offer.presented {
		t.Fatal("expected incoming video offer presented")
	}
	waitCallCond(t, "immediate 407 NotifyIncomingRinging on ring", func() bool {
		return tr.count("NotifyIncomingRinging") == 1 && n.offer != nil && n.offer.call.RingRingSent
	})
	if !incomingRingtoneActive() || activeCallTone() != ToneRingtone {
		t.Fatalf("ToneRingtone must play even when Alerts.NoSound=true: active=%v tone=%v", incomingRingtoneActive(), activeCallTone())
	}

	// Verify ZCalleeWindow geometry: bottom-right 10px inset, 344x291 video, 22x22 ×, 300x40 cam-off bar!
	gv := incomingPopupGeometry(n.offer)
	if int(gv.card.W) != 344 || int(gv.card.H) != 291 {
		t.Fatalf("incoming video popup size=%dx%d want 344x291", gv.card.W, gv.card.H)
	}
	if int(gv.card.X) != W-344-10 || int(gv.card.Y) != H-291-10 {
		t.Fatalf("incoming popup pos=(%d,%d) want bottom-right (%d,%d)", gv.card.X, gv.card.Y, W-344-10, H-291-10)
	}
	if int(gv.dismissBtn.W) != 22 || int(gv.dismissBtn.H) != 22 {
		t.Fatalf("dismiss × button size=%dx%d want 22x22", gv.dismissBtn.W, gv.dismissBtn.H)
	}
	if int(gv.acceptNoCamBtn.W) != 300 || int(gv.acceptNoCamBtn.H) != 40 {
		t.Fatalf("cam-off accept bar size=%dx%d want 300x40", gv.acceptNoCamBtn.W, gv.acceptNoCamBtn.H)
	}
	if got := incomingPopupSubtitle(n.offer); got != "Zalo: Cuộc gọi video đến" {
		t.Fatalf("incoming video subtitle=%q want %q", got, "Zalo: Cuộc gọi video đến")
	}

	// Clicking "Trả lời không mở camera" accepts as FULL VIDEO CALL with StartCameraPaused=true (isOnCam=0)!
	if !floatingCallClick(int(gv.acceptNoCamBtn.X+gv.acceptNoCamBtn.W/2), int(gv.acceptNoCamBtn.Y+gv.acceptNoCamBtn.H/2)) {
		t.Fatal("failed clicking Trả lời không mở camera bar")
	}
	if activeCall == nil || !activeCall.video || !activeCall.bridge.paused.Load() {
		t.Fatalf("cam-off video accept must keep video=true with local camera paused: call=%+v", activeCall)
	}
	waitCallCond(t, "AcceptMediaCall with StartCameraPaused=true", func() bool {
		p, ok := tr.last("AcceptMediaCall")
		return ok && p["isVideo"] == true && p["startCameraPaused"] == true
	})

	// Test Spacebar Push-to-Talk while muted, Split-Screen toggle, and 35x35 collapsible Self-PiP!
	inSess.triggerAnswered()
	waitCallCond(t, "connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })
	if activeCallTone() != ToneNone {
		t.Fatalf("call tone must stop on connected, got %v", activeCallTone())
	}
	activeCall.muteMic()
	if !activeCall.bridge.muted.Load() {
		t.Fatal("expected mic muted before PTT")
	}
	if !floatingCallKey(32) || activeCall.bridge.muted.Load() || !activeCall.pttActive {
		t.Fatal("Spacebar PTT down while muted must temporarily unmute mic")
	}
	if !floatingCallKeyUp(32) || !activeCall.bridge.muted.Load() || activeCall.pttActive {
		t.Fatal("Spacebar PTT up must restore mic mute")
	}
	activeCall.toggleSplitScreen()
	if !activeCall.splitScreen {
		t.Fatal("toggleSplitScreen did not enable 1-1 split-screen")
	}
	activeCall.toggleSplitScreen()
	_, _, pwExpanded, _ := activeCall.selfPipRect(0, 0, 960, 490)
	if pwExpanded != max(170, 960/3) {
		t.Fatalf("Self-PiP width=%d want max(170, sw/3)=%d", pwExpanded, max(170, 960/3))
	}
	activeCall.toggleSelfPipCollapsed()
	if !activeCall.selfPipCollapsed {
		t.Fatal("toggleSelfPipCollapsed did not collapse Self-PiP")
	}

	// Clicking red End Call in UI transitions cleanly into 50px After-Call bar while releasing media!
	ref := activeCall
	activeCall.hangupFromUI()
	if activeCall != nil || !ref.released.Load() {
		t.Fatalf("hangupFromUI must immediately release media and clear activeCall: active=%v released=%v", activeCall, ref.released.Load())
	}
	if afterCall == nil {
		t.Fatal("expected 50px After-Call bar after 1-1 hangupFromUI")
	}
	if callToneKind(callToneState.lastTone.Load()) != ToneEndCall {
		t.Fatalf("expected ToneEndCall on hangup, got %v", callToneKind(callToneState.lastTone.Load()))
	}
	ax, ay, aw, ah := afterCall.bounds(false)
	closeBtn, _ := afterCall.buttonRects(ax, ay, aw, ah)
	afterCall.click(ax, ay, aw, ah, int(closeBtn.X+20), int(closeBtn.Y+20))
	if afterCall != nil {
		t.Fatal("After-Call Close × button did not dismiss After-Call bar")
	}

	// 2. Incoming voice popup (344x232) + top-right 22x22 × ("Bỏ qua") dismisses without CancelCall reject!
	beforeCancel := tr.count("CancelCall")
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":93002,"uidN":"20002","callType":0}`),
	}
	if !n.tickCalls() || n.offer == nil {
		t.Fatal("expected incoming voice offer")
	}
	ga := incomingPopupGeometry(n.offer)
	if int(ga.card.W) != 344 || int(ga.card.H) != 232 || ga.acceptNoCamBtn.W != 0 {
		t.Fatalf("incoming voice popup unexpected geometry: %+v", ga)
	}
	if got := incomingPopupSubtitle(n.offer); got != "Zalo: Cuộc gọi thoại đến" {
		t.Fatalf("incoming voice subtitle=%q", got)
	}
	if !floatingCallClick(int(ga.dismissBtn.X+11), int(ga.dismissBtn.Y+11)) {
		t.Fatal("failed clicking top-right × dismiss button")
	}
	if n.offer != nil || incomingRingtoneActive() || tr.count("CancelCall") != beforeCancel {
		t.Fatalf("Bỏ qua must silence & clear offer without CancelCall reject: offer=%v ring=%v cancels=%d", n.offer, incomingRingtoneActive(), tr.count("CancelCall"))
	}

	// 3. Outgoing 1-1 voice call exercises ToneConnecting -> ToneRingback -> ToneNone -> ToneDisconnect -> ToneBusy!
	outSess := newMockCallSession(93003)
	tr.dialSession = outSess
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	if activeCallTone() != ToneConnecting {
		t.Fatalf("expected ToneConnecting on outgoing dial, got %v", activeCallTone())
	}
	waitCallCond(t, "dialing", func() bool { return activeCall != nil && activeCall.callID == 93003 })
	outSess.triggerRinging()
	waitCallCond(t, "ringback tone", func() bool { return activeCallTone() == ToneRingback })
	outSess.triggerAnswered()
	waitCallCond(t, "tone stopped on connected", func() bool {
		return activeCall != nil && activeCall.phase == callConnected && activeCallTone() == ToneNone
	})

	// Reconnecting -> ToneDisconnect, recovery -> ToneNone!
	connectionDown.Store(true)
	tickCall()
	if activeCallTone() != ToneDisconnect {
		t.Fatalf("expected ToneDisconnect on reconnecting, got %v", activeCallTone())
	}
	connectionDown.Store(false)
	tickCall()
	if activeCallTone() != ToneNone {
		t.Fatalf("expected ToneNone after reconnect recovery, got %v", activeCallTone())
	}
	activeCall.hangup()

	// Remote busy -> ToneBusy one-shot!
	busySess := newMockCallSession(93004)
	tr.dialSession = busySess
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	waitCallCond(t, "busy dial started", func() bool { return activeCall != nil && activeCall.callID == 93004 })
	n.callSignals <- event.CallSignal{Action: "answer", CallID: 93004, Data: []byte(`{"callId":93004,"status":1}`)}
	waitCallCond(t, "busy ended", func() bool { return activeCall == nil })
	if callToneKind(callToneState.lastTone.Load()) != ToneBusy {
		t.Fatalf("expected ToneBusy on remote busy, got %v", callToneKind(callToneState.lastTone.Load()))
	}
	dismissAfterCall()

	// 4. Lowercase group call keys (callstate/audiostate/videostate) across GroupCallBroadcast & GroupCallShareScreen!
	grpSess := newMockCallSession(93005)
	tr.dialSession = grpSess
	beginCallWithNames("Nhóm R3", zalo.MediaCallConfig{GroupID: "g90001", IsVideo: true, Invitees: []model.ID{"20001"}}, nil, map[model.ID]string{"20001": "My Phan"})
	waitCallCond(t, "group connected", func() bool {
		grpSess.triggerAnswered()
		return activeCall != nil && activeCall.phase == callConnected
	})
	activeCall.muteMic()
	waitCallCond(t, "lowercase GroupCallBroadcast keys", func() bool {
		p, ok := tr.last("GroupCallBroadcast")
		if !ok {
			return false
		}
		_, hasCS := p["callstate"]
		_, hasAS := p["audiostate"]
		_, hasVS := p["videostate"]
		_, badCS := p["callState"]
		return hasCS && hasAS && hasVS && !badCS
	})
	_ = activeCall.setScreenShare(true)
	if p, ok := tr.last("GroupCallShareScreen"); !ok || p["audiostate"] == nil || p["videostate"] == nil || p["audioState"] != nil {
		t.Fatalf("GroupCallShareScreen must send lowercase audiostate/videostate: %+v", p)
	}
	activeCall.hangup()

	// 5. Timeline .call-msg card parity: min-width 180px, red title on callee "Bạn đã từ chối",
	//    and "0 phút 0 giây" on caller missed reason==0!
	calleeRejected := callCardFromInbox(&inbox.CallCard{CallType: "voice", Direction: "incoming", Reason: 3, Missed: true, EnableCallback: true}, false)
	if calleeRejected.Title != "Bạn đã từ chối" || !calleeRejected.Danger {
		t.Fatalf("callee rejected card must have red Danger=true: %+v", calleeRejected)
	}
	callerMissedR0 := callCardFromInbox(&inbox.CallCard{CallType: "voice", Direction: "outgoing", Action: "recommened.misscall", Reason: 0, Missed: true, EnableCallback: true}, true)
	if callerMissedR0.Subtitle != "0 phút 0 giây" || callerMissedR0.Danger {
		t.Fatalf("caller missed reason==0 must show '0 phút 0 giây' without Danger: %+v", callerMissedR0)
	}
	cardMsg := callLogToInboxMessage(callLogEntry{Thread: "u20001", Name: "My Phan", Direction: "Cuộc gọi đi", Result: "Đã kết nối", Seconds: 45})
	cv := &cardView{msg: cardMsg, card: cardMsg.Card(), own: true}
	buildCallCard(cv, cv.card, 320)
	if cv.w < 180 {
		t.Fatalf(".call-msg card width=%d want >= 180", cv.w)
	}
}

func TestCallR3LiveSDLPixelParityAndZeroLeaks(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("set TEST_GPU=1 to run live SDL2 pixel parity & texture-leak check")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	initSDL(true)
	var cleaned bool
	defer func() {
		if !cleaned {
			shutdown()
		}
	}()

	testSampleSocial(t)
	W, H = 1040, 760
	resetFloatingCallDragState()
	dismissAfterCall()

	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)

	readPixel := func(px, py int) (r, g, b byte) {
		var p [4]byte
		rRect := rr(px, py, 1, 1)
		check(api.RenderReadPixels(renderer, &rRect, rgba32, &p[0], 4))
		return p[0], p[1], p[2]
	}

	// 1. Incoming Call Popup (ZCalleeWindow): bright Zalo Blue #3989FF at bottom-right (344x291 video),
	//    #EF4E49 Decline + #00C578 Accept circles, and 300x40 "Trả lời không mở camera" bar.
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":94001,"uidN":"20001","callType":1}`),
	}
	if !n.tickCalls() || n.offer == nil {
		t.Fatal("expected incoming video offer for pixel check")
	}
	gi := incomingPopupGeometry(n.offer)
	scene()
	drawFloatingCallWidgets()
	// Sample Zalo Blue #3989FF (57, 137, 255) on the card body away from avatar/text.
	br, bg, bb := readPixel(int(gi.card.X)+16, int(gi.card.Y)+40)
	if absInt(int(br)-0x39) > 6 || absInt(int(bg)-0x89) > 6 || absInt(int(bb)-0xff) > 6 {
		t.Fatalf("incoming popup background expected Zalo Blue #3989FF, got rgb(%d,%d,%d)", br, bg, bb)
	}
	// Sample red Decline circle (#EF4E49) and green Accept circle (#00C578) near their upper rims.
	dr, dg, db := readPixel(gi.declineCX, gi.declineCY-18)
	if dr < 200 || dg > 110 || db > 105 {
		t.Fatalf("incoming decline button expected #EF4E49 red, got rgb(%d,%d,%d)", dr, dg, db)
	}
	ar, ag, ab := readPixel(gi.acceptCX, gi.acceptCY-18)
	if ag < 170 || ar > 80 {
		t.Fatalf("incoming accept button expected #00C578 green, got rgb(%d,%d,%d)", ar, ag, ab)
	}
	n.ignoreIncomingOffer(n.offer)

	// 2. Active 1-1 Voice Call Window:
	//    - Full-bleed blurred avatar backdrop + scrim (NOT flat #141414!)
	//    - Top-left (0,0) sharp timer + gold #FBA94A shield badge
	//    - 50px solid #0A0A0A bottom control bar with centered #EF4E49 End Call
	//    - Muted Mic draws #DB342E red diagonal slash (NOT solid white circle!)
	sess := newMockCallSession(94002)
	tr.dialSession = sess
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	waitCallCond(t, "voice call active", func() bool { return activeCall != nil && activeCall.callID == 94002 })
	sess.triggerAnswered()
	waitCallCond(t, "voice call connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })
	activeCall.muteMic()
	scene()

	bx, by, bw, bh := activeCall.bounds()
	bl := activeCall.barLayout(bx, by, bw, bh)
	// Solid #0A0A0A bottom bar background away from buttons.
	barR, barG, barB := readPixel(bx+12, int(bl.barRect.Y)+25)
	if barR > 20 || barG > 20 || barB > 20 {
		t.Fatalf("bottom bar expected solid #0A0A0A, got rgb(%d,%d,%d)", barR, barG, barB)
	}
	// Centered red End Call (#EF4E49) and muted Mic red slash (#DB342E).
	var endBtn, micBtn *callBarBtn
	for i := range bl.buttons {
		switch bl.buttons[i].id {
		case "end":
			endBtn = &bl.buttons[i]
		case "mic":
			micBtn = &bl.buttons[i]
		}
	}
	if endBtn == nil || micBtn == nil {
		t.Fatalf("missing end/mic buttons in barLayout: %+v", bl.buttons)
	}
	er, eg, eb := readPixel(endBtn.cx, endBtn.cy-14)
	if er < 200 || eg > 110 || eb > 105 {
		t.Fatalf("centered End Call circle expected #EF4E49, got rgb(%d,%d,%d)", er, eg, eb)
	}
	foundSlashRed := false
	for dy := -11; dy <= 11 && !foundSlashRed; dy++ {
		for dx := -11; dx <= 11; dx++ {
			pr, pg, pb := readPixel(micBtn.cx+dx, micBtn.cy+dy)
			if pr >= 180 && pg <= 80 && pb <= 75 {
				foundSlashRed = true
				break
			}
		}
	}
	if !foundSlashRed {
		t.Fatal("muted Mic button did not render #DB342E red diagonal slash pixels")
	}
	// Top-left gold shield badge (#FBA94A) next to (0,0) sharp timer.
	foundGoldShield := false
	for sy := by + 4; sy < by+30 && !foundGoldShield; sy++ {
		for sx := bx + 62; sx < bx+120; sx++ {
			pr, pg, pb := readPixel(sx, sy)
			if pr >= 200 && pg >= 130 && pg <= 200 && pb <= 110 {
				foundGoldShield = true
				break
			}
		}
	}
	if !foundGoldShield {
		t.Fatal("top-left gold security shield (#FBA94A) not rendered next to (0,0) timer")
	}
	// Blurred avatar backdrop + scrim over #1A1A1A: stage pixels must NOT be flat #141414.
	bgR, bgG, bgB := readPixel(bx+bw/2, by+80)
	if bgR == 0x14 && bgG == 0x14 && bgB == 0x14 {
		t.Fatalf("active call stage rendered old flat #141414 instead of blurred backdrop + scrim")
	}

	// 3. Minimized Mini-PiP (300x200): sharp #000000 top-left timer + diagonal dark slate gradient.
	activeCall.minimize()
	mg := minimizedCallBarGeometry(activeCall)
	scene()
	drawFloatingCallWidgets()
	trR, trG, trB := readPixel(int(mg.card.X)+2, int(mg.card.Y)+2)
	if trR > 10 || trG > 10 || trB > 10 {
		t.Fatalf("Mini-PiP top-left timer corner expected sharp #000000, got rgb(%d,%d,%d)", trR, trG, trB)
	}
	activeCall.show()

	// 4. 50px #000000 After-Call Bar (#EF4E49 Close × + #00C578 Call Back).
	activeCall.hangupFromUI()
	if afterCall == nil {
		t.Fatal("expected After-Call state after hangupFromUI")
	}
	scene()
	ax, ay, aw, ah := afterCall.bounds(false)
	closeBtn, cbBtn := afterCall.buttonRects(ax, ay, aw, ah)
	abR, abG, abB := readPixel(ax+12, ay+ah-25)
	if abR > 8 || abG > 8 || abB > 8 {
		t.Fatalf("After-Call bar expected #000000, got rgb(%d,%d,%d)", abR, abG, abB)
	}
	cr, cg, cb := readPixel(int(closeBtn.X)+20, int(closeBtn.Y)+6)
	if cr < 200 || cg > 110 || cb > 105 {
		t.Fatalf("After-Call Close button expected #EF4E49, got rgb(%d,%d,%d)", cr, cg, cb)
	}
	cbr, cbg, cbb := readPixel(int(cbBtn.X)+20, int(cbBtn.Y)+6)
	if cbg < 170 || cbr > 80 {
		t.Fatalf("After-Call Call Back button expected #00C578, got rgb(%d,%d,%d)", cbr, cbg, cbb)
	}
	dismissAfterCall()

	// 5. Shutdown & verify ZERO SDL2 texture leaks across all procedural Call UI textures!
	resetFloatingCallDragState()
	dismissSheet()
	shutdown()
	cleaned = true
	if leaked := sdlTexAlive.Load(); leaked != 0 {
		t.Fatalf("Call UI leaked %d SDL2 textures after shutdown (want 0)", leaked)
	}
}
