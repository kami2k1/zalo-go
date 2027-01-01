package desktop

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/kami2k1/zalo-api/model"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// Sync2MsgTypeToWire maps Real Zalo PC Sync2 integer msgType codes
// (shared-worker.js@210009, map Bi) to Zalo server message type strings.
func Sync2MsgTypeToWire(code int32) model.MsgType {
	switch code {
	case syncwire.Sync2MsgTypeText, syncwire.Sync2MsgTypeChatInfo:
		return model.MsgTypeText
	case syncwire.Sync2MsgTypeDoodle:
		return model.MsgTypeDoodle
	case syncwire.Sync2MsgTypePhoto, syncwire.Sync2MsgTypePhotoV2Alt, syncwire.Sync2MsgTypePhotoV2:
		return model.MsgTypePhoto
	case syncwire.Sync2MsgTypeVoice:
		return model.MsgTypeVoice
	case syncwire.Sync2MsgTypeSticker:
		return model.MsgTypeSticker
	case syncwire.Sync2MsgTypeContact:
		return model.MsgTypeContact
	case syncwire.Sync2MsgTypeOA:
		return model.MsgTypeOA
	case syncwire.Sync2MsgTypeLocation:
		return model.MsgTypeLocation
	case syncwire.Sync2MsgTypeVideo:
		return model.MsgTypeVideo
	case syncwire.Sync2MsgTypeECard:
		return model.MsgType("chat.ecard")
	case syncwire.Sync2MsgTypeFile:
		return model.MsgTypeFile
	case syncwire.Sync2MsgTypeGift:
		return model.MsgTypeGIF
	case syncwire.Sync2MsgTypeWebcontent:
		return model.MsgType("chat.webcontent")
	case syncwire.Sync2MsgTypeWebcontentV2:
		return model.MsgType("chat.webcontent.v2")
	case syncwire.Sync2MsgTypeVideoLive:
		return model.MsgType("chat.video.live.msg")
	case syncwire.Sync2MsgTypePoll:
		return model.MsgType("group.poll")
	case syncwire.Sync2MsgTypeChatDelete:
		return model.MsgType("chat.delete")
	case syncwire.Sync2MsgTypeUndo:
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
func Sync2MessageChunkToTransferEntries(chunk syncwire.Sync2MessageChunk, selfID, rawUIN model.ID, globalToPC map[string]model.ID) []TransferMessageEntry {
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

			recalled := m.MsgType == syncwire.Sync2MsgTypeUndo || m.MsgType == syncwire.Sync2MsgTypeChatDelete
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
func CollectSync2GlobalIDs(chunk syncwire.Sync2MessageChunk) (userIDs []string, groupIDs []string) {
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
