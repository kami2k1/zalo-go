package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os/exec"
	"strings"
	"time"
)

type photoOCR struct {
	owner  *network
	cancel context.CancelFunc
	result <-chan photoOCRResult
}

type photoOCRResult struct {
	text string
	err  error
}

var photoViewerOCRFn = recognizePhotoText

// Send only this frame to a local process. Encoding and the potentially slow
// process must not block the SDL event loop or leave a temporary image.
func recognizePhotoText(ctx context.Context, im *image.NRGBA) (string, error) {
	exe, err := exec.LookPath("tesseract")
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		return "", err
	}
	data := buf.Bytes()
	defer clear(data)
	cmd := exec.CommandContext(ctx, exe, "stdin", "stdout", "-l", "vie+eng")
	hideExecWindow(cmd)
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	defer clear(out)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), err
}

func (v *photoViewer) stopOCR() {
	if v.ocr != nil {
		v.ocr.cancel()
		v.ocr = nil
	}
}

func (v *photoViewer) runOCR() {
	if v == nil || v.ocr != nil || v.isVideo() || v.failed || v.lastPixels == nil || screenLock.open() {
		return
	}
	if v.isBlockSharing() {
		notice("Cuộc trò chuyện này đang bật chặn chia sẻ")
		return
	}
	parent := context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	result := make(chan photoOCRResult, 1)
	v.ocr = &photoOCR{owner: online, cancel: cancel, result: result}
	// The UI wipes its pixels on close and mutates GIF frames during playback.
	// The worker owns a snapshot, never a viewer, renderer or live texture.
	frame := *v.lastPixels
	frame.Pix = bytes.Clone(frame.Pix)
	recognize := photoViewerOCRFn
	run := func() {
		defer cancel()
		defer clear(frame.Pix)
		text, err := recognize(ctx, &frame)
		if ctx.Err() != nil {
			text, err = "", ctx.Err()
		}
		result <- photoOCRResult{text: text, err: err}
		wakeUI()
	}
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

// Only the initiating viewer can consume this result. Recheck access when the
// worker completes and never replace an unrelated confirmation dialog.
func (v *photoViewer) pollOCR() bool {
	if v.ocr == nil {
		return false
	}
	if v.ocr.owner != online || screenLock.open() || v.failed || v.message.Recalled || v.message.DeletedForMe ||
		v.message.Expire(viewerNowFn().UnixMilli()) || v.isBlockSharing() ||
		(online != nil && (online.closed.Load() || online.ctx != nil && online.ctx.Err() != nil || !chatAccess(v.threadID()))) {
		v.stopOCR()
		return true
	}
	select {
	case r := <-v.ocr.result:
		v.stopOCR()
		show := func() {
			if modalTitle != "" || sheet != nil || len(menuItems) > 0 {
				return
			}
			text := strings.TrimSpace(r.text)
			const title = "Trích xuất văn bản (OCR)"
			switch {
			case errors.Is(r.err, context.Canceled):
				return
			case errors.Is(r.err, context.DeadlineExceeded):
				confirm(title, "Hết thời gian nhận dạng văn bản. Vui lòng thử lại.", nil)
			case r.err != nil:
				confirm(title, "Không thể nhận dạng văn bản. Kiểm tra Tesseract và dữ liệu ngôn ngữ tiếng Việt, tiếng Anh.", nil)
			case text == "":
				confirm(title, "Không phát hiện văn bản trong hình ảnh này.", nil)
			default:
				confirm(title, text, func() { copyText(text) })
			}
		}
		if photoViewerDetached() {
			withPTVSubSheet(show)
		} else {
			show()
		}
		return true
	default:
		return false
	}
}
