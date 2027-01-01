package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func TestCallsP6CDarkFloatingIncomingPopupOverAllOverlaysWireRejectAndRingtone(t *testing.T) {
	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)
	resetCallRejectTracker()
	stopIncomingRingtone()
	t.Cleanup(func() {
		stopIncomingRingtone()
		resetCallRejectTracker()
		gallery = -1
		expandedPhoto = ""
		closeMenu()
		modalTitle, modalText, modalAction = "", "", nil
		dismissSheet()
	})

	// Idle state: floatingCallAnimating MUST be false (0% idle CPU invariant).
	if floatingCallAnimating() {
		t.Fatal("floatingCallAnimating must be false when no call/ringtone/test is active")
	}

	// Open ALL blocking overlays simultaneously: PTV, deskSheet, context menu, confirm modal.
	existingSheet := newSheet("Underlying Sheet", nil)
	gallery = 0
	expandedPhoto = "photo-1"
	menuItems = []menuEntry{{label: "Menu Item"}}
	modalTitle = "Confirm Dialog"

	// Inject incoming 1-1 video call -> must surface IMMEDIATELY ABOVE ALL overlays without overwriting sheet!
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":61001,"uidN":"20001","callType":1}`),
	}
	if !n.tickCalls() {
		t.Fatal("expected tickCalls to surface incoming offer immediately over overlays")
	}
	if activeCall != nil {
		t.Fatal("incoming call must NEVER auto-answer")
	}
	if n.offer == nil || !n.offer.presented || activeIncomingCallOffer() == nil {
		t.Fatalf("expected floating incoming call popup active over overlays, offer=%+v", n.offer)
	}
	if sheet != existingSheet {
		t.Fatal("floating dark incoming call popup must NOT clobber or replace existing deskSheet")
	}
	if !incomingRingtoneActive() {
		t.Fatal("expected incoming ringtone loop active while offer is ringing")
	}
	if !floatingCallAnimating() {
		t.Fatal("floatingCallAnimating must be true while incoming call popup / ringtone is active")
	}

	// Esc via floatingCallEsc() MUST send real wire reject (CancelCall) and stop ringtone!
	if !floatingCallEsc() {
		t.Fatal("floatingCallEsc() must handle active incoming call popup")
	}
	if n.offer != nil || activeIncomingCallOffer() != nil {
		t.Fatal("incoming call offer must be cleared after Esc decline")
	}
	if incomingRingtoneActive() {
		t.Fatal("ringtone must stop immediately on Esc decline")
	}
	waitCallCond(t, "wire CancelCall after Esc", func() bool { return tr.count("CancelCall") == 1 })
	if callRejectSnackbarActive() {
		t.Fatal("repeated-reject snackbar should not trigger on first rejection")
	}

	// Second incoming call -> decline via red Phone-Down Decline button -> triggers repeated-reject snackbar!
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":61002,"uidN":"20002","callType":0}`),
	}
	if !n.tickCalls() || activeIncomingCallOffer() == nil {
		t.Fatal("expected second incoming offer presented")
	}
	g2 := incomingPopupGeometry(n.offer)
	if g2.hasVideoAccept {
		t.Fatal("voice-only offer must not show Accept Video button")
	}
	if !floatingCallClick(g2.declineCX, g2.declineCY) {
		t.Fatal("decline button click should be consumed")
	}
	waitCallCond(t, "second wire CancelCall", func() bool { return tr.count("CancelCall") == 2 })
	if !callRejectSnackbarActive() {
		t.Fatal("expected repeated-reject snackbar after 2 declines")
	}

	// Clicking "Cài đặt" on snackbar dismisses snackbar and opens Settings Tab Call.
	sg := rejectSnackbarGeometry()
	if !floatingCallClick(int(sg.settingsBtn.X+sg.settingsBtn.W/2), int(sg.settingsBtn.Y+sg.settingsBtn.H/2)) {
		t.Fatal("clicking Settings button on snackbar must be handled")
	}
	if callRejectSnackbarActive() {
		t.Fatal("snackbar should dismiss on click")
	}
	if !settingsModalOpen() || settingsUI.tab != settingsTabCall {
		t.Fatalf("expected Settings modal opened to Call tab, open=%v tab=%d", settingsModalOpen(), settingsUI.tab)
	}
	closeSettingsModal()

	// Third incoming VIDEO call -> user clicks "Trả lời không mở camera" bar (full video call with StartCameraPaused=true!).
	tr.acceptSession = newMockCallSession(61003)
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":61003,"uidN":"20001","callType":1}`),
	}
	if !n.tickCalls() || activeIncomingCallOffer() == nil {
		t.Fatal("expected third incoming video offer")
	}
	g3 := incomingPopupGeometry(n.offer)
	if !g3.hasVideoAccept || int(g3.acceptNoCamBtn.W) != 300 || int(g3.acceptNoCamBtn.H) != 40 {
		t.Fatalf("incoming video offer must expose 300x40 cam-off accept bar: %+v", g3)
	}
	if !floatingCallClick(g3.audioCX, g3.audioCY) {
		t.Fatal("Accept without camera click failed")
	}
	if incomingRingtoneActive() {
		t.Fatal("ringtone must stop on Accept without camera")
	}
	if activeCall == nil || !activeCall.incoming || !activeCall.video || !activeCall.bridge.paused.Load() {
		t.Fatalf("Trả lời không mở camera must stay in video call with camera paused: activeCall=%+v", activeCall)
	}
	activeCall.hangup()

	// Back to idle -> 0% idle CPU.
	if floatingCallAnimating() {
		t.Fatal("floatingCallAnimating must return false after hangup & snackbar dismissal")
	}
}

func TestCallsP6CDraggableFloatingMinimizedMiniBarAndVideoPiP(t *testing.T) {
	testSampleSocial(t)
	previous := floatingCallUI
	t.Cleanup(func() { floatingCallUI = previous })
	floatingCallUI.miniCustomPos = false
	W, H = 1000, 720
	resetFloatingCallDragState()
	t.Cleanup(func() {
		if activeCall != nil {
			activeCall.hangup()
		}
		resetFloatingCallDragState()
		dismissSheet()
	})

	// 1. Audio call -> minimize -> Real Zalo PC 300x200 ZCallMiniMainWindow top-right Mini-PiP!
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "u1", IsVideo: false}, nil)
	if activeCall == nil || activeCall.isMinimized() {
		t.Fatal("new call should start expanded")
	}
	activeCall.minimize()
	if !activeCall.isMinimized() || sheet != nil {
		t.Fatalf("call must be minimized with sheet==nil: min=%v sheet=%v", activeCall.isMinimized(), sheet)
	}
	g := minimizedCallBarGeometry(activeCall)
	if g.isVideoPiP || int(g.card.W) != 300 || int(g.card.H) != 200 || int(g.card.X) != W-340 || int(g.card.Y) != 64 {
		t.Fatalf("unexpected 300x200 Mini-PiP geometry: %+v", g)
	}

	// Hover tracking returns true only on target change.
	if !floatingCallMotion(int(g.muteBtn.X+10), int(g.muteBtn.Y+10), false) {
		t.Fatal("expected hover dirty=true when entering mute button")
	}
	if floatingCallMotion(int(g.muteBtn.X+12), int(g.muteBtn.Y+12), false) {
		t.Fatal("expected hover dirty=false when staying on same mute button")
	}

	// Quick Mute on voice Mini-PiP.
	if !floatingCallClick(int(g.muteBtn.X+15), int(g.muteBtn.Y+15)) {
		t.Fatal("Mini-PiP mute click not handled")
	}
	if !activeCall.bridge.muted.Load() {
		t.Fatal("Mini-PiP mute button did not mute mic")
	}

	// Drag Mini-PiP within bounds + clamp check against out-of-window coordinates!
	bodyX, bodyY := int(g.card.X+24), int(g.card.Y+24)
	if !floatingCallClick(bodyX, bodyY) {
		t.Fatal("Mini-PiP body press should start drag")
	}
	if !floatingCallMotion(bodyX-150, bodyY+120, true) {
		t.Fatal("expected Mini-PiP drag motion to report dirty")
	}
	// Try dragging way out of bounds -> must clamp cleanly inside [8..W-w-8] x [titleH+8..H-h-8].
	floatingCallMotion(-900, 9999, true)
	if !floatingCallMouseUp() {
		t.Fatal("expected floatingCallMouseUp to finish drag")
	}
	if !activeCall.isMinimized() {
		t.Fatal("finishing a real drag (>5px) must keep Mini-PiP minimized, not restore")
	}
	clamped := minimizedCallBarGeometry(activeCall)
	if int(clamped.card.X) < 8 || int(clamped.card.Y+clamped.card.H) > H-8 {
		t.Fatalf("Mini-PiP was not clamped inside window bounds: %+v (W=%d H=%d)", clamped.card, W, H)
	}

	// Quick click on Mini-PiP body without dragging -> restores full call window!
	cx, cy := int(clamped.card.X+20), int(clamped.card.Y+20)
	floatingCallClick(cx, cy)
	floatingCallMouseUp()
	if activeCall.isMinimized() || sheet != activeCall.screen {
		t.Fatal("clicking Mini-PiP body without drag should restore call window")
	}

	// Minimize again and test Expand/Restore button explicitly.
	activeCall.minimize()
	g2 := minimizedCallBarGeometry(activeCall)
	if !floatingCallClick(int(g2.restoreBtn.X+20), int(g2.restoreBtn.Y+20)) {
		t.Fatal("Mini-PiP expand click not handled")
	}
	if activeCall.isMinimized() || sheet != activeCall.screen {
		t.Fatal("Mini-PiP Expand button did not restore call window")
	}

	// Upgrade to video -> minimize -> verify 300x200 Video Mini-PiP + 40x40 Share + red Hangup button!
	if err := activeCall.upgradeToVideo(); err != nil {
		t.Fatalf("sample upgradeToVideo failed: %v", err)
	}
	activeCall.minimize()
	vg := minimizedCallBarGeometry(activeCall)
	if !vg.isVideoPiP || int(vg.card.W) != 300 || int(vg.card.H) != 200 || int(vg.shareBtn.W) != 40 || int(vg.hangupBtn.W) != 40 {
		t.Fatalf("unexpected video Mini-PiP geometry: %+v", vg)
	}
	if !floatingCallClick(int(vg.hangupBtn.X+20), int(vg.hangupBtn.Y+20)) {
		t.Fatal("Mini-PiP hangup click not handled")
	}
	if activeCall != nil {
		t.Fatal("Mini-PiP red Hangup button did not end active call")
	}
}

func TestCallsP6CKeyUpgradeVoiceToVideoAndMinimizedGuard(t *testing.T) {
	testSampleSocial(t)
	t.Cleanup(func() {
		if activeCall != nil {
			activeCall.hangup()
		}
		dismissSheet()
	})

	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "u1", IsVideo: false}, nil)
	if activeCall == nil || activeCall.video {
		t.Fatal("expected active voice call")
	}
	// 'v' in an active voice call upgrades voice -> video!
	if !floatingCallKey('v') {
		t.Fatal("floatingCallKey('v') should be handled during active call window")
	}
	if !activeCall.video {
		t.Fatal("pressing 'v' in active voice call must upgrade to video")
	}
	// 'V' (uppercase) now pauses camera.
	if !floatingCallKey('V') || !activeCall.bridge.paused.Load() {
		t.Fatal("pressing 'V' in video call must pause camera")
	}
	// 'M' and 'S' toggle mic & speaker.
	if !floatingCallKey('M') || !activeCall.bridge.muted.Load() {
		t.Fatal("pressing 'M' must toggle mic mute")
	}
	if !floatingCallKey('S') || !activeCall.bridge.audio.muted.Load() {
		t.Fatal("pressing 'S' must toggle speaker mute")
	}

	// Once minimized, floatingCallKey MUST return false so typing in chat composer is never hijacked!
	activeCall.minimize()
	if floatingCallKey('v') || floatingCallKey('m') || floatingCallKey('s') {
		t.Fatal("floatingCallKey must NOT steal keys while call is minimized")
	}
	activeCall.hangup()
}

func TestCallsP6CIncomingGroupRealRTPMediaTransport(t *testing.T) {
	// Spin up a real local UDP loopback echo relay to prove real RTP TX/RX for incoming group calls!
	relay, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp loopback: %v", err)
	}
	defer relay.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, peer, err := relay.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = relay.WriteToUDP(buf[:n], peer)
		}
	}()
	relayAddr := relay.LocalAddr().String()

	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)

	opusTx := make(chan []byte, 4)
	var opusRxCount atomic.Int32
	callMediaPrepareFn = func(b *mediaBridge, cfg *zalo.MediaCallConfig) error {
		cfg.OpusInput = opusTx
		cfg.OnOpus = func(p []byte) {
			if len(p) > 0 {
				opusRxCount.Add(1)
			}
		}
		return nil
	}

	// Incoming group_request carrying real relay server endpoint.
	n.callSignals <- event.CallSignal{
		Action:  "group_request",
		GroupID: "g90001",
		Data:    json.RawMessage(`{"callId":64001,"uidN":"20001","hostCall":"20001","groupId":"90001","groupName":"Nhóm RTP","callType":1,"servers":[{"rtp":"` + relayAddr + `","rtcp":"` + relayAddr + `"}],"partners":["20001","20002"]}`),
	}
	if !n.tickCalls() || activeIncomingCallOffer() == nil {
		t.Fatal("expected incoming group offer presented")
	}
	gg := incomingPopupGeometry(n.offer)
	if !floatingCallClick(gg.videoCX, gg.videoCY) {
		t.Fatal("failed to accept incoming group video call")
	}
	waitCallCond(t, "incoming group RTP connected", func() bool {
		return activeCall != nil && activeCall.phase == callConnected && activeCall.session != nil
	})
	if activeCall.signalingOnly {
		t.Fatal("incoming group call with relay servers MUST establish real RTP (signalingOnly=false)")
	}

	// Push real Opus payloads and verify UDP RTP loopback round-trip!
	opusTx <- []byte{0x48, 0x0B, 0xE4, 0xFA, 0xC7, 0x05}
	opusTx <- []byte{0x48, 0x0B, 0xE4, 0xFA, 0xC7, 0x06}
	waitCallCond(t, "group RTP audio loopback", func() bool {
		st := activeCall.sessionStats()
		return st.AudioTxPackets >= 2 && st.AudioRxPackets >= 2 && opusRxCount.Load() >= 2
	})

	// Also verify refreshGroupCallInfo runs automatically on reconnect recovery!
	beforeInfo := tr.count("GroupCallInfo")
	connectionDown.Store(true)
	tickCall()
	connectionDown.Store(false)
	tickCall()
	waitCallCond(t, "auto refreshGroupCallInfo on reconnect", func() bool {
		return tr.count("GroupCallInfo") > beforeInfo
	})

	ref := activeCall
	activeCall.hangup()
	if activeCall != nil || !ref.released.Load() {
		t.Fatal("expected clean incoming group RTP call teardown")
	}
}

func TestCallsP6CLiveUpgradeVideoPipelineSelfCameraAndScreenShare(t *testing.T) {
	// 1. Verify setScreenShare on real-prepared call reports explicit error & NO fake green banner when capture unavailable!
	tr := newMockCallTransport("10001")
	sess := newMockCallSession(65001)
	tr.dialSession = sess
	_, _ = setupMockCallEnv(t, tr, nil)

	origSrcFn := callScreenCaptureSourceFn
	defer func() { callScreenCaptureSourceFn = origSrcFn }()
	callScreenCaptureSourceFn = func(context.Context, string) ([]string, error) {
		return nil, ErrScreenCaptureUnavailable
	}

	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	waitCallCond(t, "dialing", func() bool { return activeCall != nil && activeCall.callID == 65001 })
	sess.triggerAnswered()
	waitCallCond(t, "connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })
	activeCall.bridge.preparedReal.Store(true)
	activeCall.bridge.ffmpegExe = "ffmpeg"

	if err := activeCall.setScreenShare(true); !errors.Is(err, ErrScreenCaptureUnavailable) {
		t.Fatalf("expected ErrScreenCaptureUnavailable when capture unavailable, got %v", err)
	}
	if activeCall.screenSharing || !strings.Contains(activeCall.warning, "không khả dụng") {
		t.Fatalf("unavailable screen share must NOT fake green banner: sharing=%v warn=%q", activeCall.screenSharing, activeCall.warning)
	}
	if tr.count("RequestShareScreen") != 0 {
		t.Fatal("failed screen share capture must NOT send RequestShareScreen signal")
	}
	activeCall.hangup()

	// 2. Real FFmpeg lavfi pipeline test: voice-only bridge upgrades live -> selfSurface + remote surface + screenSurface!
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	br := &mediaBridge{
		ctx:           ctx,
		stop:          cancel,
		failed:        make(chan struct{}, 1),
		cameraChanged: make(chan struct{}, 1),
		ffmpegExe:     exe,
	}
	cfg := zalo.MediaCallConfig{IsVideo: false}
	br.ensureVideoChannels(&cfg)
	br.connected.Store(true)

	// Start live video pipeline on upgraded voice bridge using synthetic lavfi source (zero real webcam!).
	lavfi := []string{"-re", "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=24"}
	if err := br.startVideoPipelineWithSource(exe, lavfi); err != nil {
		br.close()
		t.Fatalf("startVideoPipelineWithSource failed: %v", err)
	}
	// Forward a handful of outgoing H.264 access units into cfg.OnH264 to verify live H.264 remote decode too!
	forwarded := 0
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && (br.selfSurface.frames.Load() == 0 || br.surface.frames.Load() == 0) {
		select {
		case pkt := <-cfg.H264Input:
			cfg.OnH264(pkt)
			forwarded++
		case <-time.After(20 * time.Millisecond):
		}
	}
	if forwarded == 0 || br.selfSurface.frames.Load() == 0 || br.surface.frames.Load() == 0 {
		br.close()
		t.Fatalf("expected live mirrored selfSurface & remote surface frames on upgrade: fwd=%d self=%d remote=%d",
			forwarded, br.selfSurface.frames.Load(), br.surface.frames.Load())
	}

	// Start real screen capture pipeline with synthetic lavfi source -> verify screenSurface frames & clean stop!
	if err := br.startScreenCaptureWithSource(exe, lavfi); err != nil {
		br.close()
		t.Fatalf("startScreenCaptureWithSource failed: %v", err)
	}
	scrDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(scrDeadline) && br.screenSurface.frames.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if br.screenSurface.frames.Load() == 0 {
		br.close()
		t.Fatal("expected screenSurface to receive decoded frames during screen share")
	}
	br.stopScreenCapture()
	br.close()
	if nProcs := activeMediaProcs.Load(); nProcs != 0 {
		t.Fatalf("leaked ffmpeg processes after video upgrade & screen share teardown: %d", nProcs)
	}
}

func TestCallsP6CLiveGroupInviteRosterHideMemberAndAudioDeviceHelpers(t *testing.T) {
	tr := newMockCallTransport("10001")
	sess := newMockCallSession(66001)
	tr.dialSession = sess
	_, _ = setupMockCallEnv(t, tr, nil)

	origFetch := callFetchGroupInfoFn
	t.Cleanup(func() {
		callFetchGroupInfoFn = origFetch
		stopMicTest()
		dismissSheet()
	})

	lockView := 0
	callFetchGroupInfoFn = func(_ context.Context, _ *zalo.Client, gid model.ID) (*model.GroupInfo, error) {
		raw := `{"currentMems":[{"id":"50001","dName":"Trưởng Nhóm A"},{"id":"50002","dName":"Phó Nhóm B"},{"id":"50003","dName":"Thành Viên C"},{"id":"50004","dName":"Đang Trong Cuộc Gọi"}]}`
		return &model.GroupInfo{
			GroupID:   gid,
			Name:      "Nhóm Sản Phẩm",
			CreatorID: "50001",
			AdminIDs:  []model.ID{"50002"},
			MemberIDs: []model.ID{"50001", "50002", "50003", "50004", "10001"},
			Setting:   model.GroupSetting{LockViewMember: lockView},
			Raw:       json.RawMessage(raw),
		}, nil
	}

	beginCallWithNames("Nhóm Sản Phẩm", zalo.MediaCallConfig{
		GroupID:  "g90001",
		IsVideo:  true,
		Invitees: []model.ID{"50004"},
	}, nil, map[model.ID]string{"50004": "Đang Trong Cuộc Gọi"})
	waitCallCond(t, "group connected", func() bool {
		sess.triggerAnswered()
		return activeCall != nil && activeCall.phase == callConnected
	})

	// 1. Open live invite picker with LockViewMember=0 -> must list ACTUAL group members (NOT 1-1 DM "My Phan" / "Giang Ngô"!)
	activeCall.showInviteParticipantSheet()
	waitCallCond(t, "invite roster hydrated", func() bool {
		if sheet != nil {
			sheet.poll()
		}
		return sheet != nil && len(sheet.rows) >= 4
	})
	var sawDM, sawMemberC, sawAlreadyInDisabled bool
	for _, r := range sheet.rows {
		if r.title == "My Phan" || r.title == "Giang Ngô" {
			sawDM = true
		}
		if r.title == "Thành Viên C" && !r.disabled {
			sawMemberC = true
		}
		if r.title == "Đang Trong Cuộc Gọi" && r.disabled && strings.Contains(r.detail, "Đã trong cuộc gọi") {
			sawAlreadyInDisabled = true
		}
	}
	if sawDM {
		t.Fatal("live group invite picker leaked 1-1 DM contacts instead of fetching group member roster!")
	}
	if !sawMemberC || !sawAlreadyInDisabled {
		t.Fatalf("invite roster missing expected members/disabled state: memberC=%v alreadyIn=%v rows=%+v", sawMemberC, sawAlreadyInDisabled, sheet.rows)
	}

	// 2. Enable LockViewMember=1 (hide_member) for non-admin self (10001) -> hides Thành Viên C & shows privacy notice!
	lockView = 1
	activeCall.showInviteParticipantSheet()
	waitCallCond(t, "hidden invite roster hydrated", func() bool {
		if sheet != nil {
			sheet.poll()
		}
		return sheet != nil && len(sheet.rows) >= 2 && strings.Contains(sheet.status, "ẩn danh sách")
	})
	for _, r := range sheet.rows {
		if r.title == "Thành Viên C" {
			t.Fatal("LockViewMember=1 leaked ordinary member to non-admin in group call invite picker!")
		}
	}

	// 3. In-call device sheet preserves Back link from Sound/Camera sub-sheets back to call!
	activeCall.showCallDevicesSheet()
	if sheet == nil || sheet.title != "Thiết bị cuộc gọi" || sheet.goBack == nil {
		t.Fatalf("expected Thiết bị cuộc gọi sheet with Back link, got %+v", sheet)
	}
	sheet.rows[0].pick() // opens soundSettingsWithBack
	if sheet == nil || sheet.title != "Âm thanh và cuộc gọi" || sheet.goBack == nil {
		t.Fatalf("in-call soundSettings lost Back link to call devices sheet: %+v", sheet)
	}
	sheet.close(true) // Back -> Thiết bị cuộc gọi
	if sheet == nil || sheet.title != "Thiết bị cuộc gọi" {
		t.Fatalf("Back from soundSettings did not return to Thiết bị cuộc gọi: %+v", sheet)
	}
	sheet.close(true) // Back -> activeCall.show()
	if sheet == nil || sheet != activeCall.screen {
		t.Fatal("Back from Thiết bị cuộc gọi did not return to active call window")
	}

	// 4. Real Zalo PC call ringtone / speaker test tone + live mic meter helpers (safe in headless/dummy mode).
	ringtoneSnd, err := loadCallToneSound(ToneRingtone)
	if err != nil || ringtoneSnd == nil || ringtoneSnd.rate != 44100 || len(ringtoneSnd.pcm) < 44100*4 {
		t.Fatalf("real zalo_ringtone.mp3 decode failed: err=%v snd=%+v", err, ringtoneSnd)
	}
	if peak := peakPCM(ringtoneSnd.pcm); peak < 30 {
		t.Fatalf("real zalo_ringtone.mp3 appears silent: peak=%d", peak)
	}
	beforeSpk := speakerTestCount.Load()
	if err := playSpeakerTestTone(); err != nil || speakerTestCount.Load() != beforeSpk+1 {
		t.Fatalf("playSpeakerTestTone failed: err=%v count=%d", err, speakerTestCount.Load())
	}
	if err := startMicTest(); err != nil || !micTestActive() {
		t.Fatalf("startMicTest failed: err=%v active=%v", err, micTestActive())
	}
	stopMicTest()
	if micTestActive() {
		t.Fatal("stopMicTest did not clear active state")
	}

	activeCall.hangup()
}

func TestCallsP6CLiveSDLRenderIncomingPopupMiniBarSelfPipAndGroupSpotlight(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("set TEST_GPU=1 to run live SDL2 rendering checks")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	testSampleSocial(t)
	W, H = 1000, 720
	t.Cleanup(func() {
		if activeCall != nil {
			activeCall.hangup()
		}
		stopIncomingRingtone()
		stopMicTest()
		resetCallRejectTracker()
		resetFloatingCallDragState()
		dismissSheet()
	})

	// 1. Render floating dark incoming call popup over main UI & active sheet.
	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":67001,"uidN":"20001","callType":1}`),
	}
	n.tickCalls()
	scene()
	drawFloatingCallWidgets()
	n.declineIncomingOffer(n.offer)

	// 2. Render 1-1 video call with live synthetic RGBA frames on BOTH remote surface and mirrored selfSurface PiP!
	beginCall("My Phan", zalo.MediaCallConfig{CalleeID: "u20001", IsVideo: true}, nil)
	frame := make([]byte, videoBytes)
	for i := 0; i < len(frame); i += 4 {
		frame[i], frame[i+1], frame[i+2], frame[i+3] = 40, 120, 210, 255
	}
	activeCall.bridge.surface.setPoster(frame)
	activeCall.bridge.selfSurface.setPoster(frame)
	activeCall.update()
	scene()

	// Drag 1-1 self-camera PiP tile inside stage (NO fake 48px header!) & verify position updates and clamps!
	bx, by, bw, bh := activeCall.bounds()
	stageY, stageH := by, bh-callBottomBarH
	px0, py0, pw, ph := activeCall.selfPipRect(bx, stageY, bw, stageH)
	activeCall.click(px0+pw/2, py0+ph/2)
	if !floatingCallMotion(px0-80, py0-50, true) {
		t.Fatal("dragging self-camera PiP tile did not move")
	}
	floatingCallMouseUp()
	px1, py1, _, _ := activeCall.selfPipRect(bx, stageY, bw, stageH)
	if px1 == px0 && py1 == py0 {
		t.Fatal("self-camera PiP tile position did not persist after drag")
	}
	// Exercise Split-Screen & Self-PiP 35x35 collapse render paths too!
	activeCall.toggleSplitScreen()
	scene()
	activeCall.toggleSplitScreen()
	activeCall.toggleSelfPipCollapsed()
	scene()
	activeCall.toggleSelfPipCollapsed()

	// Minimize -> render draggable floating Video PiP mini-bar!
	activeCall.minimize()
	scene()
	drawFloatingCallWidgets()
	activeCall.hangup()

	// 3. Render Group Video Call with CamOff badge, active speaker, live video frames, and Spotlight mode!
	beginCallWithNames("Nhóm Sản Phẩm", zalo.MediaCallConfig{
		GroupID:  "g90001",
		IsVideo:  true,
		Invitees: []model.ID{"30001", "30002", "30003"},
	}, nil, map[model.ID]string{"30001": "An", "30002": "Bình", "30003": "Chi"})
	activeCall.participants[1].Speaking = true
	activeCall.participants[2].CamOff = true
	activeCall.participants[2].MicMuted = true
	activeCall.bridge.surface.setPoster(frame)
	activeCall.bridge.selfSurface.setPoster(frame)
	activeCall.update()
	scene()

	// Toggle Spotlight layout & verify spotlight tile takes main area!
	activeCall.spotlightMode = true
	spotTiles, ok := activeCall.groupSpotlightRects(0, 0, 800, 440)
	if !ok || len(spotTiles) < 2 || spotTiles[0].participant.ID != "30001" || spotTiles[0].h <= spotTiles[1].h {
		t.Fatalf("expected speaking participant 30001 in primary spotlight tile, got ok=%v tiles=%+v", ok, spotTiles)
	}
	scene()
	activeCall.hangup()

	// 4. Render Mic Test & Camera Preview panels cleanly and close with zero leaks.
	openMicTestSheet(nil)
	scene()
	dismissSheet()
	openCameraPreviewSheet(nil)
	scene()
	dismissSheet()
	if activeMediaProcs.Load() != 0 {
		t.Fatalf("leaked media processes after preview panels: %d", activeMediaProcs.Load())
	}
}
