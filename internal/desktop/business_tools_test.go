package desktop

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const testBizDecryptKey = "MDEyMzQ1Njc4OWFiY2RlZg=="

func decryptBizParams(t *testing.T, encoded string) map[string]any {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString(testBizDecryptKey)
	if err != nil {
		t.Fatal(err)
	}
	unescaped, err := url.QueryUnescape(encoded)
	if err != nil {
		unescaped = encoded
	}
	raw, err := base64.StdEncoding.DecodeString(unescaped)
	if err != nil {
		raw, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatalf("decode params %q: %v", encoded, err)
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		t.Fatalf("bad ciphertext len %d", len(raw))
	}
	plain := make([]byte, len(raw))
	iv := make([]byte, aes.BlockSize)
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, raw)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("bad pkcs7 padding %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

func bizRequestParams(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if q := r.URL.Query().Get("params"); q != "" {
			return decryptBizParams(t, q)
		}
		return nil
	}
	if q := r.URL.Query().Get("params"); q != "" {
		return decryptBizParams(t, q)
	}
	if err := r.ParseForm(); err == nil {
		if p := r.PostForm.Get("params"); p != "" {
			return decryptBizParams(t, p)
		}
	}
	return nil
}

func newBizTestClient(t *testing.T, selfID model.ID, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		DecryptKey: testBizDecryptKey,
		ServiceDomains: map[string]string{
			"auto_reply": "https://mock.invalid",
			"catalog":    "https://mock.invalid",
			"file":       "https://mock.invalid",
			"friend":     "https://mock.invalid",
			"chat":       "https://mock.invalid",
			"group":      "https://mock.invalid",
			"profile":    "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "biz-session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func bizJSONResponse(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Request:    req,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func drainBizSheet(t *testing.T, wg *sync.WaitGroup) {
	t.Helper()
	for range 8 {
		wg.Wait()
		if sheet == nil || sheet.pending == nil {
			break
		}
		sheet.poll()
	}
}

func confirmBizModal(t *testing.T) {
	t.Helper()
	if modalAction == nil {
		t.Fatalf("expected confirmation modal, got title=%q", modalTitle)
	}
	fn := modalAction
	modalTitle, modalText, modalAction = "", "", nil
	fn()
}

func makeBizTestPNG(t *testing.T, dir, name string, col color.RGBA) *attachment {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	att, err := inspectAttachment(p, true)
	if err != nil {
		t.Fatal(err)
	}
	return att
}

func TestAutoReplyDefaultsAndValidation(t *testing.T) {
	testSocialState(t)
	resetAutoReplyCache()

	now := time.Date(2026, 12, 18, 9, 15, 42, 0, time.FixedZone("ICT", 7*3600))
	def := newDefaultAutoReply(now)
	if def.Enable {
		t.Fatal("new auto-reply rule must default OFF")
	}
	if def.Scope != 0 {
		t.Fatalf("expected default scope 0, got %d", def.Scope)
	}
	if !reflect.DeepEqual(def.Recurrence, []string{dailyReply}) {
		t.Fatalf("unexpected default recurrence: %v", def.Recurrence)
	}
	wantStart := time.Date(2026, 12, 18, 9, 25, 0, 0, now.Location()).UnixMilli()
	wantEnd := time.Date(2026, 12, 18, 10, 15, 0, 0, now.Location()).UnixMilli()
	if def.StartTime != wantStart || def.EndTime != wantEnd {
		t.Fatalf("unexpected default window %d..%d, want %d..%d", def.StartTime, def.EndTime, wantStart, wantEnd)
	}

	// Empty / whitespace content rejected.
	r := def
	r.Content = "   \n\t  "
	if msg := validateAutoReply(&r); msg == "" {
		t.Fatal("accepted empty content")
	}

	// Over 2000 runes rejected; exact 2000 Vietnamese runes accepted.
	r.Content = strings.Repeat("ă", 2001)
	if msg := validateAutoReply(&r); msg == "" {
		t.Fatal("accepted >2000 runes")
	}
	r.Content = strings.Repeat("ă", 2000)
	if msg := validateAutoReply(&r); msg != "" {
		t.Fatalf("rejected 2000 Vietnamese runes: %s", msg)
	}

	// Scope 2 (Bạn bè cụ thể) requires >=1 UID; Scope 3 (Bạn bè ngoại trừ) allows 0 UIDs.
	r.Content = "Xin chào"
	r.Scope = 2
	r.UIDs = nil
	if msg := validateAutoReply(&r); msg == "" {
		t.Fatal("scope 2 must require at least one UID")
	}
	r.UIDs = []model.ID{"101", "102"}
	if msg := validateAutoReply(&r); msg != "" {
		t.Fatalf("valid scope 2 rejected: %s", msg)
	}
	r.Scope = 3
	r.UIDs = nil
	if msg := validateAutoReply(&r); msg != "" {
		t.Fatalf("scope 3 with 0 excluded friends must be valid: %s", msg)
	}

	// >50 UIDs rejected.
	r.UIDs = make([]model.ID, 51)
	for i := range r.UIDs {
		r.UIDs[i] = model.ID("100" + string(rune('0'+i%10)))
	}
	if msg := validateAutoReply(&r); msg == "" {
		t.Fatal("accepted >50 UIDs")
	}

	// Switching to scope 0 clears UIDs.
	r.Scope = 0
	if msg := validateAutoReply(&r); msg != "" || len(r.UIDs) != 0 {
		t.Fatalf("scope 0 should clear UIDs: msg=%q uids=%v", msg, r.UIDs)
	}
}

func TestAutoReplyOvernightTimeRanges(t *testing.T) {
	loc := time.FixedZone("ICT", 7*3600)

	// Case 1: 22:00 -> 07:00 anchored to yesterday local midnight (Zalo PC renewTsRange) ->
	// yesterday 22:00 to today 07:00 (exact 9h overnight span), immediately effective for RRULE:FREQ=DAILY.
	var a zalo.AutoReplyReq
	daytime := time.Date(2026, 12, 18, 10, 0, 0, 0, loc)
	if !replyWindowAt(&a, "22:00", "07:00", daytime) {
		t.Fatal("failed to parse overnight range 22:00 -> 07:00")
	}
	if a.EndTime <= a.StartTime {
		t.Fatalf("overnight EndTime must exceed StartTime: %d..%d", a.StartTime, a.EndTime)
	}
	if dur := time.Duration(a.EndTime-a.StartTime) * time.Millisecond; dur != 9*time.Hour {
		t.Fatalf("expected 9h overnight duration, got %v", dur)
	}
	if got := replyHoursIn(a, loc); got != "22:00 đến 07:00 (hôm sau)" {
		t.Fatalf("unexpected overnight label: %q", got)
	}
	if s := time.UnixMilli(a.StartTime).In(loc); s.Day() != 17 || s.Hour() != 22 {
		t.Fatalf("expected yesterday 22:00 anchor, got %v", s)
	}
	if e := time.UnixMilli(a.EndTime).In(loc); e.Day() != 18 || e.Hour() != 7 {
		t.Fatalf("expected today 07:00 end, got %v", e)
	}

	// Case 2: 22:00 -> 07:00 at 02:00 (currently inside overnight window after midnight).
	afterMidnight := time.Date(2026, 12, 18, 2, 0, 0, 0, loc)
	if !replyWindowAt(&a, "22:00", "07:00", afterMidnight) {
		t.Fatal("failed after-midnight overnight window")
	}
	if a.StartTime > afterMidnight.UnixMilli() || a.EndTime <= afterMidnight.UnixMilli() {
		t.Fatalf("expected active overnight window around 02:00, got %v..%v",
			time.UnixMilli(a.StartTime).In(loc), time.UnixMilli(a.EndTime).In(loc))
	}
	if dur := time.Duration(a.EndTime-a.StartTime) * time.Millisecond; dur != 9*time.Hour {
		t.Fatalf("expected 9h duration at 02:00, got %v", dur)
	}

	// Case 3: 22:00 -> 07:00 at 23:15 -> anchored yesterday 22:00 -> today 07:00 (exact 9h).
	lateNight := time.Date(2026, 12, 18, 23, 15, 0, 0, loc)
	if !replyWindowAt(&a, "22:00", "07:00", lateNight) {
		t.Fatal("failed late-night overnight window")
	}
	if dur := time.Duration(a.EndTime-a.StartTime) * time.Millisecond; dur != 9*time.Hour {
		t.Fatalf("expected 9h duration at 23:15, got %v", dur)
	}

	// Case 4: Zalo PC preset 18:00 -> 07:30 (13h30m).
	if !replyWindowAt(&a, "18:00", "07:30", daytime) {
		t.Fatal("failed preset 18:00 -> 07:30")
	}
	if dur := time.Duration(a.EndTime-a.StartTime) * time.Millisecond; dur != 13*time.Hour+30*time.Minute {
		t.Fatalf("expected 13h30m, got %v", dur)
	}
	if got := replyHoursIn(a, loc); got != "18:00 đến 07:30 (hôm sau)" {
		t.Fatalf("unexpected preset label: %q", got)
	}

	// Case 5: All day 00:00 -> 00:00 (24h).
	if !replyWindowAt(&a, "00:00", "00:00", daytime) {
		t.Fatal("failed all-day window")
	}
	if dur := time.Duration(a.EndTime-a.StartTime) * time.Millisecond; dur != 24*time.Hour {
		t.Fatalf("expected 24h for all-day, got %v", dur)
	}
	if got := replyHoursIn(a, loc); got != "Cả ngày" {
		t.Fatalf("expected Cả ngày, got %q", got)
	}

	// Case 6: Daytime range 12:00 -> 13:30 anchored yesterday 12:00..13:30 (1h30m).
	afternoon := time.Date(2026, 12, 18, 15, 0, 0, 0, loc)
	if !replyWindowAt(&a, "12:00", "13:30", afternoon) {
		t.Fatal("failed daytime window")
	}
	if s := time.UnixMilli(a.StartTime).In(loc); s.Day() != 17 || s.Hour() != 12 {
		t.Fatalf("expected yesterday 12:00 anchor, got %v", s)
	}
	if dur := time.Duration(a.EndTime-a.StartTime) * time.Millisecond; dur != 90*time.Minute {
		t.Fatalf("expected 1h30m daytime duration, got %v", dur)
	}
	if got := replyHoursIn(a, loc); got != "12:00 đến 13:30" {
		t.Fatalf("unexpected daytime label: %q", got)
	}

	// Case 7: Invalid time format rejected without mutating StartTime/EndTime.
	prevStart, prevEnd := a.StartTime, a.EndTime
	if replyWindowAt(&a, "25:99", "07:00", daytime) || a.StartTime != prevStart || a.EndTime != prevEnd {
		t.Fatal("invalid time mutated window")
	}
}

func TestAutoReplyPreserveComplexRecurrenceAndCRUD(t *testing.T) {
	testSocialState(t)
	resetAutoReplyCache()
	defer resetAutoReplyCache()

	const (
		origStart = int64(1734526800000)
		origEnd   = int64(1734562800000)
	)
	complexRec := []string{"RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR"}

	type capturedCall struct {
		path   string
		params map[string]any
	}
	var (
		mu       sync.Mutex
		calls    []capturedCall
		listResp = `{"error_code":0,"data":{"version":12,"item":[{"id":7,"content":"Lịch họp T2-T4-T6","enable":false,"startTime":1734526800000,"endTime":1734562800000,"scope":2,"uids":["101","102"],"recurrence":["RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR"]}]}}`
	)

	c := newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		p := bizRequestParams(t, r)
		mu.Lock()
		calls = append(calls, capturedCall{path: r.URL.Path, params: p})
		resp := listResp
		mu.Unlock()
		switch r.URL.Path {
		case "/api/autoreply/list":
			return bizJSONResponse(r, resp), nil
		case "/api/autoreply/update", "/api/autoreply/create", "/api/autoreply/delete":
			return bizJSONResponse(r, `{"error_code":0,"data":{"ok":true}}`), nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return bizJSONResponse(r, `{"error_code":-1}`), nil
		}
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c, wg: wg, hidden: knownHiddenState()}
	defer func() { online = nil; dismissSheet() }()

	// 1. Load rules from Zalo PC "item" key.
	autoReplies()
	drainBizSheet(t, wg)
	if sheet == nil || len(sheet.rows) != 2 {
		t.Fatalf("expected create row + 1 rule row, got %v", sheet)
	}
	if !strings.Contains(sheet.rows[1].detail, "Đang tắt") || !strings.Contains(sheet.rows[1].detail, "Lịch nâng cao") {
		t.Fatalf("unexpected rule subtitle: %q", sheet.rows[1].detail)
	}

	// 2. Quick toggle ON preserves complex recurrence, timestamps, content, scope, and UIDs.
	sheetPick(t, "Lịch họp T2-T4-T6")
	sheetPick(t, "Bật trả lời tự động ngay")
	confirmBizModal(t)
	drainBizSheet(t, wg)

	mu.Lock()
	var togglePayload map[string]any
	for _, call := range calls {
		if call.path == "/api/autoreply/update" {
			togglePayload = call.params
			break
		}
	}
	mu.Unlock()
	if togglePayload == nil {
		t.Fatal("expected /api/autoreply/update for toggle")
	}
	if togglePayload["enable"] != true || togglePayload["content"] != "Lịch họp T2-T4-T6" {
		t.Fatalf("toggle payload mismatch: %+v", togglePayload)
	}
	if int64(togglePayload["startTime"].(float64)) != origStart || int64(togglePayload["endTime"].(float64)) != origEnd {
		t.Fatalf("toggle altered timestamps: %+v", togglePayload)
	}
	if !reflect.DeepEqual(togglePayload["recurrence"], []any{"RRULE:FREQ=WEEKLY;BYDAY=MO,WE,FR"}) {
		t.Fatalf("toggle lost complex recurrence: %+v", togglePayload["recurrence"])
	}
	if !reflect.DeepEqual(togglePayload["uids"], []any{"101", "102"}) {
		t.Fatalf("toggle lost uids: %+v", togglePayload["uids"])
	}

	// 3. Edit ONLY content -> preserves complex recurrence and server timestamps!
	sheetPick(t, "Lịch họp T2-T4-T6")
	sheetPick(t, "Nội dung tin")
	sheet.input = "Đang họp định kỳ T2-T4-T6"
	sheet.commit()
	sheet.commit() // Click "Lưu"
	confirmBizModal(t)
	drainBizSheet(t, wg)

	mu.Lock()
	var editPayload map[string]any
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].path == "/api/autoreply/update" {
			editPayload = calls[i].params
			break
		}
	}
	mu.Unlock()
	if editPayload["content"] != "Đang họp định kỳ T2-T4-T6" {
		t.Fatalf("expected updated content, got %+v", editPayload)
	}
	if !reflect.DeepEqual(editPayload["recurrence"], []any{complexRec[0]}) {
		t.Fatalf("text-only edit destroyed complex recurrence: %+v", editPayload["recurrence"])
	}
	if int64(editPayload["startTime"].(float64)) != origStart || int64(editPayload["endTime"].(float64)) != origEnd {
		t.Fatalf("text-only edit altered timestamps: %+v", editPayload)
	}

	// 4. Create new rule with overnight range 22:00 -> 07:00; verify defaults OFF!
	sheetPick(t, "Tạo mới tin trả lời tự động")
	sheetPick(t, "Nội dung tin")
	sheet.input = "Ngoài giờ làm việc"
	sheet.commit()
	// Open time picker -> Tùy chọn -> 22:00 -> 07:00
	var timeRowIdx = -1
	for i, r := range sheet.rows {
		if r.icon == "outline-clock" {
			timeRowIdx = i
			break
		}
	}
	if timeRowIdx < 0 {
		t.Fatal("missing time range row")
	}
	sheet.selectAt(timeRowIdx)
	sheetPick(t, "Tùy chọn")
	sheet.input = "22:00"
	sheet.commit()
	sheet.input = "07:00"
	sheet.commit()
	sheet.commit() // Save new rule (Enable was never toggled, so MUST be false!)
	confirmBizModal(t)
	drainBizSheet(t, wg)

	mu.Lock()
	var createPayload map[string]any
	for _, call := range calls {
		if call.path == "/api/autoreply/create" {
			createPayload = call.params
			break
		}
	}
	mu.Unlock()
	if createPayload == nil {
		t.Fatal("expected /api/autoreply/create call")
	}
	if createPayload["enable"] != false {
		t.Fatalf("newly created rule MUST default OFF, got enable=%v", createPayload["enable"])
	}
	startMS := int64(createPayload["startTime"].(float64))
	endMS := int64(createPayload["endTime"].(float64))
	if endMS-startMS != int64(9*time.Hour/time.Millisecond) {
		t.Fatalf("expected 9h overnight span on create, got %dms", endMS-startMS)
	}

	// 5. Delete rule -> /api/autoreply/delete with id=7.
	sheetPick(t, "Lịch họp T2-T4-T6")
	sheetPick(t, "Xóa tin trả lời tự động")
	confirmBizModal(t)
	drainBizSheet(t, wg)

	mu.Lock()
	var deletePayload map[string]any
	for _, call := range calls {
		if call.path == "/api/autoreply/delete" {
			deletePayload = call.params
			break
		}
	}
	mu.Unlock()
	if deletePayload == nil || int(deletePayload["id"].(float64)) != 7 {
		t.Fatalf("expected /api/autoreply/delete id=7, got %+v", deletePayload)
	}
}

func TestAutoReplySyncAcrossRestartAndIsolation(t *testing.T) {
	testSocialState(t)
	resetAutoReplyCache()
	defer resetAutoReplyCache()

	root := t.TempDir()
	arch777, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}

	const secretRuleText = "Trả lời bí mật tài khoản 777"
	failList := false
	emptyList := false
	c777 := newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/autoreply/list" {
			return bizJSONResponse(r, `{"error_code":-1}`), nil
		}
		if failList {
			return nil, errors.New("dial tcp: connection refused")
		}
		if emptyList {
			return bizJSONResponse(r, `{"error_code":0,"data":{"version":14,"item":[]}}`), nil
		}
		return bizJSONResponse(r, `{"error_code":0,"data":{"version":13,"item":[{"id":9,"content":"`+secretRuleText+`","enable":true,"startTime":1734526800000,"endTime":1734562800000,"scope":0,"uids":[],"recurrence":["RRULE:FREQ=DAILY;"]}]}}`), nil
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c777, wg: wg, archive: arch777, hidden: knownHiddenState()}
	defer func() { online = nil; dismissSheet() }()

	// Initial sync persists sealed snapshot in archive.
	autoReplies()
	drainBizSheet(t, wg)
	if len(sheet.rows) != 2 || sheet.rows[1].title != secretRuleText {
		t.Fatalf("expected synced rule, got %+v", sheet.rows)
	}
	var rawEnc []byte
	if err := arch777.db.QueryRow("SELECT v FROM preferences WHERE k=?", autoReplyPrefKey).Scan(&rawEnc); err != nil {
		t.Fatalf("missing encrypted auto-reply cache: %v", err)
	}
	if bytes.Contains(rawEnc, []byte(secretRuleText)) {
		t.Fatal("auto-reply rule stored unencrypted in archive")
	}

	// Simulate full restart: clear memory cache, close and reopen archive.
	dismissSheet()
	resetAutoReplyCache()
	if err := arch777.close(); err != nil {
		t.Fatal(err)
	}
	arch777, err = openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch777.close()

	// Network fails on restart: cached rule MUST remain visible and NEVER be wiped!
	failList = true
	online = &network{ctx: t.Context(), c: c777, wg: wg, archive: arch777, hidden: knownHiddenState()}
	autoReplies()
	drainBizSheet(t, wg)
	if len(sheet.rows) != 2 || sheet.rows[1].title != secretRuleText {
		t.Fatalf("cached rule lost across restart/network error: %+v", sheet.rows)
	}
	if !strings.Contains(sheet.status, "Không có kết nối") {
		t.Fatalf("expected clean network error status, got %q", sheet.status)
	}

	// Account isolation: switching to account 888 must NOT see account 777's rules.
	arch888, err := openArchive(root, "888")
	if err != nil {
		t.Fatal(err)
	}
	defer arch888.close()
	c888 := newBizTestClient(t, "888", func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	})
	online = &network{ctx: t.Context(), c: c888, wg: wg, archive: arch888, hidden: knownHiddenState()}
	if snap, ok := loadCachedAutoReplies(); ok || len(snap.Rules) != 0 {
		t.Fatalf("cross-account auto-reply leak: %+v", snap)
	}

	// Authoritative empty list from server replaces cached rules cleanly.
	failList = false
	emptyList = true
	online = &network{ctx: t.Context(), c: c777, wg: wg, archive: arch777, hidden: knownHiddenState()}
	autoReplies()
	drainBizSheet(t, wg)
	if len(sheet.rows) != 2 || sheet.rows[1].title != "Chưa có tin trả lời tự động nào." {
		t.Fatalf("expected empty state after authoritative empty response, got %+v", sheet.rows)
	}
}

func TestCatalogPaginationAndCRUD(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 1)

	if _, msg := validateCatalogName("   "); msg == "" {
		t.Fatal("accepted blank catalog name")
	}
	if _, msg := validateCatalogName(strings.Repeat("a", catalogNameMaxLen+1)); msg == "" {
		t.Fatal("accepted >36 rune catalog name")
	}

	var (
		mu                 sync.Mutex
		catalogPagesSeen   []int
		productCursorsSeen []string
		createdCatalog     string
		renamedCatalog     map[string]any
		deletedCatalogID   string
		multiDeleted       map[string]any
		registered         bool
		repeatCursorMode   bool
	)

	c := newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		p := bizRequestParams(t, r)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/prodcatalog/catalog/list":
			page := int(p["page"].(float64))
			catalogPagesSeen = append(catalogPagesSeen, page)
			if page == 0 {
				// Include duplicate cat1 to verify deduplication.
				return bizJSONResponse(r, `{"error_code":0,"data":{"has_more":true,"items":[{"catalog_id":"cat1","catalog_name":"Thời trang","totalProduct":3,"path":"c/fashion"},{"catalog_id":"cat1","catalog_name":"Thời trang trùng","totalProduct":3},{"catalog_id":"cat2","catalog_name":"Phụ kiện","totalItem":1}]}}`), nil
			}
			return bizJSONResponse(r, `{"error_code":0,"data":{"has_more":false,"items":[{"catalog_id":"cat3","catalog_name":"Giày dép","totalProduct":5}]}}`), nil
		case "/api/prodcatalog/catalog/create":
			createdCatalog, _ = p["catalog_name"].(string)
			return bizJSONResponse(r, `{"error_code":0,"data":{"item":{"catalog_id":"cat9","catalog_name":"`+createdCatalog+`"}}}`), nil
		case "/api/prodcatalog/catalog/update":
			renamedCatalog = p
			return bizJSONResponse(r, `{"error_code":0,"data":{"ok":true}}`), nil
		case "/api/prodcatalog/catalog/delete":
			deletedCatalogID, _ = p["catalog_id"].(string)
			return bizJSONResponse(r, `{"error_code":0,"data":{"ok":true}}`), nil
		case "/api/prodcatalog/catalog/register":
			registered = true
			return bizJSONResponse(r, `{"error_code":0,"data":{"enable":1}}`), nil
		case "/api/prodcatalog/product/list":
			cursor, _ := p["last_product_id"].(string)
			productCursorsSeen = append(productCursorsSeen, cursor)
			if cursor == "-1" {
				return bizJSONResponse(r, `{"error_code":0,"data":{"has_more":true,"items":[{"product_id":"1001","product_name":"Áo cũ","price":"100000","currency_unit":"₫"},{"product_id":"1002","product_name":"Áo mới","price":"250000","currency_unit":"₫"}]}}`), nil
			}
			if repeatCursorMode {
				return bizJSONResponse(r, `{"error_code":0,"data":{"has_more":true,"items":[{"product_id":"1001","product_name":"Lặp cursor","price":"100000"}]}}`), nil
			}
			return bizJSONResponse(r, `{"error_code":0,"data":{"has_more":false,"items":[{"product_id":"999","product_name":"Áo trang 2","price":"","currency_unit":"₫"}]}}`), nil
		case "/api/prodcatalog/product/mdelete":
			multiDeleted = p
			return bizJSONResponse(r, `{"error_code":0,"data":{"ok":true}}`), nil
		default:
			t.Errorf("unexpected catalog route %s", r.URL.Path)
			return bizJSONResponse(r, `{"error_code":-1}`), nil
		}
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c, wg: wg, hidden: knownHiddenState()}
	defer func() { online = nil; dismissSheet() }()

	// 1. Paginated catalog list: Page 0 -> deduplicated 2 items + Trang sau -> Page 1 -> Trang trước.
	catalogHome()
	drainBizSheet(t, wg)
	var titles []string
	for _, r := range sheet.rows {
		titles = append(titles, r.title)
	}
	if !reflect.DeepEqual(titles, []string{"Tạo danh mục", "Thời trang", "Phụ kiện", "Trang sau"}) {
		t.Fatalf("unexpected page 0 catalog rows: %v", titles)
	}
	if sheet.rows[1].detail != "3 sản phẩm" {
		t.Fatalf("expected totalProduct subtitle '3 sản phẩm', got %q", sheet.rows[1].detail)
	}

	sheetPick(t, "Trang sau")
	drainBizSheet(t, wg)
	if sheet.rows[2].title != "Giày dép" {
		t.Fatalf("expected page 1 catalog 'Giày dép', got %+v", sheet.rows)
	}
	sheetPick(t, "Trang trước")
	drainBizSheet(t, wg)
	if !reflect.DeepEqual(catalogPagesSeen, []int{0, 1, 0}) {
		t.Fatalf("unexpected catalog page sequence: %v", catalogPagesSeen)
	}

	// 2. Create catalog.
	sheetPick(t, "Tạo danh mục")
	sheet.input = "Bộ sưu tập mới"
	sheet.commit()
	confirmBizModal(t)
	drainBizSheet(t, wg)
	if createdCatalog != "Bộ sưu tập mới" {
		t.Fatalf("create catalog mismatch: %q", createdCatalog)
	}

	// 3. Open catalog -> product pagination (newest-first, cursor 1001, Trang trước back to -1).
	sheetPick(t, "Thời trang")
	drainBizSheet(t, wg)
	// Newest-first: Áo mới (250.000 ₫) before Áo cũ (100.000 ₫).
	foundNew, foundOld := -1, -1
	for i, r := range sheet.rows {
		if r.title == "Áo mới" {
			foundNew = i
			if r.detail != "250.000 ₫" {
				t.Fatalf("expected dot-formatted price 250.000 ₫, got %q", r.detail)
			}
		}
		if r.title == "Áo cũ" {
			foundOld = i
		}
	}
	if foundNew < 0 || foundOld < 0 || foundNew >= foundOld {
		t.Fatalf("expected newest-first order, new=%d old=%d rows=%+v", foundNew, foundOld, sheet.rows)
	}

	sheetPick(t, "Xem thêm sản phẩm")
	drainBizSheet(t, wg)
	foundP2 := false
	for _, r := range sheet.rows {
		if r.title == "Áo trang 2" && r.detail == "Liên hệ" {
			foundP2 = true
		}
	}
	if !foundP2 {
		t.Fatalf("missing page 2 product with Liên hệ price: %+v", sheet.rows)
	}
	sheetPick(t, "Trang trước")
	drainBizSheet(t, wg)
	if !reflect.DeepEqual(productCursorsSeen, []string{"-1", "1001", "-1"}) {
		t.Fatalf("unexpected product cursors: %v", productCursorsSeen)
	}

	// Cursor loop guard when server repeats cursor 1001 on page 1.
	repeatCursorMode = true
	sheetPick(t, "Xem thêm sản phẩm")
	drainBizSheet(t, wg)
	if sheet.status != "Không xác định được trang tiếp theo" {
		t.Fatalf("expected cursor loop guard status, got %q", sheet.status)
	}
	repeatCursorMode = false
	sheetPick(t, "Trang đầu")
	drainBizSheet(t, wg)

	// 4. Multi-delete products (/api/prodcatalog/product/mdelete).
	sheetPick(t, "Chọn xóa nhiều sản phẩm")
	sheetPick(t, "Áo mới")
	sheetPick(t, "Áo cũ")
	sheet.commit()
	confirmBizModal(t)
	drainBizSheet(t, wg)
	if multiDeleted == nil || multiDeleted["catalog_id"] != "cat1" || !reflect.DeepEqual(multiDeleted["product_ids"], []any{"1002", "1001"}) {
		t.Fatalf("unexpected multi-delete payload: %+v", multiDeleted)
	}

	// 5. Rename & Delete catalog.
	sheetPick(t, "Đổi tên danh mục")
	sheet.input = "Thời trang 2026"
	sheet.commit()
	confirmBizModal(t)
	drainBizSheet(t, wg)
	if renamedCatalog == nil || renamedCatalog["catalog_id"] != "cat1" || renamedCatalog["catalog_name"] != "Thời trang 2026" {
		t.Fatalf("unexpected rename payload: %+v", renamedCatalog)
	}

	sheetPick(t, "Thời trang")
	drainBizSheet(t, wg)
	sheetPick(t, "Xóa danh mục")
	confirmBizModal(t)
	drainBizSheet(t, wg)
	if deletedCatalogID != "cat1" {
		t.Fatalf("unexpected deleted catalog: %q", deletedCatalogID)
	}

	// 6. Direct RegisterCatalog call.
	if _, err := c.Catalog.RegisterCatalog(t.Context()); err != nil || !registered {
		t.Fatalf("register catalog failed: err=%v registered=%v", err, registered)
	}
}

func TestCatalogProductCRUDPhotoUploadAndReorder(t *testing.T) {
	testSocialState(t)
	dir := t.TempDir()
	pngA := makeBizTestPNG(t, dir, "front.png", color.RGBA{255, 0, 0, 255})
	pngB := makeBizTestPNG(t, dir, "back.png", color.RGBA{0, 0, 255, 255})

	// Test nested urlRes.fileAsync.normalUrl extraction AND flat normalUrl extraction.
	if got := extractUploadedPhotoURL(json.RawMessage(`{"urlRes":{"fileAsync":{"normalUrl":"https://cdn.zadn.vn/nested.jpg"}}}`)); got != "https://cdn.zadn.vn/nested.jpg" {
		t.Fatalf("failed nested photo URL extraction: %q", got)
	}
	if got := extractUploadedPhotoURL(json.RawMessage(`{"normalUrl":"https://cdn.zadn.vn/flat.jpg"}`)); got != "https://cdn.zadn.vn/flat.jpg" {
		t.Fatalf("failed flat photo URL extraction: %q", got)
	}

	// Test validation rules on productDraft.
	draft := &productDraft{req: zalo.ProductReq{CatalogID: "cat1", ProductName: "   "}}
	if msg := draft.validate(); msg == "" {
		t.Fatal("accepted blank product name")
	}
	draft.req.ProductName = "Áo khoác gió"
	draft.req.Price = "150k"
	if msg := draft.validate(); msg == "" {
		t.Fatal("accepted non-digit price")
	}
	draft.req.Price = "1000000000" // >9 digits (Zalo PC limit_price_num=9)
	if msg := draft.validate(); msg == "" {
		t.Fatal("accepted >9 digit price")
	}
	draft.req.Price = "450000"
	draft.req.CurrencyUnit = "USD"
	draft.req.Description = strings.Repeat("m", productDescMaxLen+1)
	if msg := draft.validate(); msg == "" {
		t.Fatal("accepted over-limit description")
	}
	draft.req.Description = "Chống nước, nhẹ"
	if msg := draft.validate(); msg == "" {
		t.Fatal("accepted product with 0 photos")
	}

	// Add 1 existing remote photo + 2 local PNGs and reorder them:
	// Initial: [remote0, pngA, pngB]
	// Move pngB to front (cover): [pngB, remote0, pngA]
	// Move pngA up by 1: [pngB, pngA, remote0]
	if err := draft.addPhoto(catalogPicture{link: "https://cdn.zadn.vn/existing.jpg"}); err != nil {
		t.Fatal(err)
	}
	if err := draft.addPhoto(catalogPicture{file: pngA}); err != nil {
		t.Fatal(err)
	}
	if err := draft.addPhoto(catalogPicture{file: pngB}); err != nil {
		t.Fatal(err)
	}
	if !draft.movePhotoToFront(2) {
		t.Fatal("movePhotoToFront failed")
	}
	if !draft.movePhoto(2, 1) {
		t.Fatal("movePhoto failed")
	}
	if msg := draft.validate(); msg != "" {
		t.Fatalf("valid product rejected: %s", msg)
	}

	var (
		mu             sync.Mutex
		uploadNames    []string
		createdPayload map[string]any
		updatedPayload map[string]any
		failUpload     bool
	)

	c := newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/product/upload/photo":
			if failUpload {
				return bizJSONResponse(r, `{"error_code":825,"error_message":"upload permission denied"}`), nil
			}
			_, hdr, err := r.FormFile("chunkContent")
			if err != nil {
				t.Errorf("missing chunkContent: %v", err)
				return bizJSONResponse(r, `{"error_code":-1}`), nil
			}
			uploadNames = append(uploadNames, hdr.Filename)
			if hdr.Filename == "back.png" {
				// Return nested Zalo PC structure for back.png.
				return bizJSONResponse(r, `{"error_code":0,"data":{"urlRes":{"fileAsync":{"normalUrl":"https://cdn.zadn.vn/back.jpg"}}}}`), nil
			}
			return bizJSONResponse(r, `{"error_code":0,"data":{"normalUrl":"https://cdn.zadn.vn/front.jpg"}}`), nil
		case "/api/prodcatalog/product/create":
			createdPayload = bizRequestParams(t, r)
			return bizJSONResponse(r, `{"error_code":0,"data":{"item":{"product_id":"p99"}}}`), nil
		case "/api/prodcatalog/product/update":
			updatedPayload = bizRequestParams(t, r)
			return bizJSONResponse(r, `{"error_code":0,"data":{"ok":true}}`), nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return bizJSONResponse(r, `{"error_code":-1}`), nil
		}
	})

	// 1. Upload failure must abort BEFORE calling CreateProduct!
	failUpload = true
	if err := draft.uploadAndSave(t.Context(), c); err == nil {
		t.Fatal("expected upload failure error")
	}
	if createdPayload != nil {
		t.Fatal("CreateProduct was called despite photo upload failure")
	}

	// 2. Successful create preserves EXACT reordered photo array [back.jpg, front.jpg, existing.jpg] + currency USD!
	failUpload = false
	if err := draft.uploadAndSave(t.Context(), c); err != nil {
		t.Fatalf("create product failed: %v", err)
	}
	if !reflect.DeepEqual(uploadNames, []string{"back.png", "front.png"}) {
		t.Fatalf("expected uploads in reordered sequence, got %v", uploadNames)
	}
	if createdPayload == nil {
		t.Fatal("missing CreateProduct call")
	}
	if createdPayload["product_name"] != "Áo khoác gió" || createdPayload["price"] != "450000" || createdPayload["currency_unit"] != "USD" {
		t.Fatalf("unexpected create payload fields: %+v", createdPayload)
	}
	wantPhotos := []any{"https://cdn.zadn.vn/back.jpg", "https://cdn.zadn.vn/front.jpg", "https://cdn.zadn.vn/existing.jpg"}
	if !reflect.DeepEqual(createdPayload["product_photos"], wantPhotos) {
		t.Fatalf("reordered product_photos mismatch: got %v want %v", createdPayload["product_photos"], wantPhotos)
	}

	// 3. Edit product: remove middle photo and update -> UpdateProduct receives [back.jpg, existing.jpg].
	editDraft := &productDraft{
		req: zalo.ProductReq{
			ProductID:    "p99",
			CatalogID:    "cat1",
			ProductName:  "Áo khoác gió V2",
			Price:        "390000",
			CurrencyUnit: "₫",
			Description:  "Giảm giá",
			CreateTime:   1734526800000,
		},
		photos: []catalogPicture{
			{link: "https://cdn.zadn.vn/back.jpg"},
			{link: "https://cdn.zadn.vn/front.jpg"},
			{link: "https://cdn.zadn.vn/existing.jpg"},
		},
	}
	if !editDraft.removePhoto(1) {
		t.Fatal("removePhoto failed")
	}
	if err := editDraft.uploadAndSave(t.Context(), c); err != nil {
		t.Fatalf("update product failed: %v", err)
	}
	if updatedPayload == nil || updatedPayload["product_id"] != "p99" || updatedPayload["currency_unit"] != "₫" {
		t.Fatalf("unexpected update payload: %+v", updatedPayload)
	}
	wantUpdatedPhotos := []any{"https://cdn.zadn.vn/back.jpg", "https://cdn.zadn.vn/existing.jpg"}
	if !reflect.DeepEqual(updatedPayload["product_photos"], wantUpdatedPhotos) {
		t.Fatalf("updated photos mismatch: %v", updatedPayload["product_photos"])
	}
}

func TestCatalogSendProductCardHookToChat(t *testing.T) {
	testSocialState(t)

	root := t.TempDir()
	arch, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}
	archClosed := false
	defer func() {
		if !archClosed {
			_ = arch.close()
		}
	}()
	store := inbox.NewPrivate()
	store.SetSink(arch)
	defer store.Close()
	live = true
	store.DescribeWithAvatar("u42", "Khách hàng Lan", 0, "")
	store.Describe("88", "Nhóm đơn hàng", 5)
	installGroups(store, 2)

	var (
		mu             sync.Mutex
		sentDirect     map[string]any
		sentGroup      map[string]any
		failSend       bool
		viewMissingErr bool
	)

	c := newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		// The common outbox also publishes presence on a confirmed send.
		if r.URL.Path == "/api/social/profile/ping" {
			return bizJSONResponse(r, `{"error_code":0,"data":{}}`), nil
		}
		p := bizRequestParams(t, r)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/message/link":
			if failSend {
				return bizJSONResponse(r, `{"error_code":403,"error_message":"forbidden"}`), nil
			}
			sentDirect = p
			return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"9007199254740995","clientId":"111"}}`), nil
		case "/api/group/sendlink":
			if failSend {
				return bizJSONResponse(r, `{"error_code":804,"error_message":"group locked"}`), nil
			}
			sentGroup = p
			return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"9007199254740996","clientId":"112"}}`), nil
		case "/api/prodcatalog/product/view":
			if viewMissingErr {
				return bizJSONResponse(r, `{"error_code":404,"error_message":"not found"}`), nil
			}
			return bizJSONResponse(r, `{"error_code":0,"data":{"product":{"product_id":"p500","catalog_id":"cat1","product_name":"Cà phê rang mộc","price":"185000","currency_unit":"₫","description":"Đậm vị Tây Nguyên","product_photos":["https://cdn.zadn.vn/coffee1.jpg","https://cdn.zadn.vn/coffee2.jpg"],"create_time":1734526800000,"path":"p/coffee-500"}}}`), nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return bizJSONResponse(r, `{"error_code":-1}`), nil
		}
	})

	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c, wg: wg, archive: arch, hidden: knownHiddenState()}
	defer func() { online = nil; dismissSheet() }()

	prod := zalo.ProductReq{
		ProductID:    "p500",
		CatalogID:    "cat1",
		ProductName:  "Cà phê rang mộc",
		Price:        "185000",
		CurrencyUnit: "₫",
		Description:  "Đậm vị Tây Nguyên",
		Photos:       []string{"https://cdn.zadn.vn/coffee1.jpg", "https://cdn.zadn.vn/coffee2.jpg"},
	}

	// 1. Send failure must NOT echo fake message to inbox!
	failSend = true
	if _, err := sendProductCard(t.Context(), c, store, groups.rows[0], prod, "p/coffee-500"); err == nil {
		t.Fatal("expected send failure")
	}
	if page, _, _ := store.Page(0, -1, 10); len(page) != 0 {
		t.Fatalf("failed send echoed fake message: %+v", page)
	}
	failSend = false

	// 2. Send product card to 1-1 direct chat via UI flow (viewProduct -> Gửi đến bạn bè -> Khách hàng Lan -> confirm).
	viewProduct(catalogItem{id: "cat1", name: "Đồ uống"}, "p500", nil, nil)
	drainBizSheet(t, wg)
	sheetPick(t, "Gửi đến bạn bè")
	online.requests = make(chan operation, 1)
	picker := requireForwardDialog(t)
	picker.toggle("u42")
	if sentDirect != nil || len(online.requests) != 0 {
		t.Fatal("product sent before confirmation")
	}
	picker.confirm()
	if len(online.requests) != 1 {
		t.Fatalf("missing product operation: %s", sheet.status)
	}
	op := <-online.requests
	id, sendErr := perform(t.Context(), c, &op)
	if sendErr != nil {
		t.Fatal(sendErr)
	}
	online.handleFinished(result{op: op, id: id}, false, inbox.Row{})
	sheet.poll()
	if sheet != nil {
		t.Fatalf("product share still open: %s", sheet.status)
	}

	if sentDirect == nil {
		t.Fatal("expected /api/message/link call for direct product card")
	}
	if sentDirect["href"] != "https://catalog.zalo.me/p/coffee-500" || sentDirect["title"] != "Cà phê rang mộc" || sentDirect["thumb"] != "https://cdn.zadn.vn/coffee1.jpg" {
		t.Fatalf("direct product card wire mismatch: %+v", sentDirect)
	}
	var media map[string]any
	if err := json.Unmarshal([]byte(sentDirect["media"].(string)), &media); err != nil {
		t.Fatalf("bad product media json: %v", err)
	}
	if media["catalog_id"] != "cat1" || media["product_id"] != "p500" || media["price"] != "185000" || media["currency_unit"] != "₫" {
		t.Fatalf("missing product card metadata in wire media: %+v", media)
	}

	// Verify echoed F-049 product card in store!
	page, _, err := store.Page(0, -1, 10)
	if err != nil || len(page) != 1 {
		t.Fatalf("expected 1 echoed product card in direct chat, got %d err=%v", len(page), err)
	}
	card := page[0].Card()
	if card.Type != inbox.MsgTypeProduct || card.Product == nil {
		t.Fatalf("echoed message did not parse as MsgTypeProduct: %+v", card)
	}
	if card.Product.CatalogID != "cat1" || card.Product.ProductID != "p500" || card.Product.Title != "Cà phê rang mộc" || card.Product.Price != "185000" || card.Product.Currency != "₫" || len(card.Product.Photos) != 2 || card.Product.URL != "https://catalog.zalo.me/p/coffee-500" {
		t.Fatalf("F-049 product card fields mismatch: %+v", card.Product)
	}

	// 3. Send product card to group chat.
	if _, err := sendProductCard(t.Context(), c, store, groups.rows[1], prod, ""); err != nil {
		t.Fatalf("group product card send failed: %v", err)
	}
	if sentGroup == nil || sentGroup["grid"] != "88" || sentGroup["href"] != "https://catalog.zalo.me/?pid=p500" {
		t.Fatalf("group product card wire mismatch: %+v", sentGroup)
	}

	// 4. Simulate authoritative server delivery superseding provisional echo (1 logical message = 1 row)
	// and verify F-049 product card persists cleanly across encrypted archive restart!
	store.Add(event.GroupMessage{
		GroupID: "u42",
		IsSelf:  true,
		Message: buildProductCardMessage("9007199254740995", "111", "777", prod, "https://catalog.zalo.me/p/coffee-500", time.Now().UnixMilli()),
	})
	if pageAfter, _, err := store.Page(0, -1, 10); err != nil || len(pageAfter) != 1 || pageAfter[0].Transient {
		t.Fatalf("expected 1 persisted non-transient product card after server delivery, got len=%d err=%v", len(pageAfter), err)
	}
	archClosed = true
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	arch2, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	restored, err := arch2.page(t.Context(), "u42", inbox.Message{})
	if err != nil || len(restored) != 1 {
		t.Fatalf("failed to restore product card from archive: len=%d err=%v", len(restored), err)
	}
	rc := restored[0].Card()
	if rc.Type != inbox.MsgTypeProduct || rc.Product == nil || rc.Product.ProductID != "p500" || rc.Product.Price != "185000" || len(rc.Product.Photos) != 2 {
		t.Fatalf("restored product card lost fields: %+v", rc)
	}

	// 5. F-049 hook openProductCardFromChat -> docked rpProductDetail: online fetch AND 404 fallback!
	online.archive = arch2
	resetRightPanel()
	openProductCardFromChat("cat1", "p500", rc.Product)
	wg.Wait()
	catalogWorkspacePoll()
	if !infoOpen || rightPanel.current() != rpProductDetail || rightPanel.productDetail == nil || rightPanel.productDetail.req.ProductName != "Cà phê rang mộc" {
		t.Fatalf("openProductCardFromChat online failed: infoOpen=%v screen=%v detail=%+v", infoOpen, rightPanel.current(), rightPanel.productDetail)
	}

	// Fallback when server returns 404/deleted preserves embedded fallback in rpProductDetail & reports notice.
	viewMissingErr = true
	toast = ""
	openProductCardFromChat("cat1", "p500", rc.Product)
	wg.Wait()
	catalogWorkspacePoll()
	if rightPanel.current() != rpProductDetail || rightPanel.productDetail == nil || rightPanel.productDetail.req.ProductName != "Cà phê rang mộc" || toast == "" {
		t.Fatalf("openProductCardFromChat fallback failed: screen=%v detail=%+v toast=%q", rightPanel.current(), rightPanel.productDetail, toast)
	}
	resetRightPanel()
}

func TestBusinessPermissionAndErrorHandling(t *testing.T) {
	testSocialState(t)
	resetAutoReplyCache()
	defer resetAutoReplyCache()

	// 1. Unit check error classification.
	perm825 := &zalo.APIError{ServiceCode: 12031, ErrorCode: 825, Message: "feature unavailable"}
	perm403 := &zalo.APIError{ServiceCode: 12038, ErrorCode: 403, Message: "permission denied"}
	quotaRules := &zalo.APIError{ServiceCode: 12049, ErrorCode: 1001, Message: "reached max rules"}
	quotaActive := &zalo.APIError{ServiceCode: 12050, ErrorCode: 1002, Message: "reached max active rules"}
	rateErr := &zalo.APIError{ServiceCode: 12038, ErrorCode: zalo.CodeRetryLater, Message: "slow down"}
	netErr := errors.New("dial tcp: connection refused")

	if !isBusinessPermissionError(perm825) || !isBusinessPermissionError(perm403) || isBusinessPermissionError(netErr) {
		t.Fatal("permission error classification mismatch")
	}
	if !strings.Contains(businessErrorMessage(perm825, ""), "Business") {
		t.Fatalf("expected Business hint for 825, got %q", businessErrorMessage(perm825, ""))
	}
	if !strings.Contains(businessErrorMessage(perm403, ""), "Zalo Business") {
		t.Fatalf("expected Business permission message for 403, got %q", businessErrorMessage(perm403, ""))
	}
	if !strings.Contains(businessErrorMessage(quotaRules, ""), "tối đa") {
		t.Fatalf("expected max rules message, got %q", businessErrorMessage(quotaRules, ""))
	}
	if !strings.Contains(businessErrorMessage(quotaActive, ""), "hoạt động tối đa") {
		t.Fatalf("expected max active rules message, got %q", businessErrorMessage(quotaActive, ""))
	}
	if !strings.Contains(businessErrorMessage(rateErr, ""), "quá nhanh") {
		t.Fatalf("expected rate limit message, got %q", businessErrorMessage(rateErr, ""))
	}
	if !strings.Contains(businessErrorMessage(zalo.ErrSessionExpired, ""), "hết hạn") {
		t.Fatalf("expected session expired message, got %q", businessErrorMessage(zalo.ErrSessionExpired, ""))
	}
	if !strings.Contains(businessErrorMessage(netErr, ""), "Không có kết nối") {
		t.Fatalf("expected network error message, got %q", businessErrorMessage(netErr, ""))
	}

	// 2. Catalog list returns permission 825 -> MUST show clean error + offer RegisterCatalog, NEVER false empty state!
	registerCalled := false
	c := newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/prodcatalog/catalog/list":
			return bizJSONResponse(r, `{"error_code":825,"error_message":"business catalog not registered"}`), nil
		case "/api/prodcatalog/catalog/register":
			registerCalled = true
			return bizJSONResponse(r, `{"error_code":825,"error_message":"upgrade required"}`), nil
		case "/api/autoreply/create":
			return bizJSONResponse(r, `{"error_code":403,"error_message":"business account required"}`), nil
		default:
			return bizJSONResponse(r, `{"error_code":0,"data":{}}`), nil
		}
	})
	wg := &sync.WaitGroup{}
	online = &network{ctx: t.Context(), c: c, wg: wg, hidden: knownHiddenState()}
	defer func() { online = nil; dismissSheet() }()

	catalogHome()
	drainBizSheet(t, wg)
	if !strings.Contains(sheet.status, "Business") {
		t.Fatalf("expected clean permission error status on catalogPage, got %q", sheet.status)
	}
	for _, r := range sheet.rows {
		if r.title == "Chưa có danh mục" {
			t.Fatal("must NOT show empty-catalog placeholder on permission error")
		}
	}
	// Clicking "Kích hoạt Danh mục sản phẩm" calls /api/prodcatalog/catalog/register and keeps clean error on 825.
	sheetPick(t, "Kích hoạt Danh mục sản phẩm")
	confirmBizModal(t)
	drainBizSheet(t, wg)
	if !registerCalled || sheet == nil || !strings.Contains(sheet.status, "Business") {
		t.Fatalf("expected register call and clean error, called=%v status=%q", registerCalled, sheet.status)
	}

	// 3. AutoReply create returns 403 -> sheet stays open with clean permission error (never false success!).
	editReply(zalo.AutoReplyReq{
		Content:    "Xin chào quý khách",
		Enable:     false,
		StartTime:  1734526800000,
		EndTime:    1734562800000,
		Scope:      0,
		Recurrence: []string{dailyReply},
	})
	origSheet := sheet
	sheet.commit()
	confirmBizModal(t)
	drainBizSheet(t, wg)
	if sheet != origSheet {
		t.Fatal("sheet dismissed on failed create")
	}
	if !strings.Contains(sheet.status, "Zalo Business") {
		t.Fatalf("expected clean business permission error on auto-reply create, got %q", sheet.status)
	}
}
