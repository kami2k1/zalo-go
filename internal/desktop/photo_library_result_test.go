package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

// Keys stay inside a single opt-in probe. Reports contain only role names,
// fixed categories and counts, never links, HTTP errors, headers or bodies.
type galleryAttempt struct {
	source string
	number int
}
type gallerySourceResult struct {
	attempt galleryAttempt
	status  int
	problem string
}

type galleryProbe struct {
	mu       sync.Mutex
	next     int
	hops     map[string]int
	last     map[string]gallerySourceResult
	redirect map[*http.Response]galleryAttempt
}

func newGalleryProbe() *galleryProbe {
	return &galleryProbe{hops: map[string]int{}, last: map[string]gallerySourceResult{}, redirect: map[*http.Response]galleryAttempt{}}
}

func galleryNetworkCause(ctx context.Context, err error) string {
	var timeout net.Error
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout():
		return "timeout"
	default:
		return "transport"
	}
}

type galleryBody struct {
	io.ReadCloser
	report func(error)
}

func (b *galleryBody) Read(dst []byte) (int, error) {
	n, err := b.ReadCloser.Read(dst)
	if err != nil && err != io.EOF && b.report != nil {
		b.report(err)
		b.report = nil
	}
	return n, err
}

func (p *galleryProbe) client(allow map[string]bool, base http.RoundTripper) *http.Client {
	type redirectTrace struct{}
	return &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		a, known := p.redirect[r.Response]
		delete(p.redirect, r.Response)
		if !known || len(via) == 0 || !allow[a.source] || via[0].URL.String() != a.source || imageRedirectPolicy(false)(r, via) != nil {
			p.hops["redirect_blocked"]++
			return http.ErrUseLastResponse
		}
		p.hops["redirect_followed"]++
		*r = *r.WithContext(context.WithValue(r.Context(), redirectTrace{}, a))
		return nil
	}, Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		a, redirected := r.Context().Value(redirectTrace{}).(galleryAttempt)
		p.mu.Lock()
		if !redirected {
			p.next++
			a = galleryAttempt{source: r.URL.String(), number: p.next}
		}
		if r.Method != http.MethodGet || !avatarURL(r.URL.String()) || !allow[a.source] || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			p.hops["denied"]++
			p.mu.Unlock()
			return nil, errors.New("outside selected gallery")
		}
		p.hops["requests"]++
		p.mu.Unlock()
		res, err := base.RoundTrip(r)
		p.mu.Lock()
		defer p.mu.Unlock()
		state := gallerySourceResult{attempt: a}
		if err != nil || res == nil || res.StatusCode == 0 {
			state.problem = galleryNetworkCause(r.Context(), err)
			p.hops[state.problem]++
		} else {
			state.status = res.StatusCode
			p.hops[fmt.Sprintf("HTTP_%d", res.StatusCode)]++
			if res.StatusCode >= 300 && res.StatusCode < 400 && res.Header.Get("Location") != "" {
				p.redirect[res] = a
			}
			if res.StatusCode == http.StatusOK && res.Body != nil {
				res.Body = &galleryBody{ReadCloser: res.Body, report: func(e error) {
					p.mu.Lock()
					defer p.mu.Unlock()
					failure := "body_" + galleryNetworkCause(r.Context(), e)
					p.hops[failure]++
					p.hops["failed_hops"]++
					if old := p.last[a.source]; old.attempt == a {
						old.problem = failure
						p.last[a.source] = old
					}
				}}
			}
		}
		if state.problem != "" || state.status >= 400 {
			p.hops["failed_hops"]++
		}
		// A late cancellation of an older request cannot replace a newer
		// result. Redirects continue the original request number.
		if p.last[a.source].attempt.number <= a.number {
			p.last[a.source] = state
		}
		return res, err
	})}
}

func (p *galleryProbe) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hops[name]
}

func (p *galleryProbe) snapshotHops() map[string]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.hops)
}

func gallerySourceKind(s gallerySourceResult, decoded, decodeFailed bool) string {
	switch {
	case s.problem != "":
		return s.problem
	case s.status == http.StatusOK && decoded:
		return "decoded_not_painted"
	case s.status == http.StatusOK && decodeFailed:
		return "decode_or_size_rejected"
	case s.status == http.StatusOK:
		return "response_only"
	case s.status >= 200 && s.status < 300:
		return "other_2xx"
	case s.status == http.StatusGone || s.status == http.StatusNotFound:
		return "not_found_or_gone"
	case s.status >= 300 && s.status < 400:
		return "redirect_stopped"
	case s.status == http.StatusRequestTimeout || s.status == http.StatusTooManyRequests || s.status >= 500:
		return "retryable_http"
	case s.status >= 400:
		return "other_http"
	default:
		return "transport"
	}
}

var galleryRoles = [5]string{"tile", "payload_thumb", "normal", "hd", "original"}

func galleryLinks(m inbox.Message) [5]string {
	c := m.Card()
	return [5]string{rpMediaThumbURL(m), c.Thumbnail, c.URL, c.HDURL, c.OriginalURL}
}

type galleryCounts struct {
	roles, photos, terminal map[string]int
}

func (p *galleryProbe) summarize(photos []inbox.Message, allow map[string]bool, painted map[int]bool, decoded, drawn map[string]bool, failures map[string]avatarFailure) galleryCounts {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := galleryCounts{map[string]int{}, map[string]int{}, map[string]int{}}
	// Only a unanimous 404/410 is evidence that no known source is available.
	// An untried URL, network failure or stopped redirect remains unresolved.
	rank := map[string]int{"not_found_or_gone": 1, "other_http": 2, "retryable_http": 3, "redirect_stopped": 4, "transport": 5, "timeout": 6, "canceled": 7,
		"body_transport": 8, "body_timeout": 9, "body_canceled": 10, "other_2xx": 11, "untried": 12, "response_only": 13, "decode_or_size_rejected": 14, "decoded_not_painted": 15}
	failedDecode := map[string]bool{}
	for link, f := range failures {
		if f.permanent && f.status == http.StatusOK {
			failedDecode[photoCompatibilityURL(link)] = true
		}
	}
	for i, m := range photos {
		result := ""
		seen := map[string]bool{}
		for j, link := range galleryLinks(m) {
			if link == "" || !allow[link] {
				continue
			}
			src := photoCompatibilityURL(link)
			s, ok := p.last[src]
			role := galleryRoles[j]
			out.roles[role+"_known"]++
			if ok {
				out.roles[role+"_tried"]++
			}
			if seen[src] {
				continue
			}
			seen[src] = true
			kind := "untried"
			if ok {
				kind = gallerySourceKind(s, decoded[src], failedDecode[src])
				if kind == "decoded_not_painted" && drawn[src] {
					kind = "painted_source"
				}
			}
			out.terminal[kind]++
			// A different tile may have rendered the same source. Keep
			// this tile's own paint result independent of that success.
			if kind == "painted_source" {
				kind = "decoded_not_painted"
			}
			if rank[kind] > rank[result] {
				result = kind
			}
			if !ok && !painted[i] {
				out.roles["untried_when_missing"]++
			}
		}
		if painted[i] {
			result = "rendered"
		} else if result == "" {
			result = "untried"
		}
		out.photos[result]++
	}
	return out
}

// Exercise the full net/http redirect implementation without a socket. All
// destinations, including the rejected one, stay in the synthetic transport.
func TestGalleryProbeTracksRedirectsAndFailures(t *testing.T) {
	const host = "https://fixture.zadn.vn/"
	for _, tc := range []struct {
		name      string
		final     int
		transport error
		location  string
		want      string
		hops      int
	}{
		{"follow_to_ok", 200, nil, host + "next", "response_only", 2},
		{"follow_to_gone", 410, nil, host + "next", "not_found_or_gone", 2},
		{"follow_to_retry", 502, nil, host + "next", "retryable_http", 2},
		{"canceled", 0, context.Canceled, host + "next", "canceled", 2},
		{"timeout", 0, context.DeadlineExceeded, host + "next", "timeout", 2},
		{"network", 0, errors.New("test transport"), host + "next", "transport", 2},
		{"disallowed", 200, nil, "https://unselected.invalid/image", "redirect_stopped", 1},
		{"limit", 301, nil, host + "next", "redirect_stopped", 3},
		{"missing_location", 200, nil, "", "redirect_stopped", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newGalleryProbe()
			src := host + "first"
			n := 0
			client := p.client(map[string]bool{src: true}, fakeTransport(func(r *http.Request) (*http.Response, error) {
				n++
				if n > 1 && tc.transport != nil {
					return nil, tc.transport
				}
				code := tc.final
				if n == 1 {
					code = http.StatusMovedPermanently
				}
				res := &http.Response{StatusCode: code, Request: r, Header: make(http.Header), Body: http.NoBody}
				if code == http.StatusMovedPermanently && tc.location != "" {
					res.Header.Set("Location", tc.location)
				}
				return res, nil
			}))
			res, err := client.Get(src)
			if res != nil {
				res.Body.Close()
			}
			if (err != nil) != (tc.transport != nil) || n != tc.hops || p.count("requests") != tc.hops || p.count("HTTP_0") != 0 ||
				len(p.last) != 1 || gallerySourceKind(p.last[src], false, false) != tc.want {
				t.Fatalf("unexpected terminal outcome or hop count %v", p.snapshotHops())
			}
			if p.count("redirect_followed") != tc.hops-1 || p.count("HTTP_301") == 0 ||
				(tc.want == "redirect_stopped" && tc.location != "" && p.count("redirect_blocked") != 1) {
				t.Fatalf("redirect totals disagree %v", p.snapshotHops())
			}
		})
	}
}

func TestGalleryProbeBlockOutOfSelection(t *testing.T) {
	const src = "https://fixture.zadn.vn/selected"
	p := newGalleryProbe()
	c := p.client(map[string]bool{src: true}, fakeTransport(func(r *http.Request) (*http.Response, error) {
		t.Fatal("unexpected outbound hop")
		return nil, nil
	}))
	for _, tc := range []struct{ method, link, header string }{
		{"POST", src, ""}, {"GET", src + "/other", ""}, {"GET", src, "Cookie"}, {"GET", src, "Authorization"},
	} {
		req, _ := http.NewRequest(tc.method, tc.link, nil)
		if tc.header != "" {
			req.Header.Set(tc.header, "fixture")
		}
		if _, err := c.Do(req); err == nil {
			t.Fatal("unexpected success")
		}
	}
	if p.count("denied") != 4 || p.count("requests") != 0 || len(p.last) != 0 {
		t.Fatal("invalid request counted as an attempted source")
	}
}

type galleryReadFailure struct{ err error }

func (b galleryReadFailure) Read([]byte) (int, error) { return 0, b.err }

func TestGalleryProbeBodyFailureAndStaleCancellation(t *testing.T) {
	const src = "https://fixture.zadn.vn/first"
	p := newGalleryProbe()
	c := p.client(map[string]bool{src: true}, fakeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Request: r, Header: make(http.Header), Body: io.NopCloser(galleryReadFailure{context.Canceled})}, nil
	}))
	fetch := func() *http.Response {
		res, err := c.Get(src)
		if err != nil {
			t.Fatal("fake response failed")
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	old := fetch()
	next := fetch()
	_, _ = io.ReadAll(old.Body)
	if p.last[src].problem != "" || p.count("body_canceled") != 1 {
		t.Fatal("stale cancellation replaced a newer success")
	}
	_, _ = io.ReadAll(next.Body)
	if p.last[src].problem != "body_canceled" || p.count("body_canceled") != 2 {
		t.Fatal("missing response-body cancellation")
	}
}

func TestGalleryProbeSummaryByPhotoAndRole(t *testing.T) {
	const thumb = "https://fixture.zadn.vn/thumb"
	const normal = "https://fixture.zadn.vn/normal"
	const hd = "https://fixture.zadn.vn/hd"
	const original = "https://fixture.zadn.vn/original"
	m := syntheticCard(model.MsgTypePhoto, fmt.Sprintf(`{"thumb":"%s","href":"%s","hdUrl":"%s","oriUrl":"%s"}`, thumb, normal, hd, original))
	allow := map[string]bool{thumb: true, normal: true, hd: true, original: true}
	if c := m.Card(); c.URL != normal || c.HDURL != hd || c.Thumbnail != thumb || c.OriginalURL != original {
		t.Fatal("test fixture lost photo candidates")
	}
	for _, tc := range []struct {
		name                     string
		status                   int
		problem                  string
		decoded, painted, failed bool
		want                     string
	}{
		{"all_missing", 410, "", false, false, false, "not_found_or_gone"},
		{"unattempted", -1, "", false, false, false, "untried"},
		{"redirect", 301, "", false, false, false, "redirect_stopped"},
		{"interrupted", 0, "canceled", false, false, false, "canceled"},
		{"transport", 0, "", false, false, false, "transport"},
		{"retry_later", 502, "", false, false, false, "retryable_http"},
		{"non_image_success", 204, "", false, false, false, "other_2xx"},
		{"received", 200, "", false, false, false, "response_only"},
		{"rejected", 200, "", false, false, true, "decode_or_size_rejected"},
		{"decoded", 200, "", true, false, false, "decoded_not_painted"},
		{"painted", 200, "", true, true, false, "rendered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newGalleryProbe()
			for _, link := range []string{thumb, normal, hd} {
				p.last[link] = gallerySourceResult{status: 404}
			}
			if tc.status >= 0 {
				p.last[original] = gallerySourceResult{status: tc.status, problem: tc.problem}
			}
			obs := p.summarize([]inbox.Message{m}, allow, map[int]bool{0: tc.painted}, map[string]bool{original: tc.decoded}, map[string]bool{original: tc.painted}, map[string]avatarFailure{original: {status: 200, permanent: tc.failed}})
			if obs.photos[tc.want] != 1 || len(obs.photos) != 1 ||
				obs.roles["tile_tried"] != 1 || obs.roles["normal_tried"] != 1 || obs.roles["hd_tried"] != 1 || obs.roles["original_known"] != 1 ||
				(obs.roles["original_tried"] == 1) != (tc.status >= 0) ||
				(obs.roles["untried_when_missing"] == 1) != (tc.status < 0) {
				t.Fatalf("photo and source totals disagree %v %v", obs.photos, obs.roles)
			}
			if tc.painted && obs.terminal["painted_source"] != 1 {
				t.Fatal("lost rendered source")
			}
		})
	}
}
