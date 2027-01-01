package desktop

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type photoActionProbe struct {
	entries []photoEntry
	pixels  []byte
	links   []string
	texts   int
	dir     string
}

func setupPhotoActionProbe(t *testing.T) *photoActionProbe {
	t.Helper()
	m, items := viewerRenewedAlbum(t, "before")
	v := failureViewer(t, items[0], func(string) int { return 404 })
	v.message = m
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	v.lastPixels.Pix[0] = 201
	v.hdMode, v.hdLoaded = false, false
	groups = &groupView{rows: []inbox.Row{{ID: "u400", Direct: true}}, page: []inbox.Message{m}}
	online.hidden = knownHiddenState()
	selected = 0
	p := &photoActionProbe{entries: items, dir: t.TempDir()}
	oldPicker := pickMediaSaveFile
	pickMediaSaveFile = func(name, _ string, done func(string, error)) { done(filepath.Join(p.dir, name), nil) }
	t.Cleanup(func() { pickMediaSaveFile = oldPicker })
	t.Setenv("USERPROFILE", p.dir)
	t.Setenv("HOME", p.dir)
	oldCopy, oldText, oldPaths := viewerCopyPixelsFn, api.SetClipboardText, viewerSavedPaths
	viewerSavedPaths = make(map[string]string)
	viewerCopyPixelsFn = func(im *image.NRGBA) error {
		p.pixels = append(p.pixels, im.Pix[0])
		return nil
	}
	api.SetClipboardText = func(string) int32 { p.texts++; return 0 }
	t.Cleanup(func() {
		online.wg.Wait()
		drainSDLQueue()
		cancelPhotoCopy()
		viewerCopyPixelsFn, api.SetClipboardText, viewerSavedPaths = oldCopy, oldText, oldPaths
	})
	data := makeSolidPNG(t, 44, 30, color.NRGBA{R: 77, A: 255})
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		p.links = append(p.links, r.URL.String())
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header), Request: r, ContentLength: int64(len(data))}, nil
	})}
	return p
}

func photoRailContext(t *testing.T, index int) {
	t.Helper()
	closeMenu()
	entries, _ := viewer.neighborEntries()
	items, _ := viewer.layoutRail(entries, len(entries))
	for _, it := range items {
		if it.isHeader || entries[it.idx].itemIndex != index {
			continue
		}
		if !photoViewerRightClick(viewer.canvasWidth(len(entries))+40, viewerHeaderH+it.y-viewer.railScroll+it.h/2) || menuKindTag != "ptv" {
			t.Fatal("could not open rail context menu")
		}
		return
	}
	t.Fatal("missing album item")
}

func pickPhotoMenu(t *testing.T, label string) {
	t.Helper()
	idx := slices.Index(menusLabels(), label)
	if idx < 0 || menuMeta[idx].disabled || menuItems[idx].action == nil {
		t.Fatalf("missing or disabled action %q", label)
	}
	action := menuItems[idx].action
	closeMenu()
	action()
}

func TestPhotoEntryActionsCopyRailUsesItsOwnPixels(t *testing.T) {
	p := setupPhotoActionProbe(t)
	photoRailContext(t, 1)
	pickPhotoMenu(t, "Copy")
	online.wg.Wait()
	drainSDLQueue()
	if p.texts != 0 || !slices.Equal(p.pixels, []byte{77}) || !slices.Equal(p.links, []string{p.entries[1].hdURL}) || viewer.entry.itemIndex != 0 {
		t.Fatalf("copy used another slide, pixels=%v requests=%v texts=%d", p.pixels, p.links, p.texts)
	}
}

func TestPhotoEntryActionsOnlyMainMenuHasOCR(t *testing.T) {
	installPhotoOCRTestBackend(t)
	setupPhotoActionProbe(t)
	for _, index := range []int{0, 1} {
		photoRailContext(t, index)
		if menusHasLabel("Trích xuất văn bản") {
			t.Errorf("rail %d exposes OCR for the main canvas", index)
		}
	}
	closeMenu()
	if !photoViewerRightClick(W/2, H/2) || !menusHasLabel("Trích xuất văn bản") {
		t.Fatal("main-image menu lost OCR")
	}
}

func TestPhotoEntryActionsDownloadRailIndependentOfStageQuality(t *testing.T) {
	p := setupPhotoActionProbe(t)
	photoRailContext(t, 1)
	pickPhotoMenu(t, "Lưu về máy")
	waitAlbumDownload(t)
	if !pollPhotoLocked() || !slices.Equal(p.links, []string{p.entries[1].hdURL}) {
		t.Fatalf("neighbor download inherited stage quality, got %v", p.links)
	}
	dst := viewerDownloadedPath(p.entries[1])
	if dst == "" || filepath.Dir(dst) != p.dir || viewerDownloadedPath(p.entries[0]) != "" {
		t.Fatalf("wrong download target, status=%q", viewer.dlStatus)
	}
}

func TestPhotoEntryActionsCopyMessageNeverCopiesText(t *testing.T) {
	p := setupPhotoActionProbe(t)
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/s.jpg","hdUrl":"https://photo.zadn.vn/hd.jpg","thumb":"https://photo.zadn.vn/t.jpg"}`)
	m.ThreadID = "u400"
	copyMessageImageAction(m)
	online.wg.Wait()
	drainSDLQueue()
	if p.texts != 0 || !slices.Equal(p.pixels, []byte{77}) || !slices.Equal(p.links, []string{m.Card().HDURL}) {
		t.Fatalf("expected real clipboard image, pixels=%v requests=%v text=%d", p.pixels, p.links, p.texts)
	}
}

func TestPhotoEntryActionsClipboardErrorNeverFallsBackToLink(t *testing.T) {
	p := setupPhotoActionProbe(t)
	viewerCopyPixelsFn = func(*image.NRGBA) error { return errors.New("clipboard busy") }
	if viewer.copyCurrentImage() || p.texts != 0 || strings.Contains(toast, "Đã sao chép") {
		t.Fatalf("copy failed but reported success, text=%d status=%q", p.texts, toast)
	}
}

func TestPhotoEntryActionsLoadInProgressSharesViewerRequest(t *testing.T) {
	p := setupPhotoActionProbe(t)
	v := viewer
	v.lastPixels = nil
	v.pending = make(chan viewerFetchResult)
	if !v.copyCurrentImage() || len(p.links) != 0 || len(p.pixels) != 0 || p.texts != 0 {
		t.Fatal("copy started an extra transfer or finished without native pixels")
	}
	v.pending = nil
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 11, 9))
	v.lastPixels.Pix[0] = 92
	pollPhotoLocked()
	if !slices.Equal(p.pixels, []byte{92}) || len(p.links) != 0 || p.texts != 0 {
		t.Fatalf("copy did not consume viewer result once, pixels=%v", p.pixels)
	}
	pollPhotoLocked()
	if len(p.pixels) != 1 {
		t.Fatal("repaint started another copy")
	}
}

func TestPhotoEntryActionsCachedNativeStillAndThumbnailOnly(t *testing.T) {
	p := setupPhotoActionProbe(t)
	e := p.entries[1]
	im := image.NewNRGBA(image.Rect(0, 0, 11, 9))
	im.Pix[0] = 87
	textures[previews.key(e.hdURL)] = &tex{nativeStill: true, srcNRGBA: im}
	photoRailContext(t, 1)
	pickPhotoMenu(t, "Copy")
	if !slices.Equal(p.pixels, []byte{87}) || len(p.links) != 0 || im.Pix[0] != 87 {
		t.Fatal("copy discarded or changed cached native photo")
	}
	e.stdURL, e.hdURL, e.originalURL = "", "", ""
	if mediaURL(e.downloadURL(true)) || copyPhotoEntry(e, viewer) || len(p.pixels) != 1 || p.texts != 0 {
		t.Fatal("a standalone thumbnail became a full-resolution result")
	}
}

func TestPhotoEntryActionsRecheckLateClipboardAccess(t *testing.T) {
	for _, mode := range []string{"closed", "thread-removed", "locked", "blocked", "new-text", "new-image", "other-profile"} {
		t.Run(mode, func(t *testing.T) {
			p := setupPhotoActionProbe(t)
			v := viewer
			owner := online
			oldTransport := http.DefaultClient.Transport
			begin, release := make(chan struct{}), make(chan struct{})
			http.DefaultClient.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
				close(begin)
				<-release
				return oldTransport.RoundTrip(r)
			})
			if !copyPhotoEntry(p.entries[1], v) {
				t.Fatal("failed to start copy")
			}
			select {
			case <-begin:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("request did not start")
			}
			var want []byte
			texts := 0
			switch mode {
			case "closed":
				v.cleanupResources()
			case "thread-removed":
				groups.rows[0].Removed = true
			case "locked":
				screenLock.mode = "locked"
			case "blocked":
				old := policyForThread("u400")
				defer setThreadPolicy("u400", old)
				setBlockSharingPolicy("u400", true)
			case "new-text":
				copyText("new")
				texts = 1
			case "new-image":
				v.copyCurrentImage()
				want = []byte{201}
			case "other-profile":
				online = &network{hidden: knownHiddenState()}
				defer func() { online = owner }()
			}
			close(release)
			owner.wg.Wait()
			drainSDLQueue()
			if !slices.Equal(p.pixels, want) || p.texts != texts || pendingPhotoCopy != nil {
				t.Fatalf("stale copy result. pixels=%v texts=%d", p.pixels, p.texts)
			}
		})
	}
}

func TestPhotoEntryActionsAlbumMenuUsesHitInsteadOfFirstChild(t *testing.T) {
	p := setupPhotoActionProbe(t)
	m := p.entries[0].message
	old, oldFrame := cardHits, cardHitsFrame
	defer func() { cardHits, cardHitsFrame = old, oldFrame }()
	cardHits = nil
	recordCardHit(cardSubHit{x: 400, y: 301, w: 100, h: 100, parentMsg: m, index: 1, action: "album_photo"})
	messageMenu(m, 404, 306)
	pickPhotoMenu(t, "Copy hình ảnh")
	online.wg.Wait()
	drainSDLQueue()
	if !slices.Equal(p.pixels, []byte{77}) || !slices.Equal(p.links, []string{p.entries[1].hdURL}) || p.texts != 0 {
		t.Fatalf("wrong chat menu child, pixels=%v requests=%v texts=%d", p.pixels, p.links, p.texts)
	}
	m.ThreadID = "u401"
	if _, ok := albumPhotoAtMenu(m, m.Card(), 404, 306); ok {
		t.Fatal("stale hit from another chat accepted")
	}
}

func TestPhotoEntryActionsRejectOversizeAndThumbOnly(t *testing.T) {
	p := setupPhotoActionProbe(t)
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/s.jpg","params":{"width":8001,"height":200}}`)
	m.ThreadID = "u400"
	copyMessageImageAction(m)
	viewer.entry.stdURL, viewer.entry.hdURL, viewer.entry.originalURL = "", "", ""
	if viewer.copyCurrentImage() || mediaURL(viewer.downloadEntryURL(viewer.entry)) {
		t.Fatal("stage treated its small preview as the original")
	}
	online.wg.Wait()
	drainSDLQueue()
	if len(p.pixels) != 0 || len(p.links) != 0 || p.texts != 0 {
		t.Fatalf("unsupported copy produced a request or clipboard side effect: %+v", p)
	}
}

func TestPhotoEntryActionsHDNeedsTwoDifferentSources(t *testing.T) {
	const hd = "https://photo.zadn.vn/jxl/a.jxl?jxlstatus=1"
	e := photoEntry{kind: model.MsgTypePhoto, hdURL: hd, thumb: "https://photo.zadn.vn/preview.jpg"}
	if e.hasDistinctHD() {
		t.Fatal("thumbnail cannot be the standard quality switch")
	}
	e.stdURL = "https://photo.zadn.vn/jpg/a.jpg"
	if e.hasDistinctHD() {
		t.Fatal("two aliases to the same rendition enabled HD switch")
	}
	e.stdURL = "https://photo.zadn.vn/standard.jpg"
	if !e.hasDistinctHD() {
		t.Fatal("two different sources should enable HD switch")
	}
}

func TestPhotoEntryActionsRefreshedOriginalAndUnavailablePixels(t *testing.T) {
	installPhotoOCRTestBackend(t)
	p := setupPhotoActionProbe(t)
	v := viewer
	v.entry.originalURL = "https://photo.zadn.vn/original.jpg"
	v.loadedSource = v.entry.originalURL
	v.hdLoaded, v.hdMode = true, true
	if got := v.downloadEntryURL(v.entry); got != v.loadedSource {
		t.Errorf("current slide lost its loaded original, got %s", got)
	}
	if got := v.downloadEntryURL(p.entries[1]); got != p.entries[1].hdURL {
		t.Errorf("neighbor inherited another slide's original, got %s", got)
	}
	v.lastPixels = nil
	if !v.toolbar()[3].disabled {
		t.Error("cannot run OCR yet")
	}
	if !photoViewerRightClick(W/2, H/2) {
		t.Fatal("missing image menu")
	}
	idx := slices.Index(menusLabels(), "Trích xuất văn bản")
	if idx < 0 || !menuMeta[idx].disabled {
		t.Fatal("menu allowed OCR without pixels")
	}
}
