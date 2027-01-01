package desktop

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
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

func TestAvatarAcceptsLargerImageAndCrops(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1024, 768))
	for y := 0; y < 768; y++ {
		for x := 0; x < 1024; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 200, G: 50, B: 25, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, src); err != nil {
		t.Fatal(err)
	}
	got := avatarDecode(b.Bytes())
	if got == nil || got.Bounds() != image.Rect(0, 0, avatarTargetSize, avatarTargetSize) || got.NRGBAAt(avatarTargetSize/2, avatarTargetSize/2).R != 200 || got.NRGBAAt(0, 0).A != 0 {
		t.Fatal("large avatar was not resized/cropped")
	}
	if avatarDecode([]byte("bad")) != nil {
		t.Fatal("invalid image accepted")
	}
	b.Reset()
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 4096, 1))); err != nil {
		t.Fatal(err)
	}
	if avatarDecode(b.Bytes()) != nil {
		t.Fatal("dimension limit bypassed")
	}
}

func TestWrappedMiniProfilesPreserveUIDAndAvatarOnly(t *testing.T) {
	ids := []model.ID{"90071992547409931234", "24"}
	raw := json.RawMessage(`{"data":{"profiles":{"90071992547409931234":{"userId":90071992547409931234,"avatar":"https://avatar.zadn.vn/a.jpg"},"24":{"uid":"24","displayName":"Thử nghiệm"},"25":{"userId":"24","displayName":"Sai"}}}}`)
	got := memberProfiles(raw, ids)
	if len(got) != 2 || got[ids[0]].avatar == "" || got["24"].name != "Thử nghiệm" {
		t.Fatal("wrapped/large UID/partial profile lost")
	}
}

func TestSenderAvatarVisibleBatchAndBoundedCache(t *testing.T) {
	snap := zalo.SessionSnapshot{Version: 1, SelfID: "777", DecryptKey: "MDEyMzQ1Njc4OWFiY2RlZg==", ServiceDomains: map[string]string{"profile": "https://mock.invalid"}}
	raw, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "mock.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	c, err := zalo.NewClient(zalo.Config{SessionFile: path, HTTPClient: &http.Client{Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "mock.invalid" || r.URL.Path != "/api/social/friend/getminiprofiles" {
			t.Error("wrong profile route")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{"20":{"userId":"20","displayName":"Người gửi","avatar":"https://avatar.zadn.vn/sender.jpg"},"999":{"displayName":"Ngoài khung"}}}}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	wg := &sync.WaitGroup{}
	n := &network{c: c, ctx: t.Context(), wg: wg}
	for i := 20; i < 100; i++ {
		n.senderPhoto(strconv.Itoa(i))
	}
	if len(n.senders.want) != 32 {
		t.Fatal("unbounded batch")
	}
	n.pollSenderProfiles(time.Now().Add(time.Second))
	wg.Wait()
	if !n.pollSenderProfiles(time.Now()) || n.senderPhoto("20") != "https://avatar.zadn.vn/sender.jpg" || calls != 1 {
		t.Fatal("profile result not applied")
	}
	if _, ok := n.senders.entries["999"]; ok {
		t.Fatal("unsolicited UID cached")
	}
	for range 10 {
		n.senderPhoto("21")
		n.senderPhoto("20")
	}
	if len(n.senders.want) != 0 {
		t.Fatal("failed profile retried on every frame")
	}
	for i := 100; i < 1000; i++ {
		n.senderPhoto(strconv.Itoa(i))
	}
	if len(n.senders.entries) > senderProfileLimit || len(n.senders.want) > 32 {
		t.Fatal("cache grew past bounds")
	}
}

func newMockProfileClient(t *testing.T, fn func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{"profile": "https://mock.invalid", "group": "https://mock.invalid"},
	}
	raw, _ := json.Marshal(snap)
	path := filepath.Join(t.TempDir(), "mock.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile: path,
		HTTPClient:  &http.Client{Transport: fakeTransport(fn)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestSenderProfileHydrationNoFriendPollutionAndSameNameUIDs(t *testing.T) {
	oldGroups, oldOnline, oldLive, oldContacts, oldPeople := groups, online, live, contactsOnly, people
	oldInfo, oldSel, oldOff, oldHov, oldQ, oldU, oldW, oldH := infoOpen, selected, offset, hovering, query, unread, W, H
	defer func() {
		groups, online, live, contactsOnly, people = oldGroups, oldOnline, oldLive, oldContacts, oldPeople
		infoOpen, selected, offset, hovering, query, unread, W, H = oldInfo, oldSel, oldOff, oldHov, oldQ, oldU, oldW, oldH
	}()

	s := inbox.NewPrivate()
	defer s.Close()
	live = true
	s.DescribeFriend("22", "Bạn Thật", "https://avatar.zadn.vn/friend22.jpg")
	s.Describe("42", "Nhóm thử", 5)
	s.Add(event.GroupMessage{GroupID: "42", Message: model.Message{UIDFrom: "101", MsgID: "m1", SenderName: "Trần Minh", Content: "Chào 1", TimestampMS: 1}})
	s.Add(event.GroupMessage{GroupID: "42", Message: model.Message{UIDFrom: "102", MsgID: "m2", SenderName: "Trần Minh", Content: "Chào 2", TimestampMS: 2}})
	installGroups(s, 4)

	c := newMockProfileClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/social/friend/getminiprofiles" {
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		return &http.Response{
			StatusCode: 200,
			Header:     make(http.Header),
			Request:    r,
			Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{
				"101":{"userId":"101","displayName":"Trần Minh","avatar":"https://avatar.zadn.vn/uid101.jpg"},
				"102":{"userId":"102","displayName":"Trần Minh","avatar":"https://avatar.zadn.vn/uid102.jpg"}
			}}}`)),
		}, nil
	})

	wg := &sync.WaitGroup{}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	n := &network{c: c, ctx: t.Context(), wg: wg, hidden: knownHiddenState()}
	n.senders.now = func() time.Time { return now }
	online = n
	defer n.unbindAvatarEvents()

	if n.senderPhoto("101") != "" || n.senderPhoto("102") != "" {
		t.Fatal("unexpected uncached URL")
	}
	now = now.Add(senderBatchDelay + time.Millisecond)
	n.pollSenderProfiles(now)
	wg.Wait()
	if !n.pollSenderProfiles(now) {
		t.Fatal("expected profile hydration change")
	}

	if got1, got2 := n.senderPhoto("101"), n.senderPhoto("102"); got1 != "https://avatar.zadn.vn/uid101.jpg" || got2 != "https://avatar.zadn.vn/uid102.jpg" {
		t.Fatalf("same-name UIDs collided or missed: 101=%q 102=%q", got1, got2)
	}

	// Non-friend group senders MUST NOT pollute Friends list or create phantom DM rows.
	groups.refresh()
	if len(groups.rows) != 2 {
		t.Fatalf("stranger hydration created phantom rows: %+v", groups.rows)
	}
	contactsOnly = true
	groups.filter()
	if vis := groups.visible(); len(vis) != 1 || groups.rows[vis[0]].ID != "u22" {
		t.Fatalf("stranger leaked into Friends filter: %+v", vis)
	}
	if _, ok := groups.senderPhotos["101"]; ok {
		t.Fatal("non-friend group sender leaked into unbounded groups.senderPhotos")
	}
}

func TestSenderProfileExpiredURLRenewalViaGetAvatarURLAndGetAvatarFallback(t *testing.T) {
	oldGroups, oldOnline, oldPhotos, oldTextures, oldLive, oldPeople := groups, online, photos, textures, live, people
	oldInfo, oldSel, oldOff, oldHov, oldQ, oldU, oldW, oldH := infoOpen, selected, offset, hovering, query, unread, W, H
	defer func() {
		groups, online, photos, textures, live, people = oldGroups, oldOnline, oldPhotos, oldTextures, oldLive, oldPeople
		infoOpen, selected, offset, hovering, query, unread, W, H = oldInfo, oldSel, oldOff, oldHov, oldQ, oldU, oldW, oldH
	}()
	textures = map[key]*tex{}
	live = true

	s := inbox.NewPrivate()
	defer s.Close()
	// Existing direct chat with a non-friend (Friend=false) whose URL expired
	s.DescribeWithAvatar("u301", "Khách hàng", 0, "https://avatar.zadn.vn/301-old.jpg")
	installGroups(s, 2)

	var avatarURLCalls, getAvatarCalls atomic.Int32
	c := newMockProfileClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/social/profile/avatar-url":
			call := avatarURLCalls.Add(1)
			if call == 1 {
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{"301":{"userId":"301","avatar":"https://avatar.zadn.vn/301-new.jpg"}}}}`))}, nil
			}
			if call == 2 {
				// Simulate non-retryable GetAvatarURL API error to trigger single-UID GetAvatar fallback
				return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":-1,"error_message":"unsupported"}`))}, nil
			}
			// Repeatedly return the same dead URL for 303 to verify exhaustion
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{"303":{"userId":"303","avatar":"https://avatar.zadn.vn/303-dead.jpg"}}}}`))}, nil
		case "/api/social/profile/avatar":
			getAvatarCalls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"full_avatar":"https://avatar.zadn.vn/302-full.jpg"}}`))}, nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})

	wg := &sync.WaitGroup{}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	n := &network{c: c, ctx: t.Context(), wg: wg, hidden: knownHiddenState()}
	n.senders.now = func() time.Time { return now }
	online = n
	photos = &avatarCache{pending: map[string]uint64{}, failures: map[string]avatarFailure{}, recentlyUsed: map[string]int{}, owners: map[string]avatarOwner{}}
	defer n.unbindAvatarEvents()

	// 1) Expired/404 image on existing direct row u301 triggers GetAvatarURL renewal.
	if !n.onAvatarImageFailed("https://avatar.zadn.vn/301-old.jpg", now) {
		t.Fatal("expected failure to schedule avatar renewal")
	}
	n.pollSenderProfiles(now)
	wg.Wait()
	if !n.pollSenderProfiles(now) {
		t.Fatal("expected renewed URL to be applied")
	}
	if got := n.senderPhoto("301"); got != "https://avatar.zadn.vn/301-new.jpg" {
		t.Fatalf("renewed URL not applied: %q", got)
	}
	groups.refresh()
	if groups.rows[0].Avatar != "https://avatar.zadn.vn/301-new.jpg" || groups.rows[0].Friend {
		t.Fatalf("direct row not updated cleanly or promoted to friend: %+v", groups.rows[0])
	}

	// 2) Single-UID renewal falls back to ProfileService.GetAvatar when GetAvatarURL fails.
	n.senders.entries["302"] = senderProfileEntry{person: personChoice{id: "302", avatar: "https://avatar.zadn.vn/302-old.jpg"}, used: now}
	n.onAvatarImageFailed("https://avatar.zadn.vn/302-old.jpg", now)
	n.pollSenderProfiles(now)
	wg.Wait()
	if !n.pollSenderProfiles(now) {
		t.Fatal("expected GetAvatar fallback result")
	}
	if got := n.senderPhoto("302"); got != "https://avatar.zadn.vn/302-full.jpg" || getAvatarCalls.Load() != 1 {
		t.Fatalf("GetAvatar fallback failed: url=%q calls=%d", got, getAvatarCalls.Load())
	}

	// 3) Returning the same dead URL repeatedly backs off and exhausts after senderMaxImageRetries.
	n.senders.entries["303"] = senderProfileEntry{person: personChoice{id: "303", avatar: "https://avatar.zadn.vn/303-dead.jpg"}, used: now}
	n.onAvatarImageFailed("https://avatar.zadn.vn/303-dead.jpg", now)
	for attempt := 0; attempt < senderMaxImageRetries; attempt++ {
		n.pollSenderProfiles(now)
		wg.Wait()
		n.pollSenderProfiles(now)
		if attempt+1 < senderMaxImageRetries {
			now = now.Add(senderBackoff(attempt+1) + time.Second)
			n.senderPhoto("303")
			now = now.Add(avatarRenewDelay + time.Millisecond)
		}
	}
	if e := n.senders.entries["303"]; !e.exhausted || n.senderPhoto("303") != "" {
		t.Fatalf("dead URL did not exhaust cleanly: %+v", e)
	}
	beforeCalls := avatarURLCalls.Load()
	now = now.Add(time.Hour)
	n.senderPhoto("303")
	n.pollSenderProfiles(now)
	wg.Wait()
	if avatarURLCalls.Load() != beforeCalls {
		t.Fatal("exhausted sender retried past cap")
	}
}

func TestSenderProfileMidFlightInvalidationAndControlEvents(t *testing.T) {
	oldGroups, oldOnline, oldPhotos, oldTextures, oldLive, oldPeople, oldProfileName, oldProfileAvatar := groups, online, photos, textures, live, people, profileName, profileAvatar
	oldInfo, oldSel, oldOff, oldHov, oldQ, oldU, oldW, oldH := infoOpen, selected, offset, hovering, query, unread, W, H
	defer func() {
		groups, online, photos, textures, live, people, profileName, profileAvatar = oldGroups, oldOnline, oldPhotos, oldTextures, oldLive, oldPeople, oldProfileName, oldProfileAvatar
		infoOpen, selected, offset, hovering, query, unread, W, H = oldInfo, oldSel, oldOff, oldHov, oldQ, oldU, oldW, oldH
	}()
	textures = map[key]*tex{}
	live = true

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeWithAvatar("55", "Nhóm A", 5, "https://avatar.zadn.vn/g55-old.jpg")
	s.DescribeFriend("501", "Bạn cũ", "https://avatar.zadn.vn/501-old.jpg")
	installGroups(s, 4)

	miniStarted := make(chan struct{})
	releaseMini := make(chan struct{})
	var profilesV2Calls, groupInfoCalls, getMeCalls atomic.Int32

	c := newMockProfileClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/social/friend/getminiprofiles":
			close(miniStarted)
			<-releaseMini
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{"401":{"userId":"401","displayName":"Cũ","avatar":"https://avatar.zadn.vn/401-stale.jpg"}}}}`))}, nil
		case "/api/social/friend/getprofiles/v2":
			profilesV2Calls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"changed_profiles":{"501_12":{"userId":"501","displayName":"Bạn mới","avatar":"https://avatar.zadn.vn/501-new.jpg"}}}}`))}, nil
		case "/api/group/getgi/v2":
			groupInfoCalls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"groupId":"55","name":"Nhóm A","avt":"https://avatar.zadn.vn/g55-new.jpg","totalMember":6}}`))}, nil
		case "/api/social/profile/me-v2":
			getMeCalls.Add(1)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"userId":"777","displayName":"Tôi","avatar":"https://avatar.zadn.vn/me-new.jpg"}}`))}, nil
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			return &http.Response{StatusCode: 404, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
	})

	wg := &sync.WaitGroup{}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	n := &network{c: c, ctx: t.Context(), wg: wg, hidden: knownHiddenState()}
	n.senders.now = func() time.Time { return now }
	online = n
	photos = &avatarCache{pending: map[string]uint64{}, failures: map[string]avatarFailure{}, recentlyUsed: map[string]int{}, owners: map[string]avatarOwner{}}
	defer n.unbindAvatarEvents()

	waitControl := func() {
		deadline := time.Now().Add(2 * time.Second)
		for len(n.senders.controls) == 0 && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
		}
		if len(n.senders.controls) == 0 {
			t.Fatal("timed out waiting for control event")
		}
	}

	// 1) Mid-flight GetMiniProfiles stale response discarded after control-event avatar update.
	n.pollSenderProfiles(now) // binds avatar event handlers
	n.senderPhoto("401")
	now = now.Add(senderBatchDelay + time.Millisecond)
	n.pollSenderProfiles(now)
	<-miniStarted

	// External update via GroupControl member update bumps version while GetMiniProfiles is in-flight.
	_ = c.Handle.Dispatch(t.Context(), event.GroupControl{
		Type:          event.GroupMemberJoined,
		GroupID:       "g55",
		UpdateMembers: []event.EventMember{{UID: "401", DisplayName: "Mới", Avatar: "https://avatar.zadn.vn/401-fresh.jpg"}},
	})
	waitControl()
	n.pollSenderProfiles(now)
	if got := n.senderPhoto("401"); got != "https://avatar.zadn.vn/401-fresh.jpg" {
		t.Fatalf("fresh control avatar not applied: %q", got)
	}
	close(releaseMini)
	wg.Wait()
	n.pollSenderProfiles(now)
	if got := n.senderPhoto("401"); got != "https://avatar.zadn.vn/401-fresh.jpg" {
		t.Fatalf("stale in-flight GetMiniProfiles overwrote fresh avatar: %q", got)
	}

	// 2) GroupAvatarUpdated without inline URL triggers Group.GetInfo and updates group row.
	textures[photos.key("https://avatar.zadn.vn/g55-old.jpg")] = &tex{w: 48, h: 48}
	_ = c.Handle.Dispatch(t.Context(), event.GroupControl{Type: event.GroupAvatarUpdated, GroupID: "g55"})
	waitControl()
	n.pollSenderProfiles(now)
	wg.Wait()
	if !n.pollSenderProfiles(now) || groupInfoCalls.Load() != 1 {
		t.Fatalf("group avatar refresh did not run: calls=%d", groupInfoCalls.Load())
	}
	if textures[photos.key("https://avatar.zadn.vn/g55-old.jpg")] != nil {
		t.Fatal("old group avatar texture not invalidated")
	}
	groups.refresh()
	if conversationAvatar(groups.rows[0]) != "https://avatar.zadn.vn/g55-new.jpg" {
		t.Fatalf("group avatar not updated: %+v", groups.rows[0])
	}

	// 3) FriendControl triggers GetProfilesV2 refresh.
	_ = c.Handle.Dispatch(t.Context(), event.FriendControl{Type: event.FriendAdded, UID: "501"})
	waitControl()
	n.pollSenderProfiles(now)
	wg.Wait()
	if !n.pollSenderProfiles(now) || profilesV2Calls.Load() != 1 {
		t.Fatalf("FriendControl did not refresh via GetProfilesV2: calls=%d", profilesV2Calls.Load())
	}
	groups.refresh()
	if conversationAvatar(groups.rows[1]) != "https://avatar.zadn.vn/501-new.jpg" {
		t.Fatalf("friend avatar not updated via GetProfilesV2: %+v", groups.rows[1])
	}

	// 4) Self avatar failure refreshes via GetMe.
	profileAvatar = "https://avatar.zadn.vn/me-old.jpg"
	n.onAvatarImageFailed(profileAvatar, now)
	wg.Wait()
	if !n.pollSenderProfiles(now) || getMeCalls.Load() != 1 || profileAvatar != "https://avatar.zadn.vn/me-new.jpg" {
		t.Fatalf("self avatar refresh failed: calls=%d avatar=%q", getMeCalls.Load(), profileAvatar)
	}
}

func TestSenderProfileFastScroll2000GroupsBounded(t *testing.T) {
	c := newMockProfileClient(t, func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(strings.NewReader(`{"error_code":0,"data":{"profiles":{}}}`))}, nil
	})
	wg := &sync.WaitGroup{}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	n := &network{c: c, ctx: t.Context(), wg: wg}
	n.senders.now = func() time.Time { return now }
	defer n.unbindAvatarEvents()

	for i := 1; i <= 2500; i++ {
		now = now.Add(time.Millisecond)
		n.senderPhoto(strconv.Itoa(10000 + i))
		n.queueGroupAvatarRefresh(model.ID(strconv.Itoa(20000+i)), "https://avatar.zadn.vn/dead.jpg", now)
		if len(n.senders.entries) > senderProfileLimit {
			t.Fatalf("sender cache exceeded bound: %d > %d", len(n.senders.entries), senderProfileLimit)
		}
		if len(n.senders.want) > senderBatchLimit {
			t.Fatalf("sender batch exceeded bound: %d > %d", len(n.senders.want), senderBatchLimit)
		}
		if len(n.senders.groupAvatars) > groupAvatarLimit {
			t.Fatalf("group avatar cache exceeded bound: %d > %d", len(n.senders.groupAvatars), groupAvatarLimit)
		}
		if len(n.senders.groupWant) > groupAvatarQueueLimit {
			t.Fatalf("group avatar queue exceeded bound: %d > %d", len(n.senders.groupWant), groupAvatarQueueLimit)
		}
	}
	wg.Wait()
}
