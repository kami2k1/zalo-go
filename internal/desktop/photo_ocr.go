package desktop

import (
	"bytes"
	"context"
	"image"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type photoOCRStatus uint8

const (
	ocrPreparing photoOCRStatus = iota
	ocrScanning
	ocrReady
	ocrEmpty
	ocrFailed
)

type photoOCRKey struct {
	thread, item                model.ID
	mid, client, sender, source string
	index, width, height        int
	hd                          bool
}

type photoOCRResult struct {
	scan photoOCRScan
	err  error
}

type photoOCRCacheEntry struct {
	key  photoOCRKey
	scan photoOCRScan
}

// A viewer may carry this across slides. Never retain recognized text or a
// reference to the decoded image beyond this viewer session.
type photoOCRCache struct {
	current func() bool
	entries []photoOCRCacheEntry
}

type photoOCR struct {
	key       photoOCRKey
	frame     *image.NRGBA
	status    photoOCRStatus
	cancel    context.CancelFunc
	result    <-chan photoOCRResult
	scan      photoOCRScan
	dim       bool
	selection photoOCRSelection
	layout    photoOCRLayout
}

var (
	photoViewerOCRFn        = scanPhotoOCR
	photoViewerOCRAvailable = photoOCRAvailable
	photoViewerOCRPrepare   = preparePhotoOCR
	photoViewerOCRSettings  = photoOCRSettings
	// A canceled slide must release the local recognizer before its successor
	// starts. Never block the render thread waiting for that release.
	photoOCRSlot = make(chan struct{}, 1)
)

func (v *photoViewer) ocrKey() photoOCRKey {
	im := v.lastPixels
	source := v.loadedSource
	if source == "" {
		source = v.entry.primaryKey()
	}
	return photoOCRKey{thread: v.threadID(), item: v.entry.itemID, mid: v.message.ID, client: v.message.ClientID,
		sender: v.message.UID, source: source, index: v.entry.itemIndex, width: im.Rect.Dx(), height: im.Rect.Dy(), hd: v.hdLoaded}
}

func newPhotoOCRCache(id model.ID) *photoOCRCache {
	owner, view, store := online, groups, groups.store
	client, archive, joined := owner.c, owner.archive, owner.membership.generation(id)
	return &photoOCRCache{current: func() bool {
		return online == owner && groups == view && groups.store == store && owner.c == client &&
			owner.archive == archive && owner.membership.generation(id) == joined
	}}
}

func (c *photoOCRCache) lookup(key photoOCRKey) (photoOCRScan, bool) {
	for i, e := range c.entries {
		if e.key == key {
			copy(c.entries[1:i+1], c.entries[:i])
			c.entries[0] = e
			return e.scan, true
		}
	}
	return photoOCRScan{}, false
}

func (c *photoOCRCache) remember(key photoOCRKey, scan photoOCRScan, limit int) {
	if limit < 1 {
		return
	}
	c.entries = slices.Insert(c.entries, 0, photoOCRCacheEntry{key, scan})
	if len(c.entries) > limit {
		c.entries = slices.Delete(c.entries, limit, len(c.entries))
	}
}

func (v *photoViewer) canReadOCR() bool {
	return v != nil && v.lastPixels != nil && !v.failed && !v.isVideo() && v.ocrSessionAllowed()
}

// Loading a different slide does not revoke access to the previous one.
// Losing chat access or changing accounts does, even between two frames.
func (v *photoViewer) ocrSessionAllowed() bool {
	if v == nil || viewer != v || v.sample >= 0 ||
		v.message.ID == "" || v.message.Transient || screenLock.open() || !v.hasLiveAnchor(viewerNowFn().UnixMilli()) ||
		online == nil || online.closed.Load() || online.ctx != nil && online.ctx.Err() != nil || !jumpAccountMatches(online) ||
		groups == nil || groups.store == nil || v.ocrCache != nil && !v.ocrCache.current() {
		return false
	}
	slot := conversationSlotForMessage(v.message)
	if slot < 0 || slot >= len(groups.rows) {
		return false
	}
	row := groups.rows[slot]
	if row.ID == "" || row.Left || row.Removed || !chatAccess(row.ID) || v.isBlockSharing() ||
		v.nearby != nil && !v.nearby.active(slot) {
		return false
	}
	one := [1]inbox.Message{v.message}
	groups.store.ApplyChanges(slot, one[:])
	m := one[0]
	if !messageSearchable(m, viewerNowFn().UnixMilli()) {
		return false
	}
	if a := online.archive; a != nil {
		if b, ok := a.deletion(row.ID); ok && (m.At == 0 || b.Covers(m.At, m.ID)) {
			return false
		}
		if suppressedJumpTarget(a, row.ID, m) {
			return false
		}
	}
	return true
}

func (v *photoViewer) stopOCR() {
	if o := v.ocr; o != nil {
		if o.cancel != nil {
			o.cancel()
		}
		*o = photoOCR{}
		v.ocr = nil
	}
}

func (v *photoViewer) replaceOCRFrame() {
	// Replacing pixels under the same source and dimensions is a new revision.
	// Unrelated slides retain their cache entries.
	if v.ocr != nil && v.ocrCache != nil {
		key := v.ocr.key
		v.ocrCache.entries = slices.DeleteFunc(v.ocrCache.entries, func(e photoOCRCacheEntry) bool { return e.key == key })
	}
	v.stopOCR()
}

// Ordinary photos are immutable once uploaded to the viewer. Keep them alive
// for the worker instead of cloning up to 96 MB on the event thread. Animated
// canvases change in place and must still be copied before the next tick.
type photoPixelOwner struct {
	frame *image.NRGBA
	refs  atomic.Int32
}

func (p *photoPixelOwner) release() {
	if p.refs.Add(-1) == 0 {
		clear(p.frame.Pix)
	}
}

func (v *photoViewer) releaseViewerPixels() {
	if v.ownedPixels != nil {
		v.ownedPixels.release()
		v.ownedPixels = nil
	} else if v.lastPixels != nil {
		clear(v.lastPixels.Pix)
	}
	v.lastPixels = nil
}

func (v *photoViewer) ownViewerPixels(im *image.NRGBA) {
	if v.lastPixels == im && v.ownedPixels != nil {
		return
	}
	if v.lastPixels != im {
		v.releaseViewerPixels()
	}
	p := &photoPixelOwner{frame: im}
	p.refs.Store(1)
	v.ownedPixels = p
	v.lastPixels = im
}

func (v *photoViewer) acquireOCRFrame(im *image.NRGBA) (image.NRGBA, func()) {
	frame := *im
	if p := v.ownedPixels; p != nil && p.frame == im && v.animation == nil {
		p.refs.Add(1)
		return frame, p.release
	}
	frame.Pix = bytes.Clone(frame.Pix)
	return frame, func() { clear(frame.Pix) }
}

func (o *photoOCR) begin(v *photoViewer) {
	parent := context.Background()
	if online.ctx != nil {
		parent = online.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	ctx = withPhotoOCRPolicy(ctx)
	result := make(chan photoOCRResult, 1)
	o.status, o.cancel, o.result = ocrScanning, cancel, result
	frame, release := v.acquireOCRFrame(o.frame)
	recognize := photoViewerOCRFn
	run := func() {
		defer release()
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case photoOCRSlot <- struct{}{}:
		}
		defer func() { <-photoOCRSlot }()
		if ctx.Err() != nil {
			return
		}
		scanCtx, done := context.WithTimeout(ctx, 30*time.Second)
		defer done()
		scan, err := recognize(scanCtx, &frame)
		if ctx.Err() != nil {
			return
		}
		if scanCtx.Err() != nil {
			err = scanCtx.Err()
		}
		result <- photoOCRResult{scan, err}
		wakeUI()
	}
	if online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

// Normalize once before caching. Empty or out-of-frame tokens must not become
// invisible clipboard content. Keep the backend's line breaks and spacing.
func normalizedPhotoOCR(s photoOCRScan) photoOCRScan {
	if s.Width <= 0 || s.Height <= 0 {
		return photoOCRScan{}
	}
	bounds := image.Rect(0, 0, s.Width, s.Height)
	lines := make([][]photoOCRWord, 0, len(s.Lines))
	for _, row := range s.Lines {
		var line []photoOCRWord
		for _, w := range row {
			w.Box = w.Box.Intersect(bounds)
			if !w.Box.Empty() && strings.TrimSpace(w.Text) != "" {
				line = append(line, w)
			}
		}
		if len(line) > 0 {
			lines = append(lines, line)
		}
	}
	s.Lines = lines
	return s
}

func (o *photoOCR) present(scan photoOCRScan) {
	o.status = ocrEmpty
	if len(scan.Lines) > 0 {
		o.scan = scan
		o.status = ocrReady
	}
}

// The SDL tick consumes completions and handles a backend becoming ready.
// No progress, timeout or empty-result dialog can steal a later modal.
func (v *photoViewer) pollOCR() bool {
	enabled, limit, _ := photoViewerOCRSettings()
	if !enabled || !v.ocrSessionAllowed() {
		changed := v.ocr != nil
		v.stopOCR()
		if v.ocrCache != nil {
			v.ocrCache.entries = nil
		}
		return changed
	}
	if v.lastPixels == nil || v.isVideo() || v.failed {
		changed := v.ocr != nil
		v.stopOCR()
		return changed
	}
	key := v.ocrKey()
	if v.ocrCache == nil {
		v.ocrCache = newPhotoOCRCache(key.thread)
	}
	if v.ocr != nil && (v.ocr.frame != v.lastPixels || v.ocr.key != key) {
		v.replaceOCRFrame()
	}
	fresh := v.ocr == nil
	if fresh {
		v.ocr = &photoOCR{key: key, frame: v.lastPixels}
		photoViewerOCRPrepare()
	}
	o := v.ocr
	switch o.status {
	case ocrPreparing:
		if !photoViewerOCRAvailable() {
			return fresh
		}
		if scan, ok := v.ocrCache.lookup(key); ok {
			o.present(scan)
		} else {
			o.begin(v)
		}
		return true
	case ocrScanning:
		select {
		case r := <-o.result:
			o.cancel()
			o.cancel, o.result = nil, nil
			if r.err != nil {
				o.status = ocrFailed
				return true
			}
			scan := normalizedPhotoOCR(r.scan)
			v.ocrCache.remember(key, scan, limit)
			o.present(scan)
			return true
		default:
		}
	}
	return false
}

func (v *photoViewer) ocrReady(o *photoOCR) bool {
	if o == nil || o != v.ocr || o.status != ocrReady || o.frame != v.lastPixels {
		return false
	}
	enabled, _, _ := photoViewerOCRSettings()
	return enabled && photoViewerOCRAvailable() && v.canReadOCR() && o.key == v.ocrKey()
}

func (v *photoViewer) ocrAction() (viewerAction, bool) {
	enabled, _, _ := photoViewerOCRSettings()
	if !enabled || v == nil || v.sample >= 0 || v.isVideo() || v.failed || !photoViewerOCRAvailable() {
		return viewerAction{}, false
	}
	ready := v.ocrReady(v.ocr)
	return viewerAction{id: "ocr", icon: "ScanText_24_Line", tooltip: "Trích xuất văn bản", group: 1,
		disabled: !ready, on: ready && v.ocr.dim}, true
}

func (v *photoViewer) runOCR() {
	if v.ocrReady(v.ocr) {
		v.ocr.dim = !v.ocr.dim
		v.captionExpanded = false
		v.captionScroll = 0
	}
}
