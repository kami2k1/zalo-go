package desktop

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	_ "golang.org/x/image/webp"
	"golang.org/x/text/unicode/norm"
	"zalo-go/internal/inbox"
	photocodec "zalo-go/internal/photo"
)

var profileName, profileAvatar string

type profile struct {
	name, avatar string
	force        bool
}

const (
	profileLoadMaxAttempts = 3
	avatarTargetSize       = 96
	avatarNotifCPUSize     = 52
	avatarNotifCPULimit    = 16
	avatarMaxDim           = 2048
	avatarMaxPixels        = 4 << 20 // 2048x2048
	avatarMaxBytes         = 4 << 20 // 4 MiB valid high-res avatar cap
	previewMaxDim          = 4096
	previewMaxOutDim       = 1600
	previewMaxOutPixels    = 720 * 720 // preserve long screenshots within the original square texture budget
	previewMaxPixels       = 8 << 20   // larger stills use the serialized full-photo path
	previewMaxBytes        = 4 << 20   // normal limit, also bounds a single animation poster
	previewMaxTotalPixels  = 3 << 20   // retained cache, excluding the working set required to draw the viewport
	avatarFailureLimit     = 128
	avatarOwnerLimit       = 1024
	avatarTextureLimit     = 48
	previewTextureLimit    = 24
	avatarMaxRetries       = 3
	avatarRetryBase        = 2 * time.Second
	avatarRetryMax         = 5 * time.Minute
)

func loadProfile(ctx context.Context, c *zalo.Client, s *inbox.Store, out chan<- profile) {
	var me *model.AccountInfo
	var e error
	for attempt := 1; attempt <= profileLoadMaxAttempts; attempt++ {
		req, cancel := context.WithTimeout(ctx, 12*time.Second)
		me, e = c.Profile.GetMe(req)
		cancel()
		if e == nil && me != nil {
			break
		}
		if attempt == profileLoadMaxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(attempt) * time.Second):
		}
	}
	if e == nil && me != nil && (me.UID == "" || me.UID == c.SelfID()) {
		name := me.DisplayName
		if name == "" {
			name = me.ZaloName
		}
		select {
		case out <- profile{name: name, avatar: sanitizeAvatarURL(me.Avatar)}:
			wakeUI()
		case <-ctx.Done():
			return
		}
	}
	// Metadata is paged and released before requesting the next batch.
	seen := make(map[model.ID]bool)
	self := c.SelfID()
	for page := 1; page <= 40; page++ {
		req, cancel := context.WithTimeout(ctx, 15*time.Second)
		friends, err := c.Profile.GetFriends(req, page, 100, 0)
		cancel()
		if err != nil {
			return
		}
		prev := len(seen)
		for _, f := range friends {
			if f.UID == "" || f.UID == "0" || f.UID == self || seen[f.UID] {
				continue
			}
			seen[f.UID] = true
			name := f.DisplayName
			if name == "" {
				name = f.ZaloName
			}
			avt := sanitizeAvatarURL(f.Avatar)
			if f.LastAction > 0 {
				seedPeerLastOnline(f.UID, f.LastAction)
			}
			ingestPeerRawFlags(f.UID, f.Raw)
			if f.IsBlocked != 0 {
				contactRelations.setBlocked(f.UID, true)
				setPeerBlockedMeta(f.UID, true)
				s.RemoveFriend(f.UID)
				s.SetBlocked("u"+f.UID, true)
				continue
			}
			s.DescribeFriend(f.UID, name, avt)
			s.SetBlocked("u"+f.UID, false)
			cardName := strings.TrimSpace(f.ZaloName)
			if cardName == "" {
				cardName = name
			}
			phone, _ := normalizePhoneTarget(strings.Join(strings.Fields(f.PhoneNumber), ""))
			s.SetFriendDetails(f.UID, cardName, phone, sanitizeProfileURL(f.Cover))
		}
		if len(friends) < 100 || prev == len(seen) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(600 * time.Millisecond):
		}
	}
}
func formatPreloadCursorKey(id model.ID) string {
	s := strings.TrimSpace(id.String())
	if s == "" || s == "0" {
		return ""
	}
	if strings.HasPrefix(s, "u") {
		bare := strings.TrimPrefix(s, "u")
		if bare == "" || bare == "0" {
			return ""
		}
		return bare + "_0"
	}
	bare := strings.TrimSpace(id.StripGroupPrefix())
	if bare == "" || bare == "0" {
		return ""
	}
	return bare + "_1"
}

type preloadCursorEntry struct {
	key     string
	msgID   string
	cloudID string
	at      int64
}

// The renderer's max_preload_msg limits the request, not local gap recovery
// (PC 26.12.20 compact-app-pc.pretty.js:205589-205648, 372379, 654268).
const maxPreloadCursors = 40

type preloadSnapshot struct {
	wire, local map[string]string
	store       *inbox.Store
	archive     *archive
	ctx         context.Context
}

// Phone history can contain a run of local placeholders. Walk at most the
// previous half-page on the (thread, ts) index; do not page through an entire
// archive during login. A missing anchor triggers the ordinary cold fetch.
const maxCursorLookbehind = 16

func (a *archive) serverMessageBefore(ctx context.Context, id model.ID, head inbox.Message) (inbox.Message, error) {
	rows, err := a.windowLimit(ctx, id, head, false, maxCursorLookbehind)
	if err != nil {
		return inbox.Message{}, err
	}
	for _, m := range rows {
		if m.ID == "" || m.ID == "0" || len(m.ID) > 128 || m.Transient || m.Expired || m.Expires != 0 || m.Recalled ||
			m.ThreadID != id.String() || m.HasProvisionalID() || inbox.IsProvisionalID(m.GlobalID, "", "") {
			continue
		}
		if m.GlobalID == "0" || len(m.GlobalID) > 128 {
			m.GlobalID = ""
		}
		return m, nil
	}
	return inbox.Message{}, nil
}

func (p preloadSnapshot) before(id model.ID) string {
	key := formatPreloadCursorKey(id)
	if mid, known := p.local[key]; known || p.local == nil || key == "" {
		return mid
	}
	// The directory scan can still be running when HTTP returns. Resolve a
	// cold thread before its incoming preview advances the archive head.
	id = model.ID(id.StripGroupPrefix())
	var mid string
	if p.store != nil {
		mid = p.store.ReplayCursor(id)
		if inbox.IsProvisionalID(mid, "", "") {
			mid = ""
		}
	}
	if mid == "" && p.archive != nil && p.ctx.Err() == nil {
		if page, err := p.archive.windowLimit(p.ctx, id, inbox.Message{}, false, 1); err == nil && len(page) == 1 {
			m := page[0]
			if m.HasProvisionalID() || inbox.IsProvisionalID(m.GlobalID, "", "") {
				m, _ = p.archive.serverMessageBefore(p.ctx, id, m)
			}
			if !m.Transient && !m.Expired && m.Expires == 0 && !m.Recalled {
				mid = m.GlobalMsgID()
			}
		}
	}
	p.local[key] = mid
	return mid
}

func preloadLastMsgCursors(ctx context.Context, s *inbox.Store, a *archive) preloadSnapshot {
	byKey := make(map[string]preloadCursorEntry)
	record := func(id model.ID, msgID, cloudID string, at int64) {
		key := formatPreloadCursorKey(id)
		msgID = strings.TrimSpace(msgID)
		cloudID = strings.TrimSpace(cloudID)
		if cloudID == "" || cloudID == "0" || len(cloudID) > 128 {
			cloudID = msgID
		}
		if key == "" || msgID == "" || msgID == "0" || len(msgID) > 128 || inbox.IsProvisionalID(cloudID, "", "") {
			return
		}
		if cur, exists := byKey[key]; exists {
			if at < cur.at || (at == cur.at && compareMID(cloudID, cur.cloudID) <= 0) {
				return
			}
		}
		byKey[key] = preloadCursorEntry{key: key, msgID: msgID, cloudID: cloudID, at: at}
	}
	if s != nil {
		rows, _, _ := s.Snapshot(nil, nil)
		for _, r := range rows {
			if r.ID != "" && r.LastID != "" && !r.LastTransient && !r.LastRecalled && !r.LastE2EE &&
				!inbox.IsProvisionalID(r.LastID, r.LastClientID, r.LastGlobalID) &&
				!a.DocumentHidden(r.ID, r.LastID, r.LastClientID, r.LastSenderID.String(), r.LastSelf) {
				record(r.ID, r.LastID, r.LastGlobalID, r.At)
			}
		}
	}
	if a != nil && a.reader() != nil && a.aead != nil {
		rows, err := a.reader().QueryContext(ctx,
			"SELECT k.thread,k.identity,h.mid,h.ts,h.body FROM thread_keys k JOIN history h ON h.seq=(SELECT seq FROM history WHERE thread=k.thread AND hidden=0 ORDER BY ts DESC,mid DESC LIMIT 1) ORDER BY h.ts DESC LIMIT ?",
			maxPreloadCursors,
		)
		if err == nil {
			var pending []inbox.Message
			for rows.Next() {
				var tag, encID, mid, body []byte
				var ts int64
				if rows.Scan(&tag, &encID, &mid, &ts, &body) != nil {
					break
				}
				rawID, decErr := a.aead.Open(nil, nil, encID, tag)
				if decErr != nil {
					continue
				}
				id := model.ID(rawID)
				clear(rawID)
				if !hmac.Equal(a.tag(id.String())[:12], tag) {
					continue
				}
				rawMsg, decErr := a.aead.Open(nil, nil, body, append(tag[:len(tag):len(tag)], mid...))
				if decErr != nil {
					continue
				}
				var m inbox.Message
				unmarshalErr := json.Unmarshal(rawMsg, &m)
				clear(rawMsg)
				if unmarshalErr != nil {
					continue
				}
				if m.Transient || m.Expired || m.Expires != 0 || m.Recalled || m.ThreadID != "" && m.ThreadID != id.String() {
					continue
				}
				if m.HasProvisionalID() || inbox.IsProvisionalID(m.GlobalID, "", "") || a.hiddenHistoryRow(id, m) {
					pending = append(pending, inbox.Message{ThreadID: id.String(), ID: m.ID, At: ts})
					continue
				}
				record(id, m.ID, m.GlobalID, max(ts, m.At))
			}
			// Release the reader before asking for preceding rows. A small
			// read pool can be shared with the asynchronous directory scan.
			rows.Close()
			for _, head := range pending {
				id := model.ID(head.ThreadID)
				if m, e := a.serverMessageBefore(ctx, id, head); e == nil && m.ID != "" {
					record(id, m.ID, m.GlobalID, m.At)
				}
			}
		}
	}
	snapshot := preloadSnapshot{wire: make(map[string]string), local: make(map[string]string, len(byKey)), store: s, archive: a, ctx: ctx}
	entries := make([]preloadCursorEntry, 0, len(byKey))
	for _, e := range byKey {
		entries = append(entries, e)
		// ReceiveNewMsg caches payload.msgId for threadIdLocalMsgId
		// (205589-205625). Cloud history alone paginates using globalMsgId.
		snapshot.local[e.key] = e.cloudID
	}
	slices.SortStableFunc(entries, func(a, b preloadCursorEntry) int {
		if a.at > b.at {
			return -1
		}
		if a.at < b.at {
			return 1
		}
		return strings.Compare(a.key, b.key)
	})
	if len(entries) > maxPreloadCursors {
		entries = entries[:maxPreloadCursors]
	}
	for _, e := range entries {
		snapshot.wire[e.key] = e.msgID
	}
	return snapshot
}

func preload(ctx context.Context, c *zalo.Client, s *inbox.Store) bool {
	return preloadWithArchive(ctx, c, s, nil)
}

func preloadWithArchive(ctx context.Context, c *zalo.Client, s *inbox.Store, a *archive) bool {
	if c == nil || c.Conv == nil {
		return false
	}
	req, cancel := context.WithTimeout(ctx, 16*time.Second)
	defer cancel()
	cursors := preloadLastMsgCursors(req, s, a)
	data, e := c.Conv.GetLastMsgs(req, cursors.wire)
	if e != nil {
		return false
	}
	result := applyPreviewsSnapshot(data, c.SelfID(), cloudOfMeUID(c), s, cursors)
	result.dispatchReactionReads(req, c)
	return result.valid
}
func jsonRawTruthy(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == "true" || s == "1" || s == `"1"` || s == `"true"`
}

func resolvePreviewDirectThread(peer, self, sendToMe model.ID, mine bool) model.ID {
	raw := model.ID(strings.TrimPrefix(strings.TrimSpace(peer.String()), "u"))
	if raw == "" || raw == "0" {
		if !mine {
			return ""
		}
		if sendToMe != "" && sendToMe != "0" {
			return model.ID("u" + sendToMe.String())
		}
		if self != "" && self != "0" {
			return model.ID("u" + self.String())
		}
		return ""
	}
	if (self != "" && raw == self) || (sendToMe != "" && raw == sendToMe) {
		if sendToMe != "" && sendToMe != "0" {
			return model.ID("u" + sendToMe.String())
		}
		if self != "" && self != "0" {
			return model.ID("u" + self.String())
		}
	}
	return model.ID("u" + raw.String())
}

func applyPreviews(raw json.RawMessage, self model.ID, s *inbox.Store) {
	applyPreviewsWithCloud(raw, self, "", s)
}

func applyPreviewsWithCloud(raw json.RawMessage, self, sendToMe model.ID, s *inbox.Store) {
	applyPreviewsAfter(raw, self, sendToMe, s, nil)
}
func applyPreviewsAfter(raw json.RawMessage, self, sendToMe model.ID, s *inbox.Store, cursors map[string]string) (result previewResult) {
	return applyPreviewsSnapshot(raw, self, sendToMe, s, preloadSnapshot{local: cursors})
}

func applyPreviewsSnapshot(raw json.RawMessage, self, sendToMe model.ID, s *inbox.Store, cursors preloadSnapshot) (result previewResult) {
	var batch struct {
		AllMsgs        []model.Message
		GroupMsgs      []model.Message
		Msgs           []model.Message
		PageMsgs       []model.Message
		Seens          []json.RawMessage
		Delivereds     []json.RawMessage
		GroupSeens     []json.RawMessage
		ClearReactions []json.RawMessage `json:"clearUnreadsReact"`
		ClearUnreads   []struct {
			IDTo      model.ID        `json:"idTo"`
			IsGroup   json.RawMessage `json:"isGroup"`
			LastMsgID model.ID        `json:"lastMsgId"`
			Type      json.RawMessage `json:"type"`
			Scope     json.RawMessage `json:"sct"`
		} `json:"clearUnreads"`
	}
	data := bytes.TrimSpace(decodeObject(raw))
	if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, &batch) != nil {
		return
	}
	result.valid = true
	result.groups = make(map[model.ID]string)
	for _, row := range batch.ClearReactions {
		if read, ok := event.DecodeReactionRead(row); ok {
			result.reactionReads = append(result.reactionReads, read)
		}
	}
	for _, cu := range batch.ClearUnreads {
		updateType, _ := parseFlexibleInt(cu.Type)
		scope, _ := parseFlexibleInt(cu.Scope)
		if updateType == 2 && scope >= 1 && scope <= 3 {
			// PC routes these to subchat-specific seen handlers. Their message
			// watermark must not clear the parent conversation's unread state.
			continue
		}
		rawID := strings.TrimSpace(cu.IDTo.String())
		if rawID == "" || rawID == "0" {
			continue
		}
		isGrp := jsonRawTruthy(cu.IsGroup) || strings.HasPrefix(rawID, "g")
		var tid model.ID
		if isGrp {
			tid = model.ID(model.ID(rawID).StripGroupPrefix())
		} else {
			tid = resolvePreviewDirectThread(model.ID(rawID), self, sendToMe, true)
		}
		if tid != "" && tid != "0" && validID(cu.LastMsgID) {
			s.ClearUnreadUpTo(tid, cu.LastMsgID.String())
		}
	}
	for i := range batch.GroupMsgs {
		batch.GroupMsgs[i].IsGroup = true
	}
	type previewMessage struct {
		message model.Message
		page    bool
	}
	items := make([]previewMessage, 0, len(batch.AllMsgs)+len(batch.GroupMsgs)+len(batch.Msgs)+len(batch.PageMsgs))
	for _, list := range [][]model.Message{batch.AllMsgs, batch.GroupMsgs, batch.Msgs} {
		for _, m := range list {
			items = append(items, previewMessage{message: m})
		}
	}
	// PC preProcessChatMsgsFromServer also includes pageMsgs in the preload
	// batch and identifies them as direct OA conversations, never groups.
	for _, m := range batch.PageMsgs {
		m.IsGroup = false
		items = append(items, previewMessage{message: m, page: true})
	}
	slices.SortStableFunc(items, func(a, b previewMessage) int {
		if a.message.TimestampMS < b.message.TimestampMS {
			return -1
		}
		if a.message.TimestampMS > b.message.TimestampMS {
			return 1
		}
		return 0
	})
	previews := s.NewPageReplay(100 * time.Millisecond)
	for _, item := range items {
		m := item.message
		if m.MsgID == "" || m.IsE2EE {
			continue
		}
		if m.MsgType == model.MsgTypeDelete {
			if !m.IsGroup && sendToMe != "" && (m.UIDFrom == "0" || m.UIDFrom == self) && resolvePreviewDirectThread(m.IDTo, self, sendToMe, true) == "u"+sendToMe {
				s.ApplyDocumentDelete("u"+sendToMe, m)
			}
			continue
		}
		mine := m.UIDFrom == "0" || self != "" && m.UIDFrom == self
		id := m.IDTo
		if m.IsGroup {
			var key struct{ MsgKey model.ID }
			if json.Unmarshal(m.Raw, &key) == nil && strings.HasPrefix(key.MsgKey.String(), "g") {
				id = key.MsgKey
			}
		}
		if !m.IsGroup && !strings.HasPrefix(id.String(), "g") {
			peer := m.IDTo
			if !mine {
				peer = m.UIDFrom
			}
			id = resolvePreviewDirectThread(peer, self, sendToMe, mine)
			if id == "" {
				continue
			}
		}
		if id == "" || id == "0" {
			continue
		}
		if item.page && id != "u"+sendToMe && (sendToMe != "" || id != "u"+self) {
			s.SetOAFlags(id, true, false)
		}
		if m.MsgType == model.MsgTypeUndo {
			var u struct{ GlobalMsgID model.ID }
			if json.Unmarshal(m.RawContent, &u) == nil && !u.GlobalMsgID.IsEmpty() {
				s.Recall(id, u.GlobalMsgID)
			}
			continue
		}
		ev := event.GroupMessage{GroupID: id, Message: m, IsSelf: mine}
		if cursors.local != nil && !item.page {
			result.received++
			cursor := cursors.before(id)
			mid := m.GlobalMsgID.String()
			if mid == "" || mid == "0" {
				mid = m.MsgID.String()
			}
			if previews.Preview(ev, cursor, true) && (cursor == "" || compareMID(mid, cursor) > 0) {
				result.added++
			}
			if m.IsGroup || strings.HasPrefix(id.String(), "g") {
				group := model.ID(id.StripGroupPrefix())
				if validID(group) && validID(model.ID(mid)) && compareMID(mid, result.groups[group]) > 0 {
					result.groups[group] = mid
				}
			}
		} else {
			previews.Preview(ev, "", false)
		}
	}
	previews.Publish()
	// The PC preloader forwards statusMap.seen and deliverProcessData along
	// with messages (724577). Apply them after insertion so a first-login
	// status also reaches the archive sink. Never clear our own unread here.
	for _, set := range []struct {
		items       []json.RawMessage
		group, seen bool
	}{{batch.Seens, false, true}, {batch.Delivereds, false, false}, {batch.GroupSeens, true, true}} {
		for _, raw := range set.items {
			r, ok := zalo.DecodeMessageReceipt(raw, self, set.group, set.seen)
			if !ok {
				continue
			}
			id := model.ID(r.ConvID.StripGroupPrefix())
			if !r.IsGroup {
				id = resolvePreviewDirectThread(r.ConvID, self, sendToMe, true)
			}
			if !validID(model.ID(strings.TrimPrefix(id.String(), "u"))) {
				continue
			}
			status := inbox.StatusDelivered
			if r.Seen {
				status = inbox.StatusSeen
			}
			s.ApplyReceipt(id, r.MsgID, r.CliMsgID, r.GlobalOnly, r.Timestamp, status)
		}
	}
	return result
}

type avatarRequest struct {
	url         string
	gen         uint64
	previewSide int             // optional physical size for small album tiles
	ctx         context.Context // optional per-request cancellation for media prefetch
}
type avatarResult struct {
	url         string
	gen         uint64
	previewSide int
	im          *image.NRGBA
	status      int // final HTTP response, zero for local images and transport errors
	permanent   bool
	nativeStill bool
	orientation uint8
}
type avatarFailure struct {
	attempts  int
	status    int
	retryAt   time.Time
	usedAt    time.Time
	permanent bool
	exhausted bool
}
type avatarOwner struct {
	url   string
	frame int
}
type avatarCPUEntry struct {
	im   *image.NRGBA
	used uint64
}

// avatarCache maps, texture uploads, and texture destruction belong strictly
// to the SDL main thread. Background workers only perform HTTP fetch and CPU
// image decode/resize into *image.NRGBA and never call SDL APIs.
type avatarCache struct {
	account          chan profile
	want             chan avatarRequest
	done             chan avatarResult
	pending          map[string]uint64
	failures         map[string]avatarFailure
	recentlyUsed     map[string]int
	owners           map[string]avatarOwner
	cpuMu            sync.Mutex
	cpuAvatars       map[string]avatarCPUEntry
	cpuSeq           uint64
	seq              uint64
	media            bool
	now              func() time.Time
	onFailed         func(url string, now time.Time) bool
	uploadFn         func(key, *image.NRGBA) *tex
	imageContext     context.Context
	savedPreview     savedPreviewBinding
	processing       processingPreview
	prefetch         imagePrefetchState
	foregroundImages map[string]imagePrefetchRequest
	previewViews     map[*sdlSubWindow]*previewView
	previewSides     map[string]int
	trimWhenHidden   bool
	previewPressure  bool
	previewMiss      bool
	previewRetryAt   time.Time
}

var photos *avatarCache

var avatarFallbackPalette = [...]uint32{
	0x0066ff,
	0x0fc3ff,
	0x37b361,
	0xeb5e00,
	0x5a2db4,
	0x6f3fcf,
	0xf31bc8,
}

func avatarWordInitial(word string) (rune, bool) {
	var nonLatin rune
	for _, r := range norm.NFD.String(word) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		switch r {
		case 'đ', 'Đ':
			return 'D', true
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return unicode.ToUpper(r), true
		}
		if nonLatin == 0 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			nonLatin = unicode.ToUpper(r)
		}
	}
	if nonLatin != 0 {
		return nonLatin, true
	}
	return 0, false
}

func avatarInitials(name string) string {
	words := strings.Fields(strings.TrimSpace(name))
	if len(words) == 0 {
		return "#"
	}
	var first, last rune
	firstIdx := -1
	for i, w := range words {
		if r, ok := avatarWordInitial(w); ok {
			first, firstIdx = r, i
			break
		}
	}
	if firstIdx < 0 {
		return "#"
	}
	for i := len(words) - 1; i > firstIdx; i-- {
		if r, ok := avatarWordInitial(words[i]); ok {
			last = r
			break
		}
	}
	if last != 0 {
		return string([]rune{first, last})
	}
	return string(first)
}

func avatarFallbackColor(uid string) uint32 {
	id := strings.TrimSpace(uid)
	id = strings.TrimPrefix(id, "u:")
	id = strings.TrimPrefix(id, "g:")
	id = strings.TrimPrefix(id, "u")
	id = strings.TrimPrefix(id, "g")
	if id == "" {
		return avatarFallbackPalette[0]
	}
	if strings.Trim(id, "0123456789") == "" {
		tail := id
		if len(tail) > 4 {
			tail = tail[len(tail)-4:]
		}
		if n, err := strconv.Atoi(tail); err == nil {
			return avatarFallbackPalette[n%len(avatarFallbackPalette)]
		}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return avatarFallbackPalette[int(h.Sum32())%len(avatarFallbackPalette)]
}

func drawFallbackAvatar(uid, name string, x, y, d int) {
	box(x, y, d, d, d/2, avatarFallbackColor(uid))
	initials := avatarInitials(name)
	if initials == "#" && strings.TrimSpace(name) == "" {
		ico("tab-contact", x+d/2, y+d/2, d/2, white)
		return
	}
	sz := max(11, d*36/100)
	center(x+d/2, y+d/2, sz, initials, white, 1)
}

func sanitizeAvatarURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if !avatarURL(raw) {
		return ""
	}
	return raw
}

func avatarURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(raw) > 2048 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range []string{
		"zadn.vn", "zdn.vn", "zalo.me", "zaloapp.com", "zalo.com", "zaloapp.vn", "zalo.cloud",
		"dlfl.me", "dlmd.me", "mdchat.me", "dlfl.vn", "dlfl.info", "flchat.vn", "pchat.vn",
	} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func avatarURLExpired(raw string, now time.Time) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ts, err := strconv.ParseInt(u.Query().Get("time"), 10, 64)
	return err == nil && ts > 1_000_000_000 && now.Unix() >= ts
}

func avatarDecode(data []byte) *image.NRGBA {
	if len(data) == 0 || len(data) > avatarMaxBytes {
		return nil
	}
	cfg, _, e := image.DecodeConfig(bytes.NewReader(data))
	if e != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > avatarMaxDim || cfg.Height > avatarMaxDim || int64(cfg.Width)*int64(cfg.Height) > avatarMaxPixels {
		return nil
	}
	src, _, e := image.Decode(bytes.NewReader(data))
	if e != nil {
		return nil
	}
	b := src.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > avatarMaxDim || b.Dy() > avatarMaxDim || int64(b.Dx())*int64(b.Dy()) > avatarMaxPixels {
		return nil
	}
	d := min(b.Dx(), b.Dy())
	crop := image.Rect(
		b.Min.X+(b.Dx()-d)/2,
		b.Min.Y+(b.Dy()-d)/2,
		b.Min.X+(b.Dx()-d)/2+d,
		b.Min.Y+(b.Dy()-d)/2+d,
	)
	im := scaleImageHighQuality(src, crop, avatarTargetSize, avatarTargetSize)
	if im == nil {
		return nil
	}
	for y := 0; y < avatarTargetSize; y++ {
		for x := 0; x < avatarTargetSize; x++ {
			k := y*im.Stride + x*4 + 3
			im.Pix[k] = uint8(int(im.Pix[k]) * int(roundAlpha(x, y, avatarTargetSize, avatarTargetSize, avatarTargetSize/2)) / 255)
		}
	}
	return im
}

func fetchImage(ctx context.Context, c *http.Client, raw string, media bool) *image.NRGBA {
	im, _ := fetchImageResult(ctx, c, raw, media)
	return im
}

func fetchImageResult(ctx context.Context, c *http.Client, raw string, media bool) (*image.NRGBA, bool) {
	return fetchImageSized(ctx, c, raw, media, 0, nil)
}

func fetchImageSized(ctx context.Context, c *http.Client, raw string, media bool, side int, nativeStill *bool) (*image.NRGBA, bool) {
	return fetchImageSizedStatus(ctx, c, raw, media, side, nativeStill, nil)
}

func fetchImageSizedStatus(ctx context.Context, c *http.Client, raw string, media bool, side int, nativeStill *bool, status *int) (*image.NRGBA, bool) {
	if status != nil {
		*status = 0
	}
	if !avatarURL(raw) && !(media && mediaURL(raw)) {
		return nil, true
	}
	if media {
		raw = photoCompatibilityURL(raw)
		cache := sessionPhotos(ctx)
		var local *savedPhotoTile
		if ctx != nil {
			local, _ = ctx.Value(savedPhotoOnly{}).(*savedPhotoTile)
		}
		if local != nil && cache.tile(ctx, raw) != local {
			return nil, true
		}
		if cache != nil {
			if data := cache.load(ctx, raw); len(data) > 0 {
				if im := decodePreviewContext(ctx, data, side, nativeStill); im != nil {
					return im, false
				}
			}
		}
		if local != nil {
			// A failed local read must neither restart HTTP nor repeat on
			// each paint. A subsequent Save As publishes a different ticket.
			if ctx.Err() == nil {
				local.disabled.Store(true)
			}
			return nil, true
		}
	}
	req, e := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if e != nil {
		return nil, true
	}
	resp, e := c.Do(req)
	if e != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if status != nil {
		*status = resp.StatusCode
	}
	if resp.StatusCode != 200 {
		transient := resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		return nil, !transient
	}
	var data []byte
	if media {
		data, e = readPhotoPreviewBody(resp.Body, resp.ContentLength)
	} else if resp.ContentLength > avatarMaxBytes {
		return nil, true
	} else {
		data, e = io.ReadAll(io.LimitReader(resp.Body, avatarMaxBytes+1))
	}
	if e != nil {
		return nil, e == errAttachmentTooLarge
	}
	if (!media && len(data) > avatarMaxBytes) || (media && len(data) > maxViewerBytes) {
		return nil, true
	}
	var im *image.NRGBA
	if media {
		im = decodePreviewContext(ctx, data, side, nativeStill)
	} else {
		im = avatarDecode(data)
	}
	if im == nil {
		return nil, true
	}
	return im, false
}

func imageRedirectPolicy(media bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > 2 || !avatarURL(req.URL.String()) && !(media && mediaURL(req.URL.String())) {
			return http.ErrUseLastResponse
		}
		return nil
	}
}

func startAvatars(ctx context.Context, wg *sync.WaitGroup) *avatarCache {
	return startImages(ctx, wg, false)
}
func startPreviews(ctx context.Context, wg *sync.WaitGroup) *avatarCache {
	return startImages(ctx, wg, true)
}

const previewWorkers = 4

func startImages(ctx context.Context, wg *sync.WaitGroup, media bool) *avatarCache {
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: imageRedirectPolicy(media)}
	return startImagesWithClient(ctx, wg, media, client, nil)
}
func startImagesWithClient(ctx context.Context, wg *sync.WaitGroup, media bool, client *http.Client, now func() time.Time) *avatarCache {
	a := &avatarCache{
		media:        media,
		account:      make(chan profile, 1),
		want:         make(chan avatarRequest, 16),
		done:         make(chan avatarResult, 6),
		pending:      map[string]uint64{},
		failures:     map[string]avatarFailure{},
		recentlyUsed: map[string]int{},
		owners:       map[string]avatarOwner{},
		now:          now,
		imageContext: ctx,
	}
	workers := 2
	if media {
		workers = previewWorkers
		a.want = make(chan avatarRequest, 32)
		a.done = make(chan avatarResult, 8)
	}
	for range workers {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case req := <-a.want:
					reqCtx := req.ctx
					if reqCtx == nil {
						reqCtx = ctx
					}
					if reqCtx.Err() != nil {
						if media && ctx.Err() == nil {
							wakeUI()
						}
						continue
					}
					var nativeStill bool
					var status int
					im, permanent := fetchImageSizedStatus(reqCtx, client, req.url, media, req.previewSide, &nativeStill, &status)
					if reqCtx.Err() != nil {
						if media && ctx.Err() == nil {
							wakeUI()
						}
						continue
					}
					if !media && im != nil {
						a.storeCPUAvatar(req.url, im)
					}
					select {
					case <-ctx.Done():
						return
					case a.done <- avatarResult{url: req.url, gen: req.gen, im: im, permanent: permanent, status: status, previewSide: req.previewSide, nativeStill: nativeStill, orientation: photocodec.SuppliedOrientation(reqCtx)}:
						wakeUI()
					}
				}
			}
		})
	}
	return a
}

var previews *avatarCache
var expandedPhoto string

func (a *avatarCache) clock() time.Time {
	if a != nil && a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *avatarCache) allowed(link string) bool {
	if link == "" {
		return false
	}
	if a.media {
		return mediaURL(link)
	}
	return avatarURL(link)
}

func (a *avatarCache) key(link string) key {
	if a.media {
		return key{7, 0, 0, link}
	}
	return key{6, avatarTargetSize, 0, link}
}

func destroyTextureKey(k key) bool {
	t := textures[k]
	if t == nil {
		return false
	}
	if !t.packed && t.id != 0 && api.DestroyTexture != nil {
		api.DestroyTexture(t.id)
	}
	t.srcNRGBA = nil
	delete(textures, k)
	return true
}

func decodePreview(data []byte) *image.NRGBA {
	return decodePreviewSized(data, 0, nil)
}

func decodePreviewSized(data []byte, side int, nativeStill *bool) *image.NRGBA {
	return decodePreviewContext(context.Background(), data, side, nativeStill)
}

func decodePreviewContext(ctx context.Context, data []byte, side int, nativeStill *bool) *image.NRGBA {
	if ctx.Err() != nil || len(data) == 0 || len(data) > maxViewerBytes {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Width > photocodec.MaxDimension || cfg.Height < 1 || cfg.Height > photocodec.MaxDimension || int64(cfg.Width)*int64(cfg.Height) > photocodec.MaxPixels {
		return nil
	}
	animated := isAnimatedPhotoWebP(data)
	large := cfg.Width > previewMaxDim || cfg.Height > previewMaxDim || int64(cfg.Width)*int64(cfg.Height) > previewMaxPixels || len(data) > previewMaxBytes && !animated
	if large {
		if !largeStillHeader(data) || (format != "jpeg" && format != "png" && format != "webp") {
			return nil
		}
		select {
		case largePreviewSlot <- struct{}{}:
			defer func() { <-largePreviewSlot }()
		case <-ctx.Done():
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
	}
	var src image.Image
	if animated {
		poster := photoWebPPoster(data)
		if poster == nil {
			return nil
		}
		src = poster
	} else {
		src, _, err = image.Decode(bytes.NewReader(data))
		if err != nil {
			return nil
		}
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if ctx.Err() != nil || w != cfg.Width || h != cfg.Height {
		return nil
	}
	maxSide := previewMaxOutDim
	if side > 0 {
		maxSide = min(side, maxSide)
	}
	scale := min(1.0, float64(maxSide)/float64(max(w, h)), math.Sqrt(float64(previewMaxOutPixels)/float64(w*h)))
	if nativeStill != nil {
		*nativeStill = scale == 1 && (format == "jpeg" || format == "png" || format == "webp" && !animated)
	}
	w, h = max(1, int(float64(w)*scale)), max(1, int(float64(h)*scale))
	var im *image.NRGBA
	if large && scale < 1 {
		im = scalePhonePreview(src, w, h)
	} else {
		im = scaleImageHighQuality(src, b, w, h)
	}
	if im == nil || animated {
		return im
	}
	return photocodec.OrientPixels(ctx, im, photocodec.FileOrientation(ctx, data))
}

func previewTexture(link string) *tex {
	if link == "" || previews == nil || !mediaURL(link) {
		return nil
	}
	return previews.displayPreview(link, 0, true)
}

func drawPreview(t *tex, x, y, w, h int) {
	targetRect = rr(x, y, w, h)
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
}

func (a *avatarCache) ownerHasURL(link, ignoreOwner string) bool {
	if a == nil || link == "" {
		return false
	}
	for id, o := range a.owners {
		if id != ignoreOwner && o.url == link {
			return true
		}
	}
	return false
}

func (a *avatarCache) bindOwner(owner, link string) string {
	if a == nil {
		return ""
	}
	clean := ""
	if a.allowed(link) {
		clean = link
	}
	if owner == "" {
		return clean
	}
	if a.owners == nil {
		a.owners = map[string]avatarOwner{}
	}
	prev, existed := a.owners[owner]
	if !existed && len(a.owners) >= avatarOwnerLimit {
		var oldest string
		oldestFrame := 0
		for id, o := range a.owners {
			if oldest == "" || o.frame < oldestFrame {
				oldest, oldestFrame = id, o.frame
			}
		}
		if oldest != "" {
			delete(a.owners, oldest)
		}
	}
	a.owners[owner] = avatarOwner{url: clean, frame: frame}
	if existed && prev.url != "" && prev.url != clean {
		if !a.ownerHasURL(prev.url, owner) && (a.media || !avatarURLInUse(prev.url, "", "")) {
			a.invalidate(prev.url)
		}
	}
	return clean
}

func (a *avatarCache) invalidateOwner(owner string) {
	if a == nil || owner == "" {
		return
	}
	prev, ok := a.owners[owner]
	if !ok {
		return
	}
	delete(a.owners, owner)
	if prev.url != "" && !a.ownerHasURL(prev.url, owner) && (a.media || !avatarURLInUse(prev.url, "", "")) {
		a.invalidate(prev.url)
	}
}

func (a *avatarCache) showOwner(owner, link string, x, y, d int) bool {
	if a == nil {
		return false
	}
	clean := a.bindOwner(owner, link)
	if clean == "" {
		return false
	}
	return a.show(clean, x, y, d)
}

func (a *avatarCache) show(link string, x, y, d int) bool {
	if a == nil || link == "" || !a.allowed(link) {
		return false
	}
	k := a.key(link)
	if t := textures[k]; t != nil {
		t.frame = frame
		targetRect = rr(x, y, d, d)
		if a.recentlyUsed == nil {
			a.recentlyUsed = map[string]int{}
		}
		a.recentlyUsed[link] = frame
		recordBGRegion(x, y, d, d, 0, false)
		if api.RenderCopy != nil && renderer != 0 {
			check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
		}
		return true
	}
	a.enqueue(link)
	return false
}

func avatarRetryDelay(attempt int) time.Duration {
	delay := avatarRetryBase
	for i := 1; i < attempt && delay < avatarRetryMax; i++ {
		delay *= 3
	}
	if delay > avatarRetryMax {
		return avatarRetryMax
	}
	return delay
}

func (a *avatarCache) recordFailure(link string, permanent bool, now time.Time) bool {
	return a.recordHTTPFailure(link, permanent, 0, now)
}

func (a *avatarCache) recordHTTPFailure(link string, permanent bool, status int, now time.Time) bool {
	if a.failures == nil {
		a.failures = map[string]avatarFailure{}
	}
	f, exists := a.failures[link]
	if !exists && len(a.failures) >= avatarFailureLimit {
		var oldest string
		var oldestAt time.Time
		for u, v := range a.failures {
			if oldest == "" || v.usedAt.Before(oldestAt) {
				oldest, oldestAt = u, v.usedAt
			}
		}
		if oldest != "" {
			delete(a.failures, oldest)
		}
	}
	f.attempts++
	f.status = status
	f.usedAt = now
	if permanent || f.attempts >= avatarMaxRetries {
		f.permanent = permanent
		f.exhausted = true
		f.retryAt = time.Time{}
		a.failures[link] = f
		return true
	}
	f.retryAt = now.Add(avatarRetryDelay(f.attempts))
	a.failures[link] = f
	return false
}

func (a *avatarCache) notifyFailed(link string, now time.Time) bool {
	if a == nil || a.media || link == "" {
		return false
	}
	if a.onFailed != nil {
		return a.onFailed(link, now)
	}
	if online != nil {
		return online.onAvatarImageFailed(link, now)
	}
	return false
}

func (a *avatarCache) invalidate(link string) {
	if a == nil || link == "" {
		return
	}
	a.finishImagePrefetch(link, a.pending[link])
	delete(a.pending, link)
	delete(a.failures, link)
	delete(a.recentlyUsed, link)
	delete(a.previewSides, link)
	a.deleteCPUAvatar(link)
	destroyTextureKey(a.key(link))
}

func (a *avatarCache) clearFailure(link string) {
	if a == nil || link == "" {
		return
	}
	delete(a.failures, link)
}

func (a *avatarCache) isExhausted(link string) bool {
	if a == nil || link == "" {
		return false
	}
	f, ok := a.failures[link]
	return ok && (f.permanent || f.exhausted) && !(f.status == http.StatusNotFound && a.photoRetryDue(link))
}

// clear destroys all SDL textures belonging to this cache and resets state.
// Must be called strictly on the SDL main thread.
func (a *avatarCache) clear() {
	if a == nil {
		return
	}
	a.cancelImagePrefetch()
	for _, req := range a.foregroundImages {
		req.cancel()
	}
	clear(a.foregroundImages)
	clear(a.previewViews)
	clear(a.previewSides)
	a.trimWhenHidden = false
	a.previewPressure, a.previewMiss = false, false
	a.previewRetryAt = time.Time{}
	a.processing = processingPreview{}
	typ := 6
	if a.media {
		typ = 7
	}
	for k := range textures {
		if k.typ == typ || a.media && k.typ == inlinePhotoTexType {
			destroyTextureKey(k)
		}
	}
	clear(a.pending)
	clear(a.failures)
	clear(a.recentlyUsed)
	clear(a.owners)
	a.clearCPUAvatars()
}

func scaleNRGBASquare(src *image.NRGBA, dim int) *image.NRGBA {
	if src == nil || dim <= 0 {
		return nil
	}
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}
	return scaleImageHighQuality(src, b, dim, dim)
}

// storeCPUAvatar keeps a bounded 16-entry 52x52 CPU RGBA LRU (~173 KB max)
// for off-SDL notification card compositing without touching SDL textures.
func (a *avatarCache) storeCPUAvatar(link string, im *image.NRGBA) {
	if a == nil || a.media || link == "" || im == nil {
		return
	}
	scaled := scaleNRGBASquare(im, avatarNotifCPUSize)
	if scaled == nil {
		return
	}
	a.cpuMu.Lock()
	defer a.cpuMu.Unlock()
	if a.cpuAvatars == nil {
		a.cpuAvatars = make(map[string]avatarCPUEntry, avatarNotifCPULimit)
	}
	a.cpuSeq++
	a.cpuAvatars[link] = avatarCPUEntry{im: scaled, used: a.cpuSeq}
	for len(a.cpuAvatars) > avatarNotifCPULimit {
		var oldestKey string
		var oldestSeq uint64
		for k, v := range a.cpuAvatars {
			if oldestKey == "" || v.used < oldestSeq {
				oldestKey, oldestSeq = k, v.used
			}
		}
		if oldestKey == "" {
			break
		}
		delete(a.cpuAvatars, oldestKey)
	}
}

func (a *avatarCache) getCPUAvatar(link string) *image.NRGBA {
	if a == nil || a.media || link == "" {
		return nil
	}
	a.cpuMu.Lock()
	defer a.cpuMu.Unlock()
	e, ok := a.cpuAvatars[link]
	if !ok || e.im == nil {
		return nil
	}
	a.cpuSeq++
	e.used = a.cpuSeq
	a.cpuAvatars[link] = e
	return e.im
}

func (a *avatarCache) deleteCPUAvatar(link string) {
	if a == nil || link == "" {
		return
	}
	a.cpuMu.Lock()
	delete(a.cpuAvatars, link)
	a.cpuMu.Unlock()
}

func (a *avatarCache) clearCPUAvatars() {
	if a == nil {
		return
	}
	a.cpuMu.Lock()
	clear(a.cpuAvatars)
	a.cpuMu.Unlock()
}

func (a *avatarCache) enqueue(link string) {
	if a != nil && a.media {
		// Let an already running download finish as an explicit request.
		a.promotePrefetchedImage(link)
	}
	a.enqueueImageRequest(link, nil)
}

func (a *avatarCache) enqueueImageRequest(link string, reqCtx context.Context) bool {
	return a.enqueueImageSized(link, reqCtx, 0)
}

func (a *avatarCache) enqueueImageSized(link string, reqCtx context.Context, side int) bool {
	return a.enqueueImageSource(link, reqCtx, side, nil)
}

func (a *avatarCache) enqueueImageSource(link string, reqCtx context.Context, side int, local *savedPhotoTile) bool {
	if a == nil || a.want == nil || !a.allowed(link) {
		return false
	}
	if local != nil && (!a.media || reqCtx != nil || a.imageContext == nil) {
		return false
	}
	if _, inFlight := a.pending[link]; inFlight {
		return false
	}
	now := a.clock()
	if f, failed := a.failures[link]; failed && local == nil {
		if (f.permanent || f.exhausted) && !(reqCtx == nil && f.status == http.StatusNotFound && a.photoRetryDue(link)) {
			return false
		}
		if now.Before(f.retryAt) {
			// Rearm only from a visible request, never an idle prefetch.
			if a.media && reqCtx == nil {
				a.previewRetryAt = earlierDeadline(a.previewRetryAt, f.retryAt)
			}
			return false
		}
	}
	if !a.media && avatarURLExpired(link, now) {
		a.recordFailure(link, true, now)
		a.notifyFailed(link, now)
		return false
	}
	if a.pending == nil {
		a.pending = map[string]uint64{}
	}
	gen := a.seq + 1
	var cancel context.CancelFunc
	var savedKey string
	if a.media && reqCtx == nil && a.imageContext != nil {
		reqCtx, cancel = context.WithCancel(a.imageContext)
		reqCtx = a.savedPreview.contextFor(reqCtx, link)
		if local != nil {
			reqCtx = context.WithValue(reqCtx, savedPhotoOnly{}, local)
			savedKey = local.texture
		}
	}
	select {
	case a.want <- avatarRequest{url: link, gen: gen, ctx: reqCtx, previewSide: side}:
		a.seq = gen
		a.pending[link] = gen
		if cancel != nil {
			if a.foregroundImages == nil {
				a.foregroundImages = make(map[string]imagePrefetchRequest)
			}
			a.foregroundImages[link] = imagePrefetchRequest{gen: gen, cancel: cancel, savedKey: savedKey}
			a.previewPressure = len(a.pending) > previewWorkers
		}
		return true
	default:
		if cancel != nil {
			cancel()
			a.previewPressure, a.previewMiss = true, true
		}
		return false
	}
}

func (a *avatarCache) uploadImage(k key, im *image.NRGBA) {
	destroyTextureKey(k)
	if a.uploadFn != nil {
		if t := a.uploadFn(k, im); t != nil {
			if (k.typ == 6 || k.typ == 7) && t.srcNRGBA == nil {
				t.srcNRGBA = im
				t.cacheKey = k.val
			}
			textures[k] = t
		}
		return
	}
	if renderer != 0 {
		upload(k, im)
	}
}

func (a *avatarCache) collect() bool {
	if a == nil {
		return false
	}
	dirty := false
	uploaded := false
	if a.media {
		a.prioritizeVisiblePreviews()
		if !a.previewRetryAt.IsZero() && !a.clock().Before(a.previewRetryAt) {
			a.previewRetryAt = time.Time{}
			dirty = true
		}
		if a.previewMiss && len(a.want) < cap(a.want) {
			a.previewMiss = false
			dirty = true
		}
		// All uploads in the same pass share the same complete visible set.
		defer func() {
			if uploaded || a.trimWhenHidden {
				a.trimPreviewCache()
			}
		}()
		a.tickImagePrefetch()
	}
	if !a.media && online != nil && online.syncAvatarSources(a.clock()) {
		dirty = true
	}
	for range 10 {
		select {
		case v := <-a.account:
			old := profileAvatar
			profileName = v.name
			profileAvatar = sanitizeAvatarURL(v.avatar)
			if old != "" && (old != profileAvatar || v.force) {
				if v.force || (!a.ownerHasURL(old, "self") && !avatarURLInUse(old, "", "")) {
					a.invalidate(old)
				}
			}
			a.bindOwner("self", profileAvatar)
			if profileAvatar != "" {
				if v.force {
					a.invalidate(profileAvatar)
				} else {
					a.clearFailure(profileAvatar)
				}
			}
			if online != nil {
				online.syncSelfAvatarState(profileAvatar)
			}
			dirty = true
		case result := <-a.done:
			wantGen, ok := a.pending[result.url]
			if !ok || wantGen != result.gen {
				continue
			}
			foreground := a.foregroundImages[result.url]
			a.finishImagePrefetch(result.url, result.gen)
			delete(a.pending, result.url)
			if foreground.gen == result.gen && foreground.savedKey != "" {
				// Keep both failed remote status and local pixels isolated.
				if result.im == nil {
					dirty = true
					continue
				}
				result.url = foreground.savedKey
			}
			now := a.clock()
			if result.im == nil {
				terminal := a.recordHTTPFailure(result.url, result.permanent, result.status, now)
				if a.media || terminal && a.notifyFailed(result.url, now) {
					dirty = true
				}
				continue
			}
			delete(a.failures, result.url)
			if !a.media {
				a.storeCPUAvatar(result.url, result.im)
			}
			k := a.key(result.url)
			a.uploadImage(k, result.im)
			if a.media && textures[k] != nil {
				textures[k].nativeStill = result.nativeStill
				textures[k].photoOrientation = result.orientation
			}
			if a.recentlyUsed == nil {
				a.recentlyUsed = map[string]int{}
			}
			a.recentlyUsed[result.url] = frame
			if a.media {
				delete(a.previewSides, result.url)
				if result.previewSide > 0 && !result.nativeStill && max(result.im.Rect.Dx(), result.im.Rect.Dy()) >= result.previewSide-1 {
					if a.previewSides == nil {
						a.previewSides = make(map[string]int)
					}
					a.previewSides[result.url] = result.previewSide
				}
				uploaded, dirty = true, true
				continue
			}
			for len(a.recentlyUsed) > avatarTextureLimit {
				oldest := 0
				var target string
				for u, f := range a.recentlyUsed {
					if target == "" || f < oldest {
						target, oldest = u, f
					}
				}
				if target == "" {
					break
				}
				delete(a.recentlyUsed, target)
				destroyTextureKey(a.key(target))
			}
			dirty = true
		default:
			return dirty
		}
	}
	return dirty
}

// --- Peer Presence (GetLastOnline) & Header Metadata Cache (P4B-03, 05, 07, 11, 18) ---

const (
	peerPresenceTTL        = 90 * time.Second
	peerMutualGroupsTTL    = 5 * time.Minute
	peerOnlineThresholdMS  = 180000 // upstream online_configs.user_active_time = 3 min
	peerHeaderCacheMaxSize = 512
)

type peerPresenceEntry struct {
	isOnline     bool
	lastOnlineMS int64
	fetchedAt    time.Time
	inFlight     bool
	known        bool
}

type peerHeaderMeta struct {
	IsOA            bool
	OAVerified      bool
	IsBot           bool
	TypeKnown       bool
	Blocked         bool
	SentFriendReq   bool
	MutualGroups    int
	MutualKnown     bool
	MutualFetchedAt time.Time
	MutualInFlight  bool
	MutualRequest   uint64
	MutualIDs       []model.ID
}

var (
	peerMetaMu        sync.RWMutex
	peerPresenceBook  = map[model.ID]peerPresenceEntry{}
	peerHeaderBook    = map[model.ID]peerHeaderMeta{}
	peerHeaderDirty   atomic.Bool
	peerHeaderRequest uint64 // guarded by peerMetaMu, never reset during an account switch
)

func pollPeerHeaderDirty() bool {
	return peerHeaderDirty.Swap(false)
}

func normalizeHeaderUID(id model.ID) model.ID {
	raw := strings.TrimSpace(strings.TrimPrefix(id.String(), "u"))
	if raw == "" || raw == "0" {
		return ""
	}
	return model.ID(raw)
}

func resetPeerHeaderCaches() {
	peerMetaMu.Lock()
	clear(peerPresenceBook)
	clear(peerHeaderBook)
	peerMetaMu.Unlock()
}

func normalizeTimestampMS(ts int64) int64 {
	if ts <= 0 {
		return 0
	}
	if ts < 1e11 {
		ts *= 1000
	}
	return ts
}

func seedPeerLastOnline(uid model.ID, lastAction int64) {
	id := normalizeHeaderUID(uid)
	ms := normalizeTimestampMS(lastAction)
	if id == "" || ms <= 0 {
		return
	}
	peerMetaMu.Lock()
	cur := peerPresenceBook[id]
	if !cur.known || ms > cur.lastOnlineMS {
		cur.lastOnlineMS = ms
		cur.known = true
		if len(peerPresenceBook) >= peerHeaderCacheMaxSize {
			clear(peerPresenceBook)
		}
		peerPresenceBook[id] = cur
	}
	peerMetaMu.Unlock()
}

func setPeerPresence(uid model.ID, isOnline bool, lastOnlineMS int64) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return
	}
	peerMetaMu.Lock()
	if len(peerPresenceBook) >= peerHeaderCacheMaxSize {
		clear(peerPresenceBook)
	}
	peerPresenceBook[id] = peerPresenceEntry{
		isOnline:     isOnline,
		lastOnlineMS: normalizeTimestampMS(lastOnlineMS),
		fetchedAt:    time.Now(),
		inFlight:     false,
		known:        true,
	}
	peerMetaMu.Unlock()
}

func formatPeerPresence(uid model.ID, now time.Time) (string, bool) {
	id := normalizeHeaderUID(uid)
	if id == "" || isPeerBlocked(id) {
		return "", false
	}
	peerMetaMu.RLock()
	p, ok := peerPresenceBook[id]
	peerMetaMu.RUnlock()
	if !ok || !p.known {
		return "", false
	}
	if p.isOnline {
		return "Vừa truy cập", true
	}
	if p.lastOnlineMS <= 0 {
		return "", false
	}
	nowMS := now.UnixMilli()
	diffMS := nowMS - p.lastOnlineMS
	if diffMS <= peerOnlineThresholdMS && diffMS >= -60000 {
		return "Vừa truy cập", true
	}
	if diffMS < 0 {
		return "Vừa truy cập", true
	}
	ts := time.UnixMilli(p.lastOnlineMS).In(now.Location())
	diff := now.Sub(ts)
	if diff < time.Hour {
		mins := max(1, int(diff/time.Minute))
		return fmt.Sprintf("Truy cập %d phút trước", mins), false
	}
	if diff < 24*time.Hour {
		hrs := max(1, int(diff/time.Hour))
		return fmt.Sprintf("Truy cập %d giờ trước", hrs), false
	}
	yNow, mNow, dNow := now.Date()
	yest := time.Date(yNow, mNow, dNow-1, 0, 0, 0, 0, now.Location())
	yTs, mTs, dTs := ts.Date()
	if yTs == yest.Year() && mTs == yest.Month() && dTs == yest.Day() {
		return "Truy cập hôm qua", false
	}
	return "Truy cập " + ts.Format("2/1/2006"), false
}

func isPeerOnline(uid model.ID, now time.Time) bool {
	_, on := formatPeerPresence(uid, now)
	return on
}

func requestPeerPresence(uid model.ID) {
	id := normalizeHeaderUID(uid)
	if id == "" || online == nil || online.c == nil || online.c.Profile == nil || online.ctx == nil {
		return
	}
	if isPeerBlocked(id) || isCloudThread("u"+id) || id == normalizeHeaderUID(online.c.SelfID()) {
		return
	}
	now := time.Now()
	peerMetaMu.Lock()
	cur := peerPresenceBook[id]
	if cur.inFlight || (!cur.fetchedAt.IsZero() && now.Sub(cur.fetchedAt) < peerPresenceTTL) {
		peerMetaMu.Unlock()
		return
	}
	cur.inFlight = true
	if len(peerPresenceBook) >= peerHeaderCacheMaxSize {
		clear(peerPresenceBook)
	}
	peerPresenceBook[id] = cur
	peerMetaMu.Unlock()

	ctx := online.ctx
	client := online.c
	var store *inbox.Store
	if groups != nil {
		store = groups.store
	}
	go func() {
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		raw, err := client.Profile.GetLastOnline(reqCtx, id, 1)
		cancel()
		var isOn bool
		var lastMS int64
		known := false
		if err == nil && len(raw) > 0 {
			row := boardObject(decodeObject(raw))
			if row != nil {
				known = true
				isOn = cloudFlag(row["isOnline"]) || cloudFlag(row["online"])
				val := field(row, "lastOnline", "lastOnlineTime", "lastActionTime", "lastActiveTime")
				if val != "" {
					if n, parseErr := model.ID(val).Int64(); parseErr == nil && n > 0 {
						lastMS = normalizeTimestampMS(n)
					}
				}
			}
		}
		peerMetaMu.Lock()
		entry := peerPresenceBook[id]
		entry.inFlight = false
		entry.fetchedAt = time.Now()
		if known {
			entry.isOnline = isOn
			entry.lastOnlineMS = lastMS
			entry.known = true
		}
		peerPresenceBook[id] = entry
		peerMetaMu.Unlock()
		if known {
			if store != nil {
				_, onlineNow := formatPeerPresence(id, time.Now())
				store.SetOnline("u"+id, onlineNow)
			}
			peerHeaderDirty.Store(true)
			wakeUI()
		}
	}()
}

func setPeerHeaderMeta(uid model.ID, meta peerHeaderMeta) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return
	}
	peerMetaMu.Lock()
	if len(peerHeaderBook) >= peerHeaderCacheMaxSize {
		clear(peerHeaderBook)
	}
	peerHeaderBook[id] = meta
	peerMetaMu.Unlock()
	if (meta.IsOA || meta.OAVerified) && groups != nil && groups.store != nil {
		groups.store.SetOAFlags("u"+id, meta.IsOA, meta.OAVerified)
	}
}

func getPeerHeaderMeta(uid model.ID) peerHeaderMeta {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return peerHeaderMeta{}
	}
	peerMetaMu.RLock()
	meta := peerHeaderBook[id]
	peerMetaMu.RUnlock()
	if contactRelations.isBlocked(id) {
		meta.Blocked = true
	}
	return meta
}

func setPeerBlockedMeta(uid model.ID, blocked bool) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return
	}
	peerMetaMu.Lock()
	meta := peerHeaderBook[id]
	meta.Blocked = blocked
	if len(peerHeaderBook) >= peerHeaderCacheMaxSize {
		clear(peerHeaderBook)
	}
	peerHeaderBook[id] = meta
	peerMetaMu.Unlock()
}

func isPeerBlocked(uid model.ID) bool {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return false
	}
	if contactRelations.isBlocked(id) {
		return true
	}
	peerMetaMu.RLock()
	blocked := peerHeaderBook[id].Blocked
	peerMetaMu.RUnlock()
	return blocked
}

func setPeerSentFriendRequest(uid model.ID, sent bool) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return
	}
	peerMetaMu.Lock()
	meta := peerHeaderBook[id]
	meta.SentFriendReq = sent
	if len(peerHeaderBook) >= peerHeaderCacheMaxSize {
		clear(peerHeaderBook)
	}
	peerHeaderBook[id] = meta
	peerMetaMu.Unlock()
}

func isPeerSentFriendRequest(uid model.ID) bool {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return false
	}
	peerMetaMu.RLock()
	sent := peerHeaderBook[id].SentFriendReq
	peerMetaMu.RUnlock()
	return sent
}

func ingestPeerRawFlags(uid model.ID, raw json.RawMessage) {
	id := normalizeHeaderUID(uid)
	if id == "" || len(raw) == 0 {
		return
	}
	obj := boardObject(raw)
	if obj == nil {
		return
	}
	hasOAInfo, oaInfoVerified := parseOAInfoFlags(obj["oaInfo"])
	isOA, oaVerified, isBot := decodeZaloProfileTypeFlags(boardNumber(obj, "type", 0), hasOAInfo)
	if oaInfoVerified {
		oaVerified = true
	}
	if cloudFlag(obj["isBot"]) || cloudFlag(obj["isZBot"]) || cloudFlag(obj["zbot"]) || boardNumber(obj, "userType", 0) == 2 {
		isBot = true
		isOA = false
		oaVerified = false
	}
	if !isBot {
		if cloudFlag(obj["isOA"]) || cloudFlag(obj["oa"]) || boardNumber(obj, "accountType", 0) == 1 {
			isOA = true
		}
		if cloudFlag(obj["isOAVerified"]) || cloudFlag(obj["isVerified"]) || cloudFlag(obj["verified"]) || cloudFlag(obj["oaVerify"]) {
			isOA = true
			oaVerified = true
		}
	}
	applyPeerTypeFlags(id, isOA, oaVerified, isBot)
}

func strangerMutualGroupsCount(uid model.ID) (int, bool) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return 0, false
	}
	peerMetaMu.RLock()
	meta := peerHeaderBook[id]
	peerMetaMu.RUnlock()
	if meta.MutualKnown && meta.MutualIDs != nil {
		if online != nil && online.hidden.state() != hiddenReady {
			return 0, false
		}
		count := 0
		for _, gid := range meta.MutualIDs {
			if visiblePeerGroup(gid) {
				count++
			}
		}
		return count, true
	}
	return meta.MutualGroups, meta.MutualKnown
}

func setStrangerMutualGroupsCount(uid model.ID, count int) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return
	}
	peerMetaMu.Lock()
	meta := peerHeaderBook[id]
	meta.MutualGroups = max(0, count)
	meta.MutualIDs = nil
	meta.MutualRequest = 0
	meta.MutualKnown = true
	meta.MutualFetchedAt = time.Now()
	meta.MutualInFlight = false
	if len(peerHeaderBook) >= peerHeaderCacheMaxSize {
		clear(peerHeaderBook)
	}
	peerHeaderBook[id] = meta
	peerMetaMu.Unlock()
}

func requestStrangerMutualGroups(uid model.ID) {
	id := normalizeUserID(uid)
	if online == nil || !peerGroupsEnabled(online.c, id) || online.ctx == nil || online.ctx.Err() != nil || online.closed.Load() || online.wg == nil {
		return
	}
	now := time.Now()
	peerMetaMu.Lock()
	meta := peerHeaderBook[id]
	if meta.MutualInFlight || (!meta.MutualFetchedAt.IsZero() && now.Sub(meta.MutualFetchedAt) < peerMutualGroupsTTL) {
		peerMetaMu.Unlock()
		return
	}
	peerHeaderRequest++
	request := peerHeaderRequest
	meta.MutualRequest = request
	meta.MutualInFlight = true
	if len(peerHeaderBook) >= peerHeaderCacheMaxSize {
		clear(peerHeaderBook)
	}
	peerHeaderBook[id] = meta
	peerMetaMu.Unlock()

	n := online
	ctx, client := n.ctx, n.c
	n.wg.Go(func() {
		reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		list, err := n.peerExtras.groups(reqCtx, client, id)
		cancel()
		var ids []model.ID
		if err == nil {
			ids = make([]model.ID, 0, len(list))
			for _, g := range list {
				ids = append(ids, g.GroupID)
			}
		}
		peerMetaMu.Lock()
		cur := peerHeaderBook[id]
		if cur.MutualRequest != request || !cur.MutualInFlight || ctx.Err() != nil || n.closed.Load() {
			peerMetaMu.Unlock()
			return
		}
		cur.MutualInFlight = false
		cur.MutualFetchedAt = time.Now()
		if ids == nil {
			// A failed read is not a zero group count.
			cur.MutualFetchedAt = time.Now().Add(30*time.Second - peerMutualGroupsTTL)
		} else {
			cur.MutualGroups = len(ids)
			cur.MutualIDs = ids
			cur.MutualKnown = true
		}
		peerHeaderBook[id] = cur
		peerMetaMu.Unlock()
		if ids != nil {
			peerHeaderDirty.Store(true)
			wakeUI()
		}
	})
}
