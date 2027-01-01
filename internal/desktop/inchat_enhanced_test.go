package desktop

import (
	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"testing"
	"time"
	"zalo-go/internal/inbox"
)

func TestInChatAccountSelectsLegacyLayoutAndLimits(t *testing.T) {
	inChatFixture(t, 9)
	closeChatSearch()
	online = &network{c: testChatDisplayClient(t, zalo.ChatDisplayConfig{InChatSearch: zalo.InChatSearchConfig{LegacyUX: true, MiniJump: true, MaxKeyword: 12}}, nil), hidden: knownHiddenState()}
	startFind()
	W, H, compactShowChat = 590, 640, true
	p := &inChatPanel
	if g := p.layout(); g.modern || g.up.W == 0 || g.down.W == 0 {
		t.Fatal("session did not select legacy mini controls")
	}
	inChatSearchText("lich hen")
	awaitInChatPanel(t)
	if p.filter.IncludeFilesInMessages || len(p.result.Messages) != 5 || len(p.result.Files) != 3 {
		t.Fatal("legacy filter returned a file as a message")
	}
	closeChatSearch()
	online = nil
}

func TestInChatEnhancedFileAppearsInBothSectionsWithoutKeyboardLoop(t *testing.T) {
	inChatFixture(t, 5)
	p := &inChatPanel
	f := inChatQueryMessage(998, groups.page[2].At, model.MsgTypeFile, "Lịch hẹn tháng 3.pdf")
	f.ThreadID = "u201"
	groups.page[2] = f
	inChatSearchText("lich hen")
	awaitInChatPanel(t)
	if len(p.result.Messages) != 5 || len(p.result.Files) != 1 || p.result.Files[0].ID != f.ID || p.result.Messages[2].ID != f.ID {
		t.Fatalf("expected file in each section, got %d/%d", len(p.result.Messages), len(p.result.Files))
	}
	msg, file := p.rowPreview(f, false, 220), p.rowPreview(f, true, 220)
	if msg.line == "" || file.line == "" || msg.icon != "" || msg.prefix != "" || file.icon == "" || file.prefix == "" || p.rowPreview(f, false, 220) != msg {
		t.Fatal("same id reused the other section's presentation")
	}
	for _, want := range []string{"1000", "999", "998", "997", "996", "1000", "999"} {
		inChatSearchKey(1073741884, false, false, false)
		if groups.highlightID != want {
			t.Fatalf("F3 wanted %s, got %s", want, groups.highlightID)
		}
	}
	for _, want := range []string{"1000", "996", "997"} {
		inChatSearchKey(1073741884, false, true, false)
		if groups.highlightID != want {
			t.Fatalf("Shift+F3 wanted %s, got %s", want, groups.highlightID)
		}
	}
}

func TestInChatLegacySearchAndMiniJumpFlags(t *testing.T) {
	inChatFixture(t, 2)
	p := &inChatPanel
	p.ui.LegacyUX = true
	if g := p.layout(); g.modern || g.mini || split() != W || p.side(g).bounds.right() != navEnd {
		t.Fatal("legacy search should retain the result column on the left")
	}
	W, H, compactShowChat = 590, 640, true
	if g := p.layout(); !g.mini || g.up.W != 0 || g.down.W != 0 {
		t.Fatal("legacy mini navigation must follow its own disabled-by-default flag")
	}
	p.ui.MiniJump = true
	if g := p.layout(); g.up.W <= 0 || g.down.W <= 0 || g.up.X < g.date.right() {
		t.Fatal("legacy jump controls missing or overlapping")
	}
	findText = "hẹn"
	now := time.Now()
	p.changed(now)
	if !p.due.Equal(now.Add(300*time.Millisecond)) || p.filter.FileLimit != 5 || p.filter.MessageLimit != 5 {
		t.Fatal("legacy query settings were replaced by enhanced defaults")
	}
	p.ui.LegacyUX = false
	p.ui.MaxInitial, p.ui.MaxMore, p.ui.MaxKeyword = 6, 13, 8
	p.changed(now)
	if !p.due.Equal(now.Add(200*time.Millisecond)) || p.filter.FileLimit != 6 || p.filter.MessageLimit != 6 || p.moreLimit(true) != 13 {
		t.Fatal("unmeasured panel ignored its configured fallback")
	}
	inChatSearchKey('a', true, false, false)
	inChatSearchText("1234567😀")
	if findText != "1234567" {
		t.Fatal("did not enforce account keyword cap in UTF-16 units")
	}
}

func TestInChatEnhancedPanelLateLoadingAndSingleFileButton(t *testing.T) {
	inChatFixture(t, 10)
	p := &inChatPanel
	p.controls = p.layout()
	p.sidebar = p.side(p.controls)
	findText = "hẹn"
	p.changed(time.Now())
	p.due = time.Time{}
	future := time.Now().Add(time.Second)
	p.showLoadingAt = future
	p.pending = make(chan inChatResults)
	if !p.deadline().Equal(future) {
		t.Fatal("loading deadline missing")
	}
	tickInChatSearch(future.Add(-time.Millisecond))
	if p.loading {
		t.Fatal("short query flashed a loading state")
	}
	if !tickInChatSearch(future) || !p.loading || !p.deadline().IsZero() {
		t.Fatal("late query did not trigger one timed redraw")
	}
	p.cancelLookup()
	p.result = inChatResults{Files: []inbox.Message{groups.page[2]}, MoreFiles: true}
	p.reflow = true
	p.sidebar = p.side(p.controls)
	if len(p.sidebar.rows) != 3 || !p.sidebar.rows[2].more || p.sidebar.rows[2].height != 56 {
		t.Fatalf("single file needs a visible action: %+v", p.sidebar.rows)
	}
	x, y := p.sidebar.body.cx(), p.sidebar.body.Y+p.sidebar.rows[2].start+23
	if !inChatSearchWheel(x, y, -1, -100) || p.pending != nil {
		t.Fatal("file-only scroll must wait for an explicit load click")
	}
	before := p.filter.FileLimit
	add := p.moreLimit(true)
	if !inChatSearchClick(x, y) || p.filter.FileLimit != before+add {
		t.Fatal("view more did not advance file limit")
	}
	awaitInChatPanel(t)
}

func TestInChatDismissCacheCannotCrossThreads(t *testing.T) {
	inChatFixture(t, 2)
	W, H, compactShowChat = 590, 640, true
	p := &inChatPanel
	inChatSearchText("chỉ cuộc trò chuyện này")
	if !inChatSearchClick(navW+8, top+28) || searchInChat || p.saved == nil {
		t.Fatal("compact backdrop failed")
	}
	selected = 1
	tickInChatSearch(time.Now())
	if p.saved != nil {
		t.Fatal("dismissed query retained after switching threads")
	}
	startFind()
	if findText != "" || p.hasFilter() || !p.due.IsZero() {
		t.Fatal("query escaped into the next thread")
	}
}
