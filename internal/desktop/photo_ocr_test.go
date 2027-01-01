package desktop

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func samplePhotoOCRScan() photoOCRScan {
	return photoOCRScan{Width: 100, Height: 80, Lines: [][]photoOCRWord{
		{{Text: "Xin ", Box: image.Rect(5, 10, 29, 25)}, {Text: "chào  ", Box: image.Rect(30, 10, 65, 25)}},
		{{Text: "Dòng hai ", Box: image.Rect(8, 40, 55, 60)}},
	}}
}

// Keep pointer, menu and keyboard tests independent of SQLite and file
// handles. Only archive navigation and history-clear cases need an actual DB.
func photoOCRFixture(t *testing.T, archiveRequired bool) (*photoViewer, *archive, *sync.WaitGroup) {
	t.Helper()
	if archiveRequired {
		return photoNeighborFixture(t)
	}
	photoTestCache(t)
	saved, oldGallery, oldLink := viewer, gallery, expandedPhoto
	s := inbox.NewPrivate()
	s.Describe("101", "A", 2)
	wg := new(sync.WaitGroup)
	online = &network{ctx: t.Context(), wg: wg, hidden: knownHiddenState()}
	t.Cleanup(func() {
		if viewer != nil && viewer != saved {
			viewer.cleanupResources()
		}
		wg.Wait()
		s.Close()
		viewer, gallery, expandedPhoto = saved, oldGallery, oldLink
	})
	m := syntheticAlbumPhoto("150", "", 0, 0, 420, 320, true, "", false, false)
	m.ThreadID, m.At = "101", 150000
	e, ok := buildPhotoEntry(m, -1)
	if !ok {
		t.Fatal("missing synthetic photo")
	}
	selected = 0
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "101"}}, page: []inbox.Message{m}}
	v := &photoViewer{sample: -1, zoom: viewerMinZoom, message: m, entry: e, link: e.primaryKey()}
	viewer, gallery, expandedPhoto = v, -1, v.link
	return v, nil, wg
}

func installPhotoOCRTestBackend(t *testing.T) {
	t.Helper()
	scan, available, prepare, settings := photoViewerOCRFn, photoViewerOCRAvailable, photoViewerOCRPrepare, photoViewerOCRSettings
	t.Cleanup(func() {
		photoViewerOCRFn, photoViewerOCRAvailable, photoViewerOCRPrepare, photoViewerOCRSettings = scan, available, prepare, settings
	})
	photoViewerOCRAvailable = func() bool { return true }
	photoViewerOCRPrepare = func() {}
	photoViewerOCRSettings = func() (bool, int, bool) { return true, 50, false }
	photoViewerOCRFn = func(context.Context, *image.NRGBA) (photoOCRScan, error) { return samplePhotoOCRScan(), nil }
}

func waitPhotoOCRReady(t *testing.T, v *photoViewer) {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		v.pollOCR()
		if v.ocrReady(v.ocr) {
			return
		}
		if v.ocr == nil || v.ocr.status >= ocrEmpty {
			break
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("expected recognized text on the current photo")
}

func TestPhotoOCRNeverBlocksPaintOrLeaksAcrossSlides(t *testing.T) {
	installPhotoOCRTestBackend(t)
	v, _, wg := photoOCRFixture(t, false)
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	v.lastPixels.Pix[0] = 91
	var calls atomic.Int32
	started := make(chan struct{}, 2)
	done := make(chan byte, 1)
	photoViewerOCRFn = func(ctx context.Context, im *image.NRGBA) (photoOCRScan, error) {
		calls.Add(1)
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 28*time.Second || time.Until(deadline) > 30*time.Second {
			t.Error("expected independent 30s scan deadline")
		}
		started <- struct{}{}
		select {
		case <-ctx.Done():
			done <- im.Pix[0]
		case <-time.After(2 * time.Second):
			return photoOCRScan{}, errors.New("viewer blocked the SDL thread")
		}
		return samplePhotoOCRScan(), nil
	}
	begin := time.Now()
	v.pollOCR()
	v.runOCR()
	if time.Since(begin) > 500*time.Millisecond {
		t.Fatal("OCR ran inline")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no worker")
	}
	if v.pollOCR() || !v.toolbar()[3].disabled || calls.Load() != 1 {
		t.Fatal("OCR reentered or blocked the viewer")
	}
	v.lastPixels.Pix[0] = 12
	v.cleanupResources()
	wg.Wait()
	select {
	case b := <-done:
		if b != 91 {
			t.Fatal("worker observed a live or wiped frame")
		}
	default:
		t.Fatal("worker was not cancelled")
	}
	if v.pollOCR() || modalTitle != "" {
		t.Fatal("closed viewer surfaced a stale result")
	}
}

func TestPhotoOCRResultCannotReplaceAnotherModal(t *testing.T) {
	installPhotoOCRTestBackend(t)
	v, _, wg := photoOCRFixture(t, false)
	v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
	v.pollOCR()
	confirm("Other", "keep", nil)
	wg.Wait()
	if !v.pollOCR() || modalTitle != "Other" || modalText != "keep" || !v.ocrReady(v.ocr) {
		t.Fatal("unrelated dialog lost")
	}
	modalTitle, modalText = "", ""
	online = nil
	v.pollOCR()
	if modalTitle != "" || v.ocr != nil || len(v.ocrCache.entries) > 0 {
		t.Fatal("account change exposed old result")
	}
}

func TestPhotoOCRSupportEmptyAndFailure(t *testing.T) {
	for _, mode := range []string{"timeout", "invalid", "empty", "disabled", "video", "unavailable", "prewarm"} {
		t.Run(mode, func(t *testing.T) {
			installPhotoOCRTestBackend(t)
			v, _, wg := photoOCRFixture(t, false)
			v.lastPixels = image.NewNRGBA(image.Rect(0, 0, 8, 8))
			v.entry.caption = "caption"
			var prepared int
			photoViewerOCRPrepare = func() { prepared++ }
			photoViewerOCRAvailable = func() bool { return mode != "unavailable" && mode != "prewarm" }
			photoViewerOCRSettings = func() (bool, int, bool) { return mode != "disabled", 50, false }
			if mode == "video" {
				v.entry.kind = model.MsgTypeVideo
			}
			var calls atomic.Int32
			photoViewerOCRFn = func(ctx context.Context, im *image.NRGBA) (photoOCRScan, error) {
				calls.Add(1)
				switch mode {
				case "timeout":
					return photoOCRScan{}, context.DeadlineExceeded
				case "invalid":
					return photoOCRScan{Width: 1, Height: 1, Lines: [][]photoOCRWord{{{Text: "outside", Box: image.Rect(1, 1, 3, 3)}}}}, nil
				case "prewarm":
					return samplePhotoOCRScan(), nil
				}
				return photoOCRScan{}, nil
			}
			v.pollOCR()
			wg.Wait()
			v.pollOCR()
			v.runOCR()
			if modalTitle != "" || modalText == v.entry.caption || v.ocrReady(v.ocr) {
				t.Fatal("unexpected result or modal")
			}
			a, show := v.ocrAction()
			switch mode {
			case "disabled", "video":
				if show || prepared != 0 || calls.Load() != 0 {
					t.Fatal("ineligible image started OCR")
				}
			case "unavailable", "prewarm":
				if show || prepared != 1 || calls.Load() != 0 {
					t.Fatal("unsupported platform exposed action or scanned")
				}
				if mode == "prewarm" {
					photoViewerOCRAvailable = func() bool { return true }
					waitPhotoOCRReady(t, v)
					if prepared != 1 || calls.Load() != 1 {
						t.Fatal("duplicated probe or scan")
					}
				}
			default:
				if !show || !a.disabled || calls.Load() != 1 {
					t.Fatal("empty or failed scan was actionable or restarted")
				}
				if (mode == "timeout") != (v.ocr.status == ocrFailed) {
					t.Fatal("wrong scan state")
				}
			}
		})
	}
}

func TestPhotoOCRRevokedContentCannotBeCopied(t *testing.T) {
	for _, detached := range []bool{false, true} {
		window := "inline"
		if detached {
			window = "detached"
		}
		for _, kind := range []string{"control", "close", "hidden", "policy", "client", "removed", "cleared", "revision", "recall", "delete", "expired", "revision-same-size"} {
			for _, step := range []string{"queued", "visible"} {
				t.Run(window+"/"+step+"/"+kind, func(t *testing.T) {
					resetMultiWinTestState(t)
					installHeadlessDrawStub(t)
					installPhotoOCRTestBackend(t)
					v, a, wg := photoOCRFixture(t, detached || kind == "cleared")
					oldPolicy, oldOverlay := policyForThread("101"), ptvOverlay
					t.Cleanup(func() {
						if viewer == v {
							closePhoto()
						}
						setThreadPolicy("101", oldPolicy)
						ptvOverlay = oldOverlay
					})
					if detached {
						ptvSubWin = &sdlSubWindow{windowID: 333, kind: subWinPhoto, w: 950, h: 640, dpiScale: 1, focused: true}
						registerSubWindow(ptvSubWin)
						ptvOverlay = ptvOverlayState{}
						v.startNeighbors(0)
						wg.Wait()
					}
					var copied string
					api.SetClipboardText = func(s string) int32 { copied = s; return 0 }
					v.setPixels(image.NewNRGBA(image.Rect(0, 0, 100, 80)))
					v.lastMediaRect = image.Rect(20, 100, 520, 500)
					pollPhoto()
					wg.Wait()
					before := v.ocr
					if before == nil || before.status != ocrScanning {
						t.Fatal("no queued result")
					}
					var copyAction func()
					if step == "visible" {
						pollPhoto()
						if !v.ocrReady(v.ocr) || !v.ocrKeyDown('a') {
							t.Fatal("selection unavailable")
						}
						var b menuBuilder
						v.addOCRCopy(&b, false)
						if len(b.items) != 1 {
							t.Fatal("missing copy action")
						}
						copyAction = b.items[0].entry.action
					}
					switch kind {
					case "close":
						closePhoto()
					case "hidden":
						online.hidden.ready = false
					case "policy":
						setBlockSharingPolicy("101", true)
					case "client":
						online.c, _ = newBoardTestClient(t, "901", nil)
					case "removed":
						groups.rows[0].Removed = true
					case "cleared":
						if err := a.ClearHistoryThrough("101", inbox.DeletionBoundary{At: v.message.At, ID: v.message.ID}); err != nil {
							t.Fatal(err)
						}
					case "revision", "revision-same-size":
						w := 200
						if kind == "revision-same-size" {
							w = 100
						}
						v.setPixels(image.NewNRGBA(image.Rect(0, 0, w, 80)))
						if kind == "revision" {
							v.hdMode, v.hdLoaded, v.loadedSource = true, true, "synthetic-hd"
						}
					case "recall":
						groups.store.Recall("101", model.ID(v.message.ID))
					case "delete":
						groups.store.DeleteForMe("101", model.ID(v.message.ID))
					case "expired":
						v.message.Expired = true
					}
					// A stale menu callback may run before the next UI tick.
					if copyAction != nil {
						copyAction()
					}
					pollPhoto()
					wg.Wait()
					if kind == "control" {
						if !v.ocrReady(before) {
							t.Fatal("current result rejected")
						}
						v.ocrKeyDown('a')
						v.ocrKeyDown('c')
						if copied != "Xin chào\nDòng hai" {
							t.Fatalf("clipboard=%q", copied)
						}
					} else {
						if copyAction != nil {
							copyAction()
						}
						if v.ocrReady(before) || copied != "" || v.ocrSelectedText() != "" || modalTitle != "" || ptvOverlay.modalText != "" {
							t.Fatal("stale result remained selectable")
						}
					}
				})
			}
		}
	}
}

func TestPhotoOCRSelectionKeyboardAndMouse(t *testing.T) {
	installHeadlessDrawStub(t)
	installPhotoOCRTestBackend(t)
	v, _, _ := photoOCRFixture(t, false)
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 100, 80)))
	v.zoom = viewerMinZoom
	v.lastMediaRect = image.Rect(120, 140, 620, 540)
	waitPhotoOCRReady(t, v)
	var copied string
	api.SetClipboardText = func(s string) int32 { copied = s; return 0 }
	v.keyWithMods('a', true, false)
	v.keyWithMods('c', true, false)
	if copied != "Xin chào\nDòng hai" || v.ocr.dim {
		t.Fatalf("Ctrl+A/C outside dim mode=%q", copied)
	}
	v.runOCR()
	a, show := v.ocrAction()
	if !show || !a.on || a.disabled {
		t.Fatal("button did not toggle the overlay")
	}
	for r := 0; r < 4; r++ {
		v.rotation = r
		l := v.layoutOCR()
		p1, p2 := l.words[1].box.Min.Add(image.Pt(3, 3)), l.words[2].box.Min.Add(image.Pt(3, 3))
		v.click(p1.X, p1.Y, true)
		photoViewerMouseUp()
		if got := v.ocrSelectedText(); got != "chào" || v.zoom != viewerMinZoom {
			t.Fatalf("rotation=%d double click=%q zoom=%d", r, got, v.zoom)
		}
		v.click(p2.X, p2.Y, false)
		photoViewerMotion(p1.X, p1.Y, true)
		photoViewerMouseUp()
		v.keyWithMods('c', true, false)
		if copied != "chào\nDòng hai" || v.dragging {
			t.Fatalf("rotation=%d drag copied=%q", r, copied)
		}
		l.makeMask()
		for _, b := range l.mask {
			for _, line := range l.lines {
				if line.Overlaps(b) {
					t.Fatal("dimmed recognized text")
				}
			}
		}
		v.drawOCR()
	}
	v.rotation = 0
	v.lastMediaRect = image.Rect(80, 80, 1080, 880)
	if !v.layoutOCR().words[0].box.Eq(image.Rect(130, 180, 370, 330)) {
		t.Fatal("layout ignored pan or zoom")
	}
}

func TestPhotoOCRMenuAndTokens(t *testing.T) {
	installHeadlessDrawStub(t)
	installPhotoOCRTestBackend(t)
	v, _, _ := photoOCRFixture(t, false)
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 100, 80)))
	v.zoom = viewerMinZoom
	v.lastMediaRect = image.Rect(120, 140, 620, 540)
	waitPhotoOCRReady(t, v)
	defer closeMenu()
	v.ocrKeyDown('a')
	if !photoViewerRightClick(190, 220) || !slices.Equal(menusLabels(), []string{photoOCRCopySelection}) {
		t.Fatalf("unexpected selection menu %v", menusLabels())
	}
	closeMenu()
	photoViewerOCRSettings = func() (bool, int, bool) { return true, 50, true }
	if !photoViewerRightClick(190, 220) || !strings.HasPrefix(strings.Join(menusLabels(), "|"), "Copy|Copy nội dung đã chọn|Trích xuất văn bản") {
		t.Fatalf("unexpected media menu %v", menusLabels())
	}
	for text, want := range map[string]string{"www.example.com": "Copy link", "abc@example.com": "Copy email", "0901234567": "Copy số 0901234567", "https://example.com và chữ": photoOCRCopySelection, "(www.example.com)": photoOCRCopySelection, "file:///tmp/text": photoOCRCopySelection} {
		if label, _ := photoOCRTarget(text); label != want {
			t.Errorf("%s matched %q", text, label)
		}
	}
}

func TestPhotoOCRSessionCache(t *testing.T) {
	installHeadlessDrawStub(t)
	installPhotoOCRTestBackend(t)
	v, _, wg := photoOCRFixture(t, false)
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 100, 80)))
	var calls atomic.Int32
	photoViewerOCRFn = func(context.Context, *image.NRGBA) (photoOCRScan, error) {
		calls.Add(1)
		return samplePhotoOCRScan(), nil
	}
	waitPhotoOCRReady(t, v)
	v.runOCR()
	v.stopOCR()
	v.pollOCR()
	if calls.Load() != 1 || !v.ocrReady(v.ocr) || v.ocr.dim {
		t.Fatal("cached slide rescanned or retained foreground state")
	}
	v.setPixels(image.NewNRGBA(image.Rect(0, 0, 100, 80)))
	v.pollOCR()
	wg.Wait()
	v.pollOCR()
	if calls.Load() != 2 {
		t.Fatal("identical-size replacement reused old result")
	}
	c := v.ocrCache
	key := v.ocr.key
	other := key
	other.mid = "different"
	c.remember(other, samplePhotoOCRScan(), 2)
	c.lookup(key)
	third := key
	third.mid = "third"
	c.remember(third, samplePhotoOCRScan(), 2)
	if _, ok := c.lookup(other); ok || len(c.entries) != 2 {
		t.Fatal("wrong least recently used slide evicted")
	}
	closePhoto()
	if v.ocrCache != nil || v.ocr != nil {
		t.Fatal("closed viewer retained OCR")
	}
}
