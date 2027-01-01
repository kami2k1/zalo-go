package desktop

import (
	"strings"
	"time"

	nativeclip "zalo-go/internal/clipboard"
)

var readOfficeClipboard = nativeclip.ReadOfficeImage

// PC 26.12.20, 312774–776 and 312848–850. Both paste handlers
// require an image and RTF before handing mixed text to the Excel flow.
// Never inspect the media channel from a search field or another dialog.
func pasteExcel(text string) bool {
	if focus != "draft" || editor.composing() || modalTitle != "" || social != nil || sheet != nil || len(menuItems) > 0 || settingsModalOpen() || bizOverlayOpen() || todoModalOpen() || shortcutsModalOpen() ||
		anyWave5PopoverOpen() || mainPhotoOverlayOpen() || isFullWidthNavTab(currentNavTab()) || screenLock.open() || groups == nil || selected < 0 || selected >= len(groups.rows) || selectedBlocked() || composerReadOnly() || groups.picking() {
		return false
	}
	if online != nil && online.c.ChatDisplayConfig().DisableExcelPastePrompt {
		return false
	}
	if settingsUI.prefs.ExcelPasteMode == "text" {
		return false
	}
	im := readOfficeClipboard(text)
	if im == nil {
		return false
	}
	if settingsUI.prefs.ExcelPasteMode == "image" {
		defer clear(im.Pix)
		previewPastedImage(im)
		return true
	}
	owner, sample, window := online, local, childChatContext
	// An existing network object can acquire a new session during login.
	sameSession := func() bool { return true }
	if owner != nil {
		client, archive, ctx := owner.c, owner.archive, owner.ctx
		sameSession = func() bool {
			return owner.c == client && owner.archive == archive && !owner.closed.Load() && (ctx == nil || ctx.Err() == nil) && !client.ChatDisplayConfig().DisableExcelPastePrompt
		}
	}
	target := groups.rows[selected]
	text = strings.ReplaceAll(text, "\r", "")
	d := newSheet("Chọn định dạng gửi", nil)
	d.setImage(im)
	if d.preview == nil {
		clear(im.Pix)
		d.close(false)
		return false
	}
	thumb := d.preview.srcNRGBA
	d.release = func() {
		if thumb != nil && thumb != im {
			clear(thumb.Pix)
		}
		clear(im.Pix)
		text = ""
	}
	choose := func(photo bool) {
		d.rows[0].checked, d.rows[1].checked = photo, !photo
		if photo {
			d.ok = "Chọn"
		} else {
			d.ok = "Gửi"
		}
	}
	d.addRadio("Gửi dạng hình", "", true, func() { choose(true) })
	d.addRadio("Gửi dạng chữ", "", false, func() { choose(false) })
	d.addCheckbox("", "Đặt mặc định cho lần kế tiếp", "Để điều chỉnh lại chế độ, chọn Cài đặt > Tin nhắn", false, func() { d.rows[2].checked = !d.rows[2].checked })
	choose(true)
	d.accept = func(_ string) {
		if sheet != d {
			return
		}
		if owner != online || sample != local || childChatContext != window || activeComposerThreadID() != target.ID || target.ID == "" ||
			groups.rows[selected].Direct != target.Direct || screenLock.open() || groups.picking() || selectedBlocked() || composerReadOnly() ||
			!sameSession() {
			d.close(false)
			return
		}
		mode := "image"
		if d.rows[0].checked {
			count := composerTrayCount()
			previewPastedImage(im)
			if composerTrayCount() <= count {
				return
			}
		} else {
			mode = "text"
			if !sendExcelText(text) {
				return
			}
		}
		if d.rows[2].checked {
			settingsUI.prefs.ExcelPasteMode = mode
			saveSettingsModalPrefs()
		}
		d.close(false)
	}
	return true
}

// Only the explicitly labeled Send button submits plain text. It must not
// also submit an existing draft, quoted message, marks, or staged files.
func sendExcelText(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if len(text) > draftLimit {
		notice("Nội dung quá dài")
		return false
	}
	row := groups.rows[selected]
	if local != nil {
		if !local.exec("INSERT INTO messages(cid,at,sender,body,self,image_no) VALUES(?,?,'Bạn',?,1,-1)", selected, time.Now().UnixMilli(), text) {
			return false
		}
		local.reload()
		return true
	}
	if live {
		if online == nil || !online.submit(operation{action: "send", id: row.ID, direct: row.Direct, text: text}) {
			return false
		}
		groups.latest()
		return true
	}
	sent[selected] = text
	return true
}

func (s *settingsModalState) drawExcelSettings(x, y, w, top, bottom int) int {
	y = s.drawCardHeader(x, y, w, "Hiển thị nội dung file Excel", "Định dạng khi sao chép file Excel sau đó dán vào Zalo")
	s.drawCardBox(x, y, w, 3*42)
	for i, choice := range []struct{ value, label string }{{"image", "Dạng hình"}, {"text", "Dạng chữ"}, {"ask", "Luôn hỏi"}} {
		if i > 0 {
			fill(x+16, y, w-32, 1, theme.lightLine)
		}
		y = s.drawRadioRow(x, y, w, "msg:excel:"+choice.value, choice.label, s.prefs.ExcelPasteMode == choice.value, top, bottom, func() {
			s.prefs.ExcelPasteMode = choice.value
			saveSettingsModalPrefs()
		})
	}
	return y + 18
}
