package desktop

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The name-only suggestion path uses members already returned in directory
// replies. Typing an ordinary word must not launch a group/profile request.
type mentionDirectoryCache struct {
	mu      sync.RWMutex
	byGroup map[model.ID]mentionDirectoryEntry
	size    int
}

type mentionDirectoryEntry struct {
	people        []personChoice
	locked, admin bool
}

func (d *mentionDirectoryCache) lookup(gid model.ID) mentionDirectoryEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.byGroup[gid] // immutable after publication
}

func decodeDirectoryMentions(g model.GroupInfo, self model.ID) mentionDirectoryEntry {
	// Keep only a bounded set of known names. Never retain raw group data,
	// signed avatar URLs or a partial list's unresolved member IDs.
	const perGroup = 100
	var wire struct {
		TopMember, CurrentMems []rosterWireProfile
	}
	var entry mentionDirectoryEntry
	if self != "" && len(g.Raw) > 0 && len(g.Raw) <= 512<<10 && json.Unmarshal(decodeObject(g.Raw), &wire) == nil {
		entry.admin = self == g.CreatorID || slices.Contains(g.AdminIDs, self)
		entry.locked = g.Setting.LockViewMember != 0 && !entry.admin
		list := wire.TopMember
		if list == nil {
			list = wire.CurrentMems
		}
		seen := make(map[model.ID]bool)
		for _, m := range list {
			id, name := m.bestID(), m.bestName()
			if id == self || !validID(id) || seen[id] || name == "" || len(name) > 512 {
				continue
			}
			p := personChoice{id: id, name: strings.Clone(name), slot: -1}
			if id == g.CreatorID {
				p.role = "Trưởng nhóm"
			} else if slices.Contains(g.AdminIDs, id) {
				p.role = "Phó nhóm"
			} else if entry.locked {
				continue
			}
			seen[id] = true
			entry.people = append(entry.people, p)
			if len(entry.people) >= perGroup {
				break
			}
		}
	}
	return entry
}

func (d *mentionDirectoryCache) replace(gid model.ID, entry mentionDirectoryEntry) {
	const total = 4096
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.byGroup == nil && len(entry.people) == 0 {
		return
	}
	if d.byGroup == nil {
		d.byGroup = make(map[model.ID]mentionDirectoryEntry)
	}
	d.size -= len(d.byGroup[gid].people)
	delete(d.byGroup, gid)
	if len(entry.people) > 0 && d.size+len(entry.people) <= total {
		d.byGroup[gid] = entry
		d.size += len(entry.people)
	}
}

// PC compares distinct word prefixes, permitting e.g. "vu tu" for "Tuấn Vũ".
// The first matching word is consumed, so "tu tu" cannot match "Tuấn Vũ".
func matchMentionWords(name, query string, implicit bool) bool {
	query = strings.TrimSpace(query)
	if query == "" {
		return true
	}
	folded := searchFold(query)
	if !implicit || folded == strings.ToLower(query) {
		query, name = folded, searchFold(name)
	}
	words := strings.Fields(name)
	for _, prefix := range strings.Fields(query) {
		i := slices.IndexFunc(words, func(s string) bool { return strings.HasPrefix(s, prefix) })
		if i < 0 {
			return false
		}
		words[i] = ""
	}
	return true
}

func sortMentionNames(items []mentionPopItem) {
	if len(items) < 2 {
		return
	}
	// The renderer orders names with localeCompare after pinning @All.
	less := collate.New(language.Vietnamese)
	slices.SortStableFunc(items, func(a, b mentionPopItem) int {
		if a.kind != b.kind {
			return int(a.kind) - int(b.kind)
		}
		return less.CompareString(a.person.name, b.person.name)
	})
}

func canMentionEveryone(cfg zalo.ChatDisplayConfig, admin, hidden, community bool, count int) bool {
	if cfg.MaxMemberMentionAll <= 0 {
		return false
	}
	if admin {
		return true
	}
	if hidden {
		return false
	}
	if cfg.CommunityEnabled {
		return !community && count <= cfg.CommunityThreshold
	}
	return count > 0 && count <= cfg.MaxMemberMentionAll
}

// PC checks the last 3..7 UTF-16 units. Away from the start it requires a
// capital. Restrict this path to complete words, never URLs or emoji codes.
func (e *draftEditor) nameAtCaret() (start int, word string, ok bool) {
	if e.composing() || e.head != e.anchor || e.head <= 0 || e.head > e.end() {
		return
	}
	start = e.head
	for start > 0 && e.head-start < 8 {
		ch := e.part(start-1, start)
		if ch == " " || ch == "\n" {
			break
		}
		start--
	}
	word = e.part(start, e.head)
	if n := units(word); n < 3 || n > 7 {
		return 0, "", false
	}
	first, _ := utf8.DecodeRuneInString(word)
	if start > 0 && !unicode.IsUpper(first) {
		return 0, "", false
	}
	for _, ch := range word {
		if !unicode.IsLetter(ch) && !unicode.IsMark(ch) {
			return 0, "", false
		}
	}
	if len(e.mentions) > 0 {
		a := units(e.part(0, start))
		b := a + units(word)
		for _, m := range e.mentions {
			if a < m.Offset+m.Length && b > m.Offset {
				return 0, "", false
			}
		}
	}
	return start, word, true
}

// Delay ordinary-name suggestions until committed typing settles. The timer
// only wakes SDL. Reading and applying the draft stays on the UI thread.
type implicitMentionCheck struct {
	due        time.Time
	thread     model.ID
	word       string
	start, end int
	timer      *time.Timer
}

func cancelImplicitMention() {
	if mentionPop.next.timer != nil {
		mentionPop.next.timer.Stop()
	}
	mentionPop.next = implicitMentionCheck{}
}

func scheduleImplicitMention(e *draftEditor, tid model.ID) {
	start, q, ok := e.nameAtCaret()
	if !ok {
		return
	}
	if local == nil && !(rightPanel.threadID == tid && len(rightPanel.members.all) > 0) &&
		!(mentionPop.loadedThread == tid && online != nil && online.c != nil && mentionPop.selfID == online.c.SelfID()) &&
		(online == nil || len(online.mentionDirectory.lookup(tid).people) == 0) {
		return
	}
	const delay = 70 * time.Millisecond
	mentionPop.next = implicitMentionCheck{due: time.Now().Add(delay), thread: tid, word: q, start: start, end: e.head, timer: time.AfterFunc(delay, wakeUI)}
}

func pollImplicitMention(now time.Time) bool {
	v := mentionPop.next
	if v.due.IsZero() || now.Before(v.due) {
		return false
	}
	cancelImplicitMention()
	if focus != "draft" || !settingsUI.prefs.MentionSuggest || groups == nil || selected < 0 || selected >= len(groups.rows) ||
		groups.rows[selected].ID != v.thread || groups.rows[selected].Direct || composerReadOnly() || selectedBlocked() || screenLock.open() ||
		quickPop.open || composerBarPop.open || mentionPop.open || editor.text != draft {
		return false
	}
	a, q, ok := editor.nameAtCaret()
	if !ok || a != v.start || q != v.word || editor.head != v.end {
		return false
	}
	showMentionMatches(selected, a, v.end, q, true)
	if mentionPop.open {
		stickerSuggestionHide()
	}
	return mentionPop.open
}

func showMentionMatches(slot, start, end int, q string, implicit bool) {
	tid := groups.rows[slot].ID
	mentionPop.open, mentionPop.implicit = true, implicit
	mentionPop.slot, mentionPop.threadID = slot, tid
	mentionPop.tokenStart, mentionPop.tokenEnd = start, end
	mentionPop.query = q
	mentionPop.selected, mentionPop.scroll, mentionPop.hoverIdx = 0, 0, -1
	rebuildMentionPopoverItems()
	if len(mentionPop.items) == 0 && (implicit || mentionPop.loadingThread != tid) {
		closeInlineMentionPopover()
	}
}

func mentionVisibleRows() int {
	h := mentionPop.bounds.H
	if h == 0 {
		h = pcMentionPopH
	}
	if mentionPop.privacyNotice != "" {
		h -= 50
	}
	return max(1, (h-12)/pcMentionItemH)
}

func mentionHitAt(x, y int) int {
	if !mentionPop.bounds.contains(x, y) {
		return -1
	}
	top := mentionPop.bounds.Y + 6
	if mentionPop.privacyNotice != "" {
		top += 50
	}
	if y < top || y >= top+mentionVisibleRows()*pcMentionItemH {
		return -1
	}
	i := mentionPop.scroll + (y-top)/pcMentionItemH
	if i < 0 || i >= len(mentionPop.items) {
		return -1
	}
	return i
}

func stepMentionSelection(step int) {
	n := len(mentionPop.items)
	if n == 0 {
		return
	}
	i := (mentionPop.selected + step + n) % n
	mentionPop.selected = i
	mentionPop.hoverIdx = -1
	mentionPop.scroll = max(0, min(i, max(mentionPop.scroll, i-mentionVisibleRows()+1)))
}
