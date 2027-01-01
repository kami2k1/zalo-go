package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// BROADCAST_COMPSE shares the recipient picker with SHARE_MSG_COMPOSE but
// composes new messages and uploads for each friend. See compact-app-pc
// 118491-118666, 232409-232510 and the account counters at 470840-470879.
const broadcastPref = "broadcast-usage-v1"

type broadcastUsage struct {
	LastMS int64 `json:"lastTime"`
	Day    int   `json:"dateTimes"`
	Week   int   `json:"weekTimes"`
	Month  int   `json:"monthTimes"`
}

func (u broadcastUsage) at(now time.Time) broadcastUsage {
	prev := time.UnixMilli(u.LastMS).In(now.Location())
	y1, w1 := prev.ISOWeek()
	y2, w2 := now.ISOWeek()
	if y1 != y2 || w1 != w2 {
		u.Week = 0
	}
	if prev.Year() != now.Year() || prev.Month() != now.Month() {
		u.Month = 0
	}
	if prev.Year() != now.Year() || prev.YearDay() != now.YearDay() {
		u.Day = 0
	}
	return u
}

func (u broadcastUsage) limit(cfg zalo.BroadcastConfig, now time.Time) string {
	u = u.at(now)
	switch {
	case u.Day >= cfg.PerDay:
		return "Đã hết lượt gửi đồng thời hôm nay"
	case u.Week >= cfg.PerWeek:
		return "Đã hết lượt gửi đồng thời tuần này"
	case u.Month >= cfg.PerMonth:
		return "Đã hết lượt gửi đồng thời tháng này"
	}
	return ""
}

func (n *network) loadBroadcastUsage() (*broadcastUsage, error) {
	if n.broadcastUsage == nil {
		var u broadcastUsage
		if n.archive != nil {
			if err := n.archive.readSettingQueued(broadcastPref, &u); err != nil {
				return nil, err
			}
		}
		n.broadcastUsage = &u
	}
	return n.broadcastUsage, nil
}

func (n *network) countBroadcast(now time.Time) {
	u := n.broadcastUsage.at(now)
	u.LastMS = now.UnixMilli()
	u.Day++
	u.Week++
	u.Month++
	*n.broadcastUsage = u
	if n.archive != nil && n.archive.QueueSetting(broadcastPref, u) != nil {
		notice("Không lưu được số lượt gửi đồng thời")
	}
}

type broadcastCompose struct {
	config zalo.BroadcastConfig
	files  fileBatch
	client *zalo.Client
	uid    model.ID
}

func currentBroadcastConfig() zalo.BroadcastConfig {
	var c *zalo.Client
	if online != nil {
		c = online.c
	}
	return c.BroadcastConfig()
}

func broadcastLabelAllowed(cfg zalo.BroadcastConfig, name string) bool {
	if !cfg.Enabled || !cfg.LabelsEnabled {
		return false
	}
	tag := strings.Join(strings.Fields(searchFold(name)), "")
	return cfg.AllLabels || tag != "" && slices.Contains(cfg.LabelTags, tag)
}

func openBroadcastModal() { openBroadcastForLabel(0) }

func openBroadcastForLabel(label int) {
	if groups == nil || online == nil && local == nil {
		return
	}
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	closeTodoModals()
	cfg := currentBroadcastConfig()
	if cfg.Configured && !cfg.Enabled {
		notice("Tài khoản này chưa được bật gửi tin đồng thời")
		return
	}
	if label != 0 {
		l, ok := groups.accountLabelByID(label)
		if !ok || !broadcastLabelAllowed(cfg, resolveLabelText(l)) {
			notice("Phân loại này chưa hỗ trợ gửi tin đồng thời")
			return
		}
	}
	b := &broadcastCompose{config: cfg}
	if online != nil {
		b.client = online.c
		if b.client != nil {
			b.uid = b.client.SelfID()
		}
	}
	p := &forwardDialog{title: "Gửi tin đồng thời", kind: shareBroadcast, broadcast: b, label: label, tab: 2}
	p.open()
	wakeUI()
}

func (b *broadcastCompose) current() bool {
	if online == nil {
		return local != nil && b.client == nil
	}
	if online.closed.Load() || online.ctx != nil && online.ctx.Err() != nil || online.c != b.client ||
		b.client != nil && b.client.SelfID() != b.uid {
		return false
	}
	cfg := currentBroadcastConfig()
	if cfg.Configured && !cfg.Enabled || !cfg.Attachments && len(b.files.items) > 0 {
		return false
	}
	b.config = cfg
	return true
}

func (p *forwardDialog) hasContent() bool {
	return p.broadcast == nil || strings.TrimSpace(p.note) != "" || len(p.broadcast.files.items) != 0
}

func (p *forwardDialog) noteHint() string {
	if p.broadcast != nil {
		return "Nhập nội dung tin nhắn"
	}
	return "Nhập tin nhắn..."
}

// The renderer checks UTF-8 bytes, and prefers breaking at a word boundary.
// Never split a multi-byte character, even with a long word or emoji.
func broadcastTextParts(text string) []inbox.Message {
	return messageTextParts(text, sharingConfig().MaxMessageBytes)
}
func messageTextParts(text string, maxBytes int) []inbox.Message {
	if maxBytes < utf8.UTFMax {
		maxBytes = 3000
	}
	var parts []inbox.Message
	for text = strings.TrimSpace(text); text != ""; {
		end := min(maxBytes, len(text))
		if end < len(text) {
			for !utf8.RuneStart(text[end]) {
				end--
			}
			if i := strings.LastIndexAny(text[:end], " \n\t"); i > end/3 {
				end = i
			}
		}
		parts = append(parts, inbox.Message{Text: text[:end], Plain: true})
		text = strings.TrimSpace(text[end:])
	}
	return parts
}

func (p *forwardDialog) startBroadcast() {
	b := p.broadcast
	if !p.hasContent() {
		p.owner.status = "Nhập nội dung tin nhắn trước khi gửi"
		p.focusInput(true)
		return
	}
	if len(p.picked) > p.recipientLimit() {
		p.owner.status = fmt.Sprintf("Chỉ có thể chọn tối đa %d bạn", p.recipientLimit())
		return
	}
	if len(p.note) > 150000 && len([]rune(p.note)) > 150000 {
		p.owner.status = "Tin nhắn quá dài, hãy chia thành nhiều lần gửi"
		return
	}
	items := make([]inbox.Message, 0, len(b.files.items)+1)
	for _, f := range b.files.items {
		text := "[Tệp] " + f.info.Name()
		if f.photo {
			text = "[Hình ảnh]"
		}
		items = append(items, inbox.Message{Text: text})
	}
	items = append(items, broadcastTextParts(p.note)...)
	if online == nil {
		if len(b.files.items) != 0 || !p.forwardSample(items) {
			p.owner.status = "Không lưu được tin nhắn mẫu"
			return
		}
		p.success()
		return
	}
	usage, err := online.loadBroadcastUsage()
	if err != nil {
		p.owner.status = "Không kiểm tra được số lượt gửi"
		return
	}
	if reason := usage.limit(b.config, time.Now()); reason != "" {
		p.owner.status = reason
		return
	}
	p.send = &forwardDispatch{items: items}
	p.dispatch()
}

func (p *forwardDialog) dispatchBroadcast() {
	b, s := p.broadcast, p.send
	person, part := s.completed/len(s.items), s.completed%len(s.items)
	_, r, ok := p.target(p.picked[person])
	if !ok || len(p.picked) > p.recipientLimit() {
		p.interrupted("Danh sách bạn bè hoặc giới hạn gửi đã thay đổi")
		return
	}
	done := make(chan error, 1)
	op := operation{action: "send", id: r.ID, direct: true, text: s.items[part].Text, forwardDone: done}
	if part < len(b.files.items) {
		// Upload mutates URLs, client IDs and checksums. Do not carry any of
		// those across accounts or recipients.
		f := *b.files.items[part]
		op.action, op.file = "upload", &f
	}
	if !online.submit(op) {
		if s.completed == 0 {
			p.send = nil
			p.owner.status = "Chưa gửi được. Vui lòng thử lại."
		} else {
			p.interrupted("Chưa gửi hết")
		}
		return
	}
	if s.completed == 0 {
		online.countBroadcast(time.Now())
	}
	s.waiting = done
	p.owner.status = fmt.Sprintf("Đang gửi tới bạn %d/%d", person+1, len(p.picked))
	if len(s.items) > 1 {
		p.owner.status += fmt.Sprintf(" · %d/%d", part+1, len(s.items))
	}
}

func (p *forwardDialog) broadcastReport(reason string) {
	s := p.send
	complete, part := s.completed/len(s.items), s.completed%len(s.items)
	d := newSheet(p.title, nil)
	d.addDisabled("Info_24_Line", fmt.Sprintf("Đã gửi đủ tới %d/%d bạn", complete, len(p.picked)), reason)
	if p.session != online || online == nil || online.c != p.broadcast.client ||
		online.c != nil && online.c.SelfID() != p.broadcast.uid {
		return
	}
	for i, id := range p.picked {
		if _, _, ok := p.target(id); !ok {
			continue
		}
		label, icon := "Chưa gửi", ""
		if i < complete {
			label, icon = "Đã gửi", "Check_24_Line"
		} else if i == complete && part != 0 {
			label = fmt.Sprintf("Đã xác nhận %d/%d phần", part, len(s.items))
		} else if i == complete && !s.stopping {
			label = "Chưa xác nhận, hãy kiểm tra trước khi gửi lại"
		}
		d.addDisabled(icon, p.recipients[id].name, label)
	}
}
