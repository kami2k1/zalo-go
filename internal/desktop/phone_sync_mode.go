package desktop

import (
	"context"
	"errors"

	zalo "github.com/kami2k1/zalo-api"
)

const ModePhoneTransferAutomatic TransferMode = "phone_transfer_auto"

// Internal entry-point identifiers use the V2 numbering only for diagnostics.
// Legacy has a different source enum; these values never go into a V1 payload.
type phoneSyncSource int

const (
	phoneSyncAuto       phoneSyncSource = 0
	phoneSyncBanner     phoneSyncSource = 1
	phoneSyncFirstLogin phoneSyncSource = 3
	phoneSyncSettings   phoneSyncSource = 6
	phoneSyncManual     phoneSyncSource = 11
)

var errPhoneSyncConfigMissing = errors.New("phone sync feature configuration unavailable")

// The PC chooses a protocol before starting, from server feature flags and
// the entry point. A failed V2 request never silently starts a different run.
func configuredPhoneTransferMode(cfg zalo.PhoneSyncConfig, source phoneSyncSource) (TransferMode, error) {
	v2 := cfg.V2Enabled
	switch source {
	case phoneSyncSettings:
		v2 = v2 && cfg.V2SettingEnabled
	case phoneSyncAuto:
		v2 = v2 && cfg.V2AutoSyncEnabled
	}
	if v2 {
		return ModePhoneTransferV2, nil
	}
	legacy := cfg.LegacyEnabled && !cfg.LegacyOffFeature
	switch source {
	case phoneSyncManual:
		legacy = legacy && cfg.LegacyManualEnabled
	case phoneSyncFirstLogin:
		legacy = legacy && cfg.LegacyFirstLoginEnabled
	}
	if legacy {
		return ModePhoneTransferV1, nil
	}
	if !cfg.V2EnabledSet && !cfg.LegacyEnabledSet {
		return "", errPhoneSyncConfigMissing
	}
	return "", &TransferError{Code: TransferErrFeatureDisabled, Message: "phone sync is disabled for this entry point"}
}

type phoneTransferModeResolver interface {
	ResolvePhoneTransferMode(context.Context, phoneSyncSource) (TransferMode, error)
}

func (m *PhoneTransferManager) phoneSyncRetrySource() phoneSyncSource {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.uiPhoneSyncSourceSet {
		return m.uiPhoneSyncSource
	}
	return phoneSyncManual
}

func (z *zaloTransferAPI) ResolvePhoneTransferMode(ctx context.Context, source phoneSyncSource) (TransferMode, error) {
	return z.resolveRequestedMode(ctx, source, ModePhoneTransferAutomatic)
}

func (z *zaloTransferAPI) resolveRequestedMode(ctx context.Context, source phoneSyncSource, requested TransferMode) (TransferMode, error) {
	if z == nil || z.c == nil {
		return "", ErrTransferPipelineIncomplete
	}
	resolve := func() (TransferMode, error) {
		cfg := z.c.PhoneSyncConfig()
		switch requested {
		case ModePhoneTransferV1:
			cfg.V2Enabled = false
			cfg.V2EnabledSet = false
		case ModePhoneTransferV2:
			cfg.LegacyEnabled = false
			cfg.LegacyEnabledSet = false
		}
		return configuredPhoneTransferMode(cfg, source)
	}
	mode, err := resolve()
	if !errors.Is(err, errPhoneSyncConfigMissing) {
		return mode, err
	}
	if z.c.Auth == nil {
		return "", &TransferError{Code: TransferErrSyncConfigUnavailable, Message: "missing server configuration provider"}
	}
	if _, err = z.c.Auth.GetServerInfo(ctx); err != nil {
		return "", &TransferError{Code: TransferErrNetwork, Message: "cannot load sync feature configuration", Err: err}
	}
	mode, err = resolve()
	if errors.Is(err, errPhoneSyncConfigMissing) {
		err = &TransferError{Code: TransferErrSyncConfigUnavailable, Message: "server response omitted sync feature configuration"}
	}
	return mode, err
}
