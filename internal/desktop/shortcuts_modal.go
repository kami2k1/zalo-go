package desktop

import "strings"

type shortcutItem struct {
	label string
	keys  []string
}

type shortcutSection struct {
	title string
	items []shortcutItem
}

type shortcutsModalState struct {
	open       bool
	scroll     int
	maxScroll  int
	hoverClose bool
}

var shortcutsUI shortcutsModalState

func openShortcutsModal() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	shortcutsUI.open = true
	shortcutsUI.scroll = 0
	shortcutsUI.hoverClose = false
	wakeUI()
}

func shortcutsModalOpen() bool {
	return shortcutsUI.open
}

func closeShortcutsModal() {
	if !shortcutsUI.open {
		return
	}
	shortcutsUI.open = false
	shortcutsUI.hoverClose = false
	wakeUI()
}

func shortcutSections() []shortcutSection {
	withWin := settingsUI.prefs.HotkeyScreenshotWithWin
	if strings.TrimSpace(withWin) == "" {
		withWin = "Ctrl + Alt + S"
	}
	noWin := settingsUI.prefs.HotkeyScreenshotNoWin
	if strings.TrimSpace(noWin) == "" {
		noWin = "Ctrl + Alt + A"
	}
	splitCombo := func(s string) []string {
		parts := strings.Split(s, "+")
		out := make([]string, 0, len(parts))
		for _, pt := range parts {
			if t := strings.TrimSpace(pt); t != "" {
				out = append(out, t)
			}
		}
		if len(out) == 0 {
			return []string{s}
		}
		return out
	}
	return []shortcutSection{
		{
			title: "Chung",
			items: []shortcutItem{
				{label: "Tìm kiếm hội thoại và tin nhắn", keys: []string{"Ctrl", "F"}},
				{label: "Tìm kiếm nhanh", keys: []string{"Ctrl", "K"}},
				{label: "Khóa màn hình Zalo", keys: []string{"Ctrl", "L"}},
				{label: "Mở Cài đặt", keys: []string{"Ctrl", ","}},
				{label: "Thoát Zalo", keys: []string{"Ctrl", "Q"}},
			},
		},
		{
			title: "Điều hướng",
			items: []shortcutItem{
				{label: "Chuyển sang tab Tin nhắn", keys: []string{"Alt", "1"}},
				{label: "Chuyển sang Danh sách bạn bè", keys: []string{"Alt", "2"}},
				{label: "Chuyển sang Danh sách nhóm", keys: []string{"Alt", "3"}},
				{label: "Hội thoại trước / tiếp theo", keys: []string{"Alt", "↑ / ↓"}},
				{label: "Tạo nhóm trò chuyện mới", keys: []string{"Ctrl", "N"}},
			},
		},
		{
			title: "Nhắn tin & Soạn thảo",
			items: []shortcutItem{
				{label: "Gửi tin nhắn", keys: []string{"Enter"}},
				{label: "Xuống dòng khi soạn", keys: []string{"Shift", "Enter"}},
				{label: "Đưa con trỏ vào ô nhập tin nhắn", keys: []string{"Ctrl", "I"}},
				{label: "Bật / tắt định dạng văn bản", keys: []string{"Ctrl", "Shift", "X"}},
				{label: "Tìm tin nhắn trong hội thoại hiện tại", keys: []string{"Ctrl", "Shift", "F"}},
				{label: "Chèn tin nhắn nhanh", keys: []string{"/"}},
				{label: "Nhắc tên thành viên trong nhóm", keys: []string{"@"}},
			},
		},
		{
			title: "Chụp màn hình",
			items: []shortcutItem{
				{label: "Chụp màn hình KHÔNG kèm cửa sổ Zalo", keys: splitCombo(noWin)},
				{label: "Chụp màn hình kèm cửa sổ Zalo", keys: splitCombo(withWin)},
			},
		},
		{
			title: "Trình xem ảnh & Video",
			items: []shortcutItem{
				{label: "Ảnh trước / Ảnh tiếp theo", keys: []string{"← / →"}},
				{label: "Xoay ảnh cùng / ngược chiều kim đồng hồ", keys: []string{"R / Shift+R"}},
				{label: "Phóng to / Thu nhỏ", keys: []string{"+ / -"}},
				{label: "Đóng trình xem", keys: []string{"Esc"}},
			},
		},
	}
}

func shortcutsModalBounds() (x, y, w, h int) {
	w = min(440, max(320, W-32))
	h = min(560, max(340, H-40))
	return (W - w) / 2, (H - h) / 2, w, h
}

func shortcutsCloseRect(x, y, w int) rect {
	return rr(x+w-42, y+8, 32, 32)
}

func drawShortcutsModal() {
	if !shortcutsUI.open {
		return
	}
	p := theme
	x, y, w, h := shortcutsModalBounds()
	tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
	drawOverlayShadow(x, y, w, h, 4)
	box(x-1, y-1, w+2, h+2, 5, p.line)
	box(x, y, w, h, 4, p.bg)

	// Header (48px)
	const hdrH = 48
	str(x+16, y+hdrH/2, 16, "Danh sách phím tắt", p.fg, 1)
	cr := shortcutsCloseRect(x, y, w)
	if shortcutsUI.hoverClose || rectHas(cr, pointerX, pointerY) {
		box(int(cr.X), int(cr.Y), int(cr.W), int(cr.H), int(cr.W)/2, p.hover)
	}
	ico("Close_24_Line", int(cr.X+cr.W/2), int(cr.Y+cr.H/2), 18, p.fg)
	fill(x, y+hdrH-1, w, 1, p.line)

	bodyY := y + hdrH
	bodyH := max(100, h-hdrH)
	sections := shortcutSections()
	contentH := 12
	for _, sec := range sections {
		contentH += 34 + len(sec.items)*38 + 10
	}
	shortcutsUI.maxScroll = max(0, contentH-bodyH)
	shortcutsUI.scroll = max(0, min(shortcutsUI.maxScroll, shortcutsUI.scroll))

	clipPush(x, bodyY, w, bodyH)
	curY := bodyY + 12 - shortcutsUI.scroll
	for si, sec := range sections {
		if si > 0 {
			fill(x+16, curY-6, w-32, 1, p.lightLine)
		}
		str(x+16, curY+14, 14, sec.title, p.accent, 1)
		curY += 32
		for _, item := range sec.items {
			rowCY := curY + 19
			if rowCY+22 >= bodyY && rowCY-22 <= bodyY+bodyH {
				// Compute keycaps width from right to left so label trims cleanly.
				capW := 0
				for ki, k := range item.keys {
					kw := max(26, width(k, 12, 1)+14)
					capW += kw
					if ki > 0 {
						capW += 14 // "+" gap
					}
				}
				labelMax := max(80, w-32-capW-12)
				str(x+16, rowCY, 13, trim(item.label, labelMax, 13, 0), p.fg, 0)
				kx := x + w - 16 - capW
				for ki, k := range item.keys {
					if ki > 0 {
						center(kx+7, rowCY, 12, "+", p.sub, 0)
						kx += 14
					}
					kw := max(26, width(k, 12, 1)+14)
					box(kx, rowCY-12, kw, 24, 4, p.border)
					box(kx+1, rowCY-11, kw-2, 22, 3, p.field)
					center(kx+kw/2, rowCY, 12, k, p.fg, 1)
					kx += kw
				}
			}
			curY += 38
		}
		curY += 10
	}
	if shortcutsUI.maxScroll > 0 {
		drawScrollbar(x+w-7, bodyY+6, bodyH-12, contentH, bodyH, shortcutsUI.scroll)
	}
	clipPop()
}

func shortcutsModalClick(mx, my int) bool {
	if !shortcutsUI.open {
		return false
	}
	x, y, w, h := shortcutsModalBounds()
	if mx < x || mx >= x+w || my < y || my >= y+h || rectHas(shortcutsCloseRect(x, y, w), mx, my) {
		closeShortcutsModal()
		return true
	}
	return true
}

func shortcutsModalWheel(mx, my, dy int) bool {
	if !shortcutsUI.open {
		return false
	}
	if dy == 0 {
		return true
	}
	shortcutsUI.scroll = max(0, min(shortcutsUI.maxScroll, shortcutsUI.scroll-dy*36))
	return true
}

func shortcutsModalKey(code int, mods uint16) bool {
	if !shortcutsUI.open {
		return false
	}
	switch code {
	case 27: // Esc
		closeShortcutsModal()
	case 1073741905: // Down
		shortcutsUI.scroll = min(shortcutsUI.maxScroll, shortcutsUI.scroll+38)
	case 1073741906: // Up
		shortcutsUI.scroll = max(0, shortcutsUI.scroll-38)
	case 1073741902: // PageDown
		shortcutsUI.scroll = min(shortcutsUI.maxScroll, shortcutsUI.scroll+180)
	case 1073741899: // PageUp
		shortcutsUI.scroll = max(0, shortcutsUI.scroll-180)
	}
	return true
}
