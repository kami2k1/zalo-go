package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func requireForwardDialog(t *testing.T) *forwardDialog {
	t.Helper()
	if sheet == nil {
		t.Fatalf("missing share dialog, toast=%q", toast)
	}
	p, ok := sheet.panel.(*forwardDialog)
	if !ok || p.owner != sheet || len(menuItems) != 0 || modalTitle != "" {
		t.Fatalf("unexpected share surface: %T, menu=%d, modal=%q", sheet.panel, len(menuItems), modalTitle)
	}
	return p
}

func forwardFixture(t *testing.T) {
	t.Helper()
	saveMenusTestState(t)
	W, H = 1024, 740
	online = &network{ctx: t.Context(), hidden: knownHiddenState(), requests: make(chan operation, 1)}
	local, live, selected, people = nil, true, 0, nil
	groups = &groupView{rows: []inbox.Row{
		{ID: "100", Name: "Nguồn"},
		{ID: "u102", Name: "Ánh Nguyễn", Direct: true, Friend: true, At: 50},
		{ID: "103", Name: "Thiết kế sản phẩm", At: 90},
		{ID: "104", Name: "Nhóm đã rời", Left: true},
		{ID: "u105", Name: "Người lạ", Direct: true, At: 10},
		{ID: "u106", Name: "Bạn mới", Direct: true, Friend: true},
		{ID: "107", Name: "Đã mã hóa", IsE2EE: true},
		{ID: "u108", Name: "Đã chặn", Direct: true, Blocked: true},
	}, order: []int{0, 1, 2, 3, 4, 6, 7, 2}, personal: &organizer{AccountLabels: []model.Label{{ID: 8, Text: "Bạn thân", Conversations: []string{"102"}}}}}
}

func tapForwardRect(r rect) { sheet.click(int(r.X+r.W/2), int(r.Y+r.H/2)) }

func TestForwardGroupInviteUsesOneLinkAndFreshRecipient(t *testing.T) {
	forwardFixture(t)
	row := groups.rows[0]
	openGroupLinkShare(row, "https://example.org/g/abc", nil)
	if sheet != nil {
		t.Fatal("accepted a non-invitation link")
	}
	var calls int
	online.c = newBizTestClient(t, "777", func(r *http.Request) (*http.Response, error) {
		calls++
		p := bizRequestParams(t, r)
		if r.URL.Path != "/api/group/sendlink" || p["grid"] != "103" || p["href"] != "https://zalo.me/g/abc123" || p["msg"] != "Mời bạn vào nhóm" || p["title"] != row.Name {
			t.Fatalf("wrong invitation request: %s %+v", r.URL.Path, p)
		}
		return bizJSONResponse(r, `{"error_code":0,"data":{"msgId":"123456","clientId":"456"}}`), nil
	})
	openGroupLinkShare(row, "zalo.me/g/abc123", nil)
	p := requireForwardDialog(t)
	if sheet.title != "Chia sẻ link nhóm" || slices.Contains(p.matches, row.ID) {
		t.Fatalf("invitation dialog %+v", p.matches)
	}
	p.toggle("103")
	p.note = "Mời bạn vào nhóm"
	selected = 1
	p.confirm()
	if len(online.requests) != 1 {
		t.Fatal("no invitation")
	}
	op := <-online.requests
	id, err := perform(t.Context(), online.c, &op)
	if err != nil || id != "123456" || op.clientID != "456" {
		t.Fatalf("receipt %s %v", id, err)
	}
	op.forwardDone <- err
	sheet.poll()
	if sheet != nil || len(online.requests) != 0 || calls != 1 {
		t.Fatal("sent note separately")
	}
}

func TestForwardCatalogWithoutOpenChatAndFilteredBulkSelection(t *testing.T) {
	forwardFixture(t)
	selected = -1
	ws := &catalogWorkspaceState{
		catalogs:      []catalogItem{{id: "cat1", name: "Đồ uống"}},
		selectedCatID: "cat1", searchQuery: "trà", sortCol: catalogSortName, sortAsc: true,
		products:  []catalogProductRow{{id: "p2", name: "Trà", price: "45000"}, {id: "p1", name: "Cà phê", price: "30000"}},
		pickedIDs: map[string]bool{"p2": true, "p1": true},
	}
	ws.sharePickedProducts("cat1")
	p := requireForwardDialog(t)
	if len(p.items) != 2 || p.items[0].Card().Title != "Cà phê" || p.items[1].Card().Title != "Trà" {
		t.Fatalf("wrong products or sort: %+v", p.items)
	}
	p.cancel()
	if len(ws.pickedIDs) != 2 || len(online.requests) != 0 {
		t.Fatal("cancel changed selection or sent")
	}
	ws.sharePickedProducts("cat1")
	p = requireForwardDialog(t)
	p.toggle("u102")
	p.toggle("103")
	p.confirm()
	for i, dst := range []model.ID{"u102", "103", "u102", "103"} {
		if len(online.requests) != 1 {
			t.Fatalf("queue at step %d", i)
		}
		op := <-online.requests
		var info forwardLinkInfo
		if op.id != dst || op.forwardMsgType != forwardTypeLink || json.Unmarshal([]byte(op.forwardMsgInfo), &info) != nil || info.URL != fmt.Sprintf("https://catalog.zalo.me/?pid=p%d", i/2+1) || !strings.Contains(info.Media, `"catalog_id":"cat1"`) {
			t.Fatalf("operation %d: %s %s", i, op.id, op.forwardMsgInfo)
		}
		if op.forwardEcho == nil || op.forwardEcho.MsgType != inbox.MsgTypeProduct {
			t.Fatal("lost product type")
		}
		op.forwardDone <- nil
		sheet.poll()
	}
	if len(ws.pickedIDs) != 0 || sheet != nil {
		t.Fatal("completed selection not cleared")
	}
	shareCatalogToChat(ws.catalogs[0], "https://catalog.zalo.me/menu", nil)
	p = requireForwardDialog(t)
	if p.items[0].Card().Title != "Đồ uống" || sheet.title != "Chia sẻ danh mục" {
		t.Fatal("catalog preview")
	}
	p.cancel()
}

func TestForwardDialogTabsLabelsIdentityAndInput(t *testing.T) {
	forwardFixture(t)
	forwardMenu(inbox.Message{ID: "9", ThreadID: "100", Text: "Hẹn ngày mai"}, 21, 41)
	p := requireForwardDialog(t)
	if !slices.Equal(p.matches, []model.ID{"103", "u102", "u105"}) {
		t.Fatalf("recent=%v", p.matches)
	}
	tapForwardRect(p.layout().send)
	if len(online.requests) != 0 || sheet == nil {
		t.Fatal("empty submit")
	}
	tapForwardRect(p.layout().tabs[1])
	if !slices.Equal(p.matches, []model.ID{"100", "103"}) {
		t.Fatalf("groups=%v", p.matches)
	}
	tapForwardRect(p.layout().tabs[2])
	if !slices.Equal(p.matches, []model.ID{"u102", "u106"}) {
		t.Fatalf("friends=%v", p.matches)
	}
	p.labels = []int{8}
	p.filter()
	if !slices.Equal(p.matches, []model.ID{"u102"}) {
		t.Fatalf("labels=%v", p.matches)
	}
	appendInput("thiet ke")
	if !slices.Equal(p.matches, []model.ID{"103"}) || p.layout().tabs[0].W != 0 {
		t.Fatalf("search=%v", p.matches)
	}
	keyDown(13, false)
	keyDown(9, false)
	appendInput("Tin nhắn kèm")
	keyDown(9, false)
	if sheet.input != "thiet ke" || p.note != "Tin nhắn kèm" || len(online.requests) != 0 {
		t.Fatal("editing crossed fields or sent early")
	}
	p.toggle("u102")
	tapForwardRect(p.layout().clear)
	if len(p.picked) != 0 {
		t.Fatal("clear all failed")
	}
	p.toggle("103")
	// A live insert may renumber slots while the share dialog is open.
	groups.rows[1], groups.rows[2] = groups.rows[2], groups.rows[1]
	selected = 2
	tapForwardRect(p.layout().send)
	if len(online.requests) != 1 {
		t.Fatalf("submit: %s", sheet.status)
	}
	op := <-online.requests
	if op.id != "103" || op.text != "Hẹn ngày mai" || op.direct {
		t.Fatalf("lost source or destination: %s", op.id)
	}
	op.forwardDone <- nil
	sheet.poll()
	if len(online.requests) != 1 {
		t.Fatal("missing note")
	}
	op = <-online.requests
	if op.id != "103" || op.text != "Tin nhắn kèm" {
		t.Fatalf("note=%q target=%s", op.text, op.id)
	}
	op.forwardDone <- nil
	sheet.poll()
	if sheet != nil || toast != "Đã chia sẻ tin nhắn" {
		t.Fatalf("bad forward completion: open=%v, toast=%q", sheet != nil, toast)
	}
}

func TestForwardDialogGuardsAndPartialProgress(t *testing.T) {
	forwardFixture(t)
	for _, test := range []string{"blocked", "left", "hidden", "e2ee", "policy", "recalled"} {
		t.Run(test, func(t *testing.T) {
			forwardFixture(t)
			m := inbox.Message{ID: "42", Text: "Chỉ gửi sau xác nhận"}
			openForwardMessageSheet(m, "100")
			p := requireForwardDialog(t)
			p.toggle("u102")
			p.toggle("103")
			p.confirm()
			if len(online.requests) != 1 {
				t.Fatal("incorrect first dispatch")
			}
			op := <-online.requests
			if op.id != "u102" || op.forwardDone == nil {
				t.Fatal("recipient order or progress channel lost")
			}
			switch test {
			case "blocked":
				groups.rows[2].Blocked = true
			case "left":
				groups.rows[2].Left = true
			case "hidden":
				online.hidden.snapshot.Threads = map[model.ID]bool{"103": true}
			case "e2ee":
				online.isE2EEThread = func(id model.ID) bool { return id == "103" }
			case "policy":
				threadPolicies["103"] = threadPolicy{KnownGroup: true, Role: roleMember, Setting: model.GroupSetting{LockSendMsg: 1}}
			case "recalled":
				p.items[0].Recall()
			}
			op.forwardDone <- nil
			sheet.poll()
			if len(online.requests) != 0 || sheet == nil || len(sheet.rows) < 1 || !strings.Contains(sheet.rows[0].title, "1/2") {
				t.Fatalf("missing partial result, sent=%d", len(online.requests))
			}
		})
	}
	openForwardMessageSheet(inbox.Message{ID: "90", Text: "Kiểm tra"}, "100")
	p := requireForwardDialog(t)
	p.toggle("103")
	setBlockSharingPolicy("100", true)
	sheet.poll()
	if sheet != nil || toast != blockSharingBlockedNotice || len(online.requests) != 0 {
		t.Fatal("source protection did not invalidate dialog")
	}
}

func TestForwardDialogOrderedSelectionFailureAndCancel(t *testing.T) {
	forwardFixture(t)
	a := inbox.Message{ID: "1", Plain: true, Text: "Đầu", At: 11}
	b := inbox.Message{ID: "2", Plain: true, Text: "Cuối", At: 22}
	groups.selection = &messageSelection{thread: "100", items: map[string]inbox.Message{"2": b, "1": a}}
	groups.selection.forward()
	p := requireForwardDialog(t)
	p.toggle("103")
	p.toggle("u102")
	p.confirm()
	p.confirm()
	for j, want := range []string{"Đầu", "Đầu", "Cuối"} {
		if len(online.requests) != 1 {
			t.Fatalf("missing copy %d", j)
		}
		op := <-online.requests
		if op.text != want || op.direct != (j == 1) {
			t.Fatalf("copy %d %s to %s", j, op.text, op.id)
		}
		if j == 2 {
			op.forwardDone <- errors.New("fixture failure")
		} else {
			op.forwardDone <- nil
		}
		sheet.poll()
	}
	if len(online.requests) != 0 || len(groups.selection.items) != 1 || groups.selection.items["2"].ID != "2" || !strings.Contains(sheet.rows[0].title, "2/4") {
		t.Fatal("partial send repeated an acknowledged message or cleared unsent selection")
	}
	dismissSheet()
	groups.selection.forward()
	p = requireForwardDialog(t)
	p.toggle("103")
	p.toggle("u102")
	p.confirm()
	keyDown(27, false)
	op := <-online.requests
	op.forwardDone <- nil
	sheet.poll()
	if len(online.requests) != 0 || !strings.Contains(sheet.rows[0].title, "1/2") {
		t.Fatal("stop did not retain acknowledged count")
	}
}

func TestForwardDialogPhotoVideoCaptionAndOutbox(t *testing.T) {
	forwardFixture(t)
	for _, kind := range []model.MsgType{model.MsgTypePhoto, model.MsgTypeVideo} {
		m := makeTypedInboxMsg("8", "1", "11", false, 1, kind, "[Hình ảnh] Nguyên bản", map[string]any{"href": "https://photo.zadn.vn/a.jpg", "thumb": "https://photo.zadn.vn/t.jpg", "title": "Nguyên bản", "description": "Nguyên bản", "params": `{"caption":"Nguyên bản","width":90}`})
		for _, tc := range []struct {
			keep        bool
			note, title string
			n           int
		}{
			{false, "", "", 1}, {false, "Mới", "Mới", 1}, {true, "", "Nguyên bản", 1}, {true, "Sau ảnh", "Nguyên bản", 2},
		} {
			items, err := composeForwardItems([]inbox.Message{m}, tc.keep, tc.note)
			if err != nil || len(items) != tc.n || messageCaption(m) != "Nguyên bản" {
				t.Fatalf("composition mutated source or count: %v", err)
			}
			op, echo, err := buildForwardOperation(groups.rows[1], items[0])
			var payload map[string]any
			if err != nil || json.Unmarshal([]byte(op.forwardMsgInfo), &payload) != nil || payload["title"] != tc.title || echo.Attachment == nil || echo.Attachment.Title != tc.title || echo.MsgType != kind {
				t.Fatalf("caption or typed echo: %v, %s", err, op.forwardMsgInfo)
			}
			if !tc.keep && (strings.Contains(op.text, "Nguyên bản") || strings.Contains(items[0].Extra, "Nguyên bản")) {
				t.Fatal("caption leaked into copy")
			}
			if tc.n == 2 && items[1].Text != tc.note {
				t.Fatal("missing trailing note")
			}
		}
	}
	m := makeTypedInboxMsg("8", "1", "11", false, 1, model.MsgTypePhoto, "[Hình ảnh]", map[string]any{"href": "https://photo.zadn.vn/a.jpg"})
	op, _, err := buildForwardOperation(groups.rows[1], m)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a, err := openArchive(dir, "505")
	if err != nil {
		t.Fatal(err)
	}
	online.archive = a
	op.ttl = 30000
	if !online.submit(op) {
		t.Fatal("queue refused valid op")
	}
	if err := online.saveOutbox(); err != nil {
		t.Fatal(err)
	}
	a.close()
	online.archive = nil
	a, err = openArchive(dir, "505")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	n := &network{archive: a}
	if err := n.restoreOutbox(); err != nil || len(n.outbox) != 1 {
		t.Fatalf("restore=%v pending=%d", err, len(n.outbox))
	}
	restored := n.outbox[0].op
	if restored.forwardMsgType != forwardTypePhoto || restored.forwardMsgInfo != op.forwardMsgInfo || restored.forwardEcho == nil ||
		restored.forwardEcho.MsgType != model.MsgTypePhoto || restored.forwardEcho.Attachment == nil ||
		restored.forwardEcho.Attachment.Href != "https://photo.zadn.vn/a.jpg" || restored.forwardEcho.Content != m.Text || restored.ttl != op.ttl {
		t.Fatal("retry after restart degraded media to text")
	}
	pending := n.pendingPage(restored.id, nil)
	if len(pending) != 1 || pending[0].LocalID == "" || pending[0].Plain || pending[0].Status != inbox.StatusFailed ||
		messageKind(pending[0]) != model.MsgTypePhoto || pending[0].Card().URL != "https://photo.zadn.vn/a.jpg" ||
		canForwardMessage(pending[0], false, time.Now().UnixMilli()) {
		t.Fatalf("pending card lost its original type or could be forwarded: %+v", pending)
	}
}

func TestForwardMediaSelectionAllOrderedAndUnique(t *testing.T) {
	var rp rightPanelState
	rp.media.items = []inbox.Message{{ID: "10", At: 20}, {ID: "9", At: 20}, {ID: "9", At: 20}, {ID: "8", At: 10}, {ID: "7", At: 1}}
	rp.media.picked = map[string]bool{"10": true, "9": true, "8": true}
	items := rp.pickedMediaItems()
	if len(items) != 3 || items[0].ID != "8" || items[1].ID != "9" || items[2].ID != "10" {
		t.Fatalf("media selection: %+v", items)
	}
}

func TestForwardScreenshotSendsSelectionOnlyAfterConfirmation(t *testing.T) {
	forwardFixture(t)
	oldCrop := crop
	defer func() { crop = oldCrop }()
	client := newMenusMockClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/message/photo" || r.Method != "POST" {
			t.Fatalf("unexpected photo route: %s", r.URL.Path)
		}
		return menusJSONResp(r, `{"error_code":0,"data":{"msgId":"985","clientId":"887"}}`), nil
	})
	newCrop := func() {
		im := image.NewNRGBA(image.Rect(0, 0, 640, 380))
		im.SetNRGBA(117, 121, color.NRGBA{R: 201, A: 255})
		crop = &chatCrop{area: im.Bounds(), pixels: im, start: image.Pt(117, 121), end: image.Pt(251, 290), annotations: []cropAnnotation{{kind: cropToolRect, start: image.Pt(121, 125), end: image.Pt(167, 175), col: color.NRGBA{G: 234, A: 255}}}}
	}
	newCrop()
	crop.forwardScreenshot()
	p := requireForwardDialog(t)
	if crop != nil || p.capture == nil || len(online.requests) != 0 {
		t.Fatal("screenshot did not wait for explicit recipients")
	}
	held := p.capture.png
	keyDown(27, false)
	if sheet != nil || len(online.requests) != 0 || !bytes.Equal(held, make([]byte, len(held))) {
		t.Fatal("cancel retained pixels or submitted an upload")
	}
	newCrop()
	crop.forwardScreenshot()
	p = requireForwardDialog(t)
	p.toggle("u102")
	p.focusInput(true)
	appendInput("Mẫu đã đánh dấu")
	p.confirm()
	if len(online.requests) != 1 || sheet != nil {
		t.Fatal("capture was not enqueued exactly once")
	}
	op := <-online.requests
	if op.file == nil || op.action != "upload" || op.id != "u102" || op.file.caption != "Mẫu đã đánh dấu" || op.file.path != "" {
		t.Fatal("screenshot destination, caption or in-memory handling invalid")
	}
	got, err := png.Decode(bytes.NewReader(op.file.capturePNG))
	if err != nil || got.Bounds().Size() != image.Pt(134, 169) {
		t.Fatalf("full desktop leaked or wrong dimensions: %v", err)
	}
	if color.NRGBAModel.Convert(got.At(0, 0)).(color.NRGBA).R != 201 || color.NRGBAModel.Convert(got.At(4, 4)).(color.NRGBA).G != 234 {
		t.Fatal("origin shifted or annotation lost")
	}
	id, err := perform(t.Context(), client, &op)
	if err != nil || id != "985" {
		t.Fatalf("photo SDK call=%s, %v", id, err)
	}
	if !bytes.Equal(op.file.capturePNG, make([]byte, len(op.file.capturePNG))) {
		t.Fatal("worker retained screenshot after send")
	}
}

func TestForwardDialogSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	forwardFixture(t)
	old := theme
	defer func() { theme = old }()
	W, H, live = 1024, 740, false
	initSDL(true)
	defer shutdown()
	people = slices.Clone(sampleThreads)
	for i, r := range groups.rows {
		if i < len(people) {
			people[i].name = r.Name
		}
	}
	for i := range 12 {
		slot := len(groups.rows)
		groups.rows = append(groups.rows, inbox.Row{ID: model.ID(fmt.Sprint(201 + i)), Name: fmt.Sprintf("Nhóm dự án %d", i+1), At: int64(10 + i)})
		groups.order = append(groups.order, slot)
	}
	m := makeTypedInboxMsg("8", "1", "11", false, time.Now().UnixMilli(), model.MsgTypePhoto, "[Hình ảnh]", map[string]any{"title": "Ảnh đi chơi cuối tuần"})
	m.Image = 1
	openForwardMessageSheet(m, "100")
	p := requireForwardDialog(t)
	p.toggle("103")
	p.toggle("u102")
	keyDown(9, false)
	appendInput("Hẹn cả nhóm vào chiều mai nhé!")
	for _, tc := range []struct {
		name string
		pal  palette
		w, h int
	}{{"light", day, 1024, 740}, {"dark", night, 890, 540}, {"small", day, 430, 400}} {
		W, H, theme = tc.w, tc.h, tc.pal
		l := p.layout()
		fill(0, 0, W, H, theme.field)
		sheet.draw()
		if l.list.Y+l.list.H > l.note.Y || l.note.Y+l.note.H > l.send.Y || l.send.Y+l.send.H > int32(H) {
			t.Fatalf("overlap on %s: %+v", tc.name, l)
		}
		if dir := os.Getenv("FORWARD_SNAP_DIR"); dir != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, l.x-8, l.y-8, l.w+16, l.h+16), filepath.Join(dir, "share-"+tc.name+".png"))
		}
	}
	W, H, theme = 1024, 740, day
	for i, suffix := range []string{"groups", "friends"} {
		tapForwardRect(p.layout().tabs[i+1])
		l := p.layout()
		fill(0, 0, W, H, theme.field)
		sheet.draw()
		if p.letter(l, 0) == 0 || p.recipientAt(l, int(l.list.Y)) >= 0 || p.recipientAt(l, int(l.list.Y)+forwardLetterHeight) != 0 {
			t.Fatalf("wrong letter header geometry on %s", suffix)
		}
		if dir := os.Getenv("FORWARD_SNAP_DIR"); dir != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, l.x-8, l.y-8, l.w+16, l.h+16), filepath.Join(dir, "share-"+suffix+".png"))
		}
	}
	dismissSheet()
}

func TestSharingConfigRecipientLimitLabelsAndBytes(t *testing.T) {
	forwardFixture(t)
	groups.rows[0].At = 70
	groups.rows[5].At = 5
	groups.order = append(groups.order, 5)
	groups.personal.AccountLabels = append(groups.personal.AccountLabels, model.Label{ID: 9, Text: "Cùng nhóm", Conversations: []string{"102", "103"}})
	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", Send2MeID: "106", Forward: zalo.ForwardConfig{MaxRecipients: 1, MaxMessageBytes: 8, PrioritizeSelf: true, ExcludeStrangers: true}}
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "mock.json")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{SessionFile: file})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	online.c = c
	forwardMenu(inbox.Message{ID: "9", ThreadID: "100", Text: "Xin chào"}, 21, 41)
	p := requireForwardDialog(t)
	if sheet.title != "Chia sẻ" || sheet.ok != "Chia sẻ" || p.noteHint() != "Nhập tin nhắn..." || p.layout().rowH != 48 {
		t.Fatal("share form differs from renderer")
	}
	if len(p.matches) != 4 || p.matches[0] != "u106" || !slices.Contains(p.matches, model.ID("100")) || slices.Contains(p.matches, model.ID("u105")) {
		t.Fatalf("recent list %v", p.matches)
	}
	p.labelMenu(p.layout().labels)
	if len(menuItems) != 2 {
		t.Fatalf("label popup %d", len(menuItems))
	}
	menuItems[0].action()
	menuItems[1].action()
	if !menuMeta[0].checked || !menuMeta[1].checked || !slices.Equal(p.matches, []model.ID{"103", "u102"}) {
		t.Fatalf("label union or ticks: %v", p.matches)
	}
	menuItems[0].action()
	if menuMeta[0].checked || !menuMeta[1].checked || len(p.matches) != 2 {
		t.Fatal("second label selection lost")
	}
	closeMenu()
	p.toggle("103")
	p.toggle("u102")
	if len(p.picked) != 1 || len(online.requests) != 0 || sheet.status == "" || online.forwardDestinationsAllowed(operation{id: "u102", direct: true, forwardTargets: []model.ID{"u102", "u106"}}) {
		t.Fatal("limit not honored at selection or send")
	}
	parts, err := composeForwardItems([]inbox.Message{{Text: "first", Plain: true}}, false, "😀😀😀😀😀")
	if err != nil || len(parts) != 4 || parts[1].Text != "😀😀" || parts[2].Text != "😀😀" || parts[3].Text != "😀" {
		t.Fatalf("note split %+v err=%v", parts, err)
	}
	groups.rows[2].Left = true
	if !p.poll(sheet) || len(p.picked) > 0 {
		t.Fatal("departed recipient remained selected")
	}
}
