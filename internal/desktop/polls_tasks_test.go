package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const testMockAESKeyB64 = "MDEyMzQ1Njc4OWFiY2RlZg=="

// decryptMockZaloParams decodes the AES-CBC/PKCS7 encrypted "params" query/form
// parameter produced by github.com/kami2k1/zalo-api so tests verify exact wire payloads.
func decryptMockZaloParams(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	rawParam := req.FormValue("params")
	if rawParam == "" {
		return nil
	}
	cipherBytes, err := base64.StdEncoding.DecodeString(rawParam)
	if err != nil {
		t.Fatalf("base64 decode params: %v", err)
	}
	key, err := base64.StdEncoding.DecodeString(testMockAESKeyB64)
	if err != nil {
		t.Fatalf("base64 decode key: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	if len(cipherBytes) == 0 || len(cipherBytes)%aes.BlockSize != 0 {
		t.Fatalf("invalid ciphertext length %d", len(cipherBytes))
	}
	plain := make([]byte, len(cipherBytes))
	iv := make([]byte, aes.BlockSize)
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, cipherBytes)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("invalid pkcs7 padding %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

func newMockPollTodoClient(t *testing.T, selfID model.ID, handler func(method, path string, params map[string]any) (string, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		IMEI:       "mock-imei-t13",
		DecryptKey: testMockAESKeyB64,
		ServiceDomains: map[string]string{
			"group":        "https://mock.invalid",
			"group_poll":   "https://mock.invalid",
			"group_board":  "https://mock.invalid",
			"boards":       "https://mock.invalid",
			"friend_board": "https://mock.invalid",
		},
	}
	raw, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient: &http.Client{
			Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "mock.invalid" {
					return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
				}
				params := decryptMockZaloParams(t, req)
				body, herr := handler(req.Method, req.URL.Path, params)
				if herr != nil {
					return nil, herr
				}
				return &http.Response{
					StatusCode: 200,
					Header:     make(http.Header),
					Request:    req,
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func attachMockOnline(t *testing.T, client *zalo.Client, arch *archive) *network {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	n := &network{
		c:       client,
		ctx:     ctx,
		wg:      &sync.WaitGroup{},
		archive: arch,
	}
	online = n
	live = true
	t.Cleanup(func() {
		cancel()
		n.wg.Wait()
		online = nil
		live = false
	})
	return n
}

func waitSheetPending(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for sheet != nil && sheet.pending != nil {
		if sheet.poll() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("sheet %q async operation timed out", sheet.title)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func findSheetRow(title string) (int, *sheetRow) {
	if sheet == nil {
		return -1, nil
	}
	for i := range sheet.rows {
		if sheet.rows[i].title == title {
			return i, &sheet.rows[i]
		}
	}
	return -1, nil
}

func TestPollValidationAndSettingsRules(t *testing.T) {
	baseNow := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local).UnixMilli()

	// Empty question / >200-rune question / too few options
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: "   ", Options: []string{"A", "B"}}, baseNow); msg == "" {
		t.Fatal("expected error for whitespace-only question")
	}
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: strings.Repeat("a", pollMaxQuestionRunes+1), Options: []string{"A", "B"}}, baseNow); msg == "" {
		t.Fatal("expected >200-rune question rejection per upstream groupPoll.max_question_length")
	}
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: "OK", Options: []string{strings.Repeat("b", pollMaxOptionRunes+1), "B"}}, baseNow); msg == "" {
		t.Fatal("expected >120-rune option rejection per upstream groupPoll.max_option_length")
	}
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: strings.Repeat("a", pollMaxQuestionRunes), Options: []string{strings.Repeat("b", pollMaxOptionRunes), "B"}}, baseNow); msg != "" {
		t.Fatalf("exact 200/120 rune boundary should be accepted, got %q", msg)
	}
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: "Họp lúc nào?", Options: []string{"Sáng"}}, baseNow); msg == "" {
		t.Fatal("expected error for fewer than 2 options")
	}
	// The PC creation form uses a Set of trimmed strings.
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: "Đi ăn gì?", Options: []string{"Phở", " Phở "}}, baseNow); msg == "" {
		t.Fatal("expected duplicate option rejection")
	}
	// Past deadline rejected
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{
		Question:    "Chọn ngày",
		Options:     []string{"Thứ 6", "Thứ 7"},
		ExpiredTime: baseNow - 1000,
	}, baseNow); msg == "" {
		t.Fatal("expected past deadline rejection")
	}
	// Too many options (>30) rejected
	many := make([]string, pollMaxOptions+1)
	for i := range many {
		many[i] = fmt.Sprintf("Phương án %d", i+1)
	}
	if _, msg := validateCreatePollReq(zalo.CreatePollReq{Question: "Nhiều quá", Options: many}, baseNow); msg == "" {
		t.Fatal("expected >30 options rejection")
	}
	// Original Zalo PC invariant: HideVotePreview forces AllowAddNewOption = false
	req, msg := validateCreatePollReq(zalo.CreatePollReq{
		Question:          "  Bình chọn kín?  ",
		Options:           []string{" A ", " B "},
		AllowMultiChoices: true,
		AllowAddNewOption: true,
		HideVotePreview:   true,
		IsAnonymous:       true,
		ExpiredTime:       baseNow + 3600_000,
	}, baseNow)
	if msg != "" {
		t.Fatalf("unexpected validation error: %s", msg)
	}
	if req.Question != "Bình chọn kín?" || req.Options[0] != "A" || req.Options[1] != "B" {
		t.Fatalf("expected trimmed strings, got %+v", req)
	}
	if req.AllowAddNewOption {
		t.Fatal("expected HideVotePreview to disable AllowAddNewOption per Zalo PC rules")
	}
}

func TestPollLifecycleVoteUnvoteAddOptionCloseAndTimelineSync(t *testing.T) {
	path := testSampleSocial(t)
	i := sampleGroup(t)
	gid := groups.rows[i].ID

	fixedNow := time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local)
	oldNow := pollNow
	pollNow = func() time.Time { return fixedNow }
	t.Cleanup(func() { pollNow = oldNow })

	// Create poll via UI with deadline & multi-choice
	pollList(i)
	sheetPick(t, "Tạo bình chọn")
	pe := requirePollEditor(t)
	if pe.req.Src != pollSourceBoard {
		t.Fatal("board creation source")
	}
	fillTestPoll(t, "Team building ở đâu?", "Đà Lạt", "Phú Quốc")
	tapPoll(pe.layout().gear)
	pe.offset = pe.layout().maxScroll
	tapPoll(pe.layout().deadline)
	for range 3 {
		tapPoll(pe.dateLayout(pe.layout()).moreHour)
	}
	tapPoll(pe.dateLayout(pe.layout()).ok)
	if !pe.req.AllowMultiChoices || pe.req.ExpiredTime != fixedNow.Add(4*time.Hour).UnixMilli() {
		t.Fatal("Zalo PC defaults or deadline lost", pe.req)
	}
	tapPoll(pe.layout().settings[3])
	tapPoll(pe.layout().settings[2])
	if !pe.req.HideVotePreview || !pe.req.AllowAddNewOption {
		t.Fatal("hide preview must disable add-option clicks")
	}
	tapPoll(pe.layout().settings[3])
	if !pe.req.AllowAddNewOption || pe.req.HideVotePreview {
		t.Fatal("expected previous add-option setting")
	}
	tapPoll(pe.layout().create)

	// Verify poll saved and timeline card created with structured PollCard payload
	saved := personal().Polls[gid]
	if len(saved) == 0 {
		t.Fatal("poll not remembered")
	}
	p := saved[0]
	if p.ExpiredTime != fixedNow.Add(4*time.Hour).UnixMilli() {
		t.Fatalf("expected deadline +4h, got %d", p.ExpiredTime)
	}
	if len(groups.page) == 0 || groups.page[0].Kind() != inbox.MsgTypePoll {
		t.Fatalf("expected top timeline message to be group.poll card, got %+v", groups.page)
	}
	card := groups.page[0].Card()
	if card.Poll == nil || card.Poll.Question != "Team building ở đâu?" || len(card.Poll.Options) != 2 || card.Poll.ExpiredAt != p.ExpiredTime {
		t.Fatalf("unexpected initial timeline poll card: %+v", card.Poll)
	}

	// Simulate another member already voting on option 1 before self votes
	p.Options[0].Votes = 2
	p.Options[0].Voters = []model.ID{"20", "21"}
	rememberPoll(gid, p)

	// Open poll via timeline card stub (simulating activateMessageCard -> openPoll with only PollID/Question)
	openPoll(i, model.Poll{PollID: p.PollID, Question: p.Question})
	if _, row := findSheetRow("Đà Lạt"); row == nil {
		t.Fatal("openPoll in sample mode did not hydrate options from cache")
	}

	// Vote for BOTH options -> must preserve existing 2 voters on Đà Lạt (2+1=3)!
	sheetPick(t, "Đà Lạt")
	sheetPick(t, "Phú Quốc")
	sheet.commit()

	p = personal().Polls[gid][0]
	if !p.Joined || p.Options[0].Votes != 3 || p.Options[1].Votes != 1 || len(p.Options[0].Voters) != 3 {
		t.Fatalf("vote did not preserve existing voters: %+v", p.Options)
	}
	// Timeline card must sync immediately!
	card = groups.page[0].Card()
	if card.Poll == nil || card.Poll.TotalVotes != 4 || card.Poll.Options[0].Votes != 3 || card.Poll.Options[1].Votes != 1 {
		t.Fatalf("timeline poll card did not sync vote counts: %+v", card.Poll)
	}

	// Voter details view works on non-anonymous poll
	sheetPick(t, "Xem chi tiết bình chọn")
	if sheet.title != "Chi tiết bình chọn" || len(sheet.rows) != 2 {
		t.Fatalf("expected voter details sheet with 2 options, got %q rows=%d", sheet.title, len(sheet.rows))
	}
	sheet.close(true)

	// Unvote all -> must decrement only self's vote and preserve "20","21"!
	sheetPick(t, "Đà Lạt")
	sheetPick(t, "Phú Quốc")
	sheet.commit()

	p = personal().Polls[gid][0]
	if p.Joined || p.Options[0].Votes != 2 || p.Options[1].Votes != 0 || !slices.Equal(p.Options[0].Voters, []model.ID{"20", "21"}) {
		t.Fatalf("unvote broke other voters: %+v", p)
	}

	// Duplicate option rejected when adding option
	sheetPick(t, "Thêm phương án")
	appendInput("đà lạt")
	sheet.commit()
	if sheet.status == "" {
		t.Fatal("expected duplicate option rejection")
	}
	// Valid new option succeeds and syncs to timeline card
	sheet.input = ""
	appendInput("Nha Trang")
	sheet.commit()
	if len(personal().Polls[gid][0].Options) != 2 {
		t.Fatal("a draft option was published without confirmation")
	}
	if _, row := findSheetRow("Nha Trang"); row == nil || row.checked {
		t.Fatal("draft must start without a vote")
	}
	sheet.commit()

	p = personal().Polls[gid][0]
	if len(p.Options) != 3 || p.Options[2].Content != "Nha Trang" {
		t.Fatalf("add option failed: %+v", p.Options)
	}
	if card := groups.page[0].Card(); card.Poll == nil || len(card.Poll.Options) != 3 {
		t.Fatalf("timeline poll card did not sync added option: %+v", card.Poll)
	}

	// Close poll -> timeline card marks Closed=true and survives restart
	sheetPick(t, "Thêm phương án")
	appendInput("Chưa xác nhận")
	sheet.commit()
	sheetPick(t, "Kết thúc bình chọn")
	acceptSocial(t)
	if opts := personal().Polls[gid][0].Options; len(opts) != 3 {
		t.Fatalf("closing published an unconfirmed draft option: %+v", opts)
	}
	if sheet.accept != nil || sheet.status != "Bình chọn đã đóng" {
		t.Fatalf("closed poll UI mismatch: accept=%v status=%q", sheet.accept != nil, sheet.status)
	}
	if card := groups.page[0].Card(); card.Poll == nil || !card.Poll.Closed {
		t.Fatalf("timeline card did not sync closed state: %+v", card.Poll)
	}

	// Simulate app restart on same sample DB
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openSample(path)
	if err != nil {
		t.Fatal(err)
	}
	local = reopened
	groups.personal = nil
	local.selectThread(i)
	persisted := personal().Polls[gid][0]
	if !persisted.Closed || len(persisted.Options) != 3 || persisted.ExpiredTime != fixedNow.Add(4*time.Hour).UnixMilli() {
		t.Fatalf("poll state lost after restart: %+v", persisted)
	}
	if card := groups.page[0].Card(); card.Poll == nil || !card.Poll.Closed || len(card.Poll.Options) != 3 {
		t.Fatalf("timeline poll card lost after restart: %+v", card.Poll)
	}
}

func TestPollExpiredAnonymousAndHideVotePreviewRules(t *testing.T) {
	testSampleSocial(t)
	i := sampleGroup(t)
	gid := groups.rows[i].ID

	baseNow := time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local)
	oldNow := pollNow
	pollNow = func() time.Time { return baseNow }
	t.Cleanup(func() { pollNow = oldNow })

	// 1. Expired poll: voting & adding options blocked, timeline card reports closed=true
	expired := model.Poll{
		PollID:            9001,
		Question:          "Bình chọn đã quá hạn",
		Creator:           "self",
		AllowAddNewOption: true,
		ExpiredTime:       baseNow.Add(-time.Minute).UnixMilli(),
		Options: []model.PollOption{
			{OptionID: 1, Content: "A", Votes: 3, Voters: []model.ID{"10", "11", "12"}},
			{OptionID: 2, Content: "B", Votes: 1, Voters: []model.ID{"13"}},
		},
	}
	if _, err := applyLocalPollVote(expired, "self", map[int64]bool{1: true}, baseNow.UnixMilli()); err == nil {
		t.Fatal("expired poll allowed vote")
	}
	if _, err := applyLocalPollAddOption(expired, "C", baseNow.UnixMilli()); err == nil {
		t.Fatal("expired poll allowed adding option")
	}
	showPoll(i, expired)
	if sheet.accept != nil || sheet.status != "Bình chọn đã hết hạn" {
		t.Fatalf("expired poll UI mismatch: accept=%v status=%q", sheet.accept != nil, sheet.status)
	}
	if _, row := findSheetRow("Xem chi tiết bình chọn"); row == nil {
		t.Fatal("expected voter details still viewable on expired non-anonymous poll")
	}

	// 2. Anonymous poll: voters NEVER exposed in UI, card payload, or saved organizer
	anon := model.Poll{
		PollID:      9002,
		Question:    "Khảo sát ẩn danh",
		Creator:     "self",
		IsAnonymous: true,
		Options: []model.PollOption{
			{OptionID: 1, Content: "Tốt", Votes: 2, Voters: []model.ID{"20", "21"}},
			{OptionID: 2, Content: "Cần cải thiện", Votes: 1, Voters: []model.ID{"22"}},
		},
	}
	if pollCanViewVoters(anon, baseNow.UnixMilli()) {
		t.Fatal("anonymous poll should not allow viewing voters")
	}
	payload := pollCardPayload(anon, baseNow.UnixMilli())
	if bytes.Contains(payload, []byte(`"voters"`)) || bytes.Contains(payload, []byte(`"20"`)) {
		t.Fatalf("anonymous poll leaked voters into card payload: %s", string(payload))
	}
	rememberPoll(gid, anon)
	cachedAnon := personal().Polls[gid][0]
	if len(cachedAnon.Options[0].Voters) != 0 {
		t.Fatalf("anonymous poll cached voter IDs on disk: %+v", cachedAnon.Options)
	}
	showPoll(i, anon)
	if _, row := findSheetRow("Xem chi tiết bình chọn"); row != nil {
		t.Fatal("anonymous poll must not expose voter detail button")
	}
	if _, row := findSheetRow("Bình chọn ẩn danh"); row == nil {
		t.Fatal("anonymous poll should display anonymous badge")
	}

	// 3. HideVotePreview poll: hidden before vote, locked after vote, revealed after vote/close
	hiddenPoll := model.Poll{
		PollID:          9003,
		Question:        "Bình chọn kín kết quả",
		Creator:         "self",
		HideVotePreview: true,
		Joined:          false,
		Options: []model.PollOption{
			{OptionID: 1, Content: "Phương án X", Votes: 4, Voters: []model.ID{"31", "32", "33", "34"}},
			{OptionID: 2, Content: "Phương án Y", Votes: 1, Voters: []model.ID{"35"}},
		},
	}
	if !pollResultsHidden(hiddenPoll, baseNow.UnixMilli()) {
		t.Fatal("expected results hidden before vote")
	}
	hiddenPayload := pollCardPayload(hiddenPoll, baseNow.UnixMilli())
	if strings.Contains(string(hiddenPayload), `"totalVotes":5`) || strings.Contains(string(hiddenPayload), `"vote":4`) {
		t.Fatalf("hide-vote-preview leaked vote counts before voting: %s", string(hiddenPayload))
	}
	showPoll(i, hiddenPoll)
	if _, row := findSheetRow("Phương án X"); row == nil || row.detail != "Ẩn kết quả khi chưa bình chọn" {
		t.Fatalf("expected hidden result subtitle, got %+v", row)
	}
	if _, row := findSheetRow("Xem chi tiết bình chọn"); row != nil {
		t.Fatal("must not show voter details while results are hidden")
	}
	// Vote on HideVotePreview poll -> must warn user they cannot change choice, then lock further votes!
	sheetPick(t, "Phương án X")
	sheet.commit()
	if !strings.Contains(modalText, "không thể thay đổi lựa chọn") {
		t.Fatalf("expected irreversible vote warning modal, got %q", modalText)
	}
	acceptSocial(t)
	if sheet.accept != nil || sheet.status != "Không thể thay đổi bình chọn" {
		t.Fatalf("expected vote locked after voting on HideVotePreview poll: accept=%v status=%q", sheet.accept != nil, sheet.status)
	}
	if _, row := findSheetRow("Phương án X"); row == nil || !strings.Contains(row.detail, "5 lượt chọn") {
		t.Fatalf("expected results revealed after voting, got %+v", row)
	}
	// Creator must STILL be able to close the poll even after voting!
	if _, row := findSheetRow("Kết thúc bình chọn"); row == nil {
		t.Fatal("creator should still be able to close a HideVotePreview poll after voting")
	}
	// Direct attempt to vote again must fail
	afterVote := personal().Polls[gid][0]
	if _, err := applyLocalPollVote(afterVote, "self", map[int64]bool{2: true}, baseNow.UnixMilli()); err == nil {
		t.Fatal("expected vote change rejection on HideVotePreview poll after joining")
	}
}

func TestPollLiveSDKPermissionsAndSync(t *testing.T) {
	testSocialState(t)
	arch, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	store := inbox.NewPrivate()
	defer store.Close()
	store.Describe("42", "Nhóm Kỹ Thuật", 5)
	installGroups(store, 4)
	choose(0)

	var (
		mu             sync.Mutex
		lockCreatePoll = 1
		adminIDs       = []string{"888"}
		creatorID      = "999"
		routes         []string
		pollClosed     = false
		pollOptions    = []map[string]any{
			{"option_id": 1, "content": "Go", "vote": 1, "voters": []string{"888"}},
			{"option_id": 2, "content": "Rust", "vote": 0, "voters": []string{}},
		}
	)

	client := newMockPollTodoClient(t, "777", func(method, path string, params map[string]any) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		routes = append(routes, method+" "+path)
		switch path {
		case "/api/group/getgi/v2":
			g := map[string]any{
				"groupId":     "42",
				"name":        "Nhóm Kỹ Thuật",
				"creatorId":   creatorID,
				"adminIds":    adminIDs,
				"totalMember": 5,
				"setting":     map[string]any{"lockCreatePoll": lockCreatePoll},
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": g})
			return string(b), nil
		case "/api/poll/create":
			if params["pinAct"] != true || fmt.Sprint(params["src"]) != "3" {
				return "", fmt.Errorf("expected pinAct and PC board-plus source")
			}
			b, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"poll_id":              501,
					"creator":              "777",
					"question":             params["question"],
					"allow_multi_choices":  params["allow_multi_choices"],
					"allow_add_new_option": params["allow_add_new_option"],
					"expired_time":         params["expired_time"],
					"options":              pollOptions,
				},
			})
			return string(b), nil
		case "/api/poll/detail":
			b, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"poll_id":              501,
					"creator":              "888",
					"question":             "Chọn ngôn ngữ?",
					"allow_multi_choices":  true,
					"allow_add_new_option": true,
					"closed":               pollClosed,
					"options":              pollOptions,
				},
			})
			return string(b), nil
		case "/api/poll/vote":
			pollOptions[0]["vote"] = 2
			pollOptions[0]["voters"] = []string{"888", "777"}
			b, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"poll_id":              501,
					"creator":              "888",
					"question":             "Chọn ngôn ngữ?",
					"joined":               true,
					"allow_multi_choices":  true,
					"allow_add_new_option": true,
					"closed":               pollClosed,
					"options":              pollOptions,
				},
			})
			return string(b), nil
		case "/api/poll/option/add":
			rawNew, _ := params["new_options"].(string)
			var added []zalo.PollNewOption
			if json.Unmarshal([]byte(rawNew), &added) != nil || len(added) != 1 || added[0].Content != "Zig" || added[0].Voted {
				return "", fmt.Errorf("expected a new unselected option, got %q", rawNew)
			}
			ids, _ := params["voted_option_ids"].([]any)
			if len(ids) != 1 || ids[0] != float64(1) {
				return "", fmt.Errorf("adding an option lost the existing vote: %v", params["voted_option_ids"])
			}
			optText := added[0].Content
			pollOptions = append(pollOptions, map[string]any{"option_id": 3, "content": optText, "vote": 0, "voters": []string{}})
			b, _ := json.Marshal(map[string]any{
				"error_code": 0,
				"data": map[string]any{
					"poll_id": 501,
					"options": pollOptions,
				},
			})
			return string(b), nil
		case "/api/poll/share":
			return `{"error_code":0,"data":{"ok":true}}`, nil
		case "/api/poll/end":
			pollClosed = true
			return `{"error_code":0,"data":{}}`, nil
		case "/api/board/list":
			return `{"error_code":0,"data":{"items":[{"boardType":3,"data":{"poll_id":501,"question":"Chọn ngôn ngữ?","creator":"888"}}]}}`, nil
		default:
			return `{"error_code":0,"data":{}}`, nil
		}
	})
	attachMockOnline(t, client, arch)

	// Seed a timeline group.poll card message in groups.page to verify live card sync + archive persistence
	seedMsg := inbox.Message{
		ID:     "9007199254740995001",
		At:     time.Now().UnixMilli(),
		Sender: "Minh",
		Text:   "[Bình chọn] Chọn ngôn ngữ?",
		Extra:  inbox.Extra{Version: 1, Type: inbox.MsgTypePoll, Payload: json.RawMessage(`{"poll_id":501,"question":"Chọn ngôn ngữ?"}`)}.Encode(),
	}
	groups.page = []inbox.Message{seedMsg}

	// 1. Regular member blocked when LockCreatePoll == 1 (ZERO /api/poll/create request!)
	startCreatePoll(0)
	waitSheetPending(t)
	if !strings.Contains(sheet.status, "trưởng/phó nhóm") {
		t.Fatalf("expected LockCreatePoll denial, got status=%q", sheet.status)
	}
	mu.Lock()
	for _, r := range routes {
		if strings.Contains(r, "/api/poll/create") {
			t.Fatalf("unauthorized user triggered create poll: %v", routes)
		}
	}
	// Promote user 777 to deputy admin -> now allowed to create AND close another user's poll!
	adminIDs = []string{"888", "777"}
	mu.Unlock()

	// A deputy can pin at creation even if the server hides the topic feature for members.
	startCreatePollFrom(0, pollSourceBoardPlus)
	waitSheetPending(t)
	pe := requirePollEditor(t)
	fillTestPoll(t, "Chọn ngôn ngữ?", "Go", "Rust")
	tapPoll(pe.layout().gear)
	pe.offset = pe.layout().maxScroll
	tapPoll(pe.layout().settings[0])
	if !pe.req.PinAct {
		t.Fatal("deputy pin switch was disabled")
	}
	// A demotion can arrive after the panel opens. Keep the draft intact,
	// turn pin off, and never send a request under revoked privileges.
	mu.Lock()
	adminIDs = []string{"888"}
	lockCreatePoll = 0
	mu.Unlock()
	tapPoll(pe.layout().create)
	waitSheetPending(t)
	if requirePollEditor(t) != pe || pe.req.PinAct || pe.canPin || pe.req.Question != "Chọn ngôn ngữ?" || !strings.Contains(sheet.status, "ghim") {
		t.Fatal("editor lost the draft or ignored a pin permission change")
	}
	mu.Lock()
	for _, r := range routes {
		if strings.Contains(r, "/api/poll/create") {
			mu.Unlock()
			t.Fatal("create sent after losing pin permission")
		}
	}
	adminIDs = []string{"888", "777"}
	lockCreatePoll = 1
	mu.Unlock()
	startCreatePollFrom(0, pollSourceBoardPlus)
	waitSheetPending(t)
	pe = requirePollEditor(t)
	fillTestPoll(t, "Chọn ngôn ngữ?", "Go", "Rust")
	tapPoll(pe.layout().gear)
	pe.offset = pe.layout().maxScroll
	tapPoll(pe.layout().settings[0])
	tapPoll(pe.layout().create)
	waitSheetPending(t) // Create
	waitSheetPending(t) // openPoll GetDetail
	if personal().Polls["42"][0].PollID != 501 {
		t.Fatalf("live Create did not remember poll 501: %+v", personal().Polls["42"])
	}

	// 2. Sync polls from board list
	discovered, err := syncBoardPolls(t.Context(), client, "42")
	if err != nil || len(discovered) != 1 || discovered[0].PollID != 501 {
		t.Fatalf("syncBoardPolls failed: %+v err=%v", discovered, err)
	}

	// 2b. LockSendMsg blocks non-admins from voting & adding options, allows admins
	lockedGroup := &model.GroupInfo{GroupID: "42", CreatorID: "999", AdminIDs: []model.ID{"888"}, Setting: model.GroupSetting{LockSendMsg: 1}}
	if ok, reason := pollCanInteractInGroup(lockedGroup, "777"); ok || !strings.Contains(reason, "trưởng/phó nhóm") {
		t.Fatalf("expected LockSendMsg to block non-admin voting, got ok=%v reason=%q", ok, reason)
	}
	if ok, _ := pollCanInteractInGroup(lockedGroup, "888"); !ok {
		t.Fatal("expected LockSendMsg to allow deputy admin voting")
	}
	showPollWithRole(0, model.Poll{
		PollID:            501,
		Question:          "Chọn ngôn ngữ?",
		Creator:           "888",
		AllowAddNewOption: true,
		Options:           []model.PollOption{{OptionID: 1, Content: "Go"}, {OptionID: 2, Content: "Rust"}},
	}, lockedGroup)
	if sheet.accept != nil || !strings.Contains(sheet.status, "trưởng/phó nhóm") {
		t.Fatalf("LockSendMsg UI did not disable non-admin voting: accept=%v status=%q", sheet.accept != nil, sheet.status)
	}
	if _, row := findSheetRow("Thêm phương án"); row != nil {
		t.Fatal("LockSendMsg UI must hide Add Option for non-admins")
	}

	// 3. Open poll (creator is 888, self is deputy 777) -> should show "Kết thúc bình chọn" because 777 is deputy!
	openPoll(0, model.Poll{PollID: 501})
	waitSheetPending(t)
	if _, row := findSheetRow("Kết thúc bình chọn"); row == nil {
		t.Fatal("group deputy should be allowed to close another member's poll")
	}

	// 4. Vote via SDK -> updates timeline poll card & persists updated card to encrypted archive
	sheetPick(t, "Go")
	sheet.commit()
	waitSheetPending(t)

	if card := groups.page[0].Card(); card.Poll == nil || card.Poll.TotalVotes != 2 || card.Poll.Options[0].Votes != 2 {
		t.Fatalf("live vote did not sync to timeline poll card: %+v", card.Poll)
	}
	// Verify live mode never caches voter lists in organizer!
	if cached := personal().Polls["42"][0]; len(cached.Options) == 0 || len(cached.Options[0].Voters) != 0 {
		t.Fatalf("live rememberPoll must strip voter lists on disk: %+v", cached.Options)
	}

	// 5. OnPollUpdate stub must NOT erase cached poll question!
	rememberPoll("42", model.Poll{PollID: 501})
	if personal().Polls["42"][0].Question != "Chọn ngôn ngữ?" {
		t.Fatalf("OnPollUpdate stub erased cached question: %+v", personal().Polls["42"][0])
	}

	// 5b. Add option via SDK -> refreshes detail & syncs option to timeline card
	sheetPick(t, "Thêm phương án")
	appendInput("Zig")
	sheet.commit()
	if sheet.pending != nil {
		t.Fatal("option sent before user confirmed the poll")
	}
	sheet.commit()
	waitSheetPending(t) // AddOption
	waitSheetPending(t) // openPoll refresh
	if card := groups.page[0].Card(); card.Poll == nil || len(card.Poll.Options) != 3 || card.Poll.Options[2].Content != "Zig" {
		t.Fatalf("live add option did not sync to timeline poll card: %+v", card.Poll)
	}

	// 6. Share poll into group
	sheetPick(t, "Gửi vào nhóm")
	waitSheetPending(t)

	// 7. Mid-operation demotion before locking poll -> must block /api/poll/end!
	mu.Lock()
	adminIDs = []string{"888"}
	mu.Unlock()
	sheetPick(t, "Kết thúc bình chọn")
	acceptSocial(t)
	waitSheetPending(t)
	if !strings.Contains(sheet.status, "không có quyền khóa bình chọn") {
		t.Fatalf("expected mid-op demotion lock rejection, got %q", sheet.status)
	}
	if pollClosed {
		t.Fatal("demoted user should not have closed poll")
	}

	// 8. Re-promote to deputy and close poll -> calls /api/poll/end and updates timeline card!
	mu.Lock()
	adminIDs = []string{"888", "777"}
	mu.Unlock()
	sheetPick(t, "Kết thúc bình chọn")
	acceptSocial(t)
	waitSheetPending(t) // End
	waitSheetPending(t) // openPoll refresh
	if !pollClosed {
		t.Fatal("deputy close did not call /api/poll/end")
	}
	if card := groups.page[0].Card(); card.Poll == nil || !card.Poll.Closed {
		t.Fatalf("timeline poll card not updated after live close: %+v", card.Poll)
	}

	// Verify updated poll card persisted in encrypted SQLite (and survives archive reopen!)
	page, err := arch.page(t.Context(), "42", inbox.Message{})
	if err != nil || len(page) == 0 || page[0].Card().Poll == nil || !page[0].Card().Poll.Closed || len(page[0].Card().Poll.Options) != 3 {
		t.Fatalf("archived poll card did not persist closed state: err=%v page=%+v", err, page)
	}
	// Verify all 6 PollService endpoints + Group.GetInfo + Board.List were exercised
	mu.Lock()
	joinedRoutes := strings.Join(routes, " | ")
	mu.Unlock()
	for _, want := range []string{"POST /api/poll/create", "GET /api/poll/detail", "GET /api/poll/vote", "GET /api/poll/option/add", "POST /api/poll/share", "POST /api/poll/end", "GET /api/board/list", "GET /api/group/getgi/v2"} {
		if !strings.Contains(joinedRoutes, want) {
			t.Fatalf("missing expected SDK route %q in %s", want, joinedRoutes)
		}
	}
}

func TestTodoTabsFiltersAndLocalSeparation(t *testing.T) {
	testSampleSocial(t)

	// 1. Exact original Zalo PC To-Do tabs
	wantTabs := []string{"Tôi giao", "Cần làm", "Theo dõi", "Hoàn thành"}
	if len(taskFilters) != len(wantTabs) {
		t.Fatalf("expected %d Zalo PC tabs, got %d", len(taskFilters), len(taskFilters))
	}
	for i, want := range wantTabs {
		if taskFilters[i].label != want {
			t.Fatalf("tab %d: got %q want %q", i, taskFilters[i].label, want)
		}
	}

	// 2. Query mapping for tabs + sub-sections
	qCreatorDoing := buildTodoListQuery(taskFilters[0], taskSectionDoing)
	if qCreatorDoing["role"] != "creator" || qCreatorDoing["status"].(map[string]int)["lt"] != 1 {
		t.Fatalf("unexpected creator/doing query: %+v", qCreatorDoing)
	}
	qAssigneeWaiting := buildTodoListQuery(taskFilters[1], taskSectionNotReceived)
	if qAssigneeWaiting["role"] != "assignees" || qAssigneeWaiting["status"].(map[string]int)["eq"] != -1 {
		t.Fatalf("unexpected assignees/waiting query: %+v", qAssigneeWaiting)
	}
	qWatcherDone := buildTodoListQuery(taskFilters[2], taskSectionDone)
	if qWatcherDone["role"] != "watchers" || qWatcherDone["status"].(map[string]int)["eq"] != 1 {
		t.Fatalf("unexpected watchers/done query: %+v", qWatcherDone)
	}
	qCompleted := buildTodoListQuery(taskFilters[3], taskSectionAll)
	if _, hasRole := qCompleted["role"]; hasRole || qCompleted["status"].(map[string]int)["eq"] != 1 {
		t.Fatalf("unexpected completed tab query: %+v", qCompleted)
	}

	// 3. Local tasks cleanly separated from Zalo To-Do when offline
	keepItem(personalItem{Kind: "task", Text: "Việc cục bộ chỉ trên máy"})
	accountTasks()
	if sheet == nil || !strings.Contains(sheet.status, "cần kết nối tài khoản") {
		t.Fatalf("expected offline account task notice, got status=%q", sheet.status)
	}
	if _, row := findSheetRow("Việc cục bộ chỉ trên máy"); row != nil {
		t.Fatal("local device task leaked into account Zalo To-Do view")
	}
	if _, row := findSheetRow("Công việc trên máy (cục bộ)"); row != nil {
		t.Fatal("unauthentic local-only task button must not be exposed in Zalo To-Do")
	}

	// 4. Due date presets in local timezone
	morning := time.Date(2026, 12, 18, 9, 30, 0, 0, time.Local) // Friday
	todayDue := time.UnixMilli(computeTaskDuePreset(morning, taskDateToday)).In(time.Local)
	if todayDue.Day() != 18 || todayDue.Hour() != 18 {
		t.Fatalf("unexpected today preset: %v", todayDue)
	}
	lateEvening := time.Date(2026, 12, 18, 20, 0, 0, 0, time.Local)
	lateDue := time.UnixMilli(computeTaskDuePreset(lateEvening, taskDateToday)).In(time.Local)
	if lateDue.Day() != 18 || lateDue.Hour() != 23 || lateDue.Minute() != 59 {
		t.Fatalf("expected 23:59 fallback after 18:00, got %v", lateDue)
	}
	nextWeekDue := time.UnixMilli(computeTaskDuePreset(morning, taskDateNextWeek)).In(time.Local)
	if nextWeekDue.Weekday() != time.Monday || nextWeekDue.Hour() != 18 {
		t.Fatalf("expected next Monday 18:00, got %v", nextWeekDue)
	}
}

func TestTodoFullLifecyclePermissionsAndErrors(t *testing.T) {
	testSocialState(t)
	arch, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()

	store := inbox.NewPrivate()
	defer store.Close()
	store.Describe("42", "Nhóm Dự Án", 4)
	store.DescribeFriend("888", "Lan Anh", "")
	store.DescribeFriend("999", "Tuấn Minh", "")
	installGroups(store, 4)
	choose(0)

	fixedNow := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	oldNow := taskNow
	taskNow = func() time.Time { return fixedNow }
	t.Cleanup(func() { taskNow = oldNow })

	var (
		mu             sync.Mutex
		nextID         = 100
		tasks          = map[string]map[string]any{}
		routes         []string
		failListOnce   = false
		statusErrCode  = 0
		createErrCode  = 0
		deletedByOther = false
	)

	client := newMockPollTodoClient(t, "777", func(method, path string, params map[string]any) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		routes = append(routes, method+" "+path)
		switch path {
		case "/api/board/personal/todo/create":
			if createErrCode != 0 {
				return fmt.Sprintf(`{"error_code":%d,"error_message":"blocked"}`, createErrCode), nil
			}
			nextID++
			id := fmt.Sprintf("%d", nextID)
			var assigneeIDs, watcherIDs []string
			if s, _ := params["assignees"].(string); s != "" {
				_ = json.Unmarshal([]byte(s), &assigneeIDs)
			}
			if s, _ := params["watchers"].(string); s != "" {
				_ = json.Unmarshal([]byte(s), &watcherIDs)
			}
			var assignees, watchers []map[string]any
			for _, u := range assigneeIDs {
				assignees = append(assignees, map[string]any{"uid": u, "status": -1})
			}
			for _, u := range watcherIDs {
				watchers = append(watchers, map[string]any{"uid": u, "status": 0})
			}
			rec := map[string]any{
				"id":              id,
				"creator":         "777",
				"content":         params["content"],
				"description":     params["description"],
				"dueDate":         params["dueDate"],
				"dateDefaultType": params["dateDefaultType"],
				"status":          -1,
				"updateTime":      fixedNow.UnixMilli(),
				"dingTimes":       0,
				"assignees":       assignees,
				"watchers":        watchers,
				"extra":           params["extra"],
			}
			tasks[id] = rec
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": rec})
			return string(b), nil

		case "/api/board/personal/list":
			if failListOnce {
				return "", errors.New("network timeout")
			}
			var items []map[string]any
			for _, rec := range tasks {
				items = append(items, rec)
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": map[string]any{"items": items, "totalItems": len(items), "scrollId": "s1"}})
			return string(b), nil

		case "/api/board/personal/get":
			id := fmt.Sprintf("%v", params["id"])
			if deletedByOther {
				return `{"error_code":212,"error_message":"not found"}`, nil
			}
			rec, ok := tasks[id]
			if !ok {
				return `{"error_code":212,"error_message":"not found"}`, nil
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": rec})
			return string(b), nil

		case "/api/board/personal/todo/status":
			if statusErrCode != 0 {
				return fmt.Sprintf(`{"error_code":%d,"error_message":"forbidden"}`, statusErrCode), nil
			}
			id := fmt.Sprintf("%v", params["id"])
			rec := tasks[id]
			st := int(params["status"].(float64))
			rec["status"] = st
			rec["updateTime"] = fixedNow.UnixMilli() + 100
			if list, ok := rec["assignees"].([]map[string]any); ok {
				for idx := range list {
					if list[idx]["uid"] == "777" {
						list[idx]["status"] = st
					}
				}
			}
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": rec})
			return string(b), nil

		case "/api/board/personal/todo/update":
			id := fmt.Sprintf("%v", params["id"])
			rec := tasks[id]
			rec["content"] = params["content"]
			rec["description"] = params["description"]
			rec["dueDate"] = params["dueDate"]
			rec["updateTime"] = fixedNow.UnixMilli() + 200
			b, _ := json.Marshal(map[string]any{"error_code": 0, "data": rec})
			return string(b), nil

		case "/api/board/personal/todo/ding":
			if ids, ok := params["taskIds"].([]any); ok && len(ids) > 0 {
				id := fmt.Sprintf("%v", ids[0])
				if rec := tasks[id]; rec != nil {
					rec["dingTimes"] = rec["dingTimes"].(int) + 1
				}
			}
			return `{"error_code":0,"data":{"ok":true}}`, nil

		case "/api/board/personal/todo/dingack":
			if ids, ok := params["taskIds"].([]any); ok && len(ids) > 0 {
				id := fmt.Sprintf("%v", ids[0])
				if rec := tasks[id]; rec != nil {
					rec["dingTimes"] = 0
				}
			}
			return `{"error_code":0,"data":{"ok":true}}`, nil

		case "/api/board/personal/delete":
			id := fmt.Sprintf("%v", params["id"])
			delete(tasks, id)
			return `{"error_code":0,"data":{"ok":true}}`, nil
		}
		return `{"error_code":0,"data":{}}`, nil
	})
	attachMockOnline(t, client, arch)

	// 1. Validation: overlapping assignee/watcher deduped; empty title, >100-rune desc & past due rejected
	if _, msg := validateRemoteTask(remoteTask{title: " ", assignees: []taskPerson{{uid: "888"}}}, fixedNow.UnixMilli()); msg == "" {
		t.Fatal("expected empty title rejection")
	}
	if _, msg := validateRemoteTask(remoteTask{title: "Valid", description: strings.Repeat("x", taskMaxDescRunes+1), assignees: []taskPerson{{uid: "888"}}}, fixedNow.UnixMilli()); msg == "" {
		t.Fatal("expected >100-rune description rejection per upstream MAX_TODO_DESCRIPTION")
	}
	if _, msg := validateRemoteTask(remoteTask{title: "Valid", description: strings.Repeat("x", taskMaxDescRunes), assignees: []taskPerson{{uid: "888"}}}, fixedNow.UnixMilli()); msg != "" {
		t.Fatalf("exact 100-rune description should pass, got %q", msg)
	}
	if _, msg := validateRemoteTask(remoteTask{title: "Valid", due: fixedNow.Add(-time.Minute).UnixMilli(), assignees: []taskPerson{{uid: "888"}}}, fixedNow.UnixMilli()); msg == "" {
		t.Fatal("expected past due date rejection on create")
	}
	cleaned, msg := validateRemoteTask(remoteTask{
		title:       "  Báo cáo Q4  ",
		description: "  Gửi trước 18h  ",
		assignees:   []taskPerson{{uid: "777", status: -1}, {uid: "888", status: -1}},
		watchers:    []taskPerson{{uid: "888", status: 0}, {uid: "999", status: 0}},
		due:         fixedNow.Add(3 * time.Hour).UnixMilli(),
	}, fixedNow.UnixMilli())
	if msg != "" || len(cleaned.assignees) != 2 || len(cleaned.watchers) != 1 || cleaned.watchers[0].uid != "999" {
		t.Fatalf("unexpected task validation cleanup: msg=%q task=%+v", msg, cleaned)
	}

	// 2. Create task linked to a group message (src=2, msgId preserved)
	linkedMsg := inbox.Message{
		ID:       "9007199254740998888",
		ClientID: "cli-8888",
		UID:      "888",
		Text:     "Hoàn thiện tài liệu API",
		Plain:    true,
	}
	newTask(0, linkedMsg, nil)
	if _, row := findSheetRow("Liên kết tin nhắn gốc"); row == nil {
		t.Fatal("expected linked message preview row in task editor")
	}
	// Save directly via saveTaskAndReturn with self + peer as assignees and 999 as watcher
	extraRaw, _ := json.Marshal(map[string]any{"toUid": "42", "isGroup": true, "msgId": linkedMsg.ID, "cliMsgId": linkedMsg.ClientID, "ownerMsgUId": "888", "message": linkedMsg.Text})
	created, err := saveTaskAndReturn(t.Context(), client, remoteTask{
		title:       "Hoàn thiện tài liệu API",
		description: "Sprint 13",
		due:         fixedNow.Add(2 * time.Hour).UnixMilli(),
		dateType:    taskDateToday,
		status:      taskStatusWaiting,
		creator:     "777",
		assignees:   []taskPerson{{uid: "777", status: -1}, {uid: "888", status: -1}},
		watchers:    []taskPerson{{uid: "999", status: 0}},
		extra:       boardObject(extraRaw),
	})
	if err != nil || created.id != "101" {
		t.Fatalf("create task failed: %+v err=%v", created, err)
	}

	// 3. List tasks on "Tôi giao" tab -> caches into encrypted archive
	taskPage(taskFilters[0], 0, "")
	waitSheetPending(t)
	if _, row := findSheetRow("Hoàn thiện tài liệu API"); row == nil {
		t.Fatalf("created task missing from Tôi giao list: %+v", sheet.rows)
	}

	// 4. Network error on ListTodos MUST preserve cached tasks instead of wiping UI!
	mu.Lock()
	failListOnce = true
	mu.Unlock()
	taskPage(taskFilters[0], 0, "")
	waitSheetPending(t)
	mu.Lock()
	failListOnce = false
	mu.Unlock()
	if !strings.Contains(sheet.status, "Đang xem bản đã đồng bộ") {
		t.Fatalf("expected offline fallback status on list error, got %q", sheet.status)
	}
	if _, row := findSheetRow("Hoàn thiện tài liệu API"); row == nil {
		t.Fatal("network error wiped cached task list")
	}

	// 5. Open detail -> Accept -> Complete -> Reopen -> Remind -> Edit -> Delete
	taskDetail("101", accountTasks)
	waitSheetPending(t)
	if _, row := findSheetRow("Xem tin nhắn gốc"); row == nil {
		t.Fatal("expected jump-to-original-message row on linked task")
	}

	// Accept (status -1 -> 0)
	sheetPick(t, "Nhận việc")
	acceptSocial(t)
	waitSheetPending(t) // UpdateTodoStatus
	waitSheetPending(t) // taskDetail refresh
	if tasks["101"]["status"] != 0 {
		t.Fatalf("expected status 0 after accept, got %v", tasks["101"]["status"])
	}

	// Remind (DingTodo)
	sheetPick(t, "Nhắc cập nhật")
	acceptSocial(t)
	waitSheetPending(t) // DingTodo
	waitSheetPending(t) // taskDetail refresh
	if tasks["101"]["dingTimes"] != 1 {
		t.Fatalf("expected dingTimes=1, got %v", tasks["101"]["dingTimes"])
	}

	// Complete (status 0 -> 1)
	sheetPick(t, "Hoàn thành")
	acceptSocial(t)
	waitSheetPending(t) // UpdateTodoStatus
	waitSheetPending(t) // taskDetail refresh
	if tasks["101"]["status"] != 1 {
		t.Fatalf("expected status 1 after complete, got %v", tasks["101"]["status"])
	}

	// Reopen (status 1 -> 0)
	sheetPick(t, "Mở lại công việc")
	acceptSocial(t)
	waitSheetPending(t) // UpdateTodoStatus
	waitSheetPending(t) // taskDetail refresh
	if tasks["101"]["status"] != 0 {
		t.Fatalf("expected status 0 after reopen, got %v", tasks["101"]["status"])
	}

	// Edit task with stale updateTime fails; fresh updateTime succeeds
	if err := saveTask(t.Context(), client, remoteTask{
		id:        "101",
		creator:   "777",
		title:     "Stale edit",
		updated:   1, // stale!
		assignees: []taskPerson{{uid: "777", status: 0}},
		extra:     created.extra,
	}); err == nil {
		t.Fatal("expected stale updateTime edit to fail")
	}
	cur, err := fetchTask(t.Context(), client, "101")
	if err != nil {
		t.Fatal(err)
	}
	cur.title = "Hoàn thiện tài liệu API v2"
	if err := saveTask(t.Context(), client, cur); err != nil {
		t.Fatalf("valid edit failed: %v", err)
	}
	if tasks["101"]["content"] != "Hoàn thiện tài liệu API v2" {
		t.Fatalf("edit did not persist on mock server: %+v", tasks["101"])
	}

	// 6. Permission checks: watcher-only task is strictly read-only; assignee can AckDing; creator error 166/212 mapped
	mu.Lock()
	tasks["202"] = map[string]any{
		"id":         "202",
		"creator":    "888",
		"content":    "Công việc chỉ theo dõi",
		"status":     0,
		"updateTime": fixedNow.UnixMilli(),
		"assignees":  []map[string]any{{"uid": "999", "status": 0}},
		"watchers":   []map[string]any{{"uid": "777", "status": 0}},
	}
	tasks["303"] = map[string]any{
		"id":         "303",
		"creator":    "888",
		"content":    "Công việc được giao cho mình",
		"status":     0,
		"dingTimes":  2,
		"updateTime": fixedNow.UnixMilli(),
		"assignees":  []map[string]any{{"uid": "777", "status": 0}},
		"watchers":   []map[string]any{},
	}
	mu.Unlock()

	taskDetail("202", accountTasks)
	waitSheetPending(t)
	if !strings.Contains(sheet.status, "theo dõi") {
		t.Fatalf("expected watcher read-only status, got %q", sheet.status)
	}
	for _, forbidden := range []string{"Nhận việc", "Hoàn thành", "Mở lại công việc", "Chỉnh sửa công việc", "Nhắc cập nhật", "Xóa công việc"} {
		if _, row := findSheetRow(forbidden); row != nil {
			t.Fatalf("watcher must not see mutating action %q", forbidden)
		}
	}

	// Assignee (not creator) can AckDingTodo, cannot edit/delete/remind
	taskDetail("303", accountTasks)
	waitSheetPending(t)
	if _, row := findSheetRow("Xóa công việc"); row != nil {
		t.Fatal("non-creator assignee must not see Delete")
	}
	sheetPick(t, "Xác nhận đã nhận lời nhắc")
	acceptSocial(t)
	waitSheetPending(t)
	waitSheetPending(t)
	if tasks["303"]["dingTimes"] != 0 {
		t.Fatalf("AckDingTodo did not clear dingTimes: %v", tasks["303"]["dingTimes"])
	}

	// Error 166 on UpdateTodoStatus -> exact Vietnamese error message
	mu.Lock()
	statusErrCode = 166
	mu.Unlock()
	sheetPick(t, "Hoàn thành")
	acceptSocial(t)
	waitSheetPending(t)
	if !strings.Contains(sheet.status, "không thể thay đổi trạng thái") {
		t.Fatalf("expected error 166 message, got %q", sheet.status)
	}
	mu.Lock()
	statusErrCode = 0
	mu.Unlock()

	// Error 166 on CreateTodo -> exact Vietnamese error mapping
	mu.Lock()
	createErrCode = 166
	mu.Unlock()
	_, createErr := saveTaskAndReturn(t.Context(), client, remoteTask{
		title:     "Blocked assign",
		creator:   "777",
		assignees: []taskPerson{{uid: "888", status: -1}},
	})
	if msg, _, ok := taskErrorMessage("create", createErr); !ok || !strings.Contains(msg, "không thể giao việc") {
		t.Fatalf("expected error 166 create mapping, got err=%v msg=%q ok=%v", createErr, msg, ok)
	}
	mu.Lock()
	createErrCode = 0
	mu.Unlock()

	// Delete task 101 -> removes from server AND encrypted cache
	taskDetail("101", accountTasks)
	waitSheetPending(t)
	sheetPick(t, "Xóa công việc")
	acceptSocial(t)
	waitSheetPending(t)
	if _, exists := tasks["101"]; exists {
		t.Fatal("task 101 not deleted on mock server")
	}
	if _, cached := currentAccountTodoCache().get("101"); cached {
		t.Fatal("deleted task 101 still present in encrypted cache")
	}

	// Error 212 on GetTodo -> purges stale task from encrypted cache!
	persistAccountTodoCache(func(c *accountTodoCache) {
		c.upsert(remoteTask{id: "303", creator: "888", title: "Stale"})
	})
	mu.Lock()
	deletedByOther = true
	mu.Unlock()
	taskDetail("303", accountTasks)
	waitSheetPending(t)
	if !strings.Contains(sheet.status, "đã bị xóa") {
		t.Fatalf("expected 212 not-found status, got %q", sheet.status)
	}
	if _, cached := currentAccountTodoCache().get("303"); cached {
		t.Fatal("212 response did not purge stale task from cache")
	}
}

func TestTodoVerifySyncAndRestartPersistence(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	arch, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}
	archClosed := false
	t.Cleanup(func() {
		if !archClosed {
			_ = arch.close()
		}
	})

	var (
		mu       sync.Mutex
		calls    int
		failNext bool
	)
	client := newMockPollTodoClient(t, "777", func(method, path string, params map[string]any) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		switch path {
		case "/api/board/personal/todo/verify":
			if failNext {
				return "", errors.New("offline")
			}
			calls++
			if calls == 1 {
				// Page 1: one full updated object, one bare task ID needing GetTodo, one deleted ID
				return `{"error_code":0,"data":{"scrollId":"scr-2","timestamp":1800000100000,"deleted":["50"],"updated":[{"id":"60","creator":"777","content":"Việc bí mật T13","description":"Đọc kỹ","status":0,"dueDate":1900000000000,"updateTime":1800000090000,"assignees":[{"uid":"777","status":0}],"watchers":[{"uid":"888","status":0}]}, "61"]}}`, nil
			}
			// Page 2: empty -> terminates verify loop
			if params["scrollId"] != "scr-2" {
				t.Errorf("expected scrollId=scr-2 on page 2, got %v", params["scrollId"])
			}
			return `{"error_code":0,"data":{"scrollId":"scr-2","timestamp":1800000200000,"deleted":[],"updated":[]}}`, nil
		case "/api/board/personal/get":
			if fmt.Sprintf("%v", params["id"]) == "61" {
				return `{"error_code":0,"data":{"id":"61","creator":"888","content":"Việc lấy từ ID","status":-1,"dueDate":-1,"updateTime":1800000095000,"assignees":[{"uid":"777","status":-1}]}}`, nil
			}
			return `{"error_code":212}`, nil
		}
		return `{"error_code":0,"data":{}}`, nil
	})

	cache := &accountTodoCache{}
	cache.upsert(remoteTask{id: "50", creator: "777", title: "Việc cũ sẽ bị xóa", status: 0})
	if err := arch.saveAccountTodos(cache); err != nil {
		t.Fatal(err)
	}

	// Run VerifyTodo incremental sync (CORE-0073)
	up, del, err := verifyAccountTodos(t.Context(), client, cache)
	if err != nil || up != 2 || del != 1 {
		t.Fatalf("verifyAccountTodos unexpected result: up=%d del=%d err=%v", up, del, err)
	}
	if _, exists := cache.get("50"); exists {
		t.Fatal("deleted task 50 still in cache")
	}
	if t60, ok := cache.get("60"); !ok || t60.title != "Việc bí mật T13" {
		t.Fatalf("updated task 60 missing: %+v", t60)
	}
	if t61, ok := cache.get("61"); !ok || t61.title != "Việc lấy từ ID" {
		t.Fatalf("bare-ID task 61 was not hydrated: %+v", t61)
	}
	if cache.ScrollID != "scr-2" || cache.LastUpdatedTime != 1800000200000 {
		t.Fatalf("verify cursor not updated: scroll=%q ts=%d", cache.ScrollID, cache.LastUpdatedTime)
	}

	// Error during verify MUST NOT wipe cache or advance cursor!
	mu.Lock()
	failNext = true
	mu.Unlock()
	_, _, verifyErr := verifyAccountTodos(t.Context(), client, cache)
	mu.Lock()
	failNext = false
	mu.Unlock()
	if verifyErr == nil {
		t.Fatal("expected verify failure")
	}
	if len(cache.Tasks) != 2 || cache.ScrollID != "scr-2" {
		t.Fatalf("failed verify mutated cache: %+v", cache)
	}

	// Save encrypted snapshot, verify ZERO plaintext in SQLite blob, close & reopen across restart
	if err := arch.saveAccountTodos(cache); err != nil {
		t.Fatal(err)
	}
	var sealed []byte
	if err := arch.db.QueryRow("SELECT v FROM preferences WHERE k=?", accountTasksCacheKey).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, []byte("Việc bí mật T13")) {
		t.Fatal("account tasks stored as plaintext instead of AES-GCM sealed blob")
	}
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	archClosed = true

	// Reopen same account after restart -> full tasks + verify cursor restored!
	reopened, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	restored, err := reopened.loadAccountTodos()
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Tasks) != 2 || restored.ScrollID != "scr-2" || restored.LastUpdatedTime != 1800000200000 {
		t.Fatalf("restart did not restore encrypted account todos: %+v", restored)
	}

	// Account isolation: different account ("999") MUST NOT see account "777"'s tasks!
	otherAcc, err := openArchive(root, "999")
	if err != nil {
		t.Fatal(err)
	}
	defer otherAcc.close()
	otherCache, err := otherAcc.loadAccountTodos()
	if err != nil || len(otherCache.Tasks) != 0 {
		t.Fatalf("account isolation violated: err=%v tasks=%+v", err, otherCache.Tasks)
	}
}
