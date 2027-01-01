package desktop

import (
	"slices"

	"zalo-go/internal/inbox"
)

// Each timeline owns one page. Keep the immutable geometry across repaints,
// but resolve the textures for visible tiles in the active renderer each time.
type timelineAlbumCache struct {
	source  []inbox.Message
	page    []inbox.Message
	expires int64
	rows    map[string]timelineAlbumSpan
	heads   map[int]*timelineAlbum
	skipped []bool
}

type timelineAlbum struct {
	run    inbox.AlbumRun
	layout *cardView
}

func (c *timelineAlbumCache) prepare(page []inbox.Message, now int64) {
	if (c.expires == 0 || now < c.expires) && slices.Equal(c.source, page) {
		return
	}
	*c = timelineAlbumCache{source: slices.Clone(page), skipped: make([]bool, len(page))}
	c.page = c.source
	detached := false
	for i := range c.page {
		m := c.page[i]
		if m.Recalled || m.Expires == 0 {
			continue
		}
		if m.Expires <= now {
			if !detached {
				c.page = slices.Clone(c.source)
				detached = true
			}
			c.page[i].Expire(now)
		} else if c.expires == 0 || m.Expires < c.expires {
			c.expires = m.Expires
		}
	}
	for _, run := range inbox.GroupAlbums(c.page) {
		if len(run.Indices) < 2 {
			continue
		}
		if c.heads == nil {
			c.heads = make(map[int]*timelineAlbum)
			c.rows = make(map[string]timelineAlbumSpan)
		}
		head := slices.Min(run.Indices)
		last := head + len(run.Indices) - 1
		c.heads[head] = &timelineAlbum{run: run}
		for _, idx := range run.Indices {
			c.rows[page[idx].ID] = timelineAlbumSpan{
				before: idx - head, size: len(run.Indices), head: page[head].ID, tail: page[last].ID,
			}
			c.skipped[idx] = idx != head
		}
	}
}

func (a *timelineAlbum) card(page []inbox.Message, width int) *cardView {
	if a.layout == nil || a.layout.maxWidth != max(120, width) {
		msgs := make([]inbox.Message, len(a.run.Indices))
		for i, index := range a.run.Indices {
			msgs[i] = page[index]
		}
		a.layout = albumPresentation(msgs, a.run.Total, width)
	}
	return a.layout
}
