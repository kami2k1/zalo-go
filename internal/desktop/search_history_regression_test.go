package desktop

import (
	"sync"
	"testing"

	"zalo-go/internal/inbox"
)

func TestSearchHistoryAnchorAndPendingDeletion(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)
	oldFind, oldState := findText, timelineState
	defer func() { findText, timelineState = oldFind, oldState; resetInChatSearchState() }()
	a, err := openArchive(t.TempDir(), "94")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u7", "Bạn", 0)
	installGroups(s, 1)
	online = &network{archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "u7", hidden: knownHiddenState()}
	searchInChat, findText = true, "hẹn"
	groups.page = []inbox.Message{{ID: "9", At: 9, Text: "Mới nhất"}, {ID: "8", At: 8, Text: "Mốc cuộn"}, {ID: "7", At: 7, Text: "Hẹn buổi sáng"}}
	groups.pageOffset, groups.scrollPixels = 1, 19
	groups.captureScrollAnchor()
	online.searchHistory(findText, 1)
	groups.reconcileScrollAnchor()
	if groups.pageOffset != 2 || groups.scrollPixels != 0 || groups.highlightID != "7" {
		t.Errorf("in-page search reverted to the previous anchor: offset=%d pixels=%d highlighted=%q", groups.pageOffset, groups.scrollPixels, groups.highlightID)
	}
	jumpMessage(0, "u7", "8", "")
	groups.reconcileScrollAnchor()
	if groups.pageOffset != 1 || groups.scrollPixels != 0 || groups.highlightID != "8" {
		t.Errorf("jump to an existing message retained old scroll position: offset=%d pixels=%d highlighted=%q", groups.pageOffset, groups.scrollPixels, groups.highlightID)
	}
	if err := a.flush([]record{
		{id: "u7", msg: inbox.Message{ID: "6", At: 6, Text: "Đã xoá lúc tìm"}},
		{id: "u7", msg: inbox.Message{ID: "5", At: 5, Text: "Mục tiêu cũ"}},
		{id: "u7", msg: inbox.Message{ID: "4", At: 4, Text: "Dữ liệu khác"}},
	}); err != nil {
		t.Fatal(err)
	}
	findText = "muc tieu"
	online.searchHistory(findText, 1)
	online.wg.Wait()
	s.DeleteForMe("u7", "6")
	if !online.pollSearch("u7") {
		t.Fatal("archive result was not delivered")
	}
	groups.reconcileScrollAnchor()
	if groups.pageOffset < 0 || groups.pageOffset >= len(groups.page) || groups.page[groups.pageOffset].ID != "5" || groups.scrollPixels != 0 {
		t.Errorf("archive target moved: offset=%d pixels=%d", groups.pageOffset, groups.scrollPixels)
	}
	for _, m := range groups.page {
		if m.ID == "6" || m.DeletedForMe {
			t.Error("archive page included a message deleted while the search was running")
		}
	}
}

func TestSearchTabsAvoidUnrelatedArchiveScans(t *testing.T) {
	resetUITestState(t)
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "96")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.flush([]record{{id: "u7", msg: inbox.Message{ID: "5", At: 5, Text: "[Tệp] lich.pdf"}}}); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u7", "Lịch", 0)
	installGroups(s, 1)
	online = &network{archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "u7", hidden: knownHiddenState()}
	query = "lich"
	for _, tab := range []int{searchTabContacts, searchTabFiles, searchTabMessages, searchTabAll} {
		gs := globalSearchState{active: true, tab: tab}
		gs.recompute(true)
		if tab == searchTabContacts && gs.asyncRunning {
			t.Errorf("Contacts tab started a history scan")
		}
		online.wg.Wait()
		gs.poll()
		msg, files := len(gs.messages), len(gs.files)
		if (msg == 1) != (tab == searchTabMessages || tab == searchTabAll) || (files == 1) != (tab == searchTabFiles || tab == searchTabAll) {
			t.Errorf("tab %d searched hidden categories: messages=%d files=%d", tab, msg, files)
		}
	}
	gs := globalSearchState{active: true, tab: searchTabAll}
	gs.recompute(true)
	online.wg.Wait()
	s.DeleteForMe("u7", "5")
	if !gs.poll() || len(gs.messages)+len(gs.files) != 0 {
		t.Errorf("a deleted message survived in search excerpts: messages=%d files=%d", len(gs.messages), len(gs.files))
	}
	gs.selIdx, gs.scrollOff = 8, 360
	gs.cycleMsgDateFilter()
	online.wg.Wait()
	gs.poll()
	if gs.selIdx != 0 || gs.scrollOff != 0 {
		t.Errorf("filter kept old result selection: index=%d scroll=%d", gs.selIdx, gs.scrollOff)
	}
}
