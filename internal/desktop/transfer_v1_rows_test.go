package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const v1TestLegacy = "CREATE TABLE threads(ownerId INTEGER, ownerType INTEGER, ts INTEGER);" +
	"CREATE TABLE chats(sequenseId INTEGER, ownerId INTEGER, ownerType INTEGER, userId INTEGER, fromId INTEGER, fromName TEXT, globalMsgId TEXT, cliMsgId INTEGER, msg TEXT, type TEXT, ts INTEGER, ttl INTEGER, attach TEXT);"

const v1TestContent = "CREATE TABLE ChatContent(SenderId INTEGER,GlbMsgId TEXT,CliMsgId INTEGER,MsgContent TEXT,MsgType INTEGER,TimeStamp INTEGER,TTL INTEGER,MsgStatus INTEGER,BinNet BLOB);"

func v1TestDatabase(t *testing.T, path, script string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(script); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestV1RowsLegacyOwnerAndReadOnly(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "opened.sqlite")
	v1TestDatabase(t, path, v1TestLegacy+
		"INSERT INTO threads VALUES(101,0,17),(101,1,19),(101,1,20);"+
		"INSERT INTO chats VALUES"+
		"(1,101,0,42,42,'me','9223372036854775809',9007199254740993,'hello','webchat',1000,0,'{}'),"+
		"(2,101,1,42,71,'Sender','802',12,'photo','chat.photo',1001,0,'{"+
		"\"attach\":{\"href\":\"https://photo.zadn.vn/a.jpg\",\"thumb\":\"https://photo.zadn.vn/a_t.jpg\",\"params\":{\"hd\":\"https://photo.zadn.vn/hd.jpg\"}},"+
		"\"mentions\":[{\"uid\":9007199254740993,\"pos\":0,\"len\":2}],\"quote\":{\"ownerId\":82,\"globalMsgId\":\"988\",\"msg\":\"dispatch\",\"ts\":\"1234\"}}'),"+
		"(3,101,1,42,42,'','803',13,'gone','webchat',1002,300,'{}'),"+
		"(4,101,0,42,42,'','804',14,'skip','chat.webcontent',1003,0,'{}'),"+
		"(5,101,1,42,71,'','805',NULL,'skip','webchat',1004,0,'{}');")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	ids, err := listV1Owners(ctx, path, 0)
	if err != nil || !slices.Equal(ids, []model.ID{"g101", "u101"}) {
		t.Fatalf("owners=%v err=%v", ids, err)
	}
	var got []TransferMessageEntry
	err = readV1Rows(ctx, path, 0, "42", nil, func(batch []TransferMessageEntry) error {
		got = append(got, batch...)
		return nil
	})
	if err != nil || len(got) != 3 {
		t.Fatalf("got %d messages, err=%v", len(got), err)
	}
	m := got[0].Message
	if got[0].ThreadID != "u101" || m.ThreadID != "u101" || m.UID != "42" || !m.Self ||
		m.ID != "9223372036854775809" || m.ClientID != "9007199254740993" || m.Text != "hello" || m.Status == inbox.StatusSeen {
		t.Fatal("outbound message was misbound or lost precision")
	}
	m = got[1].Message
	x := m.Details()
	if got[1].ThreadID != "g101" || m.UID != "71" || m.Self || m.Sender != "Sender" ||
		m.Card().HDURL != "https://photo.zadn.vn/hd.jpg" || m.Thumb != "https://photo.zadn.vn/a_t.jpg" ||
		x.Quote == nil || x.Quote.OwnerID != "82" || x.Quote.TS != 1234 || len(x.Mentions) != 1 || x.Mentions[0].UID != "9007199254740993" {
		t.Fatal("lost group, attachment, mention or quote")
	}
	if got[2].TTL != 300 || !got[2].Message.Transient || got[2].Message.Text != "" {
		t.Fatal("temporary content escaped into a durable row")
	}
	after, err := os.ReadFile(path)
	files, dirErr := os.ReadDir(root)
	if err != nil || dirErr != nil || len(files) != 1 || !bytes.Equal(before, after) {
		t.Fatal("read-only import changed the source or left sidecars")
	}
	err = readV1Rows(ctx, path, 0, "99", nil, func([]TransferMessageEntry) error { t.Fatal("wrong account delivered data"); return nil })
	if !errors.Is(err, ErrTransferAccountMismatch) {
		t.Fatalf("account mismatch: %v", err)
	}
}

func TestV1RowsPerConversationAndBinNet(t *testing.T) {
	dir := t.TempDir()
	v1TestDatabase(t, filepath.Join(dir, "group_111.db"), v1TestContent+
		"INSERT INTO ChatContent VALUES "+
		"(42,'800',11,'out',0,3000,0,3,NULL),"+
		"(88,'801',12,'picture',3,3000,0,3,X'0a'),"+
		"(89,'802',13,'text',0,3000,0,3,NULL),"+
		"(88,'803',14,'sticker',10,3000,0,3,X'0b'),"+
		"(88,'804',15,'hidden',6,3000,60,3,X'0c'),"+
		"(88,'805',16,'withdraw',36,3000,0,3,X'0d'),"+
		"(88,'806',17,'unsupported',20,3000,0,3,X'0e'),"+
		"(88,'807',18,'unsent',0,3000,0,0,NULL),"+
		"(88,'808',0,'invalid client',0,3000,0,2,NULL),"+
		"(88,'809',NULL,'invalid client',0,3000,0,2,NULL);")
	v1TestDatabase(t, filepath.Join(dir, "111.db"), v1TestContent+"INSERT INTO ChatContent VALUES(42,'901',19,'dm',0,5000,0,1,NULL);")
	ctx := t.Context()
	ids, err := listV1Owners(ctx, dir, 1)
	if err != nil || !slices.Equal(ids, []model.ID{"g111", "u111"}) {
		t.Fatalf("owner namespaces: %v, %v", ids, err)
	}
	parsed := 0
	parse := func(ctx context.Context, raw [][]byte) ([]json.RawMessage, error) {
		parsed++
		if len(raw) != 3 || !bytes.Equal(raw[0], []byte{10}) || !bytes.Equal(raw[1], []byte{11}) || !bytes.Equal(raw[2], []byte{13}) {
			t.Fatal("blob order changed or a filtered row reached the parser")
		}
		return []json.RawMessage{
			[]byte("{\"attachs\":[{\"catId\":17,\"href\":\"https://photo.zadn.vn/1.jpg\"}]}"),
			[]byte("{\"attachs\":[{\"catId\":18,\"id\":11}]}"),
			[]byte("{\"attachs\":[{\"globalMsgId\":\"800\"}]}"),
		}, nil
	}
	var entries []TransferMessageEntry
	err = readV1Rows(ctx, dir, 1, "42", parse, func(rows []TransferMessageEntry) error {
		entries = append(entries, rows...)
		return nil
	})
	if err != nil || len(entries) != 7 || parsed != 1 {
		t.Fatalf("received %d, parsed %d times, err=%v", len(entries), parsed, err)
	}
	if entries[0].ThreadID != "g111" || !entries[0].Message.Self || entries[6].ThreadID != "u111" || !entries[6].Message.Self {
		t.Fatal("outbound sender incorrectly became a thread")
	}
	if entries[1].Message.Card().URL != "https://photo.zadn.vn/1.jpg" || strings.Contains(entries[1].Message.Extra, "catId") ||
		entries[2].Message.Text != "text" || !strings.Contains(entries[3].Message.Extra, "catId") || entries[4].TTL != 60 ||
		!entries[5].Message.Recalled || entries[5].Message.ID != "800" {
		t.Fatal("misaligned attachment, sticker, TTL or recall")
	}
}

func TestV1RowsStreamingCancellationAndCallbackErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "271.db")
	v1TestDatabase(t, path, v1TestContent+
		"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<555) "+
		"INSERT INTO ChatContent SELECT 106,CAST(i AS TEXT),i,'text',0,1000,0,1,NULL FROM n;")
	ctx := t.Context()
	total, maxRows := 0, 0
	var seen = map[string]bool{}
	err := readV1Rows(ctx, path, 1, "42", nil, func(batch []TransferMessageEntry) error {
		maxRows = max(maxRows, len(batch))
		total += len(batch)
		for _, row := range batch {
			if seen[row.Message.ID] {
				t.Fatal("duplicate row")
			}
			seen[row.Message.ID] = true
		}
		return nil
	})
	if err != nil || total != 555 || maxRows > 256 || maxRows < 1 {
		t.Fatalf("same timestamp rows total=%d max=%d err=%v", total, maxRows, err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	calls := 0
	err = readV1Rows(cancelCtx, path, 1, "42", nil, func([]TransferMessageEntry) error {
		calls++
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("cancellation ignored, calls=%d err=%v", calls, err)
	}
	if _, err := listV1Owners(cancelCtx, path, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled listing succeeded")
	}
	sentinel := errors.New("stop import")
	err = readV1Rows(ctx, path, 1, "42", nil, func([]TransferMessageEntry) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatal("emit error lost")
	}
}

func TestV1RowsRejectMalformedSource(t *testing.T) {
	for _, name := range []string{"unknown", "view", "short", "whole-page", "bad-name", "uncheckpointed", "symlink"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "114.db")
			switch name {
			case "unknown":
				v1TestDatabase(t, path, "CREATE TABLE wrong (x INTEGER);")
			case "view":
				v1TestDatabase(t, path, "CREATE VIEW ChatContent AS SELECT 1 AS SenderId;")
			case "short", "whole-page":
				v1TestDatabase(t, path, v1TestContent)
				n := int64(513)
				if name == "whole-page" {
					n = 4096
				}
				if err := os.Truncate(path, n); err != nil {
					t.Fatal(err)
				}
			case "bad-name":
				v1TestDatabase(t, filepath.Join(dir, "unexpected.db"), v1TestContent)
			case "uncheckpointed":
				v1TestDatabase(t, path, v1TestContent)
				if err := os.WriteFile(path+"-wal", []byte("wal"), 0600); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := filepath.Join(t.TempDir(), "original.db")
				v1TestDatabase(t, target, v1TestContent)
				if err := os.Symlink(target, path); err != nil {
					t.Skipf("symlink creation unavailable: %v", err)
				}
			}
			if _, err := listV1Owners(t.Context(), dir, 1); err == nil {
				t.Fatal("listed an invalid database")
			}
			err := readV1Rows(t.Context(), dir, 1, "42", nil, func([]TransferMessageEntry) error { t.Fatal("emitted invalid source"); return nil })
			if err == nil {
				t.Fatal("invalid input reported success")
			}
		})
	}
}

func TestV1RowsInvalidParsedBatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "12.db")
	v1TestDatabase(t, path, v1TestContent+"INSERT INTO ChatContent VALUES(12,'101',13,'x',3,1000,0,1,X'0102');")
	for i, parse := range []func(context.Context, [][]byte) ([]json.RawMessage, error){
		nil,
		func(context.Context, [][]byte) ([]json.RawMessage, error) { return nil, nil },
		func(context.Context, [][]byte) ([]json.RawMessage, error) { return []json.RawMessage{nil}, nil },
		func(context.Context, [][]byte) ([]json.RawMessage, error) {
			return []json.RawMessage{[]byte("  ")}, nil
		},
		func(context.Context, [][]byte) ([]json.RawMessage, error) {
			return []json.RawMessage{[]byte("[0]")}, nil
		},
		func(context.Context, [][]byte) ([]json.RawMessage, error) { return nil, errors.New("native error") },
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			err := readV1Rows(t.Context(), path, 1, "42", parse, func([]TransferMessageEntry) error { t.Fatal("emitted invalid rows"); return nil })
			if err == nil {
				t.Fatal("reported success without a matching parser result")
			}
		})
	}
}

func TestV1RowsPrivateContentAndSourceFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "11.db")
	v1TestDatabase(t, path, v1TestContent+
		"ALTER TABLE ChatContent ADD COLUMN IsE2EE INTEGER;"+
		"INSERT INTO ChatContent VALUES "+
		"(11,'341',21,'private',3,901,0,1,X'0101',1),"+
		"(11,'342',22,'expiring',3,902,300,1,X'0102',NULL),"+
		"(11,'343',23,'metadata only',3,903,0,1,X'0103',0),"+
		"(11,'344',24,'picture',3,904,0,1,X'0104',0);")
	var out []TransferMessageEntry
	err := readV1Rows(t.Context(), path, 1, "42", func(_ context.Context, blobs [][]byte) ([]json.RawMessage, error) {
		if len(blobs) != 2 || !bytes.Equal(blobs[0], []byte{1, 3}) || !bytes.Equal(blobs[1], []byte{1, 4}) {
			t.Fatal("private SQLite payload sent to attachment parser")
		}
		return []json.RawMessage{
			[]byte("{\"isE2EE\":true,\"attachs\":[{\"href\":\"https://photo.zadn.vn/private.jpg\"}]}"),
			[]byte("{\"content\":{\"href\":\"https://photo.zadn.vn/unrelated.jpg\"},\"attachs\":[{\"href\":\"https://photo.zadn.vn/selected.jpg\"}]}"),
		}, nil
	}, func(batch []TransferMessageEntry) error {
		out = append(out, batch...)
		return nil
	})
	if err != nil || len(out) != 4 || !out[0].IsE2EE || out[1].TTL != 300 || !out[2].IsE2EE {
		t.Fatalf("missing privacy classification: %d rows, err=%v", len(out), err)
	}
	for _, entry := range out[:3] {
		m := entry.Message
		if !m.Transient || m.Text != "" || m.Extra != "" || m.Thumb != "" || m.Quote != "" {
			t.Fatal("private content exposed")
		}
	}
	m := out[3].Message
	if m.Thumb != "https://photo.zadn.vn/selected.jpg" || m.Card().URL != "https://photo.zadn.vn/selected.jpg" || strings.Contains(m.Extra, "unrelated") {
		t.Fatal("unrelated parser content overrode the selected attachment")
	}
}

func TestV1RowsBatchByteBudget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "168.db")
	v1TestDatabase(t, path, v1TestContent+
		"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<12) "+
		"INSERT INTO ChatContent SELECT 168,CAST(i AS TEXT),i,'',3,2000,0,1,zeroblob(475000) FROM n;")
	seen, calls := 0, 0
	err := readV1Rows(t.Context(), path, 1, "42", func(_ context.Context, blobs [][]byte) ([]json.RawMessage, error) {
		size := 0
		for _, b := range blobs {
			size += len(b)
		}
		if size > 4<<20 {
			t.Fatal("parser input exceeded byte limit")
		}
		calls++
		results := make([]json.RawMessage, len(blobs))
		for i := range results {
			results[i] = []byte("{}")
		}
		return results, nil
	}, func(batch []TransferMessageEntry) error {
		seen += len(batch)
		return nil
	})
	if err != nil || calls < 2 || seen != 12 {
		t.Fatalf("calls=%d rows=%d err=%v", calls, seen, err)
	}
}

func TestV1RowsExplicitBinNetFailureKeepsSlot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "32.db")
	v1TestDatabase(t, path, v1TestContent+
		"INSERT INTO ChatContent VALUES "+
		"(32,'201',1,'first',3,3000,0,1,X'01'),"+
		"(32,'202',2,'text',0,3000,0,1,NULL),"+
		"(32,'203',3,'never display',3,3000,0,1,X'02'),"+
		"(32,'204',4,'last',3,3000,0,1,X'03');")
	var got []TransferMessageEntry
	err := readV1Rows(t.Context(), path, 1, "42", func(_ context.Context, blobs [][]byte) ([]json.RawMessage, error) {
		if len(blobs) != 3 {
			t.Fatal("unexpected blob count")
		}
		return []json.RawMessage{
			[]byte("{\"attachs\":[{\"href\":\"https://photo.zadn.vn/first.jpg\"}]}"),
			[]byte("null"),
			[]byte("{\"attachs\":[{\"href\":\"https://photo.zadn.vn/last.jpg\"}]}"),
		}, nil
	}, func(entries []TransferMessageEntry) error {
		got = append(got, entries...)
		return nil
	})
	if err != nil || len(got) != 4 {
		t.Fatalf("emitted=%d err=%v", len(got), err)
	}
	if got[0].Message.Card().URL != "https://photo.zadn.vn/first.jpg" || got[1].Message.Text != "text" ||
		!got[2].skippedV1 || got[2].ThreadID != "" || got[2].Message.ID != "" || got[2].Message.Extra != "" || got[2].Message.Text != "" ||
		got[3].Message.ID != "204" || got[3].Message.Card().URL != "https://photo.zadn.vn/last.jpg" {
		t.Fatal("failed attachment reused content or shifted an adjacent row")
	}
}

func TestV1RowsInspectRawCountsBeforeFiltering(t *testing.T) {
	for _, format := range []int{0, 1} {
		t.Run(fmt.Sprint(format), func(t *testing.T) {
			root := t.TempDir()
			if format == 0 {
				root = filepath.Join(root, "opened.db")
				v1TestDatabase(t, root, v1TestLegacy+
					"INSERT INTO threads VALUES(121,0,10),(121,1,11);"+
					"INSERT INTO chats VALUES "+
					"(1,121,0,42,42,'','101',1,'text','webchat',10,0,NULL),"+
					"(2,121,1,42,42,'','102',2,'skip','chat.webcontent',11,0,NULL),"+
					"(3,121,1,42,42,'','103',NULL,'skip','webchat',12,0,NULL);")
			} else {
				v1TestDatabase(t, filepath.Join(root, "121.db"), v1TestContent+
					"INSERT INTO ChatContent VALUES(42,'101',1,'text',0,10,0,1,NULL);")
				v1TestDatabase(t, filepath.Join(root, "group_121.db"), v1TestContent+
					"INSERT INTO ChatContent VALUES(42,'102',2,'unsent',0,11,0,0,NULL),(42,'103',NULL,'skip',21,12,0,1,NULL);")
			}
			ctx := t.Context()
			for _, count := range []bool{true, false} {
				ids, rawRows, err := inspectV1Owners(ctx, root, format, count)
				want := 0
				if count {
					want = 3
				}
				if err != nil || rawRows != want || !slices.Equal(ids, []model.ID{"g121", "u121"}) {
					t.Fatalf("verify=%v raw=%d owners=%v err=%v", count, rawRows, ids, err)
				}
			}
			emitted := 0
			err := readV1Rows(ctx, root, format, "42", nil, func(batch []TransferMessageEntry) error {
				emitted += len(batch)
				return nil
			})
			if err != nil || emitted != 1 {
				t.Fatalf("emitted %d eligible rows, err=%v", emitted, err)
			}
		})
	}
	root := t.TempDir()
	v1TestDatabase(t, filepath.Join(root, "101.db"), v1TestContent+
		"INSERT INTO ChatContent VALUES(42,'1',1,'text',0,10,0,1,NULL);")
	v1TestDatabase(t, filepath.Join(root, "102.db"), "CREATE TABLE unknown(x TEXT);")
	if owners, total, err := inspectV1Owners(t.Context(), root, 1, true); err == nil || owners != nil || total != 0 {
		t.Fatal("published partial counts from a broken export")
	}
}
