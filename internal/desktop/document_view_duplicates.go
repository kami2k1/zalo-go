package desktop

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// If a phone placeholder sits on a page edge, waiting for another wheel
// event can paint it before the official copy arrives. Read ahead only in
// this paging direction, keeping every intervening row (and any conflicting
// client-ID matches). The raw edge remains a real SQLite row. The caller
// already runs on the history worker, never the SDL thread.
func documentViewWindow(ctx context.Context, a *archive, thread model.ID, edge inbox.Message, newer bool) ([]inbox.Message, error) {
	return documentViewWindowLimit(ctx, a, thread, edge, newer, inbox.MaxPage)
}

func documentViewWindowLimit(ctx context.Context, a *archive, thread model.ID, edge inbox.Message, newer bool, limit int) ([]inbox.Message, error) {
	page, err := a.windowLimit(ctx, thread, edge, newer, limit)
	if err != nil || len(page) < inbox.MaxPage || len(thread) < 2 || thread[0] != 'u' || !a.isCloudThread(thread) {
		return page, err
	}
	boundary := page[len(page)-1]
	if newer {
		boundary = page[0]
	}
	var candidates map[string]bool
	for _, m := range page {
		if m.Extra == "" || !m.Self || m.LocalID != "" || m.ThreadID != thread.String() || !m.HasProvisionalID() || !validID(model.ID(m.ClientID)) ||
			m.At <= 0 || boundary.At <= 0 || max(m.At, boundary.At)-min(m.At, boundary.At) > documentFallbackWindowMS {
			continue
		}
		if candidates == nil {
			candidates = make(map[string]bool)
		}
		candidates[m.ClientID] = true
	}
	if len(candidates) == 0 {
		return page, nil
	}
	// The same indexed (thread, ts, mid) seek is used for both directions.
	// Only pull enough of the bounded lookahead into the current window to
	// cover the last candidate, not an entire unrelated second page.
	neighbors, e := a.windowLimit(ctx, thread, boundary, newer, 2*inbox.MaxPage)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return page, nil
	}
	if newer {
		for i, m := range neighbors {
			if candidates[m.ClientID] {
				return append(neighbors[i:], page...), nil
			}
		}
	} else {
		for i := len(neighbors) - 1; i >= 0; i-- {
			if candidates[neighbors[i].ClientID] {
				return append(page, neighbors[:i+1]...), nil
			}
		}
	}
	return page, nil
}

// The desktop cloud merge keys the view by cliMsgId and sender (PC 26.12.20,
// 230218–225, 643990–644095). A reused client ID must never make two distinct
// server messages or two different attachments disappear from local history.
func (n *network) documentViewOwner(id model.ID) model.ID {
	if n == nil || len(id) < 2 || id[0] != 'u' {
		return ""
	}
	if n.c != nil {
		if id != cloudOfMeThreadID(n.c) {
			return ""
		}
		owner := n.c.SelfID()
		if n.archive != nil && n.archive.owner != owner {
			return ""
		}
		return owner
	}
	if n.archive != nil && n.archive.isCloudThread(id) {
		return n.archive.owner
	}
	return ""
}

func documentViewAliases(page []inbox.Message, thread, owner model.ID) map[string]string {
	if len(page) < 2 || !validID(owner) || len(thread) < 2 || thread[0] != 'u' || !validID(thread[1:]) {
		return nil
	}
	// Scan only candidate pairs. There is no JSON work on ordinary pages.
	type pair struct{ provisional, server, count int }
	var byClient map[string]pair
	for i := range page {
		m := &page[i]
		if m.Extra == "" || !m.Self || !m.HasProvisionalID() || !validID(model.ID(m.ClientID)) {
			continue
		}
		if byClient == nil {
			byClient = make(map[string]pair)
		}
		byClient[m.ClientID] = pair{provisional: i, server: -1}
	}
	if len(byClient) == 0 {
		return nil
	}
	occupied := make(map[string]int, len(page))
	for i := range page {
		m := &page[i]
		occupied[m.ID]++
		p, ok := byClient[m.ClientID]
		if !ok || m.ThreadID != thread.String() {
			continue
		}
		p.count++
		if i != p.provisional && !m.HasProvisionalID() {
			p.server = i
		}
		byClient[m.ClientID] = p
	}
	var aliases map[string]string
	for _, p := range byClient {
		if p.count != 2 || p.server < 0 {
			continue
		}
		a, b := page[p.provisional], page[p.server]
		if occupied[a.ID] != 1 || occupied[b.ID] != 1 || a.ThreadID != thread.String() || !documentMediaPair(a, b, owner) {
			continue
		}
		if aliases == nil {
			aliases = make(map[string]string)
		}
		aliases[a.ID] = b.ID
	}
	return aliases
}

func documentMediaPair(a, b inbox.Message, owner model.ID) bool {
	if a.ID == b.ID || !validID(model.ID(b.ID)) || (a.GlobalID != "" && a.GlobalID != "0" && a.GlobalID != a.ID) ||
		a.At <= 0 || b.At <= 0 || max(a.At, b.At)-min(a.At, b.At) > documentFallbackWindowMS ||
		a.Quote != b.Quote || a.Pinned != b.Pinned || a.TopicID != b.TopicID || a.Reaction != b.Reaction ||
		a.ReactionCount != b.ReactionCount || a.LastPeerReaction != b.LastPeerReaction {
		return false
	}
	for _, m := range []inbox.Message{a, b} {
		if !m.Self || (m.UID != "0" && m.UID != owner.String()) || m.LocalID != "" || m.SendState != "" ||
			m.Transient || m.Expires != 0 || m.Expired || m.DeletedForMe || m.Recalled ||
			m.Status == inbox.StatusFailed || m.Status == inbox.StatusPending {
			return false
		}
	}
	x, y := a.Details(), b.Details()
	if x.Type != y.Type || x.PayloadOmitted || y.PayloadOmitted || x.QuoteID != y.QuoteID ||
		!reflect.DeepEqual(x.Quote, y.Quote) || !reflect.DeepEqual(x.QuotePreview, y.QuotePreview) ||
		!reflect.DeepEqual(x.Styles, y.Styles) || !reflect.DeepEqual(x.Mentions, y.Mentions) || x.Urgency != y.Urgency {
		return false
	}
	switch x.Type {
	case model.MsgTypeSticker, model.MsgTypePhoto, model.MsgTypeFile, inbox.MsgTypeDoodle:
	default:
		return false
	}
	ac, bc := x.Card(a), y.Card(b)
	if ac.IsAlbum != bc.IsAlbum || ac.AlbumID != bc.AlbumID || ac.AlbumIndex != bc.AlbumIndex || ac.AlbumTotal != bc.AlbumTotal ||
		ac.IsAlbum && ac.AlbumID == "" || ac.Description != "" && ac.Description != bc.Description ||
		ac.Size > 0 && bc.Size > 0 && ac.Size != bc.Size ||
		ac.Checksum != "" && bc.Checksum != "" && ac.Checksum != bc.Checksum {
		return false
	}
	if x.Type == model.MsgTypeSticker {
		s, t := ac.Sticker, bc.Sticker
		return s != nil && t != nil && validID(s.StickerID) && validID(s.CateID) && s.StickerID == t.StickerID && s.CateID == t.CateID && s.PackID == t.PackID
	}
	if x.Type == model.MsgTypeFile && ac.FileName != "" && bc.FileName != "" && ac.FileName != bc.FileName {
		return false
	}
	return ac.Size > 0 && ac.Size == bc.Size && strings.TrimSpace(ac.Checksum) != "" && ac.Checksum != "0" && ac.Checksum == bc.Checksum
}

// Rows remain in the raw page for SQLite cursor and anchor calculations.
// A wheel step spans one painted row (or album), including its skipped slots.
type documentView struct {
	thread, owner   model.ID
	source, visible []inbox.Message
	aliases         map[string]string
	paint, starts   []int
}

func (v *documentView) prepare(page []inbox.Message, thread, owner model.ID) []inbox.Message {
	if owner == "" || len(page) < 2 {
		*v = documentView{}
		return page
	}
	if v.thread == thread && v.owner == owner && slices.Equal(v.source, page) {
		if v.visible != nil {
			return v.visible
		}
		return page
	}
	*v = documentView{thread: thread, owner: owner, source: slices.Clone(page), aliases: documentViewAliases(page, thread, owner)}
	if len(v.aliases) == 0 {
		return page
	}
	v.paint = make([]int, len(page))
	v.visible = make([]inbox.Message, 0, len(page)-len(v.aliases))
	v.starts = make([]int, 0, cap(v.visible)+1)
	for i, m := range page {
		if v.aliases[m.ID] != "" {
			v.paint[i] = max(0, len(v.visible)-1)
			continue
		}
		v.paint[i] = len(v.visible)
		v.starts = append(v.starts, i)
		v.visible = append(v.visible, m)
	}
	v.starts[0] = 0
	v.starts = append(v.starts, len(page))
	return v.visible
}

func (v *documentView) projected(page []inbox.Message, index int) bool {
	return index >= 0 && index < len(page) && len(v.paint) == len(page) && v.source[index].ID == page[index].ID && v.source[index].ThreadID == page[index].ThreadID &&
		v.source[0].ID == page[0].ID && v.source[len(page)-1].ID == page[len(page)-1].ID
}

func (v *documentView) message(page []inbox.Message, index int) inbox.Message {
	if v.projected(page, index) {
		return v.visible[v.paint[index]]
	}
	return page[index]
}

func (v *documentView) canonical(id string) string {
	if real := v.aliases[id]; real != "" {
		return real
	}
	return id
}
