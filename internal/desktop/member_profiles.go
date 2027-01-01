package desktop

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

// decodeZaloProfileTypeFlags decodes Zalo PC's profile.type bitmask and oaInfo
// object (compact-app-pc.pretty.js:418612-418658):
//   - isOA:       type > 0 (and not bot) || hasOAInfo
//   - oaVerified: type.toString(2).length >= 3 && bits[2] === '1'
//   - isBot:      type.toString(2).length >= 4 && bits[0] === '1'
func decodeZaloProfileTypeFlags(profileType int64, hasOAInfo bool) (isOA, oaVerified, isBot bool) {
	if profileType > 0 {
		bits := strconv.FormatInt(profileType, 2)
		if len(bits) >= 4 && bits[0] == '1' {
			isBot = true
		}
		if !isBot {
			isOA = true
			if len(bits) >= 3 && bits[2] == '1' {
				oaVerified = true
			}
		}
	}
	if hasOAInfo && !isBot {
		isOA = true
	}
	return isOA, oaVerified, isBot
}

func parseWireInt64(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	s = strings.Trim(s, `"`)
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseOAInfoFlags(raw json.RawMessage) (hasOAInfo, verified bool) {
	if len(raw) == 0 {
		return false, false
	}
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == `""` || s == "false" || s == "0" {
		return false, false
	}
	obj := boardObject(decodeObject(raw))
	if obj == nil {
		return false, false
	}
	hasOAInfo = true
	verified = cloudFlag(obj["isVerified"]) || cloudFlag(obj["verified"]) || cloudFlag(obj["isOAVerified"]) || cloudFlag(obj["oaVerify"]) || cloudFlag(obj["verify"])
	return hasOAInfo, verified
}

func applyPeerTypeFlags(uid model.ID, isOA, oaVerified, isBot bool) {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return
	}
	if oaVerified && !isBot {
		isOA = true
	}
	peerMetaMu.Lock()
	meta := peerHeaderBook[id]
	changed := !meta.TypeKnown
	meta.TypeKnown = true
	if isOA && !meta.IsOA {
		meta.IsOA = true
		changed = true
	}
	if oaVerified && !meta.OAVerified {
		meta.IsOA = true
		meta.OAVerified = true
		changed = true
	}
	if isBot && !meta.IsBot {
		meta.IsBot = true
		changed = true
	}
	if len(peerHeaderBook) >= peerHeaderCacheMaxSize {
		clear(peerHeaderBook)
	}
	peerHeaderBook[id] = meta
	peerMetaMu.Unlock()
	if meta.IsOA || meta.OAVerified {
		if groups != nil && groups.store != nil {
			groups.store.SetOAFlags("u"+id, meta.IsOA, meta.OAVerified)
		}
	}
	if changed && (meta.IsOA || meta.OAVerified || meta.IsBot) {
		peerHeaderDirty.Store(true)
		wakeUI()
	}
}

func isPeerTypeKnown(uid model.ID) bool {
	id := normalizeHeaderUID(uid)
	if id == "" {
		return true
	}
	peerMetaMu.RLock()
	known := peerHeaderBook[id].TypeKnown
	peerMetaMu.RUnlock()
	return known
}

const memberProfileBatchLimit = 32

var socialAvatarTried = map[*socialDialog]map[model.ID]bool{}

// normalizeTrustedAvatarURL upgrades protocol-relative ("//...") and plain
// "http://" Zalo CDN URLs to "https://" and validates them via sanitizeAvatarURL
// so untrusted hosts are still strictly rejected.
func normalizeTrustedAvatarURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	} else if len(s) >= 7 && strings.EqualFold(s[:7], "http://") {
		s = "https://" + s[7:]
	}
	return sanitizeAvatarURL(s)
}

// drawMemberAvatar renders a circular member avatar using the dedicated photos
// avatar cache (NEVER previews/previewTextureLimit=6) and falls back to the
// 6-color Zalo drawFallbackAvatar (NEVER initialAvatar blue letter circles).
func drawMemberAvatar(slot int, uid, name, avatar string, x, y, d int) {
	clean := normalizeTrustedAvatarURL(avatar)
	if clean != "" && photos != nil {
		owner := ""
		if strings.TrimSpace(uid) != "" {
			owner = "m:" + strings.TrimSpace(uid)
		}
		if owner != "" {
			if photos.showOwner(owner, clean, x, y, d) {
				return
			}
		} else if photos.show(clean, x, y, d) {
			return
		}
	}
	if slot >= 0 && slot < len(people) {
		user(slot, x, y, d)
		return
	}
	drawFallbackAvatar(uid, name, x, y, d)
}

// drawAdminKeyBadge overlays the 16x16 dark circular admin key badge at the
// bottom-right of a circular avatar: Gold (#ffd95c) for Leader, Silver (#ffffff) for Deputy.
func drawAdminKeyBadge(role string, ax, ay, d int) {
	var keyColor uint32
	switch role {
	case "Trưởng nhóm":
		keyColor = 0xffd95c
	case "Phó nhóm":
		keyColor = white
	default:
		return
	}
	bx := ax + d - 16
	by := ay + d - 16
	boxAlpha(bx, by, 16, 16, 8, 0x000000, 120)
	strokeBoxAlpha(bx, by, 16, 16, 8, 0xffffff, 96)
	ico("Key_24_Filled", bx+8, by+8, 10, keyColor)
}

func dialogTriedSet(d *socialDialog) map[model.ID]bool {
	if d == nil {
		return nil
	}
	if len(socialAvatarTried) > 8 {
		for k := range socialAvatarTried {
			if k != d && k != social {
				delete(socialAvatarTried, k)
			}
		}
	}
	set := socialAvatarTried[d]
	if set == nil {
		set = map[model.ID]bool{}
		socialAvatarTried[d] = set
	}
	return set
}

// collectMemberHydrateIDs picks up to memberProfileBatchLimit members near the
// current viewport that lack a real display name or avatar URL, marking each as
// attempted so users who genuinely have no avatar never trigger retry loops.
func collectMemberHydrateIDs(choices []personChoice, filtered []int, offset int, tried map[model.ID]bool) []model.ID {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(filtered) {
		return nil
	}
	var ids []model.ID
	end := min(len(filtered), offset+memberProfileBatchLimit)
	for j := offset; j < end; j++ {
		idx := filtered[j]
		if idx < 0 || idx >= len(choices) {
			continue
		}
		p := &choices[idx]
		if !validSenderUID(p.id.String()) {
			p.missing = false
			continue
		}
		needsAvatar := p.avatar == "" && p.slot < 0
		if !p.missing && !needsAvatar {
			continue
		}
		if tried != nil && tried[p.id] {
			p.missing = false
			continue
		}
		p.missing = false
		if tried != nil {
			tried[p.id] = true
		}
		ids = append(ids, p.id)
	}
	return ids
}

// fetchMemberProfileBatch hydrates member names and avatar URLs. When versioned
// memVerList entries are present, GetGroupMembers is queried first (preserving
// cached group member avatars), with GetMiniProfiles filling any remaining IDs.
func fetchMemberProfileBatch(ctx context.Context, c *zalo.Client, ids []model.ID, versions map[model.ID]string) map[model.ID]personChoice {
	if c == nil || c.Profile == nil || len(ids) == 0 {
		return nil
	}
	resolved := make(map[model.ID]personChoice, len(ids))
	mergeInto := func(src map[model.ID]personChoice) {
		for id, v := range src {
			v.avatar = normalizeTrustedAvatarURL(v.avatar)
			cur, ok := resolved[id]
			if !ok {
				resolved[id] = v
				continue
			}
			if cur.name == "" && v.name != "" {
				cur.name = v.name
			}
			if cur.avatar == "" && v.avatar != "" {
				cur.avatar = v.avatar
			}
			resolved[id] = cur
		}
	}

	if len(versions) > 0 {
		var versionedEntries []string
		var fallbackIDs []model.ID
		for _, id := range ids {
			if entry, ok := versions[id]; ok && strings.TrimSpace(entry) != "" {
				if strings.Contains(entry, "_") {
					versionedEntries = append(versionedEntries, strings.TrimSpace(entry))
				} else {
					versionedEntries = append(versionedEntries, id.String()+"_"+strings.TrimSpace(entry))
				}
			} else {
				fallbackIDs = append(fallbackIDs, id)
			}
		}
		if len(versionedEntries) > 0 {
			if gm, err := fetchGroupMemberProfiles(ctx, c, versionedEntries); err == nil {
				mergeInto(gm)
			}
			for _, id := range ids {
				if p, ok := resolved[id]; !ok || (p.name == "" && p.avatar == "") {
					fallbackIDs = append(fallbackIDs, id)
				}
			}
		}
		if len(fallbackIDs) > 0 && ctx.Err() == nil {
			if raw, err := c.Profile.GetMiniProfiles(ctx, fallbackIDs); err == nil {
				mergeInto(memberProfiles(raw, fallbackIDs))
			}
		}
		return resolved
	}

	raw, err := c.Profile.GetMiniProfiles(ctx, ids)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		// Fallback to GetGroupMembers when mini-profile batch fails.
		profiles, fallbackErr := fetchGroupMemberProfiles(ctx, c, versionedMemberIDs(ids, nil))
		if fallbackErr != nil {
			return nil
		}
		mergeInto(profiles)
		return resolved
	}
	mergeInto(memberProfiles(raw, ids))
	return resolved
}

// getgi may return only membership versions outside the first page. Fetch
// names and avatars near the viewport, without opening conversations or
// importing non-friends into the account's contact list. Closing the dialog
// cancels its own batch.
func (d *socialDialog) pollProfiles() bool {
	if d == nil {
		return false
	}
	if d.profiles != nil {
		select {
		case profiles := <-d.profiles:
			d.profiles, d.stopProfiles = nil, nil
			for i, p := range d.choices {
				if v, ok := profiles[p.id]; ok {
					if v.name != "" {
						d.choices[i].name = v.name
					}
					if av := normalizeTrustedAvatarURL(v.avatar); av != "" {
						d.choices[i].avatar = av
					}
				}
			}
			if d.query != "" && len(profiles) > 0 {
				d.filter()
			}
			return len(profiles) > 0
		default:
			return false
		}
	}
	if online == nil || online.c == nil || online.ctx == nil || online.wg == nil {
		return false
	}
	ids := collectMemberHydrateIDs(d.choices, d.filtered, d.offset, dialogTriedSet(d))
	if len(ids) == 0 {
		return false
	}
	c := online.c
	ch := make(chan map[model.ID]personChoice, 1)
	ctx, stop := context.WithTimeout(online.ctx, 10*time.Second)
	d.profiles, d.stopProfiles = ch, stop
	online.wg.Go(func() {
		defer stop()
		ch <- fetchMemberProfileBatch(ctx, c, ids, nil)
		wakeUI()
	})
	return false
}

func versionedMemberIDs(ids []model.ID, versions map[model.ID]string) []string {
	seen := make(map[model.ID]bool, len(ids))
	out := make([]string, 0, min(len(ids), memberProfileBatchLimit))
	for _, id := range ids {
		uid := strings.TrimSpace(id.String())
		if !validSenderUID(uid) {
			continue
		}
		key := model.ID(uid)
		if seen[key] {
			continue
		}
		seen[key] = true
		ver := "0"
		if versions != nil {
			if v := strings.TrimSpace(versions[key]); v != "" && strings.Trim(v, "0123456789") == "" {
				ver = v
			}
		}
		out = append(out, uid+"_"+ver)
		if len(out) >= memberProfileBatchLimit {
			break
		}
	}
	return out
}

func fetchGroupMemberProfiles(ctx context.Context, c *zalo.Client, friendVersionMap []string) (map[model.ID]personChoice, error) {
	if c == nil || c.Profile == nil || len(friendVersionMap) == 0 {
		return nil, nil
	}
	batch := make([]string, 0, min(len(friendVersionMap), memberProfileBatchLimit))
	ids := make([]model.ID, 0, min(len(friendVersionMap), memberProfileBatchLimit))
	seen := make(map[model.ID]bool, len(friendVersionMap))
	for _, entry := range friendVersionMap {
		uid, ver, hasVer := strings.Cut(strings.TrimSpace(entry), "_")
		if !validSenderUID(uid) {
			continue
		}
		if !hasVer || ver == "" || strings.Trim(ver, "0123456789") != "" {
			ver = "0"
		}
		id := model.ID(uid)
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		batch = append(batch, uid+"_"+ver)
		if len(batch) >= memberProfileBatchLimit {
			break
		}
	}
	if len(batch) == 0 {
		return nil, nil
	}
	raw, err := c.Profile.GetGroupMembers(ctx, batch)
	if err != nil {
		return nil, err
	}
	return memberProfiles(raw, ids), nil
}

func fetchProfilesV2(ctx context.Context, c *zalo.Client, uids []model.ID, versions map[model.ID]string, phonebookVersion int64) (map[model.ID]personChoice, error) {
	if c == nil || c.Profile == nil || len(uids) == 0 {
		return nil, nil
	}
	vmap := versionedMemberIDs(uids, versions)
	if len(vmap) == 0 {
		return nil, nil
	}
	ids := make([]model.ID, 0, len(vmap))
	for _, entry := range vmap {
		uid, _, _ := strings.Cut(entry, "_")
		ids = append(ids, model.ID(uid))
	}
	raw, err := c.Profile.GetProfilesV2(ctx, vmap, phonebookVersion)
	if err != nil {
		return nil, err
	}
	return memberProfiles(raw, ids), nil
}

func memberProfiles(raw json.RawMessage, ids []model.ID) map[model.ID]personChoice {
	type wireProfile struct {
		UserID, ID, UID                 model.ID
		DisplayName, DName, ZaloName    string
		Name, Dpn                       string
		Avatar, Avt, AvatarURL, FullAvt string
		Avatar25                        string          `json:"avatar_25"`
		Avatar120                       string          `json:"avatar_120"`
		AvatarURLSnake                  string          `json:"avatar_url"`
		FullAvatarSnake                 string          `json:"full_avatar"`
		Type                            json.RawMessage `json:"type"`
		AccountType                     json.RawMessage `json:"accountType"`
		UserType                        json.RawMessage `json:"userType"`
		OAInfo                          json.RawMessage `json:"oaInfo"`
		IsOA                            json.RawMessage `json:"isOA"`
		OA                              json.RawMessage `json:"oa"`
		IsVerified                      json.RawMessage `json:"isVerified"`
		IsOAVerified                    json.RawMessage `json:"isOAVerified"`
		Verified                        json.RawMessage `json:"verified"`
		OAVerify                        json.RawMessage `json:"oaVerify"`
		IsBot                           json.RawMessage `json:"isBot"`
		IsZBot                          json.RawMessage `json:"isZBot"`
		ZBot                            json.RawMessage `json:"zbot"`
	}
	allowed := make(map[model.ID]bool, len(ids))
	for _, id := range ids {
		allowed[id] = true
	}
	out := make(map[model.ID]personChoice)
	add := func(key model.ID, v wireProfile) {
		keyID := key
		if idPart, verPart, ok := strings.Cut(string(key), "_"); ok && validSenderUID(idPart) && verPart != "" && strings.Trim(verPart, "0123456789") == "" {
			keyID = model.ID(idPart)
		}
		id := v.UserID
		if id == "" {
			id = v.ID
		}
		if id == "" {
			id = v.UID
		}
		if id == "" {
			id = keyID
		}
		if !allowed[id] || keyID != "" && id != keyID {
			return
		}
		hasOAInfo, oaInfoVerified := parseOAInfoFlags(v.OAInfo)
		isOA, oaVerified, isBot := decodeZaloProfileTypeFlags(parseWireInt64(v.Type), hasOAInfo)
		if oaInfoVerified {
			oaVerified = true
		}
		if cloudFlag(v.IsBot) || cloudFlag(v.IsZBot) || cloudFlag(v.ZBot) || parseWireInt64(v.UserType) == 2 {
			isBot = true
			isOA = false
			oaVerified = false
		}
		if !isBot {
			if cloudFlag(v.IsOA) || cloudFlag(v.OA) || parseWireInt64(v.AccountType) == 1 {
				isOA = true
			}
			if cloudFlag(v.IsOAVerified) || cloudFlag(v.IsVerified) || cloudFlag(v.Verified) || cloudFlag(v.OAVerify) {
				isOA = true
				oaVerified = true
			}
		}
		applyPeerTypeFlags(id, isOA, oaVerified, isBot)

		var avatar string
		for _, cand := range []string{v.Avatar, v.Avt, v.Avatar120, v.Avatar25, v.AvatarURL, v.AvatarURLSnake, v.FullAvt, v.FullAvatarSnake} {
			if clean := normalizeTrustedAvatarURL(cand); clean != "" {
				avatar = clean
				break
			}
		}
		var name string
		for _, cand := range []string{v.DisplayName, v.DName, v.Dpn, v.ZaloName, v.Name} {
			if cand = strings.TrimSpace(cand); cand != "" {
				name = cand
				break
			}
		}
		if existing, ok := out[id]; ok {
			if existing.name == "" && name != "" {
				existing.name = name
			}
			if existing.avatar == "" && avatar != "" {
				existing.avatar = avatar
			}
			out[id] = existing
			return
		}
		if name != "" || avatar != "" {
			out[id] = personChoice{id: id, slot: -1, name: name, avatar: avatar}
		}
	}
	parseBlock := func(block json.RawMessage) {
		block = decodeObject(block)
		if len(block) == 0 {
			return
		}
		var byID map[model.ID]wireProfile
		if json.Unmarshal(block, &byID) == nil {
			for k, p := range byID {
				add(k, p)
			}
			return
		}
		var list []wireProfile
		if json.Unmarshal(block, &list) == nil {
			for _, p := range list {
				add("", p)
			}
		}
	}
	data := decodeObject(raw)
	// Current profile responses may wrap UID maps in named containers such as
	// profiles, users, changed_profiles, unchangeds_profile (actual Zalo wire key),
	// or unchanged_profiles. Only unwrap known containers, never recursively import
	// unrelated account metadata.
	for range 3 {
		var env map[string]json.RawMessage
		if json.Unmarshal(data, &env) != nil {
			break
		}
		foundNamed := false
		for _, key := range []string{"changed_profiles", "unchangeds_profile", "unchanged_profiles"} {
			if v := env[key]; len(v) > 0 {
				parseBlock(v)
				foundNamed = true
			}
		}
		if foundNamed {
			return out
		}
		var next json.RawMessage
		for _, key := range []string{"profiles", "users"} {
			if v := env[key]; len(v) > 0 {
				next = decodeObject(v)
				break
			}
		}
		if len(next) == 0 {
			break
		}
		data = next
	}
	parseBlock(data)
	return out
}
