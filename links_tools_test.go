package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type mockLinkService struct {
	parseCalls      int
	renewCalls      int
	scanCalls       int
	groupInfoCalls  int
	groupJoinCalls  int
	sendDirectCalls int
	sendGroupCalls  int

	parseFn      func(ctx context.Context, rawURL string) (*model.LinkCard, error)
	renewFn      func(ctx context.Context, rawURL string) (*model.LinkCard, error)
	scanFn       func(ctx context.Context, rawURL string) (*model.URLSafety, error)
	groupInfoFn  func(ctx context.Context, link string, mpage int) (*model.GroupInfo, error)
	groupJoinFn  func(ctx context.Context, link string) (json.RawMessage, error)
	sendDirectFn func(ctx context.Context, req zalo.SendLinkReq) (*model.SendResult, error)
	sendGroupFn  func(ctx context.Context, req zalo.GroupLinkReq) (*model.SendResult, error)
}

func (m *mockLinkService) ParseLink(ctx context.Context, rawURL string) (*model.LinkCard, error) {
	m.parseCalls++
	if m.parseFn != nil {
		return m.parseFn(ctx, rawURL)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkService) RenewLink(ctx context.Context, rawURL string) (*model.LinkCard, error) {
	m.renewCalls++
	if m.renewFn != nil {
		return m.renewFn(ctx, rawURL)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkService) ScanURL(ctx context.Context, rawURL string) (*model.URLSafety, error) {
	m.scanCalls++
	if m.scanFn != nil {
		return m.scanFn(ctx, rawURL)
	}
	return &model.URLSafety{URL: rawURL, IsSafe: true}, nil
}

func (m *mockLinkService) GetInfoByLink(ctx context.Context, link string, mpage int) (*model.GroupInfo, error) {
	m.groupInfoCalls++
	if m.groupInfoFn != nil {
		return m.groupInfoFn(ctx, link, mpage)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkService) JoinByLink(ctx context.Context, link string) (json.RawMessage, error) {
	m.groupJoinCalls++
	if m.groupJoinFn != nil {
		return m.groupJoinFn(ctx, link)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkService) SendDirectLink(ctx context.Context, req zalo.SendLinkReq) (*model.SendResult, error) {
	m.sendDirectCalls++
	if m.sendDirectFn != nil {
		return m.sendDirectFn(ctx, req)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockLinkService) SendGroupLink(ctx context.Context, req zalo.GroupLinkReq) (*model.SendResult, error) {
	m.sendGroupCalls++
	if m.sendGroupFn != nil {
		return m.sendGroupFn(ctx, req)
	}
	return nil, errors.New("not stubbed")
}

type mockTranslateService struct {
	getSettingCalls    int
	updateSettingCalls int
	manualCalls        int
	autoCalls          int
	suggestCalls       int
	voiceCalls         int

	lastUpdatePayload  map[string]any
	lastAutoPayload    map[string]any
	lastSuggestPayload map[string]any
	lastVoicePayload   map[string]any

	getSettingFn    func(ctx context.Context) (json.RawMessage, error)
	updateSettingFn func(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	manualFn        func(ctx context.Context, text, srcLang, tgtLang string) (json.RawMessage, error)
	autoFn          func(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	suggestFn       func(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	voiceFn         func(ctx context.Context, payload map[string]any) (json.RawMessage, error)
}

func (m *mockTranslateService) GetSetting(ctx context.Context) (json.RawMessage, error) {
	m.getSettingCalls++
	if m.getSettingFn != nil {
		return m.getSettingFn(ctx)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTranslateService) UpdateSetting(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	m.updateSettingCalls++
	m.lastUpdatePayload = payload
	if m.updateSettingFn != nil {
		return m.updateSettingFn(ctx, payload)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (m *mockTranslateService) Manual(ctx context.Context, text, srcLang, tgtLang string) (json.RawMessage, error) {
	m.manualCalls++
	if m.manualFn != nil {
		return m.manualFn(ctx, text, srcLang, tgtLang)
	}
	return nil, errors.New("not stubbed")
}

func (m *mockTranslateService) Auto(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	m.autoCalls++
	m.lastAutoPayload = payload
	if m.autoFn != nil {
		return m.autoFn(ctx, payload)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTranslateService) Suggest(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	m.suggestCalls++
	m.lastSuggestPayload = payload
	if m.suggestFn != nil {
		return m.suggestFn(ctx, payload)
	}
	return json.RawMessage(`{}`), nil
}

func (m *mockTranslateService) VoiceToText(ctx context.Context, payload map[string]any) (json.RawMessage, error) {
	m.voiceCalls++
	m.lastVoicePayload = payload
	if m.voiceFn != nil {
		return m.voiceFn(ctx, payload)
	}
	return nil, errors.New("not stubbed")
}

type mockVoiceSender struct {
	calls   int
	lastReq zalo.SendVoiceReq
	fn      func(ctx context.Context, req zalo.SendVoiceReq) (*model.SendResult, error)
}

func (m *mockVoiceSender) SendVoice(ctx context.Context, req zalo.SendVoiceReq) (*model.SendResult, error) {
	m.calls++
	m.lastReq = req
	if m.fn != nil {
		return m.fn(ctx, req)
	}
	return &model.SendResult{MsgID: "9007199254740999", ClientID: "cli-1"}, nil
}

func TestLinkURLValidationAndExtraction(t *testing.T) {
	valid := []string{
		"https://example.com",
		"http://example.org/path?a=1&b=2#sec",
		"HTTPS://ZALO.ME/g/abc123",
		"https://en.wikipedia.org/wiki/Go_(programming_language)",
	}
	for _, raw := range valid {
		if _, ok := parseWebAddress(raw); !ok {
			t.Fatalf("expected valid URL %q", raw)
		}
	}
	invalid := []string{
		"",
		"javascript:alert(1)",
		"file:///C:/Windows/win.ini",
		"data:text/html,<b>x</b>",
		"ftp://example.com/file",
		"https://user:pass@example.com/",
		"https://example.com\\evil",
		"https://example.com/a b",
		"https://example.com/\u202eevil",
		"https:///missing-host",
		"https://example.com/" + strings.Repeat("a", 2050),
	}
	for _, raw := range invalid {
		if _, ok := parseWebAddress(raw); ok {
			t.Fatalf("expected invalid URL %q to be rejected", raw)
		}
	}

	msg := inbox.Message{
		ID:    "101",
		Plain: true,
		Text:  "Xem (https://en.wikipedia.org/wiki/Go_(programming_language)), [https://example.org/doc] và https://example.org/doc.",
	}
	got := messageLinks(msg)
	want := []string{
		"https://en.wikipedia.org/wiki/Go_(programming_language)",
		"https://example.org/doc",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("messageLinks mismatch: got %v want %v", got, want)
	}

	recalled := msg
	recalled.Recalled = true
	if links := messageLinks(recalled); len(links) != 0 {
		t.Fatalf("recalled message leaked links: %v", links)
	}
	expired := msg
	expired.Expires = time.Now().Add(-time.Minute).UnixMilli()
	if links := messageLinks(expired); len(links) != 0 {
		t.Fatalf("expired message leaked links: %v", links)
	}
}

func TestLinkPreviewFetchCacheRenewAndErrorRetention(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	cache := newLinkPreviewCache(2, 10*time.Minute)
	cache.now = func() time.Time { return now }

	svc := &mockLinkService{
		parseFn: func(_ context.Context, rawURL string) (*model.LinkCard, error) {
			return &model.LinkCard{
				URL:         rawURL,
				Title:       "  Go Release Notes \n ",
				Description: "Chi tiết bản phát hành\tGo",
				ThumbURL:    "https://cdn.zadn.vn/thumb.jpg",
				Src:         "go.dev",
				MediaJSON:   `{"w":320}`,
			}, nil
		},
		renewFn: func(_ context.Context, rawURL string) (*model.LinkCard, error) {
			return &model.LinkCard{
				URL:         rawURL,
				Title:       "Updated Title",
				Description: "Updated Description",
				ThumbURL:    "javascript:alert(1)", // must be sanitized out
				Src:         "go.dev",
			}, nil
		},
	}

	raw := "https://go.dev/doc/devel/release"
	p, err := fetchLinkPreview(t.Context(), cache, svc, raw, false)
	if err != nil {
		t.Fatalf("fetchLinkPreview failed: %v", err)
	}
	if p.Title != "Go Release Notes" || p.Description != "Chi tiết bản phát hành Go" || p.Thumbnail != "https://cdn.zadn.vn/thumb.jpg" || p.Domain != "go.dev" {
		t.Fatalf("unexpected preview: %+v", p)
	}
	if svc.parseCalls != 1 {
		t.Fatalf("expected 1 ParseLink call, got %d", svc.parseCalls)
	}

	// Second fetch within TTL serves cache.
	p2, err := fetchLinkPreview(t.Context(), cache, svc, raw, false)
	if err != nil || p2.Title != p.Title || svc.parseCalls != 1 {
		t.Fatalf("expected cached hit without extra ParseLink call: err=%v calls=%d", err, svc.parseCalls)
	}

	// Explicit renew invokes RenewLink and rejects malicious thumbnail scheme.
	p3, err := fetchLinkPreview(t.Context(), cache, svc, raw, true)
	if err != nil {
		t.Fatalf("renew failed: %v", err)
	}
	if p3.Title != "Updated Title" || p3.Thumbnail != "" || svc.renewCalls != 1 {
		t.Fatalf("unexpected renewed preview: %+v (renewCalls=%d)", p3, svc.renewCalls)
	}

	// Failing renew MUST NOT wipe the previously cached ready preview.
	svc.renewFn = func(_ context.Context, _ string) (*model.LinkCard, error) {
		return nil, errors.New("temporary outage")
	}
	if _, err := fetchLinkPreview(t.Context(), cache, svc, raw, true); err == nil {
		t.Fatal("expected renew error")
	}
	kept, ok := cache.peek(raw)
	if !ok || kept.State != linkPreviewReady || kept.Title != "Updated Title" {
		t.Fatalf("cached preview was clobbered on error: %+v", kept)
	}

	// TTL expiry triggers re-fetch; cache cap (2) evicts oldest entry.
	now = now.Add(11 * time.Minute)
	if _, err := fetchLinkPreview(t.Context(), cache, svc, raw, false); err != nil || svc.parseCalls != 2 {
		t.Fatalf("expected post-TTL refetch: err=%v parseCalls=%d", err, svc.parseCalls)
	}
	_, _ = fetchLinkPreview(t.Context(), cache, svc, "https://example.org/2", false)
	_, _ = fetchLinkPreview(t.Context(), cache, svc, "https://example.org/3", false)
	if _, stillThere := cache.peek(raw); stillThere {
		t.Fatal("expected oldest entry to be evicted when exceeding cache max")
	}
}

func TestLinkSafeExternalOpenConfirmation(t *testing.T) {
	cache := newLinkPreviewCache(8, time.Minute)
	svc := &mockLinkService{
		scanFn: func(_ context.Context, rawURL string) (*model.URLSafety, error) {
			return &model.URLSafety{
				URL:    rawURL,
				IsSafe: false,
				Raw:    json.RawMessage(`{"isSafe":false,"status":2}`),
			}, nil
		},
	}

	raw := "https://xn--bcher-kva.example/login"
	safe, warn, err := checkLinkSafety(t.Context(), cache, svc, raw)
	if err != nil {
		t.Fatalf("checkLinkSafety failed: %v", err)
	}
	if safe || !strings.Contains(warn, "không an toàn") {
		t.Fatalf("expected unsafe warning, got safe=%v warn=%q", safe, warn)
	}
	p, _ := cache.peek(raw)
	title, body, ok := externalOpenPrompt(raw, p)
	if !ok || !strings.Contains(title, "Cảnh báo") || !strings.Contains(body, "Punycode") || !strings.Contains(body, raw) {
		t.Fatalf("unexpected externalOpenPrompt: ok=%v title=%q body=%q", ok, title, body)
	}

	// Browser opener must never run on non-HTTP(S) URLs.
	origOpen := browserOpen
	defer func() { browserOpen = origOpen }()
	opened := ""
	browserOpen = func(target string) int32 {
		opened = target
		return 0
	}
	if err := openExternalURL("javascript:alert(1)"); err == nil || opened != "" {
		t.Fatalf("openExternalURL allowed unsafe scheme: err=%v opened=%q", err, opened)
	}
	if err := openExternalURL(raw); err != nil || opened != raw {
		t.Fatalf("openExternalURL valid failed: err=%v opened=%q", err, opened)
	}
	browserOpen = func(string) int32 { return -1 }
	if err := openExternalURL(raw); err == nil {
		t.Fatal("expected error when SDL_OpenURL returns non-zero")
	}
}

func TestLinkZaloGroupInvitePreviewAndJoin(t *testing.T) {
	canonical, code, ok := parseZaloGroupInviteLink("http://www.zalo.me/g/Team_Go-2026/")
	if !ok || canonical != "https://zalo.me/g/Team_Go-2026" || code != "Team_Go-2026" {
		t.Fatalf("unexpected group invite parse: ok=%v canonical=%q code=%q", ok, canonical, code)
	}
	for _, bad := range []string{
		"https://zalo.me/g/",
		"https://zalo.me/g/../secret",
		"https://zalo.me/g/a/b",
		"https://evil.zalo.me/g/abc123",
		"https://zalo.me/u/12345",
	} {
		if _, _, valid := parseZaloGroupInviteLink(bad); valid {
			t.Fatalf("expected invalid Zalo group invite link %q", bad)
		}
	}

	cache := newLinkPreviewCache(8, time.Minute)
	svc := &mockLinkService{
		groupInfoFn: func(_ context.Context, link string, mpage int) (*model.GroupInfo, error) {
			if link != "https://zalo.me/g/Team_Go-2026" || mpage != 1 {
				t.Fatalf("unexpected GetInfoByLink args: %q %d", link, mpage)
			}
			return &model.GroupInfo{
				GroupID:     "9007199254741234",
				Name:        "Nhóm Zalo Go",
				Desc:        "Trao đổi kỹ thuật",
				Avatar:      "https://s120-ava-talk.zadn.vn/g/avatar.jpg",
				TotalMember: 42,
				Setting:     model.GroupSetting{JoinAppr: 1},
			}, nil
		},
		groupJoinFn: func(_ context.Context, link string) (json.RawMessage, error) {
			return json.RawMessage(`{"groupId":"9007199254741234","needApproval":1}`), nil
		},
	}

	p, err := fetchLinkPreview(t.Context(), cache, svc, "http://zalo.me/g/Team_Go-2026", false)
	if err != nil {
		t.Fatalf("group invite preview failed: %v", err)
	}
	if svc.parseCalls != 0 || svc.groupInfoCalls != 1 {
		t.Fatalf("expected GetInfoByLink instead of ParseLink: parse=%d groupInfo=%d", svc.parseCalls, svc.groupInfoCalls)
	}
	if !p.GroupInvite || p.GroupName != "Nhóm Zalo Go" || p.MemberCount != 42 || !p.JoinApproval || p.GroupID != "9007199254741234" {
		t.Fatalf("unexpected group preview: %+v", p)
	}

	joined, err := joinGroupByInviteLink(t.Context(), svc, "http://zalo.me/g/Team_Go-2026")
	if err != nil || !joined.PendingAppr || joined.GroupID != "9007199254741234" {
		t.Fatalf("unexpected join result: %+v err=%v", joined, err)
	}

	// Expired group link error (228) must surface clearly and never report joined.
	svc.groupJoinFn = func(_ context.Context, _ string) (json.RawMessage, error) {
		return nil, &zalo.APIError{ServiceCode: 11825, ErrorCode: 228, Message: "expired"}
	}
	if _, err := joinGroupByInviteLink(t.Context(), svc, "https://zalo.me/g/Team_Go-2026"); err == nil || !strings.Contains(err.Error(), "hết hạn") {
		t.Fatalf("expected expired link error, got %v", err)
	}
}

func TestLinkSendDirectAndGroup(t *testing.T) {
	var gotDirect zalo.SendLinkReq
	var gotGroup zalo.GroupLinkReq
	svc := &mockLinkService{
		sendDirectFn: func(_ context.Context, req zalo.SendLinkReq) (*model.SendResult, error) {
			gotDirect = req
			return &model.SendResult{MsgID: "9007199254742001", ClientID: "c1"}, nil
		},
		sendGroupFn: func(_ context.Context, req zalo.GroupLinkReq) (*model.SendResult, error) {
			gotGroup = req
			return &model.SendResult{MsgID: "9007199254742002", ClientID: "c2"}, nil
		},
	}

	res, err := sendLinkMessage(t.Context(), svc, "u123456", true, "https://example.com/a", "Tiêu đề A", "Mô tả A", "https://cdn.zadn.vn/a.jpg", "example.com", "")
	if err != nil || res.MsgID != "9007199254742001" || gotDirect.ToUID != "123456" || gotDirect.Description != "Mô tả A" || gotDirect.Thumbnail != "https://cdn.zadn.vn/a.jpg" {
		t.Fatalf("direct SendLink mismatch: res=%+v err=%v req=%+v", res, err, gotDirect)
	}
	resG, err := sendLinkMessage(t.Context(), svc, "778899", false, "https://example.com/b", "", "Mô tả B", "", "", `{"w":100}`)
	if err != nil || resG.MsgID != "9007199254742002" || gotGroup.GroupID != "778899" || gotGroup.Title != "example.com" || gotGroup.Media != `{"w":100}` {
		t.Fatalf("group SendLink mismatch: res=%+v err=%v req=%+v", resG, err, gotGroup)
	}
	// Missing MsgID ACK must fail.
	svc.sendDirectFn = func(_ context.Context, _ zalo.SendLinkReq) (*model.SendResult, error) {
		return &model.SendResult{}, nil
	}
	if _, err := sendLinkMessage(t.Context(), svc, "u123456", true, "https://example.com/a", "T", "", "", "", ""); err == nil {
		t.Fatal("expected error when MsgID receipt is missing")
	}
}

func TestTranslateLanguagesAndManualFlow(t *testing.T) {
	cases := map[string]string{
		"kr":    "ko",
		"ZH-CN": "zh-hans",
		"zh-tw": "zh-hant",
		"zh":    "zh-hans",
		"vi":    "vi",
		"en":    "en",
	}
	for in, want := range cases {
		if got, ok := aiNormalizeTranslateLang(in); !ok || got != want {
			t.Fatalf("aiNormalizeTranslateLang(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := aiNormalizeTranslateLang("xx-unknown"); ok {
		t.Fatal("expected unknown language to fail")
	}

	store := newAIToolsStore()
	svc := &mockTranslateService{
		manualFn: func(_ context.Context, text, srcLang, tgtLang string) (json.RawMessage, error) {
			if text != "Xin chào thế giới" || tgtLang != "en" {
				t.Fatalf("unexpected manual args: %q %q -> %q", text, srcLang, tgtLang)
			}
			return json.RawMessage(`{"reqId":"m1","srcLang":"vi","msg":{"translatedText":"Hello world"}}`), nil
		},
	}

	res, err := store.translateManual(t.Context(), svc, "u42", "9007199254743001", "Xin chào thế giới", "", "en")
	if err != nil {
		t.Fatalf("translateManual failed: %v", err)
	}
	if res.State != aiStateReady || res.Original != "Xin chào thế giới" || res.Translated != "Hello world" || res.DetectedLang != "vi" || !res.Visible {
		t.Fatalf("unexpected inline translation: %+v", res)
	}

	msg := inbox.Message{ID: "9007199254743001", Text: "Xin chào thế giới", Plain: true}
	inline, ok := store.getInlineTranslation("u42", msg)
	if !ok || inline.Translated != "Hello world" || inline.Original != msg.Text {
		t.Fatalf("inline getter mismatch: ok=%v rec=%+v", ok, inline)
	}

	// Hide toggle hides inline display without deleting cached translation.
	toggled, ok := store.toggleTranslationVisible("u42", msg.ID)
	if !ok || toggled.Visible {
		t.Fatalf("expected Visible=false after toggle: %+v", toggled)
	}
	if _, visible := store.getInlineTranslation("u42", msg); visible {
		t.Fatal("hidden translation should not display inline")
	}
	store.toggleTranslationVisible("u42", msg.ID)

	// Recalled message MUST never expose translation.
	recalled := msg
	recalled.Recalled = true
	if _, visible := store.getInlineTranslation("u42", recalled); visible {
		t.Fatal("recalled message must not expose inline translation")
	}
	store.clearMessage("u42", msg.ID)
	if _, visible := store.getInlineTranslation("u42", msg); visible {
		t.Fatal("cleared message should not return translation")
	}

	// Identical src/dst rejected before network call.
	if _, err := store.translateManual(t.Context(), svc, "u42", "10", "Hello", "en", "en"); err == nil {
		t.Fatal("expected identical src/dst rejection")
	}

	// BlockSharing threads must block manual, auto, and suggest translation before network calls.
	prevBlock := aiTranslateBlockSharingCheck
	aiTranslateBlockSharingCheck = func(id model.ID) bool { return id == "g-locked" }
	defer func() { aiTranslateBlockSharingCheck = prevBlock }()
	callsBefore := svc.manualCalls
	if res, err := store.translateManual(t.Context(), svc, "g-locked", "m9", "Hello", "en", "vi"); err == nil || res.ErrorKind != aiErrPermission || svc.manualCalls != callsBefore {
		t.Fatalf("expected BlockSharing manual rejection without network call: res=%+v err=%v", res, err)
	}
	if _, _, err := store.translateAuto(t.Context(), svc, "g-locked", true, "en", "vi", []translateBatchItem{{MsgID: "m9", Text: "Hello"}}); err == nil {
		t.Fatal("expected BlockSharing auto rejection")
	}
	if _, err := store.translateSuggest(t.Context(), svc, "g-locked", true, "Hello", "en", "vi"); err == nil {
		t.Fatal("expected BlockSharing suggest rejection")
	}
}

func TestTranslateSettingsGetUpdateAndErrorPreservation(t *testing.T) {
	store := newAIToolsStore()
	svc := &mockTranslateService{
		getSettingFn: func(_ context.Context) (json.RawMessage, error) {
			return json.RawMessage(`{"items":[{"threadId":"1001","type":1,"settings":{"auto":1,"suggest":0,"srcLang":"en","desLang":"vi"}}]}`), nil
		},
	}

	loaded, err := store.loadSettings(t.Context(), svc)
	if err != nil || len(loaded) != 1 {
		t.Fatalf("loadSettings failed: len=%d err=%v", len(loaded), err)
	}
	st, ok := store.getThreadSetting("g1001")
	if !ok || st.Auto != 1 || st.Suggest != 0 || st.SrcLang != "en" || st.DstLang != "vi" {
		t.Fatalf("unexpected parsed setting: %+v", st)
	}
	if state, _ := store.settingLoadStatus(); state != aiLoadReady {
		t.Fatalf("expected aiLoadReady, got %v", state)
	}

	// Reload failure MUST preserve previously loaded settings!
	svc.getSettingFn = func(_ context.Context) (json.RawMessage, error) {
		return nil, &zalo.APIError{ServiceCode: 13395, ErrorCode: 403, Message: "forbidden"}
	}
	if _, err := store.loadSettings(t.Context(), svc); err == nil {
		t.Fatal("expected load error")
	}
	if state, errMsg := store.settingLoadStatus(); state != aiLoadError || !strings.Contains(errMsg, "quyền") {
		t.Fatalf("expected permission error state, got state=%v msg=%q", state, errMsg)
	}
	if kept, ok := store.getThreadSetting("1001"); !ok || kept.Auto != 1 {
		t.Fatalf("previous setting wiped on reload failure: ok=%v st=%+v", ok, kept)
	}

	// UpdateSetting validation (unpaired lang or same lang rejected without server call).
	if _, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{ThreadID: "1001", Type: 1, SrcLang: "en"}); err == nil || svc.updateSettingCalls != 0 {
		t.Fatalf("expected unpaired language validation error: err=%v calls=%d", err, svc.updateSettingCalls)
	}
	if _, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{ThreadID: "1001", Type: 1, SrcLang: "vi", DstLang: "vi"}); err == nil || svc.updateSettingCalls != 0 {
		t.Fatalf("expected identical language validation error: err=%v calls=%d", err, svc.updateSettingCalls)
	}

	// Failed UpdateSetting MUST NOT commit optimistically.
	svc.updateSettingFn = func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
		return nil, &zalo.APIError{ServiceCode: 13396, ErrorCode: 277, Message: "thread limit"}
	}
	if _, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{ThreadID: "1001", Type: 1, Auto: 0}); err == nil {
		t.Fatal("expected UpdateSetting failure")
	}
	if kept, _ := store.getThreadSetting("1001"); kept.Auto != 1 {
		t.Fatalf("failed update mutated cached setting: %+v", kept)
	}

	// Confirmed UpdateSetting commits cleanly and sends exact upstream payload.
	svc.updateSettingFn = func(_ context.Context, payload map[string]any) (json.RawMessage, error) {
		return json.RawMessage(`{"ok":1}`), nil
	}
	updated, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{ThreadID: "g1001", Type: 1, Auto: 0, Suggest: 1, SrcLang: "ko", DstLang: "vi"})
	if err != nil || updated.Auto != 0 || updated.Suggest != 1 || updated.SrcLang != "ko" || updated.DstLang != "vi" {
		t.Fatalf("updateThreadSetting failed: %+v err=%v", updated, err)
	}
	if svc.lastUpdatePayload["threadId"] != "1001" || svc.lastUpdatePayload["type"] != 1 {
		t.Fatalf("unexpected UpdateSetting payload: %+v", svc.lastUpdatePayload)
	}
}

func TestTranslateAutoBatchSuggestAndControlEvents(t *testing.T) {
	store := newAIToolsStore()
	svc := &mockTranslateService{
		autoFn: func(_ context.Context, payload map[string]any) (json.RawMessage, error) {
			// Return async ACK (no immediate msgs).
			return json.RawMessage(`{"ok":1}`), nil
		},
		suggestFn: func(_ context.Context, payload map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":1}`), nil
		},
	}

	// Batch > 50 rejected before calling server.
	tooMany := make([]translateBatchItem, 51)
	for i := range tooMany {
		tooMany[i] = translateBatchItem{MsgID: "m", Text: "hi"}
	}
	if _, _, err := store.translateAuto(t.Context(), svc, "555", true, "en", "vi", tooMany); err == nil || svc.autoCalls != 0 {
		t.Fatalf("expected >50 batch size error, got err=%v calls=%d", err, svc.autoCalls)
	}

	items := []translateBatchItem{
		{MsgID: "9007199254744001", ClientID: "c-1", Text: "Good morning"},
		{MsgID: "9007199254744002", ClientID: "c-2", Text: "See you soon"},
	}
	reqID, syncRes, err := store.translateAuto(t.Context(), svc, "555", true, "en", "vi", items)
	if err != nil || reqID == "" || len(syncRes) != 0 {
		t.Fatalf("translateAuto async start failed: reqID=%q sync=%d err=%v", reqID, len(syncRes), err)
	}
	if svc.lastAutoPayload["threadId"] != "555" || svc.lastAutoPayload["type"] != 1 || svc.lastAutoPayload["srcLang"] != "en" || svc.lastAutoPayload["desLang"] != "vi" {
		t.Fatalf("unexpected auto payload: %+v", svc.lastAutoPayload)
	}
	// While awaiting push, inline state is loading.
	loading, ok := store.getInlineTranslation("555", inbox.Message{ID: "9007199254744001", Text: "Good morning"})
	if !ok || loading.State != aiStateLoading {
		t.Fatalf("expected loading state before push: ok=%v rec=%+v", ok, loading)
	}

	// Deliver upstream `translate_incoming_resp` push event.
	push := `{"err":0,"body":{"reqId":"` + reqID + `","msgs":[{"text":"Chào buổi sáng","metadata":{"gmi":"9007199254744001","cmi":"c-1"}},{"text":"Hẹn gặp lại sớm","metadata":{"gmi":"9007199254744002","cmi":"c-2"}}]}}`
	if !store.applyTranslateControlEvent("translate_incoming_resp", json.RawMessage(push)) {
		t.Fatal("expected translate_incoming_resp to apply")
	}
	got1, ok1 := store.getInlineTranslation("555", inbox.Message{ID: "9007199254744001", Text: "Good morning"})
	got2, ok2 := store.getInlineTranslation("555", inbox.Message{ID: "9007199254744002", Text: "See you soon"})
	if !ok1 || !ok2 || got1.State != aiStateReady || got1.Translated != "Chào buổi sáng" || got2.Translated != "Hẹn gặp lại sớm" || got1.Original != "Good morning" {
		t.Fatalf("unexpected auto results: got1=%+v got2=%+v", got1, got2)
	}

	// Suggest flow + `suggest_translate_resp` push event.
	sug, err := store.translateSuggest(t.Context(), svc, "u77", false, "Cảm ơn bạn", "vi", "en")
	if err != nil || !sug.Pending || sug.ReqID == "" {
		t.Fatalf("translateSuggest failed: %+v err=%v", sug, err)
	}
	if svc.lastSuggestPayload["threadId"] != "77" || svc.lastSuggestPayload["type"] != 0 {
		t.Fatalf("unexpected suggest payload: %+v", svc.lastSuggestPayload)
	}
	sugPush := `{"err":0,"body":{"reqId":"` + sug.ReqID + `","msg":{"text":"Thank you"}}}`
	if !store.applyTranslateControlEvent("suggest_translate_resp", json.RawMessage(sugPush)) {
		t.Fatal("expected suggest_translate_resp to apply")
	}
	resolvedSug, ok := store.getSuggestResult(sug.ReqID)
	if !ok || resolvedSug.Pending || resolvedSug.Translated != "Thank you" {
		t.Fatalf("unexpected resolved suggest: %+v ok=%v", resolvedSug, ok)
	}
}

func TestTranslateServicePermissionAndErrorCodes(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		isVoice  bool
		wantKind aiToolErrorKind
		canRetry bool
	}{
		{"permission-403", &zalo.APIError{ErrorCode: 403, Message: "denied"}, false, aiErrPermission, false},
		{"permission-pro", &zalo.APIError{ErrorCode: 999, Message: "requires business upgrade"}, false, aiErrPermission, false},
		{"rate-limit-translate", &zalo.APIError{ErrorCode: -69}, false, aiErrRateLimit, true},
		{"rate-limit-voice", &zalo.APIError{ErrorCode: 221}, true, aiErrRateLimit, true},
		{"too-long", &zalo.APIError{ErrorCode: 118}, false, aiErrTooLong, false},
		{"thread-limit", &zalo.APIError{ErrorCode: 277}, false, aiErrThreadLimit, false},
		{"unsupported-lang", &zalo.APIError{ErrorCode: 834}, false, aiErrUnsupportedLang, false},
		{"zcloud-unsupported", &zalo.APIError{ErrorCode: 835}, false, aiErrCloudUnsupported, false},
		{"voice-not-found", &zalo.APIError{ErrorCode: 212}, true, aiErrNotFound, false},
		{"voice-service-busy", &zalo.APIError{ErrorCode: 810}, true, aiErrServiceBusy, true},
		{"deadline", context.DeadlineExceeded, true, aiErrTimeout, true},
		{"canceled", context.Canceled, false, aiErrCanceled, true},
	}
	for _, tc := range tests {
		ae := classifyAIToolError(tc.err, tc.isVoice)
		if ae.Kind != tc.wantKind || ae.CanRetry != tc.canRetry || ae.Message == "" {
			t.Fatalf("%s: got kind=%v canRetry=%v msg=%q; want kind=%v canRetry=%v", tc.name, ae.Kind, ae.CanRetry, ae.Message, tc.wantKind, tc.canRetry)
		}
	}
}

func TestMediaToolsVoiceToTextSyncAsyncAndErrors(t *testing.T) {
	store := newAIToolsStore()
	svc := &mockTranslateService{}

	// Reject non-Zalo media hosts before sending request.
	if _, err := store.requestVoiceToText(t.Context(), svc, "u88", "m1", "https://evil.example/voice.aac"); err == nil || svc.voiceCalls != 0 {
		t.Fatalf("expected non-Zalo host rejection, err=%v calls=%d", err, svc.voiceCalls)
	}

	voiceURL := "https://v.zadn.vn/voice/sample.aac"

	// 1. Synchronous response with truncation flag.
	svc.voiceFn = func(_ context.Context, payload map[string]any) (json.RawMessage, error) {
		if payload["url"] != voiceURL {
			t.Fatalf("unexpected VoiceToText payload: %+v", payload)
		}
		return json.RawMessage(`{"text":"Hẹn gặp lúc 3 giờ chiều","has_more":true}`), nil
	}
	tr, err := store.requestVoiceToText(t.Context(), svc, "u88", "m1", voiceURL)
	if err != nil || tr.Phase != v2tSuccess || tr.Text != "Hẹn gặp lúc 3 giờ chiều" || !tr.IsTruncated {
		t.Fatalf("unexpected sync voice transcript: %+v err=%v", tr, err)
	}
	voiceMsg := inbox.Message{ID: "m1", Text: "[Tin nhắn thoại]"}
	if got, ok := store.getInlineTranscript("u88", voiceMsg); !ok || got.Text != tr.Text {
		t.Fatalf("inline voice getter failed: ok=%v rec=%+v", ok, got)
	}

	// Toggle visibility & recalled protection.
	store.toggleTranscriptVisible("u88", "m1")
	if _, ok := store.getInlineTranscript("u88", voiceMsg); ok {
		t.Fatal("hidden voice transcript should not display inline")
	}
	store.toggleTranscriptVisible("u88", "m1")
	recalledVoice := voiceMsg
	recalledVoice.Recalled = true
	if _, ok := store.getInlineTranscript("u88", recalledVoice); ok {
		t.Fatal("recalled voice message must not expose transcript")
	}

	// 2. Async req_id -> stale push ignored -> matching convert_finish push completes.
	svc.voiceFn = func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
		return json.RawMessage(`{"req_id":"v2t-req-1"}`), nil
	}
	awaiting, err := store.requestVoiceToText(t.Context(), svc, "g99", "m2", voiceURL)
	if err != nil || awaiting.Phase != v2tAwaitingResult || awaiting.ReqID != "v2t-req-1" {
		t.Fatalf("expected awaiting phase, got %+v err=%v", awaiting, err)
	}
	if _, ok := store.applyVoiceToTextPush(json.RawMessage(`{"req_id":"stale-id","err":0,"text":"wrong"}`)); ok {
		t.Fatal("stale push req_id must be ignored")
	}
	done, ok := store.applyVoiceToTextPush(json.RawMessage(`{"req_id":"v2t-req-1","err":0,"has_more":false,"url":"` + voiceURL + `","text":"Chào cả nhóm"}`))
	if !ok || done.Phase != v2tSuccess || done.Text != "Chào cả nhóm" || done.IsTruncated {
		t.Fatalf("unexpected async convert_finish result: ok=%v rec=%+v", ok, done)
	}

	// 3. Push with err=0 and empty text => NO_TEXT_RECOGNIZED (non-retryable).
	svc.voiceFn = func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
		return json.RawMessage(`{"req_id":"v2t-req-2"}`), nil
	}
	_, _ = store.requestVoiceToText(t.Context(), svc, "g99", "m3", voiceURL)
	emptyRes, ok := store.applyVoiceToTextPush(json.RawMessage(`{"req_id":"v2t-req-2","err":0,"text":""}`))
	if !ok || emptyRes.Phase != v2tError || emptyRes.ErrorKind != aiErrNoText || emptyRes.CanRetry {
		t.Fatalf("expected NO_TEXT_RECOGNIZED non-retryable error: ok=%v rec=%+v", ok, emptyRes)
	}

	// 4. Push with err=212 (file not found) => non-retryable, err=810 => retryable, timeout => retryable.
	svc.voiceFn = func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
		return json.RawMessage(`{"req_id":"v2t-req-3"}`), nil
	}
	_, _ = store.requestVoiceToText(t.Context(), svc, "g99", "m4", voiceURL)
	notFoundRes, ok := store.applyVoiceToTextPush(json.RawMessage(`{"req_id":"v2t-req-3","err":212}`))
	if !ok || notFoundRes.ErrorKind != aiErrNotFound || notFoundRes.CanRetry {
		t.Fatalf("expected non-retryable 212 error: %+v", notFoundRes)
	}

	svc.voiceFn = func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
		return json.RawMessage(`{"req_id":"v2t-req-4"}`), nil
	}
	_, _ = store.requestVoiceToText(t.Context(), svc, "g99", "m5", voiceURL)
	timedOut, ok := store.timeoutVoiceToText("v2t-req-4")
	if !ok || timedOut.Phase != v2tError || timedOut.ErrorKind != aiErrTimeout || !timedOut.CanRetry {
		t.Fatalf("expected retryable timeout error: %+v", timedOut)
	}

	// 5. Permission error on submit => non-retryable.
	svc.voiceFn = func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
		return nil, &zalo.APIError{ServiceCode: 13394, ErrorCode: 403, Message: "permission denied"}
	}
	permRes, err := store.requestVoiceToText(t.Context(), svc, "g99", "m6", voiceURL)
	if err == nil || permRes.Phase != v2tError || permRes.ErrorKind != aiErrPermission || permRes.CanRetry {
		t.Fatalf("expected non-retryable permission error: %+v err=%v", permRes, err)
	}
}

func TestMediaToolsVoiceSendAndScrub(t *testing.T) {
	sender := &mockVoiceSender{}
	op := &operation{
		action: "voice",
		id:     "u98765",
		direct: true,
		voice:  []byte("aac-audio-bytes-fixture"),
	}
	rawBacking := op.voice
	msgID, err := sendVoiceWithService(t.Context(), sender, op)
	if err != nil || msgID != "9007199254740999" || op.clientID != "cli-1" {
		t.Fatalf("sendVoiceWithService direct failed: id=%q cli=%q err=%v", msgID, op.clientID, err)
	}
	if sender.lastReq.TargetID != "98765" || sender.lastReq.IsGroup || sender.lastReq.FileName != "voice.aac" {
		t.Fatalf("unexpected direct SendVoiceReq: %+v", sender.lastReq)
	}
	if op.voice != nil {
		t.Fatal("expected op.voice to be cleared after send")
	}
	for _, b := range rawBacking {
		if b != 0 {
			t.Fatal("expected voice buffer bytes to be scrubbed")
		}
	}

	// Group send + missing receipt rejection + ErrUploadPending propagation.
	sender.fn = func(_ context.Context, _ zalo.SendVoiceReq) (*model.SendResult, error) {
		return &model.SendResult{MsgID: ""}, nil
	}
	if _, err := sendVoiceWithService(t.Context(), sender, &operation{id: "555", direct: false, voice: []byte("abc")}); err == nil {
		t.Fatal("expected missing voice receipt error")
	}
	sender.fn = func(_ context.Context, _ zalo.SendVoiceReq) (*model.SendResult, error) {
		return nil, zalo.ErrUploadPending
	}
	if _, err := sendVoiceWithService(t.Context(), sender, &operation{id: "555", direct: false, voice: []byte("abc")}); !errors.Is(err, zalo.ErrUploadPending) {
		t.Fatalf("expected ErrUploadPending, got %v", err)
	}
	if _, err := sendVoiceWithService(t.Context(), sender, &operation{id: "555", voice: nil}); err == nil {
		t.Fatal("expected invalid empty voice rejection")
	}
}

func encodeUTF16LE(stringsWithNulls ...string) []byte {
	var units []uint16
	for _, s := range stringsWithNulls {
		units = append(units, utf16.Encode([]rune(s))...)
		units = append(units, 0)
	}
	units = append(units, 0)
	out := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], u)
	}
	return out
}

func TestMediaToolsNativePickerFiltersAndParsing(t *testing.T) {
	// Verify all three filter modes exist and contain expected pairs (including *.gif).
	mediaSpec := pickerFilterSpec(true, true)
	if len(mediaSpec) < 4 || !strings.Contains(mediaSpec[1], ".mp4") || !strings.Contains(mediaSpec[1], ".png") || !strings.Contains(mediaSpec[1], ".gif") {
		t.Fatalf("unexpected photo+multi filter spec: %v", mediaSpec)
	}
	photoSpec := pickerFilterSpec(true, false)
	if len(photoSpec) != 2 || strings.Contains(photoSpec[1], ".mp4") || !strings.Contains(photoSpec[1], ".webp") || !strings.Contains(photoSpec[1], ".gif") {
		t.Fatalf("unexpected photo-only filter spec: %v", photoSpec)
	}
	allSpec := pickerFilterSpec(false, true)
	if len(allSpec) != 2 || !strings.Contains(allSpec[1], "*") {
		t.Fatalf("unexpected all-files filter spec: %v", allSpec)
	}

	// Verify downloadName sanitization across platforms.
	if got := downloadName("[Tệp] ../../report:2026?.pdf"); got != "report_2026_.pdf" {
		t.Fatalf("unexpected sanitized pdf name: %q", got)
	}
	if got := downloadName("evil.exe"); got != "evil.exe.download" {
		t.Fatalf("expected unsafe extension suffix .download, got %q", got)
	}

	if runtime.GOOS == "windows" {
		// Cancel / empty buffer.
		if paths, err := pickerParseOutput([]byte{0, 0}, true, ""); err != nil || len(paths) != 0 {
			t.Fatalf("expected empty cancel result: paths=%v err=%v", paths, err)
		}
		// Single file selected.
		singleRaw := encodeUTF16LE(`C:\Ảnh\Hồ sơ 2026.png`)
		gotSingle, err := pickerParseOutput(singleRaw, false, "")
		if err != nil || !slices.Equal(gotSingle, []string{`C:\Ảnh\Hồ sơ 2026.png`}) {
			t.Fatalf("single win picker parse failed: got=%v err=%v", gotSingle, err)
		}
		// Multi-file selection with deduplication.
		multiRaw := encodeUTF16LE(`C:\Photos`, "a.png", "clip.mp4", "a.png")
		gotMulti, err := pickerParseOutput(multiRaw, true, "")
		wantMulti := []string{filepath.Join(`C:\Photos`, "a.png"), filepath.Join(`C:\Photos`, "clip.mp4")}
		if err != nil || !slices.Equal(gotMulti, wantMulti) {
			t.Fatalf("multi win picker parse failed: got=%v want=%v err=%v", gotMulti, wantMulti, err)
		}
		// Path traversal in multi-file response must be rejected.
		badRaw := encodeUTF16LE(`C:\Photos`, `..\evil.exe`)
		if _, err := pickerParseOutput(badRaw, true, ""); err == nil {
			t.Fatal("expected path traversal rejection in multi-select")
		}
		// Multi-file buffer when multiple=false must be rejected.
		if _, err := pickerParseOutput(multiRaw, false, ""); err == nil {
			t.Fatal("expected rejection of multiple paths when multiple=false")
		}
		// Truncated buffer (no trailing NUL).
		trunc := []byte{'a', 0, 'b', 0}
		if _, err := pickerParseOutput(trunc, true, ""); err == nil {
			t.Fatal("expected truncated selection error")
		}
	} else {
		// Cancel / empty output.
		if paths, err := pickerParseOutput([]byte("\n"), true, "\x1f"); err != nil || len(paths) != 0 {
			t.Fatalf("expected empty cancel result on linux: paths=%v err=%v", paths, err)
		}
		// Single file with spaces.
		gotSingle, err := pickerParseOutput([]byte("/home/user/Ảnh đẹp 2026.png\n"), false, "\n")
		if err != nil || !slices.Equal(gotSingle, []string{"/home/user/Ảnh đẹp 2026.png"}) {
			t.Fatalf("linux single parse failed: got=%v err=%v", gotSingle, err)
		}
		// Zenity multi-file with \x1f separator + dedup.
		gotZenity, err := pickerParseOutput([]byte("/tmp/a.png\x1f/tmp/my video.mp4\x1f/tmp/a.png\n"), true, "\x1f")
		if err != nil || !slices.Equal(gotZenity, []string{"/tmp/a.png", "/tmp/my video.mp4"}) {
			t.Fatalf("zenity multi parse failed: got=%v err=%v", gotZenity, err)
		}
		// KDialog multi-file with newline separator.
		gotKDialog, err := pickerParseOutput([]byte("/tmp/1.jpg\n/tmp/2.webp\n"), true, "\n")
		if err != nil || !slices.Equal(gotKDialog, []string{"/tmp/1.jpg", "/tmp/2.webp"}) {
			t.Fatalf("kdialog multi parse failed: got=%v err=%v", gotKDialog, err)
		}
		// Reject embedded NUL byte.
		if _, err := pickerParseOutput([]byte("/tmp/a\x00b.png\n"), false, "\n"); err == nil {
			t.Fatal("expected NUL byte rejection")
		}
	}
}

func TestTranslatePairValidationSettingsSelectorErrorsAndRequestMapBounds(t *testing.T) {
	store := newAIToolsStore()
	svc := &mockTranslateService{
		manualFn: func(_ context.Context, text, srcLang, tgtLang string) (json.RawMessage, error) {
			return json.RawMessage(`{"reqId":"m-ok","srcLang":"en","msg":{"translatedText":"OK"}}`), nil
		},
		autoFn: func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":1}`), nil
		},
		suggestFn: func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":1}`), nil
		},
		updateSettingFn: func(_ context.Context, _ map[string]any) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":1}`), nil
		},
	}

	// 1. Zalo PC supported pairs {en, zh-hans, ko} <-> vi (+ zh-hant via vi) succeed; cross-pairs reject before network.
	for _, valid := range [][2]string{
		{"en", "vi"},
		{"vi", "en"},
		{"zh-hans", "vi"},
		{"vi", "zh-hans"},
		{"zh-hant", "vi"},
		{"vi", "zh-hant"},
		{"ko", "vi"},
		{"vi", "ko"},
	} {
		if _, _, pairErr := aiValidateTranslatePair(valid[0], valid[1], false); pairErr != nil {
			t.Fatalf("expected valid Zalo PC pair %s->%s, got %v", valid[0], valid[1], pairErr)
		}
	}
	if _, dst, pairErr := aiValidateTranslatePair("", "ko", true); pairErr != nil || dst != "ko" {
		t.Fatalf("expected empty srcLang auto-detect to allow ko target, got dst=%q err=%v", dst, pairErr)
	}
	for _, invalid := range [][2]string{
		{"en", "ko"},
		{"ko", "en"},
		{"en", "zh-hans"},
		{"zh-hans", "ko"},
		{"zh-hant", "en"},
		{"zh-hans", "zh-hant"},
	} {
		callsBefore := svc.manualCalls + svc.autoCalls + svc.suggestCalls + svc.updateSettingCalls
		if res, err := store.translateManual(t.Context(), svc, "u42", "m1", "Hello", invalid[0], invalid[1]); err == nil || res.Error == "" || res.ErrorKind != aiErrUnsupportedLang {
			t.Fatalf("manual cross-pair %s->%s should fail with non-empty res.Error: res=%+v err=%v", invalid[0], invalid[1], res, err)
		}
		if _, _, err := store.translateAuto(t.Context(), svc, "u42", false, invalid[0], invalid[1], []translateBatchItem{{MsgID: "m1", Text: "Hello"}}); err == nil {
			t.Fatalf("auto cross-pair %s->%s should fail", invalid[0], invalid[1])
		}
		if _, err := store.translateSuggest(t.Context(), svc, "u42", false, "Hello", invalid[0], invalid[1]); err == nil {
			t.Fatalf("suggest cross-pair %s->%s should fail", invalid[0], invalid[1])
		}
		if _, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{ThreadID: "42", Type: 0, Auto: -1, Suggest: -1, SrcLang: invalid[0], DstLang: invalid[1]}); err == nil {
			t.Fatalf("updateThreadSetting cross-pair %s->%s should fail", invalid[0], invalid[1])
		}
		if svc.manualCalls+svc.autoCalls+svc.suggestCalls+svc.updateSettingCalls != callsBefore {
			t.Fatalf("invalid pair %s->%s triggered network call", invalid[0], invalid[1])
		}
	}

	// 2. Early validation errors in translateManual and requestVoiceToText populate res.Error (never silent).
	if res, err := store.translateManual(t.Context(), svc, "u42", "m1", "   ", "", "vi"); err == nil || res.Error == "" {
		t.Fatalf("empty text manual translate returned blank res.Error: res=%+v err=%v", res, err)
	}
	if res, err := store.requestVoiceToText(t.Context(), svc, "u42", "", "https://v.zadn.vn/a.aac"); err == nil || res.Error == "" {
		t.Fatalf("empty msgID voice-to-text returned blank res.Error: res=%+v err=%v", res, err)
	}
	if res, err := store.requestVoiceToText(t.Context(), svc, "u42", "m1", "https://evil.example/a.aac"); err == nil || res.Error == "" {
		t.Fatalf("bad URL voice-to-text returned blank res.Error: res=%+v err=%v", res, err)
	}

	// 3. Updating language pair with Auto=-1, Suggest=-1 preserves existing toggles.
	_, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{
		ThreadID: "1001", Type: 1, Auto: 1, Suggest: 1, SrcLang: "en", DstLang: "vi",
	})
	if err != nil {
		t.Fatalf("seed setting failed: %v", err)
	}
	updated, err := store.updateThreadSetting(t.Context(), svc, threadTranslateSetting{
		ThreadID: "1001", Type: 1, Auto: -1, Suggest: -1, SrcLang: "ko", DstLang: "vi",
	})
	if err != nil || updated.Auto != 1 || updated.Suggest != 1 || updated.SrcLang != "ko" || updated.DstLang != "vi" {
		t.Fatalf("pair-only update clobbered toggles: %+v err=%v", updated, err)
	}

	// 4. threadTranslateSettingsSheet exposes "Cặp ngôn ngữ dịch" row opening 6 Zalo PC pairs.
	testSocialState(t)
	aiTools.reset()
	t.Cleanup(func() { aiTools.reset() })
	threadTranslateSettingsSheet("1001", true, nil)
	if sheet == nil {
		t.Fatal("expected threadTranslateSettingsSheet to open")
	}
	sheetPick(t, "Cặp ngôn ngữ dịch")
	if sheet == nil || sheet.title != "Chọn cặp ngôn ngữ dịch" || len(sheet.rows) != len(aiTranslatePairs) {
		t.Fatalf("expected pair selector sheet with %d pairs, got sheet=%+v", len(aiTranslatePairs), sheet)
	}
	dismissSheet()

	// 5. FIFO eviction caps keep autoByReq and suggestByReq strictly <= maxAIToolReqEntries (128).
	total := maxAIToolReqEntries + 25
	autoIDs := make([]string, 0, total)
	for i := 0; i < total; i++ {
		reqID, _, err := store.translateAuto(t.Context(), svc, "555", true, "en", "vi", []translateBatchItem{
			{MsgID: fmt.Sprintf("auto-m-%d", i), Text: "Hello"},
		})
		if err != nil {
			t.Fatalf("translateAuto[%d] failed: %v", i, err)
		}
		autoIDs = append(autoIDs, reqID)
	}
	store.mu.Lock()
	autoLen := len(store.autoByReq)
	_, oldestAutoPresent := store.autoByReq[autoIDs[0]]
	_, newestAutoPresent := store.autoByReq[autoIDs[len(autoIDs)-1]]
	store.mu.Unlock()
	if autoLen != maxAIToolReqEntries || oldestAutoPresent || !newestAutoPresent {
		t.Fatalf("autoByReq FIFO bound failed: len=%d want=%d oldest=%v newest=%v", autoLen, maxAIToolReqEntries, oldestAutoPresent, newestAutoPresent)
	}

	sugIDs := make([]string, 0, total)
	for i := 0; i < total; i++ {
		res, err := store.translateSuggest(t.Context(), svc, "u77", false, "Xin chào", "vi", "en")
		if err != nil {
			t.Fatalf("translateSuggest[%d] failed: %v", i, err)
		}
		sugIDs = append(sugIDs, res.ReqID)
	}
	store.mu.Lock()
	sugLen := len(store.suggestByReq)
	_, oldestSugPresent := store.suggestByReq[sugIDs[0]]
	_, newestSugPresent := store.suggestByReq[sugIDs[len(sugIDs)-1]]
	store.mu.Unlock()
	if sugLen != maxAIToolReqEntries || oldestSugPresent || !newestSugPresent {
		t.Fatalf("suggestByReq FIFO bound failed: len=%d want=%d oldest=%v newest=%v", sugLen, maxAIToolReqEntries, oldestSugPresent, newestSugPresent)
	}
}
