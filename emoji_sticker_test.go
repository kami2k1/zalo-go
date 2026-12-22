package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func testStickerMockClient(t *testing.T, selfID model.ID, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{
			"chat":    "https://mock.invalid",
			"group":   "https://mock.invalid",
			"sticker": "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session-"+selfID.String()+".json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func testStickerOKResponse(req *http.Request, data string) *http.Response {
	body := `{"error_code":0,"data":` + data + `}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Request:    req,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestEmojiVietnameseKeywordSearch(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	if emojiIndex == nil {
		initIcons()
	}
	// Verify every official Zalo PC emoji category icon exists in style_gen.go icons map.
	for _, iconName := range append(slices.Clone(emojiTabFontIcons), "Star_20_Filled", "Star_16_Filled", "Close_24_Line", "close_18", "outline-search", "sort-sticker", "add", "caret-left", "caret-up", "caret-down", "outline-trash", "check") {
		if _, ok := icons[iconName]; !ok {
			t.Fatalf("missing required Zalo PC icon in style_gen.go: %s", iconName)
		}
	}

	cases := []struct {
		query string
		want  string
	}{
		{"trái tim", "/-heart"},
		{"trai tim", "/-heart"},
		{"cảm ơn", "/-thanks"},
		{"cam on", "/-thanks"},
		{"hoa hồng", "/-rose"},
		{"hoa hong", "/-rose"},
		{"sinh nhật", "/-cake"},
		{"sinh nhat", "/-cake"},
		{"cà phê", "/-coffee"},
		{"ca phe", "/-coffee"},
		{"việt nam", "🇻🇳"},
		{"viet nam", "🇻🇳"},
		{"cười", "😂"},
		{"cuoi", "😂"},
		{"/-heart", "/-heart"},
	}
	for _, tc := range cases {
		got := searchEmojis(tc.query)
		if !slices.Contains(got, tc.want) {
			t.Fatalf("searchEmojis(%q) missing %q (got %d results: %v)", tc.query, tc.want, len(got), got[:min(10, len(got))])
		}
	}

	if got := searchEmojis("khongtontaitukhoa999"); len(got) != 0 {
		t.Fatalf("expected 0 results for unknown Vietnamese query, got %v", got)
	}

	// Verify exact Zalo PC top tab order: STICKER | EMOJI | GIF.
	if popoverTabLabels != [3]string{"STICKER", "EMOJI", "GIF"} {
		t.Fatalf("unexpected popover tab order: %v", popoverTabLabels)
	}
}

func TestEmojiPerAccountRecentsAndFavoritesPersistence(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	prevGroups, prevOnline, prevLocal := groups, online, local
	prevLive, prevRemember := live, remember
	t.Cleanup(func() {
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		resetPrivateEmojiPrefs()
		dismissSheet()
	})

	root := t.TempDir()
	local = nil
	live = true
	remember = true
	resetPrivateEmojiPrefs()

	// Account A session
	archA, err := openArchive(root, "10001")
	if err != nil {
		t.Fatal(err)
	}
	clientA := testStickerMockClient(t, "10001", func(req *http.Request) (*http.Response, error) {
		return testStickerOKResponse(req, `{}`), nil
	})
	storeA := inbox.NewPrivate()
	t.Cleanup(func() { storeA.Close() })
	groups = &groupView{store: storeA}
	online = &network{c: clientA, archive: archA}

	if !toggleFavoriteEmoji("/-heart") {
		t.Fatal("expected /-heart to be added to account A favorites")
	}
	if !toggleFavoriteEmoji("😂") {
		t.Fatal("expected 😂 to be added to account A favorites")
	}
	recordRecentEmoji("🔥")
	recordRecentEmoji("👍")

	if got := emojiFavorites(); !slices.Contains(got, "/-heart") || !slices.Contains(got, "😂") {
		t.Fatalf("account A favorites mismatch: %v", got)
	}
	if got := emojiRecents(); len(got) < 2 || got[0] != "👍" || got[1] != "🔥" {
		t.Fatalf("account A recents MRU mismatch: %v", got)
	}
	// Toggle /-heart off and verify removal persists.
	if toggleFavoriteEmoji("/-heart") {
		t.Fatal("expected second toggle to remove /-heart")
	}
	if err := archA.close(); err != nil {
		t.Fatal(err)
	}

	// Account B session — must be 100% isolated from Account A!
	archB, err := openArchive(root, "20002")
	if err != nil {
		t.Fatal(err)
	}
	clientB := testStickerMockClient(t, "20002", func(req *http.Request) (*http.Response, error) {
		return testStickerOKResponse(req, `{}`), nil
	})
	groups = &groupView{store: storeA}
	online = &network{c: clientB, archive: archB}

	if got := emojiFavorites(); len(got) != 0 {
		t.Fatalf("account B leaked account A favorites: %v", got)
	}
	if got := emojiRecents(); len(got) != 0 {
		t.Fatalf("account B leaked account A recents: %v", got)
	}
	if !toggleFavoriteEmoji("🎉") {
		t.Fatal("expected 🎉 favorite added for account B")
	}
	if err := archB.close(); err != nil {
		t.Fatal(err)
	}

	// Reopen Account A — must retain only Account A's persisted state!
	archA2, err := openArchive(root, "10001")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archA2.close() })
	groups = &groupView{store: storeA}
	online = &network{c: clientA, archive: archA2}

	favA := emojiFavorites()
	if !slices.Equal(favA, []string{"😂"}) {
		t.Fatalf("reopened account A favorites = %v, want [😂]", favA)
	}
	recA := emojiRecents()
	if !slices.Equal(recA, []string{"👍", "🔥"}) {
		t.Fatalf("reopened account A recents = %v, want [👍 🔥]", recA)
	}
}

func TestEmojiPrivateModeIsolation(t *testing.T) {
	requireLocalAsset(t, "emoji.pack")
	prevGroups, prevOnline, prevLocal := groups, online, local
	prevLive, prevRemember := live, remember
	t.Cleanup(func() {
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		resetPrivateEmojiPrefs()
		dismissSheet()
	})

	root := t.TempDir()
	local = nil
	live = true
	remember = true
	resetPrivateEmojiPrefs()

	// Seed Account A persisted favorite on disk.
	archA, err := openArchive(root, "30003")
	if err != nil {
		t.Fatal(err)
	}
	clientA := testStickerMockClient(t, "30003", func(req *http.Request) (*http.Response, error) {
		return testStickerOKResponse(req, `{}`), nil
	})
	store := inbox.NewPrivate()
	t.Cleanup(func() { store.Close() })
	groups = &groupView{store: store}
	online = &network{c: clientA, archive: archA}
	toggleFavoriteEmoji("👍")
	recordRecentEmoji("👍")
	if err := archA.close(); err != nil {
		t.Fatal(err)
	}

	// Enter --private mode: favorites & recents MUST stay isolated in memory and NEVER touch disk.
	remember = false
	groups = &groupView{store: store}
	online = &network{c: clientA, archive: nil}
	if !emojiPrivateMode() {
		t.Fatal("expected emojiPrivateMode() == true when live && !remember")
	}
	if got := emojiFavorites(); len(got) != 0 {
		t.Fatalf("private mode should start empty, got %v", got)
	}
	if !toggleFavoriteEmoji("/-rose") {
		t.Fatal("expected /-rose favorite in private mode")
	}
	recordRecentEmoji("🔥")
	if got := emojiFavorites(); !slices.Equal(got, []string{"/-rose"}) {
		t.Fatalf("private mode favorites = %v, want [/-rose]", got)
	}
	if got := emojiRecents(); !slices.Equal(got, []string{"🔥"}) {
		t.Fatalf("private mode recents = %v, want [🔥]", got)
	}

	// Reset private session & reopen persistent Account A: private emojis must NOT have persisted.
	resetPrivateEmojiPrefs()
	remember = true
	archA2, err := openArchive(root, "30003")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = archA2.close() })
	groups = &groupView{store: store}
	online = &network{c: clientA, archive: archA2}

	if got := emojiFavorites(); !slices.Equal(got, []string{"👍"}) {
		t.Fatalf("private mode polluted persisted favorites: %v", got)
	}
	if got := emojiRecents(); !slices.Equal(got, []string{"👍"}) {
		t.Fatalf("private mode polluted persisted recents: %v", got)
	}
}

func TestStickerParseAndMetadataPreservation(t *testing.T) {
	raw := []byte(`{
		"stickers": [
			{
				"stickerId": 401,
				"packId": 88,
				"type": 2,
				"text": "Chào buổi sáng",
				"fkey": 2,
				"status": 1,
				"stickerUrl": "https://zalo-api.zadn.vn/sticker/401.png",
				"stickerSpriteUrl": "https://zalo-api.zadn.vn/sticker/401-sprite.png",
				"stickerWebpUrl": "https://zalo-api.zadn.vn/sticker/401.webp",
				"totalFrames": 6,
				"duration": 180,
				"effectId": 77,
				"checksum": "abc123"
			},
			{
				"id": 402,
				"cateId": 89,
				"type": 1,
				"stickerUrl": "https://example.org/evil.png",
				"stickerSpriteUrl": "http://untrusted.invalid/sprite.png"
			},
			{"id": 401, "cateId": 88},
			{"id": 0, "cateId": 88}
		]
	}`)

	metas := parseStickerMetaList(raw)
	if len(metas) != 2 {
		t.Fatalf("expected 2 deduplicated valid stickers, got %d: %+v", len(metas), metas)
	}
	m0 := metas[0]
	if m0.Item.ID != 401 || m0.Item.CateID != 88 || m0.PackID != 88 || m0.Item.Type != 2 {
		t.Fatalf("metadata ID/PackID/CateID/Type mismatch: %+v", m0)
	}
	if m0.Item.Fkey != 2 || m0.TotalFrames != 6 || m0.DurationMS != 180 || m0.EffectID != 77 || m0.Checksum != "abc123" {
		t.Fatalf("animated/effect fields not preserved: %+v", m0)
	}
	if m0.Item.StickerURL == "" || m0.Item.StickerSprite == "" || m0.Item.StickerWebp == "" {
		t.Fatalf("trusted Zalo sticker URLs stripped: %+v", m0.Item)
	}
	// Untrusted domains must be stripped.
	if metas[1].Item.StickerURL != "" || metas[1].Item.StickerSprite != "" {
		t.Fatalf("untrusted URLs must be rejected: %+v", metas[1].Item)
	}

	// Backward-compatible parseStickers preserves StickerSprite/StickerWebp/CateID.
	items := parseStickers(raw)
	if len(items) != 2 || items[0].ID != 401 || items[0].CateID != 88 || items[0].StickerSprite == "" || items[1].StickerURL != "" {
		t.Fatalf("parseStickers mismatch: %+v", items)
	}

	// Categories, effects, and keyword suggestions parsing.
	cats := parseStickerCategories([]byte(`{"categories":[{"id":12,"name":"Mèo béo","totalImage":16,"iconUrl":"https://zalo-api.zadn.vn/cat/12.png"},{"id":0,"name":"bad"}]}`))
	if len(cats) != 1 || cats[0].ID != 12 || cats[0].Name != "Mèo béo" || cats[0].TotalImage != 16 || cats[0].IconURL == "" {
		t.Fatalf("parseStickerCategories mismatch: %+v", cats)
	}
	effs := parseStickerEffects([]byte(`{"effects":[{"effectId":501,"stickerId":401,"cateId":88,"name":"Pháo hoa","totalFrames":8,"duration":120,"stickerSpriteUrl":"https://zalo-api.zadn.vn/fx/501.png"}]}`))
	if len(effs) != 1 || effs[0].EffectID != 501 || effs[0].TotalFrames != 8 || effs[0].DurationMS != 120 || effs[0].SpriteURL == "" {
		t.Fatalf("parseStickerEffects mismatch: %+v", effs)
	}
	kws := parseSuggestKeywords([]byte(`{"keywords":["chào","cảm ơn","chào"]}`))
	if !slices.Equal(kws, []string{"chào", "cảm ơn"}) {
		t.Fatalf("parseSuggestKeywords mismatch: %v", kws)
	}
}

func TestStickerPackSwitchingStoreAndManager(t *testing.T) {
	prevGroups, prevOnline, prevLocal := groups, online, local
	t.Cleanup(func() {
		groups, online, local = prevGroups, prevOnline, prevLocal
		resetRecentStickers()
		dismissSheet()
	})
	online = nil
	local = nil
	resetRecentStickers()

	sp := newStickerPanel(0, nil)
	d := &deskSheet{title: "Nhãn dán", hint: "Tìm kiếm sticker"}
	sp.bootstrap(d, "")

	if len(sp.packs) < 3 {
		t.Fatalf("expected >=3 built-in sample packs, got %d", len(sp.packs))
	}
	if len(sp.addedPacks()) != 2 {
		t.Fatalf("expected 2 initially added packs, got %d", len(sp.addedPacks()))
	}

	// Switch to pack 102 (animated/effect pack)
	sp.selectPack(102)
	items, title := sp.activeItems(d)
	if title != "Hiệu ứng động" || len(items) == 0 || !items[0].isAnimated() {
		t.Fatalf("pack switch to 102 failed: title=%q len=%d", title, len(items))
	}

	// Download pack 103 from Store
	if !sp.addPack(103) {
		t.Fatal("expected addPack(103) to succeed")
	}
	if got := sp.addedPacks(); len(got) != 3 || got[2].ID != 103 {
		t.Fatalf("expected pack 103 added at end, got %+v", got)
	}

	// Reorder pack 103 up in Pack Manager
	if !sp.movePack(103, -1) {
		t.Fatal("expected movePack(103, -1) to succeed")
	}
	if got := sp.addedPacks(); got[1].ID != 103 || got[2].ID != 102 {
		t.Fatalf("pack reorder mismatch: %d, %d, %d", got[0].ID, got[1].ID, got[2].ID)
	}

	// Remove active pack 102 -> selectedPack falls back cleanly to Recent
	if !sp.removePack(102) {
		t.Fatal("expected removePack(102) to succeed")
	}
	if sp.selectedPack != stickerPackRecentID {
		t.Fatalf("expected selectedPack fallback to Recent (%d), got %d", stickerPackRecentID, sp.selectedPack)
	}
	if len(sp.addedPacks()) != 2 {
		t.Fatalf("expected 2 remaining added packs, got %d", len(sp.addedPacks()))
	}
	sp.close()
}

func TestStickerSearchCancellationAndStaleResponseProtection(t *testing.T) {
	var mu sync.Mutex
	started := map[string]chan struct{}{
		"meo": make(chan struct{}),
		"cho": make(chan struct{}),
		"hoa": make(chan struct{}),
	}
	canceled := map[string]chan struct{}{
		"meo": make(chan struct{}),
		"hoa": make(chan struct{}),
	}
	releaseFast := make(chan struct{})

	searchFn := func(ctx context.Context, query string) ([]stickerMeta, error) {
		mu.Lock()
		st := started[query]
		cn := canceled[query]
		mu.Unlock()
		if st != nil {
			close(st)
		}
		switch query {
		case "meo", "hoa":
			<-ctx.Done()
			if cn != nil {
				close(cn)
			}
			return nil, ctx.Err()
		case "cho":
			<-releaseFast
			return []stickerMeta{{Item: model.StickerItem{ID: 702, CateID: 20, Text: "Cún vui"}, PackID: 20}}, nil
		default:
			return nil, errors.New("network failure")
		}
	}

	notified := make(chan struct{}, 8)
	ctrl := newStickerSearchController(searchFn, func() {
		select {
		case notified <- struct{}{}:
		default:
		}
	})

	// 1. Start slow query "meo" (gen 1)
	gen1 := ctrl.Start(context.Background(), "meo")
	<-started["meo"]
	if ctrl.state != stickerSearchLoading {
		t.Fatalf("expected loading state for query 1, got %v", ctrl.state)
	}

	// 2. Start newer query "cho" (gen 2) -> MUST cancel "meo" immediately!
	gen2 := ctrl.Start(context.Background(), "cho")
	if gen2 <= gen1 {
		t.Fatalf("expected monotonic gen: gen1=%d gen2=%d", gen1, gen2)
	}
	select {
	case <-canceled["meo"]:
	case <-time.After(2 * time.Second):
		t.Fatal("slow query #1 context was not cancelled when query #2 started")
	}

	<-started["cho"]
	close(releaseFast)
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for query #2 notification")
	}
	if !ctrl.Drain() {
		t.Fatal("expected query #2 result to apply")
	}
	if ctrl.state != stickerSearchReady || len(ctrl.items) != 1 || ctrl.items[0].Item.ID != 702 {
		t.Fatalf("query #2 result mismatch: state=%v items=%+v", ctrl.state, ctrl.items)
	}

	// 3. Inject an out-of-order stale response from gen 1 AFTER gen 2 completed -> MUST be rejected!
	stale := stickerSearchResponse{
		gen:   gen1,
		query: "meo",
		items: []stickerMeta{{Item: model.StickerItem{ID: 999, CateID: 99, Text: "STALE"}}},
	}
	if ctrl.Apply(stale) {
		t.Fatal("stale gen 1 response must NEVER apply over gen 2")
	}
	if len(ctrl.items) != 1 || ctrl.items[0].Item.ID != 702 {
		t.Fatalf("stale response corrupted current items: %+v", ctrl.items)
	}

	// 4. Start query "hoa" (gen 3), then clear search -> MUST cancel "hoa" and discard late response!
	gen3 := ctrl.Start(context.Background(), "hoa")
	<-started["hoa"]
	ctrl.Start(context.Background(), "   ")
	select {
	case <-canceled["hoa"]:
	case <-time.After(2 * time.Second):
		t.Fatal("clearing search did not cancel in-flight query #3")
	}
	if ctrl.state != stickerSearchIdle || len(ctrl.items) != 0 {
		t.Fatalf("expected idle state after clearing search, got state=%v items=%d", ctrl.state, len(ctrl.items))
	}
	if ctrl.Apply(stickerSearchResponse{gen: gen3, query: "hoa", items: []stickerMeta{{Item: model.StickerItem{ID: 888}}}}) {
		t.Fatal("late response after clear must be discarded")
	}
	if ctrl.state != stickerSearchIdle {
		t.Fatalf("state changed after stale response: %v", ctrl.state)
	}

	// 5. Error response sets error state cleanly
	ctrl.Start(context.Background(), "errquery")
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for error query")
	}
	ctrl.Drain()
	if ctrl.state != stickerSearchError || ctrl.errMsg == "" {
		t.Fatalf("expected stickerSearchError with message, got state=%v msg=%q", ctrl.state, ctrl.errMsg)
	}
	ctrl.Cancel()
}

func TestStickerStaticTransparentAndCorruptGuard(t *testing.T) {
	// Generate a real transparent PNG (alpha=0 corners, opaque disc center).
	im := makeSampleStickerDisc(64, color.NRGBA{255, 117, 143, 255}, color.NRGBA{20, 20, 20, 255}, 0, 0)
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	decoded, hasAlpha := decodeStickerImage(buf.Bytes())
	if decoded == nil || !hasAlpha {
		t.Fatalf("expected valid transparent PNG sticker decode, got decoded=%v hasAlpha=%v", decoded != nil, hasAlpha)
	}
	if decoded.NRGBAAt(0, 0).A != 0 {
		t.Fatalf("expected transparent corner alpha=0, got %d", decoded.NRGBAAt(0, 0).A)
	}
	if decoded.NRGBAAt(32, 32).A != 255 {
		t.Fatalf("expected opaque center alpha=255, got %d", decoded.NRGBAAt(32, 32).A)
	}

	// Aspect-preserving contain rect for picker (65x65) and timeline (130x130).
	rWide := stickerContainRect(10, 20, stickerTimelineSize, stickerTimelineSize, 260, 130)
	if rWide.W != 130 || rWide.H != 65 || rWide.X != 10 || rWide.Y != 20+32 {
		t.Fatalf("landscape contain rect mismatch: %+v", rWide)
	}
	rTall := stickerContainRect(0, 0, stickerTileSize, stickerTileSize, 65, 130)
	if rTall.H != 65 || rTall.W != 32 || rTall.X != 16 || rTall.Y != 0 {
		t.Fatalf("portrait contain rect mismatch: %+v", rTall)
	}

	// Corrupt, empty, and oversized inputs must fail cleanly without panic.
	if img, _ := decodeStickerImage(nil); img != nil {
		t.Fatal("empty bytes should fail decode")
	}
	if img, _ := decodeStickerImage([]byte("not a valid image")); img != nil {
		t.Fatal("corrupt bytes should fail decode")
	}
	if img, _ := decodeStickerImage(make([]byte, stickerMaxDecodeBytes+16)); img != nil {
		t.Fatal("oversized buffer should be rejected before decode")
	}
}

func TestStickerAnimatedSpriteTimingAndStaticFallback(t *testing.T) {
	meta := stickerMeta{
		Item: model.StickerItem{
			ID:            5001,
			CateID:        102,
			Type:          2,
			Fkey:          1,
			StickerURL:    "sample://sticker/102/2001.png",
			StickerSprite: "sample://sticker/102/2001-sprite.png",
		},
		PackID:      102,
		TotalFrames: 4,
		DurationMS:  150,
		EffectID:    501,
	}

	p := newStickerSpritePlayer(meta, 256, 64, 2)
	if p.IsStaticFallback() {
		t.Fatal("expected valid 4-frame horizontal sprite sheet not to fall back")
	}
	if p.CurrentFrame() != 1 || p.FrameRect() != rr(64, 0, 64, 64) {
		t.Fatalf("initial resting frame should be fkey=1 (X=64), got frame=%d rect=%+v", p.CurrentFrame(), p.FrameRect())
	}

	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	p.Start(t0)
	// Before duration elapses -> no advance
	if p.Advance(t0.Add(100 * time.Millisecond)) {
		t.Fatal("advanced prematurely before 150ms frame duration")
	}
	// Step 1: frame 1 -> 2
	if !p.Advance(t0.Add(150*time.Millisecond)) || p.CurrentFrame() != 2 || p.FrameRect() != rr(128, 0, 64, 64) {
		t.Fatalf("expected frame 2 at +150ms, got frame=%d rect=%+v", p.CurrentFrame(), p.FrameRect())
	}
	// Pause -> must NOT advance while paused
	p.Pause()
	if p.Advance(t0.Add(500 * time.Millisecond)) {
		t.Fatal("must not advance while paused")
	}
	// Resume -> advances frame 2 -> 3 -> 0 (iter 1) -> 1 -> 2 -> 3 -> auto-stop at iter 2 back to fkey=1!
	t1 := t0.Add(600 * time.Millisecond)
	p.Resume(t1)
	expected := []int{3, 0, 1, 2, 3}
	now := t1
	for _, wantFrame := range expected {
		now = now.Add(150 * time.Millisecond)
		if !p.Advance(now) || p.CurrentFrame() != wantFrame {
			t.Fatalf("expected frame %d, got frame=%d playing=%v", wantFrame, p.CurrentFrame(), p.playing)
		}
	}
	// Next wrap completes iteration 2 -> auto-stops cleanly on resting fkey=1!
	now = now.Add(150 * time.Millisecond)
	if !p.Advance(now) {
		t.Fatal("expected final auto-stop tick to return true for resting frame redraw")
	}
	if p.playing || !p.stopped || p.CurrentFrame() != 1 {
		t.Fatalf("expected auto-stop back at fkey=1, got playing=%v stopped=%v frame=%d", p.playing, p.stopped, p.CurrentFrame())
	}

	// Infer totalFrames when omitted on square horizontal strip (192x64 => 3 frames).
	inferred := newStickerSpritePlayer(stickerMeta{Item: model.StickerItem{ID: 5002, CateID: 102}}, 192, 64, 0)
	if inferred.IsStaticFallback() || inferred.totalFrames != 3 || inferred.frameW != 64 {
		t.Fatalf("expected inferred 3 frames of 64px, got fallback=%v frames=%d w=%d", inferred.IsStaticFallback(), inferred.totalFrames, inferred.frameW)
	}

	// Duration clamping (0 -> 250ms, 5 -> 30ms, 9999 -> 2000ms).
	if clampStickerDuration(0) != 250*time.Millisecond || clampStickerDuration(5) != 30*time.Millisecond || clampStickerDuration(9999) != 2000*time.Millisecond {
		t.Fatal("duration clamping failed")
	}

	// Clean static fallback for corrupt/missing/single-frame sprite sheets (never panics or returns bad rect).
	for _, tc := range []struct {
		name      string
		w, h, frm int
	}{
		{"zero_dims", 0, 0, 4},
		{"single_frame", 64, 64, 1},
		{"width_too_small", 2, 64, 10},
		{"unreasonable_frames", 1000, 64, 500},
	} {
		fb := newStickerSpritePlayer(stickerMeta{Item: model.StickerItem{ID: 6001, CateID: 10}, TotalFrames: tc.frm}, tc.w, tc.h, 5)
		if !fb.IsStaticFallback() {
			t.Fatalf("%s: expected static fallback", tc.name)
		}
		if fb.FrameRect() != (rect{}) {
			t.Fatalf("%s: expected empty frame rect on fallback, got %+v", tc.name, fb.FrameRect())
		}
		fb.Start(t0)
		if fb.Advance(t0.Add(time.Second)) {
			t.Fatalf("%s: fallback player must never advance", tc.name)
		}
	}

	// Animated WebP (ext === 2, upstream compact-app-pc.pretty.js:30860-31160):
	// stopped renders stickerWebpUrl thumb; playing swaps to stickerSpriteUrl centered contain (no horizontal slicing).
	webpMeta := stickerMeta{
		Item: model.StickerItem{
			ID:            7001,
			CateID:        104,
			Type:          7,
			StickerURL:    "https://zalo-api.zadn.vn/s/7001.png",
			StickerWebp:   "https://zalo-api.zadn.vn/s/7001-thumb.webp",
			StickerSprite: "https://zalo-api.zadn.vn/s/7001-anim.webp",
		},
		PackID:      104,
		TotalFrames: 10, // Must NOT horizontally slice when ext === 2!
		Ext:         stickerExtWebP,
	}
	if !webpMeta.isWebPAnim() || !webpMeta.isAnimated() {
		t.Fatalf("expected ext=2 sticker to be detected as animated WebP")
	}
	if webpMeta.staticURL() != webpMeta.Item.StickerWebp {
		t.Fatalf("expected ext=2 staticURL to prefer stickerWebpUrl thumb, got %q", webpMeta.staticURL())
	}
	wp := newStickerSpritePlayer(webpMeta, 130, 130, 5)
	if !wp.IsWebPAnim() || wp.IsStaticFallback() {
		t.Fatalf("expected ext=2 animated WebP player without fallback, got webpAnim=%v fallback=%v", wp.IsWebPAnim(), wp.IsStaticFallback())
	}
	if wp.FrameRect() != rr(0, 0, 130, 130) {
		t.Fatalf("ext=2 animated WebP must NOT slice horizontally: got %+v", wp.FrameRect())
	}
	if wp.playing {
		t.Fatal("ext=2 picker player should start stopped on thumb before hover")
	}
	wp.Start(t0)
	if !wp.playing || wp.stopped {
		t.Fatal("hover Start should activate animated WebP playback")
	}
	wp.Stop()
	if wp.playing || !wp.stopped {
		t.Fatal("hover leave Stop should revert animated WebP back to static thumb")
	}
	// Zero-dim animated WebP falls back cleanly
	wpBad := newStickerSpritePlayer(webpMeta, 0, 0, 5)
	if !wpBad.IsStaticFallback() {
		t.Fatal("zero-dim ext=2 player must fall back cleanly")
	}
	// Truncated/corrupt RIFF WEBP ANMF container never panics
	if _, ok := extractAnimatedWebPFirstFrame([]byte("RIFF\x20\x00\x00\x00WEBPANMF\xff\x00\x00\x00bad")); ok {
		t.Fatal("corrupt ANMF container must fail cleanly")
	}
}

func TestStickerCoreSendAndServiceRoutes(t *testing.T) {
	var routesMu sync.Mutex
	var routes []string
	var lastBodies []string
	client := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		routesMu.Lock()
		routes = append(routes, req.URL.Path)
		lastBodies = append(lastBodies, req.URL.Path+"?"+req.URL.RawQuery)
		routesMu.Unlock()
		switch req.URL.Path {
		case "/api/message/sticker/sticker_detail":
			return testStickerOKResponse(req, `{"id":555,"cateId":42,"type":2,"stickerUrl":"https://zalo-api.zadn.vn/s/555.png","stickerSpriteUrl":"https://zalo-api.zadn.vn/s/555-s.png"}`), nil
		case "/api/message/sticker", "/api/group/sticker":
			return testStickerOKResponse(req, `{"msgId":"9001","clientId":"cli-77"}`), nil
		case "/api/message/sticker/category/list/v2":
			return testStickerOKResponse(req, `{"categories":[{"id":42,"name":"Gấu trúc","totalImage":12}]}`), nil
		case "/api/message/sticker/personalized/list":
			return testStickerOKResponse(req, `{"categories":[{"id":42,"name":"Gấu trúc"}]}`), nil
		case "/api/message/sticker/ai/list":
			return testStickerOKResponse(req, `{"stickers":[{"id":901,"cateId":990001,"type":1,"text":"AI Hello"}]}`), nil
		case "/api/message/sticker/recommended":
			return testStickerOKResponse(req, `{"stickers":[]}`), nil
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(req, `{"keywords":["xin chào","cảm ơn"]}`), nil
		case "/api/message/sticker/suggestion":
			return testStickerOKResponse(req, `{"stickers":[{"id":777,"cateId":42,"type":1,"text":"Xin chào"}]}`), nil
		case "/api/message/effects":
			return testStickerOKResponse(req, `{"effects":[{"effectId":501,"stickerId":555,"cateId":42,"totalFrames":6,"duration":120}]}`), nil
		case "/api/message/effect/get":
			return testStickerOKResponse(req, `{"effectId":501,"stickerId":555,"cateId":42,"totalFrames":6,"duration":120,"stickerSpriteUrl":"https://zalo-api.zadn.vn/fx/501.png"}`), nil
		case "/api/message/sticker/category/detail":
			return testStickerOKResponse(req, `{"stickers":[]}`), nil
		case "/api/message/sticker/category/sticker_detail":
			return testStickerOKResponse(req, `{"stickers":[{"id":555,"cateId":42,"type":2,"text":"Gấu chào"}]}`), nil
		case "/api/message/sticker/search":
			return testStickerOKResponse(req, `{"stickers":[]}`), nil
		case "/api/message/sticker/suggest/stickers":
			return testStickerOKResponse(req, `{"stickers":[{"id":556,"cateId":42,"type":1,"text":"Chào nhé"}]}`), nil
		case "/api/message/sticker/personalized/update":
			return testStickerOKResponse(req, `{"ok":1}`), nil
		default:
			return nil, errors.New("unexpected route: " + req.URL.Path)
		}
	})

	ctx := t.Context()

	// 1. Direct send with CateID == 0 must hydrate via GetDetail and preserve CateID/Type on op.sticker!
	opDirect := operation{
		action:   "sticker",
		id:       "u99",
		direct:   true,
		clientID: "cli-77",
		sticker:  model.StickerItem{ID: 555},
	}
	msgID, err := sendSticker(ctx, client, &opDirect)
	if err != nil || msgID != "9001" {
		t.Fatalf("direct sendSticker failed: msgID=%q err=%v", msgID, err)
	}
	if opDirect.sticker.CateID != 42 || opDirect.sticker.Type != 2 || opDirect.sticker.StickerSprite == "" {
		t.Fatalf("sendSticker did not preserve hydrated cateId/type/sprite: %+v", opDirect.sticker)
	}

	// 2. Group send preserving cateId/stickerId/type
	opGroup := operation{
		action:  "sticker",
		id:      "23",
		direct:  false,
		sticker: model.StickerItem{ID: 555, CateID: 42, Type: 2},
	}
	if msgID, err := sendSticker(ctx, client, &opGroup); err != nil || msgID != "9001" {
		t.Fatalf("group sendSticker failed: msgID=%q err=%v", msgID, err)
	}

	// 3. Invalid sticker rejected locally without calling network
	if _, err := sendSticker(ctx, client, &operation{action: "sticker", id: "u99", direct: true, sticker: model.StickerItem{ID: 0, CateID: 1}}); err == nil {
		t.Fatal("expected invalid sticker ID=0 error")
	}

	// 4. Full StickerService core adapters
	packs, rec, effects, err := fetchStickerCatalogCore(ctx, client)
	if err != nil || len(packs) < 2 || len(rec) != 1 || len(effects) != 1 {
		t.Fatalf("fetchStickerCatalogCore mismatch: packs=%d rec=%d effects=%d err=%v", len(packs), len(rec), len(effects), err)
	}
	packItems, err := fetchStickerPackItemsCore(ctx, client, 42)
	if err != nil || len(packItems) != 1 || packItems[0].Item.ID != 555 {
		t.Fatalf("fetchStickerPackItemsCore 11284-first mismatch: items=%+v err=%v", packItems, err)
	}
	packDetail, err := fetchStickerPackDetailCore(ctx, client, 42)
	if err != nil || len(packDetail.Stickers) != 1 || packDetail.Stickers[0].Item.ID != 555 {
		t.Fatalf("fetchStickerPackDetailCore mismatch: pack=%+v err=%v", packDetail, err)
	}
	found, err := searchStickersCore(ctx, client, "chào")
	if err != nil || len(found) != 1 || found[0].Item.ID != 556 {
		t.Fatalf("searchStickersCore suggest fallback mismatch: found=%+v err=%v", found, err)
	}
	eff, err := fetchStickerEffectCore(ctx, client, 501)
	if err != nil || eff.EffectID != 501 || eff.SpriteURL == "" {
		t.Fatalf("fetchStickerEffectCore mismatch: eff=%+v err=%v", eff, err)
	}
	if err := updatePersonalizedStickersCore(ctx, client, []int{42}); err != nil {
		t.Fatalf("updatePersonalizedStickersCore failed: %v", err)
	}

	wantRoutes := []string{
		"/api/message/sticker/sticker_detail",
		"/api/message/sticker",
		"/api/group/sticker",
		"/api/message/sticker/category/list/v2",
		"/api/message/sticker/personalized/list",
		"/api/message/sticker/ai/list",
		"/api/message/sticker/recommended",
		"/api/message/sticker/suggest/keywords",
		"/api/message/sticker/suggestion",
		"/api/message/effects",
		"/api/message/effect/get",
		"/api/message/sticker/category/detail",
		"/api/message/sticker/category/sticker_detail",
		"/api/message/sticker/search",
		"/api/message/sticker/suggest/stickers",
		"/api/message/sticker/personalized/update",
	}
	for _, r := range wantRoutes {
		if !slices.Contains(routes, r) {
			t.Fatalf("missing expected StickerService route %s (hit: %v; bodies=%d)", r, routes, len(lastBodies))
		}
	}
}

func TestEmojiStickerPopoverUnifiedUISDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	prevTheme := theme
	prevGroups, prevOnline, prevLocal := groups, online, local
	prevLive, prevRemember := live, remember
	prevSelected, prevPeople := selected, people
	prevInfoOpen, prevOffset, prevHovering, prevQuery, prevUnread := infoOpen, offset, hovering, query, unread
	defer func() {
		dismissSheet()
		stickerMedia.clear()
		theme = prevTheme
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		selected, people = prevSelected, prevPeople
		infoOpen, offset, hovering, query, unread = prevInfoOpen, prevOffset, prevHovering, prevQuery, prevUnread
		resetPrivateEmojiPrefs()
		resetRecentStickers()
	}()

	initSDL(true)
	defer shutdown()

	store := inbox.NewPrivate()
	defer store.Close()
	store.DescribeFriend("42", "Minh Anh", "")
	installGroups(store, 16)
	online = nil
	local = nil
	live = false
	selected = 0

	// 1. Open unified popover on EMOJI tab & verify exact 360x420 Zalo PC geometry
	emojiPicker(0, 0)
	if sheet == nil || sheet.emojis == nil || sheet.emojis.mode != popoverTabEmoji {
		t.Fatalf("expected unified popover on EMOJI tab, got sheet=%v", sheet)
	}
	px, py, pw, ph := sheet.emojis.popoverRect()
	if pw != popoverWidth || ph > popoverMaxHeight {
		t.Fatalf("popover bounds mismatch: (%d,%d,%d,%d)", px, py, pw, ph)
	}
	theme = day
	scene()
	if dir := os.Getenv("SNAP_STICKER_DIR"); dir != "" {
		snap(filepath.Join(dir, "popover-emoji-light.png"))
	}

	// Right-click first emoji cell to toggle favorite
	leftPad := (pw - emojiCols*emojiPitch) / 2
	gridTop := py + popoverSearchY + popoverSearchH + popoverSectionH
	firstEmoji := sheet.emojis.items[0]
	sheet.emojis.click(sheet, px+leftPad+10, gridTop+10, true)
	if !isFavoriteEmoji(firstEmoji) {
		t.Fatalf("expected right-click to favorite %q", firstEmoji)
	}

	// 2. Click STICKER top tab inside unified popover -> switches cleanly without closing!
	sheet.emojis.click(sheet, px+40, py+popoverHeaderH/2, false)
	if sheet == nil || sheet.emojis == nil || sheet.emojis.mode != popoverTabSticker || sheet.emojis.stickers == nil {
		t.Fatal("clicking STICKER top tab failed to switch unified popover")
	}
	scene()
	if dir := os.Getenv("SNAP_STICKER_DIR"); dir != "" {
		snap(filepath.Join(dir, "popover-sticker-light.png"))
	}

	// Switch to animated pack 102 (scrolls to pack 102 header + rows) and hover first animated sprite sticker.
	sheet.emojis.stickers.selectPack(102)
	scene()
	sp := sheet.emojis.stickers
	_, _, _, _, sGridTop, _, sLeftPad := sp.gridMetrics(sheet.emojis)
	secY, ok := sp.sectionOffsetY(102)
	if !ok {
		t.Fatal("missing section offset for pack 102 in continuous scroll model")
	}
	hoverY := sGridTop + (secY - sp.scrollY) + stickerSectionRowH + (stickerPitch-stickerCellSize)/2 + 20
	hoverIdx := sheet.emojis.cell(sheet, px+sLeftPad+20, hoverY)
	if hoverIdx < 0 || hoverIdx >= len(sp.flatItems) || sp.flatItems[hoverIdx].cateID() != 102 || sp.hoverPlayer == nil || sp.hoverPlayer.IsStaticFallback() {
		t.Fatalf("expected hover animated sprite player on pack 102 cell 0, got idx=%d player=%+v", hoverIdx, sp.hoverPlayer)
	}

	// Render dark theme + Sticker Store view
	theme = night
	scene()
	if dir := os.Getenv("SNAP_STICKER_DIR"); dir != "" {
		snap(filepath.Join(dir, "popover-sticker-dark.png"))
	}
	sheet.emojis.stickers.view = stickerViewStore
	scene()
	if dir := os.Getenv("SNAP_STICKER_DIR"); dir != "" {
		snap(filepath.Join(dir, "popover-store-dark.png"))
	}

	// Verify timelineStickerTexture works for both static (F-039) and animated sprite (F-040) cards.
	staticCard := &inbox.StickerCard{
		PackID:    "101",
		CateID:    "101",
		StickerID: "1001",
		Type:      1,
		URL:       "sample://sticker/101/1001.png",
	}
	texStatic, srcStatic, animStatic := timelineStickerTexture(staticCard, time.Now())
	if texStatic == nil || animStatic || srcStatic.W != 64 || srcStatic.H != 64 {
		t.Fatalf("timelineStickerTexture static mismatch: tex=%v anim=%v src=%+v", texStatic != nil, animStatic, srcStatic)
	}
	animCard := &inbox.StickerCard{
		PackID:          "102",
		CateID:          "102",
		StickerID:       "2001",
		Type:            2,
		URL:             "sample://sticker/102/2001.png",
		SpriteURL:       "sample://sticker/102/2001-sprite.png",
		Animated:        true,
		TotalFrames:     4,
		FrameDurationMS: 120,
	}
	t0 := time.Now()
	texAnim, srcAnim0, isAnim := timelineStickerTexture(animCard, t0)
	if texAnim == nil || !isAnim || srcAnim0.W != 64 || srcAnim0.H != 64 {
		t.Fatalf("timelineStickerTexture animated mismatch: tex=%v isAnim=%v src=%+v", texAnim != nil, isAnim, srcAnim0)
	}
	if texAnim.w != 64 || texAnim.h != 64 {
		t.Fatalf("expected CPU-sliced single-frame streaming texture 64x64, got %dx%d", texAnim.w, texAnim.h)
	}
	animMeta, _ := resolveStickerMeta(animCard)
	animPlayer := stickerMedia.timelineAnim[timelineStickerAnimKey(animMeta)]
	if animPlayer == nil || animPlayer.CurrentFrame() != 0 {
		t.Fatalf("expected timeline animated sprite player at frame 0, got %+v", animPlayer)
	}
	_, _, _ = timelineStickerTexture(animCard, t0.Add(150*time.Millisecond))
	if animPlayer.CurrentFrame() != 1 {
		t.Fatalf("expected timeline animated sprite frame to advance 0 -> 1, got %d", animPlayer.CurrentFrame())
	}

	// Verify animated WebP timeline path (ext === 2 / .webp spriteUrl): centered full rect + fallback to static thumb.
	webpSpriteURL := "sample://sticker/102/webp-anim.webp"
	stickerMedia.registerMemoryImage(webpSpriteURL, makeSampleStickerDisc(128, color.NRGBA{0, 180, 216, 255}, color.NRGBA{20, 20, 20, 255}, 1, 0))
	webpCard := &inbox.StickerCard{
		PackID:    "102",
		CateID:    "102",
		StickerID: "2099",
		Type:      7,
		URL:       "sample://sticker/102/2001.png",
		SpriteURL: webpSpriteURL,
		Animated:  true,
	}
	texWebp, srcWebp, isWebpAnim := timelineStickerTexture(webpCard, t0)
	if texWebp == nil || !isWebpAnim || srcWebp != rr(0, 0, 128, 128) {
		t.Fatalf("timelineStickerTexture animated WebP mismatch: tex=%v anim=%v src=%+v", texWebp != nil, isWebpAnim, srcWebp)
	}
	// Missing/failed WebP spriteURL falls back cleanly to static thumb URL!
	webpFallbackCard := &inbox.StickerCard{
		PackID:    "102",
		CateID:    "102",
		StickerID: "2100",
		Type:      7,
		URL:       "sample://sticker/102/2001.png",
		SpriteURL: "sample://sticker/102/missing-anim.webp",
		Animated:  true,
	}
	texFB, srcFB, isAnimFB := timelineStickerTexture(webpFallbackCard, t0)
	if texFB == nil || isAnimFB || srcFB.W != 64 || srcFB.H != 64 {
		t.Fatalf("timelineStickerTexture WebP static fallback mismatch: tex=%v anim=%v src=%+v", texFB != nil, isAnimFB, srcFB)
	}

	// Main-thread SDL cleanup
	dismissSheet()
	stickerMedia.clear()
	for k := range textures {
		if k.typ == stickerTextureType {
			t.Fatalf("leaked sticker texture after clear: %+v", k)
		}
	}
}

func TestFetchStickerCategoriesV2DataURLAndPersonalizedCates(t *testing.T) {
	// 1. sanitizeRemoteStickerURL upgrades Zalo http:// to https:// while rejecting untrusted hosts.
	if got := sanitizeRemoteStickerURL("http://zalo-api.zadn.vn/api/emoticon/cat.json"); got != "https://zalo-api.zadn.vn/api/emoticon/cat.json" {
		t.Fatalf("expected https upgrade for zadn.vn, got %q", got)
	}
	if got := sanitizeRemoteStickerURL("https://stc-chat.zdn.vn/sticker/1.png"); got != "https://stc-chat.zdn.vn/sticker/1.png" {
		t.Fatalf("expected zdn.vn sticker URL accepted, got %q", got)
	}
	if got := sanitizeRemoteStickerURL("http://evil.example/cat.json"); got != "" {
		t.Fatalf("expected untrusted http host rejected, got %q", got)
	}

	// 2. Real ListCategoriesV2 envelope with empty data, http:// dataUrl, and exCateIds.
	var fetchedURL string
	dataClient := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		fetchedURL = r.URL.String()
		body := `[{"id":10,"name":"Pack Ten","totalImage":12,"thumbImg":"http://stc-chat.zdn.vn/10.png"},{"id":99,"name":"Excluded Pack","totalImage":8},{"id":20,"name":"Pack Twenty","totalImage":16}]`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	oldClient := stickerCatalogHTTPClient
	stickerCatalogHTTPClient = dataClient
	defer func() { stickerCatalogHTTPClient = oldClient }()

	apiClient := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/category/list/v2":
			return testStickerOKResponse(req, `{"cs":"abc","data":[],"dataUrl":"http://zalo-api.zadn.vn/sticker/cats.json","exCateIds":[99]}`), nil
		case "/api/message/sticker/personalized/list":
			return testStickerOKResponse(req, `{"expired_time":0,"removeSticker":[],"sticker_cates":[20],"version":5}`), nil
		case "/api/message/sticker/ai/list":
			return testStickerOKResponse(req, `[]`), nil
		case "/api/message/sticker/recommended":
			return testStickerOKResponse(req, `[]`), nil
		case "/api/message/sticker/suggest/keywords":
			return testStickerOKResponse(req, `[]`), nil
		case "/api/message/sticker/suggestion":
			return testStickerOKResponse(req, `[]`), nil
		case "/api/message/effects":
			return testStickerOKResponse(req, `[]`), nil
		default:
			t.Fatalf("unexpected fallback route %s (should not hit v1 when dataUrl succeeds)", req.URL.Path)
			return nil, errors.New("unexpected route")
		}
	})
	defer apiClient.Close()

	packs, _, _, err := fetchStickerCatalogCore(t.Context(), apiClient)
	if err != nil {
		t.Fatalf("fetchStickerCatalogCore: %v", err)
	}
	if fetchedURL != "https://zalo-api.zadn.vn/sticker/cats.json" {
		t.Fatalf("expected https-upgraded dataUrl fetch, got %q", fetchedURL)
	}
	if len(packs) != 2 {
		t.Fatalf("expected 2 packs after excluding exCateIds=[99], got %d: %+v", len(packs), packs)
	}
	if packs[0].ID != 10 || packs[0].Added || packs[0].ThumbURL != "https://stc-chat.zdn.vn/10.png" {
		t.Fatalf("pack[0] mismatch: %+v", packs[0])
	}
	if packs[1].ID != 20 || !packs[1].Added {
		t.Fatalf("pack[1] should be marked Added from sticker_cates=[20]: %+v", packs[1])
	}
}
