package desktop

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func pinFallbackArchive(t *testing.T) *archive {
	t.Helper()
	a := pinnedClientJumpFixture(t)
	store := inbox.NewPrivate()
	store.Describe("41", "A", 1)
	store.Describe("42", "B", 1)
	groups.store = store
	t.Cleanup(func() { store.Close() })
	return a
}

func boardSnapshotFixture(t *testing.T, global string) inbox.Message {
	t.Helper()
	var row object
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"id":"711","type":2,"params":{"msg_type":1,"global_msg_id":%q,"client_msg_id":"801","senderUid":"555","senderName":"Hà","title":"Nội dung ghim","other":"unrelated-data"}}`, global)), &row); err != nil {
		t.Fatal(err)
	}
	pin := pinnedTopicItem(parseTopic(row))
	v, ok := pinDisplay(pin)
	if !ok || v.Sender != "Hà" || v.Title != "Nội dung ghim" || v.Kind != 1 || strings.Contains(pin.Extra, "unrelated-data") {
		t.Fatal("incomplete or overbroad pin snapshot")
	}
	return pin
}

func TestPinFallbackPreviewWhenNoArchivedTarget(t *testing.T) {
	_ = pinFallbackArchive(t)
	pin := boardSnapshotFixture(t, "0")
	groups.board = []inbox.Message{pin}
	before := groups.page[0].ID
	openPinnedTopicItem(0, 0)
	d := sheet
	if d == nil || d.pending == nil {
		t.Fatal("expected background lookup")
	}
	online.wg.Wait()
	if !d.poll() || sheet == nil {
		t.Fatal("missing board preview")
	}
	p, ok := sheet.panel.(*pinNoticePanel)
	if !ok || p.pin.TopicID != pin.TopicID || p.text != "Nội dung ghim" || p.id != "41" || sheet.title != "Tin nhắn" || sheet.write || len(sheet.rows) != 0 {
		t.Fatal("incorrect read-only pin presentation")
	}
	if groups.highlightID != "" || groups.detached || groups.page[0].ID != before || len(online.requests) > 0 {
		t.Fatal("preview changed history, read state or active page")
	}
}

func TestPinFallbackRejectsRevokedAmbiguousOrStaleData(t *testing.T) {
	for _, mode := range []string{"recalled", "local-delete", "global-alias-recalled", "ambiguous", "expired", "cleared", "unpin", "edited", "switched", "late-recall", "aborted", "unsupported", "target-arrives"} {
		t.Run(mode, func(t *testing.T) {
			a := pinFallbackArchive(t)
			pin := boardSnapshotFixture(t, "0")
			put := func(r ...record) {
				t.Helper()
				if err := a.flush(r); err != nil {
					t.Fatal(err)
				}
			}
			switch mode {
			case "recalled", "local-delete":
				put(record{id: "41", recall: true, msg: inbox.Message{ID: pin.ClientID, At: 50, Recalled: true, DeletedForMe: mode == "local-delete"}})
			case "global-alias-recalled":
				pin = boardSnapshotFixture(t, "920")
				m := oldPinnedMessage("500")
				m.GlobalID = "920"
				put(record{id: "41", msg: m}, record{id: "41", recall: true, msg: inbox.Message{ID: "500", At: 55, Recalled: true}})
			case "ambiguous":
				put(record{id: "41", msg: oldPinnedMessage("500")}, record{id: "41", msg: oldPinnedMessage("501")})
			case "expired":
				m := oldPinnedMessage("500")
				m.Expires = 60
				put(record{id: "41", msg: m})
			case "cleared":
				a.deletions.Store(model.ID("41"), inbox.DeletionBoundary{At: 710, ID: "900"})
			case "unsupported":
				pin.Extra = inbox.Extra{Version: 1, Type: model.MsgTypeText, Payload: json.RawMessage(`{"Kind":45,"HasTitle":true}`)}.Encode()
			}
			groups.board = []inbox.Message{pin}
			openPinnedTopicItem(0, 0)
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatal("missing async archive check")
			}
			online.wg.Wait()
			switch mode {
			case "unpin":
				groups.board = nil
			case "edited":
				groups.board[0].Text = "changed"
			case "switched":
				selected = 1
			case "late-recall":
				groups.store.Recall("41", model.ID(pin.ClientID))
			case "aborted":
				dismissSheet()
			case "target-arrives":
				groups.history = []inbox.Message{oldPinnedMessage("720")}
			}
			if mode != "aborted" {
				d.poll()
			}
			if mode == "target-arrives" {
				if groups.highlightID != "720" {
					t.Fatal("live match must win over preview")
				}
				return
			}
			if sheet != nil {
				if _, ok := sheet.panel.(*pinNoticePanel); ok {
					t.Error("unsafe fallback after rejected lookup")
				}
			}
			if groups.highlightID != "" || groups.detached || len(online.requests) != 0 {
				t.Error("unavailable target moved the reader or caused a write")
			}
		})
	}
}

func TestPinFallbackGlobalLookupThenClientAndRange(t *testing.T) {
	for _, mode := range []string{"pair", "exact", "alias", "remote", "outside"} {
		t.Run(mode, func(t *testing.T) {
			a := pinFallbackArchive(t)
			pin := boardSnapshotFixture(t, "920")
			groups.board = []inbox.Message{pin}
			var calls int
			online.c, _ = newBoardTestClient(t, "100", func(method, path string, _ map[string]any) (int, string) {
				calls++
				if method != "GET" || path != "/api/cm/rgetv2" {
					t.Error("unexpected network operation")
				}
				if mode == "remote" {
					return 200, `{"error_code":0,"data":{"groupId":"41","groupMsgs":[{"msgId":"500","globalMsgId":"920","idTo":"g41","uidFrom":"555","ts":2000,"msgType":"webchat","content":"Tin gốc"}]}}`
				}
				return 200, `{"error_code":0,"data":{"groupId":"41","groupMsgs":[]}}`
			})
			if mode != "remote" && mode != "outside" {
				m := oldPinnedMessage("500")
				if mode == "alias" {
					m.GlobalID = "920"
				}
				if mode == "exact" {
					m.ID = "920"
				}
				if err := a.flush([]record{{id: "41", msg: m}}); err != nil {
					t.Fatal(err)
				}
			}
			openPinnedTopicItem(0, 0)
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatal("no async lookup")
			}
			online.wg.Wait()
			d.poll()
			if (mode == "remote" || mode == "outside") != (calls == 1) || calls > 1 {
				t.Errorf("unexpected range count %d", calls)
			}
			if mode == "outside" {
				if sheet == nil {
					t.Fatal("no missing-range notice")
				}
				if _, ok := sheet.panel.(*pinNoticePanel); !ok {
					t.Fatal("missing range not shown as a board notice")
				}
			} else {
				want := "500"
				if mode == "exact" {
					want = "920"
				}
				if groups.highlightID != want || !groups.detached || groups.page[groups.pageOffset].ID != want {
					t.Fatalf("wrong restored row, highlight=%q", groups.highlightID)
				}
			}
		})
	}
}
