package desktop

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestTimelineWheelTopAndLiveArrivalSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL")
	}
	for _, id := range []model.ID{"51", "u777"} {
		for _, count := range []int{3, historyWindow + 38} {
			t.Run(fmt.Sprintf("%s-%d", id, count), func(t *testing.T) {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				testSocialState(t)
				timelineTestReset(t)
				W, H = 1100, 800
				initSDL(true)
				defer shutdown()
				focusMainSDLFixture(t)
				a, err := openArchive(t.TempDir(), "100")
				if err != nil {
					t.Fatal(err)
				}
				defer a.close()
				s := inbox.NewPrivate()
				defer s.Close()
				s.SetSink(a)
				docs := id == "u777"
				if docs {
					a.SetCloudThread(id)
					s.SetSendToMeID("777")
					s.Describe(id, "My Documents", 0)
				} else {
					s.Describe(id, "Nhóm đang thử cuộn", 4)
				}
				at := int64(1700000000000)
				for i := 1; i <= count; i++ {
					k := strconv.Itoa(i)
					a.Put(id, inbox.Message{ID: k, UID: "12", Sender: "Lan", Self: docs, At: at + int64(i), Text: "Tin thử " + k, Plain: true})
				}
				if err := a.Flush(); err != nil {
					t.Fatal(err)
				}
				live, infoOpen = true, false
				installGroups(s, 1)
				ctx, cancel := context.WithCancel(t.Context())
				var wg sync.WaitGroup
				n := &network{ctx: ctx, archive: a, wg: &wg, ready: make(chan syncResult, 4), hidden: knownHiddenState(), current: id}
				n.directory.broken, n.saver.blocked = true, true
				online = n
				defer func() { cancel(); wg.Wait() }()
				groups.history, err = a.page(t.Context(), id, inbox.Message{})
				if err != nil {
					t.Fatal(err)
				}
				groups.read(-1)
				pump := func() {
					t.Helper()
					if !groups.syncing {
						return
					}
					n.due = time.Now().Add(-time.Second)
					waitUntil(t, 4*time.Second, func() bool { n.tick(); return !groups.syncing }, "archive page never arrived")
				}
				bottom := H - composerHeight()
				wheel := func(d int) {
					t.Helper()
					ev := makeMultiWinEvent(0x403, mainWindowID())
					binary.LittleEndian.PutUint32(ev[20:], uint32(d))
					x, y, dirty := (chatLeft()+split())/2, (top+bottom)/2, false
					if ok, _ := handleLoopEvent(&ev, &x, &y, &dirty); !ok || !dirty {
						t.Fatal("wheel ignored")
					}
				}
				paint := func(label string) int {
					fill(0, 0, W, H, theme.bg)
					fill(chatLeft(), top, split()-chatLeft(), bottom-top, theme.chat)
					clipPush(chatLeft(), top, split()-chatLeft(), bottom-top)
					groups.drawChat(split(), bottom)
					clipPop()
					if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" && label != "" {
						snap(filepath.Join(dir, fmt.Sprintf("wheel-%s-%d-%s.png", id, count, label)))
					}
					visible := 0
					for _, b := range timelineBubbles {
						if min(bottom, b.y+b.h)-max(top, b.y) >= 12 {
							visible++
						}
					}
					return visible
				}
				if n := paint("before"); n < 3 {
					t.Fatalf("bad initial frame: visible=%d", n)
				}
				worst := 99
				for i := 0; i < 2*count+32; i++ {
					wheel(3)
					worst = min(worst, paint(""))
					pump()
					worst = min(worst, paint(""))
					if groups.noOlder && i >= 3 {
						if _, ok := timelineFindBubble("1"); ok {
							break
						}
					}
				}
				for range 5 {
					wheel(3)
					pump()
					paint("")
				}
				visible := paint("top")
				if !groups.noOlder || visible < 3 || worst < 3 {
					t.Errorf("scrolled beyond history: oldest=%v offset=%d pixels=%d page=%d visible=%d worst=%d", groups.noOlder, groups.pageOffset, groups.scrollPixels, len(groups.page), visible, worst)
				}
				if _, ok := timelineFindBubble("1"); !ok {
					t.Error("oldest message was not rendered")
				}
				groups.scroll(3)
				pump()
				if paint("") < 3 {
					t.Error("Page Up exposed a blank viewport")
				}
				anchor := groups.page[groups.pageOffset].ID
				next := model.ID(strconv.Itoa(count + 1))
				s.Add(event.GroupMessage{GroupID: id, IsSelf: docs, Message: model.Message{MsgID: next, UIDFrom: "12", IDTo: id, MsgType: model.MsgTypeText, Content: "Tin mới vừa đến", TimestampMS: at + int64(count+1)}})
				if err := a.Flush(); err != nil {
					t.Fatal(err)
				}
				groups.refresh()
				paint("arrival")
				if count == 3 {
					if _, ok := timelineFindBubble(next.String()); !ok || !groups.atLatest() {
						t.Error("a short conversation hid the incoming message until reopened")
					}
					// SDL can drain multiple wheel events before its next paint.
					wheel(-3)
					wheel(3)
					wheel(3)
					pump()
					if paint("burst") != 4 || !groups.atLatest() {
						t.Error("a wheel direction change between paints hid a fitting conversation")
					}
				} else {
					if groups.page[groups.pageOffset].ID != anchor {
						t.Error("incoming message moved the reading anchor")
					}
					for i := 0; i < 2*count+32 && !groups.atLatest(); i++ {
						wheel(-3)
						pump()
						paint("")
					}
					if _, ok := timelineFindBubble(next.String()); !ok || !groups.atLatest() {
						t.Error("missing newest message after returning from a detached window")
					}
				}
			})
		}
	}
}
