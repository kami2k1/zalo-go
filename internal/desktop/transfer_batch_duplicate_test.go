package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

const repeatNotice = `{"syncId":"current-v1","fromDevice":0,"batchType":1,"idx":0,"msgUrl":"https://fixture.invalid/unique-token","scopes":[{"partition":"oneone/301","from":11,"to":22}]}`

func TestV2RepeatedNoticeCannotFillQueueOrRenewTimer(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode, m.api = ModePhoneTransferV2, newMockTransferAPI()
	m.batchCh = make(chan TransferChunkDescriptor, 512)
	receive := func() { m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(repeatNotice)) }
	receive()
	m.receiveTimeout = 45 * time.Millisecond
	m.beginTransferWait(t.Context(), false)
	defer m.finishTransferWait()
	first := m.Snapshot()
	for range 540 {
		receive()
	}
	snap := m.Snapshot()
	if len(m.batchCh) != 1 || len(m.batchErrCh) != 0 || len(m.confirmCh) != 1 || snap.DuplicateChunks != 540 || snap.LastControlAtMS != first.LastControlAtMS || snap.WaitDeadlineMS != first.WaitDeadlineMS {
		t.Fatalf("replayed one notice 540 times: queued=%d errors=%d confirmations=%d duplicates=%d", len(m.batchCh), len(m.batchErrCh), len(m.confirmCh), snap.DuplicateChunks)
	}
	if strings.Contains(m.transferReport(), "unique-token") {
		t.Fatal("descriptor leaked to diagnostics")
	}
}

type singleReadBatchTransport struct {
	*mockTransferAPI
	downloads int
}

func (a *singleReadBatchTransport) DownloadChunk(ctx context.Context, url string) ([]byte, error) {
	a.downloads++
	if a.downloads > 1 {
		return nil, errors.New("expired batch URL")
	}
	return a.mockTransferAPI.DownloadChunk(ctx, url)
}

func TestV2RepeatedCommittedBatchDoesNotDownloadExpiredURL(t *testing.T) {
	a, _, api, m, _ := openTestTransferSetup(t, "10001")
	transport := &singleReadBatchTransport{mockTransferAPI: api}
	m.api = transport
	peer := newRealMobileSyncV2Peer(t)
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		sid, ik, ek, _ := assertValidSyncV2Request(t, payload)
		const url = "https://files-wpa.chat.zalo.me/v2/expired-fixture"
		api.chunks[url] = peer.sealMetadataMsgChunk(t, ik, ek, syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{{ID: "oneone/301", Messages: []syncwire.Sync2Message{{SenderID: "301", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: "repeat-fixture", Content: "one"}}}}})
		d := TransferChunkDescriptor{SessionID: sid, ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: url, BatchType: "2"}
		return json.Marshal(map[string]any{"syncId": sid, "chunks": []TransferChunkDescriptor{d, d}})
	}
	snap, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
	if err != nil || snap.State != TransferCompleted || !snap.AckSent || snap.DuplicateChunks != 1 || snap.ImportedMessages != 1 || transport.downloads != 1 {
		t.Fatalf("identical committed reply: downloads=%d state=%v imported=%d duplicates=%d err=%v", transport.downloads, snap.State, snap.ImportedMessages, snap.DuplicateChunks, err)
	}
	page, err := a.page(t.Context(), "u301", inbox.Message{})
	if err != nil || len(page) != 1 {
		t.Fatalf("stored copies=%d err=%v", len(page), err)
	}
}

func TestV2RepeatedNoticePreservesConflictsAndNewSession(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	m.batchCh = make(chan TransferChunkDescriptor, 16)
	post := func(raw string) { m.HandleControlEvent("transfer_sync2", "upload_batch", json.RawMessage(raw)) }
	post(repeatNotice)
	post(repeatNotice)
	variants := []string{
		strings.Replace(repeatNotice, `"idx":0`, `"idx":0,"totalChunks":3`, 1),
		strings.Replace(repeatNotice, `"idx":0`, `"idx":0,"isLast":true`, 1),
		strings.Replace(repeatNotice, `"idx":0`, `"idx":0,"uid":"42"`, 1),
		strings.Replace(repeatNotice, `"idx":0`, `"idx":0,"public_key":"key-fixture"`, 1),
		strings.Replace(repeatNotice, `"idx":0`, `"idx":0,"checksum":"other-fixture"`, 1),
		strings.Replace(repeatNotice, `"to":22`, `"to":23`, 1),
		strings.Replace(repeatNotice, `"batchType":1`, `"batchType":2`, 1),
		strings.Replace(repeatNotice, "unique-token", "replacement-url", 1),
	}
	for _, n := range variants {
		post(n)
	}
	if len(m.batchCh) != 1+len(variants) || len(m.batchErrCh) != 0 || m.Snapshot().DuplicateChunks != 1 {
		t.Fatalf("different descriptors were discarded: queue=%d errors=%d duplicates=%d", len(m.batchCh), len(m.batchErrCh), m.Snapshot().DuplicateChunks)
	}
	if text := m.transferReport(); strings.Contains(text, "unique-token") || strings.Contains(text, "key-fixture") {
		t.Fatal("sensitive descriptor included in report")
	}
	post(strings.Replace(repeatNotice, `"idx":0`, `"idx":0,"isLast":true,"totalChunks":2`, 1))
	if len(m.batchErrCh) != 1 || classifyTransferErr(<-m.batchErrCh) != TransferErrPayloadInvalid {
		t.Fatal("an inconsistent final boundary was ignored")
	}
	m.mu.Lock()
	m.resetTransferSignalsLocked()
	m.sessionID = "next"
	m.batchCh = make(chan TransferChunkDescriptor, 1)
	m.mu.Unlock()
	post(repeatNotice)
	if len(m.batchCh) != 0 || len(m.v2Notices) != 0 {
		t.Fatal("prior session replay reached new session")
	}
	post(strings.Replace(repeatNotice, "current-v1", "next", 1))
	if len(m.batchCh) != 1 || len(m.v2Notices) != 1 {
		t.Fatal("new session could not use the same chunk index")
	}
}

func TestV2RepeatedNoticeDiscardedOnlyAfterSuccessfulEnqueue(t *testing.T) {
	m := v1ControlReviewManager()
	m.mode = ModePhoneTransferV2
	m.batchCh = make(chan TransferChunkDescriptor, 1)
	m.batchCh <- TransferChunkDescriptor{ChunkIndex: 8}
	m.handleV2Batch(json.RawMessage(repeatNotice))
	if len(m.batchErrCh) != 1 || classifyTransferErr(<-m.batchErrCh) != TransferErrSizeLimit || len(m.v2Notices) != 0 {
		t.Fatal("failed enqueue left a duplicate marker")
	}
	<-m.batchCh
	m.handleV2Batch(json.RawMessage(repeatNotice))
	if len(m.batchCh) != 1 || m.Snapshot().DuplicateChunks != 0 {
		t.Fatal("a previously dropped notice could not be retried")
	}
	d := <-m.batchCh
	id, ok := v2NoticeIdentity(d)
	if !ok || m.v2Notices[id] {
		t.Fatal("a mere notification was treated as downloaded")
	}
	d.InlineCipher = []byte{1}
	if _, ok := v2NoticeIdentity(d); ok {
		t.Fatal("inline data must still undergo content comparison")
	}
}

func TestV2RepeatedNoticeDoesNotBlockRetryAfterFirstDownloadFailure(t *testing.T) {
	_, _, api, m, _ := openTestTransferSetup(t, "10001")
	const url = "https://files-wpa.chat.zalo.me/v2/retry-fixture"
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		sid, _, _, _ := assertValidSyncV2Request(t, payload)
		body, _ := json.Marshal(map[string]any{"syncId": sid, "idx": 0, "isLast": true, "batchType": 2, "msgUrl": url})
		m.handleV2Batch(body)
		m.handleV2Batch(body)
		return json.RawMessage(`{}`), nil
	}
	opts := PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true}
	snap, err := m.RunPhoneTransfer(t.Context(), opts)
	if err == nil || snap.ErrorCode != TransferErrNetwork || snap.AckSent || len(m.v2Notices) != 0 {
		t.Fatalf("failed download: error=%v ack=%v retained notices=%d", snap.ErrorCode, snap.AckSent, len(m.v2Notices))
	}
	peer := newRealMobileSyncV2Peer(t)
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		sid, ik, ek, _ := assertValidSyncV2Request(t, payload)
		api.chunks[url] = peer.sealMetadataMsgChunk(t, ik, ek, syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{{ID: "oneone/301", Messages: []syncwire.Sync2Message{{SenderID: "301", ClientID: 7, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1007, GlobalID: "retry-fixture", Content: "new session"}}}}})
		body, _ := json.Marshal(map[string]any{"syncId": sid, "idx": 0, "isLast": true, "batchType": 2, "msgUrl": url})
		m.handleV2Batch(body)
		return json.RawMessage(`{}`), nil
	}
	snap, err = m.RunPhoneTransfer(t.Context(), opts)
	if err != nil || snap.State != TransferCompleted || !snap.AckSent || snap.ImportedMessages != 1 || snap.DuplicateChunks != 0 || len(m.v2Notices) != 0 {
		t.Fatalf("new attempt after failed download: state=%v err=%v imported=%d duplicates=%d", snap.State, err, snap.ImportedMessages, snap.DuplicateChunks)
	}
}
