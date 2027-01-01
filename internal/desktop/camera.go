package desktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"unicode"

	zalo "github.com/kami2k1/zalo-api"
)

var (
	enumerateCamerasFn     = cameraNames
	cameraSourceWithNameFn = cameraSourceWithName
	dshowTaggedVideoRe     = regexp.MustCompile(`"([^"\r\n]+)"\s+\(video\)`)
	dshowQuotedNameRe      = regexp.MustCompile(`"([^"\r\n]+)"`)
)

const placeholderCamOverlayText = "Camera ảo chưa phát hình"

func cameraNameTokens(low string) []string {
	return strings.FieldsFunc(low, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// isExcludedCameraName filters out non-RGB biometric/IR/depth sensors that
// cannot produce a standard color video stream (e.g. Windows Hello IR cameras,
// RealSense/Kinect depth streams).
func isExcludedCameraName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	for _, sub := range []string{
		"ir camera",
		"infrared",
		"windows hello",
		"depth camera",
		"depth sensor",
		"realsense depth",
		"kinect depth",
		"tof camera",
		"face unlock",
		"biometric",
	} {
		if strings.Contains(low, sub) {
			return true
		}
	}
	for _, tok := range cameraNameTokens(low) {
		switch tok {
		case "ir", "depth", "infrared", "tof":
			return true
		}
	}
	return false
}

// isVirtualCameraName identifies known software/virtual camera drivers so
// physical webcams are always ranked ahead of them by default.
func isVirtualCameraName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, sub := range []string{
		"vtubestudio",
		"vtube studio",
		"obs virtual",
		"obs-camera",
		"obs camera",
		"snap camera",
		"snapcamera",
		"manycam",
		"unitycapture",
		"unity capture",
		"unity video capture",
		"virtual camera",
		"virtual cam",
		"virtualcam",
		"vcam",
		"xsplit",
		"chromacam",
		"mmhmm",
		"nvidia broadcast",
		"droidcam",
		"iriun",
		"epoccam",
		"camo",
		"ndi video",
		"spoutcam",
		"animaze",
		"prprlive",
		"facerig",
		"vsee",
		"loopback",
		"fake video",
	} {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return false
}

// rankCameraNames filters out IR/depth cameras, deduplicates entries, and
// orders physical webcams strictly ahead of virtual cameras while preserving
// OS order within each tier.
func rankCameraNames(names []string) []string {
	var physical, virtual []string
	seen := make(map[string]struct{}, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" || isExcludedCameraName(name) {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if isVirtualCameraName(name) {
			virtual = append(virtual, name)
		} else {
			physical = append(physical, name)
		}
	}
	return append(physical, virtual...)
}

// detectPlaceholderCameraFrame detects idle/standby placeholder frames emitted
// by virtual cameras (such as UnityCapture/VTubeStudioCam's #7FFF00 neon-green
// standby card or flat/black idle test cards) while returning false immediately
// once real video pixels arrive.
func detectPlaceholderCameraFrame(rgba []byte, w, h int, isVirtualCam bool) (bool, string) {
	if w <= 0 || h <= 0 || len(rgba) < w*h*4 {
		return false, ""
	}
	stepX := max(1, w/64)
	stepY := max(1, h/36)
	startX, endX := 0, w
	startY, endY := 0, h
	if w > 8 && h > 8 {
		startX, endX = 2, w-2
		startY, endY = 2, h-2
	}

	var hist [4096]uint16
	total := 0
	nonBlack := 0
	neonGreen := 0
	for y := startY; y < endY; y += stepY {
		rowOff := y * w * 4
		for x := startX; x < endX; x += stepX {
			off := rowOff + x*4
			r, g, b := int(rgba[off]), int(rgba[off+1]), int(rgba[off+2])
			total++
			if r <= 6 && g <= 6 && b <= 6 {
				continue
			}
			nonBlack++
			// UnityCapture #7FFF00 diagonal stripes (and pure chroma-key neon green).
			if (g >= 205 && b <= 55 && r >= 75 && r <= 185) || (g >= 220 && r <= 40 && b <= 40) {
				neonGreen++
			}
			bin := ((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4)
			if hist[bin] < 0xffff {
				hist[bin]++
			}
		}
	}
	if total == 0 {
		return false, ""
	}
	// UnityCapture neon-green standby screen (even if driver was renamed).
	if nonBlack >= 16 && neonGreen*100/nonBlack >= 70 {
		return true, placeholderCamOverlayText
	}
	if !isVirtualCam {
		return false, ""
	}
	// Idle virtual camera emitting pure black standby frames.
	if nonBlack*100/total <= 2 {
		return true, placeholderCamOverlayText
	}
	// Flat single-color virtual camera standby card (e.g. OBS idle dark-blue + small logo).
	if nonBlack >= 32 {
		modeBin := 0
		var modeCnt uint16
		for i, c := range hist {
			if c > modeCnt {
				modeCnt = c
				modeBin = i
			}
		}
		mr, mg, mb := (modeBin>>8)&0xf, (modeBin>>4)&0xf, modeBin&0xf
		cluster := 0
		for dr := -1; dr <= 1; dr++ {
			nr := mr + dr
			if nr < 0 || nr > 15 {
				continue
			}
			for dg := -1; dg <= 1; dg++ {
				ng := mg + dg
				if ng < 0 || ng > 15 {
					continue
				}
				for db := -1; db <= 1; db++ {
					nb := mb + db
					if nb < 0 || nb > 15 {
						continue
					}
					cluster += int(hist[(nr<<8)|(ng<<4)|nb])
				}
			}
		}
		if cluster*100/nonBlack >= 90 {
			return true, placeholderCamOverlayText
		}
	}
	return false, ""
}

// parseDirectShowVideoDevices parses FFmpeg DirectShow `-list_devices true`
// output across both modern (`"Name" (video)`) and legacy section-header
// (`DirectShow video devices`) formats while skipping audio and alternative
// device-path lines.
func parseDirectShowVideoDevices(out []byte) []string {
	var names []string
	seen := make(map[string]struct{})
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, dup := seen[name]; dup {
			return
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}

	inVideoSection := false
	scanner := bufio.NewScanner(bytes.NewReader(out))
	for scanner.Scan() {
		line := scanner.Text()
		lower := strings.ToLower(line)
		if strings.Contains(lower, "directshow video devices") {
			inVideoSection = true
			continue
		}
		if strings.Contains(lower, "directshow audio devices") {
			inVideoSection = false
			continue
		}
		if strings.Contains(lower, "alternative name") {
			continue
		}
		if m := dshowTaggedVideoRe.FindStringSubmatch(line); len(m) == 2 {
			add(m[1])
			continue
		}
		if inVideoSection {
			if strings.Contains(lower, "(audio)") || strings.Contains(lower, "(none)") {
				continue
			}
			if m := dshowQuotedNameRe.FindStringSubmatch(line); len(m) == 2 {
				add(m[1])
			}
		}
	}
	return rankCameraNames(names)
}

// parseV4L2Devices validates Linux `/dev/video<N>` device paths, deduplicates
// them, and sorts numerically by device index so `/dev/video2` precedes `/dev/video10`.
func parseV4L2Devices(paths []string) []string {
	type devEntry struct {
		path string
		idx  int
	}
	seen := make(map[string]struct{}, len(paths))
	entries := make([]devEntry, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		// Accept POSIX-style paths even when tested on Windows.
		base := p
		if slash := strings.LastIndexAny(p, `/\`); slash >= 0 {
			base = p[slash+1:]
		} else {
			base = filepath.Base(p)
		}
		if !strings.HasPrefix(base, "video") {
			continue
		}
		numStr := strings.TrimPrefix(base, "video")
		if numStr == "" {
			continue
		}
		idx, err := strconv.Atoi(numStr)
		if err != nil || idx < 0 {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		entries = append(entries, devEntry{path: p, idx: idx})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].idx != entries[j].idx {
			return entries[i].idx < entries[j].idx
		}
		return entries[i].path < entries[j].path
	})
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.path
	}
	return out
}

func selectCameraName(names []string, preferred string) (string, error) {
	if len(names) == 0 {
		return "", ErrCameraUnavailable
	}
	if preferred == "" {
		ranked := rankCameraNames(names)
		if len(ranked) == 0 {
			return "", ErrCameraUnavailable
		}
		return ranked[0], nil
	}
	if !slices.Contains(names, preferred) {
		return "", ErrSelectedCameraUnavailable
	}
	return preferred, nil
}

func cameraSettings() {
	cameraSettingsWithBack(soundSettings)
}

func cameraSettingsWithBack(back func()) {
	d := newSheet("Camera", back)
	reopen := func() { cameraSettingsWithBack(back) }
	cfg := selectedAudio()
	var options []string
	d.add("icon-outline-video", "Xem trước camera", "Mở khung hình trực tiếp từ camera đang chọn", func() {
		openCameraPreviewSheet(reopen)
	})
	add := func(name string) {
		camName := name
		title, detail := camName, ""
		if camName == "" {
			title = "Mặc định của hệ thống"
		}
		isVirt := camName != "" && isVirtualCameraName(camName)
		if cfg.Camera == camName {
			if isVirt {
				detail = "Đang chọn · Camera ảo"
			} else {
				detail = "Đang chọn"
			}
		} else if isVirt {
			detail = "Camera ảo"
		}
		d.add("icon-outline-video", title, detail, func() {
			status := chooseCallCamera(activeCall, options, camName)
			if back != nil {
				back()
			} else {
				soundSettings()
			}
			notice(status)
		})
	}
	add("")
	d.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		exe, e := findFFmpeg()
		if e != nil {
			return func() { d.status = "Cần FFmpeg để sử dụng camera" }, nil
		}
		names, e := enumerateCamerasFn(ctx, exe)
		return func() {
			ranked := rankCameraNames(names)
			options = ranked
			if e != nil || len(ranked) == 0 {
				d.status = "Không tìm thấy camera"
				return
			}
			for _, name := range ranked {
				add(name)
			}
		}, nil
	})
}

var (
	camPreviewActiveFlag atomic.Bool
	camPreviewSourceFn   = cameraSource
)

func cameraPreviewActive() bool {
	return camPreviewActiveFlag.Load()
}

type cameraPreviewPanel struct {
	mu                sync.Mutex
	ctx               context.Context
	cancel            context.CancelFunc
	cmd               *exec.Cmd
	surface           *videoSurface
	status            string
	activeCamera      string
	activeVirtual     bool
	placeholder       atomic.Bool
	placeholderReason string
	done              chan struct{}
	closed            bool
}

func openCameraPreviewSheet(back func()) {
	d := newSheet("Xem trước camera", back)
	panel := newCameraPreviewPanel()
	d.panel = panel
	panel.start()
}

func newCameraPreviewPanel() *cameraPreviewPanel {
	return &cameraPreviewPanel{
		surface: newVideoSurface(),
		status:  "Đang mở camera…",
	}
}

func (p *cameraPreviewPanel) start() {
	if p == nil {
		return
	}
	if local != nil || isHeadlessAudioEnv() {
		p.mu.Lock()
		p.status = "Chế độ mô phỏng ngoại tuyến — camera thật không được mở"
		p.mu.Unlock()
		camPreviewActiveFlag.Store(true)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	p.mu.Lock()
	p.ctx = ctx
	p.cancel = cancel
	p.done = done
	p.mu.Unlock()
	camPreviewActiveFlag.Store(true)

	go func() {
		defer close(done)
		defer camPreviewActiveFlag.Store(false)
		exe, err := findFFmpeg()
		if err != nil {
			p.mu.Lock()
			p.status = classifyCallDeviceError(err, true)
			p.mu.Unlock()
			wakeUI()
			return
		}
		src, err := camPreviewSourceFn(ctx, exe)
		if err != nil {
			p.mu.Lock()
			p.status = classifyCallDeviceError(err, true)
			p.mu.Unlock()
			wakeUI()
			return
		}
		camName := cameraNameFromArgs(src)
		if camName == "" {
			camName = selectedAudio().Camera
		}
		isVirt := isVirtualCameraName(camName)
		p.mu.Lock()
		p.activeCamera = camName
		p.activeVirtual = isVirt
		p.mu.Unlock()
		args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, src...)
		args = append(args, "-an", "-vf", "fps=20,"+videoFilter, "-pix_fmt", "rgba", "-f", "rawvideo", "pipe:1")
		cmd := mediaCommand(ctx, exe, args...)
		stderr := &limitedBuffer{limit: 4096}
		cmd.Stderr = stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			p.mu.Lock()
			p.status = "Không mở được luồng xem trước camera"
			p.mu.Unlock()
			wakeUI()
			return
		}
		if err = startManagedCmd(cmd); err != nil {
			out.Close()
			p.mu.Lock()
			p.status = classifyCallDeviceError(err, true)
			p.mu.Unlock()
			wakeUI()
			return
		}
		p.mu.Lock()
		p.cmd = cmd
		p.status = ""
		p.mu.Unlock()
		wakeUI()
		_ = p.surface.readRGBAFrames(ctx, out, nil, 0, func(frame []byte) bool {
			ph, reason := detectPlaceholderCameraFrame(frame, videoWidth, videoHeight, isVirt)
			prev := p.placeholder.Swap(ph)
			p.mu.Lock()
			prevReason := p.placeholderReason
			p.placeholderReason = reason
			p.mu.Unlock()
			if prev != ph || prevReason != reason {
				wakeUI()
			}
			return true
		})
		out.Close()
		_ = killMediaCmd(cmd)
		_ = finishManagedCmd(cmd)
		p.mu.Lock()
		p.cmd = nil
		p.mu.Unlock()
	}()
}

func (p *cameraPreviewPanel) bounds() (int, int, int, int) {
	w := min(480, max(320, W-32))
	h := 340
	return (W - w) / 2, (H - h) / 2, w, h
}

func (p *cameraPreviewPanel) draw(d *deskSheet) {
	pal := theme
	x, y, w, h := p.bounds()
	tint(0, 0, W, H, pal.scrim.rgb, pal.scrim.a)
	box(x-1, y-1, w+2, h+2, sheetModalR+1, pal.border)
	box(x, y, w, h, sheetModalR, pal.bg)
	fill(x, y+sheetHeaderH, w, 1, pal.lightLine)
	if d.goBack != nil {
		ico("Chevron_Left_24_Line", x+22, y+sheetHeaderH/2, 18, pal.iconPrimary)
	}
	str(x+44, y+sheetHeaderH/2, 16, d.title, pal.fg, 1)
	ico("Close_24_Line", x+w-22, y+sheetHeaderH/2, 18, pal.iconPrimary)

	sx, sy, sw, sh := x+18, y+sheetHeaderH+14, w-36, h-sheetHeaderH-86
	box(sx, sy, sw, sh, 8, callWinStage)
	isPlaceholder := p.placeholder.Load()
	if isPlaceholder || !drawVideoSurface(p.surface, sx, sy, sw, sh, true, true) {
		p.mu.Lock()
		st := p.status
		phReason := p.placeholderReason
		p.mu.Unlock()
		if isPlaceholder {
			ico("videocall_video_off", sx+sw/2, sy+sh/2-14, 34, callWinAmber)
			if phReason == "" {
				phReason = placeholderCamOverlayText
			}
			st = phReason
		} else {
			ico("icon-outline-video", sx+sw/2, sy+sh/2-14, 34, callWinSub)
			if st == "" {
				st = "Đang chờ khung hình camera…"
			}
		}
		center(sx+sw/2, sy+sh/2+24, 12, trim(st, sw-24, 12, 0), callWinSub, 0)
	}

	devName := selectedAudio().Camera
	p.mu.Lock()
	activeCam := p.activeCamera
	p.mu.Unlock()
	if devName == "" {
		if activeCam != "" {
			devName = fmt.Sprintf("Mặc định (%s)", activeCam)
		} else {
			devName = "Mặc định của hệ thống"
		}
	}
	str(x+18, y+h-34, 13, trim(fmt.Sprintf("Camera: %s", devName), w-128, 13, 0), pal.sub, 0)
	box(x+w-102, y+h-50, 84, 32, 6, pal.btnPrimary)
	center(x+w-60, y+h-34, 13, "Đóng", pal.btnPrimaryFG, 1)
}

func (p *cameraPreviewPanel) click(d *deskSheet, mx, my int, right bool) {
	if right {
		return
	}
	x, y, w, h := p.bounds()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		d.close(false)
		return
	}
	if my < y+sheetHeaderH {
		if mx < x+44 && d.goBack != nil {
			d.close(true)
			return
		}
		if mx >= x+w-44 {
			d.close(false)
			return
		}
		return
	}
	if my >= y+h-50 && my <= y+h-18 && mx >= x+w-102 && mx <= x+w-18 {
		d.close(true)
	}
}

func (p *cameraPreviewPanel) scroll(*deskSheet, int) {}
func (p *cameraPreviewPanel) key(d *deskSheet, code int, _ bool) bool {
	if code == 27 {
		d.close(true)
		return true
	}
	return false
}
func (p *cameraPreviewPanel) onInput(*deskSheet) {}
func (p *cameraPreviewPanel) poll(*deskSheet) bool {
	if p == nil || p.surface == nil {
		return false
	}
	return p.surface.collect()
}
func (p *cameraPreviewPanel) animating() bool {
	return cameraPreviewActive()
}
func (p *cameraPreviewPanel) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	cancel := p.cancel
	cmd := p.cmd
	done := p.done
	p.mu.Unlock()
	camPreviewActiveFlag.Store(false)
	if cancel != nil {
		cancel()
	}
	_ = killMediaCmd(cmd)
	if done != nil {
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	}
	if p.surface != nil {
		p.surface.destroy()
	}
}

func cameraNameFromArgs(src []string) string {
	for i := 0; i+1 < len(src); i++ {
		if src[i] == "-i" {
			val := strings.TrimSpace(src[i+1])
			if strings.HasPrefix(strings.ToLower(val), "video=") {
				return strings.TrimSpace(val[len("video="):])
			}
			return val
		}
	}
	return ""
}

func cameraSourceWithName(ctx context.Context, exe string) ([]string, string, error) {
	names, e := enumerateCamerasFn(ctx, exe)
	if e != nil || len(names) == 0 {
		if e != nil && errors.Is(e, context.Canceled) {
			return nil, "", e
		}
		return nil, "", ErrCameraUnavailable
	}
	selected, err := selectCameraName(names, selectedAudio().Camera)
	if err != nil {
		return nil, "", err
	}
	return cameraArgs(selected), selected, nil
}

func cameraSource(ctx context.Context, exe string) ([]string, error) {
	args, _, err := cameraSourceWithName(ctx, exe)
	return args, err
}

func (b *mediaBridge) ensureCameraChan() chan struct{} {
	b.cameraMu.Lock()
	if b.cameraChanged == nil {
		b.cameraChanged = make(chan struct{}, 1)
	}
	ch := b.cameraChanged
	b.cameraMu.Unlock()
	return ch
}

func (b *mediaBridge) setCameraPaused(paused bool) {
	if b == nil {
		return
	}
	b.cameraMu.Lock()
	if b.cameraChanged == nil {
		b.cameraChanged = make(chan struct{}, 1)
	}
	ch := b.cameraChanged
	b.paused.Store(paused)
	if paused {
		b.cameraGeneration++
		b.discardCameraFramesLocked()
	}
	stop := b.cameraStop
	cmd := b.cameraCmd
	b.cameraMu.Unlock()
	if paused {
		if stop != nil {
			stop()
		}
		_ = killMediaCmd(cmd)
		b.clearSelfPreview()
	}
	select {
	case ch <- struct{}{}:
	default:
	}
	wakeUI()
}

func (b *mediaBridge) toggleCamera() {
	if b == nil {
		return
	}
	b.cameraMu.Lock()
	next := !b.paused.Load()
	b.paused.Store(next)
	if next {
		b.cameraGeneration++
		b.discardCameraFramesLocked()
	}
	if b.cameraChanged == nil {
		b.cameraChanged = make(chan struct{}, 1)
	}
	ch := b.cameraChanged
	stop := b.cameraStop
	cmd := b.cameraCmd
	b.cameraMu.Unlock()
	if next {
		if stop != nil {
			stop()
		}
		_ = killMediaCmd(cmd)
		b.clearSelfPreview()
	}
	select {
	case ch <- struct{}{}:
	default:
	}
	wakeUI()
}

func (b *mediaBridge) hotSwapCamera() bool {
	if b == nil || !b.preparedReal.Load() || b.ctx == nil || b.ctx.Err() != nil {
		return false
	}
	b.videoMu.Lock()
	started := b.videoStarted
	exe := b.ffmpegExe
	b.videoMu.Unlock()
	if !started || exe == "" {
		return false
	}
	cam, camName, err := cameraSourceWithNameFn(b.ctx, exe)
	if err != nil {
		return false
	}
	return b.switchCameraSource(cam, camName)
}

// A recent menu enumeration already resolved this source. Do not launch a
// second blocking device scan on the call window's input thread.
func (b *mediaBridge) switchCameraSource(cam []string, camName string) bool {
	if b == nil || !b.preparedReal.Load() || b.ctx == nil || b.ctx.Err() != nil || len(cam) == 0 {
		return false
	}
	b.videoMu.Lock()
	ready := b.videoStarted && b.ffmpegExe != ""
	b.videoMu.Unlock()
	if !ready {
		return false
	}
	b.setSelfCamPlaceholder(false, "")
	b.cameraMu.Lock()
	b.cameraGeneration++
	b.activeCamera = camName
	b.activeCameraVirtual.Store(isVirtualCameraName(camName))
	b.cameraSrc = slices.Clone(cam)
	b.discardCameraFramesLocked()
	b.cameraSwapping.Store(b.cameraStop != nil)
	if b.cameraChanged == nil {
		b.cameraChanged = make(chan struct{}, 1)
	}
	ch := b.cameraChanged
	stop := b.cameraStop
	cmd := b.cameraCmd
	b.cameraMu.Unlock()
	if stop != nil {
		stop()
	}
	_ = killMediaCmd(cmd)
	select {
	case ch <- struct{}{}:
	default:
	}
	return true
}

func (b *mediaBridge) cameraActive() bool {
	if b == nil {
		return false
	}
	return b.cameraRunning.Load()
}

// A callback may already be decoding a preview when its source is canceled.
// Check its generation under the same lock that drains the bounded queue.
func (b *mediaBridge) offerCameraPacket(generation uint64, frames chan []byte, packet []byte) {
	b.cameraMu.Lock()
	defer b.cameraMu.Unlock()
	if generation == b.cameraGeneration && !b.paused.Load() && !b.screenRunning.Load() && b.connected.Load() {
		offerVideoPacket(frames, packet)
	}
}

func (b *mediaBridge) discardCameraFramesLocked() {
	if b.screenRunning.Load() {
		return
	}
	defer b.invalidateVideoSource()
	for {
		select {
		case _, ok := <-b.cameraFrames:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

// Keep the same input channel for the core session. Stopping the camera
// terminates its device process immediately, releases the OS camera handle,
// and drains queued frames before any subsequent capture begins.
func (b *mediaBridge) cameraStream(exe string, src []string) (<-chan []byte, error) {
	frames := make(chan []byte, 3)
	if err := b.cameraStreamInto(exe, src, frames); err != nil {
		return nil, err
	}
	return frames, nil
}

func (b *mediaBridge) cameraStreamInto(exe string, src []string, frames chan []byte) error {
	if frames == nil {
		frames = make(chan []byte, 3)
	}
	b.cameraMu.Lock()
	b.cameraFrames = frames
	b.cameraSrc = slices.Clone(src)
	if b.activeCamera == "" {
		if name := cameraNameFromArgs(src); name != "" {
			b.activeCamera = name
			b.activeCameraVirtual.Store(isVirtualCameraName(name))
		}
	}
	b.cameraMu.Unlock()
	ready := make(chan struct{})
	var signaledReady atomic.Bool
	var started sync.Once
	signal := func() {
		started.Do(func() {
			signaledReady.Store(true)
			close(ready)
		})
	}
	changed := b.ensureCameraChan()
	b.wg.Go(func() {
		consecutiveErrs := 0
		for b.ctx.Err() == nil {
			b.cameraMu.Lock()
			if b.paused.Load() {
				b.cameraMu.Unlock()
				consecutiveErrs = 0
				b.clearSelfPreview()
				signal()
				select {
				case <-b.ctx.Done():
					return
				case <-changed:
					continue
				}
			}
			generation := b.cameraGeneration
			curSrc := slices.Clone(b.cameraSrc)
			b.cameraMu.Unlock()

			if len(curSrc) == 0 {
				cam, camName, resolveErr := cameraSourceWithNameFn(b.ctx, exe)
				b.cameraMu.Lock()
				if generation != b.cameraGeneration || b.paused.Load() || b.ctx.Err() != nil {
					b.cameraMu.Unlock()
					continue
				}
				if resolveErr != nil || len(cam) == 0 {
					if signaledReady.Load() {
						b.paused.Store(true)
					}
					b.cameraMu.Unlock()
					if resolveErr == nil {
						resolveErr = ErrCameraUnavailable
					}
					if !signaledReady.Load() {
						b.fail()
						return
					}
					b.clearSelfPreview()
					b.notifyCameraError(resolveErr)
					continue
				}
				b.activeCamera = camName
				b.activeCameraVirtual.Store(isVirtualCameraName(camName))
				b.cameraSrc = slices.Clone(cam)
				curSrc = slices.Clone(cam)
				b.cameraMu.Unlock()
			}

			b.cameraMu.Lock()
			if b.paused.Load() || generation != b.cameraGeneration {
				b.cameraMu.Unlock()
				continue
			}
			ctx, stop := context.WithCancel(b.ctx)
			b.cameraStop = stop
			b.cameraMu.Unlock()

			cmd := mediaCommand(ctx, exe, captureArgs(curSrc, true)...)
			stderr := &limitedBuffer{limit: 4096}
			cmd.Stderr = stderr
			out, e := cmd.StdoutPipe()
			if e == nil {
				e = startManagedCmd(cmd)
			}
			if e == nil {
				b.cameraMu.Lock()
				b.cameraCmd = cmd
				shouldAbort := generation != b.cameraGeneration || b.paused.Load() || ctx.Err() != nil
				b.cameraMu.Unlock()
				b.trackProc(cmd)
				b.cameraRunning.Store(true)

				var previewFeed func([]byte)
				if !shouldAbort && b.selfSurface != nil {
					previewFeed = b.startLocalPreviewDecoder(ctx, exe, b.selfSurface)
				}

				if shouldAbort {
					stop()
					_ = killMediaCmd(cmd)
				} else {
					_ = zalo.ReadVideoStream(out, func(packet []byte) bool {
						if ctx.Err() != nil || b.paused.Load() || b.ctx.Err() != nil {
							return false
						}
						consecutiveErrs = 0
						signal()
						if previewFeed != nil {
							previewFeed(packet)
						}
						b.offerCameraPacket(generation, frames, packet)
						return true
					})
				}

				swapped := b.cameraSwapping.Swap(false)
				interrupted := swapped || ctx.Err() != nil || b.paused.Load() || b.ctx.Err() != nil
				out.Close()
				stop()
				_ = killMediaCmd(cmd)
				_ = finishManagedCmd(cmd)
				if msg := stderr.String(); msg != "" {
					b.setLastVideoErr(msg)
				}
				b.untrackProc(cmd)
				b.cameraRunning.Store(false)

				b.cameraMu.Lock()
				b.cameraCmd = nil
				b.cameraStop = nil
				b.cameraMu.Unlock()

				if b.paused.Load() {
					b.clearSelfPreview()
				}
				if !interrupted {
					if signaledReady.Load() {
						consecutiveErrs++
						if consecutiveErrs <= 2 {
							if consecutiveErrs == 2 {
								b.cameraMu.Lock()
								b.cameraSrc = nil
								b.cameraMu.Unlock()
							}
							timer := time.NewTimer(180 * time.Millisecond)
							select {
							case <-b.ctx.Done():
								timer.Stop()
								return
							case <-changed:
								timer.Stop()
							case <-timer.C:
							}
							continue
						}
						b.paused.Store(true)
						b.clearSelfPreview()
						b.notifyCameraError(ErrCameraUnavailable)
						continue
					}
					b.fail()
					return
				}
			} else {
				if out != nil {
					out.Close()
				}
				if msg := stderr.String(); msg != "" {
					b.setLastVideoErr(msg)
				}
				swapped := b.cameraSwapping.Swap(false)
				interrupted := swapped || ctx.Err() != nil || b.paused.Load() || b.ctx.Err() != nil
				stop()
				b.cameraMu.Lock()
				b.cameraCmd = nil
				b.cameraStop = nil
				b.cameraMu.Unlock()
				if !interrupted {
					if signaledReady.Load() {
						consecutiveErrs++
						if consecutiveErrs <= 2 {
							if consecutiveErrs == 2 {
								b.cameraMu.Lock()
								b.cameraSrc = nil
								b.cameraMu.Unlock()
							}
							timer := time.NewTimer(180 * time.Millisecond)
							select {
							case <-b.ctx.Done():
								timer.Stop()
								return
							case <-changed:
								timer.Stop()
							case <-timer.C:
							}
							continue
						}
						b.paused.Store(true)
						b.clearSelfPreview()
						b.notifyCameraError(e)
						continue
					}
					b.fail()
					return
				}
			}
			b.cameraMu.Lock()
			if generation == b.cameraGeneration {
				b.discardCameraFramesLocked()
			}
			b.cameraMu.Unlock()
		}
	})
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case <-ready:
		return nil
	case <-b.ctx.Done():
		return b.ctx.Err()
	case <-timer.C:
		if b.stop != nil {
			b.stop()
		}
		b.killAllProcs()
		return errors.New("camera timeout")
	}
}
