package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type workload struct {
	groups, messages, rate int
	hot                    bool
}

func clampDuration(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d
}

func ratePerSec(count uint64, elapsed time.Duration) float64 {
	if elapsed <= 0 {
		return 0
	}
	return float64(count) / elapsed.Seconds()
}

func cpuPercent(cpu, wall time.Duration) float64 {
	if wall <= 0 || cpu <= 0 {
		return 0
	}
	return 100 * float64(cpu) / float64(wall)
}

// observeIdle runs the genuine SDL event wait loop with zero message traffic
// to measure idle CPU and settled working set without trimming memory.
func observeIdle(d time.Duration) (time.Duration, time.Duration, bool) {
	startCPU := processCPU()
	start := time.Now()
	deadline := start.Add(d)
	var ev [64]byte
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		waitMs := int32(min(rem.Milliseconds(), 50))
		if waitMs < 1 {
			waitMs = 1
		}
		if api.WaitEventTimeout(&ev, waitMs) != 0 && binary.LittleEndian.Uint32(ev[:4]) == 0x100 {
			return time.Since(start), clampDuration(processCPU() - startCPU), true
		}
	}
	return time.Since(start), clampDuration(processCPU() - startCPU), false
}

func runLoad(c *zalo.Client, stay bool) {
	var w workload
	f := flag.NewFlagSet("load", flag.ExitOnError)
	f.IntVar(&w.groups, "groups", 2000, "number of synthetic groups")
	f.IntVar(&w.messages, "messages", 100000, "total synthetic events")
	rate := 0
	idleDefault := 200 * time.Millisecond
	if stay {
		rate = 1500
		idleDefault = 0
	}
	f.IntVar(&w.rate, "rate", rate, "target events/sec (0 for burst)")
	f.BoolVar(&w.hot, "hot", false, "send 90 percent to the selected group")
	for _, key := range []string{"gpu", "show", "low-memory", "compact"} {
		f.Bool(key, false, "display option")
	}
	withArchive := f.Bool("archive", false, "include encrypted local history in a temporary account")
	snapshot := f.Bool("snapshot", false, "save final synthetic screen")
	idleDur := f.Duration("idle", idleDefault, "idle observation window before burst (0 to skip)")
	memProfile := f.String("memprofile", "", "write Go heap profile after complete sample")
	cpuProfile := f.String("cpuprofile", "", "write Go CPU profile during load run")
	f.Parse(os.Args[2:])
	if f.NArg() != 0 || w.groups < 1 || w.groups > inbox.MaxGroups || w.messages < 1 || w.messages > 100000000 || w.rate < 0 || w.rate > 10000000 || *idleDur < 0 {
		f.Usage()
		os.Exit(2)
	}
	modeName := "load"
	if stay {
		modeName = "demo"
	}
	fmt.Printf("build=%s arch=%s go=%s mode=%s archive=%t\n", buildID, runtime.GOARCH, runtime.Version(), modeName, *withArchive)
	api.SetWindowTitle(win, "Zalo Go · Mô phỏng ngoại tuyến")
	s := inbox.NewPrivate()
	defer s.Close()
	var cache *archive
	if *withArchive {
		dir, err := os.MkdirTemp("", "zalo-go-load-*")
		must(err)
		defer os.RemoveAll(dir)
		cache, err = openArchive(dir, "fixture")
		must(err)
		s.SetSink(cache)
	}
	ids := s.Seed(w.groups)
	installGroups(s, w.groups)
	unsubscribe := s.Bind(c)
	defer unsubscribe()
	scene()
	api.RenderPresent(renderer)
	sample("initial")
	if !stay && *idleDur > 0 {
		idleWall, idleCPU, quit := observeIdle(*idleDur)
		fmt.Printf("idle_wall=%.3fs idle_cpu=%.3fs idle_cpu_one_core=%.2f%%\n", idleWall.Seconds(), idleCPU.Seconds(), cpuPercent(idleCPU, idleWall))
		sample("idle")
		if quit {
			if cache != nil {
				s.SetSink(nil)
				_ = cache.close()
			}
			return
		}
	}
	if *cpuProfile != "" {
		cf, err := os.Create(*cpuProfile)
		must(err)
		must(pprof.StartCPUProfile(cf))
		defer func() {
			pprof.StopCPUProfile()
			_ = cf.Close()
		}()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	ended := make(chan struct{})
	startCPU := processCPU()
	start := time.Now()
	initialFrame := frame
	go func() {
		defer close(ended)
		err := pump(ctx, c, s, ids, w, !stay)
		stats := s.Stats()
		if stats.Processed > 0 {
			elapsed := time.Since(start)
			fmt.Printf("groups=%d dispatched=%d accepted=%d duplicates=%d rejected=%d unread=%d elapsed=%.3fs throughput=%.0f/s rate=%d hot=%v\n",
				stats.Groups, stats.Processed, stats.Accepted, stats.Duplicates, stats.Rejected, stats.Unread,
				elapsed.Seconds(), ratePerSec(stats.Accepted, elapsed), w.rate, w.hot)
		}
		done <- err
	}()
	loop(done, stay)
	cancel()
	<-ended
	if !stay {
		sample("burst")
	}
	c.Close()
	c.Handle.Wait()
	var flushWait time.Duration
	if cache != nil {
		s.SetSink(nil)
		sample("before_flush")
		drainStart := time.Now()
		cache.drain()
		flushWait = time.Since(drainStart)
		var count int
		must(cache.db.QueryRow("SELECT count(*) FROM history").Scan(&count))
		fmt.Printf("archive_rows=%d\n", count)
		if !stay && (w.messages <= archiveLimit || cache.keepAll.Load()) && count != w.messages {
			panic(fmt.Sprintf("archive count mismatch: got %d want %d", count, w.messages))
		}
		closeStart := time.Now()
		must(cache.close())
		flushWait += time.Since(closeStart)
		fmt.Println("archive=flushed")
	}
	if !stay && s.Stats().Processed == uint64(w.messages) {
		elapsed := time.Since(start)
		cpu := clampDuration(processCPU() - startCPU)
		fmt.Printf("wall=%.3fs flush_wait=%.3fs cpu=%.3fs cpu_one_core=%.2f%% frames=%d goroutines=%d\n",
			elapsed.Seconds(), flushWait.Seconds(), cpu.Seconds(), cpuPercent(cpu, elapsed), frame-initialFrame, runtime.NumGoroutine())
		sample("complete")
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		fmt.Printf("go_mem heap_alloc=%d heap_inuse=%d heap_sys=%d stack_inuse=%d sys=%d gc_cycles=%d textures=%d\n",
			m.HeapAlloc, m.HeapInuse, m.HeapSys, m.StackInuse, m.Sys, m.NumGC, len(textures))
		if *memProfile != "" {
			mf, err := os.Create(*memProfile)
			must(err)
			must(pprof.WriteHeapProfile(mf))
			must(mf.Close())
		}
		if *snapshot {
			scene()
			snap("load-final.png")
		}
	}
}

// pump exercises the actual SDK dispatch queue and the same bounded memory
// store used after login. It intentionally excludes network and decryption.
func pump(ctx context.Context, c *zalo.Client, s *inbox.Store, ids []model.ID, w workload, verifyUnread bool) error {
	start := time.Now()
	var expected uint64
	batch := max(1, w.rate/100)
	var timer *time.Timer
	if w.rate > 0 {
		timer = time.NewTimer(time.Hour)
		defer timer.Stop()
	}
	for i := 0; i < w.messages; i++ {
		if w.rate > 0 && i > 0 && i%batch == 0 {
			due := start.Add(time.Duration(i) * time.Second / time.Duration(w.rate))
			if wait := time.Until(due); wait > 0 {
				timer.Reset(wait)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
		group := i % len(ids)
		if w.hot {
			if i%10 == 9 {
				group = (i / 10) % len(ids)
			} else {
				group = 0
			}
		}
		if group != 0 {
			expected++
		}
		id := strconv.Itoa(i + 1)
		msg := event.GroupMessage{GroupID: ids[group], Message: model.Message{MsgID: model.ID(id), Content: "Tin thử tải số " + id + " · Kiểm tra hiển thị tiếng Việt", TimestampMS: time.Now().UnixMilli(), MsgType: model.MsgTypeText}}
		if err := c.Handle.Dispatch(ctx, msg); err != nil {
			return err
		}
	}
	deadline := time.NewTimer(60 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for s.Stats().Processed < uint64(w.messages) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.Changes():
		case <-poll.C:
		case <-deadline.C:
			return errors.New("timeout draining SDK queue")
		}
	}
	if err := s.Flush(); err != nil {
		return err
	}
	v := s.Stats()
	if v.Groups != len(ids) || v.Accepted != uint64(w.messages) || v.Rejected != 0 || v.Duplicates != 0 || verifyUnread && v.Unread != expected {
		return fmt.Errorf("unexpected counters: %+v, expected unread=%d", v, expected)
	}
	return nil
}
