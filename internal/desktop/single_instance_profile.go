package desktop

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// Start with the data directory, not the profile label. Two shortcuts may
// select the same directory with different names or through a junction.
func canonicalProfileDir(dir string) (string, error) {
	path, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	parent, err := existingProfileParent(path)
	if err != nil {
		return "", err
	}
	tail, err := filepath.Rel(parent, path)
	if err != nil {
		return "", err
	}
	resolved, err := resolveExistingProfileDir(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, tail), nil
}

func profileInstanceSuffixes() ([]string, error) {
	dir, entry, err := configuredProfileDir()
	if err != nil {
		return nil, err
	}
	base, err := defaultAppDir()
	if err != nil {
		return nil, err
	}
	base, err = canonicalProfileDir(base)
	if err != nil {
		return nil, err
	}
	var suffixes []string
	// An instance that scheduled a move may still own the source. Keep
	// both paths locked through startup and the subsequent registry switch.
	for i, path := range []string{entry.MigrateFrom, dir} {
		if path == "" {
			continue
		}
		if i == 1 && entry.MigrateFrom != "" {
			// A stale target may belong to another running profile. Never
			// forward this launch to it. Keep just the source lock instead.
			if err := validatePendingProfileMove(entry, dir); err != nil {
				return suffixes, err
			}
		}
		key, err := canonicalProfileDir(path)
		if err != nil {
			// If only the pending destination is offline, we can still
			// protect and use the source. Never migrate without both locks.
			return suffixes, err
		}
		suffix := "" // Keep the legacy IPC endpoint for the original installation.
		if !profileNameEqual(base, key) {
			if runtime.GOOS == "windows" {
				key = strings.ToLower(key)
			}
			sum := sha256.Sum256([]byte(key))
			suffix = fmt.Sprintf("-%x", sum[:12])
		}
		if len(suffixes) == 0 || suffixes[0] != suffix {
			suffixes = append(suffixes, suffix)
		}
	}
	return suffixes, nil
}

type profileInstanceLocks []*singleInstanceLock

func (locks profileInstanceLocks) Close() {
	for _, lock := range locks {
		_ = lock.Close()
	}
}

func acquireSingleInstance(forwardMsg string, onMessage func(string)) (profileInstanceLocks, bool, error) {
	suffixes, err := profileInstanceSuffixes()
	if err != nil && len(suffixes) == 0 {
		return nil, false, err
	}
	if err != nil {
		profileMigrationAllowed = false
		profileMigrationWarning = err
	}
	var locks profileInstanceLocks
	for _, suffix := range suffixes {
		lock, primary, err := acquireProfileInstance(suffix, forwardMsg, onMessage)
		if err != nil || !primary {
			locks.Close()
			return nil, false, err
		}
		locks = append(locks, lock)
	}
	return locks, true, nil
}
