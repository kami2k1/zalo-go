package desktop

import (
	"github.com/kami2k1/zalo-api/model"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestIncomingTypingSettingSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetSettingsProfP5TestState(t)
	old, prev, oldLocal := online, groups, local
	defer func() { online, groups, local = old, prev, oldLocal }()
	initSDL(true)
	defer shutdown()
	W, H = 1200, 960
	a, err := openArchive(t.TempDir(), "101")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	n := &network{archive: a, current: "9001", activity: activityState{events: make(chan activityEvent, 12)}}
	online, local = n, nil
	groups = &groupView{personal: &organizer{}}
	o := personal()
	o.Sharing.DefaultsApplied = true
	o.Sharing.Typing = true
	loadSettingsModalPrefs()
	settingsUI.open = true
	settingsUI.tab = settingsTabMessages
	toggle := func() {
		settingsUI.hits = nil
		settingsUI.drawTabMessages(10, 10, 660, 0, 1800)
		for _, h := range settingsUI.hits {
			if h.id == "msg:t4" {
				h.act()
				return
			}
		}
		t.Fatal("missing typing toggle")
	}
	now := time.Now()
	send := func() {
		n.activity.events <- activityEvent{id: "u222", uid: "222", name: "A", kind: composing, action: "typing"}
		n.activity.events <- activityEvent{id: "9001", uid: "333", name: "B", kind: composing, action: "fsending", isGroup: true}
		n.activityTick(now)
	}
	check := func(want bool) {
		t.Helper()
		for _, id := range []model.ID{"u222", "9001"} {
			if text, _, _ := typingIndicatorForThread(id, now); (text != "") != want {
				t.Fatalf("typing for %s visible=%v want=%v", id, text != "", want)
			}
		}
	}
	send()
	check(true)
	toggle()
	if !o.Sharing.Typing {
		t.Fatal("display setting disabled outgoing typing")
	}
	check(false)
	loadSettingsModalPrefs()
	send()
	check(false)
	o.Sharing.Typing = false
	toggle()
	if o.Sharing.Typing {
		t.Fatal("display setting enabled outgoing typing")
	}
	check(false)
	send()
	check(true)
}
