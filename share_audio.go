package main

import (
	"context"
	"encoding/binary"
	"io"
	"runtime"
	"sync"
	"time"
)

// Loopback never replaces the microphone. Its separate bounded PCM queue
// is published only for an explicitly approved, running desktop capture.
type shareAudioStream struct {
	cancel context.CancelFunc
	mu     sync.Mutex
	pcm    []byte
}

func (s *shareAudioStream) push(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	const maxBytes = 16000 * 2 / 10 // 100 ms of mono s16le
	if len(p) > maxBytes {
		p = p[len(p)-maxBytes:]
	}
	if excess := len(s.pcm) + len(p) - maxBytes; excess > 0 {
		s.pcm = s.pcm[:copy(s.pcm, s.pcm[excess:])]
	}
	s.pcm = append(s.pcm, p...)
}

func (s *shareAudioStream) mix(p []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := min(len(p), len(s.pcm)) &^ 1
	for i := 0; i < n; i += 2 {
		mic := int(int16(binary.LittleEndian.Uint16(p[i:])))
		system := int(int16(binary.LittleEndian.Uint16(s.pcm[i:])))
		binary.LittleEndian.PutUint16(p[i:], uint16(max(-32768, min(32767, mic+system))))
	}
	s.pcm = s.pcm[:copy(s.pcm, s.pcm[n:])]
}

type shareAudioWriter struct {
	b   *mediaBridge
	out io.Writer
}

func (w shareAudioWriter) Write(p []byte) (int, error) {
	s := w.b.systemAudio.Load()
	if s == nil || !w.b.screenRunning.Load() || !w.b.connected.Load() {
		return w.out.Write(p)
	}
	mixed := make([]byte, len(p))
	if !w.b.muted.Load() {
		copy(mixed, p)
	}
	s.mix(mixed)
	if w.b.systemAudio.Load() != s {
		clear(mixed)
	}
	n, err := w.out.Write(mixed)
	clear(mixed)
	return n, err
}

func (b *mediaBridge) stopSystemAudio() {
	if s := b.systemAudio.Swap(nil); s != nil {
		s.cancel()
	}
}

func (b *mediaBridge) startSystemAudio() bool {
	b.screenMu.Lock()
	if !b.screenRunning.Load() || b.ctx == nil || b.ctx.Err() != nil {
		b.screenMu.Unlock()
		return false
	}
	b.stopSystemAudio()
	ctx, cancel := context.WithCancel(b.ctx)
	s := &shareAudioStream{cancel: cancel}
	ready := make(chan bool, 1)
	b.wg.Go(func() {
		defer cancel()
		defer func() {
			b.systemAudio.CompareAndSwap(s, nil)
			s.mu.Lock()
			clear(s.pcm[:cap(s.pcm)])
			s.pcm = nil
			s.mu.Unlock()
			wakeUI()
		}()
		_ = runSystemAudio(ctx, s, func() {
			if ctx.Err() == nil {
				b.systemAudio.Store(s)
				ready <- true
			}
		})
	})
	defer b.screenMu.Unlock()
	select {
	case <-ready:
		return b.systemAudio.Load() == s
	case <-ctx.Done():
		return false
	case <-time.After(3 * time.Second):
		cancel()
		b.systemAudio.CompareAndSwap(s, nil)
		return false
	}
}

func (a *callState) screenShareAction() {
	if a == nil {
		return
	}
	a.mu.Lock()
	sharing, sample := a.screenSharing, a.sample
	a.mu.Unlock()
	if sharing {
		_ = a.setScreenShare(false)
		return
	}
	d := newSheet("Chia sẻ toàn màn hình", nil)
	start := func(audio bool) {
		dismissSheet()
		if a != activeCall || a.released.Load() {
			return
		}
		if err := a.setScreenShare(true); err != nil {
			return
		}
		if audio && !a.bridge.startSystemAudio() {
			notice("Không mở được âm thanh hệ thống. Chỉ đang chia sẻ hình ảnh.")
		}
		a.markDirty()
	}
	d.add("Window_24_Line", "Chỉ chia sẻ hình ảnh", "Mọi màn hình đều hiển thị. Mic giữ nguyên trạng thái.", func() { start(false) })
	if runtime.GOOS == "windows" && !sample {
		d.add("Speaker_s2_24_Filled", "Chia sẻ cả âm thanh hệ thống", "Gồm âm thanh cuộc gọi và thông báo, kể cả khi tắt mic", func() { start(true) })
	} else {
		d.add("Speaker_s2_24_Filled", "Không chia sẻ âm thanh hệ thống", "Tùy chọn này có trên cuộc gọi thật ở Windows", nil)
	}
	d.add("Close_24_Line", "Hủy", "", dismissSheet)
}
