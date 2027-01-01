package desktop

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestV2FlexibleBatchAndInvalidControlDiagnostics(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	handle := func(raw string) { m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(raw)) }
	handle(`{"syncId":"not-ours","idx":"bad"}`)
	handle(`{"syncId":"current-v1","fromDevice":{},"idx":"bad"}`)
	if len(m.batchErrCh) != 0 || m.Snapshot().LastControlEvent != "" {
		t.Fatal("an unrelated control changed this transfer")
	}
	handle(`{"syncId":"current-v1","msgUrl":"https://files.zadn.vn/secret","idx":"2","totalChunks":"3","err":"0","batchType":1,"isLast":"1","scopes":[{"partition":387,"from":"1","to":"20"}]}`)
	if len(m.batchCh) != 1 {
		t.Fatal("lost valid batch")
	}
	b := <-m.batchCh
	if b.ChunkIndex != 2 || b.TotalChunks != 3 || !b.IsLast || b.BatchType != "1" || len(b.Scopes) != 1 || b.Scopes[0].Partition != "387" || b.Scopes[0].To != 20 {
		t.Fatalf("bad batch %+v", b)
	}
	handle(`{"syncId":"current-v1","msgUrl":"https://files.zadn.vn/secret","idx":"bad"}`)
	if len(m.batchErrCh) != 1 || classifyTransferErr(<-m.batchErrCh) != TransferErrPayloadInvalid {
		t.Fatal("bad batch became a silent timeout")
	}
	if report := m.transferReport(); !strings.Contains(report, "invalid_fields") || strings.Contains(report, "secret") {
		t.Fatal("missing or unsafe diagnostics")
	}
	handle(`{"syncId":"current-v1","err":"211"}`)
	if len(m.batchErrCh) != 1 || m.Snapshot().LastControlCode != "211" {
		t.Fatal("lost mobile error code")
	}
}

func TestV2TypedBatchScopeAndSessionRouting(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	handle := func(raw string) { m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(raw)) }
	handle(`{"batchType":2,"idx":0,"msgUrl":"https://files.zadn.vn/unbound"}`)
	handle(`{"batchType":1,"syncId":"old","idx":1,"msgUrl":"https://files.zadn.vn/old"}`)
	if len(m.batchCh) != 0 || len(m.confirmCh) != 0 || len(m.batchErrCh) != 0 || m.Snapshot().LastControlEvent != "" {
		t.Fatal("unbound or obsolete batch changed the active session")
	}
	handle(`{"syncId":"current-v1","idx":0,"batchType":"2","msgUrl":"https://files.zadn.vn/meta","scopes":[{"partition":"oneone/41","from":"1","to":"20"},{"partition":51}]}`)
	if len(m.batchCh) != 1 {
		t.Fatal("metadata batch was not delivered")
	}
	b := <-m.batchCh
	if b.BatchType != "2" || len(b.Scopes) != 2 || b.Scopes[0].Partition != "metadata_current-v1" || b.Scopes[1].Partition != b.Scopes[0].Partition || b.Scopes[0].From != 1 || b.Scopes[0].To != 20 {
		t.Fatalf("invalid local metadata scope %+v", b.Scopes)
	}
	handle(`{"syncId":"current-v1","idx":1,"batchType":44,"msgUrl":"https://files.zadn.vn/unrecognized"}`)
	if len(m.batchCh) != 0 || len(m.batchErrCh) != 1 || classifyTransferErr(<-m.batchErrCh) != TransferErrPayloadInvalid {
		t.Fatal("unrecognized typed batch was queued as message data")
	}
}
