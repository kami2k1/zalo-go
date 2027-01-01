package desktop

import (
	"encoding/binary"
	"errors"
	"image"
)

var (
	errNeedGrim = errors.New("Wayland screenshot provider unavailable")
	errNeedX11  = errors.New("X11 screenshot provider unavailable")
)

func desktopCaptureError(err error) string {
	switch {
	case errors.Is(err, errNeedGrim):
		return "Không chụp được Wayland. Cần grim và quyền chụp màn hình."
	case errors.Is(err, errNeedX11):
		return "Không chụp được X11. Kiểm tra DISPLAY và FFmpeg có x11grab."
	default:
		return "Không chụp được màn hình máy tính"
	}
}

// A virtual desktop may be wider than one GPU texture. Bound CPU and GPU
// memory independently of the limits for uploaded photos. Four adjacent 4K
// screens fit in 15,360 x 2,160 with no rescaling.
func validDesktopSize(sz image.Point) bool {
	return sz.X > 0 && sz.Y > 0 && sz.X <= 16384 && sz.Y <= 16384 && int64(sz.X)*int64(sz.Y) <= 36_000_000
}

type desktopTile struct {
	id   uintptr
	area image.Rectangle
}

func (c *chatCrop) freeDesktopTiles() {
	for _, tile := range c.tiles {
		api.DestroyTexture(tile.id)
	}
	c.tiles = nil
}

func (c *chatCrop) loadDesktopTiles(rend uintptr) bool {
	const edge = 2048
	pic := c.pixels
	for y := c.area.Min.Y; y < c.area.Max.Y; y += edge {
		for x := c.area.Min.X; x < c.area.Max.X; x += edge {
			r := image.Rect(x, y, x+edge, y+edge).Intersect(c.area)
			id := api.CreateTexture(rend, rgba32, 0, int32(r.Dx()), int32(r.Dy()))
			if id != 0 {
				c.tiles = append(c.tiles, desktopTile{id: id, area: r})
			}
			if id == 0 || api.UpdateTexture(id, nil, &pic.Pix[pic.PixOffset(x, y)], int32(pic.Stride)) != 0 {
				c.freeDesktopTiles()
				return false
			}
		}
	}
	return len(c.tiles) > 0
}

func (c *chatCrop) drawDesktopTiles(area image.Rectangle) {
	for _, tile := range c.tiles {
		r := tile.area.Intersect(area)
		if r.Empty() {
			continue
		}
		src := rr(r.Min.X-tile.area.Min.X, r.Min.Y-tile.area.Min.Y, r.Dx(), r.Dy())
		dest := rr(r.Min.X, r.Min.Y, r.Dx(), r.Dy())
		check(api.RenderCopy(renderer, tile.id, &src, &dest))
	}
}

func desktopDisplays() []image.Rectangle {
	if api.GetNumVideoDisplays == nil || api.GetDisplayBounds == nil {
		return nil
	}
	var displays []image.Rectangle
	n := api.GetNumVideoDisplays()
	for i := int32(0); i < n; i++ {
		var b rect
		if api.GetDisplayBounds(i, &b) == 0 && b.W > 0 && b.H > 0 {
			displays = append(displays, image.Rect(int(b.X), int(b.Y), int(b.X)+int(b.W), int(b.Y)+int(b.H)))
		}
	}
	return displays
}

func displayUnion(displays []image.Rectangle) (bounds image.Rectangle) {
	for _, r := range displays {
		bounds = bounds.Union(r)
	}
	return bounds
}

// F58p.js hides child windows as well as the main window before capture.
// SDL events are processed after capture, so preserve the existing registry
// and only show windows that this operation actually hid.
func hideWindowsForCapture(includeZalo bool) (func(), error) {
	var handles []uintptr
	add := func(w uintptr) {
		if w == 0 || api.GetWindowFlags != nil && api.GetWindowFlags(w)&(sdlWindowFlagHidden|sdlWindowFlagMinimized) != 0 {
			return
		}
		handles = append(handles, w)
	}
	for _, sub := range subWindowOrder {
		if sub != nil && !sub.closing && !sub.hidden && !sub.minimized && !sub.hiddenByLock && sub.kind != subWinCrop {
			// The PC renderer protects individual windows by conversation.
			// Never include a protected chat or its viewer in our own bitmap.
			if !includeZalo || sub.threadID != "" && blockSharingActive(sub.threadID) ||
				sub.kind == subWinPhoto && viewer.isBlockSharing() {
				add(sub.win)
			}
		}
	}
	if !windowHidden && !windowMinimized {
		id := activeComposerThreadID()
		if childChatContext != nil {
			id = captureMainThread
		}
		if !includeZalo || id != "" && blockSharingActive(id) || photoOpenInMain() && viewer.isBlockSharing() {
			add(mainWindowPtr())
		}
	}
	if len(handles) == 0 {
		return nil, nil
	}
	if api.HideWindow == nil || api.ShowWindow == nil {
		return nil, errors.New("cannot hide windows for capture")
	}
	for _, w := range handles {
		api.HideWindow(w)
	}
	return func() {
		for i := len(handles) - 1; i >= 0; i-- {
			api.ShowWindow(handles[i])
		}
	}, nil
}

func (c *chatCrop) monitorAt(p image.Point) int {
	for i, r := range c.monitors {
		if p.In(r) {
			return i
		}
	}
	return -1
}

func (c *chatCrop) selectMonitor(i int) {
	if i < 0 || i >= len(c.monitors) {
		return
	}
	r := c.monitors[i]
	c.start, c.end = r.Min, r.Max
	c.hasTip = false
	c.tool = cropToolSelect
}

// GDI bitmap and SDL events use virtual-desktop pixels. Negative desktop
// coordinates occur on monitors to the left or above the primary display.
func (c *chatCrop) focusMonitor() image.Rectangle {
	p := c.pointer
	if !c.selection().Empty() {
		p = c.end
		if p.X > c.start.X {
			p.X--
		}
		if p.Y > c.start.Y {
			p.Y--
		}
		if c.hasTip && !c.dragging && c.selectionTip.In(c.selection()) {
			p = c.selectionTip
		}
	}
	if i := c.monitorAt(p); i >= 0 {
		return c.monitors[i]
	}
	// Uneven displays can leave a hole in the virtual desktop. A release
	// in that gap belongs to the closest visible part of the selection,
	// not necessarily the primary (first) monitor.
	if len(c.monitors) > 0 {
		best, distance := c.monitors[0], int64(1<<63-1)
		sel := c.selection()
		for _, r := range c.monitors {
			candidate := r
			if !sel.Empty() {
				candidate = r.Intersect(sel)
				if candidate.Empty() {
					continue
				}
			}
			dx := int64(p.X - max(candidate.Min.X, min(candidate.Max.X-1, p.X)))
			dy := int64(p.Y - max(candidate.Min.Y, min(candidate.Max.Y-1, p.Y)))
			if d := dx*dx + dy*dy; d < distance {
				best, distance = r, d
			}
		}
		return best
	}
	return c.area
}

func openDesktopPicker(bounds image.Rectangle, pic *image.NRGBA) bool {
	if pic == nil {
		return false
	}
	if bounds.Size() != pic.Bounds().Size() || pic.Rect.Min != (image.Point{}) || !validDesktopSize(bounds.Size()) ||
		pic.Stride < 4*bounds.Dx() || int64(len(pic.Pix)) < int64(pic.Stride)*int64(bounds.Dy()-1)+4*int64(bounds.Dx()) {
		clear(pic.Pix)
		return false
	}
	w, h := bounds.Dx(), bounds.Dy()
	sub, err := createSubWindow(subWinCrop, "Chụp màn hình", bounds.Min.X, bounds.Min.Y, w, h, 0, 0, true, false, mainWindowID())
	if err != nil {
		clear(pic.Pix)
		return false
	}
	c := &chatCrop{area: pic.Bounds(), pixels: pic, overlay: sub, osCaptured: true}
	for _, screen := range desktopDisplays() {
		if r := screen.Sub(bounds.Min).Intersect(c.area); !r.Empty() {
			c.monitors = append(c.monitors, r)
		}
	}
	if len(c.monitors) == 0 {
		c.monitors = []image.Rectangle{c.area}
	}
	var x, y int32
	if api.GetGlobalMouseState != nil {
		api.GetGlobalMouseState(&x, &y)
	}
	c.pointer = image.Pt(int(x), int(y)).Sub(bounds.Min)
	// Focus follows the pointer. Leave the selection empty until the first
	// drag, otherwise dragging inside a preselected monitor moves it.
	if !c.loadDesktopTiles(sub.renderer) {
		destroySubWindow(sub)
		clear(pic.Pix)
		return false
	}
	crop = c
	sub.onDraw = func(*sdlSubWindow) { c.draw() }
	sub.onClose = func(*sdlSubWindow) {
		if crop == c {
			closeCrop()
		}
	}
	sub.onEvent = c.desktopEvent
	sub.draw(c.draw)
	sub.present()
	if !shouldHideSubWindowOSInTests() {
		sub.show()
		api.SetWindowPosition(sub.win, int32(bounds.Min.X), int32(bounds.Min.Y))
		if api.SetWindowAlwaysOnTop != nil {
			api.SetWindowAlwaysOnTop(sub.win, 1)
		}
		sub.raise()
	}
	return true
}

func (c *chatCrop) desktopEvent(sub *sdlSubWindow, ev [64]byte) bool {
	if crop != c || sub != c.overlay {
		return false
	}
	val := func(i int) int { return int(int32(binary.LittleEndian.Uint32(ev[i:]))) }
	x, y := val(20), val(24)
	switch val(0) {
	case 0x400:
		prev := c.focusMonitor()
		c.pointer = image.Pt(x, y)
		return c.motion(x, y, val(16)&1 != 0) || c.focusMonitor() != prev
	case 0x401:
		if ev[16] == 3 {
			closeCrop()
		} else if ev[16] == 1 {
			c.pointer = image.Pt(x, y)
			c.click(x, y)
		}
		return true
	case 0x402:
		if ev[16] == 1 {
			return c.mouseUp(x, y)
		}
	case 0x300:
		mods := binary.LittleEndian.Uint16(ev[24:])
		return c.keyWithMods(val(20), mods&0xc0 != 0, mods&3 != 0)
	}
	return false
}
