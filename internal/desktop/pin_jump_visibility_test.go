package desktop

import (
	"testing"

	"zalo-go/internal/inbox"
)

// An archive write may precede the store/UI refresh. A lookup by global
// ID must validate the resolved row's primary ID, including a pin with
// no client-supplied ID or sender pair.
func TestPinJumpRechecksResolvedAlias(t *testing.T) {
	for _, mode := range []string{"available", "recall", "delete", "history-delete", "without-pair", "other-owner"} {
		t.Run(mode, func(t *testing.T) {
			a := pinFallbackArchive(t)
			pin := boardSnapshotFixture(t, "920")
			m := oldPinnedMessage("500")
			m.GlobalID = pin.ID
			if mode == "without-pair" {
				pin.ClientID = ""
			}
			if err := a.flush([]record{{id: "41", msg: m}}); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "available":
			case "other-owner":
				online.c, _ = newBoardTestClient(t, "200", nil)
				if jumpAccountMatches(online) {
					t.Fatal("wrong archive owner accepted")
				}
			default:
				marker := inbox.Message{ID: m.ID, Recalled: true, DeletedForMe: mode != "recall", At: m.At + 1}
				if err := a.flush([]record{{id: "41", recall: true, msg: marker}}); err != nil {
					t.Fatal(err)
				}
				if !a.pinIDSuppressed("41", m.ID) || a.pinIDSuppressed("41", pin.ID) {
					t.Fatal("fixture requires an invalidation of just the resolved row ID")
				}
			}
			groups.board = []inbox.Message{pin}
			if mode == "history-delete" {
				groups.history = []inbox.Message{m}
			} else {
				groups.page = append(groups.page, m)
			}
			before := groups.page[0].ID
			openPinnedTopicItem(0, 0)
			online.wg.Wait()
			if sheet != nil {
				sheet.poll()
			}
			if mode == "available" {
				if groups.highlightID != m.ID || groups.page[groups.pageOffset].ID != m.ID {
					t.Fatal("live alias was rejected")
				}
				return
			}
			if groups.highlightID != "" || groups.detached || groups.page[0].ID != before || len(online.requests) != 0 {
				t.Fatal("stale or foreign row was displayed")
			}
			if sheet != nil && (sheet.panel != nil || sheet.status == "") {
				t.Fatal("a hidden target must not show its notice or stay pending")
			}
		})
	}
}

func TestPopoutSearchRechecksCommittedDelete(t *testing.T) {
	n, pc := preparedChildTransfer(t)
	m := transferViewMessage(pc.threadID.String(), "502", 700)
	if err := n.archive.flush([]record{{id: pc.threadID, msg: m}}); err != nil {
		t.Fatal(err)
	}
	pc.search.open = true
	withChildChatContext(pc, func() { jumpInChatResult(pc.slot, pc.threadID, m.ID) })
	n.wg.Wait()
	if pc.search.jump == nil {
		t.Fatal("lookup did not reach the archive")
	}
	if err := n.archive.flush([]record{{id: pc.threadID, recall: true, msg: inbox.Message{ID: m.ID, At: m.At + 1, Recalled: true, DeletedForMe: true}}}); err != nil {
		t.Fatal(err)
	}
	if !pc.pollSearchJump() || pc.tl.highlightID != "" || pc.tl.detached || pc.search.jump != nil {
		t.Fatal("stale archived search was applied")
	}
}

func TestPinJumpRechecksMyDocumentsDelete(t *testing.T) {
	a := pinnedClientJumpFixture(t)
	const id = "u999"
	online.current = id
	groups.rows[0] = inbox.Row{ID: id, Direct: true}
	m := inbox.Message{ID: "51", ClientID: "77", GlobalID: "920", UID: "100", Self: true, ThreadID: id, At: 100, Text: "note"}
	groups.page = []inbox.Message{m}
	idx := newDocumentControlIndex(id, a.owner)
	if !idx.observe(docDeleteEvent(90, exactDocumentDelete)) {
		t.Fatal("missing document control")
	}
	a.documents.index.Store(idx)
	if !jumpLoadedMessage(0, id, m.GlobalID, true) || groups.highlightID != "" {
		t.Fatal("a private delete was ignored on an alias jump")
	}
	groups.page[0].ClientID = "78"
	if !jumpLoadedMessage(0, id, m.GlobalID, true) || groups.highlightID != m.ID {
		t.Fatal("private delete incorrectly covered a different client ID")
	}
}
