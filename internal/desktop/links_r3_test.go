package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type mockLinkRouter struct {
	selfID           model.ID
	groupInfoCalls   int
	lastGroupInfoURL string
	groupInfoFn      func(ctx context.Context, link string) (*model.GroupInfo, error)

	joinCalls   int
	lastJoinURL string
	joinFn      func(ctx context.Context, link string) (json.RawMessage, error)

	phoneCalls int
	lastPhone  string
	phoneFn    func(ctx context.Context, phone string) (*model.UserProfile, error)

	usernameCalls int
	lastUsername  string
	usernameFn    func(ctx context.Context, username string) (*model.UserProfile, error)

	convertOACalls int
	lastOAIDs      []string
	convertOAFn    func(ctx context.Context, oaIDs []string) (map[string]model.ID, error)

	oaInfoCalls int
	oaInfoFn    func(ctx context.Context, oaID string) (*model.OAProfile, error)
}

func (m *mockLinkRouter) SelfID() model.ID { return m.selfID }

func (m *mockLinkRouter) GetInfoByLinkAll(ctx context.Context, link string) (*model.GroupInfo, error) {
	m.groupInfoCalls++
	m.lastGroupInfoURL = link
	if m.groupInfoFn != nil {
		return m.groupInfoFn(ctx, link)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkRouter) JoinByLink(ctx context.Context, link string) (json.RawMessage, error) {
	m.joinCalls++
	m.lastJoinURL = link
	if m.joinFn != nil {
		return m.joinFn(ctx, link)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkRouter) GetProfileByPhone(ctx context.Context, phone string) (*model.UserProfile, error) {
	m.phoneCalls++
	m.lastPhone = phone
	if m.phoneFn != nil {
		return m.phoneFn(ctx, phone)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkRouter) SearchByUsername(ctx context.Context, username string) (*model.UserProfile, error) {
	m.usernameCalls++
	m.lastUsername = username
	if m.usernameFn != nil {
		return m.usernameFn(ctx, username)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkRouter) ConvertOAIDs(ctx context.Context, oaIDs []string) (map[string]model.ID, error) {
	m.convertOACalls++
	m.lastOAIDs = append([]string(nil), oaIDs...)
	if m.convertOAFn != nil {
		return m.convertOAFn(ctx, oaIDs)
	}
	return map[string]model.ID{}, nil
}

func (m *mockLinkRouter) GetOAInfo(ctx context.Context, oaID string) (*model.OAProfile, error) {
	m.oaInfoCalls++
	if m.oaInfoFn != nil {
		return m.oaInfoFn(ctx, oaID)
	}
	return nil, errors.New("not stubbed")
}

func installTestLinkRouter(t *testing.T, r *mockLinkRouter) *[]string {
	t.Helper()
	testSocialState(t)
	linkPreviews.reset()
	dismissSheet()
	if social != nil {
		social.close()
	}
	toast = ""

	origRouter := testLinkRouterAPI
	origSync := testLinkRouterSync
	origOpen := browserOpen
	origSwitchNav := switchMainNavTab
	origSuggest := settingsUI.prefs.SuggestLink
	origCompSvc := composerLinkFetchSvc
	origCompSync := composerLinkFetchSync

	var opened []string
	browserOpen = func(u string) int32 {
		opened = append(opened, u)
		return 0
	}
	testLinkRouterAPI = r
	testLinkRouterSync = true

	t.Cleanup(func() {
		dismissSheet()
		if social != nil {
			social.close()
		}
		linkPreviews.reset()
		resetComposerLinkPreview()
		testLinkRouterAPI = origRouter
		testLinkRouterSync = origSync
		browserOpen = origOpen
		switchMainNavTab = origSwitchNav
		settingsUI.prefs.SuggestLink = origSuggest
		composerLinkFetchSvc = origCompSvc
		composerLinkFetchSync = origCompSync
	})
	return &opened
}

func TestLinkR3GroupInviteNormalizationAll7Variants(t *testing.T) {
	variants := []string{
		"https://zalo.me/g/Team_Go-2026",
		"http://zalo.me/g/Team_Go-2026",
		"https://zaloapp.com/g/Team_Go-2026",
		"http://zaloapp.com/g/Team_Go-2026",
		"https://chat.zalo.me/g/Team_Go-2026",
		"zalo://zalo.me/g/Team_Go-2026",
		"zalo://zaloapp.com/g/Team_Go-2026",
		"https://www.zalo.me/g/Team_Go-2026/",
		"http://chat.zaloapp.com/g/Team_Go-2026/",
		"zalo.me/g/Team_Go-2026",
	}
	const want = "https://zalo.me/g/Team_Go-2026"
	for _, raw := range variants {
		got, ok := normalizeZaloGroupLink(raw)
		if !ok || got != want {
			t.Fatalf("normalizeZaloGroupLink(%q) = (%q, %v), want (%q, true)", raw, got, ok, want)
		}
		validated, err := validateGroupInviteLink(raw)
		if err != nil || validated != want {
			t.Fatalf("validateGroupInviteLink(%q) = (%q, %v), want (%q, nil)", raw, validated, err, want)
		}
		if strings.HasPrefix(strings.ToLower(raw), "zalo://") {
			parsed, err := parseZaloURI(raw)
			if err != nil || parsed.Kind != "group_invite" || parsed.HTTPSURL != want || parsed.InviteCode != "Team_Go-2026" {
				t.Fatalf("parseZaloURI(%q) = (%+v, %v), want group_invite -> %q", raw, parsed, err, want)
			}
		}
		if strings.HasPrefix(strings.ToLower(raw), "http") {
			msg := syntheticCard(model.MsgTypeLink, `{"href":"`+raw+`","title":"Nhóm"}`)
			v := cardPresentation(msg, msg.Details(), 360)
			if v == nil || !v.isGroupInvite || v.action != "group_invite" {
				t.Fatalf("buildLinkCard(%q) failed to classify as group_invite: %+v", raw, v)
			}
		}
	}

	// Spoofed/invalid group links MUST be rejected everywhere.
	for _, bad := range []string{
		"",
		"https://evil.zalo.me/g/abc123",
		"https://zalo.me.evil.com/g/abc123",
		"https://user:pass@zalo.me/g/abc123",
		"https://zalo.me:8080/g/abc123",
		"https://zalo.me/g/",
		"https://zalo.me/g/../secret",
		"https://zalo.me/g/a/b",
		"javascript:alert(1)",
	} {
		if got, ok := normalizeZaloGroupLink(bad); ok {
			t.Fatalf("normalizeZaloGroupLink(%q) unexpectedly succeeded: %q", bad, got)
		}
	}
}

func TestLinkR3AlreadyMemberJumpsDirectlyWithoutModal(t *testing.T) {
	r := &mockLinkRouter{
		selfID: "1001",
		groupInfoFn: func(_ context.Context, link string) (*model.GroupInfo, error) {
			return &model.GroupInfo{
				GroupID:     "77701",
				Name:        "Nhóm Kỹ Thuật",
				TotalMember: 18,
				Admins:      []model.MiniProfile{{UID: "2002", DisplayName: "Trưởng Nhóm"}},
				CurrentMems: []model.MiniProfile{
					{UID: "2002", DisplayName: "Trưởng Nhóm"},
					{UID: "1001", DisplayName: "Chính Tôi"},
				},
			}, nil
		},
	}
	opened := installTestLinkRouter(t, r)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("77700", "Nhóm Khác", 3)
	s.Describe("77701", "Nhóm Kỹ Thuật", 18)
	installGroups(s, 2)
	choose(0) // currently viewing 77700

	if !openInlineLinkDirect("http://zaloapp.com/g/TechGroup26") {
		t.Fatal("openInlineLinkDirect returned false for valid group invite link")
	}
	if len(*opened) != 0 {
		t.Fatalf("group invite must NEVER launch OS browser, got %v", *opened)
	}
	if r.groupInfoCalls != 1 || r.lastGroupInfoURL != "https://zalo.me/g/TechGroup26" {
		t.Fatalf("unexpected GetInfoByLinkAll call: calls=%d url=%q", r.groupInfoCalls, r.lastGroupInfoURL)
	}
	if _, open := groupPreviewModalOpen(); open || sheet != nil {
		t.Fatalf("already-member group invite MUST NOT open preview modal, sheet=%v", sheet)
	}
	if groups.rows[selected].ID != "77701" {
		t.Fatalf("expected immediate jump to group 77701, selected=%d id=%s", selected, groups.rows[selected].ID)
	}
}

func TestLinkR3GroupPreviewModalJoinCodes240And178AndErrors(t *testing.T) {
	var joinErr error
	var joinResp json.RawMessage
	r := &mockLinkRouter{
		selfID: "1001",
		groupInfoFn: func(_ context.Context, link string) (*model.GroupInfo, error) {
			return &model.GroupInfo{
				GroupID:     "88801",
				Name:        "Cộng Đồng Go VN",
				Desc:        "Xem tài liệu tại https://go.dev hoặc liên hệ 0912345678",
				CreatorID:   "2002",
				TotalMember: 42,
				Setting:     model.GroupSetting{JoinAppr: 1, LockViewMember: 1},
				Admins:      []model.MiniProfile{{UID: "2002", DisplayName: "Minh Admin"}},
				CurrentMems: []model.MiniProfile{
					{UID: "2002", DisplayName: "Minh Admin"},
					{UID: "3003", DisplayName: "Thành Viên Ẩn"},
				},
				OAInfo: &model.GroupOAInfo{ID: "9001", Name: "Zalo Dev", IsVerified: true},
			}, nil
		},
		joinFn: func(_ context.Context, link string) (json.RawMessage, error) {
			return joinResp, joinErr
		},
	}
	opened := installTestLinkRouter(t, r)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("77700", "Nhóm Hiện Tại", 5)
	installGroups(s, 1)
	choose(0)
	W, H = 1120, 760

	// 1. Non-member opens 360px GROUP_PREVIEW modal (0 browserOpen calls).
	if !routeLink("zalo://zaloapp.com/g/GoCommunity") {
		t.Fatal("routeLink failed for zalo://zaloapp.com/g/GoCommunity")
	}
	if len(*opened) != 0 {
		t.Fatalf("group preview must not open browser: %v", *opened)
	}
	panel, ok := groupPreviewModalOpen()
	if !ok {
		t.Fatal("expected 360px GROUP_PREVIEW modal to open for non-member")
	}
	_, _, mw, _ := panel.modalBounds()
	if mw != 360 {
		t.Fatalf("expected 360px Real Zalo PC modal width, got %d", mw)
	}
	// Privacy rule: LockViewMember==1 hides non-admin members from strip!
	visMems, _ := visiblePreviewMembers(panel.info)
	if len(visMems) != 1 || visMems[0].UID != "2002" {
		t.Fatalf("LockViewMember must hide non-admin members, got %+v", visMems)
	}

	// 2. JoinByLink error_code 240 (GroupJoinCodeWaitingApproval) -> friendly approval toast, NOT error!
	joinErr = &zalo.APIError{ServiceCode: 11825, ErrorCode: zalo.GroupJoinCodeWaitingApproval, Message: "waiting approve"}
	panel.triggerJoin(sheet)
	if _, stillOpen := groupPreviewModalOpen(); stillOpen {
		t.Fatal("modal should close after code 240 waiting approval")
	}
	if !strings.Contains(toast, "chờ trưởng/phó nhóm duyệt") {
		t.Fatalf("expected friendly Vietnamese approval toast on 240, got %q", toast)
	}

	// 3. JoinByLink error_code 178 (GroupJoinCodeAlreadyMember) -> friendly toast + jump straight to group!
	routeLink("https://chat.zalo.me/g/GoCommunity")
	panel, ok = groupPreviewModalOpen()
	if !ok {
		t.Fatal("expected modal reopened")
	}
	joinErr = &zalo.APIError{ServiceCode: 11825, ErrorCode: zalo.GroupJoinCodeAlreadyMember, Message: "already member"}
	panel.triggerJoin(sheet)
	if _, stillOpen := groupPreviewModalOpen(); stillOpen {
		t.Fatal("modal should close after code 178 already member")
	}
	if !strings.Contains(toast, "thành viên") {
		t.Fatalf("expected friendly already-member toast on 178, got %q", toast)
	}
	if groups.rows[selected].ID != "88801" {
		t.Fatalf("expected jump to group 88801 on 178, selected=%d id=%s", selected, groups.rows[selected].ID)
	}

	// 4. Verify joinGroupByInviteLink returns err==nil for 240 and 178, and Vietnamese errors for all error codes!
	svc := &mockLinkService{
		groupJoinFn: func(_ context.Context, _ string) (json.RawMessage, error) {
			return nil, &zalo.APIError{ServiceCode: 11825, ErrorCode: zalo.GroupJoinCodeWaitingApproval}
		},
	}
	res240, err := joinGroupByInviteLink(t.Context(), svc, "https://zaloapp.com/g/GoCommunity")
	if err != nil || !res240.PendingAppr {
		t.Fatalf("code 240 must succeed with PendingAppr=true: res=%+v err=%v", res240, err)
	}
	svc.groupJoinFn = func(_ context.Context, _ string) (json.RawMessage, error) {
		return nil, &zalo.APIError{ServiceCode: 11825, ErrorCode: zalo.GroupJoinCodeAlreadyMember}
	}
	res178, err := joinGroupByInviteLink(t.Context(), svc, "http://zalo.me/g/GoCommunity")
	if err != nil || !res178.AlreadyMember {
		t.Fatalf("code 178 must succeed with AlreadyMember=true: res=%+v err=%v", res178, err)
	}

	// 5. Complete Vietnamese error code table (ZERO raw Go/English errors).
	for _, tc := range []struct {
		code int
		want string
	}{
		{zalo.GroupJoinCodeLinkNotFound, "không tồn tại"},
		{zalo.GroupJoinCodeLinkExpired, "hết hạn"},
		{zalo.GroupJoinCodeMaxGroups, "vượt quá số nhóm"},
		{zalo.GroupJoinCodeBlockedByOwner, "chặn"},
		{zalo.GroupJoinCodeGroupFull, "số lượng thành viên"},
		{zalo.GroupJoinCodeNoPermission, "không có quyền tham gia"},
		{zalo.GroupJoinCodeNoModifyPermission, "không có quyền thực hiện"},
		{281, "Tin nhắn tự xóa"},
		{zalo.GroupJoinCodeBlockShareLimit, "Chặn chia sẻ"},
	} {
		msg := groupJoinErrorMessageVN(&zalo.APIError{ServiceCode: 11825, ErrorCode: tc.code, Message: "raw_internal_err"})
		if !strings.Contains(msg, tc.want) || strings.Contains(msg, "raw_internal_err") {
			t.Fatalf("code %d mapped to %q, want substring %q without raw error", tc.code, msg, tc.want)
		}
	}
	rawFallback := groupJoinErrorMessageVN(errors.New("dial tcp 10.0.0.1:443: i/o timeout"))
	if strings.Contains(rawFallback, "dial tcp") {
		t.Fatalf("groupJoinErrorMessageVN leaked raw Go error: %q", rawFallback)
	}
}

func TestLinkR3PhoneAndPersonalProfileInAppZeroBrowserOpen(t *testing.T) {
	r := &mockLinkRouter{
		selfID: "1001",
		phoneFn: func(_ context.Context, phone string) (*model.UserProfile, error) {
			if phone == "84912345678" {
				return &model.UserProfile{
					UID:         "55501",
					DisplayName: "Nguyễn Minh",
					ZaloName:    "Minh",
					PhoneNumber: "84912345678",
				}, nil
			}
			return nil, &zalo.APIError{ServiceCode: 11420, ErrorCode: 216, Message: "not found"}
		},
	}
	opened := installTestLinkRouter(t, r)

	// 1. https://zalo.me/0912345678 -> opens in-app User Profile modal, 0 browserOpen calls!
	if !openInlineLinkDirect("https://zalo.me/0912345678") {
		t.Fatal("zalo.me/<phone> failed")
	}
	if len(*opened) != 0 {
		t.Fatalf("zalo.me/<phone> must NEVER call browserOpen, got %v", *opened)
	}
	if r.lastPhone != "84912345678" || social == nil || social.mode != "profile" || social.target != "55501" {
		t.Fatalf("expected in-app profile modal for 55501, phone=%q social=%+v", r.lastPhone, social)
	}
	social.close()

	// 2. Inline VN phone (tel:0912345678 and bare 0912345678) -> in-app profile, 0 browserOpen calls!
	for _, input := range []string{"tel:0912345678", "tel:+84912345678", "0912345678", "https://zaloapp.com/0912345678"} {
		if social != nil {
			social.close()
		}
		if !routeLink(input) {
			t.Fatalf("routeLink(%q) returned false", input)
		}
		if social == nil || social.mode != "profile" || social.target != "55501" {
			t.Fatalf("routeLink(%q) did not open in-app profile: social=%+v", input, social)
		}
	}
	if len(*opened) != 0 {
		t.Fatalf("phone links must produce 0 browserOpen calls, got %v", *opened)
	}

	// 3. Unregistered VN phone -> friendly toast, 0 browserOpen calls!
	social.close()
	toast = ""
	if !routeLink("tel:0988777666") {
		t.Fatal("unregistered phone should still be handled in-app")
	}
	if len(*opened) != 0 || !strings.Contains(toast, "chưa kích hoạt Zalo") {
		t.Fatalf("expected unregistered phone toast with 0 browserOpen, opened=%v toast=%q", *opened, toast)
	}
}

func TestLinkR3OAConversationCatalogStickerSetAndXSSRejection(t *testing.T) {
	r := &mockLinkRouter{
		selfID: "1001",
		convertOAFn: func(_ context.Context, oaIDs []string) (map[string]model.ID, error) {
			return map[string]model.ID{"12345": "9912345"}, nil
		},
		oaInfoFn: func(_ context.Context, oaID string) (*model.OAProfile, error) {
			return &model.OAProfile{
				UID:         "9912345",
				DisplayName: "ZaloPay Official",
				Type:        4,
			}, nil
		},
	}
	opened := installTestLinkRouter(t, r)

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("77700", "Nhóm Test", 2)
	installGroups(s, 1)
	choose(0)

	// 1. zalo://conversation?id=o12345 -> ConvertOAIDs + opens OA thread in-app!
	parsed, err := parseZaloURI("zalo://conversation?id=o12345")
	if err != nil || parsed.Kind != "conversation" || parsed.Term != "id" || !parsed.IsOA || parsed.Value != "o12345" {
		t.Fatalf("parseZaloURI OA failed: %+v err=%v", parsed, err)
	}
	if !routeLink("zalo://conversation?id=o12345") {
		t.Fatal("routeLink failed for OA deep link")
	}
	if r.convertOACalls != 1 || len(r.lastOAIDs) != 1 || r.lastOAIDs[0] != "12345" {
		t.Fatalf("ConvertOAIDs not called cleanly: calls=%d ids=%v", r.convertOACalls, r.lastOAIDs)
	}
	if groups.rows[selected].ID != "u9912345" {
		t.Fatalf("expected OA conversation u9912345 opened, got %s", groups.rows[selected].ID)
	}
	if len(*opened) != 0 {
		t.Fatalf("OA link must not open OS browser: %v", *opened)
	}

	// 2. catalog.zalo.me -> opens in-app Catalog workspace (0 browserOpen calls)!
	switchedTab := ""
	switchMainNavTab = func(tab string) { switchedTab = tab }
	if !routeLink("https://catalog.zalo.me/product/42") {
		t.Fatal("catalog.zalo.me route failed")
	}
	if switchedTab != "catalog" || len(*opened) != 0 {
		t.Fatalf("expected in-app catalog workspace with 0 browserOpen, tab=%q opened=%v", switchedTab, *opened)
	}

	// 3. recommened.stickerset card -> classified cleanly & opens in-app stickerPackPreviewPanel!
	stMsg := syntheticCard(model.MsgTypeContact, `{"action":"recommened.stickerset","title":"Baby Wazu","description":"Bộ nhãn dán mới","thumb":"https://s.zadn.vn/pack.png","params":"{\"id\":1042,\"stickerId\":9001}"}`)
	vSt := cardPresentation(stMsg, stMsg.Details(), 340)
	if vSt == nil || vSt.action != "stickerset" || vSt.card.Sticker == nil || vSt.card.Sticker.PackID != "1042" {
		t.Fatalf("recommened.stickerset misclassified: %+v", vSt)
	}
	if !activateMessageCard(stMsg) {
		t.Fatal("activateMessageCard failed on recommened.stickerset")
	}
	sp, isStickerPanel := sheet.panel.(*stickerPackPreviewPanel)
	if !isStickerPanel || sp.packID != 1042 {
		t.Fatalf("expected *stickerPackPreviewPanel(packID=1042), got panel=%T packID=%d", sheet.panel, sp.packID)
	}
	dismissSheet()

	// 4. XSS / dangerous schemes MUST be blocked with 0 browserOpen calls!
	for _, evil := range []string{
		"javascript:alert(1)",
		"JAVASCRIPT:alert(document.cookie)",
		"data:text/html,<script>alert(1)</script>",
		"file:///C:/Windows/System32/cmd.exe",
		"vbscript:msgbox(1)",
		"ms-cxh://evil",
		"https://example.com/?x=<script>alert(1)</script>",
		"https://example.com/?x=1&onerror=alert(1)",
	} {
		toast = ""
		if routeLink(evil) {
			t.Fatalf("dangerous URL %q MUST be rejected", evil)
		}
		if toast == "" {
			t.Fatalf("expected safety warning toast for %q", evil)
		}
	}
	if len(*opened) != 0 {
		t.Fatalf("dangerous URLs triggered browserOpen: %v", *opened)
	}
}

func TestLinkR3TokenizationTruncationComposerParseLinkAndURLSafety(t *testing.T) {
	opened := installTestLinkRouter(t, &mockLinkRouter{selfID: "1001"})
	_ = opened

	// 1. Tokenize zalo:// and VN phones while rejecting arbitrary 10-digit order IDs.
	if _, link, _, target, ok := extractInlineLinkToken("(zalo://conversation?id=o12345)."); !ok || link != "zalo://conversation?id=o12345" || target != "zalo://conversation?id=o12345" {
		t.Fatalf("zalo:// token extraction failed: ok=%v link=%q target=%q", ok, link, target)
	}
	if _, link, _, target, ok := extractInlineLinkToken("0912345678,"); !ok || link != "0912345678" || target != "tel:0912345678" {
		t.Fatalf("VN phone token extraction failed: ok=%v link=%q target=%q", ok, link, target)
	}
	if _, _, _, _, ok := extractInlineLinkToken("1234567890"); ok {
		t.Fatal("arbitrary non-VN 10-digit ID should not false-positive as inline phone")
	}

	// 2. >120-char URL display middle-truncation preserves full linkURL for click & hover tooltip.
	longURL := "https://example.com/very/long/path/" + strings.Repeat("segment-", 16) + "end.html"
	if utf8.RuneCountInString(longURL) <= 120 {
		t.Fatalf("test URL not >120 runes: %d", utf8.RuneCountInString(longURL))
	}
	msg := inbox.Message{ID: "m-long-url", Plain: true, Text: "Xem " + longURL}
	tv := textCardPresentation(msg, inbox.Extra{}, 360)
	if tv == nil {
		t.Fatal("textCardPresentation returned nil")
	}
	var joinedDisplay strings.Builder
	foundTruncated := false
	for _, ln := range tv.lines {
		for _, r := range ln.runs {
			if r.linkURL == longURL {
				joinedDisplay.WriteString(r.text)
				if r.linkTruncated {
					foundTruncated = true
				}
			}
		}
	}
	if !foundTruncated || !strings.Contains(joinedDisplay.String(), "…") || utf8.RuneCountInString(joinedDisplay.String()) > 120 {
		t.Fatalf("expected >120-char URL middle truncation: trunc=%v disp=%q len=%d", foundTruncated, joinedDisplay.String(), utf8.RuneCountInString(joinedDisplay.String()))
	}

	// 3. Tokenized group description extracts clickable links & phones.
	toks := tokenizeGroupDescription("Trang chủ https://zalo.me/g/DevTeam và hotline 0912345678")
	var targets []string
	for _, tk := range toks {
		if tk.Target != "" {
			targets = append(targets, tk.Target)
		}
	}
	if len(targets) != 2 || targets[0] != "https://zalo.me/g/DevTeam" || targets[1] != "tel:0912345678" {
		t.Fatalf("tokenizeGroupDescription mismatch: %+v", targets)
	}

	// 4. Composer nil-safe browserOpen on locked group "Tìm hiểu thêm" link (NO PANIC!).
	browserOpen = nil
	toast = ""
	if !openExternalLinkSafe("https://help.zalo.me") {
		t.Fatal("openExternalLinkSafe should handle nil browserOpen gracefully without panic")
	}
	if !strings.Contains(toast, "trình duyệt") {
		t.Fatalf("expected browser unavailable toast when browserOpen==nil, got %q", toast)
	}

	// 5. Live Composer ParseLink preview fetch & SuggestLink setting toggle.
	svc := &mockLinkService{
		parseFn: func(_ context.Context, rawURL string) (*model.LinkCard, error) {
			return &model.LinkCard{
				URL:         rawURL,
				Title:       "Go Documentation",
				Description: "Official Go language reference",
				ThumbURL:    "https://go.dev/images/gopher.png",
				Src:         "go.dev",
			}, nil
		},
	}
	composerLinkFetchSvc = svc
	composerLinkFetchSync = true
	settingsUI.prefs.SuggestLink = true
	resetComposerLinkPreview()
	draft = "Đọc thêm tại https://go.dev/doc nhé"
	syncComposerLinkPreview()
	if !composerLinkPrev.active || composerLinkPrev.title != "Go Documentation" || composerLinkPrev.desc != "Official Go language reference" || composerLinkPrev.thumb != "https://go.dev/images/gopher.png" || svc.parseCalls != 1 {
		t.Fatalf("composer live ParseLink failed: prev=%+v parseCalls=%d", composerLinkPrev, svc.parseCalls)
	}
	// Turning SuggestLink OFF disables composer link preview & makes 0 new ParseLink calls.
	settingsUI.prefs.SuggestLink = false
	draft = "Link khác https://example.org/off"
	syncComposerLinkPreview()
	if composerLinkPrev.active || svc.parseCalls != 1 {
		t.Fatalf("SuggestLink=false must disable preview & fetch: prev=%+v calls=%d", composerLinkPrev, svc.parseCalls)
	}

	// 6. model.URLSafety camelCase isSafe decoding works directly without raw-JSON hack!
	var safeObj, unsafeObj model.URLSafety
	if err := json.Unmarshal([]byte(`{"isSafe":true}`), &safeObj); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"isSafe":false}`), &unsafeObj); err != nil {
		t.Fatal(err)
	}
	if okSafe, dec := decodeURLSafety(&safeObj); !dec || !okSafe {
		t.Fatalf("expected isSafe=true, got safe=%v dec=%v", okSafe, dec)
	}
	if okSafe, dec := decodeURLSafety(&unsafeObj); !dec || okSafe {
		t.Fatalf("expected isSafe=false, got safe=%v dec=%v", okSafe, dec)
	}
}

func TestLinkR3GroupPreviewModalSDLRender(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	r := &mockLinkRouter{
		selfID: "1001",
		groupInfoFn: func(_ context.Context, _ string) (*model.GroupInfo, error) {
			return &model.GroupInfo{
				GroupID:     "88990",
				Name:        "Nhóm Preview 360px",
				Desc:        "Mô tả có link https://go.dev và 0912345678",
				CreatorID:   "2002",
				TotalMember: 12,
				Setting:     model.GroupSetting{JoinAppr: 1},
				Admins:      []model.MiniProfile{{UID: "2002", DisplayName: "An"}},
				CurrentMems: []model.MiniProfile{
					{UID: "2002", DisplayName: "An"},
					{UID: "2003", DisplayName: "Bình"},
					{UID: "2004", DisplayName: "Châu"},
				},
			}, nil
		},
	}
	installTestLinkRouter(t, r)
	W, H = 1000, 720

	if !routeLink("https://zalo.me/g/RenderTest") {
		t.Fatal("routeLink failed")
	}
	panel, ok := groupPreviewModalOpen()
	if !ok {
		t.Fatal("expected group preview modal open")
	}
	panel.draw(sheet)
	if panel.joinBtnR.W == 0 || panel.cancelBtnR.W == 0 || len(panel.descHits) < 2 || len(panel.memberHits) != 3 {
		t.Fatalf("expected drawn hits for buttons, tokenized desc, and members: join=%+v cancel=%+v descHits=%d members=%d",
			panel.joinBtnR, panel.cancelBtnR, len(panel.descHits), len(panel.memberHits))
	}
	dismissSheet()
}
