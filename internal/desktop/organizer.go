package desktop

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type personalItem struct {
	Kind, Text, Name string
	Thread           model.ID
	Due              int64
	Done             bool
}
type organizer struct {
	Sharing                    shareActivity
	RecentEmoji, FavoriteEmoji []string
	QuickEmoji                 map[model.ID]string `json:",omitempty"`
	Folders                    chatFolders
	TabSeen                    tabMarks
	Alerts                     alertOptions
	Calls                      []callLogEntry
	Items                      []personalItem
	Labels                     map[model.ID]string
	AccountLabels              []model.Label
	AccountLabelVersion        int   `json:",omitempty"`
	AccountLabelUpdatedAt      int64 `json:",omitempty"`
	AccountLabelsKnown         bool  `json:",omitempty"`
	Polls                      map[model.ID][]model.Poll
	next                       int64
	failed                     bool
}

const personalKey = "personal-v1"

func (a *archive) personal(o *organizer, save bool) error {
	var data []byte
	if !save {
		e := a.db.QueryRow("SELECT v FROM preferences WHERE k=?", personalKey).Scan(&data)
		if errors.Is(e, sql.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		plain, e := a.aead.Open(nil, nil, data, []byte(personalKey))
		if e != nil {
			return e
		}
		defer clear(plain)
		return json.Unmarshal(plain, o)
	}
	raw, e := json.Marshal(o)
	if e != nil {
		return e
	}
	defer clear(raw)
	_, e = a.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", personalKey, a.aead.Seal(nil, nil, raw, []byte(personalKey)))
	return e
}
func personal() *organizer {
	if groups.personal != nil {
		return groups.personal
	}
	o := &organizer{}
	var err error
	if local != nil {
		if s := local.pref(personalKey); s != "" {
			err = json.Unmarshal([]byte(s), o)
		}
	} else if online != nil && online.archive != nil {
		err = online.archive.personal(o, false)
	}
	if err != nil {
		o = &organizer{failed: true}
		notice("Không đọc được dữ liệu cá nhân trên máy")
	}
	if o.Labels == nil {
		o.Labels = map[model.ID]string{}
	}
	if o.Polls == nil {
		o.Polls = map[model.ID][]model.Poll{}
	}
	if len(o.AccountLabels) > 0 {
		o.AccountLabels = normalizeAccountLabels(o.AccountLabels)
	}
	o.schedule()
	groups.personal = o
	if online != nil {
		online.labels.hydrateFromOrganizer(o)
	}
	if (online != nil || live) && len(o.AccountLabels) > 0 {
		refreshAccountLabelTags()
	}
	return o
}
func (o *organizer) schedule() {
	o.next = 0
	for _, v := range o.Items {
		if !v.Done && v.Due > 0 && (o.next == 0 || v.Due < o.next) {
			o.next = v.Due
		}
	}
}
func (o *organizer) save() bool {
	o.schedule()
	var e error
	if o.failed {
		notice("Dữ liệu cũ được giữ nguyên")
		return false
	}
	if local != nil {
		var raw []byte
		raw, e = json.Marshal(o)
		if e == nil {
			_, e = local.Exec("INSERT OR REPLACE INTO prefs(key,value) VALUES(?,?)", personalKey, string(raw))
		}
	} else if online != nil && online.archive != nil {
		e = online.archive.personal(o, true)
	}
	if e != nil {
		groups.personal = nil
		notice("Không lưu được thay đổi trên máy")
		return false
	}
	return true
}
func checkReminders(now int64) bool {
	if crop != nil || groups == nil || groups.personal == nil || modalTitle != "" || sheet != nil || social != nil || len(menuItems) > 0 || gallery >= 0 || expandedPhoto != "" {
		return false
	}
	o := groups.personal
	if o.next == 0 || now < o.next {
		return false
	}
	for i, v := range o.Items {
		if !v.Done && v.Due > 0 && v.Due <= now {
			o.Items[i].Due = 0
			if o.save() {
				confirm("Nhắc hẹn", v.Name+"\n"+v.Text, nil)
			}
			return true
		}
	}
	return false
}
func keepItem(v personalItem) bool {
	o := personal()
	if len(o.Items) >= 500 || len(v.Text) > 16384 || strings.TrimSpace(v.Text) == "" {
		notice("Kiểm tra nội dung hoặc dọn bớt mục đã lưu")
		return false
	}
	o.Items = append(o.Items, personalItem{})
	copy(o.Items[1:], o.Items[:len(o.Items)-1])
	o.Items[0] = v
	return o.save()
}
func itemFor(kind, text string) personalItem {
	v := personalItem{Kind: kind, Text: text}
	if groups != nil && selected >= 0 && selected < len(groups.rows) && kind != "quick" {
		v.Thread = groups.rows[selected].ID
		if selected < len(people) && people[selected].name != "" {
			v.Name = people[selected].name
		} else {
			v.Name = groups.rows[selected].Name
		}
	}
	return v
}
func personalList(kind string) {
	o := personal()
	title := map[string]string{"task": "Công việc", "saved": "Tin nhắn đã lưu", "quick": "Tin nhắn nhanh", "note": "Ghi chú"}[kind]
	d := newSheet(title, nil)
	d.hint, d.search = "Tìm trên máy", true
	back := func() { personalList(kind) }
	label := map[string]string{"task": "Thêm công việc", "saved": "Lưu ghi chú", "quick": "Thêm tin nhắn nhanh", "note": "Thêm ghi chú"}[kind]
	d.add("outline-add-list", label, "", func() { editItem(-1, itemFor(kind, ""), back) })
	if kind == "task" && online != nil {
		d.add("icon-outline-sync", "Công việc trên tài khoản", "Giao việc, nhận việc và theo dõi", func() { dismissSheet(); openTodoWorkspace() })
	}
	if kind == "quick" && online != nil {
		d.add("icon-outline-sync", "Tin nhắn nhanh trên tài khoản", "", func() { dismissSheet(); openQuickMsgManagerModal() })
	}
	for i, v := range o.Items {
		if v.Kind != kind {
			continue
		}
		sub, icon := v.Name, "outline-text-file"
		if v.Kind == "task" {
			icon = "icn-todo-list-checkbox-empty"
			if v.Done {
				icon = "icn-todo-list-checkbox-checked"
				sub = "Hoàn thành · " + sub
			}
			if v.Due > 0 && !v.Done {
				sub = time.Unix(v.Due, 0).Format("15:04 02/01") + " · " + sub
			}
		}
		if kind == "quick" {
			icon = "chatbar-quick-reply"
			sub = "Chèn vào ô soạn tin"
		}
		d.add(icon, v.Text, sub, func() { itemDetails(i, v, back) })
	}
}
func editItem(i int, v personalItem, back func()) {
	form("Nội dung", "Nhập nội dung", v.Text, "Lưu", back, func(s string) {
		if s == "" {
			sheet.status = "Nhập nội dung trước khi lưu"
			return
		}
		v.Text = s
		o := personal()
		if i < 0 {
			if !keepItem(v) {
				return
			}
		} else {
			if i >= len(o.Items) {
				return
			}
			o.Items[i] = v
			if !o.save() {
				return
			}
		}
		back()
	})
}
func insertDraft(text string) {
	if len(people) == 0 {
		notice("Chọn một cuộc trò chuyện")
		return
	}
	dismissSheet()
	focus = "draft"
	appendInput(text)
}

// insertDraftKeepOpen inserts text (such as an emoji clicked in .media-dock)
// directly into the active conversation draft without closing the open sheet.
func insertDraftKeepOpen(text string) {
	if len(people) == 0 {
		notice("Chọn một cuộc trò chuyện")
		return
	}
	if composerReadOnly() {
		return
	}
	currentDraft().insert(text)
}
func itemDetails(i int, v personalItem, back func()) {
	o := personal()
	d := newSheet(v.Text, back)
	d.add("outline-search", "Xem nội dung", v.Text, func() { confirm("Nội dung", v.Text, nil) })
	d.add("outline-copy", "Sao chép", "", func() { copyText(v.Text) })
	d.add("chatbar-quick-reply", "Chèn vào ô soạn tin", "", func() { insertDraft(v.Text) })
	if v.Thread != "" {
		d.add("tab-msg-act", "Mở hội thoại", v.Name, func() {
			for j, r := range groups.rows {
				if r.ID == v.Thread {
					dismissSheet()
					focusConversation(j)
					return
				}
			}
			d.status = "Hội thoại không còn trong danh sách"
		})
	}
	if v.Kind == "task" {
		title := "Đánh dấu hoàn thành"
		if v.Done {
			title = "Mở lại công việc"
		}
		d.add("check", title, "", func() {
			o.Items[i].Done = !v.Done
			if o.save() {
				back()
			}
		})
		d.add("outline-reminder", "Nhắc hẹn", "Khi ứng dụng đang mở", func() { remindItem(i, v, back) })
	}
	d.add("edit-name", "Chỉnh sửa", "", func() { editItem(i, v, back) })
	d.remove("Xóa khỏi danh sách", func() {
		confirm("Xóa mục này?", v.Text, func() {
			o.Items = slices.Delete(o.Items, i, i+1)
			if o.save() {
				back()
			}
		})
	})
}
func remindItem(i int, v personalItem, back func()) {
	d := newSheet("Nhắc hẹn", back)
	set := func(at int64) {
		o := personal()
		v.Done = false
		v.Due = at
		if i < 0 {
			if !keepItem(v) {
				return
			}
		} else {
			o.Items[i] = v
			if !o.save() {
				return
			}
		}
		dismissSheet()
		notice("Đã lưu công việc")
	}
	for _, n := range []int{5, 15, 30, 60, 180, 1440} {
		d.add("outline-clock", fmt.Sprintf("Sau %d phút", n), time.Now().Add(time.Duration(n)*time.Minute).Format("15:04 02/01"), func() { set(time.Now().Unix() + int64(n)*60) })
	}
	d.add("outline-reminder", "Chọn ngày giờ", "", func() {
		form("Nhắc hẹn", "15:04 31/12/2026", "", "Lưu", func() { remindItem(i, v, back) }, func(s string) {
			at, e := time.ParseInLocation("15:04 02/01/2006", s, time.Local)
			if e != nil || !at.After(time.Now()) {
				sheet.status = "Nhập giờ trong tương lai theo mẫu 15:04 31/12/2026"
				return
			}
			set(at.Unix())
		})
	})
	if v.Due != 0 {
		d.add("outline-trash", "Bỏ nhắc hẹn", "", func() { set(0) })
	}
}
func messageTools(m inbox.Message) {
	d := newSheet("Tùy chọn tin nhắn", nil)
	if id := m.Details().QuoteID; id != "" && id != m.ID && groups != nil && selected >= 0 && selected < len(groups.rows) {
		d.add("outline-reply", "Xem tin nhắn gốc", excerpt(m.Quote), func() {
			if groups != nil && selected >= 0 && selected < len(groups.rows) {
				jumpMessage(selected, groups.rows[selected].ID, id, "")
			}
		})
	}
	if m.At > 0 {
		d.add("outline-calendar", "Xem tin cùng ngày", time.UnixMilli(m.At).Format("15:04 · 02/01/2006"), func() { calendarAt(time.UnixMilli(m.At)) })
	}
	if !m.Transient {
		d.add("outline-pin", "Lưu trên máy", "", func() {
			if keepItem(itemFor("saved", m.Text)) {
				dismissSheet()
				notice("Đã lưu tin nhắn")
			}
		})
		d.add("icn-todo-normal", "Tạo công việc", "", func() { editItem(-1, itemFor("task", m.Text), func() { personalList("task") }) })
		d.add("outline-reminder", "Đặt nhắc hẹn", "", func() { remindItem(-1, itemFor("task", m.Text), func() { messageTools(m) }) })
		d.add("chatbar-quick-reply", "Lưu làm tin nhắn nhanh", "", func() { editItem(-1, itemFor("quick", m.Text), func() { personalList("quick") }) })
	}
	if online != nil && m.Plain && !m.Transient {
		if !m.Recalled && m.Expires == 0 {
			d.add("icn-todo-normal", "Giao việc từ tin nhắn", "Trên tài khoản", func() { dismissSheet(); openTodoEditorForThread(selected, m) })
		}
		d.add("outline-text-file", "Dịch tin nhắn", "", func() { translateMenu(m.Text) })
	}
	d.add("outline-copy", "Chèn vào ô soạn tin", "", func() { insertDraft(m.Text) })
}

// Offline sample-mode fallback labels using the exact Zalo PC UCdJ tag palette.
var labelNames = []string{"Khách hàng", "Gia đình", "Công việc", "Bạn bè", "Trả lời sau", "Đồng nghiệp"}
var labelColors = []uint32{0xd91b1b, 0xff6905, 0x0068ff, 0x4bc377, 0x6f3fcf, 0xf31bc8}

func labelColor(s string) uint32 {
	if s == "" {
		return 0
	}
	if strings.HasPrefix(s, "label:") {
		if groups != nil {
			if l, ok := groups.accountLabelByKey(s); ok {
				return parseLabelColor(l.Color)
			}
		}
		return 0
	}
	if strings.HasPrefix(s, "#") {
		if norm := verifyLabelColor(s); norm != "" {
			return parseLabelColor(norm)
		}
		return 0
	}
	if i := slices.Index(labelNames, s); i >= 0 {
		return labelColors[i]
	}
	return 0
}
func labelMenu(slot int) {
	if groups == nil || slot >= len(groups.rows) {
		return
	}
	if online != nil || live {
		serverLabelMenu(slot)
		return
	}
	// Sample mode only: offline fallback when no live account session is active.
	o := personal()
	d := newSheet("Phân loại", nil)
	set := func(name string) {
		if slot < 0 {
			groups.label = name
		} else {
			id := groups.rows[slot].ID
			if name == "" {
				delete(o.Labels, id)
			} else {
				o.Labels[id] = name
			}
			if !o.save() {
				return
			}
			people[slot].tag = labelColor(name)
		}
		groups.filter()
		offset = 0
		dismissSheet()
	}
	l := "Tất cả"
	if slot >= 0 {
		l = "Bỏ phân loại"
	}
	d.add("outline-tag", l, "", func() { set("") })
	for _, name := range labelNames {
		sub := ""
		if slot >= 0 && o.Labels[groups.rows[slot].ID] == name || slot < 0 && groups.label == name {
			sub = "Đang chọn"
		}
		d.add("Tag_24_Filled", name, sub, func() { set(name) })
	}
}
