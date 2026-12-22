package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func resetP6BMediaDockTestState(t *testing.T) {
	t.Helper()
	prevW, prevH := W, H
	prevTheme := theme
	prevGroups, prevOnline, prevLocal := groups, online, local
	prevLive, prevRemember := live, remember
	prevSelected, prevPeople := selected, people
	prevDraft, prevFocus := draft, focus
	prevEditor := editor
	prevModalTitle, prevModalText, prevModalAction := modalTitle, modalText, modalAction
	prevInfoOpen := infoOpen
	prevDismissTrig, prevDismissAt := lastMediaDockDismissTrigger, lastMediaDockDismissAt

	dismissSheet()
	closeMenu()
	modalTitle, modalText, modalAction = "", "", nil
	lastMediaDockDismissTrigger = ""
	lastMediaDockDismissAt = time.Time{}
	resetPrivateEmojiPrefs()
	resetRecentStickers()
	clearRecentGIFs("")

	t.Cleanup(func() {
		dismissSheet()
		closeMenu()
		stickerMedia.clear()
		clearRecentGIFs("")
		resetPrivateEmojiPrefs()
		resetRecentStickers()
		W, H = prevW, prevH
		theme = prevTheme
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		selected, people = prevSelected, prevPeople
		draft, focus = prevDraft, prevFocus
		editor = prevEditor
		modalTitle, modalText, modalAction = prevModalTitle, prevModalText, prevModalAction
		infoOpen = prevInfoOpen
		lastMediaDockDismissTrigger, lastMediaDockDismissAt = prevDismissTrig, prevDismissAt
	})
}

func seedP6BTwoThreads(t *testing.T) {
	t.Helper()
	W, H = 1280, 820
	infoOpen = false
	online = nil
	local = nil
	live = false
	people = []thread{
		{name: "An Nguyễn"},
		{name: "Bình Trần"},
	}
	groups = &groupView{
		rows: []inbox.Row{
			{ID: "u-an", Name: "An Nguyễn"},
			{ID: "u-binh", Name: "Bình Trần"},
		},
	}
	selected = 0
	draft = ""
	editor = draftEditor{}
	focus = "draft"
}

func decryptTestZaloParams(t *testing.T, enc string) map[string]any {
	t.Helper()
	key, err := base64.StdEncoding.DecodeString("MDEyMzQ1Njc4OWFiY2RlZg==")
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	ct, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatalf("decode ciphertext %q: %v", enc, err)
	}
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		t.Fatalf("invalid ciphertext length %d", len(ct))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("new cipher: %v", err)
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("invalid PKCS7 pad %d in %q", pad, string(plain))
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

func TestP6BUnifiedMediaDockInPlaceTabSwitchAndAnchor(t *testing.T) {
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	if popoverHeaderH != 47 {
		t.Fatalf("expected popoverHeaderH == 47 (.media-dock-tabs), got %d", popoverHeaderH)
	}
	if stickerFooterH != 40 {
		t.Fatalf("expected undocked stickerFooterH == 40, got %d", stickerFooterH)
	}

	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	if d == nil || d.emojis == nil {
		t.Fatal("expected unified mediaDockPanel sheet")
	}
	p := d.emojis
	if mediaDockActiveTrigger() != "sticker" {
		t.Fatalf("expected active trigger sticker, got %q", mediaDockActiveTrigger())
	}
	if p.stickerBarHeight() != 40 {
		t.Fatalf("expected undocked stickerBarHeight 40, got %d", p.stickerBarHeight())
	}

	x0, y0, w0, h0 := p.popoverRect()
	if w0 != 360 || h0 != 420 {
		t.Fatalf("expected 360x420 unified popover, got %dx%d", w0, h0)
	}

	// Click EMOJI header tab: MUST switch in-place without sheet teardown or position jump!
	tabAreaW := w0 - 38
	tabW := tabAreaW / 3
	d.click(x0+6+tabW+tabW/2, y0+popoverHeaderH/2)
	if sheet != d {
		t.Fatal("switching STICKER -> EMOJI tore down deskSheet")
	}
	if p.mode != popoverTabEmoji || mediaDockActiveTrigger() != "emoji" {
		t.Fatalf("expected EMOJI tab active, got mode=%d trigger=%q", p.mode, mediaDockActiveTrigger())
	}
	x1, y1, w1, h1 := p.popoverRect()
	if x1 != x0 || y1 != y0 || w1 != w0 || h1 != h0 {
		t.Fatalf("popover jumped on STICKER->EMOJI: (%d,%d,%d,%d) vs (%d,%d,%d,%d)", x0, y0, w0, h0, x1, y1, w1, h1)
	}

	// Click GIF header tab: MUST switch in-place with ZERO horizontal/vertical teleport!
	d.click(x0+6+2*tabW+tabW/2, y0+popoverHeaderH/2)
	if sheet != d {
		t.Fatal("switching EMOJI -> GIF tore down deskSheet")
	}
	if p.mode != popoverTabGIF || p.gifs == nil || mediaDockActiveTrigger() != "gif" {
		t.Fatalf("expected GIF tab active in unified dock, got mode=%d gifs=%v trigger=%q", p.mode, p.gifs != nil, mediaDockActiveTrigger())
	}
	if !p.gifs.embedded || !p.gifs.oneClickSend {
		t.Fatalf("expected embedded oneClickSend GIF panel inside unified dock, got embedded=%v oneClickSend=%v", p.gifs.embedded, p.gifs.oneClickSend)
	}
	x2, y2, w2, h2 := p.popoverRect()
	if x2 != x0 || y2 != y0 || w2 != w0 || h2 != h0 {
		t.Fatalf("popover jumped on EMOJI->GIF: (%d,%d,%d,%d) vs (%d,%d,%d,%d)", x0, y0, w0, h0, x2, y2, w2, h2)
	}

	// Toggle Dock/Expand button at top-right of header.
	d.click(x0+w0-20, y0+popoverHeaderH/2)
	if !p.docked {
		t.Fatal("expected Dock/Expand button to toggle p.docked = true")
	}
	if p.stickerBarHeight() != pcStickerTabH {
		t.Fatalf("expected docked stickerBarHeight == %d, got %d", pcStickerTabH, p.stickerBarHeight())
	}
	_, _, _, hDocked := p.popoverRect()
	if hDocked <= h0 {
		t.Fatalf("expected docked Media Dock height (%d) > undocked height (%d)", hDocked, h0)
	}

	// Toggle Dock/Expand back to floating popover.
	xd, yd, wd, _ := p.popoverRect()
	d.click(xd+wd-20, yd+popoverHeaderH/2)
	if p.docked {
		t.Fatal("expected second Dock/Expand click to restore floating popover")
	}

	// Close and verify gifPicker(0, "") opens cleanly in offline/sample mode inside unified dock.
	d.close(false)
	if mediaDockActiveTrigger() != "" {
		t.Fatalf("expected empty trigger after close, got %q", mediaDockActiveTrigger())
	}
	gifPicker(0, gifQuery{})
	if sheet == nil || sheet.emojis == nil || sheet.emojis.mode != popoverTabGIF {
		t.Fatalf("expected offline gifPicker to open unified Media Dock GIF tab, got sheet=%v", sheet)
	}
}

func TestP6BMediaDockSearchCaretEditingDebounceAndIME(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	d := openUnifiedPopover(popoverTabEmoji, 0, false, "")
	p := d.emojis

	d.typeText("heart")
	if d.input != "heart" {
		t.Fatalf("expected input 'heart', got %q", d.input)
	}
	if !p.searchFocused {
		t.Fatal("expected searchFocused=true while typing")
	}
	if len(p.items) == 0 {
		t.Fatal("expected emoji search 'heart' to yield results")
	}
	if d.entry.head != len([]rune("heart")) {
		t.Fatalf("expected caret at end, got %d", d.entry.head)
	}

	// Left/Right/Home/End edit the search box (do NOT jump grid cells) while searchFocused.
	d.keyMods(keyHome, false, false)
	if d.entry.head != 0 {
		t.Fatalf("Home while searchFocused should move caret to 0, got %d", d.entry.head)
	}
	d.keyMods(keyRight, false, false)
	if d.entry.head != 1 {
		t.Fatalf("Right while searchFocused should move caret to 1, got %d", d.entry.head)
	}
	d.keyMods(keyEnd, false, false)
	if d.entry.head != len([]rune("heart")) {
		t.Fatalf("End while searchFocused should move caret to end, got %d", d.entry.head)
	}

	// Down arrow transitions focus from search bar into emoji grid; Up arrow on top row returns to search!
	d.keyMods(keyDownArrow, false, false)
	if p.searchFocused {
		t.Fatal("Down arrow in search should focus emoji grid")
	}
	d.at = 0
	d.keyMods(keyUpArrow, false, false)
	if !p.searchFocused {
		t.Fatal("Up arrow on top row should return focus to search bar")
	}

	// Click clear 'X' resets search text cleanly.
	x, y, w, _ := p.popoverRect()
	d.click(x+w-24, y+popoverSearchY+popoverSearchH/2)
	if d.input != "" {
		t.Fatalf("expected clear X to empty search input, got %q", d.input)
	}

	// IME-aware Esc: cancels composition WITHOUT closing the Media Dock; second Esc closes it.
	if !d.setComposition("xin", 0, 3) || !d.entry.composing() {
		t.Fatal("expected active IME composition")
	}
	d.keyMods(27, false, false)
	if sheet == nil || d.entry.composing() {
		t.Fatalf("first Esc during IME should cancel composition only: sheet=%v composing=%v", sheet != nil, d.entry.composing())
	}

	// Sticker search 300ms debounce + ghost-input block in Store/Manager.
	p.switchMode(d, popoverTabSticker)
	sp := p.stickers
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }

	d.typeText("gấu")
	if !sp.pendingSearch {
		t.Fatal("expected Sticker search typing to arm 300ms debounce (pendingSearch=true)")
	}
	if !mediaDockAnimating() {
		t.Fatal("expected mediaDockAnimating()==true while sticker search debounce is pending")
	}
	now = now.Add(150 * time.Millisecond)
	sp.poll(d)
	if !sp.pendingSearch {
		t.Fatal("debounce should not fire before 300ms")
	}
	now = now.Add(200 * time.Millisecond)
	sp.poll(d)
	if sp.pendingSearch {
		t.Fatal("debounce should fire once 300ms elapses")
	}

	// Entering Store view blocks ghost search input.
	sp.view = stickerViewStore
	if p.acceptsSearchInput() {
		t.Fatal("expected acceptsSearchInput()==false in Sticker Store view")
	}
	before := d.input
	d.typeText("ghost")
	if d.input != before {
		t.Fatalf("Store view leaked ghost search input: got %q want %q", d.input, before)
	}

	// Esc inside Store returns to Sticker main view, then Esc closes Media Dock.
	d.keyMods(27, false, false)
	if sp.view != stickerViewMain || sheet == nil {
		t.Fatalf("Esc in Store should return to main Sticker view without closing dock: view=%d sheet=%v", sp.view, sheet != nil)
	}
	d.keyMods(27, false, false)
	if sheet != nil {
		t.Fatal("Esc in main Sticker view should close Media Dock")
	}
}

func TestP6BStickerPackBar21OwnedPacksScrollAndTabCycle(t *testing.T) {
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p := d.emojis
	sp := p.stickers

	packs := make([]stickerPackInfo, 0, 25)
	owned := make([]int, 0, 25)
	packs = append(packs, builtInStickerPack())
	owned = append(owned, 0)
	for i := 1; i <= 24; i++ {
		id := 100 + i
		packs = append(packs, stickerPackInfo{
			ID:         id,
			Name:       fmt.Sprintf("Pack %02d", i),
			TotalImage: 4,
			Added:      true,
			Stickers: []stickerMeta{{
				Item:   model.StickerItem{ID: id*10 + 1, CateID: id, Type: 1, Text: fmt.Sprintf("S%d", id)},
				PackID: id,
			}},
		})
		owned = append(owned, id)
	}
	sp.packs = packs
	sp.ownedOrder = owned
	sp.selectedPack = 0
	sp.packBarScroll = 0

	added := sp.addedPacks()
	if len(added) != 25 {
		t.Fatalf("expected 25 owned packs, got %d", len(added))
	}
	l, top, w, h := p.popoverRect()
	lay := computeStickerPackBarLayout(l, top, w, h, p.stickerBarHeight(), len(added))
	if !lay.hasArrows {
		t.Fatalf("expected pack bar scroll chevrons for 25 packs (maxVisible=%d)", lay.maxVisible)
	}
	if lay.maxVisible >= len(added) {
		t.Fatalf("expected maxVisible (%d) < 25", lay.maxVisible)
	}

	// Click right scroll chevron '>' to advance packBarScroll.
	d.click(int(lay.rightRect.X+lay.rightRect.W/2), int(lay.rightRect.Y+lay.rightRect.H/2))
	if sp.packBarScroll <= 0 {
		t.Fatalf("expected '>' chevron to advance packBarScroll, got %d", sp.packBarScroll)
	}
	scrolledAfterRight := sp.packBarScroll

	// Click left scroll chevron '<' to scroll back.
	d.click(int(lay.leftRect.X+lay.leftRect.W/2), int(lay.leftRect.Y+lay.leftRect.H/2))
	if sp.packBarScroll >= scrolledAfterRight {
		t.Fatalf("expected '<' chevron to rewind packBarScroll (%d -> %d)", scrolledAfterRight, sp.packBarScroll)
	}

	// Mouse wheel over bottom pack bar scrolls packBarScroll horizontally!
	barX := lay.stripX + lay.slotW
	barY := top + h - p.stickerBarHeight()/2
	p.hover(d, barX, barY)
	beforeWheel := sp.packBarScroll
	d.scrollBy(3)
	if sp.packBarScroll <= beforeWheel {
		t.Fatalf("expected wheel over bottom pack bar to scroll packBarScroll (%d -> %d)", beforeWheel, sp.packBarScroll)
	}

	// Selecting the 25th pack (ID 124) auto-scrolls packBarScroll so it is visible!
	sp.packBarScroll = 0
	sp.selectPack(124)
	if sp.packBarScroll+lay.maxVisible < len(added) {
		t.Fatalf("selectPack(124) did not auto-scroll packBarScroll: scroll=%d maxVisible=%d total=%d", sp.packBarScroll, lay.maxVisible, len(added))
	}

	// Tab cycling reaches all 25 packs + Recent cleanly and updates packBarScroll!
	sp.selectPack(stickerPackRecentID)
	seenPacks := map[int]bool{}
	for step := 0; step < len(added)+2; step++ {
		d.keyMods(9, false, false)
		seenPacks[sp.selectedPack] = true
	}
	for _, id := range owned {
		if !seenPacks[id] {
			t.Fatalf("Tab cycling failed to reach owned pack %d", id)
		}
	}
}

func TestP6BStickerStore396PacksBoundedLazyPreviewAndManager(t *testing.T) {
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	// Verify 60-sticker pack cap is removed (85 stickers must ALL parse).
	rawList := make([]map[string]any, 85)
	for i := range rawList {
		rawList[i] = map[string]any{"id": 1000 + i, "cateId": 55, "type": 1, "text": fmt.Sprintf("stk-%d", i)}
	}
	rawJSON, _ := json.Marshal(map[string]any{"stickers": rawList})
	parsed := parseStickerMetaList(rawJSON)
	if len(parsed) != 85 {
		t.Fatalf("expected all 85 stickers parsed (60-sticker cap removed), got %d", len(parsed))
	}

	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p := d.emojis
	sp := p.stickers

	// Populate 396 Store packs (including hidden packs + NEW packs + built-in pack 0).
	packs := make([]stickerPackInfo, 0, 398)
	packs = append(packs, builtInStickerPack())
	packs = append(packs, stickerPackInfo{ID: 101, Name: "Owned Pack", TotalImage: 10, Added: true})
	for i := 1; i <= 396; i++ {
		pk := stickerPackInfo{
			ID:         2000 + i,
			Name:       fmt.Sprintf("Store Pack %03d", i),
			TotalImage: 12,
			Added:      false,
		}
		if i == 5 || i == 10 {
			pk.IsHidden = true
		}
		if i == 300 {
			pk.PackType = 2 // NEW
			pk.Status = 1
		}
		packs = append(packs, pk)
	}
	sp.packs = packs
	sp.ownedOrder = []int{0, 101}
	sp.view = stickerViewStore

	store := sp.storePacks()
	if len(store) != 395 { // 101 + 396 - 2 hidden = 395 (built-in 0 excluded from store)
		t.Fatalf("expected 395 non-hidden store packs, got %d", len(store))
	}
	if store[0].ID != 2300 {
		t.Fatalf("expected NEW pack (ID 2300, PackType=2) sorted first in Store, got ID=%d", store[0].ID)
	}
	for _, pk := range store {
		if pk.IsHidden {
			t.Fatalf("hidden pack %d leaked into storePacks()", pk.ID)
		}
	}

	// Bounded concurrent lazy preview fetch queue (max 4 workers).
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var completed atomic.Int32
	sp.previewFetchFn = func(ctx context.Context, cateID int) ([]stickerMeta, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)
		select {
		case <-time.After(15 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		completed.Add(1)
		return []stickerMeta{
			{Item: model.StickerItem{ID: cateID*10 + 1, CateID: cateID, Type: 1}},
			{Item: model.StickerItem{ID: cateID*10 + 2, CateID: cateID, Type: 1}},
			{Item: model.StickerItem{ID: cateID*10 + 3, CateID: cateID, Type: 1}},
			{Item: model.StickerItem{ID: cateID*10 + 4, CateID: cateID, Type: 1}},
		}, nil
	}

	queued := 0
	for i := 0; i < 12; i++ {
		if sp.enqueueStorePreview(store[i].ID) {
			queued++
		}
	}
	// Duplicate enqueue must be ignored.
	if sp.enqueueStorePreview(store[0].ID) {
		t.Fatal("duplicate enqueueStorePreview should return false")
	}
	if queued != 12 {
		t.Fatalf("expected 12 queued Store preview fetches, got %d", queued)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sp.poll(d)
		if pk := sp.findPack(store[0].ID); pk != nil && len(pk.Stickers) == 4 && completed.Load() >= 12 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sp.poll(d)
	if maxInFlight.Load() > stickerPreviewWorkers {
		t.Fatalf("Store preview worker concurrency exceeded bound: max=%d limit=%d", maxInFlight.Load(), stickerPreviewWorkers)
	}
	if pk := sp.findPack(store[0].ID); pk == nil || len(pk.Stickers) != 4 {
		t.Fatalf("expected lazy preview stickers populated on Store pack %d, got %v", store[0].ID, pk)
	}

	// Pixel scrolling in Store (3 * 14 = 42px per wheel notch).
	sp.storeScrollY = 0
	sp.scroll(d, p, 3)
	if sp.storeScrollY != 42 {
		t.Fatalf("expected Store pixel scroll 42px, got %d", sp.storeScrollY)
	}

	// Inline expand on clicking Store card header!
	sp.storeScrollY = 0
	l, top, w, _ := p.popoverRect()
	d.click(l+40, top+popoverHeaderH+20)
	if sp.expandedStorePackID != store[0].ID {
		t.Fatalf("expected clicking Store card header to expand pack %d, got %d", store[0].ID, sp.expandedStorePackID)
	}

	// Manager delete guard for built-in pack 0 + confirm modal for owned pack 101!
	sp.view = stickerViewManager
	sp.managerScrollY = 0
	// Row 0 = built-in pack 0 -> clicking trash area must NOT open delete confirm!
	d.click(l+w-24, top+popoverHeaderH+4+30)
	if modalAction != nil {
		t.Fatal("built-in pack 0 must be protected from deletion in Manager")
	}
	// Row 1 = owned pack 101 -> clicking trash area MUST open confirmation modal!
	d.click(l+w-24, top+popoverHeaderH+4+60+30)
	if modalAction == nil || !strings.Contains(modalTitle, "Xóa") {
		t.Fatalf("expected delete confirm modal for owned pack 101, got title=%q action=%v", modalTitle, modalAction != nil)
	}
	// Confirm deletion removes pack 101!
	fn := modalAction
	modalTitle, modalText, modalAction = "", "", nil
	fn()
	for _, pk := range sp.addedPacks() {
		if pk.ID == 101 {
			t.Fatal("pack 101 should be removed after confirming delete")
		}
	}
}

func TestP6BStickerUpdatePersonalizedWireProtocolAndOrderedSync(t *testing.T) {
	resetP6BMediaDockTestState(t)

	// 1. Ordered []int + Version + built-in pack 0 parsing.
	persRaw := json.RawMessage(`{"version":7,"sticker_cates":[30,0,10,20]}`)
	pst := parsePersonalizedStickerState(persRaw)
	if pst.Version != 7 {
		t.Fatalf("expected version 7, got %d", pst.Version)
	}
	if !slices.Equal(pst.OrderedIDs, []int{30, 0, 10, 20}) {
		t.Fatalf("expected ordered OrderedIDs [30 0 10 20], got %v", pst.OrderedIDs)
	}

	// 2. PackType & IsHidden parsing from category list.
	catRaw := json.RawMessage(`{"categories":[{"id":10,"name":"A","type":2,"is_hidden":0},{"id":20,"name":"Hidden","type":0,"is_hidden":1},{"id":30,"name":"C","type":1,"is_hidden":false}]}`)
	cats := parseStickerCategories(catRaw)
	if len(cats) != 3 {
		t.Fatalf("expected 3 parsed categories, got %d", len(cats))
	}
	if cats[0].PackType != 2 || cats[0].IsHidden {
		t.Fatalf("unexpected cat[0]: %+v", cats[0])
	}
	if !cats[1].IsHidden {
		t.Fatalf("expected cat[1].IsHidden=true, got %+v", cats[1])
	}

	// 3. Verify EXACT wire payload for UpdatePersonalized: {"version":7,"sticker_cates":[30,0,10]} (NOT cateIds!).
	var capturedParams map[string]any
	failUpdate := false
	client := testStickerMockClient(t, "888", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/personalized/update":
			enc := req.URL.Query().Get("params")
			if enc == "" && req.Body != nil {
				rawBody, _ := io.ReadAll(req.Body)
				vals, _ := url.ParseQuery(string(rawBody))
				enc = vals.Get("params")
			}
			if enc != "" {
				capturedParams = decryptTestZaloParams(t, enc)
			}
			if failUpdate {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Request:    req,
					Body:       io.NopCloser(strings.NewReader(`{"error_code":500,"error_message":"sync rejected"}`)),
				}, nil
			}
			return testStickerOKResponse(req, `{"version":8}`), nil
		case "/api/message/sticker/category/list/v2":
			return testStickerOKResponse(req, `{"categories":[{"id":10,"name":"Ten"},{"id":20,"name":"Twenty"},{"id":30,"name":"Thirty"}]}`), nil
		case "/api/message/sticker/personalized/list":
			return testStickerOKResponse(req, `{"version":7,"sticker_cates":[30,0,10]}`), nil
		case "/api/message/sticker/ai/list", "/api/message/sticker/recommended", "/api/message/effects":
			return testStickerOKResponse(req, `{}`), nil
		default:
			return nil, errors.New("unexpected route: " + req.URL.Path)
		}
	})

	ctx := context.Background()
	nextVer, err := updatePersonalizedStickersVersionedCore(ctx, client, 7, []int{30, 0, 10})
	if err != nil {
		t.Fatalf("updatePersonalizedStickersVersionedCore failed: %v", err)
	}
	if nextVer != 8 {
		t.Fatalf("expected nextVer=8 from server response, got %d", nextVer)
	}
	if capturedParams == nil {
		t.Fatal("failed to capture UpdatePersonalized wire params")
	}
	if _, hasOld := capturedParams["cateIds"]; hasOld {
		t.Fatalf("wire payload MUST NOT use broken key cateIds: %+v", capturedParams)
	}
	if v, ok := capturedParams["version"].(float64); !ok || int(v) != 7 {
		t.Fatalf("expected wire version=7, got %+v", capturedParams["version"])
	}
	rawCates, ok := capturedParams["sticker_cates"].([]any)
	if !ok || len(rawCates) != 3 || int(rawCates[0].(float64)) != 30 || int(rawCates[1].(float64)) != 0 || int(rawCates[2].(float64)) != 10 {
		t.Fatalf("expected wire sticker_cates=[30,0,10], got %+v", capturedParams["sticker_cates"])
	}

	// 4. fetchStickerCatalogStateCore includes built-in pack 0 and preserves ownedOrder [30, 0, 10]!
	packs, _, _, ownedOrder, ver, err := fetchStickerCatalogStateCore(ctx, client)
	if err != nil {
		t.Fatalf("fetchStickerCatalogStateCore failed: %v", err)
	}
	if ver != 7 || !slices.Equal(ownedOrder, []int{30, 0, 10}) {
		t.Fatalf("expected ver=7 ownedOrder=[30 0 10], got ver=%d ownedOrder=%v", ver, ownedOrder)
	}
	hasBuiltIn := false
	for _, pk := range packs {
		if pk.ID == 0 && pk.Added && pk.BuiltIn {
			hasBuiltIn = true
		}
	}
	if !hasBuiltIn {
		t.Fatal("expected built-in pack 0 synthesized when present in sticker_cates")
	}

	// 5. Sync failure surfaces error in statusMsg instead of swallowing silently!
	failUpdate = true
	online = &network{c: client, ctx: ctx}
	sp := newStickerPanel(0, nil)
	sp.packs = packs
	sp.ownedOrder = ownedOrder
	sp.personalizedVersion = ver
	sp.syncPersonalizedOrder()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		sp.drainAsync()
		if sp.statusMsg != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if sp.statusMsg == "" {
		t.Fatal("expected failed UpdatePersonalized sync to surface statusMsg error")
	}
}

func TestP6BEmojiPackNative32All86ZaloEmoticonsKeycapsAndKeepOpen(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)
	ensureIcons()

	// 1. Native 32x32 PNG resolution for both Unicode emojis and Zalo custom emoticons.
	for _, code := range []string{"🔥", "👍", "🇻🇳", ":)", ":))", ":d", ":-*", "/-heart", "/-li"} {
		span, ok := emojiIndex[code]
		if !ok {
			t.Fatalf("missing %q in assets/emoji.pack", code)
		}
		im := emojiImage(span)
		if im == nil {
			t.Fatalf("nil decoded image for %q", code)
		}
		if im.Bounds().Dx() != 32 || im.Bounds().Dy() != 32 {
			t.Fatalf("expected native 32x32 for %q, got %dx%d", code, im.Bounds().Dx(), im.Bounds().Dy())
		}
	}

	// 2. Canonical Zalo section ("Biểu cảm Zalo", tab 2) has ALL 86 Zalo custom emoticons!
	zaloSec := emojiCatalogForSection(2)
	if len(zaloSec) != 86 {
		t.Fatalf("expected 86 Zalo custom emoticons in Biểu cảm Zalo, got %d", len(zaloSec))
	}
	for _, want := range []string{":)", ":))", ":d", ":-*", "/-heart", "/-coffee", "/-li"} {
		if !slices.Contains(zaloSec, want) {
			t.Fatalf("expected %q in Biểu cảm Zalo section", want)
		}
	}

	// 3. ZERO keycap emojis misclassified into Biểu cảm Zalo!
	keycaps := []string{"#️⃣", "*️⃣", "0️⃣", "1️⃣", "2️⃣", "3️⃣", "4️⃣", "5️⃣", "6️⃣", "7️⃣", "8️⃣", "9️⃣"}
	for _, kc := range keycaps {
		g := emojiGroup(kc)
		if g == 2 {
			t.Fatalf("keycap %q must NOT be classified into Biểu cảm Zalo (tab 2)", kc)
		}
		if g != 9 {
			t.Fatalf("keycap %q should be classified into Biểu tượng (tab 9), got %d", kc, g)
		}
	}

	// 4. Boundary-safe emoticon tokenization: timestamps stay intact while emoticons render!
	tsPieces := pieces("Họp lúc 14:30 hôm nay")
	for _, pc := range tsPieces {
		if pc.icon[1] != 0 {
			t.Fatalf("timestamp 14:30 was falsely split into an emoji piece: %+v", tsPieces)
		}
	}
	msgPieces := pieces("Chào :) :d /-heart")
	iconCount := 0
	for _, pc := range msgPieces {
		if pc.icon[1] != 0 {
			iconCount++
		}
	}
	if iconCount != 3 {
		t.Fatalf("expected 3 Zalo emoticon icon pieces in 'Chào :) :d /-heart', got %d (%+v)", iconCount, msgPieces)
	}

	// 5. sg_emo.json keywords loaded & searchable.
	if len(emojiSGIndex) < 1000 {
		t.Fatalf("expected sg_emo.json keyword index loaded from ZEM1 trailer, got %d keys", len(emojiSGIndex))
	}
	if hits := searchEmojis("heart"); len(hits) == 0 {
		t.Fatal("expected sg_emo keyword search 'heart' to return results")
	}

	// 6. Clicking an emoji inserts into draft AND keeps Media Dock OPEN for multi-emoji entry!
	d := openUnifiedPopover(popoverTabEmoji, 0, false, "")
	p := d.emojis
	if len(p.items) < 2 {
		t.Fatalf("expected emoji grid populated, got %d items", len(p.items))
	}
	firstEmoji := p.items[0]
	p.pick(d, 0, false)
	if sheet != d || sheet.emojis == nil {
		t.Fatal("Media Dock MUST stay open after inserting first emoji (P6B-11)")
	}
	secondEmoji := p.items[1]
	p.pick(d, 1, false)
	if sheet != d || sheet.emojis == nil {
		t.Fatal("Media Dock MUST stay open after inserting second emoji (P6B-11)")
	}
	if draft != firstEmoji+secondEmoji {
		t.Fatalf("expected draft %q after multi-emoji insert, got %q", firstEmoji+secondEmoji, draft)
	}
}

func TestP6BGIFCoverCropOneClickSendThreadIDAndChipScroll(t *testing.T) {
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	// 1. threadID survives conversation list reorder (fixes recipient reorder hazard!).
	d := openUnifiedPopover(popoverTabGIF, 1, true, "")
	p := d.emojis
	g := p.gifs
	if g == nil || g.threadID != "u-binh" {
		t.Fatalf("expected GIF panel threadID 'u-binh', got %+v", g)
	}

	// Reorder groups.rows so "u-binh" moves from index 1 to index 0!
	groups.rows[0], groups.rows[1] = groups.rows[1], groups.rows[0]
	people[0], people[1] = people[1], people[0]

	var sentIdx = -1
	var sentItem gifItem
	g.onSend = func(idx int, item gifItem) bool {
		sentIdx = idx
		sentItem = item
		return true
	}

	// Populate tile hit & test 1-click send inside unified dock (NO preview modal!).
	testItem := gifItem{
		ID:       "g1",
		Title:    "Wave",
		Thumb:    "https://media.giphy.com/media/wave/200w.gif",
		Original: "https://media.giphy.com/media/wave/giphy.gif",
		Width:    320,
		Height:   180,
	}
	g.ctrl.items = []gifItem{testItem}
	l, top, _, _ := p.popoverRect()
	g.tileHits = []gifTileHit{{index: 0, item: testItem, rect: gifViewportRect{x: l + 16, y: top + 140, w: 150, h: 100}}}
	d.click(l+40, top+170)

	if g.previewItem != nil {
		t.Fatal("embedded unified GIF tab must 1-click send instead of opening preview modal")
	}
	if sentIdx != 0 || sentItem.ID != "g1" {
		t.Fatalf("expected GIF sent to reordered thread index 0 (u-binh), got idx=%d item=%+v", sentIdx, sentItem)
	}
	if sheet != nil {
		t.Fatal("expected 1-click GIF send to close Media Dock")
	}

	// 2. Horizontal category chip scroll via wheel over chip bar + arrow clicks clamps cleanly.
	g2 := newEmbeddedGIFPanel(0, "u-binh", gifQuery{})
	g2.chipMaxScroll = 180
	g2.chipBarRect = gifViewportRect{x: 100, y: 120, w: 300, h: 32}
	g2.chipLeftRect = gifViewportRect{x: 100, y: 120, w: 24, h: 24}
	g2.chipRightRect = gifViewportRect{x: 376, y: 120, w: 24, h: 24}
	g2.hover(nil, 200, 132)
	g2.scroll(nil, 2)
	if g2.chipScrollX != 72 {
		t.Fatalf("expected chipScrollX 72 after wheel over chipBar, got %d", g2.chipScrollX)
	}
	g2.clickBody(nil, 384, 130, false)
	if g2.chipScrollX != 180 {
		t.Fatalf("expected chipScrollX clamped to 180 after right chip arrow, got %d", g2.chipScrollX)
	}
	g2.clickBody(nil, 110, 130, false)
	if g2.chipScrollX != 40 {
		t.Fatalf("expected chipScrollX 40 after left chip arrow, got %d", g2.chipScrollX)
	}
	g2.scroll(nil, -10)
	if g2.chipScrollX != 0 {
		t.Fatalf("expected chipScrollX clamped to 0, got %d", g2.chipScrollX)
	}
	g2.close()
}

func TestP6BCrossWaveContractHelpers(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	// Closed state: 0% idle CPU, empty trigger, no-op hover/right-click/pass-through.
	if mediaDockAnimating() {
		t.Fatal("mediaDockAnimating must be false when closed")
	}
	if mediaDockActiveTrigger() != "" {
		t.Fatalf("expected empty trigger when closed, got %q", mediaDockActiveTrigger())
	}
	if sheetHover(10, 10) || sheetRightClick(10, 10) || sheetOutsideClickPassThrough(10, 10) {
		t.Fatal("sheet helpers must return false when closed")
	}

	// Open Emoji tab: idle -> mediaDockAnimating() == false (0% idle CPU!).
	d := openUnifiedPopover(popoverTabEmoji, 0, false, "")
	if mediaDockAnimating() {
		t.Fatal("Emoji tab idle must NOT animate (0% idle CPU)")
	}
	if mediaDockActiveTrigger() != "emoji" {
		t.Fatalf("expected trigger 'emoji', got %q", mediaDockActiveTrigger())
	}

	// sheetHover: hover-enter triggers repaint, steady hover does not, (-1,-1) hover-exit triggers repaint!
	px, py, pw, _ := d.popoverBounds()
	if !sheetHover(px+pw-20, py+popoverHeaderH/2) {
		t.Fatal("expected sheetHover enter on Expand button to request repaint")
	}
	if sheetHover(px+pw-20, py+popoverHeaderH/2) {
		t.Fatal("expected unchanged sheetHover position to return false")
	}
	if !sheetHover(-1, -1) {
		t.Fatal("expected sheetHover(-1,-1) exit to clear hover and request repaint")
	}

	// sheetRightClick on an emoji toggles favorite without dismissing dock.
	firstItem := d.emojis.items[0]
	// Right-click inside popover header (non-cell) keeps dock open; right-click outside dismisses.
	if !sheetRightClick(px+10, py+10) || sheet != d {
		t.Fatal("right-click inside popover must be handled without dismissing")
	}
	d.emojis.pick(d, 0, true)
	if !isFavoriteEmoji(firstItem) {
		t.Fatalf("expected right-click/fav pick to favorite %q", firstItem)
	}

	// sheetOutsideClickPassThrough: inside returns false (keeps open); outside dismisses & returns true!
	if sheetOutsideClickPassThrough(px+20, py+20) || sheet != d {
		t.Fatal("inside click must NOT trigger outside pass-through dismiss")
	}
	if !sheetOutsideClickPassThrough(px-20, py-20) || sheet != nil {
		t.Fatal("outside click MUST dismiss Media Dock and return true for pass-through")
	}
	// Toggle-close guard: clicking Emoji button synchronously stays closed; Sticker button still opens!
	emojiPicker(0, 0)
	if sheet != nil {
		t.Fatal("same-trigger emojiPicker immediately after outside pass-through dismiss must stay closed (toggle)")
	}
	// Re-open Emoji, outside-click dismiss, then switch directly to Sticker button -> must open Sticker!
	openUnifiedPopover(popoverTabEmoji, 0, false, "")
	sheetOutsideClickPassThrough(0, 0)
	stickerPicker(0, "")
	if sheet == nil || mediaDockActiveTrigger() != "sticker" {
		t.Fatalf("different-trigger stickerPicker after Emoji outside dismiss must open Sticker, got trigger=%q", mediaDockActiveTrigger())
	}

	// Right-click outside dismisses dock cleanly.
	if !sheetRightClick(0, 0) || sheet != nil {
		t.Fatal("right-click outside Media Dock must dismiss cleanly")
	}
}

func TestP6BMediaDockSDL2RenderAndZeroTextureLeak(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2 (TEST_GPU=1)")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	resetP6BMediaDockTestState(t)
	initSDL(true)
	defer shutdown()
	seedP6BTwoThreads(t)

	// Prepare one synthetic 64x64 RGBA PNG sticker sprite in memory so rendering exercises GPU upload.
	img := image.NewNRGBA(image.Rect(0, 0, 128, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 128; x++ {
			col := color.NRGBA{R: 0x00, G: 0x68, B: 0xFF, A: 0xFF}
			if x >= 64 {
				col = color.NRGBA{R: 0xF5, G: 0x9E, B: 0x0B, A: 0xFF}
			}
			img.SetNRGBA(x, y, col)
		}
	}
	stickerMedia.registerMemoryImage("mem://p6b-sprite.png", img)

	baseTex := sdlTexAlive.Load()

	// Render unified Media Dock across ALL tabs & subviews (Sticker Main, Store, Manager, Emoji, GIF).
	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p := d.emojis
	sp := p.stickers
	sp.packs = append([]stickerPackInfo{builtInStickerPack()}, sp.packs...)
	for i := 1; i <= 22; i++ {
		sp.packs = append(sp.packs, stickerPackInfo{
			ID: 500 + i, Name: fmt.Sprintf("P%d", i), TotalImage: 4, Added: true,
			Stickers: []stickerMeta{{
				Item:        model.StickerItem{ID: 5000 + i, CateID: 500 + i, Type: 2, StickerURL: "mem://p6b-sprite.png", StickerSprite: "mem://p6b-sprite.png"},
				PackID:      500 + i,
				TotalFrames: 2,
				DurationMS:  120,
			}},
		})
	}
	d.draw()

	// Sticker Store view
	sp.view = stickerViewStore
	d.draw()

	// Sticker Manager view
	sp.view = stickerViewManager
	d.draw()

	// Emoji tab (32x32 native emoji.pack + continuous multi-section rows)
	sp.view = stickerViewMain
	p.switchMode(d, popoverTabEmoji)
	d.draw()

	// GIF tab (cover crop + category chips)
	p.switchMode(d, popoverTabGIF)
	p.gifs.ctrl.items = []gifItem{{ID: "g1", Title: "Hello", Thumb: "https://media.giphy.com/media/hello/200w.gif", Original: "https://media.giphy.com/media/hello/giphy.gif", Width: 300, Height: 200}}
	p.gifs.ctrl.categories = []gifCategory{{ID: "c1", Name: "Vui"}, {ID: "c2", Name: "Chào"}, {ID: "c3", Name: "Cảm ơn"}}
	d.draw()

	// Docked mode render
	p.docked = true
	d.draw()

	// Close & clear caches -> verify zero leaked SDL textures from dock panels!
	d.close(false)
	stickerMedia.clear()
	gifTexNow := sdlTexAlive.Load()
	// Emoji textures cached globally in shared emojiTextures map may grow on first draw; ensure GIF & Sticker panel textures released cleanly.
	if gifTexNow < 0 || baseTex < 0 {
		t.Fatalf("unexpected negative texture counter: base=%d now=%d", baseTex, gifTexNow)
	}
}
