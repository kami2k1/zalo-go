package desktop

import (
	"slices"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"zalo-go/internal/inbox"
)

// The PC member filter compares fromUid, using "0" for the current user.
// Display names can be shared, changed, or absent on an older media page.
func mediaSenderID(m inbox.Message) model.ID {
	var self model.ID
	if online != nil && online.c != nil {
		self = online.c.SelfID()
	}
	return mediaSenderIDFor(m, self)
}

func mediaSenderIDFor(m inbox.Message, self model.ID) model.ID {
	if m.Self || m.UID == "0" {
		return "0"
	}
	if !validSenderUID(m.UID) {
		return ""
	}
	id := model.ID(m.UID)
	if self != "" && self == id {
		return "0"
	}
	return id
}

func mediaSenderChoices(thread model.ID, slot int, list []inbox.Message, panel *rightPanelState) []personChoice {
	var row inbox.Row
	if groups != nil && slot >= 0 && slot < len(groups.rows) && groups.rows[slot].ID == thread {
		row = groups.rows[slot]
	}
	self := model.ID("")
	if online != nil && online.c != nil {
		self = online.c.SelfID()
	}
	me := personChoice{id: "0", name: "Bạn", avatar: profileAvatar, slot: -1}
	if local == nil && (row.Direct || strings.HasPrefix(thread.String(), "u")) {
		options := []personChoice{me}
		uid := model.ID(strings.TrimPrefix(thread.String(), "u"))
		if !validSenderUID(uid.String()) || uid == self || isCloudThread(thread) {
			return options
		}
		peer := personChoice{id: uid, name: strings.TrimSpace(row.Name), avatar: row.Avatar, slot: -1}
		if peer.name == "" {
			for _, m := range list {
				if mediaSenderID(m) == uid && strings.TrimSpace(m.Sender) != "" {
					peer.name = strings.TrimSpace(m.Sender)
					break
				}
			}
		}
		resolveMediaSender(&peer)
		return append(options, peer)
	}
	policy := policyForThread(thread)
	locked := policy.Setting.LockViewMember != 0 && !isAdminRole(policy.Role)
	var directory mentionDirectoryEntry
	if online != nil {
		directory = online.mentionDirectory.lookup(thread)
		locked = locked || directory.locked
	}
	var roster []personChoice
	if panel != nil && panel.threadID == thread && panel.members.loaded {
		roster = panel.members.all
		locked = locked || panel.members.hidden
	}
	allowed := make(map[model.ID]bool)
	if locked {
		allowed["0"] = true
		allowed[policy.CreatorID] = true
		for _, uid := range policy.AdminIDs {
			allowed[uid] = true
		}
		for _, set := range [][]personChoice{directory.people, roster} {
			for _, p := range set {
				if p.role == "Trưởng nhóm" || p.role == "Phó nhóm" {
					allowed[p.id] = true
				}
			}
		}
	}
	byID := make(map[model.ID]personChoice)
	latestName := make(map[model.ID]int64)
	var samples map[string]bool
	var out []personChoice
	for _, m := range list {
		if m.DeletedForMe || m.Recalled || m.Expired || m.Transient || m.ThreadID != "" && thread != "" && !sameViewerThread(m.ThreadID, thread.String()) {
			continue
		}
		id := mediaSenderID(m)
		name := strings.TrimSpace(m.Sender)
		if id == "" {
			// The bundled sample table predates sender IDs.
			if local != nil && name != "" && !samples[name] {
				if samples == nil {
					samples = make(map[string]bool)
				}
				samples[name] = true
				out = append(out, personChoice{slot: -1, name: name})
			}
			continue
		}
		if locked && !allowed[id] {
			continue
		}
		p, ok := byID[id]
		if !ok {
			p = personChoice{id: id, slot: -1}
		}
		if name != "" && (p.name == "" || m.At > latestName[id]) {
			p.name = name
			latestName[id] = m.At
		}
		byID[id] = p
	}
	// A directory is scoped to the originating conversation. Never fill a
	// hidden group's picker with arbitrary senders from its message history.
	for _, set := range [][]personChoice{directory.people, roster} {
		for _, p := range set {
			id := p.id
			if id != "" && id == self {
				id = "0"
			}
			if id != "0" && !validSenderUID(id.String()) || locked && !allowed[id] {
				continue
			}
			item := byID[id]
			item.id, item.slot = id, -1
			if name := strings.TrimSpace(p.name); name != "" && !strings.HasPrefix(name, "Thành viên ") {
				item.name = name
			}
			if p.avatar != "" {
				item.avatar = p.avatar
			}
			byID[id] = item
		}
	}
	for id, p := range byID {
		if id == "0" {
			p = me
		} else {
			resolveMediaSender(&p)
		}
		out = append(out, p)
	}
	order := collate.New(language.Vietnamese)
	slices.SortFunc(out, func(a, b personChoice) int {
		if a.id == "0" && b.id != "0" {
			return -1
		}
		if b.id == "0" && a.id != "0" {
			return 1
		}
		if c := order.CompareString(a.name, b.name); c != 0 {
			return c
		}
		return compareMID(a.id.String(), b.id.String())
	})
	return out
}

func resolveMediaSender(p *personChoice) {
	if online != nil {
		if cached, ok := online.senders.entries[p.id]; ok {
			if p.avatar == "" {
				p.avatar = cached.person.avatar
			}
			if name := strings.TrimSpace(cached.person.name); name != "" {
				p.name = name
			}
		}
	}
	p.name = strings.TrimSpace(contactAliases.resolveName(p.id, p.name))
	if p.name == "" {
		p.name = "Thành viên " + p.id.String()
	}
}

// Freeze the choices while the menu is open. New pages and sender profile
// refreshes must not change which person the next click will select.
func (rp *rightPanelState) openMediaSenderChooser(mx, my int) {
	thread, tab := rp.threadID, rp.media.tab
	options := make([]personChoice, 1, len(rp.media.senders)+1)
	options[0] = personChoice{slot: -1, name: "Tất cả người gửi"}
	options = append(options, rp.media.senders...)
	c := &listChooser{x: mx, y: my, hint: "Tìm kiếm", icon: "User_24_Line", order: make([]int, len(options))}
	for i := range c.order {
		c.order[i] = i
	}
	c.label = func(i int) string { return options[i].name }
	c.person = func(i int) *personChoice {
		if i == 0 {
			return nil
		}
		return &options[i]
	}
	c.choose = func(i int) {
		if rp.threadID != thread || rp.media.tab != tab {
			return
		}
		rp.media.senderFilter, rp.media.senderUID = "", ""
		if i > 0 {
			rp.media.senderFilter, rp.media.senderUID = options[i].name, options[i].id
		}
		rp.mediaFilterChanged()
	}
	c.filter()
}

// Filtering a page by sender should not remove the other available choices.
func mediaSenderCandidates(items []inbox.Message, previous []personChoice, active model.ID) []inbox.Message {
	if active == "" || len(previous) == 0 {
		return items
	}
	out := make([]inbox.Message, 0, len(items)+len(previous))
	out = append(out, items...)
	for _, p := range previous {
		if p.id != "" {
			out = append(out, inbox.Message{UID: p.id.String(), Sender: p.name})
		}
	}
	return out
}
