package desktop

import (
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestReceiptWithoutIDRequiresEarlierSendTime(t *testing.T) {
	n := &network{}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("51", "group", 4)
	n.recordThreadStatusWatermark("51", "", 2000, readByPeer, []model.ID{"12"})
	s.MarkStatusUpTo("51", "", 2000, inbox.StatusSeen)
	for _, at := range []int64{1999, 2000, 2001} {
		m := inbox.Message{ID: "501", At: at, Self: true, Status: inbox.StatusSent}
		page := []inbox.Message{m}
		s.ApplyChanges(0, page)
		seen := at < 2000
		if (page[0].Status == inbox.StatusSeen) != seen || (n.threadReceiptStatus("51", m) == inbox.StatusSeen) != seen || (len(n.threadWatermarkSeenPeers("51", m)) == 1) != seen {
			t.Errorf("send=%d receipt=2000: inbox=%s badge=%s members=%v", at, page[0].Status, n.threadReceiptStatus("51", m), n.threadWatermarkSeenPeers("51", m))
		}
	}
}

func TestReceiptRestoreRejectsOwnReaderAndKeepsRemoteSeen(t *testing.T) {
	testSocialState(t)
	dir := t.TempDir()
	open := func() *archive {
		a, err := openArchive(dir, "100")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	recs := []deliveryRecord{
		{Thread: "51", ServerID: "500", State: deliverySeen, Peers: map[model.ID]byte{"100": readByPeer}},
		{Thread: "51", ServerID: "501", State: deliverySeen, Peers: map[model.ID]byte{"u100": readByPeer, "12": delivered}},
		{Thread: "51", ServerID: "502", State: deliverySeen, Peers: map[model.ID]byte{"100": readByPeer, "13": readByPeer}},
		{Thread: "51", ServerID: "503", State: deliverySeen},
		{Thread: "51", ServerID: "504", State: deliverySeen, Peers: map[model.ID]byte{"0": readByPeer}},
	}
	if err := a.writeSetting(deliveryStateKey, recs); err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		a.Put(r.Thread, inbox.Message{ID: r.ServerID.String(), ClientID: "c" + r.ServerID.String(), Self: true, At: 1000, Status: inbox.StatusSeen})
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	want := map[string]inbox.DeliveryStatus{"500": inbox.StatusSent, "501": inbox.StatusDelivered, "502": inbox.StatusSeen, "503": inbox.StatusSeen, "504": inbox.StatusSent}
	for pass := 0; pass < 3; pass++ {
		a = open()
		n := &network{archive: a}
		online = n
		if err := n.restoreOutbox(); err != nil {
			t.Fatal(err)
		}
		rows, err := a.page(t.Context(), "51", inbox.Message{})
		if err != nil || len(rows) != len(recs) {
			t.Fatalf("archive rows=%d err=%v", len(rows), err)
		}
		for _, m := range n.pendingPage("51", rows) {
			r := n.activity.ledger.byServer[receiptKey{"51", model.ID(m.ID)}]
			if m.Status != want[m.ID] || deliveryStatusFromLabel(n.receipt("51", m.ID)) != want[m.ID] || r.Peers["100"] != 0 || r.Peers["u100"] != 0 || r.Peers["0"] != 0 {
				t.Errorf("restart %d message=%s status=%s receipt=%s peers=%v", pass, m.ID, m.Status, n.receipt("51", m.ID), r.Peers)
			}
		}
		if pass == 1 {
			n.recordReceipt("51", "500", "c500", readByPeer, []model.ID{"14"})
			want["500"] = inbox.StatusSeen
		}
		if err := n.saveOutbox(); err != nil {
			t.Fatal(err)
		}
		if err := a.close(); err != nil {
			t.Fatal(err)
		}
	}
	d := receiptDetail{seen: true, peers: map[model.ID]byte{"100": readByPeer, "12": delivered}}
	got := buildMessageInfoSnapshot(inbox.Message{ID: "501", Self: true, Status: inbox.StatusSent}, "51", "group", "100", 2000, "", d, nil)
	if got.deliveryLabel != "Đã nhận" || len(got.seenPeers) != 0 {
		t.Errorf("detail counted our own device as a reader: %q", got.deliveryLabel)
	}
}

func TestOutboxHistoryClientIDCannotReplaceIndependentMessages(t *testing.T) {
	testSocialState(t)
	first := inbox.Message{ID: "501", ClientID: "301", Self: true, Status: inbox.StatusSent, Text: "new"}
	other := inbox.Message{ID: "500", ClientID: "301", UID: "12", Status: inbox.StatusSeen, Text: "other"}
	for _, self := range []bool{false, true} {
		other.Self = self
		got := dedupHistory([]inbox.Message{first, other})
		if len(got) != 2 || got[0].Status != inbox.StatusSent || got[1].ID != "500" {
			t.Errorf("two server IDs were merged, self=%v: %+v", self, got)
		}
	}
	other.Self = false
	n := &network{outbox: []pendingSend{{op: operation{id: "51", localID: "tmp", clientID: "301", text: "pending"}}}}
	if rows := n.pendingPage("51", []inbox.Message{other}); len(rows) != 2 || len(n.outbox) != 1 {
		t.Errorf("a received row canceled the pending send: %d rows", len(rows))
	}
	local := inbox.Message{LocalID: "tmp", ClientID: "301", Self: true, Status: inbox.StatusPending, Text: "sending", Transient: true}
	for _, pair := range [][]inbox.Message{{local, first}, {first, local}} {
		if got := dedupHistory(pair); len(got) != 1 || got[0].ID != "501" || got[0].LocalID != "" || got[0].Status != inbox.StatusSent {
			t.Errorf("temporary copy not reconciled: %+v", got)
		}
	}
	gone := first
	gone.Recall()
	for _, pair := range [][]inbox.Message{{gone, first}, {first, gone}} {
		if got := dedupHistory(pair); len(got) != 1 || !got[0].Recalled || got[0].Text == "new" {
			t.Error("a stale copy revived a recalled message")
		}
	}
	gone.DeletedForMe = true
	for _, pair := range [][]inbox.Message{{gone, first}, {first, gone}, {gone}} {
		if got := n.pendingPage("51", pair); len(got) != 0 {
			t.Errorf("a private deletion came back: %+v", got)
		}
	}
}

func TestOutboxHistoryDoesNotConfirmProvisionalOrAmbiguousRows(t *testing.T) {
	testSocialState(t)
	pending := func() *network {
		return &network{outbox: []pendingSend{{op: operation{id: "51", localID: "tmp", clientID: "301", text: "pending"}}}}
	}
	first := inbox.Message{ID: "501", ClientID: "301", Self: true, Status: inbox.StatusSent, Text: "new"}
	older := first
	older.ID, older.Text = "500", "old"
	for _, id := range []string{"", "0", "301", "301_001"} {
		n := pending()
		local := inbox.Message{ID: id, ClientID: "301", Self: true, Status: inbox.StatusPending, Text: "sending"}
		if got := n.pendingPage("51", []inbox.Message{local}); len(got) != 1 || len(n.outbox) != 1 || n.reconciledServerID("51", "301") != "" {
			t.Errorf("a temporary row %q acknowledged a pending send: rows=%d queued=%d", id, len(got), len(n.outbox))
		}
		for _, order := range [][]inbox.Message{{local, first}, {first, local}} {
			if got := n.pendingPage("51", order); len(got) != 1 || got[0].ID != "501" || got[0].Status != inbox.StatusSent || len(n.outbox) != 0 {
				t.Errorf("real ACK next to placeholder %q failed: %+v", id, got)
			}
		}
	}
	n := pending()
	n.recordReceipt("51", "", "301", readByPeer, []model.ID{"12"})
	for _, order := range [][]inbox.Message{{first, older}, {older, first}} {
		got := n.pendingPage("51", order)
		if len(got) != 3 || len(n.outbox) != 1 || n.reconciledServerID("51", "301") != "" {
			t.Errorf("ambiguous history picked an arbitrary ACK, rows=%d queued=%d", len(got), len(n.outbox))
		}
		for _, m := range got {
			if m.Status == inbox.StatusSeen {
				t.Errorf("an early client-only receipt jumped to %q", m.ID)
			}
		}
	}
	n.reconcileEcho("51", "500", "301")
	got := n.pendingPage("51", []inbox.Message{older, first})
	if len(got) != 2 || got[0].Status != inbox.StatusSeen || got[1].Status != inbox.StatusSent || n.reconciledServerID("51", "301") != "500" {
		t.Error("ambiguous historical rows overrode an explicit live ACK")
	}
	n.pendingPage("51", []inbox.Message{first})
	if n.reconciledServerID("51", "301") != "500" {
		t.Error("a different historical page overrode an explicit live ACK")
	}
	sameID := first
	sameID.ID, sameID.GlobalID = "301", "7100"
	n = pending()
	if got := n.pendingPage("51", []inbox.Message{sameID}); len(got) != 1 || len(n.outbox) != 0 || n.reconciledServerID("51", "301") != "301" {
		t.Error("a distinct global ID should disambiguate an actual server ID")
	}
}

func TestOutboxHistoryAmbiguousStoredAckNeedsRealConfirmation(t *testing.T) {
	testSocialState(t)
	dir := t.TempDir()
	open := func() *archive {
		a, err := openArchive(dir, "100")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := open()
	if err := a.writeSetting(deliveryStateKey, []deliveryRecord{
		{Thread: "51", ServerID: "500", ClientID: "301", State: deliverySent},
		{Thread: "51", ServerID: "501", ClientID: "301", State: deliverySent},
	}); err != nil {
		t.Fatal(err)
	}
	n := &network{archive: a}
	if err := n.restoreOutbox(); err != nil {
		t.Fatal(err)
	}
	if sid := n.reconciledServerID("51", "301"); sid != "" {
		t.Errorf("restart resolved a duplicate client ID by archive order: %q", sid)
	}
	n.recordReceipt("51", "", "301", readByPeer, []model.ID{"12"})
	n.pendingPage("51", []inbox.Message{{ID: "501", Self: true, ClientID: "301"}})
	if sid := n.reconciledServerID("51", "301"); sid != "" {
		t.Errorf("one page resolved a known ambiguous client ID: %q", sid)
	}
	n.reconcileEcho("51", "500", "301")
	if err := n.saveOutbox(); err != nil {
		t.Fatal(err)
	}
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a = open()
	defer a.close()
	n = &network{archive: a}
	if err := n.restoreOutbox(); err != nil {
		t.Fatal(err)
	}
	if n.reconciledServerID("51", "301") != "500" || n.receipt("51", "500") != "Đã xem" || n.receipt("51", "501") != "Đã gửi" {
		t.Errorf("restart after live confirmation: id=%s first=%s second=%s", n.reconciledServerID("51", "301"), n.receipt("51", "500"), n.receipt("51", "501"))
	}
}
