package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCameraPopupAppliesEnumeratedSourceWithoutUnmuting(t *testing.T) {
	testSocialState(t)
	oldCall, oldAudio, enum, look := activeCall, selectedAudio(), enumerateCamerasFn, lookPathFFmpeg
	defer func() {
		activeCall, enumerateCamerasFn, lookPathFFmpeg = oldCall, enum, look
		applyAudio(oldAudio)
	}()
	applyAudio(audioChoices{})
	b := &mediaBridge{ctx: t.Context(), videoStarted: true, ffmpegExe: "fake"}
	b.preparedReal.Store(true)
	b.paused.Store(true)
	a := &callState{phase: callConnected, video: true, bridge: b}
	activeCall = a
	var scans atomic.Int32
	wait := make(chan struct{})
	lookPathFFmpeg = func() (string, error) { return "fake", nil }
	enumerateCamerasFn = func(ctx context.Context, exe string) ([]string, error) {
		scans.Add(1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
			return []string{"OBS Virtual Camera", "USB Camera", "Windows Hello IR Camera", "USB Camera"}, nil
		}
	}
	a.togglePopup("cam")
	for range 30 {
		_, _, items := a.popupMenuSpec(0, 0, 640, 400)
		if len(items) < 2 || !strings.Contains(items[1].label, "Đang tìm") {
			t.Fatal("camera lookup blocked or displayed stale devices")
		}
	}
	close(wait)
	for until := time.Now().Add(time.Second); !a.cameras.poll(); {
		if time.Now().After(until) {
			t.Fatal("no camera result")
		}
		time.Sleep(time.Millisecond)
	}
	if !slices.Equal(a.cameras.names, []string{"USB Camera", "OBS Virtual Camera"}) {
		t.Fatalf("camera list=%v", a.cameras.names)
	}
	_, _, items := a.popupMenuSpec(0, 0, 640, 400)
	if len(items) != 4 || items[2].label != "OBS Virtual Camera" || items[2].action == nil {
		t.Fatalf("camera popup=%v", items)
	}
	items[2].action()
	if cfg := selectedAudio(); cfg.Camera != "OBS Virtual Camera" || !slices.Equal(b.cameraSrc, cameraArgs(cfg.Camera)) ||
		!b.paused.Load() || b.cameraRunning.Load() || scans.Load() != 1 || a.hasOpenPopup() {
		t.Fatal("camera selection rescanned hardware, opened a device or lost the requested source")
	}
	a.activePopup = "cam"
	for i := range 30 {
		a.cameras.names = append(a.cameras.names, fmt.Sprintf("Device %d", i))
	}
	a.scrollDevices(-100)
	r, _, items := a.popupMenuSpec(0, 0, 480, 360)
	if r.Y < 0 || r.Y+r.H > 310 || items[len(items)-2].label != "Device 29" || !strings.Contains(items[len(items)-1].label, "Cài đặt") {
		t.Fatal("long device menu lost its last camera or settings")
	}
}

func TestCameraPopupCancelsLateEnumeration(t *testing.T) {
	testSocialState(t)
	enum, look := enumerateCamerasFn, lookPathFFmpeg
	defer func() { enumerateCamerasFn, lookPathFFmpeg = enum, look }()
	lookPathFFmpeg = func() (string, error) { return "fake", nil }
	stopped := make(chan struct{})
	enumerateCamerasFn = func(ctx context.Context, _ string) ([]string, error) {
		<-ctx.Done()
		close(stopped)
		return []string{"late"}, nil
	}
	a := &callState{phase: callConnected, bridge: &mediaBridge{ctx: t.Context()}}
	a.togglePopup("cam")
	a.togglePopup("more")
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("camera probe did not cancel on menu switch")
	}
	if a.cameras.poll() || a.activePopup != "more" || len(a.cameras.names) != 0 {
		t.Fatal("result leaked to a different popup")
	}
}

func TestCallDeviceFilterOptInPersistsPerAccount(t *testing.T) {
	testSocialState(t)
	resetSettingsProfP5TestState(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	online = &network{ctx: t.Context(), archive: a}
	loadSettingsModalPrefs()
	silent := func(bool) ([]string, error) { t.Fatal("scanned audio before opt-in"); return nil, nil }
	if !receiveIncomingCallsEnabled() || !receiveCallWithDevices(settingsUI.prefs, silent) {
		t.Fatal("fresh account declined a call")
	}
	settingsUI.prefs.SkipCallsWithoutMic = true
	saveReceiveIncomingCalls(false)
	settingsUI.prefs = defaultSettingsModalPrefs()
	setReceiveIncomingCalls(true)
	loadSettingsModalPrefs()
	if receiveIncomingCallsEnabled() || !settingsUI.prefs.SkipCallsWithoutMic || settingsUI.prefs.SkipCallsWithoutSpeaker {
		t.Fatal("call settings did not survive restart")
	}
	speakersOnly := func(input bool) ([]string, error) {
		if input {
			return nil, nil
		}
		return []string{"Headphones"}, nil
	}
	if receiveCallWithDevices(settingsUI.prefs, speakersOnly) {
		t.Fatal("missing microphone filter did not suppress local offer")
	}
	settingsUI.prefs.SkipCallsWithoutMic, settingsUI.prefs.SkipCallsWithoutSpeaker = false, true
	if !receiveCallWithDevices(settingsUI.prefs, speakersOnly) ||
		!receiveCallWithDevices(settingsUI.prefs, func(bool) ([]string, error) { return nil, errors.New("enumeration failed") }) {
		t.Fatal("filtered on unselected or unknown device state")
	}
	online = &network{ctx: t.Context()}
	loadSettingsModalPrefs()
	if !receiveIncomingCallsEnabled() || !receiveCallWithDevices(settingsUI.prefs, silent) {
		t.Fatal("private login inherited call filters")
	}
}

func TestCallSettingsEnumeratedCameraDropdownSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL required")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	resetSettingsProfP5TestState(t)
	orig, enum, look := selectedAudio(), enumerateCamerasFn, lookPathFFmpeg
	defer func() {
		enumerateCamerasFn, lookPathFFmpeg = enum, look
		applyAudio(orig)
	}()
	lookPathFFmpeg = func() (string, error) { return "fake", nil }
	enumerateCamerasFn = func(context.Context, string) ([]string, error) {
		return []string{"USB Camera", "OBS Virtual Camera"}, nil
	}
	W, H = 1080, 760
	initSDL(true)
	defer shutdown()
	defer closeSettingsModal()
	openSettingsModal(settingsTabCall)
	for until := time.Now().Add(time.Second); settingsUI.cameras.result != nil; {
		settingsModalPoll()
		if time.Now().After(until) {
			t.Fatal("device list missing")
		}
		time.Sleep(time.Millisecond)
	}
	fill(0, 0, W, H, theme.bg)
	drawSettingsModal()
	for _, key := range []string{"call:noMic", "call:noSpeaker", "call:cam"} {
		found := false
		for _, hit := range settingsUI.hits {
			if hit.id == key {
				settingsModalClick(int(hit.r.X+hit.r.W/2), int(hit.r.Y+hit.r.H/2))
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing %s", key)
		}
	}
	fill(0, 0, W, H, theme.bg)
	drawSettingsModal()
	if folder := os.Getenv("FORWARD_SNAP_DIR"); folder != "" {
		snap(filepath.Join(folder, "call-devices.png"))
	}
	dd := &settingsUI.dropdown
	if !dd.open || len(dd.options) != 3 || !settingsUI.prefs.SkipCallsWithoutMic || !settingsUI.prefs.SkipCallsWithoutSpeaker {
		t.Fatal("call settings did not expose enumerated devices and both filters")
	}
	r, _ := dd.bounds()
	settingsModalClick(int(r.X)+22, int(r.Y)+4+settingsOptionHeight+17)
	if selectedAudio().Camera != "USB Camera" || dd.open {
		t.Fatal("wrong camera selected")
	}
	for i := range 60 {
		dd.options = append(dd.options, settingsDropdownOption{value: fmt.Sprint(i), label: fmt.Sprint(i)})
	}
	dd.open = true
	r, visible := dd.bounds()
	if visible >= len(dd.options) || r.Y+r.H > int32(H) {
		t.Fatal("unbounded dropdown")
	}
	settingsModalWheel(int(r.X)+12, int(r.Y)+12, -100)
	if dd.indexAt(int(r.X)+12, int(r.Y+r.H)-9) != len(dd.options)-1 {
		t.Fatal("last device not reachable")
	}
}
