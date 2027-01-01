package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const testLabelSessionKey = "MDEyMzQ1Njc4OWFiY2RlZg=="

func decryptLabelParams(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	if err := r.ParseForm(); err != nil {
		t.Fatalf("parse form: %v", err)
	}
	encoded := r.Form.Get("params")
	if encoded == "" {
		t.Fatalf("missing params on %s %s", r.Method, r.URL.Path)
	}
	key, err := base64.StdEncoding.DecodeString(testLabelSessionKey)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	cleaned, err := url.QueryUnescape(encoded)
	if err != nil {
		cleaned = encoded
	}
	raw, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		raw, err = base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatalf("decode params b64: %v", err)
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	if len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		t.Fatalf("bad ciphertext len %d", len(raw))
	}
	plain := make([]byte, len(raw))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, raw)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("invalid pkcs7 pad %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

type mockLabelServer struct {
	mu                 sync.Mutex
	labels             []model.Label
	version            int
	lastUpdateTime     int64
	nextID             int
	routes             []string
	failPath           map[string]error
	apiErrPath         map[string]int
	partialEditOmitMap bool
	overrideGetRaw     string
	beforeGet          func()
}

func newMockLabelServer(initial []model.Label, version int) *mockLabelServer {
	maxID := 0
	cloned := make([]model.Label, len(initial))
	for i, l := range initial {
		l.Conversations = slices.Clone(l.Conversations)
		cloned[i] = l
		if l.ID > maxID {
			maxID = l.ID
		}
	}
	return &mockLabelServer{
		labels:         cloned,
		version:        version,
		lastUpdateTime: 1700000000000,
		nextID:         maxID + 1,
		failPath:       map[string]error{},
		apiErrPath:     map[string]int{},
	}
}

func (m *mockLabelServer) client(t *testing.T) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		DecryptKey:     testLabelSessionKey,
		ServiceDomains: map[string]string{"label": "https://mock.invalid"},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			return m.handle(t, req)
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func jsonHTTPResp(req *http.Request, body string) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Request:    req,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func (m *mockLabelServer) handle(t *testing.T, req *http.Request) (*http.Response, error) {
	t.Helper()
	payload := decryptLabelParams(t, req)
	m.mu.Lock()
	beforeGet := m.beforeGet
	m.mu.Unlock()
	if req.URL.Path == "/api/convlabel/get" && beforeGet != nil {
		beforeGet()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.routes = append(m.routes, req.URL.Path)

	if err := m.failPath[req.URL.Path]; err != nil {
		return nil, err
	}
	if code := m.apiErrPath[req.URL.Path]; code != 0 {
		return jsonHTTPResp(req, fmt.Sprintf(`{"error_code":%d,"error_message":"mock error %d"}`, code, code)), nil
	}

	switch req.URL.Path {
	case "/api/convlabel/get":
		if m.overrideGetRaw != "" {
			return jsonHTTPResp(req, m.overrideGetRaw), nil
		}
		enc, _ := json.Marshal(m.labels)
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"labelData":      string(enc),
				"version":        m.version,
				"lastUpdateTime": m.lastUpdateTime,
			},
		})
		return jsonHTTPResp(req, string(body)), nil

	case "/api/convlabel/manage/add":
		var info struct {
			Text  string `json:"text"`
			Color string `json:"color"`
			Emoji string `json:"emoji"`
		}
		if err := json.Unmarshal([]byte(payload["labelInfo"].(string)), &info); err != nil {
			t.Fatalf("bad add labelInfo: %v", err)
		}
		var add []string
		if rawAdd, ok := payload["add"].([]any); ok {
			for _, v := range rawAdd {
				add = append(add, v.(string))
			}
		}
		oldVer := m.version
		m.version++
		m.lastUpdateTime += 1000
		created := model.Label{
			ID:            m.nextID,
			Text:          info.Text,
			Color:         info.Color,
			Emoji:         info.Emoji,
			Offset:        len(m.labels),
			Conversations: slices.Clone(add),
		}
		m.nextID++
		m.labels = append(m.labels, created)
		enc, _ := json.Marshal(created)
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"labelData":      string(enc),
				"version":        m.version,
				"oldVersion":     oldVer,
				"lastUpdateTime": m.lastUpdateTime,
			},
		})
		return jsonHTTPResp(req, string(body)), nil

	case "/api/convlabel/manage/update":
		var info struct {
			ID     int    `json:"id"`
			Text   string `json:"text"`
			Color  string `json:"color"`
			Offset int    `json:"offset"`
		}
		if err := json.Unmarshal([]byte(payload["labelInfo"].(string)), &info); err != nil {
			t.Fatalf("bad update labelInfo: %v", err)
		}
		var add, remove []string
		if rawAdd, ok := payload["add"].([]any); ok {
			for _, v := range rawAdd {
				add = append(add, v.(string))
			}
		}
		if rawRem, ok := payload["remove"].([]any); ok {
			for _, v := range rawRem {
				remove = append(remove, v.(string))
			}
		}
		idx := slices.IndexFunc(m.labels, func(l model.Label) bool { return l.ID == info.ID })
		if idx < 0 {
			return jsonHTTPResp(req, `{"error_code":404,"error_message":"not found"}`), nil
		}
		oldVer := m.version
		m.version++
		m.lastUpdateTime += 1000
		m.labels[idx].Text = info.Text
		m.labels[idx].TextKey = ""
		m.labels[idx].Color = info.Color
		m.labels[idx].Offset = info.Offset
		m.labels[idx].Conversations = applyConversationDelta(m.labels[idx].Conversations, add, remove)

		var labelData string
		if m.partialEditOmitMap && len(add) == 0 && len(remove) == 0 {
			enc, _ := json.Marshal(map[string]any{
				"id":     m.labels[idx].ID,
				"text":   m.labels[idx].Text,
				"color":  m.labels[idx].Color,
				"offset": m.labels[idx].Offset,
			})
			labelData = string(enc)
		} else {
			enc, _ := json.Marshal(m.labels[idx])
			labelData = string(enc)
		}
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"labelData":      labelData,
				"version":        m.version,
				"oldVersion":     oldVer,
				"lastUpdateTime": m.lastUpdateTime,
			},
		})
		return jsonHTTPResp(req, string(body)), nil

	case "/api/convlabel/manage/reorder":
		var items []struct {
			ID     int `json:"id"`
			Offset int `json:"offset"`
		}
		if err := json.Unmarshal([]byte(payload["lsLabelInfo"].(string)), &items); err != nil {
			t.Fatalf("bad reorder lsLabelInfo: %v", err)
		}
		offsets := make(map[int]int, len(items))
		for _, item := range items {
			offsets[item.ID] = item.Offset
		}
		for i := range m.labels {
			if off, ok := offsets[m.labels[i].ID]; ok {
				m.labels[i].Offset = off
			}
		}
		m.labels = normalizeAccountLabels(m.labels)
		oldVer := m.version
		m.version++
		m.lastUpdateTime += 1000
		enc, _ := json.Marshal(m.labels)
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"labelData":      string(enc),
				"version":        m.version,
				"oldVersion":     oldVer,
				"lastUpdateTime": m.lastUpdateTime,
			},
		})
		return jsonHTTPResp(req, string(body)), nil

	case "/api/convlabel/manage/delete":
		delSet := map[int]bool{}
		if rawIDs, ok := payload["labelIds"].([]any); ok {
			for _, v := range rawIDs {
				delSet[int(v.(float64))] = true
			}
		}
		next := make([]model.Label, 0, len(m.labels))
		for _, l := range m.labels {
			if !delSet[l.ID] {
				next = append(next, l)
			}
		}
		for i := range next {
			next[i].Offset = i
		}
		m.labels = next
		oldVer := m.version
		m.version++
		m.lastUpdateTime += 1000
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"version":        m.version,
				"oldVersion":     oldVer,
				"lastUpdateTime": m.lastUpdateTime,
			},
		})
		return jsonHTTPResp(req, string(body)), nil

	case "/api/convlabel/update":
		var incoming []model.Label
		if err := json.Unmarshal([]byte(payload["labelData"].(string)), &incoming); err != nil {
			t.Fatalf("bad update labelData: %v", err)
		}
		reqVer := int(payload["version"].(float64))
		if reqVer != m.version {
			return jsonHTTPResp(req, `{"error_code":230,"error_message":"version mismatch"}`), nil
		}
		m.labels = normalizeAccountLabels(incoming)
		m.version++
		m.lastUpdateTime += 1000
		enc, _ := json.Marshal(m.labels)
		body, _ := json.Marshal(map[string]any{
			"error_code": 0,
			"data": map[string]any{
				"labelData":      string(enc),
				"version":        m.version,
				"lastUpdateTime": m.lastUpdateTime,
			},
		})
		return jsonHTTPResp(req, string(body)), nil

	default:
		return nil, fmt.Errorf("unexpected route %s", req.URL.Path)
	}
}

func setupLiveLabelTestEnv(t *testing.T, c *zalo.Client, a *archive) (*inbox.Store, func()) {
	t.Helper()
	testSocialState(t)
	s := inbox.NewPrivate()
	s.Describe("42", "Nhóm Sản phẩm", 5)
	s.DescribeWithAvatar("u42", "Nguyễn Minh", 0, "")
	s.Describe("99", "Nhóm Marketing", 8)
	live = true
	installGroups(s, 3)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	online = &network{
		ctx:     ctx,
		stop:    cancel,
		wg:      &wg,
		c:       c,
		archive: a,
		hidden:  knownHiddenState(),
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			online = nil
			live = false
			s.Close()
		})
	}
	t.Cleanup(cleanup)
	return s, cleanup
}

func waitForPollLabels(t *testing.T, n *network) bool {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if n.labels.ready == nil {
			return false
		}
		if n.pollLabels() {
			return true
		}
		if n.labels.ready == nil {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for pollLabels")
	return false
}

func waitForSheetPending(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for sheet != nil && sheet.pending != nil && time.Now().Before(deadline) {
		sheet.poll()
		time.Sleep(5 * time.Millisecond)
	}
	if sheet != nil && sheet.pending != nil {
		t.Fatal("timed out waiting for sheet async completion")
	}
}

func TestLabelColorPaletteMatchesZaloPC(t *testing.T) {
	wantHex := []string{"#D91B1B", "#F31BC8", "#FF6905", "#FAC000", "#4BC377", "#2AC5BB", "#0068FF", "#6F3FCF"}
	if len(zaloLabelPalette) != len(wantHex) {
		t.Fatalf("palette len = %d, want %d", len(zaloLabelPalette), len(wantHex))
	}
	for i, want := range wantHex {
		if zaloLabelPalette[i].Hex != want {
			t.Fatalf("palette[%d] = %s, want %s", i, zaloLabelPalette[i].Hex, want)
		}
		if parseLabelColor(want) != zaloLabelPalette[i].Color {
			t.Fatalf("palette[%d] rgb mismatch for %s", i, want)
		}
	}
	// Legacy color remapping matching Zalo PC z0WU._verifyColor.
	cases := map[string]string{
		"#db342e": "#D91B1B",
		"#f42d44": "#D91B1B",
		"#ff6179": "#DA62AC",
		"#ff8c00": "#FF6905",
		"#ffd000": "#FAC000",
		"#00b772": "#4BC377",
		"#00bac0": "#2AC5BB",
		"#077ed6": "#0068FF",
		"#7662d5": "#6F3FCF",
		"#123456": "#123456",
		"123456":  "#123456",
		"bad":     "",
	}
	for in, want := range cases {
		if got := verifyLabelColor(in); got != want {
			t.Fatalf("verifyLabelColor(%q) = %q, want %q", in, got, want)
		}
	}
	// Sample fallback colors must also be drawn from the exact Zalo PC palette.
	for i, c := range labelColors {
		found := slices.ContainsFunc(zaloLabelPalette, func(s labelColorSpec) bool { return s.Color == c })
		if !found {
			t.Fatalf("sample labelColors[%d] = 0x%06x not in Zalo PC palette", i, c)
		}
	}
}

func TestLabelStartupSyncAndLoadStates(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 2, TextKey: "STR_LABEL_TODO", Color: "#7662d5", Offset: 1, Conversations: []string{"42"}},
		{ID: 1, TextKey: "STR_LABEL_CUST", Color: "#db342e", Offset: 0, Conversations: []string{"g42"}},
	}, 4)
	setupLiveLabelTestEnv(t, srv.client(t), nil)

	if online.labels.state() != labelStatusNotLoaded {
		t.Fatalf("initial status = %v, want not-loaded", online.labels.state())
	}

	online.refreshLabels()
	if !waitForPollLabels(t, online) {
		t.Fatal("expected startup sync to apply labels")
	}
	if online.labels.state() != labelStatusLoaded || !online.labels.loaded || online.labels.err != nil {
		t.Fatalf("post-sync state = %v loaded=%v err=%v", online.labels.state(), online.labels.loaded, online.labels.err)
	}
	if online.labels.version != 4 || !online.labels.hasVersion {
		t.Fatalf("version = %d (has=%v), want 4", online.labels.version, online.labels.hasVersion)
	}

	got := groups.accountLabels()
	if len(got) != 2 || got[0].ID != 1 || got[0].Text != "Khách hàng" || got[0].Color != "#D91B1B" {
		t.Fatalf("label[0] = %+v", got[0])
	}
	if got[1].ID != 2 || got[1].Text != "Trả lời sau" || got[1].Color != "#6F3FCF" {
		t.Fatalf("label[1] = %+v", got[1])
	}
	// Group 42 -> g42 (#D91B1B), Direct u42 -> 42 (#6F3FCF).
	if groups.accountLabelColor("42") != 0xd91b1b || groups.accountLabelColor("u42") != 0x6f3fcf {
		t.Fatalf("colors = 0x%06x / 0x%06x", groups.accountLabelColor("42"), groups.accountLabelColor("u42"))
	}
	if people[0].tag != 0xd91b1b || people[1].tag != 0x6f3fcf || people[2].tag != 0 {
		t.Fatalf("row tags = 0x%06x 0x%06x 0x%06x", people[0].tag, people[1].tag, people[2].tag)
	}

	// Select label:1 filter, then simulate network failure -> cached labels & filter MUST survive.
	groups.label = "label:1"
	groups.filter()
	srv.mu.Lock()
	srv.failPath["/api/convlabel/get"] = errors.New("network down")
	srv.mu.Unlock()
	online.refreshLabels()
	if waitForPollLabels(t, online) {
		t.Fatal("failed refresh should not return changed=true")
	}
	if online.labels.state() != labelStatusError || online.labels.err == nil {
		t.Fatalf("expected error state, got %v err=%v", online.labels.state(), online.labels.err)
	}
	if len(groups.accountLabels()) != 2 || groups.label != "label:1" || people[0].tag != 0xd91b1b {
		t.Fatal("network failure wiped cached labels or active filter")
	}

	// Simulate corrupt/missing labelData snapshot -> MUST preserve cached labels.
	srv.mu.Lock()
	delete(srv.failPath, "/api/convlabel/get")
	srv.overrideGetRaw = `{"error_code":0,"data":{"version":5}}`
	srv.mu.Unlock()
	online.refreshLabels()
	if waitForPollLabels(t, online) {
		t.Fatal("missing labelData should fail without wiping cache")
	}
	if online.labels.state() != labelStatusError || len(groups.accountLabels()) != 2 {
		t.Fatal("missing snapshot wiped cached labels")
	}

	// Simulate out-of-order stale version (v3 < v4) -> MUST discard without regressing.
	ch := make(chan accountLabelResult, 1)
	online.labels.ready = ch
	ch <- accountLabelResult{
		generation: online.labels.generation,
		labels:     []model.Label{},
		version:    3,
		hasVersion: true,
	}
	if online.pollLabels() || len(groups.accountLabels()) != 2 || online.labels.version != 4 {
		t.Fatal("stale lower version overwrote newer labels")
	}

	// Known empty server snapshot -> cleanly transitions to labelStatusEmpty and clears filter.
	srv.mu.Lock()
	srv.overrideGetRaw = ""
	srv.labels = []model.Label{}
	srv.version = 5
	srv.mu.Unlock()
	online.refreshLabels()
	if !waitForPollLabels(t, online) {
		t.Fatal("expected known empty snapshot to apply")
	}
	if online.labels.state() != labelStatusEmpty || len(groups.accountLabels()) != 0 || groups.label != "" || people[0].tag != 0 {
		t.Fatalf("empty state = %v len=%d filter=%q tag=0x%06x", online.labels.state(), len(groups.accountLabels()), groups.label, people[0].tag)
	}
}

func TestLabelUnifiedEliminatesSplitBrainAndStrictIDFilter(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 10, Text: "VIP", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
		{ID: 11, Text: "VIP", Color: "#D91B1B", Offset: 1, Conversations: []string{"42"}},
	}, 2)
	setupLiveLabelTestEnv(t, srv.client(t), nil)

	// Poison legacy local organizer.Labels to verify live mode NEVER reads it (E06 fix).
	personal().Labels["99"] = "VIP"
	personal().Labels["42"] = "Khách hàng"

	online.refreshLabels()
	if !waitForPollLabels(t, online) {
		t.Fatal("sync failed")
	}

	// Same name ("VIP") and same color (#D91B1B), filtered strictly by label ID.
	groups.label = "label:10"
	groups.filter()
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "42" {
		t.Fatalf("label:10 visible = %v, want only group 42", vis)
	}
	if groups.labelTitle() != "VIP" || labelColor("label:10") != 0xd91b1b {
		t.Fatalf("title=%q color=0x%06x", groups.labelTitle(), labelColor("label:10"))
	}

	groups.label = "label:11"
	groups.filter()
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "u42" {
		t.Fatalf("label:11 visible = %v, want only direct u42", vis)
	}

	// Name string in live mode MUST NEVER match local organizer.Labels or account label text.
	groups.label = "VIP"
	groups.filter()
	if len(groups.visible()) != 0 {
		t.Fatalf("raw name string matched in live mode: %v", groups.visible())
	}
	if groups.labelTitle() != "Phân loại" {
		t.Fatalf("unexpected title for invalid live filter: %q", groups.labelTitle())
	}

	// Disconnected live mode (live=true, online=nil) still uses cached AccountLabels ONLY, never organizer.Labels.
	savedOnline := online
	online = nil
	groups.label = "label:10"
	groups.filter()
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "42" {
		t.Fatalf("offline live filter failed: %v", vis)
	}
	labelMenu(-1)
	if sheet == nil || !strings.Contains(sheet.status, "Ngoại tuyến") {
		t.Fatalf("expected offline live label menu, got sheet=%v", sheet)
	}
	dismissSheet()
	online = savedOnline
}

func TestLabelFullCRUDAndReorderLifecycle(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
		{ID: 2, Text: "Công việc", Color: "#0068FF", Offset: 1, Conversations: []string{"42"}},
	}, 1)
	srv.partialEditOmitMap = true // Verify rename/recolor preserve Conversations when omitted by server!
	c := srv.client(t)
	setupLiveLabelTestEnv(t, c, nil)
	ctx := t.Context()

	// 1. Get (CORE-0389)
	snap, err := fetchAccountLabels(ctx, c)
	if err != nil || snap.version != 1 || len(snap.labels) != 2 {
		t.Fatalf("Get: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)

	// Validation guards BEFORE hitting network.
	if _, err := createAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, "   ", "#FF6905", nil); err == nil {
		t.Fatal("accepted empty label name")
	}
	if _, err := createAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, strings.Repeat("a", labelMaxNameLen+1), "#FF6905", nil); err == nil {
		t.Fatal("accepted >30 rune label name")
	}
	if _, err := createAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, "khách hàng", "#FF6905", nil); err == nil {
		t.Fatal("accepted duplicate label name")
	}
	var fullSet []model.Label
	for i := 1; i <= labelMaxCount; i++ {
		fullSet = append(fullSet, model.Label{ID: i, Text: fmt.Sprintf("L%d", i), Color: "#D91B1B"})
	}
	if _, err := createAccountLabel(ctx, c, fullSet, 1, true, "Extra", "#FF6905", nil); err == nil {
		t.Fatal("accepted >15 max labels")
	}

	// 2. Create (CORE-0387) with exact Zalo PC color #FF6905
	snap, err = createAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, "Ưu tiên cao", "#FF6905", []string{"g99"})
	if err != nil || snap.version != 2 || len(snap.labels) != 3 {
		t.Fatalf("Create: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	createdID := snap.labels[2].ID
	if createdID != 3 || snap.labels[2].Color != "#FF6905" || people[2].tag != 0xff6905 {
		t.Fatalf("created label = %+v, tag=0x%06x", snap.labels[2], people[2].tag)
	}

	// 3. Rename (CORE-0386) — must preserve existing Conversations even with partial server response
	snap, err = renameAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, 1, "Khách VIP")
	if err != nil || snap.version != 3 {
		t.Fatalf("Rename: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	l1, ok := groups.accountLabelByID(1)
	if !ok || l1.Text != "Khách VIP" || !slices.Equal(l1.Conversations, []string{"g42"}) {
		t.Fatalf("renamed label = %+v", l1)
	}

	// 4. Recolor (CORE-0386) — exact Zalo PC Teal #2AC5BB
	snap, err = recolorAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, 1, "#2AC5BB")
	if err != nil || snap.version != 4 {
		t.Fatalf("Recolor: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	if groups.accountLabelColor("42") != 0x2ac5bb || people[0].tag != 0x2ac5bb {
		t.Fatalf("recolored tag = 0x%06x", people[0].tag)
	}

	// 5. Reorder (CORE-0390) — move createdID (3) to position 0
	snap, err = reorderAccountLabels(ctx, c, groups.accountLabels(), online.labels.version, true, []int{createdID, 1, 2})
	if err != nil || snap.version != 5 {
		t.Fatalf("Reorder: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	ordered := groups.accountLabels()
	if len(ordered) != 3 || ordered[0].ID != createdID || ordered[1].ID != 1 || ordered[2].ID != 2 {
		t.Fatalf("reordered = %+v", ordered)
	}
	if ordered[0].Offset != 0 || ordered[1].Offset != 1 || ordered[2].Offset != 2 {
		t.Fatalf("offsets = %d %d %d", ordered[0].Offset, ordered[1].Offset, ordered[2].Offset)
	}

	// 6. Assign & Unassign (CORE-0386)
	snap, err = assignAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, 2, []string{"g99"}, nil)
	if err != nil || snap.version != 6 {
		t.Fatalf("Assign: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	groups.label = "label:2"
	groups.filter()
	if len(groups.visible()) != 2 {
		t.Fatalf("label:2 visible = %v, want u42 and 99", groups.visible())
	}

	snap, err = assignAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, 2, nil, []string{"g99"})
	if err != nil || snap.version != 7 {
		t.Fatalf("Unassign: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "u42" {
		t.Fatalf("post-unassign visible = %v", groups.visible())
	}

	// 7. Delete (CORE-0388) — deleting active filtered label resets groups.label
	snap, err = deleteAccountLabels(ctx, c, groups.accountLabels(), online.labels.version, true, []int{2})
	if err != nil || snap.version != 8 {
		t.Fatalf("Delete: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	if groups.label != "" || len(groups.accountLabels()) != 2 || people[1].tag != 0 {
		t.Fatalf("post-delete filter=%q len=%d tag=0x%06x", groups.label, len(groups.accountLabels()), people[1].tag)
	}

	// 8. Full-snapshot Update with version (CORE-0391)
	nextFull := cloneAccountLabels(groups.accountLabels())
	nextFull[0].Color = "#6F3FCF"
	snap, err = updateAccountLabelsVersioned(ctx, c, nextFull, online.labels.version)
	if err != nil || snap.version != 9 {
		t.Fatalf("Update: snap=%+v err=%v", snap, err)
	}
	commitAccountLabelMutation(online, snap)
	if people[2].tag != 0x6f3fcf || online.labels.version != 9 {
		t.Fatalf("post-update tag=0x%06x ver=%d", people[2].tag, online.labels.version)
	}

	// Verify every single CORE-0386..0391 route was hit cleanly.
	srv.mu.Lock()
	routes := slices.Clone(srv.routes)
	srv.mu.Unlock()
	for _, wantRoute := range []string{
		"/api/convlabel/get",
		"/api/convlabel/manage/add",
		"/api/convlabel/manage/update",
		"/api/convlabel/manage/reorder",
		"/api/convlabel/manage/delete",
		"/api/convlabel/update",
	} {
		if !slices.Contains(routes, wantRoute) {
			t.Fatalf("route %s was not exercised; got %v", wantRoute, routes)
		}
	}
}

func TestLabelVersionConflictAndDriftResync(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
	}, 3)
	c := srv.client(t)
	setupLiveLabelTestEnv(t, c, nil)
	ctx := t.Context()

	snap, err := fetchAccountLabels(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	commitAccountLabelMutation(online, snap)

	// Another device advances server version from 3 -> 5 and adds label ID 99.
	srv.mu.Lock()
	srv.version = 5
	srv.labels = append(srv.labels, model.Label{ID: 99, Text: "Thiết bị khác", Color: "#FAC000", Offset: 1, Conversations: []string{"42"}})
	srv.mu.Unlock()

	// Rename while local version is stale (3 vs server oldVersion 5) -> MUST auto-resync via Get!
	snap, err = renameAccountLabel(ctx, c, groups.accountLabels(), online.labels.version, true, 1, "Khách mới")
	if err != nil {
		t.Fatalf("rename with drift failed: %v", err)
	}
	commitAccountLabelMutation(online, snap)
	if online.labels.version != 6 || len(groups.accountLabels()) != 2 {
		t.Fatalf("drift resync failed: ver=%d labels=%+v", online.labels.version, groups.accountLabels())
	}
	if l99, ok := groups.accountLabelByID(99); !ok || l99.Text != "Thiết bị khác" {
		t.Fatalf("missing remote label 99 after drift resync: %+v", groups.accountLabels())
	}

	// Simulate error 230 version conflict on CORE-0391 Update -> returns error AND fresh snapshot for reconciliation.
	srv.mu.Lock()
	srv.version = 9
	srv.labels[0].Text = "Bản mới nhất từ server"
	srv.mu.Unlock()

	attempted := cloneAccountLabels(groups.accountLabels())
	attempted[0].Text = "Bản ghi cũ bị xung đột"
	fresh, err := updateAccountLabelsVersioned(ctx, c, attempted, 6)
	var apiErr *zalo.APIError
	if !errors.As(err, &apiErr) || apiErr.ErrorCode != labelVersionConflictCode {
		t.Fatalf("expected APIError 230, got %v", err)
	}
	if fresh.version != 9 || len(fresh.labels) != 2 || fresh.labels[0].Text != "Bản mới nhất từ server" {
		t.Fatalf("conflict resync snapshot = %+v", fresh)
	}

	// Failed mutations NEVER mutate local cache before ACK.
	commitAccountLabelMutation(online, fresh)
	srv.mu.Lock()
	srv.failPath["/api/convlabel/manage/add"] = errors.New("timeout")
	srv.failPath["/api/convlabel/manage/update"] = errors.New("timeout")
	srv.failPath["/api/convlabel/manage/reorder"] = errors.New("timeout")
	srv.failPath["/api/convlabel/manage/delete"] = errors.New("timeout")
	srv.mu.Unlock()

	if _, err := createAccountLabel(ctx, c, groups.accountLabels(), 9, true, "Thất bại", "#0068FF", nil); err == nil {
		t.Fatal("expected create error")
	}
	if _, err := renameAccountLabel(ctx, c, groups.accountLabels(), 9, true, 1, "Không được lưu"); err == nil {
		t.Fatal("expected rename error")
	}
	if _, err := recolorAccountLabel(ctx, c, groups.accountLabels(), 9, true, 1, "#4BC377"); err == nil {
		t.Fatal("expected recolor error")
	}
	if _, err := reorderAccountLabels(ctx, c, groups.accountLabels(), 9, true, []int{99, 1}); err == nil {
		t.Fatal("expected reorder error")
	}
	if _, err := deleteAccountLabels(ctx, c, groups.accountLabels(), 9, true, []int{1}); err == nil {
		t.Fatal("expected delete error")
	}
	if len(groups.accountLabels()) != 2 || groups.accountLabels()[0].Text != "Bản mới nhất từ server" || online.labels.version != 9 {
		t.Fatal("failed mutations modified cached labels or version")
	}
}

func TestLabelInteractiveMenusAndUIWorkflows(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
		{ID: 2, Text: "Công việc", Color: "#0068FF", Offset: 1, Conversations: []string{"g42"}},
	}, 2)
	setupLiveLabelTestEnv(t, srv.client(t), nil)

	// 1. Open sidebar Phân loại filter menu -> fetches and populates account labels.
	labelMenu(-1)
	waitForSheetPending(t)
	if len(groups.accountLabels()) != 2 || people[0].tag != 0xd91b1b {
		t.Fatalf("sidebar menu did not sync labels: %+v", groups.accountLabels())
	}
	sheetPick(t, "Khách hàng")
	if groups.label != "label:1" || len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "42" {
		t.Fatalf("sidebar pick failed: label=%q vis=%v", groups.label, groups.visible())
	}

	// 2. Open sidebar menu when refresh fails -> cached labels stay usable!
	srv.mu.Lock()
	srv.failPath["/api/convlabel/get"] = errors.New("offline")
	srv.mu.Unlock()
	labelMenu(-1)
	waitForSheetPending(t)
	if sheet == nil || !strings.Contains(sheet.status, "đã lưu") {
		t.Fatalf("expected preserved cache warning, got status=%q", sheet.status)
	}
	sheetPick(t, "Công việc")
	if groups.label != "label:2" {
		t.Fatalf("expected cached label filter to work on error, got %q", groups.label)
	}
	srv.mu.Lock()
	delete(srv.failPath, "/api/convlabel/get")
	srv.mu.Unlock()

	// 3. Right-click conversation menu -> "Bỏ phân loại" clears multi-label thread atomically via Update (CORE-0391).
	labelMenu(0)
	waitForSheetPending(t)
	sheetPick(t, "Bỏ phân loại")
	acceptModal(t)
	waitForSheetPending(t)
	waitForSheetPending(t) // reopened menu refresh
	if people[0].tag != 0 || len(groups.accountLabelsFor("42")) != 0 {
		t.Fatalf("unassign all failed: tag=0x%06x assigned=%+v", people[0].tag, groups.accountLabelsFor("42"))
	}

	// 4. Right-click conversation menu -> assign "Công việc" to direct chat u42 (slot 1).
	labelMenu(1)
	waitForSheetPending(t)
	sheetPick(t, "Công việc")
	acceptModal(t)
	waitForSheetPending(t)
	waitForSheetPending(t)
	if people[1].tag != 0x0068ff {
		t.Fatalf("assign u42 failed: tag=0x%06x", people[1].tag)
	}

	// 5. Manage labels UI -> Create with Zalo PC color, Recolor, Reorder, Delete.
	sheetPick(t, "Quản lý thẻ phân loại")
	waitForSheetPending(t)
	sheetPick(t, "Thêm mới thẻ phân loại")
	appendInput("Đối tác")
	sheet.commit()
	sheetPick(t, "Xanh lá")
	acceptModal(t)
	waitForSheetPending(t)
	waitForSheetPending(t)
	if len(groups.accountLabels()) != 3 || groups.accountLabels()[2].Text != "Đối tác" || groups.accountLabels()[2].Color != "#4BC377" {
		t.Fatalf("UI create failed: %+v", groups.accountLabels())
	}

	// Move "Đối tác" up via Reorder UI.
	sheetPick(t, "Đối tác")
	sheetPick(t, "Di chuyển lên")
	acceptModal(t)
	waitForSheetPending(t)
	if groups.accountLabels()[1].Text != "Đối tác" {
		t.Fatalf("UI reorder failed: %+v", groups.accountLabels())
	}

	// Delete "Đối tác" via Delete UI.
	sheetPick(t, "Xoá phân loại này")
	acceptModal(t)
	waitForSheetPending(t)
	waitForSheetPending(t)
	if len(groups.accountLabels()) != 2 {
		t.Fatalf("UI delete failed: %+v", groups.accountLabels())
	}
	dismissSheet()
}

func acceptModal(t *testing.T) {
	t.Helper()
	if modalAction == nil {
		t.Fatal("expected confirmation modal")
	}
	fn := modalAction
	modalTitle, modalText, modalAction = "", "", nil
	fn()
}

func TestOrganizerAccountLabelsRestartPersistence(t *testing.T) {
	root := t.TempDir()
	a1, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}

	srv := newMockLabelServer([]model.Label{
		{ID: 5, Text: "Đơn hàng", Color: "#4BC377", Offset: 0, Conversations: []string{"g42"}},
		{ID: 6, Text: "Hỗ trợ", Color: "#FAC000", Offset: 1, Conversations: []string{"42"}},
	}, 12)
	_, cleanup1 := setupLiveLabelTestEnv(t, srv.client(t), a1)

	online.refreshLabels()
	if !waitForPollLabels(t, online) {
		t.Fatal("initial sync failed")
	}
	if online.labels.version != 12 || people[0].tag != 0x4bc377 || people[1].tag != 0xfac000 {
		t.Fatalf("pre-restart state mismatch: ver=%d tags=0x%06x/0x%06x", online.labels.version, people[0].tag, people[1].tag)
	}
	cleanup1()
	if err := a1.close(); err != nil {
		t.Fatal(err)
	}

	// Simulate app restart with network initially offline.
	a2, err := openArchive(root, "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()
	srv.mu.Lock()
	srv.failPath["/api/convlabel/get"] = errors.New("offline on restart")
	srv.mu.Unlock()
	setupLiveLabelTestEnv(t, srv.client(t), a2)

	// Accessing accountLabels() restores encrypted archive cache immediately before any server response!
	restored := groups.accountLabels()
	if len(restored) != 2 || restored[0].ID != 5 || restored[1].ID != 6 {
		t.Fatalf("restored labels = %+v", restored)
	}
	if online.labels.version != 12 || !online.labels.hasVersion || !online.labels.cached {
		t.Fatalf("restored label metadata: ver=%d has=%v cached=%v", online.labels.version, online.labels.hasVersion, online.labels.cached)
	}
	if groups.accountLabelColor("42") != 0x4bc377 || groups.accountLabelColor("u42") != 0xfac000 {
		t.Fatalf("restored colors = 0x%06x / 0x%06x", groups.accountLabelColor("42"), groups.accountLabelColor("u42"))
	}
	if people[0].tag != 0x4bc377 || people[1].tag != 0xfac000 {
		t.Fatalf("restored row tags = 0x%06x / 0x%06x", people[0].tag, people[1].tag)
	}

	// Failed startup refresh after restart MUST keep restored cache & version intact.
	online.refreshLabels()
	if waitForPollLabels(t, online) {
		t.Fatal("failed restart refresh should not report changed")
	}
	if online.labels.state() != labelStatusError || len(groups.accountLabels()) != 2 || online.labels.version != 12 {
		t.Fatalf("restart refresh failure damaged cache: state=%v len=%d ver=%d", online.labels.state(), len(groups.accountLabels()), online.labels.version)
	}

	// Different account archive MUST be completely isolated (zero leakage from account 777).
	otherArchive, err := openArchive(root, "888")
	if err != nil {
		t.Fatal(err)
	}
	defer otherArchive.close()
	var otherOrg organizer
	if err := otherArchive.personal(&otherOrg, false); err != nil {
		t.Fatal(err)
	}
	if len(otherOrg.AccountLabels) != 0 || otherOrg.AccountLabelsKnown || otherOrg.AccountLabelVersion != 0 {
		t.Fatalf("cross-account label leakage: %+v", otherOrg)
	}

	// Known empty snapshot survives restart distinct from never-loaded.
	applyAccountLabelSnapshot(accountLabelSnapshot{labels: []model.Label{}, version: 13, hasVersion: true})
	var reopenedEmpty organizer
	if err := a2.personal(&reopenedEmpty, false); err != nil {
		t.Fatal(err)
	}
	if !reopenedEmpty.AccountLabelsKnown || len(reopenedEmpty.AccountLabels) != 0 || reopenedEmpty.AccountLabelVersion != 13 {
		t.Fatalf("persisted empty snapshot lost metadata: %+v", reopenedEmpty)
	}
}

func TestLabelSnapshotObjectMapAndCreateResync(t *testing.T) {
	// Object-map labelData format (matching Zalo PC convertData Object branch) + numeric string version.
	raw := json.RawMessage(`{"data":{"version":"7","lastUpdateTime":"1700001234000","labelData":"{\"2\":{\"id\":2,\"textKey\":\"STR_LABEL_WORK\",\"color\":\"#077ed6\",\"offset\":1,\"conversations\":[\"42\"]},\"1\":{\"id\":1,\"textKey\":\"STR_LABEL_FAMILY\",\"color\":\"#ff8c00\",\"offset\":0,\"conversations\":[\"g42\"]}}"}}`)
	snap, err := decodeLabelSnapshot(raw)
	if err != nil {
		t.Fatalf("decode object map failed: %v", err)
	}
	if !snap.hasVersion || snap.version != 7 || snap.lastUpdateTime != 1700001234000 || len(snap.labels) != 2 {
		t.Fatalf("snap = %+v", snap)
	}
	if snap.labels[0].ID != 1 || snap.labels[0].Text != "Gia đình" || snap.labels[0].Color != "#FF6905" {
		t.Fatalf("label[0] = %+v", snap.labels[0])
	}
	if snap.labels[1].ID != 2 || snap.labels[1].Text != "Công việc" || snap.labels[1].Color != "#0068FF" {
		t.Fatalf("label[1] = %+v", snap.labels[1])
	}

	// Create ACK without ID triggers automatic Get resync to acquire server-assigned ID.
	var routes []string
	snapSess := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		DecryptKey:     testLabelSessionKey,
		ServiceDomains: map[string]string{"label": "https://mock.invalid"},
	}
	rawSess, _ := json.Marshal(snapSess)
	path := filepath.Join(t.TempDir(), "s.json")
	if err := os.WriteFile(path, rawSess, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
			routes = append(routes, req.URL.Path)
			switch req.URL.Path {
			case "/api/convlabel/manage/add":
				return jsonHTTPResp(req, `{"error_code":0,"data":{"version":8,"oldVersion":7}}`), nil
			case "/api/convlabel/get":
				return jsonHTTPResp(req, `{"error_code":0,"data":{"version":8,"labelData":"[{\"id\":55,\"text\":\"Mới tạo\",\"color\":\"#2AC5BB\",\"offset\":0,\"conversations\":[]}]"}}`), nil
			default:
				return nil, fmt.Errorf("unexpected %s", req.URL.Path)
			}
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	created, err := createAccountLabel(t.Context(), c, nil, 7, true, "Mới tạo", "#2AC5BB", nil)
	if err != nil || created.version != 8 || len(created.labels) != 1 || created.labels[0].ID != 55 {
		t.Fatalf("create resync = %+v err=%v", created, err)
	}
	if !slices.Equal(routes, []string{"/api/convlabel/manage/add", "/api/convlabel/get"}) {
		t.Fatalf("expected add -> get resync, got %v", routes)
	}
}

func TestLabelConversationChipSingleSourceAndUIConflict(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
	}, 4)
	setupLiveLabelTestEnv(t, srv.client(t), nil)

	// Poison local organizer.Labels -> live conversationLabelChip MUST ignore it completely.
	personal().Labels["99"] = "Gia đình"
	online.refreshLabels()
	if !waitForPollLabels(t, online) {
		t.Fatal("sync failed")
	}

	if text, col, ok := groups.conversationLabelChip("42"); !ok || text != "Khách hàng" || col != 0xd91b1b {
		t.Fatalf("chip(42) = %q 0x%06x %v", text, col, ok)
	}
	if text, col, ok := groups.conversationLabelChip("99"); ok || text != "" || col != 0 {
		t.Fatalf("chip(99) leaked local organizer.Labels: %q 0x%06x %v", text, col, ok)
	}

	// UI conflict reconciliation on error 230: reconciles server state, keeps sheet open with warning, never claims success.
	manageAccountLabels(-1)
	waitForSheetPending(t)
	srv.mu.Lock()
	srv.version = 10
	srv.labels[0].Text = "Bản trên điện thoại"
	srv.mu.Unlock()
	sheetPick(t, "Đồng bộ phiên bản phân loại")
	acceptModal(t)
	waitForSheetPending(t)
	if sheet == nil || !strings.Contains(sheet.status, "thiết bị khác") {
		t.Fatalf("expected conflict notice in open sheet, got sheet=%v", sheet)
	}
	if online.labels.version != 10 || groups.accountLabels()[0].Text != "Bản trên điện thoại" {
		t.Fatalf("conflict did not reconcile fresh server state: ver=%d labels=%+v", online.labels.version, groups.accountLabels())
	}
	dismissSheet()
}

func TestLabelMenuAsyncDisconnectAndStaleVersionGuard(t *testing.T) {
	srv := newMockLabelServer([]model.Label{
		{ID: 1, Text: "OldSession", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
	}, 2)
	setupLiveLabelTestEnv(t, srv.client(t), nil)

	// 1. Disconnect mid-fetch in serverLabelMenu must NOT reopen sheet or apply stale labels.
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	srv.mu.Lock()
	srv.beforeGet = func() {
		enterOnce.Do(func() { close(entered) })
		<-release
	}
	srv.mu.Unlock()

	serverLabelMenu(-1)
	<-entered
	origSheet := sheet
	savedOnline := online
	online = nil
	close(release)
	waitForSheetPending(t)
	if sheet != origSheet {
		t.Fatal("serverLabelMenu reopened a new sheet after disconnect")
	}
	if len(groups.accountLabels()) != 0 {
		t.Fatalf("disconnected session applied stale labels: %+v", groups.accountLabels())
	}
	online = savedOnline
	dismissSheet()

	// 2. Account switch mid-fetch in manageAccountLabels must NOT reopen sheet for new session.
	entered2 := make(chan struct{})
	release2 := make(chan struct{})
	var enterOnce2 sync.Once
	srv.mu.Lock()
	srv.beforeGet = func() {
		enterOnce2.Do(func() { close(entered2) })
		<-release2
	}
	srv.mu.Unlock()

	manageAccountLabels(-1)
	<-entered2
	origManage := sheet
	otherNet := &network{}
	online = otherNet
	close(release2)
	waitForSheetPending(t)
	if sheet != origManage {
		t.Fatal("manageAccountLabels reopened a new sheet after account switch")
	}
	if len(groups.accountLabels()) != 0 {
		t.Fatalf("switched session applied old account labels: %+v", groups.accountLabels())
	}
	online = savedOnline
	dismissSheet()

	// 3. Out-of-order lower version in serverLabelMenu & manageAccountLabels must NOT downgrade cache.
	srv.mu.Lock()
	srv.beforeGet = nil
	srv.labels = []model.Label{
		{ID: 1, Text: "Bản cũ v3", Color: "#D91B1B", Offset: 0},
	}
	srv.version = 3
	srv.mu.Unlock()

	commitAccountLabelMutation(online, accountLabelSnapshot{
		labels:     []model.Label{{ID: 1, Text: "Bản mới v5", Color: "#0068FF", Offset: 0, Conversations: []string{"g42"}}},
		version:    5,
		hasVersion: true,
	})

	serverLabelMenu(-1)
	waitForSheetPending(t)
	if online.labels.version != 5 || len(groups.accountLabels()) != 1 || groups.accountLabels()[0].Text != "Bản mới v5" {
		t.Fatalf("serverLabelMenu downgraded newer cache: ver=%d labels=%+v", online.labels.version, groups.accountLabels())
	}

	manageAccountLabels(-1)
	waitForSheetPending(t)
	if online.labels.version != 5 || len(groups.accountLabels()) != 1 || groups.accountLabels()[0].Text != "Bản mới v5" {
		t.Fatalf("manageAccountLabels downgraded newer cache: ver=%d labels=%+v", online.labels.version, groups.accountLabels())
	}
	dismissSheet()
}

func TestLabelEditReorderRecomputesPositionAfterBackgroundChange(t *testing.T) {
	initial := []model.Label{
		{ID: 1, Text: "Một", Color: "#D91B1B", Offset: 0},
		{ID: 2, Text: "Hai", Color: "#FF6905", Offset: 1},
		{ID: 3, Text: "Ba", Color: "#0068FF", Offset: 2},
	}
	srv := newMockLabelServer(initial, 2)
	setupLiveLabelTestEnv(t, srv.client(t), nil)
	commitAccountLabelMutation(online, accountLabelSnapshot{labels: initial, version: 2, hasVersion: true})

	// 1. Background poll shrinks list while edit sheet is open -> "Di chuyển lên" must NOT panic.
	editAccountLabelSheet(3, -1)
	applyAccountLabelSnapshot(accountLabelSnapshot{
		labels:     []model.Label{{ID: 3, Text: "Ba", Color: "#0068FF", Offset: 0}},
		version:    3,
		hasVersion: true,
	})
	sheetPick(t, "Di chuyển lên")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected safe refusal after shrink (move up): modal=%v status=%q", modalAction != nil, sheet.status)
	}

	// 2. Background poll shrinks list while edit sheet is open -> "Di chuyển xuống" must NOT panic.
	commitAccountLabelMutation(online, accountLabelSnapshot{labels: initial, version: 4, hasVersion: true})
	editAccountLabelSheet(1, -1)
	applyAccountLabelSnapshot(accountLabelSnapshot{
		labels:     []model.Label{{ID: 1, Text: "Một", Color: "#D91B1B", Offset: 0}},
		version:    5,
		hasVersion: true,
	})
	sheetPick(t, "Di chuyển xuống")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected safe refusal after shrink (move down): modal=%v status=%q", modalAction != nil, sheet.status)
	}

	// 3. Background poll reorders list while edit sheet is open -> swaps at live curPos, not stale pos.
	commitAccountLabelMutation(online, accountLabelSnapshot{labels: initial, version: 6, hasVersion: true})
	editAccountLabelSheet(3, -1) // captured pos=2
	reorderedBG := []model.Label{
		{ID: 2, Text: "Hai", Color: "#FF6905", Offset: 0},
		{ID: 3, Text: "Ba", Color: "#0068FF", Offset: 1},
		{ID: 1, Text: "Một", Color: "#D91B1B", Offset: 2},
	}
	srv.mu.Lock()
	srv.labels = cloneAccountLabels(reorderedBG)
	srv.version = 7
	srv.mu.Unlock()
	applyAccountLabelSnapshot(accountLabelSnapshot{labels: reorderedBG, version: 7, hasVersion: true})

	sheetPick(t, "Di chuyển lên")
	acceptModal(t)
	waitForSheetPending(t)
	got := groups.accountLabels()
	if len(got) != 3 || got[0].ID != 3 || got[1].ID != 2 || got[2].ID != 1 {
		t.Fatalf("expected live curPos swap [3,2,1], got %+v", got)
	}
	dismissSheet()
}

func TestLabelMutationHandlersGuardNilOnlineAndShortPeople(t *testing.T) {
	initial := []model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
		{ID: 2, Text: "Công việc", Color: "#0068FF", Offset: 1, Conversations: []string{"g42"}},
	}
	srv := newMockLabelServer(initial, 2)
	setupLiveLabelTestEnv(t, srv.client(t), nil)
	commitAccountLabelMutation(online, accountLabelSnapshot{labels: initial, version: 2, hasVersion: true})
	savedOnline := online

	// 1. serverLabelMenu click handlers guard online == nil.
	serverLabelMenu(0)
	waitForSheetPending(t)
	online = nil
	sheetPick(t, "Bỏ phân loại")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on Bỏ phân loại: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	sheet.status = ""
	sheetPick(t, "Khách hàng")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on label toggle: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	// 2. manageAccountLabels sync & create color-pick callbacks guard online == nil.
	manageAccountLabels(-1)
	waitForSheetPending(t)
	online = nil
	sheetPick(t, "Đồng bộ phiên bản phân loại")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on version sync: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	manageAccountLabels(-1)
	waitForSheetPending(t)
	sheetPick(t, "Thêm mới thẻ phân loại")
	appendInput("Thẻ mới")
	sheet.commit()
	online = nil
	sheetPick(t, "Đỏ")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on create color pick: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	// 3. editAccountLabelSheet rename, recolor, reorder, delete guard online == nil.
	editAccountLabelSheet(1, 0)
	online = nil
	sheetPick(t, "Di chuyển xuống")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on move down: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	sheet.status = ""
	sheetPick(t, "Xoá phân loại này")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on delete: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	sheetPick(t, "Đặt lại tên phân loại")
	appendInput(" VIP")
	sheet.commit()
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on rename: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	editAccountLabelSheet(1, 0)
	sheetPick(t, "Thay đổi màu thẻ")
	online = nil
	sheetPick(t, "Xanh lá")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on recolor: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	editAccountLabelSheet(2, 0)
	online = nil
	sheetPick(t, "Di chuyển lên")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on move up: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	// 4. labelConversationsSheet toggle guards online == nil.
	labelConversationsSheet(1, 0)
	online = nil
	sheetPick(t, "Nhóm Sản phẩm")
	if modalAction != nil || sheet.status == "" {
		t.Fatalf("expected nil-online guard on labelConversationsSheet: modal=%v status=%q", modalAction != nil, sheet.status)
	}
	online = savedOnline

	// 5. Short people slice (slot >= len(people)) must NOT panic in serverLabelMenu handlers.
	savedPeople := people
	people = nil
	serverLabelMenu(0)
	waitForSheetPending(t)
	sheetPick(t, "Bỏ phân loại")
	if modalAction == nil {
		t.Fatal("expected confirmation modal even when people slice is short")
	}
	modalTitle, modalText, modalAction = "", "", nil
	sheetPick(t, "Khách hàng")
	if modalAction == nil {
		t.Fatal("expected confirmation modal for label toggle even when people slice is short")
	}
	modalTitle, modalText, modalAction = "", "", nil
	people = savedPeople
	dismissSheet()
}

func TestLabelRetryLoadingStateOfflineLiveHydrationAndInvalidColor(t *testing.T) {
	// 1. Invalid server color hex falls back to default palette hex (never renders "Mặc định ()").
	norm := normalizeAccountLabels([]model.Label{{ID: 1, Text: "BadColor", Color: "not-a-hex"}})
	if len(norm) != 1 || norm[0].Color != zaloLabelPalette[0].Hex {
		t.Fatalf("invalid color fallback = %+v, want %s", norm, zaloLabelPalette[0].Hex)
	}

	// 2. Retry after initial error clears err and reports labelStatusLoading while in flight.
	srv := newMockLabelServer([]model.Label{
		{ID: 1, Text: "Khách hàng", Color: "#D91B1B", Offset: 0, Conversations: []string{"g42"}},
	}, 2)
	srv.failPath["/api/convlabel/get"] = errors.New("initial failure")
	setupLiveLabelTestEnv(t, srv.client(t), nil)

	online.refreshLabels()
	waitForPollLabels(t, online)
	if online.labels.state() != labelStatusError || online.labels.err == nil {
		t.Fatalf("expected initial error state, got state=%v err=%v", online.labels.state(), online.labels.err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	srv.mu.Lock()
	delete(srv.failPath, "/api/convlabel/get")
	srv.beforeGet = func() {
		once.Do(func() { close(entered) })
		<-release
	}
	srv.mu.Unlock()

	online.refreshLabels()
	<-entered
	if online.labels.state() != labelStatusLoading || online.labels.err != nil {
		close(release)
		t.Fatalf("expected retry loading state with cleared err, got state=%v err=%v", online.labels.state(), online.labels.err)
	}
	close(release)
	if !waitForPollLabels(t, online) || online.labels.state() != labelStatusLoaded {
		t.Fatalf("expected loaded state after retry, got %v", online.labels.state())
	}

	// 3. Offline-live mode (live && online == nil) hydrates people[i].tag from persisted AccountLabels.
	sampleStore, err := openSample(filepath.Join(t.TempDir(), "offline-live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sampleStore.Close()
	prevLocal, prevOnline, prevLive := local, online, live
	prevGroups, prevSel, prevPeople, prevInfo, prevW, prevH := groups, selected, people, infoOpen, W, H
	defer func() {
		local, online, live = prevLocal, prevOnline, prevLive
		groups, selected, people, infoOpen, W, H = prevGroups, prevSel, prevPeople, prevInfo, prevW, prevH
	}()
	local = sampleStore
	seed := &organizer{
		AccountLabels:      []model.Label{{ID: 1, Text: "OfflineTag", Color: "#4BC377", Offset: 0, Conversations: []string{"g42"}}},
		AccountLabelsKnown: true,
	}
	if !seed.save() {
		t.Fatal("failed to persist offline-live AccountLabels fixture")
	}
	online = nil
	live = true
	groups.personal = nil
	people[0].tag = 0
	_ = personal()
	if people[0].tag != 0x4bc377 {
		t.Fatalf("offline-live personal() did not hydrate people[0].tag: got 0x%06x, want 0x4bc377", people[0].tag)
	}
}
