package desktop

import (
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func preparedChildTransfer(t *testing.T) (*network, *popoutChatWindow) {
	t.Helper()
	resetMultiWinTestState(t)
	installMockPopoutFactory(t, 830)
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	groups.store.DescribeFriend("300", "Peer", "")
	groups.refresh()
	pc := openPopoutChat(model.ID("u300"))
	if pc == nil {
		t.Fatal("child creation failed")
	}
	t.Cleanup(func() { closePopoutChat(pc) })
	n.wg.Wait()
	if pc.tl.archiveCh != nil {
		pc.applyArchiveWindow(<-pc.tl.archiveCh)
		pc.tl.archiveCh = nil
	}
	return n, pc
}

func TestPopoutGetsTransferEvenIfHeadUnchanged(t *testing.T) {
	n, pc := preparedChildTransfer(t)
	head := transferViewMessage("u300", "203", 300)
	if err := n.archive.flush([]record{{id: "u300", msg: head}}); err != nil {
		t.Fatal(err)
	}
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	pc.tl.page = []inbox.Message{head}
	pc.tl.history = slices.Clone(pc.tl.page)
	before := groups.rows[pc.slot].Received
	if err := n.archive.flush([]record{{id: "u300", msg: transferViewMessage("u300", "202", 200)}, {id: "u300", msg: transferViewMessage("u300", "201", 100)}}); err != nil {
		t.Fatal(err)
	}
	complete := false
	n.refreshTransferredHistoryWithDone(func(err error) {
		if err != nil {
			t.Error(err)
		}
		complete = true
		if groups.rows[pc.slot].Received != before {
			t.Errorf("fixture changed head")
		}
		if len(pc.tl.page) != 3 || pc.tl.page[0].ID != "203" || pc.tl.page[1].ID != "202" || pc.tl.page[2].ID != "201" {
			t.Errorf("success before child received older rows (got %d, want 3)", len(pc.tl.page))
		}
	})
	nextTransferViewAction(t, n)()
	if !complete || n.current != "23" || groups.activeThreadID() != "23" || len(groups.page) != 0 {
		t.Fatal("main conversation affected")
	}
}

func TestPopoutTransferPreservesScrollAndRejectsRetiredChild(t *testing.T) {
	n, pc := preparedChildTransfer(t)
	pc.tl.detached, pc.tl.pageOffset, pc.tl.scrollPixels = true, 1, 17
	pc.tl.page = []inbox.Message{transferViewMessage("u300", "301", 301), transferViewMessage("u300", "200", 200)}
	if err := n.archive.flush([]record{{id: "u300", msg: transferViewMessage("u300", "999", 999)}, {id: "u300", msg: transferViewMessage("u300", "101", 101)}}); err != nil {
		t.Fatal(err)
	}
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	if len(pc.tl.page) != 3 || pc.tl.page[pc.tl.pageOffset].ID != "200" || pc.tl.scrollPixels != 17 || pc.tl.page[2].ID != "101" {
		t.Fatalf("detached child lost anchor or older rows, got %d rows offset=%d px=%d", len(pc.tl.page), pc.tl.pageOffset, pc.tl.scrollPixels)
	}
	n.refreshTransferredHistory()
	apply := nextTransferViewAction(t, n)
	closePopoutChat(pc)
	pc.tl.page = nil
	pc.tl.history = nil
	apply()
	if len(pc.tl.page)+len(pc.tl.history) > 0 {
		t.Fatal("closed child accepted a pending page")
	}
}
