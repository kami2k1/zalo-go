package desktop

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"runtime"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func viewerRenewedAlbum(t *testing.T, token string) (inbox.Message, []photoEntry) {
	t.Helper()
	m := syntheticCard(inbox.MsgTypePhotoGroup, fmt.Sprintf(`{"items":[
   {"thumb":"https://photo.zadn.vn/common.png?v=%[1]s","href":"https://photo.zadn.vn/a.png?v=%[1]s","hdUrl":"https://photo.zadn.vn/ha.png?v=%[1]s"},
   {"thumb":"https://photo.zadn.vn/common.png?v=%[1]s","href":"https://photo.zadn.vn/b.png?v=%[1]s","hdUrl":"https://photo.zadn.vn/hb.png?v=%[1]s"}
 ]}`, token))
	m.ThreadID = "u400"
	m.At = 1700000000000
	rows := make([]photoEntry, 2)
	for i := range rows {
		e, ok := buildPhotoEntry(m, i)
		if !ok || e.itemIndex != i || e.kind != model.MsgTypePhoto {
			t.Fatal("invalid album fixture")
		}
		rows[i] = e
	}
	return m, rows
}

func TestViewerIdentityAlbumRefreshDoesNotDuplicateRail(t *testing.T) {
	_, old := viewerRenewedAlbum(t, "before")
	m, fresh := viewerRenewedAlbum(t, "after")
	for i := range old {
		list, at := collectPhotoEntries([]inbox.Message{m}, old[i])
		if len(list) != 2 || at != i || list[at].hdURL != fresh[i].hdURL {
			t.Errorf("index=%d selected=%d rail=%d, want the two renewed photos once", i, at, len(list))
		}
	}
	// Albums from another chat must never be admitted into the open rail.
	other := m
	other.ThreadID = "u401"
	list, at := collectPhotoEntries([]inbox.Message{other}, old[1])
	if len(list) != 2 || at != 1 || list[at].hdURL != old[1].hdURL {
		t.Fatal("unrelated thread replaced a slide")
	}
}

func TestViewerIdentityNeighborCannotBorrowSelectedPixels(t *testing.T) {
	a := photoTestCache(t)
	_, rows := viewerRenewedAlbum(t, "before")
	e := rows[0]
	v := &photoViewer{sample: -1, entry: e, message: e.message, link: e.primaryKey(), full: &tex{w: 100, h: 60}}
	if got := v.railPreview(e); got != v.full {
		t.Fatal("selected photo should retain its own image")
	}
	other := e
	other.message.ID = "991"
	for _, neighbor := range []photoEntry{rows[1], other} {
		if got := v.railPreview(neighbor); got == v.full {
			t.Errorf("another item reused full pixels, item=%d same ID=%t", neighbor.itemIndex, neighbor.message.ID == e.message.ID)
		}
	}
	if len(a.want) != 1 {
		t.Errorf("common thumbnail should be queued once, got %d requests", len(a.want))
	}
}

func TestViewerIdentityRailPromotesInFlightImage(t *testing.T) {
	a := photoTestCache(t)
	_, rows := viewerRenewedAlbum(t, "before")
	e := rows[0]
	v := &photoViewer{sample: -1}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if !a.enqueueImageRequest(e.hdURL, ctx) {
		t.Fatal("no pending full image")
	}
	pending := <-a.want
	a.prefetch.requests = map[string]imagePrefetchRequest{e.hdURL: {gen: pending.gen, cancel: cancel}}
	for range 60 {
		frame++
		if tx := v.railPreview(e); tx != nil {
			t.Fatal("no pixels available yet")
		}
	}
	if len(a.want) != 0 || !a.previewVisible(e.hdURL) || len(a.prefetch.requests) != 0 {
		t.Fatalf("rail queued %d redundant images, pending visible=%t prefetch=%d", len(a.want), a.previewVisible(e.hdURL), len(a.prefetch.requests))
	}
	a.done <- avatarResult{url: e.hdURL, gen: pending.gen, im: image.NewNRGBA(image.Rect(0, 0, 320, 180)), nativeStill: true}
	a.collect()
	if got := v.railPreview(e); got == nil || got.w != 320 || len(a.want) != 0 {
		t.Fatal("rail failed to retain the eventual HD preview")
	}
}

func TestViewerIdentityRailReusesOriginal(t *testing.T) {
	a := photoTestCache(t)
	_, rows := viewerRenewedAlbum(t, "before")
	e := rows[0]
	e.originalURL = "https://photo.zadn.vn/original.png"
	good := &tex{w: 400, h: 320}
	textures[a.key(e.originalURL)] = good
	v := &photoViewer{sample: -1}
	if v.railPreview(e) != good || len(a.want) != 0 {
		t.Fatal("rail refetched despite exact original already in cache")
	}
}

func TestViewerIdentityRapidSwitchPixelsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	timelineTestReset(t)
	W, H = 720, 460
	initSDL(true)
	defer shutdown()
	_, rows := viewerRenewedAlbum(t, "before")
	v := &photoViewer{sample: -1, link: rows[0].primaryKey()}
	defer v.cleanupResources()
	for i := range 20 {
		frame++
		evict()
		v.entry = rows[i%2]
		v.message = v.entry.message
		im := image.NewNRGBA(image.Rect(0, 0, 120+i, 120+i))
		c := color.NRGBA{R: 221, A: 255}
		if i%2 == 1 {
			c = color.NRGBA{B: 214, A: 255}
		}
		for j := 0; j < len(im.Pix); j += 4 {
			im.Pix[j], im.Pix[j+2], im.Pix[j+3] = c.R, c.B, c.A
		}
		// Move a transparent window between left and right on every
		// switch. It must reveal the white canvas, never the prior frame.
		center := im.Rect.Dx() / 4
		transparentX := 21
		if i%2 == 1 {
			center = im.Rect.Dx() * 3 / 4
			transparentX = 64
		}
		for y := im.Rect.Dy() / 3; y < im.Rect.Dy()*2/3; y++ {
			for x := center - 10; x <= center+10; x++ {
				im.SetNRGBA(x, y, color.NRGBA{})
			}
		}
		v.setPixels(im)
		if v.failed {
			t.Fatal("upload failed")
		}
		fill(0, 0, 120, 120, 0xffffff)
		drawPreviewCoverRounded(v.full, 0, 0, 86, 86, 4, 4, 4, 4)
		captured := r4CaptureRect(t, rr(0, 0, 86, 86))
		got := captured.NRGBAAt(43, 43)
		if got.R != c.R || got.B != c.B {
			t.Fatalf("stale rounded pixels at switch %d: got %v, want %v", i, got, c)
		}
		if transparent := captured.NRGBAAt(transparentX, 43); transparent.R != 255 || transparent.G != 255 || transparent.B != 255 {
			t.Fatalf("previous slide showed through transparency at switch %d: %v", i, transparent)
		}
		api.RenderPresent(renderer)
	}
}

func TestViewerIdentityPanelRefreshSelectsSameAlbumItem(t *testing.T) {
	photoTestCache(t)
	online = nil
	groups = &groupView{rows: []inbox.Row{{ID: "u400", Direct: true}}}
	_, old := viewerRenewedAlbum(t, "before")
	m, fresh := viewerRenewedAlbum(t, "after")
	src := &panelPhotoSource{thread: "u400", page: []inbox.Message{m}}
	for i, cur := range old {
		list, at := src.neighbors(cur)
		if len(list) != 2 || at != i || list[at].stdURL != fresh[i].stdURL {
			t.Errorf("panel did not retain item %d across renewal: index=%d len=%d", i, at, len(list))
		}
	}
	for _, bad := range []func(*photoEntry){
		func(e *photoEntry) { e.message.ThreadID = "401" },
		func(e *photoEntry) { e.message.UID = "999" },
		func(e *photoEntry) { e.message.ClientID = "999" },
		func(e *photoEntry) { e.message.ID = "999" },
		func(e *photoEntry) { e.itemIndex = 9 },
	} {
		e := fresh[0]
		bad(&e)
		if _, at := src.neighbors(e); at != -1 {
			t.Error("matching thumb overrode a conflicting record")
		}
	}
}

func TestViewerIdentitySliderNeverDropsAnEvictionKeySDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	timelineTestReset(t)
	W, H = 720, 460
	initSDL(true)
	defer shutdown()
	ch := make(chan viewerThumbResult, 1)
	v := &photoViewer{sample: -1, railThumbCh: ch}
	defer v.cleanupResources()
	for i := range viewerRailThumbLimit * 4 {
		if i >= viewerRailThumbLimit {
			v.link = v.railThumbOrder[0]
		}
		key := fmt.Sprintf("https://photo.zadn.vn/rail/%d.png", i)
		ch <- viewerThumbResult{key: key, im: image.NewNRGBA(image.Rect(0, 0, 20, 20))}
		if !v.collectRailThumbs() {
			t.Fatal("missing rail upload")
		}
		if v.link != "" && v.railThumbs[v.link] == nil {
			t.Fatal("active thumbnail evicted")
		}
		if len(v.railThumbs) > viewerRailThumbLimit || len(v.railThumbs) != len(v.railThumbOrder) {
			t.Fatalf("eviction lost ownership after upload %d, map=%d order=%d", i, len(v.railThumbs), len(v.railThumbOrder))
		}
	}
}
