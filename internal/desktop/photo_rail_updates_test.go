package desktop

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func railUpdateFixture(t *testing.T) *photoViewer {
	t.Helper()
	setupPhotoActionProbe(t)
	v := viewer
	v.railAutoFollow = false
	oldW, oldH := W, H
	W, H = 1000, 560
	t.Cleanup(func() { W, H = oldW, oldH })
	return v
}

func railFixturePhoto(id int, at int64) inbox.Message {
	m := syntheticCard(model.MsgTypePhoto, fmt.Sprintf(`{"href":"https://photo.zadn.vn/%d.jpg"}`, id))
	m.ID, m.ClientID, m.ThreadID, m.At = fmt.Sprint(id), fmt.Sprint(100000+id), "u400", at
	return m
}

func railPhotoY(t *testing.T, v *photoViewer, id string) int {
	t.Helper()
	entries, _ := v.neighborEntries()
	items, _ := v.layoutRail(entries, len(entries))
	for _, it := range items {
		if !it.isHeader && it.entry.message.ID == id {
			return it.y - v.railScroll
		}
	}
	t.Fatal("rail lost expected item")
	return 0
}

func TestPhotoRailUpdatesPreserveVisibleItemAcrossHistoryPages(t *testing.T) {
	v := railUpdateFixture(t)
	groups.page = nil
	base := time.Date(2026, 9, 20, 12, 0, 0, 0, time.Local).UnixMilli()
	for i := 20; i >= 1; i-- {
		groups.page = append(groups.page, railFixturePhoto(i, base+int64(i)*1000))
	}
	v.message = groups.page[3]
	v.entry, _ = buildPhotoEntry(v.message, -1)
	v.railScroll = 81
	before := railPhotoY(t, v, "2")
	if before < -viewerThumbSide || before > 120 {
		t.Fatalf("offscreen fixture y=%d", before)
	}
	for i := 0; i < 5; i++ {
		groups.page = append(groups.page, railFixturePhoto(25+i, base-int64(1+i)*86400000))
	}
	if got := railPhotoY(t, v, "2"); got != before {
		t.Errorf("prepending older photos moved the viewport from y=%d to y=%d", before, got)
	}
	groups.page = append([]inbox.Message{railFixturePhoto(80, base+86400000)}, groups.page...)
	if got := railPhotoY(t, v, "2"); got != before {
		t.Errorf("appending new photo moved viewport to y=%d", got)
	}
	if !v.entry.sameSelection(mustRailTestEntry(t, groups.page[4], -1)) {
		t.Fatal("viewport update changed selected image")
	}
}

func mustRailTestEntry(t *testing.T, m inbox.Message, index int) photoEntry {
	t.Helper()
	e, ok := buildPhotoEntry(m, index)
	if !ok {
		t.Fatal("invalid test photo")
	}
	return e
}

func railAlbumUpdate(first, second string) inbox.Message {
	m := syntheticCard(inbox.MsgTypePhotoGroup, fmt.Sprintf(`{"albumId":"100","items":[%s,%s]}`, first, second))
	m.ThreadID, m.At = "u400", 1700000000000
	return m
}

const railUpdateFirst = `{"msgId":"51","href":"https://photo.zadn.vn/1.jpg","thumb":"https://photo.zadn.vn/t.jpg"}`
const railUpdateSecond = `{"msgId":"52","href":"https://photo.zadn.vn/2.jpg","thumb":"https://photo.zadn.vn/t.jpg"}`

func TestPhotoRailUpdatesNoRevivalAfterChildRecall(t *testing.T) {
	for _, mode := range []string{"message-update", "deleted", "replacement", "store"} {
		t.Run(mode, func(t *testing.T) {
			v := railUpdateFixture(t)
			m := railAlbumUpdate(railUpdateFirst, railUpdateSecond)
			v.message, v.entry = m, mustRailTestEntry(t, m, 1)
			v.link, expandedPhoto = v.entry.primaryKey(), v.entry.primaryKey()
			groups.page = []inbox.Message{m}
			st := inbox.NewPrivate()
			defer st.Close()
			st.Describe("u400", "Conversation", 2)
			groups.store = st
			if list, at := v.neighborEntries(); len(list) != 2 || at != 1 {
				t.Fatalf("invalid starting rail len=%d at=%d", len(list), at)
			}
			switch mode {
			case "message-update":
				groups.page[0] = railAlbumUpdate(railUpdateFirst, `{"msgId":"52","msgType":20}`)
			case "deleted":
				groups.page[0] = railAlbumUpdate(railUpdateFirst, `{"msgId":"52","msgType":-27}`)
			case "replacement":
				groups.page[0] = railAlbumUpdate(railUpdateFirst, `{"msgId":"80","href":"https://photo.zadn.vn/other.jpg","thumb":"https://photo.zadn.vn/t.jpg"}`)
			case "store":
				st.Recall("u400", "52")
			}
			if list, at := v.neighborEntries(); len(list) != 0 || at != -1 {
				t.Errorf("unavailable current image returned %d items, selected=%d", len(list), at)
			}
			pollPhotoLocked()
			if viewer != nil || photoOpen() {
				t.Error("deleted or replaced image remained on stage")
			}
		})
	}
}

func TestPhotoRailUpdatesHiddenSiblingAndExpiryRecheck(t *testing.T) {
	for _, mode := range []string{"recall", "expire"} {
		t.Run(mode, func(t *testing.T) {
			v := railUpdateFixture(t)
			now := time.UnixMilli(1711111111000)
			oldClock := viewerNowFn
			viewerNowFn = func() time.Time { return now }
			t.Cleanup(func() { viewerNowFn = oldClock })
			m := railAlbumUpdate(railUpdateFirst, `{"msgId":"52","href":"https://photo.zadn.vn/2.jpg","expiredTime":1711111112000}`)
			v.message, v.entry = m, mustRailTestEntry(t, m, 0)
			groups.page = []inbox.Message{m}
			st := inbox.NewPrivate()
			defer st.Close()
			st.Describe("u400", "Conversation", 2)
			groups.store = st
			if rows, _ := v.neighborEntries(); len(rows) != 2 {
				t.Fatal("fixture incomplete")
			}
			if mode == "recall" {
				st.Recall("u400", "52")
			} else {
				now = now.Add(time.Second * 2)
			}
			if rows, i := v.neighborEntries(); len(rows) != 1 || i != 0 || rows[0].itemIndex != 0 || !slices.Equal(rows, v.railEntries) {
				t.Errorf("cache retained unavailable sibling len=%d selected=%d", len(rows), i)
			}
		})
	}
}

func TestPhotoRailUpdatesPanelRechecksChildBeforeNavigationAndCopy(t *testing.T) {
	v := railUpdateFixture(t)
	m := railAlbumUpdate(railUpdateFirst, railUpdateSecond)
	v.message, v.entry = m, mustRailTestEntry(t, m, 1)
	v.link, expandedPhoto = v.entry.primaryKey(), v.entry.primaryKey()
	groups.page = []inbox.Message{m}
	store := inbox.NewPrivate()
	defer store.Close()
	store.Describe("u400", "Conversation", 2)
	groups.store = store
	v.panelSource = &panelPhotoSource{thread: "u400", page: slices.Clone(groups.page)}
	if list, at := v.neighborEntries(); len(list) != 2 || at != 1 {
		t.Fatalf("initial panel items=%d at=%d", len(list), at)
	}
	store.Recall("u400", "51")
	if list, at := v.neighborEntries(); len(list) != 1 || at != 0 || list[0].itemID != "52" {
		t.Fatalf("panel items=%d at=%d", len(list), at)
	}
	store.Recall("u400", "52")
	if copyPhotoEntry(v.entry, v) {
		t.Error("copied a recalled child from the panel")
	}
	pollPhotoLocked()
	if viewer != nil || photoOpen() {
		t.Error("panel still showed a recalled child")
	}
}
