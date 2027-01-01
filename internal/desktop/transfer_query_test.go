package desktop

import (
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

func TestSyncV2RemotePreparationPlan(t *testing.T) {
	now := time.Date(2026, 12, 19, 14, 32, 0, 0, time.FixedZone("local", 7*3600))
	p := zalo.PhoneSyncQuery{Configured: true, ConversationLimit: 500, ConversationDays: 14, MessagesPerConversation: 5680, MessageDays: 7}
	c, priority, err := syncV2Plan(p, "conversation", nil, now)
	if err != nil || priority != zalo.SyncV2PriorityHigh || len(c) != 1 || c[0]["limit"] != 500 || c[0]["from"] != time.Date(2026, 12, 5, 0, 0, 0, 0, now.Location()).UnixMilli() {
		t.Fatalf("conversation range %+v %v", c, err)
	}
	q, priority, err := syncV2Plan(p, "message", []string{"oneone/100", "group/23"}, now)
	if err != nil || priority != zalo.SyncV2PriorityLow || len(q) != 2 || q[1]["limit"] != 5680 || q[1]["partition"] != "group/23" || q[0]["from"] != time.Date(2026, 12, 12, 0, 0, 0, 0, now.Location()).UnixMilli() {
		t.Fatalf("message range %+v %v", q, err)
	}
	p.MessagesPerConversation = 0
	if _, _, err := syncV2Plan(p, "message", nil, now); classifyTransferErr(err) != TransferErrFeatureDisabled {
		t.Fatal("disabled stage requested unbounded history")
	}
}

func TestSyncV2ZeroDaysNeverExpandsToFullHistory(t *testing.T) {
	now := time.Date(2026, 1, 9, 12, 0, 0, 0, time.UTC)
	for _, db := range []string{"conversation", "message"} {
		t.Run(db, func(t *testing.T) {
			p := zalo.PhoneSyncQuery{Configured: true, ConversationLimit: -1, MessagesPerConversation: -1}
			if queries, _, err := syncV2Plan(p, db, nil, now); classifyTransferErr(err) != TransferErrFeatureDisabled || len(queries) != 0 {
				t.Fatalf("explicit zero produced a remote query for %s: %+v %v", db, queries, err)
			}
			for _, policy := range []zalo.PhoneSyncQuery{{}, {Configured: true, ConversationLimit: -1, MessagesPerConversation: -1, ConversationDays: -1, MessageDays: -1}} {
				items, _, err := syncV2Plan(policy, db, nil, now)
				if err != nil || len(items) != 1 || items[0]["from"] != int64(0) || items[0]["limit"] != syncV2All {
					t.Fatalf("missing config or -1 must retain defaults: %+v %v", items, err)
				}
			}
		})
	}
}

func TestSyncV2WindowUsesElapsedDaysAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("system time zone data unavailable")
	}
	now := time.Date(2026, 3, 9, 0, 30, 0, 0, loc)
	q := zalo.PhoneSyncQuery{Configured: true, ConversationLimit: 100, ConversationDays: 1}
	items, _, err := syncV2Plan(q, "conversation", nil, now)
	if err != nil || len(items) != 1 || items[0]["from"] != time.Date(2026, 3, 7, 0, 0, 0, 0, loc).UnixMilli() {
		t.Fatalf("wrong lower bound after spring transition: %+v %v", items, err)
	}
}
