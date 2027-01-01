package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// An account has its own history and key. Only hashed identifiers, timestamps,
// and the recall flag are used for indexing. Text and drafts are sealed.
type archive struct {
	membershipMu  sync.Mutex
	membership    map[model.ID]bool
	deletions     sync.Map                // model.ID -> inbox.DeletionBoundary, published after commit
	deletedAtOpen map[[12]byte][][16]byte // immutable per-thread tags loaded at startup
	pinBlocks     sync.Map                // pinSuppressionKey -> struct{}, appended only after commit
	hasPinBlocks  atomic.Bool
	documents     documentControlView
	keepAll       atomic.Bool
	owner         model.ID
	db            *sql.DB
	readDB        *sql.DB
	dir           string
	aead          cipher.AEAD
	index         [32]byte
	queueMu       sync.RWMutex
	closed        bool
	queue         chan record
	wake          chan struct{}
	flushReq      chan chan error
	done          chan struct{}
	failed        atomic.Bool
	written       int
	flushMu       sync.Mutex
	cloudMu       sync.Mutex
	asyncMu       sync.RWMutex
	pendingPrefs  map[string]pendingPrefOp
	flushingPrefs map[string]pendingPrefOp
	pendingCursor map[string]wsCursorRecord
	cursorMirror  map[string]wsCursorRecord
	cloudThread   model.ID
	historyWindow time.Duration
	prefWindow    time.Duration
	pruneLimit    int
	pruneEvery    int
	closedDB      atomic.Bool
}
type record struct {
	id     model.ID
	msg    inbox.Message
	recall bool
	status inbox.DeliveryStatus
	unread *inbox.UnreadCheckpoint
}

type pendingPrefOp struct {
	del    bool
	sealed []byte
}

type wsCursorRecord struct {
	queueKey     string
	lastActionID string
	preIDs       []string
	evict        bool
	updatedAt    int64
}

// cloudSegment tracks a verified contiguous [StartMID, EndMID] cloud history
// range persisted per thread in cloud_segments.
type cloudSegment struct {
	StartMID  string
	EndMID    string
	IsOld     bool
	UpdatedAt int64
}

const (
	archiveLimit            = 100000
	archivePruneBatch       = 1024
	archiveHistoryCoalesce  = 250 * time.Millisecond
	archivePrefCoalesce     = 350 * time.Millisecond
	archiveJournalSizeLimit = 4 << 20 // 4 MiB WAL file cap
	archiveWALCheckpoint    = 500     // 500 pages autocheckpoint

	threadKindUnknown = 0
	threadKindGroup   = 1
	threadKindDirect  = 2
	threadKindCloud   = 3
	// A phone import can be the only recoverable copy on this PC. It is
	// separate from the optional size limit for cloud history.
	threadKindPhoneGroup = 4
)

const archiveSchema = `
PRAGMA page_size=2048;
PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
PRAGMA busy_timeout=3000;
PRAGMA wal_autocheckpoint=500;
PRAGMA journal_size_limit=4194304;
PRAGMA temp_store=MEMORY;
CREATE TABLE IF NOT EXISTS history(
 seq INTEGER PRIMARY KEY, thread BLOB NOT NULL, mid BLOB NOT NULL, ts INTEGER NOT NULL,
 hidden INTEGER NOT NULL, kind INTEGER NOT NULL DEFAULT 0, body BLOB, global_mid BLOB, UNIQUE(thread,mid)
);
CREATE INDEX IF NOT EXISTS hist_page ON history(thread,ts DESC);
CREATE TABLE IF NOT EXISTS preferences(k TEXT PRIMARY KEY, v BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS thread_keys(thread BLOB PRIMARY KEY,identity BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS history_suppressed(thread BLOB NOT NULL, tag BLOB NOT NULL, PRIMARY KEY(thread,tag)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS thread_deletions(thread BLOB PRIMARY KEY,body BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS thread_unread(thread BLOB PRIMARY KEY,body BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS cloud_segments(
 thread BLOB NOT NULL,
 start_mid TEXT NOT NULL,
 end_mid TEXT NOT NULL,
 is_old INTEGER NOT NULL DEFAULT 0,
 updated_at INTEGER NOT NULL,
 PRIMARY KEY(thread, start_mid)
);
CREATE TABLE IF NOT EXISTS ws_queue_cursors(
 queue_key TEXT PRIMARY KEY,
 last_action_id TEXT NOT NULL,
 pre_ids TEXT NOT NULL,
 evict INTEGER NOT NULL DEFAULT 0,
 updated_at INTEGER NOT NULL
);
`

func sqliteReadOnlyDSN(dbPath string) string {
	if abs, err := filepath.Abs(dbPath); err == nil {
		dbPath = abs
	}
	slash := filepath.ToSlash(dbPath)
	u := url.URL{
		Scheme:   "file",
		RawQuery: "mode=ro&_pragma=busy_timeout(3000)&_pragma=cache_size(-512)&_pragma=query_only(1)&_pragma=temp_store(MEMORY)",
	}
	if strings.HasPrefix(slash, "//") {
		rest := strings.TrimPrefix(slash, "//")
		if host, p, ok := strings.Cut(rest, "/"); ok {
			u.Host = host
			u.Path = "/" + p
		} else {
			u.Path = slash
		}
	} else {
		if !strings.HasPrefix(slash, "/") {
			slash = "/" + slash
		}
		u.Path = slash
	}
	return u.String()
}

func migrateArchiveSchema(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA table_info(history)")
	if err != nil {
		return err
	}
	hasKind, hasGlobal := false, false
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err = rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "kind" {
			hasKind = true
		}
		if name == "global_mid" {
			hasGlobal = true
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if !hasKind {
		if _, err = db.ExecContext(ctx, "ALTER TABLE history ADD COLUMN kind INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	if !hasGlobal {
		if _, err = db.ExecContext(ctx, "ALTER TABLE history ADD COLUMN global_mid BLOB"); err != nil {
			return err
		}
	}
	// The optional cloud alias uses the same keyed tag as mid, scoped by
	// thread. A late cloud page or phone import cannot revive a recalled row.
	_, err = db.ExecContext(ctx, `
CREATE INDEX IF NOT EXISTS hist_global ON history(thread,global_mid) WHERE global_mid IS NOT NULL;
CREATE INDEX IF NOT EXISTS hist_deleted_for_me ON history(thread,mid) WHERE hidden=2;
CREATE TRIGGER IF NOT EXISTS hist_prevent_replay BEFORE INSERT ON history
WHEN NEW.hidden=0 AND NEW.global_mid IS NOT NULL AND EXISTS(
 SELECT 1 FROM history WHERE thread=NEW.thread AND mid=NEW.global_mid AND hidden=1
) BEGIN SELECT RAISE(IGNORE); END;
CREATE TRIGGER IF NOT EXISTS hist_recall_alias AFTER INSERT ON history
WHEN NEW.hidden=1 BEGIN
 UPDATE history SET hidden=1,body=NULL WHERE thread=NEW.thread AND global_mid=NEW.mid AND hidden=0;
END;
-- When a phone copy already uses the global ID as its primary key,
-- the recall updates that row. Only propagate one hop for server recalls.
CREATE TRIGGER IF NOT EXISTS hist_recall_existing_alias AFTER UPDATE OF hidden ON history
WHEN NEW.hidden=1 AND NEW.global_mid IS NULL BEGIN
 UPDATE history SET hidden=1,body=NULL WHERE thread=NEW.thread AND global_mid=NEW.mid AND hidden=0;
END;`)
	return err
}

// archiveIdentity opens the account's existing protection context. A reader
// must never initialize a missing account, key, database or schema.
func archiveIdentity(root string, self model.ID, create bool) (*archive, error) {
	if self.IsEmpty() || self == "0" {
		return nil, errors.New("missing account")
	}
	account := sha256.Sum256([]byte("ZaloGo-v1/" + self.String()))
	dir := filepath.Join(root, fmt.Sprintf("history-%x", account[:16]))
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	keyPath := filepath.Join(dir, "history.key")
	dbPath := filepath.Join(dir, "history.db")
	key, err := os.ReadFile(keyPath)
	codec := sessionProtection()
	if create && errors.Is(err, os.ErrNotExist) {
		if _, e := os.Stat(dbPath); !errors.Is(e, os.ErrNotExist) {
			return nil, errors.New("missing key for existing history")
		}
		key = make([]byte, 32)
		if _, err = rand.Read(key); err != nil {
			return nil, err
		}
		wrapped := key
		if codec != nil {
			wrapped, err = codec.Seal(key)
			if err != nil {
				return nil, err
			}
		}
		f, e := os.OpenFile(keyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, e
		}
		_, e = f.Write(wrapped)
		if e == nil {
			e = f.Sync()
		}
		if closeErr := f.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			os.Remove(keyPath)
			return nil, e
		}
	} else if err != nil {
		return nil, err
	} else if codec != nil {
		key, err = codec.Open(key)
		if err != nil {
			return nil, err
		}
	}
	defer clear(key)
	if len(key) != 32 {
		return nil, errors.New("invalid history key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &archive{owner: self, dir: dir, aead: aead, index: sha256.Sum256(key)}, nil
}

func openArchive(root string, self model.ID) (*archive, error) {
	return openArchiveContext(context.Background(), root, self)
}

func openArchiveContext(ctx context.Context, root string, self model.ID) (*archive, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a, err := archiveIdentity(root, self, true)
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(a.dir, "history.db")
	f, err := os.OpenFile(dbPath, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	// Keep SQLite page cache compact on both Windows and Linux so software
	// rendering and local archive fit comfortably inside the <50 MB budget.
	cacheKiB := 768
	if _, err = db.ExecContext(ctx, fmt.Sprintf("PRAGMA cache_size=-%d;\n", cacheKiB)+archiveSchema); err != nil {
		db.Close()
		return nil, err
	}
	if err = migrateArchiveSchema(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	readDB, err := sql.Open("sqlite", sqliteReadOnlyDSN(dbPath))
	if err != nil {
		db.Close()
		return nil, err
	}
	readDB.SetMaxOpenConns(2)
	readDB.SetMaxIdleConns(2)
	if err = readDB.PingContext(ctx); err != nil {
		readDB.Close()
		db.Close()
		return nil, err
	}
	a.db, a.readDB = db, readDB
	a.queue = make(chan record, 512)
	a.wake = make(chan struct{}, 1)
	a.flushReq = make(chan chan error)
	a.done = make(chan struct{})
	a.cursorMirror = make(map[string]wsCursorRecord)
	a.historyWindow = archiveHistoryCoalesce
	a.prefWindow = archivePrefCoalesce
	a.pruneLimit = archiveLimit
	a.pruneEvery = archivePruneBatch
	if err := a.verifyOrBindOwner(self); err != nil {
		clear(a.index[:])
		readDB.Close()
		db.Close()
		return nil, err
	}
	if err := a.readSetting(membershipPrefKey, &a.membership); err != nil {
		clear(a.index[:])
		readDB.Close()
		db.Close()
		return nil, err
	}
	if err := a.loadDeletions(); err != nil {
		clear(a.index[:])
		readDB.Close()
		db.Close()
		return nil, err
	}
	// A missing setting is not consent to remove older history.
	keep := true
	if e := a.readSetting(retentionKey, &keep); e != nil {
		keep = true
	}
	a.keepAll.Store(keep)
	go a.worker()
	return a, nil
}
func (a *archive) verifyOrBindOwner(self model.ID) error {
	var enc []byte
	err := a.db.QueryRow("SELECT v FROM preferences WHERE k='account_owner'").Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		sealed := a.aead.Seal(nil, nil, []byte(self.String()), []byte("account_owner"))
		_, err = a.db.Exec("INSERT INTO preferences(k,v) VALUES('account_owner',?)", sealed)
		return err
	}
	if err != nil {
		return err
	}
	plain, err := a.aead.Open(nil, nil, enc, []byte("account_owner"))
	if err != nil {
		return errors.New("archive owner verification failed")
	}
	owner := string(plain)
	clear(plain)
	if owner != self.String() {
		return errors.New("archive belongs to another account")
	}
	return nil
}
func (a *archive) reader() *sql.DB {
	if a == nil {
		return nil
	}
	if a.readDB != nil {
		return a.readDB
	}
	return a.db
}

// StorageDir returns the exact on-disk directory containing this account's
// encrypted archive files (history.db, history.key, transfer-staging).
func (a *archive) StorageDir() string {
	if a == nil {
		return ""
	}
	return a.dir
}

// SetCloudThread registers this account's dynamic Cloud của tôi thread ID
// (u<sendToMeID> or <sendToMeID>) so retention & breakdown classify it cleanly.
func (a *archive) SetCloudThread(id model.ID) {
	if a == nil {
		return
	}
	raw := strings.TrimPrefix(strings.TrimSpace(id.String()), "u")
	var norm model.ID
	if raw != "" && raw != "0" {
		norm = model.ID("u" + raw)
	}
	a.asyncMu.Lock()
	a.cloudThread = norm
	a.asyncMu.Unlock()
}

func (a *archive) isCloudThread(id model.ID) bool {
	if a == nil || id == "" {
		return false
	}
	a.asyncMu.RLock()
	cloud := a.cloudThread
	a.asyncMu.RUnlock()
	if cloud == "" {
		return false
	}
	raw := strings.TrimPrefix(strings.TrimSpace(id.String()), "u")
	return raw != "" && model.ID("u"+raw) == cloud
}

func (a *archive) classifyThreadKind(id model.ID) int {
	s := strings.TrimSpace(id.String())
	if s == "" {
		return threadKindUnknown
	}
	if a != nil && a.isCloudThread(id) {
		return threadKindCloud
	}
	if strings.HasPrefix(s, "u") {
		return threadKindDirect
	}
	return threadKindGroup
}

func (a *archive) tag(id string) []byte {
	h := hmac.New(sha256.New, a.index[:])
	h.Write([]byte(id))
	return h.Sum(nil)[:16:16]
}

func (a *archive) signalWake() {
	if a == nil || a.wake == nil {
		return
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

func (a *archive) hasPendingAsync() bool {
	a.asyncMu.RLock()
	pending := len(a.pendingPrefs) > 0 || len(a.pendingCursor) > 0
	a.asyncMu.RUnlock()
	return pending
}

func (a *archive) enqueue(r record) {
	a.queueMu.RLock()
	if !a.closed {
		a.queue <- r
	}
	a.queueMu.RUnlock()
}
func (a *archive) Put(id model.ID, m inbox.Message) {
	if m.ID != "" && len(m.Text) <= inbox.MaxBody && len(m.Extra) <= inbox.MaxExtra && !m.Transient {
		if m.ThreadID == "" {
			m.ThreadID = id.String()
		}
		a.enqueue(record{id: id, msg: m, recall: m.Recalled})
	}
}

func (a *archive) PutWithUnread(id model.ID, m inbox.Message, state inbox.UnreadCheckpoint) {
	if id == "" || state.ID != id || m.Transient || len(m.Text) > inbox.MaxBody || len(m.Extra) > inbox.MaxExtra {
		return
	}
	if m.ThreadID == "" {
		m.ThreadID = id.String()
	}
	a.enqueue(record{id: id, msg: m, recall: m.Recalled, unread: &state})
}
func (a *archive) Forget(id model.ID, mid string) {
	if mid != "" {
		a.enqueue(record{id: id, msg: inbox.Message{ID: mid, At: time.Now().UnixMilli()}, recall: true})
	}
}

func (a *archive) SetStatus(id model.ID, mid string, status inbox.DeliveryStatus) {
	if mid != "" && status != inbox.StatusNone {
		a.enqueue(record{id: id, msg: inbox.Message{ID: mid}, status: status})
	}
}

// QueueSetting marshals and seals v immediately in memory (never touching SQLite
// on the caller thread) and schedules a coalesced write in archive.worker().
// Rapid updates to the same key collapse into a single WAL transaction.
func (a *archive) QueueSetting(key string, v any) error {
	if a == nil || a.aead == nil {
		return errors.New("archive unavailable")
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("empty setting key")
	}
	var op pendingPrefOp
	if v == nil {
		op.del = true
	} else {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		op.sealed = a.aead.Seal(nil, nil, raw, []byte(key))
		clear(raw)
	}
	a.queueMu.RLock()
	if a.closed {
		a.queueMu.RUnlock()
		return errors.New("archive closed")
	}
	a.asyncMu.Lock()
	if a.pendingPrefs == nil {
		a.pendingPrefs = make(map[string]pendingPrefOp)
	}
	a.pendingPrefs[key] = op
	a.asyncMu.Unlock()
	a.signalWake()
	a.queueMu.RUnlock()
	return nil
}

// readSettingQueued returns the latest queued/in-flight setting value if present,
// otherwise reads from the dedicated read-only SQLite pool.
func (a *archive) readSettingQueued(key string, dst any) error {
	if a == nil || a.aead == nil {
		return errors.New("archive unavailable")
	}
	a.asyncMu.RLock()
	if op, ok := a.pendingPrefs[key]; ok {
		a.asyncMu.RUnlock()
		if op.del {
			return nil
		}
		raw, err := a.aead.Open(nil, nil, op.sealed, []byte(key))
		if err != nil {
			return err
		}
		defer clear(raw)
		return json.Unmarshal(raw, dst)
	}
	if op, ok := a.flushingPrefs[key]; ok {
		a.asyncMu.RUnlock()
		if op.del {
			return nil
		}
		raw, err := a.aead.Open(nil, nil, op.sealed, []byte(key))
		if err != nil {
			return err
		}
		defer clear(raw)
		return json.Unmarshal(raw, dst)
	}
	a.asyncMu.RUnlock()

	db := a.reader()
	if db == nil {
		return errors.New("archive unavailable")
	}
	var blob []byte
	err := db.QueryRow("SELECT v FROM preferences WHERE k=?", key).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	raw, err := a.aead.Open(nil, nil, blob, []byte(key))
	if err != nil {
		return err
	}
	defer clear(raw)
	return json.Unmarshal(raw, dst)
}

// Flush synchronously commits all currently queued history records, coalesced
// preferences/outbox updates, and WS queue cursors to SQLite.
func (a *archive) Flush() error {
	if a == nil {
		return nil
	}
	a.queueMu.RLock()
	if a.closed {
		a.queueMu.RUnlock()
		<-a.done
		if a.failed.Load() {
			return errors.New("could not save all local messages")
		}
		return nil
	}
	reply := make(chan error, 1)
	a.flushReq <- reply
	a.queueMu.RUnlock()
	return <-reply
}

func (a *archive) worker() {
	defer close(a.done)
	histWin := a.historyWindow
	if histWin <= 0 {
		histWin = archiveHistoryCoalesce
	}
	prefWin := a.prefWindow
	if prefWin <= 0 {
		prefWin = archivePrefCoalesce
	}

	batch := make([]record, 0, 384)
	var prefTimer *time.Timer
	var prefC <-chan time.Time
	stopPrefTimer := func() {
		if prefTimer != nil {
			if !prefTimer.Stop() {
				select {
				case <-prefTimer.C:
				default:
				}
			}
			prefTimer = nil
			prefC = nil
		}
	}
	defer stopPrefTimer()

	runFlush := func(records []record) error {
		stopPrefTimer()
		err := a.flushCombined(records, nil, true)
		if err != nil {
			a.failed.Store(true)
		}
		return err
	}

	drainBuffered := func(records []record) ([]record, bool) {
		for len(records) < cap(records) {
			select {
			case next, ok := <-a.queue:
				if !ok {
					return records, true
				}
				records = append(records, next)
			default:
				return records, false
			}
		}
		return records, false
	}

	flushAllPending := func(records []record) (error, bool) {
		var firstErr error
		closed := false
		flushedOnce := false
		for {
			records, closed = drainBuffered(records)
			if len(records) == 0 {
				if !flushedOnce || a.hasPendingAsync() {
					if err := runFlush(nil); err != nil && firstErr == nil {
						firstErr = err
					}
				}
				return firstErr, closed
			}
			flushedOnce = true
			err := runFlush(records)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			clear(records)
			records = records[:0]
			if err != nil && !closed {
				return firstErr, false
			}
			if !closed && len(a.queue) == 0 && !a.hasPendingAsync() {
				return firstErr, false
			}
		}
	}

	for {
		select {
		case first, ok := <-a.queue:
			if !ok {
				_ = runFlush(nil)
				return
			}
			batch = append(batch, first)
			timer := time.NewTimer(histWin)
			size := len(first.msg.Text) + len(first.msg.Extra)
			var pendingReply chan error
			queueClosed := false
		gather:
			for len(batch) < cap(batch) && size < 256<<10 {
				select {
				case next, ok := <-a.queue:
					if !ok {
						queueClosed = true
						break gather
					}
					batch = append(batch, next)
					size += len(next.msg.Text) + len(next.msg.Extra)
				case reply := <-a.flushReq:
					pendingReply = reply
					break gather
				case <-timer.C:
					break gather
				}
			}
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if pendingReply != nil {
				err, closed := flushAllPending(batch)
				clear(batch)
				batch = batch[:0]
				pendingReply <- err
				if closed {
					return
				}
				continue
			}
			_ = runFlush(batch)
			clear(batch)
			batch = batch[:0]
			if queueClosed {
				_, _ = flushAllPending(batch)
				return
			}

		case <-a.wake:
			if prefC == nil && a.hasPendingAsync() {
				prefTimer = time.NewTimer(prefWin)
				prefC = prefTimer.C
			}

		case <-prefC:
			prefTimer = nil
			prefC = nil
			_ = runFlush(nil)

		case reply := <-a.flushReq:
			err, closed := flushAllPending(batch)
			clear(batch)
			batch = batch[:0]
			reply <- err
			if closed {
				return
			}
		}
	}
}

func (a *archive) flush(batch []record) error {
	return a.flushPage(batch, nil)
}

// The resume point is durable only if the same transaction stores its page.
func (a *archive) flushPage(batch []record, checkpoint *cloudCheckpoint) error {
	return a.flushCombined(batch, checkpoint, false)
}

// coalesceBatch collapses repeated SetStatus records for the same (thread, mid)
// inside a single batch into one highest-rank update while preserving recall order.
func coalesceBatch(batch []record) []record {
	if len(batch) < 2 {
		return batch
	}
	hasStatus := false
	for _, r := range batch {
		if r.status != inbox.StatusNone {
			hasStatus = true
			break
		}
	}
	if !hasStatus {
		return batch
	}
	type statusKey struct {
		id  model.ID
		mid string
	}
	out := make([]record, 0, len(batch))
	lastStatus := make(map[statusKey]int)
	for _, r := range batch {
		k := statusKey{r.id, r.msg.ID}
		if r.status != inbox.StatusNone {
			if idx, ok := lastStatus[k]; ok {
				out[idx].status = inbox.MergeStatus(out[idx].status, r.status)
				continue
			}
			lastStatus[k] = len(out)
			out = append(out, r)
			continue
		}
		delete(lastStatus, k)
		out = append(out, r)
	}
	return out
}

func (a *archive) flushCombined(batch []record, checkpoint *cloudCheckpoint, includeAsync bool) error {
	a.flushMu.Lock()
	defer a.flushMu.Unlock()

	var prefs map[string]pendingPrefOp
	var cursors map[string]wsCursorRecord
	if includeAsync {
		a.asyncMu.Lock()
		if len(a.pendingPrefs) > 0 {
			prefs = a.pendingPrefs
			a.pendingPrefs = nil
			a.flushingPrefs = prefs
		}
		if len(a.pendingCursor) > 0 {
			cursors = a.pendingCursor
			a.pendingCursor = nil
		}
		a.asyncMu.Unlock()
	}

	batch = coalesceBatch(batch)
	if len(batch) == 0 && checkpoint == nil && len(prefs) == 0 && len(cursors) == 0 {
		return nil
	}

	committed := false
	if len(prefs) > 0 || len(cursors) > 0 {
		defer func() {
			a.asyncMu.Lock()
			if len(prefs) > 0 {
				if !committed {
					if a.pendingPrefs == nil {
						a.pendingPrefs = make(map[string]pendingPrefOp, len(prefs))
					}
					for k, op := range prefs {
						if _, newer := a.pendingPrefs[k]; !newer {
							a.pendingPrefs[k] = op
						}
					}
				}
				a.flushingPrefs = nil
			}
			if !committed && len(cursors) > 0 {
				if a.pendingCursor == nil {
					a.pendingCursor = make(map[string]wsCursorRecord, len(cursors))
				}
				for k, cur := range cursors {
					if _, newer := a.pendingCursor[k]; !newer {
						a.pendingCursor[k] = cur
					}
				}
			}
			a.asyncMu.Unlock()
		}()
	}

	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const prefix = "INSERT OR IGNORE INTO history(thread,mid,ts,hidden,kind,body,global_mid) VALUES"
	args := make([]any, 0, 6*64)
	write := func() error {
		if len(args) == 0 {
			return nil
		}
		_, err := tx.Exec(prefix+strings.TrimSuffix(strings.Repeat("(?,?,?,0,?,?,?),", len(args)/6), ","), args...)
		clear(args)
		args = args[:0]
		return err
	}
	// One keyed hash per transaction. References in args must remain valid
	// until Exec returns, including when the next row is a recall.
	h := hmac.New(sha256.New, a.index[:])
	tag := func(id string, dst []byte) {
		h.Reset()
		h.Write([]byte(id))
		var sum [sha256.Size]byte
		copy(dst, h.Sum(sum[:0]))
	}
	indexed := map[model.ID]bool{}
	var suppressed pinSuppressionBatch
	var badges map[model.ID]*inbox.UnreadCheckpoint
	for _, r := range batch {
		if b, ok := a.deletion(r.id); ok {
			if r.msg.ID != "" && r.status == inbox.StatusNone && b.Covers(r.msg.At, r.msg.ID) {
				continue
			}
			if r.unread != nil && b.ID != "" && b.Covers(0, r.unread.Head) {
				r.unread = nil
				if r.msg.ID == "" {
					continue
				}
			}
		}
		if r.unread != nil {
			if badges == nil {
				badges = make(map[model.ID]*inbox.UnreadCheckpoint)
			}
			badges[r.id] = r.unread
			if r.msg.ID == "" {
				continue // a read/clear without a new history row
			}
		}
		aad := make([]byte, 28)
		thread, mid := aad[:12:12], aad[12:]
		tag(r.id.String(), thread)
		tag(r.msg.ID, mid)
		kind := a.classifyThreadKind(r.id)
		if !indexed[r.id] && !r.recall && r.status == inbox.StatusNone {
			indexed[r.id] = true
			seal := a.aead.Seal(nil, nil, []byte(r.id), thread)
			if _, err := tx.Exec("INSERT OR IGNORE INTO thread_keys(thread,identity) VALUES(?,?)", thread, seal); err != nil {
				return err
			}
		}
		if r.status != inbox.StatusNone {
			if err := write(); err != nil {
				return err
			}
			var enc []byte
			err := tx.QueryRow("SELECT body FROM history WHERE thread=? AND mid=? AND hidden=0", thread, mid).Scan(&enc)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if len(enc) == 0 {
				continue
			}
			raw, e := a.aead.Open(nil, nil, enc, aad)
			if e != nil {
				return e
			}
			var m inbox.Message
			e = json.Unmarshal(raw, &m)
			clear(raw)
			if e != nil {
				return e
			}
			merged := inbox.MergeStatus(m.Status, r.status)
			if merged == m.Status {
				continue
			}
			m.Status = merged
			body, e := json.Marshal(m)
			if e != nil {
				return e
			}
			updated := a.aead.Seal(nil, nil, body, aad)
			clear(body)
			if _, err := tx.Exec("UPDATE history SET body=? WHERE thread=? AND mid=? AND hidden=0", updated, thread, mid); err != nil {
				return err
			}
			continue
		}
		if r.recall {
			if err := write(); err != nil {
				return err
			}
			if err := a.suppressBeforeRecall(context.Background(), tx, thread, mid, !r.msg.DeletedForMe, &suppressed); err != nil {
				return err
			}
			hidden := 1
			if r.msg.DeletedForMe {
				hidden = 2
			}
			if _, err := tx.Exec("INSERT INTO history(thread,mid,ts,hidden,kind) VALUES(?,?,?,?,?) ON CONFLICT(thread,mid) DO UPDATE SET hidden=MAX(history.hidden,excluded.hidden),body=NULL", thread, mid, r.msg.At, hidden, kind); err != nil {
				return err
			}
			continue
		}
		body, e := json.Marshal(r.msg)
		if e != nil {
			return e
		}
		enc := a.aead.Seal(nil, nil, body, aad)
		clear(body)
		args = append(args, thread, mid, r.msg.At, kind, enc, a.globalTag(r.msg))
		if len(args) == cap(args) {
			if err := write(); err != nil {
				return err
			}
		}
	}
	if err := write(); err != nil {
		return err
	}
	for id, state := range badges {
		raw, err := json.Marshal(state)
		if err != nil {
			return err
		}
		thread := a.tag(id.String())[:12:12]
		enc := a.aead.Seal(nil, nil, raw, unreadAAD(thread))
		clear(raw)
		if _, err := tx.Exec("INSERT OR REPLACE INTO thread_unread(thread,body) VALUES(?,?)", thread, enc); err != nil {
			return err
		}
	}
	if checkpoint != nil {
		if checkpoint.direct {
			if err := a.reconcileDocumentFallbacks(tx, batch); err != nil {
				return err
			}
		}
		if err := a.writeCheckpoint(tx, *checkpoint); err != nil {
			return err
		}
	}
	for k, op := range prefs {
		if op.del {
			if _, err := tx.Exec("DELETE FROM preferences WHERE k=?", k); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", k, op.sealed); err != nil {
				return err
			}
		}
	}
	for _, cur := range cursors {
		preJSON, err := json.Marshal(cur.preIDs)
		if err != nil {
			return err
		}
		evictInt := 0
		if cur.evict {
			evictInt = 1
		}
		if _, err := tx.Exec(
			"INSERT OR REPLACE INTO ws_queue_cursors(queue_key,last_action_id,pre_ids,evict,updated_at) VALUES(?,?,?,?,?)",
			cur.queueKey, cur.lastActionID, string(preJSON), evictInt, cur.updatedAt,
		); err != nil {
			return err
		}
	}
	a.written += len(batch)
	pruneEvery := a.pruneEvery
	if pruneEvery <= 0 {
		pruneEvery = archivePruneBatch
	}
	if a.written >= pruneEvery && !a.keepAll.Load() {
		a.written = 0
		limit := a.pruneLimit
		if limit <= 0 {
			limit = archiveLimit
		}
		if err = a.pruneHistoryTx(tx, limit); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.publishSuppressedPins(suppressed)
	committed = true
	return nil
}

// backfillThreadKindsTx classifies any legacy or raw-inserted history rows
// whose kind is still threadKindUnknown (0) using thread_keys, so retention
// pruning never misclassifies 1-on-1 DMs or legacy group rows.
func (a *archive) backfillThreadKindsTx(tx *sql.Tx) error {
	var hasUnknown int
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM history WHERE kind=0 LIMIT 1)").Scan(&hasUnknown); err != nil || hasUnknown == 0 {
		return err
	}
	rows, err := tx.Query("SELECT thread, identity FROM thread_keys")
	if err != nil {
		return err
	}
	type pair struct {
		tag  []byte
		kind int
	}
	var updates []pair
	for rows.Next() {
		var tag, encID []byte
		if err = rows.Scan(&tag, &encID); err != nil {
			rows.Close()
			return err
		}
		raw, decErr := a.aead.Open(nil, nil, encID, tag)
		if decErr != nil {
			continue
		}
		id := model.ID(raw)
		clear(raw)
		if !hmac.Equal(a.tag(id.String())[:12], tag) {
			continue
		}
		if k := a.classifyThreadKind(id); k != threadKindUnknown {
			updates = append(updates, pair{tag: slices.Clone(tag), kind: k})
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, u := range updates {
		if _, err = tx.Exec("UPDATE history SET kind=? WHERE thread=? AND kind=0", u.kind, u.tag); err != nil {
			return err
		}
	}
	return nil
}

// pruneHistoryTx enforces archiveLimit when keepAll is false.
// It ONLY prunes oldest non-hidden rows belonging to cloud-backed group threads
// (kind == threadKindGroup AND hidden == 0). It NEVER prunes 1-on-1 DM threads,
// Cloud của tôi, phone imports, unclassified rows, or recall tombstones.
func (a *archive) pruneHistoryTx(tx *sql.Tx, limit int) error {
	if limit <= 0 {
		return nil
	}
	if err := a.backfillThreadKindsTx(tx); err != nil {
		return err
	}
	var activeCount int
	if err := tx.QueryRow("SELECT count(*) FROM history WHERE hidden=0 AND kind<>?", threadKindPhoneGroup).Scan(&activeCount); err != nil {
		return err
	}
	if activeCount <= limit {
		return nil
	}
	// A user can opt in after years of history. Bound each writer
	// transaction even when there is a large backlog.
	excess := min(activeCount-limit, 4*archivePruneBatch)
	_, err := tx.Exec(
		"DELETE FROM history WHERE seq IN (SELECT seq FROM history WHERE hidden=0 AND kind=? ORDER BY seq ASC LIMIT ?)",
		threadKindGroup, excess,
	)
	if err != nil {
		return err
	}
	_, err = tx.Exec("DELETE FROM thread_unread WHERE NOT EXISTS (SELECT 1 FROM history WHERE history.thread=thread_unread.thread AND hidden=0)")
	return err
}

func (a *archive) drain() {
	a.queueMu.Lock()
	if !a.closed {
		a.closed = true
		close(a.queue)
	}
	a.queueMu.Unlock()
	<-a.done
}

func (a *archive) Close() error {
	return a.close()
}

func (a *archive) close() error {
	a.drain()
	if !a.closedDB.CompareAndSwap(false, true) {
		return nil
	}
	var firstErr error
	if a.readDB != nil {
		if err := a.readDB.Close(); err != nil {
			firstErr = err
		}
	}
	if a.db != nil {
		a.flushMu.Lock()
		_, _ = a.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
		a.flushMu.Unlock()
		if err := a.db.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	clear(a.index[:])
	if firstErr != nil {
		return firstErr
	}
	if a.failed.Load() {
		return errors.New("could not save all local messages")
	}
	return nil
}

func (a *archive) page(ctx context.Context, id model.ID, before inbox.Message) ([]inbox.Message, error) {
	return a.window(ctx, id, before, false)
}

// A timestamp and the indexed message tag are a unique, stable page boundary,
// even when hundreds of messages arrived in the same millisecond.
func (a *archive) window(ctx context.Context, id model.ID, before inbox.Message, newer bool) ([]inbox.Message, error) {
	return a.windowLimit(ctx, id, before, newer, 32)
}

func (a *archive) windowLimit(ctx context.Context, id model.ID, before inbox.Message, newer bool, limit int) ([]inbox.Message, error) {
	if limit <= 0 {
		return nil, nil
	}
	var out []inbox.Message
	remaining := limit
	for remaining > 0 {
		take := remaining
		if out != nil {
			// A missing slot at the end of a visible page must not trigger
			// one query per filtered row. Advance in full index ranges.
			take = max(remaining, inbox.MaxPage)
		}
		page, err := a.physicalWindow(ctx, id, before, newer, take)
		if err != nil {
			return nil, err
		}
		if len(page) == 0 {
			break
		}
		// The SQL cursor must advance past *physical* rows, including a
		// whole run of hidden command envelopes. Keep visible page size
		// and order stable when scrolling in either direction.
		end := page[len(page)-1]
		shortPage := len(page) < take
		if end.ID == "" || end.ID == before.ID && end.At == before.At {
			return nil, errors.New("invalid history page boundary")
		}
		before = end
		page = slices.DeleteFunc(page, func(m inbox.Message) bool { return a.hiddenHistoryRow(id, m) })
		page = page[:min(remaining, len(page))]
		if out == nil {
			out = page
		} else {
			out = append(out, page...)
		}
		remaining = limit - len(out)
		if shortPage {
			break
		}
	}
	if newer {
		slices.Reverse(out)
	}
	return out, nil
}

func (a *archive) physicalWindow(ctx context.Context, id model.ID, before inbox.Message, newer bool, limit int) ([]inbox.Message, error) {
	return a.physicalWindowInRange(ctx, id, before, newer, limit, 0, 0)
}

// Calendar searches can seek directly to the requested range using the
// existing (thread, ts, mid) index, including all ties on both dates.
func (a *archive) physicalWindowInRange(ctx context.Context, id model.ID, before inbox.Message, newer bool, limit int, startMS, endMS int64) ([]inbox.Message, error) {
	thread := a.tag(id.String())[:12:12]
	q := "SELECT mid,body FROM history WHERE thread=? AND hidden=0"
	args := []any{thread}
	op, order := "<", "DESC"
	if newer {
		op, order = ">", "ASC"
	}
	if before.ID != "" {
		q += " AND (ts,mid)" + op + "(?,?)"
		args = append(args, before.At, a.tag(before.ID))
	}
	if startMS > 0 {
		q += " AND ts>=?"
		args = append(args, startMS)
	}
	if endMS > 0 {
		q += " AND ts<=?"
		args = append(args, endMS)
	}
	args = append(args, limit)
	rows, err := a.reader().QueryContext(ctx, q+" ORDER BY ts "+order+",mid "+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]inbox.Message, 0, limit)
	for rows.Next() {
		var mid, enc []byte
		if err = rows.Scan(&mid, &enc); err != nil {
			return nil, err
		}
		raw, e := a.aead.Open(nil, nil, enc, append(thread, mid...))
		if e != nil {
			return nil, e
		}
		var m inbox.Message
		e = json.Unmarshal(raw, &m)
		clear(raw)
		if e != nil {
			return nil, e
		}
		if m.ThreadID == "" {
			m.ThreadID = id.String()
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// A tombstone wins even if an old history response arrives after a recall.
func (a *archive) globalTag(m inbox.Message) []byte {
	if m.GlobalID == "" || m.GlobalID == m.ID || m.GlobalID == "0" || len(m.GlobalID) > 128 {
		return nil
	}
	return a.tag(m.GlobalID)
}

func (a *archive) redact(ctx context.Context, id model.ID, list []inbox.Message) error {
	return a.inspectHistory(ctx, id, list, nil)
}

// The in-memory recent-ID window is bounded and resets at login. For an
// interrupted F5 run also check committed original IDs before counting new
// arrivals. A global-ID tombstone still wins, but a global-ID collision with
// another message's original ID must not hide a legitimate new arrival.
func (a *archive) inspectHistory(ctx context.Context, id model.ID, list []inbox.Message, stored map[string]bool) error {
	if len(list) == 0 {
		return nil
	}
	args := make([]any, 1, 1+2*len(list))
	args[0] = a.tag(id.String())[:12:12]
	type match struct {
		index    int
		original bool
	}
	lookup := make(map[string][]match, len(list))
	q := "SELECT mid,hidden FROM history WHERE thread=? AND "
	if stored == nil {
		q += "hidden<>0 AND "
	}
	add := func(tag []byte, i int, original bool) {
		args = append(args, tag)
		lookup[string(tag)] = append(lookup[string(tag)], match{i, original})
	}
	cut, hasCut := a.deletion(id)
	for i, m := range list {
		if hasCut && cut.Covers(m.At, m.ID) {
			list[i].Recall()
			list[i].DeletedForMe = true
		}
		add(a.tag(m.ID), i, true)
		if tag := a.globalTag(m); tag != nil {
			add(tag, i, false)
		}
	}
	q += "mid IN (?" + strings.Repeat(",?", len(args)-2) + ")"
	rows, e := a.reader().QueryContext(ctx, q, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var mid []byte
		var hidden int
		if e = rows.Scan(&mid, &hidden); e != nil {
			return e
		}
		for _, hit := range lookup[string(mid)] {
			if hidden == 2 && !hit.original {
				continue
			}
			if hidden != 0 {
				list[hit.index].Recall()
				if hidden == 2 {
					list[hit.index].DeletedForMe = true
				}
			} else if stored != nil && hit.original {
				stored[list[hit.index].ID] = true
			}
		}
	}
	return rows.Err()
}

type accountPrefs struct {
	Audio      audioChoices
	Drafts     map[model.ID]string
	DraftMarks map[model.ID]string `json:",omitempty"`
	Pins       map[model.ID]bool
	PinOrder   []model.ID `json:",omitempty"`
	Selected   model.ID
	Dark       bool
}

func (a *archive) prefs() (accountPrefs, error) {
	var p accountPrefs
	err := a.readSettingQueued("desktop", &p)
	return p, err
}

func (a *archive) savePrefs(p accountPrefs) error {
	return a.QueueSetting("desktop", p)
}

func isDecimalMID(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func trimZeroMID(s string) string {
	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0"
	}
	return s
}

func compareMID(a, b string) int {
	if isDecimalMID(a) && isDecimalMID(b) {
		na, nb := trimZeroMID(a), trimZeroMID(b)
		if len(na) != len(nb) {
			if len(na) < len(nb) {
				return -1
			}
			return 1
		}
		return strings.Compare(na, nb)
	}
	return strings.Compare(a, b)
}

func midPlusOne(s string) (string, bool) {
	if !isDecimalMID(s) {
		return "", false
	}
	b := []byte(trimZeroMID(s))
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] < '9' {
			b[i]++
			return string(b), true
		}
		b[i] = '0'
	}
	return "1" + string(b), true
}

func segmentsOverlapOrAdjacent(prev, cur cloudSegment) bool {
	if compareMID(cur.StartMID, prev.EndMID) <= 0 {
		return true
	}
	if next, ok := midPlusOne(prev.EndMID); ok && isDecimalMID(cur.StartMID) && compareMID(cur.StartMID, next) <= 0 {
		return true
	}
	return false
}

func mergeCloudSegments(segs []cloudSegment) []cloudSegment {
	if len(segs) <= 1 {
		return segs
	}
	slices.SortFunc(segs, func(a, b cloudSegment) int {
		if c := compareMID(a.StartMID, b.StartMID); c != 0 {
			return c
		}
		return compareMID(a.EndMID, b.EndMID)
	})
	merged := make([]cloudSegment, 0, len(segs))
	for _, cur := range segs {
		if len(merged) == 0 {
			merged = append(merged, cur)
			continue
		}
		last := &merged[len(merged)-1]
		if segmentsOverlapOrAdjacent(*last, cur) {
			if compareMID(cur.EndMID, last.EndMID) > 0 {
				last.EndMID = cur.EndMID
			}
			last.IsOld = last.IsOld || cur.IsOld
			if cur.UpdatedAt > last.UpdatedAt {
				last.UpdatedAt = cur.UpdatedAt
			}
			continue
		}
		merged = append(merged, cur)
	}
	return merged
}

func normalizeCloudSegmentThread(thread model.ID) string {
	s := strings.TrimSpace(thread.String())
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "g") {
		return strings.TrimSpace(thread.StripGroupPrefix())
	}
	return s
}

// CloudSegments returns all verified cloud history segments for thread, ordered
// from oldest (lowest StartMID) to newest (highest StartMID).
func (a *archive) CloudSegments(thread model.ID) ([]cloudSegment, error) {
	if a == nil || a.reader() == nil {
		return nil, errors.New("archive unavailable")
	}
	norm := normalizeCloudSegmentThread(thread)
	if norm == "" {
		return nil, errors.New("invalid thread")
	}
	tag := a.tag(norm)[:12:12]
	rows, err := a.reader().Query("SELECT start_mid, end_mid, is_old, updated_at FROM cloud_segments WHERE thread=?", tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cloudSegment
	for rows.Next() {
		var seg cloudSegment
		var isOld int
		if err = rows.Scan(&seg.StartMID, &seg.EndMID, &isOld, &seg.UpdatedAt); err != nil {
			return nil, err
		}
		seg.IsOld = isOld != 0
		out = append(out, seg)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(x, y cloudSegment) int {
		if c := compareMID(x.StartMID, y.StartMID); c != 0 {
			return c
		}
		return compareMID(x.EndMID, y.EndMID)
	})
	return out, nil
}

// UpsertCloudSegment inserts seg for thread and merges any overlapping or
// adjacent ranges atomically inside a single SQLite transaction.
func (a *archive) UpsertCloudSegment(thread model.ID, seg cloudSegment) error {
	if a == nil || a.db == nil {
		return errors.New("archive unavailable")
	}
	norm := normalizeCloudSegmentThread(thread)
	if norm == "" {
		return errors.New("invalid thread")
	}
	seg.StartMID = strings.TrimSpace(seg.StartMID)
	seg.EndMID = strings.TrimSpace(seg.EndMID)
	if seg.StartMID == "" {
		seg.StartMID = seg.EndMID
	}
	if seg.EndMID == "" {
		seg.EndMID = seg.StartMID
	}
	if seg.StartMID == "" || seg.EndMID == "" {
		return errors.New("invalid cloud segment range")
	}
	if compareMID(seg.StartMID, seg.EndMID) > 0 {
		seg.StartMID, seg.EndMID = seg.EndMID, seg.StartMID
	}
	if seg.UpdatedAt <= 0 {
		seg.UpdatedAt = time.Now().UnixMilli()
	}

	tag := a.tag(norm)[:12:12]
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.Query("SELECT start_mid, end_mid, is_old, updated_at FROM cloud_segments WHERE thread=?", tag)
	if err != nil {
		return err
	}
	var all []cloudSegment
	for rows.Next() {
		var s cloudSegment
		var isOld int
		if err = rows.Scan(&s.StartMID, &s.EndMID, &isOld, &s.UpdatedAt); err != nil {
			rows.Close()
			return err
		}
		s.IsOld = isOld != 0
		all = append(all, s)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	all = append(all, seg)
	merged := mergeCloudSegments(all)

	if _, err = tx.Exec("DELETE FROM cloud_segments WHERE thread=?", tag); err != nil {
		return err
	}
	for _, s := range merged {
		isOld := 0
		if s.IsOld {
			isOld = 1
		}
		if _, err = tx.Exec(
			"INSERT INTO cloud_segments(thread,start_mid,end_mid,is_old,updated_at) VALUES(?,?,?,?,?)",
			tag, s.StartMID, s.EndMID, isOld, s.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ClearCloudSegments deletes persisted cloud segments for thread (or all
// threads when thread is empty). Local history rows are untouched.
func (a *archive) ClearCloudSegments(thread model.ID) error {
	if a == nil || a.db == nil {
		return errors.New("archive unavailable")
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	norm := normalizeCloudSegmentThread(thread)
	if norm == "" {
		_, err := a.db.Exec("DELETE FROM cloud_segments")
		return err
	}
	tag := a.tag(norm)[:12:12]
	_, err := a.db.Exec("DELETE FROM cloud_segments WHERE thread=?", tag)
	return err
}

// MarkCloudEvicted invalidates verified cloud segments for thread (or all
// threads when thread is empty) after a WS queue overflow / eviction event,
// forcing the next open/scroll to re-verify against /api/cm/getrecentv2.
func (a *archive) MarkCloudEvicted(thread model.ID) error {
	return a.ClearCloudSegments(thread)
}

// LoadWSQueueCursor returns the latest persisted or in-memory WS queue cursor
// for queueKey (e.g. "510_0", "511_0", "603_0").
func (a *archive) LoadWSQueueCursor(queueKey string) (lastActionID string, preIDs []string, ok bool) {
	if a == nil {
		return "", nil, false
	}
	queueKey = strings.TrimSpace(queueKey)
	if queueKey == "" {
		return "", nil, false
	}
	a.asyncMu.RLock()
	if cur, found := a.cursorMirror[queueKey]; found {
		a.asyncMu.RUnlock()
		return cur.lastActionID, slices.Clone(cur.preIDs), true
	}
	a.asyncMu.RUnlock()

	db := a.reader()
	if db == nil {
		return "", nil, false
	}
	var rawPre string
	var evictInt int
	var updatedAt int64
	err := db.QueryRow(
		"SELECT last_action_id, pre_ids, evict, updated_at FROM ws_queue_cursors WHERE queue_key=?",
		queueKey,
	).Scan(&lastActionID, &rawPre, &evictInt, &updatedAt)
	if err != nil {
		return "", nil, false
	}
	var ids []string
	if rawPre != "" {
		_ = json.Unmarshal([]byte(rawPre), &ids)
	}
	if ids == nil {
		ids = []string{}
	}
	a.asyncMu.Lock()
	if existing, found := a.cursorMirror[queueKey]; found {
		a.asyncMu.Unlock()
		return existing.lastActionID, slices.Clone(existing.preIDs), true
	}
	if a.cursorMirror == nil {
		a.cursorMirror = make(map[string]wsCursorRecord)
	}
	a.cursorMirror[queueKey] = wsCursorRecord{
		queueKey:     queueKey,
		lastActionID: lastActionID,
		preIDs:       slices.Clone(ids),
		evict:        evictInt != 0,
		updatedAt:    updatedAt,
	}
	a.asyncMu.Unlock()
	return lastActionID, ids, true
}

// WSQueueCursorEvicted reports whether the latest cursor for queueKey was
// marked evicted (queueStatus[q].evict == 1).
func (a *archive) WSQueueCursorEvicted(queueKey string) bool {
	if a == nil {
		return false
	}
	queueKey = strings.TrimSpace(queueKey)
	if queueKey == "" {
		return false
	}
	a.asyncMu.RLock()
	if cur, found := a.cursorMirror[queueKey]; found {
		a.asyncMu.RUnlock()
		return cur.evict
	}
	a.asyncMu.RUnlock()

	db := a.reader()
	if db == nil {
		return false
	}
	var evictInt int
	if err := db.QueryRow("SELECT evict FROM ws_queue_cursors WHERE queue_key=?", queueKey).Scan(&evictInt); err != nil {
		return false
	}
	return evictInt != 0
}

// SaveWSQueueCursor updates the immediate in-memory mirror and schedules an
// async coalesced write into ws_queue_cursors.
func (a *archive) SaveWSQueueCursor(queueKey, lastActionID string, preIDs []string, evict bool) {
	if a == nil {
		return
	}
	queueKey = strings.TrimSpace(queueKey)
	if queueKey == "" {
		return
	}
	cloned := slices.Clone(preIDs)
	if cloned == nil {
		cloned = []string{}
	}
	rec := wsCursorRecord{
		queueKey:     queueKey,
		lastActionID: lastActionID,
		preIDs:       cloned,
		evict:        evict,
		updatedAt:    time.Now().UnixMilli(),
	}
	a.queueMu.RLock()
	a.asyncMu.Lock()
	if a.cursorMirror == nil {
		a.cursorMirror = make(map[string]wsCursorRecord)
	}
	a.cursorMirror[queueKey] = rec
	if !a.closed {
		if a.pendingCursor == nil {
			a.pendingCursor = make(map[string]wsCursorRecord)
		}
		a.pendingCursor[queueKey] = rec
		a.signalWake()
	}
	a.asyncMu.Unlock()
	a.queueMu.RUnlock()
}

// removeArchiveFiles deletes only the per-account encrypted archive files in dir
// without touching sibling account directories.
func removeArchiveFiles(dir string) error {
	if dir == "" {
		return nil
	}
	var firstErr error
	for _, name := range []string{"history.key", "history.db", "history.db-wal", "history.db-shm"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
