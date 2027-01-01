package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func pinnedClientJumpFixture(t *testing.T) *archive {
	t.Helper()
	searchJumpFixture(t)
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	owner := online
	owner.archive = a
	owner.c, _ = newBoardTestClient(t, "100", func(method, path string, _ map[string]any) (int, string) {
		t.Errorf("local pin lookup should not send %s %s", method, path)
		return 200, `{"error_code":0,"data":{"items":[]}}`
	})
	t.Cleanup(func() {
		if sheet != nil {
			dismissSheet()
		}
		owner.wg.Wait()
		if err := a.close(); err != nil {
			t.Error(err)
		}
	})
	groups.board = []inbox.Message{{TopicID: "711", ClientID: "801", UID: "555", Text: "old pin", Pinned: true}}
	return a
}

func oldPinnedMessage(mid string) inbox.Message {
	return inbox.Message{ID: mid, ClientID: "801", UID: "555", ThreadID: "41", Plain: true, Text: "original", At: 200}
}

func TestPinnedClientJumpPast256AfterImport(t *testing.T) {
	a := pinnedClientJumpFixture(t)
	target := oldPinnedMessage("500")
	second := oldPinnedMessage("499")
	second.ThreadID = "42"
	unrelated := oldPinnedMessage("501")
	unrelated.UID = "888"
	batch := []record{{id: "41", msg: target}, {id: "42", msg: second}, {id: "41", msg: unrelated}}
	for i := range 330 {
		m := inbox.Message{ID: fmt.Sprint(2000 + i), ClientID: fmt.Sprint(3000 + i), UID: "555", ThreadID: "41", At: 1000 + int64(i/300), Plain: true, Text: "newer"}
		batch = append(batch, record{id: model.ID("41"), msg: m})
	}
	if err := a.flush(batch); err != nil {
		t.Fatal(err)
	}
	var err error
	groups.history, err = a.windowLimit(t.Context(), "41", inbox.Message{}, false, 256)
	if err != nil || len(groups.history) != 256 {
		t.Fatalf("recent window len=%d, err=%v", len(groups.history), err)
	}
	openPinnedTopicItem(0, 0)
	d := sheet
	if d == nil || d.pending == nil {
		t.Fatal("missing asynchronous local lookup after tapping a pin outside the recent window")
	}
	online.wg.Wait()
	if !d.poll() || groups.highlightID != "500" || !groups.detached || groups.page[groups.pageOffset].ID != "500" || len(groups.board) != 1 {
		t.Fatalf("wrong pinned target: highlight=%q, detached=%v status=%q", groups.highlightID, groups.detached, d.status)
	}
}

func TestPinnedClientJumpRejectsAmbiguityAndStaleResults(t *testing.T) {
	for _, mode := range []string{"same-sender", "different-sender", "foreign", "recalled", "deleted", "expired", "stale-ram", "same-id-memory", "ram-only", "ram-collision", "switched", "late-duplicate", "late-recall", "late-delete", "late-clear", "closed", "membership", "cancel", "archive-replaced", "store-replaced"} {
		t.Run(mode, func(t *testing.T) {
			a := pinnedClientJumpFixture(t)
			target := oldPinnedMessage("500")
			batch := []record{{id: "41", msg: target}}
			switch mode {
			case "same-sender":
				batch = append(batch, record{id: "41", msg: oldPinnedMessage("501")})
			case "different-sender":
				batch[0].msg.UID = "777"
			case "foreign":
				batch[0].id = "42"
				batch[0].msg.ThreadID = "42"
			case "expired":
				batch[0].msg.Expires = time.Now().Add(-time.Second).UnixMilli()
			case "deleted", "recalled", "stale-ram":
				if mode == "stale-ram" {
					groups.history = []inbox.Message{target}
				}
				if err := a.flush(batch); err != nil {
					t.Fatal(err)
				}
				batch = []record{{id: "41", recall: true, msg: inbox.Message{ID: "500", Recalled: true, DeletedForMe: mode != "recalled"}}}
			case "same-id-memory":
				groups.history = []inbox.Message{target}
			case "ram-only":
				groups.history = []inbox.Message{target}
				batch = nil
			case "ram-collision":
				groups.history = []inbox.Message{oldPinnedMessage("513")}
			case "late-recall", "late-delete":
				s := inbox.NewPrivate()
				t.Cleanup(func() { _ = s.Close() })
				s.Pin("41", true)
				groups.store = s
			}
			if len(batch) > 0 {
				if err := a.flush(batch); err != nil {
					t.Fatal(err)
				}
			}
			openPinnedTopicItem(0, 0)
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatal("expected archive lookup")
			}
			if mode == "cancel" {
				dismissSheet()
			}
			online.wg.Wait()
			switch mode {
			case "switched":
				selected = 1
				online.current = "42"
				online.sequence++
			case "late-duplicate":
				groups.history = []inbox.Message{oldPinnedMessage("502")}
			case "late-recall":
				groups.store.Recall("41", "500")
			case "late-delete":
				groups.store.DeleteForMe("41", "500")
			case "late-clear":
				if err := a.ClearThreadHistory("41"); err != nil {
					t.Fatal(err)
				}
			case "closed":
				online.closed.Store(true)
			case "membership":
				online.membership.accept("41", true, 12)
			case "archive-replaced":
				online.archive = nil
			case "store-replaced":
				s := inbox.NewPrivate()
				t.Cleanup(func() { _ = s.Close() })
				groups.store = s
			}
			if mode != "cancel" && !d.poll() {
				t.Fatal("missing completion")
			}
			if mode == "same-id-memory" || mode == "ram-only" {
				if groups.highlightID != "500" || groups.page[groups.pageOffset].ID != "500" {
					t.Fatalf("unique pin not selected: %q, status=%q", groups.highlightID, d.status)
				}
			} else if groups.highlightID != "" || groups.detached || groups.page[0].ID != "901" || modalTitle != "" {
				t.Fatalf("unavailable pin changed chat: highlighted=%q detached=%t, modal=%q", groups.highlightID, groups.detached, modalTitle)
			}
		})
	}
}

func TestPinnedClientTopicSenderAndZeroID(t *testing.T) {
	a := pinnedClientJumpFixture(t)
	var fields object
	if err := json.Unmarshal([]byte(`{"id":"711","type":2,"params":{"global_msg_id":"0","client_msg_id":"801","senderUid":"100","title":"pin"}}`), &fields); err != nil {
		t.Fatal(err)
	}
	topic := parseTopic(fields)
	if !topic.hasMessageTarget() {
		t.Fatal("missing client-only target on board card and menu")
	}
	sender := oldPinnedMessage("500")
	sender.Self, sender.UID = true, "0"
	if !pinReferencesMessage(pinnedTopicItem(topic), sender) {
		t.Fatal("self sender not normalized")
	}
	if err := a.flush([]record{{id: "41", msg: sender}}); err != nil {
		t.Fatal(err)
	}
	topic.jumpToOriginal(0, "41")
	d := sheet
	if d == nil || d.pending == nil {
		t.Fatal("board item skipped archive search")
	}
	online.wg.Wait()
	if !d.poll() || groups.highlightID != "500" {
		t.Fatalf("self sender lookup failed: status=%q", d.status)
	}
	for _, p := range []inbox.Message{{ClientID: "0", UID: "100"}, {ClientID: "801"}, {UID: "555"}} {
		if hasClientPin(p) {
			t.Error("missing client ID or sender accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	q := clientPinLookup{id: "41", pin: pinnedTopicItem(topic), self: "100"}
	if _, _, err := q.find(ctx, a); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled lookup err=%v", err)
	}
}

func TestPinnedClientJumpRAMOnlyPrivateSession(t *testing.T) {
	searchJumpFixture(t)
	groups.board = []inbox.Message{{TopicID: "211", ClientID: "801", UID: "555", Pinned: true}}
	groups.history = []inbox.Message{oldPinnedMessage("501"), oldPinnedMessage("502")}
	openPinnedTopicItem(0, 0)
	if groups.highlightID != "" {
		t.Fatal("picked the first of two client ID collisions")
	}
	groups.history = groups.history[:1]
	openPinnedTopicItem(0, 0)
	if groups.highlightID != "501" || !groups.detached {
		t.Fatal("failed to jump to the unique loaded match")
	}
}
