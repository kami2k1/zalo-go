package desktop

import (
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// WS 590 prepares remote data. Its query limit is independent of the
// reader's local page size and the number of records in a transfer file.
const syncV2All = 1<<31 - 1

func syncV2Plan(q zalo.PhoneSyncQuery, dbType string, partitions []string, now time.Time) ([]map[string]any, int, error) {
	limit, days, priority := q.ConversationLimit, q.ConversationDays, zalo.SyncV2PriorityHigh
	switch dbType {
	case "conversation":
		partitions = []string{""}
	case "message":
		limit, days, priority = q.MessagesPerConversation, q.MessageDays, zalo.SyncV2PriorityLow
		if len(partitions) == 0 {
			partitions = []string{""}
		}
	default:
		return nil, 0, &TransferError{Code: TransferErrPayloadInvalid, Message: "invalid V2 database"}
	}
	// The PC feature gate checks for zero before constructing a range.
	// A legacy cache without query fields uses the full-history defaults.
	if !q.Configured {
		limit, days = -1, -1
	}
	if limit == 0 || days == 0 {
		return nil, 0, &TransferError{Code: TransferErrFeatureDisabled, Message: "server disabled this sync range"}
	}
	if limit < 0 {
		limit = syncV2All
	}
	from := int64(0)
	if days > 0 {
		// PC subtracts the elapsed hours first, then rounds to local midnight.
		// Subtracting calendar days can pick a different date across DST.
		start := now.Add(-time.Duration(days) * 24 * time.Hour)
		from = max(int64(0), time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, now.Location()).UnixMilli())
	}
	if len(partitions) > syncV2MaxPartitionsPerReq {
		return nil, 0, &TransferError{Code: TransferErrSizeLimit, Message: "split V2 message partitions before requesting"}
	}
	queries := make([]map[string]any, 0, len(partitions))
	for _, p := range partitions {
		queries = append(queries, map[string]any{"partition": p, "from": from, "to": syncV2MaxSafeTS, "limit": limit})
	}
	return queries, priority, nil
}
