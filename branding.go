package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/vector"
)

func setWindowIcon() {
	raw, e := files.ReadFile("assets/app.png")
	must(e)
	src, e := png.Decode(bytes.NewReader(raw))
	must(e)
	im := image.NewNRGBA(src.Bounds())
	draw.Draw(im, im.Bounds(), src, image.Point{}, draw.Src)
	var pin runtime.Pinner
	pin.Pin(&im.Pix[0])
	defer pin.Unpin()
	surface := api.CreateRGBSurfaceWithFormatFrom(&im.Pix[0], int32(im.Bounds().Dx()), int32(im.Bounds().Dy()), 32, int32(im.Stride), rgba32)
	if surface != 0 {
		api.SetWindowIcon(win, surface)
		api.FreeSurface(surface)
	}
}

func colorNRGBA(rgb uint32) color.NRGBA {
	return color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}
}

func wordmarkWidth() int {
	return (pcLoginLogoH*pcLoginLogoViewW + pcLoginLogoViewH/2) / pcLoginLogoViewH
}

// Render the original logo-new.svg path. This asset has a single group,
// translation and fill, and only absolute M/L/C/Z path commands.
func wordmark() *image.NRGBA {
	logoPath := pcAssets["logo-new"]
	if logoPath == "" {
		logoPath = "assets/logo-new.svg"
	}
	raw, e := files.ReadFile(logoPath)
	if e != nil {
		// Geometric GO mark for builds without the optional local artwork.
		raw = []byte(`<path d="M204,47 L163,47 L163,80 L204,80 L204,61 L185,61 L185,68 L196,68 L196,73 L171,73 L171,54 L204,54 Z M214,47 L256,47 L256,80 L214,80 Z M222,54 L222,73 L248,73 L248,54 Z"`)
	}
	svg := string(raw)
	_, pathData, ok := strings.Cut(svg, "<path d=\"")
	if !ok {
		panic("missing logo path")
	}
	pathData, _, _ = strings.Cut(pathData, "\"")
	paths := strings.Fields(pathData)

	fillRGB := pcBrandBlue
	if meta, ok := pcSVGMeta["logo-new"]; ok && meta.fill != 0 {
		fillRGB = meta.fill
	}

	viewW := float32(pcLoginLogoViewW)
	viewH := float32(pcLoginLogoViewH)
	dstH := pcLoginLogoH
	dstW := wordmarkWidth()

	raster := vector.NewRasterizer(dstW, dstH)
	number := func(s string) float32 { v, e := strconv.ParseFloat(s, 32); must(e); return float32(v) }
	point := func(s string) (float32, float32) {
		a, b, _ := strings.Cut(s, ",")
		return (number(a) - 158) * float32(dstW) / viewW, (number(b) - 44) * float32(dstH) / viewH
	}
	for i := 0; i < len(paths); i++ {
		verb := paths[i][0]
		if verb == 'Z' {
			raster.ClosePath()
			continue
		}
		x, y := point(paths[i][1:])
		switch verb {
		case 'M':
			raster.MoveTo(x, y)
		case 'L':
			raster.LineTo(x, y)
		case 'C':
			u, v := point(paths[i+1])
			a, b := point(paths[i+2])
			raster.CubeTo(x, y, u, v, a, b)
			i += 2
		default:
			panic("unsupported logo path")
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	raster.Draw(dst, dst.Rect, image.NewUniform(colorNRGBA(fillRGB)), image.Point{})
	return dst
}

func loginText(vi, en string) string {
	if currentLoginLang() == "EN" {
		return en
	}
	return vi
}

func wrapLoginLines(s string, maxW, sz, style, maxLines int) []string {
	s = strings.TrimSpace(s)
	if s == "" || maxW <= 0 {
		return nil
	}
	words := strings.Fields(s)
	if len(words) == 0 {
		return nil
	}
	var lines []string
	cur := ""
	for i, w := range words {
		cand := w
		if cur != "" {
			cand = cur + " " + w
		}
		if cur == "" || width(cand, sz, style) <= maxW {
			cur = cand
			continue
		}
		if maxLines > 0 && len(lines)+1 >= maxLines {
			rest := strings.Join(words[i:], " ")
			lines = append(lines, trim(cur+" "+rest, maxW, sz, style))
			cur = ""
			break
		}
		lines = append(lines, cur)
		cur = w
	}
	if cur != "" {
		lines = append(lines, trim(cur, maxW, sz, style))
	}
	return lines
}

func drawLoginCenteredWrapped(cx, topY, maxW, sz, style, lineH, maxLines int, s string, col uint32) int {
	lines := wrapLoginLines(s, maxW, sz, style, maxLines)
	y := topY
	for _, ln := range lines {
		center(cx, y, sz, ln, col, style)
		y += lineH
	}
	return y
}

func renderLogin(qr uintptr, phase string, failed, menu bool) {
	frame++
	evict()
	p := theme
	fill(0, 0, W, H, p.bg)

	l := computeLoginShellLayout(W, H, 100)

	// .login-title-bar (40px): Menu (40x40), Minimize (40x28 --BA10 hover), Close (40x28 --R55 hover).
	menuInk := p.iconPrimary
	if menu {
		fill(l.MenuBtn.X, l.MenuBtn.Y, l.MenuBtn.W, l.MenuBtn.H, p.tonalBg)
		menuInk = p.accent
	} else if loginViewHoverZone == "menu" {
		fill(l.MenuBtn.X, l.MenuBtn.Y, l.MenuBtn.W, l.MenuBtn.H, p.hover)
	}
	ico("icon-outline-menu", l.MenuBtn.cx(), l.MenuBtn.cy(), 22, menuInk)

	if loginViewHoverZone == "min" {
		tint(l.MinBtn.X, l.MinBtn.Y, l.MinBtn.W, l.MinBtn.H, shade(0x000000, 0xffffff), 26)
	}
	ico("Minus_24_Line", l.MinBtn.cx(), l.MinBtn.cy(), pcFont16, p.iconPrimary)

	closeInk := p.iconPrimary
	if loginViewHoverZone == "close" {
		fill(l.CloseBtn.X, l.CloseBtn.Y, l.CloseBtn.W, l.CloseBtn.H, p.closeHoverBg)
		closeInk = p.onColor
	}
	ico("Close_24_Line", l.CloseBtn.cx(), l.CloseBtn.cy(), pcFont16, closeInk)

	// Login y=40 32px no-network warning banner (.network-comp--no-network-banner)
	// OR preserved session-expired notice banner so logout/revocation reason stays visible.
	if loginViewNoNetwork {
		fill(0, pcLoginTitleH, W, 32, p.warnBg)
		fill(0, pcLoginTitleH+31, W, 1, p.borderWarn)
		msg := loginText("Không thể kết nối tới máy chủ. Vui lòng thử lại.", "Unable to connect to server. Please try again.")
		ico("Connection_Lost_24_Line", 18, pcLoginTitleH+16, 16, p.warning)
		str(32, pcLoginTitleH+16, pcFont12, trim(msg, max(40, W-42), pcFont12, 0), p.fg, 0)
	} else if loginViewNotice != "" && loginViewPhase != qrPhaseScanned {
		fill(0, pcLoginTitleH, W, 32, p.warnBg)
		fill(0, pcLoginTitleH+31, W, 1, p.borderWarn)
		ico("Info_24_Line", 18, pcLoginTitleH+16, 15, p.warning)
		str(32, pcLoginTitleH+16, pcFont12, trim(loginViewNotice, max(40, W-42), pcFont12, 0), p.fg, 0)
	}

	x := W / 2
	logoW := wordmarkWidth()
	k := key{5, logoW, pcLoginLogoH, "logo-new.svg"}
	logo := textures[k]
	if logo == nil {
		logo = upload(k, wordmark())
	}
	logo.draw(x-logoW/2, l.Logo.Y, white)

	headline := loginText("Quét mã QR để đăng nhập", "Scan QR code to log in")
	if loginViewPhase == qrPhaseRestoring {
		headline = loginText("Đang kiểm tra phiên đăng nhập", "Checking saved session")
	}
	center(x, l.Logo.bottom()+26, pcFontH4, headline, p.fg, 1)

	isScanned := loginViewPhase == qrPhaseScanned || phase == "Chờ xác nhận"
	if isScanned {
		// WaitingConfirm (.qr-ava-overlay > .qr-ava: 96x96px circular real avatar + 2px solid --border)
		ava := l.ScannedAva
		avaR := ava.W / 2
		box(ava.X-2, ava.Y-2, ava.W+4, ava.H+4, avaR+2, p.border)
		if loginScannedTex != 0 && renderer != 0 && api.RenderCopy != nil {
			area := rr(ava.X, ava.Y, ava.W, ava.H)
			check(api.RenderCopy(renderer, loginScannedTex, nil, &area))
		} else if strings.TrimSpace(loginViewScanned.DisplayName) != "" {
			drawFallbackAvatar("login-scan:"+loginViewScanned.UID+":"+loginViewScanned.DisplayName, loginViewScanned.DisplayName, ava.X, ava.Y, ava.W)
		} else {
			box(ava.X, ava.Y, ava.W, ava.H, avaR, p.tonalBg)
			ico("tab-contact", ava.cx(), ava.cy(), 44, p.accent)
		}
		nextY := ava.bottom() + 26
		if name := strings.TrimSpace(loginViewScanned.DisplayName); name != "" {
			center(x, nextY, pcFont16, trim(name, W-64, pcFont16, 1), p.fg, 1)
			nextY += 30
		} else {
			nextY += 16
		}
		awaitCopy := loginText(
			"Quét mã đăng nhập thành công. Vui lòng chọn “Đăng nhập” trên thiết bị di động của bạn",
			"QR code scanned successfully. Please tap “Log in” on your mobile device",
		)
		drawLoginCenteredWrapped(x, nextY, max(180, W*9/10), pcFontBody, 0, 21, 3, awaitCopy, p.sub)
	} else {
		qrFrame := l.QRFrame
		qrMask := l.QRMask
		rateRem := loginRateLimitRemaining(time.Now())
		isExpired := loginViewPhase == qrPhaseExpired

		// Draw QR frame (250x250, r=24, 1px --border) with optional padded QR image.
		box(qrFrame.X-1, qrFrame.Y-1, qrFrame.W+2, qrFrame.H+2, pcLoginQRR+1, p.border)
		if qr != 0 {
			box(qrFrame.X, qrFrame.Y, qrFrame.W, qrFrame.H, pcLoginQRR, p.onColor)
			pad := pcLoginQRPad
			area := rr(qrFrame.X+pad, qrFrame.Y+pad, max(1, qrFrame.W-2*pad), max(1, qrFrame.H-2*pad))
			check(api.RenderCopy(renderer, qr, nil, &area))
		} else {
			box(qrFrame.X, qrFrame.Y, qrFrame.W, qrFrame.H, pcLoginQRR, p.bg)
		}

		maskRGB := shade(0xffffff, 0x22262b)
		maskAlpha := shadeAlpha(212, 220) // --WA80 translucent mask keeping prior QR visible dimmed beneath

		switch {
		case rateRem > 0:
			// qrGenLimit: translucent mask + TriangleWarning_24_Filled + 1s countdown error
			boxAlpha(qrMask.X, qrMask.Y, qrMask.W, qrMask.H, pcLoginQRR, maskRGB, maskAlpha)
			strokeBoxAlpha(qrMask.X, qrMask.Y, qrMask.W, qrMask.H, pcLoginQRR, p.borderAlpha.rgb, p.borderAlpha.a)
			ico("TriangleWarning_24_Filled", qrMask.cx(), qrMask.cy()-14, 34, p.warning)
			center(qrMask.cx(), qrMask.cy()+22, pcFontSmall, loginText("Đã đạt giới hạn", "Limit reached"), p.fg, 1)
			limitMsg := fmt.Sprintf(loginText("Vui lòng quét lại mã sau %d giây", "Please scan again in %d seconds"), rateRem)
			drawLoginCenteredWrapped(x, qrMask.bottom()+14, W-56, pcFontSmall, 0, 18, 2, limitMsg, p.err)

		case isExpired || failed:
			// Expired / Failed QR: keep prior QR dimmed underneath translucent 264x264 r=24 .mask
			// with ReloadCircle + Retry_24_Line + "Bấm để tải lại" + word-wrapped error below.
			boxAlpha(qrMask.X, qrMask.Y, qrMask.W, qrMask.H, pcLoginQRR, maskRGB, maskAlpha)
			strokeBoxAlpha(qrMask.X, qrMask.Y, qrMask.W, qrMask.H, pcLoginQRR, p.borderAlpha.rgb, p.borderAlpha.a)
			rc := l.ReloadCircle
			rcBg := p.tonalBg
			if loginViewHoverZone == "qr-mask" {
				rcBg = p.btnTonalHover
			}
			box(rc.X, rc.Y-12, rc.W, rc.H, rc.W/2, rcBg)
			ico("Retry_24_Line", rc.cx(), rc.cy()-12, 34, p.accent)
			center(x, rc.bottom()+10, pcFontSmall, loginText("Bấm để tải lại", "Click to reload"), p.fg, 0)
			errMsg := phase
			if isExpired {
				errMsg = loginText("Mã QR đã hết hạn", "QR code has expired")
			} else if strings.TrimSpace(errMsg) == "" {
				errMsg = loginText("Chưa kết nối được. Vui lòng thử lại.", "Unable to connect. Please try again.")
			}
			drawLoginCenteredWrapped(x, qrMask.bottom()+14, W-56, pcFontSmall, 0, 18, 2, errMsg, p.err)

		case qr != 0:
			// #qrcode-ocr caption directly beneath QR frame
			ocrHi := loginText("Chỉ dùng để đăng nhập ", "Only used to log in to ")
			ocrSub := loginText("Zalo trên máy tính", "Zalo on PC")
			ocrTotal := width(ocrHi, pcFontSmall, 0) + width(ocrSub, pcFontSmall, 0)
			ocrX := x - ocrTotal/2
			str(ocrX, qrFrame.bottom()+16, pcFontSmall, ocrHi, p.accent, 0)
			str(ocrX+width(ocrHi, pcFontSmall, 0), qrFrame.bottom()+16, pcFontSmall, ocrSub, p.sub, 0)

		default:
			waitMsg := phase
			if loginViewPhase == qrPhaseLoading {
				waitMsg = loginText("Đang lấy mã QR", "Loading QR code")
			} else if loginViewPhase == qrPhaseRestoring {
				waitMsg = loginText("Đang kiểm tra phiên đăng nhập", "Checking saved session")
			}
			drawLoginCenteredWrapped(x, qrFrame.cy()-8, qrFrame.W-32, pcFontBody, 0, 20, 3, waitMsg, p.sub)
		}

		// 3-step instructions anchored to computeLoginShellLayout.Instructions (adapts to 420x620..644)
		instY := min(l.Instructions.Y+8, H-84)
		first := loginText("1.  Mở ứng dụng Zalo trên điện thoại của bạn", "1.  Open the Zalo app on your phone")
		prefix := loginText("2.  Chọn biểu tượng", "2.  Tap the icon")
		suffix := loginText("trên thanh tìm kiếm", "on the search bar")
		last := loginText("3.  Di chuyển camera và quét mã QR để đăng nhập", "3.  Point your camera and scan the QR code")
		maxLineW := max(width(first, pcFontBody, 0), width(last, pcFontBody, 0))
		left := max(16, x-min(pcLoginInstrMaxW, maxLineW)/2)
		str(left, instY, pcFontBody, trim(first, W-left-16, pcFontBody, 0), p.fg, 0)
		str(left, instY+30, pcFontBody, prefix, p.fg, 0)
		iconX := left + width(prefix, pcFontBody, 0) + 12
		ico("qr_code_20", iconX, instY+31, 20, p.fg)
		str(iconX+13, instY+30, pcFontBody, trim(suffix, max(40, W-iconX-29), pcFontBody, 0), p.fg, 0)
		str(left, instY+60, pcFontBody, trim(last, W-left-16, pcFontBody, 0), p.fg, 0)
	}

	if menu {
		// .zmenu-body.content-only (r=8, 1px --border, --shadow-overlay)
		panel, themeRow, langVIRow, langENRow, aboutRow := loginMenuRects()
		tint(panel.X+1, panel.Y+3, panel.W, panel.H, p.shadowOverlayDrop.rgb, p.shadowOverlayDrop.a)
		box(panel.X-1, panel.Y-1, panel.W+2, panel.H+2, pcMenuR+1, p.border)
		box(panel.X, panel.Y, panel.W, panel.H, pcMenuR, p.bg)

		str(panel.X+14, panel.Y+18, pcFontBody, "Zalo", p.fg, 1)
		fill(panel.X+8, panel.Y+33, panel.W-16, pcMenuSepH, p.lightLine)

		if loginViewHoverZone == "menu:theme" {
			box(themeRow.X, themeRow.Y, themeRow.W, themeRow.H, pcMenuItemR, p.hover)
		}
		str(themeRow.X+8, themeRow.cy(), pcFontBody, loginText("Giao diện sáng / tối", "Light / Dark theme"), p.fg, 0)

		fill(panel.X+8, panel.Y+76, panel.W-16, pcMenuSepH, p.lightLine)
		str(panel.X+14, panel.Y+91, pcFontFootnote, loginText("Ngôn ngữ", "Language"), p.sub, 1)

		curLang := currentLoginLang()
		if loginViewHoverZone == "menu:lang-vi" {
			box(langVIRow.X, langVIRow.Y, langVIRow.W, langVIRow.H, pcMenuItemR, p.hover)
		}
		str(langVIRow.X+8, langVIRow.cy(), pcFontBody, "Tiếng Việt", p.fg, 0)
		if curLang == "VI" {
			ico("Check_24_Line", langVIRow.right()-14, langVIRow.cy(), 16, p.accent)
		}

		if loginViewHoverZone == "menu:lang-en" {
			box(langENRow.X, langENRow.Y, langENRow.W, langENRow.H, pcMenuItemR, p.hover)
		}
		str(langENRow.X+8, langENRow.cy(), pcFontBody, "English", p.fg, 0)
		if curLang == "EN" {
			ico("Check_24_Line", langENRow.right()-14, langENRow.cy(), 16, p.accent)
		}

		fill(panel.X+8, panel.Y+166, panel.W-16, pcMenuSepH, p.lightLine)
		if loginViewHoverZone == "menu:about" {
			box(aboutRow.X, aboutRow.Y, aboutRow.W, aboutRow.H, pcMenuItemR, p.hover)
		}
		str(aboutRow.X+8, aboutRow.cy(), pcFontBody, loginText("Giới thiệu", "About"), p.fg, 0)

		persistLabel := loginText("Không lưu phiên trên máy này", "Session not saved on this device")
		if remember {
			persistLabel = loginText("Tự động lưu phiên trên máy này", "Auto-save session on this device")
		}
		str(panel.X+14, panel.bottom()-12, pcFontFootnote, trim(persistLabel, panel.W-28, pcFontFootnote, 0), p.sub, 0)
	}

	if loginViewAboutOpen {
		card, closeBtn := loginAboutDialogRects()
		tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
		box(card.X-1, card.Y-1, card.W+2, card.H+2, 9, p.border)
		box(card.X, card.Y, card.W, card.H, 8, p.bg)
		str(card.X+18, card.Y+24, pcFont16, loginText("Giới thiệu Zalo PC", "About Zalo PC"), p.fg, 1)
		fill(card.X, card.Y+44, card.W, 1, p.lightLine)
		ver := buildID
		if c := shortCommit(); c != "" && c != "unknown" {
			ver += " (" + c + ")"
		}
		str(card.X+18, card.Y+70, pcFontBody, loginText("Phiên bản: ", "Version: ")+trim(ver, card.W-110, pcFontBody, 0), p.fg, 0)
		str(card.X+18, card.Y+96, pcFontSmall, loginText("Ứng dụng Zalo trên máy tính", "Zalo desktop client"), p.sub, 0)
		sessCopy := loginText("Lưu phiên đăng nhập: Tắt", "Session persistence: Off")
		if remember {
			sessCopy = loginText("Lưu phiên đăng nhập: Bật", "Session persistence: On")
		}
		str(card.X+18, card.Y+120, pcFontSmall, trim(sessCopy, card.W-36, pcFontSmall, 0), p.sub, 0)
		btnBg := p.btnPrimary
		if loginViewHoverZone == "about:close" {
			btnBg = p.btnPrimaryHover
		}
		box(closeBtn.X, closeBtn.Y, closeBtn.W, closeBtn.H, 5, btnBg)
		center(closeBtn.cx(), closeBtn.cy(), pcFontBody, loginText("Đóng", "Close"), p.btnPrimaryFG, 1)
	}
}
