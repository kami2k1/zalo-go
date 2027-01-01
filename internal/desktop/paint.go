package desktop

import (
	"bytes"
	"encoding/binary"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"sort"
	"strconv"
	"zalo-go/internal/resources"
)

// Keep virtual paths stable across the resource package boundary.
var files = resources.Files

type tex struct {
	id               uintptr
	w, h             int
	frame            int
	src              rect
	packed           bool
	pw, ph           int
	adv              int
	origX            int
	baseY            int
	baseOff          float64
	precomp          bool
	pinned           bool
	srcNRGBA         *image.NRGBA
	nativeStill      bool  // full-resolution static photo, never a reduced tile or animated frame
	photoOrientation uint8 // message transform used by the preview worker (0 means file EXIF)
	cacheKey         string
	dynGen           uint64
	streamFrame      int
	streamFrameSet   bool
}
type key struct {
	typ, size, mode int
	val             string
}

type nativeRasterResult struct {
	img     *image.NRGBA
	pw, ph  int
	logW    int
	logH    int
	adv     int
	origX   int
	baseY   int
	precomp bool
}

type bgRegion struct {
	x, y, w, h int
	color      uint32
	opaque     bool
}

type textWidthKey struct {
	style, sz int
	s         string
}

var textures = make(map[key]*tex)
var frame int
var fonts [8]*opentype.Font
var fontBoldReal bool
var faces = map[[2]int]font.Face{}
var rasterFaces = map[[3]int]font.Face{}
var textColorPairs = map[[2]uint32]int{}
var textWidthCache = map[textWidthKey]int{}

// Active solid surface tracking for 1-pass ClearType 3x RGB pre-compositing.
// currentTextBG == 0 means transparent/unknown (grayscale alpha fallback).
var currentTextBG uint32
var textBGStack []uint32
var bgRegions []bgRegion
var bgRegionsFrame = -1

// Active logical clip rectangle for 1:1 physical text blitting under DPI scale.
var activeClip rect
var hasActiveClip bool

// Precomputed Chrome / Real Zalo PC calibrated contrast + gamma alpha LUTs
// matching `-webkit-font-smoothing: antialiased; text-shadow: 0 0 0 var(--BA30)`
// across both Light Mode (gamma 1.15, contrastK 0.45) and Dark Mode (gamma 1.45,
// contrastK 0.35), eliminating washed-out Light text and bloated Dark halos.
var alphaLUTDarkOnLight [256]uint8
var alphaLUTLightOnDark [256]uint8

func calibratedTextAlpha(cov float64, lightOnDark bool) uint8 {
	if cov <= 0 {
		return 0
	}
	if cov >= 1 {
		return 255
	}
	if lightOnDark {
		const ck = 0.35
		c := ((ck + 1.0) * cov) / (ck*cov + 1.0)
		a := math.Pow(clamp01(c), 1.0/1.45)
		return uint8(math.Round(clamp01(a) * 255.0))
	}
	const ck = 0.45
	c := ((ck + 1.0) * cov) / (ck*cov + 1.0)
	a := 1.0 - math.Pow(clamp01(1.0-c), 1.0/1.15)
	return uint8(math.Round(clamp01(a) * 255.0))
}

func init() {
	for i := 0; i < 256; i++ {
		cov := float64(i) / 255.0
		alphaLUTDarkOnLight[i] = calibratedTextAlpha(cov, false)
		alphaLUTLightOnDark[i] = calibratedTextAlpha(cov, true)
	}
	alphaLUTDarkOnLight[0], alphaLUTDarkOnLight[255] = 0, 255
	alphaLUTLightOnDark[0], alphaLUTLightOnDark[255] = 0, 255
}

func srgbToLinear(u float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	if u <= 0.04045 {
		return u / 12.92
	}
	return math.Pow((u+0.055)/1.055, 2.4)
}

func linearToSRGB(u float64) float64 {
	if u <= 0 {
		return 0
	}
	if u >= 1 {
		return 1
	}
	if u <= 0.0031308 {
		return u * 12.92
	}
	return 1.055*math.Pow(u, 1.0/2.4) - 0.055
}

func srgbLuminance(c uint32) float64 {
	r := srgbToLinear(float64((c>>16)&0xff) / 255.0)
	g := srgbToLinear(float64((c>>8)&0xff) / 255.0)
	b := srgbToLinear(float64(c&0xff) / 255.0)
	return 0.2126*r + 0.7152*g + 0.0722*b
}

func isLightOnDarkText(fg, bg uint32, hasBG bool) bool {
	fgL := srgbLuminance(fg)
	if hasBG {
		return fgL > srgbLuminance(bg)
	}
	if fgL >= 0.45 {
		return true
	}
	if fgL <= 0.12 {
		return false
	}
	return theme == night
}

func srgbAlphaLUT(lightOnDark bool) *[256]uint8 {
	if lightOnDark {
		return &alphaLUTLightOnDark
	}
	return &alphaLUTDarkOnLight
}

const textBGOpaqueMask uint32 = 0xff000000

func setTextBG(c uint32) {
	currentTextBG = textBGOpaqueMask | (c & 0xffffff)
}

func clearTextBG() {
	currentTextBG = 0
}

func pushTextBG(c uint32) {
	textBGStack = append(textBGStack, textBGOpaqueMask|(c&0xffffff))
}

func pushTransparentTextBG() {
	textBGStack = append(textBGStack, 0)
}

func popTextBG() {
	if len(textBGStack) > 0 {
		textBGStack = textBGStack[:len(textBGStack)-1]
	}
}

func withTextBG(c uint32, fn func()) {
	pushTextBG(c)
	defer popTextBG()
	fn()
}

func activeTextBG() (uint32, bool) {
	if len(textBGStack) > 0 {
		v := textBGStack[len(textBGStack)-1]
		if v == 0 {
			return 0, false
		}
		return v & 0xffffff, true
	}
	if currentTextBG == 0 {
		return 0, false
	}
	return currentTextBG & 0xffffff, true
}

func recordBGRegion(x, y, w, h int, c uint32, opaque bool) {
	if w < 12 || h < 12 {
		return
	}
	if bgRegionsFrame != frame {
		bgRegions = bgRegions[:0]
		bgRegionsFrame = frame
	}
	if opaque && x <= 0 && y <= 0 && w >= W && h >= H {
		bgRegions = bgRegions[:0]
	}
	rx, ry, rw, rh := x, y, w, h
	if hasActiveClip {
		inter := intersectRect(rr(rx, ry, rw, rh), activeClip)
		if inter.W < 12 || inter.H < 12 {
			return
		}
		rx, ry, rw, rh = int(inter.X), int(inter.Y), int(inter.W), int(inter.H)
	}
	if len(bgRegions) >= 512 {
		copy(bgRegions, bgRegions[256:])
		bgRegions = bgRegions[:256]
	}
	bgRegions = append(bgRegions, bgRegion{x: rx, y: ry, w: rw, h: rh, color: c & 0xffffff, opaque: opaque})
}

func resolveTextBGAt(x, y, w, h int) (uint32, bool) {
	if len(textBGStack) > 0 {
		v := textBGStack[len(textBGStack)-1]
		if v == 0 {
			return 0, false
		}
		return v & 0xffffff, true
	}
	if bgRegionsFrame == frame && len(bgRegions) > 0 {
		x2, y2 := x+max(1, w), y+max(1, h)
		for i := len(bgRegions) - 1; i >= 0; i-- {
			r := bgRegions[i]
			rx2, ry2 := r.x+r.w, r.y+r.h
			if x2 <= r.x || x >= rx2 || y2 <= r.y || y >= ry2 {
				continue
			}
			// Region intersects text box: only use ClearType pre-compositing when
			// this solid opaque region strictly contains the text box.
			if r.opaque && x >= r.x && y >= r.y && x2 <= rx2 && y2 <= ry2 {
				return r.color, true
			}
			return 0, false
		}
	}
	if currentTextBG != 0 {
		return currentTextBG & 0xffffff, true
	}
	return 0, false
}

func evictClearTypeTextures() {
	for k, t := range textures {
		if k.typ != 15 {
			continue
		}
		if t != nil && !t.packed && t.id != 0 {
			destroyTexture(t.id)
		}
		delete(textures, k)
	}
}

func textColorPairID(fg, bg uint32) int {
	k := [2]uint32{fg & 0xffffff, bg & 0xffffff}
	if id, ok := textColorPairs[k]; ok {
		return id
	}
	if len(textColorPairs) >= 1024 {
		evictClearTypeTextures()
		clear(textColorPairs)
	}
	id := len(textColorPairs) + 1
	textColorPairs[k] = id
	return id
}

const white = 0xffffff

// The UI runs on the SDL main thread. The drawing calls consume the
// rectangles synchronously, so a frame need not allocate per rectangle.
var targetRect, sourceRect rect

// Small immutable sprites share texture pages with a 1px transparent gutter.
// Large pictures and dynamic input use individually evictable textures.
type atlasPage struct {
	id        uintptr
	x, y, row int
}

const (
	pageSize         = 512
	maxAtlasPages    = 8
	evictSoftEntries = 225
	evictHardEntries = 256
	evictSoftPixels  = 384 << 10
	evictHardPixels  = 1 << 20
)

var pages []atlasPage
var accelerated bool
var clipStack []rect

// Only the SDL thread rasterizes text. SDL_UpdateTexture copies its source
// synchronously, so all labels can share the same bounded scratch space.
var glyphMask image.Alpha
var glyphPixels image.NRGBA

// Zalo PC CSS semantic tokens for native chrome (extracted verbatim from
// compact-app-pc.f32c58b63b6f4273a8a4.css :root and :root .dark).
type zaloChromeTokens struct {
	curtainRGB        uint32
	curtainA          uint8
	borderRGB         uint32
	borderA           uint8
	borderSubtleRGB   uint32
	borderSubtleA     uint8
	btnPrimary        uint32
	btnPrimaryHover   uint32
	btnPrimaryFG      uint32
	btnSecondary      uint32
	btnSecondaryHover uint32
	btnSecondaryFG    uint32
	btnDanger         uint32
	btnDangerHover    uint32
	btnDangerFG       uint32
	btnDangerTonal    uint32
	btnDangerTonalFG  uint32
	btnTonal          uint32
	btnTonalFG        uint32
	inputOutlineBG    uint32
	inputFocusBorder  uint32
	inputFocusRingRGB uint32
	inputFocusRingA   uint8
	toggleOn          uint32
	toggleOff         uint32
	toggleKnob        uint32
	scrollThumb       uint32
	scrollThumbA      uint8
	selectionBG       uint32
	errorBG           uint32
}

func chromeTokens() zaloChromeTokens {
	p := theme
	subA := uint8(26)
	if p == night {
		subA = 38
	}
	return zaloChromeTokens{
		curtainRGB:        p.scrim.rgb,
		curtainA:          p.scrim.a,
		borderRGB:         p.borderAlpha.rgb,
		borderA:           p.borderAlpha.a,
		borderSubtleRGB:   p.borderAlpha.rgb,
		borderSubtleA:     subA,
		btnPrimary:        p.btnPrimary,
		btnPrimaryHover:   p.btnPrimaryHover,
		btnPrimaryFG:      p.btnPrimaryFG,
		btnSecondary:      p.tile,
		btnSecondaryHover: p.tileHover,
		btnSecondaryFG:    p.fg,
		btnDanger:         p.btnDanger,
		btnDangerHover:    p.btnDangerHover,
		btnDangerFG:       p.btnDangerFG,
		btnDangerTonal:    p.btnDangerTonal,
		btnDangerTonalFG:  p.btnDangerTonalFG,
		btnTonal:          p.btnTonal,
		btnTonalFG:        p.btnTonalFG,
		inputOutlineBG:    p.inputOutlineBg,
		inputFocusBorder:  p.inputFocusBorder,
		inputFocusRingRGB: p.inputSelAlpha.rgb,
		inputFocusRingA:   p.inputSelAlpha.a,
		toggleOn:          p.accents.blue.bg,
		toggleOff:         p.scrollThumb,
		toggleKnob:        p.onColor,
		scrollThumb:       p.scrollThumb,
		scrollThumbA:      215,
		selectionBG:       p.inputSelBg,
		errorBG:           p.errBg,
	}
}

func textBuffers(w, h int) (*image.Alpha, *image.NRGBA) {
	r := image.Rect(0, 0, w, h)
	n := w * h
	if n > 64<<10 {
		return image.NewAlpha(r), image.NewNRGBA(r)
	}
	if cap(glyphMask.Pix) < n {
		size := min(64<<10, max(2048, n*2))
		glyphMask.Pix = make([]byte, size)
		glyphPixels.Pix = make([]byte, 4*size)
	}
	glyphMask = image.Alpha{Pix: glyphMask.Pix[:n], Stride: w, Rect: r}
	clear(glyphMask.Pix)
	glyphPixels = image.NRGBA{Pix: glyphPixels.Pix[:n*4], Stride: w * 4, Rect: r}
	return &glyphMask, &glyphPixels
}

func cacheableTexType(typ int) bool {
	return typ != 6 && typ != 7 && typ != stickerTextureType
}

func isLinearTexType(typ int) bool {
	if typ == 2 || typ == 15 {
		return false
	}
	return typ == 3 || typ == 4 || typ == 6 || typ == 7 || typ == stickerTextureType || currentDPIScale() != 1.0
}

func makeTexture(w, h int) uintptr {
	assertSDLMainThread()
	t := api.CreateTexture(renderer, rgba32, 0, int32(w), int32(h))
	if t == 0 {
		panic(api.GetError())
	}
	check(api.SetTextureBlendMode(t, 1))
	return t
}

func makeLinearTexture(w, h int) uintptr {
	t := makeTexture(w, h)
	if api.SetTextureScaleMode != nil {
		_ = api.SetTextureScaleMode(t, 1)
	}
	return t
}

func destroyTexture(id uintptr) {
	if id == 0 || api.DestroyTexture == nil {
		return
	}
	assertSDLMainThread()
	api.DestroyTexture(id)
}

func newAtlasPage() atlasPage {
	id := makeTexture(pageSize, pageSize)
	zero := make([]byte, pageSize*pageSize*4)
	full := rr(0, 0, pageSize, pageSize)
	check(api.UpdateTexture(id, &full, &zero[0], pageSize*4))
	return atlasPage{id: id}
}

func upload(k key, im *image.NRGBA) *tex {
	w, h := im.Rect.Dx(), im.Rect.Dy()
	return uploadScaled(k, im, w, h, isLinearTexType(k.typ))
}

var mainMediaTexGen uint64

func bumpMainMediaTexGen() {
	mainMediaTexGen++
}

func isSharedMediaTexType(typ int) bool {
	return typ == 6 || typ == 7 || typ == stickerTextureType
}

func subAcceptsMediaTexType(kind subWindowKind, typ int) bool {
	switch kind {
	case subWinCall:
		return typ == 6
	case subWinPhoto:
		return typ == 6 || typ == 7
	case subWinChat:
		return typ == 6 || typ == 7 || typ == stickerTextureType
	default:
		return false
	}
}

// syncSubSharedMediaTextures mirrors retained CPU pixel buffers (srcNRGBA) for
// avatars (typ=6), previews (typ=7), and stickers (typ=8) from the main
// window's texture map into the currently bound sub-window renderer so
// secondary windows render avatars/previews/stickers with ZERO duplicate HTTP.
func syncSubSharedMediaTextures(sub *sdlSubWindow) {
	if sub == nil || sub.closing || sub.renderer == 0 || mainTexturesRef == nil || api.CreateTexture == nil {
		return
	}
	if activePaintSub != sub || renderer != sub.renderer {
		return
	}
	if sub.syncedMediaGen == mainMediaTexGen && sub.syncedMainLen == len(mainTexturesRef) {
		return
	}
	sub.syncedMediaGen = mainMediaTexGen
	sub.syncedMainLen = len(mainTexturesRef)

	// 1. Prune mirrored avatar/preview/sticker textures evicted from main to keep
	// sub-window VRAM bounded (stickerTextureType is excluded from evict() and
	// bounded on main by stickerMedia.evictLRU()).
	for k, st := range textures {
		if !isSharedMediaTexType(k.typ) {
			continue
		}
		if _, ok := mainTexturesRef[k]; !ok {
			if st != nil && !st.packed && st.id != 0 {
				destroyTexture(st.id)
			}
			delete(textures, k)
		}
	}

	// 2. Upload any missing/updated media textures from retained main srcNRGBA.
	for k, mt := range mainTexturesRef {
		if mt == nil || !subAcceptsMediaTexType(sub.kind, k.typ) {
			continue
		}
		// A gallery in the main chat may have dozens of visible pictures.
		// Mirror only previews already used in this renderer. New ones are
		// uploaded by ensureSubMediaTexture when this window draws them.
		if k.typ == 7 && textures[k] == nil {
			continue
		}
		src := mt.srcNRGBA
		if src == nil && k.typ == stickerTextureType && stickerMedia != nil {
			if anim := stickerMedia.getWebPAnim(k.val); anim != nil && len(anim.frames) > 0 {
				src = anim.frames[0].img
			}
		}
		if src == nil || len(src.Pix) == 0 || src.Rect.Dx() <= 0 || src.Rect.Dy() <= 0 {
			continue
		}
		if existing := textures[k]; existing != nil && existing.id != 0 && existing.srcNRGBA == src {
			continue
		}
		if k.typ == stickerTextureType && stickerMedia != nil {
			if anim := stickerMedia.getWebPAnim(k.val); anim != nil && len(anim.frames) > 1 {
				if existing := textures[k]; existing != nil && existing.id != 0 && existing.pw == src.Rect.Dx() && existing.ph == src.Rect.Dy() {
					continue
				}
				if id := api.CreateTexture(renderer, rgba32, 1, int32(src.Rect.Dx()), int32(src.Rect.Dy())); id != 0 {
					if api.UpdateTexture(id, nil, &src.Pix[0], int32(src.Stride)) == 0 {
						if api.SetTextureBlendMode != nil {
							api.SetTextureBlendMode(id, 1)
						}
						if api.SetTextureScaleMode != nil {
							_ = api.SetTextureScaleMode(id, 1)
						}
						if old := textures[k]; old != nil && !old.packed && old.id != 0 {
							destroyTexture(old.id)
						}
						w, h := src.Rect.Dx(), src.Rect.Dy()
						textures[k] = &tex{
							id:             id,
							w:              w,
							h:              h,
							pw:             w,
							ph:             h,
							frame:          frame,
							src:            rr(0, 0, w, h),
							streamFrame:    0,
							streamFrameSet: true,
						}
						continue
					}
					destroyTexture(id)
				}
			}
		}
		upload(k, src)
	}
}

// ensureSubMediaTexture uploads a single shared media texture on demand into
// the active sub-window renderer from mainTexturesRef.srcNRGBA if available.
func ensureSubMediaTexture(k key) *tex {
	if t := textures[k]; t != nil && t.id != 0 {
		return t
	}
	if activePaintSub == nil || activePaintSub.closing || renderer == 0 || mainTexturesRef == nil || api.CreateTexture == nil {
		return nil
	}
	mt := mainTexturesRef[k]
	if mt == nil {
		return nil
	}
	src := mt.srcNRGBA
	isAnimSticker := false
	if src == nil && k.typ == stickerTextureType && stickerMedia != nil {
		if anim := stickerMedia.getWebPAnim(k.val); anim != nil && len(anim.frames) > 0 {
			src = anim.frames[0].img
			isAnimSticker = len(anim.frames) > 1
		}
	}
	if src == nil || len(src.Pix) == 0 || src.Rect.Dx() <= 0 || src.Rect.Dy() <= 0 {
		return nil
	}
	if isAnimSticker && api.UpdateTexture != nil {
		w, h := src.Rect.Dx(), src.Rect.Dy()
		if id := api.CreateTexture(renderer, rgba32, 1, int32(w), int32(h)); id != 0 {
			if api.UpdateTexture(id, nil, &src.Pix[0], int32(src.Stride)) == 0 {
				if api.SetTextureBlendMode != nil {
					api.SetTextureBlendMode(id, 1)
				}
				if api.SetTextureScaleMode != nil {
					_ = api.SetTextureScaleMode(id, 1)
				}
				tx := &tex{
					id:             id,
					w:              w,
					h:              h,
					pw:             w,
					ph:             h,
					frame:          frame,
					src:            rr(0, 0, w, h),
					streamFrame:    0,
					streamFrameSet: true,
				}
				textures[k] = tx
				return tx
			}
			destroyTexture(id)
		}
	}
	return upload(k, src)
}

func uploadScaled(k key, im *image.NRGBA, logW, logH int, linear bool) *tex {
	assertSDLMainThread()
	pw, ph := im.Rect.Dx(), im.Rect.Dy()
	if logW <= 0 {
		logW = pw
	}
	if logH <= 0 {
		logH = ph
	}
	if old := textures[k]; old != nil && !old.packed && old.id != 0 {
		destroyTexture(old.id)
	}
	tx := &tex{w: logW, h: logH, pw: pw, ph: ph, frame: frame, src: rr(0, 0, pw, ph)}
	if activePaintSub == nil && accelerated && !linear && cacheableTexType(k.typ) && pw <= pageSize-1 && ph <= 96 && frame <= 1 {
		if len(pages) == 0 {
			pages = append(pages, newAtlasPage())
		}
		p := &pages[len(pages)-1]
		if p.x+pw > pageSize {
			p.x = 0
			p.y += p.row
			p.row = 0
		}
		if p.y+ph > pageSize {
			if len(pages) < maxAtlasPages {
				pages = append(pages, newAtlasPage())
				p = &pages[len(pages)-1]
			} else {
				p = nil
			}
		}
		if p != nil {
			tx.id = p.id
			tx.src = rr(p.x, p.y, pw, ph)
			tx.packed = true
			p.x += pw + 1
			p.row = max(p.row, ph+1)
		}
	}
	if tx.id == 0 {
		if linear {
			tx.id = makeLinearTexture(pw, ph)
		} else {
			tx.id = makeTexture(pw, ph)
		}
	}
	check(api.UpdateTexture(tx.id, &tx.src, &im.Pix[0], int32(im.Stride)))
	if k.typ == 6 || k.typ == 7 || (k.typ == stickerTextureType && pw*ph <= 1<<20) {
		tx.srcNRGBA = im
		tx.cacheKey = k.val
		if k.typ == 7 {
			// A full-size decode can replace a small tile at the same URL.
			// Do not reuse a rounded bitmap built from the old pixels.
			previewUploadID++
			tx.cacheKey += "#" + strconv.FormatUint(previewUploadID, 10)
		}
	}
	textures[k] = tx
	if activePaintSub == nil && isSharedMediaTexType(k.typ) {
		mainMediaTexGen++
		markSubWindowsDirtyForMedia(k.typ)
	}
	return tx
}

func clearScaledTextures() {
	assertSDLMainThread()
	for k, t := range textures {
		if t == nil {
			delete(textures, k)
			continue
		}
		if t.packed {
			delete(textures, k)
			continue
		}
		if cacheableTexType(k.typ) {
			destroyTexture(t.id)
			delete(textures, k)
		}
	}
	for _, p := range pages {
		destroyTexture(p.id)
	}
	pages = nil
}

// The draw loop increments frame before calling evict. The preceding frame is
// the only complete record of what's on screen. Discarding those images here
// would re-scale and upload a whole gallery on every mouse motion.
func visibleRounded(k key, t *tex) bool {
	return k.typ == roundedMediaTexType && frame-t.frame <= 1
}

func evict() {
	if renderer != 0 && activePaintSub == nil {
		drainSDLQueue()
	}
	softEntries := evictSoftEntries
	hardEntries := evictHardEntries
	softPixels := evictSoftPixels
	hardPixels := evictHardPixels
	if activePaintSub != nil {
		softEntries = subEvictSoftEntries
		hardEntries = subEvictHardEntries
		softPixels = subEvictSoftPixels
		hardPixels = subEvictHardPixels
	}
	pixels := 0
	unpacked := 0
	idleRounded := 0
	for k, t := range textures {
		if k.typ == roundedMediaTexType && t != nil {
			if visibleRounded(k, t) {
				continue
			}
			idleRounded++
		}
		if t != nil && !t.packed && cacheableTexType(k.typ) {
			unpacked++
			pw, ph := t.pw, t.ph
			if pw == 0 || ph == 0 {
				pw, ph = t.w, t.h
			}
			pixels += pw * ph
		}
	}
	for k, t := range textures {
		// Shared media types (avatars=6, previews=7, stickers=8) are excluded via
		// cacheableTexType so sticker sprites/animated WebPs are never destroyed
		// on frame N+1 before frame 0 renders.
		if t == nil || t.packed || !cacheableTexType(k.typ) {
			continue
		}
		pw, ph := t.pw, t.ph
		if pw == 0 || ph == 0 {
			pw, ph = t.w, t.h
		}
		area := pw * ph
		if visibleRounded(k, t) {
			continue
		}
		if (frame > t.frame && area >= 200000) || ((len(textures) >= softEntries || pixels > softPixels) && frame-t.frame > 2) {
			pixels -= area
			unpacked--
			destroyTexture(t.id)
			delete(textures, k)
		}
	}
	if idleRounded > roundedMediaMaxTexEntries {
		evictRoundedMediaTextures(roundedMediaMaxTexEntries)
	}
	if unpacked <= hardEntries && pixels <= hardPixels {
		return
	}
	type staleItem struct {
		k     key
		frame int
		area  int
		id    uintptr
	}
	var stale []staleItem
	for k, t := range textures {
		if t == nil || t.packed || !cacheableTexType(k.typ) || t.frame >= frame || visibleRounded(k, t) {
			continue
		}
		pw, ph := t.pw, t.ph
		if pw == 0 || ph == 0 {
			pw, ph = t.w, t.h
		}
		stale = append(stale, staleItem{k: k, frame: t.frame, area: pw * ph, id: t.id})
	}
	sort.Slice(stale, func(i, j int) bool {
		if stale[i].frame != stale[j].frame {
			return stale[i].frame < stale[j].frame
		}
		return stale[i].area > stale[j].area
	})
	for _, item := range stale {
		if unpacked <= softEntries-1 && pixels <= softPixels*2 {
			break
		}
		destroyTexture(item.id)
		delete(textures, item.k)
		unpacked--
		pixels -= item.area
	}
}

func (t *tex) draw(x, y int, c uint32) {
	t.drawAlpha(x, y, c, 255)
}

func (t *tex) drawAlpha(x, y int, c uint32, a uint8) {
	if t == nil || t.id == 0 || a == 0 {
		return
	}
	t.frame = frame
	targetRect = rr(x, y, t.w, t.h)
	modColor := c
	if t.precomp {
		modColor = white
	}
	check(api.SetTextureColorMod(t.id, uint8(modColor>>16), uint8(modColor>>8), uint8(modColor)))
	if a != 255 && api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, a))
	}
	check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
	if a != 255 && api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
}

// drawPhysical blits a text/icon texture at exact 1:1 physical integer pixel
// coordinates (scaleMode = 0 nearest-neighbor) so 125%/150%/200% DPI rendering
// never introduces fractional-pixel bilinear blur.
func (t *tex) drawPhysical(px, py int, c uint32) {
	if t == nil || t.id == 0 {
		return
	}
	t.frame = frame
	modColor := c
	if t.precomp {
		modColor = white
	}
	pw, ph := t.pw, t.ph
	if pw <= 0 || ph <= 0 {
		pw, ph = t.w, t.h
	}
	scale := currentDPIScale()
	if math.Abs(scale-1.0) > 0.001 && api.RenderSetScale != nil {
		check(api.RenderSetScale(renderer, 1, 1))
		if hasActiveClip {
			pc := rr(
				int(math.Floor(float64(activeClip.X)*scale)),
				int(math.Floor(float64(activeClip.Y)*scale)),
				max(0, int(math.Ceil(float64(activeClip.W)*scale))),
				max(0, int(math.Ceil(float64(activeClip.H)*scale))),
			)
			check(api.RenderSetClipRect(renderer, &pc))
		}
		targetRect = rr(px, py, pw, ph)
		check(api.SetTextureColorMod(t.id, uint8(modColor>>16), uint8(modColor>>8), uint8(modColor)))
		check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
		check(api.RenderSetScale(renderer, float32(scale), float32(scale)))
		if hasActiveClip {
			lc := activeClip
			check(api.RenderSetClipRect(renderer, &lc))
		}
		return
	}
	targetRect = rr(px, py, pw, ph)
	check(api.SetTextureColorMod(t.id, uint8(modColor>>16), uint8(modColor>>8), uint8(modColor)))
	check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
}

func fill(x, y, w, h int, c uint32) { tint(x, y, w, h, c, 255) }

func fillRGBA(x, y, w, h int, c rgbaColor) { tint(x, y, w, h, c.rgb, c.a) }

func boxRGBA(x, y, w, h, r int, c rgbaColor) { boxAlpha(x, y, w, h, r, c.rgb, c.a) }

func strokeBoxRGBA(x, y, w, h, r int, c rgbaColor) { strokeBoxAlpha(x, y, w, h, r, c.rgb, c.a) }

func tint(x, y, w, h int, c uint32, a uint8) {
	if w < 1 || h < 1 || a == 0 {
		return
	}
	recordBGRegion(x, y, w, h, c, a == 255)
	check(api.SetRenderDrawColor(renderer, uint8(c>>16), uint8(c>>8), uint8(c), a))
	targetRect = rr(x, y, w, h)
	check(api.RenderFillRect(renderer, &targetRect))
}

func clip(x, y, w, h int) {
	r := rr(x, y, max(0, w), max(0, h))
	activeClip = r
	hasActiveClip = true
	check(api.RenderSetClipRect(renderer, &r))
}

func unclip() {
	clipStack = clipStack[:0]
	hasActiveClip = false
	check(api.RenderSetClipRect(renderer, nil))
}

func intersectRect(a, b rect) rect {
	x1 := max(a.X, b.X)
	y1 := max(a.Y, b.Y)
	x2 := min(a.X+a.W, b.X+b.W)
	y2 := min(a.Y+a.H, b.Y+b.H)
	if x2 <= x1 || y2 <= y1 {
		return rect{x1, y1, 0, 0}
	}
	return rect{x1, y1, x2 - x1, y2 - y1}
}

// clipPush pushes a nested clip rectangle intersected with the active clip.
func clipPush(x, y, w, h int) {
	r := rr(x, y, max(0, w), max(0, h))
	if len(clipStack) > 0 {
		r = intersectRect(clipStack[len(clipStack)-1], r)
	}
	clipStack = append(clipStack, r)
	activeClip = r
	hasActiveClip = true
	check(api.RenderSetClipRect(renderer, &r))
}

// clipPop restores the previous clip rectangle from clipPush.
func clipPop() {
	if len(clipStack) == 0 {
		hasActiveClip = false
		check(api.RenderSetClipRect(renderer, nil))
		return
	}
	clipStack = clipStack[:len(clipStack)-1]
	if len(clipStack) == 0 {
		hasActiveClip = false
		check(api.RenderSetClipRect(renderer, nil))
		return
	}
	r := clipStack[len(clipStack)-1]
	activeClip = r
	hasActiveClip = true
	check(api.RenderSetClipRect(renderer, &r))
}

func clamp01(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

// roundAlpha computes 4x4 supersampled anti-aliased alpha for a rounded
// rectangle [0,w)x[0,h) with corner radius r. For full circles (w==h && 2r>=w)
// it uses a subtle subpixel rim inset so circular avatars never clip flat at
// the four poles.
func roundAlpha(x, y, w, h, r int) uint8 {
	if x < 0 || x >= w || y < 0 || y >= h {
		return 0
	}
	if r <= 0 {
		return 255
	}
	r = min(r, w/2, h/2)
	if w == h && r*2 >= w {
		return circleAlphaAt(x, y, w)
	}
	return cornerRectAlphaAt(x, y, w, h, float64(r))
}

func circleAlphaAt(x, y, d int) uint8 {
	if d <= 0 || x < 0 || x >= d || y < 0 || y >= d {
		return 0
	}
	cx := float64(d) * 0.5
	rad := cx
	if d >= 8 {
		rad -= 0.35
	}
	dx0 := float64(x) + 0.5 - cx
	dy0 := float64(y) + 0.5 - cx
	dist0 := math.Hypot(dx0, dy0)
	if dist0 <= rad-1.0 {
		return 255
	}
	if dist0 >= rad+1.0 {
		return 0
	}
	var sum float64
	for sy := 0; sy < 4; sy++ {
		py := float64(y) + (float64(sy)+0.5)*0.25 - cx
		for sx := 0; sx < 4; sx++ {
			px := float64(x) + (float64(sx)+0.5)*0.25 - cx
			sd := rad - math.Hypot(px, py)
			sum += clamp01(sd*2.0 + 0.5)
		}
	}
	return uint8(math.Round(sum * (255.0 / 16.0)))
}

func cornerRectAlphaAt(x, y, w, h int, rf float64) uint8 {
	if rf <= 0 {
		return 255
	}
	ri := int(math.Ceil(rf))
	if (x >= ri && x < w-ri) || (y >= ri && y < h-ri) {
		return 255
	}
	cx := rf
	if float64(x)+0.5 > float64(w)*0.5 {
		cx = float64(w) - rf
	}
	cy := rf
	if float64(y)+0.5 > float64(h)*0.5 {
		cy = float64(h) - rf
	}
	var sum float64
	for sy := 0; sy < 4; sy++ {
		py := float64(y) + (float64(sy)+0.5)*0.25
		dy := math.Abs(py - cy)
		for sx := 0; sx < 4; sx++ {
			px := float64(x) + (float64(sx)+0.5)*0.25
			dx := math.Abs(px - cx)
			sd := rf - math.Hypot(dx, dy)
			sum += clamp01(sd*2.0 + 0.5)
		}
	}
	return uint8(math.Round(sum * (255.0 / 16.0)))
}

func ringAlphaAt(x, y, s int, outerR, stroke float64) uint8 {
	innerR := max(0.0, outerR-stroke)
	cx := outerR
	if float64(x)+0.5 > float64(s)*0.5 {
		cx = float64(s) - outerR
	}
	cy := outerR
	if float64(y)+0.5 > float64(s)*0.5 {
		cy = float64(s) - outerR
	}
	var sum float64
	for sy := 0; sy < 4; sy++ {
		py := float64(y) + (float64(sy)+0.5)*0.25
		dy := math.Abs(py - cy)
		for sx := 0; sx < 4; sx++ {
			px := float64(x) + (float64(sx)+0.5)*0.25
			dx := math.Abs(px - cx)
			d := math.Hypot(dx, dy)
			cov := clamp01((outerR-d)*2.0+0.5) - clamp01((innerR-d)*2.0+0.5)
			if cov > 0 {
				sum += cov
			}
		}
	}
	return uint8(math.Round(clamp01(sum/16.0) * 255.0))
}

func box(x, y, w, h, r int, c uint32) {
	boxAlpha(x, y, w, h, r, c, 255)
}

func boxAlpha(x, y, w, h, r int, c uint32, a uint8) {
	if w <= 0 || h <= 0 || a == 0 {
		return
	}
	r = min(w/2, h/2, r)
	if r < 1 {
		tint(x, y, w, h, c, a)
		return
	}
	if w == r*2 && h == w {
		circleAlpha(x, y, w, c, a)
		return
	}
	dpi := dpiScalePercent()
	k := key{1, r, dpi, ""}
	t := textures[k]
	if t == nil {
		pr := max(1, scalePx(r))
		ps := pr * 2
		im := image.NewNRGBA(image.Rect(0, 0, ps, ps))
		for j := 0; j < ps; j++ {
			for i := 0; i < ps; i++ {
				im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, cornerRectAlphaAt(i, j, ps, ps, float64(pr))})
			}
		}
		t = uploadScaled(k, im, r*2, r*2, dpi != 100)
	}
	tint(x+r, y, w-r*2, h, c, a)
	tint(x, y+r, r, h-2*r, c, a)
	tint(x+w-r, y+r, r, h-2*r, c, a)
	// Record full rounded box interior for ClearType solid-surface tracking
	// (the 3 sub-strips above may each be narrower than the full box).
	recordBGRegion(x, y, w, h, c, a == 255)
	check(api.SetTextureColorMod(t.id, uint8(c>>16), uint8(c>>8), uint8(c)))
	if a != 255 && api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, a))
	}
	t.frame = frame
	pr := int(t.src.W) / 2
	for i := 0; i < 4; i++ {
		ix, iy := i%2, i/2
		sourceRect = rr(ix*pr+int(t.src.X), iy*pr+int(t.src.Y), pr, pr)
		targetRect = rr(x+ix*(w-r), y+iy*(h-r), r, r)
		check(api.RenderCopy(renderer, t.id, &sourceRect, &targetRect))
	}
	if a != 255 && api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
}

func circle(x, y, d int, c uint32) {
	circleAlpha(x, y, d, c, 255)
}

func circleAlpha(x, y, d int, c uint32, a uint8) {
	if d <= 0 || a == 0 {
		return
	}
	recordBGRegion(x, y, d, d, c, false)
	dpi := dpiScalePercent()
	k := key{10, d, dpi, ""}
	t := textures[k]
	if t == nil {
		pd := max(1, scalePx(d))
		im := image.NewNRGBA(image.Rect(0, 0, pd, pd))
		for j := 0; j < pd; j++ {
			for i := 0; i < pd; i++ {
				im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, circleAlphaAt(i, j, pd)})
			}
		}
		t = uploadScaled(k, im, d, d, dpi != 100)
	}
	t.drawAlpha(x, y, c, a)
}

func circleStroke(x, y, d int, c uint32, a uint8) {
	if d <= 2 || a == 0 {
		return
	}
	dpi := dpiScalePercent()
	k := key{13, d, dpi, ""}
	t := textures[k]
	if t == nil {
		scale := currentDPIScale()
		pd := max(3, scalePx(d))
		cx := float64(pd) * 0.5
		outerR := cx
		if pd >= 8 {
			outerR -= 0.35
		}
		stroke := max(1.0, scale)
		innerR := max(0.0, outerR-stroke)
		im := image.NewNRGBA(image.Rect(0, 0, pd, pd))
		for j := 0; j < pd; j++ {
			for i := 0; i < pd; i++ {
				var sum float64
				for sy := 0; sy < 4; sy++ {
					py := float64(j) + (float64(sy)+0.5)*0.25 - cx
					for sx := 0; sx < 4; sx++ {
						px := float64(i) + (float64(sx)+0.5)*0.25 - cx
						dist := math.Hypot(px, py)
						cov := clamp01((outerR-dist)*2.0+0.5) - clamp01((innerR-dist)*2.0+0.5)
						if cov > 0 {
							sum += cov
						}
					}
				}
				al := uint8(math.Round(clamp01(sum/16.0) * 255.0))
				im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, al})
			}
		}
		t = uploadScaled(k, im, d, d, dpi != 100)
	}
	t.drawAlpha(x, y, c, a)
}

func strokeBox(x, y, w, h, r int, c uint32) {
	strokeBoxAlpha(x, y, w, h, r, c, 255)
}

// strokeBoxAlpha draws a crisp 1px anti-aliased border around (x,y,w,h) with
// corner radius r and zero double-blended corner seams.
func strokeBoxAlpha(x, y, w, h, r int, c uint32, a uint8) {
	if w <= 0 || h <= 0 || a == 0 {
		return
	}
	if w <= 2 || h <= 2 {
		tint(x, y, w, h, c, a)
		return
	}
	r = min(w/2, h/2, max(0, r))
	if r < 1 {
		tint(x, y, w, 1, c, a)
		tint(x, y+h-1, w, 1, c, a)
		tint(x, y+1, 1, h-2, c, a)
		tint(x+w-1, y+1, 1, h-2, c, a)
		return
	}
	if w == h && r*2 == w {
		circleStroke(x, y, w, c, a)
		return
	}
	dpi := dpiScalePercent()
	k := key{11, r, dpi, ""}
	t := textures[k]
	if t == nil {
		scale := currentDPIScale()
		pr := max(1, scalePx(r))
		ps := pr * 2
		stroke := max(1.0, scale)
		im := image.NewNRGBA(image.Rect(0, 0, ps, ps))
		for j := 0; j < ps; j++ {
			for i := 0; i < ps; i++ {
				im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, ringAlphaAt(i, j, ps, float64(pr), stroke)})
			}
		}
		t = uploadScaled(k, im, r*2, r*2, dpi != 100)
	}
	// Four non-overlapping straight edges meeting the four corner quads cleanly.
	tint(x+r, y, w-2*r, 1, c, a)
	tint(x+r, y+h-1, w-2*r, 1, c, a)
	tint(x, y+r, 1, h-2*r, c, a)
	tint(x+w-1, y+r, 1, h-2*r, c, a)
	check(api.SetTextureColorMod(t.id, uint8(c>>16), uint8(c>>8), uint8(c)))
	if a != 255 && api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, a))
	}
	t.frame = frame
	pr := int(t.src.W) / 2
	for i := 0; i < 4; i++ {
		ix, iy := i%2, i/2
		sourceRect = rr(ix*pr+int(t.src.X), iy*pr+int(t.src.Y), pr, pr)
		targetRect = rr(x+ix*(w-r), y+iy*(h-r), r, r)
		check(api.RenderCopy(renderer, t.id, &sourceRect, &targetRect))
	}
	if a != 255 && api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
}

const (
	shadowBubble   = 1 // --shadow-bubble
	shadowOverflow = 2 // --shadow-overflow
	shadowOverlay  = 3 // --shadow-overlay (modals, popovers, context menus)
)

type shadowSpec struct {
	pad        int
	offsetY    int
	sigma      float64
	dropAlpha  float64
	ringAlpha  float64
	rgb        uint32
	insetAlpha uint8
}

func getShadowSpec(level int, dark bool) shadowSpec {
	p := theme
	switch level {
	case shadowBubble:
		a := float64(p.shadowBubble.a) / 255.0
		return shadowSpec{pad: 3, offsetY: 1, sigma: 1.0, dropAlpha: a * 0.88, ringAlpha: a * 0.72, rgb: p.shadowBubble.rgb, insetAlpha: p.shadowBubbleInset.a}
	case shadowOverflow:
		a := float64(p.shadowOverflow.a) / 255.0
		pad := 9
		sigma := 3.2
		if dark {
			pad = 12
			sigma = 4.5
		}
		return shadowSpec{pad: pad, offsetY: 0, sigma: sigma, dropAlpha: a, ringAlpha: float64(p.shadowBubble.a) / 255.0 * 0.55, rgb: p.shadowOverflow.rgb}
	default: // shadowOverlay
		return shadowSpec{
			pad:        14,
			offsetY:    6,
			sigma:      5.0,
			dropAlpha:  float64(p.shadowOverlayDrop.a) / 255.0,
			ringAlpha:  float64(p.shadowOverlay.a) / 255.0,
			rgb:        p.shadowOverlay.rgb,
			insetAlpha: p.shadowBubbleInset.a,
		}
	}
}

func roundedBoxSDF(px, py, halfW, halfH, r float64) float64 {
	qx := math.Abs(px) - (halfW - r)
	qy := math.Abs(py) - (halfH - r)
	outside := math.Hypot(max(qx, 0), max(qy, 0))
	inside := min(max(qx, qy), 0)
	return outside + inside - r
}

// shadowBox renders a multi-layer Zalo PC CSS elevation shadow around (x,y,w,h)
// using a cached hollow 9-slice SDF texture. Works identically on CPU software
// renderer and hardware-accelerated D3D11/OpenGL.
func shadowBox(x, y, w, h, r, level int) {
	if w <= 0 || h <= 0 || renderer == 0 {
		return
	}
	r = min(w/2, h/2, max(0, r))
	dark := theme == night
	sp := getShadowSpec(level, dark)
	darkBit := 0
	if dark {
		darkBit = 1
	}
	k := key{12, r, (level << 1) | darkBit, ""}
	corner := r + sp.pad
	innerStrip := 4
	total := corner*2 + innerStrip
	t := textures[k]
	if t == nil {
		im := image.NewNRGBA(image.Rect(0, 0, total, total))
		half := float64(total) * 0.5
		boxHalf := half - float64(sp.pad)
		rf := float64(r)
		cr := uint8(sp.rgb >> 16)
		cg := uint8(sp.rgb >> 8)
		cb := uint8(sp.rgb)
		for j := 0; j < total; j++ {
			py := float64(j) + 0.5 - half
			for i := 0; i < total; i++ {
				px := float64(i) + 0.5 - half
				sdDrop := roundedBoxSDF(px, py-float64(sp.offsetY)*0.65, boxHalf, boxHalf, rf)
				sdRing := roundedBoxSDF(px, py, boxHalf, boxHalf, rf)
				if sdRing <= 0 {
					continue // keep interior transparent
				}
				dropDist := max(0.0, sdDrop)
				alpha := sp.dropAlpha * math.Exp(-(dropDist*dropDist)/(2.0*sp.sigma*sp.sigma))
				if sdRing <= 1.5 {
					alpha += sp.ringAlpha * clamp01(1.0-sdRing/1.5)
				}
				if alpha > 0 {
					im.SetNRGBA(i, j, color.NRGBA{cr, cg, cb, uint8(math.Round(clamp01(alpha) * 255.0))})
				}
			}
		}
		t = uploadScaled(k, im, total, total, true)
	}
	t.frame = frame
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	if api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
	ox := x - sp.pad
	oy := y - sp.pad
	ow := w + sp.pad*2
	oh := h + sp.pad*2
	cw := min(corner, ow/2)
	ch := min(corner, oh/2)
	sx, sy := int(t.src.X), int(t.src.Y)
	midSrc := corner
	midW := max(0, ow-cw*2)
	midH := max(0, oh-ch*2)
	blit := func(sr, dr rect) {
		if sr.W <= 0 || sr.H <= 0 || dr.W <= 0 || dr.H <= 0 {
			return
		}
		sourceRect = sr
		targetRect = dr
		check(api.RenderCopy(renderer, t.id, &sourceRect, &targetRect))
	}
	// 4 corners
	blit(rr(sx, sy, cw, ch), rr(ox, oy, cw, ch))
	blit(rr(sx+total-cw, sy, cw, ch), rr(ox+ow-cw, oy, cw, ch))
	blit(rr(sx, sy+total-ch, cw, ch), rr(ox, oy+oh-ch, cw, ch))
	blit(rr(sx+total-cw, sy+total-ch, cw, ch), rr(ox+ow-cw, oy+oh-ch, cw, ch))
	// 4 edges (center intentionally skipped)
	blit(rr(sx+midSrc, sy, innerStrip, ch), rr(ox+cw, oy, midW, ch))
	blit(rr(sx+midSrc, sy+total-ch, innerStrip, ch), rr(ox+cw, oy+oh-ch, midW, ch))
	blit(rr(sx, sy+midSrc, cw, innerStrip), rr(ox, oy+ch, cw, midH))
	blit(rr(sx+total-cw, sy+midSrc, cw, innerStrip), rr(ox+ow-cw, oy+ch, cw, midH))
}

// drawBubbleShadow draws Zalo PC --shadow-bubble elevation around a card/bubble.
func drawBubbleShadow(x, y, w, h, r int) {
	shadowBox(x, y, w, h, r, shadowBubble)
	if theme.shadowBubbleInset.a > 0 {
		strokeBoxRGBA(x, y, w, h, r, theme.shadowBubbleInset)
	}
}

// drawOverlayShadow draws Zalo PC --shadow-overlay elevation for modals/popovers/menus.
func drawOverlayShadow(x, y, w, h, r int) {
	shadowBox(x, y, w, h, r, shadowOverlay)
	if theme.shadowBubbleInset.a > 0 {
		strokeBoxRGBA(x, y, w, h, r, theme.shadowBubbleInset)
	}
}

// drawOverflowShadow draws Zalo PC --shadow-overflow elevation for floating pills/banners.
func drawOverflowShadow(x, y, w, h, r int) {
	shadowBox(x, y, w, h, r, shadowOverflow)
}

// drawBubbleTail renders Zalo PC's exact 9x38px curved first-message bubble tail
// (.card.first-msg) with 4x4 supersampled AA. For incoming bubbles (own=false),
// pass the bubble's top-left (x, y) — tail protrudes to x-8. For outgoing (own=true),
// pass the bubble's top-right (x+w, y) — mirrored tail protrudes to x+w+8.
func drawBubbleTail(x, y int, own bool, c uint32) {
	if renderer == 0 {
		return
	}
	const tw, th = 14, 38
	dpi := dpiScalePercent()
	side := 0
	if own {
		side = 1
	}
	k := key{14, tw, side + dpi*4, ""}
	t := textures[k]
	if t == nil {
		pw, ph := max(tw, scalePx(tw)), max(th, scalePx(th))
		outerPx := float64(pw) * (8.0 / float64(tw))
		im := image.NewNRGBA(image.Rect(0, 0, pw, ph))
		for j := 0; j < ph; j++ {
			for i := 0; i < pw; i++ {
				var sum float64
				for sy := 0; sy < 4; sy++ {
					// Normalized v in [0, 1] (0=top of bubble, 1=38px down).
					v := (float64(j) + (float64(sy)+0.5)*0.25) / float64(ph)
					if v < 0 || v > 0.55 {
						continue
					}
					// Smooth concave Zalo PC tail profile: wide at top (y=0..4px),
					// curving sharply inward to meet bubble side around y=18px.
					tNorm := clamp01(v / 0.52)
					edgeU := tNorm * tNorm * (1.85 - 0.85*tNorm)
					topFade := 1.0
					if v < 0.05 {
						topFade = clamp01(v / 0.05)
					}
					for sx := 0; sx < 4; sx++ {
						px := float64(i) + (float64(sx)+0.5)*0.25
						u := px / outerPx
						if own {
							u = (float64(pw) - px) / outerPx
						}
						if (u <= 1.0 && u >= edgeU) || (u > 1.0 && v <= 0.24) {
							sum += topFade
						}
					}
				}
				al := uint8(math.Round(clamp01(sum/16.0) * 255.0))
				if al > 0 {
					im.SetNRGBA(i, j, color.NRGBA{255, 255, 255, al})
				}
			}
		}
		t = uploadScaled(k, im, tw, th, dpi != 100)
	}
	dx := x - 8
	if own {
		dx = x - 6
	}
	t.draw(dx, y, c)
}

// drawScrollbar draws Zalo PC's thin 4px overlay scrollbar thumb.
func drawScrollbar(x, y, trackH, total, visible, offset int) {
	if total <= visible || visible <= 0 || trackH < 8 {
		return
	}
	c := chromeTokens()
	thumbH := min(trackH, max(20, trackH*visible/total))
	maxOff := max(1, total-visible)
	off := min(max(0, offset), maxOff)
	ty := y + (trackH-thumbH)*off/maxOff
	boxAlpha(x, ty, pcScrollThumbW, thumbH, pcScrollThumbR, c.scrollThumb, c.scrollThumbA)
}

// The bundled Segoe fonts order tags case-insensitively. The sfnt reader
// needs byte order. Reorder directory entries in the private copy only.
type orderedFont struct {
	r    io.ReaderAt
	head []byte
}

func (f orderedFont) ReadAt(b []byte, off int64) (int, error) {
	n, e := f.r.ReadAt(b, off)
	if off >= 0 && off < int64(len(f.head)) {
		copy(b[:n], f.head[off:])
	}
	return n, e
}

func parseFont(name string) (*opentype.Font, error) {
	file, err := files.Open("assets/" + name)
	if err != nil {
		return nil, err
	}
	raw := file.(io.ReaderAt)
	data := make([]byte, 512)
	_, err = raw.ReadAt(data, 0)
	if err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(data[4:6]))
	if 12+16*n > len(data) {
		data = make([]byte, 12+16*n)
		_, err = raw.ReadAt(data, 0)
		if err != nil {
			return nil, err
		}
	}
	tags := make([][16]byte, n)
	for i := range tags {
		copy(tags[i][:], data[12+16*i:])
	}
	sort.Slice(tags, func(i, j int) bool { return bytes.Compare(tags[i][:4], tags[j][:4]) < 0 })
	for i := range tags {
		copy(data[12+16*i:], tags[i][:])
	}
	return opentype.ParseReaderAt(orderedFont{raw, data[:12+16*n]})
}

var fontFiles = [8]string{
	"Zalo-Segoe-UI.ttf",
	"Zalo-Segoe-UI-Semibold.ttf",
	"zalo-font.ttf",
	"Zalo-Segoe-UI-Text.ttf",
	"Zalo-Segoe-UI-Text-Semibold.ttf",
	"Zalo-Segoe-UI-Bold.ttf",
	"Zalo-Segoe-UI-Light.ttf",
	"Zalo-Segoe-UI-Semilight.ttf",
}

func resolveFontSlot(style, sz int) (slot int, italic bool, synthBold bool) {
	switch style {
	case 5:
		return 0, true, false
	case 6:
		return 1, true, false
	case 7:
		return 5, false, !hasBoldFont()
	case 8:
		return 5, true, !hasBoldFont()
	case 9:
		return 6, false, false
	case 10:
		return 7, false, false
	default:
		if style < 0 || style >= len(fonts) {
			style = 0
		}
		return style, false, false
	}
}

// sfntFace wraps an opentype.Face to fix golang.org/x/image@v0.26.0's
// opentype.go:138 bug (which passes UnitsPerEm instead of scale to
// sfnt.Font.Kern, causing 2.3x-3.2x over-kerning on Zalo-Segoe-UI) and applies
// Real Zalo PC's global CSS body { letter-spacing: .2px } on UI text.
type sfntFace struct {
	font.Face
	ft            *opentype.Font
	scale         fixed.Int26_6
	hinting       font.Hinting
	letterSpacing fixed.Int26_6
	buf           sfnt.Buffer
}

func newSFNTFace(ft *opentype.Font, sz int, dpi float64, hinting font.Hinting, trackingPx float64) font.Face {
	f, e := opentype.NewFace(ft, &opentype.FaceOptions{Size: float64(sz), DPI: dpi, Hinting: hinting})
	must(e)
	scale := fixed.Int26_6(0.5 + (float64(sz) * dpi * 64.0 / 72.0))
	var ls fixed.Int26_6
	if trackingPx != 0 {
		ls = fixed.Int26_6(math.Round(trackingPx * (dpi / 72.0) * 64.0))
	}
	return &sfntFace{
		Face:          f,
		ft:            ft,
		scale:         scale,
		hinting:       hinting,
		letterSpacing: ls,
	}
}

func (f *sfntFace) rawKern(r0, r1 rune) fixed.Int26_6 {
	x0, err0 := f.ft.GlyphIndex(&f.buf, r0)
	if err0 != nil {
		return 0
	}
	x1, err1 := f.ft.GlyphIndex(&f.buf, r1)
	if err1 != nil {
		return 0
	}
	k, err := f.ft.Kern(&f.buf, x0, x1, f.scale, f.hinting)
	if err != nil {
		return 0
	}
	return k
}

func (f *sfntFace) Kern(r0, r1 rune) fixed.Int26_6 {
	return f.rawKern(r0, r1) + f.letterSpacing
}

func fixedBaselineOffset(style, sz int) float64 {
	m := getFace(style, sz).Metrics()
	return float64(m.Ascent.Ceil()-m.Descent.Ceil()) * 0.5
}

func loadFontSlot(slot int) *opentype.Font {
	if slot < 0 || slot >= len(fonts) {
		slot = 0
	}
	if fonts[slot] != nil {
		return fonts[slot]
	}
	ft, err := parseFont(fontFiles[slot])
	if err != nil {
		switch slot {
		case 5:
			// Graceful fallback if Zalo-Segoe-UI-Bold.ttf is not yet bundled.
			fonts[slot] = loadFontSlot(1)
			return fonts[slot]
		case 6, 7:
			fonts[slot] = loadFontSlot(0)
			return fonts[slot]
		default:
			must(err)
		}
	}
	if slot == 5 {
		fontBoldReal = true
	}
	fonts[slot] = ft
	return ft
}

func hasBoldFont() bool {
	if fonts[5] == nil {
		loadFontSlot(5)
	}
	return fontBoldReal
}

// getFace returns the logical 72-DPI font face for measurement and compatibility.
func getFace(style, sz int) font.Face {
	slot, _, _ := resolveFontSlot(style, sz)
	k := [2]int{slot, sz}
	if f := faces[k]; f != nil {
		return f
	}
	ft := loadFontSlot(slot)
	tracking := uiLetterSpacingPx
	if slot == 2 {
		tracking = 0
	}
	result := newSFNTFace(ft, sz, 72, font.HintingNone, tracking)
	if slot != 2 {
		ls := fixed.Int26_6(math.Round(tracking * 64.0))
		result = &fallbackFace{Face: result, size: sz, dpi: 72, letterSpacing: ls, choices: make(map[rune]font.Face)}
	}
	faces[k] = result
	return result
}

// getRasterFace returns the physical-DPI face for crisp glyph rasterization at
// 100%, 125%, 150%, and 200% DPI.
func getRasterFace(style, sz int) font.Face {
	dpi := dpiScalePercent()
	if dpi == 100 {
		return getFace(style, sz)
	}
	slot, _, _ := resolveFontSlot(style, sz)
	k := [3]int{slot, sz, dpi}
	if f := rasterFaces[k]; f != nil {
		return f
	}
	ft := loadFontSlot(slot)
	physDPI := 72.0 * currentDPIScale()
	tracking := uiLetterSpacingPx
	if slot == 2 {
		tracking = 0
	}
	result := newSFNTFace(ft, sz, physDPI, font.HintingNone, tracking)
	if slot != 2 {
		ls := fixed.Int26_6(math.Round(tracking * (physDPI / 72.0) * 64.0))
		result = &fallbackFace{Face: result, size: sz, dpi: physDPI, letterSpacing: ls, choices: make(map[rune]font.Face)}
	}
	rasterFaces[k] = result
	return result
}

func letters(s string, style, sz int) *tex {
	return lettersFor(s, style, sz, theme.fg, 0, false)
}

func lettersFor(s string, style, sz int, fg, bg uint32, hasBG bool) *tex {
	slot, italic, synthBold := resolveFontSlot(style, sz)
	dpi := dpiScalePercent()
	scale := currentDPIScale()
	lightOnDark := isLightOnDarkText(fg, bg, hasBG)
	polBit := 0
	if lightOnDark {
		polBit = 1
	}

	// Fast cache hit check before rasterizing. Default Windows DirectWrite text
	// outputs 175-level subpixel-averaged grayscale alpha textures (precomp=false),
	// eliminating bgRegions fragility and key{15} per-(fg,bg) cache churn.
	grayKey := key{2, sz, style + dpi*32 + polBit*16384, s}
	if t := textures[grayKey]; t != nil {
		return t
	}

	// On Windows, rasterize UI text via native DirectWrite 175-level grayscale AA.
	if slot != 2 {
		if res, ok := nativeRasterPlain(s, style, sz, scale, fg, bg, hasBG); ok {
			ck := grayKey
			if res.precomp {
				ck = key{15, (sz & 0xffff) | ((style & 0xff) << 16), dpi*2048 + textColorPairID(fg, bg), s}
			}
			t := uploadScaled(ck, res.img, res.logW, res.logH, false)
			t.adv = res.adv
			t.origX = res.origX
			t.baseY = res.baseY
			t.baseOff = fixedBaselineOffset(style, sz)
			t.precomp = res.precomp
			t.pinned = true
			return t
		}
	}

	// Pure-Go sfnt fallback rasterizer (Linux, icons, CJK/symbol fallback, or pre-Win10 1703).
	logFace := getFace(style, sz)
	logBounds, logAdv := font.BoundString(logFace, s)
	logAdvPx := logAdv.Ceil()
	if synthBold && logAdvPx > 0 {
		logAdvPx++
	}
	rasFace := getRasterFace(style, sz)
	bounds, adv := font.BoundString(rasFace, s)

	// Compute physical raster canvas with pinned baseline (oy tracked explicitly
	// so tall stacked Vietnamese diacritics never cause +-1px vertical jitter).
	logHeight := logFace.Metrics().Height.Ceil()
	logW := max(1, max(logAdvPx, logBounds.Max.X.Ceil())+2)
	logH := logHeight + 4
	if slot == 2 {
		glyphW := max(1, max(logAdvPx, logBounds.Max.X.Ceil()-logBounds.Min.X.Floor()))
		glyphH := max(1, logBounds.Max.Y.Ceil()-logBounds.Min.Y.Floor())
		logW = max(sz+4, glyphW+4)
		logH = max(sz+4, glyphH+4)
	}
	if italic {
		logW += logH/5 + 2
	}

	pw := max(1, int(math.Ceil(float64(logW)*scale)))
	ph := max(1, int(math.Ceil(float64(logH)*scale)))
	ox := max(1, int(math.Round(scale)))
	if slot != 2 && bounds.Min.X.Floor() < 0 {
		shift := -bounds.Min.X.Floor()
		if ox < shift+1 {
			pw += shift + 1 - ox
			ox = shift + 1
		}
	}
	oy := (ph + rasFace.Metrics().Ascent.Ceil() - rasFace.Metrics().Descent.Ceil()) / 2
	if slot == 2 {
		physGlyphW := max(1, max(adv.Ceil(), bounds.Max.X.Ceil()-bounds.Min.X.Floor()))
		physGlyphH := max(1, bounds.Max.Y.Ceil()-bounds.Min.Y.Floor())
		if needPW := physGlyphW + 4; needPW > pw {
			pw = needPW
			logW = max(1, int(math.Ceil(float64(pw)/scale)))
		}
		if needPH := physGlyphH + 4; needPH > ph {
			ph = needPH
			logH = max(1, int(math.Ceil(float64(ph)/scale)))
		}
		ox = (pw - bounds.Max.X.Ceil() - bounds.Min.X.Floor()) / 2
		oy = (ph - bounds.Max.Y.Ceil() - bounds.Min.Y.Floor()) / 2
	} else {
		extraTop := max(0, -(oy+bounds.Min.Y.Floor())+1)
		extraBot := max(0, oy+bounds.Max.Y.Ceil()+1-ph)
		if extraTop > 0 {
			ph += extraTop
			oy += extraTop
		}
		if extraBot > 0 {
			ph += extraBot
		}
		logH = max(1, int(math.Ceil(float64(ph)/scale)))
		needW := ox + max(adv.Ceil(), bounds.Max.X.Ceil()) + max(1, int(math.Ceil(scale)))
		if synthBold {
			needW += max(1, int(math.Round(scale)))
		}
		if italic {
			needW += ph/5 + 2
		}
		if needW > pw {
			pw = needW
			logW = max(1, int(math.Ceil(float64(pw)/scale)))
		}
		if italic && logW <= logAdvPx {
			logW = logAdvPx + 1
		}
	}

	mask, im := textBuffers(pw, ph)
	d := font.Drawer{Dst: mask, Src: image.White, Face: rasFace, Dot: fixed.P(ox, oy)}
	d.DrawString(s)
	if synthBold {
		step := max(1, int(math.Round(scale*0.75)))
		d.Dot = fixed.P(ox+step, oy)
		d.DrawString(s)
	}
	lut := srgbAlphaLUT(lightOnDark)
	if italic {
		clear(im.Pix)
		const shear = 0.20
		for row := 0; row < ph; row++ {
			fShift := float64(ph-1-row) * shear
			srcOff := row * pw
			dstOff := row * im.Stride
			for col := 0; col < pw; col++ {
				sx := float64(col) - fShift
				x0 := int(math.Floor(sx))
				if x0 >= pw || x0+1 < 0 {
					continue
				}
				fx := sx - float64(x0)
				var a0, a1 float64
				if x0 >= 0 && x0 < pw {
					a0 = float64(mask.Pix[srcOff+x0])
				}
				if x0+1 >= 0 && x0+1 < pw {
					a1 = float64(mask.Pix[srcOff+x0+1])
				}
				raw := int(math.Round(a0*(1.0-fx) + a1*fx))
				if raw <= 0 {
					continue
				}
				if raw > 255 {
					raw = 255
				}
				p := im.Pix[dstOff+col*4 : dstOff+col*4+4]
				p[0] = 255
				p[1] = 255
				p[2] = 255
				p[3] = lut[raw]
			}
		}
	} else {
		for i, a := range mask.Pix {
			p := im.Pix[i*4 : i*4+4]
			p[0] = 255
			p[1] = 255
			p[2] = 255
			p[3] = lut[a]
		}
	}
	t := uploadScaled(grayKey, im, logW, logH, false)
	t.adv = logAdvPx
	t.origX = ox
	t.baseY = oy
	t.baseOff = fixedBaselineOffset(style, sz)
	t.precomp = false
	t.pinned = slot != 2
	return t
}

func plainWidth(s string, sz, style int) int {
	if s == "" {
		return 0
	}
	wk := textWidthKey{style: style, sz: sz, s: s}
	if w, ok := textWidthCache[wk]; ok {
		return w
	}
	slot, _, synthBold := resolveFontSlot(style, sz)
	var w int
	if slot != 2 {
		if nw, ok := nativeMeasurePlain(s, style, sz); ok {
			w = nw
			goto cache
		}
	}
	w = font.MeasureString(getFace(style, sz), s).Ceil()
	if synthBold && w > 0 {
		w++
	}
cache:
	if len(textWidthCache) >= 2048 {
		clear(textWidthCache)
	}
	if len(s) < 256 {
		textWidthCache[wk] = w
	}
	return w
}

func plainStr(x, cy, sz int, s string, c uint32, style int) {
	if s == "" {
		return
	}
	advW := plainWidth(s, sz, style)
	bg, hasBG := resolveTextBGAt(x, cy-sz/2, max(1, advW), max(1, sz))
	t := lettersFor(s, style, sz, c, bg, hasBG)
	scale := currentDPIScale()
	physX := int(math.Round(float64(x)*scale)) - t.origX
	physBaselineY := int(math.Round((float64(cy) + t.baseOff) * scale))
	physY := physBaselineY - t.baseY
	t.drawPhysical(physX, physY, c)
}

func center(x, y, sz int, s string, c uint32, style int) {
	str(x-width(s, sz, style)/2, y, sz, s, c, style)
}

func end(x, y, sz int, s string, c uint32, style int) { str(x-width(s, sz, style), y, sz, s, c, style) }

func iconGlyphLogicalSize(v rune, sz int) (int, int) {
	if sz <= 0 {
		return 0, 0
	}
	f := getFace(2, sz)
	b, adv := font.BoundString(f, string(v))
	gw := max(1, max(adv.Ceil(), b.Max.X.Ceil()-b.Min.X.Floor()))
	gh := max(1, b.Max.Y.Ceil()-b.Min.Y.Floor())
	return gw, gh
}

func icoFit(name string, x, y, maxW, maxH int, c uint32) {
	v, ok := icons[name]
	if !ok {
		panic("Missing icon " + name)
	}
	if maxW <= 0 || maxH <= 0 {
		return
	}
	effSz := maxH
	gw, gh := iconGlyphLogicalSize(v, effSz)
	if gw > maxW || gh > maxH {
		// Scale proportionally so wide icons (e.g. videocall_btn_end 2.83:1,
		// videocall_video_on 1.63:1) fit inside circular buttons unclipped.
		scaleW := float64(maxW) / float64(max(1, gw))
		scaleH := float64(maxH) / float64(max(1, gh))
		effSz = max(6, int(math.Floor(float64(effSz)*min(scaleW, scaleH))))
		for effSz > 6 {
			cw, ch := iconGlyphLogicalSize(v, effSz)
			if cw <= maxW && ch <= maxH {
				break
			}
			effSz--
		}
	}
	t := lettersFor(string(v), 2, effSz, c, 0, false)
	scale := currentDPIScale()
	px := int(math.Round(float64(x)*scale)) - t.pw/2
	py := int(math.Round(float64(y)*scale)) - t.ph/2
	t.drawPhysical(px, py, c)
}

func ico(name string, x, y, sz int, c uint32) {
	v, ok := icons[name]
	if !ok {
		panic("Missing icon " + name)
	}
	if sz <= 0 {
		return
	}
	gw, _ := iconGlyphLogicalSize(v, sz)
	if maxW := max(sz, sz*14/10); gw > maxW {
		icoFit(name, x, y, maxW, sz, c)
		return
	}
	t := lettersFor(string(v), 2, sz, c, 0, false)
	scale := currentDPIScale()
	px := int(math.Round(float64(x)*scale)) - t.pw/2
	py := int(math.Round(float64(y)*scale)) - t.ph/2
	t.drawPhysical(px, py, c)
}

func pic(n int) string { return "p" + strconv.Itoa(n) + ".jpg" }
func av(n int) string  { return "a" + strconv.Itoa(n) + ".jpg" }

func photo(name string, x, y, w, h, r int) {
	recordBGRegion(x, y, w, h, 0, false)
	dpi := dpiScalePercent()
	k := key{3, w, h + dpi*4096, name + "-" + strconv.Itoa(r)}
	t := textures[k]
	if t == nil {
		if dpi != 100 {
			pw, ph, pr := max(1, scalePx(w)), max(1, scalePx(h)), scalePx(r)
			t = uploadScaled(k, decodePhoto(name, pw, ph, pr), w, h, true)
		} else {
			t = uploadScaled(k, thumbnail(name, w, h, r), w, h, true)
		}
	}
	t.draw(x, y, white)
}

func thumbPath(name string, w, h, r int) string {
	return "assets/thumbs/" + name + "-" + strconv.Itoa(w) + "-" + strconv.Itoa(h) + "-" + strconv.Itoa(r) + ".rgba"
}

func thumbnail(name string, w, h, r int) *image.NRGBA {
	if file, err := files.Open(thumbPath(name, w, h, r)); err == nil {
		defer file.Close()
		im := image.NewNRGBA(image.Rect(0, 0, w, h))
		_, e := io.ReadFull(file, im.Pix)
		must(e)
		if r > 0 {
			for j := 0; j < h; j++ {
				for i := 0; i < w; i++ {
					idx := j*im.Stride + i*4 + 3
					a := roundAlpha(i, j, w, h, r)
					if a < im.Pix[idx] {
						im.Pix[idx] = a
					}
				}
			}
		}
		return im
	}
	return decodePhoto(name, w, h, r)
}

func decodePhoto(name string, w, h, r int) *image.NRGBA {
	file, err := files.Open("assets/" + name)
	must(err)
	defer file.Close()
	src, _, err := image.Decode(file)
	must(err)
	s := src.Bounds()
	sw, sh := s.Dx(), s.Dy()
	if sw*h > sh*w {
		s = s.Inset(0)
		pad := (sw - sh*w/h) / 2
		s.Min.X += pad
		s.Max.X -= pad
	} else {
		pad := (sh - sw*h/w) / 2
		s.Min.Y += pad
		s.Max.Y -= pad
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(im, im.Rect, src, s, draw.Src, nil)
	if r > 0 {
		for j := 0; j < h; j++ {
			for i := 0; i < w; i++ {
				idx := j*im.Stride + i*4 + 3
				im.Pix[idx] = uint8(int(im.Pix[idx]) * int(roundAlpha(i, j, w, h, r)) / 255)
			}
		}
	}
	return im
}

func avatar(id, x, y, d int) {
	photo(av(id), x, y, d, d, d/2)
	c := chromeTokens()
	circleStroke(x, y, d, c.borderSubtleRGB, c.borderSubtleA)
}

const (
	roundedMediaTexType       = 18
	roundedDynTexType         = 19
	roundedMediaMaxTexEntries = 48
	roundedDynMaxTexEntries   = 32
	roundedMediaMaxDim        = 1024
)

func clampCornerRadii(w, h, tl, tr, br, bl int) (rtl, rtr, rbr, rbl float64) {
	if w <= 0 || h <= 0 {
		return 0, 0, 0, 0
	}
	tl, tr, br, bl = max(0, tl), max(0, tr), max(0, br), max(0, bl)
	f := 1.0
	if s := float64(tl + tr); s > float64(w) && s > 0 {
		f = min(f, float64(w)/s)
	}
	if s := float64(bl + br); s > float64(w) && s > 0 {
		f = min(f, float64(w)/s)
	}
	if s := float64(tl + bl); s > float64(h) && s > 0 {
		f = min(f, float64(h)/s)
	}
	if s := float64(tr + br); s > float64(h) && s > 0 {
		f = min(f, float64(h)/s)
	}
	return float64(tl) * f, float64(tr) * f, float64(br) * f, float64(bl) * f
}

func perCornerAlphaAt(x, y, w, h int, rtl, rtr, rbr, rbl float64) uint8 {
	if x < 0 || x >= w || y < 0 || y >= h {
		return 0
	}
	// Exact circle fast path matches avatar circle AA.
	half := float64(w) * 0.5
	if w == h && rtl >= half-0.01 && rtr >= half-0.01 && rbr >= half-0.01 && rbl >= half-0.01 {
		return circleAlphaAt(x, y, w)
	}
	var cx, cy, rf float64
	var qx, qy int // -1 for left/top, +1 for right/bottom
	if rtl > 0 && x < int(math.Ceil(rtl)) && y < int(math.Ceil(rtl)) {
		cx, cy, rf, qx, qy = rtl, rtl, rtl, -1, -1
	} else if rtr > 0 && x >= w-int(math.Ceil(rtr)) && y < int(math.Ceil(rtr)) {
		cx, cy, rf, qx, qy = float64(w)-rtr, rtr, rtr, 1, -1
	} else if rbr > 0 && x >= w-int(math.Ceil(rbr)) && y >= h-int(math.Ceil(rbr)) {
		cx, cy, rf, qx, qy = float64(w)-rbr, float64(h)-rbr, rbr, 1, 1
	} else if rbl > 0 && x < int(math.Ceil(rbl)) && y >= h-int(math.Ceil(rbl)) {
		cx, cy, rf, qx, qy = rbl, float64(h)-rbl, rbl, -1, 1
	} else {
		return 255
	}
	var sum float64
	for sy := 0; sy < 4; sy++ {
		py := float64(y) + (float64(sy)+0.5)*0.25
		outY := (qy < 0 && py < cy) || (qy > 0 && py > cy)
		for sx := 0; sx < 4; sx++ {
			px := float64(x) + (float64(sx)+0.5)*0.25
			outX := (qx < 0 && px < cx) || (qx > 0 && px > cx)
			if !outX || !outY {
				sum += 1.0
				continue
			}
			sd := rf - math.Hypot(px-cx, py-cy)
			sum += clamp01(sd*2.0 + 0.5)
		}
	}
	return uint8(math.Round(sum * (255.0 / 16.0)))
}

// maskImageRoundedCorners applies smooth 4x4 supersampled anti-aliased per-corner
// rounding [tl, tr, br, bl] to a copy of src without mutating src. Preserves
// premultiplied RGBA invariants.
func maskImageRoundedCorners(src *image.RGBA, tl, tr, br, bl int) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if w <= 0 || h <= 0 {
		return dst
	}
	for y := 0; y < h; y++ {
		srcOff := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
		dstOff := y * dst.Stride
		copy(dst.Pix[dstOff:dstOff+w*4], src.Pix[srcOff:srcOff+w*4])
	}
	rtl, rtr, rbr, rbl := clampCornerRadii(w, h, tl, tr, br, bl)
	if rtl <= 0 && rtr <= 0 && rbr <= 0 && rbl <= 0 {
		return dst
	}
	maskCornerRect := func(x0, y0, x1, y1 int) {
		x0, y0 = max(0, x0), max(0, y0)
		x1, y1 = min(w, x1), min(h, y1)
		for y := y0; y < y1; y++ {
			row := y * dst.Stride
			for x := x0; x < x1; x++ {
				cov := perCornerAlphaAt(x, y, w, h, rtl, rtr, rbr, rbl)
				if cov == 255 {
					continue
				}
				i := row + x*4
				if cov == 0 {
					dst.Pix[i+0], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = 0, 0, 0, 0
					continue
				}
				c := uint32(cov)
				dst.Pix[i+0] = uint8((uint32(dst.Pix[i+0])*c + 127) / 255)
				dst.Pix[i+1] = uint8((uint32(dst.Pix[i+1])*c + 127) / 255)
				dst.Pix[i+2] = uint8((uint32(dst.Pix[i+2])*c + 127) / 255)
				dst.Pix[i+3] = uint8((uint32(dst.Pix[i+3])*c + 127) / 255)
			}
		}
	}
	half := float64(w) * 0.5
	if w == h && rtl >= half-0.01 && rtr >= half-0.01 && rbr >= half-0.01 && rbl >= half-0.01 {
		maskCornerRect(0, 0, w, h)
		return dst
	}
	if c := int(math.Ceil(rtl)); c > 0 {
		maskCornerRect(0, 0, c, c)
	}
	if c := int(math.Ceil(rtr)); c > 0 {
		maskCornerRect(w-c, 0, w, c)
	}
	if c := int(math.Ceil(rbr)); c > 0 {
		maskCornerRect(w-c, h-c, w, h)
	}
	if c := int(math.Ceil(rbl)); c > 0 {
		maskCornerRect(0, h-c, c, h)
	}
	return dst
}

// maskNRGBARoundedCorners applies smooth 4x4 supersampled anti-aliased per-corner
// rounding [tl, tr, br, bl] to a copy of src without mutating src.
func maskNRGBARoundedCorners(src *image.NRGBA, tl, tr, br, bl int) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	if w <= 0 || h <= 0 {
		return dst
	}
	for y := 0; y < h; y++ {
		srcOff := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
		dstOff := y * dst.Stride
		copy(dst.Pix[dstOff:dstOff+w*4], src.Pix[srcOff:srcOff+w*4])
	}
	applyPerCornerMaskNRGBAInPlace(dst, tl, tr, br, bl)
	return dst
}

func applyPerCornerMaskNRGBAInPlace(dst *image.NRGBA, tl, tr, br, bl int) {
	if dst == nil {
		return
	}
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	rtl, rtr, rbr, rbl := clampCornerRadii(w, h, tl, tr, br, bl)
	if rtl <= 0 && rtr <= 0 && rbr <= 0 && rbl <= 0 {
		return
	}
	maskRect := func(x0, y0, x1, y1 int) {
		x0, y0 = max(0, x0), max(0, y0)
		x1, y1 = min(w, x1), min(h, y1)
		for y := y0; y < y1; y++ {
			row := y * dst.Stride
			for x := x0; x < x1; x++ {
				cov := perCornerAlphaAt(x, y, w, h, rtl, rtr, rbr, rbl)
				if cov == 255 {
					continue
				}
				idx := row + x*4 + 3
				if cov == 0 {
					dst.Pix[idx] = 0
				} else {
					dst.Pix[idx] = uint8((uint32(dst.Pix[idx])*uint32(cov) + 127) / 255)
				}
			}
		}
	}
	half := float64(w) * 0.5
	if w == h && rtl >= half-0.01 && rtr >= half-0.01 && rbr >= half-0.01 && rbl >= half-0.01 {
		maskRect(0, 0, w, h)
		return
	}
	if c := int(math.Ceil(rtl)); c > 0 {
		maskRect(0, 0, c, c)
	}
	if c := int(math.Ceil(rtr)); c > 0 {
		maskRect(w-c, 0, w, c)
	}
	if c := int(math.Ceil(rbr)); c > 0 {
		maskRect(w-c, h-c, w, h)
	}
	if c := int(math.Ceil(rbl)); c > 0 {
		maskRect(0, h-c, c, h)
	}
}

func rgbaToNRGBA(src *image.RGBA) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcRow := (b.Min.Y+y-src.Rect.Min.Y)*src.Stride + (b.Min.X-src.Rect.Min.X)*4
		dstRow := y * dst.Stride
		for x := 0; x < w; x++ {
			si := srcRow + x*4
			di := dstRow + x*4
			a := uint32(src.Pix[si+3])
			if a == 0 {
				continue
			}
			if a == 255 {
				dst.Pix[di+0] = src.Pix[si+0]
				dst.Pix[di+1] = src.Pix[si+1]
				dst.Pix[di+2] = src.Pix[si+2]
				dst.Pix[di+3] = 255
				continue
			}
			dst.Pix[di+0] = uint8(min(255, (uint32(src.Pix[si+0])*255+a/2)/a))
			dst.Pix[di+1] = uint8(min(255, (uint32(src.Pix[si+1])*255+a/2)/a))
			dst.Pix[di+2] = uint8(min(255, (uint32(src.Pix[si+2])*255+a/2)/a))
			dst.Pix[di+3] = uint8(a)
		}
	}
	return dst
}

// boxHalveNRGBA reduces src by 2x along X and/or Y using alpha-weighted area
// averaging so >2x downscales preserve thin text strokes without aliasing.
func boxHalveNRGBA(src *image.NRGBA, halveX, halveY bool) *image.NRGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := sw, sh
	if halveX {
		dw = max(1, sw/2)
	}
	if halveY {
		dh = max(1, sh/2)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	stepX, stepY := 1, 1
	if halveX {
		stepX = 2
	}
	if halveY {
		stepY = 2
	}
	for y := 0; y < dh; y++ {
		sy0 := y * stepY
		sy1 := min(sh-1, sy0+stepY-1)
		row0 := sy0 * src.Stride
		row1 := sy1 * src.Stride
		dstRow := y * dst.Stride
		for x := 0; x < dw; x++ {
			sx0 := x * stepX
			sx1 := min(sw-1, sx0+stepX-1)
			var rSum, gSum, bSum, aSum uint32
			var count uint32
			allOpaque := true
			for py := sy0; py <= sy1; py++ {
				row := row0
				if py != sy0 {
					row = row1
				}
				for px := sx0; px <= sx1; px++ {
					i := row + px*4
					a := uint32(src.Pix[i+3])
					if a != 255 {
						allOpaque = false
					}
					aSum += a
					count++
				}
			}
			di := dstRow + x*4
			if aSum == 0 || count == 0 {
				continue
			}
			if allOpaque {
				for py := sy0; py <= sy1; py++ {
					row := row0
					if py != sy0 {
						row = row1
					}
					for px := sx0; px <= sx1; px++ {
						i := row + px*4
						rSum += uint32(src.Pix[i+0])
						gSum += uint32(src.Pix[i+1])
						bSum += uint32(src.Pix[i+2])
					}
				}
				half := count / 2
				dst.Pix[di+0] = uint8((rSum + half) / count)
				dst.Pix[di+1] = uint8((gSum + half) / count)
				dst.Pix[di+2] = uint8((bSum + half) / count)
				dst.Pix[di+3] = 255
				continue
			}
			for py := sy0; py <= sy1; py++ {
				row := row0
				if py != sy0 {
					row = row1
				}
				for px := sx0; px <= sx1; px++ {
					i := row + px*4
					a := uint32(src.Pix[i+3])
					rSum += uint32(src.Pix[i+0]) * a
					gSum += uint32(src.Pix[i+1]) * a
					bSum += uint32(src.Pix[i+2]) * a
				}
			}
			dst.Pix[di+0] = uint8(min(255, (rSum+aSum/2)/aSum))
			dst.Pix[di+1] = uint8(min(255, (gSum+aSum/2)/aSum))
			dst.Pix[di+2] = uint8(min(255, (bSum+aSum/2)/aSum))
			dst.Pix[di+3] = uint8(min(255, (aSum+count/2)/count))
		}
	}
	return dst
}

// scaleImageHighQuality performs iterative 2x area-box pre-reduction for >2x
// downscales followed by Catmull-Rom bicubic resampling, keeping small text on
// receipts, avatars, and pack icons sharp without bilinear aliasing or mush.
func scaleImageHighQuality(src image.Image, crop image.Rectangle, dstW, dstH int) *image.NRGBA {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return nil
	}
	crop = crop.Intersect(src.Bounds())
	sw, sh := crop.Dx(), crop.Dy()
	if sw <= 0 || sh <= 0 {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if sw == dstW && sh == dstH {
		xdraw.Copy(dst, image.Point{}, src, crop, xdraw.Src, nil)
		return dst
	}
	curImg := src
	curRect := crop
	if sw > dstW*2 || sh > dstH*2 {
		// Copy cropped region into a tight NRGBA buffer for iterative 2x box halving.
		work := image.NewNRGBA(image.Rect(0, 0, sw, sh))
		xdraw.Copy(work, image.Point{}, src, crop, xdraw.Src, nil)
		for work.Rect.Dx() > dstW*2 || work.Rect.Dy() > dstH*2 {
			work = boxHalveNRGBA(work, work.Rect.Dx() > dstW*2, work.Rect.Dy() > dstH*2)
		}
		curImg = work
		curRect = work.Bounds()
	}
	if curRect.Dx() == dstW && curRect.Dy() == dstH {
		xdraw.Copy(dst, image.Point{}, curImg, curRect, xdraw.Src, nil)
		return dst
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), curImg, curRect, xdraw.Src, nil)
	return dst
}

func scaleImageForRounded(src image.Image, dstW, dstH int, cover bool) *image.NRGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 || dstW <= 0 || dstH <= 0 {
		return nil
	}
	crop := sb
	if cover && sw*dstH != sh*dstW {
		if sw*dstH > sh*dstW {
			nw := max(1, sh*dstW/dstH)
			pad := (sw - nw) / 2
			crop.Min.X += pad
			crop.Max.X = crop.Min.X + nw
		} else {
			nh := max(1, sw*dstH/dstW)
			pad := (sh - nh) / 2
			crop.Min.Y += pad
			crop.Max.Y = crop.Min.Y + nh
		}
	}
	return scaleImageHighQuality(src, crop, dstW, dstH)
}

func evictRoundedDynamicTextures(maxEntries int) {
	if maxEntries < 0 {
		maxEntries = 0
	}
	type entry struct {
		k     key
		frame int
	}
	var list []entry
	for k, t := range textures {
		if k.typ != roundedDynTexType {
			continue
		}
		if t == nil {
			delete(textures, k)
			continue
		}
		list = append(list, entry{k: k, frame: t.frame})
	}
	if len(list) <= maxEntries {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].frame < list[j].frame
	})
	drop := len(list) - maxEntries
	for i := 0; i < drop; i++ {
		if t := textures[list[i].k]; t != nil && !t.packed && t.id != 0 {
			destroyTexture(t.id)
		}
		delete(textures, list[i].k)
	}
}

var previewUploadID uint64 // SDL thread only

func evictRoundedMediaTextures(maxEntries int) {
	type entry struct {
		k     key
		frame int
	}
	var list []entry
	for k, t := range textures {
		if k.typ != roundedMediaTexType {
			continue
		}
		if t == nil {
			delete(textures, k)
			continue
		}
		if visibleRounded(k, t) {
			continue
		}
		list = append(list, entry{k: k, frame: t.frame})
	}
	if len(list) <= maxEntries {
		return
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].frame < list[j].frame
	})
	drop := len(list) - maxEntries
	for i := 0; i < drop; i++ {
		if t := textures[list[i].k]; t != nil && !t.packed && t.id != 0 {
			destroyTexture(t.id)
		}
		delete(textures, list[i].k)
	}
}

func roundedCacheKey(cacheKey string, pw, ph, tl, tr, br, bl int, cover bool) key {
	covBit := 0
	if cover {
		covBit = 1
	}
	radiiTag := strconv.Itoa(tl) + "," + strconv.Itoa(tr) + "," + strconv.Itoa(br) + "," + strconv.Itoa(bl) + ":" + strconv.Itoa(covBit)
	return key{
		typ:  roundedMediaTexType,
		size: (pw << 16) | (ph & 0xffff),
		mode: dpiScalePercent(),
		val:  cacheKey + "|" + radiiTag,
	}
}

// drawRoundedRGBA draws img at logical (dx, dy, dw, dh) clipped with smooth AA
// per-corner radii [tl, tr, br, bl]. Caches the masked texture by cacheKey.
func drawRoundedRGBA(cacheKey string, img *image.RGBA, dx, dy, dw, dh int, tl, tr, br, bl int, cover bool) {
	if img == nil || dw < 1 || dh < 1 || renderer == 0 {
		return
	}
	scale := currentDPIScale()
	pw := min(roundedMediaMaxDim, max(1, int(math.Round(float64(dw)*scale))))
	ph := min(roundedMediaMaxDim, max(1, int(math.Round(float64(dh)*scale))))
	ptl := int(math.Round(float64(max(0, tl)) * scale))
	ptr := int(math.Round(float64(max(0, tr)) * scale))
	pbr := int(math.Round(float64(max(0, br)) * scale))
	pbl := int(math.Round(float64(max(0, bl)) * scale))
	if cacheKey != "" {
		k := roundedCacheKey(cacheKey, pw, ph, ptl, ptr, pbr, pbl, cover)
		if tx := textures[k]; tx != nil && tx.id != 0 {
			recordBGRegion(dx, dy, dw, dh, 0, false)
			tx.w, tx.h = dw, dh
			tx.draw(dx, dy, white)
			return
		}
		nrgba := rgbaToNRGBA(img)
		dst := scaleImageForRounded(nrgba, pw, ph, cover)
		if dst == nil {
			return
		}
		applyPerCornerMaskNRGBAInPlace(dst, ptl, ptr, pbr, pbl)
		tx := uploadScaled(k, dst, dw, dh, true)
		recordBGRegion(dx, dy, dw, dh, 0, false)
		tx.draw(dx, dy, white)
		return
	}
	drawRoundedNRGBA("", rgbaToNRGBA(img), dx, dy, dw, dh, tl, tr, br, bl, cover)
}

// A hard cap on just one axis changes the aspect ratio passed to the
// cover crop. Keep a single scale for both axes and corner radii, within
// the previous 1024² pixel budget and the preview decoder's long edge.
func roundedPhotoScale(w, h int) float64 {
	scale := currentDPIScale()
	if w <= 0 || h <= 0 {
		return scale
	}
	return min(scale, float64(previewMaxOutDim)/float64(max(w, h)),
		float64(roundedMediaMaxDim)/math.Sqrt(float64(w)*float64(h)))
}

// drawRoundedNRGBA draws img at logical (dx, dy, dw, dh) clipped with smooth AA
// per-corner radii [tl, tr, br, bl]. Caches the masked texture by cacheKey.
func drawRoundedNRGBA(cacheKey string, img *image.NRGBA, dx, dy, dw, dh int, tl, tr, br, bl int, cover bool) {
	if img == nil || dw < 1 || dh < 1 || renderer == 0 {
		return
	}
	scale := roundedPhotoScale(dw, dh)
	pw := max(1, int(math.Round(float64(dw)*scale)))
	ph := min(roundedMediaMaxDim*roundedMediaMaxDim/pw, max(1, int(math.Round(float64(dh)*scale))))
	ptl := int(math.Round(float64(max(0, tl)) * scale))
	ptr := int(math.Round(float64(max(0, tr)) * scale))
	pbr := int(math.Round(float64(max(0, br)) * scale))
	pbl := int(math.Round(float64(max(0, bl)) * scale))
	k := roundedCacheKey(cacheKey, pw, ph, ptl, ptr, pbr, pbl, cover)
	if cacheKey != "" {
		if tx := textures[k]; tx != nil && tx.id != 0 {
			recordBGRegion(dx, dy, dw, dh, 0, false)
			tx.w, tx.h = dw, dh
			tx.draw(dx, dy, white)
			return
		}
	}
	dst := scaleImageForRounded(img, pw, ph, cover)
	if dst == nil {
		return
	}
	applyPerCornerMaskNRGBAInPlace(dst, ptl, ptr, pbr, pbl)
	if cacheKey == "" {
		k = key{typ: roundedDynTexType, size: (pw << 16) | (ph & 0xffff), mode: 0, val: "__scratch__"}
		tx := textures[k]
		if tx == nil || tx.id == 0 || tx.pw != pw || tx.ph != ph {
			tx = uploadScaled(k, dst, dw, dh, true)
		} else {
			tx.w, tx.h = dw, dh
			check(api.UpdateTexture(tx.id, &tx.src, &dst.Pix[0], int32(dst.Stride)))
		}
		recordBGRegion(dx, dy, dw, dh, 0, false)
		tx.draw(dx, dy, white)
		return
	}
	tx := uploadScaled(k, dst, dw, dh, true)
	recordBGRegion(dx, dy, dw, dh, 0, false)
	tx.draw(dx, dy, white)
}

// drawRoundedDynamicNRGBA updates a persistent per-slot texture in place when
// gen changes, enabling smooth rounded corners on animated GIFs/videos with
// zero texture allocation churn.
func drawRoundedDynamicNRGBA(slotKey string, gen uint64, img *image.NRGBA, dx, dy, dw, dh int, tl, tr, br, bl int, cover bool) {
	if img == nil || dw < 1 || dh < 1 || renderer == 0 {
		return
	}
	if slotKey == "" {
		drawRoundedNRGBA("", img, dx, dy, dw, dh, tl, tr, br, bl, cover)
		return
	}
	scale := currentDPIScale()
	pw := min(roundedMediaMaxDim, max(1, int(math.Round(float64(dw)*scale))))
	ph := min(roundedMediaMaxDim, max(1, int(math.Round(float64(dh)*scale))))
	ptl := int(math.Round(float64(max(0, tl)) * scale))
	ptr := int(math.Round(float64(max(0, tr)) * scale))
	pbr := int(math.Round(float64(max(0, br)) * scale))
	pbl := int(math.Round(float64(max(0, bl)) * scale))
	covBit := 0
	if cover {
		covBit = 1
	}
	mode := (ptl & 0xff) | ((ptr & 0xff) << 8) | ((pbr & 0xff) << 16) | ((pbl & 0x7f) << 24) | (covBit << 31)
	k := key{typ: roundedDynTexType, size: (pw << 16) | (ph & 0xffff), mode: mode, val: slotKey}
	tx := textures[k]
	if tx != nil && tx.id != 0 && tx.dynGen == gen && tx.pw == pw && tx.ph == ph {
		recordBGRegion(dx, dy, dw, dh, 0, false)
		tx.w, tx.h = dw, dh
		tx.draw(dx, dy, white)
		return
	}
	dst := scaleImageForRounded(img, pw, ph, cover)
	if dst == nil {
		return
	}
	applyPerCornerMaskNRGBAInPlace(dst, ptl, ptr, pbr, pbl)
	if tx == nil || tx.id == 0 || tx.pw != pw || tx.ph != ph {
		evictRoundedDynamicTextures(roundedDynMaxTexEntries - 1)
		tx = uploadScaled(k, dst, dw, dh, true)
	} else {
		tx.w, tx.h = dw, dh
		check(api.UpdateTexture(tx.id, &tx.src, &dst.Pix[0], int32(dst.Stride)))
	}
	tx.dynGen = gen
	recordBGRegion(dx, dy, dw, dh, 0, false)
	tx.draw(dx, dy, white)
}

// drawRoundedTex blits an existing *tex (e.g. from previewTexture) with smooth
// AA per-corner radii [tl, tr, br, bl]. Falls back cleanly to unmasked blit
// when radii are all 0 or CPU source pixels are unavailable.
func drawRoundedTex(t *tex, dx, dy, dw, dh int, tl, tr, br, bl int, cover bool) {
	if t == nil || t.id == 0 || dw < 1 || dh < 1 || t.w < 1 || t.h < 1 || renderer == 0 {
		return
	}
	t.frame = frame
	if tl > 0 || tr > 0 || br > 0 || bl > 0 {
		if t.srcNRGBA != nil {
			ck := t.cacheKey
			if ck == "" {
				ck = "tex:" + strconv.FormatUint(uint64(t.id), 16)
			}
			drawRoundedNRGBA(ck, t.srcNRGBA, dx, dy, dw, dh, tl, tr, br, bl, cover)
			return
		}
	}
	recordBGRegion(dx, dy, dw, dh, 0, false)
	src := t.src
	if cover && t.w*dh != t.h*dw {
		sw, sh := int(t.src.W), int(t.src.H)
		sx, sy := 0, 0
		if sw*dh > sh*dw {
			nw := max(1, sh*dw/dh)
			sx = (sw - nw) / 2
			sw = nw
		} else {
			nh := max(1, sw*dh/dw)
			sy = (sh - nh) / 2
			sh = nh
		}
		src = rr(int(t.src.X)+sx, int(t.src.Y)+sy, sw, sh)
	}
	dst := rr(dx, dy, dw, dh)
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	check(api.RenderCopy(renderer, t.id, &src, &dst))
}

// drawPCAssetRounded renders an embedded assets/pc/* SVG or PNG with smooth
// AA per-corner rounding [tl, tr, br, bl].
func drawPCAssetRounded(name string, dx, dy, dw, dh, tl, tr, br, bl int, cover bool) bool {
	if dw < 1 || dh < 1 {
		return false
	}
	assetPath := resolvePCAssetPath(name)
	if assetPath == "" {
		return false
	}
	if renderer == 0 || api.CreateTexture == nil {
		return true
	}
	if tl <= 0 && tr <= 0 && br <= 0 && bl <= 0 {
		return drawPCAsset(assetPath, dx, dy, dw, dh)
	}
	scale := currentDPIScale()
	pw := min(roundedMediaMaxDim, max(1, int(math.Round(float64(dw)*scale))))
	ph := min(roundedMediaMaxDim, max(1, int(math.Round(float64(dh)*scale))))
	ptl := int(math.Round(float64(max(0, tl)) * scale))
	ptr := int(math.Round(float64(max(0, tr)) * scale))
	pbr := int(math.Round(float64(max(0, br)) * scale))
	pbl := int(math.Round(float64(max(0, bl)) * scale))
	k := roundedCacheKey("pc:"+assetPath, pw, ph, ptl, ptr, pbr, pbl, cover)
	if tx := textures[k]; tx != nil && tx.id != 0 {
		recordBGRegion(dx, dy, dw, dh, 0, false)
		tx.w, tx.h = dw, dh
		tx.draw(dx, dy, white)
		return true
	}
	im, ok := loadPCAssetNRGBA(assetPath, pw, ph)
	if !ok || im == nil {
		return false
	}
	drawRoundedNRGBA("pc:"+assetPath, im, dx, dy, dw, dh, tl, tr, br, bl, cover)
	return true
}
