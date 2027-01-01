package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeMediaTestPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// makeMinimalMP4 builds a tiny valid ISO BMFF buffer with ftyp, mdat, and
// moov (mvhd + video trak with tkhd, mdia/hdlr=vide, minf/stbl/stsd=avc1)
// so inspectMovie returns non-zero width, height, and duration without external tools.
func makeMinimalMP4(width, height int, durationMS uint32) []byte {
	box := func(typ string, payload []byte) []byte {
		out := make([]byte, 8+len(payload))
		binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
		copy(out[4:8], typ)
		copy(out[8:], payload)
		return out
	}
	mvhdPayload := make([]byte, 20)
	binary.BigEndian.PutUint32(mvhdPayload[12:16], 1000)
	binary.BigEndian.PutUint32(mvhdPayload[16:20], durationMS)

	tkhdPayload := make([]byte, 84)
	binary.BigEndian.PutUint32(tkhdPayload[76:80], uint32(width)<<16)
	binary.BigEndian.PutUint32(tkhdPayload[80:84], uint32(height)<<16)

	hdlrPayload := make([]byte, 24)
	copy(hdlrPayload[8:12], "vide")

	avc1Payload := make([]byte, 32)
	binary.BigEndian.PutUint16(avc1Payload[24:26], uint16(width))
	binary.BigEndian.PutUint16(avc1Payload[26:28], uint16(height))
	stsdHeader := make([]byte, 8)
	binary.BigEndian.PutUint32(stsdHeader[4:8], 1)
	stsd := box("stsd", append(stsdHeader, box("avc1", avc1Payload)...))
	mdia := box("mdia", append(box("hdlr", hdlrPayload), box("minf", box("stbl", stsd))...))

	ftyp := box("ftyp", []byte("isom\x00\x00\x02\x00isom"))
	mdat := box("mdat", []byte{0, 0, 0, 1})
	trak := box("trak", append(box("tkhd", tkhdPayload), mdia...))
	moov := box("moov", append(box("mvhd", mvhdPayload), trak...))
	out := append(ftyp, mdat...)
	return append(out, moov...)
}

func makeMockFileClient(t *testing.T, fn func(r *http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		Send2MeID:      "999000",
		MediaStore:     zalo.MediaStoreConfig{GroupMediaCloud: true},
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{},
	}
	for _, k := range []string{
		"chat", "group", "group_board", "reaction", "file",
		"photo", "photo_original", "media_store", "media_store_send2me",
		"friend_board", "conversation", "profile", "friend",
	} {
		snap.ServiceDomains[k] = "https://mock.invalid"
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mock-session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client
}

func TestPhotoViewerZoomPanRotateResetAndEsc(t *testing.T) {
	oldW, oldH, oldViewer, oldGallery, oldExpanded := W, H, viewer, gallery, expandedPhoto
	defer func() {
		W, H, viewer, gallery, expandedPhoto = oldW, oldH, oldViewer, oldGallery, oldExpanded
	}()
	W, H = 1200, 800
	closePhoto()

	msg := inbox.Message{
		ID:     "9007199254740993101",
		Sender: "Lan Anh",
		At:     time.Now().UnixMilli(),
		Thumb:  "https://photo.zadn.vn/thumb.jpg",
		Extra: inbox.Metadata(model.Message{
			MsgID:      "9007199254740993101",
			MsgType:    model.MsgTypePhoto,
			RawContent: json.RawMessage(`{"title":"Chiều hồ Tây","thumb":"https://photo.zadn.vn/thumb.jpg","href":"https://photo.zadn.vn/std.jpg","hdUrl":"https://photo.zadn.vn/hd.jpg"}`),
		}),
	}
	openPhoto(msg)
	if !photoOpen() || viewer == nil {
		t.Fatal("photo viewer did not open")
	}
	seedViewerControlFixture(t, 16)
	if !viewer.hdMode || !viewer.entry.hasDistinctHD() {
		t.Fatalf("expected distinct HD mode enabled, got hdMode=%v entry=%+v", viewer.hdMode, viewer.entry)
	}
	if viewer.entry.caption != "Chiều hồ Tây" {
		t.Fatalf("expected caption preserved, got %q", viewer.entry.caption)
	}

	// Zoom in/out via keys & wheel
	viewer.key('+')
	if viewer.zoom != 125 {
		t.Fatalf("zoom in got %d want 125", viewer.zoom)
	}
	viewer.scale(50, W/2+80, H/2-40)
	if viewer.zoom != 175 || viewer.dx == 0 && viewer.dy == 0 {
		t.Fatalf("cursor zoom failed: zoom=%d dx=%d dy=%d", viewer.zoom, viewer.dx, viewer.dy)
	}
	for range 40 {
		viewer.key('+')
	}
	if viewer.zoom != 500 {
		t.Fatalf("zoom upper clamp failed: %d", viewer.zoom)
	}
	for range 50 {
		viewer.key('-')
	}
	if viewer.zoom != viewerMinZoom || viewer.dx != 0 || viewer.dy != 0 {
		t.Fatalf("zoom lower clamp/pan reset failed: zoom=%d dx=%d dy=%d", viewer.zoom, viewer.dx, viewer.dy)
	}

	// Rotate clockwise (r) & counter-clockwise (R)
	viewer.key('r')
	if viewer.rotation != 1 {
		t.Fatalf("rotate CW got %d want 1", viewer.rotation)
	}
	viewer.key('R')
	if viewer.rotation != 0 {
		t.Fatalf("rotate CCW got %d want 0", viewer.rotation)
	}
	viewer.key('r')
	viewer.key('+')
	viewer.dx, viewer.dy = 40, -25
	// Reset via '0'
	viewer.key('0')
	if viewer.zoom != 100 || viewer.rotation != 0 || viewer.dx != 0 || viewer.dy != 0 {
		t.Fatalf("reset failed: zoom=%d rot=%d dx=%d dy=%d", viewer.zoom, viewer.rotation, viewer.dx, viewer.dy)
	}

	// Toggle HD via 'h'
	viewer.key('h')
	if viewer.hdMode {
		t.Fatal("expected HD toggle off")
	}
	if got := viewer.entry.fetchURL(viewer.hdMode); got != "https://photo.zadn.vn/std.jpg" {
		t.Fatalf("standard URL got %q", got)
	}
	viewer.key('h')
	if !viewer.hdMode || viewer.entry.fetchURL(viewer.hdMode) != "https://photo.zadn.vn/hd.jpg" {
		t.Fatal("expected HD toggle back on")
	}

	// Esc closes cleanly
	viewer.key(27)
	if photoOpen() || viewer != nil || expandedPhoto != "" {
		t.Fatal("Esc did not close photo viewer")
	}
}

func TestPhotoViewerAlbumAndTimelineNavigation(t *testing.T) {
	now := time.Now().UnixMilli()
	// Timeline page is newest -> oldest:
	// [0]: standalone photo (newest)
	// [1]: album photo index 1 (same AlbumID "alb-1")
	// [2]: album photo index 0 (same AlbumID "alb-1")
	// [3]: recalled photo (must be skipped)
	// [4]: photo group card with 2 inline items (oldest)
	mkPhoto := func(id, thumb, raw string, at int64) inbox.Message {
		return inbox.Message{
			ID:     id,
			UID:    "50",
			Sender: "Minh",
			At:     at,
			Thumb:  thumb,
			Extra:  inbox.Metadata(model.Message{MsgID: model.ID(id), MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(raw)}),
		}
	}
	page := []inbox.Message{
		mkPhoto("105", "https://photo.zadn.vn/solo.jpg", `{"thumb":"https://photo.zadn.vn/solo.jpg","href":"https://photo.zadn.vn/solo.jpg"}`, now),
		mkPhoto("104", "https://photo.zadn.vn/alb1.jpg", `{"thumb":"https://photo.zadn.vn/alb1.jpg","params":"{\"group_layout_id\":\"alb-1\",\"id_in_group\":1,\"total_item_in_group\":2}"}`, now-1000),
		mkPhoto("103", "https://photo.zadn.vn/alb0.jpg", `{"thumb":"https://photo.zadn.vn/alb0.jpg","params":"{\"group_layout_id\":\"alb-1\",\"id_in_group\":0,\"total_item_in_group\":2}"}`, now-2000),
		{ID: "102", Recalled: true, Thumb: "https://photo.zadn.vn/recalled.jpg", At: now - 3000},
		{
			ID:     "101",
			UID:    "51",
			Sender: "Hoa",
			At:     now - 4000,
			Extra: inbox.Metadata(model.Message{
				MsgID:   "101",
				MsgType: inbox.MsgTypePhotoGroup,
				RawContent: json.RawMessage(`{"albumId":"grp-2","items":[` +
					`{"thumb":"https://photo.zadn.vn/g0.jpg","href":"https://photo.zadn.vn/g0-full.jpg"},` +
					`{"thumb":"https://photo.zadn.vn/g1.jpg","href":"https://photo.zadn.vn/g1-full.jpg"}]}`),
			}),
		},
	}

	cur, ok := buildPhotoEntry(page[2], -1)
	if !ok {
		t.Fatal("buildPhotoEntry failed")
	}
	entries, idx := collectPhotoEntries(page, cur)
	// Chronological order: g0, g1, alb0, alb1, solo (total 5; recalled excluded)
	want := []string{
		"https://photo.zadn.vn/g0.jpg",
		"https://photo.zadn.vn/g1.jpg",
		"https://photo.zadn.vn/alb0.jpg",
		"https://photo.zadn.vn/alb1.jpg",
		"https://photo.zadn.vn/solo.jpg",
	}
	if len(entries) != len(want) {
		t.Fatalf("got %d entries want %d", len(entries), len(want))
	}
	for i, u := range want {
		if entries[i].primaryKey() != u {
			t.Fatalf("entry[%d]=%q want %q", i, entries[i].primaryKey(), u)
		}
	}
	if idx != 2 || entries[2].albumTotal != 2 || entries[2].albumIndex != 0 || entries[3].albumIndex != 1 {
		t.Fatalf("album index/order wrong: idx=%d e2=%+v e3=%+v", idx, entries[2], entries[3])
	}

	// Open inline photo group at index 1 directly
	oldGroups := groups
	defer func() {
		closePhoto()
		groups = oldGroups
	}()
	groups = &groupView{page: page}
	openPhotoAt(page[4], 1)
	if !photoOpen() || viewer == nil || viewer.link != "https://photo.zadn.vn/g1.jpg" {
		t.Fatalf("openPhotoAt(1) got link=%q", expandedPhoto)
	}
	viewer.key(keyRight)
	if viewer.link != "https://photo.zadn.vn/alb0.jpg" {
		t.Fatalf("Right across album boundary got %q", viewer.link)
	}
	viewer.key(keyLeft)
	if viewer.link != "https://photo.zadn.vn/g1.jpg" {
		t.Fatalf("Left back into photo group got %q", viewer.link)
	}
}

func TestPhotoViewerSafeGuardsAndExpiredHTTP(t *testing.T) {
	// 1. Valid small PNG decodes cleanly
	goodPNG := makeMediaTestPNG(t, 64, 48, color.NRGBA{R: 12, G: 110, B: 240, A: 255})
	im := decodeViewerImage(goodPNG)
	if im == nil || im.Rect.Dx() != 64 || im.Rect.Dy() != 48 {
		t.Fatalf("valid PNG failed decode: %v", im)
	}
	// 2. Corrupt bytes rejected
	if decodeViewerImage([]byte("not-an-image")) != nil {
		t.Fatal("accepted corrupt image bytes")
	}
	// 3. >16 MiB rejected upfront
	oversized := make([]byte, maxViewerBytes+1)
	if decodeViewerImage(oversized) != nil {
		t.Fatal("accepted >16 MiB buffer")
	}
	// 4. >24 MP (e.g., 6000x5000 = 30 MP) PNG header rejected by DecodeConfig without full allocation
	bigHeader := makeMediaTestPNG(t, 1, 1, color.NRGBA{A: 255})
	// Patch IHDR width=6000, height=5000 (bytes 16..24) and recompute IHDR CRC32 (bytes 29..33)
	binary.BigEndian.PutUint32(bigHeader[16:20], 6000)
	binary.BigEndian.PutUint32(bigHeader[20:24], 5000)
	binary.BigEndian.PutUint32(bigHeader[29:33], crc32.ChecksumIEEE(bigHeader[12:29]))
	if !viewerImageExceedsBounds(bigHeader) || decodeViewerImage(bigHeader) != nil {
		t.Fatal("failed to reject 30 MP (>24 MP) image")
	}

	// 5. HTTP fetch: expired (410), too big (Content-Length > 16 MiB), blocked host, and valid PNG
	client := &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/expired.jpg":
			return &http.Response{StatusCode: http.StatusGone, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "/huge.jpg":
			return &http.Response{StatusCode: http.StatusOK, ContentLength: maxViewerBytes + 100, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "/ok.png":
			return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(goodPNG)), Header: make(http.Header), Request: req, Body: io.NopCloser(bytes.NewReader(goodPNG))}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})}
	if res := fetchViewerPhoto(t.Context(), client, "https://photo.zadn.vn/expired.jpg", true); !res.expired || res.pixels != nil {
		t.Fatalf("expected expired result for 410, got %+v", res)
	}
	if res := fetchViewerPhoto(t.Context(), client, "https://photo.zadn.vn/huge.jpg", true); !res.tooBig || res.pixels != nil {
		t.Fatalf("expected tooBig result for >16 MiB, got %+v", res)
	}
	if res := fetchViewerPhoto(t.Context(), client, "https://evil.example/ok.png", true); res.err == nil || res.pixels != nil {
		t.Fatalf("expected host block error, got %+v", res)
	}
	if res := fetchViewerPhoto(t.Context(), client, "https://photo.zadn.vn/ok.png", true); res.err != nil || res.pixels == nil || !res.hd {
		t.Fatalf("expected valid HD fetch, got %+v", res)
	}
}

func TestPhotoViewerSDLLightboxAndSlider(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldGroups, oldSelected, oldLive, oldOnline, oldPeople := W, H, groups, selected, live, online, people
	oldInfoOpen, oldOffset, oldHovering, oldQuery, oldUnread := infoOpen, offset, hovering, query, unread
	defer func() {
		closePhoto()
		previews = nil
		W, H, groups, selected, live, online, people = oldW, oldH, oldGroups, oldSelected, oldLive, oldOnline, oldPeople
		infoOpen, offset, hovering, query, unread = oldInfoOpen, oldOffset, oldHovering, oldQuery, oldUnread
	}()
	W, H = 1040, 720
	initSDL(true)
	defer shutdown()
	live = true
	online = &network{hidden: knownHiddenState()}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("44", "Nhóm ảnh", 4)
	s.Add(event.GroupMessage{GroupID: "44", Message: model.Message{
		UIDFrom: "9", MsgID: "201", SenderName: "My Phan", MsgType: model.MsgTypePhoto, TimestampMS: 1000,
		Attachment: &model.Attachment{Thumb: "https://photo.zadn.vn/p1.jpg", Href: "https://photo.zadn.vn/p1-std.jpg", Title: "Ảnh một"},
	}})
	s.Add(event.GroupMessage{GroupID: "44", Message: model.Message{
		UIDFrom: "9", MsgID: "202", SenderName: "My Phan", MsgType: model.MsgTypePhoto, TimestampMS: 2000,
		Attachment: &model.Attachment{Thumb: "https://photo.zadn.vn/p2.jpg", Href: "https://photo.zadn.vn/p2-std.jpg", Title: "Ảnh hai"},
	}})
	installGroups(s, 2)
	good := makeMediaTestPNG(t, 120, 90, color.NRGBA{R: 20, G: 130, B: 220, A: 255})
	im := decodePreview(good)
	previews = &avatarCache{media: true, recentlyUsed: map[string]int{}}
	upload(previews.key("https://photo.zadn.vn/p1.jpg"), im)
	upload(previews.key("https://photo.zadn.vn/p2.jpg"), im)

	openPhoto(groups.page[0])
	scene()
	if !photoOpen() || viewer == nil {
		t.Fatal("viewer closed unexpectedly")
	}
	// Toggle thumbnail slider off and on via v2 footer right-side slider button
	_, sliderR, _, _, hasSlider := viewer.layoutFooterRight(H-viewerFooterH, 2)
	if !hasSlider {
		t.Fatal("expected slider toggle button")
	}
	sx, sy := (sliderR.Min.X+sliderR.Max.X)/2, (sliderR.Min.Y+sliderR.Max.Y)/2
	viewer.click(sx, sy, false)
	if !viewer.hideSlider {
		t.Fatal("slider toggle did not hide")
	}
	scene()
	viewer.click(sx, sy, false)
	if viewer.hideSlider {
		t.Fatal("slider toggle did not restore")
	}
	scene()

	// Recalling currently viewed photo closes lightbox on pollPhoto
	s.Recall("44", "202")
	if !pollPhoto() || photoOpen() {
		t.Fatal("recalled photo stayed open in viewer")
	}
}

func TestAttachmentRoutingAndMD5Checksum(t *testing.T) {
	var mu sync.Mutex
	var routes []string
	var lastField string
	client := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			if err := r.ParseMultipartForm(16 << 20); err == nil && r.MultipartForm != nil {
				for k := range r.MultipartForm.File {
					mu.Lock()
					lastField = k
					mu.Unlock()
				}
			}
		}
		var body string
		switch {
		case strings.Contains(r.URL.Path, "/photo_original/upload"), strings.Contains(r.URL.Path, "/upload/photo"):
			body = `{"error_code":0,"data":{"photoId":"555","normalUrl":"https://photo.zadn.vn/norm.jpg","hdUrl":"https://photo.zadn.vn/hd.jpg","thumbUrl":"https://photo.zadn.vn/th.jpg","oriUrl":"https://photo.zadn.vn/ori.jpg"}}`
		case strings.Contains(r.URL.Path, "/asyncfile/upload"):
			body = `{"error_code":0,"data":{"fileId":"888","fileUrl":"https://files.zadn.vn/uploaded.bin"}}`
		case strings.Contains(r.URL.Path, "/video/file/upload"):
			body = `{"error_code":0,"data":{"fileUrl":"https://video.zadn.vn/clip.mp4"}}`
		case strings.Contains(r.URL.Path, "/video/thumb/upload"):
			body = `{"error_code":0,"data":{"thumbUrl":"https://video.zadn.vn/thumb.jpg"}}`
		default:
			body = `{"error_code":0,"data":{"clientId":"c101","msgId":"m202"}}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	dir := t.TempDir()
	pngData := makeMediaTestPNG(t, 40, 30, color.NRGBA{R: 200, G: 50, B: 50, A: 255})
	pngPath := filepath.Join(dir, "pic.png")
	if err := os.WriteFile(pngPath, pngData, 0600); err != nil {
		t.Fatal(err)
	}
	mp4Data := makeMinimalMP4(640, 360, 2500)
	mp4Path := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(mp4Path, mp4Data, 0600); err != nil {
		t.Fatal(err)
	}
	docData := []byte("Nội dung báo cáo quý 4")
	docPath := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(docPath, docData, 0600); err != nil {
		t.Fatal(err)
	}

	// Verify CORE-0267 FileMD5Checksum via attachment.read()
	aDoc, err := inspectAttachment(docPath, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aDoc.read(); err != nil {
		t.Fatal(err)
	}
	if aDoc.checksum != zalo.FileMD5Checksum(docData) || len(aDoc.checksum) != 32 {
		t.Fatalf("checksum mismatch: got %q want %q", aDoc.checksum, zalo.FileMD5Checksum(docData))
	}

	// 1. Default Photo -> CORE-0278 SendPhotoDirect
	routes = nil
	aPhoto, _ := inspectAttachment(pngPath, true)
	op := operation{action: "upload", id: "12", file: aPhoto}
	id, err := sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 1 || routes[0] != "POST /api/group/sendpt" || lastField != "fileContent" {
		t.Fatalf("SendPhotoDirect failed: id=%s err=%v routes=%v field=%s", id, err, routes, lastField)
	}

	// 2. True HD Original Photo -> CORE-0286 UploadPhotoOriginal + CORE-0279 SendPhotoOriginal
	routes = nil
	aHD, _ := inspectAttachment(pngPath, true)
	aHD.originalHD = true
	aHD.caption = "Ảnh gốc HD"
	op = operation{action: "upload", id: "u15", direct: true, file: aHD}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 2 || routes[0] != "POST /api/message/photo_original/upload" || routes[1] != "POST /api/message/photo_original/send" {
		t.Fatalf("HD Original photo failed: id=%s err=%v routes=%v", id, err, routes)
	}

	// 2b. Chunked standard photo -> CORE-0277 SendPhoto (UploadPhoto + SendPhotoOriginal)
	routes = nil
	aChunkPhoto, _ := inspectAttachment(pngPath, true)
	aChunkPhoto.chunkedPhoto = true
	op = operation{action: "upload", id: "12", file: aChunkPhoto}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 2 || routes[0] != "POST /api/group/upload/photo" || routes[1] != "POST /api/group/photo_original/send" {
		t.Fatalf("SendPhoto chunked failed: id=%s err=%v routes=%v", id, err, routes)
	}

	// 3. Pre-uploaded original photo -> CORE-0279 SendPhotoOriginal
	routes = nil
	op = operation{action: "upload", id: "12", file: &attachment{
		photo: true, width: 40, height: 30,
		preUploaded: &model.UploadedPhoto{PhotoID: "555", NormalURL: "https://photo.zadn.vn/norm.jpg", HDURL: "https://photo.zadn.vn/hd.jpg"},
	}}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 1 || routes[0] != "POST /api/group/photo_original/send" {
		t.Fatalf("SendPhotoOriginal failed: id=%s err=%v routes=%v", id, err, routes)
	}

	// 3b. ShareFile -> CORE-0283 FileService.ShareFile
	routes = nil
	op = operation{action: "upload", id: "12", file: &attachment{
		sharedFileID: "777", sharedFileURL: "https://files.zadn.vn/shared.pdf", sharedFileName: "shared.pdf", sharedFileSize: 1024, checksum: aDoc.checksum,
	}}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 1 || routes[0] != "POST /api/group/sharefile" {
		t.Fatalf("ShareFile failed: id=%s err=%v routes=%v", id, err, routes)
	}

	// 4. Photo URL re-send -> CORE-0280 SendPhotoURL
	routes = nil
	op = operation{action: "upload", id: "12", file: &attachment{
		photo: true, photoURL: "https://photo.zadn.vn/shared.jpg", thumbURL: "https://photo.zadn.vn/shared-th.jpg", width: 200, height: 200,
	}}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 1 || routes[0] != "POST /api/group/photo_url" {
		t.Fatalf("SendPhotoURL failed: id=%s err=%v routes=%v", id, err, routes)
	}
	// Blocked non-Zalo photoURL must fail without calling server
	if _, err := sendAttachment(t.Context(), client, &operation{action: "upload", id: "12", file: &attachment{photo: true, photoURL: "https://evil.example/a.jpg"}}); !errors.Is(err, errAttachmentHostBlocked) {
		t.Fatalf("expected host block error for photoURL, got %v", err)
	}

	// 5. Async chunked file upload -> UploadAsyncChunk + CORE-0275 SendAsyncFile with MD5 checksum
	routes = nil
	aAsync, _ := inspectAttachment(docPath, false)
	aAsync.asyncUpload = true
	op = operation{action: "upload", id: "12", file: aAsync}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 2 || routes[0] != "POST /api/group/asyncfile/upload" || routes[1] != "POST /api/group/asyncfile/msg" {
		t.Fatalf("SendAsyncFile failed: id=%s err=%v routes=%v", id, err, routes)
	}

	// 6. Video upload + poster thumbnail -> CORE-0281 SendVideo + CORE-0290 UploadVideoThumb
	routes = nil
	aVid, _ := inspectAttachment(mp4Path, false)
	aVid.video = true
	aVid.caption = "Clip mẫu"
	aVid.thumbContent = pngData
	aVid.thumbFileName = "poster.jpg"
	op = operation{action: "upload", id: "u15", direct: true, file: aVid}
	id, err = sendAttachment(t.Context(), client, &op)
	if err != nil || id != "m202" || len(routes) != 3 || routes[0] != "POST /api/message/video/file/upload" || routes[1] != "POST /api/message/video/thumb/upload" || routes[2] != "POST /api/message/forward" {
		t.Fatalf("SendVideo+Thumb failed: id=%s err=%v routes=%v", id, err, routes)
	}
}

func TestAttachmentAsyncFileHTTPRoutes(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		id                      model.ID
		direct, auto, noReceipt bool
	}{
		{"direct", "u15", true, false, false},
		{"group", "12", false, false, false},
		{"my_documents", "u777", true, false, false},
		{"split_group", "12", false, true, false},
		{"split_direct", "u15", true, true, false},
		{"destination_list_is_not_a_receipt", "u15", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix, typ := "/api/group/asyncfile/", "11"
			if tc.direct {
				prefix, typ = "/api/message/asyncfile/", "2"
			}
			content := []byte("end of fixture")
			wantChunks := 1
			if tc.auto {
				content = append(bytes.Repeat([]byte{0x23}, asyncFileThreshold), content...)
				wantChunks = 2
			}
			name := "fixture.bin"
			path := filepath.Join(t.TempDir(), name)
			if err := os.WriteFile(path, content, 0600); err != nil {
				t.Fatal(err)
			}
			a, err := inspectAttachment(path, false)
			if err != nil {
				t.Fatal(err)
			}
			a.asyncUpload = !tc.auto
			var uploaded, chunks, published int
			client := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
				if r.Method != "POST" || r.URL.Host != "mock.invalid" {
					t.Fatal("unexpected request destination")
				}
				var body string
				switch r.URL.Path {
				case prefix + "upload":
					if r.URL.Query().Get("type") != typ || published != 0 {
						t.Fatal("incorrect HTTP upload type or ordering")
					}
					f, h, err := r.FormFile("chunkContent")
					if err != nil {
						t.Fatal(err)
					}
					got, err := io.ReadAll(f)
					f.Close()
					if r.MultipartForm != nil {
						defer r.MultipartForm.RemoveAll()
					}
					end := min(uploaded+asyncFileThreshold, len(content))
					if err != nil || h.Filename != name || !bytes.Equal(got, content[uploaded:end]) {
						t.Fatal("bad upload part")
					}
					chunks++
					uploaded = end
					switch {
					case tc.noReceipt:
						body = `{"error_code":0,"data":{"urls":[{"cliFileId":"400","listUrls":["https://other.invalid/unused"]}]}}`
					case uploaded < len(content):
						body = `{"error_code":0,"data":{"chunkId":1}}`
					default:
						body = `{"error_code":0,"data":{"fileId":"801","fileUrl":"https://files.zadn.vn/fixture.bin"}}`
					}
				case prefix + "msg":
					if uploaded != len(content) || tc.noReceipt || published != 0 {
						t.Fatal("published before receiving the completed file")
					}
					published++
					body = `{"error_code":0,"data":{"clientId":"400","msgId":"501"}}`
				default:
					t.Fatal("unexpected file route")
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			op := operation{action: "upload", id: tc.id, direct: tc.direct, file: a, clientID: "400"}
			id, err := sendAttachment(t.Context(), client, &op)
			if uploaded != len(content) || chunks != wantChunks {
				t.Fatalf("uploaded %d bytes in %d requests, expected %d in %d", uploaded, chunks, len(content), wantChunks)
			}
			if tc.noReceipt {
				if err == nil || id != "" || published != 0 {
					t.Fatal("upload destinations were treated as a finished file")
				}
			} else if err != nil || id != "501" || published != 1 {
				t.Fatalf("unexpected upload result id=%s publishes=%d err=%v", id, published, err)
			}
		})
	}
}

func TestAttachmentSafeDownloadLimitsAndChecksums(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("ZaloGo safe download payload with Vietnamese: Tiếng Việt")
	goodMD5 := zalo.FileMD5Checksum(payload)

	client := &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		h := make(http.Header)
		switch req.URL.Path {
		case "/ok.pdf":
			return &http.Response{StatusCode: 200, ContentLength: int64(len(payload)), Header: h, Request: req, Body: io.NopCloser(bytes.NewReader(payload))}, nil
		case "/expired.pdf":
			return &http.Response{StatusCode: 403, Header: h, Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "/redir-bad":
			h.Set("Location", "https://evil.example/leak.pdf")
			return &http.Response{StatusCode: 302, Header: h, Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "/redir-loop":
			h.Set("Location", "https://cdn.zadn.vn/redir-loop")
			return &http.Response{StatusCode: 302, Header: h, Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		default:
			return &http.Response{StatusCode: 404, Header: h, Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})}

	// Good download + MD5 verification + progress callback
	var lastProg int64
	p, err := safeDownloadAttachment(t.Context(), client, dir, "../../report.pdf", "https://cdn.zadn.vn/ok.pdf", maxDownloadBytes, goodMD5, func(n, _ int64) { lastProg = n })
	if err != nil || filepath.Dir(p) != dir || !strings.HasSuffix(p, "report.pdf") || lastProg != int64(len(payload)) {
		t.Fatalf("safe download failed: path=%q err=%v prog=%d", p, err, lastProg)
	}
	_ = os.Remove(p)

	// Bad checksum must reject & clean temp file
	if _, err := safeDownloadAttachment(t.Context(), client, dir, "report.pdf", "https://cdn.zadn.vn/ok.pdf", maxDownloadBytes, "00000000000000000000000000000000", nil); !errors.Is(err, errAttachmentChecksum) {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}
	// Expired 403 -> errAttachmentExpired
	if _, err := safeDownloadAttachment(t.Context(), client, dir, "report.pdf", "https://cdn.zadn.vn/expired.pdf", maxDownloadBytes, "", nil); !errors.Is(err, errAttachmentExpired) {
		t.Fatalf("expected expired error, got %v", err)
	}
	// Redirect to non-allowlisted host -> errAttachmentHostBlocked
	if _, err := safeDownloadAttachment(t.Context(), client, dir, "report.pdf", "https://cdn.zadn.vn/redir-bad", maxDownloadBytes, "", nil); !errors.Is(err, errAttachmentHostBlocked) {
		t.Fatalf("expected redirect host block, got %v", err)
	}
	// Redirect loop (>3 hops) -> errAttachmentHostBlocked
	if _, err := safeDownloadAttachment(t.Context(), client, dir, "report.pdf", "https://cdn.zadn.vn/redir-loop", maxDownloadBytes, "", nil); !errors.Is(err, errAttachmentHostBlocked) {
		t.Fatalf("expected redirect hop block, got %v", err)
	}
	// Exceeding limit -> errAttachmentTooLarge
	if _, err := safeDownloadAttachment(t.Context(), client, dir, "report.pdf", "https://cdn.zadn.vn/ok.pdf", 8, "", nil); !errors.Is(err, errAttachmentTooLarge) {
		t.Fatalf("expected too large error, got %v", err)
	}
	// Pre-cancelled context cleans up cleanly
	cctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := safeDownloadAttachment(cctx, client, dir, "report.pdf", "https://cdn.zadn.vn/ok.pdf", maxDownloadBytes, "", nil); err == nil {
		t.Fatal("expected cancelled download to fail")
	}
	if remain, _ := os.ReadDir(dir); len(remain) != 0 {
		t.Fatalf("temp files leaked after errors: %v", remain)
	}
}

func TestFileBatchQueueReorderCaptionToggleAndRetry(t *testing.T) {
	dir := t.TempDir()
	pngData := makeMediaTestPNG(t, 24, 24, color.NRGBA{R: 10, G: 180, B: 90, A: 255})
	var paths []string
	for i := 0; i < 21; i++ {
		p := filepath.Join(dir, fmt.Sprintf("img_%02d.png", i))
		if err := os.WriteFile(p, pngData, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	b := &fileBatch{target: inbox.Row{ID: "44"}, name: "Nhóm thử"}
	// Reject >20 files
	if added, msg := b.addPaths(paths, true); added != 0 || msg == "" {
		t.Fatalf("expected >20 files rejection, got added=%d msg=%q", added, msg)
	}
	// Accept 3 files with dedup
	added, msg := b.addPaths([]string{paths[0], paths[1], paths[0], paths[2]}, true)
	if added != 3 || msg != "" || len(b.items) != 3 {
		t.Fatalf("addPaths dedup failed: added=%d len=%d msg=%q", added, len(b.items), msg)
	}
	// Reorder: move item 2 to index 0
	if !b.moveItem(2, 0) || b.items[0].info.Name() != "img_02.png" || b.items[1].info.Name() != "img_00.png" {
		t.Fatalf("moveItem failed: %v", b.items)
	}
	// Per-item caption & HD toggle
	b.setCaption(0, "  Ảnh đầu tiên  ")
	b.toggleOriginalHD(0)
	if b.items[0].caption != "Ảnh đầu tiên" || !b.items[0].originalHD {
		t.Fatalf("caption/HD failed: %+v", b.items[0])
	}
	// Send-as-file toggle clears caption and HD
	b.toggleSendAsFile(0)
	if b.items[0].photo || b.items[0].originalHD || b.items[0].caption != "" {
		t.Fatalf("send-as-file toggle failed: %+v", b.items[0])
	}
	// Toggle back to photo
	b.toggleSendAsFile(0)
	if !b.items[0].photo {
		t.Fatal("toggle back to photo failed")
	}
	// Remove item 1 -> 2 items remain (img_02, img_01)
	if !b.removeItem(1) || len(b.items) != 2 {
		t.Fatal("removeItem failed")
	}

	// Sequential upload: succeed on #1, return non-retryable Zalo error on #2 -> remaining has ONLY #2 -> retry succeeds!
	attempt := 0
	client := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		attempt++
		if attempt == 2 {
			body := `{"error_code":-1,"error_message":"upload rejected"}`
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		body := fmt.Sprintf(`{"error_code":0,"data":{"clientId":"cli%d","msgId":"msg%d"}}`, attempt, attempt)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	var echoed []string
	rep := b.runSequential(t.Context(), client, make(chan struct{}), nil, nil, func(ev event.GroupMessage) {
		echoed = append(echoed, ev.MsgID.String())
	}, nil)
	if rep.sent != 1 || !rep.failed || len(rep.remaining) != 1 || rep.remaining[0].info.Name() != "img_01.png" {
		t.Fatalf("first sequential run unexpected: %+v", rep)
	}
	// Retry only remaining item
	b.items = rep.remaining
	rep2 := b.runSequential(t.Context(), client, make(chan struct{}), nil, nil, func(ev event.GroupMessage) {
		echoed = append(echoed, ev.MsgID.String())
	}, nil)
	if rep2.sent != 1 || rep2.failed || len(rep2.remaining) != 0 || len(echoed) != 2 {
		t.Fatalf("retry run unexpected: rep2=%+v echoed=%v", rep2, echoed)
	}

	// Stop channel stops before uploading remaining items cleanly
	b.items = rep2.remaining
	b.addPaths([]string{paths[3], paths[4]}, true)
	stop := make(chan struct{}, 1)
	stop <- struct{}{}
	repStop := b.runSequential(t.Context(), client, stop, nil, nil, nil, nil)
	if repStop.sent != 0 || !repStop.stopped || len(repStop.remaining) != 2 {
		t.Fatalf("stop run unexpected: %+v", repStop)
	}
}

func TestPhotoCropRegionDragSaveAndCancel(t *testing.T) {
	oldCrop, oldOnline := crop, online
	defer func() {
		closeCrop()
		crop, online = oldCrop, oldOnline
	}()
	online = nil

	// Build a 100x80 captured image with distinct color in cropped region
	pic := image.NewNRGBA(image.Rect(0, 0, 100, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 100; x++ {
			pic.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	area := image.Rect(100, 50, 200, 130)
	crop = &chatCrop{
		area:   area,
		start:  image.Pt(102, 52),
		end:    image.Pt(104, 54), // 2x2 -> too small
		pixels: pic,
	}
	if _, err := crop.saveTo(t.TempDir()); !errors.Is(err, errCropTooSmall) {
		t.Fatalf("expected errCropTooSmall for 2x2 selection, got %v", err)
	}

	// Drag reversed bottom-right -> top-left (60x40)
	crop.start = image.Pt(170, 100)
	crop.end = image.Pt(110, 60)
	if sel := crop.selection(); sel.Dx() != 60 || sel.Dy() != 40 {
		t.Fatalf("reversed selection failed: %v", sel)
	}
	outDir := t.TempDir()
	savedPath, err := crop.saveTo(outDir)
	if err != nil {
		t.Fatalf("saveTo failed: %v", err)
	}
	if crop != nil {
		t.Fatal("saveTo should close crop")
	}
	if filepath.Dir(savedPath) != outDir || filepath.Ext(savedPath) != ".png" {
		t.Fatalf("unexpected crop path: %q", savedPath)
	}
	f, err := os.Open(savedPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	decoded, err := png.Decode(f)
	if err != nil || decoded.Bounds().Dx() != 60 || decoded.Bounds().Dy() != 40 {
		t.Fatalf("decoded crop mismatch: err=%v bounds=%v", err, decoded.Bounds())
	}
	// Pixel (0,0) in crop corresponds to (10,10) in pic -> R=10, G=10, B=200
	r, g, bVal, _ := decoded.At(0, 0).RGBA()
	if r>>8 != 10 || g>>8 != 10 || bVal>>8 != 200 {
		t.Fatalf("pixel mismatch: got (%d,%d,%d) want (10,10,200)", r>>8, g>>8, bVal>>8)
	}

	// Esc cancels cleanly and zeroes pixel buffer
	pic2 := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	pic2.SetNRGBA(0, 0, color.NRGBA{R: 99, G: 88, B: 77, A: 255})
	crop = &chatCrop{area: area, start: area.Min, end: area.Max, pixels: pic2}
	keyDown(27, false)
	if crop != nil || pic2.Pix[0] != 0 {
		t.Fatal("Esc did not cancel crop and scrub pixel buffer")
	}
}

func TestLibraryTabsFiltersExpiredAndServerMerge(t *testing.T) {
	// Exact Zalo PC 3-tab structure
	if len(libraryTabs) != 3 || libraryTabs[0] != "Ảnh/Video" || libraryTabs[1] != "File" || libraryTabs[2] != "Link" {
		t.Fatalf("library tabs diverged from Zalo PC: %v", libraryTabs)
	}

	now := time.Now()
	nowMS := now.UnixMilli()
	oldMS := now.AddDate(0, 0, -20).UnixMilli()

	// Build diverse local + server messages including >2^53 IDs and expired URLs
	photoMsg := inbox.Message{
		ID: "9007199254740993201", UID: "10", Sender: "An Nguyễn", At: nowMS - 1000,
		Thumb: "https://photo.zadn.vn/a.jpg",
		Extra: inbox.Metadata(model.Message{MsgID: "9007199254740993201", MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(`{"href":"https://photo.zadn.vn/a.jpg","thumb":"https://photo.zadn.vn/a.jpg"}`)}),
	}
	videoMsg := inbox.Message{
		ID: "9007199254740993202", UID: "11", Sender: "Bình Trần", At: oldMS,
		Thumb: "https://video.zadn.vn/v.jpg",
		Extra: inbox.Metadata(model.Message{MsgID: "9007199254740993202", MsgType: model.MsgTypeVideo, RawContent: json.RawMessage(`{"videoUrl":"https://video.zadn.vn/v.mp4","thumb":"https://video.zadn.vn/v.jpg","duration":12000}`)}),
	}
	pdfFile := inbox.Message{
		ID: "9007199254740993203", UID: "10", Sender: "An Nguyễn", At: nowMS - 2000,
		Text:  "[Tệp] HopDong.pdf",
		Extra: inbox.Metadata(model.Message{MsgID: "9007199254740993203", MsgType: model.MsgTypeFile, RawContent: json.RawMessage(`{"fileName":"HopDong.pdf","href":"https://files.zadn.vn/hd.pdf","fileSize":4096}`)}),
	}
	expiredFile := inbox.Message{
		ID: "9007199254740993204", UID: "11", Sender: "Bình Trần", At: oldMS - 1000,
		Text:  "[Tệp] OldArchive.zip",
		Extra: inbox.Metadata(model.Message{MsgID: "9007199254740993204", MsgType: model.MsgTypeFile, RawContent: json.RawMessage(`{"fileName":"OldArchive.zip","href":"https://files.zadn.vn/old.zip","expired":true}`)}),
	}
	linkMsg := inbox.Message{
		ID: "9007199254740993205", UID: "10", Sender: "An Nguyễn", At: nowMS - 3000,
		Plain: true, Text: "Xem tài liệu https://zalo.me/pc",
	}
	stickerMsg := inbox.Message{
		ID: "9007199254740993206", UID: "10", Sender: "An Nguyễn", At: nowMS - 4000,
		Extra: inbox.Metadata(model.Message{MsgID: "9007199254740993206", MsgType: model.MsgTypeSticker, RawContent: json.RawMessage(`{"stickerId":1,"url":"https://sticker.zadn.vn/1.webp"}`)}),
	}

	if libraryKind(stickerMsg) != 0 {
		t.Fatal("stickers must not pollute Ảnh/Video media store tab")
	}
	if !libraryItemExpired(expiredFile, nowMS) || libraryItemExpired(pdfFile, nowMS) {
		t.Fatal("expired file detection failed")
	}

	// Tab + Sender + Date + Type filtering
	lib := &chatLibrary{tab: libraryTabMedia}
	if !lib.matchesFilters(photoMsg, now) || !lib.matchesFilters(videoMsg, now) || lib.matchesFilters(pdfFile, now) {
		t.Fatal("Ảnh/Video tab filter mismatch")
	}
	lib.typeFilter = 2 // Video only
	if lib.matchesFilters(photoMsg, now) || !lib.matchesFilters(videoMsg, now) {
		t.Fatal("Video sub-type filter failed")
	}
	lib.typeFilter = 0
	lib.senderFilter = "An Nguyễn"
	if !lib.matchesFilters(photoMsg, now) || lib.matchesFilters(videoMsg, now) {
		t.Fatal("sender filter failed")
	}
	lib.senderFilter = ""
	lib.dateFilter = libraryDate7Days
	if !lib.matchesFilters(photoMsg, now) || lib.matchesFilters(videoMsg, now) {
		t.Fatal("7-day date filter failed")
	}

	libFile := &chatLibrary{tab: libraryTabFile, typeFilter: 1} // PDF only
	if !libFile.matchesFilters(pdfFile, now) || libFile.matchesFilters(expiredFile, now) {
		t.Fatal("PDF file type filter failed")
	}
	libLink := &chatLibrary{tab: libraryTabLink}
	if !libLink.matchesFilters(linkMsg, now) || libLink.matchesFilters(pdfFile, now) {
		t.Fatal("Link tab filter failed")
	}

	// Server media store JSON parsing (>2^53 IDs, seconds->ms normalization, sub_type=2 video)
	rawServer := json.RawMessage(`{
		"items": [
			{"id":"1","global_msg_id":9007199254740993203,"owner_id":"10","type":"file","file_name":"HopDong.pdf","src_url":"https://files.zadn.vn/hd-fresh.pdf","file_size":8192,"checksum":"abc123","send_dttm":1734500000},
			{"id":"2","global_msg_id":"9007199254740993999","owner_id":"12","sender_name":"Chi Lê","type":"file","file_name":"ServerOnly.xlsx","src_url":"https://files.zadn.vn/s.xlsx","file_size":2048,"send_dttm":1734500100000}
		],
		"has_more": true,
		"last_id": "9007199254740993203"
	}`)
	srvItems, hasMore, lastID, ok := parseServerMediaItems(rawServer, "777", libraryTabFile)
	if !ok || !hasMore || lastID != "9007199254740993203" || len(srvItems) != 2 {
		t.Fatalf("parseServerMediaItems failed: ok=%v hasMore=%v lastID=%s len=%d", ok, hasMore, lastID, len(srvItems))
	}
	if srvItems[0].ID != "9007199254740993203" || srvItems[0].At != 1734500000*1000 {
		t.Fatalf("large ID or timestamp normalization failed: %+v", srvItems[0])
	}

	// Merge local + server: dedups ID 9007199254740993203, keeps local sender "An Nguyễn", enriches checksum from server, preserves server-only item
	merged := mergeLibraryItems([]inbox.Message{pdfFile, expiredFile}, srvItems)
	if len(merged) != 3 {
		t.Fatalf("expected 3 merged items, got %d", len(merged))
	}
	foundMerged := false
	for _, m := range merged {
		if m.ID == "9007199254740993203" {
			foundMerged = true
			if m.Sender != "An Nguyễn" || m.Card().Checksum != "abc123" {
				t.Fatalf("merge enrichment failed: sender=%q checksum=%q", m.Sender, m.Card().Checksum)
			}
		}
	}
	if !foundMerged {
		t.Fatal("merged item missing")
	}
}

func TestLibraryServerMediaStoreAPIs(t *testing.T) {
	var routes []string
	client := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		routes = append(routes, r.Method+" "+r.URL.Path)
		var body string
		switch r.URL.Path {
		case "/api/mediastore/list", "/api/media/oneone/list":
			body = `{"error_code":0,"data":{"items":[{"id":9007199254740993588,"global_msg_id":"9007199254740993501","owner_id":"9","type":"media","sub_type":1,"src_url":"https://photo.zadn.vn/s1.jpg","thumb_url":"https://photo.zadn.vn/s1-t.jpg","send_dttm":1734500000000}],"has_more":false,"last_id":"9007199254740993501"}}`
		case "/api/mediastore/preview", "/api/media/oneone/preview":
			body = `{"error_code":0,"data":[{"global_msg_id":"9007199254740993502","owner_id":"9","type":"file","file_name":"Spec.pdf","src_url":"https://files.zadn.vn/spec.pdf","send_dttm":1734500001000}]}`
		case "/api/mediastore/remove", "/api/media/oneone/remove":
			body = `{"error_code":0,"data":{"removed":1}}`
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			body = `{"error_code":0,"data":{}}`
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	// Group routes: CORE-0269, CORE-0271, CORE-0273
	items, _, _, err := fetchServerMediaStore(t.Context(), client, "44", false, libraryTabMedia, 30, "")
	if err != nil || len(items) != 1 || items[0].ID != "9007199254740993501" {
		t.Fatalf("ListMediaStore failed: err=%v items=%+v", err, items)
	}
	prev, err := fetchServerMediaPreview(t.Context(), client, "44", false)
	if err != nil || len(prev) != 1 || prev[0].Card().FileName != "Spec.pdf" {
		t.Fatalf("PreviewMediaStore failed: err=%v prev=%+v", err, prev)
	}
	if err := removeLibraryItems(t.Context(), client, nil, "44", false, items); err != nil {
		t.Fatalf("RemoveMediaStore failed: %v", err)
	}

	// Only Cloud of Me uses these routes: CORE-0270, CORE-0272, CORE-0274
	items, _, _, err = fetchServerMediaStore(t.Context(), client, "u999000", true, libraryTabMedia, 30, "")
	if err != nil || len(items) != 1 {
		t.Fatalf("ListOneOneMedia failed: err=%v", err)
	}
	prev, err = fetchServerMediaPreview(t.Context(), client, "u999000", true)
	if err != nil || len(prev) != 1 {
		t.Fatalf("PreviewOneOneMedia failed: err=%v", err)
	}
	if err := removeLibraryItems(t.Context(), client, nil, "u999000", true, items); err != nil {
		t.Fatalf("RemoveOneOneMedia failed: %v", err)
	}

	if items[0].Details().MediaStoreID != "9007199254740993588" {
		t.Fatal("media row id lost")
	}
	if got, _, _, err := fetchServerMediaStore(t.Context(), client, "u88", true, libraryTabMedia, 30, ""); err != nil || len(got) > 0 {
		t.Fatalf("unexpected DM list: %v %v", got, err)
	}
	if got, err := fetchServerMediaPreview(t.Context(), client, "u88", true); err != nil || len(got) > 0 {
		t.Fatalf("unexpected DM preview: %v %v", got, err)
	}
	if err := removeLibraryItems(t.Context(), client, nil, "u88", true, items); err == nil {
		t.Fatal("ordinary DM tried to remove a Cloud row")
	}
	wantRoutes := []string{
		"GET /api/mediastore/list",
		"POST /api/mediastore/preview",
		"POST /api/mediastore/remove",
		"GET /api/media/oneone/list",
		"POST /api/media/oneone/preview",
		"POST /api/media/oneone/remove",
	}
	if len(routes) != len(wantRoutes) {
		t.Fatalf("routes mismatch: got %v want %v", routes, wantRoutes)
	}
	for i, w := range wantRoutes {
		if routes[i] != w {
			t.Fatalf("route[%d] = %q want %q", i, routes[i], w)
		}
	}
}

func TestLibraryJumpToOriginalMessageAndSDLTabs(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldW, oldH, oldGroups, oldSelected, oldLive, oldOnline, oldPeople := W, H, groups, selected, live, online, people
	oldInfoOpen, oldOffset, oldHovering, oldQuery, oldUnread := infoOpen, offset, hovering, query, unread
	defer func() {
		dismissSheet()
		W, H, groups, selected, live, online, people = oldW, oldH, oldGroups, oldSelected, oldLive, oldOnline, oldPeople
		infoOpen, offset, hovering, query, unread = oldInfoOpen, oldOffset, oldHovering, oldQuery, oldUnread
	}()
	W, H = 1040, 720
	initSDL(true)
	defer shutdown()

	live = true
	online = nil
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("44", "Nhóm tài liệu", 5)
	s.Add(event.GroupMessage{GroupID: "44", Message: model.Message{
		UIDFrom: "9", MsgID: "501", SenderName: "An", MsgType: model.MsgTypeFile, TimestampMS: 1000,
		Attachment: &model.Attachment{Title: "TaiLieu.pdf", Href: "https://files.zadn.vn/tl.pdf"},
	}})
	s.Add(event.GroupMessage{GroupID: "44", Message: model.Message{
		UIDFrom: "9", MsgID: "502", SenderName: "An", MsgType: model.MsgTypeText, Content: "https://zalo.me", TimestampMS: 2000,
	}})
	installGroups(s, 2)

	lib := &chatLibrary{slot: 0, id: "44", tab: libraryTabFile}
	lib.open()
	if sheet == nil || sheet.library == nil {
		t.Fatal("library sheet did not open")
	}
	scene()

	// Click File -> Link tab via library.click
	b := sheet.bounds()
	tabW := (b.w - 24) / 3
	if !sheet.library.click(sheet, b, 12+2*tabW+tabW/2, 130) {
		t.Fatal("tab click missed")
	}
	if sheet == nil || sheet.library == nil || sheet.library.tab != libraryTabLink {
		t.Fatalf("tab did not switch to Link: %+v", sheet.library)
	}
	scene()

	// Open Link item menu and jump to original message 502
	// Row 0 is Filter bar, Row 1 is the Link message
	if len(sheet.rows) < 2 {
		t.Fatalf("expected link row, got %d rows", len(sheet.rows))
	}
	sheet.selectAt(1) // opens item action sheet
	if sheet == nil || len(sheet.rows) == 0 || sheet.rows[0].title != "Xem tin nhắn gốc" {
		t.Fatalf("expected jump-to-original action first, got %+v", sheet.rows)
	}
	sheet.selectAt(0) // jumpMessage(0, "44", "502", ...)
	if sheet != nil || groups.highlightID != "502" {
		t.Fatalf("jump to original message failed: sheet=%v highlight=%q", sheet, groups.highlightID)
	}
}

func TestLibraryRemovalPersistsWithoutDeletingChat(t *testing.T) {
	dir := t.TempDir()
	a, err := openArchive(dir, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if a != nil {
			_ = a.Close()
		}
	}()
	local := inbox.Message{ID: "21", GlobalID: "60001", Text: "[Tệp] Spec.pdf", Extra: inbox.Metadata(model.Message{MsgType: model.MsgTypeFile, RawContent: json.RawMessage(`{"fileName":"Spec.pdf","mediaStoreId":"forged","href":"https://files.zadn.vn/doc.pdf"}`)})}
	if local.Details().MediaStoreID != "" {
		t.Fatal("chat attachment supplied a store row id")
	}
	calls := 0
	c := makeMockFileClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/api/mediastore/remove" {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		body := `{"error_code":212,"error_message":"missing"}`
		if calls == 2 {
			body = `{"error_code":500,"error_message":"failed"}`
		}
		return mockJSONResp(r, body), nil
	})
	if err := removeLibraryItems(t.Context(), c, a, "u88", true, []inbox.Message{local}); err != nil || calls != 0 {
		t.Fatalf("local remove: calls %d err %v", calls, err)
	}
	rows, _, _, _ := parseServerMediaItems(json.RawMessage(`[{"id":"42","global_msg_id":"60001","type":"file","src_url":"https://files.zadn.vn/doc.pdf"},{"id":"43","global_msg_id":"60002","type":"file","src_url":"https://files.zadn.vn/other.pdf"}]`), "777", libraryTabFile)
	if len(rows) != 2 {
		t.Fatal("fixture")
	}
	merged := mergeLibraryItems([]inbox.Message{local}, rows[:1])
	if len(merged) != 1 || merged[0].ID != "21" || merged[0].Details().MediaStoreID != "42" {
		t.Fatalf("merged row identity: %+v", merged)
	}
	if err := removeLibraryItems(t.Context(), c, a, "g88", false, append(merged, rows[1])); err == nil || calls != 2 {
		t.Fatalf("partial remove: calls=%d err=%v", calls, err)
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(dir, "777")
	if err != nil {
		t.Fatal(err)
	}
	files, _, _, _ := loadMediaStorePage(t.Context(), nil, a, "u88", true, libraryTabFile, inbox.Message{}, "", []inbox.Message{local})
	if len(files) != 0 {
		t.Fatal("removed local row returned after restart")
	}
	_, preview, _ := loadThreadMediaPreviews(t.Context(), nil, a, "u88", true, []inbox.Message{local})
	if len(preview) != 0 {
		t.Fatal("removed row returned in preview")
	}
	group := append([]inbox.Message(nil), rows...)
	if err := filterRemovedMedia(a, "g88", &group); err != nil || len(group) != 1 || group[0].ID != "60002" {
		t.Fatalf("successful or failed row handled incorrectly: %+v err=%v", group, err)
	}
	other := []inbox.Message{local}
	if err := filterRemovedMedia(a, "u89", &other); err != nil || len(other) != 1 {
		t.Fatal("other conversation was affected")
	}
	if err := a.redact(t.Context(), "u88", other); err != nil || other[0].Recalled || other[0].DeletedForMe {
		t.Fatal("deleting media removed the original chat message")
	}
}
