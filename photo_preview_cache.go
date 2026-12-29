package main

import (
	"math"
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
	if a == nil {
		return nil, "", 0
	}
	best, longest := "", 0
	for i, link := range links {
		if link == "" || i > 0 && link == links[0] || i > 1 && link == links[1] {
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

// A photo can have the same URL for all three roles. Try a single network
// source at a time, but display a previously decoded alternative immediately.
func resolvePhotoPreview(c inbox.Card, side int) (t *tex, failed, hasAny bool) {
	sources := [3]string{c.HDURL, c.URL, c.Thumbnail}
	if side > 0 {
		sources = [3]string{c.URL, c.HDURL, c.Thumbnail}
		if image, link, size := previews.cachedTile(sources, side); image != nil {
			if size < side-1 && !image.nativeStill && previews.previewSides[link] > 0 && previews.previewSides[link] < side {
				previews.displayPreview(link, side, true)
			} else if size < side-1 && link != c.HDURL && mediaURL(c.HDURL) {
				previews.displayPreview(c.HDURL, side, true)
			} else if size < side-1 && link == c.Thumbnail && link != c.URL && mediaURL(c.URL) {
				previews.displayPreview(c.URL, side, true)
			}
			return image, false, true
		}
	}
	waiting := false
	for i, link := range sources {
		if link == "" || i > 0 && link == sources[0] || i > 1 && link == sources[1] || !mediaURL(link) {
			continue
		}
		hasAny = true
		if previews == nil {
			return nil, false, true
		}
		if t = previews.displayPreview(link, side, !waiting); t != nil {
			return t, false, true
		}
		if !previewFailed(link) {
			waiting = true
		}
	}
	return nil, !waiting, hasAny
}

func albumPreviewSide(w, h int) int {
	// Snap to size classes so a one-pixel resize cannot re-fetch every tile.
	side := int(math.Ceil(float64(max(w, h)) * currentDPIScale()))
	return min(previewMaxOutDim, max(192, (side+63)&^63))
}
