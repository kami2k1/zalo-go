package desktop

import (
	"bytes"
	"cmp"
	"context"
	"slices"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// A full archive page only attests to a continuous range down to its
// last (timestamp, mid) tuple. Rows beyond it still belong to the next
// SQL seek. Appending a pre-import tail would skip everything in between.
type importedWindow struct {
	newest, newer, older []inbox.Message
}

func (p *importedWindow) read(ctx context.Context, a *archive, id model.ID, anchor inbox.Message) error {
	var err error
	p.newest, err = documentViewWindow(ctx, a, id, inbox.Message{}, false)
	if err == nil && anchor.ID != "" {
		p.older, err = documentViewWindow(ctx, a, id, anchor, false)
		if err == nil {
			p.newer, err = documentViewWindow(ctx, a, id, anchor, true)
		}
	}
	return err
}

// Use the same tie breaker as archive.window. A message ID is not a
// timestamp and numeric ID order is not the SQL index order.
func compareArchiveRows(a *archive, x, y inbox.Message) int {
	if n := cmp.Compare(x.At, y.At); n != 0 {
		return n
	}
	if x.ID == y.ID {
		return 0
	}
	return bytes.Compare(a.tag(x.ID), a.tag(y.ID))
}

func orderImportedTies(a *archive, rows []inbox.Message) {
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].At == rows[start].At {
			end++
		}
		if end > start+1 {
			tied := rows[start:end]
			keys := make(map[string][]byte, len(tied))
			for _, m := range tied {
				if m.ID != "" && !m.Transient && m.LocalID == "" {
					keys[m.ID] = a.tag(m.ID)
				}
			}
			slices.SortStableFunc(tied, func(x, y inbox.Message) int {
				return bytes.Compare(keys[y.ID], keys[x.ID])
			})
		}
		start = end
	}
}

func keepArchiveHead(a *archive, edge inbox.Message, old []inbox.Message) []inbox.Message {
	if len(old) == 0 || old[len(old)-1].At > edge.At {
		return old
	}
	var out []inbox.Message
	for i, m := range old {
		if !m.Transient && m.LocalID == "" && compareArchiveRows(a, m, edge) < 0 {
			if out == nil {
				out = make([]inbox.Message, 0, len(old))
				out = append(out, old[:i]...)
			}
			continue
		}
		if out != nil {
			out = append(out, m)
		}
	}
	if out != nil {
		return out
	}
	return old
}

func mergeLatestArchive(a *archive, fresh, old []inbox.Message) []inbox.Message {
	if a != nil && len(fresh) >= inbox.MaxPage {
		old = keepArchiveHead(a, fresh[len(fresh)-1], old)
	}
	return mergeHistory(fresh, old)
}

func (p importedWindow) around(a *archive, id model.ID, page []inbox.Message, anchor inbox.Message) []inbox.Message {
	if len(page) == 0 {
		return page
	}
	// Fill holes above the anchor only as far as the user's previous
	// top edge. Never pull the conversation to the newest message.
	first := page[0]
	newer := a.afterDeletion(id, p.newer)
	older := a.afterDeletion(id, p.older)
	trimTop := len(newer) >= inbox.MaxPage
	if len(older) >= inbox.MaxPage {
		page = keepArchiveHead(a, older[len(older)-1], page)
	}
	if trimTop {
		edge := newer[0]
		page = slices.DeleteFunc(slices.Clone(page), func(m inbox.Message) bool {
			return m.ID != anchor.ID && !m.Transient && m.LocalID == "" && compareArchiveRows(a, m, edge) > 0
		})
	}
	newer = slices.DeleteFunc(newer, func(m inbox.Message) bool { return compareArchiveRows(a, m, first) > 0 })
	combined := mergeHistory(a.afterDeletion(id, page), append(newer, older...))
	// mergeHistory keeps the live copy's metadata. A stable timestamp
	// sort alone would then put the old anchor before all the rows on
	// its newer side when an import contains millisecond ties.
	orderImportedTies(a, combined)
	if len(combined) > historyWindow {
		i := slices.IndexFunc(combined, func(m inbox.Message) bool { return m.ID == anchor.ID })
		start := min(max(0, i-historyWindow/2), len(combined)-historyWindow)
		combined = slices.Clone(combined[start : start+historyWindow])
	}
	return combined
}
