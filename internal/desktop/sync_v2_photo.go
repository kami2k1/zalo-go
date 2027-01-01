package desktop

import (
	"encoding/json"
	"strings"

	"zalo-go/internal/inbox"
	"zalo-go/internal/syncwire"
)

// Only a photo that would otherwise lose the entire payload takes this
// path. Never resize the journal limit or copy arbitrary fields from params.
func compactSync2Photo(att syncwire.Sync2Attach) (json.RawMessage, bool) {
	params := strings.TrimSpace(optStr(att.Params))
	if len(params) > 1<<20 {
		return nil, false
	}
	var src map[string]json.RawMessage
	if params != "" && !mediaURL(params) {
		if params[0] == '"' && json.Unmarshal([]byte(params), &params) != nil {
			return nil, false
		}
		if json.Unmarshal([]byte(params), &src) != nil {
			return nil, false
		}
	}
	if mediaJSONBool(src, "hidden", "isHidden", "is_hidden", "recalled", "isRecalled", "isUndo",
		"deleted", "isDeleted", "deletedForMe", "deletedForEveryone", "expired", "isExpired", "is_expired", "expiredMedia", "mediaExpired", "cloudExpired") {
		return nil, true
	}
	for _, k := range []string{"expired_time", "expiredTime", "expireTime"} {
		if parseTimestampMS(src[k]) > 0 {
			// Match the importer policy for expiring messages: never
			// replace a dated attachment with an unbounded one.
			return nil, true
		}
	}
	out := make(map[string]any)
	if mediaURL(params) {
		out["hd"] = params
	}
	for _, k := range []string{"href", "url", "normalUrl", "hd", "hdUrl", "hd_url", "oriUrl", "originalUrl", "rawUrl", "thumb", "thumbUrl"} {
		if link := mediaJSONString(src, k); mediaURL(link) {
			out[k] = link
		}
	}
	if link := optStr(att.Href); mediaURL(link) {
		out["href"] = link
	}
	if link := optStr(att.Thumb); mediaURL(link) {
		out["thumb"] = link
	}
	for _, k := range []string{"width", "height", "w", "h", "rotation", "flip", "is_original", "fileSize", "size",
		"albumId", "album_id", "groupLayoutId", "group_layout_id", "isGroupLayout", "is_group_layout", "idInGroup", "id_in_group",
		"totalItemInGroup", "total_item_in_group", "fileName", "filename", "file_name", "checksum", "oriCheckSum", "md5", "sha256", "previewThumb", "preview_thumb"} {
		if raw := src[k]; len(raw) > 0 && len(raw) <= 512 && raw[0] != '{' && raw[0] != '[' {
			out[k] = raw
		}
	}
	for key, value := range map[string]string{"title": optStr(att.Title), "description": optStr(att.Description)} {
		if value != "" && len(value) <= 1024 {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	b, err := json.Marshal(out)
	if err != nil || len(b) > inbox.MaxPayload {
		return nil, false
	}
	return b, false
}
