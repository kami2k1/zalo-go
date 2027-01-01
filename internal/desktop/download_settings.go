package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"zalo-go/internal/filedialog"

	zalo "github.com/kami2k1/zalo-api"
)

// Read the preference on SDL. Downloads that are already running keep the
// destination selected by the initiating account, even after a profile switch.
// Storage reports and history exports use their own managed directories;
// never walk or account for unrelated files in a user-selected folder.
type downloadDestination struct {
	path   string
	custom bool
}

func downloadTarget(configured string) downloadDestination {
	if configured != "" {
		if !filepath.IsAbs(configured) || strings.ContainsRune(configured, 0) {
			return downloadDestination{custom: true}
		}
		return downloadDestination{path: filepath.Clean(configured), custom: true}
	}
	dir, _ := safeDownloadDir()
	return downloadDestination{path: dir}
}

func activeDownloadTarget() downloadDestination {
	return downloadTarget(settingsUI.prefs.DownloadDir)
}

// Stat only on a worker. Missing removable drives must not redirect a save
// to the system drive, or create a directory on a different mount.
func (d downloadDestination) forSave() (string, error) {
	if d.path == "" || !filepath.IsAbs(d.path) {
		return "", errors.New("không có thư mục tải về hợp lệ")
	}
	if d.custom {
		if st, err := os.Stat(d.path); err != nil || !st.IsDir() {
			return "", errors.New("thư mục tải về không khả dụng")
		}
	}
	return d.path, nil
}

func (d downloadDestination) open() error {
	dir, err := d.forSave()
	if err != nil {
		return err
	}
	if !d.custom {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	return openFolderInOS(dir)
}

type downloadFolderRequest struct{ client *zalo.Client }

var pickDownloadFolder = func(initial string, done func(string, error)) {
	owner := filedialog.Owner()
	go func() {
		dir, err := filedialog.ChooseFolderAt(initial, owner)
		if err == nil && dir != "" {
			dir, err = downloadTarget(dir).forSave()
		}
		runOnSDLThread(func() { done(dir, err) })
	}()
}

func (s *settingsModalState) chooseDownloadFolder() {
	if !s.open || s.tab != settingsTabMessages || s.folderRequest != nil || screenLock.open() {
		return
	}
	owner, sample := online, local
	var a *archive
	if owner != nil {
		a = owner.archive
	}
	req := &downloadFolderRequest{}
	if owner != nil {
		req.client = owner.c
	}
	s.folderRequest = req
	initial := downloadTarget(s.prefs.DownloadDir)
	pickDownloadFolder(initial.path, func(path string, err error) {
		if s.folderRequest != req {
			return
		}
		s.folderRequest = nil
		if !s.open || s.tab != settingsTabMessages || screenLock.open() || owner != online || sample != local ||
			owner != nil && (owner.closed.Load() || owner.c != req.client || owner.archive != a || owner.ctx != nil && owner.ctx.Err() != nil) {
			return
		}
		if err == nil && path == "" {
			return
		}
		target := downloadTarget(path)
		if err != nil || target.path == "" || !target.custom {
			s.statusErr, s.statusMsg = true, "Có lỗi xảy ra khi mở tập tin/thư mục"
			return
		}
		if target.path == initial.path {
			return
		}
		next := s.prefs
		next.DownloadDir = target.path
		if a != nil {
			if err := a.QueueSetting(uiSettingsPrefsKey, next); err != nil {
				s.statusErr, s.statusMsg = true, "Không lưu được cài đặt"
				return
			}
		}
		s.prefs = next
		if a == nil {
			saveSettingsModalPrefs()
		}
		if owner != nil {
			if photos := sessionPhotos(owner.ctx); photos != nil {
				photos.dialogDir = ""
			}
		}
		s.statusErr, s.statusMsg = false, ""
		wakeUI()
	})
}

func displayDownloadPath(path string, available int) string {
	if path == "" || available <= 0 {
		return ""
	}
	// The PC label abbreviates long paths in the middle. Keep the actual
	// directory name and the drive visible instead of displaying a fake path.
	r := []rune(path)
	if len(r) <= 25 && width(path, 14, 0) <= available {
		return path
	}
	for n := min(24, len(r)-1); n > 1; n-- {
		left := min(n/2, 8)
		show := string(r[:left]) + "…" + string(r[len(r)-(n-left):])
		if width(show, 14, 0) <= available {
			return show
		}
	}
	return trim(filepath.Base(path), available, 14, 0)
}

func (s *settingsModalState) drawDownloadFolder(x, y, w, top, bottom int) int {
	p := theme
	y = s.drawCardHeader(x, y, w, "File được lưu tại thư mục:", "")
	s.drawCardBox(x, y, w, 58)
	destination := downloadTarget(s.prefs.DownloadDir)
	change := rr(x+w-104, y+13, 88, 32)
	open := rr(x+14, y+9, max(1, w-126), 40)
	ink := p.tile
	if s.isHover("msg:changeDl", change) {
		ink = p.hover
	}
	box(int(change.X), int(change.Y), int(change.W), int(change.H), 5, ink)
	center(int(change.X+change.W/2), y+29, 14, "Thay đổi", p.fg, 1)
	text := displayDownloadPath(destination.path, int(open.W))
	str(int(open.X), y+29, 14, text, p.accent, 0)
	if int(open.Y+open.H) > top && int(open.Y) < bottom {
		s.addHit(open, "msg:openDl", func() {
			target := downloadTarget(s.prefs.DownloadDir)
			owner := online
			go func() {
				if err := target.open(); err != nil {
					runOnSDLThread(func() {
						if s.open && s.tab == settingsTabMessages && owner == online && target == downloadTarget(s.prefs.DownloadDir) {
							s.statusErr, s.statusMsg = true, "Có lỗi xảy ra khi mở tập tin/thư mục"
						}
					})
				}
			}()
		})
	}
	if int(change.Y+change.H) > top && int(change.Y) < bottom {
		s.addHit(change, "msg:changeDl", s.chooseDownloadFolder)
	}
	return y + 76
}
