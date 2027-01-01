package desktop

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPinSuppressionBoundToConversationAndSenderAfterRestart(t *testing.T) {
	for _, mode := range []string{"recall", "private", "server-alias", "private-distinct", "self", "private-alias-owner"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			reopen := func() *archive {
				a, err := openArchive(dir, "100")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := a.close(); err != nil {
						t.Error(err)
					}
				})
				return a
			}
			a := reopen()
			pin := boardSnapshotFixture(t, "0")
			m := oldPinnedMessage("500")
			m.GlobalID = "920"
			mark := inbox.Message{ID: "500", At: 225, Recalled: true}
			switch mode {
			case "private":
				mark.DeletedForMe = true
			case "server-alias":
				mark.ID = "920"
			case "private-distinct":
				mark.ID = "920"
				mark.DeletedForMe = true
			case "self":
				pin.UID = "100"
				m.Self = true
				m.UID = "0"
			case "private-alias-owner":
				m.UID = "100"
				m.Self = true
				pin.UID = "0"
				mark.DeletedForMe = true
			}
			if err := a.flush([]record{{id: "41", msg: m}, {id: "41", msg: mark, recall: true}}); err != nil {
				t.Fatal(err)
			}
			check := func(a *archive) {
				t.Helper()
				want := mode != "private-distinct"
				if got := a.pinPairSuppressed("41", pin); got != want {
					t.Fatalf("suppressed=%t want=%t", got, want)
				}
				if a.pinPairSuppressed("42", pin) {
					t.Error("marker leaked to different conversation")
				}
				other := pin
				other.UID = "777"
				if a.pinPairSuppressed("41", other) {
					t.Error("marker leaked to different sender")
				}
				other = pin
				other.ClientID = "802"
				if a.pinPairSuppressed("41", other) {
					t.Error("marker leaked to different client ID")
				}
				var total, wrong int
				if err := a.reader().QueryRow("SELECT COUNT(*),COALESCE(SUM(length(tag)<>17 OR length(thread)<>12),0) FROM history_suppressed").Scan(&total, &wrong); err != nil || wrong != 0 || want != (total > 0) {
					t.Fatalf("invalid persisted tags total=%d bad=%d err=%v", total, wrong, err)
				}
				if want {
					var visible int
					if err := a.reader().QueryRow("SELECT COUNT(*) FROM history WHERE body IS NOT NULL").Scan(&visible); err != nil || visible != 0 {
						t.Fatal("original body retained")
					}
				}
			}
			check(a)
			if err := a.close(); err != nil {
				t.Fatal(err)
			}
			check(reopen())
		})
	}
}

func TestPinSuppressionTransactionRollback(t *testing.T) {
	a, err := openArchive(t.TempDir(), "100")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	pin := boardSnapshotFixture(t, "0")
	m := oldPinnedMessage("500")
	if err := a.flush([]record{{id: "41", msg: m}}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec("CREATE TRIGGER reject_test_update BEFORE UPDATE OF hidden ON history BEGIN SELECT RAISE(ABORT,'test recall rollback'); END"); err != nil {
		t.Fatal(err)
	}
	if err := a.flush([]record{{id: "41", recall: true, msg: inbox.Message{ID: "500", Recalled: true}}}); err == nil {
		t.Fatal("missing rollback")
	}
	if a.pinPairSuppressed("41", pin) {
		t.Error("uncommitted UI guard")
	}
	var tag []byte
	if err := a.reader().QueryRow("SELECT tag FROM history_suppressed LIMIT 1").Scan(&tag); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("uncommitted marker %v", err)
	}
	if _, err := a.aroundMessage(t.Context(), model.ID("41"), "500", false); err != nil {
		t.Fatal("rolled-back data lost")
	}
}

func TestPinPreviewClosedOnLateAliasClear(t *testing.T) {
	a := pinFallbackArchive(t)
	pin := boardSnapshotFixture(t, "0")
	groups.board = []inbox.Message{pin}
	openPinnedTopicItem(0, 0)
	d := sheet
	online.wg.Wait()
	if !d.poll() || sheet == nil {
		t.Fatal("no initial preview")
	}
	p, ok := sheet.panel.(*pinNoticePanel)
	if !ok || !p.current() {
		t.Fatal("inactive preview")
	}
	m := oldPinnedMessage("500")
	m.GlobalID = "920"
	if err := a.flush([]record{{id: "41", msg: m}, {id: "41", recall: true, msg: inbox.Message{ID: "920", Recalled: true}}}); err != nil {
		t.Fatal(err)
	}
	if p.current() {
		t.Fatal("stale preview still active")
	}
	if !p.poll(sheet) || sheet != nil {
		t.Fatal("stale preview left open")
	}
}
