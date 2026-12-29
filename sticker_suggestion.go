package main

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	stickerSuggestionHeight = 88
	stickerSuggestionThumb  = 65
	stickerSuggestionTile   = stickerSuggestionThumb + 8
	stickerSuggestionStep   = stickerSuggestionTile + 8
)

type stickerDictionary struct {
	keywords map[string]bool
	words    int
}

func parseStickerDictionary(raw json.RawMessage) stickerDictionary {
	obj := boardObject(decodeObject(raw))
	limit, _ := strconv.Atoi(field(obj, "word_search"))
	d := stickerDictionary{keywords: make(map[string]bool), words: limit}
	for _, word := range parseSuggestKeywords(raw) {
		key := strings.ToLower(strings.TrimSpace(word))
		d.keywords[key] = true
		if limit <= 0 {
			d.words = max(d.words, strings.Count(key, " ")+1)
		}
	}
	return d
}

func stickerSuggestionKeyword(text string) string {
	if strings.ContainsAny(text, "\r\n") {
		return ""
	}
	s := strings.TrimSpace(text)
	if strings.HasPrefix(s, "#") {
		return ""
	}
	return strings.ToLower(s)
}

// Match the entire phrase locally. Only a key already supplied by the
// service is eligible for the lookup request. Never upload arbitrary drafts.
func (d stickerDictionary) match(phrase string) string {
	if phrase == "" || strings.Count(phrase, " ")+1 > d.words {
		return ""
	}
	if d.keywords[phrase] {
		return phrase
	}
	if folded := searchFold(phrase); d.keywords[folded] {
		return folded
	}
	return ""
}

type stickerCacheItem struct {
	items []stickerMeta
	until time.Time
	limit int
}
type stickerSuggestionCache struct {
	mu      sync.Mutex
	dict    stickerDictionary
	retry   time.Time
	matches map[string]stickerCacheItem
}

func (s *stickerSuggestionCache) fetch(ctx context.Context, c *zalo.Client, phrase string) []stickerMeta {
	limit := c.ChatDisplayConfig().SuggestedStickers
	if limit == 0 || ctx.Err() != nil {
		return nil
	}
	s.mu.Lock()
	d, retry := s.dict, s.retry
	s.mu.Unlock()
	if d.keywords == nil {
		if time.Now().Before(retry) {
			return nil
		}
		raw, err := c.Sticker.SuggestKeywords(ctx)
		if ctx.Err() != nil {
			return nil
		}
		d = parseStickerDictionary(raw)
		s.mu.Lock()
		if err != nil || len(d.keywords) == 0 {
			s.retry = time.Now().Add(30 * time.Second)
		} else {
			s.dict = d
		}
		s.mu.Unlock()
		if err != nil {
			return nil
		}
	}
	keyword := d.match(phrase)
	if keyword == "" || ctx.Err() != nil {
		return nil
	}
	s.mu.Lock()
	cached, exists := s.matches[keyword]
	s.mu.Unlock()
	if exists && cached.limit >= limit && time.Now().Before(cached.until) {
		return cached.items[:min(len(cached.items), limit)]
	}
	raw, err := c.Sticker.SuggestStickers(ctx, keyword)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	items := parseStickerMetaList(raw)
	items = items[:min(len(items), limit)]
	items = hydrateStickerMeta(ctx, c, items, nil)
	obj := boardObject(decodeObject(raw))
	seconds, _ := strconv.Atoi(field(obj, "expired_time"))
	if seconds > 0 && len(items) > 0 && ctx.Err() == nil {
		s.mu.Lock()
		if s.matches == nil {
			s.matches = make(map[string]stickerCacheItem)
		}
		if len(s.matches) >= 128 {
			for k, v := range s.matches {
				if !v.until.After(time.Now()) {
					delete(s.matches, k)
				}
			}
			if len(s.matches) >= 128 {
				for k := range s.matches {
					delete(s.matches, k)
					break
				}
			}
		}
		s.matches[keyword] = stickerCacheItem{items: items, limit: limit, until: time.Now().Add(time.Duration(min(seconds, 86400)) * time.Second)}
		s.mu.Unlock()
	}
	return items
}

type stickerSuggestionState struct {
	owner            *network
	threadID         model.ID
	keyword          string
	items            []stickerMeta
	selected         int
	hovered          int
	players          map[int]*stickerSpritePlayer
	presented        shellRect
	scroll           int
	pending, visible bool
	due              time.Time
	cancel           context.CancelFunc
	ch               chan []stickerMeta
}

var stickerSuggestions stickerSuggestionState

func stickerSuggestionEligible() (model.ID, bool) {
	if !settingsUI.prefs.SuggestSticker || local != nil || online == nil || online.c == nil || online.c.Sticker == nil ||
		focus != "draft" || childChatContext == nil && isPopoutChatRenderTarget() || groups == nil || selected < 0 || selected >= len(groups.rows) || selected >= len(people) ||
		screenLock.open() || settingsModalOpen() || mentionPop.open || quickPop.open || online.c.ChatDisplayConfig().SuggestedStickers == 0 ||
		sheet != nil || modalTitle != "" || composerReadOnly() || groups.picking() || selectedBlocked() || editor.composing() || replyTo != nil || composerTrayCount() != 0 {
		return "", false
	}
	r := groups.rows[selected]
	if pc := childChatContext; pc != nil && (pc.sub == nil || pc.sub.closing || pc.threadID != r.ID || !chatAccess(r.ID)) {
		return "", false
	}
	if r.Left || r.Blocked || r.IsE2EE || r.LastE2EE || r.ID == "" || online.isE2EE(r.ID) {
		return "", false
	}
	return r.ID, true
}

func (s *stickerSuggestionState) cancelLookup() {
	if s.cancel != nil {
		s.cancel()
	}
	*s = stickerSuggestionState{selected: -1}
}

func stickerSuggestionHide() {
	stickerSuggestions.cancelLookup()
}
func stickerSuggestionOnDraftChanged() {
	if childChatContext == nil && isPopoutChatRenderTarget() {
		return
	}
	id, ok := stickerSuggestionEligible()
	keyword := stickerSuggestionKeyword(draft)
	if !ok || keyword == "" {
		stickerSuggestionHide()
		return
	}
	s := &stickerSuggestions
	if s.owner == online && s.threadID == id && s.keyword == keyword {
		return
	}
	stickerSuggestionHide()
	s.owner = online
	s.threadID = id
	s.keyword = keyword
	s.pending = true
	s.due = time.Now().Add(time.Duration(online.c.ChatDisplayConfig().SuggestionDebounceMS) * time.Millisecond)
	wakeUI()
}

func (s *stickerSuggestionState) current() bool {
	if s.owner == nil || s.owner != online {
		return false
	}
	id, ok := stickerSuggestionEligible()
	return ok && s.threadID == id && s.keyword == stickerSuggestionKeyword(draft)
}

func stickerSuggestionPoll() bool {
	s := &stickerSuggestions
	if s.owner == nil {
		return false
	}
	if !s.current() {
		had := s.visible
		stickerSuggestionHide()
		return had
	}
	if s.pending && !time.Now().Before(s.due) {
		n, phrase := s.owner, s.keyword
		parent := n.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		// One buffered channel per request means even a late, cancelled worker
		// cannot consume the result slot of a newer draft.
		ch := make(chan []stickerMeta, 1)
		s.ch, s.cancel, s.pending = ch, cancel, false
		c := n.c
		worker := func() {
			defer cancel()
			ch <- n.suggest.fetch(ctx, c, phrase)
			wakeUI()
		}
		if n.wg != nil {
			n.wg.Go(worker)
		} else {
			go worker()
		}
	}
	select {
	case items := <-s.ch:
		s.ch, s.cancel = nil, nil
		var panel stickerPanel
		key := emojiAccountKey()
		stickerSessionMu.Lock()
		if entry := stickerSessionCache[key]; entry != nil {
			panel.setRemovedStickers(entry.RemovedStickers)
		}
		stickerSessionMu.Unlock()
		s.items = panel.filteredStickers(items[:min(len(items), s.owner.c.ChatDisplayConfig().SuggestedStickers)])
		s.visible = len(s.items) > 0
		s.selected, s.hovered = -1, -1
		s.players = nil
		if !s.visible {
			stickerSuggestionHide()
		}
		return s.visible
	default:
		return s.tickMotion(stickerMedia.clock())
	}
}

// The PC suggestion row autoplays each visible sticker for five loops.
// Selecting a stopped tile by keyboard or entering it with the pointer
// replays it once. A stationary pointer must not restart it every frame.
func (s *stickerSuggestionState) replay(i int, now time.Time) {
	if p := s.players[i]; p != nil && p.stopped {
		p.Start(now)
	}
}

func suggestionWindowExposed() bool {
	if pc := childChatContext; pc != nil {
		return pc.sub != nil && pc.sub.focused && !pc.sub.minimized && !pc.sub.hidden && !pc.sub.closing &&
			!screenLock.open() && !dragDropOverlay.active && len(menuItems) == 0 && !anyComposerInlinePopoverOpen()
	}
	return mainChatExposed()
}

func (s *stickerSuggestionState) motionDeadline() time.Time {
	if !s.visible || !s.current() || !suggestionWindowExposed() {
		return time.Time{}
	}
	r := stickerSuggestionRect()
	if r.W <= 0 {
		return time.Time{}
	}
	dl := s.retryDeadline(r)
	for _, p := range s.players {
		dl = earlierDeadline(dl, p.nextTick)
	}
	return dl
}

// A failed sprite leaves only the poster and no player to wake SDL. Retry
// visible sprites at the cache's backoff deadline, never while fetching.
func (s *stickerSuggestionState) retryDeadline(r shellRect) time.Time {
	c := stickerMedia
	if c == nil || online == nil || online.ctx == nil || online.wg == nil || online.ctx.Err() != nil {
		return time.Time{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.failed) == 0 {
		return time.Time{}
	}
	var dl time.Time
	for i := suggestionOffset(r) / stickerSuggestionStep; i < len(s.items); i++ {
		if suggestionTile(r, i).X >= r.right() {
			break
		}
		m := s.items[i]
		if s.players[i] != nil || !m.isAnimated() {
			continue
		}
		url := m.spriteURL()
		if url == "" {
			url = m.staticURL()
		}
		if f, ok := c.failed[url]; ok && !f.exhausted && !c.pending[url] {
			dl = earlierDeadline(dl, f.retryAt)
		}
	}
	return dl
}

func (s *stickerSuggestionState) tickMotion(now time.Time) bool {
	if !s.visible || !suggestionWindowExposed() {
		return false
	}
	r := stickerSuggestionRect()
	if r.W <= 0 {
		s.players = nil
		return false
	}
	hovered := suggestionHit(pointerX, pointerY)
	changed := hovered != s.hovered
	if changed {
		s.hovered = hovered
		s.replay(hovered, now)
	}
	if retry := s.retryDeadline(r); !retry.IsZero() && !now.Before(retry) {
		changed = true
	}
	for i, p := range s.players {
		tile := suggestionTile(r, i)
		if tile.right() <= r.X || tile.X >= r.right() {
			delete(s.players, i)
			continue
		}
		if p.Advance(now) {
			changed = true
		}
	}
	return changed
}

func stickerSuggestionRect() shellRect {
	if W <= 0 || H <= 0 || groups == nil {
		return shellRect{}
	}
	x := chatLeft() + 8
	w := min(split()-x-8, suggestionContentWidth())
	y := H - composerHeight() - stickerSuggestionHeight - 6
	if w < 100 || y < mainContentTopY()+headerH {
		return shellRect{}
	}
	return shellRect{x, y, w, stickerSuggestionHeight}
}

// PC's suggestion popover places the setting after the final tile. Scroll
// the content horizontally so every result remains reachable on narrow panes.
func suggestionContentWidth() int {
	return 8 + len(stickerSuggestions.items)*stickerSuggestionStep + 32
}
func suggestionOffset(r shellRect) int {
	return max(0, min(stickerSuggestions.scroll, suggestionContentWidth()-r.W))
}
func suggestionTile(r shellRect, i int) shellRect {
	return shellRect{r.X + 8 + i*stickerSuggestionStep - suggestionOffset(r), r.Y + (r.H-stickerSuggestionTile)/2, stickerSuggestionTile, stickerSuggestionTile}
}
func suggestionSetting(r shellRect) shellRect {
	return shellRect{r.X + suggestionContentWidth() - 32 - suggestionOffset(r), r.cy() - 16, 30, 32}
}
func scrollToSuggestion(i int) {
	r := stickerSuggestionRect()
	tile := suggestionTile(r, i)
	left := suggestionOffset(r)
	if tile.X < r.X+8 {
		left -= r.X + 8 - tile.X
	}
	if tile.right() > r.right()-8 {
		left += tile.right() - r.right() + 8
	}
	if i == len(stickerSuggestions.items)-1 {
		left = suggestionContentWidth() - r.W
	}
	stickerSuggestions.scroll = max(0, min(left, suggestionContentWidth()-r.W))
	stickerSuggestions.replay(i, stickerMedia.clock())
}
func stickerSuggestionWheel(x, y, dy int) bool {
	s := &stickerSuggestions
	if !s.visible || !s.current() {
		return false
	}
	r := stickerSuggestionRect()
	if !r.contains(x, y) {
		return false
	}
	s.scroll = max(0, min(suggestionOffset(r)-dy*stickerSuggestionStep, suggestionContentWidth()-r.W))
	s.selected = -1
	return true
}
func suggestionHit(x, y int) int {
	r := stickerSuggestionRect()
	if !r.contains(x, y) {
		return -1
	}
	i := (x - r.X - 8 + suggestionOffset(r)) / stickerSuggestionStep
	if i >= 0 && i < len(stickerSuggestions.items) && suggestionTile(r, i).contains(x, y) {
		return i
	}
	return -1
}

func drawStickerSuggestionStrip() {
	s := &stickerSuggestions
	s.presented = shellRect{}
	if !s.visible || !s.current() {
		return
	}
	r := stickerSuggestionRect()
	if r.W <= 0 {
		return
	}
	s.presented = r
	box(r.X, r.Y, r.W, r.H, 4, theme.bg)
	strokeBox(r.X, r.Y, r.W, r.H, 4, theme.line)
	clipPush(r.X+1, r.Y+1, r.W-2, r.H-2)
	defer clipPop()
	play := suggestionWindowExposed()
	now := stickerMedia.clock()
	for i := suggestionOffset(r) / stickerSuggestionStep; i < len(s.items); i++ {
		tile := suggestionTile(r, i)
		if tile.X >= r.right() {
			break
		}
		if i == s.selected || tile.contains(pointerX, pointerY) {
			box(tile.X, tile.Y, tile.W, tile.H, 4, theme.btnTonal)
		}
		meta := hydrateStickerMetaOnDemand(s.items[i])
		// A cached suggestion may predate a successful pack/detail fetch.
		// Upgrade the visible copy without modifying the shared keyword cache.
		if meta.needsStickerMediaDetail() {
			if cached, ok := stickerDetails.get(meta.Item.ID); ok && cached.spriteURL() != "" {
				meta = mergeStickerMeta(cached, meta)
			}
		}
		s.items[i] = meta
		p := s.players[i]
		if p == nil && play {
			if p = startStickerVisualPlayer(meta, now, wakeUI); p != nil {
				if s.players == nil {
					s.players = make(map[int]*stickerSpritePlayer)
				}
				p.autoPlay = true
				s.players[i] = p
			}
		}
		drawStickerVisual(meta, p, tile.X+4, tile.Y+4, stickerSuggestionThumb, wakeUI)
	}
	gear := suggestionSetting(r)
	if gear.X < r.right() {
		ico("Setting_20_Line", gear.cx(), gear.cy(), 16, theme.sub)
	}
}

func sendSuggestedSticker(i int) {
	s := &stickerSuggestions
	if !s.visible || i < 0 || i >= len(s.items) || stickerSuggestionRect().W <= 0 || !s.current() {
		return
	}
	if !sendStickerFromThread(selected, s.items[i]) {
		return
	}
	id := s.threadID
	stickerSuggestionHide()
	draft = ""
	editor = draftEditor{rtfMode: editor.rtfMode}
	online.storeDraft(id, "", "")
	online.resetTypingDebounce()
	composerTyping.stopForSend(id)
	resetComposerLinkPreview()
	closeAllComposerPopovers()
	groups.latest()
}

func stickerSuggestionClick(x, y int) bool {
	if !stickerSuggestions.visible || !stickerSuggestions.current() {
		return false
	}
	r := stickerSuggestionRect()
	if !r.contains(x, y) {
		return false
	}
	if suggestionSetting(r).contains(x, y) {
		stickerSuggestionHide()
		openSettingsModal(settingsTabUtilities)
		return true
	}
	if i := suggestionHit(x, y); i >= 0 {
		sendSuggestedSticker(i)
	}
	return true
}
func stickerSuggestionKey(code int) bool {
	s := &stickerSuggestions
	if !s.current() {
		return false
	}
	if code == 27 {
		stickerSuggestionHide()
		return true
	}
	if !s.visible {
		return false
	}
	size := len(s.items)
	if size == 0 || stickerSuggestionRect().W <= 0 {
		return false
	}
	if s.selected >= size {
		s.selected = -1
	}
	switch code {
	case keyUpArrow:
		if s.selected < 0 {
			s.selected = 0
			scrollToSuggestion(s.selected)
		}
		return true
	case keyDownArrow:
		if s.selected >= 0 {
			s.selected = -1
			return true
		}
	case keyLeft, keyRight:
		if s.selected < 0 {
			return false
		}
		step := 1
		if code == keyLeft {
			step = -1
		}
		s.selected = (s.selected + step + size) % size
		scrollToSuggestion(s.selected)
		return true
	case 13:
		if s.selected < 0 {
			stickerSuggestionHide()
			return false
		}
		sendSuggestedSticker(s.selected)
		return true
	}
	return false
}
