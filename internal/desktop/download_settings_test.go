package desktop

import (
	"github.com/kami2k1/zalo-api/model"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
	"zalo-go/internal/inbox"
)

func TestMessageSettingsChangeDownloadFolderSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetSettingsProfP5TestState(t)
	old, oldLocal, oldGroups := online, local, groups
	groups = &groupView{personal: &organizer{}}
	online, local = nil, nil
	defer func() { online, local, groups = old, oldLocal, oldGroups }()
	initSDL(true)
	defer shutdown()
	W, H = 980, 780
	openSettingsModal(settingsTabMessages)
	defer closeSettingsModal()
	drawSettingsModal()
	find := func(id string) rect {
		for _, h := range settingsUI.hits {
			if h.id == id {
				return h.r
			}
		}
		return rect{}
	}
	if r := find("msg:changeDl"); r.W == 0 || r.H == 0 {
		t.Fatal("missing Change action on the file destination row")
	}
	if r := find("msg:openDl"); r.W == 0 || r.H == 0 {
		t.Fatal("missing clickable folder path")
	}
	oldPick := pickDownloadFolder
	defer func() { pickDownloadFolder = oldPick }()
	dir := t.TempDir()
	pickDownloadFolder = func(initial string, done func(string, error)) {
		if initial != downloadTarget("").path {
			t.Fatal("wrong default folder")
		}
		done(dir, nil)
	}
	click := func(id string) {
		r := find(id)
		if !settingsModalClick(int(r.X+r.W/2), int(r.Y+r.H/2)) {
			t.Fatal(id)
		}
	}
	click("msg:changeDl")
	if settingsUI.prefs.DownloadDir != dir {
		t.Fatal("click did not change folder")
	}
	drawSettingsModal()
	opened := make(chan string, 1)
	openDirOSFn = func(path string) error { opened <- path; return nil }
	click("msg:openDl")
	select {
	case path := <-opened:
		if path != dir {
			t.Fatal("opened the wrong folder")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("path did not open")
	}

}

func TestDownloadFolderAccountAndStaleResults(t *testing.T) {
	resetSettingsProfP5TestState(t)
	old, oldLocal, oldPick := online, local, pickDownloadFolder
	defer func() { online, local, pickDownloadFolder = old, oldLocal, oldPick }()
	root := t.TempDir()
	open := func(id string) *archive {
		a, err := openArchive(root, model.ID(id))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open("101")
	b := open("102")
	defer b.Close()
	n := &network{archive: a, ctx: withSavedPhotoSession(t.Context())}
	online, local = n, nil
	s := &settingsUI
	s.open, s.tab = true, settingsTabMessages
	loadSettingsModalPrefs()
	sessionPhotos(n.ctx).dialogDir = t.TempDir()
	var accept func(string, error)
	calls := 0
	pickDownloadFolder = func(_ string, f func(string, error)) { calls++; accept = f }
	d1, d2 := t.TempDir(), t.TempDir()
	s.chooseDownloadFolder()
	s.chooseDownloadFolder()
	if calls != 1 {
		t.Fatal("duplicate dialog")
	}
	accept(d1, nil)
	if s.prefs.DownloadDir != d1 || sessionPhotos(n.ctx).dialogDir != "" {
		t.Fatal("selection lost or old save-as suggestion retained")
	}
	for _, path := range []string{"", "relative"} {
		s.chooseDownloadFolder()
		accept(path, nil)
		if s.prefs.DownloadDir != d1 {
			t.Fatal("invalid path replaced setting")
		}
	}
	s.chooseDownloadFolder()
	n.archive = b
	loadSettingsModalPrefs()
	accept(d2, nil)
	if s.prefs.DownloadDir != "" {
		t.Fatal("account changed while choosing")
	}
	n.archive = a
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	n.archive = open("101")
	defer n.archive.Close()
	loadSettingsModalPrefs()
	if s.prefs.DownloadDir != d1 {
		t.Fatal("folder lost after reopening account")
	}
	s.chooseDownloadFolder()
	stale := accept
	closeSettingsModal()
	s.open = true
	s.chooseDownloadFolder()
	stale(d2, nil)
	if s.prefs.DownloadDir != d1 || s.folderRequest == nil {
		t.Fatal("stale dialog affected new one")
	}
	accept(d2, nil)
	if s.prefs.DownloadDir != d2 {
		t.Fatal("fresh selection lost")
	}
}

func TestCardDownloadKeepsFolderAndRejectsMissingDrive(t *testing.T) {
	resetSettingsProfP5TestState(t)
	old, client := online, http.DefaultClient
	n := &network{ctx: t.Context(), wg: &sync.WaitGroup{}}
	online = n
	m := inbox.Message{ID: "7326", ThreadID: "u222", At: 1400}
	key := messageStateKey(m)
	saved := fileCardTransfers[key]
	defer func() {
		n.wg.Wait()
		online, http.DefaultClient = old, client
		if saved != nil {
			fileCardTransfers[key] = saved
		} else {
			delete(fileCardTransfers, key)
		}
	}()
	calls := 0
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return albumTestResponse(r, 200, []byte("demo")), nil
	})}
	c := inbox.Card{FileName: "kiem-tra.txt", URL: "https://photo.zadn.vn/kiem-tra.txt", Size: 4}
	dir := t.TempDir()
	settingsUI.prefs.DownloadDir = dir
	if !startFileCardDownload(m, c) {
		t.Fatal("download refused")
	}
	settingsUI.prefs.DownloadDir = filepath.Join(t.TempDir(), "absent")
	n.wg.Wait()
	st := fileCardTransfers[key]
	if st == nil || st.status != fileTransferDone || filepath.Dir(st.localPath) != dir {
		t.Fatalf("wrong destination: %+v", st)
	}
	if b, e := os.ReadFile(st.localPath); e != nil || string(b) != "demo" {
		t.Fatal("wrong download contents")
	}
	if !startFileCardDownload(m, c) {
		t.Fatal("download refused")
	}
	n.wg.Wait()
	if calls != 1 || fileCardTransfers[key].status != fileTransferError {
		t.Fatal("missing drive should fail before any request")
	}
	if _, err := os.Stat(settingsUI.prefs.DownloadDir); !os.IsNotExist(err) {
		t.Fatal("missing drive recreated")
	}
}

func TestPhotoSaveAsAccountDefaultAndRecentFolder(t *testing.T) {
	resetSettingsProfP5TestState(t)
	p := setupAlbumFolder(t)
	online.ctx = withSavedPhotoSession(online.ctx)
	settingsUI.prefs.DownloadDir = t.TempDir()
	m := syntheticCard(model.MsgTypePhoto, `{"href":"https://photo.zadn.vn/Cat.png"}`)
	m.ThreadID = "u400"
	choices := 0
	for _, expected := range []string{settingsUI.prefs.DownloadDir, p.dir} {
		pickMediaSaveFile = func(name, dir string, done func(string, error)) {
			choices++
			if dir != expected {
				t.Fatal("save as ignored configured or recent folder")
			}
			done("", nil)
		}
		saveMessageMediaAs(m, "u400")
		sessionPhotos(online.ctx).dialogDir = p.dir
	}
	if choices != 2 || len(p.paths) != 0 {
		t.Fatal("canceled chooser downloaded a photo")
	}
}
