package desktop

import (
	"net/url"
	"strings"
)

// The PC client requests the JPEG representation of a Zalo photo on builds
// without JPEG XL support. Only change the two path components and the format
// flag. Keep the original cache identity, origin and signed query bytes.
func photoCompatibilityURL(raw string) string {
	if !strings.Contains(raw, "/jxl/") || !avatarURL(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.RawPath != "" || !strings.Contains(u.Path, "/jxl/") || !strings.HasSuffix(u.Path, ".jxl") {
		return raw
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || query.Has("e2esession") {
		return raw
	}
	u.Path = strings.TrimSuffix(strings.Replace(u.Path, "/jxl/", "/jpg/", 1), ".jxl") + ".jpg"
	if query.Has("jxlstatus") {
		parts := strings.Split(u.RawQuery, "&")
		keep := parts[:0]
		for _, part := range parts {
			key, _, _ := strings.Cut(part, "=")
			if k, _ := url.QueryUnescape(key); k != "jxlstatus" {
				keep = append(keep, part)
			}
		}
		u.RawQuery = strings.Join(keep, "&")
	}
	return u.String()
}
