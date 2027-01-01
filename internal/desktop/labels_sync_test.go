package desktop

import (
	"errors"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestServerLabelsIdentityColorAndRefresh(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Nhóm thử", 3)
	s.DescribeWithAvatar("u42", "Cá nhân thử", 0, "")
	installGroups(s, 2)
	online = &network{hidden: knownHiddenState()}
	labels := []model.Label{{ID: 1, Text: "Nhãn A", Color: "#123456", Conversations: []string{"g42"}}, {ID: 2, Text: "Nhãn B", Color: "#123456", Conversations: []string{"42"}}}
	applyAccountLabels(labels)
	if groups.accountLabelColor("42") != 0x123456 || groups.accountLabelColor("u42") != 0x123456 {
		t.Fatal("label color or group/direct identity mismatch")
	}
	groups.label = "label:1"
	groups.filter()
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "42" || groups.labelTitle() != "Nhãn A" {
		t.Fatal("labels with same color merged")
	}
	labels[0].Conversations[0] = "g99"
	if !groups.matchesLabel("42") {
		t.Fatal("snapshot shares mutable request slice")
	}
	online.labels.loaded = true
	online.labels.generation = 2
	ch := make(chan accountLabelResult, 1)
	online.labels.ready = ch
	ch <- accountLabelResult{generation: 1, labels: []model.Label{}}
	if online.pollLabels() || !groups.matchesLabel("42") {
		t.Fatal("stale snapshot applied")
	}
	online.labels.ready = ch
	ch <- accountLabelResult{generation: 2, err: errors.New("offline")}
	if online.pollLabels() || !groups.matchesLabel("42") || online.labels.err == nil {
		t.Fatal("read failure cleared previous labels")
	}
	online.labels.ready = ch
	ch <- accountLabelResult{generation: 2, labels: []model.Label{}}
	if !online.pollLabels() || groups.label != "" || len(groups.accountLabels()) != 0 {
		t.Fatal("known empty snapshot not applied")
	}
}

func TestPriorityOtherTabsAndUnreadFilter(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Ưu tiên", 3)
	s.Describe("43", "Khác", 3)
	installGroups(s, 2)
	personal().Folders.Other = map[model.ID]bool{"43": true}
	switchFolder(false)
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "42" {
		t.Fatal("priority tab")
	}
	l := computeShellLayout(W, H, infoOpen)
	if !desktopClick(l.OtherTab.cx(), l.OtherTab.cy()) || !groups.other || len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "43" {
		t.Fatal("other tab click")
	}
	if !desktopClick(l.PriorityTab.cx(), l.PriorityTab.cy()) || groups.other {
		t.Fatal("priority tab click")
	}
	if !desktopClick(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy()) || !filter {
		t.Fatal("label filter pill did not open inline popover")
	}
	filter = false
	unread = true
	groups.filter()
	if len(groups.visible()) != 0 {
		t.Fatal("unread filter not applied within selected tab")
	}
	query = "Khác"
	groups.filter()
	unread = false
	if len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "43" {
		t.Fatal("search cannot find other folder")
	}
}

func TestPriorityOtherUnreadPopupAndOfflineNames(t *testing.T) {
	testSocialState(t)
	t.Cleanup(func() { filter = false })
	s := inbox.NewPrivate()
	defer s.Close()
	ids := s.Seed(1)
	s.Describe("42", "Nhóm Ưu Tiên", 5)
	s.Describe("43", "Hội Thoại Khác", 3)
	s.ReplaceMarks(map[model.ID]bool{"42": true, "43": true})
	installGroups(s, 3)

	if people[0].name != "Nhóm 0001" || groups.names[0] != "nhóm 0001" {
		t.Fatalf("expected synthetic fallback name for unnamed offline group, got %q / %q", people[0].name, groups.names[0])
	}
	if people[1].name != "Nhóm Ưu Tiên" || people[2].name != "Hội Thoại Khác" {
		t.Fatalf("expected described offline names, got %q, %q", people[1].name, people[2].name)
	}
	s.Describe("43", "Khác Đã Đổi Tên", 3)
	groups.refresh()
	if people[2].name != "Khác Đã Đổi Tên" || groups.names[2] != "khác đã đổi tên" {
		t.Fatalf("expected offline rename update, got %q / %q", people[2].name, groups.names[2])
	}

	personal().Folders.Other = map[model.ID]bool{"43": true}
	switchFolder(false)
	if len(groups.visible()) != 2 {
		t.Fatalf("expected 2 priority chats (%v, 42), got %d", ids[0], len(groups.visible()))
	}
	if got := folderLabel(); got != "Khác 1" {
		t.Fatalf("expected folderLabel Khác 1, got %q", got)
	}

	// Open inline "Phân loại ▾" popover and select "Chưa đọc" radio.
	l := computeShellLayout(W, H, infoOpen)
	click(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy(), false)
	if !filter {
		t.Fatal("filter popup did not open")
	}
	click(l.FilterPopup.cx(), l.FilterPopup.Y+86, false)
	if !filter || !unread {
		t.Fatalf("expected unread filter active with multi-select popover open, got filter=%v unread=%v", filter, unread)
	}
	keyDown(27, false)
	if filter {
		t.Fatal("Esc should close filter popover")
	}
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "42" {
		t.Fatalf("expected only unread priority chat 42, got %v", vis)
	}

	// Switch to Other tab: unread resets and only Other chat 43 is visible.
	l = computeShellLayout(W, H, infoOpen)
	click(l.LabelFilterBtn.X+10, l.LabelFilterBtn.cy(), false)
	if !filter {
		t.Fatal("filter popup did not reopen")
	}
	switchFolder(true)
	if filter || unread || !groups.other {
		t.Fatalf("switchFolder should clear filter/unread, got filter=%v unread=%v other=%v", filter, unread, groups.other)
	}
	if got := folderLabel(); got != "Ưu tiên" {
		t.Fatalf("expected folderLabel Ưu tiên on other tab, got %q", got)
	}
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "43" {
		t.Fatalf("expected only other chat 43, got %v", vis)
	}

	// Filter unread inside Other tab -> still finds 43; switch back to "Tất cả" -> still 43.
	l = computeShellLayout(W, H, infoOpen)
	click(l.LabelFilterBtn.cx(), l.LabelFilterBtn.cy(), false)
	click(l.FilterPopup.cx(), l.FilterPopup.Y+86, false)
	if !unread || len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "43" {
		t.Fatal("unread filter in other tab failed")
	}
	click(l.FilterPopup.cx(), l.FilterPopup.Y+50, false)
	keyDown(27, false)
	if unread || len(groups.visible()) != 1 || groups.rows[groups.visible()[0]].ID != "43" {
		t.Fatal("resetting filter to all in other tab failed")
	}
}

func TestVisibleRefreshesOnOnlineTransition(t *testing.T) {
	testSocialState(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("42", "Hội thoại A", 3)
	s.Describe("43", "Hội thoại B", 3)
	installGroups(s, 2)
	if vis := groups.visible(); len(vis) != 2 {
		t.Fatalf("expected 2 offline rows before online init, got %v", vis)
	}
	// Transition online nil -> non-nil without manually calling groups.filter()
	// (mirrors live startup order in login.go: installGroups then online = startNetwork).
	online = &network{hidden: knownHiddenState()}
	if vis := groups.visible(); len(vis) != 2 || groups.rows[vis[0]].ID != "42" || groups.rows[vis[1]].ID != "43" {
		t.Fatalf("visible() must repopulate when online transitions nil -> non-nil, got %v", vis)
	}
	// Transition back to nil and re-attach with one hidden thread filtered.
	online = nil
	if vis := groups.visible(); len(vis) != 2 {
		t.Fatalf("expected 2 rows after online -> nil, got %v", vis)
	}
	h := knownHiddenState()
	h.snapshot.Threads["43"] = true
	online = &network{hidden: h}
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "42" {
		t.Fatalf("expected hidden thread 43 filtered on online transition, got %v", vis)
	}
}
