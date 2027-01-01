package desktop

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
	"zalo-go/internal/inbox"
)

func restartDocumentArchive(t *testing.T, a *archive, root string) *archive {
	t.Helper()
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openArchive(root, "100")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.close() })
	return reopened
}

func prepareDocumentACK(t *testing.T, mgr *PhoneTransferManager, mode TransferMode) {
	t.Helper()
	mgr.mode, mgr.state, mgr.sessionID = mode, TransferAckPending, "fixture"
	mgr.ackSent = false
	mgr.pubKeyEncoded = "fixture"
	mgr.importedCommitted, mgr.importedMessages = true, 1
	if err := mgr.store.WriteTransferCheckpoint(transferStatePrefKey, mgr.buildCheckpointLocked()); err != nil {
		t.Fatal(err)
	}
}

// Close after the phone ACK, before the callback can run on SDL. Close again
// after the first /cm page. Neither restart should send another remote ACK.
func TestPhoneDocumentsRestartBeforeSDLAndDuringHistory(t *testing.T) {
	for _, mode := range []TransferMode{ModePhoneTransferV1, ModePhoneTransferV2} {
		t.Run(string(mode), func(t *testing.T) {
			a, _, api, mgr, root := openTestTransferSetup(t, "100")
			mgr.sendToMeID = "999"
			// A cursor from an older manual download must not skip the new head.
			if err := a.flushPage(nil, &cloudCheckpoint{id: "999", direct: true, next: cloudCursor{mid: "2000", old: true}}); err != nil {
				t.Fatal(err)
			}
			prepareDocumentACK(t, mgr, mode)
			n := transferViewFixture(t, a, mgr, "23")
			openPhoneTransferStatusSheet(mgr)
			sheet.rows[1].pick()
			_ = nextTransferViewAction(t, n) // shutdown discards the queued UI work
			n.bgSyncCancel()
			if s := mgr.Snapshot(); !s.ImportedCommitted || !s.AckSent || s.State != TransferCompleted {
				t.Fatal("phone checkpoint was not committed")
			}
			recent, old := 0, 0
			offline := true
			c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
				p := decryptSyncP2QueryParams(t, req)
				switch {
				case req.URL.Path == "/api/cm/getrecentv2" && p["globalMsgId"] == zalo.MaxCloudMsgID:
					recent++
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[{"msgId":"9010","ts":1500,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"head"}],"lastMsgId":"9000","isOld":1,"hasMore":true}}`), nil
				case req.URL.Path == "/api/cm/getoldv2" && p["globalMsgId"] == "9000":
					old++
					if offline {
						return nil, errors.New("interrupted history")
					}
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[{"msgId":"8900","ts":1000,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"tail"}],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
				default:
					t.Errorf("unexpected history request %s", req.URL.Path)
					return nil, errors.New("unexpected request")
				}
			})
			for i := 0; i < 3; i++ {
				a = restartDocumentArchive(t, a, root)
				r := restartACKFixture(t, api, newArchiveTransferStore(a), "100")
				cp, err := r.RecoverOrphanedState()
				if err != nil || cp == nil || !cp.AckSent || r.Snapshot().CanRetryAck || len(api.calls) != 1 {
					t.Fatal("restart tried to dispose the phone session again")
				}
				oldBefore := old
				err = a.syncDocumentHistory(t.Context(), c, false)
				if i == 0 {
					if err == nil || recent != 1 || old == 0 {
						t.Fatalf("acknowledged import lost its pending history: recent=%d old=%d err=%v", recent, old, err)
					}
					offline = false
					// A manual cloud job may update the generic cursor independently.
					if err := a.flushPage(nil, &cloudCheckpoint{id: "999", direct: true, next: cloudCursor{mid: "3000", old: true}}); err != nil {
						t.Fatal(err)
					}
				} else if err != nil || recent != 1 || old-oldBefore != 2-i {
					t.Fatalf("wrong resume on restart %d recent=%d old=%d err=%v", i, recent, old, err)
				}
			}
			rows, err := a.page(t.Context(), "u999", inbox.Message{})
			if err != nil || len(rows) != 2 || rows[0].ID != "9010" || rows[1].ID != "8900" {
				t.Fatalf("missing or duplicate documents: count=%d err=%v", len(rows), err)
			}
		})
	}
}

func TestPhoneDocumentsACKAndPendingAreAtomic(t *testing.T) {
	a, store, api, mgr, _ := openTestTransferSetup(t, "100")
	prepareDocumentACK(t, mgr, ModePhoneTransferV2)
	_, err := a.db.Exec("CREATE TRIGGER document_write_failure BEFORE INSERT ON preferences WHEN NEW.k='" + pendingDocumentHistoryKey + "' BEGIN SELECT RAISE(ABORT,'fixture full'); END")
	if err != nil {
		t.Fatal(err)
	}
	s, err := mgr.RetryPendingACK(t.Context())
	if err == nil || !s.AckSent || s.State != TransferFailed || s.CanRetryAck || api.callCount("WS:591") != 1 {
		t.Fatalf("reported success despite lost document marker: state=%s calls=%d err=%v", s.State, len(api.calls), err)
	}
	var cp TransferCheckpoint
	if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil || cp.State == TransferCompleted || !cp.AckSent || cp.needsCompletionACK() {
		t.Fatal("partial ACK + document checkpoint commit")
	}
	if _, err := a.db.Exec("DROP TRIGGER document_write_failure"); err != nil {
		t.Fatal(err)
	}
	restarted := restartACKFixture(t, api, store, "100")
	saved, err := restarted.RecoverOrphanedState()
	if err != nil || saved == nil || saved.State != TransferCompleted || !saved.AckSent || restarted.Snapshot().CanRetryAck || api.callCount("WS:591") != 1 {
		t.Fatalf("lost ACK on retrying the local result: %v", err)
	}
	if job, err := a.readDocumentJob(t.Context()); err != nil || !job.matches(saved) {
		t.Fatal("local retry did not reinstall pending history")
	}
}

func TestPhoneDocumentsLoginRestoresHistoryBeforeSuccess(t *testing.T) {
	a, _, api, mgr, root := openTestTransferSetup(t, "100")
	mgr.sendToMeID = "999"
	prepareDocumentACK(t, mgr, ModePhoneTransferV2)
	if _, err := mgr.RetryPendingACK(t.Context()); err != nil {
		t.Fatal(err)
	}
	a = restartDocumentArchive(t, a, root)
	var reads atomic.Int32
	var available atomic.Bool
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/cm/getrecentv2" {
			t.Errorf("unexpected request %s", req.URL.Path)
			return nil, errors.New("unexpected request")
		}
		reads.Add(1)
		if !available.Load() {
			return syncP2JSONResp(req, 200, `{"error_code":-99,"error_message":"offline"}`), nil
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[{"msgId":"9010","ts":1500,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"head"}],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
	})
	r := NewAccountPhoneTransferManager(c, a)
	n := transferViewFixture(t, a, r, "23")
	n.c, n.preloading = c, true
	n.recoverPhoneTransfer(r)
	apply := nextTransferViewAction(t, n)
	if s := r.presentationSnapshot(); s.historyView != transferViewPending || !s.AckSent || s.CanRetryAck || currentSyncV2Banner().tone == "success" {
		t.Fatal("login published a stale success before reloading documents")
	}
	apply()
	nextTransferViewAction(t, n)()
	if s := r.presentationSnapshot(); s.historyView != transferViewFailed || s.CanRetryAck || !strings.Contains(s.StatusLabel, "My Documents") {
		t.Fatalf("missing retry for recovered history: state=%s label=%q", s.State, s.StatusLabel)
	}
	before := reads.Load()
	available.Store(true)
	openPhoneTransferStatusSheet(r)
	sheet.rows[2].pick()
	nextTransferViewAction(t, n)()
	if currentSyncV2Banner().tone == "success" {
		t.Fatal("success before list refreshed")
	}
	nextTransferViewAction(t, n)()
	if s := r.presentationSnapshot(); s.historyView != 0 || s.State != TransferCompleted || reads.Load() != before+1 || api.callCount("WS:591") != 1 || slotByThreadID("u999") < 0 {
		t.Fatalf("history was not published after retry: state=%s reads=%d", s.State, reads.Load())
	}
	if j, err := a.readDocumentJob(t.Context()); j != nil || err != nil {
		t.Fatal("completed marker survived history commit")
	}
}

func TestPhoneDocumentsLatePageCannotClearNewImport(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	mgr.sendToMeID = "999"
	prepareDocumentACK(t, mgr, ModePhoneTransferV1)
	if _, err := mgr.RetryPendingACK(t.Context()); err != nil {
		t.Fatal(err)
	}
	stale, err := a.readDocumentJob(t.Context())
	if err != nil || stale == nil {
		t.Fatal("missing first document marker")
	}
	prepareDocumentACK(t, mgr, ModePhoneTransferV2)
	if _, err := mgr.RetryPendingACK(t.Context()); err != nil {
		t.Fatal(err)
	}
	err = a.flushPage([]record{{id: "u999", msg: transferViewMessage("u999", "100", 1200)}}, &cloudCheckpoint{id: "999", direct: true, documents: stale})
	if !errors.Is(err, errDocumentHistorySuperseded) {
		t.Fatalf("stale page applied to a new job: %v", err)
	}
	active, err := a.readDocumentJob(t.Context())
	if err != nil || active == nil || active.Mode != ModePhoneTransferV2 || active.From != zalo.MaxCloudMsgID {
		t.Fatal("late result removed the new marker")
	}
	rows, err := a.page(t.Context(), "u999", inbox.Message{})
	if err != nil || len(rows) != 0 {
		t.Fatal("rejected page was not rolled back")
	}
}

func TestPhoneDocumentsResumeLegacyCursorAndRejectWrongTarget(t *testing.T) {
	a, _, _, _, _ := openTestTransferSetup(t, "100")
	if err := a.writeSetting(pendingDocumentHistoryKey, true); err != nil {
		t.Fatal(err)
	}
	if err := a.flushPage(nil, &cloudCheckpoint{id: "999", direct: true, next: cloudCursor{mid: "3000", old: true}}); err != nil {
		t.Fatal(err)
	}
	reads := 0
	c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
		reads++
		if req.URL.Path != "/api/cm/getoldv2" || decryptSyncP2QueryParams(t, req)["globalMsgId"] != "3000" {
			t.Fatal("old app marker did not resume the stored cursor")
		}
		return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[],"lastMsgId":"0","hasMore":false}}`), nil
	})
	if err := a.syncDocumentHistory(t.Context(), c, false); err != nil || reads != 1 {
		t.Fatalf("legacy job not resumed: %v reads=%d", err, reads)
	}
	if err := a.writeSetting(pendingDocumentHistoryKey, documentHistoryJob{Target: "u998", From: "3000"}); err != nil {
		t.Fatal(err)
	}
	if err := a.syncDocumentHistory(t.Context(), c, false); !errors.Is(err, ErrTransferAccountMismatch) || reads != 1 {
		t.Errorf("wrong target resumed: %v", err)
	}
	noTarget := newSyncP2Client(t, "100", "", func(*http.Request) (*http.Response, error) {
		t.Fatal("missing SendToMe issued a request")
		return nil, nil
	})
	if err := a.syncDocumentHistory(t.Context(), noTarget, false); !errors.Is(err, errDocumentHistory) {
		t.Fatalf("missing target reported success: %v", err)
	}
	if job, err := a.readDocumentJob(t.Context()); err != nil || job == nil || job.Target != "u998" {
		t.Fatal("missing identity discarded the pending job")
	}
}
