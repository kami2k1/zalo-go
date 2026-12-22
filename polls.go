package main

import (
	"context"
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
	pollMaxQuestionRunes = 200
	pollMaxOptionRunes   = 120
	pollMinOptions       = 2
	pollMaxOptions       = 30
	pollRememberLimit    = 40
)

var pollNow = time.Now

func pollNowMS() int64 { return pollNow().UnixMilli() }

func pollCurrentUserID() model.ID {
	if online != nil && online.c != nil {
		return online.c.SelfID()
	}
	return "self"
}

func pollIsExpired(p model.Poll, nowMS int64) bool {
	return p.ExpiredTime > 0 && p.ExpiredTime <= nowMS
}

func pollIsClosed(p model.Poll, nowMS int64) bool {
	return p.Closed || pollIsExpired(p, nowMS)
}

func pollResultsHidden(p model.Poll, nowMS int64) bool {
	return p.HideVotePreview && !pollIsClosed(p, nowMS) && !p.Joined
}

// Original Zalo PC rule (compact-app-pc.pretty.js group-poll-detail-v3):
// Once a participant votes on a hide-vote-preview poll, their choice is locked
// and cannot be changed or extended with new options.
func pollLockedAfterVote(p model.Poll, nowMS int64) bool {
	return !pollIsClosed(p, nowMS) && p.HideVotePreview && p.Joined
}

func pollCanAddOption(p model.Poll, nowMS int64) bool {
	return !pollIsClosed(p, nowMS) && p.AllowAddNewOption && !pollLockedAfterVote(p, nowMS) && len(p.Options) < pollMaxOptions
}

func pollIsGroupAdmin(g *model.GroupInfo, me model.ID) bool {
	if g == nil || !validID(me) {
		return false
	}
	return g.CreatorID == me || slices.Contains(g.AdminIDs, me)
}

func pollCanCreateInGroup(g *model.GroupInfo, me model.ID) (bool, string) {
	if g != nil && g.Setting.LockCreatePoll != 0 && !pollIsGroupAdmin(g, me) {
		return false, "Chỉ trưởng/phó nhóm được phép tạo bình chọn"
	}
	return true, ""
}

// Original Zalo PC rule (compact-app-pc.pretty.js:367713-368070):
// When lockSendMsg is enabled on the group, non-admin members cannot vote or add options.
func pollCanInteractInGroup(g *model.GroupInfo, me model.ID) (bool, string) {
	if g != nil && g.Setting.LockSendMsg != 0 && !pollIsGroupAdmin(g, me) {
		return false, "Chỉ trưởng/phó nhóm được gửi tin nhắn và bình chọn trong nhóm này"
	}
	return true, ""
}

func pollCanClose(p model.Poll, g *model.GroupInfo, me model.ID, nowMS int64) bool {
	if pollIsClosed(p, nowMS) || me == "" {
		return false
	}
	if p.Creator != "" && p.Creator == me {
		return true
	}
	return pollIsGroupAdmin(g, me)
}

func pollTotalVotes(p model.Poll) int {
	total := 0
	for _, opt := range p.Options {
		if opt.Votes > 0 {
			total += opt.Votes
		}
	}
	return total
}

func pollUniqueVoterCount(p model.Poll) int {
	if p.IsAnonymous {
		return 0
	}
	seen := make(map[model.ID]struct{})
	for _, opt := range p.Options {
		for _, v := range opt.Voters {
			if v != "" {
				seen[v] = struct{}{}
			}
		}
	}
	return len(seen)
}

func pollCanViewVoters(p model.Poll, nowMS int64) bool {
	return !p.IsAnonymous && !pollResultsHidden(p, nowMS) && pollTotalVotes(p) > 0
}

func pollDeadlineText(expiredMS, nowMS int64) string {
	if expiredMS <= 0 {
		return "Không có thời hạn"
	}
	formatted := time.UnixMilli(expiredMS).In(time.Local).Format("15:04 · 02/01/2006")
	if expiredMS <= nowMS {
		return "Đã hết hạn · " + formatted
	}
	return "Kết thúc lúc " + formatted
}

func pollVoterName(uid model.ID, me model.ID) string {
	if uid == me || uid == "self" {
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

func pollErrorMessage(action string, err error) (string, bool) {
	if err == nil {
		return "", false
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch action {
		case "create":
			if apiErr.ErrorCode == 166 || apiErr.ErrorCode == 216 || apiErr.ErrorCode == 170 {
				return "Chỉ trưởng/phó nhóm được phép tạo bình chọn", true
			}
			return "Tạo bình chọn không thành công. Vui lòng thử lại.", true
		case "end":
			if apiErr.ErrorCode == 166 || apiErr.ErrorCode == 216 || apiErr.ErrorCode == 170 {
				return "Bạn không có quyền khóa bình chọn này", true
			}
			return "Khóa bình chọn không thành công. Vui lòng thử lại.", true
		case "vote":
			if apiErr.ErrorCode == 212 || apiErr.ErrorCode == 166 {
				return "Bình chọn đã kết thúc hoặc không còn khả dụng", true
			}
			return "Bình chọn không thành công. Vui lòng thử lại.", true
		case "add_option":
			if apiErr.ErrorCode == 166 || apiErr.ErrorCode == 216 {
				return "Không thể thêm phương án cho bình chọn này", true
			}
			return "Thêm phương án không thành công. Vui lòng thử lại.", true
		case "share":
			return "Gửi bình chọn vào nhóm không thành công.", true
		case "detail":
			return "Có lỗi xảy ra khi lấy thông tin bình chọn.", true
		}
	}
	return "", false
}

func validatePollQuestion(s string) (string, string) {
	s = strings.TrimSpace(s)
	n := len([]rune(s))
	if n == 0 || n > pollMaxQuestionRunes {
		return "", fmt.Sprintf("Nhập câu hỏi từ 1 đến %d ký tự", pollMaxQuestionRunes)
	}
	return s, ""
}

func validatePollOption(s string, existing []string, replaceIdx int) (string, string) {
	s = strings.TrimSpace(s)
	n := len([]rune(s))
	if n == 0 || n > pollMaxOptionRunes {
		return "", fmt.Sprintf("Nhập từ 1 đến %d ký tự", pollMaxOptionRunes)
	}
	if replaceIdx < 0 && len(existing) >= pollMaxOptions {
		return "", fmt.Sprintf("Tối đa %d phương án", pollMaxOptions)
	}
	for k, v := range existing {
		if k != replaceIdx && strings.EqualFold(strings.TrimSpace(v), s) {
			return "", "Phương án đã tồn tại"
		}
	}
	return s, ""
}

func validateCreatePollReq(req zalo.CreatePollReq, nowMS int64) (zalo.CreatePollReq, string) {
	q, msg := validatePollQuestion(req.Question)
	if msg != "" {
		return req, "Nhập câu hỏi và ít nhất hai phương án"
	}
	req.Question = q
	clean := make([]string, 0, len(req.Options))
	for _, raw := range req.Options {
		opt := strings.TrimSpace(raw)
		if opt == "" {
			continue
		}
		if len([]rune(opt)) > pollMaxOptionRunes {
			return req, fmt.Sprintf("Mỗi phương án tối đa %d ký tự", pollMaxOptionRunes)
		}
		for _, prev := range clean {
			if strings.EqualFold(prev, opt) {
				return req, "Phương án đã tồn tại"
			}
		}
		clean = append(clean, opt)
	}
	if len(clean) < pollMinOptions {
		return req, "Nhập câu hỏi và ít nhất hai phương án"
	}
	if len(clean) > pollMaxOptions {
		return req, fmt.Sprintf("Tối đa %d phương án", pollMaxOptions)
	}
	if req.ExpiredTime > 0 && req.ExpiredTime <= nowMS {
		return req, "Chọn thời gian trong tương lai"
	}
	req.Options = clean
	// Original Zalo PC invariant: hide_vote_preview disables allow_add_new_option.
	if req.HideVotePreview {
		req.AllowAddNewOption = false
	}
	return req, ""
}

func applyLocalPollVote(p model.Poll, me model.ID, picked map[int64]bool, nowMS int64) (model.Poll, error) {
	if pollIsClosed(p, nowMS) {
		return p, errors.New("poll is closed or expired")
	}
	if pollLockedAfterVote(p, nowMS) {
		return p, errors.New("cannot change vote on hide-preview poll")
	}
	if me == "" {
		me = "self"
	}
	countPicked := 0
	for _, opt := range p.Options {
		if picked[opt.OptionID] {
			countPicked++
		}
	}
	if !p.AllowMultiChoices && countPicked > 1 {
		return p, errors.New("multiple choices not allowed")
	}
	out := p
	out.Options = make([]model.PollOption, len(p.Options))
	for j, opt := range p.Options {
		opt.Voters = slices.Clone(opt.Voters)
		idx := slices.Index(opt.Voters, me)
		wasVoted := idx >= 0
		wantVote := picked[opt.OptionID]
		if wantVote && !wasVoted {
			opt.Voters = append(opt.Voters, me)
			opt.Votes++
		} else if !wantVote && wasVoted {
			opt.Voters = slices.Delete(opt.Voters, idx, idx+1)
			if opt.Votes > 0 {
				opt.Votes--
			}
		}
		out.Options[j] = opt
	}
	out.Joined = countPicked > 0
	out.UpdatedTime = nowMS
	return out, nil
}

func applyLocalPollAddOption(p model.Poll, text string, nowMS int64) (model.Poll, error) {
	if pollIsClosed(p, nowMS) {
		return p, errors.New("poll is closed or expired")
	}
	if !pollCanAddOption(p, nowMS) {
		return p, errors.New("adding options is not allowed")
	}
	existing := make([]string, len(p.Options))
	var maxID int64
	for j, opt := range p.Options {
		existing[j] = opt.Content
		if opt.OptionID > maxID {
			maxID = opt.OptionID
		}
	}
	clean, msg := validatePollOption(text, existing, -1)
	if msg != "" {
		return p, errors.New(msg)
	}
	out := p
	out.Options = append(slices.Clone(p.Options), model.PollOption{
		OptionID: maxID + 1,
		Content:  clean,
	})
	out.UpdatedTime = nowMS
	return out, nil
}

func applyLocalPollClose(p model.Poll, g *model.GroupInfo, me model.ID, nowMS int64) (model.Poll, error) {
	if pollIsClosed(p, nowMS) {
		return p, errors.New("poll already closed")
	}
	if !pollCanClose(p, g, me, nowMS) {
		return p, errors.New("Bạn không có quyền khóa bình chọn này")
	}
	out := p
	out.Closed = true
	out.UpdatedTime = nowMS
	return out, nil
}

func pollCardPayload(p model.Poll, nowMS int64) json.RawMessage {
	hidden := pollResultsHidden(p, nowMS)
	closed := pollIsClosed(p, nowMS)
	type wireOption struct {
		OptionID int64      `json:"option_id"`
		Content  string     `json:"content"`
		Votes    int        `json:"vote"`
		Voters   []model.ID `json:"voters,omitempty"`
	}
	type wirePoll struct {
		PollID            int64        `json:"poll_id"`
		Question          string       `json:"question"`
		Creator           model.ID     `json:"creator,omitempty"`
		Closed            bool         `json:"closed"`
		ExpiredTime       int64        `json:"expired_time,omitempty"`
		AllowMultiChoices bool         `json:"allow_multi_choices"`
		AllowAddNewOption bool         `json:"allow_add_new_option"`
		IsAnonymous       bool         `json:"is_anonymous"`
		HideVotePreview   bool         `json:"hide_vote_preview"`
		TotalVotes        int          `json:"totalVotes"`
		Options           []wireOption `json:"options,omitempty"`
	}
	w := wirePoll{
		PollID:            p.PollID,
		Question:          p.Question,
		Creator:           p.Creator,
		Closed:            closed,
		ExpiredTime:       p.ExpiredTime,
		AllowMultiChoices: p.AllowMultiChoices,
		AllowAddNewOption: p.AllowAddNewOption,
		IsAnonymous:       p.IsAnonymous,
		HideVotePreview:   p.HideVotePreview,
	}
	for _, opt := range p.Options {
		wo := wireOption{
			OptionID: opt.OptionID,
			Content:  opt.Content,
		}
		if !hidden {
			wo.Votes = opt.Votes
			w.TotalVotes += opt.Votes
			if !p.IsAnonymous && len(opt.Voters) > 0 {
				wo.Voters = slices.Clone(opt.Voters)
			}
		}
		w.Options = append(w.Options, wo)
	}
	b, _ := json.Marshal(w)
	return b
}

func pollMessageMatchesID(m inbox.Message, pollID int64) bool {
	if pollID <= 0 || m.Recalled {
		return false
	}
	x := m.Details()
	c := x.Card(m)
	if c.Type != inbox.MsgTypePoll {
		return false
	}
	if id, err := c.PollID.Int64(); err == nil && id == pollID {
		return true
	}
	if c.Poll != nil {
		if id, err := c.Poll.PollID.Int64(); err == nil && id == pollID {
			return true
		}
	}
	return false
}

func updatePollMessageExtra(m *inbox.Message, p model.Poll, nowMS int64) bool {
	if m == nil || !pollMessageMatchesID(*m, p.PollID) {
		return false
	}
	x := m.Details()
	x.Version = 1
	x.Type = inbox.MsgTypePoll
	x.Payload = pollCardPayload(p, nowMS)
	x.PayloadOmitted = false
	encoded := x.Encode()
	if encoded == "" {
		return false
	}
	changed := m.Extra != encoded
	m.Extra = encoded
	if p.Question != "" {
		wantText := "[Bình chọn] " + p.Question
		if m.Text != wantText {
			m.Text = wantText
			changed = true
		}
	}
	return changed
}

// updateArchivedPollMessage atomically upserts an encrypted poll card in
// history.db (updating body in-place when not recalled, without closing the
// archive writer queue).
func updateArchivedPollMessage(a *archive, groupID model.ID, m inbox.Message) {
	if a == nil || a.db == nil || a.aead == nil || groupID == "" || m.ID == "" || m.Transient {
		return
	}
	if m.ThreadID == "" {
		m.ThreadID = groupID.String()
	}
	a.flushMu.Lock()
	defer a.flushMu.Unlock()
	aad := make([]byte, 28)
	thread, mid := aad[:12:12], aad[12:]
	copy(thread, a.tag(groupID.String()))
	copy(mid, a.tag(m.ID))
	body, err := json.Marshal(m)
	if err != nil {
		return
	}
	sealed := a.aead.Seal(nil, nil, body, aad)
	clear(body)
	tx, err := a.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	sealThread := a.aead.Seal(nil, nil, []byte(groupID), thread)
	if _, err := tx.Exec("INSERT OR IGNORE INTO thread_keys(thread,identity) VALUES(?,?)", thread, sealThread); err != nil {
		return
	}
	if _, err := tx.Exec(
		"INSERT INTO history(thread,mid,ts,hidden,body) VALUES(?,?,?,0,?) ON CONFLICT(thread,mid) DO UPDATE SET body=excluded.body WHERE hidden=0",
		thread, mid, m.At, sealed,
	); err != nil {
		return
	}
	_ = tx.Commit()
}

// syncPollTimeline updates matching timeline poll cards in RAM, local sample DB,
// and encrypted archive so votes, new options, expiry, and lock states reflect immediately.
func syncPollTimeline(groupID model.ID, p model.Poll) int {
	if p.PollID <= 0 || (p.Question == "" && !p.Closed && len(p.Options) == 0) {
		return 0
	}
	nowMS := pollNowMS()
	updated := 0
	if groups != nil {
		for _, slice := range [][]inbox.Message{groups.page, groups.history, groups.board} {
			for idx := range slice {
				if updatePollMessageExtra(&slice[idx], p, nowMS) {
					updated++
					if online != nil && online.archive != nil && groupID != "" {
						updateArchivedPollMessage(online.archive, groupID, slice[idx])
					}
				}
			}
		}
	}
	if local != nil {
		extra := inbox.Extra{Version: 1, Type: inbox.MsgTypePoll, Payload: pollCardPayload(p, nowMS)}.Encode()
		if extra != "" {
			rows, err := local.Query("SELECT mid, data FROM message_extras")
			if err == nil {
				var mids []int64
				for rows.Next() {
					var mid int64
					var data string
					if rows.Scan(&mid, &data) == nil && pollMessageMatchesID(inbox.Message{Extra: data}, p.PollID) {
						mids = append(mids, mid)
					}
				}
				rows.Close()
				for _, mid := range mids {
					_, _ = local.Exec("UPDATE message_extras SET data=? WHERE mid=?", extra, mid)
					if p.Question != "" {
						_, _ = local.Exec("UPDATE messages SET body=? WHERE id=?", "[Bình chọn] "+p.Question, mid)
					}
					updated++
				}
				if len(mids) > 0 {
					local.loadPage()
				}
			}
		}
	}
	return updated
}

func rememberPoll(id model.ID, p model.Poll) bool {
	id = model.ID(id.StripGroupPrefix())
	if id == "" || p.PollID <= 0 {
		return false
	}
	if groups == nil {
		return false
	}
	o := personal()
	list := o.Polls[id]
	j := slices.IndexFunc(list, func(v model.Poll) bool { return v.PollID == p.PollID })
	if j >= 0 && p.Question == "" && !p.Closed && len(p.Options) == 0 {
		// OnPollUpdate stub: bump existing poll to top without erasing cached details.
		if j > 0 {
			existing := list[j]
			list = slices.Delete(list, j, j+1)
			o.Polls[id] = append([]model.Poll{existing}, list...)
			return o.save()
		}
		return true
	}
	stored := p
	stored.Raw = nil
	stored.Options = slices.Clone(p.Options)
	if live || stored.IsAnonymous {
		// Never cache voter lists in live mode or for anonymous polls; reopening in
		// live mode always fetches fresh results via PollService.GetDetail.
		for k := range stored.Options {
			stored.Options[k].Voters = nil
		}
	}
	if j >= 0 {
		list = slices.Delete(list, j, j+1)
	}
	if len(list) >= pollRememberLimit {
		list = list[:pollRememberLimit-1]
	}
	o.Polls[id] = append([]model.Poll{stored}, list...)
	ok := o.save()
	if p.Question != "" || p.Closed || len(p.Options) > 0 {
		syncPollTimeline(id, p)
	}
	return ok
}

func findCachedPoll(id model.ID, pollID int64) (model.Poll, bool) {
	if groups == nil || id == "" || pollID <= 0 {
		return model.Poll{}, false
	}
	id = model.ID(id.StripGroupPrefix())
	for _, p := range personal().Polls[id] {
		if p.PollID == pollID {
			return p, true
		}
	}
	return model.Poll{}, false
}

func parseBoardPolls(raw json.RawMessage) []model.Poll {
	topics, _, ok := pinSnapshot(raw)
	if !ok {
		rows := objects(raw, "items", "topics", "data")
		for _, row := range rows {
			topics = append(topics, parseTopic(row))
		}
	}
	var out []model.Poll
	seen := map[int64]bool{}
	for _, t := range topics {
		if t.Kind != 3 && len(t.Raw["poll_id"]) == 0 && len(t.Params["poll_id"]) == 0 {
			continue
		}
		pid := boardNumber(t.Raw, "poll_id", boardNumber(t.Params, "poll_id", 0))
		if pid <= 0 {
			if n, err := t.ID.Int64(); err == nil {
				pid = n
			}
		}
		if pid <= 0 || seen[pid] {
			continue
		}
		seen[pid] = true
		question := field(t.Raw, "question", "title")
		if question == "" {
			question = field(t.Params, "question", "title")
		}
		if question == "" && t.Title != "Bình chọn" {
			question = t.Title
		}
		out = append(out, model.Poll{
			PollID:      pid,
			Question:    question,
			Creator:     t.Owner,
			ExpiredTime: boardNumber(t.Raw, "expired_time", boardNumber(t.Params, "expired_time", 0)),
			Closed:      string(t.Raw["closed"]) == "true" || boardNumber(t.Raw, "closed", 0) != 0,
		})
	}
	return out
}

func syncBoardPolls(ctx context.Context, c *zalo.Client, gid model.ID) ([]model.Poll, error) {
	raw, err := c.Board.List(ctx, gid, 0, 1, 30, "")
	if err != nil {
		return nil, err
	}
	return parseBoardPolls(raw), nil
}

func pollListSubtitle(p model.Poll, nowMS int64) string {
	if p.Closed {
		return "Đã khóa bình chọn"
	}
	if pollIsExpired(p, nowMS) {
		return "Đã hết hạn · " + time.UnixMilli(p.ExpiredTime).In(time.Local).Format("15:04 02/01")
	}
	parts := []string{}
	if p.ExpiredTime > 0 {
		parts = append(parts, "Hạn "+time.UnixMilli(p.ExpiredTime).In(time.Local).Format("15:04 02/01"))
	} else {
		parts = append(parts, "Đang mở")
	}
	if pollResultsHidden(p, nowMS) {
		parts = append(parts, "Ẩn kết quả")
	} else if votes := pollTotalVotes(p); votes > 0 {
		parts = append(parts, fmt.Sprintf("%d lượt chọn", votes))
	}
	if p.IsAnonymous {
		parts = append(parts, "Ẩn danh")
	}
	return strings.Join(parts, " · ")
}

func pollList(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	r := groups.rows[i]
	if r.Direct {
		notice("Bình chọn chỉ dùng trong nhóm")
		return
	}
	id := model.ID(r.ID.StripGroupPrefix())
	d := newSheet("Bình chọn", nil)
	if r.Left {
		d.status = "Bạn không còn trong nhóm này"
	} else {
		d.add("outline-add-list", "Tạo bình chọn", people[i].name, func() {
			startCreatePoll(i)
		})
	}
	if online != nil && !r.Left {
		d.add("icon-outline-sync", "Cập nhật danh sách bình chọn", "", func() {
			d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
				found, err := syncBoardPolls(ctx, c, r.ID)
				if err != nil {
					return nil, err
				}
				return func() {
					for k := len(found) - 1; k >= 0; k-- {
						rememberPoll(id, found[k])
					}
					pollList(i)
				}, nil
			})
		})
	}
	nowMS := pollNowMS()
	for _, p := range personal().Polls[id] {
		question := p.Question
		if question == "" {
			question = fmt.Sprintf("Bình chọn #%d", p.PollID)
		}
		pollCopy := p
		d.add("outline-poll", question, pollListSubtitle(pollCopy, nowMS), func() { openPoll(i, pollCopy) })
	}
}

func startCreatePoll(i int) {
	if groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].Direct || groups.rows[i].Left {
		return
	}
	id := groups.rows[i].ID
	if online == nil {
		editPoll(i, zalo.CreatePollReq{GroupID: id, AllowAddNewOption: true})
		return
	}
	d := newSheet("Tạo bình chọn", func() { pollList(i) })
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		g, err := c.Group.GetInfo(ctx, id)
		if err == nil && g != nil {
			if ok, reason := pollCanCreateInGroup(g, c.SelfID()); !ok {
				return func() { d.status = reason }, nil
			}
		}
		return func() { editPoll(i, zalo.CreatePollReq{GroupID: id, AllowAddNewOption: true}) }, nil
	})
}

func editPollDeadline(i int, req zalo.CreatePollReq) {
	back := func() { editPoll(i, req) }
	d := newSheet("Thời hạn bình chọn", back)
	now := pollNow()
	d.add("outline-clock", "Không có thời hạn", "", func() {
		req.ExpiredTime = 0
		back()
	})
	presets := []struct {
		label string
		at    time.Time
	}{
		{"Sau 1 giờ", now.Add(time.Hour)},
		{"Sau 4 giờ", now.Add(4 * time.Hour)},
		{"Sau 24 giờ", now.Add(24 * time.Hour)},
		{"Sau 3 ngày", now.Add(72 * time.Hour)},
		{"Sau 7 ngày", now.Add(7 * 24 * time.Hour)},
	}
	for _, pr := range presets {
		target := pr.at
		d.add("outline-clock", pr.label, target.In(time.Local).Format("15:04 · 02/01/2006"), func() {
			req.ExpiredTime = target.UnixMilli()
			back()
		})
	}
	d.add("outline-calendar", "Chọn ngày giờ cụ thể", "Định dạng 15:04 31/12/2026", func() {
		initial := ""
		if req.ExpiredTime > 0 {
			initial = time.UnixMilli(req.ExpiredTime).In(time.Local).Format("15:04 02/01/2006")
		}
		form("Thời hạn bình chọn", "15:04 31/12/2026 · Để trống nếu không giới hạn", initial, "Xác nhận", func() { editPollDeadline(i, req) }, func(s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				req.ExpiredTime = 0
				back()
				return
			}
			at, err := time.ParseInLocation("15:04 02/01/2006", s, time.Local)
			if err != nil || at.UnixMilli() <= pollNowMS() {
				sheet.status = "Chọn thời gian trong tương lai (15:04 31/12/2026)"
				return
			}
			req.ExpiredTime = at.UnixMilli()
			back()
		})
	})
	if req.ExpiredTime > 0 {
		d.remove("Xóa thời hạn", func() {
			req.ExpiredTime = 0
			back()
		})
	}
}

func editPoll(i int, req zalo.CreatePollReq) {
	if groups == nil || i < 0 || i >= len(groups.rows) || groups.rows[i].Direct || groups.rows[i].Left {
		return
	}
	back := func() { pollList(i) }
	d := newSheet("Tạo bình chọn", back)
	again := func() { editPoll(i, req) }
	d.add("edit-name", "Câu hỏi", req.Question, func() {
		form("Câu hỏi", "Đặt câu hỏi bình chọn", req.Question, "Lưu", again, func(s string) {
			clean, msg := validatePollQuestion(s)
			if msg != "" {
				sheet.status = msg
				return
			}
			req.Question = clean
			again()
		})
	})
	limit := min(pollMaxOptions, len(req.Options)+1)
	for j := 0; j < limit; j++ {
		idx := j
		label, old := "Thêm phương án", ""
		if idx < len(req.Options) {
			old = req.Options[idx]
			label = fmt.Sprintf("Phương án %d", idx+1)
		}
		d.add("outline-add-list", label, old, func() {
			replaceIdx := -1
			if idx < len(req.Options) {
				replaceIdx = idx
			}
			x := form(label, "Nhập lựa chọn", old, "Lưu", again, func(s string) {
				clean, msg := validatePollOption(s, req.Options, replaceIdx)
				if msg != "" {
					sheet.status = msg
					return
				}
				if idx < len(req.Options) {
					req.Options[idx] = clean
				} else {
					req.Options = append(req.Options, clean)
				}
				again()
			})
			if old != "" {
				x.remove("Xóa phương án", func() { req.Options = slices.Delete(req.Options, idx, idx+1); again() })
			}
		})
	}
	d.add("outline-clock", "Thời hạn bình chọn", pollDeadlineText(req.ExpiredTime, pollNowMS()), func() {
		editPollDeadline(i, req)
	})
	multiState := "Tắt"
	if req.AllowMultiChoices {
		multiState = "Bật"
	}
	d.add("outline-settings", "Chọn nhiều phương án", multiState, func() {
		req.AllowMultiChoices = !req.AllowMultiChoices
		again()
	})
	addOptState := "Tắt"
	if req.HideVotePreview {
		addOptState = "Tắt (đang bật ẩn kết quả)"
	} else if req.AllowAddNewOption {
		addOptState = "Bật"
	}
	d.add("outline-settings", "Có thể thêm phương án", addOptState, func() {
		if req.HideVotePreview {
			d.status = "Không thể bật thêm phương án khi đang ẩn kết quả trước khi bình chọn"
			return
		}
		req.AllowAddNewOption = !req.AllowAddNewOption
		again()
	})
	anonState := "Tắt"
	if req.IsAnonymous {
		anonState = "Bật"
	}
	d.add("outline-settings", "Ẩn người bình chọn", anonState, func() {
		req.IsAnonymous = !req.IsAnonymous
		again()
	})
	hideState := "Tắt"
	if req.HideVotePreview {
		hideState = "Bật"
	}
	d.add("outline-settings", "Ẩn kết quả khi chưa bình chọn", hideState, func() {
		req.HideVotePreview = !req.HideVotePreview
		if req.HideVotePreview {
			req.AllowAddNewOption = false
		}
		again()
	})
	d.ok = "Tạo bình chọn"
	d.accept = func(string) {
		validated, msg := validateCreatePollReq(req, pollNowMS())
		if msg != "" {
			d.status = msg
			return
		}
		summary := people[i].name + "\n" + validated.Question + "\n• " + strings.Join(validated.Options, "\n• ")
		if validated.ExpiredTime > 0 {
			summary += "\n" + pollDeadlineText(validated.ExpiredTime, pollNowMS())
		}
		confirm("Tạo bình chọn", summary, func() {
			if local != nil {
				nowMS := pollNowMS()
				p := model.Poll{
					PollID:            nowMS,
					Question:          validated.Question,
					Creator:           "self",
					AllowMultiChoices: validated.AllowMultiChoices,
					AllowAddNewOption: validated.AllowAddNewOption,
					HideVotePreview:   validated.HideVotePreview,
					IsAnonymous:       validated.IsAnonymous,
					CreatedTime:       nowMS,
					UpdatedTime:       nowMS,
					ExpiredTime:       validated.ExpiredTime,
				}
				for j, s := range validated.Options {
					p.Options = append(p.Options, model.PollOption{OptionID: int64(j + 1), Content: s})
				}
				if rememberPoll(validated.GroupID, p) {
					postSamplePoll(i, p)
					showPoll(i, p)
				}
				return
			}
			d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
				if g, gErr := c.Group.GetInfo(ctx, validated.GroupID); gErr == nil && g != nil {
					if ok, reason := pollCanCreateInGroup(g, c.SelfID()); !ok {
						return func() { d.status = reason }, nil
					}
				}
				p, e := c.Poll.Create(ctx, validated)
				if e != nil {
					if msg, ok := pollErrorMessage("create", e); ok {
						return func() { d.status = msg }, nil
					}
					return nil, e
				}
				if p == nil || p.PollID <= 0 {
					return nil, errors.New("missing poll")
				}
				return func() { rememberPoll(validated.GroupID, *p); openPoll(i, *p) }, nil
			})
		})
	}
}

func openPoll(i int, p model.Poll) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	if local != nil {
		if cached, ok := findCachedPoll(groups.rows[i].ID, p.PollID); ok && (len(p.Options) == 0 || p.Question == "") {
			p = cached
		}
		showPoll(i, p)
		return
	}
	d := newSheet("Bình chọn", func() { pollList(i) })
	gid := groups.rows[i].ID
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		latest, e := c.Poll.GetDetail(ctx, p.PollID)
		if e != nil {
			if msg, ok := pollErrorMessage("detail", e); ok {
				return func() { d.status = msg }, nil
			}
			return nil, e
		}
		if latest == nil || latest.PollID != p.PollID {
			return nil, errors.New("invalid poll")
		}
		var gInfo *model.GroupInfo
		if !groups.rows[i].Direct && !groups.rows[i].Left {
			if g, ge := c.Group.GetInfo(ctx, gid); ge == nil && g != nil && g.GroupID.StripGroupPrefix() == gid.StripGroupPrefix() {
				gInfo = g
			}
		}
		return func() {
			rememberPoll(gid, *latest)
			showPollWithRole(i, *latest, gInfo)
		}, nil
	})
}

func showPollVoters(i int, p model.Poll, g *model.GroupInfo) {
	back := func() { showPollWithRole(i, p, g) }
	d := newSheet("Chi tiết bình chọn", back)
	nowMS := pollNowMS()
	if p.IsAnonymous {
		d.status = "Người tham gia không thể thấy người khác bình chọn"
		return
	}
	if pollResultsHidden(p, nowMS) {
		d.status = "Kết quả đang ẩn cho đến khi bạn bình chọn"
		return
	}
	me := pollCurrentUserID()
	for _, opt := range p.Options {
		if opt.Votes <= 0 {
			continue
		}
		names := make([]string, 0, len(opt.Voters))
		for _, uid := range opt.Voters {
			if uid != "" {
				names = append(names, pollVoterName(uid, me))
			}
		}
		detail := fmt.Sprintf("%d lượt chọn", opt.Votes)
		if len(names) > 0 {
			detail += " · " + strings.Join(names, ", ")
		}
		content := opt.Content
		d.add("outline-poll", content, detail, func() {
			body := fmt.Sprintf("%d lượt bình chọn", opt.Votes)
			if len(names) > 0 {
				body += "\n• " + strings.Join(names, "\n• ")
			}
			confirm(content, body, nil)
		})
	}
	if len(d.rows) == 0 {
		d.status = "Chưa có lượt bình chọn nào"
	}
}

func pollHeaderDetail(p model.Poll, groupName string, me model.ID, nowMS int64) string {
	parts := []string{}
	if p.Creator != "" {
		parts = append(parts, "Tạo bởi "+pollVoterName(p.Creator, me))
	} else if groupName != "" {
		parts = append(parts, groupName)
	}
	if p.AllowMultiChoices {
		parts = append(parts, "Chọn nhiều phương án")
	} else {
		parts = append(parts, "Chỉ chọn một phương án")
	}
	if p.IsAnonymous {
		parts = append(parts, "Ẩn danh")
	}
	if p.HideVotePreview {
		parts = append(parts, "Ẩn kết quả trước khi chọn")
	}
	if p.ExpiredTime > 0 {
		parts = append(parts, pollDeadlineText(p.ExpiredTime, nowMS))
	}
	return strings.Join(parts, " · ")
}

func showPoll(i int, p model.Poll) {
	showPollWithRole(i, p, nil)
}

func showPollWithRole(i int, p model.Poll, g *model.GroupInfo) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	id := model.ID(groups.rows[i].ID.StripGroupPrefix())
	me := pollCurrentUserID()
	nowMS := pollNowMS()
	d := newSheet("Bình chọn", func() { pollList(i) })
	headerDetail := pollHeaderDetail(p, people[i].name, me, nowMS)
	d.add("outline-poll", p.Question, headerDetail, func() {
		confirm("Bình chọn", p.Question+"\n"+headerDetail, nil)
	})
	picked := map[int64]bool{}
	p.Options = slices.Clone(p.Options)
	closed := pollIsClosed(p, nowMS)
	lockedAfterVote := pollLockedAfterVote(p, nowMS)
	canInteract, interactReason := pollCanInteractInGroup(g, me)
	hidden := pollResultsHidden(p, nowMS)
	totalVotes := pollTotalVotes(p)
	refresh := func() { openPoll(i, p) }
	save := func(next model.Poll) {
		if rememberPoll(id, next) {
			showPollWithRole(i, next, g)
		}
	}
	update := func() {
		for j, v := range p.Options {
			row := &d.rows[j+1]
			row.icon = "icn-todo-list-checkbox-empty"
			if picked[v.OptionID] {
				row.icon = "icn-todo-list-checkbox-checked"
			}
		}
	}
	for _, v := range p.Options {
		opt := v
		picked[opt.OptionID] = slices.Contains(opt.Voters, me)
		sub := fmt.Sprintf("%d lượt chọn", opt.Votes)
		if hidden {
			sub = "Ẩn kết quả khi chưa bình chọn"
		} else if totalVotes > 0 {
			sub = fmt.Sprintf("%d lượt chọn (%d%%)", opt.Votes, opt.Votes*100/totalVotes)
		}
		d.add("", opt.Content, sub, func() {
			if closed || lockedAfterVote || !canInteract {
				confirm("Phương án", opt.Content+"\n"+sub, nil)
				return
			}
			old := picked[opt.OptionID]
			if !p.AllowMultiChoices {
				clear(picked)
			}
			picked[opt.OptionID] = !old
			update()
		})
	}
	update()

	if pollCanViewVoters(p, nowMS) {
		voterCount := pollUniqueVoterCount(p)
		countText := fmt.Sprintf("%d lượt bình chọn", totalVotes)
		if voterCount > 0 {
			countText = fmt.Sprintf("%d người bình chọn, %d lượt bình chọn", voterCount, totalVotes)
		}
		d.add("icon-outline-member", "Xem chi tiết bình chọn", countText, func() {
			showPollVoters(i, p, g)
		})
	} else if p.IsAnonymous && !hidden && totalVotes > 0 {
		d.add("icon-outline-member", "Bình chọn ẩn danh", fmt.Sprintf("%d lượt bình chọn · Ẩn người bình chọn", totalVotes), nil)
	}

	if closed {
		if p.Closed {
			d.status = "Bình chọn đã đóng"
		} else {
			d.status = "Bình chọn đã hết hạn"
		}
		return
	}

	if !canInteract {
		d.status = interactReason
	} else if lockedAfterVote {
		d.status = "Không thể thay đổi bình chọn"
	} else {
		d.ok = "Bình chọn"
		d.accept = func(string) {
			if pollIsClosed(p, pollNowMS()) {
				d.status = "Bình chọn đã hết hạn"
				return
			}
			if ok, reason := pollCanInteractInGroup(g, me); !ok {
				d.status = reason
				return
			}
			var ids []int64
			var texts []string
			for _, v := range p.Options {
				if picked[v.OptionID] {
					ids = append(ids, v.OptionID)
					texts = append(texts, v.Content)
				}
			}
			if len(ids) == 0 && !p.Joined {
				d.status = "Chọn một phương án"
				return
			}
			if len(ids) == 0 {
				texts = []string{"Bỏ phiếu đã chọn"}
			}
			title := "Xác nhận bình chọn"
			body := p.Question + "\n" + strings.Join(texts, "\n")
			if p.HideVotePreview && len(ids) > 0 {
				title = "Ẩn kết quả khi chưa bình chọn"
				body += "\nBạn không thể thay đổi lựa chọn sau khi bình chọn."
			}
			confirm(title, body, func() {
				if local != nil {
					next, err := applyLocalPollVote(p, me, picked, pollNowMS())
					if err != nil {
						d.status = friendlyErrorVN(err, "Không thể gửi bình chọn")
						return
					}
					save(next)
					return
				}
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					if gLatest, ge := c.Group.GetInfo(ctx, groups.rows[i].ID); ge == nil && gLatest != nil {
						if ok, reason := pollCanInteractInGroup(gLatest, c.SelfID()); !ok {
							return func() { d.status = reason }, nil
						}
					}
					updated, e := c.Poll.Vote(ctx, p.PollID, ids)
					if e != nil {
						if msg, ok := pollErrorMessage("vote", e); ok {
							return func() { d.status = msg }, nil
						}
						return nil, e
					}
					if updated != nil && updated.PollID == p.PollID && len(updated.Options) > 0 {
						return func() {
							rememberPoll(id, *updated)
							showPollWithRole(i, *updated, g)
						}, nil
					}
					return refresh, nil
				})
			})
		}
	}

	if canInteract && pollCanAddOption(p, nowMS) {
		d.add("outline-add-list", "Thêm phương án", "", func() {
			form("Thêm phương án", "Nhập nội dung", "", "Thêm", func() { showPollWithRole(i, p, g) }, func(s string) {
				if pollIsClosed(p, pollNowMS()) {
					sheet.status = "Bình chọn đã hết hạn"
					return
				}
				existing := make([]string, len(p.Options))
				for j, opt := range p.Options {
					existing[j] = opt.Content
				}
				clean, msg := validatePollOption(s, existing, -1)
				if msg != "" {
					sheet.status = msg
					return
				}
				if local != nil {
					next, err := applyLocalPollAddOption(p, clean, pollNowMS())
					if err != nil {
						sheet.status = friendlyErrorVN(err, "Không thể thêm phương án")
						return
					}
					save(next)
					return
				}
				confirm("Thêm phương án", clean, func() {
					cur := sheet
					if cur == nil {
						return
					}
					cur.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
						if gLatest, ge := c.Group.GetInfo(ctx, groups.rows[i].ID); ge == nil && gLatest != nil {
							if ok, reason := pollCanInteractInGroup(gLatest, c.SelfID()); !ok {
								return func() { cur.status = reason }, nil
							}
						}
						_, e := c.Poll.AddOption(ctx, p.PollID, clean)
						if e != nil {
							if errMsg, ok := pollErrorMessage("add_option", e); ok {
								return func() { cur.status = errMsg }, nil
							}
							return nil, e
						}
						return refresh, nil
					})
				})
			})
		})
	}

	if online != nil && !groups.rows[i].Left {
		d.add("outline-share", "Gửi vào nhóm", people[i].name, func() {
			confirm("Gửi bình chọn vào nhóm", p.Question+"\n"+people[i].name, func() {
				if sheet != d {
					return
				}
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					_, e := c.Poll.Share(ctx, p.PollID)
					if e != nil {
						if errMsg, ok := pollErrorMessage("share", e); ok {
							return func() { d.status = errMsg }, nil
						}
						return nil, e
					}
					return func() { notice("Đã gửi bình chọn vào nhóm") }, nil
				})
			})
		})
		d.add("icon-outline-sync", "Cập nhật kết quả", "", refresh)
	}

	if pollCanClose(p, g, me, nowMS) {
		d.remove("Kết thúc bình chọn", func() {
			confirm("Khóa bình chọn?", p.Question+"\nBạn không thể mở lại sau khi khóa bình chọn này.", func() {
				if local != nil {
					next, err := applyLocalPollClose(p, g, me, pollNowMS())
					if err != nil {
						d.status = friendlyErrorVN(err, "Không thể kết thúc bình chọn")
						return
					}
					save(next)
					return
				}
				d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
					if gLatest, ge := c.Group.GetInfo(ctx, groups.rows[i].ID); ge == nil && gLatest != nil {
						if !pollCanClose(p, gLatest, c.SelfID(), pollNowMS()) {
							return func() { d.status = "Bạn không có quyền khóa bình chọn này" }, nil
						}
					}
					e := c.Poll.End(ctx, p.PollID)
					if e != nil {
						if errMsg, ok := pollErrorMessage("end", e); ok {
							return func() { d.status = errMsg }, nil
						}
						return nil, e
					}
					return func() {
						closedPoll := p
						closedPoll.Closed = true
						rememberPoll(id, closedPoll)
						openPoll(i, closedPoll)
					}, nil
				})
			})
		})
	}
}

func postSamplePoll(i int, p model.Poll) bool {
	if local == nil {
		return false
	}
	tx, err := local.Begin()
	if err != nil {
		return false
	}
	defer tx.Rollback()
	at := p.CreatedTime
	if at <= 0 {
		at = pollNowMS()
	}
	res, err := tx.Exec("INSERT INTO messages(cid,at,sender,body,self) VALUES(?,?,'Bạn',?,1)", i, at, "[Bình chọn] "+p.Question)
	if err != nil {
		return false
	}
	mid, err := res.LastInsertId()
	if err != nil {
		return false
	}
	extra := inbox.Extra{Version: 1, Type: inbox.MsgTypePoll, Payload: pollCardPayload(p, at)}.Encode()
	if extra != "" {
		if _, err = tx.Exec("INSERT INTO message_extras(mid,data) VALUES(?,?)", mid, extra); err != nil {
			return false
		}
	}
	if err = tx.Commit(); err != nil {
		return false
	}
	local.reload()
	return true
}

func postSampleExtra(i int, text string) bool {
	if local == nil {
		return false
	}
	if !local.exec("INSERT INTO messages(cid,at,sender,body,self) VALUES(?,?,'Bạn',?,1)", i, pollNowMS(), text) {
		return false
	}
	local.reload()
	return true
}
