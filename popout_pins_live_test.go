package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Only metadata reads are allowed. The hidden SDL renderer has no history,
// draft writer, message socket, read-receipt sink or attachment downloader.
type pinReadTransport struct {
	base    *http.Transport
	lists   atomic.Int32
	blocked atomic.Int32
	related atomic.Int32
}

func (tr *pinReadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Scheme == "https" {
		switch r.URL.Path {
		case "/api/board/pin/list", "/api/friendboard/list":
			tr.lists.Add(1)
			return tr.base.RoundTrip(r)
		case "/api/social/profile/extra":
			tr.related.Add(1)
			return tr.base.RoundTrip(r)
		case "/api/login/getServerInfo", "/api/social/profile/me-v2", "/api/group/getlg/v4", "/api/hiddenconvers/get-all", "/api/pinconvers/list":
			return tr.base.RoundTrip(r)
		}
	}
	tr.blocked.Add(1)
	return nil, errors.New("outside popout read-only scope")
}

func TestLivePopoutPinsReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_POPOUT_PIN_READ_PROBE") != "1" || os.Getenv("TEST_GPU") != "1" {
		t.Skip("opt-in saved-account SDL board list")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("no profile configuration")
	}
	before, err := os.Stat(cfg.SessionFile)
	if err != nil || before.IsDir() {
		t.Fatal("saved profile unavailable")
	}
	t.Cleanup(func() {
		after, err := os.Stat(cfg.SessionFile)
		if err != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
			t.Error("saved session changed during read-only probe")
		}
	})
	tr := &pinReadTransport{base: http.DefaultTransport.(*http.Transport).Clone()}
	tr.base.Proxy = nil
	defer tr.base.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Transport: tr, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("saved client unavailable")
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	if _, err := c.Auth.GetServerInfo(ctx); err != nil {
		t.Fatal("desktop settings unavailable")
	}
	me, err := c.Profile.GetMe(ctx)
	if err != nil || me == nil || me.UID.IsEmpty() || me.UID != c.SelfID() {
		t.Fatal("account identity unavailable")
	}
	privacy, err := readHidden(ctx, c)
	if err != nil {
		t.Fatal("could not verify chat visibility")
	}
	raw, err := c.Group.ListV4(ctx)
	if err != nil {
		t.Fatal("group directory unavailable")
	}
	dir, ok := directory(raw)
	if !ok {
		t.Fatal("group directory unsupported")
	}
	raw, err = c.Conv.ListPinned(ctx)
	if err != nil {
		t.Fatal("pinned conversations unavailable")
	}
	pins, ok := decodeConversationPins(raw)
	if !ok {
		t.Fatal("pinned conversations response unsupported")
	}
	var ids []model.ID
	add := func(id model.ID) {
		if id == "" || privacy.Threads[id] || slices.Contains(ids, id) {
			return
		}
		if strings.HasPrefix(id.String(), "u") {
			if !validID(id[1:]) {
				return
			}
		} else if _, ok := dir[id.String()]; !ok || !validID(id) {
			return
		}
		ids = append(ids, id)
	}
	add(cloudOfMeThreadID(c))
	for _, id := range pins {
		if len(ids) >= 3 {
			break
		}
		add(id)
	}
	// Deterministic, bounded sample of verified group memberships.
	var candidates []string
	for id := range dir {
		candidates = append(candidates, id)
	}
	slices.Sort(candidates)
	n := len(ids)
	for _, id := range candidates {
		if len(ids)-n >= 4 {
			break
		}
		add(model.ID(id))
	}
	if len(ids) == 0 {
		t.Skip("no eligible conversation")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetMultiWinTestState(t)
	setupSuggestionTest(t)
	resetPeerHeaderCaches()
	defer resetPeerHeaderCaches()
	live = false
	initSDL(true)
	live = true
	defer func() { closeAllPopoutChats(); destroyAllSubWindows(); shutdown() }()
	forceMultiWindowForTest, subWindowHiddenForTest = true, true
	online.c = c
	online.ctx = ctx
	online.hidden.snapshot = privacy
	online.current = groups.rows[0].ID
	draft = ""
	online.drafts = make(map[model.ID]string)
	online.version = 123
	groups.store.DescribeFriend("42", "Main", "")
	groups.store.DescribeFriend("43", "Other", "")
	groups.board = []inbox.Message{{ID: "501", TopicID: "401", Pinned: true, Text: "Main"}}
	total, shown, empty, doc, direct, group, topics := 0, 0, 0, 0, 0, 0, 0
	for _, id := range ids {
		if ctx.Err() != nil {
			t.Fatal("sample timed out")
		}
		dm := strings.HasPrefix(id.String(), "u")
		if dm {
			groups.store.DescribeFriend(id[1:], "Direct", "")
		} else {
			groups.store.Describe(id, "Group", 2)
		}
		groups.rows = append(groups.rows, inbox.Row{ID: id, Direct: dm})
		people = append(people, thread{name: "Board"})
		pc := openPopoutChat(id)
		if pc == nil || pc.sub == nil || pc.sub.renderer == 0 {
			t.Fatal("could not open hidden chat")
		}
		total++
		if isCloudOfMeThread(c, id) {
			doc++
		} else if dm {
			direct++
		} else {
			group++
		}
		before := tr.lists.Load()
		pc.pollPins()
		online.wg.Wait()
		pc.pollPins()
		if pc.tl.board == nil || tr.lists.Load() != before+1 {
			t.Errorf("board list failed for sample %d, direct=%t calls=%d", total, dm, tr.lists.Load()-before)
			closePopoutChat(pc)
			continue
		}
		pc.sub.hidden, pc.sub.minimized, pc.sub.focused = false, false, false
		renderAllDirtySubWindows()
		online.wg.Wait()
		if dm && !isCloudOfMeThread(c, id) && c.ChatDisplayConfig().CommonGroupsProfile {
			if tr.related.Load() == 0 {
				t.Error("profile/extra was not requested")
			}
			_, known := strangerMutualGroupsCount(id)
			if !known {
				t.Error("mutual group header unavailable")
			} else {
				t.Log("related group metadata decoded")
			}
		}
		hasBanner := pc.tl.pinBodyRect.W > 0
		if hasBanner != (len(pc.tl.board) > 0) {
			t.Error("saved board and rendered banner disagree")
		}
		if len(pc.tl.board) == 0 {
			empty++
		} else {
			shown++
			topics += len(pc.tl.board)
		}
		if online.version != 123 || len(groups.board) != 1 || groups.board[0].TopicID != "401" {
			t.Fatal("child changed main pins")
		}
		closePopoutChat(pc)
	}
	t.Logf("board SDL sample=%d documents=%d direct=%d groups=%d empty=%d banners=%d topics=%d reads=%d related=%d blocked=%d", total, doc, direct, group, empty, shown, topics, tr.lists.Load(), tr.related.Load(), tr.blocked.Load())
	if tr.blocked.Load() != 0 || int(tr.lists.Load()) != total || len(online.requests) != 0 {
		t.Errorf("unexpected traffic or queued operations, queued=%d", len(online.requests))
	}
}
