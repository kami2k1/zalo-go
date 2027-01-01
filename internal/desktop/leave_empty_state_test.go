package desktop

import (
	"os"
	"runtime"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestEmptyConversationRefreshAfterDeparture(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL renderer")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	testSocialState(t)
	online = &network{hidden: knownHiddenState(), current: "11"}
	s := leaveReviewStore(t, "11", "22")
	online.hidden.snapshot.Threads[model.ID("22")] = true
	installGroups(s, 2)
	markLeft("11")
	if selected != -1 {
		t.Fatal("expected detached conversation")
	}
	// A later unrelated profile/event update invalidates the cached revision.
	s.Describe("22", "Tên mới sau khi rời", 3)
	groups.refresh()
	scene()
	if selected != -1 || online.current != "" {
		t.Fatal("background update reopened a departed/hidden chat")
	}
}
