package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type v1ImportAPI struct {
	*mockTransferAPI
	wrongSelf bool
}

func (a *v1ImportAPI) ResolveMobileIDs(ctx context.Context, u, g []model.ID) ([]model.ID, []model.ID, error) {
	u, g = append([]model.ID(nil), u...), append([]model.ID(nil), g...)
	ids := map[model.ID]model.ID{"11": "101", "22": "202", "33": "303"}
	if a.wrongSelf {
		ids["11"] = "999"
	}
	for i, id := range u {
		u[i] = ids[id]
	}
	for i, id := range g {
		g[i] = ids[id]
	}
	return u, g, ctx.Err()
}
func (*v1ImportAPI) V1Membership(ctx context.Context) (map[model.ID]bool, error) {
	return map[model.ID]bool{"303": true}, ctx.Err()
}

type v1TestReader struct {
	t      *testing.T
	key    []byte
	n      int
	fail   bool
	closed bool
}

func (r *v1TestReader) unpack(ctx context.Context, input, output string, format int, key []byte, progress func(int)) error {
	if !bytes.Equal(r.key, key) || filepath.Dir(input) != filepath.Dir(output) {
		return errors.New("bad test input")
	}
	if _, err := os.Stat(input); err != nil {
		return err
	}
	if r.fail {
		return errors.New("private diagnostic must not escape")
	}
	if format == 0 {
		v1TestDatabase(r.t, output, v1TestLegacy+"INSERT INTO threads VALUES(22,0,17);INSERT INTO chats VALUES(1,22,0,11,11,'','777',1,'from phone','webchat',1700000000000,0,'{}');")
		return nil
	}
	if err := os.Mkdir(output, 0700); err != nil {
		return err
	}
	v1TestDatabase(r.t, filepath.Join(output, "22.db"), v1TestContent+fmt.Sprintf("WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<%d) INSERT INTO ChatContent SELECT 22,CAST(1000+i AS TEXT),i,'peer',0,1700000000000+i,0,1,NULL FROM n;", r.n))
	progress(1)
	v1TestDatabase(r.t, filepath.Join(output, "group_33.db"), v1TestContent+"INSERT INTO ChatContent VALUES(11,'903',99,'own',0,1700000000000,0,1,NULL);")
	progress(2)
	return ctx.Err()
}
func (*v1TestReader) parse(context.Context, [][]byte) ([]json.RawMessage, error) {
	return nil, errors.New("unexpected blob")
}
func (r *v1TestReader) close() { r.closed = true }

func TestV1ManagerDatabaseFlow(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		format, count        int
		wrong, fail, corrupt bool
	}{
		{"folder", 1, 10031, false, false, false},
		{"legacy", 0, 0, false, false, false},
		{"different account", 1, 2, true, false, false},
		{"failed reader", 1, 2, false, true, false},
		{"bad checksum", 1, 2, false, false, true},
		{"incomplete database", 1, 2, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, store, raw, m, _ := openTestTransferSetup(t, "101")
			api := &v1ImportAPI{raw, tc.wrong}
			m.api = api
			reader := &v1TestReader{t: t, key: mustRandomAESKey(t), n: tc.count, fail: tc.fail}
			m.openV1 = func(context.Context) (v1Reader, error) { return reader, nil }
			raw.onPullV1 = func(p map[string]any) (json.RawMessage, error) {
				pub := p["public_key"].(string)
				key, err := WrapTransferKeyPKCS1v15(pub, reader.key)
				if err != nil {
					return nil, err
				}
				path := "https://files-wpa.chat.zalo.me/sync/sample.zdb"
				data := []byte("opaque synthetic database fixture")
				sum := sha256.Sum256(data)
				if tc.corrupt {
					sum[0] ^= 1
				}
				raw.mu.Lock()
				raw.chunks[path] = data
				raw.mu.Unlock()
				dbInfo := fmt.Sprintf(`{"db_format":"%d","origin_db":{"msg_thread":2,"msg_total":"%d"}}`, tc.format, tc.count+1)
				if tc.name == "incomplete database" {
					dbInfo = `{"db_format":1,"backup_db":{"msg_thread":2,"msg_total":999}}`
				}
				ev, _ := json.Marshal(map[string]any{"uid": "11", "url": path, "public_key": pub, "encrypted_key": key, "checksum_code": hex.EncodeToString(sum[:]), "db_info": dbInfo})
				m.HandleControlEvent("syncmsgmb", "syncmsg_info", ev)
				return json.RawMessage(`{}`), nil
			}
			raw.onDeleteSnap = func(map[string]any) (json.RawMessage, error) {
				var cp TransferCheckpoint
				if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil || !cp.ImportedCommitted || cp.AckSent || len(cp.ReceivedChunks) != 1 || cp.V1.Scanned != tc.count+1 {
					t.Error("ACK arrived before final verified database commit")
				}
				return json.RawMessage(`{}`), nil
			}
			run := func() (TransferSnapshot, error) {
				return m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1})
			}
			s, err := run()
			assertStagingEmpty(t, m.stagingDir)
			if !s.V1.Downloaded || !s.V1.HasInfo || s.V1.Format != tc.format || s.ReceivedBytes == 0 {
				t.Fatal("lost V1 download progress")
			}
			if tc.wrong || tc.fail || tc.corrupt || tc.name == "incomplete database" {
				if tc.name == "incomplete database" && s.ErrorCode != TransferErrPartial {
					t.Fatal("missing rows accepted")
				}
				if err == nil || s.State != TransferFailed || s.ImportedCommitted || s.AckSent || s.ImportedMessages != 0 || raw.callCount("DeleteMobileSnapshot") != 0 {
					t.Fatal("incomplete V1 result was committed")
				}
				if tc.corrupt && reader.closed {
					t.Fatal("unverified file reached the reader")
				}
				if tc.wrong && s.ErrorCode != TransferErrAccountMismatch {
					t.Fatalf("wrong class: %s", s.ErrorCode)
				}
				if strings.Contains(m.transferReport(), "private diagnostic") {
					t.Fatal("leaked internal details")
				}
				var cp TransferCheckpoint
				if store.ReadTransferCheckpoint(transferStatePrefKey, &cp) != nil || cp.PhoneResults[0] == nil || cp.PhoneResults[0].Bytes != s.ReceivedBytes || !cp.PhoneResults[0].V1.Downloaded {
					t.Fatal("latest failure omitted from saved V1 summary")
				}
				return
			}
			if err != nil || s.State != TransferCompleted || !s.AckSent || !s.ImportedCommitted || !reader.closed || s.V1.Scanned != tc.count+1 || s.ImportedMessages != tc.count+1 {
				t.Fatalf("state=%s err=%v scanned=%d imported=%d", s.State, err, s.V1.Scanned, s.ImportedMessages)
			}
			page, err := a.page(t.Context(), "u202", inbox.Message{})
			if err != nil || len(page) == 0 || page[0].ThreadID != "u202" || page[0].Self != (tc.format == 0) {
				t.Fatal("wrong direct conversation")
			}
			if tc.format == 1 {
				page, err = a.page(t.Context(), "303", inbox.Message{})
				if err != nil || len(page) != 1 || !page[0].Self || page[0].UID != "101" || page[0].Status == inbox.StatusSeen {
					t.Fatal("wrong group/self status")
				}
				if tc.count > 10000 && page[0].ID != "903" {
					t.Fatal("missing terminal row")
				}
			}
			s, err = run()
			if err != nil || s.ImportedMessages != 0 || s.DeduplicatedMsgs != tc.count+1 || !s.AckSent {
				t.Fatalf("V1 replay duplicate mismatch count=%d err=%v", s.DeduplicatedMsgs, err)
			}
			assertStagingEmpty(t, m.stagingDir)
		})
	}
}

func TestV1ProgressStagesAndPrivacy(t *testing.T) {
	start := TransferSnapshot{Mode: ModePhoneTransferV1, State: TransferDecrypting, ReceivedBytes: 123456,
		V1: transferV1Progress{Downloaded: true, Threads: 12, Opened: 3, Expected: 50, Scanned: 20}}
	_, detail, _ := transferActivityText(start, false)
	if !strings.Contains(detail, "3/12") || transferBarPercent(start) != 25 {
		t.Fatalf("reader progress: %s", detail)
	}
	start.State = TransferImporting
	_, detail, _ = transferActivityText(start, false)
	if !strings.Contains(detail, "20/50") || transferBarPercent(start) != 40 {
		t.Fatal("import progress lost")
	}
	start.V1.Expected = 0
	if transferBarPercent(start) != 0 {
		t.Fatal("manufactured percentage with unknown total")
	}
	for _, raw := range []string{`{}`, `{"db_format":2}`, `{"db_format":"1","origin_db":{"msg_total":"no"}}`, `{"db_format":0,"backup_db":{"msg_total":-3}}`} {
		if parseV1BackupInfo([]byte(raw)).valid {
			t.Errorf("invalid backup metadata accepted")
		}
	}
	if info := parseV1BackupInfo([]byte(`{"db_format":1,"backup_db":{"msg_total":4},"origin_db":{"msg_total":"8","msg_thread":3}}`)); !info.valid || info.format != 1 || info.progress.messages != 8 || info.progress.threads != 3 || info.backup.messages != 4 {
		t.Fatal("origin_db should take precedence")
	}
}
