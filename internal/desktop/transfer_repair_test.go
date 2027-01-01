package desktop

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestRepairLegacyPhoneBindingRollbackResumeAndDeletions(t *testing.T) {
	a, store, _, _, root := openTestTransferSetup(t, "100")
	b := phoneHistoryBinding{"uuser-global", "u888"}
	a.SetCloudThread(b.current)
	if err := a.ClearHistoryThrough(b.current, inbox.DeletionBoundary{At: 1000}); err != nil {
		t.Fatal(err)
	}
	entry := func(id model.ID, mid string, at int64, recall bool) TransferMessageEntry {
		return TransferMessageEntry{ThreadID: id, Message: inbox.Message{ID: mid, ThreadID: id.String(), UID: "user-global", At: at, Text: "fixture " + mid, Recalled: recall}}
	}
	entries := []TransferMessageEntry{
		entry(b.current, "11", 1100, false), entry(b.current, "12", 1200, true), entry(b.current, "13", 1300, false),
		entry(b.old, "10", 900, false), entry(b.old, "11", 1100, false), entry(b.old, "12", 1200, false), entry(b.old, "13", 1300, true),
		entry(b.old, "14", 1400, false), entry(b.old, "15", 1500, false), entry(b.old, "16", 1600, false),
	}
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	if _, e := a.db.Exec("CREATE TRIGGER fail_rebind BEFORE UPDATE OF thread ON history WHEN old.ts=1500 BEGIN SELECT RAISE(ABORT,'fixture');END;"); e != nil {
		t.Fatal(e)
	}
	users := map[string]model.ID{"user-global": "888"}
	if _, _, err := a.rebindPhonePage(t.Context(), b, users, 2); err == nil {
		t.Fatal("expected injected failure")
	}
	old, e := a.page(t.Context(), b.old, inbox.Message{})
	if e != nil || len(old) != 6 {
		t.Fatalf("rollback lost rows: %d %v", len(old), e)
	}
	if _, e = a.db.Exec("DROP TRIGGER fail_rebind"); e != nil {
		t.Fatal(e)
	}
	p, done, e := a.rebindPhonePage(t.Context(), b, users, 2)
	if e != nil || done || p.Moved != 2 {
		t.Fatalf("first page: %+v %v", p, e)
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, err := openArchive(root, "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	a.SetCloudThread(b.current)
	for i := 0; i < 6; i++ {
		_, done, err = a.rebindPhonePage(t.Context(), b, users, 2)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	got, e := a.page(t.Context(), b.current, inbox.Message{})
	if e != nil || !done || len(got) != 4 || got[0].ID != "16" || got[3].ID != "11" || got[0].UID != "888" || got[0].ThreadID != "u888" {
		t.Fatalf("rebound page=%+v err=%v", got, e)
	}
	if legacy, e := a.legacyPhoneKeys(t.Context()); e != nil || len(legacy) != 0 {
		t.Fatalf("did not finish migration: %d %v", len(legacy), e)
	}
	if _, done, e = a.rebindPhonePage(t.Context(), b, users, 2); e != nil || !done {
		t.Fatal("replay should be a no-op")
	}
	if _, _, e = a.rebindPhonePage(t.Context(), phoneHistoryBinding{"uuser-global", "777"}, users, 2); e == nil {
		t.Fatal("cross-kind mapping accepted")
	}
	if _, _, e = a.rebindPhonePage(t.Context(), phoneHistoryBinding{"u777", "u888"}, users, 2); e == nil {
		t.Fatal("valid local peer treated as obsolete")
	}
}

func TestV2OpaqueIdentityRoundTripThroughDesktopArchive(t *testing.T) {
	a, store, _, m, _ := openTestTransferSetup(t, "100")
	var lookups int
	c := newSyncP2Client(t, "100", "888", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/gid/encrypt":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"888":"u-cloud"}}`), nil
		case "/api/gid/decrypt":
			lookups++
			if lookups == 1 {
				return syncP2JSONResp(r, 503, `{}`), nil
			}
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"friend-global":"222","self-global":"100","unexpected":"777"}}`), nil
		case "/api/group/getlg/v4":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridVerMap":{"333":1}}}`), nil
		case "/api/group/getmg-v2":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridInfoMap":{"333":{"groupId":"333","globalId":"g-group"}}}}`), nil
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			return nil, errors.New("unexpected route")
		}
	})
	api := NewZaloTransferAPI(c)
	m.api = api
	m.sendToMeID = "888"
	parts, e := m.ensureSyncV2SendToMePartition(t.Context(), []string{"group/g-group"})
	if e != nil || len(parts) != 2 || parts[1] != "oneone/u-cloud" {
		t.Fatalf("wrong partition: %v %v", parts, e)
	}
	chunk := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{
		{ID: parts[0], Messages: []syncwire.Sync2Message{{SenderID: "friend-global", Timestamp: 1005, GlobalID: "12", Content: "group", MsgType: syncwire.Sync2MsgTypeText}}},
		{ID: parts[1], Messages: []syncwire.Sync2Message{{SenderID: "self-global", Timestamp: 1006, GlobalID: "13", Content: "note", MsgType: syncwire.Sync2MsgTypeText}}},
	}}
	ids, e := m.resolveSync2GlobalIDs(t.Context(), chunk)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.resolveSync2GlobalIDs(t.Context(), chunk); e != nil || lookups != 2 {
		t.Fatalf("unnecessary request or missing retry: %d %v", lookups, e)
	}
	entries := Sync2MessageChunkToTransferEntries(chunk, "100", "", ids)
	if len(entries) != 2 || entries[0].ThreadID != "333" || entries[0].Message.UID != "222" || entries[1].ThreadID != "u888" || !entries[1].Message.Self {
		t.Fatalf("bad conversion %+v", entries)
	}
	if _, e = store.ImportTransferBatch(t.Context(), "100", entries, nil); e != nil {
		t.Fatal(e)
	}
	for _, id := range []model.ID{"333", "u888"} {
		if p, e := a.page(t.Context(), id, inbox.Message{}); e != nil || len(p) != 1 {
			t.Fatalf("no local history in %s: %v", id, e)
		}
	}
	if remaining, e := a.legacyPhoneKeys(t.Context()); e != nil || len(remaining) != 0 {
		t.Fatal("unexpected invisible key")
	}
	s := inbox.NewPrivate()
	defer s.Close()
	if err := a.restoreDirectory(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 2 {
		t.Fatalf("restored sidebar has %d rows", len(rows))
	}
}

func TestLiveRepairRehearsalOnIsolatedCopy(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_MY_DOCUMENTS_READ_PROBE") != "1" || os.Getenv("ZALOGO_REPAIR_REHEARSAL") == "" {
		t.Skip("requires an isolated test snapshot")
	}
	root := os.Getenv("ZALOGO_REPAIR_REHEARSAL")
	target := filepath.Join(root, "rehearsal.db")
	fi, err := os.Lstat(target)
	if err != nil || !fi.Mode().IsRegular() || !strings.HasPrefix(filepath.Base(root), "ZaloGo-recovery-") {
		t.Fatal("missing isolated snapshot")
	}
	cfg, err := clientConfig(true)
	if err != nil {
		t.Fatal("no configuration")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Transport: accountReadTransport{tr}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("session unavailable")
	}
	defer c.Close()
	a, err := archiveIdentity(filepath.Dir(cfg.SessionFile), c.SelfID(), false)
	if err != nil {
		t.Fatal("cannot open protection context")
	}
	defer clear(a.index[:])
	original, e := os.Stat(filepath.Join(a.dir, "history.db"))
	if e != nil || os.SameFile(fi, original) {
		t.Fatal("refusing original profile database")
	}
	backup, e := os.Stat(filepath.Join(root, "snapshot.db"))
	if e != nil || os.SameFile(fi, backup) {
		t.Fatal("refusing base snapshot")
	}
	a.dir = root
	a.db, err = sql.Open("sqlite", target)
	if err != nil {
		t.Fatal("cannot open test database")
	}
	defer a.db.Close()
	a.db.SetMaxOpenConns(1)
	if _, err = a.db.Exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA cache_size=-768; PRAGMA temp_store=MEMORY; PRAGMA wal_autocheckpoint=500;"); err != nil {
		t.Fatal("test configuration failed")
	}
	if newArchiveTransferStore(a).VerifyAccount(c.SelfID()) != nil || a.loadDeletions() != nil || a.readSetting(membershipPrefKey, &a.membership) != nil {
		t.Fatal("wrong or unreadable isolated database")
	}
	var bound int
	if err = a.db.QueryRow("SELECT COUNT(*) FROM preferences WHERE k='account_owner'").Scan(&bound); err != nil || bound != 1 {
		t.Fatal("missing owner")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Minute)
	defer cancel()
	start := time.Now()
	z := NewZaloTransferAPI(c)
	plans, err := a.legacyPhoneKeys(ctx)
	if err != nil {
		t.Fatal("unreadable history index")
	}
	t.Logf("isolated history, legacy keys=%d", len(plans))
	rep, err := a.repairPhoneHistory(ctx, z, func(r phoneRepairReport) {
		if r.Threads <= 1 || r.Threads%50 == 0 {
			t.Logf("elapsed=%s chats=%d moved=%d duplicates=%d hidden=%d", time.Since(start).Round(time.Second), r.Threads, r.Moved, r.Duplicate, r.Hidden)
		}
	})
	if err != nil {
		var te *TransferError
		if errors.As(err, &te) {
			t.Logf("repair category=%s", te.Code)
		}
		t.Fatalf("rehearsal failed after %d threads %d rows, type %T", rep.Threads, rep.Moved, err)
	}
	t.Logf("repair elapsed=%s result=%+v", time.Since(start).Round(time.Second), rep)
	id := cloudOfMeThreadID(c)
	var total, hidden int
	if err = a.db.QueryRow("SELECT count(*) FILTER(WHERE hidden=0), count(*) FILTER(WHERE hidden!=0) FROM history WHERE thread=?", a.tag(id.String())[:12]).Scan(&total, &hidden); err != nil {
		t.Fatal("cannot read result")
	}
	var edge inbox.Message
	read, own, unresolved := 0, 0, 0
	for i := 0; i < 10000; i++ {
		page, e := a.page(ctx, id, edge)
		if e != nil {
			t.Fatal("My Documents page unreadable")
		}
		if len(page) == 0 {
			break
		}
		for _, v := range page {
			if v.ThreadID != id.String() {
				t.Fatal("stale record binding")
			}
			if v.Self {
				own++
			}
			if !validID(model.ID(v.UID)) && v.UID != "0" {
				unresolved++
			}
		}
		read += len(page)
		edge = page[len(page)-1]
	}
	t.Logf("after migration My Documents visible=%d hidden=%d paged=%d own=%d unresolved=%d", total, hidden, read, own, unresolved)
	if read != total {
		t.Fatal("My Documents pagination incomplete")
	}
	var status string
	if a.db.QueryRow("PRAGMA quick_check").Scan(&status) != nil || status != "ok" {
		t.Fatal("integrity check failed")
	}
	s := inbox.NewPrivate()
	defer s.Close()
	if err = a.restoreDirectory(ctx, s); err != nil {
		t.Fatal("cannot restore sidebar")
	}
	rows, _, _ := s.Snapshot(nil, nil)
	t.Logf("restored sidebar=%d integrity=ok", len(rows))
	if os.Getenv("LIVE_DOCS_DEEP_COMPARE") == "1" {
		compareMyDocumentsHistory(t, c, a)
	}
}

func TestRepairLegacyPageResolvesGroupSendersOnce(t *testing.T) {
	calls := 0
	c := newSyncP2Client(t, "100", "999", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/gid/decrypt" {
			t.Fatalf("unexpected route %s", r.URL.Path)
		}
		calls++
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"opaque-member":"888","opaque-owner":"100"}}`), nil
	})
	n := &network{c: c}
	m := &PhoneTransferManager{api: NewZaloTransferAPI(c)}
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: m})
	defer phoneTransferBindings.Delete(n)
	page := []inbox.Message{{UID: "opaque-member"}, {UID: "opaque-owner"}, {UID: "opaque-member"}, {UID: "444"}}
	for range 2 {
		got := n.resolveHistorySenders(t.Context(), "321", page)
		if got[0].UID != "888" || !got[1].Self || got[1].UID != "100" || got[2].UID != "888" || got[3].UID != "444" ||
			page[0].UID != "opaque-member" || page[1].Self {
			t.Fatal("incorrect or mutated cached page")
		}
	}
	if calls != 1 {
		t.Fatalf("expected one batched lookup, got %d", calls)
	}
}
