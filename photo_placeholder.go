package main

import "zalo-go/internal/inbox"

// Inline thumbnails are renderer-local and deliberately kept out of the
// remote preview cache. They must never satisfy an HD request or a download.
const inlinePhotoTexType = 19

func embeddedPhotoTexture(raw string) *tex {
	if len(raw) == 0 || len(raw) > embeddedPhotoMaxChars || renderer == 0 || textures == nil {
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
	im := decodeEmbeddedPhoto(raw)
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
	for _, link := range [3]string{c.Thumbnail, c.URL, c.HDURL} {
		if mediaURL(link) && !previews.isExhausted(link) {
			return embeddedPhotoTexture(c.PreviewThumb)
		}
	}
	return nil
}
