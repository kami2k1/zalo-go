package desktop

import (
	"context"
	"database/sql"
	"errors"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The board may identify a message only by its client ID and sender.
// A topic's own ID (and its title) are never message identifiers.
func hasClientPin(m inbox.Message) bool {
	return (m.ID == "" || m.ID == "0") && m.ClientID != "" && m.ClientID != "0" && m.UID != "" && pinnedTopicType(m) == topicKindMessage
}

func (t boardTopic) hasMessageTarget() bool {
	return t.Message != "" && t.Message != "0" || t.Kind == topicKindMessage && hasClientPin(pinnedTopicItem(t))
}

func (t boardTopic) jumpToOriginal(slot int, id model.ID) {
	if t.Kind == topicKindMessage {
		openMessagePin(slot, id, pinnedTopicItem(t))
	} else if t.Message != "" && t.Message != "0" {
		jumpBoardMessage(slot, id, t.Message, t.Title)
	}
}

func clientPinMatches(pin, m inbox.Message, self string) bool {
	if m.ClientID != pin.ClientID || pin.ClientID == "" || pin.ClientID == "0" || pin.UID == "" {
		return false
	}
	if pin.UID == "0" || pin.UID == self {
		return m.Self || m.UID == "0" || self != "" && m.UID == self
	}
	return !m.Self && pin.UID == m.UID
}

type clientPinLookup struct {
	id           model.ID
	self         string
	pin          inbox.Message
	found        inbox.Message
	pairConflict bool
	loadedAlias  string
}

// Duplicates of the same ID are normal across the page, history and
// archive. Two distinct IDs with the same sender and client ID are not
// enough information to choose a message.
func (q *clientPinLookup) collect(page []inbox.Message, now int64) bool {
	for i := range page {
		m := &page[i]
		if m.ID == "" || m.ID == "0" || m.Transient || m.ThreadID != "" && m.ThreadID != q.id.String() || !clientPinMatches(q.pin, *m, q.self) {
			continue
		}
		// A matching client ID is weaker than a server identity. It cannot
		// redirect a pin to a different, explicitly identified message.
		if q.hasGlobal() && m.ID != q.pin.ID && m.GlobalID != "" && m.GlobalID != "0" && m.GlobalID != q.pin.ID {
			return false
		}
		if !messageSearchable(*m, now) || q.found.ID != "" && q.found.ID != m.ID {
			return false
		}
		q.found = *m
	}
	return true
}

// Client IDs are inside encrypted message bodies. Walk only this
// conversation's indexed (thread, ts, mid) pages, releasing the read
// connection after each page. Do not interpret a client ID as a timestamp.
func (q clientPinLookup) find(ctx context.Context, a *archive) (historyMatch, string, error) {
	const chunk = 128
	var edge inbox.Message
	inMemory := q.found
	q.found = inbox.Message{}
	for {
		if err := ctx.Err(); err != nil {
			return historyMatch{}, "", err
		}
		page, err := a.windowLimit(ctx, q.id, edge, false, chunk)
		if err != nil {
			return historyMatch{}, "", err
		}
		if !q.collect(page, time.Now().UnixMilli()) || inMemory.ID != "" && q.found.ID != "" && q.found.ID != inMemory.ID {
			return historyMatch{}, "", sql.ErrNoRows
		}
		if len(page) < chunk {
			break
		}
		last := page[len(page)-1]
		edge = inbox.Message{ID: last.ID, At: last.At}
	}
	if q.found.ID != "" {
		r, err := a.aroundMessage(ctx, q.id, q.found.ID, false)
		if err != nil {
			return historyMatch{}, "", err
		}
		m := r.page[r.index]
		if !clientPinMatches(q.pin, m, q.self) || a.hiddenHistoryRow(q.id, m) {
			return historyMatch{}, "", sql.ErrNoRows
		}
		return r, "", nil
	}
	if inMemory.ID == "" {
		return historyMatch{}, "", errPinNotArchived
	}
	if a.hiddenHistoryRow(q.id, inMemory) {
		return historyMatch{}, "", sql.ErrNoRows
	}
	// A fresh message may still be in the write queue. Verify that its
	// absence from the archive was not caused by a local delete or recall.
	marker := []inbox.Message{inMemory}
	if err := a.redact(ctx, q.id, marker); err != nil {
		return historyMatch{}, "", err
	}
	if !messageSearchable(marker[0], time.Now().UnixMilli()) {
		return historyMatch{}, "", sql.ErrNoRows
	}
	return historyMatch{}, inMemory.ID, nil
}

// Only for a resolved location on the SDL thread.
func pinLocatedMessage(loc jumpLocation) *inbox.Message {
	if loc.history {
		return &groups.history[loc.index]
	}
	return &groups.page[loc.index]
}

func jumpPinnedClient(slot int, id model.ID, pin inbox.Message) {
	v, typed := pinDisplay(pin)
	if slot != selected || !jumpAccountMatches(online) || !jumpTargetAvailable(slot, id) || screenLock.open() || !chatAccess(id) || !hasClientPin(pin) && !typed {
		notice("Không tìm thấy tin nhắn gốc")
		return
	}
	q := clientPinLookup{id: id, pin: pin}
	if online != nil && online.c != nil {
		q.self = online.c.SelfID().String()
	}
	if q.hasGlobal() && online != nil && online.archive.pinIDSuppressed(id, pin.ID) {
		notice("Không tìm thấy tin nhắn gốc")
		return
	}
	if q.hasGlobal() {
		// The in-memory window may have only an alias for this ID. Give
		// the archive's exact ID or tombstone priority over that alias.
		if jumpLoadedMessage(slot, id, pin.ID, online == nil || online.archive == nil) {
			return
		}
		if loc := resolveJumpLocation(id, pin.ID, groups.page, groups.history, true); loc.index >= 0 && !loc.rejected {
			q.loadedAlias = pinLocatedMessage(loc).ID
		}
	}
	now := time.Now().UnixMilli()
	q.pairConflict = !q.collect(groups.page, now) || !q.collect(groups.history, now)
	if q.pairConflict && (!q.hasGlobal() || online == nil || online.archive == nil) {
		notice("Không tìm thấy tin nhắn gốc")
		return
	}
	if online == nil || online.archive == nil {
		if !jumpLoadedMessage(slot, id, q.found.ID, false) && !(typed && q.mayShow(nil, groups.store) && showPinNotice(slot, id, pin, v)) {
			notice("Không tìm thấy tin nhắn gốc")
		}
		return
	}
	a, store := online.archive, groups.store
	// A board opened from the side panel need not also be in the
	// timeline banner. A banner present at click time must stay current.
	fromBanner, stillValid := matchPinBanner(groups.board, pin)
	if fromBanner && !stillValid {
		notice("Không tìm thấy tin nhắn gốc")
		return
	}
	d := sheet
	if d == nil {
		d = newSheet("Tìm tin nhắn", nil)
	}
	if hiddenChat(id) {
		d.hidden = true
	}
	current := messageJumpGuard(d, slot, id)
	d.asyncFor(false, historySearchTimeout, func(ctx context.Context, c *zalo.Client) (func(), error) {
		hit, ram, err := q.readPin(ctx, c, a, store, slot)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return func() {
			if !current() || online.archive != a {
				return
			}
			present, valid := matchPinBanner(groups.board, pin)
			if fromBanner && !present || present && !valid {
				dismissSheet()
				return
			}
			if err != nil {
				if typed && errors.Is(err, errPinNotArchived) && q.mayShow(a, store) {
					if q.hasGlobal() && jumpLoadedMessage(slot, id, pin.ID, true) {
						return
					}
					now := time.Now().UnixMilli()
					if q.collect(groups.page, now) && q.collect(groups.history, now) {
						if q.found.ID != "" && jumpLoadedMessage(slot, id, q.found.ID, false) {
							return
						}
						if showPinNotice(slot, id, pin, v) {
							return
						}
					}
				}
				d.status = "Không tìm thấy tin nhắn gốc"
				return
			}
			target := ram
			if target == "" {
				target = hit.page[hit.index].ID
			}
			// An exact row may have arrived while the lookup was running.
			if q.hasGlobal() && jumpLoadedMessage(slot, id, pin.ID, false) {
				return
			}
			if a.pinIDSuppressed(id, target) || a.pinIDSuppressed(id, pin.ID) {
				d.status = "Không tìm thấy tin nhắn gốc"
				return
			}
			// A genuine global hit wins over an unrelated client collision.
			// Otherwise the client pair must still be unique and visible.
			if q.hasGlobal() && (target == pin.ID || ram != "" && ram == q.loadedAlias || ram == "" && hit.page[hit.index].GlobalID == pin.ID) {
				loc := resolveJumpLocation(id, pin.ID, groups.page, groups.history, true)
				if target != pin.ID && (loc.rejected || loc.index >= 0 && pinLocatedMessage(loc).ID != target) {
					d.status = "Không tìm thấy tin nhắn gốc"
					return
				}
			} else {
				q.found = inbox.Message{ID: target}
				now := time.Now().UnixMilli()
				if a.pinPairSuppressed(id, pin) || !q.collect(groups.page, now) || !q.collect(groups.history, now) {
					d.status = "Không tìm thấy tin nhắn gốc"
					return
				}
			}
			if ram != "" {
				if !jumpLoadedMessage(slot, id, ram, false) {
					d.status = "Không tìm thấy tin nhắn gốc"
				}
				return
			}
			applyMessageJump(d, slot, id, hit)
		}, nil
	})
}
