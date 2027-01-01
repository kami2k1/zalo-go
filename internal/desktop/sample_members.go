package desktop

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
)

// Older sample databases had only a member count. Populate their example
// memberships once, without replacing chats or messages added by the user.
func (d *sampleDB) seedMembers() error {
	if d.pref("sample-roster") == "1" {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, pair := range [][2]int{{0, 1}, {0, 2}, {0, 3}, {0, 4}, {0, 5}, {0, 6}, {7, 1}, {7, 3}, {7, 4}, {7, 5}, {8, 1}, {8, 5}, {8, 6}, {8, 9}, {8, 10}, {11, 2}, {11, 3}, {11, 6}, {11, 9}} {
		if _, err = tx.Exec("INSERT OR IGNORE INTO thread_members(cid,uid) SELECT a.id,b.id FROM threads a,threads b WHERE a.id=? AND a.members>0 AND b.id=? AND b.members=0", pair[0], pair[1]); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO prefs(key,value) VALUES('sample-roster','1')"); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *sampleDB) commonGroups(slot int) []int {
	if d == nil || slot < 0 {
		return nil
	}
	rows, err := d.Query("SELECT m.cid FROM thread_members m JOIN threads t ON t.id=m.cid WHERE m.uid=? AND t.members>0 ORDER BY m.cid", slot)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var i int
		if rows.Scan(&i) == nil && i != slot && i >= 0 && i < len(people) {
			if groups != nil && i < len(groups.rows) && groups.rows[i].Direct {
				continue
			}
			ids = append(ids, i)
		}
	}
	return ids
}

func (d *sampleDB) roster(slot int) []personChoice {
	if d == nil || slot < 0 || slot >= len(people) {
		return nil
	}
	list := d.memberList(slot)
	for j, p := range list {
		if d.pref(fmt.Sprintf("admin/%d/%s", slot, p.id)) == "true" {
			list[j].role = "Phó nhóm"
		}
	}
	list = append([]personChoice{{id: model.ID("self"), name: "Bạn", slot: -1, role: "Trưởng nhóm"}}, list...)
	if slot >= 0 && slot < len(sampleThreads) {
		extra := []string{"Minh Anh", "Bảo Trâm", "Tuấn Vũ", "Quỳnh Trang", "Hải Nam", "Hồng Ngọc", "Thảo Vy", "Thành Đạt"}
		for i := 0; len(list) < people[slot].count && i < len(extra); i++ {
			list = append(list, personChoice{id: model.ID("example-" + strconv.Itoa(i)), name: extra[i], slot: -1})
		}
	}
	return list
}

func (d *sampleDB) openCommon(slot, x, y int) {
	ids := d.commonGroups(slot)
	if len(ids) == 0 {
		notice("Không có nhóm chung")
		return
	}
	showChoices(x, y, ids, "outline-create-group", "Tìm nhóm chung", func(i int) string { return people[i].name }, focusConversation)
}

func (d *sampleDB) commonLabel(slot int) string {
	return fmt.Sprintf("%d nhóm chung", len(d.commonGroups(slot)))
}

func (d *sampleDB) sampleAlias(slot int) (alias, realName string) {
	if d == nil || slot < 0 {
		return "", ""
	}
	alias = d.pref(fmt.Sprintf("alias/%d", slot))
	realName = d.pref(fmt.Sprintf("alias-real/%d", slot))
	if realName == "" {
		_ = d.QueryRow("SELECT name FROM threads WHERE id=? AND members=0", slot).Scan(&realName)
	}
	return alias, realName
}

func (d *sampleDB) setSampleAlias(slot int, alias string) bool {
	if d == nil || slot < 0 {
		return false
	}
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return d.removeSampleAlias(slot)
	}
	if utf8.RuneCountInString(alias) > maxAliasRunes {
		return false
	}
	var current string
	var members int
	if err := d.QueryRow("SELECT name,members FROM threads WHERE id=?", slot).Scan(&current, &members); err != nil || members != 0 {
		return false
	}
	realKey := fmt.Sprintf("alias-real/%d", slot)
	aliasKey := fmt.Sprintf("alias/%d", slot)
	existingReal := d.pref(realKey)
	tx, err := d.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if existingReal == "" && current != "" {
		if _, err = tx.Exec("INSERT OR REPLACE INTO prefs(key,value) VALUES(?,?)", realKey, current); err != nil {
			return false
		}
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO prefs(key,value) VALUES(?,?)", aliasKey, alias); err != nil {
		return false
	}
	if _, err = tx.Exec("UPDATE threads SET name=? WHERE id=? AND members=0", alias, slot); err != nil {
		return false
	}
	if err = tx.Commit(); err != nil {
		return false
	}
	if groups != nil {
		d.reload()
	}
	return true
}

func (d *sampleDB) removeSampleAlias(slot int) bool {
	if d == nil || slot < 0 {
		return false
	}
	realKey := fmt.Sprintf("alias-real/%d", slot)
	aliasKey := fmt.Sprintf("alias/%d", slot)
	realName := d.pref(realKey)
	tx, err := d.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM prefs WHERE key IN (?,?)", aliasKey, realKey); err != nil {
		return false
	}
	if realName != "" {
		if _, err = tx.Exec("UPDATE threads SET name=? WHERE id=? AND members=0", realName, slot); err != nil {
			return false
		}
	}
	if err = tx.Commit(); err != nil {
		return false
	}
	if groups != nil {
		d.reload()
	}
	return true
}
