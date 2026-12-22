package main

import (
	"bytes"
	"context"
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
	"sync/atomic"
	"time"
	"unicode"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	maxAIToolEntries    = 512
	maxAIToolReqEntries = 128
	maxAutoTranslateLen = 50
)

type translateLanguage struct {
	Code  string
	Label string
}

type aiTranslatePairOption struct {
	Src string
	Dst string
}

// Supported Zalo PC translation languages (matches upstream bundle L=["vi","en","zh-hans","zh-hant","ko"]).
var translateLanguages = []translateLanguage{
	{Code: "vi", Label: "Tiếng Việt"},
	{Code: "en", Label: "Tiếng Anh"},
	{Code: "zh-hans", Label: "Tiếng Trung giản thể"},
	{Code: "zh-hant", Label: "Tiếng Trung phồn thể"},
	{Code: "ko", Label: "Tiếng Hàn"},
}

// Supported Zalo PC translation pairs (compact-app-pc.pretty.js:486349-486354: {en, zh-hans, ko} <-> vi).
var aiTranslatePairs = []aiTranslatePairOption{
	{Src: "en", Dst: "vi"},
	{Src: "vi", Dst: "en"},
	{Src: "zh-hans", Dst: "vi"},
	{Src: "vi", Dst: "zh-hans"},
	{Src: "ko", Dst: "vi"},
	{Src: "vi", Dst: "ko"},
}

type aiToolErrorKind int

const (
	aiErrNone aiToolErrorKind = iota
	aiErrPermission
	aiErrRateLimit
	aiErrInvalidParams
	aiErrTooLong
	aiErrNotFound
	aiErrThreadLimit
	aiErrUnsupportedLang
	aiErrCloudUnsupported
	aiErrServiceBusy
	aiErrNoText
	aiErrTimeout
	aiErrCanceled
	aiErrUnavailable
	aiErrServer
)

type aiToolError struct {
	Kind     aiToolErrorKind
	Code     int
	Message  string
	CanRetry bool
	Err      error
}

func (e *aiToolError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *aiToolError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type aiLoadState int

const (
	aiLoadIdle aiLoadState = iota
	aiLoadLoading
	aiLoadReady
	aiLoadError
)

type aiCardState int

const (
	aiStateIdle aiCardState = iota
	aiStateLoading
	aiStateReady
	aiStateError
)

type voiceToTextPhase int

const (
	v2tIdle voiceToTextPhase = iota
	v2tSubmitting
	v2tAwaitingResult
	v2tSuccess
	v2tError
)

type threadTranslateSetting struct {
	ThreadID string
	Type     int // 0 = 1-1, 1 = group
	Suggest  int // -1 = unset, 0 = off, 1 = on
	Auto     int // -1 = unset, 0 = off, 1 = on
	SrcLang  string
	DstLang  string
}

// inlineTranslation is read-only display data for timeline message bubbles.
// Original text is always kept separate from Translated text.
type inlineTranslation struct {
	ThreadID     model.ID
	MsgID        string
	State        aiCardState
	Original     string
	Translated   string
	SrcLang      string
	DstLang      string
	DetectedLang string
	Auto         bool
	Visible      bool
	StatusText   string
	Error        string
	ErrorKind    aiToolErrorKind
	CanRetry     bool
	ReqID        string
	UpdatedAt    time.Time
}

// inlineTranscript is read-only display data for timeline voice cards.
type inlineTranscript struct {
	ThreadID    model.ID
	MsgID       string
	SourceURL   string
	Phase       voiceToTextPhase
	Text        string
	IsTruncated bool
	Visible     bool
	StatusText  string
	Error       string
	ErrorKind   aiToolErrorKind
	CanRetry    bool
	ReqID       string
	UpdatedAt   time.Time
}

type translateBatchItem struct {
	MsgID    string
	ClientID string
	Text     string
}

type translateSuggestResult struct {
	ReqID      string
	Original   string
	Translated string
	SrcLang    string
	DstLang    string
	Pending    bool
}

type translateAPI interface {
	GetSetting(ctx context.Context) (json.RawMessage, error)
	UpdateSetting(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	Manual(ctx context.Context, text string, srcLang string, tgtLang string) (json.RawMessage, error)
	Auto(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	Suggest(ctx context.Context, payload map[string]any) (json.RawMessage, error)
	VoiceToText(ctx context.Context, payload map[string]any) (json.RawMessage, error)
}

type voiceSender interface {
	SendVoice(ctx context.Context, req zalo.SendVoiceReq) (*model.SendResult, error)
}

type aiToolsStore struct {
	mu               sync.Mutex
	settingsState    aiLoadState
	settingsErr      string
	settings         map[string]threadTranslateSetting
	translations     map[string]inlineTranslation
	translationOrder []string
	transcripts      map[string]inlineTranscript
	transcriptOrder  []string
	v2tByReq         map[string]string
	autoByReq        map[string]autoTranslatePending
	autoReqOrder     []string
	suggestByReq     map[string]translateSuggestResult
	suggestReqOrder  []string
	seq              atomic.Uint64
	now              func() time.Time
}

type autoTranslatePending struct {
	ThreadID model.ID
	SrcLang  string
	DstLang  string
	ByClient map[string]string
	ByGlobal map[string]string
	Order    []string
}

func newAIToolsStore() *aiToolsStore {
	return &aiToolsStore{
		settings:     make(map[string]threadTranslateSetting),
		translations: make(map[string]inlineTranslation),
		transcripts:  make(map[string]inlineTranscript),
		v2tByReq:     make(map[string]string),
		autoByReq:    make(map[string]autoTranslatePending),
		suggestByReq: make(map[string]translateSuggestResult),
		now:          time.Now,
	}
}

var aiTools = newAIToolsStore()

// aiTranslateBlockSharingCheck may be hooked by thread policy state (e.g.
// blockSharingActive) to block translation on BlockSharing-protected threads
// per upstream Zalo PC rules.
var aiTranslateBlockSharingCheck func(model.ID) bool

func isTranslateBlockedForThread(threadID model.ID) bool {
	return threadID != "" && aiTranslateBlockSharingCheck != nil && aiTranslateBlockSharingCheck(threadID)
}

func (s *aiToolsStore) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *aiToolsStore) nextReqID(prefix string) string {
	n := s.seq.Add(1)
	return fmt.Sprintf("pcw_%s_%d_%d", prefix, s.currentTime().UnixMilli(), n)
}

func (s *aiToolsStore) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settingsState = aiLoadIdle
	s.settingsErr = ""
	s.settings = make(map[string]threadTranslateSetting)
	s.translations = make(map[string]inlineTranslation)
	s.translationOrder = nil
	s.transcripts = make(map[string]inlineTranscript)
	s.transcriptOrder = nil
	s.v2tByReq = make(map[string]string)
	s.autoByReq = make(map[string]autoTranslatePending)
	s.autoReqOrder = nil
	s.suggestByReq = make(map[string]translateSuggestResult)
	s.suggestReqOrder = nil
}

func aiNormalizeTranslateLang(code string) (string, bool) {
	c := strings.ToLower(strings.TrimSpace(code))
	switch c {
	case "kr":
		c = "ko"
	case "zh-cn", "zh":
		c = "zh-hans"
	case "zh-tw":
		c = "zh-hant"
	}
	for _, lang := range translateLanguages {
		if lang.Code == c {
			return lang.Code, true
		}
	}
	return "", false
}

func aiValidateTranslatePair(srcLang, dstLang string, allowEmptySrc bool) (string, string, *aiToolError) {
	dstNorm, okDst := aiNormalizeTranslateLang(dstLang)
	if !okDst {
		return "", "", &aiToolError{Kind: aiErrUnsupportedLang, Message: "Ngôn ngữ đích chưa được hỗ trợ", CanRetry: false}
	}
	if strings.TrimSpace(srcLang) == "" {
		if allowEmptySrc {
			return "", dstNorm, nil
		}
		return "", "", &aiToolError{Kind: aiErrUnsupportedLang, Message: "Ngôn ngữ nguồn chưa được hỗ trợ", CanRetry: false}
	}
	srcNorm, okSrc := aiNormalizeTranslateLang(srcLang)
	if !okSrc {
		return "", "", &aiToolError{Kind: aiErrUnsupportedLang, Message: "Ngôn ngữ nguồn chưa được hỗ trợ", CanRetry: false}
	}
	if srcNorm == dstNorm {
		return "", "", &aiToolError{Kind: aiErrInvalidParams, Message: "Ngôn ngữ nguồn và đích không được trùng nhau", CanRetry: false}
	}
	pairBase := func(c string) string {
		if c == "zh-hant" {
			return "zh-hans"
		}
		return c
	}
	switch pairBase(srcNorm) + ":" + pairBase(dstNorm) {
	case "en:vi", "vi:en", "zh-hans:vi", "vi:zh-hans", "ko:vi", "vi:ko":
		return srcNorm, dstNorm, nil
	default:
		return "", "", &aiToolError{Kind: aiErrUnsupportedLang, Message: "Cặp ngôn ngữ dịch chưa được hỗ trợ", CanRetry: false}
	}
}

func translateLangLabel(code string) string {
	if norm, ok := aiNormalizeTranslateLang(code); ok {
		for _, lang := range translateLanguages {
			if lang.Code == norm {
				return lang.Label
			}
		}
	}
	if code == "" {
		return "Tự nhận diện"
	}
	return code
}

func normalizeAIThreadID(threadID model.ID) string {
	raw := strings.TrimSpace(threadID.String())
	raw = strings.TrimPrefix(raw, "u")
	raw = strings.TrimPrefix(raw, "g")
	return raw
}

func aiThreadType(isGroup bool) int {
	if isGroup {
		return 1
	}
	return 0
}

func aiMessageKey(threadID model.ID, msgID string) string {
	return normalizeAIThreadID(threadID) + ":" + strings.TrimSpace(msgID)
}

func classifyAIToolError(err error, isVoice bool) *aiToolError {
	if err == nil {
		return nil
	}
	var existing *aiToolError
	if errors.As(err, &existing) {
		return existing
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &aiToolError{Kind: aiErrTimeout, Message: "Quá thời gian phản hồi từ máy chủ", CanRetry: true, Err: err}
	}
	if errors.Is(err, context.Canceled) {
		return &aiToolError{Kind: aiErrCanceled, Message: "Đã hủy yêu cầu", CanRetry: true, Err: err}
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		lower := strings.ToLower(apiErr.Message)
		switch apiErr.ErrorCode {
		case 401, 403, 100, 101, 102, 200, 201:
			return &aiToolError{Kind: aiErrPermission, Code: apiErr.ErrorCode, Message: "Tài khoản chưa được cấp quyền dùng dịch vụ này", CanRetry: false, Err: err}
		case -69, 221, 429:
			return &aiToolError{Kind: aiErrRateLimit, Code: apiErr.ErrorCode, Message: "Bạn thao tác quá nhanh, vui lòng thử lại sau", CanRetry: true, Err: err}
		case 111, 114:
			return &aiToolError{Kind: aiErrInvalidParams, Code: apiErr.ErrorCode, Message: "Dữ liệu yêu cầu không hợp lệ", CanRetry: false, Err: err}
		case 118:
			return &aiToolError{Kind: aiErrTooLong, Code: apiErr.ErrorCode, Message: "Tin nhắn quá dài để dịch", CanRetry: false, Err: err}
		case 212:
			msg := "Không tìm thấy dữ liệu hoặc đã hết hạn"
			if isVoice {
				msg = "Không tìm thấy tệp âm thanh hoặc âm thanh đã hết hạn"
			}
			return &aiToolError{Kind: aiErrNotFound, Code: apiErr.ErrorCode, Message: msg, CanRetry: false, Err: err}
		case 277:
			return &aiToolError{Kind: aiErrThreadLimit, Code: apiErr.ErrorCode, Message: "Đã đạt giới hạn số hội thoại bật dịch tự động", CanRetry: false, Err: err}
		case 810:
			return &aiToolError{Kind: aiErrServiceBusy, Code: apiErr.ErrorCode, Message: "Dịch vụ đang bận, vui lòng thử lại", CanRetry: true, Err: err}
		case 834:
			return &aiToolError{Kind: aiErrUnsupportedLang, Code: apiErr.ErrorCode, Message: "Ngôn ngữ chưa được hỗ trợ", CanRetry: false, Err: err}
		case 835:
			return &aiToolError{Kind: aiErrCloudUnsupported, Code: apiErr.ErrorCode, Message: "Không hỗ trợ dịch trong Cloud của tôi", CanRetry: false, Err: err}
		}
		if strings.Contains(lower, "permission") || strings.Contains(lower, "forbidden") || strings.Contains(lower, "denied") || strings.Contains(lower, "not allowed") || strings.Contains(lower, "upgrade") || strings.Contains(lower, "pro") || strings.Contains(lower, "business") {
			return &aiToolError{Kind: aiErrPermission, Code: apiErr.ErrorCode, Message: "Tài khoản chưa được cấp quyền dùng dịch vụ này", CanRetry: false, Err: err}
		}
		if isVoice {
			return &aiToolError{Kind: aiErrServer, Code: apiErr.ErrorCode, Message: "Không chuyển được giọng nói thành chữ. Vui lòng thử lại.", CanRetry: true, Err: err}
		}
		return &aiToolError{Kind: aiErrServer, Code: apiErr.ErrorCode, Message: "Không dịch được nội dung. Vui lòng thử lại.", CanRetry: true, Err: err}
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "unavailable") || strings.Contains(lower, "offline") {
		return &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ hiện không khả dụng", CanRetry: true, Err: err}
	}
	if strings.Contains(lower, "permission") || strings.Contains(lower, "forbidden") || strings.Contains(lower, "unauthorized") {
		return &aiToolError{Kind: aiErrPermission, Message: "Tài khoản chưa được cấp quyền dùng dịch vụ này", CanRetry: false, Err: err}
	}
	if isVoice {
		return &aiToolError{Kind: aiErrServer, Message: "Không chuyển được giọng nói thành chữ. Vui lòng thử lại.", CanRetry: true, Err: err}
	}
	return &aiToolError{Kind: aiErrServer, Message: "Không dịch được nội dung. Vui lòng thử lại.", CanRetry: true, Err: err}
}

func parseIntField(m object, key string) (int, bool) {
	raw := bytes.TrimSpace(m[key])
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0, false
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return v, true
		}
	}
	return 0, false
}

func parseThreadSettingObj(obj object, fallbackThreadID string) (threadTranslateSetting, bool) {
	if len(obj) == 0 {
		return threadTranslateSetting{}, false
	}
	inner := obj
	if rawSettings := bytes.TrimSpace(obj["settings"]); len(rawSettings) > 0 {
		var nested object
		if json.Unmarshal(decodeObject(rawSettings), &nested) == nil && len(nested) > 0 {
			inner = nested
		}
	}
	tid := field(obj, "threadId", "thread_id", "id")
	if tid == "" {
		tid = fallbackThreadID
	}
	tid = normalizeAIThreadID(model.ID(tid))
	if tid == "" {
		return threadTranslateSetting{}, false
	}
	setting := threadTranslateSetting{
		ThreadID: tid,
		Suggest:  -1,
		Auto:     -1,
	}
	if typ, ok := parseIntField(obj, "type"); ok {
		setting.Type = typ
	}
	hasField := false
	if v, ok := parseIntField(inner, "suggest"); ok {
		setting.Suggest = v
		hasField = true
	}
	if v, ok := parseIntField(inner, "auto"); ok {
		setting.Auto = v
		hasField = true
	}
	if src := field(inner, "srcLang", "src_lang"); src != "" {
		if norm, ok := aiNormalizeTranslateLang(src); ok {
			setting.SrcLang = norm
		} else {
			setting.SrcLang = src
		}
		hasField = true
	}
	if dst := field(inner, "desLang", "dstLang", "tgtLang", "des_lang"); dst != "" {
		if norm, ok := aiNormalizeTranslateLang(dst); ok {
			setting.DstLang = norm
		} else {
			setting.DstLang = dst
		}
		hasField = true
	}
	if !hasField && field(obj, "threadId", "thread_id") == "" {
		return threadTranslateSetting{}, false
	}
	return setting, true
}

func parseTranslateSettings(raw json.RawMessage) []threadTranslateSetting {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil
	}
	var out []threadTranslateSetting
	var arr []json.RawMessage
	if json.Unmarshal(data, &arr) == nil {
		for _, item := range arr {
			var obj object
			if json.Unmarshal(decodeObject(item), &obj) == nil {
				if st, ok := parseThreadSettingObj(obj, ""); ok {
					out = append(out, st)
				}
			}
		}
		return out
	}
	var root object
	if json.Unmarshal(data, &root) != nil {
		return nil
	}
	for _, v := range root {
		var list []json.RawMessage
		if json.Unmarshal(decodeObject(v), &list) == nil && len(list) > 0 {
			for _, item := range list {
				var obj object
				if json.Unmarshal(decodeObject(item), &obj) == nil {
					if st, ok := parseThreadSettingObj(obj, ""); ok {
						out = append(out, st)
					}
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	if st, ok := parseThreadSettingObj(root, ""); ok {
		return []threadTranslateSetting{st}
	}
	for k, v := range root {
		var obj object
		if json.Unmarshal(decodeObject(v), &obj) == nil {
			if st, ok := parseThreadSettingObj(obj, k); ok {
				out = append(out, st)
			}
		}
	}
	return out
}

func extractTranslatedText(raw json.RawMessage) (translated string, detectedSrc string, reqID string) {
	var obj object
	if json.Unmarshal(decodeObject(raw), &obj) != nil {
		return "", "", ""
	}
	reqID = field(obj, "reqId", "req_id")
	detectedSrc = field(obj, "srcLang", "detectedLang", "sourceLang")
	translated = field(obj, "translatedText", "translation", "transText", "text")
	for _, k := range []string{"msg", "result", "transMsg", "translatedMsg", "data"} {
		if len(obj[k]) == 0 {
			continue
		}
		var nested object
		if json.Unmarshal(decodeObject(obj[k]), &nested) == nil {
			if translated == "" {
				translated = field(nested, "translatedText", "text", "translation", "transText")
			}
			if detectedSrc == "" {
				detectedSrc = field(nested, "srcLang", "detectedLang", "sourceLang")
			}
			if reqID == "" {
				reqID = field(nested, "reqId", "req_id")
			}
		}
	}
	if norm, ok := aiNormalizeTranslateLang(detectedSrc); ok {
		detectedSrc = norm
	}
	return strings.TrimSpace(translated), detectedSrc, reqID
}

func (s *aiToolsStore) putTranslationLocked(key string, rec inlineTranslation) {
	if s.translations == nil {
		s.translations = make(map[string]inlineTranslation)
	}
	if _, exists := s.translations[key]; !exists {
		s.translationOrder = append(s.translationOrder, key)
	}
	s.translations[key] = rec
	for len(s.translationOrder) > maxAIToolEntries {
		evict := s.translationOrder[0]
		s.translationOrder = s.translationOrder[1:]
		delete(s.translations, evict)
	}
}

func (s *aiToolsStore) putTranscriptLocked(key string, rec inlineTranscript) {
	if s.transcripts == nil {
		s.transcripts = make(map[string]inlineTranscript)
	}
	if _, exists := s.transcripts[key]; !exists {
		s.transcriptOrder = append(s.transcriptOrder, key)
	}
	s.transcripts[key] = rec
	for len(s.transcriptOrder) > maxAIToolEntries {
		evict := s.transcriptOrder[0]
		s.transcriptOrder = s.transcriptOrder[1:]
		if old, ok := s.transcripts[evict]; ok && old.ReqID != "" {
			delete(s.v2tByReq, old.ReqID)
		}
		delete(s.transcripts, evict)
	}
}

func (s *aiToolsStore) putAutoReqLocked(reqID string, pending autoTranslatePending) {
	if s.autoByReq == nil {
		s.autoByReq = make(map[string]autoTranslatePending)
	}
	if _, exists := s.autoByReq[reqID]; !exists {
		s.autoReqOrder = append(s.autoReqOrder, reqID)
	}
	s.autoByReq[reqID] = pending
	for len(s.autoByReq) > maxAIToolReqEntries && len(s.autoReqOrder) > 0 {
		evict := s.autoReqOrder[0]
		s.autoReqOrder = s.autoReqOrder[1:]
		delete(s.autoByReq, evict)
	}
	if len(s.autoReqOrder) > maxAIToolReqEntries*2 {
		compacted := s.autoReqOrder[:0]
		for _, id := range s.autoReqOrder {
			if _, ok := s.autoByReq[id]; ok {
				compacted = append(compacted, id)
			}
		}
		s.autoReqOrder = compacted
	}
}

func (s *aiToolsStore) deleteAutoReqLocked(reqID string) {
	delete(s.autoByReq, reqID)
	if len(s.autoByReq) == 0 {
		s.autoReqOrder = nil
	}
}

func (s *aiToolsStore) putSuggestReqLocked(reqID string, res translateSuggestResult) {
	if s.suggestByReq == nil {
		s.suggestByReq = make(map[string]translateSuggestResult)
	}
	if _, exists := s.suggestByReq[reqID]; !exists {
		s.suggestReqOrder = append(s.suggestReqOrder, reqID)
	}
	s.suggestByReq[reqID] = res
	for len(s.suggestByReq) > maxAIToolReqEntries && len(s.suggestReqOrder) > 0 {
		evict := s.suggestReqOrder[0]
		s.suggestReqOrder = s.suggestReqOrder[1:]
		delete(s.suggestByReq, evict)
	}
	if len(s.suggestReqOrder) > maxAIToolReqEntries*2 {
		compacted := s.suggestReqOrder[:0]
		for _, id := range s.suggestReqOrder {
			if _, ok := s.suggestByReq[id]; ok {
				compacted = append(compacted, id)
			}
		}
		s.suggestReqOrder = compacted
	}
}

func (s *aiToolsStore) loadSettings(ctx context.Context, svc translateAPI) ([]threadTranslateSetting, error) {
	if svc == nil {
		ae := &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ dịch hiện không khả dụng", CanRetry: true}
		s.mu.Lock()
		s.settingsState = aiLoadError
		s.settingsErr = ae.Message
		s.mu.Unlock()
		return nil, ae
	}
	s.mu.Lock()
	s.settingsState = aiLoadLoading
	s.settingsErr = ""
	s.mu.Unlock()

	raw, err := svc.GetSetting(ctx)
	if err != nil {
		ae := classifyAIToolError(err, false)
		s.mu.Lock()
		// Preserve previously loaded thread settings on reload error.
		s.settingsState = aiLoadError
		s.settingsErr = ae.Message
		s.mu.Unlock()
		return nil, ae
	}
	parsed := parseTranslateSettings(raw)
	s.mu.Lock()
	next := make(map[string]threadTranslateSetting, len(parsed))
	for _, st := range parsed {
		next[st.ThreadID] = st
	}
	s.settings = next
	s.settingsState = aiLoadReady
	s.settingsErr = ""
	s.mu.Unlock()
	return parsed, nil
}

func (s *aiToolsStore) getThreadSetting(threadID model.ID) (threadTranslateSetting, bool) {
	tid := normalizeAIThreadID(threadID)
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.settings[tid]
	return st, ok
}

func (s *aiToolsStore) settingLoadStatus() (aiLoadState, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settingsState, s.settingsErr
}

func (s *aiToolsStore) updateThreadSetting(ctx context.Context, svc translateAPI, setting threadTranslateSetting) (threadTranslateSetting, error) {
	tid := normalizeAIThreadID(model.ID(setting.ThreadID))
	if tid == "" {
		return threadTranslateSetting{}, &aiToolError{Kind: aiErrInvalidParams, Message: "Thiếu mã hội thoại", CanRetry: false}
	}
	setting.ThreadID = tid
	patch := map[string]any{}
	if setting.Suggest == 0 || setting.Suggest == 1 {
		patch["suggest"] = setting.Suggest
	}
	if setting.Auto == 0 || setting.Auto == 1 {
		patch["auto"] = setting.Auto
	}
	hasSrc := strings.TrimSpace(setting.SrcLang) != ""
	hasDst := strings.TrimSpace(setting.DstLang) != ""
	if hasSrc != hasDst {
		return threadTranslateSetting{}, &aiToolError{Kind: aiErrInvalidParams, Message: "Cần chọn cả ngôn ngữ nguồn và ngôn ngữ đích", CanRetry: false}
	}
	if hasSrc && hasDst {
		srcNorm, dstNorm, pairErr := aiValidateTranslatePair(setting.SrcLang, setting.DstLang, false)
		if pairErr != nil {
			return threadTranslateSetting{}, pairErr
		}
		setting.SrcLang, setting.DstLang = srcNorm, dstNorm
		patch["srcLang"] = srcNorm
		patch["desLang"] = dstNorm
	}
	if len(patch) == 0 {
		return threadTranslateSetting{}, &aiToolError{Kind: aiErrInvalidParams, Message: "Chưa có thay đổi cài đặt dịch", CanRetry: false}
	}
	if svc == nil {
		return threadTranslateSetting{}, &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ dịch hiện không khả dụng", CanRetry: true}
	}
	payload := map[string]any{
		"threadId": tid,
		"type":     setting.Type,
		"settings": patch,
	}
	if _, err := svc.UpdateSetting(ctx, payload); err != nil {
		return threadTranslateSetting{}, classifyAIToolError(err, false)
	}
	s.mu.Lock()
	merged := s.settings[tid]
	merged.ThreadID = tid
	merged.Type = setting.Type
	if setting.Suggest == 0 || setting.Suggest == 1 {
		merged.Suggest = setting.Suggest
	}
	if setting.Auto == 0 || setting.Auto == 1 {
		merged.Auto = setting.Auto
	}
	if setting.SrcLang != "" && setting.DstLang != "" {
		merged.SrcLang = setting.SrcLang
		merged.DstLang = setting.DstLang
	}
	s.settings[tid] = merged
	if s.settingsState == aiLoadIdle {
		s.settingsState = aiLoadReady
	}
	s.mu.Unlock()
	return merged, nil
}

func (s *aiToolsStore) translateManual(ctx context.Context, svc translateAPI, threadID model.ID, msgID, text, srcLang, dstLang string) (inlineTranslation, error) {
	if isTranslateBlockedForThread(threadID) {
		ae := &aiToolError{Kind: aiErrPermission, Message: "Hội thoại đang bật chặn chia sẻ, không thể dịch tin nhắn", CanRetry: false}
		return inlineTranslation{ThreadID: threadID, MsgID: msgID, State: aiStateError, Error: ae.Message, ErrorKind: ae.Kind, CanRetry: false, StatusText: ae.Message}, ae
	}
	original := strings.TrimSpace(text)
	if original == "" {
		ae := &aiToolError{Kind: aiErrInvalidParams, Message: "Tin nhắn trống, không thể dịch", CanRetry: false}
		return inlineTranslation{ThreadID: threadID, MsgID: msgID, State: aiStateError, Error: ae.Message, ErrorKind: ae.Kind, CanRetry: false, StatusText: ae.Message}, ae
	}
	srcNorm, dstNorm, pairErr := aiValidateTranslatePair(srcLang, dstLang, true)
	if pairErr != nil {
		return inlineTranslation{ThreadID: threadID, MsgID: msgID, State: aiStateError, Error: pairErr.Message, ErrorKind: pairErr.Kind, CanRetry: pairErr.CanRetry, StatusText: pairErr.Message}, pairErr
	}
	key := aiMessageKey(threadID, msgID)
	loading := inlineTranslation{
		ThreadID:   threadID,
		MsgID:      msgID,
		State:      aiStateLoading,
		Original:   original,
		SrcLang:    srcNorm,
		DstLang:    dstNorm,
		Visible:    true,
		StatusText: "Đang dịch sang " + translateLangLabel(dstNorm) + "…",
		UpdatedAt:  s.currentTime(),
	}
	if msgID != "" {
		s.mu.Lock()
		s.putTranslationLocked(key, loading)
		s.mu.Unlock()
	}
	if svc == nil {
		ae := &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ dịch hiện không khả dụng", CanRetry: true}
		failed := loading
		failed.State, failed.Error, failed.ErrorKind, failed.CanRetry, failed.StatusText = aiStateError, ae.Message, ae.Kind, ae.CanRetry, ae.Message
		if msgID != "" {
			s.mu.Lock()
			s.putTranslationLocked(key, failed)
			s.mu.Unlock()
		}
		return failed, ae
	}
	raw, err := svc.Manual(ctx, original, srcNorm, dstNorm)
	if err != nil {
		ae := classifyAIToolError(err, false)
		failed := loading
		failed.State, failed.Error, failed.ErrorKind, failed.CanRetry, failed.StatusText, failed.UpdatedAt = aiStateError, ae.Message, ae.Kind, ae.CanRetry, ae.Message, s.currentTime()
		if msgID != "" {
			s.mu.Lock()
			s.putTranslationLocked(key, failed)
			s.mu.Unlock()
		}
		return failed, ae
	}
	translated, detected, reqID := extractTranslatedText(raw)
	if translated == "" {
		ae := &aiToolError{Kind: aiErrServer, Message: "Máy chủ không trả về nội dung bản dịch", CanRetry: true}
		failed := loading
		failed.State, failed.Error, failed.ErrorKind, failed.CanRetry, failed.StatusText, failed.UpdatedAt = aiStateError, ae.Message, ae.Kind, ae.CanRetry, ae.Message, s.currentTime()
		if msgID != "" {
			s.mu.Lock()
			s.putTranslationLocked(key, failed)
			s.mu.Unlock()
		}
		return failed, ae
	}
	ready := inlineTranslation{
		ThreadID:     threadID,
		MsgID:        msgID,
		State:        aiStateReady,
		Original:     original,
		Translated:   translated,
		SrcLang:      srcNorm,
		DstLang:      dstNorm,
		DetectedLang: detected,
		Visible:      true,
		StatusText:   "Đã dịch sang " + translateLangLabel(dstNorm),
		ReqID:        reqID,
		UpdatedAt:    s.currentTime(),
	}
	if msgID != "" {
		s.mu.Lock()
		s.putTranslationLocked(key, ready)
		s.mu.Unlock()
	}
	return ready, nil
}

func (s *aiToolsStore) translateAuto(ctx context.Context, svc translateAPI, threadID model.ID, isGroup bool, srcLang, dstLang string, items []translateBatchItem) (string, []inlineTranslation, error) {
	if isTranslateBlockedForThread(threadID) {
		return "", nil, &aiToolError{Kind: aiErrPermission, Message: "Hội thoại đang bật chặn chia sẻ, không thể dịch tin nhắn", CanRetry: false}
	}
	tid := normalizeAIThreadID(threadID)
	if tid == "" {
		return "", nil, &aiToolError{Kind: aiErrInvalidParams, Message: "Thiếu mã hội thoại", CanRetry: false}
	}
	if len(items) == 0 {
		return "", nil, &aiToolError{Kind: aiErrInvalidParams, Message: "Danh sách tin nhắn cần dịch trống", CanRetry: false}
	}
	if len(items) > maxAutoTranslateLen {
		return "", nil, &aiToolError{Kind: aiErrInvalidParams, Message: fmt.Sprintf("Vượt quá giới hạn %d tin nhắn mỗi lượt dịch tự động", maxAutoTranslateLen), CanRetry: false}
	}
	srcNorm, dstNorm, pairErr := aiValidateTranslatePair(srcLang, dstLang, false)
	if pairErr != nil {
		return "", nil, pairErr
	}
	msgs := make([]map[string]any, 0, len(items))
	pending := autoTranslatePending{
		ThreadID: threadID,
		SrcLang:  srcNorm,
		DstLang:  dstNorm,
		ByClient: make(map[string]string, len(items)),
		ByGlobal: make(map[string]string, len(items)),
		Order:    make([]string, 0, len(items)),
	}
	for i, it := range items {
		txt := strings.TrimSpace(it.Text)
		if txt == "" {
			return "", nil, &aiToolError{Kind: aiErrInvalidParams, Message: fmt.Sprintf("Tin nhắn thứ %d trống", i+1), CanRetry: false}
		}
		entry := map[string]any{"text": txt}
		meta := map[string]any{}
		if strings.TrimSpace(it.ClientID) != "" {
			meta["cmi"] = strings.TrimSpace(it.ClientID)
		}
		if strings.TrimSpace(it.MsgID) != "" {
			meta["gmi"] = strings.TrimSpace(it.MsgID)
		}
		if len(meta) > 0 {
			entry["metadata"] = meta
		}
		msgs = append(msgs, entry)
		msgKeyID := strings.TrimSpace(it.MsgID)
		if msgKeyID == "" {
			msgKeyID = strings.TrimSpace(it.ClientID)
		}
		key := aiMessageKey(threadID, msgKeyID)
		pending.Order = append(pending.Order, key)
		if cmi := strings.TrimSpace(it.ClientID); cmi != "" {
			pending.ByClient[cmi] = key
		}
		if gmi := strings.TrimSpace(it.MsgID); gmi != "" {
			pending.ByGlobal[gmi] = key
		}
	}
	if svc == nil {
		return "", nil, &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ dịch hiện không khả dụng", CanRetry: true}
	}
	reqID := s.nextReqID("auto")
	now := s.currentTime()
	s.mu.Lock()
	for i, key := range pending.Order {
		msgID := strings.TrimSpace(items[i].MsgID)
		if msgID == "" {
			msgID = strings.TrimSpace(items[i].ClientID)
		}
		s.putTranslationLocked(key, inlineTranslation{
			ThreadID:   threadID,
			MsgID:      msgID,
			State:      aiStateLoading,
			Original:   strings.TrimSpace(items[i].Text),
			SrcLang:    srcNorm,
			DstLang:    dstNorm,
			Auto:       true,
			Visible:    true,
			StatusText: "Đang dịch tự động…",
			ReqID:      reqID,
			UpdatedAt:  now,
		})
	}
	s.putAutoReqLocked(reqID, pending)
	s.mu.Unlock()

	payload := map[string]any{
		"reqId":    reqID,
		"threadId": tid,
		"type":     aiThreadType(isGroup),
		"srcLang":  srcNorm,
		"desLang":  dstNorm,
		"msgs":     msgs,
	}
	raw, err := svc.Auto(ctx, payload)
	if err != nil {
		ae := classifyAIToolError(err, false)
		s.mu.Lock()
		s.deleteAutoReqLocked(reqID)
		for _, key := range pending.Order {
			if rec, ok := s.translations[key]; ok && rec.ReqID == reqID {
				rec.State, rec.Error, rec.ErrorKind, rec.CanRetry, rec.StatusText, rec.UpdatedAt = aiStateError, ae.Message, ae.Kind, ae.CanRetry, ae.Message, s.currentTime()
				s.translations[key] = rec
			}
		}
		s.mu.Unlock()
		return reqID, nil, ae
	}
	// Support synchronous batch responses as well as async push delivery.
	resolved := s.applyAutoTranslatePayload(reqID, raw)
	return reqID, resolved, nil
}

func (s *aiToolsStore) applyAutoTranslatePayload(fallbackReqID string, raw json.RawMessage) []inlineTranslation {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil
	}
	var obj object
	if json.Unmarshal(data, &obj) != nil {
		return nil
	}
	body := obj
	if rawBody := bytes.TrimSpace(obj["body"]); len(rawBody) > 0 {
		var nested object
		if json.Unmarshal(decodeObject(rawBody), &nested) == nil {
			body = nested
		}
	}
	reqID := field(body, "reqId", "req_id")
	if reqID == "" {
		reqID = field(obj, "reqId", "req_id")
	}
	if reqID == "" {
		reqID = fallbackReqID
	}
	if errCode, ok := parseIntField(obj, "err"); ok && errCode != 0 {
		ae := classifyAIToolError(&zalo.APIError{ErrorCode: errCode}, false)
		s.mu.Lock()
		defer s.mu.Unlock()
		pending, exists := s.autoByReq[reqID]
		if !exists {
			return nil
		}
		s.deleteAutoReqLocked(reqID)
		var out []inlineTranslation
		for _, key := range pending.Order {
			if rec, ok := s.translations[key]; ok {
				rec.State, rec.Error, rec.ErrorKind, rec.CanRetry, rec.StatusText, rec.UpdatedAt = aiStateError, ae.Message, ae.Kind, ae.CanRetry, ae.Message, s.currentTime()
				s.translations[key] = rec
				out = append(out, rec)
			}
		}
		return out
	}
	var msgArr []json.RawMessage
	for _, k := range []string{"msgs", "items", "results"} {
		if len(body[k]) > 0 && json.Unmarshal(decodeObject(body[k]), &msgArr) == nil && len(msgArr) > 0 {
			break
		}
	}
	if len(msgArr) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pending, exists := s.autoByReq[reqID]
	if !exists {
		return nil
	}
	s.deleteAutoReqLocked(reqID)
	var out []inlineTranslation
	now := s.currentTime()
	for idx, entryRaw := range msgArr {
		var entry object
		if json.Unmarshal(decodeObject(entryRaw), &entry) != nil {
			continue
		}
		translated := strings.TrimSpace(field(entry, "text", "translatedText", "translation"))
		var key string
		if len(entry["metadata"]) > 0 {
			var meta object
			if json.Unmarshal(decodeObject(entry["metadata"]), &meta) == nil {
				if gmi := field(meta, "gmi"); gmi != "" {
					key = pending.ByGlobal[gmi]
				}
				if key == "" {
					if cmi := field(meta, "cmi"); cmi != "" {
						key = pending.ByClient[cmi]
					}
				}
			}
		}
		if key == "" && idx < len(pending.Order) {
			key = pending.Order[idx]
		}
		if key == "" {
			continue
		}
		rec, ok := s.translations[key]
		if !ok {
			continue
		}
		if translated == "" {
			rec.State = aiStateError
			rec.Error = "Không nhận được bản dịch"
			rec.ErrorKind = aiErrServer
			rec.CanRetry = true
			rec.StatusText = rec.Error
		} else {
			rec.State = aiStateReady
			rec.Translated = translated
			rec.Error = ""
			rec.ErrorKind = aiErrNone
			rec.CanRetry = false
			rec.StatusText = "Dịch tự động · " + translateLangLabel(rec.DstLang)
		}
		rec.UpdatedAt = now
		s.translations[key] = rec
		out = append(out, rec)
	}
	return out
}

func (s *aiToolsStore) translateSuggest(ctx context.Context, svc translateAPI, threadID model.ID, isGroup bool, text, srcLang, dstLang string) (translateSuggestResult, error) {
	if isTranslateBlockedForThread(threadID) {
		return translateSuggestResult{}, &aiToolError{Kind: aiErrPermission, Message: "Hội thoại đang bật chặn chia sẻ, không thể dịch tin nhắn", CanRetry: false}
	}
	tid := normalizeAIThreadID(threadID)
	if tid == "" {
		return translateSuggestResult{}, &aiToolError{Kind: aiErrInvalidParams, Message: "Thiếu mã hội thoại", CanRetry: false}
	}
	original := strings.TrimSpace(text)
	if original == "" {
		return translateSuggestResult{}, &aiToolError{Kind: aiErrInvalidParams, Message: "Nội dung gợi ý dịch trống", CanRetry: false}
	}
	srcNorm, dstNorm, pairErr := aiValidateTranslatePair(srcLang, dstLang, false)
	if pairErr != nil {
		return translateSuggestResult{}, pairErr
	}
	if svc == nil {
		return translateSuggestResult{}, &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ dịch hiện không khả dụng", CanRetry: true}
	}
	reqID := s.nextReqID("suggest")
	payload := map[string]any{
		"reqId":    reqID,
		"threadId": tid,
		"type":     aiThreadType(isGroup),
		"srcLang":  srcNorm,
		"desLang":  dstNorm,
		"msg":      map[string]any{"text": original},
	}
	raw, err := svc.Suggest(ctx, payload)
	if err != nil {
		return translateSuggestResult{}, classifyAIToolError(err, false)
	}
	translated, _, respReqID := extractTranslatedText(raw)
	if respReqID != "" {
		reqID = respReqID
	}
	res := translateSuggestResult{
		ReqID:      reqID,
		Original:   original,
		Translated: translated,
		SrcLang:    srcNorm,
		DstLang:    dstNorm,
		Pending:    translated == "",
	}
	s.mu.Lock()
	s.putSuggestReqLocked(reqID, res)
	s.mu.Unlock()
	return res, nil
}

// applyTranslateControlEvent integrates asynchronous Zalo translate control pushes
// ("update_setting", "translate_incoming_resp", "suggest_translate_resp").
func (s *aiToolsStore) applyTranslateControlEvent(act string, raw json.RawMessage) bool {
	switch strings.TrimSpace(act) {
	case "update_setting":
		parsed := parseTranslateSettings(raw)
		if len(parsed) == 0 {
			return false
		}
		s.mu.Lock()
		for _, st := range parsed {
			s.settings[st.ThreadID] = st
		}
		if s.settingsState == aiLoadIdle {
			s.settingsState = aiLoadReady
		}
		s.mu.Unlock()
		return true
	case "translate_incoming_resp":
		return len(s.applyAutoTranslatePayload("", raw)) > 0
	case "suggest_translate_resp":
		var obj object
		if json.Unmarshal(decodeObject(raw), &obj) != nil {
			return false
		}
		body := obj
		if rawBody := bytes.TrimSpace(obj["body"]); len(rawBody) > 0 {
			var nested object
			if json.Unmarshal(decodeObject(rawBody), &nested) == nil {
				body = nested
			}
		}
		reqID := field(body, "reqId", "req_id")
		if reqID == "" {
			return false
		}
		translated, _, _ := extractTranslatedText(raw)
		if translated == "" {
			if bodyBytes, err := json.Marshal(body); err == nil {
				translated, _, _ = extractTranslatedText(bodyBytes)
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cur, ok := s.suggestByReq[reqID]
		if !ok {
			return false
		}
		cur.Translated = translated
		cur.Pending = false
		s.suggestByReq[reqID] = cur
		return true
	default:
		return false
	}
}

func (s *aiToolsStore) getSuggestResult(reqID string) (translateSuggestResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.suggestByReq[reqID]
	return r, ok
}

func (s *aiToolsStore) requestVoiceToText(ctx context.Context, svc translateAPI, threadID model.ID, msgID, sourceURL string) (inlineTranscript, error) {
	msgID = strings.TrimSpace(msgID)
	if msgID == "" {
		ae := &aiToolError{Kind: aiErrInvalidParams, Message: "Thiếu mã tin nhắn thoại", CanRetry: false}
		return inlineTranscript{ThreadID: threadID, Phase: v2tError, Error: ae.Message, ErrorKind: ae.Kind, CanRetry: false, StatusText: ae.Message}, ae
	}
	sourceURL = strings.TrimSpace(sourceURL)
	if !mediaURL(sourceURL) {
		ae := &aiToolError{Kind: aiErrInvalidParams, Message: "Liên kết tin nhắn thoại không hợp lệ", CanRetry: false}
		return inlineTranscript{ThreadID: threadID, MsgID: msgID, SourceURL: sourceURL, Phase: v2tError, Error: ae.Message, ErrorKind: ae.Kind, CanRetry: false, StatusText: ae.Message}, ae
	}
	key := aiMessageKey(threadID, msgID)
	submitting := inlineTranscript{
		ThreadID:   threadID,
		MsgID:      msgID,
		SourceURL:  sourceURL,
		Phase:      v2tSubmitting,
		Visible:    true,
		StatusText: "Đang chuyển giọng nói thành chữ…",
		UpdatedAt:  s.currentTime(),
	}
	s.mu.Lock()
	if existing, ok := s.transcripts[key]; ok && existing.Phase == v2tSuccess && existing.Text != "" {
		existing.Visible = true
		s.transcripts[key] = existing
		s.mu.Unlock()
		return existing, nil
	}
	if existing, ok := s.transcripts[key]; ok && existing.ReqID != "" {
		delete(s.v2tByReq, existing.ReqID)
	}
	s.putTranscriptLocked(key, submitting)
	s.mu.Unlock()

	if svc == nil {
		ae := &aiToolError{Kind: aiErrUnavailable, Message: "Dịch vụ chuyển giọng nói thành chữ hiện không khả dụng", CanRetry: true}
		failed := submitting
		failed.Phase, failed.Error, failed.ErrorKind, failed.CanRetry, failed.StatusText = v2tError, ae.Message, ae.Kind, ae.CanRetry, ae.Message
		s.mu.Lock()
		s.putTranscriptLocked(key, failed)
		s.mu.Unlock()
		return failed, ae
	}

	raw, err := svc.VoiceToText(ctx, map[string]any{"url": sourceURL})
	if err != nil {
		ae := classifyAIToolError(err, true)
		failed := submitting
		failed.Phase, failed.Error, failed.ErrorKind, failed.CanRetry, failed.StatusText, failed.UpdatedAt = v2tError, ae.Message, ae.Kind, ae.CanRetry, ae.Message, s.currentTime()
		s.mu.Lock()
		s.putTranscriptLocked(key, failed)
		s.mu.Unlock()
		return failed, ae
	}

	var obj object
	_ = json.Unmarshal(decodeObject(raw), &obj)
	text := strings.TrimSpace(field(obj, "text", "content", "transcript"))
	reqID := strings.TrimSpace(field(obj, "req_id", "reqId"))
	hasMore := false
	if v, ok := parseIntField(obj, "has_more"); ok {
		hasMore = v != 0
	} else if len(obj["has_more"]) > 0 {
		var b bool
		if json.Unmarshal(obj["has_more"], &b) == nil {
			hasMore = b
		}
	}
	if text != "" {
		done := inlineTranscript{
			ThreadID:    threadID,
			MsgID:       msgID,
			SourceURL:   sourceURL,
			Phase:       v2tSuccess,
			Text:        text,
			IsTruncated: hasMore,
			Visible:     true,
			StatusText:  "Đã chuyển thành văn bản",
			ReqID:       reqID,
			UpdatedAt:   s.currentTime(),
		}
		if hasMore {
			done.StatusText = "Đã chuyển thành văn bản (một phần)"
		}
		s.mu.Lock()
		s.putTranscriptLocked(key, done)
		s.mu.Unlock()
		return done, nil
	}
	if reqID != "" {
		awaiting := inlineTranscript{
			ThreadID:   threadID,
			MsgID:      msgID,
			SourceURL:  sourceURL,
			Phase:      v2tAwaitingResult,
			Visible:    true,
			StatusText: "Đang nhận dạng giọng nói…",
			ReqID:      reqID,
			UpdatedAt:  s.currentTime(),
		}
		s.mu.Lock()
		s.putTranscriptLocked(key, awaiting)
		s.v2tByReq[reqID] = key
		s.mu.Unlock()
		return awaiting, nil
	}
	ae := &aiToolError{Kind: aiErrNoText, Message: "Không nhận diện được lời nói trong tin nhắn thoại", CanRetry: false}
	failed := submitting
	failed.Phase, failed.Error, failed.ErrorKind, failed.CanRetry, failed.StatusText, failed.UpdatedAt = v2tError, ae.Message, ae.Kind, ae.CanRetry, ae.Message, s.currentTime()
	s.mu.Lock()
	s.putTranscriptLocked(key, failed)
	s.mu.Unlock()
	return failed, ae
}

// applyVoiceToTextPush processes upstream `convert_finish` push payloads:
// {"req_id": "...", "has_more": bool, "url": "...", "err": int, "text": "..."}.
func (s *aiToolsStore) applyVoiceToTextPush(raw json.RawMessage) (inlineTranscript, bool) {
	var obj object
	if json.Unmarshal(decodeObject(raw), &obj) != nil {
		return inlineTranscript{}, false
	}
	reqID := strings.TrimSpace(field(obj, "req_id", "reqId"))
	if reqID == "" {
		return inlineTranscript{}, false
	}
	errCode, hasErr := parseIntField(obj, "err")
	if !hasErr {
		errCode, _ = parseIntField(obj, "errorCode")
	}
	text := strings.TrimSpace(field(obj, "text", "content", "transcript"))
	hasMore := false
	if len(obj["has_more"]) > 0 {
		var b bool
		if json.Unmarshal(obj["has_more"], &b) == nil {
			hasMore = b
		} else if n, ok := parseIntField(obj, "has_more"); ok {
			hasMore = n != 0
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.v2tByReq[reqID]
	if !ok {
		return inlineTranscript{}, false
	}
	rec, exists := s.transcripts[key]
	if !exists || rec.Phase != v2tAwaitingResult || rec.ReqID != reqID {
		delete(s.v2tByReq, reqID)
		return inlineTranscript{}, false
	}
	delete(s.v2tByReq, reqID)
	rec.UpdatedAt = s.currentTime()
	if errCode == 0 && text != "" {
		rec.Phase = v2tSuccess
		rec.Text = text
		rec.IsTruncated = hasMore
		rec.Error = ""
		rec.ErrorKind = aiErrNone
		rec.CanRetry = false
		rec.StatusText = "Đã chuyển thành văn bản"
		if hasMore {
			rec.StatusText = "Đã chuyển thành văn bản (một phần)"
		}
	} else if errCode == 0 {
		rec.Phase = v2tError
		rec.Error = "Không nhận diện được lời nói trong tin nhắn thoại"
		rec.ErrorKind = aiErrNoText
		rec.CanRetry = false
		rec.StatusText = rec.Error
	} else {
		ae := classifyAIToolError(&zalo.APIError{ErrorCode: errCode}, true)
		rec.Phase = v2tError
		rec.Error = ae.Message
		rec.ErrorKind = ae.Kind
		rec.CanRetry = ae.CanRetry
		rec.StatusText = ae.Message
	}
	s.transcripts[key] = rec
	wakeUI()
	return rec, true
}

func (s *aiToolsStore) timeoutVoiceToText(reqID string) (inlineTranscript, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, ok := s.v2tByReq[reqID]
	if !ok {
		return inlineTranscript{}, false
	}
	rec, exists := s.transcripts[key]
	if !exists || rec.Phase != v2tAwaitingResult || rec.ReqID != reqID {
		delete(s.v2tByReq, reqID)
		return inlineTranscript{}, false
	}
	delete(s.v2tByReq, reqID)
	rec.Phase = v2tError
	rec.Error = "Quá thời gian nhận dạng giọng nói. Vui lòng thử lại."
	rec.ErrorKind = aiErrTimeout
	rec.CanRetry = true
	rec.StatusText = rec.Error
	rec.UpdatedAt = s.currentTime()
	s.transcripts[key] = rec
	wakeUI()
	return rec, true
}

func (s *aiToolsStore) toggleTranslationVisible(threadID model.ID, msgID string) (inlineTranslation, bool) {
	key := aiMessageKey(threadID, msgID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.translations[key]
	if !ok {
		return inlineTranslation{}, false
	}
	rec.Visible = !rec.Visible
	s.translations[key] = rec
	return rec, true
}

func (s *aiToolsStore) toggleTranscriptVisible(threadID model.ID, msgID string) (inlineTranscript, bool) {
	key := aiMessageKey(threadID, msgID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.transcripts[key]
	if !ok {
		return inlineTranscript{}, false
	}
	rec.Visible = !rec.Visible
	s.transcripts[key] = rec
	wakeUI()
	return rec, true
}

func (s *aiToolsStore) clearMessage(threadID model.ID, msgID string) {
	key := aiMessageKey(threadID, msgID)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.translations, key)
	if old, ok := s.transcripts[key]; ok {
		if old.ReqID != "" {
			delete(s.v2tByReq, old.ReqID)
		}
		delete(s.transcripts, key)
	}
}

func (s *aiToolsStore) getInlineTranslation(threadID model.ID, m inbox.Message) (inlineTranslation, bool) {
	if m.ID == "" || m.Recalled || m.Expire(s.currentTime().UnixMilli()) {
		return inlineTranslation{}, false
	}
	key := aiMessageKey(threadID, m.ID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.translations[key]
	if !ok || !rec.Visible {
		return inlineTranslation{}, false
	}
	return rec, true
}

func (s *aiToolsStore) getInlineTranscript(threadID model.ID, m inbox.Message) (inlineTranscript, bool) {
	if m.ID == "" || m.Recalled || m.Expire(s.currentTime().UnixMilli()) {
		return inlineTranscript{}, false
	}
	key := aiMessageKey(threadID, m.ID)
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.transcripts[key]
	if !ok || !rec.Visible {
		return inlineTranscript{}, false
	}
	return rec, true
}

// inlineMessageTranslation returns inline translation display data for timeline cards.
func inlineMessageTranslation(threadID model.ID, m inbox.Message) (inlineTranslation, bool) {
	return aiTools.getInlineTranslation(threadID, m)
}

// inlineVoiceTranscript returns inline voice-to-text display data for timeline voice cards.
func inlineVoiceTranscript(threadID model.ID, m inbox.Message) (inlineTranscript, bool) {
	return aiTools.getInlineTranscript(threadID, m)
}

// inlineVoiceTranscriptRecord returns any cached voice-to-text record regardless of visibility.
func inlineVoiceTranscriptRecord(threadID model.ID, m inbox.Message) (inlineTranscript, bool) {
	if m.ID == "" || m.Recalled || m.Expire(aiTools.currentTime().UnixMilli()) {
		return inlineTranscript{}, false
	}
	key := aiMessageKey(threadID, m.ID)
	aiTools.mu.Lock()
	defer aiTools.mu.Unlock()
	rec, ok := aiTools.transcripts[key]
	return rec, ok
}

func activeVoiceVTTThreadID() model.ID {
	tid, _ := currentSelectedThread()
	if tid == "" {
		tid = "local"
	}
	return tid
}

// toggleInlineVoiceToText handles clicking the VoiceToText_PR_24_Line / Chevron_Up_24_Line
// button directly on a timeline voice bubble (expand/collapse or request VTT inline).
func toggleInlineVoiceToText(m inbox.Message, c inbox.Card) bool {
	if m.Recalled || m.Expire(time.Now().UnixMilli()) {
		return false
	}
	mid := messageStateKey(m)
	if mid == "" {
		return false
	}
	link := c.URL
	if link == "" && c.Voice != nil {
		link = c.Voice.URL
	}
	threadID := activeVoiceVTTThreadID()
	if rec, ok := inlineVoiceTranscriptRecord(threadID, m); ok {
		if rec.Phase == v2tSuccess || rec.Phase == v2tSubmitting || rec.Phase == v2tAwaitingResult || (rec.Phase == v2tError && !rec.CanRetry) {
			aiTools.toggleTranscriptVisible(threadID, m.ID)
			wakeUI()
			return true
		}
		if rec.Phase == v2tError && rec.Visible && rec.CanRetry {
			// Collapsing visible error panel on chevron click.
			aiTools.toggleTranscriptVisible(threadID, m.ID)
			wakeUI()
			return true
		}
	}
	return startInlineVoiceToText(m, link, threadID)
}

func retryInlineVoiceToText(m inbox.Message, c inbox.Card) bool {
	link := c.URL
	if link == "" && c.Voice != nil {
		link = c.Voice.URL
	}
	return startInlineVoiceToText(m, link, activeVoiceVTTThreadID())
}

func startInlineVoiceToText(m inbox.Message, link string, threadID model.ID) bool {
	if !mediaURL(link) {
		key := aiMessageKey(threadID, m.ID)
		aiTools.mu.Lock()
		aiTools.putTranscriptLocked(key, inlineTranscript{
			ThreadID:   threadID,
			MsgID:      m.ID,
			Phase:      v2tError,
			Visible:    true,
			Error:      "Tin nhắn thoại không có tệp âm thanh hợp lệ",
			StatusText: "Tin nhắn thoại không có tệp âm thanh hợp lệ",
			CanRetry:   false,
			UpdatedAt:  aiTools.currentTime(),
		})
		aiTools.mu.Unlock()
		wakeUI()
		return true
	}
	if online == nil || online.c == nil || online.c.Translate == nil {
		key := aiMessageKey(threadID, m.ID)
		aiTools.mu.Lock()
		aiTools.putTranscriptLocked(key, inlineTranscript{
			ThreadID:   threadID,
			MsgID:      m.ID,
			SourceURL:  link,
			Phase:      v2tError,
			Visible:    true,
			Error:      "Cần kết nối tài khoản để chuyển giọng nói thành chữ",
			StatusText: "Cần kết nối tài khoản để chuyển giọng nói thành chữ",
			CanRetry:   true,
			UpdatedAt:  aiTools.currentTime(),
		})
		aiTools.mu.Unlock()
		wakeUI()
		return true
	}
	parent := online.ctx
	if parent == nil {
		parent = context.Background()
	}
	svc := online.c.Translate
	msgID := m.ID
	go func() {
		ctx, cancel := context.WithTimeout(parent, 20*time.Second)
		defer cancel()
		res, _ := aiTools.requestVoiceToText(ctx, svc, threadID, msgID, link)
		wakeUI()
		if res.Phase == v2tAwaitingResult && res.ReqID != "" {
			reqID := res.ReqID
			timer := time.NewTimer(30 * time.Second)
			defer timer.Stop()
			select {
			case <-parent.Done():
			case <-timer.C:
				if _, timedOut := aiTools.timeoutVoiceToText(reqID); timedOut {
					wakeUI()
				}
			}
		}
	}()
	wakeUI()
	return true
}

func hasProcessingInlineVTT() bool {
	aiTools.mu.Lock()
	defer aiTools.mu.Unlock()
	for _, rec := range aiTools.transcripts {
		if rec.Visible && (rec.Phase == v2tSubmitting || rec.Phase == v2tAwaitingResult) {
			return true
		}
	}
	return false
}

// clearMessageAITools removes cached translations/transcripts when a message is recalled or deleted.
func clearMessageAITools(threadID model.ID, msgID string) {
	aiTools.clearMessage(threadID, msgID)
}

func currentSelectedThread() (model.ID, bool) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return "", false
	}
	row := groups.rows[selected]
	return row.ID, !row.Direct
}

func messageTranslateSheet(m inbox.Message, threadID model.ID, isGroup bool, back func()) {
	if m.Recalled || m.Expire(time.Now().UnixMilli()) {
		notice("Tin nhắn không còn khả dụng")
		return
	}
	if isTranslateBlockedForThread(threadID) {
		notice("Hội thoại đang bật chặn chia sẻ, không thể dịch tin nhắn")
		return
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		notice("Tin nhắn không có nội dung để dịch")
		return
	}
	d := newSheet("Dịch tin nhắn", back)
	key := aiMessageKey(threadID, m.ID)
	aiTools.mu.Lock()
	cur, hasCur := aiTools.translations[key]
	aiTools.mu.Unlock()
	if hasCur && cur.State == aiStateReady {
		d.add("Translate_24_Line", "Bản dịch ("+translateLangLabel(cur.DstLang)+")", cur.Translated, func() {
			confirm("Bản dịch", cur.Translated, nil)
		})
		d.add("outline-copy", "Sao chép bản dịch", "", func() { copyText(cur.Translated) })
		toggleTitle, toggleIcon := "Ẩn bản dịch trên tin nhắn", "HideTranslate_24_Line"
		if !cur.Visible {
			toggleTitle, toggleIcon = "Hiện bản dịch trên tin nhắn", "Translate_24_Line"
		}
		d.add(toggleIcon, toggleTitle, "", func() {
			aiTools.toggleTranslationVisible(threadID, m.ID)
			messageTranslateSheet(m, threadID, isGroup, back)
		})
	} else if hasCur && cur.State == aiStateError {
		d.status = cur.Error
	}
	for _, lang := range translateLanguages {
		lang := lang
		d.add("Translate_24_Line", "Dịch sang "+lang.Label, "", func() {
			confirm("Dịch tin nhắn", "Gửi nội dung tin nhắn này đến dịch vụ dịch của Zalo để dịch sang "+lang.Label+"?", func() {
				if d != sheet {
					return
				}
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					res, err := aiTools.translateManual(ctx, c.Translate, threadID, m.ID, text, "", lang.Code)
					if err != nil {
						msg := res.Error
						if msg == "" {
							msg = friendlyErrorVN(err, "Không thể dịch tin nhắn lúc này")
						}
						return func() {
							if d == sheet {
								d.status = msg
							}
						}, nil
					}
					return func() {
						messageTranslateSheet(m, threadID, isGroup, back)
						confirm("Bản dịch · "+lang.Label, res.Translated, nil)
					}, nil
				})
			})
		})
	}
	if threadID != "" {
		d.add("outline-settings", "Cài đặt dịch tự động", "Cho hội thoại hiện tại", func() {
			threadTranslateSettingsSheet(threadID, isGroup, func() { messageTranslateSheet(m, threadID, isGroup, back) })
		})
	}
}

func threadTranslateSettingsSheet(threadID model.ID, isGroup bool, back func()) {
	d := newSheet("Cài đặt dịch hội thoại", back)
	render := func() {
		d.rows = nil
		st, found := aiTools.getThreadSetting(threadID)
		autoOn := found && st.Auto == 1
		suggestOn := found && st.Suggest == 1
		src, dst := st.SrcLang, st.DstLang
		if src == "" {
			src = "en"
		}
		if dst == "" {
			dst = "vi"
		}
		autoDetail := "Đang tắt"
		if autoOn {
			autoDetail = "Đang bật · " + translateLangLabel(src) + " → " + translateLangLabel(dst)
		}
		d.add("Translate_24_Line", "Dịch tự động tin nhắn đến", autoDetail, func() {
			nextAuto := 1
			if autoOn {
				nextAuto = 0
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				_, err := aiTools.updateThreadSetting(ctx, c.Translate, threadTranslateSetting{
					ThreadID: normalizeAIThreadID(threadID),
					Type:     aiThreadType(isGroup),
					Auto:     nextAuto,
					Suggest:  -1,
					SrcLang:  src,
					DstLang:  dst,
				})
				if err != nil {
					return func() {
						if d == sheet {
							d.status = friendlyErrorVN(err, "Không thể cập nhật cài đặt dịch")
						}
					}, nil
				}
				return func() {
					if d == sheet {
						d.status = ""
						threadTranslateSettingsSheet(threadID, isGroup, back)
					}
				}, nil
			})
		})
		pairDetail := translateLangLabel(src) + " → " + translateLangLabel(dst)
		d.add("Translate_24_Line", "Cặp ngôn ngữ dịch", pairDetail, func() {
			threadTranslatePairSheet(threadID, isGroup, src, dst, func() {
				threadTranslateSettingsSheet(threadID, isGroup, back)
			})
		})
		suggestDetail := "Đang tắt"
		if suggestOn {
			suggestDetail = "Đang bật"
		}
		d.add("outline-text-file", "Gợi ý dịch khi soạn tin", suggestDetail, func() {
			nextSuggest := 1
			if suggestOn {
				nextSuggest = 0
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				_, err := aiTools.updateThreadSetting(ctx, c.Translate, threadTranslateSetting{
					ThreadID: normalizeAIThreadID(threadID),
					Type:     aiThreadType(isGroup),
					Auto:     -1,
					Suggest:  nextSuggest,
				})
				if err != nil {
					return func() {
						if d == sheet {
							d.status = friendlyErrorVN(err, "Không thể cập nhật cài đặt dịch")
						}
					}, nil
				}
				return func() {
					if d == sheet {
						d.status = ""
						threadTranslateSettingsSheet(threadID, isGroup, back)
					}
				}, nil
			})
		})
	}
	render()
	if state, _ := aiTools.settingLoadStatus(); state != aiLoadReady && online != nil {
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			_, err := aiTools.loadSettings(ctx, c.Translate)
			if err != nil {
				return func() {
					if d == sheet {
						d.status = friendlyErrorVN(err, "Không thể tải cài đặt dịch")
					}
				}, nil
			}
			return func() {
				if d == sheet {
					d.status = ""
					render()
				}
			}, nil
		})
	}
}

func threadTranslatePairSheet(threadID model.ID, isGroup bool, curSrc, curDst string, back func()) {
	d := newSheet("Chọn cặp ngôn ngữ dịch", back)
	for _, pair := range aiTranslatePairs {
		pair := pair
		title := translateLangLabel(pair.Src) + " → " + translateLangLabel(pair.Dst)
		detail := ""
		if pair.Src == curSrc && pair.Dst == curDst {
			detail = "Đang chọn"
		}
		d.add("Translate_24_Line", title, detail, func() {
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				_, err := aiTools.updateThreadSetting(ctx, c.Translate, threadTranslateSetting{
					ThreadID: normalizeAIThreadID(threadID),
					Type:     aiThreadType(isGroup),
					Auto:     -1,
					Suggest:  -1,
					SrcLang:  pair.Src,
					DstLang:  pair.Dst,
				})
				if err != nil {
					return func() {
						if d == sheet {
							d.status = friendlyErrorVN(err, "Không thể cập nhật cài đặt dịch")
						}
					}, nil
				}
				return func() {
					if d == sheet && back != nil {
						back()
					}
				}, nil
			})
		})
	}
}

func voiceToTextSheet(m inbox.Message, threadID model.ID, back func()) {
	if m.Recalled || m.Expire(time.Now().UnixMilli()) {
		notice("Tin nhắn không còn khả dụng")
		return
	}
	c := m.Card()
	link := c.URL
	if !mediaURL(link) {
		notice("Tin nhắn thoại không có tệp âm thanh hợp lệ")
		return
	}
	d := newSheet("Chuyển giọng nói thành chữ", back)
	render := func() {
		d.rows = nil
		key := aiMessageKey(threadID, m.ID)
		aiTools.mu.Lock()
		rec, hasRec := aiTools.transcripts[key]
		aiTools.mu.Unlock()
		if hasRec && rec.Phase == v2tSuccess && rec.Text != "" {
			detail := "Đã nhận dạng"
			if rec.IsTruncated {
				detail = "Nội dung dài đã được rút gọn một phần"
			}
			d.add("VoiceToText_24_Line", rec.Text, detail, func() { confirm("Văn bản từ tin nhắn thoại", rec.Text, nil) })
			d.add("outline-copy", "Sao chép văn bản", "", func() { copyText(rec.Text) })
			toggleTitle := "Ẩn văn bản dưới thẻ thoại"
			if !rec.Visible {
				toggleTitle = "Hiện văn bản dưới thẻ thoại"
			}
			d.add("VoiceToText_24_Line", toggleTitle, "", func() {
				aiTools.toggleTranscriptVisible(threadID, m.ID)
				voiceToTextSheet(m, threadID, back)
			})
			return
		}
		if hasRec && (rec.Phase == v2tSubmitting || rec.Phase == v2tAwaitingResult) {
			d.add("VoiceToText_24_Line", rec.StatusText, "Đang chờ kết quả từ Zalo", nil)
			return
		}
		actionTitle := "Chuyển giọng nói thành chữ"
		actionDetail := cardMediaDescription(c)
		if hasRec && rec.Phase == v2tError {
			d.status = rec.Error
			if !rec.CanRetry {
				d.add("VoiceToText_24_Line", rec.Error, "Không thể thử lại với tệp âm thanh này", nil)
				return
			}
			actionTitle = "Thử chuyển lại"
		}
		d.add("VoiceToText_24_Line", actionTitle, actionDetail, func() {
			if online == nil {
				d.status = "Cần kết nối tài khoản"
				return
			}
			d.async(false, func(ctx context.Context, client *zalo.Client) (func(), error) {
				res, err := aiTools.requestVoiceToText(ctx, client.Translate, threadID, m.ID, link)
				if err != nil {
					msg := res.Error
					if msg == "" {
						msg = friendlyErrorVN(err, "Không thể chuyển giọng nói thành văn bản")
					}
					return func() {
						if d == sheet {
							voiceToTextSheet(m, threadID, back)
							if sheet != nil && sheet.status == "" {
								sheet.status = msg
							}
						}
					}, nil
				}
				return func() {
					if d == sheet {
						voiceToTextSheet(m, threadID, back)
					}
				}, nil
			})
		})
	}
	render()
}

func mediaLibrary() {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	lib := &chatLibrary{slot: selected, id: groups.rows[selected].ID}
	lib.open()
}

func downloadName(name string) string {
	name = strings.TrimPrefix(name, "[Tệp] ")
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Trim(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune("<>:\"/\\|?*", r) {
			return '_'
		}
		return r
	}, name), " .")
	if name == "" || len(name) > 160 {
		name = "Zalo"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpeg", ".jpg", ".gif", ".webp", ".mp4", ".mov", ".webm", ".pdf", ".txt", ".csv", ".zip", ".rar", ".7z", ".docx", ".xlsx", ".pptx", ".aac", ".m4a", ".ogg", ".mp3", ".wav", ".jsonl":
		return name
	default:
		return name + ".download"
	}
}

func mediaResponse(ctx context.Context, c *http.Client, link string, limit int64) (io.ReadCloser, error) {
	if !mediaURL(link) {
		return nil, errors.New("unsupported media host")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if e != nil {
		return nil, e
	}
	client := *c
	client.Jar = nil
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !mediaURL(r.URL.String()) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	if resp.StatusCode != 200 || resp.ContentLength > limit {
		resp.Body.Close()
		return nil, errors.New("unavailable attachment")
	}
	return resp.Body, nil
}

func downloadAttachment(ctx context.Context, c *http.Client, dir, name, link string, maxSize int64) (string, error) {
	body, err := mediaResponse(ctx, c, link, maxSize)
	if err != nil {
		return "", err
	}
	defer body.Close()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "Zalo-*-"+downloadName(name))
	if err != nil {
		return "", err
	}
	n, err := io.Copy(f, io.LimitReader(body, maxSize+1))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil || n > maxSize || n == 0 {
		os.Remove(f.Name())
		return "", errors.New("incomplete attachment")
	}
	return f.Name(), nil
}

func attachmentMenu(m inbox.Message) {
	if m.Recalled || m.Expire(time.Now().UnixMilli()) {
		notice("Tin nhắn không còn khả dụng")
		return
	}
	d := newSheet("Tệp đính kèm", mediaLibrary)
	if m.ID != "" && groups != nil && selected >= 0 && selected < len(groups.rows) {
		slot, id := selected, groups.rows[selected].ID
		d.add("tab-msg-act", "Xem trong hội thoại", time.UnixMilli(m.At).Format("15:04 · 02/01/2006"), func() { jumpMessage(slot, id, m.ID, "") })
	}
	d.rows = append(d.rows, sheetRow{title: m.Text, detail: m.Sender, image: m.Thumb, icon: "chatbar-attach"})
	c := m.Card()
	link := c.URL
	image := c.Type == model.MsgTypePhoto || c.Type == model.MsgTypeSticker || c.Type == model.MsgTypeGIF
	if !mediaURL(link) && image {
		link = c.Thumbnail
	}
	if image && (mediaURL(c.Thumbnail) || mediaURL(link)) {
		d.add("chatbar-photo", "Xem ảnh", "", func() { openPhoto(m) })
	}
	if !mediaURL(link) {
		return
	}
	name := c.FileName
	if name == "" {
		name = m.Text
	}
	switch c.Type {
	case model.MsgTypeVoice:
		name = "voice.aac"
	case model.MsgTypePhoto:
		name = "image.jpg"
	case model.MsgTypeVideo:
		name = "video.mp4"
	case model.MsgTypeGIF:
		name = "animation.gif"
	case model.MsgTypeSticker:
		name = "sticker.webp"
	}
	if c.Type == model.MsgTypeVoice || c.Type == model.MsgTypeVideo {
		d.add("PlayCircle_24_Line", "Phát", "Mở trong cửa sổ trò chuyện", func() {
			openClip(m, link, nil, func() { attachmentMenu(m) })
		})
	}
	if c.Type == model.MsgTypeVoice && m.ID != "" && !m.Transient {
		threadID, _ := currentSelectedThread()
		v2tDetail := "Nhận dạng nội dung tin nhắn thoại"
		if tr, ok := inlineVoiceTranscript(threadID, m); ok && tr.Phase == v2tSuccess && tr.Text != "" {
			v2tDetail = tr.Text
		}
		d.add("VoiceToText_24_Line", "Chuyển giọng nói thành chữ", v2tDetail, func() {
			voiceToTextSheet(m, threadID, func() { attachmentMenu(m) })
		})
	}
	if m.Transient {
		return
	}
	d.download = func() {
		if m.Recalled || m.Transient || m.Expire(time.Now().UnixMilli()) {
			d.status = "Tin nhắn không còn khả dụng"
			return
		}
		if groups != nil && groups.store != nil && m.ID != "" && selected >= 0 && selected < len(groups.rows) {
			fresh := []inbox.Message{m}
			groups.store.ApplyChanges(selected, fresh)
			if fresh[0].Recalled {
				d.status = "Tin nhắn đã thu hồi"
				return
			}
		}
		d.asyncFor(false, 3*time.Minute, func(ctx context.Context, _ *zalo.Client) (func(), error) {
			home, e := os.UserHomeDir()
			if e != nil {
				return nil, e
			}
			path, e := downloadAttachment(ctx, http.DefaultClient, filepath.Join(home, "Downloads", "ZaloGo"), name, link, 256<<20)
			return func() { confirm("Đã lưu tệp", path, nil) }, e
		})
	}
	d.add("outline-download", "Tải xuống", "Downloads/Zalo", d.download)
}

func voiceNote(i int) {
	if activeCall != nil {
		notice("Hãy kết thúc cuộc gọi trước")
		return
	}
	if online == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r, name := groups.rows[i], people[i].name
	d := newSheet("Tin nhắn thoại", nil)
	d.add("outline-call", "Bắt đầu ghi âm", "Tối đa 60 giây · "+name, func() {
		confirm("Ghi âm", "Sử dụng micrô để ghi âm. Nghe lại và xác nhận trước khi gửi tới "+name+".", func() {
			stop := make(chan struct{}, 1)
			d.rows = nil
			d.recording = &recordMeter{started: time.Now()}
			meter := d.recording
			d.add("icon-outline-voice-msg", "Đang ghi âm…", "Đóng để hủy", nil)
			d.interrupt = func() {
				select {
				case stop <- struct{}{}:
				default:
				}
			}
			d.ok = "Dừng ghi"
			d.asyncFor(false, 70*time.Second, func(ctx context.Context, c *zalo.Client) (func(), error) {
				data, e := encodeMicrophone(ctx, stop, &meter.level)
				return func() {
					voicePreview(operation{action: "voice", id: r.ID, direct: r.Direct, text: "[Tin nhắn thoại]", voice: data}, name)
				}, e
			})
		})
	})
}

func encodeNote(ctx context.Context, exe string, mic []string, stop <-chan struct{}) ([]byte, error) {
	args := append([]string{"-hide_banner", "-loglevel", "error"}, mic...)
	cmd := mediaCommand(ctx, exe, append(args, "-t", "60", "-vn", "-ac", "1", "-ar", "32000", "-c:a", "aac", "-b:a", "48k", "-f", "adts", "pipe:1")...)
	in, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	var data bytes.Buffer
	cmd.Stdout = &data
	if e = cmd.Start(); e != nil {
		in.Close()
		return nil, e
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case e = <-done:
	case <-stop:
		_, _ = in.Write([]byte("q\n"))
		e = <-done
	case <-ctx.Done():
		e = <-done
	}
	if e != nil || data.Len() < 128 || data.Len() > 1<<20 {
		return nil, errors.New("voice recording failed")
	}
	return data.Bytes(), nil
}

func voicePreview(op operation, name string) {
	d := newSheet("Tin nhắn thoại", nil)
	d.add("PlayCircle_24_Line", "Nghe lại", fmt.Sprintf("%d KB", len(op.voice)/1024), func() {
		openClip(inbox.Message{Text: "[Tin nhắn thoại]"}, "", op.voice, func() { voicePreview(op, name) })
	})
	d.add("tab-msg-act", "Gửi tin nhắn thoại", name, func() {
		confirm("Gửi tin nhắn thoại", "Gửi bản ghi âm này tới "+name+"?", func() {
			if online.submit(op) {
				dismissSheet()
			}
		})
	})
	d.remove("Hủy bản ghi", func() { clear(op.voice); dismissSheet() })
}

func sendVoiceWithService(ctx context.Context, svc voiceSender, op *operation) (model.ID, error) {
	if op == nil || len(op.voice) == 0 || len(op.voice) > 1<<20 || op.id == "" {
		return "", errors.New("invalid voice note")
	}
	defer func() { clear(op.voice); op.voice = nil }()
	if svc == nil {
		return "", errors.New("file service unavailable")
	}
	id := op.id
	if op.direct {
		id = model.ID(strings.TrimPrefix(string(id), "u"))
	}
	res, e := svc.SendVoice(ctx, zalo.SendVoiceReq{TargetID: id, IsGroup: !op.direct, FileName: "voice.aac", Content: op.voice})
	if e != nil {
		return "", e
	}
	if res == nil || res.MsgID.IsEmpty() {
		return "", errors.New("missing voice receipt")
	}
	op.clientID = res.ClientID
	return res.MsgID, nil
}

func sendNote(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	if c == nil || c.File == nil {
		if op != nil {
			clear(op.voice)
			op.voice = nil
		}
		return "", errors.New("file service unavailable")
	}
	return sendVoiceWithService(ctx, c.File, op)
}
