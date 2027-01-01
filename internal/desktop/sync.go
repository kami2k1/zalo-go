package desktop

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

type syncResult struct {
	id                   model.ID
	seq                  uint64
	history, board       []inbox.Message
	version              int64
	historyOK, pinsOK    bool
	older, cached, newer bool
	cacheError           bool
	reachedOldest        bool
}
type connectionEvent struct {
	connected   bool
	reconnected bool
	endpoint    string
	code        int
	err         error
	willRetry   bool
}
type echoKey struct {
	thread   model.ID
	clientID string
}
type echoNotice struct {
	thread   model.ID
	clientID string
	msgID    model.ID
	isSelf   bool
	at       int64
}
type aiControlPush struct {
	actType string
	act     string
	data    json.RawMessage
}

const (
	maxSyncEventPayload = 256 << 10
	maxEchoHistory      = 512
	// Cloud pages may contain records that are intentionally filtered locally
	// (E2EE, undo, deleted, or a stale target).  Keep following a changed
	// cursor so an older visible page is not mistaken for the end of history.
	// The request context still bounds total time, and a repeated cursor stops
	// immediately below.
	maxCloudOlderHops = 4
)

var (
	activeNetworks sync.Map // *zalo.Client -> *network
	hookMu         sync.RWMutex
	boardHook      func(*network, event.BoardUpdate)
	cloudHook      func(*network, event.CloudUpdate)
	e2eeHook       func(*network, event.E2EESignal)
	e2eeThreadHook func(*network, model.ID) bool
	syncStateHook  func(*network, event.SyncState)
)

func registerBoardHook(fn func(*network, event.BoardUpdate)) {
	hookMu.Lock()
	boardHook = fn
	hookMu.Unlock()
}
func registerCloudHook(fn func(*network, event.CloudUpdate)) {
	hookMu.Lock()
	cloudHook = fn
	hookMu.Unlock()
}
func registerE2EEHook(fn func(*network, event.E2EESignal)) {
	hookMu.Lock()
	e2eeHook = fn
	hookMu.Unlock()
}
func registerE2EEThreadCheck(fn func(*network, model.ID) bool) {
	hookMu.Lock()
	e2eeThreadHook = fn
	hookMu.Unlock()
}
func registerSyncStateHook(fn func(*network, event.SyncState)) {
	hookMu.Lock()
	syncStateHook = fn
	hookMu.Unlock()
}

type cloudThreadCursor struct {
	nextMID   string
	isOld     bool
	exhausted bool
}

type archiveQueueCursorStore struct {
	archive *archive
}

func newArchiveQueueCursorStore(a *archive) zalo.QueueCursorStore {
	if a == nil {
		return nil
	}
	return &archiveQueueCursorStore{archive: a}
}

func (s *archiveQueueCursorStore) LoadQueueCursor(queueKey string) (zalo.QueueCursor, bool) {
	if s == nil || s.archive == nil {
		return zalo.QueueCursor{}, false
	}
	lastID, preIDs, ok := s.archive.LoadWSQueueCursor(queueKey)
	if !ok {
		return zalo.QueueCursor{}, false
	}
	cur := zalo.QueueCursor{LastActionID: model.ID(lastID)}
	if len(preIDs) > 0 {
		cur.PreIDs = make([]model.ID, len(preIDs))
		for i, id := range preIDs {
			cur.PreIDs[i] = model.ID(id)
		}
	}
	return cur, true
}

func (s *archiveQueueCursorStore) SaveQueueCursor(queueKey string, cursor zalo.QueueCursor) error {
	if s == nil || s.archive == nil {
		return nil
	}
	preIDs := make([]string, len(cursor.PreIDs))
	for i, id := range cursor.PreIDs {
		preIDs[i] = id.String()
	}
	evicted := s.archive.WSQueueCursorEvicted(queueKey)
	s.archive.SaveWSQueueCursor(queueKey, cursor.LastActionID.String(), preIDs, evicted)
	return nil
}

func isOfflineMessageWSCmd(cmd uint16) bool {
	switch cmd {
	case 510, 511, 710, 711, 513, 514, 515, 713, 715:
		return true
	default:
		return false
	}
}

func extractOfflineFrameMsgIDs(payload json.RawMessage) []model.ID {
	raw := decodeObject(payload)
	if len(raw) == 0 {
		return nil
	}
	var env struct {
		Msgs      []struct{ MsgID model.ID } `json:"msgs"`
		AllMsgs   []struct{ MsgID model.ID } `json:"allmsgs"`
		GroupMsgs []struct{ MsgID model.ID } `json:"groupMsgs"`
		PageMsgs  []struct{ MsgID model.ID } `json:"pageMsgs"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return nil
	}
	n := len(env.Msgs) + len(env.AllMsgs) + len(env.GroupMsgs) + len(env.PageMsgs)
	if n == 0 {
		return nil
	}
	out := make([]model.ID, 0, n)
	for _, list := range [][]struct{ MsgID model.ID }{env.Msgs, env.AllMsgs, env.GroupMsgs, env.PageMsgs} {
		for _, item := range list {
			if !item.MsgID.IsEmpty() {
				out = append(out, item.MsgID)
			}
		}
	}
	return out
}

type network struct {
	membership        groupMembershipClock
	previewReview     atomic.Pointer[groupPreviewReview]
	groupPolicy       groupPolicyFeed
	mentionDirectory  mentionDirectoryCache
	tabs              chatTabSync
	suggest           stickerSuggestionCache
	broadcastUsage    *broadcastUsage
	outbox            []pendingSend
	outboxClock       int64
	labels            accountLabelState
	senders           senderProfileState
	hidden            hiddenState
	directory         directoryWriter
	background        backgroundSync
	sharing           outgoingActivity
	folders           <-chan chatFolders
	saver             autosaveState
	lookupReply       *replyLookup
	alerts            desktopAlerts
	activity          activityState
	expiryDue         int64
	callSignals       chan event.CallSignal
	offer             *callOffer
	friendUpdates     chan event.FriendControl
	friendRequests    map[model.ID]string
	pollUpdates       chan event.PollUpdate
	ctx               context.Context
	c                 *zalo.Client
	wg                *sync.WaitGroup
	stop              context.CancelFunc
	sequence          uint64
	ready             chan syncResult
	updates           chan model.ID
	finished          chan result
	requests          chan operation
	due               time.Time
	current           model.ID
	version           int64
	drafts            map[model.ID]string
	draftMarks        map[model.ID]string
	archive           *archive
	search            *historySearch
	pins              map[model.ID]bool
	pinStore          *inbox.Store
	pinEvents         pinControlState
	restore           model.ID
	passiveRestore    model.ID // restored automatically, not opened by the user yet
	checkRev          uint64
	before            inbox.Message
	newer             bool
	refreshAgain      bool
	cacheWarned       bool
	reloadProgress    atomic.Pointer[reloadProgress]
	reloadBannerUntil time.Time
	overflowBefore    map[string]string
	reloadSheet       *deskSheet
	reloadDisplayed   *reloadProgress
	reloadQueued      bool
	recentChecked     sync.Map // group ID -> last server check in this login
	preloading        bool
	preloadAgain      bool
	unreadRetry       unreadRetryState
	reloaded          chan bool
	lastPreload       time.Time
	markResults       chan markSnapshot
	markGeneration    uint64
	mutes             map[model.ID]int64
	muteGeneration    uint64
	muteResults       chan muteSnapshot
	muteDue           int64

	// Single-listener lifecycle, cross-device event routing, keepalive & echo tracking.
	bindMu          sync.Mutex
	closed          atomic.Bool
	listening       atomic.Bool
	connected       atomic.Bool
	sessionExpired  atomic.Bool
	reconnects      atomic.Uint64
	unsub           []func()
	globalRefresh   atomic.Bool
	reconnectSync   atomic.Bool
	connEvents      chan connectionEvent
	clearUnreads    chan event.ClearUnread
	boardUpdates    chan event.BoardUpdate
	cloudUpdates    chan event.CloudUpdate
	e2eeSignals     chan event.E2EESignal
	syncStates      chan event.SyncState
	friendCards     friendCardCache
	peerExtras      peerExtraCache
	aiControlPushes chan aiControlPush
	netErrors       chan error
	echoUpdates     chan echoNotice
	echoSeen        map[echoKey]model.ID
	echoOrder       []echoKey
	lastNetErr      error
	lastErrorToast  time.Time
	onBoardUpdate   func(event.BoardUpdate)
	onCloudUpdate   func(event.CloudUpdate)
	onE2EESignal    func(event.E2EESignal)
	onSyncState     func(event.SyncState)
	onQueueOverflow func(event.QueueOverflow)
	onNetError      func(error)
	isE2EEThread    func(model.ID) bool

	// Wave 2C cloud V2 pagination state, WS overflow, and offline-alert suppression.
	cloudStateMu     sync.Mutex
	cloudCursors     map[model.ID]cloudThreadCursor
	queueOverflows   chan event.QueueOverflow
	connectedAtMS    atomic.Int64
	offlineReceived  atomic.Uint64
	offlineDisplayed uint64

	// Round 2: monotonic receipt watermarks, throttled thread-open status hydration,
	// one-time OA type probing, and monotonic optimistic reaction clientId generator.
	receiptMu        sync.RWMutex
	receiptMarks     map[model.ID]threadReceiptWatermark
	statusHydratedAt map[model.ID]time.Time
	peerTypeProbedMu sync.Mutex
	peerTypeProbed   map[model.ID]bool
	reactClock       atomic.Int64

	// Round 3: app-session background sync context (detached from modals; cancelled
	// only on logout/shutdown or explicit user stop confirmation) + UI callback queue.
	bgSyncCtx     context.Context
	bgSyncCancel  context.CancelFunc
	bgSyncActions chan func()
}
type operation struct {
	localID   string
	gif       gifItem
	gifSource int
	richText
	sticker          model.StickerItem
	voice            []byte
	action           string
	encrypted        bool
	id               model.ID
	contact          model.ID
	direct           bool
	pinTab           int
	text             string
	m                inbox.Message
	version          int64
	icon             model.ReactionIcon
	reactClientID    int64
	optimisticReact  bool
	prevSelfReactors []inbox.Reactor
	received         uint64
	duration, until  int64
	ttl              int64
	clientID         string
	file             *attachment
	batch            []inbox.Message
	forwardMsgType   int
	forwardMsgInfo   string
	forwardTargets   []model.ID
	forwardDone      chan<- error
	forwardEcho      *model.Message
}
type result struct {
	op  operation
	err error
	id  model.ID
}

var online *network

func decodeObject(data json.RawMessage) json.RawMessage {
	for i := 0; i < 3; i++ {
		data = bytes.TrimSpace(data)
		if len(data) == 0 {
			return nil
		}
		if data[0] == '"' {
			var str string
			if json.Unmarshal(data, &str) != nil {
				return nil
			}
			data = json.RawMessage(str)
			continue
		}
		var nested struct{ Data json.RawMessage }
		if json.Unmarshal(data, &nested) == nil && len(nested.Data) > 0 {
			data = nested.Data
			continue
		}
		break
	}
	return data
}
func decodeHistory(raw json.RawMessage, self, group model.ID) ([]inbox.Message, bool) {
	var env struct{ GroupMsgs, Messages, Msgs []model.Message }
	data := decodeObject(raw)
	if json.Unmarshal(data, &env) != nil {
		if json.Unmarshal(data, &env.GroupMsgs) != nil {
			return nil, false
		}
	}
	batch := env.GroupMsgs
	if batch == nil {
		batch = env.Messages
	}
	if batch == nil {
		batch = env.Msgs
	}
	if batch == nil {
		return nil, false
	}
	page := make([]inbox.Message, 0, min(64, len(batch)))
	recalled := map[model.ID]bool{}
	for _, m := range batch {
		if m.MsgType == model.MsgTypeUndo && !m.IsE2EE && (m.IDTo == "" || m.IDTo.StripGroupPrefix() == group.StripGroupPrefix()) {
			var u struct{ GlobalMsgID model.ID }
			if json.Unmarshal(m.RawContent, &u) == nil && !u.GlobalMsgID.IsEmpty() && u.GlobalMsgID != "0" {
				recalled[u.GlobalMsgID] = true
			}
		}
	}
	for _, m := range batch {
		if m.IsE2EE || m.MsgType.IsHistoryControl() || m.MsgID == "" || m.IDTo != "" && m.IDTo.StripGroupPrefix() != group.StripGroupPrefix() {
			continue
		}
		isSelf := m.UIDFrom == "0" || self != "" && m.UIDFrom == self
		if m.UIDFrom == "0" && self != "" {
			m.UIDFrom = self
		}
		v := inbox.FromModel(m, model.ID(group.StripGroupPrefix()), isSelf)
		if len(v.Text) > inbox.MaxBody {
			continue
		}
		v.GlobalID = v.GlobalMsgID()
		if recalled[m.MsgID] || recalled[model.ID(v.GlobalID)] {
			v.Recall()
		}
		v.Expire(time.Now().UnixMilli())
		page = append(page, v)
		if len(page) == 64 {
			break
		}
	}
	return page, true
}
func mergeHistory(page, old []inbox.Message) []inbox.Message {
	nowMS := time.Now().UnixMilli()
	if len(old) == 0 && len(page) < 2 && (len(page) == 0 || !page[0].DeletedForMe && (page[0].Expires == 0 || page[0].Expires > nowMS)) {
		return page
	}
	seen := make(map[string]int, len(page)+len(old))
	out := make([]inbox.Message, 0, len(page)+len(old))
	hasDeletion := false
	for _, list := range [][]inbox.Message{page, old} {
		for _, m := range list {
			m.Expire(nowMS)
			hasDeletion = hasDeletion || m.DeletedForMe
			if m.ID != "" {
				if i, exists := seen[m.ID]; exists {
					// Keep tombstones until all copies have been considered. A
					// stale archive row must never bring back a hidden attachment.
					out[i] = mergeHistoryCopy(out[i], m, nowMS)
					continue
				}
				seen[m.ID] = len(out)
			}
			out = append(out, m)
		}
	}
	if hasDeletion {
		out = slices.DeleteFunc(out, func(m inbox.Message) bool { return m.DeletedForMe })
	}
	slices.SortStableFunc(out, func(a, b inbox.Message) int {
		if a.At > b.At {
			return -1
		}
		if a.At < b.At {
			return 1
		}
		return 0
	})
	return out
}
func cloneBoundedRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || len(raw) > maxSyncEventPayload {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}
func decryptControlString(cipherText, decryptKey string) (json.RawMessage, bool) {
	if cipherText == "" || decryptKey == "" {
		return nil, false
	}
	key, err := base64.StdEncoding.DecodeString(decryptKey)
	if err != nil || (len(key) != 16 && len(key) != 24 && len(key) != 32) {
		return nil, false
	}
	ct, err := base64.StdEncoding.DecodeString(cipherText)
	if err != nil || len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return nil, false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	out := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(out, ct)
	pad := int(out[len(out)-1])
	if pad < 1 || pad > aes.BlockSize || pad > len(out) {
		return nil, false
	}
	for _, b := range out[len(out)-pad:] {
		if int(b) != pad {
			return nil, false
		}
	}
	plain := out[:len(out)-pad]
	if !json.Valid(plain) {
		return nil, false
	}
	return json.RawMessage(plain), true
}
func unwrapControlFrame(raw json.RawMessage, decryptKey string) json.RawMessage {
	for range 3 {
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" {
			return nil
		}
		raw = json.RawMessage(trimmed)
		if raw[0] == '"' {
			var str string
			if json.Unmarshal(raw, &str) != nil {
				return nil
			}
			s := strings.TrimSpace(str)
			if s != "" && (s[0] == '{' || s[0] == '[') && json.Valid([]byte(s)) {
				raw = json.RawMessage(s)
				continue
			}
			if plain, ok := decryptControlString(s, decryptKey); ok {
				raw = plain
				continue
			}
			return nil
		}
		var wrapper struct {
			Act      string          `json:"act"`
			ActType  string          `json:"act_type"`
			Controls json.RawMessage `json:"controls"`
			Data     json.RawMessage `json:"data"`
		}
		if json.Unmarshal(raw, &wrapper) != nil || wrapper.Act != "" || wrapper.ActType != "" || len(wrapper.Controls) > 0 || len(wrapper.Data) == 0 {
			break
		}
		raw = wrapper.Data
	}
	return raw
}
func extractAIControlPushes(payload json.RawMessage, decryptKey string) []aiControlPush {
	if len(payload) == 0 || len(payload) > maxSyncEventPayload {
		return nil
	}
	body := unwrapControlFrame(payload, decryptKey)
	if len(body) == 0 {
		return nil
	}
	var batch struct {
		Controls []struct {
			Content struct {
				Act     string          `json:"act"`
				ActType string          `json:"act_type"`
				Data    json.RawMessage `json:"data"`
			} `json:"content"`
		} `json:"controls"`
		Act     string          `json:"act"`
		ActType string          `json:"act_type"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &batch) != nil {
		return nil
	}
	var out []aiControlPush
	add := func(actType, act string, data json.RawMessage) {
		kind := strings.ToLower(strings.TrimSpace(actType))
		if kind != "voice2text" && kind != "translate" {
			return
		}
		cloned := cloneBoundedRaw(data)
		if len(cloned) == 0 {
			return
		}
		out = append(out, aiControlPush{actType: kind, act: strings.TrimSpace(act), data: cloned})
	}
	for _, item := range batch.Controls {
		add(item.Content.ActType, item.Content.Act, item.Content.Data)
	}
	add(batch.ActType, batch.Act, batch.Data)
	return out
}
func directThreadID(c *zalo.Client, peer model.ID, isSelf bool) model.ID {
	raw := model.ID(strings.TrimPrefix(strings.TrimSpace(peer.String()), "u"))
	var selfID model.ID
	if c != nil {
		selfID = model.ID(strings.TrimPrefix(strings.TrimSpace(c.SelfID().String()), "u"))
	}
	cloudTID := cloudOfMeThreadID(c)
	if raw == "" || raw == "0" {
		if !isSelf {
			return ""
		}
		if cloudTID != "" {
			return cloudTID
		}
		if selfID != "" && selfID != "0" {
			return model.ID("u" + selfID.String())
		}
		return ""
	}
	if (selfID != "" && raw == selfID) || (cloudTID != "" && model.ID("u"+raw.String()) == cloudTID) {
		if cloudTID != "" {
			return cloudTID
		}
		if selfID != "" && selfID != "0" {
			return model.ID("u" + selfID.String())
		}
	}
	return model.ID("u" + raw.String())
}
func (n *network) attachArchive(cache *archive) {
	if n == nil {
		return
	}
	n.bindMu.Lock()
	n.archive = cache
	c := n.c
	n.bindMu.Unlock()
	if c != nil {
		if cache != nil {
			if sid := c.SendToMeID(); !sid.IsEmpty() {
				cache.SetCloudThread(sid)
			}
			c.SetQueueCursorStore(newArchiveQueueCursorStore(cache))
		} else {
			c.SetQueueCursorStore(nil)
		}
	}
}
func (n *network) currentArchive() *archive {
	if n == nil {
		return nil
	}
	n.bindMu.Lock()
	a := n.archive
	n.bindMu.Unlock()
	return a
}
func (n *network) cloudCursor(id model.ID) (cloudThreadCursor, bool) {
	if n == nil || id == "" {
		return cloudThreadCursor{}, false
	}
	key := model.ID(normalizeCloudSegmentThread(id))
	n.cloudStateMu.Lock()
	cur, ok := n.cloudCursors[key]
	n.cloudStateMu.Unlock()
	return cur, ok
}
func (n *network) setCloudCursor(id model.ID, cur cloudThreadCursor) {
	if n == nil || id == "" {
		return
	}
	key := model.ID(normalizeCloudSegmentThread(id))
	n.cloudStateMu.Lock()
	if n.cloudCursors == nil {
		n.cloudCursors = make(map[model.ID]cloudThreadCursor)
	}
	n.cloudCursors[key] = cur
	n.cloudStateMu.Unlock()
}
func (n *network) resetCloudCursors() {
	if n == nil {
		return
	}
	n.cloudStateMu.Lock()
	clear(n.cloudCursors)
	n.cloudStateMu.Unlock()
}
func (n *network) listenLiveAlerts(addSub func(func())) {
	n.alerts.incoming = make(chan model.ID, 128)
	n.listenMutes()
	if n.c == nil || n.c.Handle == nil {
		return
	}
	selfID := n.c.SelfID()
	queue := func(id model.ID, m model.Message, self, direct bool) {
		if n.closed.Load() || self || (selfID != "" && m.UIDFrom == selfID) ||
			m.TTL != 0 && (m.TimestampMS <= 0 || m.TTL <= 0 || m.TimestampMS <= time.Now().UnixMilli()-m.TTL) ||
			m.MsgID.IsEmpty() || id.IsEmpty() || m.MsgType.IsHistoryControl() || m.UIDFrom == "0" || len(id) > 128 ||
			isCloudOfMeThread(n.c, id) {
			return
		}
		if at := n.connectedAtMS.Load(); at > 0 && m.TimestampMS > 1_000_000_000_000 && m.TimestampMS < at-60_000 {
			return
		}
		n.queueReceipt(id, m)
		n.alerts.queueIncoming(id, m, direct)
	}
	addSub(n.c.Handle.OnGroupMessage(func(_ context.Context, m event.GroupMessage) {
		if !m.Offline {
			queue(model.ID(m.GroupID.StripGroupPrefix()), m.Message, m.IsSelf, false)
		}
	}))
	addSub(n.c.Handle.OnMessage(func(_ context.Context, m event.Message) {
		if m.Offline {
			return
		}
		peer := m.UIDFrom
		if m.IsSelf {
			peer = m.IDTo
		}
		id := directThreadID(n.c, peer, m.IsSelf)
		if id != "" {
			queue(id, m.Message, m.IsSelf, true)
		}
	}))
}
func (n *network) ensureCloudOfMe(s *inbox.Store) model.ID {
	if n == nil || s == nil {
		return ""
	}
	id, _ := ensureCloudOfMeStore(n.c, s)
	if id != "" {
		if a := n.currentArchive(); a != nil {
			a.SetCloudThread(id)
		}
		n.probeCloudOfMeAvatar(id, s)
	}
	return id
}

func (n *network) backgroundSyncContext() context.Context {
	if n == nil {
		return context.Background()
	}
	if n.bgSyncCtx != nil {
		return n.bgSyncCtx
	}
	if n.ctx != nil {
		return n.ctx
	}
	return context.Background()
}

func (n *network) postBgSyncUI(fn func()) {
	if fn == nil {
		return
	}
	if n == nil || n.bgSyncActions == nil || n.closed.Load() {
		return
	}
	select {
	case n.bgSyncActions <- fn:
		wakeUI()
	default:
		wakeUI()
	}
}
func (n *network) isE2EE(id model.ID) bool {
	if n == nil || id == "" {
		return false
	}
	if n.isE2EEThread != nil && n.isE2EEThread(id) {
		return true
	}
	hookMu.RLock()
	fn := e2eeThreadHook
	hookMu.RUnlock()
	return fn != nil && fn(n, id)
}
func (n *network) resetTypingDebounce() {
	if n == nil {
		return
	}
	n.sharing.recentlyTyped = ""
	n.sharing.typingDue = time.Time{}
}
func (n *network) recordEcho(thread model.ID, clientID string, msgID model.ID) {
	if n == nil || thread == "" || clientID == "" || msgID.IsEmpty() {
		return
	}
	k := echoKey{thread: thread, clientID: clientID}
	if n.echoSeen == nil {
		n.echoSeen = make(map[echoKey]model.ID)
	}
	if _, exists := n.echoSeen[k]; !exists {
		if len(n.echoOrder) >= maxEchoHistory {
			delete(n.echoSeen, n.echoOrder[0])
			copy(n.echoOrder, n.echoOrder[1:])
			n.echoOrder[len(n.echoOrder)-1] = k
		} else {
			n.echoOrder = append(n.echoOrder, k)
		}
	}
	n.echoSeen[k] = msgID
}
func (n *network) echoedMsgID(thread model.ID, clientID string) (model.ID, bool) {
	if n == nil || thread == "" || clientID == "" || len(n.echoSeen) == 0 {
		return "", false
	}
	id, ok := n.echoSeen[echoKey{thread: thread, clientID: clientID}]
	return id, ok && !id.IsEmpty()
}
func (n *network) reconcileOutboxEcho(thread model.ID, clientID string, msgID model.ID) bool {
	if n == nil || thread == "" || clientID == "" || msgID.IsEmpty() {
		return false
	}
	n.recordEcho(thread, clientID, msgID)
	return n.reconcileEcho(thread, msgID, clientID)
}
func (n *network) close() {
	if n == nil || !n.closed.CompareAndSwap(false, true) {
		return
	}
	n.bindMu.Lock()
	unsubs := n.unsub
	n.unsub = nil
	stop := n.stop
	n.stop = nil
	bgCancel := n.bgSyncCancel
	n.bgSyncCancel = nil
	c := n.c
	n.bindMu.Unlock()
	if stop != nil {
		stop()
	}
	if bgCancel != nil {
		bgCancel()
	}
	n.stopActivity()
	releasePhoneTransferForNetwork(n)
	for _, fn := range unsubs {
		if fn != nil {
			fn()
		}
	}
	if c != nil {
		if cur, ok := activeNetworks.Load(c); ok && cur == n {
			activeNetworks.CompareAndDelete(c, n)
		}
	}
}
func (n *network) listen(ctx context.Context) error {
	if n == nil || n.c == nil {
		return zalo.ErrNotAuthenticated
	}
	if !n.listening.CompareAndSwap(false, true) {
		return errors.New("zalo-go: listener already active")
	}
	defer n.listening.Store(false)
	err := n.c.Listen(ctx)
	if err != nil && ctx.Err() == nil {
		connectionDown.Store(true)
		if n.netErrors != nil {
			select {
			case n.netErrors <- err:
			default:
			}
		}
		wakeUI()
	}
	return err
}
func (n *network) scrubDisallowedReceipts() {
	if n == nil {
		return
	}
	a := &n.sharing
	if len(a.pending) > 0 {
		for k := range a.pending {
			if isCloudOfMeThread(n.c, k.thread) || n.isE2EE(k.thread) {
				a.removeSeen(k)
			}
		}
	}
	if len(a.delivered) > 0 {
		a.delivered = slices.DeleteFunc(a.delivered, func(v incomingReceipt) bool {
			return isCloudOfMeThread(n.c, v.thread) || n.isE2EE(v.thread)
		})
	}
}
func (n *network) drainActivitySafely(now time.Time) {
	if n == nil {
		return
	}
	defer n.saveSeenRetries()
	if !n.hasPendingActivity() {
		return
	}
	n.drainActivity(now)
}
func (n *network) signalUpdate(id model.ID) {
	if n == nil || n.closed.Load() {
		return
	}
	if id == "" {
		// The atomic flag is the queue for global invalidations. Sending the
		// same signal through updates also schedules a second pass when the
		// bounded per-thread drain spans multiple frames.
		if !n.globalRefresh.Swap(true) {
			wakeUI()
		}
		return
	}
	if n.updates == nil {
		wakeUI()
		return
	}
	select {
	case n.updates <- id:
	default:
	}
	wakeUI()
}

func startNetwork(ctx context.Context, c *zalo.Client, wg *sync.WaitGroup) *network {
	if c != nil {
		if prev, loaded := activeNetworks.Load(c); loaded {
			if old, ok := prev.(*network); ok && old != nil {
				old.close()
			}
		}
	}
	bgBase := ctx
	if bgBase == nil {
		bgBase = context.Background()
	}
	bgCtx, bgCancel := context.WithCancel(bgBase)
	n := &network{
		reloaded:        make(chan bool, 1),
		ctx:             ctx,
		bgSyncCtx:       bgCtx,
		bgSyncCancel:    bgCancel,
		bgSyncActions:   make(chan func(), 16),
		c:               c,
		wg:              wg,
		ready:           make(chan syncResult, 4),
		updates:         make(chan model.ID, 64),
		finished:        make(chan result, 32),
		requests:        make(chan operation, 32),
		drafts:          map[model.ID]string{},
		pins:            map[model.ID]bool{},
		friendUpdates:   make(chan event.FriendControl, 64),
		pollUpdates:     make(chan event.PollUpdate, 32),
		connEvents:      make(chan connectionEvent, 16),
		clearUnreads:    make(chan event.ClearUnread, 64),
		boardUpdates:    make(chan event.BoardUpdate, 32),
		cloudUpdates:    make(chan event.CloudUpdate, 64),
		e2eeSignals:     make(chan event.E2EESignal, 64),
		syncStates:      make(chan event.SyncState, 512),
		aiControlPushes: make(chan aiControlPush, 32),
		queueOverflows:  make(chan event.QueueOverflow, 16),
		netErrors:       make(chan error, 16),
		echoUpdates:     make(chan echoNotice, 128),
	}
	if c != nil {
		activeNetworks.Store(c, n)
	}
	addSub := func(fn func()) {
		if fn == nil {
			return
		}
		n.bindMu.Lock()
		if n.closed.Load() {
			n.bindMu.Unlock()
			fn()
			return
		}
		n.unsub = append(n.unsub, fn)
		n.bindMu.Unlock()
	}
	if c != nil && c.Handle != nil {
		n.listenReactionActivity(addSub)
		n.listenCalls()
		n.listenLiveAlerts(addSub)
		n.listenActivity()
		var receiptStore *inbox.Store
		if groups != nil {
			receiptStore = groups.store
		}
		n.listenConversationPins(receiptStore, addSub)
		addSub(c.Handle.OnTyping(func(_ context.Context, _ event.Typing) {
			if !n.closed.Load() {
				wakeUI()
			}
		}))
		addSub(c.Handle.OnDelivered(func(_ context.Context, v event.Delivered) {
			if n.closed.Load() {
				return
			}
			tid := activityID(v.ConvID, v.IsGroup)
			if !v.IsGroup && !strings.HasPrefix(v.ConvID.String(), "g") {
				tid = directThreadID(c, v.ConvID, true)
			}
			if !v.GlobalOnly && (v.MsgID != "" && v.MsgID != "0" || v.CliMsgID == "") {
				n.recordThreadStatusWatermark(tid, v.MsgID, v.Timestamp, delivered, v.DeliveredUIDs)
			}
			if receiptStore != nil {
				receiptStore.ApplyReceipt(tid, v.MsgID, v.CliMsgID, v.GlobalOnly, v.Timestamp, inbox.StatusDelivered)
			}
			wakeUI()
		}))
		addSub(c.Handle.OnSeen(func(_ context.Context, v event.Seen) {
			if n.closed.Load() {
				return
			}
			tid := activityID(v.ConvID, v.IsGroup)
			if !v.IsGroup && !strings.HasPrefix(v.ConvID.String(), "g") {
				tid = directThreadID(c, v.ConvID, true)
			}
			if !v.GlobalOnly && (v.MsgID != "" && v.MsgID != "0" || v.CliMsgID == "") {
				n.recordThreadStatusWatermark(tid, v.MsgID, v.Timestamp, readByPeer, v.SeenUIDs)
			}
			if receiptStore != nil {
				receiptStore.ApplyReceipt(tid, v.MsgID, v.CliMsgID, v.GlobalOnly, v.Timestamp, inbox.StatusSeen)
			}
			wakeUI()
		}))
		addSub(c.Handle.OnCallSignal(func(_ context.Context, _ event.CallSignal) {
			if !n.closed.Load() {
				wakeUI()
			}
		}))
		addSub(c.Handle.OnMessage(func(_ context.Context, v event.Message) {
			if n.closed.Load() || v.MsgType.IsHistoryControl() {
				return
			}
			peer := v.UIDFrom
			if v.IsSelf {
				peer = v.IDTo
			}
			id := directThreadID(c, peer, v.IsSelf)
			if id == "" {
				return
			}
			if v.MsgType == inbox.MsgTypeOA {
				applyPeerTypeFlags(id, true, false, false)
				n.probePeerType(id)
			}
			if v.IsSelf && v.CliMsgID != "" && !v.MsgID.IsEmpty() {
				select {
				case n.echoUpdates <- echoNotice{thread: id, clientID: v.CliMsgID, msgID: v.MsgID, isSelf: true, at: v.TimestampMS}:
					wakeUI()
				default:
				}
			} else if !v.IsSelf {
				select {
				case n.echoUpdates <- echoNotice{thread: id, isSelf: false}:
					wakeUI()
				default:
				}
			}
		}))
		addSub(c.Handle.OnGroupMessage(func(_ context.Context, v event.GroupMessage) {
			if n.closed.Load() || v.MsgType.IsHistoryControl() {
				return
			}
			id := model.ID(v.GroupID.StripGroupPrefix())
			if id == "" {
				return
			}
			if v.IsSelf && v.CliMsgID != "" && !v.MsgID.IsEmpty() {
				select {
				case n.echoUpdates <- echoNotice{thread: id, clientID: v.CliMsgID, msgID: v.MsgID, isSelf: true, at: v.TimestampMS}:
					wakeUI()
				default:
				}
			} else if !v.IsSelf {
				select {
				case n.echoUpdates <- echoNotice{thread: id, isSelf: false}:
					wakeUI()
				default:
				}
			}
		}))
		addSub(c.Handle.OnClearUnread(func(_ context.Context, v event.ClearUnread) {
			if n.closed.Load() || !v.Subchat && !v.HasMessageCursor() {
				return
			}
			if v.Subchat {
				if _, ok := zalo.DecodeTabSeen(v.Raw); !ok {
					return
				}
			} else {
				v.Raw = nil
			}
			select {
			case n.clearUnreads <- v:
				wakeUI()
			default:
			}
		}))
		addSub(c.Handle.OnFriendControl(func(_ context.Context, v event.FriendControl) {
			if n.closed.Load() {
				return
			}
			v.Raw = nil
			select {
			case n.friendUpdates <- v:
				wakeUI()
			case <-ctx.Done():
			}
		}))
		addSub(c.Handle.OnPollUpdate(func(_ context.Context, v event.PollUpdate) {
			if n.closed.Load() {
				return
			}
			v.Raw = nil
			select {
			case n.pollUpdates <- v:
				wakeUI()
			default:
			}
		}))
		addSub(c.Handle.OnBoardUpdate(func(_ context.Context, v event.BoardUpdate) {
			if n.closed.Load() {
				return
			}
			id := model.ID(v.GroupID.StripGroupPrefix())
			v.Raw = cloneBoundedRaw(v.Raw)
			select {
			case n.boardUpdates <- v:
			default:
			}
			n.signalUpdate(id)
		}))
		addSub(c.Handle.OnCloudUpdate(func(_ context.Context, v event.CloudUpdate) {
			if n.closed.Load() {
				return
			}
			v.Raw = cloneBoundedRaw(v.Raw)
			select {
			case n.cloudUpdates <- v:
			default:
			}
			n.signalUpdate("")
		}))
		addSub(c.Handle.OnE2EESignal(func(_ context.Context, v event.E2EESignal) {
			if n.closed.Load() {
				return
			}
			v.Raw = cloneBoundedRaw(v.Raw)
			select {
			case n.e2eeSignals <- v:
				wakeUI()
			default:
			}
		}))
		addSub(c.Handle.OnConnected(func(_ context.Context, v event.Connected) {
			if n.closed.Load() {
				return
			}
			connectionDown.Store(false)
			n.connected.Store(true)
			n.connectedAtMS.Store(time.Now().UnixMilli())
			if v.Reconnected {
				n.reconnects.Add(1)
				n.reconnectSync.Store(true)
			}
			select {
			case n.connEvents <- connectionEvent{connected: true, reconnected: v.Reconnected, endpoint: v.Endpoint}:
			default:
			}
			wakeUI()
		}))
		addSub(c.Handle.OnDisconnected(func(_ context.Context, v event.Disconnected) {
			if n.closed.Load() {
				return
			}
			connectionDown.Store(true)
			n.connected.Store(false)
			select {
			case n.connEvents <- connectionEvent{connected: false, code: v.Code, err: v.Err, willRetry: v.WillRetry}:
			default:
			}
			wakeUI()
		}))
		addSub(c.Handle.OnError(func(_ context.Context, err error) {
			if n.closed.Load() || err == nil {
				return
			}
			select {
			case n.netErrors <- err:
				wakeUI()
			default:
			}
		}))
		addSub(c.Handle.OnSyncState(func(_ context.Context, v event.SyncState) {
			if n.closed.Load() {
				return
			}
			// Mobile requests have real deadlines. A blocked SDL loop or a
			// full UI queue must not delay a matching confirmation or batch.
			// Login prompts and unrelated controls still belong to the UI.
			if mgr := existingPhoneTransferForNetwork(n); mgr != nil {
				if v.ActType == "syncmsgmb" || v.ActType == "transfer_sync2" {
					mgr.HandleSyncState(v)
					return
				}
				if api, ok := mgr.api.(*zaloTransferAPI); ok && api.ResolveSyncStateReply(v) {
					return
				}
			}
			v.Raw = cloneBoundedRaw(v.Raw)
			select {
			case n.syncStates <- v:
				wakeUI()
			default:
			}
		}))
		addSub(c.Handle.OnQueueOverflow(func(_ context.Context, v event.QueueOverflow) {
			if n.closed.Load() {
				return
			}
			v.Raw = cloneBoundedRaw(v.Raw)
			if a := n.currentArchive(); a != nil {
				for _, qk := range v.Queues {
					lastID, preIDs, _ := a.LoadWSQueueCursor(qk)
					a.SaveWSQueueCursor(qk, lastID, preIDs, true)
				}
				_ = a.MarkCloudEvicted("")
			}
			n.resetCloudCursors()
			select {
			case n.queueOverflows <- v:
			default:
			}
			n.signalUpdate("")
		}))
		addSub(c.Handle.OnRawFrame(func(_ context.Context, frame event.RawFrame) {
			if n.closed.Load() {
				return
			}
			if isOfflineMessageWSCmd(frame.Cmd) {
				ids := extractOfflineFrameMsgIDs(frame.Payload)
				if len(ids) > 0 {
					n.offlineReceived.Add(uint64(len(ids)))
					wakeUI()
				}
				return
			}
			if frame.Cmd < 600 || frame.Cmd > 603 {
				return
			}
			for _, push := range extractAIControlPushes(frame.Payload, c.Session().DecryptKey) {
				select {
				case n.aiControlPushes <- push:
					wakeUI()
				default:
				}
			}
		}))
	}
	if wg != nil {
		wg.Go(func() {
			defer n.close()
			for {
				select {
				case <-ctx.Done():
					return
				case op := <-n.requests:
					timeout := 20 * time.Second
					if op.file != nil || op.action == "voice" {
						timeout = 90 * time.Second
					}
					req, stop := context.WithTimeout(ctx, timeout)
					var id model.ID
					var err error
					send := true
					if op.action == "threadPin" || op.action == "threadUnpin" {
						send, err = n.prepareConversationPin(req, op)
					}
					if send {
						id, err = perform(req, c, &op)
					}
					stop()
					select {
					case n.finished <- result{op, err, id}:
						wakeUI()
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	return n
}
func (n *network) nextReactClientID() int64 {
	if n == nil {
		return time.Now().UnixMilli()
	}
	now := time.Now().UnixMilli()
	for {
		prev := n.reactClock.Load()
		next := now
		if next <= prev {
			next = prev + 1
		}
		if n.reactClock.CompareAndSwap(prev, next) {
			return next
		}
	}
}

func extractMiniProfileAvatar(raw json.RawMessage, peer model.ID) string {
	if len(raw) == 0 || peer.IsEmpty() {
		return ""
	}
	type avatarWire struct {
		UserID          model.ID `json:"userId"`
		ID              model.ID `json:"id"`
		UID             model.ID `json:"uid"`
		Avatar          string   `json:"avatar"`
		Avt             string   `json:"avt"`
		Avatar120       string   `json:"avatar_120"`
		Avatar25        string   `json:"avatar_25"`
		AvatarURL       string   `json:"avatarUrl"`
		AvatarURLSnake  string   `json:"avatar_url"`
		FullAvt         string   `json:"fullAvt"`
		FullAvatarSnake string   `json:"full_avatar"`
	}
	pickAvatar := func(v avatarWire) string {
		for _, cand := range []string{v.Avatar, v.Avt, v.Avatar120, v.Avatar25, v.AvatarURL, v.AvatarURLSnake, v.FullAvt, v.FullAvatarSnake} {
			if clean := normalizeTrustedAvatarURL(cand); clean != "" {
				return clean
			}
		}
		return ""
	}
	matchKey := func(k string) bool {
		k = strings.TrimSpace(k)
		if k == peer.String() {
			return true
		}
		if base, _, ok := strings.Cut(k, "_"); ok && base == peer.String() {
			return true
		}
		return false
	}
	var walk func(msg json.RawMessage, depth int) string
	walk = func(msg json.RawMessage, depth int) string {
		if depth > 4 || len(msg) == 0 {
			return ""
		}
		trimmed := strings.TrimSpace(string(msg))
		if trimmed == "" || trimmed == "null" {
			return ""
		}
		if trimmed[0] == '"' {
			var s string
			if json.Unmarshal(msg, &s) == nil {
				return walk(json.RawMessage(s), depth+1)
			}
			return ""
		}
		if trimmed[0] == '[' {
			var list []avatarWire
			if json.Unmarshal(msg, &list) == nil {
				for _, item := range list {
					id := item.UserID
					if id == "" {
						id = item.ID
					}
					if id == "" {
						id = item.UID
					}
					if id == peer {
						if av := pickAvatar(item); av != "" {
							return av
						}
					}
				}
			}
			return ""
		}
		if trimmed[0] != '{' {
			return ""
		}
		var obj map[string]json.RawMessage
		if json.Unmarshal(msg, &obj) != nil {
			return ""
		}
		for _, wrapKey := range []string{"data", "changed_profiles", "unchanged_profiles", "profiles", "users"} {
			if sub, ok := obj[wrapKey]; ok {
				if av := walk(sub, depth+1); av != "" {
					return av
				}
			}
		}
		for k, v := range obj {
			if matchKey(k) {
				var item avatarWire
				if json.Unmarshal(v, &item) == nil {
					if av := pickAvatar(item); av != "" {
						return av
					}
				}
			}
		}
		var self avatarWire
		if json.Unmarshal(msg, &self) == nil {
			id := self.UserID
			if id == "" {
				id = self.ID
			}
			if id == "" {
				id = self.UID
			}
			if id == peer {
				return pickAvatar(self)
			}
		}
		return ""
	}
	return walk(raw, 0)
}

func (n *network) probeCloudOfMeAvatar(id model.ID, targetStore *inbox.Store) {
	if n == nil || n.c == nil || n.c.Profile == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() {
		return
	}
	if !isCloudOfMeThread(n.c, id) {
		return
	}
	peer := cloudOfMeUID(n.c)
	if !validID(peer) {
		return
	}
	n.peerTypeProbedMu.Lock()
	if n.peerTypeProbed == nil {
		n.peerTypeProbed = make(map[model.ID]bool)
	}
	if n.peerTypeProbed[peer] {
		n.peerTypeProbedMu.Unlock()
		return
	}
	if len(n.peerTypeProbed) >= 512 {
		clear(n.peerTypeProbed)
	}
	n.peerTypeProbed[peer] = true
	n.peerTypeProbedMu.Unlock()

	c := n.c
	parent := n.ctx
	tid := cloudOfMeThreadID(c)
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		raw, err := c.Profile.GetMiniProfiles(ctx, []model.ID{peer})
		if err != nil {
			return
		}
		av := extractMiniProfileAvatar(raw, peer)
		if av == "" {
			return
		}
		st := targetStore
		if st == nil && groups != nil {
			st = groups.store
		}
		if st != nil {
			st.SetSendToMeID(tid)
			st.DescribeWithAvatar(tid, cloudOfMeDisplayName(c), 0, av)
		}
		wakeUI()
	})
}

func (n *network) probePeerType(id model.ID) {
	if n == nil || n.c == nil || n.c.Profile == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() {
		return
	}
	if !strings.HasPrefix(id.String(), "u") {
		return
	}
	// Fetch send2me_id's REAL profile avatar (never skip send2me_id, and never mark it as OA!).
	if isCloudOfMeThread(n.c, id) {
		var st *inbox.Store
		if groups != nil {
			st = groups.store
		}
		n.probeCloudOfMeAvatar(id, st)
		return
	}
	peer := resolveDirectPeer(n.c, id)
	if !validID(peer) || peer == n.c.SelfID() || isPeerTypeKnown(peer) {
		return
	}
	n.peerTypeProbedMu.Lock()
	if n.peerTypeProbed == nil {
		n.peerTypeProbed = make(map[model.ID]bool)
	}
	if n.peerTypeProbed[peer] {
		n.peerTypeProbedMu.Unlock()
		return
	}
	if len(n.peerTypeProbed) >= 512 {
		clear(n.peerTypeProbed)
	}
	n.peerTypeProbed[peer] = true
	n.peerTypeProbedMu.Unlock()

	c := n.c
	parent := n.ctx
	n.wg.Go(func() {
		ctx, cancel := context.WithTimeout(parent, 8*time.Second)
		defer cancel()
		raw, err := c.Profile.GetMiniProfiles(ctx, []model.ID{peer})
		if err != nil {
			return
		}
		_ = memberProfiles(raw, []model.ID{peer})
		if isThreadOAID(id) {
			n.signalUpdate(id)
		}
	})
}

func (n *network) schedule(id model.ID) {
	n.bindMu.Lock()
	stop := n.stop
	n.stop = nil
	n.bindMu.Unlock()
	if stop != nil {
		stop()
	}
	n.sequence++
	n.before = inbox.Message{}
	n.newer = false
	n.refreshAgain = false
	if n.current != id {
		n.requestUnknownGroupPolicy(id)
		n.cancelSearch()
		n.version = 0
	}
	n.current = id
	n.syncTypingMirrors(time.Now())
	n.due = time.Now().Add(170 * time.Millisecond)
	if groups != nil {
		groups.syncing = true
	}
}
func (n *network) earlier(before inbox.Message) {
	if before.ID == "" || n.archive == nil && len(groups.history) >= 256 {
		groups.noOlder = true
		return
	}
	n.schedule(n.current)
	n.before = inbox.Message{ID: before.ID, GlobalID: before.GlobalID, At: before.At}
	n.due = time.Now()
}
func (n *network) fetchRange(ctx context.Context, id model.ID, targetMID string, msgJump bool, localPage []inbox.Message) (cloudBatch, error) {
	if n == nil || n.c == nil {
		return cloudBatch{}, errors.New("network client unavailable")
	}
	return fetchCloudRangeV2(ctx, n.c, n.currentArchive(), id, targetMID, msgJump, collectLocalGlobalMsgIDs(localPage))
}
func (n *network) fetch() {
	n.due = time.Time{}
	ctx, stop := context.WithTimeout(n.ctx, 23*time.Second)
	n.bindMu.Lock()
	n.stop = stop
	n.bindMu.Unlock()
	id, seq, before, cache, newer := n.current, n.sequence, n.before, n.currentArchive(), n.newer
	// Resolve OA status while the SDL thread owns the directory and header.
	cloudSupported, useOAHistory := isCloudHistorySupported(n.c, id)
	if before.ID == "" && !newer {
		n.hydrateThreadStatus(id)
		n.probePeerType(id)
	}
	n.wg.Go(func() {
		defer stop()
		older := before.ID != ""
		deliver := func(r syncResult) {
			if !r.cached && len(r.history) > 0 && ctx.Err() == nil {
				r.history = n.resolveHistorySenders(ctx, id, r.history)
			}
			if errors.Is(ctx.Err(), context.Canceled) {
				return
			}
			select {
			case n.ready <- r:
				wakeUI()
			case <-n.ctx.Done():
			}
		}
		r := syncResult{id: id, seq: seq, older: older, newer: newer}
		if newer && cache != nil {
			page, e := documentViewWindow(ctx, cache, id, before, true)
			r.history, r.cacheError, r.historyOK = page, e != nil, e == nil
			deliver(r)
			return
		}
		var localPage []inbox.Message
		if cache != nil {
			page, e := documentViewWindow(ctx, cache, id, before, false)
			r.cacheError = e != nil
			if len(page) > 0 {
				localPage = page
				r.history = page
				if !older {
					deliver(syncResult{id: id, seq: seq, history: page, historyOK: true, cached: true})
				}
			}
		}
		loadPins := func() {
			if !older {
				r.board, r.version, r.pinsOK = loadTimelinePins(ctx, n.c, id, cloudSupported, useOAHistory)
			}
		}
		if !cloudSupported {
			r.historyOK = !r.cacheError
			if !older && len(r.history) < inbox.MaxPage {
				r.reachedOldest = true
			}
			loadPins()
			deliver(r)
			return
		}
		if n.c == nil || n.c.Cloud == nil {
			r.historyOK = !r.cacheError
			deliver(r)
			return
		}
		var recalled map[string]bool
		persistBatch := func(batch *cloudBatch, anchorEndMID string) bool {
			// A filtered page may carry only an undo for a later page.
			// The asynchronous archive writer need not have committed it yet.
			applyCloudRecalls(batch.messages, recalled)
			for _, mid := range batch.recalls {
				if recalled == nil {
					recalled = make(map[string]bool)
				}
				recalled[mid] = true
			}
			if cache == nil {
				return true
			}
			cache.RecordDocumentDeletes(id, batch.deletes)
			batch.messages = cache.afterDeletion(id, batch.messages)
			r.history = cache.afterDeletion(id, r.history)
			// The cached page may already be on screen. Revalidate a copy
			// alongside the response in case a deletion committed in flight.
			nCloud := len(batch.messages)
			checked := append(batch.messages, r.history...)
			if err := cache.redact(ctx, id, checked); err != nil {
				r.cacheError = true
				r.history = nil
				return false
			}
			deleted := func(m inbox.Message) bool { return m.DeletedForMe }
			batch.messages = slices.DeleteFunc(checked[:nCloud:nCloud], deleted)
			if len(batch.messages) == 0 && !batch.more {
				batch.exhausted = true
			}
			r.history = checked[nCloud:]
			applyCloudRecalls(r.history, recalled)
			r.history = slices.DeleteFunc(r.history, deleted)
			for _, mid := range batch.recalls {
				cache.Forget(id, mid)
			}
			for _, m := range batch.messages {
				if ctx.Err() != nil {
					break
				}
				cache.Put(id, m)
			}
			if seg, ok := batch.segment(anchorEndMID); ok {
				_ = cache.UpsertCloudSegment(id, seg)
			}
			return true
		}

		if !older {
			// A persisted segment covers past messages only. Check the server
			// once per login before taking the fast path on a repeat open.
			_, verified := n.recentChecked.Load(id)
			verified = verified && cache != nil && len(localPage) > 0
			if !verified {
				req, cancel := context.WithTimeout(ctx, 10*time.Second)
				batch, err := fetchCloudHistoryPage(req, n.c, id, cloudCursor{mid: zalo.MaxCloudMsgID, old: false}, collectLocalGlobalMsgIDs(localPage))
				cancel()
				if err == nil {
					if persistBatch(&batch, "") {
						n.recentChecked.Store(id, true)
						n.setCloudCursor(id, cloudThreadCursor{
							nextMID:   batch.next.mid,
							isOld:     batch.isOld,
							exhausted: batch.exhausted,
						})
						r.history = mergeHistory(batch.messages, r.history)
						r.historyOK = true
					}
				} else if len(r.history) > 0 && !r.cacheError {
					r.historyOK = true
				}
			} else {
				r.historyOK = !r.cacheError
			}
			loadPins()
			deliver(r)
			return
		}

		// Scrolling up (older == true): serve from local cache when a full page
		// is already covered by a verified cloud segment; otherwise automatically
		// paginate FetchRecentV2 -> FetchOldV2 (isOld=1) and persist to archive.
		var segs []cloudSegment
		if cache != nil {
			segs, _ = cache.CloudSegments(id)
		}
		anchorMID := strings.TrimSpace(before.GlobalMsgID())
		if len(localPage) >= inbox.MaxPage && len(segs) > 0 && anchorMID != "" {
			oldestLocal := strings.TrimSpace(localPage[len(localPage)-1].GlobalMsgID())
			for _, seg := range segs {
				if oldestLocal != "" && compareMID(seg.StartMID, oldestLocal) <= 0 && compareMID(anchorMID, seg.EndMID) <= 0 {
					r.historyOK = !r.cacheError
					deliver(r)
					return
				}
			}
		}

		curState, hasState := n.cloudCursor(id)
		if hasState && curState.exhausted {
			r.historyOK = !r.cacheError
			deliver(r)
			return
		}
		useOld := hasState && curState.isOld
		if !useOld && len(segs) > 0 && anchorMID != "" {
			for _, seg := range segs {
				if seg.IsOld && compareMID(seg.StartMID, anchorMID) <= 0 && compareMID(anchorMID, seg.EndMID) <= 0 {
					useOld = true
					break
				}
			}
		}
		cursorMID := anchorMID
		if len(localPage) > 0 {
			if oldestLocal := strings.TrimSpace(localPage[len(localPage)-1].GlobalMsgID()); oldestLocal != "" && (cursorMID == "" || compareMID(oldestLocal, cursorMID) < 0) {
				cursorMID = oldestLocal
			}
		}
		if hasState && curState.nextMID != "" && curState.nextMID != "0" {
			if cursorMID == "" || compareMID(curState.nextMID, cursorMID) <= 0 {
				cursorMID = curState.nextMID
			}
		}
		localIDs := collectLocalGlobalMsgIDs(localPage)
		if anchorMID != "" && !slices.Contains(localIDs, anchorMID) && len(localIDs) < 50 {
			localIDs = append(localIDs, anchorMID)
		}

		cur := cloudCursor{mid: cursorMID, old: useOld}
		var fetched []inbox.Message
		var cloudErr error
		exhausted := false
		for hop := 0; hop < maxCloudOlderHops; hop++ {
			req, cancel := context.WithTimeout(ctx, 10*time.Second)
			batch, err := fetchCloudHistoryPage(req, n.c, id, cur, localIDs)
			cancel()
			if err != nil {
				cloudErr = err
				break
			}
			if !persistBatch(&batch, cur.mid) {
				cloudErr = errors.New("archive redact failed")
				break
			}
			if len(batch.messages) > 0 {
				fetched = mergeHistory(batch.messages, fetched)
			}
			nextOld := cur.old || batch.isOld
			transitionToOld := !cur.old && batch.isOld && batch.more && len(fetched) == 0
			n.setCloudCursor(id, cloudThreadCursor{
				nextMID:   batch.next.mid,
				isOld:     nextOld,
				exhausted: batch.exhausted && !transitionToOld,
			})
			// A tier change can legitimately reuse the same numeric cursor.
			if transitionToOld {
				cur = batch.next
				continue
			}
			if batch.exhausted {
				exhausted = true
				break
			}
			if len(fetched) == 0 && batch.more && batch.next.mid != "" && batch.next.mid != cur.mid {
				cur = cloudCursor{mid: batch.next.mid, old: nextOld}
				continue
			}
			break
		}
		switch {
		case len(fetched) > 0:
			r.history = mergeHistory(fetched, r.history)
			r.historyOK = true
		case len(r.history) > 0:
			r.historyOK = !r.cacheError
		case cloudErr != nil:
			// Keep historyOK=false on transient errors or 404 so noOlder is NOT set.
			r.historyOK = false
		case exhausted:
			// Only mark noOlder when the cloud endpoint actually returned exhausted/empty.
			r.historyOK = !r.cacheError
		default:
			r.historyOK = false
		}
		deliver(r)
	})
}
func (n *network) refreshPreviews() {
	if n == nil || n.c == nil || n.wg == nil || groups == nil || groups.store == nil {
		return
	}
	if n.preloading || time.Since(n.lastPreload) < 3*time.Second {
		// A reconnect or cross-device invalidation may arrive after the
		// in-flight request captured its server snapshot. Preserve one follow-up
		// instead of losing it when the caller consumes its invalidation flag.
		n.preloadAgain = true
		return
	}
	n.preloadAgain = false
	// A queued or immediate F5 can advance a failed cursor lookup. The
	// separate reconnect deadline still coalesces socket bursts.
	if (n.reloadQueued || n.lastPreload.IsZero()) && len(n.unreadRetry.pending) > 0 {
		n.unreadRetry.due = time.Now()
	}
	n.reloadQueued = false
	n.preloading = true
	n.publishReload(reloadProgress{stage: "Đang tải tin mới từ máy chủ"})
	n.ensureCloudOfMe(groups.store)
	n.refreshMarks()
	n.refreshMutes()
	n.refreshFolders()
	n.refreshLabels()
	n.lastPreload = time.Now()
	s := groups.store
	arch := n.currentArchive()
	overflow := n.overflowBefore
	n.overflowBefore = nil
	n.wg.Go(func() {
		ok := n.reloadMessages(s, arch, overflow)
		select {
		case n.reloaded <- ok:
			wakeUI()
		case <-n.ctx.Done():
		}
	})
}
func isHTTPNotFound(err error) bool {
	var sc interface{ HTTPStatus() int }
	return errors.As(err, &sc) && sc.HTTPStatus() == http.StatusNotFound
}

func (n *network) warnNetError(now time.Time, msg string) {
	if msg == "" || now.Sub(n.lastErrorToast) < 10*time.Second {
		return
	}
	n.lastErrorToast = now
	notice(msg)
}
func (n *network) classifyNetError(now time.Time, err error) {
	if err == nil {
		return
	}
	n.lastNetErr = err
	var apiErr *zalo.APIError
	if errors.As(err, &apiErr) {
		switch {
		case errors.Is(err, zalo.ErrCloudSessionRejected):
			// /api/cm/* 604 rejects cloud history only; never falsely invalidate the main session.
			return
		case apiErr.ErrorCode == 3000:
			connectionDown.Store(true)
			n.warnNetError(now, "Tài khoản đang kết nối ở phiên khác")
		case errors.Is(err, zalo.ErrRateLimited):
			n.warnNetError(now, "Máy chủ tạm giới hạn yêu cầu. Vui lòng thử lại sau.")
		case errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated):
			n.sessionExpired.Store(true)
			connectionDown.Store(true)
			n.warnNetError(now, "Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại.")
		}
	} else if errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated) {
		n.sessionExpired.Store(true)
		connectionDown.Store(true)
		n.warnNetError(now, "Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại.")
	}
	if n.onNetError != nil {
		n.onNetError(err)
	}
}
func (n *network) tickKeepAlive(now time.Time) bool {
	if n == nil {
		return false
	}
	a := &n.sharing
	changed := false
	if a.keepAliveDone != nil {
		select {
		case err := <-a.keepAliveDone:
			a.keepAliveDone = nil
			if err != nil {
				n.classifyNetError(now, err)
				changed = true
			}
		default:
			return false
		}
	}
	if n.c == nil || n.wg == nil || n.ctx == nil || n.closed.Load() || connectionDown.Load() || screenLock.open() || a.presenceState == presenceDeactive || a.keepAliveNext.IsZero() || now.Before(a.keepAliveNext) {
		return changed
	}
	a.keepAliveNext = now.Add(keepAliveInterval)
	done := make(chan error, 1)
	a.keepAliveDone = done
	c := n.c
	n.wg.Go(func() {
		req, stop := context.WithTimeout(n.ctx, 10*time.Second)
		err := keepAliveOnce(req, c)
		stop()
		select {
		case done <- err:
			wakeUI()
		default:
		}
	})
	return changed
}
func (n *network) drainEvents(now time.Time) bool {
	changed := false
	hookMu.RLock()
	bHook, cHook, eHook, sHook := boardHook, cloudHook, e2eeHook, syncStateHook
	hookMu.RUnlock()
drain:
	for range 64 {
		select {
		case v := <-n.friendUpdates:
			n.handleFriend(v)
			changed = true
		case v := <-n.pollUpdates:
			if v.PollID > 0 {
				rememberPoll(model.ID(v.GroupID.StripGroupPrefix()), model.Poll{PollID: v.PollID})
				changed = true
			}
		case v := <-n.clearUnreads:
			if v.Subchat {
				if seen, ok := zalo.DecodeTabSeen(v.Raw); ok && n.applyTabMarks([]zalo.TabSeen{seen}) {
					changed = true
				}
				continue
			}
			if !v.HasMessageCursor() {
				continue
			}
			id := activityID(v.ConvID, v.IsGroup)
			n.markGeneration++
			if id != "" {
				if n.alerts.current == id {
					n.alerts.current = ""
				}
				if len(n.sharing.pending) > 0 {
					for k := range n.sharing.pending {
						if k.thread == id && k.mid != "" && compareMID(k.mid.String(), v.LastMsgID.String()) <= 0 {
							n.sharing.removeSeen(k)
						}
					}
					n.saveSeenRetries()
				}
			}
			changed = true
		case v := <-n.boardUpdates:
			if n.onBoardUpdate != nil {
				n.onBoardUpdate(v)
			}
			if bHook != nil {
				bHook(n, v)
			}
			changed = true
		case v := <-n.cloudUpdates:
			if n.onCloudUpdate != nil {
				n.onCloudUpdate(v)
			}
			if cHook != nil {
				cHook(n, v)
			}
			changed = true
		case v := <-n.e2eeSignals:
			if n.onE2EESignal != nil {
				n.onE2EESignal(v)
			}
			if eHook != nil {
				eHook(n, v)
			}
			changed = true
		case fn := <-n.bgSyncActions:
			if fn != nil {
				fn()
			}
			changed = true
		case v := <-n.syncStates:
			if n.onSyncState != nil {
				n.onSyncState(v)
			}
			if sHook != nil {
				sHook(n, v)
			} else {
				handleNetworkSyncState(n, v)
			}
			changed = true
		case v := <-n.queueOverflows:
			n.recentChecked.Clear()
			for _, k := range v.Queues {
				if !groupMessageQueue(k) {
					continue
				}
				if n.overflowBefore == nil {
					n.overflowBefore = make(map[string]string)
				}
				if _, ok := n.overflowBefore[k]; !ok {
					n.overflowBefore[k] = v.PreviousLastIDs[k].String()
				}
				n.globalRefresh.Store(true)
			}
			if a := n.currentArchive(); a != nil {
				for _, qk := range v.Queues {
					lastID, preIDs, _ := a.LoadWSQueueCursor(qk)
					a.SaveWSQueueCursor(qk, lastID, preIDs, true)
				}
				_ = a.MarkCloudEvicted("")
			}
			n.resetCloudCursors()
			if n.current != "" {
				if supported, _ := isCloudHistorySupported(n.c, n.current); supported {
					n.signalUpdate(n.current)
				}
			}
			if n.onQueueOverflow != nil {
				n.onQueueOverflow(v)
			}
			changed = true
		case push := <-n.aiControlPushes:
			if aiTools != nil {
				switch push.actType {
				case "voice2text":
					if push.act == "" || push.act == "convert_finish" {
						if _, ok := aiTools.applyVoiceToTextPush(push.data); ok {
							changed = true
						}
					}
				case "translate":
					if aiTools.applyTranslateControlEvent(push.act, push.data) {
						changed = true
					}
				}
			}
		case ev := <-n.connEvents:
			if ev.connected {
				n.retryConnectedTransferCleanup()
				if ev.reconnected {
					// Let the viewer check the current message and renderer before
					// retrying. HTTP errors must not restart on every reconnect.
					if n == online && viewer != nil && viewer.networkFailure && photoOpen() {
						viewer.retryOnReconnect = true
					}
					n.sharing.reactions.reconcile = true
					// reconnectSync is lossless even when connEvents overflows.
					// Scheduling here as well would queue a second full reload.
					n.sharing.keepAliveNext = now.Add(keepAliveInterval)
				} else {
					// The first HTTP lookup can fail before the initial socket
					// connects. Recheck that queue without another full reload.
					n.unreadRetry.reconnected(now)
				}
				if !screenLock.open() {
					n.sharing.activePingNext = now.Add(activePingInterval)
					status := zalo.ActiveStatusBackground
					if windowFocused && !windowHidden && !windowMinimized {
						status = zalo.ActiveStatusFirstForeground
					}
					n.triggerActivePing(now, status)
				}
			} else if !ev.willRetry {
				if ev.code == 3000 {
					n.warnNetError(now, "Tài khoản đang kết nối ở phiên khác")
				} else if ev.err != nil {
					n.classifyNetError(now, ev.err)
				} else {
					n.warnNetError(now, "Kết nối tin nhắn đã ngắt")
				}
			}
			changed = true
		case err := <-n.netErrors:
			n.classifyNetError(now, err)
			changed = true
		case ev := <-n.echoUpdates:
			if ev.isSelf {
				if n.reconcileOutboxEcho(ev.thread, ev.clientID, ev.msgID) {
					changed = true
				}
			} else if ev.thread != "" {
				if n.clearThreadTyping(ev.thread, "") {
					changed = true
				}
			}
		default:
			break drain
		}
	}
	return changed
}
func actionErrorNotice(action string, err error) string {
	if action == "send" {
		return outboxErrorNotice(err)
	}
	switch {
	case errors.Is(err, zalo.ErrSessionExpired) || errors.Is(err, zalo.ErrNotAuthenticated):
		return "Phiên đăng nhập đã hết hạn. Vui lòng đăng nhập lại."
	case errors.Is(err, zalo.ErrGroupChatLocked):
		return "Nhóm đang khóa quyền gửi tin nhắn"
	case errors.Is(err, zalo.ErrBlockedByUser):
		return "Không thể gửi vì bạn đã bị chặn"
	case errors.Is(err, zalo.ErrStrangerLinkForbidden):
		return "Không thể gửi liên kết tới người lạ"
	case errors.Is(err, zalo.ErrRateLimited):
		return "Gửi quá nhanh. Vui lòng thử lại sau."
	}
	switch action {
	case "forward", "upload", "contact", "sticker", "voice", "gif":
		return "Gửi chưa thành công. Vui lòng kiểm tra lại."
	case "mute", "unmute":
		return "Không cập nhật được thông báo"
	case "markRead", "markUnread":
		return "Không thể cập nhật dấu chưa đọc"
	case "delete", "deleteConversation":
		return "Không xóa được tin nhắn"
	case "undo", "multiUndo":
		return "Không thể thu hồi tin nhắn này"
	case "react":
		return "Không cập nhật được cảm xúc"
	default:
		return "Không cập nhật được ghim. Hãy đồng bộ lại hội thoại."
	}
}
func (n *network) handleFinished(res result, hasRow bool, row inbox.Row) {
	op := res.op
	echoedID, alreadyEchoed := n.echoedMsgID(op.id, op.clientID)
	if !alreadyEchoed && op.localID != "" && op.localID != op.clientID {
		echoedID, alreadyEchoed = n.echoedMsgID(op.id, op.localID)
	}
	if !alreadyEchoed && op.clientID != "" {
		if sid := n.reconciledServerID(op.id, op.clientID); sid != "" {
			echoedID, alreadyEchoed = sid, true
		}
	}
	if !alreadyEchoed && op.localID != "" && op.localID != op.clientID {
		if sid := n.reconciledServerID(op.id, op.localID); sid != "" {
			echoedID, alreadyEchoed = sid, true
		}
	}
	if alreadyEchoed && res.err != nil && (op.action == "send" || op.action == "forward") {
		res.err = nil
		res.id = echoedID
	}
	if op.forwardDone != nil && res.err == nil && (res.id == "" || res.id == "0") {
		res.err = errors.New("missing send receipt")
	}
	n.finishPending(res)
	if op.forwardDone != nil {
		select {
		case op.forwardDone <- res.err:
		default:
		}
	}
	if res.err != nil {
		if (op.action == "threadPin" || op.action == "threadUnpin") && apiErrorCode(res.err) == 160 {
			n.refreshConversationPins()
		}
		if op.action == "react" && op.optimisticReact && groups != nil && groups.store != nil {
			if op.reactClientID != 0 {
				groups.store.CancelSelfReactEcho(strconv.FormatInt(op.reactClientID, 10))
			}
			targetID := model.ID(op.m.GlobalMsgID())
			if targetID.IsEmpty() {
				targetID = model.ID(op.m.ID)
			}
			if op.icon == model.ReactClear {
				groups.store.RestoreSelfReactions(op.id, targetID, op.prevSelfReactors)
			} else if em := inbox.ReactionEmoji[op.icon]; em != "" {
				groups.store.DecrementReaction(op.id, targetID, inbox.SelfReactor, em)
			}
			groups.refresh()
		}
		if op.action == "send" && op.forwardDone == nil {
			if hasRow && op.id == row.ID {
				wasEmpty := draft == ""
				text, raw := failedDraft(op, draft, draftMetadata(draft))
				openDraft(text, raw)
				n.storeDraft(op.id, text, raw)
				if wasEmpty && replyTo == nil && op.m.ID != "" {
					mCopy := op.m
					replyTo = &mCopy
				}
			} else {
				text, raw := failedDraft(op, n.drafts[op.id], n.draftMarks[op.id])
				n.storeDraft(op.id, text, raw)
			}
		}
		notice(actionErrorNotice(op.action, res.err))
		return
	}
	switch op.action {
	case "send", "forward", "upload", "contact", "sticker", "voice", "gif":
		if res.id != "" {
			n.recordEcho(op.id, op.clientID, res.id)
			if !alreadyEchoed && groups != nil && groups.store != nil {
				var selfID model.ID
				if n.c != nil {
					selfID = n.c.SelfID()
				}
				msg := model.Message{
					MsgID:       res.id,
					CliMsgID:    op.clientID,
					Content:     op.text,
					MsgType:     model.MsgTypeText,
					Status:      1,
					TimestampMS: time.Now().UnixMilli(),
					UIDFrom:     selfID,
					SenderName:  "Bạn",
					TTL:         op.ttl,
				}
				if op.action == "forward" && op.forwardEcho != nil {
					msg.MsgType, msg.Content = op.forwardEcho.MsgType, op.forwardEcho.Content
					msg.Attachment, msg.RawContent = op.forwardEcho.Attachment, op.forwardEcho.RawContent
					msg.Link = op.forwardEcho.Link
				}
				if op.action == "send" || op.action == "forward" && op.forwardMsgType == 0 {
					msg.Mentions = op.mentions
					if len(op.styles) > 0 || op.urgency != 0 {
						msg.Raw, _ = json.Marshal(map[string]any{"textProperties": inbox.Extra{Styles: op.styles, Urgency: op.urgency}})
					}
				}
				if op.action == "voice" {
					msg.MsgType = model.MsgTypeVoice
				}
				if op.action == "gif" {
					msg.MsgType = model.MsgTypeGIF
					msg.Attachment = &model.Attachment{Href: op.gif.Original, Thumb: op.gif.Thumb}
				}
				if op.action == "sticker" {
					msg.MsgType = model.MsgTypeSticker
					stURL := op.sticker.StickerWebp
					if stURL == "" {
						stURL = op.sticker.StickerURL
					}
					if stURL == "" {
						stURL = op.sticker.StickerSprite
					}
					if stURL == "" {
						stURL = op.sticker.StickerGifURL
					}
					msg.Attachment = &model.Attachment{Href: stURL, Thumb: stURL}
					stPayload := map[string]any{
						"id":     op.sticker.ID,
						"catId":  op.sticker.CateID,
						"cateId": op.sticker.CateID,
						"type":   op.sticker.Type,
					}
					if op.sticker.StickerURL != "" {
						stPayload["stickerUrl"] = op.sticker.StickerURL
					}
					if op.sticker.StickerWebp != "" {
						stPayload["stickerWebpUrl"] = op.sticker.StickerWebp
					}
					if op.sticker.StickerSprite != "" {
						stPayload["stickerSpriteUrl"] = op.sticker.StickerSprite
					}
					if op.sticker.StickerGifURL != "" {
						stPayload["stickerGifUrl"] = op.sticker.StickerGifURL
					}
					if op.sticker.TotalFrames > 0 {
						stPayload["totalFrames"] = op.sticker.TotalFrames
					}
					if op.sticker.Duration > 0 {
						stPayload["duration"] = op.sticker.Duration
					}
					if op.sticker.Ext > 0 {
						stPayload["ext"] = op.sticker.Ext
					}
					if op.sticker.Fkey > 0 {
						stPayload["fkey"] = op.sticker.Fkey
					}
					if op.sticker.EffectID > 0 {
						stPayload["effectId"] = op.sticker.EffectID
					}
					if op.sticker.Checksum != "" {
						stPayload["checksum"] = op.sticker.Checksum
					}
					if op.sticker.Text != "" {
						stPayload["text"] = op.sticker.Text
					}
					if rawSt, err := json.Marshal(stPayload); err == nil {
						msg.RawContent = rawSt
					}
				}
				if op.m.ID != "" {
					q := op.m.QuoteRef()
					msg.Quote = &model.QuoteData{
						Msg:         q.Text,
						GlobalMsgID: q.MsgID,
						CliMsgID:    model.ID(q.CliMsgID),
						CliMsgType:  q.CliMsgType,
						OwnerID:     q.OwnerUID,
						TS:          q.Timestamp,
						Attach:      q.AttachJSON,
						FromD:       op.m.Sender,
					}
				}
				if op.action == "contact" {
					msg.MsgType = model.MsgTypeContact
				}
				if op.file != nil {
					msg.MsgType = model.MsgTypeFile
					if op.file.video {
						msg.MsgType = model.MsgTypeVideo
					} else if op.file.photo {
						msg.MsgType = model.MsgTypePhoto
						if op.file.quickPhotoURL != "" {
							msg.Attachment = op.file.quickPhotoEcho()
						}
					}
				}
				groups.store.Echo(event.GroupMessage{GroupID: op.id, IsSelf: true, Message: msg})
			}
		} else if hasRow && op.id == row.ID && !row.Direct {
			n.schedule(row.ID)
		}
		if op.action == "contact" {
			notice("Đã gửi danh thiếp")
		}
		if op.action == "forward" && op.forwardDone == nil {
			if op.direct && isCloudOfMeThread(n.c, op.id) {
				notice("Đã lưu vào Cloud của tôi")
			} else {
				notice("Đã chia sẻ tin nhắn")
			}
		}
		if op.action == "upload" {
			notice("Đã gửi tệp")
		}
	case "mute", "unmute":
		n.finishMute(op)
	case "markRead", "markUnread":
		n.markGeneration++
		if groups != nil && groups.store != nil {
			groups.store.ConfirmMark(op.id, op.action == "markUnread", op.received)
		}
	case "threadPin", "threadUnpin":
		pin := op.action == "threadPin"
		if groups != nil && groups.store != nil {
			groups.store.Pin(op.id, pin)
		}
		if n.pins == nil {
			n.pins = map[model.ID]bool{}
		}
		n.pins[op.id] = pin
		n.saver.dirty = true
		if pin {
			notice("Đã ghim hội thoại")
		} else {
			notice("Đã bỏ ghim hội thoại")
		}
	case "delete":
		if groups != nil && groups.store != nil {
			groups.store.DeleteForMe(op.id, model.ID(op.m.ID))
			groups.refresh()
		}
	case "undo":
		if groups != nil && groups.store != nil {
			groups.store.Recall(op.id, model.ID(op.m.ID))
		}
	case "multiUndo":
		if groups != nil && groups.store != nil {
			for _, bm := range op.batch {
				if bm.ID != "" {
					groups.store.Recall(op.id, model.ID(bm.ID))
				}
			}
		}
	case "deleteConversation":
		if hasRow && op.id == row.ID {
			n.schedule(row.ID)
		}
		notice("Đã xóa lịch sử trò chuyện")
	case "react":
		// Optimistic reactions are already applied on click; never double-count on HTTP 200.
		if !op.optimisticReact && groups != nil && groups.store != nil {
			targetID := model.ID(op.m.GlobalMsgID())
			if targetID.IsEmpty() {
				targetID = model.ID(op.m.ID)
			}
			groups.store.React(op.id, targetID, inbox.ReactionEmoji[op.icon])
		}
	case "keepalive", "typing", "status":
	default:
		if op.action == "pin" || op.action == "unpin" {
			refreshPopoutPins(n, op.id)
		}
		if hasRow && op.id == row.ID {
			n.schedule(row.ID)
			notice("Đã cập nhật tin ghim")
		}
	}
}
func (n *network) tick() bool {
	now := time.Now()
	n.saveDirectory(now)
	changed := n.pollHidden(now)
	if !n.reloadBannerUntil.IsZero() && !now.Before(n.reloadBannerUntil) {
		n.reloadBannerUntil = time.Time{}
		changed = true
	}
	if n.friendCards.poll(now) {
		changed = true
	}
	if n.pollSenderProfiles(now) {
		changed = true
	}
	if n.drainGroupPolicies() {
		changed = true
	}
	if n.activityTick(now) {
		changed = true
	}
	if n.tickBackground() {
		changed = true
	}
	if n.pollTabMarks() {
		changed = true
	}
	if n.pollFolders() {
		changed = true
	}
	if n.pollLabels() {
		changed = true
	}
	if n.pollReply() {
		changed = true
	}
	if n.autosave(now) {
		changed = true
	}
	if groups != nil && groups.store != nil && groups.store.ExpirePreviews(now.UnixMilli()) {
		changed = true
	}
	if groups != nil && n.expiryDue <= now.UnixMilli() {
		nowMS := now.UnixMilli()
		n.expiryDue = nowMS + 500
		pages := [3][]inbox.Message{groups.page, groups.history, groups.board}
		for _, page := range pages {
			for j := range page {
				if page[j].Expires != 0 && page[j].Expire(nowMS) {
					changed = true
				}
			}
		}
		if replyTo != nil && !validReply() {
			replyTo = nil
			changed = true
		}
	}
	if n.drainEvents(now) {
		changed = true
	}
	if n.presentLoginTransfer(now) {
		changed = true
	}
	if refreshPhoneTransferUI(n) {
		changed = true
	}
	if n.tickKeepAlive(now) {
		changed = true
	}
	if n.tickPresence(now) {
		changed = true
	}
	if n.tickMutes() {
		changed = true
	}
	select {
	case snapshot := <-n.markResults:
		n.markResults = nil
		if snapshot.ids != nil && snapshot.generation == n.markGeneration && groups != nil && groups.store != nil {
			groups.store.ReplaceMarks(snapshot.ids)
			changed = true
		}
	default:
	}
	select {
	case ok := <-n.reloaded:
		n.preloading = false
		n.tabs.needPull = true
		changed = true
		if p := n.reloadProgress.Load(); p != nil {
			n.reloadBannerUntil = now.Add(10 * time.Second)
			if !ok && (!p.seenPending || p.failed > 0 || p.pending > 0) {
				notice(p.stage + " · Nhấn F5 để thử lại")
			}
		} else if !ok {
			notice("Chưa tải được tin mới nhất")
		}
	default:
	}
	hasRow := groups != nil && selected >= 0 && selected < len(groups.rows)
	var row inbox.Row
	if hasRow {
		row = groups.rows[selected]
	}

	needGlobal := n.globalRefresh.Swap(false)
	needReschedule := false
	if n.reconnectSync.Swap(false) {
		n.unreadRetry.reconnected(now)
		n.sendTabMarks()
		refreshPopoutPins(n, "")
		n.refreshConversationPins()
		n.recentChecked.Clear()
		n.lastPreload = time.Time{}
		needGlobal = true
		n.refreshHidden()
	} else if due := n.pinListDeadline(); !due.IsZero() && !now.Before(due) {
		n.queuePinList(false, now)
	}
drainUpdates:
	for range 64 {
		select {
		case id := <-n.updates:
			if id == "" {
				needGlobal = true
			} else if hasRow && id.StripGroupPrefix() == row.ID.String() {
				needReschedule = true
			}
		default:
			break drainUpdates
		}
	}
	// Consume reconnects and queued F5 requests together. Starting the
	// queued pass first would immediately queue an identical second pass.
	if needGlobal || n.preloadAgain && !n.preloading && now.Sub(n.lastPreload) >= 3*time.Second {
		n.refreshPreviews()
		if needGlobal && hasRow {
			needReschedule = true
		}
		changed = true
	}
	if n.tickUnreadRetry(now) {
		changed = true
	}
	if n.updateReloadSheet() {
		changed = true
	}

drainFinished:
	for range 16 {
		select {
		case res := <-n.finished:
			n.handleFinished(res, hasRow, row)
			changed = true
		default:
			break drainFinished
		}
	}

	if !hasRow {
		return changed
	}
	if n.pollSearch(row.ID) {
		changed = true
	}
	if n.archive != nil && n.archive.failed.Load() && !n.cacheWarned {
		n.cacheWarned = true
		notice("Một số tin nhắn chưa được lưu trên máy")
		changed = true
	}
	if row.ID != n.current {
		n.schedule(row.ID)
		needReschedule = false
	}
	if needReschedule {
		if groups.syncing {
			n.refreshAgain = true
		} else {
			n.schedule(row.ID)
		}
		changed = true
	}
	if !n.due.IsZero() && !time.Now().Before(n.due) {
		n.fetch()
	}
drainReady:
	for range 8 {
		select {
		case r := <-n.ready:
			if r.id != row.ID || r.seq != n.sequence {
				continue
			}
			if r.cacheError && !n.cacheWarned {
				notice("Không đọc được lịch sử trên máy")
				n.cacheWarned = true
			}
			if r.cached {
				if groups.atLatest() {
					groups.history = mergeLatestArchive(n.archive, r.history, groups.history)
					groups.read(-1)
				}
				changed = true
				continue
			}
			groups.syncing = false
			if r.older {
				edge := n.before
				n.before = inbox.Message{}
				n.newer = false
				groups.extendPage(r, edge, n.archive != nil)
			} else {
				if r.historyOK || len(r.history) > 0 {
					if groups.atLatest() {
						groups.history = r.history
						groups.noOlder = false
					} else {
						groups.history = mergeHistory(r.history, groups.history)
						if len(groups.history) > 256 {
							groups.history = groups.history[:256]
						}
					}
				}
				if r.pinsOK {
					applyTimelinePins(n, r.id, r.board, r.version)
				}
				if groups.atLatest() {
					groups.read(-1)
				}
				if r.reachedOldest {
					groups.noOlder = true
				}
				if !r.historyOK && !row.Direct {
					notice("Chưa tải được lịch sử của nhóm này")
				}
			}
			if n.refreshAgain {
				n.schedule(row.ID)
			}
			changed = true
		default:
			break drainReady
		}
	}
	return changed
}
func (n *network) submit(op operation) bool {
	if op.action == "delete" || op.action == "deleteConversation" {
		op.encrypted = op.encrypted || n.isE2EE(op.id)
	}
	if op.action == "forward" && !n.forwardDestinationsAllowed(op) {
		notice("Có hội thoại không còn nhận được tin chuyển tiếp")
		return false
	}
	if !chatAccess(op.id) {
		notice("Mở khóa hội thoại trước khi thao tác")
		return false
	}
	// The per-message "delete" worker always sends OnlyMe=1. The user can
	// still remove their own copy of an archived message after departure.
	if !op.direct && op.action != "delete" && n.left(op.id) {
		notice("Bạn đã rời nhóm này")
		return false
	}
	switch op.action {
	case "send", "forward", "upload", "contact", "sticker", "voice", "gif":
		// Forwarding checks each destination separately. Its source group
		// may itself be read-only.
		if !op.direct && op.action != "forward" {
			p := policyForThread(op.id)
			if p.KnownGroup && p.Setting.LockSendMsg != 0 && !isAdminRole(p.Role) {
				notice("Chỉ trưởng/phó nhóm được gửi tin nhắn")
				return false
			}
		}
		if n.isE2EE(op.id) {
			notice("Hội thoại mã hóa đầu cuối chưa hỗ trợ gửi bản rõ")
			return false
		}
	}
	if op.action == "send" || op.action == "forward" && len(op.forwardTargets) <= 1 {
		if op.localID == "" {
			for _, p := range n.outbox {
				if p.failed && p.op.id == op.id && p.op.action == op.action && p.op.forwardMsgInfo == op.forwardMsgInfo && p.op.forwardMsgType == op.forwardMsgType && p.op.text == op.text && p.op.m.ID == op.m.ID && p.op.urgency == op.urgency && slices.Equal(p.op.styles, op.styles) && slices.Equal(p.op.mentions, op.mentions) {
					op.localID, op.clientID = p.op.localID, p.op.clientID
					break
				}
			}
		}
		if op.localID == "" {
			n.outboxClock = max(n.outboxClock+1, time.Now().UnixMilli())
			op.localID = strconv.FormatInt(n.outboxClock, 10)
			if op.clientID == "" {
				op.clientID = op.localID
			}
		} else if op.clientID == "" {
			op.clientID = op.localID
		}
	}
	select {
	case n.requests <- op:
		op.forwardDone = nil
		n.trackPending(op)
		switch op.action {
		case "send", "forward", "upload", "contact", "sticker", "voice", "gif":
			n.onPresenceSendMessage(time.Now())
		}
		return true
	default:
		notice("Đang xử lý thao tác trước")
		return false
	}
}
func resolveDirectPeer(c *zalo.Client, id model.ID) model.ID {
	to := model.ID(strings.TrimPrefix(id.String(), "u"))
	if c != nil && (to == "0" || (c.SelfID() != "" && to == c.SelfID())) {
		if send2Me := c.SendToMeID(); !send2Me.IsEmpty() {
			return send2Me
		}
	}
	return to
}
func (n *network) queryMessageStatus(ctx context.Context, id model.ID, direct bool, msgID model.ID, cliMsgID string) (*model.MsgStatus, error) {
	if n == nil || n.c == nil {
		return nil, zalo.ErrNotAuthenticated
	}
	if direct {
		return n.c.Message.GetStatus(ctx, resolveDirectPeer(n.c, id), msgID, cliMsgID)
	}
	return n.c.Group.GetStatus(ctx, id, msgID, cliMsgID)
}
func perform(ctx context.Context, c *zalo.Client, op *operation) (model.ID, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if c == nil {
		return "", zalo.ErrNotAuthenticated
	}
	m := op.m
	switch op.action {
	case "keepalive":
		return "", keepAliveOnce(ctx, c)
	case "typing":
		if op.direct {
			to := resolveDirectPeer(c, op.id)
			if send2Me := c.SendToMeID(); !send2Me.IsEmpty() && to == send2Me {
				return "", nil
			}
			return "", c.Message.Typing(ctx, to)
		}
		return "", c.Group.Typing(ctx, op.id)
	case "status":
		var st *model.MsgStatus
		var err error
		if op.direct {
			st, err = c.Message.GetStatus(ctx, resolveDirectPeer(c, op.id), model.ID(m.ID), m.ClientID)
		} else {
			st, err = c.Group.GetStatus(ctx, op.id, model.ID(m.ID), m.ClientID)
		}
		if err != nil {
			return "", err
		}
		if st != nil {
			return st.MsgID, nil
		}
		return "", nil
	case "gif":
		return sendGIF(ctx, c, op)
	case "mute", "unmute":
		return "", changeMute(ctx, c, op)
	case "markRead", "markUnread":
		target := zalo.UnreadMarkTarget{TargetID: op.id, IsGroup: !op.direct}
		if op.direct {
			target.TargetID = resolveDirectPeer(c, op.id)
		}
		var err error
		if op.action == "markUnread" {
			_, err = c.Conv.AddUnreadMark(ctx, []zalo.UnreadMarkTarget{target})
		} else {
			_, err = c.Conv.RemoveUnreadMark(ctx, []zalo.UnreadMarkTarget{target})
		}
		return "", err
	case "delete":
		if m.ID == "" || m.ClientID == "" {
			return "", errors.New("invalid message")
		}
		var err error
		if op.direct {
			_, err = c.Message.Delete(ctx, zalo.DeleteMsgReq{Encrypted: op.encrypted, ToUID: resolveDirectPeer(c, op.id), MsgID: model.ID(m.ID), CliMsgID: m.ClientID, OwnerID: model.ID(m.UID), OnlyMe: 1})
		} else {
			_, err = c.Group.DeleteMsg(ctx, zalo.GroupDeleteMsgReq{Encrypted: op.encrypted, GroupID: op.id, MsgID: model.ID(m.ID), CliMsgID: m.ClientID, OwnerID: model.ID(m.UID), OnlyMe: 1})
		}
		return "", err
	case "deleteConversation":
		last, ok := conversationWatermark(m)
		if !ok {
			return "", errors.New("missing last message author or IDs")
		}
		return "", deleteConversationRemote(ctx, c, op.id, op.direct, op.encrypted, last)
	case "multiUndo":
		if len(op.batch) == 0 {
			return "", errors.New("empty multi-undo batch")
		}
		msgs := make([]map[string]any, 0, len(op.batch))
		for _, item := range op.batch {
			if item.ID == "" || item.ClientID == "" || item.Recalled || !item.Self {
				return "", errors.New("invalid message action")
			}
			msgs = append(msgs, map[string]any{"msgId": item.ID, "cliMsgIdUndo": item.ClientID})
		}
		var err error
		if op.direct {
			_, err = c.Message.MultiUndo(ctx, zalo.MultiUndoReq{ToUID: resolveDirectPeer(c, op.id), Msgs: msgs})
		} else {
			_, err = c.Group.MultiUndo(ctx, zalo.GroupMultiUndoReq{GroupID: op.id, Msgs: msgs})
		}
		return "", err
	case "react", "undo":
		if m.ClientID == "" || m.ID == "" || m.Recalled || op.action == "undo" && !m.Self {
			return "", errors.New("invalid message action")
		}
		peer := resolveDirectPeer(c, op.id)
		var err error
		if op.action == "react" {
			rType := 0
			if op.icon == model.ReactClear {
				rType = -1
			}
			targetID := model.ID(m.GlobalMsgID())
			if targetID.IsEmpty() {
				targetID = model.ID(m.ID)
			}
			msgType := m.Card().Type.ReactionMsgType()
			if op.direct {
				_, err = c.Message.React(ctx, zalo.ReactReq{ToUID: peer, MsgID: targetID, CliMsgID: m.ClientID, MsgType: msgType, Icon: op.icon, RType: rType, ClientID: op.reactClientID})
			} else {
				_, err = c.Group.React(ctx, zalo.GroupReactReq{GroupID: op.id, MsgID: targetID, CliMsgID: m.ClientID, MsgType: msgType, Icon: op.icon, RType: rType, ClientID: op.reactClientID})
			}
		} else if op.direct {
			_, err = c.Message.Undo(ctx, zalo.UndoReq{ToUID: peer, MsgID: model.ID(m.ID), CliMsgID: m.ClientID})
		} else {
			_, err = c.Group.Undo(ctx, zalo.GroupUndoReq{GroupID: op.id, MsgID: model.ID(m.ID), CliMsgID: m.ClientID})
		}
		return "", err
	case "voice":
		return sendNote(ctx, c, op)
	case "sticker":
		return sendSticker(ctx, c, op)
	case "contact":
		var sent *model.SendResult
		var err error
		if op.direct {
			sent, err = c.Message.SendContact(ctx, zalo.SendContactReq{ToUID: resolveDirectPeer(c, op.id), ContactUID: op.contact, TTL: op.ttl, ClientID: op.clientID})
		} else {
			sent, err = c.Group.SendContact(ctx, zalo.GroupContactReq{GroupID: op.id, ContactUID: op.contact, TTL: op.ttl, ClientID: op.clientID})
		}
		if err != nil {
			return "", err
		}
		if sent == nil || sent.MsgID == "" || sent.MsgID == "0" {
			return "", errors.New("missing contact receipt")
		}
		op.clientID = sent.ClientID
		return sent.MsgID, nil
	case "upload":
		return sendAttachment(ctx, c, op)
	case "threadPin", "threadUnpin":
		id := op.id
		if !op.direct {
			id = id.WithGroupPrefix()
		}
		action := int64(1)
		if op.action == "threadUnpin" {
			action = 2
		}
		_, err := c.Conv.UpdatePinnedInTab(ctx, []string{id.String()}, action, op.pinTab)
		return "", err
	case "pin":
		_, err := pinBoardMessage(ctx, c, inbox.Row{ID: op.id, Direct: op.direct}, m, op.version)
		return "", err
	case "unpin":
		if op.direct {
			_, err := c.Board.UnpinDirectMessageTopic(ctx, resolveDirectPeer(c, op.id), model.ID(m.TopicID), op.version)
			return "", err
		}
		_, err := c.Board.UnpinMessageTopic(ctx, op.id, model.ID(m.TopicID), op.version)
		return "", err
	case "send", "forward":
		if op.action == "forward" && (op.forwardMsgType != 0 || op.forwardMsgInfo != "" || len(op.forwardTargets) > 0) {
			return performTypedForward(ctx, c, op)
		}
		var result *model.SendResult
		var err error
		q := m.QuoteRef()
		if op.direct {
			to := resolveDirectPeer(c, op.id)
			if m.ID != "" {
				result, err = c.Message.Quote(ctx, zalo.SendQuoteReq{ToUID: to, Text: op.text, Quote: q, TTL: op.ttl, ClientID: op.clientID})
			} else {
				result, err = c.Message.SendText(ctx, zalo.SendTextReq{ToUID: to, Text: op.text, Styles: op.styles, Urgency: op.urgency, TTL: op.ttl, ClientID: op.clientID})
			}
		} else if m.ID != "" {
			result, err = c.Group.Quote(ctx, zalo.GroupQuoteReq{GroupID: op.id, Text: op.text, Quote: q, Mentions: op.mentions, TTL: op.ttl, ClientID: op.clientID})
		} else if len(op.mentions) > 0 {
			result, err = c.Group.Mention(ctx, zalo.GroupMentionReq{GroupID: op.id, Text: op.text, Mentions: op.mentions, Styles: op.styles, Urgency: op.urgency, TTL: op.ttl, ClientID: op.clientID})
		} else {
			result, err = c.Group.SendText(ctx, zalo.GroupTextReq{GroupID: op.id, Text: op.text, Styles: op.styles, Urgency: op.urgency, TTL: op.ttl, ClientID: op.clientID})
		}
		if err != nil {
			return "", err
		}
		if result != nil && !result.MsgID.IsEmpty() && result.MsgID != "0" {
			op.clientID = result.ClientID
			return result.MsgID, nil
		}
		return "", errors.New("missing send receipt")
	}
	return "", errors.New("unsupported action")
}
