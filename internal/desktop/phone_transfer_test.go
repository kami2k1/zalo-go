package desktop

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// mockTransferAPI simulates the Zalo CloudService, AuthService, WebSocket RPC,
// and CDN chunk server completely offline with full call recording.
type mockTransferAPI struct {
	mu sync.Mutex

	backupInfoRaw json.RawMessage
	backupInfoErr error

	onRequestV2   func(payload map[string]any) (json.RawMessage, error)
	onPullV1      func(payload map[string]any) (json.RawMessage, error)
	onGetCrossDB  func(payload map[string]any) (json.RawMessage, error)
	onDownloadPC  func(payload map[string]any) (json.RawMessage, error)
	onSendWS      func(cmd uint16, payload map[string]any) (json.RawMessage, error)
	onUploadChunk func(payload map[string]any, fileName string, content []byte) (json.RawMessage, error)
	onDeleteSnap  func(payload map[string]any) (json.RawMessage, error)
	onCancelPull  func(payload map[string]any) (json.RawMessage, error)
	onConfirmSync func(payload any) error
	onSyncMedia   func(payload map[string]any) (json.RawMessage, error)
	onGetPath     func(payload map[string]any) (json.RawMessage, error)
	onMultiGet    func(payload map[string]any) (json.RawMessage, error)
	onResolveGIDs func(globalIDs []string) (map[string]model.ID, error)

	chunks map[string][]byte

	calls            []string
	wsCalls          []mockWSCall
	pullPayloads     []map[string]any
	crossDBPayloads  []map[string]any
	cancelPayloads   []map[string]any
	deletePayloads   []map[string]any
	confirmPayloads  []any
	mediaPayloads    []map[string]any
	uploadedChunks   map[int][]byte
	uploadOrder      []int
	lastInitMetadata map[string]any
}

type mockWSCall struct {
	cmd     uint16
	payload map[string]any
}

func newMockTransferAPI() *mockTransferAPI {
	return &mockTransferAPI{
		backupInfoRaw:  json.RawMessage(`{"has_backup":true,"uid":"10001","bkid":"bk-1","supports_sync_v2":true}`),
		chunks:         make(map[string][]byte),
		uploadedChunks: make(map[int][]byte),
	}
}

func (m *mockTransferAPI) record(name string) {
	m.mu.Lock()
	m.calls = append(m.calls, name)
	m.mu.Unlock()
}

func (m *mockTransferAPI) callCount(name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		if c == name {
			n++
		}
	}
	return n
}

func (m *mockTransferAPI) totalCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func (m *mockTransferAPI) GetBackupMsgInfo(_ context.Context) (json.RawMessage, error) {
	m.record("GetBackupMsgInfo")
	if m.backupInfoErr != nil {
		return nil, m.backupInfoErr
	}
	return m.backupInfoRaw, nil
}

func (m *mockTransferAPI) ConfirmSyncMsg(_ context.Context, payload any) error {
	m.record("ConfirmSyncMsg")
	m.mu.Lock()
	m.confirmPayloads = append(m.confirmPayloads, payload)
	m.mu.Unlock()
	if m.onConfirmSync != nil {
		return m.onConfirmSync(payload)
	}
	return nil
}

func (m *mockTransferAPI) PullMobileMsg(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("PullMobileMsg")
	m.mu.Lock()
	m.pullPayloads = append(m.pullPayloads, payload)
	m.mu.Unlock()
	if m.onPullV1 != nil {
		return m.onPullV1(payload)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTransferAPI) CancelPullMobileMsg(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("CancelPullMobileMsg")
	m.mu.Lock()
	m.cancelPayloads = append(m.cancelPayloads, payload)
	m.mu.Unlock()
	if m.onCancelPull != nil {
		return m.onCancelPull(payload)
	}
	return json.RawMessage(`{"err":0}`), nil
}

func (m *mockTransferAPI) DeleteMobileSnapshot(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("DeleteMobileSnapshot")
	m.mu.Lock()
	m.deletePayloads = append(m.deletePayloads, payload)
	m.mu.Unlock()
	if m.onDeleteSnap != nil {
		return m.onDeleteSnap(payload)
	}
	return json.RawMessage(`{"err":0}`), nil
}

func (m *mockTransferAPI) GetCrossDB(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("GetCrossDB")
	m.mu.Lock()
	m.crossDBPayloads = append(m.crossDBPayloads, payload)
	m.mu.Unlock()
	if m.onGetCrossDB != nil {
		return m.onGetCrossDB(payload)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTransferAPI) RequestTransferSyncV2(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("RequestTransferSyncV2")
	if m.onRequestV2 != nil {
		return m.onRequestV2(payload)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTransferAPI) DownloadPC(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("DownloadPC")
	if m.onDownloadPC != nil {
		return m.onDownloadPC(payload)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTransferAPI) UploadBackupPC2Mobile(_ context.Context, payload map[string]any, fileName string, content []byte) (json.RawMessage, error) {
	m.record("UploadBackupPC2Mobile")
	if m.onUploadChunk != nil {
		return m.onUploadChunk(payload, fileName, content)
	}
	var batch struct {
		ChunkID int `json:"chunk_id"`
	}
	if s, ok := payload["batch_data"].(string); ok {
		_ = json.Unmarshal([]byte(s), &batch)
	}
	m.mu.Lock()
	m.uploadedChunks[batch.ChunkID] = slices.Clone(content)
	m.uploadOrder = append(m.uploadOrder, batch.ChunkID)
	m.mu.Unlock()
	return json.RawMessage(`{"error_code":0}`), nil
}

func (m *mockTransferAPI) SyncMediaAction(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("SyncMediaAction")
	m.mu.Lock()
	m.mediaPayloads = append(m.mediaPayloads, payload)
	m.mu.Unlock()
	if m.onSyncMedia != nil {
		return m.onSyncMedia(payload)
	}
	return json.RawMessage(`{"err":0}`), nil
}

func (m *mockTransferAPI) GetCloudPath(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("GetCloudPath")
	if m.onGetPath != nil {
		return m.onGetPath(payload)
	}
	return json.RawMessage(`{"path":"cloud-path-ok"}`), nil
}

func (m *mockTransferAPI) MultiGetCloud(_ context.Context, payload map[string]any) (json.RawMessage, error) {
	m.record("MultiGetCloud")
	if m.onMultiGet != nil {
		return m.onMultiGet(payload)
	}
	return json.RawMessage(`{"threads":[]}`), nil
}

func (m *mockTransferAPI) SendSyncCommand(_ context.Context, cmd uint16, payload map[string]any) (json.RawMessage, error) {
	m.record(fmt.Sprintf("WS:%d", cmd))
	m.mu.Lock()
	m.wsCalls = append(m.wsCalls, mockWSCall{cmd: cmd, payload: payload})
	if cmd == WSCmdBackupInit {
		if d, ok := payload["data"].(map[string]any); ok {
			m.lastInitMetadata = d
		}
	}
	m.mu.Unlock()
	if m.onSendWS != nil {
		return m.onSendWS(cmd, payload)
	}
	switch cmd {
	case WSCmdBackupCreateSession:
		return json.RawMessage(`{"err":0,"bkid":"bk-pc2mb-001","server_nonce":"srv-nonce-xyz"}`), nil
	case WSCmdBackupInit:
		return json.RawMessage(`{"err":0,"bkid":"bk-pc2mb-001"}`), nil
	case WSCmdBackupSignalRestore:
		return json.RawMessage(`{"err":0}`), nil
	default:
		return json.RawMessage(`{"err":0}`), nil
	}
}

func (m *mockTransferAPI) DownloadChunk(_ context.Context, chunkURL string) ([]byte, error) {
	m.record("DownloadChunk")
	m.mu.Lock()
	data, ok := m.chunks[chunkURL]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("mock chunk not found: %s", chunkURL)
	}
	return slices.Clone(data), nil
}

func (m *mockTransferAPI) ResolveGlobalUserIDs(_ context.Context, globalIDs []string) (map[string]model.ID, error) {
	m.record("ResolveGlobalUserIDs")
	if m.onResolveGIDs != nil {
		return m.onResolveGIDs(globalIDs)
	}
	return nil, nil
}

// realMobileSyncV2Peer simulates the Mobile sender side of Real Zalo PC Sync V2
// using the ACTUAL embedded libzproto_wasm_bg.wasm, Zstd compression, Protobuf
// Sync2.{Conversation,Message}.SyncChunk serialization, and 4-byte LE Vl framing.
type realMobileSyncV2Peer struct {
	eng           *ZProtoSyncEngine
	ik            ZProtoKeyPair
	sessionRecord []byte
}

func newRealMobileSyncV2Peer(t *testing.T) *realMobileSyncV2Peer {
	t.Helper()
	eng, err := DefaultZProtoSyncEngine()
	if err != nil {
		t.Fatalf("DefaultZProtoSyncEngine: %v", err)
	}
	ik, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatalf("mobile GenerateEd25519KeyPair: %v", err)
	}
	return &realMobileSyncV2Peer{eng: eng, ik: ik}
}

func assertValidSyncV2Request(t *testing.T, payload map[string]any) (syncID, ikB64, ekB64 string, req map[string]any) {
	t.Helper()
	rawData, ok := payload["data"].(map[string]any)
	if !ok {
		t.Fatalf("Sync V2 payload missing data map: %+v", payload)
	}
	if _, hasRSA := rawData["publicKey"]; hasRSA {
		t.Fatalf("Sync V2 request must NOT send legacy RSA publicKey field: %+v", rawData)
	}
	if st, ok := rawData["syncType"].(int); !ok || st != zalo.SyncV2TypeFull {
		t.Fatalf("Sync V2 syncType = %v, want %d (SyncV2TypeFull)", rawData["syncType"], zalo.SyncV2TypeFull)
	}
	if td, ok := rawData["toDevice"].(int); !ok || td != zalo.SyncV2DeviceMobile {
		t.Fatalf("Sync V2 toDevice = %v, want %d (SyncV2DeviceMobile)", rawData["toDevice"], zalo.SyncV2DeviceMobile)
	}
	syncID, _ = rawData["syncId"].(string)
	ikB64, _ = rawData["ik"].(string)
	ekB64, _ = rawData["ek"].(string)
	ikBytes, err := base64.StdEncoding.DecodeString(ikB64)
	if err != nil || len(ikBytes) != 33 || ikBytes[0] != 0x05 {
		t.Fatalf("invalid Sync V2 ik (%q): len=%d err=%v", ikB64, len(ikBytes), err)
	}
	ekBytes, err := base64.StdEncoding.DecodeString(ekB64)
	if err != nil || len(ekBytes) != 33 || ekBytes[0] != 0x05 {
		t.Fatalf("invalid Sync V2 ek (%q): len=%d err=%v", ekB64, len(ekBytes), err)
	}
	req, _ = rawData["req"].(map[string]any)
	if req == nil {
		t.Fatalf("Sync V2 request missing req object: %+v", rawData)
	}
	return syncID, ikB64, ekB64, req
}

func (p *realMobileSyncV2Peer) sealMetadataRaw(t *testing.T, receiverIKB64, receiverEKB64 string, plain []byte) []byte {
	t.Helper()
	recvIK, err := base64.StdEncoding.DecodeString(receiverIKB64)
	if err != nil {
		t.Fatalf("decode receiver ik: %v", err)
	}
	recvEK, err := base64.StdEncoding.DecodeString(receiverEKB64)
	if err != nil {
		t.Fatalf("decode receiver ek: %v", err)
	}
	enc, err := p.eng.Sync2CreateMetadataCipher(t.Context(), plain, p.ik.PublicKey, p.ik.PrivateKey, recvIK, recvEK, "")
	if err != nil {
		t.Fatalf("Sync2CreateMetadataCipher: %v", err)
	}
	p.sessionRecord = slices.Clone(enc.SessionRecord)
	return syncwire.PackSyncV2Frames(enc.Ciphertext)
}

func (p *realMobileSyncV2Peer) sealMetadataConvChunk(t *testing.T, receiverIKB64, receiverEKB64 string, chunk syncwire.Sync2ConversationChunk) []byte {
	t.Helper()
	zstdBytes, err := syncwire.CompressSyncV2Zstd(syncwire.MarshalSync2ConversationChunk(chunk))
	if err != nil {
		t.Fatalf("CompressSyncV2Zstd(conv): %v", err)
	}
	return p.sealMetadataRaw(t, receiverIKB64, receiverEKB64, zstdBytes)
}

func (p *realMobileSyncV2Peer) sealMetadataMsgChunk(t *testing.T, receiverIKB64, receiverEKB64 string, chunk syncwire.Sync2MessageChunk) []byte {
	t.Helper()
	zstdBytes, err := syncwire.CompressSyncV2Zstd(syncwire.MarshalSync2MessageChunk(chunk))
	if err != nil {
		t.Fatalf("CompressSyncV2Zstd(msg): %v", err)
	}
	return p.sealMetadataRaw(t, receiverIKB64, receiverEKB64, zstdBytes)
}

func (p *realMobileSyncV2Peer) sealMessageChunk(t *testing.T, chunk syncwire.Sync2MessageChunk) []byte {
	t.Helper()
	if len(p.sessionRecord) == 0 {
		t.Fatal("sealMessageChunk called before sealMetadata*")
	}
	zstdBytes, err := syncwire.CompressSyncV2Zstd(syncwire.MarshalSync2MessageChunk(chunk))
	if err != nil {
		t.Fatalf("CompressSyncV2Zstd(msg): %v", err)
	}
	enc, err := p.eng.Sync2EncryptMessage(t.Context(), zstdBytes, p.sessionRecord)
	if err != nil {
		t.Fatalf("Sync2EncryptMessage: %v", err)
	}
	return syncwire.PackSyncV2Frames(enc.Ciphertext)
}

func sha256HexBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func strPtr(s string) *string { return &s }
func u64Ptr(v uint64) *uint64 { return &v }

func mustRandomAESKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func mustSealTestChunk(t *testing.T, aesKey []byte, pubKey string, payload TransferPackagePayload, chunkURL string, useMD5 bool) ([]byte, TransferChunkDescriptor) {
	t.Helper()
	ct, shaHex, err := SealTransferChunk(aesKey, payload)
	if err != nil {
		t.Fatal(err)
	}
	// Integration fixtures use the same wrapping as the mobile sender.
	wrapped, err := WrapTransferKeyPKCS1v15(pubKey, aesKey)
	if err != nil {
		t.Fatal(err)
	}
	checksum := shaHex
	if useMD5 {
		sum := md5.Sum(ct)
		checksum = hex.EncodeToString(sum[:])
	}
	return ct, TransferChunkDescriptor{
		SessionID:    payload.SessionID,
		ChunkIndex:   payload.ChunkIndex,
		TotalChunks:  payload.TotalChunks,
		IsLast:       payload.ChunkIndex+1 == payload.TotalChunks,
		AccountID:    payload.AccountID,
		PublicKey:    pubKey,
		FileName:     fmt.Sprintf("chunk-%d.bin", payload.ChunkIndex),
		URL:          chunkURL,
		Checksum:     checksum,
		EncryptedKey: wrapped,
	}
}

func openTestTransferSetup(t *testing.T, selfID model.ID) (*archive, *archiveTransferStore, *mockTransferAPI, *PhoneTransferManager, string) {
	t.Helper()
	root := t.TempDir()
	a, err := openArchive(root, selfID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.close() })
	store := newArchiveTransferStore(a)
	api := newMockTransferAPI()
	stage := filepath.Join(a.dir, "transfer-staging")
	mgr := NewPhoneTransferManager(PhoneTransferConfig{
		SelfID:         selfID,
		SendToMeID:     "9990001",
		PCName:         "TEST-PC",
		IMEI:           "test-imei-001",
		StagingDir:     stage,
		API:            api,
		Store:          store,
		Codec:          DefaultTransferCodec{},
		ConfirmTimeout: 2 * time.Second,
		ReceiveTimeout: 2 * time.Second,
	})
	return a, store, api, mgr, root
}

func assertStagingEmpty(t *testing.T, stagingDir string) {
	t.Helper()
	entries, err := os.ReadDir(stagingDir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatalf("read staging dir: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected staging dir clean, found leftover entries: %v", names)
	}
}

func TestPhoneTransferStorageDomainSeparation(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")

	domains := mgr.StorageDomains(a)
	if len(domains) != 5 {
		t.Fatalf("expected 5 distinct storage domains, got %d", len(domains))
	}
	seen := map[StorageDomain]StorageDomainInfo{}
	for _, d := range domains {
		seen[d.Domain] = d
	}
	for _, required := range []StorageDomain{
		DomainServerCloudHistory,
		DomainCloudOfMe,
		DomainLocalEncryptedArchive,
		DomainPhoneTransferPackage,
		DomainPCBackupPackage,
	} {
		if _, ok := seen[required]; !ok {
			t.Fatalf("missing storage domain %q", required)
		}
	}
	if seen[DomainCloudOfMe].TargetID != "9990001" {
		t.Fatalf("Cloud of Me target mismatch: got %q, want 9990001", seen[DomainCloudOfMe].TargetID)
	}
	if seen[DomainLocalEncryptedArchive].Ephemeral || !seen[DomainPhoneTransferPackage].Ephemeral || !seen[DomainPCBackupPackage].Ephemeral {
		t.Fatal("ephemeral flags must distinguish durable local archive from transfer/backup packages")
	}

	// Verify server cloud history helpers stay cleanly isolated and don't change transfer state.
	if _, err := mgr.LookupCloudMessagePath(t.Context(), "g12345", "9007199254740995", 25); err != nil {
		t.Fatalf("LookupCloudMessagePath failed: %v", err)
	}
	if _, err := mgr.MultiGetCloudThreads(t.Context(), []model.ID{"g12345", "g67890"}, 0); err != nil {
		t.Fatalf("MultiGetCloudThreads failed: %v", err)
	}
	if api.callCount("GetCloudPath") != 1 || api.callCount("MultiGetCloud") != 1 {
		t.Fatalf("expected 1 GetCloudPath and 1 MultiGetCloud call, got %d and %d", api.callCount("GetCloudPath"), api.callCount("MultiGetCloud"))
	}
	if mgr.Snapshot().State != TransferIdle {
		t.Fatalf("server cloud history lookup mutated transfer state to %s", mgr.Snapshot().State)
	}

	// Every remaining gap should be traceable. Resolved contracts should
	// disappear from this list as the matching implementations land.
	for _, g := range TransferCoreGaps() {
		switch g.ID {
		case "CORE-GAP-TRANSFER-01", "CORE-GAP-TRANSFER-02", "CORE-GAP-TRANSFER-03":
			t.Errorf("implemented core contract is still listed as missing: %s", g.ID)
		}
		if g.ID == "" || g.UpstreamEvidence == "" || g.CoreLocation == "" || g.ExpectedContract == "" {
			t.Fatalf("incomplete CORE-GAP record: %+v", g)
		}
	}
}

func TestPhoneTransferRefusesIncompletePipeline(t *testing.T) {
	a, store, api, _, _ := openTestTransferSetup(t, "10001")
	stage := filepath.Join(a.dir, "transfer-staging")

	cases := []struct {
		name string
		cfg  PhoneTransferConfig
		want error
	}{
		{"missing selfID", PhoneTransferConfig{API: api, Store: store, Codec: DefaultTransferCodec{}, StagingDir: stage}, ErrTransferPipelineIncomplete},
		{"missing API", PhoneTransferConfig{SelfID: "10001", Store: store, Codec: DefaultTransferCodec{}, StagingDir: stage}, ErrTransferPipelineIncomplete},
		{"missing store", PhoneTransferConfig{SelfID: "10001", API: api, Codec: DefaultTransferCodec{}, StagingDir: stage}, ErrTransferPipelineIncomplete},
		{"missing codec", PhoneTransferConfig{SelfID: "10001", API: api, Store: store, StagingDir: stage}, ErrTransferPipelineIncomplete},
		{"missing staging dir", PhoneTransferConfig{SelfID: "10001", API: api, Store: store, Codec: DefaultTransferCodec{}}, ErrTransferPipelineIncomplete},
		{"wrong account archive", PhoneTransferConfig{SelfID: "20002", API: api, Store: store, Codec: DefaultTransferCodec{}, StagingDir: stage}, ErrTransferAccountMismatch},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := api.totalCalls()
			mgr := NewPhoneTransferManager(tc.cfg)
			if _, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2}); !errors.Is(err, tc.want) {
				t.Fatalf("RunPhoneTransfer error = %v, want %v", err, tc.want)
			}
			if _, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{}); !errors.Is(err, tc.want) {
				t.Fatalf("RunPCBackupUpload error = %v, want %v", err, tc.want)
			}
			if api.totalCalls() != before {
				t.Fatalf("incomplete pipeline must NEVER trigger network requests; made %d calls", api.totalCalls()-before)
			}
		})
	}
}

func TestPhoneTransferV2HappyPath(t *testing.T) {
	a, _, api, mgr, root := openTestTransferSetup(t, "10001")

	// Pre-populate a recall tombstone in local archive so we prove transfer
	// import NEVER resurrects previously recalled messages.
	if err := a.flushPage([]record{{id: "500", msg: inbox.Message{ID: "9007199254740999001", At: 1700000001000}, recall: true}}, nil); err != nil {
		t.Fatal(err)
	}

	var states []TransferState
	var stateMu sync.Mutex
	mgr.onSnapshotChange = func(s TransferSnapshot) {
		stateMu.Lock()
		if len(states) == 0 || states[len(states)-1] != s.State {
			states = append(states, s.State)
		}
		stateMu.Unlock()
	}

	mobile := newRealMobileSyncV2Peer(t)
	// Real 64-bit Zalo globalMsgIds > 2^53 (9007199254740991) and <= uint64 max.
	const bigID = "9007199254740993123"
	const recallTargetID = "9007199254740993555"

	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		_, ikB64, ekB64, req := assertValidSyncV2Request(t, payload)
		if req["type"] != "message" {
			t.Errorf("expected direct message dbType, got %v", req["type"])
		}
		syncID := "srv-sync-v2-888"

		chunk0Proto := syncwire.Sync2MessageChunk{
			Platform: syncwire.Sync2PlatformMobile,
			Partitions: []syncwire.Sync2Partition{
				{
					ID: "group/500",
					Messages: []syncwire.Sync2Message{
						{
							SenderID:  "20001",
							ClientID:  1700000002001,
							MsgStatus: syncwire.Sync2MsgStatusSeen,
							MsgType:   syncwire.Sync2MsgTypePhoto,
							Timestamp: 1700000002000,
							GlobalID:  bigID,
							Content:   "Tin nhắn lịch sử >2^53 có dấu tiếng Việt",
							Meta: &syncwire.Sync2MetaData{
								Attachs: []syncwire.Sync2Attach{{
									Href:  strPtr("https://cdn.zalo.me/img.jpg"),
									Thumb: strPtr("https://cdn.zalo.me/thumb.jpg"),
								}},
								Quote: &syncwire.Sync2Quote{
									OwnerID:     "20001",
									FromD:       "Minh",
									Msg:         "Tin gốc được trích dẫn",
									GlobalMsgID: "9007199254740993001",
									CliMsgID:    1700000001001,
									CliMsgType:  1,
									TS:          1700000001000,
								},
							},
						},
						{
							// Must NOT resurrect local tombstone!
							SenderID:  "20001",
							ClientID:  1700000001002,
							MsgType:   syncwire.Sync2MsgTypeText,
							Timestamp: 1700000001000,
							GlobalID:  "9007199254740999001",
							Content:   "should remain recalled",
						},
						{
							SenderID:  "10001",
							ClientID:  1700000005001,
							MsgType:   syncwire.Sync2MsgTypeText,
							Timestamp: 1700000005000,
							GlobalID:  recallTargetID,
							Content:   "will be recalled in chunk 1",
						},
					},
				},
				{
					ID: "oneone/200",
					Messages: []syncwire.Sync2Message{
						{
							// Must be skipped (TTL transient message!)
							SenderID:  "200",
							ClientID:  1700000004001,
							MsgType:   syncwire.Sync2MsgTypeText,
							Timestamp: 1700000004000,
							GlobalID:  "9007199254740993444",
							Content:   "ephemeral",
							Meta:      &syncwire.Sync2MetaData{TTL: u64Ptr(60000)},
						},
					},
				},
			},
		}
		chunk1Proto := syncwire.Sync2MessageChunk{
			Platform: syncwire.Sync2PlatformMobile,
			Partitions: []syncwire.Sync2Partition{
				{
					ID: "oneone/200",
					Messages: []syncwire.Sync2Message{
						{
							SenderID:  "200",
							ClientID:  1700000006001,
							MsgStatus: syncwire.Sync2MsgStatusReceived,
							MsgType:   syncwire.Sync2MsgTypeText,
							Timestamp: 1700000006000,
							GlobalID:  "9007199254740993999",
							Content:   "Tin nhắn cá nhân từ điện thoại",
						},
					},
				},
				{
					ID: "group/500",
					Messages: []syncwire.Sync2Message{
						{
							// Recall tombstone arriving in chunk 1 must hide message from chunk 0.
							SenderID:  "10001",
							ClientID:  1700000007001,
							MsgType:   syncwire.Sync2MsgTypeUndo,
							Timestamp: 1700000007000,
							GlobalID:  recallTargetID,
						},
					},
				},
			},
		}

		// Real libzproto_wasm_bg.wasm encrypt + Zstd + 4-byte LE Vl framing!
		blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, chunk0Proto)
		blob1 := mobile.sealMessageChunk(t, chunk1Proto)
		url0 := "https://files-wpa.chat.zalo.me/transfer/c0.bin"
		url1 := "https://files-wpa.chat.zalo.me/transfer/c1.bin"
		api.mu.Lock()
		api.chunks[url0] = blob0
		api.chunks[url1] = blob1
		api.mu.Unlock()

		// Deliver upstream transfer_sync2 control events asynchronously (real numeric DeviceType.Mobile=0 & BatchType 2/1).
		go func() {
			time.Sleep(15 * time.Millisecond)
			mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":%q,"status":%d,"fromDevice":%d}`, syncID, MobileStatusWaitingConfirm, zalo.SyncV2DeviceMobile)))
			mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":%q,"status":%d,"fromDevice":%d}`, syncID, MobileStatusConfirmed, zalo.SyncV2DeviceMobile)))
			b0, _ := json.Marshal(map[string]any{
				"syncId": syncID, "idx": 0, "isLast": false,
				"batchType": zalo.SyncV2BatchMetadataEmbedded,
				"msgUrl":    url0,
				"scopes":    []map[string]any{{"partition": "group/500", "from": 0, "to": 1700000006000}},
				"err":       0,
			})
			b1, _ := json.Marshal(map[string]any{
				"syncId": syncID, "idx": 1, "isLast": true,
				"batchType": zalo.SyncV2BatchMessage,
				"msgUrl":    url1,
				"scopes":    []map[string]any{{"partition": "oneone/200", "from": 0, "to": 1700000008000}},
				"err":       0,
			})
			mgr.HandleControlEvent("transfer_sync2", "upload_batch", b0)
			mgr.HandleControlEvent("transfer_sync2", "upload_batch", b1)
		}()

		return json.RawMessage(fmt.Sprintf(`{"syncId":%q}`, syncID)), nil
	}

	snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{
		Mode:             ModePhoneTransferV2,
		SyncV2DBType:     "message",
		MediaSyncActions: []any{map[string]any{"msgId": bigID, "action": "sync"}},
	})
	if err != nil {
		t.Fatalf("RunPhoneTransfer V2 failed: %v", err)
	}
	if snap.State != TransferCompleted || !snap.ImportedCommitted || !snap.AckSent || snap.ProgressPercent != 100 {
		t.Fatalf("unexpected completed snapshot: %+v", snap)
	}
	if snap.ReceivedBytes <= 0 || snap.ReceivedChunks != 2 || snap.TotalChunks != 2 || snap.ImportedMessages != 3 || snap.RecallsApplied != 1 {
		t.Fatalf("unexpected counts in snapshot: %+v", snap)
	}
	// Verify ACK (WS 591 reason=1 SyncSuccess, toDevice=0 Mobile) and SyncMediaAction were sent.
	if api.callCount("GetBackupMsgInfo") != 0 || api.callCount("RequestTransferSyncV2") != 1 || api.callCount("WS:591") != 1 || api.callCount("SyncMediaAction") != 1 {
		t.Fatalf("unexpected API call sequence: %v", api.calls)
	}
	ackData := api.wsCalls[0].payload["data"].(map[string]any)
	if ackData["reason"] != SyncDisposeSyncSuccess || ackData["syncId"] != "srv-sync-v2-888" || ackData["toDevice"] != zalo.SyncV2DeviceMobile {
		t.Fatalf("unexpected WS 591 ACK payload: %+v", ackData)
	}
	// Verify ephemeral EK private key & session record were zeroed after completion.
	mgr.mu.Lock()
	if mgr.sync2EK.PrivateKey != nil || mgr.sync2SessionRec != nil {
		mgr.mu.Unlock()
		t.Fatal("Sync V2 ephemeral secrets must be zeroized after RunPhoneTransfer")
	}
	mgr.mu.Unlock()
	assertStagingEmpty(t, mgr.stagingDir)

	// Close & reopen encrypted archive to verify durable round-trip fidelity + encryption at rest.
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	rawDB, err := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawDB, []byte("Tin nhắn lịch sử >2^53")) {
		t.Fatal("plaintext leaked into encrypted history.db")
	}

	reopened, err := openArchive(root, "10001")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()

	gMsgs, err := reopened.page(t.Context(), "500", inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	if len(gMsgs) != 1 || gMsgs[0].ID != bigID || gMsgs[0].Quote != "Tin gốc được trích dẫn" || gMsgs[0].Extra == "" {
		t.Fatalf("expected exactly 1 visible group msg with >2^53 ID & metadata (tombstones excluded), got %+v", gMsgs)
	}
	uMsgs, err := reopened.page(t.Context(), "u200", inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	if len(uMsgs) != 1 || uMsgs[0].ID != "9007199254740993999" {
		t.Fatalf("expected 1 direct msg (TTL excluded), got %+v", uMsgs)
	}

	// Verify key lifecycle transitions occurred in order.
	for _, want := range []TransferState{TransferInspecting, TransferRequesting, TransferWaitingConfirm, TransferReceiving, TransferVerifying, TransferDecrypting, TransferImporting, TransferAcking, TransferCompleted} {
		if !slices.Contains(states, want) {
			t.Fatalf("missing expected state transition %q in %v", want, states)
		}
	}
}

func TestPhoneTransferV1PullMobileAndCrossDBHappyPath(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
	aesKey := mustRandomAESKey(t)
	var capturedPubKey string

	api.onPullV1 = func(payload map[string]any) (json.RawMessage, error) {
		// Verify upstream from_seq_id = maxSeq + 1 rule (compact-app-pc.pretty.js:601801).
		if payload["from_seq_id"] != int64(501) || payload["pc_name"] != "TEST-PC" || payload["imei"] != "test-imei-001" {
			t.Errorf("unexpected PullMobileMsg payload: %+v", payload)
		}
		capturedPubKey, _ = payload["public_key"].(string)
		go func() {
			time.Sleep(10 * time.Millisecond)
			ev, _ := json.Marshal(map[string]any{
				"pc_name": "TEST-PC", "public_key": capturedPubKey, "user_action": 1,
			})
			mgr.HandleControlEvent("syncmsgmb", "user_confirm", ev)
		}()
		return json.RawMessage(`{"sync_session":"cross-sess-42"}`), nil
	}

	api.onGetCrossDB = func(payload map[string]any) (json.RawMessage, error) {
		if payload["sync_session"] != "cross-sess-42" {
			t.Errorf("unexpected GetCrossDB sync_session: %+v", payload)
		}
		pkg := TransferPackagePayload{
			Version:     1,
			Domain:      DomainPhoneTransferPackage,
			AccountID:   "10001",
			SessionID:   "cross-sess-42",
			ChunkIndex:  0,
			TotalChunks: 1,
			Messages: []TransferMessageEntry{
				{ThreadID: "u300", Message: inbox.Message{ID: "v1-msg-1", UID: "300", Text: "Từ V1 CrossDB", At: 1700000200000}},
			},
		}
		// Use legacy 32-char MD5 checksum_code to prove MD5 + SHA-256 support.
		ct, desc := mustSealTestChunk(t, aesKey, capturedPubKey, pkg, "https://files-wpa.chat.zalo.me/crossdb/v1.bin", true)
		api.mu.Lock()
		api.chunks[desc.URL] = ct
		api.mu.Unlock()
		resp, _ := json.Marshal(map[string]any{
			"sync_session":  "cross-sess-42",
			"uid":           "10001",
			"url":           desc.URL,
			"file_name":     desc.FileName,
			"checksum_code": desc.Checksum,
			"public_key":    capturedPubKey,
			"encrypted_key": desc.EncryptedKey,
		})
		return resp, nil
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	snap, err := mgr.RunPhoneTransfer(ctx, PhoneTransferOptions{
		Mode: ModePhoneTransferV1,
		// The UI cannot know sync_session before PullMobileMsg returns it.
		FromSeq: 500,
		MinSeq:  10,
	})
	if err != nil {
		t.Fatalf("RunPhoneTransfer V1 failed: %v", err)
	}
	if snap.State != TransferCompleted || snap.ReceivedBytes <= 0 || snap.ImportedMessages != 1 || !snap.AckSent {
		t.Fatalf("unexpected V1 snapshot: %+v", snap)
	}
	if api.callCount("PullMobileMsg") != 1 || api.callCount("GetCrossDB") != 1 || api.callCount("DeleteMobileSnapshot") != 1 || api.callCount("ConfirmSyncMsg") != 0 {
		t.Fatalf("unexpected V1 API sequence: %v", api.calls)
	}
	msgs, err := a.page(t.Context(), "u300", inbox.Message{})
	if err != nil || len(msgs) != 1 || msgs[0].Text != "Từ V1 CrossDB" {
		t.Fatalf("V1 imported message missing: msgs=%+v err=%v", msgs, err)
	}
	assertStagingEmpty(t, mgr.stagingDir)
}

func TestPhoneTransferV1UsesLatePushedChunkAfterCrossDBTransientError(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
	mgr.confirmTimeout, mgr.receiveTimeout = time.Second, 4*time.Second
	aesKey := mustRandomAESKey(t)
	var capturedPubKey string
	api.onPullV1 = func(payload map[string]any) (json.RawMessage, error) {
		capturedPubKey, _ = payload["public_key"].(string)
		pkg := TransferPackagePayload{
			Version: 1, Domain: DomainPhoneTransferPackage, AccountID: "10001",
			SessionID: "late-crossdb", ChunkIndex: 0, TotalChunks: 1,
			Messages: []TransferMessageEntry{{ThreadID: "u301", Message: inbox.Message{
				ID: "v1-late-1", UID: "301", Text: "Đẩy trễ từ điện thoại", At: 1700000201000,
			}}},
		}
		ct, desc := mustSealTestChunk(t, aesKey, capturedPubKey, pkg, "", false)
		desc.InlineCipher = ct
		go func() {
			time.Sleep(20 * time.Millisecond)
			ev, _ := json.Marshal(map[string]any{
				"pc_name": "TEST-PC", "public_key": capturedPubKey, "user_action": 1,
			})
			mgr.HandleControlEvent("syncmsgmb", "user_confirm", ev)
			// Longer than both the confirmation timeout and the old 2 s
			// fallback after a transient get_crossdb failure.
			time.Sleep(2100 * time.Millisecond)
			mgr.PushChunk(desc)
		}()
		return json.RawMessage(`{"sync_session":"late-crossdb"}`), nil
	}
	api.onGetCrossDB = func(map[string]any) (json.RawMessage, error) {
		return nil, errors.New("mobile not ready yet")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	snap, err := mgr.RunPhoneTransfer(ctx, PhoneTransferOptions{Mode: ModePhoneTransferV1})
	if err != nil {
		t.Fatalf("late pushed V1 chunk should recover from transient GetCrossDB error: %v", err)
	}
	if snap.State != TransferCompleted || snap.ImportedMessages != 1 || snap.ReceivedChunks != 1 {
		t.Fatalf("unexpected late-push snapshot: %+v", snap)
	}
	msgs, err := a.page(t.Context(), "u301", inbox.Message{})
	if err != nil || len(msgs) != 1 || msgs[0].Text != "Đẩy trễ từ điện thoại" {
		t.Fatalf("late-pushed message missing: msgs=%+v err=%v", msgs, err)
	}
}

func TestPhoneTransferPCBackupRestoreHappyPathAndNoBackup(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")

	// Case 1: No backup available -> explicit TransferNoBackup state, zero DownloadPC calls.
	api.backupInfoRaw = json.RawMessage(`{"has_backup":false}`)
	snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePCBackupRestore})
	if !errors.Is(err, ErrTransferNoBackup) || snap.State != TransferNoBackup {
		t.Fatalf("expected ErrTransferNoBackup/TransferNoBackup, got err=%v state=%s", err, snap.State)
	}
	if api.callCount("DownloadPC") != 0 {
		t.Fatal("DownloadPC must not be called when GetBackupMsgInfo reports no backup")
	}

	// Case 2: Backup available -> GetBackupMsgInfo -> DownloadPC -> verify -> decrypt -> import -> ConfirmSyncMsg.
	api.backupInfoRaw = json.RawMessage(`{"has_backup":true,"uid":"10001","bkid":"bk-pc-77"}`)
	aesKey := mustRandomAESKey(t)
	api.onDownloadPC = func(payload map[string]any) (json.RawMessage, error) {
		pubKey, _ := payload["public_key"].(string)
		pkg := TransferPackagePayload{
			Version:     1,
			Domain:      DomainPCBackupPackage,
			AccountID:   "10001",
			SessionID:   "bk-pc-77",
			ChunkIndex:  0,
			TotalChunks: 1,
			Messages: []TransferMessageEntry{
				{ThreadID: "g888", Message: inbox.Message{ID: "pc-restore-1", UID: "10001", Self: true, Text: "Khôi phục từ sao lưu PC", At: 1700000300000}},
			},
		}
		ct, desc := mustSealTestChunk(t, aesKey, pubKey, pkg, "https://group-cm.chat.zalo.me/pc/dl/bk-pc-77.enc", false)
		api.mu.Lock()
		api.chunks[desc.URL] = ct
		api.mu.Unlock()
		resp, _ := json.Marshal(map[string]any{
			"syncId":        "bk-pc-77",
			"uid":           "10001",
			"url":           desc.URL,
			"checksum":      desc.Checksum,
			"public_key":    pubKey,
			"encrypted_key": desc.EncryptedKey,
		})
		return resp, nil
	}

	snap, err = mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{
		Mode:        ModePCBackupRestore,
		SyncSession: "bk-pc-77",
	})
	if err != nil {
		t.Fatalf("PC backup restore failed: %v", err)
	}
	if snap.State != TransferCompleted || snap.Domain != DomainPCBackupPackage || snap.ImportedMessages != 1 {
		t.Fatalf("unexpected PC backup restore snapshot: %+v", snap)
	}
	if api.callCount("DownloadPC") != 1 || api.callCount("ConfirmSyncMsg") != 1 {
		t.Fatalf("expected DownloadPC + ConfirmSyncMsg, got %v", api.calls)
	}
	msgs, err := a.page(t.Context(), "g888", inbox.Message{})
	if err != nil || len(msgs) != 1 || msgs[0].ID != "pc-restore-1" {
		t.Fatalf("restored PC backup message missing: %+v err=%v", msgs, err)
	}
	assertStagingEmpty(t, mgr.stagingDir)
}

func TestPhoneTransferChecksumAndAccountMismatchRejection(t *testing.T) {
	t.Run("checksum mismatch", func(t *testing.T) {
		a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)
		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			blob := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/1",
					Messages: []syncwire.Sync2Message{{SenderID: "1", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1000, GlobalID: "m1", Content: "tampered"}},
				}},
			})
			wantCS := sha256HexBytes(blob)
			// Flip a ciphertext byte after computing checksum!
			blob[len(blob)-1] ^= 0xFF
			u := "https://cdn.zalo.me/bad.bin"
			api.chunks[u] = blob
			desc := TransferChunkDescriptor{
				SessionID: "s-bad-cs", ChunkIndex: 0, TotalChunks: 1, IsLast: true,
				AccountID: "10001", URL: u, BatchType: "2", Checksum: wantCS,
			}
			resp, _ := json.Marshal(map[string]any{"syncId": "s-bad-cs", "chunks": []TransferChunkDescriptor{desc}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferChecksumMismatch) || snap.ErrorCode != TransferErrChecksumMismatch || snap.AckSent {
			t.Fatalf("expected checksum mismatch rejection without ACK, got err=%v snap=%+v", err, snap)
		}
		msgs, _ := a.page(t.Context(), "u1", inbox.Message{})
		if len(msgs) != 0 {
			t.Fatalf("corrupt chunk must import 0 messages, got %d", len(msgs))
		}
		assertStagingEmpty(t, mgr.stagingDir)
	})

	t.Run("account mismatch in descriptor", func(t *testing.T) {
		a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)
		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			blob := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/1",
					Messages: []syncwire.Sync2Message{{SenderID: "1", ClientID: 2, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1000, GlobalID: "m2", Content: "other user"}},
				}},
			})
			u := "https://cdn.zalo.me/other.bin"
			api.chunks[u] = blob
			desc := TransferChunkDescriptor{
				SessionID: "s-wrong-acct", ChunkIndex: 0, TotalChunks: 1, IsLast: true,
				AccountID: "99999", URL: u, BatchType: "2",
			}
			resp, _ := json.Marshal(map[string]any{"syncId": "s-wrong-acct", "chunks": []TransferChunkDescriptor{desc}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferAccountMismatch) || snap.ErrorCode != TransferErrAccountMismatch || snap.AckSent {
			t.Fatalf("expected account mismatch rejection, got err=%v snap=%+v", err, snap)
		}
		if api.callCount("DownloadChunk") != 0 {
			t.Fatal("account mismatch in descriptor must reject BEFORE downloading chunk")
		}
		msgs, _ := a.page(t.Context(), "u1", inbox.Message{})
		if len(msgs) != 0 {
			t.Fatal("cross-account chunk must never import messages")
		}
	})

	t.Run("ciphertext encrypted for another account key caught by real WASM decryption", func(t *testing.T) {
		a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)
		wrongPeer := newRealMobileSyncV2Peer(t)
		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			assertValidSyncV2Request(t, payload)
			// Encrypt to a DIFFERENT receiver IK/EK (cross-account ciphertext!), even though descriptor claims account 10001.
			wrongIKB64 := base64.StdEncoding.EncodeToString(wrongPeer.ik.PublicKey)
			blob := mobile.sealMetadataMsgChunk(t, wrongIKB64, wrongIKB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/1",
					Messages: []syncwire.Sync2Message{{SenderID: "1", ClientID: 3, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1000, GlobalID: "m3", Content: "spoofed"}},
				}},
			})
			u := "https://cdn.zalo.me/spoof.bin"
			api.chunks[u] = blob
			desc := TransferChunkDescriptor{
				SessionID: "s-spoof", ChunkIndex: 0, TotalChunks: 1, IsLast: true,
				AccountID: "10001", URL: u, BatchType: "2",
			}
			resp, _ := json.Marshal(map[string]any{"syncId": "s-spoof", "chunks": []TransferChunkDescriptor{desc}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferDecryptFailed) || snap.AckSent {
			t.Fatalf("expected real WASM decrypt failure for wrong-key ciphertext, got err=%v snap=%+v", err, snap)
		}
		msgs, _ := a.page(t.Context(), "u1", inbox.Message{})
		if len(msgs) != 0 {
			t.Fatal("spoofed chunk must never import messages")
		}
		assertStagingEmpty(t, mgr.stagingDir)
	})

	t.Run("public key mismatch rejected", func(t *testing.T) {
		_, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		api.onRequestV2 = func(_ map[string]any) (json.RawMessage, error) {
			desc := TransferChunkDescriptor{
				SessionID: "s-pk", ChunkIndex: 0, TotalChunks: 1, IsLast: true,
				AccountID: "10001", PublicKey: "MISMATCHED-PUBLIC-KEY",
				URL: "https://cdn.zalo.me/pk.bin", BatchType: "2",
			}
			resp, _ := json.Marshal(map[string]any{"syncId": "s-pk", "chunks": []TransferChunkDescriptor{desc}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferPublicKeyMismatch) || snap.ErrorCode != TransferErrPublicKeyMismatch {
			t.Fatalf("expected public key mismatch rejection, got err=%v snap=%+v", err, snap)
		}
	})
}

func TestPhoneTransferMidTransferCancelAndCleanup(t *testing.T) {
	t.Run("V2 mid-transfer cancel sends WS 591 UserCancel and cleans staging", func(t *testing.T) {
		_, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)
		chunk0Imported := make(chan struct{}, 1)

		mgr.onSnapshotChange = func(s TransferSnapshot) {
			if s.ReceivedChunks == 1 {
				select {
				case chunk0Imported <- struct{}{}:
				default:
				}
			}
		}

		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			syncID := "sync-cancel-v2"
			blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/10",
					Messages: []syncwire.Sync2Message{{SenderID: "10", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1000, GlobalID: "c0-m1", Content: "chunk 0"}},
				}},
			})
			u0 := "https://cdn.zalo.me/cancel-0.bin"
			api.mu.Lock()
			api.chunks[u0] = blob0
			api.mu.Unlock()
			go func() {
				time.Sleep(10 * time.Millisecond)
				mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":%q,"status":%d,"fromDevice":%d}`, syncID, MobileStatusConfirmed, zalo.SyncV2DeviceMobile)))
				b0, _ := json.Marshal(map[string]any{
					"syncId": syncID, "idx": 0, "totalChunks": 2, "isLast": false,
					"batchType": zalo.SyncV2BatchMetadataEmbedded,
					"msgUrl":    u0, "err": 0,
				})
				mgr.HandleControlEvent("transfer_sync2", "upload_batch", b0)
				// Deliberately never send chunk 1 so we cancel mid-transfer.
			}()
			return json.RawMessage(fmt.Sprintf(`{"syncId":%q}`, syncID)), nil
		}

		done := make(chan error, 1)
		go func() {
			_, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message"})
			done <- err
		}()

		select {
		case <-chunk0Imported:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for chunk 0 import")
		}

		cancelSnap, cerr := mgr.Cancel(t.Context(), "user_clicked_cancel")
		if cerr != nil {
			t.Fatalf("Cancel returned error: %v", cerr)
		}
		if cancelSnap.State != TransferCancelled || cancelSnap.AckSent {
			t.Fatalf("expected TransferCancelled without completion ACK, got %+v", cancelSnap)
		}

		select {
		case runErr := <-done:
			if !errors.Is(runErr, ErrTransferCancelled) {
				t.Fatalf("expected ErrTransferCancelled from RunPhoneTransfer, got %v", runErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("RunPhoneTransfer did not exit promptly after Cancel")
		}

		// Verify WS 591 was sent with reason=0 (UserCancel), never reason=1 (SyncSuccess).
		if api.callCount("WS:591") != 1 {
			t.Fatalf("expected exactly 1 WS:591 cancel call, got %d (%v)", api.callCount("WS:591"), api.calls)
		}
		cancelData := api.wsCalls[0].payload["data"].(map[string]any)
		if cancelData["reason"] != SyncDisposeUserCancel {
			t.Fatalf("expected reason=%d (UserCancel), got %+v", SyncDisposeUserCancel, cancelData)
		}
		assertStagingEmpty(t, mgr.stagingDir)

		// Verify ephemeral secrets were wiped.
		mgr.mu.Lock()
		if mgr.privKey != nil || mgr.sessionAESKey != nil || mgr.sync2EK.PrivateKey != nil || mgr.sync2SessionRec != nil {
			mgr.mu.Unlock()
			t.Fatal("ephemeral session secrets must be zeroized after Cancel")
		}
		mgr.mu.Unlock()
	})

	t.Run("V1 cancel while waiting confirm calls CancelPullMobileMsg", func(t *testing.T) {
		_, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		waiting := make(chan struct{}, 1)
		mgr.onSnapshotChange = func(s TransferSnapshot) {
			if s.State == TransferWaitingConfirm {
				select {
				case waiting <- struct{}{}:
				default:
				}
			}
		}

		done := make(chan error, 1)
		go func() {
			_, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1})
			done <- err
		}()

		select {
		case <-waiting:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for TransferWaitingConfirm")
		}

		if _, err := mgr.Cancel(t.Context(), "user_cancel_v1"); err != nil {
			t.Fatalf("Cancel V1 failed: %v", err)
		}
		<-done
		if api.callCount("CancelPullMobileMsg") != 1 || api.callCount("DeleteMobileSnapshot") != 0 {
			t.Fatalf("expected CancelPullMobileMsg=1 and DeleteMobileSnapshot=0, got %v", api.calls)
		}
	})
}

func TestPhoneTransferDuplicateChunkIdempotencyAndConflict(t *testing.T) {
	t.Run("identical duplicate chunk is idempotent", func(t *testing.T) {
		a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)

		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			syncID := "sync-dup-ok"
			blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID: "group/10",
					Messages: []syncwire.Sync2Message{
						{SenderID: "10", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: "dup-m1", Content: "First"},
						{SenderID: "10", ClientID: 2, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1002, GlobalID: "dup-m2", Content: "Second"},
					},
				}},
			})
			blob1 := mobile.sealMessageChunk(t, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID: "group/10",
					Messages: []syncwire.Sync2Message{
						// Intentional message-level overlap with chunk 0!
						{SenderID: "10", ClientID: 2, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1002, GlobalID: "dup-m2", Content: "Second"},
						{SenderID: "10", ClientID: 3, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1003, GlobalID: "dup-m3", Content: "Third"},
					},
				}},
			})
			u0, u1 := "https://cdn.zalo.me/dup0.bin", "https://cdn.zalo.me/dup1.bin"
			api.chunks[u0] = blob0
			api.chunks[u1] = blob1
			d0 := TransferChunkDescriptor{SessionID: syncID, ChunkIndex: 0, TotalChunks: 2, URL: u0, BatchType: "2", Checksum: sha256HexBytes(blob0)}
			d1 := TransferChunkDescriptor{SessionID: syncID, ChunkIndex: 1, TotalChunks: 2, IsLast: true, URL: u1, BatchType: "1", Checksum: sha256HexBytes(blob1)}
			// Return chunk 0 TWICE (identical checksum) followed by chunk 1.
			resp, _ := json.Marshal(map[string]any{"syncId": syncID, "chunks": []TransferChunkDescriptor{d0, d0, d1}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if err != nil {
			t.Fatalf("duplicate-chunk transfer failed: %v", err)
		}
		if snap.State != TransferCompleted || snap.DuplicateChunks != 1 || snap.ImportedMessages != 3 || snap.DeduplicatedMsgs != 1 {
			t.Fatalf("unexpected idempotency metrics: %+v", snap)
		}
		msgs, err := a.page(t.Context(), "10", inbox.Message{})
		if err != nil || len(msgs) != 3 {
			t.Fatalf("expected exactly 3 unique messages in archive, got %d (err=%v)", len(msgs), err)
		}
	})

	t.Run("conflicting duplicate chunk checksum is rejected", func(t *testing.T) {
		_, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)

		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			syncID := "sync-dup-conflict"
			blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "group/10",
					Messages: []syncwire.Sync2Message{{SenderID: "10", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: "c-m1", Content: "Original"}},
				}},
			})
			u0 := "https://cdn.zalo.me/c0.bin"
			api.chunks[u0] = blob0
			d0 := TransferChunkDescriptor{SessionID: syncID, ChunkIndex: 0, TotalChunks: 2, URL: u0, BatchType: "2", Checksum: sha256HexBytes(blob0)}
			d0Conflict := d0
			d0Conflict.Checksum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			resp, _ := json.Marshal(map[string]any{"syncId": syncID, "chunks": []TransferChunkDescriptor{d0, d0Conflict}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferChunkConflict) || snap.ErrorCode != TransferErrChunkConflict || snap.AckSent {
			t.Fatalf("expected ErrTransferChunkConflict without ACK, got err=%v snap=%+v", err, snap)
		}
	})
}

func TestPhoneTransferImportRollbackAndErrorRecovery(t *testing.T) {
	t.Run("SQLite rollback leaves zero partial messages or checkpoint advance", func(t *testing.T) {
		a, store, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)

		// Inject a commit-time failure inside the SQLite transaction.
		store.beforeCommitHook = func(_ *sql.Tx) error {
			return errors.New("simulated disk full before commit")
		}

		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID: "group/77",
					Messages: []syncwire.Sync2Message{
						{SenderID: "77", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 2001, GlobalID: "rb-1", Content: "must roll back 1"},
						{SenderID: "77", ClientID: 2, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 2002, GlobalID: "rb-2", Content: "must roll back 2"},
					},
				}},
			})
			u0 := "https://cdn.zalo.me/rb.bin"
			api.chunks[u0] = blob0
			d0 := TransferChunkDescriptor{SessionID: "sync-rb", ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: u0, BatchType: "2"}
			resp, _ := json.Marshal(map[string]any{"syncId": "sync-rb", "chunks": []TransferChunkDescriptor{d0}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferImportRollback) || snap.ErrorCode != TransferErrImportRollback || snap.ImportedCommitted || snap.AckSent {
			t.Fatalf("expected rollback failure, got err=%v snap=%+v", err, snap)
		}
		msgs, err := a.page(t.Context(), "77", inbox.Message{})
		if err != nil || len(msgs) != 0 {
			t.Fatalf("rolled-back transaction must leave 0 messages, got %d (err=%v)", len(msgs), err)
		}
		assertStagingEmpty(t, mgr.stagingDir)
	})

	t.Run("ACK failure enters AckPending and recovers across restart without duplicate import", func(t *testing.T) {
		a, _, api, mgr, root := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)

		// Make WS 591 ACK fail on first attempt.
		api.onSendWS = func(cmd uint16, _ map[string]any) (json.RawMessage, error) {
			if cmd == WSCmdSyncAckDeleteSession {
				return nil, errors.New("temporary socket disconnect during ACK")
			}
			return json.RawMessage(`{"err":0}`), nil
		}
		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/90",
					Messages: []syncwire.Sync2Message{{SenderID: "90", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 3001, GlobalID: "90071992547490001", Content: "imported before ACK failed"}},
				}},
			})
			u0 := "https://cdn.zalo.me/ack0.bin"
			api.chunks[u0] = blob0
			d0 := TransferChunkDescriptor{SessionID: "sync-ack-retry", ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: u0, BatchType: "2"}
			resp, _ := json.Marshal(map[string]any{"syncId": "sync-ack-retry", "chunks": []TransferChunkDescriptor{d0}})
			return resp, nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferAckFailed) || snap.State != TransferAckPending || !snap.ImportedCommitted || snap.AckSent || !snap.CanRetryAck {
			t.Fatalf("expected TransferAckPending with ImportedCommitted=true & AckSent=false, got err=%v snap=%+v", err, snap)
		}

		// Simulate orphaned staging dir left over from a crash + restart.
		orphanDir := filepath.Join(mgr.stagingDir, "session-crashed-old")
		if err := os.MkdirAll(orphanDir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(orphanDir, "chunk-00000.enc"), []byte("stale"), 0600); err != nil {
			t.Fatal(err)
		}

		if err := a.close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := openArchive(root, "10001")
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.close()

		api2 := newMockTransferAPI()
		mgr2 := NewPhoneTransferManager(PhoneTransferConfig{
			SelfID:     "10001",
			PCName:     "TEST-PC",
			IMEI:       "test-imei-001",
			StagingDir: filepath.Join(reopened.dir, "transfer-staging"),
			API:        api2,
			Store:      newArchiveTransferStore(reopened),
			Codec:      DefaultTransferCodec{},
		})

		cp, err := mgr2.RecoverOrphanedState()
		if err != nil || cp == nil || !cp.ImportedCommitted || cp.AckSent {
			t.Fatalf("expected recovered pending ACK checkpoint, got cp=%+v err=%v", cp, err)
		}
		assertStagingEmpty(t, mgr2.stagingDir)
		if mgr2.Snapshot().State != TransferAckPending {
			t.Fatalf("expected restored state TransferAckPending, got %s", mgr2.Snapshot().State)
		}

		finalSnap, err := mgr2.RetryPendingACK(t.Context())
		if err != nil || finalSnap.State != TransferCompleted || !finalSnap.AckSent {
			t.Fatalf("RetryPendingACK failed: err=%v snap=%+v", err, finalSnap)
		}
		if api2.callCount("WS:591") != 1 || api2.callCount("DownloadChunk") != 0 {
			t.Fatalf("RetryPendingACK must only send ACK without re-downloading: %v", api2.calls)
		}
		msgs, err := reopened.page(t.Context(), "u90", inbox.Message{})
		if err != nil || len(msgs) != 1 || msgs[0].ID != "90071992547490001" {
			t.Fatalf("expected single committed message after ACK recovery, got %+v err=%v", msgs, err)
		}
	})

	t.Run("mobile rejection, busy, low storage, logout statuses map cleanly", func(t *testing.T) {
		cases := []struct {
			status   int
			wantCode TransferErrorCode
		}{
			{MobileStatusUserReject, TransferErrMobileRejected},
			{MobileStatusMasterDeviceBusy, TransferErrMobileBusy},
			{MobileStatusMasterDeviceLowStorage, TransferErrMobileLowStorage},
			{MobileStatusMasterDeviceLogout, TransferErrMobileLogout},
		}
		for _, tc := range cases {
			_, _, api, mgr, _ := openTestTransferSetup(t, "10001")
			api.onRequestV2 = func(_ map[string]any) (json.RawMessage, error) {
				go func() {
					time.Sleep(10 * time.Millisecond)
					mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":"s-st","status":%d,"fromDevice":"Mobile"}`, tc.status)))
				}()
				return json.RawMessage(`{"syncId":"s-st"}`), nil
			}
			snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2})
			if err == nil || snap.ErrorCode != tc.wantCode || snap.AckSent {
				t.Fatalf("status=%d: expected error code %s, got err=%v snap=%+v", tc.status, tc.wantCode, err, snap)
			}
		}
	})
}

func TestPhoneTransferPCBackupUploadAndResume(t *testing.T) {
	a, store, api, mgr, _ := openTestTransferSetup(t, "10001")

	// Seed encrypted local archive with messages across direct & group threads.
	seed := []TransferMessageEntry{
		{ThreadID: "u401", Message: inbox.Message{ID: "bk-m1", UID: "10001", Self: true, Text: "Tin nhắn cá nhân sao lưu lên điện thoại 1", At: 1700001001000}},
		{ThreadID: "g402", Message: inbox.Message{ID: "bk-m2", UID: "20002", Sender: "An", Text: "Tin nhắn nhóm sao lưu lên điện thoại 2 với nội dung dài để tách thành nhiều chunk upload", At: 1700001002000}},
		{ThreadID: "g402", Message: inbox.Message{ID: "bk-m3", UID: "10001", Self: true, Text: "Tin nhắn nhóm thứ ba cho gói PC2Mobile backup kiểm định SHA-256", At: 1700001003000}},
	}
	if _, err := store.ImportTransferBatch(t.Context(), "10001", seed, nil); err != nil {
		t.Fatal(err)
	}

	// Fail on chunk 2 during first upload attempt to test resumable checkpointing.
	failChunk2 := true
	api.onUploadChunk = func(payload map[string]any, fileName string, content []byte) (json.RawMessage, error) {
		if fileName != "backup_chunk" {
			t.Errorf("expected upload fileName=backup_chunk, got %q", fileName)
		}
		var batch struct {
			ChunkID    int `json:"chunk_id"`
			TotalChunk int `json:"total_chunk"`
			Last       int `json:"last"`
			Size       int `json:"size"`
		}
		if err := json.Unmarshal([]byte(payload["batch_data"].(string)), &batch); err != nil {
			t.Errorf("invalid batch_data: %v", err)
		}
		if batch.ChunkID == 2 && failChunk2 {
			return nil, errors.New("simulated network drop on chunk 2")
		}
		api.mu.Lock()
		api.uploadedChunks[batch.ChunkID] = slices.Clone(content)
		api.uploadOrder = append(api.uploadOrder, batch.ChunkID)
		api.mu.Unlock()
		return json.RawMessage(`{"error_code":0}`), nil
	}

	// Attempt 1: fails on chunk 2; chunk 1 stays checkpointed, SignalRestore (633) NOT sent.
	snap1, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{ChunkSize: 180, RetryDelay: time.Millisecond})
	if err == nil || snap1.State != TransferFailed || snap1.UploadedChunks != 1 || snap1.AckSent {
		t.Fatalf("expected chunk-2 failure after chunk 1 uploaded, got err=%v snap=%+v", err, snap1)
	}
	if api.callCount("WS:631") != 1 || api.callCount("WS:630") != 1 || api.callCount("WS:633") != 0 {
		t.Fatalf("unexpected WS calls on failed upload: %v", api.calls)
	}

	// Attempt 2: Resume=true verifies cached file SHA-256, skips chunk 1, uploads chunk 2..N, then sends WS 633!
	failChunk2 = false
	snap2, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{Resume: true, ChunkSize: 180})
	if err != nil {
		t.Fatalf("resumed PC backup upload failed: %v", err)
	}
	if snap2.State != TransferCompleted || !snap2.AckSent || snap2.TotalChunks < 2 || snap2.UploadedChunks != snap2.TotalChunks {
		t.Fatalf("unexpected completed upload snapshot: %+v", snap2)
	}
	if api.callCount("WS:631") != 1 || api.callCount("WS:630") != 1 || api.callCount("WS:633") != 1 {
		t.Fatalf("resume must reuse existing bkid without recreating session and then signal restore: %v", api.calls)
	}
	// Verify chunk 1 was NOT re-uploaded on resume.
	if slices.Equal(api.uploadOrder[:2], []int{1, 1}) {
		t.Fatalf("chunk 1 should not be re-uploaded on valid resume: order=%v", api.uploadOrder)
	}

	// Reassemble all uploaded chunks on mock server, verify SHA-256 against WS 630 init metadata, and decrypt!
	var reassembled []byte
	for i := 1; i <= snap2.TotalChunks; i++ {
		reassembled = append(reassembled, api.uploadedChunks[i]...)
	}
	wantChecksum := api.lastInitMetadata["checksum"].(string)
	gotSum := sha256.Sum256(reassembled)
	if hex.EncodeToString(gotSum[:]) != wantChecksum {
		t.Fatalf("reassembled backup SHA-256 mismatch: got %x want %s", gotSum, wantChecksum)
	}
	clientSalt := api.lastInitMetadata["client_salt"].(string)
	bkid := api.lastInitMetadata["bkid"].(string)
	key, err := DefaultTransferCodec{}.DeriveBackupKey("srv-nonce-xyz", clientSalt, "10001")
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := DefaultTransferCodec{}.DecryptBackupPackage(key, "10001", bkid, reassembled)
	if err != nil {
		t.Fatalf("failed to decrypt uploaded PC backup package: %v", err)
	}
	if decrypted.AccountID != "10001" || len(decrypted.Messages) != 3 || decrypted.ThreadCount != 2 {
		t.Fatalf("unexpected decrypted backup package: %+v", decrypted)
	}
	assertStagingEmpty(t, mgr.stagingDir)

	// Verify corrupted resume file detection: write a checkpoint pointing to a
	// tampered file and confirm Resume=true rejects it and rebuilds a fresh backup.
	badFile := filepath.Join(mgr.stagingDir, "pc2mb-corrupt.enc")
	if err := transferWriteFileAtomic(badFile, []byte("tampered-bytes")); err != nil {
		t.Fatal(err)
	}
	_ = a.writeSetting(backupUploadPrefKey, BackupUploadCheckpoint{
		SessionID: "old-sess", BackupID: "corrupt", AccountID: "10001",
		FilePath: badFile, FileSize: int64(len("tampered-bytes")),
		Checksum:  "0000000000000000000000000000000000000000000000000000000000000000",
		ChunkSize: 180, TotalChunks: 1, LastUploadedChunk: 0,
	})
	snap3, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{Resume: true, ChunkSize: 180})
	if err != nil || snap3.State != TransferCompleted {
		t.Fatalf("corrupted resume fallback failed: err=%v snap=%+v", err, snap3)
	}
	if api.callCount("WS:631") != 2 {
		t.Fatalf("corrupted resume checkpoint must trigger fresh WS 631 session, got %d", api.callCount("WS:631"))
	}
	if _, err := os.Stat(badFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("corrupted resume file must be removed")
	}
}

func TestPhoneTransferOnSyncStateCorrelation(t *testing.T) {
	z := NewZaloTransferAPI(nil)
	key := fmt.Sprintf("%d:%s", WSCmdBackupCreateSession, "req-42")
	ch := make(chan wsSyncReply, 1)
	z.mu.Lock()
	z.pending[key] = ch
	z.mu.Unlock()

	matched := z.ResolveSyncStateReply(event.SyncState{
		Cmd: WSCmdBackupCreateSession,
		Raw: json.RawMessage(`{"reqId":"req-42","error_code":0,"data":{"bkid":"bk-99","server_nonce":"n1"}}`),
	})
	if !matched {
		t.Fatal("expected ResolveSyncStateReply to match pending req-42")
	}
	rep := <-ch
	if rep.err != nil || !bytes.Contains(rep.data, []byte("bk-99")) {
		t.Fatalf("unexpected WS reply: data=%s err=%v", string(rep.data), rep.err)
	}
}

func TestPhoneTransferNetworkHookRouting(t *testing.T) {
	_, _, _, mgr, _ := openTestTransferSetup(t, "10001")
	n := &network{}
	phoneTransferBindings.Store(n, &networkTransferBinding{mgr: mgr, unbind: func() {}})
	t.Cleanup(func() { releasePhoneTransferForNetwork(n) })

	// Set an active session ID so embedded control events are accepted.
	mgr.mu.Lock()
	mgr.mode = ModePhoneTransferV2
	mgr.state = TransferWaitingConfirm
	mgr.sessionID = "hook-sess-1"
	mgr.confirmCh = make(chan int, 2)
	mgr.mu.Unlock()

	// Route via registered cloudHook -> handleNetworkCloudUpdate -> HandleCloudUpdate.
	hookMu.RLock()
	ch := cloudHook
	hookMu.RUnlock()
	if ch == nil {
		t.Fatal("expected init() to register cloudHook in sync.go")
	}
	cloudRaw := json.RawMessage(`{"act_type":"transfer_sync2","act":"transfer_status","data":{"syncId":"hook-sess-1","status":4,"fromDevice":"Mobile"}}`)
	ch(n, event.CloudUpdate{Cmd: 620, Raw: cloudRaw})
	if got := mgr.Snapshot().MobileStatus; got != MobileStatusConfirmed {
		t.Fatalf("expected MobileStatusConfirmed (%d) via cloudHook, got %d", MobileStatusConfirmed, got)
	}

	// Route via registered syncStateHook -> handleNetworkSyncState -> HandleSyncState.
	hookMu.RLock()
	sh := syncStateHook
	hookMu.RUnlock()
	if sh == nil {
		t.Fatal("expected init() to register syncStateHook in sync.go")
	}
	syncRaw := json.RawMessage(`{"act_type":"transfer_sync2","act":"transfer_status","data":{"syncId":"hook-sess-1","status":1,"fromDevice":"Mobile"}}`)
	sh(n, event.SyncState{Cmd: WSCmdSyncRequest, Raw: syncRaw})
	if got := mgr.Snapshot().MobileStatus; got != MobileStatusActive {
		t.Fatalf("expected MobileStatusActive (%d) via syncStateHook, got %d", MobileStatusActive, got)
	}

	// Route nested Zalo PC cmd 600..603 controls[] batch format cleanly.
	batchRaw := json.RawMessage(`{"controls":[{"content":{"act_type":"transfer_sync2","act":"transfer_status","data":{"syncId":"hook-sess-1","status":2,"fromDevice":"Mobile"}}}]}`)
	sh(n, event.SyncState{Cmd: 600, Raw: batchRaw})
	if got := mgr.Snapshot().MobileStatus; got != MobileStatusIdle {
		t.Fatalf("expected MobileStatusIdle (%d) via controls[] batch, got %d", MobileStatusIdle, got)
	}
}

func TestPhoneTransferPCBackupUploadRetryAndSession212Reset(t *testing.T) {
	t.Run("retries on 112, 220, and timeout then succeeds; fails fast on non-retryable 403", func(t *testing.T) {
		_, store, api, mgr, _ := openTestTransferSetup(t, "10001")
		if _, err := store.ImportTransferBatch(t.Context(), "10001", []TransferMessageEntry{
			{ThreadID: "u1", Message: inbox.Message{ID: "r1", At: 1000, Text: "retry test payload"}},
		}, nil); err != nil {
			t.Fatal(err)
		}

		attempts := 0
		api.onUploadChunk = func(_ map[string]any, _ string, _ []byte) (json.RawMessage, error) {
			attempts++
			switch attempts {
			case 1:
				return json.RawMessage(`{"error_code":112}`), nil
			case 2:
				return json.RawMessage(`{"error_code":220}`), nil
			case 3:
				return nil, context.DeadlineExceeded
			default:
				return json.RawMessage(`{"error_code":0}`), nil
			}
		}

		snap, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{
			ChunkSize:        1024,
			MaxChunkRetries:  3,
			ChunkTimeout:     50 * time.Millisecond,
			ChunkTimeoutStep: 50 * time.Millisecond,
			ChunkTimeoutCap:  200 * time.Millisecond,
			RetryDelay:       time.Millisecond,
		})
		if err != nil || snap.State != TransferCompleted || attempts != 4 {
			t.Fatalf("expected 3 retries (112, 220, timeout) then success on attempt 4, got err=%v state=%s attempts=%d", err, snap.State, attempts)
		}

		// Non-retryable server error code (e.g. 403) must fail immediately with 0 retries.
		nonRetryAttempts := 0
		api.onUploadChunk = func(_ map[string]any, _ string, _ []byte) (json.RawMessage, error) {
			nonRetryAttempts++
			return json.RawMessage(`{"error_code":403}`), nil
		}
		snap2, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{
			ChunkSize:       1024,
			MaxChunkRetries: 3,
			RetryDelay:      time.Millisecond,
		})
		if err == nil || snap2.State != TransferFailed || nonRetryAttempts != 1 {
			t.Fatalf("expected immediate fail-fast (1 attempt) on non-retryable error 403, got err=%v state=%s attempts=%d", err, snap2.State, nonRetryAttempts)
		}
	})

	t.Run("server error 212 resets bkid/nonce/salt/chunk and restarts from CMD 631", func(t *testing.T) {
		_, store, api, mgr, _ := openTestTransferSetup(t, "10001")
		if _, err := store.ImportTransferBatch(t.Context(), "10001", []TransferMessageEntry{
			{ThreadID: "u2", Message: inbox.Message{ID: "r2", At: 2000, Text: "session 212 reset test payload with enough bytes for multiple chunks"}},
		}, nil); err != nil {
			t.Fatal(err)
		}

		sessionNum := 0
		api.onSendWS = func(cmd uint16, _ map[string]any) (json.RawMessage, error) {
			switch cmd {
			case WSCmdBackupCreateSession:
				sessionNum++
				return json.RawMessage(fmt.Sprintf(`{"err":0,"bkid":"bk-sess-%d","server_nonce":"nonce-%d"}`, sessionNum, sessionNum)), nil
			case WSCmdBackupInit:
				return json.RawMessage(fmt.Sprintf(`{"err":0,"bkid":"bk-sess-%d"}`, sessionNum)), nil
			case WSCmdBackupSignalRestore:
				return json.RawMessage(`{"err":0}`), nil
			default:
				return json.RawMessage(`{"err":0}`), nil
			}
		}

		var seenBKIDs []string
		triggered212 := false
		api.onUploadChunk = func(payload map[string]any, _ string, _ []byte) (json.RawMessage, error) {
			bkid, _ := payload["bkid"].(string)
			seenBKIDs = append(seenBKIDs, bkid)
			if !triggered212 && bkid == "bk-sess-1" {
				triggered212 = true
				return json.RawMessage(`{"error_code":212}`), nil
			}
			return json.RawMessage(`{"error_code":0}`), nil
		}

		snap, err := mgr.RunPCBackupUpload(t.Context(), PCBackupUploadOptions{
			ChunkSize:  128,
			RetryDelay: time.Millisecond,
		})
		if err != nil || snap.State != TransferCompleted || snap.BackupID != "bk-sess-2" {
			t.Fatalf("expected clean reset to bk-sess-2 and completion, got err=%v snap=%+v", err, snap)
		}
		if api.callCount("WS:631") != 2 || api.callCount("WS:630") != 2 || api.callCount("WS:633") != 1 {
			t.Fatalf("expected CMD 631x2, 630x2, 633x1 after 212 reset, got %v", api.calls)
		}
		if !slices.Contains(seenBKIDs, "bk-sess-1") || !slices.Contains(seenBKIDs, "bk-sess-2") {
			t.Fatalf("expected upload to start with bk-sess-1 and restart with bk-sess-2, got %v", seenBKIDs)
		}
		assertStagingEmpty(t, mgr.stagingDir)
	})
}
