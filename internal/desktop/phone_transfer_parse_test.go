package desktop

import (
	"encoding/json"
	"testing"
)

func TestParseBackupMsgInfoAcceptsWrappedAndObjectDBInfo(t *testing.T) {
	for name, raw := range map[string]string{
		"object": `{
			"data": {
				"uid": "407430987",
				"syncSession": "v1-object",
				"fileName": "backup.zdb",
				"download_url": "https://files.zadn.vn/object",
				"db_info": {"db_format": 1, "backup_db": {"msg_thread": 2, "msg_total": 17}},
				"has_backup": true
			}
		}`,
		"encoded": `{"data":"{\"uid\":\"407430987\",\"sync_session\":\"v1-encoded\",\"file_name\":\"backup.zdb\",\"url\":\"https://files.zadn.vn/encoded\",\"db_info\":\"{\\\"db_format\\\":1,\\\"origin_db\\\":{\\\"msg_thread\\\":3,\\\"msg_total\\\":19}}\",\"has_backup\":true}"}`,
	} {
		t.Run(name, func(t *testing.T) {
			info, err := ParseBackupMsgInfo(json.RawMessage(" \n\t" + raw + "\n "))
			if err != nil {
				t.Fatalf("ParseBackupMsgInfo() error = %v", err)
			}
			if !info.Available || info.AccountID != "407430987" {
				t.Fatalf("unexpected availability/account: %+v", info)
			}
			if info.SyncSession == "" || info.FileName != "backup.zdb" || info.URL == "" {
				t.Fatalf("compatibility aliases were not normalized: %+v", info)
			}
			if info.Format != 1 || info.ThreadCount == 0 || info.MessageCount == 0 {
				t.Fatalf("db_info stats were not decoded: %+v", info)
			}
		})
	}
}

func TestDecodeObjectTrimsWhitespaceAtEveryWrapper(t *testing.T) {
	raw := json.RawMessage(" \n  {\"data\":\"  {\\\"value\\\":42}  \"} \t")
	got := decodeObject(raw)
	if string(got) != `{"value":42}` {
		t.Fatalf("decodeObject() = %q, want normalized inner object", got)
	}
}
