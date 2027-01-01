// Package photo decodes local image placeholders and applies display orientation.
package photo

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/draw"
	"image/jpeg"
	"strings"
	"sync"
)

// previewThumb holds a one-byte profile, the four big-endian JPEG frame
// dimension bytes (height first), and the complete scan from SOS through EOI.
// PC generates 24px placeholders. Allow some room for mobile encoders.
const (
	MaxEmbeddedChars     = 400
	embeddedPhotoMaxSide = 64
	embeddedPhotoSOS     = "\xff\xda\x00\x0c\x03\x01\x00\x02\x11\x03\x11\x00\x3f\x00"
)

type embeddedPhotoHeader struct {
	prefix []byte
	sizeAt int
}

var embeddedPhotoHeaders = sync.OnceValue(func() [4]embeddedPhotoHeader {
	return [4]embeddedPhotoHeader{
		1: makeEmbeddedPhotoHeader(1, 69),
		2: makeEmbeddedPhotoHeader(2, 69),
		3: makeEmbeddedPhotoHeader(3, 36),
	}
})

// Use the standard encoder's baseline JPEG tables. Profile 2 has its own
// quantizers and a restart interval of two MCUs. Profile 3 uses 4:4:4.
func makeEmbeddedPhotoHeader(version, quality int) embeddedPhotoHeader {
	var out bytes.Buffer
	if jpeg.Encode(&out, image.NewRGBA(image.Rect(0, 0, 1, 1)), &jpeg.Options{Quality: quality}) != nil {
		return embeddedPhotoHeader{}
	}
	data := out.Bytes()
	sizeAt := 0
	haveQuant := false
	for pos := 2; pos+4 <= len(data) && data[pos] == 0xff; {
		end := pos + 2 + int(binary.BigEndian.Uint16(data[pos+2:]))
		if end < pos+4 || end > len(data) {
			break
		}
		body := data[pos+4 : end]
		switch data[pos+1] {
		case 0xdb: // Two 8-bit quantization tables in zigzag order.
			if len(body) != 130 || body[0] != 0 || body[65] != 1 {
				return embeddedPhotoHeader{}
			}
			haveQuant = true
			if version == 2 {
				copy(body[1:65], []byte{
					9, 9, 9, 9, 9, 9, 16, 9,
					9, 16, 22, 16, 16, 16, 22, 30,
					22, 22, 22, 22, 30, 38, 30, 30,
					30, 30, 30, 38, 46, 38, 38, 38,
					38, 38, 38, 46, 46, 46, 46, 46,
					46, 46, 46, 55, 55, 55, 55, 55,
					55, 64, 64, 64, 64, 64, 72, 72,
					72, 72, 72, 72, 72, 72, 72, 72,
				})
				for i := 66; i < len(body); i++ {
					body[i] = 75
				}
				copy(body[66:], []byte{11, 12, 12, 18, 17, 18, 31, 17, 17, 31, 75, 51, 42, 51})
			}
		case 0xc0: // Baseline frame.
			if len(body) != 15 || body[0] != 8 || body[5] != 3 || body[7] != 0x22 {
				return embeddedPhotoHeader{}
			}
			sizeAt = pos + 5
			if version == 3 {
				body[7] = 0x11
			}
		case 0xda:
			if sizeAt == 0 || !haveQuant || string(data[pos:end]) != embeddedPhotoSOS {
				return embeddedPhotoHeader{}
			}
			prefix := data[:pos]
			if version == 2 {
				prefix = append(prefix, 0xff, 0xdd, 0, 4, 0, 2)
			}
			return embeddedPhotoHeader{prefix: prefix, sizeAt: sizeAt}
		}
		pos = end
	}
	return embeddedPhotoHeader{}
}

// DecodeEmbedded never resolves a URL or accesses a file. A malformed
// placeholder leaves the normal photo loader in charge of displaying the image.
func DecodeEmbedded(raw string) *image.NRGBA {
	if len(raw) == 0 || len(raw) > MaxEmbeddedChars || strings.ContainsAny(raw, "\r\n") {
		return nil
	}
	enc := base64.StdEncoding
	if len(raw)%4 != 0 {
		enc = base64.RawStdEncoding
	}
	payload, err := enc.Strict().DecodeString(raw)
	if err != nil || len(payload) <= 5+len(embeddedPhotoSOS)+2 || payload[0] < 1 || payload[0] > 3 {
		return nil
	}
	h := int(binary.BigEndian.Uint16(payload[1:3]))
	w := int(binary.BigEndian.Uint16(payload[3:5]))
	if w == 0 || h == 0 || w > embeddedPhotoMaxSide || h > embeddedPhotoMaxSide {
		return nil
	}
	scan := payload[5:]
	if string(scan[:len(embeddedPhotoSOS)]) != embeddedPhotoSOS || !bytes.HasSuffix(scan, []byte{0xff, 0xd9}) {
		return nil
	}
	// Reject a second frame, table or early end marker in the supplied scan.
	// Only byte stuffing and profile 2's ordered restart markers are valid.
	restarts := 0
	for i := len(embeddedPhotoSOS); i < len(scan)-2; i++ {
		if scan[i] != 0xff {
			continue
		}
		i++
		if scan[i] == 0 {
			continue
		}
		if payload[0] != 2 || scan[i] != 0xd0+byte(restarts%8) {
			return nil
		}
		restarts++
	}
	if payload[0] == 2 && restarts != (((w+15)/16)*((h+15)/16)-1)/2 {
		return nil
	}
	header := embeddedPhotoHeaders()[payload[0]]
	if len(header.prefix) == 0 {
		return nil
	}
	buf := make([]byte, len(header.prefix)+len(scan))
	copy(buf, header.prefix)
	copy(buf[header.sizeAt:], payload[1:5])
	copy(buf[len(header.prefix):], scan)
	img, err := jpeg.Decode(bytes.NewReader(buf))
	if err != nil || img.Bounds() != image.Rect(0, 0, w, h) {
		return nil
	}
	dst := image.NewNRGBA(img.Bounds())
	draw.Draw(dst, dst.Bounds(), img, image.Point{}, draw.Src)
	return dst
}
