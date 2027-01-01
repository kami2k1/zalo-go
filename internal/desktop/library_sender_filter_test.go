package desktop

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

func syntheticMediaSender(t *testing.T) (*chatLibrary, *rightPanelState) {
	t.Helper()
	railUpdateFixture(t)
	oldSheet := sheet
	t.Cleanup(func() { sheet = oldSheet; closeMenu() })
	sheet = nil
	now := time.Now().UnixMilli()
	a, b := railFixturePhoto(138, now), railFixturePhoto(139, now-100)
	a.Sender, b.Sender = "Hoàng Nam", "Hoàng Nam"
	a.UID, b.UID = "101", "102"
	a.ThreadID, b.ThreadID = "400", "400"
	groups.rows = []inbox.Row{{ID: "400", Name: "Chat"}}
	groups.page = []inbox.Message{a, b}
	l := &chatLibrary{slot: 0, id: "400"}
	l.collectSenders(groups.page)
	rp := &rightPanelState{threadID: "400"}
	rp.media.loadedThread = "400"
	rp.media.items = groups.page
	rp.collectMediaSenders()
	return l, rp
}

func TestMediaSenderIdentitySameName(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	if len(l.senders) != 2 || len(rp.media.senders) != 2 {
		t.Fatalf("members with the same name collapsed to sheet=%d panel=%d", len(l.senders), len(rp.media.senders))
	}
	l.openFilterSheet()
	sheet.rows[0].pick()
	if len(sheet.rows) != 3 {
		t.Fatalf("rows=%d", len(sheet.rows))
	}
	sheet.rows[2].pick()
	if l.matchesFilters(groups.page[0], time.Now()) || !l.matchesFilters(groups.page[1], time.Now()) {
		t.Fatal("sender picker failed to isolate the second member")
	}
}

func TestMediaSenderIdentityUnknownName(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	groups.page[0].Sender = ""
	l.collectSenders(groups.page)
	rp.collectMediaSenders()
	if len(l.senders) != 2 || len(rp.media.senders) != 2 {
		t.Fatalf("missing unnamed sender: sheet=%d panel=%d", len(l.senders), len(rp.media.senders))
	}
}

func TestMediaSenderIdentityRename(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	groups.page[1].UID = groups.page[0].UID
	groups.page[1].Sender = "Tên cũ"
	l.collectSenders(groups.page)
	rp.collectMediaSenders()
	if len(l.senders) != 1 || len(rp.media.senders) != 1 {
		t.Fatalf("same UID with old name duplicated: sheet=%d panel=%d", len(l.senders), len(rp.media.senders))
	}
}

func TestMediaSenderIdentityDirectSelfAndUnknown(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	groups.rows[0] = inbox.Row{ID: "u101", Direct: true, Name: "Hoàng Nam"}
	l.id, rp.threadID, rp.media.loadedThread = "u101", "u101", "u101"
	a, b := groups.page[0], groups.page[1]
	a.ThreadID, b.ThreadID = "u101", "u101"
	a.Self, a.UID = true, "900"
	b.UID = "101"
	mine := a
	mine.UID, mine.Self, mine.ID, mine.Sender = "0", false, "140", "Tên trước đây"
	missing := b
	missing.UID, missing.ID = "", "141"
	groups.page = []inbox.Message{a, b, mine, missing}
	rp.media.items = groups.page
	l.collectSenders(groups.page)
	rp.collectMediaSenders()
	for _, list := range [][]personChoice{l.senders, rp.media.senders} {
		if len(list) != 2 || list[0].id != "0" || list[0].name != "Bạn" || list[1].id != "101" {
			t.Fatalf("bad direct or self choices: %#v", list)
		}
	}
	l.openFilterSheet()
	sheet.rows[0].pick()
	sheet.rows[1].pick()
	if l.senderUID != "0" || !l.eligible(a) || !l.eligible(mine) || l.eligible(b) || l.eligible(missing) {
		t.Fatal("direct self mixed with the peer or unidentified sender")
	}
	l.openFilterSheet()
	sheet.rows[0].pick()
	sheet.rows[2].pick()
	if l.senderUID != "101" || l.eligible(a) || l.eligible(mine) || !l.eligible(b) || l.eligible(missing) {
		t.Fatal("peer selection compared names instead of UID")
	}
	l.openFilterSheet()
	sheet.rows[0].pick()
	sheet.rows[0].pick()
	if l.senderFilter != "" || l.senderUID != "" || !l.eligible(missing) {
		t.Fatal("clear did not restore all media")
	}
}

func TestMediaSenderIdentityPanelSearchAndStaleOrder(t *testing.T) {
	_, rp := syntheticMediaSender(t)
	rp.openMediaSenderChooser(40, 60)
	if chooser == nil {
		t.Fatal("sender search did not open")
	}
	chooser.text("hoang")
	if len(chooser.matches) != 2 || len(menuItems) != 3 || menuMeta[1].person == nil || menuMeta[1].person.id != "101" || menuMeta[2].person == nil || menuMeta[2].person.id != "102" {
		t.Fatal("accent-folded picker lost sender identity")
	}
	if menuItems[1].label != menuItems[2].label {
		t.Fatal("same display name should use separate avatar rows")
	}
	choose := menuItems[2].action
	rp.media.senders[1], rp.media.senders[0] = rp.media.senders[0], rp.media.senders[1]
	closeMenu()
	choose()
	got := rp.filteredMediaItems()
	if len(got) != 1 || got[0].UID != "102" {
		t.Fatalf("wrong member after directory reorder, filter=%s len=%d", rp.media.senderUID, len(got))
	}
	rp.openMediaSenderChooser(40, 60)
	if chooser == nil || len(menuItems) < 2 {
		t.Fatal("chooser did not reopen")
	}
	reset := menuItems[1].action
	closeMenu()
	reset()
	if rp.media.senderUID != "" || rp.media.senderFilter != "" || len(rp.filteredMediaItems()) != 2 {
		t.Fatal("picker did not reset")
	}
	rp.openMediaSenderChooser(40, 60)
	stale := menuItems[2].action
	rp.threadID = "500"
	closeMenu()
	stale()
	if rp.media.senderUID != "" {
		t.Fatal("old chooser applied after switching conversations")
	}
}

func TestMediaSenderIdentityGroupPrivacy(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	prev := policyForThread(l.id)
	t.Cleanup(func() { setThreadPolicy(l.id, prev) })
	p := threadPolicy{CreatorID: "102", Role: roleMember, KnownGroup: true}
	p.Setting.LockViewMember = 1
	setThreadPolicy(l.id, p)
	rp.members.loaded = true
	rp.members.all = []personChoice{{id: "101", name: "Hoàng Nam"}, {id: "102", name: "Hoàng Nam", avatar: "avatar-two"}}
	rp.collectMediaSenders()
	l.collectSenders(groups.page)
	if len(l.senders) != 1 || l.senders[0].id != "102" || len(rp.media.senders) != 1 || rp.media.senders[0].id != "102" || rp.media.senders[0].avatar != "avatar-two" {
		t.Fatal("restricted group leaked a member or dropped the owner")
	}
	p.Role = roleDeputy
	setThreadPolicy(l.id, p)
	rp.collectMediaSenders()
	if len(rp.media.senders) != 2 {
		t.Fatal("deputy lost access to the sender picker")
	}
}

func TestMediaSenderIdentityFiltersCompose(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	a, b := groups.page[0], groups.page[1]
	old := b
	old.ID, old.At = "155", time.Now().AddDate(0, 0, -9).UnixMilli()
	video := makeP6CTestVideoMsg("156", "400", b.Sender, "https://photo.zadn.vn/fixture.jpg", "https://video.zadn.vn/fixture.mp4", "", 1200, b.At)
	video.UID = "102"
	renamed := b
	renamed.ID, renamed.Sender = "157", "Tên mới"
	foreign := a
	foreign.Sender = "102"
	rp.media.items = []inbox.Message{a, b, old, video, renamed, foreign}
	rp.media.senderUID, rp.media.senderFilter, rp.media.dateFilter, rp.media.typeFilter = "102", b.Sender, libraryDate7Days, 1
	if got := rp.filteredMediaItems(); len(got) != 2 || got[0].ID != b.ID || got[1].ID != "157" {
		t.Fatalf("UID, date and photo criteria failed, n=%d", len(got))
	}
	rp.media.typeFilter = 2
	if got := rp.filteredMediaItems(); len(got) != 1 || got[0].ID != "156" {
		t.Fatalf("video criterion failed, n=%d", len(got))
	}
	l.senderFilter = "102"
	if l.eligible(foreign) || !l.eligible(b) {
		t.Fatal("numeric name overrode UID")
	}
}

func TestMediaSenderIdentityGroupNoFallback(t *testing.T) {
	l, rp := syntheticMediaSender(t)
	groups.page[0].UID = ""
	groups.page[1].UID = "-1"
	l.collectSenders(groups.page)
	rp.collectMediaSenders()
	if len(l.senders) != 0 || len(rp.media.senders) != 0 {
		t.Fatal("invented a group sender from an untrusted label")
	}
}

func TestMediaSenderIdentitySDL(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	testSocialState(t)
	W, H = 1056, 680
	initSDL(true)
	defer shutdown()
	focusMainSDLFixture(t)
	oldPhotos, oldPrev := photos, previews
	photos, previews = nil, nil
	defer func() { photos, previews = oldPhotos, oldPrev }()
	st := inbox.NewPrivate()
	defer st.Close()
	st.Describe("400", "Nhóm thử", 3)
	installGroups(st, 1)
	selected = 0
	a, b := railFixturePhoto(138, 5000), railFixturePhoto(139, 5001)
	a.Sender, b.Sender = "Hoàng Nam", "Hoàng Nam"
	a.UID, b.UID = "101", "102"
	a.ThreadID, b.ThreadID = "400", "400"
	rightPanel.threadID = "400"
	rightPanel.media.items = []inbox.Message{a, b}
	rightPanel.collectMediaSenders()
	rightPanel.openMediaSenderChooser(550, 180)
	scene()
	if dir := os.Getenv("ZALO_SYNC_PREVIEW_DIR"); dir != "" {
		r4SavePNG(t, filepath.Join(dir, "sender-picker.png"), r4CaptureRect(t, rr(510, 140, min(W-510, 460), 310)))
	}
	api.RenderPresent(renderer)
	menu := rootMenuLevel()
	rows, _, _, _ := layoutLevelRows(menu)
	for _, row := range rows {
		if row.idx >= len(menuMeta) || menuMeta[row.idx].person == nil || menuMeta[row.idx].person.id != "102" {
			continue
		}
		e := makeSDLMouseDownEvent(1, logicalToWindowPx(menu.x+24), logicalToWindowPx(row.y+row.h/2))
		mx, my, dirty := 0, 0, false
		if keep, _ := handleLoopEvent(&e, &mx, &my, &dirty); !keep {
			t.Fatal("unexpected quit")
		}
		got := rightPanel.filteredMediaItems()
		if chooser != nil || len(got) != 1 || got[0].UID != "102" {
			t.Fatalf("click did not select the second sender, filter=%s len=%d", rightPanel.media.senderUID, len(got))
		}
		return
	}
	t.Fatal("second sender not rendered")
}
