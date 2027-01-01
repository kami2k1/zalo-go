package desktop

import (
	"fmt"
	"path/filepath"
	"strings"
	"zalo-go/internal/filedialog"
)

func (p *forwardDialog) drawBroadcastContent(l forwardLayout) {
	r := l.preview
	left, cy := int(r.X), int(r.Y+r.H/2)
	fill(l.x+13, int(r.Y)-4, l.w-26, 1, theme.line)
	name, col := "Nội dung tin nhắn", theme.fg
	files := p.broadcast.files.items
	if len(files) > 0 {
		name, col = fmt.Sprintf("%d tệp · %s", len(files), files[0].info.Name()), theme.accent
		if p.hovered(r) {
			box(left, int(r.Y), int(r.W), int(r.H), 5, theme.hover)
		}
		ico("Chevron_Down_24_Line", int(r.X+r.W)-14, cy, 16, col)
	}
	str(left+4, cy, 14, truncateText(name, int(r.W)-32, 14, 1), col, 1)
	for i, button := range []rect{l.photo, l.file} {
		if button.W == 0 {
			continue
		}
		if p.hovered(button) && !p.busy() {
			box(int(button.X), int(button.Y), int(button.W), int(button.H), 5, theme.hover)
		}
		icon := []string{"chatbar-photo", "Attach_24_Line"}[i]
		c := theme.fg
		if p.busy() {
			c = theme.soft
		}
		ico(icon, int(button.X+button.W/2), cy, 21, c)
	}
}

func (p *forwardDialog) chooseBroadcastFiles(photo bool) {
	if p.owner != sheet || p.busy() || !p.sourceAvailable() || !p.broadcast.config.Attachments {
		return
	}
	paths, err := filedialog.ChooseFiles(photo, true)
	if err != nil {
		p.owner.status = "Không mở được hộp chọn tệp"
		return
	}
	p.addBroadcastFiles(paths, photo)
}

func (p *forwardDialog) stageBroadcastDrop(paths []string) {
	photos := true
	for _, path := range paths {
		photos = photos && isBatchImageExt(strings.ToLower(filepath.Ext(path)))
	}
	p.addBroadcastFiles(paths, photos)
}

func (p *forwardDialog) addBroadcastFiles(paths []string, photo bool) {
	if len(paths) == 0 || p.owner != sheet || p.busy() || !p.sourceAvailable() || !p.broadcast.config.Attachments {
		return
	}
	if photo {
		for _, path := range paths {
			if !isBatchImageExt(strings.ToLower(filepath.Ext(path))) {
				p.owner.status = "Hãy chọn tệp hình ảnh"
				return
			}
		}
	}
	if _, msg := p.broadcast.files.addPaths(paths, photo); msg != "" {
		p.owner.status = strings.ReplaceAll(msg, "\n", " ")
		return
	}
	p.owner.status = ""
	p.focusInput(true)
}

func (p *forwardDialog) broadcastFileMenu(r rect) {
	files := &p.broadcast.files
	if len(files.items) == 0 {
		p.focusInput(true)
		return
	}
	var b menuBuilder
	for i, f := range files.items {
		b.add("Close_24_Line", "Bỏ "+f.info.Name()+" · "+formatAttachmentSize(f.info.Size()), func() {
			if p.owner == sheet && !p.busy() && i < len(files.items) && files.items[i] == f {
				files.removeItem(i)
			}
		})
	}
	if len(files.items) > 1 {
		b.sep()
		b.addDanger("outline-trash", "Bỏ tất cả tệp", func() {
			if p.owner == sheet && !p.busy() {
				files.items = nil
			}
		})
	}
	popupStyled(int(r.X), int(r.Y+r.H), b.items)
}
