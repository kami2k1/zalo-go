package photo

import (
	"context"
	"encoding/binary"
	"image"
	"image/draw"
)

// Bound both decoded image dimensions and total memory in the viewer and thumbnails.
const (
	MaxDimension = 8192
	MaxPixels    = 24_000_000
)

// Zero means that the message did not provide a rotation. Explicit zero
// degrees maps to orientation 1, which overrides the JPEG tag.
type photoOrientationKey struct{}

// WithOrientation carries a message's EXIF-style orientation to the image worker.
func WithOrientation(ctx context.Context, value uint8) context.Context {
	if value == 0 || value > 8 || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, photoOrientationKey{}, value)
}

// SuppliedOrientation returns zero when the message does not override metadata.
func SuppliedOrientation(ctx context.Context) uint8 {
	if ctx == nil {
		return 0
	}
	v, _ := ctx.Value(photoOrientationKey{}).(uint8)
	return v
}

// FileOrientation prefers a message override, then the image's own JPEG tag.
func FileOrientation(ctx context.Context, data []byte) uint8 {
	if value := SuppliedOrientation(ctx); value != 0 {
		return value
	}
	return JPEGOrientation(data)
}

// JPEGOrientation reads only JPEG headers and TIFF IFD0. Do not follow arbitrary
// directories, offsets outside the APP1 block or markers after SOS.
func JPEGOrientation(data []byte) uint8 {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 1
	}
	for i := 2; i < len(data)-3 && i < 256<<10; {
		if data[i] != 0xff {
			break
		}
		i++
		for i < len(data) && data[i] == 0xff {
			i++
		}
		if i+3 > len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xda || marker == 0xd9 || marker == 0x00 {
			break
		}
		if marker == 0x01 || marker >= 0xd0 && marker <= 0xd7 {
			continue
		}
		n := int(binary.BigEndian.Uint16(data[i:]))
		if n < 2 || n > len(data)-i {
			break
		}
		app := data[i+2 : i+n]
		i += n
		if marker != 0xe1 || len(app) < 14 || string(app[:6]) != "Exif\x00\x00" {
			continue
		}
		tiff := app[6:]
		var order binary.ByteOrder
		switch string(tiff[:2]) {
		case "II":
			order = binary.LittleEndian
		case "MM":
			order = binary.BigEndian
		default:
			continue
		}
		if order.Uint16(tiff[2:]) != 42 {
			continue
		}
		offset := order.Uint32(tiff[4:])
		if offset < 8 || offset > uint32(len(tiff)-2) {
			continue
		}
		dir := tiff[int(offset):]
		count := int(order.Uint16(dir))
		if count > (len(dir)-2)/12 {
			continue
		}
		for entry := range count {
			tag := dir[2+entry*12:]
			if order.Uint16(tag) == 0x112 && order.Uint16(tag[2:]) == 3 && order.Uint32(tag[4:]) == 1 {
				if value := order.Uint16(tag[8:]); value >= 1 && value <= 8 {
					return uint8(value)
				}
			}
		}
	}
	return 1
}

// OrientPixels applies an EXIF transform on the image worker. A JPEG is usually YCbCr, so convert
// strips directly into the final turned buffer rather than retaining a second
// full-size NRGBA. Never alter the decoded source or bytes saved to disk.
func OrientPixels(ctx context.Context, src image.Image, orientation uint8) *image.NRGBA {
	if src == nil || ctx.Err() != nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 || w > MaxDimension || h > MaxDimension || int64(w)*int64(h) > MaxPixels {
		return nil
	}
	pixels, ok := src.(*image.NRGBA)
	if orientation < 2 || orientation > 8 {
		if ok && b.Min == (image.Point{}) {
			return pixels
		}
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Rect, src, b.Min, draw.Src)
		return dst
	}
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	const strip = 16
	if !ok {
		pixels = image.NewNRGBA(image.Rect(0, 0, w, min(h, strip)))
	}
	for row := 0; row < h; row += strip {
		if ctx.Err() != nil {
			return nil
		}
		count := min(strip, h-row)
		if !ok {
			draw.Draw(pixels, image.Rect(0, 0, w, count), src, b.Min.Add(image.Pt(0, row)), draw.Src)
		}
		for j := range count {
			y := row + j
			offset := j * pixels.Stride
			if ok {
				offset = y * pixels.Stride
			}
			line := pixels.Pix[offset : offset+4*w]
			var start, step int
			switch orientation {
			case 2:
				start, step = (y+1)*w-1, -1
			case 3:
				start, step = (h-y)*w-1, -1
			case 4:
				start, step = (h-1-y)*w, 1
			case 5:
				start, step = y, h
			case 6:
				start, step = h-1-y, h
			case 7:
				start, step = w*h-1-y, -h
			case 8:
				start, step = (w-1)*h+y, -h
			}
			d := 4 * start
			for x := 0; x < len(line); x += 4 {
				copy(dst.Pix[d:d+4], line[x:x+4])
				d += 4 * step
			}
		}
	}
	return dst
}
