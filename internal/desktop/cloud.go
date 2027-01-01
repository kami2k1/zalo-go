package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	cloudOfMeTitle       = "My Documents"
	cloudOfMeLegacyTitle = "Cloud của tôi"
)

func cloudOfMeDisplayName(c *zalo.Client) string {
	if c != nil {
		if name := strings.TrimSpace(c.Send2MeDisplayName("VI")); name != "" {
			return name
		}
	}
	return cloudOfMeTitle
}

func cloudOfMeLegacyName(c *zalo.Client) string {
	if c != nil {
		if name := strings.TrimSpace(c.Send2MeLegacyDisplayName("VI")); name != "" {
			return name
		}
	}
	return cloudOfMeLegacyTitle
}

func cloudOfMeIcon(c *zalo.Client, filled bool) string {
	if c == nil || c.UseMyDocumentIcon() {
		if filled {
			return "MyDocs_24_Filled"
		}
		return "MyDocs_24_Line"
	}
	if filled {
		return "Cloud_28_Filled"
	}
	return "Cloud_24_Line"
}

func cloudOfMeIconForOnline(filled bool) string {
	if online != nil {
		return cloudOfMeIcon(online.c, filled)
	}
	return cloudOfMeIcon(nil, filled)
}

func isCloudOfMeTitle(name string) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(trimmed, cloudOfMeTitle) ||
		strings.EqualFold(trimmed, cloudOfMeLegacyTitle) ||
		strings.EqualFold(trimmed, "My Cloud") {
		return true
	}
	if online != nil && online.c != nil {
		if n := strings.TrimSpace(online.c.Send2MeDisplayName("VI")); n != "" && strings.EqualFold(trimmed, n) {
			return true
		}
		if leg := strings.TrimSpace(online.c.Send2MeLegacyDisplayName("VI")); leg != "" && strings.EqualFold(trimmed, leg) {
			return true
		}
	}
	return false
}

// cloudOfMeUID resolves the account's Cloud of Me destination dynamically from
// core Client.SendToMeID (CORE-0142). It never hardcodes a fallback UID.
func cloudOfMeUID(c *zalo.Client) model.ID {
	if c == nil {
		return ""
	}
	id := model.ID(strings.TrimPrefix(strings.TrimSpace(c.SendToMeID().String()), "u"))
	if !validID(id) {
		return ""
	}
	return id
}

func cloudOfMeThreadID(c *zalo.Client) model.ID {
	id := cloudOfMeUID(c)
	if id == "" {
		return ""
	}
	return model.ID("u" + id.String())
}

func isCloudOfMeThread(c *zalo.Client, id model.ID) bool {
	target := cloudOfMeUID(c)
	if target == "" || id == "" {
		return false
	}
	raw := model.ID(strings.TrimPrefix(strings.TrimSpace(id.String()), "u"))
	return raw == target
}

func ensureCloudOfMeStore(c *zalo.Client, s *inbox.Store) (model.ID, bool) {
	tid := cloudOfMeThreadID(c)
	if tid == "" || s == nil {
		return "", false
	}
	if online != nil && online.archive != nil && online.c == c {
		online.archive.SetCloudThread(tid)
	}
	// Record SendToMeID so My Documents is NEVER misclassified as an Official Account.
	s.SetSendToMeID(tid)
	// Describe (not DescribeFriend) so My Documents appears cleanly in chat lists
	// without polluting the contacts/friends picker.
	s.Describe(tid, cloudOfMeDisplayName(c), 0)
	return tid, true
}

func cloudOfMeOperation(c *zalo.Client, text string) (operation, error) {
	tid := cloudOfMeThreadID(c)
	if tid == "" {
		return operation{}, errors.New("cloud of me unavailable")
	}
	if strings.TrimSpace(text) == "" {
		return operation{}, errors.New("empty message")
	}
	return operation{action: "send", id: tid, direct: true, text: text}, nil
}

func openCloudOfMe() bool {
	if online == nil || groups == nil || groups.store == nil {
		// In offline/sample mode, navigate to an existing My Documents / Cloud của tôi thread if present,
		// and NEVER silently fall back to local personalList("saved").
		if groups != nil {
			for i, r := range groups.rows {
				if isCloudOfMeTitle(r.Name) || (i < len(people) && isCloudOfMeTitle(people[i].name)) {
					dismissSheet()
					closeZCloudPopover()
					if switchMainNavTab != nil {
						switchMainNavTab("messages")
					}
					focusConversation(i)
					focus = "draft"
					return true
				}
			}
		}
		notice(cloudOfMeTitle + " chỉ dùng trong phiên đã đăng nhập")
		return false
	}
	name := cloudOfMeDisplayName(online.c)
	tid, ok := ensureCloudOfMeStore(online.c, groups.store)
	if !ok {
		notice("Tài khoản chưa cung cấp mã " + name)
		return false
	}
	groups.other = false
	groups.clearFilterLabelsAndStatus()
	groups.refresh()
	idx := callSlot(tid)
	if idx < 0 {
		notice("Không mở được " + name)
		return false
	}
	dismissSheet()
	closeZCloudPopover()
	if switchMainNavTab != nil {
		switchMainNavTab("messages")
	}
	focusConversation(idx)
	focus = "draft"
	return true
}

type cloudCursor struct {
	mid string
	old bool
}
type cloudBatch struct {
	next      cloudCursor
	more      bool
	isOld     bool
	exhausted bool
	minMID    string
	maxMID    string
	messages  []inbox.Message
	recalls   []string
	deletes   []model.Message
}

func cloudTargetID(id model.ID) (bare model.ID, isDirect bool) {
	s := strings.TrimSpace(id.String())
	if strings.HasPrefix(s, "u") {
		return model.ID(strings.TrimPrefix(s, "u")), true
	}
	return model.ID(model.ID(s).StripGroupPrefix()), false
}

func isThreadOAID(id model.ID) bool {
	if id == "" || !strings.HasPrefix(id.String(), "u") {
		return false
	}
	if online != nil && online.c != nil && isCloudOfMeThread(online.c, id) {
		return false
	}
	if getPeerHeaderMeta(id).IsOA {
		return true
	}
	if groups != nil {
		for _, r := range groups.rows {
			if r.ID == id {
				return r.IsOA
			}
		}
	}
	return false
}

// isCloudHistorySupported reports whether /api/cm/* cloud history is supported
// for id, and whether the server's /api/cm/* RPC requires the wire isOA=1 query
// parameter. Note: SendToMe ("My Documents") is NEVER an Official Account in UI
// or inbox.Store (Row.IsOA is always false), even though Zalo's /api/cm/*
// endpoint expects wire isOA=1 to retrieve SendToMe history pages.
func isCloudHistorySupported(c *zalo.Client, id model.ID) (supported bool, useOAEndpoint bool) {
	if id == "" {
		return false, false
	}
	if isCloudOfMeThread(c, id) {
		return true, true
	}
	bare, isDirect := cloudTargetID(id)
	if !validID(bare) {
		return false, false
	}
	if isDirect {
		if isThreadOAID(id) {
			return true, true
		}
		return false, false
	}
	return true, false
}

func cloudFlag(raw json.RawMessage) bool {
	return string(raw) == "true" || string(raw) == "1" || string(raw) == "\"1\""
}
func cloudDecode(raw json.RawMessage, id, self model.ID) (cloudBatch, error) {
	return parseCloudBatch(raw, id, self, false)
}
func parseCloudBatch(raw json.RawMessage, id, self model.ID, jump bool) (cloudBatch, error) {
	bare, _ := cloudTargetID(id)
	if !validID(bare) {
		return cloudBatch{}, errors.New("invalid cloud response")
	}
	obj := decodeObject(raw)
	if len(obj) == 0 {
		return cloudBatch{}, errors.New("invalid cloud response")
	}
	var envelopeCheck struct {
		GroupMsgs json.RawMessage `json:"groupMsgs"`
		Msgs      json.RawMessage `json:"msgs"`
	}
	if json.Unmarshal(obj, &envelopeCheck) != nil || (len(envelopeCheck.GroupMsgs) == 0 && len(envelopeCheck.Msgs) == 0) {
		return cloudBatch{}, errors.New("invalid cloud response")
	}
	page, err := zalo.ParseCloudHistoryPage(obj)
	if err != nil {
		return cloudBatch{}, errors.New("invalid cloud response")
	}
	return convertCloudPage(page, id, self, jump)
}

func convertCloudPage(page zalo.CloudHistoryPage, id, self model.ID, jump bool) (cloudBatch, error) {
	var b cloudBatch
	bare, isDirect := cloudTargetID(id)
	if !validID(bare) || len(page.Messages) > 100 {
		return b, errors.New("invalid cloud response")
	}
	if page.GroupID != "" {
		pageBare := strings.TrimPrefix(page.GroupID.StripGroupPrefix(), "u")
		if pageBare != bare.String() && (!isDirect || self == "" || pageBare != self.String()) {
			return b, errors.New("invalid cloud response")
		}
	}
	threadID := bare
	if isDirect {
		threadID = model.ID("u" + bare.String())
	}
	b.isOld = page.IsOld
	b.more = !jump && page.HasMore
	b.next = cloudCursor{mid: strings.TrimSpace(page.LastMsgID.String()), old: page.IsOld}

	trackMID := func(mid string) {
		mid = strings.TrimSpace(mid)
		if mid == "" || mid == "0" || len(mid) > 128 {
			return
		}
		if b.minMID == "" || compareMID(mid, b.minMID) < 0 {
			b.minMID = mid
		}
		if b.maxMID == "" || compareMID(mid, b.maxMID) > 0 {
			b.maxMID = mid
		}
	}
	trackMID(page.MinMsgID.String())
	trackMID(page.MaxMsgID.String())

	nowMS := time.Now().UnixMilli()
	seen := map[model.ID]bool{}
	undone := map[string]bool{}
	for _, m := range page.Messages {
		if m.IsE2EE {
			continue
		}
		if isDirect {
			toBare := strings.TrimPrefix(m.IDTo.StripGroupPrefix(), "u")
			if toBare != "" && toBare != "0" && toBare != bare.String() && (self == "" || toBare != self.String()) {
				continue
			}
		} else {
			if m.IDTo.StripGroupPrefix() != bare.String() {
				continue
			}
		}
		if m.MsgType.IsHistoryControl() {
			// A controls-only page still has to advance a missing server
			// cursor. The event ID is never the ID of a message to delete.
			if mid := m.GlobalMsgID; mid != "" && mid != "0" {
				trackMID(mid.String())
			} else {
				trackMID(m.MsgID.String())
			}
		}
		if m.MsgType == model.MsgTypeDelete {
			if isDirect && !m.IsGroup {
				b.deletes = append(b.deletes, m)
			}
			continue
		}
		if m.MsgType == model.MsgTypeUndo {
			var u struct{ GlobalMsgID model.ID }
			if json.Unmarshal(m.RawContent, &u) == nil && !u.GlobalMsgID.IsEmpty() && u.GlobalMsgID != "0" && len(u.GlobalMsgID) <= 128 {
				undone[u.GlobalMsgID.String()] = true
				b.recalls = append(b.recalls, u.GlobalMsgID.String())
			}
			continue
		}
		if m.MsgID == "" || len(m.MsgID) > 128 || seen[m.MsgID] || m.TimestampMS <= 0 || len(m.UIDFrom) > 128 || len(m.CliMsgID) > 128 || len(m.SenderName) > inbox.MaxPreview {
			continue
		}
		isSelf := m.UIDFrom == "0" || (self != "" && self == m.UIDFrom)
		if m.UIDFrom == "0" && self != "" {
			m.UIDFrom = self
		}
		v := inbox.FromModel(m, threadID, isSelf)
		if len(v.Text) > inbox.MaxBody {
			continue
		}
		if v.GlobalID == "" {
			if !m.GlobalMsgID.IsEmpty() && len(m.GlobalMsgID) <= 128 {
				v.GlobalID = m.GlobalMsgID.String()
			} else {
				v.GlobalID = m.MsgID.String()
			}
		}
		if m.Quote != nil && len(m.Quote.Msg) > inbox.MaxPreview {
			v.Quote = ""
		}
		v.Expires = inbox.Expiry(v.At, m.TTL)
		v.Transient = m.TTL != 0
		v.Expire(nowMS)
		seen[m.MsgID] = true
		trackMID(v.GlobalMsgID())
		b.messages = append(b.messages, v)
	}
	applyCloudRecalls(b.messages, undone)
	b.exhausted = !jump && !page.HasMore && len(b.messages) == 0
	if b.more {
		if b.next.mid == "" || b.next.mid == "0" {
			if b.minMID != "" && b.minMID != "0" {
				b.next.mid = b.minMID
			} else {
				return cloudBatch{}, errors.New("invalid cursor")
			}
		}
		if len(b.next.mid) > 128 {
			return cloudBatch{}, errors.New("invalid cursor")
		}
	}
	return b, nil
}

func applyCloudRecalls(messages []inbox.Message, undone map[string]bool) {
	if len(undone) == 0 {
		return
	}
	for i, m := range messages {
		if undone[m.ID] || (m.GlobalID != "" && undone[m.GlobalID]) {
			messages[i].Recall()
		}
	}
}

func (b cloudBatch) segment(anchorEndMID string) (cloudSegment, bool) {
	startMID := strings.TrimSpace(b.minMID)
	endMID := strings.TrimSpace(b.maxMID)
	anchor := strings.TrimSpace(anchorEndMID)
	if anchor != "" && anchor != "0" && anchor != zalo.MaxCloudMsgID {
		if endMID == "" || compareMID(anchor, endMID) > 0 {
			endMID = anchor
		}
		if startMID == "" {
			startMID = anchor
		}
	}
	if startMID == "" && endMID == "" {
		if b.exhausted {
			return cloudSegment{StartMID: "0", EndMID: zalo.MaxCloudMsgID, IsOld: b.isOld}, true
		}
		return cloudSegment{}, false
	}
	if startMID == "" {
		startMID = endMID
	}
	if endMID == "" {
		endMID = startMID
	}
	return cloudSegment{
		StartMID:  startMID,
		EndMID:    endMID,
		IsOld:     b.isOld,
		UpdatedAt: time.Now().UnixMilli(),
	}, true
}

func collectLocalGlobalMsgIDs(list []inbox.Message) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, min(50, len(list)))
	seen := make(map[string]struct{}, min(50, len(list)))
	for _, m := range list {
		if m.HasProvisionalID() {
			continue
		}
		gid := strings.TrimSpace(m.GlobalMsgID())
		if gid == "" || gid == "0" {
			continue
		}
		if _, dup := seen[gid]; dup {
			continue
		}
		seen[gid] = struct{}{}
		out = append(out, gid)
		if len(out) >= 50 {
			break
		}
	}
	return out
}

type cloudFetch func(context.Context, model.ID, cloudCursor) (cloudBatch, error)

func fetchCloudHistoryPage(ctx context.Context, c *zalo.Client, id model.ID, cur cloudCursor, localMsgIDs []string) (cloudBatch, error) {
	if c == nil || c.Cloud == nil {
		return cloudBatch{}, errors.New("cloud service unavailable")
	}
	bare, _ := cloudTargetID(id)
	globalMID := model.ID(strings.TrimSpace(cur.mid))
	if globalMID == "" || globalMID == "0" {
		globalMID = zalo.MaxCloudMsgID
	}
	_, isOA := isCloudHistorySupported(c, id)
	req := zalo.CloudHistoryReq{
		GroupID:     bare,
		GlobalMsgID: globalMID,
		Count:       50,
		LocalMsgIDs: localMsgIDs,
		IsOA:        isOA,
	}
	var (
		page zalo.CloudHistoryPage
		err  error
	)
	if cur.old {
		page, err = c.Cloud.FetchOldV2(ctx, req)
	} else {
		page, err = c.Cloud.FetchRecentV2(ctx, req)
	}
	if err != nil {
		return cloudBatch{}, err
	}
	cur.mid = globalMID.String()
	return convertCloudHistoryPage(page, id, c.SelfID(), cur)
}

// Manual scrolling and offline gap recovery must follow the same cursor.
func convertCloudHistoryPage(page zalo.CloudHistoryPage, id, self model.ID, cur cloudCursor) (cloudBatch, error) {
	// Old history pages can omit isOld. Once we have switched endpoints,
	// keep the next checkpoint on the old endpoint too.
	page.IsOld = page.IsOld || cur.old
	batch, err := convertCloudPage(page, id, self, false)
	if err != nil {
		return cloudBatch{}, err
	}
	// A recent tier can end on an empty page with a separate old-history
	// cursor. Never invent a cursor or retry a terminal old page.
	if !cur.old && batch.isOld && batch.exhausted && validCheckpointMID(batch.next.mid) &&
		compareMID(batch.next.mid, cur.mid) < 0 {
		batch.more, batch.exhausted = true, false
	}
	return batch, nil
}

func fetchCloudRangeV2(ctx context.Context, c *zalo.Client, a *archive, id model.ID, targetMID string, msgJump bool, localMsgIDs []string) (cloudBatch, error) {
	if c == nil || c.Cloud == nil {
		return cloudBatch{}, errors.New("cloud service unavailable")
	}
	supported, isOA := isCloudHistorySupported(c, id)
	if !supported {
		return cloudBatch{}, errors.New("cloud range unsupported for thread")
	}
	bare, _ := cloudTargetID(id)
	req := zalo.CloudHistoryReq{
		GroupID:     bare,
		GlobalMsgID: model.ID(strings.TrimSpace(targetMID)),
		Count:       50,
		LocalMsgIDs: localMsgIDs,
		IsOA:        isOA,
		MsgJump:     msgJump,
	}
	page, err := c.Cloud.FetchRangeV2(ctx, req)
	if err != nil {
		return cloudBatch{}, err
	}
	batch, err := convertCloudPage(page, id, c.SelfID(), msgJump)
	if err != nil {
		return cloudBatch{}, err
	}
	if a != nil {
		a.RecordDocumentDeletes(id, batch.deletes)
		batch.messages = a.afterDeletion(id, batch.messages)
		if err := a.redact(ctx, id, batch.messages); err != nil {
			return cloudBatch{}, err
		}
		for _, mid := range batch.recalls {
			a.Forget(id, mid)
		}
		for _, m := range batch.messages {
			if !m.Transient {
				a.Put(id, m)
			}
		}
		if seg, ok := batch.segment(""); ok {
			_ = a.UpsertCloudSegment(id, seg)
		}
	}
	return batch, nil
}

func cloudReader(c *zalo.Client) cloudFetch {
	return func(ctx context.Context, id model.ID, cur cloudCursor) (cloudBatch, error) {
		return fetchCloudHistoryPage(ctx, c, id, cur, nil)
	}
}
func (b cloudBatch) records(id model.ID) []record {
	batch := make([]record, 0, len(b.messages)+len(b.recalls))
	for _, mid := range b.recalls {
		batch = append(batch, record{id: id, msg: inbox.Message{ID: mid, At: time.Now().UnixMilli()}, recall: true})
	}
	for _, m := range b.messages {
		if m.Transient || m.ID == "" {
			continue
		}
		batch = append(batch, record{id: id, msg: m, recall: m.Recalled})
	}
	return batch
}

var errCloudSyncBusy = errors.New("cloud sync already running")

func syncCloud(ctx context.Context, a *archive, id model.ID, cur cloudCursor, fetch cloudFetch, progress func(int, int)) (cloudCursor, int, error) {
	return syncCloudPages(ctx, a, id, cur, fetch, progress, nil)
}

func syncCloudPages(ctx context.Context, a *archive, id model.ID, cur cloudCursor, fetch cloudFetch, progress func(int, int), documents *documentHistoryJob) (cloudCursor, int, error) {
	bare, direct := cloudTargetID(id)
	if a == nil || !validID(bare) {
		return cur, 0, errors.New("invalid archive or group")
	}
	if !a.cloudMu.TryLock() {
		return cur, 0, errCloudSyncBusy
	}
	defer a.cloudMu.Unlock()
	if documents != nil {
		// A different reader may have finished while we waited for cloudMu.
		var current bool
		if err := a.reader().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM preferences WHERE k=? AND v=?)", pendingDocumentHistoryKey, documents.saved).Scan(&current); err != nil {
			return cur, 0, err
		}
		if !current {
			return cur, 0, errDocumentHistorySuperseded
		}
	}
	seen := map[cloudCursor]bool{}
	total := 0
	for page := 1; page <= 20; page++ {
		if ctx.Err() != nil {
			return cur, total, ctx.Err()
		}
		if seen[cur] {
			return cur, total, errors.New("repeated cursor")
		}
		seen[cur] = true
		b, err := fetch(ctx, id, cur)
		if err != nil {
			return cur, total, err
		}
		a.RecordDocumentDeletes(id, b.deletes)
		b.messages = a.afterDeletion(id, b.messages)
		if err = a.redact(ctx, id, b.messages); err != nil {
			return cur, total, err
		}
		batch := b.records(id)
		if ctx.Err() != nil {
			return cur, total, ctx.Err()
		}
		cp := cloudCheckpoint{id: bare, direct: direct, documents: documents}
		if b.more {
			if b.next.mid == "" || seen[b.next] {
				return cur, total, errors.New("repeated or empty cursor")
			}
			cp.next = b.next
		}
		checkpoint := &cp
		if err = a.flushPage(batch, checkpoint); err != nil {
			return cur, total, err
		}
		if seg, ok := b.segment(cur.mid); ok {
			_ = a.UpsertCloudSegment(id, seg)
		}
		for _, m := range b.messages {
			if !m.Transient {
				total++
			}
		}
		progress(page, total)
		if !b.more {
			return cloudCursor{}, total, nil
		}
		cur = b.next
	}
	return cur, total, nil
}
func syncMenu() {
	d := newSheet("Đồng bộ tin nhắn", nil)
	if online != nil {
		myDocsName := cloudOfMeDisplayName(online.c)
		myDocsIcon := cloudOfMeIcon(online.c, false)
		if cloudOfMeUID(online.c) != "" {
			d.add(myDocsIcon, myDocsName, "Mở hội thoại lưu trữ cá nhân", func() { openCloudOfMe() })
		} else if online.c != nil {
			d.add(myDocsIcon, myDocsName, "Tài khoản chưa có mã lưu trữ cá nhân trong phiên này", nil)
		}
	}
	d.add("icon-outline-sync", "Tin mới và trạng thái hội thoại", "F5", func() { dismissSheet(); syncSelected() })
	if phoneTransferAvailableForNetwork(online) {
		d.add("icon-outline-sync", "Đồng bộ từ điện thoại", phoneTransferSummary(online), phoneTransferMenu)
	} else {
		d.add("icon-outline-sync", "Đồng bộ từ điện thoại", "Cần đăng nhập với chế độ lưu lịch sử trên máy", phoneTransferMenu)
	}
	if online != nil && online.archive != nil {
		d.add("outline-settings", "Lịch sử trên máy", "Chọn dung lượng lưu trữ", func() { retentionMenu(syncMenu) })
		b := &online.background
		if b.stop != nil || b.queue.Total > 0 {
			title, sub := b.summary()
			d.add("zCloud_24_Line", "Đồng bộ nền · "+title, sub, backgroundPanel)
		}
		if b.stop != nil || len(b.queue.IDs) > 0 {
			return
		}
	}
	if groups == nil || selected < 0 || selected >= len(groups.rows) {
		return
	}
	r := groups.rows[selected]
	title := r.Name
	if selected < len(people) && people[selected].name != "" {
		title = people[selected].name
	}
	d.add("outline-search", "Tìm trong lịch sử trên máy", title, func() { dismissSheet(); startFind() })
	if local != nil {
		var n int
		if local.QueryRow("SELECT count(*) FROM messages WHERE cid=?", selected).Scan(&n) == nil {
			d.add(cloudOfMeIcon(nil, false), "Dữ liệu mẫu trên máy", fmt.Sprintf("%d tin nhắn", n), nil)
		}
		return
	}
	if online == nil || online.archive == nil {
		d.add("outline-text-file", "Đang dùng phiên không lưu lịch sử", "", nil)
		return
	}
	d.add("icon-outline-member", "Đồng bộ nhiều nhóm", "Chọn nhóm, tiếp tục từ trang đã lưu", groupSyncPicker)
	if r.Direct || strings.HasPrefix(string(r.ID), "u") {
		if isCloudOfMeThread(online.c, r.ID) {
			myDocsName := cloudOfMeDisplayName(online.c)
			d.add(cloudOfMeIcon(online.c, false), "Tải lịch sử "+myDocsName, "Tải lịch sử "+myDocsName+" về máy", func() { cloudRun(r.ID, cloudCursor{mid: zalo.MaxCloudMsgID}) })
			a := online.archive
			d.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
				from, err := a.resumeDirectCloud(ctx, r.ID)
				return func() {
					if from.mid != "0" {
						d.add("icon-outline-sync", "Tiếp tục tải lịch sử "+myDocsName, "Bắt đầu từ trang đã lưu", func() { cloudRun(r.ID, from) })
					}
				}, err
			})
			return
		}
		if isThreadOARow(r) {
			d.add("zCloud_24_Line", "Tải lịch sử Official Account", title, func() { cloudRun(r.ID, cloudCursor{mid: zalo.MaxCloudMsgID}) })
			return
		}
		if phoneTransferAvailableForNetwork(online) {
			d.add("icon-outline-sync", "Đồng bộ lịch sử 1-1 từ điện thoại", "Kéo tin nhắn trò chuyện cá nhân từ điện thoại sang máy này", phoneTransferMenu)
		} else {
			d.add("tab-contact", "Trò chuyện cá nhân", "Cần chế độ lưu lịch sử trên máy để kéo tin 1-1 từ điện thoại", phoneTransferMenu)
		}
		return
	}
	d.add("zCloud_24_Line", "Tải lịch sử nhóm", title, func() { cloudRun(r.ID, cloudCursor{mid: zalo.MaxCloudMsgID}) })
	a := online.archive
	d.async(false, func(ctx context.Context, _ *zalo.Client) (func(), error) {
		from, err := a.resumeCloud(ctx, r.ID)
		return func() {
			if from.mid != "0" {
				d.add("icon-outline-sync", "Tiếp tục lần tải trước", "Bắt đầu từ trang đã lưu", func() { cloudRun(r.ID, from) })
			}
		}, err
	})
}
func cloudRun(id model.ID, from cloudCursor) {
	if online == nil || online.archive == nil {
		return
	}
	d := newSheet("Đồng bộ tin nhắn", syncMenu)
	a := online.archive
	d.add("icon-outline-sync", "Đang tải lịch sử trò chuyện", "Đóng để dừng. Các trang đã lưu sẽ được giữ lại.", nil)
	progress := make(chan string, 1)
	d.progress = progress
	d.asyncFor(false, 2*time.Minute, func(ctx context.Context, c *zalo.Client) (func(), error) {
		next, n, err := syncCloud(ctx, a, id, from, cloudReader(c), func(p, n int) {
			select {
			case progress <- fmt.Sprintf("Trang %d · Đã kiểm tra %d tin nhắn", p, n):
			default:
			}
		})
		return func() {
			d.progress = nil
			d.rows = nil
			if err == nil {
				d.add("icon-outline-sync", "Đã lưu lịch sử trên máy", fmt.Sprintf("Đã kiểm tra %d tin nhắn, tự bỏ qua bản trùng", n), nil)
			} else {
				d.status = "Đồng bộ bị gián đoạn"
				d.add("icon-outline-sync", "Thử lại", fmt.Sprintf("Đã kiểm tra %d tin nhắn", n), func() { cloudRun(id, next) })
			}
			if err == nil && next.mid != "" {
				d.add("zCloud_24_Line", "Tải tiếp tin cũ hơn", "", func() { cloudRun(id, next) })
			}
			if groups != nil && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == id {
				online.schedule(id)
				d.add("outline-search", "Tìm tin nhắn", "", func() { dismissSheet(); startFind() })
			}
		}, nil
	})
}
