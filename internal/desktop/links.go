package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ebitengine/purego"
	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

var browserOpen func(string) int32

func bindOpenURL(h uintptr) {
	defer func() {
		if recover() != nil {
			browserOpen = nil
		}
	}()
	purego.RegisterLibFunc(&browserOpen, h, "SDL_OpenURL")
}

var webAddress = regexp.MustCompile("(?i)https?://[^\\s<>\"\\x00-\\x1f]+")

const (
	maxLinkPreviewEntries = 256
	linkPreviewTTL        = 15 * time.Minute
)

type linkPreviewState int

const (
	linkPreviewIdle linkPreviewState = iota
	linkPreviewLoading
	linkPreviewReady
	linkPreviewError
)

// linkPreview holds sanitized link card metadata and optional Zalo group invite
// details for inline timeline display and the link detail sheet.
type linkPreview struct {
	URL            string
	Domain         string
	Title          string
	Description    string
	Thumbnail      string
	Source         string
	MediaJSON      string
	GroupInvite    bool
	GroupID        model.ID
	GroupName      string
	GroupDesc      string
	GroupAvatar    string
	GroupType      int
	CreatorID      model.ID
	CreatorName    string
	OAInfo         *model.GroupOAInfo
	Admins         []model.MiniProfile
	CurrentMems    []model.MiniProfile
	LockViewMember bool
	MemberCount    int
	JoinApproval   bool
	State          linkPreviewState
	Error          string
	FetchedAt      time.Time
	SafeChecked    bool
	IsSafe         bool
	SafetyWarn     string
}

type joinGroupResult struct {
	CanonicalLink string
	GroupID       model.ID
	PendingAppr   bool
	AlreadyMember bool
	Message       string
}

type linkServiceAPI interface {
	ParseLink(ctx context.Context, rawURL string) (*model.LinkCard, error)
	RenewLink(ctx context.Context, rawURL string) (*model.LinkCard, error)
	ScanURL(ctx context.Context, rawURL string) (*model.URLSafety, error)
	GetInfoByLink(ctx context.Context, link string, mpage int) (*model.GroupInfo, error)
	JoinByLink(ctx context.Context, link string) (json.RawMessage, error)
	SendDirectLink(ctx context.Context, req zalo.SendLinkReq) (*model.SendResult, error)
	SendGroupLink(ctx context.Context, req zalo.GroupLinkReq) (*model.SendResult, error)
}

type zaloLinkService struct {
	c *zalo.Client
}

func (s zaloLinkService) ParseLink(ctx context.Context, rawURL string) (*model.LinkCard, error) {
	if s.c == nil || s.c.Message == nil {
		return nil, errors.New("message service unavailable")
	}
	return s.c.Message.ParseLink(ctx, rawURL)
}

func (s zaloLinkService) RenewLink(ctx context.Context, rawURL string) (*model.LinkCard, error) {
	if s.c == nil || s.c.Message == nil {
		return nil, errors.New("message service unavailable")
	}
	return s.c.Message.RenewLink(ctx, rawURL)
}

func (s zaloLinkService) ScanURL(ctx context.Context, rawURL string) (*model.URLSafety, error) {
	if s.c == nil || s.c.Message == nil {
		return nil, errors.New("message service unavailable")
	}
	return s.c.Message.ScanURL(ctx, rawURL)
}

func (s zaloLinkService) GetInfoByLink(ctx context.Context, link string, mpage int) (*model.GroupInfo, error) {
	if s.c == nil || s.c.Group == nil {
		return nil, errors.New("group service unavailable")
	}
	if mpage <= 1 {
		return s.c.Group.GetInfoByLinkAll(ctx, link)
	}
	return s.c.Group.GetInfoByLink(ctx, link, mpage)
}

func (s zaloLinkService) JoinByLink(ctx context.Context, link string) (json.RawMessage, error) {
	if s.c == nil || s.c.Group == nil {
		return nil, errors.New("group service unavailable")
	}
	return s.c.Group.JoinByLink(ctx, link)
}

func (s zaloLinkService) SendDirectLink(ctx context.Context, req zalo.SendLinkReq) (*model.SendResult, error) {
	if s.c == nil || s.c.Message == nil {
		return nil, errors.New("message service unavailable")
	}
	return s.c.Message.SendLink(ctx, req)
}

func (s zaloLinkService) SendGroupLink(ctx context.Context, req zalo.GroupLinkReq) (*model.SendResult, error) {
	if s.c == nil || s.c.Group == nil {
		return nil, errors.New("group service unavailable")
	}
	return s.c.Group.SendLink(ctx, req)
}

type linkPreviewCache struct {
	mu      sync.Mutex
	entries map[string]linkPreview
	order   []string
	max     int
	ttl     time.Duration
	now     func() time.Time
}

func newLinkPreviewCache(maxEntries int, ttl time.Duration) *linkPreviewCache {
	if maxEntries <= 0 {
		maxEntries = maxLinkPreviewEntries
	}
	if ttl <= 0 {
		ttl = linkPreviewTTL
	}
	return &linkPreviewCache{
		entries: make(map[string]linkPreview),
		max:     maxEntries,
		ttl:     ttl,
		now:     time.Now,
	}
}

var linkPreviews = newLinkPreviewCache(maxLinkPreviewEntries, linkPreviewTTL)

func linkCacheKey(raw string) string {
	if canonical, _, ok := parseZaloGroupInviteLink(raw); ok {
		return canonical
	}
	return strings.TrimSpace(raw)
}

func (c *linkPreviewCache) currentTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *linkPreviewCache) get(raw string) (linkPreview, bool) {
	key := linkCacheKey(raw)
	if key == "" {
		return linkPreview{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.entries[key]
	if !ok {
		return linkPreview{}, false
	}
	if !p.FetchedAt.IsZero() && c.currentTime().Sub(p.FetchedAt) > c.ttl {
		return p, false
	}
	return p, true
}

func (c *linkPreviewCache) peek(raw string) (linkPreview, bool) {
	key := linkCacheKey(raw)
	if key == "" {
		return linkPreview{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.entries[key]
	return p, ok
}

func (c *linkPreviewCache) put(p linkPreview) {
	key := linkCacheKey(p.URL)
	if key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]linkPreview)
	}
	if prev, ok := c.entries[key]; ok {
		if !p.SafeChecked && prev.SafeChecked {
			p.SafeChecked, p.IsSafe, p.SafetyWarn = prev.SafeChecked, prev.IsSafe, prev.SafetyWarn
		}
	} else {
		c.order = append(c.order, key)
	}
	c.entries[key] = p
	for len(c.order) > c.max {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
}

func (c *linkPreviewCache) setSafety(raw string, isSafe bool, warn string) {
	key := linkCacheKey(raw)
	if key == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]linkPreview)
	}
	p, ok := c.entries[key]
	if !ok {
		if u, valid := parseWebAddress(raw); valid {
			p = linkPreview{URL: raw, Domain: u.Host, GroupInvite: isZaloGroupInviteURL(raw)}
		} else {
			return
		}
		c.order = append(c.order, key)
	}
	p.SafeChecked = true
	p.IsSafe = isSafe
	p.SafetyWarn = warn
	c.entries[key] = p
	for len(c.order) > c.max {
		evict := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, evict)
	}
}

func (c *linkPreviewCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]linkPreview)
	c.order = nil
}

var commonLinkTLDs = map[string]struct{}{
	"com": {}, "net": {}, "org": {}, "vn": {}, "io": {}, "dev": {}, "me": {},
	"co": {}, "edu": {}, "gov": {}, "info": {}, "biz": {}, "app": {}, "ai": {},
	"tv": {}, "gg": {}, "ly": {}, "be": {}, "to": {}, "sh": {}, "xyz": {},
	"site": {}, "online": {}, "store": {}, "tech": {}, "cloud": {}, "page": {},
	"uk": {}, "us": {}, "jp": {}, "kr": {}, "sg": {}, "de": {}, "fr": {},
	"au": {}, "ca": {}, "in": {}, "cn": {}, "eu": {}, "tw": {}, "hk": {},
	"th": {}, "id": {}, "my": {}, "ph": {}, "link": {}, "news": {}, "live": {},
}

func isValidEmailAddress(s string) bool {
	if s == "" || len(s) > 254 {
		return false
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\\' || r == '<' || r == '>'
	}) >= 0 {
		return false
	}
	localPart, domainPart, ok := strings.Cut(s, "@")
	if !ok || localPart == "" || domainPart == "" || strings.Contains(domainPart, "@") {
		return false
	}
	if strings.HasPrefix(localPart, ".") || strings.HasSuffix(localPart, ".") || strings.Contains(localPart, "..") {
		return false
	}
	return isValidBareDomainHost(domainPart, false)
}

func isValidBareDomainHost(host string, requireKnownTLD bool) bool {
	host = strings.ToLower(host)
	if host == "" || len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, lbl := range labels {
		if lbl == "" || len(lbl) > 63 || lbl[0] == '-' || lbl[len(lbl)-1] == '-' {
			return false
		}
		for i := 0; i < len(lbl); i++ {
			c := lbl[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 || len(tld) > 24 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] < 'a' || tld[i] > 'z' {
			return false
		}
	}
	if requireKnownTLD {
		if _, ok := commonLinkTLDs[tld]; !ok {
			return false
		}
	}
	return true
}

func normalizePhoneTarget(s string) (string, bool) {
	if s == "" || len(s) > 24 {
		return "", false
	}
	// Reject date-like or IPv4-like patterns (e.g. 2026-12-18, 18.12.2026, 192.168.1.1).
	if strings.Count(s, ".") >= 2 {
		return "", false
	}
	if len(s) == 10 && s[4] == '-' && s[7] == '-' {
		return "", false
	}
	if len(s) == 10 && s[2] == '-' && s[5] == '-' {
		return "", false
	}
	digits := 0
	var b strings.Builder
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
			b.WriteRune(r)
		case r == '+':
			if i != 0 {
				return "", false
			}
			b.WriteRune(r)
		case r == '-' || r == '.' || r == '(' || r == ')':
			continue
		default:
			return "", false
		}
	}
	if digits < 8 || digits > 15 {
		return "", false
	}
	return b.String(), true
}

// normalizeInlinePhoneTarget matches Real Zalo PC inline phone detection:
// international E.164 (+[1-9]...) or Vietnamese mobile/landline patterns
// (avoiding false positives on arbitrary 8-15 digit order/message IDs).
func normalizeInlinePhoneTarget(s string) (string, bool) {
	norm, ok := normalizePhoneTarget(s)
	if !ok {
		return "", false
	}
	if strings.HasPrefix(norm, "+") {
		if len(norm) >= 9 && norm[1] >= '1' && norm[1] <= '9' {
			return norm, true
		}
		return "", false
	}
	// VN domestic mobile: 0(3|5|7|8|9)xxxxxxxx (10 digits), legacy 01(2|6|8|9)xxxxxxxx (11 digits),
	// landline 02xxxxxxxx[x] (10-11 digits), or 84(3|5|7|8|9)xxxxxxxx (11 digits).
	switch len(norm) {
	case 10:
		if norm[0] == '0' && strings.ContainsRune("235789", rune(norm[1])) {
			return norm, true
		}
	case 11:
		if strings.HasPrefix(norm, "84") && strings.ContainsRune("235789", rune(norm[2])) {
			return norm, true
		}
		if strings.HasPrefix(norm, "02") {
			return norm, true
		}
		if strings.HasPrefix(norm, "01") && strings.ContainsRune("2689", rune(norm[2])) {
			return norm, true
		}
	}
	return "", false
}

// extractInlineLinkToken strips wrapping punctuation ([{"'< and trailing
// punctuation from tok and detects http(s)://, zalo://, www.*, bare domains,
// mailto:/email, and tel:/VN phone links.
func extractInlineLinkToken(tok string) (prefix, linkText, suffix, targetURL string, ok bool) {
	if tok == "" {
		return "", "", "", "", false
	}
	start := 0
	for start < len(tok) {
		r, sz := utf8.DecodeRuneInString(tok[start:])
		if strings.ContainsRune("([{\"'<«“‘`", r) {
			start += sz
			continue
		}
		break
	}
	end := len(tok)
	for end > start {
		r, sz := utf8.DecodeLastRuneInString(tok[:end])
		if strings.ContainsRune(".,;:!?…’”»\"'`", r) {
			end -= sz
			continue
		}
		if r == ')' && strings.Count(tok[start:end], "(") < strings.Count(tok[start:end], ")") {
			end -= sz
			continue
		}
		if r == ']' && strings.Count(tok[start:end], "[") < strings.Count(tok[start:end], "]") {
			end -= sz
			continue
		}
		if r == '}' && strings.Count(tok[start:end], "{") < strings.Count(tok[start:end], "}") {
			end -= sz
			continue
		}
		if r == '>' && strings.Count(tok[start:end], "<") < strings.Count(tok[start:end], ">") {
			end -= sz
			continue
		}
		break
	}
	if start >= end {
		return "", "", "", "", false
	}
	core := tok[start:end]
	lower := strings.ToLower(core)
	switch {
	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
		if _, valid := parseWebAddress(core); valid && !isDangerousURL(core) {
			return tok[:start], core, tok[end:], core, true
		}
	case strings.HasPrefix(lower, "zalo://"):
		if !isDangerousURL(core) {
			if _, err := parseZaloURI(core); err == nil {
				return tok[:start], core, tok[end:], core, true
			}
		}
	case strings.HasPrefix(lower, "mailto:"):
		addr := core[7:]
		if isValidEmailAddress(addr) {
			return tok[:start], core, tok[end:], "mailto:" + addr, true
		}
	case strings.HasPrefix(lower, "tel:"):
		if phone, valid := normalizePhoneTarget(core[4:]); valid {
			return tok[:start], core, tok[end:], "tel:" + phone, true
		}
	case strings.HasPrefix(lower, "www."):
		cand := "https://" + core
		if u, valid := parseWebAddress(cand); valid && isValidBareDomainHost(u.Hostname(), false) && !isDangerousURL(cand) {
			return tok[:start], core, tok[end:], cand, true
		}
	case strings.Contains(core, "@") && !strings.Contains(core, "://"):
		if isValidEmailAddress(core) {
			return tok[:start], core, tok[end:], "mailto:" + core, true
		}
	default:
		if !strings.Contains(core, "://") {
			hostEnd := strings.IndexAny(core, "/?#:")
			host := core
			if hostEnd >= 0 {
				host = core[:hostEnd]
			}
			if isValidBareDomainHost(host, true) {
				cand := "https://" + core
				if _, valid := parseWebAddress(cand); valid && !isDangerousURL(cand) {
					return tok[:start], core, tok[end:], cand, true
				}
			}
			if phone, valid := normalizeInlinePhoneTarget(core); valid {
				return tok[:start], core, tok[end:], "tel:" + phone, true
			}
		}
	}
	return "", "", "", "", false
}

// truncateInlineLinkDisplay middle-truncates links longer than 120 runes
// (matching Real Zalo PC compact-app-pc.pretty.js:138192-138210).
func truncateInlineLinkDisplay(raw string) (string, bool) {
	rs := []rune(raw)
	if len(rs) <= 120 {
		return raw, false
	}
	head := 60
	tail := 59
	return string(rs[:head]) + "…" + string(rs[len(rs)-tail:]), true
}

var unsafeOpenURLPattern = regexp.MustCompile(`(?i)(\b)(on\S+)(\s*)=|javascript:|(<\s*)(/*)script`)

var blockedExternalSchemes = map[string]bool{
	"javascript": true,
	"vbscript":   true,
	"data":       true,
	"file":       true,
	"about":      true,
	"chrome":     true,
	"cmd":        true,
	"powershell": true,
}

func isDangerousURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	if idx := strings.IndexByte(lower, ':'); idx > 0 {
		scheme := lower[:idx]
		// Ensure it looks like a URI scheme (not host:port in a bare domain).
		isScheme := true
		for i := 0; i < len(scheme); i++ {
			c := scheme[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
				isScheme = false
				break
			}
		}
		if isScheme {
			if blockedExternalSchemes[scheme] || strings.HasPrefix(scheme, "ms-") {
				return true
			}
		}
	}
	if unsafeOpenURLPattern.MatchString(s) {
		return true
	}
	if unesc, err := url.QueryUnescape(s); err == nil && unesc != s {
		if unsafeOpenURLPattern.MatchString(unesc) {
			return true
		}
	}
	return false
}

func validateDirectInlineTarget(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 || isDangerousURL(raw) {
		return "", false
	}
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
		if _, ok := parseWebAddress(raw); ok {
			return raw, true
		}
	case strings.HasPrefix(lower, "zalo://"):
		if _, err := parseZaloURI(raw); err == nil {
			return raw, true
		}
	case strings.HasPrefix(lower, "mailto:"):
		if isValidEmailAddress(raw[7:]) {
			return "mailto:" + raw[7:], true
		}
	case strings.HasPrefix(lower, "tel:"):
		if phone, ok := normalizePhoneTarget(raw[4:]); ok {
			return "tel:" + phone, true
		}
	default:
		if _, _, _, target, ok := extractInlineLinkToken(raw); ok {
			return target, true
		}
	}
	return "", false
}

// openBrowserSafe invokes browserOpen with a nil guard so unavailable SDL_OpenURL
// bindings never panic.
func openBrowserSafe(target string) bool {
	if browserOpen == nil {
		notice("Không mở được trình duyệt")
		return false
	}
	if browserOpen(target) != 0 {
		notice("Không mở được trình duyệt")
		return false
	}
	return true
}

// openExternalLinkSafe enforces Real Zalo PC's strict scheme allowlist
// (http, https, mailto), blocks XSS/dangerous schemes, checks ScanURL/Punycode
// warnings, and calls browserOpen safely.
func openExternalLinkSafe(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return false
	}
	if isDangerousURL(raw) {
		notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
		return false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "mailto:") {
		addr := raw[7:]
		if !isValidEmailAddress(addr) {
			notice("Địa chỉ email không hợp lệ")
			return false
		}
		openBrowserSafe("mailto:" + addr)
		return true
	}
	if strings.HasPrefix(lower, "www.") {
		raw = "https://" + raw
	}
	u, ok := parseWebAddress(raw)
	if !ok {
		notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
		return false
	}
	p, found := linkPreviews.peek(raw)
	isUnsafe := found && p.SafeChecked && !p.IsSafe
	isPunycode := strings.Contains(strings.ToLower(u.Hostname()), "xn--")
	if isUnsafe || isPunycode {
		if title, body, valid := externalOpenPrompt(raw, p); valid {
			confirm(title, body, func() {
				openBrowserSafe(raw)
			})
			return true
		}
	}
	openBrowserSafe(raw)
	return true
}

// Async UI action queue drained on the SDL main thread via desktopOS.tick().
var linkUIQueue = make(chan func(), 64)

func postLinkUI(fn func()) {
	if fn == nil {
		return
	}
	select {
	case linkUIQueue <- fn:
	default:
		select {
		case <-linkUIQueue:
		default:
		}
		select {
		case linkUIQueue <- fn:
		default:
		}
	}
	wakeUI()
}

func drainLinkUIActions() bool {
	ran := false
	for range 32 {
		select {
		case fn := <-linkUIQueue:
			if fn != nil {
				fn()
				ran = true
			}
		default:
			return ran
		}
	}
	return ran
}

// linkRouterAPI abstracts Zalo network calls used by routeLink so both live
// sessions and unit tests share one exact routing codepath.
type linkRouterAPI interface {
	GetInfoByLinkAll(ctx context.Context, link string) (*model.GroupInfo, error)
	JoinByLink(ctx context.Context, link string) (json.RawMessage, error)
	GetProfileByPhone(ctx context.Context, phone string) (*model.UserProfile, error)
	SearchByUsername(ctx context.Context, username string) (*model.UserProfile, error)
	ConvertOAIDs(ctx context.Context, oaIDs []string) (map[string]model.ID, error)
	GetOAInfo(ctx context.Context, oaID string) (*model.OAProfile, error)
	SelfID() model.ID
}

type zaloLinkRouterAdapter struct {
	c *zalo.Client
}

func (a zaloLinkRouterAdapter) GetInfoByLinkAll(ctx context.Context, link string) (*model.GroupInfo, error) {
	if a.c == nil || a.c.Group == nil {
		return nil, errors.New("group service unavailable")
	}
	return a.c.Group.GetInfoByLinkAll(ctx, link)
}

func (a zaloLinkRouterAdapter) JoinByLink(ctx context.Context, link string) (json.RawMessage, error) {
	if a.c == nil || a.c.Group == nil {
		return nil, errors.New("group service unavailable")
	}
	return a.c.Group.JoinByLink(ctx, link)
}

func (a zaloLinkRouterAdapter) GetProfileByPhone(ctx context.Context, phone string) (*model.UserProfile, error) {
	if a.c == nil || a.c.Friend == nil {
		return nil, errors.New("friend service unavailable")
	}
	return a.c.Friend.GetProfile(ctx, phone, 0)
}

func (a zaloLinkRouterAdapter) SearchByUsername(ctx context.Context, username string) (*model.UserProfile, error) {
	if a.c == nil || a.c.Friend == nil {
		return nil, errors.New("friend service unavailable")
	}
	return a.c.Friend.SearchByUsername(ctx, username)
}

func (a zaloLinkRouterAdapter) ConvertOAIDs(ctx context.Context, oaIDs []string) (map[string]model.ID, error) {
	if a.c == nil || a.c.Profile == nil {
		return nil, errors.New("profile service unavailable")
	}
	return a.c.Profile.ConvertOAIDs(ctx, oaIDs)
}

func (a zaloLinkRouterAdapter) GetOAInfo(ctx context.Context, oaID string) (*model.OAProfile, error) {
	if a.c == nil || a.c.Profile == nil {
		return nil, errors.New("profile service unavailable")
	}
	return a.c.Profile.GetOAInfo(ctx, oaID)
}

func (a zaloLinkRouterAdapter) SelfID() model.ID {
	if a.c == nil {
		return ""
	}
	return a.c.SelfID()
}

var (
	testLinkRouterAPI  linkRouterAPI
	testLinkRouterSync bool
)

func activeLinkRouter() linkRouterAPI {
	if testLinkRouterAPI != nil {
		return testLinkRouterAPI
	}
	if online != nil && online.c != nil {
		return zaloLinkRouterAdapter{c: online.c}
	}
	return nil
}

func runLinkRouteTask(timeout time.Duration, work func(ctx context.Context, r linkRouterAPI) func()) bool {
	router := activeLinkRouter()
	if router == nil {
		return false
	}
	if testLinkRouterSync {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if uiFn := work(ctx, router); uiFn != nil {
			uiFn()
		}
		return true
	}
	parentCtx := context.Background()
	if online != nil && online.ctx != nil {
		parentCtx = online.ctx
	}
	run := func() {
		ctx, cancel := context.WithTimeout(parentCtx, timeout)
		defer cancel()
		if uiFn := work(ctx, router); uiFn != nil {
			postLinkUI(uiFn)
		}
	}
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
	return true
}

func isZaloCatalogURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 2048 || isDangerousURL(s) {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "catalog.zalo.me") || strings.HasPrefix(lower, "dev-catalog.zalo.me") {
		s = "https://" + s
	}
	u, ok := parseWebAddress(s)
	if !ok || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "catalog.zalo.me" || host == "dev-catalog.zalo.me"
}

// parseZaloPhoneLink detects clicked phone numbers (tel:, bare VN/E.164 phone)
// and Zalo personal phone links (zalo.me/<digits>, zaloapp.com/<digits>,
// zalo://phone/<digits>, chat.zalo.me/phone/<digits>).
func parseZaloPhoneLink(raw string) (phone string, isInline bool, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 256 || isDangerousURL(s) {
		return "", false, false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "tel:") {
		if norm, valid := normalizePhoneTarget(s[4:]); valid {
			return zalo.NormalizeVNPhone(norm), true, true
		}
		return "", false, false
	}
	if strings.HasPrefix(lower, "zalo://phone/") {
		rest := strings.Trim(s[len("zalo://phone/"):], "/")
		if q := strings.IndexAny(rest, "?#"); q >= 0 {
			rest = rest[:q]
		}
		if norm, valid := normalizePhoneTarget(rest); valid {
			return zalo.NormalizeVNPhone(norm), false, true
		}
		return "", false, false
	}
	cand := s
	if strings.HasPrefix(lower, "zalo://") {
		cand = "https://" + s[len("zalo://"):]
	} else if !strings.Contains(lower, "://") {
		if strings.HasPrefix(lower, "zalo.me/") || strings.HasPrefix(lower, "www.zalo.me/") ||
			strings.HasPrefix(lower, "zaloapp.com/") || strings.HasPrefix(lower, "www.zaloapp.com/") ||
			strings.HasPrefix(lower, "chat.zalo.me/") || strings.HasPrefix(lower, "chat.zaloapp.com/") {
			cand = "https://" + s
		}
	}
	if u, valid := parseWebAddress(cand); valid && u.Port() == "" {
		host := strings.ToLower(u.Hostname())
		if host == "zalo.me" || host == "www.zalo.me" || host == "zaloapp.com" || host == "www.zaloapp.com" || host == "chat.zalo.me" || host == "chat.zaloapp.com" {
			p := strings.Trim(u.Path, "/")
			if strings.HasPrefix(strings.ToLower(p), "phone/") {
				sub := strings.Trim(p[len("phone/"):], "/")
				if !strings.Contains(sub, "/") {
					if norm, okP := normalizePhoneTarget(sub); okP {
						return zalo.NormalizeVNPhone(norm), false, true
					}
				}
			} else if !strings.Contains(p, "/") && (host == "zalo.me" || host == "www.zalo.me" || host == "zaloapp.com" || host == "www.zaloapp.com") {
				clean := strings.TrimPrefix(p, "+")
				if len(clean) >= 8 && len(clean) <= 15 && strings.Trim(clean, "0123456789") == "" {
					return zalo.NormalizeVNPhone(p), false, true
				}
			}
		}
	}
	if !strings.Contains(s, "://") && !strings.Contains(s, "/") {
		if norm, valid := normalizeInlinePhoneTarget(s); valid {
			return zalo.NormalizeVNPhone(norm), true, true
		}
	}
	return "", false, false
}

// routeLink is the unified Real Zalo PC in-app link & deep-link router.
// Every clickable link surface (inline chat text, captions, rich link cards,
// OA actions, forwarded bundles, Right Panel, Library, group descriptions,
// composer help links, and OS zalo:// protocol) routes through this entrypoint.
func routeLink(rawURL string) bool {
	raw := strings.TrimSpace(rawURL)
	if raw == "" || len(raw) > 2048 {
		return false
	}
	if strings.IndexFunc(raw, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		// Allow inline phone strings containing spaces (e.g. "0912 345 678").
		if phone, isInline, ok := parseZaloPhoneLink(strings.ReplaceAll(raw, " ", "")); ok {
			openProfileByPhone(phone, isInline, false)
			return true
		}
		notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
		return false
	}
	if isDangerousURL(raw) {
		notice("Đường dẫn này không an toàn, vui lòng kiểm tra lại")
		return false
	}

	// 1. Zalo Group Invite Links (all 7+ canonical variants -> in-app instant jump or 360px GROUP_PREVIEW modal).
	if canonical, _, ok := parseZaloGroupInviteLink(raw); ok {
		openGroupPreviewModal(canonical, nil)
		return true
	}

	// 2. Zalo Catalog Links (catalog.zalo.me / dev-catalog.zalo.me -> in-app Catalog workspace).
	if isZaloCatalogURL(raw) {
		openCatalogWorkspace()
		return true
	}

	// 3. User / Phone Links (zalo.me/<digits>, zaloapp.com/<digits>, zalo://phone/<digits>, tel:, inline VN phone).
	// NEVER opens OS tel: picker or external browser!
	if phone, isInline, ok := parseZaloPhoneLink(raw); ok {
		openProfileByPhone(phone, isInline, false)
		return true
	}

	lower := strings.ToLower(raw)

	// 4. zalo:// Custom Protocol Deep Links (conversation?id=o<oaId>, phone, username, alias, creategroup, zalo_uri).
	if strings.HasPrefix(lower, "zalo://") {
		parsed, err := parseZaloURI(raw)
		if err != nil {
			notice("Liên kết Zalo không hợp lệ")
			return false
		}
		return routeParsedZaloLink(parsed)
	}

	// 5. chat.zalo.me / chat.zaloapp.com alias & creategroup links.
	cand := raw
	if strings.HasPrefix(lower, "www.") || strings.HasPrefix(lower, "chat.zalo.me/") || strings.HasPrefix(lower, "chat.zaloapp.com/") || strings.HasPrefix(lower, "zalo.me/") || strings.HasPrefix(lower, "zaloapp.com/") {
		cand = "https://" + raw
	}
	if u, ok := parseWebAddress(cand); ok && u.Port() == "" {
		host := strings.ToLower(u.Hostname())
		if host == "chat.zalo.me" || host == "chat.zaloapp.com" || host == "zalo.me" || host == "zaloapp.com" {
			p := strings.Trim(u.Path, "/")
			pLower := strings.ToLower(p)
			if strings.HasPrefix(pLower, "alias/") {
				alias := strings.Trim(p[len("alias/"):], "/")
				if alias != "" {
					openProfileByAlias(alias)
					return true
				}
			}
			if pLower == "creategroup" {
				openSocial("create", -1)
				return true
			}
		}
	}

	// 6. Email (mailto:) & External HTTP/HTTPS links via strict allowlist + safety checks.
	if strings.HasPrefix(lower, "mailto:") {
		return openExternalLinkSafe(raw)
	}
	if !strings.Contains(cand, "://") {
		if _, _, _, target, ok := extractInlineLinkToken(raw); ok && target != raw {
			return routeLink(target)
		}
	}
	return openExternalLinkSafe(cand)
}

// openInlineLinkDirect preserves the cross-file entrypoint used by right_panel.go,
// actions.go, social_ui.go, and message cards while delegating to unified routeLink.
func openInlineLinkDirect(target string) bool {
	return routeLink(target)
}

func routeParsedZaloLink(link zaloLink) bool {
	switch link.Kind {
	case "group_invite":
		openGroupPreviewModal(link.HTTPSURL, nil)
		return true
	case "phone":
		openProfileByPhone(zalo.NormalizeVNPhone(link.Value), false, false)
		return true
	case "username":
		openProfileByUsername(link.Value, false)
		return true
	case "alias":
		openProfileByAlias(link.Value)
		return true
	case "creategroup":
		openSocial("create", -1)
		return true
	case "conversation":
		switch link.Term {
		case "id":
			if link.IsOA {
				return openOAConversationByID(link.Value)
			}
			target := model.ID(link.Value)
			if r := activeLinkRouter(); r != nil && !r.SelfID().IsEmpty() {
				if normalizeUserID(target) == normalizeUserID(r.SelfID()) && !link.IsGroup {
					openSelfProfile()
					return true
				}
			}
			if openConversationByID(target) {
				return true
			}
			if !link.IsGroup {
				if openConversationByID(model.ID(strings.TrimPrefix(link.Value, "u"))) {
					return true
				}
				uid := normalizeUserID(target)
				if validID(uid) && groups != nil && groups.store != nil {
					showConversation("u"+uid, "Người dùng Zalo", 0, "")
					return true
				}
			}
			notice("Không tìm thấy hội thoại từ liên kết")
			return false
		case "phone":
			openProfileByPhone(zalo.NormalizeVNPhone(link.Value), false, true)
			return true
		case "username":
			openProfileByUsername(link.Value, true)
			return true
		}
	case "zalo_uri":
		if isZaloCatalogURL(link.HTTPSURL) {
			openCatalogWorkspace()
			return true
		}
		if canonical, _, ok := parseZaloGroupInviteLink(link.HTTPSURL); ok {
			openGroupPreviewModal(canonical, nil)
			return true
		}
		if phone, isInline, ok := parseZaloPhoneLink(link.HTTPSURL); ok {
			openProfileByPhone(phone, isInline, false)
			return true
		}
		return openExternalLinkSafe(link.HTTPSURL)
	}
	return false
}

func openProfileByPhone(phone string, isInline bool, openChat bool) {
	norm := zalo.NormalizeVNPhone(phone)
	if norm == "" {
		notice("Số điện thoại không hợp lệ.")
		return
	}
	if !runLinkRouteTask(15*time.Second, func(ctx context.Context, r linkRouterAPI) func() {
		prof, err := r.GetProfileByPhone(ctx, norm)
		if err != nil {
			msg := lookupErrorMessage(err)
			var apiErr *zalo.APIError
			if errors.As(err, &apiErr) && (apiErr.ErrorCode == 210 || apiErr.ErrorCode == 212 || apiErr.ErrorCode == 216 || apiErr.ErrorCode == 302) {
				msg = "Số điện thoại này chưa kích hoạt Zalo"
			}
			return func() { notice(msg) }
		}
		prof = normalizeUserProfile(prof)
		if prof == nil || prof.UID.IsEmpty() || prof.UID == "0" {
			return func() { notice("Số điện thoại này chưa kích hoạt Zalo") }
		}
		selfID := normalizeUserID(r.SelfID())
		return func() {
			if selfID != "" && prof.UID == selfID {
				openSelfProfile()
				return
			}
			if openChat && groups != nil && groups.store != nil {
				showConversation("u"+prof.UID, profileLabel(prof), 0, prof.Avatar)
				return
			}
			openProfileByUser(prof, "")
		}
	}) {
		if openChat {
			openSocial("lookup", -1)
			if social != nil {
				social.query = norm
				social.filter()
			}
			return
		}
		if isInline {
			notice("Cần kết nối tài khoản để tra cứu số điện thoại")
		} else {
			notice("Cần kết nối tài khoản để xem hồ sơ người dùng")
		}
	}
}

func openProfileByUsername(username string, openChat bool) {
	user := strings.TrimSpace(strings.TrimPrefix(username, "@"))
	if user == "" {
		notice("Tên người dùng không hợp lệ.")
		return
	}
	if !runLinkRouteTask(15*time.Second, func(ctx context.Context, r linkRouterAPI) func() {
		prof, err := r.SearchByUsername(ctx, user)
		if err != nil {
			return func() { notice(lookupErrorMessage(err)) }
		}
		prof = normalizeUserProfile(prof)
		if prof == nil || prof.UID.IsEmpty() || prof.UID == "0" {
			return func() { notice("Không tìm thấy tài khoản. Kiểm tra lại thông tin.") }
		}
		selfID := normalizeUserID(r.SelfID())
		return func() {
			if selfID != "" && prof.UID == selfID {
				openSelfProfile()
				return
			}
			if openChat && groups != nil && groups.store != nil {
				showConversation("u"+prof.UID, profileLabel(prof), 0, prof.Avatar)
				return
			}
			openProfileByUser(prof, "")
		}
	}) {
		openSocial("lookup", -1)
		if social != nil {
			social.query = "@" + user
			social.filter()
		}
	}
}

func openProfileByAlias(alias string) {
	needle := strings.ToLower(strings.TrimSpace(alias))
	if needle == "" {
		notice("Không tìm thấy người dùng")
		return
	}
	if groups != nil {
		for i, r := range groups.rows {
			if !r.Direct {
				continue
			}
			name := ""
			if i < len(people) {
				name = people[i].name
			}
			if strings.EqualFold(strings.TrimSpace(name), needle) || strings.EqualFold(strings.TrimSpace(r.Name), needle) {
				openPeerProfile(i)
				return
			}
		}
	}
	openProfileByUsername(alias, false)
}

func openOAConversationByID(rawOAID string) bool {
	oaID := strings.TrimSpace(rawOAID)
	if strings.HasPrefix(oaID, "o") || strings.HasPrefix(oaID, "O") {
		oaID = strings.TrimSpace(oaID[1:])
	}
	if oaID == "" {
		notice("Liên kết Official Account không hợp lệ")
		return false
	}
	if !runLinkRouteTask(15*time.Second, func(ctx context.Context, r linkRouterAPI) func() {
		mapped, err := r.ConvertOAIDs(ctx, []string{oaID})
		resolved := model.ID("")
		if err == nil {
			if id, ok := mapped[oaID]; ok && !id.IsEmpty() {
				resolved = id
			} else if id, ok := mapped["o"+oaID]; ok && !id.IsEmpty() {
				resolved = id
			} else {
				for _, id := range mapped {
					if !id.IsEmpty() {
						resolved = id
						break
					}
				}
			}
		}
		if resolved.IsEmpty() {
			resolved = model.ID(oaID)
		}
		oaUID := normalizeUserID(resolved)
		oaName := "Official Account"
		oaAvatar := ""
		var oaProf *model.OAProfile
		if p, infoErr := r.GetOAInfo(ctx, oaUID.String()); infoErr == nil && p != nil {
			oaProf = p
			if p.DisplayName != "" {
				oaName = p.DisplayName
			} else if p.ZaloName != "" {
				oaName = p.ZaloName
			}
			oaAvatar = p.Avatar
		}
		return func() {
			if openConversationByID("u"+oaUID) || openConversationByID(oaUID) {
				return
			}
			if groups != nil && groups.store != nil {
				showConversation("u"+oaUID, oaName, 0, oaAvatar)
				return
			}
			if oaProf != nil {
				openProfileByUser(&model.UserProfile{
					UID:         oaUID,
					DisplayName: oaName,
					ZaloName:    oaProf.ZaloName,
					Avatar:      oaProf.Avatar,
					Cover:       oaProf.Cover,
					Type:        oaProf.Type,
					OAInfo:      oaProf.OAInfo,
					OAStatus:    oaProf.OAStatus,
				}, "")
				return
			}
			notice("Không mở được Official Account")
		}
	}) {
		if openConversationByID("u"+model.ID(oaID)) || openConversationByID(model.ID(oaID)) {
			return true
		}
		notice("Cần kết nối tài khoản để mở Official Account")
	}
	return true
}

func parseWebAddress(raw string) (*url.URL, bool) {
	if raw == "" || len(raw) > 2048 || strings.IndexFunc(raw, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		return nil, false
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, false
	}
	return u, true
}

// normalizeZaloGroupLink is the single canonical Zalo group invite link
// normalizer shared by links.go, group_admin.go, message_cards_rich.go, and desktop.go.
// All 7+ variants normalize identically to "https://zalo.me/g/<code>":
//   - https://zalo.me/g/<code>, http://zalo.me/g/<code>
//   - https://zaloapp.com/g/<code>, http://zaloapp.com/g/<code>
//   - https://chat.zalo.me/g/<code>, http://chat.zalo.me/g/<code>
//   - zalo://zalo.me/g/<code>, zalo://zaloapp.com/g/<code>
func normalizeZaloGroupLink(raw string) (string, bool) {
	canonical, _, ok := parseZaloGroupInviteLink(raw)
	return canonical, ok
}

func parseZaloGroupInviteLink(raw string) (canonical string, code string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 2048 || strings.IndexFunc(s, func(r rune) bool {
		return r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	}) >= 0 {
		return "", "", false
	}
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "zalo://"):
		s = "https://" + s[len("zalo://"):]
	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
	case strings.HasPrefix(lower, "zalo.me/g/") || strings.HasPrefix(lower, "www.zalo.me/g/") ||
		strings.HasPrefix(lower, "zaloapp.com/g/") || strings.HasPrefix(lower, "www.zaloapp.com/g/") ||
		strings.HasPrefix(lower, "chat.zalo.me/g/") || strings.HasPrefix(lower, "chat.zaloapp.com/g/"):
		s = "https://" + s
	default:
		return "", "", false
	}
	u, valid := parseWebAddress(s)
	if !valid {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "zalo.me", "www.zalo.me", "chat.zalo.me", "zaloapp.com", "www.zaloapp.com", "chat.zaloapp.com":
	default:
		return "", "", false
	}
	if u.Port() != "" {
		return "", "", false
	}
	if !strings.HasPrefix(strings.ToLower(u.Path), "/g/") {
		return "", "", false
	}
	code = strings.TrimSuffix(u.Path[3:], "/")
	if code == "" || len(code) > 128 || strings.Contains(code, "/") || strings.Contains(code, "..") {
		return "", "", false
	}
	for _, r := range code {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return "", "", false
		}
	}
	return "https://zalo.me/g/" + code, code, true
}

func isZaloGroupInviteURL(raw string) bool {
	_, ok := normalizeZaloGroupLink(raw)
	return ok
}

func sanitizeLinkText(s string, maxLen int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
	if maxLen > 0 && len(s) > maxLen {
		r := []rune(s)
		if len(r) > maxLen {
			s = strings.TrimSpace(string(r[:maxLen]))
		}
	}
	return s
}

func sanitizePreviewThumb(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, ok := parseWebAddress(raw)
	if !ok {
		return ""
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return ""
	}
	return raw
}

func messageLinks(m inbox.Message) []string {
	if m.Recalled || m.Expire(time.Now().UnixMilli()) {
		return nil
	}
	var list []string
	add := func(link string) {
		if _, ok := parseWebAddress(link); !ok {
			return
		}
		for _, v := range list {
			if v == link {
				return
			}
		}
		list = append(list, link)
	}
	if m.Extra != "" {
		x := m.Details()
		add(x.Web)
		if c := x.Card(m); c.Type == model.MsgTypeLink {
			add(c.URL)
		}
	}
	if m.Plain && m.Text != "" {
		if strings.Contains(m.Text, "://") {
			for _, raw := range webAddress.FindAllString(m.Text, 16) {
				raw = strings.TrimRight(raw, ".,!?;:…’”»'")
				for strings.HasSuffix(raw, ")") && strings.Count(raw, "(") < strings.Count(raw, ")") {
					raw = strings.TrimSuffix(raw, ")")
				}
				for strings.HasSuffix(raw, "]") && strings.Count(raw, "[") < strings.Count(raw, "]") {
					raw = strings.TrimSuffix(raw, "]")
				}
				add(raw)
			}
		}
		for _, tok := range strings.Fields(m.Text) {
			if len(list) >= 16 {
				break
			}
			if _, _, _, target, ok := extractInlineLinkToken(tok); ok {
				if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
					add(target)
				}
			}
		}
	}
	return list
}

// messageLinkPreview builds the best available preview metadata for a link
// inside a message by merging stored card metadata with cached server results.
func messageLinkPreview(m inbox.Message, raw string) linkPreview {
	if m.Recalled || m.Expire(time.Now().UnixMilli()) {
		return linkPreview{}
	}
	u, ok := parseWebAddress(raw)
	if !ok {
		return linkPreview{}
	}
	p := linkPreview{
		URL:         raw,
		Domain:      u.Host,
		Source:      u.Host,
		GroupInvite: isZaloGroupInviteURL(raw),
		State:       linkPreviewIdle,
	}
	if m.Extra != "" {
		c := m.Card()
		if c.Type == model.MsgTypeLink && (c.URL == "" || c.URL == raw) {
			if t := sanitizeLinkText(c.Title, 240); t != "" {
				p.Title = t
				p.State = linkPreviewReady
			}
			if desc := sanitizeLinkText(c.Description, 400); desc != "" {
				p.Description = desc
			}
			if thumb := sanitizePreviewThumb(c.Thumbnail); thumb != "" {
				p.Thumbnail = thumb
			}
		}
	}
	if cached, found := linkPreviews.peek(raw); found {
		if cached.Title != "" {
			p.Title = cached.Title
		}
		if cached.Description != "" {
			p.Description = cached.Description
		}
		if cached.Thumbnail != "" {
			p.Thumbnail = cached.Thumbnail
		}
		if cached.Source != "" {
			p.Source = cached.Source
		}
		if cached.MediaJSON != "" {
			p.MediaJSON = cached.MediaJSON
		}
		if cached.GroupInvite {
			p.GroupInvite = true
			p.GroupID = cached.GroupID
			p.GroupName = cached.GroupName
			p.GroupDesc = cached.GroupDesc
			p.GroupAvatar = cached.GroupAvatar
			p.MemberCount = cached.MemberCount
			p.JoinApproval = cached.JoinApproval
		}
		if cached.SafeChecked {
			p.SafeChecked = true
			p.IsSafe = cached.IsSafe
			p.SafetyWarn = cached.SafetyWarn
		}
		if cached.State == linkPreviewReady {
			p.State = linkPreviewReady
			p.FetchedAt = cached.FetchedAt
			p.Error = ""
		} else if p.State != linkPreviewReady && cached.State == linkPreviewError {
			p.State = linkPreviewError
			p.Error = cached.Error
		}
	}
	if p.Title == "" && p.GroupInvite && p.GroupName != "" {
		p.Title = p.GroupName
	}
	return p
}

// lookupLinkPreview returns cached link preview metadata for timeline cards.
func lookupLinkPreview(raw string) (linkPreview, bool) {
	if _, ok := parseWebAddress(raw); !ok {
		return linkPreview{}, false
	}
	return linkPreviews.peek(raw)
}

// groupJoinErrorMessageVN maps all Zalo group invite-link errors to exact
// Real Zalo PC Vietnamese copy (never exposing raw Go/HTTP/JSON errors).
func groupJoinErrorMessageVN(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Quá thời gian tải thông tin nhóm."
	}
	if errors.Is(err, context.Canceled) {
		return "Đã hủy thao tác."
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case zalo.GroupJoinCodeWaitingApproval:
			return "Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt."
		case zalo.GroupJoinCodeAlreadyMember:
			return "Bạn đã là thành viên của nhóm."
		case zalo.GroupJoinCodeLinkNotFound:
			return "Link tham gia không tồn tại."
		case zalo.GroupJoinCodeLinkExpired:
			return "Link tham gia đã hết hạn."
		case zalo.GroupJoinCodeMaxGroups:
			return "Bạn đã vượt quá số nhóm cho phép."
		case zalo.GroupJoinCodeBlockedByOwner:
			return "Bạn đã bị trưởng nhóm chặn tham gia nhóm này."
		case zalo.GroupJoinCodeGroupFull:
			return "Nhóm đã vượt quá số lượng thành viên cho phép."
		case zalo.GroupJoinCodeNoPermission:
			return "Bạn không có quyền tham gia nhóm vào lúc này."
		case zalo.GroupJoinCodeNoModifyPermission:
			return "Bạn không có quyền thực hiện thay đổi trong nhóm vào lúc này."
		case 280, 281, 282, 283, 284, 285, 286:
			if len(apiErr.Data) > 0 {
				if m := boardObject(decodeObject(apiErr.Data)); m != nil {
					if msg := field(m, "error_message_localize"); msg != "" {
						return msg
					}
				}
			}
			return "Không thể tham gia nhóm do giới hạn Tin nhắn tự xóa."
		case zalo.GroupJoinCodeBlockShareLimit:
			return "Không thể tham gia vì đã đạt giới hạn trò chuyện có Chặn chia sẻ."
		case 221, -69, 429:
			return "Thao tác quá nhanh, vui lòng thử lại sau."
		case 401, 403:
			return "Bạn không có quyền truy cập liên kết nhóm này."
		}
		if len(apiErr.Data) > 0 {
			if m := boardObject(decodeObject(apiErr.Data)); m != nil {
				if msg := field(m, "error_message_localize"); msg != "" {
					return msg
				}
			}
		}
	}
	return "Không thể tham gia hoặc tải thông tin nhóm từ liên kết."
}

func linkErrorMessage(err error, groupInvite bool) string {
	if err == nil {
		return ""
	}
	if groupInvite {
		return groupJoinErrorMessageVN(err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Quá thời gian tải thông tin liên kết"
	}
	if errors.Is(err, context.Canceled) {
		return "Đã hủy tải thông tin liên kết"
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case 221, -69, 429:
			return "Thao tác quá nhanh, vui lòng thử lại sau"
		case 401, 403:
			return "Không có quyền truy cập liên kết này"
		}
	}
	return "Không tải được xem trước liên kết"
}

func resolveGroupCreatorInfo(info *model.GroupInfo) (uid model.ID, name, avatar string) {
	if info == nil {
		return "", "", ""
	}
	uid = normalizeUserID(info.CreatorID)
	check := func(list []model.MiniProfile) bool {
		for _, m := range list {
			if normalizeUserID(m.UID) == uid && uid != "" {
				if m.DisplayName != "" {
					name = m.DisplayName
				} else if m.ZaloName != "" {
					name = m.ZaloName
				}
				avatar = m.Avatar
				return name != ""
			}
		}
		return false
	}
	if !check(info.Admins) {
		check(info.CurrentMems)
	}
	if name == "" && len(info.Admins) > 0 {
		if info.Admins[0].DisplayName != "" {
			name = info.Admins[0].DisplayName
		} else {
			name = info.Admins[0].ZaloName
		}
		if uid == "" {
			uid = normalizeUserID(info.Admins[0].UID)
			avatar = info.Admins[0].Avatar
		}
	}
	return uid, name, avatar
}

func linkPreviewFromGroupInfo(canonical string, info *model.GroupInfo, fetchedAt time.Time) linkPreview {
	avatar := sanitizePreviewThumb(info.Avatar)
	if avatar == "" {
		avatar = sanitizePreviewThumb(info.FullAvatar)
	}
	desc := sanitizeLinkText(info.Desc, 320)
	_, creatorName, _ := resolveGroupCreatorInfo(info)
	summary := fmt.Sprintf("%d thành viên", info.TotalMember)
	if info.Setting.JoinAppr != 0 {
		summary += " · Cần duyệt tham gia"
	}
	if desc != "" {
		summary += " · " + desc
	}
	return linkPreview{
		URL:            canonical,
		Domain:         "zalo.me",
		Title:          sanitizeLinkText(info.Name, 240),
		Description:    summary,
		Thumbnail:      avatar,
		Source:         "zalo.me",
		GroupInvite:    true,
		GroupID:        info.GroupID,
		GroupName:      sanitizeLinkText(info.Name, 240),
		GroupDesc:      desc,
		GroupAvatar:    avatar,
		GroupType:      info.Type,
		CreatorID:      info.CreatorID,
		CreatorName:    creatorName,
		OAInfo:         info.OAInfo,
		Admins:         slices.Clone(info.Admins),
		CurrentMems:    slices.Clone(info.CurrentMems),
		LockViewMember: info.Setting.LockViewMember != 0,
		MemberCount:    info.TotalMember,
		JoinApproval:   info.Setting.JoinAppr != 0,
		State:          linkPreviewReady,
		FetchedAt:      fetchedAt,
	}
}

func fetchLinkPreview(ctx context.Context, cache *linkPreviewCache, svc linkServiceAPI, raw string, renew bool) (linkPreview, error) {
	raw = strings.TrimSpace(raw)
	u, ok := parseWebAddress(raw)
	if !ok {
		return linkPreview{}, errors.New("invalid link URL")
	}
	if cache == nil {
		cache = linkPreviews
	}
	if !renew {
		if cached, fresh := cache.get(raw); fresh && cached.State == linkPreviewReady {
			return cached, nil
		}
	}
	if svc == nil {
		return linkPreview{}, errors.New("link service unavailable")
	}
	prev, hasPrev := cache.peek(raw)
	if canonical, _, isGroup := parseZaloGroupInviteLink(raw); isGroup {
		info, err := svc.GetInfoByLink(ctx, canonical, 1)
		if err != nil {
			msg := linkErrorMessage(err, true)
			if !hasPrev || prev.State != linkPreviewReady {
				cache.put(linkPreview{
					URL:         canonical,
					Domain:      "zalo.me",
					Source:      "zalo.me",
					GroupInvite: true,
					State:       linkPreviewError,
					Error:       msg,
					FetchedAt:   cache.currentTime(),
				})
			}
			return prev, err
		}
		if info == nil || strings.TrimSpace(info.Name) == "" {
			err := errors.New("missing group info")
			if !hasPrev || prev.State != linkPreviewReady {
				cache.put(linkPreview{
					URL:         canonical,
					Domain:      "zalo.me",
					Source:      "zalo.me",
					GroupInvite: true,
					State:       linkPreviewError,
					Error:       "Không tìm thấy thông tin nhóm",
					FetchedAt:   cache.currentTime(),
				})
			}
			return prev, err
		}
		p := linkPreviewFromGroupInfo(canonical, info, cache.currentTime())
		cache.put(p)
		return p, nil
	}
	var card *model.LinkCard
	var err error
	if renew {
		card, err = svc.RenewLink(ctx, raw)
	} else {
		card, err = svc.ParseLink(ctx, raw)
	}
	if err != nil {
		msg := linkErrorMessage(err, false)
		if !hasPrev || prev.State != linkPreviewReady {
			cache.put(linkPreview{
				URL:       raw,
				Domain:    u.Host,
				Source:    u.Host,
				State:     linkPreviewError,
				Error:     msg,
				FetchedAt: cache.currentTime(),
			})
		}
		return prev, err
	}
	p := linkPreview{
		URL:       raw,
		Domain:    u.Host,
		Title:     u.Host,
		Source:    u.Host,
		State:     linkPreviewReady,
		FetchedAt: cache.currentTime(),
	}
	if card != nil {
		if t := sanitizeLinkText(card.Title, 240); t != "" {
			p.Title = t
		}
		p.Description = sanitizeLinkText(card.Description, 400)
		p.Thumbnail = sanitizePreviewThumb(card.ThumbURL)
		if src := sanitizeLinkText(card.Src, 128); src != "" {
			p.Source = src
		}
		p.MediaJSON = strings.TrimSpace(card.MediaJSON)
	}
	cache.put(p)
	return p, nil
}

func decodeURLSafety(safety *model.URLSafety) (isSafe bool, decided bool) {
	if safety == nil {
		return true, false
	}
	return safety.IsSafe, true
}

func checkLinkSafety(ctx context.Context, cache *linkPreviewCache, svc linkServiceAPI, raw string) (bool, string, error) {
	u, ok := parseWebAddress(raw)
	if !ok {
		return false, "Địa chỉ liên kết không hợp lệ", errors.New("invalid link URL")
	}
	if cache == nil {
		cache = linkPreviews
	}
	if cached, found := cache.peek(raw); found && cached.SafeChecked {
		return cached.IsSafe, cached.SafetyWarn, nil
	}
	if svc == nil {
		return true, "", nil
	}
	safety, err := svc.ScanURL(ctx, raw)
	if err != nil {
		return true, "", err
	}
	isSafe, decided := decodeURLSafety(safety)
	if !decided {
		return true, "", nil
	}
	warn := ""
	if !isSafe {
		warn = "Cảnh báo: Zalo đánh dấu liên kết tới " + u.Host + " có thể không an toàn."
	}
	cache.setSafety(raw, isSafe, warn)
	return isSafe, warn, nil
}

func externalOpenPrompt(raw string, p linkPreview) (title, body string, ok bool) {
	u, valid := parseWebAddress(raw)
	if !valid {
		return "", "", false
	}
	title = "Mở liên kết"
	var lines []string
	if p.SafeChecked && !p.IsSafe {
		title = "Cảnh báo liên kết không an toàn"
		warn := p.SafetyWarn
		if warn == "" {
			warn = "Cảnh báo: Liên kết này có thể không an toàn."
		}
		lines = append(lines, warn)
	}
	if strings.Contains(strings.ToLower(u.Hostname()), "xn--") {
		lines = append(lines, "Lưu ý: Tên miền quốc tế hóa (Punycode): "+u.Hostname())
	}
	lines = append(lines, "Mở trang sau bằng trình duyệt mặc định?", u.Host, raw)
	return title, strings.Join(lines, "\n"), true
}

func openExternalURL(raw string) error {
	if isDangerousURL(raw) {
		return errors.New("unsafe link URL")
	}
	if _, ok := parseWebAddress(raw); !ok {
		return errors.New("invalid link URL")
	}
	if browserOpen == nil {
		return errors.New("browser open unavailable")
	}
	if browserOpen(raw) != 0 {
		return errors.New("browser open failed")
	}
	return nil
}

func joinGroupByInviteLink(ctx context.Context, svc linkServiceAPI, raw string) (joinGroupResult, error) {
	canonical, _, ok := parseZaloGroupInviteLink(raw)
	if !ok {
		return joinGroupResult{}, errors.New("Link tham gia không tồn tại.")
	}
	if svc == nil {
		return joinGroupResult{}, errors.New("group service unavailable")
	}
	data, err := svc.JoinByLink(ctx, canonical)
	if err != nil {
		if zalo.IsGroupJoinWaitingApproval(err) {
			return joinGroupResult{
				CanonicalLink: canonical,
				PendingAppr:   true,
				Message:       "Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt.",
			}, nil
		}
		if zalo.IsGroupJoinAlreadyMember(err) {
			return joinGroupResult{
				CanonicalLink: canonical,
				AlreadyMember: true,
				Message:       "Bạn đã là thành viên của nhóm.",
			}, nil
		}
		return joinGroupResult{CanonicalLink: canonical}, fmt.Errorf("%s: %w", groupJoinErrorMessageVN(err), err)
	}
	res := joinGroupResult{CanonicalLink: canonical, Message: "Đã tham gia nhóm"}
	var obj object
	if json.Unmarshal(decodeObject(data), &obj) == nil {
		res.GroupID = model.ID(field(obj, "groupId", "grid", "id"))
		if status := strings.ToLower(field(obj, "status", "joinStatus")); status == "pending" || status == "waiting" || field(obj, "needApproval", "pendingApproval") == "1" || cloudFlag(obj["pending"]) || cloudFlag(obj["isPending"]) {
			res.PendingAppr = true
			res.Message = "Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt."
		} else if status == "joined" || status == "already_joined" || field(obj, "alreadyMember") == "1" {
			res.AlreadyMember = true
			res.Message = "Bạn đã là thành viên của nhóm."
		} else if !res.GroupID.IsEmpty() {
			res.Message = "Đã tham gia nhóm"
		}
	}
	return res, nil
}

func sendLinkMessage(ctx context.Context, svc linkServiceAPI, targetID model.ID, direct bool, raw, title, desc, thumb, source, mediaJSON string) (*model.SendResult, error) {
	return sendLinkWithText(ctx, svc, targetID, direct, outgoingLink{
		url: raw, title: title, description: desc, thumbnail: thumb, source: source, media: mediaJSON, text: raw,
	})
}

type outgoingLink struct {
	url, title, description, thumbnail, source, media, text, clientID string
	ttl                                                               int64
	linkType                                                          int
}

func sendLinkWithText(ctx context.Context, svc linkServiceAPI, targetID model.ID, direct bool, link outgoingLink) (*model.SendResult, error) {
	u, ok := parseWebAddress(link.url)
	if !ok {
		return nil, errors.New("invalid link URL")
	}
	if svc == nil {
		return nil, errors.New("link service unavailable")
	}
	title := sanitizeLinkText(link.title, 512)
	if title == "" {
		title = u.Host
	}
	desc := sanitizeLinkText(link.description, 400)
	thumb := sanitizePreviewThumb(link.thumbnail)
	source := sanitizeLinkText(link.source, 255)
	if source == "" {
		source = u.Host
	}
	var media any
	if link.media != "" {
		media = link.media
	}
	var res *model.SendResult
	var err error
	if direct {
		res, err = svc.SendDirectLink(ctx, zalo.SendLinkReq{
			ToUID:       model.ID(strings.TrimPrefix(targetID.String(), "u")),
			URL:         link.url,
			Title:       title,
			Description: desc,
			Thumbnail:   thumb,
			Text:        link.text,
			ClientID:    link.clientID,
			TTL:         link.ttl,
			Type:        link.linkType,
			Source:      source,
			Media:       media,
		})
	} else {
		res, err = svc.SendGroupLink(ctx, zalo.GroupLinkReq{
			GroupID:     targetID,
			URL:         link.url,
			Title:       title,
			Description: desc,
			Thumbnail:   thumb,
			Text:        link.text,
			ClientID:    link.clientID,
			TTL:         link.ttl,
			Type:        link.linkType,
			Source:      source,
			Media:       media,
		})
	}
	if err != nil {
		return nil, err
	}
	if res == nil || res.MsgID.IsEmpty() || res.MsgID == "0" {
		return nil, errors.New("link receipt missing")
	}
	return res, nil
}

func linkMenu(m inbox.Message) {
	list := messageLinks(m)
	if len(list) == 0 {
		notice("Liên kết không còn khả dụng")
		return
	}
	if len(list) == 1 {
		linkDetails(m, list[0], nil)
		return
	}
	d := newSheet("Liên kết trong tin nhắn", nil)
	for _, link := range list {
		p := messageLinkPreview(m, link)
		title := p.Title
		if title == "" {
			title = p.Domain
		}
		detail := link
		if p.GroupInvite && p.GroupName != "" {
			title = "Nhóm: " + p.GroupName
			detail = p.Description
		} else if p.Domain != "" && title != p.Domain {
			detail = p.Domain + " · " + link
		}
		img := ""
		if mediaURL(p.Thumbnail) {
			img = p.Thumbnail
		}
		d.rows = append(d.rows, sheetRow{
			title:  title,
			detail: detail,
			icon:   "icon-outline-link",
			image:  img,
			pick:   func() { linkDetails(m, link, func() { linkMenu(m) }) },
		})
	}
}

func linkDetails(m inbox.Message, raw string, back func()) {
	u, ok := parseWebAddress(raw)
	if !ok || m.Recalled || m.Expire(time.Now().UnixMilli()) {
		return
	}
	p := messageLinkPreview(m, raw)
	sheetTitle := "Liên kết"
	if p.GroupInvite {
		sheetTitle = "Liên kết nhóm Zalo"
	}
	d := newSheet(sheetTitle, back)
	populateLinkDetailRows(d, m, raw, u, p, back)
	if online != nil && p.State != linkPreviewReady {
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			fetched, err := fetchLinkPreview(ctx, linkPreviews, zaloLinkService{c: c}, raw, false)
			if err != nil {
				return func() {
					if d == sheet {
						d.status = linkErrorMessage(err, p.GroupInvite)
					}
				}, nil
			}
			return func() {
				if d == sheet {
					d.rows = nil
					d.status = ""
					populateLinkDetailRows(d, m, raw, u, fetched, back)
				}
			}, nil
		})
	}
}

func populateLinkDetailRows(d *deskSheet, m inbox.Message, raw string, u *url.URL, p linkPreview, back func()) {
	headerTitle := p.Title
	if headerTitle == "" {
		headerTitle = u.Host
	}
	headerDetail := u.Host
	if p.Description != "" {
		headerDetail = p.Description
	} else if headerTitle == u.Host {
		headerDetail = raw
	}
	img := ""
	if mediaURL(p.Thumbnail) {
		img = p.Thumbnail
	}
	headerIcon := "icon-outline-link"
	if p.GroupInvite {
		headerIcon = "outline-add-member"
	}
	d.rows = append(d.rows, sheetRow{
		title:  headerTitle,
		detail: headerDetail,
		icon:   headerIcon,
		image:  img,
		pick: func() {
			info := headerTitle + "\n" + u.Host + "\n" + raw
			if p.Description != "" {
				info = headerTitle + "\n" + p.Description + "\n" + u.Host + "\n" + raw
			}
			confirm("Địa chỉ liên kết", info, nil)
		},
	})
	if p.GroupInvite {
		if canonical, _, valid := parseZaloGroupInviteLink(raw); valid && online != nil {
			detail := u.Host
			if p.GroupName != "" {
				detail = fmt.Sprintf("%s · %d thành viên", p.GroupName, p.MemberCount)
			}
			d.add("outline-add-member", "Xem & tham gia nhóm Zalo", detail, func() {
				openGroupInvitePreview(canonical, func() { linkDetails(m, raw, back) })
			})
		}
	}
	if browserOpen != nil {
		d.add("icon-outline-link", "Mở bằng trình duyệt", u.Host, func() {
			showOpen := func(cur linkPreview) {
				title, body, valid := externalOpenPrompt(raw, cur)
				if !valid {
					notice("Liên kết không hợp lệ")
					return
				}
				confirm(title, body, func() {
					if openExternalURL(raw) != nil {
						notice("Không mở được trình duyệt")
					}
				})
			}
			if online != nil && !p.SafeChecked {
				d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
					_, _, _ = checkLinkSafety(ctx, linkPreviews, zaloLinkService{c: c}, raw)
					latest := messageLinkPreview(m, raw)
					return func() {
						if d == sheet {
							showOpen(latest)
						}
					}, nil
				})
				return
			}
			showOpen(p)
		})
	}
	d.add("outline-copy", "Sao chép liên kết", "", func() { copyText(raw) })
	if online != nil && !p.GroupInvite {
		d.add("icon-outline-sync", "Làm mới xem trước", u.Host, func() {
			d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
				refreshed, err := fetchLinkPreview(ctx, linkPreviews, zaloLinkService{c: c}, raw, true)
				if err != nil {
					return func() {
						if d == sheet {
							d.status = linkErrorMessage(err, false)
						}
					}, nil
				}
				return func() {
					if d == sheet {
						d.rows = nil
						d.status = ""
						populateLinkDetailRows(d, m, raw, u, refreshed, back)
						notice("Đã làm mới xem trước")
					}
				}, nil
			})
		})
	}
	if !m.Transient {
		d.add("outline-pin", "Lưu liên kết trên máy", "", func() {
			if keepItem(itemFor("saved", raw)) {
				dismissSheet()
				notice("Đã lưu liên kết")
			}
		})
	}
	if m.ID != "" && groups != nil && selected >= 0 && selected < len(groups.rows) {
		slot, id := selected, groups.rows[selected].ID
		d.add("tab-msg-act", "Xem trong hội thoại", time.UnixMilli(m.At).Format("15:04 · 02/01/2006"), func() { jumpMessage(slot, id, m.ID, "") })
	}
}

// =============================================================================
// Unified 360px Real Zalo PC GROUP_PREVIEW Modal (AXH7 + be72)
// =============================================================================

const (
	groupPreviewModalW     = 360
	groupPreviewLobbyCopy  = "Bạn đang ở phòng chờ. Hãy tham gia chat để cùng trò chuyện với mọi người trong nhóm."
	groupPreviewMaxAvatars = 5
)

type groupPreviewLoadRes struct {
	info   *model.GroupInfo
	selfID model.ID
	err    error
}

type groupPreviewJoinRes struct {
	res joinGroupResult
	err error
}

type groupPreviewDescHit struct {
	rect   shellRect
	target string
}

type groupPreviewMemberHit struct {
	rect   shellRect
	uid    model.ID
	name   string
	avatar string
}

type groupPreviewPanel struct {
	canonicalURL string
	back         func()
	loading      bool
	joining      bool
	errMsg       string
	info         *model.GroupInfo
	descExpanded bool
	hoverKey     string

	closeR      shellRect
	cancelBtnR  shellRect
	joinBtnR    shellRect
	creatorR    shellRect
	descToggleR shellRect
	descHits    []groupPreviewDescHit
	memberHits  []groupPreviewMemberHit

	loadCh chan groupPreviewLoadRes
	joinCh chan groupPreviewJoinRes
	cancel context.CancelFunc
}

func groupPreviewModalOpen() (*groupPreviewPanel, bool) {
	if sheet == nil || sheet.panel == nil {
		return nil, false
	}
	p, ok := sheet.panel.(*groupPreviewPanel)
	return p, ok && p != nil
}

func isAlreadyLocalGroupMember(gid model.ID) bool {
	clean := model.ID(strings.TrimSpace(gid.StripGroupPrefix()))
	if clean == "" || groups == nil {
		return false
	}
	for _, r := range groups.rows {
		if r.Direct || r.Left {
			continue
		}
		if model.ID(r.ID.StripGroupPrefix()) == clean {
			return true
		}
	}
	return false
}

// isSelfMemberOfGroupInfo checks whether selfID is already a member of the group
// returned by GetInfoByLinkAll (admins, currentMems, memberIds, creatorId, or
// active local groups.rows), mirroring Real Zalo PC AXH7:168555.
func isSelfMemberOfGroupInfo(info *model.GroupInfo, selfID model.ID) bool {
	if info == nil {
		return false
	}
	if isAlreadyLocalGroupMember(info.GroupID) {
		return true
	}
	self := normalizeUserID(selfID)
	if self == "" {
		return false
	}
	if normalizeUserID(info.CreatorID) == self {
		return true
	}
	for _, m := range info.CurrentMems {
		if normalizeUserID(m.UID) == self {
			return true
		}
	}
	for _, m := range info.Admins {
		if normalizeUserID(m.UID) == self {
			return true
		}
	}
	for _, id := range info.MemberIDs {
		if normalizeUserID(id) == self {
			return true
		}
	}
	for _, id := range info.AdminIDs {
		if normalizeUserID(id) == self {
			return true
		}
	}
	return false
}

func jumpToGroupConversation(gid model.ID, name string, totalMember int, avatar string) {
	clean := model.ID(strings.TrimSpace(gid.StripGroupPrefix()))
	if clean == "" {
		return
	}
	if openConversationByID(clean) {
		return
	}
	if groups != nil && groups.store != nil {
		if name == "" {
			name = "Nhóm Zalo"
		}
		showConversation(clean, name, totalMember, avatar)
	}
}

func visiblePreviewMembers(info *model.GroupInfo) (members []model.MiniProfile, total int) {
	if info == nil {
		return nil, 0
	}
	seen := make(map[model.ID]bool, len(info.Admins)+len(info.CurrentMems))
	addList := func(list []model.MiniProfile) {
		for _, m := range list {
			uid := normalizeUserID(m.UID)
			if uid != "" {
				if seen[uid] {
					continue
				}
				seen[uid] = true
			}
			members = append(members, m)
		}
	}
	// Privacy rule (be72): when lockViewMember is enabled, hide non-admin members.
	if info.Setting.LockViewMember != 0 {
		addList(info.Admins)
		return members, len(members)
	}
	addList(info.Admins)
	addList(info.CurrentMems)
	total = info.TotalMember
	if total < len(members) {
		total = len(members)
	}
	return members, total
}

func openGroupPreviewModal(raw string, back func()) {
	canonical, _, ok := parseZaloGroupInviteLink(raw)
	if !ok {
		notice("Link tham gia không tồn tại.")
		return
	}

	router := activeLinkRouter()
	// Fast path: if cached group info already maps to an active joined group, jump straight in!
	if router == nil {
		if cached, fresh := linkPreviews.get(canonical); fresh && cached.GroupInvite && isAlreadyLocalGroupMember(cached.GroupID) {
			jumpToGroupConversation(cached.GroupID, cached.GroupName, cached.MemberCount, cached.GroupAvatar)
			return
		}
	}

	if router == nil {
		d := newSheet("Thông tin nhóm", back)
		d.panel = &groupPreviewPanel{
			canonicalURL: canonical,
			back:         back,
			errMsg:       "Cần kết nối tài khoản để xem thông tin nhóm.",
		}
		wakeUI()
		return
	}

	// Synchronous test path (zero race, zero modal flash when already a member!).
	if testLinkRouterSync {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		info, err := router.GetInfoByLinkAll(ctx, canonical)
		cancel()
		if err != nil {
			d := newSheet("Thông tin nhóm", back)
			d.panel = &groupPreviewPanel{
				canonicalURL: canonical,
				back:         back,
				errMsg:       groupJoinErrorMessageVN(err),
			}
			return
		}
		if info == nil || strings.TrimSpace(info.Name) == "" {
			d := newSheet("Thông tin nhóm", back)
			d.panel = &groupPreviewPanel{
				canonicalURL: canonical,
				back:         back,
				errMsg:       "Không tìm thấy thông tin nhóm.",
			}
			return
		}
		linkPreviews.put(linkPreviewFromGroupInfo(canonical, info, time.Now()))
		if isSelfMemberOfGroupInfo(info, router.SelfID()) {
			dismissSheet()
			jumpToGroupConversation(info.GroupID, info.Name, info.TotalMember, info.Avatar)
			return
		}
		title := "Thông tin nhóm"
		if isCommunityGroup(info) {
			title = "Thông tin cộng đồng"
		}
		d := newSheet(title, back)
		d.panel = &groupPreviewPanel{
			canonicalURL: canonical,
			back:         back,
			info:         info,
			loadCh:       make(chan groupPreviewLoadRes, 1),
			joinCh:       make(chan groupPreviewJoinRes, 1),
		}
		return
	}

	// Live async flow: open loading 360px modal -> fetch GetInfoByLinkAll ->
	// if already a member, close modal immediately & jump straight to group!
	parentCtx := context.Background()
	if online != nil && online.ctx != nil {
		parentCtx = online.ctx
	}
	ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
	p := &groupPreviewPanel{
		canonicalURL: canonical,
		back:         back,
		loading:      true,
		loadCh:       make(chan groupPreviewLoadRes, 1),
		joinCh:       make(chan groupPreviewJoinRes, 1),
		cancel:       cancel,
	}
	d := newSheet("Thông tin nhóm", back)
	d.panel = p
	wakeUI()

	run := func() {
		defer cancel()
		info, err := router.GetInfoByLinkAll(ctx, canonical)
		p.loadCh <- groupPreviewLoadRes{info: info, selfID: router.SelfID(), err: err}
		wakeUI()
	}
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

func openGroupInvitePreview(raw string, back func()) {
	openGroupPreviewModal(raw, back)
}

func (p *groupPreviewPanel) modalBounds() (x, y, w, h int) {
	w = min(groupPreviewModalW, max(300, W-32))
	if W <= 0 {
		w = groupPreviewModalW
	}
	if p.loading {
		h = 240
	} else if p.info == nil {
		h = 250
	} else {
		h = 340
		if strings.TrimSpace(p.info.Desc) != "" {
			lines := safeWrapText(p.info.Desc, w-40, 8)
			shown := min(3, len(lines))
			if p.descExpanded {
				shown = min(8, len(lines))
			}
			h += max(0, (shown-2)*18)
			if len(lines) > 3 {
				h += 22
			}
		}
		if p.info.Setting.JoinAppr != 0 {
			h += 24
		}
		if p.errMsg != "" {
			h += 28
		}
	}
	maxH := 520
	if H > 80 {
		maxH = min(520, H-40)
	}
	h = min(maxH, max(230, h))
	x = max(8, (W-w)/2)
	y = max(8, (H-h)/2)
	return x, y, w, h
}

func (p *groupPreviewPanel) animating() bool {
	return p.loading || p.joining
}

func (p *groupPreviewPanel) close() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

func (p *groupPreviewPanel) onInput(*deskSheet) {}
func (p *groupPreviewPanel) scroll(*deskSheet, int) {
}

func (p *groupPreviewPanel) key(d *deskSheet, code int, _ bool) bool {
	if code == 27 { // Esc
		if !p.joining {
			d.close(true)
		}
		return true
	}
	if code == 13 && p.info != nil && !p.loading && !p.joining {
		p.triggerJoin(d)
		return true
	}
	return false
}

func (p *groupPreviewPanel) applyJoinResult(res joinGroupResult, err error) {
	p.joining = false
	if err != nil {
		p.errMsg = groupJoinErrorMessageVN(err)
		return
	}
	gid := res.GroupID
	name := ""
	total := 0
	avatar := ""
	if p.info != nil {
		if gid.IsEmpty() {
			gid = p.info.GroupID
		}
		name = p.info.Name
		total = p.info.TotalMember
		avatar = p.info.Avatar
	}
	dismissSheet()
	if res.PendingAppr {
		notice("Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt.")
		return
	}
	if res.AlreadyMember {
		notice("Bạn đã là thành viên của nhóm.")
		if !gid.IsEmpty() {
			jumpToGroupConversation(gid, name, total, avatar)
		}
		return
	}
	if !gid.IsEmpty() {
		jumpToGroupConversation(gid, name, total, avatar)
	}
	if res.Message != "" {
		notice(res.Message)
	} else {
		notice("Đã tham gia nhóm")
	}
}

func (p *groupPreviewPanel) triggerJoin(d *deskSheet) {
	if p.loading || p.joining || p.info == nil {
		return
	}
	router := activeLinkRouter()
	if router == nil {
		p.errMsg = "Cần kết nối tài khoản để tham gia nhóm."
		return
	}
	p.joining = true
	p.errMsg = ""
	canonical := p.canonicalURL

	execJoin := func(ctx context.Context) (joinGroupResult, error) {
		raw, err := router.JoinByLink(ctx, canonical)
		if err != nil {
			if zalo.IsGroupJoinWaitingApproval(err) {
				return joinGroupResult{
					CanonicalLink: canonical,
					GroupID:       p.info.GroupID,
					PendingAppr:   true,
					Message:       "Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt.",
				}, nil
			}
			if zalo.IsGroupJoinAlreadyMember(err) {
				return joinGroupResult{
					CanonicalLink: canonical,
					GroupID:       p.info.GroupID,
					AlreadyMember: true,
					Message:       "Bạn đã là thành viên của nhóm.",
				}, nil
			}
			return joinGroupResult{CanonicalLink: canonical}, err
		}
		res := joinGroupResult{CanonicalLink: canonical, GroupID: p.info.GroupID, Message: "Đã tham gia nhóm"}
		var obj object
		if json.Unmarshal(decodeObject(raw), &obj) == nil {
			if id := model.ID(field(obj, "groupId", "grid", "id")); !id.IsEmpty() {
				res.GroupID = id
			}
			if status := strings.ToLower(field(obj, "status", "joinStatus")); status == "pending" || status == "waiting" || field(obj, "needApproval", "pendingApproval") == "1" || cloudFlag(obj["pending"]) || cloudFlag(obj["isPending"]) {
				res.PendingAppr = true
				res.Message = "Đã gửi yêu cầu tham gia nhóm. Vui lòng chờ trưởng/phó nhóm duyệt."
			} else if status == "joined" || status == "already_joined" || field(obj, "alreadyMember") == "1" {
				res.AlreadyMember = true
				res.Message = "Bạn đã là thành viên của nhóm."
			}
		}
		return res, nil
	}

	if testLinkRouterSync {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		res, err := execJoin(ctx)
		cancel()
		p.applyJoinResult(res, err)
		return
	}

	parentCtx := context.Background()
	if online != nil && online.ctx != nil {
		parentCtx = online.ctx
	}
	ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
	p.cancel = cancel
	if p.joinCh == nil {
		p.joinCh = make(chan groupPreviewJoinRes, 1)
	}
	run := func() {
		defer cancel()
		res, err := execJoin(ctx)
		p.joinCh <- groupPreviewJoinRes{res: res, err: err}
		wakeUI()
	}
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

func (p *groupPreviewPanel) poll(d *deskSheet) bool {
	changed := false
	if p.loadCh != nil {
		select {
		case res := <-p.loadCh:
			p.loading = false
			changed = true
			if res.err != nil {
				p.errMsg = groupJoinErrorMessageVN(res.err)
				return true
			}
			if res.info == nil || strings.TrimSpace(res.info.Name) == "" {
				p.errMsg = "Không tìm thấy thông tin nhóm."
				return true
			}
			linkPreviews.put(linkPreviewFromGroupInfo(p.canonicalURL, res.info, time.Now()))
			if isSelfMemberOfGroupInfo(res.info, res.selfID) {
				dismissSheet()
				jumpToGroupConversation(res.info.GroupID, res.info.Name, res.info.TotalMember, res.info.Avatar)
				return true
			}
			p.info = res.info
			if isCommunityGroup(res.info) {
				d.title = "Thông tin cộng đồng"
			} else {
				d.title = "Thông tin nhóm"
			}
		default:
		}
	}
	if p.joinCh != nil {
		select {
		case res := <-p.joinCh:
			p.applyJoinResult(res.res, res.err)
			changed = true
		default:
		}
	}
	return changed
}

func (p *groupPreviewPanel) hover(_ *deskSheet, mx, my int) bool {
	next := ""
	switch {
	case p.closeR.contains(mx, my):
		next = "close"
	case p.cancelBtnR.contains(mx, my):
		next = "cancel"
	case p.joinBtnR.contains(mx, my):
		next = "join"
	case p.creatorR.contains(mx, my):
		next = "creator"
	case p.descToggleR.contains(mx, my):
		next = "desc_toggle"
	default:
		for i, h := range p.descHits {
			if h.rect.contains(mx, my) {
				next = fmt.Sprintf("desc:%d", i)
				break
			}
		}
	}
	if next != p.hoverKey {
		p.hoverKey = next
		return true
	}
	return false
}

func (p *groupPreviewPanel) click(d *deskSheet, mx, my int, right bool) {
	if right {
		return
	}
	x, y, w, h := p.modalBounds()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		if !p.joining {
			d.close(true)
		}
		return
	}
	if p.closeR.contains(mx, my) || p.cancelBtnR.contains(mx, my) {
		if !p.joining {
			d.close(true)
		}
		return
	}
	if p.joinBtnR.contains(mx, my) && p.info != nil && !p.loading && !p.joining {
		p.triggerJoin(d)
		return
	}
	if p.creatorR.contains(mx, my) && p.info != nil {
		uid, name, avt := resolveGroupCreatorInfo(p.info)
		if validID(uid) {
			openUserProfileByUID(uid, name, avt)
			return
		}
	}
	if p.descToggleR.contains(mx, my) {
		p.descExpanded = !p.descExpanded
		return
	}
	for _, h := range p.descHits {
		if h.rect.contains(mx, my) {
			routeLink(h.target)
			return
		}
	}
	for _, mh := range p.memberHits {
		if mh.rect.contains(mx, my) && validID(mh.uid) {
			openUserProfileByUID(mh.uid, mh.name, mh.avatar)
			return
		}
	}
}

func (p *groupPreviewPanel) draw(d *deskSheet) {
	pal := theme
	x, y, w, h := p.modalBounds()
	p.closeR = shellRect{x + w - 40, y + 8, 32, 32}
	p.cancelBtnR = shellRect{}
	p.joinBtnR = shellRect{}
	p.creatorR = shellRect{}
	p.descToggleR = shellRect{}
	p.descHits = p.descHits[:0]
	p.memberHits = p.memberHits[:0]

	tint(0, 0, W, H, pal.scrim.rgb, pal.scrim.a)
	drawOverlayShadow(x, y, w, h, sheetModalR)
	box(x-1, y-1, w+2, h+2, sheetModalR+1, pal.line)
	box(x, y, w, h, sheetModalR, pal.bg)

	// Header (48px)
	hdrTitle := "Thông tin nhóm"
	if p.info != nil && isCommunityGroup(p.info) {
		hdrTitle = "Thông tin cộng đồng"
	}
	str(x+16, y+24, 16, hdrTitle, pal.fg, 1)
	if p.hoverKey == "close" {
		box(p.closeR.X, p.closeR.Y, p.closeR.W, p.closeR.H, 16, pal.hover)
	}
	ico("Close_24_Line", p.closeR.cx(), p.closeR.cy(), 18, pal.fg)
	fill(x, y+47, w, 1, pal.line)

	bodyTop := y + 48
	footerY := y + h - 56
	cx := x + w/2

	if p.loading {
		drawMediaLoadingRing(cx, bodyTop+60, 14, pal.accent)
		center(cx, bodyTop+96, 14, "Đang tải thông tin nhóm…", pal.sub, 0)
	} else if p.info == nil {
		ico("Warning_Circle_24_Line", cx, bodyTop+48, 28, pal.err)
		msg := p.errMsg
		if msg == "" {
			msg = "Không tìm thấy thông tin nhóm."
		}
		lines := safeWrapText(msg, w-40, 3)
		ly := bodyTop + 82
		for _, ln := range lines {
			center(cx, ly, 14, ln, pal.fg, 0)
			ly += 20
		}
	} else {
		info := p.info
		cy := bodyTop + 16

		// 68x68 group avatar
		avatar := sanitizePreviewThumb(info.Avatar)
		if avatar == "" {
			avatar = sanitizePreviewThumb(info.FullAvatar)
		}
		drawMemberAvatar(-1, info.GroupID.String(), info.Name, avatar, cx-34, cy, 68)
		cy += 68 + 12

		// Group name (up to 2 lines, 16px SemiBold)
		nameLines := safeWrapText(sanitizeLinkText(info.Name, 160), w-36, 2)
		for _, ln := range nameLines {
			center(cx, cy+8, 16, ln, pal.fg, 1)
			cy += 21
		}
		cy += 2

		// Subtitle: Verified OA badge OR "<N> thành viên • Tạo bởi <creator>"
		if info.OAInfo != nil && strings.TrimSpace(info.OAInfo.Name) != "" {
			oaLabel := "Nhóm của " + sanitizeLinkText(info.OAInfo.Name, 60)
			lw := safeTextWidth(oaLabel, 13, 0)
			startX := cx - lw/2
			if info.OAInfo.IsVerified {
				startX -= 9
			}
			str(startX, cy+7, 13, oaLabel, pal.sub, 0)
			if info.OAInfo.IsVerified {
				if !drawPCAsset("Verified_24_Filled", startX+lw+4, cy, 14, 14) {
					ico("Verified_24_Filled", startX+lw+11, cy+7, 13, 0xf59300)
				}
			}
			cy += 20
		} else {
			count := info.TotalMember
			if count <= 0 {
				count = len(info.CurrentMems)
			}
			creatorUID, creatorName, _ := resolveGroupCreatorInfo(info)
			if creatorName != "" {
				prefix := fmt.Sprintf("%d thành viên • Tạo bởi ", count)
				pw := safeTextWidth(prefix, 13, 0)
				cw := safeTextWidth(creatorName, 13, 1)
				avail := w - 32
				if pw+cw > avail {
					creatorName = trim(creatorName, max(40, avail-pw), 13, 1)
					cw = safeTextWidth(creatorName, 13, 1)
				}
				sx := cx - (pw+cw)/2
				str(sx, cy+7, 13, prefix, pal.sub, 0)
				col := pal.accent
				str(sx+pw, cy+7, 13, creatorName, col, 1)
				if validID(creatorUID) {
					p.creatorR = shellRect{sx + pw, cy - 2, cw, 18}
					if p.hoverKey == "creator" {
						fill(sx+pw, cy+14, cw, 1, col)
					}
				}
			} else {
				center(cx, cy+7, 13, fmt.Sprintf("%d thành viên", count), pal.sub, 0)
			}
			cy += 20
		}

		// Optional approval badge
		if info.Setting.JoinAppr != 0 {
			badge := "Cần trưởng/phó nhóm duyệt"
			bw := safeTextWidth(badge, 12, 0) + 16
			box(cx-bw/2, cy+1, bw, 20, 10, pal.subtle)
			center(cx, cy+11, 12, badge, pal.sub, 0)
			cy += 24
		}

		// Divider
		cy += 6
		fill(x+16, cy, w-32, 1, pal.line)
		cy += 10

		// Tokenized description OR lobby fallback copy
		desc := strings.TrimSpace(info.Desc)
		if desc != "" {
			allLines := safeWrapText(desc, w-36, 8)
			limit := min(3, len(allLines))
			if p.descExpanded {
				limit = len(allLines)
			}
			for _, ln := range allLines[:limit] {
				p.drawTokenizedDescLine(ln, x+18, cy+7, w-36)
				cy += 18
			}
			if len(allLines) > 3 {
				toggleLabel := "Xem chi tiết"
				if p.descExpanded {
					toggleLabel = "Thu gọn"
				}
				tw := safeTextWidth(toggleLabel, 13, 1)
				str(x+18, cy+7, 13, toggleLabel, pal.accent, 1)
				p.descToggleR = shellRect{x + 18, cy - 2, tw, 18}
				if p.hoverKey == "desc_toggle" {
					fill(x+18, cy+14, tw, 1, pal.accent)
				}
				cy += 20
			}
		} else {
			lobbyLines := safeWrapText(groupPreviewLobbyCopy, w-36, 3)
			for _, ln := range lobbyLines {
				center(cx, cy+7, 13, ln, pal.sub, 0)
				cy += 18
			}
		}

		// 5-member avatar strip (respecting lockViewMember!)
		members, totalVisible := visiblePreviewMembers(info)
		if len(members) > 0 && cy+40 < footerY {
			cy += 8
			shownCount := min(groupPreviewMaxAvatars, len(members))
			overflow := max(0, totalVisible-shownCount)
			const avaSz = 32
			const avaGap = 6
			slots := shownCount
			if overflow > 0 {
				slots++
			}
			stripW := slots*avaSz + max(0, slots-1)*avaGap
			sx := cx - stripW/2
			for i := 0; i < shownCount; i++ {
				m := members[i]
				mName := m.DisplayName
				if mName == "" {
					mName = m.ZaloName
				}
				drawMemberAvatar(-1, m.UID.String(), mName, m.Avatar, sx, cy, avaSz)
				p.memberHits = append(p.memberHits, groupPreviewMemberHit{
					rect:   shellRect{sx, cy, avaSz, avaSz},
					uid:    m.UID,
					name:   mName,
					avatar: m.Avatar,
				})
				sx += avaSz + avaGap
			}
			if overflow > 0 {
				circle(sx, cy, avaSz, pal.subtle)
				lbl := fmt.Sprintf("+%d", overflow)
				if overflow > 99 {
					lbl = "99+"
				}
				center(sx+avaSz/2, cy+avaSz/2, 11, lbl, pal.sub, 1)
			}
			cy += avaSz + 6
		}

		if p.errMsg != "" && cy+18 <= footerY {
			center(cx, footerY-14, 12, trim(p.errMsg, w-32, 12, 0), pal.err, 0)
		}
	}

	// Footer (56px): [Đóng] [Tham gia]
	fill(x, footerY, w, 1, pal.line)
	const btnH = 36
	btnY := footerY + (56-btnH)/2
	if p.info != nil {
		joinW := 104
		cancelW := 80
		joinX := x + w - 16 - joinW
		cancelX := joinX - 8 - cancelW
		p.cancelBtnR = shellRect{cancelX, btnY, cancelW, btnH}
		p.joinBtnR = shellRect{joinX, btnY, joinW, btnH}

		cancelBg := pal.subtle
		if p.hoverKey == "cancel" {
			cancelBg = pal.hover
		}
		box(p.cancelBtnR.X, p.cancelBtnR.Y, p.cancelBtnR.W, p.cancelBtnR.H, sheetBtnR, cancelBg)
		center(p.cancelBtnR.cx(), p.cancelBtnR.cy(), 14, "Đóng", pal.fg, 1)

		joinBg := pal.btnPrimary
		if p.joining {
			joinBg = pal.bgDisabled
		} else if p.hoverKey == "join" {
			joinBg = pal.btnPrimaryHover
		}
		joinLabel := "Tham gia"
		if p.joining {
			joinLabel = "Đang gửi…"
		}
		box(p.joinBtnR.X, p.joinBtnR.Y, p.joinBtnR.W, p.joinBtnR.H, sheetBtnR, joinBg)
		center(p.joinBtnR.cx(), p.joinBtnR.cy(), 14, joinLabel, pal.btnPrimaryFG, 1)
	} else {
		closeW := 84
		p.cancelBtnR = shellRect{x + w - 16 - closeW, btnY, closeW, btnH}
		cancelBg := pal.subtle
		if p.hoverKey == "cancel" {
			cancelBg = pal.hover
		}
		box(p.cancelBtnR.X, p.cancelBtnR.Y, p.cancelBtnR.W, p.cancelBtnR.H, sheetBtnR, cancelBg)
		center(p.cancelBtnR.cx(), p.cancelBtnR.cy(), 14, "Đóng", pal.fg, 1)
	}
}

func (p *groupPreviewPanel) drawTokenizedDescLine(line string, x, cy, maxW int) {
	pal := theme
	words := strings.SplitAfter(line, " ")
	tx := x
	rightEdge := x + maxW
	for _, tok := range words {
		if tx >= rightEdge {
			break
		}
		rawTok := strings.TrimSuffix(tok, " ")
		if pref, linkText, suff, target, ok := extractInlineLinkToken(rawTok); ok {
			trailingSpace := ""
			if strings.HasSuffix(tok, " ") {
				trailingSpace = " "
			}
			if pref != "" {
				pw := safeTextWidth(pref, 13, 0)
				str(tx, cy, 13, pref, pal.fg, 0)
				tx += pw
			}
			disp, _ := truncateInlineLinkDisplay(linkText)
			lw := safeTextWidth(disp, 13, 0)
			if tx+lw > rightEdge {
				disp = trim(disp, max(20, rightEdge-tx), 13, 0)
				lw = safeTextWidth(disp, 13, 0)
			}
			idx := len(p.descHits)
			str(tx, cy, 13, disp, pal.accent, 0)
			if p.hoverKey == fmt.Sprintf("desc:%d", idx) {
				fill(tx, cy+7, lw, 1, pal.accent)
			}
			p.descHits = append(p.descHits, groupPreviewDescHit{
				rect:   shellRect{tx, cy - 8, lw, 18},
				target: target,
			})
			tx += lw
			rest := suff + trailingSpace
			if rest != "" && tx < rightEdge {
				str(tx, cy, 13, rest, pal.fg, 0)
				tx += safeTextWidth(rest, 13, 0)
			}
			continue
		}
		tw := safeTextWidth(tok, 13, 0)
		if tx+tw > rightEdge {
			tok = trim(tok, max(20, rightEdge-tx), 13, 0)
			tw = safeTextWidth(tok, 13, 0)
		}
		str(tx, cy, 13, tok, pal.fg, 0)
		tx += tw
	}
}

func composeLink(i int) {
	if i < 0 || i >= len(groups.rows) || groups.rows[i].Left {
		return
	}
	row, name := groups.rows[i], people[i].name
	preset := ""
	if _, ok := parseWebAddress(strings.TrimSpace(draft)); ok {
		preset = strings.TrimSpace(draft)
	}
	form("Gửi liên kết", "https://…", preset, "Tiếp tục", func() { composeMore(i) }, func(raw string) {
		u, ok := parseWebAddress(raw)
		if !ok {
			sheet.status = "Nhập địa chỉ HTTP hoặc HTTPS hợp lệ"
			return
		}
		preview := linkPreview{URL: raw, Domain: u.Host, Source: u.Host}
		if cached, found := linkPreviews.peek(raw); found && cached.State == linkPreviewReady {
			preview = cached
		}
		d := form("Gửi liên kết", "Tiêu đề (không bắt buộc)", preview.Title, "Gửi", func() { composeLink(i); sheet.input = raw }, nil)
		renderPreviewRow := func(p linkPreview) {
			d.rows = nil
			title := p.Title
			if title == "" {
				title = u.Host
			}
			detail := p.Description
			if detail == "" {
				detail = raw
			}
			img := ""
			if mediaURL(p.Thumbnail) {
				img = p.Thumbnail
			}
			d.rows = append(d.rows, sheetRow{
				title:  title,
				detail: detail,
				icon:   "icon-outline-link",
				image:  img,
				pick:   func() { confirm("Địa chỉ liên kết", title+"\n"+raw, nil) },
			})
		}
		renderPreviewRow(preview)
		if online != nil && preview.State != linkPreviewReady {
			d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
				fetched, err := fetchLinkPreview(ctx, linkPreviews, zaloLinkService{c: c}, raw, false)
				if err != nil {
					return func() {}, nil
				}
				return func() {
					if d == sheet {
						preview = fetched
						if strings.TrimSpace(d.input) == "" && fetched.Title != "" && fetched.Title != u.Host {
							d.input = fetched.Title
						}
						renderPreviewRow(fetched)
					}
				}, nil
			})
		}
		d.accept = func(title string) {
			if title == "" {
				if preview.Title != "" {
					title = preview.Title
				} else {
					title = u.Host
				}
			}
			if len(title) > 512 {
				d.status = "Tiêu đề quá dài"
				return
			}
			confirmBody := "Gửi tới " + name + "?\n" + title
			if preview.Description != "" {
				confirmBody += "\n" + preview.Description
			}
			confirmBody += "\n" + raw
			confirm("Gửi liên kết", confirmBody, func() {
				if d != sheet || groups == nil || selected != i || i < 0 || i >= len(groups.rows) || groups.rows[i].ID != row.ID || groups.rows[i].Left {
					return
				}
				if local != nil {
					if local.postLink(i, title, raw) == nil {
						dismissSheet()
						groups.latest()
						local.reload()
					} else {
						d.status = "Không lưu được liên kết"
					}
					return
				}
				store := groups.store
				pSnap := preview
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					if !row.Direct && store.Left(row.ID) {
						return nil, errors.New("left group")
					}
					res, err := sendLinkMessage(ctx, zaloLinkService{c: c}, row.ID, row.Direct, raw, title, pSnap.Description, pSnap.Thumbnail, pSnap.Source, pSnap.MediaJSON)
					if err != nil {
						return nil, err
					}
					store.Echo(event.GroupMessage{
						GroupID: row.ID,
						IsSelf:  true,
						Message: model.Message{
							MsgID:       res.MsgID,
							CliMsgID:    res.ClientID,
							UIDFrom:     c.SelfID(),
							SenderName:  "Bạn",
							MsgType:     model.MsgTypeLink,
							Content:     title,
							Link:        &model.LinkCard{URL: raw, Title: title, Description: pSnap.Description, ThumbURL: pSnap.Thumbnail, Src: pSnap.Source},
							TimestampMS: time.Now().UnixMilli(),
						},
					})
					return func() { dismissSheet(); groups.latest(); notice("Đã gửi liên kết") }, nil
				})
			})
		}
	})
}

func (d *sampleDB) postLink(i int, title, link string) error {
	u, ok := parseWebAddress(link)
	if !ok {
		return fmt.Errorf("invalid URL")
	}
	if strings.TrimSpace(title) == "" {
		title = u.Host
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO messages(cid,at,sender,body,self) VALUES(?,?,'Bạn',?,1)", i, time.Now().UnixMilli(), title); err != nil {
		return err
	}
	cardPayload, _ := json.Marshal(model.LinkCard{URL: link, Title: title, Src: u.Host})
	raw := (inbox.Extra{Version: 1, Type: model.MsgTypeLink, Web: link, Payload: cardPayload}).Encode()
	if raw == "" {
		return fmt.Errorf("invalid URL")
	}
	if _, err = tx.Exec("INSERT INTO message_extras(mid,data) VALUES(last_insert_rowid(),?)", raw); err != nil {
		return err
	}
	return tx.Commit()
}
