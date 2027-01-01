package desktop

import (
	"zalo-go/internal/inbox"
	photocodec "zalo-go/internal/photo"
)

// Inline thumbnails are renderer-local and deliberately kept out of the
// remote preview cache. They must never satisfy an HD request or a download.
// Kept separate from the animation slot cache and its independent LRU.
const inlinePhotoTexType = 21

func embeddedPhotoTexture(raw string) *tex {
	if len(raw) == 0 || len(raw) > photocodec.MaxEmbeddedChars || renderer == 0 || textures == nil {
		return nil
	}
	k := key{typ: inlinePhotoTexType, val: raw}
	if tx := textures[k]; tx != nil {
		tx.frame = frame
		if tx.id == 0 {
			return nil
		}
		return tx
	}
	im := photocodec.DecodeEmbedded(raw)
	if im == nil {
		// A malformed scan should not be decoded on every animation frame.
		textures[k] = &tex{frame: frame}
		return nil
	}
	tx := uploadScaled(k, im, im.Rect.Dx(), im.Rect.Dy(), true)
	tx.srcNRGBA, tx.cacheKey = im, "inline:"+raw
	return tx
}

func pendingPhotoPlaceholder(c inbox.Card) *tex {
	if c.PreviewThumb == "" || c.Recalled || c.Expired || previews == nil {
		return nil
	}
	// Keep the inline image through every fallback, including a distinct
	// original that can still load after both resized versions failed.
	for _, link := range photoPreviewSources(c, false) {
		if mediaURL(link) && !previews.isExhausted(link) {
			return embeddedPhotoTexture(c.PreviewThumb)
		}
	}
	return nil
}
