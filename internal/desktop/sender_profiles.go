package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	senderProfileLimit    = 256
	senderBatchLimit      = 32
	senderBatchDelay      = 60 * time.Millisecond
	senderRefreshTTL      = 30 * time.Minute
	senderRetryBase       = 15 * time.Second
	senderRetryMax        = 10 * time.Minute
	senderMaxRetries      = 4
	senderMaxImageRetries = 3
	avatarRenewBatchLimit = 32
	avatarRenewDelay      = 80 * time.Millisecond
	groupAvatarLimit      = 256
	groupAvatarQueueLimit = 16
	groupAvatarRetryLimit = 2
	selfAvatarRetryLimit  = 3
)

type senderProfileEntry struct {
	person        personChoice
	used, retry   time.Time
	queued        bool
	inFlight      bool
	renewQueued   bool
	renewInFlight bool
	stale         bool
	version       uint64
	failures      int
	imageFailures int
	exhausted     bool
	failedURL     string
}

type senderProfileResult struct {
	ids      []model.ID
	versions map[model.ID]uint64
	profiles map[model.ID]personChoice
	err      error
}

type avatarRenewResult struct {
	ids      []model.ID
	versions map[model.ID]uint64
	urls     map[model.ID]string
	err      error
}

type avatarControlHint struct {
	groupID model.ID
	uid     model.ID
	avatar  string
	kind    byte
}

const (
	avatarHintGroup byte = iota + 1
	avatarHintMember
	avatarHintFriend
)

type groupAvatarEntry struct {
	avatar    string
	failedURL string
	failures  int
	retry     time.Time
	exhausted bool
	queued    bool
	inFlight  bool
	used      time.Time
}

type groupAvatarResult struct {
	id     model.ID
	name   string
	count  int
	avatar string
	err    error
}

type selfAvatarResult struct {
	name   string
	avatar string
	err    error
}

type selfAvatarRefreshState struct {
	inFlight  bool
	failures  int
	retry     time.Time
	exhausted bool
	failedURL string
	ready     <-chan selfAvatarResult
}

// All maps belong strictly to the SDL main thread. Workers receive immutable
// ID snapshots and return results over buffered channels; no worker mutates
// UI state, active pages, or SDL textures.
type senderProfileState struct {
	entries           map[model.ID]senderProfileEntry
	want              []model.ID
	due               time.Time
	ready             <-chan senderProfileResult
	renewWant         []model.ID
	renewDue          time.Time
	renewReady        <-chan avatarRenewResult
	friendRefreshWant []model.ID
	friendReady       <-chan senderProfileResult
	now               func() time.Time
	bound             bool
	unbinders         []func()
	controls          chan avatarControlHint
	lastGroupsRev     uint64
	rowAvatars        map[model.ID]string
	lastProfileAvatar string
	groupAvatars      map[model.ID]groupAvatarEntry
	groupWant         []model.ID
	groupReady        <-chan groupAvatarResult
	selfRefresh       selfAvatarRefreshState
}

func validSenderUID(uid string) bool {
	return uid != "" && uid != "0" && len(uid) <= 32 && strings.Trim(uid, "0123456789") == ""
}

func senderBackoff(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	d := senderRetryBase
	for i := 1; i < failures && d < senderRetryMax; i++ {
		d *= 2
	}
	return min(d, senderRetryMax)
}

func recordRetry(failures *int, retry *time.Time, exhausted *bool, limit int, now time.Time) {
	*failures++
	if *failures >= limit {
		*exhausted = true
		*retry = time.Time{}
		return
	}
	*retry = now.Add(senderBackoff(*failures))
}

func (n *network) senderClock() time.Time {
	if n != nil && n.senders.now != nil {
		return n.senders.now()
	}
	return time.Now()
}

func unwrapContainer(raw json.RawMessage, keys ...string) json.RawMessage {
	data := decodeObject(raw)
	for range 3 {
		var env map[string]json.RawMessage
		if json.Unmarshal(data, &env) != nil {
			break
		}
		var next json.RawMessage
		for _, k := range keys {
			if v := env[k]; len(v) > 0 {
				next = decodeObject(v)
				break
			}
		}
		if len(next) == 0 {
			break
		}
		data = next
	}
	return data
}

func extractAvatarURL(raw json.RawMessage) string {
	data := decodeObject(raw)
	if len(data) == 0 {
		return ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(data, &obj) != nil {
		return ""
	}
	keys := []string{"full_avatar", "fullAvt", "full_avt", "avatar", "avt", "avatarUrl", "avatar_url", "url", "photoUrl", "thumb"}
	pick := func(m map[string]json.RawMessage) string {
		for _, k := range keys {
			var s string
			if v, ok := m[k]; ok && json.Unmarshal(v, &s) == nil {
				if clean := sanitizeAvatarURL(s); clean != "" {
					return clean
				}
			}
		}
		return ""
	}
	if clean := pick(obj); clean != "" {
		return clean
	}
	for _, nested := range []string{"data", "profile", "group", "groupInfo"} {
		if v, ok := obj[nested]; ok && len(v) > 0 {
			var sub map[string]json.RawMessage
			if json.Unmarshal(decodeObject(v), &sub) == nil {
				if clean := pick(sub); clean != "" {
					return clean
				}
			}
		}
	}
	return ""
}

func parseAvatarURLMap(raw json.RawMessage, ids []model.ID) map[model.ID]string {
	out := make(map[model.ID]string)
	for id, p := range memberProfiles(raw, ids) {
		if clean := sanitizeAvatarURL(p.avatar); clean != "" {
			out[id] = clean
		}
	}
	allowed := make(map[model.ID]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	data := unwrapContainer(raw, "profiles", "avatars", "urls", "users")
	var direct map[model.ID]string
	if json.Unmarshal(data, &direct) == nil {
		for k, v := range direct {
			keyID := k
			if idPart, verPart, ok := strings.Cut(string(k), "_"); ok && validSenderUID(idPart) && verPart != "" && strings.Trim(verPart, "0123456789") == "" {
				keyID = model.ID(idPart)
			}
			if !allowed[keyID] || out[keyID] != "" {
				continue
			}
			if clean := sanitizeAvatarURL(v); clean != "" {
				out[keyID] = clean
			}
		}
	}
	return out
}

func fetchAvatarURLs(ctx context.Context, c *zalo.Client, uids []model.ID) (map[model.ID]string, error) {
	if c == nil || c.Profile == nil || len(uids) == 0 {
		return nil, nil
	}
	batch := make([]model.ID, 0, min(len(uids), avatarRenewBatchLimit))
	seen := make(map[model.ID]bool, len(uids))
	for _, id := range uids {
		if !validSenderUID(id.String()) || seen[id] {
			continue
		}
		seen[id] = true
		batch = append(batch, id)
		if len(batch) >= avatarRenewBatchLimit {
			break
		}
	}
	if len(batch) == 0 {
		return nil, nil
	}
	raw, err := c.Profile.GetAvatarURL(ctx, batch)
	if err != nil {
		return nil, err
	}
	return parseAvatarURLMap(raw, batch), nil
}

func fetchFullAvatar(ctx context.Context, c *zalo.Client, uid model.ID) (string, error) {
	if c == nil || c.Profile == nil || !validSenderUID(uid.String()) {
		return "", nil
	}
	raw, err := c.Profile.GetAvatar(ctx, uid)
	if err != nil {
		return "", err
	}
	return extractAvatarURL(raw), nil
}

func avatarURLInUse(link string, ignoreSender model.ID, ignoreConv model.ID) bool {
	if link == "" {
		return false
	}
	if profileAvatar == link {
		return true
	}
	if groups != nil {
		for _, r := range groups.rows {
			if r.ID != ignoreConv && sanitizeAvatarURL(r.Avatar) == link {
				return true
			}
		}
		for uid, u := range groups.senderPhotos {
			if model.ID(uid) != ignoreSender && u == link {
				return true
			}
		}
	}
	if online != nil {
		for uid, e := range online.senders.entries {
			if uid != ignoreSender && e.person.avatar == link {
				return true
			}
		}
		for gid, g := range online.senders.groupAvatars {
			if gid != ignoreConv && g.avatar == link {
				return true
			}
		}
	}
	return false
}

func (n *network) invalidateAvatarIfUnused(link string, ignoreSender model.ID, ignoreConv model.ID) {
	if link != "" && photos != nil && !avatarURLInUse(link, ignoreSender, ignoreConv) {
		photos.invalidate(link)
	}
}

func (n *network) ensureSenderSlot(id model.ID, now time.Time) (senderProfileEntry, bool) {
	s := &n.senders
	if s.entries == nil {
		s.entries = make(map[model.ID]senderProfileEntry)
	}
	if e, exists := s.entries[id]; exists {
		return e, true
	}
	if len(s.entries) >= senderProfileLimit {
		var oldest model.ID
		for k, v := range s.entries {
			if !v.queued && !v.inFlight && !v.renewQueued && !v.renewInFlight && (oldest == "" || v.used.Before(s.entries[oldest].used)) {
				oldest = k
			}
		}
		if oldest == "" {
			return senderProfileEntry{}, false
		}
		delete(s.entries, oldest)
	}
	return senderProfileEntry{used: now}, true
}

func (n *network) queueSender(id model.ID, e *senderProfileEntry, now time.Time, immediate bool) {
	s := &n.senders
	if e.queued || e.inFlight || e.renewQueued || e.renewInFlight || e.exhausted || now.Before(e.retry) || len(s.want) >= senderBatchLimit {
		return
	}
	e.queued = true
	s.want = append(s.want, id)
	if immediate {
		s.due = now
	} else if s.due.IsZero() {
		s.due = now.Add(senderBatchDelay)
	}
}

func (n *network) queueAvatarRenewal(id model.ID, e *senderProfileEntry, failedURL string, now time.Time, immediate bool) bool {
	s := &n.senders
	if failedURL != "" && e.failedURL != failedURL {
		e.failedURL = failedURL
		e.imageFailures, e.failures, e.exhausted = 0, 0, false
		e.retry = time.Time{}
		e.version++
	}
	if failedURL != "" && e.person.avatar == failedURL {
		e.person.avatar = ""
	}
	if e.imageFailures >= senderMaxImageRetries {
		e.exhausted, e.retry = true, time.Time{}
		return false
	}
	if e.renewQueued || e.renewInFlight || e.exhausted || now.Before(e.retry) || len(s.renewWant) >= avatarRenewBatchLimit || n.c == nil || n.ctx == nil || n.wg == nil {
		return false
	}
	e.renewQueued = true
	s.renewWant = append(s.renewWant, id)
	if immediate {
		s.renewDue = now
	} else if s.renewDue.IsZero() {
		s.renewDue = now.Add(avatarRenewDelay)
	}
	return true
}

func (n *network) applySenderProfile(id model.ID, e *senderProfileEntry, p personChoice, now time.Time) bool {
	oldAvatar, oldFailed := e.person.avatar, e.failedURL
	newAvatar := sanitizeAvatarURL(p.avatar)
	if p.name == "" {
		p.name = e.person.name
	}
	p.id, p.avatar = id, newAvatar
	changed := e.person.avatar != newAvatar || e.person.name != p.name
	e.person = p
	e.failures, e.imageFailures, e.exhausted = 0, 0, false
	e.failedURL = ""
	e.stale = false
	e.retry = now.Add(senderRefreshTTL)
	e.used = now
	n.senders.entries[id] = *e
	n.syncHydratedSenderToGroups(id, p, oldAvatar)
	convID := model.ID("u" + id.String())
	if oldAvatar != "" && oldAvatar != newAvatar {
		n.invalidateAvatarIfUnused(oldAvatar, id, convID)
	}
	if oldFailed != "" && oldFailed != newAvatar {
		n.invalidateAvatarIfUnused(oldFailed, id, convID)
	}
	if newAvatar != "" {
		photos.clearFailure(newAvatar)
	}
	photos.bindOwner("u:"+id.String(), newAvatar)
	return changed
}

func (n *network) senderPhoto(uid string) string {
	if n == nil {
		return ""
	}
	return n.senderPhotoAt(uid, n.senderClock())
}

func (n *network) senderPhotoAt(uid string, now time.Time) string {
	if n == nil || n.c == nil || n.ctx == nil || n.wg == nil || !validSenderUID(uid) {
		return ""
	}
	if uid == n.c.SelfID().String() && profileAvatar != "" && avatarURL(profileAvatar) && profileAvatar != n.senders.selfRefresh.failedURL {
		if avatarURLExpired(profileAvatar, now) {
			n.queueSelfAvatarRefresh(profileAvatar, now)
			return ""
		}
		return profileAvatar
	}
	id := model.ID(uid)
	e, ok := n.ensureSenderSlot(id, now)
	if !ok {
		return ""
	}
	e.used = now
	if e.person.avatar != "" && avatarURLExpired(e.person.avatar, now) {
		expired := e.person.avatar
		n.queueAvatarRenewal(id, &e, expired, now, true)
		n.senders.entries[id] = e
		n.invalidateAvatarIfUnused(expired, id, model.ID("u"+uid))
		return ""
	}
	if e.person.avatar == "" && e.failedURL != "" && !e.exhausted {
		n.queueAvatarRenewal(id, &e, e.failedURL, now, false)
	} else {
		n.queueSender(id, &e, now, false)
	}
	n.senders.entries[id] = e
	if e.person.avatar != "" && e.person.avatar != e.failedURL {
		return e.person.avatar
	}
	return ""
}

func (n *network) isFailedSenderAvatar(uid, link string) bool {
	if n == nil || link == "" || !validSenderUID(uid) {
		return false
	}
	e, ok := n.senders.entries[model.ID(uid)]
	return ok && e.failedURL != "" && e.failedURL == sanitizeAvatarURL(link)
}

func (n *network) senderPhotoWithFallback(uid, knownURL string) string {
	clean := sanitizeAvatarURL(knownURL)
	if !validSenderUID(uid) || n == nil {
		return clean
	}
	now := n.senderClock()
	id := model.ID(uid)
	s := &n.senders
	if clean != "" {
		if avatarURLExpired(clean, now) {
			if e, ok := n.ensureSenderSlot(id, now); ok {
				e.used = now
				n.queueAvatarRenewal(id, &e, clean, now, true)
				s.entries[id] = e
			}
			return ""
		}
		rowID := model.ID("u" + uid)
		if prev, ok := s.rowAvatars[rowID]; ok && prev != "" && prev != clean {
			s.rowAvatars[rowID] = clean
			n.applyExternalSenderAvatar(id, prev, clean, now)
			n.invalidateAvatarIfUnused(prev, id, rowID)
			return clean
		}
		if e, exists := s.entries[id]; exists && e.failedURL != "" && clean == e.failedURL {
			if e.person.avatar != "" && e.person.avatar != e.failedURL {
				return e.person.avatar
			}
			return n.senderPhotoAt(uid, now)
		}
		return clean
	}
	return n.senderPhotoAt(uid, now)
}

func (n *network) groupAvatar(id model.ID, knownURL string) string {
	clean := sanitizeAvatarURL(knownURL)
	gid := model.ID(id.StripGroupPrefix())
	if n == nil || gid == "" {
		return clean
	}
	if g, ok := n.senders.groupAvatars[gid]; ok {
		if g.failedURL != "" && clean == g.failedURL {
			if g.avatar != "" && g.avatar != g.failedURL {
				return g.avatar
			}
			return ""
		}
		if clean == "" && g.avatar != "" && g.avatar != g.failedURL {
			return g.avatar
		}
	}
	return clean
}

func conversationAvatar(row inbox.Row) string {
	if !row.Direct {
		if online == nil {
			return sanitizeAvatarURL(row.Avatar)
		}
		return online.groupAvatar(row.ID, row.Avatar)
	}
	uid := strings.TrimPrefix(row.ID.String(), "u")
	if online == nil {
		return sanitizeAvatarURL(row.Avatar)
	}
	return online.senderPhotoWithFallback(uid, row.Avatar)
}

func (n *network) invalidateSender(uid model.ID) bool {
	if n == nil {
		return false
	}
	return n.invalidateSenderAt(uid, n.senderClock())
}

func (n *network) invalidateSenderAt(uid model.ID, now time.Time) bool {
	if n == nil || !validSenderUID(uid.String()) {
		return false
	}
	s, rowID := &n.senders, model.ID("u"+uid.String())
	var oldEntryURL, oldGroupURL string
	if groups != nil && groups.senderPhotos != nil {
		oldGroupURL = groups.senderPhotos[uid.String()]
		delete(groups.senderPhotos, uid.String())
	}
	changed := oldGroupURL != ""
	if e, exists := s.entries[uid]; exists {
		oldEntryURL = e.person.avatar
		e.person.avatar, e.failedURL = "", ""
		e.failures, e.imageFailures, e.exhausted = 0, 0, false
		e.retry, e.used = time.Time{}, now
		e.version++
		if e.inFlight || e.renewInFlight {
			e.stale = true
		} else if e.queued {
			s.due = now
		} else if n.c != nil && n.ctx != nil && n.wg != nil {
			n.queueSender(uid, &e, now, true)
		}
		s.entries[uid] = e
		changed = true
	} else if oldGroupURL != "" && n.c != nil && n.ctx != nil && n.wg != nil {
		if slot, ok := n.ensureSenderSlot(uid, now); ok {
			slot.used, slot.version = now, slot.version+1
			n.queueSender(uid, &slot, now, true)
			s.entries[uid] = slot
		}
	}
	n.invalidateAvatarIfUnused(oldEntryURL, uid, rowID)
	if oldGroupURL != oldEntryURL {
		n.invalidateAvatarIfUnused(oldGroupURL, uid, rowID)
	}
	photos.invalidateOwner("u:" + uid.String())
	return changed
}

func (n *network) applyExternalSenderAvatar(uid model.ID, oldURL, newURL string, now time.Time) {
	if groups != nil && groups.senderPhotos != nil {
		if newURL != "" {
			if _, exists := groups.senderPhotos[uid.String()]; exists || oldURL != "" {
				groups.senderPhotos[uid.String()] = newURL
			}
		} else if oldURL == "" || groups.senderPhotos[uid.String()] == oldURL {
			delete(groups.senderPhotos, uid.String())
		}
	}
	e, ok := n.senders.entries[uid]
	if !ok {
		photos.clearFailure(newURL)
		return
	}
	if newURL != "" && newURL == e.failedURL {
		return
	}
	prevEntry := e.person.avatar
	e.person.avatar = newURL
	e.version++
	e.stale, e.exhausted = false, false
	e.failures, e.imageFailures = 0, 0
	if newURL != "" {
		e.failedURL = ""
		e.retry = now.Add(senderRefreshTTL)
		photos.clearFailure(newURL)
	} else {
		e.retry = time.Time{}
	}
	n.senders.entries[uid] = e
	if prevEntry != "" && prevEntry != newURL && prevEntry != oldURL {
		n.invalidateAvatarIfUnused(prevEntry, uid, model.ID("u"+uid.String()))
	}
	photos.bindOwner("u:"+uid.String(), newURL)
}

// syncHydratedSenderToGroups updates an existing direct-chat row only.
// Non-friend group senders never create phantom DM rows and never promote
// strangers into Friends (DescribeFriend is never called here).
func (n *network) syncHydratedSenderToGroups(uid model.ID, p personChoice, oldAvatar string) {
	if groups == nil {
		return
	}
	key, rowID := uid.String(), model.ID("u"+uid.String())
	if p.avatar != "" {
		for _, r := range groups.rows {
			if r.Direct && r.ID == rowID {
				if sanitizeAvatarURL(r.Avatar) != p.avatar && groups.store != nil {
					name := ""
					if r.Name == "" {
						name = p.name
					}
					groups.store.DescribeWithAvatar(rowID, name, 0, p.avatar)
					if n.senders.rowAvatars != nil {
						n.senders.rowAvatars[rowID] = p.avatar
					}
				}
				if groups.senderPhotos != nil {
					groups.senderPhotos[key] = p.avatar
				}
				return
			}
		}
		return
	}
	if groups.senderPhotos != nil && (oldAvatar == "" || groups.senderPhotos[key] == oldAvatar) {
		delete(groups.senderPhotos, key)
	}
}

func (n *network) syncSelfAvatarState(current string) {
	if n == nil {
		return
	}
	s := &n.senders
	s.lastProfileAvatar = current
	if current != "" && current != s.selfRefresh.failedURL {
		s.selfRefresh.failures, s.selfRefresh.exhausted = 0, false
		s.selfRefresh.failedURL, s.selfRefresh.retry = "", time.Time{}
	}
}

func applySelfAvatarChange(name, oldAvatar, newAvatar string) {
	cleanOld, cleanNew := sanitizeAvatarURL(oldAvatar), sanitizeAvatarURL(newAvatar)
	photos.invalidate(cleanOld)
	photos.invalidate(cleanNew)
	if name != "" {
		profileName = name
	}
	if cleanNew != "" {
		profileAvatar = cleanNew
	}
	photos.bindOwner("self", profileAvatar)
	if online != nil {
		online.syncSelfAvatarState(profileAvatar)
		if online.c != nil && validSenderUID(online.c.SelfID().String()) {
			online.invalidateSender(online.c.SelfID())
		}
	}
}

func applyGroupAvatarChange(id model.ID, name string, count int, oldAvatar, newAvatar string) {
	gid := model.ID(id.StripGroupPrefix())
	if gid == "" {
		return
	}
	cleanOld, cleanNew := sanitizeAvatarURL(oldAvatar), sanitizeAvatarURL(newAvatar)
	photos.invalidate(cleanOld)
	photos.invalidate(cleanNew)
	if cleanNew != "" && groups != nil && groups.store != nil {
		groups.store.DescribeWithAvatar(gid, name, count, cleanNew)
		groups.refresh()
	}
	if online == nil {
		return
	}
	now, s := online.senderClock(), &online.senders
	if cleanNew == "" {
		online.queueGroupAvatarRefresh(gid, cleanOld, now)
		return
	}
	if s.rowAvatars != nil {
		s.rowAvatars[gid] = cleanNew
	}
	if s.groupAvatars != nil {
		g := s.groupAvatars[gid]
		g.avatar, g.failedURL, g.failures, g.exhausted, g.retry, g.used = cleanNew, "", 0, false, time.Time{}, now
		s.groupAvatars[gid] = g
	}
}

func (n *network) queueGroupAvatarRefresh(gid model.ID, failedURL string, now time.Time) bool {
	if n == nil || gid == "" || n.c == nil || n.ctx == nil || n.wg == nil {
		return false
	}
	s := &n.senders
	if s.groupAvatars == nil {
		s.groupAvatars = make(map[model.ID]groupAvatarEntry)
	}
	g, exists := s.groupAvatars[gid]
	if !exists && len(s.groupAvatars) >= groupAvatarLimit {
		var oldest model.ID
		for k, v := range s.groupAvatars {
			if !v.queued && !v.inFlight && (oldest == "" || v.used.Before(s.groupAvatars[oldest].used)) {
				oldest = k
			}
		}
		if oldest == "" {
			return false
		}
		delete(s.groupAvatars, oldest)
	}
	g.used = now
	if failedURL != "" && g.failedURL != failedURL {
		g.failedURL, g.failures, g.exhausted, g.retry = failedURL, 0, false, time.Time{}
	}
	if g.avatar == failedURL {
		g.avatar = ""
	}
	if g.exhausted || g.queued || g.inFlight || now.Before(g.retry) || len(s.groupWant) >= groupAvatarQueueLimit {
		s.groupAvatars[gid] = g
		return false
	}
	g.queued = true
	s.groupWant = append(s.groupWant, gid)
	s.groupAvatars[gid] = g
	return true
}

func (n *network) queueSelfAvatarRefresh(failedURL string, now time.Time) bool {
	if n == nil || n.c == nil || n.ctx == nil || n.wg == nil {
		return false
	}
	sr := &n.senders.selfRefresh
	if failedURL != "" && sr.failedURL != failedURL {
		sr.failedURL, sr.failures, sr.exhausted, sr.retry = failedURL, 0, false, time.Time{}
	}
	if sr.inFlight || sr.exhausted || now.Before(sr.retry) {
		return false
	}
	sr.inFlight = true
	ready := make(chan selfAvatarResult, 1)
	sr.ready = ready
	n.wg.Go(func() {
		ctx, stop := context.WithTimeout(n.ctx, 10*time.Second)
		defer stop()
		me, err := n.c.Profile.GetMe(ctx)
		r := selfAvatarResult{err: err}
		if err == nil && me != nil && (me.UID == "" || me.UID == n.c.SelfID()) {
			r.name = me.DisplayName
			if r.name == "" {
				r.name = me.ZaloName
			}
			r.avatar = sanitizeAvatarURL(me.Avatar)
		}
		ready <- r
	})
	return true
}

func (n *network) onAvatarImageFailed(link string, now time.Time) bool {
	if n == nil || link == "" {
		return false
	}
	s, changed := &n.senders, false
	handled := make(map[model.ID]bool)
	markSender := func(uid model.ID) {
		if handled[uid] || !validSenderUID(uid.String()) {
			return
		}
		handled[uid] = true
		if groups != nil && groups.senderPhotos != nil && groups.senderPhotos[uid.String()] == link {
			delete(groups.senderPhotos, uid.String())
			changed = true
		}
		e, ok := n.ensureSenderSlot(uid, now)
		if !ok {
			return
		}
		e.used = now
		if e.person.avatar == link {
			e.person.avatar = ""
			changed = true
		}
		if n.queueAvatarRenewal(uid, &e, link, now, e.imageFailures == 0) {
			changed = true
		}
		s.entries[uid] = e
	}
	for uid, e := range s.entries {
		if e.person.avatar == link {
			markSender(uid)
		}
	}
	if groups != nil {
		for uid, u := range groups.senderPhotos {
			if u == link {
				markSender(model.ID(uid))
			}
		}
		for _, r := range groups.rows {
			if sanitizeAvatarURL(r.Avatar) != link {
				continue
			}
			if r.Direct {
				markSender(model.ID(strings.TrimPrefix(r.ID.String(), "u")))
			} else if n.queueGroupAvatarRefresh(model.ID(r.ID.StripGroupPrefix()), link, now) {
				changed = true
			}
		}
	}
	if profileAvatar != "" && profileAvatar == link && n.queueSelfAvatarRefresh(link, now) {
		changed = true
	}
	return changed
}

func (n *network) bindAvatarEvents() {
	s := &n.senders
	if s.bound || n.c == nil || n.c.Handle == nil {
		return
	}
	s.bound = true
	s.controls = make(chan avatarControlHint, 64)
	push := func(h avatarControlHint) {
		if n.ctx != nil && n.ctx.Err() != nil {
			return
		}
		select {
		case s.controls <- h:
		default:
		}
	}
	offGroup := n.c.Handle.OnGroupControl(func(_ context.Context, v event.GroupControl) {
		if v.Type == event.GroupAvatarUpdated {
			gid := model.ID(v.GroupID.StripGroupPrefix())
			if validSenderUID(gid.String()) {
				push(avatarControlHint{kind: avatarHintGroup, groupID: gid, avatar: extractAvatarURL(v.Raw)})
			}
		}
		for _, m := range v.UpdateMembers[:min(32, len(v.UpdateMembers))] {
			if validSenderUID(m.UID.String()) {
				if av := sanitizeAvatarURL(m.Avatar); av != "" {
					push(avatarControlHint{kind: avatarHintMember, uid: m.UID, avatar: av})
				}
			}
		}
	})
	offFriend := n.c.Handle.OnFriendControl(func(_ context.Context, v event.FriendControl) {
		switch v.Type {
		case event.FriendAdded, event.FriendRequestAccepted, event.FriendUnblocked:
			if validSenderUID(v.UID.String()) {
				push(avatarControlHint{kind: avatarHintFriend, uid: v.UID})
			}
		}
	})
	s.unbinders = append(s.unbinders, offGroup, offFriend)
}

func (n *network) unbindAvatarEvents() {
	if n == nil {
		return
	}
	for _, off := range n.senders.unbinders {
		if off != nil {
			off()
		}
	}
	n.senders.unbinders = nil
	n.senders.bound = false
}

func (n *network) syncAvatarSources(now time.Time) bool {
	s, changed := &n.senders, false
	if profileAvatar != s.lastProfileAvatar {
		old := s.lastProfileAvatar
		s.lastProfileAvatar = profileAvatar
		n.invalidateAvatarIfUnused(old, "", "")
		if profileAvatar != "" && profileAvatar != s.selfRefresh.failedURL {
			photos.clearFailure(profileAvatar)
			n.syncSelfAvatarState(profileAvatar)
		}
		changed = true
	}
	if groups == nil || groups.rev == s.lastGroupsRev {
		return changed
	}
	s.lastGroupsRev = groups.rev
	if s.rowAvatars == nil {
		s.rowAvatars = make(map[model.ID]string, len(groups.rows))
	}
	for _, r := range groups.rows {
		cur := sanitizeAvatarURL(r.Avatar)
		prev, seen := s.rowAvatars[r.ID]
		if seen && prev != cur {
			s.rowAvatars[r.ID] = cur
			if r.Direct {
				uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
				n.applyExternalSenderAvatar(uid, prev, cur, now)
				n.invalidateAvatarIfUnused(prev, uid, r.ID)
			} else {
				gid := model.ID(r.ID.StripGroupPrefix())
				if g, ok := s.groupAvatars[gid]; ok && cur != "" && cur != g.failedURL {
					g.avatar, g.failedURL, g.failures, g.exhausted, g.retry = cur, "", 0, false, time.Time{}
					s.groupAvatars[gid] = g
				}
				photos.clearFailure(cur)
				n.invalidateAvatarIfUnused(prev, "", r.ID)
			}
			changed = true
		} else if !seen && len(s.rowAvatars) < 8192 {
			s.rowAvatars[r.ID] = cur
		}
		if r.Direct && groups.senderPhotos != nil {
			uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
			if e, ok := s.entries[uid]; ok && e.failedURL != "" && groups.senderPhotos[uid.String()] == e.failedURL {
				if e.person.avatar != "" && e.person.avatar != e.failedURL {
					groups.senderPhotos[uid.String()] = e.person.avatar
				} else {
					delete(groups.senderPhotos, uid.String())
				}
			}
		}
	}
	if len(s.rowAvatars) > len(groups.rows)+256 {
		active := make(map[model.ID]bool, len(groups.rows))
		for _, r := range groups.rows {
			active[r.ID] = true
		}
		for id := range s.rowAvatars {
			if !active[id] {
				delete(s.rowAvatars, id)
			}
		}
	}
	return changed
}

func (n *network) drainAvatarControls(now time.Time) bool {
	s := &n.senders
	if s.controls == nil {
		return false
	}
	changed := false
	for range 32 {
		select {
		case h := <-s.controls:
			switch h.kind {
			case avatarHintGroup:
				var oldURL string
				hasRow := false
				if groups != nil {
					for _, r := range groups.rows {
						if !r.Direct && model.ID(r.ID.StripGroupPrefix()) == h.groupID {
							oldURL, hasRow = sanitizeAvatarURL(r.Avatar), true
							break
						}
					}
				}
				if oldURL == "" {
					oldURL = s.groupAvatars[h.groupID].avatar
				}
				photos.invalidate(oldURL)
				if h.avatar != "" {
					photos.invalidate(h.avatar)
					if hasRow && groups.store != nil {
						groups.store.DescribeWithAvatar(h.groupID, "", 0, h.avatar)
					}
					if s.groupAvatars == nil {
						s.groupAvatars = make(map[model.ID]groupAvatarEntry)
					}
					if _, exists := s.groupAvatars[h.groupID]; exists || len(s.groupAvatars) < groupAvatarLimit {
						s.groupAvatars[h.groupID] = groupAvatarEntry{avatar: h.avatar, used: now}
					}
					changed = true
				} else if n.queueGroupAvatarRefresh(h.groupID, oldURL, now) {
					changed = true
				}
			case avatarHintMember:
				if e, ok := s.entries[h.uid]; ok && h.avatar != e.person.avatar && h.avatar != e.failedURL {
					e.version++
					if n.applySenderProfile(h.uid, &e, personChoice{id: h.uid, name: e.person.name, avatar: h.avatar}, now) {
						changed = true
					}
				}
			case avatarHintFriend:
				dup := false
				for _, id := range s.friendRefreshWant {
					if id == h.uid {
						dup = true
						break
					}
				}
				if !dup && len(s.friendRefreshWant) < senderBatchLimit {
					s.friendRefreshWant = append(s.friendRefreshWant, h.uid)
				}
				if e, ok := s.entries[h.uid]; ok {
					old := e.person.avatar
					e.person.avatar, e.failedURL = "", ""
					e.failures, e.imageFailures, e.exhausted = 0, 0, false
					e.retry, e.used = time.Time{}, now
					e.version++
					s.entries[h.uid] = e
					n.invalidateAvatarIfUnused(old, h.uid, model.ID("u"+h.uid.String()))
					photos.invalidateOwner("u:" + h.uid.String())
					changed = true
				}
			}
		default:
			return changed
		}
	}
	return changed
}

func (n *network) pollAvatarRenewal(now time.Time) bool {
	s, changed := &n.senders, false
	if s.renewReady != nil {
		select {
		case r := <-s.renewReady:
			s.renewReady = nil
			for _, id := range r.ids {
				e, ok := s.entries[id]
				if !ok {
					continue
				}
				e.renewInFlight = false
				if r.versions[id] != e.version {
					if e.stale {
						e.stale = false
						n.queueAvatarRenewal(id, &e, e.failedURL, now, true)
					}
					s.entries[id] = e
					continue
				}
				e.stale = false
				newAvatar := sanitizeAvatarURL(r.urls[id])
				if r.err == nil && newAvatar != "" && newAvatar != e.failedURL && !avatarURLExpired(newAvatar, now) {
					if n.applySenderProfile(id, &e, personChoice{id: id, name: e.person.name, avatar: newAvatar}, now) {
						changed = true
					}
					continue
				}
				recordRetry(&e.imageFailures, &e.retry, &e.exhausted, senderMaxImageRetries, now)
				s.entries[id] = e
			}
		default:
		}
	}
	if s.renewReady == nil && len(s.renewWant) > 0 && !now.Before(s.renewDue) && n.c != nil && n.ctx != nil && n.wg != nil {
		ids := make([]model.ID, 0, len(s.renewWant))
		versions := make(map[model.ID]uint64, len(s.renewWant))
		for _, id := range s.renewWant {
			e, ok := s.entries[id]
			if !ok {
				continue
			}
			e.renewQueued = false
			if !e.exhausted && !e.renewInFlight {
				e.renewInFlight = true
				versions[id] = e.version
				ids = append(ids, id)
			}
			s.entries[id] = e
		}
		s.renewWant, s.renewDue = nil, time.Time{}
		if len(ids) > 0 {
			ready := make(chan avatarRenewResult, 1)
			s.renewReady = ready
			n.wg.Go(func() {
				ctx, stop := context.WithTimeout(n.ctx, 10*time.Second)
				defer stop()
				urls, err := fetchAvatarURLs(ctx, n.c, ids)
				if (err != nil || len(urls) == 0) && len(ids) == 1 && ctx.Err() == nil {
					if single, singleErr := fetchFullAvatar(ctx, n.c, ids[0]); singleErr == nil && single != "" {
						urls, err = map[model.ID]string{ids[0]: single}, nil
					}
				}
				ready <- avatarRenewResult{ids: ids, versions: versions, urls: urls, err: err}
			})
		}
	}
	return changed
}

func (n *network) pollFriendProfileRefresh(now time.Time) bool {
	s, changed := &n.senders, false
	if s.friendReady != nil {
		select {
		case r := <-s.friendReady:
			s.friendReady = nil
			if r.err == nil {
				for id, p := range r.profiles {
					if e, ok := s.entries[id]; ok {
						e.version++
						n.applySenderProfile(id, &e, p, now)
					} else {
						n.syncHydratedSenderToGroups(id, p, "")
						photos.clearFailure(p.avatar)
					}
					changed = true
				}
			}
		default:
		}
	}
	if s.friendReady == nil && len(s.friendRefreshWant) > 0 && n.c != nil && n.ctx != nil && n.wg != nil {
		ids := append([]model.ID(nil), s.friendRefreshWant...)
		s.friendRefreshWant = nil
		ready := make(chan senderProfileResult, 1)
		s.friendReady = ready
		n.wg.Go(func() {
			ctx, stop := context.WithTimeout(n.ctx, 10*time.Second)
			defer stop()
			profiles, err := fetchProfilesV2(ctx, n.c, ids, nil, 0)
			ready <- senderProfileResult{ids: ids, profiles: profiles, err: err}
		})
	}
	return changed
}

func (n *network) pollGroupAvatarRefresh(now time.Time) bool {
	s, changed := &n.senders, false
	if s.groupReady != nil {
		select {
		case r := <-s.groupReady:
			s.groupReady = nil
			if g, ok := s.groupAvatars[r.id]; ok {
				g.inFlight, g.used = false, now
				if r.err == nil && r.avatar != "" && r.avatar != g.failedURL {
					old, oldFailed := g.avatar, g.failedURL
					g.avatar, g.failedURL, g.failures, g.exhausted, g.retry = r.avatar, "", 0, false, time.Time{}
					s.groupAvatars[r.id] = g
					if groups != nil && groups.store != nil {
						for _, row := range groups.rows {
							if !row.Direct && model.ID(row.ID.StripGroupPrefix()) == r.id {
								name := ""
								if row.Name == "" {
									name = r.name
								}
								groups.store.DescribeWithAvatar(r.id, name, r.count, r.avatar)
								if s.rowAvatars != nil {
									s.rowAvatars[row.ID] = r.avatar
								}
								break
							}
						}
					}
					if old != r.avatar {
						n.invalidateAvatarIfUnused(old, "", r.id)
					}
					if oldFailed != r.avatar {
						n.invalidateAvatarIfUnused(oldFailed, "", r.id)
					}
					photos.clearFailure(r.avatar)
					changed = true
				} else {
					recordRetry(&g.failures, &g.retry, &g.exhausted, groupAvatarRetryLimit, now)
					s.groupAvatars[r.id] = g
				}
			}
		default:
		}
	}
	if s.groupReady == nil && len(s.groupWant) > 0 && n.c != nil && n.ctx != nil && n.wg != nil {
		gid := s.groupWant[0]
		s.groupWant = s.groupWant[1:]
		if g, ok := s.groupAvatars[gid]; ok {
			g.queued = false
			if !g.exhausted {
				g.inFlight = true
				s.groupAvatars[gid] = g
				ready := make(chan groupAvatarResult, 1)
				s.groupReady = ready
				n.wg.Go(func() {
					ctx, stop := context.WithTimeout(n.ctx, 10*time.Second)
					defer stop()
					info, err := n.c.Group.GetInfo(ctx, gid)
					res := groupAvatarResult{id: gid, err: err}
					if err == nil && info != nil {
						res.name, res.count, res.avatar = info.Name, info.TotalMember, sanitizeAvatarURL(info.Avatar)
					}
					ready <- res
				})
			} else {
				s.groupAvatars[gid] = g
			}
		}
	}
	return changed
}

func (n *network) pollSelfAvatarRefresh(now time.Time) bool {
	sr := &n.senders.selfRefresh
	if sr.ready == nil {
		return false
	}
	select {
	case r := <-sr.ready:
		sr.ready, sr.inFlight = nil, false
		if r.err == nil && r.avatar != "" && r.avatar != sr.failedURL {
			old, oldFailed := profileAvatar, sr.failedURL
			profileAvatar = r.avatar
			if r.name != "" {
				profileName = r.name
			}
			n.syncSelfAvatarState(r.avatar)
			if old != r.avatar {
				n.invalidateAvatarIfUnused(old, "", "")
			}
			if oldFailed != r.avatar {
				n.invalidateAvatarIfUnused(oldFailed, "", "")
			}
			photos.bindOwner("self", profileAvatar)
			photos.clearFailure(r.avatar)
			return true
		}
		recordRetry(&sr.failures, &sr.retry, &sr.exhausted, selfAvatarRetryLimit, now)
		return false
	default:
		return false
	}
}

func (n *network) pollSenderProfiles(now time.Time) bool {
	if n == nil {
		return false
	}
	n.bindAvatarEvents()
	s := &n.senders
	changed := n.syncAvatarSources(now)
	if n.drainAvatarControls(now) {
		changed = true
	}
	if s.ready != nil {
		select {
		case r := <-s.ready:
			s.ready = nil
			for _, id := range r.ids {
				e, ok := s.entries[id]
				if !ok {
					continue
				}
				e.inFlight = false
				if r.versions[id] != e.version {
					if e.stale {
						e.stale = false
						n.queueSender(id, &e, now, true)
					}
					s.entries[id] = e
					continue
				}
				e.stale = false
				if r.err != nil {
					recordRetry(&e.failures, &e.retry, &e.exhausted, senderMaxRetries, now)
					s.entries[id] = e
					continue
				}
				if p, found := r.profiles[id]; found {
					newAvatar := sanitizeAvatarURL(p.avatar)
					if e.failedURL != "" && newAvatar == e.failedURL {
						e.failures = 0
						if p.name != "" && e.person.name != p.name {
							e.person.name, changed = p.name, true
						}
						e.person.avatar = ""
						recordRetry(&e.imageFailures, &e.retry, &e.exhausted, senderMaxImageRetries, now)
						s.entries[id] = e
						continue
					}
					if n.applySenderProfile(id, &e, p, now) {
						changed = true
					}
				} else {
					recordRetry(&e.failures, &e.retry, &e.exhausted, senderMaxRetries, now)
					s.entries[id] = e
				}
			}
		default:
		}
	}
	if s.ready == nil && len(s.want) > 0 && !now.Before(s.due) && n.c != nil && n.ctx != nil && n.wg != nil {
		ids := make([]model.ID, 0, len(s.want))
		versions := make(map[model.ID]uint64, len(s.want))
		for _, id := range s.want {
			e, ok := s.entries[id]
			if !ok {
				continue
			}
			e.queued = false
			if !e.exhausted && !e.inFlight {
				e.inFlight = true
				versions[id] = e.version
				ids = append(ids, id)
			}
			s.entries[id] = e
		}
		s.want, s.due = nil, time.Time{}
		if len(ids) > 0 {
			ready := make(chan senderProfileResult, 1)
			s.ready = ready
			n.wg.Go(func() {
				ctx, stop := context.WithTimeout(n.ctx, 10*time.Second)
				defer stop()
				raw, err := n.c.Profile.GetMiniProfiles(ctx, ids)
				r := senderProfileResult{ids: ids, versions: versions, err: err}
				if err == nil {
					r.profiles = memberProfiles(raw, ids)
				}
				ready <- r
			})
		}
	}
	if n.pollAvatarRenewal(now) {
		changed = true
	}
	if n.pollFriendProfileRefresh(now) {
		changed = true
	}
	if n.pollGroupAvatarRefresh(now) {
		changed = true
	}
	if n.pollSelfAvatarRefresh(now) {
		changed = true
	}
	return changed
}
