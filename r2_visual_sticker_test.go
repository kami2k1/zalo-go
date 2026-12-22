package main

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestR2VisualDirectWriteGrayscaleZeroRainbowFringes(t *testing.T) {
	requireLocalAsset(t, "Zalo-Segoe-UI.ttf")
	// 1. Calibrated pure-Go fallback LUTs match Chrome Real Zalo PC CSS curves.
	if alphaLUTDarkOnLight[0] != 0 || alphaLUTDarkOnLight[255] != 255 {
		t.Fatalf("dark-on-light endpoints broken: %d %d", alphaLUTDarkOnLight[0], alphaLUTDarkOnLight[255])
	}
	if alphaLUTLightOnDark[0] != 0 || alphaLUTLightOnDark[255] != 255 {
		t.Fatalf("light-on-dark endpoints broken: %d %d", alphaLUTLightOnDark[0], alphaLUTLightOnDark[255])
	}
	if mid := alphaLUTDarkOnLight[128]; mid < 130 || mid > 155 {
		t.Fatalf("alphaLUTDarkOnLight[128]=%d, want ~138 (130..155)", mid)
	}
	if mid := alphaLUTLightOnDark[128]; mid < 165 || mid > 185 {
		t.Fatalf("alphaLUTLightOnDark[128]=%d, want ~174 (165..185)", mid)
	}

	if runtime.GOOS != "windows" {
		t.Skip("DirectWrite grayscale verification runs on Windows")
	}
	if !nativeTextAvailable() {
		t.Fatal("expected nativeTextAvailable() == true on Windows")
	}

	samples := []struct {
		name  string
		text  string
		fg    uint32
		bg    uint32
		hasBG bool
	}{
		{"dark-primary", "Hoa Thiên Cốt — Tiếng Việt — Ấ Ế Ứ Ở", night.fg, night.bg, true},
		{"dark-sub", "Truy cập 2 giờ trước · Bạn: Tin nhắn đã bị xóa", night.sub, night.bg, true},
		{"dark-placeholder", "Tìm kiếm · Nhập @, tin nhắn tới Quang Dev", night.soft, night.bg, true},
		{"light-primary", "Quang Dev — Tiếng Việt — Đường phố Hà Nội", day.fg, day.bg, true},
		{"light-sub", "Truy cập 2 giờ trước · Kết quả · tày", day.sub, day.bg, true},
		{"transparent-overlay", "Đã gửi · 01:08 · Hôm nay", white, 0, false},
	}
	for _, sc := range samples {
		for _, scale := range []float64{1.0, 1.25, 1.5} {
			res, ok := nativeRasterPlain(sc.text, 0, 14, scale, sc.fg, sc.bg, sc.hasBG)
			if !ok || res.img == nil || res.pw < 40 || res.ph < 10 {
				t.Fatalf("%s @%.2fx failed: ok=%v pw=%d ph=%d", sc.name, scale, ok, res.pw, res.ph)
			}
			if res.precomp {
				t.Fatalf("%s @%.2fx unexpectedly returned precomp=true (rainbow ClearType must be disabled)", sc.name, scale)
			}
			var seenAlpha [256]bool
			var inked int
			for i := 0; i < len(res.img.Pix); i += 4 {
				r, g, b, a := res.img.Pix[i], res.img.Pix[i+1], res.img.Pix[i+2], res.img.Pix[i+3]
				if a == 0 {
					continue
				}
				inked++
				if r != 255 || g != 255 || b != 255 {
					t.Fatalf("%s @%.2fx chromatic fringe pixel RGBA=(%d,%d,%d,%d)", sc.name, scale, r, g, b, a)
				}
				seenAlpha[a] = true
			}
			unique := 0
			for a := 1; a < 255; a++ {
				if seenAlpha[a] {
					unique++
				}
			}
			if inked < 60 || unique < 80 {
				t.Fatalf("%s @%.2fx expected >=80 smooth grayscale alpha levels (175-level AA), got inked=%d unique=%d", sc.name, scale, inked, unique)
			}
		}
	}
}

func TestR2VisualWideZaloFontIconsUnclipped(t *testing.T) {
	requireLocalAsset(t, "zalo-font.ttf")
	ensureIcons()
	// Measure logical sizes of known wide glyphs in zalo-font.ttf at sz=24.
	endRune, ok := icons["videocall_btn_end"]
	if !ok {
		t.Fatal("missing videocall_btn_end icon")
	}
	camRune, ok := icons["videocall_video_on"]
	if !ok {
		t.Fatal("missing videocall_video_on icon")
	}
	plus5Rune, ok := icons["5_Plus_24_Line"]
	if !ok {
		t.Fatal("missing 5_Plus_24_Line icon")
	}

	endW, endH := iconGlyphLogicalSize(endRune, 24)
	if endW < 55 || endH < 16 {
		t.Fatalf("videocall_btn_end at sz=24 expected wide handset (>=55x16), got %dx%d", endW, endH)
	}
	camW, camH := iconGlyphLogicalSize(camRune, 24)
	if camW < 34 || camH < 18 {
		t.Fatalf("videocall_video_on at sz=24 expected wide camera (>=34x18), got %dx%d", camW, camH)
	}
	p5W, p5H := iconGlyphLogicalSize(plus5Rune, 24)
	if p5W < 30 || p5H < 10 {
		t.Fatalf("5_Plus_24_Line at sz=24 expected wide badge glyph (>=30x10), got %dx%d", p5W, p5H)
	}

	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldLive := W, H, live
	defer func() { W, H, live = oldW, oldH, oldLive }()
	live = false
	W, H = 400, 300
	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("texture leak after wide icon test: %d alive", alive)
		}
	}()

	// lettersFor at sz=24 MUST preserve full unclipped canvas width (>60px, NOT clamped to 28px!).
	tEnd := lettersFor(string(endRune), 2, 24, white, 0, false)
	if tEnd == nil || tEnd.w < 60 || tEnd.pw < 60 {
		t.Fatalf("videocall_btn_end clipped in lettersFor: w=%d h=%d pw=%d ph=%d", tEnd.w, tEnd.h, tEnd.pw, tEnd.ph)
	}
	tCam := lettersFor(string(camRune), 2, 24, white, 0, false)
	if tCam == nil || tCam.w < 36 || tCam.pw < 36 {
		t.Fatalf("videocall_video_on clipped in lettersFor: w=%d h=%d pw=%d ph=%d", tCam.w, tCam.h, tCam.pw, tCam.ph)
	}
	// Verify ico() auto-fits wide icons cleanly inside 48px/30px buttons and icoFit works.
	ico("videocall_btn_end", 100, 100, 22, white)
	ico("videocall_video_on", 180, 100, 22, white)
	icoFit("videocall_btn_end", 260, 100, 26, 20, white)
	ico("5_Plus_24_Line", 320, 100, 16, white)
	api.RenderPresent(renderer)
}

func TestR2VisualSharpPhotosAvatarsAndProgressiveUpgrade(t *testing.T) {
	// 1. decodePreview preserves up to 720px (fixes 1080x2340 bank receipt crushed to 166x360!).
	receipt := image.NewNRGBA(image.Rect(0, 0, 1080, 2340))
	for y := 0; y < 2340; y++ {
		for x := 0; x < 1080; x++ {
			// Crisp horizontal white/dark text bands every 12px.
			c := color.NRGBA{R: 250, G: 250, B: 250, A: 255}
			if (y/12)%2 == 0 && x >= 120 && x < 960 {
				c = color.NRGBA{R: 20, G: 30, B: 45, A: 255}
			}
			receipt.SetNRGBA(x, y, c)
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, receipt); err != nil {
		t.Fatal(err)
	}
	decoded := decodePreview(pngBuf.Bytes())
	if decoded == nil {
		t.Fatal("decodePreview rejected 1080x2340 receipt")
	}
	if decoded.Bounds().Dy() != 720 || decoded.Bounds().Dx() < 320 || decoded.Bounds().Dx() > 340 {
		t.Fatalf("expected 1080x2340 receipt downscaled to ~332x720, got %dx%d", decoded.Bounds().Dx(), decoded.Bounds().Dy())
	}

	// 2. scaleImageHighQuality (box pre-step + CatmullRom) produces sharp downscales for receipts & rounded cards.
	scaled := scaleImageForRounded(decoded, 161, 302, true)
	if scaled == nil || scaled.Bounds() != image.Rect(0, 0, 161, 302) {
		t.Fatalf("scaleImageForRounded failed: %v", scaled)
	}
	// Verify alternating dark/light bands survived downscaling (not blurred into flat gray).
	var minLuma, maxLuma uint8 = 255, 0
	for y := 40; y < 260; y++ {
		px := scaled.NRGBAAt(80, y)
		if px.G < minLuma {
			minLuma = px.G
		}
		if px.G > maxLuma {
			maxLuma = px.G
		}
	}
	if maxLuma-minLuma < 80 {
		t.Fatalf("downscaled receipt lost contrast (min=%d max=%d); expected crisp band contrast >=80", minLuma, maxLuma)
	}

	// 3. avatarTargetSize raised to 96px + box/CatmullRom + srcNRGBA retained on typ=6 textures.
	if avatarTargetSize != 96 {
		t.Fatalf("expected avatarTargetSize=96, got %d", avatarTargetSize)
	}
	if previewTextureLimit != 24 {
		t.Fatalf("expected previewTextureLimit=24, got %d", previewTextureLimit)
	}
	avPNG := makeSolidPNG(t, 480, 480, color.NRGBA{R: 35, G: 145, B: 230, A: 255})
	av := avatarDecode(avPNG)
	if av == nil || av.Bounds() != image.Rect(0, 0, 96, 96) {
		t.Fatalf("avatarDecode expected 96x96, got %v", av)
	}
	if av.NRGBAAt(0, 0).A != 0 || av.NRGBAAt(48, 48).A != 255 || av.NRGBAAt(48, 48).B < 220 {
		t.Fatalf("96x96 avatar mask/color broken: corner=%v center=%v", av.NRGBAAt(0, 0), av.NRGBAAt(48, 48))
	}

	// 4. Progressive photo & OA banner upgrade: Thumbnail placeholder while URL loads, then crisp URL.
	oldTextures, oldPreviews, oldFrame := textures, previews, frame
	defer func() {
		textures, previews, frame = oldTextures, oldPreviews, oldFrame
	}()
	textures = map[key]*tex{}
	previews = &avatarCache{media: true, recentlyUsed: map[string]int{}}
	frame = 10

	const (
		thumbURL  = "https://f120-zpc.zdn.vn/receipt_thumb.jpg"
		fullURL   = "https://f120-zpc.zdn.vn/receipt_full.jpg"
		bannerURL = "https://f120-zpc.zdn.vn/oa_banner_hd.jpg"
		oaThumb   = "https://f120-zpc.zdn.vn/oa_thumb.jpg"
	)
	thumbTex := &tex{id: 101, w: 120, h: 240}
	fullTex := &tex{id: 102, w: 332, h: 720}
	oaThumbTex := &tex{id: 103, w: 160, h: 90}
	oaBannerTex := &tex{id: 104, w: 720, h: 400}

	// Seed ONLY thumbnail first -> cardView shows thumbnail placeholder cleanly without error.
	textures[previews.key(thumbURL)] = thumbTex
	photoView := &cardView{
		maxWidth: 260,
		card: inbox.Card{
			Type:      model.MsgTypePhoto,
			URL:       fullURL,
			Thumbnail: thumbURL,
		},
	}
	photoView.preparePreview()
	if photoView.preview != thumbTex || photoView.state != cardStateReady {
		t.Fatalf("expected progressive Thumbnail placeholder while URL loads: preview=%v state=%v", photoView.preview, photoView.state)
	}
	// Once full URL finishes decoding -> cardView immediately upgrades to full URL texture!
	textures[previews.key(fullURL)] = fullTex
	photoView.preparePreview()
	if photoView.preview != fullTex || photoView.state != cardStateReady {
		t.Fatalf("expected upgrade from Thumbnail to full URL texture: preview=%v state=%v", photoView.preview, photoView.state)
	}

	// Same progressive upgrade for OA BannerURL vs Thumbnail.
	textures[previews.key(oaThumb)] = oaThumbTex
	oaView := &cardView{
		w:        360,
		maxWidth: 360,
		card: inbox.Card{
			Type:      inbox.MsgTypeOA,
			Thumbnail: oaThumb,
			Template:  &inbox.TemplateCard{Format: "oa", BannerURL: bannerURL},
		},
		richData: &richCardMeta{},
	}
	oaView.preparePreview()
	if oaView.preview != oaThumbTex {
		t.Fatalf("OA card did not show Thumbnail placeholder: got %v", oaView.preview)
	}
	textures[previews.key(bannerURL)] = oaBannerTex
	oaView.preparePreview()
	if oaView.preview != oaBannerTex {
		t.Fatalf("OA card did not upgrade to BannerURL: got %v", oaView.preview)
	}

	// Verify typ=6 avatar upload retains srcNRGBA for multi-window sharing.
	avCache := &avatarCache{
		media:        false,
		recentlyUsed: map[string]int{},
		uploadFn: func(k key, im *image.NRGBA) *tex {
			return &tex{id: 201, w: im.Rect.Dx(), h: im.Rect.Dy()}
		},
	}
	avKey := avCache.key("https://s160-ava-talk.zadn.vn/u42.jpg")
	avCache.uploadImage(avKey, av)
	if tx := textures[avKey]; tx == nil || tx.srcNRGBA == nil || tx.srcNRGBA.Bounds() != image.Rect(0, 0, 96, 96) {
		t.Fatalf("typ=6 avatar texture did not retain 96x96 srcNRGBA: %+v", tx)
	}
}

func TestR2StickerTimelineResolutionWithoutURLsAndBuiltInPack0(t *testing.T) {
	oldTextures, oldOnline, oldLocal, oldFrame := textures, online, local, frame
	oldFetch := stickerDetails.fetchFn
	defer func() {
		textures, online, local, frame = oldTextures, oldOnline, oldLocal, oldFrame
		stickerDetails.fetchFn = oldFetch
		stickerMedia.clear()
		resetRecentStickers()
	}()
	textures = map[key]*tex{}
	online, local = nil, nil
	frame = 1
	stickerMedia.clear()
	resetRecentStickers()

	// 1. Wire chat.sticker carrying ONLY {id, catId, type} (ZERO URLs!) resolves asynchronously via GetDetail
	// and NEVER flashes cardStateError ("Chưa tải được") while loading!
	const (
		wireSID    = 77701
		wireCID    = 10042
		wireImgURL = "https://stc-chat.zdn.vn/stickers/10042/77701.png"
	)
	gate := make(chan struct{})
	var getDetailCalls atomic.Int32
	stickerDetails.fetchFn = func(ctx context.Context, sid int) (json.RawMessage, error) {
		getDetailCalls.Add(1)
		<-gate
		return json.RawMessage(`{"id":77701,"cateId":10042,"type":7,"stickerUrl":"http://stc-chat.zdn.vn/stickers/10042/77701.png"}`), nil
	}

	wireCard := &inbox.StickerCard{
		StickerID: model.ID(strconv.Itoa(wireSID)),
		CateID:    model.ID(strconv.Itoa(wireCID)),
		PackID:    model.ID(strconv.Itoa(wireCID)),
		Type:      7,
		Animated:  true,
	}
	cv := &cardView{
		maxWidth: 130,
		card:     inbox.Card{Type: model.MsgTypeSticker, Sticker: wireCard},
		state:    cardStateReady,
	}
	cv.preparePreview()
	if cv.state != cardStateLoading {
		t.Fatalf("URL-less wire sticker must enter cardStateLoading while GetDetail is in-flight (NEVER cardStateError!), got state=%v", cv.state)
	}

	// Pre-register the texture under the https-upgraded URL and release GetDetail.
	textures[stickerMedia.key(wireImgURL)] = &tex{id: 301, w: 130, h: 130, src: rr(0, 0, 130, 130)}
	close(gate)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cv.preparePreview()
		if cv.state == cardStateReady && cv.preview != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if cv.state != cardStateReady || cv.preview == nil || getDetailCalls.Load() != 1 {
		t.Fatalf("wire sticker did not resolve to ready: state=%v preview=%v calls=%d", cv.state, cv.preview != nil, getDetailCalls.Load())
	}

	// 2. Sticker already present in recentStickers resolves in 0ms with 0 GetDetail calls!
	const recentSID = 77702
	const recentURL = "https://stc-chat.zdn.vn/stickers/10042/77702.png"
	recordRecentSticker(stickerMeta{
		Item:   model.StickerItem{ID: recentSID, CateID: wireCID, Type: 1, StickerURL: recentURL},
		PackID: wireCID,
	})
	meta2, rst2 := resolveStickerMeta(&inbox.StickerCard{StickerID: "77702", CateID: "10042", Type: 1})
	if rst2 != stickerResolveReady || meta2.staticURL() != recentURL || getDetailCalls.Load() != 1 {
		t.Fatalf("recent sticker should resolve in 0ms without GetDetail: rst=%v url=%q calls=%d", rst2, meta2.staticURL(), getDetailCalls.Load())
	}

	// 3. Built-in pack 0 (Củ hành, cateId=0, id=1..16) resolves URLs, populates pack 0, and sends without GetDetail!
	pack0 := builtInStickerPack()
	if pack0.ID != 0 || !pack0.BuiltIn || !pack0.Added || pack0.IconURL == "" || len(pack0.Stickers) != 16 {
		t.Fatalf("builtInStickerPack incomplete: id=%d icon=%q count=%d", pack0.ID, pack0.IconURL, len(pack0.Stickers))
	}
	m0, rst0 := resolveStickerMeta(&inbox.StickerCard{StickerID: "5", CateID: "0", PackID: "0", Type: 1})
	if rst0 != stickerResolveReady || m0.staticURL() != "https://stc-chat.zdn.vn/images/stickers/default/thumb/5.png" ||
		m0.spriteURL() != "https://stc-chat.zdn.vn/images/stickers/default/5.gif" {
		t.Fatalf("built-in pack 0 resolution mismatch: rst=%v static=%q sprite=%q", rst0, m0.staticURL(), m0.spriteURL())
	}
	// sendSticker for built-in pack 0 (CateID=0, ID=5) must NOT call GetDetail and must succeed!
	var detailHit atomic.Bool
	mockClient := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker":
			return testStickerOKResponse(req, `{"msgId":"88001","clientId":"cli-p0"}`), nil
		case "/api/message/sticker/sticker_detail":
			detailHit.Store(true)
			return testStickerOKResponse(req, `{}`), nil
		default:
			return testStickerOKResponse(req, `{}`), nil
		}
	})
	defer mockClient.Close()
	op0 := operation{action: "sticker", id: "u99", direct: true, clientID: "cli-p0", sticker: model.StickerItem{ID: 5, CateID: 0, Type: 1}}
	if msgID, err := sendSticker(t.Context(), mockClient, &op0); err != nil || msgID != "88001" || detailHit.Load() {
		t.Fatalf("built-in pack 0 send failed: msgID=%q err=%v detailHit=%v", msgID, err, detailHit.Load())
	}
}

func TestR2StickerRemoveObjectArray21OwnedPacksAndPackBar(t *testing.T) {
	// 1. Live Zalo payload: removeSticker is an array of OBJECTS [{"sticker_id":...}], PLUS 21 owned sticker_cates!
	owned21 := []int{0, 1001, 1002, 1003, 1004, 1005, 1006, 1007, 1008, 1009, 1010, 1011, 1012, 1013, 1014, 1015, 1016, 1017, 1018, 1019, 88888}
	payload := json.RawMessage(`{
		"expired_time": 0,
		"version": 42,
		"removeSticker": [{"sticker_id": 12345, "cate_id": 1001}, {"sticker_id": 67890}],
		"sticker_cates": [0, 1001, 1002, 1003, 1004, 1005, 1006, 1007, 1008, 1009, 1010, 1011, 1012, 1013, 1014, 1015, 1016, 1017, 1018, 1019, "88888"]
	}`)
	st := parsePersonalizedStickerState(payload)
	if st.Version != 42 {
		t.Fatalf("expected version=42, got %d", st.Version)
	}
	if !slices.Equal(st.OrderedIDs, owned21) {
		t.Fatalf("expected all 21 owned packs in order, got %d: %v", len(st.OrderedIDs), st.OrderedIDs)
	}
	if !slices.Equal(st.Removed, []int{12345, 67890}) {
		t.Fatalf("expected removed=[12345 67890] from object array, got %v", st.Removed)
	}
	// Legacy int-array removeSticker must still work too.
	stLegacy := parsePersonalizedStickerState(json.RawMessage(`{"version":3,"removeSticker":[111,222],"sticker_cates":[10,20]}`))
	if stLegacy.Version != 3 || !slices.Equal(stLegacy.OrderedIDs, []int{10, 20}) || !slices.Equal(stLegacy.Removed, []int{111, 222}) {
		t.Fatalf("legacy int-array removeSticker parse failed: %+v", stLegacy)
	}

	// 2. With 21 owned packs in 360px popover, < / > scroll arrows MUST appear (lay.hasArrows == true).
	lay := computeStickerPackBarLayout(0, 0, 360, 420, 38, len(st.OrderedIDs))
	if !lay.hasArrows || lay.maxVisible < 4 || lay.leftRect.W <= 0 || lay.rightRect.W <= 0 {
		t.Fatalf("expected < / > scroll arrows for 21 packs: %+v", lay)
	}

	// 3. Cache key bumped to sticker-catalog/v2 and stickerTextureType uses linear filtering.
	if stickerCatalogPrefKey != "sticker-catalog/v2" {
		t.Fatalf("expected stickerCatalogPrefKey=sticker-catalog/v2, got %q", stickerCatalogPrefKey)
	}
	if !isLinearTexType(stickerTextureType) {
		t.Fatal("stickerTextureType (8) must be linear-filtered in isLinearTexType")
	}

	// 4. Owned pack absent from getAllCate (88888) is hydrated via GetCategoryDetail!
	var hydrated88888 atomic.Bool
	mockClient := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/category/list/v2":
			return testStickerOKResponse(req, `{"categories":[{"id":1001,"name":"Pack 1001"},{"id":1002,"name":"Pack 1002"}]}`), nil
		case "/api/message/sticker/personalized/list":
			return testStickerOKResponse(req, `{"version":9,"removeSticker":[{"sticker_id":55}],"sticker_cates":[0,1001,88888,1002]}`), nil
		case "/api/message/sticker/category/detail":
			hydrated88888.Store(true)
			return testStickerOKResponse(req, `{"id":88888,"name":"Legacy Owned Pack","iconUrl":"https://stc-chat.zdn.vn/88888.png","stickers":[{"id":88801,"cateId":88888,"type":1,"stickerUrl":"https://stc-chat.zdn.vn/88801.png"}]}`), nil
		default:
			return testStickerOKResponse(req, `[]`), nil
		}
	})
	defer mockClient.Close()
	packs, _, _, ownedOrder, ver, err := fetchStickerCatalogStateCore(t.Context(), mockClient)
	if err != nil {
		t.Fatalf("fetchStickerCatalogStateCore: %v", err)
	}
	if ver != 9 || !slices.Equal(ownedOrder, []int{0, 1001, 88888, 1002}) || !hydrated88888.Load() {
		t.Fatalf("expected hydrated 88888 + ver=9: ver=%d order=%v hydrated=%v", ver, ownedOrder, hydrated88888.Load())
	}
	found88888 := false
	for _, pk := range packs {
		if pk.ID == 88888 && pk.Added && pk.Name == "Legacy Owned Pack" && len(pk.Stickers) == 1 {
			found88888 = true
		}
	}
	if !found88888 {
		t.Fatalf("missing hydrated owned pack 88888 in packs: %+v", packs)
	}

	// 5. trimTransparentMarginsNRGBA crops excessive transparent margins on pack icons.
	padded := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	for y := 30; y < 70; y++ {
		for x := 30; x < 70; x++ {
			padded.SetNRGBA(x, y, color.NRGBA{R: 20, G: 20, B: 20, A: 255})
		}
	}
	trimmed := trimTransparentMarginsNRGBA(padded)
	if trimmed.Bounds().Dx() >= 60 || trimmed.Bounds().Dy() >= 60 || trimmed.Bounds().Dx() < 40 {
		t.Fatalf("expected padded 100x100 icon with 40x40 content trimmed to ~42x42, got %dx%d", trimmed.Bounds().Dx(), trimmed.Bounds().Dy())
	}
}

func TestR2GIFZeroEvictionVisibleTilesAndRoundedDynamicBounds(t *testing.T) {
	// 1. Budget & Giphy query-string posterURL fixes.
	if gifCacheDefaultBytes != 24<<20 {
		t.Fatalf("expected gifCacheDefaultBytes=24MiB, got %d", gifCacheDefaultBytes)
	}
	rawWithQuery := "https://media2.giphy.com/media/abc123/200w.gif?cid=790b7611&rid=200w.gif&ct=g"
	wantStatic := "https://media2.giphy.com/media/abc123/200w_s.gif?cid=790b7611&rid=200w.gif&ct=g"
	if got := giphyStaticThumb(rawWithQuery); got != wantStatic {
		t.Fatalf("giphyStaticThumb with query mismatch:\ngot:  %q\nwant: %q", got, wantStatic)
	}
	item := gifItem{
		Thumb:    rawWithQuery,
		Small:    rawWithQuery,
		Preview:  "https://media2.giphy.com/media/abc123/100w_preview.gif",
		Original: "https://media2.giphy.com/media/abc123/giphy.gif",
	}
	if got := item.posterURL(); got != wantStatic {
		t.Fatalf("posterURL must prefer crisp 200w_s.gif over tiny preview, got %q", got)
	}

	// 2. 10 simultaneous visible animated GIFs exceeding maxBytes MUST downgrade oldest visible
	// animated entries to static IN-PLACE with ZERO visible entries deleted (zero flicker / HTTP re-fetch loop!).
	now := time.Unix(1_700_000_000, 0)
	var inWorker atomic.Bool
	_, ops := newGIFTestTexTracker(&inWorker)
	// Each 40x40 8-frame GIF: 8*1600 paletted (12.8KB) + 6400 canvas + 6400 tex ≈ 25.6 KiB animated,
	// downgraded static: 6400 static + 6400 tex = 12.8 KiB.
	// Budget 160 KiB fits 10 static (128 KiB) + 2 animated, so 10 visible GIFs trigger downgrade (NOT deletion!).
	gifBytes := gifTestSimpleBytes(t, 40, 40, 8, 5)
	cache := newGIFCache(gifCacheConfig{
		maxBytes:    160 << 10,
		maxEntries:  24,
		maxTextures: 24,
		texOps:      &ops,
		now:         func() time.Time { return now },
	})
	defer cache.destroyAll()

	var urls [10]string
	for i := range 10 {
		urls[i] = "https://media1.giphy.com/media/vis" + strconv.Itoa(i) + "/200w.gif"
		e := cache.markVisible(urls[i], 1, now)
		if e == nil {
			t.Fatalf("markVisible failed for %d", i)
		}
		e = cache.putRaw(urls[i], gifBytes, now)
		e.visible = true
		e.lastVisibleFrame = 1
	}

	st := cache.stats()
	if st.TotalBytes > cache.maxBytes {
		t.Fatalf("cache exceeded maxBytes: %d > %d", st.TotalBytes, cache.maxBytes)
	}
	if len(cache.entries) != 10 {
		t.Fatalf("expected ZERO visible tiles deleted (all 10 preserved via static downgrade), got %d entries", len(cache.entries))
	}
	downgradedCount := 0
	for i, u := range urls {
		canvas, gen, ok := cache.canvasFor(u)
		if !ok || canvas == nil || gen == 0 {
			t.Fatalf("visible tile %d missing canvas after budget pressure: ok=%v", i, ok)
		}
		if e := cache.entries[u]; e.player == nil && e.static != nil {
			downgradedCount++
		}
	}
	if downgradedCount == 0 {
		t.Fatal("expected oldest visible animated GIFs to downgrade in-place to static under tight maxBytes")
	}

	// 3. evictRoundedDynamicTextures strictly caps typ=19 textures <= 32 (zero texture leak across scrolling!).
	oldTextures, oldFrame := textures, frame
	defer func() { textures, frame = oldTextures, oldFrame }()
	textures = map[key]*tex{}
	for i := 0; i < 100; i++ {
		frame = i + 1
		k := key{typ: roundedDynTexType, size: (165 << 16) | 65, mode: 1, val: "gif-tile:" + strconv.Itoa(i)}
		textures[k] = &tex{w: 165, h: 65, pw: 165, ph: 65, frame: frame}
		evictRoundedDynamicTextures(roundedDynMaxTexEntries)
	}
	dynCount := 0
	for k := range textures {
		if k.typ == roundedDynTexType {
			dynCount++
		}
	}
	if dynCount > roundedDynMaxTexEntries {
		t.Fatalf("roundedDynTexType leaked past cap %d: got %d", roundedDynMaxTexEntries, dynCount)
	}

	// 4. Optional SDL2 live render pass: 8 GIF tiles via drawRoundedDynamicNRGBA + dark-mode pack bar.
	if os.Getenv("TEST_GPU") != "1" {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldLive, oldTheme := W, H, live, theme
	defer func() { W, H, live, theme = oldW, oldH, oldLive, oldTheme }()
	live = false
	W, H = 800, 600
	theme = night
	initSDL(true)
	defer func() {
		shutdown()
		if alive := sdlTexAlive.Load(); alive != 0 {
			t.Fatalf("texture leak after GIF rounded dynamic SDL test: %d alive", alive)
		}
	}()

	frame = 1
	for i := 0; i < 8; i++ {
		canvas, gen, ok := cache.canvasFor(urls[i])
		if !ok {
			t.Fatalf("missing canvas for tile %d", i)
		}
		drawRoundedDynamicNRGBA("gif-tile:"+urls[i], gen, canvas, 16+(i%2)*172, 16+(i/2)*70, 165, 65, 4, 4, 4, 4, true)
	}
	api.RenderPresent(renderer)
}
