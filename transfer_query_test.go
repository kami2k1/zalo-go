package main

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
