package desktop

import (
	"fmt"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// F5-sized chat. Results near the head still have to coexist with a sparse
// file search, and a rare missing keyword can traverse the entire thread.
func BenchmarkInChatLocalSearch(b *testing.B) {
	a, err := openArchive(b.TempDir(), "101")
	if err != nil {
		b.Fatal(err)
	}
	defer a.close()
	s := inChatSource{id: "u212", a: a, store: inbox.NewPrivate()}
	defer s.store.Close()
	s.store.DescribeFriend("212", "Peer", "")
	const count = 12500
	batch := make([]record, 0, 250)
	for i := 1; i <= count; i++ {
		text := fmt.Sprintf("Xác nhận lịch hẹn kiểm thử tiếng Việt cho đợt %d", i)
		kind := model.MsgTypeText
		if i%2500 == 0 {
			kind = model.MsgTypeFile
			text += ".pdf"
		}
		batch = append(batch, record{id: s.id, msg: inChatQueryMessage(i, int64(i), kind, text)})
		if len(batch) == cap(batch) {
			if err := a.flush(batch); err != nil {
				b.Fatal(err)
			}
			batch = batch[:0]
		}
	}
	for _, tc := range []struct {
		name, q           string
		wantMsg, wantFile int
	}{
		{"fewFiles", "lich hen", 5, 5},
		{"absent", "khong ton tai", 0, 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				r := s.run(b.Context(), inChatFilter{Query: tc.q}, nil)
				if r.Err != nil || len(r.Messages) != tc.wantMsg || len(r.Files) != tc.wantFile {
					b.Fatal("incomplete read", r.Err)
				}
			}
		})
	}
}
