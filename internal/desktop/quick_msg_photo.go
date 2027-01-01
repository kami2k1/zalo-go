package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"net/http"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func (it *stagedComposerItem) submitQuickPhoto(target inbox.Row, slot int) bool {
	m := it.quickMedia
	if m != nil {
		if local != nil {
			return local.post(slot, "[Hình ảnh] "+m.label(), "", 0)
		}
		// The PC composer stages the first photo's raw, HD or normal URL in
		// that order. Its preview/thumbnail is not a sendable replacement.
		if online != nil && m.Type == 0 {
			for _, src := range []string{m.RawURL, m.HDURL, m.NormalURL} {
				if mediaURL(src) {
					return online.submit(operation{action: "upload", id: target.ID, direct: target.Direct, text: "[Hình ảnh]",
						file: &attachment{photo: true, quickPhotoURL: src, caption: it.caption}})
				}
			}
		}
	}
	notice("Ảnh tin nhắn nhanh không còn khả dụng. Vui lòng chọn lại ảnh.")
	return false
}

// Fetch the source on the outbound worker, never on the renderer. Send its
// actual bytes and dimensions, not a preview URL or stale template metadata.
func sendQuickPhoto(ctx context.Context, c *zalo.Client, op *operation, id model.ID) (model.ID, error) {
	f := op.file
	stream, _, err := openSafeMediaStream(ctx, http.DefaultClient, f.quickPhotoURL, quickMsgMaxPhotoBytes)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	data, err := io.ReadAll(io.LimitReader(stream, quickMsgMaxPhotoBytes+1))
	defer clear(data)
	if err != nil {
		return "", err
	}
	if len(data) > quickMsgMaxPhotoBytes {
		return "", errAttachmentTooLarge
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 16384 || cfg.Height > 16384 || (kind != "jpeg" && kind != "png") {
		return "", errors.New("invalid quick message image")
	}
	f.width, f.height = cfg.Width, cfg.Height
	res, err := c.File.SendPhotoDirect(ctx, zalo.SendPhotoReq{
		TargetID: id, IsGroup: !op.direct, Content: data, FileName: "image." + kind, Width: f.width, Height: f.height,
		Caption: f.caption, ClientID: op.clientID,
	})
	if err != nil {
		return "", err
	}
	if res == nil || res.MsgID.IsEmpty() {
		return "", errors.New("missing quick message photo receipt")
	}
	op.clientID = res.ClientID
	return res.MsgID, nil
}

// The receipt carries only IDs. Keep the source in the transient echo so
// the photo is visible until the full message arrives.
func (f *attachment) quickPhotoEcho() *model.Attachment {
	params, _ := json.Marshal(map[string]int{"width": f.width, "height": f.height})
	return &model.Attachment{Href: f.quickPhotoURL, Thumb: f.quickPhotoURL, Description: f.caption, Params: string(params)}
}
