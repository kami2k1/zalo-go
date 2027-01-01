package desktop

import (
	"bytes"
	"image"
	"image/png"

	"github.com/kami2k1/zalo-api/model"
)

// Saved by the outermost child-chat context while it owns the selection.
var captureMainThread model.ID

// The native picker can outlive its source window. A screenshot must never
// become an attachment in another conversation or a replacement account.
type screenshotOrigin struct {
	owner         *network
	thread, cloud model.ID
	child         *popoutChatWindow
	accept        bool
}

func newScreenshotOrigin(accept bool) screenshotOrigin {
	o := screenshotOrigin{owner: online, child: childChatContext, accept: accept}
	if accept {
		o.thread = activeComposerThreadID()
	}
	if online != nil && online.c != nil && online.c.ChatDisplayConfig().SendToMeEnabled {
		o.cloud = cloudOfMeThreadID(online.c)
	}
	return o
}

func (o screenshotOrigin) validWindow() bool {
	if o.owner == nil || o.owner != online || o.owner.closed.Load() || screenLock.open() {
		return false
	}
	return o.child == nil || o.child.sub != nil && !o.child.sub.closing && findPopoutChatByThreadID(o.thread) == o.child
}

func (o screenshotOrigin) canAccept() bool {
	if !o.accept || o.thread == "" || !o.validWindow() || groups == nil || !chatAccess(o.thread) {
		return false
	}
	slot := selected
	if o.child != nil {
		slot = o.child.slot
	}
	return slot >= 0 && slot < len(groups.rows) && groups.rows[slot].ID == o.thread && !groups.rows[slot].Left && !groups.rows[slot].Removed
}

func (o screenshotOrigin) canSendToMe() bool {
	return o.cloud != "" && o.validWindow() && o.owner.c != nil && o.owner.c.ChatDisplayConfig().SendToMeEnabled &&
		cloudOfMeThreadID(o.owner.c) == o.cloud && chatAccess(o.cloud)
}

func (o screenshotOrigin) inComposer(fn func()) {
	if o.child != nil {
		withChildChatContext(o.child, fn)
		o.child.sub.dirty = true
		return
	}
	fn()
}

func (o screenshotOrigin) refocus() {
	if shouldHideSubWindowOSInTests() || win == 0 {
		return
	}
	if o.child != nil {
		raiseWindowByID(o.child.sub.windowID)
	} else {
		raiseWindowByID(mainWindowID())
	}
}

func screenshotUpload(id model.ID, direct bool, data []byte, w, h int, caption string) operation {
	return operation{action: "upload", id: id, direct: direct, text: "[Hình ảnh]", file: &attachment{
		photo: true, capturePNG: data, width: w, height: h, caption: caption,
	}}
}

func (c *chatCrop) selectedPNG() (*image.NRGBA, []byte) {
	im, err := c.compositeSelection()
	if err != nil {
		notice("Chọn vùng ảnh lớn hơn")
		return nil, nil
	}
	var data bytes.Buffer
	if png.Encode(&data, im) != nil || data.Len() > maxUpload {
		clear(im.Pix)
		clear(data.Bytes())
		notice("Ảnh vượt giới hạn 8 MiB. Hãy chọn vùng nhỏ hơn.")
		return nil, nil
	}
	return im, data.Bytes()
}

// onCaptureResponseAccept stages a pasted photo. The user can remove it,
// add a caption or send it with the ordinary composer action.
func (c *chatCrop) acceptScreenshot() {
	if c == nil || c != crop || !c.origin.canAccept() {
		return
	}
	staged := false
	c.origin.inComposer(func() {
		if composerReadOnly() {
			notifyComposerReadOnlyReason()
			return
		}
		if groups.rows[selected].IsE2EE || online.isE2EE(c.origin.thread) {
			notice("Hội thoại mã hóa đầu cuối chưa hỗ trợ gửi bản rõ")
			return
		}
		im, packet := c.selectedPNG()
		if im == nil {
			return
		}
		defer clear(im.Pix)
		if !stageComposerPNG(im, packet, c.origin.owner) {
			clear(packet)
			return
		}
		focus = "draft"
		staged = true
	})
	if staged {
		closeCrop()
		c.origin.refocus()
	}
}

// Unlike Accept, send2me has an explicit, account-scoped destination and
// skips preview. It never submits an operation for the selected chat.
func (c *chatCrop) sendScreenshotToMe() {
	if c == nil || c != crop || !c.origin.canSendToMe() {
		return
	}
	im, packet := c.selectedPNG()
	if im == nil {
		return
	}
	defer clear(im.Pix)
	if !online.submit(screenshotUpload(c.origin.cloud, true, packet, im.Bounds().Dx(), im.Bounds().Dy(), "")) {
		clear(packet)
		return
	}
	closeCrop()
}
