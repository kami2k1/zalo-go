package desktop

import (
	"image"
	"math"
	"time"
)

const (
	viewerLoadingDelay = 400 * time.Millisecond
	viewerLoadTimeout  = 30 * time.Second
)

// MediaViewer v2 measures the image against the window, including the
// space reserved for navigation. A small image starts at its native size.
// Only an explicit zoom may enlarge it.
func viewerFitBounds() (int, int) {
	return max(1, W-160), max(1, H-viewerHeaderH-viewerFooterH-40)
}

func fitViewerImage(w, h, zoom int) (int, int) {
	aw, ah := viewerFitBounds()
	w, h = max(w, 1), max(h, 1)
	fit := min(1.0, float64(aw)/float64(w), float64(ah)/float64(h))
	scale := fit * float64(max(viewerMinZoom, zoom)) / 100
	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
}

func (v *photoViewer) loadingPhoto() bool {
	return v != nil && !v.isVideo() && (v.pending != nil || v.waitPreview != "")
}

func (v *photoViewer) loadingIndicator(now time.Time) bool {
	return v.loadingPhoto() && (v.loadStarted.IsZero() || !now.Before(v.loadStarted.Add(viewerLoadingDelay)))
}

// Paint, hover and click must share the same target. A cached chat tile
// may stay in the rail but must not cover the failed full-size request.
func (v *photoViewer) retryTarget(cw, bodyH int) image.Rectangle {
	if v == nil || v.isVideo() || v.full != nil || !v.failed || v.expired || v.loadingPhoto() ||
		online == nil || online.wg == nil || online.ctx == nil || online.ctx.Err() != nil {
		return image.Rectangle{}
	}
	cx, cy := cw/2, viewerHeaderH+bodyH/2
	return image.Rect(cx-100, cy-100, cx+100, cy+100).Intersect(image.Rect(0, viewerHeaderH, cw, viewerHeaderH+bodyH))
}

func (v *photoViewer) drawPhotoFailure(cw, bodyH int) {
	cx, cy := cw/2, viewerHeaderH+bodyH/2
	msg := v.errorMsg
	if msg == "" {
		msg = "Không mở được ảnh"
	}
	if !v.retryTarget(cw, bodyH).Empty() {
		bg := uint32(viewerHeaderBg)
		if v.hoverKind == "retry" {
			bg = viewerHoverBg
		}
		circle(cx-22, cy-22, 44, bg)
		ico("Download-bold_24_Filled", cx, cy, 24, white)
	} else {
		ico("PhotoFailed_24_Line", cx, cy, 34, viewerSubTextCol)
	}
	center(cx, cy+44, 14, trim(msg, max(20, cw-48), 14, 0), viewerSubTextCol, 0)
}
