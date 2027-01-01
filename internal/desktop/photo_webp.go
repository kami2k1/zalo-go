package desktop

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"time"
)

func isAnimatedPhotoWebP(data []byte) bool {
	return len(data) >= 30 && string(data[:4]) == "RIFF" && string(data[8:16]) == "WEBPVP8X" &&
		binary.LittleEndian.Uint32(data[16:20]) == 10 && data[20]&2 != 0
}

// A large animated photo may have a tiny first frame. Only read through
// the first complete ANMF for a grid or a chat thumbnail. Preserve the
// normal compressed preview limit and the full viewer's container limit.
func readPhotoPreviewBody(r io.Reader, size int64) ([]byte, error) {
	if size > maxViewerBytes {
		return nil, errAttachmentTooLarge
	}
	in := bufio.NewReader(r)
	header, _ := in.Peek(30)
	if !isAnimatedPhotoWebP(header) {
		return readStaticPreview(in, size, header)
	}
	total := int64(binary.LittleEndian.Uint32(header[4:8])) + 8
	if total > maxViewerBytes || total < 30 {
		return nil, errAttachmentTooLarge
	}
	var poster bytes.Buffer
	if _, err := io.CopyN(&poster, in, 30); err != nil {
		return nil, err
	}
	for left := total - 30; left >= 8; {
		var h [8]byte
		if _, err := io.ReadFull(in, h[:]); err != nil {
			return nil, err
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		n += n & 1
		left -= 8 + n
		if left < 0 || int64(poster.Len())+8+n > previewMaxBytes {
			return nil, errAttachmentTooLarge
		}
		poster.Write(h[:])
		if _, err := io.CopyN(&poster, in, n); err != nil {
			return nil, err
		}
		if string(h[:4]) == "ANMF" {
			out := poster.Bytes()
			binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
			return out, nil
		}
	}
	return nil, errors.New("animated photo has no frame")
}

func photoWebPPoster(data []byte) *image.NRGBA {
	if !isAnimatedPhotoWebP(data) {
		return nil
	}
	a, ok := decodeWebPFrames(data, photoPosterWebP)
	if !ok || len(a.frames) == 0 {
		return nil
	}
	return a.frames[0].img
}

// Reuse the viewer's existing pause, zoom, visibility and timing controls.
// Very long animations fall back to a poster instead of looping a prefix.
func loadViewerWebP(data []byte) photoResult {
	anim, ok := decodeWebPFrames(data, photoAnimationWebP)
	if !ok {
		return photoResult{pixels: photoWebPPoster(data)}
	}
	if len(anim.frames) == 1 {
		return photoResult{pixels: anim.frames[0].img}
	}
	player := &gifPlayer{webp: anim, frame: -1, canvas: image.NewNRGBA(image.Rect(0, 0, anim.w, anim.h))}
	player.advance(time.Now())
	player.decodedBytes = player.computeBytes()
	return photoResult{pixels: player.canvas, animation: player}
}

func (a *gifPlayer) advanceWebP(now time.Time) bool {
	j := a.frame + 1
	if j >= len(a.webp.frames) {
		if a.webp.loopCount > 0 && a.cycles+1 >= a.webp.loopCount {
			a.ended = true
			return false
		}
		a.cycles++
		j = 0
	}
	f := a.webp.frames[j]
	copy(a.canvas.Pix, f.img.Pix)
	a.frame = j
	a.next = now.Add(f.duration)
	return true
}
