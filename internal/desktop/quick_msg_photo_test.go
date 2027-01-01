package desktop

import (
	"bytes"
	"errors"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"zalo-go/internal/inbox"
)

func TestQuickMsgPhotoSizeLimitIsIndependent(t *testing.T) {
	path := acctToolMakePNGFile(t, t.TempDir(), "boundary.png", 30, 12)
	if err := os.Truncate(path, quickMsgMaxPhotoBytes); err != nil {
		t.Fatal(err)
	}
	var d quickMsgDraft
	if err := d.selectPhoto(path); err != nil {
		t.Fatal("10 MiB quick photo was rejected", err)
	}
	if _, err := inspectAttachment(path, true); err == nil {
		t.Fatal("general file limit was changed")
	}
	if err := os.Truncate(path, quickMsgMaxPhotoBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := d.selectPhoto(path); err == nil {
		t.Fatal("oversized quick photo was allowed")
	}
}

func TestQuickMsgPhotoSelectionAndSendSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetComposerP6BState(t)
	screenshotFixture(t)
	resetAccountToolsCache()
	defer resetAccountToolsCache()
	live = false
	initSDL(true)
	defer shutdown()
	focusMainSDLFixture(t)
	live = true
	selected = 1
	online.requests = make(chan operation, 4)
	const raw = "https://photo.zadn.vn/wide.png"
	const hd = "https://photo.zadn.vn/hd.jpg"
	const normal = "https://photo.zadn.vn/normal.jpg"
	const thumb = "https://photo.zadn.vn/preview.jpg"
	data := makeMediaTestPNG(t, 994, 187, color.NRGBA{G: 99, A: 255})
	var reads, posts int
	prev := http.DefaultClient
	defer func() { http.DefaultClient = prev }()
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		reads++
		if r.Method != "GET" || r.URL.String() != raw || r.Header.Get("Cookie") != "" {
			t.Fatalf("wrong source request: %s %s", r.Method, r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Header: make(http.Header), Request: r}, nil
	})}
	online.c = makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		posts++
		if r.URL.Path != "/api/message/photo" {
			t.Fatalf("wrong send route: %s", r.URL.Path)
		}
		params := bizRequestParams(t, r)
		if params["width"] != float64(994) || params["height"] != float64(187) || params["toid"] != "102" || params["desc"] != "Ảnh mẫu" {
			t.Fatalf("photo metadata %v", params)
		}
		f, _, err := r.FormFile("fileContent")
		if err != nil {
			return nil, err
		}
		defer f.Close()
		got, err := io.ReadAll(f)
		if !bytes.Equal(got, data) {
			t.Fatalf("expected full source, got %d instead of %d", len(got), len(data))
		}
		return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"808","clientId":"707"}}`), err
	})
	media := quickMsgMediaItem{Type: 0, RawURL: raw, HDURL: hd, NormalURL: normal, ThumbURL: thumb, PreviewThumb: thumb, Width: 80, Height: 10}
	accountTools.mu.Lock()
	accountTools.ensureAccountLocked(activeAccountToolsKey(online.c))
	accountTools.quickSnap = quickMsgSnapshot{Items: []quickMsgItem{{ID: 1, Keyword: "banggia", Type: 1, Media: &quickMsgMedia{Items: []quickMsgMediaItem{media}}}}}
	accountTools.quickStatus = toolStateReady
	accountTools.mu.Unlock()
	appendInput("/bang")
	drawInlineQuickMsgPopover()
	if !quickPop.open || len(quickPop.items) != 1 {
		t.Fatalf("slash suggestion not shown, draft=%q", draft)
	}
	clickOpts(quickPop.bounds.X+44, quickPop.bounds.Y+48+25, 1, false)
	if quickPop.open || draft != "" || composerTrayCount() != 1 || reads != 0 || posts != 0 || len(online.requests) != 0 {
		t.Fatalf("click did not only stage the photo: open=%t draft=%q count=%d", quickPop.open, draft, composerTrayCount())
	}
	composerTray.items[0].caption = "Ảnh mẫu"
	drawComposerPreviewTray(chatLeft(), split(), H-composerPreviewTrayHeight())
	if dir := os.Getenv("QUICK_QA_DIR"); dir != "" {
		b := composerTray.bounds
		saveProofPNG(t, readRendererRectNRGBA(t, renderer, b.X, b.Y, b.W, b.H), filepath.Join(dir, "quick-tray.png"))
	}
	_, send := composerActionRects(chatLeft(), split(), H)
	clickOpts(send.cx(), send.cy(), 1, false)
	if len(online.requests) != 1 || composerTrayCount() != 0 || reads != 0 || posts != 0 {
		t.Fatalf("Send: queued=%d, staged=%d, read=%d, posted=%d, notice=%q", len(online.requests), composerTrayCount(), reads, posts, toast)
	}
	op := <-online.requests
	if op.action != "upload" || op.id != "u102" || !op.direct {
		t.Fatalf("unexpected operation %s to %s", op.action, op.id)
	}
	id, err := perform(t.Context(), online.c, &op)
	if err != nil || id != "808" || op.clientID != "707" || reads != 1 || posts != 1 {
		t.Fatalf("receipt=%s, err=%v, reads=%d, posts=%d", id, err, reads, posts)
	}
	store := inbox.NewPrivate()
	defer store.Close()
	store.DescribeFriend("102", "Bạn thử", "")
	groups.store = store
	online.handleFinished(result{op: op, id: id}, true, groups.rows[selected])
	page, _, err := store.Page(0, -1, 1)
	if err != nil || len(page) != 1 {
		t.Fatalf("no photo echo: len=%d, err=%v", len(page), err)
	}
	card := page[0].Card()
	if card.URL != raw || card.Width != 994 || card.Height != 187 || card.Caption != "Ảnh mẫu" {
		t.Errorf("empty or stale photo echo: url=%q, size=%dx%d, caption=%q", card.URL, card.Width, card.Height, card.Caption)
	}
	t.Logf("GET %d, POST %d, image bytes %d, receipt %s, echo %dx%d", reads, posts, len(data), id, card.Width, card.Height)
}

func TestQuickMsgPhotoRejectPreviewAndRetryBusy(t *testing.T) {
	screenshotFixture(t)
	for _, item := range []quickMsgMediaItem{
		{ThumbURL: "https://photo.zadn.vn/thumb.jpg", PreviewThumb: "https://photo.zadn.vn/thumb.jpg"},
		{RawURL: "https://example.org/not-zalo.png"},
		{FileName: "no-photo.png"},
		{Type: 2, RawURL: "https://photo.zadn.vn/not-a-photo"},
	} {
		if !stageQuickMsgMediaInComposer(&item) {
			t.Fatal("fixture not staged")
		}
		if sendComposerStagedMedia() || composerTrayCount() != 1 || len(online.requests) != 0 {
			t.Errorf("invalid source was reported sent or removed: %s", item.label())
		}
		clearComposerTray()
	}
	valid := quickMsgMediaItem{HDURL: "https://photo.zadn.vn/full.png"}
	stageQuickMsgMediaInComposer(&valid)
	online.requests <- operation{action: "busy"}
	if sendComposerStagedMedia() || composerTrayCount() != 1 {
		t.Fatal("full queue discarded the photo")
	}
	<-online.requests
	if !sendComposerStagedMedia() || composerTrayCount() != 0 || len(online.requests) != 1 {
		t.Fatal("retry did not enqueue exactly one photo")
	}
	if op := <-online.requests; op.action != "upload" || op.id != "100" || op.direct {
		t.Fatalf("wrong group operation %s to %s", op.action, op.id)
	}
	stageQuickMsgMediaInComposer(&valid)
	before := online
	online = &network{ctx: t.Context(), hidden: knownHiddenState(), requests: make(chan operation, 1)}
	if sendComposerStagedMedia() || len(online.requests) != 0 || len(before.requests) != 0 {
		t.Fatal("a photo was submitted after switching accounts")
	}
}

func TestQuickMsgPhotoGroupSourceAndErrors(t *testing.T) {
	screenshotFixture(t)
	const normal = "https://photo.zadn.vn/full.jpg"
	const hd = "https://photo.zadn.vn/hd.png"
	src := makeMediaTestPNG(t, 234, 32, color.NRGBA{B: 110, A: 255})
	prev := http.DefaultClient
	defer func() { http.DefaultClient = prev }()
	reads, posts := 0, 0
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		reads++
		body, status, size := src, 200, int64(len(src))
		switch r.URL.Path {
		case "/expired":
			status = 410
		case "/oversize":
			size = quickMsgMaxPhotoBytes + 1
		case "/bad":
			body = []byte("invalid file")
		case "/hd.png", "/full.jpg":
		default:
			t.Fatalf("unexpected image source %s", r.URL)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: size, Header: make(http.Header), Request: r}, nil
	})}
	online.c = makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		posts++
		if r.URL.Path != "/api/group/sendpt" || bizRequestParams(t, r)["grid"] != "100" {
			t.Fatalf("wrong group send: %s", r.URL.Path)
		}
		return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"901","clientId":"902"}}`), nil
	})
	for _, tc := range []struct {
		url  string
		want error
	}{
		{"https://photo.zadn.vn/expired", errAttachmentExpired},
		{"https://photo.zadn.vn/oversize", errAttachmentTooLarge},
		{"https://photo.zadn.vn/bad", nil},
	} {
		stageQuickMsgMediaInComposer(&quickMsgMediaItem{RawURL: tc.url})
		if !sendComposerStagedMedia() {
			t.Fatal("valid URL failed staging")
		}
		op := <-online.requests
		if _, err := perform(t.Context(), online.c, &op); err == nil || tc.want != nil && !errors.Is(err, tc.want) || posts != 0 {
			t.Fatalf("%s: err=%v, posts=%d", tc.url, err, posts)
		}
	}
	for _, url := range []string{hd, normal} {
		m := quickMsgMediaItem{NormalURL: normal, ThumbURL: "https://photo.zadn.vn/thumbnail"}
		if url == hd {
			m.HDURL = hd
		}
		stageQuickMsgMediaInComposer(&m)
		if !sendComposerStagedMedia() {
			t.Fatal("no group operation")
		}
		op := <-online.requests
		if op.file.quickPhotoURL != url {
			t.Fatalf("unexpected group source: %s", op.file.quickPhotoURL)
		}
		if id, err := perform(t.Context(), online.c, &op); err != nil || id != "901" {
			t.Fatalf("group send %s, %v", id, err)
		}
	}
	if reads != 5 || posts != 2 {
		t.Fatalf("reads=%d, posts=%d", reads, posts)
	}
}
