package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Exact Zalo PC MSGTYPE_FORWARD_* wire codes (compact-app-pc.pretty.js:72742-72752).
const (
	forwardTypeFile     = 1
	forwardTypePhoto    = 2
	forwardTypeVoice    = 3
	forwardTypeGIF      = 4
	forwardTypeVideo    = 5
	forwardTypeContact  = 6
	forwardTypeLocation = 7
	forwardTypeText     = 8
	forwardTypeSticker  = 9
	forwardTypeLink     = 10
)

const blockSharingBlockedNotice = "Trò chuyện này đã bật Chặn chia sẻ"

type selectionBtnHit struct {
	r   rect
	btn selectionButton
}

// Keep a snapshot per selected message, keyed by the global message ID.
// A new message can reorder the timeline while this toolbar is open.
type messageSelection struct {
	thread        model.ID
	items         map[string]inbox.Message
	lastAnchorID  string
	dragSelecting bool
	dragTargetVal bool
	btnHits       []selectionBtnHit
	cancelRect    rect
	barRect       rect
}

func (g *groupView) picking() bool {
	return g != nil && g.selection != nil && selected >= 0 && selected < len(g.rows) && g.selection.thread == g.rows[selected].ID
}

func (g *groupView) isSelected(mid string) bool {
	if !g.picking() || mid == "" {
		return false
	}
	_, ok := g.selection.items[mid]
	return ok
}

func pickMessage(m inbox.Message) {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	if !canSelectMessage(m, time.Now().UnixMilli()) {
		return
	}
	if !groups.picking() {
		groups.selection = &messageSelection{thread: groups.rows[selected].ID, items: map[string]inbox.Message{}}
		focus = ""
		searchInChat = false
		if online != nil {
			online.cancelSearch()
		}
	}
	s := groups.selection
	if _, ok := s.items[m.ID]; ok {
		delete(s.items, m.ID)
	} else {
		s.items[m.ID] = m
		s.lastAnchorID = m.ID
	}
	if len(s.items) == 0 {
		groups.selection = nil
	}
}

func (s *messageSelection) addVisible() {
	if s == nil || groups == nil {
		return
	}
	topEdge := top
	if len(groups.board) > 0 {
		topEdge += 58
	}
	now := time.Now().UnixMilli()
	for _, h := range hits {
		m := h.m
		if h.y+h.h > topEdge && h.y < H-composerHeight() && canSelectMessage(m, now) {
			s.items[m.ID] = m
		}
	}
}

func (s *messageSelection) ordered() []inbox.Message {
	if !groups.picking() || s != groups.selection {
		return nil
	}
	out := make([]inbox.Message, 0, len(s.items))
	for _, v := range s.items {
		out = append(out, v)
	}
	if groups.store != nil && selected >= 0 && selected < len(groups.rows) {
		groups.store.ApplyChanges(selected, out)
	}
	now := time.Now().UnixMilli()
	out = slices.DeleteFunc(out, func(m inbox.Message) bool {
		if m.Recalled || isMessageExpired(m, now) {
			delete(s.items, m.ID)
			return true
		}
		return false
	})
	slices.SortFunc(out, func(a, b inbox.Message) int {
		if diff := cmp.Compare(a.At, b.At); diff != 0 {
			return diff
		}
		if diff := cmp.Compare(len(a.ID), len(b.ID)); diff != 0 {
			return diff
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(out) == 0 {
		groups.selection = nil
		notice("Tin nhắn không còn khả dụng")
	}
	return out
}

func formatSelectionCopyText(items []inbox.Message) string {
	var text strings.Builder
	for j, m := range items {
		if j != 0 {
			text.WriteByte('\n')
		}
		if m.Sender != "" {
			text.WriteString(m.Sender)
			text.WriteString(": ")
		}
		body := m.Text
		if body == "" {
			c := m.Card()
			switch {
			case c.URL != "":
				body = c.URL
			case c.Title != "":
				body = c.Title
			case c.FileName != "":
				body = c.FileName
			}
		}
		text.WriteString(body)
	}
	return text.String()
}

func (s *messageSelection) copy() {
	if blockSharingActive(s.thread) {
		notice(blockSharingBlockedNotice)
		return
	}
	items := s.ordered()
	if len(items) == 0 {
		return
	}
	if copyText(formatSelectionCopyText(items)) {
		groups.selection = nil
	}
}

func (s *messageSelection) keep() {
	if blockSharingActive(s.thread) {
		notice(blockSharingBlockedNotice)
		return
	}
	items := s.ordered()
	if len(items) == 0 {
		return
	}
	o := personal()
	if len(items)+len(o.Items) > 500 {
		notice("Không còn đủ chỗ cho các tin đã chọn")
		return
	}
	batch := make([]personalItem, 0, len(items))
	for i := len(items) - 1; i >= 0; i-- {
		m := items[i]
		if m.Transient || (!m.Plain && m.Extra != "") || len(m.Text) > 16384 {
			notice("Chỉ lưu được tin văn bản thông thường")
			return
		}
		batch = append(batch, itemFor("saved", m.Text))
	}
	o.Items = append(batch, o.Items...)
	if o.save() {
		groups.selection = nil
		notice(fmt.Sprintf("Đã lưu %d tin nhắn", len(batch)))
	}
}

func buildForwardPayload(m inbox.Message) (msgType int, msgInfo string, echo model.Message, err error) {
	now := time.Now().UnixMilli()
	if !canForwardMessage(m, false, now) {
		return 0, "", model.Message{}, errors.New("message cannot be forwarded")
	}
	kind := messageKind(m)
	c := m.Card()
	encode := func(obj map[string]any) (string, error) {
		b, e := json.Marshal(obj)
		return string(b), e
	}
	switch kind {
	case model.MsgTypeText:
		info, e := encode(map[string]any{"message": m.Text})
		return forwardTypeText, info, model.Message{
			MsgType: model.MsgTypeText,
			Content: m.Text,
		}, e

	case model.MsgTypePhoto:
		ori := c.HDURL
		if ori == "" {
			ori = c.URL
		}
		if ori == "" {
			ori = c.Thumbnail
		}
		thumb := c.Thumbnail
		if thumb == "" {
			thumb = ori
		}
		capText := messageCaption(m)
		payload := map[string]any{
			"url":      ori,
			"oriUrl":   ori,
			"thumbUrl": thumb,
			"title":    capText,
		}
		if c.Width > 0 {
			payload["width"] = c.Width
		}
		if c.Height > 0 {
			payload["height"] = c.Height
		}
		info, e := encode(payload)
		return forwardTypePhoto, info, model.Message{
			MsgType: model.MsgTypePhoto,
			Content: m.Text,
			Attachment: &model.Attachment{
				Title:       capText,
				Description: capText,
				Href:        ori,
				Thumb:       thumb,
			},
		}, e

	case model.MsgTypeVideo:
		capText := messageCaption(m)
		payload := map[string]any{
			"videoUrl": c.URL,
			"thumbUrl": c.Thumbnail,
			"title":    capText,
		}
		if c.DurationMS > 0 {
			payload["duration"] = c.DurationMS
		}
		if c.Width > 0 {
			payload["width"] = c.Width
		}
		if c.Height > 0 {
			payload["height"] = c.Height
		}
		if c.Size > 0 {
			payload["fileSize"] = c.Size
		}
		info, e := encode(payload)
		return forwardTypeVideo, info, model.Message{
			MsgType: model.MsgTypeVideo,
			Content: m.Text,
			Attachment: &model.Attachment{
				Title:       capText,
				Description: capText,
				Href:        c.URL,
				Thumb:       c.Thumbnail,
			},
		}, e

	case model.MsgTypeFile:
		name := c.FileName
		if name == "" {
			name = c.Title
		}
		payload := map[string]any{
			"url":      c.URL,
			"fileName": name,
		}
		if c.Size > 0 {
			payload["fileSize"] = c.Size
		}
		if c.Checksum != "" {
			payload["checksum"] = c.Checksum
		}
		info, e := encode(payload)
		return forwardTypeFile, info, model.Message{
			MsgType: model.MsgTypeFile,
			Content: m.Text,
			Attachment: &model.Attachment{
				Title: name,
				Href:  c.URL,
			},
		}, e

	case model.MsgTypeVoice:
		voiceURL := c.URL
		dur := c.DurationMS
		size := c.Size
		if c.Voice != nil {
			if voiceURL == "" {
				voiceURL = c.Voice.URL
			}
			if dur == 0 {
				dur = c.Voice.DurationMS
			}
			if size == 0 {
				size = c.Voice.Size
			}
		}
		payload := map[string]any{
			"voiceUrl": voiceURL,
		}
		if dur > 0 {
			payload["duration"] = dur
		}
		if size > 0 {
			payload["size"] = size
		}
		info, e := encode(payload)
		return forwardTypeVoice, info, model.Message{
			MsgType: model.MsgTypeVoice,
			Content: m.Text,
			Attachment: &model.Attachment{
				Href: voiceURL,
			},
		}, e

	case model.MsgTypeGIF:
		href := c.AnimURL
		if href == "" {
			href = c.URL
		}
		if href == "" {
			href = c.Thumbnail
		}
		thumb := c.Thumbnail
		if thumb == "" {
			thumb = href
		}
		payload := map[string]any{
			"href":     href,
			"url":      href,
			"thumbUrl": thumb,
		}
		if c.Width > 0 {
			payload["width"] = c.Width
		}
		if c.Height > 0 {
			payload["height"] = c.Height
		}
		info, e := encode(payload)
		return forwardTypeGIF, info, model.Message{
			MsgType: model.MsgTypeGIF,
			Content: m.Text,
			Attachment: &model.Attachment{
				Href:  href,
				Thumb: thumb,
			},
		}, e

	case model.MsgTypeSticker:
		payload := map[string]any{}
		if c.Sticker != nil {
			if c.Sticker.StickerID != "" {
				if n, err := strconv.ParseInt(c.Sticker.StickerID.String(), 10, 64); err == nil {
					payload["emoId"] = n
				} else {
					payload["emoId"] = c.Sticker.StickerID.String()
				}
			}
			if c.Sticker.CateID != "" {
				if n, err := strconv.ParseInt(c.Sticker.CateID.String(), 10, 64); err == nil {
					payload["cateId"] = n
				} else {
					payload["cateId"] = c.Sticker.CateID.String()
				}
			}
			if c.Sticker.Type > 0 {
				payload["type"] = c.Sticker.Type
			}
		}
		if _, has := payload["emoId"]; !has {
			var raw map[string]any
			if len(c.RawPayload) > 0 && json.Unmarshal(c.RawPayload, &raw) == nil {
				for _, k := range []string{"id", "stickerId", "emoId"} {
					if v, ok := raw[k]; ok {
						payload["emoId"] = v
						break
					}
				}
				for _, k := range []string{"catId", "cateId"} {
					if v, ok := raw[k]; ok {
						payload["cateId"] = v
						break
					}
				}
				if v, ok := raw["type"]; ok {
					payload["type"] = v
				}
			}
		}
		if _, has := payload["emoId"]; !has {
			payload["emoId"] = 0
		}
		info, e := encode(payload)
		return forwardTypeSticker, info, model.Message{
			MsgType:    model.MsgTypeSticker,
			Content:    m.Text,
			RawContent: slices.Clone(c.RawPayload),
		}, e

	case model.MsgTypeLink:
		href := c.URL
		if href == "" {
			if links := messageLinks(m); len(links) > 0 {
				href = links[0]
			}
		}
		title := c.Title
		if title == "" {
			title = href
		}
		payload := map[string]any{
			"link":      href,
			"linkTitle": title,
			"linkDesc":  c.Description,
			"linkThumb": c.Thumbnail,
			"message":   m.Text,
		}
		info, e := encode(payload)
		return forwardTypeLink, info, model.Message{
			MsgType: model.MsgTypeLink,
			Content: m.Text,
			Link: &model.LinkCard{
				URL:         href,
				Title:       title,
				Description: c.Description,
				ThumbURL:    c.Thumbnail,
			},
		}, e

	case model.MsgTypeContact:
		uid := c.ContactID
		name := c.Title
		avatar := c.Thumbnail
		phone := contactCardPhone(m)
		if c.Contact != nil {
			if uid == "" {
				uid = c.Contact.UID
			}
			if name == "" {
				name = c.Contact.Name
			}
			if avatar == "" {
				avatar = c.Contact.Avatar
			}
		}
		payload := map[string]any{
			"contactUid": uid.String(),
			"name":       name,
		}
		if phone != "" {
			payload["phone"] = phone
		}
		if avatar != "" {
			payload["avatar"] = avatar
		}
		info, e := encode(payload)
		return forwardTypeContact, info, model.Message{
			MsgType:    model.MsgTypeContact,
			Content:    m.Text,
			RawContent: slices.Clone(c.RawPayload),
		}, e

	case model.MsgTypeLocation:
		addr := c.Address
		if addr == "" {
			addr = c.Title
		}
		payload := map[string]any{
			"lat":     c.Latitude,
			"lon":     c.Longitude,
			"name":    c.Title,
			"address": addr,
		}
		info, e := encode(payload)
		return forwardTypeLocation, info, model.Message{
			MsgType:    model.MsgTypeLocation,
			Content:    m.Text,
			RawContent: slices.Clone(c.RawPayload),
		}, e
	}
	return 0, "", model.Message{}, errors.New("unsupported forward type")
}

func buildForwardOperation(target inbox.Row, m inbox.Message) (operation, model.Message, error) {
	msgType, msgInfo, echo, err := buildForwardPayload(m)
	if err != nil {
		return operation{}, model.Message{}, err
	}
	op := operation{
		action: "forward",
		id:     target.ID,
		direct: target.Direct,
		text:   m.Text,
	}
	if msgType == forwardTypeText {
		// Single-target plain text keeps SendText semantics (preserving styles
		// without copying mention IDs across conversations).
		op.styles = m.Details().Styles
		return op, echo, nil
	}
	op.forwardMsgType = msgType
	op.forwardMsgInfo = msgInfo
	return op, echo, nil
}

func buildMultiTargetForwardOp(targets []inbox.Row, m inbox.Message) (operation, error) {
	if len(targets) == 0 {
		return operation{}, errors.New("no forward targets")
	}
	msgType, msgInfo, _, err := buildForwardPayload(m)
	if err != nil {
		return operation{}, err
	}
	direct := targets[0].Direct
	ids := make([]model.ID, 0, len(targets))
	for _, t := range targets {
		if t.Direct != direct {
			return operation{}, errors.New("mixed direct and group targets")
		}
		if t.Left || t.ID == "" {
			continue
		}
		ids = append(ids, t.ID)
	}
	if len(ids) == 0 {
		return operation{}, errors.New("no valid forward targets")
	}
	return operation{
		action:         "forward",
		id:             ids[0],
		direct:         direct,
		text:           m.Text,
		forwardMsgType: msgType,
		forwardMsgInfo: msgInfo,
		forwardTargets: ids,
	}, nil
}

func (s *messageSelection) forward() {
	if blockSharingActive(s.thread) {
		notice(blockSharingBlockedNotice)
		return
	}
	list := s.ordered()
	if len(list) == 0 {
		return
	}
	now := time.Now().UnixMilli()
	for _, m := range list {
		if !canForwardMessage(m, false, now) {
			notice("Có tin nhắn không thể chuyển tiếp")
			return
		}
	}
	s.openForwardPicker(list, false, nil)
}

func (s *messageSelection) openForwardPicker(list []inbox.Message, multi bool, picked map[int]bool) {
	if picked == nil {
		picked = map[int]bool{}
	}
	var back func()
	if multi {
		back = func() { s.openForwardPicker(list, false, nil) }
	}
	d := newSheet("Chuyển tiếp tin nhắn", back)
	d.hint, d.search = "Tìm người hoặc nhóm", true
	if online != nil {
		if multi {
			d.add("Share_24_Line", fmt.Sprintf("Gửi tới %d hội thoại đã chọn", len(picked)), fmt.Sprintf("Tổng cộng %d tin", len(list)), func() {
				if len(picked) == 0 {
					notice("Chọn ít nhất một hội thoại")
					return
				}
				var slots []int
				for _, idx := range groups.order {
					if picked[idx] && idx < len(groups.rows) && !groups.rows[idx].Left && !hiddenChat(groups.rows[idx].ID) {
						slots = append(slots, idx)
					}
				}
				if len(slots) == 0 {
					return
				}
				confirm("Chuyển tiếp tin nhắn", fmt.Sprintf("Chuyển tiếp %d tin tới %d hội thoại?", len(list), len(slots)), func() {
					if d != sheet {
						return
					}
					dismissSheet()
					s.performMultiTargetForward(slots, list)
				})
			})
		} else {
			d.add("Multicheck_24_Line", "Chọn nhiều người nhận", "Chuyển tiếp đồng thời tới nhiều hội thoại", func() {
				s.openForwardPicker(list, true, map[int]bool{})
			})
		}
	}
	for _, i := range groups.order {
		slot := i
		target := groups.rows[slot]
		if hiddenChat(target.ID) || target.Left || target.ID == s.thread {
			continue
		}
		name := people[slot].name
		if multi {
			icon := "icn-todo-list-checkbox-empty"
			if picked[slot] {
				icon = "icn-todo-list-checkbox-checked"
			}
			d.add(icon, name, "", func() {
				if picked[slot] {
					delete(picked, slot)
				} else {
					picked[slot] = true
				}
				scroll := d.scroll
				s.openForwardPicker(list, true, picked)
				if sheet != nil {
					sheet.scroll = scroll
				}
			})
			continue
		}
		d.add("Share_24_Line", name, "", func() {
			confirm("Chuyển tiếp tin nhắn", fmt.Sprintf("Gửi riêng từng tin theo thứ tự thời gian tới %s? Tổng cộng %d tin.", name, len(list)), func() {
				if slot >= len(groups.rows) || groups.rows[slot].ID != target.ID || groups.rows[slot].Left || d != sheet {
					return
				}
				dismissSheet()
				s.performBatch("forward", slot, list)
			})
		})
	}
}

func (s *messageSelection) performMultiTargetForward(slots []int, list []inbox.Message) {
	if online == nil || !groups.picking() || groups.selection != s || len(slots) == 0 {
		return
	}
	if blockSharingActive(s.thread) {
		notice(blockSharingBlockedNotice)
		return
	}
	if len(slots) == 1 {
		s.performBatch("forward", slots[0], list)
		return
	}
	latest := s.ordered()
	if len(latest) != len(list) {
		notice("Danh sách tin đã thay đổi. Hãy chọn lại.")
		return
	}
	var directRows, groupRows []inbox.Row
	for _, slot := range slots {
		if slot < 0 || slot >= len(groups.rows) || groups.rows[slot].Left {
			continue
		}
		r := groups.rows[slot]
		if r.Direct {
			directRows = append(directRows, r)
		} else {
			groupRows = append(groupRows, r)
		}
	}
	if len(directRows)+len(groupRows) == 0 {
		return
	}
	d := newSheet("Chuyển tiếp tin nhắn", nil)
	d.add("icon-outline-sync", "Đang chuyển tiếp…", fmt.Sprintf("%d tin tới %d hội thoại", len(latest), len(directRows)+len(groupRows)), nil)
	d.ok = "Dừng"
	progress := make(chan string, 1)
	d.progress = progress
	ctx, stop := context.WithCancel(online.ctx)
	d.interrupt = stop
	n := online
	srcID := s.thread
	d.asyncFor(true, 5*time.Minute, func(job context.Context, c *zalo.Client) (func(), error) {
		defer stop()
		stopTimeout := context.AfterFunc(job, stop)
		defer stopTimeout()
		completed := 0
		for i, m := range latest {
			if ctx.Err() != nil || blockSharingActive(srcID) {
				break
			}
			okItem := true
			for _, bucket := range [][]inbox.Row{directRows, groupRows} {
				if len(bucket) == 0 {
					continue
				}
				op, err := buildMultiTargetForwardOp(bucket, m)
				if err != nil {
					okItem = false
					break
				}
				req, cancel := context.WithTimeout(ctx, 20*time.Second)
				_, err = perform(req, c, &op)
				cancel()
				if err != nil {
					okItem = false
					break
				}
			}
			if !okItem {
				break
			}
			completed++
			select {
			case progress <- fmt.Sprintf("Đã chuyển tiếp %d/%d tin", i+1, len(latest)):
			default:
			}
		}
		return func() {
			d.progress = nil
			if online != n {
				dismissSheet()
				return
			}
			for _, m := range latest[:completed] {
				delete(s.items, m.ID)
			}
			if len(s.items) == 0 && groups != nil && groups.selection == s {
				groups.selection = nil
			}
			if completed == len(latest) {
				dismissSheet()
				notice(fmt.Sprintf("Đã chuyển tiếp %d tin nhắn", completed))
			} else {
				d.add("Info_24_Line", fmt.Sprintf("Đã chuyển tiếp %d/%d tin", completed, len(latest)), "Các tin còn lại vẫn được chọn.", nil)
			}
		}, nil
	})
}

func (s *messageSelection) remove() {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	list := s.ordered()
	if len(list) == 0 {
		return
	}
	for _, m := range list {
		if !canDeleteForMe(m) {
			notice("Có tin chưa đủ thông tin để xóa")
			return
		}
	}
	dst := selected
	targetName := groups.rows[dst].Name
	if dst < len(people) && people[dst].name != "" {
		targetName = people[dst].name
	}
	confirm("Xóa chỉ ở phía tôi", fmt.Sprintf("Xóa %d tin nhắn khỏi cuộc trò chuyện với %s ở phía bạn?", len(list), targetName), func() {
		s.performBatch("delete", dst, list)
	})
}

func (s *messageSelection) recall() {
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	list := s.ordered()
	if len(list) == 0 {
		return
	}
	row := groups.rows[selected]
	now := time.Now().UnixMilli()
	for _, m := range list {
		if !canRecallMessage(m, row, now) {
			notice("Chỉ chọn tin thông thường do bạn gửi trong 24 giờ để thu hồi")
			return
		}
	}
	dst := selected
	targetName := row.Name
	if dst < len(people) && people[dst].name != "" {
		targetName = people[dst].name
	}
	confirm("Thu hồi tin nhắn", fmt.Sprintf("Thu hồi %d tin bạn đã gửi với tất cả mọi người trong %s?", len(list), targetName), func() {
		s.performBatch("undo", dst, list)
	})
}

func isFatalBatchError(err error) bool {
	return errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, zalo.ErrSessionExpired) ||
		errors.Is(err, zalo.ErrNotAuthenticated) ||
		errors.Is(err, zalo.ErrRateLimited)
}

func executeBatchMessages(
	ctx context.Context,
	c *zalo.Client,
	store *inbox.Store,
	cache *archive,
	src int,
	srcRow, target inbox.Row,
	action string,
	latest []inbox.Message,
	onProgress func(done, total int),
) (completed int, lastErr error) {
	remove := action == "delete" || action == "undo"
	now := time.Now().UnixMilli()
	if action == "forward" && blockSharingActive(srcRow.ID) {
		return 0, errors.New(blockSharingBlockedNotice)
	}

	// Attempt atomic MultiUndo (CORE-0364 / CORE-0410) when recalling multiple
	// own messages; on non-fatal error fall back to sequential Undo so partial
	// progress completes and remaining failed messages stay selected.
	if action == "undo" && len(latest) > 1 && ctx.Err() == nil {
		allValid := !(store != nil && store.Left(target.ID)) && !target.Left
		validated := make([]inbox.Message, 0, len(latest))
		for _, m := range latest {
			if !allValid {
				break
			}
			current := []inbox.Message{m}
			if store != nil {
				store.ApplyChanges(src, current)
			}
			if cache != nil && cache.redact(ctx, srcRow.ID, current) != nil {
				allValid = false
				break
			}
			cur := current[0]
			if cur.Recalled || isMessageExpired(cur, now) || !cur.Self || cur.Transient || (cur.At > 0 && now-cur.At > recallMaxAgeMS) {
				allValid = false
				break
			}
			validated = append(validated, cur)
		}
		if allValid && len(validated) == len(latest) {
			op := operation{action: "multiUndo", id: target.ID, direct: target.Direct, batch: validated}
			req, cancel := context.WithTimeout(ctx, 20*time.Second)
			_, err := perform(req, c, &op)
			cancel()
			if err == nil {
				if store != nil {
					for _, m := range validated {
						store.Recall(target.ID, model.ID(m.ID))
					}
				}
				if onProgress != nil {
					onProgress(len(validated), len(validated))
				}
				return len(validated), nil
			}
			if isFatalBatchError(err) {
				return 0, err
			}
			// Fall through to sequential recall for partial failure recovery.
		}
	}

	for i, m := range latest {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		if action == "forward" && blockSharingActive(srcRow.ID) {
			lastErr = errors.New(blockSharingBlockedNotice)
			break
		}
		current := []inbox.Message{m}
		if store != nil {
			store.ApplyChanges(src, current)
		}
		if cache != nil && cache.redact(ctx, srcRow.ID, current) != nil {
			lastErr = errors.New("cache redact failed")
			break
		}
		cur := current[0]
		now = time.Now().UnixMilli()
		if cur.Recalled || isMessageExpired(cur, now) {
			lastErr = errors.New("message no longer available")
			break
		}

		var op operation
		var echoMsg model.Message
		if remove {
			if action == "undo" && (!cur.Self || cur.Transient || (cur.At > 0 && now-cur.At > recallMaxAgeMS) || target.Left || (store != nil && store.Left(target.ID))) {
				lastErr = errors.New("message cannot be recalled")
				break
			}
			op = operation{id: target.ID, direct: target.Direct, action: action, m: cur}
		} else {
			if !target.Direct && (target.Left || (store != nil && store.Left(target.ID))) {
				lastErr = errors.New("left target group")
				break
			}
			var err error
			op, echoMsg, err = buildForwardOperation(target, cur)
			if err != nil {
				lastErr = err
				break
			}
		}

		req, cancel := context.WithTimeout(ctx, 20*time.Second)
		id, err := perform(req, c, &op)
		cancel()
		if err != nil {
			lastErr = err
			break
		}
		if remove {
			if store != nil {
				store.Recall(target.ID, model.ID(cur.ID))
			}
		} else if id != "" && store != nil {
			echoMsg.MsgID = id
			echoMsg.CliMsgID = op.clientID
			echoMsg.TimestampMS = time.Now().UnixMilli()
			if c != nil {
				echoMsg.UIDFrom = c.SelfID()
			}
			echoMsg.SenderName = "Bạn"
			store.Echo(event.GroupMessage{GroupID: target.ID, IsSelf: true, Message: echoMsg})
		}
		completed++
		if onProgress != nil {
			onProgress(i+1, len(latest))
		}
	}
	return completed, lastErr
}

func (s *messageSelection) performBatch(action string, dst int, list []inbox.Message) {
	remove := action == "delete" || action == "undo"
	if !groups.picking() || groups.selection != s || dst < 0 || dst >= len(groups.rows) {
		return
	}
	if action == "forward" && blockSharingActive(s.thread) {
		notice(blockSharingBlockedNotice)
		return
	}
	latest := s.ordered()
	if len(latest) != len(list) {
		notice("Danh sách tin đã thay đổi. Hãy chọn lại.")
		return
	}
	now := time.Now().UnixMilli()
	for j := range latest {
		if latest[j].ID != list[j].ID {
			return
		}
		if action == "undo" && (!latest[j].Self || latest[j].Transient || (latest[j].At > 0 && now-latest[j].At > recallMaxAgeMS)) {
			return
		}
	}
	src := selected
	if src < 0 || src >= len(groups.rows) {
		return
	}
	srcRow := groups.rows[src]
	target := groups.rows[dst]
	if local != nil {
		if err := local.batchMessages(src, dst, latest, action); err != nil {
			notice("Không hoàn tất được thao tác")
			return
		}
		groups.selection = nil
		if remove {
			groups.resetScroll()
		}
		local.reload()
		notice(fmt.Sprintf("Đã xử lý %d tin nhắn", len(latest)))
		return
	}
	if online == nil || action != "delete" && target.Left || remove && src != dst {
		return
	}
	title := "Chuyển tiếp tin nhắn"
	if remove {
		title = "Xóa chỉ ở phía tôi"
		if action == "undo" {
			title = "Thu hồi tin nhắn"
		}
	}
	d := newSheet(title, nil)
	targetName := target.Name
	if dst < len(people) && people[dst].name != "" {
		targetName = people[dst].name
	}
	d.add("icon-outline-sync", "Đang xử lý…", targetName, nil)
	d.ok = "Dừng"
	progress := make(chan string, 1)
	d.progress = progress
	n := online
	store, cache := groups.store, online.archive
	ctx, stop := context.WithCancel(online.ctx)
	d.interrupt = stop
	d.asyncFor(true, 5*time.Minute, func(job context.Context, c *zalo.Client) (func(), error) {
		defer stop()
		stopTimeout := context.AfterFunc(job, stop)
		defer stopTimeout()
		completed, _ := executeBatchMessages(ctx, c, store, cache, src, srcRow, target, action, latest, func(done, total int) {
			select {
			case progress <- fmt.Sprintf("Đã xử lý %d/%d tin", done, total):
			default:
			}
		})
		return func() {
			d.progress = nil
			if online != n {
				dismissSheet()
				return
			}
			for _, m := range latest[:completed] {
				delete(s.items, m.ID)
			}
			if len(s.items) == 0 && groups != nil && groups.selection == s {
				groups.selection = nil
			}
			if remove && selected == src && online != nil {
				online.schedule(s.thread)
			}
			if completed == len(latest) {
				dismissSheet()
				notice(fmt.Sprintf("Đã xử lý %d tin nhắn", completed))
			} else {
				d.add("Info_24_Line", fmt.Sprintf("Đã xử lý %d/%d tin", completed, len(latest)), "Các tin còn lại vẫn được chọn. Kiểm tra trước khi thử lại.", nil)
			}
		}, nil
	})
}

func sanitizeForwardExtra(raw string) string {
	if raw == "" {
		return ""
	}
	var x inbox.Extra
	if json.Unmarshal([]byte(raw), &x) != nil {
		return ""
	}
	// Strip conversation-bound mentions and quote references when forwarding.
	x.Mentions = nil
	x.Quote = nil
	x.QuoteID = ""
	x.QuotePreview = nil
	return x.Encode()
}

func (d *sampleDB) forwardMessage(dst int, m inbox.Message) bool {
	if d == nil || m.Recalled || m.Transient || strings.TrimSpace(m.Text) == "" {
		return false
	}
	tx, err := d.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	imgNo := m.Image - 1
	if imgNo < -1 {
		imgNo = -1
	}
	res, err := tx.Exec("INSERT INTO messages(cid,at,sender,body,self,image_no) VALUES(?,?,'Bạn',?,1,?)", dst, time.Now().UnixMilli(), m.Text, imgNo)
	if err != nil {
		return false
	}
	if newID, e := res.LastInsertId(); e == nil && newID > 0 {
		extra := m.Extra
		if extra == "" && m.ID != "" {
			_ = tx.QueryRow("SELECT data FROM message_extras WHERE mid=?", m.ID).Scan(&extra)
		}
		if clean := sanitizeForwardExtra(extra); clean != "" {
			if _, err = tx.Exec("INSERT INTO message_extras(mid,data) VALUES(?,?)", newID, clean); err != nil {
				return false
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return false
	}
	d.reload()
	return true
}

func (d *sampleDB) batchMessages(src, dst int, list []inbox.Message, action string) error {
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for j, m := range list {
		if action == "delete" || action == "undo" {
			query := "DELETE FROM messages WHERE id=? AND cid=?"
			if action == "undo" {
				query = "UPDATE messages SET body='Tin nhắn đã thu hồi',pinned=0,reaction='',quote='',image_no=-1 WHERE id=? AND cid=? AND self=1 AND body<>'Tin nhắn đã thu hồi'"
				if _, err := tx.Exec("DELETE FROM message_extras WHERE mid=?", m.ID); err != nil {
					return err
				}
			}
			res, err := tx.Exec(query, m.ID, src)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return fmt.Errorf("message changed")
			}
		} else {
			res, err := tx.Exec("INSERT INTO messages(cid,at,sender,body,self,image_no) SELECT ?,?,'Bạn',body,1,image_no FROM messages WHERE id=? AND cid=? AND body<>'Tin nhắn đã thu hồi'", dst, now+int64(j), m.ID, src)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return fmt.Errorf("message changed")
			}
			if newID, err := res.LastInsertId(); err == nil && newID > 0 {
				var rawExtra string
				_ = tx.QueryRow("SELECT data FROM message_extras WHERE mid=?", m.ID).Scan(&rawExtra)
				if rawExtra == "" {
					rawExtra = m.Extra
				}
				if clean := sanitizeForwardExtra(rawExtra); clean != "" {
					if _, err := tx.Exec("INSERT INTO message_extras(mid,data) VALUES(?,?)", newID, clean); err != nil {
						return err
					}
				}
			}
		}
	}
	return tx.Commit()
}

const (
	multiSelectBarH        = 56
	multiSelectMaxRecall   = 10
	multiSelectCompactEdge = 720
)

type selectionButton struct {
	label, icon      string
	pick             func()
	disabled, danger bool
}

func (s *messageSelection) canRecallAll() bool {
	if s == nil || len(s.items) == 0 || len(s.items) > multiSelectMaxRecall || groups == nil || selected < 0 || selected >= len(groups.rows) {
		return false
	}
	row := groups.rows[selected]
	if isCloudThread(row.ID) || isCloudThreadSlot(selected) {
		return false
	}
	now := time.Now().UnixMilli()
	for _, m := range s.items {
		if !canRecallMessage(m, row, now) {
			return false
		}
	}
	return true
}

func selectionMediaTarget(m inbox.Message) (link, name, checksum string, ok bool) {
	c := m.Card()
	switch messageKind(m) {
	case model.MsgTypePhoto:
		link = c.HDURL
		if link == "" {
			link = c.URL
		}
		if link == "" {
			link = c.Thumbnail
		}
		name = c.FileName
		if name == "" {
			name = "image.jpg"
		}
	case model.MsgTypeVideo:
		link = c.URL
		name = c.FileName
		if name == "" {
			name = "video.mp4"
		}
	case model.MsgTypeGIF:
		link = c.AnimURL
		if link == "" {
			link = c.URL
		}
		if link == "" {
			link = c.Thumbnail
		}
		name = "animation.gif"
	case model.MsgTypeFile:
		link = c.URL
		name = c.FileName
		if name == "" {
			name = c.Title
		}
		if name == "" {
			name = "attachment.bin"
		}
	case model.MsgTypeVoice:
		link = c.URL
		if link == "" && c.Voice != nil {
			link = c.Voice.URL
		}
		name = "voice.m4a"
	default:
		return "", "", "", false
	}
	if !mediaURL(link) {
		return "", "", "", false
	}
	return link, name, c.Checksum, true
}

func (s *messageSelection) hasDownloadableMedia() bool {
	if s == nil || len(s.items) == 0 {
		return false
	}
	blocked := blockSharingActive(s.thread)
	now := time.Now().UnixMilli()
	for _, m := range s.items {
		if !canSaveMedia(m, blocked, now) {
			continue
		}
		if _, _, _, ok := selectionMediaTarget(m); ok {
			return true
		}
	}
	return false
}

func (s *messageSelection) download() {
	if blockSharingActive(s.thread) {
		notice(blockSharingBlockedNotice)
		return
	}
	items := s.ordered()
	if len(items) == 0 {
		return
	}
	type dlTask struct {
		link, name, checksum string
	}
	now := time.Now().UnixMilli()
	var tasks []dlTask
	for _, m := range items {
		if !canSaveMedia(m, false, now) {
			continue
		}
		if link, name, sum, ok := selectionMediaTarget(m); ok {
			tasks = append(tasks, dlTask{link: link, name: name, checksum: sum})
		}
	}
	if len(tasks) == 0 {
		notice("Không có ảnh, video hoặc tệp để tải về")
		return
	}
	groups.selection = nil
	if online == nil || online.ctx == nil {
		notice(fmt.Sprintf("Đã chuẩn bị tải về %d tệp", len(tasks)))
		return
	}
	notice(fmt.Sprintf("Đang tải về %d tệp…", len(tasks)))
	baseCtx := online.ctx
	go func() {
		dir, err := safeDownloadDir()
		if err != nil {
			runOnSDLThread(func() { notice("Không thể truy cập thư mục tải xuống") })
			return
		}
		done := 0
		var lastName string
		for _, t := range tasks {
			reqCtx, cancel := context.WithTimeout(baseCtx, 45*time.Second)
			path, derr := safeDownloadAttachment(reqCtx, http.DefaultClient, dir, t.name, t.link, maxDownloadBytes, t.checksum, nil)
			cancel()
			if derr == nil && path != "" {
				done++
				lastName = filepath.Base(path)
			}
		}
		runOnSDLThread(func() {
			if done == 0 {
				notice("Không thể tải về tệp đã chọn")
			} else if done == 1 && len(tasks) == 1 {
				notice("Đã tải về: " + lastName)
			} else {
				notice(fmt.Sprintf("Đã tải về %d/%d tệp", done, len(tasks)))
			}
		})
	}()
}

func (s *messageSelection) isCloudThread() bool {
	if s == nil {
		return false
	}
	if isCloudThread(s.thread) {
		return true
	}
	if groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == s.thread {
		return isCloudThreadSlot(selected)
	}
	return false
}

func (s *messageSelection) buttons() []selectionButton {
	blocked := blockSharingActive(s.thread)
	canRecall := s.canRecallAll()
	hasMedia := s.hasDownloadableMedia()
	btns := []selectionButton{
		{label: "Sao chép", icon: "Copy_24_Line", pick: s.copy, disabled: blocked},
		{label: "Chuyển tiếp", icon: "Share_24_Line", pick: s.forward, disabled: blocked},
		{label: "Tải về", icon: "Download_24_Line", pick: s.download, disabled: blocked || !hasMedia},
	}
	// Upstream Zalo PC hides "Thu hồi" in Cloud của tôi.
	if !s.isCloudThread() {
		btns = append(btns, selectionButton{label: "Thu hồi", icon: "Recall_24_Line", pick: s.recall, disabled: !canRecall, danger: true})
	}
	btns = append(btns, selectionButton{label: "Xóa", icon: "Trash_24_Line", pick: s.remove, danger: true})
	return btns
}

func (s *messageSelection) draw(right int) {
	p := theme
	cl := chatPaneLeftEdge()
	compH := composerHeight()
	y := H - compH
	barW := max(120, right-cl)
	fill(cl, y, barW, compH, p.bg)
	fill(cl, y, barW, 1, p.dividerBold)

	// Single-row 56px Zalo PC .bottom-menu / .multisel-info pill toolbar.
	barY := y + max(0, (compH-multiSelectBarH)/2)
	s.barRect = rr(cl, barY, barW, min(compH, multiSelectBarH))
	midY := barY + min(compH, multiSelectBarH)/2

	// Left: tonal blue count chip (r=4) + "Đã chọn".
	countLabel := strconv.Itoa(len(s.items))
	chipW := max(22, width(countLabel, 13, 1)+10)
	chipX := cl + 15
	box(chipX, midY-11, chipW, 22, 4, p.btnTonal)
	center(chipX+chipW/2, midY, 13, countLabel, p.btnTonalFG, 1)
	str(chipX+chipW+8, midY, 14, "Đã chọn", p.fg, 1)

	hoverX, hoverY, hasHover := timelineCursorPos()
	if len(menuItems) > 0 || sheet != nil || modalTitle != "" || social != nil {
		hasHover = false
	}

	// Right-to-left: "Hủy" button + horizontal pill action buttons (icon-only when narrow).
	const btnH = 32
	const btnGap = 8
	cancelLabel := "Hủy"
	cancelW := max(44, width(cancelLabel, 14, 1)+20)
	cancelX := right - 15 - cancelW
	cancelY := midY - btnH/2
	s.cancelRect = rr(cancelX, cancelY, cancelW, btnH)
	if hasHover && timelineRectContains(s.cancelRect, hoverX, hoverY) {
		box(cancelX, cancelY, cancelW, btnH, btnH/2, p.tileHover)
	}
	center(cancelX+cancelW/2, midY, 14, cancelLabel, p.fg, 1)

	buttons := s.buttons()
	iconOnly := barW < multiSelectCompactEdge
	s.btnHits = s.btnHits[:0]
	widths := make([]int, len(buttons))
	totalBtnsW := 0
	for i, b := range buttons {
		if iconOnly {
			widths[i] = btnH
		} else {
			widths[i] = 10 + 16 + 6 + width(b.label, 13, 1) + 12
		}
		if i > 0 {
			totalBtnsW += btnGap
		}
		totalBtnsW += widths[i]
	}
	// If labeled pills would collide with left count chip, auto-collapse to icon-only pills.
	leftLimit := chipX + chipW + 8 + width("Đã chọn", 14, 1) + 12
	if !iconOnly && cancelX-btnGap-totalBtnsW < leftLimit {
		iconOnly = true
		totalBtnsW = 0
		for i := range buttons {
			widths[i] = btnH
			if i > 0 {
				totalBtnsW += btnGap
			}
			totalBtnsW += btnH
		}
	}

	curRight := cancelX - btnGap
	for i := len(buttons) - 1; i >= 0; i-- {
		b := buttons[i]
		bw := widths[i]
		bx := curRight - bw
		by := midY - btnH/2
		if bx < leftLimit-4 {
			break
		}
		br := rr(bx, by, bw, btnH)
		hovered := hasHover && !b.disabled && timelineRectContains(br, hoverX, hoverY)
		bg, ink := p.tile, p.fg
		if b.disabled {
			bg, ink = p.bgDisabled, p.fgDisabled
		} else if b.danger {
			bg, ink = p.btnDangerTonal, p.btnDangerTonalFG
			if hovered {
				bg = p.btnDangerTonalHover
			}
		} else if hovered {
			bg = p.tileHover
		}
		box(bx, by, bw, btnH, btnH/2, bg)
		if iconOnly {
			ico(b.icon, bx+bw/2, midY, 17, ink)
		} else {
			ico(b.icon, bx+18, midY, 16, ink)
			str(bx+30, midY, 13, b.label, ink, 1)
		}
		s.btnHits = append(s.btnHits, selectionBtnHit{r: br, btn: b})
		curRight = bx - btnGap
	}
}

func selectionMessageAt(x, y int) (inbox.Message, bool) {
	// Pass 1: exact (x, y) inside a bubble or album tile hit (disambiguates multi-photo albums).
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		if x >= h.x && x < h.x+h.w && y >= h.y && y < h.y+h.h {
			return h.m, true
		}
	}
	// Pass 2: row y-band fallback (clicking checkbox gutter or horizontal row margin).
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		if y >= h.y-4 && y < h.y+h.h+4 {
			return h.m, true
		}
	}
	return inbox.Message{}, false
}

func (s *messageSelection) selectRangeTo(target inbox.Message) {
	if s == nil || groups == nil || s.lastAnchorID == "" || target.ID == "" {
		return
	}
	aIdx, bIdx := -1, -1
	for i, m := range groups.page {
		if m.ID == s.lastAnchorID {
			aIdx = i
		}
		if m.ID == target.ID {
			bIdx = i
		}
	}
	if aIdx < 0 || bIdx < 0 {
		pickMessage(target)
		return
	}
	if aIdx > bIdx {
		aIdx, bIdx = bIdx, aIdx
	}
	now := time.Now().UnixMilli()
	for i := aIdx; i <= bIdx; i++ {
		m := groups.page[i]
		if canSelectMessage(m, now) {
			s.items[m.ID] = m
		}
	}
	s.lastAnchorID = target.ID
}

func (s *messageSelection) click(x, y int) {
	s.clickWithShift(x, y, false)
}

func (s *messageSelection) clickWithShift(x, y int, shift bool) {
	if s == nil {
		return
	}
	compH := composerHeight()
	if y >= H-compH {
		if s.cancelRect.W > 0 && timelineRectContains(s.cancelRect, x, y) {
			groups.selection = nil
			return
		}
		for _, bh := range s.btnHits {
			if timelineRectContains(bh.r, x, y) {
				if bh.btn.disabled {
					return
				}
				if bh.btn.pick != nil {
					bh.btn.pick()
				}
				return
			}
		}
		// Headless fallback if click() was invoked without a preceding draw().
		if len(s.btnHits) == 0 {
			if x >= split()-64 {
				groups.selection = nil
				return
			}
			cl := chatPaneLeftEdge()
			buttons := s.buttons()
			if len(buttons) > 0 && split() > cl {
				j := (x - cl) * len(buttons) / (split() - cl)
				if j >= 0 && j < len(buttons) && !buttons[j].disabled && buttons[j].pick != nil {
					buttons[j].pick()
				}
			}
		}
		return
	}
	m, ok := selectionMessageAt(x, y)
	if !ok {
		return
	}
	if !canSelectMessage(m, time.Now().UnixMilli()) {
		return
	}
	if shift && s.lastAnchorID != "" {
		s.selectRangeTo(m)
		return
	}
	_, wasSelected := s.items[m.ID]
	targetVal := !wasSelected
	if targetVal {
		s.items[m.ID] = m
		s.lastAnchorID = m.ID
	} else {
		delete(s.items, m.ID)
	}
	s.dragSelecting = true
	s.dragTargetVal = targetVal
	if len(s.items) == 0 {
		s.dragSelecting = false
		groups.selection = nil
	}
}

func (s *messageSelection) dragMove(x, y int) bool {
	if s == nil || !s.dragSelecting {
		return false
	}
	m, ok := selectionMessageAt(x, y)
	if !ok || !canSelectMessage(m, time.Now().UnixMilli()) {
		return false
	}
	_, cur := s.items[m.ID]
	if cur == s.dragTargetVal {
		return false
	}
	if s.dragTargetVal {
		s.items[m.ID] = m
		s.lastAnchorID = m.ID
	} else {
		delete(s.items, m.ID)
	}
	return true
}

func (s *messageSelection) dragEnd() {
	if s == nil {
		return
	}
	s.dragSelecting = false
	if len(s.items) == 0 && groups != nil && groups.selection == s {
		groups.selection = nil
	}
}
