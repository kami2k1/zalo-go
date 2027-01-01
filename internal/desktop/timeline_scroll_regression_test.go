package desktop

import (
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func scrollReflowImage(id string, w, h int) inbox.Message {
	m := syntheticAlbumPhoto(id, "", 0, 0, w, h, false, "", false, false)
	m.ThreadID = "77"
	m.At = 1700000000000
	return m
}

func TestTimelineReflowKeepsPartialAnchorSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("SDL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	timelineTestReset(t)
	resetUITestState(t)
	cache := photoTestCache(t)
	cache.uploadFn = nil
	online, local, live, infoOpen = nil, nil, false, false
	W, H = 1200, 800
	initSDL(true)
	defer shutdown()
	selected = 0
	people = []thread{{name: "Wheel"}}
	groups = &groupView{rows: []inbox.Row{{ID: "77"}}}
	bottom := H - composerH
	check := func(kind string) {
		t.Logf("scenario=%s", kind)
		W = 1200
		timelineState = timelineAnchorState{}
		g := groups
		g.page = []inbox.Message{scrollReflowImage("801", 600, 1200)}
		if kind == "delayed-native" {
			g.page[0] = scrollReflowImage("801", 0, 0)
			c := g.page[0].Card()
			cache.uploadImage(cache.key(c.Thumbnail), image.NewNRGBA(image.Rect(0, 0, 270, 540)))
		}
		for i := 0; i < 35; i++ {
			g.page = append(g.page, inbox.Message{ID: fmt.Sprint(800 - i), UID: "13", At: 1699999900000 - int64(i), Text: "Earlier test sentinel", ThreadID: "77", Plain: true})
		}
		g.pageOffset, g.scrollPixels = 0, 0
		g.drawChat(split(), bottom)
		h0 := g.timelineScrollExtent(0)
		g.scrollWheelPixels(h0 - 32)
		g.drawChat(split(), bottom)
		b0, ok := timelineFindBubble("801")
		if !ok || b0.y >= bottom {
			t.Fatalf("invalid old height %d pixels=%d bubble=%v", h0, g.scrollPixels, b0)
		}
		switch kind {
		case "delayed-native":
			c := g.page[0].Card()
			cache.uploadImage(cache.key(c.URL), image.NewNRGBA(image.Rect(0, 0, 1240, 180)))
		case "same-width":
			g.page[0] = scrollReflowImage("801", 1240, 180)
		case "width-change":
			g.page[0] = scrollReflowImage("801", 1240, 180)
			W = 1120
		case "recall":
			g.page[0].Recall()
		case "shorter-text":
			g.page[0] = inbox.Message{ID: "801", UID: "13", At: 1700000000000, Text: "edited or superseded", ThreadID: "77", Plain: true}
		}
		g.drawChat(split(), bottom)
		b1, ok := timelineFindBubble("801")
		h1 := g.timelineScrollExtent(0)
		t.Logf("before h=%d y=%d after h=%d y=%d px=%d bottom=%d anchor=%s", h0, b0.y, h1, b1.y, g.scrollPixels, bottom, timelineState.anchorID)
		if !ok || b1.y != b0.y || b1.y >= bottom || g.scrollPixels >= h1 {
			t.Errorf("%s: anchor vanished after reflow", kind)
		}
		g.scrollWheelPixels(1)
		g.drawChat(split(), bottom)
		if g.pageOffset > 1 {
			t.Errorf("%s: one extra pixel skipped %d rows", kind, g.pageOffset)
		}
	}
	for _, kind := range []string{"same-width", "width-change", "recall", "shorter-text", "delayed-native"} {
		check(kind)
	}
	pc := &popoutChatWindow{slot: 0, threadID: "77", sub: &sdlSubWindow{kind: subWinChat, w: W, h: H, dpiScale: 1}}
	withChildChatContext(pc, func() {
		check("same-width")
		check("recall")
	})
}

func scrollIncomingMessage(id string, thread model.ID, at int64) event.GroupMessage {
	return event.GroupMessage{GroupID: thread, Message: model.Message{MsgID: model.ID(id), UIDFrom: "42", TimestampMS: at, MsgType: model.MsgTypeText, Content: "Test " + id}}
}

func TestTimelineIncomingThenFilterReorderSDL(t *testing.T) {
	testSocialState(t)
	draw := albumJumpSDL(t, 0)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Reading", 4)
	s.Describe("43", "Other", 4)
	for i := 1; i <= 25; i++ {
		s.Add(scrollIncomingMessage(strconv.Itoa(100+i), "42", int64(1000+i)))
	}
	installGroups(s, 2)
	draw()
	groups.scrollWheelPixels(12)
	draw()
	if groups.scrollPixels != 12 || groups.page[0].ID != "125" {
		t.Fatal("fixture did not land 12px above the newest row")
	}
	s.Add(scrollIncomingMessage("126", "42", 1126))
	groups.refresh()
	if !groups.atLatest() || groups.page[0].ID != "126" || online.readPresentedChat() {
		t.Fatal("did not follow the new row, or acknowledged it on the old frame")
	}
	draw()
	if !albumItemOnScreen("126") {
		t.Fatal("new row missing from presented frame")
	}
	groups.scrollWheelPixels(184)
	draw()
	id, px := groups.page[groups.pageOffset].ID, groups.scrollPixels
	before, ok := timelineFindBubble(id)
	if !ok || groups.atLatest() {
		t.Fatal("fixture lost history anchor")
	}
	query = "Other"
	s.Add(scrollIncomingMessage("601", "43", 1601))
	groups.refresh()
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "43" {
		t.Fatal("fixture did not filter the selected chat")
	}
	s.Add(scrollIncomingMessage("127", "42", 1727))
	groups.refresh()
	query = ""
	if len(groups.visible()) != 2 || groups.rows[groups.visible()[0]].ID != "42" {
		t.Fatal("fixture did not restore the reordered list")
	}
	draw()
	after, ok := timelineFindBubble(id)
	if !ok || before.y != after.y || groups.activeThreadID() != "42" || groups.page[groups.pageOffset].ID != id || groups.scrollPixels != px {
		t.Fatal("filter or arrival changed the open chat or moved its history")
	}
	groups.scrollWheelPixels(-2000)
	draw()
	if !groups.atLatest() || !albumItemOnScreen("127") || !albumItemOnScreen("126") {
		t.Fatal("returning to the bottom hid new messages until reopening")
	}
}

func TestScrolledDeletionAndArrivalInBothWindows(t *testing.T) {
	pc := captionFixture(t)
	st := groups.store
	for i := 1; i <= 22; i++ {
		st.Add(scrollIncomingMessage(strconv.Itoa(100+i), "u2", int64(1000+i)))
	}
	groups.refresh()
	choose(pc.slot)
	tickPopoutChatWindows(time.Now(), nil)
	if len(groups.page) != 22 || len(pc.tl.page) != 22 {
		t.Fatalf("initial windows %d %d", len(groups.page), len(pc.tl.page))
	}
	for _, child := range []bool{false, true} {
		do := func() {
			groups.pageOffset, groups.scrollPixels = 4, 19
			groups.captureScrollAnchor()
		}
		if child {
			withChildChatContext(pc, do)
		} else {
			do()
		}
	}
	st.Add(scrollIncomingMessage("123", "u2", 1123))
	groups.refresh()
	tickPopoutChatWindows(time.Now(), nil)
	if groups.page[groups.pageOffset].ID != "118" || pc.tl.page[pc.tl.pageOffset].ID != "118" {
		t.Fatal("new message changed anchor")
	}
	st.DeleteForMe("u2", "120")
	groups.refresh()
	tickPopoutChatWindows(time.Now(), nil)
	for _, child := range []bool{false, true} {
		do := func() {
			groups.reconcileScrollAnchor()
			for _, m := range groups.page {
				if m.ID == "120" {
					t.Errorf("child=%v private deletion left a message in frozen page (deleted=%t, recalled=%t)", child, m.DeletedForMe, m.Recalled)
				}
			}
			if groups.page[groups.pageOffset].ID != "118" {
				t.Errorf("child=%v unexpected anchor %s", child, groups.page[groups.pageOffset].ID)
			}
			groups.scrollWheelPixels(-2000)
			if len(groups.page) == 0 || groups.page[0].ID != "123" || !groups.atLatest() {
				t.Errorf("child=%v latest not restored", child)
			}
		}
		if child {
			withChildChatContext(pc, do)
		} else {
			do()
		}
	}
}

func TestChatWheelPrecisionAndBurstIsolation(t *testing.T) {
	pc := captionFixture(t)
	oldWheel := mainWheel
	t.Cleanup(func() { mainWheel = oldWheel })
	for i := 0; i < 23; i++ {
		groups.page = append(groups.page, inbox.Message{ID: fmt.Sprint(200 - i), Text: "sample", Plain: true, ThreadID: "u1"})
		pc.tl.page = append(pc.tl.page, inbox.Message{ID: fmt.Sprint(600 - i), Text: "sample", Plain: true, ThreadID: "u2"})
	}
	groups.pageOffset = 5
	pc.tl.pageOffset = 5
	groups.captureScrollAnchor()
	withChildChatContext(pc, func() { groups.captureScrollAnchor() })
	mainWheel = wheelMotion{}
	pc.sub.w, pc.sub.h = 1050, 720
	x, y := chatLeft()+70, 300
	run := func(child bool, whole int, p float32, flipped bool) {
		id, mx, my := mainWindowID(), logicalToWindowPx(x), logicalToWindowPx(y)
		if child {
			id, mx, my = pc.sub.windowID, 240, 330
		}
		e := preciseWheelEvent(id, mx, my, whole, p, flipped)
		captionEvent(t, e)
	}
	for _, child := range []bool{true, false} {
		run(child, 1, .25, false)
		run(child, 1, .25, false)
		run(child, 1, .25, true)
		main, sub := groups.scrollPixels, pc.tl.scrollPixels
		if child && (main != 0 || sub != 12) || !child && (main != 12 || sub != 12) {
			t.Errorf("child=%v quarter + quarter - quarter: main=%d sub=%d", child, main, sub)
		}
	}
	for _, v := range []float32{0, float32(math.NaN()), float32(math.Inf(1))} {
		var w wheelMotion
		e := preciseWheelEvent(0, 10, 30, 120, v, false)
		_, _, ticks, pixels := w.read(&e, nil, 0, 0)
		if pixels != 3*timelineWheelPixels || ticks != 3 {
			t.Errorf("bad burst guard ticks=%d pixels=%d", ticks, pixels)
		}
	}
}

func TestTimelineIncomingFollowBothWindows(t *testing.T) {
	for _, kind := range []string{"partial", "short-row", "exact", "past", "search", "highlight", "detached", "unknown", "stale-width", "missing-head", "target", "independent", "disabled", "configured-equal", "configured-near", "configured-large"} {
		t.Run(kind, func(t *testing.T) {
			timelineTestReset(t)
			pc := captionFixture(t)
			st := groups.store
			for i := 1; i <= 22; i++ {
				st.Add(scrollIncomingMessage(strconv.Itoa(100+i), "u2", int64(1000+i)))
			}
			groups.refresh()
			choose(pc.slot)
			tickPopoutChatWindows(time.Now(), nil)
			st.Select(-1)
			online, live = &network{hidden: knownHiddenState(), current: "u2", ctx: t.Context()}, true
			if threshold, ok := map[string]int{"disabled": 0, "configured-equal": 12, "configured-near": 13, "configured-large": 125}[kind]; ok {
				online.c = testChatDisplayClient(t, zalo.ChatDisplayConfig{AutoScrollConfigured: true, AutoScrollPixels: threshold}, nil)
			}
			oldSearch, oldHit := searchInChat, hits
			defer func() { searchInChat, hits = oldSearch, oldHit }()
			searchInChat = false
			pc.sub.focused = false
			for _, child := range []bool{false, true} {
				setup := func() {
					groups.scrollPixels = 12
					timelineState.measuredWidth = split() - chatPaneLeftEdge()
					timelineState.measuredThread = "u2"
					timelineState.viewportHeight = 500
					timelineState.measured = map[string]int{"122": 59, "121": 69}
					switch kind {
					case "short-row":
						groups.pageOffset, groups.scrollPixels = 1, 40
					case "exact":
						groups.pageOffset, groups.scrollPixels = 1, 41
					case "past", "configured-large":
						groups.scrollPixels = 101
					case "search":
						searchInChat = true
					case "highlight":
						groups.highlightID = "121"
						groups.highlightUntil = time.Now().Add(time.Hour)
					case "detached":
						groups.detached = true
					case "unknown":
						timelineState.measured = nil
					case "stale-width":
						timelineState.measuredWidth -= 100
					case "missing-head":
						delete(timelineState.measured, "122")
					case "target":
						timelineState.jumpTile = "121"
					case "independent":
						if child {
							groups.scrollPixels = 130
						}
					}
					groups.captureScrollAnchor()
				}
				if child {
					withChildChatContext(pc, setup)
				} else {
					setup()
				}
			}
			hits = []messageHit{{m: groups.page[0], y: top + 100, w: 50, h: 20}}
			st.Add(scrollIncomingMessage("123", "u2", 1123))
			groups.refresh()
			tickPopoutChatWindows(time.Now(), nil)
			follow := kind == "partial" || kind == "short-row" || kind == "independent" || kind == "configured-near" || kind == "configured-large"
			wantChild := follow && kind != "independent"
			if groups.atLatest() != follow || (groups.page[0].ID == "123") != follow || pc.atLatest() != wantChild || (pc.tl.page[0].ID == "123") != wantChild {
				t.Errorf("expected follow main=%v child=%v, got offsets %d:%d %d:%d heads %s and %s", follow, wantChild, groups.pageOffset, groups.scrollPixels, pc.tl.pageOffset, pc.tl.scrollPixels, groups.page[0].ID, pc.tl.page[0].ID)
			}
			if groups.rows[pc.slot].Unread == 0 || online.readPresentedChat() {
				t.Fatal("new head acknowledged before its bubble was painted")
			}
		})
	}
}
