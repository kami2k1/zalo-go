package desktop

import (
	"math"
	"slices"
)

// The decoder limits the long edge. A square crop displays only the short
// edge, so a panoramic photo needs a wider decode than a square thumbnail.
func squarePhotoDecodeSide(pixels, w, h int) int {
	need := float64(pixels)
	if short := min(w, h); short > 0 {
		need *= float64(max(w, h)) / float64(short)
	}
	side := int(math.Ceil(min(need, float64(previewMaxOutDim))))
	return min(previewMaxOutDim, max(192, (side+63)&^63))
}

// A failed thumbnail in backoff must not delay a different usable source.
// Keep its existing retry deadline when it is the only source available.
func (a *avatarCache) tileReady(link string) bool {
	if a.isExhausted(link) {
		return false
	}
	if f, ok := a.failures[link]; ok && a.clock().Before(f.retryAt) {
		a.previewRetryAt = earlierDeadline(a.previewRetryAt, f.retryAt)
		return false
	}
	return true
}

func (a *avatarCache) tileTexture(link string) *tex {
	k := a.key(link)
	if activePaintSub != nil && mainTexturesRef[k] != nil {
		return mainTexturesRef[k]
	}
	return textures[k]
}

func tileShortEdge(t *tex) int {
	if t == nil {
		return 0
	}
	if t.pw > 0 && t.ph > 0 {
		return min(t.pw, t.ph)
	}
	return min(t.w, t.h)
}

func (a *avatarCache) squarePhotoTile(links [4]string, size, w, h int) *tex {
	pixels := max(1, int(math.Ceil(float64(size)*currentDPIScale())))
	if short := min(w, h); short > 0 {
		pixels = min(pixels, short)
	}
	savedSources := a.savedGallerySources()
	var best, pending, next string
	var nextLocal *savedPhotoTile
	var bestPixels, nextSide int
	var undersized [len(links)]string
	for i, link := range links {
		if link == "" || slices.Contains(links[:i], link) || !mediaURL(link) {
			continue
		}
		source, tx := link, a.tileTexture(link)
		local := savedSources.lookup(link)
		if local != nil {
			if saved := a.tileTexture(local.texture); saved != nil {
				if tileShortEdge(saved) > tileShortEdge(tx) {
					source, tx = local.texture, saved
				} else {
					// Do not displace a sharper copy or keep decoding the
					// smaller one after it has been evicted.
					a.usePreview(local.texture)
					local = nil
				}
			} else if tx != nil && tileShortEdge(tx) < pixels && next == "" {
				next, nextSide, nextLocal = link, squarePhotoDecodeSide(pixels, w, h), local
			}
		}
		if _, ok := a.pending[link]; ok {
			pending = link
			if local != nil && a.foregroundImages[link].savedKey == local.texture {
				a.usePreview(local.texture)
			}
		}
		if tx == nil {
			if next == "" && (local != nil || a.tileReady(link)) {
				next, nextSide, nextLocal = link, squarePhotoDecodeSide(pixels, w, h), local
			}
			continue
		}
		pw, ph := tx.pw, tx.ph
		if pw <= 0 || ph <= 0 {
			pw, ph = tx.w, tx.h
		}
		short := min(pw, ph)
		if short >= pixels {
			return a.displayPreview(source, pixels, false)
		}
		undersized[i] = source
		// The thumbnail and full image can have different aspect ratios.
		// Use actual decoded pixels when upgrading a previously reduced tile.
		if short > bestPixels {
			best, bestPixels = source, short
		}
		if limit := a.previewSides[source]; limit > 0 && !tx.nativeStill && (local != nil || a.tileReady(link)) {
			if side := squarePhotoDecodeSide(pixels, pw, ph); side > limit && (next == "" || source == best) {
				next, nextSide, nextLocal = link, side, local
			}
		}
	}
	var fallback *tex
	if best != "" {
		fallback = a.displayPreview(best, pixels, false)
		// When every rendition is too small (or capped by the decoder),
		// forgetting one would make each repaint fetch it again. Retain
		// these alternatives only for the lifetime of this visible crop.
		for _, link := range undersized {
			if link != "" && link != best {
				a.usePreview(link)
			}
		}
	}
	if pending != "" {
		a.usePreview(pending)
		a.promotePrefetchedImage(pending)
	} else if nextLocal != nil {
		a.usePreview(next)
		a.usePreview(nextLocal.texture)
		a.enqueueImageSource(next, nil, nextSide, nextLocal)
	} else if next != "" {
		a.displayPreview(next, nextSide, true)
	}
	return fallback
}
