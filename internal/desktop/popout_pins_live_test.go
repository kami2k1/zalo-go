package desktop

import (
	"context"
	"database/sql"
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

// Only metadata reads are allowed. The hidden SDL renderer has no draft
// writer, message socket, read-receipt sink or attachment downloader. A
// separate opt-in can attach a verified, query-only local history for jumps.
type pinReadTransport struct {
	base    *http.Transport
	ranges  atomic.Int32
	lists   atomic.Int32
	blocked atomic.Int32
	related atomic.Int32
}

func (tr *pinReadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && r.URL.Scheme == "https" {
		switch r.URL.Path {
		case "/api/cm/rgetv2":
			if os.Getenv("LIVE_POPOUT_PIN_JUMP") == "1" {
				tr.ranges.Add(1)
				return tr.base.RoundTrip(r)
			}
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
	var jumpArchive *archive
	var jumps pinJumpSample
	if os.Getenv("LIVE_POPOUT_PIN_JUMP") == "1" {
		jumpArchive = openReadProbeArchive(t, c, cfg)
		if cloud := cloudOfMeThreadID(c); cloud != "" && !privacy.Threads[cloud] {
			if jumpArchive.prepareDocumentView(ctx, cloud, false) != nil {
				t.Fatal("could not prepare read-only documents view")
			}
		}
	}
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
			if jumpArchive != nil {
				jumps.check(t, ctx, jumpArchive, pc)
			}
		}
		if online.version != 123 || len(groups.board) != 1 || groups.board[0].TopicID != "401" {
			t.Fatal("child changed main pins")
		}
		closePopoutChat(pc)
	}
	if jumpArchive != nil {
		t.Logf("local pin targets=%d client_only=%d outside_archive=%d exact_jumps=%d other_topics=%d", jumps.targets, jumps.clientOnly, jumps.missing, jumps.exact, jumps.other)
		t.Logf("pin clicks archived=%d range_hits=%d board_previews=%d unavailable=%d range_reads=%d", jumps.exact, jumps.remote, jumps.opened, jumps.omitted, tr.ranges.Load())
		if jumps.exact+jumps.missing != jumps.targets || jumps.opened+jumps.omitted+jumps.remote != jumps.missing {
			t.Error("pin jump accounting mismatch")
		}
	}
	t.Logf("board SDL sample=%d documents=%d direct=%d groups=%d empty=%d banners=%d topics=%d reads=%d related=%d blocked=%d", total, doc, direct, group, empty, shown, topics, tr.lists.Load(), tr.related.Load(), tr.blocked.Load())
	if tr.blocked.Load() != 0 || int(tr.lists.Load()) != total || len(online.requests) != 0 {
		t.Errorf("unexpected traffic or queued operations, queued=%d", len(online.requests))
	}
}

type pinJumpSample struct{ targets, clientOnly, missing, exact, other, opened, omitted, remote int }

// Read the archive first. Only click message pins, never polls or editable
// topics. The transport permits the range GET and refuses every write.
func (j *pinJumpSample) check(t *testing.T, ctx context.Context, a *archive, pc *popoutChatWindow) {
	t.Helper()
	n := online
	old := n.archive
	n.archive = a
	defer func() { n.archive = old }()
	id := pc.threadID
	for idx, pin := range pc.tl.board {
		if pinnedTopicType(pin) != topicKindMessage || !hasClientPin(pin) && (pin.ID == "" || pin.ID == "0") {
			j.other++
			continue
		}
		j.targets++
		q := clientPinLookup{id: id, pin: pin, self: n.c.SelfID().String()}
		if hasClientPin(pin) {
			j.clientOnly++
		}
		hit, _, err := q.lookup(ctx, a)
		target := ""
		if err != nil || hit.index < 0 || hit.index >= len(hit.page) || !messageSearchable(hit.page[hit.index], time.Now().UnixMilli()) {
			j.missing++
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("failed to inspect pinned thread")
			}
			v, displayable := pinDisplay(pin)
			tag, body, _ := v.presentation()
			if !displayable || tag == "" && body == "" || !errors.Is(err, errPinNotArchived) || !q.mayShow(a, groups.store) {
				j.omitted++
				t.Logf("pin not eligible typed=%t kind=%d has_text=%t has_tag=%t outside=%t", displayable, v.Kind, body != "", tag != "", errors.Is(err, errPinNotArchived))
				continue
			}
		} else {
			target = hit.page[hit.index].ID
		}
		pc.tl.boardIndex = idx
		pc.tl.pinOpen = false
		pc.tl.highlightID = ""
		pc.sub.dirty = true
		renderAllDirtySubWindows()
		before := selected
		body := pc.tl.pinBodyRect
		if body.W <= 0 || body.H <= 0 || pc.tl.boardIndex != idx {
			t.Fatal("no selectable pin body")
		}
		clicked := false
		withChildChatContext(pc, func() { clicked = timelineBannerOrPinClick(int(body.X+body.W/2), int(body.Y+body.H/2)) })
		if !clicked {
			t.Fatal("pinned body did not receive click")
		}
		n.wg.Wait()
		withChildChatContext(pc, func() {
			if sheet != nil {
				sheet.poll()
			}
		})
		pos := pc.tl.pageOffset
		if target == "" {
			if pc.comp.sheet != nil {
				p, ok := pc.comp.sheet.panel.(*pinNoticePanel)
				if !ok || p.id != id || p.pin.TopicID != pin.TopicID || pc.tl.highlightID != "" || selected != before || len(n.requests) != 0 {
					t.Fatalf("missing pin did not present its own snapshot, panel=%t", ok)
				}
				pc.sub.dirty = true
				renderAllDirtySubWindows()
				withChildChatContext(pc, func() {
					if sheet == nil {
						t.Fatal("pin notice closed before presentation")
					}
					close := p.layout().closeButton
					sheet.click(close.cx(), close.cy())
				})
				if pc.comp.sheet != nil {
					t.Fatal("pin notice did not close")
				}
				j.opened++
				continue
			}
			if pos < 0 || pos >= len(pc.tl.page) || pc.tl.highlightID == "" || pc.tl.page[pos].ID != pc.tl.highlightID || (pc.tl.page[pos].ID != pin.ID && pc.tl.page[pos].GlobalID != pin.ID) {
				t.Fatal("pin click did not resolve a remote row or a board preview")
			}
			j.remote++
			continue
		}
		if pc.comp.sheet != nil || pc.tl.highlightID != target || pos < 0 || pos >= len(pc.tl.page) || pc.tl.page[pos].ID != target || selected != before || len(n.requests) != 0 {
			t.Fatalf("pin failed exact local jump after click, dialog=%v highlighted=%v pending=%d", pc.comp.sheet != nil, pc.tl.highlightID == target, len(n.requests))
		}
		j.exact++
	}
}
