package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

type friendPhotoHit struct {
	id     model.ID
	url    string
	bounds rect
}
type friendExtras struct {
	photos  [3]string
	expires time.Time
}

type friendCardResult struct {
	id    model.ID
	extra friendExtras
}

type friendCardCache struct {
	// Owned by the UI goroutine. Preserve the short profile cache across
	// switches and never share it between accounts.
	entries map[model.ID]friendExtras
	pending map[model.ID]bool
	reply   chan friendCardResult
}

func decodeFriendExtras(raw json.RawMessage) friendExtras {
	var body struct {
		Photos []string `json:"photos"`
	}
	var result friendExtras
	if json.Unmarshal(decodeObject(raw), &body) != nil {
		return result
	}
	if len(body.Photos) >= 3 {
		for i := range result.photos {
			link := sanitizeProfileURL(body.Photos[i])
			if link == "" {
				result.photos = [3]string{}
				break
			}
			result.photos[i] = link
		}
	}
	return result
}
func (fc *friendCardCache) poll(now time.Time) bool {
	changed := false
	for {
		select {
		case result := <-fc.reply:
			delete(fc.pending, result.id)
			if len(fc.entries) >= 128 {
				var oldest model.ID
				for id, item := range fc.entries {
					if oldest == "" || item.expires.Before(fc.entries[oldest].expires) {
						oldest = id
					}
				}
				delete(fc.entries, oldest)
			}
			if result.extra.expires.After(now) {
				fc.entries[result.id] = result.extra
			}
			changed = true
		default:
			return changed
		}
	}
}
func (n *network) friendCardExtra(id model.ID, now time.Time) friendExtras {
	if n == nil || n.closed.Load() || n.c == nil || n.c.Profile == nil || n.ctx == nil || n.ctx.Err() != nil || n.wg == nil {
		return friendExtras{}
	}
	uid := model.ID(strings.TrimPrefix(id.String(), "u"))
	if !validID(uid) || uid == n.c.SelfID() || isCloudOfMeThread(n.c, id) || !chatAccess(id) {
		return friendExtras{}
	}
	fc := &n.friendCards
	if v, ok := fc.entries[id]; ok && now.Before(v.expires) {
		return v
	}
	if fc.pending[id] || len(fc.pending) >= 4 || n.current != id {
		return friendExtras{}
	}
	if fc.reply == nil {
		fc.entries = make(map[model.ID]friendExtras)
		fc.pending = make(map[model.ID]bool)
		fc.reply = make(chan friendCardResult, 4)
	}
	fc.pending[id] = true
	reply, c, base := fc.reply, n.c, n.ctx
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(base, 8*time.Second)
		defer cancel()
		raw, err := c.Profile.GetExtraFor(ctx, uid)
		extra := decodeFriendExtras(raw)
		ttl := 5 * time.Minute
		if err != nil {
			ttl = 30 * time.Second
		}
		extra.expires = time.Now().Add(ttl)
		select {
		case reply <- friendCardResult{id, extra}:
			wakeUI()
		case <-base.Done():
		}
	})
	return friendExtras{}
}

func friendStartEligible(g *groupView, slot, count int) bool {
	if g == nil || slot < 0 || slot >= len(g.rows) || count > 5 || g.syncing || !g.atLatest() || g.older >= 0 || !g.noOlder {
		return false
	}
	r := g.rows[slot]
	return r.Direct && r.Friend && !r.Blocked && !r.Removed && !r.Left && !isThreadOARow(r) && !isThreadBotRow(r) &&
		!hiddenChat(r.ID) && (online == nil || online.c == nil || !isCloudOfMeThread(online.c, r.ID) && normalizeHeaderUID(r.ID) != online.c.SelfID())
}

func friendPhotoAt(x, y int) (friendPhotoHit, bool) {
	if len(timelineFriendPhotos) == 0 || groups == nil || !friendStartEligible(groups, selected, len(groups.page)) {
		return friendPhotoHit{}, false
	}
	for _, hit := range timelineFriendPhotos {
		if groups.rows[selected].ID == hit.id && timelineRectContains(hit.bounds, x, y) && chatAccess(hit.id) {
			return hit, true
		}
	}
	return friendPhotoHit{}, false
}

// Renderer fallback for short friend threads (no more local messages).
// No history-complete assertion follows from reaching a local page boundary.
func (g *groupView) drawFriendStartCard(middle, right, bottom, top, count int) bool {
	if !friendStartEligible(g, selected, count) {
		return false
	}
	w := min(342, 2*(right-middle)-28)
	if w < 210 || bottom-top < 91 {
		return false
	}
	r := g.rows[selected]
	name := r.Name
	if selected < len(people) && strings.TrimSpace(people[selected].name) != "" {
		name = people[selected].name
	}
	if name == "" {
		return false
	}
	extra := online.friendCardExtra(r.ID, time.Now())
	h := 86
	images := extra.photos[0] != "" && w >= 326 && bottom-top >= 203
	// The fallback in ChatEmptyFriend (renderer 15758) comes from
	// friendInfo.cover, independently of the profile-extra request.
	var coverURL string
	if !images && extra.photos[0] == "" && g.store != nil && bottom-top >= 209 {
		coverURL = g.store.FriendCover(normalizeHeaderUID(r.ID))
	}
	cover := coverURL != ""
	if images {
		h += 110
	} else if cover {
		h += 118
	}
	x, y := middle-w/2, bottom-h-4
	if count == 0 {
		y = top + (bottom-top-h)/2
	}
	box(x, y, w, h, 10, theme.bg)
	drawContactAvatar(selected, r.ID.String(), name, r.Avatar, x+12, y+13, 60)
	str(x+87, y+21, 14, trim(name, w-99, 14, 1), theme.fg, 1)
	for i, line := range wrapText("Hãy bắt đầu cùng nhau chia sẻ những câu chuyện thú vị", w-99, 2) {
		str(x+87, y+42+i*20, 14, line, theme.sub, 0)
	}
	if images {
		for i, url := range extra.photos {
			left, py := x+(w-318)/2+i*110, y+86
			if tex := previewTexture(url); tex != nil {
				drawPreviewCover(tex, left, py, 98, 98)
			} else {
				box(left, py, 98, 98, 4, theme.field)
			}
			timelineFriendPhotos = append(timelineFriendPhotos, friendPhotoHit{r.ID, url, rr(left, py, 98, 98)})
		}
	} else if cover {
		if tex := previewTexture(coverURL); tex != nil {
			drawPreviewCover(tex, x, y+86, w, 118)
		}
	}
	return true
}
