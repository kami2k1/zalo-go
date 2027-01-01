// Package clipboard reads images and file lists on explicit paste requests.
// It does not hold SDL state or retain clipboard data between requests.
package clipboard

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/png"
)

const maxClipboardImageBytes = 96 << 20

type globalMem struct {
	size   func(uintptr) uintptr
	lock   func(uintptr) uintptr
	unlock func(uintptr)
	copy   func(dst []byte, src uintptr)
}

func (m globalMem) read(h, maxSize uintptr) ([]byte, error) {
	if h == 0 {
		return nil, errors.New("empty clipboard handle")
	}
	n := m.size(h)
	if n == 0 {
		return nil, errors.New("empty clipboard data")
	}
	if maxSize == 0 || n > maxSize {
		return nil, errors.New("clipboard image exceeds size limit")
	}
	ptr := m.lock(h)
	if ptr == 0 {
		return nil, errors.New("clipboard lock failed")
	}
	defer m.unlock(h)
	buf := make([]byte, int(n))
	m.copy(buf, ptr)
	return buf, nil
}

// DecodePNG bounds dimensions before allocating the output for native PNG
// clipboard data. Preserve unassociated alpha when the decoder provides it.
func DecodePNG(data []byte) *image.NRGBA {
	if len(data) == 0 || len(data) > 16<<20 {
		return nil
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 24_000_000 {
		return nil
	}
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if n, ok := im.(*image.NRGBA); ok {
		return n
	}
	n := image.NewNRGBA(im.Bounds())
	draw.Draw(n, n.Bounds(), im, im.Bounds().Min, draw.Src)
	return n
}

func decodeClipboardImage(isPNG bool, data []byte) *image.NRGBA {
	if isPNG {
		return DecodePNG(data)
	}
	return decodeDIB(data)
}

func readClipboardImages(pngType uintptr, getData func(uintptr) uintptr, mem globalMem, maxSize uintptr) (*image.NRGBA, error) {
	sawImage := false
	var lastErr error
	for _, format := range []uintptr{pngType, 8, 17} {
		if format == 0 {
			continue
		}
		h := getData(format)
		if h == 0 {
			continue
		}
		sawImage = true
		src, err := mem.read(h, maxSize)
		if err != nil {
			lastErr = err
			continue
		}
		im := decodeClipboardImage(format == pngType, src)
		clear(src)
		if im != nil {
			return im, nil
		}
		lastErr = errors.New("invalid clipboard image")
	}
	if sawImage && lastErr != nil {
		return nil, lastErr
	}
	return nil, nil
}

// Accept only standard BGR/BGRA layouts, checking every stride before reading.
func decodeDIB(b []byte) *image.NRGBA {
	if len(b) < 40 {
		return nil
	}
	le := binary.LittleEndian
	header := int(le.Uint32(b))
	if header != 40 && header != 108 && header != 124 || header > len(b) || le.Uint16(b[12:]) != 1 {
		return nil
	}
	w, h := int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:])))
	bottomUp := h > 0
	if h < 0 {
		h = -h
	}
	if w < 1 || h < 1 || w > 8192 || h > 8192 || w*h > 24000000 {
		return nil
	}
	bits := int(le.Uint16(b[14:]))
	if bits != 24 && bits != 32 {
		return nil
	}
	mode := le.Uint32(b[16:])
	if mode != 0 && mode != 3 {
		return nil
	}
	offset := header
	if mode == 3 {
		if bits != 32 || len(b) < 52 || le.Uint32(b[40:]) != 0xff0000 || le.Uint32(b[44:]) != 0xff00 || le.Uint32(b[48:]) != 0xff {
			return nil
		}
		if header == 40 {
			offset += 12
		}
	}
	if le.Uint32(b[32:]) != 0 {
		return nil
	}
	stride := ((w*bits + 31) / 32) * 4
	if offset+stride*h > len(b) {
		return nil
	}
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := y
		if bottomUp {
			sy = h - 1 - y
		}
		row := b[offset+sy*stride:]
		for x := 0; x < w; x++ {
			from, to := x*(bits/8), y*im.Stride+x*4
			im.Pix[to], im.Pix[to+1], im.Pix[to+2], im.Pix[to+3] = row[from+2], row[from+1], row[from], 255
		}
	}
	return im
}
