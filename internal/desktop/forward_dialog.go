package desktop

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// SHARE_MSG_COMPOSE (compact-app-pc.pretty.js:199313-201272) belongs to the
// window that started the share. Only the display order is a snapshot. Never
// use a sidebar position as a recipient identity, even for a single message.
func sharingConfig() zalo.ForwardConfig {
	var c *zalo.Client
	if online != nil {
		c = online.c
	}
	return c.ForwardConfig()
}

func sharingPeerAllowed(r inbox.Row, cfg zalo.ForwardConfig) bool {
	if !r.Direct {
		return true
	}
	if isThreadOARow(r) || isThreadBotRow(r) {
		return false
	}
	return !cfg.ExcludeStrangers || !isStrangerRow(r)
}

type shareKind uint8

const (
	shareExisting shareKind = iota
	shareInvitation
	shareProduct
	shareCatalog
	shareProfile
	shareBroadcast
)

type forwardRecipient struct {
	slot                   int
	name, folded           string
	at                     int64
	direct, friend, recent bool
}

type forwardDialog struct {
	owner                              *deskSheet
	session                            *network
	sample                             *sampleDB
	src                                model.ID
	title                              string
	kind                               shareKind
	card                               *contactShareCard
	broadcast                          *broadcastCompose
	back                               func()
	items                              []inbox.Message
	capture                            *forwardCapture
	selection                          *messageSelection
	onSuccess                          func()
	recipients                         map[model.ID]forwardRecipient
	order, matches, picked             []model.ID
	tab, label, at, first, pickedFirst int
	labels                             []int
	query, note                        string
	noteFocus, caption, withCaption    bool
	hoverX, hoverY                     int
	nextCheck                          time.Time
	send                               *forwardDispatch
}

type forwardCapture struct {
	png   []byte
	thumb *image.NRGBA
	w, h  int
}

type forwardDispatch struct {
	items        []inbox.Message
	photoCaption string
	completed    int
	waiting      <-chan error
	stopping     bool
	resumeAt     time.Time
}

func openForwardDialog(src model.ID, items []inbox.Message, selection *messageSelection, complete func()) {
	if groups == nil || src == "" || len(items) == 0 || (online == nil && local == nil) {
		return
	}
	p := &forwardDialog{src: src, items: slices.Clone(items), selection: selection, onSuccess: complete}
	p.open()
}

func (p *forwardDialog) open() {
	if groups == nil || len(p.items) == 0 && p.broadcast == nil || (online == nil && local == nil) || (p.src == "" && p.kind == shareExisting && p.capture == nil) {
		p.close()
		return
	}
	if p.src != "" && blockSharingActive(p.src) {
		notice(blockSharingBlockedNotice)
		p.close()
		return
	}
	if p.src != "" && !chatAccess(p.src) {
		notice("Mở khóa hội thoại trước khi chia sẻ")
		p.close()
		return
	}
	p.session, p.sample = online, local
	p.recipients = make(map[model.ID]forwardRecipient)
	p.hoverX, p.hoverY = -1, -1
	if !p.sourceAvailable() {
		notice("Không thể chuyển tiếp tin nhắn này")
		p.close()
		return
	}
	// Only the single-photo/video preview mounts the opt-in toggle. The PC
	// multi-message summary keeps existing titles (200966-983, 201172).
	p.withCaption = len(p.items) > 1
	p.caption = len(p.items) == 1 && forwardCaptionMedia(p.items[0]) && messageCaption(p.items[0]) != ""
	for _, slot := range groups.order {
		p.addRecipient(slot, true)
	}
	// Contacts without a conversation preview still belong in the Friends
	// tab and in search. Do not mix them into Recent.
	for slot := range groups.rows {
		p.addRecipient(slot, false)
	}
	var cloud model.ID
	if sharingConfig().PrioritizeSelf && online != nil && online.c != nil {
		cloud = cloudOfMeThreadID(online.c)
	}
	slices.SortStableFunc(p.order, func(a, b model.ID) int {
		if a != b && cloud != "" {
			if a == cloud {
				return -1
			}
			if b == cloud {
				return 1
			}
		}
		return cmp.Compare(p.recipients[b].at, p.recipients[a].at)
	})
	p.filter()
	title := p.title
	if title == "" {
		title = "Chia sẻ"
	}
	d := newSheet(title, p.back)
	p.owner = d
	d.panel, d.hint, d.search = p, "Tìm kiếm...", true
	d.ok, d.cancelLabel = "Chia sẻ", "Hủy"
	if p.broadcast != nil {
		d.ok = "Gửi"
	}
	d.accept = func(string) { p.confirm() }
}

func (p *forwardDialog) addRecipient(slot int, recent bool) {
	if slot < 0 || slot >= len(groups.rows) {
		return
	}
	r := groups.rows[slot]
	if _, exists := p.recipients[r.ID]; exists || !p.recipientVisible(r) {
		return
	}
	name := strings.TrimSpace(r.Name)
	if slot < len(people) && strings.TrimSpace(people[slot].name) != "" {
		name = people[slot].name
	}
	if name == "" {
		name = r.ID.String()
	}
	p.recipients[r.ID] = forwardRecipient{slot: slot, name: name, folded: searchFold(name),
		at: r.At, direct: r.Direct, friend: isFriendRow(r, live), recent: recent && (r.At > 0 || r.LastID != "") && !r.Removed}
	p.order = append(p.order, r.ID)
}

func (p *forwardDialog) recipientVisible(r inbox.Row) bool {
	// Contact cards and group invitations exclude their own destination.
	// SHARE_MSG_COMPOSE lists ordinary visible message previews, including
	// the current conversation, and never exposes a hidden one.
	if p.kind != shareExisting && p.src != "" && r.ID == p.src {
		return false
	}
	if p.broadcast != nil && (!r.Direct || !isFriendRow(r, online != nil) || isThreadOARow(r) || isSelfOrCloudUID(r.ID) || r.ID == "u0") {
		return false
	}
	if p.broadcast != nil {
		return forwardRecipientAllowed(r)
	}
	return forwardRecipientVisible(r) && sharingPeerAllowed(r, sharingConfig())
}

func (p *forwardDialog) recipientLimit() int {
	if p.broadcast != nil {
		return p.broadcast.config.MaxRecipients
	}
	return sharingConfig().MaxRecipients
}

// PC shows blocked contacts and read-only groups as disabled rows. Never
// conflate list visibility with permission to enqueue a message.
func forwardRecipientVisible(r inbox.Row) bool {
	return r.ID != "" && !r.Left && !r.IsE2EE && !r.LastE2EE && !hiddenChat(r.ID) &&
		(online == nil || !online.isE2EE(r.ID) && (r.Direct || !online.left(r.ID)))
}

func forwardBlockedReason(r inbox.Row) string {
	if r.Direct {
		if r.Blocked || contactRelations.isBlocked(normalizeUserID(r.ID)) {
			return "Bỏ chặn để gửi tin nhắn tới người này."
		}
		return ""
	}
	const locked = "Nhóm không cho phép thành viên gửi tin nhắn"
	if r.Blocked {
		return locked
	}
	// Sample group policy lives on disk: check at selection/submit only.
	if local == nil {
		policyMu.RLock()
		policy := threadPolicies[r.ID]
		policyMu.RUnlock()
		if policy.KnownGroup && policy.Setting.LockSendMsg != 0 && !isAdminRole(policy.Role) {
			return locked
		}
	}
	return ""
}

func forwardRecipientAllowed(r inbox.Row) bool {
	return forwardRecipientVisible(r) && forwardBlockedReason(r) == ""
}

func (p *forwardDialog) target(id model.ID) (int, inbox.Row, bool) {
	t, ok := p.recipients[id]
	if !ok || groups == nil {
		return -1, inbox.Row{}, false
	}
	i := t.slot
	if i < 0 || i >= len(groups.rows) || groups.rows[i].ID != id {
		i = callSlot(id)
		if i < 0 {
			return -1, inbox.Row{}, false
		}
		t.slot = i
		p.recipients[id] = t
	}
	r := groups.rows[i]
	if r.Direct != t.direct || !p.recipientVisible(r) {
		return -1, inbox.Row{}, false
	}
	if forwardBlockedReason(r) != "" {
		return -1, r, false
	}
	if local != nil && !r.Direct {
		policy := policyForThread(id)
		if policy.KnownGroup && policy.Setting.LockSendMsg != 0 && !isAdminRole(policy.Role) {
			return -1, inbox.Row{}, false
		}
	}
	return i, r, true
}

func (p *forwardDialog) sourceAvailable() bool {
	if groups == nil || p.session != online || p.sample != local || p.src != "" && (!chatAccess(p.src) || blockSharingActive(p.src)) {
		return false
	}
	if p.broadcast != nil {
		return p.broadcast.current()
	}
	if p.kind != shareExisting {
		// Freshly composed cards have no source message in the archive.
		// A group invitation still belongs to its original conversation.
		if p.src != "" {
			slot := callSlot(p.src)
			if slot < 0 || groups.rows[slot].Left || groups.rows[slot].Blocked {
				return false
			}
			if p.kind == shareProfile && (p.card == nil || !contactMatchesRow(groups.rows[slot], p.card.uid)) {
				return false
			}
		}
		return len(p.items) > 0
	}
	if p.capture != nil {
		return online != nil && len(p.capture.png) > 0 && len(p.capture.png) <= maxUpload
	}
	if p.selection != nil && (groups.selection != p.selection || !groups.picking()) {
		return false
	}
	if groups.store != nil {
		if slot := callSlot(p.src); slot >= 0 {
			groups.store.ApplyChanges(slot, p.items)
		}
	}
	now := time.Now().UnixMilli()
	for _, m := range p.items {
		if m.ThreadID != "" && model.ID(m.ThreadID) != p.src || !canForwardMessage(m, false, now) {
			return false
		}
	}
	return true
}

func (p *forwardDialog) filter() {
	p.matches = p.matches[:0]
	q := searchFold(strings.TrimSpace(p.query))
	var labels map[string]bool
	selected := p.labels
	if p.label != 0 {
		selected = []int{p.label}
	} // broadcast uses a single audience
	if len(selected) > 0 && (q == "" || p.broadcast != nil) {
		labels = make(map[string]bool)
		for _, lid := range selected {
			l, _ := groups.accountLabelByID(lid)
			for _, k := range l.Conversations {
				labels[k] = true
			}
		}
	}
	for _, id := range p.order {
		t := p.recipients[id]
		if labels != nil && !labels[labelConversation(id)] && !labels[id.String()] {
			continue
		}
		if q != "" {
			// Search covers the deduplicated union of Recent, Friends and
			// Groups, not every stale direct row in the inbox (199901-927).
			if t.direct && !t.recent && !t.friend || !strings.Contains(t.folded, q) {
				continue
			}
		} else {
			if p.tab == 0 && !t.recent || p.tab == 1 && t.direct || p.tab == 2 && !t.friend {
				continue
			}
		}
		p.matches = append(p.matches, id)
	}
	if p.tab != 0 && q == "" {
		slices.SortStableFunc(p.matches, func(a, b model.ID) int {
			left, right := p.recipients[a], p.recipients[b]
			if left.section() == '#' || right.section() == '#' {
				if left.section() == right.section() {
					return 0
				}
				if left.section() == '#' {
					return 1
				}
				return -1
			}
			return strings.Compare(left.folded, right.folded)
		})
	}
	p.first, p.at = 0, 0
}

func (t forwardRecipient) section() byte {
	if len(t.folded) > 0 && t.folded[0] >= 'a' && t.folded[0] <= 'z' {
		return t.folded[0] - 'a' + 'A'
	}
	return '#'
}

func (p *forwardDialog) toggle(id model.ID) {
	if p.busy() {
		return
	}
	d := p.owner
	d.status = ""
	if i := slices.Index(p.picked, id); i >= 0 {
		p.picked = slices.Delete(p.picked, i, i+1)
	} else if _, r, ok := p.target(id); !ok {
		d.status = "Hội thoại không còn khả dụng"
		if r.ID != "" {
			d.status = forwardBlockedReason(r)
		}
		return
	} else if len(p.picked) >= p.recipientLimit() {
		d.status = fmt.Sprintf("Bạn chỉ có thể chia sẻ cho %d hội thoại khác", p.recipientLimit())
		return
	} else {
		p.picked = append(p.picked, id)
		p.pickedFirst = max(0, len(p.picked)-p.layout().pickedRows())
	}
	p.pickedFirst = min(p.pickedFirst, max(0, len(p.picked)-p.layout().pickedRows()))
	p.refocusSearch()
}

func forwardCaptionMedia(m inbox.Message) bool {
	kind := messageKind(m)
	return kind == model.MsgTypePhoto || kind == model.MsgTypeVideo
}

// PC prepares a private copy of the media metadata. An original caption is
// opt-in. A new note can occupy the title of a single uncaptioned image/video,
// otherwise it follows all forwarded messages as ordinary text.
func composeForwardItems(items []inbox.Message, keep bool, note string) ([]inbox.Message, error) {
	list := slices.Clone(items)
	parts := messageTextParts(note, sharingConfig().MaxMessageBytes)
	note = ""
	if len(parts) > 0 {
		note = parts[0].Text
		parts = parts[1:]
	}
	for i, m := range list {
		if !forwardCaptionMedia(m) {
			continue
		}
		if keep && messageCaption(m) != "" {
			continue
		}
		title := ""
		if len(list) == 1 && len(parts) == 0 {
			title, note = note, ""
		}
		x := m.Details()
		var obj map[string]json.RawMessage
		if len(x.Payload) != 0 {
			if err := json.Unmarshal(x.Payload, &obj); err != nil {
				return nil, err
			}
		}
		if obj == nil {
			obj = make(map[string]json.RawMessage)
		}
		for _, k := range []string{"caption", "description", "desc", "title"} {
			delete(obj, k)
		}
		// Server responses can place an old title inside params. Flatten the
		// chosen metadata so no later fallback can put that title back.
		for _, k := range []string{"params", "zinstant_data", "data"} {
			if raw, ok := obj[k]; ok {
				obj[k] = stripForwardCaption(raw)
			}
		}
		obj["title"], _ = json.Marshal(title)
		x.Payload, _ = json.Marshal(obj)
		list[i].Extra = x.Encode()
		if list[i].Extra == "" || list[i].Details().PayloadOmitted {
			return nil, fmt.Errorf("invalid media metadata")
		}
		list[i].Text = "[Hình ảnh]"
		if messageKind(m) == model.MsgTypeVideo {
			list[i].Text = "[Video]"
		}
		if title != "" {
			list[i].Text += " " + title
		}
	}
	if note != "" {
		list = append(list, inbox.Message{Text: note, Plain: true})
	}
	return append(list, parts...), nil
}

func stripForwardCaption(raw json.RawMessage) json.RawMessage {
	var obj map[string]json.RawMessage
	var quoted string
	data := raw
	if json.Unmarshal(raw, &quoted) == nil {
		data = []byte(quoted)
	}
	if json.Unmarshal(data, &obj) != nil || obj == nil {
		return raw
	}
	for _, k := range []string{"caption", "description", "desc", "title"} {
		delete(obj, k)
	}
	if nested, ok := obj["zinstant_data"]; ok {
		var z map[string]json.RawMessage
		if json.Unmarshal(nested, &z) == nil && z != nil {
			for _, k := range []string{"caption", "description", "desc", "title"} {
				delete(z, k)
			}
			obj["zinstant_data"], _ = json.Marshal(z)
		}
	}
	out, _ := json.Marshal(obj)
	if quoted != "" {
		out, _ = json.Marshal(string(out))
	}
	return out
}

func (p *forwardDialog) busy() bool {
	return p.send != nil || p.owner.pending != nil
}

func (p *forwardDialog) confirm() {
	d := p.owner
	if sheet != d || p.busy() || len(p.picked) == 0 || len(p.picked) > p.recipientLimit() {
		return
	}
	if !p.sourceAvailable() {
		p.unavailable()
		return
	}
	if p.selection != nil {
		latest := p.selection.ordered()
		if !slices.EqualFunc(p.items, latest, func(a, b inbox.Message) bool { return a.ID == b.ID }) {
			p.unavailable()
			return
		}
	}
	if p.kind == shareProfile && online != nil && p.card != nil && online.wg != nil && online.c != nil {
		card := *p.card
		d.asyncFor(false, 8*time.Second, func(ctx context.Context, c *zalo.Client) (func(), error) {
			codes, _ := fetchContactQRs(ctx, c, []model.ID{card.uid})
			card.qr = codes[card.uid]
			return func() {
				p.card = &card
				p.items[0] = card.message()
				p.start()
			}, nil
		})
		return
	}
	if p.capture == nil && p.kind == shareExisting && online != nil && online.archive != nil && online.wg != nil && online.c != nil {
		cache, src, items := online.archive, p.src, slices.Clone(p.items)
		d.asyncFor(false, 5*time.Second, func(ctx context.Context, _ *zalo.Client) (func(), error) {
			if err := cache.redact(ctx, src, items); err != nil {
				return nil, err
			}
			return func() { p.items = items; p.start() }, nil
		})
		return
	}
	p.start()
}

func (p *forwardDialog) start() {
	if sheet != p.owner || p.busy() || !p.sourceAvailable() {
		p.unavailable()
		return
	}
	for _, id := range p.picked {
		if _, _, ok := p.target(id); !ok {
			p.owner.status = "Người nhận đã thay đổi. Hãy kiểm tra lại."
			return
		}
	}
	if p.broadcast != nil {
		p.startBroadcast()
		return
	}
	if p.capture != nil {
		// PC 211322-329 uses a single caption, or sends the original
		// screenshot without a caption followed by every text part.
		parts := messageTextParts(p.note, sharingConfig().MaxMessageBytes)
		s := &forwardDispatch{items: slices.Clone(p.items)}
		if len(parts) == 1 {
			s.photoCaption = parts[0].Text
		} else {
			s.items = append(s.items, parts...)
		}
		p.send = s
		p.dispatch()
		return
	}
	note := p.note
	if p.kind == shareInvitation {
		// PC attaches the invitation text to the link, not a second message.
		note = ""
	}
	list, err := composeForwardItems(p.items, p.withCaption, note)
	if err != nil {
		p.owner.status = "Không thể chuẩn bị nội dung đã chọn"
		return
	}
	if online == nil {
		if p.kind == shareInvitation && strings.TrimSpace(p.note) != "" {
			list[0].Text = strings.TrimSpace(p.note) + "\n" + list[0].Text
		}
		if !p.forwardSample(list) {
			p.owner.status = "Không thể chuyển tiếp các tin đã chọn"
			return
		}
		p.success()
		return
	}
	p.send = &forwardDispatch{items: list}
	p.dispatch()
}

func (p *forwardDialog) forwardSample(items []inbox.Message) bool {
	src := callSlot(p.src)
	if local == nil || src < 0 && p.kind == shareExisting {
		return false
	}
	destinations := make([]int, 0, len(p.picked))
	for _, id := range p.picked {
		destinations = append(destinations, p.recipients[id].slot)
	}
	return postSampleCards(src, destinations, items)
}

func postSampleCards(src int, destinations []int, items []inbox.Message) bool {
	tx, err := local.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for _, dst := range destinations {
		for i, m := range items {
			if m.ID != "" {
				var ok int
				if tx.QueryRow("SELECT 1 FROM messages WHERE id=? AND cid=? AND body<>'Tin nhắn đã thu hồi'", m.ID, src).Scan(&ok) != nil {
					return false
				}
			}
			r, err := tx.Exec("INSERT INTO messages(cid,at,sender,body,self,image_no) VALUES(?,?,'Bạn',?,1,?)", dst, now+int64(i), m.Text, max(-1, m.Image-1))
			if err != nil {
				return false
			}
			if extra := sanitizeForwardExtra(m.Extra); extra != "" {
				mid, err := r.LastInsertId()
				if err != nil {
					return false
				}
				if _, err = tx.Exec("INSERT INTO message_extras(mid,data) VALUES(?,?)", mid, extra); err != nil {
					return false
				}
			}
		}
	}
	if tx.Commit() != nil {
		return false
	}
	local.reload()
	return true
}

// Only enqueue the next copy after the network worker has acknowledged the
// previous one. This preserves order across direct/group destinations and
// prevents a large selection overflowing the bounded outbox.
func (p *forwardDialog) dispatch() {
	s := p.send
	total := len(s.items) * len(p.picked)
	if s.completed == total {
		p.success()
		return
	}
	if s.stopping {
		p.interrupted("Đã dừng")
		return
	}
	if !p.sourceAvailable() {
		p.unavailable()
		return
	}
	if p.broadcast != nil {
		p.dispatchBroadcast()
		return
	}
	_, r, ok := p.target(p.picked[s.completed%len(p.picked)])
	if !ok {
		p.interrupted("Hội thoại không còn khả dụng")
		return
	}
	item := s.items[s.completed/len(p.picked)]
	var op operation
	if c := p.capture; c != nil && s.completed < len(p.picked) {
		op = operation{action: "upload", id: r.ID, direct: r.Direct, text: "[Hình ảnh]", file: &attachment{
			photo: true, capturePNG: bytes.Clone(c.png), width: c.w, height: c.h, caption: s.photoCaption,
		}}
	} else {
		var err error
		op, _, err = buildForwardOperation(r, item)
		if err != nil {
			p.interrupted("Tin nhắn không còn khả dụng")
			return
		}
		if p.kind == shareInvitation && strings.TrimSpace(p.note) != "" {
			op.text = strings.TrimSpace(p.note)
			if op.forwardEcho != nil {
				op.forwardEcho.Content = op.text
			}
		}
	}
	if total > 1 || p.selection != nil || p.onSuccess != nil || p.kind != shareExisting {
		done := make(chan error, 1)
		s.waiting, op.forwardDone = done, done
	}
	if !online.submit(op) {
		if op.file != nil {
			clear(op.file.capturePNG)
		}
		if s.completed == 0 {
			p.send = nil
			p.owner.status = "Chưa gửi được. Vui lòng thử lại."
		} else {
			p.interrupted("Chưa gửi hết")
		}
		return
	}
	if s.waiting == nil {
		dismissSheet()
		return
	}
	p.owner.status = fmt.Sprintf("Đang chuyển tiếp %d/%d…", s.completed+1, total)
}

func (p *forwardDialog) close() {
	if c := p.capture; c != nil {
		clear(c.png)
		if c.thumb != nil {
			clear(c.thumb.Pix)
		}
		c.png, c.thumb = nil, nil
	}
}

func (p *forwardDialog) success() {
	if groups != nil && groups.selection == p.selection {
		groups.selection = nil
	}
	if p.onSuccess != nil {
		p.onSuccess()
	}
	if p.owner == sheet {
		dismissSheet()
	}
	if p.broadcast != nil {
		notice(fmt.Sprintf("Đã gửi tin đồng thời tới %d bạn", len(p.picked)))
	} else if p.kind != shareExisting {
		notice(fmt.Sprintf("Đã chia sẻ tới %d hội thoại", len(p.picked)))
	} else {
		notice("Đã chia sẻ tin nhắn")
	}
}

func (p *forwardDialog) interrupted(reason string) {
	if p.owner != sheet {
		return
	}
	s := p.send
	if s == nil {
		p.owner.status = reason
		return
	}
	if p.broadcast != nil {
		p.broadcastReport(reason)
		return
	}
	done := s.completed / len(p.picked)
	if p.selection != nil && groups != nil && groups.selection == p.selection {
		for _, m := range p.items[:min(done, len(p.items))] {
			delete(p.selection.items, m.ID)
		}
		if len(p.selection.items) == 0 {
			groups.selection = nil
		}
	}
	d := newSheet("Chia sẻ", nil)
	d.addDisabled("Info_24_Line", fmt.Sprintf("Đã gửi %d/%d lượt", s.completed, len(p.picked)*len(s.items)), reason)
	if n := s.completed % len(p.picked); n > 0 {
		d.addDisabled("Share_24_Line", fmt.Sprintf("Tin thứ %d đã gửi tới %d hội thoại", done+1, n), "Kiểm tra các hội thoại trước khi gửi lại")
		for _, id := range p.picked[:n] {
			if _, _, ok := p.target(id); ok {
				d.addDisabled("Check_24_Line", p.recipients[id].name, "Đã gửi")
			}
		}
	}
}

func (p *forwardDialog) unavailable() {
	if p.owner != sheet {
		return
	}
	msg := "Tin nhắn không còn khả dụng"
	if p.broadcast != nil {
		msg = "Tài khoản hoặc quyền gửi tin đồng thời đã thay đổi"
	}
	if p.src != "" && blockSharingActive(p.src) {
		msg = blockSharingBlockedNotice
	}
	if p.send != nil && p.send.completed > 0 {
		p.interrupted(msg)
		return
	}
	dismissSheet()
	notice(msg)
}

func (p *forwardDialog) poll(d *deskSheet) bool {
	if s := p.send; s != nil {
		if p.session != online || online == nil || online.ctx != nil && online.ctx.Err() != nil {
			p.interrupted("Đã mất kết nối. Kiểm tra trước khi gửi lại.")
			return true
		}
		if !s.resumeAt.IsZero() {
			if !s.stopping && time.Now().Before(s.resumeAt) {
				return false
			}
			s.resumeAt = time.Time{}
			p.dispatch()
			return true
		}
		select {
		case err := <-s.waiting:
			if err != nil {
				action := "forward"
				if p.broadcast != nil {
					action = "send"
					if s.completed%len(s.items) < len(p.broadcast.files.items) {
						action = "upload"
					}
				}
				p.interrupted(actionErrorNotice(action, err))
				return true
			}
			s.completed++
			if p.broadcast != nil && !s.stopping && s.completed%len(s.items) == 0 && s.completed/len(s.items) < len(p.picked) {
				delay := time.Duration(p.broadcast.config.DelayMS) * time.Millisecond
				s.resumeAt = time.Now().Add(delay)
				time.AfterFunc(delay, wakeUI)
				return true
			}
			p.dispatch()
			return true
		default:
			return false
		}
	}
	now := time.Now()
	if now.Before(p.nextCheck) {
		return false
	}
	p.nextCheck = now.Add(350 * time.Millisecond)
	if !p.sourceAvailable() {
		p.unavailable()
		return true
	}
	if d.pending != nil {
		return false
	}
	cfg := sharingConfig()
	// Remove departed/hidden rows, but leave a disabled contact/group in the
	// list if its permission changes while selected (200123-163).
	beforeOrder := len(p.order)
	p.order = slices.DeleteFunc(p.order, func(id model.ID) bool {
		t := p.recipients[id]
		slot := t.slot
		if slot < 0 || slot >= len(groups.rows) || groups.rows[slot].ID != id {
			slot = callSlot(id)
			if slot < 0 {
				return true
			}
			t.slot = slot
			p.recipients[id] = t
		}
		r := &groups.rows[slot]
		if r.Direct != t.direct || r.Left || r.IsE2EE || r.LastE2EE || hiddenChat(id) ||
			!sharingPeerAllowed(*r, cfg) {
			return true
		}
		return p.broadcast != nil && !p.recipientVisible(*r)
	})
	before := len(p.picked)
	p.picked = slices.DeleteFunc(p.picked, func(id model.ID) bool {
		_, _, ok := p.target(id)
		return !ok
	})
	if before == len(p.picked) && beforeOrder == len(p.order) {
		return false
	}
	p.pickedFirst = min(p.pickedFirst, max(0, len(p.picked)-p.layout().pickedRows()))
	if beforeOrder != len(p.order) {
		p.filter()
	}
	return true
}
