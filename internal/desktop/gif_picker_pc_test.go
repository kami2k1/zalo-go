package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

func pcGIFRows(start, count int) json.RawMessage {
	var rows []map[string]any
	for i := range count {
		rows = append(rows, gifTestItemPayload(fmt.Sprintf("g%d", start+i), "GIF", 200, 100))
	}
	return gifTestJSON(rows...)
}

func TestGIFPickerOpensWithoutUnrelatedCatalogRequests(t *testing.T) {
	var wg sync.WaitGroup
	svc := &gifTestMockService{}
	// No cache worker is needed to test which requests the picker dispatches.
	g := newGIFPanelWithDeps(0, gifQuery{}, svc, nil, &wg, nil, true, "private")
	defer g.close()
	wg.Wait()
	g.poll(nil)
	g.onEnterTab(nil, gifQuery{})
	wg.Wait()
	g.poll(nil)
	if !slices.Equal(svc.calls, []string{"trending"}) || len(g.ctrl.items) != 1 {
		t.Fatalf("opening or re-entering the GIF tab should only load trending: %v", svc.calls)
	}
	g.ctrl.loadCategories()
	wg.Wait()
	g.poll(nil)
	if !slices.Equal(svc.calls, []string{"trending", "categories"}) || len(g.ctrl.categories) != 2 || g.ctrl.categories[0].ID != "10" {
		t.Fatalf("explicit categories request waited on an unrelated route: %v, categories=%+v", svc.calls, g.ctrl.categories)
	}
}

func TestGIFPickerPCOffsetsAndTerminalCaches(t *testing.T) {
	for _, kind := range []string{"search", "category", "trending", "dictionary"} {
		t.Run(kind, func(t *testing.T) {
			var calls [][2]int
			page := func(offset, count int) (json.RawMessage, error) {
				calls = append(calls, [2]int{offset, count})
				switch len(calls) {
				case 1:
					if kind == "trending" {
						return pcGIFRows(0, 50), nil
					}
					return pcGIFRows(0, 10), nil
				case 2:
					return pcGIFRows(offset, 10), nil
				default:
					return pcGIFRows(offset, 2), nil
				}
			}
			fetch := func(_ context.Context, _ string, offset, count int) (json.RawMessage, error) {
				return page(offset, count)
			}
			svc := &gifTestMockService{searchFn: fetch, gifsFn: fetch, gifsByDictFn: fetch, trendingFn: func(_ context.Context, offset, count int) (json.RawMessage, error) { return page(offset, count) }}
			var wg sync.WaitGroup
			p := newGIFPickerController(svc, t.Context(), &wg, "private")
			defer p.close()
			q := map[string]gifQuery{"search": {word: "vui"}, "category": {category: "10"}, "dictionary": {dictID: "99"}}[kind]
			p.loadQuery(q)
			wg.Wait()
			p.poll(time.Now())
			first := 10
			if kind == "trending" {
				first = 50
			}
			if len(calls) != 1 || calls[0] != [2]int{0, first} || !p.hasMore {
				t.Fatalf("first request=%v, hasMore=%v", calls, p.hasMore)
			}
			for _, offset := range []int{first, first + 10} {
				if !p.loadMore() || p.loadMore() {
					t.Fatal("pagination not admitted exactly once")
				}
				wg.Wait()
				p.poll(time.Now())
				if calls[len(calls)-1] != [2]int{offset, 10} {
					t.Fatalf("page calls=%v", calls)
				}
			}
			if p.hasMore || p.loadMore() || len(p.items) != first+12 || p.offset != first+12 {
				t.Fatalf("terminal page: hasMore=%t items=%d offset=%d", p.hasMore, len(p.items), p.offset)
			}
			if kind == "trending" {
				p.clearSearch()
				if p.hasMore || p.loadMore() {
					t.Fatal("cached terminal trending page became pageable")
				}
			}
		})
	}
}

func TestGIFPickerTypingMatchesPCLengthAndLayout(t *testing.T) {
	var wg sync.WaitGroup
	svc := &gifTestMockService{}
	p := newGIFPickerController(svc, t.Context(), &wg, "private")
	defer p.close()
	now := time.Now()
	p.loadTrending()
	wg.Wait()
	p.poll(now)
	p.setSearchInput("đ", now)
	p.poll(now.Add(time.Second))
	wg.Wait()
	p.poll(now.Add(2 * time.Second))
	if !slices.Equal(svc.calls, []string{"trending"}) || p.mode != gifModeTrending {
		t.Fatalf("single BMP character triggered an extra request: %v", svc.calls)
	}
	p.setSearchInput("😄", now)
	p.poll(now.Add(time.Second))
	wg.Wait()
	p.poll(now.Add(2 * time.Second))
	g := &gifPanel{ctrl: p, embedded: true}
	rows, flat := g.buildRows()
	if !slices.Equal(svc.calls, []string{"trending", "search:😄"}) || len(flat) != 1 || len(rows) != 1 || rows[0].isLabel {
		t.Fatalf("UTF-16 search or grid differs from PC: calls=%v rows=%d", svc.calls, len(rows))
	}
	if vp := g.contentViewport(0, 0, 340, 420); vp.y != popoverSearchY+popoverSearchH+6 {
		t.Fatalf("extra row below GIF search bar, top=%d", vp.y)
	}
}

func TestGIFPickerGridStableAcrossFramesAndKeyboard(t *testing.T) {
	items, _ := parseGIFs(pcGIFRows(0, 120))
	for _, docked := range []bool{false, true} {
		g := &gifPanel{ctrl: &gifPickerController{mode: gifModeSearch, items: items}, rowSeed: 27, docked: docked, viewportHeight: 140}
		rows, flat := g.buildRows()
		again, _ := g.buildRows()
		if len(rows) < 3 || len(rows) != len(again) || len(flat) != len(items) {
			t.Fatalf("docked=%t rows=%d flat=%d", docked, len(rows), len(flat))
		}
		maxCols := 4
		if docked {
			maxCols = 5
		}
		widths := map[int]bool{}
		for i, row := range rows {
			if !slices.Equal(row.indices, again[i].indices) || row.top != again[i].top {
				t.Fatalf("row %d moved between frames", i)
			}
			n := len(row.indices)
			if n > maxCols || n == 0 || (i+1 < len(rows) && n < 2) {
				t.Fatalf("docked=%t row=%d columns=%d", docked, i, n)
			}
			widths[n] = true
			if i+1 == len(rows) {
				break
			}
			g.focusIdx = row.indices[n-1]
			g.key(nil, keyDownArrow, false)
			next := rows[i+1]
			if !slices.Contains(next.indices, g.focusIdx) || next.top+next.height > g.scrollY+g.viewportHeight {
				t.Fatalf("down from row %d went to %d with scroll=%d", i, g.focusIdx, g.scrollY)
			}
			g.key(nil, keyUpArrow, false)
			if !slices.Contains(row.indices, g.focusIdx) || row.top < g.scrollY {
				t.Fatalf("up did not return to row %d", i)
			}
		}
		if !widths[2] || !widths[maxCols] {
			t.Fatalf("unexpected grid widths: %v", widths)
		}
	}
}

func TestGIFPickerNewInputCannotSendPreviousTile(t *testing.T) {
	var wg sync.WaitGroup
	svc := &gifTestMockService{}
	g := newGIFPanelWithDeps(0, gifQuery{}, svc, nil, &wg, nil, true, "private")
	defer g.close()
	wg.Wait()
	g.poll(nil)
	g.oneClickSend = true
	g.onSend = func(int, gifItem) bool {
		t.Error("dispatched a GIF from the previous query")
		return false
	}
	g.tileHits = []gifTileHit{{rect: gifViewportRect{0, 0, 30, 30}, item: g.ctrl.items[0]}}
	d := &deskSheet{input: "vui"}
	g.onInput(d)
	g.clickBody(d, 15, 15, false)
	if len(g.ctrl.items) != 0 || !g.ctrl.pendingSearch || len(g.tileHits) != 0 {
		t.Fatalf("typing kept stale results: items=%d hits=%d", len(g.ctrl.items), len(g.tileHits))
	}
	d.input = ""
	g.onInput(d)
	g.ctrl.poll(time.Now().Add(time.Second))
	wg.Wait()
	if len(g.ctrl.items) != 1 || g.ctrl.items[0].ID != "trend1" || !slices.Equal(svc.calls, []string{"trending"}) {
		t.Fatalf("cancelled input lost trending cache or made extra calls: %v", svc.calls)
	}
}

func TestGIFPickerLatestQuerySurvivesDelayedUIPoll(t *testing.T) {
	var wg sync.WaitGroup
	p := newGIFPickerController(&gifTestMockService{}, t.Context(), &wg, "private")
	defer p.close()
	// Input and responses can arrive while the UI thread has yet to paint.
	for i := range 20 {
		p.searchNow(fmt.Sprintf("gif%d", i))
		wg.Wait()
	}
	p.poll(time.Now())
	if p.loading || p.errMsg != "" || len(p.items) != 1 || p.items[0].ID != "srch-gif19" {
		t.Fatalf("latest result was lost: loading=%t items=%d stale=%d", p.loading, len(p.items), p.staleDropped)
	}
}

func TestGIFPickerShortGridScrollAndReopen(t *testing.T) {
	var wg sync.WaitGroup
	account := t.Name()
	t.Cleanup(func() {
		gifSessionMu.Lock()
		delete(gifSessionCatalog, account)
		gifSessionMu.Unlock()
	})
	svc := &gifTestMockService{trendingFn: func(_ context.Context, offset, count int) (json.RawMessage, error) {
		if offset > 0 {
			return pcGIFRows(offset, 2), nil
		}
		return pcGIFRows(offset, count), nil
	}}
	g := newGIFPanelWithDeps(0, gifQuery{}, svc, nil, &wg, nil, true, account)
	defer g.close()
	wg.Wait()
	g.poll(nil)
	g.maxScrollY = 0
	g.scroll(nil, -1)
	g.scroll(nil, 1)
	g.scroll(nil, 1)
	wg.Wait()
	g.poll(nil)
	if len(g.ctrl.items) != 52 || g.ctrl.hasMore || len(svc.calls) != 2 {
		t.Fatalf("short grid: items=%d more=%t calls=%v", len(g.ctrl.items), g.ctrl.hasMore, svc.calls)
	}
	next := newGIFPanelWithDeps(0, gifQuery{}, svc, nil, &wg, nil, true, account)
	defer next.close()
	next.scroll(nil, 1)
	wg.Wait()
	next.poll(nil)
	if len(next.ctrl.items) != 52 || next.ctrl.hasMore || len(svc.calls) != 2 {
		t.Fatalf("reopen: items=%d more=%t calls=%v", len(next.ctrl.items), next.ctrl.hasMore, svc.calls)
	}
}

func TestGIFPickerReenterAndCachedPageDedup(t *testing.T) {
	var wg sync.WaitGroup
	dup := gifTestItemPayload("duplicate", "duplicate", 100, 100)
	svc := &gifTestMockService{searchFn: func(context.Context, string, int, int) (json.RawMessage, error) {
		return gifTestJSON(dup, dup, map[string]any{"id": "missing-url"}), nil
	}}
	g := newGIFPanelWithDeps(0, gifQuery{}, svc, nil, &wg, nil, true, "private")
	defer g.close()
	wg.Wait()
	g.poll(nil)
	for range 2 {
		g.onEnterTab(nil, gifQuery{word: "vui"})
		wg.Wait()
		g.poll(nil)
		if len(g.ctrl.items) != 1 || g.ctrl.offset != 3 || g.ctrl.items[0].ID != "duplicate" {
			t.Fatalf("page data changed when cached: items=%d offset=%d", len(g.ctrl.items), g.ctrl.offset)
		}
		g.onEnterTab(nil, gifQuery{})
		wg.Wait()
		g.poll(nil)
		if g.ctrl.mode != gifModeTrending || g.lastInput != "" || len(g.ctrl.items) != 1 || g.ctrl.items[0].ID != "trend1" {
			t.Fatal("empty GIF tab reopened with the previous keyword's results")
		}
	}
	if !slices.Equal(svc.calls, []string{"trending", "search:vui"}) {
		t.Fatalf("reopening the picker repeated a cached request: %v", svc.calls)
	}
}

func BenchmarkGIFPickerRows(b *testing.B) {
	items, _ := parseGIFs(pcGIFRows(0, 100))
	g := &gifPanel{ctrl: &gifPickerController{mode: gifModeSearch, items: items}, rowSeed: 27}
	b.ReportAllocs()
	for b.Loop() {
		g.buildRows()
	}
}
