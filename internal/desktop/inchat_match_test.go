package desktop

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestInChatMatchesWordPrefixesAndAdjacentPhrase(t *testing.T) {
	_, s := inChatQueryFixture(t)
	for _, tc := range []struct {
		text, query string
		want        bool
	}{
		{"Đà Nẵng — hôm nay", "da nang", true},
		{"Đa\u0300—Nă\u0303ng", "ĐÀ n", true},
		{"bao_cao.tài-chính.pdf", "cao tai chi", true},
		{"thay đổi lịch", "hay", false},
		{"học viên thân mến", "hoc vi", true},
		{"học viên thân mến", "ho vien", false},
		{"tích hợp dữ liệu", "lieu du", false},
		{"tích hợp dữ liệu", "du/lie", true},
		{"tệp công việc", "tep viec", false},
		{"công việc việc mới", "viec vie", true},
		{"công việc mới", "viec vie", false},
		{"gửi hồ sơ", "--__/!!", false},
		{"Lịch ngày 12-02-2026", "12.02/20", true},
		{"cuộc họp 😀 tháng ba", "hop th", true},
		{"họp học. học sinh", "hoc sinh", true},
		{"Tôi ở Hà Nội", "i o", false},
	} {
		s.memory = []inbox.Message{inChatQueryMessage(1, 44, model.MsgTypeText, tc.text)}
		r := s.run(t.Context(), inChatFilter{Query: tc.query}, nil)
		if (len(r.Messages) > 0) != tc.want || r.Err != nil {
			t.Errorf("query %q on %q got %d, want match=%v: %v", tc.query, tc.text, len(r.Messages), tc.want, r.Err)
		}
	}
}

func TestInChatDedupesLiveCopyBeyondFirstArchivePage(t *testing.T) {
	a, s := inChatQueryFixture(t)
	const total = 272
	for i := 1; i <= total; i++ {
		m := inChatQueryMessage(i, 100, model.MsgTypeText, "khác")
		if i == 1 {
			m.Text = "cụm từ chung"
		}
		a.Put(s.id, m)
	}
	a.drain()
	s.memory = []inbox.Message{inChatQueryMessage(1, 100, model.MsgTypeText, "cụm từ chung vừa sửa")}
	result := s.run(t.Context(), inChatFilter{Query: "cum tu"}, nil)
	requireInChatIDs(t, result.Messages, "1")
	if !strings.HasSuffix(result.Messages[0].Text, "vừa sửa") {
		t.Fatal("returned outdated disk row")
	}
}

func TestInChatDocumentAliasOutsideRangeAndInclusiveCut(t *testing.T) {
	a, s := inChatQueryFixture(t)
	s.id = "u999"
	a.SetCloudThread(s.id)
	old, server := docViewPair(model.MsgTypeFile)
	a.Put(s.id, old)
	a.Put(s.id, server)
	a.drain()
	for _, tc := range []struct {
		start, end int64
		want       bool
	}{
		{old.At, old.At, false},
		{old.At - 10, server.At - 1, false},
		{server.At, server.At, true},
		{server.At, server.At + 100, true},
	} {
		q := inChatFilter{StartMS: tc.start, EndMS: tc.end, Query: "sample"}
		r := s.run(t.Context(), q, nil)
		if r.Err != nil || (len(r.Files) > 0) != tc.want {
			t.Fatalf("bad document edge %d..%d: %d, %v", tc.start, tc.end, len(r.Files), r.Err)
		}
		if tc.want {
			requireInChatIDs(t, r.Files, server.ID)
		}
	}
}

func TestInChatResultsDeduplicateClientIdentityPerSender(t *testing.T) {
	a, s := inChatQueryFixture(t)
	for i := 1; i <= 3; i++ {
		m := inChatQueryMessage(i, int64(i), model.MsgTypeText, "chi tiết")
		m.ClientID = "888"
		if i == 2 {
			m.UID = "919"
		}
		a.Put(s.id, m)
	}
	a.drain()
	r := s.run(t.Context(), inChatFilter{Query: "chi"}, nil)
	requireInChatIDs(t, r.Messages, "3", "2")
}

func TestInChatSearchModesAndSeparateFileCursor(t *testing.T) {
	a, s := inChatQueryFixture(t)
	a.Put(s.id, inChatQueryMessage(1, 11, model.MsgTypeText, "kế hoạch năm"))
	a.Put(s.id, inChatQueryMessage(2, 12, model.MsgTypeText, "hoạch định kế toán"))
	a.Put(s.id, inChatQueryMessage(3, 13, model.MsgTypeFile, "kế-hoạch.ods"))
	a.Put(s.id, inChatQueryMessage(4, 14, model.MsgTypeFile, "kế_hoạch.xlsx"))
	a.drain()
	q := inChatFilter{Query: "ke hoa", IncludeFilesInMessages: true, FileLimit: 1}
	r := s.run(t.Context(), q, nil)
	requireInChatIDs(t, r.Messages, "4", "3", "1")
	requireInChatIDs(t, r.Files, "4")
	if r.MoreMessages || !r.MoreFiles {
		t.Fatal("file continuation leaked into enhanced messages")
	}
	q.FileLimit = -1
	r = s.run(t.Context(), q, nil)
	requireInChatIDs(t, r.Messages, "4", "3", "1")
	requireInChatIDs(t, r.Files)
	q.LegacyMatching, q.IncludeFilesInMessages, q.FileLimit = true, false, 5
	r = s.run(t.Context(), q, nil)
	requireInChatIDs(t, r.Messages, "2", "1")
	requireInChatIDs(t, r.Files, "4", "3")
	q.Query = "ke ke"
	r = s.run(t.Context(), q, nil)
	requireInChatIDs(t, r.Messages, "2", "1")
}

func TestInChatQueryCanceledBeforeScan(t *testing.T) {
	a, s := inChatQueryFixture(t)
	for i := range 275 {
		a.Put(s.id, inChatQueryMessage(i+1, int64(i+1), model.MsgTypeText, fmt.Sprintf("tải %d", i)))
	}
	a.drain()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := s.run(ctx, inChatFilter{Query: "tai"}, func(inChatResults) { t.Fatal("stale results published") })
	if r.Err != context.Canceled || len(r.Messages) > 0 {
		t.Fatal("canceled query returned results")
	}
}

func TestInChatRecommendedCardsUseSearchableFieldsOnly(t *testing.T) {
	_, s := inChatQueryFixture(t)
	for _, tc := range []struct {
		name              string
		kind              model.MsgType
		raw               string
		match, ignore     []string
		preview, excluded string
	}{
		{"contact", model.MsgTypeContact, `{"action":"recommened.user","title":"Ánh Dương","description":"{\"phone\":\"0900123456\",\"other\":\"ignoredone\"}","params":"778899"}`, []string{"anh duong", "0900123"}, []string{"ignoredone", "778899", "phone"}, "Ánh Dương", "0900123456"},
		{"oa", model.MsgTypeContact, `{"action":"recommened.vip","title":"Cửa hàng","description":{"phone":"0900567890","secret":"ignoredtwo"}}`, []string{"cua ha", "090056"}, []string{"ignoredtwo", "secret"}, "Cửa hàng", "0900567890"},
		{"link", model.MsgTypeContact, `{"action":"recommened.link","title":"Du lịch","description":"Cẩm nang","href":"https://example.org/publicpage","params":"{\"mediaTitle\":\"Bờ biển\",\"src\":\"Tin chiều\",\"other\":\"ignoredthree\"}"}`, []string{"du li", "cam nang", "bo bien", "tin chieu"}, []string{"publicpage", "ignoredthree", "example"}, "publicpage", "ignoredthree"},
		{"missed", model.MsgTypeContact, `{"action":"recommened.misscall","title":"Gọi nhỡ","params":"{\"callId\":5}"}`, nil, []string{"goi", "callId"}, "", "Gọi nhỡ"},
		{"untitled photo", model.MsgTypePhoto, `{"href":"https://example.org/nocaption.jpg","description":"no title"}`, nil, []string{"nocaption", "no title", "hinh anh"}, "", "nocaption"},
		{"titled photo", model.MsgTypePhoto, `{"href":"https://example.org/ignore.jpg","title":"Hồ Tràm"}`, []string{"ho tra"}, []string{"ignore", "hinh anh"}, "Hồ Tràm", "example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := inChatQueryMessage(1, 100, tc.kind, "")
			m.Extra = inbox.Extra{Type: tc.kind, Payload: []byte(tc.raw)}.Encode()
			s.memory = []inbox.Message{m}
			for _, good := range []bool{true, false} {
				queries := tc.match
				if !good {
					queries = tc.ignore
				}
				for _, q := range queries {
					got := s.run(t.Context(), inChatFilter{Query: q}, nil)
					if got.Err != nil || (len(got.Messages) == 1) != good || len(got.Files) != 0 {
						t.Errorf("query=%q want=%t got=%d err=%v", q, good, len(got.Messages), got.Err)
					}
				}
			}
			preview := inChatMessageText(m)
			if (tc.preview == "" && preview != "") || !strings.Contains(preview, tc.preview) || strings.Contains(preview, tc.excluded) || strings.ContainsAny(preview, "{}") {
				t.Errorf("invalid preview %q", preview)
			}
		})
	}
}
