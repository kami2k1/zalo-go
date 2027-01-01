package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// PC shared-worker @374968 and @375921. Pending messages take the next
// positive global ID, or the first pending client ID at the end of a
// partition. Indexes refer to wire order, not time or arrival order.
type sync2PendingIDs struct {
	start, end int
	base       string
}

func sync2PositiveID(s string) bool {
	return s != "" && s != "0" && s[0] != '-'
}

func (r *sync2PendingIDs) id(messages []syncwire.Sync2Message, i int) string {
	if i >= r.end {
		r.start, r.end, r.base = i, i, ""
		for r.end < len(messages) {
			m := messages[r.end]
			if id := strings.TrimSpace(m.GlobalID); sync2PositiveID(id) {
				r.base = id
				break
			}
			if r.base == "" && m.ClientID != 0 {
				r.base = strconv.FormatUint(m.ClientID, 10)
			}
			r.end++
		}
	}
	if r.base == "" {
		return ""
	}
	return fmt.Sprintf("%s_%03d", r.base, i-r.start)
}

// A different page break can change both the anchor and the index. Keep
// a source tag for each sufficiently identified provisional row. The
// archive's global_mid BLOB already has a per-thread partial index and
// survives when a recall removes the body. Real global IDs and mids are
// always 16 bytes. A 17-byte local tag can never match a cloud ID, a
// receipt or the archive's recall-by-global-ID triggers.
const sync2ReplayPrefix byte = 2

func isSync2ReplayTag(tag []byte) bool {
	return len(tag) == 17 && tag[0] == sync2ReplayPrefix
}

func (a *archive) sync2ReplayTag(m inbox.Message) []byte {
	return a.sync2DeletedTag(m)
}

// The visible body is part of the evidence: a phone can reuse a client ID
// within one millisecond. An indexed placeholder alone never establishes
// message identity. Lengths make each field unambiguous even with NULs.
func (a *archive) sync2DeletedTag(m inbox.Message) []byte {
	if m.At <= 0 || m.UID == "" || m.UID == "-1" || m.UID == "0" && !m.Self {
		return nil
	}
	if m.ClientID == "0" || strings.HasPrefix(m.ClientID, "-") {
		m.ClientID = ""
	}
	if m.ClientID == "" && strings.TrimSpace(m.Text) == "" && m.Extra == "" {
		return nil
	}
	var buf strings.Builder
	buf.WriteString(strconv.FormatInt(m.At, 10))
	for _, field := range [...]string{m.UID, m.ClientID, m.Text, m.Extra, m.Thumb, m.Quote} {
		buf.WriteByte(':')
		buf.WriteString(strconv.Itoa(len(field)))
		buf.WriteByte(':')
		buf.WriteString(field)
	}
	tag := make([]byte, 17)
	tag[0] = sync2ReplayPrefix
	copy(tag[1:], a.tag(buf.String()))
	return tag
}

type sync2RowKey struct {
	thread [12]byte
	key    string
}
type sync2StoredID struct {
	id, alias, key string
	at             int64
	hidden, tagged bool
	msg            *inbox.Message
}
type sync2Placement struct {
	id    string
	alias []byte
}

func (a *archive) planSync2IDs(ctx context.Context, tx *sql.Tx, entries []TransferMessageEntry) (map[int]sync2Placement, error) {
	// A source tag always includes the timestamp. Candidates without an
	// indexed row at that time cannot promote or suppress it. My Documents
	// also permits a temporary client ID in a numeric slot, which can
	// collide with a later, unrelated global ID at a different time.
	var pending []int
	threads := make(map[string]*sync2CandidateThread)
	threadOf := func(e *TransferMessageEntry) [12]byte {
		return threads[e.ThreadID.String()].tag
	}
	eligible := func(e *TransferMessageEntry) bool {
		m := &e.Message
		return (e.v2Canonical || e.v2PreviousID != "") && !e.IsE2EE && e.TTL == 0 && !m.Transient && m.Expires == 0 && !e.ThreadID.IsEmpty() && len(e.ThreadID) <= 128 && m.ID != "" && len(m.ID) <= 128 && len(m.Text) <= inbox.MaxBody
	}
	for i := range entries {
		e := &entries[i]
		if !eligible(e) {
			continue
		}
		id := e.ThreadID.String()
		c := threads[id]
		if c == nil {
			c = &sync2CandidateThread{tag: [12]byte(a.tag(id)), cloud: a.isCloudThread(e.ThreadID)}
			threads[id] = c
		}
		if e.v2PreviousID == "" {
			c.canonical = true
			continue
		}
		pending = append(pending, i)
		c.addTime(e.Message.At)
		if c.cloud && e.Message.Self && e.Message.ClientID != "" {
			if c.clients == nil {
				c.clients = make(map[string]bool)
			}
			c.clients[e.Message.ClientID] = true
		}
	}
	if len(threads) == 0 {
		return nil, nil
	}
	if err := sync2CandidateThreads(ctx, tx, threads); err != nil {
		return nil, err
	}
	var canonical []int
	for i := range entries {
		e := &entries[i]
		if !e.v2Canonical || !eligible(e) {
			continue
		}
		c := threads[e.ThreadID.String()]
		m := &e.Message
		if !c.dense && !c.times[m.At] && !c.clients[m.ID] && (len(c.occupied) == 0 || !c.occupied[string(a.tag(m.ID))]) {
			continue
		}
		if b, ok := a.deletion(e.ThreadID); ok && b.Covers(m.At, m.ID) {
			continue
		}
		canonical = append(canonical, i)
	}
	if len(pending)+len(canonical) == 0 {
		return nil, nil
	}

	keys := make(map[sync2RowKey]bool)
	cloudSlots := make(map[sync2RowKey]bool)
	aliases := make(map[sync2RowKey]bool)
	times := make(map[sync2TimeKey]bool)
	reserved := make(map[sync2RowKey]bool)
	plan := make(map[int]sync2Placement, len(pending))
	key := func(t [12]byte, id string) sync2RowKey { return sync2RowKey{t, string(a.tag(id))} }
	// Canonical IDs must remain distinct even if the phone reused every
	// other field. This map is used only to identify a provisional copy.
	official := make(map[sync2RowKey]string)
	undo := make(map[int]sync2RowKey)
	tags := make(map[int]sync2RowKey)
	addTag := func(i int, t [12]byte, m inbox.Message) []byte {
		tag := a.sync2ReplayTag(m)
		if x := a.sync2UndoTag(m); x != nil {
			weak := sync2RowKey{t, string(x)}
			undo[i] = weak
			aliases[weak] = true
			if m.Recalled {
				tag = x
			}
		}
		if tag != nil {
			source := sync2RowKey{t, string(tag)}
			tags[i] = source
			aliases[source] = true
		}
		return tag
	}
	for _, i := range pending {
		e := &entries[i]
		t := threadOf(e)
		m := e.Message
		keys[key(t, m.ID)] = true
		if e.v2PreviousID != "0" {
			keys[key(t, e.v2PreviousID)] = true
		}
		if m.ClientID != "" && m.Self && a.isCloudThread(e.ThreadID) {
			keys[key(t, m.ClientID)] = true
		}
		tag := addTag(i, t, m)
		if tag != nil {
			times[sync2TimeKey{t, m.At}] = true
		}
		plan[i] = sync2Placement{m.ID, tag}
	}
	// Suppression markers never discard a distinct real global ID.
	// Query only provisional aliases, before adding canonical candidates.
	suppressed, err := readSync2Suppressed(ctx, tx, aliases)
	if err != nil {
		return nil, err
	}
	for _, i := range canonical {
		e := &entries[i]
		t := threadOf(e)
		m := e.Message
		addTag(i, t, m)
		if a.isCloudThread(e.ThreadID) {
			k := key(t, m.ID)
			reserved[k] = true
			cloudSlots[k] = true
		}
		if m.Recalled {
			times[sync2TimeKey{t, m.At}] = true
		}
	}

	ranges := make(map[sync2RowKey]sync2IndexRange)
	stored := make(map[sync2RowKey]sync2StoredID)
	match := make(map[sync2RowKey]sync2StoredID)
	unique := make(map[sync2RowKey]sync2StoredID)
	remember := func(k sync2RowKey, r sync2StoredID) {
		r.key = k.key
		stored[k] = r
		if r.alias != "" {
			source := sync2RowKey{k.thread, r.alias}
			if prev, ok := match[source]; ok && (prev.hidden || prev.id != r.id) {
				match[source] = sync2StoredID{hidden: true}
			} else {
				match[source] = r
			}
		}
		if r.msg != nil {
			if weak := a.sync2UndoTag(*r.msg); weak != nil {
				k := sync2RowKey{k.thread, string(weak)}
				if prev, ok := unique[k]; ok && prev.id != r.id {
					unique[k] = sync2StoredID{}
				} else {
					unique[k] = r
				}
			}
		}
	}
	visit := func(t, k, alias []byte, hidden bool, ts int64, body []byte) error {
		if len(t) != 12 || len(k) != 16 {
			return fmt.Errorf("unexpected phone archive key length")
		}
		pos := sync2RowKey{[12]byte(t), string(k)}
		if _, ok := stored[pos]; ok {
			return nil
		}
		r := sync2StoredID{at: ts, hidden: hidden, tagged: isSync2ReplayTag(alias)}
		if r.tagged {
			r.alias = string(alias)
		}
		if !hidden {
			raw, err := a.aead.Open(nil, nil, body, append(t[:len(t):len(t)], k...))
			if err != nil {
				return err
			}
			var m inbox.Message
			err = json.Unmarshal(raw, &m)
			clear(raw)
			if err != nil {
				return err
			}
			r.id = m.ID
			if r.tagged || m.HasProvisionalID() || strings.HasPrefix(m.ID, "-") {
				r.msg = &m
				if !r.tagged {
					r.alias = string(a.sync2ReplayTag(m))
				}
			} else if tag := a.sync2ReplayTag(m); tag != nil {
				source := sync2RowKey{pos.thread, string(tag)}
				if aliases[source] {
					official[source] = m.ID
				}
			}
		}
		remember(pos, r)
		return nil
	}
	if err := readSync2Keys(ctx, tx, keys, aliases, cloudSlots, visit); err != nil {
		return nil, err
	}
	if err := readSync2Times(ctx, tx, times, visit); err != nil {
		return nil, err
	}
	isSuppressed := func(i int) bool {
		// A deletion of one genuine server key is not evidence against
		// another server key, even if their phone metadata matches.
		if entries[i].v2PreviousID != "" && (suppressed[tags[i]] || suppressed[undo[i]]) {
			return true
		}
		if r, ok := match[tags[i]]; ok && r.hidden {
			return true
		}
		if weak, ok := undo[i]; ok && match[weak].hidden {
			return true
		}
		return false
	}
	for _, i := range canonical {
		e := &entries[i]
		t := threadOf(e)
		m := e.Message
		source := tags[i]
		if isSuppressed(i) {
			plan[i] = sync2Placement{}
			continue
		}
		target := key(t, m.ID)
		// A prior self-note can temporarily occupy another real message's
		// numeric global ID. Move only a confirmed local alias, including
		// an old tombstone. Do not displace genuine server rows.
		if slot := stored[target]; slot.tagged && slot.alias != source.key {
			fresh, err := a.nextSync2Key(ctx, tx, stored, ranges, visit, t, m.ID+"_-1")
			if err != nil {
				return nil, err
			}
			moved, err := a.moveSync2Row(ctx, tx, t, slot, fresh, []byte(slot.alias))
			if err != nil {
				return nil, err
			}
			if !moved {
				return nil, fmt.Errorf("unable to reserve global phone key")
			}
			delete(stored, target)
			delete(match, sync2RowKey{t, slot.alias})
			if !slot.hidden {
				slot.id = fresh
			}
			remember(key(t, fresh), slot)
		}
		if source.key == "" {
			continue
		}
		r := match[source]
		if m.Recalled && r.id == "" {
			r = unique[undo[i]]
		}
		if r.tagged && !r.hidden && r.msg != nil {
			// Upgrade in place. A failed transaction also undoes the key
			// move. Existing server rows always win over a fallback.
			moved, err := a.moveSync2Row(ctx, tx, t, r, m.ID, nil)
			if err != nil {
				return nil, err
			}
			if moved {
				delete(stored, sync2RowKey{t, r.key})
				delete(match, sync2RowKey{t, r.alias})
				stored[target] = sync2StoredID{id: m.ID, at: m.At, key: target.key}
			}
		}
		official[source] = m.ID
	}
	for _, i := range pending {
		e := &entries[i]
		m := e.Message
		t := threadOf(e)
		p := plan[i]
		source := tags[i]
		if isSuppressed(i) {
			plan[i] = sync2Placement{}
			continue
		}
		if id := official[source]; id != "" {
			plan[i] = sync2Placement{id: id}
			continue
		}
		found, ok := match[source]
		if !ok && m.Recalled {
			found, ok = unique[undo[i]]
			ok = ok && found.id != ""
		}
		if ok {
			p.id = found.id
			plan[i] = p
			continue
		}
		previous := stored[key(t, e.v2PreviousID)]
		target := stored[key(t, m.ID)]
		if previous.hidden && previous.alias == "" && (previous.at <= 0 || previous.at == m.At) || target.hidden && target.alias == "" && (target.at <= 0 || target.at == m.At) {
			plan[i] = sync2Placement{}
			continue
		}
		if old := target.msg; old != nil && old.At == m.At && old.UID == m.UID && old.ClientID == m.ClientID && old.Text == m.Text && old.Extra == m.Extra && old.Thumb == m.Thumb && old.Quote == m.Quote {
			continue
		}
		if m.Self && m.ClientID != "" && a.isCloudThread(e.ThreadID) {
			cli := key(t, m.ClientID)
			slot := stored[cli]
			if slot.hidden && slot.alias == "" && (slot.at <= 0 || slot.at == m.At) {
				plan[i] = sync2Placement{}
				continue
			}
			if slot.id == "" && !slot.hidden && !reserved[cli] {
				p.id = m.ClientID
			}
		}
		if p.id == m.ID && (target.id != "" || target.hidden) {
			id, err := a.nextSync2Key(ctx, tx, stored, ranges, visit, t, m.ID)
			if err != nil {
				return nil, err
			}
			p.id = id
		}
		r := sync2StoredID{id: p.id, alias: string(p.alias), at: m.At, msg: &e.Message, hidden: m.Recalled}
		remember(key(t, p.id), r)
		plan[i] = p
	}
	return plan, nil
}

// A client-ID tail may occur in many separate frames. Reserve at most
// one small indexed range at a time. The next collision with the same
// anchor resumes that range rather than rescanning from zero.
type sync2IndexRange struct{ next, end int }

type sync2Visitor func([]byte, []byte, []byte, bool, int64, []byte) error

func (a *archive) nextSync2Key(ctx context.Context, tx *sql.Tx, stored map[sync2RowKey]sync2StoredID, ranges map[sync2RowKey]sync2IndexRange, visit sync2Visitor, t [12]byte, id string) (string, error) {
	base, s, _ := strings.Cut(id, "_")
	idx, err := strconv.Atoi(s)
	if err != nil {
		return "", err
	}
	anchor := sync2RowKey{t, base}
	r := ranges[anchor]
	r.next = max(r.next, idx+1)
	for {
		if r.next >= r.end {
			r.end = r.next + 32
			check := make(map[sync2RowKey]bool)
			for i := r.next; i < r.end; i++ {
				q := sync2RowKey{t, string(a.tag(fmt.Sprintf("%s_%03d", base, i)))}
				if _, used := stored[q]; !used {
					check[q] = true
				}
			}
			if err := readSync2Keys(ctx, tx, check, nil, nil, visit); err != nil {
				return "", err
			}
		}
		candidate := fmt.Sprintf("%s_%03d", base, r.next)
		r.next++
		if _, used := stored[sync2RowKey{t, string(a.tag(candidate))}]; !used {
			ranges[anchor] = r
			return candidate, nil
		}
	}
}

func readSync2Keys(ctx context.Context, tx *sql.Tx, keys, aliases, cloudSlots map[sync2RowKey]bool, visit sync2Visitor) error {
	const batch = 256
	args := make([]any, 0, 2*min(batch, max(len(keys), len(aliases), len(cloudSlots))))
	query := func(column string, taggedOnly bool) error {
		if len(args) == 0 {
			return nil
		}
		q := "WITH wanted(thread,k) AS (VALUES " + strings.TrimSuffix(strings.Repeat("(?,?),", len(args)/2), ",") + ") SELECT h.thread,h.mid,h.global_mid,h.hidden,h.ts,h.body FROM wanted w CROSS JOIN history h WHERE h.thread=w.thread AND h." + column + "=w.k"
		if taggedOnly {
			// Only an indexed local placeholder can occupy a future official
			// cloud key. Exclude ordinary bodies before crossing into Go.
			q += " AND length(h.global_mid)=17 AND substr(h.global_mid,1,1)=X'02'"
		}
		err := visitSync2Rows(ctx, tx, q, args, visit)
		clear(args)
		args = args[:0]
		return err
	}
	for _, lookup := range []struct {
		column     string
		keys       map[sync2RowKey]bool
		taggedOnly bool
	}{{"mid", keys, false}, {"global_mid", aliases, false}, {"mid", cloudSlots, true}} {
		for k := range lookup.keys {
			args = append(args, k.thread[:], []byte(k.key))
			if len(args) == cap(args) {
				if err := query(lookup.column, lookup.taggedOnly); err != nil {
					return err
				}
			}
		}
		if err := query(lookup.column, lookup.taggedOnly); err != nil {
			return err
		}
	}
	return nil
}

func visitSync2Rows(ctx context.Context, tx *sql.Tx, q string, args []any, visit sync2Visitor) error {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var thread, mid, alias, body []byte
		var ts int64
		var hidden int
		if err := rows.Scan(&thread, &mid, &alias, &hidden, &ts, &body); err != nil {
			return err
		}
		if err := visit(thread, mid, alias, hidden != 0, ts, body); err != nil {
			return err
		}
	}
	return rows.Err()
}

// A recall envelope may arrive before the row it removes. It has no
// original body, so its fallback identity requires three independent IDs:
// the sender, a positive client ID and the message timestamp.
func (a *archive) sync2UndoTag(m inbox.Message) []byte {
	if m.ClientID == "" || m.ClientID == "0" || strings.HasPrefix(m.ClientID, "-") {
		return nil
	}
	return a.sync2DeletedTag(inbox.Message{UID: m.UID, At: m.At, ClientID: m.ClientID, Self: m.Self})
}

// A server recall may arrive before both the canonical and pending bodies.
// Keep the canonical tombstone unaliased for one-hop cloud propagation.
// If a body exists, suppressBeforeRecall has already recorded a stronger
// fingerprint and no sender/client/time fallback should shadow other text.
func (a *archive) suppressSync2Undo(ctx context.Context, tx *sql.Tx, thread, mid []byte, m inbox.Message) error {
	tag := a.sync2UndoTag(m)
	if tag == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO history_suppressed(thread,tag) SELECT ?,? WHERE NOT EXISTS (SELECT 1 FROM history WHERE thread=? AND mid=?)", thread, tag, thread, mid)
	return err
}

// Use the partial history(thread,global_mid) index to fetch only local
// provisional markers. A bounded sample is sufficient: on overflow, use
// the full matching path for every thread in this query. An optimization
// must never decide that an unexamined marker is absent.
const sync2CandidateLimit = 2048

type sync2CandidateThread struct {
	tag                     [12]byte
	cloud, canonical, dense bool
	times                   map[int64]bool
	clients, occupied       map[string]bool
}

func (c *sync2CandidateThread) addTime(at int64) {
	if c.times == nil {
		c.times = make(map[int64]bool)
	}
	c.times[at] = true
}

func sync2CandidateThreads(ctx context.Context, tx *sql.Tx, threads map[string]*sync2CandidateThread) error {
	const batch = 128
	const maxMarkers = sync2CandidateLimit
	args := make([]any, 0, min(batch, len(threads)))
	byTag := make(map[[12]byte]*sync2CandidateThread, min(batch, len(threads)))
	check := func() error {
		if len(args) == 0 {
			return nil
		}
		q := "WITH wanted(t) AS (VALUES " + strings.TrimSuffix(strings.Repeat("(?),", len(args)), ",") + ") SELECT h.thread,h.ts,h.mid FROM wanted w CROSS JOIN history h INDEXED BY hist_global WHERE h.thread=w.t AND h.global_mid>=X'02' AND h.global_mid<X'03' AND length(h.global_mid)=17 LIMIT " + strconv.Itoa(maxMarkers+1)
		rows, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		clear(args)
		args = args[:0]
		count := 0
		for rows.Next() {
			count++
			if count > maxMarkers {
				for _, c := range byTag {
					c.dense = true
				}
				break
			}
			var t, mid sql.RawBytes
			var at int64
			if err := rows.Scan(&t, &at, &mid); err != nil {
				return err
			}
			if len(t) != 12 || len(mid) != 16 {
				return fmt.Errorf("unexpected indexed phone key length")
			}
			c := byTag[[12]byte(t)]
			if c == nil {
				return fmt.Errorf("unrequested phone thread")
			}
			c.addTime(at)
			if c.cloud {
				if c.occupied == nil {
					c.occupied = make(map[string]bool)
				}
				c.occupied[string(mid)] = true
			}
		}
		clear(byTag)
		return rows.Err()
	}
	for _, c := range threads {
		if !c.canonical {
			continue
		}
		args = append(args, c.tag[:])
		byTag[c.tag] = c
		if len(args) == batch {
			if err := check(); err != nil {
				return err
			}
		}
	}
	return check()
}

// Only pending messages need a lookup by time. Same-time rows remain
// independent unless their sender, client ID and body also match.
type sync2TimeKey struct {
	t  [12]byte
	at int64
}

func readSync2Times(ctx context.Context, tx *sql.Tx, times map[sync2TimeKey]bool, visit sync2Visitor) error {
	const batch = 128
	args := make([]any, 0, 2*min(batch, len(times)))
	check := func() error {
		if len(args) == 0 {
			return nil
		}
		q := "WITH wanted(t,at) AS (VALUES " + strings.TrimSuffix(strings.Repeat("(?,?),", len(args)/2), ",") + ") SELECT h.thread,h.mid,h.global_mid,h.hidden,h.ts,h.body FROM wanted w CROSS JOIN history h WHERE h.thread=w.t AND h.ts=w.at AND h.hidden=0"
		err := visitSync2Rows(ctx, tx, q, args, visit)
		clear(args)
		args = args[:0]
		return err
	}
	for k := range times {
		args = append(args, k.t[:], k.at)
		if len(args) == cap(args) {
			if err := check(); err != nil {
				return err
			}
		}
	}
	return check()
}

func readSync2Suppressed(ctx context.Context, tx *sql.Tx, aliases map[sync2RowKey]bool) (map[sync2RowKey]bool, error) {
	const batch = 128
	args := make([]any, 0, 2*min(batch, len(aliases)))
	out := make(map[sync2RowKey]bool)
	check := func() error {
		if len(args) == 0 {
			return nil
		}
		q := "WITH wanted(t,k) AS (VALUES " + strings.TrimSuffix(strings.Repeat("(?,?),", len(args)/2), ",") + ") SELECT h.thread,h.tag FROM wanted w CROSS JOIN history_suppressed h WHERE h.thread=w.t AND h.tag=w.k"
		rows, err := tx.QueryContext(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		clear(args)
		args = args[:0]
		for rows.Next() {
			var t, tag []byte
			if err := rows.Scan(&t, &tag); err != nil {
				return err
			}
			if len(t) != 12 {
				return fmt.Errorf("unexpected suppressed phone thread length")
			}
			out[sync2RowKey{[12]byte(t), string(tag)}] = true
		}
		return rows.Err()
	}
	for k := range aliases {
		args = append(args, k.thread[:], []byte(k.key))
		if len(args) == cap(args) {
			if err := check(); err != nil {
				return nil, err
			}
		}
	}
	return out, check()
}

// Relocate a confirmed provisional row in place, preserving its sequence,
// thread kind, receipt status and deletion state. The destination must be
// free. A collision never overwrites an unrelated message.
func (a *archive) moveSync2Row(ctx context.Context, tx *sql.Tx, t [12]byte, old sync2StoredID, to string, alias []byte) (bool, error) {
	key := a.tag(to)
	var body []byte
	if !old.hidden {
		if old.msg == nil {
			return false, fmt.Errorf("missing provisional phone body")
		}
		m := *old.msg
		m.ID, m.GlobalID = to, to
		raw, err := json.Marshal(m)
		if err != nil {
			return false, err
		}
		body = a.aead.Seal(nil, nil, raw, append(t[:], key...))
		clear(raw)
	}
	res, err := tx.ExecContext(ctx, "UPDATE OR IGNORE history SET mid=?,body=?,global_mid=? WHERE thread=? AND mid=? AND global_mid=?", key, body, alias, t[:], []byte(old.key), []byte(old.alias))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
