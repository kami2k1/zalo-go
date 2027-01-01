package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func inChatQueryFixture(t *testing.T) (*archive, inChatSource) {
	t.Helper()
	a, err := openArchive(t.TempDir(), "101")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.close() })
	return a, inChatSource{id: "u212", a: a}
}

func inChatQueryMessage(id int, at int64, kind model.MsgType, caption string) inbox.Message {
	m := inbox.Message{ID: strconv.Itoa(id), ThreadID: "u212", At: at, UID: "212", Sender: "Peer", Text: caption}
	if kind == model.MsgTypeText {
		m.Plain = true
		return m
	}
	body, _ := json.Marshal(map[string]any{"title": caption, "fileSize": 119})
	m.Extra = inbox.Extra{Type: kind, Payload: body}.Encode()
	m.Text = "[Hình ảnh]"
	return m
}

func requireInChatIDs(t *testing.T, items []inbox.Message, ids ...string) {
	t.Helper()
	got := make([]string, len(items))
	for i, m := range items {
		got[i] = m.ID
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("got ids %v, want %v", got, ids)
	}
}

func TestInChatQueryExactThreadTypesFiltersAndTitles(t *testing.T) {
	a, s := inChatQueryFixture(t)
	for i, k := range []model.MsgType{model.MsgTypeText, model.MsgTypeContact, model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeFile, model.MsgTypeSticker, model.MsgTypeGIF, model.MsgTypeVoice, model.MsgTypeLink} {
		m := inChatQueryMessage(i+1, int64(101+i), k, "Đề cương")
		if i == 0 || i == 4 {
			m.Self = true
			m.UID = "101"
		}
		a.Put(s.id, m)
	}
	for i, k := range []model.MsgType{model.MsgTypePhoto, model.MsgTypeVideo, model.MsgTypeFile} {
		a.Put(s.id, inChatQueryMessage(10+i, 121+int64(i), k, ""))
	}
	other := inChatQueryMessage(75, 112, model.MsgTypeText, "Đề cương")
	other.ThreadID = "u213"
	a.Put("u213", other)
	a.drain()
	for _, tc := range []struct {
		f           inChatFilter
		msgs, files []string
	}{
		{inChatFilter{Query: " DE cuong "}, []string{"4", "3", "2", "1"}, []string{"5"}},
		{inChatFilter{Sender: "0"}, []string{"1"}, []string{"5"}},
		{inChatFilter{Sender: "212"}, []string{"4", "3", "2"}, nil},
		{inChatFilter{Sender: "u212", StartMS: 102, EndMS: 103}, []string{"3", "2"}, nil},
		{inChatFilter{Query: "hinh anh"}, nil, nil},
		{inChatFilter{StartMS: 105, EndMS: 105}, nil, []string{"5"}},
		{inChatFilter{StartMS: 105, EndMS: 103}, nil, nil},
		{inChatFilter{}, nil, nil},
	} {
		r := s.run(t.Context(), tc.f, nil)
		if r.Err != nil || r.Partial {
			t.Fatal("query did not finish", r.Err)
		}
		requireInChatIDs(t, r.Messages, tc.msgs...)
		requireInChatIDs(t, r.Files, tc.files...)
	}
}

func TestInChatQueryInterleavesDetachedPageLiveHeadAndArchive(t *testing.T) {
	a, s := inChatQueryFixture(t)
	for i := 1; i <= 410; i++ {
		k := model.MsgTypeText
		if i%5 == 0 {
			k = model.MsgTypeFile
		}
		a.Put(s.id, inChatQueryMessage(i, int64(i), k, "Việt Nam"))
	}
	a.drain()
	detached := inChatQueryMessage(2, 2, model.MsgTypeText, "Việt Nam")
	live := inChatQueryMessage(411, 411, model.MsgTypeText, "Việt Nam")
	s.memory = []inbox.Message{detached, live, detached}
	r := s.run(t.Context(), inChatFilter{Query: "viet"}, nil)
	requireInChatIDs(t, r.Files, "410", "405", "400", "395", "390")
	requireInChatIDs(t, r.Messages, "411", "409", "408", "407", "406")
	if r.Err != nil || !r.MoreMessages || !r.MoreFiles {
		t.Fatal("5+5 independent pagination missing", r.Err)
	}
	s.memory = []inbox.Message{detached, live, detached}
	r = s.run(t.Context(), inChatFilter{Query: "viet", MessageLimit: 55, FileLimit: 5}, nil)
	if len(r.Messages) != 55 || len(r.Files) != 5 || !r.MoreMessages || !r.MoreFiles {
		t.Fatal("expanding one tab affected the other")
	}
	s.memory = []inbox.Message{detached, live, detached}
	r = s.run(t.Context(), inChatFilter{Query: "viet", MessageLimit: 500, FileLimit: 500}, nil)
	if r.Err != nil || r.MoreMessages || r.MoreFiles || len(r.Messages) != 329 || len(r.Files) != 82 {
		t.Fatalf("archive overlap loss %d/%d err=%v", len(r.Messages), len(r.Files), r.Err)
	}
	seen := map[string]bool{}
	for _, page := range [][]inbox.Message{r.Messages, r.Files} {
		for i, m := range page {
			if seen[m.ID] || (i > 0 && m.At > page[i-1].At) {
				t.Fatal("duplicate or out of order")
			}
			seen[m.ID] = true
		}
	}
}

func TestInChatQueryStaleRowRecallClearAndCancellation(t *testing.T) {
	a, s := inChatQueryFixture(t)
	for i := 1; i <= 8; i++ {
		m := inChatQueryMessage(i, 101+int64(i), model.MsgTypeText, "Tài liệu")
		switch i {
		case 2:
			m.Expired = true
		case 3:
			m.Recalled = true
		case 4:
			m.Transient = true
		case 5:
			m.Expires = time.Now().Add(-time.Second).UnixMilli()
		case 6:
			m.ThreadID = "u999"
		case 7:
			m.LocalID = "pending"
		}
		s.memory = append(s.memory, m)
	}
	a.Put(s.id, s.memory[0])
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	a.Forget(s.id, "1")
	if err := a.Flush(); err != nil {
		t.Fatal(err)
	}
	r := s.run(t.Context(), inChatFilter{Query: "tai lieu"}, nil)
	requireInChatIDs(t, r.Messages, "8")
	if err := a.ClearHistoryThrough(s.id, inbox.DeletionBoundary{At: 109}); err != nil {
		t.Fatal(err)
	}
	v := &groupView{rows: []inbox.Row{{ID: s.id}}}
	r.refresh(v, 0, s.id, a)
	if len(r.Messages) != 0 {
		t.Fatal("late result revived cleared messages")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r = s.run(ctx, inChatFilter{Query: "abc"}, nil)
	if !errors.Is(r.Err, context.Canceled) {
		t.Errorf("ignored cancellation: %v", r.Err)
	}
	v.page = []inbox.Message{inChatQueryMessage(10, 500, model.MsgTypeText, "mẫu")}
	result := startInChatQuery(t.Context(), v, 0, nil, inChatFilter{Query: "mau"})
	v.page[0].Text = "changed"
	r = <-result
	requireInChatIDs(t, r.Messages, "10")
	v.rows[0].ID = "u456"
	r.refresh(v, 0, s.id, nil)
	if len(r.Messages) > 0 {
		t.Fatal("retired slot retained result text")
	}
}

func TestInChatQueryEqualTimesAndRareTermAcrossPages(t *testing.T) {
	a, s := inChatQueryFixture(t)
	for i := 1; i <= 349; i++ {
		name := fmt.Sprintf("tin số %d", i)
		if i%41 == 0 {
			name = "hiếm"
		}
		a.Put(s.id, inChatQueryMessage(i, 500, model.MsgTypeText, name))
	}
	a.drain()
	r := s.run(t.Context(), inChatFilter{Query: "hiem", MessageLimit: 50}, nil)
	if r.Err != nil || len(r.Messages) != 8 || r.MoreMessages {
		t.Fatalf("tied timestamps lost hits %d %v", len(r.Messages), r.Err)
	}
}

func TestInChatQueryDocumentAliasAcrossPage(t *testing.T) {
	a, s := inChatQueryFixture(t)
	s.id = "u999"
	a.SetCloudThread(s.id)
	p, m := docViewPair(model.MsgTypeFile)
	a.Put(s.id, p)
	a.Put(s.id, m)
	for i := 0; i < 127; i++ {
		filler := inChatQueryMessage(880+i, m.At+1+int64(i), model.MsgTypeText, "unrelated")
		filler.ThreadID = s.id.String()
		a.Put(s.id, filler)
	}
	a.drain()
	r := s.run(t.Context(), inChatFilter{Query: "sample"}, nil)
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	requireInChatIDs(t, r.Files, m.ID)
}
