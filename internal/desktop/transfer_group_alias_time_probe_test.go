package desktop

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// All outcomes are counts, never a repair plan. A MID can be local to one
// conversation, and old V2 records often have just one physical ID column
// (ID == GlobalID, or ID fell back to the client ID).
type aliasTimeCounts struct {
	legacyKeys, localKeys, legacyRows, localRows, legacyGlobals, localGlobals int
	matchedKeys, severalGroups, matchedRows, severalRows, sharedLocalRows     int
	exact, legacySeconds, localSeconds, shifted, mixedTimes                   int
	channels                                                                  [4]int // legacy MID/global crossed with local MID/global
	otherRows, twoColumns                                                     int
}

const (
	aliasTimeExact = 1 << iota
	aliasTimeLegacySeconds
	aliasTimeLocalSeconds
	aliasTimeShifted
)

func aliasTimeRelation(old, local int64) uint8 {
	// Only plausible Unix seconds vs milliseconds are comparable this
	// way. Tiny sequence values and two millisecond clocks a second apart
	// must not be presented as a change in timestamp units.
	switch {
	case old == local:
		return aliasTimeExact
	case old >= 1_000_000_000 && old < 10_000_000_000 && local/1000 == old:
		return aliasTimeLegacySeconds
	case local >= 1_000_000_000 && local < 10_000_000_000 && old/1000 == local:
		return aliasTimeLocalSeconds
	default:
		return aliasTimeShifted
	}
}

type aliasTimeRow struct {
	at, lastSeq    int64
	source         *aliasProbeSource
	next           [2]int32
	columns, times uint8
	multiple       bool
}

// No open legacy cursor is needed when reading the local groups. A positive
// link is a MID; a negative link is an explicit, distinct global_mid. Both
// point to a 1-based row in the same bounded batch.
type aliasTimePage struct {
	rows  []aliasTimeRow
	heads map[[16]byte]int32
}

func (p *aliasTimePage) add(s *aliasProbeSource, at int64, mid, global sql.RawBytes) {
	r := aliasTimeRow{source: s, at: at}
	link := int32(len(p.rows) + 1)
	m := [16]byte(mid)
	r.next[0], p.heads[m] = p.heads[m], link
	if len(global) != 0 && [16]byte(global) != m {
		g := [16]byte(global)
		r.next[1], p.heads[g] = p.heads[g], -link
	}
	p.rows = append(p.rows, r)
}

func (p *aliasTimePage) match(id [16]byte, column uint8, peer int, seq, at int64) int {
	distinct := 0
	for link := p.heads[id]; link != 0; {
		var oldColumn uint8
		if link < 0 {
			link = -link
			oldColumn = 1
		}
		r := &p.rows[link-1]
		link = r.next[oldColumn]
		if r.columns == 0 || r.lastSeq != seq {
			r.multiple = r.columns != 0
			r.lastSeq = seq
			distinct++
		}
		r.columns |= 1 << (2*oldColumn + column)
		r.times |= aliasTimeRelation(r.at, at)
		s := r.source
		if s.peer != 0 && s.peer != peer {
			s.conflict = true
		}
		s.peer = peer
	}
	return distinct
}

func (p *aliasTimePage) summarize(out *aliasTimeCounts) {
	out.legacyRows += len(p.rows)
	for _, r := range p.rows {
		if r.columns == 0 {
			continue
		}
		out.matchedRows++
		if r.multiple {
			out.severalRows++
		}
		// Two distinct columns on *both* sides must agree on a single
		// local row. A split hit across several rows is not corroboration.
		if !r.multiple && (r.columns == 0b1001 || r.columns == 0b0110) {
			out.twoColumns++
		} else {
			out.otherRows++
		}
		for k := range out.channels {
			if r.columns&(1<<k) != 0 {
				out.channels[k]++
			}
		}
		switch r.times {
		case aliasTimeExact:
			out.exact++
		case aliasTimeLegacySeconds:
			out.legacySeconds++
		case aliasTimeLocalSeconds:
			out.localSeconds++
		case aliasTimeShifted:
			out.shifted++
		default:
			out.mixedTimes++
		}
	}
}

// The source page and local scan never hold two result sets open. Repeated
// local rows across source pages are counted by SQLite row number in memory
// only, so two aliases of the same row cannot inflate the overlap.
func (p *aliasTimePage) scanLocal(ctx context.Context, stmt *sql.Stmt, local [][12]byte, first bool, seen map[int64]bool, out *aliasTimeCounts) error {
	for i, key := range local {
		rs, err := stmt.QueryContext(ctx, key[:])
		if err != nil {
			return err
		}
		var at, seq int64
		var mid, global sql.RawBytes
		for rs.Next() {
			if err := rs.Scan(&seq, &at, &mid, &global); err != nil {
				rs.Close()
				return err
			}
			if len(mid) != 16 || (len(global) != 0 && len(global) != 16) {
				rs.Close()
				return errors.New("invalid local message index")
			}
			if first {
				out.localRows++
			}
			n := p.match([16]byte(mid), 0, i+1, seq, at)
			if len(global) != 0 && [16]byte(global) != [16]byte(mid) {
				if first {
					out.localGlobals++
				}
				n += p.match([16]byte(global), 1, i+1, seq, at)
			}
			if n != 0 {
				shared, prior := seen[seq]
				if !shared && (prior || n > 1) {
					shared = true
					out.sharedLocalRows++
				}
				seen[seq] = shared
			}
		}
		if err := rs.Err(); err != nil {
			rs.Close()
			return err
		}
		if err := rs.Close(); err != nil {
			return err
		}
	}
	return nil
}

func probeGroupAliasTimes(ctx context.Context, a *archive, size int) (aliasTimeCounts, error) {
	var zero, out aliasTimeCounts
	if size < 1 || size > 131072 {
		return zero, errors.New("invalid alias time probe batch size")
	}
	tx, err := a.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	var guard int
	if tx.QueryRowContext(ctx, "PRAGMA query_only").Scan(&guard) != nil || guard != 1 {
		return zero, errors.New("read-only history required")
	}
	legacy, local, err := aliasProbeThreads(ctx, tx, a)
	if err != nil {
		return zero, err
	}
	out.legacyKeys, out.localKeys = len(legacy), len(local)
	// Keyset pages use the unique (thread,mid) index, never OFFSET or body.
	src, err := tx.PrepareContext(ctx, `SELECT ts,mid,global_mid FROM history
		WHERE thread=? AND mid>? AND hidden=0 AND ts>0 AND kind IN (0,1,4) ORDER BY mid LIMIT ?`)
	if err != nil {
		return zero, err
	}
	defer src.Close()
	dst, err := tx.PrepareContext(ctx, `SELECT seq,ts,mid,global_mid FROM history INDEXED BY hist_page
		WHERE thread=? AND hidden=0 AND ts>0 AND kind IN (0,1,4)`)
	if err != nil {
		return zero, err
	}
	defer dst.Close()
	var p aliasTimePage
	p.heads = make(map[[16]byte]int32, size)
	p.rows = make([]aliasTimeRow, 0, size)
	seen := make(map[int64]bool)
	flush := func() error {
		if err := p.scanLocal(ctx, dst, local, out.legacyRows == 0, seen, &out); err != nil {
			return err
		}
		p.summarize(&out)
		p.rows = p.rows[:0]
		clear(p.heads)
		return nil
	}
	for i := range legacy {
		s := &legacy[i]
		// Every valid 16-byte BLOB sorts strictly after the one-byte zero.
		var last [16]byte
		bound := last[:1]
		for {
			room := size - len(p.rows)
			rs, err := src.QueryContext(ctx, s.thread[:], bound, room)
			if err != nil {
				return zero, err
			}
			var at int64
			var mid, global sql.RawBytes
			for rs.Next() {
				if err := rs.Scan(&at, &mid, &global); err != nil {
					rs.Close()
					return zero, err
				}
				if len(mid) != 16 || len(global) != 0 && len(global) != 16 {
					rs.Close()
					return zero, errors.New("invalid legacy message index")
				}
				p.add(s, at, mid, global)
				if len(global) != 0 && [16]byte(global) != [16]byte(mid) {
					out.legacyGlobals++
				}
				copy(last[:], mid)
			}
			if err := rs.Err(); err != nil {
				rs.Close()
				return zero, err
			}
			if err := rs.Close(); err != nil {
				return zero, err
			}
			if len(p.rows) < size {
				break
			}
			bound = last[:]
			if err := flush(); err != nil {
				return zero, err
			}
		}
	}
	if len(p.rows) > 0 || out.legacyRows == 0 {
		if err := flush(); err != nil {
			return zero, err
		}
	}
	for _, s := range legacy {
		if s.peer != 0 {
			out.matchedKeys++
		}
		if s.conflict {
			out.severalGroups++
		}
	}
	return out, nil
}

func TestLiveGroupAliasTimesOfflineReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_GROUP_ALIAS_TIMES") != "1" {
		t.Skip("opt-in offline group index counts")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("configuration unavailable")
	}
	cfg.HTTPClient = &http.Client{Transport: fakeTransport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network disabled for the offline group probe")
	})}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("saved session unavailable")
	}
	defer c.Close()
	if c.SelfID().IsEmpty() {
		t.Fatal("no saved account")
	}
	a := openReadProbeArchive(t, c, cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	s, err := probeGroupAliasTimes(ctx, a, 131072)
	if err != nil {
		t.Fatal("offline group comparison unavailable")
	}
	t.Logf("legacy_keys=%d numeric_local_keys=%d legacy_rows=%d local_rows=%d legacy_distinct_global=%d local_distinct_global=%d", s.legacyKeys, s.localKeys, s.legacyRows, s.localRows, s.legacyGlobals, s.localGlobals)
	t.Logf("overlap_keys=%d overlap_rows=%d keys_with_several_groups=%d rows_with_several_local_rows=%d shared_local_rows=%d", s.matchedKeys, s.matchedRows, s.severalGroups, s.severalRows, s.sharedLocalRows)
	t.Logf("mid_mid=%d mid_global=%d global_mid=%d global_global=%d two_distinct_columns_one_row=%d other_rows=%d", s.channels[0], s.channels[1], s.channels[2], s.channels[3], s.twoColumns, s.otherRows)
	t.Logf("same_time=%d legacy_seconds_local_millis=%d legacy_millis_local_seconds=%d different_time=%d mixed_times=%d", s.exact, s.legacySeconds, s.localSeconds, s.shifted, s.mixedTimes)
}

// Synthetic only. The oracle counts source rows, not candidate pairs.
// A row can contribute to two channels and still be a single overlap.
func TestGroupAliasTimesOfflineCounts(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	const sec int64 = 1_700_000_000
	const ms = sec*1000 + 605
	var entries []TransferMessageEntry
	add := func(thread model.ID, mid, global string, ts int64) {
		entries = append(entries, TransferMessageEntry{ThreadID: thread, Message: inbox.Message{
			ThreadID: thread.String(), ID: mid, GlobalID: global, At: ts, UID: "100", Text: "fixture",
		}})
	}
	add("gA", "101", "", ms)
	add("333", "101", "", ms) // exact, MID -> MID
	add("gA", "102", "", sec)
	add("333", "2002", "102", ms) // older side in seconds, MID -> global
	add("gA", "103", "303", ms)
	add("333", "303", "", sec) // current side in seconds, global -> MID
	add("gA", "104", "304", ms)
	add("333", "2004", "304", ms+1) // different time, global -> global
	add("gA", "105", "305", ms)
	add("333", "105", "305", ms) // both physical columns match
	add("gA", "106", "306", ms)
	add("333", "306", "106", ms) // swapped physical columns
	add("gA", "107", "307", ms)
	add("333", "107", "", ms)
	add("444", "307", "", ms+10) // one source row, two groups, mixed times
	add("gB", "101", "", ms)     // the same current row serves two legacy rows
	add("gB", "110", "", ms)
	add("333", "110", "", ms+200)
	add("333", "2110", "110", ms+300) // two current rows in the same group
	add("gC", "111", "", ms)
	add("u222", "111", "", ms) // a direct conversation must never count
	add("gHidden", "112", "", ms)
	add("333", "112", "", ms)
	add("gC", "113", "", ms)
	add("333", "113", "", ms)
	add("gC", "114", "", ms)
	add("333", "114", "", ms)
	add("gC", "115", "", ms)
	add("333", "115", "", 0)
	add("gC", "116", "", ms)
	add("333", "116", "", ms)
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal("fixture import failed")
	}
	for _, item := range []struct {
		thread, mid  string
		hidden, kind int
	}{
		{"gHidden", "112", 1, threadKindPhoneGroup}, {"333", "113", 2, threadKindPhoneGroup},
		{"333", "114", 0, threadKindCloud}, {"333", "116", 0, threadKindDirect},
	} {
		if _, err := a.db.ExecContext(t.Context(), "UPDATE history SET hidden=?,kind=? WHERE thread=? AND mid=?", item.hidden, item.kind, a.tag(item.thread)[:12], a.tag(item.mid)); err != nil {
			t.Fatal("fixture update failed")
		}
	}
	want := aliasTimeCounts{
		legacyKeys: 4, localKeys: 2, legacyRows: 14, localRows: 11, legacyGlobals: 5, localGlobals: 5,
		matchedKeys: 2, severalGroups: 1, matchedRows: 9, severalRows: 2, sharedLocalRows: 1,
		exact: 4, legacySeconds: 1, localSeconds: 1, shifted: 2, mixedTimes: 1,
		channels: [4]int{5, 3, 3, 2}, otherRows: 7, twoColumns: 2,
	}
	for _, size := range []int{1, 2, 3, 7, 14, 131072} {
		got, err := probeGroupAliasTimes(t.Context(), a, size)
		if err != nil || got != want {
			t.Fatalf("batch=%d counts=%+v want=%+v success=%t", size, got, want, err == nil)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := probeGroupAliasTimes(ctx, a, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled scan returned counts")
	}
}

func TestGroupAliasTimesNoFalseUnitConversion(t *testing.T) {
	for _, tc := range []struct {
		old, local int64
		relation   uint8
	}{
		{42, 42000, aliasTimeShifted},
		{1_700_000_000_000, 1_700_000_000_001, aliasTimeShifted},
		{1_700_000_000, 1_700_000_001_000, aliasTimeShifted},
		{1_700_000_000, 1_700_000_000_999, aliasTimeLegacySeconds},
		{1_700_000_000_000, 1_700_000_000, aliasTimeLocalSeconds},
		{1_700_000_000, 1_700_000_000, aliasTimeExact},
	} {
		if aliasTimeRelation(tc.old, tc.local) != tc.relation {
			t.Fatal("unexpected time classification")
		}
	}
}
