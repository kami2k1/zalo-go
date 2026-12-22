package main

import (
	"context"
	"errors"
	"github.com/kami2k1/zalo-api/model"
	"image"
	"net/http"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"zalo-go/internal/inbox"
)

func r4CaptureRect(t *testing.T, r rect) *image.NRGBA {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, int(r.W), int(r.H)))
	check(api.RenderReadPixels(renderer, &r, rgba32, &img.Pix[0], int32(img.Stride)))
	return img
}

type r4RegionStats struct {
	nonBgPixels int
	uniqueRGB   int
	totalPixels int
	dominantRGB [3]uint8
	dominantPct float64
}

func r4AnalyzeRegion(img *image.NRGBA, rx, ry, rw, rh int, bg uint32) r4RegionStats {
	bgR, bgG, bgB := uint8(bg>>16), uint8(bg>>8), uint8(bg)
	counts := map[[3]uint8]int{}
	nonBg := 0
	total := 0
	b := img.Bounds()
	x0, y0 := max(b.Min.X, rx), max(b.Min.Y, ry)
	x1, y1 := min(b.Max.X, rx+rw), min(b.Max.Y, ry+rh)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.NRGBAAt(x, y)
			total++
			rgb := [3]uint8{c.R, c.G, c.B}
			counts[rgb]++
			dr := int(c.R) - int(bgR)
			dg := int(c.G) - int(bgG)
			db := int(c.B) - int(bgB)
			if dr*dr+dg*dg+db*db > 36 {
				nonBg++
			}
		}
	}
	var dom [3]uint8
	domCnt := 0
	for rgb, n := range counts {
		if n > domCnt {
			domCnt = n
			dom = rgb
		}
	}
	pct := 0.0
	if total > 0 {
		pct = float64(domCnt) * 100 / float64(total)
	}
	return r4RegionStats{
		nonBgPixels: nonBg,
		uniqueRGB:   len(counts),
		totalPixels: total,
		dominantRGB: dom,
		dominantPct: pct,
	}
}

func r4DiffImages(a, b *image.NRGBA) (diffPixels int, maxChannelDiff int, meanAbsDiff float64) {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return -1, -1, -1
	}
	bounds := a.Bounds()
	var sum int64
	total := bounds.Dx() * bounds.Dy()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ca := a.NRGBAAt(x, y)
			cb := b.NRGBAAt(x, y)
			dr := absInt(int(ca.R) - int(cb.R))
			dg := absInt(int(ca.G) - int(cb.G))
			db := absInt(int(ca.B) - int(cb.B))
			m := max(dr, max(dg, db))
			if m > 2 {
				diffPixels++
			}
			if m > maxChannelDiff {
				maxChannelDiff = m
			}
			sum += int64(dr + dg + db)
		}
	}
	if total > 0 {
		meanAbsDiff = float64(sum) / float64(total*3)
	}
	return diffPixels, maxChannelDiff, meanAbsDiff
}

func TestR4SquareStaticNeverSlicedToSlivers(t *testing.T) {
	sq := image.NewNRGBA(image.Rect(0, 0, 130, 130))
	for _, tf := range []int{0, 1, 2, 5, 8, 10, 24, 31} {
		if isHorizontalSpriteStrip(130, 130, tf) {
			t.Fatalf("isHorizontalSpriteStrip(130, 130, %d) must be false", tf)
		}
		if sliced, ok := sliceHorizontalSpriteStrip(sq, tf, 45, 0); ok || sliced != nil {
			t.Fatalf("sliceHorizontalSpriteStrip corrupted 130x130 square with totalFrames=%d into slivers: %+v", tf, sliced)
		}
		meta := stickerMeta{
			Item:        model.StickerItem{ID: 1, CateID: 1, Type: 7, TotalFrames: tf, Duration: 45},
			TotalFrames: tf,
			DurationMS:  45,
		}
		pl := newStickerSpritePlayer(meta, 130, 130, 5)
		if !pl.IsStaticFallback() {
			t.Fatalf("newStickerSpritePlayer(130x130, totalFrames=%d) must fall back to static, got frameW=%d", tf, pl.frameW)
		}
	}

	// Real 24-frame (3120x130) & 8-frame (1040x130) horizontal strips MUST slice cleanly!
	strip24 := makeDistinctFramesStrip(130, 130, 24)
	sl24, ok := sliceHorizontalSpriteStrip(strip24, 24, 45, 0)
	if !ok || sl24 == nil || len(sl24.frames) != 24 || sl24.w != 130 || sl24.h != 130 {
		t.Fatalf("expected 3120x130 24-frame strip to slice cleanly, got ok=%v anim=%+v", ok, sl24)
	}
	// MakeDistinctFramesStrip must have transparent corners (A==0) and >2 unique colors (never solid green square!).
	if c := sl24.frames[1].img.NRGBAAt(0, 0); c.A != 0 {
		t.Fatalf("makeDistinctFramesStrip corner pixel must be transparent, got %+v", c)
	}
	st := r4AnalyzeRegion(sl24.frames[1].img, 0, 0, 130, 130, 0xffffff)
	if st.uniqueRGB < 3 {
		t.Fatalf("makeDistinctFramesStrip must render multi-color artwork, not solid square: uniqueRGB=%d", st.uniqueRGB)
	}
}

func TestR4StaticZaloStickerNotMisclassifiedAnimated(t *testing.T) {
	// Real Zalo static stickers (packs 10243, 10235, 10313, etc.) carry type=7/8, ext=0,
	// totalFrames=0 or 1, AND non-empty stickerSpriteUrl returning a 130x130 static PNG.
	for _, tc := range []struct {
		name string
		meta stickerMeta
		want bool
	}{
		{
			name: "real static type=7 frames=1 with spriteUrl",
			meta: stickerMeta{
				Item: model.StickerItem{
					ID: 10001, CateID: 10243, Type: 7, TotalFrames: 1, Ext: 0,
					StickerURL:    "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=10001&size=130",
					StickerSprite: "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=10001&size=130",
				},
				TotalFrames: 1,
			},
			want: false,
		},
		{
			name: "real static type=7 frames=0 with spriteUrl",
			meta: stickerMeta{
				Item: model.StickerItem{
					ID: 50344, CateID: 12556, Type: 7, TotalFrames: 0, Ext: 0,
					StickerURL:    "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=50344&size=130",
					StickerSprite: "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=50344&size=130",
				},
				TotalFrames: 0,
			},
			want: false,
		},
		{
			name: "real animated Wolfoo 24f ext=0",
			meta: stickerMeta{
				Item: model.StickerItem{
					ID: 50725, CateID: 12675, Type: 7, TotalFrames: 24, Duration: 45, Ext: 0,
					StickerURL:    "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=50725&size=130",
					StickerSprite: "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=50725&size=130",
				},
				TotalFrames: 24, DurationMS: 45,
			},
			want: true,
		},
		{
			name: "animated WebP ext=2",
			meta: stickerMeta{
				Item: model.StickerItem{
					ID: 7001, CateID: 104, Type: 7, Ext: 2,
					StickerSprite: "https://zalo-api.zadn.vn/s/7001.webp",
				},
				Ext: stickerExtWebP,
			},
			want: true,
		},
		{
			name: "effect sticker effectId>0",
			meta: stickerMeta{
				Item:     model.StickerItem{ID: 8001, CateID: 102, Type: 7, EffectID: 501},
				EffectID: 501,
			},
			want: true,
		},
	} {
		if got := tc.meta.isAnimated(); got != tc.want {
			t.Fatalf("%s: isAnimated()=%v, want %v", tc.name, got, tc.want)
		}
	}
	b0, ok := builtInStickerMeta(1)
	if !ok || !b0.isAnimated() || b0.Item.StickerGifURL == "" || b0.Item.Type != 7 {
		t.Fatalf("builtInStickerMeta(1) mismatch: ok=%v anim=%v gif=%q type=%d", ok, b0.isAnimated(), b0.Item.StickerGifURL, b0.Item.Type)
	}
}

func TestR4SearchHydrationEnrichesURLlessResults(t *testing.T) {
	stickerDetails.clear()
	defer stickerDetails.clear()

	var hitCat11284, hitDetail11279 atomic.Int32
	client := testStickerMockClient(t, "888", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/search":
			// Exact real Zalo PC /api/message/sticker/search schema: ZERO URLs on search rows!
			return testStickerOKResponse(req, `{"data":[{"cate_id":12832,"sticker_id":101222,"type":7},{"cate_id":12832,"sticker_id":101223,"type":7},{"cate_id":12063,"sticker_id":47912,"type":7}]}`), nil
		case "/api/message/sticker/category/sticker_detail":
			hitCat11284.Add(1)
			return testStickerOKResponse(req, `{"stickers":[
				{"id":101222,"cateId":12832,"type":7,"totalFrames":12,"duration":80,"stickerUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=101222&size=130","stickerSpriteUrl":"https://zalo-api.zadn.vn/api/emoticon/sprite?eid=101222&size=130"},
				{"id":101223,"cateId":12832,"type":7,"totalFrames":1,"stickerUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=101223&size=130","stickerSpriteUrl":"https://zalo-api.zadn.vn/api/emoticon/sprite?eid=101223&size=130"}
			]}`), nil
		case "/api/message/sticker/category/detail":
			return testStickerOKResponse(req, `{"stickers":[]}`), nil
		case "/api/message/sticker/sticker_detail":
			hitDetail11279.Add(1)
			return testStickerOKResponse(req, `{"id":47912,"cateId":12063,"type":7,"totalFrames":8,"duration":100,"stickerUrl":"https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=47912&size=130","stickerSpriteUrl":"https://zalo-api.zadn.vn/api/emoticon/sprite?eid=47912&size=130"}`), nil
		default:
			return testStickerOKResponse(req, `{}`), nil
		}
	})

	items, err := searchStickersCore(t.Context(), client, "hi")
	if err != nil || len(items) != 3 {
		t.Fatalf("searchStickersCore failed: err=%v len=%d", err, len(items))
	}
	for _, it := range items {
		if it.staticURL() == "" || it.spriteURL() == "" {
			t.Fatalf("search result id=%d still missing URLs after hydration: %+v", it.Item.ID, it)
		}
	}
	if items[0].TotalFrames != 12 || !items[0].isAnimated() {
		t.Fatalf("expected hydrated animated item 101222 (12f), got %+v", items[0])
	}
	if items[1].TotalFrames != 1 || items[1].isAnimated() {
		t.Fatalf("expected hydrated static item 101223 (1f), got %+v", items[1])
	}
	if items[2].Item.ID != 47912 || items[2].TotalFrames != 8 || hitDetail11279.Load() == 0 {
		t.Fatalf("expected GetDetail fallback for 47912: item=%+v detailHits=%d", items[2], hitDetail11279.Load())
	}
}

func TestR4CollectMultiBatchPreviewRetryAnchorAndHoverGuard(t *testing.T) {
	// 1. previewFailCount retries up to 3 attempts and resets on selectPack.
	sp := newStickerPanel(0, nil)
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }
	var calls atomic.Int32
	sp.previewFetchFn = func(ctx context.Context, cateID int) ([]stickerMeta, error) {
		n := calls.Add(1)
		if n < 3 {
			return nil, errors.New("transient error")
		}
		return []stickerMeta{{
			Item:   model.StickerItem{ID: cateID*100 + 1, CateID: cateID, Type: 7, StickerURL: "sample://sticker/ok/1.png"},
			PackID: cateID,
		}}, nil
	}
	sp.packs = []stickerPackInfo{
		{ID: 501, Name: "Pack 501", Added: true, TotalImage: 4},
		{ID: 502, Name: "Pack 502", Added: true, TotalImage: 4},
	}
	sp.ownedOrder = []int{501, 502}
	sp.selectedPack = 502
	sp.selectPack(502)

	// Attempt 1 fails transiently -> NOT exhausted yet!
	if !sp.enqueueStorePreview(501) {
		t.Fatal("attempt 1 enqueue failed")
	}
	for wait := time.Now().Add(2 * time.Second); time.Now().Before(wait) && calls.Load() < 1; {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	sp.drainAsync()
	if sp.previewExhausted(501) {
		t.Fatal("pack 501 must NOT be permanently blacklisted after 1 transient failure")
	}
	// Before backoff expires -> gated. After backoff -> retries!
	if sp.enqueueStorePreview(501) {
		t.Fatal("expected backoff gate before retryAt")
	}
	now = now.Add(3 * time.Second)
	if !sp.enqueueStorePreview(501) {
		t.Fatal("attempt 2 should enqueue after backoff")
	}
	for wait := time.Now().Add(2 * time.Second); time.Now().Before(wait) && calls.Load() < 2; {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	sp.drainAsync()

	// Attempt 3 succeeds -> populates pack 501 AND preserves scroll anchor on pack 502!
	now = now.Add(7 * time.Second)
	if !sp.enqueueStorePreview(501) {
		t.Fatal("attempt 3 should enqueue after backoff")
	}
	for wait := time.Now().Add(2 * time.Second); time.Now().Before(wait) && len(sp.findPack(501).Stickers) == 0; {
		sp.drainAsync()
		time.Sleep(15 * time.Millisecond)
	}
	if len(sp.findPack(501).Stickers) != 1 {
		t.Fatalf("expected pack 501 recovered on retry 3, got %d stickers", len(sp.findPack(501).Stickers))
	}
	sec502, ok := sp.sectionOffsetY(502)
	if !ok || sp.scrollY != sec502 {
		t.Fatalf("scroll anchor drifted when pack 501 above expanded: scrollY=%d want=%d (ok=%v)", sp.scrollY, sec502, ok)
	}
	sp.close()

	// 2. collect() skips when activePaintSub != nil!
	prevSub := activePaintSub
	activePaintSub = &sdlSubWindow{}
	if stickerMedia.collect() {
		activePaintSub = prevSub
		t.Fatal("stickerMedia.collect() must NOT upload textures while activePaintSub != nil")
	}
	activePaintSub = prevSub
}

func TestR4PopoutPerTextureStreamingSyncAndTimelineAlive(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("set TEST_GPU=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	prevTheme := theme
	prevW, prevH := W, H
	defer func() {
		stickerMedia.clear()
		stickerDetails.clear()
		theme = prevTheme
		W, H = prevW, prevH
	}()

	W, H = 400, 300
	theme = day
	initSDL(true)
	defer shutdown()

	// 1. Per-texture streamFrame tracking: main tex + pop-out tex sync independently!
	strip := makeDistinctFramesStrip(64, 64, 4)
	sliced, ok := sliceHorizontalSpriteStrip(strip, 4, 80, 0)
	if !ok {
		t.Fatal("slice failed")
	}
	const u = "sample://sticker/r4/popout-sync.png"
	stickerMedia.registerMemoryWebPAnim(u, sliced)
	tMain := stickerMedia.uploadMainThread(u, sliced.frames[0].img)
	if tMain == nil || tMain.id == 0 || !tMain.streamFrameSet || tMain.streamFrame != 0 {
		t.Fatalf("main streaming texture setup mismatch: %+v", tMain)
	}
	subID := api.CreateTexture(renderer, rgba32, 1, 64, 64)
	if subID == 0 {
		t.Fatal("failed to create simulated sub-window texture")
	}
	defer api.DestroyTexture(subID)
	tSub := &tex{id: subID, w: 64, h: 64, pw: 64, ph: 64, src: rr(0, 0, 64, 64), streamFrame: 0, streamFrameSet: true}

	pl := &stickerSpritePlayer{totalFrames: 4, duration: 80 * time.Millisecond, playing: true}
	pl.setAnimFrames(u, sliced, 0, 80)
	pl.frame = 2
	pl.frameDirty = true

	// Sync main first -> updates main to frame 2.
	pl.syncFrameTexture(tMain)
	if tMain.streamFrame != 2 {
		t.Fatalf("main tex streamFrame=%d want 2", tMain.streamFrame)
	}
	// Sync sub AFTER main (when p.frameDirty is already false!) -> MUST STILL update tSub to frame 2!
	pl.syncFrameTexture(tSub)
	if tSub.streamFrame != 2 {
		t.Fatalf("pop-out sub tex froze at frame %d instead of syncing to frame 2!", tSub.streamFrame)
	}

	// 2. drawSticker keeps timelineSeen fresh so animated timeline sticker advances without pausing!
	stickerMedia.clear()
	stickerDetails.clear()
	const tlURL = "sample://sticker/r4/tl-alive.png"
	stickerMedia.registerMemoryImage(tlURL, strip)
	sc := &inbox.StickerCard{
		PackID:          "777",
		CateID:          "777",
		StickerID:       "77701",
		Type:            7,
		SpriteURL:       tlURL,
		Animated:        true,
		TotalFrames:     4,
		FrameDurationMS: 80,
	}
	rawCard := inbox.Card{Type: model.MsgTypeSticker, Sticker: sc}
	cv := &cardView{msg: inbox.Message{ID: "r4-tl-alive", UID: "peer"}, card: rawCard, maxWidth: 280}
	buildStickerCard(cv, rawCard, 280)
	cv.preparePreview()
	if cv.preview == nil || !cv.stickerAnim {
		t.Fatalf("timeline sticker not ready: preview=%v anim=%v", cv.preview != nil, cv.stickerAnim)
	}
	cp := cardPalette{surface: day.bg, fg: day.fg, sub: day.sub, soft: day.soft, accent: day.accent}
	check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
	check(api.RenderClear(renderer))
	cv.drawSticker(20, 20, cv.w, cp)
	img0 := r4CaptureRect(t, rr(20, 20, cv.w, cv.h))
	api.RenderPresent(renderer)

	// Advance multiple frames calling ONLY tickTimelineStickers + drawSticker (NO preparePreview)!
	simNow := time.Now()
	for step := 0; step < 3; step++ {
		simNow = simNow.Add(95 * time.Millisecond)
		frame++
		tickTimelineStickers(simNow)
		check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
		check(api.RenderClear(renderer))
		cv.drawSticker(20, 20, cv.w, cp)
		api.RenderPresent(renderer)
	}
	check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
	check(api.RenderClear(renderer))
	cv.drawSticker(20, 20, cv.w, cp)
	img1 := r4CaptureRect(t, rr(20, 20, cv.w, cv.h))
	api.RenderPresent(renderer)
	diffPx, _, _ := r4DiffImages(img0, img1)
	if diffPx < 200 {
		t.Fatalf("expected visible drawSticker to keep timeline animation alive (diffPx=%d)", diffPx)
	}
}
