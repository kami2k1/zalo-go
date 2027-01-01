package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func posterFixture(t *testing.T, thumb string) photoEntry {
	t.Helper()
	m := makeP6CTestVideoMsg("801", "700", "An", thumb, "https://video.zadn.vn/movie.mp4", "", 1200, 1000)
	e, ok := buildPhotoEntry(m, -1)
	if !ok || !e.isVideo() {
		t.Fatal("bad video fixture")
	}
	return e
}

func TestVideoPosterRailNeverRequestsMovie(t *testing.T) {
	const poster = "https://photo.zadn.vn/poster.jpg"
	for _, name := range []string{"absent", "rejected", "same-as-stream", "malformed-video-thumbnail"} {
		t.Run(name, func(t *testing.T) {
			a := photoTestCache(t)
			entry := posterFixture(t, poster)
			switch name {
			case "absent":
				entry.thumb = ""
			case "rejected":
				a.recordFailure(poster, true, a.clock())
			case "same-as-stream":
				entry.thumb = entry.stdURL
			case "malformed-video-thumbnail":
				entry.thumb = "https://video.zadn.vn/preview.MP4?sig=fixture"
			}
			v := &photoViewer{sample: -1, link: "other"}
			for range 5 {
				v.railPreview(entry)
			}
			if got := len(a.want); got != 0 {
				t.Errorf("rail scheduled %d movie requests as images", got)
			}
			v.entry, v.message, v.link = entry, entry.message, entry.primaryKey()
			v.stagePreview()
			if got := len(a.want); got != 0 {
				t.Errorf("video stage scheduled %d image requests for an unavailable poster", got)
			}
			if entry.downloadURL(false) != entry.stdURL {
				t.Fatal("movie source must stay available to the player")
			}
		})
	}
}

func TestVideoPosterReuseCompactTile(t *testing.T) {
	a := photoTestCache(t)
	e := posterFixture(t, "https://photo.zadn.vn/poster.jpg")
	cached := &tex{w: 192, h: 108}
	textures[a.key(e.thumb)] = cached
	a.previewSides = map[string]int{e.thumb: 192}
	v := &photoViewer{sample: -1, entry: e, message: e.message, link: e.primaryKey()}
	if v.stagePreview() != cached || v.railPreview(e) != cached || len(a.want) != 0 {
		t.Fatal("the stage or rail discarded a decoded video tile")
	}
}

func TestVideoPosterMixedAlbum(t *testing.T) {
	const poster = "https://photo.zadn.vn/poster.jpg"
	const movie = "https://video.zadn.vn/movie.mp4"
	const secondMovie = "https://video.zadn.vn/second.mp4"
	raw, _ := json.Marshal(map[string]any{"albumId": "g", "items": []map[string]any{
		{"href": "https://photo.zadn.vn/1.jpg"},
		{"videoUrl": movie, "duration": 1200},
		{"videoUrl": secondMovie, "duration": 1400, "thumb": poster},
	}})
	parent := inbox.Message{ID: "801", ThreadID: "700", Extra: inbox.Metadata(model.Message{
		MsgID: "801", MsgType: inbox.MsgTypePhotoGroup, RawContent: raw,
	})}
	a := photoTestCache(t)
	saved := viewerVideoLauncher
	defer func() { viewerVideoLauncher = saved }()
	var played inbox.Message
	var playedURL string
	viewerVideoLauncher = func(_ *photoViewer, m inbox.Message, url string) { played, playedURL = m, url }
	first, ok := buildPhotoEntry(parent, 0)
	if !ok || first.isVideo() || first.fetchURL(false) != "https://photo.zadn.vn/1.jpg" {
		t.Fatal("first image in a mixed album was misclassified")
	}
	for i, test := range []struct {
		poster, movie string
		duration      int64
	}{{"", movie, 1200}, {poster, secondMovie, 1400}} {
		idx := i + 1
		e, ok := buildPhotoEntry(parent, idx)
		if !ok || !e.isVideo() || e.fetchURL(false) != test.poster || e.downloadURL(false) != test.movie {
			t.Errorf("album item %d: movie=%v, image source=%q, download=%q", idx, e.isVideo(), e.fetchURL(false), e.downloadURL(false))
		}
		v := &photoViewer{sample: -1, entry: e, message: parent, link: e.primaryKey()}
		v.railPreview(e)
		v.stagePreview()
		if test.poster != "" {
			select {
			case r := <-a.want:
				if r.url != test.poster {
					t.Errorf("item %d used %q instead of poster", idx, r.url)
				}
			default:
				t.Errorf("missing poster for item %d", idx)
			}
		}
		for len(a.want) > 0 {
			t.Errorf("item %d unexpected image request %q", idx, (<-a.want).url)
		}
		v.startVideo()
		if playedURL != test.movie || played.Kind() != model.MsgTypeVideo || played.ID != parent.ID || played.ThreadID != parent.ThreadID || played.Card().DurationMS != test.duration {
			t.Errorf("item %d passed wrong child metadata to player: kind=%q link=%q duration=%d", idx, played.Kind(), playedURL, played.Card().DurationMS)
		}
		if v.message.Kind() != inbox.MsgTypePhotoGroup || e.message.Kind() != inbox.MsgTypePhotoGroup || e.itemIndex != idx {
			t.Errorf("item %d lost its original album identity", idx)
		}
	}
}

// Hold the full-size photo result in the viewer's channel as if it was slow.
// The real SDL stage and the thumbnail rail must share the same poster job.
func TestVideoPosterSDLSharedRequest(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	resetUITestState(t)
	a := photoTestCache(t)
	initSDL(true)
	defer shutdown()
	var calls atomic.Int32
	oldClient, oldVideo := http.DefaultClient, viewerVideoLauncher
	defer func() { http.DefaultClient, viewerVideoLauncher = oldClient, oldVideo }()
	http.DefaultClient = &http.Client{Transport: fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		return &http.Response{Request: req, StatusCode: http.StatusGone, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	viewerVideoLauncher = func(*photoViewer, inbox.Message, string) { t.Error("unexpected playback") }
	var wg sync.WaitGroup
	online = &network{wg: &wg, ctx: t.Context(), hidden: knownHiddenState()}
	e := posterFixture(t, "https://photo.zadn.vn/poster.jpg")
	v := &photoViewer{sample: -1, message: e.message, entry: e, link: e.primaryKey()}
	v.startFetch()
	wg.Wait()
	for range 5 {
		v.drawVideoStage(0, viewerHeaderH, 620, 360)
		v.railPreview(e)
		api.RenderPresent(renderer)
	}
	if got := int(calls.Load()) + len(a.want); got != 1 {
		t.Errorf("one poster opened %d loads: direct=%d preview=%d", got, calls.Load(), len(a.want))
	}
	if len(a.want) != 1 {
		t.Fatal("poster did not use the shared preview queue")
	}
	r := <-a.want
	if r.url != e.thumb {
		t.Fatal("queued the wrong source")
	}
	a.done <- avatarResult{url: r.url, gen: r.gen, permanent: true}
	a.collect()
	v.drawVideoStage(0, viewerHeaderH, 620, 360)
	v.railPreview(e)
	if len(a.want) > 0 {
		t.Error("failed poster fell through to movie bytes")
	}
}
