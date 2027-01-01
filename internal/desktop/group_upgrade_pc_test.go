package desktop

import (
	"errors"
	"fmt"
	"slices"
	"testing"
)

func TestCommunityUpgradeChecksOwnerQuotaAndVerification(t *testing.T) {
	const info = "/api/group/getgi/v2"
	const quota = "/api/group/quota/community"
	const verification = "/api/social/profile/verification/status"
	const upgrade = "/api/group/upgrade/community"
	for _, mode := range []string{"verified", "unverified", "status absent", "pending", "other status", "quota denied", "quota absent", "already community", "not owner"} {
		t.Run(mode, func(t *testing.T) {
			testSocialState(t)
			var ops []string
			c, _, _ := newGroupAdminMockClient(t, "100", func(req recordedRequest) (int, string) {
				ops = append(ops, req.Path)
				switch req.Path {
				case info:
					kind, owner := 1, "100"
					if mode == "already community" {
						kind = 2
					}
					if mode == "not owner" {
						owner = "200"
					}
					return 200, fmt.Sprintf(`{"error_code":0,"data":{"groupId":"11","type":%d,"creatorId":"%s","totalMember":3,"memberIds":["100","200","300"]}}`, kind, owner)
				case quota:
					if mode == "quota denied" {
						return 200, `{"error_code":0,"data":{"canUpgr":false,"quota":5,"used":1,"content":{"error_message_localize":"Không đủ điều kiện"}}}`
					}
					if mode == "quota absent" {
						return 200, `{"error_code":0,"data":{"quota":5,"used":1}}`
					}
					return 200, `{"error_code":0,"data":{"canUpgr":true}}`
				case verification:
					if req.Method != "GET" || len(req.Params) != 0 {
						t.Errorf("unexpected verification params: %v", req.Params)
					}
					if mode == "status absent" {
						return 200, `{"error_code":0,"data":{}}`
					}
					status := 1
					switch mode {
					case "unverified":
						status = -5
					case "pending":
						status = -3
					case "other status":
						status = 2
					}
					return 200, fmt.Sprintf(`{"error_code":0,"data":{"status":%d}}`, status)
				case upgrade:
					return 200, `{"error_code":0,"data":{"type":2}}`
				default:
					t.Errorf("unrelated request: %s", req.Path)
				}
				return 200, `{"error_code":0,"data":{}}`
			})
			_, err := upgradeGroupToCommunity(t.Context(), c, "11")
			want := []string{info, quota, verification}
			wantErr := errCommunityUpgradeBlocked
			switch mode {
			case "verified":
				want = append(want, upgrade)
				wantErr = nil
			case "quota denied", "quota absent":
				want = []string{info, quota}
			case "already community":
				want = []string{info}
				wantErr = errCommunityAlready
			case "not owner":
				want = []string{info}
				wantErr = errGroupOwnerRequired
			}
			if !slices.Equal(ops, want) || !errors.Is(err, wantErr) {
				t.Fatalf("requests=%v err=%v want=%v err=%v", ops, err, want, wantErr)
			}
		})
	}
}
