package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestDesktopFramingRejectsIncompleteFrames(t *testing.T) {
	const good = "YUV4MPEG2 W4 H2 F24:1 Ip A1:1 C420jpeg XYSCSS=420JPEG\nFRAME\n"
	for _, header := range []string{"", "FRAME\n", "YUV4MPEG2 C420 W-4 H2\n", "YUV4MPEG2 W4 H3 C420\n", "YUV4MPEG2 W1922 H2 C420\n", "YUV4MPEG2 W4 H1082 C420\n", "YUV4MPEG2 W4 W8 H2 C420\n", "YUV4MPEG2 W4 H2 C420p10\n", "YUV4MPEG2 W4 H2 C444\n", "YUV4MPEG2 W4 H2\n", strings.Repeat("W", 2048) + "\n", strings.Replace(good, "FRAME", "invalid", 1), good} {
		s := newVideoSurface()
		err := s.readCallFrames(t.Context(), strings.NewReader(header+"incomplete"), nil)
		if err == nil || s.frames.Load() != 0 || len(s.pending) != 0 {
			t.Errorf("accepted bad or truncated frame, header bytes=%d", len(header))
		}
	}
	data := []byte(good + "ABCDEFGHIJKL" + "FRAME Xtag\n" + "abcdefghijkl")
	var observed []string
	s := newVideoSurface()
	err := s.readCallFrames(t.Context(), iotest.OneByteReader(bytes.NewReader(data)), func(f surfaceFrame) { observed = append(observed, string(f.pixels)) })
	if err != nil || fmt.Sprint(observed) != "[ABCDEFGHIJKL abcdefghijkl]" || s.frames.Load() != 2 || len(s.pending) != 1 {
		t.Fatalf("fragmented pipe: %v %v", observed, err)
	}
	f := <-s.pending
	if string(f.pixels) != "abcdefghijkl" || f.layout != (videoLayout{4, 2, iyuv}) {
		t.Fatal("pending slot did not keep exactly the newest frame")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = s.readCallFrames(ctx, bytes.NewReader(data), nil); !errors.Is(err, context.Canceled) || len(s.pending) != 0 {
		t.Fatalf("canceled pipe published data: %v", err)
	}
	if err = s.readCallFrames(t.Context(), strings.NewReader(good+"ABCDE"), nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("short plane: %v", err)
	}
}

func TestDesktopPreviewPlanesAndReuse(t *testing.T) {
	b := &mediaBridge{}
	// Bright red 4:3. The mini window is 16:9, so fit it between two dark bars.
	l := videoLayout{64, 48, iyuv}
	f := surfaceFrame{l, make([]byte, l.size())}
	for i := range f.pixels {
		switch {
		case i < 64*48:
			f.pixels[i] = 81
		case i < 64*48*5/4:
			f.pixels[i] = 90
		default:
			f.pixels[i] = 240
		}
	}
	b.updateCallPreview(f)
	p, gen, ok := b.copyRemotePreviewInto(nil, 0)
	if !ok || gen != 1 {
		t.Fatal("preview missing")
	}
	edge := p.NRGBAAt(2, 50)
	mid := p.NRGBAAt(100, 50)
	if edge.R != 0 || edge.A != 255 || mid.R < 210 || mid.G > 35 || mid.B > 35 || mid.A != 255 {
		t.Fatalf("preview U/V order or fit: edge=%+v mid=%+v", edge, mid)
	}
	b.updateCallPreview(f)
	if n := testing.AllocsPerRun(20, func() { b.updateCallPreview(f) }); n != 0 {
		t.Fatalf("steady PiP allocated %.1f times per frame", n)
	}
}

func TestDesktopPreviewVideoRange(t *testing.T) {
	// The same FFmpeg 8-bit, limited-range 4:2:0 frames feed the SDL
	// texture and small window. Check the reference values for BT.601.
	b := &mediaBridge{}
	l := videoLayout{16, 10, iyuv}
	for _, tc := range []struct {
		name    string
		y, u, v byte
		want    [3]byte
	}{
		{"black", 16, 128, 128, [3]byte{0, 0, 0}},
		{"white", 235, 128, 128, [3]byte{255, 255, 255}},
		{"red", 81, 90, 240, [3]byte{255, 0, 0}},
		{"green", 145, 54, 34, [3]byte{0, 255, 0}},
		{"blue", 41, 240, 110, [3]byte{0, 0, 255}},
	} {
		y := l.w * l.h
		pix := bytes.Repeat([]byte{tc.y}, y)
		pix = append(pix, bytes.Repeat([]byte{tc.u}, y/4)...)
		pix = append(pix, bytes.Repeat([]byte{tc.v}, y/4)...)
		b.updateCallPreview(surfaceFrame{l, pix})
		dst, _, ok := b.copyRemotePreviewInto(nil, 0)
		if !ok {
			t.Fatal("missing preview")
		}
		c := dst.NRGBAAt(pipPreviewWidth/2, pipPreviewHeight/2)
		for i, v := range []byte{c.R, c.G, c.B} {
			if delta := int(v) - int(tc.want[i]); delta < -2 || delta > 2 {
				t.Errorf("%s: got %v, want %d %d %d", tc.name, c, tc.want[0], tc.want[1], tc.want[2])
				break
			}
		}
	}
}

func TestCameraInspectUsesSubmittedBufferAndRejectsPause(t *testing.T) {
	first, next := bytes.Repeat([]byte{87}, videoBytes), bytes.Repeat([]byte{31}, videoBytes)
	s := newVideoSurface()
	var ptr *byte
	n := 0
	err := s.readRGBAFrames(t.Context(), io.MultiReader(bytes.NewReader(first), bytes.NewReader(next)), nil, 0, func(p []byte) bool {
		n++
		if n == 1 {
			ptr = &p[0]
			return true
		}
		return false
	})
	if err != nil || n != 2 || s.frames.Load() != 1 || len(s.pending) != 1 {
		t.Fatalf("frame inspector %v count=%d queued=%d", err, n, len(s.pending))
	}
	frame := <-s.pending
	if &frame.pixels[0] != ptr || !bytes.Equal(frame.pixels, first) {
		t.Fatal("lost original buffer or published through camera pause")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = s.readRGBAFrames(ctx, bytes.NewReader(first), nil, 0, func([]byte) bool { cancel(); return true })
	if !errors.Is(err, context.Canceled) || len(s.pending) > 0 {
		t.Fatalf("camera cancellation raced with publication: %v", err)
	}
	b := &mediaBridge{}
	b.updateSelfPreviewFrame(first, videoWidth, videoHeight)
	b.updateSelfPreviewFrame(first, videoWidth, videoHeight)
	if allocs := testing.AllocsPerRun(10, func() { b.updateSelfPreviewFrame(next, videoWidth, videoHeight) }); allocs != 0 {
		t.Fatalf("preview allocs/frame %v", allocs)
	}
	b.paused.Store(true)
	b.clearSelfPreview()
	if len(b.selfPreviewPix) > 0 || len(b.spareSelfPreview) > 0 {
		t.Fatal("paused camera retained a preview buffer")
	}
}

func BenchmarkDesktopPreview1080p(b *testing.B) {
	bridge := &mediaBridge{}
	l := videoLayout{1920, 1080, iyuv}
	f := surfaceFrame{l, make([]byte, l.size())}
	bridge.updateCallPreview(f)
	bridge.updateCallPreview(f)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		bridge.updateCallPreview(f)
	}
}
