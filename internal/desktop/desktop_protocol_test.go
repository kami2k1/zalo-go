package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
)

func TestDesktopProtocolNewAndResumedClients(t *testing.T) {
	cfg, err := clientConfig(false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DesktopVersion != 700 {
		t.Fatal("wrong installed desktop version")
	}
	for _, restore := range []bool{false, true} {
		var before []byte
		if restore {
			cfg.SessionFile = filepath.Join(t.TempDir(), "old.json")
			before, err = json.Marshal(zalo.SessionSnapshot{Version: 1, ZPWVersion: 694, ZPWType: 30, LoginType: 24, SelfID: "7201", IMEI: "test-machine"})
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(cfg.SessionFile, before, 0600); err != nil {
				t.Fatal(err)
			}
		}
		c, err := zalo.NewClient(cfg)
		if err != nil {
			t.Fatal(err)
		}
		snap := c.Session()
		c.Close()
		want := map[string]int{"windows": 24, "linux": 25, "darwin": 23}[runtime.GOOS]
		if snap.ZPWVersion != desktopAPIVersion || want != 0 && (snap.LoginType != want || snap.ZPWType != want) {
			t.Fatal("stale protocol metadata on startup")
		}
		if restore {
			after, err := os.ReadFile(cfg.SessionFile)
			if err != nil || string(after) != string(before) || snap.IMEI != "test-machine" || snap.SelfID != "7201" {
				t.Fatal("loading a session must not replace its identity or write it")
			}
		}
	}
}
