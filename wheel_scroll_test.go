package main

import (
	"encoding/binary"
	"encoding/json"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestNormalizeTimelineWheelBoundsDeviceBursts(t *testing.T) {
	tests := []struct {
		in, want int
	}{
		{in: 0, want: 0},
		{in: 1, want: 1},
		{in: -1, want: -1},
		{in: 3, want: 3},
		{in: -3, want: -3},
		{in: 20, want: 3},
		{in: -20, want: -3},
	}
	for _, tc := range tests {
		if got := normalizeTimelineWheel(tc.in); got != tc.want {
			t.Fatalf("normalizeTimelineWheel(%d)=%d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestConversationWheelOffsetBoundsHighResolutionPacket(t *testing.T) {
	if got := conversationWheelOffset(500, 1000, 1); got != 452 {
		t.Fatalf("one wheel tick moved list by %d px, want 48", 500-got)
	}
	if got := conversationWheelOffset(500, 1000, 20); got != 356 {
		t.Fatalf("large wheel packet moved list by %d px, want capped 144", 500-got)
	}
	if got := conversationWheelOffset(20, 100, -20); got != 100 {
		t.Fatalf("upward wheel packet did not clamp to list maximum: %d", got)
	}
}

func TestTimelineWheelMovesOneRowAndPreservesAnchor(t *testing.T) {
	oldGroups, oldSelected, oldState := groups, selected, timelineState
	t.Cleanup(func() { groups, selected, timelineState = oldGroups, oldSelected, oldState })
	groups = &groupView{
		rows: []inbox.Row{{ID: model.ID("thread-wheel"), Direct: true}},
		page: make([]inbox.Message, 20),
	}
	for i := range groups.page {
		groups.page[i] = inbox.Message{ID: string(rune('a' + i)), Text: "message"}
	}
	selected = 0
	groups.pageOffset = 5
	groups.captureScrollAnchor()
	if got := groups.pageOffset; got != 5 || timelineState.anchorID != groups.page[5].ID {
		t.Fatalf("initial anchor=%q offset=%d", timelineState.anchorID, got)
	}

	groups.scrollWheel(1)
	if groups.pageOffset != 5 || groups.scrollPixels != timelineWheelPixels {
		t.Fatalf("one wheel tick did not stay pixel-smooth: offset=%d pixels=%d", groups.pageOffset, groups.scrollPixels)
	}
	groups.scrollWheel(1)
	if groups.pageOffset != 6 || groups.scrollPixels == 0 {
		t.Fatalf("second wheel tick did not cross the measured row: offset=%d pixels=%d", groups.pageOffset, groups.scrollPixels)
	}
	if timelineState.anchorID != groups.page[6].ID {
		t.Fatalf("wheel did not update anchor after crossing row: %q", timelineState.anchorID)
	}

	anchor := groups.page[groups.pageOffset].ID
	if added := groups.mergeLiveMessages([]inbox.Message{{ID: "new-live", Text: "new"}}); added != 1 {
		t.Fatalf("mergeLiveMessages added=%d, want 1", added)
	}
	if groups.page[groups.pageOffset].ID != anchor {
		t.Fatalf("prepend changed visible anchor to %q, want %q", groups.page[groups.pageOffset].ID, anchor)
	}

	if added := groups.mergeOlderHistory([]inbox.Message{{ID: "old-history", Text: "old"}}); added != 1 {
		t.Fatalf("mergeOlderHistory added=%d, want 1", added)
	}
	if groups.page[groups.pageOffset].ID != anchor {
		t.Fatalf("older append changed visible anchor to %q, want %q", groups.page[groups.pageOffset].ID, anchor)
	}
}

func TestTimelineWheelLargePhotoUsesPixelProgress(t *testing.T) {
	oldGroups, oldSelected, oldState := groups, selected, timelineState
	t.Cleanup(func() { groups, selected, timelineState = oldGroups, oldSelected, oldState })
	photoPayload, _ := json.Marshal(map[string]any{
		"href": "https://photo.zadn.vn/large.jpg", "width": 1600, "height": 1200,
	})
	groups = &groupView{
		rows: []inbox.Row{{ID: model.ID("thread-photo"), Direct: true}},
		page: []inbox.Message{{ID: "photo", Extra: inbox.Metadata(model.Message{
			MsgType: model.MsgTypePhoto, RawContent: photoPayload,
		})}},
	}
	selected = 0
	height := groups.timelineScrollExtent(0)
	if height < 200 {
		t.Fatalf("large photo extent=%d, expected card height to be measured", height)
	}
	groups.scrollWheel(1)
	if groups.pageOffset != 0 || groups.scrollPixels != timelineWheelPixels {
		t.Fatalf("one wheel tick jumped photo card: pageOffset=%d pixels=%d", groups.pageOffset, groups.scrollPixels)
	}
	groups.scrollWheel(-1)
	if groups.pageOffset != 0 || groups.scrollPixels != 0 || !groups.atLatest() {
		t.Fatalf("reverse wheel did not restore latest pixel position: offset=%d pixels=%d", groups.pageOffset, groups.scrollPixels)
	}
}

func TestTimelineWheelMainAndPopoutArchiveIsolation(t *testing.T) {
	pc := captionFixture(t)
	oldOnline, wasLive, oldLocal := online, live, local
	a, err := openArchive(t.TempDir(), "111")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { online, live, local = oldOnline, wasLive, oldLocal; a.Close() })
	a.Put("u2", inbox.Message{ID: "older", At: 1100, Text: "child history"})
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	live, local = true, nil
	online = &network{ctx: t.Context(), current: "u1", archive: a}
	groups.page = []inbox.Message{{ID: "main", At: 3200, Text: "main body"}}
	groups.scrollPixels = 12
	pc.tl.page = []inbox.Message{{ID: "child", At: 2100, Text: "child body"}}
	pc.mouseX, pc.mouseY = 280, 220
	wheel := makeMultiWinEvent(0x403, pc.sub.windowID)
	binary.LittleEndian.PutUint32(wheel[20:24], 1)
	captionEvent(t, wheel)
	if pc.tl.scrollPixels != 48 || groups.scrollPixels != 12 || pc.atLatest() {
		t.Fatalf("first tick main=%d child=%d", groups.scrollPixels, pc.tl.scrollPixels)
	}
	captionEvent(t, wheel)
	if pc.tl.archiveCh == nil || !pc.tl.syncing || online.sequence != 0 || groups.syncing {
		t.Fatal("popout changed the main request or did not request its own history")
	}
	select {
	case res := <-pc.tl.archiveCh:
		pc.tl.archiveCh = nil
		pc.applyArchiveWindow(res)
	case <-time.After(3 * time.Second):
		t.Fatal("child archive read never returned")
	}
	if len(pc.tl.page) != 2 || pc.tl.page[1].ID != "older" || pc.tl.pageOffset != 1 || pc.tl.scrollPixels != 0 || groups.scrollPixels != 12 || groups.page[0].ID != "main" || online.current != "u1" {
		t.Fatal("child pager failed to restore the main viewport")
	}
	groups.scrollWheel(3)
	if !groups.syncing || online.sequence == 0 || online.before.ID != "main" || online.current != "u1" {
		t.Fatal("main wheel stopped paging when a local history database was attached")
	}
}

func TestTimelineWheelUsesPaintedExtentAndHoldsFirstPartialAnchor(t *testing.T) {
	old, sel, state, n := groups, selected, timelineState, online
	t.Cleanup(func() { groups, selected, timelineState, online = old, sel, state, n })
	online = nil
	selected = 0
	groups = &groupView{rows: []inbox.Row{{ID: "u99"}}, page: []inbox.Message{{ID: "wrapped"}, {ID: "previous"}}}
	timelineState = timelineAnchorState{view: groups, threadID: "u99", measuredThread: "u99", measuredWidth: split() - chatPaneLeftEdge(), measured: map[string]int{"wrapped": 194}}
	groups.scrollWheel(3)
	if groups.pageOffset != 0 || groups.scrollPixels != 144 || timelineState.anchorID != "wrapped" {
		t.Fatal("wrapped message height was ignored")
	}
	groups.mergeLiveMessages([]inbox.Message{{ID: "live"}})
	if groups.pageOffset != 1 || groups.scrollPixels != 144 || groups.page[groups.pageOffset].ID != "wrapped" {
		t.Fatal("live update moved the first partially scrolled message")
	}
	groups.scrollWheel(2)
	if groups.pageOffset != 2 || groups.scrollPixels != 46 {
		t.Fatalf("extent disregarded: offset=%d pixel=%d", groups.pageOffset, groups.scrollPixels)
	}
}
