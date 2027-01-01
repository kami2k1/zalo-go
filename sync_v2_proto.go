package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/kami2k1/zalo-api/model"
	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/encoding/protowire"
	"zalo-go/internal/inbox"
)

// Upstream proto.Sync2.Shared.PlatformType (shared-worker.js module N3ek).
const (
	Sync2PlatformUnspecified int32 = 0
	Sync2PlatformMobile      int32 = 1
	Sync2PlatformWeb         int32 = 2
	Sync2PlatformPC          int32 = 3
	Sync2PlatformSystem      int32 = 4
)

// Upstream proto.Sync2.Conversation.ConvType (shared-worker.js module Ho1Y).
const (
	Sync2ConvTypeUnspecified int32 = 0
	Sync2ConvTypeOneOne      int32 = 1
	Sync2ConvTypeGroup       int32 = 2
)

// Upstream proto.Sync2.Message.MessageStatus (shared-worker.js module 1y5R).
const (
	Sync2MsgStatusUnspecified int32 = 0
	Sync2MsgStatusFail        int32 = 1
	Sync2MsgStatusSending     int32 = 2
	Sync2MsgStatusSent        int32 = 3
	Sync2MsgStatusReceived    int32 = 4
	Sync2MsgStatusSeen        int32 = 5
)

// Upstream Sync2 message type integer codes (shared-worker.js@210009, enum xi & map Bi).
const (
	Sync2MsgTypeText         int32 = 0
	Sync2MsgTypeDoodle       int32 = 2
	Sync2MsgTypePhoto        int32 = 3
	Sync2MsgTypePhotoV2Alt   int32 = 4
	Sync2MsgTypeVoice        int32 = 6
	Sync2MsgTypeSticker      int32 = 10
	Sync2MsgTypeContact      int32 = 12
	Sync2MsgTypeOA           int32 = 15
	Sync2MsgTypeLocation     int32 = 18
	Sync2MsgTypeVideo        int32 = 19
	Sync2MsgTypeChatInfo     int32 = 20
	Sync2MsgTypeECard        int32 = 21
	Sync2MsgTypeFile         int32 = 22
	Sync2MsgTypeGift         int32 = 23
	Sync2MsgTypeWebcontent   int32 = 24
	Sync2MsgTypeVideoLive    int32 = 25
	Sync2MsgTypePoll         int32 = 26
	Sync2MsgTypePhotoV2      int32 = 31
	Sync2MsgTypeChatDelete   int32 = 33
	Sync2MsgTypeUndo         int32 = 36
	Sync2MsgTypeWebcontentV2 int32 = 53
)

// MaxSyncV2DecompressedBytes caps a single Zstd-decompressed Sync V2 frame to
// protect against malformed/zip-bomb payloads while comfortably handling 2000-msg batches.
const MaxSyncV2DecompressedBytes = 64 << 20 // 64 MiB per frame

// Sync2ConversationChunk mirrors proto.Sync2.Conversation.SyncChunk (shared-worker.js module Ho1Y).
type Sync2ConversationChunk struct {
	Platform      int32
	Conversations []Sync2Conversation
}

// Sync2Conversation mirrors proto.Sync2.Conversation.Conversation (module Ho1Y).
type Sync2Conversation struct {
	ConvID        string
	ConvType      int32
	RespondedByMe bool
	LastTS        uint64
	LastGlobalID  string
	LastClientID  uint64
}

// PartitionKey formats the upstream Sync V2 message query partition string
// (default-login-...js module aSMs: `${isGroup ? "group" : "oneone"}/${id}`).
func (c Sync2Conversation) PartitionKey() string {
	id := strings.TrimSpace(c.ConvID)
	if id == "" {
		return ""
	}
	if strings.HasPrefix(id, "group/") || strings.HasPrefix(id, "oneone/") {
		return id
	}
	// Conversation metadata already supplies the type. Every byte of the
	// global ID belongs to the partition, including a leading g or u.
	if c.ConvType == Sync2ConvTypeGroup {
		return "group/" + id
	}
	return "oneone/" + id
}

// Sync2MessageChunk mirrors proto.Sync2.Message.SyncChunk (shared-worker.js module 1y5R).
type Sync2MessageChunk struct {
	Platform   int32
	Partitions []Sync2Partition
}

// Sync2Partition mirrors proto.Sync2.Message.Partition (module 1y5R).
type Sync2Partition struct {
	ID       string
	Messages []Sync2Message
}

// Sync2Message mirrors proto.Sync2.Message.Message (module 1y5R).
type Sync2Message struct {
	SenderID  string
	ClientID  uint64
	MsgStatus int32
	MsgType   int32
	Timestamp uint64
	GlobalID  string
	Content   string
	Meta      *Sync2MetaData
}

// Sync2MetaData mirrors proto.Sync2.Message.MetaData (module 1y5R).
type Sync2MetaData struct {
	Attachs   []Sync2Attach
	Mentions  []Sync2Mention
	Reference *Sync2Reference
	Quote     *Sync2Quote
	Property  *Sync2Properties
	TTL       *uint64
}

// Sync2Attach mirrors proto.Sync2.Message.Attach (module 1y5R).
type Sync2Attach struct {
	Type         *string
	ExtInfo      *string
	Action       *string
	Params       *string
	Title        *string
	Href         *string
	Thumb        *string
	Description  *string
	CatID        *int32
	ID           *int32
	ChildNumber  *int32
	Remains      *string
	ZInstantData *string
	ZInstantMsg  *string
}

// Sync2Mention mirrors proto.Sync2.Message.Mention (module 1y5R).
type Sync2Mention struct {
	UID  string
	Pos  int32
	Len  int32
	Type int32
}

// Sync2Reference mirrors proto.Sync2.Message.Reference (module 1y5R).
type Sync2Reference struct {
	Type int32
	Data string
}

// Sync2Quote mirrors proto.Sync2.Message.Quote (module 1y5R).
type Sync2Quote struct {
	Attach       string
	OwnerID      string
	TS           int64
	FromD        string
	CliMsgID     uint64
	GlobalMsgID  string
	Msg          string
	CliMsgType   int32
	TTL          *uint64
	PartialQuote *string
}

// Sync2Properties mirrors proto.Sync2.Message.Properties (module 1y5R).
type Sync2Properties struct {
	Size    *int32
	Color   *int32
	Type    *int32
	SubType *int32
	Ext     *string
}

// PackSyncV2Frames encodes one or more encrypted Sync V2 frames using Real Zalo PC's
// exact 4-byte little-endian length-prefixed framing (shared-worker.js class Vl).
func PackSyncV2Frames(frames ...[]byte) []byte {
	total := 0
	for _, f := range frames {
		total += 4 + len(f)
	}
	out := make([]byte, 0, total)
	var hdr [4]byte
	for _, f := range frames {
		binary.LittleEndian.PutUint32(hdr[:], uint32(len(f)))
		out = append(out, hdr[:]...)
		out = append(out, f...)
	}
	return out
}

// SplitSyncV2Frames parses Real Zalo PC's length-prefixed `msgUrl` blob
// (`[uint32LE len][ciphertext bytes]...`, shared-worker.js class Vl).
func SplitSyncV2Frames(blob []byte) ([][]byte, error) {
	if len(blob) < 4 {
		return nil, fmt.Errorf("sync v2 frame stream too short (%d bytes)", len(blob))
	}
	var frames [][]byte
	off := 0
	for off < len(blob) {
		if off+4 > len(blob) {
			return nil, fmt.Errorf("sync v2 truncated frame header at offset %d", off)
		}
		frameLen := int(binary.LittleEndian.Uint32(blob[off : off+4]))
		off += 4
		if frameLen <= 0 || off+frameLen > len(blob) {
			return nil, fmt.Errorf("sync v2 invalid frame length %d at offset %d (blob=%d)", frameLen, off-4, len(blob))
		}
		frame := make([]byte, frameLen)
		copy(frame, blob[off:off+frameLen])
		frames = append(frames, frame)
		off += frameLen
	}
	return frames, nil
}

// CompressSyncV2Zstd compresses serialized Sync2 Protobuf bytes with standard Zstandard.
func CompressSyncV2Zstd(plain []byte) ([]byte, error) {
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		return nil, err
	}
	defer enc.Close()
	return enc.EncodeAll(plain, make([]byte, 0, len(plain))), nil
}

// DecompressSyncV2Zstd decompresses a Zstandard Sync V2 frame with an explicit
// upper bound (default MaxSyncV2DecompressedBytes) to guard against zip bombs.
func DecompressSyncV2Zstd(compressed []byte, maxBytes int) ([]byte, error) {
	if len(compressed) == 0 {
		return nil, errors.New("sync v2 zstd: empty input")
	}
	if maxBytes <= 0 {
		maxBytes = MaxSyncV2DecompressedBytes
	}
	dec, err := zstd.NewReader(bytes.NewReader(compressed),
		zstd.WithDecoderMaxMemory(uint64(maxBytes)),
		zstd.WithDecoderConcurrency(1),
	)
	if err != nil {
		return nil, fmt.Errorf("sync v2 zstd init: %w", err)
	}
	defer dec.Close()
	out, err := io.ReadAll(io.LimitReader(dec, int64(maxBytes)+1))
	if err != nil {
		return nil, fmt.Errorf("sync v2 zstd decompress: %w", err)
	}
	if len(out) > maxBytes {
		return nil, fmt.Errorf("sync v2 zstd output exceeds %d byte safety limit", maxBytes)
	}
	return out, nil
}

// MarshalSync2ConversationChunk serializes proto.Sync2.Conversation.SyncChunk (Ho1Y).
func MarshalSync2ConversationChunk(c Sync2ConversationChunk) []byte {
	var b []byte
	if c.Platform != 0 {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(c.Platform))
	}
	for _, conv := range c.Conversations {
		sub := marshalSync2Conversation(conv)
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	return b
}

func marshalSync2Conversation(c Sync2Conversation) []byte {
	var b []byte
	if c.ConvID != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, c.ConvID)
	}
	if c.ConvType != 0 {
		b = protowire.AppendTag(b, 2, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(c.ConvType))
	}
	if c.RespondedByMe {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, 1)
	}
	if c.LastTS != 0 {
		b = protowire.AppendTag(b, 4, protowire.VarintType)
		b = protowire.AppendVarint(b, c.LastTS)
	}
	if c.LastGlobalID != "" && c.LastGlobalID != "0" {
		if v, err := strconv.ParseUint(c.LastGlobalID, 10, 64); err == nil && v != 0 {
			b = protowire.AppendTag(b, 5, protowire.VarintType)
			b = protowire.AppendVarint(b, v)
		}
	}
	if c.LastClientID != 0 {
		b = protowire.AppendTag(b, 6, protowire.VarintType)
		b = protowire.AppendVarint(b, c.LastClientID)
	}
	return b
}

// UnmarshalSync2ConversationChunk decodes proto.Sync2.Conversation.SyncChunk (Ho1Y).
func UnmarshalSync2ConversationChunk(data []byte) (Sync2ConversationChunk, error) {
	var out Sync2ConversationChunk
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, fmt.Errorf("sync2 conv chunk tag: %w", protowire.ParseError(n))
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Platform = int32(v)
			data = data[m:]
		case num == 2 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			conv, err := unmarshalSync2Conversation(raw)
			if err != nil {
				return out, err
			}
			out.Conversations = append(out.Conversations, conv)
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Conversation(data []byte) (Sync2Conversation, error) {
	out := Sync2Conversation{LastGlobalID: "0"}
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.ConvID = s
			data = data[m:]
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.ConvType = int32(v)
			data = data[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.RespondedByMe = v != 0
			data = data[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.LastTS = v
			data = data[m:]
		case num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.LastGlobalID = strconv.FormatUint(v, 10)
			data = data[m:]
		case num == 6 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.LastClientID = v
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

// MarshalSync2MessageChunk serializes proto.Sync2.Message.SyncChunk (module 1y5R).
func MarshalSync2MessageChunk(c Sync2MessageChunk) []byte {
	var b []byte
	if c.Platform != 0 {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(c.Platform))
	}
	for _, p := range c.Partitions {
		sub := marshalSync2Partition(p)
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	return b
}

func marshalSync2Partition(p Sync2Partition) []byte {
	var b []byte
	if p.ID != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, p.ID)
	}
	for _, msg := range p.Messages {
		sub := marshalSync2Message(msg)
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	return b
}

func marshalSync2Message(m Sync2Message) []byte {
	var b []byte
	if m.SenderID != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, m.SenderID)
	}
	if m.ClientID != 0 {
		b = protowire.AppendTag(b, 2, protowire.VarintType)
		b = protowire.AppendVarint(b, m.ClientID)
	}
	if m.MsgStatus != 0 {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(m.MsgStatus))
	}
	if m.MsgType != 0 {
		b = protowire.AppendTag(b, 4, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(m.MsgType)))
	}
	if m.Timestamp != 0 {
		b = protowire.AppendTag(b, 5, protowire.VarintType)
		b = protowire.AppendVarint(b, m.Timestamp)
	}
	if m.GlobalID != "" && m.GlobalID != "0" {
		if v, err := strconv.ParseInt(m.GlobalID, 10, 64); err == nil && v != 0 {
			b = protowire.AppendTag(b, 6, protowire.VarintType)
			b = protowire.AppendVarint(b, uint64(v))
		}
	}
	if m.Content != "" {
		b = protowire.AppendTag(b, 7, protowire.BytesType)
		b = protowire.AppendString(b, m.Content)
	}
	if m.Meta != nil {
		sub := marshalSync2MetaData(*m.Meta)
		b = protowire.AppendTag(b, 8, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	return b
}

func marshalSync2MetaData(md Sync2MetaData) []byte {
	var b []byte
	for _, a := range md.Attachs {
		sub := marshalSync2Attach(a)
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	for _, mn := range md.Mentions {
		sub := marshalSync2Mention(mn)
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	if md.Reference != nil {
		sub := marshalSync2Reference(*md.Reference)
		b = protowire.AppendTag(b, 3, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	if md.Quote != nil {
		sub := marshalSync2Quote(*md.Quote)
		b = protowire.AppendTag(b, 4, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	if md.Property != nil {
		sub := marshalSync2Properties(*md.Property)
		b = protowire.AppendTag(b, 5, protowire.BytesType)
		b = protowire.AppendBytes(b, sub)
	}
	if md.TTL != nil {
		b = protowire.AppendTag(b, 6, protowire.VarintType)
		b = protowire.AppendVarint(b, *md.TTL)
	}
	return b
}

func marshalSync2Attach(a Sync2Attach) []byte {
	var b []byte
	appendOptStr := func(num protowire.Number, s *string) {
		if s != nil {
			b = protowire.AppendTag(b, num, protowire.BytesType)
			b = protowire.AppendString(b, *s)
		}
	}
	appendOptI32 := func(num protowire.Number, v *int32) {
		if v != nil {
			b = protowire.AppendTag(b, num, protowire.VarintType)
			b = protowire.AppendVarint(b, uint64(int64(*v)))
		}
	}
	appendOptStr(1, a.Type)
	appendOptStr(2, a.ExtInfo)
	appendOptStr(3, a.Action)
	appendOptStr(4, a.Params)
	appendOptStr(5, a.Title)
	appendOptStr(6, a.Href)
	appendOptStr(7, a.Thumb)
	appendOptStr(8, a.Description)
	appendOptI32(9, a.CatID)
	appendOptI32(10, a.ID)
	appendOptI32(11, a.ChildNumber)
	appendOptStr(12, a.Remains)
	appendOptStr(13, a.ZInstantData)
	appendOptStr(14, a.ZInstantMsg)
	return b
}

func marshalSync2Mention(m Sync2Mention) []byte {
	var b []byte
	if m.UID != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, m.UID)
	}
	if m.Pos != 0 {
		b = protowire.AppendTag(b, 2, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(m.Pos)))
	}
	if m.Len != 0 {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(m.Len)))
	}
	if m.Type != 0 {
		b = protowire.AppendTag(b, 4, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(m.Type)))
	}
	return b
}

func marshalSync2Reference(r Sync2Reference) []byte {
	var b []byte
	if r.Type != 0 {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(r.Type)))
	}
	if r.Data != "" {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, r.Data)
	}
	return b
}

func marshalSync2Quote(q Sync2Quote) []byte {
	var b []byte
	if q.Attach != "" {
		b = protowire.AppendTag(b, 1, protowire.BytesType)
		b = protowire.AppendString(b, q.Attach)
	}
	if q.OwnerID != "" {
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, q.OwnerID)
	}
	if q.TS != 0 {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(q.TS))
	}
	if q.FromD != "" {
		b = protowire.AppendTag(b, 4, protowire.BytesType)
		b = protowire.AppendString(b, q.FromD)
	}
	if q.CliMsgID != 0 {
		b = protowire.AppendTag(b, 5, protowire.VarintType)
		b = protowire.AppendVarint(b, q.CliMsgID)
	}
	if q.GlobalMsgID != "" && q.GlobalMsgID != "0" {
		if v, err := strconv.ParseUint(q.GlobalMsgID, 10, 64); err == nil && v != 0 {
			b = protowire.AppendTag(b, 6, protowire.VarintType)
			b = protowire.AppendVarint(b, v)
		}
	}
	if q.Msg != "" {
		b = protowire.AppendTag(b, 7, protowire.BytesType)
		b = protowire.AppendString(b, q.Msg)
	}
	if q.CliMsgType != 0 {
		b = protowire.AppendTag(b, 8, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(q.CliMsgType)))
	}
	if q.TTL != nil {
		b = protowire.AppendTag(b, 9, protowire.VarintType)
		b = protowire.AppendVarint(b, *q.TTL)
	}
	if q.PartialQuote != nil {
		b = protowire.AppendTag(b, 10, protowire.BytesType)
		b = protowire.AppendString(b, *q.PartialQuote)
	}
	return b
}

func marshalSync2Properties(p Sync2Properties) []byte {
	var b []byte
	if p.Size != nil {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(*p.Size)))
	}
	if p.Color != nil {
		b = protowire.AppendTag(b, 2, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(*p.Color)))
	}
	if p.Type != nil {
		b = protowire.AppendTag(b, 3, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(*p.Type)))
	}
	if p.SubType != nil {
		b = protowire.AppendTag(b, 4, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(int64(*p.SubType)))
	}
	if p.Ext != nil {
		b = protowire.AppendTag(b, 5, protowire.BytesType)
		b = protowire.AppendString(b, *p.Ext)
	}
	return b
}

// UnmarshalSync2MessageChunk decodes proto.Sync2.Message.SyncChunk (module 1y5R).
func UnmarshalSync2MessageChunk(data []byte) (Sync2MessageChunk, error) {
	var out Sync2MessageChunk
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, fmt.Errorf("sync2 msg chunk tag: %w", protowire.ParseError(n))
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Platform = int32(v)
			data = data[m:]
		case num == 2 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			part, err := unmarshalSync2Partition(raw)
			if err != nil {
				return out, err
			}
			out.Partitions = append(out.Partitions, part)
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Partition(data []byte) (Sync2Partition, error) {
	var out Sync2Partition
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.ID = s
			data = data[m:]
		case num == 2 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			msg, err := unmarshalSync2Message(raw)
			if err != nil {
				return out, err
			}
			out.Messages = append(out.Messages, msg)
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Message(data []byte) (Sync2Message, error) {
	out := Sync2Message{GlobalID: "0"}
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.SenderID = s
			data = data[m:]
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.ClientID = v
			data = data[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.MsgStatus = int32(v)
			data = data[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.MsgType = int32(v)
			data = data[m:]
		case num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Timestamp = v
			data = data[m:]
		case num == 6 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.GlobalID = strconv.FormatInt(int64(v), 10)
			data = data[m:]
		case num == 7 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Content = s
			data = data[m:]
		case num == 8 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			md, err := unmarshalSync2MetaData(raw)
			if err != nil {
				return out, err
			}
			out.Meta = &md
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2MetaData(data []byte) (Sync2MetaData, error) {
	var out Sync2MetaData
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			a, err := unmarshalSync2Attach(raw)
			if err != nil {
				return out, err
			}
			out.Attachs = append(out.Attachs, a)
			data = data[m:]
		case num == 2 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			mn, err := unmarshalSync2Mention(raw)
			if err != nil {
				return out, err
			}
			out.Mentions = append(out.Mentions, mn)
			data = data[m:]
		case num == 3 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			ref, err := unmarshalSync2Reference(raw)
			if err != nil {
				return out, err
			}
			out.Reference = &ref
			data = data[m:]
		case num == 4 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			q, err := unmarshalSync2Quote(raw)
			if err != nil {
				return out, err
			}
			out.Quote = &q
			data = data[m:]
		case num == 5 && typ == protowire.BytesType:
			raw, m := protowire.ConsumeBytes(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			p, err := unmarshalSync2Properties(raw)
			if err != nil {
				return out, err
			}
			out.Property = &p
			data = data[m:]
		case num == 6 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.TTL = &v
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Attach(data []byte) (Sync2Attach, error) {
	var out Sync2Attach
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		readStr := func(dst **string) error {
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return protowire.ParseError(m)
			}
			*dst = &s
			data = data[m:]
			return nil
		}
		readI32 := func(dst **int32) error {
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return protowire.ParseError(m)
			}
			val := int32(v)
			*dst = &val
			data = data[m:]
			return nil
		}
		switch {
		case num == 1 && typ == protowire.BytesType:
			if err := readStr(&out.Type); err != nil {
				return out, err
			}
		case num == 2 && typ == protowire.BytesType:
			if err := readStr(&out.ExtInfo); err != nil {
				return out, err
			}
		case num == 3 && typ == protowire.BytesType:
			if err := readStr(&out.Action); err != nil {
				return out, err
			}
		case num == 4 && typ == protowire.BytesType:
			if err := readStr(&out.Params); err != nil {
				return out, err
			}
		case num == 5 && typ == protowire.BytesType:
			if err := readStr(&out.Title); err != nil {
				return out, err
			}
		case num == 6 && typ == protowire.BytesType:
			if err := readStr(&out.Href); err != nil {
				return out, err
			}
		case num == 7 && typ == protowire.BytesType:
			if err := readStr(&out.Thumb); err != nil {
				return out, err
			}
		case num == 8 && typ == protowire.BytesType:
			if err := readStr(&out.Description); err != nil {
				return out, err
			}
		case num == 9 && typ == protowire.VarintType:
			if err := readI32(&out.CatID); err != nil {
				return out, err
			}
		case num == 10 && typ == protowire.VarintType:
			if err := readI32(&out.ID); err != nil {
				return out, err
			}
		case num == 11 && typ == protowire.VarintType:
			if err := readI32(&out.ChildNumber); err != nil {
				return out, err
			}
		case num == 12 && typ == protowire.BytesType:
			if err := readStr(&out.Remains); err != nil {
				return out, err
			}
		case num == 13 && typ == protowire.BytesType:
			if err := readStr(&out.ZInstantData); err != nil {
				return out, err
			}
		case num == 14 && typ == protowire.BytesType:
			if err := readStr(&out.ZInstantMsg); err != nil {
				return out, err
			}
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Mention(data []byte) (Sync2Mention, error) {
	var out Sync2Mention
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.UID = s
			data = data[m:]
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Pos = int32(v)
			data = data[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Len = int32(v)
			data = data[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Type = int32(v)
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Reference(data []byte) (Sync2Reference, error) {
	var out Sync2Reference
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Type = int32(v)
			data = data[m:]
		case num == 2 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Data = s
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Quote(data []byte) (Sync2Quote, error) {
	out := Sync2Quote{GlobalMsgID: "0"}
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Attach = s
			data = data[m:]
		case num == 2 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.OwnerID = s
			data = data[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.TS = int64(v)
			data = data[m:]
		case num == 4 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.FromD = s
			data = data[m:]
		case num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.CliMsgID = v
			data = data[m:]
		case num == 6 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.GlobalMsgID = strconv.FormatUint(v, 10)
			data = data[m:]
		case num == 7 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Msg = s
			data = data[m:]
		case num == 8 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.CliMsgType = int32(v)
			data = data[m:]
		case num == 9 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.TTL = &v
			data = data[m:]
		case num == 10 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.PartialQuote = &s
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

func unmarshalSync2Properties(data []byte) (Sync2Properties, error) {
	var out Sync2Properties
	for len(data) > 0 {
		num, typ, n := protowire.ConsumeTag(data)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		data = data[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			val := int32(v)
			out.Size = &val
			data = data[m:]
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			val := int32(v)
			out.Color = &val
			data = data[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			val := int32(v)
			out.Type = &val
			data = data[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			val := int32(v)
			out.SubType = &val
			data = data[m:]
		case num == 5 && typ == protowire.BytesType:
			s, m := protowire.ConsumeString(data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			out.Ext = &s
			data = data[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, data)
			if m < 0 {
				return out, protowire.ParseError(m)
			}
			data = data[m:]
		}
	}
	return out, nil
}

// Sync2MsgTypeToWire maps Real Zalo PC Sync2 integer msgType codes
// (shared-worker.js@210009, map Bi) to Zalo server message type strings.
func Sync2MsgTypeToWire(code int32) model.MsgType {
	switch code {
	case Sync2MsgTypeText, Sync2MsgTypeChatInfo:
		return model.MsgTypeText
	case Sync2MsgTypeDoodle:
		return model.MsgTypeDoodle
	case Sync2MsgTypePhoto, Sync2MsgTypePhotoV2Alt, Sync2MsgTypePhotoV2:
		return model.MsgTypePhoto
	case Sync2MsgTypeVoice:
		return model.MsgTypeVoice
	case Sync2MsgTypeSticker:
		return model.MsgTypeSticker
	case Sync2MsgTypeContact:
		return model.MsgTypeContact
	case Sync2MsgTypeOA:
		return model.MsgTypeOA
	case Sync2MsgTypeLocation:
		return model.MsgTypeLocation
	case Sync2MsgTypeVideo:
		return model.MsgTypeVideo
	case Sync2MsgTypeECard:
		return model.MsgType("chat.ecard")
	case Sync2MsgTypeFile:
		return model.MsgTypeFile
	case Sync2MsgTypeGift:
		return model.MsgTypeGIF
	case Sync2MsgTypeWebcontent:
		return model.MsgType("chat.webcontent")
	case Sync2MsgTypeWebcontentV2:
		return model.MsgType("chat.webcontent.v2")
	case Sync2MsgTypeVideoLive:
		return model.MsgType("chat.video.live.msg")
	case Sync2MsgTypePoll:
		return model.MsgType("group.poll")
	case Sync2MsgTypeChatDelete:
		return model.MsgType("chat.delete")
	case Sync2MsgTypeUndo:
		return model.MsgTypeUndo
	default:
		return model.MsgTypeText
	}
}

// The phone's protobuf state belongs to the source device. The PC importer
// normalizes an outbound archive row to MSG_DELIVERED and an inbound row
// to MSG_READ. A peer receipt can advance delivery later.
func sync2DeliveryStatus(isSelf bool) inbox.DeliveryStatus {
	if isSelf {
		return inbox.StatusDelivered
	}
	return inbox.StatusNone
}

func optStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ParseSync2PartitionID removes one namespace only. The bare g/u prefixes
// are legacy alternatives to group/ and oneone/, never a second prefix.
func ParseSync2PartitionID(part string) (rawID string, isGroup bool) {
	s := strings.TrimSpace(part)
	switch {
	case strings.HasPrefix(s, "group/"):
		return strings.TrimPrefix(s, "group/"), true
	case strings.HasPrefix(s, "oneone/"):
		return strings.TrimPrefix(s, "oneone/"), false
	case strings.HasPrefix(s, "g"):
		return strings.TrimPrefix(s, "g"), true
	case strings.HasPrefix(s, "u"):
		return strings.TrimPrefix(s, "u"), false
	default:
		return s, false
	}
}

// Sync2MessageChunkToTransferEntries converts a decoded proto.Sync2.Message.SyncChunk
// into normalized TransferMessageEntry rows ready for transactional SQLite archive import.
// globalToPC maps globalNoisedId -> PC-noised ID when resolved via ProfileService.DecryptGID.
func Sync2MessageChunkToTransferEntries(chunk Sync2MessageChunk, selfID, rawUIN model.ID, globalToPC map[string]model.ID) []TransferMessageEntry {
	resolveID := func(raw string, isGroup bool) model.ID {
		s := strings.TrimSpace(raw)
		if s == "" || s == "0" || s == "-1" {
			return model.ID(s)
		}
		if globalToPC != nil {
			if isGroup {
				if pcID, ok := globalToPC["group/"+s]; ok && validID(pcID) {
					return pcID
				}
			} else if pcID, ok := globalToPC[s]; ok && validID(pcID) {
				return pcID
			}
		}
		return model.ID(s)
	}

	var entries []TransferMessageEntry
	for _, part := range chunk.Partitions {
		rawConv, isGroup := ParseSync2PartitionID(part.ID)
		if rawConv == "" {
			continue
		}
		pcConv := resolveID(rawConv, isGroup)
		if !isGroup {
			if peer := globalToPC["oneone/"+rawConv]; validID(peer) {
				pcConv = peer
			}
		}
		var threadID model.ID
		if isGroup {
			// Inactive groups have no trusted local destination. Their
			// opaque IDs cannot be used as desktop thread keys.
			if !validID(pcConv) {
				continue
			}
			threadID = pcConv
		} else {
			if !validID(pcConv) {
				continue
			}
			threadID = "u" + pcConv
		}

		var run sync2PendingIDs
		for i, m := range part.Messages {
			msgID := strings.TrimSpace(m.GlobalID)
			cliID := ""
			if m.ClientID != 0 {
				cliID = strconv.FormatUint(m.ClientID, 10)
			}
			previousID := ""
			if !sync2PositiveID(msgID) {
				previousID = msgID
				if previousID == "" || previousID == "0" {
					previousID = cliID
					if previousID == "" {
						previousID = "0"
					}
				}
				msgID = run.id(part.Messages, i)
				if msgID == "" {
					continue
				}
			}

			pcSender := resolveID(m.SenderID, false)
			isSelf := pcSender == "0" || (!selfID.IsEmpty() && pcSender == selfID) || (!rawUIN.IsEmpty() && model.ID(m.SenderID) == rawUIN)
			if isSelf && !selfID.IsEmpty() {
				pcSender = selfID
			}

			wireType := Sync2MsgTypeToWire(m.MsgType)
			text := m.Content
			thumb := ""
			var extra inbox.Extra
			var ttl int64

			if m.Meta != nil {
				if m.Meta.TTL != nil && *m.Meta.TTL > 0 {
					ttl = int64(*m.Meta.TTL)
				}
				if len(m.Meta.Attachs) > 0 {
					att := m.Meta.Attachs[0]
					href := optStr(att.Href)
					thumb = optStr(att.Thumb)
					title := optStr(att.Title)
					desc := optStr(att.Description)
					if text == "" {
						text = firstTransferNonEmpty(title, desc)
					}
					extra.Version = 1
					extra.Type = wireType
					if strings.HasPrefix(href, "https://") {
						extra.URL = href
					}
					payloadObj := map[string]any{}
					if v := optStr(att.Action); v != "" {
						payloadObj["action"] = v
					}
					if v := optStr(att.Params); v != "" {
						payloadObj["params"] = v
					}
					if wireType == inbox.MsgTypeZinstantV2 || wireType == inbox.MsgTypeZinstant {
						if v := optStr(att.ZInstantMsg); v != "" {
							payloadObj["zinstant_msg"] = v
						}
						if v := optStr(att.ZInstantData); v != "" {
							payloadObj["zinstant_data"] = v
						}
					}
					if title != "" {
						payloadObj["title"] = title
					}
					if href != "" {
						payloadObj["href"] = href
					}
					if thumb != "" {
						payloadObj["thumb"] = thumb
					}
					if desc != "" {
						payloadObj["description"] = desc
					}
					if v := optStr(att.Type); v != "" {
						payloadObj["type"] = v
					}
					if att.ID != nil && *att.ID != 0 {
						payloadObj["id"] = *att.ID
					}
					if att.CatID != nil && *att.CatID != 0 {
						payloadObj["catId"] = *att.CatID
					}
					if len(payloadObj) > 0 {
						if b, err := json.Marshal(payloadObj); err == nil {
							if wireType == model.MsgTypePhoto && len(b) > inbox.MaxPayload {
								compact, hidden := compactSync2Photo(att)
								if hidden {
									// A partial import must not re-create a hidden photo
									// or turn an attachment flag into a server recall.
									continue
								}
								if compact != nil {
									b = compact
								}
							}
							extra.Payload = b
							if wireType == inbox.MsgTypeZinstantV2 || wireType == inbox.MsgTypeZinstant {
								text, _ = inbox.Content(model.Message{MsgType: wireType, Content: m.Content, RawContent: b})
							}
						}
					}
				}
				if len(m.Meta.Mentions) > 0 {
					extra.Version = 1
					for _, mn := range m.Meta.Mentions {
						uid := model.ID(mn.UID)
						if mn.UID != "-1" {
							uid = resolveID(mn.UID, false)
						}
						extra.Mentions = append(extra.Mentions, model.Mention{
							UID:    uid,
							Offset: int(mn.Pos),
							Length: int(mn.Len),
							Type:   int(mn.Type),
						})
					}
				}
				// A reply can outlive its quote. The archive and its backups
				// cannot expire nested quotes, so keep only permanent ones.
				if q := m.Meta.Quote; q != nil && (q.TTL == nil || *q.TTL == 0) {
					owner := resolveID(q.OwnerID, false)
					extra.Version = 1
					extra.QuoteID = q.GlobalMsgID
					extra.Quote = &model.QuoteData{
						OwnerID:     owner,
						FromD:       q.FromD,
						Msg:         q.Msg,
						Attach:      q.Attach,
						CliMsgID:    model.ID(strconv.FormatUint(q.CliMsgID, 10)),
						GlobalMsgID: model.ID(q.GlobalMsgID),
						CliMsgType:  int(q.CliMsgType),
						TS:          q.TS,
					}
				}
			}

			recalled := m.MsgType == Sync2MsgTypeUndo || m.MsgType == Sync2MsgTypeChatDelete
			if text == "" && !recalled {
				switch wireType {
				case model.MsgTypePhoto:
					text = "[Hình ảnh]"
				case model.MsgTypeVideo:
					text = "[Video]"
				case model.MsgTypeVoice:
					text = "[Tin nhắn thoại]"
				case model.MsgTypeSticker:
					text = "[Sticker]"
				case model.MsgTypeFile:
					text = "[Tệp]"
				case model.MsgTypeLocation:
					text = "[Vị trí]"
				case model.MsgTypeGIF:
					text = "[GIF]"
				}
			}

			msg := inbox.Message{
				ID:       msgID,
				GlobalID: msgID,
				ClientID: cliID,
				ThreadID: threadID.String(),
				UID:      pcSender.String(),
				Text:     text,
				Thumb:    thumb,
				Extra:    extra.Encode(),
				Status:   sync2DeliveryStatus(isSelf),
				At:       int64(m.Timestamp),
				Self:     isSelf,
				Recalled: recalled,
			}
			if extra.Quote != nil {
				msg.Quote = extra.Quote.Msg
			}
			entries = append(entries, TransferMessageEntry{
				v2PreviousID: previousID,
				v2Canonical:  previousID == "",
				ThreadID:     threadID,
				Message:      msg,
				TTL:          ttl,
			})
		}
	}
	return entries
}

// CollectSync2GlobalIDs returns unique globalNoisedIds referenced in a Sync2MessageChunk
// (excluding "-1" and "0") split into userIDs and groupIDs for batch DecryptGID resolution.
func CollectSync2GlobalIDs(chunk Sync2MessageChunk) (userIDs []string, groupIDs []string) {
	seenU := make(map[string]struct{})
	seenG := make(map[string]struct{})
	addUser := func(id string) {
		s := strings.TrimSpace(id)
		if s == "" || s == "0" || s == "-1" {
			return
		}
		if _, ok := seenU[s]; !ok {
			seenU[s] = struct{}{}
			userIDs = append(userIDs, s)
		}
	}
	for _, part := range chunk.Partitions {
		rawConv, isGroup := ParseSync2PartitionID(part.ID)
		if rawConv != "" {
			if isGroup {
				if _, ok := seenG[rawConv]; !ok {
					seenG[rawConv] = struct{}{}
					groupIDs = append(groupIDs, rawConv)
				}
			} else {
				addUser(rawConv)
			}
		}
		for _, m := range part.Messages {
			addUser(m.SenderID)
			if m.Meta != nil {
				for _, mn := range m.Meta.Mentions {
					addUser(mn.UID)
				}
				if m.Meta.Quote != nil {
					addUser(m.Meta.Quote.OwnerID)
				}
			}
		}
	}
	return userIDs, groupIDs
}

// HasZstdMagic reports whether data begins with the RFC 8878 Zstandard frame
// magic number (0xFD2FB528 little-endian) or a Zstd skippable frame header.
func HasZstdMagic(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	if data[0] == 0x28 && data[1] == 0xB5 && data[2] == 0x2F && data[3] == 0xFD {
		return true
	}
	return (data[0]&0xF0) == 0x50 && data[1] == 0x2A && data[2] == 0x4D && data[3] == 0x18
}

// IsSync2MessageChunkWire inspects the wire types inside top-level field 2 to
// distinguish proto.Sync2.Message.SyncChunk (Partition.messages is BytesType)
// from proto.Sync2.Conversation.SyncChunk (Conversation.convType is VarintType).
func IsSync2MessageChunkWire(data []byte) bool {
	rem := data
	for len(rem) > 0 {
		num, typ, n := protowire.ConsumeTag(rem)
		if n < 0 {
			return false
		}
		rem = rem[n:]
		if num == 2 && typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(rem)
			if m < 0 {
				return false
			}
			rem = rem[m:]
			var firstStr string
			subRem := sub
			for len(subRem) > 0 {
				sNum, sTyp, sn := protowire.ConsumeTag(subRem)
				if sn < 0 {
					return false
				}
				subRem = subRem[sn:]
				if sNum == 2 && sTyp == protowire.BytesType {
					return true
				}
				if sNum >= 2 && sNum <= 6 && sTyp == protowire.VarintType {
					return false
				}
				if sNum == 1 && sTyp == protowire.BytesType {
					s, sm := protowire.ConsumeString(subRem)
					if sm < 0 {
						return false
					}
					firstStr = s
					subRem = subRem[sm:]
					continue
				}
				sm := protowire.ConsumeFieldValue(sNum, sTyp, subRem)
				if sm < 0 {
					return false
				}
				subRem = subRem[sm:]
			}
			if strings.HasPrefix(firstStr, "oneone/") || strings.HasPrefix(firstStr, "group/") {
				return true
			}
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, rem)
		if m < 0 {
			return false
		}
		rem = rem[m:]
	}
	return false
}
