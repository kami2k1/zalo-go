package desktop

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
)

type muteLoadStatus uint8

const (
	muteStatusNotLoaded muteLoadStatus = iota
	muteStatusError
	muteStatusEmpty
	muteStatusLoaded
)

func (s muteLoadStatus) String() string {
	switch s {
	case muteStatusNotLoaded:
		return "not-loaded"
	case muteStatusError:
		return "error"
	case muteStatusEmpty:
		return "empty"
	case muteStatusLoaded:
		return "loaded"
	default:
		return "unknown"
	}
}

type muteSnapshot struct {
	entries    map[model.ID]int64
	generation uint64
	err        error
}

type muteEntry struct {
	ID          model.ID `json:"id"`
	Duration    model.ID `json:"duration"`
	StartTime   model.ID `json:"startTime"`
	SystemTime  model.ID `json:"systemTime"`
	CurrentTime model.ID `json:"currentTime"`
}

type mutePendingOp struct {
	token      int64
	id         model.ID
	action     string
	until      int64
	generation uint64
	startedAt  int64
	superseded bool
}

type muteOpOutcome struct {
	token  int64
	id     model.ID
	action string
	until  int64
	err    error
}

type muteRemoteEvent struct {
	id        model.ID
	muted     bool
	until     int64
	eventTime int64
}

type muteState struct {
	status       muteLoadStatus
	loaded       bool
	lastErr      error
	lastOpErr    error
	lastSyncAt   int64
	confirmed    map[model.ID]int64
	pending      []mutePendingOp
	outcomes     chan muteOpOutcome
	remoteEvents chan muteRemoteEvent
	lastEventAt  map[model.ID]int64
	refreshAgain bool
}

type mutePendingTarget struct {
	ch  chan muteOpOutcome
	ctx context.Context
}

var muteOpTokens atomic.Int64
var mutePendingReg struct {
	mu      sync.Mutex
	targets map[int64]mutePendingTarget
}

func registerMuteOutcome(ctx context.Context, ch chan muteOpOutcome) int64 {
	token := muteOpTokens.Add(1)
	mutePendingReg.mu.Lock()
	defer mutePendingReg.mu.Unlock()
	if mutePendingReg.targets == nil {
		mutePendingReg.targets = make(map[int64]mutePendingTarget)
	}
	if len(mutePendingReg.targets) > 64 {
		for k, target := range mutePendingReg.targets {
			if target.ctx != nil && target.ctx.Err() != nil {
				delete(mutePendingReg.targets, k)
			}
		}
	}
	mutePendingReg.targets[token] = mutePendingTarget{ch: ch, ctx: ctx}
	return token
}

func unregisterMuteOutcome(token int64) {
	if token == 0 {
		return
	}
	mutePendingReg.mu.Lock()
	delete(mutePendingReg.targets, token)
	mutePendingReg.mu.Unlock()
}

func deliverMuteOutcome(outcome muteOpOutcome) {
	if outcome.token == 0 {
		return
	}
	mutePendingReg.mu.Lock()
	target, ok := mutePendingReg.targets[outcome.token]
	delete(mutePendingReg.targets, outcome.token)
	mutePendingReg.mu.Unlock()
	if !ok || target.ch == nil {
		return
	}
	select {
	case target.ch <- outcome:
	default:
	}
}

func parseUnixSeconds(raw model.ID) (int64, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	if v > 1e12 {
		v /= 1000
	}
	return v, true
}

func normalizeMuteID(id model.ID, direct bool) model.ID {
	raw := strings.TrimSpace(id.StripGroupPrefix())
	if raw == "" || raw == "0" {
		return ""
	}
	if direct {
		raw = strings.TrimPrefix(raw, "u")
		if raw == "" || raw == "0" {
			return ""
		}
		return model.ID("u" + raw)
	}
	return model.ID(raw)
}

func canonicalMuteID(id model.ID, direct bool) model.ID {
	raw := strings.TrimSpace(string(id))
	if direct || strings.HasPrefix(raw, "u") {
		return normalizeMuteID(id, true)
	}
	return normalizeMuteID(id, false)
}

func muteUntil(durationRaw, startRaw, sysRaw, curRaw model.ID, now int64) (int64, bool) {
	duration, err := strconv.ParseInt(strings.TrimSpace(string(durationRaw)), 10, 64)
	if err != nil {
		return 0, false
	}
	if duration == -1 {
		return -1, true
	}
	if duration <= 0 {
		return 0, false
	}
	sys, hasSys := parseUnixSeconds(sysRaw)
	cur, hasCur := parseUnixSeconds(curRaw)
	start, hasStart := parseUnixSeconds(startRaw)
	if hasSys && hasCur {
		elapsed := cur - sys
		if elapsed < 0 {
			elapsed = 0
		}
		remaining := duration - elapsed
		if remaining <= 0 {
			return 0, false
		}
		return now + remaining, true
	}
	if hasSys {
		until := sys + duration
		if until <= now {
			return 0, false
		}
		return until, true
	}
	if hasStart {
		until := start + duration
		if until <= now {
			return 0, false
		}
		return until, true
	}
	return 0, false
}

func decodeMutes(raw json.RawMessage, now int64) map[model.ID]int64 {
	var data struct {
		ChatEntries      []muteEntry `json:"chatEntries"`
		GroupChatEntries []muteEntry `json:"groupChatEntries"`
	}
	if json.Unmarshal(decodeObject(raw), &data) != nil || data.ChatEntries == nil && data.GroupChatEntries == nil {
		return nil
	}
	out := make(map[model.ID]int64)
	add := func(list []muteEntry, direct bool) {
		for _, v := range list {
			id := normalizeMuteID(v.ID, direct)
			if id == "" {
				continue
			}
			until, ok := muteUntil(v.Duration, v.StartTime, v.SystemTime, v.CurrentTime, now)
			if !ok {
				continue
			}
			out[id] = until
		}
	}
	add(data.ChatEntries, true)
	add(data.GroupChatEntries, false)
	return out
}

func decodeMuteControlPayload(raw json.RawMessage, now int64) []muteRemoteEvent {
	obj := decodeObject(raw)
	if len(obj) == 0 {
		return nil
	}
	type ctrlContent struct {
		Act     string          `json:"act"`
		ActType string          `json:"act_type"`
		Data    json.RawMessage `json:"data"`
	}
	var batch struct {
		Controls []struct {
			Content ctrlContent `json:"content"`
		} `json:"controls"`
		Act     string          `json:"act"`
		ActType string          `json:"act_type"`
		Data    json.RawMessage `json:"data"`
	}
	if json.Unmarshal(obj, &batch) != nil {
		return nil
	}
	var events []muteRemoteEvent
	parseItem := func(act, actType string, dataRaw json.RawMessage) {
		if !strings.EqualFold(strings.TrimSpace(actType), "mute") {
			return
		}
		act = strings.ToLower(strings.TrimSpace(act))
		if act != "set" && act != "unset" {
			return
		}
		var d struct {
			ToID        model.ID `json:"toId"`
			ToIDLower   model.ID `json:"toid"`
			ID          model.ID `json:"id"`
			MuteType    model.ID `json:"muteType"`
			Duration    model.ID `json:"duration"`
			StartTime   model.ID `json:"startTime"`
			SystemTime  model.ID `json:"systemTime"`
			CurrentTime model.ID `json:"currentTime"`
			TS          model.ID `json:"ts"`
		}
		if json.Unmarshal(decodeObject(dataRaw), &d) != nil {
			return
		}
		rawID := d.ToID
		if rawID.IsEmpty() {
			rawID = d.ToIDLower
		}
		if rawID.IsEmpty() {
			rawID = d.ID
		}
		if rawID.IsEmpty() || rawID == "0" {
			return
		}
		var direct bool
		switch strings.TrimSpace(string(d.MuteType)) {
		case "1":
			direct = true
		case "2":
			direct = false
		default:
			s := strings.TrimSpace(string(rawID))
			if strings.HasPrefix(s, model.GroupIDPrefix) {
				direct = false
			} else if strings.HasPrefix(s, "u") {
				direct = true
			} else {
				return
			}
		}
		id := normalizeMuteID(rawID, direct)
		if id == "" {
			return
		}
		var eventTS int64
		if ts, ok := parseUnixSeconds(d.SystemTime); ok {
			eventTS = ts
		} else if ts, ok := parseUnixSeconds(d.TS); ok {
			eventTS = ts
		} else if ts, ok := parseUnixSeconds(d.StartTime); ok {
			eventTS = ts
		}
		if act == "unset" {
			events = append(events, muteRemoteEvent{id: id, muted: false, until: 0, eventTime: eventTS})
			return
		}
		until, ok := muteUntil(d.Duration, d.StartTime, d.SystemTime, d.CurrentTime, now)
		if !ok {
			if d.StartTime.IsEmpty() && d.SystemTime.IsEmpty() && d.CurrentTime.IsEmpty() {
				if dur, err := strconv.ParseInt(strings.TrimSpace(string(d.Duration)), 10, 64); err == nil && dur > 0 {
					until, ok = now+dur, true
				}
			}
		}
		if !ok {
			return
		}
		events = append(events, muteRemoteEvent{id: id, muted: true, until: until, eventTime: eventTS})
	}
	for _, item := range batch.Controls {
		parseItem(item.Content.Act, item.Content.ActType, item.Content.Data)
	}
	if batch.Act != "" || batch.ActType != "" {
		parseItem(batch.Act, batch.ActType, batch.Data)
	}
	return events
}

func decryptMuteControlString(cipherText, decryptKey string) (json.RawMessage, bool) {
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

func unwrapMuteControlPayload(raw json.RawMessage, decryptKey string) json.RawMessage {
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
			if plain, ok := decryptMuteControlString(s, decryptKey); ok {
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

func (n *network) listenMutes() {
	if n == nil {
		return
	}
	ch := make(chan muteRemoteEvent, 64)
	n.alerts.mute.remoteEvents = ch
	if n.c == nil || n.c.Handle == nil {
		return
	}
	n.c.Handle.OnRawFrame(func(_ context.Context, frame event.RawFrame) {
		if (n.ctx != nil && n.ctx.Err() != nil) || frame.Cmd < 600 || frame.Cmd > 603 {
			return
		}
		var decryptKey string
		if n.c != nil {
			decryptKey = n.c.Session().DecryptKey
		}
		payload := unwrapMuteControlPayload(frame.Payload, decryptKey)
		if len(payload) == 0 {
			payload = frame.Payload
		}
		events := decodeMuteControlPayload(payload, time.Now().Unix())
		for _, ev := range events {
			select {
			case ch <- ev:
			default:
			}
		}
	})
}

func (n *network) muteStatus() muteLoadStatus {
	if n == nil {
		return muteStatusNotLoaded
	}
	return n.alerts.mute.status
}

func (n *network) muteLoaded() bool {
	return n != nil && n.alerts.mute.loaded
}

func (n *network) muteLoadError() error {
	if n == nil {
		return nil
	}
	return n.alerts.mute.lastErr
}

func (n *network) muteOpError() error {
	if n == nil {
		return nil
	}
	return n.alerts.mute.lastOpErr
}

func (n *network) isMutedAt(id model.ID, now int64) bool {
	if n == nil || id == "" {
		return false
	}
	until := n.mutes[id]
	return until == -1 || until > now
}

func (n *network) isMuted(id model.ID) bool {
	return n.isMutedAt(id, time.Now().Unix())
}

func (n *network) muteUntilAt(id model.ID, now int64) int64 {
	if n == nil || id == "" {
		return 0
	}
	until := n.mutes[id]
	if until == -1 || until > now {
		return until
	}
	return 0
}

func (n *network) recordMuteEventTime(id model.ID, ts int64) {
	if id == "" || ts <= 0 {
		return
	}
	m := &n.alerts.mute
	if m.lastEventAt == nil {
		m.lastEventAt = make(map[model.ID]int64)
	}
	if ts > m.lastEventAt[id] {
		m.lastEventAt[id] = ts
	}
}

func (n *network) refreshMutes() {
	if n == nil || n.c == nil {
		return
	}
	if n.muteResults != nil {
		n.alerts.mute.refreshAgain = true
		return
	}
	result := make(chan muteSnapshot, 1)
	generation := n.muteGeneration
	n.muteResults = result
	run := func() {
		parent := n.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, stop := context.WithTimeout(parent, 12*time.Second)
		defer stop()
		v := muteSnapshot{generation: generation}
		data, err := n.c.Profile.GetMute(ctx)
		if err != nil {
			v.err = err
		} else {
			v.entries = decodeMutes(data, time.Now().Unix())
			if v.entries == nil {
				v.err = errors.New("invalid mute list response")
			}
		}
		result <- v
	}
	if n.wg != nil {
		n.wg.Go(run)
	} else {
		go run()
	}
}

func (n *network) syncMuteRows(now int64) {
	n.muteDue = 0
	for id, t := range n.mutes {
		if t == -1 {
			continue
		}
		if t <= now {
			delete(n.mutes, id)
			continue
		}
		if n.muteDue == 0 || t < n.muteDue {
			n.muteDue = t
		}
	}
	if groups != nil {
		for i, r := range groups.rows {
			groups.rows[i].Muted = n.isMutedAt(r.ID, now)
		}
	}
	m := &n.alerts.mute
	if m.loaded && m.lastErr == nil {
		if len(n.mutes) > 0 {
			m.status = muteStatusLoaded
		} else {
			m.status = muteStatusEmpty
		}
	}
}

func (n *network) rebuildMutes(now int64) {
	m := &n.alerts.mute
	for id, t := range m.confirmed {
		if t != -1 && t <= now {
			delete(m.confirmed, id)
		}
	}
	effective := make(map[model.ID]int64, len(m.confirmed)+len(m.pending))
	for id, t := range m.confirmed {
		if t == -1 || t > now {
			effective[id] = t
		}
	}
	for _, p := range m.pending {
		if p.superseded {
			continue
		}
		if p.action == "unmute" {
			delete(effective, p.id)
		} else if p.until == -1 || p.until > now {
			effective[p.id] = p.until
		}
	}
	n.mutes = effective
	n.syncMuteRows(now)
}

func (n *network) applyMutes(now int64) {
	m := &n.alerts.mute
	for id, t := range m.confirmed {
		if t != -1 && t <= now {
			delete(m.confirmed, id)
		}
	}
	n.syncMuteRows(now)
}

func (n *network) startMute(id model.ID, direct bool, seconds int64) bool {
	return n.startMuteAt(id, direct, seconds, time.Now().Unix())
}

func (n *network) startMuteAt(id model.ID, direct bool, seconds int64, now int64) bool {
	if n == nil {
		return false
	}
	id = canonicalMuteID(id, direct)
	if id == "" || seconds < -1 {
		return false
	}
	action := "mute"
	until := int64(-1)
	if seconds == 0 {
		action = "unmute"
		until = 0
	} else if seconds > 0 {
		until = now + seconds
	}
	m := &n.alerts.mute
	if m.outcomes == nil {
		m.outcomes = make(chan muteOpOutcome, 32)
	}
	token := registerMuteOutcome(n.ctx, m.outcomes)
	op := operation{
		action:   action,
		id:       id,
		direct:   direct || strings.HasPrefix(string(id), "u"),
		duration: seconds,
		until:    until,
		version:  token,
	}
	if !n.submit(op) {
		unregisterMuteOutcome(token)
		return false
	}
	if m.confirmed == nil && len(n.mutes) > 0 {
		m.confirmed = maps.Clone(n.mutes)
	}
	n.muteGeneration++
	m.pending = append(m.pending, mutePendingOp{
		token:      token,
		id:         id,
		action:     action,
		until:      until,
		generation: n.muteGeneration,
		startedAt:  now,
	})
	m.lastOpErr = nil
	n.rebuildMutes(now)
	if action == "mute" && n.alerts.current == id {
		n.alerts.current = ""
		n.alerts.count = 0
	}
	return true
}

func (n *network) rollbackMute(token int64, err error, now int64) bool {
	if n == nil || token == 0 {
		return false
	}
	m := &n.alerts.mute
	idx := slices.IndexFunc(m.pending, func(p mutePendingOp) bool { return p.token == token })
	if idx < 0 {
		return false
	}
	superseded := m.pending[idx].superseded
	m.pending = slices.Delete(m.pending, idx, idx+1)
	if !superseded {
		m.lastOpErr = err
	}
	n.rebuildMutes(now)
	return true
}

func (n *network) applyRemoteMute(ev muteRemoteEvent, now int64) bool {
	if n == nil || ev.id == "" {
		return false
	}
	m := &n.alerts.mute
	if ev.eventTime > 0 {
		if prev := m.lastEventAt[ev.id]; prev > 0 && ev.eventTime < prev {
			return false
		}
	}
	if ev.muted && ev.until != -1 && ev.until <= now {
		return false
	}
	for _, p := range m.pending {
		if !p.superseded && p.id == ev.id && ev.eventTime > 0 && ev.eventTime < p.startedAt {
			return false
		}
	}
	if m.confirmed == nil {
		if len(n.mutes) > 0 {
			m.confirmed = maps.Clone(n.mutes)
		} else {
			m.confirmed = map[model.ID]int64{}
		}
	}
	if ev.eventTime > 0 {
		for i := range m.pending {
			if m.pending[i].id == ev.id && ev.eventTime > m.pending[i].startedAt {
				m.pending[i].superseded = true
			}
		}
		n.recordMuteEventTime(ev.id, ev.eventTime)
	}
	if ev.muted {
		m.confirmed[ev.id] = ev.until
	} else {
		delete(m.confirmed, ev.id)
	}
	n.muteGeneration++
	n.rebuildMutes(now)
	if ev.muted && n.alerts.current == ev.id {
		n.alerts.current = ""
		n.alerts.count = 0
	}
	if m.status != muteStatusError {
		if len(n.mutes) > 0 {
			m.status = muteStatusLoaded
		} else if m.loaded {
			m.status = muteStatusEmpty
		}
	}
	return true
}

func (n *network) pollMuteEvents(now int64) bool {
	if n == nil {
		return false
	}
	m := &n.alerts.mute
	changed := false
	if m.outcomes != nil {
	drainOutcomes:
		for range 32 {
			select {
			case out := <-m.outcomes:
				if out.err != nil && n.rollbackMute(out.token, out.err, now) {
					changed = true
				}
			default:
				break drainOutcomes
			}
		}
	}
	if m.remoteEvents != nil {
	drainRemote:
		for range 64 {
			select {
			case ev := <-m.remoteEvents:
				if n.applyRemoteMute(ev, now) {
					changed = true
				}
			default:
				break drainRemote
			}
		}
	}
	return changed
}

func (n *network) tickMutes() bool {
	return n.tickMutesAt(time.Now().Unix())
}

func (n *network) tickMutesAt(now int64) bool {
	if n == nil {
		return false
	}
	m := &n.alerts.mute
	changed := n.pollMuteEvents(now)
	if n.muteDue != 0 && n.muteDue <= now {
		n.applyMutes(now)
		changed = true
	}
	select {
	case v := <-n.muteResults:
		n.muteResults = nil
		if v.generation == n.muteGeneration {
			if v.err != nil || v.entries == nil {
				if v.err == nil {
					v.err = errors.New("invalid mute list response")
				}
				m.lastErr = v.err
				m.status = muteStatusError
				changed = true
			} else {
				m.confirmed = maps.Clone(v.entries)
				m.loaded = true
				m.lastErr = nil
				m.lastSyncAt = now
				n.rebuildMutes(now)
				changed = true
			}
		}
		if m.refreshAgain {
			m.refreshAgain = false
			n.refreshMutes()
		}
	default:
	}
	return changed
}

func (n *network) finishMute(op operation) {
	n.finishMuteAt(op, time.Now().Unix())
}

func (n *network) finishMuteAt(op operation, now int64) {
	if n == nil {
		return
	}
	m := &n.alerts.mute
	id := canonicalMuteID(op.id, op.direct)
	if id == "" {
		return
	}
	var startedAt int64
	var superseded bool
	if op.version != 0 {
		unregisterMuteOutcome(op.version)
		if idx := slices.IndexFunc(m.pending, func(p mutePendingOp) bool { return p.token == op.version }); idx >= 0 {
			startedAt = m.pending[idx].startedAt
			superseded = m.pending[idx].superseded
			m.pending = slices.Delete(m.pending, idx, idx+1)
		}
	}
	if superseded || (startedAt > 0 && m.lastEventAt[id] > startedAt) {
		n.rebuildMutes(now)
		return
	}
	if m.confirmed == nil {
		if len(n.mutes) > 0 {
			m.confirmed = maps.Clone(n.mutes)
		} else {
			m.confirmed = map[model.ID]int64{}
		}
	}
	n.muteGeneration++
	if op.action == "unmute" {
		delete(m.confirmed, id)
		notice("Đã bật thông báo")
	} else {
		until := op.until
		if until == 0 {
			if op.duration > 0 {
				until = now + op.duration
			} else {
				until = -1
			}
		}
		if until == -1 || until > now {
			m.confirmed[id] = until
		} else {
			delete(m.confirmed, id)
		}
		notice("Đã tắt thông báo")
	}
	m.lastOpErr = nil
	n.recordMuteEventTime(id, now)
	n.rebuildMutes(now)
	if op.action != "unmute" && n.alerts.current == id {
		n.alerts.current = ""
		n.alerts.count = 0
	}
}

func changeMute(ctx context.Context, c *zalo.Client, op *operation) (err error) {
	if op == nil {
		return errors.New("missing mute operation")
	}
	defer func() {
		if op.version != 0 {
			deliverMuteOutcome(muteOpOutcome{
				token:  op.version,
				id:     op.id,
				action: op.action,
				until:  op.until,
				err:    err,
			})
		}
	}()
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if c == nil || c.Profile == nil {
		return errors.New("profile service unavailable")
	}
	direct := op.direct || strings.HasPrefix(strings.TrimSpace(string(op.id)), "u")
	clean := normalizeMuteID(op.id, direct)
	if clean == "" {
		return errors.New("invalid mute target")
	}
	var target model.ID
	muteType := 2
	if direct {
		target = model.ID(strings.TrimPrefix(clean.String(), "u"))
		muteType = 1
	} else {
		target = clean.WithGroupPrefix()
	}
	action := 1
	begin := time.Now().Unix()
	if op.action == "unmute" {
		action = 3
		op.duration = -1
		op.until = 0
	} else {
		if op.duration != -1 && op.duration <= 0 {
			return errors.New("invalid mute duration")
		}
		op.until = -1
		if op.duration > 0 {
			op.until = begin + op.duration
		}
	}
	return c.Profile.SetMute(ctx, zalo.SetMuteReq{
		TargetID:  target,
		Duration:  op.duration,
		StartTime: begin,
		Action:    action,
		MuteType:  muteType,
	})
}

func nextMorningTime(now time.Time) time.Time {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	now = now.In(loc)
	at := time.Date(now.Year(), now.Month(), now.Day(), 8, 0, 0, 0, loc)
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at
}

func untilMorning(now time.Time) int64 {
	secs := nextMorningTime(now).Unix() - now.Unix()
	if secs < 1 {
		return 1
	}
	return secs
}

func buildMuteSubmenu(i int) []styledMenuEntry {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return nil
	}
	row := groups.rows[i]
	change := func(seconds int64) {
		if local != nil {
			if err := local.setMute(i, seconds); err != nil {
				notice("Không lưu được cài đặt thông báo")
				return
			}
			local.reload()
			return
		}
		if online == nil {
			return
		}
		online.startMute(row.ID, row.Direct, seconds)
	}
	var b menuBuilder
	b.add("", "Trong 1 giờ", func() { change(3600) })
	b.add("", "Trong 4 giờ", func() { change(14400) })
	b.add("", "Cho đến 8:00 AM", func() { change(untilMorning(time.Now())) })
	b.add("", "Cho đến khi được mở lại", func() { change(-1) })
	return b.items
}

func muteMenu(i, x, y int) {
	if groups == nil || i < 0 || i >= len(groups.rows) {
		return
	}
	row := groups.rows[i]
	muted := row.Muted
	if local == nil && online != nil {
		muted = online.isMuted(row.ID)
	}
	if muted {
		if local != nil {
			if err := local.setMute(i, 0); err != nil {
				notice("Không lưu được cài đặt thông báo")
				return
			}
			local.reload()
			return
		}
		if online != nil {
			online.startMute(row.ID, row.Direct, 0)
		}
		return
	}
	popupStyled(x, y, buildMuteSubmenu(i))
}

func (d *sampleDB) setMute(i int, seconds int64) error {
	if seconds < -1 {
		return errors.New("invalid mute duration")
	}
	tx, e := d.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE threads SET muted=? WHERE id=?", seconds != 0, i); e != nil {
		return e
	}
	if seconds > 0 {
		_, e = tx.Exec("INSERT OR REPLACE INTO muted_until(cid,until_ts) VALUES(?,?)", i, time.Now().Unix()+seconds)
	} else {
		_, e = tx.Exec("DELETE FROM muted_until WHERE cid=?", i)
	}
	if e != nil {
		return e
	}
	return tx.Commit()
}

func (d *sampleDB) expireMutes(now int64) bool {
	var due int64
	if d.QueryRow("SELECT coalesce(min(until_ts),0) FROM muted_until").Scan(&due) != nil || due == 0 || due > now {
		return false
	}
	tx, e := d.Begin()
	if e != nil {
		return false
	}
	defer tx.Rollback()
	if _, e = tx.Exec("UPDATE threads SET muted=0 WHERE id IN (SELECT cid FROM muted_until WHERE until_ts<=?)", now); e != nil {
		return false
	}
	if _, e = tx.Exec("DELETE FROM muted_until WHERE until_ts<=?", now); e != nil {
		return false
	}
	return tx.Commit() == nil
}
