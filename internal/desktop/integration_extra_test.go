package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestAttachmentDownloadIsolation(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	client := &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Header.Get("Cookie") != "" || req.URL.Host != "cdn.zadn.vn" {
			t.Fatal("bad destination")
		}
		h := make(http.Header)
		code := 200
		if req.URL.Path == "/redirect" {
			h.Set("Location", "https://example.org/photo")
			code = 302
		}
		return &http.Response{StatusCode: code, Request: req, Header: h, Body: io.NopCloser(strings.NewReader("file content"))}, nil
	})}
	if _, e := downloadAttachment(t.Context(), client, dir, "bad", "https://example.org/file", 100); e == nil || calls != 0 {
		t.Fatal("host restriction")
	}
	if _, e := downloadAttachment(t.Context(), client, dir, "bad", "https://cdn.zadn.vn/redirect", 100); e == nil || calls != 1 {
		t.Fatal("redirect")
	}
	if _, e := downloadAttachment(t.Context(), client, dir, "large", "https://cdn.zadn.vn/img", 5); e == nil {
		t.Fatal("accepted oversize")
	}
	if remain, _ := os.ReadDir(dir); len(remain) != 0 {
		t.Fatal("incomplete file")
	}
	p, e := downloadAttachment(t.Context(), client, dir, "[Tệp] ../../public.exe", "https://cdn.zadn.vn/ok", 100)
	if e != nil || filepath.Dir(p) != dir || filepath.Ext(p) != ".download" {
		t.Fatal(e, p)
	}
	b, e := os.ReadFile(p)
	if e != nil || string(b) != "file content" {
		t.Fatal("content")
	}
}
func TestExtraJournalAndDelete(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()
	var m model.Message
	if json.Unmarshal([]byte("{\"msgId\":\"99\",\"ts\":123,\"msgType\":\"webchat\",\"content\":\"@Tên\",\"mentions\":[{\"uid\":\"321\",\"pos\":0,\"len\":4}],\"textProperties\":{\"styles\":[{\"start\":0,\"len\":4,\"st\":\"i,b\"}]},\"metaData\":{\"urgency\":2}}"), &m) != nil {
		t.Fatal("parse")
	}
	s.Add(event.GroupMessage{Message: m, GroupID: "g222"})
	page, _, e := s.Page(0, -1, 20)
	if e != nil || len(page) != 1 {
		t.Fatal(e)
	}
	x := page[0].Details()
	if len(x.Mentions) != 1 || x.Mentions[0].UID != "321" || len(x.Styles) != 1 || x.Urgency != 2 {
		t.Fatal(x)
	}
	m = model.Message{MsgID: "100", MsgType: model.MsgTypeFile, Attachment: &model.Attachment{Title: "Tệp văn bản", Href: "https://cdn.zadn.vn/item"}}
	s.Add(event.GroupMessage{Message: m, GroupID: "g222"})
	page, _, e = s.Page(0, -1, 20)
	if e != nil || page[0].Details().URL != m.Attachment.Href || strings.Contains(page[0].Text, "https://") {
		t.Fatal(page, e)
	}
	s.Recall("222", "100")
	page, _, e = s.Page(0, -1, 20)
	if e != nil || page[0].Extra != "" || !page[0].Recalled {
		t.Fatal("attachment retained")
	}
}
func TestActivityScopeAndExpiry(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("23", "Nhóm", 2)
	installGroups(s, 4)
	n := &network{
		current:  "23",
		hidden:   knownHiddenState(),
		requests: make(chan operation, 4),
		activity: activityState{events: make(chan activityEvent, 8)},
	}
	online = n
	now := time.Now()
	for _, v := range []activityEvent{{id: "23", kind: composing}, {id: "u23", kind: composing}, {id: "23", mid: "1", kind: readByPeer}, {id: "23", mid: "1", kind: delivered}, {id: "23", kind: leftGroup}} {
		n.activity.events <- v
	}
	if !n.activityTick(now) || n.activity.typing != "" || n.receipt("23", "1") != "Đã xem" || n.receipt("u23", "1") != "" || !s.Left("23") {
		t.Fatal("activity mismatch")
	}
	if n.submit(operation{id: "23", action: "send", text: "fixture"}) {
		t.Fatal("send after leave")
	}
	if len(n.requests) != 0 || toast != "Bạn đã rời nhóm này" {
		t.Fatalf("expected left-group block, got queue=%d toast=%q", len(n.requests), toast)
	}
	n.activity.events <- activityEvent{id: "23", kind: rejoined}
	if !n.activityTick(now.Add(5*time.Second)) || n.activity.typing != "" || s.Left("23") {
		t.Fatal("expiry or rejoin")
	}
	if !n.submit(operation{id: "23", action: "send", text: "after rejoin"}) || len(n.requests) != 1 {
		t.Fatal("send after rejoin should succeed when hidden state is known")
	}
	<-n.requests
	// Explicit unloaded hidden state check: must reject submit even after rejoin.
	n.hidden = hiddenState{}
	if n.submit(operation{id: "23", action: "send", text: "blocked unloaded"}) || len(n.requests) != 0 {
		t.Fatal("unloaded hidden state permitted send")
	}
}
func TestSampleRichTextAndAccount(t *testing.T) {
	testSampleSocial(t)
	sampleGroup(t)
	draft = "Kế hoạch 💡"
	e := currentDraft()
	e.toggleStyle("u")
	e.urgency = 1
	submit()
	if len(groups.page) == 0 || len(groups.page[0].Details().Styles) != 1 || groups.page[0].Details().Urgency != 1 {
		t.Fatal("lost text decoration")
	}
	click(32, 50, false)
	if !userStatusPopoverOpen() {
		t.Fatal("expected self avatar click to open user status popover")
	}
	px, py, pw, _ := userStatusPopoverBounds()
	rows := userStatusPopoverRowRects(px, py, pw)
	click(int(rows[0].X+rows[0].W/2), int(rows[0].Y+rows[0].H/2), false)
	if userStatusPopoverOpen() || social == nil || social.mode != "profile" || !social.profileSelf {
		t.Fatalf("expected self profile modal after clicking Hồ sơ của bạn, popover=%v social=%v", userStatusPopoverOpen(), social)
	}
	social.enterEditProfile()
	if social.mode != "editProfile" {
		t.Fatalf("expected editProfile mode, got %q", social.mode)
	}
	social.editName = "Mai Anh"
	social.submitEditProfile()
	acceptSocial(t)
	local.reload()
	if !strings.Contains(groups.summary, "Mai Anh") {
		t.Fatalf("sample name lost, summary=%q", groups.summary)
	}
}
func TestLabelAndSheetCancel(t *testing.T) {
	testSampleSocial(t)
	labels, e := decodeLabels([]byte("{\"data\":{\"labelData\":\"[{\\\"id\\\":8,\\\"text\\\":\\\"Áo\\\",\\\"conversations\\\":[\\\"g100\\\"]}]\"}}"))
	if e != nil || len(labels) != 1 || labels[0].Text != "Áo" {
		t.Fatal(labels, e)
	}
	d := newSheet("Lịch sử", nil)
	ctx, cancel := context.WithCancel(t.Context())
	d.cancel = cancel
	d.pending = make(chan sheetReply)
	d.close(false)
	if !errors.Is(ctx.Err(), context.Canceled) || sheet != nil {
		t.Fatal("worker remained active")
	}
	d = newSheet("Kiểm tra", nil)
	d.write = true
	d.pending = make(chan sheetReply)
	d.close(false)
	if sheet != d {
		t.Fatal("lost pending write")
	}
}
func TestSyntheticVoiceMessage(t *testing.T) {
	exe, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("no FFmpeg")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	data, e := encodeNote(ctx, exe, []string{"-f", "lavfi", "-i", "sine=frequency=900:duration=1:sample_rate=32000"}, nil)
	if e != nil || len(data) < 256 {
		t.Fatal(e)
	}
	cmd := mediaCommand(ctx, exe, "-loglevel", "error", "-xerror", "-i", "pipe:0", "-f", "null", "-")
	cmd.Stdin = bytes.NewReader(data)
	if e := cmd.Run(); e != nil {
		t.Fatal(e)
	}
}
func TestVoicePlaybackDummy(t *testing.T) {
	exe, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("FFmpeg unavailable")
	}
	t.Setenv("SDL_AUDIODRIVER", "dummy")
	t.Setenv("SDL_VIDEODRIVER", "dummy")
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	data, e := encodeNote(ctx, exe, []string{"-f", "lavfi", "-i", "sine=frequency=700:duration=0.35:sample_rate=32000"}, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = playNote(ctx, bytes.NewReader(data), false); e != nil {
		t.Fatal(e)
	}
}
func TestCallOfferNeverAutoAnswers(t *testing.T) {
	testSampleSocial(t)
	oldLock := screenLock
	t.Cleanup(func() {
		stopIncomingRingtone()
		screenLock = oldLock
	})
	n := &network{hidden: knownHiddenState(), callSignals: make(chan event.CallSignal, 4)}
	online = n
	n.callSignals <- event.CallSignal{Action: "request", Data: []byte("{\"callId\":45,\"uidN\":\"234\",\"callType\":1}")}
	if !n.tickCalls() || n.offer == nil || !n.offer.presented || sheet != nil || incomingCallTypeLabel(n.offer) != "Cuộc gọi video đến" || activeCall != nil {
		t.Fatal("unexpected call state")
	}
	n.callSignals <- event.CallSignal{Action: "cancel", CallID: 45}
	if !n.tickCalls() || sheet != nil || n.offer != nil || activeCall != nil || incomingRingtoneActive() {
		t.Fatal("cancel")
	}
	// While app lock is active, an incoming call must never pop UI, ring, or auto-answer.
	screenLock.mode = "unlock"
	n.callSignals <- event.CallSignal{Action: "request", Data: []byte("{\"callId\":46,\"uidN\":\"234\",\"callType\":0}")}
	n.tickCalls()
	if sheet != nil || activeCall != nil || n.offer == nil || n.offer.presented || activeIncomingCallOffer() != nil {
		t.Fatal("incoming call leaked UI or auto-answered while app locked")
	}
	n.callSignals <- event.CallSignal{Action: "cancel", CallID: 46}
	n.tickCalls()
	if n.offer != nil || activeCall != nil {
		t.Fatal("locked call cancel failed")
	}
}

func TestIntegrationHiddenStatesAndArchivePersistence(t *testing.T) {
	testSocialState(t)
	root := t.TempDir()
	a, err := openArchive(root, "808")
	if err != nil {
		t.Fatal(err)
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.SetSink(a)
	s.Describe("10", "Nhóm thường", 5)
	s.Describe("20", "Nhóm ẩn", 2)
	s.Add(event.GroupMessage{GroupID: "10", Message: model.Message{MsgID: "1001", Content: "Từ khóa kiểm thử chung", MsgType: model.MsgTypeText, TimestampMS: 1700000001000}})
	s.Add(event.GroupMessage{GroupID: "20", Message: model.Message{MsgID: "2001", Content: "Từ khóa kiểm thử bí mật", MsgType: model.MsgTypeText, TimestampMS: 1700000002000}})
	s.SetSink(nil)
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a2, err := openArchive(root, "808")
	if err != nil {
		t.Fatal(err)
	}
	defer a2.close()

	installGroups(s, 2)
	live = true
	n := &network{archive: a2, hidden: knownHiddenState(), requests: make(chan operation, 4)}
	online = n
	applyHidden(hiddenSnapshot{Threads: map[model.ID]bool{"20": true}})

	// Verify persisted hidden snapshot reloads cleanly into a fresh network via initHidden().
	reloaded := &network{archive: a2}
	reloaded.initHidden()
	if !reloaded.hidden.ready || !reloaded.hidden.snapshot.Threads["20"] || reloaded.hidden.snapshot.Threads["10"] {
		t.Fatalf("initHidden did not restore persisted snapshot: %+v", reloaded.hidden)
	}

	// Verify global search honors hidden isolation: searching only visible threads never returns hidden "20".
	visibleIDs := make([]model.ID, 0, len(groups.rows))
	for _, r := range groups.rows {
		if !hiddenChat(r.ID) {
			visibleIDs = append(visibleIDs, r.ID)
		}
	}
	hits, err := a2.globalSearch(t.Context(), visibleIDs, "kiem thu", 0)
	if err != nil || len(hits) != 1 || hits[0].thread != "10" {
		t.Fatalf("global search leaked hidden thread or missed public hit: hits=%+v err=%v", hits, err)
	}

	// Context menu must not open over chat area when selected thread is blocked.
	for i, r := range groups.rows {
		if r.ID == "20" {
			selected = i
			break
		}
	}
	openContext(navEnd+120, top+120)
	if len(menuItems) != 0 {
		t.Fatal("context menu opened on locked hidden conversation")
	}
}
