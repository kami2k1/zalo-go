package main

import (
	"encoding/binary"
	"image"
)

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
	}
	for _, r := range c.monitors {
		if p.In(r) {
			return r
		}
	}
	if len(c.monitors) > 0 {
		return c.monitors[0]
	}
	return c.area
}

func openDesktopPicker(bounds image.Rectangle, pic *image.NRGBA) bool {
	if pic == nil {
		return false
	}
	if bounds.Size() != pic.Bounds().Size() || len(pic.Pix) == 0 {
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
	for i := int32(0); i < api.GetNumVideoDisplays(); i++ {
		var b rect
		if api.GetDisplayBounds(i, &b) == 0 {
			r := image.Rect(int(b.X), int(b.Y), int(b.X+b.W), int(b.Y+b.H)).Sub(bounds.Min).Intersect(c.area)
			if !r.Empty() {
				c.monitors = append(c.monitors, r)
			}
		}
	}
	var x, y int32
	api.GetGlobalMouseState(&x, &y)
	c.pointer = image.Pt(int(x), int(y)).Sub(bounds.Min)
	texID := api.CreateTexture(sub.renderer, rgba32, 0, int32(w), int32(h))
	if texID == 0 || api.UpdateTexture(texID, nil, &pic.Pix[0], int32(pic.Stride)) != 0 {
		if texID != 0 {
			api.DestroyTexture(texID)
		}
		destroySubWindow(sub)
		clear(pic.Pix)
		return false
	}
	c.texture = &tex{id: texID, w: w, h: h, src: rr(0, 0, w, h)}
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
