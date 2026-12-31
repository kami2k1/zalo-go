package main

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

func (a *avatarCache) squarePhotoTile(links [4]string, size, w, h int) *tex {
	pixels := max(1, int(math.Ceil(float64(size)*currentDPIScale())))
	if short := min(w, h); short > 0 {
		pixels = min(pixels, short)
	}
	var best, pending, next string
	var bestPixels, nextSide int
	var undersized [len(links)]string
	for i, link := range links {
		if link == "" || slices.Contains(links[:i], link) || !mediaURL(link) {
			continue
		}
		k := a.key(link)
		tx := textures[k]
		if activePaintSub != nil && mainTexturesRef[k] != nil {
			tx = mainTexturesRef[k]
		}
		if _, ok := a.pending[link]; ok {
			pending = link
		}
		if tx == nil {
			if next == "" && !a.isExhausted(link) {
				next, nextSide = link, squarePhotoDecodeSide(pixels, w, h)
			}
			continue
		}
		pw, ph := tx.pw, tx.ph
		if pw <= 0 || ph <= 0 {
			pw, ph = tx.w, tx.h
		}
		short := min(pw, ph)
		if short >= pixels {
			return a.displayPreview(link, pixels, false)
		}
		undersized[i] = link
		// The thumbnail and full image can have different aspect ratios.
		// Use actual decoded pixels when upgrading a previously reduced tile.
		if short > bestPixels {
			best, bestPixels = link, short
		}
		if limit := a.previewSides[link]; limit > 0 && !tx.nativeStill && !a.isExhausted(link) {
			if side := squarePhotoDecodeSide(pixels, pw, ph); side > limit && (next == "" || link == best) {
				next, nextSide = link, side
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
	} else if next != "" {
		a.displayPreview(next, nextSide, true)
	}
	return fallback
}
