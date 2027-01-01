package desktop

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
	"zalo-go/internal/filedialog"

	"zalo-go/internal/storage"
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

var (
	errProfileDirConflict = errors.New("thư mục thuộc hồ sơ khác. Hãy chọn thư mục riêng trong Cài đặt")
	errProfileDirLink     = errors.New("không thể chuyển dữ liệu qua thư mục gốc là liên kết. Hãy chọn thư mục thật")
	errProfileDirNotEmpty = errors.New("thư mục đích phải trống")
	errProfileDirSpace    = errors.New("ổ đĩa đích không đủ chỗ để sao chép và giữ trống 1 GiB")
)

// Errors from the filesystem can expose a private path or filename. Only
// present known reasons, including before the SDL window exists.
func profileStartupMessage(err error, usingSource bool) string {
	if !usingSource {
		if errors.Is(err, errProfileDirConflict) {
			return "Không thể mở hồ sơ này vì một hồ sơ khác đang dùng thư mục dữ liệu đó. Hãy chọn thư mục riêng bằng tham số --data-dir trong lối tắt. Dữ liệu cũ vẫn được giữ nguyên."
		}
		return "Không mở được thư mục dữ liệu. Hãy kiểm tra ổ đĩa và quyền truy cập rồi mở lại Zalo Go."
	}
	const retained = "Chưa chuyển được dữ liệu. Ứng dụng vẫn dùng thư mục cũ.\n"
	switch {
	case errors.Is(err, errProfileDirConflict):
		return retained + "Thư mục đích thuộc hồ sơ khác. Hãy chọn thư mục riêng trong Cài đặt."
	case errors.Is(err, errProfileDirLink):
		return retained + "Thư mục nguồn hoặc đích là liên kết. Hãy dùng thư mục thật để chuyển dữ liệu."
	case errors.Is(err, errProfileDirNotEmpty):
		return retained + "Thư mục đích đã có dữ liệu. Hãy chọn thư mục trống trong Cài đặt."
	case errors.Is(err, errProfileDirSpace):
		return retained + "Ổ đĩa đích cần còn trống ít nhất 1 GiB sau khi sao chép."
	default:
		return retained + "Hãy kiểm tra dung lượng, quyền truy cập hoặc chọn thư mục khác trong Cài đặt."
	}
}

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
	for _, path := range []string{src, dst} {
		info, err := os.Lstat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return errProfileDirLink
		}
	}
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

func implicitProfileDir(base string) string {
	if launchProfile == "" {
		return base
	}
	return filepath.Join(base, "profiles", launchProfile)
}

// Profiles which have never moved have no registry entry. Their current
// and future homes must still be reserved, including through a directory
// alias. A named profile can move back to its own empty standard location.
func validateProfileDestination(r profileDataRegistry, dst string) error {
	base, err := defaultAppDir()
	if err != nil {
		return err
	}
	target, err := canonicalProfileDir(dst)
	if err != nil {
		return err
	}
	if !profileNameEqual(filepath.Clean(dst), implicitProfileDir(base)) {
		for _, reserved := range []string{base, filepath.Join(base, "profiles")} {
			root, err := canonicalProfileDir(reserved)
			if err != nil {
				return err
			}
			if profilePathInside(reserved, dst) || profilePathInside(root, target) {
				return errProfileDirConflict
			}
		}
	}
	// A named profile's standard directory may itself be a junction
	// pointing out of the default data volume. Only examine the links in
	// this one directory, never walk an archive or scan other drives.
	profiles := filepath.Join(base, "profiles")
	homes, err := os.ReadDir(profiles)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, home := range homes {
		if home.Type()&(os.ModeSymlink|os.ModeIrregular) == 0 || profileNameEqual(home.Name(), launchProfile) {
			continue
		}
		dir, err := canonicalProfileDir(filepath.Join(profiles, home.Name()))
		if err == nil && (profilePathInside(dir, target) || profilePathInside(target, dir)) {
			return errProfileDirConflict
		}
	}
	return checkRegisteredProfileDirs(r, base, target, true)
}

// Before opening an implicit home, honor a completed move made by an older
// build. Never redirect the second profile to another user's existing data.
// Pending moves still belong to the source until they are committed.
func checkRegisteredProfileDirs(r profileDataRegistry, base, target string, moving bool) error {
	if len(r.Profiles) == 0 {
		return nil
	}
	root, err := canonicalProfileDir(base)
	if err != nil {
		return err
	}
	profiles := filepath.Join(root, "profiles")
	key := r.currentKey()
	for other, entry := range r.Profiles {
		if profileNameEqual(key, other) {
			continue
		}
		for i, dir := range []string{entry.DataDir, entry.MigrateFrom} {
			if dir == "" || !moving && i == 0 && entry.MigrateFrom != "" {
				continue
			}
			dir = os.ExpandEnv(dir)
			existing, err := canonicalProfileDir(dir)
			if err != nil {
				existing = filepath.Clean(dir)
			}
			// The default profile deliberately excludes the named profiles
			// subtree when copying its own data.
			if profileNameEqual(other, "default") && profileNameEqual(existing, root) && profilePathInside(profiles, target) ||
				profileNameEqual(key, "default") && profileNameEqual(target, root) && profilePathInside(profiles, existing) {
				continue
			}
			if profilePathInside(existing, target) || profilePathInside(target, existing) {
				return errProfileDirConflict
			}
		}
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
	return publishProfileRegistry(r, nil)
}

// Prepare and flush the small registry file before publishing a copied
// profile. If the system volume is full the user can retry the same empty
// destination, even when the archive was staged on a different volume.
func publishProfileRegistry(r profileDataRegistry, install func() error) error {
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
	f, err := os.CreateTemp(filepath.Dir(path), profileDataRegistryName+".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(append(raw, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if install != nil {
		if err := install(); err != nil {
			return err
		}
	}
	return os.Rename(tmp, path)
}

// Different profiles can run in different processes. Serialize the short
// read-modify-rename operation on a stable file, never the archive copy.
func updateProfileRegistry(change func(profileDataRegistry) error) error {
	return updateProfileRegistryAndInstall(change, nil)
}

func updateProfileRegistryAndInstall(change func(profileDataRegistry) error, install func() error) error {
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
	return publishProfileRegistry(r, install)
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
	path := implicitProfileDir(base)
	if len(r.Profiles) > 0 {
		target, err := canonicalProfileDir(path)
		if err != nil {
			return "", profileDataEntry{}, err
		}
		if err := checkRegisteredProfileDirs(r, base, target, false); err != nil {
			return "", profileDataEntry{}, err
		}
	}
	return path, profileDataEntry{}, nil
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
	total, free := storage.VolumeSpace(spacePath)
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
				return errProfileDirSpace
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

func validatePendingProfileMove(entry profileDataEntry, dst string) error {
	if err := validateProfileMoveTarget(filepath.Clean(entry.MigrateFrom), dst); err != nil {
		return err
	}
	r, err := readProfileRegistry()
	if err != nil {
		return err
	}
	if r.Profiles[r.currentKey()] != entry {
		return errors.New("thư mục đã được thay đổi ở phiên khác")
	}
	return validateProfileDestination(r, dst)
}

func migrateProfileData(entry profileDataEntry, dst string) error {
	src := filepath.Clean(entry.MigrateFrom)
	dst = filepath.Clean(dst)
	if err := validatePendingProfileMove(entry, dst); err != nil {
		return err
	}
	if info, err := os.Stat(src); err != nil || !info.IsDir() {
		return fmt.Errorf("thư mục dữ liệu cũ không tồn tại")
	}
	var destination os.FileInfo
	if info, err := os.Lstat(dst); err == nil {
		destination = info
		if !info.IsDir() {
			return fmt.Errorf("đích dữ liệu không phải thư mục")
		}
		entries, readErr := os.ReadDir(dst)
		if readErr != nil {
			return readErr
		}
		if len(entries) != 0 {
			return errProfileDirNotEmpty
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
	defer func() {
		if tmp != "" {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := copyProfileTree(src, tmp); err != nil {
		return fmt.Errorf("sao chép dữ liệu: %w", err)
	}
	return updateProfileRegistryAndInstall(func(r profileDataRegistry) error {
		key := r.currentKey()
		if r.Profiles[key] != entry {
			return errors.New("thư mục đã được thay đổi ở phiên khác")
		}
		if err := validateProfileDestination(r, dst); err != nil {
			return err
		}
		r.Profiles[key] = profileDataEntry{DataDir: entry.DataDir}
		return nil
	}, func() error {
		if err := validateProfileMoveTarget(src, dst); err != nil {
			return err
		}
		current, err := os.Lstat(dst)
		if destination != nil {
			if err != nil || !current.IsDir() || !os.SameFile(destination, current) {
				return errors.New("thư mục đích đã thay đổi trong lúc sao chép")
			}
			// Remove only the original empty directory. If another process
			// added files this fails, preserving all of the user's data.
			if err := os.Remove(dst); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.New("thư mục đích đã xuất hiện trong lúc sao chép")
		}
		if err := os.Rename(tmp, dst); err != nil {
			return err
		}
		tmp = ""
		return nil
	})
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
		if err := migrateProfileData(entry, path); err != nil {
			// A full destination must not lock the user out of the old archive.
			// Leave the move pending so Settings can redirect it or a restart can retry.
			if info, statErr := os.Stat(entry.MigrateFrom); statErr == nil && info.IsDir() {
				profileMigrationWarning = err
				return filepath.Clean(entry.MigrateFrom), nil
			}
			return "", err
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
	total, free := storage.VolumeSpace(parent)
	if total != 0 && !profileMoveFits(free, 0) {
		return errProfileDirSpace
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
			return errProfileDirNotEmpty
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	if err := checkProfileMoveSpace(path); err != nil {
		return err
	}
	return updateProfileRegistry(func(r profileDataRegistry) error {
		key := r.currentKey()
		if err := validateProfileDestination(r, path); err != nil {
			return err
		}
		r.Profiles[key] = profileDataEntry{DataDir: path, MigrateFrom: current}
		return nil
	})
}

func openProfileDataLocationForm() {
	openProfileDataLocationPicker(filedialog.ChooseFolder)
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
