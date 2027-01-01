package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

type cloudCheckpoint struct {
	id        model.ID
	next      cloudCursor
	direct    bool
	documents *documentHistoryJob
}

func validCheckpointMID(mid string) bool {
	if mid == "" || mid == "0" || len(mid) > 128 {
		return false
	}
	return strings.TrimSpace(mid) == mid && !strings.ContainsAny(mid, "\x00\r\n")
}

func (a *archive) checkpointKey(id model.ID) string {
	return fmt.Sprintf("cloud/%x", a.tag(id.StripGroupPrefix()))
}
func (a *archive) writeCheckpoint(tx *sql.Tx, c cloudCheckpoint) error {
	if a == nil || tx == nil || a.aead == nil {
		return errors.New("invalid checkpoint writer")
	}
	groupID := model.ID(c.id.StripGroupPrefix())
	if !validID(groupID) {
		return errors.New("invalid checkpoint group")
	}
	if c.direct {
		groupID = "u" + groupID
	}
	if c.documents != nil {
		if !c.direct || c.documents.Target != groupID {
			return ErrTransferAccountMismatch
		}
		if err := c.documents.advance(a, tx, c.next); err != nil {
			return err
		}
	}
	key := a.checkpointKey(groupID)
	if c.next.mid == "" {
		_, err := tx.Exec("DELETE FROM preferences WHERE k=?", key)
		return err
	}
	if !validCheckpointMID(c.next.mid) {
		return errors.New("invalid cloud cursor")
	}
	raw := append([]byte{0}, c.next.mid...)
	if c.next.old {
		raw[0] = 1
	}
	enc := a.aead.Seal(nil, nil, raw, []byte(key))
	clear(raw)
	_, err := tx.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", key, enc)
	return err
}
func (a *archive) resumeCloud(ctx context.Context, id model.ID) (cloudCursor, error) {
	return a.readCloudCheckpoint(ctx, id, false)
}

// Keep the direct and group namespaces disjoint even if the server gives
// both conversations the same numeric ID. Existing group keys are unchanged.
func (a *archive) resumeDirectCloud(ctx context.Context, id model.ID) (cloudCursor, error) {
	bare, direct := cloudTargetID(id)
	if !direct || !validID(bare) {
		return cloudCursor{}, errors.New("invalid direct cloud conversation")
	}
	return a.readCloudCheckpoint(ctx, bare, true)
}

func (a *archive) readCloudCheckpoint(ctx context.Context, id model.ID, direct bool) (cloudCursor, error) {
	if a == nil || a.db == nil || a.aead == nil {
		return cloudCursor{}, errors.New("invalid archive")
	}
	groupID := model.ID(id.StripGroupPrefix())
	if !validID(groupID) {
		return cloudCursor{}, errors.New("invalid checkpoint group")
	}
	if err := ctx.Err(); err != nil {
		return cloudCursor{}, err
	}
	if direct {
		groupID = "u" + groupID
	}
	key := a.checkpointKey(groupID)
	var enc []byte
	err := a.db.QueryRowContext(ctx, "SELECT v FROM preferences WHERE k=?", key).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return cloudCursor{mid: "0"}, nil
	}
	if err != nil {
		return cloudCursor{}, err
	}
	raw, err := a.aead.Open(nil, nil, enc, []byte(key))
	if err != nil {
		return cloudCursor{}, err
	}
	defer clear(raw)
	if len(raw) < 2 || len(raw) > 129 || raw[0] > 1 || !validCheckpointMID(string(raw[1:])) {
		return cloudCursor{}, errors.New("invalid saved cursor")
	}
	return cloudCursor{mid: string(raw[1:]), old: raw[0] == 1}, nil
}

type syncTarget struct {
	id   model.ID
	name string
}

func groupSyncPicker() {
	if online == nil || online.archive == nil || groups == nil {
		return
	}
	d := newSheet("Chọn nhóm để đồng bộ", syncMenu)
	d.search, d.hint, d.ok = true, "Tìm theo tên nhóm", "Đồng bộ"
	picked := map[model.ID]bool{}
	var targets []syncTarget
	rowTarget := map[int]model.ID{}
	targetRow := map[model.ID]int{}
	d.add("ic_checkbox_circle_normal", "Chọn tất cả nhóm đang hiển thị", "Bấm lại để bỏ chọn", func() {
		filtered := slices.Clone(d.filtered())
		toggle := false
		for _, j := range filtered {
			if id, ok := rowTarget[j]; ok && !picked[id] {
				toggle = true
				break
			}
		}
		for _, j := range filtered {
			id, ok := rowTarget[j]
			if !ok {
				continue
			}
			if toggle {
				picked[id] = true
				d.rows[j].detail = "Đã chọn"
			} else {
				delete(picked, id)
				d.rows[j].detail = ""
			}
		}
		d.ok = fmt.Sprintf("Đồng bộ (%d)", len(picked))
		d.status = ""
	})
	d.keepFirst = true
	if online.c != nil {
		d.add("zCloud_24_Line", "Kiểm tra nhóm có tin ngoại tuyến", "Chọn các nhóm có tin mới từ máy chủ", func() {
			d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
				ids, err := fetchGroupOfflineCM(ctx, c, nil, "0", "0")
				if err != nil {
					return nil, err
				}
				return func() {
					matched := 0
					for _, id := range ids {
						if rowIdx, ok := targetRow[id]; ok {
							picked[id] = true
							d.rows[rowIdx].detail = "Đã chọn · Có tin ngoại tuyến"
							matched++
						}
					}
					d.ok = fmt.Sprintf("Đồng bộ (%d)", len(picked))
					if matched == 0 {
						d.status = "Không có nhóm nào có tin ngoại tuyến"
					} else {
						d.status = fmt.Sprintf("Đã chọn %d nhóm có tin ngoại tuyến", matched)
					}
				}, nil
			})
		})
	}
	for _, j := range groups.order {
		if j < 0 || j >= len(groups.rows) {
			continue
		}
		r := groups.rows[j]
		gid := model.ID(r.ID.StripGroupPrefix())
		if hiddenChat(r.ID) || r.Direct || r.Left || !validID(gid) {
			continue
		}
		name := r.Name
		if j < len(people) && people[j].name != "" {
			name = people[j].name
		}
		if name == "" {
			name = "Nhóm " + gid.String()
		}
		target := syncTarget{gid, name}
		targets = append(targets, target)
		idx := len(d.rows)
		rowTarget[idx] = target.id
		targetRow[target.id] = idx
		d.add("icon-outline-member", target.name, "", func() {
			if picked[target.id] {
				delete(picked, target.id)
				d.rows[idx].detail = ""
			} else {
				picked[target.id] = true
				d.rows[idx].detail = "Đã chọn"
			}
			d.ok = fmt.Sprintf("Đồng bộ (%d)", len(picked))
			d.status = ""
		})
	}
	d.accept = func(string) {
		var list []syncTarget
		for _, r := range targets {
			if picked[r.id] {
				list = append(list, r)
			}
		}
		if len(list) == 0 {
			d.status = "Chọn ít nhất một nhóm"
			return
		}
		chooseSyncMode(list)
	}
}

// Process one group at a time so synchronizing a long selection cannot
// fan out into hundreds of network calls or wake every group at once.
func syncSelection(ctx context.Context, a *archive, list []syncTarget, fetch cloudFetch, report func(string)) (done, remaining, checked int, err error) {
	if a == nil || fetch == nil {
		return 0, 0, 0, errors.New("invalid sync parameters")
	}
	emit := func(s string) {
		if report != nil {
			report(s)
		}
	}
	for j, v := range list {
		if e := ctx.Err(); e != nil {
			return done, remaining, checked, e
		}
		id := model.ID(v.id.StripGroupPrefix())
		if !validID(id) {
			return done, remaining, checked, errors.New("invalid group id")
		}
		from, e := a.resumeCloud(ctx, id)
		if e != nil {
			return done, remaining, checked, e
		}
		emit(fmt.Sprintf("%d/%d · %s", j+1, len(list), v.name))
		cur, n, e := syncCloud(ctx, a, id, from, fetch, func(page, n int) {
			emit(fmt.Sprintf("Nhóm %d/%d · Trang %d · %d tin", j+1, len(list), page, checked+n))
		})
		checked += n
		if e != nil {
			return done, remaining, checked, e
		}
		if cur.mid != "" && cur == from {
			return done, remaining, checked, errors.New("stalled cloud cursor")
		}
		if cur.mid != "" {
			remaining++
		}
		done++
	}
	return
}
func cloudGroups(list []syncTarget) {
	if online == nil || online.archive == nil || len(list) == 0 {
		return
	}
	d := newSheet("Đồng bộ các nhóm", syncMenu)
	a := online.archive
	progress := make(chan string, 1)
	d.progress = progress
	d.add("icon-outline-sync", "Đang đọc lịch sử", "Đóng để dừng. Từng trang đã tải sẽ được giữ lại.", nil)
	d.asyncFor(false, 15*time.Minute, func(ctx context.Context, c *zalo.Client) (func(), error) {
		done, more, n, err := syncSelection(ctx, a, list, cloudReader(c), func(s string) {
			select {
			case progress <- s:
			default:
			}
		})
		return func() {
			d.progress = nil
			d.rows = nil
			d.add("icon-outline-sync", fmt.Sprintf("Đã xử lý %d/%d nhóm", done, len(list)), fmt.Sprintf("Đã kiểm tra %d tin nhắn, tự bỏ qua bản trùng", n), nil)
			if err != nil {
				d.status = "Đồng bộ bị gián đoạn"
				if done >= 0 && done < len(list) {
					d.add("icon-outline-sync", "Thử lại từ nhóm bị gián đoạn", strings.TrimSpace(list[done].name), func() { cloudGroups(list[done:]) })
				}
			}
			if more > 0 {
				d.add("zCloud_24_Line", fmt.Sprintf("%d nhóm còn tin cũ hơn", more), "Chọn nhóm để tải tiếp từ trang đã lưu", groupSyncPicker)
			}
			if groups != nil && selected >= 0 && selected < len(groups.rows) {
				sel := groups.rows[selected].ID.StripGroupPrefix()
				for _, v := range list {
					if v.id.StripGroupPrefix() == sel {
						online.schedule(groups.rows[selected].ID)
						break
					}
				}
			}
		}, nil
	})
}

// fetchGroupOfflineCM queries ConvService.GetGroupOfflineCM (CORE-0162, /api/conv/cm/grOfl)
// to discover group threads that accumulated cloud messages while offline.
func fetchGroupOfflineCM(ctx context.Context, c *zalo.Client, queueInfo any, lastMsgID, lastActID string) ([]model.ID, error) {
	if c == nil || c.Conv == nil {
		return nil, errors.New("conv service unavailable")
	}
	if queueInfo == nil {
		queueInfo = map[string]any{}
	}
	if lastMsgID == "" {
		lastMsgID = "0"
	}
	if lastActID == "" {
		lastActID = "0"
	}
	raw, err := c.Conv.GetGroupOfflineCM(ctx, map[string]any{
		"queueInfo": queueInfo,
		"lastMsgId": lastMsgID,
		"lastActId": lastActID,
	})
	if err != nil {
		return nil, err
	}
	return parseGroupOfflineCM(raw)
}

func parseGroupOfflineCM(raw json.RawMessage) ([]model.ID, error) {
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, nil
	}
	seen := make(map[model.ID]struct{})
	var out []model.ID
	add := func(id model.ID) {
		norm := model.ID(id.StripGroupPrefix())
		if !validID(norm) {
			return
		}
		if _, dup := seen[norm]; dup {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	var directList []model.ID
	if json.Unmarshal(data, &directList) == nil {
		for _, id := range directList {
			add(id)
		}
		return out, nil
	}
	var env struct {
		Grids    []model.ID `json:"grids"`
		GroupIDs []model.ID `json:"groupIds"`
		Groups   []struct {
			GroupID model.ID `json:"groupId"`
			ID      model.ID `json:"id"`
		} `json:"groups"`
		Convs []struct {
			GroupID model.ID `json:"groupId"`
			ConvID  model.ID `json:"convId"`
			ID      model.ID `json:"id"`
		} `json:"convs"`
		List []model.ID `json:"list"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, errors.New("invalid offline group response")
	}
	for _, id := range env.Grids {
		add(id)
	}
	for _, id := range env.GroupIDs {
		add(id)
	}
	for _, id := range env.List {
		add(id)
	}
	for _, g := range env.Groups {
		if g.GroupID != "" {
			add(g.GroupID)
		} else {
			add(g.ID)
		}
	}
	for _, cv := range env.Convs {
		if cv.GroupID != "" {
			add(cv.GroupID)
		} else if cv.ConvID != "" {
			add(cv.ConvID)
		} else {
			add(cv.ID)
		}
	}
	return out, nil
}
