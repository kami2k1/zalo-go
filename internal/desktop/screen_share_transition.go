package desktop

import (
	"context"
	"errors"
	"time"
)

// SDL owns the selected source and validates its window/display identity.
// The worker only starts the encoder and waits for the signaling response.
// No packet leaves the bridge until SDL commits this exact request.
type screenChange struct {
	ctx                    context.Context
	cancel                 context.CancelFunc
	enable, audio, capture bool
	source                 screenShareSource
	bridge                 *mediaBridge
	done                   chan screenReply
}

type screenReply struct {
	err      error
	signaled bool
}

func (ch *screenChange) label() string {
	if ch.enable {
		return "Hủy chia sẻ màn hình"
	}
	return "Đang dừng chia sẻ…"
}

// Cancel a pending share or stop an active share without starting a camera.
// Use the same OFF signaling path for hold, source loss and explicit camera OFF.
func (a *callState) stopSharingKeepCameraOff() {
	a.mu.Lock()
	pending := a.screenChange != nil && a.screenChange.enable
	sharing, b := a.screenSharing, a.bridge
	a.mu.Unlock()
	if !pending && !sharing {
		return
	}
	if b != nil {
		b.screenMu.Lock()
		b.preScreenCamPaused = true
		b.screenMu.Unlock()
	}
	_ = a.changeScreenShare(false, false, true)
}

const (
	screenCaptureWarning = "Chia sẻ màn hình không khả dụng trên thiết bị này"
	screenSignalWarning  = "Không thể thay đổi chia sẻ màn hình"
)

func (a *callState) setScreenShare(enable bool) error {
	return a.changeScreenShare(enable, false, false)
}

func (a *callState) changeScreenShare(enable, audio, async bool) error {
	if a == nil {
		return ErrCallInvalidState
	}
	a.mu.Lock()
	if a.screenChange != nil {
		if !enable && a.screenChange.enable {
			a.screenChange.cancel()
			a.mu.Unlock()
			wakeUI()
			return nil
		}
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	if a.released.Load() || a.phase == callEnded || enable && (a.phase != callConnected || a.localHold || a.remoteHold) {
		a.mu.Unlock()
		return ErrCallInvalidState
	}
	if a.screenSharing == enable {
		a.mu.Unlock()
		return nil
	}
	b := a.bridge
	real := !a.sample && b != nil && b.preparedReal.Load()
	if enable && (b == nil || async && !a.sample && (!real || !b.connected.Load() || a.transport == nil)) {
		a.mu.Unlock()
		return ErrScreenCaptureUnavailable
	}
	if enable && !a.screenSource.valid() {
		a.mu.Unlock()
		return ErrScreenCaptureUnavailable
	}
	// Allocate the surface on the SDL thread before the worker can publish
	// pixels or a render tick can read the pointer.
	if enable && real {
		b.videoMu.Lock()
		if b.screenSurface == nil {
			b.screenSurface = newVideoSurface()
		}
		b.videoMu.Unlock()
	}
	change := a.newScreenChangeLocked(enable, audio && real, enable && real)
	if !enable {
		a.screenSharing = false
		a.screenSource = screenShareSource{}
		a.screenAudioReady = nil
		if p := a.findParticipantLocked(a.selfID); p != nil {
			p.SharingScreen = false
		}
		if b != nil {
			b.screenAuthorized.Store(false)
		}
	}
	a.mu.Unlock()
	if !enable {
		// Stopping is local and final, regardless of the server response.
		if b != nil {
			b.stopScreenCapture()
		}
		a.reconcileVideoGate()
		a.sendLocalMediaState()
	}
	if async && !a.sample {
		a.startScreenWorker(change)
		a.markDirty()
		return nil
	}
	return a.finishScreenChange(change, a.runScreenChange(change))
}

func (a *callState) newScreenChangeLocked(enable, audio, capture bool) *screenChange {
	parent := context.Background()
	if a.bridge != nil && a.bridge.ctx != nil {
		parent = a.bridge.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	ch := &screenChange{ctx: ctx, cancel: cancel, enable: enable, audio: audio, capture: capture,
		bridge: a.bridge, source: a.screenSource, done: make(chan screenReply, 1)}
	a.screenChange = ch
	return ch
}

func (a *callState) startScreenWorker(ch *screenChange) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.screenChange != ch || a.phase == callEnded || a.released.Load() || ch.bridge == nil {
		ch.cancel()
		if a.screenChange == ch {
			a.screenChange = nil
		}
		return
	}
	ch.bridge.wg.Go(func() {
		ch.done <- a.runScreenChange(ch)
		wakeUI()
	})
}

func (a *callState) runScreenChange(ch *screenChange) screenReply {
	if ch.capture {
		b := ch.bridge
		exe := b.ffmpegExe
		var err error
		if exe == "" {
			exe, err = findFFmpeg()
		}
		src := ch.source.args
		if err == nil && len(src) == 0 {
			src, err = callScreenCaptureSourceFn(ch.ctx, exe)
		}
		if err == nil && len(src) == 0 {
			err = ErrScreenCaptureUnavailable
		}
		if err == nil {
			err = b.startScreenCaptureWaiting(ch.ctx, exe, src)
		}
		if err != nil {
			return screenReply{err: err}
		}
	}
	a.mu.Lock()
	if ch.ctx.Err() != nil || a.screenChange != ch || a.phase == callEnded || ch.enable && (a.phase != callConnected || a.remoteHold || a.localHold) {
		a.mu.Unlock()
		return screenReply{err: context.Canceled}
	}
	tr, peer, group, cid, host, self, sample, video := a.transport, a.peerID, a.isGroup, a.callID, a.hostID, a.selfID, a.sample, a.video
	a.mu.Unlock()
	if sample || tr == nil {
		return screenReply{}
	}
	ctx, cancel := context.WithTimeout(ch.ctx, 5*time.Second)
	defer cancel()
	var err error
	if group {
		b := ch.bridge
		_, err = tr.GroupCallShareScreen(ctx, map[string]any{
			"userId": self.String(), "callId": cid, "hostCall": host.String(), "status": boolInt(ch.enable),
			"audiostate": boolInt(b != nil && !b.muted.Load()), "videostate": boolInt(b != nil && video && !b.paused.Load()), "data": "",
		})
	} else {
		_, err = tr.RequestShareScreen(ctx, map[string]any{"uidTo": peer.String(), "callId": cid, "status": boolInt(ch.enable)})
	}
	return screenReply{err: err, signaled: true}
}

func (a *callState) finishScreenChange(ch *screenChange, reply screenReply) error {
	defer ch.cancel()
	a.mu.Lock()
	if a.screenChange != ch {
		a.mu.Unlock()
		return context.Canceled
	}
	a.screenChange = nil
	b := ch.bridge
	err := reply.err
	ended := a.phase == callEnded || a.released.Load() || b != a.bridge
	canceled := ch.ctx.Err() != nil || ended || ch.enable && (a.phase != callConnected || a.localHold || a.remoteHold)
	if canceled {
		err = context.Canceled
	}
	if ch.enable && !canceled && !ch.source.valid() {
		err = ErrScreenCaptureUnavailable
	}
	if ch.capture {
		b.screenMu.Lock()
		if err == nil && (!b.screenRunning.Load() || b.screenCmd == nil || b.ctx == nil || b.ctx.Err() != nil || !b.connected.Load()) {
			err = ErrScreenCaptureUnavailable
		}
		if err == nil {
			b.screenAuthorized.Store(true)
		} else {
			b.preScreenCamPaused = true
		}
		b.screenMu.Unlock()
	}
	if ch.enable && err == nil {
		a.screenSharing = true
		a.screenCheckAt = time.Time{}
		if p := a.findParticipantLocked(a.selfID); p != nil {
			p.SharingScreen = true
		}
		if ch.audio {
			a.screenAudioReady = b.startSystemAudio()
		}
	} else if ch.enable {
		a.screenSource = screenShareSource{}
	}
	if err == nil {
		if a.warning == screenCaptureWarning || a.warning == screenSignalWarning {
			a.warning = ""
		}
	} else if !canceled {
		a.warning = screenSignalWarning
		if ch.enable && (!reply.signaled || errors.Is(err, ErrScreenCaptureUnavailable)) {
			a.warning = screenCaptureWarning
		}
	}
	// A late success or transport timeout can leave the peer showing a
	// share that was never authorized locally. Serialize OFF before any retry.
	var undo *screenChange
	if ch.enable && err != nil && reply.signaled && !ended {
		undo = a.newScreenChangeLocked(false, false, false)
	}
	a.mu.Unlock()
	if ch.capture && err != nil {
		b.stopScreenCapturePaused()
	}
	if undo != nil {
		a.startScreenWorker(undo)
	}
	if !ended {
		a.reconcileVideoGate()
		if ch.enable {
			a.sendLocalMediaState()
		}
		a.update()
		a.markDirty()
	}
	return err
}

func (a *callState) pollScreenChange() bool {
	a.mu.Lock()
	ch, audio := a.screenChange, a.screenAudioReady
	a.mu.Unlock()
	if ch != nil {
		select {
		case reply := <-ch.done:
			err := a.finishScreenChange(ch, reply)
			if err != nil && !errors.Is(err, context.Canceled) {
				if ch.enable {
					notice("Không thể bắt đầu chia sẻ. Kiểm tra nguồn đã chọn và FFmpeg.")
				} else {
					notice("Đã ngừng phát màn hình. Chưa báo được cho đối phương.")
				}
			} else if ch.enable && err == nil && !ch.audio {
				notice("Đang chia sẻ màn hình")
			}
			return true
		default:
		}
	}
	if audio != nil {
		select {
		case ok := <-audio:
			a.mu.Lock()
			current := a.screenAudioReady == audio && a.screenSharing && a.phase == callConnected
			if a.screenAudioReady == audio {
				a.screenAudioReady = nil
			}
			a.mu.Unlock()
			if current {
				if ok && a.bridge.systemAudio.Load() != nil {
					notice("Đang chia sẻ màn hình và âm thanh hệ thống")
				} else {
					notice("Không mở được âm thanh hệ thống. Chỉ đang chia sẻ hình ảnh.")
				}
			}
			return true
		default:
		}
	}
	return false
}
