package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type deliveryState uint8

const (
	deliveryNone deliveryState = iota
	deliveryPending
	deliveryFailed
	deliverySent
	deliveryDelivered
	deliverySeen
)

type sendFailureKind uint8

const (
	sendErrNone sendFailureKind = iota
	sendErrTimeout
	sendErrNetwork
	sendErrPermission
	sendErrRateLimit
	sendErrAuth
	sendErrMissingReceipt
	sendErrServer
)

const (
	maxOutboxItems     = 12
	maxDeliveryRecords = 2048
	outboxStateKey     = "outbox-state/v1"
	deliveryStateKey   = "delivery-state/v1"
)

type pendingSend struct {
	op       operation
	at       int64
	failed   bool
	state    deliveryState
	serverID model.ID
	errKind  sendFailureKind
	errText  string
	attempts int
	updated  int64
}

type clientKey struct {
	thread   model.ID
	clientID string
}

type deliveryRecord struct {
	Thread      model.ID          `json:"t"`
	ServerID    model.ID          `json:"s"`
	ClientID    string            `json:"c,omitempty"`
	State       deliveryState     `json:"st"`
	Peers       map[model.ID]byte `json:"p,omitempty"`
	OwnReadOnly bool              `json:"ownReadOnly,omitempty"`
	UpdatedAt   int64             `json:"u"`
}

func ownReceiptUID(uid, self model.ID) bool {
	uid = model.ID(strings.TrimPrefix(uid.String(), "u"))
	return uid == "0" || self != "" && uid == model.ID(strings.TrimPrefix(self.String(), "u"))
}

// Old ledgers could count another device on this account as a reader.
// Preserve anonymous acknowledgements when there was no such evidence.
func (rec *deliveryRecord) removeOwnReceipt(self model.ID) {
	var ownRead, peerRead, peerDelivered bool
	for uid, kind := range rec.Peers {
		if ownReceiptUID(uid, self) {
			ownRead = ownRead || kind == readByPeer
			delete(rec.Peers, uid)
			continue
		}
		peerRead = peerRead || kind == readByPeer
		peerDelivered = peerDelivered || kind == delivered
	}
	if rec.State == deliverySeen && ownRead && !peerRead {
		rec.OwnReadOnly = true
		rec.State = deliverySent
		if peerDelivered {
			rec.State = deliveryDelivered
		}
	}
}

// The same obsolete badge may have been copied into a history row. Ignore
// it only for this exact original ID until a new peer receipt arrives.
func (n *network) correctArchivedReceipt(tid model.ID, m *inbox.Message) {
	if !m.Self || m.ID == "" || m.Recalled || m.Expired || m.DeletedForMe {
		return
	}
	r := n.activity.ledger.byServer[receiptKey{tid, model.ID(m.ID)}]
	if r.OwnReadOnly && r.State < deliverySeen {
		if m.Status == inbox.StatusSeen {
			m.Status = deliveryToInboxStatus(r.State)
		}
		if deliveryStatusFromLabel(m.SendState) == inbox.StatusSeen {
			m.SendState = ""
		}
	}
}

type earlyReceipt struct {
	kind  byte
	peers map[model.ID]byte
}

type outboxLedger struct {
	loaded        bool
	byServer      map[receiptKey]deliveryRecord
	byClient      map[clientKey]model.ID
	earlyReceipts map[clientKey]earlyReceipt
}

type persistedQuote struct {
	ID       string `json:"id,omitempty"`
	UID      string `json:"uid,omitempty"`
	ClientID string `json:"cid,omitempty"`
	Sender   string `json:"sender,omitempty"`
	Text     string `json:"text,omitempty"`
	Extra    string `json:"extra,omitempty"`
	At       int64  `json:"at,omitempty"`
	Plain    bool   `json:"plain,omitempty"`
}

// model.Message implements the server wire format and deliberately omits
// decoded local presentation fields. Keep them for retries after a restart.
type persistedForwardEcho struct {
	MsgType    model.MsgType     `json:"msgType"`
	Text       string            `json:"text,omitempty"`
	RawContent json.RawMessage   `json:"content,omitempty"`
	Attachment *model.Attachment `json:"attachment,omitempty"`
	Link       *model.LinkCard   `json:"link,omitempty"`
}

type persistedOutboxItem struct {
	ForwardType int                   `json:"forwardType,omitempty"`
	ForwardInfo string                `json:"forwardInfo,omitempty"`
	ForwardEcho *persistedForwardEcho `json:"forwardEcho,omitempty"`
	TTL         int64                 `json:"ttl,omitempty"`
	LocalID     string                `json:"lid"`
	ClientID    string                `json:"cid,omitempty"`
	Action      string                `json:"act"`
	ThreadID    model.ID              `json:"tid"`
	Direct      bool                  `json:"direct,omitempty"`
	Text        string                `json:"text"`
	Styles      []model.StyleSpan     `json:"styles,omitempty"`
	Mentions    []model.Mention       `json:"mentions,omitempty"`
	Urgency     model.Urgency         `json:"urgency,omitempty"`
	Quote       *persistedQuote       `json:"quote,omitempty"`
	At          int64                 `json:"at"`
	Failed      bool                  `json:"failed,omitempty"`
	ErrKind     sendFailureKind       `json:"errKind,omitempty"`
	ErrText     string                `json:"errText,omitempty"`
	Attempts    int                   `json:"attempts,omitempty"`
	Updated     int64                 `json:"updated,omitempty"`
}

func deliveryLabel(st deliveryState) string {
	switch st {
	case deliveryPending:
		return "Đang gửi…"
	case deliveryFailed:
		return "Gửi chưa thành công"
	case deliverySent:
		return "Đã gửi"
	case deliveryDelivered:
		return "Đã nhận"
	case deliverySeen:
		return "Đã xem"
	default:
		return ""
	}
}

func classifySendError(err error) (sendFailureKind, string) {
	if err == nil {
		return sendErrNone, ""
	}
	switch {
	case errors.Is(err, zalo.ErrGroupChatLocked):
		return sendErrPermission, "Nhóm đang khóa quyền gửi tin nhắn"
	case errors.Is(err, zalo.ErrBlockedByUser):
		return sendErrPermission, "Không thể gửi tin do bị chặn"
	case errors.Is(err, zalo.ErrStrangerLinkForbidden):
		return sendErrPermission, "Không thể gửi liên kết cho người lạ"
	case errors.Is(err, zalo.ErrRateLimited):
		return sendErrRateLimit, "Gửi quá nhanh, vui lòng thử lại sau"
	case errors.Is(err, zalo.ErrSessionExpired), errors.Is(err, zalo.ErrNotAuthenticated):
		return sendErrAuth, "Phiên đăng nhập đã hết hạn"
	case errors.Is(err, context.DeadlineExceeded):
		return sendErrTimeout, "Hết thời gian chờ máy chủ phản hồi"
	case errors.Is(err, zalo.ErrSocketClosed), errors.Is(err, context.Canceled), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return sendErrNetwork, "Mất kết nối mạng"
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return sendErrTimeout, "Hết thời gian chờ máy chủ phản hồi"
		}
		return sendErrNetwork, "Mất kết nối mạng"
	}
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode {
		case zalo.CodeGroupLocked:
			return sendErrPermission, "Nhóm đang khóa quyền gửi tin nhắn"
		case zalo.CodeBlockedByUser:
			return sendErrPermission, "Không thể gửi tin do bị chặn"
		case zalo.CodeStrangerLink:
			return sendErrPermission, "Không thể gửi liên kết cho người lạ"
		case zalo.CodeRetryLater, zalo.CodeRateLimitExceeded:
			return sendErrRateLimit, "Gửi quá nhanh, vui lòng thử lại sau"
		}
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded"):
		return sendErrTimeout, "Hết thời gian chờ máy chủ phản hồi"
	case strings.Contains(lower, "missing send receipt") || strings.Contains(lower, "missing contact receipt") || strings.Contains(lower, "missing receipt"):
		return sendErrMissingReceipt, "Chưa nhận được xác nhận từ máy chủ"
	case strings.Contains(lower, "permission") || strings.Contains(lower, "forbidden") || strings.Contains(lower, "not allowed") || strings.Contains(lower, "restricted") || strings.Contains(lower, "locked") || strings.Contains(lower, "blocked") || strings.Contains(lower, "quyền"):
		return sendErrPermission, "Không có quyền gửi tin nhắn"
	case strings.Contains(lower, "offline") || strings.Contains(lower, "network") || strings.Contains(lower, "connection") || strings.Contains(lower, "broken pipe") || strings.Contains(lower, "reset") || strings.Contains(lower, "refused") || strings.Contains(lower, "eof"):
		return sendErrNetwork, "Mất kết nối mạng"
	case strings.Contains(lower, "session") || strings.Contains(lower, "unauthenticated"):
		return sendErrAuth, "Phiên đăng nhập đã hết hạn"
	default:
		return sendErrServer, "Gửi chưa thành công"
	}
}

func sendErrorNotice(err error) string {
	kind, detail := classifySendError(err)
	if kind == sendErrNone || detail == "" || detail == "Gửi chưa thành công" {
		return "Gửi chưa thành công. Đã giữ lại bản nháp."
	}
	return "Gửi chưa thành công: " + detail + ". Đã giữ lại bản nháp."
}

func outboxErrorNotice(err error) string { return sendErrorNotice(err) }

func deliveryToInboxStatus(st deliveryState) inbox.DeliveryStatus {
	switch st {
	case deliveryPending:
		return inbox.StatusPending
	case deliveryFailed:
		return inbox.StatusFailed
	case deliverySent:
		return inbox.StatusSent
	case deliveryDelivered:
		return inbox.StatusDelivered
	case deliverySeen:
		return inbox.StatusSeen
	default:
		return inbox.StatusNone
	}
}

func inboxToDeliveryStatus(st inbox.DeliveryStatus) deliveryState {
	switch st {
	case inbox.StatusPending:
		return deliveryPending
	case inbox.StatusFailed:
		return deliveryFailed
	case inbox.StatusSent:
		return deliverySent
	case inbox.StatusDelivered:
		return deliveryDelivered
	case inbox.StatusSeen:
		return deliverySeen
	default:
		return deliveryNone
	}
}

func normalizeOutboxThread(id model.ID) model.ID {
	if id == "" || id == "0" {
		return ""
	}
	if strings.HasPrefix(id.String(), "g") {
		return model.ID(id.StripGroupPrefix())
	}
	return id
}

func (n *network) ensureOutboxLoaded() {
	if n == nil || n.archive == nil || n.activity.ledger.loaded {
		return
	}
	_ = n.restoreOutbox()
}

func (n *network) initLedger() *outboxLedger {
	l := &n.activity.ledger
	if l.byServer == nil {
		l.byServer = make(map[receiptKey]deliveryRecord)
	}
	if l.byClient == nil {
		l.byClient = make(map[clientKey]model.ID)
	}
	return l
}

func (n *network) reconciledServerID(id model.ID, clientID string) model.ID {
	if n == nil || clientID == "" {
		return ""
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(id)
	if tid == "" || n.activity.ledger.byClient == nil {
		return ""
	}
	return n.activity.ledger.byClient[clientKey{tid, clientID}]
}

func (n *network) isConfirmedClient(id model.ID, clientID string) bool {
	return n.reconciledServerID(id, clientID) != ""
}

func (n *network) findOutbox(localID, clientID string, thread model.ID) int {
	tid := normalizeOutboxThread(thread)
	if localID != "" {
		if i := slices.IndexFunc(n.outbox, func(p pendingSend) bool { return p.op.localID == localID }); i >= 0 {
			return i
		}
	}
	if clientID != "" {
		if i := slices.IndexFunc(n.outbox, func(p pendingSend) bool {
			return p.op.clientID == clientID && (tid == "" || normalizeOutboxThread(p.op.id) == tid)
		}); i >= 0 {
			return i
		}
	}
	return -1
}

func (n *network) pruneLedger() {
	l := &n.activity.ledger
	if len(l.byServer) <= maxDeliveryRecords {
		return
	}
	type item struct {
		k  receiptKey
		ts int64
	}
	all := make([]item, 0, len(l.byServer))
	for k, v := range l.byServer {
		all = append(all, item{k, v.UpdatedAt})
	}
	slices.SortFunc(all, func(a, b item) int {
		if a.ts < b.ts {
			return -1
		}
		if a.ts > b.ts {
			return 1
		}
		return strings.Compare(a.k.mid.String(), b.k.mid.String())
	})
	drop := len(all) - maxDeliveryRecords
	for i := 0; i < drop; i++ {
		rec := l.byServer[all[i].k]
		delete(l.byServer, all[i].k)
		if rec.ClientID != "" {
			ck := clientKey{rec.Thread, rec.ClientID}
			if l.byClient[ck] == rec.ServerID {
				delete(l.byClient, ck)
			}
		}
	}
}

func (n *network) reconcileServerLocked(thread, serverID model.ID, clientID string, minState deliveryState, peers []model.ID, peerKind byte) bool {
	tid := normalizeOutboxThread(thread)
	if tid == "" || serverID == "" || len(tid) > 128 || len(serverID) > 128 {
		return false
	}
	l := n.initLedger()
	now := time.Now().UnixMilli()
	changed := false
	if clientID != "" && len(clientID) <= 128 {
		ck := clientKey{tid, clientID}
		if l.byClient[ck] != serverID {
			l.byClient[ck] = serverID
			changed = true
		}
		n.recordEcho(tid, clientID, serverID)
	}
	rk := receiptKey{tid, serverID}
	rec, ok := l.byServer[rk]
	if !ok {
		rec = deliveryRecord{Thread: tid, ServerID: serverID}
		changed = true
	}
	if clientID != "" && rec.ClientID == "" && len(clientID) <= 128 {
		rec.ClientID = clientID
		changed = true
	}
	if minState > rec.State {
		rec.State = minState
		changed = true
	}
	if len(peers) > 0 && (peerKind == delivered || peerKind == readByPeer) {
		if rec.Peers == nil {
			rec.Peers = make(map[model.ID]byte)
		}
		for _, uid := range peers {
			if uid == "" || uid == "0" || len(uid) > 128 {
				continue
			}
			if rec.Peers[uid] == 0 && len(rec.Peers) >= 512 {
				continue
			}
			if peerKind > rec.Peers[uid] {
				rec.Peers[uid] = peerKind
				changed = true
			}
		}
	}
	if clientID != "" && l.earlyReceipts != nil {
		ck := clientKey{tid, clientID}
		if early, hasEarly := l.earlyReceipts[ck]; hasEarly {
			delete(l.earlyReceipts, ck)
			earlyState := deliveryDelivered
			if early.kind == readByPeer {
				earlyState = deliverySeen
			}
			if earlyState > rec.State {
				rec.State = earlyState
				changed = true
			}
			if len(early.peers) > 0 {
				if rec.Peers == nil {
					rec.Peers = make(map[model.ID]byte)
				}
				for uid, k := range early.peers {
					if uid == "" || uid == "0" || len(uid) > 128 {
						continue
					}
					if rec.Peers[uid] == 0 && len(rec.Peers) >= 512 {
						continue
					}
					if k > rec.Peers[uid] {
						rec.Peers[uid] = k
						changed = true
					}
				}
			}
		}
	}
	if rec.State == deliverySeen {
		rec.OwnReadOnly = false
	}
	if rec.State >= deliveryDelivered {
		var deliveredPeers, seenPeers []model.ID
		for uid, k := range rec.Peers {
			if k == readByPeer {
				seenPeers = append(seenPeers, uid)
			} else if k == delivered {
				deliveredPeers = append(deliveredPeers, uid)
			}
		}
		if len(deliveredPeers) > 0 || rec.State == deliveryDelivered {
			n.activity.trackReceipt(activityEvent{id: tid, mid: serverID, peers: deliveredPeers, kind: delivered})
		}
		if len(seenPeers) > 0 || rec.State == deliverySeen {
			n.activity.trackReceipt(activityEvent{id: tid, mid: serverID, peers: seenPeers, kind: readByPeer})
		}
	}
	if changed {
		rec.UpdatedAt = now
		l.byServer[rk] = rec
		n.pruneLedger()
		if groups != nil && groups.store != nil && rec.State >= deliverySent {
			groups.store.MarkStatus(tid, serverID, deliveryToInboxStatus(rec.State))
		}
	}
	return changed
}

func (n *network) reconcileEcho(thread, serverID model.ID, clientID string) bool {
	if n == nil || serverID == "" {
		return false
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(thread)
	if tid == "" {
		return false
	}
	changed := n.reconcileServerLocked(tid, serverID, clientID, deliverySent, nil, 0)
	if clientID != "" {
		for {
			i := n.findOutbox(clientID, clientID, tid)
			if i < 0 {
				break
			}
			p := n.outbox[i]
			if p.op.clientID != "" && p.op.clientID != clientID {
				n.reconcileServerLocked(tid, serverID, p.op.clientID, deliverySent, nil, 0)
			}
			if p.op.localID != "" && p.op.localID != clientID && p.op.localID != p.op.clientID {
				n.reconcileServerLocked(tid, serverID, p.op.localID, deliverySent, nil, 0)
			}
			n.outbox = slices.Delete(n.outbox, i, i+1)
			changed = true
		}
	}
	if changed {
		_ = n.saveOutboxParts(true, true)
	}
	return changed
}

func (n *network) recordReceipt(thread, serverID model.ID, clientID string, kind byte, peers []model.ID) bool {
	if n == nil || (kind != delivered && kind != readByPeer) {
		return false
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(thread)
	if tid == "" {
		return false
	}
	if serverID == "" && clientID != "" {
		serverID = n.reconciledServerID(tid, clientID)
	}
	if serverID == "" {
		if clientID == "" || len(clientID) > 128 {
			return false
		}
		l := n.initLedger()
		if l.earlyReceipts == nil {
			l.earlyReceipts = make(map[clientKey]earlyReceipt)
		}
		if len(l.earlyReceipts) >= 512 {
			for k := range l.earlyReceipts {
				delete(l.earlyReceipts, k)
				break
			}
		}
		ck := clientKey{tid, clientID}
		prev := l.earlyReceipts[ck]
		prev.kind = max(prev.kind, kind)
		for _, uid := range peers {
			if uid == "" || uid == "0" || len(uid) > 128 {
				continue
			}
			if prev.peers == nil {
				prev.peers = make(map[model.ID]byte)
			}
			if prev.peers[uid] == 0 && len(prev.peers) >= 512 {
				continue
			}
			if kind > prev.peers[uid] {
				prev.peers[uid] = kind
			}
		}
		l.earlyReceipts[ck] = prev
		return true
	}
	st := deliveryDelivered
	if kind == readByPeer {
		st = deliverySeen
	}
	changed := n.reconcileServerLocked(tid, serverID, clientID, st, peers, kind)
	outboxChanged := false
	if clientID != "" {
		if i := n.findOutbox(clientID, clientID, tid); i >= 0 {
			n.outbox = slices.Delete(n.outbox, i, i+1)
			outboxChanged = true
			changed = true
		}
	}
	if changed {
		_ = n.saveOutboxParts(outboxChanged, true)
	}
	return changed
}

func (n *network) deliveryStatus(id model.ID, m inbox.Message) deliveryState {
	if n == nil {
		return deliveryNone
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(id)
	if m.LocalID != "" {
		if i := n.findOutbox(m.LocalID, m.ClientID, tid); i >= 0 {
			if n.outbox[i].failed {
				return deliveryFailed
			}
			return deliveryPending
		}
	}
	mid := model.ID(m.ID)
	if mid == "" && m.ClientID != "" {
		mid = n.reconciledServerID(tid, m.ClientID)
	}
	if mid == "" {
		if m.ClientID != "" {
			if i := n.findOutbox("", m.ClientID, tid); i >= 0 {
				if n.outbox[i].failed {
					return deliveryFailed
				}
				return deliveryPending
			}
		}
		return deliveryNone
	}
	k := receiptKey{tid, mid}
	best := deliveryNone
	if rec, ok := n.activity.ledger.byServer[k]; ok && rec.State > best {
		best = rec.State
	}
	if r, ok := n.activity.byMessage[k]; ok {
		if r.seen && deliverySeen > best {
			best = deliverySeen
		} else if deliveryDelivered > best {
			best = deliveryDelivered
		}
	}
	if ev, ok := n.activity.receipts[tid]; ok && ev.mid == mid {
		if ev.kind == readByPeer && deliverySeen > best {
			best = deliverySeen
		} else if ev.kind == delivered && deliveryDelivered > best {
			best = deliveryDelivered
		}
	}
	return best
}

func (n *network) trackPending(op operation) {
	if op.localID == "" {
		return
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(op.id)
	if op.clientID == "" {
		op.clientID = op.localID
	}
	if n.isConfirmedClient(tid, op.clientID) || n.isConfirmedClient(tid, op.localID) {
		if i := n.findOutbox(op.localID, op.clientID, tid); i >= 0 {
			n.outbox = slices.Delete(n.outbox, i, i+1)
			_ = n.saveOutboxParts(true, false)
		}
		return
	}
	now := time.Now().UnixMilli()
	if i := n.findOutbox(op.localID, op.clientID, tid); i >= 0 {
		n.outbox[i].op = op
		n.outbox[i].failed = false
		n.outbox[i].state = deliveryPending
		n.outbox[i].errKind = sendErrNone
		n.outbox[i].errText = ""
		n.outbox[i].attempts++
		n.outbox[i].updated = now
		_ = n.saveOutboxParts(true, false)
		return
	}
	// Failed text is also retained in the encrypted per-conversation draft.
	if len(n.outbox) >= maxOutboxItems {
		if i := slices.IndexFunc(n.outbox, func(p pendingSend) bool { return p.failed }); i >= 0 {
			n.outbox = slices.Delete(n.outbox, i, i+1)
		}
	}
	n.outbox = append(n.outbox, pendingSend{
		op:       op,
		at:       now,
		state:    deliveryPending,
		attempts: 1,
		updated:  now,
	})
	_ = n.saveOutboxParts(true, false)
}

func (n *network) finishPending(r result) {
	if r.op.localID == "" && r.op.clientID == "" {
		return
	}
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(r.op.id)
	i := n.findOutbox(r.op.localID, r.op.clientID, tid)
	origClient := r.op.clientID
	if i >= 0 && n.outbox[i].op.clientID != "" {
		origClient = n.outbox[i].op.clientID
	}
	confirmedID := r.id
	if confirmedID == "" {
		if sid := n.reconciledServerID(tid, origClient); sid != "" {
			confirmedID = sid
		} else if r.op.clientID != "" {
			confirmedID = n.reconciledServerID(tid, r.op.clientID)
		} else if r.op.localID != "" {
			confirmedID = n.reconciledServerID(tid, r.op.localID)
		}
	}
	if confirmedID != "" && (r.err == nil || n.isConfirmedClient(tid, origClient) || n.isConfirmedClient(tid, r.op.clientID)) {
		if origClient != "" {
			n.reconcileServerLocked(tid, confirmedID, origClient, deliverySent, nil, 0)
		}
		if r.op.clientID != "" && r.op.clientID != origClient {
			n.reconcileServerLocked(tid, confirmedID, r.op.clientID, deliverySent, nil, 0)
		}
		if r.op.localID != "" && r.op.localID != origClient && r.op.localID != r.op.clientID {
			n.reconcileServerLocked(tid, confirmedID, r.op.localID, deliverySent, nil, 0)
		}
		if i >= 0 {
			n.outbox = slices.Delete(n.outbox, i, i+1)
		}
		_ = n.saveOutboxParts(true, true)
		return
	}
	if i < 0 {
		return
	}
	err := r.err
	if err == nil && confirmedID == "" {
		// Never mark a message as sent without a server ACK or echo ID.
		err = errors.New("missing send receipt")
	}
	kind, detail := classifySendError(err)
	n.outbox[i].failed = true
	n.outbox[i].state = deliveryFailed
	n.outbox[i].errKind = kind
	n.outbox[i].errText = detail
	n.outbox[i].updated = time.Now().UnixMilli()
	_ = n.saveOutboxParts(true, false)
}

func hasHistoryAck(m *inbox.Message) bool {
	return m.ID != "" && m.ID != "0" && m.LocalID == "" && !m.HasProvisionalID() && !historyControlEnvelope(m)
}

func historyControlEnvelope(m *inbox.Message) bool {
	// Extra.Encode writes a literal type. Most rows, even media, never
	// require parsing their metadata on the delivery path.
	if m.Extra == "" {
		return false
	}
	const v1 = `{"v":1,"type":`
	const plain = `{"type":`
	if typ, ok := strings.CutPrefix(m.Extra, v1); ok {
		return strings.HasPrefix(typ, `"chat.delete"`) || strings.HasPrefix(typ, `"chat.undo"`)
	}
	if typ, ok := strings.CutPrefix(m.Extra, plain); ok {
		return strings.HasPrefix(typ, `"chat.delete"`) || strings.HasPrefix(typ, `"chat.undo"`)
	}
	return (strings.Contains(m.Extra, `"chat.delete"`) || strings.Contains(m.Extra, `"chat.undo"`)) &&
		m.Details().Type.IsHistoryControl()
}

// The empty ID denotes an unconfirmed local row. Zero is never a valid
// server ID and denotes two distinct ACKs for a reused client ID.
const ambiguousHistoryAck model.ID = "0"

func historyAcks(history []inbox.Message) map[string]model.ID {
	acks := make(map[string]model.ID, len(history))
	for i := range history {
		m := &history[i]
		if !m.Self || m.ClientID == "" || m.ClientID == "0" {
			continue
		}
		prev, found := acks[m.ClientID]
		if !hasHistoryAck(m) {
			if !found {
				acks[m.ClientID] = ""
			}
			continue
		}
		if prev != "" && prev != model.ID(m.ID) {
			acks[m.ClientID] = ambiguousHistoryAck
		} else {
			acks[m.ClientID] = model.ID(m.ID)
		}
	}
	return acks
}

func dedupHistory(history []inbox.Message) []inbox.Message {
	return dedupViewHistory(history, false)
}

func dedupViewHistory(history []inbox.Message, documents bool) []inbox.Message {
	if len(history) == 1 && !history[0].Recalled && historyControlEnvelope(&history[0]) {
		return nil
	}
	if len(history) < 2 {
		if documents {
			return slices.Clone(history)
		}
		return history
	}
	byID := make(map[string]int, len(history))
	var acks map[string]model.ID
	out := make([]inbox.Message, 0, len(history))
	merge := func(cur, cand inbox.Message) inbox.Message {
		// A reloaded page may contain an older copy from before deletion.
		// The private tombstone wins over a visible recall placeholder.
		if cur.DeletedForMe || cand.DeletedForMe {
			if cand.DeletedForMe {
				return cand
			}
			return cur
		}
		if cur.Recalled || cur.Expired {
			return cur
		}
		if cand.Recalled || cand.Expired {
			return cand
		}
		// A local placeholder is never authoritative for delivery state.
		if hasHistoryAck(&cur) != hasHistoryAck(&cand) {
			if hasHistoryAck(&cand) {
				return cand
			}
			return cur
		}
		dst := cur
		if cur.Transient && !cand.Transient {
			dst = cand
			if dst.ClientID == "" {
				dst.ClientID = cur.ClientID
			}
		} else if dst.ClientID == "" {
			dst.ClientID = cand.ClientID
		}
		dst.Status = inbox.MergeStatus(cur.Status, cand.Status)
		return dst
	}
	for _, m := range history {
		var key string
		if !m.Recalled && historyControlEnvelope(&m) {
			continue
		}
		if hasHistoryAck(&m) {
			key = m.ID
		} else if m.Self && m.ClientID != "" && m.ClientID != "0" && !(documents && m.LocalID == "" && m.HasProvisionalID()) {
			// A local copy can use the unique official ID in this page.
			// Never guess from the order of unrelated or ambiguous ACKs.
			if acks == nil {
				acks = historyAcks(history)
			}
			if ack := acks[m.ClientID]; ack != ambiguousHistoryAck {
				key = ack.String()
			}
		}
		if key != "" {
			if idx, ok := byID[key]; ok {
				out[idx] = merge(out[idx], m)
				continue
			}
			byID[key] = len(out)
		}
		out = append(out, m)
	}
	return out
}

func (n *network) pendingPage(id model.ID, history []inbox.Message) []inbox.Message {
	var view documentView
	owner := n.documentViewOwner(id)
	return n.pendingViewPage(id, view.prepare(history, id, owner), owner != "")
}

func (n *network) pendingViewPage(id model.ID, history []inbox.Message, documents bool) []inbox.Message {
	n.ensureOutboxLoaded()
	tid := normalizeOutboxThread(id)
	clean := dedupViewHistory(history, documents)
	seenID := make(map[string]bool, len(clean))
	seenClient := historyAcks(clean)
	// Scrolling can expose just one of two messages with a reused client
	// ID. A history page cannot replace a known ACK or resolve a conflict.
	for cid, sid := range seenClient {
		if prev, ok := n.activity.ledger.byClient[clientKey{tid, cid}]; ok && prev != sid {
			seenClient[cid] = ambiguousHistoryAck
		}
	}
	reconciledAny := false
	for idx := range clean {
		m := &clean[idx]
		if !m.Self || !hasHistoryAck(m) {
			continue
		}
		n.correctArchivedReceipt(tid, m)
		seenID[m.ID] = true
		if m.Recalled || m.Expired || m.DeletedForMe {
			continue
		}
		if seenClient[m.ClientID] == model.ID(m.ID) {
			minSt := max(deliverySent, inboxToDeliveryStatus(m.Status))
			if n.reconcileServerLocked(tid, model.ID(m.ID), m.ClientID, minSt, nil, 0) {
				reconciledAny = true
			}
		}
		if st := n.deliveryStatus(tid, *m); st >= deliverySent {
			m.Status = inbox.MergeStatus(m.Status, deliveryToInboxStatus(st))
		}
	}
	if len(n.outbox) > 0 {
		kept := n.outbox[:0]
		for _, p := range n.outbox {
			if normalizeOutboxThread(p.op.id) == tid {
				if sid := seenClient[p.op.clientID]; sid != "" && sid != ambiguousHistoryAck {
					n.reconcileServerLocked(tid, sid, p.op.clientID, deliverySent, nil, 0)
					reconciledAny = true
					continue
				}
				if sid := seenClient[p.op.localID]; sid != "" && sid != ambiguousHistoryAck {
					n.reconcileServerLocked(tid, sid, p.op.localID, deliverySent, nil, 0)
					reconciledAny = true
					continue
				}
				if p.serverID != "" && seenID[p.serverID.String()] {
					reconciledAny = true
					continue
				}
			}
			kept = append(kept, p)
		}
		if len(kept) != len(n.outbox) {
			clear(n.outbox[len(kept):])
			n.outbox = kept
		}
	}
	if reconciledAny {
		_ = n.saveOutboxParts(true, true)
	}
	if len(clean) == 1 && clean[0].DeletedForMe {
		clean = nil
	} else if len(clean) > 1 {
		clean = slices.DeleteFunc(clean, func(m inbox.Message) bool { return m.DeletedForMe })
	}
	var page []inbox.Message
	for i := len(n.outbox) - 1; i >= 0; i-- {
		p := n.outbox[i]
		if normalizeOutboxThread(p.op.id) != tid {
			continue
		}
		if sid, ok := seenClient[p.op.clientID]; p.op.clientID != "" && ((ok && sid != ambiguousHistoryAck) || n.isConfirmedClient(tid, p.op.clientID)) {
			continue
		}
		if sid, ok := seenClient[p.op.localID]; p.op.localID != "" && ((ok && sid != ambiguousHistoryAck) || n.isConfirmedClient(tid, p.op.localID)) {
			continue
		}
		state := deliveryLabel(deliveryPending)
		inboxSt := inbox.StatusPending
		if p.failed {
			state = deliveryLabel(deliveryFailed)
			inboxSt = inbox.StatusFailed
		}
		ex := inbox.Extra{Styles: p.op.styles, Mentions: p.op.mentions, Urgency: p.op.urgency}
		if p.op.m.ID != "" {
			ex.QuoteID = p.op.m.ID
			ex.Quote = draftQuoteData(p.op.m)
		}
		m := inbox.Message{
			LocalID:   p.op.localID,
			ClientID:  p.op.clientID,
			ThreadID:  tid.String(),
			Status:    inboxSt,
			SendState: state,
			Text:      p.op.text,
			Self:      true,
			Plain:     true,
			Sender:    "Bạn",
			At:        p.at,
			Extra:     ex.Encode(),
		}
		if echo := p.op.forwardEcho; p.op.action == "forward" && echo != nil {
			card := inbox.FromModel(*echo, tid, true)
			m.Plain, m.Extra, m.Thumb = card.Plain, card.Extra, card.Thumb
			if card.Text != "" {
				m.Text = card.Text
			}
		}
		if p.op.m.ID != "" {
			if lbl := quotePreviewLabel(p.op.m); lbl != "" {
				m.Quote = lbl
			} else {
				m.Quote = p.op.m.Text
			}
		}
		page = append(page, m)
	}
	if len(page) == 0 {
		return clean
	}
	return append(page, clean...)
}

func (n *network) discardPending(localID string) bool {
	if n == nil || localID == "" {
		return false
	}
	i := slices.IndexFunc(n.outbox, func(v pendingSend) bool { return v.op.localID == localID })
	if i < 0 {
		return false
	}
	n.outbox = slices.Delete(n.outbox, i, i+1)
	_ = n.saveOutboxParts(true, false)
	return true
}

func (n *network) pendingMenu(localID string, x, y int) {
	if n == nil {
		return
	}
	n.ensureOutboxLoaded()
	i := slices.IndexFunc(n.outbox, func(p pendingSend) bool { return p.op.localID == localID })
	if i < 0 {
		return
	}
	p := n.outbox[i]
	if !p.failed {
		notice("Tin nhắn đang được gửi")
		return
	}
	var b menuBuilder
	b.add("Retry_24_Line", "Gửi lại", func() {
		if online != n {
			return
		}
		if n.isConfirmedClient(p.op.id, p.op.clientID) {
			n.discardPending(localID)
			notice("Tin nhắn đã được máy chủ xác nhận")
			return
		}
		if n.submit(p.op) {
			if n.current == p.op.id && draft == p.op.text {
				openDraft("", "")
				n.storeDraft(p.op.id, "", "")
			}
		}
	})
	b.addDanger("Trash_24_Line", "Xóa", func() {
		if online != n {
			return
		}
		n.discardPending(localID)
	})
	if p.errText != "" {
		reason := p.errText
		b.add("Info_24_Line", "Xem lý do lỗi", func() {
			notice(reason)
		})
	}
	popupStyled(x, y, b.items)
}

func (n *network) saveOutbox() error {
	return n.saveOutboxParts(true, true)
}

func (n *network) saveOutboxParts(savePending, saveDelivery bool) error {
	if n == nil || n.archive == nil {
		return nil
	}
	var err error
	if savePending {
		var pending []persistedOutboxItem
		for _, p := range n.outbox {
			if p.op.localID == "" || p.op.id == "" || p.op.text == "" && p.op.forwardMsgInfo == "" {
				continue
			}
			if p.op.action != "send" && p.op.action != "forward" {
				continue
			}
			item := persistedOutboxItem{
				ForwardType: p.op.forwardMsgType,
				ForwardInfo: p.op.forwardMsgInfo,
				TTL:         p.op.ttl,
				LocalID:     p.op.localID,
				ClientID:    p.op.clientID,
				Action:      p.op.action,
				ThreadID:    p.op.id,
				Direct:      p.op.direct,
				Text:        p.op.text,
				Styles:      slices.Clone(p.op.styles),
				Mentions:    slices.Clone(p.op.mentions),
				Urgency:     p.op.urgency,
				At:          p.at,
				Failed:      p.failed,
				ErrKind:     p.errKind,
				ErrText:     p.errText,
				Attempts:    p.attempts,
				Updated:     p.updated,
			}
			if echo := p.op.forwardEcho; echo != nil {
				item.ForwardEcho = &persistedForwardEcho{MsgType: echo.MsgType, Text: echo.Content,
					RawContent: echo.RawContent, Attachment: echo.Attachment, Link: echo.Link}
			}
			if p.op.m.ID != "" {
				item.Quote = &persistedQuote{
					ID:       p.op.m.ID,
					UID:      p.op.m.UID,
					ClientID: p.op.m.ClientID,
					Sender:   p.op.m.Sender,
					Text:     p.op.m.Text,
					Extra:    p.op.m.Extra,
					At:       p.op.m.At,
					Plain:    p.op.m.Plain,
				}
			}
			pending = append(pending, item)
			if len(pending) >= maxOutboxItems {
				break
			}
		}
		if len(pending) == 0 {
			err = n.archive.QueueSetting(outboxStateKey, nil)
		} else {
			err = n.archive.QueueSetting(outboxStateKey, pending)
		}
	}
	if !saveDelivery {
		return err
	}
	l := &n.activity.ledger
	if len(l.byServer) == 0 {
		if e := n.archive.QueueSetting(deliveryStateKey, nil); err == nil {
			err = e
		}
		return err
	}
	recs := make([]deliveryRecord, 0, len(l.byServer))
	for _, rec := range l.byServer {
		if rec.State < deliverySent || rec.Thread == "" || rec.ServerID == "" {
			continue
		}
		cp := rec
		// After an explicit ACK resolves a reused client ID, preserve all
		// message states but persist the association only on that message.
		if sid := l.byClient[clientKey{rec.Thread, rec.ClientID}]; sid != "" && sid != rec.ServerID {
			cp.ClientID = ""
		}
		if len(rec.Peers) > 0 {
			cp.Peers = maps.Clone(rec.Peers)
		}
		recs = append(recs, cp)
	}
	slices.SortFunc(recs, func(a, b deliveryRecord) int {
		if a.UpdatedAt > b.UpdatedAt {
			return -1
		}
		if a.UpdatedAt < b.UpdatedAt {
			return 1
		}
		return strings.Compare(a.ServerID.String(), b.ServerID.String())
	})
	if len(recs) > maxDeliveryRecords {
		recs = recs[:maxDeliveryRecords]
	}
	if e := n.archive.QueueSetting(deliveryStateKey, recs); err == nil {
		err = e
	}
	return err
}

func (n *network) restoreOutbox() error {
	if n == nil || n.archive == nil {
		return nil
	}
	l := n.initLedger()
	l.loaded = true
	var recs []deliveryRecord
	if err := n.archive.readSettingQueued(deliveryStateKey, &recs); err != nil {
		return err
	}
	for _, rec := range recs {
		tid := normalizeOutboxThread(rec.Thread)
		if tid == "" || rec.ServerID == "" || rec.State < deliverySent || rec.State > deliverySeen || n.archive.documentEnvelope(tid, rec.ServerID) {
			continue
		}
		rec.Thread = tid
		rec.removeOwnReceipt(n.archive.owner)
		rk := receiptKey{tid, rec.ServerID}
		if prev, ok := l.byServer[rk]; !ok || rec.State > prev.State {
			l.byServer[rk] = rec
		}
		if rec.ClientID != "" && rec.ClientID != "0" {
			ck := clientKey{tid, rec.ClientID}
			if prev, ok := l.byClient[ck]; ok && prev != rec.ServerID {
				// Retain ambiguity until a new live ACK arrives.
				l.byClient[ck] = ""
			} else {
				l.byClient[ck] = rec.ServerID
			}
		}
		if rec.State >= deliveryDelivered {
			var deliveredPeers, seenPeers []model.ID
			for uid, k := range rec.Peers {
				if k == readByPeer {
					seenPeers = append(seenPeers, uid)
				} else if k == delivered {
					deliveredPeers = append(deliveredPeers, uid)
				}
			}
			if len(deliveredPeers) > 0 || rec.State == deliveryDelivered {
				n.activity.trackReceipt(activityEvent{id: tid, mid: rec.ServerID, peers: deliveredPeers, kind: delivered})
			}
			if len(seenPeers) > 0 || rec.State == deliverySeen {
				n.activity.trackReceipt(activityEvent{id: tid, mid: rec.ServerID, peers: seenPeers, kind: readByPeer})
			}
		}
	}
	n.pruneLedger()
	var items []persistedOutboxItem
	if err := n.archive.readSettingQueued(outboxStateKey, &items); err != nil {
		return err
	}
	if len(items) > maxOutboxItems {
		items = items[len(items)-maxOutboxItems:]
	}
	for _, it := range items {
		tid := normalizeOutboxThread(it.ThreadID)
		if it.LocalID == "" || tid == "" || it.Text == "" && it.ForwardInfo == "" {
			continue
		}
		cid := it.ClientID
		if cid == "" {
			cid = it.LocalID
		}
		if n.isConfirmedClient(tid, cid) || n.isConfirmedClient(tid, it.LocalID) {
			continue
		}
		if n.findOutbox(it.LocalID, cid, tid) >= 0 {
			continue
		}
		if parsed, err := strconv.ParseInt(it.LocalID, 10, 64); err == nil && parsed > n.outboxClock {
			n.outboxClock = parsed
		}
		op := operation{
			forwardMsgType: it.ForwardType,
			forwardMsgInfo: it.ForwardInfo,
			ttl:            it.TTL,
			localID:        it.LocalID,
			clientID:       cid,
			action:         it.Action,
			id:             it.ThreadID,
			direct:         it.Direct || strings.HasPrefix(it.ThreadID.String(), "u"),
			text:           it.Text,
			richText:       richText{styles: it.Styles, mentions: it.Mentions, urgency: it.Urgency},
		}
		if echo := it.ForwardEcho; echo != nil {
			op.forwardEcho = &model.Message{MsgType: echo.MsgType, Content: echo.Text,
				RawContent: echo.RawContent, Attachment: echo.Attachment, Link: echo.Link}
			if op.forwardEcho.Content == "" {
				op.forwardEcho.Content = op.text
			}
		}
		if op.action == "" {
			op.action = "send"
		}
		if it.Quote != nil && it.Quote.ID != "" {
			op.m = inbox.Message{
				ID:       it.Quote.ID,
				UID:      it.Quote.UID,
				ClientID: it.Quote.ClientID,
				Sender:   it.Quote.Sender,
				Text:     it.Quote.Text,
				Extra:    it.Quote.Extra,
				At:       it.Quote.At,
				Plain:    it.Quote.Plain,
			}
		}
		// Never treat an unacknowledged in-flight message from a prior run as sent.
		errKind, errText := it.ErrKind, it.ErrText
		if !it.Failed && errKind == sendErrNone {
			errKind = sendErrNetwork
			errText = "Chưa nhận được xác nhận trước khi đóng ứng dụng"
		}
		n.outbox = append(n.outbox, pendingSend{
			op:       op,
			at:       it.At,
			failed:   true,
			state:    deliveryFailed,
			errKind:  errKind,
			errText:  errText,
			attempts: max(1, it.Attempts),
			updated:  it.Updated,
		})
	}
	return nil
}
