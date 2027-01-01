package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"github.com/kami2k1/zalo-api/event"
	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func makeSolidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := im.Pix[y*im.Stride : y*im.Stride+w*4]
		for x := 0; x < w; x++ {
			off := x * 4
			row[off], row[off+1], row[off+2], row[off+3] = c.R, c.G, c.B, c.A
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func makeCenterCropPNG(t *testing.T, w, h int, edge, center color.NRGBA) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	d := min(w, h)
	x0, y0 := (w-d)/2, (h-d)/2
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := edge
			if x >= x0 && x < x0+d && y >= y0 && y < y0+d {
				c = center
			}
			im.SetNRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func makeNoisyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	var state uint32 = 0x12345678
	for i := 0; i < len(im.Pix); i += 4 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		im.Pix[i] = byte(state)
		im.Pix[i+1] = byte(state >> 8)
		im.Pix[i+2] = byte(state >> 16)
		im.Pix[i+3] = 255
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.NoCompression}).Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAvatarDecodeLargeResizedAndRejectsCorruptOrOversized(t *testing.T) {
	// 1024x1024 valid JPEG avatar (previously rejected when limit was 512px)
	src := image.NewNRGBA(image.Rect(0, 0, 1024, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 1024; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 40, G: 180, B: 90, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	gotJPG := avatarDecode(jpgBuf.Bytes())
	if gotJPG == nil || gotJPG.Bounds() != image.Rect(0, 0, avatarTargetSize, avatarTargetSize) {
		t.Fatalf("1024x1024 JPEG avatar rejected or wrong size: %v", gotJPG)
	}
	if gotJPG.NRGBAAt(0, 0).A != 0 || gotJPG.NRGBAAt(24, 24).A != 255 || gotJPG.NRGBAAt(24, 24).G < 160 {
		t.Fatalf("1024x1024 JPEG mask/color mismatch: corner=%v center=%v", gotJPG.NRGBAAt(0, 0), gotJPG.NRGBAAt(24, 24))
	}

	// 2048x2048 valid high-res PNG avatar (4,194,304 pixels == avatarMaxPixels)
	bigPNG := makeSolidPNG(t, 2048, 2048, color.NRGBA{R: 15, G: 110, B: 220, A: 255})
	gotBig := avatarDecode(bigPNG)
	if gotBig == nil || gotBig.Bounds() != image.Rect(0, 0, avatarTargetSize, avatarTargetSize) || gotBig.NRGBAAt(24, 24).B != 220 {
		t.Fatalf("2048x2048 PNG avatar failed resize")
	}

	// Non-square aspect ratios preserve center crop (edges dropped)
	wide := makeCenterCropPNG(t, 1200, 600, color.NRGBA{R: 255, A: 255}, color.NRGBA{G: 200, A: 255})
	gotWide := avatarDecode(wide)
	if gotWide == nil || gotWide.NRGBAAt(24, 24).G < 190 || gotWide.NRGBAAt(24, 24).R > 10 {
		t.Fatalf("wide avatar was not center-cropped: %v", gotWide)
	}
	tall := makeCenterCropPNG(t, 600, 1200, color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 210, A: 255})
	gotTall := avatarDecode(tall)
	if gotTall == nil || gotTall.NRGBAAt(24, 24).B < 190 || gotTall.NRGBAAt(24, 24).R > 10 {
		t.Fatalf("tall avatar was not center-cropped: %v", gotTall)
	}

	// Corrupt, empty, pixel-bomb, and oversized-byte payloads MUST be rejected
	if avatarDecode(nil) != nil || avatarDecode([]byte("not an image")) != nil {
		t.Fatal("empty/corrupt payload accepted")
	}
	bombPNG := makeSolidPNG(t, 2049, 2049, color.NRGBA{R: 10, A: 255})
	if avatarDecode(bombPNG) != nil {
		t.Fatal("2049x2049 pixel bomb accepted")
	}
	hugeBytes := make([]byte, avatarMaxBytes+1)
	if avatarDecode(hugeBytes) != nil {
		t.Fatal("oversized byte payload accepted")
	}

	// HTTP fetch allows valid >512KiB high-res PNG (e.g. >700KiB uncompressed) while rejecting >avatarMaxBytes DoS
	largeValidHTTP := makeNoisyPNG(t, 600, 600) // ~1.4 MiB uncompressed PNG
	if len(largeValidHTTP) <= 512<<10 {
		t.Fatalf("expected >512KiB test fixture, got %d bytes", len(largeValidHTTP))
	}
	client := &http.Client{
		CheckRedirect: imageRedirectPolicy(false),
		Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/large-valid.png":
				return &http.Response{StatusCode: 200, ContentLength: int64(len(largeValidHTTP)), Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(largeValidHTTP))}, nil
			case "/dos-header.png":
				return &http.Response{StatusCode: 200, ContentLength: avatarMaxBytes + 1024, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(nil))}, nil
			case "/dos-stream.png":
				return &http.Response{StatusCode: 200, ContentLength: -1, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(make([]byte, avatarMaxBytes+16)))}, nil
			case "/corrupt.png":
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("corrupt-png-bytes"))}, nil
			case "/missing.png":
				return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("gone"))}, nil
			case "/retry.png":
				return &http.Response{StatusCode: 503, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("busy"))}, nil
			case "/redirect-evil":
				h := make(http.Header)
				h.Set("Location", "https://evil.example/steal.png")
				return &http.Response{StatusCode: 302, Header: h, Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
			default:
				return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		}),
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/large-valid.png", false); im == nil || perm {
		t.Fatalf("valid >512KiB high-res avatar rejected: im=%v perm=%v", im != nil, perm)
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/dos-header.png", false); im != nil || !perm {
		t.Fatalf("oversized Content-Length not permanently rejected: im=%v perm=%v", im != nil, perm)
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/dos-stream.png", false); im != nil || !perm {
		t.Fatalf("oversized stream not permanently rejected: im=%v perm=%v", im != nil, perm)
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/corrupt.png", false); im != nil || !perm {
		t.Fatalf("corrupt image not permanently rejected: im=%v perm=%v", im != nil, perm)
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/missing.png", false); im != nil || !perm {
		t.Fatalf("404 not classified as permanent: im=%v perm=%v", im != nil, perm)
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/retry.png", false); im != nil || perm {
		t.Fatalf("503 not classified as transient: im=%v perm=%v", im != nil, perm)
	}
	if im, perm := fetchImageResult(t.Context(), client, "https://avatar.zadn.vn/redirect-evil", false); im != nil || !perm {
		t.Fatalf("unsafe redirect allowed: im=%v perm=%v", im != nil, perm)
	}
}

func TestAvatarUIDIdentitySameDisplayNameNoCollision(t *testing.T) {
	oldTextures, oldFrame, oldPhotos, oldOnline, oldGroups := textures, frame, photos, online, groups
	defer func() {
		textures, frame, photos, online, groups = oldTextures, oldFrame, oldPhotos, oldOnline, oldGroups
	}()
	textures = map[key]*tex{}
	frame = 1
	online, groups = nil, nil

	redPNG := makeSolidPNG(t, 128, 128, color.NRGBA{R: 230, G: 20, B: 20, A: 255})
	bluePNG := makeSolidPNG(t, 128, 128, color.NRGBA{R: 20, G: 30, B: 235, A: 255})
	greenPNG := makeSolidPNG(t, 128, 128, color.NRGBA{R: 20, G: 210, B: 40, A: 255})

	uploaded := map[string]color.NRGBA{}
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch r.URL.Path {
		case "/u1.png":
			body = redPNG
		case "/u2.png":
			body = bluePNG
		case "/u1-new.png":
			body = greenPNG
		default:
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	cache := startImagesWithClient(ctx, &wg, false, client, nil)
	cache.uploadFn = func(k key, im *image.NRGBA) *tex {
		uploaded[k.val] = im.NRGBAAt(24, 24)
		return &tex{w: im.Rect.Dx(), h: im.Rect.Dy(), frame: frame}
	}
	photos = cache

	// Two different UIDs sharing the exact same display name.
	const (
		uidA = "u:100001"
		uidB = "u:100002"
		urlA = "https://avatar.zadn.vn/u1.png"
		urlB = "https://avatar.zadn.vn/u2.png"
		urlC = "https://avatar.zadn.vn/u1-new.png"
	)
	if cache.showOwner(uidA, urlA, 0, 0, 48) || cache.showOwner(uidB, urlB, 0, 0, 48) {
		t.Fatal("uncached avatars reported ready immediately")
	}
	deadline := time.Now().Add(2 * time.Second)
	for (textures[cache.key(urlA)] == nil || textures[cache.key(urlB)] == nil) && time.Now().Before(deadline) {
		cache.collect()
		time.Sleep(5 * time.Millisecond)
	}
	if uploaded[urlA].R != 230 || uploaded[urlB].B != 235 {
		t.Fatalf("avatar pixels swapped or missing: A=%v B=%v", uploaded[urlA], uploaded[urlB])
	}
	if !cache.showOwner(uidA, urlA, 0, 0, 48) || !cache.showOwner(uidB, urlB, 0, 0, 48) {
		t.Fatal("cached UID avatars failed to render")
	}

	// Updating uidA to urlC invalidates urlA while leaving uidB's urlB intact.
	if cache.showOwner(uidA, urlC, 0, 0, 48) {
		t.Fatal("new URL reported cached prematurely")
	}
	if textures[cache.key(urlA)] != nil {
		t.Fatal("old URL texture for uidA was not invalidated")
	}
	if textures[cache.key(urlB)] == nil {
		t.Fatal("unrelated uidB texture was disturbed when uidA changed URL")
	}
	deadline = time.Now().Add(2 * time.Second)
	for textures[cache.key(urlC)] == nil && time.Now().Before(deadline) {
		cache.collect()
		time.Sleep(5 * time.Millisecond)
	}
	if uploaded[urlC].G != 210 {
		t.Fatalf("updated avatar pixel mismatch: %v", uploaded[urlC])
	}

	// Deterministic per-UID fallback initials and color distinction for identical names.
	if got := avatarInitials("Nguyễn Văn An"); got != "NA" {
		t.Fatalf("initials mismatch: %q", got)
	}
	if got := avatarInitials("Đặng Hoàng Đức"); got != "DD" {
		t.Fatalf("vietnamese D initials mismatch: %q", got)
	}
	if got := avatarInitials("Ánh"); got != "A" {
		t.Fatalf("single word initials mismatch: %q", got)
	}
	if got := avatarInitials("   "); got != "#" {
		t.Fatalf("empty initials mismatch: %q", got)
	}
	cA, cB := avatarFallbackColor(uidA), avatarFallbackColor(uidB)
	if cA == cB {
		t.Fatalf("different UIDs with same name collided on fallback color: 0x%x", cA)
	}
	if avatarFallbackColor(uidA) != cA || avatarFallbackColor(uidB) != cB {
		t.Fatal("fallback color not deterministic")
	}

	cache.clear()
	if len(textures) != 0 {
		t.Fatalf("clear leaked textures: %d", len(textures))
	}
	cancel()
	wg.Wait()
}

func TestAvatarURLChangeMidFlightDiscardsStaleResponse(t *testing.T) {
	oldTextures, oldFrame, oldPhotos, oldOnline, oldGroups := textures, frame, photos, online, groups
	defer func() {
		textures, frame, photos, online, groups = oldTextures, oldFrame, oldPhotos, oldOnline, oldGroups
	}()
	textures = map[key]*tex{}
	frame = 1
	online, groups = nil, nil

	oldPNG := makeSolidPNG(t, 96, 96, color.NRGBA{R: 250, G: 0, B: 0, A: 255})
	newPNG := makeSolidPNG(t, 96, 96, color.NRGBA{R: 0, G: 0, B: 250, A: 255})
	reuploadPNG := makeSolidPNG(t, 96, 96, color.NRGBA{R: 0, G: 220, B: 0, A: 255})

	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	reuploadStarted := make(chan struct{})
	releaseReupload1 := make(chan struct{})
	var reuploadCalls atomic.Int32

	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/old.png":
			close(oldStarted)
			<-releaseOld
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(oldPNG))}, nil
		case "/new.png":
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(newPNG))}, nil
		case "/same-url.png":
			n := reuploadCalls.Add(1)
			if n == 1 {
				close(reuploadStarted)
				<-releaseReupload1
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(oldPNG))}, nil
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(reuploadPNG))}, nil
		default:
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})}

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	cache := startImagesWithClient(ctx, &wg, false, client, nil)
	uploaded := map[string]color.NRGBA{}
	cache.uploadFn = func(k key, im *image.NRGBA) *tex {
		uploaded[k.val] = im.NRGBAAt(24, 24)
		return &tex{w: im.Rect.Dx(), h: im.Rect.Dy(), frame: frame}
	}
	photos = cache

	const (
		owner   = "u:42"
		oldURL  = "https://avatar.zadn.vn/old.png"
		newURL  = "https://avatar.zadn.vn/new.png"
		sameURL = "https://avatar.zadn.vn/same-url.png"
	)

	// Case A: URL changes from oldURL -> newURL while oldURL is in-flight.
	cache.showOwner(owner, oldURL, 0, 0, 48)
	<-oldStarted
	cache.showOwner(owner, newURL, 0, 0, 48)
	close(releaseOld)

	deadline := time.Now().Add(2 * time.Second)
	for (textures[cache.key(newURL)] == nil || len(cache.done) > 0) && time.Now().Before(deadline) {
		cache.collect()
		time.Sleep(5 * time.Millisecond)
	}
	// Drain one more time to ensure any late oldURL result was discarded.
	time.Sleep(20 * time.Millisecond)
	cache.collect()

	if textures[cache.key(oldURL)] != nil {
		t.Fatal("stale in-flight oldURL texture was uploaded after URL change")
	}
	if _, ok := uploaded[oldURL]; ok {
		t.Fatal("stale oldURL should never reach upload")
	}
	if textures[cache.key(newURL)] == nil || uploaded[newURL].B != 250 {
		t.Fatalf("newURL texture missing or wrong color: %v", uploaded[newURL])
	}

	// Case B: Same URL invalidated mid-flight and re-enqueued (generation mismatch discards gen 1).
	cache.enqueue(sameURL)
	<-reuploadStarted
	cache.invalidate(sameURL)
	cache.enqueue(sameURL)
	// Wait for 2nd request (gen 2) to finish, then release stale 1st request (gen 1).
	deadline = time.Now().Add(2 * time.Second)
	for textures[cache.key(sameURL)] == nil && time.Now().Before(deadline) {
		cache.collect()
		time.Sleep(5 * time.Millisecond)
	}
	if uploaded[sameURL].G != 220 {
		t.Fatalf("expected gen-2 green avatar, got %v", uploaded[sameURL])
	}
	close(releaseReupload1)
	time.Sleep(25 * time.Millisecond)
	cache.collect()
	if uploaded[sameURL].G != 220 {
		t.Fatalf("stale gen-1 response overwrote fresh gen-2 avatar: %v", uploaded[sameURL])
	}

	cache.clear()
	cancel()
	wg.Wait()
}

func TestAvatarRetryBackoffExpiryAndExhaustion(t *testing.T) {
	oldTextures, oldFrame, oldPhotos, oldOnline, oldGroups := textures, frame, photos, online, groups
	defer func() {
		textures, frame, photos, online, groups = oldTextures, oldFrame, oldPhotos, oldOnline, oldGroups
	}()
	textures = map[key]*tex{}
	frame = 1
	online, groups = nil, nil

	var mu sync.Mutex
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var transientCalls, deadCalls, expiredCalls atomic.Int32
	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/flaky.png":
			transientCalls.Add(1)
			return &http.Response{StatusCode: 503, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("err"))}, nil
		case "/dead.png":
			deadCalls.Add(1)
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("gone"))}, nil
		case "/expired.png":
			expiredCalls.Add(1)
			return &http.Response{StatusCode: 403, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("expired"))}, nil
		default:
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})}

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	cache := startImagesWithClient(ctx, &wg, false, client, clock)
	failedEvents := map[string]int{}
	cache.onFailed = func(u string, _ time.Time) bool {
		failedEvents[u]++
		return true
	}

	const (
		flakyURL   = "https://avatar.zadn.vn/flaky.png"
		deadURL    = "https://avatar.zadn.vn/dead.png"
		expiredURL = "https://avatar.zadn.vn/expired.png?time=1700000000"
	)

	waitPendingClear := func(u string) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			cache.collect()
			if _, ok := cache.pending[u]; !ok {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", u)
	}

	// Permanent 404 exhausts on attempt 1 and triggers onFailed once.
	cache.enqueue(deadURL)
	waitPendingClear(deadURL)
	if deadCalls.Load() != 1 || !cache.isExhausted(deadURL) || failedEvents[deadURL] != 1 {
		t.Fatalf("permanent 404 handling wrong: calls=%d exhausted=%v events=%d", deadCalls.Load(), cache.isExhausted(deadURL), failedEvents[deadURL])
	}
	advance(10 * time.Minute)
	cache.enqueue(deadURL)
	if deadCalls.Load() != 1 {
		t.Fatal("exhausted 404 URL was retried")
	}

	// Expired ?time= query parameter triggers proactive failure without HTTP hit.
	cache.enqueue(expiredURL)
	if expiredCalls.Load() != 0 || !cache.isExhausted(expiredURL) || failedEvents[expiredURL] != 1 {
		t.Fatalf("expired URL was not intercepted proactively: calls=%d exhausted=%v events=%d", expiredCalls.Load(), cache.isExhausted(expiredURL), failedEvents[expiredURL])
	}

	// Transient 503 retries with bounded exponential backoff (2s, 6s) then exhausts on 3rd failure.
	cache.enqueue(flakyURL)
	waitPendingClear(flakyURL)
	if transientCalls.Load() != 1 || cache.isExhausted(flakyURL) || failedEvents[flakyURL] != 0 {
		t.Fatalf("attempt 1 state wrong: calls=%d exhausted=%v", transientCalls.Load(), cache.isExhausted(flakyURL))
	}
	advance(1 * time.Second)
	cache.enqueue(flakyURL) // Still inside 2s backoff
	if len(cache.pending) != 0 {
		t.Fatal("retried before 2s backoff elapsed")
	}
	advance(2 * time.Second)
	cache.enqueue(flakyURL)
	waitPendingClear(flakyURL)
	if transientCalls.Load() != 2 || cache.isExhausted(flakyURL) {
		t.Fatalf("attempt 2 state wrong: calls=%d exhausted=%v", transientCalls.Load(), cache.isExhausted(flakyURL))
	}
	advance(5 * time.Second)
	cache.enqueue(flakyURL) // Still inside 6s backoff
	if len(cache.pending) != 0 {
		t.Fatal("retried before 6s backoff elapsed")
	}
	advance(2 * time.Second)
	cache.enqueue(flakyURL)
	waitPendingClear(flakyURL)
	if transientCalls.Load() != 3 || !cache.isExhausted(flakyURL) || failedEvents[flakyURL] != 1 {
		t.Fatalf("attempt 3 did not exhaust cleanly: calls=%d exhausted=%v events=%d", transientCalls.Load(), cache.isExhausted(flakyURL), failedEvents[flakyURL])
	}
	advance(1 * time.Hour)
	cache.enqueue(flakyURL)
	if len(cache.pending) != 0 || transientCalls.Load() != 3 {
		t.Fatal("exhausted transient URL retried past cap")
	}

	cache.clear()
	cancel()
	wg.Wait()
}

func TestProfileLoadAccountAndFriendsSanitizesAndRetries(t *testing.T) {
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{"profile": "https://mock.invalid"},
	}
	raw, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "mock.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}

	var meCalls, friendCalls atomic.Int32
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/api/social/profile/me-v2":
				if meCalls.Add(1) == 1 {
					return &http.Response{StatusCode: 500, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader("temporary"))}, nil
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"userId":"777","displayName":"Tài khoản thật","avatar":"https://avatar.zadn.vn/me.jpg"}}`))}, nil
			case "/api/social/friend/getfriends":
				friendCalls.Add(1)
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":[
					{"userId":"777","displayName":"Self","avatar":"https://avatar.zadn.vn/me.jpg"},
					{"userId":"101","displayName":"Bạn A","avatar":"https://avatar.zadn.vn/f101.jpg","cover":"//photo.zadn.vn/back.jpg","isBlocked":0},
					{"userId":"102","displayName":"Bạn B","avatar":"http://insecure.example/bad.jpg","cover":"https://evil.invalid/cover","isBlocked":0},
					{"userId":"103","displayName":"Bị chặn","avatar":"https://avatar.zadn.vn/f103.jpg","isBlocked":1}
				]}`))}, nil
			default:
				t.Errorf("unexpected route %s", r.URL.Path)
				return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	s := inbox.NewPrivate()
	defer s.Close()
	out := make(chan profile, 1)
	loadProfile(t.Context(), c, s, out)

	if meCalls.Load() != 2 || friendCalls.Load() != 1 {
		t.Fatalf("expected 2 GetMe attempts and 1 GetFriends page, got me=%d friends=%d", meCalls.Load(), friendCalls.Load())
	}
	select {
	case p := <-out:
		if p.name != "Tài khoản thật" || p.avatar != "https://avatar.zadn.vn/me.jpg" {
			t.Fatalf("unexpected account profile: %+v", p)
		}
	default:
		t.Fatal("missing account profile output")
	}

	rows, _, _ := s.Snapshot(nil, nil)
	if len(rows) != 2 {
		t.Fatalf("expected 2 non-blocked non-self friends, got %d: %+v", len(rows), rows)
	}
	if s.FriendCover("101") != "https://photo.zadn.vn/back.jpg" || s.FriendCover("102") != "" || s.FriendCover("103") != "" {
		t.Fatal("friend-list cover was lost or an untrusted cover escaped the guard")
	}
	byID := map[model.ID]inbox.Row{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if r := byID["u101"]; !r.Friend || r.Avatar != "https://avatar.zadn.vn/f101.jpg" {
		t.Fatalf("friend 101 mismatch: %+v", r)
	}
	if r := byID["u102"]; !r.Friend || r.Avatar != "" {
		t.Fatalf("unsafe avatar URL was not sanitized for friend 102: %+v", r)
	}
}

func TestAvatarFastScrollEvictionAndSDLCleanup(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	oldW, oldH, oldLive, oldPhotos, oldOnline, oldGroups := W, H, live, photos, online, groups
	defer func() {
		W, H, live, photos, online, groups = oldW, oldH, oldLive, oldPhotos, oldOnline, oldGroups
	}()
	live = false
	W, H = 640, 480
	initSDL(true)
	defer shutdown()

	samplePNG := makeSolidPNG(t, 128, 128, color.NRGBA{R: 50, G: 130, B: 220, A: 255})
	hiResPNG := makeSolidPNG(t, 1024, 1024, color.NRGBA{R: 220, G: 90, B: 40, A: 255})

	client := &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		body := samplePNG
		if r.URL.Path == "/g0.png" {
			body = hiResPNG
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})}

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	cache := startImagesWithClient(ctx, &wg, false, client, nil)
	photos = cache
	online, groups = nil, nil

	countAvatarTextures := func() int {
		n := 0
		for k := range textures {
			if k.typ == 6 {
				n++
			}
		}
		return n
	}

	// Simulate fast scrolling through 120 distinct group avatars across frames.
	for i := 0; i < 120; i++ {
		frame++
		u := "https://avatar.zadn.vn/g" + strconv.Itoa(i) + ".png"
		owner := "g:" + strconv.Itoa(i)
		cache.showOwner(owner, u, 16, 16, 48)
		deadline := time.Now().Add(2 * time.Second)
		for textures[cache.key(u)] == nil && time.Now().Before(deadline) {
			cache.collect()
			time.Sleep(time.Millisecond)
		}
		if textures[cache.key(u)] == nil {
			t.Fatalf("avatar %s failed to upload on SDL thread", u)
		}
		if !cache.showOwner(owner, u, 16, 16, 48) {
			t.Fatalf("uploaded SDL texture %s did not render", u)
		}
		if len(cache.recentlyUsed) > avatarTextureLimit || countAvatarTextures() > avatarTextureLimit {
			t.Fatalf("avatar texture cache exceeded bound (%d): recentlyUsed=%d textures=%d", avatarTextureLimit, len(cache.recentlyUsed), countAvatarTextures())
		}
	}

	// Draw deterministic fallback avatars for two distinct UIDs with identical display names on SDL thread.
	drawFallbackAvatar("100001", "Nguyễn Văn An", 16, 80, 48)
	drawFallbackAvatar("100002", "Nguyễn Văn An", 80, 80, 48)
	drawFallbackAvatar("100003", "", 144, 80, 48)
	api.RenderPresent(renderer)

	// Cleanup destroys every avatar SDL texture cleanly.
	cache.clear()
	if got := countAvatarTextures(); got != 0 {
		t.Fatalf("SDL avatar textures leaked after clear(): %d remaining", got)
	}
	if len(cache.recentlyUsed) != 0 || len(cache.owners) != 0 || len(cache.pending) != 0 {
		t.Fatal("avatar cache metadata not cleared")
	}

	cancel()
	wg.Wait()
}

func TestAvatarURLAllowsZdnVNAndRejectsSpoofed(t *testing.T) {
	for _, good := range []string{
		"https://photo-stal-8.zdn.vn/abc/photo.png",
		"https://f120-zpc.zdn.vn/thumb.jpg",
		"https://f1-zpg-r.zdn.vn/img.jpg",
		"https://zgif-v2.zdn.vn/media/abc/200w.gif",
		"https://stc-chat.zdn.vn/sticker/1.png",
		"https://s160-ava-talk.zadn.vn/a.jpg",
	} {
		if !avatarURL(good) || !mediaURL(good) {
			t.Fatalf("valid Zalo CDN URL rejected: %q", good)
		}
	}
	for _, bad := range []string{
		"http://photo-stal-8.zdn.vn/abc/photo.png",
		"https://evil-zdn.vn/a.jpg",
		"https://zdn.vn.evil.example/a.jpg",
		"https://user@photo-stal-8.zdn.vn/a.jpg",
		"https://photo-stal-8.zdn.vn:8443/a.jpg",
		"https://untrusted.example/a.jpg",
	} {
		if avatarURL(bad) {
			t.Fatalf("unsafe URL accepted by avatarURL: %q", bad)
		}
	}
}

func TestApplyPreviewsClearUnreadsPreventsInflation(t *testing.T) {
	s := inbox.NewPrivate()
	defer s.Close()

	// Offline WS replay arrives before GetLastMsgs finishes for group 7001.
	s.Add(event.GroupMessage{
		GroupID: "7001",
		Message: model.Message{MsgID: "500", UIDFrom: "88", MsgType: model.MsgTypeText, Content: "old grp", TimestampMS: 1000},
	})
	if st := s.Stats(); st.Unread != 1 {
		t.Fatalf("expected 1 unread before applyPreviews, got %d", st.Unread)
	}

	raw := json.RawMessage(`{
		"groupMsgs": [],
		"clearUnreads": [
			{"idTo":"7001","isGroup":1,"lastMsgId":"500","type":1,"actionId":""},
			{"idTo":"8002","isGroup":0,"lastMsgId":"900","type":0,"actionId":""}
		]
	}`)
	applyPreviews(raw, "100", s)
	if st := s.Stats(); st.Unread != 0 {
		t.Fatalf("expected applyPreviews clearUnreads to clear group 7001 unread, got %d", st.Unread)
	}

	// Offline WS replay arrives AFTER GetLastMsgs for DM u8002 at/below watermark -> must stay 0 unread.
	s.Add(event.GroupMessage{
		GroupID: "u8002",
		Message: model.Message{MsgID: "899", UIDFrom: "8002", MsgType: model.MsgTypeText, Content: "read dm", TimestampMS: 1100},
	})
	if st := s.Stats(); st.Unread != 0 {
		t.Fatalf("expected DM replay <= clearUnreads watermark to stay 0 unread, got %d", st.Unread)
	}
	// Truly newer DM message > 900 -> counts as 1 unread.
	s.Add(event.GroupMessage{
		GroupID: "u8002",
		Message: model.Message{MsgID: "901", UIDFrom: "8002", MsgType: model.MsgTypeText, Content: "fresh dm", TimestampMS: 1200},
	})
	if st := s.Stats(); st.Unread != 1 {
		t.Fatalf("expected fresh DM > watermark to increment unread to 1, got %d", st.Unread)
	}
}

func TestDecodePreviewAcceptsRealChatPhotoDimensions(t *testing.T) {
	// Real Zalo chat photos are routinely 1080x1080, 1122x1402, 1670x941 (> 1 MP).
	for _, dims := range [][2]int{{1080, 1080}, {1670, 941}, {1122, 1402}} {
		pngData := makeSolidPNG(t, dims[0], dims[1], color.NRGBA{R: 30, G: 120, B: 210, A: 255})
		im := decodePreview(pngData)
		if im == nil {
			t.Fatalf("decodePreview rejected valid %dx%d chat photo", dims[0], dims[1])
		}
		if im.Bounds().Dx() > previewMaxOutDim || im.Bounds().Dy() > previewMaxOutDim {
			t.Fatalf("decodePreview did not downscale %dx%d to <=%dpx: got %dx%d", dims[0], dims[1], previewMaxOutDim, im.Bounds().Dx(), im.Bounds().Dy())
		}
	}
}
