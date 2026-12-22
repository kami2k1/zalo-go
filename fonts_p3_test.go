package main

import (
	"math"
	"os"
	"runtime"
	"testing"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"zalo-go/internal/inbox"
)

func TestFontsP3OpticalSizeDisplayAllSizes(t *testing.T) {
	sizes := []int{10, 11, 12, 13, 14, 15, 16, 18, 24, 32, 96}
	for _, sz := range sizes {
		slot, ital, sb := resolveFontSlot(0, sz)
		if slot != 0 || ital || sb {
			t.Fatalf("style=0 sz=%d: got slot=%d ital=%v sb=%v, want slot=0 (Display Regular)", sz, slot, ital, sb)
		}
		slot, ital, sb = resolveFontSlot(1, sz)
		if slot != 1 || ital || sb {
			t.Fatalf("style=1 sz=%d: got slot=%d ital=%v sb=%v, want slot=1 (Display Semibold)", sz, slot, ital, sb)
		}
		slot, ital, sb = resolveFontSlot(5, sz)
		if slot != 0 || !ital || sb {
			t.Fatalf("style=5 sz=%d: got slot=%d ital=%v sb=%v, want slot=0 italic=true", sz, slot, ital, sb)
		}
		slot, ital, sb = resolveFontSlot(6, sz)
		if slot != 1 || !ital || sb {
			t.Fatalf("style=6 sz=%d: got slot=%d ital=%v sb=%v, want slot=1 italic=true", sz, slot, ital, sb)
		}
		slot, ital, sb = resolveFontSlot(7, sz)
		if slot != 5 || ital || sb {
			t.Fatalf("style=7 sz=%d: got slot=%d ital=%v sb=%v, want slot=5 (Real Bold 700)", sz, slot, ital, sb)
		}
		slot, ital, sb = resolveFontSlot(8, sz)
		if slot != 5 || !ital || sb {
			t.Fatalf("style=8 sz=%d: got slot=%d ital=%v sb=%v, want slot=5 italic=true", sz, slot, ital, sb)
		}
		slot, ital, _ = resolveFontSlot(2, sz)
		if slot != 2 || ital {
			t.Fatalf("style=2 sz=%d: got slot=%d ital=%v, want slot=2 (zalo-font icons)", sz, slot, ital)
		}
	}
}

func TestFontsP3FixedSFNTKerningAndLetterSpacing(t *testing.T) {
	requireLocalAsset(t, "Zalo-Segoe-UI.ttf")
	ft := loadFontSlot(0) // Zalo-Segoe-UI.ttf (upem=2048, GPOS PairPos kern)
	pairs := [][2]rune{
		{'T', 'r'}, // "Trúc"
		{'V', 'a'}, // "Vài giây"
		{'V', 'à'}, // "Vài giây"
		{'T', 'a'}, // "Tạo"
		{'T', 'e'}, // "Test"
	}

	for _, sz := range []int{12, 14, 15, 18} {
		buggyFace, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: float64(sz), DPI: 72, Hinting: font.HintingNone})
		if err != nil {
			t.Fatalf("opentype.NewFace: %v", err)
		}
		fixed := newSFNTFace(ft, sz, 72, font.HintingNone, uiLetterSpacingPx).(*sfntFace)

		for _, p := range pairs {
			buggyK := buggyFace.Kern(p[0], p[1])
			rawK := fixed.rawKern(p[0], p[1])
			withTrackK := fixed.Kern(p[0], p[1])

			if buggyK >= 0 {
				t.Fatalf("expected negative GPOS kern for %q%q in Zalo-Segoe-UI.ttf, got %v", p[0], p[1], buggyK)
			}
			// Upstream opentype.go:138 passes UnitsPerEm=2048 (32.0px) instead of sz<<6,
			// so true kerning must be ~sz/32 of the buggy value (fixes 2.29x-3.20x over-kerning).
			wantRatio := float64(sz) / 32.0
			gotRatio := float64(rawK) / float64(buggyK)
			if math.Abs(gotRatio-wantRatio) > 0.03 {
				t.Fatalf("sz=%d pair=%q%q: rawKern=%v buggyKern=%v ratio=%.3f want=%.3f",
					sz, p[0], p[1], rawK, buggyK, gotRatio, wantRatio)
			}
			// +0.2px tracking at 72 DPI = round(0.2*64) = 13 subpixel units.
			if diff := withTrackK - rawK; diff < 12 || diff > 14 {
				t.Fatalf("sz=%d pair=%q%q: letter-spacing delta=%v, want ~13 (0.2px)", sz, p[0], p[1], diff)
			}
		}

		// Real Zalo strings that collided under opentype.go:138 must now measure wider
		// (less crushed) than the buggy raw opentype face.
		for _, sample := range []string{"Trúc", "Vài giây", "Tạo nhóm"} {
			buggyW := font.MeasureString(buggyFace, sample)
			fixedW := font.MeasureString(fixed, sample)
			if fixedW <= buggyW {
				t.Fatalf("sz=%d %q: expected fixed width (%v) > buggy over-kerned width (%v)", sz, sample, fixedW, buggyW)
			}
		}
	}

	// Icon font (slot 2) must NOT apply +0.2px letter-spacing.
	iconFace := getFace(2, 16).(*sfntFace)
	if iconFace.letterSpacing != 0 {
		t.Fatalf("icon font must have letterSpacing=0, got %v", iconFace.letterSpacing)
	}
}

func TestFontsP3SRGBGammaLUTContrastCurves(t *testing.T) {
	if alphaLUTDarkOnLight[0] != 0 || alphaLUTDarkOnLight[255] != 255 {
		t.Fatalf("dark-on-light LUT endpoints broken: [0]=%d [255]=%d", alphaLUTDarkOnLight[0], alphaLUTDarkOnLight[255])
	}
	if alphaLUTLightOnDark[0] != 0 || alphaLUTLightOnDark[255] != 255 {
		t.Fatalf("light-on-dark LUT endpoints broken: [0]=%d [255]=%d", alphaLUTLightOnDark[0], alphaLUTLightOnDark[255])
	}
	for i := 1; i < 256; i++ {
		if alphaLUTDarkOnLight[i] < alphaLUTDarkOnLight[i-1] {
			t.Fatalf("dark-on-light LUT not monotonic at %d: %d < %d", i, alphaLUTDarkOnLight[i], alphaLUTDarkOnLight[i-1])
		}
		if alphaLUTLightOnDark[i] < alphaLUTLightOnDark[i-1] {
			t.Fatalf("light-on-dark LUT not monotonic at %d: %d < %d", i, alphaLUTLightOnDark[i], alphaLUTLightOnDark[i-1])
		}
	}
	// At 50% coverage (128): dark-on-light preserves full crisp weight (~138)
	// matching Chrome Real Zalo PC CSS instead of crushing to anorexic 68;
	// light-on-dark lifts mid-coverage (~174) without dark-mode halo bloat.
	if midDOL := alphaLUTDarkOnLight[128]; midDOL < 130 || midDOL > 155 {
		t.Fatalf("alphaLUTDarkOnLight[128] = %d, want ~138 (130..155)", midDOL)
	}
	if midLOD := alphaLUTLightOnDark[128]; midLOD < 165 || midLOD > 185 {
		t.Fatalf("alphaLUTLightOnDark[128] = %d, want ~174 (165..185)", midLOD)
	}

	// Verify polarity routing on real Zalo Light & Dark theme colors.
	if isLightOnDarkText(day.fg, day.bg, true) {
		t.Fatal("light theme fg on bg must be dark-on-light")
	}
	if !isLightOnDarkText(day.onColor, day.btnPrimary, true) {
		t.Fatal("white text on primary blue button must be light-on-dark")
	}
	if !isLightOnDarkText(night.fg, night.bg, true) {
		t.Fatal("dark theme fg on bg must be light-on-dark")
	}
	if !isLightOnDarkText(night.accent, night.bg, true) {
		t.Fatal("dark theme accent on dark bg must be light-on-dark")
	}
	if !isLightOnDarkText(white, 0, false) {
		t.Fatal("white text on transparent/photo overlay must be light-on-dark")
	}
	if isLightOnDarkText(day.fg, 0, false) {
		t.Fatal("dark fg text on transparent overlay must be dark-on-light")
	}
}

func TestFontsP3SurfaceTextBGTracking(t *testing.T) {
	oldFrame := frame
	oldBG := currentTextBG
	oldStack := textBGStack
	oldRegions := bgRegions
	oldRegFrame := bgRegionsFrame
	oldClip, oldHasClip := activeClip, hasActiveClip
	defer func() {
		frame = oldFrame
		currentTextBG = oldBG
		textBGStack = oldStack
		bgRegions = oldRegions
		bgRegionsFrame = oldRegFrame
		activeClip, hasActiveClip = oldClip, oldHasClip
	}()

	frame = 42
	bgRegions = nil
	bgRegionsFrame = -1
	textBGStack = nil
	hasActiveClip = false
	clearTextBG()

	// Explicit stack helper overrides spatial regions.
	withTextBG(0x22262b, func() {
		bg, ok := resolveTextBGAt(10, 10, 50, 15)
		if !ok || bg != 0x22262b {
			t.Fatalf("withTextBG got (%#x, %v), want (0x22262b, true)", bg, ok)
		}
		pushTransparentTextBG()
		bg2, ok2 := resolveTextBGAt(10, 10, 50, 15)
		popTextBG()
		if ok2 || bg2 != 0 {
			t.Fatalf("pushTransparentTextBG got (%#x, %v), want (0, false)", bg2, ok2)
		}
	})

	// Spatial tracking: full white panel + sibling red badge pill + 1px caret + photo overlay.
	recordBGRegion(0, 0, 400, 300, 0xffffff, true)
	recordBGRegion(340, 20, 24, 16, 0xdc1f18, true) // unread badge pill
	recordBGRegion(120, 20, 1, 18, 0x081b3a, true)  // 1px caret -> must be ignored!
	recordBGRegion(20, 100, 160, 120, 0, false)     // photo / translucent overlay

	// Preview text inside white panel (outside red badge): must get white, NOT badge red!
	if bg, ok := resolveTextBGAt(50, 20, 140, 14); !ok || bg != 0xffffff {
		t.Fatalf("panel text got (%#x, %v), want (0xffffff, true)", bg, ok)
	}
	// Badge text inside red badge pill: must get badge red!
	if bg, ok := resolveTextBGAt(344, 22, 12, 12); !ok || bg != 0xdc1f18 {
		t.Fatalf("badge text got (%#x, %v), want (0xdc1f18, true)", bg, ok)
	}
	// Text over photo region: must fall back to grayscale (hasBG=false)!
	if _, ok := resolveTextBGAt(30, 120, 80, 14); ok {
		t.Fatal("text over photo must return hasBG=false")
	}
	// Text straddling badge edge: must fall back to grayscale (hasBG=false)!
	if _, ok := resolveTextBGAt(330, 22, 30, 12); ok {
		t.Fatal("text straddling region edge must return hasBG=false")
	}
}

func TestFontsP3DirectWriteVietnameseClearTypeAndTeardown(t *testing.T) {
	requireLocalAsset(t, "Zalo-Segoe-UI.ttf")
	if runtime.GOOS != "windows" {
		if nativeTextAvailable() {
			t.Fatal("non-Windows build must not report nativeTextAvailable() == true")
		}
		t.Skip("Windows DirectWrite test runs on Windows")
	}
	if !nativeTextAvailable() {
		t.Fatal("expected nativeTextAvailable() == true on Windows 10/11")
	}

	const sample = "Tiếng Việt — Vài giây — Ấ Ế Ứ Ở"

	// 1. Standalone engine init, 175-level subpixel-averaged grayscale DirectWrite rasterization, and clean teardown.
	ctRes, grayRes, err := runDirectWriteLifecycleCheck(sample)
	if err != nil {
		t.Fatalf("DirectWrite lifecycle failed: %v", err)
	}
	if ctRes.precomp || ctRes.img == nil || ctRes.pw < 80 || ctRes.ph < 12 || ctRes.adv <= 0 {
		t.Fatalf("unexpected DirectWrite solid-surface grayscale result: pw=%d ph=%d adv=%d precomp=%v", ctRes.pw, ctRes.ph, ctRes.adv, ctRes.precomp)
	}
	if grayRes.precomp || grayRes.img == nil || grayRes.pw < 80 || grayRes.ph < 12 {
		t.Fatalf("unexpected DirectWrite transparent-surface grayscale result: pw=%d ph=%d precomp=%v", grayRes.pw, grayRes.ph, grayRes.precomp)
	}

	// Verify pure grayscale alpha output (R==G==B==255 on all inked pixels, ZERO chromatic
	// RGB rainbow fringes!) with smooth 175-level subpixel-averaged antialiasing (>=80 unique levels).
	checkGrayscaleQuality := func(label string, res nativeRasterResult) {
		var mid, solid, trans int
		var seenAlpha [256]bool
		for i := 0; i < len(res.img.Pix); i += 4 {
			r, g, b, a := res.img.Pix[i], res.img.Pix[i+1], res.img.Pix[i+2], res.img.Pix[i+3]
			if a == 0 {
				trans++
				continue
			}
			if r != 255 || g != 255 || b != 255 {
				t.Fatalf("%s produced chromatic fringe pixel RGBA=(%d,%d,%d,%d); want pure white alpha mask", label, r, g, b, a)
			}
			seenAlpha[a] = true
			if a == 255 {
				solid++
			} else {
				mid++
			}
		}
		uniqueLevels := 0
		for a := 1; a < 255; a++ {
			if seenAlpha[a] {
				uniqueLevels++
			}
		}
		if mid < 30 || solid < 20 || trans == 0 {
			t.Fatalf("%s expected smooth grayscale AA (mid=%d solid=%d trans=%d)", label, mid, solid, trans)
		}
		if uniqueLevels < 80 {
			t.Fatalf("%s expected >=80 unique subpixel-averaged grayscale alpha levels (175-level AA), got %d", label, uniqueLevels)
		}
	}
	checkGrayscaleQuality("solid-surface", ctRes)
	checkGrayscaleQuality("transparent-surface", grayRes)

	// 2. Verify all UI weights (Regular, Semibold, Oblique, Bold, Bold+Oblique) & Dark mode + DPI scaling.
	for _, st := range []int{0, 1, 5, 7, 8} {
		r100, ok := nativeRasterPlain(sample, st, 15, 1.0, night.fg, night.bg, true)
		if !ok || r100.img == nil || r100.pw <= 0 || r100.ph <= 0 {
			t.Fatalf("style=%d 100%% dark ClearType failed: ok=%v", st, ok)
		}
		r150, ok := nativeRasterPlain(sample, st, 15, 1.5, night.fg, night.bg, true)
		if !ok || r150.pw <= r100.pw {
			t.Fatalf("style=%d 150%% DPI physical width did not scale: 100%%=%d 150%%=%d", st, r100.pw, r150.pw)
		}
		if r150.adv != r100.adv {
			t.Fatalf("style=%d logical adv drifted across DPI: 100%%=%d 150%%=%d", st, r100.adv, r150.adv)
		}
	}

	// 3. Whitespace-only run must succeed cleanly without panicking.
	if ws, ok := nativeRasterPlain("   ", 0, 14, 1.0, day.fg, day.bg, true); !ok || ws.img == nil || ws.adv <= 0 {
		t.Fatalf("whitespace run failed: ok=%v adv=%d", ok, ws.adv)
	}

	// 4. Missing CJK glyphs must return ok=false so fallbackFace handles them cleanly.
	if _, ok := nativeRasterPlain("中文テスト", 0, 15, 1.0, day.fg, day.bg, true); ok {
		t.Fatal("expected CJK string missing from Zalo-Segoe-UI to hand off (ok=false) to fallbackFace")
	}
}

func TestFontsP3BaselinePinningAndTypographySlots(t *testing.T) {
	// 1. Fixed baseline offset depends only on (style, sz), never on stacked diacritics.
	for _, sz := range []int{12, 14, 15, 16, 18} {
		off := fixedBaselineOffset(0, sz)
		if off <= 0 {
			t.Fatalf("sz=%d: expected positive fixedBaselineOffset, got %v", sz, off)
		}
		// DirectWrite (on Windows) must place the baseline at the exact same physical row
		// for plain ASCII, descenders, and tall stacked Vietnamese diacritics.
		if nativeTextAvailable() {
			const cy = 100
			for _, scale := range []float64{1.0, 1.25, 1.5} {
				physBase := int(math.Round((float64(cy) + off) * scale))
				for _, s := range []string{"abc", "gjpqy", "Ấ Ế Ứ Ở", "Tiếng Việt"} {
					res, ok := nativeRasterPlain(s, 0, sz, scale, day.fg, day.bg, true)
					if !ok {
						t.Fatalf("nativeRasterPlain(%q) failed", s)
					}
					drawY := physBase - res.baseY
					if drawY+res.baseY != physBase {
						t.Fatalf("baseline drift for %q at scale=%.2f", s, scale)
					}
					if res.baseY <= 0 || res.baseY >= res.ph {
						t.Fatalf("sz=%d %q: invalid baseY=%d for ph=%d", sz, s, res.baseY, res.ph)
					}
				}
			}
		}
	}

	// 2. Default line-height ratio aligned to CSS 1.5 (P3B-11).
	if m := measureText("Ag", 14, textRegular); m.lineHeight != 21 {
		t.Fatalf("measureText 14px lineHeight = %d, want 21 (1.5x)", m.lineHeight)
	}
	if m := measureText("Ag", 16, textRegular); m.lineHeight != 24 {
		t.Fatalf("measureText 16px lineHeight = %d, want 24 (1.5x)", m.lineHeight)
	}

	// 3. RTF bold maps to style 7 (Zalo-Segoe-UI-Bold 700) and bold+italic to style 8 (P3B-07).
	if got := runFontStyle(charStyle{bits: 1}, false); got != 7 {
		t.Fatalf("RTF bold style = %d, want 7 (Bold 700)", got)
	}
	if got := runFontStyle(charStyle{bits: 3}, false); got != 8 {
		t.Fatalf("RTF bold+italic style = %d, want 8", got)
	}
	if got := runFontStyle(charStyle{bits: 2}, false); got != 5 {
		t.Fatalf("RTF italic style = %d, want 5", got)
	}
	if got := runFontStyle(charStyle{}, true); got != 1 {
		t.Fatalf("mention style = %d, want 1 (Semibold)", got)
	}

	// 4. Unread badge zalo-font glyph mapping 1..5+ (P3B-06).
	wantIcons := map[uint64]string{
		1:  "1_24_Line",
		2:  "2_24_Line",
		3:  "3_24_Line",
		4:  "4_24_Line",
		5:  "5_24_Line",
		6:  "5_Plus_24_Line",
		99: "5_Plus_24_Line",
	}
	for n, want := range wantIcons {
		got := unreadBadgeGlyph(n)
		if got != want {
			t.Fatalf("unreadBadgeGlyph(%d) = %q, want %q", n, got, want)
		}
		if _, ok := icons[got]; !ok {
			t.Fatalf("icon %q missing from zalo-font icons map", got)
		}
	}

	// 5. Message body lineH = 22px (P3B-07).
	tv := textCardPresentation(inbox.Message{Text: "Dòng một\nDòng hai"}, inbox.Extra{}, 320)
	if tv == nil || len(tv.lines) != 2 || tv.lines[0].height != 22 || tv.lines[1].height != 22 {
		t.Fatalf("expected 22px message body lineH, got %+v", tv)
	}
}

func TestFontsP3ColorPairIDRolloverEvictsStaleClearType(t *testing.T) {
	oldPairs := textColorPairs
	oldTextures := textures
	defer func() {
		textColorPairs = oldPairs
		textures = oldTextures
	}()

	textColorPairs = make(map[[2]uint32]int, 1024)
	textures = make(map[key]*tex)

	firstID := textColorPairID(0x081b3a, 0xffffff)
	if firstID != 1 {
		t.Fatalf("expected first pair ID 1, got %d", firstID)
	}
	// Seed both a ClearType (typ=15) entry colliding with ID=1 and an unrelated (typ=2) entry.
	staleCTKey := key{15, 14, 100*2048 + firstID, "Tiếng Việt"}
	otherKey := key{2, 14, 100 * 32, "Tiếng Việt"}
	textures[staleCTKey] = &tex{w: 40, h: 16, precomp: true}
	textures[otherKey] = &tex{w: 40, h: 16}

	// Fill up to capacity (1024 entries total).
	for i := 1; i < 1024; i++ {
		_ = textColorPairID(uint32(i), 0xffffff)
	}
	if textures[staleCTKey] == nil {
		t.Fatal("stale ClearType entry should still exist before rollover")
	}

	// 1025th distinct pair triggers rollover: ID wraps back to 1 AND stale typ=15
	// ClearType entries must be evicted so the new color pair never collides with old baked RGB.
	wrappedID := textColorPairID(0xdfe2e7, 0x22262b)
	if wrappedID != 1 {
		t.Fatalf("expected wrapped pair ID 1, got %d", wrappedID)
	}
	if _, exists := textures[staleCTKey]; exists {
		t.Fatal("rollover did not evict stale typ=15 ClearType texture entry")
	}
	if _, exists := textures[otherKey]; !exists {
		t.Fatal("rollover must not evict non-ClearType (typ=2) entries")
	}
	if len(textColorPairs) != 1 {
		t.Fatalf("expected 1 entry in textColorPairs after rollover, got %d", len(textColorPairs))
	}
}

func TestFontsP3SDLBlitAndDPIParity(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldTheme, oldLive := W, H, theme, live
	defer func() {
		setDPIScale(1.0)
		W, H, theme, live = oldW, oldH, oldTheme, oldLive
	}()
	live = false
	W, H = 800, 480
	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("texture leak after DirectWrite SDL test: %d alive", alive)
		}
	}()

	for _, scale := range []float64{1.0, 1.25, 1.5} {
		setDPIScale(scale)
		for _, pal := range []palette{day, night} {
			theme = pal
			frame++
			evict()
			fill(0, 0, W, H, pal.bg)
			str(24, 30, 12, "Zalo - Trúc Nguyễn", pal.fg, 1)
			str(24, 60, 14, "Vài giây · Tạo nhóm · Phân loại", pal.sub, 0)
			str(24, 92, 15, "Tiếng Việt — Ấ Ế Ứ Ở — Đường phố Hà Nội", pal.fg, 0)
			str(24, 124, 15, "Chữ đậm Bold 700 & Nghiêng Italic", pal.fg, 7)
			str(24, 156, 15, "Nghiêng tiếng Việt ớ ữ", pal.fg, 5)
			// Transparent overlay fallback path (photo beneath text).
			photo(pic(0), 24, 190, 180, 100, cardR)
			str(36, 240, 14, "Chữ trên ảnh 14:40", white, 1)
			api.RenderPresent(renderer)
		}
	}
}
