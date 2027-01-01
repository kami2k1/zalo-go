package desktop

import (
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPhotoInlineEnvelopeAndAlbum(t *testing.T) {
	scan := base64.StdEncoding.EncodeToString(embeddedPhotoTestPayload(2))
	rows, _, _, ok := parseServerMediaItems(json.RawMessage(`[{"global_msg_id":"81","type":"image","href":"https://photo.zadn.vn/item.jpg","previewThumb":"`+scan+`"},{"global_msg_id":"82","type":"image","previewThumb":"https://photo.zadn.vn/thumb.jpg"}]`), "9", libraryTabMedia)
	if !ok || len(rows) != 2 || rows[0].Card().PreviewThumb != scan || rows[0].Thumb != "" ||
		rows[1].Thumb != "https://photo.zadn.vn/thumb.jpg" || rows[1].Card().PreviewThumb != "" {
		t.Fatal("media store confused an inline JPEG with a remote thumbnail")
	}
	makePhoto := func(top string) inbox.Message {
		envelope, _ := json.Marshal(map[string]any{"previewThumb": top, "groupLayoutId": "ignored"})
		return inbox.FromModel(model.Message{
			MsgID: "100", MsgType: model.MsgTypePhoto, Raw: envelope,
			RawContent: json.RawMessage(`{"groupLayoutId":"42","href":"https://photo.zadn.vn/preview.jpg"}`),
		}, "7", false)
	}
	m := makePhoto(scan)
	if c := m.Card(); c.PreviewThumb != scan || c.AlbumID != "42" || c.URL != "https://photo.zadn.vn/preview.jpg" {
		t.Fatal("lost inline envelope scan or existing album identity")
	}
	for _, value := range []string{strings.Repeat("A", 401), "https://photo.zadn.vn/not-inline.jpg"} {
		if makePhoto(value).Card().PreviewThumb != "" {
			t.Fatal("invalid inline field was stored")
		}
	}
	for i := 0; i < 3; i++ {
		hidden := m
		hidden.Recalled, hidden.DeletedForMe, hidden.Expired = i == 0, i == 1, i == 2
		if hidden.Card().PreviewThumb != "" {
			t.Fatal("removed photo kept its inline preview")
		}
	}
	group := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[{"href":"https://photo.zadn.vn/item.jpg","params":{"preview_thumb":"`+scan+`"}},{"href":"https://photo.zadn.vn/other.jpg"}]}`)
	items := group.Card().Items
	if len(items) != 2 || syntheticItemMessage(group, items[0], 0).Card().PreviewThumb != scan || items[1].PreviewThumb != "" {
		t.Fatal("album preview was dropped or leaked to another item")
	}
}

func TestPhotoInlinePlaceholderReplacedSDL(t *testing.T) {
	testPhotoInlinePlaceholderSDL(t, false)
}

func TestPhotoInlinePlaceholderOriginalFallbackSDL(t *testing.T) {
	testPhotoInlinePlaceholderSDL(t, true)
}

func testPhotoInlinePlaceholderSDL(t *testing.T, originalOnly bool) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	timelineTestReset(t)
	W, H = 940, 670
	live, local, online = false, nil, nil
	initSDL(true)
	defer shutdown()
	old := previews
	defer func() { previews = old }()
	previews = &avatarCache{media: true, want: make(chan avatarRequest, 10), done: make(chan avatarResult, 10), failures: make(map[string]avatarFailure)}
	scan := base64.StdEncoding.EncodeToString(embeddedPhotoTestPayload(2))
	const link = "https://photo.zadn.vn/inline.jpg"
	m := syntheticCard(model.MsgTypePhoto, `{"width":240,"height":230,"href":"`+link+`","previewThumb":"`+scan+`"}`)
	if originalOnly {
		const standard = "https://photo.zadn.vn/standard.jpg"
		const hd = "https://photo.zadn.vn/hd.jpg"
		m = syntheticCard(model.MsgTypePhoto, `{"width":240,"height":230,"href":"`+standard+`","hdUrl":"`+hd+`","oriUrl":"`+link+`","previewThumb":"`+scan+`"}`)
		if c := m.Card(); c.URL != standard || c.HDURL != hd || c.OriginalURL != link {
			t.Fatal("fixture must supply three distinct renditions")
		}
		previews.failures[standard] = avatarFailure{permanent: true}
		previews.failures[hd] = avatarFailure{exhausted: true}
	}
	v := cardView{msg: m, card: m.Card(), mediaH: 230, w: 240, h: 230, state: cardStateLoading}
	rp := rightPanelState{}
	var cached *tex
	paint := func() {
		frame++
		evict()
		fill(0, 0, W, H, 0xffffff)
		v.preparePreview()
		v.drawPhoto(8, 8, 240, cardColors())
		rp.drawMediaTile(300, 8, 98, m, false, false, 0, H, nil, nil)
	}
	pixel := func(x int) color.NRGBA {
		r := rr(x, 37, 1, 1)
		var p [4]byte
		check(api.RenderReadPixels(renderer, &r, rgba32, &p[0], 4))
		return color.NRGBA{R: p[0], G: p[1], B: p[2], A: p[3]}
	}
	for i := 0; i < 6; i++ {
		paint()
		if v.preview != nil || v.state == cardStateReady || len(previews.pending) != 1 || len(previews.want) != 1 {
			t.Fatal("inline placeholder qualified as a full image or scheduled another GET")
		}
		for _, x := range []int{48, 328} {
			p := pixel(x)
			if p.R < 149 || p.R > 175 || p.G < 125 || p.G > 157 || p.B < 108 || p.B > 145 {
				t.Fatalf("missing temporary JPEG at x=%d: %v", x, p)
			}
		}
		tx := textures[key{typ: inlinePhotoTexType, val: scan}]
		if tx == nil || i > 0 && tx != cached {
			t.Fatal("inline canvas recreated while visible")
		}
		cached = tx
		api.RenderPresent(renderer)
	}
	req := <-previews.want
	if req.url != link {
		t.Fatal("inline bytes sent to remote loader")
	}
	img := image.NewNRGBA(image.Rect(0, 0, 240, 230))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: 15, G: 57, B: 204, A: 255}), image.Point{}, draw.Src)
	previews.done <- avatarResult{url: req.url, gen: req.gen, im: img, nativeStill: true}
	previews.collect()
	paint()
	for _, x := range []int{48, 328} {
		if p := pixel(x); p.B < 195 || p.R > 25 {
			t.Fatalf("inline preview covered final photo at x=%d: %v", x, p)
		}
	}
	if v.preview == nil || !v.preview.nativeStill || len(previews.want) != 0 {
		t.Fatal("full image was not reused")
	}
	previews.failures[link] = avatarFailure{permanent: true}
	if pendingPhotoPlaceholder(v.card) != nil {
		t.Fatal("placeholder masked a final error")
	}
	previews.clear()
	if textures[key{typ: inlinePhotoTexType, val: scan}] != nil {
		t.Fatal("placeholder survived cache clear")
	}
}
