package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Transfer partitions carry opaque global identifiers. The local inbox uses
// decimal group IDs and "u" + a PC peer ID. Never interchange the namespaces.
type transferIdentityCache struct {
	mu            sync.Mutex
	users         map[string]model.ID
	groups        map[string]model.ID
	groupLoaded   time.Time
	groupRevision uint64
}

func (c *transferIdentityCache) rememberUser(global string, pc model.ID) {
	if global == "" || !validID(pc) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.users == nil {
		c.users = make(map[string]model.ID)
	}
	c.users[global] = pc
}

// The directory loader already reads every joined group on sign-in. Publish
// only a complete, immutable snapshot belonging to this transport.
func (c *transferIdentityCache) rememberGroups(groups map[string]model.ID) bool {
	return c.publishGroups(groups, nil)
}

func (c *transferIdentityCache) publishGroups(groups map[string]model.ID, expected *uint64) bool {
	// Duplicate global IDs are checked when the map is built. Also reject
	// the reverse collision, including duplicate "g42" and "42" wire rows.
	seen := make(map[model.ID]bool, len(groups))
	for global, id := range groups {
		if !validTransferGlobal(global) || !validID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	c.mu.Lock()
	if expected == nil || c.groupRevision == *expected {
		c.groups, c.groupLoaded = groups, time.Now()
		c.groupRevision++
	}
	c.mu.Unlock()
	return true
}

func (z *zaloTransferAPI) globalUsers(ctx context.Context, ids []model.ID) (map[string]model.ID, error) {
	if z == nil || z.c == nil || z.c.Profile == nil {
		return nil, errors.New("profile unavailable")
	}
	raw, err := z.c.Profile.EncryptGID(ctx, ids)
	if err != nil {
		return nil, err
	}
	var values map[string]model.ID
	if json.Unmarshal(decodeObject(raw), &values) != nil || values == nil {
		return nil, errors.New("invalid user partition response")
	}
	out := make(map[string]model.ID, len(ids))
	for _, pc := range ids {
		v := values[pc.String()]
		if validID(pc) && validTransferGlobal(v.String()) {
			out[pc.String()] = v
			z.identityCache.rememberUser(v.String(), pc)
		}
	}
	return out, nil
}

func validTransferGlobal(s string) bool {
	return s != "" && s != "0" && s != "-1" && len(s) <= 126 && !strings.ContainsAny(s, "\x00\r\n\t ")
}

func (z *zaloTransferAPI) SendToMePartition(ctx context.Context, pc model.ID) (string, error) {
	if !validID(pc) {
		return "", nil
	}
	values, err := z.globalUsers(ctx, []model.ID{pc})
	if err != nil {
		return "", err
	}
	if v := values[pc.String()]; !v.IsEmpty() {
		return "oneone/" + v.String(), nil
	}
	return "", errors.New("My Documents partition unavailable")
}

func (z *zaloTransferAPI) lookupGlobalUsers(ctx context.Context, ids []string) (map[string]model.ID, error) {
	out := make(map[string]model.ID, len(ids))
	seen := make(map[string]bool, len(ids))
	var pending []string
	z.identityCache.mu.Lock()
	for _, id := range ids {
		if !validTransferGlobal(id) || seen[id] {
			continue
		}
		seen[id] = true
		if pc := z.identityCache.users[id]; validID(pc) {
			out[id] = pc
		} else {
			pending = append(pending, id)
		}
	}
	z.identityCache.mu.Unlock()
	for batch := range slices.Chunk(pending, 100) {
		var raw json.RawMessage
		var err error
		for attempt := 0; attempt < 2; attempt++ {
			if err = ctx.Err(); err != nil {
				return out, err
			}
			raw, err = z.c.Profile.DecryptGID(ctx, batch)
			if err == nil {
				break
			}
		}
		if err != nil {
			return out, err
		}
		var values map[string]model.ID
		if json.Unmarshal(decodeObject(raw), &values) != nil || values == nil {
			return out, errors.New("invalid user mapping response")
		}
		for _, id := range batch {
			if pc := values[id]; validID(pc) {
				out[id] = pc
				z.identityCache.rememberUser(id, pc)
			}
		}
	}
	return out, nil
}

func groupTransferID(g model.GroupInfo) string {
	var info struct {
		GlobalID json.RawMessage `json:"globalId"`
	}
	if json.Unmarshal(g.Raw, &info) != nil || len(info.GlobalID) == 0 {
		return ""
	}
	// Preserve opaque strings and exact integer spelling. model.ID also
	// accepts arbitrary JSON literals, which are not usable group IDs.
	var global string
	if info.GlobalID[0] == '"' {
		if json.Unmarshal(info.GlobalID, &global) != nil || !validTransferGlobal(global) {
			return ""
		}
	} else if id := model.ID(info.GlobalID); validID(id) {
		global = id.String()
	}
	return global
}

// PC resolves group partitions from group info, never from the user endpoint.
// Absence from the current directory does not prove why a historical group
// is unavailable. Never guess a destination based on a title or a sender.
func (z *zaloTransferAPI) globalGroupDirectory(ctx context.Context) (map[string]model.ID, error) {
	return z.groupDirectorySince(ctx, 0)
}

func (z *zaloTransferAPI) groupDirectoryRevision() uint64 {
	z.identityCache.mu.Lock()
	defer z.identityCache.mu.Unlock()
	return z.identityCache.groupRevision
}

func (z *zaloTransferAPI) groupDirectorySince(ctx context.Context, refreshAfter uint64) (map[string]model.ID, error) {
	if z == nil || z.c == nil || z.c.Group == nil {
		return nil, errors.New("group directory unavailable")
	}
	z.identityCache.mu.Lock()
	cached, loaded := z.identityCache.groups, z.identityCache.groupLoaded
	revision := z.identityCache.groupRevision
	z.identityCache.mu.Unlock()
	if cached != nil && (refreshAfter == 0 || revision != refreshAfter) && time.Since(loaded) < 10*time.Minute {
		return cached, nil
	}
	raw, err := z.c.Group.ListV4(ctx)
	if err != nil {
		return nil, err
	}
	idx, ok := directory(raw)
	if !ok {
		return nil, errors.New("invalid group directory")
	}
	out := make(map[string]model.ID, len(idx))
	add := func(id string, g model.GroupInfo) bool {
		if !validID(model.ID(id)) {
			return false
		}
		global := groupTransferID(g)
		if global == "" {
			return false
		}
		if prior, ok := out[global]; ok && prior != model.ID(id) {
			out[global] = "" // ambiguous identities must never merge two groups
		} else {
			out[global] = model.ID(id)
		}
		return true
	}
	var missing []string
	for id, g := range idx {
		if !add(id, g) {
			missing = append(missing, id)
		}
	}
	slices.Sort(missing)
	for batch := range slices.Chunk(missing, 40) {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		req := make(map[string]string, len(batch))
		for _, id := range batch {
			req[id] = "0"
		}
		info, err := z.c.Group.GetMultiInfoV2(ctx, req)
		if err != nil {
			return out, err
		}
		for key, g := range info {
			id := groupInfoMapID(key, g).String()
			if id == "" {
				return nil, errors.New("inconsistent group metadata")
			}
			if _, requested := req[id]; requested {
				add(id, g)
			}
		}
	}
	if len(out) != len(idx) {
		return out, errors.New("incomplete active group directory")
	}
	if !z.identityCache.publishGroups(out, &revision) {
		return nil, errors.New("ambiguous active group directory")
	}
	// A simultaneous directory reload may have already published fresher data.
	z.identityCache.mu.Lock()
	latest := z.identityCache.groups
	z.identityCache.mu.Unlock()
	return latest, nil
}

func (z *zaloTransferAPI) ResolveGlobalGroupIDs(ctx context.Context, ids []string) (map[string]model.ID, error) {
	return z.resolveGroupsSince(ctx, ids, 0)
}

func (z *zaloTransferAPI) resolveGroupsSince(ctx context.Context, ids []string, since uint64) (map[string]model.ID, error) {
	m, err := z.groupDirectorySince(ctx, since)
	if err != nil {
		// A partial directory may be missing the second half of a collision.
		// Never expose it to an importer or a resumable archive repair.
		return nil, err
	}
	out := make(map[string]model.ID, len(ids))
	for _, id := range ids {
		if v := m[id]; validID(v) {
			out[id] = v
		}
	}
	return out, nil
}

// A group can include senders who were never direct contacts. Resolve
// their old phone IDs only for the page being read, outside the writer
// transaction and off the SDL thread. The already displayed cached slice
// remains immutable and offline history is always usable.
func (n *network) resolveHistorySenders(ctx context.Context, id model.ID, page []inbox.Message) []inbox.Message {
	if len(page) == 0 || !validID(id) || n == nil || n.c == nil {
		return page
	}
	m := existingPhoneTransferForNetwork(n)
	if m == nil {
		return page
	}
	z, ok := m.api.(*zaloTransferAPI)
	if !ok || z.c != n.c {
		return page
	}
	var pending []string
	for _, msg := range page {
		if !msg.Self && !validID(model.ID(msg.UID)) && validTransferGlobal(msg.UID) {
			pending = append(pending, msg.UID)
		}
	}
	if len(pending) == 0 {
		return page
	}
	req, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	mapped, _ := z.ResolveGlobalUserIDs(req, pending)
	if len(mapped) == 0 {
		return page
	}
	out := slices.Clone(page)
	for i, msg := range out {
		if pc, ok := mapped[msg.UID]; ok && validID(pc) {
			out[i].UID = pc.String()
			out[i].Self = pc == n.c.SelfID()
		}
	}
	return out
}
