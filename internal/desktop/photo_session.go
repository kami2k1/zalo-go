package desktop

import (
	"context"
	"net/http"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Keep references scoped to the login that explicitly downloaded each file.
// Background workers inherit this context and never read the global UI state.
type savedPhotoSessionKey struct{}

func withSavedPhotoSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, savedPhotoSessionKey{}, new(savedPhotoCache))
}

func sessionPhotos(ctx context.Context) *savedPhotoCache {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(savedPhotoSessionKey{}).(*savedPhotoCache)
	return c
}

type savedPhotoMessageKey struct{}

type savedPhotoMessage struct {
	Thread model.ID
	MID    string
	At     int64
}

func withSavedPhotoMessage(ctx context.Context, thread model.ID, msg inbox.Message) context.Context {
	if ctx == nil {
		return nil
	}
	if thread == "" {
		thread = model.ID(msg.ThreadID)
	}
	// Archive rows use bare group IDs. Use an explicit group namespace in
	// the saved-file key, distinct from a direct conversation with that UID.
	if validID(thread) {
		thread = thread.WithGroupPrefix()
	}
	ref := savedPhotoMessage{Thread: thread, MID: msg.ID, At: msg.At}
	if msg.DeletedForMe || msg.Recalled || msg.Expired || msg.Transient || msg.Expires != 0 ||
		(msg.ThreadID != "" && !sameViewerThread(msg.ThreadID, ref.Thread.String())) {
		ref = savedPhotoMessage{}
	}
	return context.WithValue(ctx, savedPhotoMessageKey{}, ref)
}

func downloadMediaFile(ctx context.Context, client *http.Client, dir, name, link string, kind model.MsgType, checksum string, progress func(int64, int64)) (string, error) {
	photo := kind == model.MsgTypePhoto || kind == inbox.MsgTypeDoodle || kind == inbox.MsgTypePhotoGroup
	if photo {
		link = photoCompatibilityURL(link)
	}
	path, err := safeDownloadAttachment(ctx, client, dir, name, link, maxDownloadBytes, checksum, progress)
	if err == nil && photo && ctx.Err() == nil {
		if cache := sessionPhotos(ctx); cache != nil {
			cache.rememberFor(ctx, link, path)
		}
	}
	return path, err
}
