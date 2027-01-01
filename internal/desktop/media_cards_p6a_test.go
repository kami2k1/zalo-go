package desktop

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// encodeSolidVP8L encodes a valid RFC-9649 lossless VP8L bitstream representing
// a solid w x h RGBA image using single-symbol Huffman codes (0 bits per pixel).
func encodeSolidVP8L(w, h int, c color.NRGBA) []byte {
	var bits uint64
	var nbits uint
	var out bytes.Buffer
	out.WriteByte(0x2f)                                  // VP8L signature
	hdr := uint32(w-1) | (uint32(h-1) << 14) | (1 << 28) // alpha_is_used=1, version=0
	var hb [4]byte
	binary.LittleEndian.PutUint32(hb[:], hdr)
	out.Write(hb[:])

	writeBits := func(val uint32, count uint) {
		bits |= uint64(val) << nbits
		nbits += count
		for nbits >= 8 {
			out.WriteByte(byte(bits & 0xff))
			bits >>= 8
			nbits -= 8
		}
	}
	writeBits(0, 1) // no transforms
	writeBits(0, 1) // no color cache
	writeBits(0, 1) // no meta prefix codes
	// 5 single-symbol simple prefix codes: Green, Red, Blue, Alpha, Distance.
	for _, sym := range []uint32{uint32(c.G), uint32(c.R), uint32(c.B), uint32(c.A), 0} {
		writeBits(1, 1) // simple code
		writeBits(0, 1) // 1 symbol
		writeBits(1, 1) // 8-bit first symbol
		writeBits(sym, 8)
	}
	if nbits > 0 {
		out.WriteByte(byte(bits & 0xff))
	}
	return out.Bytes()
}

type testANMFFrame struct {
	x, y, w, h int
	durMS      int
	blend      bool
	disposeBg  bool
	col        color.NRGBA
}

func buildTestAnimatedWebP(canvasW, canvasH int, bg color.NRGBA, loopCount uint16, frames []testANMFFrame) []byte {
	var body bytes.Buffer
	writeChunk := func(fourCC string, payload []byte) {
		body.WriteString(fourCC)
		var sz [4]byte
		binary.LittleEndian.PutUint32(sz[:], uint32(len(payload)))
		body.Write(sz[:])
		body.Write(payload)
		if len(payload)&1 != 0 {
			body.WriteByte(0)
		}
	}
	putU24 := func(dst []byte, v int) {
		dst[0] = byte(v)
		dst[1] = byte(v >> 8)
		dst[2] = byte(v >> 16)
	}

	// VP8X chunk: alpha (0x10) + animation (0x02)
	var vp8x [10]byte
	vp8x[0] = 0x12
	putU24(vp8x[4:7], canvasW-1)
	putU24(vp8x[7:10], canvasH-1)
	writeChunk("VP8X", vp8x[:])

	// ANIM chunk: BGRA background + loop count
	var anim [6]byte
	anim[0], anim[1], anim[2], anim[3] = bg.B, bg.G, bg.R, bg.A
	binary.LittleEndian.PutUint16(anim[4:6], loopCount)
	writeChunk("ANIM", anim[:])

	for _, fr := range frames {
		vp8l := encodeSolidVP8L(fr.w, fr.h, fr.col)
		var anmf bytes.Buffer
		var hdr [16]byte
		putU24(hdr[0:3], fr.x/2)
		putU24(hdr[3:6], fr.y/2)
		putU24(hdr[6:9], fr.w-1)
		putU24(hdr[9:12], fr.h-1)
		putU24(hdr[12:15], fr.durMS)
		var flags byte
		if !fr.blend {
			flags |= 0x02
		}
		if fr.disposeBg {
			flags |= 0x01
		}
		hdr[15] = flags
		anmf.Write(hdr[:])
		anmf.WriteString("VP8L")
		var sz [4]byte
		binary.LittleEndian.PutUint32(sz[:], uint32(len(vp8l)))
		anmf.Write(sz[:])
		anmf.Write(vp8l)
		if len(vp8l)&1 != 0 {
			anmf.WriteByte(0)
		}
		writeChunk("ANMF", anmf.Bytes())
	}

	var riff bytes.Buffer
	riff.WriteString("RIFF")
	var totalSz [4]byte
	binary.LittleEndian.PutUint32(totalSz[:], uint32(4+body.Len()))
	riff.Write(totalSz[:])
	riff.WriteString("WEBP")
	riff.Write(body.Bytes())
	return riff.Bytes()
}

func buildTestMonoWAV(sampleRate int, samples []int16) []byte {
	dataSize := len(samples) * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(dataSize))
	for _, s := range samples {
		_ = binary.Write(&buf, binary.LittleEndian, s)
	}
	return buf.Bytes()
}

func TestP6AWebPANMFMultiFrameDecoderAndTimelineStickers(t *testing.T) {
	// 1. Multi-frame animated WebP with offsets, alpha blending, disposal & durations.
	raw := buildTestAnimatedWebP(16, 16, color.NRGBA{0, 0, 0, 0}, 0, []testANMFFrame{
		{x: 0, y: 0, w: 16, h: 16, durMS: 60, blend: true, disposeBg: false, col: color.NRGBA{220, 40, 40, 255}},
		{x: 4, y: 4, w: 8, h: 8, durMS: 140, blend: true, disposeBg: true, col: color.NRGBA{40, 80, 220, 128}},
		{x: 8, y: 8, w: 8, h: 8, durMS: 90, blend: false, disposeBg: false, col: color.NRGBA{40, 200, 80, 255}},
	})
	dec, ok := decodeAnimatedWebP(raw)
	if !ok || dec == nil || len(dec.frames) != 3 {
		t.Fatalf("decodeAnimatedWebP failed: ok=%v frames=%d", ok, func() int {
			if dec == nil {
				return 0
			}
			return len(dec.frames)
		}())
	}
	if dec.w != 16 || dec.h != 16 {
		t.Fatalf("unexpected canvas dims %dx%d", dec.w, dec.h)
	}
	if dec.frames[0].duration != 60*time.Millisecond || dec.frames[1].duration != 140*time.Millisecond || dec.frames[2].duration != 90*time.Millisecond {
		t.Fatalf("unexpected frame durations: %v, %v, %v", dec.frames[0].duration, dec.frames[1].duration, dec.frames[2].duration)
	}
	// Frame 0 at (0,0) must be solid red.
	f0p := dec.frames[0].img.NRGBAAt(0, 0)
	if f0p.R != 220 || f0p.G != 40 || f0p.B != 40 || f0p.A != 255 {
		t.Fatalf("frame 0 pixel mismatch: %+v", f0p)
	}
	// Frame 1 at (5,5) must be alpha-blended red+blue (R ~ 130, B ~ 130, A = 255).
	f1p := dec.frames[1].img.NRGBAAt(5, 5)
	if f1p.A != 255 || f1p.R < 110 || f1p.R > 150 || f1p.B < 110 || f1p.B > 150 {
		t.Fatalf("frame 1 alpha-blend pixel mismatch: %+v", f1p)
	}
	// Frame 1 disposed (4..12, 4..12) to transparent -> Frame 2 at (5,5) must be transparent while (0,0) stays red and (10,10) is solid green.
	f2Disposed := dec.frames[2].img.NRGBAAt(5, 5)
	f2Corner := dec.frames[2].img.NRGBAAt(0, 0)
	f2Green := dec.frames[2].img.NRGBAAt(10, 10)
	if f2Disposed.A != 0 {
		t.Fatalf("frame 1 disposal failed, expected transparent at (5,5), got %+v", f2Disposed)
	}
	if f2Corner.R != 220 || f2Corner.A != 255 {
		t.Fatalf("frame 2 untouched corner mismatch: %+v", f2Corner)
	}
	if f2Green.G != 200 || f2Green.A != 255 {
		t.Fatalf("frame 2 green overwrite mismatch: %+v", f2Green)
	}

	// Corrupt/truncated animated WebP fails safely without panic.
	if _, ok := decodeAnimatedWebP([]byte("RIFF\x20\x00\x00\x00WEBPANMF\xff\x00\x00\x00bad")); ok {
		t.Fatal("corrupt animated WebP must fail cleanly")
	}

	// 2. stickerSpritePlayer plays all WebP frames with per-frame durations and auto-stops after interation:5.
	meta := stickerMeta{
		Item: model.StickerItem{ID: 7701, CateID: 42, StickerSprite: "sample://sticker/42/7701.webp"},
		Ext:  stickerExtWebP,
	}
	p := newStickerSpritePlayer(meta, 16, 16, stickerDefaultIterations)
	p.setWebPFrames(meta.Item.StickerSprite, dec)
	t0 := time.Now()
	p.Start(t0)
	if !p.playing || p.totalFrames != 3 || p.CurrentFrame() != 0 {
		t.Fatalf("unexpected initial WebP player state: %+v", p)
	}
	if p.Advance(t0.Add(30 * time.Millisecond)) {
		t.Fatal("WebP frame 0 (60ms) advanced too early")
	}
	if !p.Advance(t0.Add(65*time.Millisecond)) || p.CurrentFrame() != 1 {
		t.Fatalf("expected frame 1 after 65ms, got frame=%d", p.CurrentFrame())
	}
	if p.Advance(t0.Add(140 * time.Millisecond)) {
		t.Fatal("WebP frame 1 (140ms) advanced too early")
	}
	if !p.Advance(t0.Add(210*time.Millisecond)) || p.CurrentFrame() != 2 {
		t.Fatalf("expected frame 2 after 210ms, got frame=%d", p.CurrentFrame())
	}
	// Run out all 5 iterations -> must stop cleanly on frame 0 (fkey).
	cur := t0.Add(210 * time.Millisecond)
	for i := 0; i < 40 && !p.stopped; i++ {
		cur = cur.Add(200 * time.Millisecond)
		p.Advance(cur)
	}
	if !p.stopped || p.playing || p.CurrentFrame() != 0 {
		t.Fatalf("expected auto-stop after %d iterations on frame 0, got stopped=%v playing=%v frame=%d iter=%d",
			stickerDefaultIterations, p.stopped, p.playing, p.CurrentFrame(), p.iterations)
	}

	// 3. stickerContainRect aspect-fits non-square stickers without stretching.
	fit := stickerContainRect(10, 20, 130, 130, 120, 60)
	if fit.W != 130 || fit.H != 65 || fit.X != 10 || fit.Y != 52 {
		t.Fatalf("stickerContainRect stretched non-square sticker: got %+v", fit)
	}

	// 4. timelineStickerHover restarts stopped sticker on hover and pauses offscreen stickers.
	sc := &inbox.StickerCard{
		PackID:    "42",
		CateID:    "42",
		StickerID: "7701",
		SpriteURL: meta.Item.StickerSprite,
		Animated:  true,
	}
	animKey := timelineStickerAnimKey(stickerMetaFromCard(sc))
	stickerMedia.timelineAnim[animKey] = p
	stickerMedia.timelineSeen[animKey] = frame
	defer func() {
		delete(stickerMedia.timelineAnim, animKey)
		delete(stickerMedia.timelineSeen, animKey)
		delete(stickerMedia.timelineHover, animKey)
	}()
	if hasActiveTimelineStickers() {
		t.Fatal("stopped sticker must not report active animation")
	}
	timelineStickerHover(sc, true, cur.Add(time.Second))
	if !p.playing || p.stopped || !hasActiveTimelineStickers() {
		t.Fatalf("hover-to-play did not restart stopped timeline sticker: playing=%v stopped=%v active=%v", p.playing, p.stopped, hasActiveTimelineStickers())
	}
	// Moving frame ahead simulates scrolling offscreen -> tickTimelineStickers pauses it.
	oldFrame := frame
	frame += 5
	defer func() { frame = oldFrame }()
	tickTimelineStickers(cur.Add(2 * time.Second))
	if hasActiveTimelineStickers() || !p.paused {
		t.Fatalf("offscreen sticker must pause to preserve idle CPU: paused=%v active=%v", p.paused, hasActiveTimelineStickers())
	}
}

func TestP6AStickerPackPreviewDrawerAndActions(t *testing.T) {
	oldSheet := sheet
	oldOnline := online
	oldLocal := local
	oldSelected := selected
	defer func() {
		dismissSheet()
		sheet = oldSheet
		online = oldOnline
		local = oldLocal
		selected = oldSelected
		addedStickerPacksMu.Lock()
		clear(addedStickerPacks)
		addedStickerPacksMu.Unlock()
	}()
	dismissSheet()
	online = nil
	local = nil

	// 1. Sample/offline pack preview resolves pack 103 ("Cún năng động", initially not added).
	stMsg := syntheticCard(model.MsgTypeSticker, `{"id":3001,"catId":103,"type":1,"stickerUrl":"sample://sticker/103/3001.png"}`)
	openStickerPackPreview(stMsg, stMsg.Card())
	if sheet == nil || sheet.panel == nil {
		t.Fatal("openStickerPackPreview did not open sheet panel")
	}
	sp, ok := sheet.panel.(*stickerPackPreviewPanel)
	if !ok {
		t.Fatalf("expected *stickerPackPreviewPanel, got %T", sheet.panel)
	}
	if sp.packID != 103 || sp.pack.Name != "Cún năng động" || len(sp.pack.Stickers) != 4 || sp.added {
		t.Fatalf("unexpected sample pack preview state: id=%d name=%q len=%d added=%v", sp.packID, sp.pack.Name, len(sp.pack.Stickers), sp.added)
	}
	// Clicking "Thêm bộ sticker" marks pack as added ("Đã thêm").
	sp.triggerAddPack()
	if !sp.added || !isStickerPackAddedLocal(103) {
		t.Fatal("triggerAddPack did not mark sample pack as added")
	}
	dismissSheet()

	// 2. Live GetCategoryDetail fetch populates pack title & stickers cleanly.
	var sawCategoryDetail bool
	client := testStickerMockClient(t, "777", func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/message/sticker/category/detail":
			sawCategoryDetail = true
			return testStickerOKResponse(req, `{"id":42,"name":"Gấu Trúc Dễ Thương","totalImage":2,"stickers":[{"id":501,"cateId":42,"type":1,"stickerUrl":"https://stc-chat.zdn.vn/501.png"},{"id":502,"cateId":42,"type":2,"stickerUrl":"https://stc-chat.zdn.vn/502.png","stickerSpriteUrl":"https://stc-chat.zdn.vn/502_s.png","totalFrames":6}]}`), nil
		default:
			return testStickerOKResponse(req, `{}`), nil
		}
	})
	pack, err := fetchStickerPackDetailCore(context.Background(), client, 42)
	if err != nil || !sawCategoryDetail || pack.Name != "Gấu Trúc Dễ Thương" || len(pack.Stickers) != 2 {
		t.Fatalf("fetchStickerPackDetailCore mismatch: err=%v saw=%v pack=%+v", err, sawCategoryDetail, pack)
	}

	// 3. Context menu "Xem bộ sticker" in actions.go routes directly to openStickerPackPreview.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm Sticker", 2)
	installGroups(s, 1)
	selected = 0
	live = false
	closeMenu()
	// Use a dummy non-nil local/online gate via local mock pointer? Actually test menu directly with local=nil/online mock.
	online = &network{c: client, ctx: context.Background(), hidden: knownHiddenState()}
	messageMenu(stMsg, 100, 100)
	foundPackAction := false
	for _, it := range menuItems {
		if it.label == "Xem bộ sticker" {
			foundPackAction = true
			it.action()
			break
		}
	}
	closeMenu()
	if !foundPackAction {
		t.Fatal("right-click menu missing 'Xem bộ sticker' item")
	}
	if sheet == nil {
		t.Fatal("clicking 'Xem bộ sticker' did not open pack preview drawer")
	}
	if _, isPack := sheet.panel.(*stickerPackPreviewPanel); !isPack {
		t.Fatalf("expected 'Xem bộ sticker' to open *stickerPackPreviewPanel, got %T", sheet.panel)
	}
}

func TestP6APhotoAlbumVideoGIFParity(t *testing.T) {
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	// 1. Photo dynamic 798x368 bounds, scale-down fit, rich caption w/ inside timestamp & unlock-cap-width.
	widePhoto := syntheticCard(model.MsgTypePhoto, `{"href":"https://f-zalo.zadn.vn/pano.jpg","thumb":"https://t-zalo.zadn.vn/pano.jpg","width":2000,"height":400}`)
	vWide := cardPresentation(widePhoto, widePhoto.Details(), 900)
	if vWide == nil || vWide.w != 798 || vWide.mediaH != 159 {
		t.Fatalf("wide photo should scale up to 798px wide: got %dx%d", vWide.w, vWide.mediaH)
	}
	if photoUseCoverFit(2000, 400, 798, 159) && photoUseCoverFit(2000, 400, 300, 300) {
		t.Fatal("panorama inside square box must use scale-down (contain), not cover")
	}
	tallPhoto := syntheticCard(model.MsgTypePhoto, `{"href":"https://f-zalo.zadn.vn/tall.jpg","thumb":"https://t-zalo.zadn.vn/tall.jpg","width":200,"height":1200,"description":"Đây là chú thích rất dài dành cho ảnh dọc hẹp cần mở rộng khung bóng"}`)
	vTall := cardPresentation(tallPhoto, tallPhoto.Details(), 500)
	if vTall == nil || !vTall.captionHasTime || !vTall.noStamp || vTall.w < 240 {
		t.Fatalf("captioned tall photo should unlock caption width & render inside timestamp: %+v", vTall)
	}

	// 2. Album outer-only 8px/0px corners for N<=10, fitLoss=30 contain, and 15-tile square grid with zero 12-tile cap.
	alb4 := make([]inbox.Message, 4)
	for i := 0; i < 4; i++ {
		alb4[i] = syntheticAlbumPhoto(fmt.Sprintf("a%d", i), "g4", i, 4, 800, 600, false, "", i == 3, i == 0)
	}
	vAlb4 := albumPresentation(alb4, 4, 450)
	if vAlb4 == nil || len(vAlb4.albumTiles) != 4 {
		t.Fatalf("4-tile album failed: %+v", vAlb4)
	}
	hasOuter8, hasInner0 := false, false
	for _, tile := range vAlb4.albumTiles {
		for _, r := range []int{tile.rTL, tile.rTR, tile.rBR, tile.rBL} {
			if r == pcAlbumRadius {
				hasOuter8 = true
			}
			if r == 0 {
				hasInner0 = true
			}
		}
	}
	if !hasOuter8 || !hasInner0 {
		t.Fatalf("expected outer-only 8px/0px corners on 4-tile album: %+v", vAlb4.albumTiles)
	}
	if !vAlb4.albumTiles[3].isVideo {
		t.Fatal("expected video tile preserved inside mixed album")
	}
	if !albumFitLossContain(2400, 400, 100, 100) || albumFitLossContain(800, 600, 120, 90) {
		t.Fatal("albumFitLossContain (pcAlbumFitLoss=30) threshold check failed")
	}

	alb15 := make([]inbox.Message, 15)
	for i := 0; i < 15; i++ {
		alb15[i] = syntheticAlbumPhoto(fmt.Sprintf("sq%d", i), "g15", i, 15, 800, 600, false, "", false, false)
	}
	vAlb15 := albumPresentation(alb15, 15, 450)
	if vAlb15 == nil || len(vAlb15.albumTiles) != 15 || vAlb15.albumTiles[14].moreCount != 0 {
		t.Fatalf("15-tile album must render ALL 15 tiles with zero +N cap: len=%d more=%d", len(vAlb15.albumTiles), vAlb15.albumTiles[len(vAlb15.albumTiles)-1].moreCount)
	}

	// 3. Video dynamic 798x368 bounds & hh:mm:ss duration formatting.
	longVid := syntheticCard(model.MsgTypeVideo, `{"href":"https://v-zalo.zadn.vn/long.mp4","thumb":"https://t-zalo.zadn.vn/long.jpg","width":1920,"height":1080,"duration":3665000}`)
	vVid := cardPresentation(longVid, longVid.Details(), 900)
	if vVid == nil || vVid.badge != "01:01:05" || vVid.mediaH != 368 || vVid.w <= 600 {
		t.Fatalf("video 798x368 + hh:mm:ss mismatch: badge=%q %dx%d", vVid.badge, vVid.w, vVid.mediaH)
	}

	// 4. GIF dynamic 798x368 bounds.
	wideGIF := syntheticCard(model.MsgTypeGIF, `{"href":"https://g-zalo.zadn.vn/wide.gif","thumb":"https://t-zalo.zadn.vn/wide.jpg","width":640,"height":360}`)
	vGIF := cardPresentation(wideGIF, wideGIF.Details(), 800)
	if vGIF == nil || vGIF.w != 640 || vGIF.mediaH != 360 {
		t.Fatalf("GIF dynamic sizing mismatch: %dx%d", vGIF.w, vGIF.mediaH)
	}

	// 5. media_retry invalidates URL, Thumbnail, AND HDURL cleanly.
	oldPreviews := previews
	previews = &avatarCache{
		media: true,
		failures: map[string]avatarFailure{
			"https://t-zalo.zadn.vn/a.jpg":  {attempts: 3, exhausted: true},
			"https://f-zalo.zadn.vn/a.jpg":  {attempts: 3, exhausted: true},
			"https://hd-zalo.zadn.vn/a.jpg": {attempts: 3, exhausted: true},
		},
	}
	defer func() { previews = oldPreviews }()
	hdMsg := syntheticCard(model.MsgTypePhoto, `{"href":"https://f-zalo.zadn.vn/a.jpg","thumb":"https://t-zalo.zadn.vn/a.jpg","params":"{\"hd\":\"https://hd-zalo.zadn.vn/a.jpg\"}"}`)
	if !executeCardSubHit(cardSubHit{msg: hdMsg, action: "media_retry"}, 0, 0) {
		t.Fatal("media_retry execution failed")
	}
	if len(previews.failures) != 0 {
		t.Fatalf("media_retry must clear Thumbnail, URL, and HDURL failures, left=%+v", previews.failures)
	}
}

func TestP6AInlineVoicePlaybackRealWaveformSpeedAndVTT(t *testing.T) {
	inlineVoice.reset()
	resetCardEphemeralState()
	oldSheet := sheet
	defer func() {
		inlineVoice.reset()
		resetCardEphemeralState()
		dismissSheet()
		sheet = oldSheet
	}()
	dismissSheet()

	// 1. Real WAV audio peak extraction (quiet first half, loud second half) + speed PCM resampling.
	samples := make([]int16, 8000*2) // 2s @ 8kHz
	for i := range samples {
		amp := 1500.0
		if i >= len(samples)/2 {
			amp = 24000.0
		}
		samples[i] = int16(amp * math.Sin(2*math.Pi*440*float64(i)/8000.0))
	}
	wav := buildTestMonoWAV(8000, samples)
	pcm, sr, ok := extractWAVMonoS16(wav)
	if !ok || sr != 8000 || len(pcm) != len(samples)*2 {
		t.Fatalf("extractWAVMonoS16 failed: ok=%v sr=%d len=%d", ok, sr, len(pcm))
	}
	peaks := decodeVoiceWaveformPeaks(context.Background(), wav, inlineVoiceWaveBuckets)
	if len(peaks) != inlineVoiceWaveBuckets {
		t.Fatalf("expected %d waveform buckets, got %d", inlineVoiceWaveBuckets, len(peaks))
	}
	if peaks[2] >= peaks[len(peaks)-3] {
		t.Fatalf("real waveform peaks did not reflect quiet->loud envelope: early=%d late=%d peaks=%v", peaks[2], peaks[len(peaks)-3], peaks)
	}
	r1 := resamplePCMForSpeed(pcm, 8000, 8000, 1.0)
	r15 := resamplePCMForSpeed(pcm, 8000, 8000, 1.5)
	r2 := resamplePCMForSpeed(pcm, 8000, 8000, 2.0)
	if !(len(r2) < len(r15) && len(r15) < len(r1)) {
		t.Fatalf("speed resampling lengths invalid: 1x=%d 1.5x=%d 2x=%d", len(r1), len(r15), len(r2))
	}

	// 2. Inline playback (NO modal openClip popup!), globally single-active, pause preservation, seek + drag scrub, speed pill, replay.
	mA := syntheticCard(model.MsgTypeVoice, `{"href":"https://a-zalo.zadn.vn/a.aac","duration":20000}`)
	mA.ID = "voice-A"
	mB := syntheticCard(model.MsgTypeVoice, `{"href":"https://a-zalo.zadn.vn/b.aac","duration":10000}`)
	mB.ID = "voice-B"

	if !toggleVoiceCard(mA, mA.Card()) {
		t.Fatal("toggleVoiceCard(A) failed")
	}
	if sheet != nil {
		t.Fatalf("inline voice playback MUST NOT open modal clipPlayer sheet: %+v", sheet)
	}
	if !inlineVoice.isAnimating() || !timelineMediaAnimating() {
		t.Fatal("playing inline voice must report timelineMediaAnimating() == true")
	}

	// Click + drag scrub on voice A waveform -> updates progress continuously & commits on end.
	if !inlineVoice.startScrub(mA, mA.Card(), rr(100, 20, 177, 26), 144) {
		t.Fatal("startScrub failed")
	}
	if !voiceScrubMotion(189, 25) {
		t.Fatal("voiceScrubMotion should return true while dragging")
	}
	if voicePlayback.progress < 0.45 || voicePlayback.progress > 0.55 {
		t.Fatalf("drag scrub progress expected ~0.50, got %f", voicePlayback.progress)
	}
	if !voiceScrubEnd() {
		t.Fatal("voiceScrubEnd should finish drag")
	}

	// Playing voice B pauses voice A and preserves voice A's ~10s paused position!
	if !toggleVoiceCard(mB, mB.Card()) {
		t.Fatal("toggleVoiceCard(B) failed")
	}
	snapA := inlineVoice.snapshot("voice-A", 20*time.Second, time.Now())
	if snapA.state != inlineVoicePaused || snapA.position < 8*time.Second || snapA.position > 12*time.Second {
		t.Fatalf("voice A paused position not preserved on single-active switch: %+v", snapA)
	}

	// Speed pill cycles 1x -> 1.5x -> 2x -> 1x.
	if got := cycleInlineVoiceSpeed(mB, mB.Card()); got != 1.5 || voiceSpeedLabel(got) != "1.5x" {
		t.Fatalf("expected 1.5x, got %v", got)
	}
	if got := cycleInlineVoiceSpeed(mB, mB.Card()); got != 2.0 || voiceSpeedLabel(got) != "2x" {
		t.Fatalf("expected 2x, got %v", got)
	}
	if got := cycleInlineVoiceSpeed(mB, mB.Card()); got != 1.0 || voiceSpeedLabel(got) != "1x" {
		t.Fatalf("expected 1x, got %v", got)
	}

	// Advancing past duration transitions to inlineVoiceEnded (ReplayBtn state) and stops spinning!
	if !tickInlineVoice(time.Now().Add(15 * time.Second)) {
		t.Fatal("tickInlineVoice should signal redraw on natural completion")
	}
	snapB := inlineVoice.snapshot("voice-B", 10*time.Second, time.Now())
	if snapB.state != inlineVoiceEnded || inlineVoice.isAnimating() {
		t.Fatalf("expected voice B ended state without spinning, got %+v anim=%v", snapB, inlineVoice.isAnimating())
	}
	// Clicking ended voice replays from 0!
	if !toggleVoiceCard(mB, mB.Card()) || !inlineVoice.isAnimating() {
		t.Fatal("replay from ended state failed")
	}
	// Pause to clear animation state.
	toggleVoiceCard(mB, mB.Card())

	// 3. Inline VTT height expansion across processing, error+retry, and success+collapse states.
	tid := activeVoiceVTTThreadID()
	defer clearMessageAITools(tid, mA.ID)
	baseVoice := cardPresentation(mA, mA.Details(), 265)
	if baseVoice.h != 64 {
		t.Fatalf("base voice height = %d, want 64", baseVoice.h)
	}

	aiTools.mu.Lock()
	aiTools.putTranscriptLocked(aiMessageKey(tid, mA.ID), inlineTranscript{
		ThreadID:   tid,
		MsgID:      mA.ID,
		Phase:      v2tAwaitingResult,
		Visible:    true,
		StatusText: "Đang nhận dạng giọng nói…",
	})
	aiTools.mu.Unlock()
	if !hasProcessingInlineVTT() || !timelineMediaAnimating() {
		t.Fatal("processing inline VTT must signal timelineMediaAnimating()")
	}
	procVoice := cardPresentation(mA, mA.Details(), 265)
	if procVoice.h <= baseVoice.h {
		t.Fatalf("processing inline VTT must expand voice bubble height: got %d <= %d", procVoice.h, baseVoice.h)
	}

	aiTools.mu.Lock()
	aiTools.putTranscriptLocked(aiMessageKey(tid, mA.ID), inlineTranscript{
		ThreadID: tid,
		MsgID:    mA.ID,
		Phase:    v2tSuccess,
		Visible:  true,
		Text:     "Xin chào mọi người, hôm nay chúng ta sẽ chốt kế hoạch phát hành bản cập nhật mới với đầy đủ tính năng giọng nói thành chữ trực tiếp trong bong bóng tin nhắn thoại.",
	})
	aiTools.mu.Unlock()
	okVoice := cardPresentation(mA, mA.Details(), 265)
	if okVoice.h <= baseVoice.h+30 {
		t.Fatalf("success inline VTT must expand voice bubble height: got %d", okVoice.h)
	}
	// Toggling VTT hides transcript cleanly back to 64px.
	if !toggleInlineVoiceToText(mA, mA.Card()) {
		t.Fatal("toggleInlineVoiceToText collapse failed")
	}
	collapsedVoice := cardPresentation(mA, mA.Details(), 265)
	if collapsedVoice.h != 64 {
		t.Fatalf("collapsed inline VTT must return to 64px, got %d", collapsedVoice.h)
	}
}

func TestP6AFileCard19SVGsRealProgressAndOSReveal(t *testing.T) {
	resetCardEphemeralState()
	defer resetCardEphemeralState()

	// 1. Verify ALL 19 official YT5n File_*_48_Colored.svg icons map cleanly AND rasterize via loadPCAssetRGBA.
	extCases := []struct {
		ext      string
		isFolder bool
		wantSVG  string
	}{
		{"ai", false, "File_Ai_48_Colored.svg"},
		{"unknownxyz", false, "File_Attachment_48_Colored.svg"},
		{"html", false, "File_Code_48_Colored.svg"},
		{"dmg", false, "File_Dmg_48_Colored.svg"},
		{"", false, "File_Empty_48_Colored.svg"},
		{"xlsx", false, "File_Excel_48_Colored.svg"},
		{"", true, "File_Folder_48_Colored.svg"},
		{"png", false, "File_Image_48_Colored.svg"},
		{"mp4", false, "File_Mov_48_Colored.svg"},
		{"mp3", false, "File_Music_48_Colored.svg"},
		{"pdf", false, "File_Pdf_48_Colored.svg"},
		{"pptx", false, "File_Powerpoint_48_Colored.svg"},
		{"psd", false, "File_Pts_48_Colored.svg"},
		{"sketch", false, "File_Sketch_48_Colored.svg"},
		{"dll", false, "File_System_48_Colored.svg"},
		{"txt", false, "File_Txt_48_Colored.svg"},
		{"docx", false, "File_Word_48_Colored.svg"},
		{"xml", false, "File_Xml_48_Colored.svg"},
		{"zip", false, "File_Zip_48_Colored.svg"},
	}
	seenSVGs := map[string]bool{}
	for _, tc := range extCases {
		got := fileSVGAssetForExt(tc.ext, tc.isFolder)
		if got != tc.wantSVG {
			t.Fatalf("fileSVGAssetForExt(%q, %v) = %q, want %q", tc.ext, tc.isFolder, got, tc.wantSVG)
		}
		seenSVGs[got] = true
		rgba, ok := loadPCAssetRGBA(got, 38, 48)
		if !ok || rgba == nil || rgba.Bounds().Dx() != 38 || rgba.Bounds().Dy() != 48 {
			t.Fatalf("failed to rasterize official file SVG %q at 38x48", got)
		}
	}
	if len(seenSVGs) != 19 {
		t.Fatalf("expected all 19 official File_*_48_Colored.svg covered, got %d", len(seenSVGs))
	}
	// Verify all 5 status tick SVGs + Play-Circle-Opacity.svg rasterize cleanly too.
	for _, name := range []string{
		"media-success-circle.svg",
		"media-auto-downloading.svg",
		"media-expired.svg",
		"media-expired-soon.svg",
		"on-cloud.svg",
		"Play-Circle-Opacity.svg",
	} {
		if rgba, ok := loadPCAssetRGBA(name, 24, 24); !ok || rgba == nil {
			t.Fatalf("failed to rasterize embedded PC SVG %q", name)
		}
	}

	// 2. Extension-preserving filename truncation.
	trimmed := trimPreserveExt("bao_cao_tai_chinh_tong_hop_quy_4_nam_2026_ban_chinh_thuc.xlsx", 160, 14, 1)
	if !strings.HasSuffix(trimmed, ".xlsx") || !strings.Contains(trimmed, "…") {
		t.Fatalf("trimPreserveExt lost extension: %q", trimmed)
	}

	// 3. Compact file card height (73px — NO bottom CTA bar!).
	fm := syntheticCard(model.MsgTypeFile, `{"title":"spec.pdf","href":"https://f-zalo.zadn.vn/spec.pdf","params":"{\"fileSize\":1048576,\"fileExt\":\"pdf\"}"}`)
	vf := cardPresentation(fm, fm.Details(), 420)
	if vf == nil || vf.h != 73 || vf.w != 376 {
		t.Fatalf("expected compact 376x73 file card (no bottom CTA bar), got %dx%d", vf.w, vf.h)
	}

	// 4. safeDownloadAttachment reports real Content-Length byte progress & enforces MD5 checksum.
	payload := bytes.Repeat([]byte("ZaloGoFileChunk!"), 8192) // 128 KiB
	sum := md5.Sum(payload)
	validMD5 := hex.EncodeToString(sum[:])
	mockClient := &http.Client{
		Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			hdr := make(http.Header)
			hdr.Set("Content-Length", fmt.Sprintf("%d", len(payload)))
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(payload)),
				Header:        hdr,
				Request:       r,
				Body:          io.NopCloser(bytes.NewReader(payload)),
			}, nil
		}),
	}
	dir := t.TempDir()
	var progressUpdates int
	var lastWritten, lastTotal int64
	outPath, err := safeDownloadAttachment(context.Background(), mockClient, dir, "spec.pdf", "https://f-zalo.zadn.vn/spec.pdf", maxDownloadBytes, validMD5, func(written, total int64) {
		progressUpdates++
		lastWritten, lastTotal = written, total
	})
	if err != nil {
		t.Fatalf("safeDownloadAttachment failed: %v", err)
	}
	if progressUpdates < 2 || lastWritten != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("expected incremental real progress with ContentLength: updates=%d written=%d total=%d", progressUpdates, lastWritten, lastTotal)
	}
	if _, err := safeDownloadAttachment(context.Background(), mockClient, dir, "bad.pdf", "https://f-zalo.zadn.vn/spec.pdf", maxDownloadBytes, "00000000000000000000000000000000", nil); err != errAttachmentChecksum {
		t.Fatalf("expected errAttachmentChecksum on bad MD5, got %v", err)
	}

	// 5. OS file manager reveal commands + file_open invokes revealInFileManager (NOT confirm() dialog!).
	if exe, args := revealFileCommandForOS("windows", `C:\Users\demo\Downloads\ZaloGo\spec.pdf`); exe != "explorer.exe" || len(args) != 1 || args[0] != `/select,C:\Users\demo\Downloads\ZaloGo\spec.pdf` {
		t.Fatalf("windows reveal cmd mismatch: %s %v", exe, args)
	}
	if exe, args := revealFileCommandForOS("darwin", "/tmp/spec.pdf"); exe != "open" || len(args) != 2 || args[0] != "-R" {
		t.Fatalf("darwin reveal cmd mismatch: %s %v", exe, args)
	}
	if exe, args := revealFileCommandForOS("linux", "/tmp/sub/spec.pdf"); exe != "xdg-open" || len(args) != 1 || args[0] != filepath.Dir("/tmp/sub/spec.pdf") {
		t.Fatalf("linux reveal cmd mismatch: %s %v", exe, args)
	}

	oldStart := revealFileStartFn
	oldSheet := sheet
	defer func() {
		revealFileStartFn = oldStart
		dismissSheet()
		sheet = oldSheet
	}()
	dismissSheet()
	var revealedExe string
	var revealedArgs []string
	revealFileStartFn = func(exe string, args ...string) error {
		revealedExe = exe
		revealedArgs = append([]string(nil), args...)
		return nil
	}
	setFileTransfer(messageStateKey(fm), &fileTransferState{status: fileTransferDone, progress: 100, localPath: outPath})
	if !executeCardSubHit(cardSubHit{msg: fm, action: "file_open"}, 0, 0) {
		t.Fatal("file_open sub-hit returned false")
	}
	if revealedExe == "" || len(revealedArgs) == 0 {
		t.Fatal("file_open did not invoke revealInFileManager")
	}
	if sheet != nil {
		t.Fatalf("file_open MUST NOT pop up confirm() alert sheet: %+v", sheet)
	}
}

func TestP6AMediaCardsSDLRenderHoverAndRoundedCorners(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("SDL scenario")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	timelineTestReset(t)
	inlineVoice.reset()
	resetCardEphemeralState()
	defer func() {
		inlineVoice.reset()
		resetCardEphemeralState()
	}()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm Media 6A", 4)
	installGroups(s, 1)
	live = true
	W, H = 1080, 820

	// Helper to test unhovered vs hovered corner actions on Photo & GIF.
	photoM := syntheticCard(model.MsgTypePhoto, `{"href":"https://f-zalo.zadn.vn/p.jpg","thumb":"https://t-zalo.zadn.vn/p.jpg","hdUrl":"https://hd-zalo.zadn.vn/p.jpg","width":600,"height":400,"description":"Ảnh có link https://zalo.me/pc"}`)
	gifM := syntheticCard(model.MsgTypeGIF, `{"href":"https://g-zalo.zadn.vn/g.gif","thumb":"https://t-zalo.zadn.vn/g.jpg","width":320,"height":240}`)
	vidM := syntheticCard(model.MsgTypeVideo, `{"href":"https://v-zalo.zadn.vn/v.mp4","thumb":"https://t-zalo.zadn.vn/v.jpg","width":640,"height":360,"duration":3665000}`)
	voiceM := syntheticCard(model.MsgTypeVoice, `{"href":"https://a-zalo.zadn.vn/v.aac","duration":35000,"waveform":[15,45,80,35,60,95,20]}`)
	voiceM.ID = "sdl-voice-1"
	fileM := syntheticCard(model.MsgTypeFile, `{"title":"bao-cao-nam-2026-final.xlsx","href":"https://f-zalo.zadn.vn/r.xlsx","params":"{\"fileSize\":2097152,\"fileExt\":\"xlsx\"}"}`)

	tid := activeVoiceVTTThreadID()
	aiTools.mu.Lock()
	aiTools.putTranscriptLocked(aiMessageKey(tid, voiceM.ID), inlineTranscript{
		ThreadID: tid,
		MsgID:    voiceM.ID,
		Phase:    v2tSuccess,
		Visible:  true,
		Text:     "Văn bản nhận dạng trực tiếp trong thẻ thoại.",
	})
	aiTools.mu.Unlock()
	defer clearMessageAITools(tid, voiceM.ID)

	// 1. Unhovered Photo & GIF must NOT emit permanent corner Download / Play-Pause hits.
	for _, th := range []palette{day, night} {
		theme = th
		timelineHasHover = false
		frame++
		resetCardHits()
		vPhoto := cardPresentation(photoM, photoM.Details(), 420)
		vPhoto.draw(40, 40, vPhoto.w)
		for _, h := range cardHits {
			if h.action == "photo_download" || h.action == "media_forward" {
				t.Fatalf("unhovered photo must NOT emit corner %q hit", h.action)
			}
		}

		frame++
		resetCardHits()
		vGIF := cardPresentation(gifM, gifM.Details(), 420)
		vGIF.draw(40, 40, vGIF.w)
		for _, h := range cardHits {
			if h.action == "gif_toggle" {
				t.Fatal("unhovered playing GIF must NOT emit permanent gif_toggle box")
			}
		}

		// Hovered Photo emits BOTH hover-only photo_download and media_forward hits!
		timelineHoverX, timelineHoverY, timelineHasHover = 80, 80, true
		frame++
		resetCardHits()
		vPhoto.draw(40, 40, vPhoto.w)
		var sawDL, sawFwd bool
		for _, h := range cardHits {
			if h.action == "photo_download" {
				sawDL = true
			}
			if h.action == "media_forward" {
				sawFwd = true
			}
		}
		if !sawDL || !sawFwd {
			t.Fatalf("hovered photo missing corner actions: dl=%v fwd=%v", sawDL, sawFwd)
		}

		// Render Video, Voice (with inline VTT + speed pill + playhead), and File (downloading & done).
		frame++
		resetCardHits()
		vVid := cardPresentation(vidM, vidM.Details(), 420)
		vVid.draw(40, 40, vVid.w)

		frame++
		resetCardHits()
		vVoice := cardPresentation(voiceM, voiceM.Details(), 265)
		vVoice.draw(40, 40, vVoice.w)
		var sawToggle, sawSeek, sawSpeed, sawVTT bool
		for _, h := range cardHits {
			switch h.action {
			case "voice_toggle":
				sawToggle = true
			case "voice_seek":
				sawSeek = true
				if h.w < 170 {
					t.Fatalf("voice waveform hit width = %d, want >= 170 (177px spec)", h.w)
				}
			case "voice_speed":
				sawSpeed = true
			case "voice_vtt_toggle":
				sawVTT = true
			}
		}
		if !sawToggle || !sawSeek || !sawSpeed || !sawVTT {
			t.Fatalf("voice card missing sub-hits: toggle=%v seek=%v speed=%v vtt=%v", sawToggle, sawSeek, sawSpeed, sawVTT)
		}

		// File card downloading (8px bar + cancel button) and done (inline open folder button, zero bottom CTA).
		setFileTransfer(messageStateKey(fileM), &fileTransferState{status: fileTransferDownloading, progress: 62})
		frame++
		resetCardHits()
		vFileDL := cardPresentation(fileM, fileM.Details(), 420)
		vFileDL.draw(40, 40, vFileDL.w)
		sawCancel := false
		for _, h := range cardHits {
			if h.action == "file_cancel" {
				sawCancel = true
				if h.w != 24 || h.h != 24 {
					t.Fatalf("expected 24x24 inline file_cancel button, got %dx%d", h.w, h.h)
				}
			}
		}
		if !sawCancel {
			t.Fatal("downloading file card missing inline file_cancel button")
		}

		// Mixed album with failed tile -> failed tile emits media_retry, healthy hovered tile emits album_photo + hover actions.
		albMsgs := []inbox.Message{
			syntheticAlbumPhoto("m0", "mix", 0, 3, 800, 600, false, "", false, true),
			syntheticAlbumPhoto("m1", "mix", 1, 3, 600, 800, false, "", true, false),
			syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/missing-tile.jpg"}`),
		}
		albMsgs[2].ID = "m2"
		oldPreviews := previews
		previews = &avatarCache{media: true}
		previews.recordHTTPFailure(albMsgs[2].Card().URL, true, 404, previews.clock())
		vAlb := albumPresentation(albMsgs, 3, 420)
		frame++
		resetCardHits()
		timelineHasHover = false
		vAlb.draw(40, 40, vAlb.w)
		previews = oldPreviews
		sawTileRetry := false
		for _, h := range cardHits {
			if h.action == "media_retry" && h.msg.ID == "m2" {
				sawTileRetry = true
			}
		}
		if !sawTileRetry {
			t.Fatal("failed album tile must emit media_retry hit")
		}
	}

	// 2. textView.draw registers contiguous byte spans in timelineTextBoxes for selection & hover-only links.
	theme = day
	timelineTextBoxes = timelineTextBoxes[:0]
	txtMsg := inbox.Message{ID: "txt-sel-1", Plain: true, Text: "Xem trang (www.zalo.me/pc) nhé!"}
	tv := textCardPresentation(txtMsg, txtMsg.Details(), 340)
	frame++
	resetCardHits()
	tv.draw(40, 40, tv.w)
	box, ok := timelineFindTextBox("txt-sel-1")
	if !ok || len(box.spans) == 0 || box.fullText == "" {
		t.Fatalf("textView.draw did not register timelineTextBox: ok=%v box=%+v", ok, box)
	}
	foundLinkSpan := false
	for _, sp := range box.spans {
		if sp.startByte < 0 || sp.endByte > len(box.fullText) || box.fullText[sp.startByte:sp.endByte] != sp.text {
			t.Fatalf("span byte mismatch: full=%q span=%+v", box.fullText, sp)
		}
		if sp.isLink && strings.Contains(sp.linkURL, "zalo.me/pc") {
			foundLinkSpan = true
		}
	}
	if !foundLinkSpan {
		t.Fatalf("expected stripped inline link span for (www.zalo.me/pc), got spans=%+v", box.spans)
	}

	// Verify image RGBA rounding helper works smoothly on non-empty images.
	src := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < len(src.Pix); i += 4 {
		src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = 20, 120, 220, 255
	}
	masked := maskImageRoundedCorners(src, 8, 0, 0, 8)
	if masked.RGBAAt(0, 0).A != 0 || masked.RGBAAt(31, 0).A != 255 || masked.RGBAAt(0, 31).A != 0 || masked.RGBAAt(31, 31).A != 255 {
		t.Fatalf("per-corner [8,0,0,8] mask unexpected corner alphas: tl=%d tr=%d bl=%d br=%d",
			masked.RGBAAt(0, 0).A, masked.RGBAAt(31, 0).A, masked.RGBAAt(0, 31).A, masked.RGBAAt(31, 31).A)
	}
}
