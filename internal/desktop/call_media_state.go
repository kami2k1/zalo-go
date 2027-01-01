package desktop

import (
	"context"
	"time"
)

const mediaStateSyncWarning = "Chưa đồng bộ được trạng thái mic/camera với đối phương"

type localMediaState struct {
	transport callTransport
	group     bool
	payload   map[string]any
	version   uint64
}

func (a *callState) queueLocalMediaState() {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.sample || a.transport == nil || a.bridge == nil || (a.phase != callConnected && a.phase != callHeld) {
		a.mu.Unlock()
		return
	}
	state := &localMediaState{transport: a.transport, group: a.isGroup}
	held := a.mediaHeldLocked()
	muted, camOn := held || a.bridge.muted.Load(), !held && a.video && !a.bridge.paused.Load()
	if a.isGroup {
		callState := 3
		if held {
			callState = 4
		}
		state.payload = map[string]any{"callId": a.callID, "hostCall": a.hostID.String(), "userId": a.selfID.String(), "callstate": callState, "audiostate": boolInt(!muted), "videostate": boolInt(camOn), "params": ""}
	} else {
		if a.peerID == "" {
			a.mu.Unlock()
			return
		}
		// The existing 12006 contract uses 1 for camera on and 1 for microphone muted.
		state.payload = map[string]any{"calleeId": a.peerID.String(), "callId": a.callID, "isOnCam": boolInt(camOn), "isOnMic": boolInt(muted), "data": ""}
	}
	a.mediaStateMu.Lock()
	a.mediaStateVersion++
	state.version = a.mediaStateVersion
	a.mediaStatePending = state
	if a.mediaStateRunning {
		a.mediaStateMu.Unlock()
		a.mu.Unlock()
		return
	}
	a.mediaStateRunning = true
	a.mediaStateMu.Unlock()
	a.mu.Unlock()
	go a.flushLocalMediaState()
}

// One worker serializes requests per call. Rapid toggles replace the pending
// snapshot, so a slow camera-on response cannot arrive after a later camera-off.
func (a *callState) flushLocalMediaState() {
	for {
		a.mediaStateMu.Lock()
		state := a.mediaStatePending
		a.mediaStatePending = nil
		if state == nil {
			a.mediaStateRunning = false
			a.mediaStateMu.Unlock()
			return
		}
		a.mediaStateMu.Unlock()
		a.mu.Lock()
		ended := a.phase == callEnded
		a.mu.Unlock()
		if ended || a.released.Load() {
			continue
		}
		var err error
		for attempt := 0; attempt < 2; attempt++ {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			a.mu.Lock()
			a.mediaStateMu.Lock()
			obsolete := a.phase == callEnded || a.released.Load() || state.version != a.mediaStateVersion
			if !obsolete {
				a.mediaStateCancel = stop
			}
			a.mediaStateMu.Unlock()
			a.mu.Unlock()
			if obsolete {
				stop()
				break
			}
			if state.group {
				_, err = state.transport.GroupCallBroadcast(ctx, state.payload)
			} else {
				_, err = state.transport.GetInfo(ctx, state.payload)
			}
			stop()
			a.mediaStateMu.Lock()
			a.mediaStateCancel = nil
			superseded := state.version != a.mediaStateVersion
			a.mediaStateMu.Unlock()
			if err == nil || superseded {
				break
			}
		}
		a.mediaStateMu.Lock()
		current := state.version == a.mediaStateVersion
		a.mediaStateMu.Unlock()
		if !current {
			continue
		}
		a.mu.Lock()
		if a.phase != callEnded {
			if err != nil {
				if a.warning == "" || a.warning == mediaStateSyncWarning {
					a.warning = mediaStateSyncWarning
				}
			} else if a.warning == mediaStateSyncWarning {
				a.warning = ""
			}
		}
		a.mu.Unlock()
		// SDL polls warning under a.mu. Never touch textures or windows from this worker.
		wakeUI()
	}
}

func (a *callState) cancelLocalMediaState() {
	a.mediaStateMu.Lock()
	a.mediaStateVersion++
	a.mediaStatePending = nil
	cancel := a.mediaStateCancel
	a.mediaStateCancel = nil
	a.mediaStateMu.Unlock()
	if cancel != nil {
		cancel()
	}
}
