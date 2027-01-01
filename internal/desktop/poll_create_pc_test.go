package desktop

import (
	"github.com/kami2k1/zalo-api/model"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func tapPoll(r rect) { sheet.click(int(r.X+r.W/2), int(r.Y+r.H/2)) }
func requirePollEditor(t *testing.T) *pollEditor {
	t.Helper()
	if sheet == nil {
		t.Fatal("missing create poll dialog")
	}
	p, ok := sheet.panel.(*pollEditor)
	if !ok {
		t.Fatalf("create did not open inline editor: %s %s", sheet.title, sheet.status)
	}
	return p
}
func fillTestPoll(t *testing.T, q, a, b string) {
	t.Helper()
	p := requirePollEditor(t)
	if p.field != 0 || p.settings || len(p.req.Options) != 2 {
		t.Fatal("wrong default focus or options")
	}
	appendInput(q)
	sheet.key(9, false)
	appendInput(a)
	sheet.key(9, false)
	appendInput(b)
	if p.req.Question != q || p.req.Options[0] != a || p.req.Options[1] != b {
		t.Fatalf("inline fields %+v", p.req)
	}
}

func TestPollCreationEditorKeyboardDuplicateAndCancel(t *testing.T) {
	testSampleSocial(t)
	i := sampleGroup(t)
	w, h := W, H
	W, H = 1024, 720
	defer func() { W, H = w, h }()
	startCreatePoll(i)
	p := requirePollEditor(t)
	fillTestPoll(t, "Thứ mấy?", "Thứ 2", " Thứ 2 ")
	sheet.key(13, false)
	if len(p.req.Options) != 2 || !p.duplicate(1) {
		t.Fatal("duplicate was not blocked")
	}
	tapPoll(p.layout().create)
	if sheet.panel != p {
		t.Fatal("submitted duplicate")
	}
	sheet.key('a', true)
	appendInput("thứ 2")
	sheet.key(13, false)
	if len(p.req.Options) != 3 || p.field != 3 {
		t.Fatal("last Enter did not append the next row")
	}
	appendInput("Thứ 3")
	tapPoll(p.layout().remove[2])
	if len(p.req.Options) != 2 || p.field != 2 {
		t.Fatal("option removal lost focus")
	}
	tapPoll(p.layout().gear)
	tapPoll(p.layout().settings[0])
	tapPoll(p.layout().deadline)
	if !p.calendar {
		t.Fatal("missing calendar")
	}
	sheet.key(27, false)
	if p.req.ExpiredTime != 0 || p.calendar || p.discard {
		t.Fatal("calendar escape changed draft")
	}
	tapPoll(p.layout().cancel)
	if !p.discard {
		t.Fatal("discard confirmation absent")
	}
	_, no, yes := pollDiscardLayout()
	tapPoll(no)
	if p.discard || !p.req.PinAct || p.req.Options[1] != "thứ 2" {
		t.Fatal("cancel lost draft or pin")
	}
	sheet.key(27, false)
	tapPoll(yes)
	if sheet != nil || len(personal().Polls[groups.rows[i].ID]) != 0 {
		t.Fatal("discard created a poll")
	}
}
func TestPollCreationPinPermissionAndOriginalTarget(t *testing.T) {
	g := &model.GroupInfo{GroupID: "42", CreatorID: "1", AdminIDs: []model.ID{"2"}}
	if canPinNewPoll(nil, "3", true) || canPinNewPoll(g, "3", false) || !canPinNewPoll(g, "3", true) {
		t.Fatal("group_topics gate")
	}
	g.Setting.SetTopicOnly = 1
	if canPinNewPoll(g, "3", true) || !canPinNewPoll(g, "1", false) || !canPinNewPoll(g, "2", false) {
		t.Fatal("topic admin privilege")
	}
	testSampleSocial(t)
	i := sampleGroup(t)
	startCreatePoll(i)
	fillTestPoll(t, "Chọn chương trình", "A", "B")
	id := groups.rows[i].ID
	groups.rows[i].ID = "99999999"
	sheet.commit()
	if sheet.status == "" || len(personal().Polls[id]) > 0 || len(personal().Polls["99999999"]) > 0 {
		t.Fatal("poll crossed a chat change")
	}
	groups.rows[i].ID = id
	dismissSheet()
}
func TestPollCreationInPlacePinAndInput(t *testing.T) {
	testSampleSocial(t)
	i := sampleGroup(t)
	w, h := W, H
	W, H = 1000, 720
	defer func() { W, H = w, h }()
	startCreatePollFrom(i, pollSourceBoardPlus)
	p := requirePollEditor(t)
	appendInput(strings.Repeat("ô", pollMaxQuestionRunes+10))
	if len([]rune(p.req.Question)) != pollMaxQuestionRunes {
		t.Fatal("question maxlength")
	}
	sheet.key('a', true)
	appendInput("Tổ chức ở đâu?")
	sheet.key(9, false)
	appendInput("Tại chỗ")
	sheet.key(9, false)
	appendInput("Trực tuyến")
	tapPoll(p.layout().gear)
	tapPoll(p.layout().settings[0])
	tapPoll(p.layout().create)
	var pinned int
	if err := local.QueryRow("SELECT pinned FROM messages WHERE cid=? AND body=?", i, "[Bình chọn] Tổ chức ở đâu?").Scan(&pinned); err != nil || pinned != 1 {
		t.Fatalf("no pinned sample poll %d %v", pinned, err)
	}
}
func TestPollCreationPCSDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	testSampleSocial(t)
	i := sampleGroup(t)
	oldW, oldH, oldT := W, H, theme
	defer func() { W, H, theme = oldW, oldH, oldT }()
	W, H, theme = 1040, 760, day
	initSDL(true)
	defer shutdown()
	startCreatePoll(i)
	p := requirePollEditor(t)
	fillTestPoll(t, "Cuối tuần này cả nhóm đi đâu?", "Đà Lạt", "Phú Quốc")
	snap := func(name string) {
		t.Helper()
		l := p.layout()
		if l.x < 0 || l.y < 0 || l.x+l.w > W || l.y+l.h > H || l.gear.X+l.gear.W > l.cancel.X {
			t.Fatalf("layout clipped %s: %+v", name, l)
		}
		fill(0, 0, W, H, theme.field)
		sheet.draw()
		if dir := os.Getenv("POLL_SNAP_DIR"); dir != "" {
			saveProofPNG(t, readRendererRectNRGBA(t, renderer, l.x-4, l.y-4, l.w+8, l.h+8), filepath.Join(dir, "poll-"+name+".png"))
		}
	}
	snap("basic")
	tapPoll(p.layout().gear)
	tapPoll(p.layout().settings[0])
	tapPoll(p.layout().settings[3])
	snap("settings")
	tapPoll(p.layout().deadline)
	p.month = time.Date(2027, 3, 8, 18, 30, 0, 0, time.Local)
	snap("deadline")
	sheet.key(27, false)
	W, H, theme = 422, 450, night
	p.offset = p.layout().maxScroll
	snap("compact")
	tapPoll(p.layout().settings[4])
	if !p.req.IsAnonymous {
		t.Fatal("compact toggle not reachable")
	}
	tapPoll(p.layout().cancel)
	snap("cancel")
}
