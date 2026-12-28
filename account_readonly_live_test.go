package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// This probe is opt-in. It uses the application's own saved session in place,
// never requests a login or a socket, and allows only named read-only calls.
// Responses, credentials and identifiers must never appear in test output.
type accountReadTransport struct{ next http.RoundTripper }

func (p accountReadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet && req.URL.Scheme == "https" {
		switch req.URL.Path {
		case "/api/cm/getrecentv2", "/api/social/profile/me-v2", "/api/group/getlg/v4", "/api/preloadconvers/get-last-msgs", "/api/preloadconvers/get-last-seen", "/api/message/sticker/suggest/keywords", "/api/message/sticker/suggest/stickers":
			return p.next.RoundTrip(req)
		}
	}
	return nil, errors.New("call outside the read-only probe")
}

func TestLiveSavedAccountReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" {
		t.Skip("opt-in read-only saved account probe")
	}
	cfg, err := clientConfig(true)
	if err != nil {
		t.Fatal("cannot locate app session")
	}
	before, err := os.Stat(cfg.SessionFile)
	if err != nil {
		t.Fatal("no saved session")
	}
	defer func() {
		after, e := os.Stat(cfg.SessionFile)
		if e != nil || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
			t.Error("saved session changed during probe")
		}
	}()
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Transport: accountReadTransport{tr}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("cannot use saved application session")
	}
	defer c.Close()
	if c.SelfID().IsEmpty() {
		t.Fatal("no signed-in account")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	check := func(operation string, err error) {
		t.Helper()
		if err != nil {
			f := classifyAuthError(err)
			t.Fatalf("%s failed category=%s service=%d code=%d", operation, f.Kind, f.ServiceCode, f.ErrorCode)
		}
	}
	me, err := c.Profile.GetMe(ctx)
	check("profile", err)
	if me == nil || me.UID.IsEmpty() || me.UID != c.SelfID() {
		t.Fatal("server account could not be verified")
	}
	t.Log("profile matches the saved account")
	raw, err := c.Group.ListV4(ctx)
	check("getlg/v4", err)
	groups, ok := directory(raw)
	if !ok {
		t.Error("unsupported directory response")
	}
	t.Logf("group directory rows=%d", len(groups))
	a := openReadProbeArchive(t, c, cfg)
	var pending offlineWork
	if a.readSetting(offlineWorkKey, &pending) != nil {
		t.Fatal("cannot inspect offline resume counts")
	}
	s := inbox.NewPrivate()
	defer s.Close()
	cursors := preloadLastMsgCursors(ctx, s, a)
	dms := 0
	for k := range cursors.wire {
		if strings.HasSuffix(k, "_0") {
			dms++
		}
	}
	t.Logf("saved preview cursors=%d direct=%d pending_groups=%d pending_queues=%d", len(cursors.wire), dms, len(pending.Groups), len(pending.Queues))
	data, err := c.Conv.GetLastMsgs(ctx, cursors.wire)
	check("get-last-msgs", err)
	var page struct {
		AllMsgs, GroupMsgs, Msgs, PageMsgs, Messages, EEMsgs, ClearUnreads []json.RawMessage
	}
	if json.Unmarshal(decodeObject(data), &page) != nil {
		t.Fatal("unreadable preview shape")
	}
	t.Logf("preview arrays allMsgs=%d groupMsgs=%d msgs=%d pageMsgs=%d messages=%d eeMsgs=%d clearUnreads=%d", len(page.AllMsgs), len(page.GroupMsgs), len(page.Msgs), len(page.PageMsgs), len(page.Messages), len(page.EEMsgs), len(page.ClearUnreads))
	batch := applyPreviewsSnapshot(data, c.SelfID(), cloudOfMeUID(c), s, cursors)
	if !batch.valid {
		t.Fatal("unsupported preview response")
	}
	rows, order, _ := s.Snapshot(nil, nil)
	t.Logf("get-last-msgs received=%d added=%d conversations=%d groups=%d", batch.received, batch.added, len(order), len(batch.groups))
	ids := make([]model.ID, 0, 50)
	for _, i := range order {
		r := rows[i]
		if r.Left || r.IsOA || r.Blocked || r.IsE2EE || r.LastE2EE || isCloudOfMeThread(c, r.ID) {
			continue
		}
		ids = append(ids, r.ID)
		if len(ids) >= 50 {
			break
		}
	}
	if len(ids) > 0 {
		gs, us := []string{}, []string{}
		requested := make(map[model.ID]bool)
		for _, id := range ids {
			requested[id] = true
			if strings.HasPrefix(id.String(), "u") {
				us = append(us, strings.TrimPrefix(id.String(), "u"))
			} else {
				gs = append(gs, id.String())
			}
		}
		marks, err := c.Conv.GetLastSeen(ctx, map[string]any{"group": gs, "oneone": us})
		check("get-last-seen", err)
		var reply struct{ ClearUnreadInfo, LastSeen, LastDeliver, GroupSeens, Seens []object }
		if json.Unmarshal(decodeObject(marks), &reply) != nil {
			t.Fatal("unreadable seen shape")
		}
		seen, err := decodeUnreadLastSeen(marks)
		check("seen cursor decode", err)
		valid, withCursor, withGroup := 0, 0, 0
		for _, row := range reply.ClearUnreadInfo {
			if validID(model.ID(field(row, "lastMsgId"))) {
				withCursor++
			}
			if len(row["isGroup"]) > 0 {
				withGroup++
			}
		}
		for _, entry := range seen {
			if requested[entry.ThreadID] {
				valid++
			}
		}
		t.Logf("get-last-seen requested=%d returned=%d with_group_flag=%d with_cursor=%d decoded=%d valid_marks=%d", len(ids), len(reply.ClearUnreadInfo), withGroup, withCursor, len(seen), valid)
		t.Logf("receipt arrays lastSeen=%d lastDeliver=%d groupSeens=%d seens=%d", len(reply.LastSeen), len(reply.LastDeliver), len(reply.GroupSeens), len(reply.Seens))
	}
	for _, idx := range order {
		r := rows[idx]
		if _, ok := groups[r.ID.String()]; !ok || r.Left || r.IsOA || r.Blocked || r.IsE2EE || r.LastE2EE || r.Direct {
			continue
		}
		recent, e := fetchCloudHistoryPage(ctx, c, r.ID, cloudCursor{}, nil)
		check("getrecentv2", e)
		t.Logf("getrecentv2 page rows=%d more=%t cursor=%t matched_preview=%t", len(recent.messages), recent.more, recent.next.mid != "", recent.maxMID == batch.groups[r.ID])
		break
	}
	keywords, err := c.Sticker.SuggestKeywords(ctx)
	check("sticker dictionary", err)
	dict := parseStickerDictionary(keywords)
	t.Logf("sticker dictionary terms=%d", len(dict.keywords))
	if len(dict.keywords) == 0 {
		t.Error("no sticker dictionary terms decoded")
		return
	}
	for _, phrase := range []string{"ok", "haha", "xin chào", "hello"} {
		keyword := dict.match(phrase)
		if keyword == "" {
			continue
		}
		suggestions, err := c.Sticker.SuggestStickers(ctx, keyword)
		check("suggest stickers", err)
		items := parseStickerMetaList(suggestions)
		t.Logf("suggest stickers results=%d", len(items))
		if len(items) > 0 {
			return
		}
	}
	t.Error("no suggestions for test phrases")
}

// A separate, local-only probe. A running application owns the write
// connection. Never call openArchive or RecoverOrphanedState here.
func TestLiveSavedTransferStatusReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" {
		t.Skip("opt-in read-only application status")
	}
	cfg, err := clientConfig(true)
	if err != nil {
		t.Fatal("no app configuration")
	}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("no saved application session")
	}
	defer c.Close()
	a := openReadProbeArchive(t, c, cfg)
	var cp TransferCheckpoint
	if a.readSetting(transferStatePrefKey, &cp) != nil {
		t.Fatal("transfer record unreadable")
	}
	if cp.AccountID == "" {
		t.Log("no previous phone transfer record")
		return
	}
	if cp.AccountID != c.SelfID() {
		t.Fatal("record account mismatch")
	}
	if cp.Mode != ModePhoneTransferV1 && cp.Mode != ModePhoneTransferV2 {
		t.Log("last operation was not a phone download")
		return
	}
	if cp.State == TransferFailed {
		t.Logf("failure_class=%s step=%s", savedPhoneResultFrom(cp).snapshot.StatusLabel, transferFailureStep(cp.LastError))
	}
	signal, err := strconv.Atoi(cp.LastSignalCode)
	if err != nil || signal < 0 || signal > 10 {
		signal = -1
	}
	t.Logf("previous transfer protocol=%s active_at_save=%t failed=%t cancelled=%t complete=%t confirm_timeout=%t receive_timeout=%t interrupted=%t", transferProtocol(cp.Mode), isActiveTransferState(cp.State), cp.State == TransferFailed, cp.State == TransferCancelled, cp.State == TransferCompleted, cp.LastErrorCode == TransferErrConfirmTimeout, cp.LastErrorCode == TransferErrReceiveTimeout, cp.LastErrorCode == TransferErrInterrupted)
	t.Logf("confirm=%t bypass=%t signal_code=%d total_chunks=%d prior_chunks=%d chunks=%d bytes=%d imported=%d committed=%t ack=%t cleanup_pending=%t", cp.Confirmed, cp.BypassConfirmed, signal, cp.TotalChunks, cp.PriorChunks, len(cp.ReceivedChunks), cp.ReceivedBytes, cp.ImportedMessages, cp.ImportedCommitted, cp.AckSent, cp.DisposePending)
	last := savedPhoneResultFrom(cp).snapshot
	maxIndex, contiguous := -1, 0
	for i := range cp.ReceivedChunks {
		maxIndex = max(i, maxIndex)
	}
	for contiguous < len(cp.ReceivedChunks) {
		if _, ok := cp.ReceivedChunks[contiguous]; !ok {
			break
		}
		contiguous++
	}
	t.Logf("last_signal=%s contiguous=%d max_index=%d received_to_wait_ms=%d wait_ms=%d last_write_ms=%d dedup=%d recalled=%d",
		last.LastControlEvent, contiguous, maxIndex, durationBetweenMarks(cp.LastSignalMS, cp.WaitStartedMS),
		durationBetweenMarks(cp.WaitStartedMS, cp.WaitDeadlineMS), durationBetweenMarks(cp.RequestStartedMS, cp.UpdatedAtMS), cp.DeduplicatedMsgs, cp.RecallsApplied)
	if os.Getenv("LIVE_ARCHIVE_COUNT_PROBE") == "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		var records int64
		if err := a.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM history").Scan(&records); err != nil {
			t.Fatal("could not count local history within the read budget")
		}
		t.Logf("archive rows=%d (includes earlier history and tombstones)", records)
		var retention *bool
		if err := a.readSetting(retentionKey, &retention); err != nil {
			t.Fatal("cannot check retention option")
		}
		t.Logf("retention configured=%t keep_all=%t", retention != nil, retention == nil || *retention)
		var unknown, groups, imported, hidden int
		if err := a.db.QueryRowContext(ctx, "SELECT COUNT(*) FILTER(WHERE kind=0),COUNT(*) FILTER(WHERE kind=1 AND hidden=0),COUNT(*) FILTER(WHERE kind=4 AND hidden=0),COUNT(*) FILTER(WHERE hidden!=0) FROM history").Scan(&unknown, &groups, &imported, &hidden); err == nil {
			t.Logf("legacy rows=%d group rows=%d phone group rows=%d hidden rows=%d", unknown, groups, imported, hidden)
		}
	}
}

func durationBetweenMarks(start, end int64) int64 {
	if start <= 0 || end < start {
		return -1
	}
	return end - start
}

func openReadProbeArchive(t *testing.T, c *zalo.Client, cfg zalo.Config) *archive {
	t.Helper()
	a, err := archiveIdentity(filepath.Dir(cfg.SessionFile), c.SelfID(), false)
	if err != nil {
		t.Fatal("cannot open existing account history")
	}
	t.Cleanup(func() { clear(a.index[:]) })
	db, err := sql.Open("sqlite", sqliteReadOnlyDSN(filepath.Join(a.dir, "history.db")))
	if err != nil {
		t.Fatal("account database unavailable")
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	var readonly, bound int
	if db.QueryRow("PRAGMA query_only").Scan(&readonly) != nil || readonly != 1 || db.QueryRow("SELECT COUNT(*) FROM preferences WHERE k='account_owner'").Scan(&bound) != nil || bound != 1 {
		t.Fatal("missing read-only guard or owner")
	}
	a.db = db
	if a.verifyOrBindOwner(c.SelfID()) != nil {
		t.Fatal("owner check failed")
	}
	return a
}
