package main

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestAudioAssetsRealZaloPCSHA256DecodeAndWAV(t *testing.T) {
	requireLocalAsset(t, "sounds/noti.mp3")
	// Synthetic assets/noti.wav must be completely removed.
	if _, err := files.ReadFile("assets/noti.wav"); err == nil {
		t.Fatal("synthetic assets/noti.wav must not be embedded anymore")
	}

	type wantAsset struct {
		name     string
		path     string
		size     int
		sha256   string
		wantRate int
		minDur   time.Duration
		maxDur   time.Duration
		minPeak  int32
		tone     callToneKind
		isNoti   bool
	}

	cases := []wantAsset{
		{
			name:     "noti.mp3",
			path:     soundPathNoti,
			size:     20094,
			sha256:   "70c2d7f28dacfb07ef2e9ed95bd4efd0aabc3b66e305749cebd758fcfa4ba0cc",
			wantRate: 44100,
			minDur:   1000 * time.Millisecond,
			maxDur:   1500 * time.Millisecond,
			minPeak:  30,
			isNoti:   true,
		},
		{
			name:     "zalo_ringtone.mp3",
			path:     soundPathRingtone,
			size:     46437,
			sha256:   "e558dc216016a8d38e7391b80e9d71a4d56dd4ed1e8c4e20618721df7705cd1b",
			wantRate: 44100,
			minDur:   2500 * time.Millisecond,
			maxDur:   3200 * time.Millisecond,
			minPeak:  60,
			tone:     ToneRingtone,
		},
		{
			name:     "zalo_ringback.mp3",
			path:     soundPathRingback,
			size:     15669,
			sha256:   "3525e4596104aabd78b63336591c7f3dd08c34167b8c11acff161bf1aafece46",
			wantRate: 16000,
			minDur:   4500 * time.Millisecond,
			maxDur:   5500 * time.Millisecond,
			minPeak:  25,
			tone:     ToneRingback,
		},
		{
			name:     "connecting.mp3",
			path:     soundPathConnecting,
			size:     111874,
			sha256:   "365191245c2f3bf2b559b0efb2bfe5fab3f874c4f3867abdaf937d8b7196bbc7",
			wantRate: 44100,
			minDur:   2500 * time.Millisecond,
			maxDur:   3200 * time.Millisecond,
			minPeak:  30,
			tone:     ToneConnecting,
		},
		{
			name:     "busy.mp3",
			path:     soundPathBusy,
			size:     111900,
			sha256:   "db4c15fc94c06d782fe31c8f260cb8dd3c80b4a2811f408599b444416d954919",
			wantRate: 44100,
			minDur:   2200 * time.Millisecond,
			maxDur:   3000 * time.Millisecond,
			minPeak:  40,
			tone:     ToneBusy,
		},
		{
			name:     "disconnect.mp3",
			path:     soundPathDisconnect,
			size:     50384,
			sha256:   "71adbd70b4e6ad2c98710711b91ba28a04ed4768c36d078e0eef6a38a2d4001a",
			wantRate: 44100,
			minDur:   4000 * time.Millisecond,
			maxDur:   5000 * time.Millisecond,
			minPeak:  5, // disconnect.mp3 is mastered gently at -19.9 dBFS peak (~10% full scale)
			tone:     ToneDisconnect,
		},
		{
			name:     "endcall.mp3",
			path:     soundPathEndCall,
			size:     6307,
			sha256:   "8fdc9afdc5063f1c0002433aa65b6a82deaa0708252141de4012fb0385c5beaf",
			wantRate: 44100,
			minDur:   140 * time.Millisecond,
			maxDur:   300 * time.Millisecond,
			minPeak:  30,
			tone:     ToneEndCall,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !hasEmbeddedSound(tc.path) {
				t.Fatalf("hasEmbeddedSound(%q) = false", tc.path)
			}
			raw, err := files.ReadFile(tc.path)
			if err != nil {
				t.Fatalf("ReadFile(%q): %v", tc.path, err)
			}
			if len(raw) != tc.size {
				t.Fatalf("%s size = %d, want %d", tc.name, len(raw), tc.size)
			}
			sum := sha256.Sum256(raw)
			gotHash := hex.EncodeToString(sum[:])
			if gotHash != tc.sha256 {
				t.Fatalf("%s sha256 = %s, want %s", tc.name, gotHash, tc.sha256)
			}

			var snd, snd2 *decodedSound
			if tc.isNoti {
				snd, err = loadNotiSound()
				if err == nil {
					snd2, err = loadNotiSound()
				}
			} else {
				snd, err = loadCallToneSound(tc.tone)
				if err == nil {
					snd2, err = loadCallToneSound(tc.tone)
				}
			}
			if err != nil || snd == nil {
				t.Fatalf("decode %s failed: err=%v", tc.name, err)
			}
			if snd != snd2 {
				t.Fatalf("%s lazy cache did not reuse decodedSound pointer", tc.name)
			}
			if snd.rate != tc.wantRate {
				t.Fatalf("%s rate = %d Hz, want %d Hz", tc.name, snd.rate, tc.wantRate)
			}
			if snd.channels != 2 {
				t.Fatalf("%s channels = %d, want 2", tc.name, snd.channels)
			}
			if snd.duration < tc.minDur || snd.duration > tc.maxDur {
				t.Fatalf("%s duration = %v, want in [%v, %v]", tc.name, snd.duration, tc.minDur, tc.maxDur)
			}
			peak := peakPCM(snd.pcm)
			if peak < tc.minPeak {
				t.Fatalf("%s appears silent/too quiet: peak=%d want>=%d", tc.name, peak, tc.minPeak)
			}
			wavPCM, wavRate, wavCh, ok := parseWAVPCMChannels(snd.wav)
			if !ok || wavRate != tc.wantRate || wavCh != 2 || len(wavPCM) != len(snd.pcm) {
				t.Fatalf("%s WAV header mismatch: ok=%v rate=%d ch=%d pcm=%d/%d",
					tc.name, ok, wavRate, wavCh, len(wavPCM), len(snd.pcm))
			}
			t.Logf("%s OK: %d B, %d Hz %dch, dur=%v, pcm=%d B, wav=%d B, peak=%d%%",
				tc.name, len(raw), snd.rate, snd.channels, snd.duration.Round(time.Millisecond), len(snd.pcm), len(snd.wav), peak)
		})
	}
}

func TestAudioPCMDurationChannels(t *testing.T) {
	// 1 second of 44100 Hz 16-bit mono = 88200 bytes; stereo = 176400 bytes.
	if got := pcmDurationChannels(88200, 44100, 1); got != time.Second {
		t.Fatalf("mono 1s duration = %v, want 1s", got)
	}
	if got := pcmDurationChannels(176400, 44100, 2); got != time.Second {
		t.Fatalf("stereo 1s duration = %v, want 1s", got)
	}
	if got := pcmDuration(88200, 44100); got != time.Second {
		t.Fatalf("pcmDuration(mono) = %v, want 1s", got)
	}
}

func TestAudioCallToneStateTransitionsAndSpeakerTest(t *testing.T) {
	requireLocalAsset(t, "sounds/zalo_ringtone.mp3")
	t.Setenv("SDL_AUDIODRIVER", "dummy")
	stopCallTone()
	t.Cleanup(func() {
		callToneState.mu.Lock()
		callToneState.testHook = nil
		callToneState.mu.Unlock()
		incomingRingtone.mu.Lock()
		incomingRingtone.testHook = nil
		incomingRingtone.mu.Unlock()
		stopCallTone()
	})

	type toneEvent struct {
		kind   callToneKind
		active bool
	}
	var events []toneEvent
	callToneState.mu.Lock()
	callToneState.testHook = func(kind callToneKind, active bool) {
		events = append(events, toneEvent{kind: kind, active: active})
	}
	callToneState.mu.Unlock()

	// 1. Looping tones: Connecting -> Ringback -> Disconnect (deduplicated) -> stopCallTone.
	startCallTone(ToneConnecting)
	if activeCallTone() != ToneConnecting {
		t.Fatalf("expected active ToneConnecting, got %v", activeCallTone())
	}
	startCallTone(ToneRingback)
	if activeCallTone() != ToneRingback {
		t.Fatalf("expected active ToneRingback, got %v", activeCallTone())
	}
	beforeCount := len(events)
	startCallTone(ToneRingback) // idempotent while already looping!
	if len(events) != beforeCount {
		t.Fatalf("re-triggering active looping tone must be a no-op, got extra events: %+v", events[beforeCount:])
	}
	startCallTone(ToneDisconnect)
	if activeCallTone() != ToneDisconnect {
		t.Fatalf("expected active ToneDisconnect, got %v", activeCallTone())
	}
	beforeDisc := len(events)
	startCallTone(ToneDisconnect) // deduplicated like ZaloCall.exe curIdx==5 guard
	if len(events) != beforeDisc {
		t.Fatalf("re-triggering ToneDisconnect must be deduplicated")
	}

	// 2. One-shot tones (ToneBusy / ToneEndCall) cleanly stop any looping tone and finish non-active.
	startCallTone(ToneEndCall)
	if activeCallTone() != ToneNone {
		t.Fatalf("one-shot ToneEndCall should not stay stuck active in hook/headless mode, got %v", activeCallTone())
	}
	if callToneKind(callToneState.lastTone.Load()) != ToneEndCall {
		t.Fatalf("expected lastTone=ToneEndCall, got %v", callToneKind(callToneState.lastTone.Load()))
	}
	startCallTone(ToneBusy)
	if activeCallTone() != ToneNone || callToneKind(callToneState.lastTone.Load()) != ToneBusy {
		t.Fatalf("expected one-shot ToneBusy recorded cleanly, active=%v last=%v",
			activeCallTone(), callToneKind(callToneState.lastTone.Load()))
	}

	// 3. Incoming ringtone integration with unified call tone engine.
	startIncomingRingtone(77001)
	if !incomingRingtoneActive() || activeCallTone() != ToneRingtone {
		t.Fatalf("startIncomingRingtone did not activate ToneRingtone: ringtone=%v tone=%v",
			incomingRingtoneActive(), activeCallTone())
	}
	stopIncomingRingtone()
	if incomingRingtoneActive() || activeCallTone() != ToneNone {
		t.Fatalf("stopIncomingRingtone did not clear ToneRingtone: ringtone=%v tone=%v",
			incomingRingtoneActive(), activeCallTone())
	}

	// Starting ToneRingtone directly also reflects in incomingRingtoneActive(), and stopCallTone clears both.
	startCallTone(ToneRingtone)
	if !incomingRingtoneActive() || activeCallTone() != ToneRingtone {
		t.Fatalf("startCallTone(ToneRingtone) should activate incomingRingtoneActive()")
	}
	stopCallTone()
	if incomingRingtoneActive() || activeCallTone() != ToneNone {
		t.Fatalf("stopCallTone() must clear active ringtone")
	}

	// 4. Speaker test plays real zalo_ringtone.mp3 on default or explicit deviceID cleanly.
	beforeSpk := speakerTestCount.Load()
	if err := playSpeakerTestSound(""); err != nil {
		t.Fatalf("playSpeakerTestSound(default) error: %v", err)
	}
	if err := playSpeakerTestSound("Headphones (Test)"); err != nil {
		t.Fatalf("playSpeakerTestSound(explicit) error: %v", err)
	}
	if speakerTestCount.Load() != beforeSpk+2 {
		t.Fatalf("expected speakerTestCount=%d, got %d", beforeSpk+2, speakerTestCount.Load())
	}
}

func TestAlertPopoutFocusSoundSuppressionUrgentAndGlobalThrottle(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{
			{ID: "10", Unread: 0},               // slot 0 (selected in Main)
			{ID: "u2", Direct: true, Unread: 0}, // slot 1 (open in Pop-Out window)
			{ID: "u3", Direct: true, Unread: 0}, // slot 2 (background thread)
		},
		[]string{"Nhóm Chính", "Bạn PopOut", "Bạn Khác"},
	)
	defer cleanup()

	m := resetDesktopTestState(t)
	now := time.Date(2026, 12, 18, 16, 0, 0, 0, time.Local)
	m.nowFn = func() time.Time { return now }

	winHost := &mockWindowHost{focused: false}
	m.window = winHost
	m.init(nil, &mockNotifyDriver{})

	var flashes, sounds int
	win = 1
	api.GetWindowFlags = func(uintptr) uint32 {
		if winHost.focused {
			return 0x200
		}
		return 0
	}
	flashWindow = func(uintptr, int32) int32 { flashes++; return 0 }
	oldSound := alertSound
	alertSound = func() { sounds++ }
	defer func() { alertSound = oldSound }()

	oldPopouts := popoutChats
	popSub := &sdlSubWindow{focused: true, hidden: false, minimized: false}
	popoutChats = []*popoutChatWindow{{threadID: "u2", sub: popSub}}
	defer func() { popoutChats = oldPopouts }()

	n := &network{
		current: "10",
		hidden:  knownHiddenState(),
	}
	n.alerts.incoming = make(chan model.ID, 32)
	online = n
	selected = 0

	// 1. Main window unfocused, Pop-Out window for "u2" IS focused -> normal msg in "u2" MUST NOT chime, flash, or popup!
	n.alerts.queueIncoming("u2", model.Message{
		MsgID: "p1", UIDFrom: "2", SenderName: "Bạn PopOut", MsgType: model.MsgTypeText, Content: "Đang chat pop-out",
	}, true)
	n.alerts.tickAt(n, now)
	if sounds != 0 || flashes != 0 || len(n.alerts.takePendingPopups()) != 0 {
		t.Fatalf("focused pop-out window leaked alert: sounds=%d flashes=%d", sounds, flashes)
	}

	// 2. Urgent message on focused Pop-Out window "u2" STILL plays sound (matching Real Zalo PC L229402)!
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u2", model.Message{
		MsgID: "p2", UIDFrom: "2", SenderName: "Bạn PopOut", MsgType: model.MsgTypeText,
		Content: "Gấp lắm!", Raw: []byte(`{"textProperties":"{\"urgency\":2}"}`),
	}, true)
	n.alerts.tickAt(n, now)
	if sounds != 1 {
		t.Fatalf("urgent message on focused pop-out should chime: sounds=%d want=1", sounds)
	}

	// 3. Normal message on DIFFERENT unfocused thread "u3" while "u2" pop-out is focused DOES chime!
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u3", model.Message{
		MsgID: "p3", UIDFrom: "3", SenderName: "Bạn Khác", MsgType: model.MsgTypeText, Content: "Ping từ thread khác",
	}, true)
	n.alerts.tickAt(n, now)
	if sounds != 2 {
		t.Fatalf("unfocused background thread u3 should chime while u2 pop-out is focused: sounds=%d want=2", sounds)
	}

	// 4. Global 500ms throttle: message on thread "10" arriving 100ms after "u3" MUST be throttled (prevents PlaySoundW cutoff)!
	n.alerts.queueIncoming("10", model.Message{
		MsgID: "p4", UIDFrom: "11", SenderName: "Lan", MsgType: model.MsgTypeText, Content: "Nhanh quá 100ms",
	}, false)
	n.alerts.tickAt(n, now.Add(100*time.Millisecond))
	if sounds != 2 {
		t.Fatalf("global 500ms chime throttle violated across threads: sounds=%d want=2", sounds)
	}

	// After 550ms (> 500ms), thread "10" chimes cleanly!
	n.alerts.queueIncoming("10", model.Message{
		MsgID: "p5", UIDFrom: "11", SenderName: "Lan", MsgType: model.MsgTypeText, Content: "Sau 550ms",
	}, false)
	n.alerts.tickAt(n, now.Add(550*time.Millisecond))
	if sounds != 3 {
		t.Fatalf("expected chime after 500ms global throttle elapsed: sounds=%d want=3", sounds)
	}

	// 5. Unfocused Pop-Out window for "u2" DOES chime on normal message!
	popSub.focused = false
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u2", model.Message{
		MsgID: "p6", UIDFrom: "2", SenderName: "Bạn PopOut", MsgType: model.MsgTypeText, Content: "Pop-out đã mất focus",
	}, true)
	n.alerts.tickAt(n, now)
	if sounds != 4 {
		t.Fatalf("unfocused pop-out thread u2 should chime: sounds=%d want=4", sounds)
	}

	// 6. Urgent message on focused Main window selected thread "10" STILL chimes!
	winHost.focused = true
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("10", model.Message{
		MsgID: "p7", UIDFrom: "11", SenderName: "Lan", MsgType: model.MsgTypeText,
		Content: "Khẩn cấp trên tab đang mở", Raw: []byte(`{"textProperties":"{\"urgency\":2}"}`),
	}, false)
	n.alerts.tickAt(n, now)
	if sounds != 5 {
		t.Fatalf("urgent message on focused main selected thread should chime: sounds=%d want=5", sounds)
	}
}
