package desktop

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestMessageInfoAutoLoadAndReceiptPrivacy(t *testing.T) {
	testSocialState(t)
	var statusCalls atomic.Int32
	var locked atomic.Bool
	c := testChatDisplayClient(t, zalo.ChatDisplayConfig{}, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/group/getgi/v2":
			if locked.Load() {
				return mockJSONResponse(r, `{"error_code":0,"data":{"groupId":"518","creatorId":"101","totalMember":25,"memberIds":["101","102","777"],"setting":{"lockViewMember":1}}}`), nil
			}
			return mockJSONResponse(r, `{"error_code":0,"data":{"groupId":"518","creatorId":"101","totalMember":25,"memberIds":["101","102","777"]}}`), nil
		case "/api/group/getStatusMsg":
			statusCalls.Add(1)
			return mockJSONResponse(r, `{"error_code":0,"data":{"statusInfos":[{"tId":"518","ids":[{"id":"101","seen":"50","deliver":"51"},{"id":"102","seen":"49","deliver":"50"},{"id":"777","seen":"80"},{"id":"999","seen":"80"}]},{"tId":"888","ids":[{"id":"102","seen":"60"}]}]}}`), nil
		}
		t.Errorf("unexpected status request %s", r.URL.Path)
		return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("518", "Nhóm", 25)
	installGroups(s, 1)
	var wg sync.WaitGroup
	online = &network{c: c, ctx: t.Context(), wg: &wg}
	live = true
	oldDown := connectionDown.Swap(false)
	defer connectionDown.Store(oldDown)
	m := inbox.Message{Self: true, ID: "50", ThreadID: "518", Text: "Xin chào"}
	// Background status is limited to 20 members even though the detail
	// popup can show this non-community group's individual read cursors.
	online.hydrateThreadStatus("518")
	wg.Wait()
	if statusCalls.Load() != 0 {
		t.Fatal("background status ignored group size")
	}
	messageInfo(m)
	waitSheetDone(t, &wg)
	p, ok := sheet.panel.(*messageInfoPanel)
	if !ok || statusCalls.Load() != 1 || len(p.snap.seenPeers) != 1 || p.snap.seenPeers[0].uid != "101" || len(p.snap.deliveredOnly) != 1 || p.snap.deliveredOnly[0].uid != "102" {
		t.Fatalf("incorrect automatic status result, calls=%d panel=%+v", statusCalls.Load(), p)
	}
	if l := p.layout(); l.total != 170 || l.box.W != 500 {
		t.Fatalf("unexpected popup layout: %+v", l)
	}
	dismissSheet()
	locked.Store(true)
	messageInfo(m)
	waitSheetDone(t, &wg)
	p = sheet.panel.(*messageInfoPanel)
	if p.showPeers() || p.layout().total != 0 || statusCalls.Load() != 1 {
		t.Fatal("private roster exposed cached receipts")
	}
	dismissSheet()
	m.Self = false
	messageInfo(m)
	if sheet.pending != nil {
		t.Fatal("received message must not request other readers")
	}
	dismissSheet()
	groups.rows[selected].IsCommunity = true
	online.activity.byMessage = map[receiptKey]receiptDetail{{"518", "50"}: {peers: map[model.ID]byte{"101": readByPeer}}}
	if ids, hidden := resolveSeenPeerUIDsForMsg(groups, m); !hidden || len(ids) != 0 {
		t.Fatalf("community receipt identities leaked: %v", ids)
	}
}
