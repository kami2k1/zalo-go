package desktop

import (
	"context"
	"encoding/json"
	"errors"

	zalo "github.com/kami2k1/zalo-api"
)

func (d *quickMsgDraft) selectPhoto(path string) error {
	f, err := inspectAttachmentLimit(path, true, quickMsgMaxPhotoBytes)
	if err != nil {
		return err
	}
	m, err := quickMsgPhotoMetadata(f)
	if err != nil {
		return err
	}
	d.photo = f
	d.Media = &quickMsgMedia{Items: []quickMsgMediaItem{m}}
	d.RemovedMedia = false
	return nil
}

func quickMsgHasSource(m *quickMsgMedia) bool {
	if m == nil || len(m.Items) == 0 {
		return false
	}
	p := m.Items[0]
	return p.Type == 0 && (mediaURL(p.RawURL) || mediaURL(p.HDURL) || mediaURL(p.NormalURL))
}

func quickMsgMissingReceipt() accountToolError {
	return accountToolError{Kind: toolErrServer, UserMessage: "Chưa xác nhận được thay đổi. Hãy tải lại danh sách tin nhắn nhanh."}
}

// Desktop onSaveItem uses UploadPersist, then builds media.items from
// urlRes.fileAsync. Only the resulting remote identifiers go to QuickMsg.
func prepareQuickMsgPhoto(ctx context.Context, c *zalo.Client, d *quickMsgDraft) accountToolError {
	if !d.hasMedia() {
		return accountToolError{}
	}
	if d.photo == nil {
		if !quickMsgHasSource(d.Media) {
			return accountToolError{Kind: toolErrValidation, UserMessage: "Ảnh tin nhắn nhanh không còn khả dụng. Vui lòng chọn lại ảnh."}
		}
		return accountToolError{}
	}
	f := *d.photo
	data, err := f.read()
	defer clear(data)
	if err != nil || f.checksum != d.photo.checksum {
		return accountToolError{Kind: toolErrValidation, UserMessage: "Ảnh đã thay đổi hoặc không còn trên máy. Vui lòng chọn lại ảnh."}
	}
	meta := d.Media.Items[0]
	name := "quick-photo.jpg"
	if meta.MIME == "image/png" {
		name = "quick-photo.png"
	}
	raw, err := c.Catalog.UploadProductPhoto(ctx, name, data)
	if err != nil {
		return classifyAccountToolError(err)
	}
	m, err := uploadedQuickMsgPhoto(raw, meta)
	if err != nil {
		return accountToolError{Kind: toolErrServer, UserMessage: "Máy chủ chưa trả về ảnh hợp lệ. Vui lòng thử lại.", Raw: err}
	}
	if err := ctx.Err(); err != nil {
		return classifyAccountToolError(err)
	}
	d.Media = &quickMsgMedia{Items: []quickMsgMediaItem{m}}
	d.photo = nil
	return accountToolError{}
}

func uploadedQuickMsgPhoto(raw json.RawMessage, meta quickMsgMediaItem) (quickMsgMediaItem, error) {
	obj := boardObject(decodeObject(raw))
	if res := boardObject(obj["urlRes"]); res != nil {
		obj = res
	}
	if item := boardObject(obj["fileAsync"]); item != nil {
		obj = item
	}
	get := func(key string) string {
		if u := field(obj, key); mediaURL(u) {
			return u
		}
		return ""
	}
	m := quickMsgMediaItem{
		PhotoID:      boardNumber(obj, "photoId", 0),
		Title:        field(obj, "desc"),
		Width:        int(boardNumber(obj, "width", int64(meta.Width))),
		Height:       int(boardNumber(obj, "height", int64(meta.Height))),
		PreviewThumb: get("thumbUrl"),
		ThumbURL:     get("thumbUrl"),
		RawURL:       get("rawUrl"),
		HDURL:        get("hdUrl"),
		NormalURL:    get("normalUrl"),
	}
	// UploadPersist stores the preferred usable rendition in rawUrl.
	if m.HDURL != "" {
		m.RawURL = m.HDURL
	} else if m.NormalURL != "" {
		m.RawURL = m.NormalURL
	}
	if m.PhotoID <= 0 || m.Width <= 0 || m.Height <= 0 || m.Width > 16384 || m.Height > 16384 || m.RawURL == "" && m.HDURL == "" && m.NormalURL == "" {
		return quickMsgMediaItem{}, errors.New("missing quick message upload metadata")
	}
	return m, nil
}
