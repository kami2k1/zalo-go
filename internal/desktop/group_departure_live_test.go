package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Only allow group metadata reads. The destructive action, owner transfer,
// receipts, socket, and membership changes must never leave this test.
type groupPreviewTransport struct {
	next      http.RoundTripper
	blocked   atomic.Int32
	getStatus atomic.Int32
}

func (p *groupPreviewTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme == "https" && ((req.Method == http.MethodGet && (req.URL.Path == "/api/group/getgi/v2" || req.URL.Path == "/api/group/getlg/v4")) || (req.Method == http.MethodPost && req.URL.Path == "/api/group/getmg-v2")) {
		resp, err := p.next.RoundTrip(req)
		if resp != nil && req.Method == http.MethodGet {
			p.getStatus.Store(int32(resp.StatusCode))
		}
		return resp, err
	}
	p.blocked.Add(1)
	return nil, errors.New("outside group preview")
}

func TestLiveGroupDeparturePreviewReadOnly(t *testing.T) {
	name := strings.TrimSpace(os.Getenv("LIVE_GROUP_PREVIEW_NAME"))
	if name == "" || os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" {
		t.Skip("requires opt-in and a group name")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("configuration unavailable")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	guard := &groupPreviewTransport{next: tr}
	cfg.HTTPClient = &http.Client{Transport: guard, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil || c.SelfID().IsEmpty() {
		t.Fatal("no saved session")
	}
	defer c.Close()
	a := openReadProbeArchive(t, c, cfg)
	var stored []storedThread
	if a.readSetting(directoryKey, &stored) != nil {
		t.Fatal("cannot read directory")
	}
	var ids []model.ID
	for _, r := range stored {
		if validID(r.ID) && searchFold(strings.TrimSpace(r.Name)) == searchFold(name) {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 || len(ids) > 3 {
		t.Fatalf("matching groups=%d", len(ids))
	}
	list, e := c.Group.ListV4(t.Context())
	idx, ok := directory(list)
	if e != nil || !ok {
		t.Fatal("could not verify membership list")
	}
	absent := 0
	for _, r := range stored {
		if _, ok := idx[r.ID.String()]; !ok && !r.Left && validID(r.ID) && r.Last != "" {
			absent++
		}
	}
	t.Logf("known groups=%d local previews outside directory=%d", len(idx), absent)
	var membership map[model.ID]bool
	if a.readSetting(membershipPrefKey, &membership) != nil {
		t.Fatal("cannot read saved membership flags")
	}
	t.Run("startup", func(t *testing.T) {
		testSocialState(t)
		s := inbox.NewPrivate()
		defer s.Close()
		// Deliberately leave the sink disconnected. Mutations stay in RAM.
		var candidates []model.ID
		for _, r := range stored {
			if _, listed := idx[r.ID.String()]; listed || !validID(r.ID) || r.Left || r.Last == "" || membership[r.ID] {
				continue
			}
			s.Describe(r.ID, "Nhóm", 2)
			candidates = append(candidates, r.ID)
		}
		n := &network{c: c, ctx: t.Context(), archive: a, wg: &sync.WaitGroup{}, bgSyncActions: make(chan func(), 16), hidden: knownHiddenState()}
		online, live, local = n, true, nil
		installGroups(s, len(candidates))
		selected = -1
		s.Select(-1)
		n.verifyRestoredGroups(t.Context(), a, s, idx)
		for len(n.bgSyncActions) > 0 {
			(<-n.bgSyncActions)()
		}
		detached := 0
		for _, id := range candidates {
			if s.Left(id) {
				detached++
			}
		}
		t.Logf("startup candidates=%d detached=%d blocked=%d", len(candidates), detached, guard.blocked.Load())
		if selected != -1 || guard.blocked.Load() != 0 {
			t.Fatal("startup verification affected the active view or attempted a write")
		}
	})
	if len(ids) == 2 {
		var common int
		if a.reader().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM history a JOIN history b ON a.mid=b.mid WHERE a.thread=? AND b.thread=?", a.tag(ids[0].String())[:12], a.tag(ids[1].String())[:12]).Scan(&common) != nil {
			t.Fatal("cannot compare stored threads")
		}
		t.Logf("name collision: distinct_ids=%t shared_keys=%d", ids[0] != ids[1], common)
	}
	for _, gid := range ids {
		t.Run("preview", func(t *testing.T) {
			_, present := idx[gid.String()]
			var total, imported int
			if a.reader().QueryRowContext(t.Context(), "SELECT COUNT(*),COUNT(*) FILTER(WHERE kind=4) FROM history WHERE thread=?", a.tag(gid.String())[:12]).Scan(&total, &imported) != nil {
				t.Fatal("cannot count stored rows")
			}
			t.Logf("listed=%t stored=%d imported_group_rows=%d saved_left=%t", present, total, imported, membership[gid])
			checkGroupDeparturePreview(t, c, guard, gid, present)
		})
	}
}

func checkGroupDeparturePreview(t *testing.T, c *zalo.Client, guard *groupPreviewTransport, gid model.ID, listed bool) {
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Second)
	defer stop()
	g, err := c.Group.GetInfo(ctx, gid)
	if err != nil {
		var te *json.UnmarshalTypeError
		f := classifyAuthError(err)
		t.Logf("single metadata failed status=%d category=%s service=%d code=%d type_error=%t", guard.getStatus.Load(), f.Kind, f.ServiceCode, f.ErrorCode, errors.As(err, &te))
		if te != nil {
			t.Logf("metadata field=%s expected=%s received=%s", te.Field, te.Type, te.Value)
		}
	} else {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(g.Raw, &fields)
		t.Logf("single metadata status=%d matched=%t creator_known=%t count_known=%t has_grid_info=%t has_grid_info_map=%t direct_creator=%t", guard.getStatus.Load(), g.GroupID.StripGroupPrefix() == gid.String(), validID(g.CreatorID), groupMemberCount(g) > 0, fields["gridInfo"] != nil, fields["gridInfoMap"] != nil, fields["creatorId"] != nil)
	}
	batch, e := c.Group.GetMultiInfoV2(ctx, map[string]string{gid.String(): "0"})
	var matched, creator bool
	for key, item := range batch {
		if model.ID(key).StripGroupPrefix() == gid.String() && (item.GroupID == "" || item.GroupID.StripGroupPrefix() == gid.String()) {
			matched = true
			creator = validID(item.CreatorID)
		}
	}
	t.Logf("multi metadata available=%t matched=%t creator_known=%t", e == nil, matched, creator)
	testSocialState(t)
	defer func() { dangerDialog = nil; modalAction = nil; modalTitle = ""; modalText = "" }()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe(gid, "Nhóm", 2)
	live = true
	local = nil
	online = &network{c: c, ctx: ctx, wg: &sync.WaitGroup{}, hidden: knownHiddenState(), current: gid}
	installGroups(s, 1)
	ui := os.Getenv("TEST_GPU") == "1"
	show := os.Getenv("LIVE_GROUP_PREVIEW_VISIBLE") == "1"
	if ui {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		W, H = 980, 680
		live = false // use the main desktop size instead of the QR window
		initSDL(!show)
		defer shutdown()
		live = true
		api.SetWindowTitle(win, "Zalo Go · Kiểm tra Rời nhóm (chỉ đọc)")
		selectLeaveFromPanel(t)
	} else {
		rightPanel.triggerLeaveGroup(0, groups.rows[0])
	}
	online.wg.Wait()
	if sheet == nil || !sheet.poll() {
		t.Fatal("no preview response")
	}
	confirm := dangerDialog != nil && modalAction != nil
	choose := sheet != nil && len(sheet.rows) > 0 && strings.HasPrefix(sheet.title, "Chuyển quyền")
	t.Logf("confirmation=%t owner_choices=%t generic_load_error=%t blocked_requests=%d", confirm, choose, sheet != nil && strings.Contains(sheet.status, "Không tải được dữ liệu"), guard.blocked.Load())
	if ui {
		scene()
		api.RenderPresent(renderer)
		if show {
			time.Sleep(1200 * time.Millisecond)
		}
	}
	if code := missingGroupCode(err); code != 0 {
		if listed || matched || !s.Left(gid) || selected != -1 || sheet != nil || confirm || choose || toast != groupCodeMessage(code) {
			t.Fatal("a missing group was not safely detached")
		}
		t.Log("server-confirmed stale group detached in isolated UI, history preserved")
	} else if !confirm && !choose {
		t.Fatal("group preview did not reach confirmation or owner chooser")
	} else if ui && confirm {
		_, cancel, _, _, _ := dangerDialog.layout()
		clickOpts(cancel.x+cancel.w/2, cancel.y+cancel.h/2, 1, false)
		scene()
		api.RenderPresent(renderer)
		if dangerDialog != nil || modalAction != nil || s.Left(gid) {
			t.Fatal("cancel changed membership")
		}
		t.Log("confirmed cancel button leaves the active group intact")
	}
	if guard.blocked.Load() != 0 {
		t.Fatal("unexpected request blocked by preview guard")
	}
}

// Use the same SDL layout, wheel, hit testing and click dispatch as the app.
// Do not click the destructive button or process external input.
func selectLeaveFromPanel(t *testing.T) {
	t.Helper()
	infoOpen = true
	rightPanel.syncThreadIfChanged()
	rightPanel.generalLoaded = true
	scene()
	api.RenderPresent(renderer)
	x := detailsLeft() + rightW/2
	// A single high-resolution wheel packet is capped. Follow the same
	// sequence of short scrolls that a user would make to the last row.
	for i := 0; rightPanel.scrollOffset() < rightPanel.contentH-rightPanel.viewH; i++ {
		prev := rightPanel.scrollOffset()
		if i >= 64 || !rightPanelWheel(x, H/2, -3) {
			t.Fatal("cannot scroll group info")
		}
		scene()
		api.RenderPresent(renderer)
		if rightPanel.scrollOffset() <= prev {
			t.Fatal("group info scroll did not advance")
		}
	}
	y := rightPanel.bounds.Y + rightPanel.bounds.H - 16 - itemH/2
	if !rightPanel.bounds.contains(x, y) {
		t.Fatal("group action outside panel")
	}
	clickOpts(x, y, 1, false)
	if sheet == nil || sheet.title != "Rời nhóm" || sheet.write {
		t.Fatalf("leave row missed: viewport=%dx%d offset=%d height=%d hits=%d overlay=%t compact=%t", W, H, rightPanel.scrollOffset(), rightPanel.contentH, len(rightPanel.hits), panelOverlay(), compactShowChat)
	}
	scene()
	api.RenderPresent(renderer)
}
