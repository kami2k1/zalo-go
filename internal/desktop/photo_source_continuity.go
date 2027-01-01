package desktop

import (
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// History and the media panel both reconcile copies by message ID, within
// one conversation. Hidden messages win even while the archive is catching up.
func mergeHistoryCopy(current, other inbox.Message, nowMS int64) inbox.Message {
	if current.ThreadID != "" && other.ThreadID != "" && !sameViewerThread(current.ThreadID, other.ThreadID) ||
		current.GlobalID != "" && other.GlobalID != "" && current.GlobalID != other.GlobalID {
		return current
	}
	switch {
	case current.DeletedForMe:
		return current
	case other.DeletedForMe:
		return other
	case current.Recalled || current.Expired || current.Expire(nowMS):
		return current
	case other.Recalled || other.Expired || other.Expire(nowMS):
		return other
	}
	// The first record owns its metadata. A partial sync may omit an entire
	// rendition that the other copy of this attachment still has.
	if current.Transient || other.Transient ||
		current.Extra == "" || other.Extra == "" || current.Extra == other.Extra && current.Thumb == other.Thumb ||
		current.GlobalMsgID() != other.GlobalMsgID() || !strings.Contains(current.Extra, string(model.MsgTypePhoto)) {
		return current
	}
	x, y := current.Details(), other.Details()
	if x.Type != model.MsgTypePhoto || y.Type != model.MsgTypePhoto {
		return current
	}
	a, b := x.Card(current), y.Card(other)
	if !sameLibraryMedia(current, other, x, y, a, b) ||
		libraryMediaMarkedExpired(x.Payload, nowMS) || libraryMediaMarkedExpired(y.Payload, nowMS) {
		return current
	}
	return fillMissingPhotoSources(current, x, a, b)
}

func fillMissingPhotoSources(m inbox.Message, x inbox.Extra, a, b inbox.Card) inbox.Message {
	var missing inbox.Card
	normal, hd := a.URL, a.HDURL
	if normal != "" && normal == hd {
		// MediaStore maps src_url to both href and oriUrl. Conversely an
		// HD-only attachment can have its HD URL copied into Extra.URL.
		// Re-read the payload without that convenience field to tell them apart.
		payload := x
		payload.URL = ""
		if payload.Card(m).URL == "" {
			normal = ""
		} else {
			hd = ""
		}
	}
	if !avatarURL(normal) && avatarURL(b.URL) && b.URL != b.HDURL && b.URL != a.HDURL {
		missing.URL = b.URL
	}
	if !avatarURL(hd) && avatarURL(b.HDURL) && b.HDURL != a.URL {
		missing.HDURL = b.HDURL
	}
	if !avatarURL(a.OriginalURL) && avatarURL(b.OriginalURL) && b.OriginalURL != a.HDURL && b.OriginalURL != a.URL {
		missing.OriginalURL = b.OriginalURL
	}
	if !avatarURL(a.Thumbnail) && avatarURL(b.Thumbnail) {
		missing.Thumbnail = b.Thumbnail
	}
	if missing.URL == "" && missing.HDURL == "" && missing.OriginalURL == "" && missing.Thumbnail == "" {
		return m
	}
	return refreshLibraryPhoto(m, x, a, missing, "")
}
