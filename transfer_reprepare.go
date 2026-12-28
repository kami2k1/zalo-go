package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/event"
)

// Only verified, committed message batches can move a time cursor. Keep
// the newest contiguous interval for each requested conversation. Ambiguous
// ranges and holes are replayed safely through the archive's unique keys.
type syncV2Coverage struct {
	from int64
	// cursor is the inclusive end for the next request. Values below
	// from have no remaining history. Never derive a cursor from arrival time.
	cursor    map[string]int64
	remaining map[string]int
	moved     bool
}

func newSyncV2Coverage(parts []string) *syncV2Coverage {
	c := &syncV2Coverage{cursor: make(map[string]int64, len(parts)), remaining: make(map[string]int, len(parts))}
	for _, p := range parts {
		c.cursor[p] = syncV2MaxSafeTS
	}
	return c
}

func (c *syncV2Coverage) record(scopes []event.SyncV2Scope) {
	if c == nil {
		return
	}
	for _, s := range scopes {
		end, ok := c.cursor[s.Partition]
		if !ok || end < c.from || s.Partition == "" || s.From < 0 || s.To < 0 || s.From > end {
			continue
		}
		// The worker treats a zero upper bound as MAX_SAFE_INTEGER.
		// On an out-of-order gap we retain the earlier cursor and
		// re-request the overlap rather than skipping unseen items.
		if s.To != 0 && s.To < end {
			continue
		}
		c.cursor[s.Partition] = s.From - 1
		c.moved = true
	}
}

// Apply the original query's per-conversation limit across retries. Only
// count actual messages in the newly covered range, never unrelated data.
func (c *syncV2Coverage) commit(scopes []event.SyncV2Scope, counts map[string]int) {
	for _, sc := range scopes {
		before, ok := c.cursor[sc.Partition]
		if !ok {
			continue
		}
		c.record([]event.SyncV2Scope{sc})
		if c.cursor[sc.Partition] == before {
			continue
		}
		left, limited := c.remaining[sc.Partition]
		if !limited {
			continue
		}
		left -= counts[sc.Partition]
		c.remaining[sc.Partition] = left
		if left <= 0 {
			c.cursor[sc.Partition] = c.from - 1
		}
		delete(counts, sc.Partition)
	}
}

type syncV2Work struct {
	kind   string
	parts  []string
	round  int
	upper  map[string]int64
	limits map[string]int
}

func (w syncV2Work) coverage() *syncV2Coverage {
	c := newSyncV2Coverage(w.parts)
	for _, p := range w.parts {
		if to, ok := w.upper[p]; ok {
			c.cursor[p] = to
		}
		if limit, ok := w.limits[p]; ok {
			c.remaining[p] = limit
		}
	}
	return c
}

func (w syncV2Work) retryMissing(c *syncV2Coverage, rounds int, err error) (syncV2Work, bool) {
	if w.kind != "message" || len(w.parts) < 2 || w.round >= min(rounds, 3) || classifyTransferErr(err) != TransferErrReceiveTimeout {
		return syncV2Work{}, false
	}
	next := syncV2Work{kind: w.kind, round: w.round + 1, upper: make(map[string]int64), limits: c.remaining}
	for _, p := range w.parts {
		if end, ok := c.cursor[p]; ok && end >= c.from {
			next.parts = append(next.parts, p)
			next.upper[p] = end
		}
	}
	return next, len(next.parts) > 0
}

// shared-worker.useSession falls back to one conversation at a time when
// a re-prepared session times out. Only do this after actual progress. A
// silent phone must not result in dozens of empty requests.
func (w syncV2Work) splitRemaining(c *syncV2Coverage, err error) []syncV2Work {
	if w.round == 0 || w.kind != "message" || len(w.parts) < 2 || !c.moved || classifyTransferErr(err) != TransferErrReceiveTimeout {
		return nil
	}
	var work []syncV2Work
	for _, p := range w.parts {
		if end, ok := c.cursor[p]; ok && end >= c.from {
			work = append(work, syncV2Work{kind: "message", round: w.round, parts: []string{p}, upper: map[string]int64{p: end}, limits: c.remaining})
		}
	}
	return work
}

func syncV2MessageWork(parts []string) []syncV2Work {
	var out []syncV2Work
	for batch := range slices.Chunk(parts, syncV2MaxPartitionsPerReq) {
		out = append(out, syncV2Work{kind: "message", parts: batch})
	}
	return out
}

// ensureSyncV2SendToMePartition keeps the account's Cloud of Me conversation
// in the message phase even when the mobile conversation metadata omits it.
// The PC client treats SendToMe as a normal one-to-one partition for transfer,
// while the UI gives it a dedicated Cloud of Me presentation.
func (m *PhoneTransferManager) ensureSyncV2SendToMePartition(parts []string) []string {
	if m == nil {
		return parts
	}
	m.mu.Lock()
	sendToMe := strings.TrimSpace(m.sendToMeID.String())
	m.mu.Unlock()
	if sendToMe == "" || sendToMe == "0" {
		return parts
	}
	want := "oneone/" + strings.TrimPrefix(sendToMe, "u")
	wantID := strings.TrimPrefix(sendToMe, "u")
	for _, part := range parts {
		got := strings.TrimSpace(part)
		if got == want {
			return parts
		}
		if strings.HasPrefix(got, "oneone/") && strings.TrimPrefix(strings.TrimPrefix(got, "oneone/"), "u") == wantID {
			return parts
		}
	}
	return append(parts, want)
}

func (m *PhoneTransferManager) nextSyncV2Session(ctx context.Context, index int) (string, error) {
	if _, err := m.rotateSync2EphemeralKey(ctx); err != nil {
		return "", err
	}
	sid := generateSync2SessionID()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.workerCancellationLocked(ctx); err != nil {
		return "", err
	}
	m.sessionID = sid
	m.previousChunks += len(m.seenChunks)
	m.seenChunks = make(map[int]string)
	// Neither queued errors nor stale mobile confirmations carry over to
	// the next WS 590, even when retrying the same partition.
	m.confirmCh = make(chan int, 16)
	m.batchCh = make(chan TransferChunkDescriptor, 512)
	m.batchErrCh = make(chan error, 8)
	m.mobileStatus, m.mobileIdle, m.lastWakeAt = 0, false, time.Time{}
	m.resetTransferSignalsLocked()
	m.totalChunks = 0
	m.sync2USSIdx = index
	m.sync2DBType = "message"
	return sid, nil
}

func (m *PhoneTransferManager) runSyncV2Requests(ctx context.Context, opts PhoneTransferOptions, sid, dbType string) (string, error) {
	todo := []syncV2Work{{kind: dbType}}
	if dbType == "message" && len(opts.SyncV2Partitions) > 0 {
		todo = syncV2MessageWork(opts.SyncV2Partitions)
	}
	rounds := m.phonePolicy().V2RePrepareMaxRounds
	firstMessage := true
	for index := 0; len(todo) > 0; index++ {
		if err := ctx.Err(); err != nil {
			return sid, err
		}
		work := todo[0]
		todo = todo[1:]
		if index > 0 {
			next, err := m.nextSyncV2Session(ctx, index)
			if err != nil {
				return sid, err
			}
			sid = next
		}
		m.mu.Lock()
		m.sync2RetryRound, m.sync2RetryPartitions = work.round, 0
		if work.round > 0 {
			m.sync2RetryPartitions = len(work.parts)
			m.traceLocked(fmt.Sprintf("re_prepare · round=%d · missing=%d", work.round, len(work.parts)), "")
		}
		m.mu.Unlock()
		m.transition(TransferRequesting)
		coverage := work.coverage()
		// The conversation and message managers each consume the login
		// hint once. A retry always has a fresh key and no login hint.
		tempKey := ""
		if index == 0 || (work.kind == "message" && firstMessage) {
			tempKey = opts.TempKey
		}
		if work.kind == "message" {
			firstMessage = false
		}
		var chunks []TransferChunkDescriptor
		if index == 0 && len(opts.InitialChunks) > 0 {
			chunks = slices.Clone(opts.InitialChunks)
		} else {
			var resolved string
			var err error
			chunks, resolved, err = m.requestSyncV2Session(ctx, sid, work.kind, work.parts, tempKey, index, coverage)
			if err != nil {
				return sid, err
			}
			if resolved != "" && resolved != sid {
				sid = resolved
				m.mu.Lock()
				m.sessionID = sid
				m.mu.Unlock()
			}
		}
		if index == 0 && !opts.SkipConfirmWait && len(chunks) == 0 {
			m.transition(TransferWaitingConfirm)
			if err := m.waitForMobileConfirm(ctx); err != nil {
				return sid, err
			}
		}
		dir := m.sessionStagingDir(sid)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return sid, &TransferError{Code: TransferErrImportRollback, Message: "create staging dir failed", Err: err}
		}
		parts, err := m.receiveVerifyDecryptImportV2(ctx, sid, dir, chunks, work.kind, work.kind == "message" && len(todo) == 0, coverage)
		m.cleanupSessionStaging(sid)
		if err != nil {
			if ctx.Err() != nil {
				return sid, err
			}
			var followUp []syncV2Work
			if retry, ok := work.retryMissing(coverage, rounds, err); ok {
				followUp = []syncV2Work{retry}
			} else {
				followUp = work.splitRemaining(coverage, err)
			}
			if len(followUp) == 0 {
				return sid, err
			}
			// The timed-out session is not a successful import. Do not
			// create another session until its error disposal is confirmed.
			if closeErr := m.closeV2ForNext(ctx, sid, SyncDisposeError, "retry"); closeErr != nil {
				return sid, closeErr
			}
			todo = append(followUp, todo...)
			continue
		}
		if work.kind == "conversation" {
			parts = m.ensureSyncV2SendToMePartition(parts)
			todo = syncV2MessageWork(parts)
		}
		if len(todo) > 0 {
			if err := m.closeIntermediateSession(ctx, sid); err != nil {
				return sid, err
			}
		}
	}
	m.mu.Lock()
	m.importedCommitted = true
	m.mu.Unlock()
	return sid, nil
}
