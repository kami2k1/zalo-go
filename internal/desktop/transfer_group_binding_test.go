package desktop

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/kami2k1/zalo-api/model"
)

func TestLegacyGroupBindingRequiresConsistentDirectory(t *testing.T) {
	for _, tc := range []struct {
		name, list, info string
		wantError        bool
	}{
		{"partial", `{"gridVerMap":{"333":1,"444":1}}`, `{"gridInfoMap":{"333":{"groupId":"333","globalId":"A"}}}`, true},
		{"conflicting detail", `{"gridVerMap":{"333":1}}`, `{"gridInfoMap":{"777":{"groupId":"333","globalId":"A"}}}`, true},
		{"swapped rows", `{"gridVerMap":{"333":1,"444":1}}`, `{"gridInfoMap":{"333":{"groupId":"444","globalId":"B"},"444":{"groupId":"333","globalId":"A"}}}`, true},
		{"duplicate global", `{"gridVerMap":{"333":1,"444":1}}`, `{"gridInfoMap":{"333":{"globalId":"A"},"444":{"globalId":"A"}}}`, true},
		{"two globals for one group", `{"gridVerMap":{"333":1,"444":1}}`, `{"gridInfoMap":{"333":{"globalId":"A"},"g333":{"globalId":"B"}}}`, true},
		{"conflicting index", `{"gridInfoMap":{"777":{"groupId":"333","globalId":"A"}}}`, `{"gridInfoMap":{}}`, true},
		{"prefixed key", `{"gridVerMap":{"g333":1}}`, `{"gridInfoMap":{"g333":{"groupId":"333","globalId":"A"}}}`, false},
		{"bare key only", `{"gridVerMap":{"333":1}}`, `{"gridInfoMap":{"333":{"globalId":"A"}}}`, false},
		{"prefixed body", `{"gridVerMap":{"333":1}}`, `{"gridInfoMap":{"333":{"groupId":"g333","globalId":"A"}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, _, _, _ := openTestTransferSetup(t, "100")
			c := newSyncP2Client(t, "100", "888", func(r *http.Request) (*http.Response, error) {
				data := tc.list
				switch r.URL.Path {
				case "/api/group/getlg/v4":
				case "/api/group/getmg-v2":
					data = tc.info
				default:
					return nil, errors.New("unexpected group binding request")
				}
				return syncP2JSONResp(r, 200, `{"error_code":0,"data":`+data+`}`), nil
			})
			api := NewZaloTransferAPI(c)
			plans, err := api.legacyPhoneBindings(t.Context(), a, []model.ID{"gA"})
			if tc.wantError {
				if err == nil || len(plans) > 0 || api.identityCache.groups != nil {
					t.Errorf("untrusted directory produced %d bindings, cached=%t, err=%v", len(plans), api.identityCache.groups != nil, err)
				}
				return
			}
			if err != nil || len(plans) != 1 || plans[0] != (phoneHistoryBinding{"gA", "333"}) {
				t.Fatalf("valid group lost: %v %v", plans, err)
			}
		})
	}
}

func TestLegacyGroupBindingSkipsHiddenLeftUnknownAndTrimmed(t *testing.T) {
	a, _, _, _, _ := openTestTransferSetup(t, "100")
	if err := a.writeSetting(hiddenKey, hiddenSnapshot{Threads: map[model.ID]bool{"333": true}}); err != nil {
		t.Fatal(err)
	}
	a.SaveMembership("444", true)
	c := newSyncP2Client(t, "100", "888", func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("unexpected call with complete cached directory")
	})
	api := NewZaloTransferAPI(c)
	api.identityCache.rememberGroups(map[string]model.ID{"A": "333", "B": "444", "gC": "555", "D": "666"})
	plans, err := api.legacyPhoneBindings(t.Context(), a, []model.ID{"gA", "gB", "gC", "gD", "gUnknown"})
	if err != nil || len(plans) != 1 || plans[0] != (phoneHistoryBinding{"gD", "666"}) {
		t.Fatalf("expected exactly the eligible group: %v %v", plans, err)
	}
}

func TestGroupTransferIDRejectsNonScalarJSON(t *testing.T) {
	for _, tc := range []struct{ jsonValue, want string }{
		{`{}`, ""}, {`[]`, ""}, {`true`, ""}, {`-123`, ""}, {`1.2`, ""}, {`1e3`, ""}, {`null`, ""},
		{`"gopaque"`, "gopaque"}, {`9007199254740993`, "9007199254740993"},
	} {
		g := model.GroupInfo{Raw: json.RawMessage(`{"globalId":` + tc.jsonValue + `}`)}
		if got := groupTransferID(g); got != tc.want {
			t.Errorf("globalId %s => %q, want %q", tc.jsonValue, got, tc.want)
		}
	}
}
