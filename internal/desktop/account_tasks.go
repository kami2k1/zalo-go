package desktop

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	accountTasksCacheKey = "account-todos-v1"
	taskMaxContentRunes  = 2000
	taskMaxDescRunes     = 100
	taskCacheLimit       = 500
	taskVerifyMaxPages   = 20
)

// Original Zalo PC To-Do status constants (TODO_STATUS).
const (
	taskStatusWaiting = int64(-1)
	taskStatusDoing   = int64(0)
	taskStatusDone    = int64(1)
)

// Original Zalo PC To-Do due date preset types (TODO_DATE_TYPE).
const (
	taskDateNone             = int64(0)
	taskDateToday            = int64(1)
	taskDateTomorrow         = int64(2)
	taskDateDayAfterTomorrow = int64(3)
	taskDateNextWeek         = int64(4)
	taskDateCustom           = int64(5)
)

// Original Zalo PC To-Do sub-filter sections (TODO_SECTION_INDEX_V2).
type taskSection int

const (
	taskSectionDoing taskSection = iota
	taskSectionDone
	taskSectionOverdue
	taskSectionNotReceived
	taskSectionReceived
	taskSectionAll
)

func (s taskSection) label() string {
	switch s {
	case taskSectionDoing:
		return "Chưa xong"
	case taskSectionDone:
		return "Đã xong"
	case taskSectionOverdue:
		return "Quá hạn"
	case taskSectionNotReceived:
		return "Chưa nhận"
	case taskSectionReceived:
		return "Đã nhận"
	default:
		return "Tất cả"
	}
}

type taskFilter struct {
	label, role string
	done        bool
}

// Original Zalo PC To-Do tabs: Tôi giao / Cần làm / Theo dõi / Hoàn thành.
var taskFilters = []taskFilter{
	{label: "Tôi giao", role: "creator", done: false},
	{label: "Cần làm", role: "assignees", done: false},
	{label: "Theo dõi", role: "watchers", done: false},
	{label: "Hoàn thành", role: "", done: true},
}

var taskSections = []taskSection{
	taskSectionDoing,
	taskSectionDone,
	taskSectionOverdue,
	taskSectionNotReceived,
	taskSectionReceived,
	taskSectionAll,
}

var taskNow = time.Now

func taskNowMS() int64 { return taskNow().UnixMilli() }

type taskPerson struct {
	uid    model.ID
	status int64
}

type remoteTask struct {
	id, creator                               model.ID
	title, description                        string
	due, dateType, status, updated, dingTimes int64
	assignees, watchers                       []taskPerson
	extra                                     object
	schedule                                  json.RawMessage
	incomplete                                bool
}

type cachedTaskPerson struct {
	UID    model.ID `json:"uid"`
	Status int64    `json:"status"`
}

type cachedTask struct {
	ID          model.ID           `json:"id"`
	Creator     model.ID           `json:"creator"`
	Title       string             `json:"title"`
	Description string             `json:"description,omitempty"`
	Due         int64              `json:"due"`
	DateType    int64              `json:"dateType,omitempty"`
	Status      int64              `json:"status"`
	Updated     int64              `json:"updated"`
	DingTimes   int64              `json:"dingTimes,omitempty"`
	Assignees   []cachedTaskPerson `json:"assignees,omitempty"`
	Watchers    []cachedTaskPerson `json:"watchers,omitempty"`
	Extra       json.RawMessage    `json:"extra,omitempty"`
	Schedule    json.RawMessage    `json:"schedule,omitempty"`
	Incomplete  bool               `json:"incomplete,omitempty"`
}

type accountTodoCache struct {
	Tasks           []cachedTask `json:"tasks,omitempty"`
	ScrollID        string       `json:"scrollId,omitempty"`
	LastUpdatedTime int64        `json:"lastUpdatedTime,omitempty"`
	SyncedAt        int64        `json:"syncedAt,omitempty"`
}

type taskPerms struct {
	isCreator    bool
	isAssignee   bool
	isWatcher    bool
	myStatus     int64
	canAccept    bool
	canComplete  bool
	canReopen    bool
	canRemind    bool
	canAckRemind bool
	canEdit      bool
	canDelete    bool
}

func taskToCached(t remoteTask) cachedTask {
	ct := cachedTask{
		ID:          t.id,
		Creator:     t.creator,
		Title:       t.title,
		Description: t.description,
		Due:         t.due,
		DateType:    t.dateType,
		Status:      t.status,
		Updated:     t.updated,
		DingTimes:   t.dingTimes,
		Schedule:    slices.Clone(t.schedule),
		Incomplete:  t.incomplete,
	}
	for _, p := range t.assignees {
		ct.Assignees = append(ct.Assignees, cachedTaskPerson{UID: p.uid, Status: p.status})
	}
	for _, p := range t.watchers {
		ct.Watchers = append(ct.Watchers, cachedTaskPerson{UID: p.uid, Status: p.status})
	}
	if len(t.extra) > 0 {
		if b, err := json.Marshal(t.extra); err == nil {
			ct.Extra = b
		}
	}
	return ct
}

func cachedToTask(ct cachedTask) remoteTask {
	t := remoteTask{
		id:          ct.ID,
		creator:     ct.Creator,
		title:       ct.Title,
		description: ct.Description,
		due:         ct.Due,
		dateType:    ct.DateType,
		status:      ct.Status,
		updated:     ct.Updated,
		dingTimes:   ct.DingTimes,
		schedule:    slices.Clone(ct.Schedule),
		incomplete:  ct.Incomplete,
	}
	for _, p := range ct.Assignees {
		t.assignees = append(t.assignees, taskPerson{uid: p.UID, status: p.Status})
	}
	for _, p := range ct.Watchers {
		t.watchers = append(t.watchers, taskPerson{uid: p.UID, status: p.Status})
	}
	if len(ct.Extra) > 0 {
		t.extra = boardObject(ct.Extra)
	}
	return t
}

func (a *archive) loadAccountTodos() (*accountTodoCache, error) {
	if a == nil || a.db == nil || a.aead == nil {
		return &accountTodoCache{}, nil
	}
	var data []byte
	err := a.db.QueryRow("SELECT v FROM preferences WHERE k=?", accountTasksCacheKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return &accountTodoCache{}, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := a.aead.Open(nil, nil, data, []byte(accountTasksCacheKey))
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	var out accountTodoCache
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *archive) saveAccountTodos(cache *accountTodoCache) error {
	if a == nil || a.db == nil || a.aead == nil || cache == nil {
		return nil
	}
	raw, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	defer clear(raw)
	sealed := a.aead.Seal(nil, nil, raw, []byte(accountTasksCacheKey))
	_, err = a.db.Exec("INSERT OR REPLACE INTO preferences(k,v) VALUES(?,?)", accountTasksCacheKey, sealed)
	return err
}

func currentAccountTodoCache() *accountTodoCache {
	if online == nil || online.archive == nil {
		return &accountTodoCache{}
	}
	cache, err := online.archive.loadAccountTodos()
	if err != nil || cache == nil {
		return &accountTodoCache{}
	}
	return cache
}

func persistAccountTodoCache(mutate func(*accountTodoCache)) {
	if online == nil || online.archive == nil {
		return
	}
	cache, err := online.archive.loadAccountTodos()
	if err != nil {
		// Never overwrite unreadable encrypted data with an empty snapshot.
		return
	}
	mutate(cache)
	_ = online.archive.saveAccountTodos(cache)
}

func (c *accountTodoCache) upsert(t remoteTask) {
	if c == nil || t.id == "" || t.title == "" {
		return
	}
	ct := taskToCached(t)
	idx := slices.IndexFunc(c.Tasks, func(v cachedTask) bool { return v.ID == ct.ID })
	if idx >= 0 {
		c.Tasks = slices.Delete(c.Tasks, idx, idx+1)
	}
	if len(c.Tasks) >= taskCacheLimit {
		c.Tasks = c.Tasks[:taskCacheLimit-1]
	}
	c.Tasks = append([]cachedTask{ct}, c.Tasks...)
}

func (c *accountTodoCache) remove(id model.ID) bool {
	if c == nil || id == "" {
		return false
	}
	idx := slices.IndexFunc(c.Tasks, func(v cachedTask) bool { return v.ID == id })
	if idx < 0 {
		return false
	}
	c.Tasks = slices.Delete(c.Tasks, idx, idx+1)
	return true
}

func (c *accountTodoCache) get(id model.ID) (remoteTask, bool) {
	if c == nil || id == "" {
		return remoteTask{}, false
	}
	for _, ct := range c.Tasks {
		if ct.ID == id {
			return cachedToTask(ct), true
		}
	}
	return remoteTask{}, false
}

func (c *accountTodoCache) filter(f taskFilter, sec taskSection, me model.ID, nowMS int64) []remoteTask {
	if c == nil {
		return nil
	}
	var out []remoteTask
	for _, ct := range c.Tasks {
		t := cachedToTask(ct)
		if taskMatchesTabAndSection(t, f, sec, me, nowMS) {
			out = append(out, t)
		}
	}
	return out
}

func (c *accountTodoCache) counts(f taskFilter, me model.ID, nowMS int64) (undone, overdue, done int) {
	if c == nil {
		return 0, 0, 0
	}
	for _, ct := range c.Tasks {
		t := cachedToTask(ct)
		if !taskMatchesRole(t, f, me) {
			continue
		}
		st := taskEffectiveStatus(t, me)
		if st == taskStatusDone {
			done++
		} else {
			undone++
			if t.due > 0 && t.due < nowMS {
				overdue++
			}
		}
	}
	return undone, overdue, done
}

func taskStatus(n int64) string {
	switch n {
	case taskStatusWaiting:
		return "Chưa nhận"
	case taskStatusDoing:
		return "Đang thực hiện"
	case taskStatusDone:
		return "Hoàn thành"
	}
	return "Chưa rõ trạng thái"
}

func taskParticipants(raw json.RawMessage) ([]taskPerson, bool) {
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "\"\"" {
		return nil, true
	}
	var list []json.RawMessage
	if json.Unmarshal(decodeObject(raw), &list) != nil {
		return nil, false
	}
	out := make([]taskPerson, 0, len(list))
	ok := true
	for _, v := range list {
		row := boardObject(v)
		id := model.ID(field(row, "uid", "userId", "id"))
		if row == nil {
			_ = json.Unmarshal(v, &id)
		}
		if !validID(id) {
			ok = false
			continue
		}
		out = append(out, taskPerson{id, boardNumber(row, "status", -2)})
	}
	return out, ok
}

func parseTask(m object) remoteTask {
	if m == nil {
		return remoteTask{}
	}
	if t := boardObject(m["task"]); t != nil {
		m = t
	}
	if t := boardObject(m["todo"]); t != nil {
		m = t
	}
	a, okA := taskParticipants(m["assignees"])
	w, okW := taskParticipants(m["watchers"])
	x := boardObject(m["extra"])
	incomplete := !okA || !okW || x == nil && len(m["extra"]) > 4
	return remoteTask{
		id:          model.ID(field(m, "id", "taskId", "task_id")),
		creator:     model.ID(field(m, "creator", "creatorId")),
		title:       field(m, "content", "title"),
		description: field(m, "description"),
		due:         boardNumber(m, "dueDate", boardNumber(m, "due_date", -1)),
		dateType:    boardNumber(m, "dateDefaultType", boardNumber(m, "date_default_type", 0)),
		status:      boardNumber(m, "status", -2),
		updated:     boardNumber(m, "updateTime", boardNumber(m, "updatedTime", 0)),
		dingTimes:   boardNumber(m, "dingTimes", boardNumber(m, "ding_times", 0)),
		extra:       x,
		assignees:   a,
		watchers:    w,
		schedule:    m["schedule"],
		incomplete:  incomplete,
	}
}

func (t remoteTask) dueText() string {
	return t.dueTextAt(taskNowMS())
}

func (t remoteTask) dueTextAt(nowMS int64) string {
	if t.due <= 0 {
		return "Không thời hạn"
	}
	s := time.UnixMilli(t.due).In(time.Local).Format("15:04 · 02/01/2006")
	if t.status != taskStatusDone && t.due < nowMS {
		s = "Quá hạn · " + s
	}
	return s
}

func (t remoteTask) myStatus(me model.ID) (int64, bool) {
	for _, p := range t.assignees {
		if p.uid == me {
			if p.status >= taskStatusWaiting {
				return p.status, true
			}
			return t.status, true
		}
	}
	return t.status, false
}

func taskEffectiveStatus(t remoteTask, me model.ID) int64 {
	if mine, assigned := t.myStatus(me); assigned {
		return mine
	}
	return t.status
}

func taskPermissionsFor(t remoteTask, me model.ID) taskPerms {
	isCreator := validID(me) && t.creator == me
	mine, isAssignee := t.myStatus(me)
	isWatcher := !isCreator && !isAssignee && slices.ContainsFunc(t.watchers, func(p taskPerson) bool { return p.uid == me })
	canAccept := isAssignee && mine == taskStatusWaiting
	canComplete := (isAssignee && mine >= taskStatusWaiting && mine != taskStatusDone) || (isCreator && t.status != taskStatusDone)
	canReopen := (isAssignee && mine == taskStatusDone) || (isCreator && t.status == taskStatusDone)
	canRemind := isCreator && t.status != taskStatusDone
	canAckRemind := isAssignee && !isCreator && mine != taskStatusDone
	canEdit := isCreator && !t.incomplete && len(t.assignees) > 0 && t.status >= taskStatusWaiting
	canDelete := isCreator
	return taskPerms{
		isCreator:    isCreator,
		isAssignee:   isAssignee,
		isWatcher:    isWatcher,
		myStatus:     mine,
		canAccept:    canAccept,
		canComplete:  canComplete,
		canReopen:    canReopen,
		canRemind:    canRemind,
		canAckRemind: canAckRemind,
		canEdit:      canEdit,
		canDelete:    canDelete,
	}
}

func taskMatchesRole(t remoteTask, f taskFilter, me model.ID) bool {
	if f.done {
		return taskEffectiveStatus(t, me) == taskStatusDone
	}
	switch f.role {
	case "creator":
		return t.creator == me
	case "assignees":
		return slices.ContainsFunc(t.assignees, func(p taskPerson) bool { return p.uid == me })
	case "watchers":
		return slices.ContainsFunc(t.watchers, func(p taskPerson) bool { return p.uid == me })
	default:
		return true
	}
}

func taskMatchesTabAndSection(t remoteTask, f taskFilter, sec taskSection, me model.ID, nowMS int64) bool {
	if !taskMatchesRole(t, f, me) {
		return false
	}
	st := taskEffectiveStatus(t, me)
	if f.done {
		return st == taskStatusDone
	}
	switch sec {
	case taskSectionDoing:
		return st != taskStatusDone
	case taskSectionDone:
		return st == taskStatusDone
	case taskSectionOverdue:
		return st != taskStatusDone && t.due > 0 && t.due < nowMS
	case taskSectionNotReceived:
		return st == taskStatusWaiting
	case taskSectionReceived:
		return st == taskStatusDoing
	default:
		return true
	}
}

func buildTodoListQuery(f taskFilter, sec taskSection) map[string]any {
	if f.done {
		return map[string]any{"status": map[string]int{"eq": int(taskStatusDone)}}
	}
	q := map[string]any{"role": f.role}
	switch sec {
	case taskSectionDoing, taskSectionOverdue:
		q["status"] = map[string]int{"lt": int(taskStatusDone)}
	case taskSectionDone:
		q["status"] = map[string]int{"eq": int(taskStatusDone)}
	case taskSectionNotReceived:
		q["status"] = map[string]int{"eq": int(taskStatusWaiting)}
	case taskSectionReceived:
		q["status"] = map[string]int{"eq": int(taskStatusDoing)}
	}
	return q
}

func taskErrorMessage(action string, err error) (msg string, notFound bool, matched bool) {
	if err == nil {
		return "", false, false
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case 212:
			return "Công việc đã bị xóa hoặc không còn khả dụng", true, true
		case 166:
			switch action {
			case "create":
				return "Tạo công việc không thành công vì bạn không thể giao việc cho một vài thành viên", false, true
			case "status":
				return "Bạn không thể thay đổi trạng thái vì công việc đã được giao cho người khác", false, true
			default:
				return "Bạn không có quyền hoặc công việc không còn khả dụng", false, true
			}
		case 112:
			if action == "create" {
				return "Có lỗi xảy ra khi tạo công việc", false, true
			}
			return "Có lỗi xảy ra khi xử lý công việc. Vui lòng thử lại.", false, true
		}
	}
	return "", false, false
}

func computeTaskDuePreset(now time.Time, dateType int64) int64 {
	localNow := now.In(time.Local)
	eod := func(base time.Time) time.Time {
		return time.Date(base.Year(), base.Month(), base.Day(), 18, 0, 0, 0, time.Local)
	}
	switch dateType {
	case taskDateNone:
		return -1
	case taskDateToday:
		target := eod(localNow)
		if !target.After(localNow) {
			target = time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 23, 59, 0, 0, time.Local)
		}
		return target.UnixMilli()
	case taskDateTomorrow:
		return eod(localNow.AddDate(0, 0, 1)).UnixMilli()
	case taskDateDayAfterTomorrow:
		return eod(localNow.AddDate(0, 0, 2)).UnixMilli()
	case taskDateNextWeek:
		daysUntilMon := (8 - int(localNow.Weekday())) % 7
		if daysUntilMon == 0 {
			daysUntilMon = 7
		}
		return eod(localNow.AddDate(0, 0, daysUntilMon)).UnixMilli()
	default:
		return -1
	}
}

func validateRemoteTask(t remoteTask, nowMS int64) (remoteTask, string) {
	t.title = strings.TrimSpace(t.title)
	t.description = strings.TrimSpace(t.description)
	if t.title == "" {
		return t, "Cần tên công việc và ít nhất một người nhận"
	}
	if len([]rune(t.title)) > taskMaxContentRunes {
		return t, fmt.Sprintf("Tên công việc tối đa %d ký tự", taskMaxContentRunes)
	}
	if len([]rune(t.description)) > taskMaxDescRunes {
		return t, fmt.Sprintf("Mô tả công việc tối đa %d ký tự", taskMaxDescRunes)
	}
	seenAssignee := map[model.ID]bool{}
	cleanAssignees := make([]taskPerson, 0, len(t.assignees))
	for _, p := range t.assignees {
		if !validID(p.uid) || seenAssignee[p.uid] {
			continue
		}
		seenAssignee[p.uid] = true
		cleanAssignees = append(cleanAssignees, p)
	}
	if len(cleanAssignees) == 0 {
		return t, "Cần tên công việc và ít nhất một người nhận"
	}
	seenWatcher := map[model.ID]bool{}
	cleanWatchers := make([]taskPerson, 0, len(t.watchers))
	for _, p := range t.watchers {
		if !validID(p.uid) || seenAssignee[p.uid] || seenWatcher[p.uid] {
			continue
		}
		seenWatcher[p.uid] = true
		cleanWatchers = append(cleanWatchers, p)
	}
	if t.id == "" && t.due > 0 && t.due <= nowMS {
		return t, "Nhập giờ và ngày trong tương lai"
	}
	t.assignees = cleanAssignees
	t.watchers = cleanWatchers
	return t, ""
}

func verifyAccountTodos(ctx context.Context, c *zalo.Client, cache *accountTodoCache) (updatedCount, deletedCount int, err error) {
	if c == nil || cache == nil {
		return 0, 0, errors.New("missing client or cache")
	}
	scroll := cache.ScrollID
	since := cache.LastUpdatedTime
	imei := c.Session().IMEI
	for page := 0; page < taskVerifyMaxPages; page++ {
		raw, callErr := c.Board.VerifyTodo(ctx, map[string]any{
			"scrollId":        scroll,
			"lastUpdatedTime": since,
			"imei":            imei,
		})
		if callErr != nil {
			return updatedCount, deletedCount, callErr
		}
		m := boardObject(decodeObject(raw))
		if m == nil {
			return updatedCount, deletedCount, errors.New("invalid verify response")
		}
		nextScroll := field(m, "scrollId")
		ts := boardNumber(m, "timestamp", taskNowMS())

		var deletedRaw []json.RawMessage
		if len(m["deleted"]) > 0 {
			_ = json.Unmarshal(decodeObject(m["deleted"]), &deletedRaw)
		}
		for _, item := range deletedRaw {
			var id model.ID
			if row := boardObject(item); row != nil {
				id = model.ID(field(row, "id", "taskId", "task_id"))
			} else {
				_ = json.Unmarshal(item, &id)
			}
			if id != "" && cache.remove(id) {
				deletedCount++
			}
		}

		var updatedRaw []json.RawMessage
		if len(m["updated"]) > 0 {
			_ = json.Unmarshal(decodeObject(m["updated"]), &updatedRaw)
		}
		for _, item := range updatedRaw {
			row := boardObject(item)
			if row != nil {
				t := parseTask(row)
				if t.id != "" && t.title != "" {
					cache.upsert(t)
					updatedCount++
					continue
				}
				if t.id != "" {
					if full, ferr := fetchTask(ctx, c, t.id); ferr == nil {
						cache.upsert(full)
						updatedCount++
					} else if _, notFound, _ := taskErrorMessage("detail", ferr); notFound {
						if cache.remove(t.id) {
							deletedCount++
						}
					}
					continue
				}
			}
			var bareID model.ID
			if json.Unmarshal(item, &bareID) == nil && validID(bareID) {
				if full, ferr := fetchTask(ctx, c, bareID); ferr == nil {
					cache.upsert(full)
					updatedCount++
				} else if _, notFound, _ := taskErrorMessage("detail", ferr); notFound {
					if cache.remove(bareID) {
						deletedCount++
					}
				}
			}
		}

		if nextScroll != "" {
			cache.ScrollID = nextScroll
		}
		if ts > 0 {
			cache.LastUpdatedTime = ts
		}
		cache.SyncedAt = taskNowMS()

		if (len(deletedRaw) == 0 && len(updatedRaw) == 0) || nextScroll == "" || nextScroll == scroll {
			break
		}
		scroll = nextScroll
	}
	return updatedCount, deletedCount, nil
}

// PC getToUid (compact-app-pc.pretty.js:181793): direct tasks store the
// assignee as toUid. The assignee opens the creator's chat, not their own.
func taskThreadID(t remoteTask, me model.ID) model.ID {
	if len(t.extra) == 0 || !validID(me) {
		return ""
	}
	cid := model.ID(field(t.extra, "toUid"))
	isGroup := strings.Trim(string(t.extra["isGroup"]), "\" ")
	switch isGroup {
	case "true", "1":
		if !validID(cid) {
			return ""
		}
		return activityID(cid, true)
	case "false", "0":
		if !validID(t.creator) || !validID(cid) {
			return ""
		}
		if t.creator != me {
			if cid != me {
				return ""
			}
			cid = t.creator
		}
		return activityID(cid, false)
	default:
		return ""
	}
}

func resolveTaskThreadSlot(t remoteTask) int {
	if groups == nil {
		return -1
	}
	thread := taskThreadID(t, todoSelfID())
	if thread == "" {
		return -1
	}
	for slot, r := range groups.rows {
		if r.ID == thread && r.Direct == strings.HasPrefix(thread.String(), "u") {
			return slot
		}
	}
	return -1
}

func accountTasks() {
	d := newSheet("Zalo To-Do · Công việc", nil)
	if online == nil || online.c == nil {
		d.status = "Zalo To-Do cần kết nối tài khoản"
		return
	}
	me := online.c.SelfID()
	cache := currentAccountTodoCache()
	nowMS := taskNowMS()

	d.add("AddTodo_24_Line", "Giao việc", "Chọn hội thoại và người nhận việc", func() { chooseTaskThread(accountTasks) })
	for _, f := range taskFilters {
		filter := f
		undone, overdue, done := cache.counts(filter, me, nowMS)
		var detail string
		if filter.done {
			if done > 0 {
				detail = fmt.Sprintf("%d đã hoàn thành", done)
			}
		} else {
			parts := []string{}
			if undone > 0 {
				parts = append(parts, fmt.Sprintf("%d chưa xong", undone))
			}
			if overdue > 0 {
				parts = append(parts, fmt.Sprintf("%d quá hạn", overdue))
			}
			if done > 0 {
				parts = append(parts, fmt.Sprintf("%d đã xong", done))
			}
			detail = strings.Join(parts, " · ")
		}
		sec := taskSectionDoing
		if filter.done {
			sec = taskSectionAll
		}
		d.add("icn-todo-normal", filter.label, detail, func() { taskPageSection(filter, sec, 0, "") })
	}
	syncSub := "Kiểm tra thay đổi mới nhất từ máy chủ"
	if cache.SyncedAt > 0 {
		syncSub = "Đồng bộ gần nhất · " + time.UnixMilli(cache.SyncedAt).In(time.Local).Format("15:04 02/01")
	}
	d.add("icon-outline-sync", "Đồng bộ Zalo To-Do", syncSub, func() {
		d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
			snap := currentAccountTodoCache()
			up, del, err := verifyAccountTodos(ctx, c, snap)
			if err != nil {
				return nil, err
			}
			return func() {
				persistAccountTodoCache(func(dst *accountTodoCache) {
					*dst = *snap
				})
				notice(fmt.Sprintf("Đã đồng bộ (%d cập nhật, %d đã xóa)", up, del))
				accountTasks()
			}, nil
		})
	})
}

func taskPage(f taskFilter, offset int, scroll string) {
	sec := taskSectionDoing
	if f.done {
		sec = taskSectionAll
	}
	taskPageSection(f, sec, offset, scroll)
}

func chooseTaskSection(f taskFilter, current taskSection) {
	d := newSheet("Lọc trạng thái · "+f.label, func() { taskPageSection(f, current, 0, "") })
	for _, sec := range taskSections {
		section := sec
		detail := ""
		if section == current {
			detail = "Đang chọn"
		}
		d.add("icn-todo-normal", section.label(), detail, func() {
			taskPageSection(f, section, 0, "")
		})
	}
}

func taskPageSection(f taskFilter, sec taskSection, offset int, scroll string) {
	title := f.label
	if !f.done {
		title = f.label + " · " + sec.label()
	}
	d := newSheet(title, accountTasks)
	d.hint, d.search = "Tìm trong trang này", true
	again := func() { taskPageSection(f, sec, offset, scroll) }
	if !f.done {
		d.add("outline-settings", "Bộ lọc trạng thái", sec.label()+" · Bấm để đổi", func() { chooseTaskSection(f, sec) })
	}
	d.add("icon-outline-sync", "Cập nhật", "", func() { taskPageSection(f, sec, 0, "") })
	if offset > 0 {
		d.add("caret-up", "Trang đầu", "", func() { taskPageSection(f, sec, 0, "") })
	}
	const count = 30
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		query := buildTodoListQuery(f, sec)
		q, _ := json.Marshal(query)
		raw, e := c.Board.ListTodos(ctx, map[string]any{"type": 1, "queries": string(q), "offset": offset, "limit": count, "scrollId": scroll})
		me := c.SelfID()
		if e != nil {
			// Fall back to read-only cached snapshot without wiping it, with clear error status.
			cached := currentAccountTodoCache().filter(f, sec, me, taskNowMS())
			if len(cached) > 0 {
				return func() {
					nowMS := taskNowMS()
					for _, t := range cached {
						task := t
						status := taskEffectiveStatus(task, me)
						icon := "icn-todo-list-checkbox-empty"
						if status == taskStatusDone {
							icon = "icn-todo-list-checkbox-checked"
						}
						d.add(icon, task.title, taskStatus(status)+" · "+task.dueTextAt(nowMS), func() { taskDetail(task.id, again) })
					}
					d.status = "Không tải được mới nhất · Đang xem bản đã đồng bộ"
				}, nil
			}
			return nil, e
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
		return func() {
			nowMS := taskNowMS()
			persistAccountTodoCache(func(cache *accountTodoCache) {
				for _, t := range parsed {
					cache.upsert(t)
				}
				cache.SyncedAt = nowMS
			})
			n := 0
			for _, t := range parsed {
				task := t
				if sec == taskSectionOverdue && !taskMatchesTabAndSection(task, f, sec, me, nowMS) {
					continue
				}
				n++
				status := taskEffectiveStatus(task, me)
				icon := "icn-todo-list-checkbox-empty"
				if status == taskStatusDone {
					icon = "icn-todo-list-checkbox-checked"
				}
				sub := taskStatus(status) + " · " + task.dueTextAt(nowMS)
				if task.dingTimes > 0 && status != taskStatusDone {
					sub = fmt.Sprintf("Nhắc %d lần · %s", task.dingTimes, sub)
				}
				d.add(icon, task.title, sub, func() { taskDetail(task.id, again) })
			}
			if n == 0 {
				d.status = "Danh sách công việc đang trống"
			}
			if len(rows) > 0 && (total > offset+len(rows) || total < 0 && len(rows) >= count) {
				d.add("caret-down", "Trang tiếp", "", func() { taskPageSection(f, sec, offset+len(rows), next) })
			}
		}, nil
	})
}

func fetchTask(ctx context.Context, c *zalo.Client, id model.ID) (remoteTask, error) {
	raw, e := c.Board.GetTodo(ctx, map[string]any{"id": id, "imei": c.Session().IMEI})
	if e != nil {
		return remoteTask{}, e
	}
	t := parseTask(boardObject(decodeObject(raw)))
	if t.id != id || t.title == "" {
		return remoteTask{}, errors.New("unrecognized task detail")
	}
	return t, nil
}

func taskDetail(id model.ID, back func()) {
	d := newSheet("Chi tiết công việc", back)
	again := func() { taskDetail(id, back) }
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		t, e := fetchTask(ctx, c, id)
		if e != nil {
			if msg, notFound, ok := taskErrorMessage("detail", e); ok {
				return func() {
					if notFound {
						persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(id) })
					}
					d.status = msg
				}, nil
			}
			return nil, e
		}
		me := c.SelfID()
		return func() {
			persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(t) })
			perms := taskPermissionsFor(t, me)
			statusLabel := taskStatus(taskEffectiveStatus(t, me))
			if t.dingTimes > 0 && taskEffectiveStatus(t, me) != taskStatusDone {
				statusLabel += fmt.Sprintf(" · Được nhắc %d lần", t.dingTimes)
			}
			d.add("icn-todo-normal", t.title, statusLabel, func() {
				body := t.dueText()
				if t.description != "" {
					body = t.description + "\n" + body
				}
				confirm(t.title, body, nil)
			})
			if t.description != "" {
				d.add("outline-text-file", "Mô tả", t.description, func() { confirm("Mô tả", t.description, nil) })
			}
			d.add("outline-clock", "Thời hạn", t.dueText(), nil)
			var members []messagePerson
			if validID(t.creator) {
				members = append(members, messagePerson{t.creator, "Người giao việc"})
			}
			for _, p := range t.assignees {
				members = append(members, messagePerson{p.uid, "Người nhận · " + taskStatus(p.status)})
			}
			for _, p := range t.watchers {
				members = append(members, messagePerson{p.uid, "Người theo dõi"})
			}
			d.add("icon-outline-member", "Người tham gia", fmt.Sprintf("%d người nhận · %d người theo dõi", len(t.assignees), len(t.watchers)), func() { showMessagePeople("Người tham gia", members, again) })

			if slot := resolveTaskThreadSlot(t); slot >= 0 {
				thread := groups.rows[slot].ID
				mid := field(t.extra, "msgId")
				linkLabel := "Mở hội thoại"
				if mid != "" {
					linkLabel = "Xem tin nhắn gốc"
				}
				d.add("tab-msg-act", linkLabel, people[slot].name, func() {
					dismissSheet()
					focusConversation(slot)
					if mid != "" {
						jumpMessage(slot, thread, mid, t.title)
					}
				})
			}

			if perms.canAccept {
				d.add("icn_todo_list_menu_confirm", "Nhận việc", "", func() {
					runTaskStatusUpdate(d, t, taskStatusDoing, "Nhận việc", t.title, again)
				})
			}
			if perms.canComplete {
				warn := t.title
				if perms.isCreator && !perms.isAssignee {
					warn += "\nCông việc sẽ được chuyển sang danh mục Đã xong trên cả phía bạn và người nhận."
				}
				d.add("icn_todo_list_menu_complete", "Hoàn thành", "", func() {
					runTaskStatusUpdate(d, t, taskStatusDone, "Hoàn thành công việc?", warn, again)
				})
			}
			if perms.canReopen {
				warn := t.title
				if perms.isCreator && !perms.isAssignee {
					warn += "\nNgười nhận sẽ được thông báo giao lại công việc."
				}
				d.add("icn_todo_list_menu_reopen", "Mở lại công việc", "", func() {
					runTaskStatusUpdate(d, t, taskStatusDoing, "Mở lại công việc?", warn, again)
				})
			}
			if perms.canAckRemind {
				ackDetail := ""
				if t.dingTimes > 0 {
					ackDetail = fmt.Sprintf("Bạn được nhắc nhở %d lần", t.dingTimes)
				}
				d.add("outline-reminder", "Xác nhận đã nhận lời nhắc", ackDetail, func() {
					confirm("Xác nhận lời nhắc", t.title, func() {
						if sheet != d {
							return
						}
						d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
							_, err := c.Board.AckDingTodo(ctx, map[string]any{"taskIds": []model.ID{id}})
							if err != nil {
								if msg, notFound, ok := taskErrorMessage("ack", err); ok {
									return func() {
										if notFound {
											persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(id) })
										}
										d.status = msg
									}, nil
								}
								return nil, err
							}
							return func() {
								updated := t
								updated.dingTimes = 0
								persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
								notice("Đã xác nhận lời nhắc")
								again()
							}, nil
						})
					})
				})
			}
			if perms.canEdit {
				slot := resolveTaskThreadSlot(t)
				d.add("icn-todo-list-edit", "Chỉnh sửa công việc", "", func() { editTask(t, slot, again) })
			}
			if perms.canRemind {
				d.add("icn_todo_list_menu_ping", "Nhắc cập nhật", "", func() {
					confirm("Nhắc cập nhật công việc?", t.title, func() {
						if sheet != d {
							return
						}
						d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
							_, err := c.Board.DingTodo(ctx, map[string]any{"taskIds": []model.ID{id}})
							if err != nil {
								if msg, notFound, ok := taskErrorMessage("ding", err); ok {
									return func() {
										if notFound {
											persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(id) })
										}
										d.status = msg
									}, nil
								}
								return nil, err
							}
							return func() {
								updated := t
								updated.dingTimes++
								persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
								notice("Đã gửi lời nhắc cập nhật")
								again()
							}, nil
						})
					})
				})
			}
			if perms.canDelete {
				d.remove("Xóa công việc", func() {
					confirm("Xóa công việc trên tài khoản?", t.title+"\nNgười tham gia cũng sẽ thấy thay đổi.", func() {
						if sheet != d {
							return
						}
						d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
							_, err := c.Board.DeleteTodo(ctx, map[string]any{"id": id})
							if err != nil {
								if msg, notFound, ok := taskErrorMessage("delete", err); ok {
									return func() {
										if notFound {
											persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(id) })
										}
										d.status = msg
									}, nil
								}
								return nil, err
							}
							return func() {
								persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(id) })
								dismissSheet()
								notice("Đã xóa công việc")
								if back != nil {
									back()
								}
							}, nil
						})
					})
				})
			}
			if perms.isWatcher {
				d.status = "Bạn đang theo dõi công việc này (chỉ xem)"
			}
		}, nil
	})
}

func runTaskStatusUpdate(d *deskSheet, t remoteTask, status int64, confirmTitle, confirmDetail string, after func()) {
	confirm(confirmTitle, confirmDetail, func() {
		if sheet != d {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			_, err := c.Board.UpdateTodoStatus(ctx, map[string]any{"id": t.id, "status": status, "imei": c.Session().IMEI})
			if err != nil {
				if msg, notFound, ok := taskErrorMessage("status", err); ok {
					return func() {
						if notFound {
							persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(t.id) })
						}
						d.status = msg
					}, nil
				}
				return nil, err
			}
			me := c.SelfID()
			return func() {
				updated := t
				updated.status = status
				updated.updated = taskNowMS()
				updated.assignees = slices.Clone(t.assignees)
				for idx, p := range updated.assignees {
					if p.uid == me {
						updated.assignees[idx].status = status
					}
				}
				persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(updated) })
				notice("Đã cập nhật trạng thái công việc")
				if after != nil {
					after()
				}
			}, nil
		})
	})
}

func chooseTaskThread(back func()) {
	d := newSheet("Giao việc trong hội thoại", back)
	d.hint, d.search = "Tìm bạn bè hoặc nhóm", true
	if groups == nil {
		return
	}
	for _, i := range groups.order {
		slot := i
		if hiddenChat(groups.rows[slot].ID) {
			continue
		}
		r := groups.rows[slot]
		if r.Left || r.Direct && !r.Friend {
			continue
		}
		icon := "icon-outline-member"
		if r.Direct {
			icon = "tab-contact"
		}
		d.add(icon, people[slot].name, "", func() { newTask(slot, inbox.Message{}, func() { chooseTaskThread(back) }) })
	}
}

func newTask(i int, m inbox.Message, back func()) {
	if online == nil || online.c == nil || groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].Left {
		return
	}
	r := groups.rows[i]
	target := strings.TrimPrefix(r.ID.String(), "u")
	x := map[string]any{"toUid": target, "isGroup": !r.Direct}
	if m.ID != "" && !m.Transient && !m.Recalled {
		x["msgId"] = m.ID
		x["cliMsgId"] = m.ClientID
		owner := m.UID
		if m.Self || owner == "" {
			owner = online.c.SelfID().String()
		}
		x["ownerMsgUId"] = owner
		if m.Text != "" {
			x["message"] = m.Text
		}
	}
	raw, _ := json.Marshal(x)
	title := strings.TrimSpace(m.Text)
	if len([]rune(title)) > taskMaxContentRunes {
		title = string([]rune(title)[:taskMaxContentRunes])
	}
	t := remoteTask{
		title:   title,
		due:     -1,
		status:  taskStatusWaiting,
		creator: online.c.SelfID(),
		extra:   boardObject(raw),
	}
	if r.Direct && validID(model.ID(target)) {
		t.assignees = []taskPerson{{model.ID(target), taskStatusWaiting}}
	}
	editTask(t, i, back)
}

func taskNames(list []taskPerson) string {
	var labels []string
	for _, v := range list {
		name := "Thành viên " + v.uid.String()
		if online != nil && online.c != nil && v.uid == online.c.SelfID() {
			name = "Bạn"
		} else if groups != nil {
			for j, r := range groups.rows {
				if r.Direct && r.ID == "u"+v.uid && j < len(people) {
					name = people[j].name
					break
				}
			}
		}
		labels = append(labels, name)
	}
	return strings.Join(labels, ", ")
}

func editTaskDueDate(t remoteTask, i int, back func()) {
	again := func() { editTask(t, i, back) }
	d := newSheet("Thời hạn công việc", again)
	now := taskNow()
	presets := []struct {
		label    string
		dateType int64
	}{
		{"Không thời hạn", taskDateNone},
		{"Hôm nay", taskDateToday},
		{"Ngày mai", taskDateTomorrow},
		{"Ngày kia", taskDateDayAfterTomorrow},
		{"Tuần sau", taskDateNextWeek},
	}
	for _, pr := range presets {
		dt := pr.dateType
		dueMS := computeTaskDuePreset(now, dt)
		sub := "Bỏ thời hạn"
		if dueMS > 0 {
			sub = time.UnixMilli(dueMS).In(time.Local).Format("15:04 · 02/01/2006")
		}
		d.add("outline-clock", pr.label, sub, func() {
			t.due, t.dateType = dueMS, dt
			again()
		})
	}
	d.add("outline-calendar", "Chọn ngày giờ khác", "Định dạng 15:04 31/12/2026", func() {
		value := ""
		if t.due > 0 {
			value = time.UnixMilli(t.due).In(time.Local).Format("15:04 02/01/2006")
		}
		form("Thời hạn", "15:04 31/12/2026 · Để trống nếu không có", value, "Lưu", func() { editTaskDueDate(t, i, back) }, func(s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				t.due, t.dateType = -1, taskDateNone
				again()
				return
			}
			at, e := time.ParseInLocation("15:04 02/01/2006", s, time.Local)
			if e != nil || at.UnixMilli() <= taskNowMS() {
				sheet.status = "Nhập giờ và ngày trong tương lai"
				return
			}
			t.due, t.dateType = at.UnixMilli(), taskDateCustom
			again()
		})
	})
}

func editTask(t remoteTask, i int, back func()) {
	title := "Giao việc"
	if t.id != "" {
		title = "Chỉnh sửa công việc"
	} else if i >= 0 && i < len(people) {
		title += " · " + people[i].name
	}
	d := newSheet(title, back)
	again := func() { editTask(t, i, back) }
	d.add("edit-name", "Tên công việc", t.title, func() {
		form("Tên công việc", "Nhập nội dung công việc", t.title, "Lưu", again, func(s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				sheet.status = "Nhập tên công việc"
				return
			}
			if len([]rune(s)) > taskMaxContentRunes {
				sheet.status = fmt.Sprintf("Tên công việc tối đa %d ký tự", taskMaxContentRunes)
				return
			}
			t.title = s
			again()
		})
	})
	d.add("outline-text-file", "Mô tả", t.description, func() {
		form("Mô tả", "Nhập tiêu đề/mô tả ngắn (tùy chọn)", t.description, "Lưu", again, func(s string) {
			s = strings.TrimSpace(s)
			if len([]rune(s)) > taskMaxDescRunes {
				sheet.status = fmt.Sprintf("Mô tả công việc tối đa %d ký tự", taskMaxDescRunes)
				return
			}
			t.description = s
			again()
		})
	})
	d.add("outline-clock", "Thời hạn", t.dueText(), func() {
		editTaskDueDate(t, i, back)
	})
	for _, watch := range []bool{false, true} {
		isWatch := watch
		label, list := "Người nhận việc", t.assignees
		if isWatch {
			label, list = "Người theo dõi", t.watchers
		}
		var fn func()
		if i >= 0 {
			fn = func() { taskPeople(i, t, isWatch, back) }
		}
		d.add("icon-outline-member", label, taskNames(list), fn)
	}
	if mid := field(t.extra, "msgId"); mid != "" {
		msgPreview := field(t.extra, "message")
		if msgPreview == "" {
			msgPreview = "Tin nhắn #" + mid
		}
		d.add("outline-reply", "Liên kết tin nhắn gốc", msgPreview, nil)
	}
	label := "Giao việc"
	if t.id != "" {
		label = "Lưu thay đổi"
	}
	d.add("icn-todo-list-checkbox-checked", label, "", func() {
		validated, msg := validateRemoteTask(t, taskNowMS())
		if msg != "" {
			d.status = msg
			return
		}
		detail := title + "\n" + validated.title + "\nNgười nhận: " + taskNames(validated.assignees) + "\n" + validated.dueText()
		if len(validated.watchers) > 0 {
			detail += "\nTheo dõi: " + taskNames(validated.watchers)
		}
		confirm(label, detail, func() {
			if sheet != d {
				return
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				saved, err := saveTaskAndReturn(ctx, c, validated)
				if err != nil {
					if errMsg, notFound, ok := taskErrorMessage(map[bool]string{true: "create", false: "update"}[validated.id == ""], err); ok {
						return func() {
							if notFound && validated.id != "" {
								persistAccountTodoCache(func(cache *accountTodoCache) { cache.remove(validated.id) })
							}
							d.status = errMsg
						}, nil
					}
					return nil, err
				}
				return func() {
					if saved.id != "" {
						persistAccountTodoCache(func(cache *accountTodoCache) { cache.upsert(saved) })
					}
					dismissSheet()
					notice("Đã lưu công việc")
					if back != nil {
						back()
					}
				}, nil
			})
		})
	})
}

func taskPeople(i int, t remoteTask, watch bool, back func()) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r := groups.rows[i]
	cancel := func() { editTask(t, i, back) }
	label := "Người nhận việc"
	if watch {
		label = "Người theo dõi"
	}
	d := newSheet(label, cancel)
	d.hint, d.search, d.ok = "Tìm theo tên", true, "Xong"
	list, other := t.assignees, t.watchers
	if watch {
		list, other = other, list
	}
	list = slices.Clone(list)
	d.accept = func(string) {
		if watch {
			t.watchers = list
		} else {
			t.assignees = list
		}
		editTask(t, i, back)
	}
	var peers []personChoice
	for j, v := range groups.rows {
		if v.Direct {
			peers = append(peers, personChoice{slot: j, id: model.ID(strings.TrimPrefix(v.ID.String(), "u")), name: people[j].name, avatar: v.Avatar})
		}
	}
	add := func(p personChoice) {
		if !validID(p.id) || slices.ContainsFunc(other, func(a taskPerson) bool { return a.uid == p.id }) {
			return
		}
		pos := len(d.rows)
		person := p
		mark := func() int { return slices.IndexFunc(list, func(a taskPerson) bool { return a.uid == person.id }) }
		refresh := func() {
			icon := "icn-todo-list-checkbox-empty"
			if mark() >= 0 {
				icon = "icn-todo-list-checkbox-checked"
			}
			d.rows[pos].icon = icon
		}
		if person.name == "" {
			person.name = "Thành viên " + person.id.String()
		}
		d.add("", person.name, person.role, func() {
			if k := mark(); k >= 0 {
				list = slices.Delete(list, k, k+1)
			} else {
				list = append(list, taskPerson{person.id, taskStatusWaiting})
			}
			refresh()
		})
		refresh()
	}
	me := online.c.SelfID()
	add(personChoice{id: me, name: "Bạn"})
	if r.Direct {
		id := model.ID(strings.TrimPrefix(r.ID.String(), "u"))
		if id != me {
			add(personChoice{id: id, name: people[i].name})
		}
		return
	}
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, e := c.Group.GetInfo(ctx, r.ID)
		if e != nil || g == nil || g.GroupID.StripGroupPrefix() != r.ID.StripGroupPrefix() {
			return nil, errors.New("cannot load members")
		}
		members := groupRoster(g, peers)
		return func() {
			for _, p := range members {
				if p.id != me {
					add(p)
				}
			}
		}, nil
	})
}

func saveTask(ctx context.Context, c *zalo.Client, t remoteTask) error {
	_, err := saveTaskAndReturn(ctx, c, t)
	return err
}

func saveTaskAndReturn(ctx context.Context, c *zalo.Client, t remoteTask) (remoteTask, error) {
	validated, msg := validateRemoteTask(t, taskNowMS())
	if msg != "" {
		return remoteTask{}, errors.New(msg)
	}
	t = validated
	ids := func(list []taskPerson) string {
		out := make([]model.ID, 0, len(list))
		for _, p := range list {
			out = append(out, p.uid)
		}
		b, _ := json.Marshal(out)
		return string(b)
	}
	extraMap := t.extra
	if extraMap == nil {
		extraMap = object{}
	}
	extra, e := json.Marshal(extraMap)
	if e != nil {
		return remoteTask{}, e
	}
	req := map[string]any{
		"assignees":       ids(t.assignees),
		"watchers":        ids(t.watchers),
		"content":         t.title,
		"description":     t.description,
		"dueDate":         t.due,
		"dateDefaultType": t.dateType,
		"extra":           string(extra),
		"status":          t.status,
	}
	if len(t.schedule) > 0 {
		req["schedule"] = t.schedule
	}
	if t.id == "" {
		req["src"] = 5
		if field(t.extra, "msgId") != "" {
			req["src"] = 2
		}
		req["imei"] = c.Session().IMEI
		raw, err := c.Board.CreateTodo(ctx, req)
		if err != nil {
			return remoteTask{}, err
		}
		created := parseTask(boardObject(decodeObject(raw)))
		if created.id != "" {
			if created.title == "" {
				created.title = t.title
			}
			if created.creator == "" {
				created.creator = c.SelfID()
			}
			if len(created.assignees) == 0 {
				created.assignees = slices.Clone(t.assignees)
			}
			if len(created.watchers) == 0 {
				created.watchers = slices.Clone(t.watchers)
			}
			if created.extra == nil {
				created.extra = t.extra
			}
			return created, nil
		}
		return t, nil
	}
	old, e := fetchTask(ctx, c, t.id)
	if e != nil {
		return remoteTask{}, e
	}
	if old.creator != c.SelfID() || old.incomplete {
		return remoteTask{}, errors.New("not permitted to edit task")
	}
	if t.updated > 0 && old.updated != t.updated {
		return remoteTask{}, errors.New("task changed")
	}
	req["id"], req["creator"], req["updateTime"] = t.id, t.creator, old.updated
	raw, err := c.Board.UpdateTodo(ctx, req)
	if err != nil {
		return remoteTask{}, err
	}
	updated := parseTask(boardObject(decodeObject(raw)))
	if updated.id != "" && updated.title != "" {
		return updated, nil
	}
	t.updated = taskNowMS()
	return t, nil
}
