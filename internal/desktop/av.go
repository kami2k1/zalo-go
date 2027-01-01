package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	zalo "github.com/kami2k1/zalo-api"
	"image"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrFFmpegUnavailable         = errors.New("ffmpeg unavailable")
	ErrMicUnavailable            = errors.New("microphone unavailable")
	ErrSpeakerUnavailable        = errors.New("speaker unavailable")
	ErrCameraUnavailable         = errors.New("camera unavailable")
	ErrSelectedCameraUnavailable = errors.New("selected camera unavailable")
	ErrRecordingTooShort         = errors.New("recording too short")
	ErrEncodeFailed              = errors.New("cannot encode recording")
	ErrScreenCaptureUnavailable  = errors.New("screen capture unavailable")
)

var (
	lookPathFFmpeg            = func() (string, error) { return exec.LookPath("ffmpeg") }
	callScreenCaptureSourceFn = defaultScreenCaptureSource
	activeMediaProcs          atomic.Int32
)

func defaultScreenCaptureSource(ctx context.Context, exe string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(exe) == "" {
		return nil, ErrFFmpegUnavailable
	}
	if strings.EqualFold(os.Getenv("SDL_VIDEODRIVER"), "dummy") {
		return nil, ErrScreenCaptureUnavailable
	}
	switch runtime.GOOS {
	case "windows":
		return []string{"-f", "gdigrab", "-framerate", "24", "-draw_mouse", "1", "-i", "desktop"}, nil
	case "linux":
		disp := strings.TrimSpace(os.Getenv("DISPLAY"))
		if disp == "" || os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland") {
			return nil, ErrScreenCaptureUnavailable
		}
		return []string{"-f", "x11grab", "-framerate", "24", "-i", disp}, nil
	default:
		return nil, ErrScreenCaptureUnavailable
	}
}

func findFFmpeg() (string, error) {
	exe, err := lookPathFFmpeg()
	if err != nil || strings.TrimSpace(exe) == "" {
		if err == nil {
			return "", ErrFFmpegUnavailable
		}
		return "", fmt.Errorf("%w: %v", ErrFFmpegUnavailable, err)
	}
	return exe, nil
}

func startManagedCmd(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	activeMediaProcs.Add(1)
	return nil
}

func finishManagedCmd(cmd *exec.Cmd) error {
	err := cmd.Wait()
	activeMediaProcs.Add(-1)
	return err
}

type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.limit <= 0 {
		l.limit = 4096
	}
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.TrimSpace(l.buf.String())
}

func (l *limitedBuffer) Bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return bytes.Clone(l.buf.Bytes())
}

// FFmpeg processes exist only during a call. No microphone or camera data
// is written to disk. Bounded queues drop stale frames under backpressure.
type mediaBridge struct {
	cameraMu                 sync.Mutex
	cameraGeneration         uint64 // cameraMu; invalidates in-flight callbacks on OFF or source switch
	cameraStop               context.CancelFunc
	cameraCmd                *exec.Cmd
	cameraSrc                []string
	activeCamera             string
	activeCameraVirtual      atomic.Bool
	selfCamPlaceholder       atomic.Bool
	selfCamPlaceholderReason string
	cameraChanged            chan struct{}
	cameraFrames             chan []byte
	cameraRunning            atomic.Bool
	cameraSwapping           atomic.Bool
	onCameraError            func(error)
	screenMu                 sync.Mutex
	screenStop               context.CancelFunc
	screenCmd                *exec.Cmd
	screenFrames             chan []byte
	screenRunning            atomic.Bool
	screenAuthorized         atomic.Bool
	systemAudio              atomic.Pointer[shareAudioStream]
	pendingSystemAudio       *shareAudioStream
	preScreenCamPaused       bool
	videoMu                  sync.Mutex
	videoOut                 chan []byte
	videoRxFn                func([]byte)
	videoStarted             bool
	audioSwapMu              sync.Mutex
	micSwapCancel            context.CancelFunc
	micSwapping              atomic.Bool
	spkSwapCancel            context.CancelFunc
	spkSwapping              atomic.Bool
	preparedReal             atomic.Bool
	ffmpegExe                string
	procMu                   sync.Mutex
	procs                    map[*exec.Cmd]struct{}
	ctx                      context.Context
	stop                     context.CancelFunc
	wg                       sync.WaitGroup
	muted, paused, connected atomic.Bool
	failed                   chan struct{}
	surface                  *videoSurface
	selfSurface              *videoSurface
	screenSurface            *videoSurface
	previewMu                sync.Mutex
	selfPreviewPix           []byte
	spareSelfPreview         []byte
	selfPreviewW             int
	selfPreviewH             int
	selfPreviewGen           uint64
	remotePreviewPix         []byte
	spareRemotePreview       []byte
	remotePreviewW           int
	remotePreviewH           int
	remotePreviewGen         uint64
	lastRemoteVideoNS        atomic.Int64
	remoteFramesDecoded      atomic.Int64
	remoteDecoderRestarts    atomic.Int32
	pliMu                    sync.Mutex
	onRequestKeyframe        func()
	invalidateSender         func()
	lastPLINS                atomic.Int64
	lastVideoErrMu           sync.Mutex
	lastVideoErr             string
	audio                    transport
	micLevel                 atomic.Int32
}

const (
	pipPreviewWidth  = 288
	pipPreviewHeight = 162
)

func (b *mediaBridge) setActiveCamera(name string) {
	if b == nil {
		return
	}
	b.cameraMu.Lock()
	b.activeCamera = name
	b.activeCameraVirtual.Store(isVirtualCameraName(name))
	b.cameraMu.Unlock()
}

func (b *mediaBridge) getActiveCamera() (string, bool) {
	if b == nil {
		return "", false
	}
	b.cameraMu.Lock()
	name := b.activeCamera
	b.cameraMu.Unlock()
	return name, b.activeCameraVirtual.Load()
}

func (b *mediaBridge) setSelfCamPlaceholder(on bool, reason string) {
	if b == nil {
		return
	}
	prev := b.selfCamPlaceholder.Swap(on)
	b.cameraMu.Lock()
	prevReason := b.selfCamPlaceholderReason
	b.selfCamPlaceholderReason = reason
	b.cameraMu.Unlock()
	if prev != on || prevReason != reason {
		wakeUI()
	}
}

func (b *mediaBridge) isSelfCamPlaceholder() (bool, string) {
	if b == nil {
		return false, ""
	}
	on := b.selfCamPlaceholder.Load()
	if !on {
		return false, ""
	}
	b.cameraMu.Lock()
	reason := b.selfCamPlaceholderReason
	b.cameraMu.Unlock()
	if reason == "" {
		reason = placeholderCamOverlayText
	}
	return true, reason
}

func (b *mediaBridge) setLastVideoErr(msg string) {
	if b == nil || msg == "" {
		return
	}
	b.lastVideoErrMu.Lock()
	b.lastVideoErr = msg
	b.lastVideoErrMu.Unlock()
}

func (b *mediaBridge) getLastVideoErr() string {
	if b == nil {
		return ""
	}
	b.lastVideoErrMu.Lock()
	defer b.lastVideoErrMu.Unlock()
	return b.lastVideoErr
}

func (b *mediaBridge) setKeyframeRequester(fn func()) {
	if b == nil {
		return
	}
	b.pliMu.Lock()
	b.onRequestKeyframe = fn
	b.pliMu.Unlock()
}

// Queue drains cannot reach a frame already dequeued for packetization.
// Retire that frame too, including when video stays enabled across sources.
func (b *mediaBridge) invalidateVideoSource() {
	b.pliMu.Lock()
	fn := b.invalidateSender
	b.pliMu.Unlock()
	if fn != nil {
		fn()
	}
}

func (b *mediaBridge) requestRemoteKeyframe() {
	if b == nil {
		return
	}
	now := time.Now().UnixNano()
	prev := b.lastPLINS.Load()
	if prev != 0 && now-prev < int64(450*time.Millisecond) {
		return
	}
	if !b.lastPLINS.CompareAndSwap(prev, now) {
		return
	}
	b.pliMu.Lock()
	fn := b.onRequestKeyframe
	b.pliMu.Unlock()
	if fn != nil {
		fn()
	}
}

func (b *mediaBridge) remoteVideoFresh(maxAge time.Duration) bool {
	if b == nil {
		return false
	}
	lastNS := b.lastRemoteVideoNS.Load()
	if lastNS == 0 {
		return false
	}
	return time.Since(time.Unix(0, lastNS)) <= maxAge
}

// downsampleRGBAForPiP writes a fast 2x-friendly box-sampled preview image into
// dst (size dstW*dstH*4), optionally mirroring horizontally for self-camera PiP.
func downsampleRGBAForPiP(src []byte, srcW, srcH int, dst []byte, dstW, dstH int, mirror bool) {
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 || len(src) < srcW*srcH*4 || len(dst) < dstW*dstH*4 {
		return
	}
	for y := 0; y < dstH; y++ {
		sy0 := y * srcH / dstH
		sy1 := min(srcH-1, (y+1)*srcH/dstH)
		if sy1 <= sy0 {
			sy1 = sy0
		}
		rowDst := y * dstW * 4
		for x := 0; x < dstW; x++ {
			dx := x
			if mirror {
				dx = dstW - 1 - x
			}
			sx0 := x * srcW / dstW
			sx1 := min(srcW-1, (x+1)*srcW/dstW)
			if sx1 <= sx0 {
				sx1 = sx0
			}
			// 2x2 tap average for clean anti-aliased PiP downsampling.
			o00 := (sy0*srcW + sx0) * 4
			o10 := (sy0*srcW + sx1) * 4
			o01 := (sy1*srcW + sx0) * 4
			o11 := (sy1*srcW + sx1) * 4
			do := rowDst + dx*4
			dst[do] = byte((int(src[o00]) + int(src[o10]) + int(src[o01]) + int(src[o11]) + 2) >> 2)
			dst[do+1] = byte((int(src[o00+1]) + int(src[o10+1]) + int(src[o01+1]) + int(src[o11+1]) + 2) >> 2)
			dst[do+2] = byte((int(src[o00+2]) + int(src[o10+2]) + int(src[o01+2]) + int(src[o11+2]) + 2) >> 2)
			dst[do+3] = 255
		}
	}
}

func (b *mediaBridge) setCameraErrorHandler(fn func(error)) {
	if b == nil {
		return
	}
	b.cameraMu.Lock()
	b.onCameraError = fn
	b.cameraMu.Unlock()
}

func (b *mediaBridge) notifyCameraError(err error) {
	if b == nil || err == nil {
		return
	}
	b.cameraMu.Lock()
	fn := b.onCameraError
	b.cameraMu.Unlock()
	if fn != nil {
		fn(err)
	}
}

func (b *mediaBridge) clearSelfPreview() {
	if b == nil {
		return
	}
	b.setSelfCamPlaceholder(false, "")
	b.previewMu.Lock()
	b.selfPreviewPix = nil
	b.spareSelfPreview = nil
	b.selfPreviewW = 0
	b.selfPreviewH = 0
	b.selfPreviewGen++
	b.previewMu.Unlock()
	if b.selfSurface != nil {
		b.selfSurface.clearPending()
	}
	surf := b.selfSurface
	runOnSDLThread(func() {
		if b.paused.Load() {
			if surf != nil {
				surf.destroy()
			}
			callSelfPipImg = nil
			callSelfPipGen = 0
		}
	})
	// A late cleanup from an old camera cannot drain a replacement source.
	b.cameraMu.Lock()
	if b.paused.Load() {
		b.discardCameraFramesLocked()
	}
	b.cameraMu.Unlock()
}

func (b *mediaBridge) updateSelfPreviewFrame(rgba []byte, w, h int) {
	if b == nil || b.paused.Load() || len(rgba) < w*h*4 {
		return
	}
	b.previewMu.Lock()
	tmp := b.spareSelfPreview
	b.spareSelfPreview = nil
	b.previewMu.Unlock()
	if len(tmp) != pipPreviewWidth*pipPreviewHeight*4 {
		tmp = make([]byte, pipPreviewWidth*pipPreviewHeight*4)
	}
	downsampleRGBAForPiP(rgba, w, h, tmp, pipPreviewWidth, pipPreviewHeight, true)
	if b.paused.Load() {
		return
	}
	b.previewMu.Lock()
	if b.paused.Load() {
		b.previewMu.Unlock()
		return
	}
	b.spareSelfPreview, b.selfPreviewPix = b.selfPreviewPix, tmp
	b.selfPreviewW = pipPreviewWidth
	b.selfPreviewH = pipPreviewHeight
	b.selfPreviewGen++
	b.previewMu.Unlock()
}

func (b *mediaBridge) copySelfPreviewInto(dst *image.NRGBA, lastGen uint64) (*image.NRGBA, uint64, bool) {
	if b == nil || b.paused.Load() {
		return dst, 0, false
	}
	b.previewMu.Lock()
	gen := b.selfPreviewGen
	pw, ph := b.selfPreviewW, b.selfPreviewH
	if gen == 0 || len(b.selfPreviewPix) == 0 || pw <= 0 || ph <= 0 {
		b.previewMu.Unlock()
		return dst, 0, false
	}
	if dst != nil && dst.Rect.Dx() == pw && dst.Rect.Dy() == ph && gen == lastGen {
		b.previewMu.Unlock()
		return dst, gen, true
	}
	if dst == nil || dst.Rect.Dx() != pw || dst.Rect.Dy() != ph {
		dst = image.NewNRGBA(image.Rect(0, 0, pw, ph))
	}
	copy(dst.Pix, b.selfPreviewPix)
	b.previewMu.Unlock()
	return dst, gen, true
}

func (b *mediaBridge) copyRemotePreviewInto(dst *image.NRGBA, lastGen uint64) (*image.NRGBA, uint64, bool) {
	if b == nil {
		return dst, 0, false
	}
	b.previewMu.Lock()
	gen := b.remotePreviewGen
	pw, ph := b.remotePreviewW, b.remotePreviewH
	if gen == 0 || len(b.remotePreviewPix) == 0 || pw <= 0 || ph <= 0 {
		b.previewMu.Unlock()
		return dst, 0, false
	}
	if dst != nil && dst.Rect.Dx() == pw && dst.Rect.Dy() == ph && gen == lastGen {
		b.previewMu.Unlock()
		return dst, gen, true
	}
	if dst == nil || dst.Rect.Dx() != pw || dst.Rect.Dy() != ph {
		dst = image.NewNRGBA(image.Rect(0, 0, pw, ph))
	}
	copy(dst.Pix, b.remotePreviewPix)
	b.previewMu.Unlock()
	return dst, gen, true
}

func (b *mediaBridge) trackProc(cmd *exec.Cmd) {
	if b == nil || cmd == nil {
		return
	}
	b.procMu.Lock()
	if b.procs == nil {
		b.procs = make(map[*exec.Cmd]struct{})
	}
	b.procs[cmd] = struct{}{}
	b.procMu.Unlock()
}

func (b *mediaBridge) untrackProc(cmd *exec.Cmd) {
	if b == nil || cmd == nil {
		return
	}
	b.procMu.Lock()
	delete(b.procs, cmd)
	b.procMu.Unlock()
}

func (b *mediaBridge) killAllProcs() {
	if b == nil {
		return
	}
	b.cameraMu.Lock()
	camStop := b.cameraStop
	camCmd := b.cameraCmd
	b.cameraMu.Unlock()
	if camStop != nil {
		camStop()
	}
	_ = killMediaCmd(camCmd)

	b.screenMu.Lock()
	scrStop := b.screenStop
	scrCmd := b.screenCmd
	b.screenMu.Unlock()
	if scrStop != nil {
		scrStop()
	}
	_ = killMediaCmd(scrCmd)

	b.audioSwapMu.Lock()
	micC := b.micSwapCancel
	spkC := b.spkSwapCancel
	b.audioSwapMu.Unlock()
	if micC != nil {
		micC()
	}
	if spkC != nil {
		spkC()
	}

	b.procMu.Lock()
	list := make([]*exec.Cmd, 0, len(b.procs))
	for c := range b.procs {
		list = append(list, c)
	}
	b.procMu.Unlock()
	for _, c := range list {
		_ = killMediaCmd(c)
	}
}

func (b *mediaBridge) close() {
	if b == nil {
		return
	}
	if b.stop != nil {
		b.stop()
	}
	b.killAllProcs()
	b.wg.Wait()
}

func (b *mediaBridge) fail() {
	if b == nil {
		return
	}
	if b.ctx != nil && b.ctx.Err() == nil {
		select {
		case b.failed <- struct{}{}:
		default:
		}
		if b.stop != nil {
			b.stop()
		}
		b.killAllProcs()
	}
}

var h264AUD = []byte{0x00, 0x00, 0x00, 0x01, 0x09, 0xF0}

// splitAnnexBNALs extracts individual NAL unit payloads from an Annex-B byte
// stream (supporting both 3-byte 00 00 01 and 4-byte 00 00 00 01 start codes).
func splitAnnexBNALs(au []byte) [][]byte {
	n := len(au)
	if n == 0 {
		return nil
	}
	findStart := func(from int) (pos, scLen int) {
		for i := from; i+2 < n; i++ {
			if au[i] == 0 && au[i+1] == 0 {
				if au[i+2] == 1 {
					return i, 3
				}
				if i+3 < n && au[i+2] == 0 && au[i+3] == 1 {
					return i, 4
				}
			}
		}
		return -1, 0
	}
	pos, scLen := findStart(0)
	if pos < 0 {
		// Accept raw single-NAL packet without start code if header is valid.
		if (au[0]&0x80) == 0 && (au[0]&0x1F) >= 1 && (au[0]&0x1F) <= 23 {
			return [][]byte{au}
		}
		return nil
	}
	var nals [][]byte
	for pos >= 0 {
		nalStart := pos + scLen
		nextPos, nextLen := findStart(nalStart)
		nalEnd := n
		if nextPos >= 0 {
			nalEnd = nextPos
		}
		if nalStart < nalEnd {
			nals = append(nals, au[nalStart:nalEnd])
		}
		pos, scLen = nextPos, nextLen
	}
	return nals
}

func h264InspectAU(au []byte) (hasSPS, hasPPS, hasIDR bool, sps, pps []byte) {
	for _, nal := range splitAnnexBNALs(au) {
		if len(nal) == 0 {
			continue
		}
		switch nal[0] & 0x1F {
		case 5:
			hasIDR = true
		case 7:
			hasSPS = true
			sps = nal
		case 8:
			hasPPS = true
			pps = nal
		}
	}
	return
}

func h264AUHasKeyOrParam(au []byte) bool {
	hasSPS, hasPPS, hasIDR, _, _ := h264InspectAU(au)
	return hasSPS || hasPPS || hasIDR
}

// h264FormatAUWithAUD normalizes an access unit to 4-byte Annex-B start codes,
// optionally prepending cached SPS/PPS NALs, strips duplicate AUDs, and appends
// a single trailing H264_AUD (00 00 00 01 09 F0) so FFmpeg flushes frame #1
// immediately instead of buffering ~33 frames.
func h264FormatAUWithAUD(au, prependSPS, prependPPS []byte) []byte {
	nals := splitAnnexBNALs(au)
	if len(nals) == 0 {
		return nil
	}
	size := len(h264AUD)
	if len(prependSPS) > 0 {
		size += 4 + len(prependSPS)
	}
	if len(prependPPS) > 0 {
		size += 4 + len(prependPPS)
	}
	kept := 0
	for _, nal := range nals {
		if len(nal) == 0 || (nal[0]&0x1F) == 9 {
			continue
		}
		size += 4 + len(nal)
		kept++
	}
	if kept == 0 {
		return nil
	}
	out := make([]byte, 0, size)
	appendNAL := func(nal []byte) {
		out = append(out, 0x00, 0x00, 0x00, 0x01)
		out = append(out, nal...)
	}
	if len(prependSPS) > 0 {
		appendNAL(prependSPS)
	}
	if len(prependPPS) > 0 {
		appendNAL(prependPPS)
	}
	for _, nal := range nals {
		if len(nal) == 0 || (nal[0]&0x1F) == 9 {
			continue
		}
		appendNAL(nal)
	}
	out = append(out, h264AUD...)
	return out
}

// h264SyncGate gates H.264 decoder input until a complete SPS + PPS + IDR
// sync point is available, preventing FFmpeg from failing stream probing on
// initial P-frames.
type h264SyncGate struct {
	synced bool
	sps    []byte
	pps    []byte
}

// The YUV pipe declares its dimensions only once. Preserve the first
// packet with a changed sequence header so the next decoder gets the
// new SPS, including when SPS and PPS/IDR arrive in separate packets.
func (g *h264SyncGate) changesSequence(p []byte) bool {
	if !g.synced {
		return false
	}
	has, _, _, sps, _ := h264InspectAU(p)
	return has && !bytes.Equal(g.sps, sps)
}

func (g *h264SyncGate) reset() {
	g.synced = false
	g.sps = nil
	g.pps = nil
}

func (g *h264SyncGate) accept(au []byte) ([]byte, bool) {
	hasSPS, hasPPS, hasIDR, sps, pps := h264InspectAU(au)
	if hasSPS {
		g.sps = bytes.Clone(sps)
	}
	if hasPPS {
		g.pps = bytes.Clone(pps)
	}
	if !g.synced {
		if !hasIDR || len(g.sps) == 0 || len(g.pps) == 0 {
			return nil, false
		}
		var preSPS, prePPS []byte
		if !hasSPS {
			preSPS = g.sps
		}
		if !hasPPS {
			prePPS = g.pps
		}
		formatted := h264FormatAUWithAUD(au, preSPS, prePPS)
		if len(formatted) == 0 {
			return nil, false
		}
		g.synced = true
		return formatted, true
	}
	formatted := h264FormatAUWithAUD(au, nil, nil)
	if len(formatted) == 0 {
		return nil, false
	}
	return formatted, true
}

// videoPacketQueue is a bounded, goroutine-safe H.264 access-unit queue that
// drops stale P-frames under backpressure and NEVER evicts an SPS/PPS/IDR
// keyframe in favor of a P-frame.
type videoPacketQueue struct {
	mu     sync.Mutex
	items  [][]byte
	cap    int
	notify chan struct{}
}

func newVideoPacketQueue(capacity int) *videoPacketQueue {
	if capacity < 2 {
		capacity = 2
	}
	return &videoPacketQueue{
		items:  make([][]byte, 0, capacity),
		cap:    capacity,
		notify: make(chan struct{}, 1),
	}
}

func (q *videoPacketQueue) push(p []byte) {
	if q == nil || len(p) == 0 {
		return
	}
	cp := bytes.Clone(p)
	isKey := h264AUHasKeyOrParam(cp)
	q.mu.Lock()
	if len(q.items) >= q.cap {
		dropIdx := -1
		for i, it := range q.items {
			if !h264AUHasKeyOrParam(it) {
				dropIdx = i
				break
			}
		}
		if dropIdx >= 0 {
			copy(q.items[dropIdx:], q.items[dropIdx+1:])
			q.items = q.items[:len(q.items)-1]
		} else if isKey {
			// All queued packets are keyframes; keep newest keyframes and accept incoming keyframe.
			copy(q.items[0:], q.items[1:])
			q.items = q.items[:len(q.items)-1]
		} else {
			// Never let a P-frame evict a queued keyframe/SPS/PPS.
			q.mu.Unlock()
			return
		}
	}
	q.items = append(q.items, cp)
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *videoPacketQueue) pop(ctx context.Context) ([]byte, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			p := q.items[0]
			copy(q.items[0:], q.items[1:])
			q.items[len(q.items)-1] = nil
			q.items = q.items[:len(q.items)-1]
			q.mu.Unlock()
			return p, true
		}
		q.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, false
		case <-q.notify:
		}
	}
}

func offerPacket(out chan []byte, p []byte) {
	select {
	case out <- p:
		return
	default:
	}
	select {
	case <-out:
	default:
	}
	select {
	case out <- p:
	default:
	}
}

// offerVideoPacket enqueues an H.264 access unit into a bounded channel while
// preserving queued SPS/PPS/IDR keyframes over stale P-frames.
func offerVideoPacket(out chan []byte, p []byte) {
	if out == nil || len(p) == 0 {
		return
	}
	select {
	case out <- p:
		return
	default:
	}
	isKey := h264AUHasKeyOrParam(p)
	drained := make([][]byte, 0, cap(out))
drain:
	for {
		select {
		case old := <-out:
			drained = append(drained, old)
		default:
			break drain
		}
	}
	dropIdx := -1
	for i, old := range drained {
		if !h264AUHasKeyOrParam(old) {
			dropIdx = i
			break
		}
	}
	if dropIdx >= 0 {
		drained = append(drained[:dropIdx], drained[dropIdx+1:]...)
		drained = append(drained, p)
	} else if isKey {
		if len(drained) > 0 {
			drained = drained[1:]
		}
		drained = append(drained, p)
	}
	for _, pkt := range drained {
		select {
		case out <- pkt:
		default:
		}
	}
}

func h264DecoderArgs(vf string) []string {
	return h264OutputArgs(vf, "rgba", "rawvideo")
}

func h264OutputArgs(vf, format, mux string) []string {
	return []string{
		"-nostdin", "-hide_banner", "-loglevel", "error",
		"-protocol_whitelist", "pipe",
		"-flags", "low_delay",
		"-threads", "1",
		"-probesize", "32",
		"-analyzeduration", "0",
		"-f", "h264", "-i", "pipe:0",
		"-an", "-vf", vf,
		"-fps_mode", "passthrough",
		"-pix_fmt", format,
		"-flush_packets", "1",
		"-f", mux, "pipe:1",
	}
}

func captureArgs(src []string, video bool) []string {
	a := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, src...)
	if video {
		return append(a,
			"-an",
			"-vf", "fps=24,scale=640:480:force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p",
			"-pix_fmt", "yuv420p",
			"-c:v", "libx264",
			"-threads", "2",
			"-preset", "ultrafast",
			"-tune", "zerolatency",
			"-profile:v", "baseline",
			"-level", "3.1",
			"-b:v", "550k",
			"-maxrate", "650k",
			"-bufsize", "1300k",
			"-g", "24",
			"-x264-params", "keyint=24:min-keyint=1:bframes=0:ref=1:cabac=0:sliced-threads=0:scenecut=0:aud=1:repeat-headers=1",
			"-flush_packets", "1",
			"-f", "h264", "pipe:1",
		)
	}
	return append(a, "-vn", "-ac", "1", "-ar", "16000", "-c:a", "libopus", "-application", "voip", "-b:a", "24k", "-frame_duration", "20", "-page_duration", "20000", "-flush_packets", "1", "-f", "ogg", "pipe:1")
}

// Screen content needs legible text, a wider raster and more bitrate than
// the webcam. Match the 24 Hz RTP clock, preserving aspect and even dimensions.
func screenVideoArgs(src []string) []string {
	args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, src...)
	return append(args, "-an", "-vf", "fps=24,scale=w='min(iw,1920)':h='min(ih,1080)':force_original_aspect_ratio=decrease:force_divisible_by=2:flags=lanczos,format=yuv420p",
		"-c:v", "libx264", "-threads", "4", "-preset", "superfast", "-tune", "zerolatency", "-profile:v", "main", "-level", "4.0", "-crf", "17", "-maxrate", "8000k", "-bufsize", "12000k", "-g", "48",
		"-x264-params", "keyint=48:min-keyint=1:bframes=0:ref=1:cabac=0:sliced-threads=0:scenecut=0:aud=1:repeat-headers=1",
		"-flush_packets", "1", "-f", "h264", "pipe:1")
}

func (b *mediaBridge) captureAudio(exe string, src []string) (<-chan []byte, error) {
	cmd := mediaCommand(b.ctx, exe, captureArgs(src, false)...)
	out, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	mic, e := openPCM(true, 16000)
	if e != nil {
		out.Close()
		return nil, e
	}
	input, e := cmd.StdinPipe()
	if e != nil {
		out.Close()
		mic.close()
		return nil, e
	}
	if e = startManagedCmd(cmd); e != nil {
		out.Close()
		input.Close()
		mic.close()
		return nil, e
	}
	b.trackProc(cmd)
	b.wg.Go(func() {
		defer input.Close()
		curMic := mic
		for b.ctx.Err() == nil {
			if curMic == nil {
				var err error
				curMic, err = openPCM(true, 16000)
				if err != nil {
					b.fail()
					return
				}
			}
			micCtx, micCancel := context.WithCancel(b.ctx)
			b.audioSwapMu.Lock()
			b.micSwapCancel = micCancel
			b.audioSwapMu.Unlock()
			_ = curMic.capture(micCtx, shareAudioWriter{b, input}, nil, 0, func() bool { return b.connected.Load() && !b.muted.Load() }, &b.micLevel)
			micCancel()
			curMic.close()
			curMic = nil
			b.audioSwapMu.Lock()
			b.micSwapCancel = nil
			b.audioSwapMu.Unlock()
			if b.ctx.Err() != nil {
				return
			}
			if b.micSwapping.CompareAndSwap(true, false) {
				continue
			}
			b.fail()
			return
		}
		if curMic != nil {
			curMic.close()
		}
	})
	frames := make(chan []byte, 3)
	ready := make(chan struct{})
	b.wg.Go(func() {
		defer func() {
			out.Close()
			_ = killMediaCmd(cmd)
			b.untrackProc(cmd)
			_ = finishManagedCmd(cmd)
		}()
		first := true
		_ = zalo.ReadOpusStream(out, func(p []byte) bool {
			if b.ctx.Err() != nil {
				return false
			}
			if first {
				close(ready)
				first = false
			}
			if b.connected.Load() && (!b.muted.Load() || b.screenAuthorized.Load() && b.systemAudio.Load() != nil) {
				offerPacket(frames, p)
			}
			return true
		})
		b.fail()
	})
	timer := time.NewTimer(9 * time.Second)
	defer timer.Stop()
	select {
	case <-ready:
		return frames, nil
	case <-b.ctx.Done():
		return nil, b.ctx.Err()
	case <-timer.C:
		if b.stop != nil {
			b.stop()
		}
		b.killAllProcs()
		return nil, errors.New("microphone timeout")
	}
}

// Every call has its own single logical Ogg stream. Opus granules always
// count 48 kHz samples, including for a 16 kHz encoder.
type oggWriter struct {
	w       io.Writer
	seq     uint32
	granule uint64
}

func (o *oggWriter) page(flags byte, p []byte) error {
	if len(p) > 1275 {
		return errors.New("oversized Opus packet")
	}
	segments := len(p)/255 + 1
	page := make([]byte, 27+segments+len(p))
	copy(page, "OggS")
	page[5] = flags
	binary.LittleEndian.PutUint64(page[6:], o.granule)
	binary.LittleEndian.PutUint32(page[14:], 1)
	binary.LittleEndian.PutUint32(page[18:], o.seq)
	o.seq++
	page[26] = byte(segments)
	for j := 0; j < segments; j++ {
		page[27+j] = byte(min(255, len(p)-j*255))
	}
	copy(page[27+segments:], p)
	var crc uint32
	for _, v := range page {
		crc ^= uint32(v) << 24
		for range 8 {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04c11db7
			} else {
				crc <<= 1
			}
		}
	}
	binary.LittleEndian.PutUint32(page[22:], crc)
	n, e := o.w.Write(page)
	if e == nil && n != len(page) {
		return io.ErrShortWrite
	}
	return e
}
func (o *oggWriter) headers() error {
	head := make([]byte, 19)
	copy(head, "OpusHead")
	head[8], head[9] = 1, 1
	binary.LittleEndian.PutUint32(head[12:], 16000)
	if e := o.page(2, head); e != nil {
		return e
	}
	tags := make([]byte, 16)
	copy(tags, "OpusTags")
	return o.page(0, tags)
}
func (o *oggWriter) audio(p []byte) error { o.granule += 960; return o.page(0, p) }

func (b *mediaBridge) playVideo(exe string) (func([]byte), error) {
	if b == nil || b.ctx == nil {
		return nil, errors.New("call bridge closed")
	}
	if strings.TrimSpace(exe) == "" {
		return nil, ErrFFmpegUnavailable
	}
	vq := newVideoPacketQueue(64)
	b.wg.Go(func() {
		var gate h264SyncGate
		var nextSequence []byte
		const stallAUThreshold = 22
		for b.ctx.Err() == nil {
			// Phase 1: Gate FFmpeg startup on the first complete SPS+PPS+IDR
			// keyframe so initial P-frames never crash or stall stream probing.
			var firstAU []byte
			for b.ctx.Err() == nil {
				p, ok := nextSequence, true
				nextSequence = nil
				if len(p) == 0 {
					p, ok = vq.pop(b.ctx)
				}
				if !ok {
					return
				}
				formatted, synced := gate.accept(p)
				if synced {
					firstAU = formatted
					break
				}
				// P-frames arrived before SPS+PPS+IDR -> request a keyframe (PLI).
				b.requestRemoteKeyframe()
			}
			if len(firstAU) == 0 || b.ctx.Err() != nil {
				return
			}

			decCtx, decCancel := context.WithCancel(b.ctx)
			cmd := mediaCommand(decCtx, exe, callVideoDecoderArgs()...)
			stderr := &limitedBuffer{limit: 4096}
			cmd.Stderr = stderr
			pipe, err := cmd.StdinPipe()
			if err != nil {
				decCancel()
				b.setLastVideoErr(err.Error())
				gate.reset()
				b.requestRemoteKeyframe()
				continue
			}
			out, err := cmd.StdoutPipe()
			if err == nil {
				err = startManagedCmd(cmd)
			}
			if err != nil {
				pipe.Close()
				if out != nil {
					out.Close()
				}
				decCancel()
				b.setLastVideoErr(err.Error())
				gate.reset()
				b.requestRemoteKeyframe()
				select {
				case <-b.ctx.Done():
					return
				case <-time.After(150 * time.Millisecond):
				}
				continue
			}
			b.trackProc(cmd)

			var decodedInEpoch atomic.Int64
			readerDone := make(chan struct{})
			go func() {
				defer close(readerDone)
				defer decCancel()
				err := b.surface.readCallFrames(decCtx, out, func(frame surfaceFrame) {
					decodedInEpoch.Add(1)
					b.remoteFramesDecoded.Add(1)
					b.updateCallPreview(frame)
					b.lastRemoteVideoNS.Store(time.Now().UnixNano())
				})
				if err != nil && decCtx.Err() == nil {
					b.setLastVideoErr(err.Error())
				}
			}()

			fedInEpoch := 0
			writeFailed := false
			if _, err := pipe.Write(firstAU); err != nil {
				writeFailed = true
			} else {
				fedInEpoch = 1
			}
			for !writeFailed && decCtx.Err() == nil {
				p, ok := vq.pop(decCtx)
				if !ok {
					break
				}
				if gate.changesSequence(p) {
					nextSequence = p
					break
				}
				formatted, acceptOK := gate.accept(p)
				if !acceptOK {
					continue
				}
				if _, err := pipe.Write(formatted); err != nil {
					writeFailed = true
					break
				}
				fedInEpoch++
				if fedInEpoch >= stallAUThreshold && decodedInEpoch.Load() == 0 {
					// Stall watchdog: restart decoder & request fresh IDR via PLI.
					writeFailed = true
					break
				}
			}

			pipe.Close()
			decCancel()
			out.Close()
			_ = killMediaCmd(cmd)
			<-readerDone
			b.untrackProc(cmd)
			_ = finishManagedCmd(cmd)
			if msg := stderr.String(); msg != "" {
				b.setLastVideoErr(msg)
			}

			if b.ctx.Err() != nil {
				return
			}
			if len(nextSequence) > 0 {
				gate.reset()
				b.lastRemoteVideoNS.Store(0)
				b.surface.clearPending()
				continue
			}
			// Transient video decode failure or stall: NEVER call b.fail()!
			// Recover cleanly on next SPS+PPS+IDR and ask the peer for a keyframe.
			b.remoteDecoderRestarts.Add(1)
			gate.reset()
			b.requestRemoteKeyframe()
			select {
			case <-b.ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	return func(p []byte) {
		if b.ctx.Err() == nil && len(p) > 0 {
			vq.push(p)
		}
	}, nil
}

func (b *mediaBridge) play(exe string, video bool) (func([]byte), error) {
	if video {
		return b.playVideo(exe)
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "pipe", "-flags", "low_delay", "-probesize", "4096", "-analyzeduration", "1"}
	speaker, e := openPCM(false, 48000)
	if e != nil {
		return nil, e
	}
	args = append(args, "-f", "ogg", "-i", "pipe:0", "-vn", "-ac", "1", "-ar", "48000", "-f", "s16le", "pipe:1")
	cmd := mediaCommand(b.ctx, exe, args...)
	pipe, e := cmd.StdinPipe()
	if e != nil {
		speaker.close()
		return nil, e
	}
	out, e := cmd.StdoutPipe()
	if e == nil {
		e = startManagedCmd(cmd)
	}
	if e != nil {
		speaker.close()
		if out != nil {
			out.Close()
		}
		pipe.Close()
		return nil, e
	}
	b.trackProc(cmd)
	q := make(chan []byte, 8)
	b.wg.Go(func() {
		defer func() {
			out.Close()
			_ = killMediaCmd(cmd)
			b.untrackProc(cmd)
			_ = finishManagedCmd(cmd)
		}()
		curSpk := speaker
		for b.ctx.Err() == nil {
			if curSpk == nil {
				var err error
				curSpk, err = openPCM(false, 48000)
				if err != nil {
					b.fail()
					return
				}
			}
			spkCtx, spkCancel := context.WithCancel(b.ctx)
			b.audioSwapMu.Lock()
			b.spkSwapCancel = spkCancel
			b.audioSwapMu.Unlock()
			_ = curSpk.play(spkCtx, out, &b.audio, true)
			spkCancel()
			curSpk.close()
			curSpk = nil
			b.audioSwapMu.Lock()
			b.spkSwapCancel = nil
			b.audioSwapMu.Unlock()
			if b.ctx.Err() != nil {
				return
			}
			if b.spkSwapping.CompareAndSwap(true, false) {
				continue
			}
			break
		}
		if curSpk != nil {
			curSpk.close()
		}
		b.fail()
	})
	b.wg.Go(func() {
		defer pipe.Close()
		o := oggWriter{w: pipe}
		if o.headers() != nil {
			b.fail()
			return
		}
		for {
			select {
			case <-b.ctx.Done():
				return
			case p := <-q:
				if err := o.audio(p); err != nil {
					b.fail()
					return
				}
			}
		}
	})
	return func(p []byte) {
		if b.ctx.Err() == nil {
			offerPacket(q, p)
		}
	}, nil
}

func (b *mediaBridge) deliverRemoteVideo(p []byte) {
	if b == nil || len(p) == 0 {
		return
	}
	b.videoMu.Lock()
	fn := b.videoRxFn
	b.videoMu.Unlock()
	if fn != nil {
		fn(p)
	}
}

func (b *mediaBridge) ensureVideoChannels(cfg *zalo.MediaCallConfig) {
	if b == nil {
		return
	}
	b.videoMu.Lock()
	if b.videoOut == nil {
		b.videoOut = make(chan []byte, 16)
	}
	outCh := b.videoOut
	b.videoMu.Unlock()
	if cfg != nil {
		cfg.H264Input = outCh
		cfg.OnH264 = b.deliverRemoteVideo
	}
}

// startVideoPipeline launches live camera capture + H.264 remote decoder on an
// already-running audio bridge during a live voice -> video upgrade (P6C-07).
func (b *mediaBridge) startVideoPipeline() error {
	if b == nil || b.ctx == nil || b.ctx.Err() != nil {
		return errors.New("call bridge closed")
	}
	exe := b.ffmpegExe
	if exe == "" {
		var err error
		exe, err = findFFmpeg()
		if err != nil {
			return err
		}
		b.ffmpegExe = exe
	}
	cam, camName, err := cameraSourceWithNameFn(b.ctx, exe)
	if err != nil {
		return err
	}
	b.setActiveCamera(camName)
	return b.startVideoPipelineWithSource(exe, cam)
}

func (b *mediaBridge) startVideoPipelineWithSource(exe string, cam []string) error {
	if b == nil || b.ctx == nil || b.ctx.Err() != nil {
		return errors.New("call bridge closed")
	}
	b.videoMu.Lock()
	if b.videoStarted {
		b.videoMu.Unlock()
		return nil
	}
	if b.videoOut == nil {
		b.videoOut = make(chan []byte, 16)
	}
	outCh := b.videoOut
	if b.surface == nil {
		b.surface = newVideoSurface()
	}
	if b.selfSurface == nil {
		b.selfSurface = newVideoSurface()
	}
	b.videoMu.Unlock()

	if err := b.cameraStreamInto(exe, cam, outCh); err != nil {
		return err
	}
	rxFn, err := b.play(exe, true)
	if err != nil {
		return err
	}
	b.videoMu.Lock()
	b.videoRxFn = rxFn
	b.videoStarted = true
	b.videoMu.Unlock()
	return nil
}

// startScreenCapture captures desktop/window frames via FFmpeg (gdigrab on Windows,
// x11grab on Linux) and pipes H.264 packets into the call's video output plus a
// local preview surface. Returns ErrScreenCaptureUnavailable if unsupported.
func (b *mediaBridge) startScreenCaptureFromSource(src []string) error {
	if b == nil || b.ctx == nil || b.ctx.Err() != nil || len(src) == 0 {
		return ErrScreenCaptureUnavailable
	}
	exe := b.ffmpegExe
	if exe == "" {
		var err error
		exe, err = findFFmpeg()
		if err != nil {
			return err
		}
		b.ffmpegExe = exe
	}
	return b.startScreenCaptureWithSource(exe, src)
}

func (b *mediaBridge) startScreenCapture() error {
	if b == nil || b.ctx == nil || b.ctx.Err() != nil {
		return ErrScreenCaptureUnavailable
	}
	exe := b.ffmpegExe
	if exe == "" {
		var err error
		exe, err = findFFmpeg()
		if err != nil {
			return err
		}
		b.ffmpegExe = exe
	}
	src, err := callScreenCaptureSourceFn(b.ctx, exe)
	if err != nil {
		return err
	}
	return b.startScreenCaptureWithSource(exe, src)
}

func (b *mediaBridge) startScreenCaptureWithSource(exe string, src []string) error {
	return b.startScreenCaptureWaiting(context.Background(), exe, src)
}

func (b *mediaBridge) startScreenCaptureWaiting(wait context.Context, exe string, src []string) error {
	if b == nil || b.ctx == nil || b.ctx.Err() != nil || wait.Err() != nil {
		return ErrScreenCaptureUnavailable
	}
	b.stopScreenCapture()

	b.videoMu.Lock()
	if b.videoOut == nil {
		b.videoOut = make(chan []byte, 16)
	}
	outCh := b.videoOut
	if b.screenSurface == nil {
		b.screenSurface = newVideoSurface()
	}
	scrSurf := b.screenSurface
	b.videoMu.Unlock()

	ctx, stop := context.WithCancel(b.ctx)
	cmd := mediaCommand(ctx, exe, screenVideoArgs(src)...)
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		stop()
		return err
	}
	if err = startManagedCmd(cmd); err != nil {
		out.Close()
		stop()
		return err
	}

	b.screenMu.Lock()
	if wait.Err() != nil || b.ctx.Err() != nil {
		b.screenMu.Unlock()
		stop()
		out.Close()
		_ = killMediaCmd(cmd)
		_ = finishManagedCmd(cmd)
		return context.Canceled
	}
	b.preScreenCamPaused = b.paused.Load()
	b.screenStop = stop
	b.screenCmd = cmd
	b.screenFrames = outCh
	b.screenMu.Unlock()
	b.trackProc(cmd)
	b.setCameraPaused(true)
	b.screenMu.Lock()
	if b.screenCmd != cmd || wait.Err() != nil || b.ctx.Err() != nil {
		if b.screenCmd == cmd {
			b.screenCmd, b.screenStop = nil, nil
		}
		b.screenMu.Unlock()
		stop()
		out.Close()
		_ = killMediaCmd(cmd)
		b.untrackProc(cmd)
		_ = finishManagedCmd(cmd)
		return context.Canceled
	}
	b.screenRunning.Store(true)
	b.screenMu.Unlock()

	var previewFeed func([]byte)
	if scrSurf != nil {
		previewFeed = b.startLocalPreviewDecoder(ctx, exe, scrSurf)
	}

	ready := make(chan struct{})
	var readyOnce sync.Once
	signalReady := func() { readyOnce.Do(func() { close(ready) }) }

	b.wg.Go(func() {
		defer func() {
			out.Close()
			stop()
			_ = killMediaCmd(cmd)
			b.untrackProc(cmd)
			_ = finishManagedCmd(cmd)
			b.screenMu.Lock()
			if b.screenCmd == cmd {
				b.screenRunning.Store(false)
				b.screenAuthorized.Store(false)
				b.stopSystemAudioLocked()
				b.screenCmd = nil
				// Leave screenStop for stopScreenCapture to drain the final
				// packets. Never switch to the webcam on encoder failure.
				b.preScreenCamPaused = true
				wakeUI()
			}
			b.screenMu.Unlock()
		}()
		_ = zalo.ReadVideoStream(out, func(packet []byte) bool {
			if ctx.Err() != nil || b.ctx.Err() != nil {
				return false
			}
			signalReady()
			if previewFeed != nil {
				previewFeed(packet)
			}
			b.offerScreenPacket(cmd, outCh, packet)
			return true
		})
	})

	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	select {
	case <-ready:
		return nil
	case <-wait.Done():
		b.stopScreenCapturePaused()
		return wait.Err()
	case <-ctx.Done():
		b.stopScreenCapturePaused()
		return ctx.Err()
	case <-timer.C:
		b.stopScreenCapturePaused()
		return ErrScreenCaptureUnavailable
	}
}

func (b *mediaBridge) stopScreenCapturePaused() {
	b.screenMu.Lock()
	b.preScreenCamPaused = true
	b.screenMu.Unlock()
	b.stopScreenCapture()
}

func (b *mediaBridge) stopScreenCapture() {
	if b == nil {
		return
	}
	b.screenMu.Lock()
	b.screenAuthorized.Store(false)
	b.stopSystemAudioLocked()
	stop := b.screenStop
	cmd := b.screenCmd
	hadScreen := stop != nil || cmd != nil || b.screenRunning.Load()
	b.screenStop = nil
	b.screenCmd = nil
	b.screenRunning.Store(false)
	if hadScreen {
		for {
			select {
			case _, ok := <-b.screenFrames:
				if ok {
					continue
				}
			default:
			}
			break
		}
		b.invalidateVideoSource()
	}
	b.screenMu.Unlock()
	if stop != nil {
		stop()
	}
	_ = killMediaCmd(cmd)
	if hadScreen {
		// Stopping the OS capture may take time. A newer camera OFF, hold
		// or replacement share must win over the previous camera setting.
		b.screenMu.Lock()
		if !b.preScreenCamPaused && b.screenStop == nil && b.screenCmd == nil &&
			!b.screenRunning.Load() && b.ctx != nil && b.ctx.Err() == nil && b.connected.Load() {
			b.setCameraPaused(false)
		}
		b.screenMu.Unlock()
	}
}

func (b *mediaBridge) offerScreenPacket(cmd *exec.Cmd, frames chan []byte, packet []byte) {
	b.screenMu.Lock()
	defer b.screenMu.Unlock()
	if b.screenCmd == cmd && b.screenAuthorized.Load() && b.screenRunning.Load() && b.connected.Load() {
		offerVideoPacket(frames, packet)
	}
}

func (b *mediaBridge) hotSwapAudio(isInput bool) bool {
	if b == nil || !b.preparedReal.Load() || b.ctx == nil || b.ctx.Err() != nil {
		return false
	}
	b.audioSwapMu.Lock()
	var cancel context.CancelFunc
	if isInput {
		cancel = b.micSwapCancel
		if cancel != nil {
			b.micSwapping.Store(true)
		}
	} else {
		cancel = b.spkSwapCancel
		if cancel != nil {
			b.spkSwapping.Store(true)
		}
	}
	b.audioSwapMu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// startLocalPreviewDecoder runs an H.264 preview decoder scoped strictly
// to `ctx` so the local self-camera or screen-share preview surface updates live
// without ever opening the camera device twice, and exits immediately when `ctx`
// is cancelled (zero leaked FFmpeg processes on pause/stop!).
func (b *mediaBridge) startLocalPreviewDecoder(ctx context.Context, exe string, dst *videoSurface) func([]byte) {
	if b == nil || dst == nil || exe == "" || ctx == nil {
		return nil
	}
	isSelfCam := dst == b.selfSurface
	vq := newVideoPacketQueue(16)
	b.wg.Go(func() {
		var gate h264SyncGate
		var nextSequence []byte
		for ctx.Err() == nil {
			var firstAU []byte
			for ctx.Err() == nil {
				p, ok := nextSequence, true
				nextSequence = nil
				if len(p) == 0 {
					p, ok = vq.pop(ctx)
				}
				if !ok {
					return
				}
				formatted, synced := gate.accept(p)
				if synced {
					firstAU = formatted
					break
				}
			}
			if len(firstAU) == 0 || ctx.Err() != nil {
				return
			}

			decCtx, decCancel := context.WithCancel(ctx)
			args := callVideoDecoderArgs()
			if isSelfCam {
				args = h264DecoderArgs(videoFilter)
			}
			cmd := mediaCommand(decCtx, exe, args...)
			stderr := &limitedBuffer{limit: 4096}
			cmd.Stderr = stderr
			pipe, err := cmd.StdinPipe()
			if err != nil {
				decCancel()
				b.setLastVideoErr(err.Error())
				gate.reset()
				return
			}
			out, err := cmd.StdoutPipe()
			if err == nil {
				err = startManagedCmd(cmd)
			}
			if err != nil {
				pipe.Close()
				if out != nil {
					out.Close()
				}
				decCancel()
				b.setLastVideoErr(err.Error())
				gate.reset()
				select {
				case <-ctx.Done():
					return
				case <-time.After(150 * time.Millisecond):
				}
				continue
			}
			b.trackProc(cmd)

			readerDone := make(chan struct{})
			go func() {
				defer close(readerDone)
				defer decCancel()
				if !isSelfCam {
					if err := dst.readCallFrames(decCtx, out, nil); err != nil && decCtx.Err() == nil {
						b.setLastVideoErr(err.Error())
					}
					return
				}
				_ = dst.readRGBAFrames(decCtx, out, nil, 0, func(frame []byte) bool {
					if b.paused.Load() {
						return false
					}
					ph, reason := detectPlaceholderCameraFrame(frame, videoWidth, videoHeight, b.activeCameraVirtual.Load())
					if b.paused.Load() || decCtx.Err() != nil {
						return false
					}
					b.setSelfCamPlaceholder(ph, reason)
					if !ph {
						b.updateSelfPreviewFrame(frame, videoWidth, videoHeight)
					}
					return !b.paused.Load()
				})
				if b.paused.Load() {
					dst.clearPending()
				}
			}()

			writeFailed := false
			if isSelfCam && b.paused.Load() {
				writeFailed = true
			} else if _, err := pipe.Write(firstAU); err != nil {
				writeFailed = true
			}
			for !writeFailed && decCtx.Err() == nil {
				if isSelfCam && b.paused.Load() {
					break
				}
				p, ok := vq.pop(decCtx)
				if !ok {
					break
				}
				if isSelfCam && b.paused.Load() {
					break
				}
				if !isSelfCam && gate.changesSequence(p) {
					nextSequence = p
					break
				}
				formatted, acceptOK := gate.accept(p)
				if !acceptOK {
					continue
				}
				if _, err := pipe.Write(formatted); err != nil {
					writeFailed = true
					break
				}
			}

			pipe.Close()
			decCancel()
			out.Close()
			_ = killMediaCmd(cmd)
			<-readerDone
			b.untrackProc(cmd)
			_ = finishManagedCmd(cmd)
			if msg := stderr.String(); msg != "" {
				b.setLastVideoErr(msg)
			}
			if ctx.Err() != nil {
				return
			}
			gate.reset()
			if len(nextSequence) > 0 {
				dst.clearPending()
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
	return func(p []byte) {
		if ctx.Err() == nil && len(p) > 0 {
			vq.push(p)
		}
	}
}

func (b *mediaBridge) prepare(cfg *zalo.MediaCallConfig) error {
	abort := func(err error) error {
		if b.stop != nil {
			b.stop()
		}
		b.killAllProcs()
		return err
	}
	exe, e := findFFmpeg()
	if e != nil {
		return abort(e)
	}
	b.ffmpegExe = exe
	b.ensureVideoChannels(cfg)

	var cam []string
	if cfg.IsVideo {
		var camName string
		cam, camName, e = cameraSourceWithNameFn(b.ctx, exe)
		if e != nil {
			// When answering "Trả lời không mở camera" (StartCameraPaused=true), allow
			// entering the video call even if no webcam is currently available; camera
			// resolution is deferred until the user explicitly turns the camera on.
			if !cfg.StartCameraPaused || errors.Is(e, context.Canceled) {
				return abort(e)
			}
			cam = nil
			e = nil
		} else {
			b.setActiveCamera(camName)
		}
	}
	if cfg.OpusInput, e = b.captureAudio(exe, []string{"-f", "s16le", "-ar", "16000", "-ac", "1", "-probesize", "2048", "-analyzeduration", "0", "-i", "pipe:0"}); e != nil {
		return abort(e)
	}
	if cfg.IsVideo {
		if err := b.cameraStreamInto(exe, cam, b.videoOut); err != nil {
			return abort(err)
		}
	}
	if cfg.OnOpus, e = b.play(exe, false); e != nil {
		return abort(e)
	}
	if cfg.IsVideo {
		rxFn, err := b.play(exe, true)
		if err != nil {
			return abort(err)
		}
		b.videoMu.Lock()
		b.videoRxFn = rxFn
		b.videoStarted = true
		b.videoMu.Unlock()
	}
	if err := b.ctx.Err(); err != nil {
		return abort(err)
	}
	b.preparedReal.Store(true)
	return nil
}
