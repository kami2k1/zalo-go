package desktop

import (
	"os"
	"runtime"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Restoring a saved chat is passive. Closing a search overlay must not
// turn the very click that dismissed it into a click on the bubble below.
func TestInChatRestoredReadAfterDismissSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	testSocialState(t)
	oldSearch, oldPanel, oldText, oldPre, oldInfo := searchInChat, inChatPanel, findText, findPreedit, wasInfoOpenBeforeSearch
	inChatPanel = inChatPanelState{}
	defer func() {
		inChatPanel.reset()
		searchInChat, inChatPanel, findText, findPreedit, wasInfoOpenBeforeSearch = oldSearch, oldPanel, oldText, oldPre, oldInfo
	}()
	initSDL(true)
	defer shutdown()
	windowFocused, windowHidden, windowMinimized = true, false, false
	paint := func() { scene(); api.RenderPresent(renderer) }
	for j, width := range []int{1280, 1000} {
		W, H = width, 720
		s := inbox.NewPrivate()
		defer s.Close()
		s.Describe("51", "Fixture", 3)
		n := &network{ctx: t.Context(), restore: "51", hidden: knownHiddenState(), drafts: map[model.ID]string{}}
		n.sharing.enabled.Store(true)
		online, live = n, true
		installGroups(s, 1)
		groups.personal = &organizer{Sharing: shareActivity{DefaultsApplied: true, Seen: true}}
		restoreChatSelection(0)
		startFind()
		s.Add(unreadFixture("51", 501+j))
		groups.refresh()
		paint()
		g := inChatPanel.controls
		if !searchInChat || !g.modern || g.mini != (width < 1190) {
			t.Fatalf("width=%d unexpected panel geometry: %+v", W, g)
		}
		if n.readPresentedChat() || s.Stats().Unread != 1 || len(n.sharing.pending) != 0 {
			t.Fatalf("width=%d active search acknowledged chat", W)
		}
		x, y := g.close.cx(), g.close.cy()
		if g.mini {
			x, y = chatLeft()+25, top+130
		}
		if !clickOpts(x, y, 1, false) || searchInChat {
			t.Fatalf("width=%d failed to dismiss search at %d,%d", W, x, y)
		}
		paint()
		if n.passiveRestore != "51" || n.readPresentedChat() || s.Stats().Unread != 1 || len(n.sharing.pending) != 0 {
			t.Fatalf("width=%d dismiss acknowledged a restored chat", W)
		}
		if len(hits) == 0 {
			t.Fatal("missing exposed unread head")
		}
		acknowledgeRestoredChatAt(chatLeft()+30, top+networkBannerHeight()+100)
		if !n.readPresentedChat() || s.Stats().Unread != 0 || len(n.sharing.pending) != 1 {
			t.Fatalf("width=%d exposed chat did not acknowledge once after interaction", W)
		}
	}
}
