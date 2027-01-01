package desktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"zalo-go/internal/filedialog"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// runByMultiMsg opens the native directory chooser once for the batch.
// No transfer should hold up logout while a user is still deciding.
var pickMediaSaveDirectory = func(done func(string, error)) {
	initial, owner := activeDownloadTarget().path, filedialog.Owner()
	go func() {
		dir, err := filedialog.ChooseFolderAt(initial, owner)
		runOnSDLThread(func() { done(dir, err) })
	}()
}

type mediaBatchSave struct {
	owner     *network
	thread    model.ID
	files     []selectedMediaFile
	client    *http.Client
	tail      *albumHistoryTail
	exactName bool
}

func downloadSelectedMedia(items []inbox.Message, thread model.ID, started func()) {
	if len(items) == 0 {
		return
	}
	downloadMediaFiles(selectedDownloadFiles(items, thread, blockSharingActive(thread)), thread, started, nil)
}

func downloadMessageAlbum(items []inbox.Message, thread model.ID) {
	downloadMediaFiles(selectedDownloadFiles(items, thread, blockSharingActive(thread)), thread, nil, albumTail(items))
}

func downloadMediaFiles(files []selectedMediaFile, thread model.ID, started func(), tail *albumHistoryTail) {
	if len(files) == 0 {
		notice("Không có ảnh, video hoặc tệp để tải về")
		return
	}
	b := &mediaBatchSave{owner: online, thread: thread, files: files, client: http.DefaultClient, tail: tail}
	if !b.active() || len(files) == 1 && !b.allowed(files[0]) {
		notice("Không thể tải về tệp đã chọn")
		return
	}
	if started != nil {
		started()
	}
	pickMediaSaveDirectory(func(dir string, err error) {
		if !b.active() {
			return
		}
		if err != nil || dir != "" && !filepath.IsAbs(dir) {
			notice("Không thể mở thư mục đã chọn")
			return
		}
		if dir == "" {
			return
		}
		notice(fmt.Sprintf("Đang tải về %d tệp…", len(files)))
		b.owner.wg.Go(func() { b.run(filepath.Clean(dir)) })
	})
}

func (b *mediaBatchSave) active() bool {
	if b.owner == nil || online != b.owner || online.ctx == nil || online.ctx.Err() != nil || online.wg == nil || online.closed.Load() || screenLock.open() || b.thread == "" || !chatAccess(b.thread) {
		return false
	}
	slot := conversationSlotForMessage(inbox.Message{ThreadID: b.thread.String()})
	return slot >= 0 && !groups.rows[slot].Left && !groups.rows[slot].Removed && chatAccess(groups.rows[slot].ID)
}

// Check the original conversation and both message IDs even when the user
// has moved to a different chat since choosing the destination.
func (b *mediaBatchSave) allowed(f selectedMediaFile) bool {
	if !b.active() || unavailableDownload(f.source) || f.expires > 0 && f.expires <= time.Now().UnixMilli() {
		return false
	}
	m := f.source
	slot := conversationSlotForMessage(inbox.Message{ThreadID: b.thread.String()})
	if slot < 0 || m.ThreadID != "" && (!sameViewerThread(b.thread.String(), m.ThreadID) || !chatAccess(model.ID(m.ThreadID))) {
		return false
	}
	rowID := groups.rows[slot].ID
	if f.kind != model.MsgTypeFile && (blockSharingActive(b.thread) || rowID != b.thread && blockSharingActive(rowID) || m.ThreadID != "" && model.ID(m.ThreadID) != b.thread && blockSharingActive(model.ID(m.ThreadID))) {
		return false
	}
	if groups.store != nil {
		if groups.store.Left(rowID) {
			return false
		}
		page := f.changeTargets()
		groups.store.ApplyChanges(slot, page)
		return !slices.ContainsFunc(page, unavailableDownload)
	}
	return true
}

func (f selectedMediaFile) changeTargets() []inbox.Message {
	page := []inbox.Message{f.source}
	if f.itemID != "" && f.itemID != "0" && f.itemID.String() != f.source.ID {
		page = append(page, inbox.Message{ID: f.itemID.String(), ThreadID: f.source.ThreadID, At: f.source.At})
	}
	return page
}

func unavailableDownload(m inbox.Message) bool {
	return m.DeletedForMe || m.Recalled || m.Expired || m.Transient
}

func (b *mediaBatchSave) check(ctx context.Context, f selectedMediaFile) bool {
	if ctx.Err() != nil {
		return false
	}
	allowed := make(chan bool, 1)
	runOnSDLThread(func() { allowed <- b.allowed(f) })
	select {
	case <-ctx.Done():
		return false
	case ok := <-allowed:
		if ok && b.owner.archive != nil {
			// A saved tombstone can predate this login's in-memory window.
			// Archive I/O belongs to the download worker, never the SDL loop.
			page := f.changeTargets()
			return b.owner.archive.redact(ctx, b.thread, page) == nil && !slices.ContainsFunc(page, unavailableDownload)
		}
		return ok
	}
}

func (b *mediaBatchSave) run(dir string) {
	ctx := b.owner.ctx
	root, err := os.OpenRoot(dir)
	if err != nil {
		runOnSDLThread(func() {
			if b.active() {
				notice("Không thể mở thư mục đã chọn")
			}
		})
		return
	}
	defer root.Close()
	missing := 0
	if b.tail != nil {
		var more []selectedMediaFile
		more, missing = b.tail.read(ctx, b.owner.archive, b.thread)
		b.files = append(b.files, more...)
	}
	total := len(b.files) + missing
	done, failed, cancelled := 0, missing, 0
	last := ""
	for i, f := range b.files {
		if ctx.Err() != nil {
			return
		}
		source := f.source
		source.Expires = f.expires
		req, cancel := context.WithTimeout(withSavedPhotoMessage(ctx, b.thread, source), 3*time.Minute)
		path, err := b.save(req, root, f)
		cancel()
		if ctx.Err() != nil {
			return
		}
		switch {
		case errors.Is(err, context.Canceled):
			cancelled++
		case err != nil:
			failed++
		default:
			done++
			last = filepath.Base(path)
			n := done
			runOnSDLThread(func() {
				if !b.allowed(f) {
					return
				}
				if f.kind == model.MsgTypePhoto || f.kind == inbox.MsgTypeDoodle || f.kind == model.MsgTypeVideo {
					if entry, ok := buildPhotoEntry(f.source, f.itemIndex); ok && entry.message.GlobalMsgID() != "" {
						viewerSavedPaths[entry.savedKey()] = path
					}
				}
				if i+1 < len(b.files) {
					notice(fmt.Sprintf("Đã tải về %d/%d tệp", n, total))
				}
			})
		}
	}
	runOnSDLThread(func() {
		if !b.active() {
			return
		}
		switch {
		case failed+cancelled > 0:
			s := fmt.Sprintf("Đã tải về %d/%d tệp", done, total)
			if failed > 0 {
				s += fmt.Sprintf(" · %d lỗi", failed)
			}
			if cancelled > 0 {
				s += fmt.Sprintf(" · %d đã hủy", cancelled)
			}
			notice(s)
		case done == 1:
			notice("Đã tải về: " + last)
		default:
			notice(fmt.Sprintf("Đã tải về %d/%d tệp", done, total))
		}
	})
}

// Keep an open handle to the selected folder. Never resolve a remote name
// outside that handle or replace a pre-existing file, even on a retry.
func createAlbumFile(root *os.Root, name string) (*os.File, string, error) {
	name = downloadName(name)
	if !filepath.IsLocal(name) {
		name = "Zalo-" + name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 10000; i++ {
		base := name
		if i > 0 {
			base = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		file, err := root.OpenFile(base, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return file, base, err
	}
	return nil, "", os.ErrExist
}

func (b *mediaBatchSave) save(ctx context.Context, root *os.Root, f selectedMediaFile) (string, error) {
	var last error
	for _, link := range f.links {
		if !b.check(ctx, f) {
			return "", context.Canceled
		}
		body, _, size, err := openSafeMediaStreamInfo(ctx, b.client, link, maxDownloadBytes)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			last = err
			continue
		}
		buf := bufio.NewReader(body)
		if f.kind != model.MsgTypeFile {
			prefix, _ := buf.Peek(512)
			if !albumMediaHeader(f.kind, prefix) {
				_ = body.Close()
				last = errors.New("invalid media response")
				continue
			}
		}
		var file *os.File
		base := f.name
		if b.exactName {
			file, err = root.OpenFile(base, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		} else {
			file, base, err = createAlbumFile(root, f.name)
		}
		if err != nil {
			_ = body.Close()
			return "", err
		}
		err = writeDownloadStream(ctx, file, buf, maxDownloadBytes, size, f.checksum, nil)
		_ = body.Close()
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err == nil && !b.check(ctx, f) {
			err = context.Canceled
		}
		if err != nil {
			_ = root.Remove(base)
			if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, errAttachmentChecksum) {
				last = err
				continue
			}
			return "", err
		}
		path := filepath.Join(root.Name(), base)
		if f.kind == model.MsgTypePhoto || f.kind == inbox.MsgTypeDoodle {
			if cache := sessionPhotos(ctx); cache != nil {
				cache.rememberFor(ctx, link, path)
			}
		}
		return path, nil
	}
	if last == nil {
		last = errAttachmentHostBlocked
	}
	return "", last
}

// CDN errors may arrive as an HTTP 200 HTML document. Also reject an
// image poster returned for the video URL instead of saving it as MP4.
func albumMediaHeader(kind model.MsgType, prefix []byte) bool {
	contentType := http.DetectContentType(prefix)
	if len(prefix) >= 12 && string(prefix[4:8]) == "ftyp" {
		still := slices.Contains([]string{"avif", "heic", "heix", "mif1", "msf1", "avis"}, string(prefix[8:12]))
		return still == (kind != model.MsgTypeVideo)
	}
	if kind == model.MsgTypeVideo {
		return strings.HasPrefix(contentType, "video/")
	}
	return strings.HasPrefix(contentType, "image/") ||
		(len(prefix) >= 2 && prefix[0] == 0xff && prefix[1] == 0x0a) || (len(prefix) >= 12 && string(prefix[4:8]) == "JXL ")
}
