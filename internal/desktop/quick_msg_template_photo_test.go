package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestQuickMsgTemplateCreateAndReplacePhotoSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	acctToolResetState(t)
	resetComposerP6BState(t)
	live = false
	initSDL(true)
	defer shutdown()
	local, live = nil, true
	dir := t.TempDir()
	first := acctToolMakePNGFile(t, dir, "secret-source.png", 994, 187)
	second := acctToolMakePNGFile(t, dir, "replacement.png", 53, 91)
	chosen := first
	oldPick := pickQuickMsgPhoto
	defer func() { pickQuickMsgPhoto = oldPick }()
	pickQuickMsgPhoto = func(photo bool) (string, error) {
		if !photo {
			t.Error("not a photo picker")
		}
		return chosen, nil
	}
	var sequence []string
	var uploadCount int
	var bodies []map[string]any
	client := acctToolMockClient(t, "1001", func(r *http.Request) (*http.Response, error) {
		sequence = append(sequence, r.URL.Path)
		switch r.URL.Path {
		case "/api/product/upload/photo":
			uploadCount++
			f, h, e := r.FormFile("chunkContent")
			if e != nil {
				return nil, e
			}
			defer f.Close()
			data, e := io.ReadAll(f)
			if e != nil {
				return nil, e
			}
			expected, e := os.ReadFile(chosen)
			if e != nil || !bytes.Equal(data, expected) || strings.ContainsAny(h.Filename, "/\\:") || strings.Contains(h.Filename, "secret-source") {
				t.Error("upload included a local filename/path or wrong bytes")
			}
			body := fmt.Sprintf(`{"photoId":"%d","desc":"Ảnh mẫu","thumbUrl":"https://photo.zadn.vn/%d-thumb.jpg","normalUrl":"https://photo.zadn.vn/%d.jpg","hdUrl":"https://photo.zadn.vn/%d-hd.jpg","rawUrl":"https://photo.zadn.vn/%d-raw.png"}`, 700+uploadCount, uploadCount, uploadCount, uploadCount, uploadCount)
			if uploadCount == 1 {
				body = `{"urlRes":{"fileAsync":` + body + `}}`
			}
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":`+body+`}`), nil
		case "/api/quickmessage/create", "/api/quickmessage/update":
			params := acctToolDecryptParams(t, r)
			bodies = append(bodies, params)
			if r.Method != "GET" {
				t.Error("mutation must use GET")
			}
			return acctToolJSONResp(r, 200, fmt.Sprintf(`{"error_code":0,"data":{"version":%d,"item":{"id":81,"keyword":"bang","message":{"title":"Bảng giá"},"media":{"items":[{"type":0,"photoId":%d}]}}}}`, len(bodies), 700+uploadCount)), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	})
	arch, err := openArchive(t.TempDir(), "1001")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	var wg sync.WaitGroup
	online = &network{ctx: t.Context(), c: client, wg: &wg, archive: arch, hidden: knownHiddenState()}
	defer wg.Wait()
	pick := func(label string) {
		t.Helper()
		sheet.draw()
		b := sheet.bounds()
		for i, row := range sheet.rows {
			if row.title == label {
				clickOpts(b.x+64, b.y+b.start+sheetRowH*i+sheetRowH/2, 1, false)
				return
			}
		}
		t.Fatalf("missing action %q on %s", label, sheet.title)
	}
	save := func() {
		t.Helper()
		d := sheet
		d.draw()
		b := d.bounds()
		primary := d.footerMetrics(b).primary
		clickOpts(b.x+int(primary.X+primary.W/2), b.y+int(primary.Y+primary.H/2), 1, false)
		if modalAction == nil {
			t.Fatalf("missing confirmation: %q", d.status)
		}
		clickOpts((W-430)/2+365, (H+modalHeight())/2-35, 1, false)
		acctToolWaitSheet(t, d)
		wg.Wait()
		if sheet != nil {
			t.Fatalf("save did not complete: %q", d.status)
		}
	}
	var previous *quickMsgMedia
	for i, tc := range []struct {
		path, label string
		w, h        int
	}{{first, "Thêm ảnh", 994, 187}, {second, "Đổi ảnh", 53, 91}} {
		chosen = tc.path
		d := quickMsgDraft{Keyword: "bang", Text: "Bảng giá", Media: previous}
		if i == 1 {
			d.ID = 81
		}
		quickMessageEditor(d, nil)
		pick(tc.label)
		if uploadCount != i || len(bodies) != i {
			t.Fatal("file was sent before approval")
		}
		save()
		if uploadCount != i+1 || len(bodies) != i+1 {
			t.Fatalf("save reported success with incomplete requests: %v", sequence)
		}
		params := bodies[i]
		wire, _ := json.Marshal(params["media"])
		m := parseQuickMsgMedia(wire)
		if m == nil || len(m.Items) != 1 {
			t.Fatalf("missing media: %s", wire)
		}
		photo := m.Items[0]
		if photo.PhotoID != int64(701+i) || photo.RawURL != fmt.Sprintf("https://photo.zadn.vn/%d-hd.jpg", i+1) || photo.Width != tc.w || photo.Height != tc.h || photo.PreviewThumb != photo.ThumbURL || photo.ThumbURL == "" || photo.NormalURL == "" || photo.HDURL == "" || photo.Title != "Ảnh mẫu" || bytes.Contains(wire, []byte(filepath.Base(chosen))) || bytes.Contains(wire, []byte("fileName")) {
			t.Fatalf("unexpected saved photo: %s", wire)
		}
		msg, _ := params["message"].(map[string]any)
		if msg["title"] != "Bảng giá" || msg["params"] != "" || params["title"] != nil || params["type"] != float64(1) || i == 1 && params["itemId"] != float64(81) {
			t.Fatalf("wrong item payload %v", params)
		}
		saved, ok := loadQuickMsgSnapshotFromArchive(client.SelfID(), arch)
		if !ok || len(saved.Items) != 1 || !saved.Items[0].hasMedia() || saved.Items[0].firstMedia().RawURL != photo.RawURL {
			t.Fatalf("photo unavailable after restart: %+v", saved)
		}
		previous = saved.Items[0].Media
	}
	if !slices.Equal(sequence, []string{"/api/product/upload/photo", "/api/quickmessage/create", "/api/product/upload/photo", "/api/quickmessage/update"}) {
		t.Fatalf("wire order %v", sequence)
	}
	t.Logf("confirmed separate photo uploads: %v", sequence)
}

func TestQuickMsgTemplateFailureAndReuse(t *testing.T) {
	acctToolResetState(t)
	dir := t.TempDir()
	path := acctToolMakePNGFile(t, dir, "private.png", 128, 72)
	d := quickMsgDraft{Keyword: "abc", Text: "Bảng giá"}
	if err := d.selectPhoto(path); err != nil {
		t.Fatal(err)
	}
	var calls []string
	mode := "badUpload"
	client := acctToolMockClient(t, "1001", func(r *http.Request) (*http.Response, error) {
		calls = append(calls, r.URL.Path)
		switch r.URL.Path {
		case "/api/product/upload/photo":
			if mode == "badUpload" {
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"photoId":1,"thumbUrl":"https://photo.zadn.vn/small.jpg","rawUrl":"https://evil.invalid/private.png"}}`), nil
			}
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"photoId":"885","rawUrl":"https://photo.zadn.vn/full.png"}}`), nil
		case "/api/quickmessage/create":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
		case "/api/quickmessage/list":
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":1,"items":[]}}`), nil
		case "/api/quickmessage/update":
			if mode == "noAck" {
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{}}`), nil
			}
			p := acctToolDecryptParams(t, r)
			if mode == "removed" && (p["type"] != float64(0) || p["media"] != nil) {
				t.Errorf("removed media resurrected: %v", p)
			}
			if mode == "reuse" && (p["type"] != float64(1) || p["media"] == nil) {
				t.Errorf("existing media missing: %v", p)
			}
			if mode == "reuse" {
				return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":3,"item":{"id":9,"keyword":"abc","message":{"title":"Bảng giá"},"media":{"items":[{"photoId":81}]}}}}`), nil
			}
			return acctToolJSONResp(r, 200, `{"error_code":0,"data":{"version":2,"item":{"id":9,"keyword":"abc","message":{"title":"Bảng giá"}}}}`), nil
		default:
			return nil, fmt.Errorf("unexpected request %s", r.URL.Path)
		}
	})
	if _, _, ae := createAccountQuickMsg(t.Context(), client, nil, d); ae.IsZero() || !slices.Equal(calls, []string{"/api/product/upload/photo"}) {
		t.Fatalf("invalid upload reached mutation: %v, %v", calls, ae)
	}
	mode, calls = "noAck", nil
	if _, _, ae := createAccountQuickMsg(t.Context(), client, nil, d); ae.IsZero() {
		t.Fatalf("empty creation receipt reported success: %v", calls)
	}
	d.ID = 9
	if _, _, ae := updateAccountQuickMsg(t.Context(), client, nil, d); ae.IsZero() {
		t.Fatalf("empty update receipt reported success: %v", calls)
	}
	calls = nil
	if err := os.WriteFile(path, []byte("changed!"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, ae := updateAccountQuickMsg(t.Context(), client, nil, d); ae.IsZero() || len(calls) != 0 || strings.Contains(ae.UserMessage, "private.png") {
		t.Fatalf("changed file escaped: %v %v", calls, ae)
	}
	mode, d.RemovedMedia = "removed", true
	if _, item, ae := updateAccountQuickMsg(t.Context(), client, nil, d); !ae.IsZero() || item.hasMedia() || !slices.Equal(calls, []string{"/api/quickmessage/update"}) {
		t.Fatalf("removal uploaded old selection: %v, %v", calls, ae)
	}
	d.photo, d.RemovedMedia, mode, calls = nil, false, "reuse", nil
	d.Media = &quickMsgMedia{Items: []quickMsgMediaItem{{RawURL: "https://photo.zadn.vn/old.png", PhotoID: 81}}}
	if _, item, ae := updateAccountQuickMsg(t.Context(), client, nil, d); !ae.IsZero() || !item.hasMedia() || !slices.Equal(calls, []string{"/api/quickmessage/update"}) {
		t.Fatalf("reuse uploaded existing remote media: %v, %v", calls, ae)
	}
}

func TestQuickMsgReceiptTargetsAndPersistence(t *testing.T) {
	acctToolResetState(t)
	arch, err := openArchive(t.TempDir(), "1001")
	if err != nil {
		t.Fatal(err)
	}
	defer arch.close()
	const original = `{"version":6,"items":[{"id":8,"keyword":"one","message":{"title":"Một"}},{"id":9,"keyword":"two","message":{"title":"Hai"}}]}`
	receipt, list := "", original
	client := acctToolMockClient(t, "1001", func(r *http.Request) (*http.Response, error) {
		res := receipt
		switch r.URL.Path {
		case "/api/quickmessage/list":
			res = list
		case "/api/quickmessage/create", "/api/quickmessage/update":
			p := acctToolDecryptParams(t, r)
			if m, _ := p["message"].(map[string]any); m["title"] != "Bản mới" || m["params"] != "" {
				t.Errorf("unexpected editor message: %v", m)
			}
			wire, _ := json.Marshal(p["media"])
			if bytes.Contains(wire, []byte("private.png")) || bytes.Contains(wire, []byte("mimeType")) {
				t.Error("local photo metadata sent to the template service")
			}
		case "/api/quickmessage/delete":
		default:
			return nil, fmt.Errorf("unexpected route %s", r.URL.Path)
		}
		return acctToolJSONResp(r, 200, `{"error_code":0,"data":`+res+`}`), nil
	})
	if _, ae := syncQuickMessages(t.Context(), client, arch, true); !ae.IsZero() {
		t.Fatal(ae)
	}
	unchanged := func() {
		t.Helper()
		saved, ok := loadQuickMsgSnapshotFromArchive(client.SelfID(), arch)
		if !ok || saved.Version != 6 || len(saved.Items) != 2 || saved.Items[0].Text != "Một" || saved.Items[1].Text != "Hai" {
			t.Fatalf("unconfirmed operation mutated storage: %+v", saved)
		}
	}
	d := quickMsgDraft{ID: 8, Keyword: "one", Text: " Bản mới ", Media: &quickMsgMedia{Items: []quickMsgMediaItem{{
		PhotoID: 41, RawURL: "https://photo.zadn.vn/before.png", FileName: "private.png", MIME: "image/png",
	}}}}
	for _, data := range []string{
		`{"version":7,"item":{"id":9,"keyword":"one","message":{"title":"Bản mới"},"media":{"items":[{"photoId":41}]}}}`,
		`{"version":7,"item":{"id":8,"keyword":"one","message":{"title":"Bản mới"},"media":{"items":[{"photoId":99}]}}}`,
		`{"version":7,"item":{"id":8,"keyword":"one","message":{"title":"Bản mới"},"media":null}}`,
		`{"version":5,"item":{"id":8,"keyword":"one","message":{"title":"Bản mới"},"media":{"items":[{"photoId":41}]}}}`,
	} {
		receipt = data
		if _, _, ae := updateAccountQuickMsg(t.Context(), client, arch, d); ae.IsZero() {
			t.Fatalf("accepted stale or unrelated template receipt: %s", data)
		}
		unchanged()
	}
	for _, data := range []string{`{}`, `{"version":7,"itemIds":[9]}`, `{"version":5,"itemIds":[8]}`} {
		receipt = data
		if _, ae := deleteAccountQuickMsg(t.Context(), client, arch, 8); ae.IsZero() {
			t.Fatalf("accepted unrelated deletion: %s", data)
		}
		unchanged()
	}
	receipt, list = `{}`, `{"version":7,"items":[{"id":72,"keyword":"new","message":{"title":"Khác"}}]}`
	if _, _, ae := createAccountQuickMsg(t.Context(), client, arch, quickMsgDraft{Keyword: "new", Text: "Bản mới"}); ae.IsZero() {
		t.Fatal("accepted a different message with the same keyword after an empty creation response")
	}
	unchanged()
	receipt = `{"version":7,"item":{"id":8,"keyword":"One","lastModified":1700000000001,"message":{"title":"Bản mới","params":"server"},"media":{"items":[{"photoId":41,"hdUrl":"https://photo.zadn.vn/after.png"}]}}}`
	_, item, ae := updateAccountQuickMsg(t.Context(), client, arch, d)
	if !ae.IsZero() || item.Keyword != "One" || item.Params != "server" || item.UpdatedAt != 1700000000001 || !item.hasMedia() || item.firstMedia().HDURL != "https://photo.zadn.vn/after.png" || item.firstMedia().RawURL != "" {
		t.Fatalf("did not adopt canonical server result: %+v %v", item, ae)
	}
	receipt = `{"version":8,"itemIds":["8","9"]}`
	snap, ae := deleteAccountQuickMsg(t.Context(), client, arch, 8)
	if !ae.IsZero() || len(snap.Items) != 1 || snap.Items[0].ID != 9 || snap.Version != 8 {
		t.Fatalf("delete affected another shortcut: %+v %v", snap, ae)
	}
}
