package desktop

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func photoNeighborFixture(t *testing.T) (*photoViewer, *archive, *sync.WaitGroup) {
	t.Helper()
	photoTestCache(t)
	savedViewer, oldGallery, oldExpanded := viewer, gallery, expandedPhoto
	s := inbox.NewPrivate()
	s.Describe("101", "A", 2)
	s.Describe("202", "B", 2)
	a, err := openArchive(t.TempDir(), "900")
	if err != nil {
		t.Fatal(err)
	}
	wg := new(sync.WaitGroup)
	online = &network{ctx: t.Context(), wg: wg, archive: a, hidden: knownHiddenState()}
	t.Cleanup(func() {
		if viewer != nil && viewer != savedViewer {
			viewer.cleanupResources()
		}
		wg.Wait()
		if err := a.Close(); err != nil {
			t.Error(err)
		}
		s.Close()
		viewer, gallery, expandedPhoto = savedViewer, oldGallery, oldExpanded
	})
	mk := func(id int, tid string) inbox.Message {
		m := syntheticAlbumPhoto(fmt.Sprint(id), "", 0, 0, 420, 320, true, "", false, false)
		m.ThreadID, m.At = tid, int64(id)*1000
		return m
	}
	current := mk(150, "101")
	for i := 101; i <= 199; i++ {
		m := mk(i, "101")
		if i != 104 && i != 146 && i != 149 && i != 150 && i != 152 && i != 196 {
			m = inbox.Message{ID: fmt.Sprint(i), At: int64(i) * 1000, ThreadID: "101", Plain: true, Text: "text"}
		}
		a.Put("101", m)
	}
	a.Forget("101", "149")
	a.Put("202", mk(148, "202"))
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	selected = 0
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "101"}, {ID: "202"}}, page: []inbox.Message{current}}
	e, ok := buildPhotoEntry(current, -1)
	if !ok {
		t.Fatal("missing entry")
	}
	v := &photoViewer{sample: -1, message: current, entry: e, link: e.primaryKey()}
	viewer, gallery, expandedPhoto = v, -1, v.link
	return v, a, wg
}

func TestPhotoOldAnchorStillHasBothNeighborsAfterSwitchingThreads(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	v.neighborEntries()
	selected = 1
	groups.page = []inbox.Message{{ID: "146", ThreadID: "202", Text: "other"}}
	wg.Wait()
	pollPhotoLocked()
	entries, i := v.neighborEntries()
	var ids []string
	for _, e := range entries {
		if e.message.ThreadID != "101" {
			t.Fatal("viewer followed the new selection")
		}
		ids = append(ids, e.message.ID)
	}
	if fmt.Sprint(ids) != "[104 146 150 152 196]" || i != 2 {
		t.Fatalf("lost the photos before or after an old message, ids %v index %d", ids, i)
	}
	groups.store.DeleteForMe("101", "152")
	after, _ := v.neighborEntries()
	if len(after) != 4 {
		t.Fatalf("stale deleted photo, have %d", len(after))
	}
	groups.rows[0].Left = true
	if es, i := v.neighborEntries(); i != -1 || len(es) != 0 {
		t.Fatal("shown after leaving conversation")
	}
}

func TestPhotoOldAnchorUsesLivePageAndNeverDuplicatesCurrent(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	v.neighborEntries()
	wg.Wait()
	pollPhotoLocked()
	live := syntheticAlbumPhoto("197", "", 0, 0, 420, 320, true, "", false, false)
	live.ThreadID, live.At = "101", 197000
	groups.page = append([]inbox.Message{live}, groups.page...)
	entries, i := v.neighborEntries()
	if len(entries) != 6 || i != 2 || entries[5].message.ID != "197" {
		t.Fatalf("live and archived rail did not merge, have %d index %d", len(entries), i)
	}
	groups.page[1].DeletedForMe = true
	if entries, _ = v.neighborEntries(); len(entries) > 0 {
		t.Fatal("deleted anchor was restored")
	}
}

func TestPhotoNeighborsNeverOverwriteFilteredPanel(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	v.panelSource = &panelPhotoSource{thread: "101", page: []inbox.Message{v.message}}
	v.neighborEntries()
	wg.Wait()
	pollPhotoLocked()
	es, i := v.neighborEntries()
	if len(es) != 1 || i != 0 {
		t.Fatalf("filtered media loaded unrequested photos %d %d", len(es), i)
	}
}

func TestPhotoNeighborsRejectExpiredAnchor(t *testing.T) {
	v, _, _ := photoNeighborFixture(t)
	v.entry.message.Expires = time.Now().Add(-time.Second).UnixMilli()
	es, i := v.neighborEntries()
	if len(es) != 0 || i != -1 {
		t.Fatal("expired item shown")
	}
	if v.nearby != nil {
		t.Fatal("expired item scheduled a history read")
	}
}

func TestPhotoNeighborsExpiredSelectionDropsCachedRail(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	v.neighborEntries()
	wg.Wait()
	pollPhotoLocked()
	if es, i := v.neighborEntries(); i < 0 || len(es) != 5 {
		t.Fatal("missing cached photo rail")
	}
	v.entry.message.Expires = time.Now().Add(-time.Millisecond).UnixMilli()
	if es, i := v.neighborEntries(); i != -1 || len(es) != 0 || len(v.railEntries) != 0 || v.nearby != nil {
		t.Fatalf("cached rail survived selection expiry, count=%d index=%d", len(es), i)
	}
}

func TestPhotoNeighborsAvailableBeforeNewSlideReadFinishes(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	v.neighborEntries()
	wg.Wait()
	pollPhotoLocked()
	es, _ := v.neighborEntries()
	if len(es) != 5 {
		t.Fatalf("fixture got %d entries", len(es))
	}
	selected = 1
	groups.page = nil
	next := &photoViewer{sample: -1, message: es[1].message, entry: es[1], link: es[1].primaryKey()}
	prev := v.nearby
	v.cleanupResources()
	viewer, expandedPhoto = next, next.link
	next.resumeNeighbors(prev)
	// No poll has occurred yet, so this call must use existing entries.
	items, at := next.neighborEntries()
	if len(items) != 5 || at != 1 {
		t.Fatalf("rail flashed before the async read: len=%d at=%d", len(items), at)
	}
	next.railAutoFollow = false
	wg.Wait()
	if !next.pollNeighbors() || next.railAutoFollow {
		t.Fatal("new page overrode the user's scroll position")
	}
	groups.rows[0].Left = true
	if !pollPhotoLocked() || viewer != nil {
		t.Fatal("an inaccessible photo stayed open")
	}
}

func TestPhotoNeighborsDoNotReviveRemovedAnchorFromArchive(t *testing.T) {
	v, a, wg := photoNeighborFixture(t)
	a.Forget("101", v.message.ID)
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	v.neighborEntries()
	wg.Wait()
	if !pollPhotoLocked() || viewer != nil {
		t.Fatal("archive tombstone did not dismiss stale photo")
	}
}
