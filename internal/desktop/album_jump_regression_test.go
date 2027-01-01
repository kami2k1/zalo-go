package desktop

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

// Exercise the timeline itself. Drawing the standalone album grid cannot
// catch a view anchored on one of the grouped (non-rendered) message rows.
func albumJumpSDL(t *testing.T, count int) func() {
	t.Helper()
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	timelineTestReset(t)
	oldPreviews, oldFind := previews, findText
	t.Cleanup(func() { previews, findText = oldPreviews, oldFind })
	live, online, local, previews = false, nil, nil, nil
	W, H = 1080, 720
	initSDL(true)
	t.Cleanup(shutdown)
	focusMainSDLFixture(t)
	selected, live, infoOpen = 0, true, false
	people = []thread{{name: "Album", count: 4}}
	online = &network{ctx: t.Context(), current: "42", hidden: knownHiddenState()}
	groups = &groupView{rows: []inbox.Row{{ID: "42", Members: 4}}, noOlder: true, older: -1}
	for i := count; i > 0; i-- {
		m := syntheticAlbumPhoto(fmt.Sprint(i), "mixed", i-1, count, 720, 720, false, "từ khóa", i == 2, false)
		m.ThreadID = "42"
		m.At = 1700000000000 + int64(i)
		groups.page = append(groups.page, m)
	}
	return func() {
		t.Helper()
		frame++
		evict()
		fill(0, 0, W, H, theme.bg)
		clipPush(chatLeft(), top, split()-chatLeft(), H-composerHeight()-top)
		groups.drawChat(split(), H-composerHeight())
		clipPop()
		api.RenderPresent(renderer)
	}
}

func albumItemOnScreen(mid string) bool {
	for _, h := range hits {
		if h.m.ID == mid && min(h.y+h.h, H-composerHeight())-max(h.y, top) > 12 {
			return true
		}
	}
	return false
}

// Exercise the entire scrolling path, including grouping, card layout and hit
// testing. The pixels and hit targets must stay put on repeated repaints.
func TestPhotoAlbumTimelineRepaintSDL(t *testing.T) {
	draw := albumJumpSDL(t, 112)
	draw()
	visible := func() []string {
		var ids []string
		for _, h := range hits {
			if albumItemOnScreen(h.m.ID) {
				ids = append(ids, h.m.ID)
			}
		}
		return ids
	}
	first := visible()
	if len(first) < 2 {
		t.Fatal("expected several visible photos")
	}
	const rounds = 10
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	for range rounds {
		draw()
	}
	elapsed := time.Since(start)
	runtime.ReadMemStats(&after)
	t.Logf("photos=112 visible=%d per repaint: %v, %.2f MiB allocated", len(first), elapsed/rounds, float64(after.TotalAlloc-before.TotalAlloc)/(rounds*1024*1024))
	if !slices.Equal(first, visible()) {
		t.Fatal("stationary repaint changed visible photo IDs")
	}
	groups.scrollPixels += 260
	draw()
	if next := visible(); len(next) == 0 || slices.Equal(first, next) {
		t.Fatal("scroll did not expose the next rows of the album")
	}
	head := timelineState.albums.heads[0]
	if head == nil || head.layout == nil {
		t.Fatal("missing timeline album layout")
	}
	old := head.layout
	draw()
	if head != timelineState.albums.heads[0] || old != head.layout {
		t.Error("stationary chat rebuilt the same album")
	}
	W -= 210
	draw()
	if head.layout == old || head.layout.maxWidth >= old.maxWidth {
		t.Fatal("stale layout after changing the available width")
	}
	groups.page[1].Recall()
	draw()
	if _, ok := timelineState.albums.rows[groups.page[1].ID]; ok {
		t.Fatal("recalled item remained visible in the cached album")
	}
}

func TestTimelineAlbumExpiryWithoutNewMessage(t *testing.T) {
	page := make([]inbox.Message, 3)
	for i := range page {
		page[i] = syntheticAlbumPhoto(fmt.Sprint(i+1), "a", i, len(page), 200, 220, true, "", false, false)
	}
	page[1].Expires = 1234
	var cache timelineAlbumCache
	cache.prepare(page, 1233)
	if len(cache.rows) != 3 {
		t.Fatal("missing album before expiry")
	}
	cache.prepare(page, 1234)
	if len(cache.rows) != 0 || !cache.page[1].Expired || page[1].Expired {
		t.Fatal("expired content was reused or the underlying page was modified")
	}
	cache.prepare(page, 1235)
	if allocs := testing.AllocsPerRun(5, func() { cache.prepare(page, 1240) }); allocs > 0 {
		t.Fatalf("expired page was repeatedly decoded: %.0f allocations", allocs)
	}
}

func TestAlbumJumpPinnedSearchAndUnreadSDL(t *testing.T) {
	paint := albumJumpSDL(t, 3)
	groups.rows[0].LastID = "3"
	groups.rows[0].Unread = 3
	paint()
	jumpMessage(0, "42", "1", "")
	paint()
	if groups.highlightID != "1" || !albumItemOnScreen("1") || len(timelineBubbles) != 1 {
		t.Fatalf("pin missed child: highlight=%s offset=%d hits=%d bubbles=%d", groups.highlightID, groups.pageOffset, len(hits), len(timelineBubbles))
	}
	// A search jump to an older photo is not a return to the latest message.
	v, ok := online.focusedReadView()
	if !ok || v.latest {
		t.Fatal("jump to older album item incorrectly marked at latest")
	}
	for _, h := range hits {
		if v.showsUnreadHead(h) {
			t.Fatal("older tile jump exposed the unread head")
		}
	}
	findText = "tu khoa"
	for _, tc := range []struct {
		dir  int
		want string
	}{{-1, "2"}, {-1, "3"}, {1, "2"}, {1, "1"}} {
		online.searchHistory(findText, tc.dir)
		paint()
		if groups.highlightID != tc.want || !albumItemOnScreen(tc.want) || groups.page[groups.pageOffset].ID != tc.want {
			t.Fatalf("cannot continue through album: want=%s highlight=%s offset=%d", tc.want, groups.highlightID, groups.pageOffset)
		}
	}
}

func TestAlbumJumpTallTargetSDL(t *testing.T) {
	paint := albumJumpSDL(t, 48)
	paint()
	for _, mid := range []string{"1", "20", "39", "48"} {
		jumpMessage(0, "42", mid, "")
		paint()
		if !albumItemOnScreen(mid) || groups.highlightID != mid {
			t.Fatalf("target %s not visible: offset=%d scroll=%d hits=%d", mid, groups.pageOffset, groups.scrollPixels, len(hits))
		}
		y := groups.scrollPixels
		paint()
		if y != groups.scrollPixels || !albumItemOnScreen(mid) {
			t.Fatal("album jump moved between frames")
		}
	}
}

func TestAlbumJumpScrollAcrossRowsSDL(t *testing.T) {
	paint := albumJumpSDL(t, 10)
	groups.page = append([]inbox.Message{{ID: "new", Plain: true, Text: "Mới"}}, groups.page...)
	for i := 0; i < 32; i++ {
		groups.page = append(groups.page, inbox.Message{ID: fmt.Sprint(100 + i), Plain: true, Text: "Khác"})
	}
	paint()
	for _, dir := range []int{1, -1} {
		crossed := false
		for range 100 {
			groups.scrollWheel(dir)
			paint()
			if len(timelineBubbles) == 0 {
				t.Fatal("blank viewport while crossing album")
			}
			if groups.pageOffset > 1 && groups.pageOffset < 11 {
				t.Fatalf("scroll landed on a skipped row at %d", groups.pageOffset)
			}
			if dir > 0 && groups.pageOffset >= 11 || dir < 0 && groups.atLatest() {
				crossed = true
				break
			}
		}
		if !crossed {
			t.Fatalf("cannot cross album, direction=%d offset=%d", dir, groups.pageOffset)
		}
	}
}

func TestAlbumJumpLateResultCannotReplaceOtherChat(t *testing.T) {
	for _, mode := range []string{"left", "removed", "fallback", "view", "pin-left", "pin-ok", "archive-ok"} {
		t.Run(mode, func(t *testing.T) {
			resetUITestState(t)
			testSocialState(t)
			timelineTestReset(t)
			a, err := openArchive(t.TempDir(), "100")
			if err != nil {
				t.Fatal(err)
			}
			defer a.close()
			c, _, _ := newGroupAdminMockClient(t, "100", func(r recordedRequest) (int, string) {
				t.Errorf("unexpected API: %s", r.Path)
				return 500, "{}"
			})
			online = &network{c: c, archive: a, ctx: t.Context(), wg: &sync.WaitGroup{}, current: "41", hidden: knownHiddenState()}
			live, local, selected = true, nil, 0
			people = []thread{{name: "A"}, {name: "B"}}
			groups = &groupView{rows: []inbox.Row{{ID: "41"}, {ID: "42"}}, page: []inbox.Message{{ID: "901", ThreadID: "41", Text: "A"}}}
			if mode != "fallback" {
				m := syntheticAlbumPhoto("770", "jump", 1, 2, 500, 500, true, "", false, false)
				m.ThreadID = "42"
				a.Put("42", m)
				if err := a.Flush(); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "pin-left" || mode == "pin-ok" {
				online.archive = nil
				online.c, _ = newBoardTestClient(t, "100", func(method, path string, params map[string]any) (int, string) {
					if path != "/api/cm/rgetv2" {
						t.Errorf("unexpected mock route %s", path)
						return 500, "{}"
					}
					return 200, `{"error_code":0,"data":{"groupId":"42","groupMsgs":[{"msgId":"770","globalMsgId":"9001","idTo":"g42","uidFrom":"888","ts":2000,"msgType":"webchat","content":"Pin B"}]}}`
				})
				jumpBoardMessage(1, "42", "9001", "B")
			} else {
				jumpMessage(1, "42", "770", "B")
			}
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatal("archive lookup not started")
			}
			online.wg.Wait()
			switch mode {
			case "archive-ok", "pin-ok":
				if !d.poll() || selected != 1 || len(groups.page) != 1 || groups.page[0].ID != "770" || groups.highlightID != "770" || !groups.detached {
					t.Fatalf("valid jump failed: selected=%d highlighted=%s status=%s", selected, groups.highlightID, d.status)
				}
				return
			case "removed":
				groups.rows[1].Removed = true
			case "view":
				other := *groups
				groups = &other
			default:
				groups.rows[1].Left = true
			}
			if !d.poll() {
				t.Fatal("archive lookup did not finish")
			}
			if selected != 0 || len(groups.page) != 1 || groups.page[0].ID != "901" || groups.highlightID != "" || modalTitle != "" {
				t.Fatalf("stale archive result escaped to active chat: selected=%d mid=%s modal=%t", selected, groups.highlightID, modalTitle != "")
			}
			if d.status != "Hội thoại đã thay đổi" {
				t.Fatalf("missing stale result status: %q", d.status)
			}
		})
	}
}
