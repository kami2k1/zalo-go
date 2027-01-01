package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestPhoneTransferSyncMsgInfoRawUIDAuthenticatedByPublicKey(t *testing.T) {
	// Live failure repro (#532): PC-noised 19-digit selfID vs Mobile's 9-digit un-noised rawUid.
	const pcSelfID = model.ID("8557700000000000123")
	const mobileRawUID = model.ID("407430987")

	t.Run("matching public_key passes despite rawUid != selfID", func(t *testing.T) {
		a, _, api, mgr, _ := openTestTransferSetup(t, pcSelfID)
		aesKey := mustRandomAESKey(t)

		api.onPullV1 = func(payload map[string]any) (json.RawMessage, error) {
			pubKey, _ := payload["public_key"].(string)
			go func() {
				time.Sleep(10 * time.Millisecond)
				// Mobile pushes syncmsg_info with un-noised 9-digit rawUid and matching RSA public_key.
				pkg := TransferPackagePayload{
					Version:     1,
					Domain:      DomainPhoneTransferPackage,
					AccountID:   mobileRawUID,
					SessionID:   mgr.currentSessionID(),
					ChunkIndex:  0,
					TotalChunks: 1,
					Messages: []TransferMessageEntry{
						{ThreadID: "u4001", Message: inbox.Message{ID: "rawuid-m1", UID: "4001", Text: "Tin từ điện thoại", At: 1700001000000}},
					},
				}
				ct, desc := mustSealTestChunk(t, aesKey, pubKey, pkg, "https://files-wpa.chat.zalo.me/sync/rawuid.bin", true)
				api.mu.Lock()
				api.chunks[desc.URL] = ct
				api.mu.Unlock()

				ev, _ := json.Marshal(map[string]any{
					"uid":              mobileRawUID,
					"from_seq_id":      0,
					"is_full_transfer": 1,
					"file_name":        "backup.zdb",
					"url":              desc.URL,
					"checksum_code":    desc.Checksum,
					"public_key":       pubKey,
					"encrypted_key":    desc.EncryptedKey,
					"db_info":          `{"db_format":1,"backup_db":{"msg_thread":1,"msg_total":1}}`,
				})
				mgr.HandleControlEvent("syncmsgmb", "syncmsg_info", ev)
			}()
			return json.RawMessage(`{"error_code":0}`), nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1})
		if err != nil {
			t.Fatalf("syncmsg_info with rawUid != selfID failed: err=%v snap=%+v", err, snap)
		}
		if snap.State != TransferCompleted || snap.ImportedMessages != 1 || !snap.AckSent {
			t.Fatalf("unexpected completed snapshot: %+v", snap)
		}
		if mgr.RawUID() != mobileRawUID {
			t.Fatalf("mgr.RawUID() = %q, want %q", mgr.RawUID(), mobileRawUID)
		}
		msgs, err := a.page(t.Context(), "u4001", inbox.Message{})
		if err != nil || len(msgs) != 1 || msgs[0].Text != "Tin từ điện thoại" {
			t.Fatalf("imported message mismatch: msgs=%+v err=%v", msgs, err)
		}
	})

	t.Run("syncmsg_info from another session is ignored", func(t *testing.T) {
		mgr := v1ControlReviewManager()
		badEv := json.RawMessage(`{"uid":"407430987","url":"https://files-wpa.chat.zalo.me/sync/badpk.bin","public_key":"DIFFERENT-SESSION-KEY"}`)
		mgr.HandleControlEvent("syncmsgmb", "syncmsg_info", badEv)
		if len(mgr.batchCh) != 0 || len(mgr.batchErrCh) != 0 || mgr.RawUID() != "" {
			t.Fatal("an old/device-other sync result was routed into the active transfer")
		}
	})

	t.Run("SQLite ChatContent V1 chunk decodes cleanly", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "chatcontent.db")
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec(`CREATE TABLE ChatContent (SenderId TEXT, GlbMsgId TEXT, CliMsgId TEXT, MsgContent TEXT, MsgType TEXT, TimeStamp INTEGER, TTL INTEGER, MsgStatus INTEGER)`)
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		_, err = db.Exec(`INSERT INTO ChatContent VALUES ('407430987','g-1','c-1','Chào từ SQLite','webchat',1700005000000,0,1)`)
		if err != nil {
			db.Close()
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		rawDB, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(rawDB)
		cs := hex.EncodeToString(sum[:])

		a, _, api, mgr, _ := openTestTransferSetup(t, pcSelfID)
		// The selected profile can have space while the system drive is full.
		// A missing system temp directory must not affect SQLite staging.
		missing := filepath.Join(a.dir, "unavailable")
		t.Setenv("TMP", missing)
		t.Setenv("TEMP", missing)
		t.Setenv("TMPDIR", missing)
		api.onPullV1 = func(payload map[string]any) (json.RawMessage, error) {
			pubKey, _ := payload["public_key"].(string)
			u := "https://files-wpa.chat.zalo.me/sync/chatcontent.db"
			api.mu.Lock()
			api.chunks[u] = rawDB
			api.mu.Unlock()
			go func() {
				time.Sleep(10 * time.Millisecond)
				ev, _ := json.Marshal(map[string]any{
					"uid":           mobileRawUID,
					"url":           u,
					"checksum_code": cs,
					"public_key":    pubKey,
				})
				mgr.HandleControlEvent("syncmsgmb", "syncmsg_info", ev)
			}()
			return json.RawMessage(`{}`), nil
		}

		snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV1})
		if err != nil || snap.State != TransferCompleted || snap.ImportedMessages != 1 {
			t.Fatalf("SQLite ChatContent sync failed: err=%v snap=%+v", err, snap)
		}
		msgs, err := a.page(t.Context(), "u407430987", inbox.Message{})
		if err != nil || len(msgs) != 1 || msgs[0].Text != "Chào từ SQLite" || !msgs[0].Self {
			t.Fatalf("SQLite ChatContent import mismatch: msgs=%+v err=%v", msgs, err)
		}
	})
}

func TestPhoneTransferV2MsgURLAndIdleWakeup592(t *testing.T) {
	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
	mobile := newRealMobileSyncV2Peer(t)

	var wakeCalled atomic.Int32
	var disposeToDevice atomic.Int32
	disposeToDevice.Store(-1)
	api.onSendWS = func(cmd uint16, payload map[string]any) (json.RawMessage, error) {
		switch cmd {
		case WSCmdSyncRequestMobileWakeUp:
			wakeCalled.Add(1)
		case WSCmdSyncAckDeleteSession:
			if d, ok := payload["data"].(map[string]any); ok {
				if td, ok := d["toDevice"].(int); ok {
					disposeToDevice.Store(int32(td))
				}
			}
		}
		return json.RawMessage(`{"err":0}`), nil
	}

	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
		syncID := "sync-v2-msgurl"
		blob := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
			Platform: syncwire.Sync2PlatformMobile,
			Partitions: []syncwire.Sync2Partition{{
				ID:       "oneone/77",
				Messages: []syncwire.Sync2Message{{SenderID: "77", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1700002000000, GlobalID: "v2-msgurl-1", Content: "Từ msgUrl V2"}},
			}},
		})
		u := "https://files-wpa.chat.zalo.me/v2/batch0.bin"
		api.mu.Lock()
		api.chunks[u] = blob
		api.mu.Unlock()

		go func() {
			time.Sleep(10 * time.Millisecond)
			// Simulate mobile going idle (status=2, numeric fromDevice=0 Mobile) -> triggers cmd 592 wakeup!
			mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":"sync-v2-msgurl","status":2,"fromDevice":%d}`, zalo.SyncV2DeviceMobile)))
			time.Sleep(25 * time.Millisecond)
			// Mobile confirms and delivers upload_batch using msgUrl (NO url, NO checksum, NO RSA key!).
			mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":"sync-v2-msgurl","status":4,"fromDevice":%d}`, zalo.SyncV2DeviceMobile)))
			b0, _ := json.Marshal(map[string]any{
				"syncId":    syncID,
				"idx":       0,
				"isLast":    true,
				"batchType": zalo.SyncV2BatchMetadataEmbedded,
				"msgUrl":    u,
				"scopes":    []map[string]any{{"partition": "oneone/77", "from": 0, "to": 1700003000000}},
				"err":       0,
			})
			mgr.HandleControlEvent("transfer_sync2", "upload_batch", b0)
		}()
		return json.RawMessage(`{"syncId":"sync-v2-msgurl"}`), nil
	}

	snap, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message"})
	if err != nil || snap.State != TransferCompleted || snap.ImportedMessages != 1 {
		t.Fatalf("V2 msgUrl transfer failed: err=%v snap=%+v", err, snap)
	}
	if wakeCalled.Load() < 1 {
		t.Fatalf("expected WS cmd 592 WakeUpMobileSync on MobileStatusIdle, calls=%d", wakeCalled.Load())
	}
	if disposeToDevice.Load() != zalo.SyncV2DeviceMobile {
		t.Fatalf("expected WS cmd 591 toDevice=%d, got %d", zalo.SyncV2DeviceMobile, disposeToDevice.Load())
	}
	msgs, err := a.page(t.Context(), "u77", inbox.Message{})
	if err != nil || len(msgs) != 1 || msgs[0].Text != "Từ msgUrl V2" {
		t.Fatalf("msgUrl imported message mismatch: msgs=%+v err=%v", msgs, err)
	}
}

func TestPhoneTransferBackgroundSurvivesModalClose(t *testing.T) {
	oldOnline, oldSheet, oldModalTitle, oldModalText, oldModalAction := online, sheet, modalTitle, modalText, modalAction
	defer func() {
		dismissSheet()
		transferStatusSheetRef = nil
		modalTitle, modalText, modalAction = oldModalTitle, oldModalText, oldModalAction
		online, sheet = oldOnline, oldSheet
	}()

	a, _, api, mgr, _ := openTestTransferSetup(t, "10001")
	mobile := newRealMobileSyncV2Peer(t)

	n := transferViewFixture(t, a, mgr, "u88")

	reqStarted := make(chan string, 1)
	releaseChunk := make(chan struct{})
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		_, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
		syncID := "sync-bg-modal-close"
		blob := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, syncwire.Sync2MessageChunk{
			Platform: syncwire.Sync2PlatformMobile,
			Partitions: []syncwire.Sync2Partition{{
				ID:       "oneone/88",
				Messages: []syncwire.Sync2Message{{SenderID: "88", ClientID: 1, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1700004000000, GlobalID: "bg-1", Content: "Đồng bộ chạy ngầm"}},
			}},
		})
		u := "https://files-wpa.chat.zalo.me/v2/bg0.bin"
		api.mu.Lock()
		api.chunks[u] = blob
		api.mu.Unlock()
		reqStarted <- ekB64

		go func() {
			<-releaseChunk
			mgr.HandleControlEvent("transfer_sync2", "transfer_status", json.RawMessage(fmt.Sprintf(`{"syncId":"sync-bg-modal-close","status":4,"fromDevice":%d}`, zalo.SyncV2DeviceMobile)))
			b0, _ := json.Marshal(map[string]any{
				"syncId": syncID, "idx": 0, "isLast": true,
				"batchType": zalo.SyncV2BatchMetadataEmbedded,
				"msgUrl":    u,
			})
			mgr.HandleControlEvent("transfer_sync2", "upload_batch", b0)
		}()
		return json.RawMessage(`{"syncId":"sync-bg-modal-close"}`), nil
	}

	if !startBackgroundPhoneTransfer(mgr, ModePhoneTransferV2) {
		t.Fatal("startBackgroundPhoneTransfer returned false")
	}
	if sheet == nil {
		t.Fatal("expected live transfer status sheet to open")
	}
	if sheet.cancel != nil {
		t.Fatal("transfer status sheet must NOT bind a cancel func to the sync context")
	}

	select {
	case <-reqStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("background transfer did not issue request")
	}

	// Simulate user closing the sheet (×, Esc, click outside, or "Thu gọn").
	dismissSheet()
	if sheet != nil {
		t.Fatal("dismissSheet did not close modal")
	}

	// Sync MUST still be running in the background, NOT cancelled!
	time.Sleep(30 * time.Millisecond)
	snap := mgr.Snapshot()
	if !isActiveTransferState(snap.State) {
		t.Fatalf("closing sheet cancelled background sync! state=%s err=%s", snap.State, snap.ErrorCode)
	}
	if banner := currentSyncV2Banner(); !banner.active || banner.kind != "transfer" {
		t.Fatalf("expected active ConvList transfer banner while running in background: %+v", banner)
	}

	// Allow mobile chunk to arrive while sheet is closed.
	close(releaseChunk)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if mgr.Snapshot().State == TransferCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st := mgr.Snapshot().State; st != TransferCompleted {
		t.Fatalf("background sync did not complete after modal close: state=%s", st)
	}
	// The ACK is durable, but the SDL thread has not consumed either the
	// final result or the local page yet. Neither may report success early.
	if b := currentSyncV2Banner(); b.tone == "success" {
		t.Fatal("completion shown before the archive callback")
	}
	nextTransferViewAction(t, n)()
	if b := currentSyncV2Banner(); b.tone == "success" {
		t.Fatal("completion shown before the active chat page was applied")
	}
	nextTransferViewAction(t, n)()
	if sheet != nil || len(groups.page) != 1 || groups.page[0].Text != "Đồng bộ chạy ngầm" {
		t.Fatal("active chat did not receive imported message with the sheet closed")
	}
	doneBanner := currentSyncV2Banner()
	if !doneBanner.active || doneBanner.tone != "success" || doneBanner.label != "Đồng bộ tin nhắn thành công" {
		t.Fatalf("unexpected completion ConvList banner: %+v", doneBanner)
	}
	msgs, err := a.page(t.Context(), "u88", inbox.Message{})
	if err != nil || len(msgs) != 1 || msgs[0].Text != "Đồng bộ chạy ngầm" {
		t.Fatalf("background sync message missing in archive: msgs=%+v err=%v", msgs, err)
	}

	// Verify explicit stop dialog uses confirmation modal rather than silent immediate cancel.
	confirmPhoneTransferStop(mgr)
	if modalTitle != "Dừng đồng bộ" || modalAction == nil {
		t.Fatalf("confirmPhoneTransferStop did not open confirmation modal: title=%q", modalTitle)
	}
}

func TestPhoneTransferFriendlyVietnameseErrorsNoJargonOrDuplication(t *testing.T) {
	forbidden := []string{"account_mismatch", "Sync V1", "Sync V2", "(ACK)", "checksum", "$zdb", "RSA", "AES-GCM"}
	codes := []TransferErrorCode{
		TransferErrAccountMismatch,
		TransferErrPublicKeyMismatch,
		TransferErrChecksumMismatch,
		TransferErrChunkConflict,
		TransferErrDecryptFailed,
		TransferErrPayloadInvalid,
		TransferErrImportRollback,
		TransferErrAckFailed,
		TransferErrMobileRejected,
		TransferErrMobileBusy,
		TransferErrMobileLowStorage,
		TransferErrMobileLogout,
		TransferErrNetwork,
		TransferErrCancelled,
		TransferErrSizeLimit,
	}
	for _, code := range codes {
		lbl := transferStatusLabel(TransferFailed, code)
		if lbl == "" || strings.Contains(lbl, string(code)) {
			t.Fatalf("code %q leaked raw code into status label: %q", code, lbl)
		}
		for _, bad := range forbidden {
			if strings.Contains(lbl, bad) {
				t.Fatalf("status label for %q leaked jargon %q: %q", code, bad, lbl)
			}
		}
	}
	for _, st := range []TransferState{
		TransferIdle, TransferInspecting, TransferRequesting, TransferWaitingConfirm,
		TransferReceiving, TransferVerifying, TransferDecrypting, TransferImporting,
		TransferAcking, TransferAckPending, TransferUploading, TransferCompleted,
		TransferCancelling, TransferCancelled,
	} {
		lbl := transferStatusLabel(st, "")
		for _, bad := range forbidden {
			if strings.Contains(lbl, bad) {
				t.Fatalf("status label for state %q leaked jargon %q: %q", st, bad, lbl)
			}
		}
	}

	// Verify failed status sheet never duplicates error text into both d.status and row detail.
	oldSheet := sheet
	defer func() {
		dismissSheet()
		transferStatusSheetRef = nil
		sheet = oldSheet
	}()
	_, _, _, mgr, _ := openTestTransferSetup(t, "10001")
	mgr.mu.Lock()
	mgr.setStateLocked(TransferFailed, TransferErrAccountMismatch, "chunk account 407430987 != active account 85577")
	mgr.mu.Unlock()

	openPhoneTransferStatusSheet(mgr)
	if sheet == nil {
		t.Fatal("openPhoneTransferStatusSheet did not open sheet")
	}
	if sheet.status != "" {
		t.Fatalf("failed status sheet must not duplicate error into sheet.status: %q", sheet.status)
	}
	errSeen := 0
	for _, r := range sheet.rows {
		combined := r.title + " " + r.detail
		for _, bad := range forbidden {
			if strings.Contains(combined, bad) {
				t.Fatalf("sheet row leaked jargon %q: %+v", bad, r)
			}
		}
		if strings.Contains(combined, "407430987") {
			t.Fatalf("sheet row leaked raw ErrorDetail: %+v", r)
		}
		if r.detail == mgr.Snapshot().StatusLabel {
			errSeen++
		}
	}
	if errSeen != 1 {
		t.Fatalf("expected friendly error rendered exactly once, got %d across rows=%+v", errSeen, sheet.rows)
	}
}

func TestPhoneTransferAuthenticatedDownloadOver16MiB(t *testing.T) {
	var sawCookie atomic.Bool
	payloadSize := (17 << 20) + 128 // 17 MiB > legacy 16 MiB cap
	bigPayload := bytes.Repeat([]byte{0x5A}, payloadSize)

	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "files-wpa.chat.zalo.me") {
			if req.Header.Get("Cookie") != "" || strings.HasPrefix(req.Header.Get("User-Agent"), "ZaloPC") {
				sawCookie.Store(true)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Request:    req,
				Body:       io.NopCloser(bytes.NewReader(bigPayload)),
			}, nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})
	api := NewZaloTransferAPI(client)
	got, err := api.DownloadChunk(t.Context(), "https://files-wpa.chat.zalo.me/sync/big-archive.zdb")
	if err != nil {
		t.Fatalf("DownloadChunk(>16 MiB) failed: %v", err)
	}
	if len(got) != payloadSize {
		t.Fatalf("downloaded %d bytes, want %d", len(got), payloadSize)
	}
	if !sawCookie.Load() {
		t.Fatal("DownloadChunk did not route through authenticated Zalo client")
	}
}

func TestMyDocumentsIdentityRealAvatarAndNeverOA(t *testing.T) {
	restore := saveSyncP2UIState()
	defer restore()

	const realAvatar = "https://s120-ava-talk.zadn.vn/0/0/2/7/12/120/mydocs_real.jpg"
	const sendToMeID = model.ID("999000777")
	var miniCalls atomic.Int32

	client := newSyncP2Client(t, "100", sendToMeID, func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "getminiprofiles") || strings.Contains(req.URL.Path, "getprofiles") {
			miniCalls.Add(1)
			// Even if server sends OA-like type=5 alongside real avatar, My Documents must NEVER become OA!
			body := fmt.Sprintf(`{"error_code":0,"data":{"%s":{"userId":"%s","displayName":"My Documents","avatar":"%s","type":5}}}`, sendToMeID, sendToMeID, realAvatar)
			return syncP2JSONResp(req, 200, body), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
	})

	if got := cloudOfMeDisplayName(client); got != "My Documents" {
		t.Fatalf("cloudOfMeDisplayName = %q, want %q", got, "My Documents")
	}
	if got := cloudOfMeIcon(client, false); got != "MyDocs_24_Line" {
		t.Fatalf("cloudOfMeIcon(false) = %q, want MyDocs_24_Line", got)
	}
	if got := cloudOfMeIcon(client, true); got != "MyDocs_24_Filled" {
		t.Fatalf("cloudOfMeIcon(true) = %q, want MyDocs_24_Filled", got)
	}

	s := inbox.NewPrivate()
	defer s.Close()
	tid, ok := ensureCloudOfMeStore(client, s)
	if !ok || tid != "u"+sendToMeID {
		t.Fatalf("ensureCloudOfMeStore = (%q, %v)", tid, ok)
	}
	installGroups(s, 4)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	online = startNetwork(ctx, client, &wg)
	defer func() {
		online.close()
		cancel()
		wg.Wait()
	}()

	// probePeerType MUST NOT skip send2me_id — it fetches the real avatar while keeping IsOA=false.
	online.probePeerType(tid)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		groups.refresh()
		if miniCalls.Load() >= 1 && len(groups.rows) > 0 && groups.rows[0].Avatar == realAvatar {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if miniCalls.Load() < 1 {
		t.Fatal("probePeerType skipped send2me_id instead of fetching real avatar")
	}
	groups.refresh()
	if len(groups.rows) == 0 {
		t.Fatal("expected My Documents row in groups")
	}
	row := groups.rows[0]
	if row.Name != "My Documents" {
		t.Fatalf("row.Name = %q, want %q", row.Name, "My Documents")
	}
	if row.Avatar != realAvatar {
		t.Fatalf("row.Avatar = %q, want %q", row.Avatar, realAvatar)
	}
	if row.IsOA || row.OAVerified || isThreadOAID(tid) {
		t.Fatalf("My Documents must NEVER be marked IsOA: row=%+v isThreadOAID=%v", row, isThreadOAID(tid))
	}
	if !isCloudThreadSlot(0) {
		t.Fatal("isCloudThreadSlot(0) = false for My Documents")
	}
	if !isCloudOfMeTitle("My Documents") || !isCloudOfMeTitle("Cloud của tôi") {
		t.Fatal("isCloudOfMeTitle must recognize both My Documents and legacy Cloud của tôi")
	}
}

func TestSyncSettingsTab3HasExactTwoRealZaloCards(t *testing.T) {
	restore := saveSyncP2UIState()
	defer restore()

	W, H = 960, 720
	c := newSyncP2ConfiguredClient(t, "100", "999", &zalo.PhoneSyncConfig{BackupEnabled: true, BackupTTLMS: 604800000}, func(*http.Request) (*http.Response, error) {
		t.Error("settings opened a network request")
		return nil, fmt.Errorf("unexpected")
	})
	online = &network{ctx: t.Context(), c: c}
	_, _, _, mgr, _ := openTestTransferSetup(t, "100")
	phoneTransferBindings.Store(online, &networkTransferBinding{mgr: mgr})
	defer releasePhoneTransferForNetwork(online)
	openSettingsModal(settingsTabSync)
	defer closeSettingsModal()
	if settingsUI.tab != settingsTabSync {
		t.Fatalf("expected settingsTabSync, got %d", settingsUI.tab)
	}
	if os.Getenv("TEST_GPU") == "" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	drawSettingsModal()

	hitIDs := make(map[string]bool)
	for _, h := range settingsUI.hits {
		if strings.HasPrefix(h.id, "sync:") {
			hitIDs[h.id] = true
		}
	}
	if !hitIDs["sync:phone2pc"] || !hitIDs["sync:pc2phone"] {
		t.Fatalf("Settings Tab 3 missing required 2 cards: hits=%v", hitIDs)
	}
	var first, second rect
	for _, h := range settingsUI.hits {
		if h.id == "sync:phone2pc" {
			first = h.r
		}
		if h.id == "sync:pc2phone" {
			second = h.r
		}
	}
	if first.X != second.X || second.Y < first.Y+first.H || first.H != 176 {
		t.Fatalf("overlapping cards %+v %+v", first, second)
	}
	if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" {
		snap(filepath.Join(dir, "sync-cards.png"))
	}
	settingsModalClick(int(second.X+30), int(second.Y+20))
	if sheet == nil || sheet.ok != "Bắt đầu sao lưu" || sheet.cancelLabel != "Để sau" || len(sheet.rows) != 2 || !strings.Contains(sheet.rows[1].title, "7 ngày") || mgr.Snapshot().State != TransferIdle {
		t.Fatal("backup skipped retention or user consent")
	}
	if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" {
		sheet.draw()
		snap(filepath.Join(dir, "backup-consent.png"))
	}
	keyDown(27, false)
	if sheet != nil || mgr.Snapshot().State != TransferIdle {
		t.Fatal("closing backup should not submit")
	}
	online = &network{ctx: t.Context()}
	openSettingsModal(settingsTabSync)
	drawSettingsModal()
	for _, h := range settingsUI.hits {
		if h.id == "sync:pc2phone" || strings.HasPrefix(h.id, "sync:version:") || h.id == "sync:autoLogin" {
			t.Fatalf("unexpected action %s", h.id)
		}
	}
	for _, removed := range []string{"sync:now", "sync:auto", "sync:groups", "sync:version:V1", "sync:version:V2", "sync:autoLogin"} {
		if hitIDs[removed] {
			t.Fatalf("Settings Tab 3 must NOT contain invented section hit %q: hits=%v", removed, hitIDs)
		}
	}
}

func TestSyncOptimisticStickerPreservesAnimationFields(t *testing.T) {
	restore := saveSyncP2UIState()
	defer restore()

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("201", "An", "")
	installGroups(s, 4)

	client := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"msgId":"9007199254749001","clientId":"cli-st-1"}}`), nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	n := startNetwork(ctx, client, &wg)
	defer func() {
		n.close()
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()

	st := model.StickerItem{
		ID:            7701,
		CateID:        33,
		Type:          3,
		Fkey:          2,
		StickerURL:    "https://sticker.zadn.vn/7701.png",
		StickerWebp:   "https://sticker.zadn.vn/7701.webp",
		StickerSprite: "https://sticker.zadn.vn/7701_sprite.png",
		StickerGifURL: "https://sticker.zadn.vn/7701.gif",
		TotalFrames:   16,
		Duration:      110,
		Ext:           2,
		EffectID:      5,
		Checksum:      "abc123",
		Text:          "Haha",
	}
	op := operation{
		action:   "sticker",
		id:       "u201",
		direct:   true,
		sticker:  st,
		clientID: "cli-st-1",
	}
	// Invoke handleFinished synchronously to verify optimistic sticker echo preserves all animation metadata.
	n.handleFinished(result{op: op, id: "9007199254749001"}, true, groups.rows[0])
	var gotCard *inbox.StickerCard
	page, _, _ := s.Page(0, -1, 10)
	for _, m := range page {
		if c := m.Card(); c.Sticker != nil && c.Sticker.StickerID == "7701" {
			gotCard = c.Sticker
			break
		}
	}
	if gotCard == nil {
		t.Fatal("optimistic sticker echo not found in inbox store")
	}
	if gotCard.TotalFrames != 16 || gotCard.FrameDurationMS != 110 || gotCard.Ext != 2 || gotCard.Fkey != 2 || gotCard.EffectID != 5 ||
		gotCard.SpriteURL != st.StickerSprite || gotCard.AnimURL != st.StickerWebp || gotCard.GifURL != st.StickerGifURL || gotCard.Type != 3 {
		t.Fatalf("optimistic sticker echo lost animation metadata: %+v", gotCard)
	}
}
