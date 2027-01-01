//go:build windows

package desktop

import (
	"os"
	"testing"

	"github.com/moutend/go-wca/pkg/wca"
)

func TestWindowsLoopbackFormatOnly(t *testing.T) {
	if os.Getenv("TEST_LOOPBACK_FORMAT") != "1" {
		t.Skip("opt-in device initialization without recording")
	}
	if err := withLoopbackClient(func(*wca.IAudioClient, *wca.IAudioCaptureClient) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
