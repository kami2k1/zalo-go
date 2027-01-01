package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A pin is a board record, not a second copy of a chat message.
// Keep only the display fields needed by VIEW_NOTICE, never the raw
// board payload, tracking data or attachment parameters.
type pinDisplayFields struct {
	Kind          int
	HasTitle      bool
	Action, Thumb string
}

func encodePinDisplay(t boardTopic) string {
	if t.Deleted || t.Kind != topicKindMessage || t.ID == "" {
		return ""
	}
	kind := boardNumber(t.Params, "msg_type", 0)
	if kind <= 0 || kind > 255 {
		return ""
	}
	extra := boardObject(t.Params["extra"])
	meta := pinDisplayFields{Kind: int(kind), HasTitle: field(t.Params, "title") != "", Action: field(extra, "action")}
	if thumb := field(t.Params, "thumb"); len(thumb) <= 2048 && strings.HasPrefix(thumb, "https://") {
		meta.Thumb = thumb
	}
	if len(meta.Action) > 64 {
		meta.Action = ""
	}
	if meta.Kind == model.MsgTypePhoto.PCCliMsgType() && boardNumber(extra, "subType", 0) == 1 && field(extra, "webpUrl") != "" {
		meta.Action = "sticker"
	}
	if meta.Kind == model.MsgTypeFile.PCCliMsgType() {
		switch field(extra, "fType") {
		case "folder-album", "folder-normal":
			meta.Action = "folder"
		}
	}
	b, _ := json.Marshal(meta)
	return inbox.Extra{Version: 1, Type: model.MsgTypeText, Payload: b}.Encode()
}

func pinDisplay(pin inbox.Message) (pinNoticeContent, bool) {
	if !pin.Pinned || pin.TopicID == "" || !messageSearchable(pin, time.Now().UnixMilli()) || pin.Extra == "" {
		return pinNoticeContent{}, false
	}
	x := pin.Details()
	var p pinDisplayFields
	if x.Type != model.MsgTypeText || json.Unmarshal(x.Payload, &p) != nil || p.Kind <= 0 {
		return pinNoticeContent{}, false
	}
	v := pinNoticeContent{Kind: p.Kind, Sender: pin.Sender, Thumb: p.Thumb, Action: p.Action}
	if p.HasTitle {
		v.Title = pin.Text
	}
	return v, true
}

// A completed search for a missing row is distinct from a recall,
// an ambiguous ID, a stale snapshot or a failed database read.
var errPinNotArchived = errors.Join(sql.ErrNoRows, errors.New("pin target outside local history"))

func (q clientPinLookup) hasGlobal() bool { return q.pin.ID != "" && q.pin.ID != "0" }
func (q clientPinLookup) hasPair() bool {
	return q.pin.ClientID != "" && q.pin.ClientID != "0" && q.pin.UID != ""
}

func (q clientPinLookup) lookup(ctx context.Context, a *archive) (historyMatch, string, error) {
	if q.hasGlobal() {
		hit, err := a.aroundMessage(ctx, q.id, q.pin.ID, true)
		if !errors.Is(err, sql.ErrNoRows) {
			return hit, "", err
		}
		// A rejected or ambiguous row must never fall through to stale text.
		key := a.tag(q.pin.ID)
		var exists bool
		if err = a.reader().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM history WHERE thread=? AND (mid=? OR global_mid=?))", a.tag(q.id.String())[:12], key, key).Scan(&exists); err != nil || exists {
			if err == nil {
				err = sql.ErrNoRows
			}
			return historyMatch{}, "", err
		}
	}
	if q.loadedAlias != "" {
		rows := []inbox.Message{{ID: q.loadedAlias, GlobalID: q.pin.ID}}
		if e := a.redact(ctx, q.id, rows); e != nil {
			return historyMatch{}, "", e
		}
		if !messageSearchable(rows[0], time.Now().UnixMilli()) {
			return historyMatch{}, "", sql.ErrNoRows
		}
		return historyMatch{}, q.loadedAlias, nil
	}
	if q.pairConflict || a.pinPairSuppressed(q.id, q.pin) {
		return historyMatch{}, "", sql.ErrNoRows
	}
	if q.hasPair() {
		return q.find(ctx, a)
	}
	return historyMatch{}, "", errPinNotArchived
}

func (q clientPinLookup) mayShow(a *archive, store *inbox.Store) bool {
	if !messageSearchable(q.pin, time.Now().UnixMilli()) || store == nil || store.Left(q.id) || a.pinIDSuppressed(q.id, q.pin.ID) || a.pinPairSuppressed(q.id, q.pin) {
		return false
	}
	for _, s := range []string{q.pin.ID, q.pin.ClientID} {
		if s != "" && s != "0" && store.WasRecalled(q.id, model.ID(s)) {
			return false
		}
	}
	if a != nil {
		if cut, ok := a.deletion(q.id); ok && (q.pin.At == 0 || cut.Covers(q.pin.At, q.pin.ID)) {
			return false
		}
		pin := q.pin
		pin.Self = pin.Self || pin.UID == "0" || q.self != "" && pin.UID == q.self
		if a.hiddenHistoryRow(q.id, pin) {
			return false
		}
	}
	return true
}

// Only GET a range by a genuine global/server ID. The client ID and
// topic ID are never interchangeable with it (PC 534823, 470587).
func (q clientPinLookup) readPin(ctx context.Context, c *zalo.Client, a *archive, store *inbox.Store, slot int) (historyMatch, string, error) {
	hit, ram, err := q.lookup(ctx, a)
	if !errors.Is(err, errPinNotArchived) || !q.mayShow(a, store) {
		return hit, ram, err
	}
	if q.hasPair() {
		markers := []inbox.Message{{ID: q.pin.ClientID}}
		if e := a.redact(ctx, q.id, markers); e != nil {
			return historyMatch{}, "", e
		}
		if markers[0].DeletedForMe || markers[0].Recalled {
			return historyMatch{}, "", sql.ErrNoRows
		}
	}
	if !q.hasGlobal() || !validID(model.ID(q.pin.ID)) || c == nil {
		return hit, ram, err
	}
	if supported, _ := isCloudHistorySupported(c, q.id); !supported {
		return hit, ram, err
	}
	batch, e := fetchCloudRangeV2(ctx, c, nil, q.id, q.pin.ID, true, nil)
	if ctx.Err() != nil {
		return historyMatch{}, "", ctx.Err()
	}
	if e != nil {
		return hit, ram, err
	}
	if a.isCloudThread(q.id) && len(batch.deletes) > 0 {
		// Check an incoming delete before considering the board snapshot.
		// A read-only history has no writer to publish its index.
		idx := newDocumentControlIndex(q.id, a.owner)
		for _, m := range batch.deletes {
			idx.observe(m)
		}
		if idx.hidden(q.id, q.pin.ID, q.pin.ClientID, q.pin.UID, q.pin.UID == "0" || q.pin.UID == a.owner.String()) {
			return historyMatch{}, "", sql.ErrNoRows
		}
	}
	if slices.Contains(batch.recalls, q.pin.ID) || store.Left(q.id) {
		return historyMatch{}, "", sql.ErrNoRows
	}
	store.ApplyChanges(slot, batch.messages)
	if e = a.redact(ctx, q.id, batch.messages); e != nil {
		return historyMatch{}, "", e
	}
	page := mergeHistory(batch.messages, nil)
	loc := resolveJumpLocation(q.id, q.pin.ID, page, nil, true)
	if loc.rejected || loc.index >= 0 && slices.Contains(batch.recalls, page[loc.index].ID) {
		return historyMatch{}, "", sql.ErrNoRows
	}
	if a.queue != nil && len(batch.deletes) > 0 {
		a.RecordDocumentDeletes(q.id, batch.deletes)
	}
	if a.queue != nil && (len(batch.messages) != 0 || len(batch.recalls) != 0) {
		if e = a.flush(batch.records(q.id)); e != nil {
			return historyMatch{}, "", e
		}
		for _, mid := range batch.recalls {
			store.Recall(q.id, model.ID(mid))
		}
	}
	if loc.index < 0 {
		return hit, ram, err
	}
	if a.hiddenHistoryRow(q.id, page[loc.index]) {
		return historyMatch{}, "", sql.ErrNoRows
	}
	return historyMatch{page: page, index: loc.index}, "", nil
}

func openMessagePin(slot int, id model.ID, pin inbox.Message) {
	if !jumpAccountMatches(online) {
		notice("Hội thoại đã thay đổi")
		return
	}
	_, typed := pinDisplay(pin)
	if hasClientPin(pin) || typed && online != nil && online.archive != nil {
		jumpPinnedClient(slot, id, pin)
		return
	}
	if pin.ID != "" && pin.ID != "0" {
		jumpBoardMessage(slot, id, pin.ID, pin.Text)
		return
	}
	if typed && online != nil && slot == selected && jumpTargetAvailable(slot, id) && !screenLock.open() && chatAccess(id) {
		if v, ok := pinDisplay(pin); ok && showPinNotice(slot, id, pin, v) {
			return
		}
	}
	notice("Không tìm thấy tin nhắn gốc")
}
