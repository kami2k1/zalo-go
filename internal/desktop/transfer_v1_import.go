package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/storage"
)

// Only counters are carried over a restart. A downloaded database can be
// complete on disk without a single verified conversation committed yet.
type transferV1Progress struct {
	Downloaded                bool
	HasInfo                   bool
	Format, Threads, Expected int
	Opened, Scanned, Omitted  int
	Rejected                  int
}

type v1DeclaredCounts struct{ threads, messages int }

type v1PackageInfo struct {
	valid            bool
	format           int
	progress, backup v1DeclaredCounts
}

func parseV1BackupInfo(raw json.RawMessage) v1PackageInfo {
	var obj struct {
		Format json.RawMessage `json:"db_format"`
		Origin json.RawMessage `json:"origin_db"`
		Backup json.RawMessage `json:"backup_db"`
	}
	if len(raw) == 0 || json.Unmarshal(decodeObject(raw), &obj) != nil {
		return v1PackageInfo{}
	}
	var info v1PackageInfo
	if len(obj.Format) > 0 {
		v, ok := parseSyncFlexibleInt(obj.Format)
		if !ok || v < 0 || v > 1 {
			return v1PackageInfo{}
		}
		info.format, info.valid = v, true
	}
	// origin_db describes the phone's history before filtering. Only
	// backup_db can tell us whether the downloaded file is incomplete.
	for i, stats := range []json.RawMessage{obj.Backup, obj.Origin} {
		if len(stats) == 0 || string(stats) == "null" {
			continue
		}
		var counts struct {
			Threads  json.RawMessage `json:"msg_thread"`
			Messages json.RawMessage `json:"msg_total"`
		}
		if json.Unmarshal(stats, &counts) != nil {
			return v1PackageInfo{}
		}
		var c v1DeclaredCounts
		if len(counts.Threads) > 0 {
			n, ok := parseSyncFlexibleInt(counts.Threads)
			if !ok || n < 0 || n > 1_000_000 {
				return v1PackageInfo{}
			}
			c.threads = n
		}
		if len(counts.Messages) > 0 {
			n, ok := parseSyncFlexibleInt(counts.Messages)
			if !ok || n < 0 || n > 1_000_000_000 {
				return v1PackageInfo{}
			}
			c.messages = n
		}
		if i == 0 {
			info.backup = c
		}
		if len(counts.Threads) > 0 || len(counts.Messages) > 0 {
			info.progress, info.valid = c, true
		}
	}
	return info
}

// A get_crossdb reply can carry the same metadata as a syncmsg_info
// event. It must present the actual request key. A local fallback key is
// never proof that a returned database belongs to this session.
func parsePhoneV1Chunks(raw json.RawMessage, session string, self model.ID, pub string) ([]TransferChunkDescriptor, string, error) {
	chunks, resolved, err := parseChunksFromResponse(raw, session, self, pub)
	if err != nil || len(chunks) == 0 {
		return chunks, resolved, err
	}
	var env struct {
		Info   json.RawMessage `json:"db_info"`
		RawUID model.ID        `json:"uid"`
		Public string          `json:"public_key"`
		URL    string          `json:"url"`
		MsgURL string          `json:"msgUrl"`
		Chunks json.RawMessage `json:"chunks"`
	}
	if json.Unmarshal(decodeObject(raw), &env) != nil || len(env.Info) == 0 || string(env.Info) == "null" {
		return chunks, resolved, nil
	}
	if env.Public == "" || env.Public != pub {
		return nil, session, ErrTransferPublicKeyMismatch
	}
	info := parseV1BackupInfo(env.Info)
	if len(chunks) != 1 || env.URL == "" && env.MsgURL == "" || len(env.Chunks) > 0 && string(env.Chunks) != "[]" && string(env.Chunks) != "null" || !info.valid || !validV1MobileID(env.RawUID) {
		return nil, session, v1StageError(TransferErrPayloadInvalid, "V1 reader input invalid")
	}
	d := &chunks[0]
	d.AccountID, d.RawUID, d.FromSyncMsgInfo = "", env.RawUID, true
	d.DBInfoValid, d.DBFormat, d.DBMsgThreads, d.DBMsgTotal, d.backupCounts = true, info.format, info.progress.threads, info.progress.messages, info.backup
	return chunks, resolved, nil
}

func (m *PhoneTransferManager) canOfferPhoneV2() bool {
	cfg := m.phonePolicy()
	return !cfg.V2EnabledSet || cfg.V2Enabled
}

// Keep the monitor separate from the synchronous native call. Its helper
// process is bound to ctx so cancellation also stops expansion on disk.
func watchV1Volume(ctx context.Context, dir string, cancel context.CancelCauseFunc) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if phoneHistoryDiskFull(storage.VolumeSpace(dir)) {
				cancel(v1StageError(TransferErrPCLowStorage, "PC storage full"))
				return
			}
		}
	}
}

func v1ReadError(err error) error {
	if err == nil {
		return nil
	}
	var te *TransferError
	switch {
	case errors.As(err, &te), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrTransferAccountMismatch):
		return err
	case errors.Is(err, errV1ReaderUnavailable):
		return v1StageError(TransferErrV1Format, "V1 reader unavailable")
	case errors.Is(err, errV1Schema):
		return v1StageError(TransferErrV1Format, "V1 unsupported database schema")
	case errors.Is(err, errV1Row):
		return v1StageError(TransferErrPayloadInvalid, "V1 message record invalid")
	case errors.Is(err, errV1BinNet):
		return v1StageError(TransferErrPayloadInvalid, "V1 attachment invalid")
	default:
		return v1StageError(TransferErrPayloadInvalid, "V1 reader output invalid")
	}
}

func (m *PhoneTransferManager) importV1Package(parent context.Context, input string, desc TransferChunkDescriptor, checksum string) error {
	if !desc.DBInfoValid || !validV1MobileID(desc.RawUID) || desc.PublicKey == "" || m.pubKeyEncoded != desc.PublicKey || checksum == "" || m.openV1 == nil {
		return v1StageError(TransferErrPayloadInvalid, "V1 reader input invalid")
	}
	if err := m.store.VerifyAccount(m.selfID); err != nil {
		return err
	}
	input, err := filepath.Abs(input)
	if err != nil {
		return v1StageError(TransferErrImportRollback, "V1 staging unavailable")
	}
	dir := filepath.Dir(input)
	if phoneHistoryDiskFull(storage.VolumeSpace(dir)) {
		return v1StageError(TransferErrPCLowStorage, "PC storage full")
	}
	private, err := os.MkdirTemp(dir, "v1-reader-")
	if err != nil {
		return v1StageError(TransferErrImportRollback, "V1 staging unavailable")
	}
	var reader v1Reader
	// Own exactly the fresh child, remove plaintext before the network ACK.
	// Closing the helper first releases any remaining Windows file handles.
	cleanup := sync.OnceValue(func() error {
		if reader != nil {
			reader.close()
		}
		for attempt := 0; attempt < 3; attempt++ {
			if os.RemoveAll(private) == nil {
				return nil
			}
			time.Sleep(time.Duration(attempt+1) * 40 * time.Millisecond)
		}
		return v1StageError(TransferErrImportRollback, "V1 staging cleanup failed")
	})
	defer cleanup()
	if err := protectV1Directory(private); err != nil {
		return v1StageError(TransferErrImportRollback, "V1 staging unavailable")
	}
	staged := filepath.Join(private, "package.enc")
	if err := os.Rename(input, staged); err != nil {
		return v1StageError(TransferErrImportRollback, "V1 staging unavailable")
	}
	input, output := staged, filepath.Join(private, "phone-db")
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() { defer close(done); watchV1Volume(ctx, dir, cancel) }()
	defer func() { cancel(nil); <-done }()
	cause := func(err error) error {
		if reason := context.Cause(ctx); reason != nil {
			return reason
		}
		return v1ReadError(err)
	}
	key, err := m.resolveSessionKey(desc.EncryptedKey)
	if err != nil {
		return err
	}
	defer clear(key)
	reader, err = m.openV1(ctx)
	if err != nil {
		return cause(err)
	}
	m.traceCall("V1 · mở cơ sở dữ liệu")
	err = reader.unpack(ctx, input, output, desc.DBFormat, key, func(count int) {
		m.mu.Lock()
		if count > m.v1.Opened && count <= 1_000_000 {
			m.v1.Opened = count
		}
		m.mu.Unlock()
		m.emitSnapshot()
	})
	clear(key)
	if err != nil {
		return cause(err)
	}
	if ctx.Err() != nil {
		return cause(ctx.Err())
	}
	m.transition(TransferImporting)
	owners, rawRows, err := inspectV1Owners(ctx, output, desc.DBFormat, desc.backupCounts.messages > 0)
	if err != nil {
		return cause(err)
	}
	if len(owners) < desc.backupCounts.threads || rawRows < desc.backupCounts.messages {
		return v1StageError(TransferErrPartial, "V1 database incomplete")
	}
	if len(owners) == 0 {
		return v1StageError(TransferErrPayloadInvalid, "V1 reader output invalid")
	}
	m.traceCall("V1 · đối chiếu hội thoại")
	translate, err := m.v1IdentityMapper(ctx, desc.RawUID, owners)
	if err != nil {
		return cause(err)
	}
	m.traceCall("V1 · nhập tin nhắn")
	err = m.streamV1Rows(ctx, output, desc, reader, translate, checksum, cleanup)
	if err != nil {
		return cause(err)
	}
	return nil
}

// Each small write includes its checkpoint. A phone ACK only becomes
// retryable on the final commit after every source DB has been read.
func (m *PhoneTransferManager) streamV1Rows(ctx context.Context, root string, desc TransferChunkDescriptor, reader v1Reader, translate func(context.Context, []TransferMessageEntry) ([]TransferMessageEntry, error), checksum string, cleanup func() error) error {
	var lastNotice time.Time
	commit := func(batch []TransferMessageEntry, scanned, rejected int, final bool) error {
		m.mu.Lock()
		if e := m.workerCancellationLocked(ctx); e != nil {
			m.mu.Unlock()
			return e
		}
		cp := m.buildCheckpointLocked()
		cp.V1.Scanned += scanned
		cp.V1.Omitted += scanned - rejected - len(batch)
		cp.V1.Rejected += rejected
		if final {
			cp.ReceivedChunks[0] = checksum
			cp.ImportedCommitted = true
		}
		m.mu.Unlock()
		rep, err := m.store.ImportTransferBatch(ctx, m.selfID, batch, &cp)
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.v1 = cp.V1
		m.importedMessages += rep.Imported
		m.deduplicatedMsgs += rep.Deduplicated
		m.recallsApplied += rep.RecallsApplied
		if final {
			m.seenChunks = cp.ReceivedChunks
			m.importedCommitted = true
		}
		m.mu.Unlock()
		if final || time.Since(lastNotice) >= 120*time.Millisecond {
			m.emitSnapshot()
			lastNotice = time.Now()
		}
		if rep.SkippedInvalid > 0 {
			return v1StageError(TransferErrPayloadInvalid, "V1 message record invalid")
		}
		return nil
	}
	err := readV1Rows(ctx, root, desc.DBFormat, desc.RawUID, reader.parse, func(rows []TransferMessageEntry) error {
		scanned := len(rows)
		valid := rows[:0]
		for _, row := range rows {
			if !row.skippedV1 {
				valid = append(valid, row)
			}
		}
		batch, err := translate(ctx, valid)
		if err != nil {
			return err
		}
		if len(batch) > len(valid) {
			return v1StageError(TransferErrPayloadInvalid, "V1 message record invalid")
		}
		return commit(batch, scanned, scanned-len(valid), false)
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	empty := m.v1.Scanned == 0 && (desc.DBMsgTotal > 0 || desc.backupCounts.messages > 0)
	omittedAll := m.v1.Scanned > 0 && m.v1.Scanned == m.v1.Omitted+m.v1.Rejected
	m.mu.Unlock()
	if empty || omittedAll {
		return v1StageError(TransferErrPartial, "V1 no available conversations")
	}
	if err := cleanup(); err != nil {
		return err
	}
	return commit(nil, 0, 0, true)
}
