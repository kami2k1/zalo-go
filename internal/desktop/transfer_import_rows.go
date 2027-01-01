package desktop

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// phoneImportRows batches SQL work within the chunk's existing transaction.
// A checkpoint, its rows and any recall tombstones still commit atomically.
type phoneImportRows struct {
	ctx    context.Context
	tx     *sql.Tx
	report *TransferImportReport
	args   []any
}

const phoneImportRowWidth = 6

func (r *phoneImportRows) add(thread, mid []byte, ts int64, kind int, body, global []byte) error {
	if r.args == nil {
		r.args = make([]any, 0, 64*phoneImportRowWidth)
	}
	r.args = append(r.args, thread, mid, ts, kind, body, global)
	if len(r.args) == cap(r.args) {
		return r.flush()
	}
	return nil
}

func (r *phoneImportRows) flush() error {
	count := len(r.args) / phoneImportRowWidth
	if count == 0 {
		return nil
	}
	fail := func(err error) error {
		return &TransferError{Code: TransferErrImportRollback, Message: "write phone history failed", Err: errors.Join(ErrTransferImportRollback, err)}
	}
	const prefix = "INSERT OR IGNORE INTO history(thread,mid,ts,hidden,kind,body,global_mid) VALUES"
	result, err := r.tx.ExecContext(r.ctx, prefix+strings.TrimSuffix(strings.Repeat("(?,?,?,0,?,?,?),", count), ","), r.args...)
	if err != nil {
		return fail(err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return fail(err)
	}
	r.report.Imported += int(inserted)
	r.report.Deduplicated += count - int(inserted)
	if int(inserted) < count {
		// Cloud previews or a prior, interrupted import may have won the
		// insert race. Protect exactly these keys against cache pruning
		// without changing content, status, or reviving hidden messages.
		keys := make(map[string][]any)
		for i := 0; i < len(r.args); i += phoneImportRowWidth {
			if r.args[i+3] != threadKindPhoneGroup {
				continue
			}
			t := r.args[i].([]byte)
			key := string(t)
			if keys[key] == nil {
				keys[key] = []any{threadKindPhoneGroup, t}
			}
			keys[key] = append(keys[key], r.args[i+1])
		}
		for _, args := range keys {
			query := "UPDATE history SET kind=? WHERE thread=? AND hidden=0 AND kind IN (0,1) AND mid IN (" + strings.TrimSuffix(strings.Repeat("?,", len(args)-2), ",") + ")"
			if _, err := r.tx.ExecContext(r.ctx, query, args...); err != nil {
				return fail(err)
			}
		}
	}
	clear(r.args)
	r.args = r.args[:0]
	return nil
}

// PC 26.12.20 full_disk_check default FULL threshold. An unknown volume
// size is not an indication of low disk space. Never delete local history
// to make an incoming phone package fit.
func phoneHistoryDiskFull(total, free uint64) bool {
	if total == 0 {
		return false
	}
	if total < 100<<30 {
		return free*100 < total
	}
	return free < 1<<30
}
