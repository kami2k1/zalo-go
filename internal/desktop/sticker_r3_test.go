package desktop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeDistinctFramesStrip(frameW, frameH, frames int) *image.NRGBA {
	strip := image.NewNRGBA(image.Rect(0, 0, frameW*frames, frameH))
	pad := max(2, min(frameW, frameH)/24)
	rad := max(4, min(frameW, frameH)/10)
	for f := 0; f < frames; f++ {
		col := color.NRGBA{
			R: uint8((f*47 + 40) % 255),
			G: uint8((f*83 + 90) % 255),
			B: uint8((f*131 + 140) % 255),
			A: 255,
		}
		accent := color.NRGBA{
			R: uint8((255 - int(col.R)/2)),
			G: uint8((255 - int(col.G)/2)),
			B: uint8((255 - int(col.B)/2)),
			A: 255,
		}
		bw, bh := max(1, frameW-2*pad), max(1, frameH-2*pad)
		// Animated bouncing highlight orb inside a transparent rounded sticker badge
		// (transparent outer corners + multi-color artwork so synthetic tests NEVER render a solid square).
		orbR := max(3, min(frameW, frameH)/8)
		orbX := frameW/4 + ((f * max(1, frameW/2)) / max(1, frames))
		orbY := frameH/3 + ((f % 3) * max(1, frameH/10))
		eyeY := frameH / 2
		eyeL, eyeR := frameW*3/8, frameW*5/8
		eyeRad := max(2, min(frameW, frameH)/16)
		for y := 0; y < frameH; y++ {
			row := y * strip.Stride
			for x := 0; x < frameW; x++ {
				bx, by := x-pad, y-pad
				if bx < 0 || bx >= bw || by < 0 || by >= bh {
					continue
				}
				a := cornerRectAlphaAt(bx, by, bw, bh, float64(rad))
				if a == 0 {
					continue
				}
				px := col
				px.A = a
				if (x-orbX)*(x-orbX)+(y-orbY)*(y-orbY) <= orbR*orbR {
					px = accent
					px.A = a
				} else if (x-eyeL)*(x-eyeL)+(y-eyeY)*(y-eyeY) <= eyeRad*eyeRad ||
					(x-eyeR)*(x-eyeR)+(y-eyeY)*(y-eyeY) <= eyeRad*eyeRad {
					px = color.NRGBA{255, 255, 255, a}
				}
				off := row + (f*frameW+x)*4
				strip.Pix[off+0] = px.R
				strip.Pix[off+1] = px.G
				strip.Pix[off+2] = px.B
				strip.Pix[off+3] = px.A
			}
		}
	}
	return strip
}

func TestStickerSpriteSurvivesSceneEvictAndWideStrip5200px(t *testing.T) {
	// 1. cacheableTexType(stickerTextureType) MUST be false so evict() never destroys sticker textures.
	if cacheableTexType(stickerTextureType) {
		t.Fatal("cacheableTexType(stickerTextureType) MUST be false to prevent frame N+1 eviction")
	}

	// 2. Wide 5,200x130 (40-frame) horizontal PNG sprite strip MUST decode cleanly (no 4096px rejection)
	// and CPU-slice into 40 distinct 130x130 frames (<= 260x260 per frame).
	wideStrip := makeDistinctFramesStrip(130, 130, 40)
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, wideStrip); err != nil {
		t.Fatalf("encode 5200x130 strip: %v", err)
	}
	decoded, _ := decodeStickerImage(pngBuf.Bytes())
	if decoded == nil || decoded.Bounds().Dx() != 5200 || decoded.Bounds().Dy() != 130 {
		t.Fatalf("decodeStickerImage rejected 5200x130 wide strip: got %v", decoded)
	}
	sliced, ok := sliceHorizontalSpriteStrip(decoded, 40, 80, 0)
	if !ok || sliced == nil || len(sliced.frames) != 40 || sliced.w != 130 || sliced.h != 130 {
		t.Fatalf("sliceHorizontalSpriteStrip failed on 5200x130 strip: ok=%v anim=%+v", ok, sliced)
	}
	if sliced.frames[0].img.NRGBAAt(10, 10) == sliced.frames[1].img.NRGBAAt(10, 10) {
		t.Fatal("sliced frames 0 and 1 should carry distinct pixels")
	}
	// Oversized 360x360 per-frame strips are capped to <= 260x260 per frame.
	hiResStrip := makeDistinctFramesStrip(360, 360, 4)
	hiSliced, ok := sliceHorizontalSpriteStrip(hiResStrip, 4, 100, 0)
	if !ok || hiSliced.w > stickerFrameMaxDim || hiSliced.h > stickerFrameMaxDim {
		t.Fatalf("expected oversized strip frames capped <= %d, got %dx%d", stickerFrameMaxDim, hiSliced.w, hiSliced.h)
	}

	// 3. Real GPU / SDL2 eviction + frame advancement test on BOTH Picker Hover AND Timeline!
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	prevTheme := theme
	prevGroups, prevOnline, prevLocal := groups, online, local
	prevLive, prevRemember := live, remember
	prevSelected, prevPeople := selected, people
	prevW, prevH := W, H
	defer func() {
		dismissSheet()
		stickerMedia.clear()
		theme = prevTheme
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		selected, people = prevSelected, prevPeople
		W, H = prevW, prevH
		resetRecentStickers()
		resetPrivateEmojiPrefs()
	}()

	W, H = 1280, 820
	live = false
	online = nil
	local = nil
	initSDL(true)
	defer shutdown()

	store := inbox.NewPrivate()
	defer store.Close()
	store.DescribeFriend("42", "Minh Anh", "")
	installGroups(store, 16)
	selected = 0

	// (a) Large >= 200,000 px sprite sheet (2080x130 = 270,400 px) uploaded via collect() survives frame++; evict()!
	const bigURL = "sample://sticker/999/big-2080x130.png"
	bigStrip := makeDistinctFramesStrip(130, 130, 16)
	stickerMedia.done <- stickerImageResult{url: bigURL, im: bigStrip}
	if !stickerMedia.collect() {
		t.Fatal("expected stickerMedia.collect() to upload big sprite texture")
	}
	bigKey := stickerMedia.key(bigURL)
	if textures[bigKey] == nil {
		t.Fatal("missing uploaded big sprite texture before evict()")
	}
	for i := 0; i < 5; i++ {
		frame++
		evict()
		if textures[bigKey] == nil {
			t.Fatalf("big >=200,000px sticker texture evicted on frame %d!", frame)
		}
	}

	// (b) 5,200x130 40-frame wide strip animates on BOTH Picker Hover AND Chat Timeline across evict() ticks!
	const (
		wideStaticURL = "sample://sticker/999/wide-static.png"
		wideSpriteURL = "sample://sticker/999/wide-5200x130.png"
	)
	stickerMedia.registerMemoryImage(wideStaticURL, makeSampleStickerDisc(130, color.NRGBA{0, 104, 255, 255}, color.NRGBA{20, 20, 20, 255}, 0, 0))
	stickerMedia.registerMemoryImage(wideSpriteURL, wideStrip)

	wideMeta := stickerMeta{
		Item: model.StickerItem{
			ID:            99901,
			CateID:        999,
			Type:          2,
			Text:          "Wide 40 frames",
			StickerURL:    wideStaticURL,
			StickerSprite: wideSpriteURL,
			TotalFrames:   40,
			Duration:      80,
		},
		PackID:      999,
		TotalFrames: 40,
		DurationMS:  80,
	}

	// Picker Hover playback across multiple ticks + frame++; evict()!
	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p := d.emojis
	sp := p.stickers
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	now := t0
	sp.nowFn = func() time.Time { return now }
	sp.packs = []stickerPackInfo{{
		ID:         999,
		Name:       "Wide Pack",
		TotalImage: 1,
		Added:      true,
		Stickers:   []stickerMeta{wideMeta},
	}}
	sp.ownedOrder = []int{999}
	sp.selectedPack = 999
	sp.scrollY = 0
	sp.buildVisualModel(d)

	px, _, _, _, gridTop, _, leftPad := sp.gridMetrics(p)
	hoverX := px + leftPad + 20
	hoverY := gridTop + stickerSectionRowH + (stickerPitch-stickerCellSize)/2 + 20
	idx := sp.hoverCell(d, p, hoverX, hoverY)
	if idx != 0 || sp.hoverPlayer == nil || !sp.hoverPlayer.playing || sp.hoverPlayer.totalFrames != 40 {
		t.Fatalf("picker hover did not start 40-frame streaming player: idx=%d player=%+v", idx, sp.hoverPlayer)
	}
	wideTex := textures[stickerMedia.key(wideSpriteURL)]
	if wideTex == nil || wideTex.w != 130 || wideTex.h != 130 {
		t.Fatalf("expected 5200x130 strip uploaded as compact 130x130 streaming texture, got %+v", wideTex)
	}
	for wantFrame := 1; wantFrame <= 4; wantFrame++ {
		now = now.Add(90 * time.Millisecond)
		frame++
		evict()
		if textures[stickerMedia.key(wideSpriteURL)] == nil {
			t.Fatalf("picker wide sprite texture evicted before frame %d!", wantFrame)
		}
		sp.poll(d)
		sp.draw(d, p)
		if sp.hoverPlayer.CurrentFrame() != wantFrame {
			t.Fatalf("picker hover player did not advance to frame %d: got %d", wantFrame, sp.hoverPlayer.CurrentFrame())
		}
	}
	// Moving pointer off tile stops hover animation -> 0% idle CPU.
	p.hover(d, -1, -1)
	if sp.hoverPlayer != nil || mediaDockAnimating() {
		t.Fatalf("expected hover-leave to stop picker animation: player=%v animating=%v", sp.hoverPlayer != nil, mediaDockAnimating())
	}

	// Timeline playback across multiple ticks + frame++; evict()!
	wideCard := &inbox.StickerCard{
		PackID:          "999",
		CateID:          "999",
		StickerID:       "99901",
		Type:            2,
		URL:             wideStaticURL,
		SpriteURL:       wideSpriteURL,
		Animated:        true,
		TotalFrames:     40,
		FrameDurationMS: 80,
	}
	tlNow := t0
	tex0, src0, isAnim0, st0 := timelineStickerTextureStatus(wideCard, tlNow)
	if st0 != stickerTexReady || tex0 == nil || !isAnim0 || src0 != rr(0, 0, 130, 130) {
		t.Fatalf("timeline wide sticker not ready: st=%v tex=%v anim=%v src=%+v", st0, tex0 != nil, isAnim0, src0)
	}
	tlPlayer := stickerMedia.timelineAnim[timelineStickerAnimKey(wideMeta)]
	if tlPlayer == nil || tlPlayer.totalFrames != 40 || tlPlayer.CurrentFrame() != 0 {
		t.Fatalf("timeline wide player mismatch: %+v", tlPlayer)
	}
	for wantFrame := 1; wantFrame <= 4; wantFrame++ {
		tlNow = tlNow.Add(90 * time.Millisecond)
		frame++
		evict()
		if textures[stickerMedia.key(wideSpriteURL)] == nil {
			t.Fatalf("timeline wide sprite texture evicted before frame %d!", wantFrame)
		}
		if !tickTimelineStickers(tlNow) {
			t.Fatalf("tickTimelineStickers failed to advance frame %d", wantFrame)
		}
		// Simulate timeline frame render touching the visible sticker card.
		texCur, srcCur, animCur, stCur := timelineStickerTextureStatus(wideCard, tlNow)
		if stCur != stickerTexReady || texCur == nil || !animCur || srcCur != rr(0, 0, 130, 130) {
			t.Fatalf("timeline frame %d render mismatch: st=%v tex=%v anim=%v src=%+v", wantFrame, stCur, texCur != nil, animCur, srcCur)
		}
		if tlPlayer.CurrentFrame() != wantFrame {
			t.Fatalf("timeline wide player frame = %d, want %d", tlPlayer.CurrentFrame(), wantFrame)
		}
	}
}

func TestStickerSendPreservesCachedAnimationMetadata(t *testing.T) {
	stickerDetails.clear()
	defer stickerDetails.clear()

	rich := stickerMeta{
		Item: model.StickerItem{
			ID:            8101,
			CateID:        42,
			Type:          2,
			Fkey:          3,
			StickerURL:    "https://stc-chat.zdn.vn/s/8101.png",
			StickerSprite: "https://stc-chat.zdn.vn/s/8101-sprite.png",
			StickerWebp:   "https://stc-chat.zdn.vn/s/8101.webp",
			StickerGifURL: "https://stc-chat.zdn.vn/s/8101.gif",
			TotalFrames:   16,
			Duration:      120,
			Ext:           0,
			EffectID:      501,
			Version:       4,
		},
		PackID:      42,
		TotalFrames: 16,
		DurationMS:  120,
		EffectID:    501,
		Version:     4,
	}
	cacheStickerDetailMeta(rich)

	client := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		return testStickerOKResponse(req, `{"msgId":"m-8101","clientId":"c-8101"}`), nil
	})
	// Simulate sendSticker receiving an item with zeroed animation metadata -> MUST NOT clobber cache!
	op := operation{
		action:  "sticker",
		id:      "u42",
		direct:  true,
		sticker: model.StickerItem{ID: 8101, CateID: 42, Type: 2, StickerURL: "https://stc-chat.zdn.vn/s/8101.png"},
	}
	if _, err := sendSticker(t.Context(), client, &op); err != nil {
		t.Fatalf("sendSticker failed: %v", err)
	}
	got, ok := stickerDetails.get(8101)
	if !ok {
		t.Fatal("expected sticker 8101 in stickerDetails")
	}
	if got.TotalFrames != 16 || got.DurationMS != 120 || got.EffectID != 501 || got.Item.Fkey != 3 || got.Item.StickerSprite != rich.Item.StickerSprite || got.Item.StickerGifURL != rich.Item.StickerGifURL {
		t.Fatalf("sendSticker clobbered cached animation metadata: got %+v", got)
	}

	// resolveStickerMeta must also enrich a URL-carrying StickerCard with cached metadata!
	card := &inbox.StickerCard{
		StickerID: "8101",
		CateID:    "42",
		Type:      2,
		URL:       "https://stc-chat.zdn.vn/s/8101.png",
	}
	resolved, st := resolveStickerMeta(card)
	if st != stickerResolveReady || resolved.TotalFrames != 16 || resolved.DurationMS != 120 || resolved.Item.StickerSprite == "" {
		t.Fatalf("resolveStickerMeta failed to enrich card from cache: st=%v meta=%+v", st, resolved)
	}
}

func TestStickerTimelineHoverReplayType1WebPDispose11284AndAllowlist(t *testing.T) {
	oldTextures, oldFrame := textures, frame
	defer func() {
		textures, frame = oldTextures, oldFrame
		stickerMedia.clear()
		stickerDetails.clear()
	}()
	textures = map[key]*tex{}
	frame = 10
	stickerMedia.clear()
	stickerDetails.clear()

	// 1. Timeline hover replay for wire type <= 1 sticker where sc.Animated == false!
	const spriteURL = "sample://sticker/50/5001-sprite.png"
	meta := stickerMeta{
		Item: model.StickerItem{
			ID:            5001,
			CateID:        50,
			Type:          1,
			StickerURL:    "sample://sticker/50/5001.png",
			StickerSprite: spriteURL,
			TotalFrames:   4,
			Duration:      100,
		},
		PackID:      50,
		TotalFrames: 4,
		DurationMS:  100,
	}
	cacheStickerDetailMeta(meta)
	textures[stickerMedia.key(spriteURL)] = &tex{id: 501, w: 64, h: 64, src: rr(0, 0, 64, 64)}
	strip := makeDistinctFramesStrip(64, 64, 4)
	sliced, _ := sliceHorizontalSpriteStrip(strip, 4, 100, 0)
	stickerMedia.registerMemoryWebPAnim(spriteURL, sliced)

	sc := &inbox.StickerCard{
		StickerID: "5001",
		CateID:    "50",
		Type:      1,
		Animated:  false, // wire chat.sticker without URLs has Animated=false!
	}
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	_, _, anim, st := timelineStickerTextureStatus(sc, t0)
	if st != stickerTexReady || !anim {
		t.Fatalf("expected type=1 resolved animated sticker to play automatically: st=%v anim=%v", st, anim)
	}
	animKey := timelineStickerAnimKey(meta)
	pl := stickerMedia.timelineAnim[animKey]
	if pl == nil || !pl.playing {
		t.Fatalf("expected active timeline player for type=1 animated sticker, got %+v", pl)
	}
	// Finish 5 iterations until stopped.
	cur := t0
	for i := 0; i < 30 && !pl.stopped; i++ {
		cur = cur.Add(110 * time.Millisecond)
		pl.Advance(cur)
	}
	if !pl.stopped || pl.playing {
		t.Fatalf("expected player stopped after 5 iterations: stopped=%v playing=%v", pl.stopped, pl.playing)
	}
	// Hover MUST replay immediately even though sc.Animated == false!
	var prevTex *tex
	var srcRect rect
	var isAnim bool
	restarted := timelineStickerHoverAndSync(sc, true, cur.Add(time.Second), &prevTex, &srcRect, &isAnim)
	if !restarted || !pl.playing || pl.stopped || prevTex == nil || !isAnim {
		t.Fatalf("hover replay failed for type=1 sticker: restarted=%v playing=%v stopped=%v tex=%v anim=%v", restarted, pl.playing, pl.stopped, prevTex != nil, isAnim)
	}

	// 2. Animated WebP disposeBg MUST clear to transparent (NOT opaque ANIM bgCol!).
	rawWebP := buildTestAnimatedWebP(16, 16, color.NRGBA{255, 0, 255, 255}, 0, []testANMFFrame{
		{x: 0, y: 0, w: 16, h: 16, durMS: 80, blend: true, disposeBg: true, col: color.NRGBA{200, 30, 30, 255}},
		{x: 8, y: 8, w: 8, h: 8, durMS: 80, blend: true, disposeBg: false, col: color.NRGBA{30, 200, 30, 255}},
	})
	dec, ok := decodeAnimatedWebP(rawWebP)
	if !ok || dec == nil || len(dec.frames) != 2 {
		t.Fatalf("decodeAnimatedWebP failed: ok=%v", ok)
	}
	// Pixel (2,2) was disposed after frame 0 -> MUST be transparent {0,0,0,0}, NOT magenta {255,0,255,255}!
	if px := dec.frames[1].img.NRGBAAt(2, 2); px.A != 0 {
		t.Fatalf("animated WebP disposeBg painted opaque bgCol %+v instead of transparent!", px)
	}

	// 3. tenor.com & zalocdn.com allowlist + stickerGifUrl parsing.
	if got := sanitizeRemoteStickerURL("https://media.tenor.com/abc/fun.gif"); got != "https://media.tenor.com/abc/fun.gif" {
		t.Fatalf("expected tenor.com allowed, got %q", got)
	}
	if got := sanitizeRemoteStickerURL("https://stc.zalocdn.com/stickers/1.webp"); got != "https://stc.zalocdn.com/stickers/1.webp" {
		t.Fatalf("expected zalocdn.com allowed, got %q", got)
	}
	if got := sanitizeRemoteStickerURL("https://evil.example.com/1.png"); got != "" {
		t.Fatalf("expected untrusted host rejected, got %q", got)
	}
	gifRaw := []byte(`{"stickers":[{"id":6001,"cateId":60,"type":1,"stickerUrl":"https://stc.zalocdn.com/thumb.png","stickerGifUrl":"https://media.tenor.com/xyz/wave.gif"}]}`)
	parsed := parseStickerMetaList(gifRaw)
	if len(parsed) != 1 || parsed[0].Item.StickerGifURL != "https://media.tenor.com/xyz/wave.gif" || parsed[0].spriteURL() != "https://media.tenor.com/xyz/wave.gif" {
		t.Fatalf("stickerGifUrl parse mismatch: %+v", parsed)
	}

	// 4. fetchStickerPackItemsCore calls 11284 (category/sticker_detail) FIRST in 1 RTT without calling 11156!
	var hit11156, hit11284 atomic.Int32
	client := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/category/sticker_detail":
			hit11284.Add(1)
			return testStickerOKResponse(req, `{"stickers":[{"id":7101,"cateId":71,"type":2,"totalFrames":8,"duration":100,"stickerSpriteUrl":"https://stc.zalocdn.com/7101.png"}]}`), nil
		case "/api/message/sticker/category/detail":
			hit11156.Add(1)
			return testStickerOKResponse(req, `{}`), nil
		default:
			return testStickerOKResponse(req, `{}`), nil
		}
	})
	items, err := fetchStickerPackItemsCore(t.Context(), client, 71)
	if err != nil || len(items) != 1 || hit11284.Load() != 1 || hit11156.Load() != 0 {
		t.Fatalf("expected 11284-only 1-RTT pack fetch: err=%v len=%d hit11284=%d hit11156=%d", err, len(items), hit11284.Load(), hit11156.Load())
	}

	// 5. stickerPackPreviewPanel hover retry after async sprite download without pointer move!
	const prevSprite = "sample://sticker/50/preview-async.png"
	prevPanel := &stickerPackPreviewPanel{
		packID:   50,
		hoverIdx: -1,
		pack: stickerPackInfo{
			ID:   50,
			Name: "Preview Pack",
			Stickers: []stickerMeta{{
				Item:        model.StickerItem{ID: 5099, CateID: 50, Type: 2, StickerSprite: prevSprite, TotalFrames: 4, Duration: 100},
				PackID:      50,
				TotalFrames: 4,
				DurationMS:  100,
			}},
		},
	}
	W, H = 1000, 700
	dx, dy, dw, dh := prevPanel.drawerRect()
	bodyTop, _, _, pitch, _, leftPad, _ := prevPanel.gridLayout(dx, dy, dw, dh)
	hx, hy := dx+leftPad+pitch/2, bodyTop+pitch/2
	// First hover while sprite is NOT yet loaded -> hoverIdx set, hoverPlayer still nil.
	prevPanel.updateHover(hx, hy)
	if prevPanel.hoverIdx != 0 || prevPanel.hoverPlayer != nil {
		t.Fatalf("expected hoverIdx=0 hoverPlayer=nil before sprite loads, got idx=%d pl=%v", prevPanel.hoverIdx, prevPanel.hoverPlayer)
	}
	// Sprite finishes loading -> calling updateHover at SAME coordinates MUST create hoverPlayer!
	textures[stickerMedia.key(prevSprite)] = &tex{id: 502, w: 64, h: 64, src: rr(0, 0, 64, 64)}
	stickerMedia.registerMemoryWebPAnim(prevSprite, sliced)
	prevPanel.updateHover(hx, hy)
	if prevPanel.hoverPlayer == nil || !prevPanel.hoverPlayer.playing {
		t.Fatalf("stickerPackPreviewPanel failed to start hoverPlayer after sprite arrived at same hoverIdx: %+v", prevPanel.hoverPlayer)
	}
}

func TestStickerPickerContinuousScrollScrollSpyPackBarAndCache(t *testing.T) {
	resetP6BMediaDockTestState(t)
	seedP6BTwoThreads(t)

	// Record 2 recent stickers (1 row of Gần đây) so BOTH Gần đây + Baby Wazu appear together!
	for i := 1; i <= 2; i++ {
		recordRecentSticker(stickerMeta{
			Item:   model.StickerItem{ID: 10 + i, CateID: 201, Type: 1, Text: fmt.Sprintf("Rec %d", i)},
			PackID: 201,
		})
	}

	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p := d.emojis
	sp := p.stickers

	// 1. Search input MUST NOT auto-focus on open (no unrequested blue focus ring!).
	if p.searchFocused {
		t.Fatal("Sticker Picker search box must NOT auto-focus on open")
	}
	if popoverSearchH != 26 || popoverSearchPad != 8 {
		t.Fatalf("expected search height 26px and padding 8px, got h=%d pad=%d", popoverSearchH, popoverSearchPad)
	}
	// Panel anchor matches chatLeft() + 8.
	px, py, pw, ph := p.popoverRect()
	if px != chatLeft()+8 {
		t.Fatalf("expected left-aligned sticker popover at chatLeft()+8 (%d), got %d", chatLeft()+8, px)
	}
	// Viewport height is exact 291px (420 - 47 - 42 - 40).
	_, _, _, _, gridTop, gridH, _ := sp.gridMetrics(p)
	if gridTop != py+89 || gridH != 291 {
		t.Fatalf("expected 291px viewport starting at py+89, got top=%d (py+%d) h=%d", gridTop, gridTop-py, gridH)
	}

	// Build Baby Wazu (16 stickers, including 1 hidden status!=0 and 1 removed sticker!) + Wolfoo Cưng Xiu (12 stickers) + 18 more packs.
	makePack := func(id int, name string, count int, added bool) stickerPackInfo {
		items := make([]stickerMeta, 0, count)
		for i := 1; i <= count; i++ {
			items = append(items, stickerMeta{
				Item:   model.StickerItem{ID: id*100 + i, CateID: id, Type: 1, Text: fmt.Sprintf("%s %d", name, i)},
				PackID: id,
			})
		}
		return stickerPackInfo{ID: id, Name: name, TotalImage: count, Added: added, Stickers: items}
	}
	babyWazu := makePack(201, "Baby Wazu", 16, true)
	// Add 1 hidden (status=1) and 1 removed sticker to verify isHiddenSticker filtering!
	babyWazu.Stickers = append(babyWazu.Stickers,
		stickerMeta{Item: model.StickerItem{ID: 20198, CateID: 201, Status: 1}, PackID: 201},
		stickerMeta{Item: model.StickerItem{ID: 20199, CateID: 201, Status: 0}, PackID: 201},
	)
	sp.setRemovedStickers([]int{20199})

	packs := []stickerPackInfo{
		babyWazu,
		makePack(202, "Wolfoo Cưng Xiu", 12, true),
	}
	owned := []int{201, 202}
	for i := 3; i <= 20; i++ {
		id := 200 + i
		packs = append(packs, makePack(id, fmt.Sprintf("Pack %02d", i), 4, true))
		owned = append(owned, id)
	}
	// Add 12 NEW unowned Store packs so hotStoreCount() == 12 (>9 => "9+" pill badge).
	for i := 1; i <= 12; i++ {
		packs = append(packs, stickerPackInfo{ID: 900 + i, Name: fmt.Sprintf("New %d", i), Status: 1, Added: false})
	}
	sp.packs = packs
	sp.ownedOrder = owned
	sp.selectedPack = stickerPackRecentID
	sp.scrollY = 0
	sp.buildVisualModel(d)

	// 2. Verify hidden/removed stickers were filtered out of flatItems.
	for _, it := range sp.flatItems {
		if it.Item.ID == 20198 || it.Item.ID == 20199 {
			t.Fatalf("hidden/removed sticker %d leaked into picker continuous model", it.Item.ID)
		}
	}

	// 3. Continuous scroll: BOTH Gần đây (y=0, h=24) AND Baby Wazu (y=105, h=24) are visible simultaneously in 291px viewport!
	var sawRecentHdr, sawBabyWazuHdr bool
	for _, row := range sp.visualRows {
		if row.kind == stickerRowHeader && row.y < gridH {
			if row.title == "Gần đây" && row.y == 0 && row.h == 24 {
				sawRecentHdr = true
			}
			if row.title == "Baby Wazu" && row.y == 24+81 && row.h == 24 {
				sawBabyWazuHdr = true
			}
		}
	}
	if !sawRecentHdr || !sawBabyWazuHdr {
		t.Fatalf("expected BOTH Gần đây (y=0) and Baby Wazu (y=105) headers visible in same 291px viewport: recent=%v baby=%v", sawRecentHdr, sawBabyWazuHdr)
	}

	// 4. Scroll-Spy: scrolling down smoothly into Baby Wazu updates selectedPack -> 201, then Wolfoo -> 202!
	sp.scroll(d, p, 9) // +126px -> past Baby Wazu header at y=105
	if sp.selectedPack != 201 {
		t.Fatalf("scroll-spy failed to highlight Baby Wazu (201) at scrollY=%d, got %d", sp.scrollY, sp.selectedPack)
	}
	wolfooY, ok := sp.sectionOffsetY(202)
	if !ok {
		t.Fatal("missing section offset for Wolfoo Cưng Xiu (202)")
	}
	sp.scrollY = wolfooY + 10
	sp.updateScrollSpy(pw)
	if sp.selectedPack != 202 {
		t.Fatalf("scroll-spy failed to highlight Wolfoo Cưng Xiu (202) at scrollY=%d, got %d", sp.scrollY, sp.selectedPack)
	}

	// 5. Exact Bottom Pack Bar parity:
	// - At scroll 0: '<' collapsed to 0px, Clock (42px) is first in scrollable strip, '>' shown (22px), NO pinned mgrRect!
	sp.packBarScroll = 0
	entries := sp.packBarEntries()
	if len(entries) < 3 || entries[0].kind != packBarItemRecent || entries[0].width != 42 ||
		entries[1].kind != packBarItemPack || entries[1].width != 44 ||
		entries[len(entries)-1].kind != packBarItemGear {
		t.Fatalf("bottom pack bar strip order mismatch: first=%+v second=%+v last=%+v", entries[0], entries[1], entries[len(entries)-1])
	}
	layStart := computeStickerPackBarLayoutScrolled(px, py, pw, ph, p.stickerBarHeight(), entries, 0)
	if layStart.showLeft || layStart.leftRect.W != 0 {
		t.Fatalf("'<' arrow must collapse to 0px at start, got showLeft=%v rect=%+v", layStart.showLeft, layStart.leftRect)
	}
	if !layStart.showRight || layStart.rightRect.W != 22 {
		t.Fatalf("'>' arrow must be 22px when packs overflow, got showRight=%v rect=%+v", layStart.showRight, layStart.rightRect)
	}
	if layStart.mgrRect.W != 0 {
		t.Fatalf("permanently pinned '≡' (mgrRect) must be removed, got %+v", layStart.mgrRect)
	}

	// Clicking Clock in bottom pack bar jumps back to Gần đây (scrollY == 0)!
	d.click(int(layStart.recentRect.X+layStart.recentRect.W/2), int(layStart.recentRect.Y+layStart.recentRect.H/2))
	if sp.scrollY != 0 || sp.selectedPack != stickerPackRecentID {
		t.Fatalf("clicking Clock did not scroll back to Gần đây: scrollY=%d selectedPack=%d", sp.scrollY, sp.selectedPack)
	}

	// Scrolling to end: '<' expanded at FAR LEFT (left of strip), '>' collapsed to 0px, trailing Gear opens Manager!
	sp.packBarScroll = layStart.maxScroll
	layEnd := computeStickerPackBarLayoutScrolled(px, py, pw, ph, p.stickerBarHeight(), entries, sp.packBarScroll)
	if !layEnd.showLeft || layEnd.leftRect.X != int32(px+2) || layEnd.leftRect.W != 22 {
		t.Fatalf("'<' arrow must appear at far left when scrolled right: %+v", layEnd)
	}
	if layEnd.showRight || layEnd.rightRect.W != 0 {
		t.Fatalf("'>' arrow must collapse to 0px at right end: %+v", layEnd)
	}
	// Click trailing Gear at end of strip -> opens Pack Manager!
	gearX := layEnd.stripX
	for i := sp.packBarScroll; i < len(entries)-1; i++ {
		gearX += entries[i].width
	}
	d.click(gearX+packBarGearW/2, layEnd.barY+layEnd.footerH/2)
	if sp.view != stickerViewManager {
		t.Fatalf("clicking trailing Gear icon must open Manager view, got view=%d", sp.view)
	}
	if sp.hotStoreCount() != 12 {
		t.Fatalf("expected hotStoreCount == 12, got %d", sp.hotStoreCount())
	}

	// Clicking inside search box focuses it; clicking outside clears focus.
	sp.view = stickerViewMain
	sx, sy, sw, sh, _, _ := popoverSearchMetrics(px, py, pw)
	d.click(sx+sw/2, sy+sh/2)
	if !p.searchFocused {
		t.Fatal("clicking inside search box must focus it")
	}
	d.click(int(layStart.recentRect.X+10), int(layStart.recentRect.Y+10))
	if p.searchFocused {
		t.Fatal("clicking outside search box must clear search focus")
	}

	// 6. SQLite Session Cache MUST NOT truncate owned packs to 4 stickers on restart!
	root := t.TempDir()
	arch, err := openArchive(root, "55001")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	mockClient := testStickerMockClient(t, "55001", func(req *http.Request) (*http.Response, error) {
		return testStickerOKResponse(req, `{}`), nil
	})
	live = true
	remember = true
	local = nil
	online = &network{c: mockClient, archive: arch}
	acct := emojiAccountKey()
	now := time.Now()
	ownedPack16 := makePack(301, "Full Owned Pack", 16, true)
	storePack16 := makePack(302, "Store Preview Pack", 16, false)
	saveStickerSessionCache(acct, []stickerPackInfo{ownedPack16, storePack16}, nil, nil, []int{301}, 5, now)
	// Flush queued SQLite write by closing & reopening archive + clearing memory cache!
	if err := arch.close(); err != nil {
		t.Fatal(err)
	}
	resetStickerSessionCache()
	arch2, err := openArchive(root, "55001")
	if err != nil {
		t.Fatal(err)
	}
	defer arch2.close()
	online = &network{c: mockClient, archive: arch2}
	loaded, fromDisk, ok := loadStickerSessionCacheWithSource(acct, now.Add(time.Minute))
	if !ok || !fromDisk {
		t.Fatalf("expected reload from SQLite disk cache: ok=%v fromDisk=%v", ok, fromDisk)
	}
	var gotOwned, gotStore *stickerPackInfo
	for i := range loaded.Packs {
		switch loaded.Packs[i].ID {
		case 301:
			gotOwned = &loaded.Packs[i]
		case 302:
			gotStore = &loaded.Packs[i]
		}
	}
	if gotOwned == nil || len(gotOwned.Stickers) != 16 || gotOwned.PreviewOnly {
		t.Fatalf("SQLite restart truncated owned pack! got %+v", gotOwned)
	}
	if gotStore == nil || len(gotStore.Stickers) != 4 || !gotStore.PreviewOnly {
		t.Fatalf("expected unowned store preview capped to 4 with PreviewOnly=true, got %+v", gotStore)
	}
	if !sp.packNeedsFullLoad(*gotStore) {
		t.Fatal("PreviewOnly store pack must report packNeedsFullLoad == true")
	}
	// Legacy truncated owned pack (4 stickers out of TotalImage=16, PreviewOnly=false) must self-heal!
	legacyTrunc := stickerPackInfo{ID: 303, Added: true, TotalImage: 16, Stickers: ownedPack16.Stickers[:4]}
	if !sp.packNeedsFullLoad(legacyTrunc) {
		t.Fatal("legacy 4-sticker truncated owned pack must report packNeedsFullLoad == true to self-heal")
	}

	// 7. On TEST_GPU=1, render continuous scroll picker in both Light & Dark modes and verify
	// BOTH "Gần đây" and "Baby Wazu" headers draw in the same viewport WITHOUT any "16 sticker" count!
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	prevTheme := theme
	defer func() {
		dismissSheet()
		stickerMedia.clear()
		theme = prevTheme
	}()
	live = false
	online = nil
	local = nil
	initSDL(true)
	defer shutdown()

	// Re-open clean picker with Gần đây (2 items) + Baby Wazu (16 items) + Wolfoo Cưng Xiu (12 items).
	d2 := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p2 := d2.emojis
	sp2 := p2.stickers
	sp2.packs = packs
	sp2.ownedOrder = owned
	sp2.selectedPack = stickerPackRecentID
	sp2.scrollY = 0
	sp2.packBarScroll = 0
	sp2.buildVisualModel(d2)

	for _, th := range []palette{day, night} {
		theme = th
		clearScaledTextures()
		frame++
		d2.draw()
		sawRecentTex := false
		sawBabyWazuTex := false
		for k := range textures {
			if k.val == "Gần đây" {
				sawRecentTex = true
			}
			if k.val == "Baby Wazu" {
				sawBabyWazuTex = true
			}
			if strings.Contains(k.val, "16 sticker") || strings.Contains(k.val, "2 sticker") {
				t.Fatalf("main sticker picker must NOT render fabricated sticker count %q", k.val)
			}
		}
		if !sawRecentTex || !sawBabyWazuTex {
			t.Fatalf("expected BOTH 'Gần đây' (%v) and 'Baby Wazu' (%v) headers rendered in continuous scroll viewport", sawRecentTex, sawBabyWazuTex)
		}
	}
}
