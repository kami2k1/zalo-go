package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func prefetchPhoto(id string) inbox.Message {
	return inbox.Message{
		ID:    id,
		Extra: inbox.Extra{Type: model.MsgTypePhoto, URL: "https://f-zalo.zadn.vn/prefetch-" + id + ".png"}.Encode(),
	}
}

func prefetchTestState(t *testing.T) {
	t.Helper()
	testSocialState(t)
	oldPrefs, oldLoaded, oldPreviews, oldLock := settingsUI.prefs, settingsUI.prefsLoaded, previews, screenLock
	oldTextures := textures
	t.Cleanup(func() {
		settingsUI.prefs, settingsUI.prefsLoaded, previews, screenLock = oldPrefs, oldLoaded, oldPreviews, oldLock
		textures = oldTextures
	})
	settingsUI.prefs = defaultSettingsModalPrefs()
	screenLock = screenLockState{}
	textures = make(map[key]*tex)
	groups = &groupView{rows: []inbox.Row{{ID: "42"}}, page: []inbox.Message{prefetchPhoto("1"), prefetchPhoto("2"), prefetchPhoto("3")}}
	selected = 0
}

func TestImagePrefetchDefaultOffAndAccountPersistence(t *testing.T) {
	prefetchTestState(t)
	if settingsUI.prefs.PreloadImages {
		t.Fatal("image preloading must be off for a new account")
	}
	var oldJSON settingsModalPrefs
	if err := json.Unmarshal([]byte(`{"language":"VI","autoDownload30MB":true}`), &oldJSON); err != nil {
		t.Fatal(err)
	}
	if mergeSettingsDefaults(oldJSON, defaultSettingsModalPrefs()).PreloadImages {
		t.Fatal("older settings unexpectedly enable speculative image downloads")
	}
	root := t.TempDir()
	a, err := openArchive(root, "101")
	if err != nil {
		t.Fatal(err)
	}
	online = &network{archive: a}
	setPreloadImages(true)
	if err := a.close(); err != nil {
		t.Fatal(err)
	}
	a, err = openArchive(root, "101")
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	online = &network{archive: a}
	settingsUI.prefs.PreloadImages = false
	loadSettingsModalPrefs()
	if !settingsUI.prefs.PreloadImages {
		t.Fatal("preload preference was not restored after reopening")
	}
	other, err := openArchive(root, "102")
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()
	online = &network{archive: other}
	if err := other.writeSetting(uiSettingsPrefsKey, map[string]any{"language": "VI"}); err != nil {
		t.Fatal(err)
	}
	loadSettingsModalPrefs()
	if settingsUI.prefs.PreloadImages {
		t.Fatal("preload preference leaked into another account")
	}
	if !settingsUI.prefs.AutoSync {
		t.Fatal("missing auto-sync setting overrode the enabled default")
	}
	if err := other.writeSetting(autoSyncPrefsKey, false); err != nil {
		t.Fatal(err)
	}
	loadSettingsModalPrefs()
	if settingsUI.prefs.AutoSync {
		t.Fatal("explicitly disabled auto-sync setting was ignored")
	}
}

func TestImagePrefetchCandidateWindowAndPrivacy(t *testing.T) {
	now := time.Now().UnixMilli()
	page := []inbox.Message{prefetchPhoto("a"), prefetchPhoto("a")}
	recalled := prefetchPhoto("recalled")
	recalled.Recalled = true
	expired := prefetchPhoto("expired")
	expired.Expires = now - 1
	nonPhoto := inbox.Message{ID: "video", Extra: inbox.Extra{Type: model.MsgTypeVideo, URL: "https://f-zalo.zadn.vn/video.mp4"}.Encode()}
	unsafe := inbox.Message{ID: "unsafe", Extra: inbox.Extra{Type: model.MsgTypePhoto, URL: "https://untrusted.invalid/track"}.Encode()}
	oversize := prefetchPhoto("large")
	oversize.Extra = inbox.Extra{Type: model.MsgTypePhoto, Payload: json.RawMessage(`{"href":"https://f-zalo.zadn.vn/large.jpg","size":9000000}`)}.Encode()
	page = append(page, recalled, expired, nonPhoto, unsafe, oversize)
	got := imagePrefetchCandidates(page, 0, now)
	if len(got) != 1 || got[0] != "https://f-zalo.zadn.vn/prefetch-a.png" {
		t.Fatalf("invalid, expired, duplicate or non-photo candidates admitted: %v", got)
	}
	page = nil
	for i := 0; i < 2000; i++ {
		page = append(page, prefetchPhoto(fmt.Sprint(i)))
	}
	got = imagePrefetchCandidates(page, 1400, now)
	if len(got) != imagePrefetchWindowLimit || got[0] != "https://f-zalo.zadn.vn/prefetch-1396.png" {
		t.Fatalf("prefetch escaped the bounded current viewport: %v", got)
	}
}

func TestImagePrefetchWaitBoundAndVisiblePromotion(t *testing.T) {
	prefetchTestState(t)
	now := time.Now()
	a := &avatarCache{media: true, want: make(chan avatarRequest, 16), pending: map[string]uint64{}, now: func() time.Time { return now }}
	previews = a
	a.tickImagePrefetch()
	if len(a.want) != 0 {
		t.Fatal("default-off scheduler queued work")
	}
	settingsUI.prefs.PreloadImages = true
	a.tickImagePrefetch()
	now = now.Add(imagePrefetchWait - time.Millisecond)
	a.tickImagePrefetch()
	if len(a.want) != 0 {
		t.Fatal("prefetch ignored its initial quiet period")
	}
	now = now.Add(time.Millisecond)
	a.tickImagePrefetch()
	if len(a.want) != imagePrefetchInFlight || len(a.pending) != imagePrefetchInFlight {
		t.Fatal("speculative in-flight work was not bounded")
	}
	first := <-a.want
	if first.ctx == nil {
		t.Fatal("speculative request has no cancellation context")
	}
	a.enqueue(first.url)
	if first.ctx.Err() != nil || len(a.prefetch.requests) != 1 || a.pending[first.url] != first.gen {
		t.Fatal("visible image restarted the in-flight download")
	}
	for len(a.want) > 0 {
		r := <-a.want
		if r.url == first.url {
			t.Fatal("visible image was queued twice")
		}
	}
	setPreloadImages(false)
	if len(a.prefetch.requests) != 0 || len(a.pending) != 1 || first.ctx.Err() != nil || len(a.foregroundImages) != 1 {
		t.Fatal("disabling prefetch canceled or lost the explicit visible request")
	}
	a.finishImagePrefetch(first.url, first.gen)
	if first.ctx.Err() == nil || len(a.foregroundImages) != 0 {
		t.Fatal("completed promotion retained its request context")
	}
}

func TestImagePrefetchRealWorkerCancelAndDecode(t *testing.T) {
	prefetchTestState(t)
	now := time.Now()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	started := make(chan string, 8)
	canceled := make(chan struct{}, 8)
	var block atomic.Bool
	block.Store(true)
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 200, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		started <- r.URL.Path
		if block.Load() {
			<-r.Context().Done()
			canceled <- struct{}{}
			return nil, r.Context().Err()
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded.Bytes())), Request: r}, nil
	})}
	a := startImagesWithClient(ctx, &wg, true, client, func() time.Time { return now })
	previews = a
	a.uploadFn = func(k key, im *image.NRGBA) *tex { return &tex{w: im.Bounds().Dx(), h: im.Bounds().Dy()} }
	t.Cleanup(func() { a.clear() })
	settingsUI.prefs.PreloadImages = true
	a.tickImagePrefetch()
	now = now.Add(imagePrefetchWait)
	a.tickImagePrefetch()
	for range imagePrefetchInFlight {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("background HTTP workers did not start")
		}
	}
	setPreloadImages(false)
	for range imagePrefetchInFlight {
		select {
		case <-canceled:
		case <-time.After(3 * time.Second):
			t.Fatal("turning prefetch off did not abort active HTTP")
		}
	}
	if len(a.pending) != 0 || len(a.failures) != 0 {
		t.Fatal("canceled speculative loads poisoned retry state")
	}
	block.Store(false)
	a.enqueue("https://f-zalo.zadn.vn/manual.png")
	deadline := time.Now().Add(3 * time.Second)
	for textures[a.key("https://f-zalo.zadn.vn/manual.png")] == nil && time.Now().Before(deadline) {
		a.collect()
		time.Sleep(time.Millisecond)
	}
	if textures[a.key("https://f-zalo.zadn.vn/manual.png")] == nil {
		t.Fatal("explicit image load stopped working after prefetch cancellation")
	}
}

func TestImagePrefetchConversationSwitchCancels(t *testing.T) {
	prefetchTestState(t)
	now := time.Now()
	a := &avatarCache{media: true, want: make(chan avatarRequest, 16), pending: map[string]uint64{}, now: func() time.Time { return now }}
	settingsUI.prefs.PreloadImages = true
	a.tickImagePrefetch()
	now = now.Add(imagePrefetchWait)
	a.tickImagePrefetch()
	first := <-a.want
	groups.rows[0].ID = "43"
	a.tickImagePrefetch()
	if first.ctx.Err() == nil || len(a.pending) != 0 || len(a.prefetch.requests) != 0 {
		t.Fatal("leaving a conversation retained its background downloads")
	}
	if a.prefetch.window.thread != "43" {
		t.Fatal("new prefetch window did not track the selected conversation")
	}
}

func TestImagePrefetchLockAndHiddenChatCancel(t *testing.T) {
	prefetchTestState(t)
	now := time.Now()
	a := &avatarCache{media: true, want: make(chan avatarRequest, 16), pending: map[string]uint64{}, now: func() time.Time { return now }}
	settingsUI.prefs.PreloadImages = true
	a.tickImagePrefetch()
	now = now.Add(imagePrefetchWait)
	a.tickImagePrefetch()
	first := <-a.want
	screenLock.mode = "unlock"
	a.tickImagePrefetch()
	if first.ctx.Err() == nil || len(a.pending) != 0 {
		t.Fatal("locking the app retained speculative image work")
	}
	screenLock.mode = ""
	online = &network{hidden: hiddenState{ready: true, snapshot: hiddenSnapshot{Threads: map[model.ID]bool{"42": true}}}}
	a.tickImagePrefetch()
	if len(a.pending) != 0 || a.prefetch.window.thread != "" {
		t.Fatal("hidden conversation started a speculative image request")
	}
}

func TestImagePrefetchDeadlineIntegration(t *testing.T) {
	prefetchTestState(t)
	oldViewer, oldSheet, oldSocial := viewer, sheet, social
	oldHidden, oldMin, oldBounds, oldToast := windowHidden, windowMinimized, windowBoundsPending, toast
	t.Cleanup(func() {
		viewer, sheet, social = oldViewer, oldSheet, oldSocial
		windowHidden, windowMinimized, windowBoundsPending, toast = oldHidden, oldMin, oldBounds, oldToast
	})
	viewer, sheet, social = nil, nil, nil
	windowHidden, windowMinimized, windowBoundsPending, toast = true, false, false, ""
	now := time.Now()
	a := &avatarCache{media: true, want: make(chan avatarRequest, 16), pending: map[string]uint64{}, now: func() time.Time { return now }}
	previews = a
	if dl := nextDeadline(now); !dl.IsZero() {
		t.Fatalf("test fixture has an unrelated timer: %v", dl)
	}
	settingsUI.prefs.PreloadImages = true
	a.tickImagePrefetch()
	if dl := nextDeadline(now); !dl.Equal(now.Add(imagePrefetchWait)) {
		t.Fatalf("main SDL loop did not include the preload debounce timer: %v", dl)
	}
	now = now.Add(imagePrefetchWait)
	a.tickImagePrefetch()
	if dl := nextDeadline(now); !dl.IsZero() {
		t.Fatal("main event loop polls while prefetch workers are responsible for waking it")
	}
	a.cancelImagePrefetch()
	if dl := nextDeadline(now); !dl.IsZero() {
		t.Fatal("canceled prefetch left the main loop polling")
	}
}

func TestImagePrefetchContinuousEventsRespectMaxWait(t *testing.T) {
	prefetchTestState(t)
	now := time.Now()
	start := now
	a := &avatarCache{media: true, want: make(chan avatarRequest, 16), pending: map[string]uint64{}, now: func() time.Time { return now }}
	settingsUI.prefs.PreloadImages = true
	a.tickImagePrefetch()
	if got := a.imagePrefetchDeadline(now); !got.Equal(start.Add(imagePrefetchWait)) {
		t.Fatal("idle SDL loop has no initial image-preload deadline")
	}
	for i := 1; i <= 5; i++ {
		now = start.Add(time.Duration(i) * 200 * time.Millisecond)
		groups.rev++
		a.tickImagePrefetch()
		if len(a.want) != 0 {
			t.Fatal("continuous events bypassed quiet-period debounce")
		}
	}
	now = start.Add(imagePrefetchMaxWait)
	a.tickImagePrefetch()
	if len(a.want) != imagePrefetchInFlight {
		t.Fatal("incoming events postponed background loading beyond maxWait")
	}
	if !a.imagePrefetchDeadline(now).IsZero() {
		t.Fatal("active workers should wake SDL themselves, without timer polling")
	}
	a.cancelImagePrefetch()
}

func TestImagePrefetchLoadsAheadAndReturnsToIdle(t *testing.T) {
	prefetchTestState(t)
	now := time.Now()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{G: 190, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded.Bytes())), Request: r}, nil
	})}
	a := startImagesWithClient(ctx, &wg, true, client, func() time.Time { return now })
	previews = a
	a.uploadFn = func(k key, im *image.NRGBA) *tex { return &tex{w: im.Bounds().Dx(), h: im.Bounds().Dy()} }
	t.Cleanup(func() { a.clear() })
	settingsUI.prefs.PreloadImages = true
	a.collect()
	now = now.Add(imagePrefetchWait)
	want := imagePrefetchCandidates(groups.page, 0, now.UnixMilli())
	deadline := time.Now().Add(3 * time.Second)
	allLoaded := func() bool {
		for _, link := range want {
			if textures[a.key(link)] == nil {
				return false
			}
		}
		return true
	}
	for !allLoaded() && time.Now().Before(deadline) {
		a.collect()
		now = now.Add(imagePrefetchScanEvery)
		time.Sleep(time.Millisecond)
	}
	if !allLoaded() || requests.Load() != int32(len(want)) {
		t.Fatalf("preload did not decode each unique nearby image once: %d requests", requests.Load())
	}
	now = now.Add(imagePrefetchScanEvery)
	a.collect()
	if !a.imagePrefetchDeadline(now).IsZero() {
		t.Fatal("preload left the idle event loop polling after completion")
	}
	for range 5 {
		now = now.Add(time.Second)
		a.collect()
	}
	if requests.Load() != int32(len(want)) {
		t.Fatal("cached images were downloaded again")
	}
}
