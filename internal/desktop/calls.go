package desktop

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

type callPhase uint8

const (
	callIdle callPhase = iota
	callPreparing
	callDialing
	callRinging
	callConnecting
	callConnected
	callHeld
	callReconnecting
	callEnded
)

func (p callPhase) String() string {
	switch p {
	case callIdle:
		return "idle"
	case callPreparing:
		return "preparing"
	case callDialing:
		return "dialing"
	case callRinging:
		return "ringing"
	case callConnecting:
		return "connecting"
	case callConnected:
		return "connected"
	case callHeld:
		return "held"
	case callReconnecting:
		return "reconnecting"
	case callEnded:
		return "ended"
	default:
		return "unknown"
	}
}

type callEndReason uint8

const (
	callEndNormal callEndReason = iota
	callEndBusy
	callEndTimeout
	callEndRejected
	callEndCanceled
	callEndMissed
	callEndDisconnected
	callEndDeviceError
	callEndHostEnded
	callEndKicked
)

func (r callEndReason) key() string {
	switch r {
	case callEndBusy:
		return "busy"
	case callEndTimeout:
		return "timeout"
	case callEndRejected:
		return "rejected"
	case callEndCanceled:
		return "canceled"
	case callEndMissed:
		return "missed"
	case callEndDisconnected:
		return "disconnected"
	case callEndDeviceError:
		return "device_error"
	case callEndHostEnded:
		return "host_ended"
	case callEndKicked:
		return "kicked"
	default:
		return "normal"
	}
}

func (r callEndReason) label(incoming bool) string {
	switch r {
	case callEndBusy:
		return "Người nhận bận"
	case callEndTimeout:
		if incoming {
			return "Gọi nhỡ"
		}
		return "Không có người trả lời"
	case callEndRejected:
		if incoming {
			return "Đã từ chối"
		}
		return "Người nhận từ chối"
	case callEndCanceled:
		if incoming {
			return "Gọi nhỡ"
		}
		return "Bạn đã hủy"
	case callEndMissed:
		return "Gọi nhỡ"
	case callEndDisconnected:
		return "Mất kết nối cuộc gọi"
	case callEndDeviceError:
		return "Lỗi thiết bị"
	case callEndHostEnded:
		return "Người tổ chức đã kết thúc cuộc gọi"
	case callEndKicked:
		return "Bạn đã bị mời khỏi cuộc gọi"
	default:
		return "Cuộc gọi đã kết thúc"
	}
}

type callParticipant struct {
	ID            model.ID
	Name          string
	Slot          int
	Role          string // "host", "admin", "member"
	State         string // "ringing", "connected", "busy", "rejected", "left", "kicked"
	MicMuted      bool
	CamOff        bool
	SharingScreen bool
	Speaking      bool
	IsSelf        bool
}

type callMediaSession interface {
	CallID() int
	Ringing() <-chan struct{}
	Answered() <-chan struct{}
	Done() <-chan struct{}
	Stats() zalo.MediaCallStats
	Close() error
}

type videoToggleMediaSession interface {
	SetVideoEnabled(on bool)
}

type keyframeRequestMediaSession interface {
	RequestRemoteKeyframe()
}

func setSessionVideoEnabled(sess callMediaSession, on bool) bool {
	if sess == nil {
		return false
	}
	if vs, ok := sess.(videoToggleMediaSession); ok {
		vs.SetVideoEnabled(on)
		return true
	}
	return false
}

// Re-read the current camera/hold/share state while applying the sender gate.
// A session can become ready on a worker after the user has already clicked
// camera OFF. Applying a snapshot taken before that click would reopen TX.
func (a *callState) reconcileVideoGate() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	enabled := a.bridge != nil && a.phase != callEnded && a.phase != callHeld &&
		!a.localHold && !a.remoteHold &&
		((a.video && !a.bridge.paused.Load()) || a.screenSharing)
	return setSessionVideoEnabled(a.session, enabled)
}

func bindSessionVideoCallbacks(b *mediaBridge, sess callMediaSession) {
	if b == nil {
		return
	}
	b.pliMu.Lock()
	b.invalidateSender = nil
	if sender, ok := sess.(interface{ InvalidateVideoSource() }); ok {
		b.invalidateSender = sender.InvalidateVideoSource
	}
	b.pliMu.Unlock()
	if kr, ok := sess.(keyframeRequestMediaSession); ok {
		b.setKeyframeRequester(kr.RequestRemoteKeyframe)
	} else {
		b.setKeyframeRequester(nil)
	}
}

type callTransport interface {
	SelfID() model.ID
	DialMediaCall(ctx context.Context, cfg zalo.MediaCallConfig) (callMediaSession, error)
	AcceptMediaCall(ctx context.Context, ic *zalo.IncomingCall, cfg zalo.MediaCallConfig) (callMediaSession, error)
	NotifyIncomingRinging(ctx context.Context, ic *zalo.IncomingCall) error
	CancelCall(ctx context.Context, calleeID model.ID, callID int, callType int) (json.RawMessage, error)
	EndCall(ctx context.Context, calleeID model.ID, callID int) (json.RawMessage, error)
	GetInfo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	HoldReq(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	HoldResp(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	UnholdReq(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	UnholdResp(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	RequestAudioToVideo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	RequestShareScreen(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	LogEndCall(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallRingRing(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallReply(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallJoin(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallInvite(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallCancel(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallEnd(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallFinish(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallBroadcast(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallInfo(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallNotify(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallPing(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	GroupCallShareScreen(ctx context.Context, payload map[string]any) (json.RawMessage, error)
}

type zaloCallTransport struct {
	c *zalo.Client
}

func (z zaloCallTransport) SelfID() model.ID {
	if z.c == nil {
		return ""
	}
	return z.c.SelfID()
}
func (z zaloCallTransport) DialMediaCall(ctx context.Context, cfg zalo.MediaCallConfig) (callMediaSession, error) {
	return z.c.Call.DialMediaCall(ctx, cfg)
}
func (z zaloCallTransport) AcceptMediaCall(ctx context.Context, ic *zalo.IncomingCall, cfg zalo.MediaCallConfig) (callMediaSession, error) {
	return z.c.Call.AcceptMediaCall(ctx, ic, cfg)
}
func (z zaloCallTransport) NotifyIncomingRinging(ctx context.Context, ic *zalo.IncomingCall) error {
	return z.c.Call.NotifyIncomingRinging(ctx, ic)
}
func (z zaloCallTransport) CancelCall(ctx context.Context, calleeID model.ID, callID int, callType int) (json.RawMessage, error) {
	return z.c.Call.CancelCall(ctx, calleeID, callID, callType)
}
func (z zaloCallTransport) EndCall(ctx context.Context, calleeID model.ID, callID int) (json.RawMessage, error) {
	return z.c.Call.EndCall(ctx, calleeID, callID)
}
func (z zaloCallTransport) GetInfo(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GetInfo(ctx, payload)
}
func (z zaloCallTransport) HoldReq(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.HoldReq(ctx, payload)
}
func (z zaloCallTransport) HoldResp(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.HoldResp(ctx, payload)
}
func (z zaloCallTransport) UnholdReq(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.UnholdReq(ctx, payload)
}
func (z zaloCallTransport) UnholdResp(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.UnholdResp(ctx, payload)
}
func (z zaloCallTransport) RequestAudioToVideo(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.RequestAudioToVideo(ctx, payload)
}
func (z zaloCallTransport) RequestShareScreen(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.RequestShareScreen(ctx, payload)
}
func (z zaloCallTransport) LogEndCall(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.LogEndCall(ctx, payload)
}
func (z zaloCallTransport) GroupCallRingRing(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallRingRing(ctx, payload)
}
func (z zaloCallTransport) GroupCallReply(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallReply(ctx, payload)
}
func (z zaloCallTransport) GroupCallJoin(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallJoin(ctx, payload)
}
func (z zaloCallTransport) GroupCallInvite(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallInvite(ctx, payload)
}
func (z zaloCallTransport) GroupCallCancel(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallCancel(ctx, payload)
}
func (z zaloCallTransport) GroupCallEnd(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallEnd(ctx, payload)
}
func (z zaloCallTransport) GroupCallFinish(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallFinish(ctx, payload)
}
func (z zaloCallTransport) GroupCallBroadcast(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallBroadcast(ctx, payload)
}
func (z zaloCallTransport) GroupCallInfo(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallInfo(ctx, payload)
}
func (z zaloCallTransport) GroupCallNotify(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallNotify(ctx, payload)
}
func (z zaloCallTransport) GroupCallPing(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallPing(ctx, payload)
}
func (z zaloCallTransport) GroupCallShareScreen(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	return z.c.Call.GroupCallShareScreen(ctx, payload)
}

const (
	defaultMaxGroupCallUsers = 16
	maxInitialGroupInvitees  = 10
)

var (
	ErrCallPermissionDenied = errors.New("call host permission required")
	ErrCallInvalidState     = errors.New("invalid call state for operation")
	ErrCallInvalidTarget    = errors.New("invalid call participant")
	ErrCallParticipantLimit = errors.New("group call participant limit reached")
	ErrCallInvalidLink      = errors.New("invalid group call link")

	callTransportFactory = func(c *zalo.Client) callTransport {
		if c == nil {
			return nil
		}
		return zaloCallTransport{c: c}
	}
	callMediaPrepareFn = func(b *mediaBridge, cfg *zalo.MediaCallConfig) error {
		return b.prepare(cfg)
	}
	callCameraCheckFn = func(ctx context.Context) error {
		exe, err := findFFmpeg()
		if err != nil {
			return err
		}
		_, err = cameraSource(ctx, exe)
		return err
	}
	callRingTimeout       = 50 * time.Second
	callOfferTimeout      = 45 * time.Second
	callReconnectTimeout  = 15 * time.Second
	callStaleOfferWindow  = 60 * time.Second
	callLogEndRetryDelays = []time.Duration{
		1 * time.Second,
		1 * time.Second,
		2 * time.Second,
		3 * time.Second,
		5 * time.Second,
		8 * time.Second,
		13 * time.Second,
	}
	callReceiveDisabled       atomic.Bool
	callGroupMediaConnectFn   = connectIncomingGroupMedia
	callFetchGroupInfoFn      = defaultFetchCallGroupInfo
	callRejectSnackbarMu      sync.Mutex
	callRejectRecentCount     int
	callRejectWindowStart     time.Time
	callRejectSnackbarUntil   time.Time
	callRejectSnackbarMessage = "Zalo PC đã hỗ trợ tính năng tắt thông báo cuộc gọi đến trên máy tính."
)

func defaultFetchCallGroupInfo(ctx context.Context, c *zalo.Client, gid model.ID) (*model.GroupInfo, error) {
	if c == nil {
		return nil, errors.New("not signed in")
	}
	return c.Group.GetInfo(ctx, gid)
}

func recordIncomingCallRejection() {
	callRejectSnackbarMu.Lock()
	defer callRejectSnackbarMu.Unlock()
	now := time.Now()
	if callRejectWindowStart.IsZero() || now.Sub(callRejectWindowStart) > 10*time.Minute {
		callRejectWindowStart = now
		callRejectRecentCount = 0
	}
	callRejectRecentCount++
	if callRejectRecentCount >= 2 && receiveIncomingCallsEnabled() {
		callRejectSnackbarUntil = now.Add(10 * time.Second)
	}
}

func callRejectSnackbarActive() bool {
	callRejectSnackbarMu.Lock()
	defer callRejectSnackbarMu.Unlock()
	return !callRejectSnackbarUntil.IsZero() && time.Now().Before(callRejectSnackbarUntil)
}

func dismissCallRejectSnackbar() {
	callRejectSnackbarMu.Lock()
	callRejectSnackbarUntil = time.Time{}
	callRejectSnackbarMu.Unlock()
}

func resetCallRejectTracker() {
	callRejectSnackbarMu.Lock()
	callRejectRecentCount = 0
	callRejectWindowStart = time.Time{}
	callRejectSnackbarUntil = time.Time{}
	callRejectSnackbarMu.Unlock()
}

func receiveIncomingCallsEnabled() bool {
	return !callReceiveDisabled.Load()
}

func setReceiveIncomingCalls(enabled bool) {
	callReceiveDisabled.Store(!enabled)
}

type callEvent struct {
	phase     callPhase
	status    string
	endReason callEndReason
	callID    int
	warning   string
	ended     bool
}

type callState struct {
	mu                  sync.Mutex
	mediaStateMu        sync.Mutex
	mediaStatePending   *localMediaState
	mediaStateRunning   bool
	mediaStateVersion   uint64
	mediaStateCancel    context.CancelFunc
	name                string
	thread              model.ID
	peerID              model.ID
	groupID             model.ID
	callID              int
	sessionID           string
	isGroup             bool
	hostID              model.ID
	selfID              model.ID
	isHost              bool
	maxParticipants     int
	participants        []callParticipant
	participantPage     int
	incoming, logged    bool
	started             time.Time
	micLast             int32
	lastPaused          bool
	lastMuted           bool
	lastPlaceholder     bool
	mini                string
	video, sample       bool
	bridge              *mediaBridge
	events              chan string
	eventCh             chan callEvent
	phase               callPhase
	endReason           callEndReason
	status              string
	warning             string
	since               time.Time
	reconnectSince      time.Time
	screen              *deskSheet
	localHold           bool
	remoteHold          bool
	preHoldMuted        bool
	preHoldPaused       bool
	cameraOffVersion    uint64 // under mu; invalidate pending requests that would enable capture
	screenSharing       bool
	screenChange        *screenChange
	screenAudioReady    <-chan bool
	screenSource        screenShareSource
	screenCheckAt       time.Time
	remoteScreenShare   bool
	pendingVideoUpgrade bool
	remoteCamOff        bool
	remoteMicMuted      bool
	maximized           bool
	minimized           bool
	spotlightMode       bool
	spotlightID         model.ID
	splitScreen         bool
	selfPipCollapsed    bool
	selfPipCollapseAnim float64
	selfPipCollapseAt   time.Time
	selfPipX, selfPipY  int
	selfPipCustom       bool
	pttActive           bool
	pttUseKeyUp         bool
	pttAutoReleaseAt    time.Time
	startCameraPaused   bool
	activePopup         string // "", "cam", "mic", "more"
	deviceFirst         int
	cameras             cameraList
	peerAvatarURL       string
	signalQuality       int // 3 strong, 2 normal, 1 bad
	lastStats           zalo.MediaCallStats
	lastStatsAt         time.Time
	signalingOnly       bool
	session             callMediaSession
	transport           callTransport
	cleanupOnce         sync.Once
	released            atomic.Bool
}

var activeCall *callState

type callOffer struct {
	call         *zalo.IncomingCall
	until        time.Time
	started      time.Time
	presented    bool
	ringNotified bool
	groupID      model.ID
	groupName    string
	hostID       model.ID
	callerName   string
	callerAvatar string
	callerSlot   int
	participants []model.ID
	inCallStatus string
	logged       bool
}

func isTrackedCallSignalAction(act string) bool {
	switch act {
	case "request", "group_request",
		"ring_ring", "group_ring_ring",
		"answer", "group_answer",
		"cancel", "end_call", "group_cancel", "group_end_call", "group_finish",
		"holdreq", "hold_req", "holdresp", "hold_resp",
		"unholdreq", "unhold_req", "unholdresp", "unhold_resp",
		"requestaudio2video", "audio2video", "switch_to_video", "conf", "onoff_camera",
		"requestsharescreen", "sharescreen", "group_sharescreen",
		"group_join", "group_adduser", "group_state", "group_broadcast", "group_notify":
		return true
	default:
		return false
	}
}

func (n *network) listenCalls() {
	n.callSignals = make(chan event.CallSignal, 32)
	n.c.Handle.OnCallSignal(func(_ context.Context, s event.CallSignal) {
		if !isTrackedCallSignalAction(s.Action) {
			return
		}
		if len(s.Data) > 256<<10 {
			return
		}
		s.Raw = nil
		select {
		case n.callSignals <- s:
			wakeUI()
		default:
		}
	})
}

func (n *network) callTransport() callTransport {
	if n == nil || n.c == nil || callTransportFactory == nil {
		return nil
	}
	return callTransportFactory(n.c)
}

func parseSignalDataMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&m) != nil {
		return nil
	}
	return m
}

func signalMapStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			if strings.TrimSpace(x) != "" {
				return strings.TrimSpace(x)
			}
		case json.Number:
			if x.String() != "" {
				return x.String()
			}
		case float64:
			return strconv.FormatInt(int64(x), 10)
		case int64:
			return strconv.FormatInt(x, 10)
		case int:
			return strconv.Itoa(x)
		}
	}
	return ""
}

func signalMapInt(m map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case json.Number:
			if i, err := x.Int64(); err == nil {
				return int(i), true
			}
		case float64:
			return int(x), true
		case int:
			return x, true
		case int64:
			return int(x), true
		case string:
			if i, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
				return i, true
			}
		case bool:
			if x {
				return 1, true
			}
			return 0, true
		}
	}
	return 0, false
}

func signalCallID(s event.CallSignal, m map[string]any) int {
	if s.CallID > 0 {
		return int(s.CallID)
	}
	if id, ok := signalMapInt(m, "callId", "id"); ok && id > 0 {
		return id
	}
	if params := signalMapStr(m, "params"); params != "" && strings.HasPrefix(params, "{") {
		pm := parseSignalDataMap(json.RawMessage(params))
		if id, ok := signalMapInt(pm, "callId", "id"); ok && id > 0 {
			return id
		}
	}
	return 0
}

func parseIncomingOfferSignal(s event.CallSignal) (*callOffer, error) {
	if s.Action != "request" && s.Action != "group_request" {
		return nil, errors.New("not an incoming call signal")
	}
	data := parseSignalDataMap(s.Data)
	// Upstream Zalo PC handleControl strictly drops both 1-1 request and
	// group_request signals older than 60s (now - ts > 60_000ms).
	if data != nil {
		if ts, ok := signalMapInt(data, "ts"); ok && ts > 0 {
			t64 := int64(ts)
			if t64 < 1_000_000_000_000 {
				t64 *= 1000
			}
			if time.Since(time.UnixMilli(t64)) > callStaleOfferWindow {
				return nil, errors.New("zalo: call request too old")
			}
		}
	}
	ic, err := zalo.ParseIncomingCall(s)
	if err != nil {
		if s.Action != "group_request" || data == nil {
			return nil, err
		}
		cid := signalCallID(s, data)
		if cid <= 0 {
			return nil, err
		}
		caller := model.ID(signalMapStr(data, "uidN", "hostCall", "callerId", "uidFrom", "fromId"))
		if caller == "" {
			caller = s.CallerID
		}
		gid := model.ID(signalMapStr(data, "groupId", "gid"))
		if gid == "" {
			gid = s.GroupID
		}
		if gid == "" && caller == "" {
			return nil, err
		}
		flat := strings.ReplaceAll(string(s.Data), `\`, "")
		isVid := strings.Contains(flat, `"callType":1`) || strings.Contains(flat, `"callType":6`) ||
			strings.Contains(flat, `"video":{`) || strings.Contains(flat, `"call_type":3`) ||
			strings.Contains(flat, `"isVideo":true`)
		ic = &zalo.IncomingCall{
			CallID:   cid,
			CallerID: caller,
			IsVideo:  isVid,
			IsGroup:  true,
			Session:  signalMapStr(data, "session", "sessId"),
			Data:     data,
		}
	}
	if !ic.IsGroup && !validID(ic.CallerID) {
		return nil, errors.New("invalid caller id")
	}
	now := time.Now()
	offer := &callOffer{
		call:    ic,
		started: now,
		until:   now.Add(callOfferTimeout),
	}
	if ic.IsGroup {
		gid := s.GroupID
		if gid == "" {
			gid = model.ID(signalMapStr(data, "groupId", "gid"))
		}
		inner := data
		if rawData := signalMapStr(data, "data"); strings.HasPrefix(rawData, "{") {
			if parsed := parseSignalDataMap(json.RawMessage(rawData)); parsed != nil {
				inner = parsed
				if nested := signalMapStr(parsed, "data"); strings.HasPrefix(nested, "{") {
					if parsed2 := parseSignalDataMap(json.RawMessage(nested)); parsed2 != nil {
						maps.Copy(inner, parsed2)
					}
				}
			}
		}
		if gid == "" {
			gid = model.ID(signalMapStr(inner, "groupId", "gid"))
		}
		offer.groupID = model.ID(gid.StripGroupPrefix())
		offer.groupName = signalMapStr(inner, "groupName", "name")
		if offer.groupName == "" {
			offer.groupName = signalMapStr(data, "groupName", "name")
		}
		offer.hostID = model.ID(signalMapStr(inner, "hostCall", "hostId", "uidN", "callerId", "uidFrom"))
		if offer.hostID == "" {
			offer.hostID = ic.CallerID
		}
		offer.participants = extractPartnerIDs(data, inner)
		if offer.groupID == "" && !validID(offer.hostID) {
			return nil, errors.New("group call missing group and host id")
		}
	}
	return offer, nil
}

func extractPartnerIDs(sources ...map[string]any) []model.ID {
	seen := map[model.ID]bool{}
	var out []model.ID
	add := func(raw string) {
		id := model.ID(strings.TrimSpace(raw))
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, m := range sources {
		if m == nil {
			continue
		}
		for _, key := range []string{"partners", "noiseId", "members", "toId"} {
			v, ok := m[key]
			if !ok || v == nil {
				continue
			}
			switch x := v.(type) {
			case []any:
				for _, item := range x {
					switch u := item.(type) {
					case string:
						add(u)
					case json.Number:
						add(u.String())
					case float64:
						add(strconv.FormatInt(int64(u), 10))
					}
				}
			case string:
				trimmed := strings.TrimSpace(x)
				if strings.HasPrefix(trimmed, "[") {
					var arr []any
					if json.Unmarshal([]byte(trimmed), &arr) == nil {
						for _, item := range arr {
							switch u := item.(type) {
							case string:
								add(u)
							case float64:
								add(strconv.FormatInt(int64(u), 10))
							}
						}
					}
				}
			}
		}
	}
	return out
}

func resolvePeerName(uid model.ID) string {
	if uid == "" {
		return "Người dùng Zalo"
	}
	if groups != nil {
		for i, r := range groups.rows {
			if i < len(people) && (r.ID == uid || r.ID == "u"+uid || strings.TrimPrefix(string(r.ID), "u") == string(uid)) {
				return people[i].name
			}
		}
	}
	return "Người dùng Zalo"
}

func resolveGroupName(gid model.ID, fallback string) string {
	if gid != "" && groups != nil {
		clean := gid.StripGroupPrefix()
		for i, r := range groups.rows {
			if i < len(people) && !r.Direct && r.ID.StripGroupPrefix() == clean {
				return people[i].name
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "Cuộc gọi nhóm"
}

func (n *network) rejectBusyOffer(o *callOffer) {
	if o == nil || o.call == nil {
		return
	}
	if o.inCallStatus == "" {
		o.inCallStatus = "zalo"
	}
	o.logWithReason("Gọi nhỡ", callEndBusy)
	tr := n.callTransport()
	if tr == nil || n == nil || n.wg == nil {
		return
	}
	inCallStatus := o.inCallStatus
	parent := n.ctx
	if parent == nil {
		parent = context.Background()
	}
	n.wg.Go(func() {
		ctx, stop := context.WithTimeout(parent, 5*time.Second)
		defer stop()
		if o.call.IsGroup {
			busyData, _ := json.Marshal(map[string]string{"inCallStatus": inCallStatus})
			_, _ = tr.GroupCallReply(ctx, map[string]any{
				"calleeId":     tr.SelfID().String(),
				"callId":       o.call.CallID,
				"callType":     groupCallTypeWire(o.call.IsVideo),
				"hostCall":     o.hostID.String(),
				"status":       1, // CALLEE_BUSY
				"inCallStatus": inCallStatus,
				"data":         string(busyData),
				"partners":     "[]",
			})
			return
		}
		typ := zalo.CallTypeVoice
		if o.call.IsVideo {
			typ = zalo.CallTypeVideo
		}
		_, _ = tr.CancelCall(ctx, o.call.CallerID, o.call.CallID, typ)
	})
}

func (n *network) rejectIncomingOffer(o *callOffer) {
	if o == nil || o.call == nil {
		return
	}
	o.logWithReason("Đã từ chối", callEndRejected)
	tr := n.callTransport()
	if tr == nil || n == nil || n.wg == nil {
		return
	}
	parent := n.ctx
	if parent == nil {
		parent = context.Background()
	}
	n.wg.Go(func() {
		ctx, stop := context.WithTimeout(parent, 5*time.Second)
		defer stop()
		if o.call.IsGroup {
			_, _ = tr.GroupCallCancel(ctx, map[string]any{
				"calleeId": tr.SelfID().String(),
				"callId":   o.call.CallID,
				"callType": groupCallTypeWire(o.call.IsVideo),
				"hostCall": o.hostID.String(),
				"status":   3, // CALLEE_REJECT
				"data":     "",
				"partners": "[]",
			})
			return
		}
		typ := zalo.CallTypeVoice
		if o.call.IsVideo {
			typ = zalo.CallTypeVideo
		}
		_, _ = tr.CancelCall(ctx, o.call.CallerID, o.call.CallID, typ)
	})
}

func (n *network) tickCalls() bool {
	changed := false
poll:
	for range 16 {
		select {
		case s := <-n.callSignals:
			switch s.Action {
			case "request", "group_request":
				if !receiveIncomingCallsEnabled() || !receiveCallWithDevices(settingsUI.prefs, audioList) {
					continue
				}
				offer, err := parseIncomingOfferSignal(s)
				if err != nil {
					continue
				}
				// STRICT INVARIANT: NEVER auto-answer incoming calls.
				if activeCall != nil {
					offer.inCallStatus = "zalo"
					n.rejectBusyOffer(offer)
					changed = true
					continue
				}
				if n.offer != nil {
					if n.offer.call != nil && n.offer.call.CallID == offer.call.CallID {
						continue // duplicate ring invite for same call
					}
					offer.inCallStatus = "zalo"
					n.rejectBusyOffer(offer)
					changed = true
					continue
				}
				n.offer = offer
				if !screenLock.open() && !personal().Alerts.NoFlash {
					n.alerts.flash()
				}
				changed = true
			case "cancel", "end_call", "group_cancel", "group_end_call", "group_finish":
				sigID := signalCallID(s, parseSignalDataMap(s.Data))
				if n.offer != nil && n.offer.call != nil && (sigID == 0 || n.offer.call.CallID == sigID) {
					stopIncomingRingtone()
					n.offer.logWithReason("Gọi nhỡ", callEndMissed)
					n.offer = nil
					closeIncomingCallSubWindow()
					changed = true
					continue
				}
				if activeCall != nil {
					if activeCall.handleSignal(s) {
						changed = true
					}
				}
			default:
				if activeCall != nil {
					if activeCall.handleSignal(s) {
						changed = true
					}
				}
			}
		default:
			break poll
		}
	}
	o := n.offer
	if o == nil {
		if incomingCallSubWin != nil {
			closeIncomingCallSubWindow()
		}
		return changed
	}
	if time.Now().After(o.until) {
		stopIncomingRingtone()
		o.logWithReason("Gọi nhỡ", callEndTimeout)
		n.offer = nil
		closeIncomingCallSubWindow()
		return true
	}
	// STRICT INVARIANT: Never surface incoming call UI over App Lock or active call,
	// but ALWAYS surface immediately over ALL other overlays (PTV, menus, sheets, crop, social!).
	if screenLock.open() || activeCall != nil {
		if incomingCallSubWin != nil {
			closeIncomingCallSubWindow()
		}
		return changed
	}
	if !o.presented {
		n.presentIncomingOffer(o)
		return true
	}
	if multiWindowEnabled() && (incomingCallSubWin == nil || incomingCallSubWin.closing) {
		if _, ok := ensureIncomingCallSubWindow(o); ok {
			changed = true
		}
	}
	return changed
}

func resolveIncomingOfferIdentity(o *callOffer) (displayName, avatar string, slot int) {
	slot = -1
	if o == nil || o.call == nil {
		return "Người dùng Zalo", "", -1
	}
	if o.call.IsGroup {
		displayName = resolveGroupName(o.groupID, o.groupName)
		if o.groupID != "" {
			clean := o.groupID.StripGroupPrefix()
			if groups != nil {
				for i, r := range groups.rows {
					if !r.Direct && r.ID.StripGroupPrefix() == clean {
						slot = i
						avatar = conversationAvatar(r)
						break
					}
				}
			}
		}
		return displayName, avatar, slot
	}
	uid := o.call.CallerID
	displayName = resolvePeerName(uid)
	if groups != nil {
		if idx := callSlot("u" + uid); idx >= 0 {
			slot = idx
		} else if idx := callSlot(uid); idx >= 0 {
			slot = idx
		}
		if slot >= 0 && slot < len(groups.rows) {
			avatar = conversationAvatar(groups.rows[slot])
		}
		if avatar == "" && groups.senderPhotos != nil {
			avatar = groups.senderPhotos[strings.TrimPrefix(uid.String(), "u")]
		}
	}
	return displayName, avatar, slot
}

func (n *network) presentIncomingOffer(o *callOffer) {
	if o == nil || o.call == nil {
		return
	}
	o.callerName = resolvePeerName(o.call.CallerID)
	_, av, slot := resolveIncomingOfferIdentity(o)
	o.callerAvatar = av
	o.callerSlot = slot
	o.presented = true
	// Decouple incoming call ringtone from message notification mute (Alerts.NoSound),
	// matching Real Zalo PC where message mute never silences incoming calls.
	if !screenLock.open() {
		startIncomingRingtone(o.call.CallID)
	}
	// Real Zalo PC wire parity (W2): send 407 (/api/voicecall/ringring) immediately
	// when incoming 1-1 call starts ringing so caller transitions to "Đang đổ chuông ...".
	if !o.ringNotified && !o.call.IsGroup && !o.call.RingRingSent {
		o.ringNotified = true
		if tr := n.callTransport(); tr != nil {
			parent := n.ctx
			if parent == nil {
				parent = context.Background()
			}
			icRef := o.call
			notifyFn := func() {
				ctx, stop := context.WithTimeout(parent, 5*time.Second)
				defer stop()
				_ = tr.NotifyIncomingRinging(ctx, icRef)
			}
			if n.wg != nil {
				n.wg.Go(notifyFn)
			} else {
				go notifyFn()
			}
		}
	}
	if !screenLock.open() && activeCall == nil && multiWindowEnabled() {
		_, _ = ensureIncomingCallSubWindow(o)
	}
	wakeUI()
}

func (n *network) acceptIncomingOffer(o *callOffer, withVideo bool) bool {
	return n.acceptIncomingOfferOpts(o, withVideo, false)
}

// acceptIncomingOfferOpts accepts an incoming 1-1 or group call. When
// startCameraPaused is true ("Trả lời không mở camera" on incoming video/group
// calls), it preserves full video session negotiation (IsVideo=true, receiving
// caller video) while starting local camera TX paused (isOnCam=0).
func (n *network) acceptIncomingOfferOpts(o *callOffer, withVideo, startCameraPaused bool) bool {
	if n == nil || o == nil || o.call == nil || n.offer != o || time.Now().After(o.until) {
		return false
	}
	stopIncomingRingtone()
	n.offer = nil
	closeIncomingCallSubWindow()
	closeMenu()
	closePhoto()
	closeCrop()
	modalTitle, modalText, modalAction = "", "", nil
	displayName, _, _ := resolveIncomingOfferIdentity(o)
	icCopy := *o.call
	effectiveVideo := withVideo
	if startCameraPaused && o.call.IsVideo {
		effectiveVideo = true
	}
	if !effectiveVideo {
		icCopy.IsVideo = false
	}
	offerCopy := *o
	offerCopy.call = &icCopy
	cfg := zalo.MediaCallConfig{
		CalleeID:          icCopy.CallerID,
		GroupID:           o.groupID,
		IsVideo:           effectiveVideo,
		StartCameraPaused: startCameraPaused && effectiveVideo,
		Invitees:          o.participants,
	}
	beginCallWithOffer(displayName, cfg, &offerCopy)
	wakeUI()
	return true
}

// ignoreIncomingOffer dismisses the incoming popup ("Bỏ qua") and silences the
// ringtone locally without sending a rejection or triggering the reject snackbar.
func (n *network) ignoreIncomingOffer(o *callOffer) bool {
	if n == nil || o == nil || n.offer != o {
		return false
	}
	stopIncomingRingtone()
	n.offer = nil
	closeIncomingCallSubWindow()
	o.logWithReason("Gọi nhỡ", callEndMissed)
	wakeUI()
	return true
}

func (n *network) declineIncomingOffer(o *callOffer) bool {
	if n == nil || o == nil || n.offer != o {
		return false
	}
	stopIncomingRingtone()
	n.offer = nil
	closeIncomingCallSubWindow()
	n.rejectIncomingOffer(o)
	recordIncomingCallRejection()
	wakeUI()
	return true
}

func callDirectory() {
	if activeCall != nil {
		activeCall.show()
		return
	}
	d := newSheet("Cuộc gọi", nil)
	d.hint, d.search = "Tìm người hoặc nhóm", true
	d.add("Speaker_s2_24_Filled", "Âm thanh và cuộc gọi", "Micrô, loa, tai nghe và camera", soundSettings)
	d.add("Link_24_Line", "Tham gia bằng liên kết cuộc gọi", "Dán liên kết cuộc gọi nhóm Zalo", promptJoinCallByLink)
	for _, i := range groups.order {
		if hiddenChat(groups.rows[i].ID) {
			continue
		}
		if i < 0 || i >= len(people) {
			continue
		}
		idx := i
		icon := "outline-call"
		if !groups.rows[idx].Direct {
			icon = "Group_24_Line"
		}
		d.add(icon, people[idx].name, "", func() {
			x := newSheet(people[idx].name, callDirectory)
			x.add("outline-call", "Gọi thoại", "", func() { launchCall(idx, false) })
			x.add("icon-outline-video", "Gọi video", "", func() { launchCall(idx, true) })
		})
	}
}

func promptJoinCallByLink() {
	form("Tham gia bằng liên kết", "Dán liên kết cuộc gọi nhóm", "", "Tham gia", callDirectory, func(link string) {
		if err := joinGroupCallByLink(link); err != nil {
			if sheet != nil {
				sheet.status = err.Error()
			} else {
				notice(err.Error())
			}
			return
		}
	})
}

func parseGroupCallLink(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: nhập liên kết cuộc gọi nhóm", ErrCallInvalidLink)
	}
	low := strings.ToLower(s)
	if !strings.HasPrefix(low, "https://call.zalo.me/") && !strings.HasPrefix(low, "https://zalo.me/g/") && !strings.HasPrefix(low, "zalo://call/") {
		return "", fmt.Errorf("%w: liên kết không đúng định dạng Zalo", ErrCallInvalidLink)
	}
	code := s[strings.LastIndex(s, "/")+1:]
	if q := strings.IndexByte(code, '?'); q >= 0 {
		code = code[:q]
	}
	code = strings.TrimSpace(code)
	if len(code) < 3 {
		return "", fmt.Errorf("%w: thiếu mã cuộc gọi", ErrCallInvalidLink)
	}
	return code, nil
}

func joinGroupCallByLink(rawLink string) error {
	if activeCall != nil {
		return errors.New("Bạn đang ở trong một cuộc gọi khác")
	}
	code, err := parseGroupCallLink(rawLink)
	if err != nil {
		return err
	}
	if local != nil {
		cfg := zalo.MediaCallConfig{GroupID: model.ID("link-" + code), IsVideo: false}
		beginCall("Cuộc gọi nhóm ("+code+")", cfg, nil)
		return nil
	}
	if online == nil || online.c == nil {
		return errors.New("Cần đăng nhập để tham gia cuộc gọi")
	}
	// Core CallService.GroupCallJoinByLink/InfoByLink/VerifyByLink are deprecated stubs returning
	// ErrUnsupportedOperation because PC 26.10.20 has no matching endpoint. Report honestly instead
	// of calling deprecated stubs or faking a joined state.
	return fmt.Errorf("Tham gia cuộc gọi bằng liên kết chưa được máy chủ Zalo PC hỗ trợ (%w)", zalo.ErrUnsupportedOperation)
}

func launchCall(i int, video bool) {
	if activeCall != nil {
		activeCall.show()
		return
	}
	if i < 0 || i >= len(groups.rows) {
		return
	}
	r, name := groups.rows[i], people[i].name
	if r.Left {
		notice("Bạn đã rời nhóm này")
		return
	}
	cfg := zalo.MediaCallConfig{IsVideo: video}
	var pickedNames map[model.ID]string
	ask := func(detail string) {
		title, access := "Gọi thoại", "Sử dụng micrô"
		if video {
			title, access = "Gọi video", "Sử dụng camera và micrô"
		}
		if local != nil {
			access = "Mô phỏng ngoại tuyến, không mở thiết bị"
		}
		confirm(title, detail+"\n"+access, func() {
			dismissSheet()
			beginCallWithNames(name, cfg, nil, pickedNames)
		})
	}
	if r.Direct {
		cfg.CalleeID = model.ID(strings.TrimPrefix(r.ID.String(), "u"))
		dismissSheet()
		beginCallWithNames(name, cfg, nil, nil)
		return
	}
	cfg.GroupID = r.ID
	pickedNames = map[model.ID]string{}
	d := newSheet("Tạo cuộc gọi", nil)
	d.hint, d.search, d.ok = "Tìm kiếm thành viên", true, "Gọi"
	var names []string
	updateSummary := func() {
		if len(names) > 0 {
			d.ok = fmt.Sprintf("Gọi (%d)", len(names))
			d.status = fmt.Sprintf("Đã chọn (%d/%d): %s", len(names), maxInitialGroupInvitees, strings.Join(names, ", "))
		} else {
			d.ok = "Gọi"
			d.status = ""
		}
	}
	add := func(list []personChoice, me model.ID, hideNonAdmins bool, adminSet map[model.ID]bool) {
		for _, p := range list {
			if p.id == me || local == nil && !validID(p.id) {
				continue
			}
			if hideNonAdmins && p.role == "" && !adminSet[p.id] {
				continue
			}
			choice := p
			idx := len(d.rows)
			d.add("icn-todo-list-checkbox-empty", choice.name, choice.role, func() {
				if j := slices.Index(cfg.Invitees, choice.id); j >= 0 {
					cfg.Invitees = slices.Delete(cfg.Invitees, j, j+1)
					names = slices.Delete(names, j, j+1)
					delete(pickedNames, choice.id)
					d.rows[idx].icon = "icn-todo-list-checkbox-empty"
					d.rows[idx].checked = false
				} else if len(cfg.Invitees) < maxInitialGroupInvitees {
					cfg.Invitees = append(cfg.Invitees, choice.id)
					names = append(names, choice.name)
					pickedNames[choice.id] = choice.name
					d.rows[idx].icon = "icn-todo-list-checkbox-checked"
					d.rows[idx].checked = true
				} else {
					d.status = fmt.Sprintf("Chọn tối đa %d người khi bắt đầu (có thể thêm sau)", maxInitialGroupInvitees)
					return
				}
				updateSummary()
			})
		}
		if hideNonAdmins && len(names) == 0 {
			d.status = "Nhóm đang ẩn danh sách thành viên — chỉ hiển thị trưởng/phó nhóm"
		}
	}
	d.accept = func(string) {
		if len(names) == 0 {
			d.status = "Chọn ít nhất một người"
			return
		}
		ask(name + "\n" + strings.Join(names, ", "))
	}
	if local != nil {
		add(local.roster(i), "self", false, nil)
		return
	}
	contacts := gatherKnownContactsForCallRoster()
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		info, e := callFetchGroupInfoFn(ctx, c, r.ID)
		if e != nil {
			return nil, e
		}
		if info == nil || info.GroupID.StripGroupPrefix() != r.ID.StripGroupPrefix() {
			return nil, fmt.Errorf("group mismatch")
		}
		me := c.SelfID()
		peers := groupRoster(info, contacts)
		hideNonAdmins := info.Setting.LockViewMember != 0 && !canViewGroupMembers(info, me)
		adminSet := groupAdminIDSet(info)
		return func() { add(peers, me, hideNonAdmins, adminSet) }, nil
	})
}

func gatherKnownContactsForCallRoster() []personChoice {
	if groups == nil {
		return nil
	}
	var contacts []personChoice
	for j, row := range groups.rows {
		if row.Direct && j < len(people) {
			uid := model.ID(strings.TrimPrefix(row.ID.String(), "u"))
			av := conversationAvatar(row)
			if av == "" && groups.senderPhotos != nil {
				av = groups.senderPhotos[uid.String()]
			}
			contacts = append(contacts, personChoice{slot: j, id: uid, name: people[j].name, avatar: av})
		}
	}
	return contacts
}

func groupAdminIDSet(info *model.GroupInfo) map[model.ID]bool {
	out := map[model.ID]bool{}
	if info == nil {
		return out
	}
	if info.CreatorID != "" {
		out[info.CreatorID] = true
	}
	for _, id := range info.AdminIDs {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

func groupCallTypeWire(video bool) int {
	if video {
		return 1
	}
	return 0
}

func classifyCallDeviceError(err error, video bool) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, ErrCameraUnavailable), errors.Is(err, ErrSelectedCameraUnavailable):
		return "Zalo không thể tìm ra camera trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case errors.Is(err, ErrMicUnavailable):
		return "Zalo không thể tìm ra micro trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case errors.Is(err, ErrSpeakerUnavailable):
		return "Zalo không thể tìm ra loa/tai nghe trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case errors.Is(err, ErrFFmpegUnavailable):
		return "Không tìm thấy FFmpeg để xử lý âm thanh và video cuộc gọi."
	}
	low := strings.ToLower(err.Error())
	switch {
	case strings.Contains(low, "camera"):
		return "Zalo không thể tìm ra camera trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case strings.Contains(low, "microphone") && strings.Contains(low, "speaker"):
		return "Zalo không thể tìm ra micro và loa/tai nghe trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case strings.Contains(low, "microphone") || strings.Contains(low, "mic"):
		return "Zalo không thể tìm ra micro trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case strings.Contains(low, "speaker") || strings.Contains(low, "audio device"):
		return "Zalo không thể tìm ra loa/tai nghe trên máy của bạn. Vui lòng kiểm tra và thử lại."
	case video:
		return "Không thể thực hiện cuộc gọi. Kiểm tra FFmpeg, micrô, loa và camera."
	default:
		return "Không thể thực hiện cuộc gọi. Kiểm tra FFmpeg, micrô và loa."
	}
}

func beginCall(name string, cfg zalo.MediaCallConfig, ic *zalo.IncomingCall) {
	var offer *callOffer
	if ic != nil {
		offer = &callOffer{call: ic, groupID: cfg.GroupID, hostID: ic.CallerID, participants: cfg.Invitees}
	}
	beginCallWithOffer(name, cfg, offer)
}

func beginCallWithNames(name string, cfg zalo.MediaCallConfig, ic *zalo.IncomingCall, names map[model.ID]string) {
	var offer *callOffer
	if ic != nil {
		offer = &callOffer{call: ic, groupID: cfg.GroupID, hostID: ic.CallerID, participants: cfg.Invitees}
	}
	beginCallInternal(name, cfg, offer, names)
}

func beginCallWithOffer(name string, cfg zalo.MediaCallConfig, offer *callOffer) {
	beginCallInternal(name, cfg, offer, nil)
}

func beginCallInternal(name string, cfg zalo.MediaCallConfig, offer *callOffer, inviteeNames map[model.ID]string) {
	if activeCall != nil {
		notice("Bạn đang ở trong một cuộc gọi khác")
		return
	}
	dismissAfterCall()
	closeIncomingCallSubWindow()
	stopIncomingRingtone()
	var ic *zalo.IncomingCall
	if offer != nil {
		ic = offer.call
	}
	parent := context.Background()
	var tr callTransport
	var wg *sync.WaitGroup
	if online != nil {
		if online.ctx != nil {
			parent = online.ctx
		}
		tr = online.callTransport()
		wg = online.wg
	} else if local == nil {
		return
	}
	ctx, stop := context.WithCancel(parent)
	bridge := &mediaBridge{
		ctx:           ctx,
		stop:          stop,
		failed:        make(chan struct{}, 1),
		cameraChanged: make(chan struct{}, 1),
	}
	if cfg.StartCameraPaused {
		bridge.paused.Store(true)
	}
	isGroup := !cfg.GroupID.IsEmpty() || (ic != nil && ic.IsGroup)
	selfID := model.ID("self")
	if tr != nil && tr.SelfID() != "" {
		selfID = tr.SelfID()
	}
	a := &callState{
		name:              name,
		video:             cfg.IsVideo,
		startCameraPaused: cfg.StartCameraPaused,
		bridge:            bridge,
		sample:            local != nil,
		isGroup:           isGroup,
		groupID:           model.ID(cfg.GroupID.StripGroupPrefix()),
		peerID:            cfg.CalleeID,
		selfID:            selfID,
		maxParticipants:   defaultMaxGroupCallUsers,
		phase:             callPreparing,
		status:            "Đang kiểm tra thiết bị",
		events:            make(chan string, 12),
		eventCh:           make(chan callEvent, 16),
		started:           time.Now(),
		incoming:          ic != nil,
		signalQuality:     3,
		transport:         tr,
	}
	if offer != nil && offer.callerAvatar != "" {
		a.peerAvatarURL = offer.callerAvatar
	}
	if ic != nil {
		a.callID = ic.CallID
		a.sessionID = ic.Session
		if a.peerID == "" {
			a.peerID = ic.CallerID
		}
		if ic.IsGroup {
			a.isGroup = true
			if offer != nil && offer.groupID != "" {
				a.groupID = model.ID(offer.groupID.StripGroupPrefix())
			}
			if offer != nil && offer.hostID != "" {
				a.hostID = offer.hostID
			} else {
				a.hostID = ic.CallerID
			}
			a.isHost = a.hostID != "" && a.hostID == a.selfID
		}
	} else if isGroup {
		a.hostID = selfID
		a.isHost = true
	}
	a.thread = cfg.GroupID
	if a.thread == "" && a.groupID != "" {
		a.thread = a.groupID
	}
	if a.thread == "" && cfg.CalleeID != "" {
		a.thread = cfg.CalleeID
		if local == nil && !strings.HasPrefix(string(a.thread), "u") {
			a.thread = "u" + a.thread
		}
	}
	if cfg.IsVideo {
		bridge.surface = newVideoSurface()
		bridge.selfSurface = newVideoSurface()
	}
	bridge.setCameraErrorHandler(func(err error) {
		if a == nil || err == nil {
			return
		}
		a.mu.Lock()
		if a.phase == callEnded {
			a.mu.Unlock()
			return
		}
		a.warning = classifyCallDeviceError(err, true)
		if p := a.findParticipantLocked(a.selfID); p != nil {
			p.CamOff = true
		}
		a.mu.Unlock()
		a.reconcileVideoGate()
		a.sendLocalMediaState()
		a.markDirty()
	})
	if isGroup {
		a.initGroupParticipants(cfg.Invitees, inviteeNames, offer)
	}
	// Clear any stale end-call toast from a prior call so it never overlaps the new call's UI.
	if strings.HasPrefix(toast, "Cuộc gọi") {
		toast = ""
	}
	activeCall = a
	if a.sample {
		a.phase = callConnected
		a.status = "Cuộc gọi mẫu"
		a.since = time.Now()
		a.bridge.connected.Store(true)
		for i := range a.participants {
			if a.participants[i].State == "ringing" {
				a.participants[i].State = "connected"
			}
		}
		a.show()
		return
	}
	a.show()
	if ic == nil && !a.sample {
		startCallTone(ToneConnecting)
	}
	run := func() { a.runLiveCall(ctx, cfg, ic, tr) }
	if wg != nil {
		wg.Go(run)
	} else {
		go run()
	}
}

func (a *callState) initGroupParticipants(invitees []model.ID, names map[model.ID]string, offer *callOffer) {
	selfName := "Bạn"
	if live && profileName != "" {
		selfName = profileName
	}
	selfRole := "member"
	if a.isHost {
		selfRole = "host"
	}
	a.participants = []callParticipant{{
		ID:     a.selfID,
		Name:   selfName,
		Slot:   -1,
		Role:   selfRole,
		State:  "connected",
		CamOff: !a.video || a.startCameraPaused,
		IsSelf: true,
	}}
	seen := map[model.ID]bool{a.selfID: true}
	addPeer := func(id model.ID, role, state string) {
		id = model.ID(strings.TrimPrefix(strings.TrimSpace(string(id)), "u"))
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		pname := ""
		if names != nil {
			pname = names[id]
		}
		slot := callSlot("u" + id)
		if slot < 0 {
			slot = callSlot(id)
		}
		if pname == "" {
			if slot >= 0 && slot < len(people) {
				pname = people[slot].name
			} else {
				pname = resolvePeerName(id)
			}
		}
		if pname == "Người dùng Zalo" {
			pname = "Thành viên " + id.String()
		}
		a.participants = append(a.participants, callParticipant{
			ID:     id,
			Name:   pname,
			Slot:   slot,
			Role:   role,
			State:  state,
			CamOff: !a.video,
		})
	}
	if offer != nil && offer.hostID != "" && offer.hostID != a.selfID {
		addPeer(offer.hostID, "host", "connected")
	}
	for _, id := range invitees {
		role := "member"
		if id == a.hostID {
			role = "host"
		}
		state := "ringing"
		if a.incoming {
			state = "connected"
		}
		addPeer(id, role, state)
	}
}

func (a *callState) emitEvent(ev callEvent) {
	select {
	case a.eventCh <- ev:
		wakeUI()
	default:
	}
}

func (a *callState) runLiveCall(ctx context.Context, cfg zalo.MediaCallConfig, ic *zalo.IncomingCall, tr callTransport) {
	defer a.releaseResources()
	defer close(a.eventCh)
	defer close(a.events)

	if tr == nil {
		a.emitEvent(callEvent{phase: callEnded, status: "Dịch vụ cuộc gọi chưa sẵn sàng", endReason: callEndDisconnected, ended: true})
		return
	}
	cfg.ExternalMediaState = true
	if err := callMediaPrepareFn(a.bridge, &cfg); err != nil {
		a.emitEvent(callEvent{phase: callEnded, status: classifyCallDeviceError(err, cfg.IsVideo), endReason: callEndDeviceError, ended: true})
		return
	}
	if ctx.Err() != nil {
		return
	}

	// Incoming group call signaling path (core AcceptMediaCall only supports 1-1).
	if ic != nil && ic.IsGroup {
		a.runIncomingGroupCall(ctx, cfg, ic, tr)
		return
	}

	if ic != nil {
		a.emitEvent(callEvent{phase: callConnecting, status: "Đang kết nối…"})
	} else {
		a.emitEvent(callEvent{phase: callDialing, status: "Đang gọi…"})
	}

	if a.bridge != nil && a.bridge.paused.Load() {
		cfg.StartCameraPaused = true
	}

	var session callMediaSession
	var err error
	if ic != nil {
		session, err = tr.AcceptMediaCall(ctx, ic, cfg)
	} else {
		session, err = tr.DialMediaCall(ctx, cfg)
	}
	if err != nil || session == nil {
		msg := "Không kết nối được cuộc gọi"
		reason := callEndDisconnected
		if err != nil {
			low := strings.ToLower(err.Error())
			switch {
			case strings.Contains(low, "busy") || strings.Contains(low, "status=1"):
				msg, reason = "Người nhận bận", callEndBusy
			case strings.Contains(low, "reject") || strings.Contains(low, "refused"):
				msg, reason = "Người nhận từ chối", callEndRejected
			}
		}
		a.emitEvent(callEvent{phase: callEnded, status: msg, endReason: reason, ended: true})
		return
	}

	a.mu.Lock()
	if ctx.Err() != nil || a.phase == callEnded {
		a.mu.Unlock()
		_ = session.Close()
		return
	}
	a.session = session
	if cid := session.CallID(); cid > 0 {
		a.callID = cid
	}
	a.mu.Unlock()
	bindSessionVideoCallbacks(a.bridge, session)
	a.reconcileVideoGate()
	a.emitEvent(callEvent{phase: callDialing, status: "Đang kết nối…", callID: session.CallID()})

	ring, answer := session.Ringing(), session.Answered()
	timer := time.NewTimer(callRingTimeout)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			select {
			case <-a.bridge.failed:
				a.emitEvent(callEvent{phase: callEnded, status: "Thiết bị âm thanh hoặc video đã ngắt", endReason: callEndDeviceError, ended: true})
			default:
			}
			return
		case <-timer.C:
			a.emitEvent(callEvent{phase: callEnded, status: "Không có người trả lời", endReason: callEndTimeout, ended: true})
			return
		case <-session.Done():
			a.mu.Lock()
			reason := a.endReason
			status := a.status
			alreadyEnded := a.phase == callEnded
			a.mu.Unlock()
			if !alreadyEnded {
				if reason == callEndNormal {
					status = "Cuộc gọi đã kết thúc"
				}
				a.emitEvent(callEvent{phase: callEnded, status: status, endReason: reason, ended: true})
			}
			return
		case <-ring:
			ring = nil
			a.emitEvent(callEvent{phase: callRinging, status: "Đang đổ chuông…"})
		case <-answer:
			a.connectMediaIfActive()
			timer.Stop()
			ring, answer = nil, nil
			a.emitEvent(callEvent{phase: callConnected, status: "Đã kết nối"})
		}
	}
}

func (a *callState) runIncomingGroupCall(ctx context.Context, cfg zalo.MediaCallConfig, ic *zalo.IncomingCall, tr callTransport) {
	a.emitEvent(callEvent{phase: callConnecting, status: "Đang tham gia cuộc gọi nhóm…"})
	wireType := groupCallTypeWire(cfg.IsVideo)
	selfStr := tr.SelfID().String()
	hostStr := a.hostID.String()
	if hostStr == "" {
		hostStr = ic.CallerID.String()
	}
	_, _ = tr.GroupCallRingRing(ctx, map[string]any{
		"calleeId": selfStr,
		"callId":   ic.CallID,
		"callType": wireType,
		"hostCall": hostStr,
		"data":     "",
		"partners": "[]",
	})
	replyRaw, err := tr.GroupCallReply(ctx, map[string]any{
		"calleeId": selfStr,
		"callId":   ic.CallID,
		"callType": wireType,
		"hostCall": hostStr,
		"status":   0,
		"data":     "",
		"partners": "[]",
	})
	if err != nil {
		a.emitEvent(callEvent{phase: callEnded, status: "Không thể trả lời cuộc gọi nhóm", endReason: callEndDisconnected, ended: true})
		return
	}
	videoStInit := wireType
	if cfg.StartCameraPaused || (a.bridge != nil && a.bridge.paused.Load()) {
		videoStInit = 0
	}
	joinRaw, err := tr.GroupCallJoin(ctx, map[string]any{
		"userId":      selfStr,
		"callId":      ic.CallID,
		"hostCall":    hostStr,
		"status":      0,
		"srcJoinCall": 1,
		"audiostate":  1,
		"videostate":  videoStInit,
		"data":        "",
	})
	if err != nil {
		a.emitEvent(callEvent{phase: callEnded, status: "Không thể tham gia cuộc gọi nhóm", endReason: callEndDisconnected, ended: true})
		return
	}
	_, _ = tr.GroupCallBroadcast(ctx, map[string]any{
		"callId":     ic.CallID,
		"hostCall":   hostStr,
		"userId":     selfStr,
		"callstate":  3,
		"audiostate": 1,
		"videostate": videoStInit,
		"params":     "",
	})
	rawInfo, infoErr := tr.GroupCallInfo(ctx, map[string]any{
		"callId":   ic.CallID,
		"hostCall": hostStr,
		"callType": wireType,
	})
	if infoErr == nil && len(rawInfo) > 0 {
		a.applyGroupStatePayload(parseSignalDataMap(rawInfo))
	}

	// Establish real RTP media for accepted incoming group calls whenever relay
	// endpoints are available from the invite / join / info payloads (P6C-07).
	var groupSess callMediaSession
	if callGroupMediaConnectFn != nil {
		endpoints := extractGroupRelayEndpoints(ic, replyRaw, joinRaw, rawInfo)
		if len(endpoints) > 0 {
			if s, mErr := callGroupMediaConnectFn(ctx, ic, cfg, endpoints); mErr == nil && s != nil {
				groupSess = s
			}
		}
	}

	a.mu.Lock()
	if groupSess != nil {
		a.session = groupSess
		a.signalingOnly = false
	} else {
		a.signalingOnly = true
	}
	a.mu.Unlock()
	if groupSess != nil {
		bindSessionVideoCallbacks(a.bridge, groupSess)
		a.reconcileVideoGate()
	}
	a.connectMediaIfActive()
	a.emitEvent(callEvent{phase: callConnected, status: "Đã tham gia cuộc gọi nhóm"})

	pingTicker := time.NewTicker(10 * time.Second)
	defer pingTicker.Stop()
	var sessDone <-chan struct{}
	if groupSess != nil {
		sessDone = groupSess.Done()
	}
	for {
		select {
		case <-ctx.Done():
			select {
			case <-a.bridge.failed:
				a.emitEvent(callEvent{phase: callEnded, status: "Thiết bị âm thanh hoặc video đã ngắt", endReason: callEndDeviceError, ended: true})
			default:
			}
			return
		case <-sessDone:
			sessDone = nil
			a.mu.Lock()
			ended := a.phase == callEnded
			a.mu.Unlock()
			if !ended {
				a.emitEvent(callEvent{phase: callEnded, status: "Mất kết nối cuộc gọi nhóm", endReason: callEndDisconnected, ended: true})
			}
			return
		case <-pingTicker.C:
			if ctx.Err() != nil {
				return
			}
			callSt, audioSt, videoSt := a.groupWireMediaState()
			_, _ = tr.GroupCallPing(ctx, map[string]any{
				"callId":     ic.CallID,
				"hostCall":   hostStr,
				"userId":     selfStr,
				"callstate":  callSt,
				"audiostate": audioSt,
				"videostate": videoSt,
				"params":     "",
			})
		}
	}
}

type groupRelayEndpoint struct {
	RTP  string
	RTCP string
}

func extractGroupRelayEndpoints(ic *zalo.IncomingCall, rawPayloads ...json.RawMessage) []groupRelayEndpoint {
	seen := map[string]bool{}
	var out []groupRelayEndpoint
	add := func(rtp, rtcp string) {
		rtp = strings.TrimSpace(rtp)
		rtcp = strings.TrimSpace(rtcp)
		if rtp == "" || seen[rtp] {
			return
		}
		seen[rtp] = true
		if rtcp == "" {
			rtcp = rtp
		}
		out = append(out, groupRelayEndpoint{RTP: rtp, RTCP: rtcp})
	}
	var scan func(m map[string]any, depth int)
	scan = func(m map[string]any, depth int) {
		if m == nil || depth > 4 {
			return
		}
		if rtp := signalMapStr(m, "rtpAddress", "rtp", "rtp_addr"); rtp != "" {
			add(rtp, signalMapStr(m, "rtcpAddress", "rtcp", "rtcp_addr"))
		}
		if srvs, ok := m["servers"].([]any); ok {
			for _, item := range srvs {
				if sm, ok := item.(map[string]any); ok {
					add(signalMapStr(sm, "rtp", "rtpAddress"), signalMapStr(sm, "rtcp", "rtcpAddress"))
				}
			}
		}
		for _, k := range []string{"data", "params", "callServer", "server"} {
			v, ok := m[k]
			if !ok || v == nil {
				continue
			}
			switch x := v.(type) {
			case map[string]any:
				scan(x, depth+1)
			case string:
				t := strings.TrimSpace(x)
				if strings.HasPrefix(t, "{") {
					scan(parseSignalDataMap(json.RawMessage(t)), depth+1)
				}
			}
		}
	}
	if ic != nil {
		for _, srv := range ic.Servers {
			add(srv.RTP, srv.RTCP)
		}
		scan(ic.Data, 0)
	}
	for _, raw := range rawPayloads {
		if len(raw) > 0 {
			scan(parseSignalDataMap(raw), 0)
		}
	}
	return out
}

type incomingGroupRTPSession struct {
	callID       int
	rtpConn      *net.UDPConn
	rtpAddr      *net.UDPAddr
	rtcpAddr     *net.UDPAddr
	cfg          zalo.MediaCallConfig
	videoEnabled atomic.Bool
	videoSendMu  sync.Mutex
	videoEpoch   uint64 // protected by videoSendMu
	ringCh       chan struct{}
	answerCh     chan struct{}
	doneCh       chan struct{}
	closeOnce    sync.Once
	txAud        atomic.Uint32
	rxAud        atomic.Uint32
	txVid        atomic.Uint32
	txVidFrm     atomic.Uint32
	rxVid        atomic.Uint32
	rxRTCP       atomic.Uint32
}

func (s *incomingGroupRTPSession) CallID() int               { return s.callID }
func (s *incomingGroupRTPSession) Ringing() <-chan struct{}  { return s.ringCh }
func (s *incomingGroupRTPSession) Answered() <-chan struct{} { return s.answerCh }
func (s *incomingGroupRTPSession) Done() <-chan struct{}     { return s.doneCh }
func (s *incomingGroupRTPSession) SetVideoEnabled(on bool) {
	s.videoSendMu.Lock()
	if !on {
		s.videoEpoch++
	}
	s.videoEnabled.Store(on)
	s.videoSendMu.Unlock()
}

func (s *incomingGroupRTPSession) InvalidateVideoSource() {
	s.videoSendMu.Lock()
	s.videoEpoch++
	s.videoSendMu.Unlock()
}

func (s *incomingGroupRTPSession) takeVideoFrame() ([]byte, uint64) {
	s.videoSendMu.Lock()
	defer s.videoSendMu.Unlock()
	if s.videoEnabled.Load() {
		select {
		case au := <-s.cfg.H264Input:
			return au, s.videoEpoch
		default:
		}
	}
	return nil, s.videoEpoch
}

func (s *incomingGroupRTPSession) writeVideoDatagram(epoch uint64, packet []byte) bool {
	s.videoSendMu.Lock()
	defer s.videoSendMu.Unlock()
	if epoch != s.videoEpoch || !s.videoEnabled.Load() {
		return false
	}
	if _, err := s.rtpConn.WriteToUDP(packet, s.rtpAddr); err == nil {
		s.txVid.Add(1)
		return true
	}
	return false
}
func (s *incomingGroupRTPSession) VideoEnabled() bool { return s.videoEnabled.Load() }
func (s *incomingGroupRTPSession) Stats() zalo.MediaCallStats {
	return zalo.MediaCallStats{
		AudioTxPackets: s.txAud.Load(),
		AudioRxPackets: s.rxAud.Load(),
		VideoTxPackets: s.txVid.Load(),
		VideoTxFrames:  s.txVidFrm.Load(),
		VideoRxPackets: s.rxVid.Load(),
		RTCPRxPackets:  s.rxRTCP.Load(),
	}
}
func (s *incomingGroupRTPSession) Close() error {
	s.closeOnce.Do(func() {
		close(s.doneCh)
		if s.rtpConn != nil {
			_ = s.rtpConn.Close()
		}
	})
	return nil
}

func connectIncomingGroupMedia(ctx context.Context, ic *zalo.IncomingCall, cfg zalo.MediaCallConfig, endpoints []groupRelayEndpoint) (callMediaSession, error) {
	if ic == nil || len(endpoints) == 0 {
		return nil, errors.New("no group relay endpoints")
	}
	var rtpAddr, rtcpAddr *net.UDPAddr
	for _, ep := range endpoints {
		if addr, err := net.ResolveUDPAddr("udp", ep.RTP); err == nil {
			rtpAddr = addr
			if ca, cErr := net.ResolveUDPAddr("udp", ep.RTCP); cErr == nil {
				rtcpAddr = ca
			} else {
				rtcpAddr = addr
			}
			break
		}
	}
	if rtpAddr == nil {
		return nil, errors.New("cannot resolve group RTP relay endpoint")
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	ringCh := make(chan struct{})
	answerCh := make(chan struct{})
	close(ringCh)
	close(answerCh)
	sess := &incomingGroupRTPSession{
		callID:   ic.CallID,
		rtpConn:  conn,
		rtpAddr:  rtpAddr,
		rtcpAddr: rtcpAddr,
		cfg:      cfg,
		ringCh:   ringCh,
		answerCh: answerCh,
		doneCh:   make(chan struct{}),
	}
	sess.videoEnabled.Store(cfg.IsVideo && !cfg.StartCameraPaused)
	go sess.runLoop(ctx)
	return sess, nil
}

func (s *incomingGroupRTPSession) runLoop(ctx context.Context) {
	defer func() { _ = s.Close() }()
	const (
		audioPT = 112
		videoPT = 97
	)
	ssrc := uint32(0x5A414C4F ^ s.callID)

	// RX goroutine: receive RTP/RTCP datagrams from relay and forward Opus/H264 payloads.
	go func() {
		buf := make([]byte, 4096)
		for {
			select {
			case <-s.doneCh:
				return
			case <-ctx.Done():
				return
			default:
			}
			_ = s.rtpConn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
			n, _, err := s.rtpConn.ReadFromUDP(buf)
			if err != nil || n < 12 {
				continue
			}
			pkt := buf[:n]
			if (pkt[0] & 0xC0) != 0x80 {
				continue
			}
			if pkt[1] >= 200 && pkt[1] <= 207 {
				s.rxRTCP.Add(1)
				continue
			}
			pt := pkt[1] & 0x7F
			cc := int(pkt[0] & 0x0F)
			off := 12 + cc*4
			if (pkt[0] & 0x10) != 0 {
				if n < off+4 {
					continue
				}
				extWords := int(binary.BigEndian.Uint16(pkt[off+2 : off+4]))
				off += 4 + extWords*4
			}
			if off >= n {
				continue
			}
			payload := append([]byte(nil), pkt[off:n]...)
			if pt == audioPT {
				s.rxAud.Add(1)
				if s.cfg.OnOpus != nil {
					s.cfg.OnOpus(payload)
				}
			} else if pt == videoPT || pt == 96 || pt == 98 {
				s.rxVid.Add(1)
				if s.cfg.OnH264 != nil {
					s.cfg.OnH264(payload)
				}
			}
		}
	}()

	var audSeq, vidSeq uint16
	var audTS, vidTS uint32
	buildRTP := func(pt uint8, marker bool, seq uint16, ts uint32, payload []byte) []byte {
		p := make([]byte, 12+len(payload))
		p[0] = 0x80
		p[1] = pt
		if marker {
			p[1] |= 0x80
		}
		binary.BigEndian.PutUint16(p[2:4], seq)
		binary.BigEndian.PutUint32(p[4:8], ts)
		binary.BigEndian.PutUint32(p[8:12], ssrc)
		copy(p[12:], payload)
		return p
	}

	audTicker := time.NewTicker(20 * time.Millisecond)
	defer audTicker.Stop()
	vidTicker := time.NewTicker(time.Second / 24)
	defer vidTicker.Stop()
	for {
		select {
		case <-s.doneCh:
			return
		case <-ctx.Done():
			return
		case <-audTicker.C:
			if s.cfg.OpusInput == nil {
				continue
			}
			select {
			case opus := <-s.cfg.OpusInput:
				if len(opus) == 0 || len(opus) > 1275 {
					continue
				}
				pkt := buildRTP(audioPT, false, audSeq, audTS, opus)
				audSeq++
				audTS += 320
				if _, err := s.rtpConn.WriteToUDP(pkt, s.rtpAddr); err == nil {
					s.txAud.Add(1)
				}
			default:
			}
		case <-vidTicker.C:
			au, epoch := s.takeVideoFrame()
			if len(au) == 0 || len(au) > 1<<20 {
				continue
			}
			const maxChunk = 1200
			frameComplete := true
			for off := 0; off < len(au); off += maxChunk {
				end := min(len(au), off+maxChunk)
				pkt := buildRTP(videoPT, end == len(au), vidSeq, vidTS, au[off:end])
				vidSeq++
				if !s.writeVideoDatagram(epoch, pkt) {
					frameComplete = false
					break
				}
			}
			vidTS += 3750
			if frameComplete {
				s.txVidFrm.Add(1)
			}
		}
	}
}

// Keep all three fields of the heartbeat on the same snapshot. The send
// worker can race with hold, a video upgrade, or a host muting this participant.
func (a *callState) groupWireMediaState() (state, audio, video int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phase == callEnded || a.released.Load() {
		return 0, 0, 0
	}
	if a.mediaHeldLocked() {
		return 4, 0, 0
	}
	state = 2
	if a.phase == callConnected {
		state = 3
	}
	return state, boolInt(!a.bridge.muted.Load()), boolInt(a.video && !a.bridge.paused.Load())
}

// A delayed transport answer must not reopen a held or ended call.
func (a *callState) connectMediaIfActive() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.mediaHeldLocked() && a.phase != callEnded && !a.released.Load() {
		a.bridge.connected.Store(true)
	}
}

func (a *callState) handleSignal(s event.CallSignal) bool {
	if a == nil {
		return false
	}
	data := parseSignalDataMap(s.Data)
	sigID := signalCallID(s, data)

	a.mu.Lock()
	if a.phase == callEnded {
		a.mu.Unlock()
		return false
	}
	if a.callID > 0 && sigID > 0 && a.callID != sigID {
		a.mu.Unlock()
		return false
	}
	if a.callID == 0 && sigID > 0 {
		a.callID = sigID
	}
	isGroup := a.isGroup
	a.mu.Unlock()

	actor := model.ID(signalMapStr(data, "userId", "uidN", "uidFrom", "fromId", "callerId"))
	if actor == "" {
		actor = s.CallerID
	}

	switch s.Action {
	case "ring_ring", "group_ring_ring":
		playRingback := false
		a.mu.Lock()
		if a.phase == callPreparing || a.phase == callDialing {
			a.phase = callRinging
			a.status = "Đang đổ chuông…"
			playRingback = !a.incoming && !a.sample
		}
		if isGroup && actor != "" {
			a.upsertParticipantLocked(actor, "", "member", "ringing")
		}
		a.mu.Unlock()
		if playRingback {
			startCallTone(ToneRingback)
		}
		a.update()
		return true

	case "answer", "group_answer":
		st, _ := signalMapInt(data, "status")
		if s.Action == "group_answer" {
			if extStr := signalMapStr(data, "extraData"); strings.HasPrefix(extStr, "{") {
				if ext := parseSignalDataMap(json.RawMessage(extStr)); ext != nil {
					if v, ok := signalMapInt(ext, "status"); ok {
						st = v
					}
				}
			}
		}
		switch st {
		case 0:
			becameConnected := false
			a.mu.Lock()
			if a.phase != callConnected && a.phase != callHeld {
				a.phase = callConnected
				a.status = "Đã kết nối"
				if a.since.IsZero() {
					a.since = time.Now()
				}
				becameConnected = true
			}
			if !a.mediaHeldLocked() {
				a.bridge.connected.Store(true)
			}
			if isGroup && actor != "" {
				a.upsertParticipantLocked(actor, "", "member", "connected")
			}
			vidCall := a.video
			a.mu.Unlock()
			if becameConnected {
				if vidCall {
					a.reconcileVideoGate()
				}
				if a.bridge != nil {
					a.sendLocalMediaState()
				}
			}
			stopCallTone()
			a.update()
			return true
		case 1: // CALLEE_BUSY
			if isGroup && actor != "" {
				a.mu.Lock()
				a.setParticipantStateLocked(actor, "busy")
				allDone := a.allRemoteFinishedLocked()
				a.mu.Unlock()
				if !allDone {
					a.update()
					return true
				}
			}
			a.terminate(callEndBusy, "Người nhận bận")
			return true
		case 2: // TIMEOUT
			if isGroup && actor != "" {
				a.mu.Lock()
				a.setParticipantStateLocked(actor, "left")
				allDone := a.allRemoteFinishedLocked()
				a.mu.Unlock()
				if !allDone {
					a.update()
					return true
				}
			}
			a.terminate(callEndTimeout, "Không có người trả lời")
			return true
		case 3, 4: // REJECTED
			if isGroup && actor != "" {
				a.mu.Lock()
				a.setParticipantStateLocked(actor, "rejected")
				allDone := a.allRemoteFinishedLocked()
				a.mu.Unlock()
				if !allDone {
					a.update()
					return true
				}
			}
			a.terminate(callEndRejected, "Người nhận từ chối")
			return true
		}

	case "cancel", "end_call":
		reason := callEndNormal
		if s.Action == "cancel" && a.since.IsZero() {
			reason = callEndCanceled
		}
		a.terminate(reason, reason.label(a.incoming))
		return true

	case "group_cancel", "group_end_call", "group_finish":
		endAll := s.Action == "group_finish"
		if v, ok := signalMapInt(data, "endAll", "hostEnd"); ok && v > 0 {
			endAll = true
		}
		if st, ok := signalMapInt(data, "status"); ok && st == 2 {
			endAll = true
		}
		if endAll {
			a.terminate(callEndHostEnded, "Người tổ chức đã kết thúc cuộc gọi")
			return true
		}
		if actor != "" && actor != a.selfID {
			a.mu.Lock()
			a.setParticipantStateLocked(actor, "left")
			allGone := a.allRemoteFinishedLocked()
			a.mu.Unlock()
			if allGone {
				a.terminate(callEndNormal, "Cuộc gọi nhóm đã kết thúc")
				return true
			}
			a.update()
			return true
		}
		a.terminate(callEndNormal, "Cuộc gọi nhóm đã kết thúc")
		return true

	case "holdreq", "hold_req":
		a.mu.Lock()
		changed := !a.remoteHold && (a.phase == callConnected || a.phase == callHeld)
		if changed {
			if !a.localHold {
				a.pauseMediaForHoldLocked()
			}
			a.remoteHold = true
			a.phase = callHeld
			a.status = "Đối phương đang giữ cuộc gọi"
		}
		tr, peer := a.transport, a.peerID
		a.mu.Unlock()
		if changed {
			a.reconcileVideoGate()
			a.stopSharingKeepCameraOff()
			a.sendLocalMediaState()
		}
		if tr != nil && !a.sample && peer != "" {
			go func() {
				ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				_, _ = tr.HoldResp(ctx, map[string]any{"toId": peer.String()})
			}()
		}
		a.update()
		return true

	case "unholdreq", "unhold_req":
		a.mu.Lock()
		resumed := a.remoteHold && !a.localHold && a.phase == callHeld
		a.remoteHold = false
		if resumed {
			a.resumeMediaAfterHoldLocked()
			a.phase = callConnected
			a.status = "Đã kết nối"
		}
		tr := a.transport
		peer := a.peerID
		a.mu.Unlock()
		a.reconcileVideoGate()
		if resumed {
			a.sendLocalMediaState()
		}
		if tr != nil && !a.sample && peer != "" {
			go func() {
				ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
				defer stop()
				_, _ = tr.UnholdResp(ctx, map[string]any{"toId": peer.String()})
			}()
		}
		a.update()
		return true

	case "holdresp", "hold_resp", "unholdresp", "unhold_resp":
		return true

	case "requestaudio2video", "audio2video", "switch_to_video":
		a.mu.Lock()
		if !a.video && (a.phase == callConnected || a.phase == callHeld) {
			// NEVER enable local camera without explicit user confirmation.
			a.pendingVideoUpgrade = true
			a.warning = "Đối phương muốn chuyển sang cuộc gọi video"
		}
		a.mu.Unlock()
		a.update()
		return true

	case "conf", "onoff_camera":
		requestPLI := false
		a.mu.Lock()
		if v, ok := signalMapInt(data, "isOnCam", "type"); ok {
			prevOff := a.remoteCamOff
			a.remoteCamOff = v == 0
			if v == 1 && prevOff {
				requestPLI = true
			}
			if v == 1 && !a.video && a.phase == callConnected {
				a.pendingVideoUpgrade = true
				a.warning = "Đối phương đã bật camera"
			}
		}
		// Zalo polarity: isOnMic == 0 means mic ON, isOnMic == 1 means mic MUTED.
		if v, ok := signalMapInt(data, "isOnMic"); ok {
			a.remoteMicMuted = v != 0
		}
		a.mu.Unlock()
		if requestPLI && a.bridge != nil {
			a.bridge.requestRemoteKeyframe()
		}
		a.update()
		return true

	case "requestsharescreen", "sharescreen", "group_sharescreen":
		st, _ := signalMapInt(data, "status", "shareScreen")
		sharing := st != 0
		a.mu.Lock()
		a.remoteScreenShare = sharing
		if isGroup && actor != "" {
			if p := a.findParticipantLocked(actor); p != nil {
				p.SharingScreen = sharing
			}
		}
		a.mu.Unlock()
		a.update()
		return true

	case "group_join", "group_adduser", "group_state", "group_broadcast", "group_notify":
		return a.handleGroupControlSignal(s.Action, data, actor)
	}
	return false
}

func (a *callState) handleGroupControlSignal(action string, data map[string]any, actor model.ID) bool {
	if data == nil {
		return false
	}
	// Check host commands targeting self or all participants.
	cmd := strings.ToLower(signalMapStr(data, "hostCmd", "cmd", "command", "action"))
	target := model.ID(signalMapStr(data, "targetId", "targetUid", "uid", "memberId"))
	if target == "" {
		target = actor
	}
	sender := model.ID(signalMapStr(data, "fromId", "hostCall", "actorId", "senderId"))

	switch cmd {
	case "end_all", "host_end", "finish_all":
		a.terminate(callEndHostEnded, "Người tổ chức đã kết thúc cuộc gọi")
		return true
	case "kick", "remove_user", "remove":
		if target == a.selfID {
			a.terminate(callEndKicked, "Bạn đã bị mời khỏi cuộc gọi")
			return true
		}
		if target != "" {
			a.mu.Lock()
			a.setParticipantStateLocked(target, "kicked")
			a.mu.Unlock()
			a.update()
			return true
		}
	case "mute_audio", "force_mute", "mute":
		if target == a.selfID || target == "all" {
			a.mu.Lock()
			changed := a.releasePTTLocked() || !a.bridge.muted.Load()
			a.bridge.muted.Store(true)
			if a.mediaHeldLocked() {
				a.preHoldMuted = true
			}
			a.warning = "Người tổ chức đã tắt micrô của bạn"
			if p := a.findParticipantLocked(a.selfID); p != nil {
				p.MicMuted = true
			}
			a.mu.Unlock()
			if changed {
				a.sendLocalMediaState()
			}
			a.update()
			return true
		}
		if target != "" {
			a.mu.Lock()
			if p := a.findParticipantLocked(target); p != nil {
				p.MicMuted = true
			}
			a.mu.Unlock()
			a.update()
			return true
		}
	case "mute_video", "stop_video":
		if target == a.selfID || target == "all" {
			a.mu.Lock()
			a.rememberCameraOffLocked()
			a.mu.Unlock()
			a.reconcileVideoGate()
			a.bridge.setCameraPaused(true)
			a.mu.Lock()
			a.warning = "Người tổ chức đã tắt camera của bạn"
			if p := a.findParticipantLocked(a.selfID); p != nil {
				p.CamOff = true
			}
			a.mu.Unlock()
			a.reconcileVideoGate()
			a.sendLocalMediaState()
			a.update()
			a.markDirty()
			return true
		}
		if target != "" {
			a.mu.Lock()
			if p := a.findParticipantLocked(target); p != nil {
				p.CamOff = true
			}
			a.mu.Unlock()
			a.update()
			return true
		}
	}

	// Standard state updates (join, add user, broadcast media states, full state sync).
	a.applyGroupStatePayload(data)

	if actor != "" && actor != a.selfID {
		a.mu.Lock()
		role := "member"
		if actor == a.hostID || actor == sender && signalMapStr(data, "hostCall") == actor.String() {
			role = "host"
		}
		state := "connected"
		if action == "group_adduser" {
			state = "ringing"
		}
		if cs, ok := signalMapInt(data, "callstate", "callState"); ok {
			switch cs {
			case 0:
				state = "left"
			case 2:
				state = "ringing"
			case 3, 4:
				state = "connected"
			}
		}
		p := a.upsertParticipantLocked(actor, signalMapStr(data, "name", "dName"), role, state)
		if aud, ok := signalMapInt(data, "audiostate", "audioState"); ok {
			p.MicMuted = aud == 0
		}
		if vid, ok := signalMapInt(data, "videostate", "videoState"); ok {
			p.CamOff = vid == 0
		}
		if sh, ok := signalMapInt(data, "shareScreen", "screenShare"); ok {
			p.SharingScreen = sh != 0
		}
		if sp, ok := signalMapInt(data, "speaking"); ok {
			p.Speaking = sp != 0
		}
		a.mu.Unlock()
	}
	a.update()
	return true
}

func (a *callState) applyGroupStatePayload(data map[string]any) {
	if data == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if host := model.ID(signalMapStr(data, "hostCall", "hostId")); host != "" {
		a.hostID = host
		a.isHost = host == a.selfID
		for i := range a.participants {
			if a.participants[i].ID == host {
				a.participants[i].Role = "host"
			} else if a.participants[i].Role == "host" {
				a.participants[i].Role = "member"
			}
		}
	}
	if mu, ok := signalMapInt(data, "maxUsers"); ok && mu > a.maxParticipants {
		a.maxParticipants = mu
	}
	for _, id := range extractPartnerIDs(data) {
		if id == a.selfID {
			continue
		}
		role := "member"
		if id == a.hostID {
			role = "host"
		}
		a.upsertParticipantLocked(id, "", role, "connected")
	}
}

func (a *callState) findParticipantLocked(id model.ID) *callParticipant {
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(string(id)), "u"))
	for i := range a.participants {
		if a.participants[i].ID == clean || a.participants[i].ID == id {
			return &a.participants[i]
		}
	}
	return nil
}

func (a *callState) upsertParticipantLocked(id model.ID, name, role, state string) *callParticipant {
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(string(id)), "u"))
	if p := a.findParticipantLocked(clean); p != nil {
		if name != "" {
			p.Name = name
		}
		if role == "host" {
			p.Role = "host"
		}
		if state != "" {
			p.State = state
		}
		return p
	}
	slot := callSlot("u" + clean)
	if slot < 0 {
		slot = callSlot(clean)
	}
	if name == "" {
		if slot >= 0 && slot < len(people) {
			name = people[slot].name
		} else {
			name = resolvePeerName(clean)
		}
	}
	if name == "Người dùng Zalo" {
		name = "Thành viên " + clean.String()
	}
	if role == "" {
		role = "member"
	}
	if state == "" {
		state = "connected"
	}
	a.participants = append(a.participants, callParticipant{
		ID:     clean,
		Name:   name,
		Slot:   slot,
		Role:   role,
		State:  state,
		CamOff: !a.video,
	})
	return &a.participants[len(a.participants)-1]
}

func (a *callState) setParticipantStateLocked(id model.ID, state string) {
	if p := a.findParticipantLocked(id); p != nil {
		p.State = state
		if state == "left" || state == "kicked" || state == "rejected" || state == "busy" {
			p.SharingScreen = false
			p.Speaking = false
		}
	}
}

func (a *callState) allRemoteFinishedLocked() bool {
	hasRemote := false
	for _, p := range a.participants {
		if p.IsSelf {
			continue
		}
		hasRemote = true
		if p.State == "connected" || p.State == "ringing" {
			return false
		}
	}
	return hasRemote
}

func (a *callState) activeParticipants() []callParticipant {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]callParticipant, 0, len(a.participants))
	for _, p := range a.participants {
		if p.State == "left" || p.State == "kicked" {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (a *callState) canHostControl() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.isGroup && a.phase != callEnded && (a.isHost || (a.hostID != "" && a.hostID == a.selfID))
}

func (a *callState) muteParticipant(uid model.ID) error {
	if a == nil {
		return ErrCallInvalidState
	}
	if !a.canHostControl() {
		return fmt.Errorf("%w: chỉ người tổ chức mới có quyền tắt mic thành viên", ErrCallPermissionDenied)
	}
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(string(uid)), "u"))
	if clean == "" {
		return ErrCallInvalidTarget
	}
	a.mu.Lock()
	p := a.findParticipantLocked(clean)
	if p == nil || p.State == "left" || p.State == "kicked" {
		a.mu.Unlock()
		return ErrCallInvalidTarget
	}
	tr, cid, host, sample := a.transport, a.callID, a.hostID, a.sample
	a.mu.Unlock()

	if !sample && tr != nil {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := tr.GroupCallBroadcast(ctx, map[string]any{
			"callId":     cid,
			"hostCall":   host.String(),
			"userId":     clean.String(),
			"targetId":   clean.String(),
			"hostCmd":    "mute_audio",
			"callstate":  3,
			"audiostate": 0,
			"videostate": 1,
			"params":     `{"cmd":"mute_audio"}`,
		}); err != nil {
			return err
		}
		_, _ = tr.GroupCallNotify(ctx, map[string]any{
			"callId":   cid,
			"hostCall": host.String(),
			"callType": groupCallTypeWire(a.video),
			"status":   1,
			"data":     fmt.Sprintf(`{"cmd":"mute_audio","targetId":"%s"}`, clean.String()),
		})
	}

	a.mu.Lock()
	if p := a.findParticipantLocked(clean); p != nil {
		p.MicMuted = true
	}
	a.mu.Unlock()
	a.update()
	return nil
}

func (a *callState) kickParticipant(uid model.ID) error {
	if a == nil {
		return ErrCallInvalidState
	}
	if !a.canHostControl() {
		return fmt.Errorf("%w: chỉ người tổ chức mới có quyền mời thành viên rời cuộc gọi", ErrCallPermissionDenied)
	}
	clean := model.ID(strings.TrimPrefix(strings.TrimSpace(string(uid)), "u"))
	if clean == "" || clean == a.selfID {
		return ErrCallInvalidTarget
	}
	a.mu.Lock()
	p := a.findParticipantLocked(clean)
	if p == nil || p.State == "left" || p.State == "kicked" {
		a.mu.Unlock()
		return ErrCallInvalidTarget
	}
	tr, cid, host, sample := a.transport, a.callID, a.hostID, a.sample
	a.mu.Unlock()

	if !sample && tr != nil {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := tr.GroupCallBroadcast(ctx, map[string]any{
			"callId":     cid,
			"hostCall":   host.String(),
			"userId":     clean.String(),
			"targetId":   clean.String(),
			"hostCmd":    "kick",
			"callstate":  0,
			"audiostate": 0,
			"videostate": 0,
			"params":     `{"cmd":"kick"}`,
		}); err != nil {
			return err
		}
		_, _ = tr.GroupCallNotify(ctx, map[string]any{
			"callId":   cid,
			"hostCall": host.String(),
			"callType": groupCallTypeWire(a.video),
			"status":   1,
			"data":     fmt.Sprintf(`{"cmd":"kick","targetId":"%s"}`, clean.String()),
		})
	}

	a.mu.Lock()
	a.setParticipantStateLocked(clean, "kicked")
	a.mu.Unlock()
	a.update()
	return nil
}

func (a *callState) endGroupCallForAll() error {
	if a == nil {
		return ErrCallInvalidState
	}
	if !a.canHostControl() {
		return fmt.Errorf("%w: chỉ người tổ chức mới có quyền kết thúc cuộc gọi cho tất cả", ErrCallPermissionDenied)
	}
	a.mu.Lock()
	tr, cid, host, sample, video := a.transport, a.callID, a.hostID, a.sample, a.video
	var partnerIDs []string
	for _, p := range a.participants {
		if !p.IsSelf && p.State != "left" && p.State != "kicked" {
			partnerIDs = append(partnerIDs, p.ID.String())
		}
	}
	dur := 0
	if !a.since.IsZero() {
		dur = int(time.Since(a.since).Seconds())
	}
	joinTime := a.started.UnixMilli()
	a.mu.Unlock()

	if !sample && tr != nil {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		pJSON, _ := json.Marshal(partnerIDs)
		_, _ = tr.GroupCallBroadcast(ctx, map[string]any{
			"callId":     cid,
			"hostCall":   host.String(),
			"userId":     host.String(),
			"hostCmd":    "end_all",
			"endAll":     1,
			"callstate":  0,
			"audiostate": 0,
			"videostate": 0,
			"params":     `{"cmd":"end_all"}`,
		})
		_, _ = tr.GroupCallEnd(ctx, map[string]any{
			"calleeId": host.String(),
			"callId":   cid,
			"callType": groupCallTypeWire(video),
			"hostCall": host.String(),
			"status":   2,
			"data":     `{"endAll":1}`,
			"partners": string(pJSON),
		})
		_, _ = tr.GroupCallFinish(ctx, map[string]any{
			"callId":   cid,
			"callType": groupCallTypeWire(video),
			"data":     "",
			"duration": dur,
			"hostCall": host.String(),
			"partners": string(pJSON),
			"status":   0,
			"joinTime": joinTime,
		})
	}
	a.terminate(callEndHostEnded, "Người tổ chức đã kết thúc cuộc gọi")
	return nil
}

func (a *callState) inviteParticipants(ids []model.ID, names map[model.ID]string) error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	if !a.isGroup || a.phase == callEnded {
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	activeCount := 0
	for _, p := range a.participants {
		if p.State != "left" && p.State != "kicked" {
			activeCount++
		}
	}
	var toAdd []model.ID
	seen := map[model.ID]bool{}
	for _, raw := range ids {
		clean := model.ID(strings.TrimPrefix(strings.TrimSpace(string(raw)), "u"))
		if clean == "" || clean == a.selfID || seen[clean] {
			continue
		}
		if !a.sample && !validID(clean) {
			a.mu.Unlock()
			return ErrCallInvalidTarget
		}
		if existing := a.findParticipantLocked(clean); existing != nil && existing.State != "left" && existing.State != "kicked" {
			continue
		}
		seen[clean] = true
		toAdd = append(toAdd, clean)
	}
	if len(toAdd) == 0 {
		a.mu.Unlock()
		return ErrCallInvalidTarget
	}
	limit := a.maxParticipants
	if limit < 10 {
		limit = defaultMaxGroupCallUsers
	}
	if activeCount+len(toAdd) > limit {
		a.mu.Unlock()
		return fmt.Errorf("%w: tối đa %d người tham gia", ErrCallParticipantLimit, limit)
	}
	tr, cid, host, sessID, sample, video := a.transport, a.callID, a.hostID, a.sessionID, a.sample, a.video
	a.mu.Unlock()

	if !sample && tr != nil {
		strIDs := make([]string, len(toAdd))
		for i, id := range toAdd {
			strIDs[i] = id.String()
		}
		pJSON, _ := json.Marshal(strIDs)
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := tr.GroupCallInvite(ctx, map[string]any{
			"calleeId": a.selfID.String(),
			"callId":   cid,
			"callType": groupCallTypeWire(video),
			"hostCall": host.String(),
			"data":     "",
			"session":  sessID,
			"partners": string(pJSON),
		}); err != nil {
			return err
		}
	}

	a.mu.Lock()
	for _, id := range toAdd {
		pname := ""
		if names != nil {
			pname = names[id]
		}
		state := "ringing"
		if sample {
			state = "connected"
		}
		a.upsertParticipantLocked(id, pname, "member", state)
	}
	a.mu.Unlock()
	a.update()
	return nil
}

func (a *callState) toggleHold() error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	next := !a.localHold
	a.mu.Unlock()
	return a.setHold(next)
}

// Local and remote holds can overlap. Save preferences once, stop all
// producers, and only restore them after BOTH parties release the hold.
func (a *callState) pauseMediaForHoldLocked() {
	a.cameraOffVersion++
	a.releasePTTLocked()
	a.preHoldMuted = a.bridge.muted.Load()
	a.preHoldPaused = a.bridge.paused.Load() || a.screenSharing || a.screenChange != nil && a.screenChange.enable
	a.bridge.connected.Store(false)
	a.bridge.muted.Store(true)
	if a.video {
		a.bridge.setCameraPaused(true)
	}
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.MicMuted, p.CamOff = true, true
	}
}

func (a *callState) resumeMediaAfterHoldLocked() {
	a.bridge.muted.Store(a.preHoldMuted)
	if a.video {
		a.bridge.setCameraPaused(a.preHoldPaused)
	}
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.MicMuted = a.bridge.muted.Load()
		p.CamOff = !a.video || a.bridge.paused.Load()
	}
	a.bridge.connected.Store(true)
}

func (a *callState) setHold(hold bool) error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	if a.phase != callConnected && a.phase != callHeld {
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	if a.localHold == hold {
		a.mu.Unlock()
		return nil
	}
	releasedPTT := hold && a.releasePTTLocked()
	tr, peer, isGroup, cid, host, sample := a.transport, a.peerID, a.isGroup, a.callID, a.hostID, a.sample
	held := hold || a.remoteHold
	resumeAudio := !held && !a.preHoldMuted
	resumeVideo := !held && a.video && !a.preHoldPaused
	a.mu.Unlock()
	if releasedPTT {
		// Restore mute before the hold request, which can block or fail.
		a.sendLocalMediaState()
		a.update()
	}

	if !sample && tr != nil {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		var err error
		if isGroup {
			cs := 3
			if held {
				cs = 4
			}
			_, err = tr.GroupCallBroadcast(ctx, map[string]any{
				"callId":     cid,
				"hostCall":   host.String(),
				"userId":     a.selfID.String(),
				"callstate":  cs,
				"audiostate": boolInt(resumeAudio),
				"videostate": boolInt(resumeVideo),
				"params":     "",
			})
		} else if hold {
			_, err = tr.HoldReq(ctx, map[string]any{"toId": peer.String()})
		} else {
			_, err = tr.UnholdReq(ctx, map[string]any{"toId": peer.String()})
		}
		if err != nil {
			a.mu.Lock()
			a.warning = "Không thể thay đổi trạng thái giữ cuộc gọi"
			a.mu.Unlock()
			a.update()
			return err
		}
	}

	a.mu.Lock()
	if a.phase == callEnded || a.released.Load() {
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	if a.localHold == hold {
		a.mu.Unlock()
		return nil
	}
	a.localHold = hold
	if hold {
		if !a.remoteHold {
			a.pauseMediaForHoldLocked()
		}
		a.phase = callHeld
		a.status = "Đang giữ cuộc gọi"
	} else if a.remoteHold {
		a.phase = callHeld
		a.status = "Đối phương đang giữ cuộc gọi"
	} else {
		a.resumeMediaAfterHoldLocked()
		a.phase = callConnected
		if a.sample {
			a.status = "Cuộc gọi mẫu"
		} else {
			a.status = "Đã kết nối"
		}
	}
	a.mu.Unlock()
	if hold {
		a.stopSharingKeepCameraOff()
	}
	a.reconcileVideoGate()
	a.sendLocalMediaState()
	a.update()
	a.markDirty()
	return nil
}

func (a *callState) upgradeToVideo() error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	if a.phase != callConnected || a.screenSharing || a.screenChange != nil || a.released.Load() {
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	if a.video {
		a.mu.Unlock()
		return nil
	}
	tr, peer, isGroup, cid, host, sample := a.transport, a.peerID, a.isGroup, a.callID, a.hostID, a.sample
	version := a.cameraOffVersion
	a.mu.Unlock()

	if !sample {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := callCameraCheckFn(ctx); err != nil {
			msg := classifyCallDeviceError(err, true)
			a.mu.Lock()
			a.warning = msg
			a.mu.Unlock()
			a.update()
			return err
		}
		a.mu.Lock()
		allowed := a.canEnableCameraLocked(version) && a.phase == callConnected
		a.mu.Unlock()
		if !allowed {
			return ErrCallInvalidState
		}
		if tr != nil {
			var err error
			if isGroup {
				_, err = tr.GroupCallBroadcast(ctx, map[string]any{
					"callId":     cid,
					"hostCall":   host.String(),
					"userId":     a.selfID.String(),
					"callstate":  3,
					"audiostate": boolInt(!a.bridge.muted.Load()),
					"videostate": 1,
					"params":     "",
				})
			} else {
				_, err = tr.RequestAudioToVideo(ctx, map[string]any{
					"calleeId": peer.String(),
					"callId":   cid,
					"status":   1,
				})
				if err == nil {
					a.mu.Lock()
					allowed = a.canEnableCameraLocked(version) && a.phase == callConnected
					a.mu.Unlock()
					if !allowed {
						a.sendLocalMediaState()
						return ErrCallInvalidState
					}
					_, _ = tr.GetInfo(ctx, map[string]any{
						"calleeId": peer.String(),
						"callId":   cid,
						"isOnCam":  1,
						"isOnMic":  boolInt(a.bridge.muted.Load()),
						"data":     "",
					})
				}
			}
			if err != nil {
				a.mu.Lock()
				a.warning = "Không thể chuyển sang cuộc gọi video"
				a.mu.Unlock()
				a.update()
				return err
			}
		}
	}

	a.mu.Lock()
	if !a.canEnableCameraLocked(version) || a.phase != callConnected {
		a.mu.Unlock()
		a.sendLocalMediaState()
		return ErrCallInvalidState
	}
	if a.bridge.surface == nil {
		a.bridge.surface = newVideoSurface()
	}
	if a.bridge.selfSurface == nil {
		a.bridge.selfSurface = newVideoSurface()
	}
	needLivePipeline := !sample && a.bridge != nil && a.bridge.preparedReal.Load()
	a.mu.Unlock()

	if needLivePipeline {
		if err := a.bridge.startVideoPipeline(); err != nil {
			msg := classifyCallDeviceError(err, true)
			a.mu.Lock()
			a.warning = msg
			a.mu.Unlock()
			a.update()
			return err
		}
	}

	a.mu.Lock()
	if !a.canEnableCameraLocked(version) || a.phase != callConnected {
		a.mu.Unlock()
		a.sendLocalMediaState()
		return ErrCallInvalidState
	}
	a.video = true
	a.pendingVideoUpgrade = false
	a.warning = ""
	a.bridge.setCameraPaused(false)
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.CamOff = false
	}
	a.mu.Unlock()
	a.reconcileVideoGate()
	if a.bridge != nil {
		a.bridge.requestRemoteKeyframe()
	}
	resizeCallSubWindowForCall(a)
	a.update()
	a.markDirty()
	return nil
}

func (a *callState) acceptVideoUpgrade() error {
	return a.upgradeToVideo()
}

func (a *callState) declineVideoUpgrade() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.pendingVideoUpgrade = false
	a.warning = ""
	tr, peer, cid, sample := a.transport, a.peerID, a.callID, a.sample
	a.mu.Unlock()
	if !sample && tr != nil && peer != "" {
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_, _ = tr.RequestAudioToVideo(ctx, map[string]any{
				"calleeId": peer.String(),
				"callId":   cid,
				"status":   0,
			})
		}()
	}
	a.update()
}

func (a *callState) toggleScreenShare() error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	next := !a.screenSharing
	a.mu.Unlock()
	return a.setScreenShare(next)
}

func (a *callState) sendLocalMediaState() {
	a.queueLocalMediaState()
}

func (a *callState) releaseResources() {
	if a == nil {
		return
	}
	a.cleanupOnce.Do(func() {
		a.mu.Lock()
		sess := a.session
		a.session = nil
		if a.screenChange != nil {
			a.screenChange.cancel()
			a.screenChange = nil
		}
		a.screenAudioReady = nil
		a.screenSharing = false
		a.localHold = false
		a.remoteHold = false
		a.pendingVideoUpgrade = false
		if a.phase != callEnded {
			a.phase = callEnded
		}
		a.mu.Unlock()

		a.cancelLocalMediaState()
		if a.bridge != nil {
			a.bridge.connected.Store(false)
			a.bridge.screenMu.Lock()
			a.bridge.preScreenCamPaused = true
			a.bridge.screenMu.Unlock()
			a.bridge.stopScreenCapture()
			a.bridge.setCameraPaused(true)
			a.bridge.close()
		}
		if sess != nil {
			_ = sess.Close()
		}
		a.released.Store(true)
	})
}

func (a *callState) sendTeardownSignal(reason callEndReason) {
	if a == nil || a.sample || a.transport == nil {
		return
	}
	a.mu.Lock()
	tr := a.transport
	peer := a.peerID
	cid := a.callID
	isGroup := a.isGroup
	host := a.hostID
	video := a.video
	connected := !a.since.IsZero()
	dur := 0
	if connected {
		dur = max(1, int(time.Since(a.since).Seconds()))
	}
	role := 1
	if a.incoming {
		role = 0
	}
	joinTime := a.started.UnixMilli()
	selfID := a.selfID
	a.mu.Unlock()

	if cid <= 0 {
		return
	}
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if isGroup {
			if connected {
				_, _ = tr.GroupCallEnd(ctx, map[string]any{
					"calleeId": selfID.String(),
					"callId":   cid,
					"callType": groupCallTypeWire(video),
					"hostCall": host.String(),
					"status":   3,
					"data":     "",
					"partners": "[]",
				})
				_, _ = tr.GroupCallFinish(ctx, map[string]any{
					"callId":   cid,
					"callType": groupCallTypeWire(video),
					"data":     "",
					"duration": dur,
					"hostCall": host.String(),
					"partners": "[]",
					"status":   0,
					"joinTime": joinTime,
				})
			} else {
				_, _ = tr.GroupCallCancel(ctx, map[string]any{
					"calleeId": selfID.String(),
					"callId":   cid,
					"callType": groupCallTypeWire(video),
					"hostCall": host.String(),
					"status":   0,
					"data":     "",
					"partners": "[]",
				})
			}
			return
		}
		if peer == "" {
			return
		}
		if connected {
			_, _ = tr.EndCall(ctx, peer, cid)
			logPayload := map[string]any{
				"call_id":    cid,
				"partner_id": peer.String(),
				"status":     3,
				"logdata":    "",
				"duration":   dur,
				"role":       role,
			}
			logCtx, logStop := context.WithTimeout(context.Background(), 45*time.Second)
			defer logStop()
			_ = sendLogEndCallWithRetry(logCtx, tr, logPayload)
		} else {
			typ := zalo.CallTypeVoice
			if video {
				typ = zalo.CallTypeVideo
			}
			_, _ = tr.CancelCall(ctx, peer, cid, typ)
		}
	}()
	_ = reason
}

func shouldRetryLogEndCall(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode == zalo.CodeRetryLater
	}
	return true
}

func sendLogEndCallWithRetry(ctx context.Context, tr callTransport, payload map[string]any) error {
	if tr == nil {
		return nil
	}
	var lastErr error
	for attempt := 0; attempt <= len(callLogEndRetryDelays); attempt++ {
		if attempt > 0 {
			delay := callLogEndRetryDelays[attempt-1]
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				if lastErr != nil {
					return lastErr
				}
				return ctx.Err()
			case <-timer.C:
			}
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err := tr.LogEndCall(attemptCtx, payload)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if !shouldRetryLogEndCall(err) {
			return err
		}
	}
	return lastErr
}

func (a *callState) terminate(reason callEndReason, msg string) {
	a.terminateWithOpts(reason, msg, reason != callEndDeviceError)
}

func (a *callState) terminateWithOpts(reason callEndReason, msg string, showAfterCall bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	alreadyEnded := a.phase == callEnded
	a.phase = callEnded
	a.endReason = reason
	a.pttActive = false
	a.activePopup = ""
	a.cameras.close()
	if msg != "" {
		a.status = msg
	} else {
		a.status = reason.label(a.incoming)
	}
	finalMsg := a.status
	sample := a.sample
	isGroup := a.isGroup
	video := a.video
	thread := a.thread
	peerID := a.peerID
	name := a.name
	peerAvatar := a.peerAvatarURL
	wasMin := a.minimized
	a.mu.Unlock()

	if !alreadyEnded {
		if sample {
			stopCallTone()
		} else {
			switch reason {
			case callEndBusy, callEndRejected:
				startCallTone(ToneBusy)
			default:
				startCallTone(ToneEndCall)
			}
		}
	}

	a.releaseResources()
	a.finishLog()
	a.mu.Lock()
	a.minimized = false
	scr := a.screen
	a.screen = nil
	a.mu.Unlock()
	resetFloatingCallDragState()

	wantAfter := showAfterCall && !isGroup && !wasMin && (callSubWin != nil || scr != nil)
	bridge := a.bridge
	runOnSDLThread(func() {
		if bridge != nil {
			if bridge.surface != nil {
				bridge.surface.destroy()
			}
			if bridge.selfSurface != nil {
				bridge.selfSurface.destroy()
			}
			if bridge.screenSurface != nil {
				bridge.screenSurface.destroy()
			}
		}
		if wantAfter {
			enterAfterCallState(thread, peerID, name, peerAvatar, video, finalMsg, scr)
			return
		}
		dismissAfterCall()
		if callSubWin != nil {
			closeCallSubWindow()
		}
		if sheet != nil && scr != nil && sheet == scr {
			dismissSheet()
		}
	})
	if activeCall == a {
		activeCall = nil
	}
	if !alreadyEnded && !wantAfter && finalMsg != "" {
		notice(finalMsg)
	}
	wakeUI()
}

func (a *callState) handleDisconnect(detail string) {
	if a == nil {
		return
	}
	if detail == "" {
		detail = "Mất kết nối cuộc gọi"
	}
	a.terminate(callEndDisconnected, detail)
}

func (a *callState) show() {
	if a == nil {
		return
	}
	if multiWindowEnabled() {
		if sub, ok := ensureCallSubWindow(a); ok {
			a.mu.Lock()
			prevScr := a.screen
			a.minimized = false
			a.screen = nil
			a.mu.Unlock()
			if sheet != nil && prevScr != nil && sheet == prevScr {
				dismissSheet()
			}
			if callSubSheet != nil {
				withRenderTarget(sub, func() {
					withCallSubSheet(func() {
						if sheet != nil {
							dismissSheet()
						}
					})
				})
			}
			resetFloatingCallDragState()
			a.update()
			sub.dirty = true
			wakeUI()
			return
		}
	}
	title := "Gọi thoại"
	if a.isGroup {
		title = "Cuộc gọi nhóm"
	} else if a.video {
		title = "Gọi video"
	}
	d := newSheet(title, nil)
	a.mu.Lock()
	a.minimized = false
	a.screen = d
	a.mu.Unlock()
	d.release = func() {
		if activeCall == a {
			a.mu.Lock()
			a.minimized = true
			a.mu.Unlock()
		}
	}
	resetFloatingCallDragState()
	a.update()
	wakeUI()
}

func (a *callState) minimize() {
	if a == nil {
		return
	}
	a.handlePTTUp()
	a.mu.Lock()
	a.minimized = true
	a.activePopup = ""
	a.cameras.close()
	scr := a.screen
	a.mu.Unlock()
	if callSubWin != nil && !callSubWin.closing {
		withRenderTarget(callSubWin, func() {
			withCallSubSheet(func() {
				if sheet != nil {
					dismissSheet()
				}
			})
		})
		callSubWin.hide()
	}
	if sheet != nil && scr != nil && sheet == scr {
		dismissSheet()
	}
	wakeUI()
}

func (a *callState) isMinimized() bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phase == callEnded {
		return false
	}
	if callSubWin != nil && !callSubWin.closing {
		return a.minimized || callSubWin.hidden || callSubWin.minimized
	}
	return a.minimized || (a.screen != nil && sheet != a.screen)
}

func (a *callState) update() bool {
	if a == nil {
		return false
	}
	label := a.indicator()
	changed := a.mini != label
	a.mini = label

	stale := false
	frameReady := false
	collectSurfaces := func() {
		if a.bridge == nil {
			return
		}
		if a.bridge.surface != nil && a.bridge.surface.collect() {
			frameReady = true
		}
		if a.bridge.selfSurface != nil {
			if a.bridge.paused.Load() {
				if a.bridge.selfSurface.texture != 0 || len(a.bridge.selfSurface.last.pixels) > 0 {
					a.bridge.selfSurface.destroy()
					frameReady = true
				} else {
					a.bridge.selfSurface.clearPending()
				}
			} else if a.bridge.selfSurface.collect() {
				frameReady = true
			}
		}
		if a.bridge.screenSurface != nil && a.bridge.screenSurface.collect() {
			frameReady = true
		}
	}
	if a.bridge != nil {
		mic := a.bridge.micLevel.Load()
		paused := a.bridge.paused.Load()
		muted := a.bridge.muted.Load()
		placeholder := a.bridge.selfCamPlaceholder.Load()
		stale = mic != a.micLast || paused != a.lastPaused || muted != a.lastMuted || placeholder != a.lastPlaceholder
		a.micLast = mic
		a.lastPaused = paused
		a.lastMuted = muted
		a.lastPlaceholder = placeholder
		if callSubWin != nil && !callSubWin.closing && !a.isMinimized() && !callSubWin.hidden && !callSubWin.minimized {
			withRenderTarget(callSubWin, collectSurfaces)
		} else {
			collectSurfaces()
		}
	}
	anyChanged := frameReady || stale || changed
	if anyChanged && callSubWin != nil && !callSubWin.closing && !a.isMinimized() {
		callSubWin.dirty = true
	}
	return anyChanged
}

func (a *callState) hangup() {
	if a == nil {
		return
	}
	a.mu.Lock()
	reason := callEndNormal
	if a.since.IsZero() && !a.incoming {
		reason = callEndCanceled
	}
	a.mu.Unlock()
	a.sendTeardownSignal(reason)
	a.terminateWithOpts(reason, "Cuộc gọi đã kết thúc", false)
}

// hangupFromUI ends the call when the user clicks the red End Call button in
// the active 1-1 call window, transitioning cleanly into Real Zalo PC's 50px
// After-Call bar (Close × + Call Back) while releasing all media resources.
func (a *callState) hangupFromUI() {
	if a == nil {
		return
	}
	a.mu.Lock()
	reason := callEndNormal
	isGroup := a.isGroup
	if a.since.IsZero() && !a.incoming {
		reason = callEndCanceled
	}
	a.mu.Unlock()
	a.sendTeardownSignal(reason)
	a.terminateWithOpts(reason, "Kết thúc", !isGroup)
}

// handlePTTDown temporarily unmutes the microphone while Spacebar is held.
func (a *callState) handlePTTDown(useKeyUp bool) bool {
	if a == nil || a.bridge == nil {
		return false
	}
	now := time.Now()
	a.mu.Lock()
	if a.phase != callConnected || a.localHold || a.remoteHold || a.released.Load() {
		a.mu.Unlock()
		return false
	}
	if a.pttActive {
		a.pttUseKeyUp = a.pttUseKeyUp || useKeyUp
		if !a.pttUseKeyUp {
			a.pttAutoReleaseAt = now.Add(450 * time.Millisecond)
		}
		a.mu.Unlock()
		return false
	}
	if !a.bridge.muted.Load() {
		a.mu.Unlock()
		return false
	}
	a.pttActive = true
	a.pttUseKeyUp = useKeyUp
	if !useKeyUp {
		a.pttAutoReleaseAt = now.Add(450 * time.Millisecond)
	} else {
		a.pttAutoReleaseAt = time.Time{}
	}
	a.bridge.muted.Store(false)
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.MicMuted = false
	}
	a.mu.Unlock()
	a.sendLocalMediaState()
	a.update()
	return true
}

// handlePTTUp restores microphone mute when Spacebar Push-to-Talk is released.
func (a *callState) handlePTTUp() bool {
	if a == nil || a.bridge == nil {
		return false
	}
	a.mu.Lock()
	released := a.releasePTTLocked()
	a.mu.Unlock()
	if !released {
		return false
	}
	a.sendLocalMediaState()
	a.update()
	return true
}

// releasePTTLocked restores the user's mute state before hold takes a snapshot.
func (a *callState) releasePTTLocked() bool {
	if !a.pttActive {
		return false
	}
	a.pttActive = false
	a.pttUseKeyUp = false
	a.pttAutoReleaseAt = time.Time{}
	a.bridge.muted.Store(true)
	if p := a.findParticipantLocked(a.selfID); p != nil {
		p.MicMuted = true
	}
	return true
}

func (a *callState) tickPTT(now time.Time) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	expired := a.pttActive && !a.pttUseKeyUp && !a.pttAutoReleaseAt.IsZero() && now.After(a.pttAutoReleaseAt)
	a.mu.Unlock()
	if expired {
		return a.handlePTTUp()
	}
	return false
}

func tickCall() bool {
	if incomingCallSubWin != nil && !incomingCallSubWin.closing {
		if activeIncomingCallOffer() == nil {
			closeIncomingCallSubWindow()
		} else if !incomingCallSubWin.hidden && !incomingCallSubWin.minimized {
			incomingCallSubWin.dirty = true
		}
	}
	if callSubWin != nil && !callSubWin.closing && callSubSheet != nil {
		sheetChanged := false
		withRenderTarget(callSubWin, func() {
			withCallSubSheet(func() {
				if sheet != nil && sheet.poll() {
					sheetChanged = true
				}
			})
		})
		if sheetChanged {
			callSubWin.dirty = true
		}
	}
	changed := tickCallInner()
	if !changed {
		return false
	}
	if activeCall != nil && callSubWin != nil && !callSubWin.closing && !activeCall.isMinimized() {
		callSubWin.dirty = true
		return false
	}
	return true
}

func tickCallInner() bool {
	if tickAfterCall(time.Now()) {
		return true
	}
	a := activeCall
	if a == nil {
		return false
	}
	if a.cameras.poll() {
		return true
	}
	if a.pollScreenChange() {
		return true
	}
	if a.checkScreenSource(time.Now()) {
		return true
	}
	if a.tickPTT(time.Now()) {
		return true
	}
	// Monitor live network disconnect while in a non-sample call.
	if !a.sample && live {
		if connectionDown.Load() {
			enteredReconn := false
			a.mu.Lock()
			if a.phase == callConnected || a.phase == callDialing || a.phase == callRinging {
				a.phase = callReconnecting
				a.status = "Đang kết nối lại…"
				a.signalQuality = 1
				if a.reconnectSince.IsZero() {
					a.reconnectSince = time.Now()
				}
				enteredReconn = true
			}
			timedOut := !a.reconnectSince.IsZero() && time.Since(a.reconnectSince) > callReconnectTimeout
			a.mu.Unlock()
			if enteredReconn {
				startCallTone(ToneDisconnect)
			}
			if timedOut {
				a.handleDisconnect("Mất kết nối cuộc gọi")
				return true
			}
		} else {
			a.mu.Lock()
			recoveredGroup := false
			recoveredPhase := callIdle
			if a.phase == callReconnecting {
				a.reconnectSince = time.Time{}
				a.signalQuality = 3
				if !a.since.IsZero() {
					a.phase = callConnected
					a.status = "Đã kết nối"
					recoveredGroup = a.isGroup
					recoveredPhase = callConnected
				} else {
					a.phase = callDialing
					a.status = "Đang kết nối…"
					recoveredPhase = callDialing
				}
			}
			a.mu.Unlock()
			if recoveredPhase == callConnected {
				stopCallTone()
			} else if recoveredPhase == callDialing {
				startCallTone(ToneConnecting)
			}
			if recoveredGroup {
				go func(cs *callState) { _ = cs.refreshGroupCallInfo() }(a)
			}
		}
	}

	if a.sampleSessionStats(time.Now()) {
		a.update()
		return true
	}

	// Drain structured events from worker goroutine.
	for range 8 {
		select {
		case ev, ok := <-a.eventCh:
			if !ok {
				a.mu.Lock()
				reason := a.endReason
				msg := a.status
				a.mu.Unlock()
				a.terminate(reason, msg)
				return true
			}
			a.mu.Lock()
			prevPhase := a.phase
			if a.mediaHeldLocked() && !ev.ended && ev.phase != callEnded && ev.phase != callIdle {
				// The worker can report an older answer after a hold signal.
				ev.phase, ev.status = callIdle, ""
			}
			if ev.callID > 0 {
				a.callID = ev.callID
			}
			if ev.warning != "" {
				a.warning = ev.warning
			}
			if ev.status != "" {
				a.status = ev.status
			}
			if ev.phase != callIdle {
				a.phase = ev.phase
			}
			if ev.phase == callConnected && a.since.IsZero() {
				a.since = time.Now()
			}
			if ev.ended {
				a.endReason = ev.endReason
			}
			incoming := a.incoming
			sample := a.sample
			a.mu.Unlock()
			if ev.ended {
				a.terminate(ev.endReason, ev.status)
				return true
			}
			if !sample && ev.phase != callIdle && ev.phase != prevPhase {
				switch ev.phase {
				case callDialing:
					if !incoming {
						startCallTone(ToneConnecting)
					}
				case callRinging:
					if !incoming {
						startCallTone(ToneRingback)
					}
				case callConnected:
					stopCallTone()
					if a.bridge != nil {
						a.mu.Lock()
						vidCall := a.video
						a.mu.Unlock()
						if vidCall {
							a.reconcileVideoGate()
						}
						a.sendLocalMediaState()
					}
				case callReconnecting:
					startCallTone(ToneDisconnect)
				}
			}
			a.update()
			return true
		default:
			goto checkLegacyEvents
		}
	}

checkLegacyEvents:
	select {
	case msg, ok := <-a.events:
		if !ok {
			a.mu.Lock()
			reason := a.endReason
			status := a.status
			a.mu.Unlock()
			a.terminate(reason, status)
			return true
		}
		a.mu.Lock()
		connectedNow := false
		if !a.mediaHeldLocked() {
			a.status = msg
		}
		if msg == "Đã kết nối" && !a.mediaHeldLocked() {
			a.phase = callConnected
			connectedNow = true
			if a.since.IsZero() {
				a.since = time.Now()
			}
		}
		a.mu.Unlock()
		if connectedNow {
			stopCallTone()
		}
		a.update()
		return true
	default:
		return a.update()
	}
}

func (a *callState) refreshGroupCallInfo() error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	if !a.isGroup || a.phase == callEnded {
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	tr, cid, host, video, sample := a.transport, a.callID, a.hostID, a.video, a.sample
	a.mu.Unlock()
	if sample || tr == nil {
		return nil
	}
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	raw, err := tr.GroupCallInfo(ctx, map[string]any{
		"callId":   cid,
		"hostCall": host.String(),
		"callType": groupCallTypeWire(video),
	})
	if err != nil {
		return err
	}
	a.applyGroupStatePayload(parseSignalDataMap(raw))
	a.update()
	return nil
}

func (a *callState) sampleSessionStats(now time.Time) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	sess := a.session
	phase := a.phase
	prev := a.lastStats
	prevAt := a.lastStatsAt
	prevQ := a.signalQuality
	a.mu.Unlock()

	if sess == nil || (phase != callConnected && phase != callReconnecting) {
		return false
	}
	if !prevAt.IsZero() && now.Sub(prevAt) < 2*time.Second {
		return false
	}
	cur := sess.Stats()
	q := prevQ
	warn := ""
	if !prevAt.IsZero() {
		txDelta := cur.AudioTxPackets - prev.AudioTxPackets
		rxDelta := cur.AudioRxPackets - prev.AudioRxPackets
		rtcpDelta := cur.RTCPRxPackets - prev.RTCPRxPackets
		switch {
		case txDelta >= 25 && rxDelta == 0 && rtcpDelta == 0:
			q = 1
			warn = "Kết nối không ổn định"
		case txDelta >= 25 && rxDelta*3 < txDelta:
			q = 2
		case rxDelta > 0 || rtcpDelta > 0:
			q = 3
		}
	}
	a.mu.Lock()
	a.lastStats = cur
	a.lastStatsAt = now
	changed := a.signalQuality != q
	a.signalQuality = q
	if warn != "" && a.warning == "" {
		a.warning = warn
		changed = true
	} else if warn == "" && a.warning == "Kết nối không ổn định" {
		a.warning = ""
		changed = true
	}
	a.mu.Unlock()
	return changed
}

func (a *callState) sessionStats() zalo.MediaCallStats {
	if a == nil {
		return zalo.MediaCallStats{}
	}
	a.mu.Lock()
	sess := a.session
	a.mu.Unlock()
	if sess == nil {
		return zalo.MediaCallStats{}
	}
	return sess.Stats()
}
