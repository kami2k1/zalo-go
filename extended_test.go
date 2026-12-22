package main

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func sheetPick(t *testing.T, title string) {
	t.Helper()
	if sheet == nil {
		t.Fatalf("no sheet for %s", title)
	}
	for i, r := range sheet.rows {
		if r.title == title && r.pick != nil {
			sheet.selectAt(i)
			return
		}
	}
	t.Fatalf("missing %s on %s", title, sheet.title)
}
func sampleGroup(t *testing.T) int {
	for i, r := range groups.rows {
		if !r.Direct && len(local.roster(i)) > 1 {
			choose(i)
			return i
		}
	}
	t.Fatal("no sample group")
	return -1
}
func TestRichComposition(t *testing.T) {
	setupDraft(t)
	e := currentDraft()
	e.insert("💡 Xin chào ")
	e.anchor = 2
	e.head = 5
	e.toggleStyle("b")
	e.toggleStyle("i")
	if len(e.styles) != 1 || e.styles[0] != (model.StyleSpan{Start: 3, Len: 3, Style: "b,i"}) {
		t.Fatal(e.styles)
	}
	e.move(e.end(), false)
	if !e.mention(personChoice{id: "3", name: "Hà 👍"}) {
		t.Fatal("mention")
	}
	if m := e.mentions[0]; m.Offset != units("💡 Xin chào ") || m.Length != 6 {
		t.Fatal(m)
	}
	e.move(0, false)
	e.insert("✅")
	if e.mentions[0].Offset != units("✅💡 Xin chào ") || e.styles[0].Start != 4 {
		t.Fatal(e.mentions, e.styles)
	}
	e.replace(e.end()-3, e.end()-2, "x")
	if len(e.mentions) != 0 {
		t.Fatal("stale mention")
	}
	e.key('z', true, false)
	if len(e.mentions) != 1 {
		t.Fatal("undo mention")
	}
	e.move(0, false)
	e.move(e.end(), true)
	e.insert("mới")
	if len(e.mentions)+len(e.styles) != 0 {
		t.Fatal("stale decoration")
	}
}
func TestOrganizationRoundTrip(t *testing.T) {
	testSampleSocial(t)
	defer func() {
		editor = draftEditor{}
		filter = false
		settings = false
	}()
	i := sampleGroup(t)
	personalList("task")
	sheetPick(t, "Thêm công việc")
	appendInput("Nộp báo cáo")
	sheet.commit()
	sheetPick(t, "Nộp báo cáo")
	sheetPick(t, "Nhắc hẹn")
	sheetPick(t, "Sau 5 phút")
	if !checkReminders(time.Now().Unix()+301) || modalTitle != "Nhắc hẹn" {
		t.Fatal("reminder")
	}
	keyDown(27, false)
	labelMenu(i)
	sheetPick(t, labelNames[0])
	l := computeShellLayout(W, H, infoOpen)
	click(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy(), false)
	if !filter {
		t.Fatal("inline label filter popover did not open")
	}
	_, popHits := buildLabelFilterPopoverHits()
	pickedLabel := false
	for _, h := range popHits {
		if h.key == "tag:"+labelNames[0] {
			click(h.rect.cx(), h.rect.cy(), false)
			pickedLabel = true
			break
		}
	}
	if !pickedLabel {
		t.Fatalf("label %q not found in inline filter popover", labelNames[0])
	}
	keyDown(27, false)
	if groups.label == "" || people[i].tag != labelColor(groups.label) {
		t.Fatal("label filter")
	}
	click(32, 120, false)
	if groups.label != "" {
		t.Fatal("reset filter")
	}
	personalList("quick")
	sheetPick(t, "Thêm tin nhắn nhanh")
	appendInput("Xin chào 👋")
	sheet.commit()
	sheetPick(t, "Xin chào 👋")
	sheetPick(t, "Chèn vào ô soạn tin")
	if draft != "Xin chào 👋" {
		t.Fatal("quick reply", draft)
	}
	messageTools(inbox.Message{Text: "nội dung"})
	sheetPick(t, "Lưu trên máy")
	groups.personal = nil
	o := personal()
	if len(o.Items) != 3 || o.Items[0].Text != "nội dung" || o.Labels[groups.rows[i].ID] != labelNames[0] {
		t.Fatal("lost items")
	}
	if checkReminders(time.Now().Unix() + 400) {
		t.Fatal("reminder fired twice")
	}
}
func TestPollLifecycle(t *testing.T) {
	testSampleSocial(t)
	defer func() {
		editor = draftEditor{}
		filter = false
		settings = false
	}()
	i := sampleGroup(t)
	draft = "Bản nháp"
	moreBtns := composerToolbarButtons(chatLeft(), H-composerHeight(), split())
	click(moreBtns[9].rect.cx(), moreBtns[9].rect.cy(), false)
	if !composerBarPop.open || len(composerBarPop.items) == 0 {
		t.Fatal("inline More popover did not open")
	}
	composerBarPop.items[0].onClick()
	sheetPick(t, "Tạo bình chọn")
	sheet.commit()
	if sheet.status == "" {
		t.Fatal("accepted empty poll")
	}
	for j, s := range []string{"Đi đâu?", "Đà Nẵng", "Huế"} {
		if j == 0 {
			sheetPick(t, "Câu hỏi")
		} else {
			sheetPick(t, "Thêm phương án")
		}
		appendInput(s)
		sheet.commit()
	}
	sheetPick(t, "Chọn nhiều phương án")
	sheet.commit()
	acceptSocial(t)
	sheetPick(t, "Huế")
	sheetPick(t, "Đà Nẵng")
	sheet.commit()
	acceptSocial(t)
	if draft != "Bản nháp" {
		t.Fatal("draft was sent")
	}
	sheetPick(t, "Thêm phương án")
	appendInput("Hà Nội")
	sheet.commit()
	sheetPick(t, "Kết thúc bình chọn")
	acceptSocial(t)
	groups.personal = nil
	p := personal().Polls[groups.rows[i].ID][0]
	if !p.Closed || !p.Joined || len(p.Options) != 3 || p.Options[0].Votes != 1 || p.Options[1].Votes != 1 || sheet.accept != nil {
		t.Fatal(p)
	}
}
func TestCallSampleAndDirectory(t *testing.T) {
	testSampleSocial(t)
	sampleGroup(t)
	defer func() {
		if activeCall != nil {
			activeCall.hangup()
		}
	}()
	click(split()-112, titleH+35, false)
	if sheet == nil || len(sheet.rows) == 0 {
		t.Fatal("group roster")
	}
	sheet.selectAt(0)
	sheet.commit()
	acceptSocial(t)
	if activeCall == nil || !activeCall.sample || !activeCall.video {
		t.Fatal("sample call")
	}
	activeCall.muteMic()
	activeCall.pauseCamera()
	if !activeCall.bridge.paused.Load() || !activeCall.bridge.muted.Load() {
		t.Fatal("controls")
	}
	// Minimize call -> floating mini-bar Restore reopens full call window, then Hangup terminates call.
	activeCall.minimize()
	if !activeCall.isMinimized() || sheet != nil {
		t.Fatal("expected minimized floating call state")
	}
	mini := minimizedCallBarGeometry(activeCall)
	click(int(mini.restoreBtn.X+mini.restoreBtn.W/2), int(mini.restoreBtn.Y+mini.restoreBtn.H/2), false)
	if activeCall.isMinimized() || sheet != activeCall.screen {
		t.Fatal("floating mini-bar Restore did not reopen call window")
	}
	activeCall.minimize()
	mini = minimizedCallBarGeometry(activeCall)
	click(int(mini.hangupBtn.X+mini.hangupBtn.W/2), int(mini.hangupBtn.Y+mini.hangupBtn.H/2), false)
	if activeCall != nil {
		t.Fatal("hangup")
	}
	// Filter "..." button opens anchored convMoreMenuOpen ("Đánh dấu đã đọc"), not directoryMenu.
	l := computeShellLayout(W, H, infoOpen)
	click(l.MoreFilterBtn.cx(), l.MoreFilterBtn.cy(), false)
	if !convMoreMenuOpen {
		t.Fatal("more filter button should open convMoreMenuOpen")
	}
	keyDown(27, false)
	directoryMenu()
	sheetPick(t, "Danh sách bạn bè")
	if len(sheet.rows) == 0 {
		t.Fatal("contacts")
	}
}
func TestCloudPagingAndRecall(t *testing.T) {
	a, err := openArchive(t.TempDir(), "777")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	var visits int
	fetch := func(ctx context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		visits++
		if visits == 1 {
			if cur.mid != "0" || cur.old {
				t.Fatal(cur)
			}
			return cloudDecode([]byte(`{"groupMsgs":[{"msgId":1,"ts":10,"idTo":"g23","msgType":"webchat","content":"old"},{"msgId":2,"ts":20,"idTo":23,"msgType":"webchat","content":"ok"},{"msgId":3,"ts":30,"idTo":99,"msgType":"webchat","content":"wrong"},{"msgId":4,"ts":40,"idTo":23,"msgType":"webchat","content":"expired","ttl":1},{"msgId":5,"ts":50,"idTo":23,"msgType":"webchat","content":"private","isE2EE":true}],"lastMsgId":42,"isOld":1,"hasMore":true}`), id, "777")
		}
		if !cur.old || cur.mid != "42" {
			t.Fatal(cur)
		}
		return cloudDecode([]byte(`{"groupMsgs":[{"msgId":1,"ts":10,"idTo":23,"msgType":"webchat","content":"old"},{"msgId":7,"idTo":23,"msgType":"chat.undo","content":{"globalMsgId":"1"}}]}`), id, "777")
	}
	end, n, e := syncCloud(t.Context(), a, "23", cloudCursor{mid: "0"}, fetch, func(int, int) {})
	if e != nil || end.mid != "" || visits != 2 || n != 3 {
		t.Fatal(end, n, e, visits)
	}
	page, e := a.page(t.Context(), "23", inbox.Message{})
	if e != nil || len(page) != 1 || page[0].Text != "ok" {
		t.Fatal(page, e)
	}
	var sentinel = errors.New("halt")
	_, _, e = syncCloud(t.Context(), a, "23", cloudCursor{mid: "0"}, func(context.Context, model.ID, cloudCursor) (cloudBatch, error) { return cloudBatch{}, sentinel }, func(int, int) {})
	if !errors.Is(e, sentinel) {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, e = syncCloud(ctx, a, "23", cloudCursor{mid: "0"}, fetch, func(int, int) {})
	if !errors.Is(e, context.Canceled) || visits != 2 {
		t.Fatal("cancellation")
	}
	_, _, e = syncCloud(t.Context(), a, "23", cloudCursor{mid: "1"}, func(context.Context, model.ID, cloudCursor) (cloudBatch, error) {
		return cloudBatch{more: true, next: cloudCursor{mid: "1"}}, nil
	}, func(int, int) {})
	if e == nil {
		t.Fatal("cursor loop")
	}
}
func TestOrganizerEncryption(t *testing.T) {
	root := t.TempDir()
	a, e := openArchive(root, "51")
	if e != nil {
		t.Fatal(e)
	}
	const marker = "Nội dung riêng tư chưa đưa lên máy chủ"
	o := organizer{Items: []personalItem{{Kind: "task", Text: marker}}}
	if err := a.personal(&o, true); err != nil {
		t.Fatal(err)
	}
	var enc []byte
	if e := a.db.QueryRow("SELECT v FROM preferences WHERE k=?", personalKey).Scan(&enc); e != nil || bytes.Contains(enc, []byte(marker)) {
		t.Fatal("not sealed", e)
	}
	if e = a.close(); e != nil {
		t.Fatal(e)
	}
	a, e = openArchive(root, "51")
	if e != nil {
		t.Fatal(e)
	}
	defer a.close()
	var reopened organizer
	if e = a.personal(&reopened, false); e != nil || len(reopened.Items) != 1 || reopened.Items[0].Text != marker {
		t.Fatal("reopen", e)
	}
}
func TestExtendedRoutes(t *testing.T) {
	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{"chat": "https://mock.invalid", "group": "https://mock.invalid", "group_cloud_message": "https://mock.invalid"}}
	raw, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "sample.json")
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	var routes []string
	client, e := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "mock.invalid" || req.FormValue("params") == "" {
			return nil, errors.New("unexpected request")
		}
		routes = append(routes, req.URL.Path)
		body := "{\"error_code\":0,\"data\":{\"msgId\":\"66\",\"groupMsgs\":[]}}"
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}})
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	items := parseStickers([]byte("{\"stickers\":[{\"id\":1,\"cateId\":2,\"stickerUrl\":\"https://example.org/x\"},{\"id\":1},{\"id\":0}]}"))
	if len(items) != 1 || items[0].StickerURL != "" {
		t.Fatal(items)
	}
	for _, op := range []operation{{action: "sticker", sticker: items[0], id: "u49", direct: true}, {action: "sticker", sticker: items[0], id: "23"}, {action: "send", id: "23", text: "@Hà", richText: richText{mentions: []model.Mention{{UID: "99", Length: 3}}, styles: []model.StyleSpan{{Len: 3, Style: "b"}}}}} {
		if _, e := perform(t.Context(), client, &op); e != nil {
			t.Fatal(e)
		}
	}
	for _, old := range []bool{false, true} {
		if _, e := cloudReader(client)(t.Context(), "23", cloudCursor{"1", old}); e != nil {
			t.Fatal(e)
		}
	}
	if strings.Join(routes, " ") != "/api/message/sticker /api/group/sticker /api/group/mention /api/cm/getrecentv2 /api/cm/getoldv2" {
		t.Fatal(routes)
	}
}
func TestNativeUtilities(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSampleSocial(t)
	defer func() {
		editor = draftEditor{}
		filter = false
		settings = false
	}()
	i := sampleGroup(t)
	initSDL(true)
	defer shutdown()
	defer closeCrop()
	defer func() {
		if activeCall != nil {
			activeCall.hangup()
		}
	}()
	draw := func(s string) {
		scene()
		if os.Getenv("SNAP_SAMPLE") == "1" {
			snap("sample-" + s + ".png")
		}
	}
	groupOptions(i)
	draw("management")
	sheetPick(t, "Quyền của thành viên")
	draw("permissions")
	sheet.selectAt(0)
	acceptSocial(t)
	if sheet.rows[0].detail != "Bật" {
		t.Fatal("setting")
	}
	dismissSheet()
	click(navEnd+30, H-composerH+20, false)
	draw("stickers")
	dismissSheet()
	focus = "draft"
	appendInput("🔥 Xin chào mọi người ")
	currentDraft().toggleStyle("b")
	currentDraft().toggleStyle("i")
	keyDown('m', true)
	if !mentionPop.open || len(mentionPop.items) == 0 {
		t.Fatal("inline mention popover")
	}
	draw("mention")
	commitMentionPopoverItem(0)
	formatMenu()
	draw("format")
	currentDraft().exitRTFMode()
	shotBtns := composerToolbarButtons(chatLeft(), H-composerHeight(), split())
	click(shotBtns[4].rect.cx(), shotBtns[4].rect.cy(), false)
	if crop == nil {
		t.Fatal("screenshot")
	}
	crop.start.X, crop.start.Y = navEnd+210, top+110
	crop.end.X, crop.end.Y = navEnd+10, top+10
	draw("crop")
	path, e := writeCrop(t.TempDir(), crop.pixels.SubImage(crop.selection().Sub(crop.area.Min)))
	if e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	cfg, e := png.DecodeConfig(f)
	if e != nil || cfg.Width != 200 || cfg.Height != 100 {
		t.Fatal(cfg, e)
	}
	keyDown(27, false)
	if crop != nil {
		t.Fatal("cancel crop")
	}
	showPoll(i, model.Poll{PollID: 5, Question: "Cuối tuần gặp nhau ở đâu?", AllowAddNewOption: true, Creator: "self", Options: []model.PollOption{{OptionID: 1, Content: "Hồ Tây", Votes: 5}, {OptionID: 2, Content: "Phố đi bộ", Votes: 2}}})
	sheet.selectAt(1)
	draw("poll")
	dismissSheet()
	beginCall("Cuộc gọi thử", zalo.MediaCallConfig{IsVideo: true}, nil)
	draw("call")
	activeCall.hangup()
	allResults("hen", 0)
	draw("all-search")
	dismissSheet()
}
func TestGeneratedMediaOnly(t *testing.T) {
	exe, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("no ffmpeg")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	for _, video := range []bool{false, true} {
		src := "sine=frequency=500:sample_rate=16000:duration=0.5"
		if video {
			src = "testsrc2=size=160x120:rate=24:duration=0.5"
		}
		cmd := mediaCommand(ctx, exe, captureArgs([]string{"-f", "lavfi", "-i", src}, video)...)
		buf, e := cmd.Output()
		if e != nil {
			t.Fatal(e)
		}
		count := 0
		var rebuilt bytes.Buffer
		if video {
			e = zalo.ReadVideoStream(bytes.NewReader(buf), func(p []byte) bool { count++; rebuilt.Write(p); return true })
		} else {
			o := oggWriter{w: &rebuilt}
			if err := o.headers(); err != nil {
				t.Fatal(err)
			}
			e = zalo.ReadOpusStream(bytes.NewReader(buf), func(p []byte) bool {
				count++
				if err := o.audio(p); err != nil {
					t.Fatal(err)
				}
				return true
			})
		}
		if e != nil || count < 10 {
			t.Fatal("packet count", count, e)
		}
		decode := mediaCommand(ctx, exe, "-loglevel", "error", "-xerror", "-i", "pipe:0", "-f", "null", "-")
		decode.Stdin = &rebuilt
		if out, e := decode.CombinedOutput(); e != nil {
			t.Fatalf("decode %v %v %.160s", video, e, out)
		}
	}
}

func TestExtendedHiddenStateLifecycleAndGuards(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm công khai", 4)
	s.Describe("99", "Nhóm ẩn riêng tư", 3)
	s.DescribeFriend("55", "Bạn ẩn", "")
	installGroups(s, 3)
	live = true

	// 1. Unloaded hidden state (ready=false): fail closed so hidden chats never leak.
	n := &network{requests: make(chan operation, 4)}
	online = n
	groups.filter()
	if !hiddenChat("42") || chatAccess("42") || !selectedBlocked() {
		t.Fatal("unloaded hidden state must block ordinary and hidden chats alike")
	}
	if len(groups.visible()) != 0 {
		t.Fatalf("unloaded hidden state leaked %d conversations in sidebar", len(groups.visible()))
	}
	if n.submit(operation{action: "send", id: "42", text: "blocked"}) {
		t.Fatal("submit permitted before hidden state loaded")
	}

	// 2. Offline / initial fetch error (ready=false, failed=true): remains closed and reports error.
	errCh := make(chan hiddenResult, 1)
	errCh <- hiddenResult{err: errors.New("offline"), generation: 0}
	n.hidden.pending = errCh
	if !n.pollHidden(time.Now()) || n.hidden.ready || !n.hidden.failed {
		t.Fatal("offline hidden load should set failed=true without marking ready")
	}
	if !hiddenChat("42") || chatAccess("42") {
		t.Fatal("offline hidden error leaked chat access")
	}

	// 3. Loaded snapshot with 4-digit PIN: ordinary thread accessible, hidden threads blocked.
	sum := md5.Sum([]byte("2580"))
	pinHash := hex.EncodeToString(sum[:])
	applyHidden(hiddenSnapshot{
		PIN:     pinHash,
		Threads: map[model.ID]bool{"99": true, "u55": true},
	})
	if hiddenChat("42") || !chatAccess("42") {
		t.Fatal("ordinary chat blocked after hidden snapshot loaded")
	}
	if !hiddenChat("99") || chatAccess("99") || !hiddenChat("u55") || chatAccess("u55") {
		t.Fatal("hidden chats accessible without 4-digit PIN")
	}
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "42" {
		t.Fatalf("sidebar leaked hidden chats: visible=%v", vis)
	}
	if !n.submit(operation{action: "send", id: "42", text: "ok"}) {
		t.Fatal("ordinary chat submit failed when hidden state ready")
	}
	<-n.requests
	if n.submit(operation{action: "send", id: "99", text: "secret"}) {
		t.Fatal("hidden chat submit permitted while locked")
	}

	// 4. Refresh error while already ready: preserves known hidden snapshot.
	errCh2 := make(chan hiddenResult, 1)
	errCh2 <- hiddenResult{err: errors.New("network drop"), generation: n.hidden.generation}
	n.hidden.pending = errCh2
	if !n.pollHidden(time.Now()) || !n.hidden.ready || !n.hidden.failed {
		t.Fatal("refresh failure did not preserve ready snapshot")
	}
	if !hiddenChat("99") || hiddenChat("42") {
		t.Fatal("refresh error corrupted known hidden membership")
	}

	// 5. Wrong 4-digit PIN increments failures and locks out after 5 attempts; valid PIN unlocks.
	unlocked := false
	requireHiddenPIN(nil, func() { unlocked = true })
	if sheet == nil || !sheet.secret || !sheet.hidden {
		t.Fatal("expected secret hidden PIN sheet")
	}
	sheet.input = "12"
	sheet.commit()
	if unlocked || sheet.status == "" {
		t.Fatal("accepted non-4-digit hidden PIN")
	}
	for attempt := 1; attempt <= 5; attempt++ {
		sheet.input = "0000"
		sheet.commit()
		if unlocked {
			t.Fatalf("wrong PIN succeeded on attempt %d", attempt)
		}
	}
	if n.hidden.failures != 5 || n.hidden.retry.IsZero() {
		t.Fatalf("expected 5-failure backoff, got failures=%d retry=%v", n.hidden.failures, n.hidden.retry)
	}
	// Reset backoff timer to test valid unlock + auto-relock on expiry.
	n.hidden.retry = time.Time{}
	sheet.input = "2580"
	sheet.commit()
	if !unlocked || !chatAccess("99") || !hiddenChat("99") {
		t.Fatal("valid 4-digit PIN did not unlock hidden access while keeping sidebar hidden")
	}
	if !n.submit(operation{action: "send", id: "99", text: "unlocked"}) {
		t.Fatal("unlocked hidden chat submit rejected")
	}
	<-n.requests

	// 6. Expiry relocks automatically and closes hidden views.
	for idx, r := range groups.rows {
		if r.ID == "99" {
			selected = idx
			break
		}
	}
	infoOpen = true
	if !n.pollHidden(n.hidden.unlockedUntil.Add(time.Second)) {
		t.Fatal("expired hidden PIN did not trigger relock")
	}
	if chatAccess("99") || infoOpen {
		t.Fatal("expired hidden PIN did not revoke access and close views")
	}

	// 7. Stale generation response cannot undo newer local state.
	n.hidden.generation = 4
	staleCh := make(chan hiddenResult, 1)
	staleCh <- hiddenResult{snapshot: hiddenSnapshot{Threads: map[model.ID]bool{}}, generation: 3}
	n.hidden.pending = staleCh
	n.pollHidden(time.Now())
	if !hiddenChat("99") {
		t.Fatal("stale hidden refresh response overwrote newer state")
	}
}
