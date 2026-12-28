package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	xdraw "golang.org/x/image/draw"
	"zalo-go/internal/inbox"
)

const maxClipboardImageBytes = 96 << 20

type globalMem struct {
	size   func(uintptr) uintptr
	lock   func(uintptr) uintptr
	unlock func(uintptr)
	copy   func(dst []byte, src uintptr)
}

func (m globalMem) read(h, maxSize uintptr) ([]byte, error) {
	if h == 0 {
		return nil, errors.New("empty clipboard handle")
	}
	n := m.size(h)
	if n == 0 {
		return nil, errors.New("empty clipboard data")
	}
	if maxSize == 0 || n > maxSize {
		return nil, errors.New("clipboard image exceeds size limit")
	}
	ptr := m.lock(h)
	if ptr == 0 {
		return nil, errors.New("clipboard lock failed")
	}
	defer m.unlock(h)
	buf := make([]byte, int(n))
	m.copy(buf, ptr)
	return buf, nil
}

func decodeClipboardImage(isPNG bool, data []byte) *image.NRGBA {
	if isPNG {
		return decodeViewerImage(data)
	}
	return decodeDIB(data)
}

func readClipboardImages(pngType uintptr, getData func(uintptr) uintptr, mem globalMem, maxSize uintptr) (*image.NRGBA, error) {
	sawImage := false
	var lastErr error
	for _, format := range []uintptr{pngType, 8, 17} {
		if format == 0 {
			continue
		}
		h := getData(format)
		if h == 0 {
			continue
		}
		sawImage = true
		src, err := mem.read(h, maxSize)
		if err != nil {
			lastErr = err
			continue
		}
		im := decodeClipboardImage(format == pngType, src)
		clear(src)
		if im != nil {
			return im, nil
		}
		lastErr = errors.New("invalid clipboard image")
	}
	if sawImage && lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}

// Accept only standard BGR/BGRA layouts, checking every stride before reading.
func decodeDIB(b []byte) *image.NRGBA {
	if len(b) < 40 {
		return nil
	}
	le := binary.LittleEndian
	header := int(le.Uint32(b))
	if header != 40 && header != 108 && header != 124 || header > len(b) || le.Uint16(b[12:]) != 1 {
		return nil
	}
	w, h := int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:])))
	bottomUp := h > 0
	if h < 0 {
		h = -h
	}
	if w < 1 || h < 1 || w > 8192 || h > 8192 || w*h > 24000000 {
		return nil
	}
	bits := int(le.Uint16(b[14:]))
	if bits != 24 && bits != 32 {
		return nil
	}
	mode := le.Uint32(b[16:])
	if mode != 0 && mode != 3 {
		return nil
	}
	offset := header
	if mode == 3 {
		if bits != 32 || len(b) < 52 || le.Uint32(b[40:]) != 0xff0000 || le.Uint32(b[44:]) != 0xff00 || le.Uint32(b[48:]) != 0xff {
			return nil
		}
		if header == 40 {
			offset += 12
		}
	}
	if le.Uint32(b[32:]) != 0 {
		return nil
	}
	stride := ((w*bits + 31) / 32) * 4
	if offset+stride*h > len(b) {
		return nil
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := y
		if bottomUp {
			sy = h - 1 - y
		}
		row := b[offset+sy*stride:]
		for x := 0; x < w; x++ {
			from, to := x*(bits/8), y*im.Stride+x*4
			im.Pix[to], im.Pix[to+1], im.Pix[to+2], im.Pix[to+3] = row[from+2], row[from+1], row[from], 255
		}
	}
	return im
}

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
		if !pasteFormattedDraft(text) {
			appendInput(text)
		}
		return
	}
	if online == nil {
		return
	}
	paths, pixels, err := clipboardMedia()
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
