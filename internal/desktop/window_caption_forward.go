package desktop

func forwardDialogBounds(viewW, viewH int) (x, y, w, h int) {
	w, h = min(520, max(274, viewW-30)), min(656, max(324, viewH-28))
	return (viewW - w) / 2, (viewH - h) / 2, w, h
}

// A short window paints the forward dialog over part of its caption. Let
// only that intersection take precedence over the native title bar.
func forwardCaptionOverlap(d *deskSheet, viewW, viewH int) rect {
	if d == nil {
		return rect{}
	}
	if _, ok := d.panel.(*forwardDialog); !ok {
		return rect{}
	}
	x, y, w, h := forwardDialogBounds(viewW, viewH)
	if y >= titleH {
		return rect{}
	}
	return rr(x, y, w, min(h, titleH-y))
}
