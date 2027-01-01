package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"image/gif"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	gifMaxRawBytes       = 12 << 20 // 12 MiB compressed GIF cap
	gifMaxDim            = 2048     // max canvas width or height
	gifMaxFramePixels    = 2_000_000
	gifMaxFrames         = 300
	gifMaxTotalPixels    = 16_000_000
	gifCacheDefaultBytes = 24 << 20 // 24 MiB decoded frame + texture budget (holds 8-12 visible 200w.gif tiles without thrashing)
	gifCacheDefaultMax   = 32       // max decoded GIF entries
	gifCacheDefaultTex   = 24       // max live SDL textures
	gifDefaultRetries    = 2
	gifRetryDelay        = 4 * time.Second
)

type photoResult struct {
	pixels    *image.NRGBA
	animation *gifPlayer
}

type gifPlayer struct {
	frames          *gif.GIF
	webp            *webpAnimDecoded
	canvas, restore *image.NRGBA
	frame, cycles   int
	next            time.Time
	paused, ended   bool
	hidden          bool
	remaining       time.Duration
	decodedBytes    int64
}

// Bound the sum of all image descriptors before gif.DecodeAll allocates them.
// Small compressed files can expand to many full-size frames.
func playableGIF(b []byte) bool {
	if len(b) < 13 || len(b) > gifMaxRawBytes {
		return false
	}
	if string(b[:6]) != "GIF89a" && string(b[:6]) != "GIF87a" {
		return false
	}
	u16 := func(i int) int { return int(binary.LittleEndian.Uint16(b[i:])) }
	w, h := u16(6), u16(8)
	if w < 1 || h < 1 || w > gifMaxDim || h > gifMaxDim || int64(w)*int64(h) > gifMaxFramePixels {
		return false
	}
	palette := func(flags byte) int {
		if flags&128 == 0 {
			return 0
		}
		return 6 << int(flags&7)
	}
	at := 13 + palette(b[10])
	if at > len(b) {
		return false
	}
	var total int64
	frames := 0
	for at < len(b) {
		op := b[at]
		at++
		switch op {
		case 0x3b:
			return frames > 1
		case 0x21:
			if at >= len(b) {
				return false
			}
			at++
		case 0x2c:
			if at+9 > len(b) {
				return false
			}
			x, y, dx, dy := u16(at), u16(at+2), u16(at+4), u16(at+6)
			if dx < 1 || dy < 1 || x+dx > w || y+dy > h {
				return false
			}
			lct := palette(b[at+8])
			if at+10+lct > len(b) {
				return false
			}
			lzwMin := b[at+9+lct]
			if lzwMin < 2 || lzwMin > 11 {
				return false
			}
			frames++
			total += int64(dx) * int64(dy)
			if frames > gifMaxFrames || total > gifMaxTotalPixels {
				return false
			}
			at += 10 + lct
		default:
			return false
		}
		for {
			if at >= len(b) {
				return false
			}
			size := int(b[at])
			at++
			if size == 0 {
				break
			}
			if at+size > len(b) {
				return false
			}
			at += size
		}
	}
	return false
}

func gifFrameDelay(g *gif.GIF, idx int) time.Duration {
	if g == nil || idx < 0 || idx >= len(g.Delay) {
		return 100 * time.Millisecond
	}
	delay := g.Delay[idx]
	// Match browser/Electron (Zalo PC) floor: delays < 20ms default to 100ms.
	if delay < 2 {
		delay = 10
	}
	return time.Duration(delay) * 10 * time.Millisecond
}

func newGIFPlayerFromGIF(g *gif.GIF, now time.Time) *gifPlayer {
	if g == nil || len(g.Image) <= 1 {
		return nil
	}
	w, h := g.Config.Width, g.Config.Height
	if w < 1 || h < 1 {
		for _, fr := range g.Image {
			if fr != nil {
				w = max(w, fr.Bounds().Max.X)
				h = max(h, fr.Bounds().Max.Y)
			}
		}
	}
	if w < 1 || h < 1 || w > gifMaxDim || h > gifMaxDim || int64(w)*int64(h) > gifMaxFramePixels {
		return nil
	}
	a := &gifPlayer{
		frames: g,
		frame:  -1,
		canvas: image.NewNRGBA(image.Rect(0, 0, w, h)),
	}
	a.advance(now)
	a.decodedBytes = a.computeBytes()
	return a
}

func loadPhotoResult(data []byte) photoResult {
	return loadPhotoResultContext(context.Background(), data)
}

func loadPhotoResultContext(ctx context.Context, data []byte) photoResult {
	if isAnimatedPhotoWebP(data) {
		return loadViewerWebP(data)
	}
	if playableGIF(data) {
		if g, e := gif.DecodeAll(bytes.NewReader(data)); e == nil && len(g.Image) > 1 {
			if a := newGIFPlayerFromGIF(g, time.Now()); a != nil {
				return photoResult{pixels: a.canvas, animation: a}
			}
		}
	}
	return photoResult{pixels: decodeViewerImageContext(ctx, data)}
}

func (a *gifPlayer) computeBytes() int64 {
	if a == nil {
		return 0
	}
	var total int64
	if a.webp != nil {
		for _, frame := range a.webp.frames {
			total += int64(len(frame.img.Pix))
		}
	}
	if a.frames != nil {
		for _, img := range a.frames.Image {
			if img != nil {
				total += int64(len(img.Pix)) + int64(len(img.Palette))*4
			}
		}
	}
	if a.canvas != nil {
		total += int64(len(a.canvas.Pix))
	}
	if a.restore != nil {
		total += int64(len(a.restore.Pix))
	}
	return total
}

func (a *gifPlayer) memBytes() int64 {
	if a == nil {
		return 0
	}
	if a.decodedBytes <= 0 {
		a.decodedBytes = a.computeBytes()
	}
	return a.decodedBytes
}

func (a *gifPlayer) frameIndex() int {
	if a == nil {
		return -1
	}
	return a.frame
}

func (a *gifPlayer) frameCount() int {
	if a != nil && a.webp != nil {
		return len(a.webp.frames)
	}
	if a == nil || a.frames == nil {
		return 0
	}
	return len(a.frames.Image)
}

func (a *gifPlayer) isVisible() bool {
	return a != nil && !a.hidden
}

func (a *gifPlayer) isPlaying() bool {
	return a != nil && !a.paused && !a.ended && !a.hidden
}

func (a *gifPlayer) disposal() byte {
	if a != nil && a.frames != nil && a.frame >= 0 && a.frame < len(a.frames.Disposal) {
		return a.frames.Disposal[a.frame]
	}
	return 0
}

// setVisible freezes playback when scrolled offscreen and smoothly resumes
// without burst-skipping frames when entering the viewport again.
func (a *gifPlayer) setVisible(visible bool, now time.Time) {
	if a == nil {
		return
	}
	if !visible {
		if !a.hidden {
			a.hidden = true
			if !a.next.IsZero() && now.Before(a.next) {
				a.remaining = a.next.Sub(now)
			} else {
				a.remaining = 0
			}
			// Drop scratch restore buffer while offscreen unless current frame requires it.
			if a.restore != nil && a.disposal() != gif.DisposalPrevious {
				a.restore = nil
				a.decodedBytes = a.computeBytes()
			}
		}
		return
	}
	if a.hidden {
		a.hidden = false
		if a.frame < 0 {
			a.next = time.Time{}
			a.remaining = 0
			return
		}
		if a.remaining > 0 {
			a.next = now.Add(a.remaining)
			a.remaining = 0
		} else if a.webp != nil {
			a.next = now.Add(a.webp.frames[a.frame].duration)
		} else {
			a.next = now.Add(gifFrameDelay(a.frames, a.frame))
		}
	}
}

func (a *gifPlayer) advance(now time.Time) bool {
	if a == nil || a.frameCount() == 0 || a.canvas == nil {
		return false
	}
	if a.paused || a.ended || a.hidden {
		return false
	}
	if !a.next.IsZero() && now.Before(a.next) {
		return false
	}
	if a.webp != nil {
		return a.advanceWebP(now)
	}
	g := a.frames
	j := a.frame + 1
	if j >= len(g.Image) {
		if g.LoopCount < 0 || (g.LoopCount > 0 && a.cycles >= g.LoopCount) {
			a.ended = true
			return false
		}
		a.cycles++
		j = 0
	}
	if j == 0 {
		clear(a.canvas.Pix)
		if a.restore != nil {
			clear(a.restore.Pix)
		}
	} else if a.frame >= 0 && a.frame < len(g.Image) && g.Image[a.frame] != nil {
		prevRect := g.Image[a.frame].Bounds().Intersect(a.canvas.Bounds())
		if !prevRect.Empty() {
			switch a.disposal() {
			case gif.DisposalBackground:
				draw.Draw(a.canvas, prevRect, image.Transparent, image.Point{}, draw.Src)
			case gif.DisposalPrevious:
				if a.restore != nil {
					draw.Draw(a.canvas, prevRect, a.restore, prevRect.Min, draw.Src)
				} else {
					draw.Draw(a.canvas, prevRect, image.Transparent, image.Point{}, draw.Src)
				}
			}
		}
	}
	a.frame = j
	if fr := g.Image[j]; fr != nil {
		rect := fr.Bounds().Intersect(a.canvas.Bounds())
		if !rect.Empty() {
			if a.disposal() == gif.DisposalPrevious {
				if a.restore == nil {
					a.restore = image.NewNRGBA(a.canvas.Bounds())
					a.decodedBytes = a.computeBytes()
				}
				draw.Draw(a.restore, rect, a.canvas, rect.Min, draw.Src)
			}
			draw.Draw(a.canvas, rect, fr, rect.Min, draw.Over)
		}
	}
	dur := gifFrameDelay(g, j)
	if a.next.IsZero() || now.Sub(a.next) >= dur {
		a.next = now.Add(dur)
	} else {
		a.next = a.next.Add(dur)
	}
	return true
}

func (a *gifPlayer) tick(t *tex) bool {
	return a.tickAt(t, time.Now())
}

func (a *gifPlayer) tickAt(t *tex, now time.Time) bool {
	if a == nil || t == nil || !a.advance(now) {
		return false
	}
	if t.id != 0 && api.UpdateTexture != nil && a.canvas != nil && len(a.canvas.Pix) > 0 {
		if api.UpdateTexture(t.id, nil, &a.canvas.Pix[0], int32(a.canvas.Stride)) < 0 {
			a.ended = true
		}
	}
	return true
}

func (a *gifPlayer) setPaused(paused bool) {
	if a == nil {
		return
	}
	if paused {
		a.paused = true
		a.remaining = 0
		return
	}
	if a.ended {
		a.frame = -1
		a.ended = false
		a.cycles = 0
	}
	a.paused = false
	a.remaining = 0
	a.next = time.Time{}
}

func (a *gifPlayer) toggle() {
	if a == nil {
		return
	}
	if a.ended {
		a.frame = -1
		a.ended = false
		a.cycles = 0
		a.paused = false
	} else {
		a.paused = !a.paused
	}
	a.remaining = 0
	a.next = time.Time{}
}

// gifLoadState describes the lifecycle state of a cached animated GIF.
type gifLoadState uint8

const (
	gifStateIdle gifLoadState = iota
	gifStateLoading
	gifStateReady
	gifStateError
)

// gifViewportRect defines an axis-aligned screen rectangle used to determine
// whether a GIF in the timeline or picker popover is currently visible.
type gifViewportRect struct {
	x, y, w, h int
}

func (r gifViewportRect) empty() bool {
	return r.w <= 0 || r.h <= 0
}

func (r gifViewportRect) intersects(o gifViewportRect) bool {
	if r.empty() || o.empty() {
		return false
	}
	return r.x < o.x+o.w && r.x+r.w > o.x && r.y < o.y+o.h && r.y+r.h > o.y
}

// gifTextureOps abstracts SDL texture operations so that production code uses
// SDL2 strictly on the main thread while tests can verify main-thread ownership
// and zero leaked textures without opening a GPU window.
type gifTextureOps struct {
	create  func(im *image.NRGBA) *tex
	update  func(t *tex, im *image.NRGBA) bool
	destroy func(t *tex)
}

func sdlGIFTextureOps() gifTextureOps {
	return gifTextureOps{
		create: func(im *image.NRGBA) *tex {
			if im == nil || len(im.Pix) == 0 || renderer == 0 || api.CreateTexture == nil || api.UpdateTexture == nil {
				return nil
			}
			w, h := im.Rect.Dx(), im.Rect.Dy()
			if w < 1 || h < 1 {
				return nil
			}
			id := api.CreateTexture(renderer, rgba32, 0, int32(w), int32(h))
			if id == 0 {
				return nil
			}
			if api.UpdateTexture(id, nil, &im.Pix[0], int32(im.Stride)) < 0 {
				if api.DestroyTexture != nil {
					api.DestroyTexture(id)
				}
				return nil
			}
			if api.SetTextureBlendMode != nil {
				api.SetTextureBlendMode(id, 1)
			}
			if api.SetTextureScaleMode != nil {
				_ = api.SetTextureScaleMode(id, 1)
			}
			return &tex{id: id, w: w, h: h, pw: w, ph: h, frame: frame, src: rr(0, 0, w, h)}
		},
		update: func(t *tex, im *image.NRGBA) bool {
			if t == nil || t.id == 0 || im == nil || len(im.Pix) == 0 || api.UpdateTexture == nil {
				return false
			}
			return api.UpdateTexture(t.id, nil, &im.Pix[0], int32(im.Stride)) >= 0
		},
		destroy: func(t *tex) {
			if t == nil || t.id == 0 || t.packed || api.DestroyTexture == nil {
				return
			}
			api.DestroyTexture(t.id)
			t.id = 0
		},
	}
}

type gifCacheConfig struct {
	maxBytes    int64
	maxEntries  int
	maxTextures int
	workers     int
	fetchFn     func(ctx context.Context, rawURL string) ([]byte, bool, error)
	texOps      *gifTextureOps
	now         func() time.Time
}

type gifFetchReq struct {
	url string
	gen uint64
}

type gifDecodedResult struct {
	url       string
	gen       uint64
	player    *gifPlayer
	static    *image.NRGBA
	permanent bool
	errMsg    string
}

type gifCacheEntry struct {
	url              string
	state            gifLoadState
	errMsg           string
	player           *gifPlayer
	static           *image.NRGBA
	tex              *tex
	frameGen         uint64
	w, h             int
	memBytes         int64
	lastUsedSeq      uint64
	lastVisibleFrame int
	visible          bool
	userPaused       bool
	retries          int
	retryAt          time.Time
	permanentFail    bool
}

type gifCacheStats struct {
	Entries      int
	LiveTextures int
	VisibleCount int
	PlayingCount int
	TotalBytes   int64
	Evictions    uint64
}

// gifCache manages animated GIF decoding, viewport-only frame ticking, bounded
// LRU eviction, and strictly main-thread SDL texture ownership.
//
// Threading invariant:
//   - Background worker goroutines ONLY fetch bytes and CPU-decode GIF frames.
//     They NEVER mutate gifCache.entries and NEVER invoke SDL / texOps.
//   - All cache lookups, visibility updates, LRU eviction, and SDL texture
//     create/update/destroy calls happen strictly on the SDL main thread.
type gifCache struct {
	maxBytes    int64
	maxEntries  int
	maxTextures int
	workers     int
	fetchFn     func(ctx context.Context, rawURL string) ([]byte, bool, error)
	texOps      gifTextureOps
	nowFn       func() time.Time

	entries      map[string]*gifCacheEntry
	pending      map[string]uint64
	want         chan gifFetchReq
	done         chan gifDecodedResult
	seq          uint64
	useSeq       uint64
	totalBytes   int64
	liveTextures int
	evictions    uint64
	started      bool
	stopCancel   context.CancelFunc

	destroyMu      sync.Mutex
	pendingDestroy []*tex
}

func newGIFCache(cfg gifCacheConfig) *gifCache {
	if cfg.maxBytes <= 0 {
		cfg.maxBytes = gifCacheDefaultBytes
	}
	if cfg.maxEntries <= 0 {
		cfg.maxEntries = gifCacheDefaultMax
	}
	if cfg.maxTextures <= 0 {
		cfg.maxTextures = gifCacheDefaultTex
	}
	if cfg.workers <= 0 {
		cfg.workers = 3
	}
	ops := sdlGIFTextureOps()
	if cfg.texOps != nil {
		ops = *cfg.texOps
	}
	c := &gifCache{
		maxBytes:    cfg.maxBytes,
		maxEntries:  cfg.maxEntries,
		maxTextures: cfg.maxTextures,
		workers:     cfg.workers,
		fetchFn:     cfg.fetchFn,
		texOps:      ops,
		nowFn:       cfg.now,
		entries:     make(map[string]*gifCacheEntry),
		pending:     make(map[string]uint64),
		want:        make(chan gifFetchReq, 32),
		done:        make(chan gifDecodedResult, 32),
	}
	if c.fetchFn == nil {
		client := &http.Client{Timeout: 12 * time.Second}
		c.fetchFn = func(ctx context.Context, rawURL string) ([]byte, bool, error) {
			return fetchGIFBytes(ctx, client, rawURL)
		}
	}
	return c
}

func fetchGIFBytes(ctx context.Context, client *http.Client, rawURL string) ([]byte, bool, error) {
	if !mediaURL(rawURL) {
		return nil, true, io.ErrUnexpectedEOF
	}
	body, err := mediaResponse(ctx, client, rawURL, gifMaxRawBytes)
	if err != nil {
		return nil, false, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, gifMaxRawBytes+1))
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 || len(raw) > gifMaxRawBytes {
		return nil, true, io.ErrUnexpectedEOF
	}
	return raw, false, nil
}

func decodeGIFPayload(raw []byte, now time.Time) (*gifPlayer, *image.NRGBA, string) {
	if len(raw) == 0 || len(raw) > gifMaxRawBytes {
		return nil, nil, "Ảnh GIF không hợp lệ"
	}
	if playableGIF(raw) {
		if g, err := gif.DecodeAll(bytes.NewReader(raw)); err == nil && len(g.Image) > 1 {
			if p := newGIFPlayerFromGIF(g, now); p != nil {
				return p, nil, ""
			}
		}
		return nil, nil, "Ảnh GIF bị lỗi"
	}
	// Reject corrupt multi-frame or truncated GIF headers instead of crashing.
	if len(raw) >= 6 && (string(raw[:6]) == "GIF89a" || string(raw[:6]) == "GIF87a") {
		if im := decodeViewerImage(raw); im != nil {
			return nil, im, ""
		}
		return nil, nil, "Ảnh GIF bị lỗi"
	}
	if im := decodeViewerImage(raw); im != nil {
		return nil, im, ""
	}
	return nil, nil, "Định dạng ảnh không hợp lệ"
}

func (c *gifCache) clock() time.Time {
	if c != nil && c.nowFn != nil {
		return c.nowFn()
	}
	return time.Now()
}

func (c *gifCache) start(ctx context.Context, wg *sync.WaitGroup) {
	if c == nil || c.started {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.stopCancel = cancel
	c.started = true
	runWorker := func() {
		for {
			select {
			case <-runCtx.Done():
				return
			case req := <-c.want:
				raw, permanent, err := c.fetchFn(runCtx, req.url)
				var res gifDecodedResult
				res.url = req.url
				res.gen = req.gen
				if err != nil {
					res.permanent = permanent
					res.errMsg = "Không tải được GIF"
				} else {
					p, static, errMsg := decodeGIFPayload(raw, c.clock())
					res.player = p
					res.static = static
					res.errMsg = errMsg
					if errMsg != "" {
						res.permanent = true
					}
				}
				select {
				case <-runCtx.Done():
					return
				case c.done <- res:
					wakeUI()
				}
			}
		}
	}
	for range c.workers {
		if wg != nil {
			wg.Go(runWorker)
		} else {
			go runWorker()
		}
	}
}

func (c *gifCache) stop() {
	if c == nil {
		return
	}
	if c.stopCancel != nil {
		c.stopCancel()
		c.stopCancel = nil
	}
	c.started = false
}

// queueDestroyTexture records a texture handle to be destroyed strictly on the
// next main-thread flush, guaranteeing SDL_DestroyTexture never runs off-thread.
func (c *gifCache) queueDestroyTexture(t *tex) {
	if c == nil || t == nil {
		return
	}
	c.destroyMu.Lock()
	c.pendingDestroy = append(c.pendingDestroy, t)
	c.destroyMu.Unlock()
}

// flushDestroyed destroys any queued textures strictly on the SDL main thread.
func (c *gifCache) flushDestroyed() int {
	if c == nil {
		return 0
	}
	c.destroyMu.Lock()
	list := c.pendingDestroy
	c.pendingDestroy = nil
	c.destroyMu.Unlock()
	for _, t := range list {
		if c.texOps.destroy != nil {
			c.texOps.destroy(t)
		}
	}
	return len(list)
}

func (c *gifCache) touch(e *gifCacheEntry) {
	c.useSeq++
	e.lastUsedSeq = c.useSeq
}

func (c *gifCache) releaseEntry(e *gifCacheEntry) {
	if c == nil || e == nil {
		return
	}
	if e.tex != nil {
		if c.texOps.destroy != nil {
			c.texOps.destroy(e.tex)
		}
		e.tex = nil
		if c.liveTextures > 0 {
			c.liveTextures--
		}
	}
	c.totalBytes -= e.memBytes
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	e.memBytes = 0
	e.player = nil
	e.static = nil
	delete(c.entries, e.url)
}

func (c *gifCache) downgradeToStatic(e *gifCacheEntry) bool {
	if c == nil || e == nil || e.player == nil || e.player.canvas == nil {
		return false
	}
	first := e.player.canvas
	staticCopy := image.NewNRGBA(first.Bounds())
	copy(staticCopy.Pix, first.Pix)
	var texBytes int64
	if e.tex != nil {
		texBytes = int64(e.w) * int64(e.h) * 4
	}
	newBytes := int64(len(staticCopy.Pix)) + texBytes
	if saved := e.memBytes - newBytes; saved > 0 {
		c.totalBytes -= saved
		if c.totalBytes < 0 {
			c.totalBytes = 0
		}
	}
	e.player = nil
	e.static = staticCopy
	e.memBytes = newBytes
	return true
}

// evictToFit enforces decoded-frame RAM, entry count, and SDL texture caps
// using LRU ordering:
//   - Pass 1: evict offscreen (non-visible) entries first.
//   - Pass 2A: if still over RAM budget, downgrade oldest visible animated
//     entries in-place to static first-frame previews (frees ~95% RAM with ZERO
//     deletion, ZERO flicker, and ZERO HTTP re-fetch loops!).
//   - Pass 2B: only release visible entries as a last resort when entry/texture
//     caps require it or when even static-only bytes exceed maxBytes.
func (c *gifCache) evictToFit(incomingBytes int64, needTexture bool, keepURL string, allowIncomingDowngrade bool) {
	if c == nil {
		return
	}
	for {
		_, keepExists := c.entries[keepURL]
		overBytes := c.totalBytes+incomingBytes > c.maxBytes
		overEntries := len(c.entries) >= c.maxEntries
		if keepExists {
			overEntries = len(c.entries) > c.maxEntries
		}
		overTex := needTexture && c.liveTextures >= c.maxTextures
		if !overBytes && !overEntries && !overTex {
			return
		}
		var victim *gifCacheEntry
		// Pass 1: prefer offscreen (frozen) entries with oldest LRU sequence.
		for _, e := range c.entries {
			if e.url == keepURL {
				continue
			}
			if overTex && !overBytes && !overEntries && e.tex == nil {
				continue
			}
			if !e.visible {
				if victim == nil || e.lastUsedSeq < victim.lastUsedSeq {
					victim = e
				}
			}
		}
		if victim != nil {
			c.releaseEntry(victim)
			c.evictions++
			continue
		}
		// Pass 2A: never delete visible tiles while downgrading animated visible
		// tiles to static first-frame previews can satisfy the RAM budget!
		if overBytes {
			var animVictim *gifCacheEntry
			for _, e := range c.entries {
				if e.url == keepURL || !e.visible || e.player == nil {
					continue
				}
				if animVictim == nil || e.lastUsedSeq < animVictim.lastUsedSeq ||
					(e.lastUsedSeq == animVictim.lastUsedSeq && e.memBytes > animVictim.memBytes) {
					animVictim = e
				}
			}
			if animVictim != nil && c.downgradeToStatic(animVictim) {
				c.evictions++
				continue
			}
			// If the incoming entry itself is animated and can be downgraded to
			// static by admitDecoded, stop here instead of deleting visible tiles!
			if allowIncomingDowngrade && !overEntries && !overTex {
				return
			}
		}
		// Pass 2B: last-resort release when entry/texture caps or static bytes overflow.
		for _, e := range c.entries {
			if e.url == keepURL {
				continue
			}
			if overTex && !overBytes && !overEntries && e.tex == nil {
				continue
			}
			if victim == nil || e.lastUsedSeq < victim.lastUsedSeq {
				victim = e
			}
		}
		if victim == nil {
			return
		}
		c.releaseEntry(victim)
		c.evictions++
	}
}

func (c *gifCache) admitDecoded(url string, player *gifPlayer, static *image.NRGBA, errMsg string, permanent bool, now time.Time) *gifCacheEntry {
	e := c.entries[url]
	if e == nil {
		e = &gifCacheEntry{url: url}
		c.entries[url] = e
	}
	c.touch(e)
	if errMsg != "" || (player == nil && static == nil) {
		e.retries++
		if permanent || e.retries > gifDefaultRetries {
			e.permanentFail = true
			e.retryAt = time.Time{}
		} else {
			e.retryAt = now.Add(gifRetryDelay * time.Duration(e.retries))
		}
		if e.tex != nil {
			if c.texOps.destroy != nil {
				c.texOps.destroy(e.tex)
			}
			e.tex = nil
			if c.liveTextures > 0 {
				c.liveTextures--
			}
		}
		c.totalBytes -= e.memBytes
		if c.totalBytes < 0 {
			c.totalBytes = 0
		}
		e.memBytes = 0
		e.player = nil
		e.static = nil
		e.state = gifStateError
		if errMsg == "" {
			errMsg = "Không thể mở GIF"
		}
		e.errMsg = errMsg
		return e
	}

	var first *image.NRGBA
	var mem int64
	if player != nil {
		first = player.canvas
		mem = player.memBytes()
	} else {
		first = static
		mem = int64(len(static.Pix))
	}
	w, h := first.Rect.Dx(), first.Rect.Dy()
	// Account for GPU/SDL RGBA texture footprint as well.
	texBytes := int64(w) * int64(h) * 4
	entryBytes := mem + texBytes

	// If the full animated GIF exceeds the entire cache RAM budget on its own,
	// gracefully downgrade to a static first-frame preview to protect <50 MB RAM.
	if entryBytes > c.maxBytes && player != nil && first != nil {
		staticCopy := image.NewNRGBA(first.Bounds())
		copy(staticCopy.Pix, first.Pix)
		player = nil
		static = staticCopy
		first = staticCopy
		entryBytes = int64(len(staticCopy.Pix)) + texBytes
	}
	if entryBytes > c.maxBytes {
		e.state = gifStateError
		e.errMsg = "Ảnh GIF vượt giới hạn bộ nhớ"
		e.permanentFail = true
		return e
	}

	// Release any previous payload on this URL before evicting neighbors.
	if e.tex != nil {
		if c.texOps.destroy != nil {
			c.texOps.destroy(e.tex)
		}
		e.tex = nil
		if c.liveTextures > 0 {
			c.liveTextures--
		}
	}
	c.totalBytes -= e.memBytes
	if c.totalBytes < 0 {
		c.totalBytes = 0
	}
	e.memBytes = 0

	c.evictToFit(entryBytes, true, url, player != nil)
	// If all visible neighbors are already static and this animated GIF still
	// exceeds the remaining RAM budget, downgrade the incoming GIF itself to a
	// static first-frame preview instead of deleting visible tiles!
	if c.totalBytes+entryBytes > c.maxBytes && player != nil && first != nil {
		staticCopy := image.NewNRGBA(first.Bounds())
		copy(staticCopy.Pix, first.Pix)
		player = nil
		static = staticCopy
		first = staticCopy
		entryBytes = int64(len(staticCopy.Pix)) + texBytes
		c.evictToFit(entryBytes, true, url, false)
	}

	var t *tex
	if c.texOps.create != nil {
		t = c.texOps.create(first)
		if t != nil {
			c.liveTextures++
		}
	}
	e.player = player
	e.static = static
	e.tex = t
	e.w, e.h = w, h
	e.memBytes = entryBytes
	e.state = gifStateReady
	e.errMsg = ""
	e.retries = 0
	e.permanentFail = false
	c.totalBytes += entryBytes

	if e.player != nil {
		if e.userPaused {
			e.player.setPaused(true)
		}
		if !e.visible {
			e.player.setVisible(false, now)
		}
	}
	return e
}

// putRaw synchronously decodes and caches GIF bytes strictly on the main thread.
func (c *gifCache) putRaw(url string, data []byte, now time.Time) *gifCacheEntry {
	if c == nil || url == "" {
		return nil
	}
	c.flushDestroyed()
	p, static, errMsg := decodeGIFPayload(data, now)
	return c.admitDecoded(url, p, static, errMsg, errMsg != "", now)
}

func (c *gifCache) request(url string, now time.Time) *gifCacheEntry {
	if c == nil || url == "" {
		return nil
	}
	e := c.entries[url]
	if e != nil {
		c.touch(e)
		if e.state == gifStateReady || e.state == gifStateLoading {
			return e
		}
		if e.permanentFail || now.Before(e.retryAt) {
			return e
		}
	}
	if !mediaURL(url) {
		if e == nil {
			e = &gifCacheEntry{url: url, state: gifStateError, errMsg: "Nguồn GIF không được hỗ trợ", permanentFail: true}
			c.entries[url] = e
		}
		return e
	}
	if _, inFlight := c.pending[url]; inFlight {
		return e
	}
	if e == nil {
		e = &gifCacheEntry{url: url, state: gifStateLoading}
		c.entries[url] = e
		c.touch(e)
	} else {
		e.state = gifStateLoading
		e.errMsg = ""
	}
	if !c.started {
		e.state = gifStateIdle
		return e
	}
	c.seq++
	gen := c.seq
	select {
	case c.want <- gifFetchReq{url: url, gen: gen}:
		c.pending[url] = gen
	default:
		// Queue saturated; stay idle so next visible frame can retry cleanly.
		e.state = gifStateIdle
	}
	return e
}

// collect drains decoded GIF payloads from background workers and uploads their
// initial textures strictly on the SDL main thread.
func (c *gifCache) collect(now time.Time) bool {
	if c == nil {
		return false
	}
	c.flushDestroyed()
	changed := false
	for {
		select {
		case res := <-c.done:
			if c.pending[res.url] != res.gen {
				continue
			}
			delete(c.pending, res.url)
			c.admitDecoded(res.url, res.player, res.static, res.errMsg, res.permanent, now)
			changed = true
		default:
			return changed
		}
	}
}

func (c *gifCache) markVisible(url string, frameNum int, now time.Time) *gifCacheEntry {
	if c == nil || url == "" {
		return nil
	}
	e := c.request(url, now)
	if e == nil {
		return nil
	}
	c.touch(e)
	e.lastVisibleFrame = frameNum
	e.visible = true
	if e.player != nil {
		e.player.setVisible(true, now)
	}
	return e
}

// markVisibleInViewport enforces strict viewport-only animation: items outside
// the viewport rectangle are immediately frozen and never animate.
func (c *gifCache) markVisibleInViewport(url string, item, viewport gifViewportRect, frameNum int, now time.Time) (*gifCacheEntry, bool) {
	if c == nil || url == "" {
		return nil, false
	}
	if !item.intersects(viewport) {
		if e := c.entries[url]; e != nil {
			e.visible = false
			if e.player != nil {
				e.player.setVisible(false, now)
			}
			return e, false
		}
		return nil, false
	}
	return c.markVisible(url, frameNum, now), true
}

// syncVisibility freezes every cached GIF that was not drawn in frameNum.
func (c *gifCache) syncVisibility(frameNum int, now time.Time) {
	if c == nil {
		return
	}
	for _, e := range c.entries {
		if e.lastVisibleFrame != frameNum {
			if e.visible {
				e.visible = false
				if e.player != nil {
					e.player.setVisible(false, now)
				}
			}
		}
	}
}

// tick collects decoded frames and advances ONLY visible, unpaused GIFs,
// updating SDL textures strictly on the main thread.
func (c *gifCache) tick(now time.Time) bool {
	if c == nil {
		return false
	}
	changed := c.collect(now)
	for _, e := range c.entries {
		if !e.visible || e.state != gifStateReady || e.player == nil || e.player.paused || e.player.ended {
			continue
		}
		if e.player.advance(now) {
			e.frameGen++
			if e.tex != nil && c.texOps.update != nil {
				if !c.texOps.update(e.tex, e.player.canvas) {
					e.player.ended = true
				}
			}
			changed = true
		}
	}
	return changed
}

func (c *gifCache) togglePause(url string) bool {
	if c == nil || url == "" {
		return false
	}
	e := c.entries[url]
	if e == nil {
		return false
	}
	e.userPaused = !e.userPaused
	if e.player != nil {
		e.player.setPaused(e.userPaused)
	}
	return true
}

func (c *gifCache) setPaused(url string, paused bool) bool {
	if c == nil || url == "" {
		return false
	}
	e := c.entries[url]
	if e == nil {
		return false
	}
	e.userPaused = paused
	if e.player != nil {
		e.player.setPaused(paused)
	}
	return true
}

func (c *gifCache) isPaused(url string) bool {
	if c == nil || url == "" {
		return false
	}
	e := c.entries[url]
	if e == nil {
		return false
	}
	if e.player != nil {
		return e.player.paused
	}
	return e.userPaused
}

func (c *gifCache) hasActiveVisible() bool {
	if c == nil {
		return false
	}
	for _, e := range c.entries {
		if e.visible && e.state == gifStateReady && e.player != nil && !e.player.paused && !e.player.ended {
			return true
		}
	}
	return false
}

func (c *gifCache) stats() gifCacheStats {
	if c == nil {
		return gifCacheStats{}
	}
	st := gifCacheStats{
		Entries:      len(c.entries),
		LiveTextures: c.liveTextures,
		TotalBytes:   c.totalBytes,
		Evictions:    c.evictions,
	}
	for _, e := range c.entries {
		if e.visible {
			st.VisibleCount++
			if e.state == gifStateReady && e.player != nil && !e.player.paused && !e.player.ended {
				st.PlayingCount++
			}
		}
	}
	return st
}

// destroyAll releases every SDL texture strictly on the main thread and clears
// decoded frame memory.
func (c *gifCache) destroyAll() {
	if c == nil {
		return
	}
	c.stop()
	c.flushDestroyed()
	for url, e := range c.entries {
		if e.tex != nil {
			if c.texOps.destroy != nil {
				c.texOps.destroy(e.tex)
			}
			e.tex = nil
		}
		e.player = nil
		e.static = nil
		delete(c.entries, url)
	}
	clear(c.pending)
	c.totalBytes = 0
	c.liveTextures = 0
}

// Global animated GIF manager for timeline cards (F-038) and GIF popover tiles.
var gifAnims = newGIFCache(gifCacheConfig{})

func ensureGIFEngineStarted() {
	if gifAnims == nil {
		gifAnims = newGIFCache(gifCacheConfig{})
	}
	if !gifAnims.started && online != nil && online.ctx != nil {
		gifAnims.start(online.ctx, online.wg)
	}
}

// timelineGIFTexture returns the active animated SDL texture for a timeline GIF
// card, automatically tracking viewport visibility via the global render frame
// counter and falling back to the static thumbnail while loading.
func timelineGIFTexture(url, thumbURL string) (*tex, gifLoadState, bool) {
	ensureGIFEngineStarted()
	animURL := gifURL(url)
	thumb := gifURL(thumbURL)
	if animURL == "" {
		animURL = thumb
	}
	if animURL == "" {
		return nil, gifStateError, false
	}
	now := gifAnims.clock()
	gifAnims.collect(now)
	e := gifAnims.markVisible(animURL, frame, now)
	if e != nil && e.state == gifStateReady && e.tex != nil {
		paused := e.userPaused || (e.player != nil && e.player.paused)
		return e.tex, gifStateReady, paused
	}
	if e != nil && e.state == gifStateError {
		if thumb != "" && thumb != animURL {
			if t := previewTexture(thumb); t != nil {
				return t, gifStateReady, false
			}
		}
		return nil, gifStateError, false
	}
	fallback := thumb
	if fallback == "" {
		fallback = animURL
	}
	return previewTexture(fallback), gifStateLoading, false
}

func toggleTimelineGIF(url string) bool {
	if gifAnims == nil {
		return false
	}
	if clean := gifURL(url); clean != "" {
		return gifAnims.togglePause(clean)
	}
	return gifAnims.togglePause(url)
}

func tickTimelineGIFs(now time.Time) bool {
	if gifAnims == nil {
		return false
	}
	keepPopoutSuggestionGIFsVisible()
	gifAnims.syncVisibility(frame, now)
	changed := gifAnims.tick(now)
	if changed {
		for _, pc := range popoutChats {
			if pc != nil && pc.sub != nil && pc.sub.focused && len(pc.comp.suggestions.childGIFs) != 0 {
				pc.sub.dirty = true
			}
		}
	}
	return changed
}

func hasActiveTimelineGIFs() bool {
	if gifAnims == nil {
		return false
	}
	return gifAnims.hasActiveVisible()
}

func (c *gifCache) canvasFor(url string) (*image.NRGBA, uint64, bool) {
	if c == nil || url == "" {
		return nil, 0, false
	}
	e := c.entries[url]
	if e == nil || e.state != gifStateReady {
		return nil, 0, false
	}
	if e.player != nil && e.player.canvas != nil {
		return e.player.canvas, e.frameGen + 1, true
	}
	if e.static != nil {
		return e.static, 1, true
	}
	return nil, 0, false
}

func (c *gifCache) releaseOffscreen() int {
	if c == nil {
		return 0
	}
	var victims []*gifCacheEntry
	for _, e := range c.entries {
		if !e.visible {
			victims = append(victims, e)
		}
	}
	for _, e := range victims {
		c.releaseEntry(e)
	}
	return len(victims)
}

func (c *gifCache) invalidate(url string) {
	if c == nil || url == "" {
		return
	}
	if e := c.entries[url]; e != nil {
		c.releaseEntry(e)
	}
	delete(c.pending, url)
}

// timelineGIFCanvas returns the current decoded RGBA canvas and generation counter
// for an animated/static GIF entry so callers can render AA rounded corners cleanly.
func timelineGIFCanvas(url string) (*image.NRGBA, uint64, bool) {
	if gifAnims == nil || url == "" {
		return nil, 0, false
	}
	clean := gifURL(url)
	if clean == "" {
		clean = url
	}
	return gifAnims.canvasFor(clean)
}

func invalidateTimelineGIF(url string) {
	if gifAnims == nil || url == "" {
		return
	}
	gifAnims.invalidate(url)
	if clean := gifURL(url); clean != "" && clean != url {
		gifAnims.invalidate(clean)
	}
}

func clearGIFCache() {
	if gifAnims != nil {
		gifAnims.destroyAll()
	}
}
