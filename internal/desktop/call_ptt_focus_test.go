package desktop

import (
	"encoding/binary"
	"testing"

	"github.com/kami2k1/zalo-api/event"
)

func newMutedPTTCall() *callState {
	a := &callState{phase: callConnected, sample: true, bridge: &mediaBridge{}, selfID: "1"}
	a.bridge.muted.Store(true)
	a.bridge.connected.Store(true)
	return a
}

func TestCallPTTWindowLosesKeyboard(t *testing.T) {
	prevCall, prevWindow := activeCall, callSubWin
	defer func() { activeCall, callSubWin = prevCall, prevWindow }()
	for _, code := range []byte{sdlWindowEventFocusLost, sdlWindowEventMinimized, sdlWindowEventHidden} {
		a := newMutedPTTCall()
		activeCall = a
		callSubWin = &sdlSubWindow{kind: subWinCall, focused: true}
		if !a.handlePTTDown(true) || a.bridge.muted.Load() {
			t.Fatal("Space did not temporarily unmute the call")
		}
		var ev [64]byte
		binary.LittleEndian.PutUint32(ev[:], 0x200)
		ev[12] = code
		handleSubWindowEvent(&sdlSubWindow{kind: subWinPhoto}, ev)
		if !a.pttActive || a.bridge.muted.Load() {
			t.Fatalf("unrelated window event %d changed the microphone", code)
		}
		handleSubWindowEvent(callSubWin, ev)
		if !a.bridge.muted.Load() || a.pttActive || a.pttUseKeyUp || !a.pttAutoReleaseAt.IsZero() || a.handlePTTUp() {
			t.Fatalf("event %d left the microphone or key state active", code)
		}
	}
}

func TestCallPTTHoldAndModeratorMute(t *testing.T) {
	a := newMutedPTTCall()
	if !a.handlePTTDown(true) || a.setHold(true) != nil || !a.bridge.muted.Load() || a.handlePTTDown(true) {
		t.Fatal("local hold did not terminate temporary unmute")
	}
	if a.setHold(false) != nil || !a.bridge.muted.Load() || a.pttActive {
		t.Fatal("local resume restored temporary unmute")
	}
	if !a.handlePTTDown(true) || !a.handleSignal(event.CallSignal{Action: "holdreq"}) || !a.bridge.muted.Load() || a.handlePTTDown(true) {
		t.Fatal("remote hold did not terminate temporary unmute")
	}
	if !a.handleSignal(event.CallSignal{Action: "unholdreq"}) || !a.bridge.muted.Load() || a.pttActive {
		t.Fatal("remote resume restored temporary unmute")
	}
	a.bridge.muted.Store(false)
	if a.setHold(true) != nil || !a.handleGroupControlSignal("", map[string]any{"cmd": "mute_audio", "targetId": "1"}, "2") {
		t.Fatal("could not apply moderator mute during hold")
	}
	if a.setHold(false) != nil || !a.bridge.muted.Load() {
		t.Fatal("resume undid moderator mute")
	}
}
