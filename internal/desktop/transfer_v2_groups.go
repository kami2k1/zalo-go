package desktop

import (
	"context"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/syncwire"
)

// Counts only. No thread names, mobile IDs or message content belong in a
// diagnostic, a terminal display record or an intermediate checkpoint.
type transferV2Progress struct {
	UnmappedGroups int `json:"unmappedGroups,omitempty"`
	UnmappedRows   int `json:"unmappedRows,omitempty"`
	Temporary      int `json:"temporary,omitempty"`
	Protected      int `json:"protected,omitempty"`
	Invalid        int `json:"invalid,omitempty"`
	Deleted        int `json:"deleted,omitempty"`
}

func (p *transferV2Progress) addImport(r TransferImportReport) {
	p.Temporary += r.SkippedTTL
	p.Protected += r.SkippedE2EE
	p.Invalid += r.SkippedInvalid
	p.Deleted += r.SkippedDeleted
}

func (p transferV2Progress) partial() bool {
	return p.UnmappedGroups > 0 || p.UnmappedRows > 0 || p.Invalid > 0
}

const partialV2Label = "Đồng bộ chưa đầy đủ"

func incompletePhoneHistory(mode TransferMode, v1 transferV1Progress, v2 transferV2Progress) bool {
	return mode == ModePhoneTransferV2 && v2.partial() || mode == ModePhoneTransferV1 && v1.Rejected > 0
}

func (s TransferSnapshot) incompleteHistory() bool {
	return s.State == TransferCompleted && incompletePhoneHistory(s.Mode, s.V1, s.V2)
}

type syncV2GroupResolver interface {
	ResolveGlobalGroupIDs(context.Context, []string) (map[string]model.ID, error)
}

func awaitGroupDirectory(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// The PC conversation runner rechecks only missing group keys after the
// directory is populated. Two consecutive attempts with no progress end the
// lookup. Never try to turn a group key into a user ID.
func knownV2Groups(ctx context.Context, resolver syncV2GroupResolver, parts []string, wait func(context.Context, time.Duration) error) ([]string, int, error) {
	seen := map[string]bool{}
	var pending []string
	for _, part := range parts {
		raw, group := ParseSync2PartitionID(part)
		if group && !seen[raw] {
			seen[raw] = true
			pending = append(pending, raw)
		}
	}
	if len(pending) == 0 {
		return parts, 0, nil
	}
	known := map[string]bool{}
	stalled := 0
	fresh, canRefresh := resolver.(interface {
		groupDirectoryRevision() uint64
		resolveGroupsSince(context.Context, []string, uint64) (map[string]model.ID, error)
	})
	var initialRevision uint64
	if canRefresh {
		initialRevision = fresh.groupDirectoryRevision()
	}
	for attempt, delay := range []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second} {
		if len(pending) == 0 || stalled >= 2 {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if delay > 0 {
			if err := wait(ctx, delay); err != nil {
				return nil, 0, err
			}
		}
		// The app has a ten-minute cache and no continuously updated group
		// index. On the first miss, allow one refresh only if this run has
		// not already loaded the directory. Later retries use the shared cache.
		var mapped map[string]model.ID
		var err error
		if canRefresh && attempt == 1 && initialRevision != 0 {
			mapped, err = fresh.resolveGroupsSince(ctx, pending, initialRevision)
		} else {
			mapped, err = resolver.ResolveGlobalGroupIDs(ctx, pending)
		}
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if err != nil {
			if attempt == 0 {
				return nil, 0, &TransferError{Code: TransferErrNetwork, Message: "resolve group partitions failed", Err: err}
			}
			// The initial directory was complete. A failed optional lookup
			// cannot invalidate its matches or authorize a partial mapping.
			stalled++
			continue
		}
		next := make([]string, 0, len(pending))
		for _, raw := range pending {
			if validID(mapped[raw]) {
				known[raw] = true
			} else {
				next = append(next, raw)
			}
		}
		if attempt > 0 && len(next) == len(pending) {
			stalled++
		} else {
			stalled = 0
		}
		pending = next
	}
	if len(pending) == 0 {
		return parts, 0, nil
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		raw, group := ParseSync2PartitionID(part)
		if !group || known[raw] {
			out = append(out, part)
		}
	}
	return out, len(pending), nil
}

// A direct message request may skip the conversation phase. Check every
// supplied group partition again using exactly the namespace of its resolver.
// Older offline fixtures without a group resolver use numeric desktop keys.
func filterV2MessageGroups(chunk syncwire.Sync2MessageChunk, ids map[string]model.ID, authoritative bool) (syncwire.Sync2MessageChunk, int) {
	var out []syncwire.Sync2Partition
	skipped := 0
	for i, p := range chunk.Partitions {
		raw, group := ParseSync2PartitionID(p.ID)
		if group && !validID(ids["group/"+raw]) && (authoritative || !validID(model.ID(raw))) {
			if out == nil {
				out = make([]syncwire.Sync2Partition, 0, len(chunk.Partitions))
				out = append(out, chunk.Partitions[:i]...)
			}
			skipped += len(p.Messages)
			continue
		}
		if out != nil {
			out = append(out, p)
		}
	}
	if out != nil {
		chunk.Partitions = out
	}
	return chunk, skipped
}
