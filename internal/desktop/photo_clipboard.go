package desktop

import (
	"context"
	"image"
	"net/http"
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	photocodec "zalo-go/internal/photo"
)

// PC hDWK accepts the original photo or a saved copy. A path or signed
// URL in the text clipboard would expose the link instead of the image.
const copyPhotoDimension = 8000

type photoCopyRequest struct {
	owner      *network
	view       *photoViewer
	entry      photoEntry
	thread     model.ID
	cancel     context.CancelFunc
	waitViewer bool
}

// Only the SDL thread starts or commits clipboard operations.
var pendingPhotoCopy *photoCopyRequest

func cancelPhotoCopy() {
	if pendingPhotoCopy != nil && pendingPhotoCopy.cancel != nil {
		pendingPhotoCopy.cancel()
	}
	pendingPhotoCopy = nil
}

func albumPhotoAtMenu(m inbox.Message, c inbox.Card, x, y int) (photoEntry, bool) {
	h, ok := cardHitAt(x, y)
	if !ok || h.action != "album_photo" || h.index < 0 || h.index >= len(c.Items) ||
		m.ID == "" || h.parentMsg.ID != m.ID || h.parentMsg.ClientID != m.ClientID || !sameViewerThread(h.parentMsg.ThreadID, m.ThreadID) {
		return photoEntry{}, false
	}
	return buildPhotoEntryFromCard(m, c, h.index)
}

func nativePhotoPixels(link string, orientation uint8) *image.NRGBA {
	if previews == nil || !mediaURL(link) {
		return nil
	}
	source := textures
	if activePaintSub != nil {
		source = mainTexturesRef
	}
	if tx := source[previews.key(link)]; tx != nil && tx.nativeStill && tx.photoOrientation == orientation {
		return tx.srcNRGBA
	}
	return nil
}

func (r *photoCopyRequest) allowed() bool {
	if screenLock.open() || r.owner != online || r.view != nil && (viewer != r.view || r.view.isBlockSharing()) ||
		online != nil && (online.closed.Load() || online.ctx != nil && online.ctx.Err() != nil) {
		return false
	}
	m := r.entry.message
	if r.thread != "" {
		if !chatAccess(r.thread) || blockSharingActive(r.thread) ||
			m.ThreadID != "" && model.ID(m.ThreadID) != r.thread && blockSharingActive(model.ID(m.ThreadID)) {
			return false
		}
		if m.ThreadID == "" {
			m.ThreadID = r.thread.String()
		}
		slot := conversationSlotForMessage(m)
		if slot < 0 || groups.rows[slot].Removed || groups.rows[slot].Left {
			return false
		}
		if groups.store != nil && m.ID != "" {
			one := (selectedMediaFile{source: m, itemID: r.entry.itemID}).changeTargets()
			groups.store.ApplyChanges(slot, one)
			if slices.ContainsFunc(one, unavailableDownload) {
				return false
			}
			m = one[0]
		}
	}
	return !m.Recalled && !m.DeletedForMe && !m.Expired && !m.Transient && !m.Expire(viewerNowFn().UnixMilli())
}

func (r *photoCopyRequest) finish(im *image.NRGBA) bool {
	if pendingPhotoCopy != r {
		return false
	}
	cancelPhotoCopy()
	if !r.allowed() {
		return false
	}
	copyPixels := copyNRGBAToOSClipboard
	if viewerCopyPixelsFn != nil {
		copyPixels = viewerCopyPixelsFn
	}
	if im == nil || im.Rect.Empty() || max(im.Rect.Dx(), im.Rect.Dy()) > copyPhotoDimension || copyPixels(im) != nil {
		notice("Không thể sao chép hình ảnh")
		return false
	}
	notice("Đã sao chép hình ảnh")
	return true
}

func (v *photoViewer) finishWaitingCopy() {
	r := pendingPhotoCopy
	if r == nil || r.view != v || !r.waitViewer || v.loadingPhoto() {
		return
	}
	if !v.entry.sameSelection(r.entry) {
		cancelPhotoCopy()
		return
	}
	r.finish(v.lastPixels)
}

// Reuse native pixels if available. A reduced timeline tile is never a
// substitute for the full source, even when the two share the same URL.
func copyPhotoEntry(e photoEntry, v *photoViewer) bool {
	cancelPhotoCopy()
	r := &photoCopyRequest{owner: online, view: v, entry: e}
	m := e.message
	if i := conversationSlotForMessage(m); i >= 0 {
		r.thread = groups.rows[i].ID
	} else if m.ThreadID != "" {
		return false
	}
	if e.isVideo() || !r.allowed() {
		return false
	}
	if m.Image <= 0 && (v == nil || v.sample < 0) {
		c := m.Card()
		if c.Type == inbox.MsgTypePhotoGroup && e.itemIndex >= 0 && e.itemIndex < len(c.Items) {
			c = c.Items[e.itemIndex]
		}
		if max(c.Width, c.Height) > copyPhotoDimension || !mediaURL(e.downloadURL(true)) {
			notice("Không thể sao chép hình ảnh")
			return false
		}
	}
	if copyImageToClipboardFn != nil && v == nil {
		if copyImageToClipboardFn(m) {
			notice("Đã sao chép hình ảnh")
			return true
		}
		notice("Không thể sao chép hình ảnh")
		return false
	}
	pendingPhotoCopy = r
	if m.Image > 0 && online == nil {
		data, _ := files.ReadFile("assets/" + pic(m.Image-1))
		return r.finish(decodeViewerImage(data))
	}
	if v != nil && (v.sample >= 0 || v.entry.sameSelection(e)) {
		if v.lastPixels != nil {
			return r.finish(v.lastPixels)
		}
		if v.loadingPhoto() {
			r.waitViewer = true
			return true
		}
	}
	link := e.downloadURL(true)
	if pixels, _ := e.cachedNativePhoto(link, true); pixels != nil {
		return r.finish(pixels)
	}
	if online == nil || online.wg == nil || online.ctx == nil || !mediaURL(link) {
		return r.finish(nil)
	}
	ctx, cancel := context.WithTimeout(withSavedPhotoMessage(online.ctx, r.thread, m), viewerLoadTimeout)
	ctx = photocodec.WithOrientation(ctx, e.orientation)
	r.cancel = cancel
	client := http.DefaultClient
	online.wg.Go(func() {
		defer cancel()
		var im *image.NRGBA
		sources := []string{link, e.originalURL, e.stdURL}
		for i, raw := range sources {
			if ctx.Err() != nil {
				break
			}
			if !mediaURL(raw) {
				continue
			}
			sources[i] = photoCompatibilityURL(raw)
			if slices.Contains(sources[:i], sources[i]) {
				continue
			}
			im = fetchViewerPhoto(ctx, client, sources[i], raw != e.stdURL).pixels
			if im != nil {
				break
			}
		}
		if ctx.Err() != nil {
			im = nil
		}
		runOnSDLThread(func() {
			if im != nil {
				defer clear(im.Pix)
			}
			r.finish(im)
		})
	})
	return true
}

// Only compare full sources which have already finished loading. An
// uncached HD rendition should still get its normal fetch, and a manual
// change in viewer quality always honours the selected link.
func (e photoEntry) cachedNativePhoto(link string, automatic bool) (*image.NRGBA, string) {
	best := nativePhotoPixels(link, e.orientation)
	if best == nil || !automatic || e.isVideo() {
		return best, link
	}
	for _, other := range []string{e.stdURL, e.hdURL, e.originalURL} {
		if other == "" || other == link {
			continue
		}
		candidate := nativePhotoPixels(other, e.orientation)
		if candidate != nil && candidate.Rect.Dx()*candidate.Rect.Dy() > best.Rect.Dx()*best.Rect.Dy() {
			best, link = candidate, other
		}
	}
	return best, link
}
