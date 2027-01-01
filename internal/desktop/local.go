package desktop

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
	_ "modernc.org/sqlite"
	"zalo-go/internal/inbox"
)

// The sample profile is isolated. It has no live SDK session and cannot
// send, acknowledge, or modify anything on Zalo.
type sampleDB struct {
	*sql.DB
	version   int
	nextDraft time.Time
	lastMarks string
	lastDark  bool
	drafts    map[int]string
}

var local *sampleDB
var sampleThreads = append([]thread(nil), people...)

const schema = `
PRAGMA journal_mode=WAL;
PRAGMA busy_timeout=2000;
PRAGMA cache_size=-512;
PRAGMA foreign_keys=ON;
CREATE TABLE IF NOT EXISTS threads(
 id INTEGER PRIMARY KEY, name TEXT NOT NULL, photo INTEGER, members INTEGER, tag INTEGER DEFAULT 0,
 pinned INTEGER DEFAULT 0, muted INTEGER DEFAULT 0, unread INTEGER DEFAULT 0, draft TEXT DEFAULT ''
);
CREATE TABLE IF NOT EXISTS draft_marks(cid INTEGER PRIMARY KEY REFERENCES threads(id) ON DELETE CASCADE, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS muted_until(cid INTEGER PRIMARY KEY REFERENCES threads(id), until_ts INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS thread_members(cid INTEGER NOT NULL REFERENCES threads(id),uid INTEGER NOT NULL REFERENCES threads(id), PRIMARY KEY(cid,uid));
CREATE TABLE IF NOT EXISTS messages(
 id INTEGER PRIMARY KEY AUTOINCREMENT, cid INTEGER NOT NULL REFERENCES threads(id),
 at INTEGER NOT NULL, sender TEXT, body TEXT NOT NULL, self INTEGER NOT NULL,
 image_no INTEGER DEFAULT -1, quote TEXT DEFAULT '', pinned INTEGER DEFAULT 0,
 reaction TEXT DEFAULT '', remote TEXT UNIQUE
);
CREATE TABLE IF NOT EXISTS message_extras(mid INTEGER PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS recent ON messages(cid,id DESC);
CREATE INDEX IF NOT EXISTS pins ON messages(cid,pinned,id DESC);
CREATE TABLE IF NOT EXISTS prefs(key TEXT PRIMARY KEY,value TEXT NOT NULL);
`

func openSample(path string) (*sampleDB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	d := &sampleDB{DB: db, drafts: make(map[int]string)}
	if _, e = db.Exec(schema); e == nil {
		e = d.seed()
	}
	if e == nil {
		e = d.seedMembers()
	}
	if e != nil {
		db.Close()
		return nil, e
	}
	if rows, e := d.Query("SELECT id,draft FROM threads WHERE draft<>''"); e == nil {
		for rows.Next() {
			var id int
			var text string
			if rows.Scan(&id, &text) == nil {
				d.drafts[id] = text
			}
		}
		rows.Close()
	}
	d.lastDark = d.pref("dark") == "true"
	d.expireMutes(time.Now().Unix())
	d.QueryRow("PRAGMA data_version").Scan(&d.version)
	return d, nil
}
func (d *sampleDB) seed() error {
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var count int
	if e = tx.QueryRow("SELECT count(*) FROM threads").Scan(&count); e != nil || count > 0 {
		return e
	}
	now := time.Now().Truncate(time.Minute)
	for i, p := range sampleThreads {
		unreadCount := 0
		if p.pending {
			unreadCount = i + 1
		}
		if _, e = tx.Exec("INSERT INTO threads(id,name,photo,members,tag,pinned,unread) VALUES(?,?,?,?,?,?,?)", i, p.name, p.photo, p.count, p.tag, i < 2, unreadCount); e != nil {
			return e
		}
		last := now.Add(-time.Duration(i*i+1) * time.Minute)
		if i == 3 {
			last = now.Add(-time.Minute)
		}
		type seed struct {
			body  string
			self  bool
			photo int
		}
		seq := []seed{{"Chào buổi sáng! ☀️", false, -1}, {"Mình gửi lại lịch hẹn nhé", true, -1}, {p.preview, false, -1}}
		switch i {
		case 3:
			seq = []seed{
				{"Quán này được nè, bà thấy sao?", false, -1}, {"[Hình ảnh]", false, 0},
				{"Nhìn đẹp ha, vậy T7 này nha", true, -1}, {"Ok luôn, hôm đó tui qua đón bà", false, -1}, {"Ok nha, cuối tuần gặp", true, -1},
			}
		case 0:
			seq = []seed{
				{"Cả nhà đặt món trước 11 giờ nhé! 🍜", false, -1}, {"Mình đã đặt bàn cạnh cửa sổ cho 8 người.", true, -1},
				{"[Hình ảnh]", false, 2}, {"Địa chỉ quán mình ghim trên đầu nhóm rồi nhé. Mọi người đến sớm một chút cho dễ tìm chỗ gửi xe.", false, -1},
				{"Gặp nhau lúc 11 giờ 30 nha! ❤️", false, -1},
			}
		case 7:
			seq = nil
			for n := 1; n <= 80; n++ {
				seq = append(seq, seed{fmt.Sprintf("Việc số %d · Kiểm tra tiến độ và cập nhật tài liệu", n), n%3 == 0, -1})
			}
			seq = append(seq, seed{"🔥 𝐓𝐡𝐨̂𝐧𝐠 𝐛𝐚́𝐨 · Duyệt bản tiếng Việt 🇻🇳 thành công ✅ /-li", false, -1})
		}
		for n, m := range seq {
			sender := p.name
			if p.count > 0 {
				sender = sampleThreads[1+n%6].name
			}
			if m.self {
				sender = "Bạn"
			}
			_, e = tx.Exec("INSERT INTO messages(cid,at,sender,body,self,image_no,pinned,reaction,remote) VALUES(?,?,?,?,?,?,?,?,?)", i, last.Add(-time.Duration(len(seq)-n-1)*time.Minute).UnixMilli(), sender, m.body, m.self, m.photo, i == 0 && n == 0, map[bool]string{true: "❤️"}[i == 3 && n == 4], fmt.Sprintf("seed-%d-%d", i, n))
			if e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}
func (d *sampleDB) changed() bool {
	var v int
	if d.QueryRow("PRAGMA data_version").Scan(&v) != nil || d.version == v {
		return false
	}
	d.version = v
	return true
}
func (d *sampleDB) savePref(k, v string) {
	d.exec("INSERT OR REPLACE INTO prefs(key,value) VALUES(?,?)", k, v)
}
func (d *sampleDB) pref(k string) string {
	var v string
	_ = d.QueryRow("SELECT value FROM prefs WHERE key=?", k).Scan(&v)
	return v
}
func (d *sampleDB) exec(q string, args ...any) bool {
	if _, err := d.Exec(q, args...); err != nil {
		notice("Không lưu được thay đổi trên máy")
		return false
	}
	return true
}
func (d *sampleDB) saveDraft() {
	if pc := selectedPopout(); pc != nil {
		withChildChatContext(pc, d.saveDraft)
		return
	}
	if selected < 0 {
		return
	}
	marks := draftMetadata(draft)
	tx, err := d.Begin()
	if err == nil {
		defer tx.Rollback()
		_, err = tx.Exec("UPDATE threads SET draft=? WHERE id=?", draft, selected)
		if err == nil {
			if raw := marks; raw != "" {
				_, err = tx.Exec("INSERT OR REPLACE INTO draft_marks(cid,data) VALUES(?,?)", selected, raw)
			} else {
				_, err = tx.Exec("DELETE FROM draft_marks WHERE cid=?", selected)
			}
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		notice("Không lưu được bản nháp")
	} else if draft == "" {
		d.lastMarks = ""
		delete(d.drafts, selected)
	} else {
		d.lastMarks = marks
		d.drafts[selected] = draft
	}
}
func (d *sampleDB) selectThread(i int) {
	selected = i
	d.exec("UPDATE threads SET unread=0 WHERE id=?", i)
	var text, raw string
	_ = d.QueryRow("SELECT t.draft,coalesce(m.data,'') FROM threads t LEFT JOIN draft_marks m ON m.cid=t.id WHERE t.id=?", i).Scan(&text, &raw)
	openDraft(text, raw)
	d.lastMarks = raw
	d.restoreReply(i, raw)
	d.savePref("selected", strconv.Itoa(i))
	d.reload()
}
func (d *sampleDB) reload() {
	const q = `SELECT t.id,t.name,t.members,t.photo,t.tag,t.pinned,t.muted,t.unread,coalesce(m.at,0),coalesce(m.body,''),coalesce(m.self,0)
 FROM threads t LEFT JOIN messages m ON m.id=(SELECT id FROM messages WHERE cid=t.id ORDER BY id DESC LIMIT 1)
 ORDER BY t.pinned DESC,CASE WHEN t.pinned=1 THEN t.id END, m.at DESC,t.id`
	rows, e := d.Query(q)
	if e != nil {
		notice("Không tải được hội thoại")
		return
	}
	g := groups
	g.order = g.order[:0]
	g.totalUnread = 0
	for rows.Next() {
		var i int
		var r inbox.Row
		var p thread
		var self bool
		if rows.Scan(&i, &r.Name, &r.Members, &p.photo, &p.tag, &r.Pinned, &r.Muted, &r.Unread, &r.At, &r.Preview, &self) != nil || i < 0 || i > inbox.MaxGroups {
			continue
		}
		for len(people) <= i {
			people = append(people, thread{})
		}
		for len(g.rows) <= i {
			g.rows = append(g.rows, inbox.Row{})
		}
		for len(g.names) <= i {
			g.names = append(g.names, "")
		}
		r.ID = model.ID(strconv.Itoa(i))
		r.Direct = r.Members == 0
		p.name = r.Name
		p.count = r.Members
		p.preview = r.Preview
		p.pending = r.Unread > 0
		if self {
			p.preview = "Bạn: " + p.preview
		}
		if r.At > 0 {
			p.when = clockLabel(r.At)
		}
		if g.personal != nil {
			if tag, ok := g.personal.Labels[r.ID]; ok {
				p.tag = labelColor(tag)
			}
		}
		people[i] = p
		g.names[i] = strings.ToLower(p.name)
		g.rows[i] = r
		g.order = append(g.order, i)
		if !r.Muted && !r.Left {
			g.totalUnread += r.Unread
		}
	}
	rows.Close()
	g.summary = "Zalo - Trúc Nguyễn"
	if name := d.pref("sample-account"); name != "" {
		g.summary = "Zalo - " + name
	}
	g.commonLabel = d.commonLabel(selected)
	g.filter()
	d.loadPage()
}
func clockLabel(at int64) string {
	return clockLabelAt(at, time.Now())
}

// clockLabelAt matches Zalo PC's DPHK.getConvTimestamp(..., "time-range-year"):
// <60s -> "Vài giây", 1..59m -> "X phút", 1..23h -> "X giờ", yesterday -> "Hôm qua",
// 2..7d (same year) -> "X ngày", >7d (same year) -> "dd/MM", prior year -> "dd/MM/yy".
func clockLabelAt(at int64, now time.Time) string {
	if at <= 0 {
		return ""
	}
	t := time.UnixMilli(at).In(now.Location())
	delta := now.Sub(t)
	if delta >= 0 && delta < time.Minute {
		return "Vài giây"
	}
	if delta >= time.Minute && delta < time.Hour {
		return fmt.Sprintf("%d phút", int(delta/time.Minute))
	}
	if delta >= time.Hour && delta < 24*time.Hour {
		return fmt.Sprintf("%d giờ", int(delta/time.Hour))
	}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	tDayStart := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, now.Location())
	calDays := int((todayStart.Sub(tDayStart) + 12*time.Hour) / (24 * time.Hour))
	if calDays == 1 {
		return "Hôm qua"
	}
	if t.Year() != now.Year() {
		return t.Format("02/01/06")
	}
	if calDays >= 2 && calDays <= 7 {
		return fmt.Sprintf("%d ngày", calDays)
	}
	return t.Format("02/01")
}
func (d *sampleDB) loadPage() {
	g := groups
	rows, e := d.Query("SELECT id,at,sender,body,self,image_no,quote,reaction,pinned,coalesce((SELECT data FROM message_extras WHERE mid=messages.id),'') FROM messages WHERE cid=? ORDER BY id DESC LIMIT ? OFFSET ?", selected, 65, g.dbOffset)
	if e != nil {
		notice("Không đọc được tin nhắn")
		return
	}
	g.page = g.page[:0]
	for rows.Next() {
		var m inbox.Message
		var photo int
		if e = rows.Scan(&m.ID, &m.At, &m.Sender, &m.Text, &m.Self, &photo, &m.Quote, &m.Reaction, &m.Pinned, &m.Extra); e != nil {
			break
		}
		m.Image = photo + 1
		m.Plain = m.Image == 0 && m.Details().Web == ""
		if m.Text == "Tin nhắn đã thu hồi" {
			m.Recall()
		}
		g.page = append(g.page, m)
	}
	rows.Close()
	g.older = -1
	if len(g.page) > 64 {
		g.older = 1
		g.page = g.page[:64]
	}
	g.board = nil
	rows, e = d.Query("SELECT id,body,sender FROM messages WHERE cid=? AND pinned=1 ORDER BY id DESC LIMIT 50", selected)
	if e != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var m inbox.Message
		if rows.Scan(&m.ID, &m.Text, &m.Sender) == nil {
			m.Pinned = true
			g.board = append(g.board, m)
		}
	}
}
func (d *sampleDB) post(cid int, body, quote string, imageNo int) bool {
	if strings.TrimSpace(body) == "" {
		return false
	}
	tx, err := d.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO messages(cid,at,sender,body,self,quote,image_no) VALUES(?,?,'Bạn',?,1,?,?)", cid, time.Now().UnixMilli(), body, quote, imageNo); err != nil {
		return false
	}
	if cid == selected && body == draft && editor.text == draft && imageNo < 0 {
		details := inbox.Extra{Styles: editor.styles, Mentions: editor.mentions, Urgency: editor.urgency}
		if replyTo != nil && quote != "" && replyTo.Text == quote {
			details.QuoteID = replyTo.ID
		}
		if extra := details.Encode(); extra != "" {
			if _, err = tx.Exec("INSERT INTO message_extras(mid,data) VALUES(last_insert_rowid(),?)", extra); err != nil {
				return false
			}
		}
	}
	if cid == selected {
		if _, err = tx.Exec("DELETE FROM draft_marks WHERE cid=?", cid); err != nil {
			return false
		}
		if _, err = tx.Exec("UPDATE threads SET draft='' WHERE id=?", cid); err != nil {
			return false
		}
	}
	if err = tx.Commit(); err != nil {
		return false
	}
	if cid == selected {
		delete(d.drafts, cid)
		d.lastMarks = ""
		draft = ""
		replyTo = nil
		groups.resetScroll()
	}
	d.reload()
	return true
}
func (d *sampleDB) saveShutdown() error {
	if d == nil {
		return nil
	}
	if selected >= 0 {
		d.saveDraft()
		d.savePref("selected", strconv.Itoa(selected))
	}
	dark := theme == night
	d.savePref("dark", strconv.FormatBool(dark))
	d.lastDark = dark
	return d.Close()
}
func runSample(snapshot bool) {
	var dir string
	var err error
	if snapshot {
		dir, err = os.MkdirTemp("", "zalo-go-fixture-*")
		must(err)
		defer os.RemoveAll(dir)
	} else {
		dir, err = appDir()
		must(err)
	}
	local, err = openSample(filepath.Join(dir, "sample.db"))
	must(err)
	defer func() {
		_ = local.saveShutdown()
		local = nil
	}()
	api.SetWindowTitle(win, "Zalo Go · Dữ liệu mẫu")
	groups = &groupView{older: -1, lastSelected: -1}
	people = nil
	infoOpen = W >= 1190
	selected = 3
	if i, e := strconv.Atoi(local.pref("selected")); e == nil && i >= 0 && i <= inbox.MaxGroups {
		var present int
		if local.QueryRow("SELECT 1 FROM threads WHERE id=?", i).Scan(&present) == nil {
			selected = i
		}
	}
	if local.pref("dark") == "true" {
		theme = night
	}
	personal()
	local.selectThread(selected)
	if snapshot {
		scene()
		sample("sample_chat")
		snap("sample-chat.png")
		appendInput("Mình đã nhận được tài liệu rồi nhé 👍🏽\nHẹn cả nhóm lúc 8 giờ sáng mai!")
		keyWithMods(keyLeft, true, true)
		keyWithMods(keyLeft, true, true)
		keyWithMods(keyLeft, true, true)
		openContext(draftX()+195, H-20)
		scene()
		snap("sample-editor.png")
		closeMenu()
		draft, focus = "", ""
		editor = draftEditor{}
		openSocial("create", selected)
		social.selectAt(0)
		social.title = "Hẹn nhau cuối tuần"
		scene()
		snap("sample-create.png")
		social.close()
		choose(0)
		scene()
		snap("sample-group.png")
		openSocial("members", selected)
		scene()
		snap("sample-members.png")
		social.close()
		scene()
		if len(hits) > 0 {
			openContext(hits[0].x+3, hits[0].y+4)
			scene()
			snap("sample-menu.png")
			menuItems = nil
		}
		choose(7)
		scene()
		snap("sample-fonts.png")
		theme = night
		scene()
		snap("sample-dark.png")
		sample("sample_gallery")
		theme = day
		return
	}
	loop(nil, true)
}
