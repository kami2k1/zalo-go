package desktop

import (
	"context"
	"github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"time"
	"zalo-go/internal/inbox"
)

func conversationWatermark(m inbox.Message) (zalo.ConversationWatermark, bool) {
	author := model.ID(m.UID)
	if m.Self {
		author = "0"
	}
	w := zalo.ConversationWatermark{OwnerID: author, CliMsgID: m.ClientID, GlobalMsgID: model.ID(m.ID)}
	return w, author != "" && m.ClientID != "" && m.ID != "" && m.ID != "0" && m.LocalID == ""
}

func deleteConversationRemote(ctx context.Context, c *zalo.Client, id model.ID, direct, encrypted bool, last zalo.ConversationWatermark) error {
	if direct {
		_, err := c.Message.DeleteConversationAt(ctx, resolveDirectPeer(c, id), last, encrypted)
		return err
	}
	_, err := c.Group.DeleteConversationAt(ctx, id, last, encrypted)
	return err
}

// The cloud pagination cursor and the original message ID are separate
// namespaces. The deletion API uses the latter, even on a restored preview.
func findDeletionWatermark(ctx context.Context, s *inbox.Store, a *archive, slot int, r inbox.Row, b inbox.DeletionBoundary) (zalo.ConversationWatermark, bool, error) {
	if w, ok := conversationWatermark(inbox.Message{ID: r.LastID, ClientID: r.LastClientID, UID: r.LastSenderID.String(), Self: r.LastSelf}); ok {
		return w, true, nil
	}
	find := func(list []inbox.Message) (zalo.ConversationWatermark, bool) {
		for _, m := range list {
			if !b.Covers(m.At, m.ID) {
				continue
			}
			if w, ok := conversationWatermark(m); ok {
				return w, true
			}
		}
		return zalo.ConversationWatermark{}, false
	}
	if s != nil {
		for cursor := int64(-1); ; {
			list, next, err := s.Page(slot, cursor, inbox.MaxPage)
			if err != nil {
				return zalo.ConversationWatermark{}, false, err
			}
			if w, ok := find(list); ok {
				return w, true, nil
			}
			if next < 0 || next == cursor || len(list) == 0 {
				break
			}
			cursor = next
		}
	}
	if a != nil {
		var before inbox.Message
		for {
			list, err := a.page(ctx, r.ID, before)
			if err != nil {
				return zalo.ConversationWatermark{}, false, err
			}
			if w, ok := find(list); ok {
				return w, true, nil
			}
			if len(list) == 0 || list[len(list)-1].ID == before.ID {
				break
			}
			before = list[len(list)-1]
		}
	}
	return zalo.ConversationWatermark{}, false, nil
}

func confirmConversationDeletion(slot int, r inbox.Row, name string) {
	owner, view := online, groups
	var joined uint64
	if owner != nil && !r.Direct {
		joined = owner.membership.generation(r.ID)
	}
	parent := sheet
	confirmDanger("Xóa hội thoại", "Bạn có muốn xóa lịch sử trò chuyện với "+name+"?", "Xóa", nil, func() {
		if online != owner || owner == nil || groups != view || view == nil || sheet != parent || slot < 0 || slot >= len(view.rows) || view.rows[slot].ID != r.ID {
			return
		}
		if !r.Direct && owner.membership.generation(r.ID) != joined {
			return
		}
		d := newSheet("Xóa hội thoại", nil)
		r = view.rows[slot]
		cut := inbox.DeletionBoundary{At: r.At, ID: r.LastID}
		if cut.At <= 0 {
			cut.At = time.Now().UnixMilli()
		}
		store, cache := view.store, owner.archive
		encrypted := r.IsE2EE || r.LastE2EE || owner.isE2EE(r.ID)
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			last, ok, err := findDeletionWatermark(ctx, store, cache, slot, r, cut)
			if err != nil {
				return nil, err
			}
			if ok {
				if err := deleteConversationRemote(ctx, c, r.ID, r.Direct, encrypted, last); err != nil {
					return func() { d.status = "Máy chủ chưa xác nhận xóa. Lịch sử trên máy vẫn được giữ." }, nil
				}
			}
			if !r.Direct && owner.membership.generation(r.ID) != joined {
				return func() {
					if sheet == d {
						dismissSheet()
					}
				}, nil
			}
			if cache != nil {
				if err := cache.ClearHistoryThrough(r.ID, cut); err != nil {
					return func() {
						d.status = "Chưa dọn được lịch sử trên máy. Hãy kiểm tra dung lượng ổ đĩa."
					}, nil
				}
			}
			if store != nil {
				store.ClearThrough(r.ID, cut)
			}
			return func() {
				if online != owner || groups != view {
					return
				}
				dismissSheet()
				if !r.Direct && owner.membership.generation(r.ID) != joined {
					return
				}
				finishConversationDeletion(owner, r.ID)
				if ok {
					notice("Đã xóa hội thoại")
				} else {
					notice("Đã xóa trên máy này. Không có tin hợp lệ để đồng bộ thao tác xóa.")
				}
			}, nil
		})
	})
}

func finishConversationDeletion(n *network, id model.ID) {
	if n == nil || n != online || groups == nil {
		return
	}
	closePopoutChat(findPopoutChatByThreadID(id))
	delete(n.pins, id)
	if groups.store != nil {
		if selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == id {
			clearDepartedConversation(id)
		}
		groups.refresh()
	}
	if n.restore == id {
		n.restore = ""
	}
	n.storeDraft(id, "", "")
	n.saver.dirty = true
	n.directory.next = time.Time{}
}
