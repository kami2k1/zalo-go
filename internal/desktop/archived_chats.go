package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

type chatFolders struct {
	Version int64
	Other   map[model.ID]bool
}

func readFolders(ctx context.Context, c *zalo.Client) (chatFolders, error) {
	raw, err := c.Conv.ListArchived(ctx, 0)
	if err != nil {
		return chatFolders{}, err
	}
	var data struct {
		Version model.ID
		Items   []object
	}
	if json.Unmarshal(decodeObject(raw), &data) != nil || data.Items == nil {
		return chatFolders{}, errors.New("missing conversation list")
	}
	v, err := strconv.ParseInt(data.Version.String(), 10, 64)
	if err != nil || v < 0 {
		return chatFolders{}, errors.New("invalid conversation version")
	}
	f := chatFolders{Version: v, Other: make(map[model.ID]bool, len(data.Items))}
	for _, row := range data.Items {
		id := model.ID(field(row, "id"))
		if !validID(id) {
			continue
		}
		switch field(row, "type") {
		case "0":
			id = "u" + id
		case "1":
		default:
			continue
		}
		f.Other[id] = true
	}
	return f, nil
}

func (n *network) refreshFolders() {
	if n.folders != nil || n.c == nil {
		return
	}
	done := make(chan chatFolders, 1)
	n.folders = done
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(n.ctx, 15*time.Second)
		defer cancel()
		f, _ := readFolders(ctx, n.c)
		done <- f
	})
}

func (n *network) pollFolders() bool {
	select {
	case f := <-n.folders:
		n.folders = nil
		if f.Other != nil && f.Version >= personal().Folders.Version {
			applyFolders(f)
			return true
		}
	default:
	}
	return false
}

func applyFolders(f chatFolders) {
	o := personal()
	if f.Version == o.Folders.Version && maps.Equal(f.Other, o.Folders.Other) {
		return
	}
	// Moving an existing chat must not make old messages look new on
	// the destination tab. An initial folder snapshot is not a move.
	if o.Folders.Other != nil {
		for i := range groups.rows {
			r := &groups.rows[i]
			if other := f.Other[r.ID]; other != o.Folders.Other[r.ID] {
				o.TabSeen[tabIndex(other)].merge(rowTabMark(r))
			}
		}
	}
	o.Folders = f
	o.save()
	groups.filter()
	offset = 0
}

func (g *groupView) otherChat(id model.ID) bool {
	return g.personal != nil && g.personal.Folders.Other[id]
}
func (g *groupView) folderFilter() bool {
	return settingsUI.prefs.PriorityOtherSplit && !contactsOnly && query == ""
}

func switchFolder(other bool) {
	dismissSheet()
	filter = false
	visitChatTabs(groups.other, other)
	groups.other = other
	groups.label, query, focus = "", "", ""
	unread, contactsOnly, offset = false, false, 0
	groups.filter()
}

func folderLabel() string {
	if groups.other {
		return "Ưu tiên"
	}
	n := 0
	for _, r := range groups.rows {
		if !r.Left && groups.otherChat(r.ID) && r.Unread != 0 {
			n++
		}
	}
	if n > 0 {
		return fmt.Sprintf("Khác %d", n)
	}
	return "Khác"
}

func moveChat(i int, other bool) {
	r := groups.rows[i]
	label := "Chuyển sang Ưu tiên"
	if other {
		label = "Chuyển sang Khác"
	}
	if local != nil {
		f := personal().Folders
		f.Other = maps.Clone(f.Other)
		if f.Other == nil {
			f.Other = map[model.ID]bool{}
		}
		if other {
			f.Other[r.ID] = true
		} else {
			delete(f.Other, r.ID)
		}
		f.Version++
		applyFolders(f)
		return
	}
	if online == nil {
		return
	}
	name := people[i].name
	id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
	if !validID(id) {
		notice("Không xác định được hội thoại")
		return
	}
	confirm(label, name, func() {
		d := newSheet(label, nil)
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			f, err := readFolders(ctx, c)
			if err != nil {
				return nil, err
			}
			if f.Other[r.ID] != other {
				_, err = c.Conv.UpdateArchived(ctx, boolInt(!other), []map[string]any{{"id": id, "type": boolInt(!r.Direct)}}, f.Version)
				if err != nil {
					return nil, err
				}
				f, err = readFolders(ctx, c)
				if err != nil {
					return nil, err
				}
			}
			return func() {
				online.folders = nil
				applyFolders(f)
				dismissSheet()
				if f.Other[r.ID] != other {
					notice("Danh sách đã thay đổi. Vui lòng thử lại.")
					return
				}
				notice("Đã chuyển hội thoại")
			}, nil
		})
	})
}
