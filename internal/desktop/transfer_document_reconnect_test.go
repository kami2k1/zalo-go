package desktop

import (
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func TestPhoneDocumentsConnectBurstDoesNotQueueRepeatedRetries(t *testing.T) {
	for _, change := range []string{"same", "manual retry", "new transfer", "busy"} {
		t.Run(change, func(t *testing.T) {
			view := &transferHistoryUpdate{phase: transferViewPending, session: t.Context()}
			job := &documentRecovery{view: view}
			m := &PhoneTransferManager{uiHistory: view, recoveredDocuments: job}
			if m.connectedDocumentJobLocked() != nil || !job.connected {
				t.Fatal("connect during initial page was dropped")
			}
			job.offline = true
			if m.connectedDocumentJobLocked() != job || job.offline || job.connected {
				t.Fatal("did not claim pending network failure")
			}
			if m.connectedDocumentJobLocked() != nil || job.connected {
				t.Fatal("duplicate connect armed another retry before the current one failed")
			}
			job.offline = true
			switch change {
			case "manual retry":
				m.uiHistory = &transferHistoryUpdate{session: t.Context()}
			case "new transfer":
				m.uiStartGeneration++
			case "busy":
				m.workerActive = true
			}
			if got := m.connectedDocumentJobLocked(); (got == job) != (change == "same") {
				t.Fatal("next connection did not match the failed transfer")
			}
		})
	}
}

// The account has an accepted phone ACK and a second PC history page
// outstanding at shutdown. Reconnecting must only resume the old PC page.
func TestPhoneDocumentsReconnectResumesOfflineStartup(t *testing.T) {
	for _, mode := range []string{"after failure", "before SDL", "permission", "legacy", "new session"} {
		t.Run(mode, func(t *testing.T) {
			a, _, api, mgr, root := openTestTransferSetup(t, "100")
			mgr.sendToMeID = "999"
			if mode != "legacy" {
				prepareDocumentACK(t, mgr, ModePhoneTransferV2)
				if _, err := mgr.RetryPendingACK(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else if err := a.ensureDocumentJob("u999"); err != nil {
				t.Fatal(err)
			}
			job, err := a.readDocumentJob(t.Context())
			if err != nil || job == nil {
				t.Fatal("no pending job")
			}
			if err := a.flushPage(nil, &cloudCheckpoint{id: "999", direct: true, documents: job, next: cloudCursor{mid: "3000", old: true}}); err != nil {
				t.Fatal(err)
			}
			a = restartDocumentArchive(t, a, root)
			var calls atomic.Int32
			var available atomic.Bool
			c := newSyncP2Client(t, "100", "999", func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/social/profile/ping" {
					return syncP2JSONResp(req, 200, `{"error_code":0,"data":{}}`), nil
				}
				calls.Add(1)
				if req.URL.Path != "/api/cm/getoldv2" || decryptSyncP2QueryParams(t, req)["globalMsgId"] != "3000" {
					t.Errorf("retried a different route or cursor: %s", req.URL.Path)
					return syncP2JSONResp(req, 200, `{"error_code":110}`), nil
				}
				if !available.Load() {
					if mode == "permission" {
						return syncP2JSONResp(req, 200, `{"error_code":403,"error_message":"permission denied"}`), nil
					}
					return nil, errors.New("fixture connection interrupted")
				}
				return syncP2JSONResp(req, 200, `{"error_code":0,"data":{"groupId":"999","msgs":[{"msgId":"2900","ts":1500,"uidFrom":"0","idTo":"999","msgType":"webchat","content":"tail"}],"lastMsgId":"0","isOld":1,"hasMore":false}}`), nil
			})
			r := NewAccountPhoneTransferManager(c, a)
			n := transferViewFixture(t, a, r, "23")
			n.c, n.preloading = c, true
			n.connEvents = make(chan connectionEvent, 3)
			connect := func() {
				n.connEvents <- connectionEvent{connected: true, reconnected: true}
				n.connEvents <- connectionEvent{connected: true, reconnected: true}
				n.drainEvents(time.Now())
			}
			drain := func() {
				t.Helper()
				for range 8 {
					n.wg.Wait()
					select {
					case f := <-n.bgSyncActions:
						f()
					default:
						return
					}
				}
				t.Fatal("restart entered a callback loop")
			}
			runningSheet := sheet
			n.recoverPhoneTransfer(r)
			failed := nextTransferViewAction(t, n)
			before := calls.Load()
			if before == 0 {
				t.Fatal("startup did not try to load the outstanding page")
			}
			available.Store(true)
			if mode == "before SDL" {
				connect()
			}
			failed()
			drain()
			if mode == "new session" {
				n.bgSyncCancel()
			}
			if mode != "before SDL" {
				connect()
				drain()
			}
			connect()
			drain()
			reads := calls.Load() - before
			remaining, err := a.readDocumentJob(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if mode == "permission" || mode == "new session" {
				if reads != 0 || remaining == nil {
					t.Fatalf("unrelated reconnect retried an ineligible page: reads=%d", reads)
				}
				return
			}
			if reads != 1 || remaining != nil || sheet != runningSheet || r.presentationSnapshot().historyView != 0 {
				t.Fatalf("pending history not resolved exactly once after reconnect: reads=%d remains=%t phase=%d", reads, remaining != nil, r.presentationSnapshot().historyView)
			}
			wantACK := 1
			if mode == "legacy" {
				wantACK = 0
			}
			rows, err := a.page(t.Context(), "u999", inbox.Message{})
			if err != nil || len(rows) != 1 || rows[0].ID != "2900" || api.callCount("WS:591") != wantACK || slotByThreadID("u999") < 0 {
				t.Fatalf("resume lost the message or replayed an ACK: rows=%d err=%v", len(rows), err)
			}
		})
	}
}
