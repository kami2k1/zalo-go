package desktop

import (
	"bufio"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/storage"
)

type localDataStat struct {
	thread                            []byte
	count, removed, size, first, last int64
}

// ThreadStorageStat describes local encrypted storage usage for one thread,
// including threads resolved from thread_keys/chat-names that are not currently
// loaded in groups.rows.
type ThreadStorageStat struct {
	Thread       model.ID
	Name         string
	Direct       bool
	Cloud        bool
	MessageCount int64
	Recalled     int64
	BodyBytes    int64
	FirstAt      int64
	LastAt       int64
}

// LocalStorageBreakdown provides exact on-disk paths, file/cache byte sizes,
// and per-thread message statistics for Settings -> Quản lý dữ liệu.
type LocalStorageBreakdown struct {
	ArchiveDir             string
	DBPath                 string
	KeyPath                string
	StagingDir             string
	DownloadsDir           string
	ExportsDir             string
	DBBytes                int64
	WALBytes               int64
	SHMBytes               int64
	KeyBytes               int64
	ArchiveBytes           int64
	StagingBytes           int64
	DownloadsBytes         int64
	ExportsBytes           int64
	TotalDiskBytes         int64
	volumeBytes, freeBytes uint64
	TotalMessages          int64
	TotalRecalled          int64
	DirectMessages         int64
	GroupMessages          int64
	CloudMessages          int64
	TotalThreads           int
	Threads                []ThreadStorageStat
	RefreshedAt            int64
}

func dataSize(n int64) string {
	if n < 0 {
		n = 0
	}
	for _, v := range []struct {
		unit string
		size int64
	}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}} {
		if n >= v.size {
			return fmt.Sprintf("%.1f %s", float64(n)/float64(v.size), v.unit)
		}
	}
	return fmt.Sprintf("%d byte", n)
}
func fileSize(path string) int64 {
	if path == "" {
		return 0
	}
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		return st.Size()
	}
	return 0
}

func dirSize(ctx context.Context, root, skipDir string) int64 {
	if root == "" {
		return 0
	}
	skipClean := ""
	if skipDir != "" {
		skipClean = filepath.Clean(skipDir)
	}
	var total int64
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if skipClean != "" && filepath.Clean(p) == skipClean {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if info, e := d.Info(); e == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (a *archive) diskBytes() int64 {
	if a == nil || a.dir == "" {
		return 0
	}
	var bytes int64
	for _, file := range []string{"history.db", "history.db-wal", "history.db-shm", "history.key"} {
		bytes += fileSize(filepath.Join(a.dir, file))
	}
	bytes += dirSize(context.Background(), transferStagingRoot(a.dir), "")
	return bytes
}

func (a *archive) threadStats(ctx context.Context) ([]localDataStat, int64, error) {
	if a == nil || a.reader() == nil {
		return nil, 0, errors.New("archive unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rows, e := a.reader().QueryContext(ctx, "SELECT thread,coalesce(sum(hidden=0),0),coalesce(sum(hidden=1),0),coalesce(sum(CASE WHEN hidden=0 THEN length(body) ELSE 0 END),0),coalesce(min(CASE WHEN hidden=0 THEN ts END),0),coalesce(max(CASE WHEN hidden=0 THEN ts END),0) FROM history GROUP BY thread ORDER BY coalesce(sum(CASE WHEN hidden=0 THEN length(body) ELSE 0 END),0) DESC, thread ASC")
	if e != nil {
		return nil, 0, e
	}
	var stats []localDataStat
	for rows.Next() {
		var s localDataStat
		if e = rows.Scan(&s.thread, &s.count, &s.removed, &s.size, &s.first, &s.last); e != nil {
			break
		}
		stats = append(stats, s)
	}
	if e == nil {
		e = rows.Err()
	}
	rows.Close()
	if e != nil {
		return nil, 0, e
	}
	return stats, a.diskBytes(), nil
}

func (a *archive) threadStat(ctx context.Context, id model.ID) (localDataStat, error) {
	if id == "" {
		return localDataStat{}, nil
	}
	if a == nil || a.reader() == nil {
		return localDataStat{}, errors.New("archive unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	tag := a.tag(id.String())[:12:12]
	s := localDataStat{thread: tag}
	e := a.reader().QueryRowContext(ctx, "SELECT coalesce(sum(hidden=0),0),coalesce(sum(hidden=1),0),coalesce(sum(CASE WHEN hidden=0 THEN length(body) ELSE 0 END),0),coalesce(min(CASE WHEN hidden=0 THEN ts END),0),coalesce(max(CASE WHEN hidden=0 THEN ts END),0) FROM history WHERE thread=?", tag).Scan(&s.count, &s.removed, &s.size, &s.first, &s.last)
	return s, e
}

// StorageBreakdown computes exact on-disk folder paths, database/WAL/key/staging/
// downloads byte usage, total archived message counts, and per-thread breakdowns
// including threads resolved from thread_keys/chat-names outside groups.rows.
func (a *archive) StorageBreakdown(ctx context.Context) (LocalStorageBreakdown, error) {
	if a == nil || a.reader() == nil {
		return LocalStorageBreakdown{}, errors.New("archive unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	bd := LocalStorageBreakdown{
		ArchiveDir:  a.dir,
		DBPath:      filepath.Join(a.dir, "history.db"),
		KeyPath:     filepath.Join(a.dir, "history.key"),
		StagingDir:  transferStagingRoot(a.dir),
		RefreshedAt: time.Now().UnixMilli(),
	}
	bd.volumeBytes, bd.freeBytes = storage.VolumeSpace(a.dir)
	bd.DBBytes = fileSize(bd.DBPath)
	bd.WALBytes = fileSize(filepath.Join(a.dir, "history.db-wal"))
	bd.SHMBytes = fileSize(filepath.Join(a.dir, "history.db-shm"))
	bd.KeyBytes = fileSize(bd.KeyPath)
	bd.ArchiveBytes = bd.DBBytes + bd.WALBytes + bd.SHMBytes + bd.KeyBytes
	bd.StagingBytes = dirSize(ctx, bd.StagingDir, "")
	if dlDir, err := safeDownloadDir(); err == nil && dlDir != "" {
		bd.DownloadsDir = dlDir
		bd.ExportsDir = filepath.Join(dlDir, "Exports")
		bd.ExportsBytes = dirSize(ctx, bd.ExportsDir, "")
		bd.DownloadsBytes = dirSize(ctx, bd.DownloadsDir, bd.ExportsDir)
	}
	bd.TotalDiskBytes = bd.ArchiveBytes + bd.StagingBytes + bd.DownloadsBytes + bd.ExportsBytes

	if err := ctx.Err(); err != nil {
		return bd, err
	}

	// Resolve saved conversation names and thread identities across both
	// chat-names/v1 and thread_keys so archived threads absent from groups.rows
	// remain fully visible and accurately attributed.
	nameByID := make(map[model.ID]string)
	idByTag := make(map[string]model.ID)
	var dirNames []storedThread
	if err := a.readSettingQueued(directoryKey, &dirNames); err == nil {
		for _, entry := range dirNames {
			if entry.ID == "" {
				continue
			}
			if entry.Name != "" {
				nameByID[entry.ID] = entry.Name
			}
			idByTag[string(a.tag(entry.ID.String())[:12])] = entry.ID
		}
	}
	krows, err := a.reader().QueryContext(ctx, "SELECT thread, identity FROM thread_keys")
	if err != nil {
		return bd, err
	}
	for krows.Next() {
		var tag, encID []byte
		if err = krows.Scan(&tag, &encID); err != nil {
			krows.Close()
			return bd, err
		}
		raw, decErr := a.aead.Open(nil, nil, encID, tag)
		if decErr != nil {
			continue
		}
		id := model.ID(raw)
		clear(raw)
		if id != "" && hmac.Equal(a.tag(id.String())[:12], tag) {
			idByTag[string(tag)] = id
		}
	}
	if err = krows.Err(); err != nil {
		krows.Close()
		return bd, err
	}
	krows.Close()

	stats, _, err := a.threadStats(ctx)
	if err != nil {
		return bd, err
	}
	bd.Threads = make([]ThreadStorageStat, 0, len(stats))
	for _, s := range stats {
		id := idByTag[string(s.thread)]
		cloud := a.isCloudThread(id)
		direct := id != "" && strings.HasPrefix(id.String(), "u") && !cloud
		item := ThreadStorageStat{
			Thread:       id,
			Name:         nameByID[id],
			Direct:       direct,
			Cloud:        cloud,
			MessageCount: s.count,
			Recalled:     s.removed,
			BodyBytes:    s.size,
			FirstAt:      s.first,
			LastAt:       s.last,
		}
		bd.TotalMessages += s.count
		bd.TotalRecalled += s.removed
		switch {
		case cloud:
			bd.CloudMessages += s.count
		case direct:
			bd.DirectMessages += s.count
		default:
			bd.GroupMessages += s.count
		}
		bd.Threads = append(bd.Threads, item)
	}
	bd.TotalThreads = len(bd.Threads)
	return bd, nil
}

// CompactCache flushes queued writes and runs a WAL TRUNCATE checkpoint so
// Settings -> Quản lý dữ liệu can reclaim stale WAL space safely on demand.
func (a *archive) CompactCache() error {
	if a == nil || a.db == nil {
		return errors.New("archive unavailable")
	}
	if err := a.Flush(); err != nil {
		return err
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	_, err := a.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

func localDataMenu() {
	d := newSheet("Dữ liệu trên máy", nil)
	if online == nil || online.archive == nil {
		d.add("outline-info", "Chưa bật lưu lịch sử", "Tài khoản cần sử dụng phiên được lưu trên máy", nil)
		return
	}
	a := online.archive
	d.hint, d.search, d.keepFirst = "Tìm theo tên hội thoại", true, true
	d.add("outline-settings", "Giới hạn lưu lịch sử", "", func() { retentionMenu(localDataMenu) })
	knownNames := map[model.ID]string{}
	if groups != nil {
		for i, r := range groups.rows {
			if !hiddenChat(r.ID) {
				name := r.Name
				if i < len(people) && people[i].name != "" {
					name = people[i].name
				}
				knownNames[r.ID] = name
			}
		}
	}
	d.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		bd, e := a.StorageBreakdown(ctx)
		if e != nil {
			return nil, e
		}
		return func() {
			d.rows[0].detail = "Tệp dữ liệu hiện tại · " + dataSize(bd.ArchiveBytes+bd.StagingBytes)
			var total int64
			for _, st := range bd.Threads {
				if st.MessageCount == 0 || st.Thread == "" || hiddenChat(st.Thread) {
					continue
				}
				name := knownNames[st.Thread]
				if name == "" {
					name = st.Name
				}
				if name == "" {
					if st.Cloud {
						name = cloudOfMeTitle
					} else if st.Direct {
						name = "Hội thoại " + strings.TrimPrefix(st.Thread.String(), "u")
					} else {
						name = "Nhóm " + st.Thread.StripGroupPrefix()
					}
				}
				tid := st.Thread
				tname := name
				total += st.MessageCount
				d.add("tab-msg-act", tname, fmt.Sprintf("%d tin · %s dữ liệu mã hóa", st.MessageCount, dataSize(st.BodyBytes)), func() { threadLocalData(tid, tname) })
			}
			d.title = fmt.Sprintf("Dữ liệu trên máy · %d tin", total)
			if len(d.rows) == 1 {
				if online != nil && !online.hidden.ready {
					d.status = "Chưa tải được trạng thái hội thoại ẩn"
				} else {
					d.add("outline-info", "Chưa có lịch sử đã lưu", "", nil)
				}
			}
		}, nil
	})
}
func threadLocalData(id model.ID, name string) {
	if online == nil || online.archive == nil || !chatAccess(id) {
		return
	}
	a := online.archive
	d := newSheet("Dữ liệu trò chuyện", localDataMenu)
	d.hidden = hiddenChat(id)
	d.add("tab-msg-act", name, "Đang đọc thống kê", nil)
	d.add("outline-settings", "Giới hạn lưu lịch sử", "Áp dụng cho tài khoản trên máy này", func() { retentionMenu(func() { threadLocalData(id, name) }) })
	d.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		s, e := a.threadStat(ctx, id)
		return func() {
			if !chatAccess(id) {
				dismissSheet()
				return
			}
			d.rows[0].detail = fmt.Sprintf("%d tin · %s dữ liệu mã hóa", s.count, dataSize(s.size))
			if s.count > 0 {
				d.add("outline-calendar", time.UnixMilli(s.first).Format("02/01/2006")+" – "+time.UnixMilli(s.last).Format("02/01/2006"), "Khoảng thời gian đã lưu trên máy", nil)
				d.add("outline-text-file", "Xuất lịch sử đã lưu", "Xuất dữ liệu tin nhắn đã lưu trên máy", func() { exportLocalChat(id, name) })
			}
		}, e
	})
}

const chatExportSubdir = "Downloads/ZaloGo/Exports"

func exportLocalChat(id model.ID, name string) {
	if online == nil || online.archive == nil || !chatAccess(id) {
		return
	}
	a := online.archive
	d := sheet
	confirm("Xuất lịch sử trò chuyện", name+"\nXuất các tin đã lưu trên máy vào "+chatExportSubdir+". Bản xuất chứa nội dung đọc được cùng thông tin đính kèm. Ảnh và tệp gốc không được tải thêm.", func() {
		if sheet != d || !chatAccess(id) {
			return
		}
		stop := make(chan struct{}, 1)
		d = newSheet("Xuất lịch sử trò chuyện", func() { threadLocalData(id, name) })
		d.hidden = hiddenChat(id)
		d.add("outline-text-file", name, "Đang chuẩn bị tệp", nil)
		d.ok = "Dừng"
		d.interrupt = func() {
			select {
			case stop <- struct{}{}:
			default:
			}
			d.ok = "Đang dừng"
		}
		progress := make(chan string, 1)
		d.progress = progress
		d.asyncFor(true, 30*time.Minute, func(ctx context.Context, _ *zalo.Client) (func(), error) {
			path, n, e := a.exportChat(ctx, id, name, stop, func(n int64) {
				select {
				case progress <- fmt.Sprintf("Đã xuất %d tin", n):
				default:
				}
			})
			if errors.Is(e, context.Canceled) {
				return func() {
					d.progress = nil
					d.rows = nil
					if !chatAccess(id) {
						dismissSheet()
						return
					}
					d.title = "Đã hủy xuất lịch sử"
					d.add("outline-info", "Đã dừng xuất dữ liệu", "Tệp chưa hoàn tất đã được xóa khỏi máy", nil)
				}, nil
			}
			return func() {
				d.progress = nil
				d.rows = nil
				if !chatAccess(id) {
					dismissSheet()
					return
				}
				d.title = "Đã xuất lịch sử"
				d.add("outline-text-file", filepath.Base(path), fmt.Sprintf("%d tin · %s", n, chatExportSubdir), nil)
				d.add("outline-copy", "Sao chép đường dẫn", "", func() { copyText(path) })
				d.add("tab-msg-act", "Trở về trò chuyện", "", func() { dismissSheet(); showConversation(id, name, 0, "") })
			}, e
		})
	})
}
func exportFileSuffix(name string) string {
	base := strings.TrimSpace(name)
	if base == "" {
		base = "Chat"
	}
	suffix := downloadName(base + ".jsonl")
	if !strings.HasSuffix(strings.ToLower(suffix), ".jsonl") {
		suffix = "Chat.jsonl"
	}
	return suffix
}
func (a *archive) exportChat(ctx context.Context, id model.ID, name string, stop <-chan struct{}, report func(int64)) (path string, n int64, err error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return "", 0, e
	}
	dir := filepath.Join(home, filepath.FromSlash(chatExportSubdir))
	return a.exportChatToDir(ctx, dir, id, name, stop, report)
}
func (a *archive) exportChatToDir(ctx context.Context, dir string, id model.ID, name string, stop <-chan struct{}, report func(int64)) (path string, n int64, err error) {
	if id == "" {
		return "", 0, errors.New("missing conversation")
	}
	select {
	case <-ctx.Done():
		return "", 0, ctx.Err()
	case <-stop:
		return "", 0, context.Canceled
	default:
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return "", 0, e
	}
	file, e := os.CreateTemp(dir, "Chat-*-"+exportFileSuffix(name))
	if e != nil {
		return "", 0, e
	}
	path = file.Name()
	success := false
	defer func() {
		closeErr := file.Close()
		if err == nil {
			err = closeErr
		}
		if !success || err != nil {
			_ = os.Remove(file.Name())
			path = ""
		}
	}()
	writer := bufio.NewWriterSize(file, 32<<10)
	encode := json.NewEncoder(writer)
	if e = encode.Encode(struct {
		Format, Name string
		Thread       model.ID
		Exported     int64
	}{"ZaloGo-JSONL-v1", name, id, time.Now().UnixMilli()}); e != nil {
		return "", 0, e
	}
	tag := a.tag(id.String())[:12:12]
	var last, end int64
	if e = a.reader().QueryRowContext(ctx, "SELECT coalesce(max(seq),0) FROM history WHERE thread=?", tag).Scan(&end); e != nil {
		return "", 0, e
	}
	for last < end {
		select {
		case <-ctx.Done():
			return "", n, ctx.Err()
		case <-stop:
			return "", n, context.Canceled
		default:
		}
		rows, e := a.reader().QueryContext(ctx, "SELECT seq,mid,body FROM history WHERE thread=? AND hidden=0 AND seq>? AND seq<=? ORDER BY seq LIMIT 64", tag, last, end)
		if e != nil {
			return "", n, e
		}
		var batch []inbox.Message
		read := 0
		for rows.Next() {
			var key, blob []byte
			if e = rows.Scan(&last, &key, &blob); e != nil {
				break
			}
			read++
			raw, decryptErr := a.aead.Open(nil, nil, blob, append(tag[:len(tag):len(tag)], key...))
			if decryptErr != nil {
				e = decryptErr
				break
			}
			var m inbox.Message
			e = json.Unmarshal(raw, &m)
			clear(raw)
			if e != nil {
				break
			}
			if m.ID != "" && !m.Transient && !m.Recalled && m.Expires == 0 {
				batch = append(batch, m)
			}
		}
		if e == nil {
			e = rows.Err()
		}
		rows.Close()
		if e != nil {
			return "", n, e
		}
		if e = a.redact(ctx, id, batch); e != nil {
			return "", n, e
		}
		for _, m := range batch {
			select {
			case <-ctx.Done():
				return "", n, ctx.Err()
			case <-stop:
				return "", n, context.Canceled
			default:
			}
			if m.Recalled {
				continue
			}
			if e = encode.Encode(m); e != nil {
				return "", n, e
			}
			n++
		}
		if report != nil {
			report(n)
		}
		if read < 64 {
			break
		}
	}
	select {
	case <-ctx.Done():
		return "", n, ctx.Err()
	case <-stop:
		return "", n, context.Canceled
	default:
	}
	if e = writer.Flush(); e != nil {
		return "", n, e
	}
	if e = file.Sync(); e != nil {
		return "", n, e
	}
	success = true
	return path, n, nil
}

type volumeWarningLevel uint8

const (
	storageNormal volumeWarningLevel = iota
	storageAlmostFull
	storageFull
)

// Renderer getStatus and normalizeStatus (179688, 179909) base the icon
// on free volume space. The bytes occupied by the app say nothing about
// whether the disk is full. Only ALMOST_FULL_2 and FULL show icons.
func (bd LocalStorageBreakdown) diskWarning() volumeWarningLevel {
	total, free := bd.volumeBytes, bd.freeBytes
	if total == 0 || free > total {
		return storageNormal
	}
	const gib = 1 << 30
	var low, critical bool
	if total < 100*gib {
		low = free*100 < total*5
		critical = free*100 < total
	} else {
		// Above 1 GiB the PC rounds free space to 0.1 GiB first.
		low = free < 5*gib && free*20 < 99*gib
		critical = free < gib
	}
	if critical {
		return storageFull
	}
	if low {
		return storageAlmostFull
	}
	return storageNormal
}
