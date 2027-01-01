package desktop

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// Opt-in diagnostic: only fetch feature configuration. It never connects a
// message listener or requests a transfer, and never prints session contents.
func TestLivePhoneSyncFlagsReadOnly(t *testing.T) {
	if os.Getenv("LIVE_SYNC_CONFIG_PROBE") != "1" {
		t.Skip("opt-in read-only feature configuration probe")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("cannot configure saved session")
	}
	before, err := os.Stat(cfg.SessionFile)
	if err != nil {
		t.Fatal("saved session is unavailable")
	}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("cannot open saved session")
	}
	defer c.Close()
	if c.Session().SelfID.IsEmpty() {
		t.Fatal("saved session has no signed-in account")
	}
	version := c.Session()
	t.Logf("native client metadata: zpw_version=%d zpw_type=%d login_type=%d", version.ZPWVersion, version.ZPWType, version.LoginType)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if response, err := c.Auth.GetServerInfo(ctx); err != nil {
		t.Fatalf("read-only server configuration request failed: category=%s", classifyAuthError(err).Kind)
	} else {
		logSyncFeaturePresence(t, "settings", version.ZPWVersion, response)
	}
	ocr := c.PhotoOCRConfig()
	t.Logf("viewer OCR configured=%t enabled=%t pixels=%d entries=%d copy_selected=%t", ocr.Configured, ocr.Enabled, ocr.MaxPixels, ocr.CacheEntries, ocr.CopySelected)
	img, chat := c.ImageLoadConfig(), c.ChatDisplayConfig()
	t.Logf("desktop features image_configured=%t window_ms=%d delay_ms=%d retries=%d profile_groups=%t friends_groups=%t", img.Configured, img.MaxServerProcessMS, img.NotReadyDelayMS, img.MaxRetries, chat.CommonGroupsProfile, chat.CommonGroupsFriendList)
	flags := c.PhoneSyncConfig()
	t.Logf("server sync flags: legacy_known=%t legacy_enabled=%t legacy_off=%t legacy_manual=%t legacy_first_login=%t v2_known=%t v2_enabled=%t v2_setting=%t v2_auto=%t",
		flags.LegacyEnabledSet, flags.LegacyEnabled, flags.LegacyOffFeature, flags.LegacyManualEnabled, flags.LegacyFirstLoginEnabled,
		flags.V2EnabledSet, flags.V2Enabled, flags.V2SettingEnabled, flags.V2AutoSyncEnabled)
	t.Logf("V2 manual wait confirm_ms=%d batch_ms=%d idle_ms=%d max_pause_ms=%d batch_size=%d conversation_batch=%d", flags.V2ManualConfirmMS, flags.V2ManualBatchMS, flags.V2ManualWakeMS, flags.V2PausedMS, flags.V2TransferBatchSize, flags.V2ConversationBatchSize)
	t.Logf("V2 manual ranges conversations=%d days=%d messages=%d days=%d", flags.V2ManualQuery.ConversationLimit, flags.V2ManualQuery.ConversationDays, flags.V2ManualQuery.MessagesPerConversation, flags.V2ManualQuery.MessageDays)
	for _, source := range []phoneSyncSource{phoneSyncBanner, phoneSyncFirstLogin, phoneSyncSettings, phoneSyncManual} {
		mode, err := configuredPhoneTransferMode(flags, source)
		t.Logf("source=%d selected_mode=%q available=%t", source, mode, err == nil)
	}
	after, err := os.Stat(cfg.SessionFile)
	if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("saved session changed during read-only probe")
	}
}

func TestLivePhoneSyncClientVersionComparisonReadOnly(t *testing.T) {
	if os.Getenv("LIVE_SYNC_CONFIG_PROBE") != "1" {
		t.Skip("opt-in read-only client feature comparison")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("cannot configure saved session")
	}
	base, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("cannot open saved session")
	}
	saved := base.Session()
	_ = base.Close()
	if saved.SelfID.IsEmpty() {
		t.Fatal("saved session unavailable")
	}
	// The 26.12.20 desktop renderer reports client_version=700. Use an
	// in-memory copy for the comparison; do not migrate the saved session here.
	cfg.SessionFile = ""
	for _, version := range []int{694, desktopAPIVersion} {
		cfg.DesktopVersion = version
		c, err := zalo.NewClient(cfg)
		if err != nil {
			t.Fatal("cannot create in-memory feature probe")
		}
		snapshot := saved
		snapshot.ZPWVersion = 694 // simulate reopening a pre-upgrade session
		snapshot.ChatDisplay.PhotoOCR = zalo.PhotoOCRConfig{}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		if err := c.Auth.LoginSession(ctx, snapshot); err != nil {
			cancel()
			_ = c.Close()
			t.Fatal("cannot restore in-memory feature probe")
		}
		response, requestErr := c.Auth.GetServerInfo(ctx)
		flags := c.PhoneSyncConfig()
		t.Logf("profile version=%d effective=%d viewer_ocr=%t", version, c.Session().ZPWVersion, c.PhotoOCRConfig().Enabled)
		logSyncFeaturePresence(t, "server-info", version, response)
		// Do not refresh login credentials or open another listener.
		cancel()
		_ = c.Close()
		if requestErr != nil {
			t.Fatalf("read-only feature comparison failed: version=%d category=%s", version, classifyAuthError(requestErr).Kind)
		}
		t.Logf("client_version=%d legacy_enabled=%t legacy_off=%t v2_enabled=%t v2_setting=%t", version, flags.LegacyEnabled, flags.LegacyOffFeature, flags.V2Enabled, flags.V2SettingEnabled)

		t.Logf("version=%d connect_ms=%d receive_ms=%d wake_ms=%d batch_size=%d", version, flags.V2ManualConfirmMS, flags.V2ManualBatchMS, flags.V2ManualWakeMS, flags.V2TransferBatchSize)
	}
}

func logSyncFeaturePresence(t *testing.T, stage string, version int, raw json.RawMessage) {
	t.Helper()
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return
	}
	if nested, ok := data["config"].(map[string]any); ok {
		data = nested
	}
	for _, location := range []string{"settings", "setttings"} {
		settings, _ := data[location].(map[string]any)
		features, _ := settings["features"].(map[string]any)
		message, _ := features["search_message"].(map[string]any)
		for _, section := range []string{"in_chat", "global", "bubble", "search_in_conv"} {
			flags, _ := message[section].(map[string]any)
			if section == "search_in_conv" {
				flags, _ = features[section].(map[string]any)
			}
			for _, key := range []string{"enable_matching_enhance", "enable_ux_enhance", "max_load_more", "max_init_load", "bonus_load_more", "max_kw_len", "max_preview_len", "bonus_preview_len", "max_preview_file_len", "btn_jump_minimode"} {
				if value, ok := flags[key].(float64); ok && value >= 0 && value <= 10000 {
					t.Logf("desktop switch %s.%s=%g", section, key, value)
				}
			}
		}
		for _, section := range []string{"out_app_notification", "date_picker_filter", "zocr"} {
			flags, _ := features[section].(map[string]any)
			for _, key := range []string{"is_enabled", "max_pixel_size", "max_session_cache_entries", "context_menu_copy_selected", "enable_v2", "enable_presets", "enable_improve_by_window_version", "min_sound_interval_per_user", "time_out_to_close_noti_window", "time_out_to_close_noti_other_platform"} {
				switch value := flags[key].(type) {
				case bool:
					t.Logf("desktop switch %s.%s=%t", section, key, value)
				case float64:
					if value >= 0 && value <= 600000 {
						t.Logf("desktop switch %s.%s=%g", section, key, value)
					}
				}
			}
		}
		v2, _ := features["sync_2_pc"].(map[string]any)
		for _, field := range []string{"sync_re_prepare_max_rounds", "sync_prepare_max_attempts", "sync_conv_list_batch_max_attempts", "sync_keep_batch_wait_across_idle", "batch_size", "conversations_batch_size", "max_number_of_concurrent_sync_items", "max_batch_fail", "full_resync_round", "promote_orphan_ranges"} {
			switch num := v2[field].(type) {
			case float64:
				if num >= 0 && num <= 10000 {
					t.Logf("sync setting %s=%g", field, num)
				}
			case bool:
				t.Logf("sync setting %s=%t", field, num)
			}
		}
		global, globalPresent := v2["enable"]
		setting, settingPresent := v2["enable_on_sync_source_setting"]
		globalBool, globalStrict := global.(bool)
		settingBool, settingStrict := setting.(bool)
		t.Logf("stage=%s version=%d location=%s global_present=%t global_type=%T global_strict=%t global_bool=%t setting_present=%t setting_type=%T setting_strict=%t setting_bool=%t", stage, version, location, globalPresent, global, globalStrict, globalBool, settingPresent, setting, settingStrict, settingBool)
	}
}
