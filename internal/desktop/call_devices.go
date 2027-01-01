package desktop

import (
	"context"
	"slices"
	"time"
)

// The settings page and the in-call menu own separate scans. Only the SDL
// thread polls them. Closing a popup drops its result channel, so even a late
// FFmpeg result cannot change a new popup or another user's device choices.
type cameraList struct {
	names  []string
	status string
	result <-chan []string
	cancel context.CancelFunc
}

func (l *cameraList) close() {
	if l.cancel != nil {
		l.cancel()
	}
	*l = cameraList{}
}

func (l *cameraList) refresh(parent context.Context, sample bool) {
	l.close()
	if sample {
		l.status = "Chế độ dữ liệu mẫu"
		return
	}
	exe, err := findFFmpeg()
	if err != nil {
		l.status = "Cần FFmpeg để dùng camera"
		return
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := context.WithTimeout(parent, 6*time.Second)
	result := make(chan []string, 1)
	l.result, l.cancel, l.status = result, stop, "Đang tìm camera…"
	scan := enumerateCamerasFn
	go func() {
		defer stop()
		names, err := scan(ctx, exe)
		if err != nil || ctx.Err() != nil {
			names = nil
		}
		result <- rankCameraNames(names)
		wakeUI()
	}()
}

func (l *cameraList) poll() bool {
	select {
	case names := <-l.result:
		l.close()
		l.names = names
		if len(names) == 0 {
			l.status = "Không tìm thấy camera"
		}
		return true
	default:
		return false
	}
}

func chooseCallCamera(a *callState, names []string, choice string) string {
	name, err := selectCameraName(names, choice)
	if err != nil && choice != "" {
		return "Camera đã chọn không còn khả dụng"
	}
	cfg := selectedAudio()
	cfg.Camera = choice
	applyAudio(cfg)
	if a == nil || a != activeCall || a.sample || a.bridge == nil || a.released.Load() || err != nil ||
		!a.bridge.switchCameraSource(cameraArgs(name), name) {
		return "Đã lưu camera cho lần gọi tiếp theo"
	}
	if a.bridge.paused.Load() {
		return "Sẽ dùng camera đã chọn khi bạn bật hình"
	}
	return "Đang chuyển camera…"
}

func chooseCallAudio(a *callState, input bool, name string) string {
	cfg := selectedAudio()
	if input {
		cfg.Microphone = name
	} else {
		cfg.Speaker = name
	}
	applyAudio(cfg)
	if a != nil && a == activeCall && !a.sample && !a.released.Load() && a.bridge != nil && a.bridge.hotSwapAudio(input) {
		return "Đang chuyển thiết bị âm thanh…"
	}
	return "Đã lưu cho lần ghi hoặc phát tiếp theo"
}

// PC defaults to accepting calls without audio hardware. An opted-in
// suppression only affects the local invitation and never rejects the call
// on another device. Enumerating SDL devices does not start recording.
func receiveCallWithDevices(p settingsModalPrefs, list func(bool) ([]string, error)) bool {
	for _, input := range []bool{true, false} {
		if input && !p.SkipCallsWithoutMic || !input && !p.SkipCallsWithoutSpeaker {
			continue
		}
		devices, err := list(input)
		if err == nil && len(devices) == 0 {
			return false
		}
	}
	return true
}

func (a *callState) cameraPopupItems() []callPopupItem {
	cur := selectedAudio().Camera
	names := a.cameras.names
	var items []callPopupItem
	add := func(name, label string) {
		items = append(items, callPopupItem{
			label: label, checked: cur == name,
			action: func() {
				if a != activeCall || a.released.Load() {
					return
				}
				a.closeActivePopup()
				notice(chooseCallCamera(a, names, name))
			},
		})
	}
	add("", "Mặc định của hệ thống")
	if cur != "" && !slices.Contains(names, cur) {
		label := cur
		if a.cameras.result == nil {
			label = "Chưa kết nối · " + cur
		}
		items = append(items, callPopupItem{label: label, checked: true})
	}
	for _, name := range names {
		add(name, name)
	}
	if a.cameras.status != "" {
		items = append(items, callPopupItem{label: a.cameras.status})
	}
	return items
}
