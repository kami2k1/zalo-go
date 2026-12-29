package main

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
	c, _ := ctx.Value(savedPhotoSessionKey{}).(*savedPhotoCache)
	return c
}

func downloadMediaFile(ctx context.Context, client *http.Client, dir, name, link string, kind model.MsgType, checksum string, progress func(int64, int64)) (string, error) {
	photo := kind == model.MsgTypePhoto || kind == inbox.MsgTypeDoodle
	if photo {
		link = photoCompatibilityURL(link)
	}
	path, err := safeDownloadAttachment(ctx, client, dir, name, link, maxDownloadBytes, checksum, progress)
	if err == nil && photo && ctx.Err() == nil {
		if cache := sessionPhotos(ctx); cache != nil {
			cache.remember(link, path)
		}
	}
	return path, err
}
