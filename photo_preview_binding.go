package main

import (
	"context"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Only the SDL thread changes this binding. The worker receives immutable
// identifiers from the displayed message, never a UI pointer or its contents.
// Keep at most one item and only reuse it during the draw that selected it.
type savedPreviewBinding struct {
	frame       int
	thread, mid string
	at          int64
	links       [4]string
}

func (a *avatarCache) bindSavedPhotoMessage(m inbox.Message, card inbox.Card) {
	if a == nil || !a.media {
		return
	}
	a.bindProcessingPhoto(m, card)
	a.savedPreview = savedPreviewBinding{}
	if m.ThreadID == "" || m.At <= 0 || m.ID == "" || m.Recalled || m.DeletedForMe ||
		m.Transient || m.Expired || m.Expires != 0 || sessionPhotos(a.imageContext) == nil {
		return
	}
	a.savedPreview = savedPreviewBinding{
		frame: frame, thread: m.ThreadID, mid: m.ID, at: m.At,
		links: [4]string{card.URL, card.HDURL, card.Thumbnail, card.OriginalURL},
	}
}

// A different card can reuse the same URL within one frame. Any queued
// request already owns its immutable context when the current draw returns.
func (a *avatarCache) clearPhotoBinding() {
	if a != nil {
		a.savedPreview = savedPreviewBinding{}
		a.processing = processingPreview{}
	}
}

func (b *savedPreviewBinding) contextFor(ctx context.Context, link string) context.Context {
	if b.thread == "" || b.frame != frame || link == "" {
		return ctx
	}
	for _, u := range b.links {
		if u == link {
			return withSavedPhotoMessage(ctx, model.ID(b.thread), inbox.Message{ThreadID: b.thread, ID: b.mid, At: b.at})
		}
	}
	return ctx
}
