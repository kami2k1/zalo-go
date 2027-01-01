package inbox

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/kami2k1/zalo-api/model"
)

// Extended Zalo PC message types beyond the base constants in model.MsgType.
const (
	MsgTypeDoodle       model.MsgType = "chat.doodle"
	MsgTypePhotoGroup   model.MsgType = "chat.photo.group"
	MsgTypePoll         model.MsgType = "group.poll"
	MsgTypeReminder     model.MsgType = "chat.todo"
	MsgTypeReminderDone model.MsgType = "chat.todo.done"
	MsgTypeNotePin      model.MsgType = "group.note"
	MsgTypePinEvent     model.MsgType = "group.pin"
	MsgTypeTopicEvent   model.MsgType = "group.topic"
	MsgTypeProduct      model.MsgType = "chat.product"
	MsgTypeCatalogProd  model.MsgType = "catalog.product"
	MsgTypeTransfer     model.MsgType = "chat.transfer"
	MsgTypeTransferCard model.MsgType = "transfer.card"
	MsgTypeForward      model.MsgType = "chat.forward"
	MsgTypeShareForward model.MsgType = "share.forward"
	MsgTypeMultiForward model.MsgType = "chat.mforward"
	MsgTypeGroupEvent   model.MsgType = "group.event"
	MsgTypeInfoChat     model.MsgType = "chat.info"
	MsgTypeKickGroup    model.MsgType = "chat.kick.group"
	MsgTypeDisbandGroup model.MsgType = "chat.disband.group"
	MsgTypeCall         model.MsgType = "chat.call"
	MsgTypeOA           model.MsgType = "chat.list.action"
	MsgTypeZinstant     model.MsgType = "chat.webcontent"
	MsgTypeZinstantV2   model.MsgType = "chat.webcontent.v2"
	MsgTypeECard        model.MsgType = "chat.ecard"
	MsgTypeDelete       model.MsgType = model.MsgTypeDelete
	MsgTypeDeleteAll    model.MsgType = "chat.delete.everyone"
)

type StickerCard struct {
	PackID          model.ID `json:"packId,omitempty"`
	CateID          model.ID `json:"cateId,omitempty"`
	StickerID       model.ID `json:"stickerId,omitempty"`
	Type            int      `json:"type,omitempty"`
	URL             string   `json:"url,omitempty"`
	AnimURL         string   `json:"animUrl,omitempty"`
	SpriteURL       string   `json:"spriteUrl,omitempty"`
	GifURL          string   `json:"gifUrl,omitempty"`
	Checksum        string   `json:"checksum,omitempty"`
	Text            string   `json:"text,omitempty"`
	Animated        bool     `json:"animated,omitempty"`
	TotalFrames     int      `json:"totalFrames,omitempty"`
	FrameDurationMS int      `json:"frameDurationMs,omitempty"`
	Ext             int      `json:"ext,omitempty"`
	Fkey            int      `json:"fkey,omitempty"`
	EffectID        int      `json:"effectId,omitempty"`
}

type VoiceCard struct {
	URL        string `json:"url,omitempty"`
	DurationMS int64  `json:"durationMs,omitempty"`
	Size       int64  `json:"size,omitempty"`
	VoiceType  int    `json:"voiceType,omitempty"`
	Waveform   []int  `json:"waveform,omitempty"`
}

type ContactCard struct {
	UID         model.ID `json:"uid,omitempty"`
	Name        string   `json:"name,omitempty"`
	Avatar      string   `json:"avatar,omitempty"`
	Phone       string   `json:"phone,omitempty"`
	QRCodeURL   string   `json:"qrCodeUrl,omitempty"`
	OAShortLink string   `json:"oaShortLink,omitempty"`
	IsOA        bool     `json:"isOa,omitempty"`
	OAVerified  bool     `json:"oaVerified,omitempty"`
}

type PollOptionCard struct {
	OptionID model.ID   `json:"optionId,omitempty"`
	Content  string     `json:"content,omitempty"`
	Votes    int        `json:"votes,omitempty"`
	Voters   []model.ID `json:"voters,omitempty"`
	VoterIDs []string   `json:"voterIds,omitempty"`
	Voted    bool       `json:"voted,omitempty"`
}

type PollCard struct {
	PollID          model.ID         `json:"pollId,omitempty"`
	Question        string           `json:"question,omitempty"`
	Options         []PollOptionCard `json:"options,omitempty"`
	TotalVotes      int              `json:"totalVotes,omitempty"`
	CreatorID       model.ID         `json:"creatorId,omitempty"`
	CreatorName     string           `json:"creatorName,omitempty"`
	Closed          bool             `json:"closed,omitempty"`
	ExpiredAt       int64            `json:"expiredAt,omitempty"`
	AllowMulti      bool             `json:"allowMulti,omitempty"`
	AllowAddOption  bool             `json:"allowAddOption,omitempty"`
	Anonymous       bool             `json:"anonymous,omitempty"`
	HideVotePreview bool             `json:"hideVotePreview,omitempty"`
	Locked          bool             `json:"locked,omitempty"`
}

type ReminderResponse struct {
	UID    model.ID `json:"uid,omitempty"`
	Name   string   `json:"name,omitempty"`
	Status string   `json:"status,omitempty"`
}

type ReminderCard struct {
	ID           model.ID           `json:"id,omitempty"`
	Title        string             `json:"title,omitempty"`
	StartMS      int64              `json:"startMs,omitempty"`
	DurationMS   int64              `json:"durationMs,omitempty"`
	Repeat       int                `json:"repeat,omitempty"`
	CreatorID    model.ID           `json:"creatorId,omitempty"`
	CreatorName  string             `json:"creatorName,omitempty"`
	AcceptCount  int                `json:"acceptCount,omitempty"`
	DeclineCount int                `json:"declineCount,omitempty"`
	Responses    []ReminderResponse `json:"responses,omitempty"`
	MyResponse   string             `json:"myResponse,omitempty"`
	State        string             `json:"state,omitempty"`
	Completed    bool               `json:"completed,omitempty"`
}

type NotePinCard struct {
	Kind        string   `json:"kind,omitempty"`
	TopicID     model.ID `json:"topicId,omitempty"`
	TargetMsgID model.ID `json:"targetMsgId,omitempty"`
	Title       string   `json:"title,omitempty"`
	CreatorID   model.ID `json:"creatorId,omitempty"`
	CreatorName string   `json:"creatorName,omitempty"`
	Pinned      bool     `json:"pinned,omitempty"`
}

type ProductCard struct {
	CatalogID   model.ID `json:"catalogId,omitempty"`
	CatalogName string   `json:"catalogName,omitempty"`
	ProductID   model.ID `json:"productId,omitempty"`
	Title       string   `json:"title,omitempty"`
	Price       string   `json:"price,omitempty"`
	Currency    string   `json:"currency,omitempty"`
	Description string   `json:"description,omitempty"`
	Photos      []string `json:"photos,omitempty"`
	URL         string   `json:"url,omitempty"`
	Unavailable bool     `json:"unavailable,omitempty"`
}

type TransferCard struct {
	AccountID     model.ID `json:"accountId,omitempty"`
	BankBIN       string   `json:"bankBin,omitempty"`
	BankName      string   `json:"bankName,omitempty"`
	BankLogo      string   `json:"bankLogo,omitempty"`
	AccountNumber string   `json:"accountNumber,omitempty"`
	HolderName    string   `json:"holderName,omitempty"`
	Amount        string   `json:"amount,omitempty"`
	Note          string   `json:"note,omitempty"`
	QRData        string   `json:"qrData,omitempty"`
}

type ForwardItem struct {
	MsgID       model.ID      `json:"msgId,omitempty"`
	Type        model.MsgType `json:"type,omitempty"`
	AuthorID    model.ID      `json:"authorId,omitempty"`
	AuthorName  string        `json:"authorName,omitempty"`
	Text        string        `json:"text,omitempty"`
	TimestampMS int64         `json:"ts,omitempty"`
	Source      string        `json:"source,omitempty"`
	URL         string        `json:"url,omitempty"`
	Thumbnail   string        `json:"thumb,omitempty"`
}

type ForwardCard struct {
	Title          string        `json:"title,omitempty"`
	SourceThreadID model.ID      `json:"sourceThreadId,omitempty"`
	SourceName     string        `json:"sourceName,omitempty"`
	Count          int           `json:"count,omitempty"`
	Single         bool          `json:"single,omitempty"`
	Items          []ForwardItem `json:"items,omitempty"`
}

type EventTarget struct {
	UID  model.ID `json:"uid,omitempty"`
	Name string   `json:"name,omitempty"`
}

type SystemEventCard struct {
	Action      string        `json:"action,omitempty"`
	ActorID     model.ID      `json:"actorId,omitempty"`
	ActorName   string        `json:"actorName,omitempty"`
	ActorAvatar string        `json:"actorAvatar,omitempty"`
	Targets     []EventTarget `json:"targets,omitempty"`
	GroupName   string        `json:"groupName,omitempty"`
	Summary     string        `json:"summary,omitempty"`
	InviteLink  string        `json:"inviteLink,omitempty"`
	CardKind    string        `json:"cardKind,omitempty"`
}

type CallCard struct {
	CallID         model.ID `json:"callId,omitempty"`
	CallType       string   `json:"callType,omitempty"`
	Direction      string   `json:"direction,omitempty"`
	DurationSec    int64    `json:"durationSec,omitempty"`
	Missed         bool     `json:"missed,omitempty"`
	GroupCall      bool     `json:"groupCall,omitempty"`
	Action         string   `json:"action,omitempty"`
	Reason         int      `json:"reason,omitempty"`
	EnableCallback bool     `json:"enableCallback,omitempty"`
	Read           bool     `json:"read,omitempty"`
	IsCaller       bool     `json:"isCaller,omitempty"`
	HasIsCaller    bool     `json:"hasIsCaller,omitempty"`
}

type TemplateAction struct {
	Label      string `json:"label,omitempty"`
	ActionType string `json:"actionType,omitempty"`
	ActionData string `json:"actionData,omitempty"`
	URL        string `json:"url,omitempty"`
}

type TemplateChild struct {
	Type       string `json:"type,omitempty"`
	Title      string `json:"title,omitempty"`
	Subtitle   string `json:"subtitle,omitempty"`
	ThumbURL   string `json:"thumbUrl,omitempty"`
	ActionType string `json:"actionType,omitempty"`
	ActionData string `json:"actionData,omitempty"`
	URL        string `json:"url,omitempty"`
}

type TemplateCard struct {
	TemplateID       string           `json:"templateId,omitempty"`
	Format           string           `json:"format,omitempty"`
	LayoutType       *int             `json:"layoutType,omitempty"`
	Title            string           `json:"title,omitempty"`
	Subtitle         string           `json:"subtitle,omitempty"`
	BannerURL        string           `json:"bannerUrl,omitempty"`
	HeaderURL        string           `json:"headerUrl,omitempty"`
	HeaderActionType string           `json:"headerActionType,omitempty"`
	HeaderActionData string           `json:"headerActionData,omitempty"`
	HeaderOnly       bool             `json:"headerOnly,omitempty"`
	Data             json.RawMessage  `json:"data,omitempty"`
	Actions          []TemplateAction `json:"actions,omitempty"`
	Children         []TemplateChild  `json:"children,omitempty"`
	IsECard          bool             `json:"isEcard,omitempty"`
	ECardKind        string           `json:"ecardKind,omitempty"`
	Stickers         []StickerCard    `json:"stickers,omitempty"`
}

// QuoteInfo exposes full typed metadata for a quoted text or media message.
type QuoteInfo struct {
	OwnerID     model.ID      `json:"ownerId,omitempty"`
	SenderName  string        `json:"senderName,omitempty"`
	MsgID       model.ID      `json:"msgId,omitempty"`
	CliMsgID    model.ID      `json:"cliMsgId,omitempty"`
	CliMsgType  int           `json:"cliMsgType,omitempty"`
	MsgType     model.MsgType `json:"msgType,omitempty"`
	TimestampMS int64         `json:"ts,omitempty"`
	Text        string        `json:"text,omitempty"`
	Title       string        `json:"title,omitempty"`
	Description string        `json:"desc,omitempty"`
	Thumbnail   string        `json:"thumb,omitempty"`
	URL         string        `json:"url,omitempty"`
	FileName    string        `json:"fileName,omitempty"`
	AttachJSON  string        `json:"attach,omitempty"`
}

// AlbumRun identifies a contiguous run of album photos in a timeline page.
type AlbumRun struct {
	AlbumID string
	Indices []int
	Total   int
}

// Card contains display and action fields extracted from the retained wire
// payload. Identifiers never pass through float64. The payload stays available
// to support new server fields without rebuilding it from a preview label.
type Card struct {
	Type                                             model.MsgType
	Title, Description, Action                       string
	Caption                                          string
	URL, Thumbnail, HDURL, AnimURL                   string
	OriginalURL                                      string // distinct oriUrl when HD and standard also exist
	PreviewThumb                                     string // tiny inline placeholder, never a download URL
	PhotoOrientation                                 uint8  // EXIF-equivalent transform, 0 = inspect file, 1 = explicitly upright
	FileName, MIME, FileExt, Checksum                string
	Domain                                           string
	Width, Height                                    int
	Size, DurationMS                                 int64
	StartMS                                          int64
	ContactID, PollID, TopicID, ProductID, CatalogID model.ID
	AlbumID                                          string
	AlbumIndex, AlbumTotal                           int
	AlbumItemID                                      model.ID
	AlbumItemExpires                                 int64
	IsAlbum                                          bool
	Latitude, Longitude                              float64
	HasLocation, IsUserLocation                      bool
	Address, PlaceID                                 string
	Items                                            []Card
	Sticker                                          *StickerCard
	Voice                                            *VoiceCard
	Contact                                          *ContactCard
	Poll                                             *PollCard
	Reminder                                         *ReminderCard
	NotePin                                          *NotePinCard
	Product                                          *ProductCard
	Transfer                                         *TransferCard
	Forward                                          *ForwardCard
	SystemEvent                                      *SystemEventCard
	Call                                             *CallCard
	Template                                         *TemplateCard
	Recalled, Expired, Unknown, PayloadOmitted       bool
	DeletedForEveryone                               bool
	DeletedByUID                                     model.ID
	DeletedByName                                    string
	CloudExpired, CloudExpiredSoon                   bool
	RawPayload                                       json.RawMessage
}

// MsgTypeFromCliMsgType maps both model.MsgType.CliMsgType() values (1..19)
// and Zalo PC CLI_MSG_TYPE_* wire codes (31..61) back to model.MsgType.
func MsgTypeFromCliMsgType(cliType int) model.MsgType {
	switch cliType {
	case 1:
		return model.MsgTypeText
	case 2, 32:
		return model.MsgTypePhoto
	case 3, 31:
		return model.MsgTypeVoice
	case 4, 36:
		return model.MsgTypeSticker
	case 5, 44:
		return model.MsgTypeVideo
	case 6, 43:
		return model.MsgTypeLocation
	case 7, 49:
		return model.MsgTypeGIF
	case 17, 38:
		return model.MsgTypeContact
	case 19, 46:
		return model.MsgTypeFile
	case 37:
		return MsgTypeDoodle
	case 40:
		return model.MsgTypeLink
	case 45:
		return model.MsgTypeUndo
	case 52:
		return MsgTypeZinstant
	case 61:
		return MsgTypeZinstantV2
	default:
		return ""
	}
}

func messagePayload(m model.Message) (json.RawMessage, bool) {
	raw := m.RawContent
	if len(raw) == 0 && m.Attachment != nil {
		raw = m.Attachment.Raw
		if len(raw) == 0 {
			a := *m.Attachment
			a.Raw = nil
			raw, _ = json.Marshal(a)
		}
	}
	if len(raw) == 0 && m.Link != nil {
		raw, _ = json.Marshal(m.Link)
	}
	if len(raw) == 0 && m.Content != "" {
		raw, _ = json.Marshal(m.Content)
	}
	if len(raw) == 0 {
		return nil, false
	}
	if len(raw) > MaxPayload || !json.Valid(raw) {
		return nil, true
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return nil, true
	}
	return append(json.RawMessage(nil), b.Bytes()...), false
}

func payloadObject(raw json.RawMessage) map[string]json.RawMessage {
	for range 3 {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			return nil
		}
		if raw[0] != '"' {
			break
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		raw = []byte(s)
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m
}

func payloadArray(raw json.RawMessage) []json.RawMessage {
	for range 3 {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			return nil
		}
		if raw[0] != '"' {
			break
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		raw = []byte(s)
	}
	var arr []json.RawMessage
	_ = json.Unmarshal(raw, &arr)
	return arr
}

func payloadText(m map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		v := bytes.TrimSpace(m[key])
		if len(v) == 0 || bytes.Equal(v, []byte("null")) {
			continue
		}
		var s string
		if v[0] == '"' {
			if json.Unmarshal(v, &s) == nil && s != "" {
				return s
			}
			continue
		}
		if v[0] >= '0' && v[0] <= '9' || v[0] == '-' {
			return string(v)
		}
	}
	return ""
}

func payloadBool(m map[string]json.RawMessage, keys ...string) (bool, bool) {
	for _, key := range keys {
		v := bytes.TrimSpace(m[key])
		if len(v) == 0 || bytes.Equal(v, []byte("null")) {
			continue
		}
		switch string(v) {
		case "true", "1", `"1"`, `"true"`:
			return true, true
		case "false", "0", `"0"`, `"false"`:
			return false, true
		}
	}
	return false, false
}

func payloadNumber(m map[string]json.RawMessage, keys ...string) int64 {
	n, _ := strconv.ParseInt(payloadText(m, keys...), 10, 64)
	return n
}

func payloadStrings(raw json.RawMessage) []string {
	items := payloadArray(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(items), 64))
	for _, item := range items {
		if len(out) >= 64 {
			break
		}
		var s string
		if json.Unmarshal(item, &s) == nil && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func payloadIDs(raw json.RawMessage) []model.ID {
	items := payloadArray(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]model.ID, 0, min(len(items), 128))
	for _, item := range items {
		if len(out) >= 128 {
			break
		}
		var id model.ID
		if json.Unmarshal(item, &id) == nil && !id.IsEmpty() {
			out = append(out, id)
		}
	}
	return out
}

func (m Message) Kind() model.MsgType { return m.Details().Kind(m) }
func (x Extra) Kind(m Message) model.MsgType {
	if m.Recalled {
		return model.MsgTypeUndo
	}
	if x.Type != "" {
		return x.Type
	}
	if m.Plain {
		return model.MsgTypeText
	}
	// Compatibility with history written before typed payloads were stored.
	switch m.Text {
	case "[Hình ảnh]":
		return model.MsgTypePhoto
	case "[Sticker]":
		return model.MsgTypeSticker
	case "[GIF]":
		return model.MsgTypeGIF
	case "[Video]":
		return model.MsgTypeVideo
	case "[Tin nhắn thoại]":
		return model.MsgTypeVoice
	}
	if strings.HasPrefix(m.Text, "[Tệp] ") {
		return model.MsgTypeFile
	}
	if strings.HasPrefix(m.Text, "[Danh thiếp]") {
		return model.MsgTypeContact
	}
	if x.Web != "" {
		return model.MsgTypeLink
	}
	return model.MsgTypeText
}

func (m Message) QuoteInfo() *QuoteInfo {
	if m.Recalled {
		return nil
	}
	return m.Details().QuoteInfo()
}

func (x Extra) QuoteInfo() *QuoteInfo {
	if x.Quote == nil && x.QuotePreview == nil && x.QuoteID == "" {
		return nil
	}
	qi := &QuoteInfo{}
	if x.Quote != nil {
		qi.OwnerID = x.Quote.OwnerID
		qi.SenderName = x.Quote.FromD
		qi.MsgID = x.Quote.GlobalMsgID
		qi.CliMsgID = x.Quote.CliMsgID
		qi.CliMsgType = x.Quote.CliMsgType
		qi.MsgType = MsgTypeFromCliMsgType(x.Quote.CliMsgType)
		qi.TimestampMS = x.Quote.TS
		qi.Text = x.Quote.Msg
		qi.AttachJSON = x.Quote.Attach
	}
	if qi.MsgID.IsEmpty() && x.QuoteID != "" {
		qi.MsgID = model.ID(x.QuoteID)
	}
	qp := x.QuotePreview
	if qp == nil && x.Quote != nil {
		qp = buildQuotePreview(*x.Quote)
	}
	if qp != nil {
		if qp.MsgType != "" {
			qi.MsgType = qp.MsgType
		}
		if qi.CliMsgType == 0 {
			qi.CliMsgType = qp.CliMsgType
		}
		qi.Title = qp.Title
		qi.Description = qp.Description
		qi.Thumbnail = qp.Thumbnail
		qi.URL = qp.URL
		qi.FileName = qp.FileName
	}
	return qi
}

func (m Message) Card() Card { x := m.Details(); return x.Card(m) }

// PC's inline JPEG scan is deliberately small. Keep this distinct from
// Thumbnail, which is a remote URL and may also be used for retries.
func inlinePhotoThumb(s string) string {
	if len(s) > 400 || strings.ContainsAny(s, ":?#") {
		return ""
	}
	return s
}

// Some phone and desktop payloads use hd=1 as a flag and put the actual
// URL in hdUrl or inside params. Extra.URL can hold the HD or original URL.
// In either case recover the separate standard rendition from the payload.
func photoSources(current string, objects ...map[string]json.RawMessage) (string, string, string) {
	urlFor := func(exclude string, keys ...string) string {
		for _, key := range keys {
			for _, obj := range objects {
				if len(obj[key]) == 0 {
					continue
				}
				if value := payloadText(obj, key); value != exclude && strings.HasPrefix(value, "https://") {
					return value
				}
			}
		}
		return ""
	}
	// The PC downloader also accepts a direct HTTPS URL in params. Other
	// payloads carry a JSON object (or its string encoding) in the same field.
	hd := urlFor("", "hd", "hdUrl", "hd_url", "params", "oriUrl", "originalUrl")
	original := urlFor("", "oriUrl", "originalUrl")
	if current == hd || current == original || !strings.HasPrefix(current, "https://") {
		if standard := urlFor(hd, "normalUrl", "href", "url", "oriUrl"); standard != "" {
			current = standard
		}
	}
	// Resolve the standard image before de-duplicating. The journal may
	// have saved oriUrl as its primary URL even when href still exists.
	if original == "" || original == current || original == hd {
		original = urlFor(hd, "rawUrl")
		if original == current {
			original = ""
		}
	}
	return current, hd, original
}

func (x Extra) Card(m Message) Card {
	if m.Recalled {
		return Card{
			Type:     model.MsgTypeUndo,
			Recalled: true,
			Expired:  m.Expired || m.Text == expiredPreview,
		}
	}
	a := payloadObject(x.Payload)
	rawArr := payloadArray(x.Payload)
	p := payloadObject(a["params"])
	z := payloadObject(a["zinstant_data"])
	if z == nil {
		z = payloadObject(p["zinstant_data"])
	}
	if z == nil {
		z = payloadObject(a["data"])
	}
	c := Card{
		Type:           x.Kind(m),
		URL:            x.URL,
		Thumbnail:      m.Thumb,
		PayloadOmitted: x.PayloadOmitted,
	}
	text := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(z, keys...)
	}
	number := func(keys ...string) int64 { n, _ := strconv.ParseInt(text(keys...), 10, 64); return n }
	flag := func(keys ...string) bool {
		if v, ok := payloadBool(a, keys...); ok {
			return v
		}
		if v, ok := payloadBool(p, keys...); ok {
			return v
		}
		v, _ := payloadBool(z, keys...)
		return v
	}
	flagWithPresence := func(keys ...string) (bool, bool) {
		if v, ok := payloadBool(a, keys...); ok {
			return v, true
		}
		if v, ok := payloadBool(p, keys...); ok {
			return v, true
		}
		return payloadBool(z, keys...)
	}

	c.Title = text("title", "question", "product_name", "displayName", "name")
	c.Description = text("description", "desc", "caption")
	c.Caption = text("caption", "description", "desc", "title")
	c.Action = text("action")
	if c.URL == "" {
		c.URL = text("href", "url", "fileUrl", "videoUrl", "m4aUrl", "voiceUrl", "aac", "amr", "normalUrl", "oriUrl")
	}
	if c.Thumbnail == "" {
		c.Thumbnail = text("thumb", "thumbUrl", "thumbnail", "previewUrl", "poster", "mapThumb", "avatar")
	}
	c.HDURL = text("hd", "hdUrl", "hd_url")
	if c.HDURL == "" {
		c.HDURL = text("oriUrl", "originalUrl")
	}
	if c.Type == model.MsgTypePhoto || c.Type == MsgTypeDoodle {
		c.URL, c.HDURL, c.OriginalURL = photoSources(c.URL, a, p, z)
		c.PhotoOrientation = photoOrientation(p, a, z)
	}
	if !m.Expired && !m.DeletedForMe && (c.Type == model.MsgTypePhoto || c.Type == MsgTypeDoodle || c.Type == model.MsgTypeVideo) {
		c.PreviewThumb = inlinePhotoThumb(text("previewThumb", "preview_thumb"))
	}
	c.AnimURL = text("stickerWebpUrl", "stickerSpriteUrl", "stickerGifUrl", "animUrl", "webpUrl", "gifUrl")
	c.FileName = text("fileName", "filename", "file_name", "title")
	c.MIME = text("mimeType", "mime", "fileType", "contentType")
	c.FileExt = strings.TrimPrefix(strings.ToLower(text("fileExt", "ext", "extension")), ".")
	if c.FileExt == "" && c.FileName != "" {
		c.FileExt = strings.TrimPrefix(strings.ToLower(filepath.Ext(c.FileName)), ".")
	}
	c.Checksum = text("checksum", "oriCheckSum", "md5", "sha256")
	c.Width, c.Height = int(number("width", "w", "video_width")), int(number("height", "h", "video_height"))
	c.Size = number("fileSize", "file_size", "totalSize", "size", "fSize")
	c.DurationMS = number("durationMs", "durationMS", "duration_ms", "duration")
	c.StartMS = number("startTime", "start_time", "startDate", "dueDate")
	c.AlbumID = extractAlbumID(a, p)
	c.AlbumIndex = int(number("idInGroup", "id_in_group", "index"))
	c.AlbumTotal = int(number("totalItemInGroup", "total_item_in_group", "total"))
	c.IsAlbum = c.AlbumID != "" || flag("isGroupLayout", "is_group_layout")
	c.PollID = model.ID(text("poll_id", "pollId"))
	c.TopicID = model.ID(text("topicId", "reminderId", "eventId"))
	c.ProductID = model.ID(text("product_id", "productId"))
	c.CatalogID = model.ID(text("catalog_id", "catalogId"))
	c.Address = text("address", "addr", "description", "desc")
	c.PlaceID = text("placeId", "place_id")
	c.CloudExpired = flag("isExpired", "mediaExpired", "cloudExpired", "expiredMedia", "is_expired")
	c.CloudExpiredSoon = flag("isExpiredSoon", "expiredSoon", "expiringSoon", "mediaExpiredSoon", "is_expired_soon")

	// Detect array-form OA list-action messages (l.a.header.full / l.a.child.full)
	// even if outer MsgType was generic or MsgTypeOA.
	if len(rawArr) > 0 && (c.Type == "" || c.Type == model.MsgTypeText || c.Type == MsgTypeInfoChat) {
		if firstObj := payloadObject(rawArr[0]); firstObj != nil {
			if strings.HasPrefix(strings.ToLower(payloadText(firstObj, "type")), "l.a.") {
				c.Type = MsgTypeOA
			}
		}
	}

	// Normalize sub-typed messages before building specialized sub-cards.
	origType := c.Type
	switch c.Type {
	case model.MsgTypeContact:
		switch c.Action {
		case "recommened.link":
			c.Type = model.MsgTypeLink
		case "recommend.gif":
			c.Type = model.MsgTypeGIF
		case "recommened.misscall", "recommened.calltime", "recommened.calling", "recommened.receivecall":
			c.Type = MsgTypeCall
		}
	case MsgTypeInfoChat:
		c.Type = classifyActionListCardType(a, p)
	case MsgTypeZinstant, MsgTypeZinstantV2, MsgTypeOA:
		if hasTransferFields(a, p, z) {
			c.Type = MsgTypeTransfer
		} else if !c.ProductID.IsEmpty() || (!c.CatalogID.IsEmpty() && text("price") != "") {
			c.Type = MsgTypeProduct
		} else if isNotePinPayload(a, p) {
			c.Type = MsgTypeNotePin
		}
	case MsgTypeECard:
		if hasTransferFields(a, p, z) {
			c.Type = MsgTypeTransfer
		}
	case MsgTypeCatalogProd:
		c.Type = MsgTypeProduct
	case MsgTypeTransferCard:
		c.Type = MsgTypeTransfer
	case MsgTypeShareForward, MsgTypeMultiForward:
		c.Type = MsgTypeForward
	case MsgTypePinEvent, MsgTypeTopicEvent:
		c.Type = MsgTypeNotePin
	case MsgTypeReminderDone:
		c.Type = MsgTypeReminder
	case MsgTypeKickGroup, MsgTypeDisbandGroup:
		c.Type = MsgTypeGroupEvent
	case MsgTypeDelete, MsgTypeDeleteAll:
		delForAll := c.Type == MsgTypeDeleteAll
		delUID := model.ID(text("uidSenderDel", "uidDel", "actorId", "senderUid"))
		delName := text("senderDelName", "actorName", "dName")
		return Card{
			Type:               model.MsgTypeUndo,
			Recalled:           true,
			DeletedForEveryone: delForAll,
			DeletedByUID:       delUID,
			DeletedByName:      delName,
		}
	}

	if c.Type == model.MsgTypeLink && c.URL == "" {
		c.URL = x.Web
	}

	// Populate type-specific structured fields for all 24 card categories.
	switch c.Type {
	case model.MsgTypeText, model.MsgTypeUndo:
		// Plain or formatted text (styles/mentions/urgency live in Extra).
	case model.MsgTypePhoto, MsgTypeDoodle, MsgTypePhotoGroup:
		if c.Type == MsgTypePhotoGroup {
			c.IsAlbum = true
			if items := parsePhotoGroupItems(a, p, rawArr); len(items) > 0 {
				c.Items = items
				if c.AlbumTotal == 0 {
					c.AlbumTotal = len(items)
				}
			}
		}
	case model.MsgTypeVideo:
		// URL, Thumbnail (poster), DurationMS, Size, Width, Height already extracted.
	case model.MsgTypeGIF:
		if c.AnimURL == "" {
			c.AnimURL = text("hd", "hdUrl", "href", "url", "normalUrl")
		}
		if c.URL == "" {
			c.URL = c.AnimURL
		}
	case model.MsgTypeSticker:
		c.Sticker = parseStickerCard(a, p, c.URL, c.Thumbnail)
		if c.URL == "" {
			c.URL = c.Sticker.URL
		}
		if c.AnimURL == "" {
			c.AnimURL = c.Sticker.AnimURL
		}
		if c.Thumbnail == "" {
			c.Thumbnail = c.Sticker.URL
		}
	case model.MsgTypeVoice:
		c.Voice = parseVoiceCard(a, p, c.URL, c.DurationMS, c.Size)
		if c.URL == "" {
			c.URL = c.Voice.URL
		}
	case model.MsgTypeFile:
		// FileName, Size, MIME, FileExt, Checksum, URL already extracted.
	case model.MsgTypeLink:
		c.Domain = extractDomain(text("domain", "host", "src"), c.URL)
	case model.MsgTypeContact:
		c.ContactID = extractContactID(a, p)
		c.Contact = parseContactCard(a, p, c.ContactID, c.Title, c.Thumbnail, c.Action)
		if c.Title == "" && c.Contact != nil && c.Contact.Name != "" {
			c.Title = c.Contact.Name
		}
	case model.MsgTypeLocation:
		lat, elat := strconv.ParseFloat(text("latitude", "lat"), 64)
		lon, elon := strconv.ParseFloat(text("longitude", "lng", "lon", "lo", "long"), 64)
		if elat == nil && elon == nil && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 && !math.IsNaN(lat) && !math.IsNaN(lon) {
			c.Latitude, c.Longitude, c.HasLocation = lat, lon, true
		}
		if explicit, ok := flagWithPresence("isUserLocation", "is_user_location", "isCurrentLocation"); ok {
			c.IsUserLocation = explicit
		} else if c.HasLocation && c.PlaceID == "" && c.Address == "" &&
			(c.Title == "" || c.Title == "Vị trí của tôi" || strings.HasPrefix(c.Title, "Vị trí của ")) {
			c.IsUserLocation = true
		}
	case MsgTypePoll:
		c.Poll = parsePollCard(a, p, c.PollID, c.Title)
		if c.PollID.IsEmpty() {
			c.PollID = c.Poll.PollID
		}
		if c.Title == "" {
			c.Title = c.Poll.Question
		}
	case MsgTypeReminder:
		c.Reminder = parseReminderCard(a, p, x.Type, c.TopicID, c.Title, c.StartMS)
		if c.TopicID.IsEmpty() {
			c.TopicID = c.Reminder.ID
		}
		if c.Title == "" {
			c.Title = c.Reminder.Title
		}
		if c.StartMS == 0 {
			c.StartMS = c.Reminder.StartMS
		}
	case MsgTypeNotePin:
		c.NotePin = parseNotePinCard(a, p, x.Type, c.TopicID, c.Title)
		if c.TopicID.IsEmpty() {
			c.TopicID = c.NotePin.TopicID
		}
		if c.Title == "" {
			c.Title = c.NotePin.Title
		}
	case MsgTypeProduct:
		c.Product = parseProductCard(a, p, z, c.CatalogID, c.ProductID, c.Title, c.Description, c.Thumbnail, c.URL)
		if c.CatalogID.IsEmpty() {
			c.CatalogID = c.Product.CatalogID
		}
		if c.ProductID.IsEmpty() {
			c.ProductID = c.Product.ProductID
		}
		if c.Title == "" {
			c.Title = c.Product.Title
		}
		if c.Thumbnail == "" && len(c.Product.Photos) > 0 {
			c.Thumbnail = c.Product.Photos[0]
		}
	case MsgTypeTransfer:
		c.Transfer = parseTransferCard(a, p, z)
		if c.Title == "" && c.Transfer.HolderName != "" {
			c.Title = c.Transfer.HolderName
		}
	case MsgTypeForward:
		c.Forward, c.Items = parseForwardCard(a, p, origType, c.Title)
		if c.Title == "" {
			c.Title = c.Forward.Title
		}
	case MsgTypeGroupEvent:
		c.SystemEvent = parseSystemEventCard(a, p, x.Type, c.Action, c.Title, c.Description)
		if c.Title == "" {
			c.Title = c.SystemEvent.Summary
		}
	case MsgTypeCall:
		c.Call = parseCallCard(a, p, c.Action, c.DurationMS)
		if c.Call.DurationSec > 0 {
			c.DurationMS = c.Call.DurationSec * 1000
		}
	case MsgTypeOA, MsgTypeZinstant, MsgTypeZinstantV2, MsgTypeECard:
		c.Template = parseOACard(rawArr, a, p, z, c.Type, c.Title, c.Description, c.Thumbnail)
		if c.Template != nil {
			if c.Title == "" {
				c.Title = c.Template.Title
			}
			if c.Description == "" {
				c.Description = c.Template.Subtitle
			}
			if c.Thumbnail == "" {
				c.Thumbnail = c.Template.BannerURL
			}
			if c.URL == "" && c.Template.HeaderURL != "" {
				c.URL = c.Template.HeaderURL
			}
		}
	default:
		c.Unknown = true
		if len(x.Payload) > 0 && len(x.Payload) <= MaxPayload {
			c.RawPayload = append(json.RawMessage(nil), x.Payload...)
		}
	}
	return c
}

func (m Message) QuoteRef() model.QuoteRef {
	if m.Recalled {
		return model.QuoteRef{}
	}
	x := m.Details()
	return model.QuoteRef{
		OwnerUID:   model.ID(m.UID),
		MsgID:      model.ID(m.GlobalMsgID()),
		CliMsgID:   m.ClientID,
		CliMsgType: x.Kind(m).CliMsgType(),
		Timestamp:  m.At,
		Text:       m.Text,
		AttachJSON: string(x.Payload),
	}
}

func isAlbumMemberType(t model.MsgType) bool {
	return t == model.MsgTypePhoto || t == MsgTypeDoodle || t == model.MsgTypeVideo
}

// GroupAlbums groups contiguous non-recalled album photos and videos from the
// same sender sharing an AlbumID (as ordered in a timeline page). Each run's
// Indices are sorted by AlbumIndex ascending (falling back to timestamp
// ascending), with no artificial 12-tile cap.
func GroupAlbums(page []Message) []AlbumRun {
	var runs []AlbumRun
	for i := 0; i < len(page); {
		m := page[i]
		if m.Recalled || m.Expired || m.DeletedForMe {
			i++
			continue
		}
		c := m.Card()
		if !isAlbumMemberType(c.Type) || c.AlbumID == "" {
			i++
			continue
		}
		albumID := c.AlbumID
		total := c.AlbumTotal
		indices := []int{i}
		order := []int{c.AlbumIndex}
		j := i + 1
		for j < len(page) {
			next := page[j]
			if next.Recalled || next.Expired || next.DeletedForMe || next.Self != m.Self || next.UID != m.UID || next.ThreadID != m.ThreadID {
				break
			}
			nc := next.Card()
			if !isAlbumMemberType(nc.Type) || nc.AlbumID != albumID {
				break
			}
			if nc.AlbumTotal > total {
				total = nc.AlbumTotal
			}
			indices = append(indices, j)
			order = append(order, nc.AlbumIndex)
			j++
		}
		if len(indices) >= 2 || total >= 2 {
			slices.SortStableFunc(indices, func(a, b int) int {
				if order[a-i] != order[b-i] {
					if order[a-i] < order[b-i] {
						return -1
					}
					return 1
				}
				if page[a].At < page[b].At {
					return -1
				}
				if page[a].At > page[b].At {
					return 1
				}
				return 0
			})
			if total < len(indices) {
				total = len(indices)
			}
			runs = append(runs, AlbumRun{AlbumID: albumID, Indices: indices, Total: total})
		}
		i = j
	}
	return runs
}

func extractAlbumID(a, p map[string]json.RawMessage) string {
	if s := payloadText(a, "groupLayoutId", "group_layout_id", "albumId", "album_id"); s != "" {
		return s
	}
	if s := payloadText(p, "groupLayoutId", "group_layout_id", "albumId", "album_id"); s != "" {
		return s
	}
	for _, holder := range []map[string]json.RawMessage{a, p} {
		if ext := payloadObject(holder["extMsgProp"]); ext != nil {
			if gm := payloadObject(ext["groupMediaMsg"]); gm != nil {
				if s := payloadText(gm, "groupLayoutId", "group_layout_id"); s != "" {
					return s
				}
			}
			if s := payloadText(ext, "groupLayoutId", "group_layout_id"); s != "" {
				return s
			}
		}
	}
	return ""
}

func parsePhotoGroupItems(a, p map[string]json.RawMessage, rawArray []json.RawMessage) []Card {
	rawItems := payloadArray(a["items"])
	if len(rawItems) == 0 {
		rawItems = payloadArray(a["photos"])
	}
	if len(rawItems) == 0 {
		rawItems = payloadArray(p["items"])
	}
	if len(rawItems) == 0 {
		rawItems = payloadArray(p["photos"])
	}
	if len(rawItems) == 0 {
		rawItems = payloadArray(a["message"])
	}
	if len(rawItems) == 0 {
		rawItems = rawArray
	}
	if len(rawItems) == 0 {
		return nil
	}
	out := make([]Card, 0, min(len(rawItems), 128))
	for idx, raw := range rawItems {
		if len(out) >= 128 {
			break
		}
		obj := payloadObject(raw)
		if obj == nil {
			// Viewer and selection indices refer to the unfiltered wire array.
			out = append(out, Card{Type: model.MsgTypeUndo, Recalled: true, IsAlbum: true, AlbumIndex: idx, AlbumTotal: len(rawItems)})
			continue
		}
		// A grouped PC message can contain full message records, or just
		// inline attachment objects. Keep each position, including tombstones.
		body := payloadObject(obj["message"])
		if body == nil {
			body = payloadObject(obj["content"])
		}
		subP := payloadObject(body["params"])
		if subP == nil {
			subP = payloadObject(obj["params"])
		}
		get := func(keys ...string) string {
			if s := payloadText(obj, keys...); s != "" {
				return s
			}
			if s := payloadText(body, keys...); s != "" {
				return s
			}
			return payloadText(subP, keys...)
		}
		flag := func(keys ...string) bool {
			for _, field := range keys {
				for _, src := range [...]map[string]json.RawMessage{obj, body, subP} {
					if yes, _ := payloadBool(src, field); yes {
						return true
					}
				}
			}
			return false
		}
		num := func(keys ...string) int64 { n, _ := strconv.ParseInt(get(keys...), 10, 64); return n }
		durMS := num("durationMs", "durationMS", "duration_ms", "duration")
		itemType := model.MsgTypePhoto
		messageType := model.MsgType(get("msgType"))
		rawType := messageType
		if rawType == "" {
			rawType = model.MsgType(get("type"))
		}
		id := model.ID(get("msgId", "msg_id"))
		recalled := rawType == model.MsgTypeUndo || rawType == "20" || flag("recalled", "isRecalled", "isUndo")
		deleted := rawType == MsgTypeDeleteAll || rawType == model.MsgTypeDelete || rawType == "-27" ||
			flag("deletedForEveryone", "deletedForMe", "isDeleted", "deleted")
		expired := flag("expired", "isExpired", "is_expired", "mediaExpired", "cloudExpired", "expiredMedia")
		if recalled || deleted || expired {
			out = append(out, Card{Type: model.MsgTypeUndo, AlbumItemID: id, AlbumIndex: idx, AlbumTotal: len(rawItems),
				IsAlbum: true, Recalled: recalled || deleted, DeletedForEveryone: deleted, Expired: expired})
			continue
		}
		expiry := num("expired_time", "expiredTime", "expireTime")
		if expiry > 0 && expiry < 1_000_000_000_000 {
			expiry *= 1000
		}
		if rawType != "" {
			switch rawType {
			case model.MsgTypePhoto, "2", "11", "photo", "chat.photo.2":
			case model.MsgTypeVideo, "18", "video":
				itemType = model.MsgTypeVideo
			case MsgTypeDoodle, "5":
				itemType = MsgTypeDoodle
			default:
				// A full message may be a service event, file or text with
				// its own href. Never reinterpret it as a photo. Inline
				// attachment "type" fields have a different meaning.
				if messageType != "" {
					out = append(out, Card{Type: messageType, AlbumItemID: id, IsAlbum: true, AlbumIndex: idx, AlbumTotal: len(rawItems)})
					continue
				}
			}
		} else if get("videoUrl") != "" || durMS > 0 {
			itemType = model.MsgTypeVideo
		}
		source, hd := get("href", "url", "videoUrl", "normalUrl", "oriUrl"), get("hd", "hdUrl", "hd_url", "oriUrl", "originalUrl")
		var original string
		if itemType == model.MsgTypePhoto || itemType == MsgTypeDoodle {
			source, hd, original = photoSources(source, obj, body, subP)
		}
		albumID := extractAlbumID(obj, subP)
		if albumID == "" {
			albumID = extractAlbumID(body, subP)
		}
		out = append(out, Card{
			Type:             itemType,
			URL:              source,
			HDURL:            hd,
			OriginalURL:      original,
			PhotoOrientation: photoOrientation(subP, body, obj),
			Thumbnail:        get("thumb", "thumbUrl", "thumbnail", "poster"),
			PreviewThumb:     inlinePhotoThumb(get("previewThumb", "preview_thumb")),
			Caption:          get("caption", "title", "description"),
			FileName:         get("fileName", "filename", "file_name"),
			Checksum:         get("checksum", "oriCheckSum", "md5"),
			AlbumItemID:      id,
			AlbumItemExpires: expiry,
			Width:            int(num("width", "w")),
			Height:           int(num("height", "h")),
			DurationMS:       durMS,
			Size:             num("fileSize", "totalSize", "size", "fSize"),
			AlbumID:          albumID,
			AlbumIndex:       idx,
			AlbumTotal:       max(len(rawItems), int(num("totalItemInGroup", "total_item_in_group", "total"))),
			IsAlbum:          true,
		})
	}
	return out
}

func normalizeStickerCardURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}

func parseStickerCard(a, p map[string]json.RawMessage, fallbackURL, fallbackThumb string) *StickerCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		return payloadText(p, keys...)
	}
	num := func(keys ...string) int64 { n, _ := strconv.ParseInt(get(keys...), 10, 64); return n }
	cateID := model.ID(get("cateId", "catId", "cate_id"))
	packID := model.ID(get("packId", "pack_id"))
	if packID.IsEmpty() {
		packID = cateID
	}
	if cateID.IsEmpty() {
		cateID = packID
	}
	sc := &StickerCard{
		PackID:          packID,
		CateID:          cateID,
		StickerID:       model.ID(get("stickerId", "sticker_id", "id", "emoId")),
		Type:            int(num("stickerType", "type")),
		URL:             normalizeStickerCardURL(get("stickerUrl", "href", "url")),
		AnimURL:         normalizeStickerCardURL(get("stickerWebpUrl", "animUrl", "webpUrl")),
		SpriteURL:       normalizeStickerCardURL(get("stickerSpriteUrl", "spriteUrl")),
		GifURL:          normalizeStickerCardURL(get("stickerGifUrl", "gifUrl")),
		Checksum:        get("checksum", "oriCheckSum"),
		Text:            get("text", "title"),
		TotalFrames:     int(num("totalFrames", "total_frames", "frames")),
		FrameDurationMS: int(num("frameDuration", "duration", "durationMs", "duration_ms")),
		Ext:             int(num("ext", "stickerExt")),
		Fkey:            int(num("fkey", "fKey")),
		EffectID:        int(num("effectId", "effect_id")),
	}
	if sc.URL == "" {
		sc.URL = normalizeStickerCardURL(fallbackURL)
	}
	if sc.URL == "" {
		sc.URL = normalizeStickerCardURL(fallbackThumb)
	}
	if sc.AnimURL == "" && sc.SpriteURL != "" {
		sc.AnimURL = sc.SpriteURL
	}
	if sc.AnimURL == "" && sc.GifURL != "" {
		sc.AnimURL = sc.GifURL
	}
	if animated, ok := payloadBool(a, "animated", "isAnimated"); ok {
		sc.Animated = animated
	} else if animated, ok := payloadBool(p, "animated", "isAnimated"); ok {
		sc.Animated = animated
	} else {
		sc.Animated = sc.AnimURL != "" || sc.SpriteURL != "" || sc.GifURL != "" || sc.TotalFrames > 1 || sc.Type > 1 || sc.Ext == 2
	}
	return sc
}

func parseVoiceCard(a, p map[string]json.RawMessage, fallbackURL string, durationMS, size int64) *VoiceCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		return payloadText(p, keys...)
	}
	vc := &VoiceCard{
		URL:        get("m4aUrl", "voiceUrl", "aac", "amr", "href", "url"),
		DurationMS: durationMS,
		Size:       size,
		VoiceType:  int(payloadNumber(a, "voiceType", "type")),
	}
	if vc.VoiceType == 0 {
		vc.VoiceType = int(payloadNumber(p, "voiceType", "type"))
	}
	if vc.URL == "" {
		vc.URL = fallbackURL
	}
	for _, holder := range []map[string]json.RawMessage{a, p} {
		for _, key := range []string{"waveform", "wave", "amplitudes", "peaks"} {
			if raw, ok := holder[key]; ok && len(raw) > 0 {
				if wf := parseWaveform(raw); len(wf) > 0 {
					vc.Waveform = wf
					return vc
				}
			}
		}
	}
	return vc
}

func parseWaveform(raw json.RawMessage) []int {
	if arr := payloadArray(raw); len(arr) > 0 {
		out := make([]int, 0, min(len(arr), 256))
		for _, item := range arr {
			if len(out) >= 256 {
				break
			}
			var n int
			if json.Unmarshal(item, &n) == nil {
				out = append(out, n)
			}
		}
		return out
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		parts := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' })
		out := make([]int, 0, min(len(parts), 256))
		for _, part := range parts {
			if len(out) >= 256 {
				break
			}
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}

func extractDomain(explicit, rawURL string) string {
	if explicit != "" {
		if u, err := url.Parse(explicit); err == nil && u.Hostname() != "" {
			return u.Hostname()
		}
		return explicit
	}
	if u, err := url.Parse(rawURL); err == nil {
		return u.Hostname()
	}
	return ""
}

func extractContactID(a, p map[string]json.RawMessage) model.ID {
	for _, holder := range []map[string]json.RawMessage{a, p} {
		if id := payloadText(holder, "contactId", "userId", "uid", "vCard"); id != "" {
			return model.ID(id)
		}
	}
	v := payloadText(a, "params")
	if len(v) > 0 && len(v) <= 32 && strings.Trim(v, "0123456789") == "" {
		return model.ID(v)
	}
	return ""
}

func parseContactCard(a, p map[string]json.RawMessage, uid model.ID, name, avatar, action string) *ContactCard {
	descObj := payloadObject(a["description"])
	if descObj == nil {
		descObj = payloadObject(p["description"])
	}
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(descObj, keys...)
	}
	getBool := func(keys ...string) (bool, bool) {
		if v, ok := payloadBool(a, keys...); ok {
			return v, true
		}
		if v, ok := payloadBool(p, keys...); ok {
			return v, true
		}
		return payloadBool(descObj, keys...)
	}
	phone := get("phone", "phoneNumber", "phone_num")
	qrCodeURL := get("qrCodeUrl", "qr_code_url", "qrUrl", "qr_url", "qrcodeUrl")
	oaShortLink := get("oaShortLink", "oa_short_link", "shortLink", "oaLink")
	if name == "" {
		name = get("name", "displayName", "dName", "title")
	}
	if avatar == "" {
		avatar = get("avatar", "thumb", "thumbUrl")
	}
	isOA := action == "recommened.vip" || action == "recommened.oa" || action == "recommended.oa" || oaShortLink != ""
	if v, ok := getBool("isOA", "isOa", "is_oa"); ok {
		isOA = v
	}
	oaVerified := false
	if v, ok := getBool("oaVerified", "oa_verified", "isVerified", "is_verified", "verified", "enableIconOAVerify"); ok {
		oaVerified = v
	} else if isOA {
		oaVerified = true
	}
	return &ContactCard{
		UID:         uid,
		Name:        name,
		Avatar:      avatar,
		Phone:       phone,
		QRCodeURL:   qrCodeURL,
		OAShortLink: oaShortLink,
		IsOA:        isOA,
		OAVerified:  oaVerified,
	}
}

func payloadVoterIDs(raw json.RawMessage) []model.ID {
	items := payloadArray(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]model.ID, 0, min(len(items), 128))
	for _, item := range items {
		if len(out) >= 128 {
			break
		}
		trimmed := bytes.TrimSpace(item)
		if len(trimmed) == 0 {
			continue
		}
		if trimmed[0] == '{' {
			if obj := payloadObject(trimmed); obj != nil {
				if s := payloadText(obj, "uid", "id", "userId"); s != "" {
					out = append(out, model.ID(s))
				}
			}
			continue
		}
		var id model.ID
		if json.Unmarshal(trimmed, &id) == nil && !id.IsEmpty() {
			out = append(out, id)
		}
	}
	return out
}

func parsePollCard(a, p map[string]json.RawMessage, pollID model.ID, title string) *PollCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		return payloadText(p, keys...)
	}
	num := func(keys ...string) int64 { n, _ := strconv.ParseInt(get(keys...), 10, 64); return n }
	flag := func(keys ...string) bool {
		if v, ok := payloadBool(a, keys...); ok {
			return v
		}
		v, _ := payloadBool(p, keys...)
		return v
	}
	pc := &PollCard{
		PollID:          pollID,
		Question:        get("question", "title"),
		CreatorID:       model.ID(get("creator", "creatorId", "creator_id")),
		CreatorName:     get("creatorName", "creator_name", "creatorDName", "dName"),
		Closed:          flag("closed", "isClosed", "is_closed"),
		ExpiredAt:       num("expired_time", "expiredTime", "expireTime", "endTime"),
		AllowMulti:      flag("allow_multi_choices", "allowMultiChoices", "allowMulti"),
		AllowAddOption:  flag("allow_add_new_option", "allowAddNewOption", "allowAddOption"),
		Anonymous:       flag("is_anonymous", "isAnonymous", "anonymous"),
		HideVotePreview: flag("hide_vote_preview", "hideVotePreview"),
		Locked:          flag("is_locked", "isLocked", "locked", "cannotChangeVote", "blockChangeVote"),
	}
	if pc.PollID.IsEmpty() {
		pc.PollID = model.ID(get("id"))
	}
	if pc.Question == "" {
		pc.Question = title
	}
	votedSet := map[model.ID]bool{}
	for _, holder := range []map[string]json.RawMessage{a, p} {
		for _, k := range []string{"votedOptionIds", "voted_options", "myVotes", "selectedOptions"} {
			for _, id := range payloadIDs(holder[k]) {
				votedSet[id] = true
			}
		}
	}
	rawOpts := payloadArray(p["options"])
	if len(rawOpts) == 0 {
		rawOpts = payloadArray(a["options"])
	}
	total := 0
	for _, raw := range rawOpts {
		if len(pc.Options) >= 64 {
			break
		}
		obj := payloadObject(raw)
		if obj == nil {
			continue
		}
		optID := model.ID(payloadText(obj, "option_id", "optionId", "id"))
		votes := int(payloadNumber(obj, "vote", "votes", "totalVote", "count"))
		voters := payloadVoterIDs(obj["voters"])
		if len(voters) == 0 {
			voters = payloadVoterIDs(obj["voterIds"])
		}
		if len(voters) == 0 {
			voters = payloadVoterIDs(obj["voter_ids"])
		}
		if len(voters) == 0 {
			voters = payloadVoterIDs(obj["uidVoters"])
		}
		var voterIDs []string
		if len(voters) > 0 {
			voterIDs = make([]string, len(voters))
			for idx, vID := range voters {
				voterIDs[idx] = vID.String()
			}
		}
		if votes == 0 && len(voters) > 0 {
			votes = len(voters)
		}
		voted, hasVoted := payloadBool(obj, "voted", "isVoted", "is_voted", "selfVoted", "self_voted", "selected")
		if !hasVoted && !optID.IsEmpty() && votedSet[optID] {
			voted = true
		}
		total += votes
		pc.Options = append(pc.Options, PollOptionCard{
			OptionID: optID,
			Content:  payloadText(obj, "content", "title", "text"),
			Votes:    votes,
			Voters:   voters,
			VoterIDs: voterIDs,
			Voted:    voted,
		})
	}
	if explicitTotal := int(num("totalVotes", "total_votes", "totalVote")); explicitTotal > total {
		total = explicitTotal
	}
	pc.TotalVotes = total
	return pc
}

func parseReminderCard(a, p map[string]json.RawMessage, origType model.MsgType, topicID model.ID, title string, startMS int64) *ReminderCard {
	actionData := findActionData(p, "action.open.calendar.event")
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(actionData, keys...)
	}
	num := func(keys ...string) int64 { n, _ := strconv.ParseInt(get(keys...), 10, 64); return n }
	myResp := strings.ToLower(get("myResponse", "myStatus", "userResponse", "responseStatus"))
	switch myResp {
	case "1", "accept", "accepted":
		myResp = "accept"
	case "2", "decline", "declined", "reject":
		myResp = "decline"
	default:
		myResp = ""
	}
	rc := &ReminderCard{
		ID:           topicID,
		Title:        get("title", "content", "message"),
		StartMS:      startMS,
		DurationMS:   num("duration", "durationMs"),
		Repeat:       int(num("repeat", "repeatMode")),
		CreatorID:    model.ID(get("creatorId", "creator_id", "creator")),
		CreatorName:  get("creatorName", "creator_name", "dName"),
		AcceptCount:  int(num("acceptCount", "totalAccept", "accept")),
		DeclineCount: int(num("declineCount", "totalDecline", "decline")),
		MyResponse:   myResp,
		State:        strings.ToLower(get("reminderState", "eventState", "cardType", "state")),
		Completed:    origType == MsgTypeReminderDone,
	}
	if rc.ID.IsEmpty() {
		rc.ID = model.ID(get("reminderId", "eventId", "topicId", "id"))
	}
	if rc.Title == "" {
		rc.Title = title
	}
	if rc.StartMS == 0 {
		rc.StartMS = num("startTime", "start_time", "startDate", "dueDate")
	}
	if done, ok := payloadBool(a, "completed", "done"); ok {
		rc.Completed = done
	} else if done, ok := payloadBool(p, "completed", "done"); ok {
		rc.Completed = done
	}
	rawResp := payloadArray(p["responses"])
	if len(rawResp) == 0 {
		rawResp = payloadArray(a["responses"])
	}
	for _, raw := range rawResp {
		if len(rc.Responses) >= 64 {
			break
		}
		obj := payloadObject(raw)
		if obj == nil {
			continue
		}
		st := payloadText(obj, "status", "response", "state")
		switch st {
		case "1", "accept", "accepted":
			st = "accept"
		case "2", "decline", "declined", "reject":
			st = "decline"
		}
		rc.Responses = append(rc.Responses, ReminderResponse{
			UID:    model.ID(payloadText(obj, "uid", "userId", "id")),
			Name:   payloadText(obj, "name", "dName", "displayName"),
			Status: st,
		})
	}
	return rc
}

func parseNotePinCard(a, p map[string]json.RawMessage, origType model.MsgType, topicID model.ID, title string) *NotePinCard {
	actionData := findActionData(p, "action.open.grouptopic.detail")
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(actionData, keys...)
	}
	kind := get("kind", "noteType", "pinAction")
	if kind == "" {
		switch origType {
		case MsgTypePinEvent:
			kind = "pin"
		case MsgTypeTopicEvent:
			kind = "topic"
		default:
			if get("pinAct") == "2" || strings.Contains(strings.ToLower(get("action", "eventType")), "unpin") {
				kind = "unpin"
			} else if get("pinAct") == "1" || strings.Contains(strings.ToLower(get("action", "eventType")), "pin") || get("global_msg_id", "globalMsgId") != "" {
				kind = "pin"
			} else {
				kind = "note"
			}
		}
	}
	pinned := kind == "pin"
	switch get("pinAct") {
	case "1":
		pinned = true
	case "0", "2":
		pinned = false
	default:
		if v, ok := payloadBool(a, "pinned"); ok {
			pinned = v
		} else if v, ok := payloadBool(p, "pinned"); ok {
			pinned = v
		} else if v, ok := payloadBool(actionData, "pinned"); ok {
			pinned = v
		}
	}
	np := &NotePinCard{
		Kind:        kind,
		TopicID:     topicID,
		TargetMsgID: model.ID(get("global_msg_id", "globalMsgId", "targetMsgId", "msgId")),
		Title:       get("title", "body", "content"),
		CreatorID:   model.ID(get("creatorId", "senderUid", "actorId", "uid")),
		CreatorName: get("creatorName", "senderName", "actorName", "dName"),
		Pinned:      pinned,
	}
	if np.TopicID.IsEmpty() {
		np.TopicID = model.ID(get("topicId", "noteId", "id"))
	}
	if np.Title == "" {
		np.Title = title
	}
	return np
}

func parseProductCard(a, p, z map[string]json.RawMessage, catalogID, productID model.ID, title, desc, thumb, rawURL string) *ProductCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(z, keys...)
	}
	flag := func(keys ...string) bool {
		if v, ok := payloadBool(a, keys...); ok {
			return v
		}
		if v, ok := payloadBool(p, keys...); ok {
			return v
		}
		v, _ := payloadBool(z, keys...)
		return v
	}
	photos := payloadStrings(a["product_photos"])
	if len(photos) == 0 {
		photos = payloadStrings(a["photos"])
	}
	if len(photos) == 0 {
		photos = payloadStrings(p["product_photos"])
	}
	if len(photos) == 0 {
		photos = payloadStrings(p["photos"])
	}
	if len(photos) == 0 {
		photos = payloadStrings(z["product_photos"])
	}
	if len(photos) == 0 {
		photos = payloadStrings(z["photos"])
	}
	if len(photos) == 0 && thumb != "" {
		photos = []string{thumb}
	}
	return &ProductCard{
		CatalogID:   catalogID,
		CatalogName: get("catalog_name", "catalogName"),
		ProductID:   productID,
		Title:       get("product_name", "title", "name"),
		Price:       get("price"),
		Currency:    get("currency_unit", "currencyUnit", "currency"),
		Description: desc,
		Photos:      photos,
		URL:         rawURL,
		Unavailable: flag("deleted", "isDeleted", "is_deleted", "unavailable", "noExist"),
	}
}

func hasTransferFields(objs ...map[string]json.RawMessage) bool {
	for _, m := range objs {
		if m == nil {
			continue
		}
		if payloadText(m, "bank_number", "bankNumber", "numAccBank", "accountNumber", "account_no") != "" {
			return true
		}
		if payloadText(m, "bin", "bankBin", "bank_bin", "binBank") != "" && payloadText(m, "holder_name", "holderName", "nameAccBank", "accountName") != "" {
			return true
		}
	}
	return false
}

func parseTransferCard(a, p, z map[string]json.RawMessage) *TransferCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(z, keys...)
	}
	return &TransferCard{
		AccountID:     model.ID(get("account_id", "accountId")),
		BankBIN:       get("bin", "bankBin", "bank_bin", "binBank"),
		BankName:      get("bankName", "bank_name", "bankShortName"),
		BankLogo:      get("bankLogo", "bank_logo", "logo", "logoUrl", "icon"),
		AccountNumber: get("bank_number", "bankNumber", "numAccBank", "accountNumber", "account_no"),
		HolderName:    get("holder_name", "holderName", "nameAccBank", "accountName"),
		Amount:        get("amount"),
		Note:          get("note", "description", "desc", "memo"),
		QRData:        get("qrData", "qr_data", "qr_code", "qrCode", "vietqr", "vietQR"),
	}
}

func parseForwardCard(a, p map[string]json.RawMessage, origType model.MsgType, title string) (*ForwardCard, []Card) {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		return payloadText(p, keys...)
	}
	fc := &ForwardCard{
		Title:          get("bundleTitle", "title"),
		SourceThreadID: model.ID(get("sourceThreadId", "srcThreadId", "threadId")),
		SourceName:     get("sourceName", "srcName", "groupName"),
		Count:          int(payloadNumber(a, "count", "total", "childnumber")),
		Single:         origType == MsgTypeShareForward,
	}
	if fc.Title == "" {
		fc.Title = title
	}
	rawItems := payloadArray(a["items"])
	if len(rawItems) == 0 {
		rawItems = payloadArray(a["msgList"])
	}
	if len(rawItems) == 0 {
		rawItems = payloadArray(a["forwardItems"])
	}
	if len(rawItems) == 0 {
		rawItems = payloadArray(p["items"])
	}
	if len(rawItems) == 0 {
		rawItems = payloadArray(p["msgList"])
	}
	var cards []Card
	for _, raw := range rawItems {
		if len(fc.Items) >= 64 {
			break
		}
		obj := payloadObject(raw)
		if obj == nil {
			continue
		}
		itemType := model.MsgType(payloadText(obj, "msgType", "type"))
		if itemType == "" {
			itemType = model.MsgTypeText
		}
		fi := ForwardItem{
			MsgID:       model.ID(payloadText(obj, "msgId", "globalMsgId", "id")),
			Type:        itemType,
			AuthorID:    model.ID(payloadText(obj, "uidFrom", "authorId", "senderId", "uid")),
			AuthorName:  payloadText(obj, "dName", "authorName", "senderName", "author"),
			Text:        payloadText(obj, "text", "content", "title"),
			TimestampMS: payloadNumber(obj, "ts", "timestamp", "at"),
			Source:      payloadText(obj, "source", "src"),
			URL:         payloadText(obj, "href", "url"),
			Thumbnail:   payloadText(obj, "thumb", "thumbUrl"),
		}
		fc.Items = append(fc.Items, fi)
		cards = append(cards, Card{
			Type:        fi.Type,
			Title:       fi.AuthorName,
			Description: fi.Text,
			URL:         fi.URL,
			Thumbnail:   fi.Thumbnail,
		})
	}
	if fc.Count < len(fc.Items) {
		fc.Count = len(fc.Items)
	}
	if !fc.Single && fc.Count == 1 && len(fc.Items) <= 1 && origType != MsgTypeMultiForward {
		if singleFlag, ok := payloadBool(a, "single", "isSingle"); ok {
			fc.Single = singleFlag
		}
	}
	return fc, cards
}

func parseSystemEventCard(a, p map[string]json.RawMessage, origType model.MsgType, action, title, desc string) *SystemEventCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		return payloadText(p, keys...)
	}
	act := get("subType", "eventType", "act")
	if act == "" {
		act = action
	}
	if act == "" || act == "msginfo.actionlist" {
		if origType == MsgTypeKickGroup {
			act = "kick_member"
		} else if origType == MsgTypeDisbandGroup {
			act = "disperse"
		} else if sub := payloadText(p, "action", "subType", "type"); sub != "" {
			act = sub
		}
	}
	cardKind := strings.ToLower(get("cardKind", "card_kind"))
	lowAct := strings.ToLower(act)
	if cardKind == "" {
		switch {
		case strings.Contains(lowAct, "e2ee_undecipher") || strings.Contains(lowAct, "cannot_decipher"):
			cardKind = "e2ee_undecipherable"
		case strings.Contains(lowAct, "e2ee_wait"):
			cardKind = "e2ee_waiting"
		case strings.Contains(lowAct, "e2ee"):
			cardKind = "e2ee_banner"
		case strings.Contains(lowAct, "new_friend") || strings.Contains(lowAct, "accept_friend"):
			cardKind = "new_friend"
		case strings.Contains(lowAct, "sent_request") || strings.Contains(lowAct, "friend_request"):
			cardKind = "sent_request"
		case strings.Contains(lowAct, "group_onboard") || strings.Contains(lowAct, "create_group"):
			cardKind = "group_onboard"
		}
	}
	sec := &SystemEventCard{
		Action:      act,
		ActorID:     model.ID(get("actorId", "sourceId", "creatorId", "uid")),
		ActorName:   get("actorName", "sourceName", "dName"),
		ActorAvatar: get("actorAvatar", "sourceAvatar", "avatar", "thumb"),
		GroupName:   get("groupName", "newName"),
		Summary:     title,
		InviteLink:  get("inviteLink", "groupLink", "link", "href", "url"),
		CardKind:    cardKind,
	}
	if sec.Summary == "" {
		sec.Summary = desc
	}
	rawTargets := payloadArray(p["updateMembers"])
	if len(rawTargets) == 0 {
		rawTargets = payloadArray(a["updateMembers"])
	}
	if len(rawTargets) == 0 {
		rawTargets = payloadArray(p["targets"])
	}
	if len(rawTargets) == 0 {
		rawTargets = payloadArray(a["targets"])
	}
	if len(rawTargets) == 0 {
		rawTargets = payloadArray(p["members"])
	}
	for _, raw := range rawTargets {
		if len(sec.Targets) >= 64 {
			break
		}
		if obj := payloadObject(raw); obj != nil {
			uid := model.ID(payloadText(obj, "id", "uid", "userId"))
			name := payloadText(obj, "dName", "displayName", "name")
			if !uid.IsEmpty() || name != "" {
				sec.Targets = append(sec.Targets, EventTarget{UID: uid, Name: name})
			}
			continue
		}
		var uid model.ID
		if json.Unmarshal(raw, &uid) == nil && !uid.IsEmpty() {
			sec.Targets = append(sec.Targets, EventTarget{UID: uid})
		}
	}
	if len(sec.Targets) == 0 {
		for _, uid := range payloadIDs(p["targetIds"]) {
			sec.Targets = append(sec.Targets, EventTarget{UID: uid})
		}
	}
	return sec
}

func parseCallCard(a, p map[string]json.RawMessage, action string, durationMS int64) *CallCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		return payloadText(p, keys...)
	}
	num := func(keys ...string) int64 { n, _ := strconv.ParseInt(get(keys...), 10, 64); return n }
	flag := func(keys ...string) bool {
		if v, ok := payloadBool(a, keys...); ok {
			return v
		}
		v, _ := payloadBool(p, keys...)
		return v
	}
	enableCallback := false
	if v, ok := payloadBool(p, "isEnableCallback", "enableCallback", "enable_callback", "canCallback"); ok {
		enableCallback = v
	} else if v, ok := payloadBool(a, "isEnableCallback", "enableCallback", "enable_callback", "canCallback"); ok {
		enableCallback = v
	}
	reasonRaw := strings.ToLower(strings.TrimSpace(get("reason", "endReason", "callReason", "reasonCode")))
	reason := int(num("reason", "endReason", "callReason", "reasonCode"))
	if reason == 0 && reasonRaw != "" {
		switch reasonRaw {
		case "busy":
			reason = 1
		case "timeout", "no_answer", "noanswer":
			reason = 2
		case "rejected", "reject", "declined":
			reason = 3
		case "canceled", "cancelled", "cancel":
			reason = 4
		case "caller_cancel":
			reason = 5
		}
	}
	cc := &CallCard{
		CallID:         model.ID(get("callId", "call_id", "id")),
		Action:         action,
		GroupCall:      flag("isGroupCall", "groupCall", "isGroup"),
		Reason:         reason,
		EnableCallback: enableCallback,
		Read:           flag("isRead", "read", "seen"),
	}
	if v, ok := payloadBool(p, "isCaller", "is_caller"); ok {
		cc.IsCaller = v
		cc.HasIsCaller = true
	} else if v, ok := payloadBool(a, "isCaller", "is_caller"); ok {
		cc.IsCaller = v
		cc.HasIsCaller = true
	}
	callType := strings.ToLower(get("callType", "call_type", "mediaType"))
	callTypeNum := strings.ToLower(get("calltype"))
	isVideo := flag("isVideo", "video") || strings.Contains(callType, "video") || callType == "3" || callTypeNum == "1" || callTypeNum == "3"
	switch {
	case cc.GroupCall && isVideo:
		cc.CallType = "group_video"
	case cc.GroupCall:
		cc.CallType = "group_voice"
	case isVideo:
		cc.CallType = "video"
	default:
		cc.CallType = "voice"
	}
	dir := strings.ToLower(get("direction", "callState", "state"))
	missed := action == "recommened.misscall" || flag("missed", "isMissed") || dir == "missed"
	switch action {
	case "recommened.misscall":
		dir = "missed"
	case "recommened.receivecall":
		if dir == "" {
			dir = "incoming"
		}
	case "recommened.calling":
		if dir == "" {
			dir = "outgoing"
		}
	case "recommened.calltime":
		if dir == "" {
			dir = "completed"
		}
	}
	if missed {
		dir = "missed"
	} else if cc.HasIsCaller {
		if cc.IsCaller {
			dir = "outgoing"
		} else {
			dir = "incoming"
		}
	}
	if dir == "" {
		dir = "outgoing"
	}
	cc.Direction = dir
	cc.Missed = missed

	// Upstream r6Qt (compact-app-pc.pretty.js:735739): params.duration ?? content.duration
	// is ALWAYS in seconds — never divide seconds >= 1000 by 1000!
	var sec int64
	hasSec := false
	for _, holder := range []map[string]json.RawMessage{p, a} {
		for _, k := range []string{"duration", "durationSec", "callTime", "call_time"} {
			if raw := strings.TrimSpace(payloadText(holder, k)); raw != "" {
				if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
					sec = n
					hasSec = true
					break
				}
			}
		}
		if hasSec {
			break
		}
	}
	if !hasSec {
		if ms := payloadNumber(p, "durationMs", "durationMS", "duration_ms"); ms > 0 {
			sec = ms / 1000
			hasSec = true
		} else if ms := payloadNumber(a, "durationMs", "durationMS", "duration_ms"); ms > 0 {
			sec = ms / 1000
			hasSec = true
		} else if durationMS > 0 {
			sec = durationMS / 1000
		}
	}
	if sec < 0 {
		sec = 0
	}
	cc.DurationSec = sec
	return cc
}

func parseOACard(rawArr []json.RawMessage, a, p, z map[string]json.RawMessage, msgType model.MsgType, title, desc, thumb string) *TemplateCard {
	tc := parseTemplateCard(a, p, z, msgType, title, desc, thumb)
	if tc == nil {
		tc = &TemplateCard{Format: "oa"}
	}

	// Official Zalo PC chat.list.action JSON array payloads:
	// [{"type":"l.a.header.full","title":...,"thumb":...,"description":...,"href":...},
	//  {"type":"l.a.child.full","title":...,"thumb":...,"href":...,"action":...}]
	items := rawArr
	if len(items) == 0 && a != nil {
		if elems := payloadArray(a["elements"]); len(elems) > 0 {
			if first := payloadObject(elems[0]); first != nil && strings.HasPrefix(strings.ToLower(payloadText(first, "type")), "l.a.") {
				items = elems
			}
		}
	}
	if len(items) > 0 {
		tc.Format = "oa"
		tc.IsECard = false
		if len(tc.Data) == 0 {
			if rawBytes, err := json.Marshal(items); err == nil && len(rawBytes) <= MaxPayload {
				tc.Data = rawBytes
			}
		}
		for idx, rawItem := range items {
			obj := payloadObject(rawItem)
			if obj == nil {
				continue
			}
			itemType := strings.ToLower(payloadText(obj, "type"))
			subParams := payloadObject(obj["params"])
			itemGet := func(keys ...string) string {
				if s := payloadText(obj, keys...); s != "" {
					return s
				}
				return payloadText(subParams, keys...)
			}
			actionType := itemGet("actionType", "action")
			// These are row layouts, not commands. Preserve other explicit
			// type values so unknown actions cannot degrade to URL buttons.
			if actionType == "" && !strings.HasPrefix(itemType, "l.a.") && itemType != "action" && itemType != "button" {
				actionType = itemType
			}
			isHeader := strings.Contains(itemType, "header") || (idx == 0 && !strings.Contains(itemType, "child") && !strings.Contains(itemType, "action") && tc.Title == "" && tc.BannerURL == "")
			switch {
			case isHeader:
				if t := itemGet("title", "text", "header"); t != "" {
					tc.Title = t
				}
				if d := itemGet("description", "desc", "subtitle", "subTitle"); d != "" {
					tc.Subtitle = d
				}
				if img := itemGet("thumb", "thumbUrl", "image", "banner", "cover", "photo"); img != "" {
					tc.BannerURL = img
				}
				if u := itemGet("href", "url"); u != "" {
					tc.HeaderURL = u
				}
				tc.HeaderActionType = itemGet("action", "actionType")
				tc.HeaderActionData = itemGet("actionData", "data", "params")
				if itemType == "l.a.header.only" {
					tc.HeaderOnly = true
				}
			case strings.HasPrefix(itemType, "l.a.action") || itemType == "action" || itemType == "button":
				if len(tc.Actions) < 16 {
					tc.Actions = append(tc.Actions, TemplateAction{
						Label:      itemGet("title", "label", "text"),
						ActionType: actionType,
						ActionData: itemGet("actionData", "data", "params"),
						URL:        itemGet("url", "href"),
					})
				}
			default:
				if len(tc.Children) < 16 {
					tc.Children = append(tc.Children, TemplateChild{
						Type:       itemType,
						Title:      itemGet("title", "text", "label"),
						Subtitle:   itemGet("description", "desc", "subtitle"),
						ThumbURL:   itemGet("thumb", "thumbUrl", "image", "icon"),
						ActionType: actionType,
						ActionData: itemGet("actionData", "data", "params"),
						URL:        itemGet("href", "url"),
					})
				}
			}
		}
		return tc
	}

	// Distinguish chat.ecard (greeting card / sticker-carousel ECard) from OA cards.
	if msgType == MsgTypeECard {
		tc.Format = "ecard"
		tc.IsECard = true
		ecardGet := func(keys ...string) string {
			if s := payloadText(a, keys...); s != "" {
				return s
			}
			if s := payloadText(p, keys...); s != "" {
				return s
			}
			return payloadText(z, keys...)
		}
		if tc.BannerURL == "" {
			tc.BannerURL = ecardGet("banner", "image", "thumb", "bg", "background", "cover", "href")
		}
		if tc.Subtitle == "" {
			tc.Subtitle = ecardGet("msg", "message", "body", "content")
		}
		tc.ECardKind = strings.ToLower(ecardGet("ecardType", "ecardKind", "subType", "kind"))
		var rawStickers []json.RawMessage
		for _, holder := range []map[string]json.RawMessage{a, p, z} {
			if holder == nil {
				continue
			}
			for _, k := range []string{"stickers", "stickerList", "sticker_list", "items"} {
				if arr := payloadArray(holder[k]); len(arr) > 0 {
					if first := payloadObject(arr[0]); first != nil && (payloadText(first, "stickerId", "sticker_id", "stickerUrl", "catId", "cateId") != "" || strings.Contains(tc.ECardKind, "sticker")) {
						rawStickers = arr
						break
					}
				}
			}
			if len(rawStickers) > 0 {
				break
			}
		}
		for _, rawSt := range rawStickers {
			if len(tc.Stickers) >= 16 {
				break
			}
			obj := payloadObject(rawSt)
			if obj == nil {
				continue
			}
			subP := payloadObject(obj["params"])
			sc := parseStickerCard(obj, subP, payloadText(obj, "url", "href"), payloadText(obj, "thumb", "thumbUrl"))
			if sc != nil {
				tc.Stickers = append(tc.Stickers, *sc)
			}
		}
		if len(tc.Stickers) > 0 {
			tc.ECardKind = "sticker"
		} else if tc.ECardKind == "" {
			tc.ECardKind = "standard"
		}
		if len(tc.Actions) == 0 {
			for _, holder := range []map[string]json.RawMessage{a, p, z} {
				if holder == nil {
					continue
				}
				for _, k := range []string{"buttons", "btns", "btn"} {
					if rawBtns := payloadArray(holder[k]); len(rawBtns) > 0 {
						for _, rawBtn := range rawBtns {
							if len(tc.Actions) >= 16 {
								break
							}
							if obj := payloadObject(rawBtn); obj != nil {
								tc.Actions = append(tc.Actions, TemplateAction{
									Label:      payloadText(obj, "title", "label", "text"),
									ActionType: payloadText(obj, "actionType", "type", "action"),
									ActionData: payloadText(obj, "actionData", "data", "params"),
									URL:        payloadText(obj, "url", "href"),
								})
							}
						}
						break
					}
				}
				if len(tc.Actions) > 0 {
					break
				}
			}
		}
	}
	return tc
}

func parseTemplateCard(a, p, z map[string]json.RawMessage, msgType model.MsgType, title, desc, thumb string) *TemplateCard {
	get := func(keys ...string) string {
		if s := payloadText(a, keys...); s != "" {
			return s
		}
		if s := payloadText(p, keys...); s != "" {
			return s
		}
		return payloadText(z, keys...)
	}
	format := "oa"
	switch msgType {
	case MsgTypeZinstant:
		format = "zinstant"
	case MsgTypeZinstantV2:
		format = "zinstant_v2"
	case MsgTypeECard:
		format = "ecard"
	}
	sub := desc
	if sub == "" {
		sub = get("subtitle", "subTitle")
	}
	tc := &TemplateCard{
		Format:    format,
		Title:     title,
		Subtitle:  sub,
		BannerURL: thumb,
		IsECard:   msgType == MsgTypeECard,
	}
	if tc.BannerURL == "" {
		tc.BannerURL = get("banner", "image", "href")
	}
	if msgType == MsgTypeZinstantV2 {
		tc.applyZinstantV2(a, z)
	} else if rawData := a["zinstant_data"]; len(rawData) > 0 && len(rawData) <= MaxPayload {
		tc.Data = append(json.RawMessage(nil), rawData...)
	} else if rawData := a["data"]; len(rawData) > 0 && len(rawData) <= MaxPayload {
		tc.Data = append(json.RawMessage(nil), rawData...)
	} else if len(a["rows"]) > 0 || len(a["fields"]) > 0 || len(a["elements"]) > 0 {
		if rawObj, err := json.Marshal(a); err == nil && len(rawObj) <= MaxPayload {
			tc.Data = rawObj
		}
	}
	if msgType == MsgTypeZinstant {
		// The generic numeric params.type must not hide an item template ID.
		tc.TemplateID = get("templateId", "template_id", "zinstantId")
		tc.applyZinstantV1(p)
		if tc.TemplateID == "" {
			tc.TemplateID = get("type")
		}
	} else {
		tc.TemplateID = get("templateId", "template_id", "zinstantId", "type")
	}
	rawActions := payloadArray(a["actions"])
	if len(rawActions) == 0 {
		rawActions = payloadArray(p["actions"])
	}
	if len(rawActions) == 0 {
		rawActions = payloadArray(z["actions"])
	}
	for _, raw := range rawActions {
		if len(tc.Actions) >= 16 {
			break
		}
		obj := payloadObject(raw)
		if obj == nil {
			continue
		}
		actionData := payloadText(obj, "actionData", "data", "params")
		if actionData == "" && (msgType == MsgTypeZinstant || msgType == MsgTypeZinstantV2) {
			for _, key := range []string{"actionData", "data"} {
				if raw := bytes.TrimSpace(obj[key]); len(raw) > 0 && len(raw) <= MaxPayload && raw[0] == '{' {
					actionData = string(raw)
					break
				}
			}
		}
		tc.Actions = append(tc.Actions, TemplateAction{
			Label:      payloadText(obj, "title", "label", "text"),
			ActionType: payloadText(obj, "actionType", "type", "action"),
			ActionData: actionData,
			URL:        payloadText(obj, "url", "href"),
		})
	}
	return tc
}

func findActionData(p map[string]json.RawMessage, actionType string) map[string]json.RawMessage {
	for _, raw := range payloadArray(p["actions"]) {
		obj := payloadObject(raw)
		if obj != nil && payloadText(obj, "actionType") == actionType {
			return payloadObject(obj["actionData"])
		}
	}
	return nil
}

func classifyActionListCardType(a, p map[string]json.RawMessage) model.MsgType {
	for _, raw := range payloadArray(p["actions"]) {
		obj := payloadObject(raw)
		if obj == nil {
			continue
		}
		switch payloadText(obj, "actionType") {
		case "action.open.calendar.event":
			return MsgTypeReminder
		case "action.open.grouptopic.detail":
			return MsgTypeNotePin
		}
	}
	if isNotePinPayload(a, p) {
		return MsgTypeNotePin
	}
	return MsgTypeGroupEvent
}

func isNotePinPayload(a, p map[string]json.RawMessage) bool {
	act := strings.ToLower(payloadText(a, "action", "eventType"))
	if act == "" {
		act = strings.ToLower(payloadText(p, "action", "eventType"))
	}
	if strings.Contains(act, "pin") || strings.Contains(act, "note") || strings.Contains(act, "topic") {
		return true
	}
	return payloadText(a, "global_msg_id", "globalMsgId") != "" && payloadText(a, "topicId") != ""
}

// The V1 reader merges item and pcItem by key, with an independent shallow
// merge for their JSON-encoded bundle_data. Keep the original payload intact.
func (tc *TemplateCard) applyZinstantV1(params map[string]json.RawMessage) {
	base, pc := payloadObject(params["item"]), payloadObject(params["pcItem"])
	layout, ok := pc["layoutPC"]
	if !ok {
		layout = params["layoutType"]
	}
	if len(layout) > 0 {
		var value *int
		if json.Unmarshal(layout, &value) == nil {
			tc.LayoutType = value
		}
	}
	if base == nil && pc == nil {
		return
	}
	merge := func(common, override map[string]json.RawMessage) map[string]json.RawMessage {
		if common == nil {
			return override
		}
		maps.Copy(common, override)
		return common
	}
	bundle := merge(payloadObject(base["bundle_data"]), payloadObject(pc["bundle_data"]))
	item := merge(base, pc)
	// Only pass static display fields to the native renderer. Its fallback
	// treats arbitrary top-level scalar keys as user-visible table rows.
	for _, src := range []map[string]json.RawMessage{item, bundle} {
		if tc.TemplateID == "" {
			tc.TemplateID = payloadText(src, "templateId", "template_id", "zinstantId")
		}
		if tc.Title == "" {
			tc.Title = payloadText(src, "title")
		}
		if tc.Subtitle == "" {
			tc.Subtitle = payloadText(src, "description", "desc", "subtitle", "subTitle")
		}
		tc.setStaticTemplateRows(src)
	}
}

// PC 26.12.20 lazy/19: zinstant_msg is independent of the template body.
// Only consume already-readable display fields. Never expose a transport
// wrapper, tracking fields or a template program as native table rows.
func (tc *TemplateCard) applyZinstantV2(a, z map[string]json.RawMessage) {
	meta := payloadObject(a["zinstant_msg"])
	for _, k := range []string{"layoutPC", "layoutType"} {
		var layout *int
		if json.Unmarshal(meta[k], &layout) == nil && layout != nil && *layout >= 0 && *layout <= 2 {
			tc.LayoutType = layout
			break
		}
	}
	if tc.Title == "" {
		tc.Title = zinstantPreview(meta)
	}
	tc.setStaticTemplateRows(z)
	tc.setStaticTemplateRows(a)
}

func zinstantPreview(meta map[string]json.RawMessage) string {
	custom := payloadObject(meta["customMsg"])
	msg := payloadObject(custom["msg"])
	var text string
	if json.Unmarshal(msg["vi"], &text) != nil || isRawJSONLeak(text) || isWirePlaceholderTitle(text) {
		return ""
	}
	return text
}

func (tc *TemplateCard) setStaticTemplateRows(src map[string]json.RawMessage) {
	if len(tc.Data) != 0 || len(src) == 0 {
		return
	}
	rows := make(map[string]json.RawMessage)
	for _, key := range []string{"rows", "items", "fields", "elements"} {
		if raw := bytes.TrimSpace(src[key]); len(raw) > 0 && raw[0] == '[' {
			rows[key] = raw
		}
	}
	if len(rows) > 0 {
		if data, err := json.Marshal(rows); err == nil && len(data) <= MaxPayload {
			tc.Data = data
		}
	}
}
