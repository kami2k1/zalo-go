package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

func TestPhotoProcessingSettingsFollowAccount(t *testing.T) {
	testSocialState(t)
	now := time.Now().Truncate(time.Millisecond)
	m := processingPhotoMessage(now)
	pick := func(config zalo.ImageLoadConfig) {
		raw, err := json.Marshal(zalo.SessionSnapshot{Version: 1, SelfID: "1001", ImageLoad: config})
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "mock.json")
		if err = os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
		c, err := zalo.NewClient(zalo.Config{SessionFile: file})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		online = &network{c: c, ctx: t.Context()}
	}
	pick(zalo.ImageLoadConfig{Configured: true, MaxServerProcessMS: 15000, NotReadyDelayMS: 250, MaxRetries: 1})
	p := photoLoadPolicy()
	if !processingPhoto(m, now, p) || !photoProcessingDeadline(m.At, now, 1, p).Equal(now.Add(1250*time.Millisecond)) || !photoProcessingDeadline(m.At, now, 2, p).IsZero() {
		t.Fatal("per-user timing or cap ignored")
	}
	if processingPhoto(m, now.Add(time.Minute), p) {
		t.Fatal("old image became eligible")
	}
	pick(zalo.ImageLoadConfig{Configured: true})
	p = photoLoadPolicy()
	if processingPhoto(m, now, p) || !photoProcessingDeadline(m.At, now, 1, p).IsZero() {
		t.Fatal("explicit zero ignored")
	}
	pick(zalo.ImageLoadConfig{})
	if got := photoProcessingDeadline(m.At, now, 1, photoLoadPolicy()); !got.Equal(now.Add(9 * time.Second)) {
		t.Fatal("previous account's override leaked into legacy session")
	}
	if got := photoProcessingDeadline(m.At, now, 1000, zalo.ImageLoadConfig{Configured: true, MaxServerProcessMS: 86400000, MaxRetries: 1000}); !got.IsZero() {
		t.Fatal("backoff overflowed")
	}
}
