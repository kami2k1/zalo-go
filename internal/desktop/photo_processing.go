package desktop

import (
	"net/http"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Called on SDL when a visible source has a 404. Re-read current account
// policy rather than latching it when the image cache is created.
func photoLoadPolicy() zalo.ImageLoadConfig {
	var c *zalo.Client
	if online != nil {
		c = online.c
	}
	return c.ImageLoadConfig()
}

func processingPhoto(m inbox.Message, now time.Time, policy zalo.ImageLoadConfig) bool {
	if m.ID == "" || m.ID == "0" || m.LocalID != "" || m.At <= 0 || m.At > now.UnixMilli() ||
		policy.MaxRetries == 0 || now.UnixMilli()-m.At >= int64(policy.MaxServerProcessMS) ||
		m.Transient || m.Expired || m.Expires != 0 || m.Recalled || m.DeletedForMe {
		return false
	}
	thread := strings.TrimPrefix(m.ThreadID, "u")
	if thread == m.ThreadID {
		thread = strings.TrimPrefix(m.ThreadID, "g")
	}
	if !validID(model.ID(thread)) {
		return false
	}
	// Inbox assigns a local sort time when a replay lacks sendDttm. That
	// time is never evidence of a recent upload. Skip JSON on ordinary frames.
	return !strings.Contains(m.Extra, `"photoTimeUnknown"`) || !m.Details().PhotoTimeUnknown
}

func photoProcessingDeadline(sent int64, failedAt time.Time, attempts int, policy zalo.ImageLoadConfig) time.Time {
	if attempts < 1 || attempts > policy.MaxRetries || failedAt.UnixMilli() < sent {
		return time.Time{}
	}
	// PC's Fibonacci delay is 1, 2, 3, 5, ... seconds in addition to 8s.
	prev, delay := 1, 1
	for i := 1; i < attempts; i++ {
		prev, delay = delay, prev+delay
		// No future retry can fit after this point. Avoid overflowing the
		// Fibonacci sequence even for an unusually high server limit.
		if delay > policy.MaxServerProcessMS/1000 {
			return time.Time{}
		}
	}
	due := failedAt.Add(time.Duration(policy.NotReadyDelayMS)*time.Millisecond + time.Duration(delay)*time.Second)
	if due.UnixMilli()-sent >= int64(policy.MaxServerProcessMS) {
		return time.Time{}
	}
	return due
}

// A 404 stays terminal in the general cache. Only a visible photo with a
// trusted, recent timestamp can retry it during the draw that bound it.
// Prefetches, avatars, link previews and unrelated requests keep their policy.
type processingPreview struct {
	frame   int
	ready   [4]string
	waiting bool
}

func (a *avatarCache) bindProcessingPhoto(m inbox.Message, c inbox.Card) {
	a.processing = processingPreview{}
	if len(a.failures) == 0 || c.Type != model.MsgTypePhoto || c.Expired || c.CloudExpired || c.Recalled {
		return
	}
	var now time.Time
	var policy zalo.ImageLoadConfig
	sources := photoPreviewSources(c, false)
	for i, link := range sources {
		if link == "" || slices.Contains(sources[:i], link) {
			continue
		}
		f, failed := a.failures[link]
		if !failed || f.status != http.StatusNotFound || a.pending[link] != 0 || !avatarURL(link) {
			continue
		}
		if now.IsZero() {
			now = a.clock()
			policy = photoLoadPolicy()
			if !processingPhoto(m, now, policy) || photoMissingExpired(m, http.StatusNotFound, now) {
				return
			}
		}
		due := photoProcessingDeadline(m.At, f.usedAt, f.attempts, policy)
		if due.IsZero() {
			continue
		}
		a.processing.frame = frame
		a.processing.waiting = true
		if now.Before(due) {
			a.previewRetryAt = earlierDeadline(a.previewRetryAt, due)
		} else {
			a.processing.ready[i] = link
		}
	}
}

func (a *avatarCache) photoRetryDue(link string) bool {
	return link != "" && a.processing.frame == frame && slices.Contains(a.processing.ready[:], link)
}

type viewerProcessing struct {
	source   string
	due      time.Time
	attempts int
	hd       bool
}

func (v *photoViewer) scheduleProcessing(res viewerFetchResult) bool {
	if res.status != http.StatusNotFound || v.full != nil || v.entry.kind != model.MsgTypePhoto ||
		!avatarURL(res.source) || !v.ownsProcessingSource(res.source) {
		return false
	}
	now := viewerNowFn()
	policy := photoLoadPolicy()
	if !processingPhoto(v.message, now, policy) {
		return false
	}
	attempts := v.processing.attempts + 1
	due := photoProcessingDeadline(v.message.At, now, attempts, policy)
	if due.IsZero() {
		return false
	}
	v.processing = viewerProcessing{source: res.source, due: due, attempts: attempts, hd: res.hd}
	v.failed, v.expired, v.networkFailure = false, false, false
	v.errorMsg = ""
	return true
}

func (v *photoViewer) ownsProcessingSource(link string) bool {
	e := v.entry
	return e.message.ID == v.message.ID && e.message.At == v.message.At && sameViewerThread(e.message.ThreadID, v.message.ThreadID) &&
		(link == e.stdURL || link == e.hdURL || link == e.originalURL || link == e.thumb)
}

func (v *photoViewer) pollProcessing(now time.Time) bool {
	p := v.processing
	if p.due.IsZero() || now.Before(p.due) {
		return false
	}
	v.processing.due = time.Time{}
	policy := photoLoadPolicy()
	if !processingPhoto(v.message, now, policy) || p.attempts > policy.MaxRetries || !v.ownsProcessingSource(p.source) || screenLock.open() ||
		online == nil || online.ctx == nil || online.ctx.Err() != nil {
		v.fetchFailed(viewerFetchResult{status: http.StatusNotFound})
		return true
	}
	v.startPhotoRequest()
	return true
}
