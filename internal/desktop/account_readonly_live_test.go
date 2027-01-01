package desktop

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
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

// Inspection must not create a profile or carry out a pending move while
// the desktop process might be writing to the original directory.
func readOnlySavedConfig() (zalo.Config, error) {
	cfg, err := clientConfig(false)
	if err != nil {
		return cfg, err
	}
	dir, entry, err := configuredProfileDir()
	if err != nil {
		return cfg, err
	}
	if entry.MigrateFrom != "" {
		dir = entry.MigrateFrom
	}
	cfg.SessionFile = filepath.Join(dir, "cookies.json")
	cfg.SessionCodec = sessionProtection()
	return cfg, nil
}

func (p accountReadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodPost && req.URL.Scheme == "https" && req.URL.Path == "/api/group/getmg-v2" && os.Getenv("LIVE_MY_DOCUMENTS_READ_PROBE") == "1" {
		return p.next.RoundTrip(req)
	}
	if req.Method == http.MethodGet && req.URL.Scheme == "https" {
		switch req.URL.Path {
		case "/api/message/sticker/category/sticker_detail", "/api/message/sticker/sticker_detail":
			if os.Getenv("LIVE_STICKER_MOTION_READ_PROBE") == "1" {
				return p.next.RoundTrip(req)
			}
		case "/api/friendboard/list", "/api/pinconvers/list", "/api/cm/getoldv2", "/api/gid/encrypt", "/api/gid/decrypt":
			if os.Getenv("LIVE_MY_DOCUMENTS_READ_PROBE") == "1" {
				return p.next.RoundTrip(req)
			}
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
	cfg, err := readOnlySavedConfig()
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
	cfg, err := readOnlySavedConfig()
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
		t.Logf("unsupported_v1=%t package_open_failed=%t invalid_payload=%t", cp.LastErrorCode == TransferErrV1Format, cp.LastErrorCode == TransferErrDecryptFailed, cp.LastErrorCode == TransferErrPayloadInvalid)
	}
	t.Logf("saved_at=%s", time.UnixMilli(cp.UpdatedAtMS).Format(time.RFC3339))
	for slot, result := range cp.PhoneResults {
		if result == nil || phoneResultSlot(result.Mode) != slot {
			continue
		}
		t.Logf("saved V%d time=%s completed=%t failed=%t chunks=%d bytes=%d imported=%d committed=%t ack=%t", slot+1,
			time.UnixMilli(result.UpdatedMS).Format(time.RFC3339), result.State == TransferCompleted,
			result.State == TransferFailed, result.Chunks, result.Bytes, result.Imported, result.Committed, result.Ack)
	}
	if id := cloudOfMeThreadID(c); id != "" {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		defer cancel()
		var visible, hidden, classified, indexed int
		key := a.tag(id.String())[:12]
		if err := a.reader().QueryRowContext(ctx, "SELECT COUNT(*) FILTER(WHERE hidden=0),COUNT(*) FILTER(WHERE hidden!=0),COUNT(*) FILTER(WHERE kind=?),EXISTS(SELECT 1 FROM thread_keys WHERE thread=?) FROM history WHERE thread=?", threadKindCloud, key, key).Scan(&visible, &hidden, &classified, &indexed); err != nil {
			t.Fatal("cannot inspect My Documents totals")
		}
		first, err := a.page(ctx, id, inbox.Message{})
		if err != nil {
			t.Fatal("cannot load My Documents first page")
		}
		var older []inbox.Message
		if len(first) > 0 {
			older, err = a.page(ctx, id, first[len(first)-1])
			if err != nil {
				t.Fatal("cannot load My Documents older page")
			}
		}
		t.Logf("My Documents visible=%d hidden=%d cloud_rows=%d indexed=%t first_page=%d older_page=%d", visible, hidden, classified, indexed == 1, len(first), len(older))
		legacy, err := a.legacyPhoneKeys(ctx)
		if err != nil {
			t.Fatal("cannot read conversation bindings")
		}
		direct := 0
		for _, k := range legacy {
			if k[0] == 'u' {
				direct++
			}
		}
		t.Logf("remaining legacy keys direct=%d group=%d", direct, len(legacy)-direct)
	} else {
		t.Log("My Documents ID unavailable")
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

// Compare the two independent read routes with the active profile's archive.
// Never emit account identifiers, conversation text, pin labels or raw errors.
func TestLiveMyDocumentsReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_MY_DOCUMENTS_READ_PROBE") != "1" {
		t.Skip("opt-in My Documents read-only comparison")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("app configuration unavailable")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Transport: accountReadTransport{tr}, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("saved application session unavailable")
	}
	defer c.Close()
	a := openReadProbeArchive(t, c, cfg)
	if root := os.Getenv("ZALOGO_REPAIR_REHEARSAL"); root != "" {
		if !strings.HasPrefix(filepath.Base(root), "ZaloGo-recovery-") {
			t.Fatal("invalid rehearsal directory")
		}
		db, err := sql.Open("sqlite", sqliteReadOnlyDSN(filepath.Join(root, "rehearsal.db")))
		if err != nil {
			t.Fatal("cannot read rehearsal")
		}
		defer db.Close()
		db.SetMaxOpenConns(1)
		a.db = db
		var readonly, bound int
		if db.QueryRow("PRAGMA query_only").Scan(&readonly) != nil || readonly != 1 || db.QueryRow("SELECT COUNT(*) FROM preferences WHERE k='account_owner'").Scan(&bound) != nil || bound != 1 || newArchiveTransferStore(a).VerifyAccount(c.SelfID()) != nil {
			t.Fatal("read-only rehearsal guard failed")
		}
		t.Log("checking isolated rehearsal")
	}
	if os.Getenv("LIVE_DOCS_IDENTITY_PROBE") == "1" {
		checkDocumentIdentityReadOnly(t, c, a)
		return
	}
	if err := a.prepareDocumentView(t.Context(), cloudOfMeThreadID(c), false); err != nil {
		t.Fatal("cannot build read-only document view")
	}
	checkDocumentProjectionReadOnly(t, a, cloudOfMeThreadID(c))
	compareMyDocumentsHistory(t, c, a)
	if os.Getenv("TEST_GPU") == "1" && os.Getenv("LIVE_DOCS_WHEEL") == "1" {
		checkDocumentWheelFromSnapshotSDL(t, a, cloudOfMeThreadID(c), os.Getenv("LIVE_DOCS_WHEEL_VISIBLE") == "1", os.Getenv("LIVE_DOCS_WHEEL_AFTER_IMPORT") == "1")
	} else if os.Getenv("TEST_GPU") == "1" && os.Getenv("LIVE_DOCS_SDL") == "1" {
		checkReadOnlyTimeline(t, t.Context(), a, cloudOfMeThreadID(c))
	}
}

func compareMyDocumentsHistory(t *testing.T, c *zalo.Client, a *archive) {
	t.Helper()
	id := cloudOfMeThreadID(c)
	if id == "" {
		t.Fatal("My Documents unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	var edge inbox.Message
	var read, own, unresolved int
	senders := map[string]bool{}
	byClient := map[string]inbox.Message{}
	allLocal := map[string]inbox.Message{}
	remoteClients := map[string][]inbox.Message{}
	observeRemote := func(m inbox.Message) {
		delete(allLocal, m.ID)
		delete(allLocal, m.GlobalMsgID())
		if m.ClientID != "" && m.ClientID != "0" {
			remoteClients[m.ClientID] = append(remoteClients[m.ClientID], m)
		}
	}
	timestamps := map[int64]bool{}
	for i := 0; i < 10000; i++ {
		page, e := a.page(ctx, id, edge)
		if e != nil {
			t.Fatal("cannot read My Documents page")
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			if m.Self {
				own++
			}
			if !validID(model.ID(m.UID)) && m.UID != "0" {
				unresolved++
				if validTransferGlobal(m.UID) {
					senders[m.UID] = true
				}
			}
			if m.ClientID != "" && m.ClientID != "0" {
				byClient[m.ClientID] = m
			}
			timestamps[m.At] = true
			allLocal[m.ID] = m
		}
		read += len(page)
		edge = page[len(page)-1]
	}
	t.Logf("My Documents paged=%d own=%d unresolved_senders=%d", read, own, unresolved)
	if len(senders) > 0 {
		var ids []string
		for k := range senders {
			ids = append(ids, k)
		}
		mapped, err := NewZaloTransferAPI(c).ResolveGlobalUserIDs(ctx, ids)
		own, doc := 0, 0
		for _, uid := range mapped {
			if uid == c.SelfID() {
				own++
			}
			if uid == cloudOfMeUID(c) {
				doc++
			}
		}
		reverse, e := NewZaloTransferAPI(c).globalUsers(ctx, []model.ID{c.SelfID()})
		t.Logf("unresolved unique=%d resolved=%d owner=%d documents=%d ok=%t owner_round_trip=%t", len(ids), len(mapped), own, doc, err == nil, e == nil && senders[reverse[c.SelfID().String()].String()])
	}
	match := func(mid string) int {
		if mid == "" || mid == "0" {
			return 0
		}
		tag, key := a.tag(id.String())[:12], a.tag(mid)
		var n int
		if a.reader().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history WHERE thread=? AND (mid=? OR global_mid=?) AND hidden=0)", tag, key, key).Scan(&n) != nil {
			t.Fatal("local lookup failed")
		}
		return n
	}
	raw, err := c.Board.ListFriendBoard(ctx, resolveDirectPeer(c, id), 0)
	if err != nil {
		f := classifyAuthError(err)
		t.Errorf("friend board failed category=%s service=%d code=%d", f.Kind, f.ServiceCode, f.ErrorCode)
	} else {
		pins, _, ok := decodePins(raw)
		targets, found, jump := 0, 0, 0
		for _, p := range pins {
			if p.ID != "" {
				targets++
				found += match(p.ID)
				if _, e := a.around(ctx, id, p.ID); e == nil {
					jump++
				}
			}
		}
		t.Logf("My Documents board decoded=%t pins=%d targets=%d archived=%d jumpable=%d", ok, len(pins), targets, found, jump)
		if !ok {
			t.Error("unsupported board response")
		}
	}
	b, err := fetchCloudHistoryPage(ctx, c, id, cloudCursor{}, nil)
	if err != nil {
		f := classifyAuthError(err)
		t.Fatalf("My Documents recent failed category=%s service=%d code=%d", f.Kind, f.ServiceCode, f.ErrorCode)
	}
	found := 0
	for _, m := range b.messages {
		observeRemote(m)
		found += max(match(m.ID), match(m.GlobalMsgID()))
	}
	t.Logf("My Documents server recent=%d matched_locally=%d older_available=%t", len(b.messages), found, b.more)
	seen := make(map[cloudCursor]bool)
	pages, older, local, hidden := 0, 0, 0, 0
	sameClient, sameAt, transient, exact := 0, 0, 0, 0
	sameBody, near, seconds, msDelta := 0, 0, 0, 0
	localOnlyID, serverClientID, equalKind, sharedGlobal, nontrivialClient := 0, 0, 0, 0, 0
	serverIDs := map[string]bool{}
	maxPages := 8
	if os.Getenv("LIVE_DOCS_DEEP_COMPARE") == "1" {
		maxPages = 60
	}
	for b.more && !seen[b.next] && pages < maxPages && ctx.Err() == nil {
		seen[b.next] = true
		next, err := fetchCloudHistoryPage(ctx, c, id, b.next, nil)
		if err != nil {
			f := classifyAuthError(err)
			t.Errorf("My Documents older failed category=%s code=%d", f.Kind, f.ErrorCode)
			break
		}
		b = next
		pages++
		for _, m := range b.messages {
			older++
			observeRemote(m)
			serverIDs[m.ID] = true
			hit := max(match(m.ID), match(m.GlobalMsgID()))
			local += hit
			if hit == 0 {
				if v, ok := byClient[m.ClientID]; ok {
					sameClient++
					if v.ID == v.ClientID {
						localOnlyID++
					}
					if m.ID == m.ClientID {
						serverClientID++
					}
					if messageKind(m) == messageKind(v) {
						equalKind++
					}
					if m.GlobalMsgID() == v.GlobalMsgID() {
						sharedGlobal++
					}
					if len(v.ClientID) >= 12 {
						nontrivialClient++
					}
					delta := v.At - m.At
					if delta < 0 {
						delta = -delta
					}
					if v.Text == m.Text && m.Text != "" {
						sameBody++
					}
					if delta <= 1000 {
						msDelta++
					}
					if delta <= 60000 {
						near++
					}
					if v.At == m.At/1000 || v.At/1000 == m.At {
						seconds++
					}
					if v.At == m.At && v.Text == m.Text {
						exact++
					}
				}
				if timestamps[m.At] {
					sameAt++
				}
				if m.Transient || m.Expires != 0 {
					transient++
				}
			}
		}
		if err := a.redact(ctx, id, b.messages); err != nil {
			t.Fatal("cannot verify local redactions")
		}
		for _, m := range b.messages {
			if m.Recalled || m.DeletedForMe {
				hidden++
			}
		}
	}
	t.Logf("My Documents older pages=%d rows=%d matched_locally=%d redacted=%d more=%t", pages, older, local, hidden, b.more)
	t.Logf("unmatched same_client=%d same_time=%d same_client_time_text=%d temporary=%d", sameClient, sameAt, exact, transient)
	t.Logf("unique_older=%d same_client_body=%d within_minute=%d within_second=%d timestamp_scale=%d", len(serverIDs), sameBody, near, msDelta, seconds)
	t.Logf("matching client IDs: local_fallback=%d server_fallback=%d same_kind=%d same_global=%d long_client=%d", localOnlyID, serverClientID, equalKind, sharedGlobal, nontrivialClient)
	if !b.more {
		temp, shared := 0, 0
		var same, paired, exact, fallback, sameAlias, multi, closeTime int
		for _, m := range allLocal {
			if m.ID == m.ClientID {
				temp++
			}
			peers := remoteClients[m.ClientID]
			if len(peers) > 0 {
				shared++
			}
			if len(peers) > 1 {
				multi++
				continue
			}
			for _, cloud := range peers {
				if m.GlobalMsgID() == cloud.ID || m.GlobalMsgID() == cloud.GlobalMsgID() {
					sameAlias++
				}
				if sameDocumentFallback(m, cloud, id, c.SelfID()) {
					fallback++
				}
				if m.At > 0 && cloud.At > 0 && max(m.At, cloud.At)-min(m.At, cloud.At) <= 60000 {
					closeTime++
				}
				if m.Kind() == cloud.Kind() {
					same++
					if m.Text != "" && m.Text == cloud.Text {
						paired++
						if m.At == cloud.At {
							exact++
						}
					}
				}
			}
		}
		t.Logf("local-only documents=%d temporary_id=%d overlaps_client=%d", len(allLocal), temp, shared)
		t.Logf("local-only checks multi_client=%d same_kind=%d same_kind_text=%d same_time_kind_text=%d within_minute=%d global_alias=%d fallback=%d", multi, same, paired, exact, closeTime, sameAlias, fallback)
	}
	checkLiveArchiveBindings(t, ctx, c, a)
}

// A storage count cannot detect an empty timeline. Use the same hidden SDL
// renderer as the fixture suite, with no listener, media loaders, screenshots,
// or active network. Report only page and bubble counts.
func checkReadOnlyTimeline(t *testing.T, ctx context.Context, a *archive, id model.ID) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	timelineTestReset(t)
	online, local = nil, nil
	live = false
	W, H = 1100, 800
	initSDL(true)
	defer shutdown()
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe(id, "My Documents", 0)
	installGroups(s, 1)
	live, infoOpen = true, false
	var edge inbox.Message
	pages, rendered, drawn := 0, 0, 0
	for pages < 10000 {
		rows, e := a.page(ctx, id, edge)
		if e != nil {
			t.Fatal("cannot read a timeline page")
		}
		if len(rows) == 0 {
			break
		}
		groups.page = rows
		groups.pageOffset = 0
		groups.drawChat(split(), H-composerH)
		api.RenderPresent(renderer)
		hits := 0
		for _, m := range rows {
			if _, ok := timelineFindBubble(m.ID); ok {
				hits++
			}
		}
		if hits > 0 {
			rendered++
		}
		drawn += hits
		pages++
		edge = rows[len(rows)-1]
	}
	t.Logf("hidden SDL pages=%d rendered=%d visible_bubbles=%d", pages, rendered, drawn)
	if pages == 0 || rendered != pages {
		t.Error("one or more saved pages rendered no message bubbles")
	}
}

func checkLiveArchiveBindings(t *testing.T, ctx context.Context, c *zalo.Client, a *archive) {
	t.Helper()
	d, err := c.Group.ListV4(ctx)
	if err != nil {
		t.Fatal("cannot check group membership")
	}
	memberships, ok := directory(d)
	if !ok {
		t.Fatal("unknown membership response")
	}
	rows, err := a.reader().QueryContext(ctx, "SELECT thread,identity FROM thread_keys")
	if err != nil {
		t.Fatal("cannot inspect conversation index")
	}
	defer rows.Close()
	ids := map[model.ID]bool{}
	for rows.Next() {
		var tag, enc []byte
		if rows.Scan(&tag, &enc) != nil {
			t.Fatal("cannot read conversation index")
		}
		raw, e := a.aead.Open(nil, nil, enc, tag)
		if e != nil || !hmac.Equal(a.tag(string(raw))[:12], tag) {
			t.Fatal("invalid conversation index")
		}
		ids[model.ID(raw)] = true
		clear(raw)
	}
	if rows.Err() != nil || rows.Close() != nil {
		t.Fatal("incomplete conversation index")
	}
	prefixed, overlap, joined, records := 0, 0, 0, 0
	opaqueDirect, opaqueGroup, unknown, opaqueRows := 0, 0, 0, 0
	for id := range ids {
		if !validID(model.ID(strings.TrimPrefix(id.String(), "u"))) {
			switch {
			case strings.HasPrefix(id.String(), "u"):
				opaqueDirect++
			case strings.HasPrefix(id.String(), "g"):
				opaqueGroup++
			default:
				unknown++
			}
			var n int
			if err := a.reader().QueryRowContext(ctx, "SELECT count(*) FROM history WHERE thread=?", a.tag(id.String())[:12]).Scan(&n); err != nil {
				t.Fatal("cannot count unresolved history")
			}
			opaqueRows += n
		}
		bare := id.StripGroupPrefix()
		if bare == id.String() || !validID(model.ID(bare)) {
			continue
		}
		prefixed++
		if ids[model.ID(bare)] {
			overlap++
		}
		if _, member := memberships[bare]; member {
			joined++
		}
		var n int
		if err := a.reader().QueryRowContext(ctx, "SELECT count(*) FROM history WHERE thread=?", a.tag(id.String())[:12]).Scan(&n); err != nil {
			t.Fatal("cannot count group history")
		}
		records += n
	}
	t.Logf("group keys: prefixed=%d shared_with_bare=%d current_member=%d rows_in_prefixed=%d", prefixed, overlap, joined, records)
	t.Logf("keys skipped by directory: direct=%d group=%d other=%d rows=%d", opaqueDirect, opaqueGroup, unknown, opaqueRows)
	var opaque []string
	for id := range ids {
		if strings.HasPrefix(id.String(), "u") && !validID(id[1:]) && len(id) > 1 && len(id) <= 128 {
			opaque = append(opaque, id.String()[1:])
		}
	}
	api := NewZaloTransferAPI(c)
	users, resolveErr := api.ResolveGlobalUserIDs(ctx, opaque)
	valid, separate := 0, 0
	for _, global := range opaque {
		if pc := users[global]; validID(pc) {
			valid++
			if ids[model.ID("u"+pc.String())] {
				separate++
			}
		}
	}
	t.Logf("user mapping: ok=%t requested=%d valid=%d both_keys=%d", resolveErr == nil, len(opaque), valid, separate)
	pending := make(map[string]string)
	groupCount, groupMatched, trimmed := 0, 0, 0
	observeGroup := func(g model.GroupInfo) bool {
		var item struct {
			GlobalID model.ID `json:"globalId"`
		}
		if json.Unmarshal(g.Raw, &item) != nil || item.GlobalID == "" {
			return false
		}
		groupCount++
		if ids["g"+item.GlobalID] {
			groupMatched++
		} else if ids[model.ID("g"+item.GlobalID.StripGroupPrefix())] {
			trimmed++
		}
		return true
	}
	for k, g := range memberships {
		if !observeGroup(g) && len(pending) < 40 {
			pending[k] = "0"
		}
	}
	if len(pending) > 0 {
		info, err := c.Group.GetMultiInfoV2(ctx, pending)
		if err != nil {
			t.Log("could not load sample group metadata")
		}
		for _, g := range info {
			observeGroup(g)
		}
	}
	t.Logf("group directory=%d sample_requested=%d global_ids=%d matched=%d legacy_trimmed=%d", len(memberships), len(pending), groupCount, groupMatched, trimmed)
	if os.Getenv("LIVE_VERIFY_GROUP_DIRECTORY") == "1" {
		all, err := api.globalGroupDirectory(ctx)
		matched := 0
		for global := range all {
			if ids[model.ID("g"+global)] {
				matched++
			}
		}
		t.Logf("full group directory available=%t mapped=%d still_pending=%d", err == nil, len(all), matched)
	}
	if pins, err := c.Conv.ListPinned(ctx); err == nil {
		var list struct{ Conversations, OtherTabConvs []string }
		decoded := json.Unmarshal(decodeObject(pins), &list) == nil && list.Conversations != nil
		order, ok := decodeConversationPins(pins)
		if !ok || !decoded {
			t.Fatal("unsupported response from the read-only pin list")
		}
		// Use the production decoder and order used by the conversation list,
		// without persisting anything in the user's actual archive.
		preview := inbox.NewPrivate()
		defer preview.Close()
		preview.ReplacePins(order, preview.PinRevision())
		rows, positions, _ := preview.Snapshot(nil, nil)
		unique := make(map[model.ID]bool)
		for _, id := range order {
			if unique[id] {
				continue
			}
			i := len(unique)
			if i >= len(positions) || rows[positions[i]].ID != id || !rows[positions[i]].Pinned {
				t.Fatalf("pin order mismatch at index %d", i)
			}
			unique[id] = true
		}
		t.Logf("pin order verified=%d priority=%d other=%d", len(unique), len(list.Conversations), len(list.OtherTabConvs))
		missing, legacy, direct, group, cloud, unknownPrefix, rawUID := 0, 0, 0, 0, 0, 0, 0
		pagesOK, boards, topics, targets, jumps := 0, 0, 0, 0, 0
		oldestOK, oldestJump, multiPage := 0, 0, 0
		for _, key := range append(list.Conversations, list.OtherTabConvs...) {
			if len(key) < 2 || key == "m1" {
				continue
			}
			normal := model.ID("u" + key[1:])
			if key[0] == 'g' {
				group++
				normal = model.ID(key[1:])
			} else {
				direct++
				if key[0] != 'u' {
					unknownPrefix++
				}
				if validID(model.ID(key)) {
					rawUID++
				}
				if isCloudOfMeThread(c, normal) {
					cloud++
				}
			}
			if !ids[normal] {
				missing++
			}
			if page, e := a.page(ctx, normal, inbox.Message{}); e == nil && len(page) > 0 {
				pagesOK++
				// Read the far edge independently. An updated preview alone
				// cannot show that a pinned chat's older history is reachable.
				if tail, e := a.window(ctx, normal, inbox.Message{}, true); e == nil && len(tail) > 0 {
					oldestOK++
					oldest := tail[len(tail)-1].ID
					if oldest != page[len(page)-1].ID {
						multiPage++
					}
					if _, e := a.around(ctx, normal, oldest); e == nil {
						oldestJump++
					}
				}
			}
			if key[0] == 'u' && !isCloudOfMeThread(c, normal) && validID(normal[1:]) && boards < 10 {
				if raw, e := c.Board.ListFriendBoard(ctx, resolveDirectPeer(c, normal), 0); e == nil {
					if items, _, ok := decodePins(raw); ok {
						boards++
						for _, p := range items {
							topics++
							if p.ID == "" {
								continue
							}
							targets++
							if _, e := a.around(ctx, normal, p.ID); e == nil {
								jumps++
							}
						}
					}
				}
			}
			if key[0] == 'g' && ids[model.ID(key)] {
				legacy++
			}
		}
		t.Logf("pinned conversations decoded=%t direct=%d group=%d unindexed=%d legacy_groups=%d cloud=%d non_u=%d numeric=%d", decoded, direct, group, missing, legacy, cloud, unknownPrefix, rawUID)
		t.Logf("pinned chats with readable first page=%d other_direct_boards=%d topics=%d message_targets=%d jumpable=%d", pagesOK, boards, topics, targets, jumps)
		t.Logf("pinned chats with readable oldest page=%d multi_page=%d oldest_jumpable=%d", oldestOK, multiPage, oldestJump)
	}
	uid := cloudOfMeUID(c)
	if raw, err := c.Profile.EncryptGID(ctx, []model.ID{uid}); err == nil {
		var mapped map[string]model.ID
		decoded := json.Unmarshal(decodeObject(raw), &mapped) == nil
		global := mapped[uid.String()]
		roundTrip := false
		if global != "" {
			users, e := (&zaloTransferAPI{c: c}).ResolveGlobalUserIDs(ctx, []string{global.String()})
			roundTrip = e == nil && users[global.String()] == uid
			var count, matched int
			if a.reader().QueryRowContext(ctx, "SELECT COUNT(*), COUNT(*) FILTER (WHERE EXISTS(SELECT 1 FROM history h WHERE h.thread=? AND h.mid=old.mid AND h.hidden=0)) FROM history old WHERE old.thread=? AND old.hidden=0", a.tag(("u" + uid).String())[:12], a.tag(("u" + global).String())[:12]).Scan(&count, &matched) == nil {
				t.Logf("My Documents legacy visible=%d same_primary_id=%d", count, matched)
			}
		}
		t.Logf("My Documents partition: decoded=%t mappings=%d mapping=%t distinct=%t round_trip=%t separate_archive=%t", decoded, len(mapped), global != "", global != "" && global != uid, roundTrip, global != "" && global != uid && ids[model.ID("u"+global.String())])
	} else {
		f := classifyAuthError(err)
		t.Logf("My Documents mapping failed category=%s service=%d code=%d", f.Kind, f.ServiceCode, f.ErrorCode)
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
	if a.loadDeletions() != nil || a.readSetting(membershipPrefKey, &a.membership) != nil {
		t.Fatal("cannot confirm local history visibility")
	}
	return a
}
