package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"github.com/rivo/uniseg"
	"zalo-go/internal/inbox"
)

const (
	maxDraftMarksBytes   = 32768
	maxQuoteAttachBytes  = 4096
	maxFailedDraftThread = 64
	maxFailedPerThread   = 4
)

type failedDraftEntry struct {
	thread  model.ID
	localID string
	text    string
	richText
	quote    *model.QuoteData
	quoteMsg inbox.Message
	marks    string
	at       int64
}

var (
	failedDraftStash        map[model.ID][]failedDraftEntry
	preserveActiveDraftOnce bool
)

func trimUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func formatQuoteDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	sec := (ms + 500) / 1000
	if sec < 1 {
		sec = 1
	}
	return fmt.Sprintf("%d:%02d", sec/60, sec%60)
}

func quotePreviewText(m inbox.Message) string {
	x := m.Details()
	kind := x.Kind(m)
	if kind == model.MsgTypeText {
		return trimUTF8Bytes(m.Text, 512)
	}
	card := x.Card(m)
	switch kind {
	case model.MsgTypePhoto:
		if card.Description != "" {
			return trimUTF8Bytes(card.Description, 512)
		}
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Hình ảnh]"
	case model.MsgTypeVideo:
		if card.Description != "" {
			return trimUTF8Bytes(card.Description, 512)
		}
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Video]"
	case model.MsgTypeVoice:
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Tin nhắn thoại]"
	case model.MsgTypeFile:
		if card.FileName != "" {
			if m.Text != "" && strings.Contains(m.Text, card.FileName) {
				return trimUTF8Bytes(m.Text, 512)
			}
			return trimUTF8Bytes("[Tệp] "+card.FileName, 512)
		}
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Tệp]"
	case model.MsgTypeSticker:
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Sticker]"
	case model.MsgTypeGIF:
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[GIF]"
	case model.MsgTypeContact:
		if card.Title != "" {
			if m.Text != "" && strings.Contains(m.Text, card.Title) {
				return trimUTF8Bytes(m.Text, 512)
			}
			return trimUTF8Bytes("[Danh thiếp] "+card.Title, 512)
		}
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Danh thiếp]"
	case model.MsgTypeLink:
		if card.Title != "" {
			return trimUTF8Bytes(card.Title, 512)
		}
		if card.URL != "" {
			return trimUTF8Bytes(card.URL, 512)
		}
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Liên kết]"
	case model.MsgTypeLocation:
		if card.Title != "" {
			return trimUTF8Bytes("[Vị trí] "+card.Title, 512)
		}
		if m.Text != "" {
			return trimUTF8Bytes(m.Text, 512)
		}
		return "[Vị trí]"
	default:
		return trimUTF8Bytes(m.Text, 512)
	}
}

// quotePreviewLabel formats a concise display summary for the composer reply bar
// without collapsing media metadata into plain text.
func quotePreviewLabel(m inbox.Message) string {
	x := m.Details()
	kind := x.Kind(m)
	if kind == model.MsgTypeText {
		return m.Text
	}
	card := x.Card(m)
	switch kind {
	case model.MsgTypePhoto:
		if card.Description != "" {
			return "[Hình ảnh] " + card.Description
		}
		return "[Hình ảnh]"
	case model.MsgTypeVideo:
		if d := formatQuoteDuration(card.DurationMS); d != "" {
			if card.Description != "" {
				return fmt.Sprintf("[Video %s] %s", d, card.Description)
			}
			return fmt.Sprintf("[Video %s]", d)
		}
		if card.Description != "" {
			return "[Video] " + card.Description
		}
		return "[Video]"
	case model.MsgTypeVoice:
		if d := formatQuoteDuration(card.DurationMS); d != "" {
			return fmt.Sprintf("[Tin nhắn thoại %s]", d)
		}
		return "[Tin nhắn thoại]"
	case model.MsgTypeFile:
		if card.FileName != "" {
			return "[Tệp] " + card.FileName
		}
		return "[Tệp]"
	case model.MsgTypeSticker:
		return "[Sticker]"
	case model.MsgTypeGIF:
		return "[GIF]"
	case model.MsgTypeContact:
		if card.Title != "" {
			return "[Danh thiếp] " + card.Title
		}
		return "[Danh thiếp]"
	case model.MsgTypeLink:
		if card.Title != "" {
			return "[Liên kết] " + card.Title
		}
		if card.URL != "" {
			return "[Liên kết] " + card.URL
		}
		return "[Liên kết]"
	case model.MsgTypeLocation:
		if card.Title != "" {
			return "[Vị trí] " + card.Title
		}
		return "[Vị trí]"
	default:
		return quotePreviewText(m)
	}
}

func compactQuoteAttach(m inbox.Message, x inbox.Extra, kind model.MsgType) string {
	if kind == model.MsgTypeText {
		return ""
	}
	if len(x.Payload) > 0 && json.Valid(x.Payload) {
		var buf bytes.Buffer
		if json.Compact(&buf, x.Payload) == nil && buf.Len() <= maxQuoteAttachBytes {
			return buf.String()
		}
	}
	card := x.Card(m)
	meta := map[string]any{"msgType": string(kind)}
	if card.Title != "" {
		meta["title"] = trimUTF8Bytes(card.Title, 256)
	}
	if card.Description != "" {
		meta["description"] = trimUTF8Bytes(card.Description, 256)
	}
	if card.Action != "" {
		meta["action"] = card.Action
	}
	if card.URL != "" {
		meta["href"] = trimUTF8Bytes(card.URL, 1024)
	}
	if card.Thumbnail != "" {
		meta["thumb"] = trimUTF8Bytes(card.Thumbnail, 1024)
	}
	if card.HDURL != "" {
		meta["hdUrl"] = trimUTF8Bytes(card.HDURL, 1024)
	}
	if card.FileName != "" {
		meta["fileName"] = trimUTF8Bytes(card.FileName, 256)
	}
	if card.MIME != "" {
		meta["mimeType"] = trimUTF8Bytes(card.MIME, 128)
	}
	if card.Width > 0 {
		meta["width"] = card.Width
	}
	if card.Height > 0 {
		meta["height"] = card.Height
	}
	if card.Size > 0 {
		meta["fileSize"] = card.Size
	}
	if card.DurationMS > 0 {
		meta["durationMs"] = card.DurationMS
	}
	if card.ContactID != "" {
		meta["contactId"] = card.ContactID.String()
	}
	if card.HasLocation {
		meta["latitude"] = fmt.Sprintf("%.6f", card.Latitude)
		meta["longitude"] = fmt.Sprintf("%.6f", card.Longitude)
	}
	raw, err := json.Marshal(meta)
	if err != nil || len(raw) > maxQuoteAttachBytes {
		return ""
	}
	return string(raw)
}

func draftQuoteData(m inbox.Message) *model.QuoteData {
	if !canQuote(m) || m.Transient {
		return nil
	}
	x := m.Details()
	kind := x.Kind(m)
	return &model.QuoteData{
		OwnerID:     model.ID(m.UID),
		CliMsgID:    model.ID(m.ClientID),
		GlobalMsgID: model.ID(m.ID),
		CliMsgType:  kind.CliMsgType(),
		TS:          m.At,
		Msg:         quotePreviewText(m),
		Attach:      compactQuoteAttach(m, x, kind),
		FromD:       trimUTF8Bytes(m.Sender, 128),
	}
}

func msgTypeFromQuote(q *model.QuoteData, explicit model.MsgType) model.MsgType {
	if explicit != "" {
		return explicit
	}
	if q == nil {
		return model.MsgTypeText
	}
	if q.Attach != "" {
		var meta struct {
			MsgType string `json:"msgType"`
			Action  string `json:"action"`
		}
		if json.Unmarshal([]byte(q.Attach), &meta) == nil {
			if meta.MsgType != "" {
				return model.MsgType(meta.MsgType)
			}
			if meta.Action == "recommened.link" {
				return model.MsgTypeLink
			}
		}
	}
	// Map both zalo-api CliMsgType (1..19) and Zalo PC CLI_MSG_TYPE_* (31..49).
	switch q.CliMsgType {
	case 2, 32:
		return model.MsgTypePhoto
	case 3, 31:
		return model.MsgTypeVoice
	case 4, 36:
		return model.MsgTypeSticker
	case 5, 44:
		return model.MsgTypeVideo
	case 6, 43:
		return model.MsgTypeLocation
	case 7, 49:
		return model.MsgTypeGIF
	case 17, 38:
		return model.MsgTypeContact
	case 19, 46:
		return model.MsgTypeFile
	case 40:
		return model.MsgTypeLink
	default:
		return model.MsgTypeText
	}
}

func messageFromQuote(q *model.QuoteData, explicit model.MsgType) inbox.Message {
	if q == nil || q.GlobalMsgID.IsEmpty() {
		return inbox.Message{}
	}
	kind := msgTypeFromQuote(q, explicit)
	m := inbox.Message{
		ID:       q.GlobalMsgID.String(),
		ClientID: q.CliMsgID.String(),
		UID:      q.OwnerID.String(),
		Sender:   q.FromD,
		At:       q.TS,
		Text:     q.Msg,
		Plain:    kind == model.MsgTypeText,
	}
	if kind != model.MsgTypeText {
		ex := inbox.Extra{Version: 1, Type: kind}
		if q.Attach != "" && json.Valid([]byte(q.Attach)) {
			ex.Payload = json.RawMessage(q.Attach)
		} else {
			fallback, _ := json.Marshal(map[string]any{"msgType": string(kind), "title": q.Msg})
			ex.Payload = fallback
		}
		card := ex.Card(m)
		if card.Thumbnail != "" {
			m.Thumb = card.Thumbnail
		}
		if kind == model.MsgTypeLink {
			ex.Web = card.URL
		} else if strings.HasPrefix(card.URL, "https://") {
			ex.URL = card.URL
		}
		m.Extra = ex.Encode()
	}
	return m
}

func withDraftQuote(raw string, m inbox.Message) string {
	q := draftQuoteData(m)
	if q == nil {
		return raw
	}
	x := (inbox.Message{Extra: raw}).Details()
	x.QuoteID = m.ID
	x.Quote = q
	if kind := m.Details().Kind(m); kind != model.MsgTypeText {
		x.Type = kind
	} else {
		x.Type = ""
	}
	return x.Encode()
}

func stripDraftQuote(raw string) string {
	if raw == "" {
		return ""
	}
	x := (inbox.Message{Extra: raw}).Details()
	if x.QuoteID == "" && x.Quote == nil && x.Type == "" {
		return raw
	}
	x.QuoteID = ""
	x.Quote = nil
	x.Type = ""
	return x.Encode()
}

func decodeDraftQuote(raw string) (*model.QuoteData, model.MsgType) {
	if raw == "" || len(raw) > maxDraftMarksBytes {
		return nil, ""
	}
	x := (inbox.Message{Extra: raw}).Details()
	q := x.Quote
	if q == nil || q.GlobalMsgID.IsEmpty() || len(q.GlobalMsgID) > 128 || len(q.OwnerID) > 128 || len(q.CliMsgID) > 128 || q.TS < 0 {
		return nil, ""
	}
	if x.QuoteID != "" && q.GlobalMsgID.String() != x.QuoteID {
		return nil, ""
	}
	if !utf8.ValidString(q.Msg) || !utf8.ValidString(q.FromD) || !utf8.ValidString(q.Attach) || len(q.Attach) > maxQuoteAttachBytes {
		return nil, ""
	}
	return q, x.Type
}

// Text stays in its original field so existing profiles keep working. Never
// serialize the editor's selection or undo history.
func draftMetadata(text string) string {
	if text == "" || editor.text != text {
		return ""
	}
	raw := encodeDraftMarks(editor.richText)
	if replyTo != nil && !replyTo.Transient && canQuote(*replyTo) {
		return withDraftQuote(raw, *replyTo)
	}
	if online != nil && online.lookupReply != nil && groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == online.lookupReply.id {
		if q, kind := decodeDraftQuote(online.draftMarks[online.lookupReply.id]); q != nil && q.GlobalMsgID.String() == online.lookupReply.mid {
			x := (inbox.Message{Extra: raw}).Details()
			x.QuoteID = online.lookupReply.mid
			x.Quote = q
			if kind != model.MsgTypeText {
				x.Type = kind
			}
			return x.Encode()
		}
		return withQuoteID(raw, online.lookupReply.mid)
	}
	return raw
}
func encodeDraftMarks(r richText) string {
	return (inbox.Extra{Styles: r.styles, Mentions: r.mentions, Urgency: r.urgency}).Encode()
}
func decodeDraftMarks(text, raw string) richText {
	if raw == "" || text == "" || len(raw) > maxDraftMarksBytes {
		return richText{}
	}
	x := (inbox.Message{Extra: raw}).Details()
	if len(x.Styles) > 128 || len(x.Mentions) > 50 || x.Urgency < 0 || x.Urgency > model.UrgencyUrgent {
		return richText{}
	}
	// Numeric spans are in UTF-16 code units. Reject malformed offsets,
	// including offsets splitting surrogate pairs, combining marks, or ZWJ emoji.
	valid := make([]bool, units(text)+1)
	pos := 0
	g := uniseg.NewGraphemes(text)
	for g.Next() {
		valid[pos] = true
		pos += units(g.Str())
	}
	valid[pos] = true
	span := func(a, n int) bool { return a >= 0 && a < pos && n > 0 && n <= pos-a && valid[a] && valid[a+n] }
	for _, v := range x.Styles {
		if !span(v.Start, v.Len) {
			return richText{}
		}
		if _, ok := parseStyle(v.Style); !ok {
			return richText{}
		}
	}
	prev := 0
	mentions := slices.Clone(x.Mentions)
	for i := range mentions {
		v := &mentions[i]
		if !span(v.Offset, v.Length) || v.Offset < prev || v.UID == "" || len(v.UID) > 128 || (v.Type != mentionTypeUser && v.Type != mentionTypeAll) {
			return richText{}
		}
		if v.UID == mentionAllID {
			v.Type = mentionTypeAll
		}
		prev = v.Offset + v.Length
	}
	return richText{styles: x.Styles, mentions: mentions, urgency: x.Urgency}
}
func openDraft(text, raw string) {
	if preserveActiveDraftOnce {
		preserveActiveDraftOnce = false
		if text != "" && text == draft && editor.text == text && len(editor.cuts) > 0 && draftMetadata(text) == raw {
			return
		}
	}
	draft = text
	editor = draftEditor{editState: editState{text: text, richText: decodeDraftMarks(text, raw)}}
	editor.index()
	editor.move(editor.end(), false)
}
func (n *network) storeDraft(id model.ID, text, raw string) {
	preserveActiveDraftOnce = false
	if text == "" {
		raw = ""
	}
	if n.drafts[id] != text || n.draftMarks[id] != raw {
		n.saver.dirty = true
	}
	if text == "" {
		delete(n.drafts, id)
		delete(n.draftMarks, id)
		return
	}
	if n.drafts == nil {
		n.drafts = make(map[model.ID]string)
	}
	n.drafts[id] = text
	if raw == "" {
		delete(n.draftMarks, id)
		return
	}
	if n.draftMarks == nil {
		n.draftMarks = make(map[model.ID]string)
	}
	n.draftMarks[id] = raw
}
func (n *network) saveDraft(id model.ID, text string) {
	if pc := selectedPopout(); pc != nil && pc.threadID == id {
		withChildChatContext(pc, func() { n.storeDraft(id, draft, draftMetadata(draft)) })
		return
	}
	n.storeDraft(id, text, draftMetadata(text))
}
func (n *network) openDraft(id model.ID) {
	raw := n.draftMarks[id]
	openDraft(n.drafts[id], raw)
	n.restoreReply(id, raw)
	if replyTo != nil || n.lookupReply != nil {
		return
	}
	mid := draftQuoteID(raw)
	if mid == "" {
		return
	}
	// If the conversation's live store is loaded, verify whether the quoted
	// message was recalled, expired, or removed before restoring quote metadata.
	if groups != nil && groups.store != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == id {
		probe := []inbox.Message{{ID: mid}}
		groups.store.ApplyChanges(selected, probe)
		if probe[0].Recalled {
			n.storeDraft(id, n.drafts[id], stripDraftQuote(raw))
			notice("Tin gốc đã bị thu hồi. Bản nháp vẫn được giữ.")
			return
		}
		list, _, _ := groups.store.Page(selected, -1, inbox.MaxPage)
		for _, m := range list {
			if m.ID == mid {
				// Present in store but rejected by restoreReply (recalled/expired/transient).
				n.storeDraft(id, n.drafts[id], stripDraftQuote(raw))
				notice("Tin gốc không còn khả dụng. Bản nháp vẫn được giữ.")
				return
			}
		}
		if len(list) > 0 {
			// History is loaded and original message is missing without an archive fallback.
			n.storeDraft(id, n.drafts[id], stripDraftQuote(raw))
			notice("Tin gốc không còn trên máy. Bản nháp vẫn được giữ.")
			return
		}
	}
	if q, kind := decodeDraftQuote(raw); q != nil {
		m := messageFromQuote(q, kind)
		if canQuote(m) {
			replyTo = &m
		}
	}
}

func stashFailedDraft(op operation, marks string) {
	if op.text == "" {
		return
	}
	if failedDraftStash == nil {
		failedDraftStash = make(map[model.ID][]failedDraftEntry)
	}
	if _, exists := failedDraftStash[op.id]; !exists && len(failedDraftStash) >= maxFailedDraftThread {
		var oldestID model.ID
		var oldestAt int64
		for id, list := range failedDraftStash {
			if len(list) == 0 {
				delete(failedDraftStash, id)
				continue
			}
			if oldestID == "" || list[0].at < oldestAt {
				oldestID, oldestAt = id, list[0].at
			}
		}
		if oldestID != "" {
			delete(failedDraftStash, oldestID)
		}
	}
	entry := failedDraftEntry{
		thread:  op.id,
		localID: op.localID,
		text:    op.text,
		richText: richText{
			styles:   slices.Clone(op.styles),
			mentions: slices.Clone(op.mentions),
			urgency:  op.urgency,
		},
		quote:    draftQuoteData(op.m),
		quoteMsg: op.m,
		marks:    marks,
		at:       time.Now().UnixMilli(),
	}
	list := failedDraftStash[op.id]
	for i := range list {
		if (entry.localID != "" && list[i].localID == entry.localID) || (list[i].text == entry.text && list[i].marks == entry.marks) {
			list[i] = entry
			failedDraftStash[op.id] = list
			return
		}
	}
	if len(list) >= maxFailedPerThread {
		copy(list, list[1:])
		list = list[:len(list)-1]
	}
	failedDraftStash[op.id] = append(list, entry)
}

func peekFailedDraft(id model.ID) (failedDraftEntry, bool) {
	list := failedDraftStash[id]
	if len(list) == 0 {
		return failedDraftEntry{}, false
	}
	return list[len(list)-1], true
}

func failedDraftCount(id model.ID) int {
	return len(failedDraftStash[id])
}

func takeFailedDraft(id model.ID) (failedDraftEntry, bool) {
	list := failedDraftStash[id]
	if len(list) == 0 {
		return failedDraftEntry{}, false
	}
	last := list[len(list)-1]
	if len(list) == 1 {
		delete(failedDraftStash, id)
	} else {
		failedDraftStash[id] = list[:len(list)-1]
	}
	return last, true
}

func clearFailedDraft(id model.ID) {
	delete(failedDraftStash, id)
}

func clearFailedDrafts() {
	failedDraftStash = nil
	preserveActiveDraftOnce = false
}

// restoreFailedDraftIfEmpty recovers the most recent failed send for id into
// the composer ONLY when the composer is currently empty.
func restoreFailedDraftIfEmpty(id model.ID) bool {
	if draft != "" {
		return false
	}
	entry, ok := takeFailedDraft(id)
	if !ok {
		return false
	}
	openDraft(entry.text, entry.marks)
	if replyTo == nil {
		if canQuote(entry.quoteMsg) && !entry.quoteMsg.Transient {
			m := entry.quoteMsg
			replyTo = &m
		} else if entry.quote != nil {
			q, kind := decodeDraftQuote(entry.marks)
			if q != nil {
				m := messageFromQuote(q, kind)
				if canQuote(m) {
					replyTo = &m
				}
			}
		}
	}
	return true
}

// A failed send restores into the composer ONLY when the composer / thread
// draft is empty. If the user is already typing a new message, NEVER overwrite
// or prepend into the new draft; preserve the failed draft separately instead.
func failedDraft(op operation, old, raw string) (string, string) {
	marks := encodeDraftMarks(op.richText)
	if canQuote(op.m) && !op.m.Transient {
		marks = withDraftQuote(marks, op.m)
	}
	if old == "" {
		return op.text, marks
	}
	stashFailedDraft(op, marks)
	if old == draft && editor.text == old && len(editor.cuts) > 0 {
		preserveActiveDraftOnce = true
	}
	return old, raw
}
