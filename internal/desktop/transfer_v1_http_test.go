package desktop

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestV1CrossDBRequiresOriginalBinding(t *testing.T) {
	event := func(pub, uid string) json.RawMessage {
		body, _ := json.Marshal(map[string]any{
			"public_key": pub, "uid": uid, "checksum_code": "fixture", "sync_session": "session",
			"encrypted_key": "session-material", "url": "https://files.zadn.vn/sample",
			"db_info": `{"db_format":1,"origin_db":{"msg_thread":21,"msg_total":403},"backup_db":{"msg_thread":20,"msg_total":345}}`,
		})
		env, _ := json.Marshal(map[string]any{"data": string(body)})
		return env
	}
	chunks, resolved, err := parsePhoneV1Chunks(event("bound", "11"), "session", "101", "bound")
	if err != nil || len(chunks) != 1 || resolved != "session" {
		t.Fatal("valid V1 response rejected")
	}
	c := chunks[0]
	if !c.FromSyncMsgInfo || !c.DBInfoValid || c.RawUID != "11" || c.AccountID != "" || c.PublicKey != "bound" || c.DBFormat != 1 || c.DBMsgThreads != 21 || c.DBMsgTotal != 403 || c.backupCounts.messages != 345 || c.backupCounts.threads != 20 {
		t.Fatal("V1 metadata lost between HTTP and native reader")
	}
	for _, pub := range []string{"", "other"} {
		if _, _, err := parsePhoneV1Chunks(event(pub, "11"), "session", "101", "bound"); !errors.Is(err, ErrTransferPublicKeyMismatch) {
			t.Error("missing or wrong response key was accepted")
		}
	}
	if _, _, err := parsePhoneV1Chunks(event("bound", ""), "session", "101", "bound"); err == nil {
		t.Error("missing mobile UID defaulted to PC ID")
	}
}

func TestV1UntrustedHeadersStayOutOfDiagnostics(t *testing.T) {
	detail := ErrV1NativeZDBUnsupported([]byte("private bytes")).Error()
	for _, raw := range []string{"private", "70726976617465"} {
		if strings.Contains(detail, raw) {
			t.Fatal("raw payload logged")
		}
	}
}
