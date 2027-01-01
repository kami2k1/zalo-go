package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	// zaloPCMaxUnreadBadge matches Zalo PC's maxCount: 5 for conversation row
	// and left navigation rail unread badges ("1".."5", then "5+").
	zaloPCMaxUnreadBadge uint64 = 5
)

type unreadBadgeKind uint8

const (
	unreadBadgeNone  unreadBadgeKind = iota // neither real incoming unread nor manual mark
	unreadBadgeDot                          // manual unread mark only (0 real incoming unread)
	unreadBadgeCount                        // real incoming unread messages ("1".."5", "5+")
)

func (k unreadBadgeKind) String() string {
	switch k {
	case unreadBadgeNone:
		return "none"
	case unreadBadgeDot:
		return "dot"
	case unreadBadgeCount:
		return "count"
	default:
		return "unknown"
	}
}

// unreadBadgeInfo separates manual unread marks (dot badge) from real incoming
// unread message counts ("1".."5", "5+" with exact count preserved separately),
// matching Zalo PC's UnreadDataManager and Badge component rules.
type unreadBadgeInfo struct {
	Kind       unreadBadgeKind
	Label      string
	ExactLabel string
	Count      uint64
	ManualMark bool
	Muted      bool
}

func (b unreadBadgeInfo) isUnread() bool { return b.Kind != unreadBadgeNone }

func formatUnreadBadgeCap(count, maxDisplay uint64) string {
	if count == 0 {
		return ""
	}
	if maxDisplay > 0 && count > maxDisplay {
		return strconv.FormatUint(maxDisplay, 10) + "+"
	}
	return strconv.FormatUint(count, 10)
}

func unreadBadgeFor(incoming uint64, manualMark, muted bool) unreadBadgeInfo {
	if incoming > 0 {
		return unreadBadgeInfo{
			Kind:       unreadBadgeCount,
			Label:      formatUnreadBadgeCap(incoming, zaloPCMaxUnreadBadge),
			ExactLabel: strconv.FormatUint(incoming, 10),
			Count:      incoming,
			ManualMark: manualMark,
			Muted:      muted,
		}
	}
	if manualMark {
		return unreadBadgeInfo{
			Kind:       unreadBadgeDot,
			ManualMark: true,
			Muted:      muted,
		}
	}
	return unreadBadgeInfo{Kind: unreadBadgeNone, Muted: muted}
}

type unreadMarkEntry struct {
	ID       model.ID
	CliMsgID string
	FromUID  model.ID
	TS       int64
	IsGroup  bool
}

type markSnapshot struct {
	ids        map[model.ID]bool
	entries    map[model.ID]unreadMarkEntry
	generation uint64
	err        error
}

type unreadNavSummary struct {
	RealMessages      uint64
	UnmutedMessages   uint64
	MutedMessages     uint64
	ManualOnlyThreads int
	UnreadThreads     int
	Badge             unreadBadgeInfo
}

// unreadState cleanly separates manual unread marks (AddUnreadMark /
// RemoveUnreadMark / GetUnreadMarks), real incoming unread counts, and
// cross-device OnClearUnread events with monotonic generation guarding.
type unreadState struct {
	manual     map[model.ID]unreadMarkEntry
	incoming   map[model.ID]uint64
	generation uint64
	synced     bool
	lastErr    error
}

func canonicalUnreadID(raw model.ID, isGroup bool) (model.ID, bool) {
	s := strings.TrimSpace(raw.String())
	if s == "" {
		return "", false
	}
	if isGroup {
		if strings.HasPrefix(s, "u") {
			return "", false
		}
		id := model.ID(model.ID(s).StripGroupPrefix())
		if !validID(id) {
			return "", false
		}
		return id, true
	}
	if strings.HasPrefix(s, "g") {
		return "", false
	}
	id := model.ID(strings.TrimPrefix(s, "u"))
	if !validID(id) {
		return "", false
	}
	return model.ID("u" + id.String()), true
}

func unreadMarkTarget(id model.ID, direct bool) (zalo.UnreadMarkTarget, error) {
	canon, ok := canonicalUnreadID(id, !direct)
	if !ok {
		return zalo.UnreadMarkTarget{}, errors.New("invalid unread mark conversation")
	}
	target := canon
	if direct {
		target = model.ID(strings.TrimPrefix(canon.String(), "u"))
	}
	return zalo.UnreadMarkTarget{TargetID: target, IsGroup: !direct}, nil
}

// addUnreadMark marks a conversation manually unread via ConvService.AddUnreadMark.
func addUnreadMark(ctx context.Context, c *zalo.Client, id model.ID, direct bool) error {
	if c == nil {
		return errors.New("zalo client unavailable")
	}
	target, err := unreadMarkTarget(id, direct)
	if err != nil {
		return err
	}
	_, err = c.Conv.AddUnreadMark(ctx, []zalo.UnreadMarkTarget{target})
	return err
}

// removeUnreadMark clears a manual unread mark via ConvService.RemoveUnreadMark.
// Clearing a manual unread mark MUST NEVER emit a MarkSeen read receipt to the peer.
func removeUnreadMark(ctx context.Context, c *zalo.Client, id model.ID, direct bool) error {
	if c == nil {
		return errors.New("zalo client unavailable")
	}
	target, err := unreadMarkTarget(id, direct)
	if err != nil {
		return err
	}
	_, err = c.Conv.RemoveUnreadMark(ctx, []zalo.UnreadMarkTarget{target})
	return err
}

// clearManualUnreadWithoutSeen removes the manual unread mark on the server
// without ever emitting a peer MarkSeen read receipt, and updates local state
// only after server ACK.
func clearManualUnreadWithoutSeen(ctx context.Context, c *zalo.Client, id model.ID, direct bool, store *inbox.Store, tracker *unreadState, received uint64, clearIncoming bool) error {
	canon, ok := canonicalUnreadID(id, !direct)
	if !ok {
		return errors.New("invalid unread mark conversation")
	}
	if err := removeUnreadMark(ctx, c, canon, direct); err != nil {
		return err
	}
	if tracker != nil {
		tracker.confirmManualMark(canon, false, clearIncoming)
	}
	if store != nil {
		store.ConfirmMark(canon, false, received)
	}
	return nil
}

func clearUnreadThreadID(ev event.ClearUnread) (model.ID, bool) {
	isGroup := ev.IsGroup || strings.HasPrefix(strings.TrimSpace(ev.ConvID.String()), "g")
	return canonicalUnreadID(ev.ConvID, isGroup)
}

func decodeUnreadMarkItem(raw json.RawMessage, isGroup bool) (unreadMarkEntry, bool) {
	var obj struct {
		ID       model.ID `json:"id"`
		CliMsgID string   `json:"cliMsgId"`
		FromUID  model.ID `json:"fromUid"`
		TS       int64    `json:"ts"`
	}
	if json.Unmarshal(raw, &obj) == nil && !obj.ID.IsEmpty() {
		canon, ok := canonicalUnreadID(obj.ID, isGroup)
		if !ok {
			return unreadMarkEntry{}, false
		}
		return unreadMarkEntry{
			ID:       canon,
			CliMsgID: obj.CliMsgID,
			FromUID:  obj.FromUID,
			TS:       obj.TS,
			IsGroup:  isGroup,
		}, true
	}
	var bare model.ID
	if json.Unmarshal(raw, &bare) == nil && !bare.IsEmpty() {
		canon, ok := canonicalUnreadID(bare, isGroup)
		if !ok {
			return unreadMarkEntry{}, false
		}
		return unreadMarkEntry{ID: canon, IsGroup: isGroup}, true
	}
	return unreadMarkEntry{}, false
}

func unreadMarkEntries(raw json.RawMessage) map[model.ID]unreadMarkEntry {
	var v struct {
		ConvsGroup []json.RawMessage `json:"convsGroup"`
		ConvsUser  []json.RawMessage `json:"convsUser"`
	}
	if json.Unmarshal(decodeObject(raw), &v) != nil || (v.ConvsGroup == nil && v.ConvsUser == nil) {
		return nil
	}
	entries := make(map[model.ID]unreadMarkEntry, len(v.ConvsGroup)+len(v.ConvsUser))
	for _, item := range v.ConvsGroup {
		if entry, ok := decodeUnreadMarkItem(item, true); ok {
			entries[entry.ID] = entry
		}
	}
	for _, item := range v.ConvsUser {
		if entry, ok := decodeUnreadMarkItem(item, false); ok {
			entries[entry.ID] = entry
		}
	}
	return entries
}

func unreadMarks(raw json.RawMessage) map[model.ID]bool {
	entries := unreadMarkEntries(raw)
	if entries == nil {
		return nil
	}
	ids := make(map[model.ID]bool, len(entries))
	for id := range entries {
		ids[id] = true
	}
	return ids
}

func (u *unreadState) addIncoming(id model.ID, delta uint64) {
	if delta == 0 || id.IsEmpty() {
		return
	}
	if u.incoming == nil {
		u.incoming = map[model.ID]uint64{}
	}
	u.incoming[id] += delta
}

func (u *unreadState) setIncoming(id model.ID, count uint64) {
	if id.IsEmpty() {
		return
	}
	if count == 0 {
		delete(u.incoming, id)
		return
	}
	if u.incoming == nil {
		u.incoming = map[model.ID]uint64{}
	}
	u.incoming[id] = count
}

func (u *unreadState) incomingCount(id model.ID) uint64 {
	return u.incoming[id]
}

func (u *unreadState) hasManualMark(id model.ID) bool {
	_, ok := u.manual[id]
	return ok
}

func (u *unreadState) markEntry(id model.ID) (unreadMarkEntry, bool) {
	entry, ok := u.manual[id]
	return entry, ok
}

func (u *unreadState) badge(id model.ID, muted bool) unreadBadgeInfo {
	return unreadBadgeFor(u.incoming[id], u.hasManualMark(id), muted)
}

func (u *unreadState) confirmManualMark(id model.ID, marked, clearIncoming bool) {
	if id.IsEmpty() {
		return
	}
	u.generation++
	if marked {
		if u.manual == nil {
			u.manual = map[model.ID]unreadMarkEntry{}
		}
		if _, exists := u.manual[id]; !exists {
			u.manual[id] = unreadMarkEntry{ID: id, IsGroup: !strings.HasPrefix(id.String(), "u")}
		}
		return
	}
	delete(u.manual, id)
	if clearIncoming {
		delete(u.incoming, id)
	}
}

// clearLocalRead clears real incoming unread messages when a conversation is
// opened locally without discarding an explicit manual unread mark.
func (u *unreadState) clearLocalRead(id model.ID) {
	delete(u.incoming, id)
}

// applyClearUnread processes a cross-device OnClearUnread event, clearing both
// incoming unread count and manual unread mark for the thread while bumping the
// generation so an older in-flight GetUnreadMarks response cannot restore it.
func (u *unreadState) applyClearUnread(ev event.ClearUnread) (model.ID, bool) {
	if !ev.HasMessageCursor() {
		return "", false
	}
	id, ok := clearUnreadThreadID(ev)
	if !ok {
		return "", false
	}
	u.generation++
	delete(u.incoming, id)
	delete(u.manual, id)
	return id, true
}

func (u *unreadState) applySnapshot(snap markSnapshot) bool {
	if snap.generation != u.generation {
		return false
	}
	if snap.err != nil || (snap.entries == nil && snap.ids == nil) {
		if snap.err != nil {
			u.lastErr = snap.err
		}
		return false
	}
	next := make(map[model.ID]unreadMarkEntry, len(snap.entries)+len(snap.ids))
	if snap.entries != nil {
		for id, entry := range snap.entries {
			next[id] = entry
		}
	} else {
		for id, enabled := range snap.ids {
			if enabled {
				next[id] = unreadMarkEntry{ID: id, IsGroup: !strings.HasPrefix(id.String(), "u")}
			}
		}
	}
	u.manual = next
	u.synced = true
	u.lastErr = nil
	return true
}

func (u *unreadState) navSummary(isHidden, isMuted func(model.ID) bool) unreadNavSummary {
	var sum unreadNavSummary
	seen := make(map[model.ID]bool, len(u.incoming)+len(u.manual))
	allManualMuted := true
	for id, count := range u.incoming {
		if count == 0 || (isHidden != nil && isHidden(id)) {
			continue
		}
		seen[id] = true
		sum.UnreadThreads++
		sum.RealMessages += count
		if isMuted != nil && isMuted(id) {
			sum.MutedMessages += count
		} else {
			sum.UnmutedMessages += count
		}
	}
	for id := range u.manual {
		if isHidden != nil && isHidden(id) {
			continue
		}
		if seen[id] {
			continue
		}
		sum.UnreadThreads++
		sum.ManualOnlyThreads++
		if isMuted == nil || !isMuted(id) {
			allManualMuted = false
		}
	}
	switch {
	case sum.UnmutedMessages > 0:
		sum.Badge = unreadBadgeFor(sum.UnmutedMessages, sum.ManualOnlyThreads > 0, false)
	case sum.RealMessages > 0:
		sum.Badge = unreadBadgeFor(sum.RealMessages, sum.ManualOnlyThreads > 0, true)
	case sum.ManualOnlyThreads > 0:
		sum.Badge = unreadBadgeFor(0, true, allManualMuted)
	default:
		sum.Badge = unreadBadgeInfo{Kind: unreadBadgeNone}
	}
	return sum
}

// unreadLastSeenInfo represents a server-side clearUnreadInfo entry returned by
// ConvService.GetLastSeen (/api/preloadconvers/get-last-seen, CORE-0164).
type unreadLastSeenInfo struct {
	ThreadID  model.ID
	LastMsgID model.ID
	IsGroup   bool
}

func decodeUnreadLastSeen(raw json.RawMessage) ([]unreadLastSeenInfo, error) {
	data := decodeObject(raw)
	if len(data) == 0 || data[0] != '{' {
		return nil, errors.New("invalid last-seen payload")
	}
	var env object
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, err
	}
	// Conv.GetLastSeen already checked the envelope. An empty success can
	// omit the list or provide null. Neither implies that a chat was read.
	if len(env) == 0 {
		return nil, nil
	}
	rawItems, ok := env["clearUnreadInfo"]
	if !ok {
		return nil, errors.New("missing clearUnreadInfo")
	}
	var items []object
	if err := json.Unmarshal(rawItems, &items); err != nil {
		return nil, err
	}
	out := make([]unreadLastSeenInfo, 0, len(items))
	for _, row := range items {
		kind, _ := parseFlexibleInt(row["type"])
		scope, _ := parseFlexibleInt(row["sct"])
		if kind == 2 && scope >= 1 && scope <= 3 {
			continue
		}
		rawID := model.ID(field(row, "idTo", "convId", "threadId"))
		isGroup := strings.HasPrefix(rawID.String(), "g")
		if g, ok := hiddenIsGroup(row); ok {
			isGroup = g
		} else if g := boardNumber(row, "isGroup", -1); g == 0 || g == 1 {
			isGroup = g == 1
		} else {
			var b bool
			if len(row["isGroup"]) > 0 && json.Unmarshal(row["isGroup"], &b) == nil {
				isGroup = b
			}
		}
		threadID, ok := canonicalUnreadID(rawID, isGroup)
		if !ok {
			continue
		}
		// Only lastMsgId is a clear-unread cursor. The event's own msgId
		// does not prove the conversation was opened on another device.
		lastMsgID := model.ID(field(row, "lastMsgId"))
		if !validID(lastMsgID) {
			continue
		}
		out = append(out, unreadLastSeenInfo{ThreadID: threadID, LastMsgID: lastMsgID, IsGroup: isGroup})
	}
	return out, nil
}

// fetchUnreadLastSeen calls ConvService.GetLastSeen (CORE-0164) in Zalo PC batches
// of up to 50 group and 50 direct IDs to hydrate cross-device clear-unread cursors.
func fetchUnreadLastSeen(ctx context.Context, c *zalo.Client, threadIDs []model.ID) ([]unreadLastSeenInfo, error) {
	items, _, err := fetchUnreadBatches(ctx, c, threadIDs)
	return items, err
}

// Keep both unconsumed lists, including the batch that failed. A successful
// batch can legitimately return no cursors, so rows alone cannot tell us
// which IDs have already been checked.
func fetchUnreadBatches(ctx context.Context, c *zalo.Client, threadIDs []model.ID) ([]unreadLastSeenInfo, []model.ID, error) {
	if c == nil {
		return nil, nil, errors.New("zalo client unavailable")
	}
	var groupIDs, userIDs []string
	seen := make(map[model.ID]bool, len(threadIDs))
	for _, raw := range threadIDs {
		isDirect := strings.HasPrefix(strings.TrimSpace(raw.String()), "u")
		canon, ok := canonicalUnreadID(raw, !isDirect)
		if !ok || seen[canon] {
			continue
		}
		seen[canon] = true
		if isDirect {
			userIDs = append(userIDs, strings.TrimPrefix(canon.String(), "u"))
		} else {
			groupIDs = append(groupIDs, canon.String())
		}
	}
	if len(groupIDs) == 0 && len(userIDs) == 0 {
		return nil, nil, nil
	}
	const maxBatch = 50
	var out []unreadLastSeenInfo
	for gi, ui := 0, 0; gi < len(groupIDs) || ui < len(userIDs); {
		gEnd := min(len(groupIDs), gi+maxBatch)
		uEnd := min(len(userIDs), ui+maxBatch)
		gSlice := groupIDs[gi:gEnd]
		if gSlice == nil {
			gSlice = []string{}
		}
		uSlice := userIDs[ui:uEnd]
		if uSlice == nil {
			uSlice = []string{}
		}
		raw, err := c.Conv.GetLastSeen(ctx, map[string]any{
			"group":  gSlice,
			"oneone": uSlice,
		})
		var batch []unreadLastSeenInfo
		if err == nil {
			batch, err = decodeUnreadLastSeen(raw)
		}
		if err != nil {
			pending := make([]model.ID, 0, len(groupIDs)-gi+len(userIDs)-ui)
			for _, id := range groupIDs[gi:] {
				pending = append(pending, model.ID(id))
			}
			for _, id := range userIDs[ui:] {
				pending = append(pending, model.ID("u"+id))
			}
			return out, pending, err
		}
		requested := make(map[model.ID]bool, len(gSlice)+len(uSlice))
		for _, id := range gSlice {
			requested[model.ID(id)] = true
		}
		for _, id := range uSlice {
			requested[model.ID("u"+id)] = true
		}
		for _, item := range batch {
			if requested[item.ThreadID] {
				out = append(out, item)
			}
		}
		gi, ui = gEnd, uEnd
	}
	return out, nil, nil
}

// applyLastSeen clears real incoming unread counts for threads whose latest
// local message ID has already been seen on another device (without clearing an
// explicit manual unread mark).
func (u *unreadState) applyLastSeen(items []unreadLastSeenInfo, latestMsgID func(model.ID) string) int {
	cleared := 0
	for _, item := range items {
		if u.incoming[item.ThreadID] == 0 {
			continue
		}
		if latestMsgID != nil {
			latest := latestMsgID(item.ThreadID)
			if latest != "" && !reachedMessage(item.LastMsgID.String(), latest) {
				continue
			}
		}
		delete(u.incoming, item.ThreadID)
		cleared++
	}
	return cleared
}

func (n *network) refreshMarks() {
	if n == nil || n.markResults != nil || n.c == nil || n.wg == nil || connectionDown.Load() {
		return
	}
	out := make(chan markSnapshot, 1)
	n.markResults = out
	generation := n.markGeneration
	baseCtx := n.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(baseCtx, 12*time.Second)
		defer cancel()
		res := markSnapshot{generation: generation}
		raw, err := n.c.Conv.GetUnreadMarks(ctx)
		if err != nil {
			res.err = err
		} else if entries := unreadMarkEntries(raw); entries != nil {
			res.entries = entries
			res.ids = make(map[model.ID]bool, len(entries))
			for id := range entries {
				res.ids[id] = true
			}
		} else {
			res.err = errors.New("invalid unread marks payload")
		}
		out <- res
	})
}

// suggestedConversation represents an entry from ConvService.ListSuggested
// (/api/suggestconvers/list, CORE-0169).
type suggestedConversation struct {
	ID      model.ID
	Name    string
	Avatar  string
	IsGroup bool
}

func decodeSuggestedConversations(raw json.RawMessage) ([]suggestedConversation, error) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, errors.New("empty suggested conversations payload")
	}
	var rows []object
	if json.Unmarshal(data, &rows) != nil {
		obj := boardObject(data)
		if obj == nil {
			return nil, errors.New("invalid suggested conversations payload")
		}
		for _, key := range []string{"list", "items", "convs", "conversations", "suggests", "data"} {
			if len(obj[key]) == 0 {
				continue
			}
			if json.Unmarshal(decodeObject(obj[key]), &rows) == nil && rows != nil {
				break
			}
		}
		if rows == nil {
			return nil, errors.New("missing suggested conversations list")
		}
	}
	seen := make(map[model.ID]bool, len(rows))
	out := make([]suggestedConversation, 0, len(rows))
	for _, row := range rows {
		rawID := model.ID(field(row, "id", "thread_id", "threadId", "convId", "groupId", "userId", "uid"))
		if rawID == "" {
			continue
		}
		isGroup := strings.HasPrefix(rawID.String(), "g") || field(row, "groupId") != ""
		if g, ok := hiddenIsGroup(row); ok {
			isGroup = g
		} else if g := boardNumber(row, "isGroup", -1); g == 0 || g == 1 {
			isGroup = g == 1
		} else {
			var b bool
			if len(row["isGroup"]) > 0 && json.Unmarshal(row["isGroup"], &b) == nil {
				isGroup = b
			}
		}
		canon, ok := canonicalUnreadID(rawID, isGroup)
		if !ok || seen[canon] {
			continue
		}
		seen[canon] = true
		out = append(out, suggestedConversation{
			ID:      canon,
			Name:    field(row, "displayName", "dName", "zaloName", "name", "title"),
			Avatar:  field(row, "avatar", "avt", "fullAvt"),
			IsGroup: isGroup,
		})
	}
	return out, nil
}

// fetchSuggestedConversations calls ConvService.ListSuggested (CORE-0169) and
// filters out any hidden conversation so hidden chats never leak into suggestions.
func fetchSuggestedConversations(ctx context.Context, c *zalo.Client, excludeHidden func(model.ID) bool) ([]suggestedConversation, error) {
	if c == nil {
		return nil, errors.New("zalo client unavailable")
	}
	raw, err := c.Conv.ListSuggested(ctx)
	if err != nil {
		return nil, err
	}
	items, err := decodeSuggestedConversations(raw)
	if err != nil {
		return nil, err
	}
	if excludeHidden == nil {
		excludeHidden = hiddenChat
	}
	filtered := items[:0]
	for _, item := range items {
		if excludeHidden(item.ID) {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered, nil
}

// markFolderRead marks every unread conversation in the active folder
// (other == false -> Ưu tiên, other == true -> Khác) as read.
func markFolderRead(other bool) int {
	if groups == nil {
		if other {
			return 0
		}
		cleared := 0
		for i := range people {
			if people[i].pending {
				people[i].pending = false
				cleared++
			}
		}
		if cleared > 0 {
			notice("Đã đánh dấu tất cả là đã đọc")
		} else {
			notice("Không có tin nhắn chưa đọc")
		}
		return cleared
	}
	cleared := 0
	for i, r := range groups.rows {
		if r.Left || hiddenChat(r.ID) {
			continue
		}
		if groups.otherChat(r.ID) != other {
			continue
		}
		isRowUnread := r.Unread > 0 || r.MarkOnly || (i < len(people) && people[i].pending)
		if !isRowUnread {
			continue
		}
		cleared++
		if local != nil {
			local.exec("UPDATE threads SET unread=0 WHERE id=?", i)
		} else if online != nil {
			online.submit(operation{action: "markRead", id: r.ID, direct: r.Direct, received: r.Received})
			if groups.store != nil {
				groups.store.Mark(i, false)
			}
		} else if groups.store != nil {
			groups.store.Mark(i, false)
		}
		if i < len(people) {
			people[i].pending = false
		}
	}
	if local != nil && cleared > 0 {
		local.reload()
	} else if groups != nil {
		if groups.store != nil {
			groups.refresh()
		}
		groups.filter()
	}
	if cleared > 0 {
		notice("Đã đánh dấu tất cả là đã đọc")
	} else {
		notice("Không có tin nhắn chưa đọc")
	}
	return cleared
}

func (n *network) canReconcileUnread(r inbox.Row) bool {
	return !r.MarkOnly && !r.Left && !r.Blocked && !r.IsE2EE && !r.LastE2EE && !r.IsOA && !isCloudOfMeThread(n.c, r.ID)
}

// Check recent incoming previews as well as saved badges. A failure to load
// read cursors must never turn into "all read" or discard a valid preview.
func (n *network) unreadReconcileIDs(rows []inbox.Row, order []int) []model.ID {
	var ids, previews []model.ID
	for _, i := range order {
		r := rows[i]
		if !n.canReconcileUnread(r) {
			continue
		}
		if r.Unread > 0 {
			ids = append(ids, r.ID)
		} else if len(previews) < 200 && !r.LastSelf && r.LastClientID != "" && !r.LastSkipUnread && !r.LastRecalled {
			previews = append(previews, r.ID)
		}
	}
	return append(ids, previews...)
}

func (n *network) reconcileStoredUnread(s *inbox.Store) error {
	return n.lookupUnreadCursors(s, false)
}
