package desktop

import (
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

func TestInChatCalendarSessionFlagsReachDateChip(t *testing.T) {
	inChatFixture(t, 1)
	closeChatSearch()
	online = &network{c: testChatDisplayClient(t, zalo.ChatDisplayConfig{DatePickerV2: true, DatePickerDisablePresets: true}, nil), hidden: knownHiddenState()}
	startFind()
	p := &inChatPanel
	r := p.layout().date
	if !inChatSearchClick(r.cx(), r.cy()) || p.filters.active != inChatDatePicker || !p.filters.dates.v2 || p.filters.dates.presets {
		t.Fatal("date chip ignored persisted v2/preset flags")
	}
	if w, _ := p.filters.dates.size(); w != 284 {
		t.Fatalf("suppressed presets still widened calendar to %d", w)
	}
	closeChatSearch()
	online = nil
}

func TestInChatDatePresetVariantsLeapYearsAndLocalBoundaries(t *testing.T) {
	zone := time.FixedZone("ICT", 7*60*60)
	for _, tc := range []struct{ today, kind, legacy, modern string }{
		{"2025-03-31", "month", "2025-03-03", "2025-03-02"},
		{"2024-03-31", "month", "2024-03-02", "2024-03-02"},
		{"2025-05-31", "quarter", "2025-03-03", "2025-02-28"},
		{"2024-05-31", "quarter", "2024-03-02", "2024-02-29"},
		{"2025-01-01", "week", "2024-12-25", "2024-12-26"},
		{"2025-01-01", "month", "2024-12-01", "2024-12-03"},
		{"2025-01-31", "quarter", "2024-10-31", "2024-10-31"},
	} {
		d, _ := time.ParseInLocation(time.DateOnly, tc.today, zone)
		for _, v2 := range []bool{false, true} {
			want := tc.legacy
			if v2 {
				want = tc.modern
			}
			start, end := inChatDatePreset(d.Add(18*time.Hour), v2, tc.kind)
			got := time.UnixMilli(start).In(zone)
			if got.Format(time.DateOnly) != want || !got.Equal(dayStartIn(got, zone)) || end != d.AddDate(0, 0, 1).UnixMilli()-1 {
				t.Fatalf("today=%v kind=%s v2=%v got %v ... %v, want %s", d, tc.kind, v2, got, time.UnixMilli(end).In(zone), want)
			}
		}
	}
}

func TestInChatCalendarDraftDatesOpenBoundsAndReset(t *testing.T) {
	inChatFixture(t, 2)
	p := &inChatPanel
	now := time.Date(2025, 1, 1, 19, 35, 0, 0, time.Local)
	start := dayStart(now).AddDate(0, 0, -10)
	end := dayStart(now).AddDate(0, 0, -3)
	p.openDates(false, true)
	c := &p.filters.dates
	c.choose(start, now)
	c.choose(start.AddDate(0, 0, -1), now)
	c.choose(now.AddDate(0, 0, 1), now)
	if !c.bound[1].IsZero() || c.active != 1 {
		t.Fatal("accepted reversed or future grid selection")
	}
	p.applyDates(now)
	if p.filter.StartMS != start.UnixMilli() || p.filter.EndMS != 0 {
		t.Fatal("legacy From must remain open-ended")
	}
	p.openDates(false, true)
	if !c.bound[0].Equal(start) {
		t.Fatal("reopened picker lost applied date")
	}
	c.active = 1
	c.choose(end, now)
	p.clickDate(inChatPickerHit{key: "cancel"}, 0)
	if p.filter.StartMS != start.UnixMilli() || p.filter.EndMS != 0 {
		t.Fatal("cancel committed pending dates")
	}
	p.openDates(true, true)
	p.applyDates(now)
	if p.filter.EndMS != dayStart(now).AddDate(0, 0, 1).UnixMilli()-1 {
		t.Fatal("V2 From missing inclusive end of today")
	}
	p.openDates(true, true)
	p.clickDate(inChatPickerHit{key: "reset"}, 0)
	if !c.empty() || p.filter.StartMS == 0 || !c.canApply(p.filter, now) {
		t.Fatal("reset must keep existing filter until confirmation")
	}
	p.applyDates(now)
	if p.filter.StartMS != 0 || p.filter.EndMS != 0 || !inChatSearchDeadline().IsZero() {
		t.Fatal("committed reset still filters messages")
	}
	p.openDates(false, true)
	c.active = 1
	c.choose(end, now)
	p.applyDates(now)
	if p.filter.StartMS != 0 || p.filter.EndMS != end.AddDate(0, 0, 1).UnixMilli()-1 {
		t.Fatal("legacy To must allow no start")
	}
}

func TestInChatCalendarV2MaskKeyboardAndValidation(t *testing.T) {
	inChatFixture(t, 2)
	p := &inChatPanel
	findText = "giữ nguyên"
	p.openDates(true, true)
	c := &p.filters.dates
	now := time.Date(2025, 1, 1, 19, 0, 0, 0, time.Local)
	key := func(code int) {
		t.Helper()
		if !inChatSearchKey(code, false, false, false) {
			t.Fatalf("key %d escaped", code)
		}
	}
	typeDate := func(s string) {
		t.Helper()
		inChatSearchKey('a', true, false, false)
		for _, v := range s {
			if !inChatSearchText(string(v)) {
				t.Fatal("date edited conversation")
			}
		}
	}
	key(9)
	typeDate("3")
	if c.canApply(p.filter, now) || c.issue(now) != "incomplete" {
		t.Fatal("incomplete input became valid")
	}
	typeDate("29022023")
	if c.issue(now) != "Định dạng không hợp lệ" {
		t.Fatalf("non-leap date accepted: %q %q", c.edit.text, c.issue(now))
	}
	typeDate("29/02/2024")
	if c.fieldText(0) != "29/02/2024" || !c.canApply(p.filter, now) {
		t.Fatalf("leap day rejected %q", c.edit.text)
	}
	key(9)
	typeDate("28022024")
	if c.issue(now) != "Ngày bắt đầu không được sau ngày kết thúc" || c.canApply(p.filter, now) {
		t.Fatal("typed reversed range accepted")
	}
	typeDate("1/2/2026")
	if c.issue(now) != "Không thể chọn ngày trong tương lai" {
		t.Fatalf("future input %q", c.edit.text)
	}
	typeDate("31/03/2024")
	if c.issue(now) != "" || !c.canApply(p.filter, now) {
		t.Fatalf("valid range: %q %q", c.edit.text, c.issue(now))
	}
	key(8)
	if c.canApply(p.filter, now) || c.edit.text != "31/03/202" {
		t.Fatal("backspace failed to invalidate date")
	}
	inChatSearchText("4")
	key(9)
	if c.typing || c.cursor.IsZero() {
		t.Fatal("Tab did not move to day grid")
	}
	c.cursor = time.Date(2024, 3, 31, 0, 0, 0, 0, time.Local)
	key(1073741899)
	if c.cursor.Format(time.DateOnly) != "2024-02-29" {
		t.Fatalf("PageUp overflow %v", c.cursor)
	}
	key(keyRight)
	key(keyDownArrow)
	if c.cursor.Format(time.DateOnly) != "2024-03-08" {
		t.Fatalf("grid arrows %v", c.cursor)
	}
	key(13)
	if c.bound[1].Format(time.DateOnly) != "2024-03-08" || findText != "giữ nguyên" || p.chosen != "" {
		t.Fatal("calendar key leaked into message search")
	}
	key(27)
	if !searchInChat || p.filters.active != "" || p.hasFilter() {
		t.Fatal("Esc did not discard date draft")
	}
}
