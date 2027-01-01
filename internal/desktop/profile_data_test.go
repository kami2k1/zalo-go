package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestParseLaunchArgsProfileAndDataDir(t *testing.T) {
	o, err := parseLaunchArgs([]string{"login", "--profile", "1", "--data-dir", `D:\ZaloProfiles`})
	if err != nil {
		t.Fatal(err)
	}
	if o.profile != "1" || o.dataDir != `D:\ZaloProfiles` || !o.live || !o.remember {
		t.Fatalf("launch options = %+v", o)
	}
	if _, err := parseLaunchArgs([]string{"--profile", "bad/name"}); err == nil {
		t.Fatal("path traversal profile was accepted")
	}
}

func TestProfileDataDirMovesOnlyOnNextOpen(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	oldProfile, oldOverride, oldMigration := launchProfile, launchDataDir, profileMigrationAllowed
	oldMinFree := minimumDataFreeBytes
	t.Cleanup(func() {
		launchProfile, launchDataDir = oldProfile, oldOverride
		profileMigrationAllowed = oldMigration
		minimumDataFreeBytes = oldMinFree
	})
	minimumDataFreeBytes = 1
	launchProfile, launchDataDir = "", ""
	current, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "cookies.json"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "zalo-data")
	if err := saveProfileDataDir(target); err != nil {
		t.Fatal(err)
	}
	profileMigrationAllowed = false
	if got, err := appDir(); err != nil || filepath.Clean(got) != filepath.Clean(current) {
		t.Fatalf("running process switched archive before restart: got=%q err=%v", got, err)
	}
	if _, err := os.Stat(filepath.Join(target, "cookies.json")); !os.IsNotExist(err) {
		t.Fatalf("running process copied archive before restart: err=%v", err)
	}
	profileMigrationAllowed = true
	// The running process keeps the old archive until it is restarted.
	if _, err := os.Stat(filepath.Join(current, "cookies.json")); err != nil {
		t.Fatalf("current archive moved too early: %v", err)
	}
	got, err := appDir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(got) != filepath.Clean(target) {
		t.Fatalf("resolved data dir = %q, want %q", got, target)
	}
	if _, err := os.Stat(filepath.Join(target, "cookies.json")); err != nil {
		t.Fatalf("restart migration did not copy archive: %v", err)
	}
}

func TestGroupRefreshPreservesOpenConversationWhenRowsReorder(t *testing.T) {
	oldGroups, oldPeople, oldSelected, oldLive := groups, people, selected, live
	t.Cleanup(func() { groups, people, selected, live = oldGroups, oldPeople, oldSelected, oldLive })
	live = true
	s := inbox.NewPrivate()
	defer s.Close()
	installGroups(s, 2)
	s.Describe("u1", "One", 0)
	s.Describe("u2", "Two", 0)
	s.Add(event.GroupMessage{GroupID: "u1", Message: model.Message{MsgID: "u1-old", TimestampMS: 100, Content: "old"}})
	s.Add(event.GroupMessage{GroupID: "u2", Message: model.Message{MsgID: "u2-old", TimestampMS: 200, Content: "old"}})
	groups.refresh()
	for i := range groups.rows {
		if groups.rows[i].ID == "u2" {
			selected = i
			break
		}
	}
	if selected < 0 || groups.rows[selected].ID != "u2" {
		t.Fatalf("fixture did not select u2: selected=%d rows=%+v", selected, groups.rows)
	}
	// A newer message in another row moves that row to the top.
	s.Add(event.GroupMessage{GroupID: "u1", Message: model.Message{MsgID: "u1-new", TimestampMS: 300, Content: "new"}})
	groups.refresh()
	if selected < 0 || selected >= len(groups.rows) || groups.rows[selected].ID != "u2" {
		t.Fatalf("open conversation changed after reorder: selected=%d rows=%+v", selected, groups.rows)
	}
}
