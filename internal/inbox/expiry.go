package inbox

import (
	"encoding/binary"
	"github.com/kami2k1/zalo-api/event"
	"math"
	"time"
)

const expiredPreview = "Tin nhắn đã hết hạn"

// The desktop protocol carries timestamps and auto-delete TTLs in ms.
// An invalid expiration must never turn a temporary message into a permanent one.
func Expiry(at, ttl int64) int64 {
	if ttl == 0 {
		return 0
	}
	if at <= 0 || ttl < 0 || ttl > math.MaxInt64-at {
		return 1
	}
	return at + ttl
}
func (m *Message) Expire(now int64) bool {
	if m.Expires == 0 || m.Expires > now || m.Recalled {
		return false
	}
	m.Recall()
	m.Expired = true
	m.Text = expiredPreview
	m.Pinned = false
	m.TopicID = ""
	m.Transient = true
	return true
}

// SetWake registers an optional callback invoked whenever Store state changes.
// Callers use it to nudge an event-driven UI loop without polling.
func (s *Store) SetWake(fn func()) {
	if s == nil {
		return
	}
	if fn == nil {
		s.onWake.Store(nil)
		return
	}
	s.onWake.Store(&fn)
}

// NextExpiry returns the earliest pending preview expiry timestamp in Unix ms,
// or 0 when no expiring previews are tracked. Lock-free and allocation-free.
func (s *Store) NextExpiry() int64 {
	if s == nil {
		return 0
	}
	return s.nextExpiry.Load()
}

func (s *Store) recordExpiry(ts int64) {
	if ts <= 0 {
		return
	}
	for {
		cur := s.nextExpiry.Load()
		if cur != 0 && cur <= ts {
			return
		}
		if s.nextExpiry.CompareAndSwap(cur, ts) {
			return
		}
	}
}

func (s *Store) ExpirePreviews(now int64) bool {
	next := s.nextExpiry.Load()
	if next == 0 || now < next {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next = s.nextExpiry.Load()
	if next == 0 || now < next {
		return false
	}
	var minNext int64
	changed := false
	for j := range s.groups {
		g := &s.groups[j]
		if g.previewEnd == 0 {
			continue
		}
		if g.previewEnd <= now {
			g.previewEnd = 0
			g.Preview = expiredPreview
			changed = true
		} else if minNext == 0 || g.previewEnd < minNext {
			minNext = g.previewEnd
		}
	}
	s.nextExpiry.Store(minNext)
	if changed {
		s.change()
	}
	return changed
}

// Receipts contain an ID but do not establish TTL, E2EE or attachment data.
// Keep this optimistic copy in RAM only. A full event can replace it once.
func (s *Store) Echo(v event.GroupMessage) {
	v.IsSelf = true
	s.add(v, true, true)
}
func (j *journal) supersede(slot int, off int64) {
	if off < 0 || off < j.end-j.limit || off >= j.end {
		return
	}
	pos := off % j.limit
	if pos >= int64(len(j.buf)) {
		return
	}
	h := j.buf[pos:]
	le := binary.LittleEndian
	if len(h) >= headerBytes && int64(le.Uint64(h)) == off && int(le.Uint32(h[24:])) == slot {
		h[32] |= 32
	}
}
func expirePage(page []Message) {
	var now int64
	for j := range page {
		if page[j].Expires == 0 {
			continue
		}
		if now == 0 {
			now = time.Now().UnixMilli()
		}
		page[j].Expire(now)
	}
}
