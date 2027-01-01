package desktop

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Roughly the size of a long F5 run. HTTP uses in-memory responses. The
// inbox, encrypted SQLite archive, pagination and unread handling are real.
func BenchmarkOfflineReloadArchive(b *testing.B) {
	benchmarkOfflineReload(b, false)
}

// Exercise the SDL wake queue, conversation list, modal and software renderer
// on a hidden window. Does not log in or read the user's archive.
func BenchmarkOfflineReloadSDL(b *testing.B) {
	if os.Getenv("TEST_GPU") != "1" {
		b.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer saveSyncP2UIState()()
	live = false
	W, H = 1100, 800
	initSDL(true)
	defer shutdown()
	live = true
	benchmarkOfflineReload(b, true)
}

// Model a long-lived process with an additional 32 MiB of live data.
// This is an explicit stress condition, not an estimate of real account size.
func BenchmarkOfflineReloadResidentSDL(b *testing.B) {
	resident := make([]byte, 32<<20)
	for i := 0; i < len(resident); i += 4096 {
		resident[i] = 1
	}
	BenchmarkOfflineReloadSDL(b)
	runtime.KeepAlive(resident)
}

func BenchmarkOfflineReloadManyGroups(b *testing.B) {
	benchmarkOfflineReloadSize(b, false, 300, 1, 3)
}

func benchmarkOfflineReload(b *testing.B, render bool) {
	benchmarkOfflineReloadSize(b, render, 25, 10, 50)
}

func benchmarkOfflineReloadSize(b *testing.B, render bool, groupsN, pages, size int) {
	count := groupsN * pages * size
	var heads []string
	bodies := make(map[string][]string, groupsN)
	for group := 1; group <= groupsN; group++ {
		id := fmt.Sprint(100 + group)
		for page := 0; page < pages; page++ {
			var entries []string
			for i := 0; i < size; i++ {
				mid := 100000*group + pages*size - page*size - i
				entry := fmt.Sprintf(`{"idTo":"%s","uidFrom":"9","ts":%d,"msgId":"%d","msgType":"webchat","content":"Nội dung tin nhắn ngoại tuyến của nhóm"}`, id, 1700000000000+mid, mid)
				if page == 0 && i == 0 {
					heads = append(heads, entry)
				}
				entries = append(entries, entry)
			}
			bodies[id] = append(bodies[id], fmt.Sprintf(`{"error_code":0,"data":{"groupId":"%s","groupMsgs":[%s],"lastMsgId":"%d","hasMore":%t}}`, id, strings.Join(entries, ","), 100000*group+pages*size-(page+1)*size+1, page+1 < pages))
		}
	}
	preview := `{"error_code":0,"data":{"groupMsgs":[` + strings.Join(heads, ",") + `]}}`
	var next map[string]int
	c := newSyncP2Client(b, "100", "999", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/preloadconvers/get-last-msgs":
			return syncP2JSONResp(r, 200, preview), nil
		case "/api/preloadconvers/get-last-seen":
			return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"clearUnreadInfo":[]}}`), nil
		case "/api/cm/getrecentv2":
			req := decryptSyncP2QueryParams(b, r)
			id := fmt.Sprint(req["groupId"])
			if req["grid"] != nil {
				id = fmt.Sprint(req["grid"])
			}
			i := next[id]
			next[id]++
			if i < len(bodies[id]) {
				return syncP2JSONResp(r, 200, bodies[id][i]), nil
			}
		}
		return nil, errors.New("unexpected reload request")
	})
	b.ReportAllocs()
	var wakes atomic.Int64
	var frames int
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		next = map[string]int{}
		a, err := openArchive(b.TempDir(), "100")
		if err != nil {
			b.Fatal(err)
		}
		s := inbox.NewPrivate()
		b.Cleanup(func() { s.Close(); a.close() })
		s.SetSink(a)
		for group := 1; group <= groupsN; group++ {
			id := model.ID(fmt.Sprint(100 + group))
			s.Describe(id, fmt.Sprintf("Nhóm %02d", group), 15)
			head := unreadFixture(id, group*100000)
			head.GlobalMsgID = head.MsgID
			s.Backfill(head)
		}
		if err := a.Flush(); err != nil {
			b.Fatal(err)
		}
		n := &network{ctx: b.Context(), c: c, archive: a, isE2EEThread: func(model.ID) bool { return false }}
		s.SetWake(func() {
			wakes.Add(1)
			if render {
				wakeUI()
			}
		})
		if render {
			online = n
			installGroups(s, groupsN)
			selected = -1
			s.Select(-1)
			n.showReloadSheet()
			scene()
			api.RenderPresent(renderer)
		}
		b.StartTimer()
		var ok bool
		if !render {
			ok = n.reloadMessages(s, a, nil)
		} else {
			finished := make(chan bool, 1)
			go func() { finished <- n.reloadMessages(s, a, nil); wakeUI() }()
			for running := true; running; {
				var ev [64]byte
				if api.WaitEventTimeout(&ev, 100) != 0 && isWakeEvent(binary.LittleEndian.Uint32(ev[:])) {
					clearWakeUI()
				}
				select {
				case ok = <-finished:
					running = false
				default:
				}
				if changed := n.updateReloadSheet(); changed || groups.rev != s.Revision() {
					groups.refresh()
					scene()
					api.RenderPresent(renderer)
					frames++
				}
			}
		}
		b.StopTimer()
		if render {
			dismissSheet()
		}
		p := n.reloadProgress.Load()
		b.ReportMetric(float64(s.Stats().Unread), "unread/op")
		b.ReportMetric(float64(p.added), "added/op")
		if !ok || p.added != count || p.pages != groupsN*pages || s.Stats().Unread != uint64(count) {
			b.Fatalf("reload=%+v unread=%v", p, s.Stats().Unread)
		}
		var archived int
		if err := a.reader().QueryRow("SELECT COUNT(*) FROM history WHERE hidden=0").Scan(&archived); err != nil || archived != count+groupsN {
			b.Fatalf("stored=%d err=%v", archived, err)
		}
		n.close()
		s.Close()
		a.close()
		b.StartTimer()
	}
	b.ReportMetric(float64(count), "messages/op")
	b.ReportMetric(float64(wakes.Load())/float64(b.N), "inbox-wakes/op")
	if render {
		b.ReportMetric(float64(frames)/float64(b.N), "frames/op")
	}
}
