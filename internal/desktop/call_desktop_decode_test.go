package desktop

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// The first and last 24 columns are white. Any aspect-fill crop in a
// 5:3 split tile loses both, even when the H.264 stream itself is perfect.
func testDesktopAccessUnits(t *testing.T, ff string, w, h int) [][]byte {
	t.Helper()
	src := fmt.Sprintf("color=black:size=%dx%d:rate=24:duration=0.25,drawbox=x=0:y=0:w=24:h=ih:color=white:t=fill,drawbox=x=iw-24:y=0:w=24:h=ih:color=white:t=fill,drawbox=x=iw/2:y=0:w=2:h=ih:color=white:t=fill", w, h)
	args := screenVideoArgs([]string{"-f", "lavfi", "-i", src})
	out, err := mediaCommand(t.Context(), ff, args...).Output()
	if err != nil {
		t.Fatalf("encode desktop %dx%d: %v", w, h, err)
	}
	var units [][]byte
	err = zalo.ReadVideoStream(bytes.NewReader(out), func(p []byte) bool { units = append(units, bytes.Clone(p)); return true })
	if err != nil || len(units) < 3 {
		t.Fatalf("desktop input units=%d err=%v", len(units), err)
	}
	return units
}

func TestDesktopReceivePixelsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	ff, err := findFFmpeg()
	if err != nil {
		t.Skip("requires ffmpeg")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSocialState(t)
	W, H = 1000, 720
	initSDL(true)
	defer shutdown()
	ctx, stop := context.WithCancel(t.Context())
	b := &mediaBridge{ctx: ctx, stop: stop, surface: newVideoSurface(), screenSurface: newVideoSurface()}
	defer b.surface.destroy()
	defer b.screenSurface.destroy()
	defer b.close()
	a := &callState{phase: callConnected, video: true, bridge: b, remoteCamOff: true, remoteScreenShare: true, peerID: "55", thread: "u55", name: "Peer", since: time.Now()}
	units := testDesktopAccessUnits(t, ff, 1920, 1080)
	rx, err := b.playVideo(ff)
	if err != nil {
		t.Fatal(err)
	}
	preview := b.startLocalPreviewDecoder(ctx, ff, b.screenSurface)
	for _, p := range units[:3] {
		rx(p)
		preview(p)
	}
	waitCallCond(t, "decoded local and remote synthetic screen", func() bool { return b.surface.frames.Load() > 0 && b.screenSurface.frames.Load() > 0 })
	upload := func(s *videoSurface, label string, wantW, wantH int) {
		t.Helper()
		old := api.CreateTexture
		var w, h int32
		api.CreateTexture = func(r uintptr, format uint32, access, x, y int32) uintptr {
			w, h = x, y
			return old(r, format, access, x, y)
		}
		defer func() { api.CreateTexture = old }()
		if !s.collect() {
			t.Fatalf("%s texture upload failed", label)
		}
		if int(w) != wantW || int(h) != wantH {
			t.Errorf("%s SDL texture %dx%d, expected %dx%d", label, w, h, wantW, wantH)
		}
		t.Logf("%s SDL texture %dx%d", label, w, h)
	}
	upload(b.surface, "remote screen", 1920, 1080)
	upload(b.screenSurface, "local screen", 1920, 1080)
	b.lastRemoteVideoNS.Store(time.Now().UnixNano())
	a.drawSplitScreen1v1(0, 0, 966, 500, true)
	for _, x := range []int{2, 477, 80} {
		r := rr(x, 250, 1, 1)
		var pixel [4]byte
		check(api.RenderReadPixels(renderer, &r, rgba32, &pixel[0], 4))
		if (x != 80 && pixel[0] < 210) || (x == 80 && pixel[0] > 45) {
			t.Errorf("split preview cropped desktop or misread planes at x=%d, got %v", x, pixel)
		}
	}
	y := b.surface.last.pixels
	row := 540 * 1920
	if len(y) != 1920*1080*3/2 || y[row+959] > 60 || y[row+960] < 200 || y[row+961] < 200 || y[row+962] > 60 {
		t.Fatalf("lost two-pixel desktop stroke in decoded frame, size %d", len(y))
	}
	b.surface.destroyTextureOnly()
	if !b.surface.ensureTextureForCurrentRenderer() {
		t.Fatal("desktop could not be restored after renderer handoff")
	}
	// A display switch or camera resume may arrive as a new SPS and a
	// separate IDR. No extra keyframe is sent after the new sequence.
	for _, size := range [][2]int{{640, 480}, {1280, 720}, {1920, 1080}} {
		w, h := size[0], size[1]
		incoming := testDesktopAccessUnits(t, ff, w, h)
		var first []byte
		for _, nal := range splitAnnexBNALs(incoming[0]) {
			if len(nal) == 0 {
				continue
			}
			if nal[0]&31 == 7 {
				rx(append([]byte{0, 0, 0, 1}, nal...))
				continue
			}
			first = append(first, 0, 0, 0, 1)
			first = append(first, nal...)
		}
		rx(first)
		rx(incoming[1])
		waitCallCond(t, fmt.Sprintf("first complete desktop %dx%d", w, h), func() bool {
			b.surface.collect()
			return b.surface.last.layout == (videoLayout{w, h, iyuv}) && b.lastRemoteVideoNS.Load() != 0
		})
		if b.remoteDecoderRestarts.Load() != 0 {
			t.Fatalf("normal resize counted as a decoder failure, size %dx%d", w, h)
		}
		t.Logf("new stream %dx%d decoded with one keyframe", w, h)
	}
	if !b.surface.setPoster(make([]byte, videoBytes)) || !b.surface.collect() || b.surface.last.layout != clipLayout {
		t.Fatal("did not restore RGBA texture after native call frames")
	}
}
