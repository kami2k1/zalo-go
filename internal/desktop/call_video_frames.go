package desktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
)

// SDL_PIXELFORMAT_IYUV, contiguous 8-bit Y, U, V planes with 4:2:0 chroma.
const iyuv uint32 = 'I' | 'Y'<<8 | 'U'<<16 | 'V'<<24

func (l videoLayout) size() int {
	if l == clipLayout {
		return videoBytes
	}
	if l.format != iyuv || l.w < 2 || l.h < 2 || l.w > 1920 || l.h > 1080 || l.w%2 != 0 || l.h%2 != 0 {
		return 0
	}
	return l.w * l.h * 3 / 2
}

// Keep the original desktop raster up to the sender's 1080p limit. Do
// not enlarge smaller streams (in particular a 640x480 camera). Framing
// is local to the FFmpeg pipe; RTP stays H.264 Annex B in both directions.
func callVideoDecoderArgs() []string {
	const filter = "scale=w='min(iw,1920)':h='min(ih,1080)':force_original_aspect_ratio=decrease:force_divisible_by=2:out_range=tv:out_color_matrix=bt601,setsar=1"
	return h264OutputArgs(filter, "yuv420p", "yuv4mpegpipe")
}

var errCallVideoLayout = errors.New("unexpected call video frame format")

func readCallLayout(r *bufio.Reader) (videoLayout, error) {
	line, err := r.ReadSlice('\n')
	if err != nil {
		return videoLayout{}, err
	}
	l := videoLayout{format: iyuv}
	fields := strings.Fields(string(line))
	if len(fields) < 4 || fields[0] != "YUV4MPEG2" {
		return videoLayout{}, errCallVideoLayout
	}
	var foundC bool
	for _, f := range fields[1:] {
		switch f[0] {
		case 'W', 'H':
			n, e := strconv.Atoi(f[1:])
			if e != nil || n <= 0 {
				return videoLayout{}, errCallVideoLayout
			}
			if f[0] == 'W' && l.w == 0 {
				l.w = n
			} else if f[0] == 'H' && l.h == 0 {
				l.h = n
			} else {
				return videoLayout{}, errCallVideoLayout
			}
		case 'C':
			switch f {
			case "C420", "C420jpeg", "C420mpeg2", "C420paldv":
			default:
				return videoLayout{}, errCallVideoLayout
			}
			if foundC {
				return videoLayout{}, errCallVideoLayout
			}
			foundC = true
		}
	}
	if !foundC || l.size() == 0 {
		return videoLayout{}, errCallVideoLayout
	}
	return l, nil
}

func (v *videoSurface) readCallFrames(ctx context.Context, source io.Reader, observe func(surfaceFrame)) error {
	r := bufio.NewReaderSize(source, 1024)
	layout, err := readCallLayout(r)
	if err != nil {
		return err
	}
	n := layout.size()
	var discard []byte
	if v == nil {
		discard = make([]byte, n)
	}
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := r.ReadSlice('\n')
		if err == io.EOF && len(line) == 0 && count > 0 {
			return nil
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(line, []byte("FRAME\n")) && !bytes.HasPrefix(line, []byte("FRAME ")) {
			return errCallVideoLayout
		}
		pixels := discard
		if v != nil {
			pixels = v.buffer(n)
		}
		if _, err := io.ReadFull(r, pixels); err != nil {
			v.recycle(pixels)
			return err
		}
		if err := ctx.Err(); err != nil {
			v.recycle(pixels)
			return err
		}
		frame := surfaceFrame{layout, pixels}
		if observe != nil {
			observe(frame)
		}
		if v != nil {
			v.publish(frame)
		}
	}
}

// The FFmpeg pipe is normalized to limited-range BT.601 so the main
// IYUV texture and PiP use the same black and white levels. The JPEG
// conversion in image/color expects full-range input.
func callPreviewRGB(y, u, v byte) (byte, byte, byte) {
	lum := 298*(int(y)-16) + 128
	cb, cr := int(u)-128, int(v)-128
	return byte(min(255, max(0, (lum+409*cr)>>8))),
		byte(min(255, max(0, (lum-100*cb-208*cr)>>8))),
		byte(min(255, max(0, (lum+516*cb)>>8)))
}

// Convert only the small PiP preview on the decoder goroutine. SDL uploads
// the original YUV planes, avoiding a second full-size RGBA frame per tick.
func (b *mediaBridge) updateCallPreview(frame surfaceFrame) {
	if b == nil || frame.layout.format != iyuv || len(frame.pixels) == 0 || len(frame.pixels) != frame.layout.size() {
		return
	}
	const pw, ph = pipPreviewWidth, pipPreviewHeight
	b.previewMu.Lock()
	tmp := b.spareRemotePreview
	b.spareRemotePreview = nil
	b.previewMu.Unlock()
	if len(tmp) != pw*ph*4 {
		tmp = make([]byte, pw*ph*4)
	}
	w, h := frame.layout.w, frame.layout.h
	dw, dh := max(1, min(pw, ph*w/h)), max(1, min(ph, pw*h/w))
	ox, oy := (pw-dw)/2, (ph-dh)/2
	if dw != pw || dh != ph {
		clear(tmp)
		for i := 3; i < len(tmp); i += 4 {
			tmp[i] = 255
		}
	}
	yEnd := w * h
	pixels := frame.pixels
	for dy := 0; dy < dh; dy++ {
		y := (2*dy + 1) * h / (2 * dh)
		for dx := 0; dx < dw; dx++ {
			x := (2*dx + 1) * w / (2 * dw)
			uv := yEnd + (y/2)*(w/2) + x/2
			r, g, bl := callPreviewRGB(pixels[y*w+x], pixels[uv], pixels[uv+yEnd/4])
			idx := ((dy+oy)*pw + dx + ox) * 4
			tmp[idx], tmp[idx+1], tmp[idx+2], tmp[idx+3] = r, g, bl, 255
		}
	}
	b.previewMu.Lock()
	b.spareRemotePreview, b.remotePreviewPix = b.remotePreviewPix, tmp
	b.remotePreviewW, b.remotePreviewH = pw, ph
	b.remotePreviewGen++
	b.previewMu.Unlock()
}
