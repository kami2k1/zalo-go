package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestVideoAlbumPlayableWithoutPoster(t *testing.T) {
	for _, name := range []string{"none", "expired", "same-as-video", "mp4-url"} {
		t.Run(name, func(t *testing.T) {
			a := photoTestCache(t)
			const vid = "https://video.zadn.vn/movie.mp4"
			card := inbox.Card{Type: model.MsgTypeVideo, URL: vid}
			switch name {
			case "expired":
				card.Thumbnail = "https://photo.zadn.vn/expired.jpg"
				a.recordFailure(card.Thumbnail, true, a.clock())
			case "same-as-video":
				card.Thumbnail = vid
			case "mp4-url":
				card.Thumbnail = "https://video.zadn.vn/movie2.mp4?x=1"
			}
			tile := albumTile{w: 124, h: 124, isVideo: true, card: card}
			tile.preparePreview()
			one := &cardView{card: card}
			one.preparePreview()
			entry := syntheticItemMessage(inbox.Message{ID: "1", ThreadID: "42"}, card, 1)
			libraryTilePreview(entry, rpMediaThumbURL(entry), 120)
			if tile.failed || len(a.want) != 0 {
				t.Errorf("playable album cell replaced with retry=%v, movie queued=%d", tile.failed, len(a.want))
			}
		})
	}
}
func TestPhotoViewerNeighborsStayInOriginalThread(t *testing.T) {
	photoTestCache(t)
	mk := func(tid, id string) inbox.Message {
		m := syntheticAlbumPhoto(id, "", 0, 0, 200, 150, true, "", false, false)
		m.ThreadID = tid
		return m
	}
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("101", "fixture A", 2)
	s.Describe("202", "fixture B", 2)
	groups = &groupView{store: s, rows: []inbox.Row{{ID: "101"}, {ID: "202"}}, page: []inbox.Message{mk("202", "333"), mk("202", "444")}}
	selected = 1
	m := mk("101", "222")
	e, ok := buildPhotoEntry(m, -1)
	if !ok {
		t.Fatal("bad fixture")
	}
	v := &photoViewer{sample: -1, entry: e, message: m, link: e.primaryKey()}
	es, i := v.neighborEntries()
	if len(es) != 1 || i != 0 || es[i].message.ID != m.ID {
		t.Fatalf("other chat visible, origin no RAM page, entries=%d current=%d", len(es), i)
	}
	if conversationSlotForMessage(m) != 0 || conversationSlotForMessage(mk("g101", "333")) != 0 ||
		conversationSlotForMessage(mk("u101", "333")) != -1 {
		t.Fatal("context menu would use a different conversation")
	}
	groups.rows[0].Name, groups.rows[1].Name = "A", "B"
	v.message.ThreadID = "g101"
	if v.threadTitle() != "A" || v.threadID() != "101" {
		t.Fatal("detached viewer lost the original group name or ID")
	}
	s.React("101", "222", "❤️")
	s.React("202", "222", "👍")
	if icons, count := collectReactionSummary(groups, v.message); len(icons) != 1 || icons[0] != "❤️" || count != 1 {
		t.Fatal("detached photo shows a reaction from the selected conversation")
	}
	online = &network{ctx: t.Context(), hidden: knownHiddenState(), requests: make(chan operation, 2)}
	sendTimelineReaction(m, "❤️")
	select {
	case op := <-online.requests:
		if op.action != "react" || op.id != "101" || op.m.ID != m.ID {
			t.Fatal("detached reaction routed to another chat")
		}
	default:
		t.Fatal("reaction was not queued")
	}
	sendTimelineReaction(mk("303", "222"), "❤️")
	if len(online.requests) != 0 {
		t.Fatal("reaction to missing thread fell through to selected chat")
	}
	for _, it := range es {
		if it.message.ThreadID != "101" {
			t.Errorf("unrelated photo from another conversation in viewer")
		}
	}
}
func TestPhotoTileChoosesCachedDetail(t *testing.T) {
	a := photoTestCache(t)
	m := syntheticAlbumPhoto("888", "u", 0, 2, 1120, 1120, true, "", false, true)
	c := m.Card()
	textures[a.key(c.Thumbnail)] = &tex{w: 40, h: 40}
	textures[a.key(c.URL)] = &tex{w: 64, h: 64}
	textures[a.key(c.HDURL)] = &tex{w: 512, h: 512}
	tile := albumTile{w: 150, h: 150, card: c}
	tile.preparePreview()
	if tile.preview == nil || tile.preview.w < 150 {
		t.Error("album did not choose the cached HD source")
	}
	tx := libraryTilePreview(m, c.Thumbnail, 150)
	if tx == nil || tx.w < 150 {
		t.Error("library did not choose the cached HD source")
	}
	if len(a.want) != 0 {
		t.Fatal("cached HD caused redundant fetch")
	}
}

func TestPhotoViewerRepeatedAlbumIDAndEmptyPage(t *testing.T) {
	photoTestCache(t)
	if list, idx := collectPhotoEntries(nil, photoEntry{}); len(list) != 0 || idx != -1 {
		t.Fatal("empty media collection returned a phantom photo")
	}
	var page []inbox.Message
	for i := 5; i >= 1; i-- {
		if i == 3 {
			page = append(page, inbox.Message{ThreadID: "42", ID: "3", Plain: true, Text: "separator"})
			continue
		}
		m := syntheticAlbumPhoto(fmt.Sprint(i), "same", (i-1)%3, 2, 320, 240, true, "", false, false)
		m.ThreadID = "42"
		page = append(page, m)
	}
	current, _ := buildPhotoEntry(page[0], -1)
	if entries, idx := collectPhotoEntries(page, current); len(entries) != 4 || idx != 3 {
		t.Fatalf("different runs with the same album ID collapsed: count=%d index=%d", len(entries), idx)
	}
}
func TestPhotoViewerSharesPendingPreview(t *testing.T) {
	a := photoTestCache(t)
	oldClient := http.DefaultClient
	defer func() { http.DefaultClient = oldClient }()
	parent, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	const target = "https://photo.zadn.vn/unique/photo.png"
	start := make(chan string, 12)
	hc := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		start <- r.URL.String()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	http.DefaultClient = hc
	previews = startImagesWithClient(parent, &wg, true, hc, nil)
	previews.uploadFn = a.uploadFn
	online = &network{ctx: parent, wg: &wg}
	previewTexture(target)
	select {
	case <-start:
	case <-time.After(time.Second):
		t.Fatal("preview worker unavailable")
	}
	e := photoEntry{thumb: target, stdURL: target, hdURL: target}
	v := &photoViewer{sample: -1, link: target, entry: e, hdMode: true}
	v.startFetch()
	v.railPreview(e)
	v.stagePreview()
	if v.pending != nil || v.waitPreview != target || len(previews.want) > 0 {
		t.Fatal("viewer did not join the existing preview")
	}
	cancel()
	wg.Wait()
	if len(start) != 0 {
		t.Fatal("viewer sent second GET while same full-resolution URL in progress")
	}
}
func TestPhotoViewerCannotPageDifferentThread(t *testing.T) {
	photoTestCache(t)
	saved := viewerLoadMoreFn
	defer func() { viewerLoadMoreFn = saved }()
	m := syntheticAlbumPhoto("222", "", 0, 0, 200, 150, true, "", false, false)
	m.ThreadID = "101"
	other := syntheticAlbumPhoto("777", "", 0, 0, 200, 150, true, "", false, false)
	other.ThreadID = "202"
	groups = &groupView{rows: []inbox.Row{{ID: "101"}, {ID: "202"}}, page: []inbox.Message{other}}
	selected = 1
	e, _ := buildPhotoEntry(m, -1)
	v := &photoViewer{sample: -1, entry: e, message: m, link: e.primaryKey()}
	viewerLoadMoreFn = func(oldest inbox.Message) bool {
		t.Errorf("viewer triggered paging outside its own conversation=%t", oldest.ThreadID != m.ThreadID)
		return true
	}
	v.maybeLoadMore()
}
func TestPhotoViewerSavedAlbumItem(t *testing.T) {
	photoTestCache(t)
	p := filepath.Join(t.TempDir(), "one.jpg")
	if err := os.WriteFile(p, []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	m := syntheticCard(inbox.MsgTypePhotoGroup, `{"albumId":"a","items":[{"href":"https://photo.zadn.vn/one.jpg"},{"href":"https://photo.zadn.vn/two.jpg"}]}`)
	m.ThreadID = "9999"
	first, ok := buildPhotoEntry(m, 0)
	if !ok {
		t.Fatal("invalid first")
	}
	second, ok := buildPhotoEntry(m, 1)
	if !ok {
		t.Fatal("invalid second")
	}
	saved := viewerSavedPaths
	defer func() { viewerSavedPaths = saved }()
	viewerSavedPaths = map[string]string{first.savedKey(): p, m.ID: p}
	if first.savedKey() == second.savedKey() || viewerDownloadedPath(first) != p {
		t.Fatal("download lost the requested album item")
	}
	if viewerDownloadedPath(second) == p {
		t.Error("second album item reused first item's downloaded file path")
	}
}
func TestVideoPosterIsNotDownloadableMovie(t *testing.T) {
	e := posterFixture(t, "https://photo.zadn.vn/poster.jpg")
	e.stdURL, e.hdURL = "", ""
	if e.downloadURL(false) != "" {
		t.Error("saving video without movie source would download a JPEG poster as a video")
	}
}

func TestPhotoViewerRailReuseAndInvalidation(t *testing.T) {
	photoTestCache(t)
	const count = 112
	items := make([]map[string]any, count)
	for i := range items {
		items[i] = map[string]any{"href": fmt.Sprintf("https://photo.zadn.vn/%d.jpg", i), "width": 2000, "height": 1100}
	}
	raw, _ := json.Marshal(map[string]any{"albumId": "23", "items": items})
	m := syntheticCard(inbox.MsgTypePhotoGroup, string(raw))
	m.ThreadID = "42"
	groups.page = []inbox.Message{m}
	e, ok := buildPhotoEntry(m, count-1)
	if !ok {
		t.Fatal("bad fixture")
	}
	v := &photoViewer{sample: -1, entry: e, message: m, link: e.primaryKey()}
	first, i := v.neighborEntries()
	if i != count-1 || len(first) != count {
		t.Fatal("lost album children")
	}
	allocs := testing.AllocsPerRun(10, func() {
		entries, current := v.neighborEntries()
		if current != i || len(entries) != count || &entries[0] != &first[0] {
			t.Fatal("unchanged album decoded again")
		}
	})
	if allocs > 1 {
		t.Errorf("mouse motion allocated %.0f objects", allocs)
	}
	groups.page[0].DeletedForMe = true
	if entries, i := v.neighborEntries(); len(entries) != 0 || i != -1 {
		t.Fatal("deleted album came back from the viewer fallback")
	}
	groups.page[0] = m
	groups.page[0].Recalled = true
	if entries, _ := v.neighborEntries(); len(entries) != 0 {
		t.Fatal("recalled album remained in the viewer")
	}
}
