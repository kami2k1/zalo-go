package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"hash/maphash"
	"net/http"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The entire public result is counters. Neither a report nor a test failure
// includes a message, identity, timestamp, attachment, path, or remote error.
type documentIdentityReport struct {
	docControlCounts
	docTupleCounts
	Complete, LocalPages, CloudPages, LocalRows, CloudRows                                                                     int
	ReadError, Interrupted, PageLimit, RepeatedCursor, RepeatedPage, RepeatedRows, InconsistentRows                            int
	Redacted, RecallTargets, Controls, Ephemeral, InvalidRows                                                                  int
	MidMid, MidGlobal, GlobalMid, GlobalGlobal, AmbiguousID                                                                    int
	LegacyLocalOnly, LocalOnly, RemoteOnly, IDIsClient, Temporary, ExplicitGlobal                                              int
	ClientOverlap, SenderMismatch, UnknownSender, SameSender, LocalMany, RemoteMany, OneToOne, Compared, LocalCanonicalSibling int
	BothSelf, GlobalConflict, SameKind, DifferentKind, SameTypedKind, MissingTypedKind                                         int
	BothBlank, OneBlank, EqualPreview, DifferentPreview, EqualLabel, QuoteMismatch                                             int
	MissingTime, ExactTime, WithinSecond, WithinMinute, DifferentScale                                                         int
	MediaMatch, MediaConflict, MediaUnknown, MediaKindMismatch, MediaMatchDifferentPreview, AlbumConflict                      int
	LedgerMatch, LedgerConflict, LedgerAmbiguous, LedgerMissing                                                                int
}

// No message body or URL survives the page callback. One run's random tags
// allow only within-run comparisons. They are never an identity or a decision
// that a row is safe to delete.
type docProbeRow struct {
	invalidClient                                  bool
	mid, global, cli, sender                       string
	kind                                           model.MsgType
	at                                             int64
	self, typed, label, media                      bool
	preview, quote, checksum, album, sticker, pack uint64
	size                                           int64
	albumIndex                                     int
}

type docProbeKey struct{ cli, sender string }

func (r docProbeRow) key() docProbeKey { return docProbeKey{r.cli, r.sender} }

func docProbeSummary(seed maphash.Seed, owner model.ID, m inbox.Message) docProbeRow {
	tag := func(s string) uint64 {
		if s == "" {
			return 0
		}
		return maphash.String(seed, s) | 1
	}
	x := m.Details()
	r := docProbeRow{mid: m.ID, kind: x.Kind(m), at: m.At, typed: x.Type != "", preview: tag(m.Text)}
	if m.GlobalID != m.ID && m.GlobalID != "0" {
		r.global = m.GlobalID
	}
	if validID(model.ID(m.ClientID)) {
		r.cli = m.ClientID
	} else if m.ClientID != "" {
		r.invalidClient = true
	}
	uid := model.ID(m.UID)
	if uid == "0" {
		uid = owner
	}
	if validID(uid) && (!m.Self || uid == owner) {
		r.sender = uid.String()
		r.self = uid == owner
	}
	if x.Quote != nil && !x.Quote.GlobalMsgID.IsEmpty() && x.Quote.GlobalMsgID != "0" {
		r.quote = tag(x.Quote.GlobalMsgID.String())
	} else if x.QuoteID != "0" {
		r.quote = tag(x.QuoteID)
	}
	switch r.kind {
	case model.MsgTypePhoto, model.MsgTypeFile, model.MsgTypeVideo, model.MsgTypeVoice, model.MsgTypeGIF, model.MsgTypeSticker, inbox.MsgTypeDoodle, inbox.MsgTypePhotoGroup:
		r.media = true
		c := x.Card(m)
		r.size = c.Size
		r.checksum = tag(c.Checksum)
		if c.AlbumID != "" && c.AlbumID != "0" {
			r.album, r.albumIndex = tag(c.AlbumID), c.AlbumIndex
		}
		if s := c.Sticker; s != nil {
			if validID(s.StickerID) {
				r.sticker = tag(s.StickerID.String())
			}
			if validID(s.CateID) {
				r.pack = tag(s.CateID.String())
			}
		}
		switch m.Text {
		case "[Hình ảnh]", "[Sticker]", "[Tệp]", "[Video]", "[GIF]", "[Tin nhắn thoại]":
			r.label = true
		}
	}
	return r
}

type docProbeIndex struct {
	rows    map[string]docProbeRow
	aliases map[string][]string
	// The value is true if at least one candidate has no verified sender.
	clients map[string]bool
	keys    map[docProbeKey][]string
}

func indexDocProbeRows(rows map[string]docProbeRow, recalled map[string]bool, out *documentIdentityReport) docProbeIndex {
	ix := docProbeIndex{rows: rows, aliases: make(map[string][]string), clients: make(map[string]bool), keys: make(map[docProbeKey][]string)}
	for mid, r := range rows {
		if recalled[mid] || (r.global != "" && recalled[r.global]) {
			out.Redacted++
			delete(rows, mid)
			continue
		}
		if r.global != "" {
			ix.aliases[r.global] = append(ix.aliases[r.global], mid)
		}
		if r.cli != "" {
			ix.clients[r.cli] = ix.clients[r.cli] || r.sender == ""
			if r.sender != "" {
				ix.keys[r.key()] = append(ix.keys[r.key()], mid)
			}
		}
	}
	return ix
}

// Report each direction separately. When GlobalMsgID falls back to the
// primary ID it is not evidence for a second match.
func (ix docProbeIndex) matches(r docProbeRow, out *documentIdentityReport) bool {
	_, mm := ix.rows[r.mid]
	mg := ix.aliases[r.mid]
	_, gm := ix.rows[r.global]
	gg := ix.aliases[r.global]
	if out != nil {
		if mm {
			out.MidMid++
		}
		if len(mg) > 0 {
			out.MidGlobal++
		}
		if gm {
			out.GlobalMid++
		}
		if len(gg) > 0 {
			out.GlobalGlobal++
		}
		if !mm && len(mg) == 0 {
			out.LegacyLocalOnly++
		}
		// Multiple paths to the same counterpart still represent a single row.
		var first string
		ambiguous := false
		observe := func(mid string) {
			if first == "" {
				first = mid
			} else if first != mid {
				ambiguous = true
			}
		}
		if mm {
			observe(r.mid)
		}
		if gm {
			observe(r.global)
		}
		for _, aliases := range [][]string{mg, gg} {
			if len(aliases) > 0 {
				observe(aliases[0])
				ambiguous = ambiguous || len(aliases) > 1
			}
		}
		if ambiguous {
			out.AmbiguousID++
		}
	}
	return mm || len(mg) > 0 || gm || len(gg) > 0
}

func (out *documentIdentityReport) mediaPair(l, r docProbeRow) {
	if !l.media && !r.media {
		return
	}
	if l.kind != r.kind {
		out.MediaKindMismatch++
		return
	}
	albumConflict := l.album != 0 && r.album != 0 && (l.album != r.album || l.albumIndex != r.albumIndex)
	if albumConflict {
		out.AlbumConflict++
	}
	size := l.size > 0 && r.size > 0
	sum := l.checksum != 0 && r.checksum != 0
	sticker := l.sticker != 0 && r.sticker != 0
	pack := l.pack != 0 && r.pack != 0
	switch {
	case albumConflict || (size && l.size != r.size) || (sum && l.checksum != r.checksum) ||
		(sticker && l.sticker != r.sticker) || (pack && l.pack != r.pack):
		out.MediaConflict++
	case (sum && size) || (sticker && pack):
		out.MediaMatch++
		if l.preview != r.preview {
			out.MediaMatchDifferentPreview++
		}
	default:
		out.MediaUnknown++
	}
}

func (out *documentIdentityReport) pair(l, r docProbeRow, ledger map[string]map[string]bool) {
	out.Compared++
	if l.self && r.self {
		out.BothSelf++
		targets := ledger[l.cli]
		switch {
		case len(targets) == 0:
			out.LedgerMissing++
		case len(targets) > 1:
			out.LedgerAmbiguous++
		case targets[r.mid] || (r.global != "" && targets[r.global]):
			out.LedgerMatch++
		default:
			out.LedgerConflict++
		}
	}
	if l.global != "" && r.global != "" && l.global != r.global {
		out.GlobalConflict++
	}
	if l.kind == r.kind {
		out.SameKind++
	} else {
		out.DifferentKind++
	}
	if !l.typed || !r.typed {
		out.MissingTypedKind++
	} else if l.kind == r.kind {
		out.SameTypedKind++
	}
	switch {
	case l.preview == 0 && r.preview == 0:
		out.BothBlank++
	case l.preview == 0 || r.preview == 0:
		out.OneBlank++
	case l.preview == r.preview:
		out.EqualPreview++
		if l.label && r.label {
			out.EqualLabel++
		}
	default:
		out.DifferentPreview++
	}
	if l.quote != r.quote {
		out.QuoteMismatch++
	}
	if l.at <= 0 || r.at <= 0 {
		out.MissingTime++
	} else {
		dt := max(l.at, r.at) - min(l.at, r.at)
		if dt == 0 {
			out.ExactTime++
		}
		if dt <= 1000 {
			out.WithinSecond++
		}
		if dt <= 60_000 {
			out.WithinMinute++
		}
		if max(l.at, r.at)/1000 == min(l.at, r.at) {
			out.DifferentScale++
		}
	}
	out.mediaPair(l, r)
}

// Diagnostic only. A sender+client candidate can already have an exact local
// sibling. Compare that candidate, report the ambiguity, never fold the pair.
func (out *documentIdentityReport) compare(local, remote docProbeIndex, ledger map[string]map[string]bool, controls *docControlProbe, thread model.ID) {
	for _, r := range remote.rows {
		if !local.matches(r, nil) {
			out.RemoteOnly++
		}
	}
	for _, l := range local.rows {
		if remote.matches(l, out) {
			continue
		}
		out.LocalOnly++
		if l.global != "" {
			out.ExplicitGlobal++
		}
		if l.cli != "" && l.mid == l.cli {
			out.IDIsClient++
			if l.global == "" {
				out.Temporary++
			}
		}
		unknownRemote, found := remote.clients[l.cli]
		if !found {
			controls.residual(thread, l, remote)
			continue
		}
		out.ClientOverlap++
		if l.sender == "" || unknownRemote || local.clients[l.cli] {
			out.UnknownSender++
			controls.residual(thread, l, remote)
			continue
		}
		peers := remote.keys[l.key()]
		if len(peers) == 0 {
			out.SenderMismatch++
			controls.residual(thread, l, remote)
			continue
		}
		out.SameSender++
		siblings := local.keys[l.key()]
		if len(siblings) > 1 {
			out.LocalMany++
			for _, mid := range siblings {
				if mid != l.mid && remote.matches(local.rows[mid], nil) {
					out.LocalCanonicalSibling++
					break
				}
			}
		}
		if len(peers) > 1 {
			out.RemoteMany++
			controls.residual(thread, l, remote)
			continue
		}
		if len(siblings) == 1 {
			out.OneToOne++
		}
		prev := out.MediaMatch
		out.pair(l, remote.rows[peers[0]], ledger)
		if prev == out.MediaMatch {
			controls.residual(thread, l, remote)
		}
	}
}

var errDocScope = errors.New("invalid document scope")

// There are three distinct populations: transport events, visible local
// history rows and the messages referred to by events. Count them separately.
// In particular, a chat.delete envelope is never itself the deletion target.
type docControlProbe struct {
	tuples        docTupleProbe
	local, remote map[string]model.MsgType
	targets       map[string]bool
	clientTargets map[string]bool
	authorTargets map[docProbeKey]bool
	visible       map[string]bool
	checkHidden   func(context.Context, string) (bool, bool, error)
	counters      docControlCounts
}
type docControlCounts struct {
	LocalDelete, LocalUndo, LocalDeleteEveryone, LocalSystem                                                                int
	CloudDelete, CloudUndo, CloudDeleteEveryone, CloudSystem                                                                int
	LocalControlsInHistory, LocalSystemInHistory, LocalControlAlsoCloud                                                     int
	ControlsNoTarget, ControlsWrongScope, ControlsInvalidType, ControlTargets, ControlTargetClients                         int
	TargetVisibleLocal, TargetVisibleCloud, TargetHiddenRecall, TargetHiddenDelete, TargetNotStored                         int
	TargetClientAndAuthorLocal, TargetClientAmbiguousLocal                                                                  int
	Residual, ResidualText, ResidualPhoto, ResidualSticker, ResidualFile, ResidualOtherMedia, ResidualSystem, ResidualOther int
	ResidualNoClient, ResidualInvalidClient, ResidualNoClientPeer, ResidualTemporary                                        int
	ResidualSenderOwner, ResidualSenderDocs, ResidualSenderOther, ResidualSenderUnknown                                     int
	ResidualTargetID, ResidualTargetClient, ResidualTargetSenderClient                                                      int
}

func newDocControlProbe() *docControlProbe {
	return &docControlProbe{local: map[string]model.MsgType{}, remote: map[string]model.MsgType{}, targets: map[string]bool{},
		clientTargets: map[string]bool{}, authorTargets: map[docProbeKey]bool{}, visible: map[string]bool{}}
}

func archivedDocControlProbe(a *archive, thread model.ID) *docControlProbe {
	p := newDocControlProbe()
	p.checkHidden = func(ctx context.Context, mid string) (bool, bool, error) {
		var recalled, deleted int
		key := a.tag(mid)
		err := a.reader().QueryRowContext(ctx, "SELECT COALESCE(MAX(hidden=1),0), COALESCE(MAX(hidden=2),0) FROM history WHERE thread=? AND (mid=? OR global_mid=?)", a.tag(thread.String())[:12], key, key).Scan(&recalled, &deleted)
		return recalled != 0, deleted != 0, err
	}
	return p
}

func docSystemType(kind model.MsgType) bool {
	switch kind {
	case inbox.MsgTypeInfoChat, inbox.MsgTypeGroupEvent, inbox.MsgTypeKickGroup, inbox.MsgTypeDisbandGroup,
		inbox.MsgTypeNotePin, inbox.MsgTypePinEvent, inbox.MsgTypeTopicEvent, inbox.MsgTypeOA:
		return true
	}
	return false
}

type docControlTarget struct {
	GlobalDelMsgID, ClientDelMsgID, GlobalMsgID, CliMsgID model.ID
	UIDFrom, UIDTo, Type, ActionType                      model.ID
}

func (p *docControlProbe) event(local bool, thread, owner model.ID, mid, sender, envelopeClient string, kind model.MsgType, raw json.RawMessage) {
	rows := p.remote
	if local {
		rows = p.local
	}
	if _, seen := rows[mid]; seen && mid != "" && mid != "0" {
		return
	}
	stat := &p.counters
	switch kind {
	case inbox.MsgTypeDelete:
		if local {
			stat.LocalDelete++
		} else {
			stat.CloudDelete++
		}
	case inbox.MsgTypeDeleteAll:
		if local {
			stat.LocalDeleteEveryone++
		} else {
			stat.CloudDeleteEveryone++
		}
	case model.MsgTypeUndo:
		if local {
			stat.LocalUndo++
		} else {
			stat.CloudUndo++
		}
	default:
		if !docSystemType(kind) {
			return
		}
		if local {
			stat.LocalSystem++
		} else {
			stat.CloudSystem++
		}
		rows[mid] = kind
		return
	}
	rows[mid] = kind
	var targets []docControlTarget
	if json.Unmarshal(raw, &targets) != nil {
		var target docControlTarget
		if json.Unmarshal(raw, &target) == nil {
			targets = []docControlTarget{target}
		}
	}
	var elements []json.RawMessage
	if kind == inbox.MsgTypeDelete && json.Unmarshal(raw, &elements) != nil {
		elements = []json.RawMessage{raw}
	}
	found := false
	for i, target := range targets {
		var element json.RawMessage
		if i < len(elements) {
			element = elements[i]
		}
		p.tuples.observe(local, thread, owner, mid, sender, envelopeClient, kind, target, element)
		if !docProbePeerOK(target.UIDTo, thread, owner) || !docProbePeerOK(target.UIDFrom, thread, owner) {
			stat.ControlsWrongScope++
			continue
		}
		if kind == inbox.MsgTypeDelete && target.Type != "" && target.Type != "1" && target.Type != "3" {
			stat.ControlsInvalidType++
			continue
		}
		global, cli := target.GlobalDelMsgID, target.ClientDelMsgID
		author := target.UIDFrom.String()
		if kind == model.MsgTypeUndo {
			global, cli = target.GlobalMsgID, target.CliMsgID
			if author == "" {
				author = sender
			}
		}
		if validID(global) {
			p.targets[global.String()] = true
			found = true
		}
		if validID(cli) {
			p.clientTargets[cli.String()] = true
			found = true
			if author == "0" {
				author = owner.String()
			}
			if validID(model.ID(author)) {
				p.authorTargets[docProbeKey{cli.String(), author}] = true
			}
		}
	}
	if !found {
		stat.ControlsNoTarget++
	}
}

func docProbePeerOK(uid, thread, owner model.ID) bool {
	return uid == "" || uid == "0" || uid == owner || uid == thread || "u"+uid.String() == thread.String()
}

// Observe control events before convertCloudHistoryPage discards undo envelopes.
// This is the same isOA history request as fetchCloudHistoryPage, once per page.
func (p *docControlProbe) fetch(c *zalo.Client) cloudFetch {
	return func(ctx context.Context, thread model.ID, cur cloudCursor) (cloudBatch, error) {
		if thread != cloudOfMeThreadID(c) || thread == "" {
			return cloudBatch{}, errDocScope
		}
		if cur.mid == "" || cur.mid == "0" {
			cur.mid = zalo.MaxCloudMsgID
		}
		req := zalo.CloudHistoryReq{GroupID: cloudOfMeUID(c), GlobalMsgID: model.ID(cur.mid), Count: 50, IsOA: true}
		read := c.Cloud.FetchRecentV2
		if cur.old {
			read = c.Cloud.FetchOldV2
		}
		page, err := read(ctx, req)
		if err != nil {
			return cloudBatch{}, err
		}
		b, err := convertCloudHistoryPage(page, thread, c.SelfID(), cur)
		if err != nil {
			return cloudBatch{}, err
		}
		for _, m := range page.Messages {
			if !m.IsE2EE && docProbePeerOK(m.IDTo, thread, c.SelfID()) {
				p.event(false, thread, c.SelfID(), m.MsgID.String(), m.UIDFrom.String(), m.CliMsgID, m.MsgType, m.RawContent)
			}
		}
		return b, nil
	}
}

func (p *docControlProbe) finish(ctx context.Context, local, remote docProbeIndex) error {
	stat := &p.counters
	for mid, kind := range p.local {
		if !p.visible[mid] {
			continue
		}
		if docSystemType(kind) {
			stat.LocalSystemInHistory++
			continue
		}
		stat.LocalControlsInHistory++
		if p.remote[mid] == kind {
			stat.LocalControlAlsoCloud++
		}
	}
	stat.ControlTargets, stat.ControlTargetClients = len(p.targets), len(p.clientTargets)
	for id := range p.targets {
		_, active := local.rows[id]
		active = active || len(local.aliases[id]) > 0
		if active {
			stat.TargetVisibleLocal++
		}
		if _, exists := remote.rows[id]; exists || len(remote.aliases[id]) > 0 {
			stat.TargetVisibleCloud++
		}
		if p.checkHidden != nil {
			recall, deleted, err := p.checkHidden(ctx, id)
			if err != nil {
				return err
			}
			p.tuples.noteHidden(id, recall, deleted)
			if recall {
				stat.TargetHiddenRecall++
			}
			if deleted {
				stat.TargetHiddenDelete++
			}
			if !recall && !deleted && !active {
				stat.TargetNotStored++
			}
		}
	}
	for key := range p.authorTargets {
		if len(local.keys[key]) > 1 {
			stat.TargetClientAmbiguousLocal++
		} else if len(local.keys[key]) == 1 {
			stat.TargetClientAndAuthorLocal++
		}
	}
	return nil
}

// Residual is a diagnostic slice only. Keep every row in the archive and the
// LocalOnly total, even when metadata agrees with a counterpart.
func (p *docControlProbe) residual(thread model.ID, l docProbeRow, remote docProbeIndex) {
	p.tuples.residuals = append(p.tuples.residuals, l)
	x := &p.counters
	x.Residual++
	switch l.kind {
	case model.MsgTypeText:
		x.ResidualText++
	case model.MsgTypePhoto, inbox.MsgTypeDoodle, inbox.MsgTypePhotoGroup:
		x.ResidualPhoto++
	case model.MsgTypeSticker:
		x.ResidualSticker++
	case model.MsgTypeFile:
		x.ResidualFile++
	default:
		switch {
		case l.media:
			x.ResidualOtherMedia++
		case docSystemType(l.kind):
			x.ResidualSystem++
		default:
			x.ResidualOther++
		}
	}
	if l.cli == "" {
		if l.invalidClient {
			x.ResidualInvalidClient++
		} else {
			x.ResidualNoClient++
		}
	} else if _, ok := remote.clients[l.cli]; !ok {
		x.ResidualNoClientPeer++
	}
	if inbox.IsProvisionalID(l.mid, l.cli, l.global) {
		x.ResidualTemporary++
	}
	switch {
	case l.self:
		x.ResidualSenderOwner++
	case l.sender == "":
		x.ResidualSenderUnknown++
	case "u"+l.sender == thread.String():
		x.ResidualSenderDocs++
	default:
		x.ResidualSenderOther++
	}
	if p.targets[l.mid] || p.targets[l.global] {
		x.ResidualTargetID++
	}
	if p.clientTargets[l.cli] {
		x.ResidualTargetClient++
	}
	if p.authorTargets[l.key()] {
		x.ResidualTargetSenderClient++
	}
}

// Hard caps are a guard against a runaway cursor. A partial scan cannot
// establish absence. A full repeated page likewise invalidates the result.
func scanDocumentIdentity(ctx context.Context, thread, owner model.ID, limit int,
	localPage func(context.Context, model.ID, inbox.Message) ([]inbox.Message, error),
	fetch cloudFetch,
	redact func(context.Context, model.ID, []inbox.Message) error,
	records []deliveryRecord, controls *docControlProbe) (out documentIdentityReport) {
	seed := maphash.MakeSeed()
	locals, remotes := make(map[string]docProbeRow), make(map[string]docProbeRow)
	recalled := make(map[string]bool)
	failed := func() {
		if ctx.Err() != nil {
			out.Interrupted++
		} else {
			out.ReadError++
		}
	}
	add := func(rows map[string]docProbeRow, page []inbox.Message, local bool) bool {
		for _, m := range page {
			if m.ThreadID == thread.String() && m.ID != "" && m.ID != "0" {
				x := m.Details()
				controls.event(local, thread, owner, m.ID, m.UID, m.ClientID, x.Type, x.Payload)
			}
		}
		if err := redact(ctx, thread, page); err != nil {
			failed()
			return false
		}
		repeated := 0
		for _, m := range page {
			if m.ID == "" || m.ID == "0" || m.ThreadID != thread.String() {
				out.InvalidRows++
				return false
			}
			if m.DeletedForMe || m.Recalled {
				out.Redacted++
				continue
			}
			if m.Transient || m.Expired || m.Expires != 0 {
				out.Ephemeral++
				continue
			}
			r := docProbeSummary(seed, owner, m)
			if local && controls.local[m.ID] != "" {
				controls.visible[m.ID] = true
			}
			if r.kind == inbox.MsgTypeDelete || r.kind == inbox.MsgTypeDeleteAll || r.kind == model.MsgTypeUndo {
				out.Controls++
				continue
			}
			if last, seen := rows[m.ID]; seen {
				out.RepeatedRows++
				if last != r {
					out.InconsistentRows++
					return false
				}
				repeated++
				continue
			}
			rows[m.ID] = r
		}
		if len(page) > 0 && repeated == len(page) {
			out.RepeatedPage++
			return false
		}
		return true
	}
	var edge inbox.Message
	for {
		if ctx.Err() != nil {
			failed()
			return
		}
		if out.LocalPages >= 10000 {
			out.PageLimit++
			return
		}
		page, err := localPage(ctx, thread, edge)
		if err != nil {
			failed()
			return
		}
		if len(page) == 0 {
			break
		}
		out.LocalPages++
		end := page[len(page)-1]
		if edge.ID != "" && end.ID == edge.ID && end.At == edge.At {
			out.RepeatedCursor++
			return
		}
		edge = inbox.Message{ID: end.ID, At: end.At}
		if !add(locals, page, true) {
			return
		}
	}
	cur := cloudCursor{}
	seen := map[cloudCursor]bool{}
	for {
		if ctx.Err() != nil {
			failed()
			return
		}
		if seen[cur] {
			out.RepeatedCursor++
			return
		}
		if out.CloudPages >= limit {
			out.PageLimit++
			return
		}
		seen[cur] = true
		b, err := fetch(ctx, thread, cur)
		if err != nil {
			failed()
			return
		}
		out.CloudPages++
		for _, mid := range b.recalls {
			if mid != "" && mid != "0" {
				recalled[mid] = true
			}
		}
		if !add(remotes, b.messages, false) {
			return
		}
		if !b.more {
			break
		}
		if b.next.mid == "" || b.next.mid == "0" {
			out.InvalidRows++
			return
		}
		cur = b.next
	}
	if ctx.Err() != nil {
		failed()
		return
	}
	out.RecallTargets = len(recalled)
	if err := controls.finish(ctx, indexDocProbeRows(locals, nil, &out), indexDocProbeRows(remotes, nil, &out)); err != nil {
		failed()
		return
	}
	local := indexDocProbeRows(locals, recalled, &out)
	remote := indexDocProbeRows(remotes, recalled, &out)
	out.LocalRows, out.CloudRows = len(local.rows), len(remote.rows)
	ledger := make(map[string]map[string]bool)
	for _, rec := range records {
		if normalizeOutboxThread(rec.Thread) != thread || rec.State < deliverySent || rec.State > deliverySeen ||
			!validID(model.ID(rec.ClientID)) || !validID(rec.ServerID) {
			continue
		}
		if ledger[rec.ClientID] == nil {
			ledger[rec.ClientID] = map[string]bool{}
		}
		ledger[rec.ClientID][rec.ServerID.String()] = true
	}
	out.compare(local, remote, ledger, controls, thread)
	out.docControlCounts = controls.counters
	out.docTupleCounts = controls.tuples.counts(thread, owner, local, ledger)
	out.Complete = 1
	return
}

func checkDocumentIdentityReadOnly(t *testing.T, c *zalo.Client, a *archive) {
	t.Helper()
	thread := cloudOfMeThreadID(c)
	if thread == "" || c.SelfID() == "" || c.SelfID() != a.owner {
		t.Fatal("documents scope unavailable")
	}
	if err := a.loadDeletions(); err != nil {
		t.Fatal("cannot verify deletion boundaries")
	}
	var records []deliveryRecord
	if err := a.readSetting(deliveryStateKey, &records); err != nil {
		t.Fatal("cannot verify delivery records")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	controls := archivedDocControlProbe(a, thread)
	// Compare the physical source independently of the desktop's visibility
	// filter so an accidentally suppressed original is still counted.
	r := scanDocumentIdentity(ctx, thread, c.SelfID(), 120, a.rawDocumentProbePage, controls.fetch(c), a.redact, records, controls)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal("cannot summarize documents")
	}
	t.Logf("document_identity_counts=%s", b)
	if r.Complete != 1 {
		t.Error("document pagination incomplete, no absence comparison")
	}
}

func (a *archive) rawDocumentProbePage(ctx context.Context, id model.ID, before inbox.Message) ([]inbox.Message, error) {
	return a.physicalWindow(ctx, id, before, false, inbox.MaxPage)
}

// Synthetic fixtures stay offline. They never open a saved profile or a socket.
func docProbeFixtureMessage(mid, global, client string) inbox.Message {
	return inbox.Message{ID: mid, GlobalID: global, ClientID: client, UID: "101", ThreadID: "u999", Self: true, At: 1234567890000, Text: "example fixture"}
}

func runDocumentIdentityFixture(ctx context.Context, rows []inbox.Message, pages []cloudBatch, limit int, ledger ...deliveryRecord) documentIdentityReport {
	local := func(_ context.Context, _ model.ID, edge inbox.Message) ([]inbox.Message, error) {
		if edge.ID != "" {
			return nil, nil
		}
		return rows, nil
	}
	i := 0
	fetch := func(_ context.Context, _ model.ID, _ cloudCursor) (cloudBatch, error) {
		if i == len(pages) {
			return cloudBatch{}, context.DeadlineExceeded
		}
		b := pages[i]
		i++
		return b, nil
	}
	return scanDocumentIdentity(ctx, "u999", "101", limit, local, fetch,
		func(context.Context, model.ID, []inbox.Message) error { return nil }, ledger, newDocControlProbe())
}

func TestDocumentIdentityProbeBidirectionalAliases(t *testing.T) {
	m := docProbeFixtureMessage
	locals := []inbox.Message{m("11", "", ""), m("12", "", ""), m("13", "23", ""), m("14", "24", ""), m("15", "25", ""), m("16", "", "")}
	first := []inbox.Message{m("11", "", ""), m("22", "12", ""), m("23", "", ""), m("34", "24", "")}
	next := []inbox.Message{first[3], m("45", "25", ""), m("55", "25", ""), m("65", "", "")}
	probe := runDocumentIdentityFixture(t.Context(), locals, []cloudBatch{
		{messages: first, more: true, next: cloudCursor{mid: "2"}},
		{messages: next},
	}, 8)
	if probe.Complete != 1 || probe.MidMid != 1 || probe.MidGlobal != 1 || probe.GlobalMid != 1 || probe.GlobalGlobal != 2 ||
		probe.AmbiguousID != 1 || probe.LegacyLocalOnly != 4 || probe.LocalOnly != 1 || probe.RemoteOnly != 1 || probe.CloudRows != 7 || probe.RepeatedRows != 1 {
		t.Fatal("incorrect two-way alias or page-boundary accounting")
	}
	assertDocumentProbeOnlyCounts(t, probe)
}

func assertDocumentProbeOnlyCounts(t *testing.T, report documentIdentityReport) {
	t.Helper()
	data, err := json.Marshal(report)
	var counters map[string]int
	if err != nil || json.Unmarshal(data, &counters) != nil || len(counters) == 0 {
		t.Fatal("report must contain counters only")
	}
	for _, n := range counters {
		if n < 0 || n > 100 {
			t.Fatal("fixture report contains values outside the count range")
		}
	}
}

func TestDocumentIdentityProbeSevenLocalRows(t *testing.T) {
	m := docProbeFixtureMessage
	local := []inbox.Message{
		m("101", "101", "101"), m("102", "", "102"), m("103", "", "103"),
		m("204", "304", "104"), m("205", "", "105"), m("206", "", "106"), m("207", "", "107"),
	}
	remote := []inbox.Message{
		m("401", "", "101"), m("402", "", "102"), m("403", "", "103"),
		m("404", "504", "104"), m("405", "", "105"), m("406", "", "106"),
	}
	photo := func(v *inbox.Message, preview, payload string) {
		v.Text = preview
		v.Extra = inbox.Extra{Type: model.MsgTypePhoto, Payload: json.RawMessage(payload)}.Encode()
	}
	photo(&local[0], "example photo", `{"params":{"checksum":"fixture-a","fileSize":124}}`)
	photo(&remote[0], "[Hình ảnh]", `{"checksum":"fixture-a","fileSize":124}`)
	photo(&local[1], "[Hình ảnh]", `{"albumId":"fixture","idInGroup":1,"checksum":"fixture-b","size":124}`)
	photo(&remote[1], "[Hình ảnh]", `{"albumId":"fixture","idInGroup":2,"checksum":"fixture-c","size":124}`)
	photo(&local[2], "[Hình ảnh]", `{}`)
	photo(&remote[2], "[Hình ảnh]", `{}`)
	photo(&local[3], "[Hình ảnh]", `{}`)
	remote[0].UID = "0"
	remote[4].UID, remote[4].Self = "999", false
	remote[5].Extra = inbox.Extra{QuoteID: "200"}.Encode()
	remote[5].At += 60000
	local = append(local, remote[0])
	ledger := func(cli, mid string) deliveryRecord {
		return deliveryRecord{Thread: "u999", ClientID: cli, ServerID: model.ID(mid), State: deliverySent}
	}
	r := runDocumentIdentityFixture(t.Context(), local, []cloudBatch{{messages: remote}}, 8,
		ledger("101", "401"), ledger("102", "502"), ledger("103", "403"), ledger("103", "503"))
	if r.Complete != 1 || r.LocalOnly != 7 || r.Temporary != 3 || r.ClientOverlap != 6 || r.SameSender != 5 || r.SenderMismatch != 1 ||
		r.OneToOne != 4 || r.LocalMany != 1 || r.LocalCanonicalSibling != 1 || r.Compared != 5 ||
		r.MediaMatch != 1 || r.MediaConflict != 1 || r.MediaUnknown != 1 || r.MediaMatchDifferentPreview != 1 ||
		r.AlbumConflict != 1 || r.MediaKindMismatch != 1 || r.GlobalConflict != 1 || r.QuoteMismatch != 1 ||
		r.LedgerMatch != 1 || r.LedgerConflict != 1 || r.LedgerAmbiguous != 1 || r.LedgerMissing != 2 ||
		r.WithinMinute != 5 || r.WithinSecond != 4 || r.EqualLabel != 2 {
		t.Fatal("candidate evidence or ambiguity was discarded")
	}
	assertDocumentProbeOnlyCounts(t, r)
}

func TestDocumentIdentityProbeCountsUniqueRowsNotAliasPaths(t *testing.T) {
	m := docProbeFixtureMessage
	left := []inbox.Message{m("12", "22", "32"), m("13", "23", "33"), m("14", "", "34")}
	right := []inbox.Message{m("12", "22", "32"), m("23", "13", "33"), m("24", "", "34")}
	right[2].UID = ""
	r := runDocumentIdentityFixture(t.Context(), left, []cloudBatch{{messages: right}}, 2)
	if r.Complete != 1 || r.AmbiguousID != 0 || r.MidMid != 1 || r.MidGlobal != 1 || r.GlobalMid != 1 || r.GlobalGlobal != 1 ||
		r.UnknownSender != 1 || r.SenderMismatch != 0 || r.Compared != 0 {
		t.Fatal("unverified sender or multiple alias paths treated as separate matches")
	}
}

func TestDocumentIdentityProbeLateRecallAndMixedSenders(t *testing.T) {
	m := docProbeFixtureMessage
	rows := []inbox.Message{m("21", "31", "41"), m("22", "", "42"), m("23", "", "43"), m("24", "", "44"), m("25", "", "45"), m("26", "", "46"), m("27", "", "47")}
	rows[1].Extra = inbox.Extra{Type: inbox.MsgTypeDelete}.Encode()
	rows[2].DeletedForMe = true
	rows[3].Transient = true
	rows[4].UID = ""
	cloud := []inbox.Message{m("51", "", "45"), m("52", "", "46"), m("53", "", "46"), m("54", "", "47")}
	sticker := func(v *inbox.Message) {
		v.Extra = inbox.Extra{Type: model.MsgTypeSticker, Payload: json.RawMessage(`{"id":1,"catId":9}`)}.Encode()
	}
	sticker(&rows[6])
	sticker(&cloud[3])
	cloud[3].At /= 1000
	r := runDocumentIdentityFixture(t.Context(), rows, []cloudBatch{
		{messages: cloud, more: true, next: cloudCursor{mid: "2"}},
		{recalls: []string{"31", "31"}},
	}, 8)
	if r.Complete != 1 || r.LocalOnly != 3 || r.RemoteMany != 1 || r.OneToOne != 1 || r.UnknownSender != 1 ||
		r.Controls != 1 || r.Redacted != 2 || r.RecallTargets != 1 || r.Ephemeral != 1 || r.MediaMatch != 1 || r.DifferentScale != 1 {
		t.Fatal("late recall, missing sender, sticker or ambiguous device key counted incorrectly")
	}
}

func TestDocumentIdentityProbeControlTargets(t *testing.T) {
	const thread model.ID = "u999"
	a, err := openArchive(t.TempDir(), "101")
	if err != nil {
		t.Fatal("fixture unavailable")
	}
	defer a.close()
	m := docProbeFixtureMessage
	a.Put(thread, m("11", "111", "81"))
	a.Put(thread, inbox.Message{ID: "222", At: 50, Recalled: true, DeletedForMe: true})
	a.Put(thread, inbox.Message{ID: "333", At: 51, Recalled: true})
	a.Put(thread, m("12", "", "0"))
	a.Put(thread, m("13", "", ""))
	other := m("14", "", "91")
	other.UID, other.Self = "999", false
	other.Extra = inbox.Extra{Type: model.MsgTypeSticker}.Encode()
	a.Put(thread, other)
	control := m("21", "", "82")
	control.Extra = inbox.Extra{Type: inbox.MsgTypeDelete, Payload: json.RawMessage(`[{"uidFrom":0,"uidTo":"999","globalDelMsgId":"111","clientDelMsgId":"81","type":1}]`)}.Encode()
	a.Put(thread, control)
	if a.Flush() != nil {
		t.Fatal("fixture flush failed")
	}
	calls := 0
	c := newSyncP2Client(t, "101", "999", func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/api/cm/getrecentv2" {
			return nil, errDocScope
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[
		{"msgId":"21","uidFrom":"0","idTo":"999","ts":1,"msgType":"chat.delete","content":[
		 {"globalDelMsgId":"111","clientDelMsgId":81,"uidFrom":"0","uidTo":"999","type":1},
		 {"globalDelMsgId":"222","type":"3"},{"globalDelMsgId":"99999","uidTo":"888","type":1},
		 {"globalDelMsgId":88888,"type":"42"}]},
		{"msgId":"22","uidFrom":"0","idTo":"999","ts":2,"msgType":"chat.delete.everyone","content":{"globalDelMsgId":333}},
		{"msgId":"23","uidFrom":"0","idTo":"999","ts":3,"msgType":"chat.undo","content":{"globalMsgId":"444"}},
		{"msgId":"24","uidFrom":"0","idTo":"999","ts":4,"msgType":"chat.info","content":{"title":"fixture"}}
		],"hasMore":false}}`), nil
	})
	p := archivedDocControlProbe(a, thread)
	r := scanDocumentIdentity(t.Context(), thread, "101", 8, a.rawDocumentProbePage, p.fetch(c), a.redact, nil, p)
	if r.Complete != 1 || calls != 1 || r.LocalDelete != 1 || r.LocalControlsInHistory != 1 || r.LocalControlAlsoCloud != 1 ||
		r.CloudDelete != 1 || r.CloudDeleteEveryone != 1 || r.CloudUndo != 1 || r.CloudSystem != 1 ||
		r.ControlsWrongScope != 1 || r.ControlsInvalidType != 1 || r.ControlTargets != 4 || r.TargetVisibleLocal != 1 ||
		r.TargetHiddenDelete != 1 || r.TargetHiddenRecall != 1 || r.TargetNotStored != 1 || r.TargetClientAndAuthorLocal != 1 {
		t.Fatal("control envelopes and target history rows not distinguished")
	}
	if r.Residual != 4 || r.ResidualText != 3 || r.ResidualSticker != 1 || r.ResidualNoClient != 1 ||
		r.ResidualInvalidClient != 1 || r.ResidualTargetID != 1 || r.ResidualTargetClient != 1 || r.ResidualTargetSenderClient != 1 ||
		r.ResidualSenderOwner != 3 || r.ResidualSenderDocs != 1 {
		t.Fatal("residual source or target evidence lost")
	}
	if r.DeleteHiddenPrivate != 1 || r.DeleteHiddenRecall != 0 || r.UndoHiddenPrivate != 0 ||
		r.ResidualDeleteSharedExact != 1 || r.ResidualDeleteExactAlias != 1 || r.ResidualDeleteStrict != 1 {
		t.Fatal("private tombstone, shared control and cloud alias do not agree")
	}
	assertDocumentProbeOnlyCounts(t, r)
}

func TestDocumentIdentityProbeNeverClaimsAbsenceWhenIncomplete(t *testing.T) {
	m := docProbeFixtureMessage
	local := []inbox.Message{m("11", "", "")}
	first := cloudBatch{messages: []inbox.Message{m("22", "", "99")}, more: true, next: cloudCursor{mid: "2"}}
	other := cloudBatch{messages: []inbox.Message{m("23", "", "")}, more: true, next: first.next}
	changed := cloudBatch{messages: []inbox.Message{m("22", "", "100")}}
	outside := cloudBatch{messages: []inbox.Message{m("19", "", "")}}
	outside.messages[0].ThreadID = "u888"
	tests := []struct {
		name     string
		pages    []cloudBatch
		limit    int
		expected func(documentIdentityReport) bool
	}{
		{"initial failure", nil, 8, func(r documentIdentityReport) bool { return r.ReadError == 1 }},
		{"older failure", []cloudBatch{first}, 8, func(r documentIdentityReport) bool { return r.ReadError == 1 }},
		{"repeated cursor", []cloudBatch{first, other}, 8, func(r documentIdentityReport) bool { return r.RepeatedCursor == 1 }},
		{"repeated page", []cloudBatch{first, first}, 8, func(r documentIdentityReport) bool { return r.RepeatedPage == 1 }},
		{"conflicting repeat", []cloudBatch{first, changed}, 8, func(r documentIdentityReport) bool { return r.InconsistentRows == 1 }},
		{"page limit", []cloudBatch{first}, 1, func(r documentIdentityReport) bool { return r.PageLimit == 1 }},
		{"other thread", []cloudBatch{outside}, 8, func(r documentIdentityReport) bool { return r.InvalidRows == 1 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := runDocumentIdentityFixture(t.Context(), local, tc.pages, tc.limit)
			if r.Complete != 0 || r.LocalOnly != 0 || r.RemoteOnly != 0 || !tc.expected(r) {
				t.Fatal("incomplete pages produced a conclusive comparison")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := runDocumentIdentityFixture(ctx, local, nil, 8)
	if r.Complete != 0 || r.Interrupted != 1 || r.LocalOnly != 0 {
		t.Fatal("cancellation must suppress comparison")
	}
}
