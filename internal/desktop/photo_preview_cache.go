package desktop

import (
	"math"
	"net/http"
	"slices"
	"sort"

	"zalo-go/internal/inbox"
)

// Frames in pop-out chats and in the main window are independent. A texture
// which belongs to the last painted frame of either window must survive a
// batch of incoming images. The retention budget applies again on scroll.
type previewView struct {
	frame int
	links map[string]struct{}
}

func (a *avatarCache) usePreview(link string) {
	if a.previewViews == nil {
		a.previewViews = make(map[*sdlSubWindow]*previewView)
	}
	v := a.previewViews[activePaintSub]
	if v == nil {
		v = &previewView{links: make(map[string]struct{})}
		a.previewViews[activePaintSub] = v
	}
	if v.frame != frame {
		clear(v.links)
		v.frame = frame
	}
	v.links[link] = struct{}{}
}

func (a *avatarCache) previewVisible(link string) bool {
	if link == expandedPhoto || viewer != nil && viewer.waitPreview == link {
		return true
	}
	for sub, v := range a.previewViews {
		if sub == nil {
			if v.frame != frame {
				continue
			}
		} else if sub.closing || sub.hidden || sub.minimized || sub.frame != v.frame {
			continue
		}
		if _, ok := v.links[link]; ok {
			return true
		}
	}
	return false
}

// Called on the SDL thread after the main window and all child windows
// have supplied their visible sets. Avoid leaving a new viewport behind
// a full FIFO of offscreen requests on slow connections.
func (a *avatarCache) prioritizeVisiblePreviews() {
	if !a.previewPressure {
		return
	}
	a.previewPressure = false
	for link, req := range a.foregroundImages {
		if a.previewVisible(link) {
			continue
		}
		if a.pending[link] == req.gen {
			delete(a.pending, link)
		}
		req.cancel()
		delete(a.foregroundImages, link)
	}
}

// Only the SDL thread owns these maps. A cache lookup for a fallback or
// sidebar thumbnail must not launch another download of the full picture.
func (a *avatarCache) displayPreview(link string, side int, request bool) *tex {
	k := a.key(link)
	t := textures[k]
	if t == nil {
		t = ensureSubMediaTexture(k)
	}
	if t != nil || request {
		a.usePreview(link)
	}
	if t != nil {
		t.frame = frame
		if a.recentlyUsed == nil {
			a.recentlyUsed = make(map[string]int)
		}
		a.recentlyUsed[link] = frame
		limit := a.previewSides[link]
		if limit == 0 || side > 0 && side <= limit {
			return t
		}
		// If a compact tile becomes a full-size photo, keep the tile on screen
		// until its higher resolution replacement has been decoded.
	}
	if request {
		a.promotePrefetchedImage(link)
		a.enqueueImageSized(link, nil, side)
	}
	return t
}

func (a *avatarCache) trimPreviewCache() {
	type candidate struct {
		link         string
		used, pixels int
	}
	var idle []candidate
	total, idlePixels := 0, 0
	for link, used := range a.recentlyUsed {
		t := textures[a.key(link)]
		if t == nil {
			delete(a.recentlyUsed, link)
			delete(a.previewSides, link)
			continue
		}
		w, h := t.pw, t.ph
		if w <= 0 || h <= 0 {
			w, h = t.w, t.h
		}
		total += w * h
		if !a.previewVisible(link) {
			idle = append(idle, candidate{link, used, w * h})
			idlePixels += w * h
		}
	}
	// Keep a separate, bounded row of recently scrolled-off tiles. Counting
	// the active viewport against this budget gives a large gallery no LRU
	// at all and forces a new HTTP request for every reverse wheel tick.
	idleCount := len(idle)
	excess := func() bool { return idleCount > previewTextureLimit || idlePixels > previewMaxTotalPixels }
	if excess() {
		sort.Slice(idle, func(i, j int) bool { return idle[i].used < idle[j].used })
		for _, c := range idle {
			if !excess() {
				break
			}
			delete(a.recentlyUsed, c.link)
			delete(a.previewSides, c.link)
			destroyTextureKey(a.key(c.link))
			total -= c.pixels
			idleCount--
			idlePixels -= c.pixels
		}
	}
	a.trimWhenHidden = len(a.recentlyUsed) > previewTextureLimit || total > previewMaxTotalPixels
}

// An older cached 40px icon must not hide an already decoded HD image.
// Touch only the chosen rendition so unused alternatives can be evicted.
func (a *avatarCache) cachedTile(links [3]string, side int) (*tex, string, int) {
	return a.cachedPhotoTile(links[:], side)
}

func (a *avatarCache) cachedPhotoTile(links []string, side int) (*tex, string, int) {
	if a == nil {
		return nil, "", 0
	}
	best, longest := "", 0
	for i, link := range links {
		if link == "" || slices.Contains(links[:i], link) {
			continue
		}
		k := a.key(link)
		t := textures[k]
		if activePaintSub != nil && mainTexturesRef[k] != nil {
			t = mainTexturesRef[k]
		}
		if t == nil {
			continue
		}
		n := max(t.pw, t.ph)
		if n == 0 {
			n = max(t.w, t.h)
		}
		if n > longest {
			best, longest = link, n
		}
		if longest >= side {
			break
		}
	}
	if best == "" {
		return nil, "", 0
	}
	return a.displayPreview(best, side, false), best, longest
}

// Preserve a distinct original for messages where both resized URLs have
// stopped working. The tiny thumbnail is the last display fallback.
func photoPreviewSources(c inbox.Card, album bool) [4]string {
	if album {
		return [4]string{c.URL, c.HDURL, c.OriginalURL, c.Thumbnail}
	}
	return [4]string{c.HDURL, c.URL, c.OriginalURL, c.Thumbnail}
}

// The last URL to fail is not necessarily the reason the photo is missing.
// Preserve reconnect and temporary failures ahead of per-rendition errors.
// Only report expiry when every usable source is gone.
func photoFailurePriority(status int, network bool) int {
	switch {
	case network:
		return 4
	case status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status >= 500:
		return 3
	case status == http.StatusGone:
		return 0
	case status == http.StatusNotFound || status == http.StatusFound:
		return 1
	default:
		return 2
	}
}

func photoPreviewFailure(m inbox.Message, c inbox.Card, album bool) (caption string, retry bool) {
	var best avatarFailure
	priority := -1
	for _, link := range photoPreviewSources(c, album) {
		if !mediaURL(link) {
			continue
		}
		if previews == nil {
			return "Không tải được ảnh", true
		}
		failure, ok := previews.failures[link]
		if !ok {
			return "Không tải được ảnh", true
		}
		if p := photoFailurePriority(failure.status, failure.status == 0 && !failure.permanent); p > priority {
			best, priority = failure, p
		}
	}
	if priority < 0 {
		return "Ảnh chưa khả dụng", false
	}
	switch best.status {
	case http.StatusGone:
		return "Ảnh đã hết hạn", false
	case http.StatusForbidden:
		return "Máy chủ từ chối tải ảnh", true
	case http.StatusNotFound, http.StatusFound:
		if photoMissingExpired(m, best.status, previews.clock()) {
			return "Ảnh đã hết hạn", false
		}
		return "Không tìm thấy ảnh", true
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return "Đã hết thời gian chờ tải ảnh", true
	case 0:
		if !best.permanent {
			return "Kiểm tra kết nối và thử lại", true
		}
	}
	if best.status == http.StatusTooManyRequests || best.status >= 500 {
		return "Tạm thời không tải được ảnh", true
	}
	return "Không tải được ảnh", true
}

// A signed URL called HD may still return a reduced image. Never replace a
// sharper rendition that has already been decoded for this photo. Ignore a
// separate poster, which may be cropped or belong to several album children.
func (a *avatarCache) sharpestCachedPhoto(current *tex, link string, sources [4]string) *tex {
	best := link
	area := func(t *tex) int {
		if t.pw > 0 && t.ph > 0 {
			return t.pw * t.ph
		}
		return t.w * t.h
	}
	detail := area(current)
	for _, other := range sources[:3] {
		if other == "" || other == link {
			continue
		}
		k := a.key(other)
		cached := textures[k]
		if activePaintSub != nil && mainTexturesRef[k] != nil {
			cached = mainTexturesRef[k]
		}
		if cached == nil || area(cached) <= detail || !mediaURL(other) {
			continue
		}
		best, detail = other, area(cached)
	}
	if best != link {
		if t := a.displayPreview(best, 0, false); t != nil {
			return t
		}
	}
	return current
}

// A photo can have the same URL for several roles. Try a single network
// source at a time, but display a previously decoded alternative immediately.
func resolvePhotoPreview(c inbox.Card, side int) (t *tex, failed, hasAny bool) {
	sources := photoPreviewSources(c, side > 0)
	if side > 0 {
		if image, link, size := previews.cachedPhotoTile(sources[:], side); image != nil {
			if size < side-1 {
				// A cached thumbnail must not hide a usable original behind
				// an exhausted HD URL. Keep it visible during the upgrade.
				for _, pending := range sources {
					if previews.pending[pending] != 0 {
						previews.usePreview(pending)
						previews.promotePrefetchedImage(pending)
						return image, false, true
					}
				}
				if limit := previews.previewSides[link]; !image.nativeStill && limit > 0 && limit < side && !previews.isExhausted(link) {
					previews.displayPreview(link, side, true)
				} else {
					for _, next := range [3]string{c.HDURL, c.URL, c.OriginalURL} {
						if next == link || !mediaURL(next) || previews.isExhausted(next) || next == c.URL && link != c.Thumbnail {
							continue
						}
						tx := previews.displayPreview(next, side, true)
						if previews.pending[next] != 0 || tx == nil && !previewFailed(next) {
							break
						}
					}
				}
			}
			return image, false, true
		}
	}
	waiting := false
	for i, link := range sources {
		if link == "" || slices.Contains(sources[:i], link) || !mediaURL(link) {
			continue
		}
		hasAny = true
		if previews == nil {
			return nil, false, true
		}
		if t = previews.displayPreview(link, side, !waiting); t != nil {
			if side == 0 {
				t = previews.sharpestCachedPhoto(t, link, sources)
			}
			return t, false, true
		}
		if previews.pending[link] != 0 || !previewFailed(link) {
			waiting = true
		}
	}
	processing := previews != nil && previews.processing.frame == frame && previews.processing.waiting
	return nil, !waiting && !processing, hasAny
}

func albumPreviewSide(w, h int) int {
	// Snap to size classes so a one-pixel resize cannot re-fetch every tile.
	side := int(math.Ceil(float64(max(w, h)) * currentDPIScale()))
	return min(previewMaxOutDim, max(192, (side+63)&^63))
}
