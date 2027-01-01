package desktop

import (
	"errors"
	"net/http"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// PC derives expiry from the selected rendition's failure and original
// message time. Age alone must never block a successful download, an
// already displayed version, or a verified copy on the user's machine.
func photoMissingExpired(m inbox.Message, status int, now time.Time) bool {
	if status != http.StatusNotFound && status != http.StatusFound {
		return false
	}
	if m.ID == "" || m.ID == "0" || m.LocalID != "" || m.At <= 0 || m.At >= now.UnixMilli() || m.Transient || m.Recalled || m.DeletedForMe || m.Expired || m.Expires != 0 {
		return false
	}
	if strings.Contains(m.Extra, `"photoTimeUnknown"`) && m.Details().PhotoTimeUnknown {
		return false
	}
	id := model.ID(m.ThreadID)
	var c *zalo.Client
	var a *archive
	if online != nil {
		c, a = online.c, online.archive
	}
	rules := c.ImageShelfLife()
	var rule zalo.ImageShelfRule
	switch {
	case id == "0" || id == "u0" || strings.HasPrefix(m.ThreadID, "u") && (isCloudOfMeThread(c, id) || a.isCloudThread(id)):
		rule = rules.SendToMe
	case strings.HasPrefix(m.ThreadID, "u") && validID(model.ID(strings.TrimPrefix(m.ThreadID, "u"))):
		rule = rules.Direct
	case validID(model.ID(strings.TrimPrefix(m.ThreadID, "g"))):
		rule = rules.Group
	default:
		return false
	}
	return !rule.Never && now.UnixMilli()-m.At > int64(rule.Days)*86400000
}

func (v *photoViewer) missingPhotoExpired(res viewerFetchResult) bool {
	return v.full == nil && v.entry.kind == model.MsgTypePhoto && res.source != "" && !errors.Is(res.err, errAttachmentHostBlocked) &&
		v.ownsProcessingSource(res.source) && photoMissingExpired(v.message, res.status, viewerNowFn())
}
