package desktop

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"time"

	xdraw "golang.org/x/image/draw"
	"zalo-go/internal/inbox"
)

type cropDragMode int

const (
	cropDragNone cropDragMode = iota
	cropDragNew
	cropDragMove
	cropDragNW
	cropDragNE
	cropDragSW
	cropDragSE
	cropDragN
	cropDragS
	cropDragW
	cropDragE
	cropDragAnnot
)

type cropToolKind int

const (
	cropToolSelect cropToolKind = iota
	cropToolRect
	cropToolArrow
	cropToolBrush
	cropToolMosaic
)

type cropAnnotation struct {
	kind   cropToolKind
	start  image.Point
	end    image.Point
	points []image.Point
	col    color.NRGBA
}

type cropBtnSpec struct {
	id       string
	icon     string
	label    string
	tooltip  string
	primary  bool
	active   bool
	disabled bool
	sepAfter bool
	rect     image.Rectangle
}

// Testable hooks for OS desktop capture and OS image clipboard copy.
var (
	captureDesktopScreenFn func(includeZalo bool) (*image.NRGBA, error)
	copyCropPixelsFn       func(im *image.NRGBA) error
)

// chatCrop holds an interactive screen/window capture overlay with draggable
// corner & edge resize handles, interior move drag, annotations, and clipboard copy.
type chatCrop struct {
	origin       screenshotOrigin
	area         image.Rectangle
	start, end   image.Point
	pixels       *image.NRGBA
	texture      *tex
	tiles        []desktopTile
	dragging     bool
	dragMode     cropDragMode
	moveOrigin   image.Point
	moveOrigRect image.Rectangle
	tool         cropToolKind
	annotations  []cropAnnotation
	activeAnnot  *cropAnnotation
	hoverBtnID   string
	hoverHandle  cropDragMode
	hoverTip     string
	hoverTipRect image.Rectangle
	osCaptured   bool
	overlay      *sdlSubWindow
	monitors     []image.Rectangle
	pointer      image.Point
	selectionTip image.Point
	hasTip       bool
}

var crop *chatCrop

func closeCrop() {
	if crop == nil {
		return
	}
	if crop.texture != nil && renderer != 0 {
		api.DestroyTexture(crop.texture.id)
	}
	crop.freeDesktopTiles()
	if crop.pixels != nil {
		clear(crop.pixels.Pix)
	}
	overlay := crop.overlay
	crop = nil
	if overlay != nil {
		destroySubWindow(overlay)
		popoutMainDirty = true
		wakeUI()
	}
}

func captureDesktopScreen(includeZalo bool) (*image.NRGBA, error) {
	if captureDesktopScreenFn != nil {
		return captureDesktopScreenFn(includeZalo)
	}
	return captureVisibleDesktop(includeZalo, captureOSDesktopImage)
}

func captureVisibleDesktop(includeZalo bool, read func() (*image.NRGBA, error)) (*image.NRGBA, error) {
	restore, err := hideWindowsForCapture(includeZalo)
	if err != nil {
		return nil, err
	}
	if restore != nil {
		defer restore()
		time.Sleep(110 * time.Millisecond)
	}
	return read()
}

func scaleImageToRect(src *image.NRGBA, w, h int) *image.NRGBA {
	if src == nil || w < 1 || h < 1 {
		return nil
	}
	b := src.Bounds()
	if b.Dx() == w && b.Dy() == h && b.Min == (image.Point{}) {
		return src
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	for j := 3; j < len(dst.Pix); j += 4 {
		dst.Pix[j] = 255
	}
	return dst
}

func startCrop() { startCropWithMode(screenshotWithZalo) }

func startCropWithMode(withZalo bool) { startScreenshot(withZalo, true) }

func startSidebarCapture() { startScreenshot(false, false) }

func startScreenshot(withZalo, accept bool) {
	// F58p ignores repeat capture requests while the selector is busy.
	if crop != nil || screenLock.open() || renderer == 0 && captureDesktopScreenFn == nil {
		return
	}
	closeMenu()
	dismissSheet()
	origin := newScreenshotOrigin(accept)

	if captureDesktopScreenFn == nil && multiWindowEnabled() && os.Getenv("SDL_VIDEODRIVER") != "dummy" {
		bounds := desktopCaptureBounds()
		if !validDesktopSize(bounds.Size()) {
			notice("Không xác định được kích thước màn hình để chụp")
			return
		}
		pic, err := captureDesktopScreen(withZalo)
		if err != nil {
			notice(desktopCaptureError(err))
		} else if !openDesktopPicker(bounds, pic) {
			notice("Không mở được vùng chụp. Kiểm tra lại bố cục màn hình.")
		} else {
			crop.origin = origin
		}
		return
	}
	fullW, fullH := W, H
	if fullW < 32 || fullH < 32 || fullW*fullH > 8<<20 {
		notice("Hãy thay đổi kích thước cửa sổ")
		return
	}
	area := image.Rect(0, 0, fullW, fullH)
	var pic *image.NRGBA
	osCaptured := false

	// Attempt native OS full-desktop capture on live visible windows (or when test hook is installed).
	if captureDesktopScreenFn != nil || (!windowHidden && os.Getenv("SDL_VIDEODRIVER") != "dummy") {
		if captured, err := captureDesktopScreen(withZalo); err == nil && captured != nil {
			pic = scaleImageToRect(captured, fullW, fullH)
			osCaptured = true
		}
	}

	// A headless test can draw its own framebuffer. In a real session a
	// failed desktop capture must not silently capture the chat instead.
	if pic == nil {
		if captureDesktopScreenFn == nil && !windowHidden && os.Getenv("SDL_VIDEODRIVER") != "dummy" {
			notice("Không chụp được màn hình máy tính")
			return
		}
		if !withZalo {
			notice("Không chụp được màn hình ngoài Zalo")
			return
		}
		if renderer == 0 {
			notice("Không chụp được màn hình")
			return
		}
		scene()
		pic = image.NewNRGBA(image.Rect(0, 0, area.Dx(), area.Dy()))
		r := rr(area.Min.X, area.Min.Y, area.Dx(), area.Dy())
		if api.RenderReadPixels(renderer, &r, rgba32, &pic.Pix[0], int32(pic.Stride)) != 0 {
			notice("Không chụp được cuộc trò chuyện")
			return
		}
		for j := 3; j < len(pic.Pix); j += 4 {
			pic.Pix[j] = 255
		}
	}

	var t *tex
	if renderer != 0 {
		t = &tex{id: makeTexture(area.Dx(), area.Dy()), w: area.Dx(), h: area.Dy(), src: rr(0, 0, area.Dx(), area.Dy())}
		if api.UpdateTexture(t.id, &t.src, &pic.Pix[0], int32(pic.Stride)) != 0 {
			api.DestroyTexture(t.id)
			notice("Không xem được ảnh chụp")
			return
		}
	}

	// Default initial selection highlights the chat pane cleanly while allowing
	// resize/selection anywhere across the full captured frame.
	initStart, initEnd := area.Min, area.Max
	if !osCaptured && navEnd < split() && top < H-composerHeight() {
		initStart = image.Pt(navEnd, top)
		initEnd = image.Pt(split(), H-composerHeight())
	}
	crop = &chatCrop{
		origin:     origin,
		area:       area,
		start:      initStart,
		end:        initEnd,
		pixels:     pic,
		texture:    t,
		osCaptured: osCaptured,
	}
}

func (c *chatCrop) selection() image.Rectangle {
	return image.Rectangle{Min: c.start, Max: c.end}.Canon().Intersect(c.area)
}

func (c *chatCrop) clampPt(x, y int) image.Point {
	return image.Pt(
		max(c.area.Min.X, min(c.area.Max.X, x)),
		max(c.area.Min.Y, min(c.area.Max.Y, y)),
	)
}

func (c *chatCrop) handlePoints(a image.Rectangle) []struct {
	mode cropDragMode
	pt   image.Point
} {
	midX := (a.Min.X + a.Max.X) / 2
	midY := (a.Min.Y + a.Max.Y) / 2
	return []struct {
		mode cropDragMode
		pt   image.Point
	}{
		{cropDragNW, image.Pt(a.Min.X, a.Min.Y)},
		{cropDragNE, image.Pt(a.Max.X, a.Min.Y)},
		{cropDragSW, image.Pt(a.Min.X, a.Max.Y)},
		{cropDragSE, image.Pt(a.Max.X, a.Max.Y)},
		{cropDragN, image.Pt(midX, a.Min.Y)},
		{cropDragS, image.Pt(midX, a.Max.Y)},
		{cropDragW, image.Pt(a.Min.X, midY)},
		{cropDragE, image.Pt(a.Max.X, midY)},
	}
}

func (c *chatCrop) hitHandle(x, y int) cropDragMode {
	a := c.selection()
	if a.Dx() < 4 || a.Dy() < 4 {
		return cropDragNone
	}
	// Check corner and edge midpoint 8x8 handles first (+/- 9px grab radius).
	for _, h := range c.handlePoints(a) {
		if x >= h.pt.X-9 && x <= h.pt.X+9 && y >= h.pt.Y-9 && y <= h.pt.Y+9 {
			return h.mode
		}
	}
	// Also allow grabbing anywhere along the 4 edges (+/- 5px).
	if x >= a.Min.X+9 && x <= a.Max.X-9 {
		if y >= a.Min.Y-5 && y <= a.Min.Y+5 {
			return cropDragN
		}
		if y >= a.Max.Y-5 && y <= a.Max.Y+5 {
			return cropDragS
		}
	}
	if y >= a.Min.Y+9 && y <= a.Max.Y-9 {
		if x >= a.Min.X-5 && x <= a.Min.X+5 {
			return cropDragW
		}
		if x >= a.Max.X-5 && x <= a.Max.X+5 {
			return cropDragE
		}
	}
	return cropDragNone
}

func (c *chatCrop) toolbarButtons() (barRect image.Rectangle, btns []cropBtnSpec) {
	if c.overlay != nil && c.selection().Empty() {
		return image.Rectangle{}, nil
	}
	btns = []cropBtnSpec{
		{id: "tool_rect", icon: "checkbox-square", tooltip: "Vẽ khung chữ nhật (2)", active: c.tool == cropToolRect},
		{id: "tool_arrow", icon: "Arrow_Right_24_Line", tooltip: "Vẽ mũi tên (3)", active: c.tool == cropToolArrow},
		{id: "tool_brush", icon: "Edit_1_24_Line", tooltip: "Vẽ tự do (4)", active: c.tool == cropToolBrush},
		{id: "tool_mosaic", icon: "Check_24_Square", tooltip: "Làm mờ Mosaic (5)", active: c.tool == cropToolMosaic},
		{id: "undo", icon: "undo", tooltip: "Hoàn tác (Ctrl+Z)", disabled: len(c.annotations) == 0, sepAfter: true},
		{id: "copy", icon: "Copy_24_Line", label: "Sao chép", tooltip: "Sao chép ảnh (Ctrl+C)"},
		{id: "save", icon: "Download_24_Line", label: "Lưu ảnh", tooltip: "Lưu PNG (Enter)"},
		{id: "cancel", icon: "Close_24_Line", label: "Hủy", tooltip: "Hủy (Esc)"},
	}
	if online != nil {
		btns = append(btns, cropBtnSpec{id: "share", icon: "Share_24_Line", label: "Chia sẻ", tooltip: "Chuyển tiếp ảnh tới người hoặc nhóm"})
		if c.origin.canSendToMe() {
			label := "Gửi vào " + cloudOfMeDisplayName(online.c)
			btns = append(btns, cropBtnSpec{id: "send2me", icon: cloudOfMeIcon(online.c, false), label: label, tooltip: label})
		}
		if c.origin.canAccept() {
			btns = append(btns, cropBtnSpec{
				id: "accept", icon: "Check_24_Line", label: "Xong", tooltip: "Thêm vào tin nhắn", primary: true,
			})
		}
	}

	const padX, gap, btnH = 8, 6, 32
	barH := 44
	totalW := padX * 2
	for i, b := range btns {
		bw := 32
		if b.label != "" {
			bw = max(72, width(b.label, 12, 1)+38)
		}
		totalW += bw
		if i < len(btns)-1 {
			totalW += gap
			if b.sepAfter {
				totalW += 10
			}
		}
	}

	a := c.selection()
	var barX, barY int
	if !a.Empty() {
		barX = a.Max.X - totalW
		barY = a.Max.Y + 10
	} else {
		barX = (c.area.Min.X + c.area.Max.X - totalW) / 2
		barY = H - 78
	}
	screen := c.focusMonitor()
	if totalW > screen.Dx()-16 {
		// Keep every action reachable when the pointer moves to a narrow
		// portrait monitor. Tooltips remain available in the icon-only bar.
		for i, b := range btns {
			if b.label != "" {
				totalW -= max(72, width(b.label, 12, 1)+38) - 32
				btns[i].label = ""
			}
		}
	}
	barX = max(screen.Min.X+8, min(screen.Max.X-totalW-8, barX))
	if barY+barH > screen.Max.Y-8 {
		barY = a.Min.Y - barH - 10
	}
	barY = max(screen.Min.Y+8, min(barY, screen.Max.Y-barH-8))
	barRect = image.Rect(barX, barY, barX+totalW, barY+barH)

	cx := barX + padX
	by := barY + (barH-btnH)/2
	for i := range btns {
		bw := 32
		if btns[i].label != "" {
			bw = max(72, width(btns[i].label, 12, 1)+38)
		}
		btns[i].rect = image.Rect(cx, by, cx+bw, by+btnH)
		cx += bw + gap
		if btns[i].sepAfter {
			cx += 10
		}
	}
	return barRect, btns
}

func (c *chatCrop) drawAnnotationLive(an cropAnnotation) {
	col := uint32(an.col.R)<<16 | uint32(an.col.G)<<8 | uint32(an.col.B)
	switch an.kind {
	case cropToolRect:
		r := image.Rectangle{Min: an.start, Max: an.end}.Canon()
		if r.Dx() < 2 || r.Dy() < 2 {
			return
		}
		fill(r.Min.X, r.Min.Y, r.Dx(), 2, col)
		fill(r.Min.X, r.Max.Y-2, r.Dx(), 2, col)
		fill(r.Min.X, r.Min.Y, 2, r.Dy(), col)
		fill(r.Max.X-2, r.Min.Y, 2, r.Dy(), col)
	case cropToolArrow:
		drawScreenLine(an.start, an.end, 3, col)
		ang := math.Atan2(float64(an.end.Y-an.start.Y), float64(an.end.X-an.start.X))
		const headLen = 14.0
		p1 := image.Pt(an.end.X-int(headLen*math.Cos(ang-0.5)), an.end.Y-int(headLen*math.Sin(ang-0.5)))
		p2 := image.Pt(an.end.X-int(headLen*math.Cos(ang+0.5)), an.end.Y-int(headLen*math.Sin(ang+0.5)))
		drawScreenLine(an.end, p1, 3, col)
		drawScreenLine(an.end, p2, 3, col)
	case cropToolBrush:
		for i := 1; i < len(an.points); i++ {
			drawScreenLine(an.points[i-1], an.points[i], 3, col)
		}
	case cropToolMosaic:
		r := image.Rectangle{Min: an.start, Max: an.end}.Canon().Intersect(c.area)
		if r.Dx() < 2 || r.Dy() < 2 || c.pixels == nil {
			return
		}
		const block = 10
		for by := r.Min.Y; by < r.Max.Y; by += block {
			bh := min(block, r.Max.Y-by)
			for bx := r.Min.X; bx < r.Max.X; bx += block {
				bw := min(block, r.Max.X-bx)
				avg := avgBlockColor(c.pixels, bx-c.area.Min.X, by-c.area.Min.Y, bw, bh)
				fill(bx, by, bw, bh, uint32(avg.R)<<16|uint32(avg.G)<<8|uint32(avg.B))
			}
		}
	}
}

func drawScreenLine(p0, p1 image.Point, thickness int, col uint32) {
	dx := p1.X - p0.X
	dy := p1.Y - p0.Y
	steps := max(1, max(absInt(dx), absInt(dy)))
	half := thickness / 2
	for i := 0; i <= steps; i++ {
		x := p0.X + dx*i/steps
		y := p0.Y + dy*i/steps
		fill(x-half, y-half, thickness, thickness, col)
	}
}

func avgBlockColor(im *image.NRGBA, x0, y0, w, h int) color.NRGBA {
	b := im.Bounds()
	var sr, sg, sb, n int
	for y := y0; y < y0+h; y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := x0; x < x0+w; x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			c := im.NRGBAAt(x, y)
			sr += int(c.R)
			sg += int(c.G)
			sb += int(c.B)
			n++
		}
	}
	if n == 0 {
		return color.NRGBA{R: 128, G: 128, B: 128, A: 255}
	}
	return color.NRGBA{R: uint8(sr / n), G: uint8(sg / n), B: uint8(sb / n), A: 255}
}

func (c *chatCrop) draw() {
	r := c.area
	if c.texture != nil {
		drawPreview(c.texture, r.Min.X, r.Min.Y, r.Dx(), r.Dy())
	}
	c.drawDesktopTiles(r)
	tint(0, 0, W, H, 0x06111f, 152)
	a := c.selection()
	if !a.Empty() && (c.texture != nil || len(c.tiles) != 0) {
		if c.texture != nil {
			src := rr(a.Min.X-r.Min.X, a.Min.Y-r.Min.Y, a.Dx(), a.Dy())
			dest := rr(a.Min.X, a.Min.Y, a.Dx(), a.Dy())
			check(api.RenderCopy(renderer, c.texture.id, &src, &dest))
		}
		c.drawDesktopTiles(a)

		// Live annotations clipped to selection interior
		clip(a.Min.X, a.Min.Y, a.Dx(), a.Dy())
		for _, an := range c.annotations {
			c.drawAnnotationLive(an)
		}
		if c.activeAnnot != nil {
			c.drawAnnotationLive(*c.activeAnnot)
		}
		unclip()

		// Zalo PC capture frame: 2px accent border + 8 interactive corner/edge handles
		fill(a.Min.X-2, a.Min.Y-2, a.Dx()+4, 2, theme.accent)
		fill(a.Min.X-2, a.Max.Y, a.Dx()+4, 2, theme.accent)
		fill(a.Min.X-2, a.Min.Y, 2, a.Dy(), theme.accent)
		fill(a.Max.X, a.Min.Y, 2, a.Dy(), theme.accent)
		for _, h := range c.handlePoints(a) {
			outer, inner := uint32(theme.accent), uint32(white)
			sz := 8
			if c.hoverHandle == h.mode {
				sz = 10
				inner = 0xdbeafe
			}
			half := sz / 2
			fill(h.pt.X-half, h.pt.Y-half, sz, sz, outer)
			fill(h.pt.X-half+1, h.pt.Y-half+1, sz-2, sz-2, inner)
		}

		// Dimension pill above top-left corner of selection
		dimLabel := fmt.Sprintf("%d × %d px", a.Dx(), a.Dy())
		dimW := width(dimLabel, 12, 1) + 16
		dimX := max(8, min(W-dimW-8, a.Min.X))
		dimY := a.Min.Y - 28
		if dimY < 8 {
			dimY = a.Min.Y + 6
		}
		tint(dimX, dimY, dimW, 22, 0x14171c, 215)
		center(dimX+dimW/2, dimY+11, 12, dimLabel, white, 1)
	}

	// Top guidance strip
	hint := fmt.Sprintf("Kéo góc/cạnh để chỉnh  ·  Ctrl+C: Sao chép  ·  Enter: Lưu  ·  Esc: Hủy  (%d × %d)", a.Dx(), a.Dy())
	if a.Empty() {
		hint = "Kéo để chọn vùng chụp  ·  Esc để hủy"
		if i := c.monitorAt(c.pointer); i >= 0 {
			hint = fmt.Sprintf("Kéo để chọn vùng  ·  Nhấp để chọn màn hình %d  ·  Esc để hủy", i+1)
		}
	}
	screen := c.focusMonitor()
	hintW := min(screen.Dx()-24, width(hint, 13, 1)+28)
	cx := (screen.Min.X + screen.Max.X) / 2
	boxAlpha(cx-hintW/2, screen.Min.Y+10, hintW, 28, 6, 0x14171c, 215)
	center(cx, screen.Min.Y+24, 13, trim(hint, hintW-16, 13, 1), white, 1)
	if c.overlay != nil && a.Empty() {
		return
	}

	// Floating toolbar with annotation tools, Copy, Save, Cancel, Send
	barRect, btns := c.toolbarButtons()
	box(barRect.Min.X-1, barRect.Min.Y-1, barRect.Dx()+2, barRect.Dy()+2, 8, theme.line)
	box(barRect.Min.X, barRect.Min.Y, barRect.Dx(), barRect.Dy(), 7, theme.bg)
	for _, btn := range btns {
		bg, fg := theme.tile, theme.fg
		if btn.primary {
			bg, fg = theme.accent, white
		} else if btn.active {
			bg, fg = theme.btnTonal, theme.accent
			if bg == 0 {
				bg = theme.accent
				fg = white
			}
		} else if !btn.disabled && c.hoverBtnID == btn.id {
			bg = theme.hover
		}
		if btn.disabled {
			fg = theme.soft
		}
		box(btn.rect.Min.X, btn.rect.Min.Y, btn.rect.Dx(), btn.rect.Dy(), 5, bg)
		cy := btn.rect.Min.Y + btn.rect.Dy()/2
		if btn.label == "" {
			ico(btn.icon, btn.rect.Min.X+btn.rect.Dx()/2, cy, 16, fg)
		} else {
			ico(btn.icon, btn.rect.Min.X+16, cy, 15, fg)
			str(btn.rect.Min.X+28, cy, 12, btn.label, fg, 1)
		}
		if btn.sepAfter {
			fill(btn.rect.Max.X+7, barRect.Min.Y+10, 1, barRect.Dy()-20, theme.line)
		}
	}

	// Hover tooltip above/below crop toolbar
	if c.hoverTip != "" && !c.hoverTipRect.Empty() {
		tw := width(c.hoverTip, 12, 0) + 14
		th := 24
		tx := max(6, min(W-tw-6, (c.hoverTipRect.Min.X+c.hoverTipRect.Max.X)/2-tw/2))
		ty := c.hoverTipRect.Min.Y - th - 6
		if ty < 42 {
			ty = c.hoverTipRect.Max.Y + 6
		}
		box(tx, ty, tw, th, 4, 0x1b1d20)
		center(tx+tw/2, ty+th/2, 12, c.hoverTip, white, 0)
	}
}

func (c *chatCrop) click(x, y int) {
	pt := image.Pt(x, y)
	barRect, btns := c.toolbarButtons()
	if pt.In(barRect) {
		for _, btn := range btns {
			if !pt.In(btn.rect) {
				continue
			}
			if btn.disabled {
				return
			}
			switch btn.id {
			case "tool_rect":
				c.toggleTool(cropToolRect)
			case "tool_arrow":
				c.toggleTool(cropToolArrow)
			case "tool_brush":
				c.toggleTool(cropToolBrush)
			case "tool_mosaic":
				c.toggleTool(cropToolMosaic)
			case "undo":
				c.undoAnnotation()
			case "copy":
				_ = c.copyToClipboard()
			case "save":
				c.save()
			case "cancel":
				closeCrop()
			case "share":
				c.forwardScreenshot()
			case "send2me":
				c.sendScreenshotToMe()
			case "accept":
				c.acceptScreenshot()
			}
			return
		}
		return
	}

	// 1. Interactive corner/edge resize handles
	if hm := c.hitHandle(x, y); hm != cropDragNone {
		c.dragging = true
		c.dragMode = hm
		c.moveOrigin = pt
		c.moveOrigRect = c.selection()
		return
	}

	// 2. Interior of existing selection: draw annotation (when tool active) OR drag to move selection!
	sel := c.selection()
	if !sel.Empty() && pt.In(sel) {
		if c.tool != cropToolSelect {
			c.dragging = true
			c.dragMode = cropDragAnnot
			c.activeAnnot = &cropAnnotation{
				kind:   c.tool,
				start:  pt,
				end:    pt,
				points: []image.Point{pt},
				col:    color.NRGBA{R: 229, G: 57, B: 53, A: 255},
			}
			return
		}
		c.dragging = true
		c.dragMode = cropDragMove
		c.moveOrigin = pt
		c.moveOrigRect = sel
		return
	}

	// 3. Outside selection inside capture area: start fresh selection drag
	if pt.In(c.area) {
		c.start, c.end = pt, pt
		c.hasTip = false
		c.dragging = true
		c.dragMode = cropDragNew
		c.annotations = nil
		c.activeAnnot = nil
	}
}

// The native screenshot process emits forward_screencap. The renderer opens
// SHARE_MSG_COMPOSE for the captured image (compact-app-pc.pretty.js:211301).
// The capture stays in memory, and recipients receive only the selected area.
func (c *chatCrop) forwardScreenshot() {
	if c == nil || crop != c || groups == nil || online == nil {
		return
	}
	if c.origin.owner != nil && !c.origin.validWindow() {
		return
	}
	src := c.origin.thread
	if c.origin.owner == nil {
		src = activeComposerThreadID()
	}
	if src != "" && (blockSharingActive(src) || !chatAccess(src)) {
		notice("Không thể chia sẻ từ hội thoại này")
		return
	}
	im, data := c.selectedPNG()
	if im == nil {
		return
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	thumb := scaleImageToRect(im, max(1, w*96/max(w, h)), max(1, h*96/max(w, h)))
	if thumb != im {
		clear(im.Pix)
	}
	closeCrop()
	p := &forwardDialog{src: src, items: []inbox.Message{{Text: "Ảnh chụp màn hình"}}, capture: &forwardCapture{
		png: data, thumb: thumb, w: w, h: h,
	}}
	c.origin.inComposer(p.open)
	if p.owner == nil {
		clear(data)
		clear(thumb.Pix)
	} else {
		c.origin.refocus()
	}
}

func (c *chatCrop) toggleTool(t cropToolKind) {
	if c.tool == t {
		c.tool = cropToolSelect
	} else {
		c.tool = t
	}
}

func (c *chatCrop) undoAnnotation() bool {
	if c == nil || len(c.annotations) == 0 {
		return false
	}
	c.annotations = c.annotations[:len(c.annotations)-1]
	return true
}

func (c *chatCrop) motion(x, y int, leftDown bool) bool {
	if c == nil {
		return false
	}
	if !leftDown {
		if c.dragging {
			c.mouseUp(x, y)
			return true
		}
		prevBtn, prevHandle := c.hoverBtnID, c.hoverHandle
		c.hoverBtnID, c.hoverHandle, c.hoverTip, c.hoverTipRect = "", cropDragNone, "", image.Rectangle{}
		pt := image.Pt(x, y)
		barRect, btns := c.toolbarButtons()
		if pt.In(barRect) {
			for _, btn := range btns {
				if pt.In(btn.rect) {
					c.hoverBtnID = btn.id
					c.hoverTip = btn.tooltip
					c.hoverTipRect = btn.rect
					break
				}
			}
		} else {
			c.hoverHandle = c.hitHandle(x, y)
		}
		return c.hoverBtnID != prevBtn || c.hoverHandle != prevHandle
	}

	if !c.dragging {
		return false
	}
	clamped := c.clampPt(x, y)
	switch c.dragMode {
	case cropDragNew, cropDragNone:
		c.end = clamped
		return true
	case cropDragMove:
		dx := x - c.moveOrigin.X
		dy := y - c.moveOrigin.Y
		w, h := c.moveOrigRect.Dx(), c.moveOrigRect.Dy()
		nx := max(c.area.Min.X, min(c.area.Max.X-w, c.moveOrigRect.Min.X+dx))
		ny := max(c.area.Min.Y, min(c.area.Max.Y-h, c.moveOrigRect.Min.Y+dy))
		c.start = image.Pt(nx, ny)
		c.end = image.Pt(nx+w, ny+h)
		return true
	case cropDragNW:
		c.start = clamped
		c.end = c.moveOrigRect.Max
		return true
	case cropDragNE:
		c.start = image.Pt(c.moveOrigRect.Min.X, clamped.Y)
		c.end = image.Pt(clamped.X, c.moveOrigRect.Max.Y)
		return true
	case cropDragSW:
		c.start = image.Pt(clamped.X, c.moveOrigRect.Min.Y)
		c.end = image.Pt(c.moveOrigRect.Max.X, clamped.Y)
		return true
	case cropDragSE:
		c.start = c.moveOrigRect.Min
		c.end = clamped
		return true
	case cropDragN:
		c.start = image.Pt(c.moveOrigRect.Min.X, clamped.Y)
		c.end = c.moveOrigRect.Max
		return true
	case cropDragS:
		c.start = c.moveOrigRect.Min
		c.end = image.Pt(c.moveOrigRect.Max.X, clamped.Y)
		return true
	case cropDragW:
		c.start = image.Pt(clamped.X, c.moveOrigRect.Min.Y)
		c.end = c.moveOrigRect.Max
		return true
	case cropDragE:
		c.start = c.moveOrigRect.Min
		c.end = image.Pt(clamped.X, c.moveOrigRect.Max.Y)
		return true
	case cropDragAnnot:
		if c.activeAnnot != nil {
			sel := c.selection()
			ap := image.Pt(
				max(sel.Min.X, min(sel.Max.X, x)),
				max(sel.Min.Y, min(sel.Max.Y, y)),
			)
			c.activeAnnot.end = ap
			if c.activeAnnot.kind == cropToolBrush {
				c.activeAnnot.points = append(c.activeAnnot.points, ap)
			}
			return true
		}
	}
	return false
}

func (c *chatCrop) mouseUp(x, y int) bool {
	if c == nil || !c.dragging {
		return false
	}
	// SDL can coalesce the final motion packet under load. Use the
	// release coordinates even if the previous packet was on another display.
	if c.dragMode != cropDragNew && (c.activeAnnot == nil || c.activeAnnot.end != image.Pt(x, y)) {
		c.motion(x, y, true)
	}
	if c.dragMode == cropDragAnnot && c.activeAnnot != nil {
		an := *c.activeAnnot
		c.activeAnnot = nil
		valid := an.start != an.end || len(an.points) > 1
		if valid {
			c.annotations = append(c.annotations, an)
		}
	} else if c.dragMode == cropDragNew {
		c.end = c.clampPt(x, y)
		if c.overlay != nil && c.start == c.end {
			c.selectMonitor(c.monitorAt(c.start))
		}
	}
	// Canonicalize start/end after move or resize so handles stay consistent.
	sel := c.selection()
	if !sel.Empty() {
		if c.dragMode != cropDragAnnot {
			c.selectionTip = image.Pt(max(sel.Min.X, min(sel.Max.X-1, x)), max(sel.Min.Y, min(sel.Max.Y-1, y)))
			c.hasTip = true
		}
		c.start, c.end = sel.Min, sel.Max
	}
	c.dragging = false
	c.dragMode = cropDragNone
	return true
}

func (c *chatCrop) keyWithMods(code int, ctrl, shift bool) bool {
	if c == nil {
		return false
	}
	if ctrl {
		if c.overlay != nil && code >= '1' && code <= '9' {
			if !c.dragging && len(c.annotations) == 0 {
				c.selectMonitor(code - '1')
			}
			return true
		}
		switch code {
		case 'c', 'C':
			_ = c.copyToClipboard()
			return true
		case 'z', 'Z':
			c.undoAnnotation()
			return true
		}
	}
	switch code {
	case 27:
		closeCrop()
		return true
	case 13:
		c.save()
		return true
	case '1':
		c.tool = cropToolSelect
		return true
	case '2':
		c.toggleTool(cropToolRect)
		return true
	case '3':
		c.toggleTool(cropToolArrow)
		return true
	case '4':
		c.toggleTool(cropToolBrush)
		return true
	case '5':
		c.toggleTool(cropToolMosaic)
		return true
	}
	return true
}

// Cross-wave event helpers for events.go (6C-3).
func cropMotion(x, y int, leftDown bool) bool {
	if crop == nil {
		return false
	}
	return crop.motion(x, y, leftDown)
}

func cropMouseUp(x, y int) bool {
	if crop == nil {
		return false
	}
	return crop.mouseUp(x, y)
}

func cropKeyWithMods(code int, ctrl, shift bool) bool {
	if crop == nil {
		return false
	}
	return crop.keyWithMods(code, ctrl, shift)
}

func rasterLineNRGBA(im *image.NRGBA, p0, p1 image.Point, thickness int, col color.NRGBA) {
	b := im.Bounds()
	dx, dy := p1.X-p0.X, p1.Y-p0.Y
	steps := max(1, max(absInt(dx), absInt(dy)))
	half := thickness / 2
	for i := 0; i <= steps; i++ {
		cx := p0.X + dx*i/steps
		cy := p0.Y + dy*i/steps
		for oy := -half; oy < thickness-half; oy++ {
			for ox := -half; ox < thickness-half; ox++ {
				px, py := cx+ox, cy+oy
				if px >= b.Min.X && px < b.Max.X && py >= b.Min.Y && py < b.Max.Y {
					im.SetNRGBA(px, py, col)
				}
			}
		}
	}
}

func (c *chatCrop) compositeSelection() (*image.NRGBA, error) {
	if c == nil || c.pixels == nil {
		return nil, errors.New("no captured pixels")
	}
	a := c.selection()
	if a.Dx() < 4 || a.Dy() < 4 {
		return nil, errCropTooSmall
	}
	sub := c.pixels.SubImage(a.Sub(c.area.Min))
	out := image.NewNRGBA(image.Rect(0, 0, a.Dx(), a.Dy()))
	draw.Draw(out, out.Bounds(), sub, sub.Bounds().Min, draw.Src)
	if len(c.annotations) == 0 {
		return out, nil
	}
	for _, an := range c.annotations {
		switch an.kind {
		case cropToolRect:
			r := image.Rectangle{Min: an.start.Sub(a.Min), Max: an.end.Sub(a.Min)}.Canon().Intersect(out.Bounds())
			if r.Dx() < 2 || r.Dy() < 2 {
				continue
			}
			rasterLineNRGBA(out, image.Pt(r.Min.X, r.Min.Y), image.Pt(r.Max.X-1, r.Min.Y), 2, an.col)
			rasterLineNRGBA(out, image.Pt(r.Min.X, r.Max.Y-1), image.Pt(r.Max.X-1, r.Max.Y-1), 2, an.col)
			rasterLineNRGBA(out, image.Pt(r.Min.X, r.Min.Y), image.Pt(r.Min.X, r.Max.Y-1), 2, an.col)
			rasterLineNRGBA(out, image.Pt(r.Max.X-1, r.Min.Y), image.Pt(r.Max.X-1, r.Max.Y-1), 2, an.col)
		case cropToolArrow:
			p0, p1 := an.start.Sub(a.Min), an.end.Sub(a.Min)
			rasterLineNRGBA(out, p0, p1, 3, an.col)
			ang := math.Atan2(float64(p1.Y-p0.Y), float64(p1.X-p0.X))
			const headLen = 14.0
			h1 := image.Pt(p1.X-int(headLen*math.Cos(ang-0.5)), p1.Y-int(headLen*math.Sin(ang-0.5)))
			h2 := image.Pt(p1.X-int(headLen*math.Cos(ang+0.5)), p1.Y-int(headLen*math.Sin(ang+0.5)))
			rasterLineNRGBA(out, p1, h1, 3, an.col)
			rasterLineNRGBA(out, p1, h2, 3, an.col)
		case cropToolBrush:
			for i := 1; i < len(an.points); i++ {
				rasterLineNRGBA(out, an.points[i-1].Sub(a.Min), an.points[i].Sub(a.Min), 3, an.col)
			}
		case cropToolMosaic:
			r := image.Rectangle{Min: an.start.Sub(a.Min), Max: an.end.Sub(a.Min)}.Canon().Intersect(out.Bounds())
			const block = 10
			for by := r.Min.Y; by < r.Max.Y; by += block {
				bh := min(block, r.Max.Y-by)
				for bx := r.Min.X; bx < r.Max.X; bx += block {
					bw := min(block, r.Max.X-bx)
					avg := avgBlockColor(out, bx, by, bw, bh)
					for y := by; y < by+bh; y++ {
						for x := bx; x < bx+bw; x++ {
							out.SetNRGBA(x, y, avg)
						}
					}
				}
			}
		}
	}
	return out, nil
}

func (c *chatCrop) copyToClipboard() error {
	im, err := c.compositeSelection()
	if err != nil {
		if errors.Is(err, errCropTooSmall) {
			notice("Chọn vùng ảnh lớn hơn")
		} else {
			notice("Không sao chép được ảnh")
		}
		return err
	}
	fn := copyNRGBAToOSClipboard
	if copyCropPixelsFn != nil {
		fn = copyCropPixelsFn
	}
	if err := fn(im); err != nil {
		notice("Không sao chép được ảnh vào bộ nhớ tạm")
		return err
	}
	closeCrop()
	notice("Đã sao chép ảnh vào bộ nhớ tạm")
	return nil
}

func (c *chatCrop) save() {
	home, e := os.UserHomeDir()
	if e != nil {
		notice("Không tìm thấy thư mục ảnh")
		return
	}
	folder := filepath.Join(home, "Pictures", "ZaloGo")
	path, err := c.saveTo(folder)
	if err != nil {
		if errors.Is(err, errCropTooSmall) {
			notice("Chọn vùng ảnh lớn hơn")
		} else {
			notice("Không lưu được ảnh")
		}
		return
	}
	notice("Đã lưu trong Pictures/ZaloGo · " + filepath.Base(path))
}

var errCropTooSmall = errors.New("crop selection too small")

func (c *chatCrop) saveTo(folder string) (string, error) {
	im, err := c.compositeSelection()
	if err != nil {
		return "", err
	}
	path, err := writeCrop(folder, im)
	if err != nil {
		return "", err
	}
	closeCrop()
	return path, nil
}

func writeCrop(dir string, img image.Image) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "Zalo-"+time.Now().Format("20060102-150405")+"-*.png")
	if err != nil {
		return "", err
	}
	err = png.Encode(f, img)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
