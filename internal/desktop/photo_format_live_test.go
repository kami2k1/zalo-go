package desktop

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

// Opt-in only from TestLivePhotoLibraryReadOnly. Inspect at most 16 bytes
// per selected, outgoing JXL photo using PC's documented format flag.
// No identifiers or content are included in the aggregate results.
func probeOutgoingPhotoFormats(t *testing.T, photos []inbox.Message) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	defer base.CloseIdleConnections()
	client := &http.Client{Timeout: 6 * time.Second, Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		if !avatarURL(req.URL.String()) || req.Method != http.MethodGet || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
			return nil, errAttachmentHostBlocked
		}
		return base.RoundTrip(req)
	})}
	seen := map[string]bool{}
	totals := map[string]int{}
	for _, m := range photos {
		link := m.Card().URL
		if !m.Self || seen[link] || photoCompatibilityURL(link) == link || !avatarURL(link) {
			continue
		}
		u, err := url.Parse(link)
		if err != nil || u.Query().Has("jxlstatus") || u.Query().Has("e2esession") {
			continue
		}
		seen[link] = true
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += "jxlstatus=1"
		body, status, err := openSafeMediaStream(ctx, client, u.String(), maxViewerBytes)
		totals[fmt.Sprintf("HTTP_%d", status)]++
		if err == nil {
			var head [16]byte
			n, _ := io.ReadFull(body, head[:])
			body.Close()
			switch {
			case n >= 2 && head[0] == 0xff && head[1] == 0x0a || n >= 12 && bytes.Equal(head[4:8], []byte("JXL ")):
				totals["jxl"]++
			case n >= 2 && head[0] == 0xff && head[1] == 0xd8:
				totals["jpeg"]++
			case n >= 12 && strings.HasPrefix(string(head[8:]), "WEBP"):
				totals["webp"]++
			default:
				totals["other"]++
			}
		}
		if ctx.Err() != nil {
			break
		}
	}
	t.Logf("gallery format sources=%d %v", len(seen), totals)
}
