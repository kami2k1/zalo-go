package desktop

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
)

// Explicit live interoperability diagnostic. Close the native app first: this
// uses its saved session and archive. Logs contain phases and counters only.
func TestLivePhoneTransferProtocol(t *testing.T) {
	var mode TransferMode
	switch os.Getenv("LIVE_PHONE_TRANSFER_PROTOCOL") {
	case "v1":
		mode = ModePhoneTransferV1
	case "v2":
		mode = ModePhoneTransferV2
	default:
		t.Skip("opt-in phone transfer interoperability check")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	cfg, err := clientConfig(true)
	if err != nil {
		t.Fatal("cannot configure saved session")
	}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("cannot open saved session")
	}
	defer c.Close()
	if c.Session().SelfID.IsEmpty() {
		t.Fatal("saved signed-in session is unavailable")
	}
	if err := c.Auth.LoginSession(ctx, c.Session()); err != nil {
		t.Fatal("cannot restore saved session")
	}
	if err := c.Auth.RefreshSession(ctx); err != nil {
		t.Fatalf("cannot refresh saved session: category=%s", classifyAuthError(err).Kind)
	}
	if _, err := c.Auth.GetServerInfo(ctx); err != nil {
		t.Fatalf("cannot read feature configuration: category=%s", classifyAuthError(err).Kind)
	}
	flags := c.PhoneSyncConfig()
	if mode == ModePhoneTransferV1 && (!flags.LegacyEnabled || flags.LegacyOffFeature || !flags.LegacyManualEnabled) {
		t.Fatal("server does not enable manual V1 transfer")
	}
	if mode == ModePhoneTransferV2 && !flags.V2Enabled {
		t.Fatal("server does not enable V2 transfer")
	}
	root, err := appDir()
	if err != nil {
		t.Fatal("cannot locate app archive")
	}
	a, err := openArchive(root, c.SelfID())
	if err != nil {
		t.Fatal("cannot open app archive; close the native app first")
	}
	defer a.close()
	m := NewAccountPhoneTransferManager(c, a)
	defer m.cancelForShutdown()
	var progressMu sync.Mutex
	var previous TransferSnapshot
	m.onSnapshotChange = func(s TransferSnapshot) {
		progressMu.Lock()
		defer progressMu.Unlock()
		if s.State != previous.State || s.MobileStatus != previous.MobileStatus || s.ReceivedChunks != previous.ReceivedChunks || s.ImportedMessages != previous.ImportedMessages || s.ErrorCode != previous.ErrorCode {
			t.Logf("protocol=%s phase=%s mobile_status=%d received=%d imported=%d error=%s", mode, s.State, s.MobileStatus, s.ReceivedChunks, s.ImportedMessages, s.ErrorCode)
			previous = s
		}
	}
	unbind := m.BindClient(c)
	defer unbind()
	connected := make(chan struct{}, 1)
	unsubConnected := c.Handle.OnConnected(func(context.Context, event.Connected) {
		select {
		case connected <- struct{}{}:
		default:
		}
	})
	defer unsubConnected()
	unsubControl := c.Handle.OnSyncState(func(_ context.Context, ev event.SyncState) {
		switch ev.Action {
		case "user_confirm", "syncmsg_info", "transfer_status", "upload_batch", "transfer_error":
			var status struct {
				Status     int `json:"status"`
				UserAction int `json:"user_action"`
				ErrorCode  int `json:"error_code"`
			}
			_ = json.Unmarshal(decodeObject(ev.Data), &status)
			t.Logf("control_action=%s status=%d user_action=%d error_code=%d", ev.Action, status.Status, status.UserAction, status.ErrorCode)
		}
	})
	defer unsubControl()
	listenCtx, stopListener := context.WithCancel(ctx)
	listenDone := make(chan error, 1)
	go func() { listenDone <- c.Listen(listenCtx) }()
	defer func() {
		stopListener()
		_ = c.Close()
		select {
		case <-listenDone:
		case <-time.After(5 * time.Second):
			t.Error("listener did not stop")
		}
		c.Handle.Wait()
	}()
	select {
	case <-connected:
		t.Log("saved session WebSocket connected; requesting phone transfer")
	case <-listenDone:
		listenDone <- nil
		t.Fatal("saved session listener stopped before connection")
	case <-ctx.Done():
		t.Fatal("timed out connecting saved session")
	}
	s, err := m.RunPhoneTransfer(ctx, PhoneTransferOptions{Mode: mode})
	t.Logf("result phase=%s mobile_status=%d received=%d imported=%d error=%s", s.State, s.MobileStatus, s.ReceivedChunks, s.ImportedMessages, s.ErrorCode)
	if err != nil {
		t.Error("live phone transfer did not complete; see sanitized phase/control trace")
	}
}
