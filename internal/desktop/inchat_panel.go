package desktop

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
	"zalo-go/internal/search"
)

const (
	inChatInitialCount  = 5
	inChatPageCount     = 50
	inChatDelay         = 300 * time.Millisecond
	inChatEnhancedDelay = 200 * time.Millisecond
)

// The owner is the SDL window, not the account. A child window swaps this
// value alongside its timeline. Only immutable request data reaches a worker.
type inChatPanelState struct {
	ui                      inChatUIConfig
	saved                   *inChatSavedQuery
	showLoadingAt           time.Time
	loading, loadingFiles   bool
	owner                   *network
	view                    *groupView
	store                   *inbox.Store
	id                      model.ID
	sequence, membership    uint64
	filter                  inChatFilter
	result                  inChatResults
	due                     time.Time
	cancel                  context.CancelFunc
	pending                 <-chan inChatResults
	more                    bool
	collapsed, selectAll    bool
	chosen                  string
	scroll                  int
	navigate                int
	sidebar                 inChatSidebar
	controls                inChatGeometry
	filters                 inChatPicker
	preview                 map[inChatPreviewKey]inChatPreview
	checked                 inChatResultRevision
	expires                 time.Time
	reflow                  bool
	queryEntry, senderEntry inChatEdit
}

type inChatResultRevision struct {
	valid     bool
	store     uint64
	cut       inbox.DeletionBoundary
	documents *documentControlIndex
}

var inChatPanel inChatPanelState

func (p *inChatPanelState) cancelLookup() {
	if p.cancel != nil {
		p.cancel()
	}
	p.cancel, p.pending = nil, nil
	p.due = time.Time{}
	p.more = false
	p.loading, p.loadingFiles = false, false
	p.showLoadingAt = time.Time{}
}

func (p *inChatPanelState) reset() {
	p.cancelLookup()
	p.filters.stop()
	*p = inChatPanelState{}
}

func (p *inChatPanelState) current() bool {
	return searchInChat && p.id != "" && online == p.owner && groups != nil && groups == p.view && groups.store == p.store &&
		jumpTargetAvailable(selected, p.id) && !screenLock.open() && chatAccess(p.id) &&
		(online == nil || !online.closed.Load() && (inChatIsChild() || online.current == "" || online.current == p.id) && p.membership == online.membership.generation(p.id))
}

func (p *inChatPanelState) bind() bool {
	if p.id != "" {
		return p.current()
	}
	if !searchInChat || groups == nil || selected < 0 || selected >= len(groups.rows) || selectedBlocked() || screenLock.open() {
		return false
	}
	id := groups.rows[selected].ID
	if id == "" || !jumpTargetAvailable(selected, id) {
		return false
	}
	p.id, p.owner, p.view, p.store = id, online, groups, groups.store
	p.ui = inChatConfig()
	if online != nil {
		p.sequence = online.sequence
		p.membership = online.membership.generation(id)
	}
	if !p.current() {
		p.reset()
		return false
	}
	p.filters.init(groups.rows[selected])
	return true
}

func (p *inChatPanelState) archive() *archive {
	if p.owner != nil {
		return p.owner.archive
	}
	return nil
}

func (p *inChatPanelState) hasFilter() bool {
	f := p.filter
	return strings.TrimSpace(f.Query) != "" || f.Sender != "" || f.StartMS != 0 || f.EndMS != 0
}

func (p *inChatPanelState) changed(now time.Time) {
	p.cancelLookup()
	messages, files := p.initialLimits()
	p.result = inChatResults{}
	p.sidebar = inChatSidebar{bounds: p.sidebar.bounds, body: p.sidebar.body}
	p.preview = nil
	p.checked = inChatResultRevision{}
	p.expires = time.Time{}
	p.reflow = true
	p.filter.Query = findText
	p.filter.LegacyMatching = p.ui.LegacyMatching
	p.filter.IncludeFilesInMessages = !p.ui.LegacyUX
	p.filter.MessageLimit, p.filter.FileLimit = messages, files
	p.scroll, p.navigate, p.chosen, p.collapsed = 0, 0, "", false
	inChatSearchQuery, inChatSearchThread = findText, p.id
	inChatSearchState = inChatSearchIdle
	if p.hasFilter() {
		p.due = now.Add(p.debounce())
		inChatSearchState = inChatSearchSearching
	}
}

func (p *inChatPanelState) start() {
	if !p.current() || !p.hasFilter() || p.pending != nil {
		return
	}
	parent := context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	ctx, cancel := context.WithTimeout(parent, historySearchTimeout)
	p.due = time.Time{}
	p.cancel = cancel
	if !p.ui.LegacyUX {
		p.showLoadingAt = time.Now().Add(inChatEnhancedDelay)
	}
	p.pending = startInChatQuery(ctx, p.view, selected, p.archive(), p.filter)
}

func (p *inChatPanelState) load(files bool) {
	if !p.current() || p.pending != nil || !p.due.IsZero() {
		return
	}
	if files {
		if !p.result.MoreFiles {
			return
		}
		p.filter.FileLimit += p.moreLimit(true)
	} else {
		if !p.result.MoreMessages {
			return
		}
		p.filter.MessageLimit += p.moreLimit(false)
	}
	p.more = true
	p.loadingFiles = files
	p.start()
}

func inChatSearchDeadline() time.Time {
	if searchInChat && !screenLock.open() {
		return inChatPanel.deadline()
	}
	return time.Time{}
}

func (p *inChatPanelState) deadline() time.Time {
	return earlierDeadline(earlierDeadline(p.due, p.expires), p.showLoadingAt)
}

// Do not take store locks and re-apply all reactions on every mouse
// motion. Revalidate a snapshot on relevant edits and at its first TTL.
// A click always checks again even if a redraw has not yet been scheduled.
func (p *inChatPanelState) validateResults(now time.Time, force bool) bool {
	r := inChatResultRevision{valid: true}
	if p.store != nil {
		r.store = p.store.Revision()
	}
	a := p.archive()
	if a != nil {
		r.cut, _ = a.deletion(p.id)
		r.documents = a.documents.index.Load()
	}
	if !force && p.checked == r && (p.expires.IsZero() || now.Before(p.expires)) {
		return false
	}
	before := p.count()
	p.result.refresh(groups, selected, p.id, a)
	p.checked = r
	p.expires = time.Time{}
	for _, list := range [][]inbox.Message{p.result.Messages, p.result.Files} {
		for _, m := range list {
			if m.Expires > 0 {
				p.expires = earlierDeadline(p.expires, time.UnixMilli(m.Expires))
			}
		}
	}
	if p.count() != before {
		p.preview = nil
		p.reflow = true
		if p.count() == 0 && p.pending == nil && p.hasFilter() {
			markInChatSearchNoResult(p.id, findText)
		}
		return true
	}
	return false
}

func tickInChatSearch(now time.Time) bool {
	p := &inChatPanel
	if !searchInChat {
		if p.id != "" || p.cancel != nil || !p.due.IsZero() {
			p.reset()
		}
		if p.saved != nil && !p.saved.available() {
			p.saved = nil
		}
		return false
	}
	// Never transfer a query to a new thread, account or membership.
	if !inChatVisible() || !p.bind() {
		closeChatSearch()
		return true
	}
	dirty := p.filters.poll()
	if !inChatIsChild() && online != nil && online.sequence != p.sequence {
		// A same-thread reload (including F5) also changes sequence. Keep
		// the user input and filters, discard any superseded worker.
		p.sequence = online.sequence
		if p.pending != nil {
			p.cancelLookup()
			p.due = now.Add(p.debounce())
			p.navigate = 0
			dirty = true
		}
	}
	if p.validateResults(now, false) {
		dirty = true
	}
	if p.filter.Query != findText {
		p.changed(now)
		dirty = true
	}
	if !p.due.IsZero() && !p.due.After(now) {
		p.start()
		dirty = true
	}
	if p.pending == nil {
		return dirty
	}
	if !p.showLoadingAt.IsZero() && !p.showLoadingAt.After(now) {
		p.showLoadingAt = time.Time{}
		p.loading, dirty = true, true
	}
	select {
	case result, ok := <-p.pending:
		wasMore := p.more
		if !result.Partial {
			p.cancelLookup()
		}
		if !ok || result.Err != nil {
			p.navigate = 0
			if !wasMore && p.count() == 0 {
				p.result = result
				inChatSearchState = inChatSearchIdle
			}
			if !errors.Is(result.Err, context.Canceled) {
				if errors.Is(result.Err, context.DeadlineExceeded) {
					notice("Tìm kiếm trong lịch sử đã quá thời gian")
				} else {
					notice("Không tìm được trong lịch sử trên máy")
				}
			}
			return true
		}
		p.result = result
		p.validateResults(now, true)
		if result.Partial && p.count() > 0 {
			p.showLoadingAt = time.Time{}
			p.loading = false
		}
		p.preview = nil
		p.reflow = true
		if p.count() == 0 && result.Partial {
			return true
		} else if p.count() == 0 {
			markInChatSearchNoResult(p.id, findText)
		} else {
			markInChatSearchFound(p.id, findText)
		}
		if !result.Partial && !p.ui.LegacyUX && !wasMore && result.MoreMessages && len(result.Files) == 0 && p.navigate == 0 {
			p.load(false)
		}
		if dir := p.navigate; dir != 0 && (!result.Partial || p.count() > 0 && p.chosen == "") {
			p.navigate = 0
			if result.Partial {
				if m, ok := p.row(0); ok {
					p.jump(m.ID)
				}
			} else {
				p.step(dir)
			}
		}
		return true
	default:
		return dirty
	}
}

func (p *inChatPanelState) count() int { return len(p.result.Messages) + len(p.result.Files) }

func (p *inChatPanelState) row(index int) (inbox.Message, bool) {
	if index < 0 || index >= p.count() {
		return inbox.Message{}, false
	}
	if index < len(p.result.Messages) {
		return p.result.Messages[index], true
	}
	return p.result.Files[index-len(p.result.Messages)], true
}

func (p *inChatPanelState) jump(mid string) {
	if mid == "" || !p.current() || p.filter.Query != findText {
		return
	}
	// A recall or clear can race the click between two SDL presentations.
	p.validateResults(time.Now(), true)
	for i := 0; i < p.count(); i++ {
		m, _ := p.row(i)
		if m.ID != mid {
			continue
		}
		p.activate(mid)
		return
	}
}

func (p *inChatPanelState) activate(mid string) {
	p.chosen = mid
	p.collapsed = true
	p.filters.close()
	jumpInChatResult(selected, p.id, mid)
}

// Enter and F3 can arrive in the same SDL batch as the last keystroke.
// Navigate an already-visible match immediately, without a SQLite read or
// a full history scan. The result list continues filling independently.
func (p *inChatPanelState) stepInView(dir int) bool {
	if len(groups.page) == 0 || !p.current() || dir != 1 && dir != -1 {
		return false
	}
	f := p.filter
	var terms search.Terms
	terms.Compile(findText, p.ui.LegacyMatching)
	if terms.Empty() && f.Sender == "" && f.StartMS <= 0 && f.EndMS <= 0 {
		return false
	}
	now := time.Now().UnixMilli()
	a := p.archive()
	cut, cleared := a.deletion(p.id)
	start := groups.pageOffset + dir
	if p.chosen == "" && dir == 1 && groups.pageOffset == 0 {
		start = 0
	}
	for j, left := start, inbox.MaxPage; j >= 0 && j < len(groups.page) && left > 0; j, left = j+dir, left-1 {
		m := groups.page[j]
		if !canSearchInChat(a, p.id, m, now) || cleared && cut.Covers(m.At, m.ID) {
			continue
		}
		if _, ok := f.match(&terms, m, true, true); !ok {
			continue
		}
		if p.store != nil {
			probe := []inbox.Message{m}
			p.store.ApplyChanges(selected, probe)
			if !messageSearchable(probe[0], now) {
				continue
			}
		}
		p.activate(m.ID)
		return true
	}
	return false
}

func (p *inChatPanelState) step(dir int) {
	if !p.bind() {
		return
	}
	if p.filter.Query != findText {
		p.changed(time.Now())
	}
	if !p.hasFilter() {
		return
	}
	if !p.due.IsZero() || p.pending != nil && p.count() == 0 {
		if p.stepInView(dir) {
			p.navigate = 0
		} else {
			p.navigate = dir
		}
		p.start()
		return
	}
	index := -1
	if p.chosen != "" {
		for i := 0; i < p.count(); i++ {
			if m, _ := p.row(i); m.ID == p.chosen {
				index = i
				break
			}
		}
	}
	if index < 0 {
		if dir < 0 {
			index = p.count()
		} else {
			dir = 1
		}
	}
	if dir > 0 && index+dir == len(p.result.Messages) && p.result.MoreMessages {
		p.navigate = dir
		if p.pending == nil {
			p.load(false)
		}
		return
	}
	if dir > 0 && index+dir >= p.count() && p.result.MoreFiles {
		p.navigate = dir
		if p.pending == nil {
			p.load(true)
		}
		return
	}
	if p.count() == 0 {
		return
	}
	target := (index + dir + p.count()) % p.count()
	// Enhanced search shows a file in both lists. The keyboard visits
	// each message once. Otherwise the first alias can loop back to an
	// earlier row forever at the boundary between messages and files.
	if !p.ui.LegacyUX && len(p.result.Messages) > 0 && target >= len(p.result.Messages) {
		seen := make(map[string]struct{}, len(p.result.Messages))
		for _, m := range p.result.Messages {
			seen[m.ID] = struct{}{}
		}
		for target >= len(p.result.Messages) {
			m, _ := p.row(target)
			if _, duplicate := seen[m.ID]; !duplicate {
				break
			}
			target = (target + dir + p.count()) % p.count()
		}
	}
	if m, ok := p.row(target); ok {
		p.scroll = p.sidebar.scrollTo(target, p.scroll)
		p.jump(m.ID)
	}
}

// Keep one standalone editor per field, including each child window. This
// reuses the composer's Unicode grapheme selection, undo and clipboard logic
// without touching drafts, mentions or the typing indicator.
type inChatEdit struct {
	draftEditor
	offset int
}

func (p *inChatPanelState) editField(sender bool) *inChatEdit {
	edit, value := &p.queryEntry, findText
	if sender {
		edit, value = &p.senderEntry, p.filters.needle
	}
	if edit.text != value || len(edit.cuts) == 0 {
		*edit = inChatEdit{draftEditor: draftEditor{standalone: true, editState: editState{text: value}}}
		edit.index()
		edit.move(edit.end(), false)
	}
	if p.selectAll && sender == (p.filters.active == inChatSenderPicker) {
		edit.anchor = 0
		edit.move(edit.end(), true)
		p.selectAll = false
	}
	return edit
}

func (p *inChatPanelState) applyEdit(e *inChatEdit) {
	if e == &p.senderEntry {
		if p.filters.needle != e.text {
			p.filters.needle = e.text
			p.filters.scroll = 0
		}
	} else if findText != e.text {
		findText = e.text
		p.changed(time.Now())
	}
}

// Zalo PC supplies maxlength=100 to an HTML input. JS counts UTF-16 code
// units. Clip the insertion before replacing any selected graphemes.
func inChatSearchText(s string) bool {
	if !searchInChat || focus != "find" {
		return false
	}
	findPreedit = ""
	s = sanitizeSingleLinePaste(s)
	if s == "" || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return true
	}
	p := &inChatPanel
	if p.filters.active == inChatDatePicker {
		p.filters.dates.text(s)
		return true
	}
	e := p.editField(p.filters.active == inChatSenderPicker)
	a, b := e.span()
	limit := 100
	if e == &p.queryEntry && !p.ui.LegacyUX && p.ui.MaxKeyword > 0 {
		limit = p.ui.MaxKeyword
	}
	remaining := limit - units(e.text) + units(e.part(a, b))
	for i, r := range s {
		remaining--
		if r > 0xffff {
			remaining--
		}
		if remaining < 0 {
			s = s[:i]
			if e == &p.queryEntry && !p.ui.LegacyUX {
				notice("Vui lòng nhập ít hơn " + strconv.Itoa(limit) + " ký tự")
			}
			break
		}
	}
	if s != "" {
		e.insert(s)
		p.applyEdit(e)
	}
	return true
}

func inChatSearchKey(code int, ctrl, shift, alt bool) bool {
	if !searchInChat {
		return false
	}
	p := &inChatPanel
	if code == 27 {
		switch {
		case findPreedit != "":
			findPreedit = ""
		case p.filters.active != "":
			p.filters.close()
		default:
			closeChatSearch()
		}
		return true
	}
	if p.filters.active == inChatDatePicker {
		p.filters.dates.key(code, ctrl, shift)
		return true
	}
	roster := p.filters.active == inChatSenderPicker
	if code == 1073741884 || focus == "find" && code == 13 { // F3 / Enter
		if findPreedit != "" {
			return true
		}
		if roster {
			if opts := p.filters.filtered(); len(opts) > 0 {
				p.pickSender(opts[0])
			}
			return true
		}
		dir := 1
		if shift {
			dir = -1
		}
		p.step(dir)
		return true
	}
	if focus != "find" || alt {
		return false
	}
	if ctrl && code >= 'A' && code <= 'Z' {
		code += 'a' - 'A'
	}
	e := p.editField(roster)
	switch {
	case ctrl && code == 'v':
		pasteFindClipboard()
	case code == keyHome:
		e.move(0, shift)
	case code == keyEnd:
		e.move(e.end(), shift)
	case code == keyUpArrow || code == keyDownArrow:
		if !roster {
			dir := 1
			if code == keyDownArrow {
				dir = -1
			}
			p.step(dir)
		}
	default:
		if e.key(code, ctrl, shift) {
			findPreedit = ""
			p.applyEdit(e)
		} else if ctrl {
			return false
		}
	}
	return true
}
