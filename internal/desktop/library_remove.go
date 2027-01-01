package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Removing an item from the library must not remove the chat message. Keep
// the local media index separate from the archive's message tombstones.
func mediaRemovalKey(a *archive, id model.ID) string {
	return fmt.Sprintf("media-removed/v1/%x", a.tag(id.String()))
}

func removedLibraryItems(a *archive, id model.ID) (map[string]bool, error) {
	if a == nil {
		return nil, nil
	}
	var removed map[string]bool
	err := a.readSetting(mediaRemovalKey(a, id), &removed)
	return removed, err
}

func filterRemovedMedia(a *archive, id model.ID, items *[]inbox.Message) error {
	removed, err := removedLibraryItems(a, id)
	if err == nil && len(removed) > 0 {
		*items = slices.DeleteFunc(*items, func(m inbox.Message) bool { return removed[m.GlobalMsgID()] })
	}
	return err
}

func rememberRemovedMedia(a *archive, id model.ID, keys []string) error {
	if a == nil || len(keys) == 0 {
		return nil
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	removed, err := removedLibraryItems(a, id)
	if err != nil {
		return err
	}
	if removed == nil {
		removed = make(map[string]bool)
	}
	for _, key := range keys {
		removed[key] = true
	}
	return a.writeSetting(mediaRemovalKey(a, id), removed)
}

// The PC deletion path sends one request per server row. Local-only cards
// and server error 212 (already missing) only require a local index update.
func removeLibraryItems(ctx context.Context, c *zalo.Client, a *archive, id model.ID, direct bool, items []inbox.Message) (err error) {
	if id.IsEmpty() || len(items) == 0 {
		return errors.New("missing media selection")
	}
	removed := make([]string, 0, len(items))
	defer func() { err = errors.Join(err, rememberRemovedMedia(a, id, removed)) }()
	for _, m := range items {
		if err = ctx.Err(); err != nil {
			return err
		}
		if m.GlobalMsgID() == "" {
			return errors.New("missing media message id")
		}
		rowID := m.Details().MediaStoreID
		if rowID == "" {
			if a == nil {
				return errors.New("local media index unavailable")
			}
		} else {
			if !supportsMediaStore(c, id, direct) {
				return errors.New("unsupported media store conversation")
			}
			var typ string
			switch libraryKind(m) {
			case 1, 2:
				typ = "media"
			case 3:
				typ = "file"
			case 4:
				typ = "link"
			default:
				return errors.New("unknown media type")
			}
			req := zalo.MediaStoreRemoveReq{TargetID: mediaStoreTargetID(c, id, direct), IsGroup: !direct, MediaType: typ, MediaID: model.ID(rowID)}
			if direct {
				_, err = c.File.RemoveOneOneMedia(ctx, req)
			} else {
				_, err = c.File.RemoveMediaStore(ctx, req)
			}
			if err != nil {
				var api *zalo.APIError
				if !errors.As(err, &api) || api.ErrorCode != 212 {
					return err
				}
				err = nil
			}
		}
		removed = append(removed, m.GlobalMsgID())
	}
	return nil
}
