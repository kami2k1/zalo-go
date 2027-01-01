package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

// Every acknowledged phone import needs a separate PC SendToMe history read.
// Keep its cursor independent of any manual cloud download for the same chat.
// The persisted value is also the generation token for concurrent readers.
type documentHistoryJob struct {
	Target    model.ID     `json:"target"`
	Mode      TransferMode `json:"mode,omitempty"`
	UpdatedMS int64        `json:"updatedMS,omitempty"`
	From      string       `json:"from"`
	Old       bool         `json:"old,omitempty"`
	saved     []byte
}

func (m *PhoneTransferManager) documentTarget() model.ID {
	id := model.ID(strings.TrimPrefix(strings.TrimSpace(m.sendToMeID.String()), "u"))
	if !validID(id) {
		return ""
	}
	return "u" + id
}

func (j *documentHistoryJob) matches(cp *TransferCheckpoint) bool {
	return j != nil && cp != nil && cp.State == TransferCompleted && cp.ImportedCommitted && cp.AckSent &&
		phoneResultSlot(cp.Mode) >= 0 && j.Mode == cp.Mode && j.UpdatedMS == cp.UpdatedAtMS
}

func (a *archive) sealDocumentSetting(key string, val any) ([]byte, error) {
	raw, err := json.Marshal(val)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return a.aead.Seal(nil, nil, raw, []byte(key)), nil
}

func (a *archive) writePhoneResultWithDocuments(cp TransferCheckpoint) error {
	if cp.AccountID != a.owner || a.owner == "" {
		return ErrTransferAccountMismatch
	}
	job := documentHistoryJob{Target: cp.DocumentTarget, Mode: cp.Mode, UpdatedMS: cp.UpdatedAtMS, From: zalo.MaxCloudMsgID}
	if !job.matches(&cp) {
		return ErrTransferPipelineIncomplete
	}
	result, err := a.sealDocumentSetting(transferStatePrefKey, cp)
	if err != nil {
		return err
	}
	pending, err := a.sealDocumentSetting(pendingDocumentHistoryKey, job)
	if err != nil {
		return err
	}
	// One statement: a process exit cannot keep the result but lose the work.
	_, err = a.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?),(?,?)", transferStatePrefKey, result, pendingDocumentHistoryKey, pending)
	return err
}

// A legacy directory repair can run at login while the phone result is
// being recovered. Never replace the newer transfer's cursor in that case.
func (a *archive) ensureDocumentJob(id model.ID) error {
	pending, err := a.sealDocumentSetting(pendingDocumentHistoryKey, documentHistoryJob{Target: id, From: zalo.MaxCloudMsgID})
	if err != nil {
		return err
	}
	_, err = a.db.Exec("INSERT INTO preferences(k,v) VALUES(?,?) ON CONFLICT(k) DO NOTHING", pendingDocumentHistoryKey, pending)
	return err
}

func (a *archive) readDocumentJob(ctx context.Context) (*documentHistoryJob, error) {
	var saved []byte
	err := a.reader().QueryRowContext(ctx, "SELECT v FROM preferences WHERE k=?", pendingDocumentHistoryKey).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := a.aead.Open(nil, nil, saved, []byte(pendingDocumentHistoryKey))
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	job := &documentHistoryJob{saved: saved}
	// Earlier versions wrote a boolean and used the generic direct cursor.
	switch string(raw) {
	case "true":
		return job, nil
	case "false":
		return nil, nil
	}
	if err := json.Unmarshal(raw, job); err != nil {
		return nil, err
	}
	if job.Target == "" || !validCheckpointMID(job.From) {
		return nil, errors.New("invalid My Documents checkpoint")
	}
	return job, nil
}

var errDocumentHistorySuperseded = errors.New("My Documents checkpoint changed")

// The history rows, the cloud cursor and the receipt for this job are one
// SQLite transaction. A late page must never clear a newer import's marker.
func (j *documentHistoryJob) advance(a *archive, tx *sql.Tx, next cloudCursor) error {
	var result sql.Result
	var err error
	if next.mid == "" {
		result, err = tx.Exec("DELETE FROM preferences WHERE k=? AND v=?", pendingDocumentHistoryKey, j.saved)
	} else {
		j.From, j.Old = next.mid, next.old
		var updated []byte
		updated, err = a.sealDocumentSetting(pendingDocumentHistoryKey, j)
		if err != nil {
			return err
		}
		result, err = tx.Exec("UPDATE preferences SET v=? WHERE k=? AND v=?", updated, pendingDocumentHistoryKey, j.saved)
		j.saved = updated
	}
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return errDocumentHistorySuperseded
	}
	return nil
}
