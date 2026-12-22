package main

import (
	"bytes"
	"encoding/binary"
	"hash/fnv"
	"image"
	"image/color"
	"image/png"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	notifCardLogW = 350
	notifCardLogH = 80
	notifCardLogR = 4
	notifPadL     = 8
	notifPadT     = 6
	notifPadR     = 8
	notifPadB     = 12
	notifCanvasW  = notifCardLogW + notifPadL + notifPadR // 366
	notifCanvasH  = notifCardLogH + notifPadT + notifPadB // 98
	notifAvatarSz = 52
	notifStripeW  = 4

	notifAutoDismissDuration = 4500 * time.Millisecond
	notifMinResumeDuration   = 1500 * time.Millisecond
)

type notifAvatarKind uint8

const (
	notifAvatarInitials notifAvatarKind = iota
	notifAvatarPhoto
	notifAvatarZaloLogo
	notifAvatarStranger
)

type notifRenderSpec struct {
	Title        string
	TitlePrefix  string // e.g. "Quan trọng - " or "Khẩn cấp - " in #db342e
	Body         string
	LabelColor   uint32 // optional 4x80 left stripe RGB (0 = none)
	Avatar       *image.NRGBA
	AvatarKind   notifAvatarKind
	AvatarKey    string // deterministic key for 6-color initials fallback
	Dark         bool
	CloseHovered bool
	Scale        float64 // monitor DPI scale (1.0, 1.25, 1.5, 2.0, ...)
}

type notifMetrics struct {
	scale    float64
	canvasW  int
	canvasH  int
	cardX    int
	cardY    int
	cardW    int
	cardH    int
	cardR    float64
	padL     int
	padT     int
	margin   int
	closeVis image.Rectangle
	closeHit image.Rectangle
	cardHit  image.Rectangle
}

func sanitizeNotifScale(s float64) float64 {
	if math.IsNaN(s) || math.IsInf(s, 0) || s < 1.0 {
		return 1.0
	}
	if s > 3.0 {
		return 3.0
	}
	return s
}

func scaleNotifInt(v int, s float64) int {
	return max(1, int(math.Round(float64(v)*s)))
}

func computeNotifMetrics(scale float64) notifMetrics {
	s := sanitizeNotifScale(scale)
	sc := func(v int) int { return int(math.Round(float64(v) * s)) }
	padL := sc(notifPadL)
	padT := sc(notifPadT)
	padR := sc(notifPadR)
	padB := sc(notifPadB)
	cardW := sc(notifCardLogW)
	cardH := sc(notifCardLogH)
	canvasW := padL + cardW + padR
	canvasH := padT + cardH + padB
	closeVisX := padL + cardW - sc(22)
	closeVisY := padT + sc(2)
	closeVisSz := sc(20)
	closeHitX := padL + cardW - sc(24)
	closeHitY := padT
	closeHitSz := sc(24)
	return notifMetrics{
		scale:    s,
		canvasW:  canvasW,
		canvasH:  canvasH,
		cardX:    padL,
		cardY:    padT,
		cardW:    cardW,
		cardH:    cardH,
		cardR:    float64(notifCardLogR) * s,
		padL:     padL,
		padT:     padT,
		margin:   sc(pcNotifMargin),
		closeVis: image.Rect(closeVisX, closeVisY, closeVisX+closeVisSz, closeVisY+closeVisSz),
		closeHit: image.Rect(closeHitX, closeHitY, closeHitX+closeHitSz, closeHitY+closeHitSz),
		cardHit:  image.Rect(padL, padT, padL+cardW, padT+cardH),
	}
}

// notifPopupTimer implements the pure hover-to-pause auto-dismiss timer state
// machine shared by the Win32 layered popup and unit tests.
type notifPopupTimer struct {
	visible     bool
	hovering    bool
	noAutoClose bool
	dismissAt   time.Time
	remaining   time.Duration
}

func (t *notifPopupTimer) Show(now time.Time, noAutoClose bool) (startTimer bool, delay time.Duration) {
	t.visible = true
	t.noAutoClose = noAutoClose
	if noAutoClose {
		t.remaining = 0
		t.dismissAt = time.Time{}
		return false, 0
	}
	t.remaining = notifAutoDismissDuration
	if t.hovering {
		t.dismissAt = time.Time{}
		return false, 0
	}
	t.dismissAt = now.Add(notifAutoDismissDuration)
	return true, notifAutoDismissDuration
}

func (t *notifPopupTimer) HoverEnter(now time.Time) (killTimer bool) {
	if !t.visible || t.hovering {
		return false
	}
	t.hovering = true
	if t.noAutoClose {
		return false
	}
	rem := notifAutoDismissDuration
	if !t.dismissAt.IsZero() {
		rem = t.dismissAt.Sub(now)
	}
	if rem < notifMinResumeDuration {
		rem = notifMinResumeDuration
	}
	t.remaining = rem
	t.dismissAt = time.Time{}
	return true
}

func (t *notifPopupTimer) HoverLeave(now time.Time) (startTimer bool, delay time.Duration) {
	if !t.hovering {
		return false, 0
	}
	t.hovering = false
	if !t.visible || t.noAutoClose {
		return false, 0
	}
	rem := t.remaining
	if rem < notifMinResumeDuration {
		rem = notifMinResumeDuration
	}
	t.remaining = rem
	t.dismissAt = now.Add(rem)
	return true, rem
}

func (t *notifPopupTimer) Hide() {
	t.visible = false
	t.hovering = false
	t.noAutoClose = false
	t.dismissAt = time.Time{}
	t.remaining = 0
}

// 6-color deterministic initials avatar palette matching Real Zalo PC.
var notifFallbackPalette = [6]uint32{
	0x0066ff,
	0x0fc3ff,
	0x37b361,
	0xeb5e00,
	0x5a2db4,
	0xf31bc8,
}

func notifFallbackColor(key string) uint32 {
	id := strings.TrimSpace(key)
	id = strings.TrimPrefix(id, "u:")
	id = strings.TrimPrefix(id, "g:")
	id = strings.TrimPrefix(id, "u")
	id = strings.TrimPrefix(id, "g")
	if id == "" {
		return notifFallbackPalette[0]
	}
	if strings.Trim(id, "0123456789") == "" {
		tail := id
		if len(tail) > 4 {
			tail = tail[len(tail)-4:]
		}
		if n, err := strconv.Atoi(tail); err == nil {
			return notifFallbackPalette[n%len(notifFallbackPalette)]
		}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return notifFallbackPalette[int(h.Sum32())%len(notifFallbackPalette)]
}

var (
	notifShadowMu    sync.Mutex
	notifShadowCache = map[int][]uint8{}

	notifAssetOnce     sync.Once
	notifZaloLogoImg   *image.NRGBA
	notifStrangerImg   *image.NRGBA
	notifScaledAssetMu sync.Mutex
	notifScaledAssets  = map[uint64]*image.NRGBA{}

	notifFontMu      sync.Mutex
	notifFontRegular *opentype.Font
	notifFontSemi    *opentype.Font
	notifFaces       = map[[2]int]font.Face{}
)

func loadNotifEmbeddedPNG(path string) *image.NRGBA {
	raw, err := files.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	xdraw.Copy(dst, image.Point{}, src, b, xdraw.Src, nil)
	return dst
}

func notifBuiltinAvatar(kind notifAvatarKind, dim int) *image.NRGBA {
	notifAssetOnce.Do(func() {
		notifZaloLogoImg = loadNotifEmbeddedPNG("assets/pc/avatar_zalo.png")
		notifStrangerImg = loadNotifEmbeddedPNG("assets/pc/avatar_stranger_notif.png")
		if notifZaloLogoImg == nil {
			notifZaloLogoImg = loadNotifEmbeddedPNG("assets/app.png")
		}
		if notifStrangerImg == nil {
			notifStrangerImg = loadNotifEmbeddedPNG("assets/heart.png")
		}
	})
	var base *image.NRGBA
	switch kind {
	case notifAvatarZaloLogo:
		base = notifZaloLogoImg
	case notifAvatarStranger:
		base = notifStrangerImg
	default:
		return nil
	}
	if base == nil || dim <= 0 {
		return nil
	}
	cacheKey := uint64(kind)<<32 | uint64(dim)
	notifScaledAssetMu.Lock()
	defer notifScaledAssetMu.Unlock()
	if im, ok := notifScaledAssets[cacheKey]; ok {
		return im
	}
	if len(notifScaledAssets) >= 16 {
		clear(notifScaledAssets)
	}
	scaled := scaleNRGBASquare(base, dim)
	notifScaledAssets[cacheKey] = scaled
	return scaled
}

func parseNotifFont(name string) *opentype.Font {
	raw, err := files.ReadFile("assets/" + name)
	if err != nil || len(raw) < 12 {
		ft, _ := parseFont(name)
		return ft
	}
	n := int(binary.BigEndian.Uint16(raw[4:6]))
	hdrLen := 12 + 16*n
	if hdrLen <= len(raw) && n > 1 {
		cp := make([]byte, len(raw))
		copy(cp, raw)
		tags := make([][16]byte, n)
		for i := range tags {
			copy(tags[i][:], cp[12+16*i:])
		}
		sort.Slice(tags, func(i, j int) bool { return bytes.Compare(tags[i][:4], tags[j][:4]) < 0 })
		for i := range tags {
			copy(cp[12+16*i:], tags[i][:])
		}
		raw = cp
	}
	ft, err := opentype.Parse(raw)
	if err != nil {
		return nil
	}
	return ft
}

func getNotifFontFace(semibold bool, px int) font.Face {
	if px < 8 {
		px = 8
	}
	style := 0
	if semibold {
		style = 1
	}
	k := [2]int{style, px}
	if f := notifFaces[k]; f != nil {
		return f
	}
	if notifFontRegular == nil {
		notifFontRegular = parseNotifFont("Zalo-Segoe-UI.ttf")
	}
	if notifFontSemi == nil {
		notifFontSemi = parseNotifFont("Zalo-Segoe-UI-Semibold.ttf")
		if notifFontSemi == nil {
			notifFontSemi = notifFontRegular
		}
	}
	ft := notifFontRegular
	if semibold && notifFontSemi != nil {
		ft = notifFontSemi
	}
	if ft == nil {
		return nil
	}
	f := newSFNTFace(ft, px, 72, font.HintingFull, 0.2)
	if len(notifFaces) >= 24 {
		clear(notifFaces)
	}
	notifFaces[k] = f
	return f
}

// notifShadowMask returns a cached 2-pass separable box-blur shadow alpha mask
// for the fixed 350x80 card at the requested DPI scale (<= 40 KB per DPI).
func notifShadowMask(m notifMetrics) []uint8 {
	pct := int(math.Round(m.scale * 100))
	notifShadowMu.Lock()
	if cached, ok := notifShadowCache[pct]; ok && len(cached) == m.canvasW*m.canvasH {
		notifShadowMu.Unlock()
		return cached
	}
	notifShadowMu.Unlock()

	w, h := m.canvasW, m.canvasH
	mask := make([]uint8, w*h)
	offY := int(math.Round(4.0 * m.scale))
	sx0 := m.cardX
	sy0 := m.cardY + offY
	for y := 0; y < m.cardH; y++ {
		py := sy0 + y
		if py < 0 || py >= h {
			continue
		}
		for x := 0; x < m.cardW; x++ {
			px := sx0 + x
			if px < 0 || px >= w {
				continue
			}
			mask[py*w+px] = cornerRectAlphaAt(x, y, m.cardW, m.cardH, m.cardR)
		}
	}
	rad := max(2, int(math.Round(4.0*m.scale)))
	tmp := make([]uint8, w*h)
	for range 2 {
		boxBlurH(mask, tmp, w, h, rad)
		boxBlurV(tmp, mask, w, h, rad)
	}

	notifShadowMu.Lock()
	if len(notifShadowCache) >= 8 {
		clear(notifShadowCache)
	}
	notifShadowCache[pct] = mask
	notifShadowMu.Unlock()
	return mask
}

func boxBlurH(src, dst []uint8, w, h, rad int) {
	span := 2*rad + 1
	for y := 0; y < h; y++ {
		row := y * w
		var sum int
		for dx := -rad; dx <= rad; dx++ {
			x := min(max(dx, 0), w-1)
			sum += int(src[row+x])
		}
		for x := 0; x < w; x++ {
			dst[row+x] = uint8(sum / span)
			rem := max(x-rad, 0)
			add := min(x+rad+1, w-1)
			sum += int(src[row+add]) - int(src[row+rem])
		}
	}
}

func boxBlurV(src, dst []uint8, w, h, rad int) {
	span := 2*rad + 1
	for x := 0; x < w; x++ {
		var sum int
		for dy := -rad; dy <= rad; dy++ {
			y := min(max(dy, 0), h-1)
			sum += int(src[y*w+x])
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = uint8(sum / span)
			rem := max(y-rad, 0)
			add := min(y+rad+1, h-1)
			sum += int(src[add*w+x]) - int(src[rem*w+x])
		}
	}
}

// blendNRGBAOver composites straight-alpha color (r, g, b, a) over a single
// straight-alpha NRGBA pixel using exact Porter-Duff Source-Over.
func blendNRGBAOver(pix []byte, r, g, b, a uint8) {
	if a == 0 {
		return
	}
	if a == 255 || pix[3] == 0 {
		pix[0] = r
		pix[1] = g
		pix[2] = b
		pix[3] = a
		return
	}
	sa := uint32(a)
	da := uint32(pix[3])
	invSA := 255 - sa
	outA := sa + (da*invSA+127)/255
	if outA == 0 {
		pix[0], pix[1], pix[2], pix[3] = 0, 0, 0, 0
		return
	}
	outR := (uint32(r)*sa*255 + uint32(pix[0])*da*invSA + outA*127) / (outA * 255)
	outG := (uint32(g)*sa*255 + uint32(pix[1])*da*invSA + outA*127) / (outA * 255)
	outB := (uint32(b)*sa*255 + uint32(pix[2])*da*invSA + outA*127) / (outA * 255)
	pix[0] = uint8(min(255, outR))
	pix[1] = uint8(min(255, outG))
	pix[2] = uint8(min(255, outB))
	pix[3] = uint8(min(255, outA))
}

func rgbBytes(c uint32) (uint8, uint8, uint8) {
	return uint8(c >> 16), uint8(c >> 8), uint8(c)
}

func collapseSingleLine(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' || r == ' ' {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

func truncateNotifString(f font.Face, s string, maxPx int) string {
	s = displayText(collapseSingleLine(s))
	if s == "" || f == nil || maxPx <= 0 {
		return ""
	}
	if font.MeasureString(f, s).Ceil() <= maxPx {
		return s
	}
	const ellipsis = "…"
	ellW := font.MeasureString(f, ellipsis).Ceil()
	if ellW >= maxPx {
		return ellipsis
	}
	budget := maxPx - ellW
	var out strings.Builder
	var widthSoFar int
	gr := uniseg.NewGraphemes(s)
	for gr.Next() {
		cl := gr.Str()
		cand := out.String() + cl
		w := font.MeasureString(f, cand).Ceil()
		if w > budget {
			break
		}
		out.WriteString(cl)
		widthSoFar = w
	}
	_ = widthSoFar
	res := strings.TrimSpace(out.String())
	if !utf8.ValidString(res) {
		res = strings.ToValidUTF8(res, "")
	}
	if res == "" {
		return ellipsis
	}
	return res + ellipsis
}

func drawNotifTextLine(dst *image.NRGBA, f font.Face, x, topY, lineH int, text string, rgb uint32, dark bool) int {
	if dst == nil || f == nil || text == "" {
		return 0
	}
	metrics := f.Metrics()
	ascent := metrics.Ascent.Ceil()
	descent := metrics.Descent.Ceil()
	textH := ascent + descent
	baseline := topY + (lineH-textH)/2 + ascent

	bounds, adv := font.BoundString(f, text)
	padX := 2
	minX := bounds.Min.X.Floor()
	ox := padX
	if minX < 0 {
		ox -= minX
	}
	mw := max(1, ox+max(adv.Ceil(), bounds.Max.X.Ceil())+padX)
	mh := max(1, lineH+6)
	maskTop := topY - 3
	mask := image.NewAlpha(image.Rect(0, 0, mw, mh))
	d := font.Drawer{
		Dst:  mask,
		Src:  image.White,
		Face: f,
		Dot:  fixed.P(ox, baseline-maskTop),
	}
	d.DrawString(text)

	r, g, b := rgbBytes(rgb)
	dstB := dst.Bounds()
	for my := 0; my < mh; my++ {
		dy := maskTop + my
		if dy < dstB.Min.Y || dy >= dstB.Max.Y {
			continue
		}
		for mx := 0; mx < mw; mx++ {
			a := mask.Pix[my*mask.Stride+mx]
			if a == 0 {
				continue
			}
			dx := x + mx - ox
			if dx < dstB.Min.X || dx >= dstB.Max.X {
				continue
			}
			// Gentle polarity-aware gamma correction keeps stems crisp in both
			// light (#081b3a on #ffffff) and dark (#dfe2e7 on #22262b) cards.
			af := float64(a) / 255.0
			if dark {
				af = math.Pow(af, 0.85)
			} else {
				af = math.Pow(af, 1.12)
			}
			ca := uint8(min(255, int(math.Round(af*255.0))))
			off := dy*dst.Stride + dx*4
			blendNRGBAOver(dst.Pix[off:off+4], r, g, b, ca)
		}
	}
	return adv.Ceil()
}

func distPointToSegment(px, py, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(px-x1, py-y1)
	}
	t := ((px-x1)*dx + (py-y1)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(x1+t*dx), py-(y1+t*dy))
}

func drawNotifCloseIcon(dst *image.NRGBA, box image.Rectangle, scale float64, hovered, dark bool) {
	cx := float64(box.Min.X+box.Max.X) * 0.5
	cy := float64(box.Min.Y+box.Max.Y) * 0.5
	if hovered {
		rad := float64(min(box.Dx(), box.Dy())) * 0.5
		hr, hg, hb, ha := uint8(0), uint8(0), uint8(0), uint8(18)
		if dark {
			hr, hg, hb, ha = 255, 255, 255, 28
		}
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				if !image.Pt(x, y).In(dst.Bounds()) {
					continue
				}
				d := rad - math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
				cov := clamp01(d + 0.5)
				if cov <= 0 {
					continue
				}
				al := uint8(math.Round(cov * float64(ha)))
				off := y*dst.Stride + x*4
				blendNRGBAOver(dst.Pix[off:off+4], hr, hg, hb, al)
			}
		}
	}
	// 10px logical X glyph centered inside 20x20 close box (#7f8c99, hovered -> text-primary).
	arm := 4.4 * scale
	halfStroke := 0.72 * scale
	iconRGB := uint32(0x7f8c99)
	if hovered {
		if dark {
			iconRGB = 0xdfe2e7
		} else {
			iconRGB = 0x081b3a
		}
	}
	ir, ig, ib := rgbBytes(iconRGB)
	x0, y0 := cx-arm, cy-arm
	x1, y1 := cx+arm, cy+arm
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if !image.Pt(x, y).In(dst.Bounds()) {
				continue
			}
			px, py := float64(x)+0.5, float64(y)+0.5
			d1 := distPointToSegment(px, py, x0, y0, x1, y1)
			d2 := distPointToSegment(px, py, x1, y0, x0, y1)
			d := min(d1, d2)
			cov := clamp01(halfStroke + 0.65 - d)
			if cov <= 0 {
				continue
			}
			al := uint8(math.Round(cov * 255.0))
			off := y*dst.Stride + x*4
			blendNRGBAOver(dst.Pix[off:off+4], ir, ig, ib, al)
		}
	}
}

func drawNotifAvatar(dst *image.NRGBA, ax, ay, dim int, spec notifRenderSpec) {
	var src *image.NRGBA
	switch spec.AvatarKind {
	case notifAvatarZaloLogo, notifAvatarStranger:
		src = notifBuiltinAvatar(spec.AvatarKind, dim)
	case notifAvatarPhoto:
		if spec.Avatar != nil {
			src = scaleNRGBASquare(spec.Avatar, dim)
		}
	}

	if src != nil {
		for y := 0; y < dim; y++ {
			dy := ay + y
			if dy < 0 || dy >= dst.Bounds().Dy() {
				continue
			}
			for x := 0; x < dim; x++ {
				dx := ax + x
				if dx < 0 || dx >= dst.Bounds().Dx() {
					continue
				}
				ca := circleAlphaAt(x, y, dim)
				if ca == 0 {
					continue
				}
				soff := y*src.Stride + x*4
				sa := uint8((uint32(src.Pix[soff+3]) * uint32(ca)) / 255)
				if sa == 0 {
					continue
				}
				doff := dy*dst.Stride + dx*4
				blendNRGBAOver(dst.Pix[doff:doff+4], src.Pix[soff], src.Pix[soff+1], src.Pix[soff+2], sa)
			}
		}
	} else {
		// Deterministic 6-color circular initials fallback.
		bgR, bgG, bgB := rgbBytes(notifFallbackColor(spec.AvatarKey))
		for y := 0; y < dim; y++ {
			dy := ay + y
			if dy < 0 || dy >= dst.Bounds().Dy() {
				continue
			}
			for x := 0; x < dim; x++ {
				dx := ax + x
				if dx < 0 || dx >= dst.Bounds().Dx() {
					continue
				}
				ca := circleAlphaAt(x, y, dim)
				if ca == 0 {
					continue
				}
				doff := dy*dst.Stride + dx*4
				blendNRGBAOver(dst.Pix[doff:doff+4], bgR, bgG, bgB, ca)
			}
		}
		initials := avatarInitials(spec.Title)
		if initials == "" {
			initials = "Z"
		}
		notifFontMu.Lock()
		f := getNotifFontFace(true, max(12, dim*36/100))
		if f != nil {
			tw := font.MeasureString(f, initials).Ceil()
			tx := ax + (dim-tw)/2
			drawNotifTextLine(dst, f, tx, ay, dim, initials, 0xffffff, true)
		}
		notifFontMu.Unlock()
	}

	// Subtle 1px circular border matching filter: drop-shadow(0 0 1px var(--border-subtle)).
	br, bg, bb, ba := uint8(0), uint8(0), uint8(0), uint8(26)
	if spec.Dark {
		br, bg, bb, ba = 255, 255, 255, 38
	}
	cx := float64(dim) * 0.5
	outerR := cx - 0.35
	strokeW := max(1.0, float64(dim)/52.0)
	innerR := outerR - strokeW
	for y := 0; y < dim; y++ {
		dy := ay + y
		if dy < 0 || dy >= dst.Bounds().Dy() {
			continue
		}
		for x := 0; x < dim; x++ {
			dx := ax + x
			if dx < 0 || dx >= dst.Bounds().Dx() {
				continue
			}
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cx)
			if d < innerR-1.0 || d > outerR+1.0 {
				continue
			}
			cov := clamp01(outerR+0.5-d) - clamp01(innerR+0.5-d)
			if cov <= 0 {
				continue
			}
			al := uint8(math.Round(cov * float64(ba)))
			doff := dy*dst.Stride + dx*4
			blendNRGBAOver(dst.Pix[doff:doff+4], br, bg, bb, al)
		}
	}
}

// renderNotificationCard composites the exact Real Zalo PC 350x80 notification
// card inside a 366x98 (DPI-scaled) RGBA shadow canvas using pure CPU drawing
// (zero SDL calls, safe from any goroutine).
func renderNotificationCard(spec notifRenderSpec) *image.NRGBA {
	m := computeNotifMetrics(spec.Scale)
	dst := image.NewNRGBA(image.Rect(0, 0, m.canvasW, m.canvasH))

	// Pass 1: Cached 2-pass drop shadow (0 4px 8px rgba(0,26,51,0.08) light).
	shadowMask := notifShadowMask(m)
	sr, sg, sb, sAlpha := uint8(0x00), uint8(0x1a), uint8(0x33), uint32(21)
	if spec.Dark {
		sr, sg, sb, sAlpha = 0x03, 0x04, 0x04, 90
	}
	for i, mv := range shadowMask {
		if mv == 0 {
			continue
		}
		a := uint8((uint32(mv) * sAlpha) / 255)
		if a == 0 {
			continue
		}
		off := i * 4
		dst.Pix[off] = sr
		dst.Pix[off+1] = sg
		dst.Pix[off+2] = sb
		dst.Pix[off+3] = a
	}

	// Pass 2: Rounded 350x80 card fill (#ffffff light / #22262b dark) + 1px border.
	cardRGB := uint32(0xffffff)
	borderR, borderG, borderB, borderA := uint8(0), uint8(0), uint8(0), uint8(26)
	if spec.Dark {
		cardRGB = 0x22262b
		borderR, borderG, borderB, borderA = 255, 255, 255, 38
	}
	cr, cg, cb := rgbBytes(cardRGB)
	borderThick := max(1, int(math.Round(m.scale)))
	innerW := max(1, m.cardW-2*borderThick)
	innerH := max(1, m.cardH-2*borderThick)
	innerR := max(0.0, m.cardR-float64(borderThick))

	for y := 0; y < m.cardH; y++ {
		dy := m.cardY + y
		for x := 0; x < m.cardW; x++ {
			dx := m.cardX + x
			outerA := cornerRectAlphaAt(x, y, m.cardW, m.cardH, m.cardR)
			if outerA == 0 {
				continue
			}
			off := dy*dst.Stride + dx*4
			blendNRGBAOver(dst.Pix[off:off+4], cr, cg, cb, outerA)

			var innerA uint8
			ix, iy := x-borderThick, y-borderThick
			if ix >= 0 && ix < innerW && iy >= 0 && iy < innerH {
				innerA = cornerRectAlphaAt(ix, iy, innerW, innerH, innerR)
			}
			if outerA > innerA {
				ba := uint8((uint32(outerA-innerA) * uint32(borderA)) / 255)
				blendNRGBAOver(dst.Pix[off:off+4], borderR, borderG, borderB, ba)
			}
		}
	}

	// Pass 3: Optional 4x80 left category #zlabel color stripe (clipped to r=4 left corners).
	labelOffset := 0
	if spec.LabelColor != 0 {
		stripeW := scaleNotifInt(notifStripeW, m.scale)
		lr, lg, lb := rgbBytes(spec.LabelColor)
		for y := 0; y < m.cardH; y++ {
			dy := m.cardY + y
			for x := 0; x < stripeW && x < m.cardW; x++ {
				outerA := cornerRectAlphaAt(x, y, m.cardW, m.cardH, m.cardR)
				if outerA == 0 {
					continue
				}
				dx := m.cardX + x
				off := dy*dst.Stride + dx*4
				blendNRGBAOver(dst.Pix[off:off+4], lr, lg, lb, outerA)
			}
		}
		labelOffset = stripeW
	}

	// Pass 4: Circular 52x52 avatar (#zavatar).
	avaDim := scaleNotifInt(notifAvatarSz, m.scale)
	avaMarginX := scaleNotifInt(8, m.scale)
	ax := m.cardX + labelOffset + avaMarginX
	ay := m.cardY + (m.cardH-avaDim)/2
	drawNotifAvatar(dst, ax, ay, avaDim, spec)

	// Pass 5: Typography (#ztitle 16px/600 lh 21 + 6px gap + #zbody 14px/400 lh 19).
	tx := ax + avaDim + avaMarginX
	titleMaxW := (m.cardX + m.cardW - scaleNotifInt(26, m.scale)) - tx
	bodyMaxW := (m.cardX + m.cardW - scaleNotifInt(9, m.scale)) - tx

	titleTop := m.cardY + scaleNotifInt(17, m.scale)
	titleLH := scaleNotifInt(21, m.scale)
	bodyGap := scaleNotifInt(6, m.scale)
	bodyTop := titleTop + titleLH + bodyGap
	bodyLH := scaleNotifInt(19, m.scale)

	titleRGB := uint32(0x081b3a)
	bodyRGB := uint32(0x5a6981)
	if spec.Dark {
		titleRGB = 0xdfe2e7
		bodyRGB = 0x9facbc
	}
	const urgencyRGB = uint32(0xdb342e)

	notifFontMu.Lock()
	titleFace := getNotifFontFace(true, scaleNotifInt(16, m.scale))
	bodyFace := getNotifFontFace(false, scaleNotifInt(14, m.scale))

	if titleFace != nil && titleMaxW > 0 {
		curX := tx
		remW := titleMaxW
		if prefix := collapseSingleLine(spec.TitlePrefix); prefix != "" {
			if strings.HasSuffix(spec.TitlePrefix, " ") {
				prefix += " "
			}
			prefixDisp := displayText(prefix)
			if font.MeasureString(titleFace, prefixDisp).Ceil() <= remW {
				adv := drawNotifTextLine(dst, titleFace, curX, titleTop, titleLH, prefixDisp, urgencyRGB, spec.Dark)
				curX += adv
				remW -= adv
			} else {
				truncP := truncateNotifString(titleFace, prefixDisp, remW)
				drawNotifTextLine(dst, titleFace, curX, titleTop, titleLH, truncP, urgencyRGB, spec.Dark)
				remW = 0
			}
		}
		if remW > 0 && spec.Title != "" {
			titleText := truncateNotifString(titleFace, spec.Title, remW)
			drawNotifTextLine(dst, titleFace, curX, titleTop, titleLH, titleText, titleRGB, spec.Dark)
		}
	}
	if bodyFace != nil && bodyMaxW > 0 && spec.Body != "" {
		bodyText := truncateNotifString(bodyFace, spec.Body, bodyMaxW)
		drawNotifTextLine(dst, bodyFace, tx, bodyTop, bodyLH, bodyText, bodyRGB, spec.Dark)
	}
	notifFontMu.Unlock()

	// Pass 6: Top-right 20x20 close button (#closebtn, #7f8c99, hover feedback).
	drawNotifCloseIcon(dst, m.closeVis, m.scale, spec.CloseHovered, spec.Dark)

	return dst
}

// rgbaToPremulBGRA converts straight-alpha NRGBA pixels into premultiplied
// BGRA bytes required by Win32 UpdateLayeredWindow (ULW_ALPHA / AC_SRC_ALPHA).
func rgbaToPremulBGRA(src *image.NRGBA, dst []byte) {
	if src == nil {
		return
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	need := w * h * 4
	if len(dst) < need {
		return
	}
	for y := 0; y < h; y++ {
		sRow := src.Pix[y*src.Stride : y*src.Stride+w*4]
		dRow := dst[y*w*4 : (y+1)*w*4]
		for x := 0; x < w*4; x += 4 {
			a := uint32(sRow[x+3])
			switch a {
			case 0:
				dRow[x] = 0
				dRow[x+1] = 0
				dRow[x+2] = 0
				dRow[x+3] = 0
			case 255:
				dRow[x] = sRow[x+2]   // B
				dRow[x+1] = sRow[x+1] // G
				dRow[x+2] = sRow[x]   // R
				dRow[x+3] = 255
			default:
				dRow[x] = uint8((uint32(sRow[x+2])*a + 127) / 255)   // B
				dRow[x+1] = uint8((uint32(sRow[x+1])*a + 127) / 255) // G
				dRow[x+2] = uint8((uint32(sRow[x])*a + 127) / 255)   // R
				dRow[x+3] = uint8(a)
			}
		}
	}
}

// parseWAVPCM extracts raw 16-bit mono PCM bytes and sample rate from a
// standard RIFF/WAVE PCM file (used by assets/noti.wav on Windows & Linux).
func parseWAVPCM(raw []byte) (pcm []byte, sampleRate int, ok bool) {
	if len(raw) < 44 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, 0, false
	}
	pos := 12
	var channels, bitsPerSample uint16
	var audioFmt uint16
	for pos+8 <= len(raw) {
		chunkID := string(raw[pos : pos+4])
		chunkSz := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if chunkSz < 0 || pos+chunkSz > len(raw) {
			break
		}
		switch chunkID {
		case "fmt ":
			if chunkSz >= 16 {
				audioFmt = binary.LittleEndian.Uint16(raw[pos : pos+2])
				channels = binary.LittleEndian.Uint16(raw[pos+2 : pos+4])
				sampleRate = int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
				bitsPerSample = binary.LittleEndian.Uint16(raw[pos+14 : pos+16])
			}
		case "data":
			pcm = raw[pos : pos+chunkSz]
		}
		pos += chunkSz
		if chunkSz%2 == 1 {
			pos++
		}
	}
	if audioFmt != 1 || channels != 1 || bitsPerSample != 16 || sampleRate <= 0 || len(pcm) == 0 {
		return nil, 0, false
	}
	return pcm, sampleRate, true
}

// ensureColorImport keeps color.NRGBA available if needed by callers.
var _ color.NRGBA
