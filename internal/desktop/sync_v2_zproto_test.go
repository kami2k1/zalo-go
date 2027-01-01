package desktop

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestZProtoWasmRealSync2CryptoRoundTrip(t *testing.T) {
	eng, err := NewZProtoSyncEngine(t.Context())
	if err != nil {
		t.Fatalf("NewZProtoSyncEngine failed: %v", err)
	}
	defer eng.Close(t.Context())

	senderIK, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair(senderIK): %v", err)
	}
	receiverIK, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair(receiverIK): %v", err)
	}
	receiverEK, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatalf("GenerateEd25519KeyPair(receiverEK): %v", err)
	}
	t.Logf("WASM key lengths: pub=%d priv=%d ek_b64=%s",
		len(receiverEK.PublicKey), len(receiverEK.PrivateKey),
		base64.StdEncoding.EncodeToString(receiverEK.PublicKey))

	if len(senderIK.PublicKey) == 0 || len(senderIK.PrivateKey) == 0 {
		t.Fatalf("empty senderIK: pub=%d priv=%d", len(senderIK.PublicKey), len(senderIK.PrivateKey))
	}
	if bytes.Equal(receiverIK.PublicKey, receiverEK.PublicKey) {
		t.Fatal("distinct GenerateEd25519KeyPair calls produced identical public keys")
	}

	// Verify session ID calculation.
	sessID, err := eng.Sync2GetSessionID(t.Context(), senderIK.PublicKey, receiverIK.PublicKey, receiverEK.PublicKey)
	if err != nil {
		t.Fatalf("Sync2GetSessionID: %v", err)
	}
	if sessID == "" {
		t.Fatal("Sync2GetSessionID returned empty string")
	}
	t.Logf("WASM sessionId=%s", sessID)

	// Step 1: Mobile encrypts MetadataEmbedded chunk using PC's IK.pub + EK.pub.
	metaPlain := []byte("real-sync2-metadata-embedded-zstd-payload")
	metaEnc, err := eng.Sync2CreateMetadataCipher(
		t.Context(),
		metaPlain,
		senderIK.PublicKey,
		senderIK.PrivateKey,
		receiverIK.PublicKey,
		receiverEK.PublicKey,
		"",
	)
	if err != nil {
		t.Fatalf("Sync2CreateMetadataCipher: %v", err)
	}
	if len(metaEnc.Ciphertext) == 0 || len(metaEnc.SessionRecord) == 0 {
		t.Fatalf("empty metadata cipher output: ct=%d rec=%d", len(metaEnc.Ciphertext), len(metaEnc.SessionRecord))
	}

	// Step 2: PC decrypts MetadataEmbedded chunk using PC's IK + EK.priv -> recovers plaintext + SessionRecord.
	metaDec, err := eng.Sync2DecryptMetadata(
		t.Context(),
		metaEnc.Ciphertext,
		receiverIK.PublicKey,
		receiverIK.PrivateKey,
		receiverEK.PrivateKey,
		"",
	)
	if err != nil {
		t.Fatalf("Sync2DecryptMetadata: %v", err)
	}
	if !bytes.Equal(metaDec.Plaintext, metaPlain) {
		t.Fatalf("metadata plaintext mismatch: got=%q want=%q", metaDec.Plaintext, metaPlain)
	}
	if !bytes.Equal(metaDec.SenderIdentity, senderIK.PublicKey) {
		t.Fatalf("sender identity mismatch: got=%x want=%x", metaDec.SenderIdentity, senderIK.PublicKey)
	}
	if metaDec.SessionID != metaEnc.SessionID {
		t.Fatalf("sessionId mismatch: dec=%q enc=%q", metaDec.SessionID, metaEnc.SessionID)
	}

	// Step 3: Mobile encrypts subsequent Message chunk using sender's SessionRecord.
	msgPlain := []byte("real-sync2-message-batch-payload-with-unicode-tiếng-việt")
	msgEnc, err := eng.Sync2EncryptMessage(t.Context(), msgPlain, metaEnc.SessionRecord)
	if err != nil {
		t.Fatalf("Sync2EncryptMessage: %v", err)
	}
	if len(msgEnc.Ciphertext) == 0 {
		t.Fatal("empty message ciphertext")
	}

	// Step 4: PC decrypts Message chunk using receiver's SessionRecord from Step 2!
	msgDec, err := eng.Sync2DecryptMessage(t.Context(), msgEnc.Ciphertext, metaDec.SessionRecord)
	if err != nil {
		t.Fatalf("Sync2DecryptMessage: %v", err)
	}
	if !bytes.Equal(msgDec.Plaintext, msgPlain) {
		t.Fatalf("message plaintext mismatch: got=%q want=%q", msgDec.Plaintext, msgPlain)
	}

	// Step 5: Tampered ciphertext MUST fail decryption with ZProtoError!
	tampered := append([]byte(nil), msgEnc.Ciphertext...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, err := eng.Sync2DecryptMessage(t.Context(), tampered, metaDec.SessionRecord); err == nil {
		t.Fatal("expected tampered ciphertext to fail Sync2DecryptMessage")
	}

	// Step 6: Wrong EK private key MUST fail Sync2DecryptMetadata!
	wrongEK, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Sync2DecryptMetadata(t.Context(), metaEnc.Ciphertext, receiverIK.PublicKey, receiverIK.PrivateKey, wrongEK.PrivateKey, ""); err == nil {
		t.Fatal("expected wrong EK private key to fail Sync2DecryptMetadata")
	}
}

func TestZProtoWasmEd25519AgreementAndRepeatedCallsNoLeak(t *testing.T) {
	eng, err := DefaultZProtoSyncEngine()
	if err != nil {
		t.Fatalf("DefaultZProtoSyncEngine: %v", err)
	}
	kpA, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	kpB, err := eng.GenerateEd25519KeyPair(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// zprotoEd25519CalculateAgreement takes (privateKey [32B], publicKey [33B 0x05||DJB]).
	sharedAB, err := eng.Ed25519CalculateAgreement(t.Context(), kpA.PrivateKey, kpB.PublicKey)
	if err != nil {
		t.Fatalf("Ed25519CalculateAgreement(A,B): %v", err)
	}
	sharedBA, err := eng.Ed25519CalculateAgreement(t.Context(), kpB.PrivateKey, kpA.PublicKey)
	if err != nil {
		t.Fatalf("Ed25519CalculateAgreement(B,A): %v", err)
	}
	if len(sharedAB) != 32 || !bytes.Equal(sharedAB, sharedBA) {
		t.Fatalf("X25519 agreement mismatch: len=%d equal=%v", len(sharedAB), bytes.Equal(sharedAB, sharedBA))
	}

	// Repeated calls verify wasm-bindgen heap slot reuse and zero memory corruption.
	seen := make(map[string]struct{}, 32)
	for i := 0; i < 32; i++ {
		kp, err := eng.GenerateEd25519KeyPair(t.Context())
		if err != nil {
			t.Fatalf("iter %d: %v", i, err)
		}
		if len(kp.PublicKey) != 33 || kp.PublicKey[0] != 0x05 || len(kp.PrivateKey) != 32 {
			t.Fatalf("iter %d: unexpected key shape pub=%d(0x%02x) priv=%d", i, len(kp.PublicKey), kp.PublicKey[0], len(kp.PrivateKey))
		}
		k := string(kp.PublicKey)
		if _, dup := seen[k]; dup {
			t.Fatalf("iter %d: duplicate random public key", i)
		}
		seen[k] = struct{}{}
	}
}

func TestSyncChunkProtoZstdFramingRoundTrip(t *testing.T) {
	// 1. Conversation SyncChunk round-trip + wire discriminator.
	convIn := syncwire.Sync2ConversationChunk{
		Platform: syncwire.Sync2PlatformMobile,
		Conversations: []syncwire.Sync2Conversation{
			{ConvID: "5633974379338572435", ConvType: syncwire.Sync2ConvTypeOneOne, RespondedByMe: true, LastTS: 1735000001000, LastGlobalID: "9007199254741234567", LastClientID: 1735000001},
			{ConvID: "3639333039739039805", ConvType: syncwire.Sync2ConvTypeGroup, RespondedByMe: false, LastTS: 1735000002000, LastGlobalID: "9007199254747654321", LastClientID: 1735000002},
		},
	}
	convWire := syncwire.MarshalSync2ConversationChunk(convIn)
	if syncwire.IsSync2MessageChunkWire(convWire) {
		t.Fatal("IsSync2MessageChunkWire misclassified Conversation.SyncChunk as Message.SyncChunk")
	}
	convZstd, err := syncwire.CompressSyncV2Zstd(convWire)
	if err != nil || !syncwire.HasZstdMagic(convZstd) {
		t.Fatalf("CompressSyncV2Zstd(conv) failed: err=%v magic=%v", err, syncwire.HasZstdMagic(convZstd))
	}
	convUnzip, err := syncwire.DecompressSyncV2Zstd(convZstd, syncwire.MaxSyncV2DecompressedBytes)
	if err != nil {
		t.Fatalf("DecompressSyncV2Zstd(conv): %v", err)
	}
	convOut, err := syncwire.UnmarshalSync2ConversationChunk(convUnzip)
	if err != nil {
		t.Fatalf("UnmarshalSync2ConversationChunk: %v", err)
	}
	if convOut.Platform != syncwire.Sync2PlatformMobile || len(convOut.Conversations) != 2 {
		t.Fatalf("conv round-trip mismatch: %+v", convOut)
	}
	if convOut.Conversations[0].PartitionKey() != "oneone/5633974379338572435" || convOut.Conversations[1].PartitionKey() != "group/3639333039739039805" {
		t.Fatalf("unexpected partition keys: %q, %q", convOut.Conversations[0].PartitionKey(), convOut.Conversations[1].PartitionKey())
	}
	if convOut.Conversations[0].LastGlobalID != "9007199254741234567" || !convOut.Conversations[0].RespondedByMe {
		t.Fatalf("conv[0] field loss: %+v", convOut.Conversations[0])
	}

	// 2. Message SyncChunk round-trip with attachments, mentions, quote, properties, TTL, >2^53 GlobalID.
	catID := int32(42)
	attID := int32(7701)
	propSize := int32(14)
	msgIn := syncwire.Sync2MessageChunk{
		Platform: syncwire.Sync2PlatformMobile,
		Partitions: []syncwire.Sync2Partition{
			{
				ID: "group/3639333039739039805",
				Messages: []syncwire.Sync2Message{
					{
						SenderID:  "5633974379338572435",
						ClientID:  1735000010001,
						MsgStatus: syncwire.Sync2MsgStatusSeen,
						MsgType:   syncwire.Sync2MsgTypePhotoV2,
						Timestamp: 1735000010000,
						GlobalID:  "9007199254749998888",
						Content:   "Ảnh họp nhóm có dấu tiếng Việt 🎉",
						Meta: &syncwire.Sync2MetaData{
							Attachs: []syncwire.Sync2Attach{{
								Type:        strPtr("photo"),
								Href:        strPtr("https://f-zmp3.zdn.vn/photo.jpg"),
								Thumb:       strPtr("https://f-zmp3.zdn.vn/thumb.jpg"),
								Title:       strPtr("Meeting"),
								Description: strPtr("Board photo"),
								CatID:       &catID,
								ID:          &attID,
							}},
							Mentions: []syncwire.Sync2Mention{
								{UID: "668414719212752122", Pos: 0, Len: 5, Type: 0},
								{UID: "-1", Pos: 6, Len: 4, Type: 1},
							},
							Reference: &syncwire.Sync2Reference{Type: 1, Data: `{"k":"v"}`},
							Quote: &syncwire.Sync2Quote{
								OwnerID:     "668414719212752122",
								FromD:       "Minh",
								Msg:         "Nhớ gửi ảnh nhé",
								GlobalMsgID: "9007199254741110000",
								CliMsgID:    1735000009000,
								CliMsgType:  1,
								TS:          1735000009000,
							},
							Property: &syncwire.Sync2Properties{Size: &propSize, Ext: strPtr(`{"hd":1}`)},
						},
					},
				},
			},
		},
	}
	msgWire := syncwire.MarshalSync2MessageChunk(msgIn)
	if !syncwire.IsSync2MessageChunkWire(msgWire) {
		t.Fatal("IsSync2MessageChunkWire failed to recognize Message.SyncChunk")
	}
	msgZstd, err := syncwire.CompressSyncV2Zstd(msgWire)
	if err != nil {
		t.Fatalf("CompressSyncV2Zstd(msg): %v", err)
	}
	// Verify multi-frame 4-byte LE Vl framing round-trip.
	framed := syncwire.PackSyncV2Frames(convZstd, msgZstd)
	parts, err := syncwire.SplitSyncV2Frames(framed)
	if err != nil || len(parts) != 2 || !bytes.Equal(parts[0], convZstd) || !bytes.Equal(parts[1], msgZstd) {
		t.Fatalf("SplitSyncV2Frames mismatch: len=%d err=%v", len(parts), err)
	}
	if _, err := syncwire.SplitSyncV2Frames(framed[:len(framed)-1]); err == nil {
		t.Fatal("truncated Sync V2 frame stream must fail")
	}

	msgUnzip, err := syncwire.DecompressSyncV2Zstd(parts[1], syncwire.MaxSyncV2DecompressedBytes)
	if err != nil {
		t.Fatal(err)
	}
	msgOut, err := syncwire.UnmarshalSync2MessageChunk(msgUnzip)
	if err != nil {
		t.Fatalf("UnmarshalSync2MessageChunk: %v", err)
	}
	if len(msgOut.Partitions) != 1 || len(msgOut.Partitions[0].Messages) != 1 {
		t.Fatalf("unexpected decoded message chunk: %+v", msgOut)
	}
	gotMsg := msgOut.Partitions[0].Messages[0]
	if gotMsg.GlobalID != "9007199254749998888" || gotMsg.Content != "Ảnh họp nhóm có dấu tiếng Việt 🎉" ||
		gotMsg.Meta == nil || len(gotMsg.Meta.Attachs) != 1 || len(gotMsg.Meta.Mentions) != 2 || gotMsg.Meta.Quote == nil {
		t.Fatalf("decoded message lost metadata: %+v", gotMsg)
	}

	// Verify globalNoisedId collector excludes -1 and separates group vs user IDs.
	uIDs, gIDs := CollectSync2GlobalIDs(msgOut)
	if len(gIDs) != 1 || gIDs[0] != "3639333039739039805" || len(uIDs) != 2 {
		t.Fatalf("CollectSync2GlobalIDs mismatch: users=%v groups=%v", uIDs, gIDs)
	}
}

func TestSyncV2RealTwoPhaseConversationToMessageAndGIDResolution(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "8557700000000000123")
	mgr.rawUIN = "407430987"
	mobile := newRealMobileSyncV2Peer(t)

	// Map globalNoisedIds -> PC-noised IDs (simulating /api/gid/decrypt cmd 12054).
	api.onResolveGIDs = func(globalIDs []string) (map[string]model.ID, error) {
		m := map[string]model.ID{
			"gnoise_friend_1": "8557711111111111111",
			"gnoise_self":     "8557700000000000123",
		}
		out := make(map[string]model.ID)
		for _, id := range globalIDs {
			if pc, ok := m[id]; ok {
				out[id] = pc
			}
		}
		return out, nil
	}

	type capturedReq struct {
		syncID  string
		ik      string
		ek      string
		dbType  string
		tempKey string
		ussIdx  int
		queries []map[string]any
	}
	var reqs []capturedReq

	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		syncID, ikB64, ekB64, req := assertValidSyncV2Request(t, payload)
		rawData := payload["data"].(map[string]any)
		dbType, _ := req["type"].(string)
		tempKey, _ := rawData["tempKey"].(string)
		ussIdx, _ := rawData["ussidx"].(int)
		queries, _ := req["queries"].([]map[string]any)
		reqs = append(reqs, capturedReq{
			syncID: syncID, ik: ikB64, ek: ekB64, dbType: dbType,
			tempKey: tempKey, ussIdx: ussIdx, queries: queries,
		})

		switch dbType {
		case "conversation":
			// Phase 1: Mobile returns 2 conversations (1 direct + 1 group).
			convBlob := mobile.sealMetadataConvChunk(t, ikB64, ekB64, syncwire.Sync2ConversationChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Conversations: []syncwire.Sync2Conversation{
					{ConvID: "gnoise_friend_1", ConvType: syncwire.Sync2ConvTypeOneOne, LastTS: 1735000010000, LastGlobalID: "9007199254740001001"},
					{ConvID: "777888999", ConvType: syncwire.Sync2ConvTypeGroup, LastTS: 1735000020000, LastGlobalID: "9007199254740002002"},
				},
			})
			u := "https://files-wpa.chat.zalo.me/v2/conv-phase1.bin"
			api.mu.Lock()
			api.chunks[u] = convBlob
			api.mu.Unlock()
			go func() {
				time.Sleep(10 * time.Millisecond)
				mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":%q,"status":%d,"fromDevice":%d}`, syncID, MobileStatusConfirmed, zalo.SyncV2DeviceMobile)))
				b, _ := json.Marshal(map[string]any{
					"syncId": syncID, "idx": 0, "isLast": true,
					"batchType": zalo.SyncV2BatchMetadataEmbedded, "msgUrl": u, "err": 0,
				})
				mgr.HandleControlEvent("transfer_sync2", "upload_batch", b)
			}()
			return json.RawMessage(fmt.Sprintf(`{"syncId":%q}`, syncID)), nil

		case "message":
			// Phase 2: Fresh Mobile peer session using Phase 2's rotated EK + same persistent IK!
			msgBlob := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{
					{
						ID: "oneone/gnoise_friend_1",
						Messages: []syncwire.Sync2Message{
							{SenderID: "gnoise_friend_1", ClientID: 101, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1735000010000, GlobalID: "9007199254740001001", Content: "Chào PC từ Phase 2"},
							{SenderID: "gnoise_self", ClientID: 102, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1735000011000, GlobalID: "9007199254740001002", Content: "Tin của chính mình"},
						},
					},
					{
						ID: "group/777888999",
						Messages: []syncwire.Sync2Message{
							{SenderID: "gnoise_friend_1", ClientID: 201, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1735000020000, GlobalID: "9007199254740002002", Content: "Tin nhóm Phase 2"},
						},
					},
				},
			})
			u := "https://files-wpa.chat.zalo.me/v2/msg-phase2.bin"
			api.mu.Lock()
			api.chunks[u] = msgBlob
			api.mu.Unlock()
			go func() {
				time.Sleep(10 * time.Millisecond)
				b, _ := json.Marshal(map[string]any{
					"syncId": syncID, "idx": 0, "isLast": true,
					"batchType": zalo.SyncV2BatchMetadataEmbedded, "msgUrl": u, "err": 0,
				})
				mgr.HandleControlEvent("transfer_sync2", "upload_batch", b)
			}()
			return json.RawMessage(fmt.Sprintf(`{"syncId":%q}`, syncID)), nil
		default:
			t.Fatalf("unexpected Sync V2 dbType %q", dbType)
			return nil, nil
		}
	}

	// Default ModePhoneTransferV2 with no SyncV2DBType runs full 2-phase conversation -> message!
	snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{
		Mode:    ModePhoneTransferV2,
		TempKey: "one-time-qr-key",
	})
	if err != nil {
		t.Fatalf("2-phase Sync V2 failed: err=%v snap=%+v", err, snap)
	}
	if snap.State != TransferCompleted || snap.ImportedMessages != 3 || !snap.AckSent {
		t.Fatalf("unexpected 2-phase snapshot: %+v", snap)
	}
	if len(reqs) != 2 {
		t.Fatalf("expected 2 Sync V2 sessions (conversation then message), got %d", len(reqs))
	}
	if reqs[0].dbType != "conversation" || reqs[0].ussIdx != 0 || reqs[0].tempKey != "one-time-qr-key" {
		t.Fatalf("unexpected Phase 1 request: %+v", reqs[0])
	}
	if reqs[1].dbType != "message" || reqs[1].ussIdx != 1 || reqs[1].tempKey != "one-time-qr-key" || len(reqs[1].queries) != 2 {
		t.Fatalf("unexpected Phase 2 request: %+v", reqs[1])
	}
	for _, r := range reqs {
		if len(r.queries) == 0 || r.queries[0]["limit"] != syncV2All || r.queries[0]["from"] != int64(0) {
			t.Fatal("an arbitrary local page limit truncated the remote prepare query")
		}
	}
	if reqs[0].ik != reqs[1].ik {
		t.Fatal("persistent identity key (ik) must stay identical across Sync V2 phases")
	}
	if reqs[0].ek == reqs[1].ek || reqs[0].syncID == reqs[1].syncID {
		t.Fatal("ephemeral key (ek) and syncId must rotate for Phase 2 message session")
	}
	// Both Phase 1 and Phase 2 sessions must be disposed via WS 591!
	if api.callCount("WS:591") != 2 {
		t.Fatalf("expected 2 WS:591 dispose calls (Phase 1 + Phase 2), got %d", api.callCount("WS:591"))
	}

	// Verify GID resolution mapped gnoise_friend_1 -> PC-noised u8557711111111111111!
	// archive.page() returns messages newest-first (DESC by timestamp).
	dmMsgs, err := a.page(t.Context(), "u8557711111111111111", inbox.Message{})
	if err != nil || len(dmMsgs) != 2 {
		t.Fatalf("expected 2 resolved DM messages under u8557711111111111111, got %+v err=%v", dmMsgs, err)
	}
	if !dmMsgs[0].Self || dmMsgs[0].UID != "8557700000000000123" || dmMsgs[0].Text != "Tin của chính mình" {
		t.Fatalf("expected resolved self message at newest index 0, got %+v", dmMsgs[0])
	}
	if dmMsgs[1].Self || dmMsgs[1].UID != "8557711111111111111" || dmMsgs[1].Text != "Chào PC từ Phase 2" {
		t.Fatalf("expected resolved friend message at index 1, got %+v", dmMsgs[1])
	}
	grpMsgs, err := a.page(t.Context(), "777888999", inbox.Message{})
	if err != nil || len(grpMsgs) != 1 || grpMsgs[0].Text != "Tin nhóm Phase 2" {
		t.Fatalf("expected 1 group message under desktop group 777888999, got %+v err=%v", grpMsgs, err)
	}
}

func TestSyncV2OutOfOrderMessageBeforeMetadataEmbedded(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
	mobile := newRealMobileSyncV2Peer(t)

	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		syncID, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
		// Encrypt idx=0 as handshake-only MetadataEmbedded (empty plaintext, partition "metadata_<syncId>")
		// and idx=1 as Message chunk, then deliver idx=1 FIRST before idx=0!
		blobMeta := mobile.sealMetadataRaw(t, ikB64, ekB64, nil)
		blobMsg := mobile.sealMessageChunk(t, syncwire.Sync2MessageChunk{
			Platform: syncwire.Sync2PlatformMobile,
			Partitions: []syncwire.Sync2Partition{{
				ID:       "oneone/555",
				Messages: []syncwire.Sync2Message{{SenderID: "555", ClientID: 55, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1735000055000, GlobalID: "ooo-1", Content: "Tin đến trước MetadataEmbedded"}},
			}},
		})
		uMeta := "https://files-wpa.chat.zalo.me/v2/ooo-meta.bin"
		uMsg := "https://files-wpa.chat.zalo.me/v2/ooo-msg.bin"
		api.mu.Lock()
		api.chunks[uMeta] = blobMeta
		api.chunks[uMsg] = blobMsg
		api.mu.Unlock()

		go func() {
			time.Sleep(10 * time.Millisecond)
			// Deliver idx=1 (Message, isLast=true) BEFORE idx=0 (MetadataEmbedded)!
			b1, _ := json.Marshal(map[string]any{
				"syncId": syncID, "idx": 1, "isLast": true,
				"batchType": zalo.SyncV2BatchMessage,
				"msgUrl":    uMsg,
				"scopes":    []map[string]any{{"partition": "oneone/555", "from": 0, "to": 1735000056000}},
			})
			b0, _ := json.Marshal(map[string]any{
				"syncId": syncID, "idx": 0, "isLast": false,
				"batchType": zalo.SyncV2BatchMetadataEmbedded,
				"msgUrl":    uMeta,
				"scopes":    []map[string]any{{"partition": "metadata_" + syncID, "from": 0, "to": 0}},
			})
			mgr.HandleControlEvent("transfer_sync2", "upload_batch", b1)
			time.Sleep(20 * time.Millisecond)
			mgr.HandleControlEvent("transfer_sync2", "upload_batch", b0)
		}()
		return json.RawMessage(fmt.Sprintf(`{"syncId":%q}`, syncID)), nil
	}

	snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{
		Mode:            ModePhoneTransferV2,
		SyncV2DBType:    "message",
		SkipConfirmWait: true,
	})
	if err != nil || snap.State != TransferCompleted || snap.ImportedMessages != 1 {
		t.Fatalf("out-of-order Sync V2 failed: err=%v snap=%+v", err, snap)
	}
	msgs, err := a.page(t.Context(), "u555", inbox.Message{})
	if err != nil || len(msgs) != 1 || msgs[0].Text != "Tin đến trước MetadataEmbedded" {
		t.Fatalf("out-of-order message missing: %+v err=%v", msgs, err)
	}
	assertStagingEmpty(t, mgr.stagingDir)
}

func TestSyncV2ChecksumlessDuplicateAndConflictDetection(t *testing.T) {
	t.Run("checksumless identical retransmit is idempotent", func(t *testing.T) {
		a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)
		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			syncID, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			blob0 := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/301",
					Messages: []syncwire.Sync2Message{{SenderID: "301", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: "nocs-1", Content: "No checksum dup"}},
				}},
			})
			u0 := "https://files-wpa.chat.zalo.me/v2/nocs0.bin"
			api.chunks[u0] = blob0
			d0 := TransferChunkDescriptor{SessionID: syncID, ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: u0, BatchType: "2"}
			resp, _ := json.Marshal(map[string]any{"syncId": syncID, "chunks": []TransferChunkDescriptor{d0, d0}})
			return resp, nil
		}
		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if err != nil || snap.State != TransferCompleted || snap.DuplicateChunks != 1 || snap.ImportedMessages != 1 {
			t.Fatalf("checksumless duplicate failed: err=%v snap=%+v", err, snap)
		}
		msgs, _ := a.page(t.Context(), "u301", inbox.Message{})
		if len(msgs) != 1 {
			t.Fatalf("expected 1 message, got %d", len(msgs))
		}
	})

	t.Run("checksumless conflicting payload at same idx returns ErrTransferChunkConflict", func(t *testing.T) {
		_, _, api, mgr, _ := openTestTransferSetup(t, "10001")
		mobile := newRealMobileSyncV2Peer(t)
		api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
			syncID, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
			blobA := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/302",
					Messages: []syncwire.Sync2Message{{SenderID: "302", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: "conf-a", Content: "Payload A"}},
				}},
			})
			blobB := mobile.sealMessageChunk(t, syncwire.Sync2MessageChunk{
				Platform: syncwire.Sync2PlatformMobile,
				Partitions: []syncwire.Sync2Partition{{
					ID:       "oneone/302",
					Messages: []syncwire.Sync2Message{{SenderID: "302", ClientID: 2, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1002, GlobalID: "conf-b", Content: "Payload B"}},
				}},
			})
			api.chunks["https://files-wpa.chat.zalo.me/v2/a.bin"] = blobA
			api.chunks["https://files-wpa.chat.zalo.me/v2/b.bin"] = blobB
			d0a := TransferChunkDescriptor{SessionID: syncID, ChunkIndex: 0, TotalChunks: 2, URL: "https://files-wpa.chat.zalo.me/v2/a.bin", BatchType: "2"}
			d0b := TransferChunkDescriptor{SessionID: syncID, ChunkIndex: 0, TotalChunks: 2, URL: "https://files-wpa.chat.zalo.me/v2/b.bin", BatchType: "2"}
			resp, _ := json.Marshal(map[string]any{"syncId": syncID, "chunks": []TransferChunkDescriptor{d0a, d0b}})
			return resp, nil
		}
		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
		if !errors.Is(err, ErrTransferChunkConflict) || snap.ErrorCode != TransferErrChunkConflict {
			t.Fatalf("expected ErrTransferChunkConflict, got err=%v snap=%+v", err, snap)
		}
	})
}

func TestPhoneTransferInspectBackupInfoAcceptsRawUID(t *testing.T) {
	// Live regression fix: GetBackupMsgInfo returns Mobile's 9-digit rawUid ("407430987")
	// while PC's selfID is 19-digit noised ("8557700000000000123"). InspectBackupInfo
	// MUST NOT reject this as account_mismatch; it records RawUID metadata cleanly.
	_, _, api, mgr, _ := openTestTransferSetup(t, "8557700000000000123")
	api.backupInfoRaw = json.RawMessage(`{"has_backup":true,"uid":"407430987","bkid":"bk-rawuid-1","supports_sync_v2":true}`)

	info, err := mgr.InspectBackupInfo(t.Context())
	if err != nil {
		t.Fatalf("InspectBackupInfo rejected rawUid != selfID: %v", err)
	}
	if !info.Available || info.BackupID != "bk-rawuid-1" || info.RawUID != "407430987" {
		t.Fatalf("unexpected BackupMsgInfo: %+v", info)
	}
	if mgr.RawUID() != "407430987" {
		t.Fatalf("mgr.RawUID() = %q, want 407430987", mgr.RawUID())
	}
}

func TestSyncV1NativeZDB4ContainerReturnsExplicitUnsupportedError(t *testing.T) {
	cases := []struct {
		name  string
		bytes []byte
		want  syncwire.SyncV1ContainerKind
	}{
		{"$zdb header", []byte("$zdb\x00\x01\x02\x03payload"), syncwire.SyncV1ContainerZDB4},
		{"ZDB4 header", []byte("ZDB4uvf\x00payload"), syncwire.SyncV1ContainerZDB4},
		{"?ZDB4uvf header", []byte("?ZDB4uvf\x00payload"), syncwire.SyncV1ContainerZDB4},
		{"SQLite header", []byte("SQLite format 3\x00rest"), syncwire.SyncV1ContainerSQLite},
	}
	for _, tc := range cases {
		if got := syncwire.DetectSyncV1Container(tc.bytes); got != tc.want {
			t.Errorf("%s: DetectSyncV1Container = %q, want %q", tc.name, got, tc.want)
		}
	}

	codec := DefaultTransferCodec{}
	for _, sample := range [][]byte{[]byte("$zdb\x00data"), []byte("ZDB4uvf\x00data"), []byte("?ZDB4uvf\x00data")} {
		_, err := codec.DecryptChunk(nil, "407430987", "sess-v1", 0, sample)
		if !errors.Is(err, ErrTransferDecryptFailed) {
			t.Fatalf("DecryptChunk(%q) err = %v, want ErrTransferDecryptFailed", sample[:4], err)
		}
		if !strings.Contains(err.Error(), "db-cross-v4-native.node") {
			t.Fatalf("error should document exact native addon barrier: %v", err)
		}
		// User-facing Vietnamese status label must stay jargon-free!
		lbl := transferStatusLabel(TransferFailed, classifyTransferErr(err))
		if strings.Contains(lbl, "db-cross-v4") || strings.Contains(lbl, "ZDB4") || strings.Contains(lbl, "$zdb") {
			t.Fatalf("UI label leaked technical jargon: %q", lbl)
		}
	}
}

func TestSyncV2IntermediateSessionNeverAdvertisesFinalACK(t *testing.T) {
	testV2IntermediateSession(t, false)
}

func TestSyncV2FailedIntermediateACKStopsAndCanBeClosed(t *testing.T) {
	testV2IntermediateSession(t, true)
}

func testV2IntermediateSession(t *testing.T, reject bool) {
	_, store, api, mgr, _ := openTestTransferSetup(t, "10001")
	var requests, disposals int
	keys := make([]string, 31)
	for i := range keys {
		keys[i] = fmt.Sprintf("oneone/%d", 101+i)
	}
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		sid, ik, ek, req := assertValidSyncV2Request(t, payload)
		batch := req["queries"].([]map[string]any)
		if requests == 0 && len(batch) != 30 || requests == 1 && len(batch) != 1 {
			t.Fatalf("bad partition count %d", len(batch))
		}
		wantKey := ""
		if requests == 0 {
			wantKey = "first-only"
		}
		if payload["data"].(map[string]any)["tempKey"] != wantKey {
			t.Fatal("unexpected key on a later request within one database")
		}
		requests++
		p := newRealMobileSyncV2Peer(t)
		blob := p.sealMetadataMsgChunk(t, ik, ek, syncwire.Sync2MessageChunk{
			Platform: syncwire.Sync2PlatformMobile,
			Partitions: []syncwire.Sync2Partition{{ID: batch[0]["partition"].(string), Messages: []syncwire.Sync2Message{
				{SenderID: "301", ClientID: uint64(requests), MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: fmt.Sprint(600 + requests), Content: "one partition"},
			}}},
		})
		url := fmt.Sprintf("https://files-wpa.chat.zalo.me/v2/fixture%d.bin", requests)
		api.chunks[url] = blob
		desc := TransferChunkDescriptor{SessionID: sid, ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: url, BatchType: "2"}
		out, _ := json.Marshal(map[string]any{"syncId": sid, "chunks": []TransferChunkDescriptor{desc}})
		return out, nil
	}
	api.onSendWS = func(cmd uint16, payload map[string]any) (json.RawMessage, error) {
		if cmd != WSCmdSyncAckDeleteSession {
			t.Fatalf("unexpected command %d", cmd)
		}
		disposals++
		var cp TransferCheckpoint
		if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil {
			t.Fatal(err)
		}
		if reject {
			if cp.ImportedCommitted || cp.AckSent {
				t.Fatal("partial transfer was marked complete")
			}
			if disposals == 1 {
				return nil, fmt.Errorf("connection interrupted")
			}
			if payload["data"].(map[string]any)["reason"] != SyncDisposeSyncSuccess {
				t.Fatal("expected the same-process retry to preserve the intermediate close reason")
			}
			return json.RawMessage(`{"err":0}`), nil
		}
		if cp.ImportedCommitted != (disposals == 2) || cp.AckSent {
			t.Fatalf("wrong crash recovery during disposal %d: committed=%t, ack=%t", disposals, cp.ImportedCommitted, cp.AckSent)
		}
		return json.RawMessage(`{"err":0}`), nil
	}
	snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2Partitions: keys, TempKey: "first-only", SkipConfirmWait: true})
	if reject {
		if err == nil || snap.ErrorCode != TransferErrSessionClose || !snap.DisposePending || snap.CanStart || snap.ImportedMessages != 1 || requests != 1 || disposals != 1 {
			t.Fatalf("session continued after failed disposal: %+v %v", snap, err)
		}
		if !strings.Contains(mgr.transferReport(), "WS 591 · intermediate · error") {
			t.Fatal("missing failed RPC in report")
		}
		cp, e := mgr.RecoverOrphanedState()
		if e != nil || cp == nil || cp.DisposePending || cp.LastErrorCode != TransferErrPartial || disposals != 2 || !mgr.Snapshot().CanStart {
			t.Fatalf("retry cleanup %v %+v", e, cp)
		}
		return
	}
	if err != nil || requests != 2 || disposals != 2 || !snap.AckSent || snap.ImportedMessages != 2 {
		t.Fatalf("partition recovery: requests=%d disposals=%d imported=%d err=%v", requests, disposals, snap.ImportedMessages, err)
	}
}
