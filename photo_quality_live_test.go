package main

import (
	"bytes"
	"context"
	"image"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Opt in to inspecting one outgoing photo in an existing read-only archive.
// Only dimensions and delivery results are logged. Never open a socket session,
// fetch unrelated conversations or pass the account's credentials to a CDN.
func TestLivePhotoQualityReadOnly(t *testing.T) {
	name, minute := os.Getenv("LIVE_PHOTO_CHAT"), os.Getenv("LIVE_PHOTO_MINUTE")
	if os.Getenv("LIVE_PHOTO_READ_PROBE") != "1" || name == "" || minute == "" {
		t.Skip("opt-in photo quality probe")
	}
	target, err := time.ParseInLocation("2006-01-02T15:04", minute, time.Local)
	if err != nil {
		t.Fatal("invalid local time")
	}
	a, id := readOnlyPhotoThread(t, name)
	inspectOutgoingPhoto(t, a, id, target)
}

func readOnlyPhotoThread(t *testing.T, name string) (*archive, model.ID) {
	t.Helper()
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("no app configuration")
	}
	c, err := zalo.NewClient(cfg)
	if err != nil {
		t.Fatal("no saved application session")
	}
	t.Cleanup(func() { c.Close() })
	a := openReadProbeArchive(t, c, cfg)
	var threads []storedThread
	if a.readSetting(directoryKey, &threads) != nil {
		t.Fatal("no directory")
	}
	var id model.ID
	for _, entry := range threads {
		if !entry.Left && strings.EqualFold(strings.TrimSpace(entry.Name), name) {
			if id != "" && id != entry.ID {
				t.Fatal("ambiguous conversation")
			}
			id = entry.ID
		}
	}
	if id == "" {
		t.Fatal("conversation not present in saved directory")
	}
	return a, id
}

func inspectOutgoingPhoto(t *testing.T, a *archive, id model.ID, target time.Time) {
	t.Helper()
	var edge, photo inbox.Message
	for i := 0; i < 64; i++ {
		page, e := a.page(t.Context(), id, edge)
		if e != nil {
			t.Fatal("history unavailable")
		}
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			if m.Self && !m.Recalled && !m.Expire(time.Now().UnixMilli()) && m.At >= target.UnixMilli() && m.At < target.Add(time.Minute).UnixMilli() && m.Card().Type == model.MsgTypePhoto {
				if photo.ID != "" {
					t.Fatal("ambiguous photo")
				}
				photo = m
			}
		}
		edge = page[len(page)-1]
		if edge.At < target.UnixMilli() {
			break
		}
	}
	if photo.ID == "" {
		t.Fatal("no eligible outgoing photo in requested minute")
	}
	card := photo.Card()
	entry, ok := buildPhotoEntry(photo, -1)
	if !ok {
		t.Fatal("no viewer entry")
	}
	t.Logf("metadata=%dx%d standard_equals_hd=%v standard_equals_thumb=%v primary_equals_hd=%v", card.Width, card.Height, entry.stdURL == entry.hdURL, entry.stdURL == entry.thumb, card.URL == entry.hdURL)
	ctx, cancel := context.WithTimeout(t.Context(), 22*time.Second)
	defer cancel()
	hc := &http.Client{Timeout: 8 * time.Second, CheckRedirect: imageRedirectPolicy(false)}
	defer hc.CloseIdleConnections()
	seen := map[string]bool{}
	selected := map[string][]byte{}
	for _, item := range []struct{ role, link string }{{"thumbnail", entry.thumb}, {"standard", entry.stdURL}, {"hd", entry.hdURL}, {"primary", card.URL}} {
		if !avatarURL(item.link) {
			t.Logf("%s not available", item.role)
			continue
		}
		link := photoCompatibilityURL(item.link)
		if seen[link] {
			selected[item.link] = selected[link]
			continue
		}
		seen[link] = true
		selected[item.link], selected[link] = nil, nil
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
		if e != nil {
			t.Fatal("invalid CDN request")
		}
		res, e := hc.Do(req)
		if e != nil {
			t.Logf("%s request failed", item.role)
			continue
		}
		data, e := io.ReadAll(io.LimitReader(res.Body, maxViewerBytes+1))
		res.Body.Close()
		if e != nil || res.StatusCode != http.StatusOK {
			t.Logf("%s HTTP=%d", item.role, res.StatusCode)
			continue
		}
		dims, _, e := image.DecodeConfig(bytes.NewReader(data))
		if e != nil {
			t.Logf("%s unrecognized image", item.role)
			continue
		}
		pw, ph := 0, 0
		if len(data) <= maxViewerBytes {
			selected[item.link], selected[link] = data, data
		}
		if im := decodePreview(data); im != nil {
			pw, ph = im.Rect.Dx(), im.Rect.Dy()
		}
		t.Logf("%s source=%dx%d preview=%dx%d bytes=%d", item.role, dims.Width, dims.Height, pw, ph, len(data))
	}
	if os.Getenv("TEST_GPU") == "1" {
		walkPhotoSDL(t, photo, selected, true)
	}
}
