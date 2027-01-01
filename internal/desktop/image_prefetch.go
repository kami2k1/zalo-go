package desktop

import (
	"context"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	photocodec "zalo-go/internal/photo"
)

const (
	imagePrefetchWait        = 500 * time.Millisecond
	imagePrefetchMaxWait     = 1100 * time.Millisecond
	imagePrefetchScanEvery   = 250 * time.Millisecond
	imagePrefetchScanLimit   = 32
	imagePrefetchWindowLimit = 12
	imagePrefetchInFlight    = 2
	imagePrefetchTriedLimit  = 64
)

type imagePrefetchRequest struct {
	gen      uint64
	cancel   context.CancelFunc
	savedKey string // scoped local gallery texture, never a network address
}

type imagePrefetchWindow struct {
	view         *groupView
	thread       model.ID
	offset, len  int
	head, anchor string
	revision     uint64
}

// All scheduler state belongs to the SDL thread. Only each request's context
// crosses into the shared media HTTP workers. The PC's local-HD hook
// (1F3s) batches at 500 ms with maxWait 1100 ms. Here the same quiet period
// bounds speculative network previews near the active timeline, never all chats.
type imagePrefetchState struct {
	window   imagePrefetchWindow
	first    time.Time
	due      time.Time
	nextScan time.Time
	more     bool
	scanned  bool
	requests map[string]imagePrefetchRequest
	tried    map[string]struct{}
}

// No perpetual polling is needed. Active workers wake SDL on completion.
// Return a timer only for the debounce or the next batch of unscheduled URLs.
func (a *avatarCache) imagePrefetchDeadline(now time.Time) time.Time {
	if a == nil || !a.media || !settingsUI.prefs.PreloadImages {
		return time.Time{}
	}
	s := &a.prefetch
	if s.window.view == nil || s.window.thread == "" {
		return time.Time{}
	}
	if !s.due.IsZero() {
		return s.due
	}
	if s.scanned && !s.more || len(s.requests) > 0 || len(a.pending) >= imagePrefetchInFlight {
		return time.Time{}
	}
	if s.nextScan.IsZero() {
		return now
	}
	return s.nextScan
}

func setPreloadImages(enabled bool) {
	settingsUI.prefs.PreloadImages = enabled
	if !enabled && previews != nil {
		previews.cancelImagePrefetch()
	}
	saveSettingsModalPrefs()
	wakeUI()
}

func (a *avatarCache) finishImagePrefetch(link string, gen uint64) {
	if a == nil {
		return
	}
	if req, ok := a.prefetch.requests[link]; ok && req.gen == gen {
		req.cancel()
		delete(a.prefetch.requests, link)
	}
	if req, ok := a.foregroundImages[link]; ok && req.gen == gen {
		req.cancel()
		delete(a.foregroundImages, link)
	}
}

func (a *avatarCache) promotePrefetchedImage(link string) {
	if req, ok := a.prefetch.requests[link]; ok {
		if a.pending[link] == req.gen {
			if a.foregroundImages == nil {
				a.foregroundImages = make(map[string]imagePrefetchRequest)
			}
			a.foregroundImages[link] = req
		} else {
			req.cancel()
		}
		delete(a.prefetch.requests, link)
	}
}

func (a *avatarCache) cancelImagePrefetch() {
	if a == nil {
		return
	}
	for link, req := range a.prefetch.requests {
		req.cancel()
		if a.pending[link] == req.gen {
			delete(a.pending, link)
		}
	}
	a.prefetch = imagePrefetchState{}
}

func activeImagePrefetchWindow() (imagePrefetchWindow, bool) {
	g := groups
	if !settingsUI.prefs.PreloadImages || g == nil || selected < 0 ||
		selected >= len(g.rows) || g.rows[selected].Left || len(g.page) == 0 ||
		screenLock.open() || hiddenChat(g.rows[selected].ID) {
		return imagePrefetchWindow{}, false
	}
	offset := min(max(0, g.pageOffset), len(g.page)-1)
	return imagePrefetchWindow{
		view: g, thread: g.rows[selected].ID, offset: offset, len: len(g.page),
		head: g.page[0].ID, anchor: g.page[offset].ID, revision: g.rev,
	}, true
}

func (a *avatarCache) tickImagePrefetch() {
	if a == nil || !a.media {
		return
	}
	w, enabled := activeImagePrefetchWindow()
	if !enabled || a.imageContext != nil && a.imageContext.Err() != nil {
		a.cancelImagePrefetch()
		return
	}
	now := a.clock()
	s := &a.prefetch
	if s.window.view != w.view || s.window.thread != w.thread {
		a.cancelImagePrefetch()
		s = &a.prefetch
	}
	if s.window != w {
		s.window = w
		s.scanned = false
		if s.first.IsZero() {
			s.first = now
		}
		s.due = now.Add(imagePrefetchWait)
		if maxDue := s.first.Add(imagePrefetchMaxWait); s.due.After(maxDue) {
			s.due = maxDue
		}
	}
	if s.scanned && !s.more {
		return
	}
	if !s.due.IsZero() && now.Before(s.due) || now.Before(s.nextScan) {
		return
	}
	s.first, s.due = time.Time{}, time.Time{}
	s.nextScan = now.Add(imagePrefetchScanEvery)
	// Reserve the existing queue for on-screen loads and avoid more than two
	// speculative jobs, including requests currently executing.
	if len(s.requests) >= imagePrefetchInFlight || len(a.pending) >= imagePrefetchInFlight {
		return
	}
	candidates, orientations := imagePrefetchPhotos(w.view.page, w.offset, now.UnixMilli())
	s.scanned = true
	s.more = false
	for _, link := range candidates {
		if _, tried := s.tried[link]; tried {
			continue
		}
		if textures[a.key(link)] != nil {
			continue
		}
		if len(s.requests) >= imagePrefetchInFlight || len(a.pending) >= imagePrefetchInFlight {
			s.more = true
			continue
		}
		ctx := a.imageContext
		if ctx == nil {
			ctx = context.Background()
		}
		reqCtx, cancel := context.WithCancel(ctx)
		reqCtx = photocodec.WithOrientation(reqCtx, orientations[link])
		if !a.enqueueImageRequest(link, reqCtx) {
			cancel()
			// Pending visible requests wake SDL when done. A full queue may
			// contain canceled jobs and is retried on the next bounded timer.
			if _, pending := a.pending[link]; !pending {
				if _, failed := a.failures[link]; !failed {
					s.more = true
				}
			}
			continue
		}
		if s.requests == nil {
			s.requests = make(map[string]imagePrefetchRequest)
		}
		if s.tried == nil {
			s.tried = make(map[string]struct{})
		}
		// Prevent a large active conversation from retaining an unbounded URL
		// history. Entries are only scheduling hints, never image data.
		if len(s.tried) >= imagePrefetchTriedLimit {
			for old := range s.tried {
				delete(s.tried, old)
				break
			}
		}
		s.tried[link] = struct{}{}
		s.requests[link] = imagePrefetchRequest{gen: a.pending[link], cancel: cancel}
	}
}

func imagePrefetchCandidates(page []inbox.Message, offset int, now int64) []string {
	links, _ := imagePrefetchPhotos(page, offset, now)
	return links
}

func imagePrefetchPhotos(page []inbox.Message, offset int, now int64) ([]string, map[string]uint8) {
	if len(page) == 0 {
		return nil, nil
	}
	out := make([]string, 0, imagePrefetchWindowLimit)
	seen := make(map[string]uint8, imagePrefetchWindowLimit)
	add := func(c inbox.Card, tile bool) {
		if !albumItemAvailable(c, now) || c.Size > previewMaxBytes {
			return
		}
		if c.Type != model.MsgTypePhoto && c.Type != inbox.MsgTypeDoodle {
			return
		}
		sources := photoPreviewSources(c, tile)
		for _, link := range sources {
			if !mediaURL(link) {
				continue
			}
			if _, ok := seen[link]; !ok && len(out) < imagePrefetchWindowLimit {
				seen[link] = c.PhotoOrientation
				out = append(out, link)
			}
			break
		}
	}
	start := max(0, min(offset, len(page)-1)-4)
	for _, m := range page[start:min(len(page), start+imagePrefetchScanLimit)] {
		if len(out) >= imagePrefetchWindowLimit {
			break
		}
		if m.Recalled || m.Expired || m.Transient || m.DeletedForMe || m.Expires > 0 && m.Expires <= now {
			continue
		}
		c := m.Card()
		if c.Recalled || c.Expired || c.CloudExpired {
			continue
		}
		add(c, false)
		if c.Type == inbox.MsgTypePhotoGroup {
			for _, item := range c.Items {
				add(item, true)
				if len(out) >= imagePrefetchWindowLimit {
					break
				}
			}
		}
	}
	return out, seen
}
