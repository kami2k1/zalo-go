package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"golang.org/x/image/font"
)

func TestR2CallCameraRankingIRFilterAndRTBufSize(t *testing.T) {
	// 1. DirectShow parsing filters out IR/depth sensors and strictly ranks
	// physical webcams ahead of virtual cameras (VTubeStudio, OBS, Snap, ManyCam, UnityCapture).
	dshowOut := []byte(`
[dshow @ 000001] "VTubeStudioCam" (video)
[dshow @ 000001]   Alternative name "@device_sw_{860bb310}"
[dshow @ 000001] "OBS Virtual Camera" (video)
[dshow @ 000001] "Integrated IR Camera" (video)
[dshow @ 000001] "Intel(R) RealSense(TM) Depth Camera 435i" (video)
[dshow @ 000001] "HP Wide Vision HD Camera (IR)" (video)
[dshow @ 000001] "ManyCam Virtual Webcam" (video)
[dshow @ 000001] "Snap Camera" (video)
[dshow @ 000001] "UnityCapture" (video)
[dshow @ 000001] "Logitech C920 HD Pro Webcam" (video)
[dshow @ 000001] "Microsoft LifeCam Infrared" (video)
[dshow @ 000001] "USB2.0 HD UVC WebCam" (video)
[dshow @ 000001] "Microphone Array (Realtek)" (audio)
`)
	got := parseDirectShowVideoDevices(dshowOut)
	want := []string{
		"Logitech C920 HD Pro Webcam",
		"USB2.0 HD UVC WebCam",
		"VTubeStudioCam",
		"OBS Virtual Camera",
		"ManyCam Virtual Webcam",
		"Snap Camera",
		"UnityCapture",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("parseDirectShowVideoDevices ranking mismatch:\ngot:  %v\nwant: %v", got, want)
	}

	// 2. selectCameraName with default ("") picks physical over virtual, rejects IR-only,
	// falls back to virtual when only virtual exist, and honors explicit user selection.
	sel, err := selectCameraName([]string{"VTubeStudioCam", "OBS Virtual Camera", "Integrated IR Camera", "HD Webcam"}, "")
	if err != nil || sel != "HD Webcam" {
		t.Fatalf("expected physical HD Webcam ahead of virtual/IR, got %q err=%v", sel, err)
	}
	if _, err := selectCameraName([]string{"Integrated IR Camera", "RealSense Depth Sensor"}, ""); !errors.Is(err, ErrCameraUnavailable) {
		t.Fatalf("expected ErrCameraUnavailable for IR/depth-only machine, got %v", err)
	}
	selVirt, err := selectCameraName([]string{"VTubeStudioCam", "OBS Virtual Camera"}, "")
	if err != nil || selVirt != "VTubeStudioCam" {
		t.Fatalf("expected fallback to virtual camera when no physical webcam exists, got %q err=%v", selVirt, err)
	}
	selExplicit, err := selectCameraName([]string{"HD Webcam", "OBS Virtual Camera"}, "OBS Virtual Camera")
	if err != nil || selExplicit != "OBS Virtual Camera" {
		t.Fatalf("expected explicit virtual camera preference honored, got %q err=%v", selExplicit, err)
	}

	// 3. Windows DirectShow cameraArgs MUST pass -rtbufsize 32M before -i for smooth capture.
	if runtime.GOOS == "windows" {
		args := cameraArgs("Logitech C920")
		rtIdx := slices.Index(args, "-rtbufsize")
		inIdx := slices.Index(args, "-i")
		if rtIdx < 0 || rtIdx+1 >= len(args) || args[rtIdx+1] != "32M" || inIdx < 0 || rtIdx > inIdx {
			t.Fatalf("windows cameraArgs missing '-rtbufsize 32M' before '-i': %v", args)
		}
	}
}

func makeSolidRGBAFrame(w, h int, r, g, b byte) []byte {
	buf := make([]byte, w*h*4)
	for i := 0; i < len(buf); i += 4 {
		buf[i], buf[i+1], buf[i+2], buf[i+3] = r, g, b, 255
	}
	return buf
}

func makeUnityCaptureStandbyFrame(w, h int) []byte {
	buf := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			// Center 2px black horizontal banner with tiny red text pixels at y=50%.
			if y >= h/2-1 && y <= h/2 {
				if x >= w/3 && x <= 2*w/3 && x%5 == 0 {
					buf[off], buf[off+1], buf[off+2], buf[off+3] = 180, 10, 10, 255
				} else {
					buf[off], buf[off+1], buf[off+2], buf[off+3] = 0, 0, 0, 255
				}
				continue
			}
			// Diagonal #7FFF00 neon-green stripes (RGB 110..143, 243..255, 0..13).
			delta := byte((x + y) % 16)
			buf[off] = 118 + delta
			buf[off+1] = 244 + (delta % 11)
			buf[off+2] = delta % 10
			buf[off+3] = 255
		}
	}
	return buf
}

func makeRichMulticolorFrame(w, h int) []byte {
	buf := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			buf[off] = byte((x * 255) / max(1, w-1))
			buf[off+1] = byte((y * 255) / max(1, h-1))
			buf[off+2] = byte(((x + y) * 255) / max(1, w+h-2))
			buf[off+3] = 255
		}
	}
	return buf
}

func TestR2CallVirtualCamPlaceholderDetectionAndLiveRecovery(t *testing.T) {
	// 1. UnityCapture #7FFF00 neon-green standby screen -> detected for BOTH virtual & unknown cams.
	unity := makeUnityCaptureStandbyFrame(320, 180)
	if ok, reason := detectPlaceholderCameraFrame(unity, 320, 180, true); !ok || reason != placeholderCamOverlayText {
		t.Fatalf("expected UnityCapture #7FFF00 standby detected (virtual=true): ok=%v reason=%q", ok, reason)
	}
	if ok, reason := detectPlaceholderCameraFrame(unity, 320, 180, false); !ok || reason != placeholderCamOverlayText {
		t.Fatalf("expected UnityCapture #7FFF00 standby detected (virtual=false): ok=%v reason=%q", ok, reason)
	}

	// 2. Pure black & OBS idle dark-blue+logo flat frames: detected for virtual cams, NOT physical cams.
	black := makeSolidRGBAFrame(320, 180, 0, 0, 0)
	if ok, _ := detectPlaceholderCameraFrame(black, 320, 180, true); !ok {
		t.Fatal("expected pure black frame detected as placeholder for virtual camera")
	}
	if ok, _ := detectPlaceholderCameraFrame(black, 320, 180, false); ok {
		t.Fatal("physical webcam in dark room must NOT trigger virtual placeholder detection")
	}
	obsIdle := makeSolidRGBAFrame(320, 180, 28, 39, 78)
	// Paint small centered grey OBS logo (~4% of frame).
	for y := 75; y < 105; y++ {
		for x := 145; x < 175; x++ {
			off := (y*320 + x) * 4
			obsIdle[off], obsIdle[off+1], obsIdle[off+2] = 170, 175, 185
		}
	}
	if ok, _ := detectPlaceholderCameraFrame(obsIdle, 320, 180, true); !ok {
		t.Fatal("expected OBS Virtual Camera flat idle screen detected as placeholder")
	}
	if ok, _ := detectPlaceholderCameraFrame(obsIdle, 320, 180, false); ok {
		t.Fatal("physical webcam must NOT trigger flat-color virtual placeholder detection")
	}

	// 3. Real multicolor video frame -> NOT placeholder even on virtual camera!
	realFrame := makeRichMulticolorFrame(320, 180)
	if ok, _ := detectPlaceholderCameraFrame(realFrame, 320, 180, true); ok {
		t.Fatal("real multicolor video on virtual camera must NOT be flagged as placeholder")
	}

	// 4. End-to-end FFmpeg self-preview decoder test: neon-green -> placeholder=true,
	// then real testsrc2 -> placeholder=false immediately + populated AA PiP preview!
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	encodeLavfi := func(src string) [][]byte {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := mediaCommand(ctx, exe, captureArgs([]string{"-f", "lavfi", "-i", src}, true)...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("ffmpeg encode %q failed: %v", src, err)
		}
		var aus [][]byte
		if err := zalo.ReadVideoStream(bytes.NewReader(out), func(p []byte) bool {
			aus = append(aus, bytes.Clone(p))
			return true
		}); err != nil || len(aus) < 4 {
			t.Fatalf("ReadVideoStream(%q) failed: count=%d err=%v", src, len(aus), err)
		}
		return aus
	}
	greenAUs := encodeLavfi("color=c=0x7FFF00:s=160x120:r=24:d=0.4")
	realAUs := encodeLavfi("testsrc2=size=160x120:rate=24:duration=0.4")

	ctx, cancel := context.WithCancel(t.Context())
	br := &mediaBridge{
		ctx:           ctx,
		stop:          cancel,
		failed:        make(chan struct{}, 1),
		cameraChanged: make(chan struct{}, 1),
		selfSurface:   newVideoSurface(),
	}
	br.setActiveCamera("VTubeStudioCam")
	feed := br.startLocalPreviewDecoder(ctx, exe, br.selfSurface)
	if feed == nil {
		br.close()
		t.Fatal("startLocalPreviewDecoder returned nil")
	}

	// Feed neon-green UnityCapture-style H.264 stream first.
	for _, au := range greenAUs {
		feed(au)
	}
	waitCallCond(t, "neon-green placeholder detected", func() bool {
		on, _ := br.isSelfCamPlaceholder()
		return on
	})

	// Now camera starts sending real video -> placeholder MUST clear immediately!
	for _, au := range realAUs {
		feed(au)
	}
	waitCallCond(t, "real video clears placeholder", func() bool {
		on, _ := br.isSelfCamPlaceholder()
		_, gen, hasImg := br.copySelfPreviewInto(nil, 0)
		return !on && hasImg && gen > 0
	})

	br.close()
	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after local preview test: %d", n)
	}
}

func TestR2CallH264EncoderBaselineSingleSlice(t *testing.T) {
	// 1. Verify captureArgs emits Constrained Baseline + single-slice + VBV cap flags.
	args := captureArgs([]string{"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=24:duration=0.5"}, true)
	hasPair := func(k, v string) bool {
		for i := 0; i+1 < len(args); i++ {
			if args[i] == k && args[i+1] == v {
				return true
			}
		}
		return false
	}
	if !hasPair("-profile:v", "baseline") {
		t.Fatalf("captureArgs missing '-profile:v baseline': %v", args)
	}
	if !hasPair("-level", "3.1") {
		t.Fatalf("captureArgs missing '-level 3.1': %v", args)
	}
	if !hasPair("-maxrate", "650k") || !hasPair("-bufsize", "1300k") {
		t.Fatalf("captureArgs missing VBV rate cap (-maxrate 650k -bufsize 1300k): %v", args)
	}
	x264Idx := slices.Index(args, "-x264-params")
	if x264Idx < 0 || x264Idx+1 >= len(args) {
		t.Fatalf("captureArgs missing -x264-params: %v", args)
	}
	x264 := args[x264Idx+1]
	for _, req := range []string{"sliced-threads=0", "aud=1", "repeat-headers=1", "bframes=0", "cabac=0", "ref=1", "scenecut=0"} {
		if !strings.Contains(x264, req) {
			t.Fatalf("-x264-params missing %q: %q", req, x264)
		}
	}

	// 2. Encode real stream via FFmpeg and verify EVERY AU has exactly 1 slice NAL
	// and SPS profile_idc == 66 (Baseline / Constrained Baseline)!
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	cmd := mediaCommand(ctx, exe, args...)
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("ffmpeg H.264 encode failed: %v", err)
	}
	auIdx := 0
	sawBaselineSPS := false
	err = zalo.ReadVideoStream(bytes.NewReader(raw), func(au []byte) bool {
		nals := splitAnnexBNALs(au)
		sliceCount := 0
		hasSPS, hasPPS, hasIDR := false, false, false
		for _, nal := range nals {
			if len(nal) == 0 {
				continue
			}
			nt := nal[0] & 0x1F
			switch nt {
			case 1, 5:
				sliceCount++
				if nt == 5 {
					hasIDR = true
				}
			case 7:
				hasSPS = true
				if len(nal) >= 2 && nal[1] == 66 {
					sawBaselineSPS = true
				}
			case 8:
				hasPPS = true
			}
		}
		if sliceCount != 1 {
			t.Fatalf("AU %d produced %d slice NALs (multi-slice regression!); want exactly 1", auIdx, sliceCount)
		}
		if auIdx == 0 && (!hasSPS || !hasPPS || !hasIDR) {
			t.Fatalf("AU 0 missing SPS/PPS/IDR: sps=%v pps=%v idr=%v", hasSPS, hasPPS, hasIDR)
		}
		auIdx++
		return true
	})
	if err != nil || auIdx < 8 {
		t.Fatalf("ReadVideoStream failed: aus=%d err=%v", auIdx, err)
	}
	if !sawBaselineSPS {
		t.Fatal("encoded H.264 stream SPS profile_idc != 66 (Baseline)")
	}
}

func TestR2CallRemoteDecoderSyncGateAUDAndNoCallKill(t *testing.T) {
	// 1. Verify decoder args include -probesize 32 -analyzeduration 0 -fps_mode passthrough.
	dArgs := h264DecoderArgs(videoFilter)
	hasPair := func(k, v string) bool {
		for i := 0; i+1 < len(dArgs); i++ {
			if dArgs[i] == k && dArgs[i+1] == v {
				return true
			}
		}
		return false
	}
	if !hasPair("-probesize", "32") || !hasPair("-analyzeduration", "0") || !hasPair("-fps_mode", "passthrough") {
		t.Fatalf("h264DecoderArgs missing low-latency passthrough flags: %v", dArgs)
	}

	// 2. Verify h264FormatAUWithAUD normalizes 3-byte start codes and appends trailing H264_AUD.
	raw3 := []byte{0x00, 0x00, 0x01, 0x67, 0x42, 0x00, 0x1E, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x3C, 0x80}
	formatted := h264FormatAUWithAUD(raw3, nil, nil)
	if !bytes.HasPrefix(formatted, []byte{0x00, 0x00, 0x00, 0x01, 0x67}) {
		t.Fatalf("expected 4-byte Annex-B start code prefix, got %x", formatted)
	}
	if !bytes.HasSuffix(formatted, h264AUD) {
		t.Fatalf("expected trailing H264_AUD (00 00 00 01 09 F0), got %x", formatted)
	}

	// 3. Verify h264SyncGate drops P-frames before SPS+PPS+IDR and caches split SPS/PPS.
	var gate h264SyncGate
	pFrame := []byte{0x00, 0x00, 0x00, 0x01, 0x41, 0x9A, 0x01}
	spsOnly := []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x42, 0xC0, 0x1F}
	ppsOnly := []byte{0x00, 0x00, 0x00, 0x01, 0x68, 0xCE, 0x3C, 0x80}
	idrOnly := []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84}
	if _, ok := gate.accept(pFrame); ok {
		t.Fatal("sync gate must drop leading P-frames before SPS+PPS+IDR")
	}
	if _, ok := gate.accept(spsOnly); ok {
		t.Fatal("sync gate must wait for PPS+IDR after SPS")
	}
	if _, ok := gate.accept(ppsOnly); ok {
		t.Fatal("sync gate must wait for IDR after SPS+PPS")
	}
	outIDR, ok := gate.accept(idrOnly)
	if !ok {
		t.Fatal("sync gate failed to unlock on IDR with cached SPS+PPS")
	}
	hasSPS, hasPPS, hasIDR, _, _ := h264InspectAU(outIDR)
	if !hasSPS || !hasPPS || !hasIDR || !bytes.HasSuffix(outIDR, h264AUD) {
		t.Fatalf("unlocked IDR missing prepended SPS/PPS or trailing AUD: sps=%v pps=%v idr=%v", hasSPS, hasPPS, hasIDR)
	}
	if _, ok := gate.accept(pFrame); !ok {
		t.Fatal("sync gate must pass P-frames once synced")
	}

	// 4. Verify IDR-preserving videoPacketQueue & offerVideoPacket NEVER evict SPS/PPS/IDR under P-frame flood!
	vq := newVideoPacketQueue(4)
	idrAU := append(append(bytes.Clone(spsOnly), ppsOnly...), idrOnly...)
	vq.push(idrAU)
	for range 20 {
		vq.push(pFrame)
	}
	popped, ok := vq.pop(t.Context())
	if !ok || !h264AUHasKeyOrParam(popped) {
		t.Fatal("videoPacketQueue evicted queued IDR under P-frame backpressure!")
	}
	ch := make(chan []byte, 3)
	offerVideoPacket(ch, idrAU)
	for range 12 {
		offerVideoPacket(ch, pFrame)
	}
	sawKey := false
	for range 3 {
		if h264AUHasKeyOrParam(<-ch) {
			sawKey = true
		}
	}
	if !sawKey {
		t.Fatal("offerVideoPacket evicted queued IDR under P-frame flood!")
	}

	// 5. Real FFmpeg remote decoder test:
	//    - Leading P-frames + corrupt packets MUST NOT call b.fail() and MUST trigger PLI.
	//    - Once real SPS+PPS+IDR + 1 P-frame arrive, frame #1 decodes within 2 AUs!
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	encCtx, encCancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer encCancel()
	encCmd := mediaCommand(encCtx, exe, captureArgs([]string{"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=24:duration=0.6"}, true)...)
	rawH264, err := encCmd.Output()
	if err != nil {
		t.Fatalf("encode test H.264 failed: %v", err)
	}
	var keyAU []byte
	var deltaAUs [][]byte
	_ = zalo.ReadVideoStream(bytes.NewReader(rawH264), func(au []byte) bool {
		hasS, hasP, hasI, _, _ := h264InspectAU(au)
		if hasS && hasP && hasI && keyAU == nil {
			keyAU = bytes.Clone(au)
		} else if keyAU != nil {
			deltaAUs = append(deltaAUs, bytes.Clone(au))
		}
		return true
	})
	if keyAU == nil || len(deltaAUs) < 4 {
		t.Fatalf("expected keyAU + >=4 deltaAUs, got key=%v deltas=%d", keyAU != nil, len(deltaAUs))
	}

	ctx, cancel := context.WithCancel(t.Context())
	br := &mediaBridge{
		ctx:           ctx,
		stop:          cancel,
		failed:        make(chan struct{}, 1),
		cameraChanged: make(chan struct{}, 1),
		surface:       newVideoSurface(),
	}
	var pliCount atomic.Int32
	br.setKeyframeRequester(func() { pliCount.Add(1) })

	rxFn, err := br.play(exe, true)
	if err != nil {
		br.close()
		t.Fatalf("play(exe, true) failed: %v", err)
	}

	// Send ONLY P-frames and garbage first (before any IDR).
	for i := 0; i < 4; i++ {
		rxFn(deltaAUs[i])
	}
	rxFn([]byte{0x00, 0x00, 0x00, 0x01, 0x41, 0xFF, 0xEE, 0xDD})
	waitCallCond(t, "PLI requested on unsynced P-frames", func() bool {
		return pliCount.Load() >= 1
	})
	select {
	case <-br.failed:
		br.close()
		t.Fatal("remote video P-frames/glitches must NEVER call b.fail() and kill the call!")
	default:
	}
	if br.ctx.Err() != nil {
		br.close()
		t.Fatal("bridge context must stay alive when remote video is unsynced")
	}

	// Now deliver just 2 AUs (SPS+PPS+IDR + 1 P-frame) -> frame #1 MUST decode promptly!
	rxFn(keyAU)
	rxFn(deltaAUs[0])
	waitCallCond(t, "frame #1 decoded within 2 AUs after IDR", func() bool {
		return br.surface.frames.Load() >= 1 && br.lastRemoteVideoNS.Load() > 0
	})
	if !br.remoteVideoFresh(2500 * time.Millisecond) {
		br.close()
		t.Fatal("remoteVideoFresh must be true right after decoding a frame")
	}
	br.lastRemoteVideoNS.Store(time.Now().Add(-3 * time.Second).UnixNano())
	if br.remoteVideoFresh(2500 * time.Millisecond) {
		br.close()
		t.Fatal("remoteVideoFresh must return false when remote video stalled >2.5s")
	}
	select {
	case <-br.failed:
		br.close()
		t.Fatal("remote video playback must never trigger b.fail()")
	default:
	}

	br.close()
	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after remote decoder test: %d", n)
	}
}

// Compile-time verification that *zalo.MediaCallSession satisfies both live
// video toggle (upgradeToVideo) and RTCP PLI recovery hooks used by calls.go/av.go.
var (
	_ videoToggleMediaSession     = (*zalo.MediaCallSession)(nil)
	_ keyframeRequestMediaSession = (*zalo.MediaCallSession)(nil)
)

type mockVideoToggleSession struct {
	*mockCallSession
	videoEnabled atomic.Bool
	pliCount     atomic.Int32
}

func (m *mockVideoToggleSession) SetVideoEnabled(on bool) { m.videoEnabled.Store(on) }
func (m *mockVideoToggleSession) VideoEnabled() bool      { return m.videoEnabled.Load() }
func (m *mockVideoToggleSession) RequestRemoteKeyframe()  { m.pliCount.Add(1) }

type mockVideoToggleTransport struct {
	*mockCallTransport
	sess *mockVideoToggleSession
}

func (m *mockVideoToggleTransport) DialMediaCall(_ context.Context, _ zalo.MediaCallConfig) (callMediaSession, error) {
	m.dialCount.Add(1)
	return m.sess, nil
}

func TestR2CallUpgradeToVideoSetsSessionIsVideoAndPLI(t *testing.T) {
	sess := &mockVideoToggleSession{mockCallSession: newMockCallSession(72001)}
	baseTr := newMockCallTransport("10001")
	tr := &mockVideoToggleTransport{
		mockCallTransport: baseTr,
		sess:              sess,
	}
	n, _ := setupMockCallEnv(t, baseTr, nil)
	callTransportFactory = func(*zalo.Client) callTransport { return tr }

	beginCall("Quang Dev", zalo.MediaCallConfig{CalleeID: "20001", IsVideo: false}, nil)
	waitCallCond(t, "dialing", func() bool { return activeCall != nil && activeCall.callID == 72001 })
	sess.triggerAnswered()
	waitCallCond(t, "connected", func() bool { return activeCall != nil && activeCall.phase == callConnected })

	if sess.VideoEnabled() {
		t.Fatal("voice-only call must start with VideoEnabled=false")
	}
	callCameraCheckFn = func(context.Context) error { return nil }
	if err := activeCall.upgradeToVideo(); err != nil {
		t.Fatalf("upgradeToVideo failed: %v", err)
	}
	if !activeCall.video {
		t.Fatal("expected activeCall.video=true after upgradeToVideo")
	}
	if !sess.VideoEnabled() {
		t.Fatal("upgradeToVideo MUST enable IsVideo/VideoEnabled on MediaCallSession!")
	}
	if sess.pliCount.Load() < 1 {
		t.Fatal("upgradeToVideo should request an initial remote keyframe (PLI)")
	}

	// Simulate peer turning camera OFF then back ON via conf/onoff_camera.
	n.callSignals <- event.CallSignal{Action: "onoff_camera", CallID: 72001, Data: json.RawMessage(`{"callId":72001,"isOnCam":0}`)}
	n.tickCalls()
	if !activeCall.remoteCamOff {
		t.Fatal("expected remoteCamOff=true when peer sends isOnCam=0")
	}
	// Reset PLI throttle timestamp so immediate camera-ON triggers PLI deterministically.
	activeCall.bridge.lastPLINS.Store(0)
	beforePLI := sess.pliCount.Load()
	n.callSignals <- event.CallSignal{Action: "onoff_camera", CallID: 72001, Data: json.RawMessage(`{"callId":72001,"isOnCam":1}`)}
	n.tickCalls()
	if activeCall.remoteCamOff {
		t.Fatal("expected remoteCamOff=false when peer sends isOnCam=1")
	}
	if sess.pliCount.Load() <= beforePLI {
		t.Fatal("peer camera ON should request a fresh remote keyframe (PLI)")
	}

	// Verify incomingGroupRTPSession also supports live SetVideoEnabled(true).
	grp := &incomingGroupRTPSession{callID: 72002}
	if grp.VideoEnabled() {
		t.Fatal("expected default VideoEnabled=false on zero incomingGroupRTPSession")
	}
	setSessionVideoEnabled(grp, true)
	if !grp.VideoEnabled() {
		t.Fatal("setSessionVideoEnabled must enable incomingGroupRTPSession")
	}

	activeCall.hangup()
}

func TestR2CallUIIconsLayoutRoundedPiPAndNoDuplicateTimer(t *testing.T) {
	requireLocalAsset(t, "zalo-font.ttf")
	// 1. Incoming Audio Accept MUST use icon-call (U+EBA4), NOT videocall_popup_btn_answer (U+EDF8).
	if callIncomingAudioAcceptIcon != "icon-call" {
		t.Fatalf("expected callIncomingAudioAcceptIcon=icon-call, got %q", callIncomingAudioAcceptIcon)
	}
	if icons[callIncomingAudioAcceptIcon] != 0xeba4 {
		t.Fatalf("expected icons[icon-call]=0xeba4, got %#x", icons[callIncomingAudioAcceptIcon])
	}

	// 2. Wide icons (videocall_btn_end 2.83:1, videocall_video_on 1.63:1) MUST fit inside 48x48 and 30x30 circles.
	measureIcon := func(name string, sz int) (int, int) {
		b, _ := font.BoundString(getFace(2, sz), string(icons[name]))
		return b.Max.X.Ceil() - b.Min.X.Floor(), b.Max.Y.Ceil() - b.Min.Y.Floor()
	}
	endSz48 := callIconFitSize("videocall_btn_end", 30, 22, 22)
	if ew, eh := measureIcon("videocall_btn_end", endSz48); ew > 30 || eh > 22 || ew < 16 {
		t.Fatalf("videocall_btn_end in 48px button bad fit: sz=%d bbox=%dx%d", endSz48, ew, eh)
	}
	endSz30 := callIconFitSize("videocall_btn_end", 20, 16, 16)
	if ew, eh := measureIcon("videocall_btn_end", endSz30); ew > 20 || eh > 16 || ew < 10 {
		t.Fatalf("videocall_btn_end in 30px mini-bar bad fit: sz=%d bbox=%dx%d", endSz30, ew, eh)
	}
	vidOnSz := callIconFitSize("videocall_video_on", 30, 22, 22)
	if vw, vh := measureIcon("videocall_video_on", vidOnSz); vw > 30 || vh > 22 || vw < 14 {
		t.Fatalf("videocall_video_on in 48px button bad fit: sz=%d bbox=%dx%d", vidOnSz, vw, vh)
	}

	// 3. Red End button hover uses Real Zalo PC dark red fill (#782529) — NO grey halo!
	endCtrl := callControl{icon: "videocall_btn_end", label: "Kết thúc", danger: true}
	if bg, _ := callControlBG(endCtrl, false); bg != callWinEndRed {
		t.Fatalf("expected default red %#x, got %#x", callWinEndRed, bg)
	}
	if bg, _ := callControlBG(endCtrl, true); bg != callWinEndRedHover {
		t.Fatalf("expected hovered red %#x, got %#x", callWinEndRedHover, bg)
	}

	// 4. Mic bar clears the 48x48 button bottom edge (cy+24) by >=2px.
	if callMicBarOffsetY < 26 {
		t.Fatalf("mic level bar offset %d collides with 48px button bottom at +24", callMicBarOffsetY)
	}

	// 5. Stage subtitle eliminates duplicate 00:31 timer & displays remoteCamOff / waiting text.
	cs := &callState{sample: false}
	since := time.Now().Add(-31 * time.Second)
	subAudio := cs.stageSubtitle("Đã kết nối", since, false, false, false)
	if strings.Contains(subAudio, "00:") {
		t.Fatalf("stageSubtitle duplicated call timer: %q", subAudio)
	}
	subCamOff := cs.stageSubtitle("Đã kết nối", since, true, false, true)
	if subCamOff != "Đối phương đang tắt camera" {
		t.Fatalf("expected remoteCamOff caption, got %q", subCamOff)
	}
	subWait := cs.stageSubtitle("Đã kết nối", since, true, false, false)
	if !strings.Contains(subWait, "Đang chờ video") || strings.Contains(subWait, "00:") {
		t.Fatalf("expected waiting-for-video caption without duplicate timer, got %q", subWait)
	}

	// 6. Rounded PiP border mask masks extreme corners while keeping center fully transparent.
	mask := buildRoundedPiPBorderMask(146, 90, 8, callWinStage, callWinBorder)
	if mask.NRGBAAt(73, 45).A != 0 {
		t.Fatalf("rounded PiP mask center must be transparent, got alpha=%d", mask.NRGBAAt(73, 45).A)
	}
	if mask.NRGBAAt(1, 1).A == 0 {
		t.Fatal("rounded PiP mask outer corner (1,1) must be masked to prevent sharp-corner bleed")
	}

	// 7. Live SDL2 visual verification (TEST_GPU=1):
	//    - No grey hover halo around hovered red End button
	//    - Neon-green placeholder self-cam renders clean overlay (0 neon-green pixels!)
	//    - Live self-PiP via drawRoundedDynamicNRGBA renders crisp video inside its border
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	testSampleSocial(t)
	W, H = 1000, 720
	resetFloatingCallDragState()
	t.Cleanup(func() {
		if activeCall != nil {
			activeCall.hangup()
		}
		dismissAfterCall()
		resetFloatingCallDragState()
		dismissSheet()
	})

	readPixel := func(px, py int) (r, g, b byte) {
		var p [4]byte
		rRect := rr(px, py, 1, 1)
		check(api.RenderReadPixels(renderer, &rRect, rgba32, &p[0], 4))
		return p[0], p[1], p[2]
	}

	// 7a. Hovered red End button + placeholder self-cam + remoteCamOff + mic bar.
	beginCall("Quang Dev", zalo.MediaCallConfig{CalleeID: "u20001", IsVideo: true}, nil)
	activeCall.remoteCamOff = true
	activeCall.bridge.micLevel.Store(80)
	// Put neon green on selfSurface AND flag placeholder=true -> MUST NOT draw neon green!
	neon := makeUnityCaptureStandbyFrame(videoWidth, videoHeight)
	activeCall.bridge.selfSurface.setPoster(neon)
	activeCall.bridge.setSelfCamPlaceholder(true, placeholderCamOverlayText)
	activeCall.update()

	bx, by, bw, bh := activeCall.bounds()
	hits := activeCall.controlLayout(bx, by, bw, bh)
	endIdx := -1
	for i, h := range hits {
		if h.id == "end" {
			endIdx = i
			break
		}
	}
	if endIdx < 0 {
		t.Fatalf("missing centered end button in controlLayout: %+v", hits)
	}
	floatingCallUI.hoverKey = "win:bar:end"
	scene()

	// Check pixel 2px outside hovered 40x40 red End button circle (cx-22, cy): MUST be #0A0A0A bar, NOT grey 0x454b54!
	endHit := hits[endIdx]
	hr, hg, hb := readPixel(endHit.cx-22, endHit.cy)
	if hr == 0x45 && hg == 0x4b && hb == 0x54 {
		t.Fatalf("grey hover halo 0x454b54 still rendered behind red End button at (%d,%d)", endHit.cx-22, endHit.cy)
	}
	// Verify wide videocall_btn_end handset inside 40x40 red End circle is NOT double-shrunk or clipped
	// (bright white glyph pixels must span >= 18px horizontally across the center of the red circle).
	minWhiteX, maxWhiteX := 1<<30, -1
	for dy := -10; dy <= 10; dy++ {
		for dx := -18; dx <= 18; dx++ {
			pr, pg, pb := readPixel(endHit.cx+dx, endHit.cy+dy)
			if pr >= 200 && pg >= 200 && pb >= 200 {
				if endHit.cx+dx < minWhiteX {
					minWhiteX = endHit.cx + dx
				}
				if endHit.cx+dx > maxWhiteX {
					maxWhiteX = endHit.cx + dx
				}
			}
		}
	}
	if span := maxWhiteX - minWhiteX + 1; maxWhiteX < 0 || span < 18 || span > 30 {
		t.Fatalf("videocall_btn_end rendered pixel span inside 40px red button=%d (minX=%d maxX=%d), want [18..30]", span, minWhiteX, maxWhiteX)
	}

	// Check self-PiP area contains ZERO neon-green #7FFF00 pixels when placeholder is active!
	stageY, stageH := by, bh-callBottomBarH
	px, py, pw, ph := activeCall.selfPipRect(bx, stageY, bw, stageH)
	for sy := py + 6; sy < py+ph-6; sy += 8 {
		for sx := px + 6; sx < px+pw-6; sx += 8 {
			pr, pg, pb := readPixel(sx, sy)
			if pg >= 210 && pb <= 45 && pr >= 85 && pr <= 175 {
				t.Fatalf("neon-green placeholder leaked into self-PiP at (%d,%d): rgb(%d,%d,%d)", sx, sy, pr, pg, pb)
			}
		}
	}

	// 7b. Live self-PiP via drawRoundedDynamicNRGBA: bright blue frame inside PiP,
	//     1px outer border at (px, py) MUST NOT bleed bright blue!
	activeCall.bridge.setSelfCamPlaceholder(false, "")
	blue := makeSolidRGBAFrame(videoWidth, videoHeight, 20, 120, 240)
	activeCall.bridge.updateSelfPreviewFrame(blue, videoWidth, videoHeight)
	floatingCallUI.hoverKey = ""
	scene()

	cr, cg, cb := readPixel(px+pw/2, py+ph/2-14)
	if cb < 180 || cr > 80 {
		t.Fatalf("expected live blue video inside self-PiP center, got rgb(%d,%d,%d)", cr, cg, cb)
	}
	// Outer border pixel (px, py) sits outside video rect (px+1, py+1) -> must NOT be bright blue!
	kr, kg, kb := readPixel(px, py)
	if kb > 160 && kr < 60 {
		t.Fatalf("outer border blue bleed detected at self-PiP corner (%d,%d): rgb(%d,%d,%d)", px, py, kr, kg, kb)
	}

	// 7c. Incoming call popup renders cleanly with icon-call Audio Accept button.
	activeCall.hangup()
	tr := newMockCallTransport("10001")
	n, _ := setupMockCallEnv(t, tr, nil)
	n.callSignals <- event.CallSignal{
		Action: "request",
		Data:   []byte(`{"callId":72009,"uidN":"20001","callType":1}`),
	}
	n.tickCalls()
	scene()
	drawFloatingCallWidgets()
	n.declineIncomingOffer(n.offer)
	_ = image.Rect(0, 0, 1, 1)
}
