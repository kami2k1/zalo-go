package desktop

import (
	"container/heap"
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A match is evidence of overlap only. No mapping, labels or message bodies
// are returned. Several legacy threads may overlap the same current group.
type fullAliasCounts struct {
	keys, rows, matchedRows, empty, unmatched, oneTarget, severalTargets, multipleRows int
}

type aliasProbeKey struct {
	at int64
	id [16]byte
}

type aliasProbeSource struct {
	thread           [12]byte
	rows, hits, peer int
	conflict         bool
}

type aliasProbeCursor struct {
	source *aliasProbeSource
	rows   *sql.Rows
	at     int64
	mid    []byte
	global []byte
}

type aliasProbeHeap []*aliasProbeCursor

func (h aliasProbeHeap) Len() int           { return len(h) }
func (h aliasProbeHeap) Less(i, j int) bool { return h[i].at > h[j].at }
func (h aliasProbeHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *aliasProbeHeap) Push(x any)        { *h = append(*h, x.(*aliasProbeCursor)) }
func (h *aliasProbeHeap) Pop() any {
	last := len(*h) - 1
	out := (*h)[last]
	*h = (*h)[:last]
	return out
}

func (c *aliasProbeCursor) advance(h *aliasProbeHeap) error {
	if !c.rows.Next() {
		return c.rows.Err()
	}
	if err := c.rows.Scan(&c.at, &c.mid, &c.global); err != nil {
		return err
	}
	heap.Push(h, c)
	return nil
}

func aliasProbeSources(ctx context.Context, tx *sql.Tx, a *archive) ([]aliasProbeSource, error) {
	legacy, _, err := aliasProbeThreads(ctx, tx, a)
	return legacy, err
}

func aliasProbeThreads(ctx context.Context, tx *sql.Tx, a *archive) ([]aliasProbeSource, [][12]byte, error) {
	// Only the thread dictionary is opened to identify the legacy namespace.
	rs, err := tx.QueryContext(ctx, "SELECT thread,identity FROM thread_keys")
	if err != nil {
		return nil, nil, err
	}
	defer rs.Close()
	var sources []aliasProbeSource
	var local [][12]byte
	for rs.Next() {
		var key, identity []byte
		if err := rs.Scan(&key, &identity); err != nil {
			return nil, nil, err
		}
		raw, err := a.aead.Open(nil, nil, identity, key)
		if err != nil || !hmac.Equal(a.tag(string(raw))[:12], key) {
			clear(raw)
			return nil, nil, errors.New("invalid group probe dictionary")
		}
		if len(raw) > 0 && raw[0] == 'g' {
			sources = append(sources, aliasProbeSource{thread: [12]byte(key)})
		} else if validID(model.ID(raw)) {
			local = append(local, [12]byte(key))
		}
		clear(raw)
	}
	return sources, local, rs.Err()
}

// Merge a bounded number of legacy index cursors in time order. This lets
// each current thread scan only the timestamp range of the current page.
// Equal timestamps at a page boundary are intentionally read on both sides
// of that boundary. Each legacy row belongs to exactly one page.
func scanAliasProbeBatch(ctx context.Context, tx *sql.Tx, legacy []aliasProbeSource, current [][12]byte, pageSize int) error {
	var pending aliasProbeHeap
	for i := range legacy {
		rows, err := tx.QueryContext(ctx, "SELECT ts,mid,global_mid FROM history INDEXED BY hist_page WHERE thread=? AND hidden=0 AND ts>0 ORDER BY ts DESC", legacy[i].thread[:])
		if err != nil {
			return err
		}
		defer rows.Close()
		cursor := aliasProbeCursor{source: &legacy[i], rows: rows}
		if err := cursor.advance(&pending); err != nil {
			return err
		}
	}
	stmt, err := tx.PrepareContext(ctx, "SELECT ts,mid,global_mid FROM history INDEXED BY hist_page WHERE thread=? AND hidden=0 AND ts BETWEEN ? AND ?")
	if err != nil {
		return err
	}
	defer stmt.Close()
	type match struct {
		source *aliasProbeSource
		found  bool
	}
	lookup := make(map[aliasProbeKey][]int, pageSize)
	page := make([]match, 0, pageSize)
	for pending.Len() > 0 {
		clear(lookup)
		page = page[:0]
		hi, lo := pending[0].at, pending[0].at
		for pending.Len() > 0 && len(page) < pageSize {
			c := heap.Pop(&pending).(*aliasProbeCursor)
			lo = c.at
			if len(c.mid) != 16 || len(c.global) != 0 && len(c.global) != 16 && !isSync2ReplayTag(c.global) {
				return errors.New("invalid legacy message index")
			}
			for _, id := range [][]byte{c.mid, c.global} {
				if len(id) == 16 {
					k := aliasProbeKey{c.at, [16]byte(id)}
					lookup[k] = append(lookup[k], len(page))
				}
			}
			page = append(page, match{source: c.source})
			c.source.rows++
			if err := c.advance(&pending); err != nil {
				return err
			}
		}
		for peer, key := range current {
			rs, err := stmt.QueryContext(ctx, key[:], lo, hi)
			if err != nil {
				return err
			}
			for rs.Next() {
				var at int64
				var mid, global sql.RawBytes
				if err := rs.Scan(&at, &mid, &global); err != nil {
					rs.Close()
					return err
				}
				if len(mid) != 16 || len(global) != 0 && len(global) != 16 && !isSync2ReplayTag(global) {
					rs.Close()
					return errors.New("invalid current message index")
				}
				for _, id := range []sql.RawBytes{mid, global} {
					if len(id) != 16 {
						continue
					}
					for _, index := range lookup[aliasProbeKey{at, [16]byte(id)}] {
						m := &page[index]
						s := m.source
						if !m.found {
							m.found = true
							s.hits++
						}
						if s.peer != 0 && s.peer != peer+1 {
							s.conflict = true
						}
						s.peer = peer + 1
					}
				}
			}
			if err := rs.Err(); err != nil {
				return err
			}
			if err := rs.Close(); err != nil {
				return err
			}
		}
	}
	return nil
}

func probeFullGroupAliases(ctx context.Context, a *archive, directory map[string]model.ID, pageSize int) (out fullAliasCounts, err error) {
	if pageSize < 1 || pageSize > 32768 || len(directory) == 0 {
		return out, errors.New("incomplete full group probe configuration")
	}
	current := make([][12]byte, 0, len(directory))
	seen := make(map[[12]byte]bool, len(directory))
	for global, id := range directory {
		k := [12]byte(a.tag(id.String()))
		if !validTransferGlobal(global) || !validID(id) || seen[k] {
			return out, errors.New("ambiguous group directory")
		}
		seen[k] = true
		current = append(current, k)
	}
	tx, err := a.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var readOnly int
	if err := tx.QueryRowContext(ctx, "PRAGMA query_only").Scan(&readOnly); err != nil || readOnly != 1 {
		return out, errors.New("full group probe requires a query-only database")
	}
	legacy, err := aliasProbeSources(ctx, tx, a)
	if err != nil {
		return out, err
	}
	for chunk := range slices.Chunk(legacy, 96) {
		if err := scanAliasProbeBatch(ctx, tx, chunk, current, pageSize); err != nil {
			return out, err
		}
	}
	out.keys = len(legacy)
	for _, s := range legacy {
		out.rows += s.rows
		out.matchedRows += s.hits
		switch {
		case s.rows == 0:
			out.empty++
		case s.hits == 0:
			out.unmatched++
		case s.conflict:
			out.severalTargets++
		default:
			out.oneTarget++
			if s.hits > 1 {
				out.multipleRows++
			}
		}
	}
	return out, nil
}

func TestLiveGroupAliasesFullReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_GROUP_ALIAS_FULL") != "1" {
		t.Skip("opt-in full read-only group overlap counts")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("configuration unavailable")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == "https" && ((r.Method == http.MethodGet && r.URL.Path == "/api/group/getlg/v4") || (r.Method == http.MethodPost && r.URL.Path == "/api/group/getmg-v2")) {
			return tr.RoundTrip(r)
		}
		return nil, errors.New("outside full read-only group probe")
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
	dir, err := NewZaloTransferAPI(c).globalGroupDirectory(ctx)
	if err != nil {
		t.Fatal("complete current group directory unavailable")
	}
	s, err := probeFullGroupAliases(ctx, a, dir, 16384)
	if err != nil {
		t.Fatal("full group comparison unavailable")
	}
	t.Logf("directory=%d legacy_keys=%d visible_rows=%d matched_rows=%d empty=%d unmatched=%d one_target=%d one_target_multiple_rows=%d several_targets=%d",
		len(dir), s.keys, s.rows, s.matchedRows, s.empty, s.unmatched, s.oneTarget, s.multipleRows, s.severalTargets)
}

func TestFullGroupAliasCountsOnly(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	var entries []TransferMessageEntry
	add := func(thread model.ID, id, global string, at int64) {
		entries = append(entries, TransferMessageEntry{ThreadID: thread, Message: inbox.Message{
			ID: id, GlobalID: global, ThreadID: thread.String(), At: at, UID: "100", Text: "fixture"}})
	}
	for i := 1; i <= 12; i++ {
		add("gmiddle", strconv.Itoa(100+i), "", int64(i))
	}
	add("333", "901", "106", 6) // only the middle overlaps
	add("gtime", "200", "", 8)
	add("333", "200", "", 9)
	add("gconflict", "301", "302", 6)
	add("333", "301", "", 6)
	add("444", "701", "302", 6)
	add("ghidden", "403", "", 6)
	add("333", "403", "", 6)
	add("gother", "405", "", 6)
	add("333", "405", "", 6)
	add("g555", "501", "601", 6)
	add("g555", "502", "602", 6)
	add("444", "501", "601", 6) // both tags match, count the legacy row once
	add("444", "602", "", 6)
	add("999", "200", "", 8) // not in the current directory
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct{ thread, mid string }{{"ghidden", "403"}, {"333", "405"}} {
		if _, err := a.db.ExecContext(t.Context(), "UPDATE history SET hidden=2 WHERE thread=? AND mid=?", a.tag(item.thread)[:12], a.tag(item.mid)); err != nil {
			t.Fatal(err)
		}
	}
	dir := map[string]model.ID{"A": "333", "B": "444"}
	want := fullAliasCounts{keys: 6, rows: 17, matchedRows: 4, empty: 1, unmatched: 2, oneTarget: 2, severalTargets: 1, multipleRows: 1}
	for _, size := range []int{1, 3, 16384} {
		got, err := probeFullGroupAliases(t.Context(), a, dir, size)
		if err != nil || got != want {
			t.Fatalf("page=%d counts=%+v want=%+v err=%v", size, got, want, err)
		}
	}
	if _, err := probeFullGroupAliases(t.Context(), a, map[string]model.ID{"A": "333", "B": "333"}, 1); err == nil {
		t.Fatal("ambiguous directory accepted")
	}
}

func TestFullGroupAliasCursorBound(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	// More than one cursor batch, with the same timestamp and shared
	// global message tag on both sides of multiple page boundaries.
	const n = 99
	entries := []TransferMessageEntry{{ThreadID: "333", Message: inbox.Message{ID: "70", At: 1000}}}
	for i := 0; i < n; i++ {
		entries = append(entries, TransferMessageEntry{
			ThreadID: model.ID("garchive-" + strconv.Itoa(i)),
			Message:  inbox.Message{ID: strconv.Itoa(1000 + i), GlobalID: "70", At: 1000},
		})
	}
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	dir := map[string]model.ID{"A": "333"}
	got, err := probeFullGroupAliases(t.Context(), a, dir, 32)
	want := fullAliasCounts{keys: n, rows: n, matchedRows: n, oneTarget: n}
	if err != nil || got != want {
		t.Fatalf("counts=%+v want=%+v err=%v", got, want, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := probeFullGroupAliases(cancelled, a, dir, 32); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled comparison returned counts")
	}
}
