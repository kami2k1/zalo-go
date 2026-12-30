package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	gifSourceSuggestion  = 2 // Zalo PC SGG_SRC_SUGGESTION
	gifPageSize          = 20
	gifSearchLimit       = 50             // Zalo PC search_by_kw_limit (pretty.js:341394)
	gifTrendingLimit     = 50             // Zalo PC get_trending_limit (pretty.js:341394)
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
	gifPanelCatTop       = gifPanelSearchTop + gifPanelSearchH + 6
	gifPanelCatH         = 26
	gifPanelContentTop   = gifPanelCatTop + gifPanelCatH + 6
	gifPanelTileH        = 65
	gifPanelTileGap      = 4
	gifPanelRowPitch     = gifPanelTileH + gifPanelTileGap
	gifPanelLabelH       = 28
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
	GiphyDicts(ctx context.Context) (json.RawMessage, error)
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
	trending    []gifItem
	trendingRaw int
	categories  []gifCategory
	updatedAt   time.Time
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
		trending:    append([]gifItem(nil), snap.trending...),
		trendingRaw: snap.trendingRaw,
		categories:  append([]gifCategory(nil), snap.categories...),
		updatedAt:   snap.updatedAt,
	}, true
}

func saveGIFSessionCache(accountID string, trending []gifItem, trendingRaw int, categories []gifCategory, now time.Time) {
	if accountID == "" || accountID == "private" {
		return
	}
	gifSessionMu.Lock()
	defer gifSessionMu.Unlock()
	snap := gifSessionCatalog[accountID]
	if len(trending) > 0 {
		snap.trending = append([]gifItem(nil), trending...)
		snap.trendingRaw = trendingRaw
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

// gifPickerController manages trending, categories/dicts, search, and pagination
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

	results    chan gifFetchResult
	catResults chan gifCatResult
	closed     bool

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
		results:       make(chan gifFetchResult, 16),
		catResults:    make(chan gifCatResult, 8),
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
	case q.category != "" || q.dictID != "":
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
			if appendPage {
				seen := make(map[string]bool, len(p.items))
				for _, it := range p.items {
					seen[it.canonicalKey()] = true
				}
				for _, it := range cached.items {
					ck := it.canonicalKey()
					if !seen[ck] {
						seen[ck] = true
						p.items = append(p.items, it)
					}
				}
				p.offset += cached.rawCount
			} else {
				p.items = append([]gifItem(nil), cached.items...)
				p.offset = q.offset + cached.rawCount
			}
			p.hasMore = cached.rawCount >= limit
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
		select {
		case p.results <- res:
			wakeUI()
		default:
		}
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
	case q.word != "":
		p.startRequest(gifModeSearch, q, false)
	case q.category != "" || q.dictID != "":
		p.startRequest(gifModeCategory, q, false)
	default:
		p.startRequest(gifModeTrending, q, false)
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
		if ctx.Err() == nil {
			if dictRaw, dictErr := svc.GiphyDicts(ctx); dictErr == nil {
				dicts := parseGIFCategories(dictRaw, true)
				seen := make(map[string]bool, len(cats))
				for _, c := range cats {
					seen["c:"+c.ID] = true
				}
				for _, d := range dicts {
					if !seen["d:"+d.ID] {
						seen["d:"+d.ID] = true
						cats = append(cats, d)
					}
				}
				if len(cats) > 0 {
					err = nil
				}
			}
		}
		select {
		case p.catResults <- gifCatResult{gen: gen, cats: cats, err: err}:
			wakeUI()
		default:
		}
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
	if kw == "" {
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
	if kw == "" {
		p.clearSearch()
		return
	}
	p.cancelActive()
	p.gen++
	p.mode = gifModeSearch
	p.query = gifQuery{word: kw}
	p.errMsg = ""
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
		p.hasMore = p.trendingRawCount >= gifTrendingLimit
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
	for {
		select {
		case res := <-p.results:
			if p.closed || res.gen != p.gen {
				p.staleDropped++
				continue
			}
			p.cancel = nil
			p.loading = false
			p.loadingMore = false
			if res.err != nil {
				if res.append {
					p.errMsg = "Không tải thêm được GIF. Thử lại sau."
				} else {
					p.errMsg = "Không tải được GIF. Vui lòng thử lại."
				}
				changed = true
				continue
			}
			p.errMsg = ""
			if res.append {
				seen := make(map[string]bool, len(p.items))
				for _, it := range p.items {
					seen[it.canonicalKey()] = true
				}
				for _, it := range res.items {
					k := it.canonicalKey()
					if !seen[k] {
						seen[k] = true
						p.items = append(p.items, it)
					}
				}
				p.offset += res.rawCount
			} else {
				seen := make(map[string]bool, len(res.items))
				dedup := make([]gifItem, 0, len(res.items))
				for _, it := range res.items {
					k := it.canonicalKey()
					if !seen[k] {
						seen[k] = true
						dedup = append(dedup, it)
					}
				}
				p.items = dedup
				p.offset = res.query.offset + res.rawCount
			}
			p.hasMore = res.rawCount >= gifQueryLimit(res.query)
			if p.mode == gifModeSearch && res.query.word != "" {
				p.putSearchCache(res.query.word, res.query.offset, res.items, res.rawCount, now)
			}
			if p.mode == gifModeTrending && p.query.word == "" && p.query.category == "" && p.query.dictID == "" {
				p.trendingCache = append([]gifItem(nil), p.items...)
				p.trendingRawCount = p.offset
				saveGIFSessionCache(p.accountID, p.trendingCache, p.trendingRawCount, p.categories, now)
			}
			changed = true
		default:
			goto drainCats
		}
	}
drainCats:
	for {
		select {
		case cres := <-p.catResults:
			if p.closed || cres.gen != p.catGen {
				continue
			}
			p.catCancel = nil
			p.catLoading = false
			if cres.err != nil {
				p.catErr = "Không tải được danh mục GIF"
			} else if len(cres.cats) > 0 {
				p.categories = cres.cats
				p.catErr = ""
				saveGIFSessionCache(p.accountID, p.trendingCache, p.trendingRawCount, p.categories, now)
			}
			changed = true
		default:
			return changed
		}
	}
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

type gifChipRect struct {
	x, y, w, h int
	isTrending bool
	cat        gifCategory
}

type gifTileHit struct {
	rect  gifViewportRect
	item  gifItem
	index int
}

// gifPanel implements the exact Zalo PC 340x420 .media-dock GIF popover
// (STICKER | EMOJI | GIF tabs, "Tìm kiếm GIF" search bar, category chips,
// "Gần đây" / "Xu hướng" sections, 2-column viewport-animated .gif__thumb grid,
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
	chatIndex    int
	threadID     model.ID
	embedded     bool
	oneClickSend bool
	ctrl         *gifPickerController
	cache        *gifCache
	ownsCache    bool

	scrollY       int
	maxScrollY    int
	focusIdx      int
	chipScrollX   int
	chipMaxScroll int
	previewItem   *gifItem
	previewErr    string
	previewPause  bool

	chips         []gifChipRect
	chipBarRect   gifViewportRect
	chipLeftRect  gifViewportRect
	chipRightRect gifViewportRect
	tileHits      []gifTileHit
	moreRect      gifViewportRect
	retryRect     gifViewportRect
	sendRect      gifViewportRect
	pauseRect     gifViewportRect
	backRect      gifViewportRect
	lastInput     string
	pickerURLs    map[string]struct{}
	onSend        func(chatIndex int, item gifItem) bool

	hoverX, hoverY int
	hoverTileIdx   int
	hoverChipIdx   int
	hoverChipLeft  bool
	hoverChipRight bool
	hoverMore      bool
	hoverRetry     bool
	hoverBack      bool
	hoverPause     bool
	hoverSend      bool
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
		hoverChipIdx: -1,
		lastInput:    q.word,
		pickerURLs:   make(map[string]struct{}),
	}
	// Hydrate from account-scoped session cache to eliminate reopen waterfalls.
	hasCachedCats := false
	hasCachedTrend := false
	if snap, ok := loadGIFSessionCache(accountID, ctrl.clock()); ok {
		if len(snap.categories) > 0 {
			ctrl.categories = snap.categories
			hasCachedCats = true
		}
		if len(snap.trending) > 0 {
			ctrl.trendingCache = snap.trending
			ctrl.trendingRawCount = snap.trendingRaw
			hasCachedTrend = true
		}
	}
	if !hasCachedCats {
		ctrl.loadCategories()
	}
	if q.word == "" && q.category == "" && q.dictID == "" && hasCachedTrend {
		ctrl.mode = gifModeTrending
		ctrl.items = append([]gifItem(nil), ctrl.trendingCache...)
		ctrl.offset = ctrl.trendingRawCount
		ctrl.hasMore = ctrl.trendingRawCount >= gifTrendingLimit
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

func (g *gifPanel) onEnterTab(d *deskSheet, q gifQuery) {
	if g == nil || g.ctrl == nil {
		return
	}
	g.previewItem = nil
	g.previewErr = ""
	g.hoverTileIdx = -1
	g.hoverChipIdx = -1
	g.scrollY = 0
	g.focusIdx = -1
	if q.word != "" || q.category != "" || q.dictID != "" {
		g.lastInput = q.word
		g.ctrl.loadQuery(q)
		return
	}
	if len(g.ctrl.items) == 0 && !g.ctrl.loading && g.ctrl.svc != nil {
		g.ctrl.loadTrending()
	}
	if len(g.ctrl.categories) == 0 && !g.ctrl.catLoading && g.ctrl.svc != nil {
		g.ctrl.loadCategories()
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
	var rows []gifLayoutRow
	var flat []gifItem
	y := 0

	addGrid := func(label string, items []gifItem) {
		if label != "" {
			rows = append(rows, gifLayoutRow{isLabel: true, label: label, height: gifPanelLabelH, top: y})
			y += gifPanelLabelH
		}
		for i := 0; i < len(items); i += 2 {
			endIdx := min(len(items), i+2)
			pair := items[i:endIdx]
			idxs := make([]int, len(pair))
			for k := range pair {
				idxs[k] = len(flat)
				flat = append(flat, pair[k])
			}
			rows = append(rows, gifLayoutRow{items: pair, indices: idxs, height: gifPanelRowPitch, top: y})
			y += gifPanelRowPitch
		}
	}

	if len(recents) > 0 {
		addGrid("Gần đây", recents)
	}
	mainLabel := "Xu hướng"
	switch g.ctrl.mode {
	case gifModeCategory:
		if g.ctrl.query.label != "" {
			mainLabel = g.ctrl.query.label
		} else {
			mainLabel = "Danh mục"
		}
	case gifModeSearch:
		if g.ctrl.query.word != "" {
			mainLabel = "Kết quả · " + g.ctrl.query.word
		} else {
			mainLabel = "Kết quả tìm kiếm"
		}
	}
	if len(mainItems) > 0 {
		addGrid(mainLabel, mainItems)
	}
	if g.ctrl.hasMore || g.ctrl.loadingMore {
		rows = append(rows, gifLayoutRow{isMore: true, height: gifPanelFooterAction, top: y})
		y += gifPanelFooterAction
	}
	return rows, flat
}

func (g *gifPanel) contentViewport(x, y, w, h int) gifViewportRect {
	topOff := gifPanelContentTop
	if g != nil && g.embedded {
		topOff = popoverSearchY + popoverSearchH + 6 + gifPanelCatH + 6
	}
	topY := y + topOff
	return gifViewportRect{x: x + 4, y: topY, w: w - 8, h: max(40, y+h-topY-6)}
}

func (g *gifPanel) drawChipStrip(x, y, w, catTop int) {
	c := theme
	cy := y + catTop
	g.chips = g.chips[:0]
	g.chipBarRect = gifViewportRect{x + 8, cy, max(40, w-16), gifPanelCatH}
	g.chipLeftRect = gifViewportRect{}
	g.chipRightRect = gifViewportRect{}

	type chipSpec struct {
		label      string
		active     bool
		isTrending bool
		cat        gifCategory
		w          int
	}
	specs := make([]chipSpec, 0, 1+len(g.ctrl.categories))
	addSpec := func(label string, active, isTrending bool, cat gifCategory) {
		cw := min(116, width(label, 12, 1)+18)
		specs = append(specs, chipSpec{label: label, active: active, isTrending: isTrending, cat: cat, w: cw})
	}
	addSpec("Xu hướng", g.ctrl.mode == gifModeTrending, true, gifCategory{})
	for _, cat := range g.ctrl.categories {
		active := g.ctrl.mode == gifModeCategory && (g.ctrl.query.category == cat.ID || g.ctrl.query.dictID == cat.ID)
		addSpec(cat.Name, active, false, cat)
	}

	totalW := 0
	for i, sp := range specs {
		totalW += sp.w
		if i+1 < len(specs) {
			totalW += 6
		}
	}
	availW := max(40, w-16)
	needArrows := totalW > availW
	const arrowW = 22
	stripX := x + 8
	stripW := availW
	if needArrows {
		g.chipLeftRect = gifViewportRect{x + 8, cy, arrowW, gifPanelCatH}
		g.chipRightRect = gifViewportRect{x + w - 8 - arrowW, cy, arrowW, gifPanelCatH}
		stripX = x + 8 + arrowW + 2
		stripW = max(40, w-16-arrowW*2-4)
	}
	g.chipMaxScroll = max(0, totalW-stripW)
	g.chipScrollX = max(0, min(g.chipMaxScroll, g.chipScrollX))

	clipPush(stripX, cy, stripW, gifPanelCatH)
	cx := stripX - g.chipScrollX
	for i, sp := range specs {
		bg, fg := c.tile, c.fg
		if sp.active {
			bg, fg = c.selected, c.accent
		} else if g.hoverChipIdx == i {
			bg = c.tileHover
		}
		if cx+sp.w > stripX && cx < stripX+stripW {
			box(cx, cy, sp.w, gifPanelCatH, 13, bg)
			center(cx+sp.w/2, cy+gifPanelCatH/2, 12, trim(sp.label, sp.w-10, 12, 1), fg, 1)
			visL := max(stripX, cx)
			visR := min(stripX+stripW, cx+sp.w)
			if visR > visL {
				g.chips = append(g.chips, gifChipRect{x: visL, y: cy, w: visR - visL, h: gifPanelCatH, isTrending: sp.isTrending, cat: sp.cat})
			}
		}
		cx += sp.w + 6
	}
	clipPop()

	if needArrows {
		lBG := c.tile
		if g.hoverChipLeft && g.chipScrollX > 0 {
			lBG = c.tileHover
		}
		lInk := c.fg
		if g.chipScrollX <= 0 {
			lInk = c.soft
		}
		box(g.chipLeftRect.x, g.chipLeftRect.y, g.chipLeftRect.w, g.chipLeftRect.h, 11, lBG)
		ico("chevron-left", g.chipLeftRect.x+g.chipLeftRect.w/2, g.chipLeftRect.y+g.chipLeftRect.h/2, 12, lInk)

		rBG := c.tile
		if g.hoverChipRight && g.chipScrollX < g.chipMaxScroll {
			rBG = c.tileHover
		}
		rInk := c.fg
		if g.chipScrollX >= g.chipMaxScroll {
			rInk = c.soft
		}
		box(g.chipRightRect.x, g.chipRightRect.y, g.chipRightRect.w, g.chipRightRect.h, 11, rBG)
		ico("chevron-right", g.chipRightRect.x+g.chipRightRect.w/2, g.chipRightRect.y+g.chipRightRect.h/2, 12, rInk)
	}
}

func (g *gifPanel) drawInDock(d *deskSheet, p *emojiPanel) {
	if g == nil || g.ctrl == nil || p == nil {
		return
	}
	x, y, w, h := p.popoverRect()
	now := g.ctrl.clock()
	drawMediaDockChrome(p, x, y, w, h, popoverTabGIF)
	if g.previewItem != nil {
		g.drawPreview(d, x, y, w, h, now)
		return
	}
	drawMediaDockSearch(p, d, x, y, w, "Tìm kiếm GIF", g.ctrl.loading)
	g.drawChipStrip(x, y, w, popoverSearchY+popoverSearchH+6)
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

	g.drawChipStrip(x, y, w, gifPanelCatTop)
	g.drawGrid(x, y, w, h, now)
}

func (g *gifPanel) drawGrid(x, y, w, h int, now time.Time) {
	c := theme
	// Scrollable GIF Grid Viewport (.gif-content).
	vp := g.contentViewport(x, y, w, h)
	rows, flat := g.buildRows()
	totalH := 0
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		totalH = last.top + last.height
	}
	g.maxScrollY = max(0, totalH-vp.h)
	g.scrollY = min(max(0, g.scrollY), g.maxScrollY)
	g.tileHits = g.tileHits[:0]
	g.moreRect = gifViewportRect{}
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
		colW := (vp.w - 14 - gifPanelTileGap) / 2
		for _, row := range rows {
			ry := vp.y + row.top - g.scrollY
			rowRect := gifViewportRect{vp.x, ry, vp.w, row.height}
			if !rowRect.intersects(vp) {
				// Freeze offscreen tiles immediately so they never consume CPU/GPU.
				for _, item := range row.items {
					g.cache.markVisibleInViewport(item.animURL(), rowRect, vp, frame, now)
				}
				continue
			}
			if row.isLabel {
				str(vp.x+6, ry+row.height/2, 13, trim(row.label, vp.w-16, 13, 1), c.fg, 1)
				continue
			}
			if row.isMore {
				mw, mh := 132, 28
				g.moreRect = gifViewportRect{vp.x + (vp.w-mw)/2, ry + 4, mw, mh}
				mBG := c.tile
				if g.hoverMore {
					mBG = c.tileHover
				}
				box(g.moreRect.x, g.moreRect.y, g.moreRect.w, g.moreRect.h, 14, mBG)
				txt := "Xem thêm GIF"
				if g.ctrl.loadingMore {
					txt = "Đang tải…"
				}
				center(g.moreRect.x+mw/2, g.moreRect.y+mh/2, 12, txt, c.fg, 1)
				continue
			}
			for col, item := range row.items {
				tx := vp.x + 4 + col*(colW+gifPanelTileGap)
				tileRect := gifViewportRect{tx, ry + 2, colW, gifPanelTileH}
				idx := row.indices[col]
				animLink := item.animURL()
				entry, vis := g.cache.markVisibleInViewport(animLink, tileRect, vp, frame, now)
				if !vis {
					continue
				}
				if g.pickerURLs != nil && animLink != "" {
					g.pickerURLs[animLink] = struct{}{}
				}
				g.tileHits = append(g.tileHits, gifTileHit{rect: tileRect, item: item, index: idx})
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
	g.hoverX, g.hoverY = mx, my
	prevTile := g.hoverTileIdx
	prevChip := g.hoverChipIdx
	prevL, prevR := g.hoverChipLeft, g.hoverChipRight
	prevMore, prevRetry := g.hoverMore, g.hoverRetry
	prevBack, prevPause, prevSend := g.hoverBack, g.hoverPause, g.hoverSend

	g.hoverTileIdx = -1
	g.hoverChipIdx = -1
	g.hoverChipLeft = false
	g.hoverChipRight = false
	g.hoverMore = false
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
			g.hoverChipLeft = pointInRect(mx, my, g.chipLeftRect)
			g.hoverChipRight = pointInRect(mx, my, g.chipRightRect)
			if !g.hoverChipLeft && !g.hoverChipRight {
				for i, chip := range g.chips {
					if mx >= chip.x && mx < chip.x+chip.w && my >= chip.y && my < chip.y+chip.h {
						g.hoverChipIdx = i
						break
					}
				}
			}
			g.hoverMore = pointInRect(mx, my, g.moreRect)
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
		prevChip != g.hoverChipIdx ||
		prevL != g.hoverChipLeft ||
		prevR != g.hoverChipRight ||
		prevMore != g.hoverMore ||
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

	// Category chip horizontal scroll arrows.
	if !right && pointInRect(mx, my, g.chipLeftRect) {
		g.chipScrollX = max(0, g.chipScrollX-140)
		return
	}
	if !right && pointInRect(mx, my, g.chipRightRect) {
		g.chipScrollX = min(g.chipMaxScroll, g.chipScrollX+140)
		return
	}

	// Category chips.
	if !right {
		for _, chip := range g.chips {
			if mx >= chip.x && mx < chip.x+chip.w && my >= chip.y && my < chip.y+chip.h {
				g.scrollY = 0
				g.focusIdx = -1
				if d != nil {
					d.input = ""
					d.entry = draftEditor{}
					d.entryOffset = 0
				}
				g.lastInput = ""
				if chip.isTrending {
					g.ctrl.clearSearch()
				} else {
					g.ctrl.selectCategory(chip.cat)
				}
				return
			}
		}
	}

	// Retry / Load more buttons.
	if !right && pointInRect(mx, my, g.retryRect) {
		g.ctrl.retry()
		return
	}
	if !right && pointInRect(mx, my, g.moreRect) {
		g.ctrl.loadMore()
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
		g.scrollY = 0
		g.focusIdx = -1
		g.ctrl.clearSearch()
		return
	}

	g.clickBody(d, mx, my, right)
}

func (g *gifPanel) scroll(d *deskSheet, delta int) {
	if g == nil || g.previewItem != nil {
		return
	}
	// Horizontal scroll when pointer hovers over the category chip strip.
	if g.chipMaxScroll > 0 && pointInRect(g.hoverX, g.hoverY, g.chipBarRect) {
		g.chipScrollX = max(0, min(g.chipMaxScroll, g.chipScrollX+delta*36))
		return
	}
	step := delta * 42
	g.scrollY = min(g.maxScrollY, max(0, g.scrollY+step))
	if g.maxScrollY > 0 && g.scrollY >= g.maxScrollY-gifPanelRowPitch && g.ctrl.hasMore {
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
	g.previewItem = nil
	g.scrollY = 0
	g.focusIdx = -1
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
	if code == keyUpArrow && g.focusIdx <= 1 && p != nil {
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
			if g.focusIdx <= 1 {
				g.focusIdx = -1
			} else {
				g.focusIdx = max(0, g.focusIdx-2)
				g.ensureFocusedVisible(rows)
			}
			return true
		}
	case keyDownArrow:
		if len(flat) > 0 {
			if g.focusIdx < 0 {
				g.focusIdx = 0
			} else {
				g.focusIdx = min(len(flat)-1, g.focusIdx+2)
			}
			g.ensureFocusedVisible(rows)
			return true
		}
	}
	return false
}

func (g *gifPanel) ensureFocusedVisible(rows []gifLayoutRow) {
	if g == nil || g.focusIdx < 0 {
		return
	}
	_, y, w, h := gifPanelBounds()
	vp := g.contentViewport(0, y, w, h)
	for _, row := range rows {
		for _, idx := range row.indices {
			if idx == g.focusIdx {
				if row.top < g.scrollY {
					g.scrollY = row.top
				} else if row.top+row.height > g.scrollY+vp.h {
					g.scrollY = max(0, row.top+row.height-vp.h)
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
