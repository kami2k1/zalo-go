package desktop

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"zalo-go/internal/filedialog"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func saveAsFixture() inbox.Message {
	m := syntheticCard(model.MsgTypePhoto, `{"fileName":"..\\cảnh đẹp.jpg.jxl","href":"https://photo.zadn.vn/standard.jpg","thumb":"https://photo.zadn.vn/thumb.jpg","hdUrl":"https://photo.zadn.vn/best.jpg?token=placeholder"}`)
	m.ThreadID = "u400"
	return m
}

func TestPhotoSaveAsSingleEntryPoints(t *testing.T) {
	for _, action := range []string{"chat-menu", "chat-hover", "album-hover", "right-panel", "library", "viewer", "viewer-menu", "viewer-cancel", "viewer-closed"} {
		t.Run(action, func(t *testing.T) {
			p := setupAlbumFolder(t)
			m := saveAsFixture()
			online.ctx = withSavedPhotoSession(online.ctx)
			path := filepath.Join(p.dir, "Tên mới.jpg")
			count := 0
			pickMediaSaveDirectory = func(func(string, error)) { t.Fatal("single action used folder chooser") }
			pickMediaSaveFile = func(name, dir string, done func(string, error)) {
				count++
				if name != "cảnh đẹp.jpg" || dir != "" {
					t.Errorf("suggestion=%q dir=%q", name, dir)
				}
				switch action {
				case "viewer-cancel":
					done("", nil)
				case "viewer-closed":
					viewer.cleanupResources()
					done(path, nil)
				default:
					done(path, nil)
				}
			}
			wantIndex := -1
			switch action {
			case "chat-menu":
				messageMenu(m, 310, 250)
				pickPhotoMenu(t, "Lưu về máy")
			case "chat-hover":
				executeCardSubHit(cardSubHit{action: "photo_download", msg: m}, 0, 0)
			case "album-hover":
				m = syntheticCard(inbox.MsgTypePhotoGroup, `{"items":[{"href":"https://photo.zadn.vn/other.jpg"},{"fileName":"cảnh đẹp.jpg","hdUrl":"https://photo.zadn.vn/best.jpg"}]}`)
				m.ThreadID = "u400"
				wantIndex = 1
				tile := syntheticItemMessage(m, m.Card().Items[1], 1)
				executeCardSubHit(cardSubHit{action: "photo_download", msg: tile, parentMsg: m, index: 1}, 0, 0)
			case "right-panel":
				rightPanel.threadID = "u400"
				rpDownloadMediaItem(m)
			case "library":
				l := &chatLibrary{slot: 0, id: "u400"}
				l.openItemMenu(&deskSheet{}, m, 1, false)
				_, row := findSheetRow("Lưu về máy")
				if row == nil || row.pick == nil {
					t.Fatal("missing Save As action")
				}
				row.pick()
			default:
				viewer.message = m
				viewer.entry, _ = buildPhotoEntry(m, -1)
				viewer.hdMode = true
				if action == "viewer-menu" {
					viewer.startDownloadEntry(viewer.entry)
				} else {
					viewer.startDownload()
				}
			}
			waitAlbumDownload(t)
			if strings.HasPrefix(action, "viewer") {
				pollPhotoLocked()
			}
			if count != 1 || viewer.dlChoosing || viewer.dlPending != nil {
				t.Fatalf("dialogs=%d, choosing=%v pending=%v", count, viewer.dlChoosing, viewer.dlPending != nil)
			}
			if action == "viewer-cancel" || action == "viewer-closed" {
				if p.count(t) != 0 || len(p.paths) != 0 || strings.Contains(viewer.dlStatus, "Đã lưu") {
					t.Fatal("cancel did not stop download")
				}
				return
			}
			got, err := os.ReadFile(path)
			e, _ := buildPhotoEntry(m, wantIndex)
			if wantIndex < 0 && downloadedFilePathForMessage(m) != path {
				t.Error("message lost Save As path")
			}
			if err != nil || !bytes.Equal(got, p.photo) || p.count(t) != 1 || !slices.Equal(p.paths, []string{"/best.jpg"}) || viewerDownloadedPath(e) != path || strings.Contains(toast, "Downloads/ZaloGo") {
				t.Fatalf("files=%d GET=%v err=%v saved=%v toast=%q", p.count(t), p.paths, err, viewerDownloadedPath(e) == path, toast)
			}
			if c := sessionPhotos(online.ctx); c.dialogDir != p.dir {
				t.Fatal("last save folder not remembered")
			}
		})
	}
}

func TestPhotoSaveAsRefusesUnsafeOrChangedDestination(t *testing.T) {
	for _, mode := range []string{"cancel", "relative", "executable", "missing", "picker-error", "already-exists", "late-collision", "session", "sharing", "stale-child"} {
		t.Run(mode, func(t *testing.T) {
			p := setupAlbumFolder(t)
			m := saveAsFixture()
			path := filepath.Join(p.dir, "photo.jpg")
			keep := []byte("keep me")
			blocked := policyForThread("u400")
			defer setThreadPolicy("u400", blocked)
			n := online
			defer func() { online = n }()
			if mode == "late-collision" {
				http.DefaultClient.Transport = fakeTransport(func(r *http.Request) (*http.Response, error) {
					if err := os.WriteFile(path, keep, 0600); err != nil {
						return nil, err
					}
					return albumTestResponse(r, http.StatusOK, p.photo), nil
				})
			}
			var choose func(string, error)
			pickMediaSaveFile = func(name, dir string, done func(string, error)) { choose = done }
			saveMessageMediaAs(m, "u400")
			if choose == nil {
				t.Fatal("no save dialog")
			}
			switch mode {
			case "cancel":
				choose("", nil)
			case "relative":
				choose(".."+string(os.PathSeparator)+"file.jpg", nil)
			case "executable":
				choose(filepath.Join(p.dir, "thing.exe"), nil)
			case "missing":
				choose(filepath.Join(p.dir, "missing", "photo.jpg"), nil)
			case "picker-error":
				choose(path, errors.New("cancel"))
			case "already-exists":
				if err := os.WriteFile(path, keep, 0600); err != nil {
					t.Fatal(err)
				}
				choose(path, nil)
			case "session":
				online = &network{}
				choose(path, nil)
				online = n
			case "sharing":
				setBlockSharingPolicy("u400", true)
				choose(path, nil)
			case "stale-child":
				st := inbox.NewPrivate()
				defer st.Close()
				st.Describe("u400", "Conversation", 2)
				groups.store = st
				st.Recall("u400", model.ID(m.ID))
				choose(path, nil)
			default:
				choose(path, nil)
			}
			waitAlbumDownload(t)
			if mode == "already-exists" || mode == "late-collision" {
				data, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(data, keep) || p.count(t) != 1 {
					t.Fatal("destination overwritten")
				}
			} else if p.count(t) > 0 {
				t.Fatal("unexpected output")
			}
			if len(p.paths) > 0 || strings.HasPrefix(toast, "Đã lưu") {
				t.Fatalf("unapproved request or success %v %q", p.paths, toast)
			}
		})
	}
}

func TestPhotoSaveAsNameAndRecentFolder(t *testing.T) {
	p := setupAlbumFolder(t)
	online.ctx = withSavedPhotoSession(online.ctx)
	path := filepath.Join(p.dir, "đã có.jpg")
	if err := os.WriteFile(path, []byte{3}, 0600); err != nil {
		t.Fatal(err)
	}
	if got := initialMediaSavePath("đã có.jpg", p.dir); got != filepath.Join(p.dir, "đã có (1).jpg") {
		t.Errorf("suggestion %q", got)
	}
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/Cat.png?token=placeholder"}`)
	m.ThreadID = "u400"
	for i := range 2 {
		pickMediaSaveFile = func(name, dir string, done func(string, error)) {
			if name != "Cat.png" || i == 1 && dir != p.dir || i == 0 && dir != "" {
				t.Errorf("name=%q recent=%q", name, dir)
			}
			if i == 0 {
				done(filepath.Join(p.dir, "ảnh"), nil)
			} else {
				done("", nil)
			}
		}
		saveMessageMediaAs(m, "u400")
		waitAlbumDownload(t)
	}
	if data, err := os.ReadFile(filepath.Join(p.dir, "ảnh.png")); err != nil || !bytes.Equal(data, p.photo) {
		t.Fatalf("wrong media bytes: %v", err)
	}
	if len(p.paths) != 1 {
		t.Fatal("second chooser cancellation initiated download")
	}
}

func TestPhotoSaveAsVideoAndDialogFilters(t *testing.T) {
	p := setupAlbumFolder(t)
	if !slices.Equal(filedialog.MediaSaveFilters("png"), []string{"PNG Files", "*.png", "JPG Files", "*.jpg"}) || !slices.Equal(filedialog.MediaSaveFilters("mp4"), []string{"MP4 Files", "*.mp4", "All Files", "*.*"}) {
		t.Fatal("missing photo/video filters")
	}
	m := syntheticCard(model.MsgTypeVideo, `{"href":"https://photo.zadn.vn/b.mp4","thumb":"https://photo.zadn.vn/poster.jpg"}`)
	m.ThreadID = "u400"
	pickMediaSaveFile = func(name, _ string, done func(string, error)) {
		if name != "b.mp4" {
			t.Errorf("wrong video suggestion: %s", name)
		}
		done(filepath.Join(p.dir, "đoạn phim"), nil)
	}
	saveMessageMediaAs(m, "u400")
	waitAlbumDownload(t)
	data, err := os.ReadFile(filepath.Join(p.dir, "đoạn phim.mp4"))
	if err != nil || !bytes.Equal(data, p.video) || !slices.Equal(p.paths, []string{"/b.mp4"}) {
		t.Fatalf("video saved the poster: paths=%v, err=%v", p.paths, err)
	}
}
