package desktop

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// This diagnostic does not produce a migration plan. The old client stripped
// literal leading g's in several places. The shortened key may also be the
// genuine global ID of another group, including one that is no longer joined.
type groupAliasCounts struct {
	keys, rows, numeric, malformed, ambiguous, unmatched, sampled             int
	exact, trimOne, trimTwo, trimThree, local, hasCurrentKey                  int
	sampleHits, sampleAgrees, sampleConflicts, sampleNoAlias, sampleAmbiguous int
}

func probeGroupAliases(ctx context.Context, a *archive, directory map[string]model.ID) (out groupAliasCounts, err error) {
	tx, err := a.reader().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	keys := make(map[model.ID]bool)
	rs, err := tx.QueryContext(ctx, "SELECT thread,identity FROM thread_keys")
	if err != nil {
		return out, err
	}
	defer rs.Close()
	for rs.Next() {
		var tag, enc []byte
		if err = rs.Scan(&tag, &enc); err != nil {
			return out, err
		}
		raw, e := a.aead.Open(nil, nil, enc, tag)
		if e != nil || !hmac.Equal(a.tag(string(raw))[:12], tag) {
			clear(raw)
			return out, errors.New("invalid group probe index")
		}
		keys[model.ID(raw)] = true
		clear(raw)
	}
	if err = rs.Err(); err != nil {
		return out, err
	}
	if err = rs.Close(); err != nil {
		return out, err
	}
	aliases := make(map[model.ID]map[model.ID]bool)
	add := func(candidate, id model.ID, count *int) {
		if !keys[candidate] {
			return
		}
		*count++
		if aliases[candidate] == nil {
			aliases[candidate] = make(map[model.ID]bool)
		}
		aliases[candidate][id] = true
	}
	current := make(map[model.ID]bool)
	for global, id := range directory {
		if !validTransferGlobal(global) || !validID(id) || current[id] {
			return out, errors.New("invalid directory for group probe")
		}
		current[id] = true
		if keys[id] {
			out.hasCurrentKey++
		}
		add("g"+id, id, &out.local)
		for _, n := range []*int{&out.exact, &out.trimOne, &out.trimTwo, &out.trimThree} {
			add(model.ID("g"+global), id, n)
			if !strings.HasPrefix(global, "g") {
				break
			}
			global = global[1:]
		}
	}
	// Compare only keyed message IDs and exact timestamps. Sampling both ends
	// keeps this bounded on large archives. No message body or label is read.
	type sample struct {
		at  int64
		tag string
	}
	sources := make(map[sample][]model.ID)
	timestamps := make(map[int64]bool)
	seenSources := make(map[model.ID]bool)
	for key := range keys {
		if !strings.HasPrefix(key.String(), "g") {
			continue
		}
		out.keys++
		if validID(key[1:]) {
			out.numeric++
		} else if !validTransferGlobal(key.String()[1:]) {
			out.malformed++
		}
		if len(aliases[key]) == 0 {
			out.unmatched++
		}
		if len(aliases[key]) > 1 {
			out.ambiguous++
		}
		tag := a.tag(key.String())[:12]
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM history WHERE thread=?", tag).Scan(&n); err != nil {
			return out, err
		}
		out.rows += n
		for _, order := range []string{"ASC", "DESC"} {
			rs, e := tx.QueryContext(ctx, "SELECT ts,mid,global_mid FROM history WHERE thread=? AND hidden=0 AND ts>0 ORDER BY ts "+order+" LIMIT 4", tag)
			if e != nil {
				return out, e
			}
			for rs.Next() {
				var at int64
				var mid, global []byte
				if e = rs.Scan(&at, &mid, &global); e != nil {
					rs.Close()
					return out, e
				}
				for _, id := range [][]byte{mid, global} {
					if len(id) != 16 {
						continue
					}
					s := sample{at, string(id)}
					if !slices.Contains(sources[s], key) {
						sources[s] = append(sources[s], key)
					}
					timestamps[at], seenSources[key] = true, true
				}
			}
			if e = rs.Err(); e != nil {
				rs.Close()
				return out, e
			}
			if e = rs.Close(); e != nil {
				return out, e
			}
		}
	}
	out.sampled = len(seenSources)
	hits := make(map[model.ID]map[model.ID]bool)
	var times []any
	for at := range timestamps {
		times = append(times, at)
	}
	for ts := range slices.Chunk(times, 400) {
		sqlText := "SELECT ts,mid,global_mid FROM history INDEXED BY hist_page WHERE thread=? AND hidden=0 AND ts IN (" + strings.Repeat("?,", len(ts)-1) + "?)"
		for id := range current {
			if !keys[id] {
				continue
			}
			args := append([]any{a.tag(id.String())[:12]}, ts...)
			rs, e := tx.QueryContext(ctx, sqlText, args...)
			if e != nil {
				return out, e
			}
			for rs.Next() {
				var at int64
				var mid, global []byte
				if e = rs.Scan(&at, &mid, &global); e != nil {
					rs.Close()
					return out, e
				}
				for _, x := range [][]byte{mid, global} {
					for _, key := range sources[sample{at, string(x)}] {
						if hits[key] == nil {
							hits[key] = make(map[model.ID]bool)
						}
						hits[key][id] = true
					}
				}
			}
			if e = rs.Err(); e != nil {
				rs.Close()
				return out, e
			}
			if e = rs.Close(); e != nil {
				return out, e
			}
		}
	}
	for key, matches := range hits {
		out.sampleHits++
		if len(matches) > 1 {
			out.sampleAmbiguous++
			continue
		}
		for id := range matches {
			switch {
			case len(aliases[key]) == 0:
				out.sampleNoAlias++
			case aliases[key][id]:
				out.sampleAgrees++
			default:
				out.sampleConflicts++
			}
		}
	}
	return out, nil
}

func TestLiveGroupAliasesReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_GROUP_ALIAS_PROBE") != "1" {
		t.Skip("opt-in read-only group alias counts")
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
		return nil, errors.New("outside read-only group probe")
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
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	directory, err := NewZaloTransferAPI(c).globalGroupDirectory(ctx)
	if err != nil {
		t.Fatal("complete current group directory unavailable")
	}
	s, err := probeGroupAliases(ctx, a, directory)
	if err != nil {
		t.Fatal("group alias counts unavailable")
	}
	t.Logf("directory=%d current_keys=%d legacy_keys=%d rows=%d numeric=%d malformed=%d", len(directory), s.hasCurrentKey, s.keys, s.rows, s.numeric, s.malformed)
	t.Logf("exact=%d trim_one=%d trim_two=%d trim_three=%d local_id=%d ambiguous=%d unmatched=%d", s.exact, s.trimOne, s.trimTwo, s.trimThree, s.local, s.ambiguous, s.unmatched)
	t.Logf("edge_samples=%d message_and_time_match=%d agrees=%d conflicts=%d no_alias=%d ambiguous_history=%d", s.sampled, s.sampleHits, s.sampleAgrees, s.sampleConflicts, s.sampleNoAlias, s.sampleAmbiguous)
}

func TestGroupAliasesProbeCountsOnly(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	entry := func(id model.ID, mid, global string, at int64) TransferMessageEntry {
		return TransferMessageEntry{ThreadID: id, Message: inbox.Message{ID: mid, GlobalID: global, ThreadID: id.String(), At: at, UID: "100", Text: "test"}}
	}
	entries := []TransferMessageEntry{
		entry("gfoo", "1001", "", 100), entry("gbar", "1002", "", 200), entry("gbaz", "1003", "", 300), entry("g333", "1004", "", 400),
		entry("333", "10", "1001", 100), entry("333", "1002", "", 200), entry("444", "1003", "", 301), entry("444", "1004", "", 400),
	}
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	recs, err := probeGroupAliases(t.Context(), a, map[string]model.ID{"foo": "333", "gfoo": "444", "gggfoo": "555", "gbaz": "666"})
	if err != nil {
		t.Fatal(err)
	}
	want := groupAliasCounts{keys: 4, rows: 4, numeric: 1, ambiguous: 1, unmatched: 1, sampled: 4, exact: 1, trimOne: 2, trimThree: 1, local: 1, hasCurrentKey: 2, sampleHits: 3, sampleAgrees: 1, sampleConflicts: 1, sampleNoAlias: 1}
	if recs != want {
		t.Fatalf("counts=%+v want %+v", recs, want)
	}
}
