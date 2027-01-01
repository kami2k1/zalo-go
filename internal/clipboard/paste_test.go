package clipboard

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func makeTestDIB(headerSize, w, h, bits int, compression uint32, pixels [][]color.NRGBA) []byte {
	le := binary.LittleEndian
	absH := h
	if absH < 0 {
		absH = -absH
	}
	offset := headerSize
	if compression == 3 && headerSize == 40 {
		offset += 12
	}
	stride := ((w*bits + 31) / 32) * 4
	buf := make([]byte, offset+stride*absH)
	le.PutUint32(buf[0:], uint32(headerSize))
	le.PutUint32(buf[4:], uint32(int32(w)))
	le.PutUint32(buf[8:], uint32(int32(h)))
	le.PutUint16(buf[12:], 1)
	le.PutUint16(buf[14:], uint16(bits))
	le.PutUint32(buf[16:], compression)
	if compression == 3 {
		le.PutUint32(buf[40:], 0xff0000)
		le.PutUint32(buf[44:], 0x00ff00)
		le.PutUint32(buf[48:], 0x0000ff)
	}
	bottomUp := h > 0
	for y := 0; y < absH && y < len(pixels); y++ {
		sy := y
		if bottomUp {
			sy = absH - 1 - y
		}
		row := buf[offset+sy*stride:]
		for x := 0; x < w && x < len(pixels[y]); x++ {
			c := pixels[y][x]
			at := x * (bits / 8)
			row[at] = c.B
			row[at+1] = c.G
			row[at+2] = c.R
			if bits == 32 {
				row[at+3] = c.A
			}
		}
	}
	return buf
}

func makeTestPNG(t *testing.T, pixels [][]color.NRGBA) []byte {
	t.Helper()
	h := len(pixels)
	w := len(pixels[0])
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetNRGBA(x, y, pixels[y][x])
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, im); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestPasteDecodeDIBValidLayouts(t *testing.T) {
	grid := [][]color.NRGBA{
		{{R: 250, G: 10, B: 20, A: 255}, {R: 30, G: 220, B: 40, A: 255}, {R: 50, G: 60, B: 210, A: 255}},
		{{R: 12, G: 34, B: 56, A: 255}, {R: 78, G: 90, B: 123, A: 255}, {R: 200, G: 180, B: 160, A: 255}},
	}
	cases := []struct {
		name        string
		headerSize  int
		h           int
		bits        int
		compression uint32
	}{
		{"24bit-bottom-up-padded-stride", 40, 2, 24, 0},
		{"32bit-top-down", 40, -2, 32, 0},
		{"32bit-bitfields-v1", 40, 2, 32, 3},
		{"32bit-bitfields-v5", 124, -2, 32, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := makeTestDIB(tc.headerSize, 3, tc.h, tc.bits, tc.compression, grid)
			im := decodeDIB(raw)
			if im == nil {
				t.Fatalf("expected decoded image for %s", tc.name)
			}
			if im.Bounds().Dx() != 3 || im.Bounds().Dy() != 2 {
				t.Fatalf("unexpected bounds %v", im.Bounds())
			}
			for y := 0; y < 2; y++ {
				for x := 0; x < 3; x++ {
					got := im.NRGBAAt(x, y)
					want := grid[y][x]
					if got != want {
						t.Fatalf("pixel (%d,%d) got %+v, want %+v", x, y, got, want)
					}
				}
			}
		})
	}
}

func TestPasteDecodeDIBMalformedAndOversized(t *testing.T) {
	le := binary.LittleEndian
	base := func() []byte {
		return makeTestDIB(40, 2, 2, 32, 0, [][]color.NRGBA{
			{{R: 1, G: 2, B: 3, A: 255}, {R: 4, G: 5, B: 6, A: 255}},
			{{R: 7, G: 8, B: 9, A: 255}, {R: 10, G: 11, B: 12, A: 255}},
		})
	}
	cases := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"short-header", make([]byte, 39)},
		{"bad-header-size", func() []byte { b := base(); le.PutUint32(b[0:], 64); return b }()},
		{"header-larger-than-buffer", func() []byte { b := make([]byte, 60); le.PutUint32(b[0:], 124); return b }()},
		{"bad-planes", func() []byte { b := base(); le.PutUint16(b[12:], 2); return b }()},
		{"zero-width", func() []byte { b := base(); le.PutUint32(b[4:], 0); return b }()},
		{"negative-width", func() []byte { b := base(); le.PutUint32(b[4:], ^uint32(1)); return b }()},
		{"min-int32-height", func() []byte { b := base(); le.PutUint32(b[8:], uint32(1<<31)); return b }()},
		{"width-over-8192", func() []byte { b := base(); le.PutUint32(b[4:], 8193); return b }()},
		{"height-over-8192", func() []byte { b := base(); le.PutUint32(b[8:], 8193); return b }()},
		{"pixels-over-24m", func() []byte { b := base(); le.PutUint32(b[4:], 5000); le.PutUint32(b[8:], 5000); return b }()},
		{"unsupported-bpp-8", func() []byte { b := base(); le.PutUint16(b[14:], 8); return b }()},
		{"unsupported-bpp-16", func() []byte { b := base(); le.PutUint16(b[14:], 16); return b }()},
		{"bad-compression", func() []byte { b := base(); le.PutUint32(b[16:], 1); return b }()},
		{"bitfields-24bit-rejected", func() []byte {
			b := makeTestDIB(40, 2, 2, 24, 3, nil)
			return b
		}()},
		{"bitfields-bad-mask", func() []byte {
			b := makeTestDIB(40, 2, 2, 32, 3, nil)
			le.PutUint32(b[40:], 0x00ff00)
			return b
		}()},
		{"nonzero-color-table", func() []byte { b := base(); le.PutUint32(b[32:], 4); return b }()},
		{"truncated-pixels", func() []byte { b := base(); return b[:len(b)-1] }()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if im := decodeDIB(tc.data); im != nil {
				t.Fatalf("expected nil for malformed DIB %s, got %dx%d", tc.name, im.Bounds().Dx(), im.Bounds().Dy())
			}
		})
	}
}

type fakeClipboardEntry struct {
	size     uintptr
	data     []byte
	lockFail bool
	locks    int
	unlocks  int
	active   int
}

type fakeGlobalMem struct {
	entries map[uintptr]*fakeClipboardEntry
}

func (f *fakeGlobalMem) api() globalMem {
	return globalMem{
		size: func(h uintptr) uintptr {
			if e := f.entries[h]; e != nil {
				if e.size > 0 {
					return e.size
				}
				return uintptr(len(e.data))
			}
			return 0
		},
		lock: func(h uintptr) uintptr {
			e := f.entries[h]
			if e == nil || e.lockFail {
				return 0
			}
			e.locks++
			e.active++
			return h
		},
		unlock: func(h uintptr) {
			if e := f.entries[h]; e != nil {
				e.unlocks++
				e.active--
			}
		},
		copy: func(dst []byte, src uintptr) {
			if e := f.entries[src]; e != nil {
				copy(dst, e.data)
			}
		},
	}
}

func TestPasteClipboardImagePNGAndDIBLifecycle(t *testing.T) {
	const pngFmt uintptr = 0xc001
	grid := [][]color.NRGBA{
		{{R: 17, G: 128, B: 240, A: 255}, {R: 99, G: 44, B: 11, A: 255}},
	}
	validPNG := makeTestPNG(t, grid)
	validDIB := makeTestDIB(40, 2, 1, 32, 0, grid)

	t.Run("valid-png-locks-and-unlocks", func(t *testing.T) {
		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{
			101: {data: validPNG},
		}}
		im, err := readClipboardImages(pngFmt, func(f uintptr) uintptr {
			if f == pngFmt {
				return 101
			}
			return 0
		}, fg.api(), maxClipboardImageBytes)
		if err != nil || im == nil {
			t.Fatalf("expected valid PNG, got im=%v err=%v", im, err)
		}
		if im.NRGBAAt(0, 0) != grid[0][0] || im.NRGBAAt(1, 0) != grid[0][1] {
			t.Fatalf("decoded PNG pixels mismatch: %+v %+v", im.NRGBAAt(0, 0), im.NRGBAAt(1, 0))
		}
		e := fg.entries[101]
		if e.locks != 1 || e.unlocks != 1 || e.active != 0 {
			t.Fatalf("unbalanced lock/unlock: %+v", e)
		}
	})

	t.Run("corrupt-png-falls-back-to-valid-dib", func(t *testing.T) {
		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{
			201: {data: []byte("not-a-valid-png")},
			202: {data: validDIB},
		}}
		im, err := readClipboardImages(pngFmt, func(f uintptr) uintptr {
			switch f {
			case pngFmt:
				return 201
			case 8:
				return 202
			default:
				return 0
			}
		}, fg.api(), maxClipboardImageBytes)
		if err != nil || im == nil {
			t.Fatalf("expected DIB fallback, got im=%v err=%v", im, err)
		}
		if im.NRGBAAt(0, 0) != grid[0][0] {
			t.Fatalf("decoded DIB pixel mismatch: %+v", im.NRGBAAt(0, 0))
		}
		for id, e := range fg.entries {
			if e.locks != 1 || e.unlocks != 1 || e.active != 0 {
				t.Fatalf("handle %d unbalanced lock/unlock: %+v", id, e)
			}
		}
	})

	t.Run("oversized-rejected-without-locking", func(t *testing.T) {
		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{
			301: {size: maxClipboardImageBytes + 1},
		}}
		im, err := readClipboardImages(pngFmt, func(f uintptr) uintptr {
			if f == 8 {
				return 301
			}
			return 0
		}, fg.api(), maxClipboardImageBytes)
		if err == nil || im != nil {
			t.Fatalf("expected oversized error, got im=%v err=%v", im, err)
		}
		e := fg.entries[301]
		if e.locks != 0 || e.unlocks != 0 || e.active != 0 {
			t.Fatalf("oversized handle should not be locked: %+v", e)
		}
	})

	t.Run("lock-failure-does-not-unlock", func(t *testing.T) {
		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{
			401: {data: validPNG, lockFail: true},
		}}
		im, err := readClipboardImages(pngFmt, func(f uintptr) uintptr {
			if f == pngFmt {
				return 401
			}
			return 0
		}, fg.api(), maxClipboardImageBytes)
		if err == nil || im != nil {
			t.Fatalf("expected lock error, got im=%v err=%v", im, err)
		}
		if fg.entries[401].unlocks != 0 {
			t.Fatalf("unlock called after lock failure: %+v", fg.entries[401])
		}
	})

	t.Run("malformed-png-returns-error-and-unlocks", func(t *testing.T) {
		// Craft a PNG header claiming oversized 9000x9000 dimensions.
		badPNG := make([]byte, len(validPNG))
		copy(badPNG, validPNG)
		binary.BigEndian.PutUint32(badPNG[16:20], 9000)
		binary.BigEndian.PutUint32(badPNG[20:24], 9000)

		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{
			501: {data: badPNG},
		}}
		im, err := readClipboardImages(pngFmt, func(f uintptr) uintptr {
			if f == pngFmt {
				return 501
			}
			return 0
		}, fg.api(), maxClipboardImageBytes)
		if err == nil || im != nil {
			t.Fatalf("expected error for oversized PNG header, got im=%v err=%v", im, err)
		}
		e := fg.entries[501]
		if e.locks != 1 || e.unlocks != 1 || e.active != 0 {
			t.Fatalf("unbalanced lock/unlock on malformed PNG: %+v", e)
		}
	})

	t.Run("empty-clipboard-no-error", func(t *testing.T) {
		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{}}
		im, err := readClipboardImages(pngFmt, func(uintptr) uintptr { return 0 }, fg.api(), maxClipboardImageBytes)
		if err != nil || im != nil {
			t.Fatalf("expected nil, nil on empty clipboard, got im=%v err=%v", im, err)
		}
	})

	t.Run("unlock-runs-even-on-copy-panic", func(t *testing.T) {
		unlocked := false
		mem := globalMem{
			size:   func(uintptr) uintptr { return 8 },
			lock:   func(uintptr) uintptr { return 1 },
			unlock: func(uintptr) { unlocked = true },
			copy:   func([]byte, uintptr) { panic("simulated copy failure") },
		}
		func() {
			defer func() { _ = recover() }()
			_, _ = mem.read(1, maxClipboardImageBytes)
		}()
		if !unlocked {
			t.Fatal("GlobalUnlock did not run on panic")
		}
	})

	t.Run("max-size-overflow-guard", func(t *testing.T) {
		fg := &fakeGlobalMem{entries: map[uintptr]*fakeClipboardEntry{
			601: {size: math.MaxUint32},
		}}
		_, err := fg.api().read(601, maxClipboardImageBytes)
		if err == nil {
			t.Fatal("expected error for huge size")
		}
		if fg.entries[601].locks != 0 {
			t.Fatal("huge size should not lock")
		}
	})
}
