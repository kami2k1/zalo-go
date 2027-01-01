package desktop

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	xdraw "golang.org/x/image/draw"
	nativeclip "zalo-go/internal/clipboard"
	"zalo-go/internal/inbox"
)

// Clipboard media is requested only by an explicit Paste action in the
// composer. Keep it in memory until the user sends it or closes the preview.
func pasteDraft() {
	if focus == "search" || focus == "find" || focus == "contact-search" {
		appendInput(clipboard())
		return
	}
	if len(people) == 0 || selected < 0 || composerReadOnly() || quickEmojiSettingOpen() || screenLock.open() {
		return
	}
	if groups == nil || selected >= len(groups.rows) || groups.picking() || selectedBlocked() {
		appendInput(clipboard())
		return
	}
	text := clipboard()
	if text != "" {
		if pasteExcel(text) {
			return
		}
		if !pasteFormattedDraft(text) {
			appendInput(text)
		}
		return
	}
	if online == nil {
		return
	}
	paths, pixels, err := nativeclip.ReadMedia(maxAttachments)
	if err != nil {
		notice("Không đọc được ảnh hoặc tệp từ bộ nhớ tạm")
		return
	}
	if len(paths) > 0 {
		prepareFiles(paths, true)
		return
	}
	if pixels == nil {
		notice("Không có nội dung có thể dán")
		return
	}
	previewPastedImage(pixels)
}
func previewPastedImage(im *image.NRGBA) {
	if im == nil || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	if composerReadOnly() {
		notifyComposerReadOnlyReason()
		return
	}
	slot := selected
	target := groups.rows[slot]
	if target.Left {
		notice("Bạn không thể gửi tin nhắn vào nhóm được nữa")
		return
	}
	if selectedSendLocked() {
		notice("Chỉ trưởng/phó nhóm được gửi tin nhắn vào nhóm")
		return
	}
	if selectedPeerBlocked() {
		notice("Bỏ chặn để gửi tin nhắn tới người này")
		return
	}
	var data bytes.Buffer
	if png.Encode(&data, im) != nil || data.Len() > maxUpload {
		clear(data.Bytes())
		notice("Ảnh dán vượt giới hạn 8 MiB hoặc không hợp lệ")
		return
	}
	pngCopy := bytes.Clone(data.Bytes())
	clear(data.Bytes())
	if !stagePastedImageInComposer(im, pngCopy) {
		clear(pngCopy)
		return
	}
	focus = "draft"
}

func sendPastedPNGAsync(target inbox.Row, name string, payload []byte, w, h int, caption string) {
	if len(payload) == 0 {
		return
	}
	if local != nil {
		clear(payload)
		if groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == target.ID {
			text := "[Hình ảnh]"
			if strings.TrimSpace(caption) != "" {
				text = "[Hình ảnh] " + strings.TrimSpace(caption)
			}
			local.post(selected, text, "", 0)
		}
		return
	}
	if online == nil || online.c == nil || groups == nil {
		clear(payload)
		return
	}
	store := groups.store
	c := online.c
	baseCtx := online.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	go func() {
		defer clear(payload)
		reqCtx, cancel := context.WithTimeout(baseCtx, 90*time.Second)
		defer cancel()
		a := model.ID(target.ID)
		if target.Direct {
			a = model.ID(strings.TrimPrefix(target.ID.String(), "u"))
		} else if store != nil && store.Left(target.ID) {
			runOnSDLThread(func() { notice("Bạn không thể gửi tin nhắn vào nhóm được nữa") })
			return
		}
		res, e := c.File.SendPhotoDirect(reqCtx, zalo.SendPhotoReq{
			TargetID: a,
			IsGroup:  !target.Direct,
			Content:  payload,
			Caption:  caption,
			Width:    w,
			Height:   h,
			FileName: "image.png",
		})
		if e != nil || res == nil || res.MsgID.IsEmpty() {
			runOnSDLThread(func() { notice("Không thể gửi ảnh tới " + name) })
			return
		}
		if store != nil {
			store.Echo(event.GroupMessage{
				GroupID: target.ID,
				IsSelf:  true,
				Message: model.Message{
					MsgID:       res.MsgID,
					CliMsgID:    res.ClientID,
					UIDFrom:     c.SelfID(),
					SenderName:  "Bạn",
					MsgType:     model.MsgTypePhoto,
					Content:     "[Hình ảnh]",
					TimestampMS: time.Now().UnixMilli(),
				},
			})
		}
		runOnSDLThread(func() { notice("Đã gửi ảnh") })
	}()
}
func (d *deskSheet) setImage(im *image.NRGBA) {
	if im == nil {
		return
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return
	}
	factor := min(1.0, 444.0/float64(w), 212.0/float64(h))
	if factor < 1 {
		thumb := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(w)*factor)), max(1, int(float64(h)*factor))))
		xdraw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), im, im.Bounds(), xdraw.Src, nil)
		im = thumb
	}
	t := photoViewer{}
	t.setPixels(im)
	d.preview = t.full
}
