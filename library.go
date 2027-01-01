package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

const (
	libraryTabMedia = 0 // Ảnh/Video (STR_MENU_PHOTO_VIDEO)
	libraryTabFile  = 1 // File (STR_FILES)
	libraryTabLink  = 2 // Link (STR_LINKS)
)

const (
	libraryDateAll = iota
	libraryDateToday
	libraryDate7Days
	libraryDate30Days
)

// Exact original Zalo PC Media Store tabs from compact-app-pc.pretty.js
// (div_MediaStore_MediaTab / div_MediaStore_FileTab / div_MediaStore_LinkTab).
var libraryTabs = []string{"Ảnh/Video", "File", "Link"}

type chatLibrary struct {
	slot          int
	id            model.ID
	tab           int
	after         inbox.Message
	previous      []inbox.Message
	serverLastID  model.ID
	prevServerIDs []model.ID
	term          string
	senderFilter  string
	dateFilter    int
	typeFilter    int
	senders       []string
	serverNote    string
}

// libraryKind classifies a message for the shared media library strictly from
// its structured type/payload (never from plain text labels):
//
//	0 = excluded (plain text without links, recalled, transient, expired TTL, sticker)
//	1 = photo / GIF / album
//	2 = video
//	3 = file
//	4 = link
//	5 = voice
func libraryKind(m inbox.Message) int {
	if m.Recalled || m.Transient || m.Expire(time.Now().UnixMilli()) {
		return 0
	}
	c := m.Card()
	if c.Type == model.MsgTypeLink {
		if c.URL != "" || len(messageLinks(m)) > 0 {
			return 4
		}
		return 0
	}
	if len(messageLinks(m)) > 0 {
		return 4
	}
	if m.Image > 0 {
		return 1
	}
	switch c.Type {
	case model.MsgTypeVideo:
		return 2
	case model.MsgTypeVoice:
		return 5
	case model.MsgTypePhoto, model.MsgTypeGIF, inbox.MsgTypeDoodle, inbox.MsgTypePhotoGroup:
		return 1
	case model.MsgTypeFile:
		return 3
	}
	return 0
}

func libraryTabForKind(kind int) int {
	switch kind {
	case 1, 2:
		return libraryTabMedia
	case 3:
		return libraryTabFile
	case 4:
		return libraryTabLink
	default:
		return -1
	}
}

func libraryServerType(tab int) int {
	switch tab {
	case libraryTabMedia:
		return 1
	case libraryTabFile:
		return 2
	case libraryTabLink:
		return 3
	default:
		return 0
	}
}

func libraryItemExpired(m inbox.Message, nowMS int64) bool {
	if m.Recalled || m.DeletedForMe || m.Expired || m.Expire(nowMS) {
		return true
	}
	x := m.Details()
	if libraryMediaMarkedExpired(x.Payload, nowMS) {
		return true
	}
	kind := libraryKind(m)
	c := x.Card(m)
	switch kind {
	case 1:
		if m.Image > 0 {
			return false
		}
		if c.Type == inbox.MsgTypePhotoGroup && len(c.Items) > 0 {
			for _, it := range c.Items {
				if mediaURL(it.URL) || mediaURL(it.HDURL) || mediaURL(it.Thumbnail) {
					return false
				}
			}
			return true
		}
		return !mediaURL(c.URL) && !mediaURL(c.HDURL) && !mediaURL(c.Thumbnail) && !mediaURL(m.Thumb)
	case 2:
		return !mediaURL(c.URL)
	case 3:
		return !mediaURL(c.URL)
	case 4:
		if len(messageLinks(m)) > 0 {
			return false
		}
		_, ok := parseWebAddress(c.URL)
		return !ok
	}
	return false
}

func libraryFileCategory(ext string) int {
	switch strings.TrimPrefix(strings.ToLower(ext), ".") {
	case "pdf":
		return 1
	case "doc", "docx", "rtf", "txt", "odt":
		return 2
	case "xls", "xlsx", "csv", "ods":
		return 3
	case "ppt", "pptx", "odp":
		return 4
	default:
		return 5
	}
}

func libraryFileIcon(ext string) string {
	switch libraryFileCategory(ext) {
	case 1:
		return "search-media-icon-pdf"
	case 2:
		return "search-media-icon-word"
	case 3:
		return "search-media-icon-excel"
	case 4:
		return "search-media-icon-powerpoint"
	default:
		return "search-media-icon-file"
	}
}

func (l *chatLibrary) eligible(m inbox.Message) bool {
	return l.matchesFilters(m, time.Now())
}

func (l *chatLibrary) matchesFilters(m inbox.Message, now time.Time) bool {
	k := libraryKind(m)
	if libraryTabForKind(k) != l.tab {
		return false
	}
	if l.senderFilter != "" {
		want := searchFold(l.senderFilter)
		if searchFold(m.Sender) != want && m.UID != l.senderFilter {
			return false
		}
	}
	if l.dateFilter != libraryDateAll && m.At > 0 {
		at := time.UnixMilli(m.At)
		switch l.dateFilter {
		case libraryDateToday:
			y1, m1, d1 := now.Date()
			y2, m2, d2 := at.Date()
			if y1 != y2 || m1 != m2 || d1 != d2 {
				return false
			}
		case libraryDate7Days:
			if at.Before(now.AddDate(0, 0, -7)) {
				return false
			}
		case libraryDate30Days:
			if at.Before(now.AddDate(0, 0, -30)) {
				return false
			}
		}
	}
	if l.typeFilter != 0 {
		switch l.tab {
		case libraryTabMedia:
			if l.typeFilter == 1 && k != 1 {
				return false
			}
			if l.typeFilter == 2 && k != 2 {
				return false
			}
		case libraryTabFile:
			c := m.Card()
			ext := c.FileExt
			if ext == "" {
				ext = filepath.Ext(c.FileName)
			}
			cat := libraryFileCategory(ext)
			if l.typeFilter <= 4 && cat != l.typeFilter {
				return false
			}
			if l.typeFilter == 5 && cat != 5 {
				return false
			}
		}
	}
	return true
}

func (l *chatLibrary) dateRangeMS(now time.Time) (int64, int64) {
	switch l.dateFilter {
	case libraryDateToday:
		y, mo, d := now.Date()
		start := time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
		return start.UnixMilli(), now.UnixMilli()
	case libraryDate7Days:
		return now.AddDate(0, 0, -7).UnixMilli(), now.UnixMilli()
	case libraryDate30Days:
		return now.AddDate(0, 0, -30).UnixMilli(), now.UnixMilli()
	default:
		return 0, 0
	}
}

func (l *chatLibrary) filterSummary() string {
	var parts []string
	if l.senderFilter != "" {
		parts = append(parts, "Người gửi: "+l.senderFilter)
	}
	switch l.dateFilter {
	case libraryDateToday:
		parts = append(parts, "Hôm nay")
	case libraryDate7Days:
		parts = append(parts, "7 ngày qua")
	case libraryDate30Days:
		parts = append(parts, "30 ngày qua")
	}
	if l.typeFilter != 0 {
		parts = append(parts, l.typeFilterLabel(l.typeFilter))
	}
	if len(parts) == 0 {
		return "Tất cả người gửi · Mọi thời gian · Mọi loại"
	}
	return strings.Join(parts, " · ")
}

func (l *chatLibrary) typeFilterLabel(v int) string {
	switch l.tab {
	case libraryTabMedia:
		switch v {
		case 1:
			return "Chỉ ảnh & GIF"
		case 2:
			return "Chỉ video"
		}
	case libraryTabFile:
		switch v {
		case 1:
			return "PDF"
		case 2:
			return "Word / Văn bản"
		case 3:
			return "Excel / Bảng tính"
		case 4:
			return "PowerPoint"
		case 5:
			return "Tệp khác"
		}
	}
	return "Tất cả loại"
}

func (l *chatLibrary) valid() bool {
	return groups != nil && l.slot == selected && selected >= 0 && selected < len(groups.rows) && groups.rows[selected].ID == l.id
}

func (l *chatLibrary) isDirect() bool {
	if groups != nil && l.slot >= 0 && l.slot < len(groups.rows) && groups.rows[l.slot].ID == l.id {
		return groups.rows[l.slot].Direct
	}
	return strings.HasPrefix(l.id.String(), "u")
}

func parseTimestampMS(raw json.RawMessage) int64 {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return 0
	}
	s := string(b)
	if b[0] == '"' {
		if json.Unmarshal(b, &s) != nil {
			return 0
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	// Normalize Unix seconds to milliseconds.
	if n < 10_000_000_000 {
		return n * 1000
	}
	return n
}

func mediaJSONString(m map[string]json.RawMessage, keys ...string) string {
	for _, k := range keys {
		b := bytes.TrimSpace(m[k])
		if len(b) == 0 || bytes.Equal(b, []byte("null")) {
			continue
		}
		if b[0] == '"' {
			var s string
			if json.Unmarshal(b, &s) == nil && s != "" {
				return s
			}
			continue
		}
		if (b[0] >= '0' && b[0] <= '9') || b[0] == '-' {
			return string(b)
		}
	}
	return ""
}

func mediaJSONInt64(m map[string]json.RawMessage, keys ...string) int64 {
	n, _ := strconv.ParseInt(mediaJSONString(m, keys...), 10, 64)
	return n
}

func mediaJSONBool(m map[string]json.RawMessage, keys ...string) bool {
	for _, k := range keys {
		b := strings.TrimSpace(string(m[k]))
		if b == "true" || b == "1" || b == `"1"` || b == `"true"` {
			return true
		}
	}
	return false
}

// parseServerMediaItems decodes responses from FileService.ListMediaStore,
// ListOneOneMedia, PreviewMediaStore, and PreviewOneOneMedia while keeping
// all >2^53 message and user IDs strictly as strings.
func parseServerMediaItems(raw json.RawMessage, selfID model.ID, defaultTab int) (items []inbox.Message, hasMore bool, lastID model.ID, ok bool) {
	return parseServerMediaForRequest(raw, selfID, defaultTab, zalo.MediaStoreListReq{})
}

// A missing group can be supplied by the request. A malformed or conflicting
// group is never interchangeable with an omitted field.
func mediaStoreRowGroup(obj map[string]json.RawMessage) (model.ID, bool) {
	var group model.ID
	for _, name := range []string{"group_id", "groupId"} {
		raw := bytes.TrimSpace(obj[name])
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) || bytes.Equal(raw, []byte(`""`)) {
			continue
		}
		id := normalizeGroupID(model.ID(mediaJSONString(obj, name)))
		if id == "" || group != "" && group != id {
			return "", false
		}
		group = id
	}
	return group, true
}

func parseServerMediaForRequest(raw json.RawMessage, selfID model.ID, defaultTab int, req zalo.MediaStoreListReq) (items []inbox.Message, hasMore bool, lastID model.ID, ok bool) {
	var group model.ID
	var cloudThread string
	if req.IsGroup {
		group = normalizeGroupID(req.TargetID)
		if group == "" {
			return nil, false, "", false
		}
	} else if req.TargetID != "" {
		// Only SendToMe uses the oneone media store. PC assigns its destination
		// independently of group_id, owner_id, and the media row's id.
		cloudThread = "u" + strings.TrimPrefix(req.TargetID.String(), "u")
	}
	data := decodeObject(raw)
	if len(data) == 0 {
		return nil, false, "", false
	}
	var rawList []json.RawMessage
	if data[0] == '[' {
		if json.Unmarshal(data, &rawList) != nil {
			return nil, false, "", false
		}
		ok = true
	} else {
		var env map[string]json.RawMessage
		if json.Unmarshal(data, &env) != nil {
			return nil, false, "", false
		}
		for _, k := range []string{"items", "list", "media", "data"} {
			if len(env[k]) > 0 && bytes.TrimSpace(env[k])[0] == '[' {
				if json.Unmarshal(env[k], &rawList) == nil {
					ok = true
					break
				}
			}
		}
		if !ok {
			// Empty object with valid has_more/last_id is an empty page, not a parse error.
			if _, hasItemsKey := env["items"]; hasItemsKey {
				ok = true
			} else if _, hasMoreKey := env["has_more"]; hasMoreKey {
				ok = true
			} else if _, hasMoreCamel := env["hasMore"]; hasMoreCamel {
				ok = true
			}
		}
		hasMore = mediaJSONBool(env, "has_more", "hasMore")
		lastID = model.ID(mediaJSONString(env, "last_id", "lastId", "lastMsgId", "last_msg_id"))
	}
	if !ok {
		return nil, false, "", false
	}

	items = make([]inbox.Message, 0, len(rawList))
	conflictingGroup := false
	for _, entry := range rawList {
		var obj map[string]json.RawMessage
		if json.Unmarshal(entry, &obj) != nil {
			continue
		}
		thread := cloudThread
		if thread == "" {
			rowGroup, valid := mediaStoreRowGroup(obj)
			if !valid || group != "" && rowGroup != "" && group != rowGroup {
				conflictingGroup = true
				continue
			}
			if rowGroup != "" {
				thread = "g" + rowGroup.String()
			}
		}
		msgID := mediaJSONString(obj, "global_msg_id", "globalMsgId", "msgId", "msg_id")
		if msgID == "" {
			continue
		}
		cliID := mediaJSONString(obj, "client_msg_id", "cliMsgId", "clientId")
		uid := mediaJSONString(obj, "owner_id", "ownerId", "uidFrom", "fromUid", "sender_id", "senderId")
		sender := mediaJSONString(obj, "sender_name", "senderName", "dName", "owner_name")
		at := parseTimestampMS(obj["send_dttm"])
		if at == 0 {
			at = parseTimestampMS(obj["sendDttm"])
		}
		if at == 0 {
			at = parseTimestampMS(obj["ts"])
		}
		if at == 0 {
			at = parseTimestampMS(obj["created_time"])
		}

		srcURL := mediaJSONString(obj, "src_url", "srcUrl", "href", "url", "normalUrl", "oriUrl", "fileUrl", "videoUrl")
		hdURL := mediaJSONString(obj, "hd_url", "hdUrl", "oriUrl")
		thumbURL := mediaJSONString(obj, "thumb_url", "thumbUrl", "thumb")
		inline := mediaJSONString(obj, "previewThumb", "preview_thumb")
		if thumbURL == "" && avatarURL(inline) {
			thumbURL, inline = inline, ""
		}
		fileName := mediaJSONString(obj, "file_name", "fileName", "title")
		title := mediaJSONString(obj, "title", "file_name", "fileName")
		fileSize := mediaJSONInt64(obj, "file_size", "fileSize", "totalSize", "size")
		checksum := mediaJSONString(obj, "checksum", "md5")
		fileExt := mediaJSONString(obj, "fileExt", "file_ext", "ext")
		width := int(mediaJSONInt64(obj, "width", "video_width"))
		height := int(mediaJSONInt64(obj, "height", "video_height"))
		duration := mediaJSONInt64(obj, "duration", "duration_ms", "durationMs")
		expired := mediaJSONBool(obj, "expired", "is_expired", "isExpired")
		expiredTime := parseTimestampMS(obj["expired_time"])
		if expiredTime == 0 {
			expiredTime = parseTimestampMS(obj["expiredTime"])
		}

		rawType := strings.ToLower(mediaJSONString(obj, "type", "media_type", "msgType"))
		subType := mediaJSONInt64(obj, "sub_type", "subType")
		var msgType model.MsgType
		switch rawType {
		case "media", "image", "photo", string(model.MsgTypePhoto):
			if subType == 2 {
				msgType = model.MsgTypeVideo
			} else {
				msgType = model.MsgTypePhoto
			}
		case "gif", string(model.MsgTypeGIF):
			msgType = model.MsgTypeGIF
		case "video", string(model.MsgTypeVideo):
			msgType = model.MsgTypeVideo
		case "file", string(model.MsgTypeFile):
			msgType = model.MsgTypeFile
		case "link", string(model.MsgTypeLink):
			msgType = model.MsgTypeLink
		default:
			switch defaultTab {
			case libraryTabFile:
				msgType = model.MsgTypeFile
			case libraryTabLink:
				msgType = model.MsgTypeLink
			default:
				if subType == 2 {
					msgType = model.MsgTypeVideo
				} else {
					msgType = model.MsgTypePhoto
				}
			}
		}

		// A standard photo alone must not replace an existing HD rendition.
		if msgType != model.MsgTypePhoto && hdURL == "" {
			hdURL = mediaJSONString(obj, "src_url")
		}
		payloadMap := map[string]any{
			"title":    title,
			"fileName": fileName,
			"href":     srcURL,
			"url":      srcURL,
			"hdUrl":    hdURL,
			"thumb":    thumbURL,
			"thumbUrl": thumbURL,
			"fileSize": fileSize,
			"checksum": checksum,
			"fileExt":  fileExt,
			"width":    width,
			"height":   height,
			"duration": duration,
			"expired":  expired,
			"subType":  subType,
		}
		if len(inline) > 0 && len(inline) <= embeddedPhotoMaxChars && !strings.Contains(inline, ":") {
			payloadMap["previewThumb"] = inline
		}
		if msgType == model.MsgTypePhoto {
			if original := mediaJSONString(obj, "oriUrl", "originalUrl", "ori_url", "original_url"); avatarURL(original) && original != srcURL && original != hdURL {
				payloadMap["oriUrl"] = original
			}
		}
		if expiredTime > 0 {
			payloadMap["expiredTime"] = expiredTime
		}
		payloadRaw, _ := json.Marshal(payloadMap)

		body := title
		switch msgType {
		case model.MsgTypePhoto:
			if body == "" {
				body = "[Hình ảnh]"
			}
		case model.MsgTypeVideo:
			if body == "" {
				body = "[Video]"
			}
		case model.MsgTypeGIF:
			if body == "" {
				body = "[GIF]"
			}
		case model.MsgTypeFile:
			if fileName != "" {
				body = "[Tệp] " + fileName
			} else {
				body = "[Tệp]"
			}
		case model.MsgTypeLink:
			if body == "" {
				body = srcURL
			}
		}

		m := model.Message{
			MsgID:       model.ID(msgID),
			CliMsgID:    cliID,
			UIDFrom:     model.ID(uid),
			SenderName:  sender,
			MsgType:     msgType,
			Content:     body,
			RawContent:  payloadRaw,
			TimestampMS: at,
		}
		if msgType == model.MsgTypeLink {
			m.Link = &model.LinkCard{URL: srcURL, Title: title, ThumbURL: thumbURL}
		}
		im := inbox.Message{
			ID:       msgID,
			ThreadID: thread,
			ClientID: cliID,
			UID:      uid,
			Sender:   sender,
			Self:     uid == "0" || (!selfID.IsEmpty() && model.ID(uid) == selfID),
			At:       at,
			Text:     body,
			Thumb:    thumbURL,
			Extra:    inbox.Metadata(m),
		}
		if rowID := mediaJSONString(obj, "id", "media_id", "mediaId"); rowID != "" && rowID != "0" {
			x := im.Details()
			x.MediaStoreID = rowID
			im.Extra = x.Encode()
		}
		items = append(items, im)
	}
	if group != "" {
		// A legacy page may omit group_id. Only trust that fallback after
		// checking the whole page, regardless of which row was returned first.
		if conflictingGroup {
			items = slices.DeleteFunc(items, func(m inbox.Message) bool { return m.ThreadID == "" })
		}
		for i := range items {
			items[i].ThreadID = req.TargetID.String()
		}
	}
	return items, hasMore, lastID, true
}

// A missing URL can be repaired from a matching store row. An explicit expiry
// is different and must survive even when the other copy has usable URLs.
func libraryMediaMarkedExpired(payload json.RawMessage, nowMS int64) bool {
	var meta map[string]json.RawMessage
	if len(payload) == 0 {
		return false
	}
	for i := 0; i < 2; i++ {
		if json.Unmarshal(payload, &meta) == nil {
			if mediaJSONBool(meta, "expired", "is_expired", "isExpired") {
				return true
			}
			for _, key := range []string{"expired_time", "expiredTime", "expireTime"} {
				if ts := parseTimestampMS(meta[key]); ts > 0 && ts <= nowMS {
					return true
				}
			}
			if len(meta["data"]) == 0 {
				break
			}
		}
		if i == 0 {
			payload = decodeObject(payload)
			meta = nil
		}
	}
	return false
}

// The library is scoped to one thread. Reject conflicting secondary identities
// before importing even a row ID, which is also used for media removal.
func sameLibraryMedia(a, b inbox.Message, x, y inbox.Extra, ac, bc inbox.Card) bool {
	conflict := func(a, b string) bool { return a != "" && b != "" && a != b }
	id := a.GlobalMsgID()
	return id != "" && id != "0" && id == b.GlobalMsgID() && id != a.ClientID && id != b.ClientID &&
		ac.Type == bc.Type && (!conflict(a.ThreadID, b.ThreadID) || sameViewerThread(a.ThreadID, b.ThreadID)) && !conflict(a.ClientID, b.ClientID) &&
		(!conflict(a.UID, b.UID) || a.Self && b.Self && (a.UID == "0" || b.UID == "0")) &&
		!conflict(x.MediaStoreID, y.MediaStoreID) && !conflict(ac.AlbumID, bc.AlbumID) &&
		(ac.AlbumID == "" || bc.AlbumID == "" || ac.AlbumIndex == bc.AlbumIndex) &&
		(ac.Checksum == "" || bc.Checksum == "" || strings.EqualFold(ac.Checksum, bc.Checksum))
}

// Refresh the view copy only. A media-store result can be much sparser than
// the synced attachment. Keep captions, nested album data, quotes and TTL.
func refreshLibraryPhoto(m inbox.Message, x inbox.Extra, local, server inbox.Card, rowID string) inbox.Message {
	obj := make(map[string]json.RawMessage)
	payload := x.Payload
	// Synced attachments may contain the object as an encoded JSON string.
	// Preserve all object fields, including integers too large for float64.
	for depth := 0; depth < 3 && len(payload) != 0 && payload[0] == '"'; depth++ {
		var raw string
		if json.Unmarshal(payload, &raw) != nil || raw == "" {
			return m
		}
		payload = json.RawMessage(raw)
	}
	if len(payload) != 0 && (json.Unmarshal(payload, &obj) != nil || obj == nil) {
		return m
	}
	put := func(k string, v any) { obj[k], _ = json.Marshal(v) }
	thumb := m.Thumb
	if avatarURL(server.URL) && server.URL != server.HDURL {
		x.URL = server.URL
		put("href", server.URL)
	} else if avatarURL(local.URL) && ((avatarURL(server.HDURL) && x.URL == local.HDURL) ||
		(avatarURL(server.OriginalURL) && x.URL == local.OriginalURL)) {
		// Metadata can retain the old HD or original URL in Extra.URL while the normal
		// rendition lives only in href. Preserve that normal rendition.
		x.URL = local.URL
	}
	if avatarURL(server.HDURL) {
		// A top-level hd wins over an outdated params.hd in V2 attachments.
		put("hd", server.HDURL)
	}
	if avatarURL(server.OriginalURL) {
		put("oriUrl", server.OriginalURL)
	}
	if avatarURL(server.Thumbnail) {
		thumb = server.Thumbnail
		put("thumb", thumb)
	}
	if local.PreviewThumb == "" && server.PreviewThumb != "" {
		put("previewThumb", server.PreviewThumb)
	}
	if local.Size <= 0 && server.Size > 0 {
		put("fileSize", server.Size)
	}
	if local.Checksum == "" && server.Checksum != "" {
		put("checksum", server.Checksum)
	}
	if local.Width <= 0 && server.Width > 0 {
		put("width", server.Width)
	}
	if local.Height <= 0 && server.Height > 0 {
		put("height", server.Height)
	}
	if rowID != "" {
		x.MediaStoreID = rowID
	}
	raw, err := json.Marshal(obj)
	if err != nil || len(raw) > inbox.MaxPayload {
		return m
	}
	x.Payload = raw
	// Extra.Encode can drop metadata to fit its archive budget. Do not trade
	// local fields for longer links during a view-only refresh.
	if b, err := json.Marshal(x); err == nil && len(b) <= inbox.MaxExtra {
		m.Extra, m.Thumb = string(b), thumb
	}
	return m
}

// mergeLibraryItems combines local encrypted archive items and server media
// store items without duplicates, enriching missing fields while preserving
// recalled/expired exclusions and descending chronological order.
func mergeLibraryItems(localItems, serverItems []inbox.Message) []inbox.Message {
	byID := make(map[string]inbox.Message, len(localItems)+len(serverItems))
	hidden := make(map[string]bool)
	nowMS := time.Now().UnixMilli()
	// If several store records refer to one message (e.g. album attachments),
	// a global message ID alone cannot tell us which link belongs to the tile.
	// Only update an already identified row in that case.
	firstRow := make(map[string]int, len(serverItems))
	for i, m := range serverItems {
		key := m.GlobalMsgID()
		if n, ok := firstRow[key]; !ok {
			firstRow[key] = i
		} else if n >= 0 && serverItems[n].Details().MediaStoreID != m.Details().MediaStoreID {
			firstRow[key] = -1
		}
	}
	var anon []inbox.Message
	mergeOne := func(m inbox.Message, fromServer bool) {
		key := m.GlobalMsgID()
		if m.Recalled || m.DeletedForMe || m.Expired || m.Expires > 0 && m.Expires <= nowMS {
			if key != "" && key != "0" {
				hidden[key] = true
				delete(byID, key)
			}
			return
		}
		if m.Transient || hidden[key] {
			return
		}
		if key == "" || key == "0" {
			anon = append(anon, m)
			return
		}
		cur, exists := byID[key]
		if !exists {
			byID[key] = m
			return
		}
		x, y := cur.Details(), m.Details()
		if fromServer && (firstRow[key] < 0 && x.MediaStoreID == "" || x.MediaStoreID != "" && y.MediaStoreID == "") {
			return
		}
		curCard, srvCard := x.Card(cur), y.Card(m)
		if !sameLibraryMedia(cur, m, x, y, curCard, srvCard) ||
			libraryMediaMarkedExpired(x.Payload, nowMS) || libraryMediaMarkedExpired(y.Payload, nowMS) {
			return
		}
		if cur.Sender == "" && m.Sender != "" {
			cur.Sender = m.Sender
		}
		if cur.UID == "" && m.UID != "" {
			cur.UID = m.UID
		}
		if cur.At == 0 && m.At > 0 {
			cur.At = m.At
		}
		if curCard.Type == model.MsgTypePhoto {
			if fromServer {
				byID[key] = refreshLibraryPhoto(cur, x, curCard, srvCard, y.MediaStoreID)
			} else {
				byID[key] = fillMissingPhotoSources(cur, x, curCard, srvCard)
			}
			return
		}
		if cur.Thumb == "" && mediaURL(m.Thumb) {
			cur.Thumb = m.Thumb
		}
		if fromServer {
			// Prefer fresher server payload if local has no valid URL or lacks size/checksum.
			if mediaURL(srvCard.URL) && (!mediaURL(curCard.URL) || (curCard.Size == 0 && srvCard.Size > 0) || (curCard.Checksum == "" && srvCard.Checksum != "")) {
				if m.Extra != "" {
					cur.Extra = m.Extra
				}
				if m.Thumb != "" {
					cur.Thumb = m.Thumb
				}
			}
			// A local card can be richer than its server counterpart. Preserve
			// that card while retaining the separate row ID for media removal.
			if rowID := y.MediaStoreID; rowID != "" {
				x := cur.Details()
				if x.MediaStoreID != rowID {
					x.MediaStoreID = rowID
					cur.Extra = x.Encode()
				}
			}
		} else if cur.Extra == "" && m.Extra != "" {
			cur.Extra = m.Extra
		}
		byID[key] = cur
	}
	for _, m := range localItems {
		mergeOne(m, false)
	}
	for _, m := range serverItems {
		mergeOne(m, true)
	}
	out := make([]inbox.Message, 0, len(byID)+len(anon))
	for _, m := range byID {
		out = append(out, m)
	}
	out = append(out, anon...)
	slices.SortStableFunc(out, func(a, b inbox.Message) int {
		if a.At > b.At {
			return -1
		}
		if a.At < b.At {
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

func mediaStoreTargetID(c *zalo.Client, id model.ID, direct bool) model.ID {
	if direct {
		uid := model.ID(strings.TrimPrefix(id.String(), "u"))
		if c != nil && (uid == "0" || uid == c.SelfID()) {
			if s2m := c.SendToMeID(); !s2m.IsEmpty() {
				return s2m
			}
		}
		return uid
	}
	return id
}

// PC's supportServer excludes ordinary direct chats. The oneone routes
// refer only to the signed-in account's sendToMeId (Cloud của tôi).
func supportsMediaStore(c *zalo.Client, id model.ID, direct bool) bool {
	if c == nil || c.File == nil || id.IsEmpty() {
		return false
	}
	flags := c.MediaStoreConfig()
	if !direct {
		return flags.GroupMediaCloud
	}
	if flags.MyCloudFromMessages {
		return false
	}
	cloud := c.SendToMeID()
	return !cloud.IsEmpty() && mediaStoreTargetID(c, id, true) == cloud
}

func fetchServerMediaStore(ctx context.Context, c *zalo.Client, id model.ID, direct bool, tab, limit int, lastMsgID model.ID) ([]inbox.Message, bool, model.ID, error) {
	if !supportsMediaStore(c, id, direct) {
		return nil, false, "", nil
	}
	req := zalo.MediaStoreListReq{TargetID: mediaStoreTargetID(c, id, direct), IsGroup: !direct, Type: libraryServerType(tab), Limit: limit, LastMsgID: lastMsgID}
	raw, err := c.File.ListConversationMedia(ctx, req)
	if err != nil {
		return nil, false, "", err
	}
	items, hasMore, nextID, ok := parseServerMediaForRequest(raw, c.SelfID(), tab, req)
	if !ok {
		return nil, false, "", errors.New("invalid media store response")
	}
	return items, hasMore, nextID, nil
}

func fetchServerMediaPreview(ctx context.Context, c *zalo.Client, id model.ID, direct bool) ([]inbox.Message, error) {
	if !supportsMediaStore(c, id, direct) {
		return nil, nil
	}
	req := zalo.MediaStoreListReq{TargetID: mediaStoreTargetID(c, id, direct), IsGroup: !direct, Limit: 50}
	var raw json.RawMessage
	var err error
	if direct {
		raw, err = c.File.PreviewOneOneMedia(ctx, req)
	} else {
		raw, err = c.File.PreviewMediaStore(ctx, req)
	}
	if err != nil {
		return nil, err
	}
	items, _, _, ok := parseServerMediaForRequest(raw, c.SelfID(), libraryTabMedia, req)
	if !ok {
		return nil, errors.New("invalid media preview response")
	}
	return items, nil
}

func (l *chatLibrary) collectSenders(list []inbox.Message) {
	seen := map[string]bool{}
	var names []string
	for _, m := range list {
		s := strings.TrimSpace(m.Sender)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		names = append(names, s)
	}
	sort.Strings(names)
	l.senders = names
}

func (l *chatLibrary) openFilterSheet() {
	if !l.valid() {
		return
	}
	d := newSheet("Bộ lọc kho lưu trữ", l.open)
	// Sender filter
	senderDetail := "Tất cả người gửi"
	if l.senderFilter != "" {
		senderDetail = l.senderFilter
	}
	d.add("User_24_Line", "Lọc theo người gửi", senderDetail, func() {
		s := newSheet("Chọn người gửi", l.openFilterSheet)
		s.add("User_24_Line", "Tất cả người gửi", "", func() { l.senderFilter = ""; l.resetPaging(); l.open() })
		for _, name := range l.senders {
			n := name
			s.add("User_24_Line", n, "", func() { l.senderFilter = n; l.resetPaging(); l.open() })
		}
	})

	// Date filter
	dateLabels := []string{"Mọi thời gian", "Hôm nay", "7 ngày qua", "30 ngày qua"}
	d.add("search-media-icon-date", "Lọc theo thời gian", dateLabels[l.dateFilter], func() {
		s := newSheet("Chọn thời gian", l.openFilterSheet)
		for idx, label := range dateLabels {
			v := idx
			s.add("search-media-icon-date", label, "", func() { l.dateFilter = v; l.resetPaging(); l.open() })
		}
	})

	// Type sub-filter (for Ảnh/Video and File tabs)
	if l.tab == libraryTabMedia || l.tab == libraryTabFile {
		d.add("filter", "Lọc theo loại", l.typeFilterLabel(l.typeFilter), func() {
			s := newSheet("Chọn loại", l.openFilterSheet)
			maxOpt := 2
			if l.tab == libraryTabFile {
				maxOpt = 5
			}
			for opt := 0; opt <= maxOpt; opt++ {
				v := opt
				s.add("filter", l.typeFilterLabel(v), "", func() { l.typeFilter = v; l.resetPaging(); l.open() })
			}
		})
	}

	if l.senderFilter != "" || l.dateFilter != libraryDateAll || l.typeFilter != 0 {
		d.remove("Xóa tất cả bộ lọc", func() {
			l.senderFilter = ""
			l.dateFilter = libraryDateAll
			l.typeFilter = 0
			l.resetPaging()
			l.open()
		})
	}
}

func (l *chatLibrary) resetPaging() {
	l.after = inbox.Message{}
	l.previous = nil
	l.serverLastID = ""
	l.prevServerIDs = nil
}

func (l *chatLibrary) openItemMenu(d *deskSheet, m inbox.Message, kind int, expired bool) {
	if !l.valid() {
		return
	}
	l.term = d.input
	if groups.store != nil && m.ID != "" {
		check := []inbox.Message{m}
		groups.store.ApplyChanges(l.slot, check)
		if check[0].Recalled {
			d.status = "Tin nhắn đã thu hồi"
			return
		}
	}
	c := m.Card()
	title := strings.TrimPrefix(excerpt(m.Text), "[Tệp] ")
	if c.FileName != "" && kind == 3 {
		title = c.FileName
	}
	if title == "" {
		title = libraryTabs[l.tab]
	}

	item := newSheet(title, l.open)
	if expired {
		item.status = "Liên kết đã hết hạn hoặc tệp không còn trên máy chủ"
	}
	if m.ID != "" {
		item.add("Jumpmsg_24_Line", "Xem tin nhắn gốc", time.UnixMilli(m.At).Format("15:04 · 02/01/2006"), func() {
			jumpMessage(l.slot, l.id, m.ID, m.Text)
		})
	}
	if !expired {
		switch kind {
		case 1:
			if m.Image > 0 {
				item.add("Photo_24_Line", "Xem ảnh", "", func() { dismissSheet(); gallery = m.Image - 1 })
			} else {
				item.add("Photo_24_Line", "Xem ảnh", "", func() { openPhoto(m) })
			}
		case 2:
			if mediaURL(c.URL) {
				item.add("PlayCircle_24_Line", "Phát video", cardMediaDescription(c), func() {
					openClip(m, c.URL, nil, l.open)
				})
			}
		case 4:
			links := messageLinks(m)
			if len(links) == 0 && c.URL != "" {
				links = []string{c.URL}
			}
			for _, raw := range links {
				link := raw
				u, _ := parseWebAddress(link)
				host := link
				if u != nil && u.Host != "" {
					host = u.Host
				}
				item.add("icon-outline-link", "Mở liên kết", host, func() {
					dismissSheet()
					openInlineLinkDirect(link)
				})
			}
		}
		if c.Type == inbox.MsgTypePhotoGroup {
			if blockSharingActive(l.id) {
				item.addDisabled("Download_24_Line", "Tải xuống", "Cuộc trò chuyện đã chặn chia sẻ")
			} else if canSaveMedia(m, false, time.Now().UnixMilli()) {
				item.add("Download_24_Line", "Tải xuống", "", func() {
					if l.valid() {
						downloadMessageAlbum([]inbox.Message{m}, l.id)
					}
				})
			}
		} else if kind == 1 || kind == 2 {
			if blockSharingActive(l.id) {
				item.addDisabled("Download_24_Line", "Lưu về máy", "Cuộc trò chuyện đã chặn chia sẻ")
			} else if canSaveMedia(m, false, time.Now().UnixMilli()) {
				item.add("Download_24_Line", "Lưu về máy", "", func() {
					if l.valid() {
						saveMessageMediaAs(m, l.id)
					}
				})
			}
		} else if kind == 3 {
			dlURL := c.URL
			if mediaURL(dlURL) && !m.Transient {
				name := c.FileName
				if name == "" {
					name = title
				}
				item.add("Download_24_Line", "Tải xuống", "Downloads/ZaloGo · tối đa 256 MB", func() {
					if !l.valid() {
						return
					}
					thread := l.id
					item.asyncFor(false, 3*time.Minute, func(ctx context.Context, _ *zalo.Client) (func(), error) {
						ctx = withSavedPhotoMessage(ctx, thread, m)
						dir, err := safeDownloadDir()
						if err != nil {
							return nil, err
						}
						path, err := downloadMediaFile(ctx, http.DefaultClient, dir, name, dlURL, c.Type, c.Checksum, nil)
						if err != nil {
							if errors.Is(err, errAttachmentExpired) {
								return func() { item.status = "Không thể truy cập tệp trên máy chủ" }, nil
							}
							return nil, err
						}
						return func() { confirm("Đã lưu tệp", path, nil) }, nil
					})
				})
			}
		}
	}
	if online != nil && online.c != nil && m.ID != "" {
		direct := l.isDirect()
		targetID := l.id
		a := online.archive
		item.remove("Xóa khỏi kho lưu trữ", func() {
			confirm("Xóa khỏi kho lưu trữ", "Xóa mục này chỉ ở phía bạn?", func() {
				item.async(true, func(ctx context.Context, client *zalo.Client) (func(), error) {
					if err := removeLibraryItems(ctx, client, a, targetID, direct, []inbox.Message{m}); err != nil {
						return nil, err
					}
					return func() {
						notice("Đã xóa khỏi kho lưu trữ")
						l.open()
					}, nil
				})
			})
		})
	}
}

func (l *chatLibrary) show(d *deskSheet, list []inbox.Message, more bool, nextServerID model.ID) {
	if d != sheet || !l.valid() {
		return
	}
	if groups.store != nil {
		groups.store.ApplyChanges(l.slot, list)
	}
	l.collectSenders(list)
	now := time.Now()
	nowMS := now.UnixMilli()

	// Top filter bar row (kept visible while typing in search via d.keepFirst).
	d.keepFirst = true
	d.rows = append(d.rows, sheetRow{
		icon:   "filter",
		title:  "Bộ lọc · " + libraryTabs[l.tab],
		detail: l.filterSummary(),
		pick:   l.openFilterSheet,
	})

	if l.serverNote != "" {
		d.status = l.serverNote
	}

	for _, item := range list {
		m := item
		if !l.matchesFilters(m, now) {
			continue
		}
		kind := libraryKind(m)
		expired := libraryItemExpired(m, nowMS)
		c := m.Card()

		icon := "chatbar-photo"
		switch kind {
		case 1:
			if expired {
				icon = "PhotoFailed_24_Line"
			} else {
				icon = "chatbar-photo"
			}
		case 2:
			if expired {
				icon = "Video_Expired_32"
			} else {
				icon = "icon-outline-video"
			}
		case 3:
			ext := c.FileExt
			if ext == "" {
				ext = filepath.Ext(c.FileName)
			}
			icon = libraryFileIcon(ext)
		case 4:
			icon = "icon-outline-link"
		}

		title := strings.TrimPrefix(excerpt(m.Text), "[Tệp] ")
		if kind == 3 && c.FileName != "" {
			title = c.FileName
		} else if kind == 4 && c.Title != "" {
			title = c.Title
		}
		if title == "" {
			title = libraryTabs[l.tab]
		}

		var detailParts []string
		if kind == 4 {
			links := messageLinks(m)
			if len(links) > 0 {
				if u, ok := parseWebAddress(links[0]); ok && u.Host != "" {
					detailParts = append(detailParts, u.Host)
				}
			} else if c.Domain != "" {
				detailParts = append(detailParts, c.Domain)
			}
		} else if c.Size > 0 {
			detailParts = append(detailParts, formatAttachmentSize(c.Size))
		}
		if kind == 2 && c.DurationMS > 0 {
			s := c.DurationMS / 1000
			detailParts = append(detailParts, fmt.Sprintf("%d:%02d", s/60, s%60))
		}
		if m.Sender != "" {
			detailParts = append(detailParts, m.Sender)
		}
		if m.At > 0 {
			detailParts = append(detailParts, time.UnixMilli(m.At).Format("15:04 · 02/01/2006"))
		}
		if expired {
			detailParts = append(detailParts, "Đã hết hạn")
		}
		detail := strings.Join(detailParts, " · ")

		thumb := m.Thumb
		if thumb == "" && kind == 1 {
			thumb = c.Thumbnail
		}
		if expired {
			thumb = ""
		}

		d.rows = append(d.rows, sheetRow{
			title:  title,
			detail: detail,
			image:  thumb,
			icon:   icon,
			pick: func() {
				l.openItemMenu(d, m, kind, expired)
			},
		})
	}
	if more && (len(list) > 0 || !nextServerID.IsEmpty()) {
		var boundary inbox.Message
		if len(list) > 0 {
			boundary = list[len(list)-1]
		}
		d.add("caret-down", "Xem thêm mục cũ hơn", "", func() {
			l.term = d.input
			l.previous = append(l.previous, l.after)
			l.prevServerIDs = append(l.prevServerIDs, l.serverLastID)
			if boundary.ID != "" {
				l.after = inbox.Message{ID: boundary.ID, At: boundary.At}
			}
			if !nextServerID.IsEmpty() {
				l.serverLastID = nextServerID
			}
			l.open()
		})
	}
}

func (l *chatLibrary) open() {
	if !l.valid() {
		return
	}
	if l.tab < 0 || l.tab >= len(libraryTabs) {
		l.tab = libraryTabMedia
	}
	l.serverNote = ""
	d := newSheet("Kho lưu trữ · Ảnh/Video, File, Link", nil)
	d.library = l
	d.search, d.hint, d.input = true, "Tìm theo tên, người gửi hoặc ngày (dd/mm/yyyy)", l.term
	if len(l.previous) > 0 {
		d.goBack = func() {
			n := len(l.previous) - 1
			l.after = l.previous[n]
			l.previous = l.previous[:n]
			if len(l.prevServerIDs) > 0 {
				l.serverLastID = l.prevServerIDs[len(l.prevServerIDs)-1]
				l.prevServerIDs = l.prevServerIDs[:len(l.prevServerIDs)-1]
			}
			l.term = d.input
			l.open()
		}
	}
	if local != nil {
		rows, e := local.Query("SELECT id,at,body,sender,image_no,coalesce((SELECT data FROM message_extras WHERE mid=messages.id),'') FROM messages WHERE cid=? AND body<>'Tin nhắn đã thu hồi' ORDER BY id DESC", l.slot)
		if e != nil {
			d.status = "Không tải được thư viện"
			return
		}
		defer rows.Close()
		var items []inbox.Message
		for rows.Next() {
			var m inbox.Message
			if rows.Scan(&m.ID, &m.At, &m.Text, &m.Sender, &m.Image, &m.Extra) != nil {
				continue
			}
			m.Image++
			m.Plain = m.Image == 0
			if libraryTabForKind(libraryKind(m)) == l.tab {
				items = append(items, m)
			}
		}
		l.show(d, items, false, "")
		if l.tab == libraryTabMedia && l.senderFilter == "" && l.dateFilter == libraryDateAll && l.typeFilter != 2 {
			for i := range 8 {
				idx := i
				d.add("chatbar-photo", fmt.Sprintf("Ảnh mẫu %d", idx+1), "Dữ liệu mẫu", func() { gallery = idx })
			}
		}
		return
	}

	var initial []inbox.Message
	if l.after.ID == "" {
		for _, m := range groups.page {
			if m.DeletedForMe || m.Recalled || m.Expired || libraryTabForKind(libraryKind(m)) == l.tab {
				initial = append(initial, m)
			}
		}
	}
	if online == nil || (online.archive == nil && online.c == nil) {
		l.show(d, initial, false, "")
		return
	}

	a := online.archive
	start := l.after
	serverCursor := l.serverLastID
	direct := l.isDirect()
	tab := l.tab
	d.asyncFor(false, 30*time.Second, func(ctx context.Context, client *zalo.Client) (func(), error) {
		localList := initial
		localMore := false
		if a != nil {
			var err error
			localList, localMore, err = collectLocalArchiveTab(ctx, a, l.id, tab, start, initial, 100)
			if err != nil {
				return nil, err
			}
		}

		// Merge server media store results (ListMediaStore / ListOneOneMedia)
		// without ever wiping local archive results if server fails.
		var serverItems []inbox.Message
		var serverMore bool
		var nextServerID model.ID
		var serverNote string
		if client != nil && client.File != nil {
			srv, more, nextID, err := fetchServerMediaStore(ctx, client, l.id, direct, tab, 50, serverCursor)
			if err == nil {
				if a != nil && len(srv) > 0 {
					_ = a.redact(ctx, l.id, srv)
				}
				serverItems = srv
				serverMore = more
				nextServerID = nextID
			} else if isHTTPNotFound(err) {
				// Server media store endpoint is unavailable for this conversation; keep local archive silently.
			} else if len(localList) > 0 {
				serverNote = "Đang hiển thị kho lưu trữ trên máy (không đồng bộ được máy chủ)"
			} else {
				serverNote = "Chưa tải được dữ liệu từ máy chủ"
			}
		}

		merged := mergeLibraryItems(localList, serverItems)
		if err := filterRemovedMedia(a, l.id, &merged); err != nil {
			return nil, err
		}
		hasMore := localMore || serverMore
		return func() {
			l.serverNote = serverNote
			l.show(d, merged, hasMore, nextServerID)
		}, nil
	})
}

func (l *chatLibrary) draw(b sheetBounds) {
	w := (b.w - 24) / len(libraryTabs)
	for i, label := range libraryTabs {
		x := b.x + 12 + i*w
		ink := theme.sub
		weight := 0
		if i == l.tab {
			ink = theme.accent
			weight = 1
			// Exact Zalo PC .media-tabs.active: 2px bottom border in --border-focused
			fill(x+12, b.y+148, w-24, 2, theme.accent)
		}
		center(x+w/2, b.y+129, 14, label, ink, weight)
	}
	fill(b.x+12, b.y+150, b.w-24, 1, theme.line)
}

func (l *chatLibrary) click(d *deskSheet, b sheetBounds, x, y int) bool {
	if y < 108 || y >= 152 || x < 12 || x >= b.w-12 {
		return false
	}
	index := (x - 12) / ((b.w - 24) / len(libraryTabs))
	if index >= 0 && index < len(libraryTabs) && index != l.tab {
		next := &chatLibrary{
			slot:         l.slot,
			id:           l.id,
			tab:          index,
			term:         d.input,
			senderFilter: l.senderFilter,
			dateFilter:   l.dateFilter,
		}
		next.open()
	}
	return true
}

func collectSampleLibraryItems(slot, tab int) []inbox.Message {
	if local == nil {
		return nil
	}
	rows, err := local.Query("SELECT id,at,body,sender,image_no,coalesce((SELECT data FROM message_extras WHERE mid=messages.id),'') FROM messages WHERE cid=? AND body<>'Tin nhắn đã thu hồi' ORDER BY id DESC", slot)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var items []inbox.Message
	for rows.Next() {
		var m inbox.Message
		if rows.Scan(&m.ID, &m.At, &m.Text, &m.Sender, &m.Image, &m.Extra) != nil {
			continue
		}
		m.Image++
		m.Plain = m.Image == 0
		if libraryTabForKind(libraryKind(m)) == tab {
			items = append(items, m)
		}
	}
	return items
}

func collectLocalArchiveTab(ctx context.Context, a *archive, id model.ID, tab int, start inbox.Message, initial []inbox.Message, maxItems int) ([]inbox.Message, bool, error) {
	if maxItems <= 0 {
		maxItems = 100
	}
	var localList []inbox.Message
	localMore := false
	seen := map[string]int{}
	nowMS := time.Now().UnixMilli()
	for _, m := range initial {
		if m.ID == "" && libraryTabForKind(libraryKind(m)) == tab && len(localList) < maxItems {
			localList = append(localList, m)
		}
	}
	if a != nil {
		before := start
		for {
			page, e := a.page(ctx, id, before)
			if e != nil {
				return nil, false, e
			}
			if len(page) == 0 {
				break
			}
			for _, m := range page {
				if libraryTabForKind(libraryKind(m)) == tab && seen[m.ID] == 0 {
					if len(localList) == maxItems {
						localMore = true
						break
					}
					seen[m.ID] = len(localList) + 1
					localList = append(localList, m)
				}
			}
			if localMore || len(page) < inbox.MaxPage || page[len(page)-1].ID == before.ID {
				break
			}
			before = page[len(page)-1]
		}
		if start.ID == "" {
			var fresh []inbox.Message
			for _, m := range initial {
				if i := seen[m.ID]; i != 0 && m.ID != "" {
					localList[i-1] = mergeHistoryCopy(localList[i-1], m, nowMS)
					continue
				}
				if libraryTabForKind(libraryKind(m)) == tab && m.ID != "" && (!localMore || len(localList) == 0 || m.At > localList[0].At) {
					fresh = append(fresh, m)
				}
			}
			if len(fresh) > 0 {
				localList = append(fresh, localList...)
			}
		}
		if err := a.redact(ctx, id, localList); err != nil {
			return nil, false, err
		}
		return localList, localMore, nil
	}
	for _, m := range initial {
		if m.ID != "" {
			if i := seen[m.ID]; i != 0 {
				localList[i-1] = mergeHistoryCopy(localList[i-1], m, nowMS)
				continue
			}
			if len(localList) >= maxItems || libraryTabForKind(libraryKind(m)) != tab {
				continue
			}
			seen[m.ID] = len(localList) + 1
			localList = append(localList, m)
		}
	}
	return localList, false, nil
}

// loadThreadMediaPreviews collects up to 8 Ảnh/Video, 3 File, and 3 Link items
// from the local archive + FileService PreviewMediaStore/PreviewOneOneMedia for
// the docked Right Panel GENERAL view.
func loadThreadMediaPreviews(ctx context.Context, c *zalo.Client, a *archive, id model.ID, direct bool, page []inbox.Message) (media []inbox.Message, files []inbox.Message, links []inbox.Message) {
	var srv []inbox.Message
	if ctx.Err() == nil {
		srv, _ = fetchServerMediaPreview(ctx, c, id, direct)
		if a != nil && len(srv) > 0 {
			if err := a.redact(ctx, id, srv); err != nil {
				srv = nil
			}
		}
	}
	removed, err := removedLibraryItems(a, id)
	if err != nil {
		return nil, nil, nil
	}
	fetchOne := func(tab, limit int) []inbox.Message {
		loc, _, _ := collectLocalArchiveTab(ctx, a, id, tab, inbox.Message{}, page, limit*2)
		merged := mergeLibraryItems(loc, srv)
		nowMS := time.Now().UnixMilli()
		filtered := merged[:0]
		for _, m := range merged {
			if libraryTabForKind(libraryKind(m)) != tab {
				continue
			}
			if removed[m.GlobalMsgID()] || m.Recalled || m.Expire(nowMS) {
				continue
			}
			filtered = append(filtered, m)
			if len(filtered) >= limit {
				break
			}
		}
		return filtered
	}
	return fetchOne(libraryTabMedia, 8), fetchOne(libraryTabFile, 3), fetchOne(libraryTabLink, 3)
}

// loadMediaStorePage loads one merged page (local archive + server media store)
// for the docked rpMedia sub-view.
func loadMediaStorePage(ctx context.Context, c *zalo.Client, a *archive, id model.ID, direct bool, tab int, start inbox.Message, serverCursor model.ID, initial []inbox.Message) ([]inbox.Message, bool, model.ID, string) {
	localList, localMore, _ := collectLocalArchiveTab(ctx, a, id, tab, start, initial, 60)
	var serverItems []inbox.Message
	var serverMore bool
	var nextServerID model.ID
	var note string
	if c != nil && c.File != nil && ctx.Err() == nil {
		srv, more, nextID, err := fetchServerMediaStore(ctx, c, id, direct, tab, 50, serverCursor)
		if err == nil {
			if a != nil && len(srv) > 0 {
				_ = a.redact(ctx, id, srv)
			}
			serverItems = srv
			serverMore = more
			nextServerID = nextID
		} else if !isHTTPNotFound(err) {
			if len(localList) > 0 {
				note = "Đang hiển thị kho lưu trữ trên máy"
			} else {
				note = "Chưa tải được dữ liệu từ máy chủ"
			}
		}
	}
	merged := mergeLibraryItems(localList, serverItems)
	if err := filterRemovedMedia(a, id, &merged); err != nil {
		return nil, false, "", "Chưa tải được kho lưu trữ"
	}
	return merged, localMore || serverMore, nextServerID, note
}
