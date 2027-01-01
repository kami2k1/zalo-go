package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestFindEncryptedHistory(t *testing.T) {
	a, err := openArchive(t.TempDir(), "92")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	for i := 1; i <= 600; i++ {
		body := "Tin bình thường"
		if i == 33 || i == 333 || i == 544 {
			body = "Lịch HẸN cuối tuần"
		}
		a.Put("u5", inbox.Message{ID: strconv.Itoa(i), At: int64(i), Text: body})
	}
	a.Forget("u5", "544")
	a.Put("u6", inbox.Message{ID: "545", At: 545, Text: "Lịch HẸN cuối tuần"})
	a.drain()
	ctx := t.Context()
	get := func(edge inbox.Message, dir int, want string) inbox.Message {
		t.Helper()
		r := a.find(ctx, "u5", "hẹn", edge, dir)
		if r.err != nil || len(r.page) == 0 || r.page[r.index].ID != want || len(r.page) > 2*inbox.MaxPage {
			t.Fatalf("missing %s in direction %d, count %d, err %v", want, dir, len(r.page), r.err)
		}
		return r.page[r.index]
	}
	first := get(inbox.Message{}, 1, "333")
	second := get(first, 1, "33")
	get(second, 1, "333")
	get(first, -1, "33")
	get(second, -1, "333")
	if miss := a.find(ctx, "u5", "không có", first, 1); miss.err != nil || len(miss.page) != 0 {
		t.Fatal("false match")
	}
	stopped, stop := context.WithCancel(ctx)
	stop()
	if a.find(stopped, "u5", "hẹn", first, 1).err != context.Canceled {
		t.Fatal("ignored cancellation")
	}

	oldG, oldN, oldSel, oldQuery, oldSearch := groups, online, selected, findText, searchInChat
	defer func() { groups, online, selected, findText, searchInChat = oldG, oldN, oldSel, oldQuery, oldSearch }()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u5", "Mẫu", 0)
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "u5", Direct: true}}}
	groups.page, err = a.page(ctx, "u5", inbox.Message{})
	if err != nil {
		t.Fatal(err)
	}
	selected, findText, searchInChat = 0, "HẸN", true
	online = &network{archive: a, ctx: ctx, wg: &sync.WaitGroup{}, current: "u5", hidden: knownHiddenState()}
	findNext(1)
	online.wg.Wait()
	if !online.tick() || !groups.detached || groups.page[groups.pageOffset].ID != "333" {
		t.Fatal("failed to open search result")
	}
	findNext(1)
	online.wg.Wait()
	findText = "đã gõ thêm"
	online.tick()
	if groups.page[groups.pageOffset].ID != "333" || online.search != nil {
		t.Fatal("stale query changed the page")
	}
	findText = "Hẹn"
	findNext(1)
	online.wg.Wait()
	online.tick()
	if groups.page[groups.pageOffset].ID != "33" {
		t.Fatal("failed to find older hit")
	}
}

func TestHistorySearchNormalizationAndDirection(t *testing.T) {
	a, err := openArchive(t.TempDir(), "93")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	// Seed 45 messages including NFC, NFD, đ/Đ, and duplicate timestamps at At=20.
	records := make([]record, 0, 50)
	for i := 1; i <= 45; i++ {
		at := int64(i)
		body := fmt.Sprintf("Tin thường %d", i)
		switch i {
		case 5:
			body = "Đường phố Hà Nội chiều mưa"
		case 20:
			at = 20
			body = "Đặt lịch hẹn tại quán cũ" // NFD combining marks
		case 21:
			at = 20
			body = "Tin cùng mili giây không khớp"
		case 22:
			at = 20
			body = "ĐẶT LỊCH HẸN gấp"
		case 40:
			body = "Gặp nhau ở đường Nguyễn Huệ"
		}
		records = append(records, record{id: "u10", msg: inbox.Message{ID: strconv.Itoa(i), At: at, Text: body}})
	}
	if err := a.flush(records); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	// Empty, whitespace, and combining-mark-only queries must never match.
	for _, blank := range []string{"", "   ", "\t\n", "\u0301\u0323", " \u0300 "} {
		if r := a.find(ctx, "u10", blank, inbox.Message{}, 1); r.err != nil || len(r.page) != 0 {
			t.Fatalf("blank query %q matched unexpectedly: %+v", blank, r)
		}
	}
	if r := a.find(ctx, "", "hẹn", inbox.Message{}, 1); r.err != nil || len(r.page) != 0 {
		t.Fatalf("empty thread matched unexpectedly: %+v", r)
	}

	// Query boundary normalization: NFC, NFD, uppercase, whitespace, and accent-free all match.
	for _, q := range []string{"đặt lịch hẹn", "  DAT LICH HEN  ", "ĐẶT LỊCH HẸN", "Đặt lịch hẹn"} {
		r := a.find(ctx, "u10", q, inbox.Message{}, 1)
		if r.err != nil || len(r.page) == 0 || (r.page[r.index].ID != "20" && r.page[r.index].ID != "22") {
			t.Fatalf("query %q failed: idx=%d len=%d err=%v", q, r.index, len(r.page), r.err)
		}
	}

	// Verify forward (dir=1), backward (dir=-1), and wrap-around with duplicate timestamps.
	first := a.find(ctx, "u10", "đặt lịch hẹn", inbox.Message{}, 1)
	if first.err != nil || len(first.page) == 0 {
		t.Fatalf("first hit failed: %v", first.err)
	}
	firstHit := first.page[first.index]
	second := a.find(ctx, "u10", "DAT LICH HEN", firstHit, 1)
	if second.err != nil || len(second.page) == 0 || second.page[second.index].ID == firstHit.ID {
		t.Fatalf("second forward hit failed: got %+v vs first %s", second, firstHit.ID)
	}
	secondHit := second.page[second.index]
	wrappedFwd := a.find(ctx, "u10", "đặt lịch", secondHit, 1)
	if wrappedFwd.err != nil || len(wrappedFwd.page) == 0 || wrappedFwd.page[wrappedFwd.index].ID != firstHit.ID {
		t.Fatalf("forward wrap failed: want %s got %+v", firstHit.ID, wrappedFwd)
	}
	back := a.find(ctx, "u10", "đặt lịch", secondHit, -1)
	if back.err != nil || len(back.page) == 0 || back.page[back.index].ID != firstHit.ID {
		t.Fatalf("backward hit failed: want %s got %+v", firstHit.ID, back)
	}
	wrappedBack := a.find(ctx, "u10", "đặt lịch", firstHit, -1)
	if wrappedBack.err != nil || len(wrappedBack.page) == 0 || wrappedBack.page[wrappedBack.index].ID != secondHit.ID {
		t.Fatalf("backward wrap failed: want %s got %+v", secondHit.ID, wrappedBack)
	}

	// Single-match wrap-around returns the sole match cleanly in both directions.
	only := a.find(ctx, "u10", "nguyen hue", inbox.Message{}, 1)
	if only.err != nil || len(only.page) == 0 || only.page[only.index].ID != "40" {
		t.Fatalf("single match failed: %+v", only)
	}
	for _, dir := range []int{1, -1} {
		again := a.find(ctx, "u10", "NGUYỄN HUỆ", only.page[only.index], dir)
		if again.err != nil || len(again.page) == 0 || again.page[again.index].ID != "40" {
			t.Fatalf("single match wrap dir=%d failed: %+v", dir, again)
		}
	}

	// Calling searchHistory directly with unnormalized Vietnamese query must fold at boundary
	// and must not infinite-loop on invalid dir=0.
	oldG, oldN, oldSel, oldFind, oldInChat := groups, online, selected, findText, searchInChat
	defer func() { groups, online, selected, findText, searchInChat = oldG, oldN, oldSel, oldFind, oldInChat }()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u10", "Test", 0)
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "u10", Direct: true}},
		page: []inbox.Message{
			{ID: "ram-2", At: 1002, Text: "Tin mới trên RAM về đường phố"},
			{ID: "ram-1", At: 1001, Text: "Tin khác trên RAM"},
			{ID: "ram-0", At: 1000, Text: "Tin ĐƯỜNG PHỐ cũ hơn trên RAM"},
		},
		pageOffset: 0,
	}
	selected, findText, searchInChat = 0, "  ĐƯỜNG PHỐ  ", true
	online = &network{archive: a, ctx: ctx, wg: &sync.WaitGroup{}, current: "u10", hidden: knownHiddenState()}

	// dir=0 is ignored safely.
	online.searchHistory("đường phố", 0)
	if online.search != nil || groups.pageOffset != 0 {
		t.Fatal("dir=0 should be ignored")
	}

	// Unfolded query matches in-RAM page directly (older item at index 2).
	online.searchHistory("  ĐƯỜNG PHỐ  ", 1)
	if online.search != nil || groups.pageOffset != 2 || groups.highlightID != "ram-0" {
		t.Fatalf("in-RAM folded search failed: offset=%d hl=%q pending=%v", groups.pageOffset, groups.highlightID, online.search)
	}

	// RAM-only fallback when archive has no matches (e.g., newly arrived messages not yet flushed).
	findText = "  TRÊN RAM  "
	groups.pageOffset = 0
	online.searchHistory("  TRÊN RAM  ", -1) // dir=-1 from offset 0 falls through to archive, then wraps RAM!
	online.wg.Wait()
	if !online.pollSearch("u10") || groups.pageOffset != 2 || groups.highlightID != "ram-0" {
		t.Fatalf("RAM fallback dir=-1 failed: offset=%d hl=%q", groups.pageOffset, groups.highlightID)
	}
}

func TestHistorySearchRecalledAndExpired(t *testing.T) {
	a, err := openArchive(t.TempDir(), "94")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	now := time.Now().UnixMilli()
	err = a.flush([]record{
		{id: "u7", msg: inbox.Message{ID: "1", At: 10, Text: "Hẹn sáng sớm"}},
		{id: "u7", msg: inbox.Message{ID: "2", At: 20, Text: "Hẹn đã thu hồi"}},
		{id: "u7", msg: inbox.Message{ID: "3", At: 30, Text: "Hẹn đã hết hạn", Expires: now - 1000}},
		{id: "u7", msg: inbox.Message{ID: "4", At: 40, Text: "Hẹn buổi tối"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Forget("u7", "2")
	a.drain()

	ctx := t.Context()
	// Forward: must find 4 then 1 (skipping expired 3 and recalled 2).
	r1 := a.find(ctx, "u7", "hen", inbox.Message{}, 1)
	if r1.err != nil || len(r1.page) == 0 || r1.page[r1.index].ID != "4" {
		t.Fatalf("expected 4, got %+v", r1)
	}
	r2 := a.find(ctx, "u7", "hen", r1.page[r1.index], 1)
	if r2.err != nil || len(r2.page) == 0 || r2.page[r2.index].ID != "1" {
		t.Fatalf("expected 1 (skipping recalled 2 & expired 3), got %+v", r2)
	}
	// Backward from 1 must find 4 (skipping recalled 2 & expired 3).
	r3 := a.find(ctx, "u7", "hen", r2.page[r2.index], -1)
	if r3.err != nil || len(r3.page) == 0 || r3.page[r3.index].ID != "4" {
		t.Fatalf("expected backward hit 4, got %+v", r3)
	}

	// Live recall in store after archive read must be caught by pollSearch.
	oldG, oldN, oldSel, oldFind, oldInChat, oldToast := groups, online, selected, findText, searchInChat, toast
	defer func() {
		groups, online, selected, findText, searchInChat, toast = oldG, oldN, oldSel, oldFind, oldInChat, oldToast
	}()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u7", "Bạn", 0)
	s.Recall("u7", "4")
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "u7", Direct: true}},
		page:  []inbox.Message{{ID: "99", At: 99, Text: "Không khớp"}},
	}
	selected, findText, searchInChat = 0, "hẹn", true
	online = &network{archive: a, ctx: ctx, wg: &sync.WaitGroup{}, current: "u7", hidden: knownHiddenState()}
	online.searchHistory("hẹn", 1)
	online.wg.Wait()
	if !online.pollSearch("u7") {
		t.Fatal("expected pollSearch to consume result")
	}
	if toast != "Tin nhắn đã thu hồi" || groups.detached || groups.page[0].ID != "99" {
		t.Fatalf("live recalled hit was not blocked: toast=%q detached=%v page0=%q", toast, groups.detached, groups.page[0].ID)
	}
}

func TestHistorySearchHiddenChatAccess(t *testing.T) {
	a, err := openArchive(t.TempDir(), "95")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if err := a.flush([]record{
		{id: "u8", msg: inbox.Message{ID: "10", At: 10, Text: "Mật khẩu bí mật"}},
	}); err != nil {
		t.Fatal(err)
	}

	oldG, oldN, oldSel, oldFind, oldInChat, oldToast := groups, online, selected, findText, searchInChat, toast
	defer func() {
		groups, online, selected, findText, searchInChat, toast = oldG, oldN, oldSel, oldFind, oldInChat, oldToast
	}()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u8", "Ẩn", 0)
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "u8", Direct: true}},
		page:  []inbox.Message{{ID: "20", At: 20, Text: "Tin ngoài lề"}},
	}
	selected, findText, searchInChat = 0, "bí mật", true

	// 1. Unknown hidden state (ready=false): fail-closed!
	online = &network{archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "u8"}
	online.searchHistory("bí mật", 1)
	if online.search != nil || groups.detached {
		t.Fatal("search ran while hidden state not ready")
	}

	// 2. Hidden thread locked: blocked!
	online.hidden = knownHiddenState()
	online.hidden.snapshot.Threads["u8"] = true
	online.searchHistory("bí mật", 1)
	if online.search != nil || groups.detached {
		t.Fatal("search ran on locked hidden chat")
	}

	// 3. Hidden thread unlocked: succeeds!
	online.hidden.unlockedUntil = time.Now().Add(time.Minute)
	online.searchHistory("bí mật", 1)
	if online.search == nil {
		t.Fatal("expected async search on unlocked hidden chat")
	}
	online.wg.Wait()
	if !online.pollSearch("u8") || !groups.detached || groups.page[groups.pageOffset].ID != "10" {
		t.Fatalf("unlocked hidden chat search failed: detached=%v page=%+v", groups.detached, groups.page)
	}

	// 4. Hidden thread locks WHILE async search is in-flight: pollSearch must discard!
	groups.page = []inbox.Message{{ID: "20", At: 20, Text: "Tin ngoài lề"}}
	groups.pageOffset = 0
	groups.detached = false
	groups.highlightID = ""
	online.searchHistory("bí mật", 1)
	online.wg.Wait()
	// Lock hidden chat before pollSearch runs.
	online.hidden.unlockedUntil = time.Now().Add(-time.Second)
	if !online.pollSearch("u8") || online.search != nil {
		t.Fatal("expected pollSearch to cancel when hidden chat locked")
	}
	if groups.detached || groups.page[0].ID != "20" || groups.highlightID != "" {
		t.Fatalf("locked hidden chat leaked search result: detached=%v page=%+v hl=%q", groups.detached, groups.page, groups.highlightID)
	}
}

func TestHistorySearchTimeoutAndCancellation(t *testing.T) {
	if historySearchTimeout != 20*time.Second {
		t.Fatalf("expected default 20s timeout, got %v", historySearchTimeout)
	}

	a, err := openArchive(t.TempDir(), "96")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	var recs []record
	for i := 1; i <= 120; i++ {
		recs = append(recs, record{id: "u9", msg: inbox.Message{ID: strconv.Itoa(i), At: int64(i), Text: "Tin bình thường"}})
	}
	if err := a.flush(recs); err != nil {
		t.Fatal(err)
	}

	// Direct DeadlineExceeded on archive.find.
	expiredCtx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if r := a.find(expiredCtx, "u9", "không có", inbox.Message{}, 1); !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", r.err)
	}

	// End-to-end searchHistory timeout via historySearchTimeout + pollSearch notice.
	oldG, oldN, oldSel, oldFind, oldInChat, oldToast, oldTimeout := groups, online, selected, findText, searchInChat, toast, historySearchTimeout
	defer func() {
		groups, online, selected, findText, searchInChat, toast, historySearchTimeout = oldG, oldN, oldSel, oldFind, oldInChat, oldToast, oldTimeout
	}()
	historySearchTimeout = -time.Second
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u9", "Timeout", 0)
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "u9", Direct: true}},
		page:  []inbox.Message{{ID: "120", At: 120, Text: "Tin bình thường"}},
	}
	selected, findText, searchInChat, toast = 0, "không tồn tại", true, ""
	online = &network{archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "u9", hidden: knownHiddenState()}
	online.searchHistory("không tồn tại", 1)
	online.wg.Wait()
	if !online.pollSearch("u9") || online.search != nil {
		t.Fatal("pollSearch did not handle timeout")
	}
	if toast != "Tìm kiếm trong lịch sử đã quá thời gian" || groups.detached {
		t.Fatalf("unexpected timeout state: toast=%q detached=%v", toast, groups.detached)
	}
}

func TestAllSearchVietnamesePaginationHiddenAndJump(t *testing.T) {
	oldG, oldN, oldSel, oldPeople, oldSheet, oldLocal, oldToast := groups, online, selected, people, sheet, local, toast
	defer func() {
		dismissSheet()
		groups, online, selected, people, sheet, local, toast = oldG, oldN, oldSel, oldPeople, oldSheet, oldLocal, oldToast
	}()
	local = nil

	a, err := openArchive(t.TempDir(), "97")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	now := time.Now().UnixMilli()
	var recs []record
	// 125 matching messages across u1 and g2 (50 + 50 + 25), plus hidden thread u3, recalled, and expired.
	for i := 1; i <= 125; i++ {
		id := model.ID("u1")
		body := fmt.Sprintf("Đặt lịch họp nhóm %d", i)
		if i%2 == 0 {
			id = "200"
			body = fmt.Sprintf("Đặt lịch họp dự án %d", i) // NFD
		}
		recs = append(recs, record{id: id, msg: inbox.Message{ID: strconv.Itoa(i), At: now - int64(1000-i)*1000, Text: body}})
	}
	// Hidden thread matches query strongly — must NEVER leak!
	recs = append(recs,
		record{id: "u3", msg: inbox.Message{ID: "9001", At: now - 100, Text: "Đặt lịch bí mật tuyệt đối"}},
		record{id: "u1", msg: inbox.Message{ID: "9002", At: now - 90, Text: "Đặt lịch đã hết hạn", Expires: now - 5000}},
		record{id: "u1", msg: inbox.Message{ID: "9003", At: now - 80, Text: "Đặt lịch đã thu hồi"}},
	)
	if err := a.flush(recs); err != nil {
		t.Fatal(err)
	}
	a.Forget("u1", "9003")
	a.drain()

	// Blank / empty-threads checks on archive.globalSearch.
	if hits, err := a.globalSearch(t.Context(), []model.ID{"u1", "200"}, "   \u0301 ", 0); err != nil || len(hits) != 0 {
		t.Fatalf("blank global search matched: %d %v", len(hits), err)
	}
	if hits, err := a.globalSearch(t.Context(), nil, "dat lich", 0); err != nil || len(hits) != 0 {
		t.Fatalf("empty threads global search matched: %d %v", len(hits), err)
	}

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u1", "An Nguyễn", 0)
	s.Describe("200", "Dự Án X", 5)
	s.Describe("u3", "Bí Mật", 0)
	people = []thread{{name: "An Nguyễn"}, {name: "Dự Án X"}, {name: "Bí Mật"}}
	groups = &groupView{
		store: s,
		rows: []inbox.Row{
			{ID: "u1", Name: "An Nguyễn", Direct: true},
			{ID: "200", Name: "Dự Án X", Members: 5},
			{ID: "u3", Name: "Bí Mật", Direct: true},
		},
		order: []int{0, 1, 2},
	}
	selected = 0

	wg := &sync.WaitGroup{}
	c, _ := newBoardTestClient(t, a.owner, func(method, path string, _ map[string]any) (int, string) {
		t.Errorf("local search made an unexpected request: %s %s", method, path)
		return 404, ""
	})
	online = &network{archive: a, c: c, ctx: t.Context(), wg: wg, current: "u1"}

	// 1. Fail-closed when hidden.ready == false: zero hits leaked, clear status.
	allResults("DAT LICH", 0)
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("expected sheet poll")
	}
	if len(sheet.rows) != 0 || sheet.status != "Chưa tải được trạng thái hội thoại ẩn" {
		t.Fatalf("expected fail-closed empty rows, got rows=%d status=%q", len(sheet.rows), sheet.status)
	}
	dismissSheet()

	// 2. Hidden ready with u3 hidden & locked: paginate 50 + 50 + 25 = 125 hits, ZERO u3/recalled/expired hits!
	online.hidden = knownHiddenState()
	online.hidden.snapshot.Threads["u3"] = true

	allResults("  dat lich  ", 0)
	totalRows := 0
	var lastJumpRow sheetRow
	for page := range 3 {
		wg.Wait()
		if sheet == nil || !sheet.poll() {
			t.Fatalf("page %d did not complete", page)
		}
		for _, r := range sheet.rows {
			if strings.Contains(r.title, "Bí Mật") || strings.Contains(r.detail, "bí mật") || strings.Contains(r.detail, "hết hạn") || strings.Contains(r.detail, "thu hồi") {
				t.Fatalf("leaked hidden/expired/recalled hit: %+v", r)
			}
		}
		if page < 2 {
			if len(sheet.rows) != globalPage+1 || sheet.rows[globalPage].title != "Xem thêm kết quả" {
				t.Fatalf("page %d bad size %d last=%q", page, len(sheet.rows), sheet.rows[len(sheet.rows)-1].title)
			}
			totalRows += globalPage
			// Trigger load-more pagination.
			sheet.rows[globalPage].pick()
		} else {
			if len(sheet.rows) != 25 {
				t.Fatalf("final page expected 25 hits, got %d", len(sheet.rows))
			}
			totalRows += len(sheet.rows)
			lastJumpRow = sheet.rows[len(sheet.rows)-1]
		}
	}
	if totalRows != 125 {
		t.Fatalf("expected 125 paginated hits, got %d", totalRows)
	}

	// 3. Jump to context from search result (switches conversation & highlights target).
	lastJumpRow.pick()
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("jumpMessage did not complete")
	}
	if sheet != nil || !groups.detached || groups.highlightID != "1" || groups.rows[selected].ID != "u1" {
		t.Fatalf("jump failed: sheet=%v detached=%v hl=%q sel=%v", sheet, groups.detached, groups.highlightID, groups.rows[selected].ID)
	}

	// 4. Jump to another conversation ("200").
	jumpMessage(1, "200", "2", "")
	wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("jump to group 200 did not complete")
	}
	if sheet != nil || selected != 1 || groups.rows[selected].ID != "200" || groups.page[groups.pageOffset].ID != "2" || groups.highlightID != "2" {
		t.Fatalf("jump to 200 failed: sel=%d off=%d hl=%q", selected, groups.pageOffset, groups.highlightID)
	}

	// 5. Jump to locked hidden chat u3 MUST be blocked immediately without mutating state.
	prevPage := groups.page
	prevSel := selected
	toast = ""
	jumpMessage(2, "u3", "9001", "fallback secret")
	if selected != prevSel || len(groups.page) != len(prevPage) || groups.highlightID == "9001" || modalTitle != "" || toast == "" {
		t.Fatalf("locked hidden jump was not blocked: sel=%d hl=%q modal=%q toast=%q", selected, groups.highlightID, modalTitle, toast)
	}

	// 6. Jump to hidden chat u3 unlocked, then locked mid-flight: MUST discard without leaking!
	online.hidden.unlockedUntil = time.Now().Add(time.Minute)
	jumpMessage(2, "u3", "9001", "")
	wg.Wait()
	online.hidden.unlockedUntil = time.Now().Add(-time.Second)
	if sheet != nil {
		sheet.poll()
	}
	if selected == 2 || groups.highlightID == "9001" {
		t.Fatalf("mid-flight locked hidden jump leaked: sel=%d hl=%q", selected, groups.highlightID)
	}

	// 7. Expired message cannot be opened via a.around.
	if _, err := a.around(t.Context(), "u1", "9002"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expired message leaked in around: %v", err)
	}

	// 8. sampleDB.globalSearch must return nil on blank/whitespace queries.
	db, err := openSample(t.TempDir() + "/sample.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if hits, err := db.globalSearch("   ", 0); err != nil || len(hits) != 0 {
		t.Fatalf("sampleDB blank query matched %d err=%v", len(hits), err)
	}
	if hits, err := db.globalSearch("  TIEN DO  ", 0); err != nil || len(hits) != globalPage {
		t.Fatalf("sampleDB Vietnamese query expected %d hits, got %d err=%v", globalPage, len(hits), err)
	}
}

func TestAllSearchRecentSearchSync(t *testing.T) {
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{"recent_search": "https://mock.invalid"},
	}
	rawSnap, _ := json.Marshal(snap)
	sessPath := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(sessPath, rawSnap, 0600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var routes []string
	listBody := `{"error_code":0,"data":{"list_recent":[{"id":"u99","type":0}],"list_keyword":["Lịch họp","Báo cáo"],"version":4,"extra_flag":true}}`
	listErr := false
	updateErr := false
	updateBody := `{"error_code":0,"data":{"version":5}}`

	client, err := zalo.NewClient(zalo.Config{
		SessionFile: sessPath,
		HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			mu.Lock()
			defer mu.Unlock()
			if req.URL.Host != "mock.invalid" {
				return nil, errors.New("unexpected host")
			}
			routes = append(routes, req.URL.Path)
			switch req.URL.Path {
			case "/api/recentsearch/list":
				if listErr {
					return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(`{"error_code":-1,"error_message":"network fail"}`))}, nil
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(listBody))}, nil
			case "/api/recentsearch/update":
				if updateErr {
					return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(`{"error_code":-2,"error_message":"denied"}`))}, nil
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(updateBody))}, nil
			default:
				return nil, fmt.Errorf("unexpected route %s", req.URL.Path)
			}
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()

	// 1. Fetch recent searches (CORE-0498) preserves list_recent, list_keyword, version, and unknown Extra fields.
	got, err := fetchRecentSearch(t.Context(), client, a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 4 || len(got.ListRecent) != 1 || len(got.ListKeyword) != 2 || got.ListKeyword[0] != "Lịch họp" || string(got.Extra["extra_flag"]) != "true" {
		t.Fatalf("unexpected decoded recent search: %+v", got)
	}

	// 2. Load error MUST NOT overwrite cached archive snapshot!
	mu.Lock()
	listErr = true
	mu.Unlock()
	if _, err := fetchRecentSearch(t.Context(), client, a); err == nil {
		t.Fatal("expected load error")
	}
	var cached searchRecentSnapshot
	if err := a.readSetting(recentSearchKey, &cached); err != nil || len(cached.ListKeyword) != 2 || cached.Version != 4 {
		t.Fatalf("load error corrupted cached recent search: %+v %v", cached, err)
	}
	// Sync update when list fails MUST NOT issue /api/recentsearch/update with empty defaults!
	if _, err := syncRecentSearchKeyword(t.Context(), client, a, "Hẹn mới"); err == nil {
		t.Fatal("expected sync failure when list failed")
	}
	mu.Lock()
	for _, r := range routes {
		if r == "/api/recentsearch/update" {
			mu.Unlock()
			t.Fatal("called UpdateRecentSearch after ListRecentSearch failed")
		}
	}
	listErr = false
	updateErr = true
	mu.Unlock()

	// 3. Update error (no server ACK) MUST NOT update cached keywords!
	if _, err := syncRecentSearchKeyword(t.Context(), client, a, "Hẹn mới"); err == nil {
		t.Fatal("expected update error")
	}
	cached = searchRecentSnapshot{}
	if err := a.readSetting(recentSearchKey, &cached); err != nil || len(cached.ListKeyword) != 2 {
		t.Fatalf("unconfirmed update mutated local cache: %+v %v", cached, err)
	}

	// 4. Successful keyword sync (CORE-0502): dedups accent-insensitively, preserves list_recent & Extra, persists after ACK!
	mu.Lock()
	updateErr = false
	mu.Unlock()
	updated, err := syncRecentSearchKeyword(t.Context(), client, a, "lich hop")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Version != 5 || len(updated.ListRecent) != 1 || len(updated.ListKeyword) != 2 || updated.ListKeyword[0] != "lich hop" || updated.ListKeyword[1] != "Báo cáo" || string(updated.Extra["extra_flag"]) != "true" {
		t.Fatalf("unexpected updated snapshot: %+v", updated)
	}
	payload := buildRecentSearchPayload(updated)
	if payload["version"] != int64(5) || payload["extra_flag"] == nil {
		t.Fatalf("payload dropped version or unknown fields: %+v", payload)
	}

	// 5. Clear keywords preserves list_recent & Extra!
	mu.Lock()
	updateBody = `{"error_code":0,"data":{"version":6}}`
	mu.Unlock()
	cleared, err := clearRecentSearchKeywords(t.Context(), client, a)
	if err != nil {
		t.Fatal(err)
	}
	if len(cleared.ListKeyword) != 0 || len(cleared.ListRecent) != 1 || cleared.Version != 6 {
		t.Fatalf("clear dropped list_recent or failed: %+v", cleared)
	}
}
