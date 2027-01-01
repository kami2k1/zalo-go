package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
)

const (
	labelMinNameLen          = 1
	labelMaxNameLen          = 30   // Zalo PC UCdJ: chat_label.label_name.max_length
	labelMaxCount            = 15   // Zalo PC UCdJ: chat_label.max_labels
	labelMaxConversations    = 5000 // Zalo PC UCdJ: chat_label.max_chat_capacity_for_label
	labelVersionConflictCode = 230  // Zalo PC l+Gc._syncLabelLegacy: 230 === e.error_code
)

type labelLoadStatus int

const (
	labelStatusNotLoaded labelLoadStatus = iota
	labelStatusLoading
	labelStatusLoaded
	labelStatusEmpty
	labelStatusError
)

func (s labelLoadStatus) String() string {
	switch s {
	case labelStatusNotLoaded:
		return "not-loaded"
	case labelStatusLoading:
		return "loading"
	case labelStatusLoaded:
		return "loaded"
	case labelStatusEmpty:
		return "empty"
	case labelStatusError:
		return "error"
	default:
		return "unknown"
	}
}

type labelColorSpec struct {
	Name  string
	Hex   string
	Color uint32
}

// Exact Zalo PC tag color palette from upstream pc-dist (UCdJ chat_label.color_palette.preset).
var zaloLabelPalette = []labelColorSpec{
	{Name: "Đỏ", Hex: "#D91B1B", Color: 0xd91b1b},
	{Name: "Hồng", Hex: "#F31BC8", Color: 0xf31bc8},
	{Name: "Cam", Hex: "#FF6905", Color: 0xff6905},
	{Name: "Vàng", Hex: "#FAC000", Color: 0xfac000},
	{Name: "Xanh lá", Hex: "#4BC377", Color: 0x4bc377},
	{Name: "Xanh ngọc", Hex: "#2AC5BB", Color: 0x2ac5bb},
	{Name: "Xanh dương", Hex: "#0068FF", Color: 0x0068ff},
	{Name: "Tím", Hex: "#6F3FCF", Color: 0x6f3fcf},
}

// Legacy Zalo label hex remapping matching upstream pc-dist z0WU._verifyColor.
var legacyLabelColors = map[string]string{
	"#f07d88": "#D91B1B", "#f42d44": "#D91B1B", "#f16777": "#D91B1B", "#f12c43": "#D91B1B", "#db342e": "#D91B1B", "#f07f88": "#D91B1B",
	"#ff6179": "#DA62AC", "#f1939d": "#DA62AC", "#ea87ff": "#DA62AC", "#f16b7a": "#DA62AC",
	"#aa7939": "#FF6905", "#aaa039": "#FF6905", "#ff8c04": "#FF6905", "#fba94a": "#FF6905", "#ff8b03": "#FF6905", "#f5832f": "#FF6905", "#ff8c00": "#FF6905",
	"#fff103": "#FAC000", "#f0b004": "#FAC000", "#edc549": "#FAC000", "#b1a805": "#FAC000", "#ffd000": "#FAC000", "#f5d471": "#FAC000",
	"#5fbd7d": "#4BC377", "#00b772": "#4BC377", "#6ed4ad": "#4BC377", "#36c890": "#4BC377", "#1fc579": "#4BC377", "#15a85f": "#4BC377", "#7a9f35": "#4BC377",
	"#077ed6": "#0068FF", "#4ba0dd": "#0068FF", "#0068ff": "#0068FF", "#047ed5": "#0068FF",
	"#00b3da": "#2AC5BB", "#76d2e8": "#2AC5BB", "#40c6e2": "#2AC5BB", "#41c5e5": "#2AC5BB", "#00bac0": "#2AC5BB", "#226666": "#2AC5BB",
	"#343477": "#6F3FCF", "#7662d5": "#6F3FCF", "#d3cfea": "#6F3FCF", "#7563d0": "#6F3FCF", "#7562d8": "#6F3FCF", "#a894e2": "#6F3FCF",
}

// Default Zalo PC localized label textKeys from lang-vi.
var knownLabelTextKeys = map[string]string{
	"STR_LABEL_CUST":     "Khách hàng",
	"STR_LABEL_FAMILY":   "Gia đình",
	"STR_LABEL_WORK":     "Công việc",
	"STR_LABEL_FRIEND":   "Bạn bè",
	"STR_LABEL_TODO":     "Trả lời sau",
	"STR_LABEL_COWORKER": "Đồng nghiệp",
}

type accountLabelSnapshot struct {
	labels         []model.Label
	version        int
	hasVersion     bool
	lastUpdateTime int64
}

type accountLabelResult struct {
	generation     uint64
	labels         []model.Label
	version        int
	hasVersion     bool
	lastUpdateTime int64
	force          bool
	err            error
}

type accountLabelState struct {
	generation     uint64
	ready          <-chan accountLabelResult
	loaded         bool
	cached         bool
	err            error
	again          bool
	status         labelLoadStatus
	version        int
	hasVersion     bool
	lastUpdateTime int64
}

type decodedLabelEntry struct {
	label            model.Label
	hasConversations bool
	hasOffset        bool
}

type accountLabelMutationReply struct {
	entries        []decodedLabelEntry
	hasLabels      bool
	version        int
	hasVersion     bool
	oldVersion     int
	hasOldVersion  bool
	lastUpdateTime int64
}

func (s *accountLabelState) state() labelLoadStatus {
	if s == nil {
		return labelStatusNotLoaded
	}
	if s.ready != nil && !s.loaded {
		return labelStatusLoading
	}
	if s.err != nil {
		return labelStatusError
	}
	if !s.loaded {
		return labelStatusNotLoaded
	}
	if groups != nil && len(groups.accountLabels()) == 0 {
		return labelStatusEmpty
	}
	return labelStatusLoaded
}

func (s *accountLabelState) hydrateFromOrganizer(o *organizer) {
	if s == nil || o == nil {
		return
	}
	if o.AccountLabelsKnown || len(o.AccountLabels) > 0 {
		s.cached = true
	}
	if !s.hasVersion && o.AccountLabelVersion > 0 {
		s.version = o.AccountLabelVersion
		s.hasVersion = true
	}
	if s.lastUpdateTime == 0 && o.AccountLabelUpdatedAt > 0 {
		s.lastUpdateTime = o.AccountLabelUpdatedAt
	}
}

func verifyLabelColor(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "#") && len(s) == 6 {
		s = "#" + s
	}
	lower := strings.ToLower(s)
	if mapped, ok := legacyLabelColors[lower]; ok {
		return mapped
	}
	hex := strings.TrimPrefix(s, "#")
	if len(hex) != 6 {
		return ""
	}
	if _, err := strconv.ParseUint(hex, 16, 32); err != nil {
		return ""
	}
	return "#" + strings.ToUpper(hex)
}

func parseLabelColor(raw string) uint32 {
	hex := strings.TrimPrefix(verifyLabelColor(raw), "#")
	if len(hex) == 6 {
		if n, err := strconv.ParseUint(hex, 16, 32); err == nil {
			return uint32(n)
		}
	}
	return theme.accent
}

func labelColorName(hex string) string {
	norm := verifyLabelColor(hex)
	if norm == "" {
		return "Mặc định"
	}
	for _, spec := range zaloLabelPalette {
		if strings.EqualFold(spec.Hex, norm) {
			return spec.Name
		}
	}
	if strings.EqualFold(norm, "#DA62AC") {
		return "Hồng"
	}
	return norm
}

func resolveLabelText(l model.Label) string {
	text := strings.TrimSpace(l.Text)
	if l.TextKey != "" {
		if localized, ok := knownLabelTextKeys[l.TextKey]; ok && (text == "" || text == l.TextKey) {
			return localized
		}
	}
	return text
}

func validateLabelName(raw string, existing []model.Label, selfID int) (string, error) {
	name := strings.TrimSpace(raw)
	n := len([]rune(name))
	if n < labelMinNameLen {
		return "", errors.New("Chưa nhập tên phân loại hội thoại")
	}
	if n > labelMaxNameLen {
		return "", fmt.Errorf("Tên thẻ phân loại tối đa %d ký tự", labelMaxNameLen)
	}
	for _, l := range existing {
		if selfID > 0 && l.ID == selfID {
			continue
		}
		if strings.EqualFold(resolveLabelText(l), name) {
			return "", errors.New("Phân loại đã tồn tại")
		}
	}
	return name, nil
}

func cloneConversations(convs []string) []string {
	if len(convs) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(convs))
	seen := make(map[string]bool, len(convs))
	for _, c := range convs {
		c = strings.TrimSpace(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	return out
}

func cloneAccountLabels(labels []model.Label) []model.Label {
	out := make([]model.Label, len(labels))
	for i, l := range labels {
		l.Conversations = cloneConversations(l.Conversations)
		out[i] = l
	}
	return out
}

func normalizeAccountLabels(labels []model.Label) []model.Label {
	type indexed struct {
		label model.Label
		index int
	}
	valid := make([]indexed, 0, len(labels))
	for i, l := range labels {
		if l.ID <= 0 {
			continue
		}
		l.Text = resolveLabelText(l)
		if l.Text == "" {
			continue
		}
		if norm := verifyLabelColor(l.Color); norm != "" {
			l.Color = norm
		} else {
			l.Color = zaloLabelPalette[0].Hex
		}
		l.Conversations = cloneConversations(l.Conversations)
		valid = append(valid, indexed{label: l, index: i})
	}
	slices.SortStableFunc(valid, func(a, b indexed) int {
		if a.label.Offset != b.label.Offset {
			if a.label.Offset < b.label.Offset {
				return -1
			}
			return 1
		}
		if a.index < b.index {
			return -1
		}
		if a.index > b.index {
			return 1
		}
		return 0
	})
	out := make([]model.Label, len(valid))
	for i, item := range valid {
		out[i] = item.label
	}
	return out
}

func parseOptionalInt(m object, keys ...string) (int, bool) {
	v, ok := parseOptionalInt64(m, keys...)
	if !ok {
		return 0, false
	}
	return int(v), true
}

func parseOptionalInt64(m object, keys ...string) (int64, bool) {
	for _, k := range keys {
		raw := bytes.TrimSpace(m[k])
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			continue
		}
		var n int64
		if json.Unmarshal(raw, &n) == nil && n >= 0 {
			return n, true
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil && n >= 0 {
				return n, true
			}
		}
	}
	return 0, false
}

func parseLabelItem(raw json.RawMessage) (decodedLabelEntry, error) {
	var obj object
	if err := json.Unmarshal(raw, &obj); err != nil {
		return decodedLabelEntry{}, err
	}
	var l model.Label
	if err := json.Unmarshal(raw, &l); err != nil {
		return decodedLabelEntry{}, err
	}
	_, hasConvs := obj["conversations"]
	if hasConvs && bytes.Equal(bytes.TrimSpace(obj["conversations"]), []byte("null")) {
		hasConvs = false
	}
	_, hasOffset := obj["offset"]
	if hasOffset && bytes.Equal(bytes.TrimSpace(obj["offset"]), []byte("null")) {
		hasOffset = false
	}
	return decodedLabelEntry{
		label:            l,
		hasConversations: hasConvs,
		hasOffset:        hasOffset,
	}, nil
}

func parseLabelEntries(raw json.RawMessage, allowSingle bool) ([]decodedLabelEntry, error) {
	data := bytes.TrimSpace(decodeObject(raw))
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return nil, errors.New("missing label snapshot")
	}
	switch data[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		out := make([]decodedLabelEntry, 0, len(items))
		for _, item := range items {
			entry, err := parseLabelItem(item)
			if err != nil {
				return nil, err
			}
			out = append(out, entry)
		}
		return out, nil
	case '{':
		var obj object
		if err := json.Unmarshal(data, &obj); err != nil {
			return nil, err
		}
		if allowSingle {
			if id, ok := parseOptionalInt(obj, "id"); ok && id > 0 {
				entry, err := parseLabelItem(data)
				if err != nil {
					return nil, err
				}
				return []decodedLabelEntry{entry}, nil
			}
		}
		if len(obj) == 0 {
			return []decodedLabelEntry{}, nil
		}
		keys := make([]string, 0, len(obj))
		for k := range obj {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]decodedLabelEntry, 0, len(keys))
		for _, k := range keys {
			entry, err := parseLabelItem(obj[k])
			if err != nil {
				return nil, err
			}
			out = append(out, entry)
		}
		return out, nil
	default:
		return nil, errors.New("invalid label snapshot format")
	}
}

func decodeLabelSnapshot(raw json.RawMessage) (accountLabelSnapshot, error) {
	data := bytes.TrimSpace(decodeObject(raw))
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return accountLabelSnapshot{}, errors.New("missing label snapshot")
	}
	snap := accountLabelSnapshot{}
	var payload json.RawMessage
	switch data[0] {
	case '[':
		payload = data
	case '{':
		var body object
		if err := json.Unmarshal(data, &body); err != nil {
			return accountLabelSnapshot{}, err
		}
		snap.version, snap.hasVersion = parseOptionalInt(body, "version")
		snap.lastUpdateTime, _ = parseOptionalInt64(body, "lastUpdateTime")
		for _, k := range []string{"labelData", "labels", "items", "list"} {
			if v := bytes.TrimSpace(body[k]); len(v) > 0 && !bytes.Equal(v, []byte("null")) {
				payload = v
				break
			}
		}
		if len(payload) == 0 {
			return accountLabelSnapshot{}, errors.New("missing label snapshot")
		}
	default:
		return accountLabelSnapshot{}, errors.New("invalid label snapshot")
	}
	entries, err := parseLabelEntries(payload, false)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	labels := make([]model.Label, len(entries))
	for i, e := range entries {
		labels[i] = e.label
	}
	snap.labels = normalizeAccountLabels(labels)
	return snap, nil
}

func decodeLabelMutationReply(raw json.RawMessage) (accountLabelMutationReply, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return accountLabelMutationReply{}, nil
	}
	data := bytes.TrimSpace(decodeObject(trimmed))
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		return accountLabelMutationReply{}, errors.New("invalid label response")
	}
	var reply accountLabelMutationReply
	switch data[0] {
	case '[':
		entries, err := parseLabelEntries(data, false)
		if err != nil {
			return accountLabelMutationReply{}, err
		}
		reply.entries = entries
		reply.hasLabels = true
		return reply, nil
	case '{':
		var body object
		if err := json.Unmarshal(data, &body); err != nil {
			return accountLabelMutationReply{}, err
		}
		reply.version, reply.hasVersion = parseOptionalInt(body, "version")
		reply.oldVersion, reply.hasOldVersion = parseOptionalInt(body, "oldVersion")
		reply.lastUpdateTime, _ = parseOptionalInt64(body, "lastUpdateTime")
		for _, k := range []string{"labelData", "labels", "items", "list"} {
			if v := bytes.TrimSpace(body[k]); len(v) > 0 && !bytes.Equal(v, []byte("null")) {
				entries, err := parseLabelEntries(v, true)
				if err != nil {
					return accountLabelMutationReply{}, err
				}
				reply.entries = entries
				reply.hasLabels = true
				break
			}
		}
		if !reply.hasLabels {
			if id, ok := parseOptionalInt(body, "id"); ok && id > 0 {
				entry, err := parseLabelItem(data)
				if err != nil {
					return accountLabelMutationReply{}, err
				}
				reply.entries = []decodedLabelEntry{entry}
				reply.hasLabels = true
			}
		}
		return reply, nil
	default:
		return accountLabelMutationReply{}, errors.New("invalid label response")
	}
}

func labelKey(l model.Label) string { return fmt.Sprintf("label:%d", l.ID) }

func parseLabelFilterID(key string) (int, bool) {
	if !strings.HasPrefix(key, "label:") {
		return 0, false
	}
	id, err := strconv.Atoi(strings.TrimPrefix(key, "label:"))
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func labelConversation(id model.ID) string {
	s := strings.TrimSpace(string(id))
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "u") {
		return strings.TrimPrefix(s, "u")
	}
	return id.WithGroupPrefix().String()
}

func (g *groupView) accountLabels() []model.Label {
	if g == nil {
		return nil
	}
	if g == groups && g.personal == nil && online != nil && online.archive != nil {
		_ = personal()
	}
	if g.personal == nil {
		return nil
	}
	return g.personal.AccountLabels
}

func (g *groupView) accountLabelByID(id int) (model.Label, bool) {
	if id <= 0 {
		return model.Label{}, false
	}
	for _, l := range g.accountLabels() {
		if l.ID == id {
			return l, true
		}
	}
	return model.Label{}, false
}

func (g *groupView) accountLabelByKey(key string) (model.Label, bool) {
	id, ok := parseLabelFilterID(key)
	if !ok {
		return model.Label{}, false
	}
	return g.accountLabelByID(id)
}

func (g *groupView) accountLabelsFor(id model.ID) []model.Label {
	conv := labelConversation(id)
	if conv == "" {
		return nil
	}
	var out []model.Label
	for _, l := range g.accountLabels() {
		if slices.Contains(l.Conversations, conv) {
			out = append(out, l)
		}
	}
	return out
}

func (g *groupView) labelTitle() string {
	if g == nil || g.label == "" {
		return ""
	}
	if id, ok := parseLabelFilterID(g.label); ok {
		if l, found := g.accountLabelByID(id); found {
			return resolveLabelText(l)
		}
		return "Phân loại"
	}
	if online != nil || live {
		return "Phân loại"
	}
	return g.label
}

func (g *groupView) matchesLabel(id model.ID) bool {
	if g == nil || g.label == "" {
		return true
	}
	if online != nil || live || strings.HasPrefix(g.label, "label:") {
		targetID, ok := parseLabelFilterID(g.label)
		if !ok {
			return false
		}
		conv := labelConversation(id)
		if conv == "" {
			return false
		}
		for _, l := range g.accountLabels() {
			if l.ID == targetID {
				return slices.Contains(l.Conversations, conv)
			}
		}
		return false
	}
	return g.personal != nil && g.personal.Labels[id] == g.label
}

func (g *groupView) accountLabelColor(id model.ID) uint32 {
	conv := labelConversation(id)
	if conv == "" {
		return 0
	}
	for _, l := range g.accountLabels() {
		if slices.Contains(l.Conversations, conv) {
			return parseLabelColor(l.Color)
		}
	}
	return 0
}

// conversationLabelChip returns the primary label chip text and color for a conversation
// from the single source of truth (account LabelService in live mode; sample fallback otherwise).
func (g *groupView) conversationLabelChip(id model.ID) (string, uint32, bool) {
	if g == nil || id == "" {
		return "", 0, false
	}
	if online != nil || live {
		assigned := g.accountLabelsFor(id)
		if len(assigned) == 0 {
			return "", 0, false
		}
		first := assigned[0]
		return resolveLabelText(first), parseLabelColor(first.Color), true
	}
	if g.personal != nil {
		if name := strings.TrimSpace(g.personal.Labels[id]); name != "" {
			return name, labelColor(name), true
		}
	}
	return "", 0, false
}

func refreshAccountLabelTags() {
	if groups == nil {
		return
	}
	for i, r := range groups.rows {
		if i < len(people) {
			people[i].tag = groups.accountLabelColor(r.ID)
		}
	}
}

func applyAccountLabels(labels []model.Label) {
	applyAccountLabelSnapshot(accountLabelSnapshot{labels: labels})
}

func applyAccountLabelSnapshot(snap accountLabelSnapshot) {
	o := personal()
	normalized := normalizeAccountLabels(snap.labels)
	o.AccountLabels = normalized
	o.AccountLabelsKnown = true
	if snap.hasVersion {
		o.AccountLabelVersion = snap.version
	}
	if snap.lastUpdateTime > 0 {
		o.AccountLabelUpdatedAt = snap.lastUpdateTime
	}
	o.save()
	if online != nil {
		online.labels.cached = true
		if snap.hasVersion {
			online.labels.version = snap.version
			online.labels.hasVersion = true
		}
		if snap.lastUpdateTime > 0 {
			online.labels.lastUpdateTime = snap.lastUpdateTime
		}
	}
	refreshAccountLabelTags()
	if groups != nil {
		if id, ok := parseLabelFilterID(groups.label); ok {
			if !slices.ContainsFunc(normalized, func(l model.Label) bool { return l.ID == id }) {
				groups.label = ""
			}
		} else if (online != nil || live) && groups.label != "" {
			groups.label = ""
		}
		groups.filter()
	}
}

// --- Core LabelService protocol operations (CORE-0386..0391) ---

func fetchAccountLabels(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	raw, err := c.Label.Get(ctx)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	return decodeLabelSnapshot(raw)
}

func shouldResyncLabelReply(reply accountLabelMutationReply, localVersion int, hasLocalVersion bool) bool {
	if reply.hasOldVersion && hasLocalVersion && reply.oldVersion != localVersion {
		return true
	}
	if !reply.hasOldVersion && reply.hasVersion && hasLocalVersion && reply.version > localVersion+1 {
		return true
	}
	return false
}

func finalizeLabelSnapshot(reply accountLabelMutationReply, localVersion int, hasLocalVersion bool, labels []model.Label) accountLabelSnapshot {
	snap := accountLabelSnapshot{
		labels:         normalizeAccountLabels(labels),
		lastUpdateTime: reply.lastUpdateTime,
	}
	if reply.hasVersion {
		snap.version = reply.version
		snap.hasVersion = true
	} else if hasLocalVersion {
		snap.version = localVersion
		snap.hasVersion = true
	}
	return snap
}

func applyConversationDelta(existing, add, remove []string) []string {
	removeSet := make(map[string]bool, len(remove))
	for _, r := range remove {
		removeSet[strings.TrimSpace(r)] = true
	}
	out := make([]string, 0, len(existing)+len(add))
	seen := make(map[string]bool, len(existing)+len(add))
	for _, c := range existing {
		c = strings.TrimSpace(c)
		if c == "" || removeSet[c] || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	for _, a := range add {
		a = strings.TrimSpace(a)
		if a == "" || removeSet[a] || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}

func mergeServerLabelEntries(current []model.Label, entries []decodedLabelEntry, fallbackAdd, fallbackRemove []string, targetID int, creating bool) []model.Label {
	merged := cloneAccountLabels(current)
	for _, entry := range entries {
		srv := entry.label
		if srv.ID <= 0 {
			continue
		}
		idx := slices.IndexFunc(merged, func(l model.Label) bool { return l.ID == srv.ID })
		if idx >= 0 {
			prev := merged[idx]
			if resolveLabelText(srv) == "" {
				srv.Text = prev.Text
			} else {
				srv.Text = resolveLabelText(srv)
			}
			if verifyLabelColor(srv.Color) == "" {
				srv.Color = prev.Color
			}
			if !entry.hasOffset {
				srv.Offset = prev.Offset
			}
			if !entry.hasConversations {
				if srv.ID == targetID && (len(fallbackAdd) > 0 || len(fallbackRemove) > 0) {
					srv.Conversations = applyConversationDelta(prev.Conversations, fallbackAdd, fallbackRemove)
				} else {
					srv.Conversations = cloneConversations(prev.Conversations)
				}
			} else {
				srv.Conversations = cloneConversations(srv.Conversations)
			}
			merged[idx] = srv
		} else {
			if !entry.hasOffset && creating {
				srv.Offset = len(merged)
			}
			if !entry.hasConversations && creating && len(fallbackAdd) > 0 {
				srv.Conversations = cloneConversations(fallbackAdd)
			} else {
				srv.Conversations = cloneConversations(srv.Conversations)
			}
			merged = append(merged, srv)
		}
	}
	return normalizeAccountLabels(merged)
}

func createAccountLabel(ctx context.Context, c *zalo.Client, current []model.Label, localVersion int, hasLocalVersion bool, rawText, rawColor string, convs []string) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	if len(current) >= labelMaxCount {
		return accountLabelSnapshot{}, fmt.Errorf("Đã đạt giới hạn %d thẻ phân loại", labelMaxCount)
	}
	name, err := validateLabelName(rawText, current, 0)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	hex := verifyLabelColor(rawColor)
	if hex == "" {
		hex = zaloLabelPalette[0].Hex
	}
	cleanConvs := cloneConversations(convs)
	if len(cleanConvs) > labelMaxConversations {
		return accountLabelSnapshot{}, fmt.Errorf("Tối đa %d hội thoại cho mỗi phân loại", labelMaxConversations)
	}
	raw, err := c.Label.Create(ctx, model.Label{Text: name, Color: hex, Conversations: cleanConvs})
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	hasCreatedID := slices.ContainsFunc(reply.entries, func(e decodedLabelEntry) bool { return e.label.ID > 0 })
	if shouldResyncLabelReply(reply, localVersion, hasLocalVersion) || !hasCreatedID {
		return fetchAccountLabels(ctx, c)
	}
	merged := mergeServerLabelEntries(current, reply.entries, cleanConvs, nil, 0, true)
	return finalizeLabelSnapshot(reply, localVersion, hasLocalVersion, merged), nil
}

func renameAccountLabel(ctx context.Context, c *zalo.Client, current []model.Label, localVersion int, hasLocalVersion bool, labelID int, rawName string) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	idx := slices.IndexFunc(current, func(l model.Label) bool { return l.ID == labelID })
	if idx < 0 {
		return accountLabelSnapshot{}, errors.New("không tìm thấy thẻ phân loại")
	}
	name, err := validateLabelName(rawName, current, labelID)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	updated := current[idx]
	updated.Text = name
	updated.TextKey = ""
	raw, err := c.Label.Assign(ctx, updated, nil, nil)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	if shouldResyncLabelReply(reply, localVersion, hasLocalVersion) {
		return fetchAccountLabels(ctx, c)
	}
	var next []model.Label
	if reply.hasLabels && len(reply.entries) > 0 {
		next = mergeServerLabelEntries(current, reply.entries, nil, nil, labelID, false)
	} else {
		next = cloneAccountLabels(current)
		next[idx].Text = name
		next[idx].TextKey = ""
	}
	return finalizeLabelSnapshot(reply, localVersion, hasLocalVersion, next), nil
}

func recolorAccountLabel(ctx context.Context, c *zalo.Client, current []model.Label, localVersion int, hasLocalVersion bool, labelID int, rawColor string) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	idx := slices.IndexFunc(current, func(l model.Label) bool { return l.ID == labelID })
	if idx < 0 {
		return accountLabelSnapshot{}, errors.New("không tìm thấy thẻ phân loại")
	}
	hex := verifyLabelColor(rawColor)
	if hex == "" {
		return accountLabelSnapshot{}, errors.New("màu thẻ không hợp lệ")
	}
	updated := current[idx]
	updated.Text = resolveLabelText(updated)
	updated.Color = hex
	raw, err := c.Label.Assign(ctx, updated, nil, nil)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	if shouldResyncLabelReply(reply, localVersion, hasLocalVersion) {
		return fetchAccountLabels(ctx, c)
	}
	var next []model.Label
	if reply.hasLabels && len(reply.entries) > 0 {
		next = mergeServerLabelEntries(current, reply.entries, nil, nil, labelID, false)
	} else {
		next = cloneAccountLabels(current)
		next[idx].Color = hex
	}
	return finalizeLabelSnapshot(reply, localVersion, hasLocalVersion, next), nil
}

func assignAccountLabel(ctx context.Context, c *zalo.Client, current []model.Label, localVersion int, hasLocalVersion bool, labelID int, add, remove []string) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	idx := slices.IndexFunc(current, func(l model.Label) bool { return l.ID == labelID })
	if idx < 0 {
		return accountLabelSnapshot{}, errors.New("không tìm thấy thẻ phân loại")
	}
	cleanAdd := cloneConversations(add)
	cleanRemove := cloneConversations(remove)
	if len(cleanAdd) == 0 && len(cleanRemove) == 0 {
		return accountLabelSnapshot{}, errors.New("không có thay đổi hội thoại")
	}
	projected := applyConversationDelta(current[idx].Conversations, cleanAdd, cleanRemove)
	if len(projected) > labelMaxConversations {
		return accountLabelSnapshot{}, fmt.Errorf("Tối đa %d hội thoại cho mỗi phân loại", labelMaxConversations)
	}
	target := current[idx]
	target.Text = resolveLabelText(target)
	raw, err := c.Label.Assign(ctx, target, cleanAdd, cleanRemove)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	if shouldResyncLabelReply(reply, localVersion, hasLocalVersion) {
		return fetchAccountLabels(ctx, c)
	}
	var next []model.Label
	if reply.hasLabels && len(reply.entries) > 0 {
		next = mergeServerLabelEntries(current, reply.entries, cleanAdd, cleanRemove, labelID, false)
	} else {
		next = cloneAccountLabels(current)
		next[idx].Conversations = projected
	}
	return finalizeLabelSnapshot(reply, localVersion, hasLocalVersion, next), nil
}

func reorderAccountLabels(ctx context.Context, c *zalo.Client, current []model.Label, localVersion int, hasLocalVersion bool, orderedIDs []int) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	if len(orderedIDs) == 0 || len(orderedIDs) != len(current) {
		return accountLabelSnapshot{}, errors.New("thứ tự phân loại không hợp lệ")
	}
	byID := make(map[int]model.Label, len(current))
	for _, l := range current {
		byID[l.ID] = l
	}
	seen := make(map[int]bool, len(orderedIDs))
	reordered := make([]model.Label, 0, len(orderedIDs))
	for i, id := range orderedIDs {
		l, ok := byID[id]
		if !ok || id <= 0 || seen[id] {
			return accountLabelSnapshot{}, errors.New("danh sách thứ tự phân loại không khớp")
		}
		seen[id] = true
		l.Offset = i
		l.Conversations = cloneConversations(l.Conversations)
		reordered = append(reordered, l)
	}
	raw, err := c.Label.Reorder(ctx, reordered)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	if shouldResyncLabelReply(reply, localVersion, hasLocalVersion) {
		return fetchAccountLabels(ctx, c)
	}
	next := reordered
	if reply.hasLabels && len(reply.entries) == len(reordered) {
		next = mergeServerLabelEntries(reordered, reply.entries, nil, nil, 0, false)
	}
	return finalizeLabelSnapshot(reply, localVersion, hasLocalVersion, next), nil
}

func deleteAccountLabels(ctx context.Context, c *zalo.Client, current []model.Label, localVersion int, hasLocalVersion bool, ids []int) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	if len(ids) == 0 {
		return accountLabelSnapshot{}, errors.New("chưa chọn thẻ phân loại cần xóa")
	}
	delSet := make(map[int]bool, len(ids))
	cleanIDs := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return accountLabelSnapshot{}, errors.New("mã thẻ phân loại không hợp lệ")
		}
		if !delSet[id] {
			delSet[id] = true
			cleanIDs = append(cleanIDs, id)
		}
	}
	raw, err := c.Label.Delete(ctx, cleanIDs)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	if shouldResyncLabelReply(reply, localVersion, hasLocalVersion) {
		return fetchAccountLabels(ctx, c)
	}
	remaining := make([]model.Label, 0, len(current))
	for _, l := range current {
		if !delSet[l.ID] {
			l.Conversations = cloneConversations(l.Conversations)
			remaining = append(remaining, l)
		}
	}
	for i := range remaining {
		remaining[i].Offset = i
	}
	return finalizeLabelSnapshot(reply, localVersion, hasLocalVersion, remaining), nil
}

// updateAccountLabelsVersioned executes CORE-0391 LabelService.Update with explicit
// version tracking and automatic resync on Zalo version-conflict error 230.
func updateAccountLabelsVersioned(ctx context.Context, c *zalo.Client, nextLabels []model.Label, localVersion int) (accountLabelSnapshot, error) {
	if c == nil || c.Label == nil {
		return accountLabelSnapshot{}, errors.New("label service unavailable")
	}
	prepared := normalizeAccountLabels(nextLabels)
	for i := range prepared {
		prepared[i].Offset = i
	}
	raw, err := c.Label.Update(ctx, prepared, localVersion)
	if err != nil {
		var apiErr *zalo.APIError
		if errors.As(err, &apiErr) && apiErr.ErrorCode == labelVersionConflictCode {
			if fresh, resyncErr := fetchAccountLabels(ctx, c); resyncErr == nil {
				return fresh, err
			}
		}
		return accountLabelSnapshot{}, err
	}
	reply, err := decodeLabelMutationReply(raw)
	if err != nil {
		return accountLabelSnapshot{}, err
	}
	resultLabels := prepared
	if reply.hasLabels {
		resultLabels = make([]model.Label, len(reply.entries))
		for i, e := range reply.entries {
			resultLabels[i] = e.label
		}
		resultLabels = normalizeAccountLabels(resultLabels)
	}
	snap := accountLabelSnapshot{
		labels:         resultLabels,
		lastUpdateTime: reply.lastUpdateTime,
	}
	if reply.hasVersion {
		snap.version = reply.version
		snap.hasVersion = true
	} else {
		snap.version = localVersion + 1
		snap.hasVersion = true
	}
	return snap, nil
}

// --- Background refresh & SDL-thread polling ---

func (n *network) refreshLabels() {
	if n == nil || n.c == nil || n.ctx == nil || n.wg == nil {
		return
	}
	if n.labels.ready != nil {
		n.labels.again = true
		return
	}
	ch := make(chan accountLabelResult, 1)
	n.labels.ready = ch
	if !n.labels.loaded {
		n.labels.err = nil
		n.labels.status = labelStatusLoading
	}
	generation := n.labels.generation
	n.wg.Go(func() {
		ctx, stop := context.WithTimeout(n.ctx, 12*time.Second)
		defer stop()
		snap, err := fetchAccountLabels(ctx, n.c)
		ch <- accountLabelResult{
			generation:     generation,
			labels:         snap.labels,
			version:        snap.version,
			hasVersion:     snap.hasVersion,
			lastUpdateTime: snap.lastUpdateTime,
			err:            err,
		}
	})
}

func (n *network) invalidateLabels() {
	if n == nil {
		return
	}
	n.labels.generation++
	n.refreshLabels()
}

func (n *network) pollLabels() bool {
	if n == nil {
		return false
	}
	select {
	case r := <-n.labels.ready:
		n.labels.ready = nil
		changed := false
		if r.generation == n.labels.generation {
			if r.err != nil {
				n.labels.err = r.err
				n.labels.status = labelStatusError
			} else if r.labels == nil {
				n.labels.err = errors.New("missing label snapshot")
				n.labels.status = labelStatusError
			} else if !r.force && r.hasVersion && n.labels.hasVersion && r.version < n.labels.version {
				// Discard out-of-order older version snapshot while preserving newer confirmed cache.
			} else {
				n.labels.err = nil
				n.labels.loaded = true
				applyAccountLabelSnapshot(accountLabelSnapshot{
					labels:         r.labels,
					version:        r.version,
					hasVersion:     r.hasVersion,
					lastUpdateTime: r.lastUpdateTime,
				})
				if len(r.labels) == 0 {
					n.labels.status = labelStatusEmpty
				} else {
					n.labels.status = labelStatusLoaded
				}
				changed = true
			}
		}
		if n.labels.again {
			n.labels.again = false
			n.refreshLabels()
		}
		return changed
	default:
		return false
	}
}

// --- Unified Account Labels UI (Sidebar filter, conversation assign, full CRUD & reorder) ---

func commitAccountLabelMutation(n *network, snap accountLabelSnapshot) {
	if n != nil {
		n.labels.generation++
		n.labels.loaded = true
		n.labels.err = nil
		if len(snap.labels) == 0 {
			n.labels.status = labelStatusEmpty
		} else {
			n.labels.status = labelStatusLoaded
		}
	}
	applyAccountLabelSnapshot(snap)
}

func currentLabelVersion(target *deskSheet) (int, bool, bool) {
	if online == nil {
		if target != nil {
			target.status = "Cần kết nối tài khoản để cập nhật phân loại"
		}
		return 0, false, false
	}
	return online.labels.version, online.labels.hasVersion, true
}

func runLabelMutation(d *deskSheet, title, detail string, act func(context.Context, *zalo.Client) (accountLabelSnapshot, error), after func()) {
	n := online
	if n == nil {
		if d != nil {
			d.status = "Cần kết nối tài khoản để cập nhật phân loại"
		}
		return
	}
	confirm(title, detail, func() {
		if sheet != d || online != n {
			return
		}
		d.async(true, func(ctx context.Context, c *zalo.Client) (func(), error) {
			snap, err := act(ctx, c)
			if err != nil {
				var apiErr *zalo.APIError
				if errors.As(err, &apiErr) && apiErr.ErrorCode == labelVersionConflictCode && snap.labels != nil {
					return func() {
						if online == n {
							commitAccountLabelMutation(n, snap)
						}
						d.status = "Danh sách phân loại đã thay đổi trên thiết bị khác. Đã tải lại."
					}, nil
				}
				return nil, err
			}
			return func() {
				if online == n {
					commitAccountLabelMutation(n, snap)
				}
				dismissSheet()
				notice("Cập nhật phân loại thành công")
				if after != nil {
					after()
				}
			}, nil
		})
	})
}

func populateServerLabelMenu(d *deskSheet, slot int, labels []model.Label) {
	d.rows = d.rows[:0]
	if slot < 0 {
		sub := ""
		if groups.label == "" {
			sub = "Đang chọn"
		}
		d.add("outline-tag", "Tất cả", sub, func() {
			groups.label = ""
			groups.filter()
			offset = 0
			dismissSheet()
		})
	}
	if online != nil {
		d.add("outline-tag", "Quản lý thẻ phân loại", "", func() { manageAccountLabels(slot) })
	}
	if slot >= 0 && online != nil && slot < len(groups.rows) {
		row := groups.rows[slot]
		convKey := labelConversation(row.ID)
		assigned := groups.accountLabelsFor(row.ID)
		if len(assigned) > 0 {
			d.add("outline-trash", "Bỏ phân loại", fmt.Sprintf("Gỡ khỏi %d thẻ", len(assigned)), func() {
				ver, hasVer, ok := currentLabelVersion(d)
				if !ok {
					return
				}
				cur := cloneAccountLabels(groups.accountLabels())
				detail := string(row.ID)
				if slot >= 0 && slot < len(people) {
					detail = people[slot].name
				}
				runLabelMutation(d, "Bỏ phân loại", detail, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
					if len(assigned) == 1 {
						return assignAccountLabel(ctx, c, cur, ver, hasVer, assigned[0].ID, nil, []string{convKey})
					}
					next := cloneAccountLabels(cur)
					for idx := range next {
						next[idx].Conversations = applyConversationDelta(next[idx].Conversations, nil, []string{convKey})
					}
					return updateAccountLabelsVersioned(ctx, c, next, ver)
				}, func() { serverLabelMenu(slot) })
			})
		}
	}
	for _, l := range labels {
		label := l
		text := resolveLabelText(label)
		if label.ID <= 0 || text == "" {
			continue
		}
		if slot < 0 {
			sub := fmt.Sprintf("%s · %d hội thoại", labelColorName(label.Color), len(label.Conversations))
			if groups.label == labelKey(label) {
				sub = "Đang chọn · " + sub
			}
			d.add("Tag_24_Filled", text, sub, func() {
				groups.label = labelKey(label)
				groups.filter()
				offset = 0
				dismissSheet()
			})
			continue
		}
		if slot >= len(groups.rows) {
			continue
		}
		row := groups.rows[slot]
		convKey := labelConversation(row.ID)
		add, remove := []string{convKey}, []string{}
		sub := labelColorName(label.Color)
		actionTitle := "Gắn thẻ phân loại"
		if slices.Contains(label.Conversations, convKey) {
			sub = "Đang chọn · " + sub
			actionTitle = "Gỡ thẻ phân loại"
			add, remove = remove, add
		}
		d.add("Tag_24_Filled", text, sub, func() {
			ver, hasVer, ok := currentLabelVersion(d)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			detail := text
			if slot >= 0 && slot < len(people) {
				detail = people[slot].name + " · " + text
			}
			runLabelMutation(d, actionTitle, detail, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return assignAccountLabel(ctx, c, cur, ver, hasVer, label.ID, add, remove)
			}, func() { serverLabelMenu(slot) })
		})
	}
}

func serverLabelMenu(slot int) {
	if groups == nil || slot >= len(groups.rows) {
		return
	}
	title := "Phân loại"
	if slot >= 0 && slot < len(people) {
		title = "Phân loại · " + people[slot].name
	}
	d := newSheet(title, nil)
	cached := groups.accountLabels()
	populateServerLabelMenu(d, slot, cached)
	if online == nil {
		if len(cached) > 0 {
			d.status = "Ngoại tuyến · Đang hiển thị phân loại đã lưu"
		} else {
			d.status = "Chưa kết nối tài khoản"
		}
		return
	}
	if online.labels.err != nil {
		if len(cached) > 0 {
			d.status = "Chưa đồng bộ được phân loại. Đang hiển thị dữ liệu đã lưu."
		} else {
			d.status = "Không tải được phân loại từ tài khoản."
		}
	}
	n, generation := online, online.labels.generation
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		snap, err := fetchAccountLabels(ctx, c)
		if err != nil {
			return func() {
				if online != n {
					return
				}
				n.labels.err = err
				n.labels.status = labelStatusError
				if len(groups.accountLabels()) > 0 {
					d.status = "Không tải được phân loại từ tài khoản. Đang hiển thị dữ liệu đã lưu."
				} else {
					d.status = "Không tải được phân loại từ tài khoản. Vui lòng thử lại."
				}
			}, nil
		}
		return func() {
			if online != n {
				return
			}
			if generation != n.labels.generation {
				serverLabelMenu(slot)
				return
			}
			if snap.hasVersion && n.labels.hasVersion && snap.version < n.labels.version {
				populateServerLabelMenu(d, slot, groups.accountLabels())
				return
			}
			n.labels.loaded, n.labels.err = true, nil
			if len(snap.labels) == 0 {
				n.labels.status = labelStatusEmpty
			} else {
				n.labels.status = labelStatusLoaded
			}
			applyAccountLabelSnapshot(snap)
			populateServerLabelMenu(d, slot, groups.accountLabels())
			if len(snap.labels) == 0 {
				d.status = "Chưa có thẻ phân loại nào"
			} else {
				d.status = ""
			}
		}, nil
	})
}

func pickLabelColorSheet(title, currentHex string, back func(), onPick func(spec labelColorSpec)) {
	d := newSheet(title, back)
	norm := verifyLabelColor(currentHex)
	for _, spec := range zaloLabelPalette {
		colorSpec := spec
		sub := colorSpec.Hex
		if strings.EqualFold(norm, colorSpec.Hex) {
			sub = "Đang chọn · " + colorSpec.Hex
		}
		d.add("Tag_24_Filled", colorSpec.Name, sub, func() {
			onPick(colorSpec)
		})
	}
}

func manageAccountLabels(slot int) {
	back := func() { serverLabelMenu(slot) }
	d := newSheet("Quản lý thẻ phân loại", back)
	again := func() { manageAccountLabels(slot) }
	if online == nil {
		d.status = "Cần kết nối tài khoản để quản lý phân loại"
		return
	}
	populate := func(labels []model.Label) {
		d.rows = d.rows[:0]
		d.add("outline-add-tags", "Thêm mới thẻ phân loại", fmt.Sprintf("%d/%d thẻ", len(labels), labelMaxCount), func() {
			if len(groups.accountLabels()) >= labelMaxCount {
				d.status = fmt.Sprintf("Đã đạt giới hạn %d thẻ phân loại", labelMaxCount)
				return
			}
			form("Thêm mới thẻ phân loại", "Nhập tên thẻ phân loại", "", "Chọn màu", again, func(raw string) {
				name, err := validateLabelName(raw, groups.accountLabels(), 0)
				if err != nil {
					sheet.status = err.Error()
					return
				}
				pickLabelColorSheet("Chọn màu thẻ · "+name, zaloLabelPalette[0].Hex, again, func(spec labelColorSpec) {
					ver, hasVer, ok := currentLabelVersion(sheet)
					if !ok {
						return
					}
					cur := cloneAccountLabels(groups.accountLabels())
					runLabelMutation(sheet, "Thêm mới thẻ phân loại", name+" · "+spec.Name+" ("+spec.Hex+")", func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
						return createAccountLabel(ctx, c, cur, ver, hasVer, name, spec.Hex, nil)
					}, again)
				})
			})
		})
		d.add("icon-outline-sync", "Tải lại từ tài khoản", "", again)
		if len(labels) > 0 && online != nil {
			d.add("icon-outline-sync", "Đồng bộ phiên bản phân loại", fmt.Sprintf("Phiên bản %d", online.labels.version), func() {
				ver, _, ok := currentLabelVersion(d)
				if !ok {
					return
				}
				cur := cloneAccountLabels(groups.accountLabels())
				runLabelMutation(d, "Đồng bộ phân loại", fmt.Sprintf("Lưu %d thẻ phân loại (v%d)", len(cur), ver), func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
					return updateAccountLabelsVersioned(ctx, c, cur, ver)
				}, again)
			})
		}
		for idx, l := range labels {
			label := l
			pos := idx
			text := resolveLabelText(label)
			if label.ID <= 0 || text == "" {
				continue
			}
			sub := fmt.Sprintf("#%d · %s · %d hội thoại", pos+1, labelColorName(label.Color), len(label.Conversations))
			d.add("Tag_24_Filled", text, sub, func() {
				editAccountLabelSheet(label.ID, slot)
			})
		}
	}
	populate(groups.accountLabels())
	n, generation := online, online.labels.generation
	d.async(false, func(ctx context.Context, c *zalo.Client) (func(), error) {
		snap, err := fetchAccountLabels(ctx, c)
		if err != nil {
			return func() {
				if online != n {
					return
				}
				n.labels.err = err
				n.labels.status = labelStatusError
				if len(groups.accountLabels()) > 0 {
					d.status = "Không tải được phân loại từ tài khoản. Đang hiển thị dữ liệu đã lưu."
				} else {
					d.status = "Không tải được phân loại từ tài khoản. Vui lòng thử lại."
				}
			}, nil
		}
		return func() {
			if online != n {
				return
			}
			if generation != n.labels.generation {
				manageAccountLabels(slot)
				return
			}
			if snap.hasVersion && n.labels.hasVersion && snap.version < n.labels.version {
				populate(groups.accountLabels())
				return
			}
			n.labels.loaded, n.labels.err = true, nil
			if len(snap.labels) == 0 {
				n.labels.status = labelStatusEmpty
			} else {
				n.labels.status = labelStatusLoaded
			}
			applyAccountLabelSnapshot(snap)
			populate(groups.accountLabels())
			if len(snap.labels) == 0 {
				d.status = "Chưa có thẻ phân loại nào"
			} else {
				d.status = ""
			}
		}, nil
	})
}

func editAccountLabelSheet(labelID, slot int) {
	back := func() { manageAccountLabels(slot) }
	if online == nil {
		back()
		return
	}
	labels := groups.accountLabels()
	pos := slices.IndexFunc(labels, func(l model.Label) bool { return l.ID == labelID })
	if pos < 0 {
		back()
		return
	}
	label := labels[pos]
	name := resolveLabelText(label)
	again := func() { editAccountLabelSheet(labelID, slot) }
	d := newSheet(name, back)

	d.add("edit-name", "Đặt lại tên phân loại", name, func() {
		form("Đặt lại tên phân loại", "Nhập tên thẻ phân loại", name, "Lưu", again, func(raw string) {
			nextName, err := validateLabelName(raw, groups.accountLabels(), labelID)
			if err != nil {
				sheet.status = err.Error()
				return
			}
			ver, hasVer, ok := currentLabelVersion(sheet)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			runLabelMutation(sheet, "Đặt lại tên phân loại", name+" → "+nextName, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return renameAccountLabel(ctx, c, cur, ver, hasVer, labelID, nextName)
			}, again)
		})
	})

	colorHex := verifyLabelColor(label.Color)
	if colorHex == "" {
		colorHex = zaloLabelPalette[0].Hex
	}
	d.add("solid-font-color", "Thay đổi màu thẻ", labelColorName(colorHex)+" ("+colorHex+")", func() {
		pickLabelColorSheet("Thay đổi màu thẻ · "+name, colorHex, again, func(spec labelColorSpec) {
			ver, hasVer, ok := currentLabelVersion(sheet)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			runLabelMutation(sheet, "Thay đổi màu thẻ", name+" · "+spec.Name+" ("+spec.Hex+")", func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return recolorAccountLabel(ctx, c, cur, ver, hasVer, labelID, spec.Hex)
			}, again)
		})
	})

	if pos > 0 {
		d.add("Chevron_Up_24_Line", "Di chuyển lên", fmt.Sprintf("Vị trí %d → %d", pos+1, pos), func() {
			ver, hasVer, ok := currentLabelVersion(d)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			curPos := slices.IndexFunc(cur, func(l model.Label) bool { return l.ID == labelID })
			if curPos <= 0 {
				d.status = "Thứ tự phân loại đã thay đổi, vui lòng thử lại"
				return
			}
			ids := make([]int, len(cur))
			for i, item := range cur {
				ids[i] = item.ID
			}
			ids[curPos-1], ids[curPos] = ids[curPos], ids[curPos-1]
			runLabelMutation(d, "Đổi thứ tự phân loại", name, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return reorderAccountLabels(ctx, c, cur, ver, hasVer, ids)
			}, again)
		})
	}
	if pos < len(labels)-1 {
		d.add("Chevron_Down_24_Line", "Di chuyển xuống", fmt.Sprintf("Vị trí %d → %d", pos+1, pos+2), func() {
			ver, hasVer, ok := currentLabelVersion(d)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			curPos := slices.IndexFunc(cur, func(l model.Label) bool { return l.ID == labelID })
			if curPos < 0 || curPos >= len(cur)-1 {
				d.status = "Thứ tự phân loại đã thay đổi, vui lòng thử lại"
				return
			}
			ids := make([]int, len(cur))
			for i, item := range cur {
				ids[i] = item.ID
			}
			ids[curPos], ids[curPos+1] = ids[curPos+1], ids[curPos]
			runLabelMutation(d, "Đổi thứ tự phân loại", name, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return reorderAccountLabels(ctx, c, cur, ver, hasVer, ids)
			}, again)
		})
	}

	d.add("outline-add-tags", "Gắn thẻ trò chuyện", fmt.Sprintf("%d hội thoại", len(label.Conversations)), func() {
		labelConversationsSheet(labelID, slot)
	})

	if len(label.Conversations) > 0 {
		d.add("tab-msg-act", "Hội thoại được gán thẻ", fmt.Sprintf("%d hội thoại", len(label.Conversations)), func() {
			x := newSheet(name, again)
			x.hint, x.search = "Tìm hội thoại", true
			members := make(map[string]bool, len(label.Conversations))
			for _, key := range label.Conversations {
				members[key] = true
			}
			for j, r := range groups.rows {
				if hiddenChat(r.ID) || j >= len(people) || !members[labelConversation(r.ID)] {
					continue
				}
				idx := j
				x.add("tab-msg-act", people[idx].name, "", func() {
					dismissSheet()
					focusConversation(idx)
				})
			}
		})
	}

	d.remove("Xoá phân loại này", func() {
		ver, hasVer, ok := currentLabelVersion(d)
		if !ok {
			return
		}
		cur := cloneAccountLabels(groups.accountLabels())
		runLabelMutation(d, "Zalo - Xác nhận gỡ bỏ", "Khi xóa các hội thoại trong mục này cũng sẽ bị gỡ phân loại. Bạn có chắc muốn xóa phân loại \""+name+"\"?", func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
			return deleteAccountLabels(ctx, c, cur, ver, hasVer, []int{labelID})
		}, back)
	})
}

func labelConversationsSheet(labelID, slot int) {
	back := func() { editAccountLabelSheet(labelID, slot) }
	if online == nil {
		back()
		return
	}
	label, ok := groups.accountLabelByID(labelID)
	if !ok {
		manageAccountLabels(slot)
		return
	}
	name := resolveLabelText(label)
	d := newSheet("Gắn thẻ · "+name, back)
	d.hint, d.search = "Tìm hội thoại", true
	members := make(map[string]bool, len(label.Conversations))
	for _, key := range label.Conversations {
		members[key] = true
	}
	for j, r := range groups.rows {
		if hiddenChat(r.ID) || j >= len(people) {
			continue
		}
		idx := j
		personName := people[idx].name
		convKey := labelConversation(r.ID)
		assigned := members[convKey]
		icon, sub, actionTitle := "checkbox-unchecked", "Chưa gắn thẻ", "Gắn thẻ trò chuyện"
		add, remove := []string{convKey}, []string{}
		if assigned {
			icon, sub, actionTitle = "checkbox-checked", "Đã chọn", "Gỡ thẻ trò chuyện"
			add, remove = remove, add
		}
		d.add(icon, personName, sub, func() {
			ver, hasVer, ok := currentLabelVersion(d)
			if !ok {
				return
			}
			cur := cloneAccountLabels(groups.accountLabels())
			runLabelMutation(d, actionTitle, personName+" · "+name, func(ctx context.Context, c *zalo.Client) (accountLabelSnapshot, error) {
				return assignAccountLabel(ctx, c, cur, ver, hasVer, labelID, add, remove)
			}, func() { labelConversationsSheet(labelID, slot) })
		})
	}
}
