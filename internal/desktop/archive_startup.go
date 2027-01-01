package desktop

import (
	"context"
	"encoding/binary"
	"time"
)

// A first open may build indexes over several GB. Keep all SQLite work on
// the worker and all rendering on SDL. Until the account lock is loaded,
// the only interactive controls are the caption and Quit.
func awaitLoginArchive(parent context.Context, open func(context.Context) (*archive, error)) (*archive, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	type result struct {
		cache *archive
		err   error
	}
	done := make(chan result, 1)
	go func() {
		a, err := open(ctx)
		done <- result{a, err}
	}()
	complete := func(r result) (*archive, error) {
		if ctx.Err() != nil {
			if r.cache != nil {
				_ = r.cache.close()
			}
			return nil, context.Canceled
		}
		return r.cache, r.err
	}
	// Avoid a loading flash on a warm open.
	select {
	case r := <-done:
		return complete(r)
	case <-time.After(80 * time.Millisecond):
	}
	caption := screenLockState{hoverTitleBtn: -1}
	dirty := true
	for {
		select {
		case r := <-done:
			return complete(r)
		default:
		}
		if shouldRenderFrame(dirty, windowHidden, windowMinimized) {
			frame++
			evict()
			fill(0, 0, W, H, theme.bg)
			caption.drawWindowCaption("Zalo")
			center(W/2, H/2, pcFont14, openingLocalHistory.stage, theme.fg, 0)
			api.RenderPresent(renderer)
			dirty = false
		}
		var ev [64]byte
		if api.WaitEventTimeout(&ev, 80) == 0 {
			continue
		}
		code := binary.LittleEndian.Uint32(ev[:])
		switch code {
		case 0x100:
			cancel()
		case 0x300:
			key := binary.LittleEndian.Uint32(ev[20:])
			if ev[24]&0xc0 != 0 && (key == 'q' || key == 'Q') {
				cancel()
			}
		case 0x200, 0x400, 0x401, 0x1000, 0x1001:
			if code == 0x401 && windowToLogicalPx(int(int32(binary.LittleEndian.Uint32(ev[24:])))) >= titleH {
				continue
			}
			prev := caption.hoverTitleBtn
			if !caption.event(&ev) {
				cancel()
			}
			dirty = dirty || code == 0x200 || caption.hoverTitleBtn != prev
		default:
			if isWakeEvent(code) {
				clearWakeUI()
				drainSDLQueue()
			}
		}
	}
}
