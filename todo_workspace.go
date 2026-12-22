package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// ============================================================================
// Wave 5C: Docked Zalo To-Do Workspace (.todo-view), TODO_PREVIEW (662x543),
// TODO_EDITOR (440px), Docked Starred Messages (STAR_TAB) & BROADCAST_COMPOSE
// ============================================================================

const (
	starredMessagesPrefKey = "starred-messages-v1"
	todoCommentsPrefKey    = "account-todo-comments-v1"
	todoWorkspacePageSize  = 30
	todoPreviewModalW      = 662
	todoPreviewModalH      = 543
	todoEditorModalW       = 440
	todoEditorModalH       = 568
	broadcastModalW        = 590
	broadcastModalH        = 552
)

type todoSidebarMode int

const (
	todoModeTasks todoSidebarMode = iota
	todoModeStarred
)

type todoHit struct {
	r       shellRect
	id      string
	onClick func(mx, my int)
}

func (h todoHit) contains(x, y int) bool { return h.r.contains(x, y) }

// --- Persistent Starred Messages (STAR_TAB) ---

type starredMessageItem struct {
	ThreadID   model.ID `json:"threadId"`
	ThreadName string   `json:"threadName"`
	MsgID      string   `json:"msgId"`
	SenderName string   `json:"senderName"`
	Text       string   `json:"text"`
	At         int64    `json:"at"`
	StarredAt  int64    `json:"starredAt"`
}

var starredCache struct {
	loaded bool
	items  []starredMessageItem
}

func loadStarredMessages() []starredMessageItem {
	if starredCache.loaded {
		return slices.Clone(starredCache.items)
	}
	var items []starredMessageItem
	if local != nil {
		if raw := local.pref(starredMessagesPrefKey); raw != "" {
			_ = json.Unmarshal([]byte(raw), &items)
		}
	} else if online != nil && online.archive != nil {
		_ = online.archive.readSettingQueued(starredMessagesPrefKey, &items)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].StarredAt > items[j].StarredAt })
	starredCache.items = items
	starredCache.loaded = true
	return slices.Clone(items)
}

func saveStarredMessages(items []starredMessageItem) {
	if len(items) > 500 {
		items = items[:500]
	}
	starredCache.items = slices.Clone(items)
	starredCache.loaded = true
	if local != nil {
		if b, err := json.Marshal(items); err == nil {
			local.savePref(starredMessagesPrefKey, string(b))
		}
		return
	}
	if online != nil && online.archive != nil {
		_ = online.archive.QueueSetting(starredMessagesPrefKey, items)
	}
}

func resetStarredMessagesCache() {
	starredCache.loaded = false
	starredCache.items = nil
}

func isMessageStarred(threadID model.ID, msgID string) bool {
	if threadID == "" || msgID == "" {
		return false
	}
	for _, it := range loadStarredMessages() {
		if it.ThreadID == threadID && it.MsgID == msgID {
			return true
		}
	}
	return false
}

func starMessageToggle(threadID model.ID, threadName string, m inbox.Message) bool {
	if threadID == "" || m.ID == "" {
		return false
	}
	items := loadStarredMessages()
	for i, it := range items {
		if it.ThreadID == threadID && it.MsgID == m.ID {
			items = slices.Delete(items, i, i+1)
			saveStarredMessages(items)
			notice("Đã bỏ đánh dấu tin nhắn")
			return false
		}
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = excerpt(m.Quote)
	}
	if text == "" {
		text = "[Tin nhắn đa phương tiện]"
	}
	sender := m.Sender
	if m.Self {
		sender = "Bạn"
	}
	if sender == "" {
		sender = threadName
	}
	item := starredMessageItem{
		ThreadID:   threadID,
		ThreadName: threadName,
		MsgID:      m.ID,
		SenderName: sender,
		Text:       text,
		At:         m.At,
		StarredAt:  time.Now().UnixMilli(),
	}
	items = append([]starredMessageItem{item}, items...)
	saveStarredMessages(items)
	notice("Đã đánh dấu tin nhắn")
	return true
}

// --- Local Task Comments / Activity Log for TODO_PREVIEW ---

type todoCommentItem struct {
	ID     string `json:"id"`
	Author string `json:"author"`
	Text   string `json:"text"`
	At     int64  `json:"at"`
	System bool   `json:"system,omitempty"`
}

var todoCommentsCache struct {
	loaded bool
	byTask map[model.ID][]todoCommentItem
}

func loadTodoComments(taskID model.ID) []todoCommentItem {
	if !todoCommentsCache.loaded {
		todoCommentsCache.byTask = map[model.ID][]todoCommentItem{}
		if local != nil {
			if raw := local.pref(todoCommentsPrefKey); raw != "" {
				_ = json.Unmarshal([]byte(raw), &todoCommentsCache.byTask)
			}
		} else if online != nil && online.archive != nil {
			_ = online.archive.readSettingQueued(todoCommentsPrefKey, &todoCommentsCache.byTask)
		}
		if todoCommentsCache.byTask == nil {
			todoCommentsCache.byTask = map[model.ID][]todoCommentItem{}
		}
		todoCommentsCache.loaded = true
	}
	return slices.Clone(todoCommentsCache.byTask[taskID])
}

func appendTodoComment(taskID model.ID, author, text string, system bool) {
	if taskID == "" || strings.TrimSpace(text) == "" {
		return
	}
	_ = loadTodoComments(taskID)
	list := todoCommentsCache.byTask[taskID]
	list = append(list, todoCommentItem{
		ID:     fmt.Sprintf("%d", time.Now().UnixNano()),
		Author: author,
		Text:   strings.TrimSpace(text),
		At:     time.Now().UnixMilli(),
		System: system,
	})
	if len(list) > 100 {
		list = list[len(list)-100:]
	}
	todoCommentsCache.byTask[taskID] = list
	if local != nil {
		if b, err := json.Marshal(todoCommentsCache.byTask); err == nil {
			local.savePref(todoCommentsPrefKey, string(b))
		}
		return
	}
	if online != nil && online.archive != nil {
		_ = online.archive.QueueSetting(todoCommentsPrefKey, todoCommentsCache.byTask)
	}
}

// --- Async Result Types ---

type todoListAsyncResult struct {
	tab       int
	sec       taskSection
	appendPg  bool
	tasks     []remoteTask
	nextID    string
	hasMore   bool
	statusMsg string
	err       error
}

type todoActionAsyncResult struct {
	notice string
	err    string
	reload bool
	apply  func()
}

type todoDetailAsyncResult struct {
	id       model.ID
	task     remoteTask
	err      string
	notFound bool
}

type todoMembersAsyncResult struct {
	threadID model.ID
	members  []personChoice
}

type broadcastProgressResult struct {
	done    bool
	sent    int
	failed  int
	total   int
	lastErr string
}

// --- Docked To-Do & Starred Sidebar State ---

type todoWorkspaceState struct {
	mode todoSidebarMode

	// To-Do tab & sub-filter state
	tab           int // 0=TÔI GIAO, 1=CẦN LÀM, 2=THEO DÕI
	sec           taskSection
	filterPopOpen bool
	showSummary   bool
	searchFocused bool
	searchQuery   string
	searchPreedit string
	searchRect    shellRect
	filterBtnRect shellRect

	// Loaded items & infinite scroll state
	tasks     []remoteTask
	loading   bool
	loaded    bool
	hasMore   bool
	offset    int
	scrollID  string
	statusMsg string
	scrollY   int
	contentH  int
	viewH     int

	// Starred sidebar state
	starScopeCurrent bool // false=Tất cả, true=Hội thoại này
	starScrollY      int
	starContentH     int
	starViewH        int

	// Geometry & hit-testing
	bounds  shellRect
	hits    []todoHit
	popHits []todoHit
	hoverID string

	// Async channels
	listCh   chan todoListAsyncResult
	actionCh chan todoActionAsyncResult
}

// --- Modal States: TODO_PREVIEW (662x543), TODO_EDITOR (440px), BROADCAST_COMPOSE ---

type todoPreviewState struct {
	open           bool
	id             model.ID
	task           remoteTask
	loading        bool
	busy           bool
	errMsg         string
	leftScrollY    int
	leftContentH   int
	leftViewH      int
	rightScrollY   int
	rightContentH  int
	rightViewH     int
	commentText    string
	commentPreedit string
	commentFocused bool
	commentRect    shellRect
	detailCh       chan todoDetailAsyncResult
	actionCh       chan todoActionAsyncResult
}

type todoEditorState struct {
	open         bool
	editingID    model.ID
	task         remoteTask
	threadSlot   int
	titleText    string
	descText     string
	customDue    string
	activeField  string // "title", "desc", "due", "peopleSearch"
	preedit      string
	fieldRects   map[string]shellRect
	threadDrop   bool
	peopleMode   string // "", "assignees", "watchers"
	peopleSearch string
	peoplePool   []personChoice
	peopleLoaded bool
	busy         bool
	errMsg       string
	scrollY      int
	contentH     int
	viewH        int
	membersCh    chan todoMembersAsyncResult
	actionCh     chan todoActionAsyncResult
}

type broadcastState struct {
	open         bool
	scope        int // 0=Tất cả, 1=Bạn bè, 2=Nhóm
	searchQuery  string
	messageText  string
	activeField  string // "search", "message"
	preedit      string
	fieldRects   map[string]shellRect
	selectedIDs  map[model.ID]bool
	leftScrollY  int
	leftContentH int
	leftViewH    int
	sending      bool
	progressText string
	errMsg       string
	progressCh   chan broadcastProgressResult
}

type todoModalState struct {
	preview   todoPreviewState
	editor    todoEditorState
	broadcast broadcastState
	bounds    shellRect
	hits      []todoHit
	hoverID   string
}

var (
	todoWS     = newTodoWorkspaceState()
	todoModals = newTodoModalState()
)

func newTodoWorkspaceState() *todoWorkspaceState {
	return &todoWorkspaceState{
		mode: todoModeTasks,
		tab:  0,
		sec:  taskSectionDoing,
	}
}

func newTodoModalState() *todoModalState {
	return &todoModalState{
		editor: todoEditorState{
			threadSlot: -1,
			fieldRects: map[string]shellRect{},
		},
		broadcast: broadcastState{
			fieldRects:  map[string]shellRect{},
			selectedIDs: map[model.ID]bool{},
		},
	}
}

func todoCanDraw() bool {
	return renderer != 0 && api.RenderSetClipRect != nil && api.RenderFillRect != nil
}

func tdFill(x, y, w, h int, c uint32) {
	if todoCanDraw() {
		fill(x, y, w, h, c)
	}
}
func tdBox(x, y, w, h, r int, c uint32) {
	if todoCanDraw() {
		box(x, y, w, h, r, c)
	}
}
func tdBoxAlpha(x, y, w, h, r int, c uint32, a uint8) {
	if todoCanDraw() {
		boxAlpha(x, y, w, h, r, c, a)
	}
}
func tdStroke(x, y, w, h, r int, c uint32) {
	if todoCanDraw() {
		strokeBox(x, y, w, h, r, c)
	}
}
func tdShadow(x, y, w, h, r, level int) {
	if todoCanDraw() {
		shadowBox(x, y, w, h, r, level)
	}
}
func tdCircle(x, y, d int, c uint32) {
	if todoCanDraw() {
		circle(x, y, d, c)
	}
}
func tdIco(name string, x, y, sz int, c uint32) {
	if todoCanDraw() {
		ico(name, x, y, sz, c)
	}
}
func tdStr(x, cy, sz int, s string, c uint32, style int) {
	if todoCanDraw() {
		str(x, cy, sz, s, c, style)
	}
}
func tdCenter(x, y, sz int, s string, c uint32, style int) {
	if todoCanDraw() {
		center(x, y, sz, s, c, style)
	}
}
func tdEnd(x, y, sz int, s string, c uint32, style int) {
	if todoCanDraw() {
		end(x, y, sz, s, c, style)
	}
}
func tdClipPush(x, y, w, h int) {
	if todoCanDraw() {
		clipPush(x, y, w, h)
	}
}
func tdClipPop() {
	if todoCanDraw() {
		clipPop()
	}
}
func tdScrollbar(x, y, trackH, total, visible, off int) {
	if todoCanDraw() {
		drawScrollbar(x, y, trackH, total, visible, off)
	}
}
func tdCurtain() {
	if todoCanDraw() {
		socialCurtain()
	}
}

func tdTrim(s string, maxW, sz, style int) string {
	if maxW <= 0 {
		return ""
	}
	if !todoCanDraw() {
		maxChars := max(1, maxW/max(6, sz/2))
		r := []rune(s)
		if len(r) <= maxChars {
			return s
		}
		if maxChars <= 1 {
			return string(r[:1])
		}
		return string(r[:maxChars-1]) + "…"
	}
	return trim(s, maxW, sz, style)
}

func tdWidth(s string, sz, style int) int {
	if !todoCanDraw() {
		return utf8.RuneCountInString(s) * max(6, sz*55/100)
	}
	return width(s, sz, style)
}

func tdWrap(s string, maxW, sz, style, maxLines int) []string {
	if !todoCanDraw() {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return []string{tdTrim(s, maxW, sz, style)}
	}
	return wrapLines(s, maxW, sz, style, maxLines)
}

// ============================================================================
// Cross-Wave Public Entrypoints (Contract with Wave 5A)
// ============================================================================

func openTodoWorkspace() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	todoWS.mode = todoModeTasks
	todoWS.filterPopOpen = false
	todoWS.searchFocused = false
	if switchMainNavTab != nil {
		switchMainNavTab("todo")
	}
	todoWS.reload(false)
	wakeUI()
}

func openStarredWorkspace() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	todoWS.mode = todoModeStarred
	todoWS.filterPopOpen = false
	todoWS.searchFocused = false
	todoWS.starScrollY = 0
	if switchMainNavTab != nil {
		switchMainNavTab("starred")
	}
	wakeUI()
}

func openBroadcastModal() {
	closeMenu()
	closeUserStatusPopover()
	closeBizToolsPopover()
	closeZCloudPopover()
	closeBankCardPopover()
	todoModals.preview.open = false
	todoModals.editor.open = false
	todoModals.broadcast = broadcastState{
		open:        true,
		scope:       0,
		activeField: "message",
		fieldRects:  map[string]shellRect{},
		selectedIDs: map[model.ID]bool{},
	}
	wakeUI()
}

func openTodoPreviewModal(id model.ID) {
	todoModals.editor.open = false
	todoModals.broadcast.open = false
	p := &todoModals.preview
	*p = todoPreviewState{
		open: true,
		id:   id,
	}
	if cached, ok := currentAccountTodoCache().get(id); ok {
		p.task = cached
	} else {
		for _, t := range todoWS.tasks {
			if t.id == id {
				p.task = t
				break
			}
		}
	}
	if online != nil && online.c != nil && id != "" {
		p.loading = true
		ch := make(chan todoDetailAsyncResult, 1)
		p.detailCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			t, err := fetchTask(ctx, c, id)
			if err != nil {
				msg := "Không tải được chi tiết công việc"
				var notFound bool
				if m, nf, ok := taskErrorMessage("detail", err); ok {
					msg = m
					notFound = nf
				}
				ch <- todoDetailAsyncResult{id: id, err: msg, notFound: notFound}
			} else {
				ch <- todoDetailAsyncResult{id: id, task: t}
			}
			wakeUI()
		}()
	}
	wakeUI()
}

func openTodoEditorForThread(slot int, msg inbox.Message) {
	t := remoteTask{
		due:      -1,
		dateType: taskDateNone,
		status:   taskStatusWaiting,
	}
	if online != nil && online.c != nil {
		t.creator = online.c.SelfID()
	}
	if groups != nil && slot >= 0 && slot < len(groups.rows) && !groups.rows[slot].Left {
		r := groups.rows[slot]
		target := strings.TrimPrefix(r.ID.String(), "u")
		x := map[string]any{"toUid": target, "isGroup": !r.Direct}
		if msg.ID != "" && !msg.Transient && !msg.Recalled {
			x["msgId"] = msg.ID
			x["cliMsgId"] = msg.ClientID
			owner := msg.UID
			if msg.Self || owner == "" {
				owner = t.creator.String()
			}
			x["ownerMsgUId"] = owner
			if msg.Text != "" {
				x["message"] = msg.Text
			}
		}
		raw, _ := json.Marshal(x)
		t.extra = boardObject(raw)
		if r.Direct && validID(model.ID(target)) {
			t.assignees = []taskPerson{{uid: model.ID(target), status: taskStatusWaiting}}
		}
	}
	if msg.Text != "" {
		title := strings.TrimSpace(msg.Text)
		if runes := []rune(title); len(runes) > taskMaxContentRunes {
			title = string(runes[:taskMaxContentRunes])
		}
		t.title = title
	}
	openTodoEditorModal(t, slot)
}

func openTodoEditorModal(t remoteTask, slot int) {
	todoModals.preview.open = false
	todoModals.broadcast.open = false
	if slot < 0 {
		slot = resolveTaskThreadSlot(t.extra)
	}
	if slot < 0 && groups != nil && selected >= 0 && selected < len(groups.rows) && !groups.rows[selected].Left {
		slot = selected
	}
	customDue := ""
	if t.due > 0 && t.dateType == taskDateCustom {
		customDue = time.UnixMilli(t.due).In(time.Local).Format("15:04 02/01/2006")
	}
	ed := &todoModals.editor
	*ed = todoEditorState{
		open:        true,
		editingID:   t.id,
		task:        t,
		threadSlot:  slot,
		titleText:   t.title,
		descText:    t.description,
		customDue:   customDue,
		activeField: "title",
		fieldRects:  map[string]shellRect{},
	}
	ed.loadThreadPeople()
	wakeUI()
}

func todoModalOpen() bool {
	return todoModals.preview.open || todoModals.editor.open || todoModals.broadcast.open
}

func closeTodoModals() {
	todoModals.preview.open = false
	todoModals.editor.open = false
	todoModals.broadcast.open = false
	todoModals.hits = nil
}

func todoAsyncCtx() context.Context {
	if online != nil && online.ctx != nil {
		return online.ctx
	}
	return context.Background()
}

func todoSelfID() model.ID {
	if online != nil && online.c != nil {
		return online.c.SelfID()
	}
	return "100001"
}

// ============================================================================
// Data Loading & Mutations for Docked .todo-view
// ============================================================================

func (ws *todoWorkspaceState) activeFilter() taskFilter {
	if ws.tab < 0 || ws.tab >= 3 {
		return taskFilters[0]
	}
	return taskFilters[ws.tab]
}

func (ws *todoWorkspaceState) reload(appendPage bool) {
	if !appendPage {
		ws.offset = 0
		ws.scrollID = ""
		ws.scrollY = 0
		ws.hasMore = false
	}
	f := ws.activeFilter()
	sec := ws.sec
	me := todoSelfID()
	nowMS := taskNowMS()

	// Seed immediately from encrypted archive cache (or sample items offline) so UI never flashes empty.
	if !appendPage {
		cached := currentAccountTodoCache().filter(f, sec, me, nowMS)
		if len(cached) > 0 || online == nil || online.c == nil {
			ws.tasks = cached
		}
		if online == nil || online.c == nil {
			ws.loaded = true
			ws.loading = false
			if len(ws.tasks) == 0 {
				ws.statusMsg = "Đăng nhập tài khoản để đồng bộ Zalo To-Do"
			} else {
				ws.statusMsg = ""
			}
			return
		}
	}
	if online == nil || online.c == nil {
		return
	}
	ws.loading = true
	ws.statusMsg = ""
	ch := make(chan todoListAsyncResult, 1)
	ws.listCh = ch
	reqOffset := ws.offset
	reqScroll := ws.scrollID
	tab := ws.tab
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		q, _ := json.Marshal(buildTodoListQuery(f, sec))
		raw, err := c.Board.ListTodos(ctx, map[string]any{
			"type":     1,
			"queries":  string(q),
			"offset":   reqOffset,
			"limit":    todoWorkspacePageSize,
			"scrollId": reqScroll,
		})
		if err != nil {
			ch <- todoListAsyncResult{
				tab:       tab,
				sec:       sec,
				appendPg:  appendPage,
				statusMsg: "Không tải được mới nhất · Đang xem bản đã đồng bộ",
				err:       err,
			}
			wakeUI()
			return
		}
		m := boardObject(decodeObject(raw))
		rows := objects(raw, "items", "todos", "todoList", "tasks", "list", "data_list")
		next := field(m, "scrollId")
		total := int(boardNumber(m, "totalItems", -1))
		parsed := make([]remoteTask, 0, len(rows))
		for _, row := range rows {
			t := parseTask(row)
			if t.id == "" || t.title == "" {
				continue
			}
			parsed = append(parsed, t)
		}
		hasMore := len(rows) > 0 && (total > reqOffset+len(rows) || (total < 0 && len(rows) >= todoWorkspacePageSize))
		ch <- todoListAsyncResult{
			tab:      tab,
			sec:      sec,
			appendPg: appendPage,
			tasks:    parsed,
			nextID:   next,
			hasMore:  hasMore,
		}
		wakeUI()
	}()
}

func (ws *todoWorkspaceState) verifySync() {
	if online == nil || online.c == nil {
		notice("Zalo To-Do cần kết nối tài khoản")
		return
	}
	ws.loading = true
	ch := make(chan todoActionAsyncResult, 1)
	ws.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	snap := currentAccountTodoCache()
	go func() {
		up, del, err := verifyAccountTodos(ctx, c, snap)
		if err != nil {
			ch <- todoActionAsyncResult{err: "Không đồng bộ được Zalo To-Do"}
		} else {
			ch <- todoActionAsyncResult{
				notice: fmt.Sprintf("Đã đồng bộ (%d cập nhật, %d đã xóa)", up, del),
				reload: true,
				apply: func() {
					persistAccountTodoCache(func(dst *accountTodoCache) { *dst = *snap })
				},
			}
		}
		wakeUI()
	}()
}

func (ws *todoWorkspaceState) mutateStatus(t remoteTask, status int64) {
	if online == nil || online.c == nil {
		updated := t
		updated.status = status
		updated.updated = taskNowMS()
		persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
		ws.reload(false)
		notice("Đã cập nhật trạng thái công việc")
		return
	}
	ch := make(chan todoActionAsyncResult, 1)
	ws.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		_, err := c.Board.UpdateTodoStatus(ctx, map[string]any{
			"id":     t.id,
			"status": status,
			"imei":   c.Session().IMEI,
		})
		if err != nil {
			msg := "Không cập nhật được trạng thái công việc"
			var applyFn func()
			if m, notFound, ok := taskErrorMessage("status", err); ok {
				msg = m
				if notFound {
					applyFn = func() { persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(t.id) }) }
				}
			}
			ch <- todoActionAsyncResult{err: msg, apply: applyFn}
			wakeUI()
			return
		}
		me := c.SelfID()
		ch <- todoActionAsyncResult{
			notice: "Đã cập nhật trạng thái công việc",
			reload: true,
			apply: func() {
				updated := t
				updated.status = status
				updated.updated = taskNowMS()
				updated.assignees = slices.Clone(t.assignees)
				for i, p := range updated.assignees {
					if p.uid == me {
						updated.assignees[i].status = status
					}
				}
				persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
				appendTodoComment(t.id, "Hệ thống", "Trạng thái đổi sang "+taskStatus(status), true)
			},
		}
		wakeUI()
	}()
}

func (ws *todoWorkspaceState) remindTask(t remoteTask) {
	if online == nil || online.c == nil {
		notice("Cần kết nối tài khoản để nhắc việc")
		return
	}
	ch := make(chan todoActionAsyncResult, 1)
	ws.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		_, err := c.Board.DingTodo(ctx, map[string]any{"taskIds": []model.ID{t.id}})
		if err != nil {
			msg := "Không gửi được lời nhắc"
			var applyFn func()
			if m, notFound, ok := taskErrorMessage("ding", err); ok {
				msg = m
				if notFound {
					applyFn = func() { persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(t.id) }) }
				}
			}
			ch <- todoActionAsyncResult{err: msg, apply: applyFn}
		} else {
			ch <- todoActionAsyncResult{
				notice: "Đã gửi lời nhắc cập nhật",
				reload: true,
				apply: func() {
					updated := t
					updated.dingTimes++
					persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
					appendTodoComment(t.id, "Hệ thống", "Đã gửi lời nhắc cập nhật", true)
				},
			}
		}
		wakeUI()
	}()
}

func (ws *todoWorkspaceState) ackRemindTask(t remoteTask) {
	if online == nil || online.c == nil {
		return
	}
	ch := make(chan todoActionAsyncResult, 1)
	ws.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		_, err := c.Board.AckDingTodo(ctx, map[string]any{"taskIds": []model.ID{t.id}})
		if err != nil {
			msg := "Không xác nhận được lời nhắc"
			if m, _, ok := taskErrorMessage("ack", err); ok {
				msg = m
			}
			ch <- todoActionAsyncResult{err: msg}
		} else {
			ch <- todoActionAsyncResult{
				notice: "Đã xác nhận lời nhắc",
				reload: true,
				apply: func() {
					updated := t
					updated.dingTimes = 0
					persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
				},
			}
		}
		wakeUI()
	}()
}

func (ws *todoWorkspaceState) deleteTaskConfirmed(t remoteTask) {
	confirm("Xóa công việc?", t.title+"\nNgười tham gia cũng sẽ thấy thay đổi.", func() {
		if online == nil || online.c == nil {
			persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(t.id) })
			todoModals.preview.open = false
			ws.reload(false)
			notice("Đã xóa công việc")
			return
		}
		ch := make(chan todoActionAsyncResult, 1)
		ws.actionCh = ch
		ctx := todoAsyncCtx()
		c := online.c
		go func() {
			_, err := c.Board.DeleteTodo(ctx, map[string]any{"id": t.id})
			if err != nil {
				msg := "Không xóa được công việc"
				var applyFn func()
				if m, notFound, ok := taskErrorMessage("delete", err); ok {
					msg = m
					if notFound {
						applyFn = func() { persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(t.id) }) }
					}
				}
				ch <- todoActionAsyncResult{err: msg, apply: applyFn}
			} else {
				ch <- todoActionAsyncResult{
					notice: "Đã xóa công việc",
					reload: true,
					apply: func() {
						persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(t.id) })
						if todoModals.preview.open && todoModals.preview.id == t.id {
							todoModals.preview.open = false
						}
					},
				}
			}
			wakeUI()
		}()
	})
}

func todoWorkspacePoll() bool {
	changed := false
	if todoWS.listCh != nil {
		select {
		case res := <-todoWS.listCh:
			todoWS.listCh = nil
			todoWS.loading = false
			todoWS.loaded = true
			if res.tab == todoWS.tab && res.sec == todoWS.sec {
				if res.err == nil {
					nowMS := taskNowMS()
					persistAccountTodoCache(func(cache *accountTodoCache) {
						for _, t := range res.tasks {
							cache.upsert(t)
						}
						cache.SyncedAt = nowMS
					})
					if res.appendPg {
						seen := map[model.ID]bool{}
						for _, t := range todoWS.tasks {
							seen[t.id] = true
						}
						for _, t := range res.tasks {
							if !seen[t.id] {
								todoWS.tasks = append(todoWS.tasks, t)
							}
						}
					} else {
						todoWS.tasks = res.tasks
					}
					todoWS.offset = len(todoWS.tasks)
					todoWS.scrollID = res.nextID
					todoWS.hasMore = res.hasMore
					todoWS.statusMsg = ""
				} else {
					if !res.appendPg {
						cached := currentAccountTodoCache().filter(todoWS.activeFilter(), res.sec, todoSelfID(), taskNowMS())
						if len(cached) > 0 {
							todoWS.tasks = cached
						}
					}
					todoWS.statusMsg = res.statusMsg
					todoWS.hasMore = false
				}
			}
			changed = true
		default:
		}
	}
	if todoWS.actionCh != nil {
		select {
		case res := <-todoWS.actionCh:
			todoWS.actionCh = nil
			todoWS.loading = false
			if res.apply != nil {
				res.apply()
			}
			if res.err != "" {
				todoWS.statusMsg = res.err
				notice(res.err)
			} else if res.notice != "" {
				notice(res.notice)
			}
			if res.reload {
				todoWS.reload(false)
			}
			changed = true
		default:
		}
	}
	// Poll TODO_PREVIEW
	if todoModals.preview.detailCh != nil {
		select {
		case res := <-todoModals.preview.detailCh:
			todoModals.preview.detailCh = nil
			todoModals.preview.loading = false
			if res.notFound {
				persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(res.id) })
			}
			if todoModals.preview.open && todoModals.preview.id == res.id {
				if res.err != "" {
					todoModals.preview.errMsg = res.err
				} else {
					todoModals.preview.task = res.task
					todoModals.preview.errMsg = ""
					persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(res.task) })
				}
			}
			changed = true
		default:
		}
	}
	if todoModals.preview.actionCh != nil {
		select {
		case res := <-todoModals.preview.actionCh:
			todoModals.preview.actionCh = nil
			todoModals.preview.busy = false
			if res.apply != nil {
				res.apply()
			}
			if res.err != "" {
				todoModals.preview.errMsg = res.err
			} else if res.notice != "" {
				notice(res.notice)
			}
			if res.reload {
				todoWS.reload(false)
			}
			changed = true
		default:
		}
	}
	// Poll TODO_EDITOR
	if todoModals.editor.membersCh != nil {
		select {
		case res := <-todoModals.editor.membersCh:
			todoModals.editor.membersCh = nil
			todoModals.editor.peoplePool = res.members
			todoModals.editor.peopleLoaded = true
			changed = true
		default:
		}
	}
	if todoModals.editor.actionCh != nil {
		select {
		case res := <-todoModals.editor.actionCh:
			todoModals.editor.actionCh = nil
			todoModals.editor.busy = false
			if res.apply != nil {
				res.apply()
			}
			if res.err != "" {
				todoModals.editor.errMsg = res.err
			} else {
				todoModals.editor.open = false
				if res.notice != "" {
					notice(res.notice)
				}
				todoWS.reload(false)
			}
			changed = true
		default:
		}
	}
	// Poll BROADCAST_COMPOSE
	if todoModals.broadcast.progressCh != nil {
		for {
			select {
			case res := <-todoModals.broadcast.progressCh:
				changed = true
				if res.done {
					todoModals.broadcast.progressCh = nil
					todoModals.broadcast.sending = false
					if res.failed == 0 {
						todoModals.broadcast.open = false
						notice(fmt.Sprintf("Đã gửi tin đồng thời tới %d hội thoại", res.sent))
					} else {
						todoModals.broadcast.errMsg = fmt.Sprintf("Đã gửi %d/%d (%d lỗi: %s)", res.sent, res.total, res.failed, res.lastErr)
					}
					goto doneBroadcast
				} else {
					todoModals.broadcast.progressText = fmt.Sprintf("Đang gửi %d/%d...", res.sent+res.failed, res.total)
				}
			default:
				goto doneBroadcast
			}
		}
	}
doneBroadcast:
	// Also drain bizModal async updates cleanly so overlays stay responsive even if only todoWorkspacePoll runs.
	if bizModalPoll() {
		changed = true
	}
	return changed
}

// ============================================================================
// Drawing Docked Left 344px Workspace (To-Do .todo-view OR Starred STAR_TAB)
// ============================================================================

func (ws *todoWorkspaceState) addHit(r shellRect, id string, fn func(mx, my int)) {
	ws.hits = append(ws.hits, todoHit{r: r, id: id, onClick: fn})
}

func (ws *todoWorkspaceState) filteredTasks() []remoteTask {
	q := strings.ToLower(strings.TrimSpace(ws.searchQuery))
	me := todoSelfID()
	nowMS := taskNowMS()
	f := ws.activeFilter()
	out := make([]remoteTask, 0, len(ws.tasks))
	for _, t := range ws.tasks {
		if ws.sec == taskSectionOverdue && !taskMatchesTabAndSection(t, f, ws.sec, me, nowMS) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(t.title + " " + t.description + " " + taskNames(t.assignees))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func drawTodoWorkspace(x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	ws := todoWS
	ws.bounds = shellRect{X: x, Y: y, W: w, H: h}
	ws.hits = ws.hits[:0]
	ws.popHits = ws.popHits[:0]

	if ws.mode == todoModeStarred {
		ws.drawStarredSidebar(x, y, w, h)
		return
	}
	ws.drawTasksSidebar(x, y, w, h)
}

func (ws *todoWorkspaceState) drawTasksSidebar(x, y, w, h int) {
	p := theme
	tdFill(x, y, w, h, p.subtle)
	tdFill(x+w-1, y, 1, h, p.line)

	// 1. Header bar (.todo-header-container, 52px)
	hdrH := 52
	tdFill(x, y, w-1, hdrH, p.bg)
	tdStr(x+14, y+hdrH/2, pcFont18, "Zalo To-Do", p.fg, 1)
	betaX := x + 14 + tdWidth("Zalo To-Do", pcFont18, 1) + 8
	tdBox(betaX, y+hdrH/2-9, 36, 18, 4, p.btnTonal)
	tdCenter(betaX+18, y+hdrH/2, 10, "BETA", p.accent, 1)

	// Right header icons: [Search] [Sync] [Summary Chart] [+ Create]
	iconBtns := []struct {
		id, icon string
		on       bool
		fn       func(int, int)
	}{
		{"hdr:create", "AddTodo_24_Line", false, func(int, int) { openTodoEditorForThread(selected, inbox.Message{}) }},
		{"hdr:summary", "summary-bar-chart-2", ws.showSummary, func(int, int) { ws.showSummary = !ws.showSummary }},
		{"hdr:sync", "icon-outline-sync", ws.loading, func(int, int) { ws.verifySync() }},
		{"hdr:back", "Close_24_Line", false, func(int, int) {
			if switchMainNavTab != nil {
				switchMainNavTab("messages")
			}
		}},
	}
	bx := x + w - 12
	for _, btn := range iconBtns {
		bx -= 28
		r := shellRect{X: bx, Y: y + (hdrH-28)/2, W: 28, H: 28}
		if btn.on {
			tdBox(r.X, r.Y, r.W, r.H, 14, p.btnTonal)
		} else if ws.hoverID == btn.id {
			tdBox(r.X, r.Y, r.W, r.H, 14, p.hover)
		}
		icColor := p.iconPrimary
		if btn.on {
			icColor = p.accent
		}
		tdIco(btn.icon, r.cx(), r.cy(), 18, icColor)
		ws.addHit(r, btn.id, btn.fn)
		bx -= 4
	}

	curY := y + hdrH

	// Optional weekly summary strip (.fa-pie-chart toggle)
	if ws.showSummary {
		sumH := 56
		tdFill(x, curY, w-1, sumH, p.bg)
		tdBox(x+12, curY+4, w-25, sumH-10, 6, p.infoBg)
		cache := currentAccountTodoCache()
		me := todoSelfID()
		nowMS := taskNowMS()
		u0, o0, d0 := cache.counts(taskFilters[0], me, nowMS)
		u1, o1, d1 := cache.counts(taskFilters[1], me, nowMS)
		tdStr(x+22, curY+17, pcFont12, "Tổng kết tuần · Zalo To-Do", p.accent, 1)
		tdStr(x+22, curY+35, pcFont12, fmt.Sprintf("Chưa xong: %d  ·  Quá hạn: %d  ·  Đã xong: %d", u0+u1, o0+o1, d0+d1), p.fg, 0)
		curY += sumH
	}

	// 2. Search bar (44px)
	tdFill(x, curY, w-1, 44, p.bg)
	sr := shellRect{X: x + 12, Y: curY + 6, W: w - 25, H: 32}
	ws.searchRect = sr
	sbg := p.field
	if ws.searchFocused {
		sbg = p.fieldFocus
	}
	tdBox(sr.X, sr.Y, sr.W, sr.H, 16, sbg)
	if ws.searchFocused {
		tdStroke(sr.X, sr.Y, sr.W, sr.H, 16, p.inputFocusBorder)
	}
	tdIco("todo-search", sr.X+16, sr.cy(), 16, p.sub)
	displayQ := ws.searchQuery + ws.searchPreedit
	if displayQ == "" {
		tdStr(sr.X+30, sr.cy(), pcFontSmall, "Tìm công việc...", p.soft, 0)
	} else {
		tdStr(sr.X+30, sr.cy(), pcFontSmall, tdTrim(displayQ, sr.W-56, pcFontSmall, 0), p.fg, 0)
		clr := shellRect{X: sr.right() - 26, Y: sr.Y + 4, W: 22, H: 24}
		tdIco("solid-close", clr.cx(), clr.cy(), 14, p.sub)
		ws.addHit(clr, "search:clear", func(int, int) {
			ws.searchQuery = ""
			ws.searchPreedit = ""
		})
	}
	ws.addHit(sr, "search:box", func(int, int) {
		ws.searchFocused = true
		ws.filterPopOpen = false
	})
	curY += 44

	// 3. Top 3 Tabs: TÔI GIAO | CẦN LÀM | THEO DÕI (.todo-tab)
	tabH := 40
	tdFill(x, curY, w-1, tabH, p.subtle)
	tabLabels := [3]string{"TÔI GIAO", "CẦN LÀM", "THEO DÕI"}
	cache := currentAccountTodoCache()
	me := todoSelfID()
	nowMS := taskNowMS()
	tabW := (w - 1) / 3
	for i := 0; i < 3; i++ {
		i := i
		tx := x + i*tabW
		tw := tabW
		if i == 2 {
			tw = w - 1 - 2*tabW
		}
		tr := shellRect{X: tx, Y: curY, W: tw, H: tabH}
		active := ws.tab == i
		if active {
			tdBox(tr.X+2, tr.Y+2, tr.W-4, tr.H-2, 6, p.bg)
			tdFill(tr.X+2, tr.bottom()-2, tr.W-4, 2, p.accent)
		} else if ws.hoverID == fmt.Sprintf("tab:%d", i) {
			tdBox(tr.X+2, tr.Y+2, tr.W-4, tr.H-4, 6, p.hover)
		}
		undone, overdue, _ := cache.counts(taskFilters[i], me, nowMS)
		ink := p.tabText
		st := 0
		if active {
			ink = p.accent
			st = 1
		}
		lblX := tr.cx()
		if undone > 0 {
			lblX -= 10
		}
		tdCenter(lblX, tr.cy(), pcFont12, tabLabels[i], ink, st)
		if undone > 0 {
			badgeStr := fmt.Sprintf("%d", undone)
			if undone > 99 {
				badgeStr = "99+"
			}
			bw := max(16, tdWidth(badgeStr, 10, 1)+8)
			bxBadge := lblX + tdWidth(tabLabels[i], pcFont12, st)/2 + 4
			if bxBadge+bw > tr.right()-2 {
				bxBadge = tr.right() - bw - 2
			}
			bgB := p.btnTonal
			fgB := p.accent
			if overdue > 0 {
				bgB = p.badgeRed
				fgB = white
			}
			tdBox(bxBadge, tr.cy()-8, bw, 16, 8, bgB)
			tdCenter(bxBadge+bw/2, tr.cy(), 10, badgeStr, fgB, 1)
		}
		ws.addHit(tr, fmt.Sprintf("tab:%d", i), func(int, int) {
			if ws.tab != i {
				ws.tab = i
				ws.sec = taskSectionDoing
				ws.filterPopOpen = false
				ws.reload(false)
			}
		})
	}
	curY += tabH

	// 4. Sub-tab pill bar OR .todo-filter-title-back header strip (38px)
	subH := 38
	tdFill(x, curY, w-1, subH, p.bg)
	tdFill(x, curY+subH-1, w-1, 1, p.lightLine)
	isExtraFilter := ws.sec == taskSectionOverdue || ws.sec == taskSectionNotReceived || ws.sec == taskSectionReceived
	if isExtraFilter {
		backR := shellRect{X: x + 8, Y: curY + 5, W: 28, H: 28}
		if ws.hoverID == "filter:back" {
			tdBox(backR.X, backR.Y, backR.W, backR.H, 14, p.hover)
		}
		tdIco("Chevron_Left_24_Line", backR.cx(), backR.cy(), 18, p.fg)
		ws.addHit(backR, "filter:back", func(int, int) {
			ws.sec = taskSectionDoing
			ws.filterPopOpen = false
			ws.reload(false)
		})
		filterName := ws.sec.label()
		if ws.sec == taskSectionReceived {
			filterName = "Đang làm"
		}
		tdStr(x+40, curY+subH/2, pcFontSmall, "Lọc: "+filterName, p.fg, 1)
	} else {
		pills := []struct {
			sec   taskSection
			label string
		}{
			{taskSectionDoing, "Chưa xong"},
			{taskSectionDone, "Đã xong"},
		}
		px := x + 10
		for _, pl := range pills {
			pl := pl
			pw := tdWidth(pl.label, pcFont12, 1) + 20
			pr := shellRect{X: px, Y: curY + 6, W: pw, H: 26}
			active := ws.sec == pl.sec
			if active {
				tdBox(pr.X, pr.Y, pr.W, pr.H, 13, p.btnTonal)
				tdCenter(pr.cx(), pr.cy(), pcFont12, pl.label, p.accent, 1)
			} else {
				if ws.hoverID == fmt.Sprintf("sub:%d", pl.sec) {
					tdBox(pr.X, pr.Y, pr.W, pr.H, 13, p.hover)
				}
				tdCenter(pr.cx(), pr.cy(), pcFont12, pl.label, p.sub, 0)
			}
			ws.addHit(pr, fmt.Sprintf("sub:%d", pl.sec), func(int, int) {
				ws.filterPopOpen = false
				if ws.sec != pl.sec {
					ws.sec = pl.sec
					ws.reload(false)
				}
			})
			px += pw + 6
		}
	}
	// Right-aligned #todo-list-more filter dropdown button
	fBtnW := 78
	fBtn := shellRect{X: x + w - fBtnW - 10, Y: curY + 6, W: fBtnW, H: 26}
	ws.filterBtnRect = fBtn
	fBg := p.subtle
	fFg := p.sub
	if ws.filterPopOpen || isExtraFilter {
		fBg = p.btnTonal
		fFg = p.accent
	} else if ws.hoverID == "filter:more" {
		fBg = p.hover
	}
	tdBox(fBtn.X, fBtn.Y, fBtn.W, fBtn.H, 13, fBg)
	tdIco("filter", fBtn.X+14, fBtn.cy(), 13, fFg)
	tdStr(fBtn.X+24, fBtn.cy(), pcFont12, "Bộ lọc", fFg, 1)
	tdIco("Chevron_Down_24_Line", fBtn.right()-11, fBtn.cy(), 12, fFg)
	ws.addHit(fBtn, "filter:more", func(int, int) {
		ws.filterPopOpen = !ws.filterPopOpen
	})
	curY += subH

	// Status banner (offline / sync error)
	if ws.statusMsg != "" {
		stH := 28
		tdFill(x, curY, w-1, stH, p.warnBg)
		tdStr(x+12, curY+stH/2, pcFont12, tdTrim(ws.statusMsg, w-24, pcFont12, 0), p.warning, 0)
		curY += stH
	}

	// 5. Scrollable .td-item-v3 Task Cards List
	listTop := curY
	listH := max(0, y+h-listTop)
	ws.viewH = listH
	items := ws.filteredTasks()

	tdClipPush(x, listTop, w-1, listH)
	if len(items) == 0 {
		// Empty state card (.td-empty-container)
		cardW := w - 32
		cardH := 196
		cx := x + 16
		cy := listTop + 28
		tdBox(cx, cy, cardW, cardH, 8, p.bg)
		tdStroke(cx, cy, cardW, cardH, 8, p.borderSubtle)
		tdCircle(cx+cardW/2-26, cy+20, 52, p.infoBg)
		tdIco("Todo_32_Line", cx+cardW/2, cy+46, 28, p.accent)
		emptyTitle := "Chưa có công việc nào"
		if ws.loading {
			emptyTitle = "Đang tải công việc..."
		} else if ws.searchQuery != "" {
			emptyTitle = "Không tìm thấy công việc phù hợp"
		}
		tdCenter(cx+cardW/2, cy+96, pcFontBody, emptyTitle, p.fg, 1)
		tdCenter(cx+cardW/2, cy+118, pcFont12, "Giao việc và theo dõi tiến độ ngay trên Zalo", p.sub, 0)
		ctaR := shellRect{X: cx + (cardW-132)/2, Y: cy + 142, W: 132, H: 34}
		ctaBg := p.btnTonal
		if ws.hoverID == "empty:create" {
			ctaBg = p.btnTonalHover
		}
		tdBox(ctaR.X, ctaR.Y, ctaR.W, ctaR.H, 6, ctaBg)
		tdCenter(ctaR.cx(), ctaR.cy(), pcFontSmall, "+ Giao việc mới", p.btnTonalFG, 1)
		ws.addHit(ctaR, "empty:create", func(int, int) {
			openTodoEditorForThread(selected, inbox.Message{})
		})
		ws.contentH = cardH + 56
	} else {
		iy := listTop + 8 - ws.scrollY
		for idx, t := range items {
			t := t
			cardH := ws.measureTaskCard(t, w-24)
			cardR := shellRect{X: x + 10, Y: iy, W: w - 22, H: cardH}
			if cardR.bottom() >= listTop && cardR.Y < listTop+listH {
				ws.drawTaskCard(cardR, idx, t, me, nowMS, listTop, listTop+listH)
			}
			iy += cardH + 8
		}
		if ws.loading && ws.hasMore {
			tdCenter(x+(w-1)/2, iy+16, pcFont12, "Đang tải thêm...", p.sub, 0)
			iy += 32
		}
		ws.contentH = (iy - (listTop - ws.scrollY)) + 12
		// Infinite scroll trigger (P5C-24)
		if ws.hasMore && !ws.loading && ws.contentH > ws.viewH && ws.scrollY >= ws.contentH-ws.viewH-120 {
			ws.reload(true)
		}
	}
	tdClipPop()

	if ws.contentH > ws.viewH {
		tdScrollbar(x+w-7, listTop+4, max(20, listH-8), ws.contentH, ws.viewH, ws.scrollY)
	}

	// 6. Anchored #todo-list-more filter popover (rendered above list)
	if ws.filterPopOpen {
		ws.drawFilterPopover(x, w)
	}
}

func (ws *todoWorkspaceState) measureTaskCard(t remoteTask, cardW int) int {
	h := 12 + 20 // top pad + title
	if strings.TrimSpace(t.description) != "" {
		lines := tdWrap(t.description, cardW-56, pcFontSmall, 0, 2)
		h += len(lines)*17 + 4
	} else if len(t.assignees) > 0 {
		h += 18
	}
	h += 28 + 10 // footer pill/status row + bottom pad
	return max(82, h)
}

func (ws *todoWorkspaceState) drawTaskCard(r shellRect, idx int, t remoteTask, me model.ID, nowMS int64, clipTop, clipBot int) {
	p := theme
	cardID := fmt.Sprintf("task:%s", t.id)
	hovered := ws.hoverID == cardID || strings.HasPrefix(ws.hoverID, cardID+":")
	st := taskEffectiveStatus(t, me)
	isDone := st == taskStatusDone
	perms := taskPermissionsFor(t, me)

	bg := p.bg
	if hovered {
		bg = p.hover
	}
	tdBox(r.X, r.Y, r.W, r.H, 6, bg)
	tdStroke(r.X, r.Y, r.W, r.H, 6, p.borderSubtle)

	// Left column (38px): Assignee avatar + "+N" count circle -> hover morphs into check icon
	avaR := shellRect{X: r.X + 10, Y: r.Y + 12, W: 30, H: 30}
	showCheck := (hovered && (perms.canComplete || perms.canReopen)) || isDone
	if showCheck {
		chkColor := p.sub
		chkIcon := "icn-todo-list-checkbox-empty"
		if isDone {
			chkColor = p.success
			chkIcon = "icn-todo-list-checkbox-checked"
		} else if ws.hoverID == cardID+":check" {
			chkColor = p.accent
		}
		tdIco(chkIcon, avaR.cx(), avaR.cy(), 24, chkColor)
		if perms.canComplete || perms.canReopen {
			ws.addHit(clipRectY(avaR, clipTop, clipBot), cardID+":check", func(int, int) {
				if isDone {
					ws.mutateStatus(t, taskStatusDoing)
				} else {
					ws.mutateStatus(t, taskStatusDone)
				}
			})
		}
	} else {
		uid := t.creator
		if len(t.assignees) > 0 {
			uid = t.assignees[0].uid
		}
		name := taskPersonName(uid)
		if todoCanDraw() {
			drawMemberAvatar(taskPersonSlot(uid), uid.String(), name, "", avaR.X, avaR.Y, 30)
		}
		if len(t.assignees) > 1 {
			badge := fmt.Sprintf("+%d", len(t.assignees)-1)
			tdCircle(avaR.X+14, avaR.Y+16, 16, p.bg)
			tdCircle(avaR.X+15, avaR.Y+17, 14, p.btnTonal)
			tdCenter(avaR.X+22, avaR.Y+24, 9, badge, p.accent, 1)
		}
	}

	// Right column: title + 2-line description + due pill + inline action + hover quick icons
	textX := r.X + 48
	textW := r.W - 58
	titleMaxW := textW
	if hovered {
		titleMaxW = max(80, textW-76)
	}
	titleInk := p.fg
	if isDone {
		titleInk = p.sub
	}
	tdStr(textX, r.Y+20, pcFontBody, tdTrim(t.title, titleMaxW, pcFontBody, 1), titleInk, 1)

	descY := r.Y + 36
	if strings.TrimSpace(t.description) != "" {
		lines := tdWrap(t.description, textW, pcFontSmall, 0, 2)
		for i, ln := range lines {
			tdStr(textX, descY+i*17+6, pcFontSmall, ln, p.sub, 0)
		}
		descY += len(lines)*17 + 6
	} else if len(t.assignees) > 0 {
		tdStr(textX, descY+6, pcFont12, tdTrim("Giao cho: "+taskNames(t.assignees), textW, pcFont12, 0), p.sub, 0)
		descY += 18
	}

	// Footer row: Due-date pill (.time-expired red if overdue) + .ding badge + inline status button
	footY := r.bottom() - 28
	curX := textX
	if t.due > 0 {
		overdue := !isDone && t.due < nowMS
		dueStr := time.UnixMilli(t.due).In(time.Local).Format("15:04 02/01")
		if overdue {
			dueStr = "Quá hạn · " + dueStr
		}
		pillW := min(textW-72, tdWidth(dueStr, pcFont12, 0)+16)
		pillBg := p.subtle
		pillFg := p.sub
		if overdue {
			pillBg = p.errBg
			pillFg = p.err
		}
		tdBox(curX, footY, pillW, 20, 4, pillBg)
		tdStr(curX+8, footY+10, pcFont12, tdTrim(dueStr, pillW-12, pcFont12, 0), pillFg, 0)
		curX += pillW + 6
	}
	if t.dingTimes > 0 && !isDone && curX+52 < r.right()-82 {
		dingStr := fmt.Sprintf("Nhắc %dx", t.dingTimes)
		dw := tdWidth(dingStr, 11, 1) + 12
		tdBox(curX, footY, dw, 20, 4, p.warnBg)
		tdCenter(curX+dw/2, footY+10, 11, dingStr, p.warning, 1)
	}

	// Inline status action button (.todo-status-button-v3)
	var btnLabel string
	var btnFn func(int, int)
	switch {
	case perms.canAccept:
		btnLabel = "Nhận việc"
		btnFn = func(int, int) { ws.mutateStatus(t, taskStatusDoing) }
	case perms.canComplete:
		btnLabel = "Hoàn thành"
		btnFn = func(int, int) { ws.mutateStatus(t, taskStatusDone) }
	case perms.canRemind:
		btnLabel = "Nhắc lại"
		btnFn = func(int, int) { ws.remindTask(t) }
	}
	if btnLabel != "" {
		bw := tdWidth(btnLabel, pcFont12, 1) + 16
		br := shellRect{X: r.right() - bw - 8, Y: footY - 1, W: bw, H: 22}
		bBg := p.btnTonal
		if ws.hoverID == cardID+":act" {
			bBg = p.btnTonalHover
		}
		tdBox(br.X, br.Y, br.W, br.H, 4, bBg)
		tdCenter(br.cx(), br.cy(), pcFont12, btnLabel, p.btnTonalFG, 1)
		ws.addHit(clipRectY(br, clipTop, clipBot), cardID+":act", btnFn)
	}

	// Hover quick actions (.td-more-actions: edit / remind / delete)
	if hovered {
		ax := r.right() - 6
		if perms.canDelete {
			ax -= 24
			dr := shellRect{X: ax, Y: r.Y + 8, W: 22, H: 22}
			if ws.hoverID == cardID+":del" {
				tdBox(dr.X, dr.Y, dr.W, dr.H, 4, p.btnDangerTonal)
			}
			tdIco("outline-trash", dr.cx(), dr.cy(), 14, p.err)
			ws.addHit(clipRectY(dr, clipTop, clipBot), cardID+":del", func(int, int) { ws.deleteTaskConfirmed(t) })
			ax -= 2
		}
		if perms.canRemind {
			ax -= 24
			rrBtn := shellRect{X: ax, Y: r.Y + 8, W: 22, H: 22}
			if ws.hoverID == cardID+":ding" {
				tdBox(rrBtn.X, rrBtn.Y, rrBtn.W, rrBtn.H, 4, p.btnTonal)
			}
			tdIco("icn_todo_list_menu_ping", rrBtn.cx(), rrBtn.cy(), 14, p.accent)
			ws.addHit(clipRectY(rrBtn, clipTop, clipBot), cardID+":ding", func(int, int) { ws.remindTask(t) })
			ax -= 2
		}
		if perms.canEdit {
			ax -= 24
			er := shellRect{X: ax, Y: r.Y + 8, W: 22, H: 22}
			if ws.hoverID == cardID+":edit" {
				tdBox(er.X, er.Y, er.W, er.H, 4, p.tileHover)
			}
			tdIco("icn-todo-list-edit", er.cx(), er.cy(), 14, p.fg)
			ws.addHit(clipRectY(er, clipTop, clipBot), cardID+":edit", func(int, int) { openTodoEditorModal(t, -1) })
		}
	}

	// Base card click opens 662x543 TODO_PREVIEW modal (pushed BEFORE action hits? No, click iterates reverse!
	// So add base hit FIRST? Wait — we already added action hits above; insert base hit at front of this card's range
	// OR check reverse: last added wins! So insert base card hit BEFORE action hits -> let's prepend base hit cleanly!)
	baseHit := todoHit{
		r:       clipRectY(r, clipTop, clipBot),
		id:      cardID,
		onClick: func(int, int) { openTodoPreviewModal(t.id) },
	}
	// Put baseHit before the sub-buttons we just added for this card so sub-buttons win on reverse iteration.
	insertAt := len(ws.hits)
	for insertAt > 0 && strings.HasPrefix(ws.hits[insertAt-1].id, cardID+":") {
		insertAt--
	}
	ws.hits = slices.Insert(ws.hits, insertAt, baseHit)
}

func (ws *todoWorkspaceState) drawFilterPopover(sidebarX, sidebarW int) {
	p := theme
	popW := 184
	popH := 124
	px := min(sidebarX+sidebarW-popW-8, max(sidebarX+8, ws.filterBtnRect.right()-popW))
	py := ws.filterBtnRect.bottom() + 4
	tdShadow(px, py, popW, popH, 8, shadowOverlay)
	tdBox(px, py, popW, popH, 8, p.bg)
	tdStroke(px, py, popW, popH, 8, p.border)

	opts := []struct {
		sec   taskSection
		label string
		icon  string
		color uint32
	}{
		{taskSectionOverdue, "Quá hạn", "Alert_24_Line", p.err},
		{taskSectionNotReceived, "Chưa nhận", "Clock_24_Line", p.warning},
		{taskSectionReceived, "Đang làm", "icn-todo-normal", p.accent},
	}
	for i, opt := range opts {
		opt := opt
		ir := shellRect{X: px + 6, Y: py + 6 + i*38, W: popW - 12, H: 34}
		id := fmt.Sprintf("fpop:%d", opt.sec)
		if ws.sec == opt.sec {
			tdBox(ir.X, ir.Y, ir.W, ir.H, 6, p.selected)
		} else if ws.hoverID == id {
			tdBox(ir.X, ir.Y, ir.W, ir.H, 6, p.hover)
		}
		tdIco(opt.icon, ir.X+18, ir.cy(), 16, opt.color)
		tdStr(ir.X+34, ir.cy(), pcFontSmall, opt.label, p.fg, 0)
		if ws.sec == opt.sec {
			tdIco("Check_24_Line", ir.right()-16, ir.cy(), 14, p.accent)
		}
		ws.popHits = append(ws.popHits, todoHit{
			r:  ir,
			id: id,
			onClick: func(int, int) {
				ws.sec = opt.sec
				ws.filterPopOpen = false
				ws.reload(false)
			},
		})
	}
}

// ============================================================================
// Docked STAR_TAB (Tin nhắn đánh dấu) Sidebar View
// ============================================================================

func (ws *todoWorkspaceState) drawStarredSidebar(x, y, w, h int) {
	p := theme
	tdFill(x, y, w, h, p.subtle)
	tdFill(x+w-1, y, 1, h, p.line)

	// Header (52px)
	hdrH := 52
	tdFill(x, y, w-1, hdrH, p.bg)
	tdIco("Star_24_Filled", x+22, y+hdrH/2, 20, p.warning)
	tdStr(x+38, y+hdrH/2, pcFont16, "Tin nhắn đánh dấu", p.fg, 1)
	closeR := shellRect{X: x + w - 38, Y: y + (hdrH-28)/2, W: 28, H: 28}
	if ws.hoverID == "star:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	ws.addHit(closeR, "star:close", func(int, int) {
		if switchMainNavTab != nil {
			switchMainNavTab("messages")
		}
	})

	// Search + Scope filter strip
	curY := y + hdrH
	tdFill(x, curY, w-1, 44, p.bg)
	sr := shellRect{X: x + 12, Y: curY + 6, W: w - 25, H: 32}
	ws.searchRect = sr
	tdBox(sr.X, sr.Y, sr.W, sr.H, 16, p.field)
	if ws.searchFocused {
		tdStroke(sr.X, sr.Y, sr.W, sr.H, 16, p.inputFocusBorder)
	}
	tdIco("Search_24_Line", sr.X+16, sr.cy(), 16, p.sub)
	dispQ := ws.searchQuery + ws.searchPreedit
	if dispQ == "" {
		tdStr(sr.X+30, sr.cy(), pcFontSmall, "Tìm tin nhắn đánh dấu...", p.soft, 0)
	} else {
		tdStr(sr.X+30, sr.cy(), pcFontSmall, tdTrim(dispQ, sr.W-52, pcFontSmall, 0), p.fg, 0)
	}
	ws.addHit(sr, "search:box", func(int, int) { ws.searchFocused = true })
	curY += 44

	// Filter pills: Tất cả | Hội thoại này
	tdFill(x, curY, w-1, 38, p.bg)
	tdFill(x, curY+37, w-1, 1, p.lightLine)
	allR := shellRect{X: x + 12, Y: curY + 6, W: 68, H: 26}
	curR := shellRect{X: x + 86, Y: curY + 6, W: 108, H: 26}
	if !ws.starScopeCurrent {
		tdBox(allR.X, allR.Y, allR.W, allR.H, 13, p.btnTonal)
		tdCenter(allR.cx(), allR.cy(), pcFont12, "Tất cả", p.accent, 1)
		tdCenter(curR.cx(), curR.cy(), pcFont12, "Hội thoại này", p.sub, 0)
	} else {
		tdCenter(allR.cx(), allR.cy(), pcFont12, "Tất cả", p.sub, 0)
		tdBox(curR.X, curR.Y, curR.W, curR.H, 13, p.btnTonal)
		tdCenter(curR.cx(), curR.cy(), pcFont12, "Hội thoại này", p.accent, 1)
	}
	ws.addHit(allR, "star:all", func(int, int) { ws.starScopeCurrent = false; ws.starScrollY = 0 })
	ws.addHit(curR, "star:cur", func(int, int) { ws.starScopeCurrent = true; ws.starScrollY = 0 })
	curY += 38

	allItems := loadStarredMessages()
	var activeThread model.ID
	if groups != nil && selected >= 0 && selected < len(groups.rows) {
		activeThread = groups.rows[selected].ID
	}
	q := strings.ToLower(strings.TrimSpace(ws.searchQuery))
	items := make([]starredMessageItem, 0, len(allItems))
	for _, it := range allItems {
		if ws.starScopeCurrent && activeThread != "" && it.ThreadID != activeThread {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.Text+" "+it.ThreadName+" "+it.SenderName), q) {
			continue
		}
		items = append(items, it)
	}

	listTop := curY
	listH := max(0, y+h-listTop)
	ws.starViewH = listH

	tdClipPush(x, listTop, w-1, listH)
	if len(items) == 0 {
		cw := w - 32
		cx := x + 16
		cy := listTop + 28
		tdBox(cx, cy, cw, 168, 8, p.bg)
		tdStroke(cx, cy, cw, 168, 8, p.borderSubtle)
		tdCircle(cx+cw/2-24, cy+20, 48, p.warnBg)
		tdIco("Star_24_Line", cx+cw/2, cy+44, 24, p.warning)
		tdCenter(cx+cw/2, cy+90, pcFontBody, "Chưa có tin nhắn đánh dấu", p.fg, 1)
		tdCenter(cx+cw/2, cy+114, pcFont12, "Đánh dấu tin nhắn quan trọng để xem nhanh", p.sub, 0)
		ws.starContentH = 210
	} else {
		iy := listTop + 8 - ws.starScrollY
		for idx, it := range items {
			it := it
			cardR := shellRect{X: x + 10, Y: iy, W: w - 22, H: 84}
			id := fmt.Sprintf("star:%d:%s", idx, it.MsgID)
			hovered := ws.hoverID == id || strings.HasPrefix(ws.hoverID, id+":")
			if cardR.bottom() >= listTop && cardR.Y < listTop+listH {
				bg := p.bg
				if hovered {
					bg = p.hover
				}
				tdBox(cardR.X, cardR.Y, cardR.W, cardR.H, 6, bg)
				tdStroke(cardR.X, cardR.Y, cardR.W, cardR.H, 6, p.borderSubtle)

				tdStr(cardR.X+12, cardR.Y+16, pcFontSmall, tdTrim(it.SenderName, cardR.W-96, pcFontSmall, 1), p.fg, 1)
				ts := time.UnixMilli(it.At).In(time.Local).Format("02/01 15:04")
				if it.At <= 0 {
					ts = time.UnixMilli(it.StarredAt).In(time.Local).Format("02/01 15:04")
				}
				tdEnd(cardR.right()-12, cardR.Y+16, 11, ts, p.soft, 0)

				lines := tdWrap(it.Text, cardR.W-24, pcFontSmall, 0, 2)
				for li, ln := range lines {
					tdStr(cardR.X+12, cardR.Y+36+li*17, pcFontSmall, ln, p.sub, 0)
				}
				if it.ThreadName != "" {
					tdStr(cardR.X+12, cardR.bottom()-12, 11, tdTrim("Từ: "+it.ThreadName, cardR.W-84, 11, 0), p.accent, 0)
				}

				baseHit := todoHit{
					r:  clipRectY(cardR, listTop, listTop+listH),
					id: id,
					onClick: func(int, int) {
						jumpToStarredItem(it)
					},
				}
				ws.hits = append(ws.hits, baseHit)

				if hovered {
					copyR := shellRect{X: cardR.right() - 56, Y: cardR.bottom() - 24, W: 22, H: 20}
					delR := shellRect{X: cardR.right() - 30, Y: cardR.bottom() - 24, W: 22, H: 20}
					tdIco("outline-copy", copyR.cx(), copyR.cy(), 14, p.sub)
					tdIco("outline-trash", delR.cx(), delR.cy(), 14, p.err)
					ws.addHit(clipRectY(copyR, listTop, listTop+listH), id+":copy", func(int, int) {
						if copyText(it.Text) {
							notice("Đã sao chép tin nhắn")
						}
					})
					ws.addHit(clipRectY(delR, listTop, listTop+listH), id+":del", func(int, int) {
						starMessageToggle(it.ThreadID, it.ThreadName, inbox.Message{ID: it.MsgID})
					})
				}
			}
			iy += 92
		}
		ws.starContentH = len(items)*92 + 16
	}
	tdClipPop()

	if ws.starContentH > ws.starViewH {
		tdScrollbar(x+w-7, listTop+4, max(20, listH-8), ws.starContentH, ws.starViewH, ws.starScrollY)
	}
}

func jumpToStarredItem(it starredMessageItem) {
	if groups == nil {
		return
	}
	for slot, r := range groups.rows {
		if r.ID == it.ThreadID {
			focusConversation(slot)
			if it.MsgID != "" {
				jumpMessage(slot, it.ThreadID, it.MsgID, it.Text)
			}
			return
		}
	}
	notice("Không tìm thấy hội thoại gốc")
}

// ============================================================================
// Docked Workspace Input Handlers (Click, Wheel, Hover, Key, TextInput, IME)
// ============================================================================

func todoWorkspaceClick(x, y int) bool {
	ws := todoWS
	if ws.filterPopOpen {
		for i := len(ws.popHits) - 1; i >= 0; i-- {
			if ws.popHits[i].contains(x, y) {
				if ws.popHits[i].onClick != nil {
					ws.popHits[i].onClick(x, y)
				}
				return true
			}
		}
		ws.filterPopOpen = false
		if ws.bounds.contains(x, y) {
			return true
		}
		return false
	}
	if !ws.bounds.contains(x, y) {
		ws.searchFocused = false
		return false
	}
	if !ws.searchRect.contains(x, y) {
		ws.searchFocused = false
	}
	for i := len(ws.hits) - 1; i >= 0; i-- {
		if ws.hits[i].contains(x, y) {
			if ws.hits[i].onClick != nil {
				ws.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func todoWorkspaceWheel(x, y, dy int) bool {
	ws := todoWS
	if !ws.bounds.contains(x, y) {
		return false
	}
	step := -dy * 36
	if ws.mode == todoModeStarred {
		maxS := max(0, ws.starContentH-ws.starViewH)
		ws.starScrollY = max(0, min(maxS, ws.starScrollY+step))
		return true
	}
	maxS := max(0, ws.contentH-ws.viewH)
	ws.scrollY = max(0, min(maxS, ws.scrollY+step))
	return true
}

func todoWorkspaceHover(x, y int) bool {
	ws := todoWS
	prev := ws.hoverID
	ws.hoverID = ""
	if ws.filterPopOpen {
		for i := len(ws.popHits) - 1; i >= 0; i-- {
			if ws.popHits[i].contains(x, y) {
				ws.hoverID = ws.popHits[i].id
				return ws.hoverID != prev
			}
		}
	}
	if ws.bounds.contains(x, y) {
		for i := len(ws.hits) - 1; i >= 0; i-- {
			if ws.hits[i].contains(x, y) {
				ws.hoverID = ws.hits[i].id
				break
			}
		}
	}
	return ws.hoverID != prev
}

func todoWorkspaceKey(code int, mods uint16) bool {
	ws := todoWS
	if code == 27 { // Esc
		if ws.filterPopOpen {
			ws.filterPopOpen = false
			return true
		}
		if ws.searchPreedit != "" {
			ws.searchPreedit = ""
			return true
		}
		if ws.searchFocused {
			ws.searchFocused = false
			return true
		}
		return false
	}
	if !ws.searchFocused {
		return false
	}
	ctrl := mods&0x00C0 != 0
	if ctrl && (code == 'v' || code == 'V') {
		ws.searchQuery += sanitizeSingleLine(clipboard())
		return true
	}
	if code == 8 { // Backspace
		ws.searchPreedit = ""
		ws.searchQuery = popLastRune(ws.searchQuery)
		return true
	}
	return false
}

func todoWorkspaceTextInput(text string) bool {
	ws := todoWS
	if !ws.searchFocused || text == "" {
		return false
	}
	ws.searchPreedit = ""
	ws.searchQuery += sanitizeSingleLine(text)
	return true
}

func todoWorkspaceSetComposition(text string) bool {
	if !todoWS.searchFocused {
		return false
	}
	return setPlainComposition(&todoWS.searchPreedit, text)
}

func todoWorkspaceActiveTextRect() (rect, bool) {
	if !todoWS.searchFocused || todoWS.searchRect.W <= 0 {
		return rect{}, false
	}
	r := todoWS.searchRect
	cx := r.X + 30 + min(r.W-52, tdWidth(todoWS.searchQuery+todoWS.searchPreedit, pcFontSmall, 0))
	return rr(cx, r.Y+6, 2, 20), true
}

// ============================================================================
// Modal 1: 662x543 2-Column TODO_PREVIEW Modal (P5C-11)
// ============================================================================

func drawTodoModals() {
	if !todoModalOpen() {
		return
	}
	todoModals.hits = todoModals.hits[:0]
	switch {
	case todoModals.preview.open:
		drawTodoPreviewModal()
	case todoModals.editor.open:
		drawTodoEditorModal()
	case todoModals.broadcast.open:
		drawBroadcastModal()
	}
}

func (m *todoModalState) addHit(r shellRect, id string, fn func(mx, my int)) {
	m.hits = append(m.hits, todoHit{r: r, id: id, onClick: fn})
}

func drawTodoPreviewModal() {
	p := theme
	st := &todoModals.preview
	mw := min(todoPreviewModalW, max(360, W-32))
	mh := min(todoPreviewModalH, max(340, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	todoModals.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	// Header (48px)
	hdrH := 48
	tdStr(mx+16, my+hdrH/2, pcFont16, "Chi tiết công việc", p.fg, 1)
	me := todoSelfID()
	t := st.task
	perms := taskPermissionsFor(t, me)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	if todoModals.hoverID == "pv:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	todoModals.addHit(closeR, "pv:close", func(int, int) { st.open = false })
	if perms.canEdit {
		editR := shellRect{X: mx + mw - 72, Y: my + 10, W: 28, H: 28}
		if todoModals.hoverID == "pv:editHdr" {
			tdBox(editR.X, editR.Y, editR.W, editR.H, 14, p.hover)
		}
		tdIco("icn-todo-list-edit", editR.cx(), editR.cy(), 16, p.fg)
		todoModals.addHit(editR, "pv:editHdr", func(int, int) { openTodoEditorModal(t, -1) })
	}
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	bodyY := my + hdrH
	bodyH := mh - hdrH
	rightWCol := min(195, max(175, mw/3))
	leftWCol := mw - rightWCol

	// --- Left Panel (.preview-leftpanel): Title, Desc, Source Link + Comments Stream ---
	cmtBarH := 52
	leftScrollH := max(60, bodyH-cmtBarH)
	st.leftViewH = leftScrollH
	tdClipPush(mx, bodyY, leftWCol-1, leftScrollH)

	ly := bodyY + 14 - st.leftScrollY
	if st.loading && t.title == "" {
		tdStr(mx+16, ly+12, pcFontBody, "Đang tải chi tiết công việc...", p.sub, 0)
		ly += 40
	} else {
		if st.errMsg != "" {
			tdBox(mx+16, ly, leftWCol-32, 30, 4, p.errBg)
			tdStr(mx+24, ly+15, pcFont12, tdTrim(st.errMsg, leftWCol-48, pcFont12, 0), p.err, 0)
			ly += 38
		}
		// Status chip + Ding count
		effSt := taskEffectiveStatus(t, me)
		stLabel := taskStatus(effSt)
		stBg, stFg := p.btnTonal, p.accent
		if effSt == taskStatusDone {
			stBg, stFg = p.successBg, p.success
		} else if t.due > 0 && t.due < taskNowMS() {
			stBg, stFg = p.errBg, p.err
			stLabel = "Quá hạn · " + stLabel
		}
		stW := tdWidth(stLabel, pcFont12, 1) + 18
		tdBox(mx+16, ly, stW, 22, 11, stBg)
		tdCenter(mx+16+stW/2, ly+11, pcFont12, stLabel, stFg, 1)
		if t.dingTimes > 0 && effSt != taskStatusDone {
			dLbl := fmt.Sprintf("Được nhắc %d lần", t.dingTimes)
			dw := tdWidth(dLbl, pcFont12, 0) + 14
			tdBox(mx+22+stW, ly, dw, 22, 11, p.warnBg)
			tdCenter(mx+22+stW+dw/2, ly+11, pcFont12, dLbl, p.warning, 0)
		}
		ly += 32

		// Title
		tLines := tdWrap(t.title, leftWCol-32, pcFont16, 1, 4)
		for _, ln := range tLines {
			tdStr(mx+16, ly+10, pcFont16, ln, p.fg, 1)
			ly += 22
		}
		ly += 6

		// Description
		if strings.TrimSpace(t.description) != "" {
			dLines := tdWrap(t.description, leftWCol-32, pcFontBody, 0, 8)
			for _, ln := range dLines {
				tdStr(mx+16, ly+9, pcFontBody, ln, p.sub, 0)
				ly += 20
			}
			ly += 8
		}

		// Linked source thread / message card
		if slot := resolveTaskThreadSlot(t.extra); slot >= 0 {
			thread := groups.rows[slot].ID
			mid := field(t.extra, "msgId")
			linkTitle := "Mở hội thoại · " + people[slot].name
			if mid != "" {
				linkTitle = "Đi tới tin nhắn gốc · " + people[slot].name
			}
			lr := shellRect{X: mx + 16, Y: ly, W: leftWCol - 32, H: 36}
			lbg := p.infoBg
			if todoModals.hoverID == "pv:jump" {
				lbg = p.btnTonalHover
			}
			tdBox(lr.X, lr.Y, lr.W, lr.H, 6, lbg)
			tdIco("tab-msg-act", lr.X+18, lr.cy(), 16, p.accent)
			tdStr(lr.X+34, lr.cy(), pcFontSmall, tdTrim(linkTitle, lr.W-48, pcFontSmall, 1), p.accent, 1)
			todoModals.addHit(clipRectY(lr, bodyY, bodyY+leftScrollH), "pv:jump", func(int, int) {
				st.open = false
				if switchMainNavTab != nil {
					switchMainNavTab("messages")
				}
				focusConversation(slot)
				if mid != "" {
					jumpMessage(slot, thread, mid, t.title)
				}
			})
			ly += 46
		}

		// Divider + Comments / Activity stream (.preview-comment)
		tdFill(mx+16, ly, leftWCol-32, 1, p.lightLine)
		ly += 12
		tdStr(mx+16, ly+8, pcFontSmall, "Trao đổi & Hoạt động", p.fg, 1)
		ly += 26

		comments := loadTodoComments(t.id)
		if len(comments) == 0 {
			tdStr(mx+16, ly+10, pcFont12, "Chưa có bình luận nào. Nhập bên dưới để trao đổi về công việc này.", p.soft, 0)
			ly += 30
		} else {
			for _, cm := range comments {
				ts := time.UnixMilli(cm.At).In(time.Local).Format("15:04 02/01")
				if cm.System {
					tdStr(mx+16, ly+8, pcFont12, tdTrim(ts+" · "+cm.Text, leftWCol-32, pcFont12, 0), p.soft, 0)
					ly += 22
				} else {
					tdBox(mx+16, ly, leftWCol-32, 46, 6, p.subtle)
					tdStr(mx+26, ly+14, pcFont12, cm.Author, p.fg, 1)
					tdEnd(mx+leftWCol-26, ly+14, 11, ts, p.soft, 0)
					tdStr(mx+26, ly+32, pcFontSmall, tdTrim(cm.Text, leftWCol-52, pcFontSmall, 0), p.fg, 0)
					ly += 54
				}
			}
		}
	}
	st.leftContentH = (ly - (bodyY - st.leftScrollY)) + 16
	tdClipPop()
	if st.leftContentH > st.leftViewH {
		tdScrollbar(mx+leftWCol-7, bodyY+4, max(20, leftScrollH-8), st.leftContentH, st.leftViewH, st.leftScrollY)
	}

	// Bottom comment input bar on Left panel
	cmtY := my + mh - cmtBarH
	tdFill(mx, cmtY, leftWCol-1, 1, p.line)
	cr := shellRect{X: mx + 12, Y: cmtY + 10, W: leftWCol - 86, H: 32}
	st.commentRect = cr
	tdBox(cr.X, cr.Y, cr.W, cr.H, 6, p.field)
	if st.commentFocused {
		tdStroke(cr.X, cr.Y, cr.W, cr.H, 6, p.inputFocusBorder)
	}
	cDisp := st.commentText + st.commentPreedit
	if cDisp == "" {
		tdStr(cr.X+10, cr.cy(), pcFontSmall, "Nhập trao đổi, nhấn Enter để gửi...", p.soft, 0)
	} else {
		tdStr(cr.X+10, cr.cy(), pcFontSmall, tdTrim(cDisp, cr.W-20, pcFontSmall, 0), p.fg, 0)
	}
	todoModals.addHit(cr, "pv:cmtInput", func(int, int) { st.commentFocused = true })

	sendR := shellRect{X: cr.right() + 8, Y: cmtY + 10, W: 56, H: 32}
	canSend := strings.TrimSpace(st.commentText) != ""
	tdBox(sendR.X, sendR.Y, sendR.W, sendR.H, 4, socialPrimaryBtnBg(canSend))
	tdCenter(sendR.cx(), sendR.cy(), pcFontSmall, "Gửi", socialPrimaryBtnFG(), 1)
	todoModals.addHit(sendR, "pv:cmtSend", func(int, int) { st.submitComment() })

	// --- Right 175-195px Metadata Rail (.preview-rightpanel) ---
	rx := mx + leftWCol
	tdFill(rx, bodyY, 1, bodyH, p.line)
	tdFill(rx+1, bodyY, rightWCol-1, bodyH, p.surfaceOverlay)
	st.rightViewH = bodyH
	tdClipPush(rx+1, bodyY, rightWCol-1, bodyH)

	ry := bodyY + 16 - st.rightScrollY
	padR := rx + 14
	innerRW := rightWCol - 28

	// Due date
	tdStr(padR, ry+8, pcFont12, "THỜI HẠN", p.sub, 1)
	ry += 20
	dueClr := p.fg
	if t.due > 0 && t.due < taskNowMS() && taskEffectiveStatus(t, me) != taskStatusDone {
		dueClr = p.err
	}
	tdStr(padR, ry+8, pcFontSmall, tdTrim(t.dueText(), innerRW, pcFontSmall, 0), dueClr, 0)
	ry += 26

	// Creator
	tdStr(padR, ry+8, pcFont12, "NGƯỜI GIAO", p.sub, 1)
	ry += 22
	if validID(t.creator) {
		cName := taskPersonName(t.creator)
		if todoCanDraw() {
			drawMemberAvatar(taskPersonSlot(t.creator), t.creator.String(), cName, "", padR, ry, 22)
		}
		tdStr(padR+28, ry+11, pcFontSmall, tdTrim(cName, innerRW-28, pcFontSmall, 0), p.fg, 0)
		ry += 30
	}

	// Assignees
	tdStr(padR, ry+8, pcFont12, fmt.Sprintf("NGƯỜI NHẬN (%d)", len(t.assignees)), p.sub, 1)
	ry += 22
	for _, a := range t.assignees {
		aName := taskPersonName(a.uid)
		if todoCanDraw() {
			drawMemberAvatar(taskPersonSlot(a.uid), a.uid.String(), aName, "", padR, ry, 22)
		}
		tdStr(padR+28, ry+11, pcFontSmall, tdTrim(aName, innerRW-42, pcFontSmall, 0), p.fg, 0)
		dotClr := p.warning
		if a.status == taskStatusDone {
			dotClr = p.success
		} else if a.status == taskStatusDoing {
			dotClr = p.accent
		}
		tdCircle(rx+rightWCol-22, ry+7, 8, dotClr)
		ry += 28
	}
	ry += 8

	// Watchers
	if len(t.watchers) > 0 {
		tdStr(padR, ry+8, pcFont12, fmt.Sprintf("THEO DÕI (%d)", len(t.watchers)), p.sub, 1)
		ry += 22
		for _, wPerson := range t.watchers {
			wName := taskPersonName(wPerson.uid)
			if todoCanDraw() {
				drawMemberAvatar(taskPersonSlot(wPerson.uid), wPerson.uid.String(), wName, "", padR, ry, 22)
			}
			tdStr(padR+28, ry+11, pcFontSmall, tdTrim(wName, innerRW-28, pcFontSmall, 0), p.sub, 0)
			ry += 26
		}
		ry += 8
	}

	// Action Buttons
	addRailBtn := func(id, label string, bg, fg uint32, fn func(int, int)) {
		br := shellRect{X: padR, Y: ry, W: innerRW, H: 32}
		tdBox(br.X, br.Y, br.W, br.H, 4, bg)
		tdCenter(br.cx(), br.cy(), pcFontSmall, label, fg, 1)
		todoModals.addHit(clipRectY(br, bodyY, bodyY+bodyH), id, fn)
		ry += 38
	}
	if perms.canAccept {
		addRailBtn("pv:accept", "Nhận việc", p.btnPrimary, p.btnPrimaryFG, func(int, int) {
			todoWS.mutateStatus(t, taskStatusDoing)
			st.task.status = taskStatusDoing
		})
	}
	if perms.canComplete {
		addRailBtn("pv:complete", "Hoàn thành", p.btnPrimary, p.btnPrimaryFG, func(int, int) {
			todoWS.mutateStatus(t, taskStatusDone)
			st.task.status = taskStatusDone
		})
	}
	if perms.canReopen {
		addRailBtn("pv:reopen", "Mở lại", p.btnTonal, p.btnTonalFG, func(int, int) {
			todoWS.mutateStatus(t, taskStatusDoing)
			st.task.status = taskStatusDoing
		})
	}
	if perms.canRemind {
		addRailBtn("pv:remind", "Nhắc cập nhật", p.btnTonal, p.btnTonalFG, func(int, int) {
			todoWS.remindTask(t)
		})
	}
	if perms.canAckRemind {
		addRailBtn("pv:ack", "Xác nhận nhắc", p.btnTonal, p.btnTonalFG, func(int, int) {
			todoWS.ackRemindTask(t)
		})
	}
	if perms.canEdit {
		addRailBtn("pv:edit", "Chỉnh sửa", p.tile, p.fg, func(int, int) {
			openTodoEditorModal(t, -1)
		})
	}
	if perms.canDelete {
		addRailBtn("pv:del", "Xóa công việc", p.btnDangerTonal, p.btnDangerTonalFG, func(int, int) {
			todoWS.deleteTaskConfirmed(t)
		})
	}
	st.rightContentH = (ry - (bodyY - st.rightScrollY)) + 16
	tdClipPop()
}

func (p *todoPreviewState) submitComment() {
	txt := strings.TrimSpace(p.commentText)
	if txt == "" {
		return
	}
	author := "Bạn"
	if profileName != "" {
		author = profileName
	}
	appendTodoComment(p.id, author, txt, false)
	p.commentText = ""
	p.commentPreedit = ""
	p.leftScrollY = max(0, p.leftContentH)
}

// ============================================================================
// Modal 2: 440px Unified TODO_EDITOR Modal (P5C-12)
// ============================================================================

func (ed *todoEditorState) loadThreadPeople() {
	ed.peoplePool = nil
	ed.peopleLoaded = false
	me := todoSelfID()
	pool := []personChoice{{id: me, name: "Bạn"}}
	if groups == nil || ed.threadSlot < 0 || ed.threadSlot >= len(groups.rows) {
		// Fall back to direct friends from groups.rows
		if groups != nil {
			for j, r := range groups.rows {
				if r.Direct && r.Friend && !r.Left {
					uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
					if validID(uid) && uid != me {
						pool = append(pool, personChoice{slot: j, id: uid, name: people[j].name, avatar: r.Avatar})
					}
				}
			}
		}
		ed.peoplePool = pool
		ed.peopleLoaded = true
		return
	}
	r := groups.rows[ed.threadSlot]
	if r.Direct {
		uid := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
		if validID(uid) && uid != me {
			name := r.Name
			if ed.threadSlot < len(people) && people[ed.threadSlot].name != "" {
				name = people[ed.threadSlot].name
			}
			pool = append(pool, personChoice{slot: ed.threadSlot, id: uid, name: name, avatar: r.Avatar})
		}
		ed.peoplePool = pool
		ed.peopleLoaded = true
		return
	}
	// Group: load roster asynchronously if online, or local roster if sample
	if local != nil {
		for _, m := range local.roster(ed.threadSlot) {
			if validID(m.id) && m.id != me {
				pool = append(pool, m)
			}
		}
		ed.peoplePool = pool
		ed.peopleLoaded = true
		return
	}
	ed.peoplePool = pool
	if online == nil || online.c == nil {
		ed.peopleLoaded = true
		return
	}
	var peers []personChoice
	for j, v := range groups.rows {
		if v.Direct {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(v.ID.String(), "u")), name: people[j].name, avatar: v.Avatar})
		}
	}
	ch := make(chan todoMembersAsyncResult, 1)
	ed.membersCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	gid := r.ID
	go func() {
		g, err := c.Group.GetInfo(ctx, gid)
		out := slices.Clone(pool)
		if err == nil && g != nil && g.GroupID.StripGroupPrefix() == gid.StripGroupPrefix() {
			for _, m := range groupRoster(g, peers) {
				if validID(m.id) && m.id != me {
					out = append(out, m)
				}
			}
		}
		ch <- todoMembersAsyncResult{threadID: gid, members: out}
		wakeUI()
	}()
}

func drawTodoEditorModal() {
	p := theme
	ed := &todoModals.editor
	mw := min(todoEditorModalW, max(340, W-32))
	mh := min(todoEditorModalH, max(420, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	todoModals.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}
	ed.fieldRects = map[string]shellRect{}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	footH := 56
	title := "Giao việc"
	submitLabel := "Giao việc"
	if ed.editingID != "" {
		title = "Chỉnh sửa công việc"
		submitLabel = "Lưu"
	}
	tdStr(mx+16, my+hdrH/2, pcFont16, title, p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	if todoModals.hoverID == "ed:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	todoModals.addHit(closeR, "ed:close", func(int, int) { ed.open = false })
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	bodyY := my + hdrH
	bodyH := mh - hdrH - footH
	ed.viewH = bodyH
	tdClipPush(mx, bodyY, mw, bodyH)

	cy := bodyY + 14 - ed.scrollY
	innerX := mx + 16
	innerW := mw - 32

	if ed.errMsg != "" {
		tdBox(innerX, cy, innerW, 30, 4, p.errBg)
		tdStr(innerX+10, cy+15, pcFont12, tdTrim(ed.errMsg, innerW-20, pcFont12, 0), p.err, 0)
		cy += 38
	}

	// 1. Thread Selector (inline dropdown)
	tdStr(innerX, cy+8, pcFont12, "Hội thoại", p.sub, 1)
	cy += 20
	threadLabel := "Chọn hội thoại (tùy chọn)"
	if groups != nil && ed.threadSlot >= 0 && ed.threadSlot < len(people) {
		threadLabel = people[ed.threadSlot].name
	}
	tr := shellRect{X: innerX, Y: cy, W: innerW, H: 34}
	tdBox(tr.X, tr.Y, tr.W, tr.H, 4, p.field)
	tdStroke(tr.X, tr.Y, tr.W, tr.H, 4, p.border)
	tdStr(tr.X+10, tr.cy(), pcFontSmall, tdTrim(threadLabel, tr.W-36, pcFontSmall, 0), p.fg, 0)
	tdIco("Chevron_Down_24_Line", tr.right()-16, tr.cy(), 14, p.sub)
	todoModals.addHit(clipRectY(tr, bodyY, bodyY+bodyH), "ed:threadBtn", func(int, int) {
		ed.threadDrop = !ed.threadDrop
		ed.peopleMode = ""
	})
	cy += 42

	if ed.threadDrop && groups != nil {
		shown := 0
		for _, slot := range groups.order {
			if slot < 0 || slot >= len(groups.rows) || slot >= len(people) {
				continue
			}
			r := groups.rows[slot]
			if r.Left || hiddenChat(r.ID) || (r.Direct && !r.Friend) {
				continue
			}
			slot := slot
			optR := shellRect{X: innerX, Y: cy, W: innerW, H: 32}
			bg := p.surfaceOverlay
			if slot == ed.threadSlot {
				bg = p.selected
			} else if todoModals.hoverID == fmt.Sprintf("ed:thr:%d", slot) {
				bg = p.hover
			}
			tdBox(optR.X, optR.Y, optR.W, optR.H, 4, bg)
			tdStr(optR.X+10, optR.cy(), pcFontSmall, tdTrim(people[slot].name, optR.W-20, pcFontSmall, 0), p.fg, 0)
			todoModals.addHit(clipRectY(optR, bodyY, bodyY+bodyH), fmt.Sprintf("ed:thr:%d", slot), func(int, int) {
				ed.threadSlot = slot
				ed.threadDrop = false
				target := strings.TrimPrefix(r.ID.String(), "u")
				raw, _ := json.Marshal(map[string]any{"toUid": target, "isGroup": !r.Direct})
				ed.task.extra = boardObject(raw)
				if r.Direct && validID(model.ID(target)) && len(ed.task.assignees) == 0 {
					ed.task.assignees = []taskPerson{{uid: model.ID(target), status: taskStatusWaiting}}
				}
				ed.loadThreadPeople()
			})
			cy += 34
			shown++
			if shown >= 5 {
				break
			}
		}
		cy += 6
	}

	// 2. Title / Content input
	tdStr(innerX, cy+8, pcFont12, "Nội dung công việc *", p.sub, 1)
	tdEnd(innerX+innerW, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(ed.titleText), taskMaxContentRunes), p.soft, 0)
	cy += 20
	titleR := shellRect{X: innerX, Y: cy, W: innerW, H: 60}
	ed.fieldRects["title"] = titleR
	tdBox(titleR.X, titleR.Y, titleR.W, titleR.H, 4, p.inputOutlineBg)
	bClr := p.border
	if ed.activeField == "title" {
		bClr = p.inputFocusBorder
	}
	tdStroke(titleR.X, titleR.Y, titleR.W, titleR.H, 4, bClr)
	tDisp := ed.titleText
	if ed.activeField == "title" {
		tDisp += ed.preedit
	}
	if tDisp == "" {
		tdStr(titleR.X+10, titleR.Y+16, pcFontSmall, "Nhập nội dung công việc cần thực hiện...", p.soft, 0)
	} else {
		lines := tdWrap(tDisp, titleR.W-20, pcFontSmall, 0, 3)
		for i, ln := range lines {
			tdStr(titleR.X+10, titleR.Y+14+i*17, pcFontSmall, ln, p.fg, 0)
		}
	}
	todoModals.addHit(clipRectY(titleR, bodyY, bodyY+bodyH), "ed:title", func(int, int) { ed.activeField = "title" })
	cy += 70

	// 3. Description input (max 100 runes)
	tdStr(innerX, cy+8, pcFont12, "Mô tả ngắn (tùy chọn)", p.sub, 1)
	tdEnd(innerX+innerW, cy+8, 11, fmt.Sprintf("%d/%d", utf8.RuneCountInString(ed.descText), taskMaxDescRunes), p.soft, 0)
	cy += 20
	descR := shellRect{X: innerX, Y: cy, W: innerW, H: 34}
	ed.fieldRects["desc"] = descR
	tdBox(descR.X, descR.Y, descR.W, descR.H, 4, p.inputOutlineBg)
	bClr = p.border
	if ed.activeField == "desc" {
		bClr = p.inputFocusBorder
	}
	tdStroke(descR.X, descR.Y, descR.W, descR.H, 4, bClr)
	dDisp := ed.descText
	if ed.activeField == "desc" {
		dDisp += ed.preedit
	}
	if dDisp == "" {
		tdStr(descR.X+10, descR.cy(), pcFontSmall, "Nhập ghi chú ngắn...", p.soft, 0)
	} else {
		tdStr(descR.X+10, descR.cy(), pcFontSmall, tdTrim(dDisp, descR.W-20, pcFontSmall, 0), p.fg, 0)
	}
	todoModals.addHit(clipRectY(descR, bodyY, bodyY+bodyH), "ed:desc", func(int, int) { ed.activeField = "desc" })
	cy += 44

	// 4. Inline Assignee & Watcher Chip Pickers
	drawPeopleField := func(modeKey, label string, list []taskPerson) {
		tdStr(innerX, cy+8, pcFont12, label, p.sub, 1)
		toggleLbl := "+ Chọn"
		if ed.peopleMode == modeKey {
			toggleLbl = "Thu gọn"
		}
		togR := shellRect{X: innerX + innerW - 64, Y: cy - 2, W: 64, H: 22}
		tdBox(togR.X, togR.Y, togR.W, togR.H, 4, p.btnTonal)
		tdCenter(togR.cx(), togR.cy(), pcFont12, toggleLbl, p.btnTonalFG, 1)
		todoModals.addHit(clipRectY(togR, bodyY, bodyY+bodyH), "ed:ppl:"+modeKey, func(int, int) {
			if ed.peopleMode == modeKey {
				ed.peopleMode = ""
			} else {
				ed.peopleMode = modeKey
				ed.threadDrop = false
			}
		})
		cy += 22
		if len(list) == 0 {
			tdStr(innerX, cy+9, pcFont12, "Chưa chọn", p.soft, 0)
			cy += 24
		} else {
			cx := innerX
			for _, per := range list {
				per := per
				nm := taskPersonName(per.uid)
				cw := min(innerW, tdWidth(nm, pcFont12, 0)+28)
				if cx+cw > innerX+innerW {
					cx = innerX
					cy += 26
				}
				chipR := shellRect{X: cx, Y: cy, W: cw, H: 22}
				tdBox(chipR.X, chipR.Y, chipR.W, chipR.H, 11, p.btnTonal)
				tdStr(chipR.X+8, chipR.cy(), pcFont12, tdTrim(nm, cw-24, pcFont12, 0), p.accent, 0)
				tdIco("Close_24_Line", chipR.right()-10, chipR.cy(), 10, p.accent)
				todoModals.addHit(clipRectY(chipR, bodyY, bodyY+bodyH), "ed:rm:"+modeKey+":"+per.uid.String(), func(int, int) {
					ed.togglePerson(modeKey, per.uid)
				})
				cx += cw + 6
			}
			cy += 28
		}
		if ed.peopleMode == modeKey {
			// Inline member checklist
			for _, candidate := range ed.peoplePool {
				candidate := candidate
				if ed.personInOther(modeKey, candidate.id) {
					continue
				}
				checked := ed.personIn(modeKey, candidate.id)
				rowR := shellRect{X: innerX, Y: cy, W: innerW, H: 32}
				bg := p.surfaceOverlay
				if checked {
					bg = p.selected
				}
				tdBox(rowR.X, rowR.Y, rowR.W, rowR.H, 4, bg)
				ic := "sq-checkbox-unchecked"
				icC := p.sub
				if checked {
					ic = "sq-checkbox-checked"
					icC = p.accent
				}
				tdIco(ic, rowR.X+16, rowR.cy(), 16, icC)
				tdStr(rowR.X+32, rowR.cy(), pcFontSmall, tdTrim(candidate.name, rowR.W-42, pcFontSmall, 0), p.fg, 0)
				todoModals.addHit(clipRectY(rowR, bodyY, bodyY+bodyH), "ed:pick:"+modeKey+":"+candidate.id.String(), func(int, int) {
					ed.togglePerson(modeKey, candidate.id)
				})
				cy += 34
			}
			cy += 6
		}
	}
	drawPeopleField("assignees", "Người nhận việc *", ed.task.assignees)
	drawPeopleField("watchers", "Người theo dõi", ed.task.watchers)

	// 5. Due Date Presets + Custom Date/Time Input
	tdStr(innerX, cy+8, pcFont12, "Thời hạn", p.sub, 1)
	cy += 22
	presets := []struct {
		label string
		dt    int64
	}{
		{"Không", taskDateNone},
		{"Hôm nay", taskDateToday},
		{"Ngày mai", taskDateTomorrow},
		{"Ngày kia", taskDateDayAfterTomorrow},
		{"Tuần sau", taskDateNextWeek},
	}
	px := innerX
	for _, pr := range presets {
		pr := pr
		pw := tdWidth(pr.label, pcFont12, 0) + 16
		if px+pw > innerX+innerW {
			px = innerX
			cy += 30
		}
		prR := shellRect{X: px, Y: cy, W: pw, H: 24}
		active := ed.task.dateType == pr.dt && (pr.dt != taskDateNone || ed.task.due <= 0)
		bg, fg := p.subtle, p.sub
		if active {
			bg, fg = p.btnTonal, p.accent
		}
		tdBox(prR.X, prR.Y, prR.W, prR.H, 12, bg)
		tdCenter(prR.cx(), prR.cy(), pcFont12, pr.label, fg, 1)
		todoModals.addHit(clipRectY(prR, bodyY, bodyY+bodyH), fmt.Sprintf("ed:due:%d", pr.dt), func(int, int) {
			ed.task.dateType = pr.dt
			ed.task.due = computeTaskDuePreset(taskNow(), pr.dt)
			ed.customDue = ""
		})
		px += pw + 6
	}
	cy += 32

	dueR := shellRect{X: innerX, Y: cy, W: innerW, H: 32}
	ed.fieldRects["due"] = dueR
	tdBox(dueR.X, dueR.Y, dueR.W, dueR.H, 4, p.inputOutlineBg)
	bClr = p.border
	if ed.activeField == "due" {
		bClr = p.inputFocusBorder
	}
	tdStroke(dueR.X, dueR.Y, dueR.W, dueR.H, 4, bClr)
	dueDisp := ed.customDue
	if ed.activeField == "due" {
		dueDisp += ed.preedit
	}
	if dueDisp == "" {
		placeholder := "Tùy chọn: 15:04 31/12/2026"
		if ed.task.due > 0 {
			placeholder = "Đang chọn: " + ed.task.dueText()
		}
		tdStr(dueR.X+10, dueR.cy(), pcFont12, placeholder, p.soft, 0)
	} else {
		tdStr(dueR.X+10, dueR.cy(), pcFontSmall, dueDisp, p.fg, 0)
	}
	todoModals.addHit(clipRectY(dueR, bodyY, bodyY+bodyH), "ed:dueInput", func(int, int) { ed.activeField = "due" })
	cy += 44

	ed.contentH = (cy - (bodyY - ed.scrollY)) + 10
	tdClipPop()
	if ed.contentH > ed.viewH {
		tdScrollbar(mx+mw-7, bodyY+4, max(20, bodyH-8), ed.contentH, ed.viewH, ed.scrollY)
	}

	// Footer (56px)
	footY := my + mh - footH
	tdFill(mx, footY, mw, 1, p.line)
	cancelR := shellRect{X: mx + mw - 188, Y: footY + 12, W: 76, H: 32}
	saveR := shellRect{X: mx + mw - 104, Y: footY + 12, W: 88, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	todoModals.addHit(cancelR, "ed:cancel", func(int, int) { ed.open = false })

	canSubmit := !ed.busy && strings.TrimSpace(ed.titleText) != "" && len(ed.task.assignees) > 0
	tdBox(saveR.X, saveR.Y, saveR.W, saveR.H, 4, socialPrimaryBtnBg(canSubmit))
	tdCenter(saveR.cx(), saveR.cy(), pcFontBody, submitLabel, socialPrimaryBtnFG(), 1)
	todoModals.addHit(saveR, "ed:submit", func(int, int) { ed.submit() })
}

func (ed *todoEditorState) personIn(modeKey string, uid model.ID) bool {
	list := ed.task.assignees
	if modeKey == "watchers" {
		list = ed.task.watchers
	}
	return slices.ContainsFunc(list, func(p taskPerson) bool { return p.uid == uid })
}

func (ed *todoEditorState) personInOther(modeKey string, uid model.ID) bool {
	if modeKey == "watchers" {
		return ed.personIn("assignees", uid)
	}
	return ed.personIn("watchers", uid)
}

func (ed *todoEditorState) togglePerson(modeKey string, uid model.ID) {
	if modeKey == "watchers" {
		if idx := slices.IndexFunc(ed.task.watchers, func(p taskPerson) bool { return p.uid == uid }); idx >= 0 {
			ed.task.watchers = slices.Delete(ed.task.watchers, idx, idx+1)
		} else {
			ed.task.watchers = append(ed.task.watchers, taskPerson{uid: uid, status: taskStatusWaiting})
		}
		return
	}
	if idx := slices.IndexFunc(ed.task.assignees, func(p taskPerson) bool { return p.uid == uid }); idx >= 0 {
		ed.task.assignees = slices.Delete(ed.task.assignees, idx, idx+1)
	} else {
		ed.task.assignees = append(ed.task.assignees, taskPerson{uid: uid, status: taskStatusWaiting})
	}
}

func (ed *todoEditorState) submit() {
	if ed.busy {
		return
	}
	t := ed.task
	t.title = strings.TrimSpace(ed.titleText)
	t.description = strings.TrimSpace(ed.descText)
	if custom := strings.TrimSpace(ed.customDue); custom != "" {
		at, err := time.ParseInLocation("15:04 02/01/2006", custom, time.Local)
		if err != nil {
			ed.errMsg = "Định dạng thời hạn: 15:04 31/12/2026"
			return
		}
		t.due = at.UnixMilli()
		t.dateType = taskDateCustom
	}
	validated, msg := validateRemoteTask(t, taskNowMS())
	if msg != "" {
		ed.errMsg = msg
		return
	}
	ed.errMsg = ""
	if online == nil || online.c == nil {
		if validated.id == "" {
			validated.id = model.ID(fmt.Sprintf("local-%d", time.Now().UnixNano()))
		}
		validated.creator = todoSelfID()
		validated.updated = taskNowMS()
		persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(validated) })
		ed.open = false
		todoWS.reload(false)
		notice("Đã lưu công việc")
		return
	}
	ed.busy = true
	ch := make(chan todoActionAsyncResult, 1)
	ed.actionCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	go func() {
		saved, err := saveTaskAndReturn(ctx, c, validated)
		if err != nil {
			errMsg := "Không lưu được công việc"
			act := "update"
			if validated.id == "" {
				act = "create"
			}
			if m, _, ok := taskErrorMessage(act, err); ok {
				errMsg = m
			}
			ch <- todoActionAsyncResult{err: errMsg}
		} else {
			ch <- todoActionAsyncResult{
				notice: "Đã lưu công việc",
				reload: true,
				apply: func() {
					if saved.id != "" {
						persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(saved) })
					}
				},
			}
		}
		wakeUI()
	}()
}

// ============================================================================
// Modal 3: BROADCAST_COMPOSE (Gửi tin đồng thời — P5C-08)
// ============================================================================

type broadcastTarget struct {
	slot   int
	id     model.ID
	name   string
	direct bool
	avatar string
}

func (b *broadcastState) filteredTargets() []broadcastTarget {
	if groups == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(b.searchQuery))
	var out []broadcastTarget
	for _, slot := range shareTargetIndices() {
		r := groups.rows[slot]
		if online != nil && online.c != nil && isCloudOfMeThread(online.c, r.ID) {
			continue
		}
		if b.scope == 1 && !r.Direct {
			continue
		}
		if b.scope == 2 && r.Direct {
			continue
		}
		name := r.Name
		if slot < len(people) && people[slot].name != "" {
			name = people[slot].name
		}
		if q != "" && !strings.Contains(strings.ToLower(name), q) {
			continue
		}
		out = append(out, broadcastTarget{
			slot:   slot,
			id:     r.ID,
			name:   name,
			direct: r.Direct,
			avatar: r.Avatar,
		})
	}
	return out
}

func drawBroadcastModal() {
	p := theme
	b := &todoModals.broadcast
	mw := min(broadcastModalW, max(440, W-32))
	mh := min(broadcastModalH, max(400, H-32))
	mx := (W - mw) / 2
	my := (H - mh) / 2
	todoModals.bounds = shellRect{X: mx, Y: my, W: mw, H: mh}
	b.fieldRects = map[string]shellRect{}

	tdCurtain()
	tdShadow(mx, my, mw, mh, 6, shadowOverlay)
	tdBox(mx, my, mw, mh, 6, p.bg)
	tdStroke(mx, my, mw, mh, 6, p.border)

	hdrH := 48
	footH := 56
	tdIco("Broadcast_24_Line", mx+24, my+hdrH/2, 20, p.accent)
	tdStr(mx+40, my+hdrH/2, pcFont16, "Gửi tin đồng thời", p.fg, 1)
	closeR := shellRect{X: mx + mw - 38, Y: my + 10, W: 28, H: 28}
	if todoModals.hoverID == "bc:close" {
		tdBox(closeR.X, closeR.Y, closeR.W, closeR.H, 14, p.hover)
	}
	tdIco("Close_24_Line", closeR.cx(), closeR.cy(), 18, p.sub)
	todoModals.addHit(closeR, "bc:close", func(int, int) {
		if !b.sending {
			b.open = false
		}
	})
	tdFill(mx, my+hdrH-1, mw, 1, p.line)

	bodyY := my + hdrH
	bodyH := mh - hdrH - footH
	leftW := min(265, mw*45/100)
	rightX := mx + leftW
	rightW := mw - leftW
	tdFill(rightX, bodyY, 1, bodyH, p.line)

	// Left pane: Search + Scope Pills + Checkbox List
	sr := shellRect{X: mx + 12, Y: bodyY + 10, W: leftW - 24, H: 32}
	b.fieldRects["search"] = sr
	tdBox(sr.X, sr.Y, sr.W, sr.H, 16, p.field)
	if b.activeField == "search" {
		tdStroke(sr.X, sr.Y, sr.W, sr.H, 16, p.inputFocusBorder)
	}
	tdIco("Search_24_Line", sr.X+16, sr.cy(), 15, p.sub)
	sDisp := b.searchQuery
	if b.activeField == "search" {
		sDisp += b.preedit
	}
	if sDisp == "" {
		tdStr(sr.X+30, sr.cy(), pcFont12, "Tìm người nhận...", p.soft, 0)
	} else {
		tdStr(sr.X+30, sr.cy(), pcFont12, tdTrim(sDisp, sr.W-40, pcFont12, 0), p.fg, 0)
	}
	todoModals.addHit(sr, "bc:search", func(int, int) { b.activeField = "search" })

	// Scope pills: Tất cả | Bạn bè | Nhóm
	scopes := [3]string{"Tất cả", "Bạn bè", "Nhóm"}
	px := mx + 12
	py := bodyY + 48
	for i, lbl := range scopes {
		i := i
		pw := tdWidth(lbl, pcFont12, 1) + 16
		pr := shellRect{X: px, Y: py, W: pw, H: 24}
		bg, fg := p.subtle, p.sub
		if b.scope == i {
			bg, fg = p.btnTonal, p.accent
		}
		tdBox(pr.X, pr.Y, pr.W, pr.H, 12, bg)
		tdCenter(pr.cx(), pr.cy(), pcFont12, lbl, fg, 1)
		todoModals.addHit(pr, fmt.Sprintf("bc:sc:%d", i), func(int, int) {
			b.scope = i
			b.leftScrollY = 0
		})
		px += pw + 6
	}

	targets := b.filteredTargets()
	listY := bodyY + 80
	listH := max(40, bodyY+bodyH-listY)
	b.leftViewH = listH
	tdClipPush(mx, listY, leftW-1, listH)
	iy := listY + 4 - b.leftScrollY
	for _, tgt := range targets {
		tgt := tgt
		rrItem := shellRect{X: mx + 8, Y: iy, W: leftW - 18, H: 42}
		if rrItem.bottom() >= listY && rrItem.Y < listY+listH {
			checked := b.selectedIDs[tgt.id]
			id := "bc:t:" + tgt.id.String()
			if checked {
				tdBox(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 6, p.selected)
			} else if todoModals.hoverID == id {
				tdBox(rrItem.X, rrItem.Y, rrItem.W, rrItem.H, 6, p.hover)
			}
			ic, icC := "sq-checkbox-unchecked", p.sub
			if checked {
				ic, icC = "sq-checkbox-checked", p.accent
			}
			tdIco(ic, rrItem.X+14, rrItem.cy(), 16, icC)
			if todoCanDraw() {
				drawMemberAvatar(tgt.slot, tgt.id.String(), tgt.name, tgt.avatar, rrItem.X+28, rrItem.Y+7, 28)
			}
			tdStr(rrItem.X+64, rrItem.cy(), pcFontSmall, tdTrim(tgt.name, rrItem.W-72, pcFontSmall, 0), p.fg, 0)
			todoModals.addHit(clipRectY(rrItem, listY, listY+listH), id, func(int, int) {
				if b.selectedIDs[tgt.id] {
					delete(b.selectedIDs, tgt.id)
				} else {
					b.selectedIDs[tgt.id] = true
				}
			})
		}
		iy += 44
	}
	b.leftContentH = len(targets)*44 + 8
	tdClipPop()
	if b.leftContentH > b.leftViewH {
		tdScrollbar(mx+leftW-6, listY+4, max(20, listH-8), b.leftContentH, b.leftViewH, b.leftScrollY)
	}

	// Right pane: Selected count + Clear + Message composer
	rx := rightX + 14
	rw := rightW - 28
	selCount := len(b.selectedIDs)
	tdStr(rx, bodyY+20, pcFontSmall, fmt.Sprintf("Đã chọn %d người nhận", selCount), p.fg, 1)
	if selCount > 0 {
		clrR := shellRect{X: rx + rw - 58, Y: bodyY + 10, W: 58, H: 22}
		tdBox(clrR.X, clrR.Y, clrR.W, clrR.H, 4, p.subtle)
		tdCenter(clrR.cx(), clrR.cy(), pcFont12, "Bỏ chọn", p.sub, 0)
		todoModals.addHit(clrR, "bc:clearSel", func(int, int) { b.selectedIDs = map[model.ID]bool{} })
	}

	tdStr(rx, bodyY+50, pcFont12, "Nội dung tin nhắn", p.sub, 1)
	tdEnd(rx+rw, bodyY+50, 11, fmt.Sprintf("%d/2000", utf8.RuneCountInString(b.messageText)), p.soft, 0)

	msgH := max(120, bodyH-128)
	msgR := shellRect{X: rx, Y: bodyY + 64, W: rw, H: msgH}
	b.fieldRects["message"] = msgR
	tdBox(msgR.X, msgR.Y, msgR.W, msgR.H, 6, p.inputOutlineBg)
	bClr := p.border
	if b.activeField == "message" {
		bClr = p.inputFocusBorder
	}
	tdStroke(msgR.X, msgR.Y, msgR.W, msgR.H, 6, bClr)
	mDisp := b.messageText
	if b.activeField == "message" {
		mDisp += b.preedit
	}
	if mDisp == "" {
		tdStr(msgR.X+10, msgR.Y+18, pcFontSmall, "Nhập nội dung muốn gửi đồng thời...", p.soft, 0)
	} else {
		lines := tdWrap(mDisp, msgR.W-20, pcFontSmall, 0, max(3, (msgH-16)/19))
		for i, ln := range lines {
			tdStr(msgR.X+10, msgR.Y+16+i*19, pcFontSmall, ln, p.fg, 0)
		}
	}
	todoModals.addHit(msgR, "bc:msg", func(int, int) { b.activeField = "message" })

	if b.progressText != "" {
		tdStr(rx, msgR.bottom()+16, pcFont12, b.progressText, p.accent, 1)
	} else if b.errMsg != "" {
		tdStr(rx, msgR.bottom()+16, pcFont12, tdTrim(b.errMsg, rw, pcFont12, 0), p.err, 0)
	} else {
		tdStr(rx, msgR.bottom()+16, pcFont12, "Tin nhắn sẽ được gửi riêng tới từng hội thoại đã chọn.", p.soft, 0)
	}

	// Footer (56px)
	footY := my + mh - footH
	tdFill(mx, footY, mw, 1, p.line)
	cancelR := shellRect{X: mx + mw - 236, Y: footY + 12, W: 76, H: 32}
	sendR := shellRect{X: mx + mw - 152, Y: footY + 12, W: 136, H: 32}
	tdBox(cancelR.X, cancelR.Y, cancelR.W, cancelR.H, 4, p.tile)
	tdCenter(cancelR.cx(), cancelR.cy(), pcFontBody, "Hủy", p.fg, 1)
	todoModals.addHit(cancelR, "bc:cancel", func(int, int) {
		if !b.sending {
			b.open = false
		}
	})
	canSend := !b.sending && selCount > 0 && strings.TrimSpace(b.messageText) != ""
	sendLbl := fmt.Sprintf("Gửi đồng thời (%d)", selCount)
	tdBox(sendR.X, sendR.Y, sendR.W, sendR.H, 4, socialPrimaryBtnBg(canSend))
	tdCenter(sendR.cx(), sendR.cy(), pcFontSmall, sendLbl, socialPrimaryBtnFG(), 1)
	todoModals.addHit(sendR, "bc:send", func(int, int) { b.submit() })
}

func (b *broadcastState) submit() {
	if b.sending {
		return
	}
	text := strings.TrimSpace(b.messageText)
	if text == "" || len(b.selectedIDs) == 0 {
		return
	}
	var targets []broadcastTarget
	for _, tgt := range b.filteredTargets() {
		if b.selectedIDs[tgt.id] {
			targets = append(targets, tgt)
		}
	}
	// Also include any selected IDs outside current filter
	seen := map[model.ID]bool{}
	for _, t := range targets {
		seen[t.id] = true
	}
	if groups != nil {
		for idx, r := range groups.rows {
			if b.selectedIDs[r.ID] && !seen[r.ID] && !r.Left && !hiddenChat(r.ID) {
				targets = append(targets, broadcastTarget{slot: idx, id: r.ID, name: r.Name, direct: r.Direct})
			}
		}
	}
	if len(targets) == 0 {
		return
	}
	if local != nil {
		sent := 0
		for _, tgt := range targets {
			if local.post(tgt.slot, text, "", -1) {
				sent++
			}
		}
		b.open = false
		notice(fmt.Sprintf("Đã gửi tin đồng thời tới %d hội thoại", sent))
		return
	}
	if online == nil || online.c == nil {
		b.errMsg = "Cần kết nối tài khoản để gửi tin đồng thời"
		return
	}
	b.sending = true
	b.errMsg = ""
	b.progressText = fmt.Sprintf("Đang gửi 0/%d...", len(targets))
	ch := make(chan broadcastProgressResult, len(targets)+2)
	b.progressCh = ch
	ctx := todoAsyncCtx()
	c := online.c
	store := groups.store
	go func() {
		sent, failed := 0, 0
		lastErr := ""
		for _, tgt := range targets {
			var (
				res *model.SendResult
				err error
			)
			if tgt.direct {
				toUID := model.ID(strings.TrimPrefix(tgt.id.String(), "u"))
				res, err = c.Message.SendText(ctx, zalo.SendTextReq{ToUID: toUID, Text: text})
			} else {
				res, err = c.Group.SendText(ctx, zalo.GroupTextReq{GroupID: tgt.id, Text: text})
			}
			if err != nil {
				failed++
				lastErr = friendlyErrorVN(err, "Không gửi được tin nhắn")
			} else {
				sent++
				if store != nil && res != nil && !res.MsgID.IsEmpty() {
					store.Echo(event.GroupMessage{
						GroupID: tgt.id,
						IsSelf:  true,
						Message: model.Message{
							MsgID:       res.MsgID,
							CliMsgID:    res.ClientID,
							UIDFrom:     c.SelfID(),
							SenderName:  "Bạn",
							MsgType:     model.MsgTypeText,
							Content:     text,
							TimestampMS: time.Now().UnixMilli(),
						},
					})
				}
			}
			ch <- broadcastProgressResult{sent: sent, failed: failed, total: len(targets)}
			wakeUI()
		}
		ch <- broadcastProgressResult{done: true, sent: sent, failed: failed, total: len(targets), lastErr: lastErr}
		wakeUI()
	}()
}

// ============================================================================
// Todo Modals Event Routing (Click, Wheel, Hover, Key, TextInput, IME)
// ============================================================================

func todoModalClick(x, y int) bool {
	if !todoModalOpen() {
		return false
	}
	if !todoModals.bounds.contains(x, y) {
		if !todoModals.broadcast.sending && !todoModals.editor.busy {
			closeTodoModals()
		}
		return true
	}
	if todoModals.preview.open && !todoModals.preview.commentRect.contains(x, y) {
		todoModals.preview.commentFocused = false
	}
	for i := len(todoModals.hits) - 1; i >= 0; i-- {
		if todoModals.hits[i].contains(x, y) {
			if todoModals.hits[i].onClick != nil {
				todoModals.hits[i].onClick(x, y)
			}
			return true
		}
	}
	return true
}

func todoModalWheel(x, y, dy int) bool {
	if !todoModalOpen() {
		return false
	}
	step := -dy * 32
	switch {
	case todoModals.preview.open:
		st := &todoModals.preview
		rightWCol := min(195, max(175, todoModals.bounds.W/3))
		if x >= todoModals.bounds.right()-rightWCol {
			maxS := max(0, st.rightContentH-st.rightViewH)
			st.rightScrollY = max(0, min(maxS, st.rightScrollY+step))
		} else {
			maxS := max(0, st.leftContentH-st.leftViewH)
			st.leftScrollY = max(0, min(maxS, st.leftScrollY+step))
		}
	case todoModals.editor.open:
		ed := &todoModals.editor
		maxS := max(0, ed.contentH-ed.viewH)
		ed.scrollY = max(0, min(maxS, ed.scrollY+step))
	case todoModals.broadcast.open:
		b := &todoModals.broadcast
		maxS := max(0, b.leftContentH-b.leftViewH)
		b.leftScrollY = max(0, min(maxS, b.leftScrollY+step))
	}
	return true
}

func todoModalHover(x, y int) bool {
	if !todoModalOpen() {
		return false
	}
	prev := todoModals.hoverID
	todoModals.hoverID = ""
	if todoModals.bounds.contains(x, y) {
		for i := len(todoModals.hits) - 1; i >= 0; i-- {
			if todoModals.hits[i].contains(x, y) {
				todoModals.hoverID = todoModals.hits[i].id
				break
			}
		}
	}
	return todoModals.hoverID != prev
}

func todoModalKey(code int, mods uint16) bool {
	if !todoModalOpen() {
		return false
	}
	ctrl := mods&0x00C0 != 0
	if code == 27 { // Esc
		if todoModals.preview.open && todoModals.preview.commentPreedit != "" {
			todoModals.preview.commentPreedit = ""
			return true
		}
		if todoModals.editor.open && todoModals.editor.preedit != "" {
			todoModals.editor.preedit = ""
			return true
		}
		if todoModals.broadcast.open && todoModals.broadcast.preedit != "" {
			todoModals.broadcast.preedit = ""
			return true
		}
		if !todoModals.broadcast.sending && !todoModals.editor.busy {
			closeTodoModals()
		}
		return true
	}
	switch {
	case todoModals.preview.open:
		st := &todoModals.preview
		if !st.commentFocused {
			return true
		}
		if code == 13 || code == 1073741912 {
			st.submitComment()
			return true
		}
		if code == 8 {
			st.commentPreedit = ""
			st.commentText = popLastRune(st.commentText)
			return true
		}
		if ctrl && (code == 'v' || code == 'V') {
			st.commentText += sanitizeSingleLine(clipboard())
			return true
		}
	case todoModals.editor.open:
		ed := &todoModals.editor
		if code == 9 { // Tab
			order := []string{"title", "desc", "due"}
			idx := slices.Index(order, ed.activeField)
			ed.activeField = order[(idx+1)%len(order)]
			ed.preedit = ""
			return true
		}
		if code == 13 && ctrl {
			ed.submit()
			return true
		}
		dst := ed.activeFieldPtr()
		if dst == nil {
			return true
		}
		if code == 8 {
			ed.preedit = ""
			*dst = popLastRune(*dst)
			return true
		}
		if ctrl && (code == 'v' || code == 'V') {
			*dst += sanitizeSingleLine(clipboard())
			return true
		}
	case todoModals.broadcast.open:
		b := &todoModals.broadcast
		if code == 13 && ctrl {
			b.submit()
			return true
		}
		dst := &b.messageText
		if b.activeField == "search" {
			dst = &b.searchQuery
		}
		if code == 13 && b.activeField == "message" {
			*dst += "\n"
			return true
		}
		if code == 8 {
			b.preedit = ""
			*dst = popLastRune(*dst)
			return true
		}
		if ctrl && (code == 'v' || code == 'V') {
			*dst += clipboard()
			return true
		}
	}
	return true
}

func (ed *todoEditorState) activeFieldPtr() *string {
	switch ed.activeField {
	case "title":
		return &ed.titleText
	case "desc":
		return &ed.descText
	case "due":
		return &ed.customDue
	default:
		return nil
	}
}

func todoModalTextInput(text string) bool {
	if !todoModalOpen() || text == "" {
		return false
	}
	switch {
	case todoModals.preview.open:
		if todoModals.preview.commentFocused {
			todoModals.preview.commentPreedit = ""
			todoModals.preview.commentText += sanitizeSingleLine(text)
		}
		return true
	case todoModals.editor.open:
		if dst := todoModals.editor.activeFieldPtr(); dst != nil {
			todoModals.editor.preedit = ""
			*dst += sanitizeSingleLine(text)
		}
		return true
	case todoModals.broadcast.open:
		todoModals.broadcast.preedit = ""
		if todoModals.broadcast.activeField == "search" {
			todoModals.broadcast.searchQuery += sanitizeSingleLine(text)
		} else {
			todoModals.broadcast.messageText += text
		}
		return true
	}
	return false
}

func todoModalSetComposition(text string) bool {
	switch {
	case todoModals.preview.open && todoModals.preview.commentFocused:
		return setPlainComposition(&todoModals.preview.commentPreedit, text)
	case todoModals.editor.open && todoModals.editor.activeFieldPtr() != nil:
		return setPlainComposition(&todoModals.editor.preedit, text)
	case todoModals.broadcast.open:
		return setPlainComposition(&todoModals.broadcast.preedit, text)
	}
	return false
}

func todoModalActiveTextRect() (rect, bool) {
	switch {
	case todoModals.preview.open && todoModals.preview.commentFocused && todoModals.preview.commentRect.W > 0:
		r := todoModals.preview.commentRect
		return rr(r.X+10, r.Y+6, max(2, r.W-20), 20), true
	case todoModals.editor.open:
		if r, ok := todoModals.editor.fieldRects[todoModals.editor.activeField]; ok && r.W > 0 {
			return rr(r.X+10, r.Y+8, max(2, r.W-20), 20), true
		}
	case todoModals.broadcast.open:
		if r, ok := todoModals.broadcast.fieldRects[todoModals.broadcast.activeField]; ok && r.W > 0 {
			return rr(r.X+10, r.Y+8, max(2, r.W-20), 20), true
		}
	}
	return rect{}, false
}

// ============================================================================
// Shared Small Utilities for Wave 5C UIs
// ============================================================================

func clipRectY(r shellRect, minY, maxY int) shellRect {
	y0 := max(r.Y, minY)
	y1 := min(r.bottom(), maxY)
	if y1 <= y0 {
		return shellRect{}
	}
	return shellRect{X: r.X, Y: y0, W: r.W, H: y1 - y0}
}

func popLastRune(s string) string {
	if s == "" {
		return ""
	}
	_, sz := utf8.DecodeLastRuneInString(s)
	if sz <= 0 || sz > len(s) {
		return ""
	}
	return s[:len(s)-sz]
}

func sanitizeSingleLine(s string) string {
	return strings.NewReplacer("\r", "", "\n", " ", "\t", " ").Replace(s)
}

func taskPersonName(uid model.ID) string {
	if uid == "" {
		return "Thành viên"
	}
	if online != nil && online.c != nil && uid == online.c.SelfID() {
		return "Bạn"
	}
	if groups != nil {
		for j, r := range groups.rows {
			if r.Direct && r.ID == "u"+uid && j < len(people) && people[j].name != "" {
				return people[j].name
			}
		}
	}
	return "Thành viên " + uid.String()
}

func taskPersonSlot(uid model.ID) int {
	if groups == nil || uid == "" {
		return -1
	}
	for j, r := range groups.rows {
		if r.Direct && r.ID == "u"+uid {
			return j
		}
	}
	return -1
}

// Ensure errors import stays cleanly used for any error inspection.
var _ = errors.Is
