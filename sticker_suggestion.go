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
	stickerSuggestionDelay  = 300 * time.Millisecond
	stickerSuggestionHeight = 84
	stickerSuggestionTile   = 56
	stickerSuggestionLimit  = 9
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
}
type stickerSuggestionCache struct {
	mu      sync.Mutex
	dict    stickerDictionary
	retry   time.Time
	matches map[string]stickerCacheItem
}

func (s *stickerSuggestionCache) fetch(ctx context.Context, c *zalo.Client, phrase string) []stickerMeta {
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
	if exists && time.Now().Before(cached.until) {
		return cached.items
	}
	raw, err := c.Sticker.SuggestStickers(ctx, keyword)
	if err != nil || ctx.Err() != nil {
		return nil
	}
	items := parseStickerMetaList(raw)
	items = items[:min(len(items), stickerSuggestionLimit)]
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
		s.matches[keyword] = stickerCacheItem{items: items, until: time.Now().Add(time.Duration(min(seconds, 86400)) * time.Second)}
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
	pending, visible bool
	due              time.Time
	cancel           context.CancelFunc
	ch               chan []stickerMeta
}

var stickerSuggestions stickerSuggestionState

func stickerSuggestionEligible() (model.ID, bool) {
	if !settingsUI.prefs.SuggestSticker || local != nil || online == nil || online.c == nil || online.c.Sticker == nil ||
		focus != "draft" || isPopoutChatRenderTarget() || groups == nil || selected < 0 || selected >= len(groups.rows) || selected >= len(people) ||
		sheet != nil || modalTitle != "" || composerReadOnly() || groups.picking() || selectedBlocked() || editor.composing() || replyTo != nil || composerTrayCount() != 0 {
		return "", false
	}
	r := groups.rows[selected]
	if r.Left || r.Blocked || r.IsE2EE || r.LastE2EE || r.ID == "" {
		return "", false
	}
	return r.ID, true
}

func stickerSuggestionHide() {
	if stickerSuggestions.cancel != nil {
		stickerSuggestions.cancel()
	}
	stickerSuggestions = stickerSuggestionState{selected: -1}
}
func stickerSuggestionOnDraftChanged() {
	if isPopoutChatRenderTarget() {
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
	s.due = time.Now().Add(stickerSuggestionDelay)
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
		s.items = panel.filteredStickers(items)
		s.visible = len(s.items) > 0
		s.selected = -1
		if !s.visible {
			stickerSuggestionHide()
		}
		return s.visible
	default:
		return false
	}
}

func stickerSuggestionRect() shellRect {
	if W <= 0 || H <= 0 || groups == nil {
		return shellRect{}
	}
	x := chatLeft() + 8
	w := min(split()-x-8, max(176, 20+len(stickerSuggestions.items)*stickerSuggestionTile))
	y := H - composerHeight() - stickerSuggestionHeight - 6
	if w < 100 || y < mainContentTopY()+headerH {
		return shellRect{}
	}
	return shellRect{x, y, w, stickerSuggestionHeight}
}
func stickerSuggestionSize(r shellRect) int {
	return min(len(stickerSuggestions.items), max(0, (r.W-16)/stickerSuggestionTile))
}
func suggestionTile(r shellRect, i int) shellRect {
	return shellRect{r.X + 8 + i*stickerSuggestionTile, r.Y + 24, stickerSuggestionTile - 4, stickerSuggestionTile - 4}
}
func suggestionHit(x, y int) int {
	r := stickerSuggestionRect()
	for i := range stickerSuggestionSize(r) {
		if suggestionTile(r, i).contains(x, y) {
			return i
		}
	}
	return -1
}

func drawStickerSuggestionStrip() {
	s := &stickerSuggestions
	if !s.visible || !s.current() {
		return
	}
	r := stickerSuggestionRect()
	if r.W <= 0 {
		return
	}
	boxAlpha(r.X, r.Y, r.W, r.H, 10, theme.field, 250)
	str(r.X+12, r.Y+13, pcFontSmall, "Gợi ý sticker", theme.fg, 0)
	str(r.right()-30, r.Y+13, pcFontSmall, "×", theme.soft, 0)
	for i := range stickerSuggestionSize(r) {
		tile := suggestionTile(r, i)
		if i == s.selected || tile.contains(pointerX, pointerY) {
			box(tile.X, tile.Y, tile.W, tile.H, 8, theme.btnTonal)
		}
		drawStickerVisual(s.items[i], nil, tile.X+2, tile.Y+2, tile.W-4, wakeUI)
	}
}

func sendSuggestedSticker(i int) {
	s := &stickerSuggestions
	if !s.visible || i < 0 || i >= stickerSuggestionSize(stickerSuggestionRect()) || !s.current() {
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
	if x >= r.right()-36 && y < r.Y+24 {
		stickerSuggestionHide()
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
	size := stickerSuggestionSize(stickerSuggestionRect())
	if size == 0 {
		return false
	}
	if s.selected >= size {
		s.selected = -1
	}
	switch code {
	case keyUpArrow:
		if s.selected < 0 {
			s.selected = 0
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
