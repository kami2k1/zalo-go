package desktop

import (
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPinLookupChecksDeletionAndIdentityAtPresentation(t *testing.T) {
	for _, mode := range []string{"missing-control", "recall-marker", "delete-marker", "recall-board", "delete-board", "expired-board", "unpin-control", "exact-control", "exact-plus-client-collision", "alias-conflict", "alias-match-control", "late-delete-archive", "late-delete-exact", "late-delete-global-alias", "late-global-recall"} {
		t.Run(mode, func(t *testing.T) {
			a := pinFallbackArchive(t)
			pin := boardSnapshotFixture(t, "0")
			put := func(r ...record) {
				t.Helper()
				if err := a.flush(r); err != nil {
					t.Fatal(err)
				}
			}
			m := oldPinnedMessage("500")
			wantShown := mode == "missing-control"
			var wantID string
			switch mode {
			case "recall-marker", "delete-marker":
				put(record{id: "41", msg: m})
				put(record{id: "41", recall: true, msg: inbox.Message{ID: m.ID, At: 210, Recalled: true, DeletedForMe: mode == "delete-marker"}})
				groups.store.Recall("41", "500")
			case "exact-control", "exact-plus-client-collision":
				pin = boardSnapshotFixture(t, "920")
				m.ID = "920"
				put(record{id: "41", msg: m})
				if mode == "exact-plus-client-collision" {
					groups.history = []inbox.Message{oldPinnedMessage("501")}
				}
				wantID = m.ID
			case "alias-conflict", "alias-match-control", "late-global-recall":
				pin = boardSnapshotFixture(t, "920")
				m.GlobalID = "920"
				if mode == "alias-conflict" {
					m.GlobalID = "921"
				}
				if mode == "alias-match-control" {
					wantID = m.ID
				}
				put(record{id: "41", msg: m})
			case "late-delete-exact", "late-delete-global-alias":
				pin = boardSnapshotFixture(t, "920")
				if mode == "late-delete-exact" {
					m.ID = "920"
				} else {
					m.GlobalID = "920"
				}
				put(record{id: "41", msg: m})
			case "late-delete-archive":
				put(record{id: "41", msg: m})
			}
			groups.board = []inbox.Message{pin}
			openPinnedTopicItem(0, 0)
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatalf("no async lookup, highlight=%q", groups.highlightID)
			}
			online.wg.Wait()
			switch mode {
			case "recall-board":
				groups.board[0].Recalled = true
			case "delete-board":
				groups.board[0].DeletedForMe = true
			case "expired-board":
				groups.board[0].Expires = 1
			case "unpin-control":
				groups.board = nil
			case "late-delete-archive", "late-delete-exact", "late-delete-global-alias":
				put(record{id: "41", recall: true, msg: inbox.Message{ID: m.ID, At: 210, Recalled: true, DeletedForMe: true}})
			case "late-global-recall":
				groups.store.Recall("41", "920")
			}
			d.poll()
			var shown, tracked bool
			if sheet != nil {
				if p, ok := sheet.panel.(*pinNoticePanel); ok {
					shown = p.current()
					tracked = p.tracked
				}
			}
			if shown != wantShown || groups.highlightID != wantID {
				t.Errorf("shown=%v tracked=%v wantShown=%v highlight=%q wantID=%q status=%q", shown, tracked, wantShown, groups.highlightID, wantID, d.status)
			}
		})
	}
}

func TestPinCompetingLoadedAndArchivedAliases(t *testing.T) {
	for _, mode := range []string{"late-alias", "late-history", "late-exact", "present-exact-on-disk", "present-conflict", "same-alias", "same-primary", "changed-client", "changed-account"} {
		t.Run(mode, func(t *testing.T) {
			a := pinFallbackArchive(t)
			pin := boardSnapshotFixture(t, "920")
			archived := oldPinnedMessage("500")
			archived.GlobalID = pin.ID
			arriving := oldPinnedMessage("501")
			arriving.GlobalID = pin.ID
			want := ""
			switch mode {
			case "same-primary":
				archived.ID = pin.ID
				want = pin.ID
			case "late-exact":
				arriving.ID = pin.ID
				arriving.GlobalID = ""
				want = pin.ID
			case "present-exact-on-disk":
				archived.ID = pin.ID
				want = pin.ID
				groups.history = []inbox.Message{arriving}
			case "present-conflict":
				groups.page = []inbox.Message{arriving}
			case "same-alias":
				arriving = archived
				want = archived.ID
			}
			if err := a.flush([]record{{id: "41", msg: archived}}); err != nil {
				t.Fatal(err)
			}
			groups.board = []inbox.Message{pin}
			openPinnedTopicItem(0, 0)
			d := sheet
			if d == nil || d.pending == nil {
				t.Fatalf("skipped archive disambiguation, highlight=%q", groups.highlightID)
			}
			online.wg.Wait()
			switch mode {
			case "changed-client", "changed-account":
				self := model.ID("100")
				if mode == "changed-account" {
					self = "101"
				}
				online.c, _ = newBoardTestClient(t, self, func(string, string, map[string]any) (int, string) { t.Error("request after switch"); return 404, "" })
			case "late-history":
				groups.history = []inbox.Message{arriving}
			case "present-exact-on-disk", "present-conflict":
			default:
				groups.page = []inbox.Message{arriving}
			}
			d.poll()
			if groups.highlightID != want {
				t.Errorf("highlight=%q want=%q", groups.highlightID, want)
			}
			if sheet != nil {
				if _, ok := sheet.panel.(*pinNoticePanel); ok {
					t.Error("ambiguous result opened notice")
				}
			}
		})
	}
}

func TestPinNoticeRechecksAccountWhileOpen(t *testing.T) {
	_ = pinFallbackArchive(t)
	pin := boardSnapshotFixture(t, "0")
	groups.board = []inbox.Message{pin}
	openPinnedTopicItem(0, 0)
	d := sheet
	online.wg.Wait()
	if !d.poll() || sheet == nil {
		t.Fatal("no active preview")
	}
	p, ok := sheet.panel.(*pinNoticePanel)
	if !ok || !p.current() {
		t.Fatal("initial notice unavailable")
	}
	online.c, _ = newBoardTestClient(t, "100", func(string, string, map[string]any) (int, string) { t.Error("unexpected request"); return 404, "" })
	if p.current() || !p.poll(sheet) || sheet != nil {
		t.Fatal("preview survived client switch")
	}
	online.c, _ = newBoardTestClient(t, "101", func(string, string, map[string]any) (int, string) { t.Error("cross-account request"); return 404, "" })
	openPinnedTopicItem(0, 0)
	if sheet != nil && sheet.pending != nil {
		t.Fatal("started a cross-account lookup")
	}
}
