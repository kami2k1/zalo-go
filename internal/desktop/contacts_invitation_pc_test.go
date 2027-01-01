package desktop

import (
	"encoding/json"
	"errors"
	zalo "github.com/kami2k1/zalo-api"
	"testing"
)

func TestContactsPCInvitationPageStatusAndExpiry(t *testing.T) {
	p := newContactCenterPanel()
	first := p.groupInvitePage(false)
	if first.Page != 0 || first.MPage != 1 || first.MCount != 10 || first.InvPerPage != 12 || first.LastGroup != "" {
		t.Fatalf("initial page: %+v", first)
	}
	p.groupInvites = make([]groupInviteEntry, 12)
	p.groupInvsLastID = "g82"
	more := p.groupInvitePage(true)
	if more.Page != 1 || more.LastGroup != "82" {
		t.Fatalf("next page: %+v", more)
	}
	items, moreFlag, last := decodeGroupInvites(json.RawMessage(`{"invitations":[
		{"groupInfo":{"groupId":"7","name":"A","totalMember":15},"inviterInfo":{"id":"31","dName":"An"},"expiredTs":4102444800000,"type":1},
		{"groupInfo":{"groupId":"8"},"inviterInfo":{"id":"32"},"expiredTs":1000000000000,"type":0},
		{"groupInfo":{"groupId":"9"},"inviterInfo":{"id":"33","zaloName":"B"},"expiredTs":4102444800000,"type":0}
	],"hasMore":true}`))
	if !moreFlag || last != "9" || len(items) != 2 || items[0].InviterUID != "31" || items[0].InviterName != "An" || !items[0].PendingReview || items[1].PendingReview || items[1].InviterName != "B" {
		t.Fatalf("items %+v, more=%v last=%s", items, moreFlag, last)
	}
	p.groupInvites = items
	p.joinInvitationError("9", errors.New("network"))
	if p.groupInvites[1].PendingReview || len(p.groupInvites) != 2 {
		t.Fatal("network error removed an invitation")
	}
	p.joinInvitationError("9", &zalo.APIError{ErrorCode: 240})
	if !p.groupInvites[1].PendingReview {
		t.Fatal("240 did not move invitation to pending")
	}
	for _, code := range []int{178, 212, 228} {
		p.groupInvites = []groupInviteEntry{{GroupID: "9"}}
		p.joinInvitationError("9", &zalo.APIError{ErrorCode: code})
		if len(p.groupInvites) != 0 {
			t.Fatalf("stale invitation retained for %d", code)
		}
	}
}
