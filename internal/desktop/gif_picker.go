package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	gifSourceSuggestion = 2 // Zalo PC SGG_SRC_SUGGESTION
	// PC getGifByCategory, searchGif and getGifTrending default to ten.
	// Only the initial trending fetch passes get_trending_limit explicitly.
	gifPageSize          = 10
	gifSearchLimit       = gifPageSize
	gifTrendingLimit     = 50
	gifSearchCacheTTL    = 24 * time.Hour // Zalo PC expired_cache_time: 86400s
	gifSearchCacheMax    = 16
	gifSearchDebounce    = 200 * time.Millisecond
	gifChatBarThrottle   = 300 * time.Millisecond
	gifRequestTimeout    = 15 * time.Second
	gifRecentLimit       = 20
	gifPanelWidth        = pcStickerPopW
	gifPanelHeight       = 420
	gifPanelHeaderH      = pcEmojiTabH
	gifPanelSearchTop    = pcEmojiTabH + 8
	gifPanelSearchH      = 32
	gifPanelContentTop   = gifPanelSearchTop + gifPanelSearchH + 6
	gifPanelTileH        = 65
	gifPanelTileGap      = 4
	gifPanelRowPitch     = gifPanelTileH + gifPanelTileGap
	gifPanelLabelH       = 40 // 13px text, 1.5 line height and 10px vertical padding
	gifPanelFooterAction = 36
)

// normalizeGIFSearchKeyword strips optional Zalo PC ChatBar "@GIF " or "#"
// prefixes before calling GiphySearch (matching vqHl.searchGifsByKeyWord).
func normalizeGIFSearchKeyword(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 4 && strings.EqualFold(s[:4], "@gif") && (len(s) == 4 || s[4] == ' ' || s[4] == '\t') {
		s = strings.TrimSpace(s[4:])
	}
	s = strings.TrimLeft(s, "#")
	return strings.TrimSpace(s)
}

type gifItem struct {
	ID                     string
	ContentID              json.RawMessage `json:"contentId,omitempty"`
	Title, Original, Thumb string
	Small, Preview         string
	Width, Height          int
}

func (g gifItem) animURL() string {
	if g.Small != "" {
		return g.Small
	}
	if g.Thumb != "" {
		return g.Thumb
	}
	return g.Original
}

func (g gifItem) posterURL() string {
	// Prefer crisp 200w_s.gif derived from fixed_width ahead of tiny <50 KB
	// quantized preview/small renditions.
	if derived := gifURL(giphyStaticThumb(g.Thumb)); derived != "" {
		return derived
	}
	if derived := gifURL(giphyStaticThumb(g.Small)); derived != "" {
		return derived
	}
	if g.Preview != "" {
		return g.Preview
	}
	if g.Thumb != "" {
		return g.Thumb
	}
	if g.Small != "" {
		return g.Small
	}
	return g.Original
}

func (g gifItem) canonicalKey() string {
	if g.ID != "" {
		return "id:" + g.ID
	}
	return "url:" + g.Original
}

func (g gifItem) valid() bool {
	return mediaURL(g.Original) && mediaURL(g.Thumb) && g.Width > 0 && g.Height > 0
}

type gifQuery struct {
	word, category, dictID, label string
	offset                        int
}

type gifCategory struct {
	ID, Name, Icon string
	IsDict         bool
}

// gifService is implemented directly by *zalo.StickerService and by mock
// services in unit tests.
type gifService interface {
	GiphyTrending(ctx context.Context, page, count int) (json.RawMessage, error)
	GiphySearch(ctx context.Context, keyword string, page, count int) (json.RawMessage, error)
	GiphyCategories(ctx context.Context) (json.RawMessage, error)
	GiphyGIFs(ctx context.Context, categoryID string, page, count int) (json.RawMessage, error)
	GiphyGIFsByDict(ctx context.Context, dictID string, page, count int) (json.RawMessage, error)
}

// Only media requests accept GIPHY. Account photos still use the Zalo hosts.
func mediaURL(raw string) bool {
	if avatarURL(raw) {
		return true
	}
	if len(raw) > 2048 {
		return false
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "i.giphy.com" {
		return strings.HasPrefix(u.Path, "/media/")
	}
	if !strings.HasPrefix(host, "media") || !strings.HasSuffix(host, ".giphy.com") {
		return false
	}
	suffix := strings.TrimSuffix(strings.TrimPrefix(host, "media"), ".giphy.com")
	return len(suffix) <= 2 && strings.Trim(suffix, "0123456789") == "" && (strings.HasPrefix(u.Path, "/media/") || strings.HasPrefix(u.Path, "/v1/"))
}

func gifURL(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	}
	if strings.HasPrefix(s, "http://") {
		s = "https://" + strings.TrimPrefix(s, "http://")
	}
	if !mediaURL(s) {
		return ""
	}
	return s
}

// giphyStaticThumb mirrors Zalo PC's _getThumbs helper for Giphy 200w URLs,
// inspecting u.Path so query strings (?cid=...&rid=200w.gif&ct=g) are preserved.
func giphyStaticThumb(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.Contains(strings.ToLower(u.Hostname()), ".giphy.com") {
		return ""
	}
	if !strings.HasSuffix(u.Path, "200w.gif") {
		return ""
	}
	u.Path = strings.TrimSuffix(u.Path, "200w.gif") + "200w_s.gif"
	return u.String()
}

func parseGIFs(raw json.RawMessage) ([]gifItem, int) {
	rows := objects(raw, "data_list", "items", "gifs", "results", "list")
	var list []gifItem
	for _, r := range rows {
		orig := boardObject(r["original"])
		if orig == nil {
			orig = boardObject(r["hd"])
		}
		normal := boardObject(r["normal"])
		if normal == nil {
			normal = boardObject(r["fixed_width"])
		}
		prev := boardObject(r["preview"])
		if prev == nil {
			prev = boardObject(r["small"])
		}
		if prev == nil {
			prev = boardObject(r["fixed_width_small"])
		}

		item := gifItem{
			ID:        field(r, "id", "gif_id", "gifId"),
			ContentID: r["id"],
			Title:     field(r, "title", "name", "description"),
			Original:  gifURL(field(orig, "url")),
			Small:     gifURL(field(normal, "url")),
			Thumb:     gifURL(field(normal, "url")),
			Preview:   gifURL(field(prev, "url")),
		}
		if item.Original == "" {
			item.Original = gifURL(field(r, "gifUrl", "hdUrl", "href", "url", "gif_url"))
		}
		if item.Original == "" {
			item.Original = item.Thumb
		}
		if item.Original == "" {
			item.Original = item.Preview
		}
		if item.Original == "" {
			continue
		}
		if item.Thumb == "" {
			item.Thumb = gifURL(field(r, "thumb", "thumbUrl", "smallUrl"))
		}
		if item.Thumb == "" {
			item.Thumb = item.Preview
		}
		if item.Thumb == "" {
			item.Thumb = item.Original
		}
		if item.Small == "" {
			item.Small = gifURL(field(r, "smallUrl", "normalUrl"))
		}
		if item.Small == "" {
			item.Small = item.Thumb
		}
		if item.Preview == "" {
			if derived := gifURL(giphyStaticThumb(item.Thumb)); derived != "" {
				item.Preview = derived
			} else {
				item.Preview = item.Thumb
			}
		}

		w := int(boardNumber(orig, "width", 0))
		h := int(boardNumber(orig, "height", 0))
		if w <= 0 || h <= 0 {
			w = int(boardNumber(normal, "width", int64(w)))
			h = int(boardNumber(normal, "height", int64(h)))
		}
		if w <= 0 || h <= 0 {
			w = int(boardNumber(prev, "width", int64(w)))
			h = int(boardNumber(prev, "height", int64(h)))
		}
		if w <= 0 || h <= 0 {
			w = int(boardNumber(r, "width", int64(w)))
			h = int(boardNumber(r, "height", int64(h)))
		}
		item.Width, item.Height = w, h

		if item.Title == "" {
			item.Title = "Ảnh GIF"
		}
		list = append(list, item)
	}
	return list, len(rows)
}

func parseGIFCategories(raw json.RawMessage, isDict bool) []gifCategory {
	rows := objects(raw, "data_list", "categories", "cates", "dicts", "items", "list")
	var out []gifCategory
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		id := field(row, "id", "cate_id", "cateId", "dic_id", "dictId")
		if id == "" || seen[id] {
			continue
		}
		name := field(row, "name", "title", "cateName", "keyword", "name_vi")
		if name == "" {
			name = "GIF · " + id
		}
		icon := gifURL(field(row, "icon", "iconUrl", "thumb", "url"))
		seen[id] = true
		out = append(out, gifCategory{ID: id, Name: name, Icon: icon, IsDict: isDict})
	}
	return out
}

// Per-account recent GIF & session catalog store (persisted to SQLite when not
// in private mode, isolated strictly per account & cleared on private/logout).
const recentGIFsPrefKey = "recent-gifs/v1"

type gifSessionSnapshot struct {
	trending     []gifItem
	trendingRaw  int
	trendingMore bool
	categories   []gifCategory
	updatedAt    time.Time
}

var (
	gifRecentsMu      sync.Mutex
	gifRecents        = map[string][]gifItem{}
	gifRecentsLoaded  = map[string]bool{}
	gifSessionMu      sync.Mutex
	gifSessionCatalog = map[string]gifSessionSnapshot{}
)

func gifAccountKey() string {
	if emojiPrivateMode() {
		return "private"
	}
	if online == nil || online.c == nil || online.archive == nil {
		return "private"
	}
	if id := online.c.SelfID().String(); id != "" {
		return id
	}
	return "private"
}

func gifCanPersistAccount(accountID string) bool {
	if accountID == "" || accountID == "private" || emojiPrivateMode() {
		return false
	}
	if online == nil || online.archive == nil || online.c == nil {
		return false
	}
	return online.c.SelfID().String() == accountID
}

func hydrateRecentGIFsLocked(accountID string) {
	if gifRecentsLoaded[accountID] || !gifCanPersistAccount(accountID) {
		return
	}
	gifRecentsLoaded[accountID] = true
	var saved []gifItem
	if err := online.archive.readSettingQueued(recentGIFsPrefKey, &saved); err == nil && len(saved) > 0 {
		valid := make([]gifItem, 0, min(gifRecentLimit, len(saved)))
		for _, it := range saved {
			if it.valid() {
				valid = append(valid, it)
				if len(valid) >= gifRecentLimit {
					break
				}
			}
		}
		if len(valid) > 0 && len(gifRecents[accountID]) == 0 {
			gifRecents[accountID] = valid
		}
	}
}

func recordRecentGIF(accountID string, item gifItem) {
	if accountID == "" {
		accountID = "private"
	}
	if !item.valid() {
		return
	}
	key := item.canonicalKey()
	gifRecentsMu.Lock()
	hydrateRecentGIFsLocked(accountID)
	cur := gifRecents[accountID]
	next := make([]gifItem, 0, min(gifRecentLimit, len(cur)+1))
	next = append(next, item)
	for _, existing := range cur {
		if existing.canonicalKey() == key {
			continue
		}
		next = append(next, existing)
		if len(next) >= gifRecentLimit {
			break
		}
	}
	gifRecents[accountID] = next
	persist := gifCanPersistAccount(accountID)
	snapshot := append([]gifItem(nil), next...)
	gifRecentsMu.Unlock()
	if persist && online != nil && online.archive != nil {
		_ = online.archive.QueueSetting(recentGIFsPrefKey, snapshot)
	}
}

func recentGIFsForAccount(accountID string) []gifItem {
	if accountID == "" {
		accountID = "private"
	}
	gifRecentsMu.Lock()
	defer gifRecentsMu.Unlock()
	hydrateRecentGIFsLocked(accountID)
	src := gifRecents[accountID]
	if len(src) == 0 {
		return nil
	}
	out := make([]gifItem, len(src))
	copy(out, src)
	return out
}

func clearRecentGIFs(accountID string) {
	gifRecentsMu.Lock()
	if accountID == "" {
		clear(gifRecents)
		clear(gifRecentsLoaded)
	} else {
		delete(gifRecents, accountID)
		delete(gifRecentsLoaded, accountID)
	}
	gifRecentsMu.Unlock()

	gifSessionMu.Lock()
	if accountID == "" {
		clear(gifSessionCatalog)
	} else {
		delete(gifSessionCatalog, accountID)
	}
	gifSessionMu.Unlock()
}

func loadGIFSessionCache(accountID string, now time.Time) (gifSessionSnapshot, bool) {
	if accountID == "" || accountID == "private" {
		return gifSessionSnapshot{}, false
	}
	gifSessionMu.Lock()
	defer gifSessionMu.Unlock()
	snap, ok := gifSessionCatalog[accountID]
	if !ok || now.Sub(snap.updatedAt) >= gifSearchCacheTTL {
		return gifSessionSnapshot{}, false
	}
	return gifSessionSnapshot{
		trending:     append([]gifItem(nil), snap.trending...),
		trendingRaw:  snap.trendingRaw,
		trendingMore: snap.trendingMore,
		categories:   append([]gifCategory(nil), snap.categories...),
		updatedAt:    snap.updatedAt,
	}, true
}

func saveGIFSessionCache(accountID string, trending []gifItem, trendingRaw int, trendingMore bool, categories []gifCategory, now time.Time) {
	if accountID == "" || accountID == "private" {
		return
	}
	gifSessionMu.Lock()
	defer gifSessionMu.Unlock()
	snap := gifSessionCatalog[accountID]
	if len(trending) > 0 {
		snap.trending = append([]gifItem(nil), trending...)
		snap.trendingRaw = trendingRaw
		snap.trendingMore = trendingMore
		snap.updatedAt = now
	}
	if len(categories) > 0 {
		snap.categories = append([]gifCategory(nil), categories...)
		if snap.updatedAt.IsZero() {
			snap.updatedAt = now
		}
	}
	gifSessionCatalog[accountID] = snap
}

type gifMode uint8

const (
	gifModeTrending gifMode = iota
	gifModeCategory
	gifModeSearch
)

type gifSearchCacheEntry struct {
	items     []gifItem
	rawCount  int
	updatedAt time.Time
	usedSeq   uint64
}

type gifFetchResult struct {
	gen      uint64
	query    gifQuery
	append   bool
	items    []gifItem
	rawCount int
	err      error
}

type gifCatResult struct {
	gen  uint64
	cats []gifCategory
	err  error
}

// gifPickerController manages trending, categories, search, and pagination
// with strict request generation tracking and cancellation so that late or
// out-of-order responses NEVER overwrite newer queries.
type gifPickerController struct {
	svc       gifService
	parentCtx context.Context
	wg        *sync.WaitGroup
	nowFn     func() time.Time
	accountID string

	mode   gifMode
	query  gifQuery
	gen    uint64
	cancel context.CancelFunc

	loading          bool
	loadingMore      bool
	errMsg           string
	items            []gifItem
	trendingCache    []gifItem
	trendingRawCount int
	trendingMore     bool
	offset           int
	hasMore          bool

	categories []gifCategory
	catGen     uint64
	catCancel  context.CancelFunc
	catLoading bool
	catErr     string

	pendingSearch  bool
	pendingKeyword string
	searchDue      time.Time
	debounceDelay  time.Duration

	// Only the newest result in each stream can still be displayed. Holding
	// one per stream avoids dropping the current reply behind cancelled ones
	// when the UI is too busy to poll between requests.
	resultMu  sync.Mutex
	result    *gifFetchResult
	catResult *gifCatResult
	closed    bool

	searchCache    map[string]gifSearchCacheEntry
	searchCacheSeq uint64

	staleDropped   uint64
	cancelledCount uint64
}

func newGIFPickerController(svc gifService, parentCtx context.Context, wg *sync.WaitGroup, accountID string) *gifPickerController {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if accountID == "" {
		accountID = "private"
	}
	return &gifPickerController{
		svc:           svc,
		parentCtx:     parentCtx,
		wg:            wg,
		accountID:     accountID,
		debounceDelay: gifSearchDebounce,
		searchCache:   make(map[string]gifSearchCacheEntry),
	}
}

func (p *gifPickerController) clock() time.Time {
	if p != nil && p.nowFn != nil {
		return p.nowFn()
	}
	return time.Now()
}

func (p *gifPickerController) cancelActive() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
		p.cancelledCount++
	}
}

func gifQueryLimit(q gifQuery) int {
	switch {
	case q.word != "":
		return gifSearchLimit
	case q.category != "" || q.dictID != "" || q.offset > 0:
		return gifPageSize
	default:
		return gifTrendingLimit
	}
}

func gifSearchCacheKey(word string, offset int) string {
	return strings.ToLower(strings.TrimSpace(word)) + "#" + strconv.Itoa(offset)
}

func (p *gifPickerController) lookupSearchCache(word string, offset int, now time.Time) (gifSearchCacheEntry, bool) {
	if p == nil || p.searchCache == nil || word == "" {
		return gifSearchCacheEntry{}, false
	}
	k := gifSearchCacheKey(word, offset)
	e, ok := p.searchCache[k]
	if !ok {
		return gifSearchCacheEntry{}, false
	}
	if now.Sub(e.updatedAt) >= gifSearchCacheTTL {
		delete(p.searchCache, k)
		return gifSearchCacheEntry{}, false
	}
	p.searchCacheSeq++
	e.usedSeq = p.searchCacheSeq
	p.searchCache[k] = e
	return e, true
}

func (p *gifPickerController) putSearchCache(word string, offset int, items []gifItem, rawCount int, now time.Time) {
	if p == nil || word == "" {
		return
	}
	if p.searchCache == nil {
		p.searchCache = make(map[string]gifSearchCacheEntry)
	}
	k := gifSearchCacheKey(word, offset)
	if _, exists := p.searchCache[k]; !exists && len(p.searchCache) >= gifSearchCacheMax {
		var oldestKey string
		var oldestSeq uint64
		for ck, ce := range p.searchCache {
			if oldestKey == "" || ce.usedSeq < oldestSeq {
				oldestKey, oldestSeq = ck, ce.usedSeq
			}
		}
		if oldestKey != "" {
			delete(p.searchCache, oldestKey)
		}
	}
	p.searchCacheSeq++
	p.searchCache[k] = gifSearchCacheEntry{
		items:     append([]gifItem(nil), items...),
		rawCount:  rawCount,
		updatedAt: now,
		usedSeq:   p.searchCacheSeq,
	}
}

func (p *gifPickerController) startRequest(mode gifMode, q gifQuery, appendPage bool) {
	if p == nil || p.closed {
		return
	}
	q.word = normalizeGIFSearchKeyword(q.word)
	p.pendingSearch = false
	p.pendingKeyword = ""
	p.cancelActive()
	p.gen++
	gen := p.gen
	p.mode = mode
	p.query = q
	p.errMsg = ""
	limit := gifQueryLimit(q)
	if mode == gifModeSearch && q.word != "" {
		if cached, ok := p.lookupSearchCache(q.word, q.offset, p.clock()); ok {
			p.loading = false
			p.loadingMore = false
			p.applyPage(q, cached.items, cached.rawCount, appendPage)
			return
		}
	}
	if appendPage {
		p.loadingMore = true
	} else {
		p.loading = true
		p.loadingMore = false
		p.offset = q.offset
		p.hasMore = false
		p.items = nil
	}
	if p.svc == nil {
		p.loading = false
		p.loadingMore = false
		p.errMsg = "Tìm và gửi GIF cần kết nối tài khoản"
		return
	}
	ctx, stop := context.WithTimeout(p.parentCtx, gifRequestTimeout)
	p.cancel = stop
	svc := p.svc
	run := func() {
		defer stop()
		var raw json.RawMessage
		var err error
		switch {
		case q.word != "":
			raw, err = svc.GiphySearch(ctx, q.word, q.offset, limit)
		case q.dictID != "":
			raw, err = svc.GiphyGIFsByDict(ctx, q.dictID, q.offset, limit)
		case q.category != "":
			raw, err = svc.GiphyGIFs(ctx, q.category, q.offset, limit)
		default:
			raw, err = svc.GiphyTrending(ctx, q.offset, limit)
		}
		var list []gifItem
		var rawCount int
		if err == nil {
			list, rawCount = parseGIFs(raw)
		}
		res := gifFetchResult{
			gen:      gen,
			query:    q,
			append:   appendPage,
			items:    list,
			rawCount: rawCount,
			err:      err,
		}
		p.resultMu.Lock()
		if p.result == nil || res.gen > p.result.gen {
			p.result = &res
		}
		p.resultMu.Unlock()
		wakeUI()
	}
	if p.wg != nil {
		p.wg.Go(run)
	} else {
		go run()
	}
}

func (p *gifPickerController) loadTrending() {
	if p == nil || p.closed {
		return
	}
	p.startRequest(gifModeTrending, gifQuery{}, false)
}

func (p *gifPickerController) loadQuery(q gifQuery) {
	if p == nil || p.closed {
		return
	}
	q.word = strings.TrimSpace(q.word)
	switch {
	case q.word != "" && units(q.word) > 1:
		p.startRequest(gifModeSearch, q, false)
	case q.category != "" || q.dictID != "":
		p.startRequest(gifModeCategory, q, false)
	default:
		p.loadTrending()
	}
}

func (p *gifPickerController) loadCategories() {
	if p == nil || p.closed || p.svc == nil {
		return
	}
	if p.catCancel != nil {
		p.catCancel()
		p.catCancel = nil
	}
	p.catGen++
	gen := p.catGen
	p.catLoading = true
	p.catErr = ""
	ctx, stop := context.WithTimeout(p.parentCtx, gifRequestTimeout)
	p.catCancel = stop
	svc := p.svc
	run := func() {
		defer stop()
		raw, err := svc.GiphyCategories(ctx)
		var cats []gifCategory
		if err == nil {
			cats = parseGIFCategories(raw, false)
		}
		p.resultMu.Lock()
		if p.catResult == nil || gen > p.catResult.gen {
			p.catResult = &gifCatResult{gen: gen, cats: cats, err: err}
		}
		p.resultMu.Unlock()
		wakeUI()
	}
	if p.wg != nil {
		p.wg.Go(run)
	} else {
		go run()
	}
}

func (p *gifPickerController) selectCategory(cat gifCategory) {
	if p == nil || p.closed {
		return
	}
	q := gifQuery{label: cat.Name}
	if cat.IsDict {
		q.dictID = cat.ID
	} else {
		q.category = cat.ID
	}
	p.startRequest(gifModeCategory, q, false)
}

// searchNow immediately cancels any older in-flight search and starts a new
// generation for keyword (or restores trending when empty).
func (p *gifPickerController) searchNow(keyword string) {
	if p == nil || p.closed {
		return
	}
	kw := normalizeGIFSearchKeyword(keyword)
	if kw == "" || units(keyword) <= 1 {
		p.clearSearch()
		return
	}
	p.startRequest(gifModeSearch, gifQuery{word: kw}, false)
}

// setSearchInput handles live typing with Zalo PC's 200ms debounce while
// immediately cancelling any superseded in-flight search so stale responses
// cannot land during typing.
func (p *gifPickerController) setSearchInput(keyword string, now time.Time) {
	if p == nil || p.closed {
		return
	}
	kw := normalizeGIFSearchKeyword(keyword)
	// The PC picker checks JavaScript string length before starting a search.
	if kw == "" || units(keyword) <= 1 {
		if p.mode == gifModeTrending && !p.pendingSearch && (p.loading || len(p.items) > 0) {
			return
		}
		p.clearSearch()
		return
	}
	p.cancelActive()
	p.gen++
	p.mode = gifModeSearch
	p.query = gifQuery{word: kw}
	p.errMsg = ""
	p.items = nil
	p.hasMore = false
	p.offset = 0
	p.loading = true
	p.loadingMore = false
	p.pendingSearch = true
	p.pendingKeyword = kw
	p.searchDue = now.Add(p.debounceDelay)
}

func (p *gifPickerController) clearSearch() {
	if p == nil || p.closed {
		return
	}
	p.pendingSearch = false
	p.pendingKeyword = ""
	p.cancelActive()
	p.gen++
	p.mode = gifModeTrending
	p.query = gifQuery{}
	p.errMsg = ""
	p.loading = false
	p.loadingMore = false
	if len(p.trendingCache) > 0 {
		p.items = append([]gifItem(nil), p.trendingCache...)
		p.offset = p.trendingRawCount
		p.hasMore = p.trendingMore
		return
	}
	p.loadTrending()
}

func (p *gifPickerController) loadMore() bool {
	if p == nil || p.closed || p.loading || p.loadingMore || !p.hasMore || p.svc == nil {
		return false
	}
	nextQ := p.query
	nextQ.offset = p.offset
	p.startRequest(p.mode, nextQ, true)
	return true
}

func (p *gifPickerController) retry() {
	if p == nil || p.closed {
		return
	}
	q := p.query
	q.offset = 0
	p.loadQuery(q)
}

func (p *gifPickerController) applyPage(q gifQuery, items []gifItem, rawCount int, appendPage bool) {
	if !appendPage {
		p.items = nil
	}
	seen := make(map[string]bool, len(p.items)+len(items))
	for _, item := range p.items {
		seen[item.canonicalKey()] = true
	}
	for _, item := range items {
		k := item.canonicalKey()
		if !seen[k] {
			seen[k] = true
			p.items = append(p.items, item)
		}
	}
	// Offsets count server rows, including duplicates and invalid tiles.
	p.offset = q.offset + rawCount
	p.hasMore = rawCount >= gifQueryLimit(q)
}

func (p *gifPickerController) poll(now time.Time) bool {
	if p == nil || p.closed {
		return false
	}
	changed := false
	if p.pendingSearch && !now.Before(p.searchDue) {
		kw := p.pendingKeyword
		p.pendingSearch = false
		p.pendingKeyword = ""
		p.searchNow(kw)
		changed = true
	}
	p.resultMu.Lock()
	res, cres := p.result, p.catResult
	p.result, p.catResult = nil, nil
	p.resultMu.Unlock()
	if res != nil {
		if res.gen != p.gen {
			p.staleDropped++
		} else {
			p.cancel = nil
			p.loading = false
			p.loadingMore = false
			if res.err != nil {
				if res.append {
					p.errMsg = "Không tải thêm được GIF. Thử lại sau."
				} else {
					p.errMsg = "Không tải được GIF. Vui lòng thử lại."
				}
			} else {
				p.errMsg = ""
				p.applyPage(res.query, res.items, res.rawCount, res.append)
				if p.mode == gifModeSearch && res.query.word != "" {
					p.putSearchCache(res.query.word, res.query.offset, res.items, res.rawCount, now)
				}
				if p.mode == gifModeTrending {
					p.trendingCache = append([]gifItem(nil), p.items...)
					p.trendingRawCount, p.trendingMore = p.offset, p.hasMore
					saveGIFSessionCache(p.accountID, p.trendingCache, p.trendingRawCount, p.trendingMore, p.categories, now)
				}
			}
			changed = true
		}
	}
	if cres != nil && cres.gen == p.catGen {
		p.catCancel = nil
		p.catLoading = false
		if cres.err != nil {
			p.catErr = "Không tải được danh mục GIF"
		} else if len(cres.cats) > 0 {
			p.categories = cres.cats
			p.catErr = ""
			saveGIFSessionCache(p.accountID, p.trendingCache, p.trendingRawCount, p.trendingMore, p.categories, now)
		}
		changed = true
	}
	return changed
}

func (p *gifPickerController) close() {
	if p == nil {
		return
	}
	p.closed = true
	p.pendingSearch = false
	p.pendingKeyword = ""
	p.gen++
	p.catGen++
	p.cancelActive()
	if p.catCancel != nil {
		p.catCancel()
		p.catCancel = nil
	}
}

// gifLayoutRow represents a visual row inside the Zalo PC #gifSelector viewport.
type gifLayoutRow struct {
	isLabel bool
	isMore  bool
	label   string
	items   []gifItem
	indices []int
	height  int
	top     int
}

type gifTileHit struct {
	rect  gifViewportRect
	item  gifItem
	index int
}

// gifPanel implements the desktop .media-dock GIF popover
// (STICKER | EMOJI | GIF tabs, "Tìm kiếm GIF" search bar,
// "Gần đây" / "Xu hướng" sections, viewport-animated .gif__thumb grid,
// and inline preview + send preserving dimensions & URLs).
//
// It satisfies deskSheet's sheetPanel interface:
//
//	draw(*deskSheet)
//	click(*deskSheet, int, int, bool)
//	scroll(*deskSheet, int)
//	key(*deskSheet, int, bool) bool
//	onInput(*deskSheet)
//	poll(*deskSheet) bool
//	close()
type gifPanel struct {
	chatIndex      int
	threadID       model.ID
	embedded       bool
	docked         bool
	rowSeed        uint64
	viewportHeight int
	oneClickSend   bool
	ctrl           *gifPickerController
	cache          *gifCache
	ownsCache      bool

	scrollY      int
	maxScrollY   int
	focusIdx     int
	previewItem  *gifItem
	previewErr   string
	previewPause bool

	tileHits   []gifTileHit
	retryRect  gifViewportRect
	sendRect   gifViewportRect
	pauseRect  gifViewportRect
	backRect   gifViewportRect
	lastInput  string
	pickerURLs map[string]struct{}
	onSend     func(chatIndex int, item gifItem) bool

	hoverTileIdx int
	hoverRetry   bool
	hoverBack    bool
	hoverPause   bool
	hoverSend    bool
}

func newGIFPanel(chatIndex int, q gifQuery) *gifPanel {
	var svc gifService
	var ctx context.Context
	var wg *sync.WaitGroup
	if online != nil && online.c != nil {
		svc = online.c.Sticker
		ctx = online.ctx
		wg = online.wg
	}
	p := newGIFPanelWithDeps(chatIndex, q, svc, ctx, wg, gifAnims, false, gifAccountKey())
	p.threadID = threadIDForIndex(chatIndex)
	return p
}

func newEmbeddedGIFPanel(chatIndex int, threadID model.ID, q gifQuery) *gifPanel {
	p := newGIFPanel(chatIndex, q)
	p.threadID = threadID
	p.embedded = true
	p.oneClickSend = true
	return p
}

func newGIFPanelWithDeps(chatIndex int, q gifQuery, svc gifService, ctx context.Context, wg *sync.WaitGroup, cache *gifCache, ownsCache bool, accountID string) *gifPanel {
	if cache == nil {
		cache = newGIFCache(gifCacheConfig{})
		ownsCache = true
	}
	if !cache.started && ctx != nil && svc != nil {
		cache.start(ctx, wg)
	}
	ctrl := newGIFPickerController(svc, ctx, wg, accountID)
	p := &gifPanel{
		chatIndex:    chatIndex,
		threadID:     threadIDForIndex(chatIndex),
		ctrl:         ctrl,
		cache:        cache,
		ownsCache:    ownsCache,
		focusIdx:     -1,
		hoverTileIdx: -1,
		rowSeed:      rand.Uint64(),
		lastInput:    q.word,
		pickerURLs:   make(map[string]struct{}),
	}
	// Hydrate from account-scoped session cache to eliminate reopen waterfalls.
	hasCachedTrend := false
	if snap, ok := loadGIFSessionCache(accountID, ctrl.clock()); ok {
		if len(snap.categories) > 0 {
			ctrl.categories = snap.categories
		}
		if len(snap.trending) > 0 {
			ctrl.trendingCache = snap.trending
			ctrl.trendingRawCount = snap.trendingRaw
			ctrl.trendingMore = snap.trendingMore
			hasCachedTrend = true
		}
	}
	// PC refreshes the category catalog on a revision event. Opening the
	// picker displays recent and trending GIFs without a catalog request.
	if q.word == "" && q.category == "" && q.dictID == "" && hasCachedTrend {
		ctrl.mode = gifModeTrending
		ctrl.items = append([]gifItem(nil), ctrl.trendingCache...)
		ctrl.offset = ctrl.trendingRawCount
		ctrl.hasMore = ctrl.trendingMore
	} else {
		ctrl.loadQuery(q)
	}
	return p
}

func (g *gifPanel) isPopover() bool { return true }

func (g *gifPanel) popoverRect() (int, int, int, int) { return gifPanelBounds() }

func (g *gifPanel) animating() bool {
	if g == nil {
		return false
	}
	if g.ctrl != nil && g.ctrl.pendingSearch {
		return true
	}
	if g.cache != nil && g.cache.hasActiveVisible() {
		return true
	}
	return false
}

func (g *gifPanel) releasePickerCacheEntries() {
	if g == nil || g.cache == nil {
		return
	}
	if g.ownsCache {
		g.cache.releaseOffscreen()
		return
	}
	for u := range g.pickerURLs {
		if e := g.cache.entries[u]; e != nil && !e.visible {
			g.cache.releaseEntry(e)
		}
		delete(g.pickerURLs, u)
	}
}

func (g *gifPanel) freezeOffTab() {
	if g == nil || g.cache == nil {
		return
	}
	g.cache.syncVisibility(-1, g.cache.clock())
	g.releasePickerCacheEntries()
}

func (g *gifPanel) resetGrid() {
	g.previewItem = nil
	g.previewErr = ""
	g.hoverTileIdx = -1
	g.tileHits = g.tileHits[:0]
	g.retryRect = gifViewportRect{}
	g.scrollY = 0
	g.focusIdx = -1
}

func (g *gifPanel) onEnterTab(d *deskSheet, q gifQuery) {
	if g == nil || g.ctrl == nil {
		return
	}
	g.resetGrid()
	g.lastInput = q.word
	if q.word != "" || q.category != "" || q.dictID != "" {
		g.ctrl.loadQuery(q)
		return
	}
	if g.ctrl.mode != gifModeTrending {
		g.ctrl.clearSearch()
		return
	}
	if len(g.ctrl.items) == 0 && !g.ctrl.loading && g.ctrl.svc != nil {
		g.ctrl.loadTrending()
	}
}

func gifPanelBounds() (x, y, w, h int) {
	compH := composerHeight()
	w = min(gifPanelWidth, max(260, W-16))
	h = min(gifPanelHeight, max(280, H-compH-24))
	x = max(8, split()-w-12)
	y = max(titleH+8, H-compH-h-6)
	return x, y, w, h
}

func (g *gifPanel) allDisplayedItems() ([]gifItem, []gifItem) {
	if g == nil || g.ctrl == nil {
		return nil, nil
	}
	var recents []gifItem
	if g.ctrl.mode == gifModeTrending && g.ctrl.query.word == "" && g.ctrl.query.category == "" && g.ctrl.query.dictID == "" {
		recents = recentGIFsForAccount(g.ctrl.accountID)
	}
	return recents, g.ctrl.items
}

func (g *gifPanel) buildRows() ([]gifLayoutRow, []gifItem) {
	recents, mainItems := g.allDisplayedItems()
	flat := mainItems
	if len(recents) > 0 {
		// Recent items are already a copy. Without them the controller
		// slice itself is the flat list, including on animation frames.
		flat = append(recents, mainItems...)
	}
	indices := make([]int, len(flat))
	for i := range indices {
		indices[i] = i
	}
	rows := make([]gifLayoutRow, 0, (len(flat)+1)/2+3)
	y := 0

	addGrid := func(label string, items []gifItem, start int) {
		if label != "" {
			rows = append(rows, gifLayoutRow{isLabel: true, label: label, height: gifPanelLabelH, top: y})
			y += gifPanelLabelH
		}
		// PC chooses 2–4 tiles per row, or 2–5 when docked. Replaying the
		// same sequence keeps tiles under the pointer as frames animate.
		rng := rand.NewPCG(g.rowSeed, uint64(len(label)))
		extra := 2
		if g.docked {
			extra = 3
		}
		for i := 0; i < len(items); {
			columns := 2 + (int(rng.Uint64()%uint64(2*extra))+1)/2
			endIdx := min(len(items), i+columns)
			rows = append(rows, gifLayoutRow{
				items: items[i:endIdx], indices: indices[start+i : start+endIdx],
				height: gifPanelRowPitch, top: y,
			})
			y += gifPanelRowPitch
			i = endIdx
		}
	}

	if len(recents) > 0 {
		addGrid("Gần đây", recents, 0)
	}
	// PC search and category results start directly with the grid.
	mainLabel := ""
	if g.ctrl.mode == gifModeTrending {
		mainLabel = "Xu hướng"
	}
	if len(mainItems) > 0 {
		addGrid(mainLabel, mainItems, len(recents))
	}
	if g.ctrl.loadingMore {
		rows = append(rows, gifLayoutRow{isMore: true, height: gifPanelFooterAction, top: y})
		y += gifPanelFooterAction
	}
	return rows, flat
}

func (g *gifPanel) contentViewport(x, y, w, h int) gifViewportRect {
	topOff := gifPanelContentTop
	if g != nil && g.embedded {
		topOff = popoverSearchY + popoverSearchH + 6
	}
	topY := y + topOff
	return gifViewportRect{x: x + 4, y: topY, w: w - 8, h: max(40, y+h-topY-6)}
}

func (g *gifPanel) drawInDock(d *deskSheet, p *emojiPanel) {
	if g == nil || g.ctrl == nil || p == nil {
		return
	}
	x, y, w, h := p.popoverRect()
	g.docked = p.docked
	now := g.ctrl.clock()
	drawMediaDockChrome(p, x, y, w, h, popoverTabGIF)
	if g.previewItem != nil {
		g.drawPreview(d, x, y, w, h, now)
		return
	}
	drawMediaDockSearch(p, d, x, y, w, "Tìm kiếm GIF", g.ctrl.loading)
	g.drawGrid(x, y, w, h, now)
}

func (g *gifPanel) draw(d *deskSheet) {
	if g == nil || g.ctrl == nil {
		return
	}
	x, y, w, h := gifPanelBounds()
	c := theme
	now := g.ctrl.clock()

	// Standalone fallback chrome (matches legacy gif_test.go bounds & header height).
	drawOverlayShadow(x, y, w, h, 8)
	box(x-1, y-1, w+2, h+2, 9, c.border)
	box(x, y, w, h, 8, c.bg)

	tabAreaW := w - 34
	tabW := tabAreaW / 3
	for j, label := range []string{"STICKER", "EMOJI", "GIF"} {
		col := c.tabText
		if j == 2 {
			col = c.accent
		}
		cx := x + 6 + j*tabW + tabW/2
		center(cx, y+gifPanelHeaderH/2, 13, label, col, 1)
	}
	fill(x+6+2*tabW+14, y+gifPanelHeaderH-2, max(24, tabW-28), 2, c.borderFocus)
	ico("icon-expand", x+w-19, y+gifPanelHeaderH/2, 16, c.sub)
	fill(x, y+gifPanelHeaderH-1, w, 1, c.line)

	if g.previewItem != nil {
		g.drawPreview(d, x, y, w, h, now)
		return
	}

	// Standalone search bar with proper caret at e.head.
	sx, sy, sw, sh := x+12, y+gifPanelSearchTop, w-24, gifPanelSearchH
	inputText := ""
	preedit := ""
	if d != nil {
		inputText = d.input
		preedit = d.entry.preedit
	}
	if inputText != "" || preedit != "" {
		box(sx, sy, sw, sh, 16, c.inputFocusBorder)
		box(sx+1, sy+1, sw-2, sh-2, 15, c.fieldFocus)
	} else {
		box(sx, sy, sw, sh, 16, c.field)
	}
	ico("outline-search", sx+17, sy+sh/2, 15, c.sub)
	if inputText == "" && preedit == "" {
		fill(sx+32, sy+7, 1, sh-14, c.fg)
		str(sx+36, sy+sh/2, 13, trim("Tìm kiếm GIF", sw-62, 13, 0), c.soft, 0)
	} else if d != nil {
		e := d.entryEditor()
		headW := width(d.entryPart(0, e.head), 13, 0)
		if preedit != "" {
			shown := trim(inputText, max(0, sw-62-width(preedit, 13, 0)), 13, 0)
			str(sx+36, sy+sh/2, 13, shown, c.fg, 0)
			px := sx + 36 + width(shown, 13, 0)
			pre := trim(preedit, max(12, sw-62-width(shown, 13, 0)), 13, 0)
			pw := width(pre, 13, 0)
			str(px, sy+sh/2, 13, pre, c.fg, 0)
			fill(px, sy+sh/2+8, max(1, pw), 1, c.accent)
			caretX := min(sx+sw-26, px+pw+1)
			fill(caretX, sy+7, 1, sh-14, c.fg)
		} else {
			shown := trim(inputText, sw-62, 13, 0)
			str(sx+36, sy+sh/2, 13, shown, c.fg, 0)
			caretX := min(sx+sw-26, sx+36+min(width(shown, 13, 0), headW)+1)
			fill(caretX, sy+7, 1, sh-14, c.fg)
		}
	}
	if g.ctrl.loading {
		ico("icon-outline-sync", sx+sw-16, sy+sh/2, 15, c.accent)
	} else if inputText != "" {
		ico("close_18", sx+sw-16, sy+sh/2, 13, c.sub)
	}

	g.drawGrid(x, y, w, h, now)
}

func (g *gifPanel) drawGrid(x, y, w, h int, now time.Time) {
	c := theme
	// Scrollable GIF Grid Viewport (.gif-content).
	vp := g.contentViewport(x, y, w, h)
	g.viewportHeight = vp.h
	rows, flat := g.buildRows()
	totalH := 0
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		totalH = last.top + last.height
	}
	g.maxScrollY = max(0, totalH-vp.h)
	g.scrollY = min(max(0, g.scrollY), g.maxScrollY)
	g.tileHits = g.tileHits[:0]
	g.retryRect = gifViewportRect{}

	clipPush(vp.x, vp.y, vp.w, vp.h)
	if len(flat) == 0 {
		midX, midY := vp.x+vp.w/2, vp.y+vp.h/2
		switch {
		case g.ctrl.loading:
			ico("icon-outline-sync", midX, midY-16, 22, c.accent)
			center(midX, midY+12, 13, "Đang tải GIF…", c.sub, 0)
		case g.ctrl.errMsg != "":
			center(midX, midY-16, 13, trim(g.ctrl.errMsg, vp.w-20, 13, 0), c.err, 0)
			if g.ctrl.svc != nil {
				rw, rh := 92, 30
				g.retryRect = gifViewportRect{midX - rw/2, midY + 4, rw, rh}
				btnBG := c.btnPrimary
				if g.hoverRetry {
					btnBG = c.btnPrimaryHover
				}
				box(g.retryRect.x, g.retryRect.y, g.retryRect.w, g.retryRect.h, 5, btnBG)
				center(midX, midY+19, 13, "Thử lại", c.btnPrimaryFG, 1)
			}
		default:
			ico("emptylist", midX, midY-18, 28, c.sub)
			center(midX, midY+14, 13, "Không tìm thấy kết quả", c.sub, 0)
		}
	} else {
		for _, row := range rows {
			ry := vp.y + row.top - g.scrollY
			rowRect := gifViewportRect{vp.x, ry, vp.w, row.height}
			if !rowRect.intersects(vp) {
				// syncVisibility freezes unseen URLs after the whole grid. The
				// same URL may still be playing under Recent.
				continue
			}
			if row.isLabel {
				str(vp.x+6, ry+row.height/2, 13, trim(row.label, vp.w-16, 13, 1), c.fg, 1)
				continue
			}
			if row.isMore {
				ico("icon-outline-sync", vp.x+vp.w/2, ry+row.height/2, 26, c.sub)
				continue
			}
			colW := (vp.w - 14 - (len(row.items)-1)*gifPanelTileGap) / len(row.items)
			for col, item := range row.items {
				tx := vp.x + 4 + col*(colW+gifPanelTileGap)
				tileRect := gifViewportRect{tx, ry + 2, colW, gifPanelTileH}
				idx := row.indices[col]
				animLink := item.animURL()
				if animLink == "" || !tileRect.intersects(vp) {
					continue
				}
				entry := g.cache.markVisible(animLink, frame, now)
				if g.pickerURLs != nil {
					g.pickerURLs[animLink] = struct{}{}
				}
				// A partially scrolled tile must not receive clicks on the search bar.
				hit := tileRect
				hit.y = max(tileRect.y, vp.y)
				hit.h = min(tileRect.y+tileRect.h, vp.y+vp.h) - hit.y
				g.tileHits = append(g.tileHits, gifTileHit{rect: hit, item: item, index: idx})
				box(tileRect.x, tileRect.y, tileRect.w, tileRect.h, 4, c.tile)
				if canvas, gen, ok := g.cache.canvasFor(animLink); ok {
					// Centered cover aspect crop + high-quality scaling + 4x4 AA rounded corners.
					drawRoundedDynamicNRGBA("gif-tile:"+animLink, gen, canvas, tileRect.x, tileRect.y, tileRect.w, tileRect.h, 4, 4, 4, 4, true)
				} else if t := previewTexture(item.posterURL()); t != nil {
					drawPreviewCoverRounded(t, tileRect.x, tileRect.y, tileRect.w, tileRect.h, 4, 4, 4, 4)
				}
				if idx == g.focusIdx || idx == g.hoverTileIdx {
					strokeBox(tileRect.x, tileRect.y, tileRect.w, tileRect.h, 4, c.borderFocus)
				}
				if entry != nil && entry.player != nil && entry.player.paused {
					box(tileRect.x+tileRect.w-32, tileRect.y+tileRect.h-18, 28, 14, 3, 0x081322)
					center(tileRect.x+tileRect.w-18, tileRect.y+tileRect.h-11, 10, "GIF", white, 1)
				}
			}
		}
		if g.maxScrollY > 0 {
			drawScrollbar(vp.x+vp.w-5, vp.y+2, vp.h-4, vp.h+g.maxScrollY, vp.h, g.scrollY)
		}
	}
	clipPop()
	g.cache.syncVisibility(frame, now)
}

func (g *gifPanel) drawPreview(d *deskSheet, x, y, w, h int, now time.Time) {
	c := theme
	topY := y + gifPanelHeaderH + 8
	boxTop := topY + 38
	boxH := max(120, h-(boxTop-y)-62)
	previewVP := gifViewportRect{x + 12, boxTop, w - 24, boxH}

	animLink := g.previewItem.Original
	if animLink == "" {
		animLink = g.previewItem.animURL()
	}
	entry, _ := g.cache.markVisibleInViewport(animLink, previewVP, previewVP, frame, now)
	if g.pickerURLs != nil && animLink != "" {
		g.pickerURLs[animLink] = struct{}{}
	}
	if entry != nil && entry.state == gifStateReady && entry.w > 0 && entry.h > 0 {
		g.previewItem.Width = entry.w
		g.previewItem.Height = entry.h
		g.previewErr = ""
	}
	item := *g.previewItem

	// Sub-header: Back + Title + exact dimensions.
	g.backRect = gifViewportRect{x + 8, topY, 30, 28}
	box(g.backRect.x, g.backRect.y, g.backRect.w, g.backRect.h, 6, c.tile)
	center(g.backRect.x+15, g.backRect.y+14, 18, "‹", c.fg, 1)
	str(x+46, topY+10, 14, trim(item.Title, w-120, 14, 1), c.fg, 1)
	dims := "Đang xác định kích thước…"
	if item.Width > 0 && item.Height > 0 {
		dims = fmt.Sprintf("%d × %d", item.Width, item.Height)
	}
	str(x+46, topY+26, 12, dims, c.sub, 0)

	// Animated preview canvas box.
	box(previewVP.x, previewVP.y, previewVP.w, previewVP.h, 6, c.field)
	if canvas, gen, ok := g.cache.canvasFor(animLink); ok {
		pw, ph := canvas.Rect.Dx(), canvas.Rect.Dy()
		ratio := min(float64(previewVP.w-12)/float64(max(1, pw)), float64(previewVP.h-12)/float64(max(1, ph)))
		dw, dh := max(1, int(float64(pw)*ratio)), max(1, int(float64(ph)*ratio))
		drawRoundedDynamicNRGBA("gif-preview:"+animLink, gen, canvas, previewVP.x+(previewVP.w-dw)/2, previewVP.y+(previewVP.h-dh)/2, dw, dh, 4, 4, 4, 4, false)
		g.previewPause = entry != nil && entry.player != nil && entry.player.paused
	} else if entry != nil && entry.state == gifStateError {
		g.previewErr = entry.errMsg
		center(previewVP.x+previewVP.w/2, previewVP.y+previewVP.h/2, 13, trim(g.previewErr, previewVP.w-16, 13, 0), c.err, 0)
	} else if t := previewTexture(item.posterURL()); t != nil {
		pw, ph := t.w, t.h
		ratio := min(float64(previewVP.w-12)/float64(max(1, pw)), float64(previewVP.h-12)/float64(max(1, ph)))
		dw, dh := max(1, int(float64(pw)*ratio)), max(1, int(float64(ph)*ratio))
		drawPreviewRounded(t, previewVP.x+(previewVP.w-dw)/2, previewVP.y+(previewVP.h-dh)/2, dw, dh, 4, 4, 4, 4, false)
	} else {
		center(previewVP.x+previewVP.w/2, previewVP.y+previewVP.h/2, 13, "Đang tải xem trước…", c.sub, 0)
	}
	g.cache.syncVisibility(frame, now)

	// Footer actions: Play/Pause toggle + Send GIF button.
	barY := y + h - 46
	fill(x, barY-8, w, 1, c.line)
	g.pauseRect = gifViewportRect{x + 12, barY, 124, 34}
	box(g.pauseRect.x, g.pauseRect.y, g.pauseRect.w, g.pauseRect.h, 6, c.tile)
	pauseLabel := "Tạm dừng"
	if g.previewPause {
		pauseLabel = "Tiếp tục"
	}
	center(g.pauseRect.x+g.pauseRect.w/2, g.pauseRect.y+17, 13, pauseLabel, c.fg, 1)

	g.sendRect = gifViewportRect{x + w - 136, barY, 124, 34}
	canSend := g.previewItem.valid() && g.previewErr == ""
	sendBG, sendFG := c.btnPrimary, c.btnPrimaryFG
	if !canSend {
		sendBG, sendFG = c.btnPrimaryOff, c.btnPrimaryOffFG
	}
	box(g.sendRect.x, g.sendRect.y, g.sendRect.w, g.sendRect.h, 6, sendBG)
	center(g.sendRect.x+g.sendRect.w/2, g.sendRect.y+17, 13, "Gửi GIF", sendFG, 1)
}

func pointInRect(px, py int, r gifViewportRect) bool {
	return !r.empty() && px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

func (g *gifPanel) openPreview(item gifItem) {
	cp := item
	g.previewItem = &cp
	g.previewErr = ""
	g.previewPause = false
}

func (g *gifPanel) togglePreviewPlayback() bool {
	if g == nil || g.previewItem == nil || g.cache == nil {
		return false
	}
	link := g.previewItem.Original
	if link == "" {
		link = g.previewItem.animURL()
	}
	if g.cache.togglePause(link) {
		g.previewPause = g.cache.isPaused(link)
		return true
	}
	return false
}

func (g *gifPanel) sendSelectedGIF(d *deskSheet, item gifItem) bool {
	if !item.valid() {
		return false
	}
	targetIdx := resolveMediaDockThread(g.threadID, g.chatIndex)
	if targetIdx < 0 {
		targetIdx = g.chatIndex
	}
	if g.onSend != nil {
		if g.onSend(targetIdx, item) {
			recordRecentGIF(g.ctrl.accountID, item)
			if d != nil {
				d.close(false)
			}
			return true
		}
		return false
	}
	if submitGIF(targetIdx, item) {
		recordRecentGIF(g.ctrl.accountID, item)
		if d != nil {
			d.close(false)
		}
		return true
	}
	return false
}

func (g *gifPanel) hover(d *deskSheet, mx, my int) bool {
	if g == nil {
		return false
	}
	prevTile := g.hoverTileIdx
	prevRetry := g.hoverRetry
	prevBack, prevPause, prevSend := g.hoverBack, g.hoverPause, g.hoverSend

	g.hoverTileIdx = -1
	g.hoverRetry = false
	g.hoverBack = false
	g.hoverPause = false
	g.hoverSend = false

	if mx >= 0 && my >= 0 {
		if g.previewItem != nil {
			g.hoverBack = pointInRect(mx, my, g.backRect)
			g.hoverPause = pointInRect(mx, my, g.pauseRect)
			g.hoverSend = pointInRect(mx, my, g.sendRect)
		} else {
			g.hoverRetry = pointInRect(mx, my, g.retryRect)
			for _, hit := range g.tileHits {
				if pointInRect(mx, my, hit.rect) {
					g.hoverTileIdx = hit.index
					break
				}
			}
		}
	}

	return prevTile != g.hoverTileIdx ||
		prevRetry != g.hoverRetry ||
		prevBack != g.hoverBack ||
		prevPause != g.hoverPause ||
		prevSend != g.hoverSend
}

func (g *gifPanel) clickBody(d *deskSheet, mx, my int, right bool) {
	if g.previewItem != nil {
		if right {
			return
		}
		switch {
		case pointInRect(mx, my, g.backRect):
			g.previewItem = nil
			g.previewErr = ""
		case pointInRect(mx, my, g.pauseRect):
			g.togglePreviewPlayback()
		case pointInRect(mx, my, g.sendRect):
			g.sendSelectedGIF(d, *g.previewItem)
		}
		return
	}

	if !right && pointInRect(mx, my, g.retryRect) {
		g.ctrl.retry()
		return
	}

	// Tile hits: right-click toggles pause/resume; left-click sends in 1 click inside unified dock
	// (or opens inline preview in standalone legacy mode).
	for _, hit := range g.tileHits {
		if pointInRect(mx, my, hit.rect) {
			g.focusIdx = hit.index
			if right {
				g.cache.togglePause(hit.item.animURL())
				return
			}
			if g.oneClickSend {
				g.sendSelectedGIF(d, hit.item)
				return
			}
			g.openPreview(hit.item)
			return
		}
	}
}

func (g *gifPanel) clickInDock(d *deskSheet, p *emojiPanel, mx, my int, right bool) {
	if g == nil || g.ctrl == nil {
		return
	}
	if p != nil {
		p.searchFocused = false
	}
	g.clickBody(d, mx, my, right)
}

func (g *gifPanel) click(d *deskSheet, mx, my int, right bool) {
	if g == nil || g.ctrl == nil {
		return
	}
	x, y, w, h := gifPanelBounds()
	// Click outside popover (left OR right) closes it cleanly.
	if mx < x || mx >= x+w || my < y || my >= y+h {
		if d != nil {
			d.close(false)
			focus = "draft"
		}
		return
	}
	// Standalone header tab clicks (STICKER | EMOJI | GIF | Close).
	if my < y+gifPanelHeaderH {
		if right {
			return
		}
		if mx >= x+w-34 {
			if d != nil {
				d.close(false)
				focus = "draft"
			}
			return
		}
		tabW := (w - 34) / 3
		switch (mx - (x + 6)) / max(1, tabW) {
		case 0:
			stickerPicker(resolveMediaDockThread(g.threadID, g.chatIndex), "")
		case 1:
			emojiPicker(0, 0)
		}
		return
	}

	if g.previewItem != nil {
		g.clickBody(d, mx, my, right)
		return
	}

	// Search bar clear button.
	sx, sy, sw, sh := x+12, y+gifPanelSearchTop, w-24, gifPanelSearchH
	if !right && my >= sy && my < sy+sh && mx >= sx+sw-28 && mx < sx+sw && d != nil && d.input != "" {
		d.input = ""
		d.entry = draftEditor{}
		d.entryOffset = 0
		g.lastInput = ""
		g.resetGrid()
		g.ctrl.clearSearch()
		return
	}

	g.clickBody(d, mx, my, right)
}

func (g *gifPanel) scroll(d *deskSheet, delta int) {
	if g == nil || g.previewItem != nil {
		return
	}
	step := delta * 42
	g.scrollY = min(g.maxScrollY, max(0, g.scrollY+step))
	if delta > 0 && g.scrollY >= g.maxScrollY-gifPanelRowPitch && g.ctrl.hasMore {
		g.ctrl.loadMore()
	}
}

func (g *gifPanel) onInput(d *deskSheet) {
	if g == nil || g.ctrl == nil || d == nil {
		return
	}
	if d.input == g.lastInput {
		return
	}
	g.lastInput = d.input
	g.resetGrid()
	g.ctrl.setSearchInput(d.input, g.ctrl.clock())
}

func (g *gifPanel) keyInDock(d *deskSheet, p *emojiPanel, code int, ctrl, shift bool) bool {
	if g == nil || g.ctrl == nil {
		return false
	}
	if code == 27 && d != nil && d.hint != "" && d.entry.composing() {
		d.entry.cancelComposition()
		return true
	}
	if p != nil && p.searchFocused && g.previewItem == nil {
		switch code {
		case 27:
			if d != nil {
				d.close(false)
				focus = "draft"
			}
			return true
		case 13:
			if d != nil && strings.TrimSpace(d.input) != "" {
				g.ctrl.searchNow(d.input)
				return true
			}
			_, flat := g.buildRows()
			if len(flat) > 0 && g.focusIdx >= 0 && g.focusIdx < len(flat) {
				if g.oneClickSend {
					g.sendSelectedGIF(d, flat[g.focusIdx])
				} else {
					g.openPreview(flat[g.focusIdx])
				}
			}
			return true
		case keyDownArrow:
			_, flat := g.buildRows()
			if len(flat) > 0 {
				p.searchFocused = false
				if g.focusIdx < 0 {
					g.focusIdx = 0
				}
				return true
			}
		case keyLeft, keyRight, keyHome, keyEnd:
			return false
		default:
			return false
		}
	}
	if code == keyUpArrow && p != nil && g.adjacentGridIndex(-1) < 0 {
		g.focusIdx = -1
		p.searchFocused = true
		return true
	}
	return g.key(d, code, ctrl)
}

func (g *gifPanel) key(d *deskSheet, code int, ctrl bool) bool {
	if g == nil || g.ctrl == nil {
		return false
	}
	if code == 27 && d != nil && d.hint != "" && d.entry.composing() {
		d.entry.cancelComposition()
		return true
	}
	if g.previewItem != nil {
		switch code {
		case 27: // Esc back to grid
			g.previewItem = nil
			g.previewErr = ""
			return true
		case 32: // Space toggles play/pause
			g.togglePreviewPlayback()
			return true
		case 13: // Enter sends GIF
			g.sendSelectedGIF(d, *g.previewItem)
			return true
		}
		return true
	}

	rows, flat := g.buildRows()
	switch code {
	case 27: // Esc closes popover
		if d != nil {
			d.close(false)
			focus = "draft"
		}
		return true
	case 13: // Enter submits search immediately or sends/opens focused tile
		if d != nil && strings.TrimSpace(d.input) != "" && (g.ctrl.pendingSearch || g.focusIdx < 0) {
			g.ctrl.searchNow(d.input)
			return true
		}
		if g.focusIdx >= 0 && g.focusIdx < len(flat) {
			if g.oneClickSend {
				g.sendSelectedGIF(d, flat[g.focusIdx])
			} else {
				g.openPreview(flat[g.focusIdx])
			}
			return true
		}
		return true
	case keyLeft:
		if g.focusIdx > 0 && len(flat) > 0 {
			g.focusIdx--
			g.ensureFocusedVisible(rows)
			return true
		}
	case keyRight:
		if g.focusIdx >= 0 && g.focusIdx+1 < len(flat) {
			g.focusIdx++
			g.ensureFocusedVisible(rows)
			return true
		}
	case keyUpArrow:
		if len(flat) > 0 {
			g.focusIdx = g.adjacentGridIndex(-1)
			g.ensureFocusedVisible(rows)
			return true
		}
	case keyDownArrow:
		if len(flat) > 0 {
			if g.focusIdx < 0 {
				g.focusIdx = 0
			} else if next := g.adjacentGridIndex(1); next >= 0 {
				g.focusIdx = next
			} else if g.ctrl.hasMore {
				g.ctrl.loadMore()
			}
			g.ensureFocusedVisible(rows)
			return true
		}
	}
	return false
}

func (g *gifPanel) adjacentGridIndex(step int) int {
	rows, _ := g.buildRows()
	for i, row := range rows {
		for col, idx := range row.indices {
			if idx != g.focusIdx {
				continue
			}
			for j := i + step; j >= 0 && j < len(rows); j += step {
				next := rows[j].indices
				if len(next) > 0 {
					return next[(2*col+1)*len(next)/(2*len(row.indices))]
				}
			}
			return -1
		}
	}
	return -1
}

func (g *gifPanel) ensureFocusedVisible(rows []gifLayoutRow) {
	if g == nil || g.focusIdx < 0 {
		return
	}
	height := g.viewportHeight
	if height <= 0 {
		_, y, w, h := gifPanelBounds()
		height = g.contentViewport(0, y, w, h).h
	}
	for _, row := range rows {
		for _, idx := range row.indices {
			if idx == g.focusIdx {
				if row.top < g.scrollY {
					g.scrollY = row.top
				} else if row.top+row.height > g.scrollY+height {
					g.scrollY = max(0, row.top+row.height-height)
				}
				return
			}
		}
	}
}

func (g *gifPanel) poll(d *deskSheet) bool {
	if g == nil || g.ctrl == nil {
		return false
	}
	now := g.ctrl.clock()
	changed := g.ctrl.poll(now)
	if g.cache != nil && g.cache.tick(now) {
		changed = true
	}
	return changed
}

func (g *gifPanel) close() {
	if g == nil {
		return
	}
	if g.ctrl != nil {
		g.ctrl.close()
	}
	if g.cache != nil {
		if g.ownsCache {
			g.cache.destroyAll()
		} else {
			// Freeze and release picker-only entries immediately when closed to reclaim RAM.
			g.cache.syncVisibility(-1, g.cache.clock())
			g.releasePickerCacheEntries()
		}
	}
}

func gifPicker(i int, q gifQuery) {
	q.word = strings.TrimSpace(q.word)
	openUnifiedPopoverWithGIFQuery(popoverTabGIF, i, false, q.word, q)
}

func submitGIF(i int, item gifItem) bool {
	return submitGIFWithSource(i, item, 0)
}

func submitGIFWithSource(i int, item gifItem, source int) bool {
	if online == nil || groups == nil || i < 0 || i >= len(groups.rows) {
		return false
	}
	if !item.valid() {
		return false
	}
	if item.Small == "" {
		item.Small = item.Thumb
	}
	r := groups.rows[i]
	return online.submit(operation{
		action:    "gif",
		id:        r.ID,
		direct:    r.Direct,
		gif:       item,
		gifSource: source,
		text:      "[GIF]",
	})
}

func sendGIF(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	if c == nil || op == nil {
		return "", errors.New("invalid GIF request")
	}
	v := op.gif
	if !v.valid() {
		return "", errors.New("invalid GIF")
	}
	small := v.Small
	if small == "" {
		small = v.Thumb
	}
	var res *model.SendResult
	var err error
	if op.direct {
		toUID := model.ID(strings.TrimPrefix(op.id.String(), "u"))
		if toUID == "" {
			return "", errors.New("invalid GIF recipient")
		}
		res, err = c.Message.SendGIF(ctx, zalo.SendGIFReq{
			ToUID:     toUID,
			ZSource:   op.gifSource,
			ContentID: v.ContentID,
			ThumbURL:  v.Thumb,
			HDURL:     v.Original,
			SmallURL:  small,
			Width:     v.Width,
			Height:    v.Height,
			ClientID:  op.clientID,
		})
	} else {
		if op.id == "" {
			return "", errors.New("invalid GIF group")
		}
		res, err = c.Group.SendGIF(ctx, zalo.GroupGIFReq{
			GroupID:   op.id,
			ZSource:   op.gifSource,
			ContentID: v.ContentID,
			ThumbURL:  v.Thumb,
			HDURL:     v.Original,
			SmallURL:  small,
			Width:     v.Width,
			Height:    v.Height,
			ClientID:  op.clientID,
		})
	}
	if err != nil {
		return "", err
	}
	if res == nil || res.MsgID == "" {
		return "", errors.New("missing GIF receipt")
	}
	op.clientID = res.ClientID
	if id := c.SelfID().String(); id != "" {
		recordRecentGIF(id, v)
	}
	return res.MsgID, nil
}
