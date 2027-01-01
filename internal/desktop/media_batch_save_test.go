package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type albumFolderProbe struct {
	dir          string
	picks        int
	paths        []string
	photo, video []byte
}

func albumTestResponse(req *http.Request, status int, data []byte) *http.Response {
	return &http.Response{StatusCode: status, ContentLength: int64(len(data)), Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(data)), Request: req}
}

func setupAlbumFolder(t *testing.T) *albumFolderProbe {
	t.Helper()
	setupPhotoActionProbe(t)
	p := &albumFolderProbe{dir: t.TempDir(), photo: makeSolidPNG(t, 90, 50, color.NRGBA{R: 66, A: 255}), video: []byte("\x00\x00\x00\x18ftypisom\x00\x00\x00\x00isommp42")}
	old := pickMediaSaveDirectory
	t.Cleanup(func() { pickMediaSaveDirectory = old })
	pickMediaSaveDirectory = func(done func(string, error)) { p.picks++; done(p.dir, nil) }
	pickMediaSaveFile = func(name, _ string, done func(string, error)) { p.picks++; done(filepath.Join(p.dir, name), nil) }
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		p.paths = append(p.paths, r.URL.Path)
		if r.URL.Host != "photo.zadn.vn" || r.Method != "GET" || r.Header.Get("Cookie") != "" {
			return nil, errors.New("unexpected destination or session data")
		}
		switch r.URL.Path {
		case "/missing.jpg":
			return albumTestResponse(r, 404, nil), nil
		case "/bad.jpg":
			return albumTestResponse(r, 200, []byte("<html><body>Not found</body></html>")), nil
		case "/short.jpg":
			resp := albumTestResponse(r, 200, p.photo)
			resp.ContentLength += 10
			return resp, nil
		case "/redirect.jpg":
			resp := albumTestResponse(r, 302, nil)
			resp.Header.Set("Location", "https://outside.example.com/a.jpg")
			return resp, nil
		case "/b.mp4":
			return albumTestResponse(r, 200, p.video), nil
		default:
			return albumTestResponse(r, 200, p.photo), nil
		}
	})}
	return p
}

func waitAlbumDownload(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { online.wg.Wait(); close(done) }()
	deadline := time.After(8 * time.Second)
	for {
		drainSDLQueue()
		select {
		case <-done:
			drainSDLQueue()
			return
		case <-deadline:
			t.Fatal("download task did not finish")
		case <-time.After(time.Millisecond):
		}
	}
}

func (p *albumFolderProbe) count(t *testing.T) int {
	t.Helper()
	files, err := os.ReadDir(p.dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

func TestAlbumDownloadFolderOnceThroughEachWindow(t *testing.T) {
	for _, action := range []string{"menu", "multi", "panel", "library"} {
		t.Run(action, func(t *testing.T) {
			p := setupAlbumFolder(t)
			m := selectedAlbumFixture(t)
			switch action {
			case "menu":
				messageMenu(m, 390, 310)
				pickPhotoMenu(t, "Lưu 2 ảnh/video về máy")
			case "multi":
				groups.selection = &messageSelection{thread: "u400", items: map[string]inbox.Message{m.ID: m}}
				groups.selection.download()
				if groups.selection != nil {
					t.Fatal("selection remained open")
				}
			case "panel":
				rightPanel.threadID = "u400"
				rpDownloadMediaItem(m)
			case "library":
				l := &chatLibrary{slot: 0, id: "u400"}
				l.openItemMenu(&deskSheet{}, m, 1, false)
				_, row := findSheetRow("Tải xuống")
				if row == nil || row.pick == nil {
					t.Fatal("library lacks album download")
				}
				row.pick()
			}
			waitAlbumDownload(t)
			if p.picks != 1 || !slices.Equal(p.paths, []string{"/ha.jpg", "/b.mp4"}) || p.count(t) != 2 || !strings.Contains(toast, "2/2") {
				t.Fatalf("picker=%d paths=%v count=%d status=%q", p.picks, p.paths, p.count(t), toast)
			}
			for _, i := range []int{0, 3} {
				e, ok := buildPhotoEntry(m, i)
				if !ok {
					t.Fatal("missing saved child")
				}
				path := viewerDownloadedPath(e)
				data, err := os.ReadFile(path)
				want := p.photo
				if i == 3 {
					want = p.video
				}
				if err != nil || filepath.Dir(path) != p.dir || !bytes.Equal(want, data) {
					t.Fatalf("wrong file at child %d, err=%v", i, err)
				}
			}
		})
	}
}

func TestAlbumDownloadRenditionsContainmentAndPartialSummary(t *testing.T) {
	p := setupAlbumFolder(t)
	kept := filepath.Join(p.dir, "photo.jpg")
	if err := os.WriteFile(kept, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	m := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[
 {"fileName":"../../photo.jpg","hdUrl":"https://photo.zadn.vn/missing.jpg","oriUrl":"https://photo.zadn.vn/original.jpg","href":"https://photo.zadn.vn/standard.jpg","thumb":"https://photo.zadn.vn/never.jpg"},
 {"fileName":"..\\photo.jpg","hdUrl":"https://outside.example.com/a.jpg","href":"https://photo.zadn.vn/fallback.jpg"},
 {"fileName":"photo.jpg","href":"https://photo.zadn.vn/redirect.jpg"},
 {"fileName":"photo.jpg","href":"https://photo.zadn.vn/bad.jpg"},
 {"fileName":"photo.jpg","href":"https://photo.zadn.vn/short.jpg"},
 {"fileName":"photo.jpg","href":"https://photo.zadn.vn/wrong.jpg","md5":"00000000000000000000000000000000"},
 {"msgType":18,"href":"https://photo.zadn.vn/poster.jpg"},
 {"href":"https://outside.example.com/not-allowed.jpg"}
 ]}`)
	m.ThreadID = "u400"
	downloadSelectedMedia([]inbox.Message{m}, "u400", nil)
	waitAlbumDownload(t)
	if !slices.Equal(p.paths, []string{"/missing.jpg", "/original.jpg", "/fallback.jpg", "/redirect.jpg", "/bad.jpg", "/short.jpg", "/wrong.jpg", "/poster.jpg"}) {
		t.Fatalf("wrong sources %v", p.paths)
	}
	if got, err := os.ReadFile(kept); err != nil || string(got) != "existing" {
		t.Fatal("pre-existing file damaged")
	}
	if p.count(t) != 3 || !strings.Contains(toast, "2/7") || !strings.Contains(toast, "5 lỗi") {
		t.Fatalf("files=%d toast=%q", p.count(t), toast)
	}
	for _, name := range []string{"photo (1).jpg", "photo (2).jpg"} {
		got, err := os.ReadFile(filepath.Join(p.dir, name))
		if err != nil || !bytes.Equal(got, p.photo) {
			t.Fatalf("missing %q err=%v", name, err)
		}
	}
}

func TestAlbumDownloadCancelledChooserAndExpiredSession(t *testing.T) {
	for _, mode := range []string{"cancel", "different-account", "invalid-path", "locked", "removed", "folder-gone", "different-thread"} {
		t.Run(mode, func(t *testing.T) {
			p := setupAlbumFolder(t)
			m := selectedAlbumFixture(t)
			if mode == "different-thread" {
				m.ThreadID = "u401"
			}
			n := online
			defer func() { online = n }()
			pickMediaSaveDirectory = func(done func(string, error)) {
				folder := p.dir
				switch mode {
				case "cancel":
					folder = ""
				case "different-account":
					online = &network{hidden: knownHiddenState()}
				case "invalid-path":
					folder = "relative"
				case "locked":
					screenLock.mode = "locked"
				case "removed":
					groups.rows[0].Removed = true
				case "folder-gone":
					folder = filepath.Join(p.dir, "missing")
				}
				done(folder, nil)
			}
			downloadSelectedMedia([]inbox.Message{m}, "u400", nil)
			online = n
			waitAlbumDownload(t)
			if p.count(t) != 0 || len(p.paths) != 0 || strings.Contains(toast, "Đã tải") {
				t.Fatalf("files=%d requests=%d status=%q", p.count(t), len(p.paths), toast)
			}
		})
	}
}

func TestAlbumDownloadCheckEachChildAndPerItemSharing(t *testing.T) {
	p := setupAlbumFolder(t)
	m := selectedAlbumFixture(t)
	st := inbox.NewPrivate()
	defer st.Close()
	st.Describe("u400", "Conversation", 2)
	groups.store = st
	st.Recall("u400", "51")
	downloadSelectedMedia([]inbox.Message{m}, "u400", nil)
	waitAlbumDownload(t)
	if !slices.Equal(p.paths, []string{"/b.mp4"}) || p.count(t) != 1 || !strings.Contains(toast, "1 đã hủy") {
		t.Fatalf("did not recheck child state, paths=%v count=%d status=%q", p.paths, p.count(t), toast)
	}
	old := policyForThread("u400")
	defer setThreadPolicy("u400", old)
	setBlockSharingPolicy("u400", true)
	doc := syntheticCard(model.MsgTypeFile, `{"href":"https://photo.zadn.vn/doc.pdf","title":"doc.pdf"}`)
	doc.ID, doc.ThreadID = "79", "u400"
	groups.selection = &messageSelection{thread: "u400", items: map[string]inbox.Message{m.ID: m, doc.ID: doc}}
	if groups.selection.buttons()[2].disabled {
		t.Fatal("message with protected images also suppressed unrelated file")
	}
	groups.selection.download()
	waitAlbumDownload(t)
	if !slices.Equal(p.paths, []string{"/b.mp4", "/doc.pdf"}) || p.count(t) != 2 {
		t.Fatalf("sharing policy applied incorrectly: %v", p.paths)
	}
}

type abortingPhotoReader struct {
	data   []byte
	cancel context.CancelFunc
	done   bool
}

func (r *abortingPhotoReader) Read(dst []byte) (int, error) {
	if !r.done {
		r.done = true
		return copy(dst, r.data), nil
	}
	r.cancel()
	return 0, io.EOF
}
func TestAlbumDownloadCancellationDuringLastReadCleansFile(t *testing.T) {
	p := setupAlbumFolder(t)
	ctx, cancel := context.WithCancel(online.ctx)
	defer cancel()
	online.ctx = ctx
	http.DefaultClient.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
		p.paths = append(p.paths, r.URL.Path)
		raw := append(slices.Clone(p.photo), make([]byte, 4096)...)
		resp := albumTestResponse(r, 200, raw)
		resp.Body = io.NopCloser(&abortingPhotoReader{data: raw, cancel: cancel})
		return resp, nil
	})
	downloadSelectedMedia([]inbox.Message{selectedAlbumFixture(t)}, "u400", nil)
	waitAlbumDownload(t)
	if p.count(t) != 0 || !slices.Equal(p.paths, []string{"/ha.jpg"}) || strings.Contains(toast, "Đã tải") {
		t.Fatalf("failed to stop cancellation, files=%d paths=%v status=%q", p.count(t), p.paths, toast)
	}
}

func TestAlbumDownloadHoverTargetsSelectedItemOnly(t *testing.T) {
	for _, mode := range []string{"normal", "mismatched-index", "recalled", "protected", "revoke-while-choosing"} {
		t.Run(mode, func(t *testing.T) {
			p := setupAlbumFolder(t)
			m := syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[
			 {"msgId":"41","href":"https://photo.zadn.vn/other.jpg"},
			 {"msgId":"42","hdUrl":"https://photo.zadn.vn/missing.jpg","oriUrl":"https://photo.zadn.vn/original.jpg","href":"https://photo.zadn.vn/preview.jpg"}
			]}`)
			m.ThreadID = "u400"
			st := inbox.NewPrivate()
			defer st.Close()
			st.Describe("u400", "Conversation", 2)
			groups.store = st
			old := policyForThread("u400")
			defer setThreadPolicy("u400", old)
			tile := syntheticItemMessage(m, m.Card().Items[1], 1)
			hit := cardSubHit{action: "photo_download", msg: tile, parentMsg: m, index: 1}
			switch mode {
			case "mismatched-index":
				hit.index = 0
			case "recalled":
				st.Recall("u400", "42")
			case "protected":
				setBlockSharingPolicy("u400", true)
			case "revoke-while-choosing":
				pickMediaSaveFile = func(name, _ string, done func(string, error)) {
					st.Recall("u400", "42")
					done(filepath.Join(p.dir, name), nil)
				}
			}
			executeCardSubHit(hit, 10, 10)
			waitAlbumDownload(t)
			if mode != "normal" {
				if p.count(t) > 0 || len(p.paths) != 0 || strings.Contains(toast, "Đã tải về:") {
					t.Fatalf("invalid tile reached network: %v", p.paths)
				}
				return
			}
			if p.picks != 1 || p.count(t) != 1 || !slices.Equal(p.paths, []string{"/missing.jpg", "/original.jpg"}) {
				t.Fatalf("picker=%d files=%d sources=%v", p.picks, p.count(t), p.paths)
			}
			for i := 0; i < 2; i++ {
				e, _ := buildPhotoEntry(m, i)
				path := viewerDownloadedPath(e)
				if i == 0 && path != "" || i == 1 && filepath.Dir(path) != p.dir {
					t.Fatalf("wrong saved item %d", i)
				}
			}
		})
	}
}

type shortAlbumWriter struct{}

func (shortAlbumWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }
func TestAlbumDownloadShortWriteFails(t *testing.T) {
	err := writeDownloadStream(context.Background(), shortAlbumWriter{}, strings.NewReader("blob"), 1024, 4, "", nil)
	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write reported success: %v", err)
	}
}

func TestAlbumDownloadSiblingRowsAndArchiveBoundary(t *testing.T) {
	for _, mode := range []string{"all", "single-selection", "missing", "forgotten", "inline"} {
		t.Run(mode, func(t *testing.T) {
			p := setupAlbumFolder(t)
			a, err := openArchive(t.TempDir(), "album-test")
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			online.archive = a
			row := func(mid, album string, index int, ts int64) inbox.Message {
				m := syntheticCard(model.MsgTypePhoto, fmt.Sprintf(`{"groupLayoutId":"%s","idInGroup":%d,"totalItemInGroup":3,"href":"https://photo.zadn.vn/%s.jpg"}`, album, index, mid))
				m.ThreadID, m.ID, m.At, m.ClientID = "u400", mid, ts, mid
				return m
			}
			first, second, third := row("71", "album", 0, 1000), row("72", "album", 1, 1001), row("73", "album", 2, 1002)
			groups.page = []inbox.Message{second, first}
			a.Put("u400", first)
			a.Put("u400", second)
			wrong := row("74", "album", 2, 1002)
			wrong.UID = "unrelated"
			a.Put("u400", wrong)
			a.Put("u400", row("75", "other", 2, 1002))
			if mode != "missing" {
				a.Put("u400", third)
			}
			if mode == "forgotten" {
				a.Forget("u400", "72")
			}
			if err := a.Flush(); err != nil {
				t.Fatal(err)
			}
			var want []string
			switch mode {
			case "inline":
				m := syntheticCard(inbox.MsgTypePhotoGroup, `{"albumId":"album","total":3,"items":[
					{"msgId":"71","href":"https://photo.zadn.vn/71.jpg"},
					{"msgId":"72","href":"https://photo.zadn.vn/72.jpg"}
				]}`)
				m.At, m.ThreadID = 1001, "u400"
				messageMenu(m, 390, 310)
				pickPhotoMenu(t, "Lưu 2 ảnh/video về máy")
				want = []string{"/71.jpg", "/72.jpg", "/73.jpg"}
			case "single-selection":
				groups.selection = &messageSelection{thread: "u400", items: map[string]inbox.Message{second.ID: second}}
				groups.selection.download()
				want = []string{"/72.jpg"}
			default:
				// The timeline's overflow menu can be anchored just outside
				// its tile. The command must still resolve all sibling rows.
				messageMenu(second, 390, 310)
				pickPhotoMenu(t, "Lưu 2 ảnh/video về máy")
				want = []string{"/71.jpg", "/72.jpg", "/73.jpg"}
				if mode == "missing" {
					want = want[:2]
				}
				if mode == "forgotten" {
					want = []string{"/71.jpg", "/73.jpg"}
				}
			}
			waitAlbumDownload(t)
			if p.picks != 1 || !slices.Equal(want, p.paths) || p.count(t) != len(want) {
				t.Fatalf("files=%d expected=%v paths=%v picks=%d status=%q", p.count(t), want, p.paths, p.picks, toast)
			}
			if mode == "missing" && (!strings.Contains(toast, "2/3") || strings.Contains(toast, "2/2")) {
				t.Fatalf("claimed success for an incomplete album: %q", toast)
			}
		})
	}
}
