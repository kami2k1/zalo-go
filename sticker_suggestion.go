package main

import (
	"context"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

const (
	stickerSuggestionDelay  = 300 * time.Millisecond
	stickerSuggestionHeight = 82
	stickerSuggestionTile   = 56
	stickerSuggestionLimit  = 9
)

type stickerSuggestionResult struct {
	gen      uint64
	threadID model.ID
	keyword  string
	items    []stickerMeta
	err      error
}

// This state is owned by the SDL thread. Workers only publish immutable
// results through ch, so a stale request cannot replace newer draft text.
type stickerSuggestionState struct {
	gen       uint64
	threadID  model.ID
	keyword   string
	items     []stickerMeta
	selected  int
	pending   bool
	inflight  bool
	visible   bool
	due       time.Time
	cancel    context.CancelFunc
	ch        chan stickerSuggestionResult
	lastDraft string
}

var stickerSuggestions stickerSuggestionState

func stickerSuggestionKeyword(text string) string {
	fields := strings.Fields(strings.TrimSpace(text))
	if len(fields) == 0 {
		return ""
	}
	keyword := strings.Trim(fields[len(fields)-1], ".,!?;:()[]{}\"'“”‘’·")
	if len([]rune(keyword)) < 2 {
		return ""
	}
	return keyword
}

func stickerSuggestionEligible() (model.ID, bool) {
	if !settingsUI.prefs.SuggestSticker || local != nil || online == nil || online.c == nil || online.c.Sticker == nil || groups == nil || selected < 0 || selected >= len(groups.rows) || len(people) == 0 || selected >= len(people) || composerReadOnly() || groups.picking() || selectedBlocked() {
		return "", false
	}
	r := groups.rows[selected]
	if r.Left || r.IsE2EE || r.ID == "" {
		return "", false
	}
	return r.ID, true
}

func stickerSuggestionHide() {
	if stickerSuggestions.cancel != nil {
		stickerSuggestions.cancel()
	}
	stickerSuggestions.gen++
	stickerSuggestions.threadID = ""
	stickerSuggestions.keyword = ""
	stickerSuggestions.items = nil
	stickerSuggestions.selected = 0
	stickerSuggestions.pending = false
	stickerSuggestions.inflight = false
	stickerSuggestions.visible = false
	stickerSuggestions.due = time.Time{}
	stickerSuggestions.cancel = nil
	stickerSuggestions.lastDraft = ""
}

// Called after the editor updates the global draft. The desktop uses a 300ms
// debounce before requesting sticker suggestions.
func stickerSuggestionOnDraftChanged() {
	id, ok := stickerSuggestionEligible()
	keyword := stickerSuggestionKeyword(draft)
	if !ok || keyword == "" {
		stickerSuggestionHide()
		return
	}
	if stickerSuggestions.threadID == id && stickerSuggestions.keyword == keyword && stickerSuggestions.lastDraft == draft {
		return
	}
	if stickerSuggestions.cancel != nil {
		stickerSuggestions.cancel()
	}
	stickerSuggestions.gen++
	stickerSuggestions.threadID = id
	stickerSuggestions.keyword = keyword
	stickerSuggestions.items = nil
	stickerSuggestions.selected = 0
	stickerSuggestions.pending = true
	stickerSuggestions.inflight = false
	stickerSuggestions.visible = true
	stickerSuggestions.due = time.Now().Add(stickerSuggestionDelay)
	stickerSuggestions.cancel = nil
	stickerSuggestions.lastDraft = draft
	wakeUI()
}

func (s *stickerSuggestionState) channel() chan stickerSuggestionResult {
	if s.ch == nil {
		s.ch = make(chan stickerSuggestionResult, 1)
	}
	return s.ch
}

func stickerSuggestionStart() {
	if !stickerSuggestions.pending || stickerSuggestions.inflight || time.Now().Before(stickerSuggestions.due) {
		return
	}
	id, ok := stickerSuggestionEligible()
	if !ok || id != stickerSuggestions.threadID || stickerSuggestionKeyword(draft) != stickerSuggestions.keyword {
		stickerSuggestionHide()
		return
	}
	parent := online.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	stickerSuggestions.cancel = cancel
	stickerSuggestions.inflight = true
	stickerSuggestions.pending = false
	gen, keyword := stickerSuggestions.gen, stickerSuggestions.keyword
	c := online.c
	ch := stickerSuggestions.channel()
	go func() {
		items, _, err := fetchStickerSuggestionCore(ctx, c, keyword)
		cancel()
		select {
		case ch <- stickerSuggestionResult{gen: gen, threadID: id, keyword: keyword, items: items, err: err}:
		default:
		}
		wakeUI()
	}()
}

func stickerSuggestionPoll() {
	if _, ok := stickerSuggestionEligible(); !ok {
		if stickerSuggestions.visible || stickerSuggestions.pending || stickerSuggestions.inflight {
			stickerSuggestionHide()
		}
		return
	}
	stickerSuggestionStart()
	if stickerSuggestions.ch == nil {
		return
	}
	select {
	case res := <-stickerSuggestions.ch:
		if res.gen != stickerSuggestions.gen || res.threadID != stickerSuggestions.threadID || res.keyword != stickerSuggestions.keyword {
			return
		}
		stickerSuggestions.inflight = false
		stickerSuggestions.cancel = nil
		stickerSuggestions.items = res.items
		if len(stickerSuggestions.items) > stickerSuggestionLimit {
			stickerSuggestions.items = stickerSuggestions.items[:stickerSuggestionLimit]
		}
		stickerSuggestions.selected = 0
		stickerSuggestions.visible = len(stickerSuggestions.items) > 0
		if res.err != nil && len(stickerSuggestions.items) == 0 {
			stickerSuggestions.visible = false
		}
	default:
	}
}

func stickerSuggestionRect() rect {
	if W <= 0 || H <= 0 || groups == nil {
		return rect{}
	}
	cl, right := chatLeft(), split()
	width := right - cl - 16
	if width < 120 {
		return rect{}
	}
	bottom := H - composerHeight()
	return rr(cl+8, bottom-stickerSuggestionHeight-8, width, stickerSuggestionHeight)
}

func stickerSuggestionContains(r rect, x, y int) bool {
	return x >= int(r.X) && x < int(r.X+r.W) && y >= int(r.Y) && y < int(r.Y+r.H)
}

func drawStickerSuggestionStrip() {
	stickerSuggestionPoll()
	if !stickerSuggestions.visible {
		return
	}
	r := stickerSuggestionRect()
	if r.W <= 0 || r.H <= 0 {
		return
	}
	boxAlpha(int(r.X), int(r.Y), int(r.W), int(r.H), 10, theme.field, 248)
	str(int(r.X)+12, int(r.Y)+20, pcFontSmall, "Gợi ý sticker", theme.fg, 0)
	if stickerSuggestions.inflight || stickerSuggestions.pending {
		str(int(r.X)+12, int(r.Y)+43, pcFontFootnote, "Đang tìm…", theme.soft, 0)
		return
	}
	startX := int(r.X) + 10
	for i, item := range stickerSuggestions.items {
		x := startX + i*stickerSuggestionTile
		if x+stickerSuggestionTile > int(r.X+r.W)-8 {
			break
		}
		if i == stickerSuggestions.selected {
			box(x, int(r.Y)+25, stickerSuggestionTile-4, stickerSuggestionTile-4, 8, theme.btnTonal)
		}
		drawStickerVisual(item, nil, x+2, int(r.Y)+27, stickerSuggestionTile-8, wakeUI)
	}
}

func stickerSuggestionClick(x, y int) bool {
	stickerSuggestionPoll()
	if !stickerSuggestions.visible {
		return false
	}
	r := stickerSuggestionRect()
	if !stickerSuggestionContains(r, x, y) {
		return false
	}
	if stickerSuggestions.inflight || stickerSuggestions.pending {
		return true
	}
	idx := (x - int(r.X) - 10) / stickerSuggestionTile
	if idx < 0 || idx >= len(stickerSuggestions.items) {
		return true
	}
	stickerSuggestions.selected = idx
	if sendStickerFromThread(selected, stickerSuggestions.items[idx]) {
		stickerSuggestionHide()
	}
	return true
}

func stickerSuggestionKey(code int) bool {
	if !stickerSuggestions.visible || stickerSuggestions.inflight || stickerSuggestions.pending || len(stickerSuggestions.items) == 0 {
		return false
	}
	switch code {
	case keyUpArrow:
		stickerSuggestions.selected = (stickerSuggestions.selected + len(stickerSuggestions.items) - 1) % len(stickerSuggestions.items)
		return true
	case keyDownArrow:
		stickerSuggestions.selected = (stickerSuggestions.selected + 1) % len(stickerSuggestions.items)
		return true
	case 13:
		if sendStickerFromThread(selected, stickerSuggestions.items[stickerSuggestions.selected]) {
			stickerSuggestionHide()
		}
		return true
	case 27:
		stickerSuggestionHide()
		return true
	}
	return false
}
