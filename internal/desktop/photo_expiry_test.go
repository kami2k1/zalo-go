package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestPhotoExpiryAfterLookupByConversation(t *testing.T) {
	for _, tt := range []struct {
		name, thread string
		days, status int
		expired      bool
	}{
		{"old-group", "42", 8, 404, true}, {"prefixed-group", "g42", 8, 404, true}, {"old-direct", "u107", 8, 404, true},
		{"young", "u107", 1, 404, false}, {"gateway", "42", 8, 502, false}, {"denied", "42", 80, 403, false},
		{"gone", "42", 1, 410, true}, {"not-ready", "42", 3, 404, false}, {"missing-time", "42", 0, 404, false},
		{"legacy-self", "u0", 28, 404, false}, {"missing-thread", "", 14, 404, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			now := time.Now()
			m := processingPhotoMessage(now)
			m.ThreadID = tt.thread
			m.At = now.Add(-time.Duration(tt.days) * 24 * time.Hour).UnixMilli()
			if tt.days == 0 {
				m.At = 0
			}
			entry, ok := buildPhotoEntry(m, -1)
			if !ok {
				t.Fatal("fixture entry")
			}
			v := failureViewer(t, entry, func(string) int { return tt.status })
			v.message = m
			v.startFetch()
			online.wg.Wait()
			pollPhotoLocked()
			if !v.failed || v.expired != tt.expired || strings.Contains(v.errorMsg, "hết hạn") != tt.expired {
				t.Fatalf("status=%d failed=%t expired=%t want=%t message=%q", tt.status, v.failed, v.expired, tt.expired, v.errorMsg)
			}
			c := m.Card()
			for _, link := range photoPreviewSources(c, false) {
				if mediaURL(link) {
					previews.recordHTTPFailure(link, true, tt.status, previews.clock())
				}
			}
			label, retry := photoPreviewFailure(m, c, false)
			if strings.Contains(label, "hết hạn") != tt.expired || retry == tt.expired {
				t.Errorf("timeline label=%q retry=%t", label, retry)
			}
		})
	}
}

func TestPhotoExpiryStrictCutoffAndSeparateAccounts(t *testing.T) {
	testSocialState(t)
	now := time.Now().Truncate(time.Millisecond)
	m := processingPhotoMessage(now)
	m.At = now.Add(-7 * 24 * time.Hour).UnixMilli()
	online = nil
	if photoMissingExpired(m, 404, now) || !photoMissingExpired(m, 404, now.Add(time.Millisecond)) || !photoMissingExpired(m, 302, now.Add(time.Millisecond)) {
		t.Fatal("PC requires sent+days < server time")
	}
	m.At = now.Add(-9 * 24 * time.Hour).UnixMilli()
	set := func(shelf zalo.ImageShelfLifeConfig) {
		t.Helper()
		raw, err := json.Marshal(zalo.SessionSnapshot{Version: 1, SelfID: "101", Send2MeID: "456", ImageLoad: zalo.ImageLoadConfig{ShelfLife: shelf}})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "settings.json")
		if err = os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		c, err := zalo.NewClient(zalo.Config{SessionFile: path})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		online = &network{c: c, ctx: t.Context()}
	}
	set(zalo.ImageShelfLifeConfig{})
	m.ThreadID = "u456"
	if photoMissingExpired(m, 404, now) {
		t.Fatal("default SendToMe is not expiring")
	}
	m.ThreadID = "456"
	if !photoMissingExpired(m, 404, now) {
		t.Fatal("bare group confused with self chat")
	}
	set(zalo.ImageShelfLifeConfig{Configured: true, Direct: zalo.ImageShelfRule{Never: true}, Group: zalo.ImageShelfRule{Days: 10}, SendToMe: zalo.ImageShelfRule{Days: 1}})
	for _, tc := range []struct {
		id   string
		want bool
	}{{"u456", true}, {"0", true}, {"u0", true}, {"u110", false}, {"g42", false}, {"42", false}, {"bad", false}} {
		m.ThreadID = tc.id
		if got := photoMissingExpired(m, http.StatusNotFound, now); got != tc.want {
			t.Errorf("kind %s: expired=%v want=%v", tc.id, got, tc.want)
		}
	}
	set(zalo.ImageShelfLifeConfig{})
	m.ThreadID = "u110"
	if !photoMissingExpired(m, 404, now) {
		t.Fatal("previous account override leaked")
	}
	m.Extra = inbox.Metadata(model.Message{MsgType: model.MsgTypePhoto, RawContent: []byte(`{"href":"` + processingPhotoURL + `"}`)})
	if photoMissingExpired(m, 404, now) {
		t.Fatal("untrusted fallback timestamp treated as upload time")
	}
}

func TestPhotoExpiryMixedFailuresAndHD(t *testing.T) {
	m := processingPhotoMessage(time.Now().Add(-30 * 24 * time.Hour))
	entry, ok := buildPhotoEntry(m, -1)
	if !ok {
		t.Fatal("fixture entry")
	}
	v := failureViewer(t, entry, func(string) int { return http.StatusNotFound })
	v.message = m
	failed := viewerFetchResult{status: http.StatusNotFound, source: entry.stdURL}
	for _, status := range []int{http.StatusForbidden, http.StatusBadGateway, http.StatusRequestTimeout, http.StatusTooManyRequests} {
		other := viewerFetchResult{status: status, source: entry.stdURL}
		for _, r := range []viewerFetchResult{failed.withFallback(other), other.withFallback(failed)} {
			v.fetchFailed(r)
			if v.expired || r.status != status {
				t.Errorf("status %d hidden by old 404", status)
			}
		}
	}
	v.full = &tex{w: 128, h: 128}
	v.fetchFailed(failed)
	if v.failed || v.expired || v.full == nil {
		t.Fatal("lost the loaded rendition after HD failure")
	}
}
