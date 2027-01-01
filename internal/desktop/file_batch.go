package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"zalo-go/internal/filedialog"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const maxAttachments = 20

var collectingFiles bool
var droppedFiles []string

type batchItemStatus int

const (
	batchItemPending batchItemStatus = iota
	batchItemUploading
	batchItemSent
	batchItemFailed
	batchItemUnconfirmed
	batchItemStopped
)

type batchItemResult struct {
	file   *attachment
	status batchItemStatus
	msgID  model.ID
	err    error
}

type batchRunReport struct {
	sent        int
	total       int
	failed      bool
	stopped     bool
	unconfirmed bool
	lastErr     error
	results     []batchItemResult
	remaining   []*attachment
}

func chooseFile(photo bool) (string, error) {
	paths, e := filedialog.ChooseFiles(photo, false)
	if e != nil || len(paths) == 0 {
		return "", e
	}
	return paths[0], nil
}

func selectAttachments(photo bool) {
	paths, e := filedialog.ChooseFiles(photo, true)
	if e != nil {
		notice("Không mở được hộp chọn. Bạn có thể kéo thả tệp vào chat.")
		return
	}
	prepareFiles(paths, photo)
}

type fileBatch struct {
	slot   int
	target inbox.Row
	name   string
	items  []*attachment
}

func isBatchImageExt(ext string) bool {
	return slices.Contains([]string{".jpg", ".jpeg", ".png", ".webp", ".gif"}, ext)
}

func isBatchMediaExt(ext string) bool {
	return isBatchImageExt(ext) || ext == ".mp4"
}

func (b *fileBatch) addPaths(paths []string, media bool) (int, string) {
	if len(paths) == 0 {
		return 0, ""
	}
	seen := make(map[string]bool, len(b.items)+len(paths))
	for _, existing := range b.items {
		seen[existing.path] = true
	}
	var pending []*attachment
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true
		if len(b.items)+len(pending) >= maxAttachments {
			return 0, fmt.Sprintf("Chọn tối đa %d tệp mỗi lần", maxAttachments)
		}
		ext := strings.ToLower(filepath.Ext(path))
		photo := media && isBatchImageExt(ext)
		a, e := inspectAttachment(path, photo)
		if e != nil {
			return 0, filepath.Base(path) + "\nMỗi tệp cần có dung lượng từ 1 byte đến 8 MiB. Chưa gửi tệp nào."
		}
		a.video = media && ext == ".mp4"
		pending = append(pending, a)
	}
	b.items = append(b.items, pending...)
	return len(pending), ""
}

func (b *fileBatch) moveItem(from, to int) bool {
	if from < 0 || from >= len(b.items) || to < 0 || to >= len(b.items) || from == to {
		return false
	}
	item := b.items[from]
	b.items = slices.Delete(b.items, from, from+1)
	b.items = slices.Insert(b.items, to, item)
	return true
}

func (b *fileBatch) removeItem(index int) bool {
	if index < 0 || index >= len(b.items) {
		return false
	}
	b.items = slices.Delete(b.items, index, index+1)
	return true
}

func (b *fileBatch) toggleSendAsFile(index int) bool {
	if index < 0 || index >= len(b.items) {
		return false
	}
	a := b.items[index]
	ext := strings.ToLower(filepath.Ext(a.path))
	if a.photo || a.video {
		a.photo = false
		a.video = false
		a.originalHD = false
		a.caption = ""
		return true
	}
	if isBatchMediaExt(ext) {
		a.video = ext == ".mp4"
		a.photo = !a.video
		return true
	}
	return false
}

func (b *fileBatch) toggleOriginalHD(index int) bool {
	if index < 0 || index >= len(b.items) {
		return false
	}
	a := b.items[index]
	if !a.photo {
		return false
	}
	a.originalHD = !a.originalHD
	return true
}

func (b *fileBatch) setCaption(index int, caption string) bool {
	if index < 0 || index >= len(b.items) {
		return false
	}
	a := b.items[index]
	if !a.photo && !a.video {
		return false
	}
	a.caption = strings.TrimSpace(caption)
	return true
}

func notifyComposerReadOnlyReason() {
	switch composerLockReason() {
	case "left":
		notice("Bạn không thể gửi tin nhắn vào nhóm được nữa")
	case "locked":
		if selectedIsCommunity() {
			notice("Chỉ trưởng/phó cộng đồng được gửi tin nhắn vào cộng đồng")
		} else {
			notice("Chỉ trưởng/phó nhóm được gửi tin nhắn vào nhóm")
		}
	case "blocked":
		notice("Bỏ chặn để gửi tin nhắn tới người này")
	case "offline":
		notice("Chế độ chỉ đọc")
	}
}

func prepareFiles(paths []string, media bool) {
	prepareFilesInline(paths, media, false)
}

func prepareFilesInline(paths []string, media bool, quickSend bool) {
	if len(paths) == 0 || sheet != nil || groups == nil || groups.picking() || photoOpen() || modalTitle != "" || social != nil || crop != nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	if composerReadOnly() {
		notifyComposerReadOnlyReason()
		return
	}
	if online == nil && local == nil {
		return
	}
	// Expand any dropped/picked directories into their immediate regular files (capped at maxAttachments).
	expanded := expandDroppedPaths(paths, maxAttachments)
	if len(expanded) == 0 {
		notice("Thư mục không có tệp hợp lệ để gửi")
		return
	}
	if len(expanded) > maxAttachments {
		notice(fmt.Sprintf("Chọn tối đa %d tệp mỗi lần", maxAttachments))
		return
	}
	targetName := groups.rows[selected].Name
	if selected < len(people) && people[selected].name != "" {
		targetName = people[selected].name
	}
	b := &fileBatch{slot: selected, target: groups.rows[selected], name: targetName}
	if b.target.Left || selectedSendLocked() || selectedPeerBlocked() {
		notifyComposerReadOnlyReason()
		return
	}
	added, errMsg := b.addPaths(expanded, media)
	if errMsg != "" {
		if strings.Contains(errMsg, "\n") {
			confirm("Không thể thêm tệp", errMsg, nil)
		} else {
			notice(errMsg)
		}
		return
	}
	if added == 0 {
		return
	}
	if quickSend {
		sendAttachmentsDirect(b)
		return
	}
	stageAttachmentsInComposer(b.items)
	focus = "draft"
}

func expandDroppedPaths(paths []string, limit int) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		if len(out) >= limit {
			break
		}
		st, err := os.Lstat(p)
		if err != nil {
			out = append(out, p)
			continue
		}
		if st.IsDir() {
			entries, err := os.ReadDir(p)
			if err != nil {
				continue
			}
			for _, ent := range entries {
				if len(out) >= limit {
					break
				}
				if ent.IsDir() {
					continue
				}
				out = append(out, filepath.Join(p, ent.Name()))
			}
			continue
		}
		out = append(out, p)
	}
	return out
}

func selectFolderAttachments() {
	path, e := filedialog.ChooseFolder()
	if e != nil {
		notice("Không mở được hộp chọn thư mục. Bạn có thể kéo thả thư mục trực tiếp vào khung chat.")
		return
	}
	if path == "" {
		return
	}
	prepareFilesInline([]string{path}, false, false)
}

func openComposerTextFileModal(slot int) {
	if groups == nil || slot < 0 || slot >= len(groups.rows) || composerReadOnly() {
		return
	}
	form("Tạo tệp văn bản", "Nhập nội dung tệp .txt", draft, "Đính kèm tệp", nil, func(body string) {
		body = strings.TrimSpace(body)
		if body == "" {
			notice("Nội dung tệp văn bản đang trống")
			return
		}
		tmpDir := os.TempDir()
		name := fmt.Sprintf("zalo-note-%d.txt", time.Now().Unix())
		fullPath := filepath.Join(tmpDir, name)
		if err := os.WriteFile(fullPath, []byte(body), 0o600); err != nil {
			notice("Không tạo được tệp văn bản")
			return
		}
		dismissSheet()
		prepareFilesInline([]string{fullPath}, false, false)
	})
}

func (b *fileBatch) valid() bool {
	return (online != nil || local != nil) && groups != nil && b.slot == selected && b.slot >= 0 && b.slot < len(groups.rows) && b.target.ID == groups.rows[b.slot].ID && !groups.rows[b.slot].Left && !selectedSendLocked() && !selectedPeerBlocked()
}

// ============================================================================
// Inline .input-preview-area Media Staging Tray (72x72 tiles) & Dual Drag-Drop
// ============================================================================

type stagedComposerKind uint8

const (
	stagedKindFile stagedComposerKind = iota
	stagedKindPastedPNG
	stagedKindQuickMedia
)

type stagedComposerItem struct {
	kind         stagedComposerKind
	captureOwner *network
	att          *attachment
	pngBytes     []byte
	pngW, pngH   int
	quickMedia   *quickMsgMediaItem
	quickOwner   *network
	caption      string
	thumbTex     *tex
	thumbTried   bool
	name         string
	isPhoto      bool
	isVideo      bool
	ext          string
}

func (it *stagedComposerItem) release() {
	if it == nil {
		return
	}
	if it.thumbTex != nil && renderer != 0 {
		api.DestroyTexture(it.thumbTex.id)
		it.thumbTex = nil
	}
	if len(it.pngBytes) > 0 {
		clear(it.pngBytes)
		it.pngBytes = nil
	}
}

func (it *stagedComposerItem) ensureThumb() *tex {
	if it == nil {
		return nil
	}
	if it.thumbTex != nil {
		return it.thumbTex
	}
	if it.kind == stagedKindQuickMedia && it.quickMedia != nil {
		if u := it.quickMedia.previewURL(); u != "" {
			return previewTexture(u)
		}
		return nil
	}
	if it.thumbTried || renderer == 0 {
		return nil
	}
	it.thumbTried = true
	var im *image.NRGBA
	switch it.kind {
	case stagedKindPastedPNG:
		im = decodeViewerImage(it.pngBytes)
	case stagedKindFile:
		if it.att != nil && it.isPhoto {
			if data, err := it.att.read(); err == nil {
				im = decodeViewerImage(data)
				clear(data)
			}
		}
	}
	if im == nil {
		return nil
	}
	it.thumbTex = makeStagedThumbTex(im)
	return it.thumbTex
}

func makeStagedThumbTex(im *image.NRGBA) *tex {
	if im == nil || renderer == 0 {
		return nil
	}
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	// The tray displays a square cover. Crop before reducing it so a
	// panorama keeps enough pixels on its short edge for the 2x tile.
	side := min(w, h, 2*pcMediaThumbSm)
	if w != side || h != side {
		im = scaleImageForRounded(im, side, side, true)
		w, h = side, side
	}
	id := makeTexture(w, h)
	if id == 0 {
		return nil
	}
	src := rr(0, 0, w, h)
	if api.UpdateTexture(id, &src, &im.Pix[0], int32(im.Stride)) != 0 {
		api.DestroyTexture(id)
		return nil
	}
	return &tex{id: id, w: w, h: h, src: src}
}

type trayTileHit struct {
	index    int
	tileRect shellRect
	delRect  shellRect
	editRect shellRect
}

type composerMediaTrayState struct {
	threadID    model.ID
	items       []*stagedComposerItem
	scrollX     int
	hoverIdx    int
	hoverAction string // "", "del", "edit", "clear", "add"
	clearRect   shellRect
	addRect     shellRect
	bounds      shellRect
	hits        []trayTileHit
}

var composerTray = composerMediaTrayState{hoverIdx: -1}

func activeComposerThreadID() model.ID {
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		return groups.rows[selected].ID
	}
	return ""
}

func composerTrayCount() int {
	if len(composerTray.items) == 0 {
		return 0
	}
	tid := activeComposerThreadID()
	if composerTray.threadID != "" && tid != "" && composerTray.threadID != tid {
		return 0
	}
	return len(composerTray.items)
}

func clearComposerTray() {
	for _, it := range composerTray.items {
		it.release()
	}
	composerTray.items = nil
	composerTray.scrollX = 0
	composerTray.hoverIdx = -1
	composerTray.hoverAction = ""
	composerTray.hits = nil
	composerTray.bounds = shellRect{}
	composerTray.clearRect = shellRect{}
	composerTray.addRect = shellRect{}
}

func composerTraySummary() string {
	photos, files := 0, 0
	for _, it := range composerTray.items {
		if it.isPhoto || it.isVideo {
			photos++
		} else {
			files++
		}
	}
	switch {
	case photos > 0 && files > 0:
		return fmt.Sprintf("%d ảnh, %d tệp", photos, files)
	case photos > 0:
		return fmt.Sprintf("%d ảnh", photos)
	case files > 0:
		return fmt.Sprintf("%d tệp", files)
	default:
		return ""
	}
}

func stageAttachmentsInComposer(list []*attachment) bool {
	if len(list) == 0 || composerReadOnly() {
		return false
	}
	tid := activeComposerThreadID()
	if composerTray.threadID != "" && tid != "" && composerTray.threadID != tid {
		clearComposerTray()
	}
	composerTray.threadID = tid
	added := 0
	for _, a := range list {
		if a == nil || a.info == nil {
			continue
		}
		if len(composerTray.items) >= maxAttachments {
			notice(fmt.Sprintf("Chọn tối đa %d tệp mỗi lần", maxAttachments))
			break
		}
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(a.info.Name())), ".")
		composerTray.items = append(composerTray.items, &stagedComposerItem{
			kind:    stagedKindFile,
			att:     a,
			name:    a.info.Name(),
			caption: a.caption,
			isPhoto: a.photo,
			isVideo: a.video,
			ext:     ext,
		})
		added++
	}
	return added > 0
}

func stagePastedImageInComposer(im *image.NRGBA, pngBytes []byte) bool {
	return stageComposerPNG(im, pngBytes, nil)
}

func stageComposerPNG(im *image.NRGBA, pngBytes []byte, captureOwner *network) bool {
	if im == nil || len(pngBytes) == 0 || composerReadOnly() {
		return false
	}
	tid := activeComposerThreadID()
	if composerTray.threadID != "" && tid != "" && composerTray.threadID != tid {
		clearComposerTray()
	}
	composerTray.threadID = tid
	if len(composerTray.items) >= maxAttachments {
		notice(fmt.Sprintf("Chọn tối đa %d tệp mỗi lần", maxAttachments))
		return false
	}
	item := &stagedComposerItem{
		kind:     stagedKindPastedPNG,
		pngBytes: pngBytes,
		pngW:     im.Bounds().Dx(),
		pngH:     im.Bounds().Dy(),
		name:     "image.png",
		isPhoto:  true,
		ext:      "png",
	}
	if captureOwner == nil {
		item.thumbTex = makeStagedThumbTex(im)
		item.thumbTried = true
	} else {
		// The desktop picker has a separate SDL renderer. Build this
		// thumbnail lazily after returning to the originating composer.
		item.name, item.captureOwner = "screenshot.png", captureOwner
	}
	composerTray.items = append(composerTray.items, item)
	return true
}

func stageQuickMsgMediaInComposer(media *quickMsgMediaItem) bool {
	if media == nil || composerReadOnly() {
		return false
	}
	tid := activeComposerThreadID()
	if composerTray.threadID != "" && tid != "" && composerTray.threadID != tid {
		clearComposerTray()
	}
	composerTray.threadID = tid
	if len(composerTray.items) >= maxAttachments {
		notice(fmt.Sprintf("Chọn tối đa %d tệp mỗi lần", maxAttachments))
		return false
	}
	cp := *media
	composerTray.items = append(composerTray.items, &stagedComposerItem{
		kind:       stagedKindQuickMedia,
		quickMedia: &cp,
		quickOwner: online,
		name:       cp.label(),
		isPhoto:    true,
		ext:        "jpg",
	})
	return true
}

func removeComposerTrayItem(idx int) bool {
	if idx < 0 || idx >= len(composerTray.items) {
		return false
	}
	composerTray.items[idx].release()
	composerTray.items = slices.Delete(composerTray.items, idx, idx+1)
	if len(composerTray.items) == 0 {
		clearComposerTray()
	}
	return true
}

func mediaUploadBlocked(target inbox.Row) bool {
	if online != nil && local == nil && (target.IsE2EE || target.LastE2EE || online.isE2EE(target.ID)) {
		notice("Hội thoại mã hóa đầu cuối chưa hỗ trợ gửi bản rõ")
		return true
	}
	return false
}

func sendAttachmentsDirect(b *fileBatch) {
	if b == nil || len(b.items) == 0 || !b.valid() {
		return
	}
	if mediaUploadBlocked(groups.rows[b.slot]) {
		return
	}
	if local != nil {
		for _, a := range b.items {
			lbl := "[Tệp] " + a.info.Name()
			img := -1
			if a.photo {
				lbl = "[Hình ảnh]"
				img = 0
			} else if a.video {
				lbl = "[Video]"
			}
			local.post(b.slot, lbl, "", img)
		}
		notice(fmt.Sprintf("Đã gửi %d mục", len(b.items)))
		return
	}
	if online == nil || online.c == nil || groups == nil {
		return
	}
	store, target, c := groups.store, b.target, online.c
	baseCtx := online.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	stop := make(chan struct{})
	notice(fmt.Sprintf("Đang gửi %d mục…", len(b.items)))
	go func() {
		rep := b.runSequential(
			baseCtx,
			c,
			stop,
			func() bool { return !target.Direct && store != nil && store.Left(target.ID) },
			nil,
			func(ev event.GroupMessage) {
				if store != nil {
					store.Echo(ev)
				}
			},
			nil,
		)
		runOnSDLThread(func() {
			if rep.sent == rep.total {
				notice(fmt.Sprintf("Đã gửi %d mục", rep.sent))
			} else {
				notice(fmt.Sprintf("Đã gửi %d/%d mục", rep.sent, rep.total))
			}
		})
	}()
}

func sendComposerStagedMedia() bool {
	if composerTrayCount() == 0 || groups == nil || selected < 0 || selected >= len(groups.rows) || composerReadOnly() {
		return false
	}
	slot := selected
	target := groups.rows[slot]
	// Keep the whole tray intact if the current transport cannot upload
	// encrypted media, including pasted PNGs and ordinary file attachments.
	if mediaUploadBlocked(target) {
		return false
	}
	name := people[slot].name
	items := composerTray.items
	composerTray.items = nil
	composerTray.scrollX = 0
	composerTray.hoverIdx = -1
	composerTray.hoverAction = ""
	composerTray.hits = nil

	var localFiles []*attachment
	sentAny := false
	for _, it := range items {
		switch it.kind {
		case stagedKindFile:
			if it.att != nil {
				it.att.caption = it.caption
				localFiles = append(localFiles, it.att)
				sentAny = true
			}
			it.att = nil
			it.release()
		case stagedKindPastedPNG:
			if it.captureOwner != nil {
				if it.captureOwner != online || target.ID != composerTray.threadID || target.Removed {
					it.release()
					continue
				}
				if !online.submit(screenshotUpload(target.ID, target.Direct, it.pngBytes, it.pngW, it.pngH, it.caption)) {
					// A busy queue must leave the preview available for retry.
					composerTray.items = append(composerTray.items, it)
					continue
				}
				it.pngBytes = nil // The outbound worker now owns and clears these bytes.
				it.release()
				sentAny = true
				continue
			}
			payload := bytes.Clone(it.pngBytes)
			w, h, capStr := it.pngW, it.pngH, it.caption
			it.release()
			sendPastedPNGAsync(target, name, payload, w, h, capStr)
			sentAny = true
		case stagedKindQuickMedia:
			if it.quickOwner != online || target.ID != composerTray.threadID || target.Removed {
				it.release()
				continue
			}
			if !it.submitQuickPhoto(target, slot) {
				composerTray.items = append(composerTray.items, it)
				continue
			}
			it.release()
			sentAny = true
		}
	}
	if len(localFiles) > 0 {
		b := &fileBatch{slot: slot, target: target, name: name, items: localFiles}
		sendAttachmentsDirect(b)
	}
	return sentAny
}

func drawComposerPreviewTray(cl, r, trayY int) {
	n := composerTrayCount()
	if n == 0 {
		composerTray.bounds = shellRect{}
		composerTray.hits = nil
		return
	}
	p := theme
	w := max(0, r-cl)
	composerTray.bounds = shellRect{cl, trayY, w, composerPreviewTrayH}
	fill(cl, trayY, w, composerPreviewTrayH, p.bg)
	fill(cl+12, trayY, max(0, w-24), 1, p.lightLine)

	// Header row (28px): "N ảnh, M tệp" on left, "Xóa tất cả" on right.
	hdrCY := trayY + 18
	str(cl+12, hdrCY, pcFont13, composerTraySummary(), p.sub, 1)
	clearLabel := "Xóa tất cả"
	cw := width(clearLabel, pcFont13, 1) + 12
	composerTray.clearRect = shellRect{r - 12 - cw, trayY + 6, cw, 24}
	clearCol := p.err
	if composerTray.hoverAction == "clear" {
		box(composerTray.clearRect.X, composerTray.clearRect.Y, composerTray.clearRect.W, composerTray.clearRect.H, 4, p.btnDangerTonal)
	}
	center(composerTray.clearRect.cx(), composerTray.clearRect.cy(), pcFont13, clearLabel, clearCol, 1)

	// Horizontal 72x72 tile strip.
	const tileSz = pcMediaThumbSm // 72
	const tileGap = 8
	stripX := cl + 12
	stripY := trayY + 36
	stripW := max(1, w-24)
	totalItems := n
	showAdd := n < maxAttachments
	if showAdd {
		totalItems++
	}
	totalW := totalItems*(tileSz+tileGap) - tileGap
	maxScroll := max(0, totalW-stripW)
	composerTray.scrollX = max(0, min(maxScroll, composerTray.scrollX))

	composerTray.hits = composerTray.hits[:0]
	composerTray.addRect = shellRect{}
	clipPush(stripX, stripY-2, stripW, tileSz+4)
	for i, it := range composerTray.items {
		tx := stripX + i*(tileSz+tileGap) - composerTray.scrollX
		if tx+tileSz < stripX || tx > stripX+stripW {
			continue
		}
		tr := shellRect{tx, stripY, tileSz, tileSz}
		box(tr.X, tr.Y, tr.W, tr.H, pcMediaThumbR, p.surfaceSubtle)
		if t := it.ensureThumb(); t != nil {
			drawRoundedTex(t, tr.X, tr.Y, tr.W, tr.H, pcMediaThumbR, pcMediaThumbR, pcMediaThumbR, pcMediaThumbR, true)
		} else if it.isPhoto || it.isVideo {
			ic := "Photo_24_Line"
			if it.isVideo {
				ic = "Video_24_Line"
			}
			ico(ic, tr.cx(), tr.cy(), 24, p.sub)
		} else {
			svg := fileSVGAssetForExt(it.ext, false)
			if !drawPCAsset(svg, tr.cx()-14, tr.Y+8, 28, 34) {
				ico("File_24_Line", tr.cx(), tr.Y+24, 24, p.accent)
			}
			str(tr.X+4, tr.Y+56, pcFont10, trimPreserveExt(it.name, tr.W-8, pcFont10, 0), p.fg, 0)
		}
		strokeBoxAlpha(tr.X, tr.Y, tr.W, tr.H, pcMediaThumbR, p.borderAlpha.rgb, p.borderAlpha.a)
		if it.caption != "" {
			boxRGBA(tr.X+2, tr.bottom()-16, tr.W-4, 14, 3, p.scrim)
			str(tr.X+5, tr.bottom()-9, pcFont10, trim(it.caption, tr.W-10, pcFont10, 0), white, 0)
		}
		delR := shellRect{tr.right() - 22, tr.Y + 2, 20, 20}
		var editR shellRect
		if it.isPhoto || it.isVideo {
			editR = shellRect{tr.X + 2, tr.bottom() - 22, 20, 20}
		}
		if composerTray.hoverIdx == i {
			boxRGBA(tr.X, tr.Y, tr.W, tr.H, pcMediaThumbR, p.scrimSubtle)
			delBg := p.controlAlpha
			if composerTray.hoverAction == "del" {
				delBg = rgbaColor{rgb: p.err, a: 230}
			}
			boxRGBA(delR.X, delR.Y, delR.W, delR.H, 4, delBg)
			ico("Trash_24_Line", delR.cx(), delR.cy(), 13, white)
			if editR.W > 0 {
				editBg := p.controlAlpha
				if composerTray.hoverAction == "edit" {
					editBg = rgbaColor{rgb: p.accent, a: 230}
				}
				boxRGBA(editR.X, editR.Y, editR.W, editR.H, 4, editBg)
				ico("Edit_2_24_Line", editR.cx(), editR.cy(), 13, white)
			}
		}
		composerTray.hits = append(composerTray.hits, trayTileHit{
			index:    i,
			tileRect: tr,
			delRect:  delR,
			editRect: editR,
		})
	}
	if showAdd {
		ax := stripX + n*(tileSz+tileGap) - composerTray.scrollX
		if ax+tileSz >= stripX && ax <= stripX+stripW {
			ar := shellRect{ax, stripY, tileSz, tileSz}
			bg := p.surfaceSubtle
			if composerTray.hoverAction == "add" {
				bg = p.hover
			}
			box(ar.X, ar.Y, ar.W, ar.H, pcMediaThumbR, bg)
			strokeBoxAlpha(ar.X, ar.Y, ar.W, ar.H, pcMediaThumbR, p.borderAlpha.rgb, p.borderAlpha.a)
			ico("add", ar.cx(), ar.cy(), 22, p.sub)
			composerTray.addRect = ar
		}
	}
	clipPop()
}

func composerTrayHover(x, y int) bool {
	if composerTrayCount() == 0 {
		changed := composerTray.hoverIdx != -1 || composerTray.hoverAction != ""
		composerTray.hoverIdx = -1
		composerTray.hoverAction = ""
		return changed
	}
	nextIdx := -1
	nextAct := ""
	if composerTray.clearRect.contains(x, y) {
		nextAct = "clear"
	} else if composerTray.addRect.contains(x, y) {
		nextAct = "add"
	} else {
		for _, h := range composerTray.hits {
			if h.tileRect.contains(x, y) {
				nextIdx = h.index
				if h.delRect.contains(x, y) {
					nextAct = "del"
				} else if h.editRect.W > 0 && h.editRect.contains(x, y) {
					nextAct = "edit"
				}
				break
			}
		}
	}
	if nextIdx != composerTray.hoverIdx || nextAct != composerTray.hoverAction {
		composerTray.hoverIdx = nextIdx
		composerTray.hoverAction = nextAct
		return true
	}
	return false
}

func composerTrayClick(x, y int) bool {
	if composerTrayCount() == 0 || !composerTray.bounds.contains(x, y) {
		return false
	}
	if composerTray.clearRect.contains(x, y) {
		clearComposerTray()
		return true
	}
	if composerTray.addRect.contains(x, y) {
		selectAttachments(false)
		return true
	}
	for _, h := range composerTray.hits {
		if !h.tileRect.contains(x, y) {
			continue
		}
		if h.delRect.contains(x, y) {
			removeComposerTrayItem(h.index)
			return true
		}
		if h.editRect.W > 0 && h.editRect.contains(x, y) {
			idx := h.index
			if idx >= 0 && idx < len(composerTray.items) {
				it := composerTray.items[idx]
				form("Chú thích", "Nhập chú thích ảnh/video", it.caption, "Lưu", nil, func(text string) {
					if idx >= 0 && idx < len(composerTray.items) {
						composerTray.items[idx].caption = strings.TrimSpace(text)
					}
					dismissSheet()
					focus = "draft"
				})
			}
			return true
		}
		return true
	}
	return true
}

func composerTrayWheel(x, y, dy int) bool {
	if composerTrayCount() == 0 || !composerTray.bounds.contains(x, y) {
		return false
	}
	composerTray.scrollX = max(0, composerTray.scrollX-dy*40)
	return true
}

// Dual drag-drop overlay state (#dragOverlayMessageView "Gửi nhanh" vs #dragOverlayInputbox "Xem trước khi gửi").
type dragDropOverlayState struct {
	active bool
	zone   string // "timeline", "composer", ""
}

var dragDropOverlay dragDropOverlayState

func setDragDropOverlay(active bool, x, y int) {
	if !active || sheet != nil || composerReadOnly() || selectedBlocked() || isFullWidthNavTab(currentNavTab()) {
		dragDropOverlay = dragDropOverlayState{}
		return
	}
	dragDropOverlay.active = true
	cl := chatLeft()
	r := split()
	compTop := H - composerHeight()
	if x >= cl && x < r && y >= top {
		if y >= compTop {
			dragDropOverlay.zone = "composer"
		} else {
			dragDropOverlay.zone = "timeline"
		}
	} else {
		dragDropOverlay.zone = ""
	}
}

func dropFilesAt(paths []string, x, y int) {
	dragDropOverlay = dragDropOverlayState{}
	if len(paths) == 0 {
		return
	}
	if sheet != nil {
		if p, ok := sheet.panel.(*forwardDialog); ok && p.broadcast != nil {
			l := p.layout()
			if sheetRectContains(rr(l.x, l.y, l.w, l.h), x, y) {
				p.stageBroadcastDrop(paths)
			}
		}
		return
	}
	if composerReadOnly() {
		notifyComposerReadOnlyReason()
		return
	}
	cl := chatLeft()
	r := split()
	compTop := H - composerHeight()
	// Dropping on Timeline (#dragOverlayMessageView) sends immediately;
	// dropping on Composer (#dragOverlayInputbox) previews inline in .input-preview-area.
	quickSend := x >= cl && x < r && y >= top && y < compTop
	prepareFilesInline(paths, true, quickSend)
}

func drawDashedBorderRect(x, y, w, h, thick int, col uint32) {
	const dash, gap = 8, 5
	for xx := x; xx < x+w; xx += dash + gap {
		seg := min(dash, x+w-xx)
		fill(xx, y, seg, thick, col)
		fill(xx, y+h-thick, seg, thick, col)
	}
	for yy := y; yy < y+h; yy += dash + gap {
		seg := min(dash, y+h-yy)
		fill(x, yy, thick, seg, col)
		fill(x+w-thick, yy, thick, seg, col)
	}
}

func drawDragDropOverlays() {
	if !dragDropOverlay.active || composerReadOnly() || selectedBlocked() || isFullWidthNavTab(currentNavTab()) {
		return
	}
	p := theme
	cl := chatLeft()
	r := split()
	w := r - cl
	if w < 120 {
		return
	}
	compH := composerHeight()
	compTop := H - compH
	tlH := max(0, compTop-top)

	drawZone := func(zx, zy, zw, zh int, active bool, title, subtitle string) {
		if zw < 40 || zh < 36 {
			return
		}
		bgRGB := p.bg
		borderCol := p.borderBold
		titleCol := p.fg
		if active {
			bgRGB = p.infoBg
			borderCol = p.accent
			titleCol = p.accent
		}
		boxRGBA(zx, zy, zw, zh, 0, rgbaColor{rgb: bgRGB, a: 242})
		drawDashedBorderRect(zx+8, zy+8, zw-16, zh-16, 2, borderCol)
		cx, cy := zx+zw/2, zy+zh/2
		if zh >= 72 {
			center(cx, cy-12, pcFont18, title, titleCol, 1)
			center(cx, cy+14, pcFontBody, trim(subtitle, max(40, zw-48), pcFontBody, 0), p.sub, 0)
		} else {
			center(cx, cy, pcFont16, title, titleCol, 1)
		}
	}

	drawZone(cl, top, w, tlH, dragDropOverlay.zone == "timeline", "Gửi nhanh", "Thả File hoặc Ảnh vào đây để gửi nhanh")
	drawZone(cl, compTop, w, compH, dragDropOverlay.zone == "composer", "Xem trước khi gửi", "Thả File hoặc Ảnh vào đây để xem lại trước khi gửi")
}

func (a *attachment) kind() (string, string) {
	if a.video {
		return "icon-outline-video", "Video"
	}
	if a.photo {
		if a.originalHD {
			return "chatbar-photo", "Ảnh HD"
		}
		return "chatbar-photo", "Ảnh"
	}
	return "chatbar-attach", "Tệp"
}

func (b *fileBatch) show() {
	if len(b.items) == 0 || !b.valid() {
		dismissSheet()
		return
	}
	d := newSheet(fmt.Sprintf("Gửi tới %s (%d/%d)", b.name, len(b.items), maxAttachments), nil)
	var size int64
	for i, a := range b.items {
		idx := i
		size += a.info.Size()
		icon, kind := a.kind()
		detail := fmt.Sprintf("#%d · %s · %s", i+1, kind, formatAttachmentSize(a.info.Size()))
		if a.caption != "" {
			detail += " · " + a.caption
		}
		d.add(icon, a.info.Name(), detail, func() { b.edit(idx) })
	}
	if len(b.items) < maxAttachments {
		d.add("media-icon-add-file", "Thêm tệp hoặc ảnh…", fmt.Sprintf("Còn thêm được tối đa %d mục", maxAttachments-len(b.items)), func() {
			paths, err := filedialog.ChooseFiles(false, true)
			if err != nil || len(paths) == 0 {
				return
			}
			_, errMsg := b.addPaths(paths, true)
			b.show()
			if errMsg != "" && sheet != nil {
				sheet.status = strings.ReplaceAll(errMsg, "\n", " · ")
			}
		})
	}
	d.ok = fmt.Sprintf("Gửi (%d)", len(b.items))
	d.accept = func(string) {
		if !b.valid() {
			d.status = "Hội thoại đã thay đổi"
			return
		}
		confirm("Gửi tệp", fmt.Sprintf("Gửi %d mục (%s) tới %s theo thứ tự đã chọn?", len(b.items), formatAttachmentSize(size), b.name), func() {
			if d == sheet && b.valid() {
				b.start()
			}
		})
	}
}

func (b *fileBatch) edit(i int) {
	if i < 0 || i >= len(b.items) {
		b.show()
		return
	}
	a := b.items[i]
	x := newSheet(a.info.Name(), b.show)
	if a.photo {
		if data, err := a.read(); err == nil {
			x.setImage(decodeViewerImage(data))
			clear(data)
		}
		if x.preview == nil {
			x.status = "Không đọc được ảnh, có thể gửi dưới dạng tệp"
		}
	}
	ext := strings.ToLower(filepath.Ext(a.path))
	if a.video {
		x.add("PlayCircle_24_Line", "Xem video trước khi gửi", "Phát ngay trong cửa sổ này", func() {
			data, e := a.read()
			if e != nil {
				x.status = "Tệp đã thay đổi hoặc không đọc được"
				return
			}
			defer clear(data)
			if inspectMovie(data).duration == 0 {
				x.status = "Không đọc được MP4. Có thể gửi dưới dạng tệp."
				return
			}
			openClip(inbox.Message{Text: "[Video]", Sender: a.info.Name()}, "", data, func() { b.edit(i) })
		})
	}
	if a.photo {
		hdDetail := "Đang tắt"
		if a.originalHD {
			hdDetail = "Đang bật"
		}
		x.add("Photo_24_Line", "Gửi ảnh HD", hdDetail, func() {
			b.toggleOriginalHD(i)
			b.edit(i)
		})
	}
	if a.photo || a.video {
		x.add("outline-text-file", "Thêm hoặc sửa chú thích", a.caption, func() {
			form("Chú thích", "Nhập chú thích", a.caption, "Lưu", func() { b.edit(i) }, func(text string) {
				b.setCaption(i, text)
				b.show()
			})
		})
		x.add("chatbar-attach", "Gửi dưới dạng tệp", "Bỏ chú thích và giữ nguyên tệp gốc", func() {
			b.toggleSendAsFile(i)
			b.show()
		})
	} else if isBatchMediaExt(ext) {
		x.add("chatbar-photo", "Gửi dưới dạng ảnh hoặc video", "", func() {
			b.toggleSendAsFile(i)
			b.show()
		})
	}
	if i > 0 {
		x.add("caret-up", "Chuyển lên trên", fmt.Sprintf("Vị trí %d → %d", i+1, i), func() {
			b.moveItem(i, i-1)
			b.show()
		})
	}
	if i+1 < len(b.items) {
		x.add("caret-down", "Chuyển xuống dưới", fmt.Sprintf("Vị trí %d → %d", i+1, i+2), func() {
			b.moveItem(i, i+1)
			b.show()
		})
	}
	x.remove("Bỏ khỏi danh sách", func() {
		b.removeItem(i)
		b.show()
	})
}

func (b *fileBatch) runSequential(
	ctx context.Context,
	c *zalo.Client,
	stop <-chan struct{},
	leftCheck func() bool,
	onProgress func(index, total int, a *attachment),
	echo func(event.GroupMessage),
	setCancel func(context.CancelFunc),
) batchRunReport {
	files := slices.Clone(b.items)
	rep := batchRunReport{
		total:   len(files),
		results: make([]batchItemResult, len(files)),
	}
	for i, a := range files {
		rep.results[i] = batchItemResult{file: a, status: batchItemPending}
	}

	sent := 0
upload:
	for i, a := range files {
		select {
		case <-stop:
			rep.stopped = true
			for k := i; k < len(files); k++ {
				rep.results[k].status = batchItemStopped
			}
			break upload
		case <-ctx.Done():
			rep.stopped = true
			for k := i; k < len(files); k++ {
				rep.results[k].status = batchItemStopped
			}
			break upload
		default:
		}
		if leftCheck != nil && leftCheck() {
			rep.failed = true
			rep.lastErr = errors.New("left group")
			rep.results[i].status = batchItemFailed
			rep.results[i].err = rep.lastErr
			break
		}
		rep.results[i].status = batchItemUploading
		if onProgress != nil {
			onProgress(i, len(files), a)
		}
		typ, label := model.MsgTypeFile, "[Tệp] "+a.info.Name()
		if a.video {
			typ, label = model.MsgTypeVideo, "[Video]"
		} else if a.photo {
			typ, label = model.MsgTypePhoto, "[Hình ảnh]"
		}
		op := operation{action: "upload", id: b.target.ID, direct: b.target.Direct, file: a, text: label}
		req, cancel := context.WithTimeout(ctx, 90*time.Second)
		if setCancel != nil {
			setCancel(cancel)
		}
		id, err := perform(req, c, &op)
		if setCancel != nil {
			setCancel(nil)
		}
		cancel()
		if err != nil || id.IsEmpty() {
			if err == nil {
				err = errors.New("missing server ack")
			}
			rep.lastErr = err
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				rep.unconfirmed = true
				rep.results[i].status = batchItemUnconfirmed
			} else {
				rep.failed = true
				rep.results[i].status = batchItemFailed
			}
			rep.results[i].err = err
			for k := i + 1; k < len(files); k++ {
				rep.results[k].status = batchItemStopped
			}
			break
		}
		rep.results[i].status = batchItemSent
		rep.results[i].msgID = id
		sent++
		if echo != nil {
			selfID := model.ID("")
			if c != nil {
				selfID = c.SelfID()
			}
			paramsJSON, _ := json.Marshal(map[string]any{
				"fileSize": a.info.Size(),
				"checksum": a.checksum,
				"fileExt":  strings.TrimPrefix(strings.ToLower(filepath.Ext(a.info.Name())), "."),
				"mimeType": a.mimeType,
			})
			att := &model.Attachment{
				Title:       a.info.Name(),
				Description: a.caption,
				Params:      string(paramsJSON),
			}
			msg := model.Message{
				MsgID:       id,
				CliMsgID:    op.clientID,
				UIDFrom:     selfID,
				SenderName:  "Bạn",
				MsgType:     typ,
				Content:     label,
				TimestampMS: time.Now().UnixMilli(),
				Attachment:  att,
			}
			echo(event.GroupMessage{GroupID: b.target.ID, IsSelf: true, Message: msg})
		}
	}
	rep.sent = sent
	if sent < len(files) {
		rep.remaining = slices.Clone(files[sent:])
	}
	return rep
}

func (b *fileBatch) start() {
	if !b.valid() || mediaUploadBlocked(groups.rows[b.slot]) {
		return
	}
	d := newSheet("Đang gửi tới "+b.name, nil)
	d.add("chatbar-attach", "Chuẩn bị gửi…", "Bấm Dừng để ngừng sau tệp hiện tại; bấm lần 2 để hủy ngay", nil)
	progress := make(chan string, 4)
	d.progress = progress
	stop := make(chan struct{}, 1)
	var cancelMu sync.Mutex
	var activeCancel context.CancelFunc
	stopPressed := false
	d.ok = "Dừng"
	d.interrupt = func() {
		if !stopPressed {
			stopPressed = true
			select {
			case stop <- struct{}{}:
			default:
			}
			d.ok = "Hủy ngay"
			return
		}
		cancelMu.Lock()
		fn := activeCancel
		cancelMu.Unlock()
		if fn != nil {
			fn()
		}
		d.ok = "Đang hủy…"
	}
	store, target := groups.store, b.target
	d.asyncFor(true, 30*time.Minute, func(ctx context.Context, c *zalo.Client) (func(), error) {
		rep := b.runSequential(
			ctx,
			c,
			stop,
			func() bool { return !target.Direct && store != nil && store.Left(target.ID) },
			func(i, total int, a *attachment) {
				msg := fmt.Sprintf("%d/%d · %s (%s)", i+1, total, a.info.Name(), formatAttachmentSize(a.info.Size()))
				select {
				case progress <- msg:
				default:
					select {
					case <-progress:
					default:
					}
					select {
					case progress <- msg:
					default:
					}
				}
			},
			func(ev event.GroupMessage) {
				if store != nil {
					store.Echo(ev)
				}
			},
			func(fn context.CancelFunc) {
				cancelMu.Lock()
				activeCancel = fn
				cancelMu.Unlock()
			},
		)
		return func() {
			d.progress = nil
			b.items = rep.remaining
			if rep.sent == rep.total {
				dismissSheet()
				notice(fmt.Sprintf("Đã gửi %d mục", rep.sent))
				return
			}
			d.title = "Gửi tệp"
			detail := "Các mục chưa gửi vẫn được giữ nguyên trong danh sách"
			if rep.unconfirmed {
				detail = "Mục đang gửi bị ngắt trước ACK · Kiểm tra hội thoại trước khi gửi lại"
			} else if rep.failed {
				detail = "Gửi thất bại · Kiểm tra kết nối và hội thoại trước khi thử lại"
			}
			d.add("outline-info", fmt.Sprintf("Đã xác nhận %d/%d mục", rep.sent, rep.total), detail, nil)
			if len(b.items) > 0 {
				d.add("Retry_24_Line", fmt.Sprintf("Thử gửi lại (%d mục còn lại)", len(b.items)), b.items[0].info.Name(), func() {
					if b.valid() {
						b.start()
					}
				})
				d.add("chatbar-attach", "Xem / chỉnh sửa các mục còn lại", b.items[0].info.Name(), b.show)
			}
		}, nil
	})
}
