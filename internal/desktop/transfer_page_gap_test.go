package desktop

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func seedImportedRange(t *testing.T, a *archive, id model.ID, total int) {
	t.Helper()
	batch := make([]record, 0, total)
	for i := 1; i <= total; i++ {
		batch = append(batch, record{id: id, msg: transferViewMessage(id.String(), strconv.Itoa(i), int64(i)*1000)})
	}
	if err := a.flush(batch); err != nil {
		t.Fatal(err)
	}
}

func assertImportedContinuous(t *testing.T, page []inbox.Message, first int) {
	t.Helper()
	if len(page) < inbox.MaxPage || len(page) > historyWindow {
		t.Fatalf("bad imported window size %d", len(page))
	}
	for i, m := range page {
		if m.ID != strconv.Itoa(first-i) {
			t.Fatalf("gap after %d rows, got %s instead of %d", i, m.ID, first-i)
		}
	}
}

func TestTransferredHistoryDoesNotConnectOldRAMAcrossImportedGap(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	groups.store.Add(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: "1", UIDFrom: "88", TimestampMS: 1000, MsgType: model.MsgTypeText, Content: "trước đồng bộ"}})
	groups.refresh()
	groups.history = slices.Clone(groups.page)
	if len(groups.history) != 1 {
		t.Fatal("missing old RAM row")
	}
	seedImportedRange(t, a, "23", 169)
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	assertImportedContinuous(t, groups.page, 169)
	groups.store.Add(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: "170", UIDFrom: "88", TimestampMS: 170000, MsgType: model.MsgTypeText, Content: "sau đồng bộ"}})
	groups.refresh()
	assertImportedContinuous(t, groups.page, 170)
}

func TestPopoutTransferDetachedAnchorHasNoHolesEitherDirection(t *testing.T) {
	n, pc := preparedChildTransfer(t)
	seedImportedRange(t, n.archive, "u300", 220)
	pc.tl.page = []inbox.Message{transferViewMessage("u300", "210", 210000), transferViewMessage("u300", "111", 111000), transferViewMessage("u300", "1", 1000)}
	pc.tl.detached, pc.tl.pageOffset, pc.tl.scrollPixels = true, 1, 23
	pc.tl.history = slices.Clone(pc.tl.page)
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	if !pc.tl.detached || len(pc.tl.page) <= pc.tl.pageOffset || pc.tl.page[pc.tl.pageOffset].ID != "111" || pc.tl.scrollPixels != 23 {
		t.Fatal("changed child scroll while merging")
	}
	if pc.tl.pageOffset < 1 || pc.tl.pageOffset >= len(pc.tl.page)-1 {
		t.Fatal("missing one side of the previously visible anchor")
	}
	first, _ := strconv.Atoi(pc.tl.page[0].ID)
	assertImportedContinuous(t, pc.tl.page, first)
	pc.tl.pageOffset = 0
	pc.tl.detached = false
	pc.tl.scrollPixels = 0
	pc.readLatestWindow()
	assertImportedContinuous(t, pc.tl.page, 220)
}

func TestTransferredPageLastEdgePagesThroughEntireImport(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	seedImportedRange(t, a, "23", 221)
	groups.history = []inbox.Message{transferViewMessage("23", "2", 2000), transferViewMessage("23", "1", 1000)}
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	expected := 221
	for round := 0; round < 10 && expected > 0; round++ {
		for _, m := range groups.page[groups.pageOffset:] {
			if m.ID != strconv.Itoa(expected) {
				t.Fatalf("unreachable rows before id=%s, expected %d", m.ID, expected)
			}
			expected--
		}
		if expected == 0 {
			break
		}
		edge := groups.page[len(groups.page)-1]
		more, err := documentViewWindow(t.Context(), a, "23", edge, false)
		if err != nil {
			t.Fatal(err)
		}
		groups.pageOffset = len(groups.page) - 1
		groups.extendPage(syncResult{history: more, historyOK: true}, edge, true)
	}
	if expected != 0 {
		t.Fatalf("missed %d messages", expected)
	}
}

func TestTransferredHistoryTrimsOldRAMContinuation(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	for i := 1; i <= 209; i++ {
		if i > 55 && i < 200 {
			continue
		}
		groups.store.Add(event.GroupMessage{GroupID: "23", Message: model.Message{MsgID: model.ID(strconv.Itoa(i)), UIDFrom: "88", TimestampMS: int64(i) * 1000, MsgType: model.MsgTypeText, Content: "test"}})
	}
	groups.refresh()
	seedImportedRange(t, a, "23", 209)
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	assertImportedContinuous(t, groups.page, 209)
}

func TestPopoutTransferDetachedSameTimestampFollowsDiskOrder(t *testing.T) {
	n, pc := preparedChildTransfer(t)
	const id = "u300"
	batch := make([]record, 160)
	for i := range batch {
		batch[i] = record{id: id, msg: transferViewMessage(id, strconv.Itoa(1+i), 1700000000000)}
	}
	if err := n.archive.flush(batch); err != nil {
		t.Fatal(err)
	}
	disk, err := n.archive.windowLimit(t.Context(), id, inbox.Message{}, false, len(batch))
	if err != nil || len(disk) != len(batch) {
		t.Fatalf("fixture rows=%d err=%v", len(disk), err)
	}
	pc.tl.page = []inbox.Message{disk[1], disk[70], disk[149]}
	pc.tl.history = slices.Clone(pc.tl.page)
	pc.tl.detached, pc.tl.pageOffset, pc.tl.scrollPixels = true, 1, 17
	n.refreshTransferredHistory()
	nextTransferViewAction(t, n)()
	if pc.tl.pageOffset != inbox.MaxPage || pc.tl.scrollPixels != 17 || len(pc.tl.page) != inbox.MaxPage*2+1 {
		t.Fatalf("detached timestamp tie offset=%d pixels=%d count=%d", pc.tl.pageOffset, pc.tl.scrollPixels, len(pc.tl.page))
	}
	for i, m := range pc.tl.page {
		if m.ID != disk[70-inbox.MaxPage+i].ID {
			t.Fatalf("tie ordering diverged at %d", i)
		}
	}
}

func TestPopoutReopenAfterImportWithStaleJournal(t *testing.T) {
	for _, count := range []int{1, 8, 32, 52} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			n, pc := liveGapFixture(t, false)
			liveGapBurst(t, n, pc, count, false, false)
			closePopoutChat(pc)
			var batch []record
			for i := 101 + count; i <= 239; i++ {
				batch = append(batch, record{id: "u42", msg: transferViewMessage("u42", strconv.Itoa(i), int64(1000+i))})
			}
			if err := n.archive.flush(batch); err != nil {
				t.Fatal(err)
			}
			child := openPopoutChat("u42")
			if child == nil {
				t.Fatal("child did not reopen")
			}
			defer closePopoutChat(child)
			child.sub.focused = false
			n.wg.Wait()
			tickPopoutChatWindows(time.Now(), nil)
			checkLiveGap(t, "reopened after import", child.tl.page, 239)
		})
	}
}
