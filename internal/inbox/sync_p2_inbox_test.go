package inbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

func waitStoreCondition(t *testing.T, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !check() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !check() {
		t.Fatal("timed out waiting for store condition")
	}
}

func TestBackfillInsertsOlderAndEqualTimestampsWithoutDropping(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	sink := &statusRecordingSink{}
	s.SetSink(sink)

	// Live head message arrives first at ts=200.
	s.Add(message("1", "m200-live", "newest-live", 200))
	// Older and equal-timestamp backfill messages must NEVER be dropped.
	s.Backfill(message("1", "m100-old", "oldest-backfill", 100))
	s.Backfill(message("1", "m150-mid", "middle-backfill", 150))
	s.Backfill(message("1", "m200-tie", "tie-backfill", 200))
	// Duplicate backfill by MsgID must still be deduplicated.
	s.Backfill(message("1", "m150-mid", "middle-backfill-dup", 150))

	rows, order, _ := s.Snapshot(nil, nil)
	if len(rows) != 1 || order[0] != 0 {
		t.Fatalf("unexpected rows=%+v order=%v", rows, order)
	}
	if rows[0].Preview != "newest-live" || rows[0].At != 200 || rows[0].LastID != "m200-live" {
		t.Fatalf("backfill overwrote live head: %+v", rows[0])
	}
	if rows[0].Unread != 1 || s.Stats().Unread != 1 {
		t.Fatalf("backfill inflated unread: row=%d total=%d", rows[0].Unread, s.Stats().Unread)
	}

	page, _, err := s.Page(0, -1, 10)
	if err != nil {
		t.Fatalf("page error: %v", err)
	}
	gotIDs := make([]string, len(page))
	for i, m := range page {
		gotIDs[i] = m.ID
	}
	wantIDs := []string{"m200-live", "m200-tie", "m150-mid", "m100-old"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("backfill page order = %v, want %v", gotIDs, wantIDs)
	}

	persistedIDs := make([]string, len(sink.puts))
	for i, m := range sink.puts {
		persistedIDs[i] = m.ID
	}
	for _, want := range wantIDs {
		if !slices.Contains(persistedIDs, want) {
			t.Fatalf("sink missed backfilled message %q: got %v", want, persistedIDs)
		}
	}
	if len(persistedIDs) != len(wantIDs) {
		t.Fatalf("expected %d unique sink puts, got %d (%v)", len(wantIDs), len(persistedIDs), persistedIDs)
	}
}

func TestEchoWithOlderTimestampSupersedesOnlyEcho(t *testing.T) {
	s := NewPrivate()
	defer s.Close()
	sink := &statusRecordingSink{}
	s.SetSink(sink)

	// 1. Live head message at ts=200.
	s.Add(message("1", "m200-head", "live-head", 200))

	// 2. Optimistic local echo with minor clock skew (ts=150 < 200) hits olderInsert.
	echoMsg := message("1", "m150-echo", "echo-pending", 150)
	echoMsg.IsSelf = true
	s.Echo(echoMsg)

	// 3. Even older backfill (ts=100) re-chains m150-echo and m200-head, testing moved echo tracking.
	s.Backfill(message("1", "m100-old", "older-backfill", 100))

	// 4. Server confirms m150-echo: must supersede ONLY the echo, keeping m200-head intact!
	confirmed := message("1", "m150-echo", "echo-confirmed", 210)
	confirmed.IsSelf = true
	s.Add(confirmed)

	page, _, err := s.Page(0, -1, 10)
	if err != nil {
		t.Fatalf("page error: %v", err)
	}
	gotIDs := make([]string, len(page))
	byID := map[string]Message{}
	for i, m := range page {
		gotIDs[i] = m.ID
		byID[m.ID] = m
	}
	wantIDs := []string{"m150-echo", "m200-head", "m100-old"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("page after older echo confirmation = %v, want %v (full=%+v)", gotIDs, wantIDs, page)
	}
	if byID["m200-head"].Text != "live-head" {
		t.Fatalf("live head message corrupted: %+v", byID["m200-head"])
	}
	if byID["m150-echo"].Text != "echo-confirmed" || byID["m150-echo"].Transient {
		t.Fatalf("confirmed echo did not replace transient echo cleanly: %+v", byID["m150-echo"])
	}
}

func newInboxTestClient(t *testing.T, selfID, sendToMeID model.ID) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:    1,
		SelfID:     selfID,
		Send2MeID:  sendToMeID,
		DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==",
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile:    path,
		HandlerWorkers: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestBindUnifiesCloudOfMeThreadAndFallback(t *testing.T) {
	t.Run("distinct_sendToMeID", func(t *testing.T) {
		c := newInboxTestClient(t, "100", "999")
		s := NewPrivate()
		defer s.Close()
		sink := &statusRecordingSink{}
		s.SetSink(sink)
		unbind := s.Bind(c)
		defer unbind()

		ctx := context.Background()
		// 1. Self message with idTo="0"
		_ = c.Handle.Dispatch(ctx, event.Message{
			IsSelf:  true,
			Message: model.Message{MsgID: "c1", UIDFrom: "100", IDTo: "0", MsgType: model.MsgTypeText, Content: "note 1", TimestampMS: 1000},
		})
		// 2. Self message with idTo=SelfID ("100") as emitted by client_events
		_ = c.Handle.Dispatch(ctx, event.Message{
			IsSelf:  true,
			Message: model.Message{MsgID: "c2", UIDFrom: "100", IDTo: "100", MsgType: model.MsgTypeText, Content: "note 2", TimestampMS: 2000},
		})
		// 3. Message addressed directly to/from SendToMeID ("999")
		_ = c.Handle.Dispatch(ctx, event.Message{
			IsSelf:  false,
			Message: model.Message{MsgID: "c3", UIDFrom: "999", IDTo: "100", MsgType: model.MsgTypeText, Content: "note 3", TimestampMS: 3000},
		})
		// 4. Reaction and Undo using SelfID must still target unified u999
		_ = c.Handle.Dispatch(ctx, event.Reaction{
			IsGroup:  false,
			IsSelf:   true,
			SenderID: "100",
			TargetID: "100",
			MsgID:    "c2",
			Icon:     model.ReactHeart,
		})
		_ = c.Handle.Dispatch(ctx, event.Undo{
			IsGroup:     false,
			IsSelf:      true,
			UIDFrom:     "100",
			IDTo:        "100",
			GlobalMsgID: "c1",
		})
		waitStoreCondition(t, 2*time.Second, func() bool {
			rows, _, _ := s.Snapshot(nil, nil)
			return len(rows) == 1 && rows[0].Received == 3 && rows[0].RecallVersion >= 2
		})

		rows, _, _ := s.Snapshot(nil, nil)
		if len(rows) != 1 || rows[0].ID != "u999" {
			t.Fatalf("expected single unified Cloud of Me thread u999, got %+v", rows)
		}
		page, _, err := s.Page(0, -1, 10)
		if err != nil || len(page) != 3 {
			t.Fatalf("expected 3 messages in unified u999, got %+v err=%v", page, err)
		}
		byID := map[string]Message{}
		for _, m := range page {
			byID[m.ID] = m
		}
		if !byID["c1"].Recalled {
			t.Fatalf("undo on idTo=selfID did not recall c1 in u999: %+v", byID["c1"])
		}
		if byID["c2"].Reaction != ReactionEmoji[model.ReactHeart] {
			t.Fatalf("reaction on targetId=selfID missed c2 in u999: %+v", byID["c2"])
		}
	})

	t.Run("sendToMeID_equals_selfID", func(t *testing.T) {
		c := newInboxTestClient(t, "100", "100")
		s := NewPrivate()
		defer s.Close()
		unbind := s.Bind(c)
		defer unbind()

		_ = c.Handle.Dispatch(context.Background(), event.Message{
			IsSelf:  true,
			Message: model.Message{MsgID: "s1", UIDFrom: "100", IDTo: "0", MsgType: model.MsgTypeText, Content: "self cloud", TimestampMS: 1000},
		})
		waitStoreCondition(t, 2*time.Second, func() bool {
			return s.Stats().Accepted == 1
		})

		rows, _, _ := s.Snapshot(nil, nil)
		if len(rows) != 1 || rows[0].ID != "u100" {
			t.Fatalf("expected fallback unified thread u100, got %+v", rows)
		}
	})
}

func TestBindOfflineWSFramesIngestWithoutUnreadSpam(t *testing.T) {
	c := newInboxTestClient(t, "100", "999")
	s := NewPrivate()
	defer s.Close()
	sink := &statusRecordingSink{}
	s.SetSink(sink)
	unbind := s.Bind(c)
	defer unbind()

	ctx := context.Background()
	for _, tc := range []struct {
		cmd   uint16
		group bool
		id    model.ID
		mid   model.ID
		ts    int64
	}{
		{510, false, "201", "off-510", 1000},
		{710, false, "201", "off-710", 1001},
		{511, true, "g301", "off-511", 1002},
		{711, true, "g301", "off-711", 1003},
		{513, false, "201", "off-513", 1004},
		{514, true, "g301", "off-514", 1005},
		{515, true, "g301", "off-515", 1006},
	} {
		_ = c.Handle.Dispatch(ctx, event.RawFrame{
			Cmd:     tc.cmd,
			Payload: json.RawMessage(`{"msgs":[{"msgId":"` + tc.mid.String() + `"}]}`),
		})
		if tc.group {
			_ = c.Handle.Dispatch(ctx, event.GroupMessage{
				Offline: true,
				GroupID: tc.id,
				Message: model.Message{MsgID: tc.mid, UIDFrom: "88", IDTo: tc.id, MsgType: model.MsgTypeText, Content: "offline", TimestampMS: tc.ts},
			})
		} else {
			_ = c.Handle.Dispatch(ctx, event.Message{
				Offline: true,
				Message: model.Message{MsgID: tc.mid, UIDFrom: tc.id, IDTo: "100", MsgType: model.MsgTypeText, Content: "offline", TimestampMS: tc.ts},
			})
		}
	}

	// Model callbacks on separate workers: the raw 501 callback can run after
	// the typed live message. The preceding raw offline frame is irrelevant.
	_ = c.Handle.Dispatch(ctx, event.Message{
		Message: model.Message{MsgID: "live-501", UIDFrom: "201", IDTo: "100", MsgType: model.MsgTypeText, Content: "live now", TimestampMS: 2000},
	})
	_ = c.Handle.Dispatch(ctx, event.RawFrame{Cmd: 501, Payload: json.RawMessage(`{"msgs":[{"msgId":"live-501"}]}`)})
	waitStoreCondition(t, 2*time.Second, func() bool {
		return s.Stats().Accepted == 8
	})

	if st := s.Stats(); st.Unread != 1 {
		t.Fatalf("expected only 1 live unread (0 from offline 510/511/710/711/513/514/515), got %d", st.Unread)
	}
	if len(sink.puts) != 8 {
		t.Fatalf("expected all 7 offline + 1 live messages persisted to Sink.Put, got %d", len(sink.puts))
	}
}
