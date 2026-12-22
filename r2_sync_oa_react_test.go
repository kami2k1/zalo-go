package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

func newR2MockClient(t *testing.T, sendToMe model.ID, rt func(*http.Request) (*http.Response, error)) *zalo.Client {
	t.Helper()
	snap := zalo.SessionSnapshot{
		Version:        1,
		SelfID:         "777",
		Send2MeID:      sendToMe,
		DecryptKey:     "MDEyMzQ1Njc4OWFiY2RlZg==",
		ServiceDomains: map[string]string{},
	}
	for _, k := range []string{
		"chat", "group", "group_board", "reaction", "file",
		"friend_board", "conversation", "profile", "friend", "label",
		"group_cloud_message", "backuppcmobile", "sync_action", "push_act",
	} {
		snap.ServiceDomains[k] = "https://mock.invalid"
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "r2-mock-sync.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := zalo.NewClient(zalo.Config{
		SessionFile:    path,
		HandlerWorkers: 1,
		HTTPClient: &http.Client{
			Transport: fakeTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "mock.invalid" {
					return nil, errors.New("unexpected real host: " + r.URL.Host)
				}
				if rt != nil {
					return rt(r)
				}
				return mockJSONResponse(r, `{"error_code":0,"data":{"msgId":"9007199254749995001","clientId":"1"}}`), nil
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = c.Close()
		c.Handle.Wait()
	})
	return c
}

func TestR2DeliveredSeenLiveUpdatesAndThreadOpenHydration(t *testing.T) {
	restoreSyncGlobals(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)

	var mu sync.Mutex
	var routes []string
	var getStatusCalls atomic.Int32
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		routes = append(routes, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/api/message/getStatusMsg":
			getStatusCalls.Add(1)
			return mockJSONResponse(r, `{"error_code":0,"data":{"statusInfos":[{"tId":"55","ids":[{"id":"55","deliver":"2002","seen":"2001"}]}]}}`), nil
		default:
			return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
		}
	})

	s := inbox.NewPrivate()
	defer s.Close()
	unbind := s.Bind(c)
	defer unbind()

	s.DescribeFriend("55", "Minh Anh", "")
	s.Add(event.GroupMessage{
		GroupID: "u55",
		IsSelf:  true,
		Message: model.Message{
			MsgID:       "2001",
			CliMsgID:    "c-2001",
			UIDFrom:     "777",
			IDTo:        "55",
			MsgType:     model.MsgTypeText,
			Content:     "Tin 1",
			TimestampMS: 1700000001000,
			Status:      1,
		},
	})
	s.Add(event.GroupMessage{
		GroupID: "u55",
		IsSelf:  true,
		Message: model.Message{
			MsgID:       "2002",
			CliMsgID:    "c-2002",
			UIDFrom:     "777",
			IDTo:        "55",
			MsgType:     model.MsgTypeText,
			Content:     "Tin 2",
			TimestampMS: 1700000002000,
			Status:      1,
		},
	})

	live = true
	local = nil
	installGroups(s, 4)
	groups.personal = &organizer{}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	n.initSharing()
	selected = 0
	n.current = "u55"

	// 1. Default outbound Sharing: Typing, Delivered & Seen ON (matching Real Zalo PC).
	if !personal().Sharing.Typing {
		t.Fatal("Sharing.Typing must default ON matching Real Zalo PC")
	}
	if !personal().Sharing.Delivered || !personal().Sharing.Seen || !n.sharing.enabled.Load() {
		t.Fatalf("Delivered/Seen must default ON when privacy allows: sharing=%+v enabled=%v", personal().Sharing, n.sharing.enabled.Load())
	}

	// 2. resolveTimelineDelivery MUST read m.Status even when online.activity.byMessage is empty.
	msgDeliv := inbox.Message{ID: "3001", Self: true, Status: inbox.StatusDelivered}
	dInfo := resolveTimelineDelivery(groups, msgDeliv, 0, []inbox.Message{msgDeliv}, 0)
	if !dInfo.show || dInfo.state != "delivered" || dInfo.label != "Đã nhận" {
		t.Fatalf("resolveTimelineDelivery ignored m.Status=Delivered: %+v", dInfo)
	}
	msgSeen := inbox.Message{ID: "3002", Self: true, Status: inbox.StatusSeen}
	sInfo := resolveTimelineDelivery(groups, msgSeen, 0, []inbox.Message{msgSeen}, 0)
	if !sInfo.show || sInfo.state != "seen" || sInfo.label != "Đã xem" {
		t.Fatalf("resolveTimelineDelivery ignored m.Status=Seen: %+v", sInfo)
	}

	// 3. Opening thread (fetch) calls GetStatus (throttled) and hydrates watermarks:
	// 2001 <= seen(2001) => Đã xem; 2002 <= deliver(2002) => Đã nhận.
	n.fetch()
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		groups.refresh()
		return getStatusCalls.Load() == 1 && len(groups.page) == 2 &&
			groups.page[0].Status == inbox.StatusDelivered &&
			groups.page[1].Status == inbox.StatusSeen
	}, "thread-open GetStatus did not hydrate Delivered/Seen watermarks")

	// Second immediate hydrateThreadStatus call must be throttled (still 1 call).
	n.hydrateThreadStatus("u55")
	time.Sleep(30 * time.Millisecond)
	if getStatusCalls.Load() != 1 {
		t.Fatalf("hydrateThreadStatus was not throttled: calls=%d", getStatusCalls.Load())
	}

	// 4. Live OnSeen advances 2002 from Đã nhận -> Đã xem and bumps Revision immediately!
	revBefore := groups.store.Revision()
	_ = c.Handle.Dispatch(ctx, event.Seen{
		ConvID:   "55",
		IsGroup:  false,
		MsgID:    "2002",
		SeenUIDs: []model.ID{"55"},
	})
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		groups.refresh()
		return groups.store.Revision() > revBefore && len(groups.page) == 2 && groups.page[0].Status == inbox.StatusSeen
	}, "live OnSeen did not advance 2002 to StatusSeen")

	gotPill := resolveTimelineDelivery(groups, groups.page[0], 0, groups.page, 0)
	if !gotPill.show || gotPill.state != "seen" || gotPill.label != "Đã xem" {
		t.Fatalf("timeline pill after OnSeen = %+v, want Đã xem", gotPill)
	}
}

func TestR2OnlinePresenceHeartbeatAndDeactiveSchedule(t *testing.T) {
	restoreSyncGlobals(t)

	var mu sync.Mutex
	var pings []string
	var deactives int
	var fgToBg int
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		switch r.URL.Path {
		case "/api/social/profile/ping":
			pings = append(pings, r.URL.Path)
		case "/api/social/profile/deactive":
			deactives++
		case "/api/social/profile/changefgtobg":
			fgToBg++
		}
		mu.Unlock()
		return mockJSONResponse(r, `{"error_code":0,"data":{"msgId":"9001","clientId":"cid-1"}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("55", "Minh Anh", "")
	live = true
	local = nil
	windowFocused, windowHidden, windowMinimized = true, false, false
	installGroups(s, 4)
	groups.personal = &organizer{}

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	connectionDown.Store(false)

	// 1. Login (initSharing) fires initial PingActive(0) and schedules 60s timer in nextDeadline.
	n.initSharing()
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(time.Now())
		mu.Lock()
		defer mu.Unlock()
		return len(pings) >= 1 && n.sharing.activePingDone == nil
	}, "initSharing did not send initial login PingActive")

	now := time.Now()
	dl := nextDeadline(now)
	if dl.IsZero() || dl.Sub(now) > 65*time.Second {
		t.Fatalf("nextDeadline did not schedule 60s presence ping: dl=%v", dl)
	}

	// 2. Focus gained triggers ActiveStatusFirstForeground (2).
	n.onPresenceForeground(now.Add(1 * time.Second))
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(now.Add(2 * time.Second))
		mu.Lock()
		defer mu.Unlock()
		return len(pings) >= 2 && n.sharing.activePingDone == nil
	}, "onPresenceForeground did not trigger PingActive(2)")

	// 3. Sending a message triggers ActiveStatusKeepForeground (1).
	n.onPresenceSendMessage(now.Add(10 * time.Second))
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(now.Add(11 * time.Second))
		mu.Lock()
		defer mu.Unlock()
		return len(pings) >= 3 && n.sharing.activePingDone == nil
	}, "onPresenceSendMessage did not trigger PingActive(1)")

	// 4. Focus lost sends ChangeFgToBg, and 60s periodic tick while backgrounded & not idle pings KeepBackground (4).
	windowFocused = false
	n.onPresenceBackground(now.Add(15 * time.Second))
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return fgToBg >= 1
	}, "onPresenceBackground did not send ChangeFgToBg")

	bgTick := n.sharing.activePingNext.Add(time.Second)
	n.tickPresence(bgTick)
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(bgTick.Add(time.Second))
		mu.Lock()
		defer mu.Unlock()
		return len(pings) >= 4 && n.sharing.activePingDone == nil
	}, "background 60s tickPresence did not trigger PingActive(4)")

	// 5. Idle >= 180s transitions to deactive, calls DeactiveV2, and zeroes nextPresenceDeadline (0.00% idle spin!).
	idleAt := n.sharing.lastInteraction.Add(idleDeactiveTimeout + time.Second)
	n.tickPresence(idleAt)
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(idleAt.Add(time.Second))
		mu.Lock()
		defer mu.Unlock()
		return deactives >= 1 && n.sharing.deactiveDone == nil
	}, "180s idle did not trigger DeactiveV2")

	if n.sharing.presenceState != presenceDeactive {
		t.Fatalf("presenceState = %v, want presenceDeactive", n.sharing.presenceState)
	}
	if pdl := n.nextPresenceDeadline(idleAt); !pdl.IsZero() {
		t.Fatalf("deactive state must have zero nextPresenceDeadline (0%% idle spin), got %v", pdl)
	}

	// 6. Unlocking from App Lock triggers PingActive again, and locking triggers DeactiveV2.
	windowFocused = true
	desktopOS.onLockStateChanged(false)
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(time.Now())
		mu.Lock()
		defer mu.Unlock()
		return len(pings) >= 5 && n.sharing.activePingDone == nil
	}, "unlock did not trigger PingActive(2)")

	desktopOS.onLockStateChanged(true)
	waitUntil(t, 2*time.Second, func() bool {
		n.tickPresence(time.Now())
		mu.Lock()
		defer mu.Unlock()
		return deactives >= 2 && n.sharing.deactiveDone == nil
	}, "app lock did not trigger DeactiveV2")

	// 7. Clean exit sendDeactiveSync fires DeactiveV2 synchronously when active.
	n.sharing.deactiveSent = false
	n.sendDeactiveSync(time.Second)
	mu.Lock()
	gotDeactives := deactives
	mu.Unlock()
	if gotDeactives < 3 {
		t.Fatalf("sendDeactiveSync did not call DeactiveV2: count=%d", gotDeactives)
	}
}

func TestR2CumulativeOptimisticReactionsPopupAndMsgType(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("set TEST_GPU=1 for SDL2 timeline render test")
	}
	restoreSyncGlobals(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	var failNext atomic.Bool
	var reactCalls atomic.Int32
	c := newMockSyncClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/message/reaction" || r.URL.Path == "/api/group/reaction" {
			reactCalls.Add(1)
			if failNext.Load() {
				return mockJSONResponse(r, `{"error_code":500,"error_message":"mock react error"}`), nil
			}
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	unbind := s.Bind(c)
	defer unbind()

	s.DescribeFriend("55", "Minh Anh", "")
	base := time.Now().Add(-time.Minute).UnixMilli()
	s.Add(event.GroupMessage{
		GroupID: "u55",
		Message: model.Message{
			MsgID:       "m-local-1",
			GlobalMsgID: "9007199254748888",
			CliMsgID:    "77001",
			UIDFrom:     "55",
			SenderName:  "Minh Anh",
			MsgType:     model.MsgTypeVideo,
			Content:     "Video clip",
			TimestampMS: base,
		},
	})
	// Peer reacts first with 😂; self has NOT reacted yet!
	s.ReactBy("u55", "9007199254748888", "55", "😂", time.UnixMilli(base+1000))

	live = true
	local = nil
	W, H = 960, 680
	infoOpen = false
	installGroups(s, 4)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	n := startNetwork(ctx, c, &wg)
	defer func() {
		cancel()
		wg.Wait()
	}()
	online = n
	n.hidden = knownHiddenState()
	selected = 0
	n.current = "u55"
	groups.refresh()

	// 1. Self has NOT reacted yet -> activeEm must be "" and hasReact must be false (self-only ownership!).
	groups.drawChat(split(), H-composerHeight())
	if len(timelineQuickReactHits) == 0 {
		t.Fatal("expected quick-react button on incoming message")
	}
	qr := timelineQuickReactHits[0]
	if qr.activeEm != "" {
		t.Fatalf("peer reaction leaked into self activeEm: %q", qr.activeEm)
	}

	// 2. Hover quick-react to open emoji popup, then move cursor UP into the popup
	// and hold across frames (>100ms): popup MUST NOT collapse (timelinePrevReactPopup fix!).
	setTimelineHover(qr.x+qr.w/2, qr.y+qr.h/2)
	groups.drawChat(split(), H-composerHeight())
	if !timelineReactPopup.open || len(timelineReactPopup.emojiHits) < 6 {
		t.Fatalf("expected 6-emoji popup open, got %+v", timelineReactPopup)
	}
	if timelineReactPopup.hasReact {
		t.Fatal("Clear (X) button must NOT appear when only peer reacted")
	}
	heartHit := timelineReactPopup.emojiHits[1] // ❤️
	// Move cursor into popup on Heart and simulate hover grace expiring (>100ms).
	setTimelineHover(heartHit.x+heartHit.w/2, heartHit.y+heartHit.h/2)
	timelineHoverGraceUntil = time.Now().Add(-500 * time.Millisecond)
	groups.drawChat(split(), H-composerHeight())
	if !timelineReactPopup.open {
		t.Fatal("hover emoji picker popup collapsed when cursor moved onto Heart!")
	}

	// 3. Click Heart -> IMMEDIATE optimistic count update (1 -> 2) before HTTP completes!
	if !timelineClick(heartHit.x+heartHit.w/2, heartHit.y+heartHit.h/2) {
		t.Fatal("clicking Heart in popup did not register")
	}
	_, total := collectReactionSummary(groups, groups.page[0])
	if total != 2 {
		t.Fatalf("expected immediate optimistic count 2 after clicking Heart, got %d", total)
	}
	// Click Like twice rapidly -> optimistic count goes 2 -> 3 -> 4!
	sendTimelineReaction(groups.page[0], "👍")
	sendTimelineReaction(groups.page[0], "👍")
	_, total = collectReactionSummary(groups, groups.page[0])
	if total != 4 {
		t.Fatalf("expected cumulative optimistic count 4 after 2 Likes, got %d", total)
	}
	// Wait for all 3 HTTP requests to finish -> HTTP 200 MUST NOT double-count (remains 4!).
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		groups.refresh()
		return reactCalls.Load() == 3
	}, "react HTTP requests did not complete")
	_, total = collectReactionSummary(groups, groups.page[0])
	if total != 4 {
		t.Fatalf("HTTP 200 double-counted reactions: got %d, want 4", total)
	}

	// 4. HTTP error rolls back optimistic +1 cleanly!
	failNext.Store(true)
	sendTimelineReaction(groups.page[0], "👍")
	_, midTotal := collectReactionSummary(groups, groups.page[0])
	if midTotal != 5 {
		t.Fatalf("expected optimistic 5 before error rollback, got %d", midTotal)
	}
	waitUntil(t, 2*time.Second, func() bool {
		n.tick()
		groups.refresh()
		return reactCalls.Load() == 4
	}, "failing react HTTP did not finish")
	_, afterFailTotal := collectReactionSummary(groups, groups.page[0])
	if afterFailTotal != 4 {
		t.Fatalf("HTTP error did not roll back optimistic reaction: got %d, want 4", afterFailTotal)
	}

	// 5. Verify ReactionMsgType() mapping for Video=18, Location=17, Contact=6.
	if got := model.MsgTypeVideo.ReactionMsgType(); got != 18 {
		t.Fatalf("MsgTypeVideo.ReactionMsgType() = %d, want 18", got)
	}
	if got := model.MsgTypeLocation.ReactionMsgType(); got != 17 {
		t.Fatalf("MsgTypeLocation.ReactionMsgType() = %d, want 17", got)
	}
	if got := model.MsgTypeContact.ReactionMsgType(); got != 6 {
		t.Fatalf("MsgTypeContact.ReactionMsgType() = %d, want 6", got)
	}

	// 6. Verify groupReactorsByEmoji sums cumulative Count.
	grouped, gTotal := groupReactorsByEmoji(groups.store.ReactorsForMessage(selected, groups.page[0]), "", 0)
	if gTotal != 4 || len(grouped) != 3 {
		t.Fatalf("groupReactorsByEmoji mismatch: total=%d groups=%+v", gTotal, grouped)
	}
}

func TestR2OARecognitionGoldBadgeNoStrangerAndCloudHistory(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("set TEST_GPU=1 for SDL2 header render test")
	}
	restoreSyncGlobals(t)
	resetPeerHeaderCaches()
	t.Cleanup(resetPeerHeaderCaches)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	var sawOAFlag atomic.Bool
	c := newR2MockClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/api/cm/getrecentv2" {
			params := decryptSyncP2QueryParams(t, r)
			if v, ok := params["isOA"]; ok {
				if n, okNum := v.(float64); okNum && n == 1 {
					sawOAFlag.Store(true)
				} else if b, okBool := v.(bool); okBool && b {
					sawOAFlag.Store(true)
				}
			}
			return mockJSONResponse(r, `{"error_code":0,"data":{"groupMsgs":[],"hasMore":false}}`), nil
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})

	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u88001", "VIB trên Zalo", 0)
	s.Describe("u88002", "Zalo Bot", 0)
	s.Describe("u88003", "Quang Dev", 0)
	live = true
	local = nil
	W, H = 1000, 720
	installGroups(s, 4)
	online = &network{c: c, ctx: context.Background(), archive: nil}

	// 1. Feed GetMiniProfiles response with type=5 (binary "101", verified OA) and type=8 (binary "1000", Bot).
	miniRaw := json.RawMessage(`{
		"profiles": {
			"88001": {"userId":"88001","displayName":"VIB trên Zalo","type":5,"oaInfo":{"oaId":"88001","isVerified":1}},
			"88002": {"userId":"88002","displayName":"Zalo Bot","type":8}
		}
	}`)
	parsed := memberProfiles(miniRaw, []model.ID{"88001", "88002"})
	if parsed["88001"].name != "VIB trên Zalo" {
		t.Fatalf("memberProfiles lost OA name: %+v", parsed)
	}
	groups.refresh()

	oaRow := groups.rows[0]
	botRow := groups.rows[1]
	if !oaRow.IsOA || !oaRow.OAVerified {
		t.Fatalf("OA flags not synced to inbox.Row: %+v", oaRow)
	}
	if !isThreadOARow(oaRow) || !isThreadOAVerifiedRow(oaRow) {
		t.Fatalf("isThreadOARow/Verified false for type=5 OA")
	}
	if !isThreadBotRow(botRow) || isThreadOARow(botRow) {
		t.Fatalf("type=8 must be Bot, not OA: bot=%v oa=%v", isThreadBotRow(botRow), isThreadOARow(botRow))
	}

	// 2. OA MUST NOT be classified as Stranger, MUST NOT show Stranger banner, MUST NOT show Mobile Sync divider.
	if isThreadStrangerRow(oaRow) || isStrangerRow(oaRow) {
		t.Fatal("OA was misclassified as Stranger!")
	}
	selected = 0
	for _, bk := range computeChatBanners(groups) {
		if bk == bannerStranger {
			t.Fatal("OA thread rendered Stranger banner!")
		}
	}
	// Even if a PhoneTransferManager is attached, OA MUST NOT show "Đồng bộ từ điện thoại".
	_, _, _, mgr, _ := openTestTransferSetup(t, "777")
	phoneTransferBindings.Store(online, &networkTransferBinding{mgr: mgr, unbind: func() {}})
	t.Cleanup(func() { releasePhoneTransferForNetwork(online) })
	if isPhoneTransferActionAvailableForSelected(groups) {
		t.Fatal("OA thread must NOT offer 1-1 mobile sync divider!")
	}
	// Normal non-OA 1-1 DM (Quang Dev, slot 2) MUST offer mobile sync divider.
	selected = 2
	if !isPhoneTransferActionAvailableForSelected(groups) {
		t.Fatal("non-OA 1-1 DM must offer 1-1 mobile sync divider")
	}

	// 3. OA Cloud History enabled with isOA=1.
	supported, isOA := isCloudHistorySupported(c, "u88001")
	if !supported || !isOA {
		t.Fatalf("isCloudHistorySupported(OA) = (%v, %v), want (true, true)", supported, isOA)
	}
	if _, err := fetchCloudHistoryPage(context.Background(), c, "u88001", cloudCursor{mid: zalo.MaxCloudMsgID}, nil); err != nil {
		t.Fatalf("fetchCloudHistoryPage(OA) failed: %v", err)
	}
	if !sawOAFlag.Load() {
		t.Fatal("OA cloud history did not hit /api/cm/getrecentv2")
	}

	// 4. convPreviewIcon for sendBubbleMessage call row uses call icon (NEVER icon-outline-contact) and suppresses "Bạn: ".
	callRow := inbox.Row{
		ID:          "u88003",
		Direct:      true,
		Received:    1,
		LastSelf:    true,
		LastMsgType: string(model.MsgTypeContact),
		LastAction:  "recommened.calling",
		Preview:     "sendBubbleMessage",
	}
	meta := convPreviewIcon(callRow, "sendBubbleMessage", false)
	if meta.iconName == "icon-outline-contact" || meta.iconName == "" {
		t.Fatalf("call preview used wrong icon %q (must not be icon-outline-contact)", meta.iconName)
	}
	if !meta.noPrefix {
		t.Fatal("call preview must set noPrefix=true")
	}
	if strings.Contains(strings.ToLower(meta.text), "sendbubblemessage") {
		t.Fatalf("convPreviewIcon leaked sendBubbleMessage: %q", meta.text)
	}

	// 5. convPreviewIcon self-heals raw JSON array preview on VIB OA.
	oaPreviewRow := inbox.Row{
		ID:          "u88001",
		Direct:      true,
		IsOA:        true,
		OAVerified:  true,
		Received:    1,
		LastMsgType: string(inbox.MsgTypeOA),
		Preview:     `[{"type":"l.a.header.full","title":"\uD83D\uDCB3 \u0110\u1EB7c quy\u1EC1n"}]`,
	}
	oaMeta := convPreviewIcon(oaPreviewRow, "", false)
	if oaMeta.text != "💳 Đặc quyền" {
		t.Fatalf("convPreviewIcon did not decode raw OA JSON: %q", oaMeta.text)
	}

	// 6. Header renders OA cleanly without panicking.
	selected = 0
	drawChatHeaderV2(chatLeft(), titleH, split()-chatLeft(), headerH)
}

func TestR2BannerRightEdgeClippingAndDPISync(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("set TEST_GPU=1 for SDL2 banner render test")
	}
	restoreSyncGlobals(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	// 1. Verify syncDisplayDPI updates W, H via syncWindowSize() when windowMaximized == true.
	oldWin, oldGetWinSize, oldGetDPI := win, api.GetWindowSize, api.GetDisplayDPI
	oldSetMax, oldSetMin, oldSetRes := api.SetWindowMaximumSize, api.SetWindowMinimumSize, api.SetWindowResizable
	oldSetSize, oldRestore := api.SetWindowSize, api.RestoreWindow
	oldMax, oldW, oldH, oldScale := windowMaximized, W, H, currentDPIScale()
	defer func() {
		win = oldWin
		api.GetWindowSize = oldGetWinSize
		api.GetDisplayDPI = oldGetDPI
		api.SetWindowMaximumSize = oldSetMax
		api.SetWindowMinimumSize = oldSetMin
		api.SetWindowResizable = oldSetRes
		api.SetWindowSize = oldSetSize
		api.RestoreWindow = oldRestore
		windowMaximized = oldMax
		W, H = oldW, oldH
		setDPIScale(oldScale)
	}()

	win = 1
	windowMaximized = true
	windowMinimized = false
	windowHidden = false
	W, H = 1920, 1080
	setDPIScale(1.0)
	api.SetWindowMaximumSize = func(uintptr, int32, int32) {}
	api.SetWindowMinimumSize = func(uintptr, int32, int32) {}
	api.SetWindowResizable = func(uintptr, int32) {}
	api.SetWindowSize = func(uintptr, int32, int32) {}
	api.RestoreWindow = func(uintptr) {}
	api.GetWindowSize = func(_ uintptr, pw, ph *int32) {
		// Simulate 1920x1080 physical pixels on a maximized 125% DPI monitor.
		*pw, *ph = 1920, 1080
	}
	api.GetDisplayDPI = func(_ int32, ddpi, _, _ *float32) int32 {
		*ddpi = 120.0 // 125% scale
		return 0
	}
	if !syncDisplayDPI(0) {
		t.Fatal("expected syncDisplayDPI to detect 1.0 -> 1.25 scale change")
	}
	// 1920 / 1.25 = 1536, 1080 / 1.25 = 864!
	if W != 1536 || H != 864 {
		t.Fatalf("maximized DPI change left stale logical W=%d H=%d, want 1536x864", W, H)
	}

	// 2. Verify drawChatBannerStack Stranger banner buttons NEVER overflow past right edge at narrow & wide widths.
	setDPIScale(1.0)
	s := inbox.NewPrivate()
	defer s.Close()
	s.Describe("u7001", "Người lạ kiểm thử", 0)
	live = true
	local = nil
	installGroups(s, 2)
	selected = 0

	for _, paneW := range []int{240, 480, 620} {
		W, H = navEnd+paneW, 720
		infoOpen = false
		right := chatLeft() + paneW
		drawChatBannerStack(groups, right, currentTimelinePalette(), -1, -1, false)
		if len(timelineBannerHits) == 0 {
			t.Fatalf("paneW=%d: expected stranger banner hits", paneW)
		}
		for _, h := range timelineBannerHits {
			if int(h.r.X+h.r.W) > right {
				t.Fatalf("paneW=%d: banner hit %q overflowed right edge %d (rect=%+v)", paneW, h.kind, right, h.r)
			}
			if int(h.r.X) < chatLeft()+6 {
				t.Fatalf("paneW=%d: banner hit %q overflowed left edge %d (rect=%+v)", paneW, h.kind, chatLeft()+6, h.r)
			}
		}
	}
}

func TestR2MobileSyncV2V1KeyFormatAndUIClickTriggers(t *testing.T) {
	if os.Getenv("TEST_GPU") == "" {
		t.Skip("set TEST_GPU=1 for SDL2 mobile sync UI test")
	}
	restoreSyncGlobals(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()

	// 1. generateSessionKeypair emits raw single-line Base64 SPKI DER (NO PEM headers/newlines),
	// and UnwrapKey decrypts real Zalo PKCS1v15 ciphertext!
	priv, pubB64, err := generateSessionKeypair()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pubB64, "BEGIN PUBLIC KEY") || strings.ContainsAny(pubB64, "\r\n") {
		t.Fatalf("generateSessionKeypair must emit raw single-line Base64 SPKI DER, got %q", pubB64[:min(40, len(pubB64))])
	}
	if _, err := base64.StdEncoding.DecodeString(pubB64); err != nil {
		t.Fatalf("public key is not valid base64: %v", err)
	}
	aesKey := mustRandomAESKey(t)
	wrappedPKCS1, err := WrapTransferKeyPKCS1v15(pubB64, aesKey)
	if err != nil {
		t.Fatal(err)
	}
	unwrapped, err := (DefaultTransferCodec{}).UnwrapKey(priv, wrappedPKCS1)
	if err != nil || !slices.Equal(unwrapped, aesKey) {
		t.Fatalf("UnwrapKey failed on PKCS1v15 ciphertext: err=%v", err)
	}

	// $zdb container returns explicit Vietnamese diagnostic instead of cryptic GCM error.
	_, zdbErr := (DefaultTransferCodec{}).DecryptChunk(aesKey, "10001", "s1", 0, []byte("$zdb-encrypted-sqlite-payload"))
	if zdbErr == nil || !strings.Contains(zdbErr.Error(), "$zdb") {
		t.Fatalf("expected explicit $zdb diagnostic error, got %v", zdbErr)
	}

	// 2. RunPhoneTransfer(ModePhoneTransferV2) MUST NOT abort when GetBackupMsgInfo returns an error!
	_, _, apiMock, mgr, _ := openTestTransferSetup(t, "10001")
	mobile := newRealMobileSyncV2Peer(t)
	apiMock.backupInfoErr = errors.New("server 604 get_backupmsginfo unavailable")
	apiMock.onRequestV2 = func(payload map[string]any) (json.RawMessage, error) {
		syncID, ikB64, ekB64, _ := assertValidSyncV2Request(t, payload)
		blob := mobile.sealMetadataMsgChunk(t, ikB64, ekB64, Sync2MessageChunk{
			Platform: Sync2PlatformMobile,
			Partitions: []Sync2Partition{
				{
					ID: "oneone/55",
					Messages: []Sync2Message{
						{SenderID: "55", ClientID: 1700000090, MsgType: Sync2MsgTypeText, Timestamp: 1700000090000, GlobalID: "9007199254749100", Content: "Từ mobile"},
					},
				},
			},
		})
		u := "https://files-wpa.chat.zalo.me/t/c0.bin"
		apiMock.mu.Lock()
		apiMock.chunks[u] = blob
		apiMock.mu.Unlock()
		go func() {
			time.Sleep(10 * time.Millisecond)
			// Also exercise HandleSyncState with parsed ActType/Action/Data (r2-api-core).
			statusBytes, _ := json.Marshal(map[string]any{
				"syncId": syncID, "status": MobileStatusConfirmed, "fromDevice": zalo.SyncV2DeviceMobile,
			})
			mgr.HandleSyncState(event.SyncState{
				Cmd:     WSCmdSyncRequest,
				ActType: "transfer_sync2",
				Action:  "transfer_status",
				Data:    statusBytes,
			})
			b0, _ := json.Marshal(map[string]any{
				"syncId": syncID, "idx": 0, "isLast": true,
				"batchType": zalo.SyncV2BatchMetadataEmbedded, "msgUrl": u, "err": 0,
			})
			mgr.HandleSyncState(event.SyncState{
				Cmd:     WSCmdSyncRequest,
				ActType: "transfer_sync2",
				Action:  "upload_batch",
				Data:    b0,
			})
		}()
		respBytes, _ := json.Marshal(map[string]any{"syncId": syncID})
		return respBytes, nil
	}
	snap, err := mgr.RunPhoneTransfer(context.Background(), PhoneTransferOptions{
		Mode:             ModePhoneTransferV2,
		SyncV2DBType:     "message",
		SyncV2Partitions: []string{"oneone/55"},
	})
	if err != nil || snap.State != TransferCompleted || snap.ImportedMessages != 1 {
		t.Fatalf("Sync V2 aborted on GetBackupMsgInfo failure: err=%v snap=%+v", err, snap)
	}

	// 3. HandleControlEvent("syncmsgmb", "transfer_error", ...) delivers error to active batchErrCh.
	errCh := make(chan error, 1)
	activeV1 := v1ControlReviewManager()
	activeV1.batchErrCh = errCh
	activeV1.HandleControlEvent("syncmsgmb", "transfer_error", json.RawMessage(`{"pc_name":"TEST-PC","public_key":"current-public-identity","error_code":401,"message":"mobile declined"}`))
	select {
	case gotErr := <-errCh:
		if gotErr == nil || !strings.Contains(gotErr.Error(), "401") {
			t.Fatalf("unexpected syncmsgmb transfer_error: %v", gotErr)
		}
	case <-time.After(time.Second):
		t.Fatal("syncmsgmb transfer_error was dropped!")
	}

	// 3b. Verify zaloTransferAPI.RequestTransferSyncV2 routes over WS (RequestSyncV2), NEVER dead HTTP 12888.
	var hitDeadHTTP12888 atomic.Bool
	wsCheckClient := newR2MockClient(t, "9009001", func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "transfer-sync-v2") {
			hitDeadHTTP12888.Store(true)
		}
		return mockJSONResponse(r, `{"error_code":0,"data":{}}`), nil
	})
	_, wsErr := (&zaloTransferAPI{c: wsCheckClient}).RequestTransferSyncV2(context.Background(), map[string]any{
		"data": map[string]any{"publicKey": pubB64},
	})
	if hitDeadHTTP12888.Load() {
		t.Fatal("zaloTransferAPI.RequestTransferSyncV2 still hit dead HTTP /api/transfer-sync-v2/request-sync (cmd 12888)!")
	}
	if wsErr == nil {
		t.Fatal("expected WS closed error when websocket is not connected")
	}

	// 4. Settings Tab 3: compact mode lands directly in pane, full card clickable, visible feedback in --private mode.
	W, H = 640, 680
	online = nil
	openSettingsModal(settingsTabSync)
	if !settingsUI.compactInPane || settingsUI.tab != settingsTabSync {
		t.Fatalf("compact Settings Tab 3 failed to land directly on sync pane: compactInPane=%v tab=%d", settingsUI.compactInPane, settingsUI.tab)
	}
	drawSettingsModal()
	var cardHit *settingsHit
	for i := range settingsUI.hits {
		if settingsUI.hits[i].id == "sync:phone2pc" {
			cardHit = &settingsUI.hits[i]
			break
		}
	}
	if cardHit == nil || cardHit.r.H < 100 {
		t.Fatalf("Settings Tab 3 sync:phone2pc card hit missing or too small: %+v", cardHit)
	}
	// Click near top of card (not only bottom 30px button) in --private mode -> immediate visible error message!
	settingsModalClick(int(cardHit.r.X+24), int(cardHit.r.Y+24))
	if settingsUI.statusMsg == "" || !settingsUI.statusErr {
		t.Fatalf("clicking Settings Tab 3 sync card in --private mode gave no feedback: msg=%q err=%v", settingsUI.statusMsg, settingsUI.statusErr)
	}
	closeSettingsModal()

	// 5. Short 1-on-1 DM (< 32 messages) shows "Đồng bộ từ điện thoại" divider immediately with hand cursor!
	W, H = 1000, 720
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("55", "Quang Dev", "")
	s.Add(event.GroupMessage{
		GroupID: "u55",
		Message: model.Message{MsgID: "m1", UIDFrom: "55", SenderName: "Quang Dev", MsgType: model.MsgTypeText, Content: "Chào bạn", TimestampMS: time.Now().UnixMilli() - 2000},
	})
	s.Add(event.GroupMessage{
		GroupID: "u55",
		IsSelf:  true,
		Message: model.Message{MsgID: "m2", UIDFrom: "777", IDTo: "55", MsgType: model.MsgTypeText, Content: "Chào Quang", TimestampMS: time.Now().UnixMilli() - 1000},
	})
	live = true
	local = nil
	installGroups(s, 2)
	c := newMockSyncClient(t, "9009001", nil)
	online = &network{c: c, ctx: context.Background(), hidden: knownHiddenState()}
	phoneTransferBindings.Store(online, &networkTransferBinding{mgr: mgr, unbind: func() {}})
	t.Cleanup(func() { releasePhoneTransferForNetwork(online) })
	selected = 0
	groups.syncing = false
	groups.read(-1)
	if !groups.noOlder {
		t.Fatal("short 1-on-1 DM (<32 msgs) must set groups.noOlder=true so mobile sync divider renders immediately")
	}
	groups.drawChat(split(), H-composerHeight())
	if timelinePhoneTransferRect.W == 0 {
		t.Fatal("1-on-1 DM with 2 messages did not render clickable Đồng bộ từ điện thoại pill")
	}
	cx := int(timelinePhoneTransferRect.X + timelinePhoneTransferRect.W/2)
	cy := int(timelinePhoneTransferRect.Y + timelinePhoneTransferRect.H/2)
	cur := resolveTimelineCursor(cx, cy)
	if cur != sdlCursorHand {
		t.Fatalf("cursor over Đồng bộ từ điện thoại pill = %d, want sdlCursorHand (%d)", cur, sdlCursorHand)
	}
	// Clicking the pill opens the phone transfer UI sheet (never silent no-op).
	if !timelineClick(cx, cy) || sheet == nil {
		t.Fatalf("clicking Đồng bộ từ điện thoại pill did not open transfer sheet (sheet=%v)", sheet)
	}
	dismissSheet()
}

func TestR2OptimisticStickerEchoPreservesMetadata(t *testing.T) {
	restoreSyncGlobals(t)
	s := inbox.NewPrivate()
	defer s.Close()
	s.DescribeFriend("55", "Minh Anh", "")
	live = true
	local = nil
	installGroups(s, 2)
	c := newMockSyncClient(t, "9009001", nil)
	n := &network{c: c, ctx: context.Background()}
	online = n
	selected = 0

	op := operation{
		action:   "sticker",
		id:       "u55",
		direct:   true,
		clientID: "cli-st-1",
		sticker: model.StickerItem{
			ID:            7701,
			CateID:        42,
			Type:          2,
			StickerURL:    "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=7701&size=130",
			StickerWebp:   "https://zalo-api.zadn.vn/api/emoticon/sticker/webpc?eid=7701&size=130&webp=1",
			StickerSprite: "https://zalo-api.zadn.vn/api/emoticon/sprite?eid=7701",
			Text:          "Cười",
		},
	}
	n.handleFinished(result{op: op, id: "9007199254749901"}, true, groups.rows[0])
	groups.refresh()
	if len(groups.page) != 1 {
		t.Fatalf("expected 1 echoed sticker message, got %d", len(groups.page))
	}
	sc := groups.page[0].Card().Sticker
	if sc == nil || sc.StickerID != "7701" || sc.CateID != "42" || sc.Type != 2 || sc.AnimURL == "" || sc.SpriteURL == "" {
		t.Fatalf("optimistic sticker echo lost metadata: %+v", sc)
	}
}
