package desktop

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"zalo-go/internal/inbox"
)

const (
	inChatSenderPicker = "sender"
	inChatDatePicker   = "date"
)

type inChatPicker struct {
	hideSender                 bool
	active, needle, senderName string
	senders                    []personChoice
	fetched                    <-chan []personChoice
	cancel                     context.CancelFunc
	bounds, input              shellRect
	hits                       []inChatPickerHit
	scroll, maxScroll          int
	dates                      inChatCalendar
}

type inChatPickerHit struct {
	rect   shellRect
	key    string
	sender personChoice
	day    int
}

func (f *inChatPicker) stop() {
	if f.cancel != nil {
		f.cancel()
	}
	f.cancel = nil
	f.fetched = nil
}

func (f *inChatPicker) close() {
	f.active, f.needle = "", ""
	f.hits = nil
	f.bounds, f.input = shellRect{}, shellRect{}
	f.scroll, f.maxScroll = 0, 0
	f.dates = inChatCalendar{}
	findPreedit = ""
}

func (f *inChatPicker) open(kind string) {
	f.close()
	f.active = kind
}

// Keep the direct sender and self choices unambiguous. Group names come
// from the membership directory, never from an unrelated conversation.
func (f *inChatPicker) init(row inbox.Row) {
	if isCloudThreadSlot(selected) {
		f.hideSender = true
		return
	}
	self := model.ID("")
	if online != nil && online.c != nil {
		self = online.c.SelfID()
		f.hideSender = isCloudOfMeThread(online.c, row.ID) || self != "" && strings.TrimPrefix(row.ID.String(), "u") == self.String()
		if f.hideSender {
			return
		}
	}
	f.senders = []personChoice{{id: "0", name: "Bạn", slot: -1}}
	if row.Direct {
		uid := model.ID(strings.TrimPrefix(row.ID.String(), "u"))
		f.senders = append(f.senders, personChoice{id: uid, name: row.Name, avatar: row.Avatar, slot: selected})
		return
	}
	if local != nil {
		f.replaceSenders(local.roster(selected), "self")
		return
	}
	if online == nil {
		return
	}
	if rightPanel.threadID == row.ID && rightPanel.members.loaded {
		f.replaceSenders(rightPanel.members.all, self)
		return
	}
	f.replaceSenders(online.mentionDirectory.lookup(row.ID).people, self)
	if !live || online.c == nil || online.wg == nil || !validID(model.ID(row.ID.StripGroupPrefix())) {
		return
	}
	peers := rpKnownDirectPeers()
	c, id := online.c, row.ID
	ctx := online.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	out := make(chan []personChoice, 1)
	f.cancel, f.fetched = cancel, out
	online.wg.Go(func() {
		defer cancel()
		defer wakeUI()
		defer close(out)
		g, err := c.Group.GetInfo(ctx, id)
		if err != nil || g == nil || g.GroupID.StripGroupPrefix() != id.StripGroupPrefix() {
			return
		}
		roster, _ := visibleGroupRoster(g, self, peers)
		if ctx.Err() == nil {
			out <- roster
		}
	})
}

func (f *inChatPicker) replaceSenders(list []personChoice, self model.ID) {
	seen := map[model.ID]bool{"": true, "0": true, self: true}
	choices := []personChoice{{id: "0", name: "Bạn", slot: -1}}
	for _, v := range list {
		if seen[v.id] || v.name == "" {
			continue
		}
		seen[v.id] = true
		choices = append(choices, v)
	}
	if len(choices) > 2 {
		c := collate.New(language.Vietnamese)
		slices.SortStableFunc(choices[1:], func(a, b personChoice) int { return c.CompareString(a.name, b.name) })
	}
	f.senders = choices
}

func (f *inChatPicker) poll() bool {
	if f.fetched == nil {
		return false
	}
	select {
	case list, ok := <-f.fetched:
		f.stop()
		if ok && online != nil && online.c != nil {
			f.replaceSenders(list, online.c.SelfID())
		}
		return f.active == inChatSenderPicker
	default:
		return false
	}
}

func (f *inChatPicker) filtered() []personChoice {
	s := normalizeSearchQuery(f.needle)
	if s == "" {
		return f.senders
	}
	var items []personChoice
	for _, v := range f.senders {
		if strings.Contains(searchFold(v.name), s) {
			items = append(items, v)
		}
	}
	return items
}

func (p *inChatPanelState) pickSender(chosen personChoice) {
	p.filter.Sender = chosen.id.String()
	p.filters.senderName = chosen.name
	p.filters.close()
	p.selectAll = false
	p.filterChanged()
}

func (p *inChatPanelState) pickDates(start, end int64) {
	p.filter.StartMS, p.filter.EndMS = start, end
	p.filters.close()
	p.selectAll = false
	p.filterChanged()
}

func inChatPreset(now time.Time, months, days int) (int64, int64) {
	start := dayStartIn(now, now.Location()).AddDate(0, -months, -days)
	_, stop := dayBounds(now)
	return start.UnixMilli(), stop - 1
}

func (p *inChatPanelState) dateLabel() string {
	a, b := p.filter.StartMS, p.filter.EndMS
	if a == 0 && b == 0 {
		return "Ngày gửi"
	}
	if b == 0 {
		return "Từ " + rpFormatShortDate(a)
	}
	if a == 0 {
		return "Đến " + rpFormatShortDate(b)
	}
	if rpFormatShortDate(a) == rpFormatShortDate(b) {
		return "Trong ngày " + rpFormatShortDate(a)
	}
	if p.ui.LegacyUX && p.controls.mini {
		format := func(ms int64) string {
			d := time.UnixMilli(ms)
			if d.Year() == time.Now().Year() {
				return d.Format("02/01")
			}
			return d.Format(inChatDayLayout)
		}
		return format(a) + "-" + format(b)
	}
	return "Từ " + rpFormatShortDate(a) + " đến " + rpFormatShortDate(b)
}

func (p *inChatPanelState) pickAt(x, y int) {
	f := &p.filters
	for _, h := range f.hits {
		if !h.rect.contains(x, y) {
			continue
		}
		switch h.key {
		case "search":
			focus = "find"
			if x >= f.input.right()-25 {
				f.needle = ""
				f.scroll = 0
			} else {
				p.editField(true).place(f.input, x)
			}
		case "sender":
			p.pickSender(h.sender)
		default:
			p.clickDate(h, x)
		}
		return
	}
}

func (p *inChatPanelState) drawPicker() {
	f := &p.filters
	if f.active == "" {
		return
	}
	f.hits = f.hits[:0]
	g := p.controls
	anchor := g.date
	width, height := f.dates.size()
	if f.active == inChatSenderPicker {
		anchor = g.sender
		width, height = 312, 58+min(7, max(1, len(f.senders)))*40
	}
	width = min(width, max(0, W-12))
	y := anchor.bottom() + 6
	if H-y-6 < height {
		y = max(titleH+2, H-height-6)
	}
	height = min(height, max(0, H-y-6))
	x := max(6, min(W-width-6, anchor.X))
	if width <= 0 || height <= 0 {
		return
	}
	f.bounds = shellRect{x, y, width, height}
	shadowBox(x, y, width, height, 8, shadowOverlay)
	box(x, y, width, height, 8, theme.bg)
	strokeBoxAlpha(x, y, width, height, 8, theme.borderAlpha.rgb, theme.borderAlpha.a)
	clipPush(x, y, width, height)
	defer clipPop()
	switch f.active {
	case inChatSenderPicker:
		f.input = shellRect{x + 10, y + 9, width - 20, 30}
		f.hits = append(f.hits, inChatPickerHit{rect: f.input, key: "search"})
		drawInChatInput(f.input, f.needle, "Tìm kiếm", true)
		list := f.filtered()
		body := shellRect{x + 5, y + 46, width - 10, max(0, height-52)}
		if body.H < 1 {
			return
		}
		clipPush(body.X, body.Y, body.W, body.H)
		f.maxScroll = max(0, len(list)*40-body.H)
		f.scroll = min(f.scroll, f.maxScroll)
		for i := f.scroll / 40; i < len(list); i++ {
			person := list[i]
			r := shellRect{body.X, body.Y + i*40 - f.scroll, body.W, 40}
			if r.Y >= body.bottom() {
				break
			}
			hit := r
			hit.Y = max(r.Y, body.Y)
			hit.H = min(r.bottom(), body.bottom()) - hit.Y
			f.hits = append(f.hits, inChatPickerHit{rect: hit, key: "sender", sender: person})
			if person.id.String() == p.filter.Sender {
				box(r.X, r.Y, r.W, r.H, 5, theme.selected)
			} else if inChatHovered(hit) {
				box(r.X, r.Y, r.W, r.H, 5, theme.hover)
			}
			if person.id == "0" {
				drawInChatSelf(r.X+10, r.Y+6, 28)
			} else {
				drawMemberAvatar(person.slot, person.id.String(), person.name, person.avatar, r.X+10, r.Y+6, 28)
			}
			str(r.X+48, r.cy(), 14, trim(person.name, r.W-70, 14, 0), theme.fg, 0)
		}
		if len(list) == 0 {
			center(body.cx(), body.Y+22, 13, "Không tìm thấy kết quả", theme.sub, 0)
		}
		drawScrollbar(body.right()-6, body.Y, body.H, len(list)*40, body.H, f.scroll)
		clipPop()
	case inChatDatePicker:
		f.drawDates(p.filter)
	}
}
