package inbox

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/kami2k1/zalo-api/model"
)

// QuotePreview retains compact typed quote metadata even when a very large
// raw QuoteData.Attach JSON must be dropped to stay within MaxExtra.
type QuotePreview struct {
	MsgType     model.MsgType `json:"msgType,omitempty"`
	CliMsgType  int           `json:"cliMsgType,omitempty"`
	Title       string        `json:"title,omitempty"`
	Description string        `json:"desc,omitempty"`
	Thumbnail   string        `json:"thumb,omitempty"`
	URL         string        `json:"url,omitempty"`
	FileName    string        `json:"fileName,omitempty"`
}

// Extra is optional. Ordinary text retains the original compact journal
// representation and needs neither another JSON parse nor a bigger header.
type Extra struct {
	Version int             `json:"v,omitempty"`
	Type    model.MsgType   `json:"type,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
	// Set only by the media-store decoder, never by a chat attachment.
	MediaStoreID   string            `json:"mediaStoreId,omitempty"`
	PayloadOmitted bool              `json:"payloadOmitted,omitempty"`
	Quote          *model.QuoteData  `json:"quote,omitempty"`
	QuotePreview   *QuotePreview     `json:"quotePreview,omitempty"`
	Web            string            `json:"web,omitempty"`
	QuoteID        string            `json:"quoteId,omitempty"`
	URL            string            `json:"url,omitempty"`
	Styles         []model.StyleSpan `json:"styles,omitempty"`
	Mentions       []model.Mention   `json:"mentions,omitempty"`
	Urgency        model.Urgency     `json:"urgency,omitempty"`
	// An undated replay can be assigned the local arrival time for ordering.
	PhotoTimeUnknown bool `json:"photoTimeUnknown,omitempty"`
}

func (x Extra) isEmpty() bool {
	return x.URL == "" &&
		x.Web == "" &&
		x.QuoteID == "" &&
		len(x.Styles)+len(x.Mentions) == 0 &&
		x.Urgency == 0 &&
		x.Type == "" &&
		!x.PhotoTimeUnknown &&
		x.MediaStoreID == "" &&
		len(x.Payload) == 0 &&
		!x.PayloadOmitted &&
		x.Quote == nil &&
		x.QuotePreview == nil
}

func (x Extra) Encode() string {
	if len(x.Payload) > MaxPayload || len(x.Payload) > 0 && !json.Valid(x.Payload) {
		x.Payload = nil
		x.PayloadOmitted = true
	}
	if len(x.Web) > 2048 || (!strings.HasPrefix(strings.ToLower(x.Web), "https://") && !strings.HasPrefix(strings.ToLower(x.Web), "http://")) {
		x.Web = ""
	}
	if len(x.URL) > 2048 || !strings.HasPrefix(x.URL, "https://") {
		x.URL = ""
	}
	if len(x.Styles) > 128 {
		x.Styles = nil
	}
	if len(x.Mentions) > 50 {
		x.Mentions = nil
	}
	if len(x.QuoteID) > 128 {
		x.QuoteID = ""
	}
	if x.isEmpty() {
		return ""
	}
	b, e := json.Marshal(x)
	if e != nil {
		return ""
	}
	if len(b) > MaxExtra && x.Quote != nil && x.Quote.Attach != "" {
		q := *x.Quote
		q.Attach = ""
		x.Quote = &q
		b, e = json.Marshal(x)
	}
	if len(b) > MaxExtra && len(x.Payload) > 0 {
		x.Payload, x.PayloadOmitted = nil, true
		b, e = json.Marshal(x)
	}
	if len(b) > MaxExtra {
		x.Styles, x.Mentions = nil, nil
		b, e = json.Marshal(x)
	}
	if e != nil || len(b) > MaxExtra {
		return ""
	}
	return string(b)
}

func (m Message) Details() Extra {
	var x Extra
	if m.Extra != "" {
		_ = json.Unmarshal([]byte(m.Extra), &x)
	}
	return x
}

// IsPlainText reports whether m is an ordinary text message rather than a
// structured card or msginfo.actionlist system/board event sent under webchat.
func IsPlainText(m model.Message) bool {
	if m.MsgType != "" && m.MsgType != model.MsgTypeText {
		return false
	}
	if isStructuredJSON(m.RawContent) {
		return false
	}
	if m.Attachment != nil && (m.Attachment.Action != "" || len(m.Attachment.Raw) > 0) {
		return false
	}
	return true
}

func isObjectJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

func isStructuredJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

func Metadata(m model.Message) string {
	x := Extra{Mentions: m.Mentions}
	if !IsPlainText(m) {
		x.Version = 1
		if m.MsgType != "" && m.MsgType != model.MsgTypeText {
			x.Type = m.MsgType
		} else {
			x.Type = MsgTypeInfoChat
		}
		x.Payload, x.PayloadOmitted = messagePayload(m)
		if m.MsgType == model.MsgTypePhoto || m.MsgType == MsgTypePhotoGroup {
			x.PhotoTimeUnknown = m.TimestampMS <= 0 && (m.Timestamp.IsZero() || m.Timestamp.UnixMilli() <= 0)
		}
		if (m.MsgType == model.MsgTypePhoto || m.MsgType == MsgTypeDoodle || m.MsgType == model.MsgTypeVideo) && len(x.Payload) > 0 && len(m.Raw) > 0 &&
			(bytes.Contains(m.Raw, []byte("extMsgProp")) || bytes.Contains(m.Raw, []byte("groupLayoutId")) || bytes.Contains(m.Raw, []byte("group_layout_id")) ||
				bytes.Contains(m.Raw, []byte("previewThumb")) || bytes.Contains(m.Raw, []byte("preview_thumb"))) {
			x.Payload = enrichPhotoAlbumFromRaw(x.Payload, m.Raw)
		}
	}
	if m.Quote != nil && (!m.Quote.GlobalMsgID.IsEmpty() || !m.Quote.CliMsgID.IsEmpty() || m.Quote.Msg != "" || m.Quote.Attach != "") {
		if !m.Quote.GlobalMsgID.IsEmpty() {
			x.QuoteID = m.Quote.GlobalMsgID.String()
		} else if !m.Quote.CliMsgID.IsEmpty() {
			x.QuoteID = m.Quote.CliMsgID.String()
		}
		q := *m.Quote
		x.QuotePreview = buildQuotePreview(q)
		if len(q.Attach) > MaxPayload {
			q.Attach = ""
		}
		if len(q.Msg) > 4096 {
			q.Msg = short(q.Msg)
		}
		x.Quote = &q
	}
	switch m.MsgType {
	case model.MsgTypeLink:
		if m.Link != nil {
			x.Web = m.Link.URL
		} else if m.Attachment != nil {
			x.Web = m.Attachment.Href
		}
		if x.Web == "" && len(m.RawContent) > 0 && len(m.RawContent) < 32768 {
			if obj := payloadObject(m.RawContent); obj != nil {
				x.Web = payloadText(obj, "href", "url")
			}
		}
	case model.MsgTypeContact:
		if m.Attachment != nil && m.Attachment.Action == "recommened.link" {
			x.Web = m.Attachment.Href
		} else if len(m.RawContent) > 0 && len(m.RawContent) < 32768 {
			if obj := payloadObject(m.RawContent); obj != nil && payloadText(obj, "action") == "recommened.link" {
				x.Web = payloadText(obj, "href", "url")
			}
		}
	case model.MsgTypePhoto, MsgTypeDoodle, model.MsgTypeFile, model.MsgTypeVideo, model.MsgTypeVoice, model.MsgTypeGIF, model.MsgTypeSticker:
		if m.Attachment != nil {
			x.URL = m.Attachment.Href
		}
		if x.URL == "" && len(m.RawContent) > 0 && len(m.RawContent) < 32768 {
			if obj := payloadObject(m.RawContent); obj != nil {
				x.URL = payloadText(obj, "m4aUrl", "voiceUrl", "aac", "amr", "videoUrl", "fileUrl", "hdUrl", "normalUrl", "oriUrl", "href", "url", "stickerWebpUrl", "stickerUrl")
				if x.URL == "" {
					if params := payloadObject(obj["params"]); params != nil {
						x.URL = payloadText(params, "m4aUrl", "voiceUrl", "aac", "amr", "videoUrl", "fileUrl", "hd", "hdUrl", "normalUrl", "oriUrl", "href", "url")
					}
				}
			}
		}
	case model.MsgTypeText, "":
		extractTextProperties(m.Raw, &x)
		if len(x.Styles) == 0 && x.Urgency == 0 && isObjectJSON(m.RawContent) {
			extractTextProperties(m.RawContent, &x)
		}
	}
	return x.Encode()
}

func extractTextProperties(raw json.RawMessage, x *Extra) {
	if len(raw) == 0 || (!bytes.Contains(raw, []byte("textProperties")) && !bytes.Contains(raw, []byte("metaData")) && !bytes.Contains(raw, []byte("urgency")) && !bytes.Contains(raw, []byte("styles"))) {
		return
	}
	var tmp struct {
		TextProperties json.RawMessage   `json:"textProperties"`
		MetaData       json.RawMessage   `json:"metaData"`
		Styles         []model.StyleSpan `json:"styles"`
		Urgency        model.Urgency     `json:"urgency"`
	}
	if json.Unmarshal(raw, &tmp) != nil {
		return
	}
	if len(tmp.Styles) > 0 && len(x.Styles) == 0 {
		x.Styles = tmp.Styles
	}
	if tmp.Urgency > 0 && x.Urgency == 0 {
		x.Urgency = tmp.Urgency
	}
	for _, field := range []json.RawMessage{tmp.TextProperties, tmp.MetaData} {
		if len(field) == 0 || len(field) > 16384 {
			continue
		}
		field = bytes.TrimSpace(field)
		if len(field) == 0 {
			continue
		}
		if field[0] == '"' {
			var v string
			if json.Unmarshal(field, &v) != nil {
				continue
			}
			field = []byte(v)
		}
		var v Extra
		if json.Unmarshal(field, &v) == nil {
			if len(v.Styles) > 0 {
				x.Styles = v.Styles
			}
			if v.Urgency > 0 {
				x.Urgency = v.Urgency
			}
		}
	}
}

func enrichPhotoAlbumFromRaw(payload, raw json.RawMessage) json.RawMessage {
	obj := payloadObject(payload)
	if obj == nil {
		return payload
	}
	p := payloadObject(obj["params"])
	hasAlbum := payloadText(obj, "groupLayoutId", "group_layout_id", "albumId", "album_id") != "" ||
		payloadText(p, "groupLayoutId", "group_layout_id", "albumId", "album_id") != ""
	top := payloadObject(raw)
	if top == nil {
		return payload
	}
	changed := false
	if !hasAlbum {
		for _, key := range []string{"extMsgProp", "groupLayoutId", "group_layout_id", "isGroupLayout", "is_group_layout", "idInGroup", "id_in_group", "totalItemInGroup", "total_item_in_group"} {
			if v, ok := top[key]; ok && len(v) > 0 && obj[key] == nil {
				obj[key] = v
				changed = true
			}
		}
	}
	if payloadText(obj, "previewThumb", "preview_thumb") == "" && payloadText(p, "previewThumb", "preview_thumb") == "" {
		if thumb := inlinePhotoThumb(payloadText(top, "previewThumb", "preview_thumb")); thumb != "" {
			obj["previewThumb"], _ = json.Marshal(thumb)
			changed = true
		}
	}
	if !changed {
		return payload
	}
	merged, err := json.Marshal(obj)
	if err != nil || len(merged) > MaxPayload {
		return payload
	}
	return merged
}

func buildQuotePreview(q model.QuoteData) *QuotePreview {
	mt := MsgTypeFromCliMsgType(q.CliMsgType)
	qp := &QuotePreview{
		MsgType:    mt,
		CliMsgType: q.CliMsgType,
	}
	if q.Attach != "" {
		if obj := payloadObject(json.RawMessage(q.Attach)); obj != nil {
			p := payloadObject(obj["params"])
			qp.Title = payloadText(obj, "title", "fileName", "question", "product_name", "displayName")
			if qp.Title == "" {
				qp.Title = payloadText(p, "title", "fileName", "question", "product_name", "displayName")
			}
			qp.Description = payloadText(obj, "description", "desc", "caption")
			if qp.Description == "" {
				qp.Description = payloadText(p, "description", "desc", "caption")
			}
			qp.Thumbnail = payloadText(obj, "thumb", "thumbUrl", "thumbnail", "stickerUrl", "stickerWebpUrl")
			if qp.Thumbnail == "" {
				qp.Thumbnail = payloadText(p, "thumb", "thumbUrl", "thumbnail")
			}
			qp.URL = payloadText(obj, "href", "url", "hdUrl", "normalUrl", "fileUrl", "videoUrl", "voiceUrl", "m4aUrl")
			if qp.URL == "" {
				qp.URL = payloadText(p, "href", "url", "hd", "hdUrl", "fileUrl")
			}
			qp.FileName = payloadText(obj, "fileName", "filename", "file_name")
			if qp.FileName == "" {
				qp.FileName = payloadText(p, "fileName", "filename", "file_name")
			}
			if qp.FileName == "" && mt == model.MsgTypeFile {
				qp.FileName = qp.Title
			}
			if mt == model.MsgTypeContact && payloadText(obj, "action") == "recommened.link" {
				qp.MsgType = model.MsgTypeLink
			}
		}
	}
	if qp.MsgType == "" && qp.Title == "" && qp.Thumbnail == "" && qp.URL == "" && qp.FileName == "" && qp.CliMsgType == 0 {
		return nil
	}
	return qp
}
