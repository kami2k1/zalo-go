package desktop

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
	mic := w.b.connected.Load() && !w.b.muted.Load()
	loopback := s != nil && w.b.screenRunning.Load() && w.b.screenAuthorized.Load() && w.b.connected.Load()
	if mic && !loopback {
		return w.out.Write(p)
	}
	mixed := make([]byte, len(p))
	if mic {
		copy(mixed, p)
	}
	if loopback {
		s.mix(mixed)
	}
	if !w.b.connected.Load() || mic && w.b.muted.Load() || loopback && (w.b.systemAudio.Load() != s || !w.b.screenAuthorized.Load()) {
		clear(mixed)
	}
	n, err := w.out.Write(mixed)
	clear(mixed)
	return n, err
}

func (b *mediaBridge) stopSystemAudio() {
	b.screenMu.Lock()
	defer b.screenMu.Unlock()
	b.stopSystemAudioLocked()
}

func (b *mediaBridge) stopSystemAudioLocked() {
	if s := b.pendingSystemAudio; s != nil {
		b.pendingSystemAudio = nil
		s.cancel()
	}
	if s := b.systemAudio.Swap(nil); s != nil {
		s.cancel()
	}
}

// Startup can wait on the Windows audio service. Signal readiness without
// holding the screen lock so OFF and hangup can revoke consent immediately.
func (b *mediaBridge) startSystemAudio() <-chan bool {
	return b.startSystemAudioWith(runSystemAudio)
}

func (b *mediaBridge) startSystemAudioWith(run func(context.Context, *shareAudioStream, func()) error) <-chan bool {
	ready := make(chan bool, 1)
	b.screenMu.Lock()
	defer b.screenMu.Unlock()
	if !b.screenRunning.Load() || !b.screenAuthorized.Load() || b.ctx == nil || b.ctx.Err() != nil {
		ready <- false
		return ready
	}
	b.stopSystemAudioLocked()
	ctx, cancel := context.WithCancel(b.ctx)
	s := &shareAudioStream{cancel: cancel}
	b.pendingSystemAudio = s
	var once sync.Once
	report := func(ok bool) { once.Do(func() { ready <- ok; wakeUI() }) }
	timeout := time.AfterFunc(3*time.Second, func() {
		b.screenMu.Lock()
		defer b.screenMu.Unlock()
		if b.pendingSystemAudio == s {
			b.pendingSystemAudio = nil
			cancel()
			report(false)
		}
	})
	b.wg.Go(func() {
		defer cancel()
		defer func() {
			timeout.Stop()
			b.screenMu.Lock()
			if b.pendingSystemAudio == s {
				b.pendingSystemAudio = nil
			}
			b.systemAudio.CompareAndSwap(s, nil)
			b.screenMu.Unlock()
			report(false)
			s.mu.Lock()
			clear(s.pcm[:cap(s.pcm)])
			s.pcm = nil
			s.mu.Unlock()
			wakeUI()
		}()
		_ = run(ctx, s, func() {
			b.screenMu.Lock()
			defer b.screenMu.Unlock()
			if ctx.Err() == nil && b.pendingSystemAudio == s && b.screenRunning.Load() && b.screenAuthorized.Load() {
				timeout.Stop()
				b.pendingSystemAudio = nil
				b.systemAudio.Store(s)
				report(true)
			}
		})
	})
	return ready
}

func (a *callState) screenShareAction() {
	if a == nil {
		return
	}
	a.mu.Lock()
	sharing, sample, change := a.screenSharing, a.sample, a.screenChange
	a.mu.Unlock()
	if change != nil {
		if change.enable {
			change.cancel()
			notice("Đang hủy chia sẻ màn hình…")
		} else {
			notice("Đang dừng chia sẻ màn hình…")
		}
		return
	}
	if sharing {
		if err := a.changeScreenShare(false, false, true); err != nil {
			notice("Đã ngừng phát màn hình. Chưa báo được cho đối phương.")
		}
		return
	}
	a.openSharePicker(listScreenShareSources(), sample)
}

func (a *callState) openSharePicker(sources []screenShareSource, sample bool) {
	embedded := a.screen != nil && sheet == a.screen && !callSubSheetActive
	restore := func() {
		if embedded && a == activeCall && !a.released.Load() {
			a.show()
		}
	}
	selected := 0
	audioSupported := runtime.GOOS == "windows" && !sample
	shareAudio := false
	d := newSheet("Chia sẻ màn hình", nil)
	if embedded {
		d.goBack = restore
		d.backOnDismiss = true
	}
	d.ok = "Bắt đầu chia sẻ"
	d.cancelLabel = "Hủy"
	d.addDisabled("Window_24_Line", "Chọn nội dung cần chia sẻ", "Chỉ phát sau khi bạn bấm Bắt đầu chia sẻ")
	d.addCheckbox("Speaker_s2_24_Filled", "Chia sẻ âm thanh hệ thống", "Bao gồm âm thanh ứng dụng và thông báo, kể cả khi tắt mic", false, func() {
		if !audioSupported {
			return
		}
		shareAudio = !shareAudio
		d.rows[1].checked = shareAudio
		wakeUI()
	})
	if !audioSupported {
		d.rows[1].disabled = true
		d.rows[1].detail = "Chỉ có trên cuộc gọi thật ở Windows"
	}
	sourceRowStart := len(d.rows)
	d.at = sourceRowStart
	for i, source := range sources {
		idx := i
		d.addRadio(source.label, source.detail, idx == selected, func() {
			selected = idx
			d.status = ""
			for j := range d.rows {
				if d.rows[j].control == sheetControlRadio {
					d.rows[j].checked = j-sourceRowStart == selected
				}
			}
			wakeUI()
		})
	}
	d.accept = func(string) {
		if d != sheet {
			return
		}
		if a != activeCall || a.released.Load() {
			dismissSheet()
			return
		}
		if selected < 0 || selected >= len(sources) || !sources[selected].valid() {
			d.status = "Nguồn đã đóng hoặc thay đổi. Vui lòng chọn lại."
			return
		}
		a.mu.Lock()
		a.screenSource = sources[selected]
		a.mu.Unlock()
		dismissSheet()
		restore()
		if err := a.changeScreenShare(true, shareAudio, true); err != nil {
			notice("Không thể bắt đầu chia sẻ màn hình. Kiểm tra nguồn đã chọn và FFmpeg.")
			return
		}
		if sample {
			notice("Đang chia sẻ màn hình")
		}
		a.markDirty()
	}
}
