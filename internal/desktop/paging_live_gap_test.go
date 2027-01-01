package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The archive snapshot precedes a burst of messages in the RAM journal.
// Both windows start with the same disk history and receive the same events.
func liveGapFixture(t *testing.T, delayed bool) (*network, *popoutChatWindow) {
	t.Helper()
	resetMultiWinTestState(t)
	saveMenusTestState(t)
	installMockPopoutFactory(t, 901)
	oldTimeline := timelineState
	t.Cleanup(func() { timelineState = oldTimeline })
	timelineState = timelineAnchorState{}
	a, err := openArchive(t.TempDir(), "7")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	const id = "u42"
	records := make([]record, 100)
	for i := range records {
		records[i] = record{id: id, msg: transferViewMessage(id, strconv.Itoa(i+1), int64(1000+i+1))}
	}
	if err = a.flush(records); err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	s.Describe(id, "Lịch sử", 0)
	s.SetSink(a)
	t.Cleanup(func() { s.SetSink(nil); s.Close() })
	n := &network{archive: a, current: id, hidden: knownHiddenState(), ctx: t.Context(), wg: &sync.WaitGroup{}, ready: make(chan syncResult, 8), drafts: map[model.ID]string{}}
	online, live, local = n, true, nil
	installGroups(s, 1)
	n.schedule(id)
	n.fetch()
	pc := openPopoutChat(id)
	if pc == nil {
		t.Fatal("cannot open child")
	}
	pc.sub.focused = false
	t.Cleanup(func() { n.wg.Wait(); closePopoutChat(pc) })
	n.wg.Wait()
	if !delayed {
		n.tick()
		tickPopoutChatWindows(time.Now(), nil)
		if len(groups.page) != inbox.MaxPage || len(pc.tl.page) != inbox.MaxPage || groups.page[0].ID != "100" || pc.tl.page[0].ID != "100" {
			t.Fatalf("missing archive fixture: %d, %d", len(groups.page), len(pc.tl.page))
		}
	}
	return n, pc
}

func liveGapBurst(t *testing.T, n *network, pc *popoutChatWindow, count int, delayed, ties bool) {
	t.Helper()
	for i := 101; i <= 100+count; i++ {
		ts := int64(1000 + i)
		if ties {
			ts = 1101
		}
		groups.store.Add(event.GroupMessage{GroupID: "u42", Message: model.Message{MsgID: model.ID(strconv.Itoa(i)), UIDFrom: "42", TimestampMS: ts, MsgType: model.MsgTypeText, Content: fmt.Sprintf("Tin %d", i)}})
		groups.refresh()
		if !delayed {
			tickPopoutChatWindows(time.Now(), nil)
		}
	}
	if err := n.archive.Flush(); err != nil {
		t.Fatal(err)
	}
	if delayed {
		n.tick()
		tickPopoutChatWindows(time.Now(), nil)
	}
}

func checkLiveGap(t *testing.T, window string, page []inbox.Message, newest int) {
	t.Helper()
	if len(page) < inbox.MaxPage || len(page) > historyWindow {
		t.Errorf("%s newest window length=%d", window, len(page))
		return
	}
	for i, m := range page {
		want := strconv.Itoa(newest - i)
		if m.ID != want {
			t.Errorf("%s skipped a message between RAM and archive at %d: got %s, want %s", window, i, m.ID, want)
			return
		}
	}
	if newest == 133 && page[len(page)-1].ID != "69" {
		t.Errorf("%s lost the already loaded page, oldest=%s", window, page[len(page)-1].ID)
	}
}

func TestPagingLiveGapPopoutReplyWhileReading(t *testing.T) {
	n, pc := liveGapFixture(t, true)
	// Delay only delivery to the child while new arrivals fill its live page.
	pending := pc.tl.archiveCh
	pc.tl.archiveCh = nil
	liveGapBurst(t, n, pc, 33, true, false)
	pc.tl.pageOffset, pc.tl.scrollPixels = 6, 17
	pc.tl.archiveCh = pending
	groups.store.Add(event.GroupMessage{GroupID: "u42", Message: model.Message{MsgID: "134", UIDFrom: "42", TimestampMS: 1134, MsgType: model.MsgTypeText, Content: "arrived after scrolling"}})
	groups.refresh()
	tickPopoutChatWindows(time.Now(), nil)
	if pc.tl.pageOffset != 6 || pc.tl.scrollPixels != 17 || pc.tl.page[6].ID != "127" {
		t.Fatal("late child result moved the reader")
	}
	checkLiveGap(t, "frozen child", pc.tl.page, 133)
	withChildChatContext(pc, func() { groups.latest() })
	checkLiveGap(t, "child back at bottom", pc.tl.page, 134)
}

func TestPagingLiveGapAfterRAMWrap(t *testing.T) {
	for _, mode := range []string{"partial", "entire", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			n, pc := liveGapFixture(t, false)
			groups.pageOffset, pc.tl.pageOffset = 4, 6
			liveGapBurst(t, n, pc, 33, false, false)
			// Make a different busy thread overwrite this chat's RAM entries,
			// while leaving the real target rows in the temporary archive.
			s := groups.store
			s.SetSink(nil)
			for i := 1; i <= 48; i++ {
				s.Add(event.GroupMessage{GroupID: "55", Message: model.Message{
					MsgID: model.ID(strconv.Itoa(i)), UIDFrom: "55", TimestampMS: int64(5000 + i), MsgType: model.MsgTypeText, Content: strings.Repeat("a", 60<<10),
				}})
			}
			s.SetSink(n.archive)
			page, _, err := s.Page(0, -1, inbox.MaxPage)
			if err != nil || len(page) != 0 {
				t.Fatalf("fixture did not wrap: %d %v", len(page), err)
			}
			newest := 133
			if mode != "entire" {
				newest++
				s.Add(event.GroupMessage{GroupID: "u42", Message: model.Message{MsgID: "134", UIDFrom: "42", TimestampMS: 1134, MsgType: model.MsgTypeText, Content: "new head"}})
				if err = n.archive.Flush(); err != nil {
					t.Fatal(err)
				}
			}
			groups.refresh()
			tickPopoutChatWindows(time.Now(), nil)
			if groups.page[groups.pageOffset].ID != "96" || pc.tl.page[pc.tl.pageOffset].ID != "94" {
				t.Fatal("overwrite moved the reader")
			}
			if mode == "reopen" {
				closePopoutChat(pc)
				pc = openPopoutChat("u42")
				if pc == nil {
					t.Fatal("cannot reopen")
				}
				defer closePopoutChat(pc)
				pc.sub.focused = false
				n.wg.Wait()
				tickPopoutChatWindows(time.Now(), nil)
				if len(pc.tl.page) != inbox.MaxPage+1 || pc.tl.page[1].ID != "133" {
					t.Fatalf("child failed to use archive fetched immediately below surviving row, length=%d", len(pc.tl.page))
				}
				return
			}
			groups.latest()
			withChildChatContext(pc, func() { groups.latest() })
			for range 3 {
				if !n.due.IsZero() {
					n.fetch()
				}
				n.wg.Wait()
				n.tick()
				tickPopoutChatWindows(time.Now(), nil)
			}
			for _, child := range []bool{false, true} {
				run := func(f func()) {
					if child {
						withChildChatContext(pc, f)
					} else {
						f()
					}
				}
				run(func() {
					if len(groups.page) == 0 || groups.page[0].ID != strconv.Itoa(newest) {
						t.Fatalf("child=%v latest head was not restored", child)
					}
					if len(groups.page) < inbox.MaxPage {
						groups.pageOffset = len(groups.page) - 1
						groups.scroll(1)
						if !groups.syncing {
							t.Fatalf("child=%v clipped RAM tail marked as the end of history", child)
						}
					}
				})
				if !child && !n.due.IsZero() {
					n.fetch()
				}
				n.wg.Wait()
				n.tick()
				tickPopoutChatWindows(time.Now(), nil)
				run(func() {
					if len(groups.page) < inbox.MaxPage {
						t.Fatalf("child=%v old rows unreachable", child)
					}
					for j, m := range groups.page {
						if m.ID != strconv.Itoa(newest-j) {
							t.Fatalf("child=%v gap at %d: got %s want %d", child, j, m.ID, newest-j)
						}
					}
				})
			}
		})
	}
}

func TestPagingLiveGapBothWindows(t *testing.T) {
	for _, mode := range []string{"latest", "reading", "late-reply", "same-timestamp"} {
		t.Run(mode, func(t *testing.T) {
			delay := mode == "late-reply"
			n, pc := liveGapFixture(t, delay)
			if mode == "reading" {
				groups.pageOffset, groups.scrollPixels = 5, 13
				pc.tl.pageOffset, pc.tl.scrollPixels = 7, 19
				groups.captureScrollAnchor()
				withChildChatContext(pc, func() { groups.captureScrollAnchor() })
			}
			liveGapBurst(t, n, pc, 33, delay, mode == "same-timestamp")
			if mode == "reading" {
				if groups.pageOffset != 5 || groups.scrollPixels != 13 || groups.page[5].ID != "95" || pc.tl.pageOffset != 7 || pc.tl.scrollPixels != 19 || pc.tl.page[7].ID != "93" {
					t.Fatal("incoming messages moved the reader")
				}
				groups.latest()
				withChildChatContext(pc, func() { groups.latest() })
			}
			checkLiveGap(t, "main", groups.page, 133)
			checkLiveGap(t, "popout", pc.tl.page, 133)
			if groups.rows[0].Unread != 33 || len(n.requests) != 0 {
				t.Fatalf("paging changed unread=%d or emitted a receipt", groups.rows[0].Unread)
			}
		})
	}
}

func TestPagingLiveGapBoundedAcrossArchiveEdges(t *testing.T) {
	n, pc := liveGapFixture(t, false)
	const burst = 197
	liveGapBurst(t, n, pc, burst, false, false)
	checkLiveGap(t, "main", groups.page, 100+burst)
	checkLiveGap(t, "popout", pc.tl.page, 100+burst)
	for _, child := range []bool{false, true} {
		run := func(f func()) {
			if child {
				withChildChatContext(pc, f)
			} else {
				f()
			}
		}
		next := 100 + burst
		for round := 0; round < 12 && next > 0; round++ {
			run(func() {
				if len(groups.page) > historyWindow {
					t.Fatalf("child=%v unbounded page %d", child, len(groups.page))
				}
				for _, m := range groups.page[groups.pageOffset:] {
					if m.ID != strconv.Itoa(next) {
						t.Fatalf("child=%v round=%d got %s, expected %d", child, round, m.ID, next)
					}
					next--
				}
				if next > 0 {
					groups.pageOffset = len(groups.page) - 1
					groups.scroll(1)
				}
			})
			if next == 0 {
				break
			}
			if !child {
				n.fetch()
			}
			n.wg.Wait()
			if child {
				tickPopoutChatWindows(time.Now(), nil)
			} else {
				n.tick()
			}
		}
		if next != 0 {
			t.Fatalf("child=%v unreachable history at %d", child, next)
		}
	}
}
