package desktop

import (
	"bytes"
	"context"
	"image"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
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
	if err != nil && len(minute) == 5 {
		// A screenshot may only show a time. Require exactly one eligible
		// photo in the inspected history before making a single CDN request.
		target, err = time.ParseInLocation("15:04", minute, time.Local)
	}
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
			match := m.At >= target.UnixMilli() && m.At < target.Add(time.Minute).UnixMilli()
			if target.Year() == 0 {
				local := time.UnixMilli(m.At).In(time.Local)
				match = local.Hour() == target.Hour() && local.Minute() == target.Minute()
			}
			if match && m.Self && !m.Recalled && !m.DeletedForMe && !m.Expired && !m.Expire(time.Now().UnixMilli()) && m.Card().Type == model.MsgTypePhoto {
				if photo.ID != "" {
					t.Fatal("ambiguous photo")
				}
				photo = m
			}
		}
		edge = page[len(page)-1]
		if target.Year() != 0 && edge.At < target.UnixMilli() {
			break
		}
	}
	if photo.ID == "" {
		t.Fatal("no eligible outgoing photo in requested minute")
	}
	t.Run("neighbors_after_chat_switch", func(t *testing.T) {
		checkLivePhotoNeighbors(t, a, id, photo)
	})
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
	for _, item := range []struct{ role, link string }{{"thumbnail", entry.thumb}, {"standard", entry.stdURL}, {"hd", entry.hdURL}, {"original", entry.originalURL}, {"primary", card.URL}} {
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

func checkLivePhotoNeighbors(t *testing.T, a *archive, id model.ID, m inbox.Message) {
	t.Helper()
	photoTestCache(t)
	s := inbox.NewPrivate()
	defer s.Close()
	m.ThreadID = id.String()
	s.Describe(id, "Photo", 2)
	s.Describe("fixture-other", "Other", 2)
	groups = &groupView{store: s, rows: []inbox.Row{{ID: id}, {ID: "fixture-other"}}, page: []inbox.Message{m}}
	selected = 0
	var wg sync.WaitGroup
	online = &network{ctx: t.Context(), wg: &wg, archive: a, hidden: knownHiddenState()}
	e, valid := buildPhotoEntry(m, -1)
	if !valid {
		t.Fatal("photo anchor invalid")
	}
	v := &photoViewer{sample: -1, message: m, entry: e, link: e.primaryKey()}
	defer v.cleanupResources()
	v.neighborEntries()
	selected = 1
	groups.page = nil
	wg.Wait()
	if !v.pollNeighbors() {
		t.Fatal("archive window unavailable")
	}
	entries, at := v.neighborEntries()
	if at < 0 || at >= len(entries) || entries[at].message.ID != m.ID {
		t.Fatal("original photo anchor lost")
	}
	unique := map[struct {
		key  string
		item int
	}]bool{}
	for j, entry := range entries {
		key := struct {
			key  string
			item int
		}{entry.message.ID, entry.itemIndex}
		if unique[key] || !sameViewerThread(entry.message.ThreadID, id.String()) || entry.message.Recalled ||
			entry.message.DeletedForMe || entry.message.Expired || entry.message.Expire(time.Now().UnixMilli()) {
			t.Fatal("invalid or repeated photo in the rail")
		}
		unique[key] = true
		if j > 0 && entries[j-1].message.At > entry.message.At && (entry.albumID == "" || entries[j-1].albumID != entry.albumID) {
			t.Fatal("photo ordering mismatch")
		}
	}
	t.Logf("after_switch older=%d current=1 newer=%d", at, len(entries)-at-1)
}
