package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// shared-worker 26.12.20 executeGetAllQuery / findEncryptInfo: isLast
// settles the batch stream. An explicit partial scope still hasMore unless
// the caller has obtained its limit or another page covers the older range.
func TestV2FinalBatchDoesNotHideAnOpenMessageRange(t *testing.T) {
	const aID, bID = "oneone/102", "oneone/103"
	type page struct {
		partition string
		from, to  int64
		ts        uint64
	}
	head := page{aID, 1000, 0, 1000}
	tail := page{aID, 0, 999, 800}
	other := page{bID, 0, 0, 600}
	recent := time.Now().Add(-time.Hour).UnixMilli()
	for _, tc := range []struct {
		name                          string
		pages                         []page
		limit                         int
		reverse, unscoped, incomplete bool
		twoScopes, recentOnly, replay bool
	}{
		{name: "last still has more", pages: []page{head}, incomplete: true},
		{name: "other partition cannot finish this one", pages: []page{head, other}, incomplete: true},
		{name: "hole between separate pages", pages: []page{head, other, {aID, 0, 800, 700}}, incomplete: true},
		{name: "continuation", pages: []page{head, tail}},
		{name: "older page arrives first", pages: []page{head, tail}, reverse: true},
		{name: "empty continuation", pages: []page{head, {aID, 0, 999, 0}}},
		{name: "adjacent scope expanded by PC", pages: []page{head, {aID, 0, 800, 700}}},
		{name: "caller limit satisfied", pages: []page{head}, limit: 1},
		{name: "two scopes do not double one file", pages: []page{head}, twoScopes: true, limit: 2, incomplete: true},
		{name: "old row cannot satisfy recent query", pages: []page{{aID, recent, 0, 1000}}, limit: 1, recentOnly: true, incomplete: true},
		{name: "in range row satisfies recent query", pages: []page{{aID, recent, 0, uint64(recent)}}, limit: 1, recentOnly: true},
		{name: "other partition cannot satisfy limit", pages: []page{head, other}, limit: 2, incomplete: true},
		{name: "overlap after another chat", pages: []page{head, other, {aID, 500, 1200, 1050}}, limit: 2, incomplete: true},
		{name: "adjacent overlap", pages: []page{head, {aID, 500, 1200, 1050}}, limit: 2, incomplete: true},
		{name: "overlap in reverse order", pages: []page{head, other, {aID, 500, 1200, 1050}}, reverse: true, limit: 2, incomplete: true},
		{name: "repeated row at exact upper edge", pages: []page{head, other, {aID, 500, 1200, 1000}}, replay: true, limit: 2, incomplete: true},
		{name: "one older row satisfies limit", pages: []page{head, other, {aID, 500, 1200, 999}}, limit: 2},
		{name: "one older row arrives first", pages: []page{head, other, {aID, 500, 1200, 999}}, limit: 2, reverse: true},
		{name: "explicitly empty conversation", pages: []page{{aID, 0, 0, 0}}},
		{name: "short complete page", pages: []page{{aID, 0, 0, 1200}}, limit: 10},
		{name: "legacy no scopes", pages: []page{head}, unscoped: true},
		{name: "finite upper bound from older phone", pages: []page{{aID, 0, 1100, 1000}}},
		{name: "finite upper still needs earlier rows", pages: []page{{aID, 900, 1100, 1000}}, incomplete: true},
		{name: "finite upper and complete continuation", pages: []page{{aID, 900, 1100, 1000}, {aID, 0, 899, 800}}},
		{name: "finite upper limit satisfied", pages: []page{{aID, 900, 1100, 1000}}, limit: 1},
		{name: "reversed bounds are not an unscoped legacy response", pages: []page{{aID, 1100, 900, 1000}}, incomplete: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, store, api, m, _ := openTestTransferSetup(t, "100")
			if tc.limit > 0 {
				cfg := m.phonePolicy()
				cfg.V2ManualQuery = zalo.PhoneSyncQuery{Configured: true, ConversationLimit: -1, ConversationDays: -1, MessageDays: -1, MessagesPerConversation: tc.limit}
				if tc.recentOnly {
					cfg.V2ManualQuery.MessageDays = 1
				}
				m.api = &configuredTransferAPI{api, cfg}
			}
			parts := []string{aID}
			saved := 0
			for _, p := range tc.pages {
				if p.partition == bID {
					parts = append(parts, bID)
				}
				if p.partition == aID && p.ts > 0 {
					saved++
				}
			}
			if tc.replay {
				saved--
			}
			if tc.unscoped {
				parts = append(parts, bID)
			}
			var requests int
			api.onRequestV2 = func(req map[string]any) (json.RawMessage, error) {
				requests++
				sid, ik, ek, _ := assertValidSyncV2Request(t, req)
				peer := newRealMobileSyncV2Peer(t)
				emit := func(i, typ int, blob []byte, sc []event.SyncV2Scope) {
					url := fmt.Sprintf("https://fixture.invalid/%d.bin", i)
					api.chunks[url] = blob
					raw, _ := json.Marshal(map[string]any{"syncId": sid, "idx": i, "isLast": i == len(tc.pages), "batchType": typ, "msgUrl": url, "scopes": sc})
					m.HandleControlEvent("transfer_sync2", "upload_batch", raw)
				}
				emit(0, zalo.SyncV2BatchMetadataEmbedded, peer.sealMetadataRaw(t, ik, ek, nil), []event.SyncV2Scope{{Partition: "metadata_" + sid}})
				type packet struct {
					content []byte
					scopes  []event.SyncV2Scope
				}
				packets := make([]packet, len(tc.pages))
				for i, p := range tc.pages {
					part := syncwire.Sync2Partition{ID: p.partition}
					if p.ts > 0 {
						part.Messages = []syncwire.Sync2Message{{SenderID: p.partition[len("oneone/"):], ClientID: uint64(i + 1), MsgType: syncwire.Sync2MsgTypeText, Timestamp: p.ts, GlobalID: fmt.Sprint(501 + i), Content: "fixture"}}
					}
					if tc.replay && i == len(tc.pages)-1 {
						part.Messages[0].GlobalID = "501"
						part.Messages[0].ClientID = 1
					}
					packets[i].content = peer.sealMessageChunk(t, syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{part}})
					if !tc.unscoped {
						packets[i].scopes = []event.SyncV2Scope{{Partition: p.partition, From: p.from, To: p.to}}
						if tc.twoScopes {
							packets[i].scopes = append(packets[i].scopes, event.SyncV2Scope{Partition: p.partition, From: 800, To: 999})
						}
					}
				}
				for i := range packets {
					if tc.reverse {
						i = len(packets) - i - 1
					}
					emit(i+1, zalo.SyncV2BatchMessage, packets[i].content, packets[i].scopes)
				}
				return json.RawMessage(`{}`), nil
			}
			s, err := m.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2Partitions: parts, SkipConfirmWait: true})
			var cp TransferCheckpoint
			if e := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); e != nil {
				t.Fatal(e)
			}
			if requests != 1 || len(api.wsCalls) != 1 {
				t.Fatalf("unexpected session or ACK count: requests=%d writes=%d", requests, len(api.wsCalls))
			}
			reason := api.wsCalls[0].payload["data"].(map[string]any)["reason"].(int)
			if tc.incomplete {
				if err == nil || s.ErrorCode != TransferErrPartial || s.State == TransferCompleted || cp.AckSent || cp.ImportedCommitted || reason != SyncDisposeError {
					t.Fatalf("incomplete range accepted: state=%s reason=%d ack=%t stored=%t err=%v", s.State, reason, cp.AckSent, cp.ImportedCommitted, err)
				}
				// Both the live status and the summary opened after a restart
				// must say what remains missing, even if isLast was received.
				record := summaryOfPhoneResult(cp)
				if record == nil {
					t.Fatal("missing saved status for incomplete range")
				}
				for _, status := range []TransferSnapshot{s, record.saved().snapshot} {
					d := &deskSheet{}
					addTransferCounters(d, status)
					if status.State != TransferFailed || status.ErrorCode != TransferErrPartial || status.ImportedMessages != s.ImportedMessages || !slices.ContainsFunc(d.rows, func(r sheetRow) bool {
						return r.detail == "V2 · thiếu một phần lịch sử hội thoại"
					}) {
						t.Fatalf("partial result lost on status sheet: state=%s code=%s step=%q", status.State, status.ErrorCode, status.FailureStep)
					}
				}
			} else if err != nil || s.State != TransferCompleted || !cp.AckSent || !cp.ImportedCommitted || reason != SyncDisposeSyncSuccess {
				t.Fatalf("complete range refused: state=%s reason=%d err=%v", s.State, reason, err)
			}
			if rows, e := a.page(t.Context(), "u102", inbox.Message{}); e != nil || len(rows) != saved {
				t.Fatalf("received history changed: saved=%d want=%d err=%v", len(rows), saved, e)
			}
		})
	}
}

func TestV2CoveredRowsUseOriginalRetryBounds(t *testing.T) {
	c := syncV2Work{kind: "message", parts: []string{"a"}, upper: map[string]int64{"a": 800}, limits: map[string]int{"a": 3}}.coverage()
	c.from = 100
	rows := []syncwire.Sync2Message{{Timestamp: 99}, {Timestamp: 100}, {Timestamp: 800}, {Timestamp: 801}, {Timestamp: ^uint64(0)}}
	inRange := func() int {
		counts := make(syncV2BatchRows)
		c.rowsInQuery(counts, "a", rows)
		return counts["a"].count
	}
	if n := inRange(); n != 2 {
		t.Fatalf("range endpoints were not inclusive: %d", n)
	}
	c.observePage(2, []event.SyncV2Scope{{Partition: "a", From: 600, To: 800}}, syncV2BatchRows{"a": {count: 1}}, false)
	if c.cursor["a"] != 599 || c.remaining["a"] != 2 || inRange() != 2 {
		t.Fatal("out-of-order last row used the current timeout cursor")
	}
	c.observePage(3, []event.SyncV2Scope{{Partition: "a", From: 200, To: 450}}, syncV2BatchRows{"a": {count: 1}}, false)
	original := slices.Clone(c.windows["a"].pages)
	if c.openRanges() != 1 || c.openRanges() != 1 || !slices.Equal(original, c.windows["a"].pages) {
		t.Fatal("coverage checks changed the original file bounds")
	}
	c.observePage(4, []event.SyncV2Scope{{Partition: "a", From: 100, To: 199}}, syncV2BatchRows{"a": {}}, false)
	if c.openRanges() != 0 {
		t.Fatal("fully covered day range still marked incomplete")
	}
}

func TestV2RetryCannotSkipTheRequestedUpperEdge(t *testing.T) {
	for _, tc := range []struct {
		name string
		to   int64
		want int
	}{
		{"retry leaves a gap", 1000, 1},
		{"retry covers the edge", 9800, 0},
		{"retry includes overlap", 10500, 0},
		{"retry has no upper bound", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := syncV2Work{kind: "message", parts: []string{"a"}, upper: map[string]int64{"a": 9800}}.coverage()
			c.observePage(0, []event.SyncV2Scope{{Partition: "a", To: tc.to}}, syncV2BatchRows{"a": {count: 1}}, true)
			if n := c.openRanges(); n != tc.want {
				t.Fatalf("open ranges=%d, want %d", n, tc.want)
			}
		})
	}
}

func TestV2OverlappingFilesKeepExactRetryBudget(t *testing.T) {
	for _, tt := range []struct {
		name       string
		head, tail []uint64
		want       int
	}{
		{"newer overlap", []uint64{1000}, []uint64{1050}, 4},
		{"exact replay", []uint64{1000}, []uint64{1000}, 4},
		{"mixed with tied rows", []uint64{1100, 1000}, []uint64{999, 1050, 999, 1000}, 1},
		{"cursor is last accepted row", []uint64{1100}, []uint64{1050}, 3},
		{"empty file does not duplicate previous row", []uint64{1000}, nil, 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			work := syncV2Work{kind: "message", parts: []string{"a", "b"}, limits: map[string]int{"a": 5}}
			c := work.coverage()
			send := func(i int, scope event.SyncV2Scope, stamp []uint64) {
				rows := make(syncV2BatchRows)
				// One encrypted file can deliver this partition in several fragments.
				for _, ts := range stamp {
					c.rowsInQuery(rows, scope.Partition, []syncwire.Sync2Message{{Timestamp: ts}})
				}
				c.observePage(i, []event.SyncV2Scope{scope}, rows, false)
			}
			send(1, event.SyncV2Scope{Partition: "a", From: 1000}, tt.head)
			send(2, event.SyncV2Scope{Partition: "b"}, nil)
			send(3, event.SyncV2Scope{Partition: "a", From: 500, To: 1200}, tt.tail)
			if c.openRanges() != 1 {
				t.Fatal("partial scope advanced to a successful result")
			}
			next, ok := work.retryMissing(c, 1, &TransferError{Code: TransferErrReceiveTimeout})
			if !ok || !slices.Equal(next.parts, []string{"a"}) || next.limits["a"] != tt.want || next.upper["a"] != 499 {
				t.Fatalf("retry should resume through 499 with %d rows left, got %+v", tt.want, next)
			}
		})
	}
}

func TestV2UnlimitedRangeDoesNotRetainMessageTimestamps(t *testing.T) {
	c := newSyncV2Coverage([]string{"a"})
	rows := make(syncV2BatchRows)
	page := make([]syncwire.Sync2Message, 32)
	for i := range page {
		page[i].Timestamp = uint64(i + 1)
	}
	for range 1024 {
		c.rowsInQuery(rows, "a", page)
	}
	if n := len(rows["a"].times); n != 0 {
		t.Fatalf("full-history imports retained %d row timestamps", n)
	}
}
