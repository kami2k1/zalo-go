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

func cleanProfileName(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if p == "." || p == ".." || strings.ContainsAny(p, `/\\:*?"<>|`) || filepath.Base(p) != p {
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
	if entry, ok := r.Profiles[profileKey()]; ok && strings.TrimSpace(entry.DataDir) != "" {
		path, e := filepath.Abs(os.ExpandEnv(entry.DataDir))
		return filepath.Clean(path), entry, e
	}
	if launchProfile != "" {
		return filepath.Join(base, "profiles", launchProfile), profileDataEntry{}, nil
	}
	return base, profileDataEntry{}, nil
}

func copyProfileTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == profileDataRegistryName {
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
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	tmp := dst + fmt.Sprintf(".moving-%d", time.Now().UnixNano())
	if err := os.MkdirAll(tmp, 0700); err != nil {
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
			return "", err
		}
		r, err := readProfileRegistry()
		if err != nil {
			return "", err
		}
		entry.MigrateFrom = ""
		r.Profiles[profileKey()] = entry
		if err := writeProfileRegistry(r); err != nil {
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

func saveProfileDataDir(raw string) error {
	path, err := filepath.Abs(os.ExpandEnv(strings.TrimSpace(raw)))
	if err != nil || strings.TrimSpace(raw) == "" {
		return errors.New("hãy nhập thư mục dữ liệu hợp lệ")
	}
	path = filepath.Clean(path)
	current, err := appDir()
	if err != nil {
		return err
	}
	if path == filepath.Clean(current) {
		return errors.New("thư mục mới trùng thư mục hiện tại")
	}
	if profilePathInside(current, path) {
		return errors.New("thư mục mới không được nằm bên trong thư mục hiện tại")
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
	check := path
	if _, statErr := os.Stat(check); errors.Is(statErr, os.ErrNotExist) {
		check = filepath.Dir(check)
	}
	_, free := archiveVolumeSpace(check)
	if free > 0 && free < minimumDataFreeBytes {
		return errors.New("ổ đĩa đích còn dưới 1 GiB")
	}
	r, err := readProfileRegistry()
	if err != nil {
		return err
	}
	if r.Profiles == nil {
		r.Profiles = make(map[string]profileDataEntry)
	}
	r.Profiles[profileKey()] = profileDataEntry{DataDir: path, MigrateFrom: current}
	return writeProfileRegistry(r)
}

func openProfileDataLocationForm() {
	current := profileDataDirLabel()
	var d *deskSheet
	d = form("Thư mục dữ liệu", "D:\\ZaloGo", current, "Lưu", func() {}, func(raw string) {
		if err := saveProfileDataDir(raw); err != nil {
			d.status = err.Error()
			return
		}
		d.status = "Đã lưu. Khởi động lại Zalo Go để di chuyển dữ liệu an toàn."
		d.ok = "Đóng"
		d.accept = nil
	})
	d.add("Info_24_Line", "Profile hiện tại: "+profileKey(), "Mỗi profile có cookies và lịch sử riêng", nil)
}
