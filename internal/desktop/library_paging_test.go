package desktop

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"zalo-go/internal/inbox"
)

func libraryPagingFixture(t *testing.T, total int) (*archive, []inbox.Message) {
	t.Helper()
	resetUITestState(t)
	testSocialState(t)
	a, err := openArchive(t.TempDir(), "909")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.close() })
	var records []record
	var photos []inbox.Message
	for i := range total {
		m := railFixturePhoto(501+i, 1734500000000+int64(i))
		m.ThreadID, m.UID, m.Sender = "400", "101", "A"
		if i < 8 {
			m.UID, m.Sender = "102", "B"
		}
		records = append(records, record{id: "400", msg: m})
		photos = append(photos, m)
	}
	if err := a.flush(records); err != nil {
		t.Fatal(err)
	}
	groups = &groupView{rows: []inbox.Row{{ID: "400", Name: "Chat"}}}
	selected = 0
	rightPanel.threadID = "400"
	rightPanel.media.loadedThread = "400"
	rightPanel.media.tab = libraryTabMedia
	rightPanel.media.loaded = true
	return a, photos
}

func pollLibraryPageFixture(t *testing.T, c *zalo.Client, a *archive, p libraryCursor) (libraryPage, libraryCursor) {
	t.Helper()
	rp := rightPanel
	q := rp.mediaQuery()
	page, err := readLibraryPage(t.Context(), c, a, "400", false, q, p, nil, 60)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan rpMediaResult, 1)
	rp.mediaCh = ch
	ch <- rpMediaResult{threadID: "400", query: q, page: page, appendPage: p.local.ID != ""}
	if !rightPanelPoll() {
		t.Fatal("poll did not process media")
	}
	return page, rp.media.cursor
}

func TestLibraryPagingMixedTailKeepsLocal(t *testing.T) {
	a, imgs := libraryPagingFixture(t, 68)
	c := mockScopedMedia(t, `[{"group_id":"400","owner_id":"111","id":"10","client_msg_id":"123456","global_msg_id":"101","type":"media","sub_type":1,"send_dttm":1734499000,"href":"https://photo.zadn.vn/fixture.jpg"}]`, false)
	first, cursor := pollLibraryPageFixture(t, c, a, libraryCursor{})
	if !cursor.more() || len(first.items) != 61 || first.note != "" || cursor.server != "123456" || first.items[60].ID != "101" {
		t.Fatal("unexpected mixed page or server cursor")
	}
	second, end := pollLibraryPageFixture(t, nil, a, cursor)
	if len(second.items) != 8 || second.items[0].ID != imgs[7].ID || end.more() || len(rightPanel.media.items) != 69 {
		t.Fatalf("merged last row replaced local boundary %s with %s; next page contains %d of 8 remaining local photos", imgs[8].ID, cursor.local.ID, len(second.items))
	}
}

func TestLibraryPagingLocalHiddenFirstPage(t *testing.T) {
	a, imgs := libraryPagingFixture(t, 68)
	var removed []string
	for _, m := range imgs[8:] {
		removed = append(removed, m.ID)
	}
	if err := rememberRemovedMedia(a, "400", removed); err != nil {
		t.Fatal(err)
	}
	page, next := pollLibraryPageFixture(t, nil, a, libraryCursor{})
	if len(page.items) != 8 || next.more() || page.items[0].ID != imgs[7].ID {
		t.Fatalf("all 60 recent photos hidden, returned=%d more=%t cursor=%q note=%q, want 8 remaining", len(page.items), next.more(), next.local.ID, page.note)
	}
}

func TestLibraryPagingLocalHiddenPreview(t *testing.T) {
	a, imgs := libraryPagingFixture(t, 32)
	var removed []string
	for _, m := range imgs[16:] {
		removed = append(removed, m.ID)
	}
	if err := rememberRemovedMedia(a, "400", removed); err != nil {
		t.Fatal(err)
	}
	media, _, _ := loadThreadMediaPreviews(t.Context(), nil, a, "400", false, nil)
	if len(media) != 8 || media[0].ID != imgs[15].ID {
		t.Fatalf("with 16 removed rows showing %d instead of the next 8 valid thumbnails", len(media))
	}
}

func TestLibraryPagingSameMSBoundary(t *testing.T) {
	a, imgs := libraryPagingFixture(t, 0)
	var rows []record
	for i := range 180 {
		m := railFixturePhoto(501+i, 1734500000000)
		m.ThreadID = "400"
		rows = append(rows, record{id: "400", msg: m})
		imgs = append(imgs, m)
	}
	if err := a.flush(rows); err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]int)
	var before libraryCursor
	for i := range 3 {
		page, next := pollLibraryPageFixture(t, nil, a, before)
		if len(page.items) != 60 || (i < 2) != next.more() {
			t.Fatalf("page %d length=%d, more=%t", i, len(page.items), next.more())
		}
		for _, m := range page.items {
			seen[m.ID]++
		}
		before = next
	}
	if len(seen) != len(imgs) {
		t.Fatalf("3 pages of 60 returned %d / %d unique items at the same timestamp", len(seen), len(imgs))
	}
}

func TestLibraryPagingMemberFilterBeforeLimit(t *testing.T) {
	a, _ := libraryPagingFixture(t, 68)
	rp := rightPanel
	rp.media.senderFilter, rp.media.senderUID = "B", "102"
	_, cursor := pollLibraryPageFixture(t, nil, a, libraryCursor{})
	items := rp.filteredMediaItems()
	if len(items) != 8 || cursor.more() {
		t.Fatalf("member B has 8 older photos, rendered %d filtered results; hasMore=%t", len(items), cursor.more())
	}
}

func TestLibraryPagingOutOfOrderInitialGap(t *testing.T) {
	a, imgs := libraryPagingFixture(t, 68)
	fresh := railFixturePhoto(9001, imgs[37].At)
	fresh.ThreadID = "400"
	var cursor libraryCursor
	page, err := readLocalLibrary(t.Context(), a, "400", libraryQuery{tab: libraryTabMedia}, &cursor, []inbox.Message{fresh}, 60, nil)
	more := !cursor.localDone
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range page {
		if m.ID == fresh.ID {
			return
		}
	}
	t.Fatalf("live photo %s between most recent and last local boundary absent; n=%d first=%s last=%s more=%s", fresh.ID, len(page), page[0].ID, page[len(page)-1].ID, strconv.FormatBool(more))
}

func TestLibraryPagingRepeatedServerCursorStops(t *testing.T) {
	a, _ := libraryPagingFixture(t, 0)
	for _, tc := range []struct {
		name   string
		tokens []string
		calls  int
	}{
		{"empty", []string{""}, 1}, {"stuck", []string{"5", "5"}, 2}, {"cycle", []string{"5", "6", "5"}, 3},
		{"long", []string{"5", "6", "7", "8"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
				if calls >= len(tc.tokens) {
					t.Fatal("read beyond available tokens")
				}
				id := tc.tokens[calls]
				calls++
				body := fmt.Sprintf(`{"error_code":0,"data":{"items":[],"has_more":true,"last_id":"%s"}}`, id)
				return &http.Response{StatusCode: 200, Request: r, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			page, err := readLibraryPage(t.Context(), c, a, "400", false, libraryQuery{tab: libraryTabMedia}, libraryCursor{}, nil, 60)
			if err != nil || calls != tc.calls || page.next.more() != (tc.name == "long") {
				t.Fatalf("requests=%d continuation=%v err=%v", calls, page.next.more(), err)
			}
		})
	}
}

func TestLibraryPagingChangingFilterDropsPendingWorker(t *testing.T) {
	a, _ := libraryPagingFixture(t, 68)
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	c := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return &http.Response{StatusCode: 200, Request: r, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"items":[],"has_more":false}}`))}, nil
	})
	var wg sync.WaitGroup
	online = &network{c: c, ctx: t.Context(), wg: &wg, archive: a, hidden: knownHiddenState()}
	rp := rightPanel
	rp.stack = []rightPanelScreen{rpMedia}
	rp.media.loaded = false
	rp.ensureScreenLoaded(rpMedia)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		wg.Wait()
		t.Fatal("worker never entered fake transport")
	}
	oldCh := rp.mediaCh
	rp.media.senderFilter, rp.media.senderUID = "B", "102"
	rp.mediaFilterChanged()
	ch := rp.mediaCh
	for range 8 {
		rp.ensureScreenLoaded(rpMedia)
	}
	close(release)
	wg.Wait()
	if ch == nil || ch == oldCh || ch != rp.mediaCh || calls.Load() != 2 {
		t.Fatalf("wrong pending channel or extra requests %d", calls.Load())
	}
	if !rightPanelPoll() || rp.media.loading {
		t.Fatal("new worker not applied")
	}
	if len(rp.media.items) != 8 || !rp.media.loaded || rp.media.hasMore || rp.media.items[0].UID != "102" {
		t.Fatalf("stale worker changed member results n=%d", len(rp.media.items))
	}
	rp.ensureScreenLoaded(rpMedia)
	if rp.mediaCh != nil || calls.Load() != 2 {
		t.Fatal("redraw restarted completed request")
	}
}

func TestLibraryPagingCancelledBeforeQuery(t *testing.T) {
	a, _ := libraryPagingFixture(t, 10)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := readLibraryPage(ctx, nil, a, "400", false, libraryQuery{tab: libraryTabMedia}, libraryCursor{}, nil, 60)
	if err != context.Canceled {
		t.Fatalf("cancelled query returned %v", err)
	}
}

func TestLibraryPagingBackRestoresBothCursors(t *testing.T) {
	_, items := libraryPagingFixture(t, 4)
	l := &chatLibrary{slot: 0, id: "400", tab: libraryTabMedia}
	l.cursor = libraryCursor{local: inbox.Message{ID: "10", At: 100}, server: "200"}
	old := l.cursor
	next := libraryCursor{local: inbox.Message{ID: "8", At: 80}, server: "180"}
	d := newSheet("Kho lưu trữ", nil)
	l.show(d, items, true, next)
	more := d.rows[len(d.rows)-1]
	if more.pick == nil {
		t.Fatal("next page unavailable")
	}
	more.pick()
	if l.cursor != next || len(l.previous) != 1 || sheet.goBack == nil {
		t.Fatal("lost next cursor")
	}
	sheet.goBack()
	if l.cursor != old || len(l.previous) != 0 {
		t.Fatal("did not restore original pair of cursors")
	}
}

func TestLibraryPagingPreviewHonorsVisibleTombstones(t *testing.T) {
	c := mockScopedMedia(t, `[{"group_id":"400","owner_id":"111","id":"10","client_msg_id":"123456","global_msg_id":"101","type":"media","sub_type":1,"send_dttm":1734499000,"href":"https://photo.zadn.vn/fixture.jpg"}]`, false)
	for _, tc := range []struct {
		name string
		msg  inbox.Message
		want int
	}{
		{"deleted", inbox.Message{ID: "101", ThreadID: "400", DeletedForMe: true}, 0},
		{"recalled", inbox.Message{ID: "101", ThreadID: "400", Recalled: true}, 0},
		{"expired", inbox.Message{ID: "101", ThreadID: "400", Expired: true}, 0},
		{"ttl", inbox.Message{ID: "101", ThreadID: "400", Expires: 1}, 0},
		{"global", inbox.Message{ID: "91", GlobalID: "101", ThreadID: "400", DeletedForMe: true}, 0},
		{"foreign", inbox.Message{ID: "101", ThreadID: "u400", DeletedForMe: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			visible := []inbox.Message{tc.msg}
			media, _, _ := loadThreadMediaPreviews(t.Context(), c, nil, "400", false, visible)
			page, err := readLibraryPage(t.Context(), c, nil, "400", false, libraryQuery{tab: libraryTabMedia}, libraryCursor{}, visible, 60)
			if err != nil || len(media) != tc.want || len(page.items) != tc.want {
				t.Fatalf("visible tombstone escaped into preview=%d library=%d want=%d err=%v", len(media), len(page.items), tc.want, err)
			}
		})
	}
}

func TestLibraryPagingDateBounds(t *testing.T) {
	now := time.Date(2027, 1, 2, 14, 0, 0, 0, time.Local)
	for _, filter := range []int{libraryDateToday, libraryDate7Days, libraryDate30Days} {
		l := chatLibrary{tab: libraryTabMedia, dateFilter: filter}
		start, end := l.dateRangeMS(now)
		for _, tc := range []struct {
			at   int64
			want bool
		}{{0, false}, {start - 1, false}, {start, true}, {end, true}, {end + 1, false}} {
			m := railFixturePhoto(101, tc.at)
			if l.matchesFilters(m, now) != tc.want {
				t.Errorf("date preset %d, timestamp %d: want %t", filter, tc.at, tc.want)
			}
		}
	}
}

func TestLibraryPagingDeletedRowsCannotRemainInFilter(t *testing.T) {
	l := chatLibrary{tab: libraryTabMedia}
	m := railFixturePhoto(101, time.Now().UnixMilli())
	m.DeletedForMe = true
	if l.matchesFilters(m, time.Now()) {
		t.Fatal("deleted card still eligible for pending panel or sheet")
	}
	m.DeletedForMe, m.Expired = false, true
	if l.matchesFilters(m, time.Now()) {
		t.Fatal("expired card still eligible for pending panel or sheet")
	}
}

func TestLibraryPagingStopAtDateLowerBound(t *testing.T) {
	a, _ := libraryPagingFixture(t, 256)
	fresh := railFixturePhoto(42001, time.Now().Add(-time.Hour).UnixMilli())
	fresh.ThreadID = "400"
	if err := a.flush([]record{{id: "400", msg: fresh}}); err != nil {
		t.Fatal(err)
	}
	page, err := readLibraryPage(t.Context(), nil, a, "400", false, libraryQuery{tab: libraryTabMedia, dateFilter: libraryDate7Days}, libraryCursor{}, nil, 60)
	if err != nil || len(page.items) != 1 || page.next.more() || page.next.local.ID != fresh.ID {
		t.Fatalf("date scan crossed old rows or lost newest photo, got %d, err=%v", len(page.items), err)
	}
}

func TestLibraryPagingPCPhotoLimitBothViews(t *testing.T) {
	a, imgs := libraryPagingFixture(t, 101)
	c := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Request: r, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"items":[],"has_more":false}}`))}, nil
	})
	var wg sync.WaitGroup
	online = &network{c: c, ctx: t.Context(), wg: &wg, archive: a, hidden: knownHiddenState()}
	rp := rightPanel
	rp.stack = []rightPanelScreen{rpMedia}
	for i, n := range []int{50, 100, 101} {
		rp.loadMediaAsync(0, groups.rows[0], i > 0)
		wg.Wait()
		if !rightPanelPoll() || len(rp.media.items) != n || rp.media.hasMore != (i < 2) {
			t.Fatalf("panel page %d, total=%d more=%v", i, len(rp.media.items), rp.media.hasMore)
		}
	}
	for i, m := range rp.media.items {
		if m.ID != imgs[len(imgs)-1-i].ID {
			t.Fatalf("wrong item at panel position %d", i)
		}
	}
	l := &chatLibrary{slot: 0, id: "400", tab: libraryTabMedia}
	l.open()
	for i, n := range []int{50, 50, 1} {
		wg.Wait()
		if sheet == nil || !sheet.poll() {
			t.Fatalf("sheet page %d did not arrive", i)
		}
		rows := sheet.rows
		count := len(rows) - 1
		if i < 2 {
			count--
		}
		if count != n {
			t.Fatalf("sheet page %d count=%d, want %d", i, count, n)
		}
		if i < 2 {
			more := rows[len(rows)-1]
			if more.title != "Xem thêm mục cũ hơn" || more.pick == nil {
				t.Fatal("sheet lost next-page action")
			}
			more.pick()
		}
	}
	if libraryLocalLimit(libraryTabFile, 60) != 60 || libraryLocalLimit(libraryTabLink, 100) != 100 {
		t.Fatal("image limit leaked into files or links")
	}
}
