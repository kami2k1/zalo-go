package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

func TestV2UnmatchedGroupRowsAreNotReportedAsFullSuccess(t *testing.T) {
	a, store, api, mgr, _ := openTestTransferSetup(t, "10001")
	mobile := newRealMobileSyncV2Peer(t)
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		_, ik, ek, _ := assertValidSyncV2Request(t, payload)
		mk := func(id string) syncwire.Sync2Message {
			return syncwire.Sync2Message{SenderID: "10", ClientID: 3, MsgType: syncwire.Sync2MsgTypeText, Timestamp: 1001, GlobalID: id, Content: "test"}
		}
		blob := mobile.sealMetadataMsgChunk(t, ik, ek, syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{
			{ID: "group/10", Messages: []syncwire.Sync2Message{mk("10")}},
			{ID: "group/opaque-absent", Messages: []syncwire.Sync2Message{mk("11"), mk("12")}},
		}})
		const url = "https://cdn.zalo.me/check-row-count.bin"
		api.chunks[url] = blob
		desc := TransferChunkDescriptor{SessionID: "count-rows", ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: url, BatchType: "2", Checksum: sha256HexBytes(blob)}
		b, _ := json.Marshal(map[string]any{"syncId": "count-rows", "chunks": []TransferChunkDescriptor{desc}})
		return b, nil
	}
	s, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SyncV2DBType: "message", SkipConfirmWait: true})
	if err != nil || s.State != TransferCompleted || !s.AckSent || !s.ImportedCommitted || s.ImportedMessages != 1 {
		t.Fatalf("expected committed partial visibility, state=%v saved=%d err=%v", s.State, s.ImportedMessages, err)
	}
	report := mgr.transferReport()
	if !strings.Contains(report, "unmapped_rows=2") || strings.Contains(report, "opaque-absent") || strings.Contains(s.StatusLabel, "thành công") {
		t.Errorf("missing or unsafe omission count, label=%q", s.StatusLabel)
	}
	var cp TransferCheckpoint
	if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil || cp.PhoneResults[1] == nil {
		t.Fatalf("missing display record %v", err)
	}
	for _, snap := range []TransferSnapshot{s, savedPhoneResultFrom(cp).snapshot, cp.PhoneResults[1].saved().snapshot} {
		d := &deskSheet{}
		addTransferCounters(d, snap)
		var text string
		for _, r := range d.rows {
			text += r.title + " " + r.detail + " "
		}
		if !strings.Contains(text, "2 tin") || !strings.Contains(text, "nhóm") || strings.Contains(text, "opaque-absent") || strings.Contains(snap.StatusLabel, "thành công") {
			t.Errorf("omitted messages lost on status/restore (%q): %s", snap.StatusLabel, text)
		}
	}
	if page, err := a.page(t.Context(), "gopaque-absent", inbox.Message{}); err != nil || len(page) != 0 {
		t.Fatal("unmapped rows acquired a synthetic destination")
	}
}

type v2GroupLookupFunc func(context.Context, []string) (map[string]model.ID, error)

func (f v2GroupLookupFunc) ResolveGlobalGroupIDs(ctx context.Context, ids []string) (map[string]model.ID, error) {
	return f(ctx, ids)
}

func TestV2ConversationGroupLookupOnlyRetriesGaps(t *testing.T) {
	parts := []string{"group/first", "oneone/friend", "group/g-opaque", "group/missing", "group/missing"}
	var calls [][]string
	var pauses []time.Duration
	resolver := v2GroupLookupFunc(func(_ context.Context, ids []string) (map[string]model.ID, error) {
		calls = append(calls, slices.Clone(ids))
		have := map[string]model.ID{"first": "333"}
		if len(calls) >= 2 {
			have["g-opaque"] = "444"
		}
		return have, nil
	})
	got, missing, err := knownV2Groups(t.Context(), resolver, parts, func(_ context.Context, d time.Duration) error { pauses = append(pauses, d); return nil })
	if err != nil || missing != 1 || !slices.Equal(got, parts[:3]) || !slices.Equal(pauses, []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}) {
		t.Fatalf("lookup got=%v missing=%d waits=%v err=%v", got, missing, pauses, err)
	}
	if len(calls) != 4 || !slices.Equal(calls[0], []string{"first", "g-opaque", "missing"}) || !slices.Equal(calls[1], []string{"g-opaque", "missing"}) ||
		!slices.Equal(calls[2], []string{"missing"}) || !slices.Equal(calls[3], []string{"missing"}) {
		t.Fatalf("wrong retries: %v", calls)
	}
}

func TestV2ConversationGroupLookupStopsOnStallCancelAndIncompleteDirectory(t *testing.T) {
	var calls int
	resolver := v2GroupLookupFunc(func(_ context.Context, ids []string) (map[string]model.ID, error) {
		calls++
		return map[string]model.ID{}, nil
	})
	parts := []string{"group/unknown", "oneone/peer"}
	noWait := func(context.Context, time.Duration) error { return nil }
	got, missing, err := knownV2Groups(t.Context(), resolver, parts, noWait)
	if err != nil || calls != 3 || missing != 1 || !slices.Equal(got, parts[1:]) {
		t.Fatalf("stall count %d %d %v %v", calls, missing, got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = knownV2Groups(ctx, resolver, parts, awaitGroupDirectory); !errors.Is(err, context.Canceled) || calls != 3 {
		t.Fatal("cancelled lookup ran")
	}
	broken := v2GroupLookupFunc(func(context.Context, []string) (map[string]model.ID, error) { return nil, errors.New("unavailable") })
	got, missing, err = knownV2Groups(t.Context(), broken, parts, noWait)
	if err == nil || missing != 0 || len(got) != 0 || classifyTransferErr(err) != TransferErrNetwork {
		t.Fatal("directory outage mistaken for absent membership")
	}
}

func TestV2MessageGroupIDsNeverFallThroughToUserOrRawNumber(t *testing.T) {
	data := syncwire.Sync2MessageChunk{Partitions: []syncwire.Sync2Partition{
		{ID: "group/1234", Messages: []syncwire.Sync2Message{{GlobalID: "1"}}},
		{ID: "group/shared", Messages: []syncwire.Sync2Message{{GlobalID: "2"}}},
		{ID: "oneone/shared", Messages: []syncwire.Sync2Message{{GlobalID: "3"}}},
		{ID: "group/exact", Messages: []syncwire.Sync2Message{{GlobalID: "4"}}},
	}}
	ids := map[string]model.ID{"shared": "111", "group/exact": "222"}
	out, n := filterV2MessageGroups(data, ids, true)
	if n != 2 || len(out.Partitions) != 2 || out.Partitions[0].ID != "oneone/shared" || out.Partitions[1].ID != "group/exact" || data.Partitions[0].ID != "group/1234" {
		t.Fatal("unsafe or destructive group fallback")
	}
	out, n = filterV2MessageGroups(data, ids, false)
	if n != 1 || len(out.Partitions) != 3 || out.Partitions[0].ID != "group/1234" {
		t.Fatal("offline numeric fixture lost")
	}
}

func TestV2OmissionCountersAreScopedToOneRun(t *testing.T) {
	cp := TransferCheckpoint{Mode: ModePhoneTransferV2, UpdatedAtMS: 2, State: TransferCompleted, ImportedCommitted: true, AckSent: true, V2: transferV2Progress{UnmappedGroups: 3, UnmappedRows: 5, Temporary: 2}}
	m := new(PhoneTransferManager)
	m.restoreTransferProgressLocked(cp)
	m.state = cp.State
	m.resetTransferSignalsLocked()
	s := m.Snapshot()
	if !s.incompleteHistory() || s.ProgressPercent == 100 || s.V2 != cp.V2 || s.StatusLabel != partialV2Label {
		t.Fatal("second request dropped prior group counts")
	}
	if restored := summaryOfPhoneResult(cp).saved().snapshot; restored.V2 != cp.V2 || !restored.incompleteHistory() {
		t.Fatal("inert history dropped omissions")
	}
	m.resetTransferTraceLocked()
	if got := m.Snapshot(); got.incompleteHistory() || got.V2 != (transferV2Progress{}) {
		t.Fatal("new run reused counts")
	}
}

func TestV2OptionalGroupRetryCannotEraseAnEarlierMatch(t *testing.T) {
	var calls int
	lookup := v2GroupLookupFunc(func(_ context.Context, ids []string) (map[string]model.ID, error) {
		calls++
		switch calls {
		case 1:
			return map[string]model.ID{"a": "12"}, nil
		case 2:
			return map[string]model.ID{"b": "34"}, errors.New("partial directory")
		}
		return map[string]model.ID{"c": "56"}, nil
	})
	got, miss, err := knownV2Groups(t.Context(), lookup, []string{"group/a", "group/b", "group/c"}, func(context.Context, time.Duration) error { return nil })
	if err != nil || !slices.Equal(got, []string{"group/a", "group/c"}) || miss != 1 || calls != 4 {
		t.Fatalf("retry accepted ambiguous data or lost a known group: %v %d %d %v", got, miss, calls, err)
	}
}

func TestV2PartialHistorySurvivesPresentationAndBanner(t *testing.T) {
	a, _, _, mgr, _ := openTestTransferSetup(t, "100")
	n := transferViewFixture(t, a, mgr, "23")
	view := mgr.beginHistoryUpdate(n)
	mgr.mu.Lock()
	mgr.mode, mgr.state, mgr.importedMessages = ModePhoneTransferV2, TransferCompleted, 1
	mgr.v2 = transferV2Progress{UnmappedGroups: 2, UnmappedRows: 3, Invalid: 1}
	mgr.mu.Unlock()
	if b := currentSyncV2Banner(); b.tone == "success" || b.label == partialV2Label {
		t.Fatal("terminal banner before the local projection finished")
	}
	if !mgr.finishHistoryUpdate(view, nil) {
		t.Fatal("projection was lost")
	}
	if b := currentSyncV2Banner(); !b.active || b.tone != "waiting" || b.label != partialV2Label || b.cta != "Xem" || b.progress == 100 {
		t.Fatalf("incomplete banner reported success: %+v", b)
	}
	openPhoneTransferStatusSheet(mgr)
	var titles []string
	for _, r := range sheet.rows {
		titles = append(titles, r.title)
	}
	s := strings.Join(titles, " ")
	for _, want := range []string{partialV2Label, "2 nhóm", "3 tin", "Không đọc được 1 tin"} {
		if !strings.Contains(s, want) || strings.Contains(s, "100%") || strings.Contains(s, "thành công") {
			t.Fatalf("status lost the omission counts: %s", s)
		}
	}
}

type groupAndCloudAPI struct {
	*cloudPartitionAPI
	v2GroupLookupFunc
}

func TestV2ConversationFiltersUnknownGroupsButRequestsDirectAndCloud(t *testing.T) {
	_, store, api, mgr, _ := openTestTransferSetup(t, "10001")
	mgr.api = &groupAndCloudAPI{&cloudPartitionAPI{api}, func(_ context.Context, ids []string) (map[string]model.ID, error) {
		return map[string]model.ID{"current": "555"}, nil
	}}
	mobile := newRealMobileSyncV2Peer(t)
	api.onResolveGIDs = func(ids []string) (map[string]model.ID, error) {
		return map[string]model.ID{"user-global-cloud": "9990001"}, nil
	}
	var requests int
	api.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		requests++
		sid, ik, ek, req := assertValidSyncV2Request(t, payload)
		var blob []byte
		kind := req["type"].(string)
		switch kind {
		case "conversation":
			blob = mobile.sealMetadataConvChunk(t, ik, ek, syncwire.Sync2ConversationChunk{Platform: syncwire.Sync2PlatformMobile, Conversations: []syncwire.Sync2Conversation{
				{ConvID: "current", ConvType: syncwire.Sync2ConvTypeGroup, LastTS: 1002},
				{ConvID: "lost", ConvType: syncwire.Sync2ConvTypeGroup, LastTS: 1002},
				{ConvID: "222", ConvType: syncwire.Sync2ConvTypeOneOne, LastTS: 1002},
			}})
		case "message":
			var got []string
			for _, q := range req["queries"].([]map[string]any) {
				got = append(got, q["partition"].(string))
			}
			slices.Sort(got)
			if !slices.Equal(got, []string{"group/current", "oneone/222", "oneone/user-global-cloud"}) {
				t.Fatalf("wrong V2 message request %v", got)
			}
			blob = mobile.sealMetadataMsgChunk(t, ik, ek, syncwire.Sync2MessageChunk{Platform: syncwire.Sync2PlatformMobile, Partitions: []syncwire.Sync2Partition{
				{ID: "group/current", Messages: []syncwire.Sync2Message{{SenderID: "222", Timestamp: 1002, MsgType: syncwire.Sync2MsgTypeText, ClientID: 31, GlobalID: "8", Content: "test"}}},
				{ID: "oneone/222", Messages: []syncwire.Sync2Message{{SenderID: "222", Timestamp: 1002, MsgType: syncwire.Sync2MsgTypeText, ClientID: 32, GlobalID: "9", Content: "test"}}},
				{ID: "oneone/user-global-cloud", Messages: []syncwire.Sync2Message{{SenderID: "10001", Timestamp: 1002, MsgType: syncwire.Sync2MsgTypeText, ClientID: 33, GlobalID: "10", Content: "test"}}},
			}})
		default:
			t.Fatalf("unexpected phase %v", kind)
		}
		u := "https://cdn.zalo.me/v2-" + kind + ".bin"
		api.chunks[u] = blob
		desc := TransferChunkDescriptor{SessionID: sid, ChunkIndex: 0, TotalChunks: 1, IsLast: true, URL: u, BatchType: "2", Checksum: sha256HexBytes(blob)}
		b, _ := json.Marshal(map[string]any{"syncId": sid, "chunks": []TransferChunkDescriptor{desc}})
		return b, nil
	}
	s, err := mgr.RunPhoneTransfer(t.Context(), PhoneTransferOptions{Mode: ModePhoneTransferV2, SkipConfirmWait: true})
	if err != nil || requests != 2 || s.State != TransferCompleted || !s.ImportedCommitted || !s.AckSent || s.ImportedMessages != 3 || s.V2.UnmappedGroups != 1 || s.V2.UnmappedRows != 0 || !s.incompleteHistory() {
		t.Fatalf("two-phase result: requests=%d state=%v saved=%d omissions=%v err=%v", requests, s.State, s.ImportedMessages, s.V2, err)
	}
	var cp TransferCheckpoint
	if err := store.ReadTransferCheckpoint(transferStatePrefKey, &cp); err != nil || cp.V2 != s.V2 || !savedPhoneResultFrom(cp).snapshot.incompleteHistory() {
		t.Fatalf("two-phase checkpoint lost omissions: %v", err)
	}
}

func TestV2ConversationRefreshesStaleGroupDirectoryOnce(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cached   bool
		parts    []string
		want     []string
		requests int
	}{
		{"new group", true, []string{"group/new", "oneone/docs"}, []string{"group/new", "oneone/docs"}, 1},
		{"known group", true, []string{"group/old"}, []string{"group/old"}, 0},
		{"no cache", false, []string{"group/unknown", "oneone/docs"}, []string{"oneone/docs"}, 1},
		{"not a group", true, []string{"oneone/docs"}, []string{"oneone/docs"}, 0},
		{"missing", true, []string{"group/missing", "oneone/docs"}, []string{"oneone/docs"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			c := newSyncP2Client(t, "100", "888", func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Path != "/api/group/getlg/v4" {
					t.Fatal("wrong endpoint")
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridInfoMap":{"333":{"groupId":"333","globalId":"new"}}}}`), nil
			})
			api := NewZaloTransferAPI(c)
			if tc.cached {
				api.identityCache.rememberGroups(map[string]model.ID{"old": "222"})
			}
			got, miss, err := knownV2Groups(t.Context(), api, tc.parts, func(context.Context, time.Duration) error { return nil })
			if err != nil || calls != tc.requests || !slices.Equal(got, tc.want) || miss != len(tc.parts)-len(tc.want) {
				t.Fatalf("got %v, omitted %d, calls %d, err %v", got, miss, calls, err)
			}
		})
	}
}

func TestV2DirectoryRetryPreservesNewerSnapshot(t *testing.T) {
	var api *zaloTransferAPI
	c := newSyncP2Client(t, "100", "888", func(r *http.Request) (*http.Response, error) {
		// The normal group load finished while the transfer request was in flight.
		api.identityCache.rememberGroups(map[string]model.ID{"fresh": "777"})
		return syncP2JSONResp(r, 200, `{"error_code":0,"data":{"gridInfoMap":{"333":{"groupId":"333","globalId":"old"}}}}`), nil
	})
	api = NewZaloTransferAPI(c)
	got, err := api.ResolveGlobalGroupIDs(t.Context(), []string{"old", "fresh"})
	if err != nil || len(got) != 1 || got["fresh"] != "777" {
		t.Fatalf("late response overwrote the new directory: %v %v", got, err)
	}
}
