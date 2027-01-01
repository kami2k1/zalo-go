package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// V1 files identify a conversation by a mobile owner and an owner type.
// Numeric mobile IDs, PC IDs and V2 global IDs are different namespaces.
type v1MobileResolver interface {
	ResolveMobileIDs(context.Context, []model.ID, []model.ID) ([]model.ID, []model.ID, error)
	V1Membership(context.Context) (map[model.ID]bool, error)
}

func (z *zaloTransferAPI) ResolveMobileIDs(ctx context.Context, users, groups []model.ID) ([]model.ID, []model.ID, error) {
	if z == nil || z.c == nil || z.c.Profile == nil {
		return nil, nil, ErrTransferPipelineIncomplete
	}
	return z.c.Profile.ResolveMobileIDs(ctx, users, groups)
}

func (z *zaloTransferAPI) V1Membership(ctx context.Context) (map[model.ID]bool, error) {
	if z == nil || z.c == nil || z.c.Group == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	raw, err := z.c.Group.ListV4(ctx)
	if err != nil {
		return nil, err
	}
	index, ok := directory(raw)
	if !ok {
		return nil, errors.New("invalid V1 group membership response")
	}
	joined := make(map[model.ID]bool, len(index))
	for id := range index {
		joined[model.ID(id)] = true
	}
	return joined, nil
}

func validV1MobileID(id model.ID) bool {
	n, err := strconv.ParseUint(id.String(), 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id.String()
}

type v1IdentityTable struct {
	api                    v1MobileResolver
	archive                *archive
	rawSelf, self          model.ID
	owners, users, reverse map[model.ID]model.ID
}

func v1Unmapped(what string) error {
	return &TransferError{Code: TransferErrPartial, Message: "V1: unresolved " + what}
}

// Both response arrays are positional. Cache only verified pairs for the
// lifetime of this restore. Missing senders are looked up once per input batch.
func (d *v1IdentityTable) resolve(ctx context.Context, users, groups []model.ID) (map[model.ID]model.ID, error) {
	mapped := make(map[model.ID]model.ID, len(groups))
	reverse := make(map[model.ID]model.ID, len(groups))
	for len(users) > 0 || len(groups) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		const limit = 10000
		u := users[:min(len(users), limit)]
		g := groups[:min(len(groups), limit-len(u))]
		uids, gids, err := d.api.ResolveMobileIDs(ctx, u, g)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if errors.Is(err, zalo.ErrMobileIDResponse) {
				return nil, v1Unmapped("identity response")
			}
			return nil, &TransferError{Code: TransferErrNetwork, Message: "V1: mobile ID lookup failed", Err: err}
		}
		if len(uids) != len(u) || len(gids) != len(g) {
			return nil, v1Unmapped("identity response")
		}
		for i, uid := range uids {
			raw := u[i]
			if uid != "" {
				if !validID(uid) || (d.reverse[uid] != "" && d.reverse[uid] != raw) {
					return nil, v1Unmapped("ambiguous user")
				}
				if raw == d.rawSelf && uid != d.self {
					return nil, ErrTransferAccountMismatch
				}
				d.reverse[uid] = raw
			}
			d.users[raw] = uid
		}
		for i, gid := range gids {
			if gid == "" {
				continue
			}
			if !validID(gid) || (reverse[gid] != "" && reverse[gid] != g[i]) {
				return nil, v1Unmapped("ambiguous group")
			}
			reverse[gid], mapped[g[i]] = g[i], gid
		}
		users, groups = users[len(u):], groups[len(g):]
	}
	return mapped, nil
}

// Build once per phone database, then stream the reader's batches in order.
// Empty owner values are deliberate exclusions, never fallback local IDs.
func (m *PhoneTransferManager) v1IdentityMapper(ctx context.Context, rawSelf model.ID, owners []model.ID) (func(context.Context, []TransferMessageEntry) ([]TransferMessageEntry, error), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	m.mu.Lock()
	api, ok := m.api.(v1MobileResolver)
	self, rawUID, cloud, store := m.selfID, m.rawUID, m.sendToMeID, m.store
	m.mu.Unlock()
	if !ok || store == nil {
		return nil, ErrTransferPipelineIncomplete
	}
	if !validV1MobileID(rawSelf) || !validID(self) || (rawUID != "" && rawUID != rawSelf) || store.Owner() != self {
		return nil, ErrTransferAccountMismatch
	}
	if err := store.VerifyAccount(self); err != nil {
		return nil, err
	}
	if z, ok := api.(*zaloTransferAPI); ok {
		if z == nil || z.c == nil || z.c.SelfID() != self {
			return nil, ErrTransferAccountMismatch
		}
		cloud = cloudOfMeUID(z.c)
	}
	d := &v1IdentityTable{api: api, rawSelf: rawSelf, self: self, owners: make(map[model.ID]model.ID, len(owners)), users: make(map[model.ID]model.ID), reverse: make(map[model.ID]model.ID)}
	if s, ok := store.(*archiveTransferStore); ok {
		d.archive = s.a
	}
	users := []model.ID{rawSelf}
	var groups []model.ID
	for _, id := range owners {
		if len(id) < 2 || (id[0] != 'u' && id[0] != 'g') || !validV1MobileID(id[1:]) {
			return nil, v1Unmapped("conversation owner")
		}
		if _, seen := d.owners[id]; seen {
			continue
		}
		d.owners[id] = ""
		if id[0] == 'g' {
			groups = append(groups, id[1:])
		} else if id[1:] != rawSelf {
			users = append(users, id[1:])
		}
	}
	gids, err := d.resolve(ctx, users, groups)
	if err != nil {
		return nil, err
	}
	if d.users[rawSelf] == "" {
		return nil, v1Unmapped("backup owner")
	}
	var joined map[model.ID]bool
	var hidden hiddenSnapshot
	if len(gids) > 0 {
		joined, err = api.V1Membership(ctx)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil || joined == nil {
			return nil, &TransferError{Code: TransferErrNetwork, Message: "V1: group membership unavailable", Err: err}
		}
		if d.archive != nil {
			if err := d.archive.readSetting(hiddenKey, &hidden); err != nil {
				return nil, err
			}
		}
	}
	for id := range d.owners {
		raw := id[1:]
		if id[0] == 'g' {
			pc := gids[raw]
			if pc != "" && joined[pc] && !hidden.Threads[pc] {
				d.owners[id] = pc
			}
			continue
		}
		pc := d.users[raw]
		if raw == rawSelf {
			pc = normalizeUserID(cloud)
		}
		if !validID(pc) || pc == self {
			return nil, v1Unmapped("direct conversation")
		}
		d.owners[id] = "u" + pc
	}
	return d.mapBatch, nil
}

// Keep untouched rich-message payloads byte-for-byte. Only the typed UID
// fields used by the PC importer are in the mobile namespace.
type v1IdentityLinks struct {
	extra     inbox.Extra
	contact   map[string]json.RawMessage
	contactID model.ID
}

func v1LinksFor(m *inbox.Message, collect func(model.ID)) *v1IdentityLinks {
	if m.Extra == "" || (!strings.Contains(m.Extra, `"mentions"`) && !strings.Contains(m.Extra, `"quote"`) && !strings.Contains(m.Extra, "recommened.")) {
		return nil
	}
	x := m.Details()
	links := &v1IdentityLinks{extra: x}
	for _, mention := range x.Mentions {
		collect(mention.UID)
	}
	if x.Quote != nil {
		collect(x.Quote.OwnerID)
	}
	if x.Type == model.MsgTypeContact {
		var card map[string]json.RawMessage
		if json.Unmarshal(x.Payload, &card) == nil {
			action := string(card["action"])
			if action == `"recommened.user"` || action == `"recommened.vip"` {
				links.contact = card
				if json.Unmarshal(card["params"], &links.contactID) == nil {
					collect(links.contactID)
				}
			}
		}
	}
	if len(x.Mentions) == 0 && x.Quote == nil && links.contact == nil {
		return nil
	}
	return links
}

func (l *v1IdentityLinks) mapped(users map[model.ID]model.ID) string {
	x := l.extra
	mentions := x.Mentions[:0]
	for _, m := range x.Mentions {
		if m.UID != "-1" {
			m.UID = users[m.UID]
		}
		if m.UID != "" {
			mentions = append(mentions, m)
		}
	}
	x.Mentions = mentions
	if x.Quote != nil {
		x.Quote.OwnerID = users[x.Quote.OwnerID]
	}
	if l.contact != nil {
		if id := users[l.contactID]; id != "" {
			l.contact["params"], _ = json.Marshal(id)
		} else {
			delete(l.contact, "params")
		}
		x.Payload, _ = json.Marshal(l.contact)
	}
	return x.Encode()
}

func (d *v1IdentityTable) mapBatch(ctx context.Context, entries []TransferMessageEntry) ([]TransferMessageEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var pending []model.ID
	queued := make(map[model.ID]bool)
	collect := func(id model.ID) {
		if _, ok := d.users[id]; !ok && !queued[id] && validV1MobileID(id) {
			queued[id] = true
			pending = append(pending, id)
		}
	}
	var left map[model.ID]bool
	if d.archive != nil {
		left = d.archive.MembershipChanges()
	}
	links := make(map[int]*v1IdentityLinks)
	for i := range entries {
		entry := &entries[i]
		id, known := d.owners[entry.ThreadID]
		msg := &entry.Message
		if !known || (msg.ThreadID != "" && msg.ThreadID != entry.ThreadID.String()) {
			return nil, v1Unmapped("undeclared conversation")
		}
		if id == "" || left[id] {
			continue
		}
		if !entry.IsE2EE && entry.TTL == 0 && !msg.Transient && msg.Expires == 0 {
			collect(model.ID(msg.UID))
			if l := v1LinksFor(msg, collect); l != nil {
				links[i] = l
			}
		}
	}
	if len(pending) > 0 {
		if _, err := d.resolve(ctx, pending, nil); err != nil {
			return nil, err
		}
		// A user can leave a group during the network request.
		if d.archive != nil {
			for id, removed := range d.archive.MembershipChanges() {
				if removed {
					if left == nil {
						left = make(map[model.ID]bool)
					}
					left[id] = true
				}
			}
		}
	}
	// Validate the entire batch before modifying it. Keep the reader's
	// storage instead of allocating another message slice on every page.
	for i := range entries {
		entry, msg := &entries[i], &entries[i].Message
		id := d.owners[entry.ThreadID]
		if id != "" && !left[id] && !entry.IsE2EE && entry.TTL == 0 && !msg.Transient && msg.Expires == 0 && d.users[model.ID(msg.UID)] == "" {
			return nil, v1Unmapped("sender")
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n := 0
	for i := range entries {
		entry := &entries[i]
		id := d.owners[entry.ThreadID]
		if id == "" || left[id] {
			continue
		}
		msg := &entry.Message
		entry.ThreadID, msg.ThreadID = id, id.String()
		if !entry.IsE2EE && entry.TTL == 0 && !msg.Transient && msg.Expires == 0 {
			raw := model.ID(msg.UID)
			msg.Self, msg.UID = raw == d.rawSelf, d.users[raw].String()
			if l := links[i]; l != nil {
				msg.Extra = l.mapped(d.users)
			}
		}
		if i != n {
			entries[n] = *entry
		}
		n++
	}
	clear(entries[n:])
	return entries[:n], nil
}
