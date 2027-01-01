package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const acctToolTestDecryptKey = "MDEyMzQ1Njc4OWFiY2RlZg==" // base64("0123456789abcdef")

type acctToolTimeoutErr struct{}

func (acctToolTimeoutErr) Error() string   { return "i/o timeout" }
func (acctToolTimeoutErr) Timeout() bool   { return true }
func (acctToolTimeoutErr) Temporary() bool { return true }

func acctToolJSONResp(r *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    r,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func acctToolDecryptParams(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var enc string
	if r.Method == http.MethodGet {
		enc = r.URL.Query().Get("params")
	} else {
		rawBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read request body: %v", err)
		}
		r.Body = io.NopCloser(bytes.NewReader(rawBody))
		vals, err := url.ParseQuery(string(rawBody))
		if err != nil {
			t.Fatalf("parse form body %q: %v", string(rawBody), err)
		}
		enc = vals.Get("params")
		if enc == "" {
			enc = r.URL.Query().Get("params")
		}
	}
	if enc == "" {
		return nil
	}
	cleaned, err := url.QueryUnescape(enc)
	if err != nil {
		cleaned = enc
	}
	ct, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		ct, err = base64.StdEncoding.DecodeString(enc)
		if err != nil {
			t.Fatalf("base64 decode params %q: %v", enc, err)
		}
	}
	key, err := base64.StdEncoding.DecodeString(acctToolTestDecryptKey)
	if err != nil {
		t.Fatalf("decode key: %v", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("aes cipher: %v", err)
	}
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		t.Fatalf("invalid ciphertext length %d", len(ct))
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
		t.Fatalf("invalid pkcs7 padding %d", pad)
	}
	plain = plain[:len(plain)-pad]
	var out map[string]any
	if err := json.Unmarshal(plain, &out); err != nil {
		t.Fatalf("unmarshal decrypted params %q: %v", string(plain), err)
	}
	return out
}

func acctToolMockClient(t *testing.T, selfID model.ID, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	dir := t.TempDir()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		DecryptKey: acctToolTestDecryptKey,
		ServiceDomains: map[string]string{
			"quick_message": "https://mock.invalid",
			"file":          "https://mock.invalid",
			"zimsg":         "https://mock.invalid",
			"ai_features":   "https://mock.invalid",
			"profile":       "https://mock.invalid",
			"group":         "https://mock.invalid",
			"conversation":  "https://mock.invalid",
			"label":         "https://mock.invalid",
		},
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal session: %v", err)
	}
	path := filepath.Join(dir, "session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatalf("write session: %v", err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatalf("new mock client: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func acctToolMakePNGFile(t *testing.T, dir, name string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{0, 104, 255, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0600); err != nil {
		t.Fatalf("write png: %v", err)
	}
	return p
}

func acctToolResetState(t *testing.T) {
	t.Helper()
	oldOnline := online
	oldLocal := local
	oldGroups := groups
	oldPeople := people
	oldSelected := selected
	oldSheet := sheet
	oldModalTitle := modalTitle
	oldModalText := modalText
	oldModalAction := modalAction
	oldDraft := draft
	oldEditor := editor
	oldFocus := focus
	oldToast := toast
	oldLive := live
	oldProfileAvatar := profileAvatar
	resetAccountToolsCache()
	t.Cleanup(func() {
		dismissSheet()
		online = oldOnline
		local = oldLocal
		groups = oldGroups
		people = oldPeople
		selected = oldSelected
		sheet = oldSheet
		modalTitle = oldModalTitle
		modalText = oldModalText
		modalAction = oldModalAction
		draft = oldDraft
		editor = oldEditor
		focus = oldFocus
		toast = oldToast
		live = oldLive
		profileAvatar = oldProfileAvatar
		resetAccountToolsCache()
	})
}

func acctToolWaitSheet(t *testing.T, d *deskSheet) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for d.pending != nil && time.Now().Before(deadline) {
		d.poll()
		time.Sleep(5 * time.Millisecond)
	}
	if d.pending != nil {
		t.Fatalf("sheet %q timed out waiting for async completion", d.title)
	}
}

func acctToolPickRow(t *testing.T, d *deskSheet, want string) {
	t.Helper()
	if d == nil {
		t.Fatalf("sheet is nil while looking for %q", want)
	}
	for _, r := range d.rows {
		if r.title == want {
			if r.pick == nil {
				t.Fatalf("row %q has nil pick handler", want)
			}
			r.pick()
			return
		}
	}
	titles := make([]string, len(d.rows))
	for i, r := range d.rows {
		titles[i] = r.title
	}
	t.Fatalf("row %q not found in sheet %q; got %v", want, d.title, titles)
}

func acctToolApproveModal(t *testing.T) {
	t.Helper()
	if modalAction == nil {
		t.Fatalf("expected confirmation modal, got none (title=%q)", modalTitle)
	}
	fn := modalAction
	modalTitle, modalText, modalAction = "", "", nil
	fn()
}

func acctToolCancelModal(t *testing.T) {
	t.Helper()
	if modalTitle == "" {
		t.Fatalf("expected modal to cancel, got none")
	}
	modalTitle, modalText, modalAction = "", "", nil
}

// ============================================================================
// F-108: Quick Messages Tests
// ============================================================================

func TestQuickMsgCodecAndValidation(t *testing.T) {
	// Nested message object, flat string, media-only, text+media, lastModified & ID dedup.
	raw := json.RawMessage(`{
		"version": 7,
		"items": [
			{
				"id": 10,
				"keyword": "/XinChao",
				"type": 0,
				"message": {"title": "Xin chào quý khách!", "params": ""},
				"lastModified": 1700000005000
			},
			{
				"id": 10,
				"keyword": "dup",
				"type": 0,
				"message": {"title": "duplicate id ignored"}
			},
			{
				"id": 11,
				"keyword": "anhonly",
				"type": 1,
				"message": {"title": "", "params": ""},
				"media": {"items": [{"type": 0, "photoId": 991, "width": 800, "height": 600, "thumbUrl": "https://cdn.example.com/t.jpg", "fileName": "menu.jpg"}]},
				"lastModified": 1700000009000
			},
			{
				"id": 12,
				"keyword": "flat",
				"message": "Tin nhắn phẳng",
				"updatedAt": 1700000002000
			}
		]
	}`)
	items, ver, err := decodeQuickMsgList(raw)
	if err != nil {
		t.Fatalf("decodeQuickMsgList: %v", err)
	}
	if ver != 7 || len(items) != 3 {
		t.Fatalf("got ver=%d len=%d, want ver=7 len=3", ver, len(items))
	}
	byID := map[int]quickMsgItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if byID[10].Keyword != "XinChao" || byID[10].Text != "Xin chào quý khách!" || byID[10].UpdatedAt != 1700000005000 {
		t.Fatalf("unexpected item 10: %+v", byID[10])
	}
	if !byID[11].hasMedia() || byID[11].Type != 1 || byID[11].Text != "" || byID[11].firstMedia().PhotoID != 991 || byID[11].UpdatedAt != 1700000009000 {
		t.Fatalf("media-only item 11 failed: %+v", byID[11])
	}
	if byID[12].Text != "Tin nhắn phẳng" || byID[12].UpdatedAt != 1700000002000 {
		t.Fatalf("flat item 12 failed: %+v", byID[12])
	}

	// Keyword normalization rules (1..20 ASCII alnum, leading / stripped).
	if kw, err := normalizeQuickMsgKeyword(" /Sale2026 "); err != nil || kw != "Sale2026" {
		t.Fatalf("normalize valid keyword failed: %q err=%v", kw, err)
	}
	for _, bad := range []string{"", "/", "co cach", "tiếngviệt", "gia-re", "a_b", strings.Repeat("a", 21)} {
		if _, err := normalizeQuickMsgKeyword(bad); err == nil {
			t.Fatalf("expected keyword %q to be rejected", bad)
		}
	}

	// Draft validation: content length, empty text+media, case-insensitive dup, self-edit allowed, quota 50.
	existing := []quickMsgItem{{ID: 1, Keyword: "XinChao", Text: "Hello"}}
	if _, err := validateQuickMsgDraft(quickMsgDraft{Keyword: "xinchao", Text: "dup"}, existing, 50); err == nil {
		t.Fatal("expected case-insensitive duplicate keyword to be rejected")
	}
	if _, err := validateQuickMsgDraft(quickMsgDraft{ID: 1, Keyword: "xinchao", Text: "updated"}, existing, 50); err != nil {
		t.Fatalf("self-edit with same keyword should be allowed: %v", err)
	}
	if _, err := validateQuickMsgDraft(quickMsgDraft{Keyword: "empty", Text: "   "}, existing, 50); err == nil {
		t.Fatal("expected empty text without media to be rejected")
	}
	if _, err := validateQuickMsgDraft(quickMsgDraft{Keyword: "long", Text: strings.Repeat("a", quickMsgMaxContentLen+1)}, existing, 50); err == nil {
		t.Fatal("expected >2800 rune content to be rejected")
	}
	full := make([]quickMsgItem, quickMsgDefaultLimit)
	for i := range full {
		full[i] = quickMsgItem{ID: i + 1, Keyword: "k" + string(rune('a'+i%26)) + string(rune('0'+i/26)), Text: "ok"}
	}
	if _, err := validateQuickMsgDraft(quickMsgDraft{Keyword: "overflow", Text: "nope"}, full, quickMsgDefaultLimit); err == nil {
		t.Fatal("expected 50-item quota to block creating 51st item")
	}

	// Photo metadata inspection (valid PNG vs corrupt file vs directory).
	dir := t.TempDir()
	pngPath := acctToolMakePNGFile(t, dir, "price.png", 32, 24)
	meta, err := inspectQuickMsgPhotoMeta(pngPath)
	if err != nil {
		t.Fatalf("inspectQuickMsgPhotoMeta valid png: %v", err)
	}
	if meta.Width != 32 || meta.Height != 24 || meta.MIME != "image/png" || meta.FileName != "price.png" || meta.Size <= 0 {
		t.Fatalf("unexpected photo meta: %+v", meta)
	}
	corrupt := filepath.Join(dir, "bad.png")
	_ = os.WriteFile(corrupt, []byte("not-a-png"), 0600)
	if _, err := inspectQuickMsgPhotoMeta(corrupt); err == nil {
		t.Fatal("expected corrupt image to be rejected")
	}
	if _, err := inspectQuickMsgPhotoMeta(dir); err == nil {
		t.Fatal("expected directory to be rejected")
	}

	// buildQuickMsgReq wire types: 0 text-only, 1 media, 0 after RemovedMedia.
	req0 := buildQuickMsgReq(quickMsgDraft{Keyword: "hi", Text: "Chào"})
	if req0.Type != 0 || req0.Media != nil {
		t.Fatalf("expected type 0 without media: %+v", req0)
	}
	req1 := buildQuickMsgReq(quickMsgDraft{Keyword: "pic", Text: "Ảnh", Media: &quickMsgMedia{Items: []quickMsgMediaItem{meta}}})
	if req1.Type != 1 || req1.Media == nil {
		t.Fatalf("expected type 1 with media: %+v", req1)
	}
	reqRemoved := buildQuickMsgReq(quickMsgDraft{Keyword: "pic", Text: "Ảnh", Media: &quickMsgMedia{Items: []quickMsgMediaItem{meta}}, RemovedMedia: true})
	if reqRemoved.Type != 0 || reqRemoved.Media != nil {
		t.Fatalf("expected type 0 when RemovedMedia=true: %+v", reqRemoved)
	}
}

func TestQuickMsgSlashTriggerAndReplace(t *testing.T) {
	acctToolResetState(t)

	// Trigger detection at start, after whitespace, mid-sentence, rejecting URLs / mid-word / too long.
	for _, tc := range []struct {
		text   string
		cursor int
		wantOK bool
		wantQ  string
		start  int
	}{
		{"/", 1, true, "", 0},
		{"/xin", 4, true, "xin", 0},
		{"Chào bạn /gia", len("Chào bạn /gia"), true, "gia", len("Chào bạn ")},
		{"Dòng 1\n/dc", len("Dòng 1\n/dc"), true, "dc", len("Dòng 1\n")},
		{"https://zalo.me/abc", len("https://zalo.me/abc"), false, "", 0},
		{"foo/bar", 7, false, "", 0},
		{"/bad!kw", 7, false, "", 0},
		{"/" + strings.Repeat("x", 21), 22, false, "", 0},
		{"/gia tiếp theo", 4, true, "gia", 0},
	} {
		trig, ok := extractQuickMsgTrigger(tc.text, tc.cursor)
		if ok != tc.wantOK || (ok && (trig.Query != tc.wantQ || trig.StartByte != tc.start)) {
			t.Fatalf("extractQuickMsgTrigger(%q, %d) = (%+v, %v), want ok=%v q=%q start=%d",
				tc.text, tc.cursor, trig, ok, tc.wantOK, tc.wantQ, tc.start)
		}
	}

	// Empty "/" sorts by UpdatedAt (lastModified) DESC per Zalo PC pretty.js:264240-264248.
	items := []quickMsgItem{
		{ID: 1, Keyword: "alpha", Text: "Tin cũ", UpdatedAt: 100},
		{ID: 2, Keyword: "zebra", Text: "Tin mới nhất", UpdatedAt: 500},
		{ID: 3, Keyword: "gia", Text: "Bảng giá sản phẩm", UpdatedAt: 300},
		{ID: 4, Keyword: "giavip", Text: "Giá ưu đãi VIP", UpdatedAt: 200},
		{ID: 5, Keyword: "banggia", Text: "Xem giá chi tiết", UpdatedAt: 400},
	}
	bare := matchQuickMessages(items, "")
	if len(bare) != 5 || bare[0].ID != 2 || bare[1].ID != 5 || bare[2].ID != 3 || bare[3].ID != 4 || bare[4].ID != 1 {
		t.Fatalf("bare '/' must sort by UpdatedAt desc, got order: %+v", bare)
	}
	ranked := matchQuickMessages(items, "/gia")
	if len(ranked) < 3 || ranked[0].Keyword != "gia" || ranked[1].Keyword != "giavip" || ranked[2].Keyword != "banggia" {
		t.Fatalf("expected exact > prefix > substring ranking, got: %+v", ranked)
	}

	// Replacement in draftEditor preserves surrounding text, undo stack, media metadata,
	// and suppresses re-trigger when inserted text starts with "/".
	ed := draftEditor{standalone: true, editState: editState{text: "Gửi bạn /gi nhé"}}
	ed.index()
	ed.move(11, false) // right after "/gi"
	picItem := quickMsgItem{
		ID:      3,
		Keyword: "gia",
		Text:    "bảng giá 2026",
		Type:    1,
		Media:   &quickMsgMedia{Items: []quickMsgMediaItem{{FileName: "gia.png", Width: 600, Height: 800}}},
	}
	media, replaced := quickMsgReplaceInEditor(&ed, picItem)
	if !replaced || media == nil || media.FileName != "gia.png" {
		t.Fatalf("expected slash replacement with media, got replaced=%v media=%+v", replaced, media)
	}
	if ed.text != "Gửi bạn bảng giá 2026 nhé" {
		t.Fatalf("unexpected replaced draft text: %q", ed.text)
	}
	ed.key('z', true, false)
	if ed.text != "Gửi bạn /gi nhé" {
		t.Fatalf("undo did not restore original draft: %q", ed.text)
	}

	// Inserting quick message whose text starts with "/" suppresses immediate re-trigger (pretty.js:286270).
	ed = draftEditor{standalone: true, editState: editState{text: "/cmd"}}
	ed.index()
	ed.move(ed.end(), false)
	slashBody := quickMsgItem{ID: 9, Keyword: "cmd", Text: "/help"}
	_, replaced = quickMsgReplaceInEditor(&ed, slashBody)
	if !replaced || ed.text != "/help" {
		t.Fatalf("unexpected slash-body replacement: replaced=%v text=%q", replaced, ed.text)
	}
	if _, should := shouldTriggerQuickMsgSlash(ed.text, len(ed.text)); should {
		t.Fatal("expected slash re-trigger to be suppressed immediately after inserting text starting with '/'")
	}
	// Editing text clears suppression and allows "/" trigger again.
	ed.insert(" /xin")
	if trig, should := shouldTriggerQuickMsgSlash(ed.text, len(ed.text)); !should || trig.Query != "xin" {
		t.Fatalf("expected slash trigger to resume after user edit, got (%+v, %v)", trig, should)
	}
}

func TestQuickMsgCRUDAndStartupSync(t *testing.T) {
	acctToolResetState(t)

	root := t.TempDir()
	archA, err := openArchive(root, "1001")
	if err != nil {
		t.Fatalf("openArchive A: %v", err)
	}
	defer archA.close()

	type capturedReq struct {
		method string
		path   string
		params map[string]any
	}
	var mu sync.Mutex
	var reqs []capturedReq
	mode := "initial"

	clientA := acctToolMockClient(t, "1001", func(r *http.Request) (*http.Response, error) {
		p := acctToolDecryptParams(t, r)
		mu.Lock()
		reqs = append(reqs, capturedReq{method: r.Method, path: r.URL.Path, params: p})
		curMode := mode
		mu.Unlock()

		switch r.URL.Path {
		case "/api/quickmessage/list":
			switch curMode {
			case "initial":
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":3,"items":[{"id":101,"keyword":"xinchao","type":0,"message":{"title":"Xin chào!","params":""},"lastModified":1700000100000}]}}`), nil
			case "uptodate":
				return acctToolJSONResp(r, 200, `{"error_code":265,"error_message":"up to date"}`), nil
			case "empty212":
				return acctToolJSONResp(r, 200, `{"error_code":212,"error_message":"not found"}`), nil
			case "network_err":
				return nil, context.DeadlineExceeded
			case "business_err":
				return acctToolJSONResp(r, 200, `{"error_code":403,"error_message":"Chỉ dành cho tài khoản Zalo Business"}`), nil
			}
		case "/api/quickmessage/create":
			switch curMode {
			case "dup820":
				return acctToolJSONResp(r, 200, `{"error_code":820,"error_message":"Phím tắt đã được sử dụng"}`), nil
			case "invalid114":
				return acctToolJSONResp(r, 200, `{"error_code":114,"error_message":"{\"vi\":\"Từ khóa không hợp lệ\",\"en\":\"Invalid keyword\"}"}`), nil
			default:
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":4,"item":{"id":102,"keyword":"banggia","type":1,"message":{"title":"Bảng giá mới","params":""},"media":{"items":[{"type":0,"photoId":555,"fileName":"gia.png","width":800,"height":600}]}}}}`), nil
			}
		case "/api/quickmessage/update":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":5,"item":{"id":102,"keyword":"banggia","type":0,"message":{"title":"Bảng giá cập nhật","params":""}}}}`), nil
		case "/api/quickmessage/delete":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":6,"itemIds":[102]}}`), nil
		}
		t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		return nil, nil
	})

	// 1. Startup sync from version=0 + encrypted archive persistence.
	snap, ae := syncQuickMessages(t.Context(), clientA, archA, false)
	if !ae.IsZero() || snap.Version != 3 || len(snap.Items) != 1 || snap.Items[0].Keyword != "xinchao" {
		t.Fatalf("startup sync failed: snap=%+v err=%+v", snap, ae)
	}

	// 2. Simulate reopen: clear RAM cache and hydrate from encrypted archive BEFORE network.
	resetAccountToolsCache()
	online = &network{c: clientA, archive: archA}
	hydrated, st, _ := currentQuickMsgSnapshot()
	if st != toolStateReady || len(hydrated.Items) != 1 || hydrated.Version != 3 {
		t.Fatalf("reopen hydrate failed: st=%s snap=%+v", st, hydrated)
	}

	// 3. Incremental sync sends version=3 and preserves cache on error_code 265 (UP_TO_DATE).
	mu.Lock()
	mode = "uptodate"
	mu.Unlock()
	snap, ae = syncQuickMessages(t.Context(), clientA, archA, false)
	if !ae.IsZero() || len(snap.Items) != 1 || snap.Items[0].ID != 101 {
		t.Fatalf("up-to-date sync broke cache: snap=%+v err=%+v", snap, ae)
	}
	mu.Lock()
	lastParams := reqs[len(reqs)-1].params
	mu.Unlock()
	if v, ok := lastParams["version"].(float64); !ok || int(v) != 3 {
		t.Fatalf("expected incremental list version=3, got %v", lastParams)
	}

	// 4. Create with media attachment metadata -> verify decrypted wire payload.
	mu.Lock()
	mode = "create"
	mu.Unlock()
	media := &quickMsgMedia{Items: []quickMsgMediaItem{{Type: 0, PhotoID: 555, NormalURL: "https://photo.zadn.vn/gia.png", Width: 800, Height: 600}}}
	snap, created, ae := createAccountQuickMsg(t.Context(), clientA, archA, quickMsgDraft{Keyword: "/banggia", Text: "Bảng giá mới", Media: media})
	if !ae.IsZero() || created.ID != 102 || !created.hasMedia() || len(snap.Items) != 2 {
		t.Fatalf("create quick msg failed: snap=%+v item=%+v err=%+v", snap, created, ae)
	}
	mu.Lock()
	createReq := reqs[len(reqs)-1]
	mu.Unlock()
	createMsg, _ := createReq.params["message"].(map[string]any)
	if createReq.path != "/api/quickmessage/create" || createReq.params["keyword"] != "banggia" || createReq.params["title"] != nil ||
		createMsg["title"] != "Bảng giá mới" || createMsg["params"] != "" || createReq.params["type"] != float64(1) {
		t.Fatalf("unexpected create wire payload: %+v", createReq)
	}

	// 5. Update removing media -> type=0 persisted.
	snap, updated, ae := updateAccountQuickMsg(t.Context(), clientA, archA, quickMsgDraft{
		ID: 102, Keyword: "banggia", Text: "Bảng giá cập nhật", RemovedMedia: true,
	})
	if !ae.IsZero() || updated.hasMedia() || updated.Text != "Bảng giá cập nhật" || snap.Version != 5 {
		t.Fatalf("update quick msg failed: snap=%+v item=%+v err=%+v", snap, updated, ae)
	}
	mu.Lock()
	updateReq := reqs[len(reqs)-1]
	mu.Unlock()
	updateMsg, _ := updateReq.params["message"].(map[string]any)
	if updateReq.path != "/api/quickmessage/update" || updateReq.params["itemId"] != float64(102) || updateReq.params["title"] != nil ||
		updateMsg["title"] != "Bảng giá cập nhật" || updateMsg["params"] != "" || updateReq.params["type"] != float64(0) || updateReq.params["media"] != nil {
		t.Fatalf("unexpected update wire payload: %+v", updateReq)
	}

	// 6. Server error 820 duplicate & 114 localized JSON never mutate cache.
	mu.Lock()
	mode = "dup820"
	mu.Unlock()
	_, _, ae = createAccountQuickMsg(t.Context(), clientA, archA, quickMsgDraft{Keyword: "newkw", Text: "abc"})
	if ae.Kind != toolErrDuplicate {
		t.Fatalf("expected toolErrDuplicate for 820, got %+v", ae)
	}
	mu.Lock()
	mode = "invalid114"
	mu.Unlock()
	_, _, ae = createAccountQuickMsg(t.Context(), clientA, archA, quickMsgDraft{Keyword: "newkw2", Text: "abc"})
	if ae.Kind != toolErrValidation || ae.UserMessage != "Từ khóa không hợp lệ" {
		t.Fatalf("expected localized 114 validation msg, got %+v", ae)
	}

	// 7. Network error & business gating NEVER wipe cached quick messages!
	mu.Lock()
	mode = "network_err"
	mu.Unlock()
	snap, ae = syncQuickMessages(t.Context(), clientA, archA, true)
	if !ae.IsNetwork() || len(snap.Items) != 2 {
		t.Fatalf("network error must preserve 2 cached items: snap=%+v err=%+v", snap, ae)
	}
	mu.Lock()
	mode = "business_err"
	mu.Unlock()
	snap, ae = syncQuickMessages(t.Context(), clientA, archA, true)
	if !ae.IsBusinessGated() || len(snap.Items) != 2 {
		t.Fatalf("business gating must distinguish tier & preserve cache: snap=%+v err=%+v", snap, ae)
	}

	// 8. Delete item 102 -> cache updated to 1 item.
	snap, ae = deleteAccountQuickMsg(t.Context(), clientA, archA, 102)
	if !ae.IsZero() || len(snap.Items) != 1 || snap.Items[0].ID != 101 {
		t.Fatalf("delete quick msg failed: snap=%+v err=%+v", snap, ae)
	}

	// 9. Error code 212 (NOT_FOUND) maps cleanly to empty state.
	mu.Lock()
	mode = "empty212"
	mu.Unlock()
	snap, ae = syncQuickMessages(t.Context(), clientA, archA, true)
	if !ae.IsZero() || len(snap.Items) != 0 {
		t.Fatalf("code 212 should produce clean empty snapshot: snap=%+v err=%+v", snap, ae)
	}

	// 10. Strict per-account isolation: Account B cannot read Account A's archive or RAM cache.
	if _, ok := loadQuickMsgSnapshotFromArchive("2002", archA); ok {
		t.Fatal("account B read account A's persisted quick messages!")
	}
	clientB := acctToolMockClient(t, "2002", func(r *http.Request) (*http.Response, error) {
		return acctToolJSONResp(r, 200, `{"error_code":212,"error_message":"not found"}`), nil
	})
	online = &network{c: clientB, archive: archA}
	snapB, stB, _ := currentQuickMsgSnapshot()
	if len(snapB.Items) != 0 || stB != toolStateUnloaded {
		t.Fatalf("account B leaked account A RAM state: st=%s snap=%+v", stB, snapB)
	}
}

func TestQuickMsgSampleModeAndUI(t *testing.T) {
	acctToolResetState(t)
	testSampleSocial(t)
	sampleGroup(t)

	// Open manager in sample mode and create a new quick message.
	quickMessagesManager(nil)
	if sheet == nil || !strings.HasPrefix(sheet.title, "Tin nhắn nhanh") {
		t.Fatalf("expected Tin nhắn nhanh sheet, got %+v", sheet)
	}
	acctToolPickRow(t, sheet, "Tạo mới")
	if sheet == nil || sheet.title != "Tạo tin nhắn nhanh" {
		t.Fatalf("expected editor sheet, got %+v", sheet)
	}
	acctToolPickRow(t, sheet, "Phím tắt")
	sheet.input = "/ship"
	sheet.commit()
	acctToolPickRow(t, sheet, "Nội dung tin nhắn")
	sheet.input = "Miễn phí giao hàng nội thành hôm nay!"
	sheet.commit()
	sheet.commit() // opens confirmation modal
	acctToolApproveModal(t)

	// Verify persistence across RAM cache reset.
	resetAccountToolsCache()
	snap, st, _ := currentQuickMsgSnapshot()
	if st != toolStateReady {
		t.Fatalf("expected ready state in sample mode, got %s", st)
	}
	found := false
	for _, it := range snap.Items {
		if it.Keyword == "ship" && strings.Contains(it.Text, "Miễn phí giao hàng") {
			found = true
		}
	}
	if !found {
		t.Fatalf("created sample quick message not persisted: %+v", snap.Items)
	}

	// Open inline slash popover and insert into active draft.
	draft = "Chào bạn /sh"
	editor = draftEditor{}
	e := currentDraft()
	e.move(e.end(), false)
	quickMessageSlashPicker("/sh")
	if !quickPop.open || quickPop.kind != "slash" || len(quickPop.items) == 0 || quickPop.items[0].Keyword != "ship" {
		t.Fatalf("slash picker did not open inline .qrs-popover cleanly: open=%v kind=%q items=%+v", quickPop.open, quickPop.kind, quickPop.items)
	}
	if !commitQuickMsgItem(0) || currentDraft().text != "Chào bạn Miễn phí giao hàng nội thành hôm nay!" {
		t.Fatalf("slash picker did not replace draft cleanly: %q", currentDraft().text)
	}
}

// ============================================================================
// F-112 & F-050: Receive-Money / Bank Transfer Card Tests
// ============================================================================

func TestTransferCardBankConfigSearchAndValidation(t *testing.T) {
	rawBanks := json.RawMessage(`[
		{"bin":970436,"short_name":"Vietcombank","name":"Ngân hàng TMCP Ngoại thương Việt Nam","name_eng":"Vietcombank","logo":"https://cdn.example.com/vcb.png","search_key_word":"VCB|Vietcombank|Ngoai thuong"},
		{"bin":970418,"short_name":"BIDV","name":"Ngân hàng TMCP Đầu tư và Phát triển Việt Nam","name_eng":"BIDV","logo":"https://cdn.example.com/bidv.png","search_key_word":"BIDV|Dau tu"},
		{"bin":970407,"short_name":"Techcombank","name":"Ngân hàng TMCP Kỹ Thương Việt Nam","name_eng":"Techcombank","logo":"https://cdn.example.com/tcb.png","search_key_word":"TCB|Techcombank|Ky thuong"}
	]`)
	banks, err := decodeBankConfig(rawBanks)
	if err != nil || len(banks) != 3 {
		t.Fatalf("decodeBankConfig: len=%d err=%v", len(banks), err)
	}

	// Search scoring: exact ("VCB") -> Vietcombank; Vietnamese folded ("đầu tư") -> BIDV; BIN lookup -> Techcombank.
	if res := searchBanks(banks, "vcb"); len(res) == 0 || res[0].BIN != 970436 {
		t.Fatalf("search 'vcb' failed: %+v", res)
	}
	if res := searchBanks(banks, "đầu tư"); len(res) == 0 || res[0].BIN != 970418 {
		t.Fatalf("search 'đầu tư' failed: %+v", res)
	}
	if res := searchBanks(banks, "970407"); len(res) == 0 || res[0].BIN != 970407 {
		t.Fatalf("search by BIN failed: %+v", res)
	}

	// Account decoding & enrichment from bank config.
	rawAccts := json.RawMessage(`{"total":2,"hasMore":false,"myBanks":[{"account_id":502,"bin":970418,"bank_number":"222333444","holder_name":"TRAN VAN B","is_default":false},{"account_id":501,"bin":970436,"bank_number":"0123456789","holder_name":"NGUYEN VAN A","is_default":true}]}`)
	accts, total, hasMore, err := decodeTransferAccounts(rawAccts)
	if err != nil || total != 2 || hasMore || len(accts) != 2 {
		t.Fatalf("decodeTransferAccounts: accts=%+v total=%d hasMore=%v err=%v", accts, total, hasMore, err)
	}
	// Default account must sort first.
	if !accts[0].IsDefault || accts[0].AccountID != 501 {
		t.Fatalf("default account did not sort first: %+v", accts)
	}
	enriched := enrichTransferAccounts(accts, banks)
	if enriched[0].BankName != "Vietcombank" || enriched[0].BankLogo != "https://cdn.example.com/vcb.png" {
		t.Fatalf("enrichment failed: %+v", enriched[0])
	}

	// Validation rules (exact Zalo PC regex & limits).
	num, holder, err := validateBankAccountInput(970436, " 0123456789 ", " nguyen van an ")
	if err != nil || num != "0123456789" || holder != "NGUYEN VAN AN" {
		t.Fatalf("valid bank input rejected: num=%q holder=%q err=%v", num, holder, err)
	}
	for _, tc := range []struct {
		name   string
		bin    int
		num    string
		holder string
	}{
		{"missing bin", 0, "0123456789", "NGUYEN VAN AN"},
		{"empty num", 970436, "", "NGUYEN VAN AN"},
		{"num too long", 970436, strings.Repeat("1", 20), "NGUYEN VAN AN"},
		{"num with space", 970436, "0123 4567", "NGUYEN VAN AN"},
		{"num with dash", 970436, "0123-4567", "NGUYEN VAN AN"},
		{"holder too short", 970436, "0123456789", "ABCD"},
		{"holder too long", 970436, "0123456789", strings.Repeat("A", 51)},
		{"holder double space", 970436, "0123456789", "NGUYEN  VAN AN"},
		{"holder accents", 970436, "0123456789", "NGUYỄN VĂN AN"},
		{"holder symbol", 970436, "0123456789", "NGUYEN@AN"},
	} {
		if _, _, err := validateBankAccountInput(tc.bin, tc.num, tc.holder); err == nil {
			t.Fatalf("validation case %q should have failed", tc.name)
		}
	}
}

func TestTransferCardNoAutoTransferAndSendWire(t *testing.T) {
	acctToolResetState(t)

	var calls atomic.Int32
	var mu sync.Mutex
	var payloads []map[string]any

	client := acctToolMockClient(t, "1001", func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/api/transfer/card" {
			t.Fatalf("unexpected route: %s %s", r.Method, r.URL.Path)
		}
		mu.Lock()
		payloads = append(payloads, acctToolDecryptParams(t, r))
		mu.Unlock()
		return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"msgId":"9007199254749999"}}`), nil
	})

	bank := &bankConfigItem{BIN: 970436, ShortName: "Vietcombank", Logo: "https://cdn.example.com/vcb.png"}
	acct := bankAccountItem{AccountID: 501, BIN: 970436, BankName: "Vietcombank", BankNumber: "0123456789", HolderName: "NGUYEN VAN A", IsDefault: true}

	// CRITICAL SAFETY GUARD: Confirmed=false MUST reject with ZERO HTTP calls!
	_, ae := sendTransferCard(t.Context(), client, transferSendCardReq{
		Account:   acct,
		Bank:      bank,
		ThreadID:  "u8801",
		IsGroup:   false,
		Confirmed: false,
	})
	if ae.IsZero() || !errors.Is(ae.Raw, errTransferConfirmRequired) {
		t.Fatalf("expected errTransferConfirmRequired when Confirmed=false, got %+v", ae)
	}
	if calls.Load() != 0 {
		t.Fatalf("CRITICAL: unconfirmed sendTransferCard made %d HTTP calls!", calls.Load())
	}

	// Confirmed 1-1 direct send -> destType=0, "u" stripped.
	res1, ae := sendTransferCard(t.Context(), client, transferSendCardReq{
		Account:     acct,
		Bank:        bank,
		ThreadID:    "u8801",
		IsGroup:     false,
		CliMsgID:    "1700000001001",
		TimestampMS: 1700000001000,
		Note:        "Thanh toán đơn #42",
		Confirmed:   true,
	})
	if !ae.IsZero() || calls.Load() != 1 {
		t.Fatalf("direct confirmed send failed: ae=%+v calls=%d", ae, calls.Load())
	}

	// Confirmed group send -> destType=1, "g" stripped.
	_, ae = sendTransferCard(t.Context(), client, transferSendCardReq{
		Account:     acct,
		Bank:        bank,
		ThreadID:    "g9902",
		IsGroup:     true,
		CliMsgID:    "1700000002002",
		TimestampMS: 1700000002000,
		Confirmed:   true,
	})
	if !ae.IsZero() || calls.Load() != 2 {
		t.Fatalf("group confirmed send failed: ae=%+v calls=%d", ae, calls.Load())
	}

	mu.Lock()
	defer mu.Unlock()
	p0, p1 := payloads[0], payloads[1]
	if int(p0["binBank"].(float64)) != 970436 || p0["numAccBank"] != "0123456789" || p0["nameAccBank"] != "NGUYEN VAN A" ||
		p0["destUid"] != "8801" || int(p0["destType"].(float64)) != 0 || p0["cliMsgId"] != "1700000001001" || p0["tsMsg"] != "1700000001000" {
		t.Fatalf("direct /api/transfer/card payload mismatch: %+v", p0)
	}
	if p1["destUid"] != "9902" || int(p1["destType"].(float64)) != 1 {
		t.Fatalf("group /api/transfer/card payload mismatch: %+v", p1)
	}

	// F-050 canonical TransferCard payload round-trip through internal/inbox.
	var payloadMap map[string]any
	if err := json.Unmarshal(res1.Payload, &payloadMap); err != nil {
		t.Fatalf("unmarshal F-050 payload: %v", err)
	}
	if auto, ok := payloadMap["autoTransfer"].(bool); !ok || auto {
		t.Fatalf("F-050 payload must explicitly set autoTransfer=false, got %v", payloadMap["autoTransfer"])
	}
	extra := inbox.Extra{Type: inbox.MsgTypeTransfer, Payload: res1.Payload}
	card := extra.Card(inbox.Message{Text: "Thông tin tài khoản nhận tiền"})
	if card.Transfer == nil {
		t.Fatalf("inbox.Extra.Card did not parse TransferCard from payload %s", string(res1.Payload))
	}
	if card.Transfer.AccountID != "501" || card.Transfer.BankBIN != "970436" || card.Transfer.BankName != "Vietcombank" ||
		card.Transfer.AccountNumber != "0123456789" || card.Transfer.HolderName != "NGUYEN VAN A" || card.Transfer.Note != "Thanh toán đơn #42" {
		t.Fatalf("F-050 TransferCard round-trip mismatch: %+v", card.Transfer)
	}
}

func TestTransferCardCRUDDefaultGuardAndPersistence(t *testing.T) {
	acctToolResetState(t)

	root := t.TempDir()
	arch, err := openArchive(root, "3003")
	if err != nil {
		t.Fatalf("openArchive: %v", err)
	}
	defer arch.close()

	var mu sync.Mutex
	var routes []string
	var lastDelete map[string]any
	var lastCreate map[string]any
	var lastUpdate map[string]any
	syncMode := "ok"

	client := acctToolMockClient(t, "3003", func(r *http.Request) (*http.Response, error) {
		p := acctToolDecryptParams(t, r)
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mode := syncMode
		mu.Unlock()

		switch r.URL.Path {
		case "/api/transfer/conf":
			if mode == "net_err" {
				return nil, context.DeadlineExceeded
			}
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":[{"bin":970436,"short_name":"Vietcombank","name":"VCB","logo":"https://cdn.example.com/vcb.png","search_key_word":"VCB"},{"bin":970422,"short_name":"MBBank","name":"MB","logo":"https://cdn.example.com/mb.png","search_key_word":"MB"}]}`), nil
		case "/api/transfer/list":
			switch mode {
			case "net_err":
				return nil, context.DeadlineExceeded
			case "biz_err":
				return acctToolJSONResp(r, 200, `{"error_code":15310,"error_message":"Tính năng không khả dụng cho tài khoản này"}`), nil
			default:
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"total":1,"hasMore":false,"myBanks":[{"account_id":901,"bin":970436,"bank_number":"0123456789","holder_name":"LE VAN C","is_default":true}]}}`), nil
			}
		case "/api/transfer/create":
			mu.Lock()
			lastCreate = p
			mu.Unlock()
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"account_id":902,"bin":970422,"bank_number":"9988776655","holder_name":"LE VAN C","is_default":false}}`), nil
		case "/api/transfer/update":
			mu.Lock()
			lastUpdate = p
			mu.Unlock()
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
		case "/api/transfer/delete":
			mu.Lock()
			lastDelete = p
			mu.Unlock()
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
		}
		t.Fatalf("unexpected route: %s %s", r.Method, r.URL.Path)
		return nil, nil
	})

	// 1. Startup sync (GetConfig + ListAccounts) + archive persistence.
	snap, ae := syncTransferAccounts(t.Context(), client, arch)
	if !ae.IsZero() || len(snap.Banks) != 2 || len(snap.Accounts) != 1 || snap.Accounts[0].BankName != "Vietcombank" {
		t.Fatalf("syncTransferAccounts failed: snap=%+v err=%+v", snap, ae)
	}

	// 2. CreateAccount -> inserted right below default account.
	snap, created, ae := createTransferAccount(t.Context(), client, arch, 970422, "9988776655", "le van c")
	if !ae.IsZero() || created.AccountID != 902 || len(snap.Accounts) != 2 || !snap.Accounts[0].IsDefault || snap.Accounts[1].AccountID != 902 {
		t.Fatalf("createTransferAccount failed: snap=%+v created=%+v err=%+v", snap, created, ae)
	}
	if int(lastCreate["bin"].(float64)) != 970422 || lastCreate["bank_number"] != "9988776655" || lastCreate["holder_name"] != "LE VAN C" || lastCreate["language"] != "vi" {
		t.Fatalf("unexpected /api/transfer/create payload: %+v", lastCreate)
	}

	// 3. UpdateAccount -> updates cached & archived record.
	snap, updated, ae := updateTransferAccount(t.Context(), client, arch, 902, 970422, "1122334455", "le van cuong")
	if !ae.IsZero() || updated.BankNumber != "1122334455" || updated.HolderName != "LE VAN CUONG" {
		t.Fatalf("updateTransferAccount failed: updated=%+v err=%+v", updated, ae)
	}
	if int64(lastUpdate["account_id"].(float64)) != 902 || lastUpdate["bank_number"] != "1122334455" || lastUpdate["holder_name"] != "LE VAN CUONG" {
		t.Fatalf("unexpected /api/transfer/update payload: %+v", lastUpdate)
	}

	// 4. Default-account delete guard when len(accounts) > 1: MUST block client-side with ZERO HTTP call!
	mu.Lock()
	beforeCount := len(routes)
	mu.Unlock()
	snap, ae = deleteTransferAccount(t.Context(), client, arch, snap.Accounts[0])
	if !errors.Is(ae.Raw, errCannotDeleteDefaultBank) {
		t.Fatalf("expected errCannotDeleteDefaultBank, got %+v", ae)
	}
	mu.Lock()
	afterCount := len(routes)
	mu.Unlock()
	if afterCount != beforeCount {
		t.Fatalf("default-account guard should not hit network; routes grew %d -> %d", beforeCount, afterCount)
	}

	// 5. Delete non-default account 902 succeeds, then deleting sole default account 901 succeeds.
	snap, ae = deleteTransferAccount(t.Context(), client, arch, snap.Accounts[1])
	if !ae.IsZero() || len(snap.Accounts) != 1 || int64(lastDelete["account_id"].(float64)) != 902 || lastDelete["is_default"] != false {
		t.Fatalf("delete non-default failed: snap=%+v lastDelete=%+v err=%+v", snap, lastDelete, ae)
	}

	// 6. Reopen persistence & account isolation check before deleting last account.
	resetAccountToolsCache()
	online = &network{c: client, archive: arch}
	reloaded, st, _ := currentTransferSnapshot()
	if st != toolStateReady || len(reloaded.Accounts) != 1 || reloaded.Accounts[0].AccountID != 901 {
		t.Fatalf("transfer archive reopen failed: st=%s snap=%+v", st, reloaded)
	}
	if _, ok := loadTransferSnapshotFromArchive("9999", arch); ok {
		t.Fatal("other account read account 3003's bank accounts!")
	}

	// 7. Network & business errors preserve cached bank accounts!
	mu.Lock()
	syncMode = "net_err"
	mu.Unlock()
	snap, ae = syncTransferAccounts(t.Context(), client, arch)
	if !ae.IsNetwork() || len(snap.Accounts) != 1 {
		t.Fatalf("network error wiped bank cache: snap=%+v err=%+v", snap, ae)
	}
	mu.Lock()
	syncMode = "biz_err"
	mu.Unlock()
	snap, ae = syncTransferAccounts(t.Context(), client, arch)
	if !ae.IsBusinessGated() || len(snap.Accounts) != 1 {
		t.Fatalf("business gating did not classify/preserve cache: snap=%+v err=%+v", snap, ae)
	}

	// 8. Sole remaining default account CAN be deleted.
	snap, ae = deleteTransferAccount(t.Context(), client, arch, snap.Accounts[0])
	if !ae.IsZero() || len(snap.Accounts) != 0 || lastDelete["is_default"] != true {
		t.Fatalf("delete sole default account failed: snap=%+v lastDelete=%+v err=%+v", snap, lastDelete, ae)
	}
}

func TestTransferCardUIConfirmationGate(t *testing.T) {
	acctToolResetState(t)

	var sendCalls atomic.Int32
	client := acctToolMockClient(t, "4004", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/transfer/conf":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":[{"bin":970436,"short_name":"Vietcombank","name":"VCB"}]}`), nil
		case "/api/transfer/list":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"total":1,"myBanks":[{"account_id":701,"bin":970436,"bank_number":"0987654321","holder_name":"PHAM VAN D","is_default":true}]}}`), nil
		case "/api/transfer/card":
			sendCalls.Add(1)
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"msgId":"777777"}}`), nil
		}
		t.Fatalf("unexpected route: %s", r.URL.Path)
		return nil, nil
	})

	var wg sync.WaitGroup
	online = &network{c: client, ctx: t.Context(), wg: &wg}
	groups = &groupView{rows: []inbox.Row{{ID: "u555", Direct: true}}, order: []int{0}}
	people = []thread{{name: "Minh Anh"}}
	selected = 0

	transferCardPicker(0, nil)
	if sheet == nil || sheet.title != "Gửi nhanh số tài khoản" {
		t.Fatalf("expected transferCardPicker sheet, got %+v", sheet)
	}
	acctToolWaitSheet(t, sheet)

	// Clicking an account row MUST open explicit confirmation modal and make ZERO send calls!
	acctToolPickRow(t, sheet, "0987654321 · Mặc định")
	if modalTitle != "Gửi thẻ tài khoản nhận tiền" || modalAction == nil {
		t.Fatalf("expected explicit confirmation modal, got title=%q", modalTitle)
	}
	if !strings.Contains(modalText, "Minh Anh") || !strings.Contains(modalText, "0987654321") || !strings.Contains(modalText, "không tự động thực hiện giao dịch chuyển tiền") {
		t.Fatalf("confirmation modal missing recipient/account/no-auto-transfer disclaimer: %q", modalText)
	}
	if sendCalls.Load() != 0 {
		t.Fatalf("CRITICAL: sendTransferCard fired before confirmation! calls=%d", sendCalls.Load())
	}

	// Canceling confirmation MUST keep sendCalls == 0.
	acctToolCancelModal(t)
	wg.Wait()
	if sendCalls.Load() != 0 {
		t.Fatalf("CRITICAL: canceled confirmation still sent card! calls=%d", sendCalls.Load())
	}

	// Re-picking and explicitly confirming MUST invoke /api/transfer/card exactly once.
	acctToolPickRow(t, sheet, "0987654321 · Mặc định")
	picker := sheet
	acctToolApproveModal(t)
	acctToolWaitSheet(t, picker)
	wg.Wait()
	if sendCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 send after explicit confirmation, got %d", sendCalls.Load())
	}

	// Read-only F-050 detail modal shows info + copy/VietQR actions and never sends anything.
	card := buildTransferCardData(bankAccountItem{AccountID: 701, BIN: 970436, BankName: "Vietcombank", BankNumber: "0987654321", HolderName: "PHAM VAN D"}, nil, "")
	transferCardDetailSheet(card, nil)
	if !bizOverlayOpen() || bizModals.kind != bizModalTransferDetail || bizModals.trCard.AccountNumber != "0987654321" {
		t.Fatalf("expected consolidated transfer detail modal, got open=%v kind=%v card=%+v", bizOverlayOpen(), bizModals.kind, bizModals.trCard)
	}
	if buildVietQRPayload(bizModals.trCard) == "" {
		t.Fatal("expected scannable VietQR payload on consolidated transfer detail modal")
	}
	closeBizModals()
	if sendCalls.Load() != 1 {
		t.Fatalf("viewing F-050 detail modal triggered unexpected send calls: %d", sendCalls.Load())
	}
}

// ============================================================================
// Permission / Service-Tier Gating & Account Tools Tests
// ============================================================================

func TestAccountToolErrorClassification(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantKind accountToolErrKind
		wantSub  string
	}{
		{"nil", nil, toolErrNone, ""},
		{"business 403", &zalo.APIError{ErrorCode: 403, Message: "Forbidden"}, toolErrBusinessRequired, "Business"},
		{"business 821", &zalo.APIError{ErrorCode: 821, Message: "feature disabled"}, toolErrBusinessRequired, ""},
		{"zcloud 835", &zalo.APIError{ErrorCode: 835, Message: "not supported"}, toolErrBusinessRequired, ""},
		{"transfer 15310", &zalo.APIError{ErrorCode: 15310, Message: "unsupported"}, toolErrBusinessRequired, ""},
		{"unsupported sentinel", zalo.ErrUnsupportedOperation, toolErrBusinessRequired, "Business"},
		{"business text", &zalo.APIError{ErrorCode: 999, Message: "Tài khoản chưa nâng cấp gói zBusiness"}, toolErrBusinessRequired, "zBusiness"},
		{"network deadline", context.DeadlineExceeded, toolErrNetwork, "Không có mạng"},
		{"network net.Error", acctToolTimeoutErr{}, toolErrNetwork, "Không có mạng"},
		{"network url.Error", &url.Error{Op: "Post", URL: "https://mock.invalid", Err: io.EOF}, toolErrNetwork, "Không có mạng"},
		{"session 604", &zalo.APIError{ErrorCode: 604, Message: "expired"}, toolErrSessionExpired, "hết hạn"},
		{"session 401", &zalo.APIError{ErrorCode: 401, Message: "unauthorized"}, toolErrSessionExpired, "hết hạn"},
		{"session sentinel", zalo.ErrSessionExpired, toolErrSessionExpired, "hết hạn"},
		{"rate limit 112", &zalo.APIError{ErrorCode: 112}, toolErrRateLimited, "quá nhanh"},
		{"rate limit 18012", &zalo.APIError{ErrorCode: zalo.CodeRateLimitExceeded}, toolErrRateLimited, "quá nhanh"},
		{"duplicate 820", &zalo.APIError{ErrorCode: 820}, toolErrDuplicate, "đã được sử dụng"},
		{"localized 114", &zalo.APIError{ErrorCode: 114, Message: `{"vi":"Tham số sai","en":"Bad param"}`}, toolErrValidation, "Tham số sai"},
		{"missing 111", &zalo.APIError{ErrorCode: 111}, toolErrValidation, "không hợp lệ"},
		{"thread limit 277", &zalo.APIError{ErrorCode: 277}, toolErrValidation, "giới hạn"},
		{"not found 212", &zalo.APIError{ErrorCode: 212}, toolErrNotFound, ""},
		{"up to date 265", &zalo.APIError{ErrorCode: 265}, toolErrUpToDate, ""},
		{"server outdate 266", &zalo.APIError{ErrorCode: 266}, toolErrUpToDate, ""},
		{"confirm guard", errTransferConfirmRequired, toolErrValidation, "xác nhận"},
		{"default delete guard", errCannotDeleteDefaultBank, toolErrValidation, "mặc định"},
		{"generic 500", &zalo.APIError{ErrorCode: 500, Message: "internal"}, toolErrServer, "internal"},
	}
	for _, tc := range cases {
		ae := classifyAccountToolError(tc.err)
		if ae.Kind != tc.wantKind {
			t.Errorf("%s: got kind=%s (%+v), want %s", tc.name, ae.Kind, ae, tc.wantKind)
		}
		if tc.wantSub != "" && !strings.Contains(ae.UserMessage, tc.wantSub) {
			t.Errorf("%s: UserMessage %q missing %q", tc.name, ae.UserMessage, tc.wantSub)
		}
		if tc.wantKind == toolErrBusinessRequired && ae.IsNetwork() {
			t.Errorf("%s: business error misclassified as network", tc.name)
		}
		if tc.wantKind == toolErrNetwork && ae.IsBusinessGated() {
			t.Errorf("%s: network error misclassified as business", tc.name)
		}
	}
}

func TestAccountToolGatingPreloadTranslateAndProfile(t *testing.T) {
	acctToolResetState(t)

	// 1. Validate Translate language pair rules (pretty.js:486349-486354).
	if defaultTranslatePair != "en:vi" {
		t.Fatalf("defaultTranslatePair = %q, want en:vi", defaultTranslatePair)
	}
	for _, okPair := range [][2]string{{"en", "vi"}, {"zh-hans", "vi"}, {"zh-hant", "vi"}, {"ko", "vi"}, {"vi", "en"}, {"vi", "zh-hans"}, {"vi", "ko"}, {"", "vi"}} {
		if !isValidTranslatePair(okPair[0], okPair[1]) {
			t.Errorf("expected pair %v to be valid", okPair)
		}
	}
	for _, badPair := range [][2]string{{"en", "ko"}, {"ko", "en"}, {"en", "zh-hans"}, {"fr", "vi"}, {"vi", "jp"}} {
		if isValidTranslatePair(badPair[0], badPair[1]) {
			t.Errorf("expected pair %v to be invalid", badPair)
		}
	}

	// 2. Startup preload + BlockSharing guard on Translate + Business vs Network UI status separation.
	root := t.TempDir()
	arch, err := openArchive(root, "5005")
	if err != nil {
		t.Fatalf("openArchive: %v", err)
	}
	defer arch.close()

	var translateCalls atomic.Int32
	blockSharingEnabled := true
	qmMode := "ok"
	translateMode := "ok"

	client := acctToolMockClient(t, "5005", func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/quickmessage/list":
			switch qmMode {
			case "ok":
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":1,"items":[{"id":1,"keyword":"hi","type":0,"message":{"title":"Chào bạn"}}]}}`), nil
			case "business":
				return acctToolJSONResp(r, 200, `{"error_code":403,"error_message":"Chỉ dành cho Zalo Business"}`), nil
			case "network":
				return nil, context.DeadlineExceeded
			}
		case "/api/transfer/conf":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":[{"bin":970436,"short_name":"Vietcombank"}]}`), nil
		case "/api/transfer/list":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"total":1,"myBanks":[{"account_id":1,"bin":970436,"bank_number":"123456","holder_name":"TEST USER","is_default":true}]}}`), nil
		case "/api/conv/blocksharing/getConvers":
			if blockSharingEnabled {
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"convers":[{"destId":"88","isGroup":false,"isEnabled":true}]}}`), nil
			}
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"convers":[{"destId":"88","isGroup":false,"isEnabled":false}]}}`), nil
		case "/api/aifeatures/translate/v1/manual":
			translateCalls.Add(1)
			switch translateMode {
			case "business":
				return acctToolJSONResp(r, 200, `{"error_code":835,"error_message":"ZCloud not supported"}`), nil
			case "network":
				return nil, context.DeadlineExceeded
			default:
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"translatedText":"Xin chào thế giới"}}`), nil
			}
		case "/api/social/profile/me-v2":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"userId":"5005","displayName":"Nguyễn Lan","zaloName":"Nguyễn Lan","avatar":"https://cdn.example.com/me.jpg","status":"Đang làm việc"}}`), nil
		}
		t.Fatalf("unexpected route: %s %s", r.Method, r.URL.Path)
		return nil, nil
	})

	qSnap, tSnap, qErr, tErr := preloadAccountTools(t.Context(), client, arch)
	if !qErr.IsZero() || !tErr.IsZero() || len(qSnap.Items) != 1 || len(tSnap.Accounts) != 1 {
		t.Fatalf("preloadAccountTools failed: q=%+v(%+v) t=%+v(%+v)", qSnap, qErr, tSnap, tErr)
	}

	var wg sync.WaitGroup
	online = &network{c: client, archive: arch, ctx: t.Context(), wg: &wg}
	groups = &groupView{rows: []inbox.Row{{ID: "u88", Direct: true}}, order: []int{0}}
	people = []thread{{name: "Khách hàng"}}
	selected = 0

	// QuickMessages UI distinguishes business gating vs network error while keeping cached row.
	qmMode = "business"
	quickMessagesManager(nil)
	acctToolWaitSheet(t, sheet)
	if !strings.Contains(sheet.status, "Business") {
		t.Fatalf("expected Business tier status in quickMessagesManager, got %q", sheet.status)
	}
	qmMode = "network"
	quickMessagesManager(nil)
	acctToolWaitSheet(t, sheet)
	if sheet.status != msgNetworkConnectionError {
		t.Fatalf("expected network error status in quickMessagesManager, got %q", sheet.status)
	}
	// Cached "/hi" row must still be present after network failure.
	foundHi := false
	for _, r := range sheet.rows {
		if r.title == "/hi" {
			foundHi = true
		}
	}
	if !foundHi {
		t.Fatal("cached quick message /hi was wiped on network error")
	}

	// Translate blocked on BlockSharing thread -> ZERO manual translate calls!
	translateMenu("Hello world")
	trSheet := sheet
	acctToolPickRow(t, trSheet, "Tiếng Việt")
	acctToolApproveModal(t)
	acctToolWaitSheet(t, trSheet)
	if trSheet.status != msgBlockSharingActionBlocked || translateCalls.Load() != 0 {
		t.Fatalf("BlockSharing did not block translate: status=%q calls=%d", trSheet.status, translateCalls.Load())
	}

	// Disable BlockSharing -> verify Translate separates business 835 vs network error vs success.
	blockSharingEnabled = false
	translateMode = "business"
	translateMenu("Hello world")
	trSheet = sheet
	acctToolPickRow(t, trSheet, "Tiếng Việt")
	acctToolApproveModal(t)
	acctToolWaitSheet(t, trSheet)
	if !strings.Contains(trSheet.status, "Business") {
		t.Fatalf("translate 835 should report business tier error, got %q", trSheet.status)
	}

	translateMode = "network"
	translateMenu("Hello world")
	trSheet = sheet
	acctToolPickRow(t, trSheet, "Tiếng Việt")
	acctToolApproveModal(t)
	acctToolWaitSheet(t, trSheet)
	if trSheet.status != msgNetworkConnectionError {
		t.Fatalf("translate network error mismatch: %q", trSheet.status)
	}

	// Retired myProfile() routes cleanly to native 400px Self Profile modal (openSelfProfile).
	social = nil
	dismissSheet()
	myProfile()
	if social == nil || social.mode != "profile" || !social.profileSelf {
		t.Fatalf("expected retired myProfile() to open native self profile modal, got social=%+v", social)
	}
	social = nil
	wg.Wait()

	// Sample myProfile() also routes cleanly to native self profile modal.
	online = nil
	testSampleSocial(t)
	sampleGroup(t)
	social = nil
	myProfile()
	if social == nil || social.mode != "profile" || !social.profileSelf || social.profile == nil || social.profile.DisplayName == "" {
		t.Fatalf("expected sample myProfile() to open native self profile modal, got social=%+v", social)
	}
	social = nil

	// Regression check on privacySetting helper.
	if v, ok := privacySetting(json.RawMessage(`{"convers":[{"destId":"88","isGroup":false,"ttl":86400000}]}`), "88", false, "ttl"); !ok || v != 86400000 {
		t.Fatalf("privacySetting ttl failed: v=%d ok=%v", v, ok)
	}
}
