package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// The chat toolbar opens SHARE_CONTACT, selecting up to nine friends for
// one conversation. The profile action opens SHARE_MSG for one card and
// multiple destinations. See compact-app-pc.pretty.js:829536 and 831598.
const contactShareLimit = 9
const contactPhonePref = "share-contact-with-phone"

type contactShareCard struct {
	uid                     model.ID
	name, avatar, phone, qr string
}

func (c contactShareCard) message() inbox.Message {
	detail := make(map[string]string)
	if c.qr != "" {
		detail["qrCodeUrl"] = c.qr
	}
	if c.phone != "" {
		detail["phone"] = c.phone
	}
	desc, _ := json.Marshal(detail)
	raw, _ := json.Marshal(map[string]string{
		"action": "recommened.user", "params": c.uid.String(), "thumb": c.avatar,
		"title": c.name, "description": string(desc),
	})
	return inbox.Message{Text: "[Danh thiếp] " + c.name, Extra: inbox.Extra{Type: model.MsgTypeContact, Payload: raw}.Encode()}
}

func contactPhoneLabel(number string) string {
	phone, ok := normalizePhoneTarget(strings.Join(strings.Fields(number), ""))
	if !ok || strings.HasPrefix(phone, "0") {
		return phone
	}
	digits := strings.TrimPrefix(phone, "+")
	if strings.HasPrefix(digits, "84") && len(digits) >= 11 {
		return "0" + digits[2:]
	}
	return "+" + digits
}

func contactMatchesRow(r inbox.Row, uid model.ID) bool {
	return socialStripUserID(r.ID) == uid && isFriendRow(r, live) && !r.Blocked && !isThreadOARow(r) && !isCloudThread(r.ID)
}

func openShareContactPicker(p *profileRecord, slot int) {
	if p == nil || groups == nil || !p.IsFriend || p.IsBlocked || social != nil {
		return
	}
	uid := socialStripUserID(p.UID)
	if slot < 0 || slot >= len(groups.rows) || !contactMatchesRow(groups.rows[slot], uid) {
		slot = callSlot("u" + uid)
	}
	if slot < 0 || !contactMatchesRow(groups.rows[slot], uid) {
		notice("Liên hệ này không còn khả dụng")
		return
	}
	name := strings.TrimSpace(p.DisplayName)
	if name == "" {
		name = p.ZaloName
	}
	if name == "" {
		name = "Liên hệ"
	}
	// Profile sharing never inherits the toolbar's phone preference.
	card := &contactShareCard{uid: uid, name: name, avatar: p.Avatar}
	(&forwardDialog{src: groups.rows[slot].ID, kind: shareProfile, title: "Chia sẻ danh thiếp",
		card: card, items: []inbox.Message{card.message()}}).open()
}

type contactPicker struct {
	session           *network
	sample            *sampleDB
	direct, withPhone bool
	selected          []personChoice
	cards             []contactShareCard
	codes             <-chan map[model.ID]string
	ack               <-chan error
	completed, first  int
}

func (d *socialDialog) startContactPicker() {
	p := &contactPicker{session: online, sample: local, withPhone: true}
	d.contacts = p
	if d.slot >= 0 && d.slot < len(groups.rows) {
		p.direct = groups.rows[d.slot].Direct
	}
	// Per-account default matches getRememberSendWithPhoneNumber.
	if online != nil && online.archive != nil {
		_ = online.archive.readSettingQueued(contactPhonePref, &p.withPhone)
	} else if local != nil {
		p.withPhone = local.pref(contactPhonePref) != "false"
	}
	d.choices = friendPickerChoices(nil)
	d.choices = slices.DeleteFunc(d.choices, func(c personChoice) bool {
		return !contactMatchesRow(groups.rows[c.slot], socialStripUserID(c.id))
	})
}

func (d *socialDialog) toggleContactPhone() {
	p := d.contacts
	if d.contactBusy() || p == nil || !p.current() {
		return
	}
	p.withPhone = !p.withPhone
	if online != nil && online.archive != nil {
		if err := online.archive.QueueSetting(contactPhonePref, p.withPhone); err != nil {
			d.msg = "Không lưu được tùy chọn cho lần sau"
		}
	} else if local != nil {
		local.savePref(contactPhonePref, fmt.Sprint(p.withPhone))
	}
}

func (p *contactPicker) current() bool {
	return groups != nil && p.session == online && p.sample == local && (local != nil ||
		online != nil && !online.closed.Load() && (online.ctx == nil || online.ctx.Err() == nil))
}

func (d *socialDialog) contactBusy() bool {
	return d.contacts != nil && (d.contacts.codes != nil || d.contacts.ack != nil)
}

func (d *socialDialog) toggleContact(c personChoice) {
	p := d.contacts
	if p == nil || d.contactBusy() || !p.current() {
		return
	}
	d.msg = ""
	if i := slices.IndexFunc(p.selected, func(item personChoice) bool { return item.id == c.id }); i >= 0 {
		p.selected = slices.Delete(p.selected, i, i+1)
		delete(d.picked, c.id)
	} else if len(p.selected) == contactShareLimit {
		d.msg = "Chỉ có thể chọn tối đa 9 danh thiếp"
	} else {
		p.selected = append(p.selected, c)
		d.picked[c.id] = true
	}
	p.first = max(0, len(p.selected)-d.contactLayout().visible)
}

func (p *contactPicker) cardFor(c personChoice) (contactShareCard, bool) {
	if !p.current() {
		return contactShareCard{}, false
	}
	uid, slot := socialStripUserID(c.id), c.slot
	if slot < 0 || slot >= len(groups.rows) || socialStripUserID(groups.rows[slot].ID) != uid || !groups.rows[slot].Direct {
		slot = callSlot("u" + uid)
	}
	if slot < 0 || !contactMatchesRow(groups.rows[slot], uid) {
		return contactShareCard{}, false
	}
	row := groups.rows[slot]
	card := contactShareCard{uid: uid, name: row.Name, avatar: row.Avatar}
	if groups.store != nil {
		name, phone := groups.store.FriendCard(uid)
		if name != "" {
			card.name = name
		}
		if p.withPhone {
			card.phone = contactPhoneLabel(phone)
		}
	}
	if card.name == "" {
		card.name = "Liên hệ"
	}
	return card, true
}

func (d *socialDialog) contactTarget() (int, inbox.Row, bool) {
	if d.contacts == nil || !d.contacts.current() || !chatAccess(d.target) {
		return -1, inbox.Row{}, false
	}
	slot := callSlot(d.target)
	if slot < 0 {
		return -1, inbox.Row{}, false
	}
	r := groups.rows[slot]
	if r.Direct != d.contacts.direct || !forwardRecipientAllowed(r) {
		return -1, inbox.Row{}, false
	}
	if !r.Direct && local != nil {
		policy := policyForThread(r.ID)
		if policy.KnownGroup && policy.Setting.LockSendMsg != 0 && !isAdminRole(policy.Role) {
			return -1, inbox.Row{}, false
		}
	}
	return slot, r, true
}

func (d *socialDialog) submitContacts() {
	p := d.contacts
	if d != social || p == nil || d.contactBusy() || len(p.selected) == 0 || len(p.selected) > contactShareLimit {
		return
	}
	slot, _, ok := d.contactTarget()
	if !ok {
		d.msg = "Hội thoại không còn khả dụng"
		return
	}
	p.cards, p.completed = nil, 0
	ids := make([]model.ID, 0, len(p.selected))
	for _, choice := range p.selected {
		card, ok := p.cardFor(choice)
		if !ok {
			d.msg = "Danh bạ đã thay đổi. Hãy kiểm tra lại."
			return
		}
		p.cards = append(p.cards, card)
		ids = append(ids, card.uid)
	}
	if local != nil {
		items := make([]inbox.Message, 0, len(p.cards))
		for _, card := range p.cards {
			items = append(items, card.message())
		}
		if !postSampleCards(-1, []int{slot}, items) {
			d.msg = "Chưa gửi được danh thiếp"
			return
		}
		d.close()
		notice(fmt.Sprintf("Đã gửi %d danh thiếp", len(items)))
		return
	}
	if online.c == nil || online.wg == nil || online.ctx == nil {
		d.msg = "Cần kết nối tài khoản"
		return
	}
	ctx, cancel := context.WithTimeout(online.ctx, 8*time.Second)
	ch := make(chan map[model.ID]string, 1)
	d.cancel, p.codes, d.msg = cancel, ch, ""
	c := online.c
	online.wg.Go(func() {
		defer cancel()
		codes, _ := fetchContactQRs(ctx, c, ids)
		ch <- codes
		wakeUI()
	})
}

// Wait for an acknowledgement before submitting another card. If the user
// stops or closes the picker, no more operations enter the outbox.
func (d *socialDialog) pollContacts() bool {
	p := d.contacts
	if d != social || p == nil {
		return false
	}
	if !p.current() {
		d.close()
		return true
	}
	select {
	case codes := <-p.codes:
		p.codes, d.cancel = nil, nil
		for i, card := range p.cards {
			p.cards[i].qr = codes[card.uid]
		}
	case err := <-p.ack:
		p.ack = nil
		if err != nil {
			d.finishContactBatch("Chưa gửi hết. Kiểm tra trước khi gửi lại.")
			return true
		}
		p.completed++
	default:
		return false
	}
	if p.completed == len(p.cards) {
		d.close()
		notice(fmt.Sprintf("Đã gửi %d danh thiếp", p.completed))
		return true
	}
	_, r, ok := d.contactTarget()
	card := p.cards[p.completed]
	current, valid := p.cardFor(p.selected[p.completed])
	if !ok || !valid || card.uid != current.uid || current.phone != card.phone {
		d.finishContactBatch("Thông tin đã thay đổi. Hãy kiểm tra lại.")
		return true
	}
	op, _, err := buildForwardOperation(r, card.message())
	done := make(chan error, 1)
	op.forwardDone = done
	if err != nil || !online.submit(op) {
		d.finishContactBatch("Chưa gửi được. Vui lòng thử lại.")
		return true
	}
	p.ack = done
	return true
}

func (d *socialDialog) finishContactBatch(reason string) {
	p := d.contacts
	d.msg = fmt.Sprintf("Đã gửi %d/%d. %s", p.completed, len(p.cards), reason)
	for _, c := range p.selected[:p.completed] {
		delete(d.picked, c.id)
	}
	p.selected = slices.Delete(p.selected, 0, p.completed)
	p.cards, p.completed, p.first = nil, 0, 0
}
