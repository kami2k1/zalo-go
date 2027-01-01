package desktop

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestRichDraftSwitchAndReopen(t *testing.T) {
	file := testSampleSocial(t)
	setupDraft(t)
	i := sampleGroup(t)
	e := currentDraft()
	e.insert("💬 Hẹn ")
	if !e.mention(personChoice{id: "321", name: "Tuấn"}) {
		t.Fatal("insert")
	}
	e.toggleStyle("b")
	e.urgency = model.UrgencyImportant
	want := draft
	choose(3)
	if draft != "" || len(currentDraft().mentions) != 0 {
		t.Fatal("leaked mention")
	}
	currentDraft().insert(want)
	choose(i)
	check := func() {
		t.Helper()
		e := currentDraft()
		if draft != want || len(e.mentions) != 1 || e.mentions[0].Offset != units("💬 Hẹn ") || len(e.styles) != 1 || e.urgency != 1 || len(e.undo) != 0 {
			t.Fatal("marks", e.editState)
		}
	}
	check()
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	local, err = openSample(file)
	if err != nil {
		t.Fatal(err)
	}
	local.selectThread(i)
	check()
	submit()
	choose(3)
	if len(currentDraft().styles) != 0 || len(currentDraft().mentions) != 0 {
		t.Fatal("inherited marks from identical text")
	}
	choose(i)
	if draft != "" || len(editor.styles) != 0 || len(editor.mentions) != 0 || editor.urgency != 0 {
		t.Fatal("sent draft restored")
	}
}

func TestLiveRichDraftAndFailedSend(t *testing.T) {
	setupDraft(t)
	n := &network{}
	currentDraft().insert("Sau ")
	currentDraft().mention(personChoice{id: "456", name: "Dung"})
	currentDraft().toggleStyle("i")
	// Move caret to middle and keep undo history so we verify failed send never disrupts active editing.
	currentDraft().move(4, false)
	wantNewDraft := draft
	wantNewUndo := len(editor.undo)
	n.saveDraft("u40", draft)

	op := operation{
		id:       "u40",
		localID:  "cli-fail-1",
		text:     "💬 @Linh",
		richText: richText{mentions: []model.Mention{{UID: "78", Offset: 3, Length: 5}}, styles: []model.StyleSpan{{Start: 0, Len: 2, Style: "u"}}, urgency: 2},
	}
	// Send failure while user is ALREADY typing a new message MUST NOT overwrite or prepend into the new draft.
	text, raw := failedDraft(op, draft, draftMetadata(draft))
	openDraft(text, raw)
	if draft != wantNewDraft || editor.head != 4 || len(editor.undo) != wantNewUndo {
		t.Fatalf("failed send disrupted active typing: draft=%q head=%d undo=%d", draft, editor.head, len(editor.undo))
	}
	if len(editor.mentions) != 1 || editor.mentions[0].UID != "456" || editor.mentions[0].Offset != units("Sau ") || len(editor.styles) != 1 || editor.styles[0].Style != "i" || editor.urgency != 0 {
		t.Fatalf("failed send polluted active draft marks: %+v", editor.editState)
	}
	n.storeDraft("u40", text, raw)

	// Verify failed old message is preserved separately with full rich metadata.
	stashed, ok := peekFailedDraft("u40")
	if !ok || stashed.text != "💬 @Linh" || len(stashed.mentions) != 1 || stashed.mentions[0].Offset != 3 || len(stashed.styles) != 1 || stashed.urgency != 2 {
		t.Fatalf("failed draft not preserved separately: ok=%v entry=%+v", ok, stashed)
	}

	// Save to encrypted SQLite archive and verify no plaintext draft/mentions leak on disk.
	root := t.TempDir()
	a, err := openArchive(root, "51")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.savePrefs(accountPrefs{Drafts: n.drafts, DraftMarks: n.draftMarks}); err != nil {
		t.Fatal(err)
	}
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if err != nil || bytes.Contains(disk, []byte("@Dung")) || bytes.Contains(disk, []byte("mentions")) {
		t.Fatal("unsafe draft", err)
	}
	b, err := openArchive(root, "51")
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	p, err := b.prefs()
	if err != nil {
		t.Fatal(err)
	}
	back := network{drafts: p.Drafts, draftMarks: p.DraftMarks}
	back.openDraft("u40")
	if draft != wantNewDraft || len(editor.mentions) != 1 || editor.mentions[0].Offset != units("Sau ") || len(editor.styles) != 1 || editor.styles[0].Start != 0 || editor.urgency != 0 {
		t.Fatalf("reopened draft corrupted: text=%q state=%+v", draft, editor.editState)
	}
	// Attempting to restore failed draft while composer is non-empty must NOT overwrite user's draft.
	if restoreFailedDraftIfEmpty("u40") || draft != wantNewDraft {
		t.Fatal("restoreFailedDraftIfEmpty overwrote non-empty composer")
	}
	// Clear user's new draft -> now restoring the stashed failed draft succeeds cleanly!
	back.storeDraft("u40", "", "")
	if len(back.drafts)+len(back.draftMarks) != 0 {
		t.Fatal("not cleared")
	}
	openDraft("", "")
	if !restoreFailedDraftIfEmpty("u40") {
		t.Fatal("failed draft was not restored into empty composer")
	}
	if draft != "💬 @Linh" || len(editor.mentions) != 1 || editor.mentions[0].Offset != 3 || len(editor.styles) != 1 || editor.styles[0].Style != "u" || editor.urgency != 2 {
		t.Fatalf("restored failed draft lost metadata: text=%q state=%+v", draft, editor.editState)
	}
	// Direct failedDraft into empty composer restores immediately.
	emptyText, emptyRaw := failedDraft(op, "", "")
	openDraft(emptyText, emptyRaw)
	if draft != "💬 @Linh" || len(editor.mentions) != 1 || editor.urgency != 2 {
		t.Fatalf("failedDraft into empty composer failed: text=%q state=%+v", draft, editor.editState)
	}
	if x := decodeDraftMarks("💬", encodeDraftMarks(richText{styles: []model.StyleSpan{{Start: 1, Len: 1, Style: "b"}}})); len(x.styles) != 0 {
		t.Fatal("split surrogate")
	}
	if x := decodeDraftMarks("o\u031b\u0301", encodeDraftMarks(richText{styles: []model.StyleSpan{{Start: 0, Len: 2, Style: "b"}}})); len(x.styles) != 0 {
		t.Fatal("split combining cluster")
	}
}

func TestCloudCheckpointResumeIsolation(t *testing.T) {
	root := t.TempDir()
	a, e := openArchive(root, "111")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const cursor = "id-908-opaque-continuation"
	fetch := func(context.Context, model.ID, cloudCursor) (cloudBatch, error) {
		return cloudBatch{messages: []inbox.Message{{ID: "1", At: 123, Text: "one"}}, next: cloudCursor{mid: cursor, old: true}, more: true}, nil
	}
	_, n, e := syncCloud(ctx, a, "22", cloudCursor{mid: "0"}, fetch, func(int, int) { cancel() })
	if !errors.Is(e, context.Canceled) || n != 1 {
		t.Fatal("cancel", e, n)
	}
	if e = a.close(); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(filepath.Join(a.dir, "history.db"))
	if e != nil || bytes.Contains(data, []byte(cursor)) {
		t.Fatal("cursor exposed")
	}
	a, e = openArchive(root, "111")
	if e != nil {
		t.Fatal(e)
	}
	defer a.close()
	for _, id := range []model.ID{"23", "24"} {
		if c, e := a.resumeCloud(t.Context(), id); e != nil || c.mid != "0" {
			t.Fatal("bad scope", c, e)
		}
	}
	c, e := a.resumeCloud(t.Context(), "22")
	if e != nil || c.mid != cursor || !c.old {
		t.Fatal("restart", c, e)
	}
	other, e := openArchive(root, "222")
	if e != nil {
		t.Fatal(e)
	}
	defer other.close()
	if c, e := other.resumeCloud(t.Context(), "22"); e != nil || c.mid != "0" {
		t.Fatal("account leaked")
	}
	calls := 0
	read := func(_ context.Context, id model.ID, from cloudCursor) (cloudBatch, error) {
		calls++
		if calls == 1 && (id != "22" || from != c) || calls == 2 && (id != "23" || from.mid != "0") {
			t.Fatal("bad cursor", id, from)
		}
		return cloudBatch{messages: []inbox.Message{{ID: "2", At: 124, Text: "two"}}}, nil
	}
	done, more, total, e := syncSelection(t.Context(), a, []syncTarget{{"22", "One"}, {"23", "Two"}}, read, func(string) {})
	if done != 2 || more != 0 || total != 2 || e != nil || calls != 2 {
		t.Fatal(done, more, total, e, calls)
	}
	if cur, e := a.resumeCloud(t.Context(), "22"); e != nil || cur.mid != "0" {
		t.Fatal("end marker not cleared")
	}
	if list, e := a.page(t.Context(), "22", inbox.Message{}); e != nil || len(list) != 2 {
		t.Fatal("missing history", list, e)
	}
	if e = a.flushPage([]record{{id: "22", msg: inbox.Message{ID: "3", Text: "must roll back"}}}, &cloudCheckpoint{id: "22", next: cloudCursor{mid: "0"}}); e == nil {
		t.Fatal("invalid checkpoint")
	}
	if list, e := a.page(t.Context(), "22", inbox.Message{}); e != nil || len(list) != 2 {
		t.Fatal("partial transaction")
	}
}

func TestAllSearchPagingAndJump(t *testing.T) {
	a, e := openArchive(t.TempDir(), "11")
	if e != nil {
		t.Fatal(e)
	}
	defer a.close()
	var records []record
	for j := range 182 {
		id := []model.ID{"u20", "20", "999"}[j%3]
		records = append(records, record{id: id, msg: inbox.Message{ID: strconv.Itoa(j), At: int64(100 + j/5), Text: fmt.Sprintf("Đặt lịch hẹn %d", j)}})
	}
	records = append(records, record{id: "20", msg: inbox.Message{ID: "181"}, recall: true})
	if e = a.flush(records); e != nil {
		t.Fatal(e)
	}
	var first searchHit
	ids := []model.ID{"20", "u20"}
	seen := map[string]bool{}
	var start int64
	for page := range 3 {
		hits, e := a.globalSearch(t.Context(), ids, "DAT LICH HẸN", start)
		if e != nil || len(hits) == 0 || len(hits) > globalPage {
			t.Fatal("page", page, len(hits), e)
		}
		if page == 0 {
			first = hits[0]
		}
		for _, h := range hits {
			if h.thread == "999" || h.mid == "181" || seen[h.mid] {
				t.Fatal("invalid hit", h)
			}
			seen[h.mid] = true
			start = h.seq
		}
	}
	if len(seen) != 121 {
		t.Fatal("count", len(seen))
	}
	r, e := a.around(t.Context(), first.thread, first.mid)
	if e != nil || r.page[r.index].ID != first.mid || len(r.page) > 65 {
		t.Fatal("jump", e)
	}
	if err := a.flush([]record{{id: first.thread, msg: inbox.Message{ID: first.mid}, recall: true}}); err != nil {
		t.Fatal(err)
	}
	if _, e = a.around(t.Context(), first.thread, first.mid); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("recall leaked", e)
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, e = a.globalSearch(ctx, ids, "lich", 0); !errors.Is(e, context.Canceled) {
		t.Fatal("ignored cancel", e)
	}
}
func TestAllSearchSample(t *testing.T) {
	testSampleSocial(t)
	setupDraft(t)
	defer closeGlobalSearch()
	currentDraft().insert("giữ lại")
	// Ctrl+K opens inline global search pane without touching draft.
	keyDown('k', true)
	if !globalSearch.active || focus != "search" {
		t.Fatalf("Ctrl+K should open inline global search: active=%v focus=%q", globalSearch.active, focus)
	}
	appendSearchInput("tien do")
	if len(globalSearch.messages) == 0 {
		t.Fatal("inline global search found no sample messages for 'tien do'")
	}
	closeGlobalSearch()
	// Verify full paginated global search sheet & message jump preserving draft.
	allSearch("")
	if sheet == nil {
		t.Fatal("allSearch sheet")
	}
	sheet.input = "tien do"
	sheet.commit()
	if len(sheet.rows) != globalPage+1 {
		t.Fatal("page size", len(sheet.rows))
	}
	sheetPick(t, "Xem thêm kết quả")
	sheet.selectAt(len(sheet.rows) - 1)
	if sheet != nil || selected != 7 || groups.dbOffset != 64 || groups.page[groups.pageOffset].Text != "Việc số 1 · Kiểm tra tiến độ và cập nhật tài liệu" {
		t.Fatal("sample jump", selected, groups.dbOffset, groups.pageOffset)
	}
	choose(3)
	if draft != "giữ lại" {
		t.Fatal("lost draft")
	}
}

func TestContinuityMediaQuotesAndRecalledRestore(t *testing.T) {
	setupDraft(t)
	testSocialState(t)

	const (
		bigMsgID  = "90071992547409931234"
		bigUID    = "90071992547409939876"
		bigCliID  = "90071992547409935555"
		quoteTime = int64(1734500123456)
	)
	cases := []struct {
		name     string
		kind     model.MsgType
		payload  string
		text     string
		wantText string
		check    func(t *testing.T, restored inbox.Message)
	}{
		{
			name:     "photo",
			kind:     model.MsgTypePhoto,
			payload:  `{"href":"https://f.zadn.vn/photo.jpg","thumb":"https://f.zadn.vn/thumb.jpg","description":"Ảnh hóa đơn","width":1200,"height":900}`,
			text:     "[Hình ảnh]",
			wantText: "[Hình ảnh] Ảnh hóa đơn",
			check: func(t *testing.T, m inbox.Message) {
				if m.Plain || m.Card().Thumbnail != "https://f.zadn.vn/thumb.jpg" || m.Card().Width != 1200 {
					t.Fatalf("photo quote collapsed: plain=%v card=%+v", m.Plain, m.Card())
				}
			},
		},
		{
			name:     "file",
			kind:     model.MsgTypeFile,
			payload:  `{"title":"hop-dong.pdf","href":"https://f.zadn.vn/hop-dong.pdf","params":"{\"fileSize\":4096,\"mimeType\":\"application/pdf\"}"}`,
			text:     "[Tệp] hop-dong.pdf",
			wantText: "[Tệp] hop-dong.pdf",
			check: func(t *testing.T, m inbox.Message) {
				if m.Plain || m.Card().FileName != "hop-dong.pdf" || m.Card().Size != 4096 {
					t.Fatalf("file quote collapsed: plain=%v card=%+v", m.Plain, m.Card())
				}
			},
		},
		{
			name:     "sticker",
			kind:     model.MsgTypeSticker,
			payload:  `{"id":42,"cateId":7,"stickerUrl":"https://zalo-api.zadn.vn/s.png"}`,
			text:     "[Sticker]",
			wantText: "[Sticker]",
			check: func(t *testing.T, m inbox.Message) {
				if m.Plain || m.Kind() != model.MsgTypeSticker || m.QuoteRef().CliMsgType != model.MsgTypeSticker.CliMsgType() {
					t.Fatalf("sticker quote collapsed: plain=%v kind=%q ref=%+v", m.Plain, m.Kind(), m.QuoteRef())
				}
			},
		},
		{
			name:     "voice",
			kind:     model.MsgTypeVoice,
			payload:  `{"href":"https://f.zadn.vn/voice.m4a","duration":65000}`,
			text:     "[Tin nhắn thoại]",
			wantText: "[Tin nhắn thoại 1:05]",
			check: func(t *testing.T, m inbox.Message) {
				if m.Plain || m.Card().DurationMS != 65000 {
					t.Fatalf("voice quote collapsed: plain=%v card=%+v", m.Plain, m.Card())
				}
			},
		},
		{
			name:     "video",
			kind:     model.MsgTypeVideo,
			payload:  `{"href":"https://f.zadn.vn/clip.mp4","thumb":"https://f.zadn.vn/clip.jpg","duration":125000,"description":"Bản demo"}`,
			text:     "[Video]",
			wantText: "[Video 2:05] Bản demo",
			check: func(t *testing.T, m inbox.Message) {
				if m.Plain || m.Card().DurationMS != 125000 || m.Card().Thumbnail != "https://f.zadn.vn/clip.jpg" {
					t.Fatalf("video quote collapsed: plain=%v card=%+v", m.Plain, m.Card())
				}
			},
		},
		{
			name:     "link",
			kind:     model.MsgTypeLink,
			payload:  `{"href":"https://zalo.me/pc","title":"Zalo PC","desc":"Bản máy tính"}`,
			text:     "Zalo PC",
			wantText: "[Liên kết] Zalo PC",
			check: func(t *testing.T, m inbox.Message) {
				if m.Plain || m.Kind() != model.MsgTypeLink || m.Card().URL != "https://zalo.me/pc" {
					t.Fatalf("link quote collapsed: plain=%v kind=%q card=%+v", m.Plain, m.Kind(), m.Card())
				}
			},
		},
	}

	root := t.TempDir()
	for idx, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg := inbox.Message{
				ID:       bigMsgID,
				ClientID: bigCliID,
				UID:      bigUID,
				Sender:   "Mai Anh",
				At:       quoteTime,
				Text:     tc.text,
				Extra:    inbox.Metadata(model.Message{MsgID: bigMsgID, CliMsgID: bigCliID, UIDFrom: bigUID, TimestampMS: quoteTime, MsgType: tc.kind, RawContent: json.RawMessage(tc.payload)}),
			}
			if !canQuote(msg) {
				t.Fatalf("expected %s to be quotable", tc.name)
			}
			if got := quotePreviewLabel(msg); got != tc.wantText {
				t.Fatalf("quotePreviewLabel got %q want %q", got, tc.wantText)
			}
			// Save draft with media quote into encrypted archive, reopen cold, and restore!
			openDraft("", "")
			currentDraft().insert("Trả lời " + tc.name)
			replyTo = &msg
			n := &network{}
			threadID := model.ID(fmt.Sprintf("g%d", 900+idx))
			n.saveDraft(threadID, draft)

			a, err := openArchive(filepath.Join(root, tc.name), "700")
			if err != nil {
				t.Fatal(err)
			}
			if err = a.savePrefs(accountPrefs{Drafts: n.drafts, DraftMarks: n.draftMarks}); err != nil {
				t.Fatal(err)
			}
			if err = a.close(); err != nil {
				t.Fatal(err)
			}
			b, err := openArchive(filepath.Join(root, tc.name), "700")
			if err != nil {
				t.Fatal(err)
			}
			defer b.close()
			prefs, err := b.prefs()
			if err != nil {
				t.Fatal(err)
			}
			replyTo = nil
			groups = nil
			reopened := network{drafts: prefs.Drafts, draftMarks: prefs.DraftMarks}
			reopened.openDraft(threadID)
			if replyTo == nil {
				t.Fatalf("media quote not restored for %s", tc.name)
			}
			if replyTo.ID != bigMsgID || replyTo.UID != bigUID || replyTo.ClientID != bigCliID || replyTo.Sender != "Mai Anh" || replyTo.At != quoteTime || replyTo.Kind() != tc.kind {
				t.Fatalf("restored quote identity/type mismatch: %+v", *replyTo)
			}
			ref := replyTo.QuoteRef()
			if ref.MsgID != bigMsgID || ref.OwnerUID != bigUID || ref.Timestamp != quoteTime || ref.AttachJSON == "" {
				t.Fatalf("QuoteRef lost metadata: %+v", ref)
			}
			tc.check(t, *replyTo)
		})
	}

	// Recalled original message MUST NOT be restored into replyTo, while preserving draft text/styles/mentions.
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm thử", 3)
	s.Add(event.GroupMessage{GroupID: "42", Message: model.Message{
		MsgID: bigMsgID, CliMsgID: bigCliID, UIDFrom: bigUID, SenderName: "Mai Anh", TimestampMS: quoteTime,
		MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(`{"href":"https://f.zadn.vn/p.jpg","thumb":"https://f.zadn.vn/t.jpg"}`),
	}})
	installGroups(s, 1)
	selected = 0
	page, _, _ := s.Page(0, -1, 10)
	if len(page) != 1 {
		t.Fatal("expected message in store")
	}
	openDraft("", "")
	currentDraft().insert("Giữ lại bản nháp ")
	currentDraft().mentionAll()
	currentDraft().toggleStyle("b")
	replyTo = &page[0]
	n := &network{}
	n.saveDraft("42", draft)

	// Recall original message, then reopen draft!
	s.Recall("42", bigMsgID)
	replyTo = nil
	n.openDraft("42")
	if replyTo != nil {
		t.Fatalf("recalled original message was resurrected into replyTo: %+v", *replyTo)
	}
	if draft != "Giữ lại bản nháp @All " || len(editor.mentions) != 1 || len(editor.styles) != 1 {
		t.Fatalf("draft text/marks lost when quoted message was recalled: text=%q state=%+v", draft, editor.editState)
	}
	if draftQuoteID(n.draftMarks["42"]) != "" {
		t.Fatalf("stale recalled quote was not stripped from draftMarks: %q", n.draftMarks["42"])
	}

	// Missing original message (thread history loaded, quoted ID not found, no archive) must also stay nil and keep draft.
	s2 := inbox.NewPrivate()
	defer s2.Close()
	s2.Describe("43", "Nhóm 2", 2)
	s2.Add(event.GroupMessage{GroupID: "43", Message: model.Message{MsgID: "100", UIDFrom: "2", SenderName: "An", TimestampMS: quoteTime, MsgType: model.MsgTypeText, Content: "Khác"}})
	installGroups(s2, 1)
	selected = 0
	n2 := &network{}
	missingQuote := withDraftQuote(encodeDraftMarks(richText{urgency: model.UrgencyImportant}), inbox.Message{ID: bigMsgID, UID: bigUID, Sender: "Mai Anh", At: quoteTime, Plain: true, Text: "Đã xóa"})
	n2.storeDraft("43", "Vẫn giữ nháp", missingQuote)
	replyTo = nil
	n2.openDraft("43")
	if replyTo != nil || draft != "Vẫn giữ nháp" || editor.urgency != model.UrgencyImportant || draftQuoteID(n2.draftMarks["43"]) != "" {
		t.Fatalf("missing quote handling failed: replyTo=%v draft=%q urgency=%d marks=%q", replyTo, draft, editor.urgency, n2.draftMarks["43"])
	}

	// Verify 1-1 MessageService.Quote and GroupService.Quote wire calls preserve >2^53 IDs and AttachJSON.
	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{"chat": "https://mock.invalid", "group": "https://mock.invalid"}}
	rawSnap, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "quote-session.json")
	if err := os.WriteFile(path, rawSnap, 0600); err != nil {
		t.Fatal(err)
	}
	var routes []string
	client, err := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		routes = append(routes, req.URL.Path)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"clientId":"202","msgId":"90071992547409939999"}}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	mediaMsg := inbox.Message{
		ID: bigMsgID, ClientID: bigCliID, UID: bigUID, Sender: "Mai Anh", At: quoteTime, Text: "[Hình ảnh]",
		Extra: inbox.Metadata(model.Message{MsgID: bigMsgID, CliMsgID: bigCliID, UIDFrom: bigUID, TimestampMS: quoteTime, MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(`{"href":"https://f.zadn.vn/a.jpg","thumb":"https://f.zadn.vn/t.jpg"}`)}),
	}
	for _, op := range []operation{
		{action: "send", id: "u88", direct: true, text: "Đẹp quá", m: mediaMsg},
		{action: "send", id: "88", direct: false, text: "@All xem ảnh", m: mediaMsg, richText: richText{mentions: []model.Mention{{UID: mentionAllID, Offset: 0, Length: 4, Type: mentionTypeAll}}}},
	} {
		id, err := perform(t.Context(), client, &op)
		if err != nil || id != "90071992547409939999" {
			t.Fatalf("quote perform failed: id=%q err=%v", id, err)
		}
	}
	if strings.Join(routes, " ") != "/api/message/quote /api/group/quote" {
		t.Fatalf("unexpected quote routes: %v", routes)
	}
}

func TestContinuitySwitchTwoChatsAndFailedSendSafety(t *testing.T) {
	setupDraft(t)
	testSocialState(t)

	photoMsg := inbox.Message{
		ID: "90071992547409931001", ClientID: "c1", UID: "90071992547409932002", Sender: "Lan", At: 1734500001000, Text: "[Hình ảnh]",
		Extra: inbox.Metadata(model.Message{MsgID: "90071992547409931001", CliMsgID: "c1", UIDFrom: "90071992547409932002", TimestampMS: 1734500001000, MsgType: model.MsgTypePhoto, RawContent: json.RawMessage(`{"href":"https://f.zadn.vn/1.jpg","thumb":"https://f.zadn.vn/t1.jpg"}`)}),
	}
	fileMsg := inbox.Message{
		ID: "90071992547409931002", ClientID: "c2", UID: "90071992547409932003", Sender: "Hùng", At: 1734500002000, Text: "[Tệp] spec.pdf",
		Extra: inbox.Metadata(model.Message{MsgID: "90071992547409931002", CliMsgID: "c2", UIDFrom: "90071992547409932003", TimestampMS: 1734500002000, MsgType: model.MsgTypeFile, RawContent: json.RawMessage(`{"title":"spec.pdf","href":"https://f.zadn.vn/spec.pdf"}`)}),
	}

	n := &network{}
	// Compose rich draft in Chat A (group "100").
	openDraft("", "")
	e := currentDraft()
	e.insert("📌 ")
	e.mentionAll()
	e.insert("xem ảnh nhé")
	e.anchor, e.head = 0, e.end()
	e.toggleStyle("b")
	e.toggleStyle("c_db342e")
	e.toggleStyle("lst_1")
	e.urgency = model.UrgencyImportant
	replyTo = &photoMsg
	draftA := draft
	n.saveDraft("100", draft)

	// Switch to Chat B (1-1 "u200") and compose another rich draft with file quote.
	replyTo = nil
	openDraft("", "")
	e = currentDraft()
	e.insert("Đã nhận tệp 👍🏽")
	e.toggleStyle("i")
	e.urgency = model.UrgencyUrgent
	replyTo = &fileMsg
	draftB := draft
	n.saveDraft("u200", draft)

	// While actively typing in Chat B, BOTH a background failure (Chat A) and foreground failure (Chat B) arrive!
	failA := operation{id: "100", localID: "fail-A", text: "Tin cũ nhóm A thất bại", richText: richText{urgency: model.UrgencyUrgent}}
	failB := operation{id: "u200", localID: "fail-B", text: "Tin cũ chat B thất bại", richText: richText{styles: []model.StyleSpan{{Start: 0, Len: 3, Style: "u"}}}}

	// Background failure on Chat A must NOT overwrite Chat A's saved draft.
	tA, rA := failedDraft(failA, n.drafts["100"], n.draftMarks["100"])
	n.storeDraft("100", tA, rA)
	if n.drafts["100"] != draftA {
		t.Fatalf("background failure overwrote Chat A draft: got=%q want=%q", n.drafts["100"], draftA)
	}
	// Foreground failure on Chat B must NOT overwrite Chat B's active composer draft.
	tB, rB := failedDraft(failB, draft, draftMetadata(draft))
	openDraft(tB, rB)
	n.storeDraft("u200", tB, rB)
	if draft != draftB || replyTo == nil || replyTo.ID != fileMsg.ID {
		t.Fatalf("foreground failure overwrote Chat B draft/reply: draft=%q replyTo=%+v", draft, replyTo)
	}
	// Both failed sends are preserved separately!
	if fa, ok := peekFailedDraft("100"); !ok || fa.text != failA.text {
		t.Fatalf("missing stashed failure for Chat A: %+v", fa)
	}
	if fb, ok := peekFailedDraft("u200"); !ok || fb.text != failB.text {
		t.Fatalf("missing stashed failure for Chat B: %+v", fb)
	}

	// Close & reopen encrypted archive, then switch back and forth between Chat A and Chat B.
	root := t.TempDir()
	a, err := openArchive(root, "88")
	if err != nil {
		t.Fatal(err)
	}
	if err = a.savePrefs(accountPrefs{Drafts: n.drafts, DraftMarks: n.draftMarks}); err != nil {
		t.Fatal(err)
	}
	if err = a.close(); err != nil {
		t.Fatal(err)
	}
	b, err := openArchive(root, "88")
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	prefs, err := b.prefs()
	if err != nil {
		t.Fatal(err)
	}
	groups = nil
	reopened := network{drafts: prefs.Drafts, draftMarks: prefs.DraftMarks}
	replyTo = nil
	reopened.openDraft("100")
	if draft != draftA || len(editor.mentions) != 1 || editor.mentions[0].UID != mentionAllID || editor.mentions[0].Offset != units("📌 ") || editor.urgency != model.UrgencyImportant || replyTo == nil || replyTo.Kind() != model.MsgTypePhoto {
		t.Fatalf("Chat A restore mismatch: draft=%q state=%+v reply=%+v", draft, editor.editState, replyTo)
	}
	if len(editor.styles) != 1 || !strings.Contains(editor.styles[0].Style, "c_db342e") || !strings.Contains(editor.styles[0].Style, "lst_1") {
		t.Fatalf("Chat A color/list style lost: %+v", editor.styles)
	}
	replyTo = nil
	reopened.openDraft("u200")
	if draft != draftB || len(editor.mentions) != 0 || editor.urgency != model.UrgencyUrgent || replyTo == nil || replyTo.Kind() != model.MsgTypeFile || replyTo.Card().FileName != "spec.pdf" {
		t.Fatalf("Chat B restore mismatch: draft=%q state=%+v reply=%+v", draft, editor.editState, replyTo)
	}
}

func TestContinuityTypingNetworkAndIncomingEvent(t *testing.T) {
	setupDraft(t)
	testSocialState(t)
	oldDown := connectionDown.Load()
	connectionDown.Store(false)
	t.Cleanup(func() { connectionDown.Store(oldDown) })

	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{"chat": "https://mock.invalid", "group": "https://mock.invalid"}}
	rawSnap, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "typing-session.json")
	if err := os.WriteFile(path, rawSnap, 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var routes []string
	client, err := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, req.URL.Path)
		mu.Unlock()
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: req, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{}}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u555", "Bạn 1-1", 0)
	s.Describe("999", "Nhóm thử", 5)
	installGroups(s, 2)
	var wg sync.WaitGroup
	n := &network{c: client, ctx: t.Context(), wg: &wg, current: "u555"}
	n.listenActivity()

	// Explicit-off: when Sharing.Typing is false -> ZERO network requests!
	selected = 0
	personal().Sharing.Typing = false
	n.notifyTyping()
	wg.Wait()
	if len(routes) != 0 {
		t.Fatalf("typing fired while Sharing.Typing is false: %v", routes)
	}

	// Enabled (Real Zalo PC default ON via ensureDefaultSharing): 1-1 sends /api/message/typing and debounces repeat within 4s.
	personal().Sharing.DefaultsApplied = false
	ensureDefaultSharing(personal())
	if !personal().Sharing.Typing {
		t.Fatal("ensureDefaultSharing must default Sharing.Typing to true matching Real Zalo PC")
	}
	n.notifyTyping()
	n.notifyTyping() // debounced
	wg.Wait()
	if strings.Join(routes, " ") != "/api/message/typing" {
		t.Fatalf("1-1 typing mismatch: %v", routes)
	}

	// Group thread sends /api/group/typing and debounces repeat within 4s.
	selected = 1
	n.current = "999"
	n.notifyTyping()
	n.notifyTyping() // debounced
	wg.Wait()
	if strings.Join(routes, " ") != "/api/message/typing /api/group/typing" {
		t.Fatalf("group typing mismatch: %v", routes)
	}

	// Offline and left group suppress outgoing typing.
	connectionDown.Store(true)
	n.sharing.typingDue = time.Time{}
	n.notifyTyping()
	wg.Wait()
	connectionDown.Store(false)
	groups.rows[1].Left = true
	n.notifyTyping()
	wg.Wait()
	if len(routes) != 2 {
		t.Fatalf("offline or left group sent typing: %v", routes)
	}

	// Incoming Dispatcher.OnTyping (CORE-0199): self ignored, 1-1 vs group scoped, 4s expiry.
	waitTyping := func(want model.ID, at time.Time) bool {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			n.activityTick(at)
			if n.activity.typing == want {
				return true
			}
			time.Sleep(5 * time.Millisecond)
		}
		return n.activity.typing == want
	}
	now := time.Now()
	_ = client.Handle.Dispatch(t.Context(), event.Typing{UID: "777", GroupID: "999", IsGroup: true}) // self -> ignored
	time.Sleep(25 * time.Millisecond)
	if n.activityTick(now) || n.activity.typing != "" {
		t.Fatal("self typing event was not ignored")
	}
	_ = client.Handle.Dispatch(t.Context(), event.Typing{UID: "888", GroupID: "999", IsGroup: true})
	if !waitTyping("999", now) {
		t.Fatalf("group incoming typing not reflected: %q", n.activity.typing)
	}
	if !n.activityTick(now.Add(5*time.Second)) || n.activity.typing != "" {
		t.Fatalf("group incoming typing did not expire: %q", n.activity.typing)
	}
	n.current = "u555"
	_ = client.Handle.Dispatch(t.Context(), event.Typing{UID: "555", IsGroup: false})
	if !waitTyping("u555", now) {
		t.Fatalf("1-1 incoming typing not reflected: %q", n.activity.typing)
	}
}
