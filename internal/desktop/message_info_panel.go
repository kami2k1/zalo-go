package desktop

import (
	"context"
	"fmt"
	"slices"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// PC msg-info-popup (814628–815207). Receipt details load on open and
// remain bound to this particular conversation, account and popup.
type messageInfoPanel struct {
	owner      *network
	view       *groupView
	snap       messageInfoSnapshot
	msg        inbox.Message
	members    map[model.ID]personChoice
	restricted bool
	offset     int
}

func (p *messageInfoPanel) current() (inbox.Row, bool) {
	if p.view == nil || groups != p.view || online != p.owner || selected < 0 || selected >= len(p.view.rows) {
		return inbox.Row{}, false
	}
	row := p.view.rows[selected]
	return row, row.ID == p.snap.threadID && !row.Removed && !row.Left
}

func (p *messageInfoPanel) showPeers() bool {
	row, ok := p.current()
	return ok && !p.restricted && p.msg.Self && !p.snap.recalled && !p.snap.expired && !p.msg.Transient &&
		!p.msg.DeletedForMe && !p.msg.HasProvisionalID() && validID(model.ID(p.msg.ID)) && !isCloudThreadSlot(selected) && canShowReceiptPeers(p.owner, row)
}

func openMessageInfoPanel(row inbox.Row, m inbox.Message, snap messageInfoSnapshot) {
	d := newSheet("Thông tin tin nhắn", nil)
	p := &messageInfoPanel{owner: online, view: groups, snap: snap, msg: m, members: map[model.ID]personChoice{}}
	d.panel = p
	if !p.showPeers() {
		p.snap.seenPeers, p.snap.deliveredOnly = nil, nil
		return
	}
	for slot, r := range groups.rows {
		if !r.Direct || slot >= len(people) {
			continue
		}
		uid := normalizeUserID(r.ID)
		p.members[uid] = personChoice{id: uid, slot: slot, name: people[slot].name, avatar: r.Avatar}
	}
	n := p.owner
	if n == nil || n.c == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() ||
		n.left(row.ID) || row.IsE2EE || row.LastE2EE || n.isE2EE(row.ID) || m.LocalID != "" && m.ID == m.LocalID {
		return
	}
	d.asyncFor(false, 8*time.Second, func(ctx context.Context, c *zalo.Client) (func(), error) {
		result := queryMessageStatus(ctx, c, normalizeOutboxThread(row.ID), row.Direct, m.ID)
		if result == nil || ctx.Err() != nil {
			return nil, nil
		}
		return func() {
			if sheet != d || !p.showPeers() || n.closed.Load() || n.left(row.ID) {
				return
			}
			if result.restricted {
				p.restricted = true
				p.snap.seenPeers, p.snap.deliveredOnly = nil, nil
				return
			}
			for _, person := range groupRoster(result.info, nil) {
				if existing, ok := p.members[person.id]; ok && existing.name != "" {
					continue
				}
				p.members[person.id] = person
			}
			for _, level := range []byte{readByPeer, delivered} {
				var ids []model.ID
				for id, k := range result.levels {
					if k == level {
						ids = append(ids, id)
					}
				}
				if len(ids) > 0 {
					slices.Sort(ids)
					n.recordReceipt(row.ID, model.ID(m.ID), m.ClientID, level, ids)
				}
			}
			detail := messageReceiptDetail(n, row, m)
			for id, k := range result.levels {
				detail.peers[id] = max(k, detail.peers[id])
			}
			updated := buildMessageInfoSnapshot(m, row.ID, snap.threadName, c.SelfID(), time.Now().UnixMilli(), "", detail, nil)
			p.snap.seenPeers, p.snap.deliveredOnly = updated.seenPeers, updated.deliveredOnly
		}, nil
	})
}

type messageInfoLayout struct {
	box, close, list shellRect
	note             string
	total            int
	peers            [2][]messagePerson
}

func (p *messageInfoPanel) layout() messageInfoLayout {
	var l messageInfoLayout
	if p.showPeers() {
		l.peers = [2][]messagePerson{p.snap.seenPeers, p.snap.deliveredOnly}
		for _, list := range l.peers {
			if len(list) > 0 {
				l.total += 25 + 60*((len(list)+2)/3)
			}
		}
	}
	if row, ok := p.current(); ok && !row.Direct {
		var c *zalo.Client
		if p.owner != nil {
			c = p.owner.c
		}
		cfg := c.ChatDisplayConfig()
		policy := policyForThread(row.ID)
		if policy.Setting.LockViewMember == 0 || isAdminRole(policy.Role) {
			if cfg.CommunityEnabled && cfg.CommunityThreshold < 9999 {
				l.note = "(*) Thông tin chi tiết “Đã xem”, “Đã nhận” không hỗ trợ cho Cộng đồng"
			} else if !cfg.CommunityEnabled && cfg.MaxGroupSeen < 9999 {
				l.note = fmt.Sprintf("(*) Thông tin chi tiết “Đã xem”, “Đã nhận” chỉ hiển thị với nhóm không quá %d người", cfg.MaxGroupSeen)
			}
		}
	}
	footer := 8
	if l.note != "" {
		footer = 46
	}
	w := min(500, max(1, W-24))
	h := min(max(1, H-24), 166+min(340, l.total)+footer)
	x, y := (W-w)/2, (H-h)/2
	l.box = shellRect{x, y, w, h}
	l.close = shellRect{x + w - 44, y + 4, 40, 40}
	l.list = shellRect{x + 12, y + 166, max(1, w-24), max(0, h-166-footer)}
	p.offset = min(max(0, p.offset), max(0, l.total-l.list.H))
	return l
}

func (p *messageInfoPanel) person(uid model.ID) personChoice {
	person, ok := p.members[uid]
	if !ok {
		person = personChoice{id: uid, name: uid.String(), slot: -1}
	}
	if person.avatar == "" && p.view != nil {
		person.avatar = p.view.senderPhotos[uid.String()]
	}
	if person.avatar == "" && p.owner != nil {
		person.avatar = p.owner.senderPhoto(uid.String())
	}
	return person
}

func (p *messageInfoPanel) cells(l messageInfoLayout, header func(int, string), person func(shellRect, model.ID)) {
	y := l.list.Y - p.offset
	w := l.list.W / 3
	for i, list := range l.peers {
		if len(list) == 0 {
			continue
		}
		if header != nil && y+25 > l.list.Y && y < l.list.bottom() {
			header(y, fmt.Sprintf("%s (%d)", [2]string{"Đã xem", "Đã nhận"}[i], len(list)))
		}
		y += 25
		for j, item := range list {
			r := shellRect{l.list.X + (j%3)*w, y + (j/3)*60, w, 60}
			if r.Y >= l.list.bottom() {
				return
			}
			if r.bottom() > l.list.Y {
				person(r, item.uid)
			}
		}
		y += 60 * ((len(list) + 2) / 3)
	}
}

func (p *messageInfoPanel) draw(d *deskSheet) {
	l := p.layout()
	b := l.box
	pal, c := theme, chromeTokens()
	tint(0, 0, W, H, c.curtainRGB, c.curtainA)
	drawOverlayShadow(b.X, b.Y, b.W, b.H, sheetModalR)
	box(b.X, b.Y, b.W, b.H, sheetModalR, pal.bg)
	strokeBoxAlpha(b.X, b.Y, b.W, b.H, sheetModalR, c.borderRGB, c.borderA)
	clipPush(b.X+1, b.Y+1, b.W-2, b.H-2)
	defer clipPop()
	str(b.X+16, b.Y+24, 16, d.title, pal.fg, 1)
	ico("Close_24_Line", l.close.cx(), l.close.cy(), 20, pal.sub)
	fill(b.X+1, b.Y+48, b.W-2, 1, pal.line)
	fill(b.X+1, b.Y+49, b.W-2, 109, pal.hover)
	x, y := b.X+16, b.Y+63
	if !p.msg.Self {
		uid := model.ID(p.msg.UID)
		name := p.snap.senderName
		person := p.person(uid)
		if row, ok := p.current(); ok && row.Direct {
			person.avatar = row.Avatar
		}
		drawMemberAvatar(-1, uid.String(), name, person.avatar, x, y, 32)
		x += 42
	}
	lines := wrapLines(p.snap.excerpt, max(1, b.W-90), 14, 0, 3)
	bw := 136
	for _, line := range lines {
		bw = max(bw, width(line, 14, 0)+24)
	}
	bw = min(bw, b.W-74)
	if p.msg.Self {
		x = b.right() - 16 - bw
	}
	box(x, y, bw, 82, 8, pal.bg)
	for i, line := range lines {
		str(x+12, y+15+i*18, 14, line, pal.fg, 0)
	}
	if p.snap.sentAtMS > 0 {
		str(x+12, y+69, 12, time.UnixMilli(p.snap.sentAtMS).Format("02/01/2006 • 15:04"), pal.sub, 0)
	}
	if l.list.H > 0 {
		clipPush(l.list.X, l.list.Y, l.list.W, l.list.H)
		p.cells(l, func(y int, label string) { str(l.list.X+4, y+13, 14, label, pal.fg, 1) }, func(r shellRect, uid model.ID) {
			member := p.person(uid)
			drawMemberAvatar(member.slot, uid.String(), member.name, member.avatar, r.X+4, r.cy()-18, 36)
			str(r.X+46, r.cy(), 13, truncateText(member.name, max(1, r.W-50), 13, 0), pal.fg, 0)
		})
		clipPop()
		if l.total > l.list.H {
			drawScrollbar(b.right()-6, l.list.Y, l.list.H, l.total, l.list.H, p.offset)
		}
	}
	if l.note != "" {
		lines := wrapLines(l.note, max(1, b.W-24), 12, 0, 2)
		for i, line := range lines {
			center(b.cx(), b.bottom()-23-len(lines)*8+8+i*16, 12, line, pal.sub, 0)
		}
	}
}

func (p *messageInfoPanel) click(d *deskSheet, x, y int, right bool) {
	if right {
		return
	}
	l := p.layout()
	if l.close.contains(x, y) || !l.box.contains(x, y) {
		dismissSheet()
		return
	}
	if !l.list.contains(x, y) {
		return
	}
	p.cells(l, nil, func(r shellRect, uid model.ID) {
		if r.contains(x, y) && sheet == d {
			person := p.person(uid)
			openUserProfileByUID(uid, person.name, person.avatar)
		}
	})
}
func (p *messageInfoPanel) scroll(_ *deskSheet, delta int) { p.offset += delta * 30; p.layout() }
func (p *messageInfoPanel) key(_ *deskSheet, code int, _ bool) bool {
	if code == 27 {
		dismissSheet()
	}
	return true
}
func (*messageInfoPanel) onInput(*deskSheet) {}
func (*messageInfoPanel) close()             {}
func (p *messageInfoPanel) poll(d *deskSheet) bool {
	if _, ok := p.current(); !ok || !p.snap.expired && p.msg.Expires > 0 && p.msg.Expires <= time.Now().UnixMilli() {
		if sheet == d {
			dismissSheet()
		}
		return true
	}
	return false
}
