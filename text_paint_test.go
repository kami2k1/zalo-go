package main

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func TestTextVietnameseDiacriticsNFDNFC(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"nfc_upper_lower", "Tiếng Việt: Ă Â Đ Ê Ô Ơ Ư Ệ Ứ Ỡ Ẳ Ỷ Ỹ", "Tiếng Việt: Ă Â Đ Ê Ô Ơ Ư Ệ Ứ Ỡ Ẳ Ỷ Ỹ"},
		{"nfd_standard", "Tie\u0302\u0301ng Vie\u0323\u0302t o\u031b\u0300 u\u031b\u0309 a\u0306\u0303", "Tiếng Việt ờ ử ẵ"},
		{"non_canonical_tone_before_circumflex", "a\u0301\u0302 e\u0309\u0302 o\u0303\u0302 E\u0300\u0302", "ấ ể ỗ Ề"},
		{"non_canonical_precomposed_plus_mod", "á\u0302 à\u0306 ó\u031b ú\u031b", "ấ ằ ớ ứ"},
		{"math_bold_with_nfd", "𝐓𝐡𝐨̂𝐧𝐠 𝐛𝐚́𝐨", "Thông báo"},
		{"preserve_info_emoji", "Xem thêm ℹ️ ™️", "Xem thêm ℹ️ ™️"},
	}
	for _, tc := range cases {
		got := displayText(tc.in)
		if got != tc.want {
			t.Errorf("%s: displayText(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
		if w := width(tc.in, 15, 0); w <= 0 {
			t.Errorf("%s: expected positive width, got %d", tc.name, w)
		}
	}
	if width("Tie\u0302\u0301ng Vie\u0323\u0302t", 15, 0) != width("Tiếng Việt", 15, 0) {
		t.Fatalf("NFD and NFC logical width diverged: %d vs %d",
			width("Tie\u0302\u0301ng Vie\u0323\u0302t", 15, 0), width("Tiếng Việt", 15, 0))
	}
	// Verify every Vietnamese stacked uppercase letter has a valid glyph in the bundled font.
	f := getFace(0, 15)
	for _, r := range "ĂÂĐÊÔƠƯẮẰẲẴẶẤẦẨẪẬẾỀỂỄỆỐỒỔỖỘỚỜỞỠỢỨỪỬỮỰ" {
		if _, ok := f.GlyphAdvance(r); !ok {
			t.Fatalf("missing Vietnamese glyph %c (U+%04X)", r, r)
		}
	}
}

func TestTextZWJAndSkinToneEmojiInlineWrap(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	atomicEmojis := []string{
		"🔥", "✅", "❤️", "🇻🇳", "/-heart", "/-li",
		"👍", "👍🏻", "👍🏽", "👍🏿", "👋🏼",
		"1️⃣", "1⃣",
		"👨‍👩‍👧‍👦", "👨‍❤️‍💋‍👨", "👨🏻‍❤️‍💋‍👨🏽",
		"👨‍💻", "👩🏽‍💻", "🏳️‍🌈",
	}
	for _, em := range atomicEmojis {
		ps := pieces(em)
		if len(ps) != 1 || ps[0].icon[1] == 0 {
			t.Errorf("emoji %q did not resolve as single atomic icon piece: %+v", em, ps)
		}
	}

	// Verify skin-tone tinting distinguishes light vs dark tones and ZWJ composites render non-empty.
	lightP := pieces("👍🏻")[0]
	darkP := pieces("👍🏿")[0]
	lightIm := compositeEmojiImage(lightP.icon, lightP.badge, lightP.tone)
	darkIm := compositeEmojiImage(darkP.icon, darkP.badge, darkP.tone)
	avgLuma := func(im *image.NRGBA) float64 {
		var sum float64
		var cnt int
		for i := 0; i < len(im.Pix); i += 4 {
			if im.Pix[i+3] > 128 {
				sum += 0.299*float64(im.Pix[i]) + 0.587*float64(im.Pix[i+1]) + 0.114*float64(im.Pix[i+2])
				cnt++
			}
		}
		if cnt == 0 {
			return 0
		}
		return sum / float64(cnt)
	}
	if avgLuma(lightIm) <= avgLuma(darkIm)+10 {
		t.Fatalf("expected 👍🏻 luma (%.1f) > 👍🏿 luma (%.1f)", avgLuma(lightIm), avgLuma(darkIm))
	}

	zwjP := pieces("👩🏽‍💻")[0]
	if zwjP.badge[1] == 0 {
		t.Fatalf("expected compound ZWJ 👩🏽‍💻 to carry secondary badge icon: %+v", zwjP)
	}
	zwjIm := compositeEmojiImage(zwjP.icon, zwjP.badge, zwjP.tone)
	if zwjIm.Bounds().Dx() != 32 || zwjIm.Bounds().Dy() != 32 || avgLuma(zwjIm) == 0 {
		t.Fatalf("invalid composite ZWJ bitmap")
	}

	// Inline Vietnamese + compound ZWJ/skin-tone wrapping & truncation ellipsis.
	sample := "Chào nhóm 👩🏽‍💻! Hôm nay họp lúc 14:30 👍🏽 tại 🇻🇳 cùng gia đình 👨‍👩‍👧‍👦 và kiểm tra tiến độ /-heart.\nDòng hai có liên kết https://zalo.me/g/abcdefgh1234567890xyz để kiểm tra ngắt dòng."
	const maxW = 190
	lines := wrapLines(sample, maxW, 15, 0, 0)
	if len(lines) < 4 {
		t.Fatalf("expected >=4 wrapped lines at width %d, got %d: %#v", maxW, len(lines), lines)
	}
	for i, line := range lines {
		if !utf8.ValidString(line) {
			t.Fatalf("line %d invalid UTF-8: %q", i, line)
		}
		if w := width(line, 15, 0); w > maxW {
			t.Fatalf("line %d width %d > maxW %d: %q", i, w, maxW, line)
		}
		// Must never leave an orphan ZWJ or stray Fitzpatrick skin-tone rune.
		for _, r := range line {
			if r == 0x200d || isSkinTone(r) {
				// Only legal when still part of a valid atomic emoji cluster.
				ps := pieces(line)
				for _, p := range ps {
					if p.text != "" && (strings.ContainsRune(p.text, 0x200d) || strings.ContainsFunc(p.text, isSkinTone)) {
						t.Fatalf("line %d leaked split ZWJ/skin-tone into text piece: %q", i, p.text)
					}
				}
				break
			}
		}
	}

	// MaxLines truncation ellipsis must fit strictly within maxW.
	capped := wrapLines(sample, maxW, 15, 0, 2)
	if len(capped) != 2 {
		t.Fatalf("expected 2 capped lines, got %d", len(capped))
	}
	if !strings.HasSuffix(capped[1], "…") {
		t.Fatalf("expected trailing ellipsis on capped line: %q", capped[1])
	}
	if w := width(capped[1], 15, 0); w > maxW {
		t.Fatalf("capped line width %d > maxW %d: %q", w, maxW, capped[1])
	}

	// Grapheme-safe single-line truncation never splits combining marks or ZWJ clusters.
	tr := truncateText("Xin chào 👩🏽‍💻 Tie\u0302\u0301ng Vie\u0323\u0302t 👨‍👩‍👧‍👦 dài lắm", 135, 15, 0)
	if !utf8.ValidString(tr) || !strings.HasSuffix(tr, "…") || width(tr, 15, 0) > 135 {
		t.Fatalf("invalid truncateText result: %q (w=%d)", tr, width(tr, 15, 0))
	}
}

func TestTextStyleMetricsBoldItalicUnderlineStrike(t *testing.T) {
	styles := []textStyle{
		textRegular,
		textSemibold,
		textBold,
		textItalic,
		textSemibold | textItalic,
		textBold | textItalic,
		textUnderline,
		textStrike,
		textBold | textUnderline | textStrike,
		textLight,
		textSemilight,
	}
	for _, sz := range []int{12, 14, 15, 16, 18} {
		for _, st := range styles {
			m := measureText("Tiếng Việt Ệ Ứ", sz, st)
			if m.width <= 0 || m.height <= 0 || m.ascent <= 0 || m.lineHeight < m.height {
				t.Fatalf("bad metrics sz=%d st=%d: %+v", sz, st, m)
			}
			if m.underlineY <= m.strikeY {
				t.Fatalf("expected underlineY (%d) > strikeY (%d) for sz=%d", m.underlineY, m.strikeY, sz)
			}
			if m.strokeH < 1 {
				t.Fatalf("expected strokeH >= 1, got %d", m.strokeH)
			}
		}
		if measureText("ABC", sz, textBold).width < measureText("ABC", sz, textRegular).width {
			t.Fatalf("expected bold width >= regular width at sz=%d", sz)
		}
	}
}

func TestPaintAntiAliasGeometryMasks(t *testing.T) {
	// Circular avatar mask 48x48: opaque interior, transparent corners, smooth AA rim & poles.
	if a := roundAlpha(24, 24, 48, 48, 24); a != 255 {
		t.Fatalf("circle center alpha = %d, want 255", a)
	}
	if a := roundAlpha(0, 0, 48, 48, 24); a != 0 {
		t.Fatalf("circle corner alpha = %d, want 0", a)
	}
	// Verify smooth anti-aliasing (intermediate alpha values along circumference, not jagged 0/255).
	aaPixels := 0
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			a := roundAlpha(x, y, 48, 48, 24)
			if a > 0 && a < 255 {
				aaPixels++
			}
		}
	}
	if aaPixels < 60 {
		t.Fatalf("expected smooth AA fringe on 48x48 circle, only found %d intermediate pixels", aaPixels)
	}
	// Pole pixel (0,24) should have smooth subpixel falloff rather than an un-antialiased 255 cliff.
	if pole := roundAlpha(0, 24, 48, 48, 24); pole == 0 || pole == 255 {
		t.Fatalf("expected smooth AA at circular avatar pole (0,24), got %d", pole)
	}

	// Rounded rectangle corner meets straight edge seamlessly at (r, 0).
	if edge := cornerRectAlphaAt(8, 0, 100, 40, 8); edge != 255 {
		t.Fatalf("rounded rect straight edge join = %d, want 255", edge)
	}
	if corner := cornerRectAlphaAt(0, 0, 100, 40, 8); corner != 0 {
		t.Fatalf("rounded rect outer corner = %d, want 0", corner)
	}

	// 1px ring mask has transparent center and non-zero AA rim.
	if inner := ringAlphaAt(8, 8, 20, 10, 1.0); inner != 0 {
		t.Fatalf("expected hollow interior in 1px border ring, got %d", inner)
	}
	if rim := ringAlphaAt(9, 0, 20, 10, 1.0); rim < 180 {
		t.Fatalf("expected crisp 1px rim at top tangent, got %d", rim)
	}
}

func readPixelRGB(x, y int) uint32 {
	b := rr(x, y, 1, 1)
	var px [4]byte
	check(api.RenderReadPixels(renderer, &b, rgba32, &px[0], 4))
	return uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
}

func TestPaintPrimitivesSDLAndShadows(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldTheme, oldLive := W, H, theme, live
	defer func() { W, H, theme, live = oldW, oldH, oldTheme, oldLive }()
	live = false
	W, H = 960, 640
	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("texture leak after shutdown: %d alive", alive)
		}
	}()

	for _, mode := range []struct {
		name string
		pal  palette
	}{
		{"light", day},
		{"dark", night},
	} {
		theme = mode.pal
		frame++
		evict()
		fill(0, 0, W, H, theme.chat)

		// 1. Bubble with Zalo PC --shadow-bubble + incoming/outgoing tails.
		drawBubbleShadow(60, 40, 220, 72, cardR)
		box(60, 40, 220, 72, cardR, theme.received)
		drawBubbleTail(60, 40, false, theme.received)
		if got := readPixelRGB(150, 76); got != theme.received {
			t.Fatalf("%s received bubble interior got #%06x, want #%06x", mode.name, got, theme.received)
		}
		// Shadow pixel directly beneath bubble must be darker than plain canvas in light mode
		// (or distinct from plain canvas).
		shadowPx := readPixelRGB(150, 113)
		if shadowPx == theme.chat {
			t.Fatalf("%s expected bubble shadow at (150,113) distinct from canvas #%06x", mode.name, theme.chat)
		}
		// Incoming tail pixel left of bubble top must differ from plain canvas.
		tailPx := readPixelRGB(55, 44)
		if tailPx == theme.chat {
			t.Fatalf("%s expected incoming bubble tail at (55,44)", mode.name)
		}

		// Outgoing bubble + tail
		drawBubbleShadow(340, 40, 220, 72, cardR)
		box(340, 40, 220, 72, cardR, theme.sent)
		drawBubbleTail(340+220, 40, true, theme.sent)
		if got := readPixelRGB(450, 76); got != theme.sent {
			t.Fatalf("%s sent bubble interior got #%06x, want #%06x", mode.name, got, theme.sent)
		}
		if readPixelRGB(563, 44) == theme.chat {
			t.Fatalf("%s expected outgoing bubble tail at (563,44)", mode.name)
		}

		// 2. Crisp 1px rounded border + overlay shadow.
		drawOverlayShadow(60, 150, 240, 120, pcModalR)
		box(60, 150, 240, 120, pcModalR, theme.bg)
		strokeBox(60, 150, 240, 120, pcModalR, theme.btnPrimary)
		if got := readPixelRGB(180, 150); got != theme.btnPrimary {
			t.Fatalf("%s 1px top border got #%06x, want #%06x", mode.name, got, theme.btnPrimary)
		}
		if got := readPixelRGB(180, 210); got != theme.bg {
			t.Fatalf("%s interior inside strokeBox got #%06x, want #%06x", mode.name, got, theme.bg)
		}

		// 3. Smooth circular avatar + circle primitives.
		avatar(0, 620, 40, 48)
		circle(690, 40, 48, theme.btnPrimary)
		if got := readPixelRGB(714, 64); got != theme.btnPrimary {
			t.Fatalf("%s circle center got #%06x, want #%06x", mode.name, got, theme.btnPrimary)
		}
		if got := readPixelRGB(690, 40); got != theme.chat {
			t.Fatalf("%s circle outer corner leaked #%06x, want canvas #%06x", mode.name, got, theme.chat)
		}

		// 4. Nested clipPush / clipPop containment.
		clipPush(340, 150, 100, 80)
		clipPush(360, 160, 40, 40)
		fill(300, 140, 200, 120, theme.btnDanger)
		clipPop()
		clipPop()
		if got := readPixelRGB(380, 180); got != theme.btnDanger {
			t.Fatalf("%s clipped fill center got #%06x, want #%06x", mode.name, got, theme.btnDanger)
		}
		if got := readPixelRGB(350, 180); got != theme.chat {
			t.Fatalf("%s nested clip leaked outside inner rect: #%06x", mode.name, got)
		}

		// 5. Thin overlay scrollbar.
		fill(620, 150, 24, 160, theme.bg)
		drawScrollbar(636, 154, 152, 50, 10, 20)
		foundThumb := false
		for yy := 154; yy < 306; yy++ {
			if readPixelRGB(638, yy) != theme.bg {
				foundThumb = true
				break
			}
		}
		if !foundThumb {
			t.Fatalf("%s expected visible overlay scrollbar thumb", mode.name)
		}

		// 6. Vietnamese stacked diacritics, bold/italic/underline/strikethrough, ZWJ/skin-tone emoji.
		box(60, 310, 560, 280, cardR, theme.bg)
		drawStyledText(80, 340, 16, "Tiếng Việt NFD→NFC: Tie\u0302\u0301ng Vie\u0323\u0302t · Ấ Ầ Ẩ Ẫ Ậ Ế Ệ Ứ Ữ", theme.fg, textSemibold)
		drawStyledText(80, 372, 15, "Đậm (Bold) · Nghiêng · Gạch chân · Gạch ngang", theme.fg, textBold|textUnderline)
		drawStyledText(80, 402, 15, "Nghiêng tiếng Việt ớ ữ ệ", theme.fg, textItalic|textStrike)
		drawStyledText(80, 434, 15, "Emoji: 👍🏻 👍🏽 👍🏿 👩🏽‍💻 👨‍👩‍👧‍👦 🇻🇳 /-heart 1️⃣", theme.fg, textRegular)
		drawWrappedText(80, 464, 340, 14, "Kiểm tra ngắt dòng đa dòng với 👩🏽‍💻 tiếng Việt có dấu đầy đủ Ệ Ứ Ỡ và dấu ba chấm khi vượt quá số dòng cho phép trong khung chat Zalo PC.", theme.sub, textRegular, 3)

		// Verify tall Vietnamese diacritic texture isn't clipped vertically.
		tall := letters("Ấ Ầ Ệ Ứ Ữ", 1, 16)
		if tall == nil || tall.h < 18 || tall.w < 40 {
			t.Fatalf("%s unexpected tall Vietnamese glyph texture size: %+v", mode.name, tall)
		}
		// Verify italic texture renders non-zero without panicking or wrapping.
		ital := letters("Tiếng Việt ớ ữ fff", 5, 15)
		if ital == nil || ital.w <= plainWidth("Tiếng Việt ớ ữ fff", 15, 5) {
			t.Fatalf("%s italic texture width too tight: %+v", mode.name, ital)
		}

		api.RenderPresent(renderer)
		if outDir := os.Getenv("PAINT_SNAP_DIR"); outDir != "" {
			_ = os.MkdirAll(outDir, 0o755)
			snap(filepath.Join(outDir, "paint-primitives-"+mode.name+".png"))
		}
	}
}

func TestSDLDPIScaling100_125_150AndRendererParity(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldTheme, oldLive := W, H, theme, live
	defer func() { W, H, theme, live = oldW, oldH, oldTheme, oldLive }()
	live = false
	W, H = 960, 640

	// Validate normalization boundaries before SDL init.
	if normalizeDPIScale(0) != 1.0 || normalizeDPIScale(-2) != 1.0 || normalizeDPIScale(math.NaN()) != 1.0 || normalizeDPIScale(9.0) != 3.0 {
		t.Fatalf("unexpected normalizeDPIScale bounds")
	}

	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("DPI test leaked %d textures after shutdown", alive)
		}
	}()

	const label = "Tiếng Việt 👩🏽‍💻 125% / 150%"
	baseW := width(label, 15, 1)
	if baseW <= 0 {
		t.Fatalf("expected positive width at 100%% DPI")
	}

	var prevPW int
	for _, scale := range []float64{1.0, 1.25, 1.5} {
		setDPIScale(scale)
		if math.Abs(currentDPIScale()-scale) > 0.001 {
			t.Fatalf("currentDPIScale = %v, want %v", currentDPIScale(), scale)
		}
		if got := width(label, 15, 1); got != baseW {
			t.Fatalf("logical width changed at %.0f%% DPI: got %d, want %d", scale*100, got, baseW)
		}
		frame++
		evict()
		theme = day
		fill(0, 0, W, H, theme.bg)
		glyph := letters("Tiếng Việt Ệ", 1, 15)
		if glyph.pw <= prevPW && scale > 1.0 {
			t.Fatalf("expected physical glyph width to increase at %.0f%% DPI: prev=%d got=%d", scale*100, prevPW, glyph.pw)
		}
		if scale > 1.0 && glyph.pw <= glyph.w {
			t.Fatalf("expected physical pw (%d) > logical w (%d) at %.0f%% DPI", glyph.pw, glyph.w, scale*100)
		}
		prevPW = glyph.pw
		str(40, 60, 15, label, theme.fg, 1)
		box(40, 100, 180, 44, cardR, theme.btnPrimary)
		strokeBox(40, 100, 180, 44, cardR, theme.borderFocus)
		api.RenderPresent(renderer)
	}

	// Verify software vs GPU hardware renderer parity on light + dark themes.
	setDPIScale(1.0)
	var swLight, swDark uint32
	theme = day
	fill(0, 0, W, H, theme.chat)
	box(100, 100, 200, 80, cardR, theme.sent)
	swLight = readPixelRGB(200, 140)
	theme = night
	fill(0, 0, W, H, theme.chat)
	box(100, 100, 200, 80, cardR, theme.sent)
	swDark = readPixelRGB(200, 140)
	shutdown()

	if err := tryInitSDLMode(true, true); err != nil {
		t.Logf("GPU hardware renderer unavailable in this environment (software verified): %v", err)
		return
	}
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("GPU mode leaked %d textures after shutdown", alive)
		}
	}()
	if !accelerated {
		t.Fatalf("expected accelerated=true in GPU mode, driver=%s", rendererDriver)
	}
	theme = day
	frame++
	fill(0, 0, W, H, theme.chat)
	box(100, 100, 200, 80, cardR, theme.sent)
	if gpuLight := readPixelRGB(200, 140); gpuLight != swLight {
		t.Fatalf("light parity mismatch software=#%06x vs gpu(%s)=#%06x", swLight, rendererDriver, gpuLight)
	}
	theme = night
	frame++
	fill(0, 0, W, H, theme.chat)
	box(100, 100, 200, 80, cardR, theme.sent)
	if gpuDark := readPixelRGB(200, 140); gpuDark != swDark {
		t.Fatalf("dark parity mismatch software=#%06x vs gpu(%s)=#%06x", swDark, rendererDriver, gpuDark)
	}
}

func TestSDLMainThreadSafetyAndTextureCacheBounds(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldLive := W, H, live
	defer func() { W, H, live = oldW, oldH, oldLive }()
	live = false
	W, H = 800, 600
	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("texture leak after cache stress shutdown: %d alive", alive)
		}
	}()

	if !onSDLThread() {
		t.Fatalf("expected main test goroutine to own SDL thread")
	}

	// Off-thread SDL CreateTexture MUST panic instead of corrupting renderer state.
	var panicked bool
	var offThreadResult bool
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		offThreadResult = onSDLThread()
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = makeTexture(16, 16)
	}()
	wg.Wait()
	if offThreadResult {
		t.Fatalf("background goroutine must not report onSDLThread()==true")
	}
	if !panicked {
		t.Fatalf("expected makeTexture off SDL main thread to panic")
	}

	// runOnSDLThread marshals off-thread work cleanly onto main thread.
	ranOnMain := false
	wg.Add(1)
	go func() {
		defer wg.Done()
		runOnSDLThread(func() {
			ranOnMain = onSDLThread()
		})
	}()
	wg.Wait()
	if n := drainSDLQueue(); n != 1 || !ranOnMain {
		t.Fatalf("expected 1 queued callback to execute on SDL main thread, n=%d ranOnMain=%v", n, ranOnMain)
	}

	// Stress texture cache bounds: create 420 distinct text textures over several frames
	// and verify evict() enforces hard entry & pixel limits with zero leaked handles.
	for i := 0; i < 420; i++ {
		if i%40 == 0 {
			frame++
			evict()
		}
		_ = letters("Nhãn kiểm thử bộ nhớ #"+strings.Repeat("x", i%7)+string(rune('A'+i%26))+string(rune('0'+i/26%10))+string(rune('0'+i%10)), 0, 14)
	}
	frame += 4
	evict()
	if len(textures) > evictHardEntries {
		t.Fatalf("texture cache exceeded hard bound: len=%d > %d", len(textures), evictHardEntries)
	}
	// Overwriting an existing texture key must destroy the previous texture without leaking.
	k := key{5, 16, 16, "overwrite-test"}
	im := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	im.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	before := sdlTexAlive.Load()
	_ = upload(k, im)
	afterFirst := sdlTexAlive.Load()
	_ = upload(k, im)
	afterOverwrite := sdlTexAlive.Load()
	if afterOverwrite != afterFirst {
		t.Fatalf("upload overwrite leaked texture: before=%d first=%d overwrite=%d", before, afterFirst, afterOverwrite)
	}
}

type fakeSheetPanel struct {
	drew, clicked, scrolled, keyed, inputChanged, polled, closed int
}

func (f *fakeSheetPanel) draw(*deskSheet)                  { f.drew++ }
func (f *fakeSheetPanel) click(*deskSheet, int, int, bool) { f.clicked++ }
func (f *fakeSheetPanel) scroll(*deskSheet, int)           { f.scrolled++ }
func (f *fakeSheetPanel) key(*deskSheet, int, bool) bool   { f.keyed++; return true }
func (f *fakeSheetPanel) onInput(*deskSheet)               { f.inputChanged++ }
func (f *fakeSheetPanel) poll(*deskSheet) bool             { f.polled++; return true }
func (f *fakeSheetPanel) close()                           { f.closed++ }

func TestSheetInputScrollTabsControlsEscape(t *testing.T) {
	oldW, oldH, oldTheme := W, H, theme
	defer func() {
		dismissSheet()
		W, H, theme = oldW, oldH, oldTheme
	}()
	W, H = 1200, 760

	// 1. Form input: Vietnamese typing, selection, undo/redo, cursor, submit, Esc.
	var submitted string
	backCalled := false
	d := form("Đổi tên nhóm", "Nhập tên nhóm mới", "", "Lưu", func() { backCalled = true }, func(v string) { submitted = v })
	d.typeText("Nhóm dự án 👩🏽‍💻")
	if d.input != "Nhóm dự án 👩🏽‍💻" {
		t.Fatalf("typeText failed: %q", d.input)
	}
	d.key('a', true) // Ctrl+A
	d.typeText("Zalo PC")
	if d.input != "Zalo PC" {
		t.Fatalf("select-all replace failed: %q", d.input)
	}
	d.key('z', true) // Ctrl+Z undo
	if d.input != "Nhóm dự án 👩🏽‍💻" {
		t.Fatalf("undo failed: %q", d.input)
	}
	d.key('y', true) // Ctrl+Y redo
	if d.input != "Zalo PC" {
		t.Fatalf("redo failed: %q", d.input)
	}
	// Click primary button via footerMetrics to commit.
	b := d.bounds()
	fm := d.footerMetrics(b)
	d.click(b.x+int(fm.primary.X)+10, b.y+int(fm.primary.Y)+10)
	if submitted != "Zalo PC" {
		t.Fatalf("primary button commit failed: %q", submitted)
	}
	// Escape closes and triggers goBack.
	d.key(27, false)
	if sheet != nil || !backCalled {
		t.Fatalf("Escape should close sheet and invoke goBack")
	}

	// 2. Write-lock protects against Escape while async write is pending.
	d = newSheet("Đang lưu", nil)
	d.pending = make(chan sheetReply, 1)
	d.write = true
	d.key(27, false)
	if sheet == nil {
		t.Fatalf("Escape must not close sheet during in-flight write")
	}
	d.write = false
	d.pending = nil
	d.key(27, false)
	if sheet != nil {
		t.Fatalf("Escape should close sheet once write completes")
	}

	// 3. Tabs, toggles, checkboxes, radios, destructive primary, search clear, and scrolling.
	tabPicked := -1
	toggleVal := false
	checkVal := false
	radioVal := 0
	d = newSheet("Cài đặt nhóm", nil)
	d.hint, d.search = "Tìm thiết lập", true
	d.setTabs([]string{"Chung", "Quyền", "Nâng cao"}, 0, func(idx int) { tabPicked = idx })
	d.addToggle("outline-settings", "Duyệt thành viên mới", "", toggleVal, func() { toggleVal = !toggleVal })
	d.addCheckbox("outline-pin", "Cho phép thành viên ghim tin", "", checkVal, func() { checkVal = !checkVal })
	d.addRadio("Mọi người", "Tất cả thành viên", radioVal == 0, func() { radioVal = 0 })
	d.addRadio("Chỉ trưởng/phó nhóm", "Hạn chế nhắn tin", radioVal == 1, func() { radioVal = 1 })
	// Auto-detected toggle row ("Bật"/"Tắt") must preserve r.detail untouched.
	d.add("outline-settings", "Tự động duyệt", "Bật", func() {})
	for i := 0; i < 20; i++ {
		d.add("outline-info", "Mục tùy chọn "+strings.Repeat("a", i%3+1), "Chi tiết", func() {})
	}
	// Tab key cycles tabs cleanly.
	d.key(9, false)
	if d.activeTab != 1 || tabPicked != 1 {
		t.Fatalf("Tab key did not advance tab: active=%d picked=%d", d.activeTab, tabPicked)
	}
	// Toggle, checkbox, radio activation.
	d.selectAt(0)
	d.selectAt(1)
	d.selectAt(3)
	if !toggleVal || !checkVal || radioVal != 1 {
		t.Fatalf("control callbacks failed: toggle=%v check=%v radio=%d", toggleVal, checkVal, radioVal)
	}
	if kind, checked, showDetail := d.rowAccessory(d.rows[4]); kind != sheetControlToggle || !checked || showDetail {
		t.Fatalf("auto-detected toggle accessory mismatch: kind=%d checked=%v showDetail=%v", kind, checked, showDetail)
	}
	if d.rows[4].detail != "Bật" {
		t.Fatalf("row detail must remain untouched for callers, got %q", d.rows[4].detail)
	}
	// Scrolling clamps properly.
	d.scrollBy(12)
	if d.scroll <= 0 {
		t.Fatalf("expected positive scroll after scrollBy(12), got %d", d.scroll)
	}
	d.scrollBy(-100)
	if d.scroll != 0 {
		t.Fatalf("expected scroll clamped to 0, got %d", d.scroll)
	}
	// Search filtering + clear button click.
	d.typeText("Duyệt thành viên")
	if got := len(d.filtered()); got != 1 {
		t.Fatalf("expected 1 filtered row, got %d", got)
	}
	b = d.bounds()
	clr := d.inputClearRect(b)
	d.click(b.x+int(clr.X)+5, b.y+int(clr.Y)+5)
	if d.input != "" || len(d.filtered()) != len(d.rows) {
		t.Fatalf("search clear button failed: input=%q filtered=%d", d.input, len(d.filtered()))
	}

	// 4. Secret PIN masking & limit (4-digit default & 6-digit app lock).
	d = form("Nhập mã PIN", "4 chữ số", "", "Xác nhận", nil, func(string) {})
	d.secret = true
	d.typeText("12ab3456")
	if d.input != "" {
		t.Fatalf("non-digit input must be rejected for secret PIN: %q", d.input)
	}
	d.typeText("1234")
	d.typeText("5")
	if d.input != "1234" || d.entryPart(0, 4) != "●●●●" {
		t.Fatalf("4-digit secret PIN failed: input=%q masked=%q", d.input, d.entryPart(0, 4))
	}

	// 5. Destructive primary button detection.
	d = form("Giải tán nhóm", "Nhập tên nhóm", "", "Giải tán", nil, func(string) {})
	if !d.isDestructivePrimary() {
		t.Fatalf("expected destructive primary detection for 'Giải tán'")
	}

	// 6. Custom sheetPanel interface delegation + close lifecycle.
	fp := &fakeSheetPanel{}
	d = newSheet("GIF", nil)
	d.panel = fp
	d.scrollBy(1)
	d.click(10, 10)
	d.key('a', false)
	d.poll()
	dismissSheet()
	if fp.scrolled != 1 || fp.clicked != 1 || fp.keyed != 1 || fp.polled != 1 || fp.closed != 1 {
		t.Fatalf("sheetPanel hooks mismatch: %+v", fp)
	}
}

func TestSheetSDLRenderChromeLightAndDark(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldTheme, oldLive := W, H, theme, live
	defer func() {
		dismissSheet()
		W, H, theme, live = oldW, oldH, oldTheme, oldLive
	}()
	live = false
	W, H = 1000, 720
	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("sheet SDL render leaked %d textures", alive)
		}
	}()

	for _, mode := range []struct {
		name string
		pal  palette
	}{
		{"light", day},
		{"dark", night},
	} {
		theme = mode.pal
		d := form("Quản lý quyền nhóm", "Tìm quyền hoặc cài đặt...", "Duyệt", "Xóa nhóm", func() {}, func(string) {})
		d.search = true
		d.setTabs([]string{"Quyền chung", "Thành viên", "Bảo mật"}, 0, nil)
		d.addToggle("outline-settings", "Duyệt thành viên mới", "", true, func() {})
		d.addToggle("outline-settings", "Khóa gửi tin nhắn", "", false, func() {})
		d.addCheckbox("outline-pin", "Cho phép ghim tin nhắn", "Tất cả thành viên", true, func() {})
		d.addRadio("Mọi người đều có thể nhắn tin", "", true, func() {})
		d.addRadio("Chỉ trưởng và phó nhóm", "", false, func() {})
		for i := 0; i < 8; i++ {
			d.add("outline-info", "Thiết lập mở rộng", "Mô tả tiếng Việt có dấu", func() {})
		}
		d.status = "Vui lòng xác nhận trước khi tiếp tục"
		d.hover(0, 0)

		frame++
		evict()
		fill(0, 0, W, H, theme.chat)
		d.draw()

		b := d.bounds()
		fm := d.footerMetrics(b)
		c := chromeTokens()

		// Verify modal header divider at y+modalHdrH.
		if got := readPixelRGB(b.x+b.w/2, b.y+sheetHeaderH); got != theme.line {
			t.Fatalf("%s modal header 1px divider got #%06x, want #%06x", mode.name, got, theme.line)
		}
		// Verify primary destructive button uses exact Zalo PC danger color.
		if got := readPixelRGB(b.x+int(fm.primary.X)+6, b.y+int(fm.primary.Y)+6); got != c.btnDanger {
			t.Fatalf("%s danger primary button got #%06x, want #%06x", mode.name, got, c.btnDanger)
		}
		// Verify secondary cancel button uses exact Zalo PC neutral color.
		if got := readPixelRGB(b.x+int(fm.cancel.X)+6, b.y+int(fm.cancel.Y)+6); got != c.btnSecondary {
			t.Fatalf("%s cancel secondary button got #%06x, want #%06x", mode.name, got, c.btnSecondary)
		}

		// Also verify non-destructive primary button uses exact Zalo PC blue (#0068ff light / #005ae0 dark),
		// and clear search filter so the saved snapshot showcases all controls + scrollbar.
		d.ok = "Lưu thay đổi"
		d.dangerPrimary = false
		d.input = ""
		d.entry = draftEditor{}
		frame++
		fill(0, 0, W, H, theme.chat)
		d.draw()
		fm = d.footerMetrics(b)
		if got := readPixelRGB(b.x+int(fm.primary.X)+6, b.y+int(fm.primary.Y)+6); got != c.btnPrimary {
			t.Fatalf("%s primary blue button got #%06x, want #%06x", mode.name, got, c.btnPrimary)
		}

		api.RenderPresent(renderer)
		if outDir := os.Getenv("PAINT_SNAP_DIR"); outDir != "" {
			_ = os.MkdirAll(outDir, 0o755)
			snap(filepath.Join(outDir, "sheet-modal-"+mode.name+".png"))
		}
		dismissSheet()
	}
}
