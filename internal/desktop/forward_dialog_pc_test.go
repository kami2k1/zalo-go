package desktop

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestForwardSectionsGeometrySearchAndLabels(t *testing.T) {
	forwardFixture(t)
	groups.rows = append(groups.rows,
		inbox.Row{ID: "109", Name: "123 team"},
		inbox.Row{ID: "110", Name: "Đà Nẵng"},
		inbox.Row{ID: "111", Name: "Đồng Nai"},
		inbox.Row{ID: "u112", Direct: true, Name: "Không có hội thoại"},
	)
	openForwardMessageSheet(inbox.Message{ID: "21", Text: "Test"}, "100")
	p := requireForwardDialog(t)
	tapForwardRect(p.layout().tabs[1])
	if !slices.Equal(p.matches, []model.ID{"110", "111", "100", "103", "109"}) {
		t.Fatalf("groups and # order %v", p.matches)
	}
	l := p.layout()
	if p.letter(l, 0) != 'D' || p.letter(l, 1) != 0 || p.letter(l, 4) != '#' {
		t.Fatal("wrong letter headers")
	}
	x, y := int(l.list.X)+10, int(l.list.Y)
	for _, off := range []int{0, 28, 125, 153} {
		p.click(sheet, x, y+off, false)
		if len(p.picked) != 0 {
			t.Fatalf("clicked header at y=%d", off)
		}
	}
	for _, off := range []int{29, 77, 154} {
		p.click(sheet, x, y+off, false)
	}
	if !slices.Equal(p.picked, []model.ID{"110", "111", "100"}) {
		t.Fatalf("hit testing %v", p.picked)
	}
	appendInput("khong co hoi thoai")
	if len(p.matches) != 0 {
		t.Fatalf("direct recipient outside PC search union %v", p.matches)
	}
	p.click(sheet, int(l.search.X+l.search.W)-5, int(l.search.Y)+11, false)
	appendInput("dong nai")
	if p.letter(p.layout(), 0) != 0 {
		t.Fatal("letter on search results")
	}
	p.toggle("111")
	appendInput("anh")
	if p.query != "anh" || !slices.Equal(p.matches, []model.ID{"u102"}) {
		t.Fatalf("typing after selection appended to old search %q %v", p.query, p.matches)
	}
	p.labels = []int{8}
	if p.labelCaption() != "Bạn thân" {
		t.Fatalf("single label %q", p.labelCaption())
	}
	p.labels = append(p.labels, 9)
	if p.labelCaption() != "2 thẻ" {
		t.Fatalf("multiple labels %q", p.labelCaption())
	}
}

func TestForwardSectionsPageEndKeepsKeyboardSelection(t *testing.T) {
	forwardFixture(t)
	for i := 0; i < 24; i++ {
		groups.rows = append(groups.rows, inbox.Row{ID: model.ID(fmt.Sprint(500 + i)), Name: fmt.Sprintf("%c team", 'A'+i)})
	}
	openForwardMessageSheet(inbox.Message{ID: "1", Text: "Test"}, "100")
	p := requireForwardDialog(t)
	tapForwardRect(p.layout().tabs[1])
	for _, h := range []int{740, 480, 360, 340} {
		H = h
		l := p.layout()
		for _, key := range []int{keyHome, keyEnd, keyUpArrow, 1073741899, 1073741902, keyEnd} {
			p.key(sheet, key, false)
			if p.at < p.first || p.at >= p.pageEnd(l, p.first) {
				t.Fatalf("h=%d key=%d at=%d first=%d end=%d", h, key, p.at, p.first, p.pageEnd(l, p.first))
			}
		}
		p.scroll(sheet, 300)
		if p.pageEnd(l, p.first) != len(p.matches) {
			t.Fatal("last item unreachable")
		}
	}
}

func TestForwardDisabledRowsFollowPolicyAndSelection(t *testing.T) {
	forwardFixture(t)
	groups.rows[7].At = 30
	openForwardMessageSheet(inbox.Message{ID: "2", Text: "Test"}, "100")
	p := requireForwardDialog(t)
	if !slices.Contains(p.matches, model.ID("u108")) {
		t.Fatal("blocked preview hidden")
	}
	p.toggle("u108")
	if len(p.picked) != 0 || sheet.status != "Bỏ chặn để gửi tin nhắn tới người này." {
		t.Fatal(sheet.status)
	}
	p.toggle("103")
	if len(p.picked) != 1 {
		t.Fatal("initial pick failed")
	}
	threadPolicies["103"] = threadPolicy{KnownGroup: true, Role: roleMember, Setting: model.GroupSetting{LockSendMsg: 1}}
	if !p.poll(sheet) || len(p.picked) != 0 || !slices.Contains(p.matches, model.ID("103")) {
		t.Fatal("lock did not disable and deselect group")
	}
	p.toggle("103")
	if sheet.status != "Nhóm không cho phép thành viên gửi tin nhắn" || len(p.picked) != 0 || forwardRecipientAllowed(groups.rows[2]) {
		t.Fatal(sheet.status)
	}
	delete(threadPolicies, "103")
	p.toggle("103")
	if len(p.picked) != 1 {
		t.Fatal("unlock did not restore selection ability")
	}
	groups.rows[2].Left = true
	p.nextCheck = time.Time{}
	p.poll(sheet)
	if len(p.picked) != 0 || slices.Contains(p.matches, model.ID("103")) || len(online.requests) != 0 {
		t.Fatal("left group still available")
	}
}

func TestForwardScreenCaptureAndPhotoMultiPartNote(t *testing.T) {
	forwardFixture(t)
	limit := sharingConfig().MaxMessageBytes
	note := strings.Repeat("x", limit) + "💬"
	m := makeTypedInboxMsg("8", "1", "11", false, 1, model.MsgTypePhoto, "[Hình ảnh] Gốc", map[string]any{"href": "https://photo.zadn.vn/a.jpg", "title": "Gốc"})
	items, err := composeForwardItems([]inbox.Message{m}, false, note)
	if err != nil || len(items) != 3 || messageCaption(items[0]) != "" || items[1].Text+items[2].Text != note {
		t.Fatalf("multipart photo note: %d %v", len(items), err)
	}
	openForwardDialog("100", []inbox.Message{m, {ID: "2", Text: "Cùng ảnh"}}, nil, nil)
	p := requireForwardDialog(t)
	if p.caption || !p.withCaption || p.layout().caption.W > 0 {
		t.Fatal("multiple messages should retain original captions without a toggle")
	}
	p.cancel()
	p = &forwardDialog{src: "100", items: []inbox.Message{{Text: "Ảnh chụp màn hình"}}, capture: &forwardCapture{png: []byte{1, 2, 3}, w: 1, h: 1}}
	p.open()
	p.toggle("103")
	p.note = note
	p.confirm()
	var got string
	for j := 0; j < 3; j++ {
		if len(online.requests) != 1 {
			t.Fatalf("missing part %d", j)
		}
		op := <-online.requests
		if op.id != "103" || op.forwardDone == nil {
			t.Fatal("missing ack or recipient")
		}
		if j == 0 {
			if op.file == nil || op.action != "upload" || op.file.caption != "" {
				t.Fatal("multipart note in caption")
			}
		} else {
			if op.file != nil || len(op.text) > limit {
				t.Fatal("extra upload or oversized note")
			}
			got += op.text
		}
		op.forwardDone <- nil
		sheet.poll()
	}
	if got != note || sheet != nil || len(online.requests) != 0 {
		t.Fatal("missing extra text or duplicate screenshot")
	}
}
