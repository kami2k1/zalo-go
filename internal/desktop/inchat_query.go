package desktop

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	"zalo-go/internal/search"
)

// PC 26.12.20, search-in-chat 477623–655, 477988–478005. A sender
// of "0" denotes this account even when an import kept our numeric UID.
type inChatFilter struct {
	Query, Sender           string
	StartMS, EndMS          int64
	MessageLimit, FileLimit int
	LegacyMatching          bool
	IncludeFilesInMessages  bool
}

type inChatResults struct {
	Messages, Files         []inbox.Message
	MoreMessages, MoreFiles bool
	Partial                 bool
	Err                     error
}

func inChatIsChild() bool { return childChatContext != nil }

func jumpInChatResult(slot int, id model.ID, mid string) {
	if selected != slot || !jumpTargetAvailable(slot, id) || mid == "" || screenLock.open() || !chatAccess(id) {
		return
	}
	if pc := childChatContext; pc != nil {
		pc.jumpToSearchResult(slot, id, mid)
		return
	}
	jumpSearchResult(slot, id, mid)
}

func (r *inChatResults) refresh(view *groupView, slot int, id model.ID, a *archive) {
	if view == nil || slot < 0 || slot >= len(view.rows) || view.rows[slot].ID != id || view.rows[slot].Left || view.rows[slot].Removed || view.store != nil && view.store.Left(id) {
		*r = inChatResults{}
		return
	}
	now := time.Now().UnixMilli()
	boundary, cleared := a.deletion(id)
	clean := func(items []inbox.Message) []inbox.Message {
		if view.store != nil && len(items) > 0 {
			view.store.ApplyChanges(slot, items)
		}
		return slices.DeleteFunc(items, func(m inbox.Message) bool {
			return !canSearchInChat(a, id, m, now) || cleared && boundary.Covers(m.At, m.ID)
		})
	}
	r.Messages = clean(r.Messages)
	r.Files = clean(r.Files)
}

func canSearchInChat(a *archive, id model.ID, m inbox.Message, now int64) bool {
	return m.ID != "" && m.LocalID == "" && !m.Transient && (m.ThreadID == "" || m.ThreadID == id.String()) &&
		messageSearchable(m, now) && !a.hiddenHistoryRow(id, m)
}

func inChatFileName(m inbox.Message) string {
	if m.Extra != "" {
		if c := m.Card(); c.Type == model.MsgTypeFile && strings.TrimSpace(c.FileName) != "" {
			return strings.TrimSpace(c.FileName)
		}
	}
	if strings.HasPrefix(m.Text, "[Tệp] ") {
		return strings.TrimSpace(strings.TrimPrefix(m.Text, "[Tệp] "))
	}
	return ""
}

// Search and presentation must agree. The generated timeline label for a
// photo or contact often contains none of the words in the actual title.
func inChatMessageText(m inbox.Message) string {
	x := m.Details()
	return inChatTextFor(m, x)
}

func inChatTextFor(m inbox.Message, x inbox.Extra) string {
	switch x.Kind(m) {
	case model.MsgTypeFile:
		return inChatFileName(m)
	case model.MsgTypePhoto, model.MsgTypeVideo:
		return x.Card(m).Title
	case model.MsgTypeContact:
		c := x.Card(m)
		if c.Type == inbox.MsgTypeCall {
			return ""
		}
		if c.Action == "recommened.link" {
			return inChatLinkFields(x, c, true)
		}
		if c.Title != "" {
			return c.Title
		}
		if v, ok := strings.CutPrefix(m.Text, "[Danh thiếp]"); ok {
			return strings.TrimSpace(v)
		}
		if c.Contact != nil {
			return c.Contact.Name
		}
		return ""
	case model.MsgTypeText:
		if m.Image == 0 {
			return m.Text
		}
	}
	return ""
}

// Only a recommended link exposes mediaTitle and src to message search.
// The renderer also shows href in the preview, but the index does not
// match the query against the URL or unrelated attachment metadata.
func inChatLinkFields(x inbox.Extra, c inbox.Card, preview bool) string {
	var body struct{ Params json.RawMessage }
	var params struct{ MediaTitle, Src string }
	if json.Unmarshal(x.Payload, &body) == nil && len(body.Params) > 0 {
		_ = json.Unmarshal(decodeObject(body.Params), &params)
	}
	var fields []string
	if preview {
		if len(body.Params) == 0 {
			for _, s := range []string{c.Title, c.Description, c.URL} {
				if s != "" {
					return s
				}
			}
			return ""
		}
		fields = []string{c.Title, params.MediaTitle, c.Description, params.Src, c.URL}
	} else {
		fields = []string{c.Title, c.Description, params.MediaTitle, params.Src}
	}
	return strings.Join(slices.DeleteFunc(fields, func(s string) bool { return s == "" }), " ")
}

func (f inChatFilter) matchesSender(m inbox.Message) bool {
	switch f.Sender {
	case "":
		return true
	case "0":
		return m.Self || m.UID == "0"
	default:
		return !m.Self && m.UID != "" && strings.TrimPrefix(m.UID, "u") == strings.TrimPrefix(f.Sender, "u")
	}
}

// File matches have their own limit. The enhanced panel also includes
// them in the wider message query (preload-shared-worker @1632127).
func (f inChatFilter) match(terms *search.Terms, m inbox.Message, wantMessages, wantFiles bool) (file, matched bool) {
	if !f.matchesSender(m) || (f.StartMS > 0 || f.EndMS > 0) && (m.At <= 0 || m.At < f.StartMS || f.EndMS > 0 && m.At > f.EndMS) {
		return
	}
	if !wantMessages && (m.Plain || m.Extra == "" && !strings.HasPrefix(m.Text, "[Tệp] ")) {
		return
	}
	var text string
	x := m.Details()
	switch x.Kind(m) {
	case model.MsgTypeFile:
		if !wantFiles && !(wantMessages && f.IncludeFilesInMessages) {
			return
		}
		file = true
		text = inChatFileName(m)
	case model.MsgTypeContact:
		if !wantMessages {
			return
		}
		c := x.Card(m)
		if c.Type == inbox.MsgTypeCall {
			return
		}
		switch c.Action {
		case "recommened.link":
			text = inChatLinkFields(x, c, false)
		case "recommened.user", "recommened.vip":
			text = c.Title
			if c.Contact != nil && c.Contact.Phone != "" {
				text = strings.TrimSpace(text + " " + c.Contact.Phone)
			}
		default:
			text = inChatTextFor(m, x)
		}
	default:
		if !wantMessages {
			return
		}
		text = inChatTextFor(m, x)
	}
	return file, terms.Matches(text)
}

type inChatSource struct {
	id     model.ID
	slot   int
	a      *archive
	store  *inbox.Store
	sample *sampleDB
	memory []inbox.Message
}

// Called on SDL. Copy only the bounded view, never retain a reference to
// mutable widgets or read a SQLite row on the rendering thread.
func startInChatQuery(ctx context.Context, view *groupView, slot int, a *archive, filter inChatFilter) <-chan inChatResults {
	out := make(chan inChatResults, 1)
	if view == nil || slot < 0 || slot >= len(view.rows) || view.rows[slot].ID == "" || view.rows[slot].Left || view.rows[slot].Removed {
		out <- inChatResults{}
		return out
	}
	s := inChatSource{id: view.rows[slot].ID, slot: slot, a: a, store: view.store}
	if view == groups {
		if slot != selected || screenLock.open() || !chatAccess(s.id) || view.store != nil && view.store.Left(s.id) {
			out <- inChatResults{}
			return out
		}
		if a == nil {
			s.sample = local
		}
	}
	if s.sample == nil {
		s.memory = append(slices.Clone(view.page), view.history...)
	}
	n := online
	var account context.Context
	if n != nil {
		account = n.ctx
	}
	job := func() {
		// A slow or incomplete file scan must not hold back the first
		// screen of messages. Only the newest snapshot can be useful.
		publish := func(r inChatResults) {
			select {
			case <-out:
			default:
			}
			out <- r
			wakeUI()
		}
		if account != nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			stop := context.AfterFunc(account, cancel)
			defer stop()
			defer cancel()
		}
		publish(s.run(ctx, filter, publish))
	}
	if n != nil && n.wg != nil && !n.closed.Load() {
		n.wg.Go(job)
	} else {
		go job()
	}
	return out
}

func inChatLimit(n int) int {
	if n == 0 {
		return 5
	}
	return max(n, 0)
}

func (s inChatSource) run(ctx context.Context, f inChatFilter, publish func(inChatResults)) inChatResults {
	if err := ctx.Err(); err != nil {
		return inChatResults{Err: err}
	}
	var terms search.Terms
	terms.Compile(f.Query, f.LegacyMatching)
	if (terms.Empty() && f.Sender == "" && f.StartMS <= 0 && f.EndMS <= 0) || (f.StartMS > 0 && f.EndMS > 0 && f.StartMS > f.EndMS) ||
		f.MessageLimit < 0 && f.FileLimit < 0 {
		return inChatResults{}
	}
	ml, fl := inChatLimit(f.MessageLimit), inChatLimit(f.FileLimit)
	now := time.Now().UnixMilli()
	result := inChatResults{}
	ram := s.memory
	if s.store != nil {
		cursor := int64(-1)
		for i := 0; i < 2; i++ {
			page, next, err := s.store.Page(s.slot, cursor, inbox.MaxPage)
			if err != nil {
				return inChatResults{Err: err}
			}
			ram = append(ram, page...)
			if next < 0 || next == cursor {
				break
			}
			cursor = next
		}
	}
	// Live rows may not yet be on disk. Limit the overlap index to the
	// current view and journal head. SQLite already enforces unique IDs.
	seen := make(map[string]bool, len(ram))
	ram = slices.DeleteFunc(ram, func(m inbox.Message) bool {
		if !canSearchInChat(s.a, s.id, m, now) || seen[m.ID] {
			return true
		}
		seen[m.ID] = true
		return false
	})
	slices.SortStableFunc(ram, func(a, b inbox.Message) int { return cmp.Compare(b.At, a.At) })
	isDoc := s.a != nil && s.a.isCloudThread(s.id)
	from, to := f.StartMS, f.EndMS
	if isDoc {
		// A confirmed copy just outside the filter may still invalidate an
		// in-range phone placeholder. Project the pair before filtering.
		if from > 0 {
			from = max(0, from-documentFallbackWindowMS)
		}
		if to > 0 {
			to = min(to, math.MaxInt64-documentFallbackWindowMS) + documentFallbackWindowMS
		}
	}
	lastPublish := time.Now()
	lastTotal := 0
	messageFull := func() bool { return ml == 0 || result.MoreMessages }
	fileFull := func() bool { return fl == 0 || result.MoreFiles }
	// Keep a bounded overlap on both sides of a My Documents page. The
	// provisional row may be either newer or older than the server copy,
	// including when the newer one is only present in the live window.
	const overlap = 2 * inbox.MaxPage
	var previous, pending []inbox.Message
	// The thread-index scan already excludes tombstones. Check for racing
	// recalls and older RAM aliases on the small set of actual matches,
	// avoiding a second index lookup for every unrelated message.
	candidates := make([]inbox.Message, 0, inbox.MaxPage)
	var kind [inbox.MaxPage]bool
	// The PC joins pages by msgId and by (cliMsgId, fromUid, toUid).
	// This source is already scoped to a single recipient. The personal
	// cloud also compares media metadata before merging reused client IDs.
	type clientKey struct {
		client, sender string
		file           bool
	}
	delivered := make(map[clientKey]bool)
	accept := func() error {
		if len(candidates) == 0 {
			return nil
		}
		if s.store != nil {
			s.store.ApplyChanges(s.slot, candidates)
		}
		if s.a != nil {
			if err := s.a.redact(ctx, s.id, candidates); err != nil {
				return err
			}
		}
		for i, m := range candidates {
			if !canSearchInChat(s.a, s.id, m, now) {
				continue
			}
			if !isDoc && m.ClientID != "" && m.ClientID != "0" && (m.UID != "" || m.Self) {
				uid := m.UID
				if m.Self {
					uid = "0"
				}
				k := clientKey{m.ClientID, uid, kind[i]}
				if delivered[k] {
					continue
				}
				delivered[k] = true
			}
			if kind[i] && !fileFull() {
				if len(result.Files) < fl {
					result.Files = append(result.Files, m)
				} else {
					result.MoreFiles = true
				}
			}
			if (!kind[i] || f.IncludeFilesInMessages) && !messageFull() {
				if len(result.Messages) < ml {
					result.Messages = append(result.Messages, m)
				} else {
					result.MoreMessages = true
				}
			}
		}
		clear(candidates)
		candidates = candidates[:0]
		return nil
	}
	add := func(page []inbox.Message, fromDisk, final bool) error {
		if fromDisk && len(seen) > 0 {
			page = slices.DeleteFunc(page, func(m inbox.Message) bool { return seen[m.ID] })
		}
		if isDoc {
			page = append(pending, page...)
			pending = nil
		}
		if len(page) == 0 {
			return nil
		}
		var aliases map[string]string
		if isDoc {
			if s.store != nil {
				s.store.ApplyChanges(s.slot, page)
			}
			// Only the small in-memory overlap can have missed a removal
			// before the SQLite scan. Never use it as proof of a live copy.
			if !fromDisk {
				for block := range slices.Chunk(page, 128) {
					if err := s.a.redact(ctx, s.id, block); err != nil {
						return err
					}
				}
			}
			previous = append(previous, page...)
			aliases = documentViewAliases(previous, s.id, s.a.owner)
			if !final {
				end := max(0, len(page)-overlap)
				pending = slices.Clone(page[end:])
				page = page[:end]
			}
			end := len(previous) - len(pending)
			previous = slices.Clone(previous[max(0, end-overlap):end])
		}
		for _, m := range page {
			if !canSearchInChat(s.a, s.id, m, now) || aliases[m.ID] != "" {
				continue
			}
			file, match := f.match(&terms, m, !messageFull(), !fileFull())
			if !match {
				continue
			}
			kind[len(candidates)] = file
			candidates = append(candidates, m)
			if len(candidates) == cap(candidates) {
				if err := accept(); err != nil {
					return err
				}
			}
			if messageFull() && fileFull() {
				break
			}
		}
		return accept()
	}
	// Merge in timestamp order. A detached page can be much older than
	// the newest on-disk match, so appending all RAM hits first is wrong.
	var edge inbox.Message
	for {
		if err := ctx.Err(); err != nil {
			return inChatResults{Err: err}
		}
		var batch []inbox.Message
		var err error
		switch {
		case s.a != nil:
			batch, err = s.a.physicalWindowInRange(ctx, s.id, edge, false, 128, from, to)
		case s.sample != nil:
			batch, err = s.sample.inChatWindow(ctx, s.slot, s.id, edge)
		}
		if err != nil {
			return inChatResults{Err: err}
		}
		if len(batch) == 0 {
			if err = add(ram, false, true); err != nil {
				return inChatResults{Err: err}
			}
			break
		}
		last := batch[len(batch)-1]
		if last.ID == "" || last.ID == edge.ID && last.At == edge.At {
			return inChatResults{Err: errors.New("invalid chat search cursor")}
		}
		edge = inbox.Message{ID: last.ID, At: last.At}
		// Equal timestamps are kept in the stable order returned by the
		// thread index. Prefer the latest live representation of a row.
		i := 0
		for i < len(ram) && ram[i].At >= edge.At {
			i++
		}
		if i != 0 {
			combined := make([]inbox.Message, 0, len(batch)+i)
			combined = append(combined, ram[:i]...)
			for _, m := range batch {
				if !seen[m.ID] {
					combined = append(combined, m)
				}
			}
			slices.SortStableFunc(combined, func(a, b inbox.Message) int { return cmp.Compare(b.At, a.At) })
			err = add(combined, false, false)
			ram = ram[i:]
		} else {
			err = add(batch, true, false)
		}
		if err != nil {
			return inChatResults{Err: err}
		}
		if messageFull() && fileFull() {
			break
		}
		if !isDoc && f.StartMS > 0 && last.At < f.StartMS {
			break
		}
		if total := len(result.Messages) + len(result.Files); publish != nil && total > lastTotal && time.Since(lastPublish) >= 80*time.Millisecond {
			partial := result
			partial.Partial = true
			partial.Messages = slices.Clone(result.Messages)
			partial.Files = slices.Clone(result.Files)
			publish(partial)
			lastPublish = time.Now()
			lastTotal = total
		}
	}
	return result
}

func (d *sampleDB) inChatWindow(ctx context.Context, slot int, id model.ID, edge inbox.Message) ([]inbox.Message, error) {
	// The demo schema stores display names, not sender IDs. Map only
	// unambiguous members of this conversation and never another group.
	q := `SELECT id,at,coalesce(sender,''),body,self,image_no,
	    coalesce((SELECT data FROM message_extras WHERE mid=messages.id),''),
	    CASE WHEN self=1 THEN '0'
	        WHEN (SELECT members FROM threads WHERE id=messages.cid)=0 THEN cast(cid AS TEXT)
	        ELSE coalesce((SELECT cast(min(t.id) AS TEXT) FROM thread_members tm
	             JOIN threads t ON t.id=tm.uid WHERE tm.cid=messages.cid AND t.name=messages.sender
	             HAVING count(*)=1),'') END
	    FROM messages WHERE cid=?`
	args := []any{slot}
	if edge.ID != "" {
		q += " AND (at,id)<(?,?)"
		args = append(args, edge.At, edge.ID)
	}
	rows, err := d.QueryContext(ctx, q+" ORDER BY at DESC,id DESC LIMIT 128", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []inbox.Message
	for rows.Next() {
		var m inbox.Message
		var image int
		if err = rows.Scan(&m.ID, &m.At, &m.Sender, &m.Text, &m.Self, &image, &m.Extra, &m.UID); err != nil {
			return nil, err
		}
		m.ThreadID = id.String()
		m.Image = image + 1
		if m.Text == "Tin nhắn đã thu hồi" {
			m.Recall()
		}
		page = append(page, m)
	}
	return page, rows.Err()
}
