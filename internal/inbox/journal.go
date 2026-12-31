package inbox

import (
	"encoding/binary"
	"errors"
	"strings"
)

const (
	HistoryBytes int64 = 2 << 20
	MaxBody            = 64 << 10
	MaxExtra           = 65535
	MaxPayload         = 48 << 10
	headerBytes        = 40
)

var ErrTooLarge = errors.New("message exceeds RAM history limit")

// DeliveryStatus tracks monotonic message delivery state for outgoing and
// confirmed messages without losing pending/failed distinctions across reopen.
type DeliveryStatus string

const (
	StatusNone      DeliveryStatus = ""
	StatusPending   DeliveryStatus = "pending"
	StatusSent      DeliveryStatus = "sent"
	StatusDelivered DeliveryStatus = "delivered"
	StatusSeen      DeliveryStatus = "seen"
	StatusFailed    DeliveryStatus = "failed"
)

// StatusRank orders positive delivery progression: pending < sent < delivered < seen.
func StatusRank(s DeliveryStatus) int {
	switch s {
	case StatusPending:
		return 1
	case StatusSent:
		return 2
	case StatusDelivered:
		return 3
	case StatusSeen:
		return 4
	default:
		return 0
	}
}

// MergeStatus advances delivery state monotonically while allowing retry
// transitions out of failed -> pending/sent and pending -> failed.
func MergeStatus(current, incoming DeliveryStatus) DeliveryStatus {
	if incoming == StatusNone {
		return current
	}
	if current == StatusNone {
		return incoming
	}
	if incoming == StatusFailed {
		if StatusRank(current) >= StatusRank(StatusSent) {
			return current
		}
		return StatusFailed
	}
	if current == StatusFailed {
		return incoming
	}
	if StatusRank(incoming) >= StatusRank(current) {
		return incoming
	}
	return current
}

// StatusFromWire maps Zalo wire message status codes (compact-app-pc 1pet) to DeliveryStatus.
func StatusFromWire(code int, isSelf bool) DeliveryStatus {
	switch code {
	case -2, -7:
		return StatusFailed
	case 10:
		return StatusPending
	case 1:
		return StatusSent
	case 2:
		return StatusDelivered
	case 3: // MSG_SEEN, a peer read our outgoing message.
		return StatusSeen
	case 4: // MSG_READ, local read state also assigned to cloud history.
		if isSelf {
			return StatusSent
		}
		return StatusNone
	default:
		if isSelf {
			return StatusSent
		}
		return StatusNone
	}
}

func encodeStatusByte(s DeliveryStatus) byte {
	switch s {
	case StatusPending:
		return 1
	case StatusSent:
		return 2
	case StatusDelivered:
		return 3
	case StatusSeen:
		return 4
	case StatusFailed:
		return 5
	default:
		return 0
	}
}

func decodeStatusByte(b byte) DeliveryStatus {
	switch b {
	case 1:
		return StatusPending
	case 2:
		return StatusSent
	case 3:
		return StatusDelivered
	case 4:
		return StatusSeen
	case 5:
		return StatusFailed
	default:
		return StatusNone
	}
}

// Omit empty fields from encrypted history. Default JSON names preserve
// the ability to read older records that contained every field.
type Message struct {
	DeletedForMe bool `json:"-"`
	// Pending sends are view-only until a core receipt supplies a server ID.
	LocalID, SendState                     string         `json:"-"`
	LastPeerReaction                       string         `json:"-"`
	ReactionCount                          int            `json:"-"`
	ID, Sender, UID, ClientID, Text, Extra string         `json:",omitempty"`
	GlobalID, ThreadID                     string         `json:",omitempty"`
	Status                                 DeliveryStatus `json:",omitempty"`
	At                                     int64
	Self, Plain                            bool   `json:",omitempty"`
	Transient, Recalled, Expired           bool   `json:",omitempty"`
	SkipUnread                             bool   `json:",omitempty"`
	Expires                                int64  `json:",omitempty"`
	Image                                  int    `json:",omitempty"`
	Quote, Reaction, Thumb                 string `json:",omitempty"`
	Pinned                                 bool   `json:",omitempty"`
	TopicID                                string `json:",omitempty"`
}

// GlobalMsgID returns the explicit global message ID when distinct, else ID.
func (m Message) GlobalMsgID() string {
	if m.GlobalID != "" {
		return m.GlobalID
	}
	return m.ID
}

// EffectiveStatus returns Status if set, otherwise maps transient SendState labels.
func (m Message) EffectiveStatus() DeliveryStatus {
	if m.Status != StatusNone {
		return m.Status
	}
	switch strings.ToLower(strings.TrimSpace(m.SendState)) {
	case "pending", "đang gửi":
		return StatusPending
	case "sent", "đã gửi":
		return StatusSent
	case "delivered", "đã nhận":
		return StatusDelivered
	case "seen", "đã xem":
		return StatusSeen
	case "failed", "chưa gửi được", "gửi lỗi":
		return StatusFailed
	default:
		return StatusNone
	}
}

type journal struct {
	buf        []byte
	scratch    []byte // bounded, cleared after moving older RAM records
	end, limit int64
}

const initialJournalBytes int64 = 256 << 10

func memoryJournal() *journal {
	initCap := initialJournalBytes
	if initCap > HistoryBytes {
		initCap = HistoryBytes
	}
	return &journal{buf: make([]byte, initCap), limit: HistoryBytes}
}

const (
	extFlagExpired byte = 1 << iota
	extFlagStatus
	extFlagThreadID
	extFlagGlobalID
	extFlagSkipUnread
)

// Offsets are monotonic even at wrap. A per-conversation backlink avoids
// allocating an index entry for each message. Old offsets expire in place.
func (j *journal) append(slot int, prev int64, m Message) (int64, error) {
	if len(m.Extra) > MaxExtra || len(m.Thumb) > 2048 || len(m.Quote) > MaxPreview || len(m.Text) > MaxBody || len(m.ID) > 128 || len(m.Sender) > MaxPreview || len(m.UID) > 128 || len(m.ClientID) > 128 || len(m.ThreadID) > 128 || len(m.GlobalID) > 128 {
		return -1, ErrTooLarge
	}
	size := int64(headerBytes + len(m.Thumb) + len(m.Quote) + len(m.Text) + len(m.ID) + len(m.Sender) + len(m.UID) + len(m.ClientID))
	if len(m.Extra) > 0 {
		size += 2 + int64(len(m.Extra))
	}
	if m.Expires != 0 {
		size += 8
	}
	var ext byte
	if m.Expired {
		ext |= extFlagExpired
	}
	if m.SkipUnread {
		ext |= extFlagSkipUnread
	}
	statusByte := encodeStatusByte(m.Status)
	if statusByte != 0 {
		ext |= extFlagStatus
	}
	if m.ThreadID != "" {
		ext |= extFlagThreadID
	}
	if m.GlobalID != "" {
		ext |= extFlagGlobalID
	}
	if ext != 0 {
		size++
		if ext&extFlagStatus != 0 {
			size++
		}
		if ext&extFlagThreadID != 0 {
			size += 1 + int64(len(m.ThreadID))
		}
		if ext&extFlagGlobalID != 0 {
			size += 1 + int64(len(m.GlobalID))
		}
	}
	if size > j.limit {
		return -1, ErrTooLarge
	}
	off, h := j.reserve(size)
	le := binary.LittleEndian
	le.PutUint64(h, uint64(off))
	le.PutUint64(h[8:], uint64(prev))
	le.PutUint64(h[16:], uint64(m.At))
	le.PutUint32(h[24:], uint32(slot))
	le.PutUint32(h[28:], uint32(len(m.Text)))
	h[32], h[33], h[34], h[35], h[36] = 0, byte(len(m.ID)), byte(len(m.Sender)), byte(len(m.UID)), byte(len(m.ClientID))
	h[37] = byte(len(m.Quote))
	le.PutUint16(h[38:], uint16(len(m.Thumb)))
	if m.Self {
		h[32] |= 1
	}
	if m.Plain {
		h[32] |= 2
	}
	if m.Transient {
		h[32] |= 4
	}
	if m.Recalled {
		h[32] |= 8
	}
	p := headerBytes
	if m.Expires != 0 {
		h[32] |= 64
		le.PutUint64(h[p:], uint64(m.Expires))
		p += 8
	}
	if ext != 0 {
		h[32] |= 128
		h[p] = ext
		p++
		if ext&extFlagStatus != 0 {
			h[p] = statusByte
			p++
		}
		if ext&extFlagThreadID != 0 {
			h[p] = byte(len(m.ThreadID))
			p++
			p += copy(h[p:], m.ThreadID)
		}
		if ext&extFlagGlobalID != 0 {
			h[p] = byte(len(m.GlobalID))
			p++
			p += copy(h[p:], m.GlobalID)
		}
	}
	if m.Extra != "" {
		h[32] |= 16
		le.PutUint16(h[p:], uint16(len(m.Extra)))
		p += 2
		p += copy(h[p:], m.Extra)
	}
	for _, v := range []string{m.ID, m.Sender, m.UID, m.ClientID, m.Quote, m.Thumb, m.Text} {
		p += copy(h[p:], v)
	}
	return off, nil
}

// reserve is called only for validated sizes no larger than the ring.
// The returned record must be filled before the next write.
func (j *journal) reserve(size int64) (int64, []byte) {
	if pos := j.end % j.limit; pos+size > j.limit {
		j.end += j.limit - pos
	}
	off := j.end
	start := off % j.limit
	if need := start + size; need > int64(len(j.buf)) {
		newCap := int64(len(j.buf))
		if newCap < initialJournalBytes {
			newCap = initialJournalBytes
		}
		for newCap < need {
			newCap *= 2
		}
		if newCap > j.limit {
			newCap = j.limit
		}
		grown := make([]byte, newCap)
		copy(grown, j.buf)
		j.buf = grown
	}
	h := j.buf[start : start+size]
	j.end += size
	return off, h
}

// journalRecord borrows the ring only until the next write. A search for the
// insertion point needs the ID and timestamp, not copies of all message bodies.
type journalRecord struct {
	h, threadID, globalID, extra []byte
	off, prev, expires           int64
	payload                      int
	expired, skipUnread          bool
	evicted                      bool
	status                       DeliveryStatus
}

func (j *journal) nextRecord(slot int, off int64) (journalRecord, error) {
	le := binary.LittleEndian
	for off >= 0 {
		if off < j.end-j.limit || off >= j.end {
			return journalRecord{evicted: off < j.end-j.limit}, nil
		}
		pos := off % j.limit
		if pos >= int64(len(j.buf)) {
			return journalRecord{}, errors.New("invalid history cursor")
		}
		h := j.buf[pos:]
		if len(h) < headerBytes || int64(le.Uint64(h)) != off || int(le.Uint32(h[24:])) != slot {
			return journalRecord{}, errors.New("invalid history cursor")
		}
		n := int(le.Uint32(h[28:]))
		prev := int64(le.Uint64(h[8:]))
		if h[32]&32 != 0 {
			if prev >= off {
				return journalRecord{}, errors.New("invalid superseded cursor")
			}
			off = prev
			continue
		}
		p := headerBytes
		var expires int64
		if h[32]&64 != 0 {
			if len(h) < p+8 {
				return journalRecord{}, errors.New("invalid expiry")
			}
			expires = int64(le.Uint64(h[p:]))
			p += 8
		}
		var expired, skipUnread bool
		var status DeliveryStatus
		var threadID, globalID []byte
		if h[32]&128 != 0 {
			if len(h) < p+1 {
				return journalRecord{}, errors.New("invalid extended header")
			}
			ext := h[p]
			p++
			expired = ext&extFlagExpired != 0
			skipUnread = ext&extFlagSkipUnread != 0
			if ext&extFlagStatus != 0 {
				if len(h) < p+1 {
					return journalRecord{}, errors.New("invalid status")
				}
				status = decodeStatusByte(h[p])
				p++
			}
			if ext&extFlagThreadID != 0 {
				if len(h) < p+1 {
					return journalRecord{}, errors.New("invalid thread id")
				}
				sz := int(h[p])
				p++
				if sz > 128 || len(h) < p+sz {
					return journalRecord{}, errors.New("invalid thread id length")
				}
				threadID = h[p : p+sz]
				p += sz
			}
			if ext&extFlagGlobalID != 0 {
				if len(h) < p+1 {
					return journalRecord{}, errors.New("invalid global id")
				}
				sz := int(h[p])
				p++
				if sz > 128 || len(h) < p+sz {
					return journalRecord{}, errors.New("invalid global id length")
				}
				globalID = h[p : p+sz]
				p += sz
			}
		}
		var extra []byte
		if h[32]&16 != 0 {
			if len(h) < p+2 {
				return journalRecord{}, errors.New("invalid metadata")
			}
			sz := int(le.Uint16(h[p:]))
			p += 2
			if sz > MaxExtra || len(h) < p+sz {
				return journalRecord{}, errors.New("invalid metadata length")
			}
			extra = h[p : p+sz]
			p += sz
		}
		end := p + n + int(h[33]) + int(h[34]) + int(h[35]) + int(h[36]) + int(h[37]) + int(le.Uint16(h[38:]))
		if n < 0 || n > MaxBody || prev >= off || end > len(h) || int64(end) > j.end-off || int64(end) > j.limit {
			return journalRecord{}, errors.New("invalid history record")
		}

		return journalRecord{h: h[:end:end], threadID: threadID, globalID: globalID, extra: extra,
			off: off, prev: prev, expires: expires, payload: p, expired: expired, skipUnread: skipUnread, status: status}, nil
	}
	return journalRecord{}, nil
}

func (r journalRecord) message() Message {
	h, p, le := r.h, r.payload, binary.LittleEndian
	take := func(size int) string { v := string(h[p : p+size]); p += size; return v }
	return Message{
		Expires:    r.expires,
		Expired:    r.expired,
		SkipUnread: r.skipUnread,
		Status:     r.status,
		ThreadID:   string(r.threadID),
		GlobalID:   string(r.globalID),
		Extra:      string(r.extra),
		ID:         take(int(h[33])),
		Sender:     take(int(h[34])),
		UID:        take(int(h[35])),
		ClientID:   take(int(h[36])),
		Quote:      take(int(h[37])),
		Thumb:      take(int(le.Uint16(h[38:]))),
		Text:       take(int(le.Uint32(h[28:]))),
		At:         int64(le.Uint64(h[16:])),
		Self:       h[32]&1 != 0,
		Plain:      h[32]&2 != 0,
		Transient:  h[32]&4 != 0,
		Recalled:   h[32]&8 != 0,
	}
}

func (j *journal) page(slot int, off int64, limit int) ([]Message, int64, error) {
	page, next, _, err := j.pageBoundary(slot, off, limit)
	return page, next, err
}

func (j *journal) pageBoundary(slot int, off int64, limit int) ([]Message, int64, bool, error) {
	a := make([]Message, 0, limit)
	for len(a) < limit && off >= 0 {
		r, err := j.nextRecord(slot, off)
		if err != nil {
			return nil, -1, false, err
		}
		if r.h == nil {
			return a, -1, r.evicted, nil
		}
		a = append(a, r.message())
		off = r.prev
	}
	if off >= 0 && off < j.end-j.limit {
		return a, -1, true, nil
	}
	return a, off, false, nil
}
