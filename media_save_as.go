package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func mediaSaveFilters(ext string) []string {
	ext = strings.ToLower(ext)
	if ext == "mp4" || ext == "mov" || ext == "webm" {
		return []string{"MP4 Files", "*.mp4", "All Files", "*.*"}
	}
	if ext == "png" || ext == "jpeg" || ext == "gif" || ext == "webp" {
		return []string{strings.ToUpper(ext) + " Files", "*." + ext, "JPG Files", "*.jpg"}
	}
	return []string{"JPG Files", "*.jpg"}
}

func mediaSaveExtAllowed(ext string, kind model.MsgType) bool {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return kind != model.MsgTypeVideo
	case ".mp4", ".webm", ".mov":
		return kind == model.MsgTypeVideo
	}
	return false
}

func mediaSuggestedName(f selectedMediaFile) string {
	name := f.name
	if name == "" || name == "image.jpg" || name == "video.mp4" || name == "animation.gif" {
		if len(f.links) > 0 {
			if u, err := url.Parse(f.links[0]); err == nil {
				base := filepath.Base(u.Path)
				if strings.EqualFold(filepath.Ext(base), ".jxl") {
					base = strings.TrimSuffix(base, filepath.Ext(base))
				}
				if mediaSaveExtAllowed(filepath.Ext(base), f.kind) {
					name = base
				}
			}
		}
	}
	if strings.EqualFold(filepath.Ext(name), ".jxl") {
		name = strings.TrimSuffix(name, filepath.Ext(name))
	}
	if !mediaSaveExtAllowed(filepath.Ext(name), f.kind) {
		switch f.kind {
		case model.MsgTypeGIF:
			name = "animation.gif"
		case model.MsgTypeVideo:
			name = "video.mp4"
		default:
			name = "image.jpg"
		}
	}
	name = downloadName(name)
	if !mediaSaveExtAllowed(filepath.Ext(name), f.kind) {
		if f.kind == model.MsgTypeVideo {
			return "video.mp4"
		}
		if f.kind == model.MsgTypeGIF {
			return "animation.gif"
		}
		return "image.jpg"
	}
	if !filepath.IsLocal(name) {
		name = "Zalo-" + name
	}
	return name
}

// Resolve a suggestion in the picker worker. An unavailable previous
// directory must not block the UI or silently redirect the actual save.
func initialMediaSavePath(name, recent string) string {
	def, _ := safeDownloadDir()
	for _, dir := range []string{recent, def, filepath.Dir(def)} {
		if !filepath.IsAbs(dir) {
			continue
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		ext := filepath.Ext(name)
		for i := 0; i < 10000; i++ {
			next := name
			if i > 0 {
				next = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
			}
			path := filepath.Join(dir, next)
			if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				return path
			} else if err != nil {
				break
			}
		}
	}
	return name
}

var pickMediaSaveFile = func(name, recent string, done func(string, error)) {
	owner := mediaSaveDialogOwner()
	go func() {
		dst, err := chooseMediaSavePath(initialMediaSavePath(name, recent), owner)
		runOnSDLThread(func() { done(dst, err) })
	}()
}

func validatedMediaSavePath(path, suggestion string, kind model.MsgType) (string, string, bool) {
	if path == "" || !filepath.IsAbs(path) || filepath.Base(path) == "." || filepath.Base(path) == ".." ||
		strings.HasSuffix(path, "/") || strings.HasSuffix(path, "\\") {
		return "", "", false
	}
	dir, base := filepath.Split(path)
	if filepath.Ext(base) == "" {
		base += filepath.Ext(suggestion)
	}
	if !filepath.IsLocal(base) || base != downloadName(base) || !mediaSaveExtAllowed(filepath.Ext(base), kind) {
		return "", "", false
	}
	return filepath.Clean(dir), base, true
}

// A single manual photo or video action uses Save As. A one-item selection
// remains a batch, so it deliberately goes through the directory chooser.
func saveMessageMediaAs(m inbox.Message, thread model.ID) {
	files := selectedDownloadFiles([]inbox.Message{m}, thread, blockSharingActive(thread))
	if len(files) != 1 || files[0].itemIndex >= 0 || files[0].kind == model.MsgTypeFile {
		return
	}
	saveMediaAs(files[0], thread, nil, "")
}

func saveMediaAs(f selectedMediaFile, thread model.ID, v *photoViewer, key string) {
	b := &mediaBatchSave{owner: online, thread: thread, client: http.DefaultClient, exactName: true}
	if !b.allowed(f) {
		return
	}
	if v != nil {
		if v.dlPending != nil || v.dlChoosing || viewer != v {
			return
		}
		v.dlChoosing = true
	}
	// Leave the first suggestion empty unless the account chose a folder.
	// The native picker resolves its default on the worker.
	recent := ""
	if target := activeDownloadTarget(); target.custom {
		recent = target.path
	}
	if cache := sessionPhotos(b.owner.ctx); cache != nil && cache.dialogDir != "" {
		recent = cache.dialogDir
	}
	suggest := mediaSuggestedName(f)
	pickMediaSaveFile(suggest, recent, func(path string, err error) {
		if v != nil {
			if viewer != v || !v.dlChoosing {
				return
			}
			v.dlChoosing = false
		}
		if !b.allowed(f) || path == "" && err == nil {
			return
		}
		dir, name, ok := validatedMediaSavePath(path, suggest, f.kind)
		if err != nil || !ok {
			notice("Không thể lưu tệp ở vị trí đã chọn")
			return
		}
		if cache := sessionPhotos(b.owner.ctx); cache != nil {
			cache.dialogDir = dir
		}
		f.name = name
		source := f.source
		source.Expires = f.expires
		ctx, cancel := context.WithTimeout(withSavedPhotoMessage(b.owner.ctx, thread, source), 3*time.Minute)
		var ch chan viewerDownloadResult
		if v != nil {
			ch = make(chan viewerDownloadResult, 1)
			v.dlPending, v.dlCancel = ch, cancel
			v.dlStatus = "Đang tải ảnh…"
			if f.kind == model.MsgTypeVideo {
				v.dlStatus = "Đang tải video…"
			}
		}
		b.owner.wg.Go(func() {
			defer cancel()
			path, err := b.saveOne(ctx, dir, f)
			if ch != nil {
				ch <- viewerDownloadResult{key: key, path: path, err: err}
				close(ch)
				wakeUI()
				return
			}
			runOnSDLThread(func() {
				if !b.allowed(f) {
					return
				}
				if err != nil {
					notice(mediaSaveError(err))
					return
				}
				if e, ok := buildPhotoEntry(f.source, f.itemIndex); ok && e.message.GlobalMsgID() != "" {
					viewerSavedPaths[e.savedKey()] = path
				}
				notice("Đã lưu về máy")
			})
		})
	})
}

func (b *mediaBatchSave) saveOne(ctx context.Context, dir string, f selectedMediaFile) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if _, err = root.Lstat(f.name); err == nil {
		return "", os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return b.save(ctx, root, f)
}

func mediaSaveError(err error) string {
	if errors.Is(err, os.ErrExist) {
		return "Tệp đã tồn tại. Vui lòng chọn tên khác."
	}
	return "Tải xuống thất bại"
}
