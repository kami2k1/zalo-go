package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	_ "golang.org/x/image/webp"
	"zalo-go/internal/inbox"
)

const (
	stickerCols                  = 4
	stickerTileSize              = pcStickerTile // 65px
	stickerCellSize              = 72            // 72x72px .sticker-zone
	stickerPitchX                = 80            // 72px cell + 8px gap
	stickerPitch                 = 81            // 81px row height (upstream getItemHeight L.g)
	stickerSectionRowH           = 24            // 24px inline pack header (upstream getItemHeight L.h)
	stickerBannerRowH            = 48            // bottom Store promo CTA row at end of continuous list
	stickerTimelineSize          = 130
	stickerExtWebP               = 2
	stickerDefaultDurationMS     = 250
	stickerMinDurationMS         = 30
	stickerMaxDurationMS         = 2000
	stickerDefaultIterations     = 5
	stickerMaxDecodeBytes        = 4 << 20
	stickerMaxWidth              = 16384 // supports up to 64-frame 256px horizontal Zalo sprite strips
	stickerMaxHeight             = 1024
	stickerMaxPixels             = 16 << 20 // bounded decode pixel budget for wide strips
	stickerStripMaxFrames        = 240
	stickerFrameMaxDim           = 260 // per-frame streaming texture cap (<= 260x260)
	stickerTextureCacheLimit     = 128
	stickerDetailCacheLimit      = 512
	stickerDetailMaxRetries      = 3
	stickerMediaMaxRetries       = 3
	stickerMediaDoneCap          = 128
	stickerMediaCollectBatch     = 24
	stickerMediaFetchConcurrency = 12
	stickerPreviewMaxRetries     = 3
	stickerRecentLimit           = 24
	stickerSearchCacheLimit      = 24
	stickerSearchDebounce        = 300 * time.Millisecond
	stickerMaxParsedPerPack      = 500
	stickerPreviewWorkers        = 4
	stickerCatalogCacheTTL       = 30 * time.Minute
	stickerTextureType           = 8
	webpAnimMaxFrames            = 120
	webpAnimMaxDim               = 1024
	webpAnimMaxTotalPixels       = 16_000_000
	recentStickersPrefKey        = "recent-stickers/v1"
	stickerCatalogPrefKey        = "sticker-catalog/v2"
)

const (
	stickerViewMain    = 0
	stickerViewStore   = 1
	stickerViewManager = 2
)

const (
	stickerPackRecentID = -1
)

type stickerMeta struct {
	Item        model.StickerItem
	PackID      int
	TotalFrames int
	DurationMS  int
	EffectID    int
	Checksum    string
	Version     int
	Ext         int
	Source      int
}

func (m stickerMeta) canonicalItem() model.StickerItem {
	it := m.Item
	if it.CateID == 0 && m.PackID > 0 {
		it.CateID = m.PackID
	}
	if it.TotalFrames == 0 && m.TotalFrames > 0 {
		it.TotalFrames = m.TotalFrames
	}
	if it.Duration == 0 && m.DurationMS > 0 {
		it.Duration = m.DurationMS
	}
	if it.Ext == 0 && m.Ext > 0 {
		it.Ext = m.Ext
	}
	if it.EffectID == 0 && m.EffectID > 0 {
		it.EffectID = m.EffectID
	}
	if it.Checksum == "" && m.Checksum != "" {
		it.Checksum = m.Checksum
	}
	if it.Version == 0 && m.Version > 0 {
		it.Version = m.Version
	}
	if it.Source == 0 && m.Source > 0 {
		it.Source = m.Source
	}
	return it
}

func stickerMetaFromItem(it model.StickerItem) stickerMeta {
	return stickerMeta{
		Item:        it,
		PackID:      it.CateID,
		TotalFrames: it.TotalFrames,
		DurationMS:  it.Duration,
		EffectID:    it.EffectID,
		Checksum:    it.Checksum,
		Version:     it.Version,
		Ext:         it.Ext,
		Source:      it.Source,
	}
}

func mergeStickerMeta(base, extra stickerMeta) stickerMeta {
	out := base
	if out.Item.ID <= 0 {
		out.Item.ID = extra.Item.ID
	}
	if out.Item.CateID <= 0 && extra.cateID() > 0 {
		out.Item.CateID = extra.cateID()
	}
	if out.PackID <= 0 && extra.packID() > 0 {
		out.PackID = extra.packID()
	}
	if out.Item.Type <= 0 && extra.Item.Type > 0 {
		out.Item.Type = extra.Item.Type
	}
	if out.Item.Text == "" {
		out.Item.Text = extra.Item.Text
	}
	if out.Item.URI == "" {
		out.Item.URI = extra.Item.URI
	}
	if out.Item.Fkey == 0 && extra.Item.Fkey > 0 {
		out.Item.Fkey = extra.Item.Fkey
	}
	if out.Item.Status == 0 && extra.Item.Status != 0 {
		out.Item.Status = extra.Item.Status
	}
	if out.Item.StickerURL == "" {
		out.Item.StickerURL = extra.Item.StickerURL
	}
	if out.Item.StickerSprite == "" {
		out.Item.StickerSprite = extra.Item.StickerSprite
	}
	if out.Item.StickerWebp == "" {
		out.Item.StickerWebp = extra.Item.StickerWebp
	}
	if out.Item.StickerGifURL == "" {
		out.Item.StickerGifURL = extra.Item.StickerGifURL
	}
	if out.TotalFrames <= 0 {
		out.TotalFrames = max(extra.TotalFrames, extra.Item.TotalFrames)
	}
	if out.DurationMS <= 0 {
		out.DurationMS = max(extra.DurationMS, extra.Item.Duration)
	}
	if out.Ext == 0 {
		if extra.Ext != 0 {
			out.Ext = extra.Ext
		} else {
			out.Ext = extra.Item.Ext
		}
	}
	if out.EffectID <= 0 {
		out.EffectID = max(extra.EffectID, extra.Item.EffectID)
	}
	if out.Checksum == "" {
		out.Checksum = extra.Checksum
		if out.Checksum == "" {
			out.Checksum = extra.Item.Checksum
		}
	}
	if out.Version <= 0 {
		out.Version = max(extra.Version, extra.Item.Version)
	}
	if out.Source == 0 {
		if extra.Source != 0 {
			out.Source = extra.Source
		} else {
			out.Source = extra.Item.Source
		}
	}
	out.Item = out.canonicalItem()
	return out
}

func appendStickerVersion(raw string, version int) string {
	if version <= 0 || raw == "" || !strings.HasPrefix(raw, "https://") {
		return raw
	}
	if strings.Contains(raw, "version=") {
		return raw
	}
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + "version=" + strconv.Itoa(version)
}

func (m stickerMeta) cateID() int {
	if m.Item.CateID > 0 {
		return m.Item.CateID
	}
	return m.PackID
}

func (m stickerMeta) packID() int {
	if m.PackID > 0 {
		return m.PackID
	}
	return m.Item.CateID
}

func isWebPURL(raw string) bool {
	if raw == "" {
		return false
	}
	path := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		path = u.Path
	}
	return strings.HasSuffix(strings.ToLower(path), ".webp")
}

func isGIFURL(raw string) bool {
	if raw == "" {
		return false
	}
	path := raw
	if u, err := url.Parse(raw); err == nil && u.Path != "" {
		path = u.Path
	}
	return strings.HasSuffix(strings.ToLower(path), ".gif")
}

// isWebPAnim reports whether this sticker uses Zalo PC's animated WebP/GIF
// multi-frame path (ext === STICKER_EXT.WEBP == 2 or built-in pack 0 / Tenor .gif),
// rendered centered contain (NOT sliced as a horizontal strip).
func (m stickerMeta) isWebPAnim() bool {
	sp := m.spriteURL()
	if sp == "" {
		st := m.staticURL()
		if st != "" && (isGIFURL(st) || (m.Ext == stickerExtWebP && isWebPURL(st))) {
			return true
		}
		return false
	}
	if m.Ext == stickerExtWebP {
		return true
	}
	if m.TotalFrames <= 1 && (validStickerMediaURL(m.Item.StickerGifURL) || isWebPURL(sp) || isGIFURL(sp)) {
		return true
	}
	return false
}

// isAnimated matches upstream Zalo PC (compact-app-pc.pretty.js:31009, 31066-31068,
// 794602-794609): static Zalo stickers (ext=0, type=7/8, totalFrames<=1) still carry
// a 130x130 single-frame PNG at stickerSpriteUrl and must NOT be treated as animated.
func (m stickerMeta) isAnimated() bool {
	return m.TotalFrames > 1 || m.isWebPAnim() || m.EffectID > 0
}

func (m stickerMeta) staticURL() string {
	// Upstream _getStickerThumbUrl (pretty.js:31002): always prefers stickerWebpUrl ?? stickerUrl.
	order := []string{m.Item.StickerWebp, m.Item.StickerURL, m.Item.URI}
	for _, u := range order {
		if validStickerMediaURL(u) {
			return appendStickerVersion(u, m.Version)
		}
	}
	return ""
}

func (m stickerMeta) spriteURL() string {
	if validStickerMediaURL(m.Item.StickerSprite) {
		return appendStickerVersion(m.Item.StickerSprite, m.Version)
	}
	if validStickerMediaURL(m.Item.StickerGifURL) {
		return appendStickerVersion(m.Item.StickerGifURL, m.Version)
	}
	return ""
}

// animURL returns the best playable animation URL: stickerSpriteUrl / stickerGifUrl,
// or staticURL if staticURL itself decoded as a multi-frame WebP/GIF.
func (m stickerMeta) animURL() string {
	if u := m.spriteURL(); u != "" {
		return u
	}
	if st := m.staticURL(); st != "" {
		if isGIFURL(st) {
			return st
		}
		if stickerMedia != nil {
			if anim := stickerMedia.getWebPAnim(st); anim != nil && len(anim.frames) > 1 {
				return st
			}
		}
	}
	return ""
}

type stickerPackInfo struct {
	ID          int
	Name        string
	Desc        string
	TotalImage  int
	ThumbURL    string
	IconURL     string
	Source      int
	Status      int
	PackType    int
	IsHidden    bool
	Added       bool
	BuiltIn     bool
	PreviewOnly bool `json:"previewOnly,omitempty"`
	Stickers    []stickerMeta
}

type stickerEffectInfo struct {
	EffectID    int
	StickerID   int
	CateID      int
	Name        string
	ThumbURL    string
	EffectURL   string
	SpriteURL   string
	TotalFrames int
	DurationMS  int
}

func stickerAllowedURL(raw string) bool {
	if avatarURL(raw) {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(raw) > 2048 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{"zalocdn.com", "tenor.com"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func stickerRedirectPolicy() func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !stickerAllowedURL(req.URL.String()) {
			return http.ErrUseLastResponse
		}
		return nil
	}
}

func stickerMediaResponse(ctx context.Context, c *http.Client, link string, limit int64) (io.ReadCloser, error) {
	if !stickerAllowedURL(link) && !mediaURL(link) {
		return nil, errors.New("unsupported sticker media host")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	client := *c
	client.Jar = nil
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || (!stickerAllowedURL(r.URL.String()) && !mediaURL(r.URL.String())) {
			return http.ErrUseLastResponse
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		resp.Body.Close()
		return nil, errors.New("unavailable sticker media")
	}
	return resp.Body, nil
}

func validStickerMediaURL(raw string) bool {
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "sample://sticker/") || strings.HasPrefix(raw, "mem://") {
		return true
	}
	return stickerAllowedURL(raw)
}

func sanitizeRemoteStickerURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	} else if strings.HasPrefix(strings.ToLower(raw), "http://") {
		raw = "https://" + raw[len("http://"):]
	}
	if !stickerAllowedURL(raw) {
		return ""
	}
	return raw
}

func parseStickerRow(row object, fallbackCate int) (stickerMeta, bool) {
	si, _ := strconv.Atoi(field(row, "stickerId", "sticker_id", "id", "sid"))
	ci, _ := strconv.Atoi(field(row, "cateId", "catId", "cate_id", "categoryId", "cid"))
	pi, _ := strconv.Atoi(field(row, "packId", "pack_id"))
	if ci == 0 {
		ci = pi
	}
	if ci == 0 {
		ci = fallbackCate
	}
	if pi == 0 {
		pi = ci
	}
	if si <= 0 || ci < 0 {
		return stickerMeta{}, false
	}
	typ, _ := strconv.Atoi(field(row, "type", "stickerType", "sticker_type"))
	fkey, _ := strconv.Atoi(field(row, "fkey"))
	status, _ := strconv.Atoi(field(row, "status"))
	frames, _ := strconv.Atoi(field(row, "totalFrames", "total_frames", "frames"))
	dur, _ := strconv.Atoi(field(row, "duration", "frameDuration", "durationMs", "duration_ms"))
	effectID, _ := strconv.Atoi(field(row, "effectId", "effect_id"))
	ver, _ := strconv.Atoi(field(row, "version"))
	ext, _ := strconv.Atoi(field(row, "ext"))
	src, _ := strconv.Atoi(field(row, "source"))
	checksum := field(row, "checksum", "oriCheckSum")

	staticURL := sanitizeRemoteStickerURL(field(row, "stickerUrl", "sticker_url", "thumb", "thumbUrl", "url"))
	webpURL := sanitizeRemoteStickerURL(field(row, "stickerWebpUrl", "sticker_webp_url", "webpUrl", "animUrl"))
	spriteURL := sanitizeRemoteStickerURL(field(row, "stickerSpriteUrl", "sticker_sprite_url", "spriteUrl"))
	gifURL := sanitizeRemoteStickerURL(field(row, "stickerGifUrl", "sticker_gif_url", "gifUrl"))
	uri := sanitizeRemoteStickerURL(field(row, "uri"))
	if staticURL == "" {
		staticURL = webpURL
	}
	if staticURL == "" {
		staticURL = uri
	}
	if spriteURL == "" && gifURL != "" {
		spriteURL = gifURL
	}

	item := model.StickerItem{
		ID:            si,
		CateID:        ci,
		Type:          typ,
		Text:          field(row, "text", "name", "keyword", "title"),
		URI:           uri,
		Fkey:          fkey,
		Status:        status,
		StickerURL:    staticURL,
		StickerSprite: spriteURL,
		StickerWebp:   webpURL,
		StickerGifURL: gifURL,
		TotalFrames:   frames,
		Duration:      dur,
		Ext:           ext,
		EffectID:      effectID,
		Checksum:      checksum,
		Version:       ver,
		Source:        src,
	}
	return stickerMeta{
		Item:        item,
		PackID:      pi,
		TotalFrames: frames,
		DurationMS:  dur,
		EffectID:    effectID,
		Checksum:    checksum,
		Version:     ver,
		Ext:         ext,
		Source:      src,
	}, true
}

func parseStickerMetaList(data json.RawMessage) []stickerMeta {
	var out []stickerMeta
	seen := map[int]bool{}
	var walk func(json.RawMessage, int, int)
	walk = func(raw json.RawMessage, category, depth int) {
		if depth > 3 || len(out) >= stickerMaxParsedPerPack {
			return
		}
		for _, row := range objects(raw, "sugg_sticker", "searchData", "stickers", "stickerList", "items", "results", "list", "categories", "recommends", "stickerIds", "data_list", "data") {
			ci, _ := strconv.Atoi(field(row, "cateId", "catId", "cate_id", "categoryId", "cid", "packId", "pack_id"))
			if ci == 0 {
				ci = category
			}
			if sub := row["stickers"]; len(sub) > 0 {
				if ci == 0 {
					ci, _ = strconv.Atoi(field(row, "id", "cateId", "cid"))
				}
				walk(sub, ci, depth+1)
				continue
			}
			meta, ok := parseStickerRow(row, ci)
			if !ok || seen[meta.Item.ID] {
				continue
			}
			seen[meta.Item.ID] = true
			out = append(out, meta)
			if len(out) >= stickerMaxParsedPerPack {
				return
			}
		}
	}
	walk(data, 0, 0)
	return out
}

func parseStickers(data json.RawMessage) []model.StickerItem {
	metas := parseStickerMetaList(data)
	out := make([]model.StickerItem, 0, len(metas))
	for _, m := range metas {
		out = append(out, m.canonicalItem())
	}
	return out
}

func parseStickerDetailMeta(data json.RawMessage) (stickerMeta, bool) {
	raw := decodeObject(data)
	if len(raw) == 0 {
		return stickerMeta{}, false
	}
	if obj := boardObject(raw); obj != nil {
		if nested := boardObject(obj["sticker"]); nested != nil {
			if meta, ok := parseStickerRow(nested, 0); ok {
				return meta, true
			}
		}
		if nested := boardObject(obj["data"]); nested != nil {
			if meta, ok := parseStickerRow(nested, 0); ok {
				return meta, true
			}
		}
		if meta, ok := parseStickerRow(obj, 0); ok {
			return meta, true
		}
	}
	if list := parseStickerMetaList(raw); len(list) > 0 {
		return list[0], true
	}
	return stickerMeta{}, false
}

func parseStickerCategories(data json.RawMessage) []stickerPackInfo {
	rows := objects(data, "categories", "cates", "cateList", "packs", "items", "list", "data_list", "data")
	if len(rows) == 0 {
		var wrap object
		if json.Unmarshal(decodeObject(data), &wrap) == nil && len(wrap) > 0 {
			for _, key := range []string{"category", "cate", "pack", "data"} {
				if sub := wrap[key]; len(sub) > 0 {
					var obj object
					if json.Unmarshal(decodeObject(sub), &obj) == nil && len(obj) > 0 {
						if id, _ := strconv.Atoi(field(obj, "id", "cateId", "catId", "cate_id", "packId", "cid")); id > 0 {
							rows = append(rows, obj)
							break
						}
					}
				}
			}
			if len(rows) == 0 && field(wrap, "stickerUrl", "stickerSpriteUrl", "stickerWebpUrl") == "" {
				if id, _ := strconv.Atoi(field(wrap, "id", "cateId", "catId", "cate_id", "packId", "cid")); id > 0 {
					rows = append(rows, wrap)
				}
			}
		}
	}
	var out []stickerPackInfo
	seen := map[int]bool{}
	for _, row := range rows {
		id, _ := strconv.Atoi(field(row, "id", "cateId", "catId", "cate_id", "packId", "cid"))
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		name := field(row, "name", "cateName", "title")
		if name == "" {
			name = fmt.Sprintf("Bộ nhãn dán %d", id)
		}
		total, _ := strconv.Atoi(field(row, "totalImage", "total_image", "totalStickers", "count"))
		source, _ := strconv.Atoi(field(row, "source"))
		status, _ := strconv.Atoi(field(row, "status"))
		packType, _ := strconv.Atoi(field(row, "type", "cateType", "packType", "pack_type"))
		hiddenRaw := strings.ToLower(strings.TrimSpace(field(row, "is_hidden", "isHidden", "hidden")))
		isHidden := hiddenRaw == "1" || hiddenRaw == "true"
		thumb := sanitizeRemoteStickerURL(field(row, "thumbImg", "thumb", "iconUrl"))
		icon := sanitizeRemoteStickerURL(field(row, "iconUrl", "thumbImg", "thumb"))
		var stickers []stickerMeta
		if sub := row["stickers"]; len(sub) > 0 {
			stickers = parseStickerMetaList(sub)
			for i := range stickers {
				if stickers[i].Item.CateID == 0 {
					stickers[i].Item.CateID = id
				}
				if stickers[i].PackID == 0 {
					stickers[i].PackID = id
				}
			}
			if total == 0 {
				total = len(stickers)
			}
		}
		out = append(out, stickerPackInfo{
			ID:         id,
			Name:       name,
			Desc:       field(row, "desc", "description"),
			TotalImage: total,
			ThumbURL:   thumb,
			IconURL:    icon,
			Source:     source,
			Status:     status,
			PackType:   packType,
			IsHidden:   isHidden,
			Stickers:   stickers,
		})
	}
	return out
}

func parseStickerEffects(data json.RawMessage) []stickerEffectInfo {
	raw := decodeObject(data)
	rows := objects(raw, "effects", "effectList", "items", "list", "data_list", "data")
	if len(rows) == 0 {
		if obj := boardObject(raw); obj != nil {
			rows = []object{obj}
		}
	}
	var out []stickerEffectInfo
	seen := map[int]bool{}
	for _, row := range rows {
		eid, _ := strconv.Atoi(field(row, "effectId", "effect_id", "id"))
		if eid <= 0 || seen[eid] {
			continue
		}
		seen[eid] = true
		sid, _ := strconv.Atoi(field(row, "stickerId", "sticker_id", "sid"))
		cid, _ := strconv.Atoi(field(row, "cateId", "catId", "cate_id", "cid"))
		frames, _ := strconv.Atoi(field(row, "totalFrames", "total_frames", "frames"))
		dur, _ := strconv.Atoi(field(row, "duration", "frameDuration", "durationMs"))
		out = append(out, stickerEffectInfo{
			EffectID:    eid,
			StickerID:   sid,
			CateID:      cid,
			Name:        field(row, "name", "title", "text"),
			ThumbURL:    sanitizeRemoteStickerURL(field(row, "thumbUrl", "thumb", "stickerUrl")),
			EffectURL:   sanitizeRemoteStickerURL(field(row, "effectUrl", "url", "resourceUrl")),
			SpriteURL:   sanitizeRemoteStickerURL(field(row, "stickerSpriteUrl", "spriteUrl")),
			TotalFrames: frames,
			DurationMS:  dur,
		})
	}
	return out
}

func parseSuggestKeywords(data json.RawMessage) []string {
	raw := decodeObject(data)
	if len(raw) == 0 {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	var direct []string
	if json.Unmarshal(raw, &direct) == nil {
		for _, k := range direct {
			add(k)
		}
		return out
	}
	if obj := boardObject(raw); obj != nil {
		for _, k := range []string{"keywords", "list", "items", "data"} {
			if v := obj[k]; len(v) > 0 {
				var arr []string
				if json.Unmarshal(decodeObject(v), &arr) == nil {
					for _, s := range arr {
						add(s)
					}
				}
			}
		}
	}
	for _, row := range objects(raw, "keywords", "items", "list", "data") {
		add(field(row, "keyword", "text", "name"))
	}
	return out
}

// --- Static Transparent Sticker Decoding & Animated WebP / Sprite Player (F-039, F-040) ---

type webpAnimFrame struct {
	img      *image.NRGBA
	duration time.Duration
}

type webpAnimDecoded struct {
	w, h      int
	loopCount int
	isStrip   bool
	fkey      int
	frames    []webpAnimFrame
}

func readU24LE(b []byte) int {
	return int(b[0]) | int(b[1])<<8 | int(b[2])<<16
}

func wrapANMFSubChunkAsWebP(sub []byte, fw, fh int) ([]byte, bool) {
	hasAlpha := false
	hasImage := false
	subOff := 0
	for subOff+8 <= len(sub) {
		cc := string(sub[subOff : subOff+4])
		sz := int(binary.LittleEndian.Uint32(sub[subOff+4 : subOff+8]))
		subOff += 8
		if sz < 0 || subOff+sz > len(sub) {
			return nil, false
		}
		if cc == "ALPH" {
			hasAlpha = true
		} else if cc == "VP8 " || cc == "VP8L" {
			hasImage = true
		}
		subOff += sz + (sz & 1)
	}
	if !hasImage {
		return nil, false
	}
	var out bytes.Buffer
	pad := len(sub) & 1
	bodyLen := 4 + len(sub) + pad
	if hasAlpha {
		bodyLen += 18 // 8-byte VP8X header + 10-byte VP8X payload
	}
	out.Grow(8 + bodyLen)
	out.WriteString("RIFF")
	var szBuf [4]byte
	binary.LittleEndian.PutUint32(szBuf[:], uint32(bodyLen))
	out.Write(szBuf[:])
	out.WriteString("WEBP")
	if hasAlpha {
		out.WriteString("VP8X")
		binary.LittleEndian.PutUint32(szBuf[:], 10)
		out.Write(szBuf[:])
		var vp8x [10]byte
		vp8x[0] = 0x10 // alpha bit
		vp8x[4], vp8x[5], vp8x[6] = byte(fw-1), byte((fw-1)>>8), byte((fw-1)>>16)
		vp8x[7], vp8x[8], vp8x[9] = byte(fh-1), byte((fh-1)>>8), byte((fh-1)>>16)
		out.Write(vp8x[:])
	}
	out.Write(sub)
	if pad != 0 {
		out.WriteByte(0)
	}
	return out.Bytes(), true
}

func toNRGBA(src image.Image) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 {
		return nil
	}
	if nrgba, ok := src.(*image.NRGBA); ok && nrgba.Rect.Min == (image.Point{}) {
		return nrgba
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(im, im.Rect, src, b.Min, draw.Src)
	return im
}

func cloneNRGBA(src *image.NRGBA) *image.NRGBA {
	if src == nil {
		return nil
	}
	dst := image.NewNRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	return dst
}

// compositeNRGBAOver performs exact straight-alpha Porter-Duff source-over
// compositing of src onto dst at offset (ox, oy).
func compositeNRGBAOver(dst, src *image.NRGBA, ox, oy int) {
	if dst == nil || src == nil {
		return
	}
	db := dst.Bounds()
	sb := src.Bounds()
	for sy := 0; sy < sb.Dy(); sy++ {
		dy := oy + sy
		if dy < db.Min.Y || dy >= db.Max.Y {
			continue
		}
		for sx := 0; sx < sb.Dx(); sx++ {
			dx := ox + sx
			if dx < db.Min.X || dx >= db.Max.X {
				continue
			}
			si := sy*src.Stride + sx*4
			sa := uint32(src.Pix[si+3])
			if sa == 0 {
				continue
			}
			di := (dy-db.Min.Y)*dst.Stride + (dx-db.Min.X)*4
			if sa == 255 {
				dst.Pix[di+0] = src.Pix[si+0]
				dst.Pix[di+1] = src.Pix[si+1]
				dst.Pix[di+2] = src.Pix[si+2]
				dst.Pix[di+3] = 255
				continue
			}
			sr := uint32(src.Pix[si+0])
			sg := uint32(src.Pix[si+1])
			sbv := uint32(src.Pix[si+2])
			dr := uint32(dst.Pix[di+0])
			dg := uint32(dst.Pix[di+1])
			dbv := uint32(dst.Pix[di+2])
			da := uint32(dst.Pix[di+3])
			invA := 255 - sa
			outA := sa + (da*invA+127)/255
			if outA == 0 {
				dst.Pix[di+0], dst.Pix[di+1], dst.Pix[di+2], dst.Pix[di+3] = 0, 0, 0, 0
				continue
			}
			outR := (sr*sa + (dr*da*invA+127)/255 + outA/2) / outA
			outG := (sg*sa + (dg*da*invA+127)/255 + outA/2) / outA
			outB := (sbv*sa + (dbv*da*invA+127)/255 + outA/2) / outA
			dst.Pix[di+0] = uint8(min(255, outR))
			dst.Pix[di+1] = uint8(min(255, outG))
			dst.Pix[di+2] = uint8(min(255, outB))
			dst.Pix[di+3] = uint8(min(255, outA))
		}
	}
}

func fillNRGBARect(dst *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	if dst == nil {
		return
	}
	r = r.Intersect(dst.Bounds())
	if r.Empty() {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := (y - dst.Rect.Min.Y) * dst.Stride
		for x := r.Min.X; x < r.Max.X; x++ {
			i := row + (x-dst.Rect.Min.X)*4
			dst.Pix[i+0] = c.R
			dst.Pix[i+1] = c.G
			dst.Pix[i+2] = c.B
			dst.Pix[i+3] = c.A
		}
	}
}

func clampWebPFrameDuration(ms int) time.Duration {
	if ms < 20 {
		ms = 100
	}
	if ms > stickerMaxDurationMS {
		ms = stickerMaxDurationMS
	}
	return time.Duration(ms) * time.Millisecond
}

// decodeAnimatedWebP parses a RIFF WEBP container and decodes ALL ANMF frames
// (canvas dimensions, ANIM background/loop, frame x/y offsets, alpha blending,
// disposal method, and per-frame durations) into composited RGBA frames.
func decodeAnimatedWebP(data []byte) (*webpAnimDecoded, bool) {
	return decodeWebPFrames(data, stickerWebP)
}

type webPDecodeMode uint8

const (
	stickerWebP webPDecodeMode = iota
	photoPosterWebP
	photoAnimationWebP
)

func decodeWebPFrames(data []byte, mode webPDecodeMode) (*webpAnimDecoded, bool) {
	inputLimit, dimLimit, pixelLimit := stickerMaxDecodeBytes, webpAnimMaxDim, stickerMaxPixels
	if mode != stickerWebP {
		inputLimit = maxViewerBytes
	}
	if mode == photoPosterWebP {
		// Keep one frame at the ordinary static photo limits, even if the
		// complete animation would exceed the playback budget.
		dimLimit, pixelLimit = previewMaxDim, previewMaxPixels
	}
	if len(data) < 20 || len(data) > inputLimit || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, false
	}
	end := int64(binary.LittleEndian.Uint32(data[4:8])) + 8
	if end < 20 || end > int64(len(data)) {
		return nil, false
	}
	data = data[:end]
	type rawANMF struct {
		x, y, w, h int
		durMS      int
		blend      bool
		disposeBg  bool
		sub        []byte
	}
	var canvasW, canvasH int
	var loopCount int
	var anmfs []rawANMF

	off := 12
scan:
	for off+8 <= len(data) {
		fourCC := string(data[off : off+4])
		chunkSz := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if chunkSz < 0 || off+chunkSz > len(data) {
			return nil, false
		}
		payload := data[off : off+chunkSz]
		off += chunkSz + (chunkSz & 1)
		switch fourCC {
		case "VP8X":
			if len(payload) >= 10 {
				canvasW = readU24LE(payload[4:7]) + 1
				canvasH = readU24LE(payload[7:10]) + 1
			}
		case "ANIM":
			if len(payload) >= 6 {
				loopCount = int(binary.LittleEndian.Uint16(payload[4:6]))
			}
		case "ANMF":
			if len(payload) <= 16 {
				return nil, false
			}
			if len(anmfs) >= webpAnimMaxFrames {
				if mode == photoAnimationWebP {
					return nil, false
				}
				continue
			}
			fx := readU24LE(payload[0:3]) * 2
			fy := readU24LE(payload[3:6]) * 2
			fw := readU24LE(payload[6:9]) + 1
			fh := readU24LE(payload[9:12]) + 1
			durMS := readU24LE(payload[12:15])
			flags := payload[15]
			if fw < 1 || fh < 1 || fw > dimLimit || fh > dimLimit || int64(fw)*int64(fh) > int64(pixelLimit) {
				return nil, false
			}
			anmfs = append(anmfs, rawANMF{
				x:         fx,
				y:         fy,
				w:         fw,
				h:         fh,
				durMS:     durMS,
				blend:     (flags & 0x02) == 0,
				disposeBg: (flags & 0x01) != 0,
				sub:       payload[16:],
			})
			if mode == photoPosterWebP {
				break scan
			}
		}
	}
	if len(anmfs) == 0 {
		return nil, false
	}
	if canvasW < 1 || canvasH < 1 {
		for _, f := range anmfs {
			canvasW = max(canvasW, f.x+f.w)
			canvasH = max(canvasH, f.y+f.h)
		}
	}
	if canvasW < 1 || canvasH < 1 || canvasW > dimLimit || canvasH > dimLimit || int64(canvasW)*int64(canvasH) > int64(pixelLimit) {
		return nil, false
	}
	if mode == photoAnimationWebP && int64(canvasW)*int64(canvasH)*int64(len(anmfs)) > webpAnimMaxTotalPixels {
		return nil, false
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	frames := make([]webpAnimFrame, 0, len(anmfs))
	var totalPixels int64
	for _, af := range anmfs {
		if af.x+af.w > canvasW || af.y+af.h > canvasH {
			return nil, false
		}
		totalPixels += int64(canvasW) * int64(canvasH)
		if totalPixels > webpAnimMaxTotalPixels {
			break
		}
		single, ok := wrapANMFSubChunkAsWebP(af.sub, af.w, af.h)
		if !ok {
			if len(frames) == 0 || mode == photoAnimationWebP {
				return nil, false
			}
			break
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(single))
		if err != nil || cfg.Width != af.w || cfg.Height != af.h {
			return nil, false
		}
		decoded, _, err := image.Decode(bytes.NewReader(single))
		if err != nil {
			if len(frames) == 0 || mode == photoAnimationWebP {
				return nil, false
			}
			break
		}
		frImg := toNRGBA(decoded)
		if frImg == nil {
			if mode == photoAnimationWebP {
				return nil, false
			}
			continue
		}
		dstRect := image.Rect(af.x, af.y, af.x+frImg.Bounds().Dx(), af.y+frImg.Bounds().Dy()).Intersect(canvas.Bounds())
		if !dstRect.Empty() {
			if af.blend {
				compositeNRGBAOver(canvas, frImg, af.x, af.y)
			} else {
				srcPt := image.Pt(dstRect.Min.X-af.x, dstRect.Min.Y-af.y)
				draw.Draw(canvas, dstRect, frImg, srcPt, draw.Src)
			}
		}
		if mode == photoPosterWebP {
			return &webpAnimDecoded{w: canvasW, h: canvasH, frames: []webpAnimFrame{{img: canvas}}}, true
		}
		frames = append(frames, webpAnimFrame{
			img:      cloneNRGBA(canvas),
			duration: clampWebPFrameDuration(af.durMS),
		})
		if af.disposeBg {
			dispRect := image.Rect(af.x, af.y, af.x+af.w, af.y+af.h)
			// Match Chromium/Blink/libwebp animated WebP disposal: clear sub-rect to transparent.
			fillNRGBARect(canvas, dispRect, color.NRGBA{0, 0, 0, 0})
		}
	}
	if len(frames) == 0 {
		return nil, false
	}
	return &webpAnimDecoded{
		w:         canvasW,
		h:         canvasH,
		loopCount: loopCount,
		frames:    frames,
	}, true
}

func decodeAnimatedGIFAsSticker(data []byte) (*webpAnimDecoded, bool) {
	if len(data) == 0 || len(data) > stickerMaxDecodeBytes || !playableGIF(data) {
		return nil, false
	}
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err != nil || g == nil || len(g.Image) <= 1 {
		return nil, false
	}
	cw, ch := g.Config.Width, g.Config.Height
	if cw < 1 || ch < 1 {
		for _, fr := range g.Image {
			if fr != nil {
				cw = max(cw, fr.Bounds().Max.X)
				ch = max(ch, fr.Bounds().Max.Y)
			}
		}
	}
	if cw < 1 || ch < 1 || cw > webpAnimMaxDim || ch > webpAnimMaxDim || int64(cw)*int64(ch) > stickerMaxPixels {
		return nil, false
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, cw, ch))
	var restore *image.NRGBA
	frames := make([]webpAnimFrame, 0, min(len(g.Image), webpAnimMaxFrames))
	var totalPixels int64
	for i, fr := range g.Image {
		if i >= webpAnimMaxFrames {
			break
		}
		totalPixels += int64(cw) * int64(ch)
		if totalPixels > webpAnimMaxTotalPixels {
			break
		}
		if i > 0 && g.Image[i-1] != nil {
			prevRect := g.Image[i-1].Bounds().Intersect(canvas.Bounds())
			var prevDisp byte
			if i-1 < len(g.Disposal) {
				prevDisp = g.Disposal[i-1]
			}
			if !prevRect.Empty() {
				switch prevDisp {
				case gif.DisposalBackground:
					draw.Draw(canvas, prevRect, image.Transparent, image.Point{}, draw.Src)
				case gif.DisposalPrevious:
					if restore != nil {
						draw.Draw(canvas, prevRect, restore, prevRect.Min, draw.Src)
					} else {
						draw.Draw(canvas, prevRect, image.Transparent, image.Point{}, draw.Src)
					}
				}
			}
		}
		if fr != nil {
			rect := fr.Bounds().Intersect(canvas.Bounds())
			if !rect.Empty() {
				if i < len(g.Disposal) && g.Disposal[i] == gif.DisposalPrevious {
					if restore == nil {
						restore = image.NewNRGBA(canvas.Bounds())
					}
					draw.Draw(restore, rect, canvas, rect.Min, draw.Src)
				}
				draw.Draw(canvas, rect, fr, rect.Min, draw.Over)
			}
		}
		frames = append(frames, webpAnimFrame{
			img:      cloneNRGBA(canvas),
			duration: gifFrameDelay(g, i),
		})
	}
	if len(frames) <= 1 {
		return nil, false
	}
	return &webpAnimDecoded{
		w:         cw,
		h:         ch,
		loopCount: g.LoopCount,
		frames:    frames,
	}, true
}

// extractAnimatedWebPFirstFrame extracts the first ANMF frame from an animated
// RIFF WEBP container into a valid single-frame RIFF WEBP payload so Go's
// x/image/webp decoder can decode it cleanly without external C dependencies.
func extractAnimatedWebPFirstFrame(data []byte) ([]byte, bool) {
	if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, false
	}
	off := 12
	for off+8 <= len(data) {
		fourCC := string(data[off : off+4])
		chunkSz := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if chunkSz < 0 || off+chunkSz > len(data) {
			return nil, false
		}
		payload := data[off : off+chunkSz]
		off += chunkSz + (chunkSz & 1)
		if fourCC != "ANMF" || len(payload) <= 16 {
			continue
		}
		fw := readU24LE(payload[6:9]) + 1
		fh := readU24LE(payload[9:12]) + 1
		if fw < 1 || fh < 1 || fw > stickerMaxWidth || fh > stickerMaxHeight || int64(fw)*int64(fh) > stickerMaxPixels {
			return nil, false
		}
		return wrapANMFSubChunkAsWebP(payload[16:], fw, fh)
	}
	return nil, false
}

func decodeStickerImage(data []byte) (*image.NRGBA, bool) {
	if len(data) == 0 || len(data) > stickerMaxDecodeBytes {
		return nil, false
	}
	raw := data
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		if extracted, ok := extractAnimatedWebPFirstFrame(raw); ok {
			raw = extracted
			cfg, _, err = image.DecodeConfig(bytes.NewReader(raw))
		}
	}
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > stickerMaxWidth || cfg.Height > stickerMaxHeight || int64(cfg.Width)*int64(cfg.Height) > stickerMaxPixels {
		return nil, false
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		if extracted, ok := extractAnimatedWebPFirstFrame(data); ok && len(extracted) != len(raw) {
			src, _, err = image.Decode(bytes.NewReader(extracted))
		}
		if err != nil {
			return nil, false
		}
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 || w > stickerMaxWidth || h > stickerMaxHeight || int64(w)*int64(h) > stickerMaxPixels {
		return nil, false
	}
	var im *image.NRGBA
	if nrgba, ok := src.(*image.NRGBA); ok && nrgba.Rect.Min == (image.Point{}) {
		im = nrgba
	} else {
		im = image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(im, im.Rect, src, b.Min, draw.Src)
	}
	hasAlpha := false
	for i := 3; i < len(im.Pix); i += 4 {
		if im.Pix[i] < 255 {
			hasAlpha = true
			break
		}
	}
	return im, hasAlpha
}

func stickerContainRect(boxX, boxY, boxW, boxH, imgW, imgH int) rect {
	if boxW <= 0 || boxH <= 0 || imgW <= 0 || imgH <= 0 {
		return rr(boxX, boxY, max(0, boxW), max(0, boxH))
	}
	dw, dh := boxW, boxH
	if imgW*boxH > imgH*boxW {
		dh = max(1, boxW*imgH/imgW)
	} else {
		dw = max(1, boxH*imgW/imgH)
	}
	return rr(boxX+(boxW-dw)/2, boxY+(boxH-dh)/2, dw, dh)
}

// trimTransparentMarginsNRGBA crops excessive empty transparent padding around
// pack bar icons (>25% margin) so icons fill their 30x30 slot crisply.
func trimTransparentMarginsNRGBA(src *image.NRGBA) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 8 || h <= 8 {
		return src
	}
	minX, minY := w, h
	maxX, maxY := -1, -1
	for y := 0; y < h; y++ {
		row := y * src.Stride
		for x := 0; x < w; x++ {
			if src.Pix[row+x*4+3] > 12 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return src
	}
	minX = max(0, minX-1)
	minY = max(0, minY-1)
	maxX = min(w-1, maxX+1)
	maxY = min(h-1, maxY+1)
	tw, th := maxX-minX+1, maxY-minY+1
	// Only trim when transparent padding consumes >25% of either axis.
	if tw*4 > w*3 && th*4 > h*3 {
		return src
	}
	out := image.NewNRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		srcOff := (minY+y)*src.Stride + minX*4
		dstOff := y * out.Stride
		copy(out.Pix[dstOff:dstOff+tw*4], src.Pix[srcOff:srcOff+tw*4])
	}
	return out
}

// isHorizontalSpriteStrip reports whether an image of size (w, h) is genuinely a
// 1-row horizontal multi-frame sprite strip (never a 130x130 square static sticker).
func isHorizontalSpriteStrip(w, h, totalFrames int) bool {
	if w <= h || w < 2 || h < 1 || w*2 < h*3 {
		return false
	}
	if totalFrames > stickerStripMaxFrames || totalFrames == 1 {
		return false
	}
	if totalFrames >= 2 {
		frameW := w / totalFrames
		return frameW >= 1 && frameW*3 >= h
	}
	return w >= h*2
}

// sliceHorizontalSpriteStrip slices a horizontal PNG/JPG/static-WebP sprite
// strip into per-frame RGBA images (capped <= 260x260 each) so ANY frame count
// (including 16-40+ frame 4,160-7,680px wide strips) uploads into a single
// compact streaming GPU texture with zero MAX_TEXTURE_SIZE failure or frame bleed.
func sliceHorizontalSpriteStrip(strip *image.NRGBA, totalFrames, durationMS, fkey int) (*webpAnimDecoded, bool) {
	if strip == nil {
		return nil, false
	}
	b := strip.Bounds()
	w, h := b.Dx(), b.Dy()
	if !isHorizontalSpriteStrip(w, h, totalFrames) {
		return nil, false
	}
	frames := totalFrames
	if frames <= 0 {
		if w >= h*2 && w%h == 0 {
			frames = min(stickerStripMaxFrames, w/h)
		} else if w >= h*2 {
			approx := int(math.Round(float64(w) / float64(h)))
			if approx >= 2 && approx <= stickerStripMaxFrames && w/approx >= 1 && (w/approx)*3 >= h {
				frames = approx
			}
		}
	}
	if frames < 2 || frames > stickerStripMaxFrames || w/frames < 1 || (w/frames)*3 < h {
		return nil, false
	}
	frameW := w / frames
	frameH := h
	if frameW < 1 || frameH < 1 {
		return nil, false
	}
	outW, outH := frameW, frameH
	needScale := false
	if outW > stickerFrameMaxDim || outH > stickerFrameMaxDim {
		needScale = true
		if outW >= outH {
			outH = max(1, outH*stickerFrameMaxDim/outW)
			outW = stickerFrameMaxDim
		} else {
			outW = max(1, outW*stickerFrameMaxDim/outH)
			outH = stickerFrameMaxDim
		}
	}
	if fkey < 0 {
		fkey = 0
	}
	if fkey >= frames {
		fkey = frames - 1
	}
	dur := clampStickerDuration(durationMS)
	sliced := make([]webpAnimFrame, frames)
	for f := 0; f < frames; f++ {
		srcX := b.Min.X + f*frameW
		srcRect := image.Rect(srcX, b.Min.Y, srcX+frameW, b.Min.Y+frameH)
		var fr *image.NRGBA
		if needScale {
			fr = scaleImageHighQuality(strip, srcRect, outW, outH)
		} else {
			fr = image.NewNRGBA(image.Rect(0, 0, frameW, frameH))
			rowBytes := frameW * 4
			for y := 0; y < frameH; y++ {
				srcOff := (srcRect.Min.Y-strip.Rect.Min.Y+y)*strip.Stride + (srcRect.Min.X-strip.Rect.Min.X)*4
				dstOff := y * fr.Stride
				copy(fr.Pix[dstOff:dstOff+rowBytes], strip.Pix[srcOff:srcOff+rowBytes])
			}
		}
		sliced[f] = webpAnimFrame{
			img:      fr,
			duration: dur,
		}
	}
	return &webpAnimDecoded{
		w:       outW,
		h:       outH,
		isStrip: true,
		fkey:    fkey,
		frames:  sliced,
	}, true
}

type stickerSpritePlayer struct {
	stickerID     int
	cateID        int
	effectID      int
	webpAnim      bool
	streamStrip   bool
	webpURL       string
	webpFrames    []webpAnimFrame
	frameDirty    bool
	autoPlay      bool
	totalFrames   int
	frameW        int
	frameH        int
	fkey          int
	frame         int
	duration      time.Duration
	maxIterations int
	iterations    int
	playing       bool
	paused        bool
	stopped       bool
	fallback      bool
	nextTick      time.Time
}

func (p *stickerSpritePlayer) hasStreamFrames() bool {
	return p != nil && len(p.webpFrames) > 1 && (p.webpAnim || p.streamStrip)
}

func (p *stickerSpritePlayer) setAnimFrames(url string, anim *webpAnimDecoded, fkey, durationMS int) {
	if p == nil || anim == nil || len(anim.frames) == 0 {
		return
	}
	p.webpURL = url
	p.webpFrames = anim.frames
	p.frameW = anim.w
	p.frameH = anim.h
	p.totalFrames = len(anim.frames)
	p.fallback = false
	if anim.isStrip {
		p.streamStrip = true
		p.webpAnim = false
		if durationMS > 0 {
			p.duration = clampStickerDuration(durationMS)
		}
		fk := fkey
		if fk == 0 && anim.fkey > 0 {
			fk = anim.fkey
		}
		if fk < 0 {
			fk = 0
		}
		if fk >= p.totalFrames {
			fk = p.totalFrames - 1
		}
		p.fkey = fk
		if p.frame < 0 || p.frame >= p.totalFrames {
			p.frame = p.fkey
		}
	} else {
		p.webpAnim = true
		p.streamStrip = false
		p.fkey = 0
		if p.frame >= p.totalFrames {
			p.frame = 0
		}
	}
	p.frameDirty = true
}

func (p *stickerSpritePlayer) setWebPFrames(url string, anim *webpAnimDecoded) {
	p.setAnimFrames(url, anim, 0, 0)
}

func (p *stickerSpritePlayer) currentFrameDuration() time.Duration {
	if p == nil {
		return clampStickerDuration(0)
	}
	if p.streamStrip {
		return p.duration
	}
	if len(p.webpFrames) > 0 && p.frame >= 0 && p.frame < len(p.webpFrames) {
		return p.webpFrames[p.frame].duration
	}
	return p.duration
}

func (p *stickerSpritePlayer) syncFrameTexture(t *tex) {
	if p == nil || (!p.webpAnim && !p.streamStrip) || len(p.webpFrames) == 0 || t == nil || t.id == 0 || t.packed {
		return
	}
	f := max(0, min(p.frame, len(p.webpFrames)-1))
	if t.streamFrameSet && t.streamFrame == f {
		if activePaintSub == nil {
			p.frameDirty = false
		}
		return
	}
	im := p.webpFrames[f].img
	if im == nil || len(im.Pix) == 0 || renderer == 0 || api.UpdateTexture == nil {
		return
	}
	if (t.pw > 0 && im.Rect.Dx() != t.pw) || (t.ph > 0 && im.Rect.Dy() != t.ph) {
		return
	}
	if api.UpdateTexture(t.id, nil, &im.Pix[0], int32(im.Stride)) == 0 {
		t.streamFrame = f
		t.streamFrameSet = true
		if activePaintSub == nil {
			p.frameDirty = false
		}
	}
}

func (p *stickerSpritePlayer) syncWebPTexture(t *tex) {
	p.syncFrameTexture(t)
}

func clampStickerDuration(ms int) time.Duration {
	if ms <= 0 {
		ms = stickerDefaultDurationMS
	}
	if ms < stickerMinDurationMS {
		ms = stickerMinDurationMS
	}
	if ms > stickerMaxDurationMS {
		ms = stickerMaxDurationMS
	}
	return time.Duration(ms) * time.Millisecond
}

func newStickerSpritePlayer(meta stickerMeta, spriteW, spriteH, maxIterations int) *stickerSpritePlayer {
	p := &stickerSpritePlayer{
		stickerID:     meta.Item.ID,
		cateID:        meta.cateID(),
		effectID:      meta.EffectID,
		webpAnim:      meta.isWebPAnim(),
		duration:      clampStickerDuration(meta.DurationMS),
		maxIterations: max(0, maxIterations),
	}
	if p.webpAnim {
		if spriteW <= 0 || spriteH <= 0 {
			p.totalFrames = 1
			p.fallback = true
			p.stopped = true
			return p
		}
		// If ext === 2 points to a wide horizontal static WebP strip (non-ANMF),
		// fall through to horizontal strip slicing instead of freezing!
		if spriteW >= spriteH*2 && (meta.TotalFrames > 1 || spriteW%spriteH == 0) {
			p.webpAnim = false
		} else {
			// Animated WebP (ext === 2): render centered contain without horizontal strip slicing.
			p.totalFrames = 1
			p.frameW = spriteW
			p.frameH = spriteH
			p.stopped = true
			return p
		}
	}
	frames := meta.TotalFrames
	if !isHorizontalSpriteStrip(spriteW, spriteH, frames) {
		p.totalFrames = 1
		p.fallback = true
		p.stopped = true
		return p
	}
	if frames <= 0 && spriteH > 0 && spriteW >= spriteH*2 && spriteW%spriteH == 0 {
		frames = min(stickerStripMaxFrames, spriteW/spriteH)
	}
	if spriteW <= 0 || spriteH <= 0 || frames < 2 || spriteW/frames < 1 || (spriteW/frames)*3 < spriteH || frames > stickerStripMaxFrames {
		p.totalFrames = 1
		p.fallback = true
		p.stopped = true
		return p
	}
	p.totalFrames = frames
	p.frameW = spriteW / frames
	p.frameH = spriteH
	fkey := meta.Item.Fkey
	if fkey < 0 {
		fkey = 0
	}
	if fkey >= frames {
		fkey = frames - 1
	}
	p.fkey = fkey
	p.frame = fkey
	return p
}

func (p *stickerSpritePlayer) Start(now time.Time) {
	if p == nil || p.fallback || (!p.webpAnim && !p.streamStrip && p.totalFrames < 2) {
		return
	}
	p.playing = true
	p.paused = false
	p.stopped = false
	p.iterations = 0
	p.frame = p.fkey
	p.frameDirty = true
	p.nextTick = now.Add(p.currentFrameDuration())
}

func (p *stickerSpritePlayer) Stop() {
	if p == nil {
		return
	}
	p.playing = false
	p.paused = false
	p.stopped = true
	p.iterations = 0
	p.frame = p.fkey
	p.frameDirty = true
	p.nextTick = time.Time{}
}

func (p *stickerSpritePlayer) Pause() {
	if p == nil || !p.playing {
		return
	}
	p.paused = true
}

func (p *stickerSpritePlayer) Resume(now time.Time) {
	if p == nil || p.fallback || (!p.webpAnim && !p.streamStrip && p.totalFrames < 2) {
		return
	}
	if !p.playing {
		p.Start(now)
		return
	}
	p.paused = false
	p.nextTick = now.Add(p.currentFrameDuration())
}

func (p *stickerSpritePlayer) Advance(now time.Time) bool {
	if p == nil || p.fallback || !p.playing || p.paused || p.stopped || p.totalFrames < 2 {
		return false
	}
	if (p.webpAnim || p.streamStrip) && len(p.webpFrames) < 2 {
		return false
	}
	if p.nextTick.IsZero() {
		p.nextTick = now.Add(p.currentFrameDuration())
		return false
	}
	if now.Before(p.nextTick) {
		return false
	}
	nextFrame := (p.frame + 1) % p.totalFrames
	if nextFrame == 0 {
		p.iterations++
		if p.maxIterations > 0 && p.iterations >= p.maxIterations {
			p.Stop()
			return true
		}
	}
	p.frame = nextFrame
	p.frameDirty = true
	p.nextTick = now.Add(p.currentFrameDuration())
	return true
}

func (p *stickerSpritePlayer) FrameRect() rect {
	if p == nil || p.fallback || p.frameW <= 0 || p.frameH <= 0 {
		return rect{}
	}
	if p.webpAnim || p.streamStrip {
		return rr(0, 0, p.frameW, p.frameH)
	}
	if p.totalFrames < 2 {
		return rect{}
	}
	f := max(0, min(p.frame, p.totalFrames-1))
	return rr(f*p.frameW, 0, p.frameW, p.frameH)
}

func (p *stickerSpritePlayer) IsWebPAnim() bool {
	return p != nil && p.webpAnim && !p.fallback
}

func (p *stickerSpritePlayer) IsStaticFallback() bool {
	return p == nil || p.fallback
}

func (p *stickerSpritePlayer) CurrentFrame() int {
	if p == nil {
		return 0
	}
	return p.frame
}

// --- Bounded Main-Thread Sticker Media & Texture Cache ---

type stickerImageResult struct {
	url      string
	im       *image.NRGBA
	webpAnim *webpAnimDecoded
}

type stickerMediaFailure struct {
	attempts  int
	retryAt   time.Time
	exhausted bool
}

type stickerStripHint struct {
	isSprite    bool
	totalFrames int
	durationMS  int
	fkey        int
}

type stickerMediaCache struct {
	mu            sync.Mutex
	inMemory      map[string]*image.NRGBA
	inMemoryAnims map[string]*webpAnimDecoded
	webpAnims     map[string]*webpAnimDecoded
	stripHints    map[string]stickerStripHint
	pending       map[string]bool
	failed        map[string]stickerMediaFailure
	recentlyUsed  map[string]int
	done          chan stickerImageResult
	fetchSem      chan struct{}
	timelineAnim  map[string]*stickerSpritePlayer
	timelineSeen  map[string]int
	timelineHover map[string]bool
	nowFn         func() time.Time
}

var stickerMedia = newStickerMediaCache()

func newStickerMediaCache() *stickerMediaCache {
	return &stickerMediaCache{
		inMemory:      map[string]*image.NRGBA{},
		inMemoryAnims: map[string]*webpAnimDecoded{},
		webpAnims:     map[string]*webpAnimDecoded{},
		stripHints:    map[string]stickerStripHint{},
		pending:       map[string]bool{},
		failed:        map[string]stickerMediaFailure{},
		recentlyUsed:  map[string]int{},
		done:          make(chan stickerImageResult, stickerMediaDoneCap),
		fetchSem:      make(chan struct{}, stickerMediaFetchConcurrency),
		timelineAnim:  map[string]*stickerSpritePlayer{},
		timelineSeen:  map[string]int{},
		timelineHover: map[string]bool{},
	}
}

func (c *stickerMediaCache) setStripHint(url string, hint stickerStripHint) {
	if c == nil || url == "" {
		return
	}
	c.mu.Lock()
	prev := c.stripHints[url]
	if hint.isSprite {
		prev.isSprite = true
	}
	if hint.totalFrames > 0 {
		prev.totalFrames = hint.totalFrames
	}
	if hint.durationMS > 0 {
		prev.durationMS = hint.durationMS
	}
	if hint.fkey > 0 {
		prev.fkey = hint.fkey
	}
	c.stripHints[url] = prev
	c.mu.Unlock()
}

func (c *stickerMediaCache) getStripHint(url string) stickerStripHint {
	if c == nil || url == "" {
		return stickerStripHint{}
	}
	c.mu.Lock()
	h := c.stripHints[url]
	c.mu.Unlock()
	return h
}

func (c *stickerMediaCache) clock() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *stickerMediaCache) registerMemoryImage(url string, im *image.NRGBA) {
	if c == nil || url == "" || im == nil {
		return
	}
	c.mu.Lock()
	c.inMemory[url] = im
	delete(c.failed, url)
	c.mu.Unlock()
}

func (c *stickerMediaCache) registerMemoryWebPAnim(url string, anim *webpAnimDecoded) {
	if c == nil || url == "" || anim == nil || len(anim.frames) == 0 {
		return
	}
	c.mu.Lock()
	c.inMemory[url] = anim.frames[0].img
	c.inMemoryAnims[url] = anim
	c.webpAnims[url] = anim
	delete(c.failed, url)
	c.mu.Unlock()
}

func (c *stickerMediaCache) getWebPAnim(url string) *webpAnimDecoded {
	if c == nil || url == "" {
		return nil
	}
	c.mu.Lock()
	anim := c.webpAnims[url]
	if anim == nil {
		anim = c.inMemoryAnims[url]
	}
	c.mu.Unlock()
	return anim
}

func (c *stickerMediaCache) key(url string) key {
	return key{stickerTextureType, 0, 0, url}
}

func (c *stickerMediaCache) isFailed(url string) bool {
	if c == nil || url == "" {
		return true
	}
	c.mu.Lock()
	f, ok := c.failed[url]
	c.mu.Unlock()
	return ok && f.exhausted
}

func (c *stickerMediaCache) isPending(url string) bool {
	if c == nil || url == "" {
		return false
	}
	c.mu.Lock()
	p := c.pending[url]
	c.mu.Unlock()
	return p
}

func (c *stickerMediaCache) isRetryable(url string, now time.Time) bool {
	if c == nil || url == "" {
		return false
	}
	c.mu.Lock()
	f, ok := c.failed[url]
	c.mu.Unlock()
	return ok && !f.exhausted
}

func stickerMediaRetryDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return 3 * time.Second
	}
	return 10 * time.Second
}

func (c *stickerMediaCache) markFailed(url string) {
	if c == nil || url == "" {
		return
	}
	now := c.clock()
	c.mu.Lock()
	if len(c.failed) >= 128 {
		clear(c.failed)
	}
	f := c.failed[url]
	f.attempts++
	if f.attempts >= stickerMediaMaxRetries {
		f.exhausted = true
		f.retryAt = time.Time{}
	} else {
		f.retryAt = now.Add(stickerMediaRetryDelay(f.attempts))
	}
	c.failed[url] = f
	delete(c.pending, url)
	c.mu.Unlock()
}

// collect uploads decoded images into SDL textures strictly on the SDL main thread.
func (c *stickerMediaCache) collect() bool {
	if c == nil || activePaintSub != nil {
		return false
	}
	dirty := false
	for range stickerMediaCollectBatch {
		select {
		case res := <-c.done:
			c.mu.Lock()
			delete(c.pending, res.url)
			if res.im != nil {
				delete(c.failed, res.url)
			}
			if res.webpAnim != nil && len(res.webpAnim.frames) > 1 {
				c.webpAnims[res.url] = res.webpAnim
			}
			c.mu.Unlock()
			if res.im == nil {
				c.markFailed(res.url)
				continue
			}
			c.uploadMainThread(res.url, res.im)
			dirty = true
		default:
			return dirty
		}
	}
	if len(c.done) > 0 {
		wakeUI()
	}
	return dirty
}

func destroyStickerTexture(k key) {
	t := textures[k]
	if t == nil {
		return
	}
	if !t.packed && t.id != 0 && renderer != 0 && api.DestroyTexture != nil {
		api.DestroyTexture(t.id)
	}
	t.srcNRGBA = nil
	delete(textures, k)
}

func (c *stickerMediaCache) uploadMainThread(url string, im *image.NRGBA) *tex {
	if renderer == 0 || activePaintSub != nil || im == nil || url == "" {
		return nil
	}
	k := c.key(url)
	destroyStickerTexture(k)

	anim := c.getWebPAnim(url)
	uploadImg := im
	initialFrame := 0
	// CPU-slice wide horizontal sprite strips into per-frame images (<= 260x260)
	// and upload a single streaming GPU texture so wide strips (up to 16384px)
	// never exceed GPU MAX_TEXTURE_SIZE or waste VRAM.
	if anim == nil {
		hint := c.getStripHint(url)
		w, h := im.Rect.Dx(), im.Rect.Dy()
		if isHorizontalSpriteStrip(w, h, hint.totalFrames) && (w > 4096 || hint.isSprite || w >= h*2) {
			if sliced, ok := sliceHorizontalSpriteStrip(im, hint.totalFrames, hint.durationMS, hint.fkey); ok && len(sliced.frames) > 1 {
				c.mu.Lock()
				c.webpAnims[url] = sliced
				c.mu.Unlock()
				anim = sliced
				initialFrame = max(0, min(sliced.fkey, len(sliced.frames)-1))
				uploadImg = sliced.frames[initialFrame].img
			}
		}
	} else if len(anim.frames) > 1 {
		if anim.isStrip {
			initialFrame = max(0, min(anim.fkey, len(anim.frames)-1))
		}
		if anim.frames[initialFrame].img != nil {
			uploadImg = anim.frames[initialFrame].img
		}
	}

	var t *tex
	// Multi-frame animated WebP/GIF & CPU-sliced horizontal strip textures are
	// updated in place via SDL_UpdateTexture; allocate a dedicated standalone
	// single-frame streaming linear texture (<= 260x260 for strips).
	if anim != nil && len(anim.frames) > 1 && api.CreateTexture != nil && api.UpdateTexture != nil {
		w, h := uploadImg.Rect.Dx(), uploadImg.Rect.Dy()
		if w > 0 && h > 0 {
			id := api.CreateTexture(renderer, rgba32, 1, int32(w), int32(h))
			if id == 0 {
				id = api.CreateTexture(renderer, rgba32, 0, int32(w), int32(h))
			}
			if id != 0 {
				if api.UpdateTexture(id, nil, &uploadImg.Pix[0], int32(uploadImg.Stride)) == 0 {
					if api.SetTextureBlendMode != nil {
						api.SetTextureBlendMode(id, 1)
					}
					if api.SetTextureScaleMode != nil {
						_ = api.SetTextureScaleMode(id, 1)
					}
					t = &tex{
						id:             id,
						w:              w,
						h:              h,
						pw:             w,
						ph:             h,
						frame:          frame,
						src:            rr(0, 0, w, h),
						streamFrame:    initialFrame,
						streamFrameSet: true,
					}
					textures[k] = t
					if activePaintSub == nil {
						bumpMainMediaTexGen()
						markSubWindowsDirtyForMedia(stickerTextureType)
					}
				} else if api.DestroyTexture != nil {
					api.DestroyTexture(id)
				}
			}
		}
	}
	if t == nil {
		t = upload(k, uploadImg)
	}
	if t != nil {
		c.recentlyUsed[url] = frame
		c.evictLRU()
	}
	return t
}

func (c *stickerMediaCache) evictLRU() {
	for len(c.recentlyUsed) > stickerTextureCacheLimit {
		var oldestURL string
		oldestFrame := math.MaxInt
		for u, f := range c.recentlyUsed {
			if f < oldestFrame {
				oldestURL, oldestFrame = u, f
			}
		}
		if oldestURL == "" {
			break
		}
		delete(c.recentlyUsed, oldestURL)
		destroyStickerTexture(c.key(oldestURL))
		c.mu.Lock()
		if _, keepMem := c.inMemoryAnims[oldestURL]; !keepMem {
			delete(c.webpAnims, oldestURL)
		}
		c.mu.Unlock()
	}
}

// clear destroys all sticker textures strictly on the SDL main thread.
func (c *stickerMediaCache) clear() {
	if c == nil {
		return
	}
	for k := range textures {
		if k.typ == stickerTextureType {
			destroyStickerTexture(k)
		}
	}
	c.mu.Lock()
	clear(c.pending)
	clear(c.failed)
	clear(c.stripHints)
	for u := range c.webpAnims {
		if _, keep := c.inMemoryAnims[u]; !keep {
			delete(c.webpAnims, u)
		}
	}
	c.mu.Unlock()
	clear(c.recentlyUsed)
	clear(c.timelineAnim)
	clear(c.timelineSeen)
	clear(c.timelineHover)
	stickerDetails.clear()
}

// textureSprite records sprite-strip hints before fetching/uploading so wide
// horizontal sprite strips are always CPU-sliced into <= 260x260 streaming frames.
func (c *stickerMediaCache) textureSprite(url string, meta stickerMeta, notify func()) *tex {
	if c == nil || url == "" || !validStickerMediaURL(url) {
		return nil
	}
	c.setStripHint(url, stickerStripHint{
		isSprite:    true,
		totalFrames: meta.TotalFrames,
		durationMS:  meta.DurationMS,
		fkey:        meta.Item.Fkey,
	})
	// If already uploaded earlier on main as a wide raw strip (without strip hint),
	// convert it in place into a single-frame streaming texture now.
	if activePaintSub == nil {
		k := c.key(url)
		if t := textures[k]; t != nil && c.getWebPAnim(url) == nil && t.srcNRGBA != nil {
			if isHorizontalSpriteStrip(t.w, t.h, meta.TotalFrames) {
				return c.uploadMainThread(url, t.srcNRGBA)
			}
		}
	}
	return c.texture(url, notify)
}

func (c *stickerMediaCache) texture(url string, notify func()) *tex {
	if c == nil || url == "" || !validStickerMediaURL(url) {
		return nil
	}
	k := c.key(url)
	if activePaintSub != nil {
		if t := textures[k]; t != nil && t.id != 0 {
			t.frame = frame
			return t
		}
		if t := ensureSubMediaTexture(k); t != nil {
			t.frame = frame
			return t
		}
		// If main already holds this texture (e.g. pending mirror), do not refetch or
		// upload on the sub-window renderer.
		if mainTexturesRef != nil && mainTexturesRef[k] != nil {
			return nil
		}
	} else {
		c.collect()
		if t := textures[k]; t != nil {
			t.frame = frame
			c.recentlyUsed[url] = frame
			return t
		}
	}
	now := c.clock()
	c.mu.Lock()
	mem := c.inMemory[url]
	fail, hasFail := c.failed[url]
	inFlight := c.pending[url]
	c.mu.Unlock()
	if mem != nil {
		if activePaintSub != nil {
			return nil
		}
		return c.uploadMainThread(url, mem)
	}
	if inFlight || strings.HasPrefix(url, "sample://") || strings.HasPrefix(url, "mem://") {
		return nil
	}
	if hasFail && (fail.exhausted || (!fail.retryAt.IsZero() && now.Before(fail.retryAt))) {
		return nil
	}
	if online == nil || online.ctx == nil || online.wg == nil {
		return nil
	}
	c.mu.Lock()
	c.pending[url] = true
	c.mu.Unlock()
	parent := online.ctx
	sem := c.fetchSem
	online.wg.Go(func() {
		if sem != nil {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-parent.Done():
				c.mu.Lock()
				delete(c.pending, url)
				c.mu.Unlock()
				return
			}
		}
		ctx, stop := context.WithTimeout(parent, 15*time.Second)
		defer stop()
		var decoded *image.NRGBA
		var anim *webpAnimDecoded
		body, err := stickerMediaResponse(ctx, http.DefaultClient, url, stickerMaxDecodeBytes)
		if err == nil {
			raw, readErr := io.ReadAll(io.LimitReader(body, stickerMaxDecodeBytes+1))
			body.Close()
			if readErr == nil && len(raw) <= stickerMaxDecodeBytes && ctx.Err() == nil {
				if wa, ok := decodeAnimatedWebP(raw); ok && len(wa.frames) > 0 {
					decoded = wa.frames[0].img
					if len(wa.frames) > 1 {
						anim = wa
					}
				} else if ga, ok := decodeAnimatedGIFAsSticker(raw); ok && len(ga.frames) > 0 {
					decoded = ga.frames[0].img
					if len(ga.frames) > 1 {
						anim = ga
					}
				} else {
					decoded, _ = decodeStickerImage(raw)
					if decoded != nil {
						hint := c.getStripHint(url)
						w, h := decoded.Rect.Dx(), decoded.Rect.Dy()
						if isHorizontalSpriteStrip(w, h, hint.totalFrames) && (w > 4096 || hint.isSprite || w >= h*2) {
							if sliced, ok := sliceHorizontalSpriteStrip(decoded, hint.totalFrames, hint.durationMS, hint.fkey); ok && len(sliced.frames) > 1 {
								anim = sliced
								fk := max(0, min(sliced.fkey, len(sliced.frames)-1))
								decoded = sliced.frames[fk].img
							}
						}
					}
				}
			}
		}
		select {
		case c.done <- stickerImageResult{url: url, im: decoded, webpAnim: anim}:
			wakeUI()
			if notify != nil {
				notify()
			}
		case <-parent.Done():
			c.mu.Lock()
			delete(c.pending, url)
			c.mu.Unlock()
		}
	})
	return nil
}

type stickerResolveStatus uint8

const (
	stickerResolveReady stickerResolveStatus = iota
	stickerResolveLoading
	stickerResolveFailed
)

type stickerTexStatus uint8

const (
	stickerTexReady stickerTexStatus = iota
	stickerTexLoading
	stickerTexError
)

type stickerDetailFailure struct {
	attempts  int
	retryAt   time.Time
	exhausted bool
}

// stickerDetailStore caches account-scoped (stickerID -> stickerMeta) metadata
// so URL-less wire chat.sticker messages ({id, catId, type}) resolve immediately
// from picker/session caches or asynchronously via Sticker.GetDetail(sid).
type stickerDetailStore struct {
	mu      sync.Mutex
	account string
	items   map[int]stickerMeta
	order   []int
	pending map[int]bool
	failed  map[int]stickerDetailFailure
	fetchFn func(ctx context.Context, sid int) (json.RawMessage, error)
	nowFn   func() time.Time
}

var stickerDetails = newStickerDetailStore()

func newStickerDetailStore() *stickerDetailStore {
	return &stickerDetailStore{
		items:   make(map[int]stickerMeta, 64),
		pending: make(map[int]bool, 8),
		failed:  make(map[int]stickerDetailFailure, 16),
	}
}

func (s *stickerDetailStore) clock() time.Time {
	if s != nil && s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *stickerDetailStore) ensureAccountLocked() string {
	acct := emojiAccountKey()
	if s.account != acct {
		s.account = acct
		clear(s.items)
		s.order = s.order[:0]
		clear(s.pending)
		clear(s.failed)
	}
	return acct
}

func (s *stickerDetailStore) clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	clear(s.items)
	s.order = s.order[:0]
	clear(s.pending)
	clear(s.failed)
	s.account = ""
	s.mu.Unlock()
}

func (s *stickerDetailStore) putLocked(meta stickerMeta) {
	sid := meta.Item.ID
	if sid <= 0 || (meta.spriteURL() == "" && meta.staticURL() == "") {
		return
	}
	if existing, existed := s.items[sid]; existed {
		// Never clobber cached animation metadata (TotalFrames, DurationMS, Ext,
		// EffectID, Sprite/WebP/GIF URLs, Type) with zeroed fields on send!
		meta = mergeStickerMeta(meta, existing)
	} else {
		if len(s.order) >= stickerDetailCacheLimit {
			evictID := s.order[0]
			copy(s.order, s.order[1:])
			s.order = s.order[:len(s.order)-1]
			delete(s.items, evictID)
		}
		s.order = append(s.order, sid)
		meta.Item = meta.canonicalItem()
	}
	s.items[sid] = meta
	delete(s.pending, sid)
	delete(s.failed, sid)
}

func (s *stickerDetailStore) put(meta stickerMeta) {
	if s == nil || meta.Item.ID <= 0 || (meta.spriteURL() == "" && meta.staticURL() == "") {
		return
	}
	s.mu.Lock()
	s.ensureAccountLocked()
	s.putLocked(meta)
	s.mu.Unlock()
}

func (s *stickerDetailStore) putList(items []stickerMeta) {
	if s == nil || len(items) == 0 {
		return
	}
	s.mu.Lock()
	s.ensureAccountLocked()
	for _, m := range items {
		s.putLocked(m)
	}
	s.mu.Unlock()
}

func (s *stickerDetailStore) get(sid int) (stickerMeta, bool) {
	if s == nil || sid <= 0 {
		return stickerMeta{}, false
	}
	s.mu.Lock()
	s.ensureAccountLocked()
	m, ok := s.items[sid]
	s.mu.Unlock()
	return m, ok
}

func cacheStickerDetailMeta(meta stickerMeta) {
	stickerDetails.put(meta)
}

func cacheStickerDetailList(items []stickerMeta) {
	stickerDetails.putList(items)
}

func stickerDetailRetryDelay(attempt int) time.Duration {
	switch attempt {
	case 1:
		return 2 * time.Second
	case 2:
		return 10 * time.Second
	default:
		return 30 * time.Second
	}
}

func builtInStickerMeta(id int) (stickerMeta, bool) {
	if id < 1 || id > 16 {
		return stickerMeta{}, false
	}
	staticURL := fmt.Sprintf("https://stc-chat.zdn.vn/images/stickers/default/thumb/%d.png", id)
	animURL := fmt.Sprintf("https://stc-chat.zdn.vn/images/stickers/default/%d.gif", id)
	return stickerMeta{
		Item: model.StickerItem{
			ID:            id,
			CateID:        0,
			Type:          7,
			Text:          fmt.Sprintf("Củ hành %d", id),
			StickerURL:    staticURL,
			StickerSprite: animURL,
			StickerGifURL: animURL,
		},
		PackID: 0,
	}, true
}

func normalizeStickerCardURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "sample://sticker/") {
		return raw
	}
	return sanitizeRemoteStickerURL(raw)
}

func stickerMetaFromCard(sc *inbox.StickerCard) stickerMeta {
	if sc == nil {
		return stickerMeta{}
	}
	sid, _ := strconv.Atoi(sc.StickerID.String())
	cid, _ := strconv.Atoi(sc.CateID.String())
	pid, _ := strconv.Atoi(sc.PackID.String())
	gifURL := normalizeStickerCardURL(sc.GifURL)
	spriteURL := normalizeStickerCardURL(sc.SpriteURL)
	if spriteURL == "" && gifURL != "" {
		spriteURL = gifURL
	}
	return stickerMeta{
		Item: model.StickerItem{
			ID:            sid,
			CateID:        cid,
			Type:          sc.Type,
			Text:          sc.Text,
			Fkey:          sc.Fkey,
			StickerURL:    normalizeStickerCardURL(sc.URL),
			StickerSprite: spriteURL,
			StickerWebp:   normalizeStickerCardURL(sc.AnimURL),
			StickerGifURL: gifURL,
			TotalFrames:   sc.TotalFrames,
			Duration:      sc.FrameDurationMS,
			Ext:           sc.Ext,
			EffectID:      sc.EffectID,
			Checksum:      sc.Checksum,
		},
		PackID:      pid,
		TotalFrames: sc.TotalFrames,
		DurationMS:  sc.FrameDurationMS,
		EffectID:    sc.EffectID,
		Checksum:    sc.Checksum,
		Ext:         sc.Ext,
	}
}

func lookupStickerMetaInMemory(sid int) (stickerMeta, bool) {
	if sid <= 0 {
		return stickerMeta{}, false
	}
	matchMeta := func(list []stickerMeta) (stickerMeta, bool) {
		for _, m := range list {
			if m.Item.ID == sid && (m.spriteURL() != "" || m.staticURL() != "") {
				return m, true
			}
		}
		return stickerMeta{}, false
	}
	// 1. Active sticker picker panel packs & recommendations.
	if sheet != nil && sheet.emojis != nil && sheet.emojis.stickers != nil {
		sp := sheet.emojis.stickers
		if m, ok := matchMeta(sp.recommended); ok {
			return m, true
		}
		for _, pk := range sp.packs {
			if m, ok := matchMeta(pk.Stickers); ok {
				return m, true
			}
		}
	}
	// 2. Account-scoped session catalog cache.
	acct := emojiAccountKey()
	stickerSessionMu.Lock()
	if entry := stickerSessionCache[acct]; entry != nil {
		if m, ok := matchMeta(entry.Recommended); ok {
			stickerSessionMu.Unlock()
			return m, true
		}
		for _, pk := range entry.Packs {
			if m, ok := matchMeta(pk.Stickers); ok {
				stickerSessionMu.Unlock()
				return m, true
			}
		}
		for _, items := range entry.PackStickers {
			if m, ok := matchMeta(items); ok {
				stickerSessionMu.Unlock()
				return m, true
			}
		}
	}
	stickerSessionMu.Unlock()
	// 3. Per-account recent stickers (always populated on send from picker!).
	if m, ok := matchMeta(recentStickersForAccount()); ok {
		return m, true
	}
	return stickerMeta{}, false
}

// resolveStickerMeta resolves wire chat.sticker cards carrying only {id, catId, type}
// using pack 0 -> stickerDetailCache -> active picker/session/recent caches -> async GetDetail.
// Even when URLs are already present on the card, merges richer cached animation
// metadata (TotalFrames, DurationMS, Ext, Fkey, EffectID, StickerGifURL) if available.
func resolveStickerMeta(sc *inbox.StickerCard) (stickerMeta, stickerResolveStatus) {
	if sc == nil {
		return stickerMeta{}, stickerResolveFailed
	}
	meta := stickerMetaFromCard(sc)
	sid := meta.Item.ID
	if meta.spriteURL() != "" || meta.staticURL() != "" {
		if sid > 0 {
			if cached, ok := stickerDetails.get(sid); ok {
				meta = mergeStickerMeta(meta, cached)
			} else if found, ok := lookupStickerMetaInMemory(sid); ok {
				meta = mergeStickerMeta(meta, found)
			}
		}
		return meta, stickerResolveReady
	}
	if sid <= 0 {
		return meta, stickerResolveFailed
	}
	// Built-in pack 0 (Củ hành, cateId=0, id=1..16)
	if meta.cateID() == 0 {
		if b, ok := builtInStickerMeta(sid); ok {
			return b, stickerResolveReady
		}
	}
	// Fast O(1) cache lookup
	if cached, ok := stickerDetails.get(sid); ok {
		return cached, stickerResolveReady
	}
	// Fast 0ms in-memory lookup across picker, session catalog, and recent stickers
	if found, ok := lookupStickerMetaInMemory(sid); ok {
		stickerDetails.put(found)
		return found, stickerResolveReady
	}

	// Async fetch via StickerService.GetDetail(sid) (or test hook)
	stickerDetails.mu.Lock()
	acct := stickerDetails.ensureAccountLocked()
	if cached, ok := stickerDetails.items[sid]; ok {
		stickerDetails.mu.Unlock()
		return cached, stickerResolveReady
	}
	fetchFn := stickerDetails.fetchFn
	var client *zalo.Client
	var parentCtx context.Context
	if fetchFn == nil {
		if online == nil || online.c == nil || online.c.Sticker == nil || online.ctx == nil || local != nil {
			stickerDetails.mu.Unlock()
			return meta, stickerResolveFailed
		}
		client = online.c
		parentCtx = online.ctx
	} else {
		parentCtx = context.Background()
		if online != nil && online.ctx != nil {
			parentCtx = online.ctx
		}
	}
	now := stickerDetails.clock()
	if f, hasFail := stickerDetails.failed[sid]; hasFail {
		if f.exhausted {
			stickerDetails.mu.Unlock()
			return meta, stickerResolveFailed
		}
		if !f.retryAt.IsZero() && now.Before(f.retryAt) {
			stickerDetails.mu.Unlock()
			return meta, stickerResolveLoading
		}
	}
	if stickerDetails.pending[sid] || len(stickerDetails.pending) >= 8 {
		stickerDetails.mu.Unlock()
		return meta, stickerResolveLoading
	}
	stickerDetails.pending[sid] = true
	stickerDetails.mu.Unlock()

	go func() {
		ctx, stop := context.WithTimeout(parentCtx, 10*time.Second)
		defer stop()
		var raw json.RawMessage
		var err error
		if fetchFn != nil {
			raw, err = fetchFn(ctx, sid)
		} else {
			raw, err = client.Sticker.GetDetail(ctx, sid)
		}
		var resolved stickerMeta
		var ok bool
		if err == nil && len(raw) > 0 {
			resolved, ok = parseStickerDetailMeta(raw)
			if ok {
				if resolved.Item.ID <= 0 {
					resolved.Item.ID = sid
				}
				if resolved.spriteURL() == "" && resolved.staticURL() == "" {
					ok = false
				}
			}
		}
		stickerDetails.mu.Lock()
		if stickerDetails.account == acct {
			delete(stickerDetails.pending, sid)
			if ok {
				stickerDetails.putLocked(resolved)
			} else {
				f := stickerDetails.failed[sid]
				f.attempts++
				if f.attempts >= stickerDetailMaxRetries {
					f.exhausted = true
					f.retryAt = time.Time{}
				} else {
					f.retryAt = stickerDetails.clock().Add(stickerDetailRetryDelay(f.attempts))
				}
				stickerDetails.failed[sid] = f
			}
		}
		stickerDetails.mu.Unlock()
		wakeUI()
	}()
	return meta, stickerResolveLoading
}

func timelineStickerAnimKey(meta stickerMeta) string {
	return fmt.Sprintf("%d:%d:%s", meta.cateID(), meta.Item.ID, meta.animURL())
}

// timelineStickerTextureStatus resolves metadata and sticker media with explicit
// Ready / Loading / Error status so timeline cards never fall through to
// previewTexture or flash "Chưa tải được" while loading.
func timelineStickerTextureStatus(sc *inbox.StickerCard, now time.Time) (*tex, rect, bool, stickerTexStatus) {
	if sc == nil {
		return nil, rect{}, false, stickerTexError
	}
	meta, rst := resolveStickerMeta(sc)
	if rst == stickerResolveLoading {
		return nil, rect{}, false, stickerTexLoading
	}
	if rst == stickerResolveFailed {
		return nil, rect{}, false, stickerTexError
	}
	animURL := meta.animURL()
	staticURL := meta.staticURL()
	isAnimated := meta.isAnimated() || (animURL != "" && stickerMedia.getWebPAnim(animURL) != nil)
	if !isAnimated && sc.Animated && meta.TotalFrames == 0 && meta.Ext == 0 && sc.SpriteURL != "" {
		isAnimated = true
	}
	if isAnimated && animURL != "" {
		animKey := timelineStickerAnimKey(meta)
		// Mark visible even while spriteTex is downloading/reloading so
		// tickTimelineStickers never falsely pauses an active player mid-load.
		stickerMedia.timelineSeen[animKey] = frame
		if spriteTex := stickerMedia.textureSprite(animURL, meta, nil); spriteTex != nil {
			streamAnim := stickerMedia.getWebPAnim(animURL)
			if meta.isWebPAnim() && (streamAnim == nil || len(streamAnim.frames) <= 1) && spriteTex.w < spriteTex.h*2 {
				// Single-frame / static WebP fallback: render centered contain without horizontal slicing.
				return spriteTex, spriteTex.src, true, stickerTexReady
			}
			player := stickerMedia.timelineAnim[animKey]
			if player == nil {
				player = newStickerSpritePlayer(meta, spriteTex.w, spriteTex.h, stickerDefaultIterations)
				if streamAnim != nil && len(streamAnim.frames) > 1 {
					player.setAnimFrames(animURL, streamAnim, meta.Item.Fkey, meta.DurationMS)
				}
				player.autoPlay = true
				player.Start(now)
				if len(stickerMedia.timelineAnim) >= stickerTextureCacheLimit {
					clear(stickerMedia.timelineAnim)
					clear(stickerMedia.timelineSeen)
					clear(stickerMedia.timelineHover)
				}
				stickerMedia.timelineAnim[animKey] = player
			} else if streamAnim != nil && len(streamAnim.frames) > 1 && len(player.webpFrames) <= 1 {
				player.setAnimFrames(animURL, streamAnim, meta.Item.Fkey, meta.DurationMS)
				player.Start(now)
			}
			if player.paused && !player.stopped {
				player.Resume(now)
			}
			stickerMedia.timelineSeen[animKey] = frame
			if !player.IsStaticFallback() {
				player.Advance(now)
				if player.hasStreamFrames() {
					player.syncFrameTexture(spriteTex)
				}
				return spriteTex, player.FrameRect(), true, stickerTexReady
			}
		}
	}
	if staticURL != "" {
		if t := stickerMedia.texture(staticURL, nil); t != nil {
			// If staticURL itself decoded as a multi-frame WebP/GIF (when spriteURL was empty),
			// promote immediately on the next pass.
			if animURL == "" {
				if wa := stickerMedia.getWebPAnim(staticURL); wa != nil && len(wa.frames) > 1 {
					animKey := fmt.Sprintf("%d:%d:%s", meta.cateID(), meta.Item.ID, staticURL)
					player := stickerMedia.timelineAnim[animKey]
					if player == nil {
						player = newStickerSpritePlayer(meta, t.w, t.h, stickerDefaultIterations)
						player.setAnimFrames(staticURL, wa, meta.Item.Fkey, meta.DurationMS)
						player.autoPlay = true
						player.Start(now)
						stickerMedia.timelineAnim[animKey] = player
					}
					if player.paused && !player.stopped {
						player.Resume(now)
					}
					stickerMedia.timelineSeen[animKey] = frame
					player.Advance(now)
					player.syncFrameTexture(t)
					return t, player.FrameRect(), true, stickerTexReady
				}
			}
			return t, t.src, false, stickerTexReady
		}
	}
	if (isAnimated && animURL != "" && (stickerMedia.isPending(animURL) || stickerMedia.isRetryable(animURL, now))) ||
		(staticURL != "" && (stickerMedia.isPending(staticURL) || stickerMedia.isRetryable(staticURL, now))) {
		return nil, rect{}, false, stickerTexLoading
	}
	return nil, rect{}, false, stickerTexError
}

// timelineStickerTexture exposes F-039 static transparent & F-040 animated sprite
// and multi-frame ANMF WebP rendering for message_cards.go and legacy tests.
func timelineStickerTexture(sc *inbox.StickerCard, now time.Time) (*tex, rect, bool) {
	t, src, anim, _ := timelineStickerTextureStatus(sc, now)
	return t, src, anim
}

// timelineStickerHover implements Zalo PC hover-to-play replay after interation:5
// auto-stop on timeline animated sprite & animated WebP/GIF stickers (regardless of type <= 1).
func timelineStickerHover(sc *inbox.StickerCard, hovered bool, now time.Time) {
	if sc == nil {
		return
	}
	meta, rst := resolveStickerMeta(sc)
	if rst != stickerResolveReady {
		return
	}
	animURL := meta.animURL()
	if animURL == "" {
		return
	}
	isAnimated := meta.isAnimated() || stickerMedia.getWebPAnim(animURL) != nil
	if !isAnimated && sc.Animated && meta.TotalFrames == 0 && meta.Ext == 0 && sc.SpriteURL != "" {
		isAnimated = true
	}
	if !isAnimated {
		return
	}
	animKey := timelineStickerAnimKey(meta)
	prev := stickerMedia.timelineHover[animKey]
	if hovered == prev {
		if hovered {
			if p := stickerMedia.timelineAnim[animKey]; p != nil && p.stopped && !p.IsStaticFallback() {
				p.Start(now)
				stickerMedia.timelineSeen[animKey] = frame
				wakeUI()
			}
		}
		return
	}
	stickerMedia.timelineHover[animKey] = hovered
	p := stickerMedia.timelineAnim[animKey]
	if p == nil {
		if hovered {
			stickerMedia.textureSprite(animURL, meta, wakeUI)
		}
		return
	}
	if p.IsStaticFallback() {
		return
	}
	if hovered {
		if p.stopped || !p.playing || p.paused {
			p.Start(now)
			stickerMedia.timelineSeen[animKey] = frame
			wakeUI()
		}
	} else if p.maxIterations > 0 && p.iterations >= p.maxIterations {
		p.Stop()
	}
}

// timelineStickerHoverAndSync keeps visible timeline animated stickers marked
// seen (preventing false pause in tickTimelineStickers), runs hover-to-play
// replay after interation:5 auto-stop, and syncs the cardView texture/src rect
// in the same frame for both Main and Pop-Out Chat windows.
func timelineStickerHoverAndSync(sc *inbox.StickerCard, hovered bool, now time.Time, preview **tex, srcRect *rect, isAnim *bool) bool {
	if sc == nil {
		return false
	}
	wasPlaying := false
	meta, rst := resolveStickerMeta(sc)
	animURL := meta.animURL()
	animKey := ""
	if rst == stickerResolveReady && animURL != "" {
		animKey = timelineStickerAnimKey(meta)
		stickerMedia.timelineSeen[animKey] = frame
		if p := stickerMedia.timelineAnim[animKey]; p != nil {
			if p.paused && !p.stopped {
				p.Resume(now)
			}
			wasPlaying = p.playing && !p.stopped && !p.paused
			if wasPlaying && p.hasStreamFrames() && preview != nil && *preview != nil {
				p.syncFrameTexture(*preview)
			}
		}
	}
	timelineStickerHover(sc, hovered, now)
	if hovered && animKey != "" {
		if p := stickerMedia.timelineAnim[animKey]; p != nil && p.playing && !p.stopped && !wasPlaying {
			if t, src, anim, st := timelineStickerTextureStatus(sc, now); st == stickerTexReady && t != nil {
				*preview = t
				*srcRect = src
				*isAnim = anim
				return true
			}
		}
	}
	return false
}

// tickTimelineStickers collects pending sticker textures and advances visible
// timeline animated stickers (CPU-sliced strips & ANMF WebP/GIF), pausing offscreen players.
func tickTimelineStickers(now time.Time) bool {
	if stickerMedia == nil {
		return false
	}
	changed := stickerMedia.collect()
	for animKey, p := range stickerMedia.timelineAnim {
		if p == nil || p.IsStaticFallback() {
			continue
		}
		seen := stickerMedia.timelineSeen[animKey]
		if seen < frame-1 {
			if p.playing && !p.paused {
				p.Pause()
			}
			continue
		}
		if p.playing && !p.paused && !p.stopped {
			if p.Advance(now) {
				if p.hasStreamFrames() && p.webpURL != "" {
					if t := textures[stickerMedia.key(p.webpURL)]; t != nil {
						p.syncFrameTexture(t)
					}
				}
				changed = true
			}
		}
	}
	return changed
}

// hasActiveTimelineStickers reports whether any visible timeline animated sticker
// is actively playing and needs short animation ticks.
func hasActiveTimelineStickers() bool {
	if stickerMedia == nil {
		return false
	}
	for animKey, p := range stickerMedia.timelineAnim {
		if p == nil || p.IsStaticFallback() || !p.playing || p.paused || p.stopped {
			continue
		}
		if p.totalFrames < 2 || ((p.webpAnim || p.streamStrip) && len(p.webpFrames) < 2) {
			continue
		}
		if stickerMedia.timelineSeen[animKey] >= frame-1 {
			return true
		}
	}
	return false
}

func hydrateStickerMetaOnDemand(meta stickerMeta) stickerMeta {
	if meta.Item.ID <= 0 || meta.staticURL() != "" || meta.spriteURL() != "" {
		return meta
	}
	sc := &inbox.StickerCard{
		StickerID: model.ID(strconv.Itoa(meta.Item.ID)),
		CateID:    model.ID(strconv.Itoa(meta.cateID())),
		PackID:    model.ID(strconv.Itoa(meta.cateID())),
		Type:      meta.Item.Type,
	}
	if resolved, st := resolveStickerMeta(sc); st == stickerResolveReady {
		return mergeStickerMeta(resolved, meta)
	}
	return meta
}

// startStickerVisualPlayer shares the decoded media and texture with the
// timeline. Each visible tile owns its playback position and loop count.
// A pending load wakes the UI through the media cache, never a frame timer.
func startStickerVisualPlayer(meta stickerMeta, now time.Time, notify func()) *stickerSpritePlayer {
	url := meta.animURL()
	if url == "" || (!meta.isAnimated() && stickerMedia.getWebPAnim(url) == nil) {
		return nil
	}
	t := stickerMedia.textureSprite(url, meta, notify)
	if t == nil {
		return nil
	}
	p := newStickerSpritePlayer(meta, t.w, t.h, stickerDefaultIterations)
	if anim := stickerMedia.getWebPAnim(url); anim != nil && len(anim.frames) > 1 {
		p.setAnimFrames(url, anim, meta.Item.Fkey, meta.DurationMS)
	}
	if p.IsStaticFallback() || p.totalFrames < 2 {
		return nil
	}
	p.Start(now)
	p.syncFrameTexture(t)
	return p
}

func drawStickerVisual(meta stickerMeta, player *stickerSpritePlayer, x, y, size int, notify func()) {
	meta = hydrateStickerMetaOnDemand(meta)
	c := theme
	// 1. Animated sprite frame (CPU-sliced strip or animated WebP/GIF) if active.
	animURL := meta.animURL()
	// Auto-stopped strips rest at fkey. Animated WebP uses a separate
	// thumbnail when supplied, otherwise restore its first decoded frame.
	if player != nil && !player.IsStaticFallback() && animURL != "" &&
		(player.playing || player.autoPlay && player.stopped && (!player.webpAnim || meta.staticURL() == "" || meta.staticURL() == animURL)) {
		if spriteTex := stickerMedia.textureSprite(animURL, meta, notify); spriteTex != nil {
			if player.hasStreamFrames() {
				player.syncFrameTexture(spriteTex)
			}
			src := player.FrameRect()
			if src.W > 0 && src.H > 0 {
				dst := stickerContainRect(x, y, size, size, int(src.W), int(src.H))
				check(api.SetTextureColorMod(spriteTex.id, 255, 255, 255))
				check(api.RenderCopy(renderer, spriteTex.id, &src, &dst))
				return
			}
		}
	}
	// 2. Clean static transparent sticker / stopped WebP thumb fallback (F-039 / F-040 fallback).
	if staticURL := meta.staticURL(); staticURL != "" {
		if t := stickerMedia.texture(staticURL, notify); t != nil {
			dst := stickerContainRect(x, y, size, size, t.w, t.h)
			check(api.SetTextureColorMod(t.id, 255, 255, 255))
			check(api.RenderCopy(renderer, t.id, &t.src, &dst))
			return
		}
	} else if animURL != "" {
		// Stickers that carry only stickerSpriteUrl / stickerGifUrl (empty stickerUrl) still
		// render their resting frame cleanly instead of remaining a blank placeholder.
		if t := stickerMedia.textureSprite(animURL, meta, notify); t != nil {
			src := t.src
			if stickerMedia.getWebPAnim(animURL) == nil && isHorizontalSpriteStrip(t.w, t.h, meta.TotalFrames) {
				pl := newStickerSpritePlayer(meta, t.w, t.h, 1)
				if fr := pl.FrameRect(); fr.W > 0 && fr.H > 0 {
					src = fr
				}
			}
			dst := stickerContainRect(x, y, size, size, int(src.W), int(src.H))
			check(api.SetTextureColorMod(t.id, 255, 255, 255))
			check(api.RenderCopy(renderer, t.id, &src, &dst))
			return
		}
	}
	// 3. Visual sticker placeholder while loading or unavailable (never raw text "[Sticker]").
	box(x+6, y+6, size-12, size-12, 10, c.field)
	iconName := "Sticker_24_Line"
	if meta.EffectID > 0 {
		iconName = "AiSticker_24_Line"
	}
	ico(iconName, x+size/2, y+size/2, 24, c.sub)
}

// --- Search Cancellation & Stale-Response Protection ---

type stickerSearchState int

const (
	stickerSearchIdle stickerSearchState = iota
	stickerSearchLoading
	stickerSearchReady
	stickerSearchEmpty
	stickerSearchError
)

type stickerSearchResponse struct {
	gen   uint64
	query string
	items []stickerMeta
	err   error
}

type stickerSearchController struct {
	gen      uint64
	query    string
	state    stickerSearchState
	items    []stickerMeta
	errMsg   string
	cancel   context.CancelFunc
	results  chan stickerSearchResponse
	cache    map[string][]stickerMeta
	searchFn func(ctx context.Context, query string) ([]stickerMeta, error)
	notifyFn func()
}

func newStickerSearchController(searchFn func(context.Context, string) ([]stickerMeta, error), notifyFn func()) *stickerSearchController {
	return &stickerSearchController{
		results:  make(chan stickerSearchResponse, 8),
		cache:    map[string][]stickerMeta{},
		searchFn: searchFn,
		notifyFn: notifyFn,
	}
}

func (c *stickerSearchController) Cancel() {
	if c == nil {
		return
	}
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.gen++
	c.query = ""
	c.state = stickerSearchIdle
	c.items = nil
	c.errMsg = ""
}

func (c *stickerSearchController) Start(parent context.Context, rawQuery string) uint64 {
	if c == nil {
		return 0
	}
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.gen++
	gen := c.gen
	q := strings.TrimSpace(rawQuery)
	if q == "" {
		c.query = ""
		c.state = stickerSearchIdle
		c.items = nil
		c.errMsg = ""
		return gen
	}
	foldKey := searchFold(q)
	if cached, ok := c.cache[foldKey]; ok {
		c.query = q
		c.items = slices.Clone(cached)
		c.errMsg = ""
		if len(cached) == 0 {
			c.state = stickerSearchEmpty
		} else {
			c.state = stickerSearchReady
		}
		return gen
	}
	c.query = q
	c.items = nil
	c.errMsg = ""
	if c.searchFn == nil {
		c.state = stickerSearchEmpty
		return gen
	}
	c.state = stickerSearchLoading
	if parent == nil {
		parent = context.Background()
	}
	ctx, stop := context.WithCancel(parent)
	c.cancel = stop
	fn := c.searchFn
	notify := c.notifyFn
	results := c.results
	go func() {
		defer stop()
		items, err := fn(ctx, q)
		if ctx.Err() != nil {
			return
		}
		select {
		case results <- stickerSearchResponse{gen: gen, query: q, items: items, err: err}:
			if notify != nil {
				notify()
			}
		default:
			// Drop superseded unread response and insert latest.
			select {
			case <-results:
			default:
			}
			select {
			case results <- stickerSearchResponse{gen: gen, query: q, items: items, err: err}:
				if notify != nil {
					notify()
				}
			default:
			}
		}
	}()
	return gen
}

func (c *stickerSearchController) Apply(res stickerSearchResponse) bool {
	if c == nil || res.gen != c.gen || res.query != c.query {
		return false
	}
	if res.err != nil {
		if errors.Is(res.err, context.Canceled) {
			return false
		}
		c.state = stickerSearchError
		c.items = nil
		c.errMsg = "Không tải được nhãn dán"
		return true
	}
	if len(c.cache) >= stickerSearchCacheLimit {
		clear(c.cache)
	}
	c.cache[searchFold(res.query)] = slices.Clone(res.items)
	c.items = slices.Clone(res.items)
	c.errMsg = ""
	if len(res.items) == 0 {
		c.state = stickerSearchEmpty
	} else {
		c.state = stickerSearchReady
	}
	return true
}

func (c *stickerSearchController) Drain() bool {
	if c == nil {
		return false
	}
	applied := false
	for {
		select {
		case res := <-c.results:
			if c.Apply(res) {
				applied = true
			}
		default:
			return applied
		}
	}
}

// --- Core StickerService Adapters (CORE-0503..0507, 0516..0524, 0526) ---

// hydrateStickerMetaListCore hydrates URL-less {cate_id, sticker_id, type} rows
// returned by /api/message/sticker/search (cmd 11747) and suggest/recommended
// endpoints, matching Real Zalo PC searchSuggestSticker -> getStickerIfNotExist
// (compact-app-pc.pretty.js:796113-796149). Groups missing stickers by cateId
// for 1-RTT pack hydration before falling back to per-sticker GetDetail (11279).
func hydrateStickerMetaListCore(ctx context.Context, c *zalo.Client, items []stickerMeta) []stickerMeta {
	return hydrateStickerMeta(ctx, c, items, lookupStickerMetaInMemory)
}

// A pack sticker can arrive as a poster with no frame count. In particular,
// stickerWebpUrl is a thumbnail, even for ext=2. Resolve the missing sprite
// before deciding whether to play it. A known single-frame PNG needs no lookup.
func (m stickerMeta) needsStickerMediaDetail() bool {
	unknownFrames := m.TotalFrames == 0 && (m.Item.Type == 7 || m.Item.Type == 8)
	if m.spriteURL() != "" {
		// A PNG sprite URL can represent either a still sticker or a strip.
		// Only pack details can disambiguate it when the count is missing.
		return unknownFrames && !m.isWebPAnim()
	}
	thumb := m.staticURL()
	if thumb == "" {
		return true
	}
	return !isGIFURL(thumb) && (m.TotalFrames > 1 || m.Ext == stickerExtWebP || unknownFrames)
}

// A background suggestion lookup must not read the live SDL panel or another
// account's UI state. The shared detail cache is already synchronized.
func hydrateStickerMeta(ctx context.Context, c *zalo.Client, items []stickerMeta, lookup func(int) (stickerMeta, bool)) []stickerMeta {
	if len(items) == 0 {
		return items
	}
	out := slices.Clone(items)
	missingIdx := make([]int, 0, len(out))
	missingCates := make([]int, 0, 12)
	seenCate := make(map[int]bool, 12)
	for i := range out {
		if !out[i].needsStickerMediaDetail() {
			continue
		}
		sid := out[i].Item.ID
		if sid <= 0 {
			continue
		}
		if out[i].cateID() == 0 {
			if b, ok := builtInStickerMeta(sid); ok {
				out[i] = mergeStickerMeta(b, out[i])
				continue
			}
		}
		if cached, ok := stickerDetails.get(sid); ok {
			out[i] = mergeStickerMeta(cached, out[i])
			if !out[i].needsStickerMediaDetail() {
				continue
			}
		}
		if lookup != nil {
			if found, ok := lookup(sid); ok {
				stickerDetails.put(found)
				out[i] = mergeStickerMeta(found, out[i])
				if !out[i].needsStickerMediaDetail() {
					continue
				}
			}
		}
		missingIdx = append(missingIdx, i)
		cid := out[i].cateID()
		if cid > 0 && !seenCate[cid] && len(missingCates) < 16 {
			seenCate[cid] = true
			missingCates = append(missingCates, cid)
		}
	}
	if len(missingIdx) == 0 || c == nil || c.Sticker == nil || ctx.Err() != nil {
		return out
	}

	// 1. Hydrate unique categories in parallel (1 RTT per category caches all stickers in that pack).
	if len(missingCates) > 0 {
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for _, cid := range missingCates {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				_, _ = fetchStickerPackItemsCore(reqCtx, c, id)
			}(cid)
		}
		wg.Wait()
	}

	// Apply newly cached category details and collect any still-unresolved stickers.
	stillMissing := make([]int, 0, len(missingIdx))
	for _, idx := range missingIdx {
		sid := out[idx].Item.ID
		if cached, ok := stickerDetails.get(sid); ok {
			out[idx] = mergeStickerMeta(cached, out[idx])
			if !out[idx].needsStickerMediaDetail() {
				continue
			}
		}
		if len(stillMissing) < 16 {
			stillMissing = append(stillMissing, idx)
		}
	}

	// 2. Fallback to GetDetail (cmd 11279) for stickers not covered by category hydration.
	if len(stillMissing) > 0 && ctx.Err() == nil {
		sem := make(chan struct{}, 6)
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, idx := range stillMissing {
			sid := out[idx].Item.ID
			wg.Add(1)
			go func(slot, id int) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				raw, err := c.Sticker.GetDetail(reqCtx, id)
				if err != nil || len(raw) == 0 {
					return
				}
				resolved, ok := parseStickerDetailMeta(raw)
				if !ok || (resolved.Item.ID != 0 && resolved.Item.ID != id) {
					return
				}
				if resolved.Item.ID == 0 {
					resolved.Item.ID = id
				}
				if resolved.staticURL() == "" && resolved.spriteURL() == "" {
					return
				}
				stickerDetails.put(resolved)
				mu.Lock()
				out[slot] = mergeStickerMeta(resolved, out[slot])
				mu.Unlock()
			}(idx, sid)
		}
		wg.Wait()
	}
	return out
}

func searchStickersCore(ctx context.Context, c *zalo.Client, query string) ([]stickerMeta, error) {
	if c == nil || c.Sticker == nil {
		return nil, errors.New("sticker service unavailable")
	}
	raw, err := c.Sticker.Search(ctx, query, 1, 50)
	if err == nil {
		items := parseStickerMetaList(raw)
		if len(items) > 0 {
			return hydrateStickerMetaListCore(ctx, c, items), nil
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	suggRaw, suggErr := c.Sticker.SuggestStickers(ctx, query)
	if suggErr == nil {
		items := parseStickerMetaList(suggRaw)
		if len(items) > 0 {
			return hydrateStickerMetaListCore(ctx, c, items), nil
		}
	}
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func fetchStickerSuggestionCore(ctx context.Context, c *zalo.Client, keyword string) ([]stickerMeta, []string, error) {
	if c == nil || c.Sticker == nil {
		return nil, nil, errors.New("sticker service unavailable")
	}
	var keywords []string
	if kwRaw, err := c.Sticker.SuggestKeywords(ctx); err == nil {
		keywords = parseSuggestKeywords(kwRaw)
	}
	raw, err := c.Sticker.GetSuggestion(ctx, keyword)
	if err != nil {
		return nil, keywords, err
	}
	return hydrateStickerMetaListCore(ctx, c, parseStickerMetaList(raw)), keywords, nil
}

const stickerCatalogMaxBytes = 4 << 20

var stickerCatalogHTTPClient = &http.Client{
	Timeout:       12 * time.Second,
	CheckRedirect: stickerRedirectPolicy(),
}

type stickerCategoriesV2Envelope struct {
	DataURL   string
	ExCateIDs map[int]bool
	Inline    []stickerPackInfo
}

func unwrapJSONQuoted(raw json.RawMessage) json.RawMessage {
	data := bytes.TrimSpace(raw)
	for range 2 {
		if len(data) == 0 || data[0] != '"' {
			break
		}
		var str string
		if json.Unmarshal(data, &str) != nil {
			return nil
		}
		data = bytes.TrimSpace(json.RawMessage(str))
	}
	return data
}

func parseStickerCategoriesV2Envelope(raw json.RawMessage) stickerCategoriesV2Envelope {
	data := unwrapJSONQuoted(raw)
	if len(data) == 0 {
		return stickerCategoriesV2Envelope{}
	}
	var env struct {
		DataURL   string          `json:"dataUrl"`
		ExCateIDs []int           `json:"exCateIds"`
		Data      json.RawMessage `json:"data"`
	}
	var out stickerCategoriesV2Envelope
	if json.Unmarshal(data, &env) == nil {
		out.DataURL = sanitizeRemoteStickerURL(env.DataURL)
		if len(env.ExCateIDs) > 0 {
			out.ExCateIDs = make(map[int]bool, len(env.ExCateIDs))
			for _, id := range env.ExCateIDs {
				if id > 0 {
					out.ExCateIDs[id] = true
				}
			}
		}
	}
	out.Inline = filterExcludedStickerPacks(parseStickerCategories(data), out.ExCateIDs)
	return out
}

func filterExcludedStickerPacks(packs []stickerPackInfo, excluded map[int]bool) []stickerPackInfo {
	if len(excluded) == 0 || len(packs) == 0 {
		return packs
	}
	out := make([]stickerPackInfo, 0, len(packs))
	for _, p := range packs {
		if excluded[p.ID] {
			continue
		}
		out = append(out, p)
	}
	return out
}

type personalizedStickerState struct {
	OrderedIDs []int
	Version    int
	Removed    []int
}

const builtInStickerPackIconURL = "https://res-zalo.zadn.vn/upload/media/2017/1/9/o_a62421af372795dd-0_1483937772450.jpg"

func builtInStickerPack() stickerPackInfo {
	items := make([]stickerMeta, 0, 16)
	for id := 1; id <= 16; id++ {
		if m, ok := builtInStickerMeta(id); ok {
			items = append(items, m)
		}
	}
	return stickerPackInfo{
		ID:         0,
		Name:       "Củ hành",
		Desc:       "Bộ nhãn dán mặc định",
		TotalImage: len(items),
		ThumbURL:   builtInStickerPackIconURL,
		IconURL:    builtInStickerPackIconURL,
		Added:      true,
		BuiltIn:    true,
		Stickers:   items,
	}
}

func parseFlexibleInt(raw json.RawMessage) (int, bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return 0, false
	}
	var n int
	if json.Unmarshal(b, &n) == nil {
		return n, true
	}
	var f float64
	if json.Unmarshal(b, &f) == nil {
		return int(f), true
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			return v, true
		}
	}
	return 0, false
}

func parseFlexibleIntSlice(raw json.RawMessage) []int {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil
	}
	var arr []json.RawMessage
	if json.Unmarshal(b, &arr) != nil {
		return nil
	}
	out := make([]int, 0, len(arr))
	for _, elem := range arr {
		if v, ok := parseFlexibleInt(elem); ok {
			out = append(out, v)
		}
	}
	return out
}

func parseRemovedStickers(raw json.RawMessage) []int {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return nil
	}
	var arr []json.RawMessage
	if json.Unmarshal(b, &arr) != nil {
		return nil
	}
	out := make([]int, 0, len(arr))
	for _, elem := range arr {
		if v, ok := parseFlexibleInt(elem); ok {
			if v > 0 {
				out = append(out, v)
			}
			continue
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(elem, &obj) == nil {
			for _, k := range []string{"sticker_id", "stickerId", "id", "sid"} {
				if v, ok := parseFlexibleInt(obj[k]); ok && v > 0 {
					out = append(out, v)
					break
				}
			}
		}
	}
	return out
}

// parsePersonalizedStickerState parses /api/message/sticker/personalized/list
// preserving the exact ordered sticker_cates slice, version number, and built-in
// category 0 (compact-app-pc.pretty.js:795426-795428, 795573-795575, 796279-796298).
// Each top-level field is decoded independently so schema variations (such as
// object-array removeSticker [{"sticker_id": ...}]) never discard sticker_cates.
func parsePersonalizedStickerState(raw json.RawMessage) personalizedStickerState {
	var st personalizedStickerState
	seen := map[int]bool{}
	appendID := func(id int) {
		if id < 0 || seen[id] {
			return
		}
		seen[id] = true
		st.OrderedIDs = append(st.OrderedIDs, id)
	}
	data := decodeObject(unwrapJSONQuoted(raw))
	if len(data) > 0 {
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) == nil {
			if v, ok := parseFlexibleInt(fields["version"]); ok {
				st.Version = v
			}
			st.Removed = parseRemovedStickers(fields["removeSticker"])
			for _, key := range []string{"sticker_cates", "cateIds", "cates"} {
				for _, id := range parseFlexibleIntSlice(fields[key]) {
					appendID(id)
				}
			}
		}
	}
	for _, p := range parseStickerCategories(raw) {
		appendID(p.ID)
	}
	return st
}

func parsePersonalizedStickerCateIDs(raw json.RawMessage) map[int]bool {
	st := parsePersonalizedStickerState(raw)
	out := make(map[int]bool, len(st.OrderedIDs))
	for _, id := range st.OrderedIDs {
		out[id] = true
	}
	return out
}

func fetchStickerCategoriesFromDataURL(ctx context.Context, httpClient *http.Client, dataURL string) ([]stickerPackInfo, error) {
	cleanURL := sanitizeRemoteStickerURL(dataURL)
	if cleanURL == "" {
		return nil, errors.New("invalid sticker catalog url")
	}
	if httpClient == nil {
		httpClient = stickerCatalogHTTPClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cleanURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sticker catalog http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, stickerCatalogMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > stickerCatalogMaxBytes {
		return nil, errors.New("sticker catalog response too large")
	}
	return parseStickerCategories(body), nil
}

func fetchStickerCategoriesV2(ctx context.Context, c *zalo.Client) ([]stickerPackInfo, error) {
	return fetchStickerCategoriesV2WithClient(ctx, c, stickerCatalogHTTPClient)
}

func fetchStickerCategoriesV2WithClient(ctx context.Context, c *zalo.Client, httpClient *http.Client) ([]stickerPackInfo, error) {
	if c == nil || c.Sticker == nil {
		return nil, errors.New("sticker service unavailable")
	}
	raw, err := c.Sticker.ListCategoriesV2(ctx, 0)
	if err == nil {
		env := parseStickerCategoriesV2Envelope(raw)
		if len(env.Inline) > 0 {
			return env.Inline, nil
		}
		if env.DataURL != "" {
			if fetched, ferr := fetchStickerCategoriesFromDataURL(ctx, httpClient, env.DataURL); ferr == nil {
				filtered := filterExcludedStickerPacks(fetched, env.ExCateIDs)
				if len(filtered) > 0 {
					return filtered, nil
				}
			}
		}
	}
	raw1, err1 := c.Sticker.ListCategories(ctx, 0)
	packs := parseStickerCategories(raw1)
	if len(packs) > 0 {
		return packs, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, err1
}

func fetchStickerCatalogStateCore(ctx context.Context, c *zalo.Client) (packs []stickerPackInfo, recommended []stickerMeta, effects []stickerEffectInfo, ownedOrder []int, personalizedVersion int, err error) {
	packs, recommended, effects, ownedOrder, personalizedVersion, _, err = fetchStickerCatalogStateFullCore(ctx, c)
	return packs, recommended, effects, ownedOrder, personalizedVersion, err
}

func fetchStickerCatalogStateFullCore(ctx context.Context, c *zalo.Client) (packs []stickerPackInfo, recommended []stickerMeta, effects []stickerEffectInfo, ownedOrder []int, personalizedVersion int, removedStickers []int, err error) {
	if c == nil || c.Sticker == nil {
		return nil, nil, nil, nil, 0, nil, errors.New("sticker service unavailable")
	}
	var (
		catErr  error
		persRaw json.RawMessage
		persErr error
		aiRaw   json.RawMessage
		aiErr   error
		recRaw  json.RawMessage
		recErr  error
		effRaw  json.RawMessage
		effErr  error
		wg      sync.WaitGroup
	)
	wg.Add(5)
	go func() {
		defer wg.Done()
		packs, catErr = fetchStickerCategoriesV2(ctx, c)
	}()
	go func() {
		defer wg.Done()
		persRaw, persErr = c.Sticker.ListPersonalized(ctx)
	}()
	go func() {
		defer wg.Done()
		aiRaw, aiErr = c.Sticker.ListAIStickers(ctx)
	}()
	go func() {
		defer wg.Done()
		recRaw, recErr = c.Sticker.ListRecommended(ctx)
	}()
	go func() {
		defer wg.Done()
		effRaw, effErr = c.Sticker.ListEffects(ctx)
	}()
	wg.Wait()

	if persErr == nil {
		pst := parsePersonalizedStickerState(persRaw)
		ownedOrder = pst.OrderedIDs
		personalizedVersion = pst.Version
		removedStickers = pst.Removed
		addedSet := make(map[int]bool, len(ownedOrder))
		hasPack0 := false
		for _, id := range ownedOrder {
			addedSet[id] = true
			if id == 0 {
				hasPack0 = true
			}
		}
		foundPack0 := false
		present := make(map[int]bool, len(packs))
		for i := range packs {
			present[packs[i].ID] = true
			if packs[i].ID == 0 {
				foundPack0 = true
				packs[i].BuiltIn = true
			}
			if addedSet[packs[i].ID] {
				packs[i].Added = true
			}
		}
		if hasPack0 && !foundPack0 {
			packs = append([]stickerPackInfo{builtInStickerPack()}, packs...)
			present[0] = true
		}
		// Hydrate any owned packs missing from getAllCate (e.g. delisted/legacy/promo packs)
		// via GetCategoryDetail so all 21+ owned packs appear in the bottom bar.
		var missing []int
		for _, cid := range ownedOrder {
			if cid > 0 && !present[cid] {
				present[cid] = true
				missing = append(missing, cid)
				if len(missing) >= 40 {
					break
				}
			}
		}
		if len(missing) > 0 && ctx.Err() == nil {
			hydrated := make([]stickerPackInfo, len(missing))
			hydratedOK := make([]bool, len(missing))
			sem := make(chan struct{}, 4)
			var hwg sync.WaitGroup
			for i, cid := range missing {
				hwg.Add(1)
				go func(idx, id int) {
					defer hwg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						return
					}
					reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					pk, derr := fetchStickerPackDetailCore(reqCtx, c, id)
					if derr == nil || len(pk.Stickers) > 0 || pk.IconURL != "" || pk.ThumbURL != "" {
						pk.ID = id
						pk.Added = true
						hydrated[idx] = pk
						hydratedOK[idx] = true
					}
				}(i, cid)
			}
			hwg.Wait()
			for i, ok := range hydratedOK {
				if ok {
					packs = append(packs, hydrated[i])
				}
			}
		}
	}
	if aiErr == nil {
		if aiItems := parseStickerMetaList(aiRaw); len(aiItems) > 0 {
			packs = append(packs, stickerPackInfo{
				ID:         990001,
				Name:       "AI Sticker",
				TotalImage: len(aiItems),
				Added:      true,
				Stickers:   aiItems,
			})
			if !slices.Contains(ownedOrder, 990001) {
				ownedOrder = append(ownedOrder, 990001)
			}
		}
	}
	// Mark first few packs added when server doesn't report personalized ownership.
	hasAdded := false
	for _, p := range packs {
		if p.Added {
			hasAdded = true
			break
		}
	}
	if !hasAdded {
		for i := 0; i < min(4, len(packs)); i++ {
			packs[i].Added = true
			ownedOrder = append(ownedOrder, packs[i].ID)
		}
	}
	if recErr == nil {
		recommended = hydrateStickerMetaListCore(ctx, c, parseStickerMetaList(recRaw))
	}
	if len(recommended) == 0 && ctx.Err() == nil {
		if suggItems, _, se := fetchStickerSuggestionCore(ctx, c, ""); se == nil && len(suggItems) > 0 {
			recommended = suggItems
		}
	}
	if effErr == nil {
		effects = parseStickerEffects(effRaw)
	}
	if len(packs) == 0 && len(recommended) == 0 && catErr != nil {
		return nil, nil, effects, nil, personalizedVersion, removedStickers, catErr
	}
	for _, pk := range packs {
		cacheStickerDetailList(pk.Stickers)
	}
	cacheStickerDetailList(recommended)
	return packs, recommended, effects, ownedOrder, personalizedVersion, removedStickers, nil
}

func fetchStickerCatalogCore(ctx context.Context, c *zalo.Client) (packs []stickerPackInfo, recommended []stickerMeta, effects []stickerEffectInfo, err error) {
	packs, recommended, effects, _, _, err = fetchStickerCatalogStateCore(ctx, c)
	return packs, recommended, effects, err
}

// fetchStickerPackItemsCore fetches a pack's full sticker item array directly
// via GetCategoryStickerDetail (cmd 11284) in 1 RTT, falling back to
// GetCategoryDetail (cmd 11156) only if 11284 fails or returns empty.
func fetchStickerPackItemsCore(ctx context.Context, c *zalo.Client, cateID int) ([]stickerMeta, error) {
	if c == nil || c.Sticker == nil {
		return nil, errors.New("sticker service unavailable")
	}
	raw, err := c.Sticker.GetCategoryStickerDetail(ctx, cateID, 0)
	var items []stickerMeta
	if err == nil && len(raw) > 0 {
		items = parseStickerMetaList(raw)
	}
	if len(items) == 0 {
		if raw2, err2 := c.Sticker.GetCategoryDetail(ctx, cateID); err2 == nil && len(raw2) > 0 {
			if cats := parseStickerCategories(raw2); len(cats) > 0 {
				for _, cat := range cats {
					if (cat.ID == cateID || len(cats) == 1) && len(cat.Stickers) > 0 {
						items = cat.Stickers
						break
					}
				}
			}
			if len(items) == 0 {
				items = parseStickerMetaList(raw2)
			}
			if len(items) > 0 {
				err = nil
			}
		} else if err == nil {
			err = err2
		}
	}
	for i := range items {
		if items[i].Item.CateID == 0 {
			items[i].Item.CateID = cateID
		}
		if items[i].PackID == 0 {
			items[i].PackID = cateID
		}
	}
	cacheStickerDetailList(items)
	return items, err
}

// fetchStickerPackDetailCore fetches a sticker pack's full sticker list FIRST
// via GetCategoryStickerDetail (cmd 11284), calling GetCategoryDetail (cmd 11156)
// only when category metadata (Name/IconURL) is missing or 11284 returned empty.
func fetchStickerPackDetailCore(ctx context.Context, c *zalo.Client, cateID int) (stickerPackInfo, error) {
	if c == nil || c.Sticker == nil {
		return stickerPackInfo{}, errors.New("sticker service unavailable")
	}
	defaultName := fmt.Sprintf("Bộ nhãn dán #%d", cateID)
	pack := stickerPackInfo{
		ID:   cateID,
		Name: defaultName,
	}
	raw, err := c.Sticker.GetCategoryStickerDetail(ctx, cateID, 0)
	if len(raw) > 0 {
		if cats := parseStickerCategories(raw); len(cats) > 0 {
			for _, cat := range cats {
				if cat.ID == cateID || len(cats) == 1 {
					pack = cat
					break
				}
			}
		}
		if items := parseStickerMetaList(raw); len(items) > 0 {
			pack.Stickers = items
			err = nil
		}
	}
	needMeta := pack.Name == "" || pack.Name == defaultName || (pack.IconURL == "" && pack.ThumbURL == "")
	if err != nil || len(pack.Stickers) == 0 || needMeta {
		if raw2, err2 := c.Sticker.GetCategoryDetail(ctx, cateID); err2 == nil && len(raw2) > 0 {
			if cats2 := parseStickerCategories(raw2); len(cats2) > 0 {
				for _, cat := range cats2 {
					if cat.ID == cateID || len(cats2) == 1 {
						if cat.Name != "" && (pack.Name == "" || pack.Name == defaultName) {
							pack.Name = cat.Name
						}
						if pack.Desc == "" {
							pack.Desc = cat.Desc
						}
						if pack.ThumbURL == "" {
							pack.ThumbURL = cat.ThumbURL
						}
						if pack.IconURL == "" {
							pack.IconURL = cat.IconURL
						}
						if pack.TotalImage == 0 && cat.TotalImage > 0 {
							pack.TotalImage = cat.TotalImage
						}
						if len(pack.Stickers) == 0 && len(cat.Stickers) > 0 {
							pack.Stickers = cat.Stickers
						}
						break
					}
				}
			}
			if len(pack.Stickers) == 0 {
				if items2 := parseStickerMetaList(raw2); len(items2) > 0 {
					pack.Stickers = items2
					err = nil
				}
			}
		}
	}
	for i := range pack.Stickers {
		if pack.Stickers[i].Item.CateID == 0 {
			pack.Stickers[i].Item.CateID = cateID
		}
		if pack.Stickers[i].PackID == 0 {
			pack.Stickers[i].PackID = cateID
		}
	}
	if pack.TotalImage == 0 {
		pack.TotalImage = len(pack.Stickers)
	}
	if pack.Name == "" {
		pack.Name = defaultName
	}
	cacheStickerDetailList(pack.Stickers)
	return pack, err
}

func fetchStickerEffectCore(ctx context.Context, c *zalo.Client, effectID int) (stickerEffectInfo, error) {
	if c == nil || c.Sticker == nil {
		return stickerEffectInfo{}, errors.New("sticker service unavailable")
	}
	raw, err := c.Sticker.GetEffect(ctx, effectID)
	if err != nil {
		return stickerEffectInfo{}, err
	}
	effects := parseStickerEffects(raw)
	if len(effects) == 0 {
		return stickerEffectInfo{}, errors.New("empty effect detail")
	}
	return effects[0], nil
}

// updatePersonalizedStickersVersionedCore sends the exact upstream wire payload
// {"version": version, "sticker_cates": cateIDs} (plus imei from StickerService)
// to /api/message/sticker/personalized/update (cmd 11746, pretty.js:601012).
func updatePersonalizedStickersVersionedCore(ctx context.Context, c *zalo.Client, version int, cateIDs []int) (int, error) {
	if c == nil || c.Sticker == nil {
		return version, errors.New("sticker service unavailable")
	}
	if cateIDs == nil {
		cateIDs = []int{}
	}
	raw, err := c.Sticker.UpdatePersonalized(ctx, map[string]any{
		"version":       version,
		"sticker_cates": cateIDs,
	})
	if err != nil {
		return version, err
	}
	nextVer := version + 1
	if data := decodeObject(unwrapJSONQuoted(raw)); len(data) > 0 {
		var resp struct {
			Version int `json:"version"`
		}
		if json.Unmarshal(data, &resp) == nil && resp.Version > 0 {
			nextVer = resp.Version
		}
	}
	return nextVer, nil
}

func updatePersonalizedStickersCore(ctx context.Context, c *zalo.Client, cateIDs []int) error {
	_, err := updatePersonalizedStickersVersionedCore(ctx, c, 0, cateIDs)
	return err
}

// --- Built-in Sample Transparent Static & Animated Sprite Stickers (Offline/Sample Mode) ---

var sampleStickersOnce sync.Once
var sampleBuiltInPacks []stickerPackInfo

func makeSampleStickerDisc(size int, fillCol, accentCol color.NRGBA, mood int, phase float64) *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy := float64(size)/2, float64(size)/2
	r := float64(size)*0.41 + math.Sin(phase)*2.5
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			dist := math.Hypot(dx, dy)
			if dist <= r {
				a := uint8(255)
				if dist > r-1.2 {
					a = uint8(max(0, min(255, int((r-dist)/1.2*255))))
				}
				c := fillCol
				c.A = a
				// Soft highlight at top-left
				if dx < 0 && dy < 0 && dist < r*0.72 && dist > r*0.38 {
					c.R = uint8(min(255, int(c.R)+22))
					c.G = uint8(min(255, int(c.G)+22))
					c.B = uint8(min(255, int(c.B)+22))
				}
				im.SetNRGBA(x, y, c)
			}
		}
	}
	dot := func(px, py, rad float64, col color.NRGBA) {
		for y := int(py - rad - 1); y <= int(py+rad+1); y++ {
			if y < 0 || y >= size {
				continue
			}
			for x := int(px - rad - 1); x <= int(px+rad+1); x++ {
				if x < 0 || x >= size {
					continue
				}
				if math.Hypot(float64(x)-px, float64(y)-py) <= rad {
					im.SetNRGBA(x, y, col)
				}
			}
		}
	}
	// Eyes
	eyeY := cy - float64(size)*0.09 + math.Cos(phase)*1.5
	dot(cx-float64(size)*0.14, eyeY, float64(size)*0.055, accentCol)
	dot(cx+float64(size)*0.14, eyeY, float64(size)*0.055, accentCol)
	// Smile / expression arc
	mouthY := cy + float64(size)*0.10
	for x := int(cx - float64(size)*0.16); x <= int(cx+float64(size)*0.16); x++ {
		t := (float64(x) - cx) / (float64(size) * 0.16)
		offset := (1 - t*t) * float64(size) * 0.08
		if mood%2 == 1 {
			offset = -offset * 0.4
		}
		py := mouthY + offset
		dot(float64(x), py, 1.8, accentCol)
	}
	return im
}

func makeSampleSpriteSheet(frameSize, frames int, fillCol, accentCol color.NRGBA, mood int) *image.NRGBA {
	sheet := image.NewNRGBA(image.Rect(0, 0, frameSize*frames, frameSize))
	for f := 0; f < frames; f++ {
		phase := float64(f) * (2 * math.Pi / float64(frames))
		tile := makeSampleStickerDisc(frameSize, fillCol, accentCol, mood+f%2, phase)
		draw.Draw(sheet, image.Rect(f*frameSize, 0, (f+1)*frameSize, frameSize), tile, image.Point{}, draw.Src)
	}
	return sheet
}

func ensureSampleStickerPacks() []stickerPackInfo {
	sampleStickersOnce.Do(func() {
		darkInk := color.NRGBA{30, 41, 59, 255}
		specs := []struct {
			packID   int
			packName string
			packDesc string
			added    bool
			items    []struct {
				id       int
				text     string
				col      color.NRGBA
				animated bool
				effectID int
			}
		}{
			{
				packID:   101,
				packName: "Mèo Zalo",
				packDesc: "Bộ nhãn dán tĩnh trong suốt",
				added:    true,
				items: []struct {
					id       int
					text     string
					col      color.NRGBA
					animated bool
					effectID int
				}{
					{1001, "Chào buổi sáng vui vẻ", color.NRGBA{255, 209, 102, 255}, false, 0},
					{1002, "Yêu thích thả tim", color.NRGBA{255, 117, 143, 255}, false, 0},
					{1003, "Đồng ý ok luôn", color.NRGBA{6, 214, 160, 255}, false, 0},
					{1004, "Cười haha vui quá", color.NRGBA{255, 183, 3, 255}, false, 0},
					{1005, "Cảm ơn nhiều nha", color.NRGBA{72, 202, 228, 255}, false, 0},
					{1006, "Buồn khóc nhẹ", color.NRGBA{144, 224, 239, 255}, false, 0},
					{1007, "Giận dỗi tức quá", color.NRGBA{239, 71, 111, 255}, false, 0},
					{1008, "Chúc ngủ ngon", color.NRGBA{160, 140, 240, 255}, false, 0},
				},
			},
			{
				packID:   102,
				packName: "Hiệu ứng động",
				packDesc: "Sticker sprite-sheet và hiệu ứng",
				added:    true,
				items: []struct {
					id       int
					text     string
					col      color.NRGBA
					animated bool
					effectID int
				}{
					{2001, "Chúc mừng sinh nhật", color.NRGBA{255, 159, 28, 255}, true, 501},
					{2002, "Pháo hoa bùng nổ", color.NRGBA{231, 29, 54, 255}, true, 502},
					{2003, "Vỗ tay tán thưởng", color.NRGBA{46, 196, 182, 255}, true, 0},
					{2004, "Cà phê tỉnh táo", color.NRGBA{188, 108, 37, 255}, true, 0},
				},
			},
			{
				packID:   103,
				packName: "Cún năng động",
				packDesc: "Bộ nhãn dán từ kho sticker",
				added:    false,
				items: []struct {
					id       int
					text     string
					col      color.NRGBA
					animated bool
					effectID int
				}{
					{3001, "Xin chào bạn mới", color.NRGBA{244, 162, 97, 255}, false, 0},
					{3002, "Tuyệt vời 10 điểm", color.NRGBA{42, 157, 143, 255}, true, 0},
					{3003, "Đi ăn cơm thôi", color.NRGBA{233, 196, 106, 255}, false, 0},
					{3004, "Hẹn gặp cuối tuần", color.NRGBA{109, 89, 122, 255}, false, 0},
				},
			},
		}
		for _, sp := range specs {
			pack := stickerPackInfo{
				ID:         sp.packID,
				Name:       sp.packName,
				Desc:       sp.packDesc,
				TotalImage: len(sp.items),
				Added:      sp.added,
				BuiltIn:    true,
			}
			for idx, it := range sp.items {
				staticURL := fmt.Sprintf("sample://sticker/%d/%d.png", sp.packID, it.id)
				stickerMedia.registerMemoryImage(staticURL, makeSampleStickerDisc(64, it.col, darkInk, idx, 0))
				spriteURL := ""
				totalFrames := 1
				durationMS := 0
				typ := 1
				if it.animated {
					spriteURL = fmt.Sprintf("sample://sticker/%d/%d-sprite.png", sp.packID, it.id)
					stickerMedia.registerMemoryImage(spriteURL, makeSampleSpriteSheet(64, 4, it.col, darkInk, idx))
					totalFrames = 4
					durationMS = 160
					typ = 2
				}
				if idx == 0 {
					pack.IconURL = staticURL
					pack.ThumbURL = staticURL
				}
				pack.Stickers = append(pack.Stickers, stickerMeta{
					Item: model.StickerItem{
						ID:            it.id,
						CateID:        sp.packID,
						Type:          typ,
						Text:          it.text,
						StickerURL:    staticURL,
						StickerSprite: spriteURL,
					},
					PackID:      sp.packID,
					TotalFrames: totalFrames,
					DurationMS:  durationMS,
					EffectID:    it.effectID,
				})
			}
			sampleBuiltInPacks = append(sampleBuiltInPacks, pack)
		}
	})
	out := make([]stickerPackInfo, len(sampleBuiltInPacks))
	for i, p := range sampleBuiltInPacks {
		cp := p
		cp.Stickers = slices.Clone(p.Stickers)
		out[i] = cp
	}
	return out
}

// --- Per-Account Recent Stickers & Persistent Session/SQLite Catalog Cache ---

type stickerRecentStore struct {
	account string
	items   []stickerMeta
	loaded  bool
}

type stickerCatalogCacheEntry struct {
	Packs               []stickerPackInfo     `json:"packs"`
	Recommended         []stickerMeta         `json:"recommended"`
	Effects             []stickerEffectInfo   `json:"effects"`
	OwnedOrder          []int                 `json:"ownedOrder"`
	PersonalizedVersion int                   `json:"personalizedVersion"`
	RemovedStickers     []int                 `json:"removedStickers,omitempty"`
	PackStickers        map[int][]stickerMeta `json:"packStickers,omitempty"`
	UpdatedAt           time.Time             `json:"updatedAt"`
}

var (
	recentStickerState  stickerRecentStore
	stickerSessionMu    sync.Mutex
	stickerSessionCache = map[string]*stickerCatalogCacheEntry{}
)

func stickerCanPersistAccount() bool {
	return !emojiPrivateMode() && online != nil && online.archive != nil && online.c != nil && local == nil
}

func recentStickersForAccount() []stickerMeta {
	key := emojiAccountKey()
	if recentStickerState.account != key {
		recentStickerState = stickerRecentStore{account: key}
	}
	if !recentStickerState.loaded && stickerCanPersistAccount() {
		recentStickerState.loaded = true
		var saved []stickerMeta
		if err := online.archive.readSettingQueued(recentStickersPrefKey, &saved); err == nil && len(saved) > 0 {
			if len(saved) > stickerRecentLimit {
				saved = saved[:stickerRecentLimit]
			}
			recentStickerState.items = saved
		}
	}
	return slices.Clone(recentStickerState.items)
}

func recordRecentSticker(meta stickerMeta) {
	if meta.Item.ID <= 0 {
		return
	}
	key := emojiAccountKey()
	if recentStickerState.account != key {
		recentStickerState = stickerRecentStore{account: key}
	}
	if !recentStickerState.loaded && stickerCanPersistAccount() {
		recentStickerState.loaded = true
		var saved []stickerMeta
		if err := online.archive.readSettingQueued(recentStickersPrefKey, &saved); err == nil && len(saved) > 0 {
			recentStickerState.items = saved
		}
	}
	list := slices.DeleteFunc(recentStickerState.items, func(v stickerMeta) bool {
		return v.Item.ID == meta.Item.ID && v.cateID() == meta.cateID()
	})
	recentStickerState.items = append([]stickerMeta{meta}, list[:min(len(list), stickerRecentLimit-1)]...)
	if stickerCanPersistAccount() {
		_ = online.archive.QueueSetting(recentStickersPrefKey, slices.Clone(recentStickerState.items))
	}
}

func resetRecentStickers() {
	recentStickerState = stickerRecentStore{}
	resetStickerSessionCache()
	addedStickerPacksMu.Lock()
	clear(addedStickerPacks)
	addedStickerPacksMu.Unlock()
}

func resetStickerSessionCache() {
	stickerSessionMu.Lock()
	clear(stickerSessionCache)
	stickerSessionMu.Unlock()
	stickerDetails.clear()
}

func cloneStickerPackSlice(src []stickerPackInfo) []stickerPackInfo {
	if len(src) == 0 {
		return nil
	}
	out := make([]stickerPackInfo, len(src))
	for i, p := range src {
		cp := p
		cp.Stickers = slices.Clone(p.Stickers)
		out[i] = cp
	}
	return out
}

func loadStickerSessionCache(accountKey string, now time.Time) (*stickerCatalogCacheEntry, bool) {
	entry, _, ok := loadStickerSessionCacheWithSource(accountKey, now)
	return entry, ok
}

func loadStickerSessionCacheWithSource(accountKey string, now time.Time) (*stickerCatalogCacheEntry, bool, bool) {
	if accountKey == "" || strings.HasPrefix(accountKey, "private:") {
		return nil, false, false
	}
	stickerSessionMu.Lock()
	entry := stickerSessionCache[accountKey]
	if entry != nil && now.Sub(entry.UpdatedAt) < stickerCatalogCacheTTL && len(entry.Packs) > 0 {
		cp := &stickerCatalogCacheEntry{
			Packs:               cloneStickerPackSlice(entry.Packs),
			Recommended:         slices.Clone(entry.Recommended),
			Effects:             slices.Clone(entry.Effects),
			OwnedOrder:          slices.Clone(entry.OwnedOrder),
			PersonalizedVersion: entry.PersonalizedVersion,
			RemovedStickers:     slices.Clone(entry.RemovedStickers),
			UpdatedAt:           entry.UpdatedAt,
		}
		if len(entry.PackStickers) > 0 {
			for i := range cp.Packs {
				if len(cp.Packs[i].Stickers) == 0 || cp.Packs[i].PreviewOnly {
					if items, ok := entry.PackStickers[cp.Packs[i].ID]; ok && len(items) > len(cp.Packs[i].Stickers) {
						cp.Packs[i].Stickers = slices.Clone(items)
						cp.Packs[i].PreviewOnly = false
					}
				}
			}
		}
		stickerSessionMu.Unlock()
		return cp, false, true
	}
	stickerSessionMu.Unlock()

	if stickerCanPersistAccount() {
		var disk stickerCatalogCacheEntry
		if err := online.archive.readSettingQueued(stickerCatalogPrefKey, &disk); err == nil && len(disk.Packs) > 0 && now.Sub(disk.UpdatedAt) < 24*time.Hour {
			if disk.PackStickers == nil {
				disk.PackStickers = map[int][]stickerMeta{}
			}
			for i := range disk.Packs {
				if len(disk.Packs[i].Stickers) == 0 || disk.Packs[i].PreviewOnly {
					if items, ok := disk.PackStickers[disk.Packs[i].ID]; ok && len(items) > len(disk.Packs[i].Stickers) {
						disk.Packs[i].Stickers = slices.Clone(items)
						disk.Packs[i].PreviewOnly = false
					}
				}
				// Self-heal legacy SQLite caches that truncated owned packs to 4 stickers.
				if disk.Packs[i].Added && disk.Packs[i].ID > 0 && len(disk.Packs[i].Stickers) <= 4 && disk.Packs[i].TotalImage > len(disk.Packs[i].Stickers) {
					disk.Packs[i].PreviewOnly = true
				}
			}
			stickerSessionMu.Lock()
			stickerSessionCache[accountKey] = &disk
			stickerSessionMu.Unlock()
			return &stickerCatalogCacheEntry{
				Packs:               cloneStickerPackSlice(disk.Packs),
				Recommended:         slices.Clone(disk.Recommended),
				Effects:             slices.Clone(disk.Effects),
				OwnedOrder:          slices.Clone(disk.OwnedOrder),
				PersonalizedVersion: disk.PersonalizedVersion,
				RemovedStickers:     slices.Clone(disk.RemovedStickers),
				UpdatedAt:           disk.UpdatedAt,
			}, true, true
		}
	}
	return nil, false, false
}

func saveStickerSessionCache(accountKey string, packs []stickerPackInfo, rec []stickerMeta, effects []stickerEffectInfo, ownedOrder []int, version int, now time.Time) {
	saveStickerSessionCacheFull(accountKey, packs, rec, effects, ownedOrder, version, nil, now)
}

func saveStickerSessionCacheFull(accountKey string, packs []stickerPackInfo, rec []stickerMeta, effects []stickerEffectInfo, ownedOrder []int, version int, removed []int, now time.Time) {
	if accountKey == "" || strings.HasPrefix(accountKey, "private:") || len(packs) == 0 {
		return
	}
	stickerSessionMu.Lock()
	prev := stickerSessionCache[accountKey]
	packStickers := map[int][]stickerMeta{}
	if prev != nil && len(prev.PackStickers) > 0 {
		for cid, items := range prev.PackStickers {
			packStickers[cid] = slices.Clone(items)
		}
	}
	if len(removed) == 0 && prev != nil && len(prev.RemovedStickers) > 0 {
		removed = slices.Clone(prev.RemovedStickers)
	}
	cloned := cloneStickerPackSlice(packs)
	for i := range cloned {
		if len(cloned[i].Stickers) > 0 && !cloned[i].PreviewOnly {
			packStickers[cloned[i].ID] = slices.Clone(cloned[i].Stickers)
		} else if cached, ok := packStickers[cloned[i].ID]; ok && len(cached) > len(cloned[i].Stickers) {
			cloned[i].Stickers = slices.Clone(cached)
			cloned[i].PreviewOnly = false
		}
	}
	entry := &stickerCatalogCacheEntry{
		Packs:               cloned,
		Recommended:         slices.Clone(rec),
		Effects:             slices.Clone(effects),
		OwnedOrder:          slices.Clone(ownedOrder),
		PersonalizedVersion: version,
		RemovedStickers:     slices.Clone(removed),
		PackStickers:        packStickers,
		UpdatedAt:           now,
	}
	stickerSessionCache[accountKey] = entry
	stickerSessionMu.Unlock()

	if stickerCanPersistAccount() {
		// Persist FULL stickers for owned packs so restart NEVER truncates owned
		// packs to 4 stickers; cap only unowned Store preview packs to 4 and tag
		// them PreviewOnly=true so expanding/adding always loads the full pack.
		diskPacks := make([]stickerPackInfo, len(cloned))
		for i, p := range cloned {
			cp := p
			if !cp.Added && len(cp.Stickers) > 4 {
				cp.Stickers = slices.Clone(cp.Stickers[:4])
				cp.PreviewOnly = true
			} else {
				cp.Stickers = slices.Clone(cp.Stickers)
			}
			diskPacks[i] = cp
		}
		_ = online.archive.QueueSetting(stickerCatalogPrefKey, stickerCatalogCacheEntry{
			Packs:               diskPacks,
			Recommended:         slices.Clone(rec),
			Effects:             slices.Clone(effects),
			OwnedOrder:          slices.Clone(ownedOrder),
			PersonalizedVersion: version,
			RemovedStickers:     slices.Clone(removed),
			UpdatedAt:           now,
		})
	}
}

func cacheStickerPackStickers(accountKey string, cateID int, items []stickerMeta) {
	if accountKey == "" || strings.HasPrefix(accountKey, "private:") || cateID < 0 || len(items) == 0 {
		return
	}
	var persistEntry *stickerCatalogCacheEntry
	stickerSessionMu.Lock()
	entry := stickerSessionCache[accountKey]
	if entry != nil {
		if entry.PackStickers == nil {
			entry.PackStickers = map[int][]stickerMeta{}
		}
		entry.PackStickers[cateID] = slices.Clone(items)
		for i := range entry.Packs {
			if entry.Packs[i].ID == cateID {
				entry.Packs[i].Stickers = slices.Clone(items)
				entry.Packs[i].PreviewOnly = false
				if entry.Packs[i].TotalImage == 0 {
					entry.Packs[i].TotalImage = len(items)
				}
				if entry.Packs[i].Added {
					persistEntry = entry
				}
				break
			}
		}
	}
	stickerSessionMu.Unlock()
	if persistEntry != nil && stickerCanPersistAccount() {
		saveStickerSessionCacheFull(accountKey, persistEntry.Packs, persistEntry.Recommended, persistEntry.Effects, persistEntry.OwnedOrder, persistEntry.PersonalizedVersion, persistEntry.RemovedStickers, persistEntry.UpdatedAt)
	}
	cacheStickerDetailList(items)
}

// --- Unified Zalo PC Sticker Picker Panel ---

type stickerPackLoadResult struct {
	gen    uint64
	cateID int
	items  []stickerMeta
	err    error
}

type stickerCatalogLoadResult struct {
	gen                 uint64
	packs               []stickerPackInfo
	recommended         []stickerMeta
	effects             []stickerEffectInfo
	ownedOrder          []int
	personalizedVersion int
	removedStickers     []int
	err                 error
}

type stickerEffectLoadResult struct {
	effect stickerEffectInfo
	err    error
}

type stickerPersonalizedSyncResult struct {
	version int
	err     error
}

type stickerPersonalizedRevalidateResult struct {
	ownedOrder      []int
	version         int
	removedStickers []int
	err             error
}

type stickerRowKind uint8

const (
	stickerRowHeader  stickerRowKind = iota // 24px inline pack title ONLY (no right-side count)
	stickerRowGrid                          // 81px row of up to 4 sticker tiles
	stickerRowLoading                       // 44px lightweight loading indicator while pack items fetch
	stickerRowBanner                        // bottom Store promo CTA row at end of continuous list
)

type stickerVisualRow struct {
	kind   stickerRowKind
	cateID int
	title  string
	y      int
	h      int
	items  []stickerMeta
	base   int
}

type stickerSectionOffset struct {
	cateID    int
	title     string
	y         int
	firstItem int
}

type packBarEntryKind uint8

const (
	packBarItemRecent packBarEntryKind = iota // 42px Clock ("Gần đây") inside scrollable strip
	packBarItemPack                           // 44px owned pack icon inside scrollable strip
	packBarItemGear                           // 38px trailing Gear icon at far right end of strip
)

type packBarEntry struct {
	kind   packBarEntryKind
	width  int
	cateID int
	pack   stickerPackInfo
}

type stickerPackBarHit int

const (
	packBarHoverNone stickerPackBarHit = iota
	packBarHoverRecent
	packBarHoverLeft
	packBarHoverRight
	packBarHoverPack
	packBarHoverManager
	packBarHoverStore
)

type stickerPanel struct {
	thread              int
	threadID            model.ID
	view                int // stickerViewMain, stickerViewStore, stickerViewManager
	selectedPack        int // stickerPackRecentID or pack ID
	packBarScroll       int
	packs               []stickerPackInfo
	ownedOrder          []int
	personalizedVersion int
	removedStickers     map[int]bool
	recommended         []stickerMeta
	suggestKeywords     []string
	effects             map[int]stickerEffectInfo
	loadingEffect       map[int]bool
	loadingCat          bool
	loadingPack         bool
	statusMsg           string

	// Continuous virtualized vertical pixel scroll model (Gần đây + ALL owned packs)
	scrollY         int
	maxScrollY      int
	totalListH      int
	pendingJumpPack int
	visualRows      []stickerVisualRow
	sectionOffsets  []stickerSectionOffset
	flatItems       []stickerMeta

	// Search debounce (300ms matching upstream) & cancellation controller
	search        *stickerSearchController
	pendingSearch bool
	pendingQuery  string
	searchDue     time.Time
	debounceDelay time.Duration
	nowFn         func() time.Time

	catalogGen       uint64
	catalogCancel    context.CancelFunc
	catalogCh        chan stickerCatalogLoadResult
	revalidateCancel context.CancelFunc
	revalidateCh     chan stickerPersonalizedRevalidateResult
	packGen          uint64
	packCancel       context.CancelFunc
	packCh           chan stickerPackLoadResult
	effectCh         chan stickerEffectLoadResult
	syncCh           chan stickerPersonalizedSyncResult

	// Bounded 4-worker concurrent lazy preview queue for 396 Store cards & owned-pack preloading (P6B-08)
	previewMu             sync.Mutex
	previewReqCh          chan int
	previewCh             chan stickerPackLoadResult
	previewQueued         map[int]bool
	previewFailCount      map[int]int
	previewRetryAt        map[int]time.Time
	previewCancel         context.CancelFunc
	previewWorkersStarted bool
	previewFetchFn        func(ctx context.Context, cateID int) ([]stickerMeta, error)

	// Pixel scrolling + inline expand state for Store & Manager views
	storeScrollY        int
	storeMaxScrollY     int
	managerScrollY      int
	managerMaxScrollY   int
	expandedStorePackID int
	storeBannerRect     rect

	// Hover & drag state across main grid, bottom pack bar, Store, and Manager
	hoverIndex          int
	hoverMeta           stickerMeta
	storeHoverPackID    int
	storeHoverIdx       int
	hoverPlayer         *stickerSpritePlayer
	animCancel          context.CancelFunc
	hoverPackBarKind    stickerPackBarHit
	hoverPackBarSlot    int
	hoverToolBtn        int // 0=none, 1=back, 2=storeTab, 3=mgrTab, 4=expand
	hoverStoreCardID    int
	hoverStoreAddID     int
	hoverMgrRow         int
	hoverMgrBtn         int // 0=none, 1=up, 2=down, 3=trash
	packBarDragging     bool
	packBarDragStartX   int
	packBarDragStartOff int

	notifyFn func()
}

func newStickerPanel(thread int, notifyFn func()) *stickerPanel {
	return newStickerPanelForThread(thread, threadIDForIndex(thread), notifyFn)
}

func newStickerPanelForThread(thread int, threadID model.ID, notifyFn func()) *stickerPanel {
	sp := &stickerPanel{
		thread:              thread,
		threadID:            threadID,
		view:                stickerViewMain,
		selectedPack:        stickerPackRecentID,
		removedStickers:     map[int]bool{},
		effects:             map[int]stickerEffectInfo{},
		loadingEffect:       map[int]bool{},
		debounceDelay:       stickerSearchDebounce,
		catalogCh:           make(chan stickerCatalogLoadResult, 2),
		revalidateCh:        make(chan stickerPersonalizedRevalidateResult, 2),
		packCh:              make(chan stickerPackLoadResult, 4),
		effectCh:            make(chan stickerEffectLoadResult, 4),
		syncCh:              make(chan stickerPersonalizedSyncResult, 4),
		previewReqCh:        make(chan int, 64),
		previewCh:           make(chan stickerPackLoadResult, 32),
		previewQueued:       map[int]bool{},
		previewFailCount:    map[int]int{},
		previewRetryAt:      map[int]time.Time{},
		expandedStorePackID: -1,
		hoverIndex:          -1,
		storeHoverPackID:    -1,
		storeHoverIdx:       -1,
		hoverPackBarSlot:    -1,
		hoverStoreCardID:    -1,
		hoverStoreAddID:     -1,
		hoverMgrRow:         -1,
		notifyFn:            notifyFn,
	}
	sp.search = newStickerSearchController(sp.performSearch, func() {
		wakeUI()
		if notifyFn != nil {
			notifyFn()
		}
	})
	return sp
}

func (sp *stickerPanel) setRemovedStickers(ids []int) {
	if sp == nil {
		return
	}
	if sp.removedStickers == nil {
		sp.removedStickers = make(map[int]bool, len(ids))
	} else {
		clear(sp.removedStickers)
	}
	for _, id := range ids {
		if id > 0 {
			sp.removedStickers[id] = true
		}
	}
}

func (sp *stickerPanel) removedStickerList() []int {
	if sp == nil || len(sp.removedStickers) == 0 {
		return nil
	}
	out := make([]int, 0, len(sp.removedStickers))
	for id := range sp.removedStickers {
		if id > 0 {
			out = append(out, id)
		}
	}
	sort.Ints(out)
	return out
}

// isHiddenSticker matches upstream isHideSticker (compact-app-pc.pretty.js:796377-796381):
// filters stickers with status != 0 or IDs present in personalized.removeSticker.
func (sp *stickerPanel) isHiddenSticker(meta stickerMeta) bool {
	if meta.Item.Status != 0 {
		return true
	}
	if sp != nil && sp.removedStickers != nil && sp.removedStickers[meta.Item.ID] {
		return true
	}
	return false
}

func (sp *stickerPanel) filteredStickers(list []stickerMeta) []stickerMeta {
	if len(list) == 0 {
		return nil
	}
	out := make([]stickerMeta, 0, len(list))
	for _, m := range list {
		if sp.isHiddenSticker(m) {
			continue
		}
		out = append(out, m)
	}
	return out
}

func (sp *stickerPanel) packNeedsFullLoad(pk stickerPackInfo) bool {
	if pk.ID <= 0 {
		return false
	}
	if len(pk.Stickers) == 0 || pk.PreviewOnly {
		return true
	}
	// Self-heal legacy 4-sticker truncated caches.
	if pk.TotalImage > 0 && len(pk.Stickers) <= 4 && len(pk.Stickers) < pk.TotalImage {
		return true
	}
	return false
}

func (sp *stickerPanel) preloadOwnedPacks() {
	if sp == nil {
		return
	}
	for _, pk := range sp.addedPacks() {
		if sp.packNeedsFullLoad(pk) {
			sp.enqueueStorePreview(pk.ID)
		}
	}
}

func (sp *stickerPanel) hasRecentSection() bool {
	return len(sp.filteredStickers(recentStickersForAccount())) > 0
}

func (sp *stickerPanel) clock() time.Time {
	if sp != nil && sp.nowFn != nil {
		return sp.nowFn()
	}
	return time.Now()
}

func (sp *stickerPanel) bootstrap(d *deskSheet, initialQuery string) {
	if sp == nil {
		return
	}
	if online == nil || online.c == nil || local != nil {
		sp.packs = ensureSampleStickerPacks()
		sp.ownedOrder = sp.ownedOrder[:0]
		for _, pk := range sp.packs {
			if pk.Added {
				sp.ownedOrder = append(sp.ownedOrder, pk.ID)
			}
		}
		if len(sp.packs) > 0 {
			sp.recommended = slices.Clone(sp.packs[0].Stickers)
			if !sp.hasRecentSection() {
				sp.selectedPack = sp.packs[0].ID
			}
		}
	} else {
		// Instant zero-flicker hydration from account-scoped session/SQLite cache,
		// with background ListPersonalized revalidation on disk hydration or stale/v0 cache.
		if cached, fromDisk, ok := loadStickerSessionCacheWithSource(emojiAccountKey(), sp.clock()); ok {
			sp.packs = cached.Packs
			sp.recommended = cached.Recommended
			sp.ownedOrder = cached.OwnedOrder
			sp.personalizedVersion = cached.PersonalizedVersion
			sp.setRemovedStickers(cached.RemovedStickers)
			for _, eff := range cached.Effects {
				sp.effects[eff.EffectID] = eff
			}
			for _, pk := range sp.packs {
				cacheStickerDetailList(pk.Stickers)
			}
			cacheStickerDetailList(sp.recommended)
			if sp.selectedPack == stickerPackRecentID && !sp.hasRecentSection() {
				if added := sp.addedPacks(); len(added) > 0 {
					sp.selectedPack = added[0].ID
				}
			}
			sp.preloadOwnedPacks()
			if fromDisk || cached.PersonalizedVersion == 0 || sp.clock().Sub(cached.UpdatedAt) >= stickerCatalogCacheTTL {
				sp.revalidatePersonalizedAsync()
			}
		} else {
			sp.loadCatalogAsync()
		}
	}
	sp.buildVisualModel(d)
	if strings.TrimSpace(initialQuery) != "" {
		sp.searchNow(d)
	}
}

func (sp *stickerPanel) onEnterTab(d *deskSheet) {
	if sp == nil {
		return
	}
	sp.view = stickerViewMain
	sp.stopHoverAnimation()
	sp.previewMu.Lock()
	clear(sp.previewFailCount)
	clear(sp.previewRetryAt)
	sp.previewMu.Unlock()
	if len(sp.packs) == 0 && !sp.loadingCat {
		sp.bootstrap(d, "")
	} else {
		sp.preloadOwnedPacks()
	}
}

func (sp *stickerPanel) close() {
	if sp == nil {
		return
	}
	sp.cancelSearch()
	if sp.catalogCancel != nil {
		sp.catalogCancel()
		sp.catalogCancel = nil
	}
	if sp.revalidateCancel != nil {
		sp.revalidateCancel()
		sp.revalidateCancel = nil
	}
	if sp.packCancel != nil {
		sp.packCancel()
		sp.packCancel = nil
	}
	sp.previewMu.Lock()
	if sp.previewCancel != nil {
		sp.previewCancel()
		sp.previewCancel = nil
	}
	sp.previewWorkersStarted = false
	clear(sp.previewQueued)
	sp.previewMu.Unlock()
	sp.stopHoverAnimation()
}

func (sp *stickerPanel) cancelSearch() {
	if sp == nil {
		return
	}
	sp.pendingSearch = false
	sp.pendingQuery = ""
	if sp.search != nil {
		sp.search.Cancel()
	}
}

func (sp *stickerPanel) stopHoverAnimation() {
	if sp == nil {
		return
	}
	if sp.animCancel != nil {
		sp.animCancel()
		sp.animCancel = nil
	}
	if sp.hoverPlayer != nil {
		sp.hoverPlayer.Stop()
		sp.hoverPlayer = nil
	}
	sp.hoverIndex = -1
	sp.hoverMeta = stickerMeta{}
	sp.storeHoverPackID = -1
	sp.storeHoverIdx = -1
}

func (sp *stickerPanel) animating() bool {
	if sp == nil {
		return false
	}
	if sp.pendingSearch {
		return true
	}
	if sp.hoverPlayer != nil && sp.hoverPlayer.playing && !sp.hoverPlayer.paused && !sp.hoverPlayer.stopped {
		if sp.hoverPlayer.totalFrames >= 2 && ((!sp.hoverPlayer.webpAnim && !sp.hoverPlayer.streamStrip) || len(sp.hoverPlayer.webpFrames) >= 2) {
			return true
		}
	}
	return false
}

func (sp *stickerPanel) startPreviewWorkersLocked() {
	if sp.previewWorkersStarted {
		return
	}
	if sp.previewFetchFn == nil && (online == nil || online.c == nil || online.ctx == nil || local != nil) {
		return
	}
	parent := context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	sp.previewCancel = cancel
	sp.previewWorkersStarted = true
	client := (*zalo.Client)(nil)
	if online != nil {
		client = online.c
	}
	fetchFn := sp.previewFetchFn
	reqCh := sp.previewReqCh
	resCh := sp.previewCh
	notify := sp.notifyFn
	for range stickerPreviewWorkers {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case cateID := <-reqCh:
					if cateID < 0 {
						continue
					}
					reqCtx, stop := context.WithTimeout(ctx, 12*time.Second)
					var items []stickerMeta
					var err error
					if fetchFn != nil {
						items, err = fetchFn(reqCtx, cateID)
					} else if client != nil {
						items, err = fetchStickerPackItemsCore(reqCtx, client, cateID)
					}
					stop()
					if ctx.Err() != nil {
						return
					}
					select {
					case resCh <- stickerPackLoadResult{cateID: cateID, items: items, err: err}:
						wakeUI()
						if notify != nil {
							notify()
						}
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
}

func (sp *stickerPanel) previewExhausted(cateID int) bool {
	if sp == nil || cateID <= 0 {
		return false
	}
	sp.previewMu.Lock()
	exhausted := sp.previewFailCount[cateID] >= stickerPreviewMaxRetries
	sp.previewMu.Unlock()
	return exhausted
}

// enqueueStorePreview queues a Store or owned pack for bounded concurrent lazy loading (P6B-08).
func (sp *stickerPanel) enqueueStorePreview(cateID int) bool {
	if sp == nil || cateID <= 0 {
		return false
	}
	if sp.previewFetchFn == nil && (online == nil || online.c == nil || online.ctx == nil || local != nil) {
		return false
	}
	if pk := sp.findPack(cateID); pk != nil && !sp.packNeedsFullLoad(*pk) {
		return false
	}
	now := sp.clock()
	sp.previewMu.Lock()
	defer sp.previewMu.Unlock()
	if sp.previewQueued[cateID] {
		return false
	}
	if sp.previewFailCount[cateID] >= stickerPreviewMaxRetries {
		return false
	}
	if retryAt := sp.previewRetryAt[cateID]; !retryAt.IsZero() && now.Before(retryAt) {
		return false
	}
	sp.startPreviewWorkersLocked()
	if !sp.previewWorkersStarted {
		return false
	}
	select {
	case sp.previewReqCh <- cateID:
		sp.previewQueued[cateID] = true
		return true
	default:
		return false
	}
}

func (sp *stickerPanel) performSearch(ctx context.Context, query string) ([]stickerMeta, error) {
	if online != nil && online.c != nil && local == nil {
		return searchStickersCore(ctx, online.c, query)
	}
	q := searchFold(strings.TrimSpace(query))
	tokens := strings.Fields(q)
	if len(tokens) == 0 {
		return nil, nil
	}
	var out []stickerMeta
	seen := map[int]bool{}
	for _, pack := range sp.packs {
		packMatch := true
		packHay := searchFold(pack.Name + " " + pack.Desc)
		for _, tok := range tokens {
			if !strings.Contains(packHay, tok) {
				packMatch = false
				break
			}
		}
		for _, s := range pack.Stickers {
			if seen[s.Item.ID] {
				continue
			}
			itemHay := searchFold(s.Item.Text + " " + pack.Name + " " + pack.Desc)
			matched := packMatch
			if !matched {
				matched = true
				for _, tok := range tokens {
					if !strings.Contains(itemHay, tok) {
						matched = false
						break
					}
				}
			}
			if matched {
				seen[s.Item.ID] = true
				out = append(out, s)
			}
		}
	}
	return out, nil
}

func (sp *stickerPanel) revalidatePersonalizedAsync() {
	if sp == nil || online == nil || online.c == nil || online.c.Sticker == nil || online.ctx == nil || local != nil {
		return
	}
	if sp.revalidateCancel != nil {
		sp.revalidateCancel()
	}
	ctx, stop := context.WithTimeout(online.ctx, 12*time.Second)
	sp.revalidateCancel = stop
	c := online.c
	ch := sp.revalidateCh
	notify := sp.notifyFn
	go func() {
		defer stop()
		raw, err := c.Sticker.ListPersonalized(ctx)
		if ctx.Err() != nil {
			return
		}
		var res stickerPersonalizedRevalidateResult
		res.err = err
		if err == nil {
			pst := parsePersonalizedStickerState(raw)
			res.ownedOrder = pst.OrderedIDs
			res.version = pst.Version
			res.removedStickers = pst.Removed
		}
		select {
		case ch <- res:
			wakeUI()
			if notify != nil {
				notify()
			}
		default:
		}
	}()
}

func (sp *stickerPanel) loadCatalogAsync() {
	if online == nil || online.c == nil || online.ctx == nil {
		return
	}
	if sp.catalogCancel != nil {
		sp.catalogCancel()
	}
	sp.catalogGen++
	gen := sp.catalogGen
	sp.loadingCat = true
	sp.statusMsg = ""
	ctx, stop := context.WithTimeout(online.ctx, 20*time.Second)
	sp.catalogCancel = stop
	c := online.c
	ch := sp.catalogCh
	notify := sp.notifyFn
	go func() {
		defer stop()
		packs, rec, effects, ownedOrder, ver, removed, err := fetchStickerCatalogStateFullCore(ctx, c)
		if ctx.Err() != nil {
			return
		}
		select {
		case ch <- stickerCatalogLoadResult{
			gen:                 gen,
			packs:               packs,
			recommended:         rec,
			effects:             effects,
			ownedOrder:          ownedOrder,
			personalizedVersion: ver,
			removedStickers:     removed,
			err:                 err,
		}:
			wakeUI()
			if notify != nil {
				notify()
			}
		default:
		}
	}()
}

func (sp *stickerPanel) loadPackAsync(cateID int) {
	if cateID <= 0 || online == nil || online.c == nil || online.ctx == nil || local != nil {
		return
	}
	if sp.packCancel != nil {
		sp.packCancel()
	}
	sp.packGen++
	gen := sp.packGen
	sp.loadingPack = true
	sp.statusMsg = ""
	ctx, stop := context.WithTimeout(online.ctx, 20*time.Second)
	sp.packCancel = stop
	c := online.c
	ch := sp.packCh
	notify := sp.notifyFn
	go func() {
		defer stop()
		items, err := fetchStickerPackItemsCore(ctx, c, cateID)
		if ctx.Err() != nil {
			return
		}
		select {
		case ch <- stickerPackLoadResult{gen: gen, cateID: cateID, items: items, err: err}:
			wakeUI()
			if notify != nil {
				notify()
			}
		default:
		}
	}()
}

func (sp *stickerPanel) drainAsync() bool {
	if sp == nil {
		return false
	}
	changed := stickerMedia.collect()
	if sp.search != nil && sp.search.Drain() {
		changed = true
	}
	for {
		select {
		case res := <-sp.catalogCh:
			if res.gen != sp.catalogGen {
				continue
			}
			sp.loadingCat = false
			changed = true
			if res.err != nil {
				sp.statusMsg = "Không tải được kho nhãn dán"
				continue
			}
			sp.packs = res.packs
			sp.recommended = res.recommended
			sp.ownedOrder = slices.Clone(res.ownedOrder)
			sp.personalizedVersion = res.personalizedVersion
			sp.setRemovedStickers(res.removedStickers)
			for _, eff := range res.effects {
				sp.effects[eff.EffectID] = eff
			}
			saveStickerSessionCacheFull(emojiAccountKey(), sp.packs, sp.recommended, res.effects, sp.ownedOrder, sp.personalizedVersion, res.removedStickers, sp.clock())
			if sp.selectedPack == stickerPackRecentID && !sp.hasRecentSection() {
				if added := sp.addedPacks(); len(added) > 0 {
					sp.selectedPack = added[0].ID
				}
			}
			sp.preloadOwnedPacks()
		case res := <-sp.packCh:
			if res.gen != sp.packGen {
				continue
			}
			sp.loadingPack = false
			changed = true
			if res.err != nil {
				sp.statusMsg = "Không tải được bộ nhãn dán"
				continue
			}
			anchorID := sp.selectedPack
			oldAnchorY, hasOldAnchor := sp.sectionOffsetY(anchorID)
			for i := range sp.packs {
				if sp.packs[i].ID == res.cateID {
					sp.packs[i].Stickers = res.items
					sp.packs[i].PreviewOnly = false
					if sp.packs[i].TotalImage == 0 {
						sp.packs[i].TotalImage = len(res.items)
					}
					break
				}
			}
			sp.previewMu.Lock()
			delete(sp.previewFailCount, res.cateID)
			delete(sp.previewRetryAt, res.cateID)
			sp.previewMu.Unlock()
			cacheStickerPackStickers(emojiAccountKey(), res.cateID, res.items)
			sp.reconcileScrollAnchor(anchorID, oldAnchorY, hasOldAnchor)
		case res := <-sp.previewCh:
			sp.previewMu.Lock()
			delete(sp.previewQueued, res.cateID)
			if res.err != nil || len(res.items) == 0 {
				fails := sp.previewFailCount[res.cateID] + 1
				sp.previewFailCount[res.cateID] = fails
				if fails < stickerPreviewMaxRetries {
					delay := 2 * time.Second
					if fails >= 2 {
						delay = 6 * time.Second
					}
					sp.previewRetryAt[res.cateID] = sp.clock().Add(delay)
				} else {
					delete(sp.previewRetryAt, res.cateID)
				}
			} else {
				delete(sp.previewFailCount, res.cateID)
				delete(sp.previewRetryAt, res.cateID)
			}
			sp.previewMu.Unlock()
			if res.err == nil && len(res.items) > 0 {
				anchorID := sp.selectedPack
				oldAnchorY, hasOldAnchor := sp.sectionOffsetY(anchorID)
				for i := range sp.packs {
					if sp.packs[i].ID == res.cateID {
						sp.packs[i].Stickers = res.items
						sp.packs[i].PreviewOnly = false
						if sp.packs[i].TotalImage == 0 {
							sp.packs[i].TotalImage = len(res.items)
						}
						break
					}
				}
				cacheStickerPackStickers(emojiAccountKey(), res.cateID, res.items)
				sp.reconcileScrollAnchor(anchorID, oldAnchorY, hasOldAnchor)
				changed = true
			} else {
				changed = true
			}
		case res := <-sp.effectCh:
			delete(sp.loadingEffect, res.effect.EffectID)
			if res.err == nil && res.effect.EffectID > 0 {
				sp.effects[res.effect.EffectID] = res.effect
				changed = true
			}
		case res := <-sp.revalidateCh:
			if res.err == nil {
				if len(res.removedStickers) > 0 {
					sp.setRemovedStickers(res.removedStickers)
					changed = true
				}
				if len(res.ownedOrder) > 0 && (res.version != sp.personalizedVersion || !slices.Equal(res.ownedOrder, sp.ownedOrder) || sp.personalizedVersion == 0) {
					if !sp.loadingCat {
						sp.loadCatalogAsync()
					}
					changed = true
				}
			}
		case res := <-sp.syncCh:
			if res.err != nil {
				sp.statusMsg = "Không đồng bộ được danh sách nhãn dán"
				notice("Không đồng bộ được danh sách nhãn dán")
			} else if res.version > 0 {
				sp.personalizedVersion = res.version
				sp.statusMsg = ""
			}
			changed = true
		default:
			return changed
		}
	}
}

func (sp *stickerPanel) loadEffectAsync(effectID int) {
	if sp == nil || effectID <= 0 || online == nil || online.c == nil || online.ctx == nil || local != nil {
		return
	}
	if _, ok := sp.effects[effectID]; ok || sp.loadingEffect[effectID] {
		return
	}
	sp.loadingEffect[effectID] = true
	c := online.c
	parent := online.ctx
	ch := sp.effectCh
	notify := sp.notifyFn
	go func() {
		ctx, stop := context.WithTimeout(parent, 12*time.Second)
		defer stop()
		eff, err := fetchStickerEffectCore(ctx, c, effectID)
		if eff.EffectID == 0 {
			eff.EffectID = effectID
		}
		select {
		case ch <- stickerEffectLoadResult{effect: eff, err: err}:
			wakeUI()
			if notify != nil {
				notify()
			}
		case <-parent.Done():
		}
	}()
}

func (sp *stickerPanel) searchNow(d *deskSheet) {
	if sp == nil || d == nil {
		return
	}
	sp.pendingSearch = false
	sp.pendingQuery = ""
	sp.scrollY = 0
	sp.pendingJumpPack = 0
	d.at, d.scroll = 0, 0
	sp.stopHoverAnimation()
	parent := context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	sp.search.Start(parent, d.input)
}

func (sp *stickerPanel) onSearchInput(d *deskSheet) {
	if sp == nil || d == nil {
		return
	}
	if sp.view != stickerViewMain {
		return
	}
	sp.scrollY = 0
	sp.pendingJumpPack = 0
	d.at, d.scroll = 0, 0
	sp.stopHoverAnimation()
	q := strings.TrimSpace(d.input)
	if q == "" {
		sp.cancelSearch()
		return
	}
	// Instant hit when cached locally or running offline sample mode.
	if sp.search != nil {
		if _, cached := sp.search.cache[searchFold(q)]; cached || sp.debounceDelay <= 0 {
			sp.searchNow(d)
			return
		}
	}
	// Cancel any superseded in-flight HTTP search immediately and debounce 300ms.
	if sp.search != nil && sp.search.cancel != nil {
		sp.search.cancel()
		sp.search.cancel = nil
	}
	sp.pendingSearch = true
	sp.pendingQuery = q
	sp.searchDue = sp.clock().Add(sp.debounceDelay)
	if sp.search != nil {
		sp.search.state = stickerSearchLoading
		sp.search.query = q
	}
}

func (sp *stickerPanel) addedPacks() []stickerPackInfo {
	if sp == nil {
		return nil
	}
	if len(sp.ownedOrder) > 0 {
		byID := make(map[int]stickerPackInfo, len(sp.packs))
		for _, p := range sp.packs {
			if p.Added {
				byID[p.ID] = p
			}
		}
		out := make([]stickerPackInfo, 0, len(byID))
		emitted := make(map[int]bool, len(byID))
		for _, id := range sp.ownedOrder {
			if pk, ok := byID[id]; ok && !emitted[id] {
				emitted[id] = true
				out = append(out, pk)
			}
		}
		for _, p := range sp.packs {
			if p.Added && !emitted[p.ID] {
				emitted[p.ID] = true
				out = append(out, p)
			}
		}
		return out
	}
	var out []stickerPackInfo
	for _, p := range sp.packs {
		if p.Added {
			out = append(out, p)
		}
	}
	return out
}

func (sp *stickerPanel) storePacks() []stickerPackInfo {
	if sp == nil {
		return nil
	}
	out := make([]stickerPackInfo, 0, len(sp.packs))
	for _, p := range sp.packs {
		if p.IsHidden || p.BuiltIn || p.ID == 0 {
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.PackType != b.PackType {
			return a.PackType > b.PackType
		}
		sa := a.Status
		if sa == 4 {
			sa = 0
		}
		sb := b.Status
		if sb == 4 {
			sb = 0
		}
		return sa > sb
	})
	return out
}

func (sp *stickerPanel) hotStoreCount() int {
	if sp == nil {
		return 0
	}
	n := 0
	for _, p := range sp.packs {
		if !p.IsHidden && !p.Added && (p.Status == 1 || p.Status == 2) {
			n++
		}
	}
	return n
}

func (sp *stickerPanel) findPack(cateID int) *stickerPackInfo {
	for i := range sp.packs {
		if sp.packs[i].ID == cateID {
			return &sp.packs[i]
		}
	}
	return nil
}

type stickerPackBarLayout struct {
	barY       int
	footerH    int
	recentRect rect
	hasArrows  bool
	showLeft   bool
	showRight  bool
	leftRect   rect
	rightRect  rect
	stripX     int
	stripW     int
	slotW      int
	maxVisible int
	maxScroll  int
	mgrRect    rect // always empty: permanently pinned '≡' removed (trailing Gear lives inside scrollable strip)
	storeRect  rect
}

const (
	packBarRecentW = 42
	packBarSlotW   = 44
	packBarGearW   = 38
	packBarArrowW  = 22
	packBarStoreW  = 36
)

func (sp *stickerPanel) packBarEntries() []packBarEntry {
	added := sp.addedPacks()
	hasRecent := sp.hasRecentSection() || len(added) == 0
	entries := make([]packBarEntry, 0, len(added)+2)
	if hasRecent {
		entries = append(entries, packBarEntry{
			kind:   packBarItemRecent,
			width:  packBarRecentW,
			cateID: stickerPackRecentID,
		})
	}
	for _, pk := range added {
		entries = append(entries, packBarEntry{
			kind:   packBarItemPack,
			width:  packBarSlotW,
			cateID: pk.ID,
			pack:   pk,
		})
	}
	// Trailing Manager Gear inside the scrollable strip at the far right end
	// (matching Real Zalo PC fa-tab-icon-setting.sticker-selector__title__btn).
	entries = append(entries, packBarEntry{
		kind:  packBarItemGear,
		width: packBarGearW,
	})
	return entries
}

func computeStickerPackBarLayoutScrolled(x, y, w, h, footerH int, entries []packBarEntry, scrollIdx int) stickerPackBarLayout {
	barY := y + h - footerH
	storeX := x + w - packBarStoreW
	lay := stickerPackBarLayout{
		barY:      barY,
		footerH:   footerH,
		storeRect: rr(storeX, barY, packBarStoreW, footerH),
		slotW:     packBarSlotW,
	}
	totalW := 0
	for _, e := range entries {
		totalW += e.width
	}
	availNoArrows := max(packBarSlotW, (storeX-2)-(x+4))
	overflows := totalW > availNoArrows
	lay.hasArrows = overflows
	if overflows {
		// At the far right end, '<' is expanded (22px) and '>' collapses to 0px.
		availEnd := max(packBarSlotW, (storeX-2)-(x+2+packBarArrowW))
		remW := totalW
		maxSc := 0
		for i := 0; i < len(entries)-1; i++ {
			if remW <= availEnd {
				break
			}
			remW -= entries[i].width
			maxSc = i + 1
		}
		lay.maxScroll = maxSc
	}
	sc := max(0, min(lay.maxScroll, scrollIdx))
	lay.showLeft = overflows && sc > 0
	lay.showRight = overflows && sc < lay.maxScroll
	if lay.showLeft {
		lay.leftRect = rr(x+2, barY, packBarArrowW, footerH)
		lay.stripX = int(lay.leftRect.X) + packBarArrowW
	} else {
		lay.stripX = x + 4
	}
	if lay.showRight {
		lay.rightRect = rr(storeX-2-packBarArrowW, barY, packBarArrowW, footerH)
		lay.stripW = max(packBarSlotW, int(lay.rightRect.X)-lay.stripX)
	} else {
		lay.stripW = max(packBarSlotW, (storeX-2)-lay.stripX)
	}
	lay.maxVisible = max(1, lay.stripW/packBarSlotW)
	// Record recentRect if Clock is currently visible in the strip.
	curX := lay.stripX
	for i := sc; i < len(entries); i++ {
		if curX >= lay.stripX+lay.stripW {
			break
		}
		if entries[i].kind == packBarItemRecent {
			visW := min(entries[i].width, lay.stripX+lay.stripW-curX)
			lay.recentRect = rr(curX, barY, visW, footerH)
			break
		}
		curX += entries[i].width
	}
	return lay
}

// computeStickerPackBarLayout computes the arrow-capable bottom pack bar layout:
// far-left '<' (22px, left of Clock), scrollable [Clock 42px, 44px packs, Gear 38px],
// right '>' (22px), thin vertical divider + '+' Store (36px), ZERO pinned '≡' button.
func computeStickerPackBarLayout(x, y, w, h, footerH, addedCount int) stickerPackBarLayout {
	barY := y + h - footerH
	storeX := x + w - packBarStoreW
	lay := stickerPackBarLayout{
		barY:      barY,
		footerH:   footerH,
		storeRect: rr(storeX, barY, packBarStoreW, footerH),
		slotW:     packBarSlotW,
	}
	totalW := addedCount*packBarSlotW + packBarGearW
	availNoArrows := max(packBarSlotW, (storeX-2)-(x+4))
	if totalW > availNoArrows {
		lay.hasArrows = true
		lay.showLeft = true
		lay.showRight = true
		lay.leftRect = rr(x+2, barY, packBarArrowW, footerH)
		lay.rightRect = rr(storeX-2-packBarArrowW, barY, packBarArrowW, footerH)
		lay.stripX = int(lay.leftRect.X) + packBarArrowW
		lay.stripW = max(packBarSlotW, int(lay.rightRect.X)-lay.stripX)
		lay.maxVisible = max(1, lay.stripW/packBarSlotW)
		availEnd := max(packBarSlotW, (storeX-2)-(x+2+packBarArrowW))
		remW := totalW
		maxSc := 0
		for i := 0; i < addedCount; i++ {
			if remW <= availEnd {
				break
			}
			remW -= packBarSlotW
			maxSc = i + 1
		}
		lay.maxScroll = maxSc
	} else {
		lay.stripX = x + 4
		lay.stripW = availNoArrows
		lay.maxVisible = max(1, availNoArrows/packBarSlotW)
	}
	return lay
}

func (sp *stickerPanel) scrollPackBar(delta, w int) {
	if sp == nil {
		return
	}
	if w <= 0 {
		w = popoverWidth
	}
	entries := sp.packBarEntries()
	lay := computeStickerPackBarLayoutScrolled(0, 0, w, popoverMaxHeight, stickerFooterH, entries, sp.packBarScroll)
	sp.packBarScroll = max(0, min(lay.maxScroll, sp.packBarScroll+delta))
}

func (sp *stickerPanel) ensurePackVisibleInBar(cateID, w int) {
	if sp == nil {
		return
	}
	entries := sp.packBarEntries()
	idx := -1
	for i, e := range entries {
		if (cateID == stickerPackRecentID && e.kind == packBarItemRecent) || (e.kind == packBarItemPack && e.cateID == cateID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	if w <= 0 {
		w = popoverWidth
	}
	lay := computeStickerPackBarLayoutScrolled(0, 0, w, popoverMaxHeight, stickerFooterH, entries, sp.packBarScroll)
	if idx < sp.packBarScroll {
		sp.packBarScroll = idx
	} else {
		// Check if entries[idx] fits fully inside the current visible strip width.
		used := 0
		fits := false
		for i := sp.packBarScroll; i < len(entries); i++ {
			used += entries[i].width
			if i == idx {
				fits = used <= lay.stripW
				break
			}
		}
		if !fits {
			// Advance packBarScroll until entries[idx] sits cleanly inside the strip.
			target := idx
			need := entries[idx].width
			avail := max(packBarSlotW, (w-packBarStoreW-2)-(2+packBarArrowW)-packBarArrowW)
			if idx == len(entries)-2 || idx == len(entries)-1 {
				avail = max(packBarSlotW, (w-packBarStoreW-2)-(2+packBarArrowW))
			}
			for target > 0 && need+entries[target-1].width <= avail {
				target--
				need += entries[target].width
			}
			sp.packBarScroll = target
		}
	}
	sp.packBarScroll = max(0, min(lay.maxScroll, sp.packBarScroll))
}

func (sp *stickerPanel) buildVisualModel(d *deskSheet) {
	if sp == nil {
		return
	}
	sp.visualRows = sp.visualRows[:0]
	sp.sectionOffsets = sp.sectionOffsets[:0]
	sp.flatItems = sp.flatItems[:0]
	sp.totalListH = 0

	appendGridRows := func(cateID int, title string, items []stickerMeta, curY int) int {
		for i := 0; i < len(items); i += stickerCols {
			endIdx := min(len(items), i+stickerCols)
			chunk := items[i:endIdx]
			base := len(sp.flatItems)
			sp.flatItems = append(sp.flatItems, chunk...)
			sp.visualRows = append(sp.visualRows, stickerVisualRow{
				kind:   stickerRowGrid,
				cateID: cateID,
				title:  title,
				y:      curY,
				h:      stickerPitch,
				items:  chunk,
				base:   base,
			})
			curY += stickerPitch
		}
		return curY
	}

	searching := d != nil && strings.TrimSpace(d.input) != ""
	if searching {
		items := sp.filteredStickers(sp.search.items)
		curY := 0
		if len(items) > 0 {
			curY = appendGridRows(0, "Kết quả tìm kiếm", items, curY)
		}
		sp.totalListH = curY
		return
	}

	curY := 0
	// 1. Recent section ("Gần đây", catId = -1) when non-empty.
	if rec := sp.filteredStickers(recentStickersForAccount()); len(rec) > 0 {
		sp.sectionOffsets = append(sp.sectionOffsets, stickerSectionOffset{
			cateID:    stickerPackRecentID,
			title:     "Gần đây",
			y:         curY,
			firstItem: len(sp.flatItems),
		})
		sp.visualRows = append(sp.visualRows, stickerVisualRow{
			kind:   stickerRowHeader,
			cateID: stickerPackRecentID,
			title:  "Gần đây",
			y:      curY,
			h:      stickerSectionRowH,
		})
		curY += stickerSectionRowH
		curY = appendGridRows(stickerPackRecentID, "Gần đây", rec, curY)
	}

	// 2. ALL owned packs in exact personalized order (continuous vertical scroll!).
	added := sp.addedPacks()
	if len(added) == 0 && len(sp.flatItems) == 0 {
		if rec := sp.filteredStickers(sp.recommended); len(rec) > 0 {
			sp.sectionOffsets = append(sp.sectionOffsets, stickerSectionOffset{
				cateID:    stickerPackRecentID,
				title:     "Gợi ý cho bạn",
				y:         curY,
				firstItem: len(sp.flatItems),
			})
			sp.visualRows = append(sp.visualRows, stickerVisualRow{
				kind:   stickerRowHeader,
				cateID: stickerPackRecentID,
				title:  "Gợi ý cho bạn",
				y:      curY,
				h:      stickerSectionRowH,
			})
			curY += stickerSectionRowH
			curY = appendGridRows(stickerPackRecentID, "Gợi ý cho bạn", rec, curY)
		}
	}
	for _, pk := range added {
		sp.sectionOffsets = append(sp.sectionOffsets, stickerSectionOffset{
			cateID:    pk.ID,
			title:     pk.Name,
			y:         curY,
			firstItem: len(sp.flatItems),
		})
		sp.visualRows = append(sp.visualRows, stickerVisualRow{
			kind:   stickerRowHeader,
			cateID: pk.ID,
			title:  pk.Name,
			y:      curY,
			h:      stickerSectionRowH,
		})
		curY += stickerSectionRowH
		vis := sp.filteredStickers(pk.Stickers)
		if len(vis) > 0 {
			curY = appendGridRows(pk.ID, pk.Name, vis, curY)
		} else if pk.ID > 0 {
			sp.visualRows = append(sp.visualRows, stickerVisualRow{
				kind:   stickerRowLoading,
				cateID: pk.ID,
				title:  pk.Name,
				y:      curY,
				h:      44,
			})
			curY += 44
		}
	}

	// 3. Single bottom Store promo CTA at the very end of the continuous list.
	if len(sp.flatItems) > 0 {
		sp.visualRows = append(sp.visualRows, stickerVisualRow{
			kind: stickerRowBanner,
			y:    curY,
			h:    stickerBannerRowH,
		})
		curY += stickerBannerRowH
	}
	sp.totalListH = curY
}

func (sp *stickerPanel) sectionOffsetY(cateID int) (int, bool) {
	if sp == nil {
		return 0, false
	}
	for _, sec := range sp.sectionOffsets {
		if sec.cateID == cateID {
			return sec.y, true
		}
	}
	if cateID == stickerPackRecentID {
		return 0, true
	}
	return 0, false
}

func (sp *stickerPanel) updateScrollSpy(w int) {
	if sp == nil || len(sp.sectionOffsets) == 0 {
		return
	}
	activeID := sp.sectionOffsets[0].cateID
	for _, sec := range sp.sectionOffsets {
		if sec.y <= sp.scrollY+1 {
			activeID = sec.cateID
		} else {
			break
		}
	}
	if sp.selectedPack != activeID {
		sp.selectedPack = activeID
		sp.ensurePackVisibleInBar(activeID, w)
	}
}

func (sp *stickerPanel) reconcileScrollAnchor(anchorID, oldAnchorY int, hasOldAnchor bool) {
	if sp == nil || sp.view != stickerViewMain {
		return
	}
	if len(sp.sectionOffsets) == 0 && sp.pendingJumpPack == 0 {
		return
	}
	sp.buildVisualModel(nil)
	if sp.pendingJumpPack != 0 {
		if secY, ok := sp.sectionOffsetY(sp.pendingJumpPack); ok {
			sp.scrollY = max(0, secY)
			return
		}
	}
	if hasOldAnchor && sp.scrollY > 0 {
		if newAnchorY, ok := sp.sectionOffsetY(anchorID); ok && newAnchorY != oldAnchorY {
			sp.scrollY = max(0, sp.scrollY+(newAnchorY-oldAnchorY))
		}
	}
}

func (sp *stickerPanel) selectPack(cateID int) {
	if sp == nil {
		return
	}
	sp.selectedPack = cateID
	sp.pendingJumpPack = cateID
	sp.view = stickerViewMain
	sp.statusMsg = ""
	sp.stopHoverAnimation()
	sp.ensurePackVisibleInBar(cateID, popoverWidth)
	if cateID > 0 {
		sp.previewMu.Lock()
		delete(sp.previewFailCount, cateID)
		delete(sp.previewRetryAt, cateID)
		sp.previewMu.Unlock()
		if pack := sp.findPack(cateID); pack != nil && sp.packNeedsFullLoad(*pack) {
			sp.loadPackAsync(cateID)
		}
	}
	sp.buildVisualModel(nil)
	if secY, ok := sp.sectionOffsetY(cateID); ok {
		sp.scrollY = max(0, secY)
		if sp.maxScrollY > 0 && sp.scrollY > sp.maxScrollY {
			sp.scrollY = sp.maxScrollY
		}
	}
}

func (sp *stickerPanel) syncOwnedOrderFromPacks() {
	if len(sp.ownedOrder) > 0 {
		return
	}
	for _, p := range sp.packs {
		if p.Added {
			sp.ownedOrder = append(sp.ownedOrder, p.ID)
		}
	}
}

func (sp *stickerPanel) addPack(cateID int) bool {
	pack := sp.findPack(cateID)
	if pack == nil {
		return false
	}
	sp.syncOwnedOrderFromPacks()
	pack.Added = true
	if !slices.Contains(sp.ownedOrder, cateID) {
		sp.ownedOrder = append(sp.ownedOrder, cateID)
	}
	markStickerPackAddedLocal(cateID, true)
	sp.syncPersonalizedOrder()
	return true
}

func (sp *stickerPanel) removePack(cateID int) bool {
	// Upstream protects built-in pack 0 from deletion (pretty.js:494917).
	if cateID == 0 {
		return false
	}
	pack := sp.findPack(cateID)
	if pack == nil || !pack.Added {
		return false
	}
	sp.syncOwnedOrderFromPacks()
	pack.Added = false
	sp.ownedOrder = slices.DeleteFunc(sp.ownedOrder, func(id int) bool { return id == cateID })
	markStickerPackAddedLocal(cateID, false)
	if sp.selectedPack == cateID {
		sp.selectedPack = stickerPackRecentID
	}
	sp.syncPersonalizedOrder()
	return true
}

func (sp *stickerPanel) movePack(cateID int, delta int) bool {
	sp.syncOwnedOrderFromPacks()
	added := sp.addedPacks()
	ids := make([]int, len(added))
	pos := -1
	for i, p := range added {
		ids[i] = p.ID
		if p.ID == cateID {
			pos = i
		}
	}
	target := pos + delta
	if pos < 0 || target < 0 || target >= len(ids) {
		return false
	}
	ids[pos], ids[target] = ids[target], ids[pos]
	sp.ownedOrder = ids
	// Keep sp.packs order aligned when ownedOrder wasn't set.
	if ia, ib := -1, -1; len(sp.packs) > 0 {
		for idx, p := range sp.packs {
			if p.ID == ids[pos] {
				ia = idx
			} else if p.ID == ids[target] {
				ib = idx
			}
		}
		if ia >= 0 && ib >= 0 {
			sp.packs[ia], sp.packs[ib] = sp.packs[ib], sp.packs[ia]
		}
	}
	sp.syncPersonalizedOrder()
	return true
}

func (sp *stickerPanel) syncPersonalizedOrder() {
	added := sp.addedPacks()
	ids := make([]int, 0, len(added))
	for _, p := range added {
		ids = append(ids, p.ID)
	}
	saveStickerSessionCacheFull(emojiAccountKey(), sp.packs, sp.recommended, nil, ids, sp.personalizedVersion, sp.removedStickerList(), sp.clock())
	if online == nil || online.c == nil || online.ctx == nil || local != nil {
		return
	}
	c := online.c
	parent := online.ctx
	ver := sp.personalizedVersion
	ch := sp.syncCh
	notify := sp.notifyFn
	go func() {
		ctx, stop := context.WithTimeout(parent, 10*time.Second)
		defer stop()
		nextVer, err := updatePersonalizedStickersVersionedCore(ctx, c, ver, ids)
		select {
		case ch <- stickerPersonalizedSyncResult{version: nextVer, err: err}:
			wakeUI()
			if notify != nil {
				notify()
			}
		default:
		}
	}()
}

func (sp *stickerPanel) activeItems(d *deskSheet) ([]stickerMeta, string) {
	if sp == nil {
		return nil, ""
	}
	if d != nil && strings.TrimSpace(d.input) != "" {
		return sp.filteredStickers(sp.search.items), "Kết quả tìm kiếm"
	}
	if sp.selectedPack == stickerPackRecentID {
		rec := sp.filteredStickers(recentStickersForAccount())
		if len(rec) > 0 {
			return rec, "Gần đây"
		}
		if len(sp.recommended) > 0 {
			return sp.filteredStickers(sp.recommended), "Gợi ý cho bạn"
		}
		if added := sp.addedPacks(); len(added) > 0 {
			return sp.filteredStickers(added[0].Stickers), added[0].Name
		}
		return nil, "Gần đây"
	}
	if pack := sp.findPack(sp.selectedPack); pack != nil {
		return sp.filteredStickers(pack.Stickers), pack.Name
	}
	return sp.filteredStickers(sp.recommended), "Gần đây"
}

func (sp *stickerPanel) tryStartHoverPlayer(meta stickerMeta) bool {
	if sp == nil || sp.hoverPlayer != nil {
		return false
	}
	meta = hydrateStickerMetaOnDemand(meta)
	if meta.EffectID > 0 {
		if eff, ok := sp.effects[meta.EffectID]; ok {
			if meta.Item.StickerSprite == "" && eff.SpriteURL != "" {
				meta.Item.StickerSprite = eff.SpriteURL
			}
			if meta.TotalFrames <= 1 && eff.TotalFrames > 1 {
				meta.TotalFrames = eff.TotalFrames
			}
			if meta.DurationMS <= 0 && eff.DurationMS > 0 {
				meta.DurationMS = eff.DurationMS
			}
		} else {
			sp.loadEffectAsync(meta.EffectID)
		}
	}
	sp.hoverPlayer = startStickerVisualPlayer(meta, sp.clock(), sp.notifyFn)
	if sp.hoverPlayer == nil {
		return false
	}
	wakeUI()
	return true
}

func (sp *stickerPanel) startHoverAnimation(idx int, meta stickerMeta) {
	if sp == nil {
		return
	}
	if sp.hoverIndex == idx && sp.hoverPlayer != nil && sp.storeHoverPackID == -1 {
		return
	}
	sp.stopHoverAnimation()
	sp.hoverIndex = idx
	sp.hoverMeta = meta
	sp.tryStartHoverPlayer(meta)
}

func (sp *stickerPanel) startStoreHoverAnimation(packID, idx int, meta stickerMeta) {
	if sp == nil {
		return
	}
	if sp.storeHoverPackID == packID && sp.storeHoverIdx == idx && sp.hoverPlayer != nil {
		return
	}
	sp.stopHoverAnimation()
	sp.storeHoverPackID = packID
	sp.storeHoverIdx = idx
	sp.hoverMeta = meta
	sp.tryStartHoverPlayer(meta)
}

func (sp *stickerPanel) poll(d *deskSheet) bool {
	if sp == nil {
		return false
	}
	now := sp.clock()
	changed := false
	if sp.pendingSearch && !now.Before(sp.searchDue) {
		sp.pendingSearch = false
		q := sp.pendingQuery
		sp.pendingQuery = ""
		if d != nil && strings.TrimSpace(d.input) == q && sp.view == stickerViewMain {
			parent := context.Background()
			if online != nil && online.ctx != nil {
				parent = online.ctx
			}
			sp.search.Start(parent, q)
			changed = true
		}
	}
	if sp.drainAsync() {
		changed = true
	}
	// Auto-start hoverPlayer as soon as an async sprite/WebP arrives (P6B-12).
	if (sp.hoverIndex >= 0 || sp.storeHoverPackID >= 0) && sp.hoverPlayer == nil && sp.hoverMeta.Item.ID > 0 {
		if sp.tryStartHoverPlayer(sp.hoverMeta) {
			changed = true
		}
	}
	if sp.hoverPlayer != nil && sp.hoverPlayer.Advance(now) {
		changed = true
	}
	return changed
}

func (sp *stickerPanel) gridMetrics(p *emojiPanel) (x, y, w, h, gridTop, gridH, leftPad int) {
	x, y, w, h = p.popoverRect()
	footerH := p.stickerBarHeight()
	// Exact Real Zalo PC viewport: 47px tabs + 42px search wrapper (8+26+8) = 89px;
	// NO sticky header bar outside the scroll clip -> 420 - 89 - 40 = 291px viewport!
	gridTop = y + popoverHeaderH + popoverSearchAreaH
	gridH = max(stickerPitch*2, (y+h-footerH)-gridTop)
	gridW := stickerCols*stickerPitchX - (stickerPitchX - stickerCellSize)
	leftPad = max(8, (w-gridW)/2)
	return
}

func (sp *stickerPanel) packCycleOrder() []int {
	added := sp.addedPacks()
	order := make([]int, 0, len(added)+1)
	if sp.hasRecentSection() || len(added) == 0 {
		order = append(order, stickerPackRecentID)
	}
	for _, pk := range added {
		order = append(order, pk.ID)
	}
	return order
}

func (sp *stickerPanel) storeCardHeight(pack stickerPackInfo) int {
	if sp != nil && sp.expandedStorePackID == pack.ID && len(pack.Stickers) > 4 {
		rows := (len(pack.Stickers) + 3) / 4
		return 46 + rows*72 + 12
	}
	return 122
}

func (sp *stickerPanel) scroll(d *deskSheet, p *emojiPanel, delta int) {
	if sp == nil || d == nil {
		return
	}
	x, y, w, h := p.popoverRect()
	if sp.view == stickerViewStore {
		packs := sp.storePacks()
		bodyH := max(60, h-popoverHeaderH-8)
		totalH := 0
		for _, pk := range packs {
			totalH += sp.storeCardHeight(pk)
		}
		sp.storeMaxScrollY = max(0, totalH-bodyH)
		// Smooth ~42px per wheel notch (events.go passes delta = ±3).
		sp.storeScrollY = max(0, min(sp.storeMaxScrollY, sp.storeScrollY+delta*14))
		return
	}
	if sp.view == stickerViewManager {
		const rowH = 60
		added := sp.addedPacks()
		bodyH := max(60, h-popoverHeaderH-8)
		totalH := len(added) * rowH
		sp.managerMaxScrollY = max(0, totalH-bodyH)
		sp.managerScrollY = max(0, min(sp.managerMaxScrollY, sp.managerScrollY+delta*14))
		return
	}
	// Horizontal scroll over bottom pack bar when pointer hovers the footer strip (P6B-07).
	footerH := p.stickerBarHeight()
	if delta != 0 && p != nil && p.hoverX >= x && p.hoverX < x+w && p.hoverY >= y+h-footerH && p.hoverY < y+h {
		step := 1
		if delta < 0 {
			step = -1
		}
		sp.scrollPackBar(step, w)
		return
	}

	// Continuous vertical pixel scroll across Gần đây + ALL owned packs!
	sp.buildVisualModel(d)
	_, _, _, _, _, gridH, _ := sp.gridMetrics(p)
	sp.maxScrollY = max(0, sp.totalListH-gridH)
	if delta != 0 {
		sp.pendingJumpPack = 0
		// Smooth ~42px per wheel notch (events.go passes delta = ±3).
		sp.scrollY = max(0, min(sp.maxScrollY, sp.scrollY+delta*14))
		if strings.TrimSpace(d.input) == "" {
			sp.updateScrollSpy(w)
		}
	} else {
		sp.scrollY = max(0, min(sp.maxScrollY, sp.scrollY))
	}
	d.scroll = sp.scrollY / max(1, stickerPitch)
	if len(sp.flatItems) == 0 {
		d.at = 0
		return
	}
	if d.at >= len(sp.flatItems) {
		d.at = len(sp.flatItems) - 1
	}
}

func (sp *stickerPanel) hover(d *deskSheet, p *emojiPanel, mx, my int) bool {
	if sp == nil || d == nil {
		return false
	}
	prevAt := d.at
	prevBarKind := sp.hoverPackBarKind
	prevBarSlot := sp.hoverPackBarSlot
	prevToolBtn := sp.hoverToolBtn
	prevStoreCard := sp.hoverStoreCardID
	prevStoreAdd := sp.hoverStoreAddID
	prevStorePack := sp.storeHoverPackID
	prevStoreIdx := sp.storeHoverIdx
	prevMgrRow := sp.hoverMgrRow
	prevMgrBtn := sp.hoverMgrBtn

	sp.hoverPackBarKind = packBarHoverNone
	sp.hoverPackBarSlot = -1
	sp.hoverToolBtn = 0
	sp.hoverStoreCardID = -1
	sp.hoverStoreAddID = -1
	sp.hoverMgrRow = -1
	sp.hoverMgrBtn = 0

	l, t, w, h := p.popoverRect()
	x, y := mx-l, my-t
	inside := mx >= 0 && my >= 0 && x >= 0 && x < w && y >= 0 && y < h

	if sp.packBarDragging && mx >= 0 {
		entries := sp.packBarEntries()
		lay := computeStickerPackBarLayoutScrolled(l, t, w, h, p.stickerBarHeight(), entries, sp.packBarScroll)
		deltaSlots := (sp.packBarDragStartX - mx) / max(1, lay.slotW)
		nextOff := max(0, min(lay.maxScroll, sp.packBarDragStartOff+deltaSlots))
		if nextOff != sp.packBarScroll {
			sp.packBarScroll = nextOff
			return true
		}
	}

	if sp.view != stickerViewMain {
		if !inside {
			sp.stopHoverAnimation()
		} else if y < popoverHeaderH {
			sp.stopHoverAnimation()
			switch {
			case x >= w-38:
				sp.hoverToolBtn = 4
			case x < 42:
				sp.hoverToolBtn = 1
			case x < 170:
				sp.hoverToolBtn = 2
			default:
				sp.hoverToolBtn = 3
			}
		} else if sp.view == stickerViewStore {
			bodyTop := t + popoverHeaderH + 4
			bodyH := h - popoverHeaderH - 8
			if my >= bodyTop && my < bodyTop+bodyH {
				packs := sp.storePacks()
				curY := bodyTop - sp.storeScrollY
				hoveredTile := false
				for _, pack := range packs {
					ch := sp.storeCardHeight(pack)
					if my >= curY && my < curY+ch {
						sp.hoverStoreCardID = pack.ID
						inCardY := my - curY
						if inCardY < 42 && x >= w-84 && !pack.Added {
							sp.hoverStoreAddID = pack.ID
						}
						if inCardY >= 44 && len(pack.Stickers) > 0 {
							maxShow := min(4, len(pack.Stickers))
							if sp.expandedStorePackID == pack.ID {
								maxShow = len(pack.Stickers)
							}
							rowRel := (inCardY - 44) / 72
							rowInY := (inCardY - 44) % 72
							if rowRel >= 0 && rowInY < 64 {
								for col := 0; col < 4; col++ {
									tx := 16 + col*82
									if x >= tx && x < tx+64 {
										idx := rowRel*4 + col
										if idx >= 0 && idx < maxShow {
											sp.startStoreHoverAnimation(pack.ID, idx, pack.Stickers[idx])
											hoveredTile = true
										}
										break
									}
								}
							}
						}
						break
					}
					curY += ch
				}
				if !hoveredTile {
					sp.stopHoverAnimation()
				}
			} else {
				sp.stopHoverAnimation()
			}
		} else {
			sp.stopHoverAnimation()
			bodyTop := t + popoverHeaderH + 4
			bodyH := h - popoverHeaderH - 8
			if my >= bodyTop && my < bodyTop+bodyH {
				const rowH = 60
				added := sp.addedPacks()
				idx := (my - bodyTop + sp.managerScrollY) / rowH
				if idx >= 0 && idx < len(added) {
					sp.hoverMgrRow = idx
					switch {
					case x >= w-40 && added[idx].ID != 0:
						sp.hoverMgrBtn = 3
					case x >= w-66 && idx+1 < len(added):
						sp.hoverMgrBtn = 2
					case x >= w-92 && idx > 0:
						sp.hoverMgrBtn = 1
					}
				}
			}
		}
		return prevToolBtn != sp.hoverToolBtn ||
			prevStoreCard != sp.hoverStoreCardID ||
			prevStoreAdd != sp.hoverStoreAddID ||
			prevStorePack != sp.storeHoverPackID ||
			prevStoreIdx != sp.storeHoverIdx ||
			prevMgrRow != sp.hoverMgrRow ||
			prevMgrBtn != sp.hoverMgrBtn
	}

	// Main view hover (continuous sticker grid + collapsible bottom pack bar).
	j := sp.hoverCell(d, p, mx, my)
	d.at = j
	footerH := p.stickerBarHeight()
	if inside && y >= h-footerH {
		entries := sp.packBarEntries()
		lay := computeStickerPackBarLayoutScrolled(l, t, w, h, footerH, entries, sp.packBarScroll)
		sp.packBarScroll = max(0, min(lay.maxScroll, sp.packBarScroll))
		switch {
		case sheetRectContains(lay.storeRect, mx, my):
			sp.hoverPackBarKind = packBarHoverStore
		case lay.showLeft && sheetRectContains(lay.leftRect, mx, my):
			sp.hoverPackBarKind = packBarHoverLeft
		case lay.showRight && sheetRectContains(lay.rightRect, mx, my):
			sp.hoverPackBarKind = packBarHoverRight
		case mx >= lay.stripX && mx < lay.stripX+lay.stripW:
			curX := lay.stripX
			for i := sp.packBarScroll; i < len(entries); i++ {
				ew := entries[i].width
				if curX >= lay.stripX+lay.stripW {
					break
				}
				if mx >= curX && mx < min(curX+ew, lay.stripX+lay.stripW) {
					switch entries[i].kind {
					case packBarItemRecent:
						sp.hoverPackBarKind = packBarHoverRecent
					case packBarItemGear:
						sp.hoverPackBarKind = packBarHoverManager
					default:
						sp.hoverPackBarKind = packBarHoverPack
						sp.hoverPackBarSlot = i
					}
					break
				}
				curX += ew
			}
		}
	}

	return prevAt != d.at ||
		prevBarKind != sp.hoverPackBarKind ||
		prevBarSlot != sp.hoverPackBarSlot
}

func (sp *stickerPanel) hoverCell(d *deskSheet, p *emojiPanel, mx, my int) int {
	if sp == nil || d == nil || sp.view != stickerViewMain {
		sp.stopHoverAnimation()
		return -1
	}
	sp.buildVisualModel(d)
	x, _, _, _, gridTop, gridH, leftPad := sp.gridMetrics(p)
	if my < gridTop || my >= gridTop+gridH {
		sp.stopHoverAnimation()
		return -1
	}
	rx := mx - (x + leftPad)
	if rx < 0 || rx >= stickerCols*stickerPitchX || rx%stickerPitchX >= stickerCellSize {
		sp.stopHoverAnimation()
		return -1
	}
	col := rx / stickerPitchX
	contentY := (my - gridTop) + sp.scrollY
	rowPadY := (stickerPitch - stickerCellSize) / 2
	for _, row := range sp.visualRows {
		if contentY < row.y || contentY >= row.y+row.h {
			continue
		}
		if row.kind != stickerRowGrid {
			sp.stopHoverAnimation()
			return -1
		}
		inRowY := contentY - row.y
		if inRowY < rowPadY || inRowY >= rowPadY+stickerCellSize || col >= len(row.items) {
			sp.stopHoverAnimation()
			return -1
		}
		j := row.base + col
		if j < 0 || j >= len(sp.flatItems) {
			sp.stopHoverAnimation()
			return -1
		}
		sp.startHoverAnimation(j, row.items[col])
		return j
	}
	sp.stopHoverAnimation()
	return -1
}

func (sp *stickerPanel) draw(d *deskSheet, p *emojiPanel) {
	if sp == nil || d == nil {
		return
	}
	sp.drainAsync()
	// Auto-start hoverPlayer as soon as sprite/WebP arrives (P6B-12).
	if (sp.hoverIndex >= 0 || sp.storeHoverPackID >= 0) && sp.hoverPlayer == nil && sp.hoverMeta.Item.ID > 0 {
		sp.tryStartHoverPlayer(sp.hoverMeta)
	}
	if sp.hoverPlayer != nil {
		sp.hoverPlayer.Advance(sp.clock())
	}
	if sp.view != stickerViewMain {
		sp.drawToolView(d, p)
		return
	}

	x, y, w, h, gridTop, gridH, leftPad := sp.gridMetrics(p)
	footerH := p.stickerBarHeight()
	c := theme
	sp.scroll(d, p, 0)
	// Reconcile hoverIndex if earlier packs finished loading and shifted flatItems indices.
	if sp.hoverIndex >= 0 && sp.storeHoverPackID == -1 && sp.hoverMeta.Item.ID > 0 {
		if sp.hoverIndex >= len(sp.flatItems) || sp.flatItems[sp.hoverIndex].Item.ID != sp.hoverMeta.Item.ID {
			found := -1
			for i, it := range sp.flatItems {
				if it.Item.ID == sp.hoverMeta.Item.ID && it.cateID() == sp.hoverMeta.cateID() {
					found = i
					break
				}
			}
			sp.hoverIndex = found
			if found < 0 {
				sp.stopHoverAnimation()
			}
		}
	}
	drawMediaDockChrome(p, x, y, w, h, popoverTabSticker)

	searching := strings.TrimSpace(d.input) != ""
	drawMediaDockSearch(p, d, x, y, w, d.hint, searching && (sp.pendingSearch || sp.search.state == stickerSearchLoading))

	// Continuous virtualized vertical scroll viewport (291px undocked):
	// clean inline 24px 14px/500 pack headers (NO sticky header, NO fabricated "16 sticker" count!).
	sp.storeBannerRect = rect{}
	clipPush(x+4, gridTop, w-8, gridH)
	rowPadY := (stickerPitch - stickerCellSize) / 2
	for _, row := range sp.visualRows {
		rowTop := gridTop + row.y - sp.scrollY
		if rowTop+row.h <= gridTop {
			continue
		}
		if rowTop >= gridTop+gridH {
			// Lazily preload one lookahead pack just below viewport if still unhydrated.
			if row.kind == stickerRowLoading && row.cateID > 0 {
				sp.enqueueStorePreview(row.cateID)
			}
			break
		}
		switch row.kind {
		case stickerRowHeader:
			// Exact Real Zalo PC .sticker-selector__content__name: 24px height, 14px/500, name ONLY.
			str(x+16, rowTop+stickerSectionRowH/2, pcFontBody, trim(row.title, w-32, pcFontBody, 1), c.fg, 1)
			if row.cateID > 0 {
				if pk := sp.findPack(row.cateID); pk != nil && sp.packNeedsFullLoad(*pk) {
					sp.enqueueStorePreview(pk.ID)
				}
			}
		case stickerRowGrid:
			for col, item := range row.items {
				flatIdx := row.base + col
				xx := x + leftPad + col*stickerPitchX
				yy := rowTop + rowPadY
				if flatIdx == d.at || (flatIdx == sp.hoverIndex && sp.storeHoverPackID == -1) {
					box(xx, yy, stickerCellSize, stickerCellSize, 5, c.hover)
				}
				var player *stickerSpritePlayer
				if flatIdx == sp.hoverIndex && sp.storeHoverPackID == -1 && sp.hoverPlayer != nil && item.Item.ID == sp.hoverMeta.Item.ID {
					player = sp.hoverPlayer
				}
				drawStickerVisual(item, player, xx+(stickerCellSize-stickerTileSize)/2, yy+(stickerCellSize-stickerTileSize)/2, stickerTileSize, sp.notifyFn)
			}
		case stickerRowLoading:
			if row.cateID > 0 {
				sp.enqueueStorePreview(row.cateID)
			}
			if row.cateID > 0 && sp.previewExhausted(row.cateID) {
				center(x+w/2, rowTop+row.h/2, 12, "Không tải được nhãn dán", c.sub, 0)
			} else {
				center(x+w/2, rowTop+row.h/2, 12, "Đang tải nhãn dán…", c.sub, 0)
			}
		case stickerRowBanner:
			bx, by, bw, bh := x+16, rowTop+8, w-32, 34
			sp.storeBannerRect = rr(bx, by, bw, bh)
			box(bx, by, bw, bh, 6, c.btnTonal)
			center(bx+bw/2, by+bh/2, pcFontFootnote, "Tải thêm sticker từ Sticker Store", c.btnTonalFG, 1)
		}
	}
	clipPop()

	if len(sp.flatItems) == 0 && len(sp.visualRows) == 0 {
		msg := "Chưa có nhãn dán"
		col := c.sub
		switch {
		case searching && (sp.pendingSearch || sp.search.state == stickerSearchLoading):
			msg = "Đang tìm nhãn dán…"
		case searching && sp.search.state == stickerSearchError:
			msg = sp.search.errMsg
			col = c.err
		case searching:
			msg = "Không tìm thấy kết quả"
		case sp.loadingCat || sp.loadingPack:
			msg = "Đang tải nhãn dán…"
		case sp.statusMsg != "":
			msg = sp.statusMsg
			col = c.err
		}
		center(x+w/2, gridTop+gridH/2, 13, msg, col, 0)
	}

	if sp.maxScrollY > 0 {
		drawScrollbar(x+w-6, gridTop+2, gridH-4, sp.totalListH, gridH, sp.scrollY)
	}

	// Exact Real Zalo PC bottom pack bar (.sticker-selector__menu: 40px undocked / 56px docked):
	// [< (collapses 0px at start)] [Clock 42px, 44px packs (clean, NO dark-mode white box), trailing Gear 38px] [> (collapses 0px at end)] | [+]
	entries := sp.packBarEntries()
	lay := computeStickerPackBarLayoutScrolled(x, y, w, h, footerH, entries, sp.packBarScroll)
	sp.packBarScroll = max(0, min(lay.maxScroll, sp.packBarScroll))
	fill(x, lay.barY, w, 1, c.line)
	barCY := lay.barY + footerH/2

	// Far-left '<' chevron (left of Clock, collapsed to 0px when at start).
	if lay.showLeft {
		lInk := c.sub
		if sp.hoverPackBarKind == packBarHoverLeft {
			box(int(lay.leftRect.X)+1, lay.barY+6, int(lay.leftRect.W)-2, footerH-12, 4, c.hover)
			lInk = c.fg
		}
		ico("chevron-left", int(lay.leftRect.X)+int(lay.leftRect.W)/2, barCY, 18, lInk)
	}

	// Horizontally clipped scrollable strip: [Clock 42px?, 44px owned pack icons..., trailing Gear 38px].
	const iconDim = 30
	clipPush(lay.stripX, lay.barY, lay.stripW, footerH)
	curX := lay.stripX
	for i := sp.packBarScroll; i < len(entries); i++ {
		if curX >= lay.stripX+lay.stripW {
			break
		}
		ent := entries[i]
		switch ent.kind {
		case packBarItemRecent:
			recActive := !searching && sp.selectedPack == stickerPackRecentID
			recInk := c.sub
			if recActive {
				recInk = c.accent
				fill(curX+5, y+h-pcTabIndicatorH, ent.width-10, pcTabIndicatorH, c.borderFocus)
			} else if sp.hoverPackBarKind == packBarHoverRecent {
				fill(curX+5, y+h-pcTabIndicatorH, ent.width-10, pcTabIndicatorH, c.border)
				recInk = c.fg
			}
			ico("emoji_-1", curX+ent.width/2, barCY, 18, recInk)

		case packBarItemPack:
			pack := ent.pack
			active := !searching && sp.selectedPack == pack.ID
			hovered := sp.hoverPackBarKind == packBarHoverPack && sp.hoverPackBarSlot == i
			if active {
				fill(curX+6, y+h-pcTabIndicatorH, ent.width-12, pcTabIndicatorH, c.borderFocus)
			} else if hovered {
				fill(curX+6, y+h-pcTabIndicatorH, ent.width-12, pcTabIndicatorH, c.border)
			}
			drawnIcon := false
			if pack.IconURL != "" {
				if t := stickerMedia.texture(pack.IconURL, sp.notifyFn); t != nil {
					ix := curX + (ent.width-iconDim)/2
					iy := barCY - iconDim/2
					// Clean transparent pack icon with ZERO white/milky backing box in Dark Mode!
					if t.srcNRGBA != nil {
						iconImg := trimTransparentMarginsNRGBA(t.srcNRGBA)
						ib := iconImg.Bounds()
						iw, ih := ib.Dx(), ib.Dy()
						if iw*10 > ih*18 || ih*10 > iw*18 {
							drawRoundedNRGBA("sticker-pack-icon:"+pack.IconURL, iconImg, ix, iy, iconDim, iconDim, 5, 5, 5, 5, true)
						} else {
							dst := stickerContainRect(ix, iy, iconDim, iconDim, iw, ih)
							drawRoundedNRGBA("sticker-pack-icon:"+pack.IconURL, iconImg, int(dst.X), int(dst.Y), int(dst.W), int(dst.H), 5, 5, 5, 5, false)
						}
						drawnIcon = true
					} else {
						dst := stickerContainRect(ix, iy, iconDim, iconDim, t.w, t.h)
						check(api.SetTextureColorMod(t.id, 255, 255, 255))
						check(api.RenderCopy(renderer, t.id, &t.src, &dst))
						drawnIcon = true
					}
				}
			}
			if !drawnIcon {
				ink := c.sub
				if active {
					ink = c.accent
				} else if hovered {
					ink = c.fg
				}
				ico("Sticker_24_Line", curX+ent.width/2, barCY, 18, ink)
			}

		case packBarItemGear:
			gearInk := c.sub
			if sp.hoverPackBarKind == packBarHoverManager {
				box(curX+4, lay.barY+5, ent.width-8, footerH-10, 5, c.hover)
				gearInk = c.fg
			}
			ico("tab-icon-setting", curX+ent.width/2, barCY, 18, gearInk)
		}
		curX += ent.width
	}
	clipPop()

	// Right '>' chevron (collapsed to 0px when scrolled to end).
	if lay.showRight {
		rInk := c.sub
		if sp.hoverPackBarKind == packBarHoverRight {
			box(int(lay.rightRect.X)+1, lay.barY+6, int(lay.rightRect.W)-2, footerH-12, 4, c.hover)
			rInk = c.fg
		}
		ico("chevron-right", int(lay.rightRect.X)+int(lay.rightRect.W)/2, barCY, 18, rInk)
	}

	// Thin vertical divider + Store '+' button (+ numeric red hotCount badge if > 0).
	fill(int(lay.storeRect.X), lay.barY+8, 1, footerH-16, c.line)
	storeInk := c.sub
	if sp.hoverPackBarKind == packBarHoverStore {
		box(int(lay.storeRect.X)+3, lay.barY+5, int(lay.storeRect.W)-6, footerH-10, 5, c.hover)
		storeInk = c.accent
	}
	ico("add", int(lay.storeRect.X)+int(lay.storeRect.W)/2, barCY, 18, storeInk)
	if hot := sp.hotStoreCount(); hot > 0 {
		label := strconv.Itoa(hot)
		bw := 13
		if hot > 9 {
			label = "9+"
			bw = 18
		}
		bx := int(lay.storeRect.X) + int(lay.storeRect.W) - bw - 3
		by := lay.barY + 5
		box(bx, by, bw, 13, 6, c.badgeRed)
		center(bx+bw/2, by+6, 10, label, white, 1)
	}
}

func (sp *stickerPanel) drawToolView(d *deskSheet, p *emojiPanel) {
	x, y, w, h := p.popoverRect()
	c := theme
	drawOverlayShadow(x, y, w, h, cardR)
	box(x-1, y-1, w+2, h+2, cardR+1, c.border)
	box(x, y, w, h, cardR, c.bg)

	// Exact Zalo PC renderStickerTool header: < | STICKER STORE | Quản lý Sticker | Expand
	if sp.hoverToolBtn == 1 {
		box(x+6, y+(popoverHeaderH-28)/2, 28, 28, 14, c.hover)
	}
	ico("caret-left", x+20, y+popoverHeaderH/2, 14, c.fg)
	storeCol, mgrCol := c.tabText, c.tabText
	if sp.view == stickerViewStore {
		storeCol = c.accent
		fill(x+44, y+popoverHeaderH-pcTabIndicatorH, 118, pcTabIndicatorH, c.borderFocus)
	} else {
		mgrCol = c.accent
		fill(x+176, y+popoverHeaderH-pcTabIndicatorH, 122, pcTabIndicatorH, c.borderFocus)
	}
	if sp.hoverToolBtn == 2 && sp.view != stickerViewStore {
		storeCol = c.fg
	}
	if sp.hoverToolBtn == 3 && sp.view != stickerViewManager {
		mgrCol = c.fg
	}
	center(x+103, y+popoverHeaderH/2, pcFontSmall, "STICKER STORE", storeCol, 1)
	center(x+237, y+popoverHeaderH/2, pcFontSmall, "Quản lý Sticker", mgrCol, 1)
	expX, expY := x+w-34, y+(popoverHeaderH-28)/2
	expCol := c.sub
	if sp.hoverToolBtn == 4 {
		box(expX, expY, 28, 28, 14, c.hover)
		expCol = c.fg
	}
	expIcon := "icon-expand"
	if p != nil && p.docked {
		expIcon = "icon-collapse"
	}
	ico(expIcon, expX+14, expY+14, 16, expCol)
	fill(x, y+popoverHeaderH-1, w, 1, c.line)

	bodyTop := y + popoverHeaderH + 4
	bodyH := max(60, h-popoverHeaderH-8)
	clipPush(x+4, bodyTop, w-8, bodyH)

	if sp.view == stickerViewStore {
		packs := sp.storePacks()
		sp.scroll(d, p, 0)
		curY := bodyTop - sp.storeScrollY
		lookahead := 0
		for _, pack := range packs {
			ch := sp.storeCardHeight(pack)
			if curY+ch < bodyTop {
				curY += ch
				continue
			}
			if curY > bodyTop+bodyH {
				// Queue up to 2 lookahead packs just below viewport for smooth scrolling.
				if lookahead < 2 && len(pack.Stickers) == 0 {
					sp.enqueueStorePreview(pack.ID)
					lookahead++
				}
				break
			}
			// Trigger bounded 4-worker lazy preview fetch for every visible Store card (P6B-08).
			if len(pack.Stickers) == 0 {
				sp.enqueueStorePreview(pack.ID)
			}
			if sp.hoverStoreCardID == pack.ID {
				box(x+6, curY+2, w-16, ch-6, 6, c.surfaceOverlay)
			}
			nameX := x + 14
			maxNameW := w - 110
			if pack.Status == 1 || pack.Status == 2 {
				box(nameX, curY+8, 34, 15, 3, c.badgeRed)
				center(nameX+17, curY+15, 10, "NEW", white, 1)
				nameX += 40
				maxNameW -= 40
			}
			str(nameX, curY+15, pcFontBody, trim(pack.Name, max(40, maxNameW), pcFontBody, 1), c.fg, 1)
			count := pack.TotalImage
			if count == 0 {
				count = len(pack.Stickers)
			}
			subStr := fmt.Sprintf("%d sticker", count)
			if sp.expandedStorePackID == pack.ID {
				subStr += " · Thu gọn"
			}
			str(x+14, curY+32, pcFontFootnote, subStr, c.sub, 0)
			if pack.Added {
				box(x+w-42, curY+12, 24, 24, 12, c.success)
				ico("check", x+w-30, curY+24, 13, c.onColor)
			} else {
				btnBG := c.btnTonal
				if sp.hoverStoreAddID == pack.ID {
					btnBG = c.btnTonalHover
				}
				box(x+w-80, curY+10, 64, 26, 4, btnBG)
				center(x+w-48, curY+23, pcFontFootnote, "Tải về", c.btnTonalFG, 1)
			}

			// Render 4 real stickers (or ALL stickers when expanded inline) with hover animation!
			if len(pack.Stickers) > 0 {
				maxShow := min(4, len(pack.Stickers))
				if sp.expandedStorePackID == pack.ID {
					maxShow = len(pack.Stickers)
				}
				for j := 0; j < maxShow; j++ {
					tx := x + 16 + (j%4)*82
					ty := curY + 44 + (j/4)*72
					var pl *stickerSpritePlayer
					if sp.storeHoverPackID == pack.ID && sp.storeHoverIdx == j {
						box(tx-2, ty-2, 68, 68, 8, c.hover)
						pl = sp.hoverPlayer
					}
					drawStickerVisual(pack.Stickers[j], pl, tx, ty, 64, sp.notifyFn)
				}
			} else {
				for j := 0; j < 4; j++ {
					box(x+16+j*82, curY+46, 62, 62, 8, c.field)
					ico("Sticker_24_Line", x+47+j*82, curY+77, 20, c.sub)
				}
			}
			fill(x+12, curY+ch-2, w-24, 1, c.lightLine)
			curY += ch
		}
		if len(packs) == 0 {
			center(x+w/2, bodyTop+bodyH/2, 13, "Chưa có bộ nhãn dán", c.sub, 0)
		}
		if sp.storeMaxScrollY > 0 {
			drawScrollbar(x+w-6, bodyTop+2, bodyH-4, bodyH+sp.storeMaxScrollY, bodyH, sp.storeScrollY)
		}
	} else {
		const rowH = 60
		added := sp.addedPacks()
		sp.scroll(d, p, 0)
		for i, pack := range added {
			ry := bodyTop + i*rowH - sp.managerScrollY
			if ry+rowH < bodyTop {
				continue
			}
			if ry > bodyTop+bodyH {
				break
			}
			if sp.hoverMgrRow == i {
				box(x+6, ry+2, w-16, rowH-4, 6, c.hover)
			}
			// Drag handle grip
			ico("icon-outline-menu", x+16, ry+30, 14, c.soft)
			if pack.IconURL != "" {
				if t := stickerMedia.texture(pack.IconURL, sp.notifyFn); t != nil {
					dst := stickerContainRect(x+28, ry+10, 40, 40, t.w, t.h)
					check(api.SetTextureColorMod(t.id, 255, 255, 255))
					check(api.RenderCopy(renderer, t.id, &t.src, &dst))
				} else {
					box(x+28, ry+10, 40, 40, 6, c.field)
					ico("Sticker_24_Line", x+48, ry+30, 18, c.sub)
				}
			} else {
				box(x+28, ry+10, 40, 40, 6, c.field)
				ico("Sticker_24_Line", x+48, ry+30, 18, c.sub)
			}
			str(x+76, ry+22, 14, trim(pack.Name, w-170, 14, 1), c.fg, 1)
			count := pack.TotalImage
			if count == 0 {
				count = len(pack.Stickers)
			}
			str(x+76, ry+41, 12, fmt.Sprintf("%d sticker", count), c.sub, 0)
			// Up/Down reorder + Remove trash (built-in pack 0 protected from deletion)
			if i > 0 {
				uCol := c.sub
				if sp.hoverMgrRow == i && sp.hoverMgrBtn == 1 {
					box(x+w-90, ry+18, 22, 24, 4, c.tileHover)
					uCol = c.fg
				}
				ico("caret-up", x+w-79, ry+30, 11, uCol)
			}
			if i+1 < len(added) {
				dCol := c.sub
				if sp.hoverMgrRow == i && sp.hoverMgrBtn == 2 {
					box(x+w-66, ry+18, 22, 24, 4, c.tileHover)
					dCol = c.fg
				}
				ico("caret-down", x+w-55, ry+30, 11, dCol)
			}
			if pack.ID != 0 {
				if sp.hoverMgrRow == i && sp.hoverMgrBtn == 3 {
					box(x+w-39, ry+18, 24, 24, 4, c.btnDangerTonal)
				}
				ico("outline-trash", x+w-27, ry+30, 17, c.err)
			}
			fill(x+12, ry+rowH-1, w-24, 1, c.lightLine)
		}
		if len(added) == 0 {
			center(x+w/2, bodyTop+bodyH/2, 13, "Chưa có bộ nhãn dán đã tải", c.sub, 0)
		}
		if sp.managerMaxScrollY > 0 {
			drawScrollbar(x+w-6, bodyTop+2, bodyH-4, bodyH+sp.managerMaxScrollY, bodyH, sp.managerScrollY)
		}
	}
	clipPop()
}

func (sp *stickerPanel) click(d *deskSheet, p *emojiPanel, mx, my int, right bool) {
	if sp == nil || d == nil {
		return
	}
	l, t, w, h := p.popoverRect()
	x, y := mx-l, my-t

	if sp.view != stickerViewMain {
		if right {
			return
		}
		if y < popoverHeaderH {
			switch {
			case x >= w-38:
				if p != nil {
					p.docked = !p.docked
				}
			case x < 42:
				sp.view = stickerViewMain
				sp.stopHoverAnimation()
				d.scroll = 0
			case x < 170:
				sp.view = stickerViewStore
				sp.stopHoverAnimation()
			default:
				sp.view = stickerViewManager
				sp.stopHoverAnimation()
			}
			return
		}
		bodyTop := popoverHeaderH + 4
		bodyY := y - bodyTop
		if bodyY < 0 {
			return
		}
		if sp.view == stickerViewStore {
			packs := sp.storePacks()
			curY := -sp.storeScrollY
			for _, pack := range packs {
				ch := sp.storeCardHeight(pack)
				if bodyY >= curY && bodyY < curY+ch {
					inCardY := bodyY - curY
					// Download button ("Tải về") adds in-place without kicking user out of Store.
					if inCardY < 42 && x >= w-84 {
						if !pack.Added {
							sp.addPack(pack.ID)
							notice("Đã tải bộ nhãn dán \"" + pack.Name + "\"")
						}
						return
					}
					// Click strictly inside one of the preview/expanded 64x64 sticker tiles sends it!
					if inCardY >= 44 && len(pack.Stickers) > 0 {
						maxShow := min(4, len(pack.Stickers))
						if sp.expandedStorePackID == pack.ID {
							maxShow = len(pack.Stickers)
						}
						rowRel := (inCardY - 44) / 72
						rowInY := (inCardY - 44) % 72
						if rowRel >= 0 && rowInY < 64 {
							for col := 0; col < 4; col++ {
								tx := 16 + col*82
								if x >= tx && x < tx+64 {
									idx := rowRel*4 + col
									if idx >= 0 && idx < maxShow {
										sp.sendFromPicker(pack.Stickers[idx])
										return
									}
								}
							}
						}
					}
					// Click card header/body toggles inline expand (upstream focusCatId)!
					if sp.expandedStorePackID == pack.ID {
						sp.expandedStorePackID = -1
					} else {
						sp.expandedStorePackID = pack.ID
						if len(pack.Stickers) == 0 {
							sp.enqueueStorePreview(pack.ID)
						}
					}
					return
				}
				curY += ch
			}
			return
		}
		// Manager view
		const rowH = 60
		added := sp.addedPacks()
		idx := (bodyY + sp.managerScrollY) / rowH
		if idx < 0 || idx >= len(added) {
			return
		}
		pack := added[idx]
		switch {
		case x >= w-40:
			if pack.ID == 0 {
				return
			}
			packID, packName := pack.ID, pack.Name
			confirm("Xóa bộ sticker", fmt.Sprintf("Bạn có muốn xóa bộ nhãn dán \"%s\"?", packName), func() {
				if sp.removePack(packID) {
					notice("Đã xóa bộ nhãn dán \"" + packName + "\"")
				}
			})
		case x >= w-66 && idx+1 < len(added):
			sp.movePack(pack.ID, 1)
		case x >= w-92 && idx > 0:
			sp.movePack(pack.ID, -1)
		default:
			sp.selectPack(pack.ID)
			d.scroll = 0
		}
		return
	}

	// Main sticker view clicks
	if !right && sheetRectContains(sp.storeBannerRect, mx, my) {
		sp.view = stickerViewStore
		sp.storeScrollY = 0
		sp.stopHoverAnimation()
		return
	}
	if j := sp.hoverCell(d, p, mx, my); j >= 0 {
		if p != nil {
			p.searchFocused = false
		}
		if j < len(sp.flatItems) {
			if right {
				if sp.hoverPlayer != nil && sp.hoverPlayer.playing {
					sp.hoverPlayer.Pause()
				} else {
					sp.startHoverAnimation(j, sp.flatItems[j])
				}
				return
			}
			sp.sendFromPicker(sp.flatItems[j])
		}
		return
	}
	if right {
		return
	}

	// Bottom pack bar clicks: [<] [Clock?, 44px owned packs..., trailing Gear] [>] | [+]
	footerH := p.stickerBarHeight()
	if y >= h-footerH {
		entries := sp.packBarEntries()
		lay := computeStickerPackBarLayoutScrolled(l, t, w, h, footerH, entries, sp.packBarScroll)
		sp.packBarScroll = max(0, min(lay.maxScroll, sp.packBarScroll))
		switch {
		case sheetRectContains(lay.storeRect, mx, my):
			sp.view = stickerViewStore
			sp.storeScrollY = 0
			sp.stopHoverAnimation()
		case lay.showLeft && sheetRectContains(lay.leftRect, mx, my):
			sp.scrollPackBar(-max(1, lay.maxVisible-1), w)
		case lay.showRight && sheetRectContains(lay.rightRect, mx, my):
			sp.scrollPackBar(max(1, lay.maxVisible-1), w)
		case mx >= lay.stripX && mx < lay.stripX+lay.stripW:
			curX := lay.stripX
			for i := sp.packBarScroll; i < len(entries); i++ {
				ew := entries[i].width
				if curX >= lay.stripX+lay.stripW {
					break
				}
				if mx >= curX && mx < min(curX+ew, lay.stripX+lay.stripW) {
					switch entries[i].kind {
					case packBarItemRecent:
						d.input = ""
						d.entry = draftEditor{}
						d.entryOffset = 0
						sp.cancelSearch()
						sp.selectPack(stickerPackRecentID)
						sp.scroll(d, p, 0)
					case packBarItemGear:
						sp.view = stickerViewManager
						sp.managerScrollY = 0
						sp.stopHoverAnimation()
					default:
						d.input = ""
						d.entry = draftEditor{}
						d.entryOffset = 0
						sp.cancelSearch()
						sp.selectPack(entries[i].cateID)
						sp.scroll(d, p, 0)
					}
					break
				}
				curX += ew
			}
		}
	}
}

func (sp *stickerPanel) key(d *deskSheet, p *emojiPanel, k int, ctrl bool) bool {
	return sp.keyMods(d, p, k, ctrl, false)
}

func (sp *stickerPanel) keyMods(d *deskSheet, p *emojiPanel, k int, ctrl, shift bool) bool {
	if sp == nil || d == nil {
		return false
	}
	if k == 27 && d.hint != "" && d.entry.composing() {
		d.entry.cancelComposition()
		return true
	}
	if sp.view != stickerViewMain {
		switch k {
		case 27:
			sp.view = stickerViewMain
			sp.stopHoverAnimation()
			return true
		case keyUpArrow:
			sp.scroll(d, p, -3)
			return true
		case keyDownArrow:
			sp.scroll(d, p, 3)
			return true
		}
		return true
	}

	sp.buildVisualModel(d)
	// When search input is focused, allow Left/Right/Home/End/Ctrl+A/C/V/Backspace to edit search!
	if p != nil && p.searchFocused {
		switch k {
		case 27:
			d.close(false)
			focus = "draft"
			return true
		case 13:
			if strings.TrimSpace(d.input) != "" && sp.pendingSearch {
				sp.searchNow(d)
				return true
			}
			if len(sp.flatItems) > 0 {
				idx := max(0, min(d.at, len(sp.flatItems)-1))
				sp.sendFromPicker(sp.flatItems[idx])
			}
			return true
		case 9:
			order := sp.packCycleOrder()
			if len(order) > 0 {
				cur := slices.Index(order, sp.selectedPack)
				next := order[(cur+1)%len(order)]
				d.input = ""
				d.entry = draftEditor{}
				d.entryOffset = 0
				sp.cancelSearch()
				sp.selectPack(next)
				sp.scroll(d, p, 0)
			}
			return true
		case keyDownArrow:
			if len(sp.flatItems) > 0 {
				p.searchFocused = false
				if d.at < 0 {
					d.at = 0
				}
				return true
			}
		case keyLeft, keyRight, keyHome, keyEnd:
			return false
		default:
			return false
		}
	}

	switch k {
	case 27:
		d.close(false)
		focus = "draft"
		return true
	case 13:
		if d.at >= 0 && d.at < len(sp.flatItems) {
			sp.sendFromPicker(sp.flatItems[d.at])
		}
		return true
	case 9:
		order := sp.packCycleOrder()
		if len(order) > 0 {
			cur := slices.Index(order, sp.selectedPack)
			next := order[(cur+1)%len(order)]
			d.input = ""
			d.entry = draftEditor{}
			d.entryOffset = 0
			sp.cancelSearch()
			sp.selectPack(next)
			sp.scroll(d, p, 0)
		}
		return true
	case keyLeft:
		d.at--
	case keyRight:
		d.at++
	case keyUpArrow:
		if d.at < stickerCols && p != nil {
			p.searchFocused = true
			return true
		}
		d.at -= stickerCols
	case keyDownArrow:
		d.at += stickerCols
	case keyHome:
		d.at = 0
	case keyEnd:
		d.at = len(sp.flatItems) - 1
	default:
		return false
	}
	if len(sp.flatItems) == 0 {
		d.at, d.scroll, sp.scrollY = 0, 0, 0
		return true
	}
	d.at = max(0, min(d.at, len(sp.flatItems)-1))
	_, _, w, _, _, gridH, _ := sp.gridMetrics(p)
	sp.maxScrollY = max(0, sp.totalListH-gridH)
	for _, row := range sp.visualRows {
		if row.kind == stickerRowGrid && d.at >= row.base && d.at < row.base+len(row.items) {
			if row.y < sp.scrollY {
				sp.scrollY = max(0, row.y-stickerSectionRowH)
			} else if row.y+row.h > sp.scrollY+gridH {
				sp.scrollY = min(sp.maxScrollY, row.y+row.h-gridH)
			}
			if strings.TrimSpace(d.input) == "" {
				sp.updateScrollSpy(w)
			}
			break
		}
	}
	d.scroll = sp.scrollY / max(1, stickerPitch)
	return true
}

func (sp *stickerPanel) sendFromPicker(meta stickerMeta) bool {
	idx := resolveMediaDockThread(sp.threadID, sp.thread)
	return sendStickerFromThread(idx, meta)
}

func sendStickerFromThread(i int, meta stickerMeta) bool {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return false
	}
	meta = hydrateStickerMetaOnDemand(meta)
	item := meta.canonicalItem()
	if item.ID <= 0 {
		return false
	}
	recordRecentSticker(meta)
	cacheStickerDetailMeta(meta)
	if local != nil {
		label := "[Sticker]"
		if item.Text != "" {
			label = "[Sticker] " + item.Text
		}
		if postSampleExtra(i, label) {
			dismissSheet()
			focus = "draft"
			return true
		}
		return false
	}
	if online == nil {
		return false
	}
	r := groups.rows[i]
	if online.submit(operation{action: "sticker", id: r.ID, direct: r.Direct, sticker: item, text: "[Sticker]"}) {
		dismissSheet()
		focus = "draft"
		return true
	}
	return false
}

func stickerPicker(i int, query string) {
	if sheet != nil && sheet.emojis != nil && query == "" {
		if sheet.emojis.mode == popoverTabSticker {
			sheet.close(false)
			focus = "draft"
			return
		}
		sheet.emojis.switchMode(sheet, popoverTabSticker)
		return
	}
	if query == "" && consumeRecentMediaDockDismiss("sticker") {
		return
	}
	openUnifiedPopover(popoverTabSticker, i, true, query)
}

// --- Sticker Pack Preview Drawer (P6A-09) ---

var (
	addedStickerPacksMu sync.Mutex
	addedStickerPacks   = map[int]bool{}
)

func isStickerPackAddedLocal(packID int) bool {
	if packID <= 0 {
		return false
	}
	addedStickerPacksMu.Lock()
	v, ok := addedStickerPacks[packID]
	addedStickerPacksMu.Unlock()
	if ok {
		return v
	}
	for _, p := range ensureSampleStickerPacks() {
		if p.ID == packID {
			return p.Added
		}
	}
	return false
}

func markStickerPackAddedLocal(packID int, added bool) {
	if packID <= 0 {
		return
	}
	addedStickerPacksMu.Lock()
	addedStickerPacks[packID] = added
	addedStickerPacksMu.Unlock()
}

type stickerPackPreviewLoadRes struct {
	pack  stickerPackInfo
	added bool
	err   error
}

type stickerPackPreviewAddRes struct {
	packID int
	err    error
}

type stickerPackPreviewPanel struct {
	thread      int
	packID      int
	stickerID   int
	pack        stickerPackInfo
	fallback    stickerMeta
	loading     bool
	adding      bool
	added       bool
	errMsg      string
	scrollRow   int
	hoverIdx    int
	hoverPlayer *stickerSpritePlayer
	loadCh      chan stickerPackPreviewLoadRes
	addCh       chan stickerPackPreviewAddRes
	cancel      context.CancelFunc
}

func openStickerPackPreview(m inbox.Message, c inbox.Card) {
	sc := c.Sticker
	var packID, stickerID int
	var fb stickerMeta
	if sc != nil {
		packID, _ = strconv.Atoi(sc.PackID.String())
		if packID <= 0 {
			packID, _ = strconv.Atoi(sc.CateID.String())
		}
		stickerID, _ = strconv.Atoi(sc.StickerID.String())
		fb = stickerMetaFromCard(sc)
	}
	d := newSheet("Bộ nhãn dán", nil)
	p := newStickerPackPreviewPanel(selected, packID, stickerID, fb)
	d.panel = p
	d.title = p.pack.Name
}

func newStickerPackPreviewPanel(thread, packID, stickerID int, fallback stickerMeta) *stickerPackPreviewPanel {
	p := &stickerPackPreviewPanel{
		thread:    thread,
		packID:    packID,
		stickerID: stickerID,
		fallback:  fallback,
		hoverIdx:  -1,
		loadCh:    make(chan stickerPackPreviewLoadRes, 1),
		addCh:     make(chan stickerPackPreviewAddRes, 1),
	}
	if packID > 0 {
		p.pack = stickerPackInfo{
			ID:   packID,
			Name: fmt.Sprintf("Bộ nhãn dán #%d", packID),
		}
	} else {
		p.pack = stickerPackInfo{Name: "Bộ nhãn dán"}
	}
	if fallback.Item.ID > 0 || fallback.staticURL() != "" {
		p.pack.Stickers = []stickerMeta{fallback}
		p.pack.TotalImage = 1
	}

	// Check built-in sample packs first when offline/sample or matching a known sample pack.
	if online == nil || online.c == nil || online.c.Sticker == nil {
		for _, sp := range ensureSampleStickerPacks() {
			matched := packID > 0 && sp.ID == packID
			if !matched && stickerID > 0 {
				for _, it := range sp.Stickers {
					if it.Item.ID == stickerID {
						matched = true
						break
					}
				}
			}
			if matched {
				p.pack = sp
				p.packID = sp.ID
				p.added = isStickerPackAddedLocal(sp.ID)
				return p
			}
		}
		p.added = isStickerPackAddedLocal(packID)
		return p
	}

	// Live mode: fetch full pack detail via GetCategoryDetail(packID).
	p.loading = true
	parent := online.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	p.cancel = cancel
	client := online.c
	go func() {
		defer cancel()
		targetPackID := packID
		if targetPackID <= 0 && stickerID > 0 {
			if raw, err := client.Sticker.GetDetail(ctx, stickerID); err == nil {
				if det, ok := parseStickerDetailMeta(raw); ok && det.cateID() > 0 {
					targetPackID = det.cateID()
				}
			}
		}
		if targetPackID <= 0 {
			select {
			case p.loadCh <- stickerPackPreviewLoadRes{err: errors.New("Không tìm thấy mã bộ nhãn dán")}:
				wakeUI()
			case <-ctx.Done():
			}
			return
		}
		pack, err := fetchStickerPackDetailCore(ctx, client, targetPackID)
		added := isStickerPackAddedLocal(targetPackID)
		if persRaw, pe := client.Sticker.ListPersonalized(ctx); pe == nil {
			owned := parsePersonalizedStickerCateIDs(persRaw)
			if owned[targetPackID] {
				added = true
			}
		}
		select {
		case p.loadCh <- stickerPackPreviewLoadRes{pack: pack, added: added, err: err}:
			wakeUI()
		case <-ctx.Done():
		}
	}()
	return p
}

func (p *stickerPackPreviewPanel) drawerRect() (x, y, w, h int) {
	w = min(380, max(280, W-24))
	h = min(480, max(260, H-32))
	x = (W - w) / 2
	y = (H - h) / 2
	return x, y, w, h
}

func (p *stickerPackPreviewPanel) gridLayout(x, y, w, h int) (bodyTop, bodyH, cols, pitch, cell, leftPad, visibleRows int) {
	const headerH = 56
	const footerH = 60
	bodyTop = y + headerH
	bodyH = max(84, h-headerH-footerH)
	cols = 4
	cell = 74
	pitch = 84
	if w < cols*pitch+24 {
		pitch = max(60, (w-24)/cols)
		cell = max(48, pitch-10)
	}
	leftPad = (w - cols*pitch) / 2
	visibleRows = max(1, bodyH/pitch)
	return
}

func (p *stickerPackPreviewPanel) poll(d *deskSheet) bool {
	if p == nil {
		return false
	}
	changed := stickerMedia.collect()
	select {
	case res := <-p.loadCh:
		p.loading = false
		if res.err != nil && len(res.pack.Stickers) == 0 {
			p.errMsg = "Không tải được bộ nhãn dán"
		} else {
			if res.pack.ID > 0 {
				p.packID = res.pack.ID
			}
			if res.pack.Name != "" {
				p.pack.Name = res.pack.Name
			}
			if res.pack.Desc != "" {
				p.pack.Desc = res.pack.Desc
			}
			if len(res.pack.Stickers) > 0 {
				p.pack.Stickers = res.pack.Stickers
				p.pack.TotalImage = max(res.pack.TotalImage, len(res.pack.Stickers))
			}
			p.added = res.added
			p.errMsg = ""
			if d != nil && p.pack.Name != "" {
				d.title = p.pack.Name
			}
		}
		changed = true
	default:
	}
	select {
	case res := <-p.addCh:
		p.adding = false
		if res.err != nil {
			p.errMsg = "Không thể thêm bộ sticker"
			notice("Không thể thêm bộ sticker")
		} else {
			p.added = true
			markStickerPackAddedLocal(res.packID, true)
			notice("Đã thêm bộ sticker")
		}
		changed = true
	default:
	}
	if p.hoverIdx >= 0 && p.hoverIdx < len(p.pack.Stickers) && p.hoverPlayer == nil {
		if p.tryStartHoverPlayer(p.hoverIdx) {
			changed = true
		}
	}
	if p.hoverPlayer != nil && p.hoverPlayer.Advance(time.Now()) {
		changed = true
	}
	return changed
}

func (p *stickerPackPreviewPanel) triggerAddPack() {
	if p == nil || p.added || p.adding || p.packID <= 0 {
		return
	}
	if online == nil || online.c == nil || online.c.Sticker == nil {
		p.added = true
		markStickerPackAddedLocal(p.packID, true)
		notice("Đã thêm bộ sticker")
		return
	}
	p.adding = true
	p.errMsg = ""
	parent := online.ctx
	if parent == nil {
		parent = context.Background()
	}
	packID := p.packID
	client := online.c
	go func() {
		ctx, cancel := context.WithTimeout(parent, 15*time.Second)
		defer cancel()
		var ids []int
		ver := 0
		if raw, err := client.Sticker.ListPersonalized(ctx); err == nil {
			pst := parsePersonalizedStickerState(raw)
			ver = pst.Version
			ids = append(ids, pst.OrderedIDs...)
		}
		if !slices.Contains(ids, packID) {
			ids = append(ids, packID)
		}
		_, err := updatePersonalizedStickersVersionedCore(ctx, client, ver, ids)
		select {
		case p.addCh <- stickerPackPreviewAddRes{packID: packID, err: err}:
			wakeUI()
		case <-parent.Done():
		}
	}()
}

func (p *stickerPackPreviewPanel) tryStartHoverPlayer(idx int) bool {
	if p == nil || p.hoverPlayer != nil || idx < 0 || idx >= len(p.pack.Stickers) {
		return false
	}
	meta := p.pack.Stickers[idx]
	p.hoverPlayer = startStickerVisualPlayer(meta, time.Now(), wakeUI)
	if p.hoverPlayer == nil {
		return false
	}
	wakeUI()
	return true
}

func (p *stickerPackPreviewPanel) updateHover(mx, my int) {
	x, y, w, h := p.drawerRect()
	bodyTop, bodyH, cols, pitch, _, leftPad, _ := p.gridLayout(x, y, w, h)
	if mx < x+leftPad || mx >= x+leftPad+cols*pitch || my < bodyTop || my >= bodyTop+bodyH {
		if p.hoverPlayer != nil {
			p.hoverPlayer.Stop()
			p.hoverPlayer = nil
		}
		p.hoverIdx = -1
		return
	}
	col := (mx - (x + leftPad)) / pitch
	row := (my - bodyTop) / pitch
	idx := (p.scrollRow+row)*cols + col
	if idx < 0 || idx >= len(p.pack.Stickers) {
		if p.hoverPlayer != nil {
			p.hoverPlayer.Stop()
			p.hoverPlayer = nil
		}
		p.hoverIdx = -1
		return
	}
	if idx == p.hoverIdx {
		if p.hoverPlayer == nil {
			p.tryStartHoverPlayer(idx)
		}
		return
	}
	p.hoverIdx = idx
	if p.hoverPlayer != nil {
		p.hoverPlayer.Stop()
		p.hoverPlayer = nil
	}
	p.tryStartHoverPlayer(idx)
}

func (p *stickerPackPreviewPanel) draw(d *deskSheet) {
	if p == nil || renderer == 0 {
		return
	}
	p.poll(d)
	if timelineHasHover {
		p.updateHover(timelineHoverX, timelineHoverY)
	}
	c := theme
	tint(0, 0, W, H, c.scrim.rgb, c.scrim.a)
	x, y, w, h := p.drawerRect()
	drawOverflowShadow(x, y, w, h, 8)
	box(x, y, w, h, 8, c.bg)
	strokeBoxAlpha(x, y, w, h, 8, c.borderAlpha.rgb, c.borderAlpha.a)

	// Header (56px)
	title := p.pack.Name
	if title == "" {
		title = "Bộ nhãn dán"
	}
	str(x+16, y+21, 16, trim(title, w-64, 16, 1), c.fg, 1)
	sub := ""
	switch {
	case p.loading:
		sub = "Đang tải danh sách nhãn dán…"
	case p.errMsg != "":
		sub = p.errMsg
	case len(p.pack.Stickers) > 0:
		cnt := max(p.pack.TotalImage, len(p.pack.Stickers))
		sub = fmt.Sprintf("%d nhãn dán · Nhấn để gửi", cnt)
	default:
		sub = "Không có nhãn dán trong bộ này"
	}
	subCol := c.sub
	if p.errMsg != "" {
		subCol = c.err
	}
	str(x+16, y+41, 12, trim(sub, w-64, 12, 0), subCol, 0)

	// Close button
	cx, cy := x+w-38, y+14
	if timelineHasHover && timelinePointHovered(cx, cy, 28, 28) {
		box(cx, cy, 28, 28, 14, c.tileHover)
	}
	ico("Close_24_Line", cx+14, cy+14, 16, c.sub)
	fill(x, y+55, w, 1, c.lightLine)

	// Scrollable sticker grid
	bodyTop, bodyH, cols, pitch, cell, leftPad, visibleRows := p.gridLayout(x, y, w, h)
	totalRows := (len(p.pack.Stickers) + cols - 1) / cols
	maxScroll := max(0, totalRows-visibleRows)
	p.scrollRow = clampInt(p.scrollRow, 0, maxScroll)

	clipPush(x+4, bodyTop, w-8, bodyH)
	if p.loading && len(p.pack.Stickers) == 0 {
		center(x+w/2, bodyTop+bodyH/2, 13, "Đang tải bộ nhãn dán…", c.sub, 0)
	} else if len(p.pack.Stickers) == 0 {
		ico("Sticker_24_Line", x+w/2, bodyTop+bodyH/2-14, 30, c.sub)
		center(x+w/2, bodyTop+bodyH/2+18, 13, "Chưa tải được nhãn dán", c.sub, 0)
	} else {
		startIdx := p.scrollRow * cols
		endIdx := min(len(p.pack.Stickers), startIdx+(visibleRows+1)*cols)
		for idx := startIdx; idx < endIdx; idx++ {
			rel := idx - startIdx
			row := rel / cols
			col := rel % cols
			sx := x + leftPad + col*pitch + (pitch-cell)/2
			sy := bodyTop + row*pitch + (pitch-cell)/2
			if idx == p.hoverIdx {
				box(sx-3, sy-3, cell+6, cell+6, 8, c.tileHover)
			}
			var pl *stickerSpritePlayer
			if idx == p.hoverIdx {
				pl = p.hoverPlayer
			}
			drawStickerVisual(p.pack.Stickers[idx], pl, sx, sy, cell, wakeUI)
		}
	}
	clipPop()

	// Footer CTA (60px): "Thêm bộ sticker" / "Đã thêm"
	fy := y + h - 60
	fill(x, fy, w, 1, c.lightLine)
	btnX, btnY, btnW, btnH := x+16, fy+12, w-32, 36
	switch {
	case p.added:
		box(btnX, btnY, btnW, btnH, 6, c.tile)
		center(btnX+btnW/2, btnY+btnH/2, 14, "Đã thêm", c.sub, 1)
	case p.adding:
		box(btnX, btnY, btnW, btnH, 6, c.btnTonal)
		center(btnX+btnW/2, btnY+btnH/2, 14, "Đang thêm…", c.accent, 1)
	default:
		btnBg := c.btnPrimary
		if timelineHasHover && timelinePointHovered(btnX, btnY, btnW, btnH) {
			btnBg = c.btnPrimaryHover
		}
		box(btnX, btnY, btnW, btnH, 6, btnBg)
		center(btnX+btnW/2, btnY+btnH/2, 14, "Thêm bộ sticker", c.btnPrimaryFG, 1)
	}
}

func (p *stickerPackPreviewPanel) click(d *deskSheet, mx, my int, right bool) {
	if p == nil || d == nil {
		return
	}
	x, y, w, h := p.drawerRect()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		d.close(false)
		return
	}
	if right {
		return
	}
	// Close button
	if mx >= x+w-42 && my < y+52 {
		d.close(false)
		return
	}
	// Footer CTA
	fy := y + h - 60
	if my >= fy {
		if !p.added && !p.adding {
			p.triggerAddPack()
		}
		return
	}
	// Sticker grid click -> send sticker to current thread
	bodyTop, bodyH, cols, pitch, _, leftPad, _ := p.gridLayout(x, y, w, h)
	if mx >= x+leftPad && mx < x+leftPad+cols*pitch && my >= bodyTop && my < bodyTop+bodyH {
		col := (mx - (x + leftPad)) / pitch
		row := (my - bodyTop) / pitch
		idx := (p.scrollRow+row)*cols + col
		if idx >= 0 && idx < len(p.pack.Stickers) {
			sendStickerFromThread(p.thread, p.pack.Stickers[idx])
		}
	}
}

func (p *stickerPackPreviewPanel) scroll(d *deskSheet, delta int) {
	if p == nil {
		return
	}
	x, y, w, h := p.drawerRect()
	_, _, cols, _, _, _, visibleRows := p.gridLayout(x, y, w, h)
	totalRows := (len(p.pack.Stickers) + cols - 1) / cols
	maxScroll := max(0, totalRows-visibleRows)
	p.scrollRow = clampInt(p.scrollRow+delta, 0, maxScroll)
}

func (p *stickerPackPreviewPanel) key(d *deskSheet, code int, ctrl bool) bool {
	if p == nil || d == nil {
		return false
	}
	switch code {
	case 27:
		d.close(false)
		return true
	case keyUpArrow:
		p.scroll(d, -1)
		return true
	case keyDownArrow:
		p.scroll(d, 1)
		return true
	}
	return false
}

func (p *stickerPackPreviewPanel) onInput(d *deskSheet) {}

func (p *stickerPackPreviewPanel) hover(d *deskSheet, mx, my int) bool {
	if p == nil {
		return false
	}
	prevIdx := p.hoverIdx
	if mx < 0 || my < 0 {
		if p.hoverPlayer != nil {
			p.hoverPlayer.Stop()
			p.hoverPlayer = nil
		}
		p.hoverIdx = -1
		return prevIdx != -1
	}
	p.updateHover(mx, my)
	return prevIdx != p.hoverIdx
}

func (p *stickerPackPreviewPanel) animating() bool {
	if p == nil || p.hoverPlayer == nil {
		return false
	}
	return p.hoverPlayer.playing && !p.hoverPlayer.paused && !p.hoverPlayer.stopped &&
		p.hoverPlayer.totalFrames >= 2 && ((!p.hoverPlayer.webpAnim && !p.hoverPlayer.streamStrip) || len(p.hoverPlayer.webpFrames) >= 2)
}

func (p *stickerPackPreviewPanel) close() {
	if p == nil {
		return
	}
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	if p.hoverPlayer != nil {
		p.hoverPlayer.Stop()
		p.hoverPlayer = nil
	}
}

func sendSticker(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	if c == nil || op == nil {
		return "", errors.New("invalid sticker operation")
	}
	s := op.sticker
	if s.ID <= 0 || s.CateID < 0 || s.Type < 0 {
		return "", errors.New("invalid sticker")
	}
	if s.CateID == 0 {
		if b, ok := builtInStickerMeta(s.ID); ok {
			if s.Type == 0 {
				s.Type = b.Item.Type
			}
			if s.StickerURL == "" {
				s.StickerURL = b.Item.StickerURL
			}
			if s.StickerSprite == "" {
				s.StickerSprite = b.Item.StickerSprite
			}
			op.sticker = s
		} else {
			raw, err := c.Sticker.GetDetail(ctx, s.ID)
			if err != nil {
				return "", err
			}
			detail, ok := parseStickerDetailMeta(raw)
			if !ok || detail.Item.ID != s.ID || detail.cateID() <= 0 {
				return "", errors.New("missing sticker category")
			}
			s.CateID = detail.cateID()
			if detail.Item.Type >= 0 && (s.Type == 0 || detail.Item.Type > 0) {
				s.Type = detail.Item.Type
			}
			if s.StickerURL == "" {
				s.StickerURL = detail.Item.StickerURL
			}
			if s.StickerSprite == "" {
				s.StickerSprite = detail.Item.StickerSprite
			}
			if s.StickerWebp == "" {
				s.StickerWebp = detail.Item.StickerWebp
			}
			if s.StickerGifURL == "" {
				s.StickerGifURL = detail.Item.StickerGifURL
			}
			if s.TotalFrames == 0 {
				s.TotalFrames = detail.TotalFrames
			}
			if s.Duration == 0 {
				s.Duration = detail.DurationMS
			}
			if s.Ext == 0 {
				s.Ext = detail.Ext
			}
			if s.EffectID == 0 {
				s.EffectID = detail.EffectID
			}
			if s.Fkey == 0 {
				s.Fkey = detail.Item.Fkey
			}
			if s.Version == 0 {
				s.Version = detail.Version
			}
			if s.Checksum == "" {
				s.Checksum = detail.Checksum
			}
			if s.Source == 0 {
				s.Source = detail.Source
			}
			op.sticker = s
			cacheStickerDetailMeta(detail)
		}
	}
	// Preserve ALL animation metadata (merge with existing richer stickerDetails entry, NEVER clobber!).
	cacheStickerDetailMeta(stickerMetaFromItem(op.sticker))
	var res *model.SendResult
	var err error
	if op.direct {
		res, err = c.Message.SendSticker(ctx, zalo.SendStickerReq{
			ToUID:     model.ID(strings.TrimPrefix(op.id.String(), "u")),
			StickerID: s.ID,
			CateID:    s.CateID,
			Type:      s.Type,
			ClientID:  op.clientID,
		})
	} else {
		res, err = c.Group.SendSticker(ctx, zalo.GroupStickerReq{
			GroupID:   op.id,
			StickerID: s.ID,
			CateID:    s.CateID,
			Type:      s.Type,
			ClientID:  op.clientID,
		})
	}
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("missing sticker receipt")
	}
	op.clientID = res.ClientID
	return res.MsgID, nil
}
