package desktop

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestCycle2LegacyGroupBindingRejectsLossyPrefixCollision(t *testing.T) {
	// Older clients could store the same archive key gA for group/A,
	// group/gA and group/ggA. The conversation request could also drop
	// one leading g before the message partition reached the importer.
	for _, other := range []string{"gA", "ggA", "gggA"} {
		t.Run(other, func(t *testing.T) {
			a, _, _, _, _ := openTestTransferSetup(t, "100")
			c := newSyncP2Client(t, "100", "888", func(*http.Request) (*http.Response, error) {
				return nil, errors.New("unexpected lookup with a complete group directory")
			})
			api := NewZaloTransferAPI(c)
			if !api.identityCache.rememberGroups(map[string]model.ID{"A": "333", other: "444", "B": "555"}) {
				t.Fatal("valid directory rejected")
			}
			plans, err := api.legacyPhoneBindings(t.Context(), a, []model.ID{"gA", "gB", "gUnknown"})
			if err != nil || !slices.Equal(plans, []phoneHistoryBinding{{old: "gB", current: "555"}}) {
				t.Fatalf("legacy collision must remain pending, got %v, err %v", plans, err)
			}
			// A newly received typed partition has its complete ID. Neither
			// active group should be hidden from normal V2 imports.
			resolved, err := api.ResolveGlobalGroupIDs(t.Context(), []string{"A", other})
			if err != nil || resolved["A"] != "333" || resolved[other] != "444" {
				t.Fatalf("current V2 identities merged, got %v, err %v", resolved, err)
			}
		})
	}
}

func TestCycle2LegacyUnresolvedGroupsStayPendingInArchive(t *testing.T) {
	a, store, _, _, _ := openTestTransferSetup(t, "100")
	c := newSyncP2Client(t, "100", "888", func(*http.Request) (*http.Response, error) {
		return nil, errors.New("no user lookup is needed when no repair plan exists")
	})
	api := NewZaloTransferAPI(c)
	if !api.identityCache.rememberGroups(map[string]model.ID{"A": "333", "gA": "444", "gB": "555"}) {
		t.Fatal("valid directory rejected")
	}
	var entries []TransferMessageEntry
	// Ambiguous match, shortened-only match, and no match at all.
	for _, thread := range []model.ID{"gA", "gB", "gC"} {
		entries = append(entries, TransferMessageEntry{
			ThreadID: thread,
			Message:  inbox.Message{ThreadID: thread.String(), ID: "1234", UID: "100", At: 1234, Text: "fixture"},
		})
	}
	if _, err := store.ImportTransferBatch(t.Context(), a.owner, entries, nil); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		report, err := a.repairPhoneHistory(t.Context(), api, nil)
		if err != nil || report != (phoneRepairReport{Pending: 3}) {
			t.Fatalf("attempt %d: report=%+v err=%v", attempt, report, err)
		}
	}
	for _, entry := range entries {
		page, err := a.page(t.Context(), entry.ThreadID, inbox.Message{})
		if err != nil || len(page) != 1 || page[0].ThreadID != entry.ThreadID.String() {
			t.Fatalf("pending archive changed: count=%d err=%v", len(page), err)
		}
	}
	for _, id := range []model.ID{"333", "444", "555"} {
		page, err := a.page(t.Context(), id, inbox.Message{})
		if err != nil || len(page) != 0 {
			t.Fatalf("archive moved to an unverified group: count=%d err=%v", len(page), err)
		}
	}
}
