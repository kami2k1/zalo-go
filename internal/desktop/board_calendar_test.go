package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	_ "time/tzdata"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const boardTestSessionKey = "MDEyMzQ1Njc4OWFiY2RlZg=="

func decryptBoardWireParams(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	if err := r.ParseForm(); err != nil {
		t.Fatalf("parse form: %v", err)
	}
	enc := r.FormValue("params")
	if enc == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatalf("base64 decode params: %v", err)
	}
	key, err := base64.StdEncoding.DecodeString(boardTestSessionKey)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	if len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		t.Fatalf("invalid ciphertext length %d", len(raw))
	}
	plain := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, raw)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("invalid pkcs7 pad %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("json unmarshal params %q: %v", string(plain), err)
	}
	return out
}

type boardCapturedReq struct {
	Method string
	Path   string
	Params map[string]any
}

func newBoardTestClient(t *testing.T, selfID model.ID, responder func(method, path string, params map[string]any) (int, string)) (*zalo.Client, *[]boardCapturedReq) {
	t.Helper()
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		IMEI:       "test-imei-board",
		DecryptKey: boardTestSessionKey,
		ServiceDomains: map[string]string{
			"chat":                "https://mock.invalid",
			"group":               "https://mock.invalid",
			"group_board":         "https://mock.invalid",
			"friend_board":        "https://mock.invalid",
			"group_cloud_message": "https://mock.invalid",
			"group_poll":          "https://mock.invalid",
			"board":               "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var captured []boardCapturedReq
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient: &http.Client{
			Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "mock.invalid" {
					t.Errorf("unexpected host %s for %s", r.URL.Host, r.URL.Path)
				}
				params := decryptBoardWireParams(t, r)
				mu.Lock()
				captured = append(captured, boardCapturedReq{Method: r.Method, Path: r.URL.Path, Params: params})
				mu.Unlock()
				code, body := responder(r.Method, r.URL.Path, params)
				if code == 0 {
					code = 200
				}
				if body == "" {
					body = `{"error_code":0,"data":{}}`
				}
				return &http.Response{
					StatusCode: code,
					Header:     make(http.Header),
					Request:    r,
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, &captured
}

func boardPollSheet(t *testing.T, d *deskSheet) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for d.pending != nil {
		if d.poll() {
			continue
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for sheet %q async action", d.title)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNoteGroupPermissionsAndPayloads(t *testing.T) {
	boardClearCache()
	t.Cleanup(boardClearCache)

	const (
		selfID    = model.ID("9007199254740993") // > 2^53
		otherID   = model.ID("9007199254740995")
		ownerID   = model.ID("9007199254740999")
		bigNoteID = model.ID("9007199254741234")
	)

	ownNote := boardTopic{ID: bigNoteID, Owner: selfID, Kind: topicKindNote, Title: "Ghi chú của tôi", Start: -1}
	otherNote := boardTopic{ID: "888", Owner: otherID, Kind: topicKindNote, Title: "Ghi chú người khác", Start: -1}
	privateReminder := boardTopic{ID: "777", Owner: otherID, Kind: topicKindReminder, Title: "Nhắc riêng", Start: 1800000000000, OnlyMe: true}
	ownPrivateReminder := boardTopic{ID: "778", Owner: selfID, Kind: topicKindReminder, Title: "Nhắc riêng của tôi", Start: 1800000000000, OnlyMe: true}

	// 1. Regular member with open group settings: can create, can edit/delete own note, CANNOT edit/delete other's note.
	openMember := boardGroupRole{Loaded: true, IsOwner: false, IsAdmin: false, Setting: model.GroupSetting{}}
	pOwn := computeBoardPermissions(true, false, selfID, openMember, ownNote)
	if !pOwn.CanView || !pOwn.CanCreatePost || !pOwn.CanEdit || !pOwn.CanDelete || !pOwn.CanPin || !pOwn.CanManagePins {
		t.Fatalf("expected full own-note permissions for member in open group, got %+v", pOwn)
	}
	pOther := computeBoardPermissions(true, false, selfID, openMember, otherNote)
	if !pOther.CanView || pOther.CanEdit || pOther.CanDelete || !pOther.CanPin {
		t.Fatalf("regular member must not edit/delete other's note, got %+v", pOther)
	}

	// 2. Group with LockCreatePost=1 and SetTopicOnly=1: member blocked from create/pin/manage-pins; deputy allowed!
	lockedMember := boardGroupRole{
		Loaded:  true,
		Setting: model.GroupSetting{LockCreatePost: 1, SetTopicOnly: 1, LockCreatePoll: 1},
	}
	pLocked := computeBoardPermissions(true, false, selfID, lockedMember, ownNote)
	if pLocked.CanCreatePost || pLocked.CanCreatePoll || pLocked.CanPin || pLocked.CanManagePins {
		t.Fatalf("LockCreatePost/SetTopicOnly must block regular member, got %+v", pLocked)
	}
	if !pLocked.CanEdit || !pLocked.CanDelete {
		t.Fatalf("creator should still be able to edit/delete own note when LockSendMsg==0, got %+v", pLocked)
	}

	// 2b. Group with LockSendMsg=1: regular member CANNOT edit own note/reminder (compact-app-pc.pretty.js:695822);
	// deputy/owner still allowed!
	lockSendMember := boardGroupRole{
		Loaded:  true,
		Setting: model.GroupSetting{LockSendMsg: 1},
	}
	pLockSend := computeBoardPermissions(true, false, selfID, lockSendMember, ownNote)
	if pLockSend.CanEdit {
		t.Fatalf("LockSendMsg=1 must block regular member from editing notes/reminders, got %+v", pLockSend)
	}
	lockSendDeputy := boardGroupRole{
		Loaded:  true,
		IsAdmin: true,
		Setting: model.GroupSetting{LockSendMsg: 1},
	}
	if !computeBoardPermissions(true, false, selfID, lockSendDeputy, otherNote).CanEdit {
		t.Fatal("deputy must still be able to edit notes/reminders when LockSendMsg=1")
	}

	deputy := boardGroupRole{
		Loaded:  true,
		IsAdmin: true,
		Setting: model.GroupSetting{LockCreatePost: 1, SetTopicOnly: 1, LockCreatePoll: 1},
	}
	pDeputy := computeBoardPermissions(true, false, selfID, deputy, otherNote)
	if !pDeputy.CanCreatePost || !pDeputy.CanCreatePoll || !pDeputy.CanEdit || !pDeputy.CanDelete || !pDeputy.CanPin || !pDeputy.CanManagePins {
		t.Fatalf("group deputy must bypass LockCreatePost/SetTopicOnly and moderate notes, got %+v", pDeputy)
	}

	// 3. OnlyMe reminder: invisible to everyone except creator, even group owner!
	ownerRole := boardGroupRole{Loaded: true, IsOwner: true, IsAdmin: true}
	pOnlyMeOther := computeBoardPermissions(true, false, ownerID, ownerRole, privateReminder)
	for _, group := range []bool{true, false} {
		if perms := computeBoardPermissions(group, true, ownerID, ownerRole, privateReminder); perms.CanView {
			t.Fatal("leaving a conversation exposed somebody else's private reminder")
		}
	}
	if pOnlyMeOther.CanView || pOnlyMeOther.CanEdit || pOnlyMeOther.CanDelete || pOnlyMeOther.CanRSVP {
		t.Fatalf("onlyMe reminder must not be visible/editable by non-creator owner, got %+v", pOnlyMeOther)
	}
	pOnlyMeSelf := computeBoardPermissions(true, false, selfID, openMember, ownPrivateReminder)
	if !pOnlyMeSelf.CanView || !pOnlyMeSelf.CanEdit || !pOnlyMeSelf.CanDelete || pOnlyMeSelf.CanRSVP || pOnlyMeSelf.CanPin {
		t.Fatalf("onlyMe creator must edit/delete without RSVP or group pin, got %+v", pOnlyMeSelf)
	}

	// 4. Left group: read-only.
	pLeft := computeBoardPermissions(true, true, selfID, ownerRole, ownNote)
	if !pLeft.CanView || pLeft.CanCreatePost || pLeft.CanEdit || pLeft.CanDelete || pLeft.CanPin {
		t.Fatalf("left group must be strictly read-only, got %+v", pLeft)
	}

	// 5. Payload construction preserves extra params and >2^53 topicId.
	noteWithExtra := boardTopic{
		ID:     bigNoteID,
		Kind:   topicKindNote,
		Title:  "  Nội dung mới  ",
		Start:  -1,
		Params: object{"title": json.RawMessage(`"Cũ"`), "customKey": json.RawMessage(`"keep"`)},
		Raw:    object{"color": json.RawMessage(`-12345`), "emoji": json.RawMessage(`"📌"`), "duration": json.RawMessage(`-1`)},
	}
	payload, err := buildGroupTopicPayload("g42", noteWithExtra, 1, "imei-x")
	if err != nil {
		t.Fatal(err)
	}
	if payload["grid"] != "42" || payload["type"] != topicKindNote || payload["topicId"] != bigNoteID || payload["pinAct"] != 1 || payload["color"] != int64(-12345) {
		t.Fatalf("unexpected group note payload: %#v", payload)
	}
	var decodedParams map[string]any
	if err := json.Unmarshal([]byte(payload["params"].(string)), &decodedParams); err != nil {
		t.Fatal(err)
	}
	if decodedParams["title"] != "Nội dung mới" || decodedParams["customKey"] != "keep" {
		t.Fatalf("params did not preserve extra fields: %#v", decodedParams)
	}
}

func TestBoardOnBoardUpdateLiveSync(t *testing.T) {
	boardClearCache()
	t.Cleanup(boardClearCache)

	oldGroups, oldSelected, oldPeople, oldSheet, oldOnline := groups, selected, people, sheet, online
	t.Cleanup(func() {
		groups, selected, people, sheet, online = oldGroups, oldSelected, oldPeople, oldSheet, oldOnline
	})

	reminderExtra := inbox.Extra{
		Version: 1,
		Type:    "chat.todo",
		Payload: json.RawMessage(`{"topicId":"9007199254742001","title":"Họp cũ","startTime":1760000000000,"repeat":0,"responseMem":{"acceptMember":1,"rejectMember":0,"myResp":0}}`),
	}.Encode()
	groups = &groupView{
		rows: []inbox.Row{{ID: "42", Name: "Nhóm sản phẩm"}},
		page: []inbox.Message{
			{ID: "501", Text: "[Nhắc hẹn] Họp cũ", Extra: reminderExtra},
		},
		history: []inbox.Message{
			{ID: "501", Text: "[Nhắc hẹn] Họp cũ", Extra: reminderExtra},
		},
	}
	people = []thread{{name: "Nhóm sản phẩm"}}
	selected = 0
	online = nil

	// 1. Incoming OnBoardUpdate for edited recurring reminder syncs cache + live timeline cards.
	evUpdate := event.BoardUpdate{
		Action:  "update_topic",
		GroupID: "g42",
		TopicID: "9007199254742001",
		Raw:     json.RawMessage(`{"data":{"id":"9007199254742001","type":0,"creatorId":"777","startTime":1770000000000,"repeat":2,"repeatRule":"[\"RRULE:FREQ=WEEKLY;INTERVAL=1;\"]","params":"{\"title\":\"Họp sprint mới\"}","responseMem":{"acceptMember":4,"rejectMember":1,"myResp":1}}}`),
	}
	if !handleBoardUpdate(evUpdate) {
		t.Fatal("expected handleBoardUpdate to report change")
	}
	cached := boardCachedTopics("42")
	if len(cached) != 1 || cached[0].Title != "Họp sprint mới" || cached[0].Repeat != repeatWeekly || cached[0].AcceptCount != 4 || cached[0].MyResp != eventRespAccept {
		t.Fatalf("unexpected cached board topic after OnBoardUpdate: %+v", cached)
	}
	card := groups.page[0].Card()
	if card.Title != "Họp sprint mới" || card.StartMS != 1770000000000 || groups.page[0].Text != "[Nhắc hẹn] Họp sprint mới" {
		t.Fatalf("timeline card not synced on update: card=%+v text=%q", card, groups.page[0].Text)
	}
	var payloadObj map[string]any
	if err := json.Unmarshal(groups.page[0].Details().Payload, &payloadObj); err != nil {
		t.Fatal(err)
	}
	if payloadObj["repeat"] != float64(repeatWeekly) {
		t.Fatalf("repeat not synced into timeline card payload: %#v", payloadObj)
	}

	// 2. Incoming OnBoardUpdate for removed reminder marks open detail sheet & timeline card deleted.
	d := newSheet("Nhắc hẹn", nil)
	setActiveBoardView(&boardOpenView{sheet: d, slot: 0, thread: "42", kind: "detail", topicID: "9007199254742001"})
	evRemove := event.BoardUpdate{
		Action:  "remove_topic",
		GroupID: "42",
		TopicID: "9007199254742001",
	}
	if !handleBoardUpdate(evRemove) {
		t.Fatal("expected remove_topic OnBoardUpdate to report change")
	}
	if len(boardCachedTopics("42")) != 0 {
		t.Fatalf("expected topic evicted from cache on remove, got %+v", boardCachedTopics("42"))
	}
	if d.status == "" {
		t.Fatal("expected open detail sheet status warning when topic removed remotely")
	}
	if !strings.Contains(groups.page[0].Text, "đã xóa") {
		t.Fatalf("expected deleted prefix on timeline card text, got %q", groups.page[0].Text)
	}
}

func TestReminderRecurrenceAndTimezoneBoundaries(t *testing.T) {
	hcm, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}

	// 1. RRULE parse/format normalization (BYDAY ordering & deduplication).
	rule := parseRepeatRule(json.RawMessage(`"[\"RRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=FR,mo,WE,fr;\"]"`))
	if rule == nil || rule.Freq != "WEEKLY" || !reflect.DeepEqual(rule.ByDay, []string{"MO", "WE", "FR"}) {
		t.Fatalf("unexpected parsed RRULE: %+v", rule)
	}
	if got := formatRepeatRuleWire(rule); got != `["RRULE:FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,WE,FR;"]` {
		t.Fatalf("unexpected wire RRULE: %s", got)
	}
	if lbl := repeatLabel(repeatWeekly, rule); lbl != "T2, T4, T6 hằng tuần" {
		t.Fatalf("unexpected Vietnamese multi-day label: %q", lbl)
	}

	// 2. Daily recurrence across America/New_York Spring-Forward DST (2026-03-08 is a 23-hour day).
	// Anchor 2026-03-07 09:00 EST -> next day must be 2026-03-08 09:00 EDT (wall clock 09:00 preserved, 23h elapsed!).
	anchorSpring := time.Date(2026, 3, 7, 9, 0, 0, 0, ny)
	nowSpring := time.Date(2026, 3, 7, 10, 0, 0, 0, ny)
	dailyTopic := boardTopic{Kind: topicKindReminder, Start: anchorSpring.UnixMilli(), Repeat: repeatDaily}
	nextSpring := nextReminderOccurrence(dailyTopic, nowSpring, ny)
	if nextSpring.Year() != 2026 || nextSpring.Month() != 3 || nextSpring.Day() != 8 || nextSpring.Hour() != 9 || nextSpring.Minute() != 0 {
		t.Fatalf("DST spring-forward broke wall clock: got %v", nextSpring)
	}
	if diff := nextSpring.Sub(anchorSpring); diff != 23*time.Hour {
		t.Fatalf("expected 23h across spring-forward DST, got %v", diff)
	}

	// 3. Daily recurrence across America/New_York Fall-Back DST (2026-11-01 is a 25-hour day).
	anchorFall := time.Date(2026, 10, 31, 9, 0, 0, 0, ny)
	nowFall := time.Date(2026, 10, 31, 10, 0, 0, 0, ny)
	fallTopic := boardTopic{Kind: topicKindReminder, Start: anchorFall.UnixMilli(), Repeat: repeatDaily}
	nextFall := nextReminderOccurrence(fallTopic, nowFall, ny)
	if nextFall.Year() != 2026 || nextFall.Month() != 11 || nextFall.Day() != 1 || nextFall.Hour() != 9 || nextFall.Minute() != 0 {
		t.Fatalf("DST fall-back broke wall clock: got %v", nextFall)
	}
	if diff := nextFall.Sub(anchorFall); diff != 25*time.Hour {
		t.Fatalf("expected 25h across fall-back DST, got %v", diff)
	}

	// 4. Monthly & Yearly recurrence exact Zalo PC day-skip rule (compact-app-pc.pretty.js:89187-89212):
	// Jan 31 skips Feb (28/29 days) -> Mar 31; Feb 29 (2024) skips 2025..2027 -> Feb 29, 2028.
	anchorJan31 := time.Date(2026, 1, 31, 14, 30, 0, 0, hcm)
	monthly := boardTopic{Kind: topicKindReminder, Start: anchorJan31.UnixMilli(), Repeat: repeatMonthly}
	nextAfterJan31 := nextReminderOccurrence(monthly, time.Date(2026, 2, 1, 0, 0, 0, 0, hcm), hcm)
	if nextAfterJan31.Format("2006-01-02 15:04") != "2026-03-31 14:30" {
		t.Fatalf("monthly Jan 31 must skip Feb to 2026-03-31 14:30, got %s", nextAfterJan31.Format("2006-01-02 15:04"))
	}
	anchorLeap := time.Date(2024, 2, 29, 10, 0, 0, 0, hcm)
	yearlyLeap := boardTopic{Kind: topicKindReminder, Start: anchorLeap.UnixMilli(), Repeat: repeatCustom, RepeatRule: &reminderRepeatRule{Freq: "YEARLY", Interval: 1}}
	nextLeap := nextReminderOccurrence(yearlyLeap, time.Date(2025, 1, 1, 0, 0, 0, 0, hcm), hcm)
	if nextLeap.Format("2006-01-02 15:04") != "2028-02-29 10:00" {
		t.Fatalf("yearly Feb 29 must skip non-leap years to 2028-02-29 10:00, got %s", nextLeap.Format("2006-01-02 15:04"))
	}

	// 4b. Quick-time presets (seconds/ms floored to 0) & upcoming banner lookahead windows
	// (compact-app-pc.pretty.js:75304-75320: NONE/YEARLY <= 7d, MONTHLY <= 3d, WEEKLY <= 1d, DAILY <= 30m).
	baseNow := time.Date(2026, 6, 1, 10, 15, 42, 500_000_000, hcm)
	if got := reminderQuickTime("in15Minutes", baseNow, hcm); got.Format("2006-01-02 15:04:05") != "2026-06-01 10:30:00" {
		t.Fatalf("in15Minutes mismatch: %v", got)
	}
	if got := reminderQuickTime("in30Minutes", baseNow, hcm); got.Format("2006-01-02 15:04:05") != "2026-06-01 10:45:00" {
		t.Fatalf("in30Minutes mismatch: %v", got)
	}
	if got := reminderQuickTime("tomorrow9am", baseNow, hcm); got.Format("2006-01-02 15:04:05") != "2026-06-02 09:00:00" {
		t.Fatalf("tomorrow9am mismatch: %v", got)
	}
	if reminderBannerLookahead(repeatDaily, nil) != 30*time.Minute ||
		reminderBannerLookahead(repeatWeekly, nil) != 24*time.Hour ||
		reminderBannerLookahead(repeatMonthly, nil) != 3*24*time.Hour ||
		reminderBannerLookahead(repeatNone, nil) != 7*24*time.Hour ||
		reminderBannerLookahead(repeatCustom, nil) != 7*24*time.Hour {
		t.Fatal("upcoming reminder banner lookahead windows mismatch upstream Zalo PC spec")
	}
	bannerTopics := []boardTopic{
		// Daily 45m away -> outside 30m lookahead window (ignored)
		{ID: "b1", Kind: topicKindReminder, Title: "Daily quá xa", Start: baseNow.Add(45 * time.Minute).UnixMilli(), Repeat: repeatDaily},
		// Weekly 18h away -> inside 24h window (eligible!)
		{ID: "b2", Kind: topicKindReminder, Title: "Weekly gần", Start: baseNow.Add(18 * time.Hour).UnixMilli(), Repeat: repeatWeekly},
		// Monthly 4d away -> outside 3d window (ignored)
		{ID: "b3", Kind: topicKindReminder, Title: "Monthly quá xa", Start: baseNow.Add(4 * 24 * time.Hour).UnixMilli(), Repeat: repeatMonthly},
		// One-time 5d away -> inside 7d window (eligible, but later than b2)
		{ID: "b4", Kind: topicKindReminder, Title: "One-time 5d", Start: baseNow.Add(5 * 24 * time.Hour).UnixMilli(), Repeat: repeatNone},
		// Daily 20m away -> inside 30m window (earliest winner!)
		{ID: "b5", Kind: topicKindReminder, Title: "Daily sắp tới", Start: baseNow.Add(20 * time.Minute).UnixMilli(), Repeat: repeatDaily},
	}
	if up, _, ok := selectUpcomingReminderBanner(bannerTopics, baseNow, hcm); !ok || up.ID != "b5" {
		t.Fatalf("expected b5 (20m daily) to win banner selection, got ok=%v id=%s", ok, up.ID)
	}
	// Removing b5 -> b2 (18h weekly) wins; b1 (45m daily) and b3 (4d monthly) stay excluded!
	if up, _, ok := selectUpcomingReminderBanner(bannerTopics[:4], baseNow, hcm); !ok || up.ID != "b2" {
		t.Fatalf("expected b2 (18h weekly) to win when daily is >30m away, got ok=%v id=%s", ok, up.ID)
	}

	// 5. Weekly multi-day BYDAY=MO,WE,FR: on Tuesday 10:00 -> next is Wednesday 08:00.
	anchorMulti := time.Date(2026, 5, 4, 8, 0, 0, 0, hcm) // Monday
	multiTopic := boardTopic{Kind: topicKindReminder, Start: anchorMulti.UnixMilli(), Repeat: repeatWeekly, RepeatRule: rule}
	nowTue := time.Date(2026, 5, 5, 10, 0, 0, 0, hcm) // Tuesday
	nextWed := nextReminderOccurrence(multiTopic, nowTue, hcm)
	if nextWed.Weekday() != time.Wednesday || nextWed.Format("2006-01-02 15:04") != "2026-05-06 08:00" {
		t.Fatalf("expected Wed 2026-05-06 08:00, got %s (%v)", nextWed.Format("2006-01-02 15:04"), nextWed.Weekday())
	}

	// 6. Server repeatInfo.list_ts takes precedence when future timestamps are present.
	futureServerTS := time.Date(2026, 5, 8, 8, 0, 0, 0, hcm).UnixMilli()
	withList := multiTopic
	withList.NextOccurrences = []int64{anchorMulti.UnixMilli(), futureServerTS}
	if got := nextReminderOccurrence(withList, nowTue, hcm).UnixMilli(); got != futureServerTS {
		t.Fatalf("expected server next occurrence %d, got %d", futureServerTS, got)
	}

	// 7. Editing title-only on an already-started recurring reminder preserves original startTime;
	// changing time to the past is still rejected.
	origStarted := boardTopic{
		ID:         "333",
		Kind:       topicKindReminder,
		Title:      "Standup sáng",
		Start:      time.Date(2025, 1, 1, 9, 0, 0, 0, hcm).UnixMilli(),
		Repeat:     repeatDaily,
		RepeatRule: repeatRuleFromInt(repeatDaily),
	}
	editedTitleOnly := origStarted
	editedTitleOnly.Title = "Standup sáng (đổi tên)"
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, hcm)
	if err := validateReminderEdit(origStarted, editedTitleOnly, now, hcm); err != nil {
		t.Fatalf("title-only edit on active recurring series must succeed, got: %v", err)
	}
	editedPastTime := origStarted
	editedPastTime.Start = time.Date(2026, 5, 1, 9, 0, 0, 0, hcm).UnixMilli()
	if err := validateReminderEdit(origStarted, editedPastTime, now, hcm); err == nil {
		t.Fatal("changing reminder startTime into the past must fail validation")
	}
}

func TestReminderPersonalAndGroupSDKFlows(t *testing.T) {
	boardClearCache()
	t.Cleanup(boardClearCache)

	const selfID = model.ID("777")
	client, captured := newBoardTestClient(t, selfID, func(method, path string, params map[string]any) (int, string) {
		switch path {
		case "/api/group/getinfo":
			return 200, `{"error_code":0,"data":{"gridInfoMap":{"42":{"groupId":"42","name":"Nhóm dự án","creatorId":"777","adminIds":["777"],"setting":{"lockCreatePost":0,"setTopicOnly":0}}}}}`
		case "/api/board/listReminder":
			return 200, `{"error_code":0,"data":{"items":[{"id":"9001","type":0,"creatorId":"777","startTime":1893456000000,"repeat":2,"repeatRule":"[\"RRULE:FREQ=WEEKLY;INTERVAL=1;\"]","params":"{\"title\":\"Họp tuần\"}","responseMem":{"acceptMember":2,"rejectMember":1,"myResp":1}}]}}`
		case "/api/board/topic/getReminder":
			return 200, `{"error_code":0,"data":{"id":"9001","type":0,"creatorId":"777","startTime":1893456000000,"repeat":2,"repeatRule":"[\"RRULE:FREQ=WEEKLY;INTERVAL=1;\"]","params":"{\"title\":\"Họp tuần (chi tiết)\"}","responseMem":{"acceptMember":3,"rejectMember":1,"myResp":1}}}`
		case "/api/board/topic/updateEventResponse":
			return 200, `{"error_code":0,"data":{}}`
		case "/api/board/topic/listResponseEvent":
			return 200, `{"error_code":0,"data":{"acceptMember":[{"uid":"777"},{"uid":"888"}],"rejectMember":[{"uid":"999"}]}}`
		case "/api/board/oneone/create":
			return 200, `{"error_code":0,"data":{"reminderId":"5501"}}`
		case "/api/board/oneone/update":
			return 200, `{"error_code":0,"data":{"reminderId":"5501"}}`
		case "/api/board/oneone/remove":
			return 200, `{"error_code":0,"data":{}}`
		case "/api/board/oneone/list":
			return 200, `{"error_code":0,"data":{"items":[{"reminderId":"5501","creatorUid":"777","toUid":"200","type":0,"startTime":1893456000000,"repeat":1,"repeatRule":"[\"RRULE:FREQ=DAILY;INTERVAL=1;\"]","params":"{\"title\":\"Uống thuốc\"}"}]}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	ctx := t.Context()

	// 1. Group ListReminders + GetReminder + RSVP + ListEventResponses
	listPayload, err := buildListRemindersPayload("g42", boardCursor{Page: 1, ID: "0"}, 20, client.Session().IMEI)
	if err != nil {
		t.Fatal(err)
	}
	rawList, err := client.Board.ListReminders(ctx, listPayload)
	if err != nil {
		t.Fatal(err)
	}
	rows := objects(rawList, "items")
	if len(rows) != 1 {
		t.Fatalf("expected 1 group reminder, got %d", len(rows))
	}
	rem := parseTopic(rows[0])
	if rem.ID != "9001" || !rem.isReminder() || rem.Repeat != repeatWeekly || rem.AcceptCount != 2 || rem.RejectCount != 1 || rem.MyResp != eventRespAccept {
		t.Fatalf("parsed group reminder mismatch: %+v", rem)
	}

	rawDetail, err := client.Board.GetReminder(ctx, "42", "9001")
	if err != nil {
		t.Fatal(err)
	}
	detail := parseTopic(boardObject(decodeObject(rawDetail)))
	if detail.Title != "Họp tuần (chi tiết)" || detail.AcceptCount != 3 {
		t.Fatalf("GetReminder detail mismatch: %+v", detail)
	}

	if _, err := client.Board.UpdateEventResponse(ctx, "42", "9001", eventRespReject); err != nil {
		t.Fatal(err)
	}
	toggled := applyReminderResponse(detail, eventRespReject)
	if toggled.MyResp != eventRespReject || toggled.AcceptCount != 2 || toggled.RejectCount != 2 {
		t.Fatalf("applyReminderResponse count transition wrong: %+v", toggled)
	}

	rawResp, err := client.Board.ListEventResponses(ctx, "42", "9001")
	if err != nil {
		t.Fatal(err)
	}
	peopleList, acc, rej := parseEventResponses(rawResp)
	if acc != 2 || rej != 1 || len(peopleList) != 3 {
		t.Fatalf("parseEventResponses wrong: acc=%d rej=%d list=%+v", acc, rej, peopleList)
	}

	// 2. Direct 1-on-1 Personal Reminder CRUD: CreateOneOne -> ListOneOne -> UpdateOneOne -> RemoveOneOne
	oneOneTopic := boardTopic{
		Kind:       topicKindReminder,
		Title:      "Uống thuốc",
		Start:      1893456000000,
		Repeat:     repeatDaily,
		RepeatRule: repeatRuleFromInt(repeatDaily),
		Params:     object{"extraFlag": json.RawMessage(`true`)},
	}
	createPayload, err := buildOneOneReminderPayload("u200", selfID, oneOneTopic, client.Session().IMEI)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Board.CreateOneOne(ctx, createPayload); err != nil {
		t.Fatal(err)
	}
	rawOneOneList, err := client.Board.ListOneOne(ctx, "200", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	oneOneRows := objects(rawOneOneList, "items")
	if len(oneOneRows) != 1 || parseTopic(oneOneRows[0]).ID != "5501" {
		t.Fatalf("ListOneOne parse mismatch: %+v", oneOneRows)
	}
	oneOneTopic.ID = "5501"
	oneOneTopic.Title = "Uống thuốc sau ăn"
	oneOneTopic.Repeat = repeatMonthly
	oneOneTopic.RepeatRule = repeatRuleFromInt(repeatMonthly)
	updatePayload, err := buildOneOneReminderPayload("u200", selfID, oneOneTopic, client.Session().IMEI)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Board.UpdateOneOne(ctx, updatePayload); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Board.RemoveOneOne(ctx, map[string]any{"uid": "200", "reminderId": "5501"}); err != nil {
		t.Fatal(err)
	}

	// Verify wire routes & exact objectData payloads sent to server.
	var seenPaths []string
	var checkedUpdateObj bool
	for _, req := range *captured {
		seenPaths = append(seenPaths, req.Path)
		if req.Path == "/api/board/oneone/update" {
			objStr, ok := req.Params["objectData"].(string)
			if !ok {
				t.Fatalf("UpdateOneOne missing objectData string: %#v", req.Params)
			}
			var inner map[string]any
			if err := json.Unmarshal([]byte(objStr), &inner); err != nil {
				t.Fatal(err)
			}
			if inner["reminderId"] != "5501" || inner["toUid"] != "200" || inner["repeat"] != float64(repeatMonthly) ||
				inner["repeatRule"] != `["RRULE:FREQ=MONTHLY;INTERVAL=1;"]` {
				t.Fatalf("UpdateOneOne inner objectData mismatch: %#v", inner)
			}
			checkedUpdateObj = true
		}
	}
	if !checkedUpdateObj {
		t.Fatalf("did not capture /api/board/oneone/update in %v", seenPaths)
	}

	// 3. Error mapping for permission/version failures.
	if msg := boardErrorMessage(&zalo.APIError{ErrorCode: boardErrNotAllow}, ""); !strings.Contains(msg, "không có quyền") {
		t.Fatalf("expected permission message for 166, got %q", msg)
	}
	if msg := boardErrorMessage(&zalo.APIError{ErrorCode: boardErrInvalidVersion}, ""); !strings.Contains(msg, "thay đổi") {
		t.Fatalf("expected stale version message for 183, got %q", msg)
	}
	if msg := boardErrorMessage(&zalo.APIError{ErrorCode: boardErrInvalidBoardVer}, ""); !strings.Contains(msg, "thay đổi") {
		t.Fatalf("expected stale version message for 267, got %q", msg)
	}
	if msg := boardErrorMessage(&zalo.APIError{ErrorCode: boardErrPinOverMax}, ""); !strings.Contains(msg, "10") {
		t.Fatalf("expected pin_limit 10 message for 268, got %q", msg)
	}
	if msg := boardErrorMessage(&zalo.APIError{ErrorCode: boardErrFullThreadPin}, ""); !strings.Contains(msg, "10") {
		t.Fatalf("expected pin_limit 10 message for 287, got %q", msg)
	}
}

func TestPinReorderMultiUnpinAndMissingPageJump(t *testing.T) {
	boardClearCache()
	t.Cleanup(boardClearCache)

	// 1. Missing array in pinSnapshot must return ok=false (never clear existing pins).
	if _, _, ok := pinSnapshot(json.RawMessage(`{"boardVersion":10}`)); ok {
		t.Fatal("missing array must not claim valid pin snapshot")
	}
	// Group pins decoding preserves >2^53 IDs and non-message TopicIDs.
	pins, ver, ok := decodePins(json.RawMessage(`{"boardVersion":15,"items":[{"id":"9007199254743001","type":2,"params":"{\"global_msg_id\":\"9007199254743099\",\"title\":\"Tin ghim 1\",\"senderName\":\"Lan\"}"},{"id":"9007199254743002","type":0,"startTime":1893456000000,"params":"{\"title\":\"Nhắc hẹn ghim\"}"}]}`))
	if !ok || ver != 15 || len(pins) != 2 || pins[0].ID != "9007199254743099" || pins[0].TopicID != "9007199254743001" || pins[1].ID != "" || pins[1].TopicID != "9007199254743002" {
		t.Fatalf("decodePins mismatch: ok=%v ver=%d pins=%+v", ok, ver, pins)
	}

	// 2. Group pin reorder with automatic retry on INVALID_BOARD_VERSION (183 & 267) + MultiUnpin + UnpinV2 + SetTopicOnly guard.
	var (
		mu             sync.Mutex
		pinVersion     = 10
		failOnceStale  = true
		failOnce267    = true
		setTopicOnly   = 0
		isGroupCreator = "777"
		lastPinUpdate  map[string]any
		lastMultiUnpin map[string]any
		lastUnpinV2    map[string]any
		lastFriendPin  map[string]any
		lastFriendReor map[string]any
		lastFriendUnp  map[string]any
	)
	client, _ := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		switch path {
		case "/api/group/getgi/v2":
			return 200, `{"error_code":0,"data":{"groupId":"42","name":"Nhóm ghim","creatorId":"` + isGroupCreator + `","adminIds":[],"setting":{"setTopicOnly":` + string(rune('0'+setTopicOnly)) + `}}}`
		case "/api/board/pin/list":
			return 200, `{"error_code":0,"data":{"boardVersion":11,"items":[{"id":"101","type":2,"params":"{\"global_msg_id\":\"501\",\"title\":\"Ghim A\"}"},{"id":"102","type":0,"startTime":1893456000000,"params":"{\"title\":\"Nhắc B\"}"},{"id":"103","type":0,"params":"{\"title\":\"Ghi chú C\"}"}]}}`
		case "/api/board/pin/update":
			if failOnceStale {
				failOnceStale = false
				pinVersion = 11
				return 200, `{"error_code":183,"error_message":"invalid board version"}`
			}
			lastPinUpdate = params
			return 200, `{"error_code":0,"data":{"boardVersion":12}}`
		case "/api/board/multi_unpin":
			if failOnce267 {
				failOnce267 = false
				return 200, `{"error_code":267,"error_message":"invalid board version 267"}`
			}
			lastMultiUnpin = params
			return 200, `{"error_code":0,"data":{"boardVersion":13}}`
		case "/api/board/unpinv2":
			lastUnpinV2 = params
			return 200, `{"error_code":0,"data":{"boardVersion":14}}`
		case "/api/friendboard/create":
			lastFriendPin = params
			return 200, `{"error_code":0,"data":{"version":5}}`
		case "/api/friendboard/reorder":
			lastFriendReor = params
			return 200, `{"error_code":0,"data":{"version":6}}`
		case "/api/friendboard/multi_unpin":
			lastFriendUnp = params
			return 200, `{"error_code":0,"data":{"version":7}}`
		case "/api/cm/rgetv2":
			return 200, `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"500","idTo":"g42","uidFrom":"888","senderName":"An","content":"Tin cũ hơn","msgType":"webchat","ts":1000},{"msgId":"501","idTo":"g42","uidFrom":"888","senderName":"An","content":"Tin gốc đã ghim","msgType":"webchat","ts":2000}]}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})
	_ = pinVersion

	topics := []boardTopic{
		{ID: "101", Kind: topicKindMessage, Title: "Ghim A", Message: "501"},
		{ID: "102", Kind: topicKindReminder, Start: 1893456000000, Title: "Nhắc B"},
		{ID: "103", Kind: topicKindNote, Title: "Ghi chú C"},
	}
	groupRow := inbox.Row{ID: "42", Name: "Nhóm ghim"}

	// Move index 1 (reminder 102) to top (index 0); first call hits 183 stale version, retries automatically with v11!
	if err := executePinMutation(t.Context(), client, groupRow, topics, 10, 1, 0, nil); err != nil {
		t.Fatalf("reorder pin with 183 retry failed: %v", err)
	}
	if lastPinUpdate == nil || lastPinUpdate["boardVersion"] != float64(11) {
		t.Fatalf("expected retry with refreshed boardVersion=11, got %#v", lastPinUpdate)
	}
	orderedRefs, _ := lastPinUpdate["topics"].([]any)
	if len(orderedRefs) != 3 {
		t.Fatalf("expected 3 reordered pins, got %#v", orderedRefs)
	}
	firstRef := orderedRefs[0].(map[string]any)
	if firstRef["topicId"] != "102" || firstRef["topicType"] != float64(topicKindReminder) {
		t.Fatalf("expected reminder 102 with topicType=4 moved to top, got %#v", firstRef)
	}

	// Single unpin uses UnpinV2 with topicType=4 for reminder.
	if err := executePinMutation(t.Context(), client, groupRow, topics, 11, -1, -1, map[int]bool{1: true}); err != nil {
		t.Fatalf("single UnpinV2 failed: %v", err)
	}
	if lastUnpinV2 == nil || lastUnpinV2["topic"].(map[string]any)["topicId"] != "102" || lastUnpinV2["topic"].(map[string]any)["topicType"] != float64(topicKindReminder) {
		t.Fatalf("unexpected UnpinV2 payload: %#v", lastUnpinV2)
	}

	// Multi-select unpin uses MultiUnpin with selected items only.
	if err := executePinMutation(t.Context(), client, groupRow, topics, 11, -1, -1, map[int]bool{0: true, 2: true}); err != nil {
		t.Fatalf("MultiUnpin failed: %v", err)
	}
	multiRefs, _ := lastMultiUnpin["topics"].([]any)
	if len(multiRefs) != 2 || multiRefs[0].(map[string]any)["topicId"] != "101" || multiRefs[1].(map[string]any)["topicId"] != "103" {
		t.Fatalf("unexpected MultiUnpin payload: %#v", lastMultiUnpin)
	}

	// Non-admin blocked when SetTopicOnly == 1.
	mu.Lock()
	isGroupCreator = "999"
	setTopicOnly = 1
	mu.Unlock()
	if err := executePinMutation(t.Context(), client, groupRow, topics, 11, 2, 0, nil); !isBoardErrorCode(err, boardErrNotAllow) {
		t.Fatalf("expected error 166 when SetTopicOnly=1 for regular member, got %v", err)
	}

	// Direct 1-on-1 pin non-text media via CreateFriendBoard (CORE-0036), reorder, and multi-unpin.
	directRow := inbox.Row{ID: "u200", Direct: true, Name: "An"}
	photoExtra := inbox.Extra{Version: 1, Type: model.MsgTypePhoto, URL: "https://photo.zadn.vn/x.jpg"}.Encode()
	photoMsg := inbox.Message{ID: "801", ClientID: "c801", UID: "200", Sender: "An", Text: "[Hình ảnh]", Thumb: "https://photo.zadn.vn/t.jpg", Extra: photoExtra}
	if _, err := pinBoardMessage(t.Context(), client, directRow, photoMsg, 4); err != nil {
		t.Fatalf("pinBoardMessage non-text direct failed: %v", err)
	}
	if lastFriendPin == nil || lastFriendPin["conversationId"] != "200" {
		t.Fatalf("expected CreateFriendBoard call for non-text direct pin, got %#v", lastFriendPin)
	}
	if err := executePinMutation(t.Context(), client, directRow, topics[:2], 5, 1, 0, nil); err != nil {
		t.Fatalf("direct ReorderFriendBoard failed: %v", err)
	}
	if lastFriendReor == nil || lastFriendReor["conversationId"] != "200" {
		t.Fatalf("expected ReorderFriendBoard payload, got %#v", lastFriendReor)
	}
	if err := executePinMutation(t.Context(), client, directRow, topics[:2], 6, -1, -1, map[int]bool{0: true, 1: true}); err != nil {
		t.Fatalf("direct MultiUnpinFriendBoard failed: %v", err)
	}
	if lastFriendUnp == nil || len(lastFriendUnp["topics"].([]any)) != 2 {
		t.Fatalf("expected MultiUnpinFriendBoard payload with 2 items, got %#v", lastFriendUnp)
	}

	// 3. Jump to pinned message NOT in RAM (RAM-only / private mode): fetches missing page via Cloud.RangeGetV2!
	oldGroups, oldSelected, oldPeople, oldOnline, oldLocal, oldSheet := groups, selected, people, online, local, sheet
	t.Cleanup(func() {
		groups, selected, people, online, local, sheet = oldGroups, oldSelected, oldPeople, oldOnline, oldLocal, oldSheet
	})
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		wg.Wait()
	}()
	local = nil
	online = &network{
		ctx:    ctx,
		c:      client,
		wg:     &wg,
		hidden: knownHiddenState(),
		drafts: map[model.ID]string{},
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm ghim", 5)
	groups = &groupView{
		store: s,
		rows:  []inbox.Row{{ID: "42", Name: "Nhóm ghim"}},
		names: []string{"nhóm ghim"},
		order: []int{0},
		page:  []inbox.Message{{ID: "999", Text: "Tin mới nhất trong RAM", At: 9999}},
	}
	people = []thread{{name: "Nhóm ghim"}}
	selected = 0
	sheet = nil

	jumpBoardMessage(0, "42", "501", "Tin gốc đã ghim")
	if sheet == nil {
		t.Fatal("expected async jump sheet for missing RAM message")
	}
	boardPollSheet(t, sheet)
	if !groups.detached || len(groups.page) != 2 || groups.page[groups.pageOffset].ID != "501" || groups.highlightID != "501" {
		t.Fatalf("jumpBoardMessage failed to load & highlight off-page message: detached=%v offset=%d highlight=%q page=%+v",
			groups.detached, groups.pageOffset, groups.highlightID, groups.page)
	}
}

func TestCalendarHighlightKeyboardNavAndTimezoneJump(t *testing.T) {
	hcm, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		t.Fatal(err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	hnl, err := time.LoadLocation("Pacific/Honolulu")
	if err != nil {
		t.Fatal(err)
	}

	// 1. DST dayBounds: 23h spring-forward and 25h fall-back in America/New_York.
	springStart, springStop := dayBounds(time.Date(2026, 3, 8, 12, 0, 0, 0, ny))
	if springStop-springStart != int64(23*time.Hour/time.Millisecond) {
		t.Fatalf("expected 23h spring-forward day, got %d ms", springStop-springStart)
	}
	fallStart, fallStop := dayBounds(time.Date(2026, 11, 1, 12, 0, 0, 0, ny))
	if fallStop-fallStart != int64(25*time.Hour/time.Millisecond) {
		t.Fatalf("expected 25h fall-back day, got %d ms", fallStop-fallStart)
	}

	// 2. Cross-timezone midnight bucketing: 2026-06-15T18:30:00Z is June 16 (01:30) in HCM (+07), June 15 (14:30) in NY (-04), June 15 (08:30) in Honolulu (-10).
	tsCross := time.Date(2026, 6, 15, 18, 30, 0, 0, time.UTC).UnixMilli()
	cHCM := countTimestampsInMonth([]int64{tsCross}, time.Date(2026, 6, 1, 0, 0, 0, 0, hcm))
	cNY := countTimestampsInMonth([]int64{tsCross}, time.Date(2026, 6, 1, 0, 0, 0, 0, ny))
	cHNL := countTimestampsInMonth([]int64{tsCross}, time.Date(2026, 6, 1, 0, 0, 0, 0, hnl))
	if cHCM[16] != 1 || cHCM[15] != 0 || cNY[15] != 1 || cNY[16] != 0 || cHNL[15] != 1 || cHNL[16] != 0 {
		t.Fatalf("timezone bucketing mismatch: hcm15=%d hcm16=%d ny15=%d ny16=%d hnl15=%d",
			cHCM[15], cHCM[16], cNY[15], cNY[16], cHNL[15])
	}

	// 3. Encrypted archive end-of-day lookup across timezones + skipping recalled/transient tail rows!
	arch, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	threadID := model.ID("42")
	day15HCM := time.Date(2026, 6, 15, 0, 0, 0, 0, hcm)
	day16HCM := time.Date(2026, 6, 16, 0, 0, 0, 0, hcm)
	msgMorning := inbox.Message{ID: "m1", Text: "Sáng ngày 15", At: time.Date(2026, 6, 15, 9, 0, 0, 0, hcm).UnixMilli(), Plain: true}
	msgEndOfDay15 := inbox.Message{ID: "m2", Text: "Cuối ngày 15 hợp lệ", At: time.Date(2026, 6, 15, 23, 50, 0, 0, hcm).UnixMilli(), Plain: true}
	// A transient message at 23:59 on day 15 stored directly in batch must be skipped so m2 wins!
	msgTransientTail := inbox.Message{ID: "m3", Text: "Tin tự xóa cuối ngày 15", At: time.Date(2026, 6, 15, 23, 59, 0, 0, hcm).UnixMilli(), Plain: true, Transient: true}
	// 00:05 on day 16 HCM == 17:05 on day 15 UTC!
	msgEarlyDay16HCM := inbox.Message{ID: "m4", Text: "Đầu ngày 16 HCM (17:05 UTC ngày 15)", At: time.Date(2026, 6, 16, 0, 5, 0, 0, hcm).UnixMilli(), Plain: true}
	// Day 17 has ONLY a recalled message -> must return sql.ErrNoRows.
	day17HCM := time.Date(2026, 6, 17, 0, 0, 0, 0, hcm)
	msgOnlyRecalled := inbox.Message{ID: "m5", Text: "Thu hồi", At: time.Date(2026, 6, 17, 12, 0, 0, 0, hcm).UnixMilli(), Plain: true, Recalled: true}

	if err := arch.flush([]record{
		{id: threadID, msg: msgMorning},
		{id: threadID, msg: msgEndOfDay15},
		{id: threadID, msg: msgTransientTail},
		{id: threadID, msg: msgEarlyDay16HCM},
		{id: threadID, msg: msgOnlyRecalled},
	}); err != nil {
		t.Fatal(err)
	}

	// In HCM (+07): end-of-day for June 15 MUST be m2 (skipping transient m3 and not crossing into June 16 m4).
	gotHCM15, err := findArchiveEndOfDayMessage(t.Context(), arch, threadID, day15HCM)
	if err != nil || gotHCM15 != "m2" {
		t.Fatalf("HCM June 15 end-of-day: want m2, got %q (err=%v)", gotHCM15, err)
	}
	// In HCM (+07): end-of-day for June 16 MUST be m4.
	gotHCM16, err := findArchiveEndOfDayMessage(t.Context(), arch, threadID, day16HCM)
	if err != nil || gotHCM16 != "m4" {
		t.Fatalf("HCM June 16 end-of-day: want m4, got %q (err=%v)", gotHCM16, err)
	}
	// In UTC: m4 (2026-06-15 17:05 UTC) IS the end-of-day message for June 15 UTC!
	gotUTC15, err := findArchiveEndOfDayMessage(t.Context(), arch, threadID, time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC))
	if err != nil || gotUTC15 != "m4" {
		t.Fatalf("UTC June 15 end-of-day: want m4, got %q (err=%v)", gotUTC15, err)
	}
	// Day 17 has only recalled row -> sql.ErrNoRows.
	if _, err := findArchiveEndOfDayMessage(t.Context(), arch, threadID, day17HCM); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for recalled-only day, got %v", err)
	}

	// 4. Local SQLite calendar: highlight dates, keyboard navigation (arrows/PgUp/PgDn/Home/End/Enter/Esc), and jump to end-of-day message.
	oldLocal, oldGroups, oldSelected, oldPeople, oldSheet, oldOnline, oldFocus := local, groups, selected, people, sheet, online, focus
	t.Cleanup(func() {
		if local != nil {
			_ = local.Close()
		}
		local, groups, selected, people, sheet, online, focus = oldLocal, oldGroups, oldSelected, oldPeople, oldSheet, oldOnline, oldFocus
	})
	db, err := openSample(filepath.Join(t.TempDir(), "cal-sample.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	local = db
	online = nil
	groups = &groupView{}
	people = append([]thread(nil), sampleThreads...)
	selected = 0
	local.reload()

	// Insert deterministic messages in March 2026 (HCM timezone):
	// - Mar 10: 2 valid messages + 1 recalled message at 23:55 -> counts[10]==2, end-of-day is the 2nd valid message!
	// - Mar 31: 1 valid message -> tests PgUp clamping Mar 31 -> Feb 28!
	// - Dec 31 2025: 1 valid message -> tests year-boundary navigation!
	tsMar10A := time.Date(2026, 3, 10, 8, 15, 0, 0, hcm).UnixMilli()
	tsMar10B := time.Date(2026, 3, 10, 22, 45, 0, 0, hcm).UnixMilli()
	tsMar10Recalled := time.Date(2026, 3, 10, 23, 55, 0, 0, hcm).UnixMilli()
	tsMar31 := time.Date(2026, 3, 31, 16, 0, 0, 0, hcm).UnixMilli()
	tsDec31 := time.Date(2025, 12, 31, 23, 50, 0, 0, hcm).UnixMilli()

	mustInsert := func(at int64, body, remote string) int64 {
		res, e := local.Exec("INSERT INTO messages(cid,at,sender,body,self,remote) VALUES(0,?,'Lan',?,0,?)", at, body, remote)
		if e != nil {
			t.Fatal(e)
		}
		id, _ := res.LastInsertId()
		return id
	}
	_ = mustInsert(tsMar10A, "Tin sáng 10/03", "cal-mar10-a")
	idMar10Last := mustInsert(tsMar10B, "Tin cuối ngày 10/03", "cal-mar10-b")
	_ = mustInsert(tsMar10Recalled, "Tin nhắn đã thu hồi", "cal-mar10-rec")
	_ = mustInsert(tsMar31, "Tin cuối tháng 3", "cal-mar31")
	_ = mustInsert(tsDec31, "Tin giao thừa 2025", "cal-dec31")

	calendarAtIn(time.Date(2026, 3, 10, 12, 0, 0, 0, hcm), hcm)
	if sheet == nil || sheet.calendar == nil {
		t.Fatal("calendar sheet did not open")
	}
	cal := sheet.calendar
	if cal.counts[10] != 2 || cal.counts[31] != 1 || cal.counts[11] != 0 {
		t.Fatalf("unexpected March message highlights: day10=%d day11=%d day31=%d", cal.counts[10], cal.counts[11], cal.counts[31])
	}
	// Sunday-first Zalo PC offset: 2026-03-01 is Sunday -> offset 0!
	if cal.offset() != 0 {
		t.Fatalf("expected Sunday-first offset=0 for 2026-03-01, got %d", cal.offset())
	}

	// Arrow Right (+1) -> Mar 11 (empty) -> Enter shows Vietnamese empty status without closing!
	cal.key(keyRight)
	if sheet.calendar.cursor.Day() != 11 {
		t.Fatalf("Right arrow failed: got day %d", sheet.calendar.cursor.Day())
	}
	sheet.calendar.key(13)
	if sheet == nil || sheet.status == "" {
		t.Fatal("Enter on empty day should stay open with status message")
	}

	// End key jumps to latest active day of March -> Mar 31.
	sheet.calendar.key(keyEnd)
	if sheet.calendar.cursor.Day() != 31 {
		t.Fatalf("End key should jump to last active day (31), got %d", sheet.calendar.cursor.Day())
	}

	// PgUp from Mar 31 clamps to Feb 28 (2026 non-leap)!
	sheet.calendar.key(1073741899)
	if sheet.calendar.first.Month() != time.February || sheet.calendar.cursor.Day() != 28 {
		t.Fatalf("PgUp from Mar 31 failed clamp: got %s", sheet.calendar.cursor.Format("2006-01-02"))
	}

	// PgUp to Jan 2026, move to Jan 1, Left arrow crosses into Dec 31 2025!
	sheet.calendar.key(1073741899) // Jan 28 2026
	calendarAtIn(time.Date(2026, 1, 1, 0, 0, 0, 0, hcm), hcm)
	sheet.calendar.key(keyLeft)
	if sheet.calendar.cursor.Format("2006-01-02") != "2025-12-31" || sheet.calendar.counts[31] != 1 {
		t.Fatalf("year-boundary Left arrow failed: cursor=%s count=%d", sheet.calendar.cursor.Format("2006-01-02"), sheet.calendar.counts[31])
	}

	// PgDn x3 back to March 2026, navigate to Mar 10, press Enter -> jumps directly to idMar10Last!
	calendarAtIn(time.Date(2026, 3, 17, 0, 0, 0, 0, hcm), hcm)
	sheet.calendar.key(keyUpArrow) // -7 days -> Mar 10
	if sheet.calendar.cursor.Day() != 10 {
		t.Fatalf("Up arrow (-7) failed: got day %d", sheet.calendar.cursor.Day())
	}
	sheet.calendar.key(13) // Enter -> jump!
	if sheet != nil {
		t.Fatalf("Enter on active day should dismiss calendar, status=%q", sheet.status)
	}
	if len(groups.page) == 0 || groups.page[groups.pageOffset].ID != itoa64(idMar10Last) || groups.highlightID != itoa64(idMar10Last) {
		t.Fatalf("calendar Enter did not jump to end-of-day message %d: offset=%d highlight=%q", idMar10Last, groups.pageOffset, groups.highlightID)
	}

	// Esc closes calendar cleanly.
	calendarAtIn(time.Date(2026, 3, 10, 0, 0, 0, 0, hcm), hcm)
	sheet.calendar.key(27)
	if sheet != nil {
		t.Fatal("Esc did not close calendar")
	}

	// 5. Optional SDL render & mouse click check for both Light and Dark themes.
	if os.Getenv("TEST_GPU") == "1" {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		oldW, oldH, oldTheme := W, H, theme
		defer func() { W, H, theme = oldW, oldH, oldTheme }()
		W, H = 1000, 720
		initSDL(true)
		defer shutdown()

		calendarAtIn(time.Date(2026, 3, 10, 0, 0, 0, 0, hcm), hcm)
		theme = day
		sheet.draw()
		theme = night
		sheet.draw()
		// Click next-month chevron button -> advances to April 2026.
		ox, oy := (W-calendarW)/2, (H-calendarH)/2
		sheet.calendar.click(ox+calendarW-32, oy+73)
		if sheet.calendar.first.Month() != time.April {
			t.Fatalf("next month click failed, got %v", sheet.calendar.first.Month())
		}
		// Click prev-month chevron button -> back to March 2026.
		sheet.calendar.click(ox+calendarW-68, oy+73)
		if sheet.calendar.first.Month() != time.March {
			t.Fatalf("prev month click failed, got %v", sheet.calendar.first.Month())
		}
		// Click "Đi tới" button on Mar 10 -> jumps & dismisses!
		sheet.calendar.click(ox+calendarW-61, oy+431)
		if sheet != nil {
			t.Fatalf("Go button did not jump/dismiss calendar, status=%q", sheet.status)
		}
	}
}

func TestBoardTabsAndPinSheetUI(t *testing.T) {
	boardClearCache()
	t.Cleanup(boardClearCache)

	oldGroups, oldSelected, oldPeople, oldOnline, oldLocal, oldSheet := groups, selected, people, online, local, sheet
	t.Cleanup(func() {
		dismissSheet()
		groups, selected, people, online, local, sheet = oldGroups, oldSelected, oldPeople, oldOnline, oldLocal, oldSheet
	})

	client, _ := newBoardTestClient(t, "777", func(method, path string, params map[string]any) (int, string) {
		switch path {
		case "/api/group/getinfo":
			return 200, `{"error_code":0,"data":{"gridInfoMap":{"42":{"groupId":"42","name":"Nhóm UI","creatorId":"777","adminIds":["777"],"setting":{}}}}}`
		case "/api/board/list":
			return 200, `{"error_code":0,"data":{"items":[{"id":"701","type":0,"creatorId":"777","startTime":-1,"params":"{\"title\":\"Ghi chú UI\"}"},{"id":"702","type":0,"creatorId":"777","startTime":1893456000000,"repeat":2,"params":"{\"title\":\"Nhắc hẹn UI\"}"}]}}`
		case "/api/board/pin/list":
			return 200, `{"error_code":0,"data":{"boardVersion":3,"items":[{"id":"701","type":0,"params":"{\"title\":\"Ghi chú UI\"}"},{"id":"702","type":0,"startTime":1893456000000,"params":"{\"title\":\"Nhắc hẹn UI\"}"}]}}`
		default:
			return 200, `{"error_code":0,"data":{}}`
		}
	})

	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		wg.Wait()
	}()
	local = nil
	online = &network{ctx: ctx, c: client, wg: &wg, hidden: knownHiddenState(), drafts: map[model.ID]string{}}
	groups = &groupView{
		rows:  []inbox.Row{{ID: "42", Name: "Nhóm UI"}, {ID: "u200", Direct: true, Name: "An"}},
		names: []string{"nhóm ui", "an"},
		order: []int{0, 1},
	}
	people = []thread{{name: "Nhóm UI"}, {name: "An"}}
	selected = 0

	// 1. Group board opens with exact Zalo PC 5 horizontal tabs.
	boardHomeTab(0, boardTabAll)
	if sheet == nil {
		t.Fatal("boardHomeTab did not open sheet")
	}
	if len(sheet.tabs) != 5 || sheet.activeTab != 0 || sheet.tabs[2] != "Ghi chú" || sheet.tabs[3] != "Nhắc hẹn" {
		t.Fatalf("unexpected group board tabs: tabs=%v active=%d", sheet.tabs, sheet.activeTab)
	}
	boardPollSheet(t, sheet)

	// 2. Switching to Tin ghim tab opens managePins with multi-select checkbox UI.
	sheet.onTab(1)
	boardPollSheet(t, sheet)
	if sheet == nil {
		t.Fatal("Tin ghim tab closed sheet unexpectedly")
	}
	if len(sheet.tabs) != 5 || sheet.activeTab != 1 || sheet.title != "Quản lý ghim" {
		t.Fatalf("Tin ghim tab did not open managePins: title=%q tabs=%v active=%d", sheet.title, sheet.tabs, sheet.activeTab)
	}
	// Click "Chọn nhiều mục để bỏ ghim" -> enters multi-select checkbox mode & Select All toggles cleanly.
	if len(sheet.rows) < 3 || sheet.rows[0].pick == nil {
		t.Fatalf("expected multi-select row + 2 pinned items, got %d rows", len(sheet.rows))
	}
	sheet.rows[0].pick()
	if len(sheet.rows) != 4 || sheet.rows[1].control != sheetControlCheckbox || sheet.rows[2].control != sheetControlCheckbox {
		t.Fatalf("multi-select mode did not render checkbox rows: len=%d", len(sheet.rows))
	}
	sheet.rows[1].pick() // Select All
	if !sheet.rows[1].checked || !sheet.rows[2].checked || !sheet.rows[3].checked {
		t.Fatalf("Select All checkbox failed to check all pins")
	}

	// 3. Direct 1-on-1 board exposes exactly 2 tabs (Nhắc hẹn | Tin ghim).
	boardHomeTab(1, boardTabReminders)
	if sheet == nil {
		t.Fatal("direct boardHomeTab did not open sheet")
	}
	if len(sheet.tabs) != 2 || sheet.tabs[0] != "Nhắc hẹn" || sheet.tabs[1] != "Tin ghim" {
		t.Fatalf("unexpected direct board tabs: %v", sheet.tabs)
	}
	boardPollSheet(t, sheet)

	// 4. Optional SDL draw verification in Light & Dark modes.
	if os.Getenv("TEST_GPU") == "1" {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		oldW, oldH, oldTheme := W, H, theme
		defer func() { W, H, theme = oldW, oldH, oldTheme }()
		W, H = 1000, 720
		initSDL(true)
		defer shutdown()

		boardHomeTab(0, boardTabAll)
		boardPollSheet(t, sheet)
		theme = day
		sheet.draw()
		theme = night
		sheet.draw()

		editReminderRepeat(0, boardTopic{Kind: topicKindReminder, Repeat: repeatWeekly}, boardTopic{Kind: topicKindReminder, Repeat: repeatWeekly}, nil)
		theme = day
		sheet.draw()
		theme = night
		sheet.draw()
	}
}

func itoa64(v int64) string {
	return strconv.FormatInt(v, 10)
}
