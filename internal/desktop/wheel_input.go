package desktop

import (
	"encoding/binary"
	"math"
	"time"
)

// SDL 2.0.18 added preciseY and 2.26 added mouseX/Y. Older SDL builds
// and synthetic events leave those fields at zero. Trackpad movement
// belongs to this window, even if the last motion event was in another pane.
type wheelMotion struct {
	x, y          int
	at            time.Time
	ticks, pixels float64
}

func (w *wheelMotion) read(ev *[64]byte, sub *sdlSubWindow, x, y int) (mx, my, ticks, pixels int) {
	val := func(pos int) int { return int(int32(binary.LittleEndian.Uint32(ev[pos:]))) }
	mx, my = x, y
	if px, py := val(36), val(40); px != 0 || py != 0 {
		if sub == nil {
			mx, my = windowToLogicalPx(px), windowToLogicalPx(py)
		} else {
			mx, my = subWindowToLogicalPx(sub, px), subWindowToLogicalPx(sub, py)
		}
	}
	dy := float64(math.Float32frombits(binary.LittleEndian.Uint32(ev[32:])))
	if dy == 0 || math.IsInf(dy, 0) || math.IsNaN(dy) {
		dy = float64(val(20))
	}
	if val(24) == 1 {
		dy = -dy
	}
	dy = min(3.0, max(-3.0, dy))
	now := time.Now()
	if now.Sub(w.at) > 450*time.Millisecond || absInt(mx-w.x) > 12 || absInt(my-w.y) > 12 || dy*w.ticks < 0 {
		w.ticks, w.pixels = 0, 0
	}
	w.at, w.x, w.y = now, mx, my
	w.ticks += dy
	w.pixels += dy * timelineWheelPixels
	ticks = int(w.ticks)
	pixels = int(math.Round(w.pixels))
	w.ticks -= float64(ticks)
	w.pixels -= float64(pixels)
	return
}

var mainWheel wheelMotion
