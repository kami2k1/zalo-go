package desktop

import (
	"fmt"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
	"zalo-go/internal/inbox"
)

func TestArchiveLongScroll(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal := groups, online, selected, live, local
	defer func() { groups, online, selected, live, local = oldG, oldN, oldSel, oldLive, oldLocal }()
	local = nil
	a, err := openArchive(t.TempDir(), "42")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	const total = 1027
	for i := range total {
		// A page boundary often falls in a burst with identical timestamps.
		a.Put("u57", inbox.Message{ID: strconv.Itoa(i + 1), At: int64(i/67 + 1), Text: "Tin nhắn mẫu " + strconv.Itoa(i+1)})
	}
	a.drain()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u57", "Thử nghiệm", 0)
	selected, live = 0, true
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "u57", Direct: true}}}
	wg := &sync.WaitGroup{}
	online = &network{archive: a, ctx: t.Context(), wg: wg, ready: make(chan syncResult, 2)}
	fetch := func() {
		t.Helper()
		for attempts := 0; attempts < 2 && groups.syncing; attempts++ {
			online.due = time.Now().Add(-time.Second)
			online.tick()
			wg.Wait()
			for len(online.ready) > 0 {
				online.tick()
			}
		}
		if groups.syncing || len(groups.page) > historyWindow || len(groups.history) > inbox.MaxPage {
			t.Fatalf("invalid paging state %v %d %d", groups.syncing, len(groups.page), len(groups.history))
		}
	}
	online.schedule("u57")
	fetch()
	var all []string
	unique := map[string]bool{}
	for n := 0; n < 100; n++ {
		for _, m := range groups.page[groups.pageOffset:] {
			if unique[m.ID] {
				t.Fatalf("duplicate %s", m.ID)
			}
			unique[m.ID] = true
			all = append(all, m.ID)
		}
		groups.pageOffset = len(groups.page) - 1
		groups.scroll(1)
		if !groups.syncing {
			t.Fatal("stopped too early")
		}
		fetch()
		if groups.noOlder {
			break
		}
	}
	if len(all) != total || !groups.detached {
		t.Fatalf("read %d out of %d", len(all), total)
	}
	idx := len(all) - 1
	for n := 0; n < 100; n++ {
		for j := groups.pageOffset; j >= 0; j-- {
			if idx < 0 || groups.page[j].ID != all[idx] {
				t.Fatalf("unexpected message at %d", idx)
			}
			idx--
		}
		groups.pageOffset = 0
		groups.scroll(-1)
		if !groups.syncing {
			t.Fatal("failed to request newer page")
		}
		fetch()
		if groups.atLatest() {
			break
		}
	}
	if idx != -1 || groups.page[0].ID != all[0] {
		t.Fatalf("wrong newest page, remaining %d", idx+1)
	}
	// The user can click the bottom arrow while an older page is in flight.
	groups.pageOffset = len(groups.page) - 1
	groups.scroll(1)
	online.fetch()
	wg.Wait()
	groups.latest()
	online.tick()
	if !groups.atLatest() || groups.page[0].ID != all[0] {
		t.Fatal("late history moved the viewport")
	}
}

func TestChooserLongLists(t *testing.T) {
	oldG, oldN, oldSel, oldPeople, oldLocal := groups, online, selected, people, local
	oldTitle, oldText, oldAction, oldBoard := modalTitle, modalText, modalAction, boardIndex
	defer func() {
		closeMenu()
		groups, online, selected, people, local = oldG, oldN, oldSel, oldPeople, oldLocal
		modalTitle, modalText, modalAction, boardIndex = oldTitle, oldText, oldAction, oldBoard
	}()
	online = &network{hidden: knownHiddenState(), requests: make(chan operation, 1)}
	groups = &groupView{}
	local = nil
	people = nil
	selected = 0
	for i := range 2000 {
		name := fmt.Sprintf("Nhóm thử %04d", i)
		groups.order = append(groups.order, i)
		groups.rows = append(groups.rows, inbox.Row{ID: model.ID(strconv.Itoa(i + 1)), Name: name, At: int64(2000 - i)})
		people = append(people, thread{name: name})
	}
	m := inbox.Message{ID: "45", Text: "Chào cả nhà"}
	forwardMenu(m, 400, 550)
	p := requireForwardDialog(t)
	if len(p.matches) != 2000 || p.layout().rows() > 12 || len(menuItems) != 0 {
		t.Fatal("unbounded or missing forward dialog")
	}
	for range 16 {
		keyDown(1073741905, false)
	}
	if p.recipients[p.matches[p.at]].name != people[16].name {
		t.Fatal("keyboard scrolling")
	}
	slices.Reverse(groups.order)
	appendInput("NHÓM THỬ 1999")
	if len(p.matches) != 1 || p.recipients[p.matches[0]].name != people[1999].name {
		t.Fatal("search failed")
	}
	keyDown(13, false)
	if len(p.picked) != 1 || len(online.requests) != 0 || chooser != nil {
		t.Fatal("wrong confirmation state")
	}
	keyDown(13, true)
	select {
	case got := <-online.requests:
		if got.id != "2000" || got.text != m.Text {
			t.Fatal("wrong recipient")
		}
	default:
		t.Fatal("missing forward")
	}
	modalTitle = ""
	modalAction = nil
	for i := range 50 {
		groups.board = append(groups.board, inbox.Message{ID: strconv.Itoa(i + 1), Text: fmt.Sprintf("Tin ghim %02d", i)})
	}
	openPins()
	appendInput("ghim 48")
	keyDown(13, false)
	if boardIndex != 48 || modalText != "Tin ghim 48" {
		t.Fatal("pin not accessible")
	}
}

func TestPagingBidirectionalWindowAndExactStringIDs(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal := groups, online, selected, live, local
	defer func() { groups, online, selected, live, local = oldG, oldN, oldSel, oldLive, oldLocal }()
	local = nil
	a, err := openArchive(t.TempDir(), "501")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	// Exact string msgIds above 2^53 (9007199254740992) that would collide in float64,
	// with bursts of duplicate timestamps across page boundaries.
	const baseID uint64 = 9007199254740992
	const total = 320
	for i := range total {
		id := strconv.FormatUint(baseID+uint64(i), 10)
		a.Put("u88", inbox.Message{
			ID:   id,
			At:   int64(1700000000000 + i/19),
			Text: "Tin >2^53 " + id,
		})
	}
	a.drain()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u88", "Chuỗi ID lớn", 0)
	selected, live = 0, true
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "u88", Direct: true}}}
	wg := &sync.WaitGroup{}
	online = &network{archive: a, ctx: t.Context(), wg: wg, ready: make(chan syncResult, 2)}
	fetch := func() {
		t.Helper()
		for attempts := 0; attempts < 2 && groups.syncing; attempts++ {
			online.due = time.Now().Add(-time.Second)
			online.tick()
			wg.Wait()
			for len(online.ready) > 0 {
				online.tick()
			}
		}
		if groups.syncing {
			t.Fatal("sync did not settle")
		}
		if len(groups.page) > historyWindow {
			t.Fatalf("viewport window exceeded %d: got %d", historyWindow, len(groups.page))
		}
		if len(groups.page) > 0 && (groups.pageOffset < 0 || groups.pageOffset >= len(groups.page)) {
			t.Fatalf("pageOffset %d out of bounds [0,%d)", groups.pageOffset, len(groups.page))
		}
	}

	online.schedule("u88")
	fetch()

	var all []string
	seen := make(map[string]bool, total)
	for step := 0; step < 50; step++ {
		for _, m := range groups.page[groups.pageOffset:] {
			if seen[m.ID] {
				t.Fatalf("duplicate >2^53 id %s at step %d", m.ID, step)
			}
			seen[m.ID] = true
			all = append(all, m.ID)
		}
		groups.pageOffset = len(groups.page) - 1
		groups.scroll(1)
		if !groups.syncing {
			t.Fatalf("stopped early after %d messages", len(all))
		}
		fetch()
		if groups.noOlder {
			break
		}
	}
	if len(all) != total {
		t.Fatalf("scrolled up %d/%d messages", len(all), total)
	}
	if !groups.detached || len(groups.page) != historyWindow {
		t.Fatalf("expected detached bounded window (%d), got detached=%v len=%d", historyWindow, groups.detached, len(groups.page))
	}

	// Scroll back down and verify exact reverse continuity of every >2^53 ID.
	idx := len(all) - 1
	for step := 0; step < 50; step++ {
		for j := groups.pageOffset; j >= 0; j-- {
			if idx < 0 || groups.page[j].ID != all[idx] {
				t.Fatalf("downward mismatch at idx=%d: got %q want %q", idx, groups.page[j].ID, all[idx])
			}
			idx--
		}
		groups.pageOffset = 0
		groups.scroll(-1)
		if !groups.syncing {
			t.Fatalf("failed to request newer page at step %d (idx=%d)", step, idx)
		}
		fetch()
		if groups.atLatest() {
			break
		}
	}
	if idx != -1 || !groups.atLatest() || groups.page[0].ID != all[0] {
		t.Fatalf("incomplete downward return: remaining=%d atLatest=%v top=%q", idx+1, groups.atLatest(), groups.page[0].ID)
	}
}

func TestPagingOverlappingPagesAndDuplicateTimestamps(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal := groups, online, selected, live, local
	defer func() { groups, online, selected, live, local = oldG, oldN, oldSel, oldLive, oldLocal }()
	local = nil
	selected, live = 0, true

	t.Run("older_overlap_dedup_live_and_recall", func(t *testing.T) {
		s := inbox.NewPrivate()
		defer s.Close()
		s.Describe("200", "Nhóm trùng giờ", 5)
		edge := inbox.Message{ID: "9007199254740993", At: 100, Text: "edge"}
		g := &groupView{
			store: s,
			rows:  []inbox.Row{{ID: "200"}},
			page: []inbox.Message{
				{ID: "9007199254740995", At: 100, Text: "visible-1"},
				{ID: "9007199254740994", At: 100, Text: "visible-2"},
				edge,
			},
			pageOffset: 2,
		}
		incoming := []inbox.Message{
			{ID: "9007199254741005", At: 105, Text: "live-straggler"},
			{ID: "9007199254740995", At: 100, Text: "Tin nhắn đã thu hồi", Recalled: true},
			edge,
			{ID: "", At: 99, Text: "empty-id"},
			{ID: "9007199254740992", At: 100, Text: "older-same-ts-a"},
			{ID: "9007199254740992", At: 100, Text: "older-same-ts-a-dup"},
			{ID: "9007199254740991", At: 99, Text: "older-prev-ts"},
		}
		origIncoming := slices.Clone(incoming)
		g.extendPage(syncResult{history: incoming, historyOK: true, older: true}, edge, true)

		if !slices.Equal(incoming, origIncoming) {
			t.Fatal("extendPage mutated caller's r.history slice")
		}
		wantIDs := []string{
			"9007199254740995",
			"9007199254740994",
			"9007199254740993",
			"9007199254740992",
			"9007199254740991",
		}
		if len(g.page) != len(wantIDs) {
			t.Fatalf("got %d msgs, want %d", len(g.page), len(wantIDs))
		}
		for i, want := range wantIDs {
			if g.page[i].ID != want {
				t.Fatalf("page[%d] = %s, want %s", i, g.page[i].ID, want)
			}
		}
		if g.pageOffset != 3 || g.page[g.pageOffset].ID != "9007199254740992" {
			t.Fatalf("wrong anchor pageOffset=%d", g.pageOffset)
		}
		if !g.page[0].Recalled || g.page[0].Text != "Tin nhắn đã thu hồi" {
			t.Fatal("monotonic recall did not propagate onto overlapping visible message")
		}
		if g.noOlder {
			t.Fatal("unexpected noOlder=true when older messages were added")
		}
	})

	t.Run("newer_overlap_dedup_straggler_and_order", func(t *testing.T) {
		s := inbox.NewPrivate()
		defer s.Close()
		s.Describe("200", "Nhóm trùng giờ", 5)
		edge := inbox.Message{ID: "9007199254740993", At: 100, Text: "edge"}
		g := &groupView{
			store: s,
			rows:  []inbox.Row{{ID: "200"}},
			page: []inbox.Message{
				edge,
				{ID: "9007199254740992", At: 100, Text: "below-edge"},
			},
			pageOffset: 0,
			detached:   true,
			noOlder:    true,
		}
		incoming := []inbox.Message{
			{ID: "9007199254740996", At: 101, Text: "newer-1"},
			{ID: "9007199254740995", At: 100, Text: "newer-same-ts-1"},
			{ID: "9007199254740995", At: 100, Text: "newer-same-ts-1-dup"},
			{ID: "9007199254740994", At: 100, Text: "newer-same-ts-2"},
			// Reversed overlap of already-visible messages must NOT scramble g.page.
			{ID: "9007199254740992", At: 100, Text: "below-edge"},
			edge,
			// Older straggler must NOT be counted as newer or shift pageOffset.
			{ID: "9007199254740900", At: 50, Text: "older-straggler"},
			{ID: "", At: 102, Text: "empty-id"},
		}
		g.extendPage(syncResult{history: incoming, historyOK: true, older: true, newer: true}, edge, true)

		wantIDs := []string{
			"9007199254740996",
			"9007199254740995",
			"9007199254740994",
			"9007199254740993",
			"9007199254740992",
		}
		if len(g.page) != len(wantIDs) {
			t.Fatalf("got %d msgs, want %d", len(g.page), len(wantIDs))
		}
		for i, want := range wantIDs {
			if g.page[i].ID != want {
				t.Fatalf("page[%d] = %s, want %s", i, g.page[i].ID, want)
			}
		}
		if g.pageOffset != 2 || g.page[g.pageOffset].ID != "9007199254740994" {
			t.Fatalf("wrong newer anchor: pageOffset=%d id=%s", g.pageOffset, g.page[g.pageOffset].ID)
		}
		if g.noOlder {
			t.Fatal("expected noOlder=false after newer page load")
		}
	})

	t.Run("oversized_batch_bounds_both_directions", func(t *testing.T) {
		s := inbox.NewPrivate()
		defer s.Close()
		s.Describe("201", "Lô lớn", 3)

		// 1) Older batch of 200 messages when current page has 32.
		base := make([]inbox.Message, 32)
		for i := range base {
			base[i] = inbox.Message{ID: strconv.Itoa(1000 - i), At: int64(1000 - i)}
		}
		g := &groupView{store: s, rows: []inbox.Row{{ID: "201"}}, page: slices.Clone(base), pageOffset: 31}
		hugeOlder := make([]inbox.Message, 200)
		for i := range hugeOlder {
			hugeOlder[i] = inbox.Message{ID: strconv.Itoa(968 - i), At: int64(968 - i)}
		}
		g.extendPage(syncResult{history: hugeOlder, historyOK: true, older: true}, base[31], true)
		if len(g.page) != historyWindow {
			t.Fatalf("older oversized len=%d, want %d", len(g.page), historyWindow)
		}
		if g.pageOffset != 0 || g.page[0].ID != "968" || !g.detached || g.noOlder {
			t.Fatalf("bad older oversized window: offset=%d first=%s detached=%v noOlder=%v", g.pageOffset, g.page[0].ID, g.detached, g.noOlder)
		}

		// 2) Newer batch of 200 messages when detached at edge "500".
		g2 := &groupView{
			store:      s,
			rows:       []inbox.Row{{ID: "201"}},
			page:       []inbox.Message{{ID: "500", At: 500}, {ID: "499", At: 499}},
			pageOffset: 0,
			detached:   true,
		}
		hugeNewer := make([]inbox.Message, 200)
		for i := range hugeNewer {
			hugeNewer[i] = inbox.Message{ID: strconv.Itoa(700 - i), At: int64(700 - i)}
		}
		g2.extendPage(syncResult{history: hugeNewer, historyOK: true, older: true, newer: true}, g2.page[0], true)
		if len(g2.page) != historyWindow {
			t.Fatalf("newer oversized len=%d, want %d", len(g2.page), historyWindow)
		}
		if g2.pageOffset != historyWindow-1 || g2.page[g2.pageOffset].ID != "501" {
			t.Fatalf("bad newer oversized window: offset=%d id=%s", g2.pageOffset, g2.page[g2.pageOffset].ID)
		}
	})

	t.Run("failed_fetch_does_not_jump_or_mark_end", func(t *testing.T) {
		s := inbox.NewPrivate()
		defer s.Close()
		s.Describe("202", "Lỗi mạng", 2)
		edge := inbox.Message{ID: "50", At: 50}
		g := &groupView{
			store:      s,
			rows:       []inbox.Row{{ID: "202"}},
			page:       []inbox.Message{edge, {ID: "49", At: 49}},
			pageOffset: 1,
		}
		// Failed older response with only duplicate edge must NOT set noOlder=true.
		g.extendPage(syncResult{history: []inbox.Message{edge}, historyOK: false, older: true}, g.page[1], true)
		if g.noOlder || g.pageOffset != 1 {
			t.Fatalf("failed older fetch corrupted state: noOlder=%v offset=%d", g.noOlder, g.pageOffset)
		}

		// Failed newer response with only older straggler must NOT call g.latest().
		g.pageOffset = 0
		g.detached = true
		g.extendPage(syncResult{history: []inbox.Message{{ID: "10", At: 10}}, historyOK: false, older: true, newer: true}, edge, true)
		if !g.detached || g.pageOffset != 0 || g.page[0].ID != "50" {
			t.Fatalf("failed newer fetch jumped viewport: detached=%v offset=%d top=%s", g.detached, g.pageOffset, g.page[0].ID)
		}
	})

	t.Run("unarchived_caps_history_at_256", func(t *testing.T) {
		s := inbox.NewPrivate()
		defer s.Close()
		s.Describe("203", "Không lưu đĩa", 2)
		g := &groupView{
			store:      s,
			rows:       []inbox.Row{{ID: "203"}},
			page:       []inbox.Message{{ID: "300", At: 300}},
			history:    []inbox.Message{{ID: "300", At: 300}},
			pageOffset: 0,
		}
		batch := make([]inbox.Message, 280)
		for i := range batch {
			batch[i] = inbox.Message{ID: strconv.Itoa(299 - i), At: int64(299 - i)}
		}
		g.extendPage(syncResult{history: batch, historyOK: true, older: true}, g.page[0], false)
		if len(g.history) != 2*historyWindow || g.detached {
			t.Fatalf("unarchived history len=%d detached=%v", len(g.history), g.detached)
		}
	})
}

func TestPagingLiveMessageMidScrollKeepsAnchor(t *testing.T) {
	oldG, oldN, oldSel, oldLive, oldLocal, oldPeople := groups, online, selected, live, local, people
	oldInfo, oldOff, oldHov, oldQ, oldU := infoOpen, offset, hovering, query, unread
	defer func() {
		groups, online, selected, live, local, people = oldG, oldN, oldSel, oldLive, oldLocal, oldPeople
		infoOpen, offset, hovering, query, unread = oldInfo, oldOff, oldHov, oldQ, oldU
	}()
	local = nil
	people = nil

	a, err := openArchive(t.TempDir(), "502")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	const initial = 190
	for i := 1; i <= initial; i++ {
		a.Put("u90", inbox.Message{
			ID:   strconv.Itoa(i),
			At:   int64(1000 + i),
			Text: fmt.Sprintf("Lịch sử %d", i),
		})
	}
	a.drain()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u90", "Cuộn khi có tin mới", 0)
	live = true
	installGroups(s, 1)
	wg := &sync.WaitGroup{}
	online = &network{
		archive: a,
		ctx:     t.Context(),
		wg:      wg,
		ready:   make(chan syncResult, 4),
		updates: make(chan model.ID, 4),
	}
	fetch := func() {
		t.Helper()
		for attempts := 0; attempts < 3 && groups.syncing; attempts++ {
			online.due = time.Now().Add(-time.Second)
			online.tick()
			wg.Wait()
			for len(online.ready) > 0 {
				online.tick()
			}
		}
		if groups.syncing {
			t.Fatal("sync did not finish")
		}
	}

	online.schedule("u90")
	fetch()
	if len(groups.page) != 32 || groups.page[0].ID != "190" {
		t.Fatalf("unexpected initial page len=%d top=%v", len(groups.page), groups.page)
	}

	// 1) Scroll up mid-page (not detached yet); live message arrives.
	groups.scroll(4) // moves pageOffset from 0 -> 8
	anchorID := groups.page[groups.pageOffset].ID
	anchorOffset := groups.pageOffset
	s.Add(event.GroupMessage{
		GroupID: "u90",
		Message: model.Message{MsgID: "191", TimestampMS: 1191, MsgType: model.MsgTypeText, Content: "Tin mới 1"},
	})
	groups.refresh()
	if groups.pageOffset != anchorOffset || groups.page[groups.pageOffset].ID != anchorID {
		t.Fatalf("live message jumped mid-page anchor: got (%d,%s) want (%d,%s)", groups.pageOffset, groups.page[groups.pageOffset].ID, anchorOffset, anchorID)
	}

	// 2) Scroll to top of current page and start loading older page while ANOTHER live message arrives in flight.
	groups.pageOffset = len(groups.page) - 1
	edgeID := groups.page[groups.pageOffset].ID
	groups.scroll(1)
	if !groups.syncing {
		t.Fatal("expected older page request")
	}
	online.fetch()
	wg.Wait()
	// Deliver live message + update signal BEFORE older page result is processed.
	s.Add(event.GroupMessage{
		GroupID: "u90",
		Message: model.Message{MsgID: "192", TimestampMS: 1192, MsgType: model.MsgTypeText, Content: "Tin mới 2 trong lúc tải"},
	})
	groups.refresh()
	online.updates <- "u90"
	// Process ready older page and any follow-up refreshAgain.
	for len(online.ready) > 0 {
		online.tick()
	}
	if groups.page[groups.pageOffset].ID != "158" {
		t.Fatalf("older page anchor broken by live msg: edge=%s offset=%d id=%s", edgeID, groups.pageOffset, groups.page[groups.pageOffset].ID)
	}
	// Let any queued refreshAgain complete and confirm viewport STILL stays on "158".
	if groups.syncing {
		fetch()
	}
	if groups.page[groups.pageOffset].ID != "158" {
		t.Fatalf("follow-up live refresh jumped anchor away from 158 to %s", groups.page[groups.pageOffset].ID)
	}

	// 3) Continue scrolling up past historyWindow (128) until detached, then receive live message #193.
	for !groups.detached && !groups.noOlder {
		groups.pageOffset = len(groups.page) - 1
		groups.scroll(1)
		fetch()
	}
	if !groups.detached || len(groups.page) != historyWindow {
		t.Fatalf("expected detached window, detached=%v len=%d", groups.detached, len(groups.page))
	}
	detachedAnchor := groups.page[groups.pageOffset].ID
	s.Add(event.GroupMessage{
		GroupID: "u90",
		Message: model.Message{MsgID: "193", TimestampMS: 1193, MsgType: model.MsgTypeText, Content: "Tin mới 3 khi detached"},
	})
	groups.refresh()
	if !groups.detached || groups.page[groups.pageOffset].ID != detachedAnchor {
		t.Fatalf("live message jumped detached anchor: detached=%v id=%s want %s", groups.detached, groups.page[groups.pageOffset].ID, detachedAnchor)
	}

	// 4) Scroll all the way back down to latest and verify live messages 193, 192, 191 appear once at the top.
	for steps := 0; steps < 20 && !groups.atLatest(); steps++ {
		groups.pageOffset = 0
		groups.scroll(-1)
		if groups.syncing {
			fetch()
		}
	}
	if !groups.atLatest() {
		t.Fatal("failed to reattach to latest after downward scroll")
	}
	if len(groups.page) < 4 || groups.page[0].ID != "193" || groups.page[1].ID != "192" || groups.page[2].ID != "191" || groups.page[3].ID != "190" {
		t.Fatalf("unexpected latest order after live messages: %+v", groups.page[:min(5, len(groups.page))])
	}
	seen := map[string]bool{}
	for _, m := range groups.page {
		if seen[m.ID] {
			t.Fatalf("duplicate message %s at latest", m.ID)
		}
		seen[m.ID] = true
	}
}
