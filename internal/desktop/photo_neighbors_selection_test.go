package desktop

import (
	"fmt"
	"slices"
	"strconv"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func viewerNavigationFixture(t *testing.T, id int) *photoViewer {
	t.Helper()
	v := railUpdateFixture(t)
	groups.page = []inbox.Message{railFixturePhoto(3, 300), railFixturePhoto(2, 200), railFixturePhoto(1, 100)}
	v.message = groups.page[3-id]
	v.entry = mustRailTestEntry(t, v.message, -1)
	v.link = v.entry.primaryKey()
	expandedPhoto = v.link
	v.railEntries = nil
	v.railPage = nil
	entries, i := v.neighborEntries()
	if len(entries) != 3 || i != id-1 {
		t.Fatalf("bad starting state: len=%d at=%d", len(entries), i)
	}
	return v
}

func TestPhotoNavigationKeysAtEdges(t *testing.T) {
	for _, tc := range []struct {
		name           string
		at, code, want int
	}{
		{"left-first", 1, keyLeft, 1}, {"right-last", 3, keyRight, 3}, {"left-middle", 2, keyLeft, 1}, {"right-middle", 2, keyRight, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := viewerNavigationFixture(t, tc.at)
			v.key(tc.code)
			if viewer == nil || viewer.message.ID != strconv.Itoa(tc.want) {
				t.Fatalf("from=%d got=%v want=%d", tc.at, func() string {
					if viewer == nil {
						return "closed"
					}
					return viewer.message.ID
				}(), tc.want)
			}
		})
	}
}

func TestPhotoNavigationRemoval(t *testing.T) {
	for _, tc := range []struct {
		name     string
		at, want int
		removed  []string
	}{
		{"delete-first", 1, 2, []string{"1"}}, {"delete-middle", 2, 3, []string{"2"}}, {"delete-final", 3, 2, []string{"3"}}, {"remove-all", 3, 0, []string{"1", "2", "3"}}, {"remove-later", 2, 2, []string{"3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viewerNavigationFixture(t, tc.at)
			st := inbox.NewPrivate()
			defer st.Close()
			st.Describe("u400", "Conversation", 2)
			groups.store = st
			for _, id := range tc.removed {
				st.DeleteForMe("u400", model.ID(id))
			}
			pollPhotoLocked()
			if tc.want == 0 {
				if viewer != nil {
					t.Fatal("empty viewer not dismissed")
				}
				return
			}
			if viewer == nil {
				t.Fatalf("viewer dismissed although %d valid neighbors exist", 3-len(tc.removed))
			}
			remaining, _ := viewer.neighborEntries()
			for _, e := range remaining {
				if slices.Contains(tc.removed, e.message.ID) {
					t.Fatalf("deleted slide still navigable: %s", e.message.ID)
				}
			}
			if viewer.message.ID != strconv.Itoa(tc.want) {
				t.Fatalf("after deleting %v from %d got=%s want=%d", tc.removed, tc.at, viewer.message.ID, tc.want)
			}
		})
	}
}

func TestPhotoNavigationDetachedArrivals(t *testing.T) {
	v, _, wg := photoNeighborFixture(t)
	v.neighborEntries()
	wg.Wait()
	pollPhotoLocked()
	entries, _ := v.neighborEntries()
	if len(entries) != 5 {
		t.Fatalf("initial count %d", len(entries))
	}
	selected = 1
	groups.page = []inbox.Message{{ID: "108", ThreadID: "202", Text: "unrelated"}}
	insert := func(thread, id model.ID) {
		groups.store.Add(event.GroupMessage{GroupID: thread, Message: model.Message{UIDFrom: "9", IDTo: thread, MsgID: id, SenderName: "Fixture", MsgType: model.MsgTypePhoto, TimestampMS: 198000, Attachment: &model.Attachment{Thumb: "https://photo.zadn.vn/offline-viewer.jpg"}}})
	}
	insert("202", "218")
	insert("101", "198")
	items, _, err := groups.store.Page(0, -1, inbox.MaxPage)
	if err != nil || len(items) != 1 || items[0].ID != "198" {
		t.Fatalf("missing source arrival len=%d err=%v", len(items), err)
	}
	if _, ok := buildPhotoEntry(items[0], -1); !ok {
		t.Fatal("arrival was not a valid photo")
	}
	if !pollPhotoLocked() {
		t.Fatal("no redraw requested for the originating conversation")
	}
	entries, selectedAt := v.neighborEntries()
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.message.ID)
		if e.message.ThreadID != "101" {
			t.Fatal("foreign photo leaked")
		}
	}
	if !slices.Contains(ids, "198") || selectedAt < 0 || entries[selectedAt].message.ID != "150" {
		t.Fatalf("after live arrival rail=%v selected=%d", ids, selectedAt)
	}
}

func TestPhotoNavigationPromotion(t *testing.T) {
	photo := railFixturePhoto(901, 5000)
	photo.UID = "201"
	temp := photo
	temp.ID, temp.GlobalID = "904_000", "904_000"
	for _, base := range []inbox.Message{photo, temp} {
		cur := mustRailTestEntry(t, base, -1)
		t.Run(base.ID, func(t *testing.T) {
			all, i := collectPhotoEntries([]inbox.Message{photo, temp}, cur)
			if len(all) != 1 || i != 0 || all[0].message.ID != "901" {
				t.Fatalf("duplicate slider item after promotion: n=%d, selected=%d", len(all), i)
			}
		})
	}
	peer := photo
	peer.UID = "202"
	peer.ID = "902"
	peer.GlobalID = "902"
	list, _ := collectPhotoEntries([]inbox.Message{peer, photo}, mustRailTestEntry(t, photo, -1))
	if len(list) != 2 {
		t.Fatal("two senders merged")
	}
}

func TestPhotoNavigationReceivesPhotoNotSticker(t *testing.T) {
	photo := railFixturePhoto(11, 110)
	sticker := syntheticCard(model.MsgTypeSticker, "{}")
	sticker.ID, sticker.UID, sticker.ThreadID, sticker.Thumb, sticker.At = "12", "55", "u400", "https://photo.zadn.vn/sticker.png", 120
	list, i := collectPhotoEntries([]inbox.Message{sticker, photo}, mustRailTestEntry(t, photo, -1))
	if i != 0 || len(list) != 1 {
		t.Fatalf("plain photo slider contains nonphoto row, n=%d index=%d", len(list), i)
	}
}

func TestPhotoNavigationSparseWindow(t *testing.T) {
	for _, gap := range []int{320, 540} {
		t.Run(strconv.Itoa(gap), func(t *testing.T) {
			a, err := openArchive(t.TempDir(), "900")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			curr := railFixturePhoto(101, 1000)
			other := railFixturePhoto(201, int64(1010+gap))
			r := []record{{id: "u400", msg: curr}, {id: "u400", msg: other}}
			for i := range gap {
				r = append(r, record{id: "u400", msg: inbox.Message{ID: strconv.Itoa(300 + i), At: int64(1001 + i), ThreadID: "u400", Text: "text", Plain: true}})
			}
			if err := a.flush(r); err != nil {
				t.Fatal(err)
			}
			page, err := readPhotoNeighbors(t.Context(), a, "u400", curr)
			if err != nil || len(page) != 2 || page[0].ID != other.ID {
				t.Fatalf("nearest photo missing after %d text rows, n=%d err=%v", gap, len(page), err)
			}
		})
	}
}

func TestPhotoNavigationEqualTime(t *testing.T) {
	a, err := openArchive(t.TempDir(), "900")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	var rows []record
	for i := range 12 {
		rows = append(rows, record{id: "u400", msg: railFixturePhoto(100+i, 5000)})
	}
	if err := a.flush(rows); err != nil {
		t.Fatal(err)
	}
	page, err := readPhotoNeighbors(t.Context(), a, "u400", rows[6].msg)
	if err != nil {
		t.Fatal(err)
	}
	entries, i := collectPhotoEntries(page, mustRailTestEntry(t, rows[6].msg, -1))
	var clients []string
	for _, e := range entries {
		clients = append(clients, e.message.ClientID)
	}
	if len(entries) != len(rows) || !slices.IsSorted(clients) || i != 6 {
		t.Fatalf("same-ms media order=%v selected=%d want client ascending, index=6", fmt.Sprint(clients), i)
	}
}

func TestPhotoNavigationClickEdges(t *testing.T) {
	for _, tc := range []struct {
		at   int
		left bool
	}{{1, true}, {3, false}} {
		t.Run(strconv.Itoa(tc.at), func(t *testing.T) {
			v := viewerNavigationFixture(t, tc.at)
			x := 18 + viewerArrowSz/2
			if !tc.left {
				x = v.canvasWidth(3) - x
			}
			v.click(x, viewerHeaderH+(H-viewerHeaderH-viewerFooterH)/2, false)
			if viewer != v || v.message.ID != strconv.Itoa(tc.at) {
				t.Fatalf("moved away from edge %d", tc.at)
			}
		})
	}
}

func TestPhotoNavigationDeleteWaitsForStore(t *testing.T) {
	v := viewerNavigationFixture(t, 2)
	savedTitle, savedText, savedAction := modalTitle, modalText, modalAction
	t.Cleanup(func() { closeMenu(); modalTitle, modalText, modalAction = savedTitle, savedText, savedAction })
	online.requests = make(chan operation, 1)
	showActionForPhotoViewItem(v.entry, 200, 120, true)
	pickPhotoMenu(t, messageDeleteLabel("u400"))
	if modalAction == nil {
		t.Fatal("missing confirmation")
	}
	action := modalAction
	modalTitle, modalText, modalAction = "", "", nil
	action()
	select {
	case op := <-online.requests:
		if op.action != "delete" || op.m.ID != "2" || op.id != "u400" {
			t.Fatal("wrong target")
		}
	default:
		t.Fatal("missing pending delete")
	}
	if viewer != v || v.message.ID != "2" {
		t.Fatal("closed before the delete was confirmed by the store")
	}
}

func TestPhotoNavigationPromotionRequiresUniqueOfficial(t *testing.T) {
	first := railFixturePhoto(901, 5000)
	first.UID = "201"
	temp := first
	temp.ID, temp.GlobalID = "904_000", "904_000"
	second := first
	second.ID, second.GlobalID = "902", "902"
	for _, tc := range []struct {
		name string
		rows []inbox.Message
		want int
	}{
		{"two-server-IDs", []inbox.Message{first, second}, 2},
		{"ambiguous-placeholder", []inbox.Message{first, second, temp}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := slices.Clone(tc.rows)
			entries, _ := collectPhotoEntries(tc.rows, mustRailTestEntry(t, first, -1))
			if len(entries) != tc.want || !slices.Equal(before, tc.rows) {
				t.Fatalf("len=%d want=%d, mutated=%v", len(entries), tc.want, !slices.Equal(before, tc.rows))
			}
		})
	}
	for _, id := range []string{"", "0", "-1", "000"} {
		a, b := temp, first
		a.ClientID, b.ClientID = id, id
		if samePromotedPhoto(a, b) {
			t.Fatalf("invalid client ID accepted: %q", id)
		}
	}
	peer := first
	peer.UID = "202"
	if samePromotedPhoto(temp, peer) {
		t.Fatal("another sender reused the client ID")
	}
	changed := first
	changed.ThreadID = "u401"
	if samePromotedPhoto(temp, changed) {
		t.Fatal("another conversation reused the client ID")
	}
}

func TestPhotoNavigationPromotionUpdatesActionTarget(t *testing.T) {
	v := railUpdateFixture(t)
	m := railFixturePhoto(901, 5000)
	m.UID = "201"
	old := m
	old.ID, old.GlobalID = "904_000", "904_000"
	v.message = old
	v.entry = mustRailTestEntry(t, old, -1)
	v.link = v.entry.primaryKey()
	expandedPhoto = v.link
	groups.page = []inbox.Message{m}
	list, i := v.neighborEntries()
	if len(list) != 1 || i != 0 || v.message.ID != "901" || v.entry.message.ID != "901" {
		t.Fatalf("stale selection n=%d at=%d target=%s", len(list), i, v.message.ID)
	}
}

func TestPhotoNavigationDenseEqualTime(t *testing.T) {
	a, err := openArchive(t.TempDir(), "900")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	var rows []record
	for i := range 301 {
		rows = append(rows, record{id: "u400", msg: railFixturePhoto(1000+i, 5000)})
	}
	if err := a.flush(rows); err != nil {
		t.Fatal(err)
	}
	page, err := readPhotoNeighbors(t.Context(), a, "u400", rows[150].msg)
	if err != nil {
		t.Fatal(err)
	}
	list, i := collectPhotoEntries(page, mustRailTestEntry(t, rows[150].msg, -1))
	if len(list) != 41 || i != 20 {
		t.Fatalf("len=%d at=%d", len(list), i)
	}
	for j, e := range list {
		if e.message.ID != strconv.Itoa(1130+j) {
			t.Fatalf("at %d got %s", j, e.message.ID)
		}
	}
}

func TestPhotoNavigationPanelPromotion(t *testing.T) {
	railUpdateFixture(t)
	curr := railFixturePhoto(901, 5500)
	curr.UID = "201"
	temp := curr
	temp.ID, temp.GlobalID = "904_000", "904_000"
	source := &panelPhotoSource{thread: "u400", page: []inbox.Message{curr, temp}}
	entries, at := source.neighbors(mustRailTestEntry(t, temp, -1))
	if len(entries) != 1 || at != 0 || entries[at].message.ID != "901" {
		t.Fatalf("provisional panel anchor missing len=%d at=%d", len(entries), at)
	}
}

func TestPhotoNavigationPanelEqualTimeUsesClient(t *testing.T) {
	railUpdateFixture(t)
	a, b := railFixturePhoto(901, 5500), railFixturePhoto(902, 5500)
	a.ClientID, b.ClientID = "302", "301"
	source := &panelPhotoSource{thread: "u400", page: []inbox.Message{a, b}}
	entries, at := source.neighbors(mustRailTestEntry(t, a, -1))
	if len(entries) != 2 || at != 1 || entries[0].message.ID != "902" {
		t.Fatalf("wrong order len=%d at=%d", len(entries), at)
	}
}

func TestPhotoNavigationRecallClosesWithNeighbors(t *testing.T) {
	for _, id := range []int{1, 2, 3} {
		t.Run(strconv.Itoa(id), func(t *testing.T) {
			v := viewerNavigationFixture(t, id)
			s := inbox.NewPrivate()
			defer s.Close()
			s.Describe("u400", "Conversation", 2)
			groups.store = s
			s.Recall("u400", model.ID(v.message.ID))
			if !pollPhotoLocked() || photoOpen() || viewer != nil || expandedPhoto != "" {
				t.Fatal("a server recall must dismiss the active viewer, even if other photos remain")
			}
		})
	}
}
