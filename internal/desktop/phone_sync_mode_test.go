package desktop

import (
	"context"
	"encoding/json"
	"errors"
	zalo "github.com/kami2k1/zalo-api"
	"testing"
	"time"
)

// Existing transfer fixtures model a device whose server enables V2.
func (m *mockTransferAPI) ResolvePhoneTransferMode(context.Context, phoneSyncSource) (TransferMode, error) {
	return ModePhoneTransferV2, nil
}

func TestPhoneSyncModeUsesServerFlagsAndEntrySource(t *testing.T) {
	cfg := zalo.PhoneSyncConfig{
		LegacyEnabled: true, LegacyEnabledSet: true, LegacyManualEnabled: true, LegacyFirstLoginEnabled: true, LegacyOverQueueEnabled: true,
		V2Enabled: true, V2EnabledSet: true, V2SettingEnabled: true, V2AutoSyncEnabled: true,
	}
	for _, tc := range []struct {
		name   string
		source phoneSyncSource
		change func(*zalo.PhoneSyncConfig)
		want   TransferMode
	}{
		{"settings-v2", phoneSyncSettings, func(*zalo.PhoneSyncConfig) {}, ModePhoneTransferV2},
		{"settings-v1", phoneSyncSettings, func(c *zalo.PhoneSyncConfig) { c.V2SettingEnabled = false }, ModePhoneTransferV1},
		{"manual-independent-of-setting", phoneSyncManual, func(c *zalo.PhoneSyncConfig) { c.V2SettingEnabled = false }, ModePhoneTransferV2},
		{"banner-independent-of-setting", phoneSyncBanner, func(c *zalo.PhoneSyncConfig) { c.V2SettingEnabled = false }, ModePhoneTransferV2},
		{"manual-v1", phoneSyncManual, func(c *zalo.PhoneSyncConfig) { c.V2Enabled = false }, ModePhoneTransferV1},
		{"settings-legacy-independent-of-manual", phoneSyncSettings, func(c *zalo.PhoneSyncConfig) { c.V2Enabled = false; c.LegacyManualEnabled = false }, ModePhoneTransferV1},
		{"manual-disabled", phoneSyncManual, func(c *zalo.PhoneSyncConfig) { c.V2Enabled = false; c.LegacyManualEnabled = false }, ""},
		{"legacy-off", phoneSyncManual, func(c *zalo.PhoneSyncConfig) { c.V2Enabled = false; c.LegacyOffFeature = true }, ""},
		{"first-login-disabled", phoneSyncFirstLogin, func(c *zalo.PhoneSyncConfig) { c.V2Enabled = false; c.LegacyFirstLoginEnabled = false }, ""},
		{"automatic-source-v1", phoneSyncAuto, func(c *zalo.PhoneSyncConfig) { c.V2AutoSyncEnabled = false }, ModePhoneTransferV1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cfg
			tc.change(&c)
			got, err := configuredPhoneTransferMode(c, tc.source)
			if got != tc.want || (tc.want == "" && err == nil) || (tc.want != "" && err != nil) {
				t.Fatalf("got (%q,%v), want %q", got, err, tc.want)
			}
		})
	}
	if _, err := configuredPhoneTransferMode(zalo.PhoneSyncConfig{}, phoneSyncSettings); !errors.Is(err, errPhoneSyncConfigMissing) {
		t.Fatalf("unknown config silently selected a protocol: %v", err)
	}
}

type reviewModeResolver struct {
	*mockTransferAPI
	mode   TransferMode
	source chan phoneSyncSource
}

func (m *reviewModeResolver) ResolvePhoneTransferMode(_ context.Context, s phoneSyncSource) (TransferMode, error) {
	m.source <- s
	return m.mode, nil
}
func TestAutomaticPhoneSyncRoutesEnabledLegacyProtocol(t *testing.T) {
	testSocialState(t)
	_, _, api, mgr, _ := openTestTransferSetup(t, "100")
	called := make(chan struct{}, 1)
	api.onPullV1 = func(map[string]any) (json.RawMessage, error) {
		called <- struct{}{}
		return nil, errors.New("stop after observing V1 request")
	}
	selector := &reviewModeResolver{mockTransferAPI: api, mode: ModePhoneTransferV1, source: make(chan phoneSyncSource, 1)}
	mgr.api = selector
	online = &network{ctx: t.Context(), bgSyncActions: make(chan func(), 16)}
	if !startBackgroundPhoneTransferFrom(mgr, ModePhoneTransferAutomatic, phoneSyncSettings) {
		t.Fatal("automatic sync did not start")
	}
	if mgr.phoneSyncRetrySource() != phoneSyncSettings {
		t.Fatal("retry would lose the settings entry point")
	}
	select {
	case got := <-selector.source:
		if got != phoneSyncSettings {
			t.Fatal("lost entry source")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no mode selection")
	}
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Fatal("enabled legacy mode did not call PullMobileMsg")
	}
	until := time.Now().Add(2 * time.Second)
	for time.Now().Before(until) {
		mgr.mu.Lock()
		pending := mgr.uiStartPending
		mgr.mu.Unlock()
		if !pending {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("failed protocol request retained start reservation")
}

func TestPhoneSyncStartKeepsCommittedTransferAwaitingACK(t *testing.T) {
	testSocialState(t)
	online = &network{ctx: t.Context(), bgSyncActions: make(chan func(), 16)}
	mgr := NewPhoneTransferManager(PhoneTransferConfig{})
	mgr.state = TransferAckPending
	mgr.mode = ModePhoneTransferV2
	mgr.importedCommitted = true
	if startBackgroundPhoneTransferFrom(mgr, ModePhoneTransferAutomatic, phoneSyncSettings) {
		t.Fatal("new phone sync displaced an imported transfer awaiting ACK")
	}
	if startBackgroundPCBackupUpload(mgr) {
		t.Fatal("new backup displaced an imported transfer awaiting ACK")
	}
	if !mgr.Snapshot().CanRetryAck || mgr.Snapshot().Mode != ModePhoneTransferV2 {
		t.Fatal("pending completion was lost")
	}
}
