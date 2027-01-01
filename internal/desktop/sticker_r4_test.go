package desktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func r4FileSHA256(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(b)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func r4CopyFile(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}

func r4CaptureRect(t *testing.T, r rect) *image.NRGBA {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, int(r.W), int(r.H)))
	check(api.RenderReadPixels(renderer, &r, rgba32, &img.Pix[0], int32(img.Stride)))
	return img
}

func r4SavePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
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

func r4URLSummary(raw string) string {
	if raw == "" {
		return "<empty>"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Sprintf("<parse-err:%v raw=%q>", err, raw)
	}
	if u.RawQuery != "" {
		return fmt.Sprintf("%s://%s%s?%s", u.Scheme, u.Host, u.Path, u.RawQuery)
	}
	return fmt.Sprintf("%s://%s%s", u.Scheme, u.Host, u.Path)
}

func r4URLHost(raw string) string {
	if raw == "" {
		return "<empty>"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "<bad>"
	}
	return u.Host
}

func r4MagicKind(b []byte) string {
	switch {
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		hasANMF := bytes.Contains(b, []byte("ANMF"))
		hasVP8X := bytes.Contains(b, []byte("VP8X"))
		return fmt.Sprintf("WEBP(vp8x=%v,anmf=%v)", hasVP8X, hasANMF)
	case len(b) >= 8 && string(b[0:8]) == "\x89PNG\r\n\x1a\n":
		return "PNG"
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "JPEG"
	case len(b) >= 6 && (string(b[0:6]) == "GIF87a" || string(b[0:6]) == "GIF89a"):
		return "GIF"
	default:
		n := min(16, len(b))
		return fmt.Sprintf("UNKNOWN(%x)", b[:n])
	}
}

func mapKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func probeHTTPAndDecode(t *testing.T, label, rawURL string, meta stickerMeta) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	body, err := stickerMediaResponse(ctx, http.DefaultClient, rawURL, stickerMaxDecodeBytes)
	if err != nil {
		t.Logf("    !!! [%s] stickerMediaResponse ERR=%v url=%s", label, err, r4URLSummary(rawURL))
		probeRawHTTP(t, label+"-raw", rawURL)
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(body, stickerMaxDecodeBytes+1))
	body.Close()
	if err != nil {
		t.Logf("    !!! [%s] read ERR=%v", label, err)
		return false
	}
	magic := r4MagicKind(raw)
	cfg, fmtName, cfgErr := image.DecodeConfig(bytes.NewReader(raw))
	wa, waOK := decodeAnimatedWebP(raw)
	ga, gaOK := decodeAnimatedGIFAsSticker(raw)
	im, hasAlpha := decodeStickerImage(raw)
	var imDim string
	if im != nil {
		imDim = fmt.Sprintf("%dx%d(alpha=%v)", im.Bounds().Dx(), im.Bounds().Dy(), hasAlpha)
	} else {
		imDim = "<nil>"
	}
	var sliceInfo string
	if im != nil && (meta.TotalFrames > 1 || im.Bounds().Dx() >= im.Bounds().Dy()*2) {
		sl, slOK := sliceHorizontalSpriteStrip(im, meta.TotalFrames, meta.DurationMS, meta.Item.Fkey)
		if slOK && sl != nil {
			sliceInfo = fmt.Sprintf("sliced=%df(%dx%d)", len(sl.frames), sl.w, sl.h)
		} else {
			sliceInfo = "sliced=FAIL"
		}
	}
	waFrames := 0
	if wa != nil {
		waFrames = len(wa.frames)
	}
	gaFrames := 0
	if ga != nil {
		gaFrames = len(ga.frames)
	}
	ok := im != nil || waOK || gaOK
	prefix := "OK"
	if !ok {
		prefix = "!!! DECODE_FAIL"
	}
	t.Logf("    [%s] %s bytes=%d magic=%s decodeCfg=%dx%d(%s,err=%v) animWebP=%v(%df) animGIF=%v(%df) decodeSticker=%s %s",
		label, prefix, len(raw), magic, cfg.Width, cfg.Height, fmtName, cfgErr, waOK, waFrames, gaOK, gaFrames, imDim, sliceInfo)
	return ok
}

func probeRawHTTP(t *testing.T, label, rawURL string) {
	t.Helper()
	u := rawURL
	if strings.HasPrefix(u, "//") {
		u = "https:" + u
	} else if strings.HasPrefix(strings.ToLower(u), "http://") {
		u = "https://" + u[len("http://"):]
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Logf("    [%s] raw req err=%v", label, err)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Logf("    [%s] raw GET err=%v", label, err)
		return
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	t.Logf("    [%s] raw GET status=%d ct=%q cl=%d read=%d magic=%s loc=%q",
		label, resp.StatusCode, resp.Header.Get("Content-Type"), resp.ContentLength, len(b), r4MagicKind(b), resp.Header.Get("Location"))
}

func TestR4LiveDeepProbe(t *testing.T) {
	if os.Getenv("LIVE_STICKER_PROBE") != "1" {
		t.Skip("set LIVE_STICKER_PROBE=1")
	}
	if os.Getenv("TEST_GPU") != "1" {
		t.Fatal("TEST_GPU=1 required")
	}

	cookiesSrc := os.Getenv("ZALO_TEST_SESSION_FILE")
	if cookiesSrc == "" {
		t.Skip("set ZALO_TEST_SESSION_FILE for this opt-in diagnostic")
	}
	wantSHA := r4FileSHA256(t, cookiesSrc)
	beforeSHA := r4FileSHA256(t, cookiesSrc)
	if beforeSHA != wantSHA {
		t.Fatal("test session changed before probe")
	}
	defer func() {
		afterSHA := r4FileSHA256(t, cookiesSrc)
		if afterSHA != wantSHA {
			t.Error("test session changed during probe")
		}
	}()

	scratchDir := t.TempDir()
	scratchCookies := filepath.Join(scratchDir, "cookies.json")
	r4CopyFile(t, cookiesSrc, scratchCookies)

	outDir := t.TempDir()
	prefix := os.Getenv("R4_PNG_PREFIX")
	if prefix == "" {
		prefix = "before"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	client, err := zalo.NewClient(zalo.Config{
		SessionFile:  scratchCookies,
		SessionCodec: sessionProtection(),
		Output:       io.Discard,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	if err := client.Auth.RefreshSession(ctx); err != nil {
		t.Fatalf("RefreshSession: %v", err)
	}
	t.Logf("Session refreshed OK (read-only scratch copy)")

	// =========================================================================
	// STAGE 1: Audit ALL 28 owned packs + Pack 0 + Store catalog URL/format coverage
	// =========================================================================
	packs, rec, effects, ownedOrder, persVer, removed, catErr := fetchStickerCatalogStateFullCore(ctx, client)
	t.Logf("Catalog: err=%v packs=%d rec=%d effects=%d ownedOrder=%d ver=%d removed=%d",
		catErr, len(packs), len(rec), len(effects), len(ownedOrder), persVer, len(removed))
	t.Logf("ownedOrder=%v", ownedOrder)

	packByID := map[int]stickerPackInfo{}
	for _, pk := range packs {
		packByID[pk.ID] = pk
	}

	// Check Pack 0 ("Củ hành") static & gif URLs live!
	if b0, ok := builtInStickerMeta(1); ok {
		t.Logf("Pack 0 builtIn[1]: static=%q sprite=%q icon=%q", b0.staticURL(), b0.spriteURL(), builtInStickerPackIconURL)
		probeHTTPAndDecode(t, "pack0-icon", builtInStickerPackIconURL, stickerMeta{})
		probeHTTPAndDecode(t, "pack0-static1", b0.staticURL(), b0)
		probeHTTPAndDecode(t, "pack0-gif1", b0.spriteURL(), b0)
	}

	// Fetch ALL owned packs' sticker lists and inspect EVERY format/ext/type/URL!
	type fmtBucket struct {
		count   int
		example stickerMeta
	}
	buckets := map[string]*fmtBucket{}
	rejectedURLs := 0
	iconFails := 0
	emptyPacks := 0
	var sampleAnimStrip stickerMeta
	var sampleAnimWebP stickerMeta
	var sampleWideStrip stickerMeta
	var allOwnedLoaded []stickerPackInfo

	for _, cid := range ownedOrder {
		pk := packByID[cid]
		if cid == 0 {
			pk = builtInStickerPack()
			allOwnedLoaded = append(allOwnedLoaded, pk)
			continue
		}
		// Probe icon URL
		if pk.IconURL == "" {
			t.Logf("  !!! Owned pack %d (%q) has EMPTY IconURL (ThumbURL=%q)", cid, pk.Name, pk.ThumbURL)
		}
		typed, errTyped := client.Sticker.GetCategoryStickers(ctx, cid)
		core, errCore := fetchStickerPackItemsCore(ctx, client, cid)
		if errCore != nil || len(core) == 0 {
			emptyPacks++
			t.Logf("  !!! Owned pack %d (%q) failed/empty: typedErr=%v typedN=%d coreErr=%v coreN=%d", cid, pk.Name, errTyped, len(typed), errCore, len(core))
			continue
		}
		pk.Stickers = core
		pk.Added = true
		allOwnedLoaded = append(allOwnedLoaded, pk)

		// Check if any typed URLs got dropped by sanitizeRemoteStickerURL
		for _, it := range typed {
			for _, u := range []string{it.StickerURL, it.StickerWebp, it.StickerSprite, it.StickerGifURL} {
				if u != "" && sanitizeRemoteStickerURL(u) == "" {
					rejectedURLs++
					if rejectedURLs <= 10 {
						t.Logf("  !!! REJECTED URL in pack %d sid=%d: %q", cid, it.ID, u)
					}
				}
			}
		}

		// Classify every sticker
		packMaxFrames := 0
		packExtSet := map[int]int{}
		for _, m := range core {
			packExtSet[m.Ext]++
			if m.TotalFrames > packMaxFrames {
				packMaxFrames = m.TotalFrames
			}
			key := fmt.Sprintf("ext=%d|type=%d|src=%d|frames>1=%v|hasWebp=%v|hasSprite=%v|hasGif=%v|host=%s",
				m.Ext, m.Item.Type, m.Source, m.TotalFrames > 1, m.Item.StickerWebp != "", m.Item.StickerSprite != "", m.Item.StickerGifURL != "", r4URLHost(m.staticURL()))
			b := buckets[key]
			if b == nil {
				b = &fmtBucket{example: m}
				buckets[key] = b
			}
			b.count++
			if sampleAnimStrip.Item.ID == 0 && m.Ext == 0 && m.TotalFrames >= 10 && m.spriteURL() != "" {
				sampleAnimStrip = m
			}
			if m.Ext == 0 && m.TotalFrames > sampleWideStrip.TotalFrames && m.spriteURL() != "" {
				sampleWideStrip = m
			}
			if sampleAnimWebP.Item.ID == 0 && (m.Ext == 2 || m.Item.StickerWebp != "") {
				sampleAnimWebP = m
			}
		}
		t.Logf("  Owned pack %d (%q): n=%d maxFrames=%d exts=%v iconHost=%s", cid, pk.Name, len(core), packMaxFrames, packExtSet, r4URLHost(pk.IconURL))
	}

	t.Logf("=== OWNED PACKS SUMMARY: loaded=%d/%d empty=%d rejectedURLs=%d iconFails=%d ===",
		len(allOwnedLoaded), len(ownedOrder), emptyPacks, rejectedURLs, iconFails)
	// Test HTTP + decode for EVERY distinct format bucket!
	bucketKeys := make([]string, 0, len(buckets))
	for k := range buckets {
		bucketKeys = append(bucketKeys, k)
	}
	sort.Strings(bucketKeys)
	for _, bk := range bucketKeys {
		b := buckets[bk]
		m := b.example
		t.Logf("  BUCKET [%s] count=%d ex=(id=%d cate=%d frames=%d dur=%d fkey=%d ver=%d)",
			bk, b.count, m.Item.ID, m.cateID(), m.TotalFrames, m.DurationMS, m.Item.Fkey, m.Version)
		if m.staticURL() != "" {
			probeHTTPAndDecode(t, "bucket-static-"+strconv.Itoa(m.Item.ID), m.staticURL(), m)
		}
		if m.spriteURL() != "" && m.spriteURL() != m.staticURL() {
			probeHTTPAndDecode(t, "bucket-sprite-"+strconv.Itoa(m.Item.ID), m.spriteURL(), m)
		}
	}

	// Also probe 5 random Store packs (especially newest ones at front of storePacks) for ext=2 WebP stickers!
	t.Logf("=== STORE PACKS WEB-P / NEW FORMAT PROBE ===")
	spTmp := newStickerPanelForThread(0, "", nil)
	spTmp.packs = packs
	storeList := spTmp.storePacks()
	t.Logf("Total storePacks=%d", len(storeList))
	for i := 0; i < min(6, len(storeList)); i++ {
		pk := storeList[i]
		items, err := fetchStickerPackItemsCore(ctx, client, pk.ID)
		if err != nil || len(items) == 0 {
			t.Logf("  Store[%d] id=%d (%q) err=%v n=%d", i, pk.ID, pk.Name, err, len(items))
			continue
		}
		m0 := items[0]
		t.Logf("  Store[%d] id=%d (%q): n=%d [0]=(id=%d ext=%d type=%d frames=%d dur=%d webp=%q sprite=%q url=%q)",
			i, pk.ID, pk.Name, len(items), m0.Item.ID, m0.Ext, m0.Item.Type, m0.TotalFrames, m0.DurationMS,
			m0.Item.StickerWebp, m0.Item.StickerSprite, m0.Item.StickerURL)
		if sampleAnimWebP.Item.ID == 0 && (m0.Ext == 2 || m0.Item.StickerWebp != "") {
			sampleAnimWebP = m0
		}
		if i < 3 {
			if m0.staticURL() != "" {
				probeHTTPAndDecode(t, fmt.Sprintf("store%d-static", pk.ID), m0.staticURL(), m0)
			}
			if m0.spriteURL() != "" {
				probeHTTPAndDecode(t, fmt.Sprintf("store%d-sprite", pk.ID), m0.spriteURL(), m0)
			}
		}
	}

	// =========================================================================
	// STAGE 2: Real Chat Sticker Message Probe (Strictly Read-Only, ZERO PII!)
	// =========================================================================
	type realStickerFound struct {
		source string
		msg    model.Message
	}
	var foundStickers []realStickerFound
	seenSIDs := map[string]bool{}
	collectStickerMsgs := func(src string, msgs []model.Message) {
		for _, m := range msgs {
			if m.MsgType == model.MsgTypeSticker {
				key := string(m.RawContent)
				if !seenSIDs[key] {
					seenSIDs[key] = true
					foundStickers = append(foundStickers, realStickerFound{source: src, msg: m})
				}
			}
		}
	}

	// 2a. Check Cloud (My Documents) using GlobalMsgID = zalo.MaxCloudMsgID!
	selfID := client.SelfID()
	if !selfID.IsEmpty() {
		page, err := client.Cloud.FetchRecentV2(ctx, zalo.CloudHistoryReq{
			GroupID:     selfID,
			GlobalMsgID: zalo.MaxCloudMsgID,
			Count:       50,
		})
		t.Logf("Cloud FetchRecentV2(self, MaxCloudMsgID): err=%v msgs=%d isOld=%v hasMore=%v", err, len(page.Messages), page.IsOld, page.HasMore)
		collectStickerMsgs("cloud-recent", page.Messages)
		if err == nil && len(page.Messages) == 0 && page.IsOld {
			oldPage, oerr := client.Cloud.FetchOldV2(ctx, zalo.CloudHistoryReq{
				GroupID:     selfID,
				GlobalMsgID: zalo.MaxCloudMsgID,
				Count:       50,
			})
			t.Logf("Cloud FetchOldV2(self, MaxCloudMsgID): err=%v msgs=%d", oerr, len(oldPage.Messages))
			collectStickerMsgs("cloud-old", oldPage.Messages)
		}
	}

	// 2b. Scan up to 25 groups strictly read-only with GlobalMsgID = zalo.MaxCloudMsgID! (ZERO PII logged!)
	if len(foundStickers) < 3 {
		if rawGroups, gErr := client.Group.ListV4(ctx); gErr == nil && len(rawGroups) > 0 {
			var gWrap struct {
				GridVerMap map[string]string `json:"gridVerMap"`
			}
			_ = json.Unmarshal(decodeObject(unwrapJSONQuoted(rawGroups)), &gWrap)
			gids := make([]string, 0, len(gWrap.GridVerMap))
			for gid := range gWrap.GridVerMap {
				gids = append(gids, gid)
			}
			sort.Strings(gids)
			checked := 0
			totalMsgs := 0
			msgTypeCounts := map[model.MsgType]int{}
			for _, gid := range gids {
				if checked >= 25 || len(foundStickers) >= 5 {
					break
				}
				checked++
				page, err := client.Cloud.FetchRecentV2(ctx, zalo.CloudHistoryReq{
					GroupID:     model.ID(gid),
					GlobalMsgID: zalo.MaxCloudMsgID,
					Count:       50,
				})
				if err != nil {
					continue
				}
				msgs := page.Messages
				if len(msgs) == 0 && page.IsOld {
					if op, oerr := client.Cloud.FetchOldV2(ctx, zalo.CloudHistoryReq{
						GroupID:     model.ID(gid),
						GlobalMsgID: zalo.MaxCloudMsgID,
						Count:       50,
					}); oerr == nil {
						msgs = op.Messages
					}
				}
				totalMsgs += len(msgs)
				for _, m := range msgs {
					msgTypeCounts[m.MsgType]++
				}
				collectStickerMsgs(fmt.Sprintf("group#%d", checked), msgs)
			}
			t.Logf("Scanned %d groups (%d total msgs); msgTypes=%v; found real chat.sticker=%d", checked, totalMsgs, msgTypeCounts, len(foundStickers))
		}
	}

	var realTimelineCards []*inbox.StickerCard
	for i, fs := range foundStickers {
		if i >= 5 {
			break
		}
		sanitized := model.Message{
			MsgID:       model.ID(fmt.Sprintf("probe-msg-%d", i)),
			CliMsgID:    fmt.Sprintf("probe-cli-%d", i),
			MsgType:     fs.msg.MsgType,
			RawContent:  fs.msg.RawContent,
			TimestampMS: 1700000000000,
		}
		var rcMap map[string]json.RawMessage
		if json.Unmarshal(decodeObject(unwrapJSONQuoted(sanitized.RawContent)), &rcMap) == nil {
			t.Logf("Real chat.sticker[%d] (%s): RawContent keys=%v id=%s catId=%s cateId=%s type=%s ext=%s totalFrames=%s duration=%s stickerUrl=%s stickerSpriteUrl=%s stickerWebpUrl=%s",
				i, fs.source, mapKeys(rcMap), string(rcMap["id"]), string(rcMap["catId"]), string(rcMap["cateId"]),
				string(rcMap["type"]), string(rcMap["ext"]), string(rcMap["totalFrames"]), string(rcMap["duration"]),
				string(rcMap["stickerUrl"]), string(rcMap["stickerSpriteUrl"]), string(rcMap["stickerWebpUrl"]))
		} else {
			t.Logf("Real chat.sticker[%d] (%s): RawContent len=%d (non-object)", i, fs.source, len(sanitized.RawContent))
		}
		imsg := inbox.Message{
			ID:       sanitized.MsgID.String(),
			ClientID: sanitized.CliMsgID,
			UID:      "synthetic-peer",
			At:       sanitized.TimestampMS,
			Extra:    inbox.Metadata(sanitized),
		}
		cv := cardPresentation(imsg, imsg.Details(), 280)
		if cv == nil || cv.card.Sticker == nil {
			t.Logf("  !!! cardPresentation returned nil StickerCard for real chat.sticker[%d]!", i)
			continue
		}
		sc := cv.card.Sticker
		realTimelineCards = append(realTimelineCards, sc)
		t.Logf("  Parsed StickerCard[%d]: sid=%q cid=%q pid=%q type=%d anim=%v frames=%d dur=%d ext=%d url=%q sprite=%q animURL=%q gif=%q",
			i, sc.StickerID, sc.CateID, sc.PackID, sc.Type, sc.Animated, sc.TotalFrames, sc.FrameDurationMS, sc.Ext,
			sc.URL, sc.SpriteURL, sc.AnimURL, sc.GifURL)
		if sid, err := strconv.Atoi(sc.StickerID.String()); err == nil && sid > 0 {
			detRaw, detErr := client.Sticker.GetDetail(ctx, sid)
			if detErr != nil {
				t.Logf("  !!! GetDetail(%d) err=%v", sid, detErr)
			} else if dm, ok := parseStickerDetailMeta(detRaw); ok {
				t.Logf("  GetDetail(%d) -> parseStickerDetailMeta OK: cate=%d type=%d ext=%d frames=%d dur=%d fkey=%d ver=%d static=%q sprite=%q anim=%q",
					sid, dm.cateID(), dm.Item.Type, dm.Ext, dm.TotalFrames, dm.DurationMS, dm.Item.Fkey, dm.Version,
					dm.staticURL(), dm.spriteURL(), dm.animURL())
				if dm.staticURL() != "" {
					probeHTTPAndDecode(t, fmt.Sprintf("realmsg%d-static", i), dm.staticURL(), dm)
				}
				if dm.spriteURL() != "" {
					probeHTTPAndDecode(t, fmt.Sprintf("realmsg%d-sprite", i), dm.spriteURL(), dm)
				}
			} else {
				t.Logf("  !!! GetDetail(%d) parseStickerDetailMeta FAILED! raw=%s", sid, string(detRaw[:min(400, len(detRaw))]))
			}
		}
	}

	// =========================================================================
	// STAGE 3: Cold Real SDL2 Render (Bootstrap -> Continuous Scroll -> Real Animated Hover & Timeline!)
	// =========================================================================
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
		stickerDetails.clear()
		theme = prevTheme
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		selected, people = prevSelected, prevPeople
		W, H = prevW, prevH
		resetRecentStickers()
		resetPrivateEmojiPrefs()
	}()

	W, H = 500, 520
	theme = day
	live = true
	remember = false
	local = nil
	var wg sync.WaitGroup
	online = &network{c: client, ctx: ctx, wg: &wg}
	defer func() {
		cancel()
		wg.Wait()
	}()

	initSDL(true)
	defer shutdown()

	store := inbox.NewPrivate()
	defer store.Close()
	store.DescribeFriend("999001", "Synthetic Peer", "")
	installGroups(store, 16)
	selected = 0

	stickerMedia.clear()
	stickerDetails.clear()
	resetRecentStickers()

	// 3a. Cold stickerPanel.bootstrap(d, "") — real live catalog + real preloadOwnedPacks!
	d := openUnifiedPopover(popoverTabSticker, 0, true, "")
	p := d.emojis
	sp := p.stickers
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	now := t0
	sp.nowFn = func() time.Time { return now }

	px, py, pw, ph := p.popoverRect()
	// Pump until catalog loaded AND first 5 owned packs have stickers AND images finish downloading!
	waitStart := time.Now()
	for time.Since(waitStart) < 18*time.Second {
		frame++
		evict()
		stickerMedia.collect()
		sp.poll(d)
		check(api.SetRenderDrawColor(renderer, 240, 242, 245, 255))
		check(api.RenderClear(renderer))
		sp.draw(d, p)
		api.RenderPresent(renderer)
		loadedOwned := 0
		for _, pk := range sp.addedPacks() {
			if len(pk.Stickers) > 0 {
				loadedOwned++
			}
		}
		stickerMedia.mu.Lock()
		pend := len(stickerMedia.pending)
		stickerMedia.mu.Unlock()
		if !sp.loadingCat && loadedOwned >= 6 && pend == 0 && time.Since(waitStart) > 2*time.Second {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	loadedOwned := 0
	for _, pk := range sp.addedPacks() {
		if len(pk.Stickers) > 0 {
			loadedOwned++
		}
	}
	t.Logf("Cold bootstrap after %v: packs=%d added=%d loadedOwned=%d flatItems=%d visualRows=%d textures=%d",
		time.Since(waitStart).Round(time.Millisecond), len(sp.packs), len(sp.addedPacks()), loadedOwned, len(sp.flatItems), len(sp.visualRows), len(textures))

	// Jump to animated pack 12675 (or first owned pack with totalFrames > 1) via bottom pack bar selectPack!
	animPackID := 12675
	if pk := sp.findPack(animPackID); pk == nil || len(pk.Stickers) == 0 {
		for _, pk := range sp.addedPacks() {
			for _, m := range pk.Stickers {
				if m.TotalFrames > 1 || m.Ext == 2 {
					animPackID = pk.ID
					break
				}
			}
		}
	}
	sp.selectPack(animPackID)
	sp.scroll(d, p, 0)
	// Pump downloads for the animated pack's thumbnails & icons!
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		frame++
		evict()
		stickerMedia.collect()
		sp.poll(d)
		check(api.SetRenderDrawColor(renderer, 240, 242, 245, 255))
		check(api.RenderClear(renderer))
		sp.draw(d, p)
		api.RenderPresent(renderer)
		stickerMedia.mu.Lock()
		pend := len(stickerMedia.pending)
		stickerMedia.mu.Unlock()
		if pend == 0 && time.Since(deadline.Add(-8*time.Second)) > 500*time.Millisecond {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}

	// Capture picker grid showing REAL animated pack!
	frame++
	evict()
	check(api.SetRenderDrawColor(renderer, 240, 242, 245, 255))
	check(api.RenderClear(renderer))
	sp.draw(d, p)
	pickerImg := r4CaptureRect(t, rr(px, py, pw, ph))
	api.RenderPresent(renderer)
	r4SavePNG(t, filepath.Join(outDir, prefix+"-real-picker-grid.png"), pickerImg)
	if prefix == "after" {
		r4SavePNG(t, filepath.Join(outDir, "real-picker-grid.png"), pickerImg)
	}

	// Hover the first REAL multi-frame animated sticker in animPackID!
	_, _, _, _, gridTop, _, leftPad := sp.gridMetrics(p)
	rowPadY := (stickerPitch - stickerCellSize) / 2
	var hoverTileX, hoverTileY, hx, hy int
	hoverFound := false
	for _, row := range sp.visualRows {
		if row.kind == stickerRowGrid && row.cateID == animPackID && len(row.items) > 0 {
			for col, it := range row.items {
				if it.TotalFrames > 1 || it.Ext == 2 {
					rowTop := gridTop + row.y - sp.scrollY
					hoverTileX = px + leftPad + col*stickerPitchX + (stickerCellSize-stickerTileSize)/2
					hoverTileY = rowTop + rowPadY + (stickerCellSize-stickerTileSize)/2
					hx = hoverTileX + stickerTileSize/2
					hy = hoverTileY + stickerTileSize/2
					hoverFound = true
					t.Logf("Hovering REAL animated sticker id=%d cate=%d ext=%d frames=%d dur=%d at (%d,%d)",
						it.Item.ID, it.cateID(), it.Ext, it.TotalFrames, it.DurationMS, hx, hy)
					break
				}
			}
			if hoverFound {
				break
			}
		}
	}
	if hoverFound {
		sp.hoverCell(d, p, hx, hy)
		for wait := time.Now().Add(8 * time.Second); time.Now().Before(wait) && sp.hoverPlayer == nil; {
			frame++
			evict()
			stickerMedia.collect()
			sp.poll(d)
			time.Sleep(30 * time.Millisecond)
		}
		if sp.hoverPlayer != nil {
			t.Logf("REAL Hover player READY: totalFrames=%d frameW=%d frameH=%d dur=%v webpAnim=%v streamStrip=%v frames=%d cur=%d",
				sp.hoverPlayer.totalFrames, sp.hoverPlayer.frameW, sp.hoverPlayer.frameH,
				sp.hoverPlayer.duration, sp.hoverPlayer.webpAnim, sp.hoverPlayer.streamStrip,
				len(sp.hoverPlayer.webpFrames), sp.hoverPlayer.CurrentFrame())
			frame++
			evict()
			check(api.SetRenderDrawColor(renderer, 255, 255, 255, 255))
			check(api.RenderClear(renderer))
			sp.draw(d, p)
			hf0 := r4CaptureRect(t, rr(hoverTileX-4, hoverTileY-4, stickerTileSize+8, stickerTileSize+8))
			api.RenderPresent(renderer)
			r4SavePNG(t, filepath.Join(outDir, prefix+"-real-hover-frame0.png"), hf0)
			if prefix == "after" {
				r4SavePNG(t, filepath.Join(outDir, "real-hover-frame0.png"), hf0)
			}

			stepDur := sp.hoverPlayer.currentFrameDuration()
			for step := 0; step < 10; step++ {
				now = now.Add(stepDur + 5*time.Millisecond)
				frame++
				evict()
				sp.poll(d)
			}
			check(api.SetRenderDrawColor(renderer, 255, 255, 255, 255))
			check(api.RenderClear(renderer))
			sp.draw(d, p)
			hf1 := r4CaptureRect(t, rr(hoverTileX-4, hoverTileY-4, stickerTileSize+8, stickerTileSize+8))
			api.RenderPresent(renderer)
			r4SavePNG(t, filepath.Join(outDir, prefix+"-real-hover-frame1.png"), hf1)
			if prefix == "after" {
				r4SavePNG(t, filepath.Join(outDir, "real-hover-frame1.png"), hf1)
			}
			diffPx, maxCh, meanDiff := r4DiffImages(hf0, hf1)
			t.Logf("REAL Hover frame diff (f0 -> f%d): diffPixels=%d maxChDiff=%d meanAbsDiff=%.2f",
				sp.hoverPlayer.CurrentFrame(), diffPx, maxCh, meanDiff)
			if diffPx < 100 {
				t.Errorf("expected clear animated pixel diff on REAL hover sticker, got diffPixels=%d", diffPx)
			}
		} else {
			t.Errorf("REAL Hover player FAILED to start!")
		}
	}

	// 3a-search. Real live Search("hi") inside picker — MUST hydrate URLs and render real stickers!
	d.input = "hi"
	sp.searchNow(d)
	for dl := time.Now().Add(15 * time.Second); time.Now().Before(dl); {
		frame++
		evict()
		stickerMedia.collect()
		sp.poll(d)
		check(api.SetRenderDrawColor(renderer, 240, 242, 245, 255))
		check(api.RenderClear(renderer))
		sp.draw(d, p)
		api.RenderPresent(renderer)
		stickerMedia.mu.Lock()
		pend := len(stickerMedia.pending)
		stickerMedia.mu.Unlock()
		if sp.search.state == stickerSearchReady && len(sp.flatItems) > 0 && pend == 0 {
			readyTiles := 0
			for i := 0; i < min(8, len(sp.flatItems)); i++ {
				u := sp.flatItems[i].staticURL()
				if u != "" && textures[stickerMedia.key(u)] != nil {
					readyTiles++
				}
			}
			if readyTiles >= 6 {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	hydratedSearch := 0
	for _, it := range sp.flatItems {
		if it.staticURL() != "" || it.spriteURL() != "" {
			hydratedSearch++
		}
	}
	frame++
	evict()
	check(api.SetRenderDrawColor(renderer, 240, 242, 245, 255))
	check(api.RenderClear(renderer))
	sp.draw(d, p)
	searchImg := r4CaptureRect(t, rr(px, py, pw, ph))
	api.RenderPresent(renderer)
	r4SavePNG(t, filepath.Join(outDir, prefix+"-real-search-results.png"), searchImg)
	if prefix == "after" {
		r4SavePNG(t, filepath.Join(outDir, "real-search-results.png"), searchImg)
	}
	t.Logf("REAL Search(\"hi\") in picker: state=%v total=%d hydratedURLs=%d", sp.search.state, len(sp.flatItems), hydratedSearch)
	if hydratedSearch == 0 {
		t.Errorf("expected real Search(\"hi\") results to hydrate sticker URLs, got 0/%d", len(sp.flatItems))
	}
	d.input = ""
	sp.cancelSearch()

	// 3b. Cold Timeline drawSticker on REAL animated sticker (prefer real chat.sticker if animated, else sampleAnimStrip + real chat.sticker!)
	var tlTestCases []struct {
		name string
		sc   *inbox.StickerCard
	}
	if len(realTimelineCards) > 0 {
		tlTestCases = append(tlTestCases, struct {
			name string
			sc   *inbox.StickerCard
		}{"real-history-msg", realTimelineCards[0]})
	}
	if sampleAnimStrip.Item.ID > 0 {
		rawWire := fmt.Sprintf(`{"id":%d,"catId":%d,"type":%d}`, sampleAnimStrip.Item.ID, sampleAnimStrip.cateID(), sampleAnimStrip.Item.Type)
		msg := model.Message{MsgID: "wire-anim-1", CliMsgID: "cli-anim-1", MsgType: model.MsgTypeSticker, RawContent: json.RawMessage(rawWire), TimestampMS: 1700000000000}
		imsg := inbox.Message{ID: "wire-anim-1", UID: "peer", Extra: inbox.Metadata(msg)}
		if cv := cardPresentation(imsg, imsg.Details(), 280); cv != nil && cv.card.Sticker != nil {
			tlTestCases = append(tlTestCases, struct {
				name string
				sc   *inbox.StickerCard
			}{fmt.Sprintf("real-anim-strip-%d", sampleAnimStrip.Item.ID), cv.card.Sticker})
		}
	}
	if sampleAnimWebP.Item.ID > 0 {
		rawWire := fmt.Sprintf(`{"id":%d,"catId":%d,"type":%d}`, sampleAnimWebP.Item.ID, sampleAnimWebP.cateID(), sampleAnimWebP.Item.Type)
		msg := model.Message{MsgID: "wire-webp-1", CliMsgID: "cli-webp-1", MsgType: model.MsgTypeSticker, RawContent: json.RawMessage(rawWire), TimestampMS: 1700000000000}
		imsg := inbox.Message{ID: "wire-webp-1", UID: "peer", Extra: inbox.Metadata(msg)}
		if cv := cardPresentation(imsg, imsg.Details(), 280); cv != nil && cv.card.Sticker != nil {
			tlTestCases = append(tlTestCases, struct {
				name string
				sc   *inbox.StickerCard
			}{fmt.Sprintf("real-webp-%d", sampleAnimWebP.Item.ID), cv.card.Sticker})
		}
	}

	cp := cardPalette{surface: day.bg, fg: day.fg, sub: day.sub, soft: day.soft, accent: day.accent}
	for idx, tc := range tlTestCases {
		// Cold cache!
		stickerDetails.clear()
		stickerMedia.clear()
		rawCard := inbox.Card{Type: model.MsgTypeSticker, Sticker: tc.sc}
		cv := &cardView{msg: inbox.Message{ID: "tl-" + tc.name, UID: "peer"}, card: rawCard, maxWidth: 280}
		buildStickerCard(cv, rawCard, 280)

		dl := time.Now().Add(10 * time.Second)
		for time.Now().Before(dl) {
			frame++
			evict()
			tickTimelineStickers(time.Now())
			cv.preparePreview()
			if cv.state == cardStateReady && cv.preview != nil {
				// Wait a tiny bit more if sprite is still downloading after static loaded
				meta, _ := resolveStickerMeta(tc.sc)
				if !meta.isAnimated() || cv.stickerAnim {
					break
				}
			}
			time.Sleep(40 * time.Millisecond)
		}
		frame++
		evict()
		check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
		check(api.RenderClear(renderer))
		cv.drawSticker(40, 40, cv.w, cp)
		tf0 := r4CaptureRect(t, rr(24, 24, cv.w+32, cv.h+32))
		api.RenderPresent(renderer)

		tlNow := time.Now()
		for step := 0; step < 6; step++ {
			tlNow = tlNow.Add(110 * time.Millisecond)
			tickTimelineStickers(tlNow)
			frame++
			evict()
			check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
			check(api.RenderClear(renderer))
			cv.drawSticker(40, 40, cv.w, cp)
			api.RenderPresent(renderer)
		}
		if tCur, srcCur, animCur, stCur := timelineStickerTextureStatus(tc.sc, tlNow); stCur == stickerTexReady && tCur != nil {
			cv.preview = tCur
			cv.stickerSrc = srcCur
			cv.stickerAnim = animCur
		}
		check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
		check(api.RenderClear(renderer))
		cv.drawSticker(40, 40, cv.w, cp)
		tf1 := r4CaptureRect(t, rr(24, 24, cv.w+32, cv.h+32))
		api.RenderPresent(renderer)

		st0 := r4AnalyzeRegion(tf0, 16, 16, cv.w, cv.h, 0xe8ecf1)
		diffPx, maxCh, meanDiff := r4DiffImages(tf0, tf1)
		t.Logf("Timeline[%d %s]: state=%v preview!=nil=%v anim=%v nonBg=%d/%d uniqueRGB=%d diff(f0->f+6)=%dpx(maxCh=%d,mean=%.2f)",
			idx, tc.name, cv.state, cv.preview != nil, cv.stickerAnim, st0.nonBgPixels, st0.totalPixels, st0.uniqueRGB, diffPx, maxCh, meanDiff)
		if cv.stickerAnim && diffPx < 200 {
			t.Errorf("Timeline[%d %s] animated sticker did not visibly advance: diff=%dpx", idx, tc.name, diffPx)
		}
		if tc.name == "real-history-msg" {
			r4SavePNG(t, filepath.Join(outDir, prefix+"-real-timeline-history-frame0.png"), tf0)
			r4SavePNG(t, filepath.Join(outDir, prefix+"-real-timeline-history-frame1.png"), tf1)
			if prefix == "after" {
				r4SavePNG(t, filepath.Join(outDir, "real-timeline-history-frame0.png"), tf0)
				r4SavePNG(t, filepath.Join(outDir, "real-timeline-history-frame1.png"), tf1)
			}
		}
		if idx == len(tlTestCases)-1 || strings.HasPrefix(tc.name, "real-anim-strip") {
			r4SavePNG(t, filepath.Join(outDir, prefix+"-real-timeline-sticker-frame0.png"), tf0)
			r4SavePNG(t, filepath.Join(outDir, prefix+"-real-timeline-sticker-frame1.png"), tf1)
			if prefix == "after" {
				r4SavePNG(t, filepath.Join(outDir, "real-timeline-sticker-frame0.png"), tf0)
				r4SavePNG(t, filepath.Join(outDir, "real-timeline-sticker-frame1.png"), tf1)
			}
		}
	}
}

func TestR4LiveDiagnostics(t *testing.T) {
	if os.Getenv("LIVE_STICKER_PROBE") != "1" {
		t.Skip("set LIVE_STICKER_PROBE=1")
	}
	if os.Getenv("TEST_GPU") != "1" {
		t.Fatal("TEST_GPU=1 required")
	}

	cookiesSrc := os.Getenv("ZALO_TEST_SESSION_FILE")
	if cookiesSrc == "" {
		t.Skip("set ZALO_TEST_SESSION_FILE for this opt-in diagnostic")
	}
	wantSHA := r4FileSHA256(t, cookiesSrc)
	if got := r4FileSHA256(t, cookiesSrc); got != wantSHA {
		t.Fatal("test session changed before probe")
	}
	defer func() {
		if got := r4FileSHA256(t, cookiesSrc); got != wantSHA {
			t.Error("test session changed during probe")
		}
	}()

	scratchDir := t.TempDir()
	scratchCookies := filepath.Join(scratchDir, "cookies.json")
	r4CopyFile(t, cookiesSrc, scratchCookies)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	client, err := zalo.NewClient(zalo.Config{
		SessionFile:  scratchCookies,
		SessionCodec: sessionProtection(),
		Output:       io.Discard,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()
	if err := client.Auth.RefreshSession(ctx); err != nil {
		t.Fatalf("RefreshSession: %v", err)
	}

	// 1. Check ALL 28 owned packs' IconURLs + the 5 maxFrames==0 owned packs!
	packs, _, _, ownedOrder, _, _, err := fetchStickerCatalogStateFullCore(ctx, client)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	packByID := map[int]stickerPackInfo{}
	for _, pk := range packs {
		packByID[pk.ID] = pk
	}
	iconOK, iconFail := 0, 0
	for _, cid := range ownedOrder {
		pk := packByID[cid]
		if cid == 0 {
			pk = builtInStickerPack()
		}
		if pk.IconURL == "" {
			iconFail++
			t.Logf("!!! Pack %d (%q) EMPTY IconURL", cid, pk.Name)
			continue
		}
		if probeHTTPAndDecode(t, fmt.Sprintf("icon-%d", cid), pk.IconURL, stickerMeta{}) {
			iconOK++
		} else {
			iconFail++
		}
	}
	t.Logf("Owned pack icons: OK=%d FAIL=%d", iconOK, iconFail)

	// 2. Check the 5 owned packs that had maxFrames==0 (10313, 12556, 12658, 10304, 12003)!
	for _, cid := range []int{10313, 12556, 12658, 10304, 12003} {
		items, err := fetchStickerPackItemsCore(ctx, client, cid)
		if err != nil || len(items) == 0 {
			t.Logf("Zero-frame pack %d err=%v n=%d", cid, err, len(items))
			continue
		}
		m := items[0]
		t.Logf("Zero-frame pack %d [0]: id=%d type=%d ext=%d frames=%d dur=%d static=%q sprite=%q",
			cid, m.Item.ID, m.Item.Type, m.Ext, m.TotalFrames, m.DurationMS, m.staticURL(), m.spriteURL())
		probeHTTPAndDecode(t, fmt.Sprintf("zf%d-static", cid), m.staticURL(), m)
		probeHTTPAndDecode(t, fmt.Sprintf("zf%d-sprite", cid), m.spriteURL(), m)
	}

	// 3. Check live Search & SuggestStickers & Recommended for any WebP / Tenor / non-PNG formats!
	for _, kw := range []string{"hi", "haha", "love", "ok"} {
		items, serr := searchStickersCore(ctx, client, kw)
		t.Logf("Search(%q): err=%v n=%d", kw, serr, len(items))
		if len(items) > 0 {
			m := items[0]
			t.Logf("  Search(%q)[0]: id=%d cate=%d type=%d ext=%d src=%d frames=%d dur=%d static=%q sprite=%q webp=%q gif=%q",
				kw, m.Item.ID, m.cateID(), m.Item.Type, m.Ext, m.Source, m.TotalFrames, m.DurationMS,
				m.staticURL(), m.spriteURL(), m.Item.StickerWebp, m.Item.StickerGifURL)
			if m.staticURL() != "" {
				probeHTTPAndDecode(t, "search-"+kw+"-static", m.staticURL(), m)
			}
			if m.spriteURL() != "" && m.spriteURL() != m.staticURL() {
				probeHTTPAndDecode(t, "search-"+kw+"-sprite", m.spriteURL(), m)
			}
		}
	}

	// 4. Test REAL animated stickers (34840 8-frame, 50725 24-frame, Pack 0 GIF #1) on BOTH:
	//    (a) Software renderer AND (b) Hardware --gpu renderer (Direct3D / OpenGL)!
	//    Using proper events.go cadence (preparePreview + drawSticker each frame so timelineSeen stays current)!
	det34840Raw, _ := client.Sticker.GetDetail(ctx, 34840)
	det50725Raw, _ := client.Sticker.GetDetail(ctx, 50725)
	m34840, _ := parseStickerDetailMeta(det34840Raw)
	m50725, _ := parseStickerDetailMeta(det50725Raw)
	mPack0, _ := builtInStickerMeta(1)

	// Inspect raw sliced frame diffs in RAM first for 34840 and 50725!
	for _, m := range []stickerMeta{m34840, m50725} {
		body, berr := stickerMediaResponse(ctx, http.DefaultClient, m.spriteURL(), stickerMaxDecodeBytes)
		if berr == nil {
			raw, _ := io.ReadAll(body)
			body.Close()
			im, _ := decodeStickerImage(raw)
			if sl, ok := sliceHorizontalSpriteStrip(im, m.TotalFrames, m.DurationMS, m.Item.Fkey); ok {
				d01, _, _ := r4DiffImages(sl.frames[0].img, sl.frames[1].img)
				mid := len(sl.frames) / 2
				d0m, maxM, meanM := r4DiffImages(sl.frames[0].img, sl.frames[mid].img)
				t.Logf("CPU strip diff id=%d (%d frames %dx%d): f0 vs f1 = %dpx | f0 vs f%d = %dpx (maxCh=%d, mean=%.2f)",
					m.Item.ID, len(sl.frames), sl.w, sl.h, d01, mid, d0m, maxM, meanM)
			}
		}
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	prevArgs := os.Args
	prevTheme := theme
	prevGroups, prevOnline, prevLocal := groups, online, local
	prevLive, prevRemember := live, remember
	prevSelected, prevPeople := selected, people
	prevW, prevH := W, H
	defer func() {
		os.Args = prevArgs
		dismissSheet()
		stickerMedia.clear()
		stickerDetails.clear()
		theme = prevTheme
		groups, online, local = prevGroups, prevOnline, prevLocal
		live, remember = prevLive, prevRemember
		selected, people = prevSelected, prevPeople
		W, H = prevW, prevH
	}()

	for _, useGPU := range []bool{false, true} {
		modeName := "software"
		if useGPU {
			modeName = "gpu"
			os.Args = append(append([]string(nil), prevArgs...), "--gpu")
		} else {
			os.Args = append([]string(nil), prevArgs...)
		}
		W, H = 400, 300
		theme = day
		live = true
		remember = false
		local = nil
		var wg sync.WaitGroup
		subCtx, subCancel := context.WithCancel(ctx)
		online = &network{c: client, ctx: subCtx, wg: &wg}

		if err := tryInitSDLMode(true, useGPU); err != nil {
			t.Logf("[%s] initSDL failed: %v", modeName, err)
			subCancel()
			wg.Wait()
			continue
		}
		t.Logf("[%s] SDL initialized: driver=%q accelerated=%v", modeName, rendererDriver, accelerated)

		for _, m := range []stickerMeta{m34840, m50725, mPack0} {
			stickerMedia.clear()
			stickerDetails.clear()
			cacheStickerDetailMeta(m)
			sc := &inbox.StickerCard{
				StickerID: model.ID(strconv.Itoa(m.Item.ID)),
				CateID:    model.ID(strconv.Itoa(m.cateID())),
				PackID:    model.ID(strconv.Itoa(m.cateID())),
				Type:      m.Item.Type,
			}
			rawCard := inbox.Card{Type: model.MsgTypeSticker, Sticker: sc}
			cv := &cardView{msg: inbox.Message{ID: "diag-" + strconv.Itoa(m.Item.ID), UID: "peer"}, card: rawCard, maxWidth: 280}
			buildStickerCard(cv, rawCard, 280)

			// Pump until animated texture ready!
			dl := time.Now().Add(10 * time.Second)
			for time.Now().Before(dl) {
				frame++
				evict()
				tickTimelineStickers(time.Now())
				cv.preparePreview()
				if cv.state == cardStateReady && cv.stickerAnim && cv.preview != nil {
					break
				}
				time.Sleep(30 * time.Millisecond)
			}
			cp := cardPalette{surface: day.bg, fg: day.fg, sub: day.sub, soft: day.soft, accent: day.accent}
			frame++
			evict()
			cv.preparePreview()
			check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
			check(api.RenderClear(renderer))
			cv.drawSticker(40, 40, cv.w, cp)
			// Capture BEFORE RenderPresent so DXGI swapchain (direct3d11) reads the freshly drawn backbuffer!
			f0 := r4CaptureRect(t, rr(40, 40, cv.w, cv.h))
			api.RenderPresent(renderer)

			// Step properly with real timeline cadence (updating preparePreview + drawSticker each frame)!
			simNow := time.Now()
			targetSteps := max(1, m.TotalFrames/2)
			if targetSteps > 12 {
				targetSteps = 12
			}
			stepMS := max(50, m.DurationMS+10)
			if m.Item.CateID == 0 {
				targetSteps = 1
				stepMS = 250
			}
			advanced := 0
			var fN *image.NRGBA
			for s := 0; s < targetSteps*3 && advanced < targetSteps; s++ {
				simNow = simNow.Add(time.Duration(stepMS) * time.Millisecond)
				if tickTimelineStickers(simNow) {
					advanced++
				}
				frame++
				evict()
				tCur, srcCur, animCur, stCur := timelineStickerTextureStatus(sc, simNow)
				if stCur == stickerTexReady && tCur != nil {
					cv.preview = tCur
					cv.stickerSrc = srcCur
					cv.stickerAnim = animCur
				}
				check(api.SetRenderDrawColor(renderer, 232, 236, 241, 255))
				check(api.RenderClear(renderer))
				cv.drawSticker(40, 40, cv.w, cp)
				if advanced >= targetSteps {
					fN = r4CaptureRect(t, rr(40, 40, cv.w, cv.h))
				}
				api.RenderPresent(renderer)
			}
			if fN == nil {
				fN = r4CaptureRect(t, rr(40, 40, cv.w, cv.h))
			}
			diffPx, maxCh, meanD := r4DiffImages(f0, fN)
			st0 := r4AnalyzeRegion(f0, 0, 0, cv.w, cv.h, 0xe8ecf1)
			t.Logf("[%s] Timeline id=%d (cate=%d frames=%d): state=%v anim=%v advanced=%d nonBg=%d uniqueRGB=%d diff(f0->fN)=%dpx(maxCh=%d,mean=%.2f)",
				modeName, m.Item.ID, m.cateID(), m.TotalFrames, cv.state, cv.stickerAnim, advanced, st0.nonBgPixels, st0.uniqueRGB, diffPx, maxCh, meanD)
			if st0.uniqueRGB < 16 || diffPx < 200 {
				t.Errorf("[%s] Timeline id=%d failed visual/animation check: uniqueRGB=%d diffPx=%d", modeName, m.Item.ID, st0.uniqueRGB, diffPx)
			}
		}

		shutdown()
		subCancel()
		wg.Wait()
	}
}

// =============================================================================
// Deterministic R4 Regression Tests (run in default go test / TEST_GPU=1)
// =============================================================================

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
