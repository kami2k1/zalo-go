package desktop

import (
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Save only an ID for the quoted message. Retrieve its text from the same
// conversation's still-visible history when the draft is reopened.
func draftQuoteID(raw string) string {
	id := (inbox.Message{Extra: raw}).Details().QuoteID
	if len(id) > 128 {
		return ""
	}
	return id
}
func withQuoteID(raw, id string) string {
	x := (inbox.Message{Extra: raw}).Details()
	x.QuoteID = id
	return x.Encode()
}
func canQuote(m inbox.Message) bool {
	if m.ID == "" || m.Recalled || m.Expire(time.Now().UnixMilli()) {
		return false
	}
	if m.Plain {
		return true
	}
	x := m.Details()
	if x.PayloadOmitted || len(x.Payload) == 0 {
		return false
	}
	switch x.Kind(m) {
	case model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeVoice, model.MsgTypeSticker, model.MsgTypeGIF, model.MsgTypeFile, model.MsgTypeContact, model.MsgTypeLink, model.MsgTypeLocation:
		return true
	}
	return false
}
func (d *sampleDB) restoreReply(i int, raw string) {
	replyTo = nil
	id := draftQuoteID(raw)
	if id == "" {
		return
	}
	var m inbox.Message
	if d.QueryRow("SELECT id,at,sender,body,self FROM messages WHERE cid=? AND id=? AND image_no=-1 AND body<>'Tin nhắn đã thu hồi'", i, id).Scan(&m.ID, &m.At, &m.Sender, &m.Text, &m.Self) == nil {
		m.Plain = true
		replyTo = &m
	}
}

type replyLookup struct {
	id     model.ID
	mid    string
	result chan inbox.Message
	cancel context.CancelFunc
}

func (n *network) cancelReply() {
	if n.lookupReply != nil {
		n.lookupReply.cancel()
		n.lookupReply = nil
	}
}
func (n *network) restoreReply(id model.ID, raw string) {
	n.cancelReply()
	replyTo = nil
	mid := draftQuoteID(raw)
	if mid == "" || groups == nil || selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != id {
		return
	}
	if groups.store != nil {
		list, _, _ := groups.store.Page(selected, -1, inbox.MaxPage)
		for _, m := range list {
			if m.ID == mid && canQuote(m) && !m.Transient {
				replyTo = &m
				return
			}
		}
	}
	if n.archive == nil || n.wg == nil || n.ctx == nil {
		return
	}
	ctx, stop := context.WithTimeout(n.ctx, 5*time.Second)
	req := &replyLookup{id: id, mid: mid, cancel: stop, result: make(chan inbox.Message, 1)}
	n.lookupReply = req
	a := n.archive
	n.wg.Go(func() {
		defer stop()
		var m inbox.Message
		defer func() { req.result <- m }()
		tag, key := a.tag(id.String())[:12:12], a.tag(mid)
		var enc []byte
		if a.db.QueryRowContext(ctx, "SELECT body FROM history WHERE thread=? AND mid=? AND hidden=0", tag, key).Scan(&enc) != nil {
			return
		}
		raw, e := a.aead.Open(nil, nil, enc, append(tag, key...))
		if e != nil {
			return
		}
		defer clear(raw)
		if json.Unmarshal(raw, &m) != nil || m.ID != mid || m.Transient || !canQuote(m) {
			m = inbox.Message{}
		}
	})
}
func (n *network) pollReply() bool {
	req := n.lookupReply
	if req == nil {
		return false
	}
	if replyTo != nil || groups == nil || selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != req.id {
		n.cancelReply()
		return true
	}
	select {
	case m := <-req.result:
		n.cancelReply()
		if m.ID != "" {
			data := []inbox.Message{m}
			if groups.store != nil {
				groups.store.ApplyChanges(selected, data)
			}
			if canQuote(data[0]) {
				replyTo = &data[0]
				return true
			}
		}
		notice("Tin gốc không còn trên máy. Bản nháp vẫn được giữ.")
		return true
	default:
		return false
	}
}

type autosaveState struct {
	next           time.Time
	pending        <-chan error
	dirty, blocked bool
	thread         model.ID
	dark           bool
	audio          audioChoices
}

func (n *network) preferences(id model.ID) accountPrefs {
	pins, order := n.conversationPins()
	return accountPrefs{Audio: selectedAudio(), Drafts: maps.Clone(n.drafts), DraftMarks: maps.Clone(n.draftMarks), Pins: pins, PinOrder: order, Selected: id, Dark: theme == night}
}
func (n *network) autosave(now time.Time) bool {
	s := &n.saver
	if n.archive == nil || n.wg == nil || s.blocked || exitRequested {
		return false
	}
	select {
	case err := <-s.pending:
		s.pending = nil
		if err != nil {
			s.dirty = true
			s.next = now.Add(10 * time.Second)
			notice("Chưa lưu được bản nháp. Ứng dụng sẽ thử lại.")
			return true
		}
	default:
	}
	if now.Before(s.next) || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	s.next = now.Add(1200 * time.Millisecond)
	id := groups.rows[selected].ID
	n.saveDraft(id, draft)
	if n.restore != "" {
		id = n.restore
	}
	audio, dark := selectedAudio(), theme == night
	if id != s.thread || dark != s.dark || audio != s.audio {
		s.dirty = true
	}
	if !s.dirty || s.pending != nil {
		return false
	}
	s.thread, s.dark, s.audio, s.dirty = id, dark, audio, false
	state := n.preferences(id)
	a := n.archive
	ch := make(chan error, 1)
	s.pending = ch
	n.wg.Go(func() { ch <- a.savePrefs(state) })
	return false
}
func (n *network) flushAutosave() error {
	if n == nil || n.archive == nil || n.saver.blocked || exitRequested {
		return nil
	}
	if n.saver.pending != nil {
		<-n.saver.pending
		n.saver.pending = nil
	}
	id := n.current
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		id = groups.rows[selected].ID
		n.saveDraft(id, draft)
	}
	if n.restore != "" {
		id = n.restore
	}
	state := n.preferences(id)
	if err := n.archive.savePrefs(state); err != nil {
		n.saver.dirty = true
		return err
	}
	n.saver.thread, n.saver.dark, n.saver.audio, n.saver.dirty = id, state.Dark, state.Audio, false
	return nil
}
func (d *sampleDB) autosave(now time.Time) {
	if d == nil || now.Before(d.nextDraft) || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	d.nextDraft = now.Add(1200 * time.Millisecond)
	if draft != d.drafts[selected] || d.lastMarks != draftMetadata(draft) {
		d.saveDraft()
	}
	dark := theme == night
	if dark != d.lastDark {
		if d.exec("INSERT OR REPLACE INTO prefs(key,value) VALUES(?,?)", "dark", strconv.FormatBool(dark)) {
			d.lastDark = dark
		}
	}
}
func validReply() bool {
	if replyTo == nil {
		return true
	}
	if !canQuote(*replyTo) || selected < 0 {
		return false
	}
	if local != nil {
		var id string
		return local.QueryRow("SELECT id FROM messages WHERE cid=? AND id=? AND body<>'Tin nhắn đã thu hồi'", selected, replyTo.ID).Scan(&id) == nil
	}
	if groups != nil && groups.store != nil && selected < len(groups.rows) {
		item := []inbox.Message{*replyTo}
		groups.store.ApplyChanges(selected, item)
		return canQuote(item[0])
	}
	return true
}
