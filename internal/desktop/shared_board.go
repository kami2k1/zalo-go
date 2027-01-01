package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Exact Zalo PC topic, board tab, repeat, and event-response constants
// (compact-app-pc.pretty.js modules 1pet / 6lOE / c22n).
const (
	topicKindNote     = 0 // TEXT_TOPIC
	topicKindLink     = 1 // LINK_TOPIC
	topicKindMessage  = 2 // MSG_TOPIC
	topicKindPoll     = 3 // POLL_TOPIC
	topicKindReminder = 4 // REMINDER_TOPIC

	boardTabAll       = 0 // GROUP_BOARD_ITEM_TYPE.ALL
	boardTabNotes     = 1 // GROUP_BOARD_ITEM_TYPE.GNOTICE_TOPIC (startTime <= 0)
	boardTabPins      = 2 // GROUP_BOARD_ITEM_TYPE.GNOTICE_MESSAGE
	boardTabPolls     = 3 // GROUP_BOARD_ITEM_TYPE.POLL
	boardTabReminders = 4 // GROUP_REMINDER view (startTime > 0)

	repeatNone    = 0 // REPEAT_NONE / REPEAT_ONCE
	repeatDaily   = 1 // REPEAT_DAILY
	repeatWeekly  = 2 // REPEAT_WEEKLY
	repeatMonthly = 3 // REPEAT_MONTHLY
	repeatCustom  = 4 // REPEAT_CUSTOM (YEARLY / custom)

	eventRespNone   = 0 // EVENT_STATUS.NONE
	eventRespAccept = 1 // EVENT_STATUS.ACCEPT
	eventRespReject = 2 // EVENT_STATUS.REJECT

	boardErrNotAllow        = 166
	boardErrNotMember       = 164
	boardErrGroupNotFound   = 161
	boardErrInvalidVersion  = 183
	boardErrNotPermitted    = 257
	boardErrInvalidSize     = 258
	boardErrInvalidBoardVer = 267 // INVALID_BOARD_VERSION (group pinboard)
	boardErrPinOverMax      = 268 // PINBOARD_OVER_MAXIMUM
	boardErrFullThreadPin   = 287 // FULL_THREAD_PIN_TOPIC

	boardPinLimit      = 10 // group_topics.pin_limit (compact-app-pc.pretty.js:339344)
	pinActNone         = 0
	pinActPin          = 1 // pinAct: 1 = pin
	pinActUnpin        = 2 // pinAct: 2 = unpin / keep unpinned
	boardMaxTitleBytes = 2000
	boardDefaultColor  = -16777216
)

var boardWeekdays = []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

var boardWeekdayLabels = map[string]string{
	"MO": "T2",
	"TU": "T3",
	"WE": "T4",
	"TH": "T5",
	"FR": "T6",
	"SA": "T7",
	"SU": "CN",
}

var boardWeekdayGo = map[string]time.Weekday{
	"MO": time.Monday,
	"TU": time.Tuesday,
	"WE": time.Wednesday,
	"TH": time.Thursday,
	"FR": time.Friday,
	"SA": time.Saturday,
	"SU": time.Sunday,
}

type reminderRepeatRule struct {
	Freq     string
	Interval int
	ByDay    []string
	RawRule  string
}

type boardTopic struct {
	ID, Owner              model.ID
	Editor, PeerID         model.ID
	Kind, BoardType        int
	Title, Message, Sender string
	Start                  int64
	CreateTime, EditTime   int64
	Repeat                 int
	RepeatRule             *reminderRepeatRule
	NextOccurrences        []int64
	OnlyMe                 bool
	AcceptCount            int
	RejectCount            int
	MyResp                 int
	Deleted                bool
	Params                 object
	Raw                    object
}

type boardCursor struct {
	Page, Kind int
	ID         string
}

type boardGroupRole struct {
	Loaded  bool
	IsOwner bool
	IsAdmin bool
	Setting model.GroupSetting
}

type boardPermissions struct {
	CanView       bool
	CanCreatePost bool
	CanCreatePoll bool
	CanEdit       bool
	CanDelete     bool
	CanPin        bool
	CanManagePins bool
	CanRSVP       bool
}

type boardThreadCache struct {
	Topics   []boardTopic
	Role     boardGroupRole
	Version  int64
	Revision uint64
}

type boardOpenView struct {
	sheet   *deskSheet
	slot    int
	thread  model.ID
	kind    string // "home", "pins", "detail"
	tab     int
	topicID model.ID
	pinned  bool
	back    func()
}

var boardLive struct {
	mu      sync.Mutex
	threads map[model.ID]*boardThreadCache
	active  *boardOpenView
}

func init() {
	registerBoardHook(func(_ *network, v event.BoardUpdate) {
		handleBoardUpdate(v)
	})
}

func boardNormalizeThread(id model.ID) model.ID {
	s := id.String()
	if strings.HasPrefix(s, "u") {
		return id
	}
	return model.ID(id.StripGroupPrefix())
}

func boardObject(raw json.RawMessage) object {
	var m object
	for range 3 {
		if len(raw) == 0 {
			return nil
		}
		if raw[0] == '"' {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				return nil
			}
			raw = []byte(s)
			continue
		}
		break
	}
	_ = json.Unmarshal(raw, &m)
	return m
}

func boardNumber(m object, k string, def int64) int64 {
	if m == nil {
		return def
	}
	v := strings.TrimSpace(strings.Trim(string(m[k]), "\""))
	if n, e := strconv.ParseInt(v, 10, 64); e == nil {
		return n
	}
	return def
}

func boardBool(m object, k string) bool {
	if m == nil {
		return false
	}
	v := strings.TrimSpace(strings.Trim(string(m[k]), "\""))
	return v == "1" || strings.EqualFold(v, "true")
}

func boardCountField(m object, k string) int {
	if m == nil || len(m[k]) == 0 {
		return 0
	}
	var list []json.RawMessage
	if json.Unmarshal(m[k], &list) == nil && list != nil {
		return len(list)
	}
	n := boardNumber(m, k, 0)
	if n < 0 {
		return 0
	}
	return int(n)
}

func normalizeByDay(days []string) []string {
	seen := make(map[string]bool, len(days))
	for _, d := range days {
		for _, part := range strings.Split(d, ",") {
			code := strings.ToUpper(strings.TrimSpace(part))
			if slices.Contains(boardWeekdays, code) {
				seen[code] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for _, code := range boardWeekdays {
		if seen[code] {
			out = append(out, code)
		}
	}
	return out
}

// parseRepeatRule follows Zalo PC module c22n: parses JSON array or string RRULE
// values such as `["RRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,WE;"]`.
func parseRepeatRule(raw json.RawMessage) *reminderRepeatRule {
	rules := extractRepeatRuleStrings(raw)
	if len(rules) == 0 {
		return nil
	}
	return parseSingleRRULE(rules[0])
}

func extractRepeatRuleStrings(raw json.RawMessage) []string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == `""` || s == "[]" {
		return nil
	}
	var arr []string
	if json.Unmarshal(raw, &arr) == nil {
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if item = strings.TrimSpace(item); item != "" {
				out = append(out, item)
			}
		}
		return out
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		str = strings.TrimSpace(str)
		if str == "" {
			return nil
		}
		if strings.HasPrefix(str, "[") || strings.HasPrefix(str, `"`) {
			return extractRepeatRuleStrings(json.RawMessage(str))
		}
		if strings.HasPrefix(strings.ToUpper(str), "RRULE:") {
			return []string{str}
		}
		return nil
	}
	if strings.HasPrefix(strings.ToUpper(s), "RRULE:") {
		return []string{s}
	}
	return nil
}

func parseSingleRRULE(rule string) *reminderRepeatRule {
	rule = strings.TrimSpace(rule)
	if !strings.HasPrefix(strings.ToUpper(rule), "RRULE:") {
		return nil
	}
	body := rule[len("RRULE:"):]
	var freq string
	interval := 1
	var byDay []string
	for _, part := range strings.Split(body, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.ToUpper(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "FREQ":
			cand := strings.ToUpper(v)
			if cand == "DAILY" || cand == "WEEKLY" || cand == "MONTHLY" || cand == "YEARLY" {
				freq = cand
			}
		case "BYDAY":
			byDay = normalizeByDay([]string{v})
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				interval = n
			}
		}
	}
	if freq == "" {
		return nil
	}
	r := &reminderRepeatRule{Freq: freq, Interval: interval, RawRule: rule}
	if freq == "WEEKLY" && len(byDay) > 0 {
		r.ByDay = byDay
	}
	return r
}

func repeatRuleFromInt(n int) *reminderRepeatRule {
	switch n {
	case repeatDaily:
		return &reminderRepeatRule{Freq: "DAILY", Interval: 1}
	case repeatWeekly:
		return &reminderRepeatRule{Freq: "WEEKLY", Interval: 1}
	case repeatMonthly:
		return &reminderRepeatRule{Freq: "MONTHLY", Interval: 1}
	case repeatCustom:
		return &reminderRepeatRule{Freq: "YEARLY", Interval: 1}
	default:
		return nil
	}
}

func repeatIntFromRule(r *reminderRepeatRule) int {
	if r == nil {
		return repeatNone
	}
	switch r.Freq {
	case "DAILY":
		return repeatDaily
	case "WEEKLY":
		return repeatWeekly
	case "MONTHLY":
		return repeatMonthly
	case "YEARLY":
		return repeatCustom
	default:
		return repeatNone
	}
}

func formatRRULEString(r *reminderRepeatRule) string {
	if r == nil || r.Freq == "" {
		return ""
	}
	interval := r.Interval
	if interval <= 0 {
		interval = 1
	}
	if r.Freq == "WEEKLY" {
		days := normalizeByDay(r.ByDay)
		if len(days) > 0 {
			return fmt.Sprintf("RRULE:FREQ=WEEKLY;INTERVAL=%d;BYDAY=%s;", interval, strings.Join(days, ","))
		}
	}
	return fmt.Sprintf("RRULE:FREQ=%s;INTERVAL=%d;", r.Freq, interval)
}

func formatRepeatRuleWire(r *reminderRepeatRule) string {
	s := formatRRULEString(r)
	if s == "" {
		return ""
	}
	b, _ := json.Marshal([]string{s})
	return string(b)
}

func sameRecurrence(a, b boardTopic) bool {
	ra, rb := a.effectiveRepeatRule(), b.effectiveRepeatRule()
	return a.effectiveRepeatInt() == b.effectiveRepeatInt() && formatRepeatRuleWire(ra) == formatRepeatRuleWire(rb)
}

func (t boardTopic) effectiveRepeatRule() *reminderRepeatRule {
	if t.RepeatRule != nil {
		return t.RepeatRule
	}
	return repeatRuleFromInt(t.Repeat)
}

func (t boardTopic) effectiveRepeatInt() int {
	if t.RepeatRule != nil {
		return repeatIntFromRule(t.RepeatRule)
	}
	if t.Repeat >= repeatNone && t.Repeat <= repeatCustom {
		return t.Repeat
	}
	return repeatNone
}

func (t boardTopic) isRecurring() bool {
	return t.effectiveRepeatInt() != repeatNone || t.RepeatRule != nil
}

func repeatLabel(repeat int, rule *reminderRepeatRule) string {
	if rule == nil {
		rule = repeatRuleFromInt(repeat)
	}
	if rule == nil {
		return "Không lặp lại"
	}
	switch rule.Freq {
	case "DAILY":
		return "Hằng ngày"
	case "WEEKLY":
		days := normalizeByDay(rule.ByDay)
		if len(days) > 0 {
			names := make([]string, 0, len(days))
			for _, d := range days {
				if lbl := boardWeekdayLabels[d]; lbl != "" {
					names = append(names, lbl)
				}
			}
			return strings.Join(names, ", ") + " hằng tuần"
		}
		return "Hằng tuần"
	case "MONTHLY":
		return "Hằng tháng"
	case "YEARLY":
		return "Hằng năm"
	default:
		return "Không lặp lại"
	}
}

func repeatDetailLabel(repeat int, rule *reminderRepeatRule) string {
	if rule == nil {
		rule = repeatRuleFromInt(repeat)
	}
	if rule == nil {
		return "Nhắc 1 lần"
	}
	switch rule.Freq {
	case "DAILY":
		return "Nhắc theo ngày"
	case "WEEKLY":
		days := normalizeByDay(rule.ByDay)
		if len(days) > 0 {
			return repeatLabel(repeat, rule)
		}
		return "Nhắc theo tuần"
	case "MONTHLY":
		return "Nhắc theo tháng"
	case "YEARLY":
		return "Hằng năm"
	default:
		return "Nhắc 1 lần"
	}
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// nextReminderOccurrence computes the next occurrence of a reminder in loc
// (defaulting to time.Local), preserving exact local wall-clock time across
// DST transitions and matching Zalo PC's exact month/year skip semantics
// (compact-app-pc.pretty.js:89187-89212: months/years lacking exact day-of-month
// are skipped, e.g. Jan 31 skips Feb to Mar 31, Feb 29 skips non-leap years).
func nextReminderOccurrence(t boardTopic, now time.Time, loc *time.Location) time.Time {
	if t.Start <= 0 {
		return time.Time{}
	}
	if loc == nil {
		loc = time.Local
	}
	now = now.In(loc)
	nowMS := now.UnixMilli()
	rule := t.effectiveRepeatRule()
	if rule == nil {
		return time.UnixMilli(t.Start).In(loc)
	}
	if len(t.NextOccurrences) > 0 {
		var best int64
		for _, ts := range t.NextOccurrences {
			if ts > nowMS && (best == 0 || ts < best) {
				best = ts
			}
		}
		if best > 0 {
			return time.UnixMilli(best).In(loc)
		}
	}
	anchor := time.UnixMilli(t.Start).In(loc)
	if anchor.After(now) {
		return anchor
	}
	h, m, s := anchor.Clock()
	ns := anchor.Nanosecond()
	interval := rule.Interval
	if interval <= 0 {
		interval = 1
	}
	switch rule.Freq {
	case "DAILY":
		y, mo, d := now.Date()
		cand := time.Date(y, mo, d, h, m, s, ns, loc)
		if !cand.After(now) {
			cand = time.Date(y, mo, d+1, h, m, s, ns, loc)
		}
		if interval > 1 {
			aDay := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, time.UTC)
			for range 4000 {
				cDay := time.Date(cand.Year(), cand.Month(), cand.Day(), 0, 0, 0, 0, time.UTC)
				diff := int(cDay.Sub(aDay).Hours() / 24)
				if diff >= 0 && diff%interval == 0 {
					return cand
				}
				cand = time.Date(cand.Year(), cand.Month(), cand.Day()+1, h, m, s, ns, loc)
			}
		}
		return cand
	case "WEEKLY":
		days := normalizeByDay(rule.ByDay)
		allowed := map[time.Weekday]bool{}
		if len(days) == 0 {
			allowed[anchor.Weekday()] = true
		} else {
			for _, code := range days {
				allowed[boardWeekdayGo[code]] = true
			}
		}
		y, mo, d := now.Date()
		for step := range 14 * interval {
			cand := time.Date(y, mo, d+step, h, m, s, ns, loc)
			if !allowed[cand.Weekday()] || !cand.After(now) {
				continue
			}
			if interval > 1 {
				aMon := weekStartUTC(anchor)
				cMon := weekStartUTC(cand)
				weeks := int(cMon.Sub(aMon).Hours() / (24 * 7))
				if weeks < 0 || weeks%interval != 0 {
					continue
				}
			}
			return cand
		}
		return anchor
	case "MONTHLY":
		anchorDay := anchor.Day()
		monthsSince := (now.Year()-anchor.Year())*12 + int(now.Month()-anchor.Month())
		if monthsSince < 0 {
			monthsSince = 0
		}
		if rem := monthsSince % interval; rem != 0 {
			monthsSince += interval - rem
		}
		for step := 0; step < 60; step++ {
			totalMonths := int(anchor.Month()) - 1 + monthsSince + step*interval
			year := anchor.Year() + totalMonths/12
			month := time.Month(totalMonths%12 + 1)
			if anchorDay > daysInMonth(year, month) {
				continue
			}
			cand := time.Date(year, month, anchorDay, h, m, s, ns, loc)
			if cand.After(now) {
				return cand
			}
		}
		return anchor
	case "YEARLY":
		anchorMonth, anchorDay := anchor.Month(), anchor.Day()
		yearsSince := now.Year() - anchor.Year()
		if yearsSince < 0 {
			yearsSince = 0
		}
		if rem := yearsSince % interval; rem != 0 {
			yearsSince += interval - rem
		}
		for step := 0; step < 40; step++ {
			year := anchor.Year() + yearsSince + step*interval
			if anchorDay > daysInMonth(year, anchorMonth) {
				continue
			}
			cand := time.Date(year, anchorMonth, anchorDay, h, m, s, ns, loc)
			if cand.After(now) {
				return cand
			}
		}
		return anchor
	default:
		return anchor
	}
}

func weekStartUTC(t time.Time) time.Time {
	offset := (int(t.Weekday()) + 6) % 7
	return time.Date(t.Year(), t.Month(), t.Day()-offset, 0, 0, 0, 0, time.UTC)
}

// reminderQuickTime matches Zalo PC quick-time presets (compact-app-pc.pretty.js:89264-89276):
// "in15Minutes", "in30Minutes" (default), and "tomorrow9am", flooring seconds/ms to 0.
func reminderQuickTime(preset string, now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	cur := now.In(loc)
	switch preset {
	case "in15Minutes":
		t := cur.Add(15 * time.Minute)
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	case "tomorrow9am":
		y, mo, d := cur.Date()
		return time.Date(y, mo, d+1, 9, 0, 0, 0, loc)
	default: // "in30Minutes"
		t := cur.Add(30 * time.Minute)
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
	}
}

// reminderBannerLookahead returns the exact Zalo PC upcoming reminder banner
// lookahead window (compact-app-pc.pretty.js:75304-75320):
// NONE/YEARLY <= 7d, MONTHLY <= 3d, WEEKLY <= 1d, DAILY <= 30m.
func reminderBannerLookahead(repeat int, rule *reminderRepeatRule) time.Duration {
	if rule == nil {
		rule = repeatRuleFromInt(repeat)
	}
	if rule == nil {
		return 7 * 24 * time.Hour
	}
	switch rule.Freq {
	case "DAILY":
		return 30 * time.Minute
	case "WEEKLY":
		return 24 * time.Hour
	case "MONTHLY":
		return 3 * 24 * time.Hour
	default: // YEARLY / NONE
		return 7 * 24 * time.Hour
	}
}

// selectUpcomingReminderBanner implements Zalo PC's upcoming reminder selector
// (compact-app-pc.pretty.js:75269-75323): picks the earliest non-deleted reminder
// occurring at or after now within its recurrence-specific lookahead window.
func selectUpcomingReminderBanner(topics []boardTopic, now time.Time, loc *time.Location) (boardTopic, time.Time, bool) {
	if loc == nil {
		loc = time.Local
	}
	now = now.In(loc)
	nowMS := now.UnixMilli()
	var (
		bestTopic boardTopic
		bestTime  time.Time
		bestDelta time.Duration
		found     bool
	)
	for _, t := range topics {
		if t.Deleted || !t.isReminder() || t.Start <= 0 {
			continue
		}
		var occ time.Time
		if len(t.NextOccurrences) > 0 {
			for _, ts := range t.NextOccurrences {
				if ts >= nowMS {
					occ = time.UnixMilli(ts).In(loc)
					break
				}
			}
			if occ.IsZero() {
				continue
			}
		} else {
			occ = nextReminderOccurrence(t, now.Add(-time.Millisecond), loc)
		}
		if occ.IsZero() {
			continue
		}
		delta := occ.Sub(now)
		if delta < 0 || delta > 7*24*time.Hour {
			continue
		}
		if delta > reminderBannerLookahead(t.Repeat, t.effectiveRepeatRule()) {
			continue
		}
		if !found || delta < bestDelta {
			bestTopic = t
			bestTime = occ
			bestDelta = delta
			found = true
		}
	}
	return bestTopic, bestTime, found
}

func parseReminderTime(input string, loc *time.Location) (time.Time, error) {
	if loc == nil {
		loc = time.Local
	}
	input = strings.TrimSpace(input)
	for _, layout := range []string{"15:04 02/01/2006", "15:04 2/1/2006"} {
		if at, err := time.ParseInLocation(layout, input, loc); err == nil {
			if at.Year() < 1970 || at.Year() > 9999 {
				return time.Time{}, errors.New("year out of range")
			}
			return at, nil
		}
	}
	return time.Time{}, errors.New("invalid reminder time")
}

func validateBoardTitle(title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("Nhập nội dung trước khi tiếp tục")
	}
	if len(title) > boardMaxTitleBytes {
		return errors.New("Nội dung vượt quá giới hạn cho phép")
	}
	return nil
}

func validateReminderEdit(orig, edited boardTopic, now time.Time, loc *time.Location) error {
	if err := validateBoardTitle(edited.Title); err != nil {
		return err
	}
	if edited.Start <= 0 {
		return errors.New("Chọn thời gian nhắc hợp lệ")
	}
	// Preserve an already-started recurring series when editing title only (Zalo PC x()).
	if orig.ID != "" && orig.isRecurring() && edited.Start == orig.Start && sameRecurrence(orig, edited) {
		return nil
	}
	if loc == nil {
		loc = time.Local
	}
	if !time.UnixMilli(edited.Start).In(loc).After(now.In(loc)) {
		return errors.New("Nhập giờ và ngày trong tương lai")
	}
	return nil
}

func parseTopic(row object) boardTopic {
	bt := int(boardNumber(row, "boardType", 0))
	if nested := boardObject(row["data"]); nested != nil {
		row = nested
	}
	if nested := boardObject(row["topic"]); nested != nil {
		row = nested
	}
	if nested := boardObject(row["reminder"]); nested != nil {
		row = nested
	}
	p := boardObject(row["params"])
	kind := int(boardNumber(row, "type", boardNumber(row, "topicType", -1)))
	if bt == topicKindPoll || len(row["poll_id"]) != 0 {
		kind = topicKindPoll
	}
	if bt == topicKindMessage {
		kind = topicKindMessage
	}
	start := boardNumber(row, "startTime", -1)
	if len(row["reminderId"]) != 0 || (kind == topicKindNote && start > 0) || (kind < 0 && start > 0) {
		kind = topicKindReminder
	}
	if kind < 0 {
		kind = topicKindNote
	}
	rule := parseRepeatRule(row["repeatRule"])
	if rule == nil {
		rule = parseRepeatRule(row["repeatData"])
	}
	rep := int(boardNumber(row, "repeat", 0))
	if rule != nil {
		rep = repeatIntFromRule(rule)
	} else if rep > 0 {
		rule = repeatRuleFromInt(rep)
	}
	var nextOcc []int64
	if ri := boardObject(row["repeatInfo"]); ri != nil {
		var list []int64
		if json.Unmarshal(ri["list_ts"], &list) == nil && len(list) > 0 {
			nextOcc = list
		}
	}
	onlyMe := boardBool(row, "onlyMe") || boardBool(p, "onlyMe")
	var acceptCount, rejectCount, myResp int
	if rm := boardObject(row["responseMem"]); rm != nil {
		acceptCount = boardCountField(rm, "acceptMember")
		rejectCount = boardCountField(rm, "rejectMember")
		myResp = int(boardNumber(rm, "myResp", eventRespNone))
		if myResp != eventRespAccept && myResp != eventRespReject {
			myResp = eventRespNone
		}
	}
	title := field(p, "title", "text", "question", "linkCaption", "name")
	if title == "" {
		title = field(row, "title", "question", "text", "content", "name")
	}
	t := boardTopic{
		ID:              model.ID(field(row, "id", "topicId", "poll_id", "reminderId", "eventId")),
		Owner:           model.ID(field(row, "creatorId", "creatorUid", "creator", "ownerId")),
		Editor:          model.ID(field(row, "editorId", "editorUid")),
		PeerID:          model.ID(field(row, "toUid")),
		Kind:            kind,
		BoardType:       bt,
		Title:           title,
		Message:         field(p, "global_msg_id", "globalMsgId"),
		Sender:          field(p, "senderName"),
		Start:           start,
		CreateTime:      boardNumber(row, "createTime", 0),
		EditTime:        boardNumber(row, "editTime", 0),
		Repeat:          rep,
		RepeatRule:      rule,
		NextOccurrences: nextOcc,
		OnlyMe:          onlyMe,
		AcceptCount:     acceptCount,
		RejectCount:     rejectCount,
		MyResp:          myResp,
		Deleted:         boardBool(row, "deleted") || field(row, "act") == "remove_reminder11",
		Params:          p,
		Raw:             row,
	}
	if t.Title == "" {
		t.Title = t.label()
	}
	return t
}

func (t boardTopic) isReminder() bool {
	return t.Kind == topicKindReminder || t.Start > 0
}

// topicWriteType returns the Zalo PC wire type for CreateTopicV2/UpdateTopicV2.
// Both notes and reminders use TEXT_TOPIC (0) on write (module 6lOE / BScF).
func (t boardTopic) topicWriteType() int {
	if t.isReminder() || t.Kind == topicKindNote {
		return topicKindNote
	}
	return t.Kind
}

// pinTopicType returns the Zalo PC topicType for PinV2/UnpinV2/UpdatePinOrder/MultiUnpin.
// Reminders map TEXT_TOPIC (0) + startTime > 0 -> REMINDER_TOPIC (4).
func (t boardTopic) pinTopicType() int {
	if t.isReminder() {
		return topicKindReminder
	}
	if t.Kind >= topicKindNote && t.Kind <= topicKindReminder {
		return t.Kind
	}
	return topicKindNote
}

func (t boardTopic) label() string {
	switch t.Kind {
	case topicKindLink:
		return "Liên kết"
	case topicKindMessage:
		return "Tin nhắn"
	case topicKindPoll:
		return "Bình chọn"
	case topicKindReminder:
		return "Nhắc hẹn"
	}
	if t.Start > 0 {
		return "Nhắc hẹn"
	}
	if t.Kind == topicKindNote {
		return "Ghi chú"
	}
	return "Bài đăng"
}

func (t boardTopic) subtitleIn(now time.Time, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	parts := []string{t.label()}
	if t.Start > 0 {
		when := nextReminderOccurrence(t, now, loc)
		if when.IsZero() {
			when = time.UnixMilli(t.Start).In(loc)
		}
		parts = append(parts, when.Format("15:04 02/01/2006"))
		if t.isRecurring() {
			parts = append(parts, repeatLabel(t.Repeat, t.RepeatRule))
		}
		if t.AcceptCount > 0 || t.RejectCount > 0 {
			parts = append(parts, fmt.Sprintf("%d tham gia · %d từ chối", t.AcceptCount, t.RejectCount))
		}
	}
	if t.Sender != "" {
		parts = append(parts, t.Sender)
	}
	if t.OnlyMe {
		parts = append(parts, "Chỉ mình tôi")
	}
	return strings.Join(parts, " · ")
}

func (t boardTopic) subtitle() string {
	return t.subtitleIn(time.Now(), time.Local)
}

func (t boardTopic) icon() string {
	switch t.label() {
	case "Bình chọn":
		return "outline-poll"
	case "Nhắc hẹn":
		return "outline-reminder"
	case "Tin nhắn":
		return "tab-msg-act"
	case "Liên kết":
		return "icon-outline-link"
	}
	return "outline-text-file"
}

// computeBoardPermissions matches Zalo PC getBoardItemAuth + getReminderPermission + isUserHavingAllowance.
func computeBoardPermissions(isGroup, left bool, selfID model.ID, role boardGroupRole, t boardTopic) boardPermissions {
	isCreator := validID(selfID) && (t.Owner == selfID || t.Owner == "0")
	// Check the audience before read-only states. A deleted item or a group
	// that was left must not make somebody else's private reminder visible.
	if t.OnlyMe && !isCreator {
		return boardPermissions{}
	}
	if left {
		return boardPermissions{CanView: true}
	}
	if !isGroup {
		if t.Deleted {
			return boardPermissions{CanView: true}
		}
		return boardPermissions{
			CanView:       true,
			CanCreatePost: true,
			CanEdit:       t.isReminder() || t.Kind == topicKindNote,
			CanDelete:     t.isReminder() || t.Kind == topicKindNote,
			CanPin:        false,
			CanManagePins: true,
			CanRSVP:       false,
		}
	}
	admin := role.IsOwner || role.IsAdmin
	canCreatePost := admin || !role.Loaded || role.Setting.LockCreatePost == 0
	canCreatePoll := admin || !role.Loaded || role.Setting.LockCreatePoll == 0
	canManagePins := admin || !role.Loaded || role.Setting.SetTopicOnly == 0
	if t.Deleted {
		return boardPermissions{
			CanView:       true,
			CanCreatePost: canCreatePost,
			CanCreatePoll: canCreatePoll,
			CanManagePins: canManagePins,
		}
	}
	canMutateTopic := false
	if t.Kind == topicKindNote || t.Kind == topicKindReminder {
		if t.OnlyMe {
			canMutateTopic = isCreator
		} else {
			canMutateTopic = isCreator || admin
		}
	}
	// Upstream Zalo PC (compact-app-pc.pretty.js:695822, JS-BEHAVIOR-FEATURES.md §1.3):
	// editing notes/reminders in a group is also blocked for non-admins when lockSendMsg != 0.
	canEdit := canMutateTopic && (admin || !role.Loaded || role.Setting.LockSendMsg == 0)
	return boardPermissions{
		CanView:       true,
		CanCreatePost: canCreatePost,
		CanCreatePoll: canCreatePoll,
		CanEdit:       canEdit,
		CanDelete:     canMutateTopic,
		CanPin:        canManagePins && t.Kind >= topicKindNote && t.Kind <= topicKindReminder && !t.OnlyMe,
		CanManagePins: canManagePins,
		CanRSVP:       t.isReminder() && !t.OnlyMe,
	}
}

func roleFromGroupInfo(g *model.GroupInfo, selfID model.ID) boardGroupRole {
	if g == nil {
		return boardGroupRole{}
	}
	isOwner := validID(selfID) && g.CreatorID == selfID
	isAdmin := isOwner || (validID(selfID) && slices.Contains(g.AdminIDs, selfID))
	return boardGroupRole{
		Loaded:  true,
		IsOwner: isOwner,
		IsAdmin: isAdmin,
		Setting: g.Setting,
	}
}

func fetchBoardGroupRole(ctx context.Context, c *zalo.Client, groupID model.ID) boardGroupRole {
	if c == nil || c.Group == nil || strings.HasPrefix(groupID.String(), "u") || !validID(model.ID(groupID.StripGroupPrefix())) {
		return boardGroupRole{}
	}
	g, err := c.Group.GetInfo(ctx, groupID)
	if err != nil || g == nil || g.GroupID.StripGroupPrefix() != groupID.StripGroupPrefix() {
		return boardGroupRole{}
	}
	role := roleFromGroupInfo(g, c.SelfID())
	boardSetCachedRole(groupID, role)
	return role
}

func boardEnsureCacheLocked(id model.ID) *boardThreadCache {
	if boardLive.threads == nil {
		boardLive.threads = map[model.ID]*boardThreadCache{}
	}
	key := boardNormalizeThread(id)
	tc := boardLive.threads[key]
	if tc == nil {
		tc = &boardThreadCache{}
		boardLive.threads[key] = tc
	}
	return tc
}

func boardSetCachedRole(id model.ID, role boardGroupRole) {
	if id == "" || !role.Loaded {
		return
	}
	boardLive.mu.Lock()
	defer boardLive.mu.Unlock()
	tc := boardEnsureCacheLocked(id)
	tc.Role = role
}

func boardCachedRole(id model.ID) boardGroupRole {
	boardLive.mu.Lock()
	defer boardLive.mu.Unlock()
	if boardLive.threads == nil {
		return boardGroupRole{}
	}
	if tc := boardLive.threads[boardNormalizeThread(id)]; tc != nil {
		return tc.Role
	}
	return boardGroupRole{}
}

func boardUpsertCachedTopic(id model.ID, t boardTopic, removed bool) {
	if id == "" || !validID(t.ID) {
		return
	}
	boardLive.mu.Lock()
	defer boardLive.mu.Unlock()
	tc := boardEnsureCacheLocked(id)
	tc.Revision++
	idx := slices.IndexFunc(tc.Topics, func(v boardTopic) bool {
		return v.ID == t.ID && (v.pinTopicType() == t.pinTopicType() || t.Kind < 0)
	})
	if removed {
		if idx >= 0 {
			tc.Topics = slices.Delete(tc.Topics, idx, idx+1)
		}
		return
	}
	if idx >= 0 {
		tc.Topics[idx] = mergeBoardTopic(tc.Topics[idx], t)
	} else {
		tc.Topics = append([]boardTopic{t}, tc.Topics...)
	}
	if len(tc.Topics) > 200 {
		tc.Topics = tc.Topics[:200]
	}
}

func boardCachedTopics(id model.ID) []boardTopic {
	boardLive.mu.Lock()
	defer boardLive.mu.Unlock()
	if boardLive.threads == nil {
		return nil
	}
	tc := boardLive.threads[boardNormalizeThread(id)]
	if tc == nil {
		return nil
	}
	return slices.Clone(tc.Topics)
}

func boardClearCache() {
	boardLive.mu.Lock()
	defer boardLive.mu.Unlock()
	boardLive.threads = nil
	boardLive.active = nil
}

func mergeBoardTopic(base, update boardTopic) boardTopic {
	if update.ID != "" {
		base.ID = update.ID
	}
	if update.Owner != "" {
		base.Owner = update.Owner
	}
	if update.Editor != "" {
		base.Editor = update.Editor
	}
	if update.PeerID != "" {
		base.PeerID = update.PeerID
	}
	if update.Kind >= 0 {
		base.Kind = update.Kind
	}
	if update.BoardType != 0 {
		base.BoardType = update.BoardType
	}
	if update.Title != "" && update.Title != update.label() {
		base.Title = update.Title
	} else if base.Title == "" {
		base.Title = update.Title
	}
	if update.Message != "" {
		base.Message = update.Message
	}
	if update.Sender != "" {
		base.Sender = update.Sender
	}
	if update.Start > 0 {
		base.Start = update.Start
	}
	if update.CreateTime > 0 {
		base.CreateTime = update.CreateTime
	}
	if update.EditTime > 0 {
		base.EditTime = update.EditTime
	}
	if update.Raw != nil {
		base.Raw = update.Raw
		base.Repeat = update.Repeat
		base.RepeatRule = update.RepeatRule
		if len(update.NextOccurrences) > 0 {
			base.NextOccurrences = update.NextOccurrences
		}
		base.OnlyMe = update.OnlyMe
		if rm := boardObject(update.Raw["responseMem"]); rm != nil {
			base.AcceptCount = update.AcceptCount
			base.RejectCount = update.RejectCount
			base.MyResp = update.MyResp
		}
	} else {
		if update.Repeat != 0 || update.RepeatRule != nil {
			base.Repeat = update.Repeat
			base.RepeatRule = update.RepeatRule
		}
		if update.AcceptCount > 0 || update.RejectCount > 0 || update.MyResp != eventRespNone {
			base.AcceptCount = update.AcceptCount
			base.RejectCount = update.RejectCount
			base.MyResp = update.MyResp
		}
	}
	if update.Params != nil {
		base.Params = update.Params
	}
	if update.Deleted {
		base.Deleted = true
	}
	return base
}

func isBoardErrorCode(err error, code int) bool {
	var apiErr *zalo.APIError
	return errors.As(err, &apiErr) && apiErr.ErrorCode == code
}

func isBoardVersionError(err error) bool {
	return isBoardErrorCode(err, boardErrInvalidVersion) || isBoardErrorCode(err, boardErrInvalidBoardVer)
}

func boardErrorMessage(err error, fallback string) string {
	switch {
	case isBoardErrorCode(err, boardErrNotAllow), isBoardErrorCode(err, boardErrNotPermitted):
		return "Bạn không có quyền thực hiện thao tác này"
	case isBoardErrorCode(err, boardErrNotMember):
		return "Bạn không còn là thành viên của nhóm này"
	case isBoardErrorCode(err, boardErrGroupNotFound):
		return "Không tìm thấy nhóm"
	case isBoardVersionError(err):
		return "Danh sách ghim đã thay đổi, vui lòng tải lại"
	case isBoardErrorCode(err, boardErrPinOverMax), isBoardErrorCode(err, boardErrFullThreadPin):
		return fmt.Sprintf("Đã đạt tối đa %d mục ghim trong cuộc trò chuyện", boardPinLimit)
	case isBoardErrorCode(err, boardErrInvalidSize):
		return "Nội dung vượt quá giới hạn cho phép"
	default:
		return fallback
	}
}

func boardThreadName(i int) string {
	if i >= 0 && i < len(people) && people[i].name != "" {
		return people[i].name
	}
	if groups != nil && i >= 0 && i < len(groups.rows) {
		return groups.rows[i].Name
	}
	return ""
}

// boardWrite confirms and executes a board mutation, surfacing exact Zalo PC
// permission/version error messages while still failing closed on network errors.
func boardWrite(d *deskSheet, title, detail string, act func(context.Context, *zalo.Client) error, after func()) {
	boardWriteIf(d, title, detail, nil, act, after)
}

func boardWriteIf(d *deskSheet, title, detail string, valid func() bool, act func(context.Context, *zalo.Client) error, after func()) {
	owner := online
	current := func() bool {
		return sheet == d && online == owner && (owner == nil || !owner.closed.Load()) && (valid == nil || valid())
	}
	confirm(title, detail, func() {
		if !current() {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			err := act(ctx, c)
			if err != nil {
				if msg := boardErrorMessage(err, ""); msg != "" {
					return func() {
						if current() {
							d.status = msg
						}
					}, nil
				}
				return nil, err
			}
			return func() {
				if !current() {
					return
				}
				dismissSheet()
				notice("Đã cập nhật")
				if after != nil {
					after()
				}
			}, nil
		})
	})
}

// The PC message menu excludes MY_CLOUD and official accounts. Their
// conversation-level pin setting is independent of message board actions.
func canWriteMessageBoard(c *zalo.Client, r inbox.Row) bool {
	if r.Left || r.Blocked {
		return false
	}
	return !r.Direct || !r.IsOA && !isCloudOfMeThread(c, resolveDirectPeer(c, r.ID))
}

// pinBoardMessage keeps the original server and client IDs and media type.
// The core serializes the PC CLI_MSG_TYPE_* and nested friend-board params.
func pinBoardMessage(ctx context.Context, c *zalo.Client, r inbox.Row, m inbox.Message, version int64) (json.RawMessage, error) {
	if c == nil || c.Board == nil {
		return nil, errors.New("zalo: board service is unavailable")
	}
	if r.Left {
		return nil, &zalo.APIError{ErrorCode: boardErrNotMember, Message: "left group"}
	}
	if !canWriteMessageBoard(c, r) {
		return nil, &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "unsupported conversation"}
	}
	if !r.Direct {
		// Like the menu, check the cached role without another group-info
		// request on every pin. The server enforces current permissions.
		role := boardCachedRole(r.ID)
		if role.Loaded && !computeBoardPermissions(true, r.Left, c.SelfID(), role, boardTopic{Kind: topicKindMessage}).CanPin {
			return nil, &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "setTopicOnly"}
		}
	}
	if m.ID == "" || m.ID == "0" || m.ClientID == "" || m.Recalled || m.Transient || isMessageExpired(m, time.Now().UnixMilli()) {
		return nil, errors.New("zalo: invalid message to pin")
	}
	sender := model.ID(m.UID)
	if m.Self && (sender == "" || sender == "0") {
		sender = c.SelfID()
	}
	if !validID(sender) {
		return nil, errors.New("zalo: original sender is unknown")
	}
	x := m.Details()
	kind := x.Kind(m)
	msg := model.Message{MsgID: model.ID(m.ID), CliMsgID: m.ClientID, UIDFrom: sender, SenderName: m.Sender, MsgType: kind, RawContent: x.Payload}
	if kind == model.MsgTypeText {
		msg.Content = m.Text
	} else {
		card := x.Card(m)
		raw := boardObject(x.Payload)
		attachment := &model.Attachment{
			Title: field(raw, "title"), Description: card.Description,
			Thumb: card.Thumbnail, Href: card.URL, Action: card.Action, Raw: x.Payload,
		}
		if attachment.Thumb == "" {
			attachment.Thumb = field(raw, "thumbUrl", "normalUrl", "oriUrl")
		}
		if attachment.Title == "" {
			switch kind {
			case model.MsgTypeFile:
				attachment.Title = card.FileName
			case model.MsgTypeLocation:
				attachment.Title = field(raw, "desc", "description", "address")
			case model.MsgTypeContact, model.MsgTypeLink:
				attachment.Title = card.Title
			}
		}
		if params := raw["params"]; len(params) > 0 && string(params) != "null" {
			if json.Unmarshal(params, &attachment.Params) != nil {
				attachment.Params = string(params)
			}
		}
		msg.Attachment = attachment
	}
	if r.Direct {
		return c.Board.PinDirectMessage(ctx, resolveDirectPeer(c, r.ID), msg, max(0, version))
	}
	return c.Board.PinMessage(ctx, r.ID, msg)
}

// buildGroupTopicPayload constructs the exact Zalo PC wire payload for CreateTopicV2 / UpdateTopicV2.
func buildGroupTopicPayload(groupID model.ID, t boardTopic, pinAct int, imei string) (map[string]any, error) {
	params := maps.Clone(t.Params)
	if params == nil {
		params = object{}
	}
	params["title"], _ = json.Marshal(strings.TrimSpace(t.Title))
	if t.OnlyMe {
		params["onlyMe"] = json.RawMessage("1")
	} else {
		delete(params, "onlyMe")
	}
	data, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	emoji := field(t.Raw, "emoji")
	if t.isReminder() && emoji == "" {
		emoji = "⏰"
	}
	rule := t.effectiveRepeatRule()
	repeatVal := t.effectiveRepeatInt()
	payload := map[string]any{
		"grid":      groupID.StripGroupPrefix(),
		"type":      t.topicWriteType(),
		"startTime": t.Start,
		"duration":  boardNumber(t.Raw, "duration", -1),
		"repeat":    repeatVal,
		"color":     boardNumber(t.Raw, "color", boardDefaultColor),
		"emoji":     emoji,
		"params":    string(data),
		"pinAct":    pinAct,
		"imei":      imei,
	}
	if rwire := formatRepeatRuleWire(rule); rwire != "" {
		payload["repeatRule"] = rwire
	} else if t.Raw != nil && len(t.Raw["repeatRule"]) > 0 {
		payload["repeatRule"] = ""
	}
	if t.OnlyMe {
		payload["onlyMe"] = 1
	}
	if t.ID != "" {
		payload["topicId"] = t.ID
	} else {
		payload["src"] = 0
	}
	return payload, nil
}

// buildOneOneReminderPayload constructs the exact Zalo PC wire payload for CreateOneOne / UpdateOneOne.
func buildOneOneReminderPayload(peerID, selfID model.ID, t boardTopic, imei string) (map[string]any, error) {
	peer := model.ID(strings.TrimPrefix(peerID.String(), "u"))
	params := map[string]any{}
	for k, v := range t.Params {
		var val any
		if json.Unmarshal(v, &val) == nil {
			params[k] = val
		}
	}
	params["title"] = strings.TrimSpace(t.Title)
	if t.OnlyMe {
		params["onlyMe"] = 1
	} else {
		delete(params, "onlyMe")
	}
	emoji := field(t.Raw, "emoji")
	if emoji == "" {
		emoji = "⏰"
	}
	creator := t.Owner
	if !validID(creator) {
		creator = selfID
	}
	rule := t.effectiveRepeatRule()
	inner := map[string]any{
		"toUid":      peer,
		"creatorUid": creator,
		"type":       topicKindNote,
		"color":      boardNumber(t.Raw, "color", boardDefaultColor),
		"emoji":      emoji,
		"startTime":  t.Start,
		"duration":   boardNumber(t.Raw, "duration", -1),
		"params":     params,
		"needPin":    false,
		"repeat":     t.effectiveRepeatInt(),
	}
	if rwire := formatRepeatRuleWire(rule); rwire != "" {
		inner["repeatRule"] = rwire
	} else if t.Raw != nil && len(t.Raw["repeatRule"]) > 0 {
		inner["repeatRule"] = ""
	}
	if t.OnlyMe {
		inner["onlyMe"] = 1
	}
	if t.ID != "" {
		inner["reminderId"] = t.ID
	} else {
		inner["src"] = 0
	}
	objRaw, err := json.Marshal(inner)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"objectData": string(objRaw)}
	if t.ID == "" {
		payload["imei"] = imei
	}
	return payload, nil
}

func buildListRemindersPayload(groupID model.ID, cur boardCursor, count int, imei string) (map[string]any, error) {
	lastID := any(cur.ID)
	if cur.ID == "" || cur.ID == "0" {
		lastID = 0
	}
	objRaw, err := json.Marshal(map[string]any{
		"group_id":   groupID.StripGroupPrefix(),
		"board_type": boardTabNotes,
		"page":       max(1, cur.Page),
		"count":      max(1, count),
		"last_id":    lastID,
		"last_type":  cur.Kind,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"objectData": string(objRaw), "imei": imei}, nil
}

// syncReminderCardPayload propagates live reminder/note edits, deletes, and RSVP updates
// into any matching card messages currently loaded in groups.page and groups.history.
func syncReminderCardPayload(threadID model.ID, t boardTopic, removed bool) int {
	if groups == nil || !validID(t.ID) {
		return 0
	}
	if selected >= 0 && selected < len(groups.rows) && threadID != "" {
		if boardNormalizeThread(groups.rows[selected].ID) != boardNormalizeThread(threadID) {
			return 0
		}
	}
	updated := 0
	applyList := func(list []inbox.Message) {
		for idx := range list {
			m := &list[idx]
			if m.Recalled || m.Extra == "" {
				continue
			}
			x := m.Details()
			c := x.Card(*m)
			if c.TopicID != t.ID {
				continue
			}
			if syncMessageCardTopic(m, x, t, removed) {
				updated++
			}
		}
	}
	applyList(groups.page)
	applyList(groups.history)
	return updated
}

func syncMessageCardTopic(m *inbox.Message, x inbox.Extra, t boardTopic, removed bool) bool {
	payload := map[string]any{}
	if len(x.Payload) > 0 {
		raw := x.Payload
		if raw[0] == '"' {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				raw = []byte(s)
			}
		}
		_ = json.Unmarshal(raw, &payload)
	}
	if t.Title != "" && t.Title != t.label() {
		payload["title"] = t.Title
		switch p := payload["params"].(type) {
		case map[string]any:
			p["title"] = t.Title
			payload["params"] = p
		case string:
			pm := map[string]any{}
			if json.Unmarshal([]byte(p), &pm) == nil {
				pm["title"] = t.Title
				if pb, err := json.Marshal(pm); err == nil {
					payload["params"] = string(pb)
				}
			}
		}
	}
	if t.Start > 0 {
		payload["startTime"] = t.Start
	}
	if t.isReminder() {
		payload["repeat"] = t.effectiveRepeatInt()
		if rwire := formatRepeatRuleWire(t.effectiveRepeatRule()); rwire != "" {
			payload["repeatRule"] = rwire
			payload["repeatData"] = []string{formatRRULEString(t.effectiveRepeatRule())}
		} else {
			delete(payload, "repeatRule")
			delete(payload, "repeatData")
		}
		payload["responseMem"] = map[string]any{
			"acceptMember": t.AcceptCount,
			"rejectMember": t.RejectCount,
			"myResp":       t.MyResp,
		}
	}
	if removed || t.Deleted {
		payload["deleted"] = true
	}
	if t.EditTime > 0 {
		payload["editTime"] = t.EditTime
	}
	encodedPayload, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	x.Payload = encodedPayload
	if encoded := x.Encode(); encoded != "" {
		m.Extra = encoded
	}
	if removed || t.Deleted {
		if strings.HasPrefix(m.Text, "[Nhắc hẹn]") {
			m.Text = "[Nhắc hẹn đã xóa] " + t.Title
		}
	} else if t.Title != "" && strings.HasPrefix(m.Text, "[Nhắc hẹn]") {
		m.Text = "[Nhắc hẹn] " + t.Title
	}
	return true
}

// handleBoardUpdate processes a live OnBoardUpdate event on the SDL thread:
// updates the per-thread board cache, syncs matching timeline cards, refreshes
// any open board/pin/detail sheet for that conversation, and schedules pin sync.
func handleBoardUpdate(v event.BoardUpdate) bool {
	act := strings.ToLower(strings.TrimSpace(v.Action))
	threadID := v.GroupID
	changed := false
	var parsed boardTopic
	hasTopic := false
	if len(v.Raw) > 0 {
		root := boardObject(decodeObject(v.Raw))
		if root != nil {
			if inner := boardObject(root["data"]); inner != nil {
				root = inner
			}
			if act == "pin_force_sync" {
				// A zero-length list invalidates every open direct board, even
				// if the main window is showing a group or has no selection.
				var ids []model.ID
				if json.Unmarshal(root["conversationIds"], &ids) != nil || ids == nil || groups == nil {
					return false
				}
				changed = refreshDirectPopoutPins(online, ids)
				if selected < 0 || selected >= len(groups.rows) || !groups.rows[selected].Direct {
					return changed
				}
				current := groups.rows[selected].ID
				if len(ids) > 0 && !slices.Contains(ids, model.ID(strings.TrimPrefix(current.String(), "u"))) {
					return changed
				}
				threadID = current
			}
			if threadID == "" {
				if gid := field(root, "groupId", "grid", "group_id"); validID(model.ID(gid)) {
					threadID = model.ID(gid)
				} else if uid := field(root, "conversationId", "toUid", "uid"); validID(model.ID(uid)) {
					threadID = model.ID("u" + uid)
				}
			}
			parsed = parseTopic(root)
			if !validID(parsed.ID) && validID(v.TopicID) {
				parsed.ID = v.TopicID
			}
			hasTopic = validID(parsed.ID)
		}
	}
	if !hasTopic && validID(v.TopicID) {
		parsed = boardTopic{ID: v.TopicID, Kind: -1}
		hasTopic = true
	}
	removed := strings.Contains(act, "remove") || strings.Contains(act, "delete")
	if removed {
		parsed.Deleted = true
	}
	if threadID != "" && hasTopic {
		boardUpsertCachedTopic(threadID, parsed, removed)
		if syncReminderCardPayload(threadID, parsed, removed) > 0 {
			changed = true
		}
	}
	if threadID != "" {
		if act != "pin_force_sync" && refreshPopoutPins(online, threadID) {
			changed = true
		}
		boardLive.mu.Lock()
		tc := boardEnsureCacheLocked(threadID)
		tc.Revision++
		// Group setting/role might have changed alongside board events; invalidate cached role.
		if strings.Contains(act, "setting") || strings.Contains(act, "admin") {
			tc.Role = boardGroupRole{}
		}
		active := boardLive.active
		boardLive.mu.Unlock()
		if active != nil && active.sheet == sheet && boardNormalizeThread(active.thread) == boardNormalizeThread(threadID) &&
			groups != nil && active.slot >= 0 && active.slot < len(groups.rows) && groups.rows[active.slot].ID == active.thread {
			switch active.kind {
			case "home":
				boardHomeTab(active.slot, active.tab)
				changed = true
			case "pins":
				managePins(active.slot)
				changed = true
			case "detail":
				if hasTopic && parsed.ID == active.topicID {
					if removed {
						sheet.status = "Mục này đã bị xóa khỏi bảng tin"
					} else {
						topicDetails(active.slot, parsed, active.pinned, active.back)
					}
					changed = true
				}
			}
		}
		if online != nil && groups != nil && selected >= 0 && selected < len(groups.rows) &&
			boardNormalizeThread(groups.rows[selected].ID) == boardNormalizeThread(threadID) {
			online.schedule(groups.rows[selected].ID)
			changed = true
		}
	}
	return changed
}

// The main timeline and detached timelines use the same full pin snapshot.
// A generic board cache can also contain topics that were never pinned.
func loadTimelinePins(ctx context.Context, c *zalo.Client, id model.ID, cloudSupported, useOAHistory bool) ([]inbox.Message, int64, bool) {
	if c == nil || c.Board == nil || ctx.Err() != nil || (useOAHistory && !isCloudOfMeThread(c, id)) {
		return nil, 0, false
	}
	var data json.RawMessage
	var err error
	if strings.HasPrefix(id.String(), "u") {
		// My Documents uses the OA flag only for cloud history.
		data, err = c.Board.ListFriendBoard(ctx, resolveDirectPeer(c, id), 0)
	} else if cloudSupported {
		data, err = c.Board.ListPins(ctx, id, 0)
	} else {
		return nil, 0, false
	}
	if err != nil {
		return nil, 0, false
	}
	return decodePins(data)
}

// The group and one-on-one APIs put the version beside different list fields.
// A missing array is not a server instruction to clear the current pins.
func pinSnapshot(raw json.RawMessage) ([]boardTopic, int64, bool) {
	for range 4 {
		m := boardObject(raw)
		if m == nil {
			break
		}
		for _, key := range []string{"topics", "items", "data"} {
			var rows []object
			if json.Unmarshal(m[key], &rows) != nil || rows == nil {
				continue
			}
			version := boardNumber(m, "boardVersion", boardNumber(m, "version", -1))
			out := make([]boardTopic, 0, len(rows))
			for _, row := range rows {
				out = append(out, parseTopic(row))
			}
			return out, version, true
		}
		raw = m["data"]
	}
	return nil, 0, false
}

func decodePins(raw json.RawMessage) ([]inbox.Message, int64, bool) {
	topics, v, ok := pinSnapshot(raw)
	if !ok {
		return nil, 0, false
	}
	// A valid empty response is cached too. Nil means not fetched yet.
	pins := make([]inbox.Message, 0, min(len(topics), 50))
	for _, t := range topics {
		pins = append(pins, pinnedTopicItem(t))
		if len(pins) >= 50 {
			break
		}
	}
	return pins, max(0, v), true
}

// Keep a topic's identity separate from the message it points to. In
// particular, a missing global ID is recoverable by (client ID, sender).
func pinnedTopicItem(t boardTopic) inbox.Message {
	m := inbox.Message{Text: t.Title, Sender: t.Sender, TopicID: t.ID.String(), Pinned: true}
	if t.Kind == topicKindMessage {
		if t.Message != "0" {
			m.ID = t.Message
		}
		m.ClientID = field(t.Params, "client_msg_id", "cliMsgId")
		m.UID = field(t.Params, "senderUid")
		m.Extra = encodePinDisplay(t)
		return m
	}
	var kind model.MsgType
	switch t.pinTopicType() {
	case topicKindPoll:
		kind = inbox.MsgTypePoll
	case topicKindReminder:
		kind = inbox.MsgTypeReminder
	case topicKindLink:
		kind = model.MsgTypeLink
	default:
		kind = inbox.MsgTypeNotePin
	}
	payload, _ := json.Marshal(t.Raw)
	m.Extra = inbox.Extra{Version: 1, Type: kind, Payload: payload}.Encode()
	return m
}

func pinnedTopicType(m inbox.Message) int {
	switch m.Details().Type {
	case inbox.MsgTypePoll:
		return topicKindPoll
	case inbox.MsgTypeReminder, inbox.MsgTypeReminderDone:
		return topicKindReminder
	case inbox.MsgTypeNotePin:
		return topicKindNote
	case model.MsgTypeLink:
		return topicKindLink
	default:
		return topicKindMessage
	}
}

func setActiveBoardView(v *boardOpenView) {
	boardLive.mu.Lock()
	boardLive.active = v
	boardLive.mu.Unlock()
}

func boardTabTitle(tab int, direct bool) string {
	if direct {
		switch tab {
		case boardTabReminders:
			return "Danh sách nhắc hẹn"
		case boardTabPins:
			return "Tin ghim"
		default:
			return "Bảng tin"
		}
	}
	switch tab {
	case boardTabNotes:
		return "Ghi chú"
	case boardTabReminders:
		return "Danh sách nhắc hẹn"
	case boardTabPolls:
		return "Bình chọn"
	case boardTabPins:
		return "Tin ghim"
	default:
		return "Bảng tin nhóm"
	}
}

func boardHome(i int) {
	boardHomeTab(i, boardTabAll)
}

func boardGroupTabs(d *deskSheet, i, activeTab int) {
	tabs := []struct {
		tab   int
		label string
	}{
		{boardTabAll, "Tất cả"},
		{boardTabPins, "Tin ghim"},
		{boardTabNotes, "Ghi chú"},
		{boardTabReminders, "Nhắc hẹn"},
		{boardTabPolls, "Bình chọn"},
	}
	labels := make([]string, len(tabs))
	activeIdx := 0
	for idx, item := range tabs {
		labels[idx] = item.label
		if item.tab == activeTab {
			activeIdx = idx
		}
	}
	d.setTabs(labels, activeIdx, func(idx int) {
		if idx < 0 || idx >= len(tabs) {
			return
		}
		target := tabs[idx].tab
		if target == boardTabPins {
			managePins(i)
			return
		}
		boardHomeTab(i, target)
	})
}

func boardDirectTabs(d *deskSheet, i, activeTab int) {
	tabs := []struct {
		tab   int
		label string
	}{
		{boardTabReminders, "Nhắc hẹn"},
		{boardTabPins, "Tin ghim"},
	}
	labels := []string{tabs[0].label, tabs[1].label}
	activeIdx := 0
	if activeTab == boardTabPins {
		activeIdx = 1
	}
	d.setTabs(labels, activeIdx, func(idx int) {
		if idx == 1 {
			managePins(i)
			return
		}
		boardHomeTab(i, boardTabReminders)
	})
}

func boardHomeTab(i, tab int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r := groups.rows[i]
	if r.Direct && tab == boardTabAll {
		tab = boardTabReminders
	}
	title := boardTabTitle(tab, r.Direct)
	d := newSheet(title+" · "+boardThreadName(i), func() { composeMore(i) })
	setActiveBoardView(&boardOpenView{sheet: d, slot: i, thread: r.ID, kind: "home", tab: tab})
	if local != nil {
		d.add("outline-pin", "Tin nhắn đã ghim", "", func() { dismissSheet(); openPins() })
		d.add("outline-text-file", "Ghi chú", "Trên máy", func() { personalList("note") })
		d.add("outline-reminder", "Nhắc hẹn", "Trên máy", func() { personalList("task") })
		if !r.Direct {
			d.add("outline-poll", "Bình chọn", "", func() { pollList(i) })
		}
		return
	}
	if !r.Direct {
		// Exact Zalo PC .gb-tabs horizontal tab bar: Tất cả | Tin ghim | Ghi chú | Nhắc hẹn | Bình chọn.
		boardGroupTabs(d, i, tab)
	} else {
		boardDirectTabs(d, i, tab)
		d.add("outline-reminder", "Tạo nhắc hẹn", "Nhắc hẹn cá nhân 1-1, chọn lịch lặp", func() {
			editBoardTopic(i, boardTopic{
				Kind:  topicKindReminder,
				Start: reminderQuickTime("in30Minutes", time.Now(), time.Local).UnixMilli(),
			}, func() { boardHomeTab(i, tab) })
		})
	}
	if !r.Direct && !r.Left {
		role := boardCachedRole(r.ID)
		selfID := model.ID("")
		if online != nil && online.c != nil {
			selfID = online.c.SelfID()
		}
		perms := computeBoardPermissions(true, r.Left, selfID, role, boardTopic{Kind: topicKindNote})
		if perms.CanCreatePost {
			d.add("outline-text-file", "Tạo ghi chú", "Chia sẻ với thành viên nhóm", func() {
				editBoardTopic(i, boardTopic{Kind: topicKindNote, Start: -1}, func() { boardHomeTab(i, tab) })
			})
			d.add("outline-reminder", "Tạo nhắc hẹn", "Chọn ngày giờ, lịch lặp và phản hồi", func() {
				editBoardTopic(i, boardTopic{
					Kind:  topicKindReminder,
					Start: reminderQuickTime("in30Minutes", time.Now(), time.Local).UnixMilli(),
				}, func() { boardHomeTab(i, tab) })
			})
		} else {
			d.add("outline-text-file", "Tạo ghi chú", "Chỉ trưởng/phó nhóm được tạo ghi chú", nil)
		}
		if perms.CanCreatePoll {
			d.add("outline-poll", "Tạo bình chọn", "", func() { startCreatePollFrom(i, pollSourceBoardPlus) })
		}
	}
	d.add("icon-outline-sync", "Tải lại bảng tin", "", func() { boardHomeTab(i, tab) })
	d.hint, d.search = "Tìm trong bảng tin", true
	loadBoardPageTab(i, d, tab, boardCursor{Page: 1, ID: "0"})
}

func loadBoardPage(i int, d *deskSheet, cur boardCursor) {
	loadBoardPageTab(i, d, boardTabAll, cur)
}

func loadBoardPageTab(i int, d *deskSheet, tab int, cur boardCursor) {
	r := groups.rows[i]
	const count = 20
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		if !r.Direct && cur.Page == 1 {
			_ = fetchBoardGroupRole(ctx, c, r.ID)
		}
		var raw json.RawMessage
		var e error
		switch {
		case r.Direct:
			raw, e = c.Board.ListOneOne(ctx, model.ID(strings.TrimPrefix(r.ID.String(), "u")), cur.Page, count)
		case tab == boardTabReminders:
			payload, pe := buildListRemindersPayload(r.ID, cur, count, c.Session().IMEI)
			if pe != nil {
				return nil, pe
			}
			raw, e = c.Board.ListReminders(ctx, payload)
		default:
			reqType := boardTabAll
			switch tab {
			case boardTabNotes:
				reqType = boardTabNotes
			case boardTabPins:
				reqType = boardTabPins
			case boardTabPolls:
				reqType = boardTabPolls
			}
			raw, e = c.Board.ListPage(ctx, r.ID, reqType, cur.Page, count, cur.ID, cur.Kind)
		}
		if e != nil {
			return nil, e
		}
		items := objects(raw, "items", "topics", "reminders", "list")
		topics := make([]boardTopic, 0, len(items))
		selfID := c.SelfID()
		role := boardCachedRole(r.ID)
		for _, row := range items {
			t := parseTopic(row)
			if !validID(t.ID) {
				continue
			}
			if !computeBoardPermissions(!r.Direct, r.Left, selfID, role, t).CanView {
				continue
			}
			if tab == boardTabNotes && t.isReminder() {
				continue
			}
			if tab == boardTabReminders && !t.isReminder() {
				continue
			}
			if tab == boardTabPolls && t.Kind != topicKindPoll {
				continue
			}
			topics = append(topics, t)
			boardUpsertCachedTopic(r.ID, t, false)
		}
		return func() {
			if sheet != d {
				return
			}
			if cur.Page > 1 && len(d.rows) > 0 && d.rows[len(d.rows)-1].icon == "caret-down" {
				d.rows = d.rows[:len(d.rows)-1]
			}
			if len(topics) == 0 {
				if cur.Page == 1 {
					d.status = "Chưa có mục nào trong bảng tin"
				}
				return
			}
			last := topics[len(topics)-1]
			if cur.Page > 1 && cur.ID == last.ID.String() && cur.Kind == last.BoardType {
				return
			}
			if cur.Page == 1 && (tab == boardTabAll || tab == boardTabReminders) {
				now := time.Now()
				if upcoming, occ, ok := selectUpcomingReminderBanner(topics, now, time.Local); ok {
					u := upcoming
					d.add("outline-reminder", "Sắp diễn ra · "+u.Title, occ.Format("15:04 02/01/2006")+" · "+repeatLabel(u.Repeat, u.RepeatRule), func() {
						topicDetails(i, u, false, func() { boardHomeTab(i, tab) })
					})
				}
			}
			for _, topic := range topics {
				t := topic
				d.add(t.icon(), t.Title, t.subtitle(), func() { topicDetails(i, t, false, func() { boardHomeTab(i, tab) }) })
			}
			if len(items) >= count {
				d.add("caret-down", "Xem thêm", "", func() {
					loadBoardPageTab(i, d, tab, boardCursor{cur.Page + 1, last.BoardType, last.ID.String()})
				})
			}
		}, nil
	})
}

func boardChanged(i int, back func()) {
	if online != nil && groups != nil && i >= 0 && i == selected && i < len(groups.rows) {
		online.schedule(groups.rows[i].ID)
	}
	if back != nil {
		back()
	}
}

func topicDetails(i int, t boardTopic, pinned bool, back func()) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r := groups.rows[i]
	role := boardCachedRole(r.ID)
	d := newSheet(t.label(), back)
	setActiveBoardView(&boardOpenView{sheet: d, slot: i, thread: r.ID, kind: "detail", topicID: t.ID, pinned: pinned, back: back})
	renderTopicDetails(d, i, t, pinned, role, back)
	// Hydrate live reminder details (owner, recurrence, RSVP counts) and group role when online.
	needsHydrate := online != nil && online.c != nil && validID(t.ID) && !r.Left && (t.Raw == nil || (!r.Direct && !role.Loaded) || (t.isReminder() && !r.Direct))
	if !needsHydrate {
		return
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		loadedRole := role
		if !r.Direct {
			if fetched := fetchBoardGroupRole(ctx, c, r.ID); fetched.Loaded {
				loadedRole = fetched
			}
		}
		hydrated := t
		if t.isReminder() {
			if !r.Direct {
				if raw, err := c.Board.GetReminder(ctx, r.ID, t.ID.String()); err == nil {
					if m := boardObject(decodeObject(raw)); m != nil {
						hydrated = mergeBoardTopic(t, parseTopic(m))
					}
				}
			} else if t.Raw == nil {
				if raw, err := c.Board.ListOneOne(ctx, model.ID(strings.TrimPrefix(r.ID.String(), "u")), 1, 50); err == nil {
					for _, row := range objects(raw, "items", "topics", "reminders", "list") {
						cand := parseTopic(row)
						if cand.ID == t.ID {
							hydrated = mergeBoardTopic(t, cand)
							break
						}
					}
				}
			}
		}
		return func() {
			if sheet != d {
				return
			}
			boardUpsertCachedTopic(r.ID, hydrated, hydrated.Deleted)
			syncReminderCardPayload(r.ID, hydrated, hydrated.Deleted)
			d.rows = nil
			renderTopicDetails(d, i, hydrated, pinned, loadedRole, back)
		}, nil
	})
}

func renderTopicDetails(d *deskSheet, i int, t boardTopic, pinned bool, role boardGroupRole, back func()) {
	r := groups.rows[i]
	selfID := model.ID("")
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	perms := computeBoardPermissions(!r.Direct, r.Left, selfID, role, t)
	if !perms.CanView {
		d.status = "Bạn không có quyền xem mục này"
		return
	}
	d.add(t.icon(), t.Title, t.subtitle(), func() { confirm(t.subtitle(), t.Title, nil) })
	if t.isReminder() {
		d.add("outline-clock", repeatDetailLabel(t.Repeat, t.RepeatRule), nextReminderOccurrence(t, time.Now(), time.Local).Format("15:04 · 02/01/2006"), nil)
	}
	d.add("outline-copy", "Copy nội dung", "", func() { copyText(t.Title) })
	if t.hasMessageTarget() {
		d.add("tab-msg-act", "Xem tin nhắn gốc", "", func() { t.jumpToOriginal(i, r.ID) })
	}
	if t.Kind == topicKindPoll && !r.Direct {
		if n, e := t.ID.Int64(); e == nil && n > 0 {
			d.add("outline-poll", "Mở bình chọn", "", func() { openPoll(i, model.Poll{PollID: n}) })
		}
	}
	if !validID(t.ID) || r.Left {
		return
	}
	if t.isReminder() {
		d.add("outline-reminder", "Nhắc riêng trên máy", "", func() {
			remindItem(-1, personalItem{Kind: "task", Text: t.Title, Name: boardThreadName(i), Thread: r.ID}, back)
		})
		if !r.Direct && perms.CanRSVP {
			respSummary := "Xem phản hồi"
			if t.AcceptCount > 0 || t.RejectCount > 0 {
				respSummary = fmt.Sprintf("%d người tham gia · %d người từ chối", t.AcceptCount, t.RejectCount)
			}
			myNote := ""
			switch t.MyResp {
			case eventRespAccept:
				myNote = "Bạn xác nhận: Tham gia"
			case eventRespReject:
				myNote = "Bạn xác nhận: Từ chối"
			}
			d.add("icon-outline-member", respSummary, myNote, func() { eventResponses(i, t, back) })
			for _, answer := range []struct {
				v     int
				label string
			}{{eventRespAccept, "Tham gia"}, {eventRespReject, "Từ chối"}} {
				ans := answer
				d.addRadio(ans.label, "", t.MyResp == ans.v, func() {
					boardWrite(d, ans.label, t.Title+"\n"+boardThreadName(i), func(ctx context.Context, c *zalo.Client) error {
						_, e := c.Board.UpdateEventResponse(ctx, r.ID, t.ID.String(), ans.v)
						return e
					}, func() {
						updated := applyReminderResponse(t, ans.v)
						boardUpsertCachedTopic(r.ID, updated, false)
						syncReminderCardPayload(r.ID, updated, false)
						eventResponses(i, updated, back)
					})
				})
			}
		}
	}
	if !r.Direct && perms.CanPin {
		if !pinned {
			d.add("outline-pin", "Ghim lên đầu cuộc trò chuyện", "", func() {
				boardWrite(d, "Ghim vào nhóm", boardThreadName(i)+"\n"+t.Title, func(ctx context.Context, c *zalo.Client) error {
					if raw, e := c.Board.ListPins(ctx, r.ID, 0); e == nil {
						if pins, _, ok := pinSnapshot(raw); ok && len(pins) >= boardPinLimit && !pinSliceContains(pins, t) {
							return &zalo.APIError{ErrorCode: boardErrPinOverMax, Message: "pin limit reached"}
						}
					}
					_, e := c.Board.PinV2(ctx, map[string]any{"grid": r.ID.StripGroupPrefix(), "topicId": t.ID, "type": t.pinTopicType()})
					return e
				}, func() { boardChanged(i, back) })
			})
		} else {
			d.add("outline-pin", "Bỏ ghim", "", func() {
				boardWrite(d, "Bỏ ghim khỏi đầu cuộc trò chuyện?", boardThreadName(i)+"\n"+t.Title, func(ctx context.Context, c *zalo.Client) error {
					return unpinGroupTopicWithRetry(ctx, c, r.ID, t)
				}, func() { boardChanged(i, back) })
			})
		}
	}
	if perms.CanEdit {
		d.add("edit-name", "Chỉnh sửa", "", func() { editBoardTopic(i, t, back) })
	}
	if perms.CanDelete {
		removeTitle := "Xóa khỏi bảng tin"
		if r.Direct {
			removeTitle = "Xóa nhắc hẹn"
		}
		d.remove(removeTitle, func() {
			boardWrite(d, removeTitle+"?", boardThreadName(i)+"\n"+t.Title, func(ctx context.Context, c *zalo.Client) error {
				if r.Direct {
					peer := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
					_, e := c.Board.RemoveOneOne(ctx, map[string]any{"uid": peer, "reminderId": t.ID.String()})
					return e
				}
				_, e := c.Board.RemoveTopic(ctx, r.ID, t.ID.String(), t.pinTopicType())
				return e
			}, func() {
				t.Deleted = true
				boardUpsertCachedTopic(r.ID, t, true)
				syncReminderCardPayload(r.ID, t, true)
				boardChanged(i, back)
			})
		})
	}
}

func applyReminderResponse(t boardTopic, nextResp int) boardTopic {
	if t.MyResp == nextResp {
		return t
	}
	switch t.MyResp {
	case eventRespAccept:
		if t.AcceptCount > 0 {
			t.AcceptCount--
		}
	case eventRespReject:
		if t.RejectCount > 0 {
			t.RejectCount--
		}
	}
	switch nextResp {
	case eventRespAccept:
		t.AcceptCount++
	case eventRespReject:
		t.RejectCount++
	}
	t.MyResp = nextResp
	return t
}

func editBoardTopic(i int, t boardTopic, back func()) {
	orig := t
	label := "Tạo " + strings.ToLower(t.label())
	if t.ID != "" {
		label = "Chỉnh sửa " + strings.ToLower(t.label())
	}
	form(label, "Nhập nội dung", t.Title, "Tiếp tục", back, func(text string) {
		if err := validateBoardTitle(text); err != nil {
			sheet.status = friendlyErrorVN(err, "Nội dung không hợp lệ")
			return
		}
		t.Title = strings.TrimSpace(text)
		if !t.isReminder() {
			reviewTopic(i, orig, t, back)
			return
		}
		shown := nextReminderOccurrence(t, time.Now(), time.Local)
		if shown.IsZero() {
			shown = time.UnixMilli(t.Start).In(time.Local)
		}
		form("Thời gian nhắc", "15:04 31/12/2026", shown.Format("15:04 02/01/2006"), "Tiếp tục", func() { editBoardTopic(i, t, back) }, func(value string) {
			at, err := parseReminderTime(value, time.Local)
			if err != nil {
				sheet.status = "Nhập đúng định dạng 15:04 31/12/2026"
				return
			}
			// If user kept the displayed next occurrence on an existing recurring series, keep the original series startTime.
			if orig.ID != "" && orig.isRecurring() && at.Format("15:04 02/01/2006") == shown.Format("15:04 02/01/2006") {
				t.Start = orig.Start
			} else {
				t.Start = at.UnixMilli()
			}
			if err := validateReminderEdit(orig, t, time.Now(), time.Local); err != nil {
				sheet.status = friendlyErrorVN(err, "Thời gian nhắc hẹn không hợp lệ")
				return
			}
			editReminderRepeat(i, orig, t, back)
		})
	})
}

func editReminderRepeat(i int, orig, t boardTopic, back func()) {
	d := newSheet("Lặp lại", func() { editBoardTopic(i, t, back) })
	curWire := formatRepeatRuleWire(t.effectiveRepeatRule())
	options := []struct {
		label  string
		repeat int
		rule   *reminderRepeatRule
	}{
		{"Không lặp lại", repeatNone, nil},
		{"Hằng ngày", repeatDaily, repeatRuleFromInt(repeatDaily)},
		{"Hằng tuần", repeatWeekly, repeatRuleFromInt(repeatWeekly)},
		{"Hằng tháng", repeatMonthly, repeatRuleFromInt(repeatMonthly)},
	}
	// Preserve custom RRULE (e.g. BYDAY multi-day weekly or YEARLY) as an explicit option.
	if orig.RepeatRule != nil && (len(orig.RepeatRule.ByDay) > 0 || orig.RepeatRule.Freq == "YEARLY") {
		ruleCopy := *orig.RepeatRule
		ruleCopy.ByDay = slices.Clone(orig.RepeatRule.ByDay)
		options = append(options, struct {
			label  string
			repeat int
			rule   *reminderRepeatRule
		}{
			"Giữ lịch lặp: " + repeatLabel(orig.Repeat, &ruleCopy),
			repeatIntFromRule(&ruleCopy),
			&ruleCopy,
		})
	}
	for _, opt := range options {
		choice := opt
		d.addRadio(choice.label, "", formatRepeatRuleWire(choice.rule) == curWire, func() {
			next := t
			next.Repeat = choice.repeat
			next.RepeatRule = choice.rule
			if err := validateReminderEdit(orig, next, time.Now(), time.Local); err != nil {
				d.status = friendlyErrorVN(err, "Cấu hình lặp lại không hợp lệ")
				return
			}
			reviewTopic(i, orig, next, back)
		})
	}
}

func reviewTopic(i int, orig, t boardTopic, back func()) {
	r := groups.rows[i]
	backEdit := func() {
		if t.isReminder() {
			editReminderRepeat(i, orig, t, back)
		} else {
			editBoardTopic(i, t, back)
		}
	}
	d := newSheet(t.label(), backEdit)
	d.add(t.icon(), t.Title, t.subtitle(), backEdit)
	if t.isReminder() {
		d.add("outline-clock", "Lặp lại", repeatLabel(t.Repeat, t.RepeatRule), func() { editReminderRepeat(i, orig, t, back) })
	}
	submit := func(pin int) {
		label := "Đăng lên bảng tin"
		if r.Direct {
			label = "Tạo nhắc hẹn"
		}
		if t.ID != "" {
			label = "Lưu thay đổi"
		}
		if pin == pinActPin {
			label += " và ghim"
		}
		boardWrite(d, label, boardThreadName(i)+"\n"+t.Title+"\n"+t.subtitle(), func(ctx context.Context, c *zalo.Client) error {
			if err := validateBoardTitle(t.Title); err != nil {
				return err
			}
			if t.isReminder() {
				if err := validateReminderEdit(orig, t, time.Now(), time.Local); err != nil {
					return err
				}
			}
			if r.Direct {
				payload, err := buildOneOneReminderPayload(r.ID, c.SelfID(), t, c.Session().IMEI)
				if err != nil {
					return err
				}
				var raw json.RawMessage
				if t.ID != "" {
					raw, err = c.Board.UpdateOneOne(ctx, payload)
				} else {
					raw, err = c.Board.CreateOneOne(ctx, payload)
				}
				if err != nil {
					return err
				}
				if m := boardObject(decodeObject(raw)); m != nil {
					t = mergeBoardTopic(t, parseTopic(m))
				}
				return nil
			}
			role := fetchBoardGroupRole(ctx, c, r.ID)
			perms := computeBoardPermissions(true, r.Left, c.SelfID(), role, orig)
			if t.ID == "" && !perms.CanCreatePost {
				return &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "lockCreatePost"}
			}
			if t.ID != "" && !perms.CanEdit {
				return &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "not allowed to edit"}
			}
			if pin == pinActPin && !perms.CanPin {
				return &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "setTopicOnly"}
			}
			pinAct := pin
			if pin == pinActPin || t.ID != "" {
				raw, e := c.Board.ListPins(ctx, r.ID, 0)
				if e != nil && t.ID != "" && pin == pinActNone {
					return e
				}
				if e == nil {
					pins, _, ok := pinSnapshot(raw)
					if !ok && t.ID != "" && pin == pinActNone {
						return errors.New("missing pin snapshot")
					}
					if ok {
						alreadyPinned := pinSliceContains(pins, t)
						if pin == pinActPin && !alreadyPinned && len(pins) >= boardPinLimit {
							return &zalo.APIError{ErrorCode: boardErrPinOverMax, Message: "pin limit reached"}
						}
						if t.ID != "" && pin == pinActNone {
							if alreadyPinned {
								pinAct = pinActPin
							} else {
								pinAct = pinActUnpin
							}
						}
					}
				}
			}
			payload, err := buildGroupTopicPayload(r.ID, t, pinAct, c.Session().IMEI)
			if err != nil {
				return err
			}
			var raw json.RawMessage
			if t.ID != "" {
				raw, err = c.Board.UpdateTopicV2(ctx, payload)
			} else {
				raw, err = c.Board.CreateTopicV2(ctx, payload)
			}
			if err != nil {
				return err
			}
			if m := boardObject(decodeObject(raw)); m != nil {
				t = mergeBoardTopic(t, parseTopic(m))
			}
			return nil
		}, func() {
			t.EditTime = time.Now().UnixMilli()
			boardUpsertCachedTopic(r.ID, t, false)
			syncReminderCardPayload(r.ID, t, false)
			boardChanged(i, back)
		})
	}
	if r.Direct {
		saveLabel := "Tạo nhắc hẹn"
		if t.ID != "" {
			saveLabel = "Lưu thay đổi"
		}
		d.add("outline-reminder", saveLabel, boardThreadName(i), func() { submit(pinActNone) })
		return
	}
	d.add("outline-text-file", "Lưu vào bảng tin", "Giữ nguyên trạng thái ghim", func() { submit(pinActNone) })
	selfID := model.ID("")
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	if computeBoardPermissions(true, r.Left, selfID, boardCachedRole(r.ID), t).CanPin {
		d.add("outline-pin", "Lưu và ghim", boardThreadName(i), func() { submit(pinActPin) })
	}
}

func parseEventResponses(raw json.RawMessage) ([]messagePerson, int, int) {
	root := boardObject(decodeObject(raw))
	var list []messagePerson
	acceptCount, rejectCount := 0, 0
	for _, a := range []struct {
		key, label string
		accept     bool
	}{{"acceptMember", "Tham gia", true}, {"rejectMember", "Từ chối", false}} {
		for _, v := range objects(root[a.key], "members", "items") {
			uid := model.ID(field(v, "uid", "userId", "id"))
			if validID(uid) {
				list = append(list, messagePerson{uid, a.label})
				if a.accept {
					acceptCount++
				} else {
					rejectCount++
				}
			}
		}
	}
	return list, acceptCount, rejectCount
}

func eventResponses(i int, t boardTopic, back func()) {
	id := groups.rows[i].ID
	d := newSheet("Phản hồi nhắc hẹn", func() { topicDetails(i, t, false, back) })
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		raw, e := c.Board.ListEventResponses(ctx, id, t.ID.String())
		if e != nil {
			return nil, e
		}
		list, acceptCount, rejectCount := parseEventResponses(raw)
		return func() {
			t.AcceptCount, t.RejectCount = acceptCount, rejectCount
			boardUpsertCachedTopic(id, t, false)
			syncReminderCardPayload(id, t, false)
			if len(list) == 0 {
				d.status = "Chưa có phản hồi"
				return
			}
			showMessagePeople("Phản hồi nhắc hẹn", list, func() { topicDetails(i, t, false, back) })
		}, nil
	})
}

// jumpBoardMessage jumps to a message referenced by a pin or board item.
// When online without a local archive (RAM-only / private mode) and the target
// message is not currently in RAM, it fetches the missing page via Cloud.RangeGetV2
// (falling back to Group.GetHistory) and highlights the message.
func jumpBoardMessage(i int, id model.ID, mid, fallback string) {
	if !jumpTargetAvailable(i, id) {
		notice("Hội thoại đã thay đổi")
		return
	}
	if screenLock.open() || !chatAccess(id) {
		notice("Mở khóa hội thoại trước khi xem tin nhắn")
		return
	}
	if local != nil || online == nil || online.archive != nil || mid == "" ||
		online.c == nil || (groups.rows[i].Direct && !isCloudOfMeThread(online.c, id)) || !validID(model.ID(mid)) {
		jumpMessage(i, id, mid, fallback)
		return
	}
	if jumpLoadedMessage(i, id, mid, true) {
		return
	}
	d := sheet
	if d == nil {
		d = newSheet("Tìm tin nhắn", nil)
	}
	current := messageJumpGuard(d, i, id)
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		page, idx, recalled, err := fetchMissingMessagePage(ctx, c, id, mid)
		if err != nil {
			return nil, err
		}
		if recalled {
			return func() {
				if current() {
					d.status = "Tin nhắn đã bị xóa hoặc thu hồi"
				}
			}, nil
		}
		if idx < 0 {
			return func() {
				if !current() {
					return
				}
				if fallback != "" {
					dismissSheet()
					confirm("Tin nhắn đã ghim", fallback, nil)
				} else {
					d.status = "Không tìm thấy tin nhắn gốc"
				}
			}, nil
		}
		return func() {
			if current() {
				applyMessageJump(d, i, id, historyMatch{page: page, index: idx})
			}
		}, nil
	})
}

func fetchMissingMessagePage(ctx context.Context, c *zalo.Client, id model.ID, mid string) ([]inbox.Message, int, bool, error) {
	if c == nil || id == "" || mid == "" {
		return nil, -1, false, errors.New("missing message jump identity")
	}
	_, direct := cloudTargetID(id)
	if direct && !isCloudOfMeThread(c, id) {
		return nil, -1, false, nil
	}

	// Use the same range decoder as normal cloud paging. It validates
	// the response group and each row before constructing a timeline.
	batch, err := fetchCloudRangeV2(ctx, c, nil, id, mid, true, nil)
	if err == nil {
		if slices.Contains(batch.recalls, mid) {
			return nil, -1, true, nil
		}
		page := mergeHistory(batch.messages, nil)
		hit := resolveJumpLocation(id, mid, page, nil, true)
		if hit.rejected {
			return nil, -1, true, nil
		}
		if hit.index >= 0 || direct {
			return page, hit.index, false, nil
		}
	}
	if direct || ctx.Err() != nil {
		return nil, -1, false, err
	}

	raw, histErr := c.Group.GetHistory(ctx, id, mid, 32)
	if histErr != nil {
		if err != nil {
			return nil, -1, false, err
		}
		return nil, -1, false, histErr
	}
	var scope struct {
		GroupID model.ID
		Grid    model.ID
	}
	if data := decodeObject(raw); len(data) > 0 && data[0] == '{' {
		if json.Unmarshal(data, &scope) != nil ||
			scope.GroupID != "" && scope.GroupID.StripGroupPrefix() != id.StripGroupPrefix() ||
			scope.Grid != "" && scope.Grid.StripGroupPrefix() != id.StripGroupPrefix() {
			return nil, -1, false, errors.New("invalid message history scope")
		}
	}
	page, ok := decodeHistory(raw, c.SelfID(), id)
	if !ok {
		return nil, -1, false, errors.New("invalid history page")
	}
	page = mergeHistory(page, nil)
	hit := resolveJumpLocation(id, mid, page, nil, true)
	if hit.rejected {
		return nil, -1, true, nil
	}
	return page, hit.index, false, nil
}

type pinList struct {
	thread   model.ID
	owner    *network
	view     *groupView
	topics   []boardTopic
	version  int64
	role     boardGroupRole
	selected map[int]bool
}

func fetchPinTopics(ctx context.Context, c *zalo.Client, r inbox.Row) ([]boardTopic, int64, error) {
	var raw json.RawMessage
	var err error
	if r.Direct {
		raw, err = c.Board.ListFriendBoard(ctx, resolveDirectPeer(c, r.ID), 0)
	} else {
		raw, err = c.Board.ListPins(ctx, r.ID, 0)
	}
	if err != nil {
		return nil, 0, err
	}
	items, v, ok := pinSnapshot(raw)
	if !ok {
		return nil, 0, errors.New("no pin list")
	}
	return items, v, nil
}

func buildPinTopicRef(t boardTopic) map[string]any {
	return map[string]any{"topicId": t.ID, "topicType": t.pinTopicType()}
}

func pinSliceContains(pins []boardTopic, target boardTopic) bool {
	if !validID(target.ID) {
		return false
	}
	wantType := target.pinTopicType()
	for _, p := range pins {
		if p.ID == target.ID && p.pinTopicType() == wantType {
			return true
		}
	}
	return false
}

func reorderPinSlice(topics []boardTopic, from, to int) []boardTopic {
	if from < 0 || from >= len(topics) || to < 0 || to >= len(topics) || from == to {
		return slices.Clone(topics)
	}
	out := slices.Clone(topics)
	item := out[from]
	out = slices.Delete(out, from, from+1)
	out = slices.Insert(out, to, item)
	return out
}

func unpinGroupTopicWithRetry(ctx context.Context, c *zalo.Client, groupID model.ID, t boardTopic) error {
	raw, err := c.Board.ListPins(ctx, groupID, 0)
	if err != nil {
		return err
	}
	current, version, ok := pinSnapshot(raw)
	if !ok || version < 0 || !pinSliceContains(current, t) {
		return errors.New("missing pin or board version")
	}
	ref := buildPinTopicRef(t)
	call := func(v int64) error {
		_, e := c.Board.UnpinV2(ctx, map[string]any{
			"grid":         groupID.StripGroupPrefix(),
			"imei":         c.Session().IMEI,
			"boardVersion": v,
			"topic":        ref,
		})
		return e
	}
	err = call(version)
	if isBoardVersionError(err) {
		raw2, e2 := c.Board.ListPins(ctx, groupID, 0)
		if e2 != nil {
			return err
		}
		if fresh, v2, ok2 := pinSnapshot(raw2); ok2 && v2 >= 0 && pinSliceContains(fresh, t) {
			return call(v2)
		}
	}
	return err
}

func executePinMutation(ctx context.Context, c *zalo.Client, r inbox.Row, topics []boardTopic, version int64, from, to int, unpinSet map[int]bool) error {
	if r.Left {
		return &zalo.APIError{ErrorCode: boardErrNotMember, Message: "left group"}
	}
	if !canWriteMessageBoard(c, r) {
		return &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "unsupported conversation"}
	}
	if !r.Direct {
		role := fetchBoardGroupRole(ctx, c, r.ID)
		if role.Loaded && !computeBoardPermissions(true, r.Left, c.SelfID(), role, boardTopic{}).CanManagePins {
			return &zalo.APIError{ErrorCode: boardErrNotAllow, Message: "setTopicOnly"}
		}
	}
	run := func(curTopics []boardTopic, curVer int64) error {
		var refs []map[string]any
		reorder := from >= 0 && to >= 0
		if curVer < 0 || reorder && (from >= len(curTopics) || to >= len(curTopics)) {
			return errors.New("missing pin or board version")
		}
		if reorder {
			ordered := reorderPinSlice(curTopics, from, to)
			for _, t := range ordered {
				refs = append(refs, buildPinTopicRef(t))
			}
		} else {
			for j, t := range curTopics {
				if unpinSet[j] {
					refs = append(refs, buildPinTopicRef(t))
				}
			}
		}
		if len(refs) == 0 {
			return errors.New("no matching pins")
		}
		if r.Direct {
			payload := map[string]any{
				"conversationId": resolveDirectPeer(c, r.ID),
				"version":        curVer,
				"topics":         refs,
			}
			if reorder {
				_, e := c.Board.ReorderFriendBoard(ctx, payload)
				return e
			}
			_, e := c.Board.MultiUnpinFriendBoard(ctx, payload)
			return e
		}
		if reorder {
			_, e := c.Board.UpdatePinOrder(ctx, r.ID, refs, int(curVer))
			return e
		}
		if len(refs) == 1 {
			_, e := c.Board.UnpinV2(ctx, map[string]any{
				"grid":         r.ID.StripGroupPrefix(),
				"imei":         c.Session().IMEI,
				"boardVersion": curVer,
				"topic":        refs[0],
			})
			return e
		}
		_, e := c.Board.MultiUnpin(ctx, map[string]any{
			"grid":         r.ID.StripGroupPrefix(),
			"topics":       refs,
			"boardVersion": curVer,
		})
		return e
	}
	err := run(topics, version)
	if isBoardVersionError(err) {
		fresh, freshVer, fetchErr := fetchPinTopics(ctx, c, r)
		if fetchErr != nil {
			return err
		}
		if from >= 0 && to >= 0 {
			// Re-map moved topic ID into fresh snapshot before retrying.
			if from < len(topics) {
				movedID, movedKind := topics[from].ID, topics[from].pinTopicType()
				newFrom := slices.IndexFunc(fresh, func(t boardTopic) bool {
					return t.ID == movedID && t.pinTopicType() == movedKind
				})
				if newFrom < 0 {
					return err
				}
				from = newFrom
				to = min(to, len(fresh)-1)
			}
			return run(fresh, freshVer)
		}
		// Re-map selected topic IDs into fresh snapshot before retrying multi-unpin.
		selectedKeys := map[string]bool{}
		for j := range unpinSet {
			if j >= 0 && j < len(topics) {
				selectedKeys[topics[j].ID.String()+"/"+strconv.Itoa(topics[j].pinTopicType())] = true
			}
		}
		remapped := map[int]bool{}
		for j, t := range fresh {
			if selectedKeys[t.ID.String()+"/"+strconv.Itoa(t.pinTopicType())] {
				remapped[j] = true
			}
		}
		if len(remapped) != len(selectedKeys) {
			return err
		}
		unpinSet = remapped
		return run(fresh, freshVer)
	}
	return err
}

func managePins(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r := groups.rows[i]
	owner, view := online, groups
	d := newSheet("Quản lý ghim", func() { boardHome(i) })
	setActiveBoardView(&boardOpenView{sheet: d, slot: i, thread: r.ID, kind: "pins"})
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		items, v, err := fetchPinTopics(ctx, c, r)
		if err != nil {
			return nil, err
		}
		var role boardGroupRole
		if !r.Direct {
			role = fetchBoardGroupRole(ctx, c, r.ID)
		}
		return func() {
			if sheet != d || owner != online || view != groups || i >= len(view.rows) || view.rows[i].ID != r.ID {
				return
			}
			p := &pinList{thread: r.ID, owner: owner, view: view, topics: items, version: v, role: role, selected: map[int]bool{}}
			p.show(i, false)
		}, nil
	})
}

func (p *pinList) current(i int) bool {
	return p != nil && groups != nil && groups == p.view && p.owner == online &&
		i >= 0 && i < len(groups.rows) && groups.rows[i].ID == p.thread
}

func (p *pinList) afterChange(i int) {
	if p.current(i) && selected == i {
		boardChanged(i, func() { managePins(i) })
	}
}

func (p *pinList) writable(i int) bool {
	if !p.current(i) {
		return false
	}
	r := groups.rows[i]
	if p.version < 0 || r.Left || r.Direct && !canManagePinnedTopics(r) {
		return false
	}
	selfID := model.ID("")
	if online != nil && online.c != nil {
		selfID = online.c.SelfID()
	}
	if !r.Direct && !computeBoardPermissions(true, r.Left, selfID, p.role, boardTopic{}).CanManagePins {
		return false
	}
	for _, t := range p.topics {
		if !validID(t.ID) || t.Kind < topicKindNote || t.Kind > topicKindReminder {
			return false
		}
	}
	return true
}

func (p *pinList) show(i int, selecting bool) {
	if !p.current(i) {
		return
	}
	r := groups.rows[i]
	back := func() { p.show(i, false) }
	d := newSheet("Quản lý ghim", func() {
		if selecting {
			back()
		} else {
			boardHome(i)
		}
	})
	if !selecting {
		if r.Direct {
			boardDirectTabs(d, i, boardTabPins)
		} else {
			boardGroupTabs(d, i, boardTabPins)
		}
	}
	setActiveBoardView(&boardOpenView{sheet: d, slot: i, thread: r.ID, kind: "pins"})
	if len(p.topics) == 0 {
		d.status = "Chưa có nội dung ghim"
		return
	}
	writable := p.writable(i)
	if !writable && !r.Direct && !r.Left && p.role.Loaded && p.role.Setting.SetTopicOnly != 0 {
		d.status = "Chỉ trưởng/phó nhóm được quản lý ghim"
	}
	if selecting {
		d.add("outline-pin", fmt.Sprintf("Bỏ ghim %d mục", len(p.selected)), "Chỉ bỏ các mục đã chọn", func() {
			if len(p.selected) > 0 {
				p.unpinSelected(d, i)
			}
		})
		allSelected := len(p.selected) == len(p.topics)
		toggleLabel := "Chọn tất cả"
		if allSelected {
			toggleLabel = "Bỏ chọn tất cả"
		}
		d.addCheckbox("ic_checkbox_circle_normal", toggleLabel, "", allSelected, func() {
			p.selected = map[int]bool{}
			if !allSelected {
				for idx := range p.topics {
					p.selected[idx] = true
				}
			}
			p.show(i, true)
		})
	} else if writable {
		d.add("ic_checkbox_circle_normal", "Chọn nhiều mục để bỏ ghim", "", func() { p.selected = map[int]bool{}; p.show(i, true) })
	}
	for j, topic := range p.topics {
		idx := j
		t := topic
		if selecting {
			d.addCheckbox(t.icon(), t.Title, t.subtitle(), p.selected[idx], func() {
				if p.selected[idx] {
					delete(p.selected, idx)
				} else {
					p.selected[idx] = true
				}
				scroll := d.scroll
				p.show(i, true)
				if sheet != nil {
					sheet.scroll = scroll
					if idx+2 < len(sheet.rows) {
						sheet.at = idx + 2
					}
				}
			})
			continue
		}
		d.add(t.icon(), t.Title, t.subtitle(), func() {
			x := newSheet(t.Title, back)
			x.add(t.icon(), "Xem chi tiết", t.subtitle(), func() { topicDetails(i, t, true, back) })
			if t.hasMessageTarget() {
				x.add("tab-msg-act", "Xem tin nhắn gốc", "", func() { t.jumpToOriginal(i, r.ID) })
			}
			if !writable {
				return
			}
			if idx > 0 {
				x.add("outline-pin", "Đưa lên đầu", "", func() { p.reorder(x, i, idx, 0, "Đưa lên đầu danh sách ghim?") })
				x.add("caret-up", "Di chuyển lên", "", func() { p.reorder(x, i, idx, idx-1, "Đưa mục ghim lên trên?") })
			}
			if idx < len(p.topics)-1 {
				x.add("caret-down", "Di chuyển xuống", "", func() { p.reorder(x, i, idx, idx+1, "Đưa mục ghim xuống dưới?") })
			}
			x.remove("Bỏ ghim", func() {
				p.selected = map[int]bool{idx: true}
				p.unpinSelected(x, i)
			})
		})
	}
}

func (p *pinList) reorder(d *deskSheet, i, from, to int, label string) {
	if !p.writable(i) {
		return
	}
	r := groups.rows[i]
	boardWriteIf(d, label, boardThreadName(i), func() bool { return p.current(i) && selected == i }, func(ctx context.Context, c *zalo.Client) error {
		return executePinMutation(ctx, c, r, p.topics, p.version, from, to, nil)
	}, func() { p.afterChange(i) })
}

func (p *pinList) unpinSelected(d *deskSheet, i int) {
	if !p.writable(i) {
		return
	}
	r := groups.rows[i]
	count := len(p.selected)
	if count == 0 {
		return
	}
	label := fmt.Sprintf("Bỏ ghim %d mục?", count)
	if count == 1 {
		label = "Bỏ ghim mục này?"
	}
	chosen := maps.Clone(p.selected)
	boardWriteIf(d, label, boardThreadName(i), func() bool { return p.current(i) && selected == i }, func(ctx context.Context, c *zalo.Client) error {
		return executePinMutation(ctx, c, r, p.topics, p.version, -1, -1, chosen)
	}, func() { p.afterChange(i) })
}

// Keep change() signature compatible for callers/tests referencing move-to-top or multi-unpin.
func (p *pinList) change(d *deskSheet, i, raise int) {
	if raise >= 0 {
		p.reorder(d, i, raise, 0, "Đưa lên đầu danh sách ghim?")
		return
	}
	p.unpinSelected(d, i)
}

// fetchBoardTabPage loads board topics for one tab of the docked rpBoard /
// rpReminders sub-views, handling boardTabPins IN-PLACE (via fetchPinTopics)
// without ever jumping out to managePins or any deskSheet modal.
func fetchBoardTabPage(ctx context.Context, c *zalo.Client, r inbox.Row, tab int, cur boardCursor, count int) ([]boardTopic, boardGroupRole, int64, bool, error) {
	if c == nil || c.Board == nil {
		return nil, boardGroupRole{}, -1, false, errors.New("board service unavailable")
	}
	if count <= 0 {
		count = 20
	}
	var role boardGroupRole
	if !r.Direct && cur.Page <= 1 {
		role = fetchBoardGroupRole(ctx, c, r.ID)
	} else if !r.Direct {
		role = boardCachedRole(r.ID)
	}
	if tab == boardTabPins {
		items, ver, err := fetchPinTopics(ctx, c, r)
		return items, role, ver, false, err
	}
	var raw json.RawMessage
	var err error
	switch {
	case r.Direct:
		raw, err = c.Board.ListOneOne(ctx, model.ID(strings.TrimPrefix(r.ID.String(), "u")), max(1, cur.Page), count)
	case tab == boardTabReminders:
		payload, pe := buildListRemindersPayload(r.ID, boardCursor{Page: max(1, cur.Page), Kind: cur.Kind, ID: cur.ID}, count, c.Session().IMEI)
		if pe != nil {
			return nil, role, -1, false, pe
		}
		raw, err = c.Board.ListReminders(ctx, payload)
	default:
		reqType := boardTabAll
		switch tab {
		case boardTabNotes:
			reqType = boardTabNotes
		case boardTabPolls:
			reqType = boardTabPolls
		}
		raw, err = c.Board.ListPage(ctx, r.ID, reqType, max(1, cur.Page), count, cur.ID, cur.Kind)
	}
	if err != nil {
		return nil, role, -1, false, err
	}
	items := objects(raw, "items", "topics", "reminders", "list")
	topics := make([]boardTopic, 0, len(items))
	selfID := c.SelfID()
	for _, row := range items {
		t := parseTopic(row)
		if !validID(t.ID) {
			continue
		}
		if !computeBoardPermissions(!r.Direct, r.Left, selfID, role, t).CanView {
			continue
		}
		if tab == boardTabNotes && t.isReminder() {
			continue
		}
		if tab == boardTabReminders && !t.isReminder() {
			continue
		}
		if tab == boardTabPolls && t.Kind != topicKindPoll {
			continue
		}
		topics = append(topics, t)
		boardUpsertCachedTopic(r.ID, t, false)
	}
	return topics, role, -1, len(items) >= count, nil
}
