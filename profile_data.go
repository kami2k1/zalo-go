package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// profileDataEntry is kept in the stable default app directory so a profile
// can move its archive without losing the map that tells the next process
// where to find it.
type profileDataEntry struct {
	DataDir     string `json:"data_dir"`
	MigrateFrom string `json:"migrate_from,omitempty"`
}

type profileDataRegistry struct {
	Profiles map[string]profileDataEntry `json:"profiles"`
}

var (
	launchProfile           string
	launchDataDir           string
	profileMigrationAllowed = true
	profileMigrationWarning error
	profileConfigMu         sync.Mutex
)

const profileDataRegistryName = "profiles.json"

var minimumDataFreeBytes uint64 = 1 << 30

func defaultAppDir() (string, error) {
	dir := os.Getenv("LOCALAPPDATA")
	if runtime.GOOS != "windows" || dir == "" {
		var err error
		dir, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(dir, "ZaloGo"), nil
}

func profileKey() string {
	p := strings.TrimSpace(launchProfile)
	if p == "" {
		return "default"
	}
	return p
}

func (r profileDataRegistry) currentKey() string {
	key := profileKey()
	// "default" was already the persisted key for launches without a name.
	// A colon cannot occur in a user-supplied profile name.
	if launchProfile != "" && profileNameEqual(key, "default") {
		key = "profile:" + key
	}
	if _, ok := r.Profiles[key]; !ok && runtime.GOOS == "windows" {
		for existing := range r.Profiles {
			if strings.EqualFold(existing, key) {
				return existing
			}
		}
	}
	return key
}

func profileNameEqual(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

func cleanProfileName(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	stem, _, _ := strings.Cut(p, ".")
	stem = strings.TrimRight(stem, " ")
	reserved := strings.ToUpper(stem)
	isReserved := reserved == "CON" || reserved == "PRN" || reserved == "AUX" || reserved == "NUL" ||
		(len(reserved) == 4 && (strings.HasPrefix(reserved, "COM") || strings.HasPrefix(reserved, "LPT")) &&
			reserved[3] >= '1' && reserved[3] <= '9')
	if p == "." || !filepath.IsLocal(p) || strings.ContainsAny(p, `/\\:*?"<>|`) || filepath.Base(p) != p ||
		runtime.GOOS == "windows" && (strings.HasSuffix(p, ".") || isReserved || stem != "" && !filepath.IsLocal(stem)) {
		return "", errors.New("profile không hợp lệ")
	}
	return p, nil
}

func profilePathInside(parent, child string) bool {
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(child))
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return err == nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// Resolve the existing prefix too. A junction pointing into the source
// would otherwise make the staging directory appear inside its own copy.
func validateProfileMoveTarget(src, dst string) error {
	a, err := canonicalProfileDir(src)
	if err != nil {
		return err
	}
	b, err := canonicalProfileDir(dst)
	if err != nil {
		return err
	}
	if profileNameEqual(a, b) {
		return errors.New("thư mục mới trùng thư mục hiện tại")
	}
	if profilePathInside(a, b) || profilePathInside(src, dst) {
		return errors.New("thư mục mới không được nằm bên trong thư mục hiện tại")
	}
	return nil
}

func profileRegistryPath() (string, error) {
	base, err := defaultAppDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, profileDataRegistryName), nil
}

func readProfileRegistry() (profileDataRegistry, error) {
	path, err := profileRegistryPath()
	if err != nil {
		return profileDataRegistry{}, err
	}
	r := profileDataRegistry{Profiles: make(map[string]profileDataEntry)}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return profileDataRegistry{}, fmt.Errorf("đọc profiles.json: %w", err)
	}
	if r.Profiles == nil {
		r.Profiles = make(map[string]profileDataEntry)
	}
	return r, nil
}

func writeProfileRegistry(r profileDataRegistry) error {
	path, err := profileRegistryPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	if err := os.WriteFile(tmp, append(raw, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Different profiles can run in different processes. Serialize the short
// read-modify-rename operation on a stable file, never the archive copy.
func updateProfileRegistry(change func(profileDataRegistry) error) error {
	path, err := profileRegistryPath()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockProfileRegistryFile(f); err != nil {
		return err
	}
	r, err := readProfileRegistry()
	if err != nil {
		return err
	}
	if err := change(r); err != nil {
		return err
	}
	return writeProfileRegistry(r)
}

func isSharedProfilePath(rel string) bool {
	if runtime.GOOS == "windows" {
		rel = strings.ToLower(rel)
	}
	return rel == "profiles" || rel == profileDataRegistryName ||
		rel == profileDataRegistryName+".lock" || strings.HasPrefix(rel, profileDataRegistryName+".tmp-")
}

func configuredProfileDir() (string, profileDataEntry, error) {
	if launchDataDir != "" {
		path, err := filepath.Abs(os.ExpandEnv(strings.TrimSpace(launchDataDir)))
		return filepath.Clean(path), profileDataEntry{DataDir: filepath.Clean(path)}, err
	}
	base, err := defaultAppDir()
	if err != nil {
		return "", profileDataEntry{}, err
	}
	r, err := readProfileRegistry()
	if err != nil {
		return "", profileDataEntry{}, err
	}
	if entry, ok := r.Profiles[r.currentKey()]; ok && strings.TrimSpace(entry.DataDir) != "" {
		path, e := filepath.Abs(os.ExpandEnv(entry.DataDir))
		return filepath.Clean(path), entry, e
	}
	if launchProfile != "" {
		return filepath.Join(base, "profiles", launchProfile), profileDataEntry{}, nil
	}
	return base, profileDataEntry{}, nil
}

func copyProfileTree(src, dst string) error {
	base, err := defaultAppDir()
	if err != nil {
		return err
	}
	sharedRoot := profileNameEqual(filepath.Clean(src), filepath.Clean(base))
	spacePath, spaceErr := existingProfileParent(dst)
	if spaceErr != nil {
		return spaceErr
	}
	total, free := archiveVolumeSpace(spacePath)
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if sharedRoot && isSharedProfilePath(rel) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if total != 0 {
			if !profileMoveFits(free, uint64(info.Size())) {
				return errors.New("ổ đĩa đích không đủ chỗ để sao chép và giữ trống 1 GiB")
			}
			free -= uint64(info.Size())
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			_ = in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeOutErr := out.Close()
		closeInErr := in.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		return closeInErr
	})
}

func migrateProfileData(src, dst string) error {
	src = filepath.Clean(src)
	dst = filepath.Clean(dst)
	if src == dst {
		return nil
	}
	if err := validateProfileMoveTarget(src, dst); err != nil {
		return err
	}
	if info, err := os.Stat(src); err != nil || !info.IsDir() {
		return fmt.Errorf("thư mục dữ liệu cũ không tồn tại")
	}
	destinationExists := false
	if info, err := os.Stat(dst); err == nil {
		destinationExists = true
		if !info.IsDir() {
			return fmt.Errorf("đích dữ liệu không phải thư mục")
		}
		entries, readErr := os.ReadDir(dst)
		if readErr != nil {
			return readErr
		}
		if len(entries) != 0 {
			return fmt.Errorf("thư mục đích phải trống")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := checkProfileMoveSpace(dst); err != nil {
		return err
	}
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(dst)+".moving-")
	if err != nil {
		return err
	}
	if err := copyProfileTree(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("sao chép dữ liệu: %w", err)
	}
	if destinationExists {
		if err := os.Remove(dst); err != nil {
			_ = os.RemoveAll(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

func resolveProfileDir() (string, error) {
	profileConfigMu.Lock()
	defer profileConfigMu.Unlock()
	path, entry, err := configuredProfileDir()
	if err != nil {
		return "", err
	}
	if entry.MigrateFrom != "" && !profileMigrationAllowed {
		// The current process may still have SQLite open. Keep using the old
		// archive until the next process starts and performs the copy.
		return filepath.Clean(entry.MigrateFrom), nil
	}
	if entry.MigrateFrom != "" && filepath.Clean(entry.MigrateFrom) != filepath.Clean(path) {
		if err := migrateProfileData(entry.MigrateFrom, path); err != nil {
			// A full destination must not lock the user out of the old archive.
			// Leave the move pending so Settings can redirect it or a restart can retry.
			if info, statErr := os.Stat(entry.MigrateFrom); statErr == nil && info.IsDir() {
				profileMigrationWarning = err
				return filepath.Clean(entry.MigrateFrom), nil
			}
			return "", err
		}
		if err := updateProfileRegistry(func(r profileDataRegistry) error {
			key := r.currentKey()
			if r.Profiles[key] != entry {
				return errors.New("thư mục đã được thay đổi ở phiên khác")
			}
			r.Profiles[key] = profileDataEntry{DataDir: entry.DataDir}
			return nil
		}); err != nil {
			profileMigrationWarning = err
			return filepath.Clean(entry.MigrateFrom), nil
		}
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return "", err
	}
	return path, nil
}

// appDir is the single source of truth for cookies, encrypted history and
// profile settings. Existing installs keep the original default unchanged.
func appDir() (string, error) { return resolveProfileDir() }

func profileDataDirLabel() string {
	path, err := appDir()
	if err != nil {
		return "(Không xác định)"
	}
	return path
}

// The selected directory and any number of its parents may not exist yet.
// Use the nearest existing directory on the target volume without creating it.
func existingProfileParent(path string) (string, error) {
	for {
		info, err := os.Stat(path)
		if err == nil {
			if !info.IsDir() {
				return "", errors.New("đích dữ liệu không phải thư mục")
			}
			return path, nil
		}
		parent := filepath.Dir(path)
		if !errors.Is(err, os.ErrNotExist) || parent == path {
			return "", err
		}
		path = parent
	}
}

func profileMoveFits(free, size uint64) bool {
	return free >= minimumDataFreeBytes && size <= free-minimumDataFreeBytes
}

func checkProfileMoveSpace(path string) error {
	parent, err := existingProfileParent(path)
	if err != nil {
		return err
	}
	total, free := archiveVolumeSpace(parent)
	if total != 0 && !profileMoveFits(free, 0) {
		return errors.New("ổ đĩa đích còn dưới 1 GiB")
	}
	return nil
}

func saveProfileDataDir(raw string) error {
	if launchDataDir != "" {
		return errors.New("thư mục do --data-dir chỉ định. Hãy bỏ tham số này trước khi đổi trong Cài đặt")
	}
	path, err := filepath.Abs(os.ExpandEnv(strings.TrimSpace(raw)))
	if err != nil || strings.TrimSpace(raw) == "" {
		return errors.New("hãy nhập thư mục dữ liệu hợp lệ")
	}
	path = filepath.Clean(path)
	current, err := appDir()
	if err != nil {
		return err
	}
	if err := validateProfileMoveTarget(current, path); err != nil {
		return err
	}
	if info, statErr := os.Stat(path); statErr == nil {
		if !info.IsDir() {
			return errors.New("đích dữ liệu không phải thư mục")
		}
		entries, readErr := os.ReadDir(path)
		if readErr != nil {
			return readErr
		}
		if len(entries) != 0 {
			return errors.New("thư mục đích phải trống")
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if err := checkProfileMoveSpace(path); err != nil {
		return err
	}
	return updateProfileRegistry(func(r profileDataRegistry) error {
		key := r.currentKey()
		target, err := canonicalProfileDir(path)
		if err != nil {
			return err
		}
		for other, entry := range r.Profiles {
			if profileNameEqual(key, other) {
				continue
			}
			for _, dir := range []string{entry.DataDir, entry.MigrateFrom} {
				if dir == "" {
					continue
				}
				existing, err := canonicalProfileDir(dir)
				if err != nil {
					existing = filepath.Clean(dir)
				}
				if profilePathInside(existing, target) || profilePathInside(target, existing) {
					return errors.New("thư mục trùng hoặc lồng với dữ liệu của hồ sơ khác")
				}
			}
		}
		r.Profiles[key] = profileDataEntry{DataDir: path, MigrateFrom: current}
		return nil
	})
}

func openProfileDataLocationForm() {
	openProfileDataLocationPicker(chooseFolder)
}

func openProfileDataLocationPicker(pick func() (string, error)) {
	current := profileDataDirLabel()
	var d *deskSheet
	d = form("Thư mục dữ liệu", "D:\\ZaloGo", current, "Lưu", func() {}, func(raw string) {
		if err := saveProfileDataDir(raw); err != nil {
			d.status = err.Error()
			return
		}
		d.status = ""
		d.rows = nil
		d.add("Info_24_Line", "Đã lưu thư mục mới", "Khởi động lại Zalo Go để chuyển dữ liệu.", nil)
		d.hint, d.input = "", ""
		d.ok = "Đóng"
		d.accept = nil
	})
	if launchDataDir != "" {
		d.hint, d.input, d.ok, d.accept = "", "", "Đóng", nil
		d.add("Info_24_Line", "Đang dùng thư mục do --data-dir chỉ định", "Bỏ tham số này khi mở lại để đổi thư mục tại đây", nil)
	} else {
		d.add("Folder_24_Line", "Chọn thư mục", "Chọn thư mục trống và giữ dư ít nhất 1 GiB sau khi chép", func() {
			path, err := pick()
			if sheet != d {
				return
			}
			if err != nil {
				d.status = "Không mở được hộp chọn. Bạn có thể nhập đường dẫn."
			} else if path != "" {
				d.input, d.status, d.inputBlur = path, "", false
				d.entryEditor()
			}
		})
	}
	d.add("Info_24_Line", "Hồ sơ "+profileKey(), current, nil)
}
