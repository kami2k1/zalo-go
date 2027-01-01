package desktop

import (
	"context"
	"errors"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The search uses the profile's existing, owner-checked read-only DB.
// No conversation text, screenshot or identifier is printed or exported.
// Once settings and visibility have been checked, reject every network call.
type inChatReadProbe struct {
	base      *http.Transport
	localOnly atomic.Bool
	blocked   atomic.Int32
}

func (p *inChatReadProbe) RoundTrip(r *http.Request) (*http.Response, error) {
	if !p.localOnly.Load() && r.Method == http.MethodGet && r.URL.Scheme == "https" {
		switch r.URL.Path {
		case "/api/login/getServerInfo", "/api/hiddenconvers/get-all":
			return p.base.RoundTrip(r)
		}
	}
	p.blocked.Add(1)
	return nil, errors.New("outside local search scope")
}

func TestLiveInChatSearchReadOnlySDL(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_IN_CHAT_SEARCH_PROBE") != "1" || os.Getenv("TEST_GPU") != "1" {
		t.Skip("opt-in local chat search on an existing account")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("profile unavailable")
	}
	tr := &inChatReadProbe{base: http.DefaultTransport.(*http.Transport).Clone()}
	tr.base.Proxy = nil
	defer tr.base.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Transport: tr, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("saved client unavailable")
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	if _, err = c.Auth.GetServerInfo(ctx); err != nil {
		t.Fatal("cannot check client settings")
	}
	privacy, err := readHidden(ctx, c)
	if err != nil {
		t.Fatal("cannot confirm chat visibility")
	}
	tr.localOnly.Store(true)
	id := cloudOfMeThreadID(c)
	if id == "" || privacy.Threads[id] {
		t.Skip("no visible personal cloud")
	}
	a := openReadProbeArchive(t, c, cfg)
	if a.prepareDocumentView(ctx, id, false) != nil {
		t.Fatal("cannot prepare document view")
	}
	first, err := a.page(ctx, id, inbox.Message{})
	if err != nil || len(first) == 0 {
		t.Fatal("no initial page")
	}
	// Select a real older message using only data in memory, without
	// printing a query. It must be outside the initial visible window.
	var edge = first[len(first)-1]
	var query string
	for read := 0; read < 48 && query == ""; read++ {
		page, e := a.page(ctx, id, edge)
		if e != nil {
			t.Fatal("reference page failed")
		}
		if len(page) == 0 {
			break
		}
		edge = page[len(page)-1]
		for _, m := range page {
			if !m.Self || m.Transient || !m.Plain || m.Expired || m.Recalled || m.DeletedForMe || !messageSearchable(m, time.Now().UnixMilli()) {
				continue
			}
			v := strings.TrimSpace(m.Text)
			if n := utf8.RuneCountInString(v); n < 9 || n > 42 || strings.ContainsAny(v, "\n\r\t") || strings.Contains(v, "://") {
				continue
			}
			query = v
			break
		}
	}
	if query == "" {
		t.Skip("no eligible older plain note")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	oldPanel, oldOpen, oldText := inChatPanel, searchInChat, findText
	inChatPanel, searchInChat, findText = inChatPanelState{}, false, ""
	defer func() { inChatPanel.reset(); inChatPanel, searchInChat, findText = oldPanel, oldOpen, oldText }()
	live = false
	initSDL(true)
	live = true
	defer func() { cancel(); online.wg.Wait(); shutdown() }()
	W, H = 1120, 720
	online.c, online.ctx, online.archive, online.current = c, ctx, a, id
	online.hidden.snapshot = privacy
	online.saver.blocked = true
	online.directory.broken = true
	groups.store.DescribeFriend(model.ID(id[1:]), "My Documents", "")
	groups.rows = []inbox.Row{{ID: id, Direct: true, Name: "My Documents"}}
	people = []thread{{name: "My Documents"}}
	selected = 0
	groups.page = first
	activeNavTab = TabMessages
	startFind()
	if !searchInChat || !inChatPanel.filters.hideSender || !inChatSearchText(query) {
		t.Fatal("search input not available")
	}
	started := time.Now()
	tickInChatSearch(time.Now().Add(inChatDelay + time.Millisecond))
	for pass := 0; pass < 4 && inChatPanel.pending != nil; pass++ {
		online.wg.Wait()
		tickInChatSearch(time.Now())
	}
	drawInChatSearchPanel()
	api.RenderPresent(renderer)
	if inChatPanel.pending != nil || len(inChatPanel.result.Messages) == 0 || inChatPanel.result.Err != nil {
		t.Fatal("local result not rendered")
	}
	var target string
	var clickY int
	b := inChatPanel.sidebar
	for _, r := range b.rows {
		if r.mid == "" || r.file {
			continue
		}
		m, ok := inChatPanel.row(r.index)
		if !ok || m.ThreadID != id.String() || !strings.Contains(searchFold(m.Text), normalizeSearchQuery(query)) {
			t.Fatal("foreign result or snippet")
		}
		if resolveJumpLocation(id, m.ID, first, nil, false).index >= 0 {
			continue
		}
		y := b.body.Y + r.start + r.height/2
		if y >= b.body.bottom() {
			continue
		}
		target, clickY = m.ID, y
		break
	}
	if target == "" {
		t.Fatal("no eligible result outside the initial page")
	}
	if !inChatSearchClick(b.body.cx(), clickY) {
		t.Fatal("search result not clickable")
	}
	online.wg.Wait()
	if sheet != nil {
		sheet.poll()
	}
	if groups.highlightID != target || !groups.detached || groups.pageOffset < 0 || groups.pageOffset >= len(groups.page) || groups.page[groups.pageOffset].ID != target {
		t.Fatal("search jump failed to select exact archived row")
	}
	if tr.blocked.Load() != 0 {
		t.Fatal("unexpected network attempt during local lookup")
	}
	t.Logf("in-chat SDL initial=%d results=%d outside_initial=true exact=true blocked=%d search_and_jump_ms=%d", len(first), inChatPanel.count(), tr.blocked.Load(), time.Since(started).Milliseconds())
}
