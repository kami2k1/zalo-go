package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

// Feed a real decoder result into the normal SDL-thread completion path.
// All image bytes are generated in memory, with no server or account.
func finishSquareTile(t *testing.T, cache *avatarCache, req avatarRequest, w, h int) *tex {
	t.Helper()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	var native bool
	img := decodePreviewSized(encoded.Bytes(), req.previewSide, &native)
	if img == nil {
		t.Fatal("fixture did not decode")
	}
	cache.done <- avatarResult{url: req.url, gen: req.gen, im: img, previewSide: req.previewSide, nativeStill: native}
	if !cache.collect() {
		t.Fatal("no repaint after image decode")
	}
	return textures[cache.key(req.url)]
}

func TestPhotoSquareTilePhysicalCrop(t *testing.T) {
	for _, tc := range []struct {
		w, h, required int
		dpi            float64
	}{{994, 187, 98, 1}, {994, 187, 123, 1.25}, {187, 994, 123, 1.25}} {
		t.Run(fmt.Sprintf("%dx%d-%.2f", tc.w, tc.h, tc.dpi), func(t *testing.T) {
			a := photoTestCache(t)
			old := dpiScale
			defer func() { dpiScale = old }()
			dpiScale = tc.dpi
			const link = "https://photo.zadn.vn/only.png"
			m := syntheticCard(model.MsgTypePhoto, fmt.Sprintf(`{"href":"%s","thumb":"%s","hdUrl":"%s","width":%d,"height":%d}`, link, link, link, tc.w, tc.h))
			for i := 0; i < 12; i++ {
				libraryTilePreview(m, link, 98)
			}
			if len(a.want) != 1 {
				t.Fatalf("same photo scheduled %d times", len(a.want))
			}
			req := <-a.want
			if req.previewSide <= 0 || req.previewSide > 768 {
				t.Fatalf("unexpected decoding limit: %d", req.previewSide)
			}
			got := finishSquareTile(t, a, req, tc.w, tc.h)
			t.Logf("image=%dx%d scale=%.2f decoded=%dx%d required=%d", tc.w, tc.h, tc.dpi, got.w, got.h, tc.required)
			if min(got.w, got.h) < tc.required {
				t.Fatalf("short side %d cannot cover %d physical pixels", min(got.w, got.h), tc.required)
			}
			for i := 0; i < 12; i++ {
				frame++
				if libraryTilePreview(m, link, 98) != got || len(a.want) != 0 {
					t.Fatal("full crop reloaded or disappeared")
				}
			}
		})
	}
}

func TestPhotoSquareTileCachedSelection(t *testing.T) {
	a := photoTestCache(t)
	old := dpiScale
	defer func() { dpiScale = old }()
	dpiScale = 1.25
	m := syntheticAlbumPhoto("79", "u", 0, 2, 994, 187, true, "", false, true)
	c := m.Card()
	small := &tex{w: 192, h: 36}
	square := &tex{w: 124, h: 124, nativeStill: true}
	textures[a.key(c.Thumbnail)] = small
	textures[a.key(c.URL)] = square
	textures[a.key(c.HDURL)] = &tex{w: 600, h: 113}
	if got := libraryTilePreview(m, c.Thumbnail, 98); got != square || len(a.want) != 0 {
		t.Fatal("adequate square was hidden by a wider, blurrier source")
	}
	delete(textures, a.key(c.URL))
	textures[a.key(c.Thumbnail)] = square
	if got := libraryTilePreview(m, c.Thumbnail, 98); got != square || len(a.want) != 0 {
		t.Fatal("valid square thumbnail triggered a full-image request")
	}
}

func TestPhotoSquareTileUpgradeOnce(t *testing.T) {
	a := photoTestCache(t)
	old := dpiScale
	defer func() { dpiScale = old }()
	dpiScale = 1.25
	const link = "https://photo.zadn.vn/normal.png"
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/normal.png","hdUrl":"https://photo.zadn.vn/hd.png"}`)
	libraryTilePreview(m, link, 98)
	if len(a.want) != 1 {
		t.Fatal("missing initial request")
	}
	initial := <-a.want
	if initial.url != link || initial.previewSide != 192 {
		t.Fatal("unknown dimensions forced full-size source")
	}
	small := finishSquareTile(t, a, initial, 994, 187)
	for range 20 {
		frame++
		if libraryTilePreview(m, link, 98) != small {
			t.Fatal("pending upgrade blanked the existing image")
		}
	}
	if len(a.want) != 1 {
		t.Fatalf("expected one upgrade, got %d", len(a.want))
	}
	upgrade := <-a.want
	if upgrade.url != link || upgrade.previewSide <= initial.previewSide || upgrade.previewSide > 768 {
		t.Fatal("unbounded upgrade or unnecessary HD request")
	}
	large := finishSquareTile(t, a, upgrade, 994, 187)
	for range 20 {
		frame++
		if libraryTilePreview(m, link, 98) != large || min(large.w, large.h) < 123 || len(a.want) != 0 {
			t.Fatal("upgrade did not settle")
		}
	}
}

func TestPhotoSquareTilePreferNormalAfterSmallThumbnail(t *testing.T) {
	a := photoTestCache(t)
	old := dpiScale
	defer func() { dpiScale = old }()
	dpiScale = 1
	m := syntheticAlbumPhoto("91", "album", 0, 2, 994, 187, true, "", false, true)
	c := m.Card()
	thumb := &tex{w: 192, h: 36, nativeStill: true}
	textures[a.key(c.Thumbnail)] = thumb
	for range 12 {
		if libraryTilePreview(m, c.Thumbnail, 98) != thumb {
			t.Fatal("small thumbnail disappeared before normal source")
		}
	}
	if len(a.want) != 1 {
		t.Fatalf("normal fetches=%d", len(a.want))
	}
	req := <-a.want
	if req.url != c.URL || req.previewSide < 522 || req.previewSide > 640 {
		t.Fatalf("unexpected normal source or size %d", req.previewSide)
	}
	a.done <- avatarResult{url: req.url, gen: req.gen, permanent: true}
	a.collect()
	libraryTilePreview(m, c.Thumbnail, 98)
	if len(a.want) != 1 || (<-a.want).url != c.HDURL {
		t.Fatal("unavailable normal photo did not fall back to HD")
	}
}

func TestPhotoSquareTileTinySourcesSettleBeyondIdleLimit(t *testing.T) {
	a := photoTestCache(t)
	const count = previewTextureLimit + 4
	const rounds = 12
	gets := map[string]int{}
	img := image.NewNRGBA(image.Rect(0, 0, 56, 44))
	for round := 0; round < rounds; round++ {
		frame++
		for i := 0; i < count; i++ {
			// The source metadata claims a large photo, but all three URLs
			// actually return the same small native image.
			m := syntheticAlbumPhoto(fmt.Sprint(i+1), "tiny", i, count, 1440, 1080, true, "", false, true)
			if tx := libraryTilePreview(m, rpMediaThumbURL(m), 98); round > 0 && tx == nil {
				t.Fatalf("missing existing image %d in frame %d", i, round)
			}
		}
		for len(a.want) > 0 {
			req := <-a.want
			gets[req.url]++
			if gets[req.url] > 1 {
				t.Fatalf("native tiny source reloaded in frame %d", round)
			}
			a.done <- avatarResult{url: req.url, gen: req.gen, im: img, previewSide: req.previewSide, nativeStill: true}
		}
		for len(a.done) > 0 {
			a.collect()
		}
		a.collect()
	}
	if len(gets) < count || len(a.pending) != 0 {
		t.Fatal("tiny gallery never completed")
	}
	frame++
	a.collect()
	if len(a.recentlyUsed) > previewTextureLimit {
		t.Fatal("tile cache stayed pinned after scrolling away")
	}
}

func TestPhotoSquareTileNativeAndExtremeBounds(t *testing.T) {
	a := photoTestCache(t)
	m := syntheticAlbumPhoto("43", "n", 0, 2, 56, 44, true, "", false, true)
	thumb := rpMediaThumbURL(m)
	small := &tex{w: 56, h: 44, nativeStill: true}
	textures[a.key(thumb)] = small
	if got := libraryTilePreview(m, thumb, 98); got != small || len(a.want) != 0 {
		t.Fatal("an original-sized tiny photo was re-requested")
	}
	wide := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/banner.png","width":4096,"height":10}`)
	link := rpMediaThumbURL(wide)
	libraryTilePreview(wide, link, 98)
	if len(a.want) != 1 {
		t.Fatal("missing extreme panorama")
	}
	req := <-a.want
	if req.previewSide != previewMaxOutDim {
		t.Fatalf("extreme panorama requested %d pixels", req.previewSide)
	}
	img := finishSquareTile(t, a, req, 4096, 10)
	for range 20 {
		frame++
		if libraryTilePreview(wide, link, 98) != img || len(a.want) != 0 {
			t.Fatal("panorama retried beyond the decoder cap")
		}
	}
}
