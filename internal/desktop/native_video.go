package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	videoWidth          = 768
	videoHeight         = 432
	videoBytes          = videoWidth * videoHeight * 4
	videoFilter         = "scale=768:432:force_original_aspect_ratio=decrease:force_divisible_by=2,pad=768:432:(ow-iw)/2:(oh-ih)/2:black,setsar=1"
	videoFPS            = 24
	avSyncDropThreshold = 80 * time.Millisecond
	clipSeekStep        = 5 * time.Second
)

type posterFrame struct {
	Width  int
	Height int
	RGBA   []byte
}

// Fixed-size clips and camera posters use RGBA. Call streams carry their
// actual raster in a YUV4MPEG header, so a desktop never goes through the
// 768x432 clip conversion. A frame owns its buffer until SDL releases it.
type videoLayout struct {
	w, h   int
	format uint32
}

var clipLayout = videoLayout{videoWidth, videoHeight, rgba32}

type surfaceFrame struct {
	layout videoLayout
	pixels []byte
}

type videoSurface struct {
	pending     chan surfaceFrame
	free        chan []byte
	texture     uintptr // The SDL thread owns the texture and retained frame.
	texRenderer uintptr
	last        surfaceFrame
	frames      atomic.Int64
}

func newVideoSurface() *videoSurface {
	return &videoSurface{pending: make(chan surfaceFrame, 1), free: make(chan []byte, 3)}
}

func (v *videoSurface) buffer(size int) []byte {
	for {
		select {
		case b := <-v.free:
			if cap(b) == size {
				return b[:size]
			}
		default:
			return make([]byte, size)
		}
	}
}

func (v *videoSurface) recycle(buf []byte) {
	if v == nil || len(buf) == 0 {
		return
	}
	select {
	case v.free <- buf:
	default:
	}
}

func (v *videoSurface) clearPending() {
	if v == nil {
		return
	}
	for {
		select {
		case old := <-v.pending:
			v.recycle(old.pixels)
		default:
			return
		}
	}
}

func (v *videoSurface) publish(frame surfaceFrame) bool {
	select {
	case old := <-v.pending:
		v.recycle(old.pixels)
	default:
	}
	select {
	case v.pending <- frame:
		v.frames.Add(1)
		wakeUI()
		return true
	default:
		v.recycle(frame.pixels)
		return false
	}
}

func (v *videoSurface) setPoster(rgba []byte) bool {
	if v == nil || len(rgba) != videoBytes {
		return false
	}
	buf := v.buffer(videoBytes)
	copy(buf, rgba)
	return v.publish(surfaceFrame{clipLayout, buf})
}

// inspect sees the complete camera frame before the buffer moves to SDL.
// It must not retain the slice and can reject a frame on pause.
func (v *videoSurface) readRGBAFrames(ctx context.Context, r io.Reader, clock *transport, startAt time.Duration, inspect func([]byte) bool) error {
	frameNo := 0
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		buf := v.buffer(videoBytes)
		_, err := io.ReadFull(r, buf)
		if err == io.EOF && frameNo > 0 {
			v.recycle(buf)
			return nil
		}
		if err != nil {
			v.recycle(buf)
			return err
		}
		if clock != nil {
			if e := clock.begin(ctx); e != nil {
				v.recycle(buf)
				return e
			}
			target := startAt + time.Duration(frameNo)*time.Second/videoFPS
			// Show frame 0 immediately (acts as poster/seek-target frame even while paused).
			if frameNo > 0 {
				if e := clock.until(ctx, target); e != nil {
					v.recycle(buf)
					return e
				}
			}
		}
		frameNo++
		if err := ctx.Err(); err != nil {
			v.recycle(buf)
			return err
		}
		if inspect != nil && !inspect(buf) {
			v.recycle(buf)
			continue
		}
		if err := ctx.Err(); err != nil {
			v.recycle(buf)
			return err
		}
		v.publish(surfaceFrame{clipLayout, buf})
	}
}

// A renderer change needs one upload of the retained frame. During normal
// playback reuse both the texture and the previous frame's storage.
func (v *videoSurface) upload(f surfaceFrame) bool {
	l := f.layout
	if v == nil || renderer == 0 || len(f.pixels) == 0 || len(f.pixels) != l.size() {
		return false
	}
	replace := v.texture == 0 || (v.texRenderer != 0 && v.texRenderer != renderer) || l != v.last.layout
	tex := v.texture
	if replace {
		if api.CreateTexture == nil {
			return false
		}
		tex = api.CreateTexture(renderer, l.format, 1, int32(l.w), int32(l.h))
		if tex == 0 {
			return false
		}
	}
	ok := false
	stride := int32(l.w)
	if l.format == iyuv {
		y := l.w * l.h
		ok = api.UpdateYUVTexture != nil && api.UpdateYUVTexture(tex, nil, &f.pixels[0], stride, &f.pixels[y], stride/2, &f.pixels[y+y/4], stride/2) == 0
	} else {
		ok = api.UpdateTexture != nil && api.UpdateTexture(tex, nil, &f.pixels[0], stride*4) == 0
	}
	if !ok {
		if replace && api.DestroyTexture != nil {
			api.DestroyTexture(tex)
		}
		return false
	}
	if replace {
		v.destroyTextureOnly()
	}
	v.texture, v.texRenderer = tex, renderer
	return true
}

func (v *videoSurface) ensureTextureForCurrentRenderer() bool {
	if v == nil || renderer == 0 {
		return false
	}
	if v.texture != 0 && (v.texRenderer == 0 || v.texRenderer == renderer) {
		v.texRenderer = renderer
		return true
	}
	return v.upload(v.last)
}

func (v *videoSurface) collect() bool {
	if v == nil || renderer == 0 {
		return false
	}
	select {
	case frame := <-v.pending:
		if !v.upload(frame) {
			v.recycle(frame.pixels)
			return false
		}
		old := v.last
		v.last = frame
		v.recycle(old.pixels)
		return true
	default:
		return v.texRenderer != renderer && len(v.last.pixels) > 0 && v.ensureTextureForCurrentRenderer()
	}
}

func (v *videoSurface) dimensions() (int, int) {
	if v.last.layout.w > 0 && v.last.layout.h > 0 {
		return v.last.layout.w, v.last.layout.h
	}
	return videoWidth, videoHeight
}

func (v *videoSurface) draw(x, y, w, h int) bool {
	_, ok := v.drawFit(x, y, w, h)
	return ok
}

func (v *videoSurface) drawFit(x, y, w, h int) (image.Rectangle, bool) {
	if v == nil || renderer == 0 || w < 1 || h < 1 {
		return image.Rectangle{}, false
	}
	if !v.ensureTextureForCurrentRenderer() {
		return image.Rectangle{}, false
	}
	width, height := v.dimensions()
	tw := max(1, min(w, h*width/height))
	th := max(1, tw*height/width)
	rx, ry := x+(w-tw)/2, y+(h-th)/2
	dest := rr(rx, ry, tw, th)
	if api.RenderCopy(renderer, v.texture, nil, &dest) != 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(rx, ry, rx+tw, ry+th), true
}

func speakerIconForVolume(vol int, muted bool) string {
	if muted || vol <= 0 {
		return "SpeakerOff_24_Filled"
	}
	if vol <= 50 {
		return "Speaker_s1_24_Filled"
	}
	return "Speaker_s2_24_Filled"
}

func (v *videoSurface) destroyTextureOnly() {
	if v == nil || v.texture == 0 {
		return
	}
	if (renderer != 0 || v.texRenderer != 0) && api.DestroyTexture != nil {
		api.DestroyTexture(v.texture)
	}
	v.texture = 0
	v.texRenderer = 0
}

func (v *videoSurface) destroy() {
	if v == nil {
		return
	}
	v.clearPending()
	v.destroyTextureOnly()
	v.last = surfaceFrame{}
	for {
		select {
		case <-v.free:
		default:
			return
		}
	}
}

// Playback and a call use the same SDL surfaces. FFmpeg only decodes bytes
// from pipes and cannot open external URLs referenced by incoming content.
type transport struct {
	mu            sync.Mutex
	started, held time.Time
	offset        time.Duration
	duration      time.Duration
	paused, muted atomic.Bool
	volInit       atomic.Bool
	volPct        atomic.Int32
	lastVol       atomic.Int32
	level         atomic.Int32
	audioPlayedNS atomic.Int64
	audioActive   atomic.Bool
}

var viewerVideoVolume = 100

func (t *transport) volume() int {
	if t == nil {
		return 100
	}
	if !t.volInit.Load() {
		if t.muted.Load() {
			return 0
		}
		return 100
	}
	if t.muted.Load() {
		return 0
	}
	return int(t.volPct.Load())
}

func (t *transport) setVolume(pct int) {
	if t == nil {
		return
	}
	pct = max(0, min(100, pct))
	t.volInit.Store(true)
	t.volPct.Store(int32(pct))
	if pct == 0 {
		t.muted.Store(true)
	} else {
		t.lastVol.Store(int32(pct))
		t.muted.Store(false)
	}
}

func (t *transport) volumeGain() float64 {
	if t == nil {
		return 1.0
	}
	if t.muted.Load() {
		return 0
	}
	if !t.volInit.Load() {
		return 1.0
	}
	return float64(max(0, min(100, int(t.volPct.Load())))) / 100.0
}

type pcmVolumeReader struct {
	src    io.Reader
	track  *transport
	rem    byte
	hasRem bool
}

func (r *pcmVolumeReader) Read(p []byte) (int, error) {
	if r == nil || r.src == nil {
		return 0, io.EOF
	}
	off := 0
	if r.hasRem && len(p) > 0 {
		p[0] = r.rem
		r.hasRem = false
		off = 1
	}
	n, err := r.src.Read(p[off:])
	total := off + n
	if total == 0 {
		return 0, err
	}
	gain := r.track.volumeGain()
	even := total &^ 1
	if gain < 0.999 {
		for i := 0; i < even; i += 2 {
			sample := int16(binary.LittleEndian.Uint16(p[i : i+2]))
			scaled := int(float64(sample) * gain)
			if scaled > 32767 {
				scaled = 32767
			} else if scaled < -32768 {
				scaled = -32768
			}
			binary.LittleEndian.PutUint16(p[i:i+2], uint16(int16(scaled)))
		}
	}
	if total&1 != 0 {
		r.rem = p[total-1]
		r.hasRem = true
		total--
	}
	return total, err
}

func (t *transport) begin(ctx context.Context) error {
	t.mu.Lock()
	if t.started.IsZero() {
		t.started = time.Now()
		if t.paused.Load() {
			t.held = t.started
		}
	}
	t.mu.Unlock()
	return ctx.Err()
}

func (t *transport) setDuration(d time.Duration) {
	if d < 0 {
		d = 0
	}
	t.mu.Lock()
	t.duration = d
	t.mu.Unlock()
}

func (t *transport) totalDuration() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.duration
}

func (t *transport) attachAudio() {
	t.audioActive.Store(true)
}

func (t *transport) updateAudioClock(played time.Duration) {
	if played < 0 {
		played = 0
	}
	ns := int64(played)
	for {
		cur := t.audioPlayedNS.Load()
		if ns <= cur {
			return
		}
		if t.audioPlayedNS.CompareAndSwap(cur, ns) {
			return
		}
	}
}

func (t *transport) detachAudio() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.audioActive.CompareAndSwap(true, false) {
		played := time.Duration(t.audioPlayedNS.Load())
		now := time.Now()
		t.started = now.Add(-played)
		if t.paused.Load() {
			t.held = now
		}
	}
}

func (t *transport) reset(pos time.Duration, paused bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if pos < 0 {
		pos = 0
	}
	if t.duration > 0 && pos > t.duration {
		pos = t.duration
	}
	t.offset = pos
	t.started = time.Time{}
	t.held = time.Time{}
	t.audioPlayedNS.Store(0)
	t.audioActive.Store(false)
	t.paused.Store(paused)
	t.level.Store(0)
}

func (t *transport) setPaused(pause bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cur := t.paused.Load()
	if cur == pause {
		return
	}
	if pause {
		t.held = time.Now()
		t.paused.Store(true)
	} else {
		if !t.started.IsZero() && !t.held.IsZero() {
			t.started = t.started.Add(time.Since(t.held))
		}
		t.paused.Store(false)
	}
}

func (t *transport) toggle() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.paused.Load() {
		if !t.started.IsZero() && !t.held.IsZero() {
			t.started = t.started.Add(time.Since(t.held))
		}
		t.paused.Store(false)
	} else {
		t.held = time.Now()
		t.paused.Store(true)
	}
}

func (t *transport) setMuted(muted bool) { t.muted.Store(muted) }

func (t *transport) toggleMute() bool {
	next := !t.muted.Load()
	t.muted.Store(next)
	if !next && t.volInit.Load() && t.volPct.Load() == 0 {
		restore := int(t.lastVol.Load())
		if restore <= 0 {
			restore = 100
		}
		t.volPct.Store(int32(restore))
	}
	return next
}

func (t *transport) elapsed() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	var pos time.Duration
	switch {
	case t.audioActive.Load():
		pos = t.offset + time.Duration(t.audioPlayedNS.Load())
	case t.started.IsZero():
		pos = t.offset
	case t.paused.Load():
		pos = t.offset + t.held.Sub(t.started)
	default:
		pos = t.offset + time.Since(t.started)
	}
	if pos < 0 {
		pos = 0
	}
	if t.duration > 0 && pos > t.duration {
		pos = t.duration
	}
	return pos
}

func (t *transport) progress() float64 {
	d := t.totalDuration()
	if d <= 0 {
		return 0
	}
	r := float64(t.elapsed()) / float64(d)
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

func (t *transport) until(ctx context.Context, at time.Duration) error {
	for {
		left := at - t.elapsed()
		if !t.paused.Load() && left <= 0 {
			return ctx.Err()
		}
		delay := min(30*time.Millisecond, max(5*time.Millisecond, left))
		if t.paused.Load() {
			delay = 25 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// extractPosterFrame validates the MP4 container (enforcing the 64 MiB bound
// and rejecting fragmented/encrypted/unsupported codecs safely) and extracts
// the first video frame as RGBA pixels sized to videoWidth x videoHeight.
func extractPosterFrame(ctx context.Context, data []byte) (*posterFrame, error) {
	if _, err := parseMP4(data); err != nil {
		return nil, err
	}
	exe, err := findFFmpeg()
	if err != nil {
		return nil, err
	}
	pCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error",
		"-protocol_whitelist", "pipe",
		"-i", "pipe:0",
		"-map", "0:v:0", "-an",
		"-frames:v", "1",
		"-vf", videoFilter,
		"-pix_fmt", "rgba",
		"-f", "rawvideo", "pipe:1",
	}
	cmd := mediaCommand(pCtx, exe, args...)
	cmd.Stdin = movieReader(data)
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = startManagedCmd(cmd); err != nil {
		out.Close()
		return nil, err
	}
	buf := make([]byte, videoBytes)
	_, readErr := io.ReadFull(out, buf)
	out.Close()
	if readErr != nil {
		cancel()
		_ = killMediaCmd(cmd)
	}
	waitErr := finishManagedCmd(cmd)
	if readErr != nil {
		if msg := stderr.String(); msg != "" {
			return nil, fmt.Errorf("poster frame extraction failed: %s", msg)
		}
		return nil, fmt.Errorf("poster frame extraction failed: %w", readErr)
	}
	if waitErr != nil && pCtx.Err() != nil {
		return nil, pCtx.Err()
	}
	return &posterFrame{Width: videoWidth, Height: videoHeight, RGBA: buf}, nil
}

// extractPosterJPEG extracts the poster frame of a validated MP4 and encodes
// it as a compact JPEG thumbnail suitable for video cards or SendVideo upload.
func extractPosterJPEG(ctx context.Context, data []byte) ([]byte, error) {
	pf, err := extractPosterFrame(ctx, data)
	if err != nil {
		return nil, err
	}
	img := &image.RGBA{
		Pix:    pf.RGBA,
		Stride: pf.Width * 4,
		Rect:   image.Rect(0, 0, pf.Width, pf.Height),
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func decodeStream(ctx context.Context, exe string, src io.Reader, video *videoSurface, t *transport) error {
	return decodeStreamAt(ctx, exe, src, video, t, 0)
}

func decodeStreamAt(ctx context.Context, exe string, src io.Reader, video *videoSurface, t *transport, startAt time.Duration) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	var speaker *pcmDevice
	if video == nil {
		var err error
		speaker, err = openPCM(false, 48000)
		if err != nil {
			return err
		}
		defer speaker.close()
	}

	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "pipe", "-i", "pipe:0"}
	if startAt > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startAt.Seconds()))
	}
	if video != nil {
		args = append(args, "-map", "0:v:0", "-an", "-vf", "fps=24,"+videoFilter, "-pix_fmt", "rgba", "-f", "rawvideo", "pipe:1")
	} else {
		args = append(args, "-map", "0:a:0", "-vn", "-ac", "1", "-ar", "48000", "-f", "s16le", "pipe:1")
	}
	cmd := mediaCommand(ctx, exe, args...)
	cmd.Stdin = src
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	out, e := cmd.StdoutPipe()
	if e != nil {
		return e
	}
	if e = startManagedCmd(cmd); e != nil {
		out.Close()
		return e
	}
	if video != nil {
		e = video.readRGBAFrames(ctx, out, t, startAt, nil)
	} else {
		e = speaker.play(ctx, &pcmVolumeReader{src: out, track: t}, t, false)
	}
	out.Close()
	if e != nil || ctx.Err() != nil {
		stop()
		_ = killMediaCmd(cmd)
	}
	waitErr := finishManagedCmd(cmd)
	if e != nil {
		if ctx.Err() == nil {
			if msg := stderr.String(); msg != "" {
				return fmt.Errorf("%w: %s", e, msg)
			}
		}
		return e
	}
	if waitErr != nil {
		if msg := stderr.String(); msg != "" {
			return fmt.Errorf("%w: %s", waitErr, msg)
		}
		return waitErr
	}
	return nil
}

type clipPlayer struct {
	mu         sync.Mutex
	video      *videoSurface
	track      *transport
	done       chan error
	name       string
	state      string
	again      func()
	end        time.Duration
	lastTick   int64
	expires    int64
	mid        string
	slot       int
	isVideo    bool
	hasAudio   bool
	noSpeaker  bool
	duration   time.Duration
	waveform   []uint8
	data       []byte
	exe        string
	lastErr    error
	finished   bool
	closed     bool
	gen        uint64
	rootCtx    context.Context
	rootCancel context.CancelFunc
	playCancel context.CancelFunc
	playDone   chan struct{}
	loadDone   chan struct{}
}

func playNote(ctx context.Context, reader io.Reader, video bool) error {
	exe, e := findFFmpeg()
	if e != nil {
		return e
	}
	if video {
		return errors.New("video requires a native viewer")
	}
	return decodeStream(ctx, exe, reader, nil, &transport{})
}

func clipErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	var mp4Err *mp4Error
	if errors.As(err, &mp4Err) {
		return mp4Err.userMessage()
	}
	switch {
	case errors.Is(err, ErrFFmpegUnavailable):
		return "Cần FFmpeg để giải mã tệp."
	case errors.Is(err, ErrSpeakerUnavailable):
		return "Không tìm thấy loa hoặc thiết bị phát âm thanh."
	case errors.Is(err, ErrMP4TooLarge):
		return "Tệp vượt quá giới hạn 64 MiB."
	case errors.Is(err, ErrMP4Fragmented):
		return "Không hỗ trợ phát trực tiếp video MP4 phân mảnh."
	case errors.Is(err, ErrMP4UnsupportedCodec):
		return "Không hỗ trợ codec của tệp video này."
	default:
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "unsupported") || strings.Contains(msg, "decoder") || strings.Contains(msg, "codec") {
			return "Không hỗ trợ định dạng hoặc codec của tệp."
		}
		return "Không phát được tệp. Kiểm tra thiết bị và định dạng."
	}
}

func newClipPlayer(parent context.Context, m inbox.Message, recorded []byte, back func()) *clipPlayer {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Minute)
	isVideo := m.Kind() == model.MsgTypeVideo
	title := "Tin nhắn thoại"
	if isVideo {
		title = "Video"
	}
	if m.Sender != "" {
		title += " · " + m.Sender
	}
	card := m.Card()
	var initDur time.Duration
	if card.DurationMS > 0 {
		initDur = time.Duration(card.DurationMS) * time.Millisecond
	} else if card.Voice != nil && card.Voice.DurationMS > 0 {
		initDur = time.Duration(card.Voice.DurationMS) * time.Millisecond
	}
	var wf []uint8
	if card.Voice != nil && len(card.Voice.Waveform) > 0 {
		wf = make([]uint8, len(card.Voice.Waveform))
		for i, v := range card.Voice.Waveform {
			wf[i] = uint8(min(100, max(0, v)))
		}
	}
	p := &clipPlayer{
		name:       title,
		state:      "Đang mở…",
		track:      &transport{},
		done:       make(chan error, 1),
		expires:    m.Expires,
		slot:       selected,
		mid:        m.ID,
		isVideo:    isVideo,
		hasAudio:   true,
		duration:   initDur,
		waveform:   wf,
		rootCtx:    ctx,
		rootCancel: cancel,
		loadDone:   make(chan struct{}),
	}
	if initDur > 0 {
		p.track.setDuration(initDur)
	}
	if isVideo {
		p.video = newVideoSurface()
		p.track.setVolume(viewerVideoVolume)
	}
	source := bytes.Clone(recorded)
	p.again = func() {
		p.mu.Lock()
		hasData := len(p.data) > 0 && !p.closed
		p.mu.Unlock()
		if hasData {
			_ = p.seek(0)
			p.track.setPaused(false)
			return
		}
		openClip(m, card.URL, source, back)
	}
	return p
}

func (p *clipPlayer) start(exe string, link string, recorded []byte) {
	defer close(p.loadDone)
	data := bytes.Clone(recorded)
	if len(data) == 0 {
		if link == "" {
			p.finishWithError(&mp4Error{Code: "empty", Sentinel: ErrMP4Empty, Detail: "missing clip source"})
			return
		}
		body, err := mediaResponse(p.rootCtx, http.DefaultClient, link, maxClipBytes)
		if err != nil {
			p.finishWithError(err)
			return
		}
		data, err = io.ReadAll(io.LimitReader(body, maxClipBytes+1))
		body.Close()
		if err != nil {
			clear(data)
			p.finishWithError(err)
			return
		}
	}
	if len(data) == 0 {
		p.finishWithError(&mp4Error{Code: "empty", Sentinel: ErrMP4Empty, Detail: "empty clip"})
		return
	}
	if len(data) > maxClipBytes {
		clear(data)
		p.finishWithError(&mp4Error{Code: "too_large", Sentinel: ErrMP4TooLarge, Detail: fmt.Sprintf("size %d exceeds 64 MiB", len(data))})
		return
	}

	var detectedDur time.Duration
	hasAudio := true
	if p.isVideo {
		info, err := parseMP4(data)
		if err != nil {
			clear(data)
			p.finishWithError(err)
			return
		}
		if info.duration > 0 {
			detectedDur = time.Duration(info.duration) * time.Millisecond
		}
		hasAudio = info.hasAudio
		// Best-effort immediate poster frame extraction so a video frame is ready
		// even if playback starts paused or audio takes a moment to initialize.
		if pf, err := extractPosterFrame(p.rootCtx, data); err == nil && pf != nil && p.video != nil {
			p.video.setPoster(pf.RGBA)
		}
	} else {
		if d := probeAudioDuration(data); d > 0 {
			detectedDur = d
		}
	}

	p.mu.Lock()
	if p.closed || p.rootCtx.Err() != nil {
		p.mu.Unlock()
		clear(data)
		return
	}
	p.exe = exe
	p.data = data
	p.hasAudio = hasAudio
	if detectedDur > 0 {
		p.duration = detectedDur
		p.track.setDuration(detectedDur)
	}
	p.mu.Unlock()

	p.launchPlayback(0, p.track.paused.Load())
}

func (p *clipPlayer) finishWithError(err error) {
	p.mu.Lock()
	p.lastErr = err
	p.finished = true
	p.end = p.track.elapsed()
	if err != nil {
		p.state = clipErrorMessage(err)
	} else {
		p.state = "Đã phát xong"
	}
	ch := p.done
	p.mu.Unlock()
	if ch != nil {
		select {
		case ch <- err:
		default:
		}
	}
	wakeUI()
}

func (p *clipPlayer) launchPlayback(startAt time.Duration, paused bool) {
	p.mu.Lock()
	if p.closed || p.rootCtx.Err() != nil || len(p.data) == 0 {
		p.mu.Unlock()
		return
	}
	p.gen++
	gen := p.gen
	prevCancel := p.playCancel
	prevDone := p.playDone
	if prevCancel != nil {
		prevCancel()
	}
	p.mu.Unlock()

	if prevDone != nil {
		<-prevDone
	}

	p.mu.Lock()
	if p.closed || p.rootCtx.Err() != nil || p.gen != gen || len(p.data) == 0 {
		p.mu.Unlock()
		return
	}
	if startAt < 0 {
		startAt = 0
	}
	if p.duration > 0 && startAt > p.duration {
		startAt = p.duration
	}
	playCtx, playCancel := context.WithCancel(p.rootCtx)
	runDone := make(chan struct{})
	p.playCancel = playCancel
	p.playDone = runDone
	p.finished = false
	p.lastErr = nil
	p.state = ""
	if p.done == nil {
		p.done = make(chan error, 1)
	}
	exe := p.exe
	data := p.data
	isVideo := p.isVideo
	hasAudio := p.hasAudio
	if p.video != nil && gen > 1 {
		p.video.clearPending()
	}
	p.track.reset(startAt, paused)
	p.mu.Unlock()

	go func() {
		defer close(runDone)
		defer playCancel()

		var err error
		if !isVideo {
			err = decodeStreamAt(playCtx, exe, bytes.NewReader(data), nil, p.track, startAt)
		} else {
			var audioDone chan error
			if hasAudio {
				audioDone = make(chan error, 1)
				go func() {
					aErr := decodeStreamAt(playCtx, exe, movieReader(data), nil, p.track, startAt)
					if errors.Is(aErr, ErrSpeakerUnavailable) {
						p.mu.Lock()
						p.noSpeaker = true
						p.mu.Unlock()
					}
					audioDone <- aErr
				}()
			}
			err = decodeStreamAt(playCtx, exe, movieReader(data), p.video, p.track, startAt)
			if err != nil {
				playCancel()
			}
			if audioDone != nil {
				<-audioDone
			}
		}

		p.mu.Lock()
		isCurrent := p.gen == gen && !p.closed && p.rootCtx.Err() == nil
		if isCurrent {
			if err == nil && p.duration > 0 {
				p.end = p.duration
			} else {
				p.end = p.track.elapsed()
			}
			p.finished = true
			p.lastErr = err
			if err != nil {
				p.state = clipErrorMessage(err)
			} else {
				p.state = "Đã phát xong"
			}
			ch := p.done
			p.mu.Unlock()
			if ch != nil {
				select {
				case ch <- err:
				default:
				}
			}
			wakeUI()
			return
		}
		p.mu.Unlock()
	}()
}

func (p *clipPlayer) seek(pos time.Duration) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.closed || p.rootCtx.Err() != nil {
		p.mu.Unlock()
		return context.Canceled
	}
	if len(p.data) == 0 {
		p.mu.Unlock()
		return errors.New("media not loaded")
	}
	dur := p.duration
	wasPaused := p.track.paused.Load()
	if p.finished {
		wasPaused = false
	}
	p.mu.Unlock()
	if pos < 0 {
		pos = 0
	}
	if dur > 0 && pos >= dur {
		p.mu.Lock()
		p.gen++
		prevCancel := p.playCancel
		prevDone := p.playDone
		if prevCancel != nil {
			prevCancel()
		}
		p.mu.Unlock()
		if prevDone != nil {
			<-prevDone
		}
		p.mu.Lock()
		if !p.closed {
			p.track.reset(dur, true)
			p.end = dur
			p.finished = true
			p.lastErr = nil
			p.state = "Đã phát xong"
		}
		p.mu.Unlock()
		return nil
	}
	p.launchPlayback(pos, wasPaused)
	return nil
}

func (p *clipPlayer) seekBy(delta time.Duration) error {
	if p == nil {
		return nil
	}
	return p.seek(p.position() + delta)
}

func (p *clipPlayer) position() time.Duration {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	finished := p.finished
	end := p.end
	p.mu.Unlock()
	if finished {
		return end
	}
	return p.track.elapsed()
}

func (p *clipPlayer) totalDuration() time.Duration {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.duration
}

func (p *clipPlayer) progress() float64 {
	dur := p.totalDuration()
	if dur <= 0 {
		return 0
	}
	r := float64(p.position()) / float64(dur)
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

func (p *clipPlayer) paused() bool {
	return p != nil && p.track != nil && p.track.paused.Load()
}

func (p *clipPlayer) muted() bool {
	return p != nil && p.track != nil && p.track.muted.Load()
}

func (p *clipPlayer) setMuted(m bool) {
	if p != nil && p.track != nil {
		p.track.setMuted(m)
	}
}

func (p *clipPlayer) toggleMute() bool {
	if p == nil || p.track == nil {
		return false
	}
	muted := p.track.toggleMute()
	if p.isVideo {
		if muted {
			viewerVideoVolume = 0
		} else if v := p.track.volume(); v > 0 {
			viewerVideoVolume = v
		}
	}
	return muted
}

func (p *clipPlayer) volume() int {
	if p == nil || p.track == nil {
		return 100
	}
	return p.track.volume()
}

func (p *clipPlayer) setVolume(pct int) {
	if p == nil || p.track == nil {
		return
	}
	pct = max(0, min(100, pct))
	p.track.setVolume(pct)
	if p.isVideo {
		viewerVideoVolume = pct
	}
}

func (p *clipPlayer) isLoading() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.finished || p.lastErr != nil {
		return false
	}
	if len(p.data) == 0 {
		return true
	}
	return p.isVideo && p.video != nil && p.video.frames.Load() == 0
}

func (p *clipPlayer) isFinished() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.finished
}

func (p *clipPlayer) statusText() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *clipPlayer) scrubToRatio(ratio float64) {
	if p == nil {
		return
	}
	dur := p.totalDuration()
	if dur <= 0 {
		return
	}
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}
	_ = p.seek(time.Duration(ratio * float64(dur)))
}

func (p *clipPlayer) err() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

func (p *clipPlayer) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	playCancel := p.playCancel
	rootCancel := p.rootCancel
	p.mu.Unlock()
	if playCancel != nil {
		playCancel()
	}
	if rootCancel != nil {
		rootCancel()
	}
	go p.waitAndClear()
}

func (p *clipPlayer) waitAndClear() {
	p.wait()
	p.mu.Lock()
	if p.closed && len(p.data) > 0 {
		clear(p.data)
		p.data = nil
	}
	p.mu.Unlock()
}

func (p *clipPlayer) wait() {
	if p == nil {
		return
	}
	if p.loadDone != nil {
		<-p.loadDone
	}
	p.mu.Lock()
	done := p.playDone
	p.mu.Unlock()
	if done != nil {
		<-done
	}
}

func openClip(m inbox.Message, link string, recorded []byte, back func()) {
	if (online == nil || online.wg == nil) && len(recorded) == 0 {
		return
	}
	if m.Expire(time.Now().UnixMilli()) || m.Recalled {
		notice("Tin nhắn không còn khả dụng")
		return
	}
	if len(recorded) > maxClipBytes {
		notice("Tệp vượt quá giới hạn 64 MiB")
		return
	}
	// P6C-03: Integrate MsgTypeVideo directly into the dark PTV (zvideo-player)
	// with shared rail, Forward, Download, Reactions, and Jump-to-Message,
	// and allow video preview independently of active calls.
	if m.Kind() == model.MsgTypeVideo && len(recorded) == 0 {
		openPhotoVideo(m, link)
		return
	}
	exe, e := findFFmpeg()
	if e != nil {
		notice("Cần FFmpeg để giải mã tệp")
		return
	}
	title := "Tin nhắn thoại"
	if m.Kind() == model.MsgTypeVideo {
		title = "Video"
	}
	d := newSheet(title, back)
	var parent context.Context = context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	p := newClipPlayer(parent, m, recorded, back)
	d.player = p
	d.cancel = p.close
	run := func() { p.start(exe, link, recorded) }
	if online != nil && online.wg != nil {
		online.wg.Go(run)
	} else {
		go run()
	}
}

func (p *clipPlayer) tickEmbedded() bool {
	if p == nil {
		return false
	}
	changed := p.video.collect()
	p.mu.Lock()
	ch := p.done
	finished := p.finished
	p.mu.Unlock()
	if ch != nil {
		select {
		case err := <-ch:
			p.mu.Lock()
			p.done = nil
			p.finished = true
			if p.state == "" {
				if err != nil {
					p.state = clipErrorMessage(err)
				} else {
					p.state = "Đã phát xong"
				}
			}
			p.mu.Unlock()
			return true
		default:
		}
	}
	if finished {
		return changed
	}
	tick := p.track.elapsed().Milliseconds() / 100
	if tick != p.lastTick {
		p.lastTick = tick
		p.mu.Lock()
		if !p.finished {
			p.state = ""
		}
		p.mu.Unlock()
		return true
	}
	return changed
}

func (p *clipPlayer) tick() bool {
	if p.mid != "" && groups != nil && groups.store != nil {
		check := []inbox.Message{{ID: p.mid}}
		groups.store.ApplyChanges(p.slot, check)
		if check[0].Recalled {
			dismissSheet()
			notice("Tin nhắn đã thu hồi")
			return true
		}
	}
	if p.expires != 0 && p.expires <= time.Now().UnixMilli() {
		dismissSheet()
		notice("Tin nhắn đã hết hạn")
		return true
	}
	changed := p.video.collect()
	p.mu.Lock()
	ch := p.done
	finished := p.finished
	p.mu.Unlock()
	if ch != nil {
		select {
		case err := <-ch:
			p.mu.Lock()
			p.done = nil
			p.finished = true
			if p.state == "" {
				if err != nil {
					p.state = clipErrorMessage(err)
				} else {
					p.state = "Đã phát xong"
				}
			}
			p.mu.Unlock()
			return true
		default:
		}
	}
	if finished {
		return changed
	}
	tick := p.track.elapsed().Milliseconds() / 100
	if tick != p.lastTick {
		p.lastTick = tick
		p.mu.Lock()
		if !p.finished {
			p.state = ""
		}
		p.mu.Unlock()
		return true
	}
	return changed
}

func (p *clipPlayer) bounds() (x, y, w, h int) {
	w, h = min(W-48, 512), 264
	if p.video != nil {
		w = min(W-48, 880, (H-188)*16/9)
		h = w*9/16 + 136
	}
	return (W - w) / 2, (H - h) / 2, w, h
}

func (p *clipPlayer) scrubRect() (sx, sy, sw, sh int) {
	x, y, w, h := p.bounds()
	return x + 20, y + h - 78, max(40, w-40), 8
}

func clockTime(d time.Duration) string {
	s := int(max(time.Duration(0), d) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%02d:%02d:%02d", s/3600, (s%3600)/60, s%60)
	}
	return fmt.Sprintf("%02d:%02d", s/60, s%60)
}

func (p *clipPlayer) draw() {
	x, y, w, h := p.bounds()
	tint(0, 0, W, H, 0x081322, 150)
	box(x, y, w, h, 10, theme.bg)
	ico("Close_24_Line", x+w-26, y+26, 20, theme.fg)
	center(x+26, y+26, 23, "‹", theme.fg, 1)
	str(x+54, y+26, 16, trim(p.name, w-104, 16, 1), theme.fg, 1)
	fill(x, y+51, w, 1, theme.line)

	p.mu.Lock()
	state := p.state
	finished := p.finished
	dur := p.duration
	wf := p.waveform
	p.mu.Unlock()

	if p.video != nil {
		fill(x, y+52, w, h-136, 0x0e1521)
		if !p.video.draw(x, y+52, w, h-136) {
			ico("icon-outline-video", x+w/2, y+52+(h-136)/2, 48, white)
		}
	} else if len(wf) > 0 {
		drawWaveform(x+36, y+116, w-72, wf, p.progress(), theme.accent, theme.line)
	} else {
		level := int(p.track.level.Load())
		if finished || p.track.paused.Load() {
			level = 0
		}
		bars(x+36, y+116, w-72, level, theme.accent, theme.line)
	}

	if state != "" {
		c := theme.sub
		if p.video != nil {
			c = white
		}
		center(x+w/2, y+h-100, 14, trim(state, w-24, 14, 0), c, 0)
	}

	// Interactive seek/progress scrub bar
	sx, sy, sw, sh := p.scrubRect()
	box(sx, sy, sw, sh, 4, theme.line)
	prog := p.progress()
	filled := int(prog * float64(sw))
	if filled > 0 {
		box(sx, sy, min(sw, filled), sh, 4, theme.accent)
	}
	if dur > 0 {
		thumbX := sx + min(sw, max(0, filled))
		box(thumbX-6, sy-2, 12, 12, 6, theme.accent)
	}

	cy := y + h - 34
	fill(x, y+h-67, w, 1, theme.line)
	icon := "Pause_24_Filled"
	elapsed := p.position()
	if p.track.paused.Load() {
		icon = "Play_24_Filled"
	}
	if finished {
		icon = "ReplayBtn_24_Filled"
	}
	box(x+18, cy-19, 38, 38, 19, theme.accent)
	ico(icon, x+37, cy, 22, white)
	timeText := clockTime(elapsed)
	if dur > 0 {
		timeText += " / " + clockTime(dur)
	}
	str(x+68, cy, 14, timeText, theme.fg, 1)
	label := "Phím cách để tạm dừng"
	if p.track.paused.Load() {
		label = "Phím cách để tiếp tục"
	}
	if finished {
		label = "Phát lại"
	}
	center(x+w/2+28, cy, 13, label, theme.sub, 0)
	icon = speakerIconForVolume(p.volume(), p.track.muted.Load())
	ico(icon, x+w-36, cy, 23, theme.fg)
}

func drawWaveform(x, cy, w int, wf []uint8, progress float64, accent, base uint32) {
	n := max(1, min(len(wf), w/6))
	step := float64(len(wf)) / float64(n)
	for j := 0; j < n; j++ {
		idx := min(len(wf)-1, int(float64(j)*step))
		amp := int(wf[idx])
		c := base
		if float64(j)/float64(n) <= progress && progress > 0 {
			c = accent
		}
		h := 6 + amp*34/100
		box(x+j*6, cy-h/2, 3, h, 1, c)
	}
}

func bars(x, cy, w, level int, accent, base uint32) {
	n := max(1, w/6)
	for j := 0; j < n; j++ {
		c := base
		if j*100 < n*level {
			c = accent
		}
		h := 5 + 2*(j*11%7) + 2*min(j, n-1-j, 11)
		box(x+j*6, cy-h/2, 3, h, 1, c)
	}
}

func (p *clipPlayer) toggle() {
	if p == nil {
		return
	}
	p.mu.Lock()
	finished := p.finished
	hasData := len(p.data) > 0 && !p.closed
	p.mu.Unlock()
	if finished {
		if hasData {
			p.launchPlayback(0, false)
		} else if p.again != nil {
			p.again()
		}
		return
	}
	p.track.toggle()
}

func (p *clipPlayer) key(d *deskSheet, code int) {
	if p == nil {
		return
	}
	switch code {
	case 27:
		if d != nil {
			d.close(true)
		} else {
			p.close()
		}
	case 13, 32:
		p.toggle()
	case 'm', 'M':
		p.toggleMute()
	case keyLeft:
		_ = p.seekBy(-clipSeekStep)
	case keyRight:
		_ = p.seekBy(clipSeekStep)
	case keyHome:
		_ = p.seek(0)
	case keyEnd:
		if dur := p.totalDuration(); dur > 0 {
			_ = p.seek(dur)
		}
	}
}

func (p *clipPlayer) click(d *deskSheet, mx, my int) {
	x, y, w, h := p.bounds()
	sx, sy, sw, sh := p.scrubRect()
	if dur := p.totalDuration(); dur > 0 && mx >= sx && mx <= sx+sw && my >= sy-10 && my <= sy+sh+10 {
		ratio := float64(mx-sx) / float64(sw)
		if ratio < 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
		_ = p.seek(time.Duration(ratio * float64(dur)))
		return
	}
	mx, my = mx-x, my-y
	switch {
	case mx < 0 || my < 0 || mx >= w || my >= h || my < 52 && mx >= w-52:
		d.close(false)
	case my < 52 && mx < 52:
		d.close(true)
	case my >= h-68 && mx > w-75:
		p.toggleMute()
	case my >= 52:
		p.toggle()
	}
}
