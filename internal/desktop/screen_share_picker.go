package desktop

import (
	"fmt"
	"image"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type screenShareSource struct {
	label     string
	detail    string
	args      []string
	available func() bool
}

func (s screenShareSource) valid() bool { return s.available == nil || s.available() }

// Loss of the selected source ends the share. Never replace it with the full
// desktop or automatically turn the camera back on when a window disappears.
func (a *callState) checkScreenSource(now time.Time) bool {
	a.mu.Lock()
	b := a.bridge
	if !a.screenSharing || a.sample || b == nil || !b.preparedReal.Load() || now.Before(a.screenCheckAt) {
		a.mu.Unlock()
		return false
	}
	source := a.screenSource
	a.screenCheckAt = now.Add(350 * time.Millisecond)
	a.mu.Unlock()
	if b.screenRunning.Load() && source.valid() {
		return false
	}
	a.stopSharingKeepCameraOff()
	notice("Nguồn không còn khả dụng. Đã dừng chia sẻ màn hình.")
	return true
}

func monitorShareSource(i int32, b rect) screenShareSource {
	bounds := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H))
	return screenShareSource{
		label:  fmt.Sprintf("Màn hình %d", i+1),
		detail: fmt.Sprintf("%d × %d · tọa độ %d, %d", bounds.Dx(), bounds.Dy(), bounds.Min.X, bounds.Min.Y),
		available: func() bool {
			var current rect
			return api.GetDisplayBounds != nil && api.GetDisplayBounds(i, &current) == 0 && current == b
		},
		args: []string{
			"-f", "gdigrab", "-framerate", "24", "-draw_mouse", "1",
			"-offset_x", strconv.Itoa(bounds.Min.X),
			"-offset_y", strconv.Itoa(bounds.Min.Y),
			"-video_size", fmt.Sprintf("%dx%d", bounds.Dx(), bounds.Dy()),
			"-i", "desktop",
		},
	}
}

func x11ShareSources(display string, displays []image.Rectangle) []screenShareSource {
	bounds := displayUnion(displays)
	if display == "" || !validDesktopSize(bounds.Size()) {
		return nil
	}
	// X11 captures coordinates relative to the root window, including when
	// SDL uses a negative origin. Reject a layout change before resuming.
	origin := image.Pt(min(0, bounds.Min.X), min(0, bounds.Min.Y))
	available := func() bool { return slices.Equal(displays, desktopDisplays()) }
	all := screenShareSource{label: "Tất cả màn hình", detail: fmt.Sprintf("%d × %d", bounds.Dx(), bounds.Dy()),
		args: x11CaptureArgs(display, bounds.Sub(origin), true), available: available}
	out := []screenShareSource{all}
	for i, r := range displays {
		out = append(out, screenShareSource{label: fmt.Sprintf("Màn hình %d", i+1),
			detail: fmt.Sprintf("%d × %d", r.Dx(), r.Dy()), args: x11CaptureArgs(display, r.Sub(origin), true), available: available})
	}
	return out
}

func listScreenShareSources() []screenShareSource {
	all := screenShareSource{label: "Tất cả màn hình", detail: "Chia sẻ toàn bộ màn hình ảo", args: nil}
	if runtime.GOOS == "linux" && os.Getenv("WAYLAND_DISPLAY") == "" && !strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
		if choices := x11ShareSources(strings.TrimSpace(os.Getenv("DISPLAY")), desktopDisplays()); len(choices) > 0 {
			return choices
		}
	}
	if runtime.GOOS != "windows" || api.GetNumVideoDisplays == nil || api.GetDisplayBounds == nil {
		return []screenShareSource{all}
	}
	out := []screenShareSource{all}
	for i := int32(0); i < api.GetNumVideoDisplays(); i++ {
		var b rect
		if api.GetDisplayBounds(i, &b) != 0 || b.W <= 0 || b.H <= 0 {
			continue
		}
		out = append(out, monitorShareSource(i, b))
	}
	// The PC client also exposes application windows after the monitor
	// sources.  Keep these as independent radio rows so the user can share a
	// single app without leaking the rest of the desktop.
	out = append(out, listApplicationShareSources()...)
	return out
}
