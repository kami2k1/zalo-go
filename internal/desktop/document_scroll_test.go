package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Exercise the real wheel and archive boundary logic in both directions.
// Loading the SQLite pages independently misses blank or skipped viewports.
func TestDocumentWheelAcrossArchiveWindowsSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("hidden SDL")
	}
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	const id model.ID = "u777"
	a.SetCloudThread(id)
	for i := 1; i <= historyWindow+2*inbox.MaxPage+3; i++ {
		key := strconv.Itoa(i)
		a.Put(id, inbox.Message{
			ID: key, ClientID: key, UID: "100", Self: true, Plain: true,
			Text: strings.Repeat("Dòng thử "+key+" ", 1+i%28),
			At:   1700000000000 + int64(i/5),
		})
	}
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	checkDocumentWheelSDL(t, a, id, false)
	t.Run("after-phone-import", func(t *testing.T) {
		checkDocumentWheelFromSnapshotSDL(t, a, id, false, true)
	})
}

// This helper can also run against the opt-in, read-only account probe.
// Do not start a listener, send receipts, fetch media, or print identifiers.
func checkDocumentWheelSDL(t *testing.T, a *archive, id model.ID, visible bool) {
	t.Helper()
	checkDocumentWheelFromSnapshotSDL(t, a, id, visible, false)
}

func checkDocumentWheelFromSnapshotSDL(t *testing.T, a *archive, id model.ID, visible, staleHead bool) {
	t.Helper()
	var expected []string
	var candidates []inbox.Message
	var edge inbox.Message
	for {
		page, e := a.page(t.Context(), id, edge)
		if e != nil {
			t.Fatal("could not read reference page")
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			expected = append(expected, m.ID)
			if m.Details().Type.IsHistoryControl() || m.DeletedForMe {
				t.Fatal("control instruction or hidden row in document view")
			}
			if a.isCloudThread(id) && m.Self && m.Extra != "" && m.ClientID != "" {
				candidates = append(candidates, m)
			}
		}
		edge = page[len(page)-1]
	}
	aliases := documentViewAliases(candidates, id, a.owner)
	// A missing ID is allowed only when it is a provisional attachment
	// with an unambiguous server copy. The server ID itself must be painted
	// in each direction. Never subtract an expected count in advance.
	for alias, canonical := range aliases {
		if alias == canonical || canonical == "" {
			t.Fatal("invalid document alias")
		}
	}
	if len(expected) == 0 {
		t.Fatal("no visible documents")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	timelineTestReset(t)
	online, local, live = nil, nil, false
	W, H = 1100, 800
	initSDL(!visible)
	defer shutdown()
	focusMainSDLFixture(t)
	if visible {
		api.SetWindowTitle(win, "Zalo Go · Kiểm tra cuộn My Documents (chỉ đọc)")
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe(id, "My Documents", 0)
	installGroups(s, 1)
	live, infoOpen = true, false
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	oldGIF := gifAnims
	gifAnims = newGIFCache(gifCacheConfig{fetchFn: func(context.Context, string) ([]byte, bool, error) {
		return nil, true, errors.New("offline test")
	}})
	defer func() {
		cancel()
		gifAnims.stop()
		wg.Wait()
		gifAnims.destroyAll()
		gifAnims = oldGIF
	}()
	online = &network{archive: a, ctx: ctx, wg: &wg, ready: make(chan syncResult, 4), hidden: knownHiddenState()}
	online.directory.broken = true
	online.saver.blocked = true
	pump := func() {
		t.Helper()
		if groups.syncing {
			online.due = time.Now().Add(-time.Second)
			limit := time.Now().Add(10 * time.Second)
			// GIF workers share the network wait group for the whole session.
			// Wait for the requested history page only, like the active event loop.
			for groups.syncing && time.Now().Before(limit) {
				online.tick()
				if groups.syncing {
					time.Sleep(time.Millisecond)
				}
			}
		}
		if groups.syncing || groups.pageOffset < 0 || groups.pageOffset >= len(groups.page) || groups.pageError != nil {
			t.Fatal("wheel could not retrieve the next window")
		}
	}
	if staleHead {
		// Model the existing PC window with an older slice still resident
		// at the instant the phone commits the missing interval. All rows
		// are from the read-only reference. Do not write a second copy.
		if len(expected) <= 2*inbox.MaxPage {
			t.Skip("not enough history to simulate a gap")
		}
		tail, e := a.page(ctx, id, inbox.Message{ID: edge.ID, At: edge.At})
		if e != nil || len(tail) != 0 {
			t.Fatal("unexpected reference tail")
		}
		groups.history = []inbox.Message{edge}
		groups.page = []inbox.Message{edge}
		online.current = id
		var imported importedWindow
		if imported.read(ctx, a, id, inbox.Message{}) != nil || groups.showTransferredPage(a, id, imported, inbox.Message{}) != nil || len(groups.page) == 0 {
			t.Fatal("could not install the imported head")
		}
		t.Log("wheel state=after-import")
	} else {
		online.schedule(id)
		pump()
	}
	if groups.page[0].ID != expected[0] {
		t.Fatal("newest document is missing")
	}
	for _, direction := range []int{1, -1} {
		drawn := map[string]bool{}
		frames := 0
		for {
			if frames%16 == 0 {
				// Pump the independent SDL window without dispatching real input
				// to the read-only probe.
				var ev [64]byte
				for api.PollEvent(&ev) != 0 {
					switch binary.LittleEndian.Uint32(ev[:]) {
					case 0x1000, 0x1001:
						releaseDropText(&ev)
					case 0x100:
						t.Skip("preview closed")
					case 0x200:
						if ev[12] == sdlWindowEventClose {
							t.Skip("preview closed")
						}
					}
				}
			}
			if visible && frames%16 == 0 {
				scene()
			} else {
				groups.drawChat(split(), H-composerH)
			}
			if frames%128 == 0 || visible && frames%16 == 0 {
				api.RenderPresent(renderer)
			}
			frames++
			if len(timelineBubbles) == 0 {
				t.Fatal("empty viewport during scroll")
			}
			for _, b := range timelineBubbles {
				if b.msgID != "" {
					drawn[b.msgID] = true
				}
			}
			if direction > 0 && groups.noOlder {
				if room, known := groups.olderScrollRoom(1); known && room == 0 {
					break
				}
			}
			if direction < 0 && groups.atLatest() {
				break
			}
			if frames > max(2000, 100*len(expected)) {
				t.Fatal("scroll did not settle")
			}
			groups.scrollWheel(direction)
			pump()
		}
		var missing, replaced, duplicates int
		for _, key := range expected {
			if canonical, ok := aliases[key]; ok && drawn[canonical] {
				if drawn[key] {
					duplicates++
				} else {
					replaced++
				}
				continue
			}
			if !drawn[key] {
				missing++
			}
		}
		t.Logf("wheel direction=%d frames=%d expected=%d drawn=%d merged_aliases=%d repeated_aliases=%d not_rendered=%d", direction, frames, len(expected), len(drawn), replaced, duplicates, missing)
		if missing > 0 {
			t.Error("wheel skipped messages")
		}
		if duplicates > 0 {
			t.Error("temporary and canonical attachment both rendered")
		}
	}
	if !groups.atLatest() || groups.page[0].ID != expected[0] {
		t.Error("did not return to the newest document")
	}
}
