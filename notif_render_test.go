package main

import (
	"context"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kami2k1/zalo-api/model"
	"zalo-go/internal/inbox"
)

func TestNotifRenderLightDarkAndPixels(t *testing.T) {
	light := renderNotificationCard(notifRenderSpec{
		Title:     "Nguyễn Văn A",
		Body:      "Chiều nay 3h họp dự án nhé mọi người",
		AvatarKey: "u1001",
		Dark:      false,
		Scale:     1.0,
	})
	if light.Bounds().Dx() != notifCanvasW || light.Bounds().Dy() != notifCanvasH {
		t.Fatalf("unexpected 1x canvas dims: got %dx%d want %dx%d", light.Bounds().Dx(), light.Bounds().Dy(), notifCanvasW, notifCanvasH)
	}
	// Outer corner (0,0) must be transparent.
	if a := light.NRGBAAt(0, 0).A; a != 0 {
		t.Fatalf("expected transparent outer corner (0,0), got alpha=%d", a)
	}
	// Card interior bottom-middle must be pure white (#ffffff).
	m := computeNotifMetrics(1.0)
	c := light.NRGBAAt(m.cardX+200, m.cardY+m.cardH-6)
	if c.R != 0xff || c.G != 0xff || c.B != 0xff || c.A != 0xff {
		t.Fatalf("unexpected light card bg pixel: %+v", c)
	}
	// Soft drop shadow must be visible below the card.
	shadowPx := light.NRGBAAt(m.cardX+m.cardW/2, m.cardY+m.cardH+3)
	if shadowPx.A == 0 {
		t.Fatalf("expected non-zero drop shadow below light card, got %+v", shadowPx)
	}

	// Dark mode card (#22262b interior + crisp lighter text pixels).
	dark := renderNotificationCard(notifRenderSpec{
		Title:     "Trúc Nguyễn",
		Body:      "Đã gửi tài liệu báo cáo quý IV",
		AvatarKey: "u2002",
		Dark:      true,
		Scale:     1.0,
	})
	dc := dark.NRGBAAt(m.cardX+200, m.cardY+m.cardH-6)
	if dc.R != 0x22 || dc.G != 0x26 || dc.B != 0x2b || dc.A != 0xff {
		t.Fatalf("unexpected dark card bg pixel: %+v", dc)
	}

	// Verify DPI scaling (1.5x -> 549x147).
	hidpi := renderNotificationCard(notifRenderSpec{
		Title: "HiDPI Test",
		Body:  "150% scale",
		Scale: 1.5,
	})
	if hidpi.Bounds().Dx() != 549 || hidpi.Bounds().Dy() != 147 {
		t.Fatalf("unexpected 1.5x canvas dims: %dx%d", hidpi.Bounds().Dx(), hidpi.Bounds().Dy())
	}

	// Premultiplied BGRA swizzle invariants (B,G,R <= A everywhere; A==0 => 0).
	bgra := make([]byte, light.Bounds().Dx()*light.Bounds().Dy()*4)
	rgbaToPremulBGRA(light, bgra)
	for i := 0; i < len(bgra); i += 4 {
		b, g, r, a := bgra[i], bgra[i+1], bgra[i+2], bgra[i+3]
		if a == 0 && (b != 0 || g != 0 || r != 0) {
			t.Fatalf("non-zero premul pixel with alpha=0 at offset %d: %v", i, bgra[i:i+4])
		}
		if b > a || g > a || r > a {
			t.Fatalf("premul invariant violated at offset %d: BGRA=%v", i, bgra[i:i+4])
		}
	}
}

func TestNotifRenderCategoryStripeUrgencyPrefixAndAvatar(t *testing.T) {
	m := computeNotifMetrics(1.0)

	// 1. 4px left category #zlabel stripe (#ff6905) + #db342e urgency prefix.
	im := renderNotificationCard(notifRenderSpec{
		Title:       "Nhóm Sản Phẩm",
		TitlePrefix: "Khẩn cấp - ",
		Body:        "Họp gấp ngay bây giờ",
		LabelColor:  0xff6905,
		AvatarKind:  notifAvatarInitials,
		AvatarKey:   "g900",
		Scale:       1.0,
	})
	stripePx := im.NRGBAAt(m.cardX+2, m.cardY+40)
	if stripePx.R != 0xff || stripePx.G != 0x69 || stripePx.B != 0x05 || stripePx.A != 0xff {
		t.Fatalf("expected #ff6905 category stripe at left edge, got %+v", stripePx)
	}
	// Verify red urgency pixels (#db342e) appear in title band.
	redHits := 0
	for y := m.cardY + 14; y < m.cardY+40; y++ {
		for x := m.cardX + 70; x < m.cardX+200; x++ {
			px := im.NRGBAAt(x, y)
			if int(px.R)-int(px.G) > 80 && int(px.R)-int(px.B) > 80 {
				redHits++
			}
		}
	}
	if redHits < 15 {
		t.Fatalf("expected #db342e urgency prefix red pixels in title band, got %d hits", redHits)
	}

	// 2. Circular 52x52 photo avatar (solid green square input -> green center, white corners).
	photo := image.NewNRGBA(image.Rect(0, 0, 52, 52))
	for y := 0; y < 52; y++ {
		for x := 0; x < 52; x++ {
			photo.SetNRGBA(x, y, color.NRGBA{R: 0x10, G: 0xc0, B: 0x30, A: 0xff})
		}
	}
	withPhoto := renderNotificationCard(notifRenderSpec{
		Title:      "An",
		Body:       "Xin chào",
		Avatar:     photo,
		AvatarKind: notifAvatarPhoto,
		Scale:      1.0,
	})
	ax, ay := m.cardX+8, m.cardY+14
	centerPx := withPhoto.NRGBAAt(ax+26, ay+26)
	if centerPx.G < 180 || centerPx.R > 30 {
		t.Fatalf("expected green photo pixel at avatar center, got %+v", centerPx)
	}
	// Top-left corner of 52x52 avatar bounding box must remain card white (circular clip!).
	cornerPx := withPhoto.NRGBAAt(ax+1, ay+1)
	if cornerPx.R < 245 || cornerPx.G < 245 || cornerPx.B < 245 {
		t.Fatalf("expected circular avatar clip (white corner), got %+v", cornerPx)
	}

	// 3. Built-in assets: avatar_zalo.png and avatar_stranger_notif.png both decode & render.
	for _, kind := range []notifAvatarKind{notifAvatarZaloLogo, notifAvatarStranger} {
		built := notifBuiltinAvatar(kind, 52)
		if built == nil || built.Bounds().Dx() != 52 || built.Bounds().Dy() != 52 {
			t.Fatalf("builtin avatar kind=%d missing or wrong size: %v", kind, built)
		}
		card := renderNotificationCard(notifRenderSpec{
			Title:      "Zalo",
			Body:       "Bạn có tin nhắn mới",
			AvatarKind: kind,
			Scale:      1.0,
		})
		// Ensure avatar center has non-white pixels (icon rendered).
		nonWhite := 0
		for y := ay + 8; y < ay+44; y++ {
			for x := ax + 8; x < ax+44; x++ {
				p := card.NRGBAAt(x, y)
				if p.R < 240 || p.G < 240 || p.B < 240 {
					nonWhite++
				}
			}
		}
		if nonWhite < 100 {
			t.Fatalf("builtin avatar kind=%d appeared blank (%d non-white pixels)", kind, nonWhite)
		}
	}
}

func TestNotifRenderUTF8TruncationAndCloseHover(t *testing.T) {
	notifFontMu.Lock()
	f := getNotifFontFace(true, 16)
	notifFontMu.Unlock()
	if f == nil {
		t.Fatal("failed to load notification font face")
	}
	longTitle := "Nguyễn Hoàng Minh Đức — Thông báo triển khai kế hoạch Quý IV tại TP. Hồ Chí Minh"
	trunc := truncateNotifString(f, longTitle, 140)
	if !utf8.ValidString(trunc) {
		t.Fatalf("truncated string is invalid UTF-8: %q", trunc)
	}
	if !strings.HasSuffix(trunc, "…") {
		t.Fatalf("expected ellipsis on truncated title, got %q", trunc)
	}
	if len(trunc) >= len(longTitle) {
		t.Fatalf("title was not truncated: %q", trunc)
	}

	baseSpec := notifRenderSpec{
		Title: longTitle,
		Body:  "Dòng 1\nDòng 2\tDòng 3 rất dài để kiểm tra cắt dòng hợp lệ UTF-8 tiếng Việt",
		Scale: 1.0,
	}
	normal := renderNotificationCard(baseSpec)
	hoveredSpec := baseSpec
	hoveredSpec.CloseHovered = true
	hovered := renderNotificationCard(hoveredSpec)

	m := computeNotifMetrics(1.0)
	diffsInClose := 0
	diffsOutsideClose := 0
	for y := 0; y < normal.Bounds().Dy(); y++ {
		for x := 0; x < normal.Bounds().Dx(); x++ {
			if normal.NRGBAAt(x, y) != hovered.NRGBAAt(x, y) {
				if image.Pt(x, y).In(m.closeVis) {
					diffsInClose++
				} else {
					diffsOutsideClose++
				}
			}
		}
	}
	if diffsInClose < 30 {
		t.Fatalf("expected visible close button hover tint, got %d diff pixels", diffsInClose)
	}
	if diffsOutsideClose != 0 {
		t.Fatalf("close hover mutated %d pixels outside close box", diffsOutsideClose)
	}
}

func TestNotifHoverToPauseTimerStateMachine(t *testing.T) {
	var tm notifPopupTimer
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	// Show starts 4.5s timer.
	start, delay := tm.Show(t0, false)
	if !start || delay != 4500*time.Millisecond {
		t.Fatalf("initial Show: start=%v delay=%v", start, delay)
	}

	// Hover after 2.0s pauses with 2.5s remaining.
	if !tm.HoverEnter(t0.Add(2 * time.Second)) {
		t.Fatal("expected HoverEnter to kill timer")
	}
	if tm.HoverEnter(t0.Add(2500 * time.Millisecond)) {
		t.Fatal("duplicate HoverEnter should be no-op")
	}
	// Leave after long hover resumes with preserved 2.5s.
	start, delay = tm.HoverLeave(t0.Add(10 * time.Second))
	if !start || delay != 2500*time.Millisecond {
		t.Fatalf("HoverLeave after 2.5s rem: start=%v delay=%v", start, delay)
	}

	// Hover with only 300ms remaining clamps resume to >= 1500ms!
	if !tm.HoverEnter(t0.Add(12200 * time.Millisecond)) {
		t.Fatal("expected second HoverEnter to kill timer")
	}
	start, delay = tm.HoverLeave(t0.Add(15 * time.Second))
	if !start || delay != 1500*time.Millisecond {
		t.Fatalf("HoverLeave must enforce >=1.5s minimum resume, got start=%v delay=%v", start, delay)
	}

	// Singleton replacement while hovering refreshes remaining to 4.5s without starting timer yet.
	_ = tm.HoverEnter(t0.Add(15200 * time.Millisecond))
	start, _ = tm.Show(t0.Add(15300*time.Millisecond), false)
	if start {
		t.Fatal("Show while hovering must keep timer paused")
	}
	start, delay = tm.HoverLeave(t0.Add(16 * time.Second))
	if !start || delay != 4500*time.Millisecond {
		t.Fatalf("HoverLeave after replacement Show: start=%v delay=%v", start, delay)
	}

	// Hide cancels everything cleanly.
	tm.Hide()
	if start, _ := tm.HoverLeave(t0.Add(17 * time.Second)); start {
		t.Fatal("HoverLeave after Hide must not start timer")
	}

	// NoAutoClose never schedules a dismiss timer.
	if start, _ := tm.Show(t0.Add(18*time.Second), true); start {
		t.Fatal("NoAutoClose must not schedule dismiss timer")
	}
	if tm.HoverEnter(t0.Add(19 * time.Second)) {
		t.Fatal("HoverEnter on NoAutoClose should not request KillTimer")
	}
}

func TestNotifTriggerSelectedChatAppLockStrangerAndZeroLeak(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{
			{ID: "10", Name: "Nhóm Đang Mở", Members: 5},                                           // slot 0 (selected)
			{ID: "20", Name: "Nhóm Dự Án", Members: 8},                                             // slot 1 (group)
			{ID: "u30", Name: "Người Lạ A", Direct: true, Friend: false, Incoming: 1, Received: 1}, // slot 2 (stranger)
			{ID: "u40", Name: "Bạn Thân", Direct: true, Friend: true, Incoming: 1, Received: 2},    // slot 3 (friend)
			{ID: "u50", Name: "Bí Mật Ẩn", Direct: true, Friend: true},                             // slot 4 (hidden)
			{ID: "60", Name: "Nhóm Tắt Tiếng", Members: 4, Muted: true},                            // slot 5 (muted)
		},
		[]string{"Nhóm Đang Mở", "Nhóm Dự Án", "Người Lạ A", "Bạn Thân", "Bí Mật Ẩn", "Nhóm Tắt Tiếng"},
	)
	defer cleanup()

	m := resetDesktopTestState(t)
	fastAppLockPBKDF2(t)
	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.Local)
	m.nowFn = func() time.Time { return now }

	winHost := &mockWindowHost{focused: false}
	driver := &mockNotifyDriver{}
	m.window = winHost
	m.init(nil, driver)

	var sounds int
	oldSound := alertSound
	alertSound = func() { sounds++ }
	defer func() { alertSound = oldSound }()

	n := &network{
		current: "10",
		mutes:   map[model.ID]int64{"60": now.Add(time.Hour).Unix()},
		hidden:  knownHiddenState(),
	}
	n.hidden.snapshot.Threads["u50"] = true
	n.alerts.incoming = make(chan model.ID, 32)
	online = n
	selected = 0

	// 1. Selected chat ("10") MUST fire bottom-right popup when main window is unfocused!
	n.alerts.queueIncoming("10", model.Message{
		MsgID: "m1", UIDFrom: "99", SenderName: "Minh", MsgType: model.MsgTypeText, Content: "Đang họp chưa?",
	}, false)
	n.alerts.tickAt(n, now)
	if !m.tick(now) || len(driver.shown) != 1 {
		t.Fatalf("unfocused selected chat did not fire popup: shown=%+v", driver.shown)
	}
	if driver.shown[0].Title != "Nhóm: Nhóm Đang Mở" || driver.shown[0].Body != "Minh: Đang họp chưa?" {
		t.Fatalf("unexpected group popup formatting: %+v", driver.shown[0])
	}
	if sounds != 1 {
		t.Fatalf("expected 1 sound for unfocused selected chat, got %d", sounds)
	}

	// 2. When main window IS focused & visible & unlocked, suppress popup (even for non-selected chat)!
	winHost.focused = true
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("10", model.Message{
		MsgID: "m2", UIDFrom: "99", SenderName: "Minh", MsgType: model.MsgTypeText, Content: "Focused selected",
	}, false)
	n.alerts.queueIncoming("20", model.Message{
		MsgID: "m3", UIDFrom: "88", SenderName: "Lan", MsgType: model.MsgTypeText, Content: "Focused background",
	}, false)
	n.alerts.tickAt(n, now)
	m.tick(now)
	if len(driver.shown) != 1 {
		t.Fatalf("focused & unlocked main window must suppress bottom-right popup, got %+v", driver.shown)
	}

	// 3. Minimized or hidden-to-tray fires popup for selected chat AND honors urgency + mention + label stripe!
	winHost.focused = false
	winHost.minimized = true
	people[1].tag = 0xd91b1b
	now = now.Add(6 * time.Second)
	n.alerts.queueIncomingWithSelf("20", model.Message{
		MsgID: "m4", UIDFrom: "88", SenderName: "Lan", MsgType: model.MsgTypeText,
		Content:  "@Bạn kiểm tra gấp",
		Mentions: []model.Mention{{UID: "777", Type: 0}},
		Raw:      []byte(`{"textProperties":"{\"urgency\":2}"}`),
	}, false, "777")
	n.alerts.tickAt(n, now)
	m.tick(now)
	if len(driver.shown) != 2 {
		t.Fatalf("expected minimized group popup, got %+v", driver.shown)
	}
	got := driver.shown[1]
	if got.Title != "Nhóm: Nhóm Dự Án" || got.TitlePrefix != "Khẩn cấp - " || got.Body != "Lan nhắc đến bạn: @Bạn kiểm tra gấp" || got.LabelColor != 0xd91b1b {
		t.Fatalf("unexpected urgent mention group popup: %+v", got)
	}

	// 4. Stranger (direct, !Friend, unresponded) masks to "NGƯỜI LẠ" / "Đã gửi tin nhắn cho bạn" + stranger avatar!
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u30", model.Message{
		MsgID: "m5", UIDFrom: "30", SenderName: "Người Lạ A", MsgType: model.MsgTypeText, Content: "Link lạ nhạy cảm",
	}, true)
	n.alerts.tickAt(n, now)
	m.tick(now)
	if len(driver.shown) != 3 {
		t.Fatalf("expected stranger popup, got %+v", driver.shown)
	}
	stranger := driver.shown[2]
	if stranger.Title != "NGƯỜI LẠ" || stranger.Body != "Đã gửi tin nhắn cho bạn" || stranger.AvatarKind != notifAvatarStranger || !stranger.PrivacyMasked {
		t.Fatalf("stranger masking failed: %+v", stranger)
	}
	if strings.Contains(stranger.Title+stranger.Body, "Link lạ") || strings.Contains(stranger.Title+stranger.Body, "Người Lạ A") {
		t.Fatalf("stranger leaked name/body: %+v", stranger)
	}

	// 5. Hidden chat ("u50"), Muted chat ("60"), Snoozed, and Silent = 0 leak!
	beforeCount := len(driver.shown)
	beforeSounds := sounds
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u50", model.Message{MsgID: "m6", UIDFrom: "50", MsgType: model.MsgTypeText, Content: "SECRET HIDDEN"}, true)
	n.alerts.queueIncoming("60", model.Message{MsgID: "m7", UIDFrom: "61", MsgType: model.MsgTypeText, Content: "MUTED MSG"}, false)
	n.alerts.tickAt(n, now)
	m.tick(now)
	if len(driver.shown) != beforeCount || sounds != beforeSounds {
		t.Fatalf("hidden/muted chat leaked popup or sound: shown=%d->%d sounds=%d->%d", beforeCount, len(driver.shown), beforeSounds, sounds)
	}

	personal().Alerts.Silent = true
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u40", model.Message{MsgID: "m8", UIDFrom: "40", MsgType: model.MsgTypeText, Content: "SILENT"}, true)
	n.alerts.tickAt(n, now)
	m.tick(now)
	personal().Alerts.Silent = false
	if len(driver.shown) != beforeCount || sounds != beforeSounds {
		t.Fatalf("Silent mode leaked popup or sound")
	}

	personal().Alerts.Until = now.Add(time.Hour).Unix()
	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u40", model.Message{MsgID: "m9", UIDFrom: "40", MsgType: model.MsgTypeText, Content: "SNOOZED"}, true)
	n.alerts.tickAt(n, now)
	m.tick(now)
	personal().Alerts.Until = 0
	if len(driver.shown) != beforeCount || sounds != beforeSounds {
		t.Fatalf("Snoozed mode leaked popup or sound")
	}

	// 6. App Lock engaged: STILL fires masked popup ("Zalo" / "Bạn có tin nhắn mới" / avatar_zalo.png) + sound,
	// even if window was focused, and defers thread jump until unlocked!
	winHost.focused = true
	winHost.minimized = false
	salt := make([]byte, 16)
	screenLock.prefs = screenLockPrefs{Salt: salt, Verifier: pinVerifier([]byte("123456"), salt)}
	screenLock.start("unlock")
	selected = 0

	now = now.Add(6 * time.Second)
	n.alerts.queueIncoming("u40", model.Message{
		MsgID: "m10", UIDFrom: "40", SenderName: "Bạn Thân", MsgType: model.MsgTypeText, Content: "OTP 999888",
	}, true)
	n.alerts.tickAt(n, now)
	if !m.tick(now) || len(driver.shown) != beforeCount+1 {
		t.Fatalf("App Lock failed to emit masked popup: shown=%d want=%d", len(driver.shown), beforeCount+1)
	}
	lockedPop := driver.shown[len(driver.shown)-1]
	if lockedPop.Title != "Zalo" || lockedPop.Body != "Bạn có tin nhắn mới" || lockedPop.Tag != "zalo-locked" || lockedPop.AvatarKind != notifAvatarZaloLogo || !lockedPop.PrivacyMasked {
		t.Fatalf("App Lock popup did not mask properly: %+v", lockedPop)
	}
	if strings.Contains(lockedPop.Title+lockedPop.Body+lockedPop.Tag, "OTP") || strings.Contains(lockedPop.Title+lockedPop.Body+lockedPop.Tag, "Bạn Thân") {
		t.Fatalf("App Lock leaked sensitive content: %+v", lockedPop)
	}
	if sounds != beforeSounds+1 {
		t.Fatalf("App Lock should still play chime when !NoSound & activeCall==nil, got sounds=%d want=%d", sounds, beforeSounds+1)
	}

	// Clicking locked popup keeps lock active & defers jump to "u40" (slot 3) until PIN unlock!
	m.queueNotificationClick(lockedPop.ID)
	m.tick(now)
	if !screenLock.open() || selected != 0 {
		t.Fatalf("locked popup click jumped before unlock: open=%v selected=%d", screenLock.open(), selected)
	}
	screenLock.digits = []byte("123456")
	screenLock.submit()
	if screenLock.open() || selected != 3 || groups.rows[selected].ID != "u40" {
		t.Fatalf("unlock did not jump to deferred thread u40 (slot 3): open=%v selected=%d", screenLock.open(), selected)
	}
}

func TestNotifCPUAvatarLRUAndAssetsAndDirtyBadgeGate(t *testing.T) {
	requireLocalAsset(t, "sounds/noti.mp3")
	// 1. 16-entry 52x52 CPU avatar LRU in profiles.go.
	cache := &avatarCache{}
	for i := 0; i < 18; i++ {
		src := image.NewNRGBA(image.Rect(0, 0, 48, 48))
		src.SetNRGBA(24, 24, color.NRGBA{R: uint8(i + 1), G: 100, B: 200, A: 255})
		url := "https://avatar.zadn.vn/u" + string(rune('a'+i)) + ".jpg"
		cache.storeCPUAvatar(url, src)
		// Touch first entry right before overflow so it stays hot and u_b gets evicted instead.
		if i == 15 {
			if hit := cache.getCPUAvatar("https://avatar.zadn.vn/ua.jpg"); hit == nil {
				t.Fatal("expected ua.jpg to be cached before overflow")
			}
		}
	}
	if len(cache.cpuAvatars) != avatarNotifCPULimit {
		t.Fatalf("CPU avatar LRU exceeded limit %d: got %d", avatarNotifCPULimit, len(cache.cpuAvatars))
	}
	hot := cache.getCPUAvatar("https://avatar.zadn.vn/ua.jpg")
	if hot == nil || hot.Bounds().Dx() != 52 || hot.Bounds().Dy() != 52 {
		t.Fatalf("LRU hot entry missing or wrong size: %v", hot)
	}
	if cache.getCPUAvatar("https://avatar.zadn.vn/ub.jpg") != nil {
		t.Fatal("expected oldest untouched entry ub.jpg to be evicted")
	}
	cache.invalidate("https://avatar.zadn.vn/ua.jpg")
	if cache.getCPUAvatar("https://avatar.zadn.vn/ua.jpg") != nil {
		t.Fatal("invalidate did not remove CPU avatar entry")
	}

	// 2. Embedded assets/sounds/noti.mp3 is the authentic Real Zalo PC notification chime (20,094 B)
	// and lazily decodes into 44.1 kHz stereo 16-bit PCM + valid RIFF/WAVE bytes with audible energy.
	rawMP3, err := files.ReadFile(soundPathNoti)
	if err != nil {
		t.Fatalf("missing embedded %s: %v", soundPathNoti, err)
	}
	if len(rawMP3) != 20094 {
		t.Fatalf("unexpected %s size: got %d bytes want 20094", soundPathNoti, len(rawMP3))
	}
	snd, err := loadNotiSound()
	if err != nil || snd == nil || snd.rate != 44100 || snd.channels != 2 || len(snd.pcm) < 100000 {
		t.Fatalf("invalid decoded noti.mp3: err=%v snd=%+v", err, snd)
	}
	pcm, rate, ch, ok := parseWAVPCMChannels(snd.wav)
	if !ok || rate != 44100 || ch != 2 || len(pcm) != len(snd.pcm) {
		t.Fatalf("invalid noti.mp3 WAV wrapper: ok=%v rate=%d ch=%d pcmBytes=%d", ok, rate, ch, len(pcm))
	}
	if peak := peakPCM(pcm); peak < 20 {
		t.Fatalf("noti.mp3 appears silent: peak=%d", peak)
	}

	// 3. Dirty-version gate in desktopOS.syncUnreadBadge allocates 0 bytes on idle wakes!
	testSocialState(t)
	m := resetDesktopTestState(t)
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.Local)
	winHost := &mockWindowHost{focused: true}
	tray := &mockTrayBackend{}
	m.window = winHost
	m.init(tray, nil)

	s := inbox.NewPrivate()
	defer s.Close()
	for i := 0; i < 40; i++ {
		s.Describe(model.ID("g"+string(rune('A'+i%26))+string(rune('0'+i/26))), "Nhóm", 3)
	}
	installGroups(s, 40)
	online = &network{hidden: knownHiddenState()}

	// Prime once.
	m.syncUnreadBadge(now)
	allocs := testing.AllocsPerRun(20, func() {
		if m.syncUnreadBadge(now) {
			t.Fatal("idle syncUnreadBadge unexpectedly reported change")
		}
	})
	if math.Round(allocs) != 0 {
		t.Fatalf("expected 0 allocs/op on idle syncUnreadBadge, got %.2f", allocs)
	}

	// Timed-mute expiry on >32-row account updates muteDue/len(mutes) without bumping groups.rev ->
	// dirty gate MUST detect it and update badge immediately!
	groups.rows[0].Unread = 4
	online.mutes = map[model.ID]int64{groups.rows[0].ID: now.Add(time.Minute).Unix()}
	online.muteDue = now.Add(time.Minute).Unix()
	m.syncUnreadBadge(now)
	if m.lastUnread != 0 {
		t.Fatalf("expected 0 visible unread while chat muted, got %d", m.lastUnread)
	}
	delete(online.mutes, groups.rows[0].ID)
	online.muteDue = 0
	if !m.syncUnreadBadge(now.Add(2*time.Minute)) || m.lastUnread != 4 {
		t.Fatalf("dirty gate missed timed-mute expiry on >32 rows: lastUnread=%d", m.lastUnread)
	}

	// mainWindowFocused() respects mockWindowHost even if SDL globals windowHidden/windowMinimized are true,
	// and bypasses GetWindowFlags FFI when sdlWindowLive is true.
	oldHidden, oldMin, oldFoc, oldLive, oldWin, oldFlags := windowHidden, windowMinimized, windowFocused, sdlWindowLive, win, api.GetWindowFlags
	defer func() {
		windowHidden, windowMinimized, windowFocused, sdlWindowLive, win, api.GetWindowFlags = oldHidden, oldMin, oldFoc, oldLive, oldWin, oldFlags
	}()
	windowHidden, windowMinimized = true, true
	winHost.focused, winHost.minimized = true, false
	if !mainWindowFocused() {
		t.Fatal("mainWindowFocused() must dispatch to non-SDL mockWindowHost before SDL globals")
	}
	ffiCalled := false
	m.window = sdlWindowHost{}
	sdlWindowLive = true
	win = 1
	windowHidden, windowMinimized, windowFocused = false, false, true
	api.GetWindowFlags = func(uintptr) uint32 { ffiCalled = true; return 0 }
	if !mainWindowFocused() || ffiCalled {
		t.Fatalf("sdlWindowLive must read Go bools without FFI: focused=%v ffiCalled=%v", mainWindowFocused(), ffiCalled)
	}

	// Notification font face uses fixed-scale sfntFace (no 2.3x-3.2x x/image over-kerning).
	notifFontMu.Lock()
	nf := getNotifFontFace(true, 16)
	notifFontMu.Unlock()
	if _, ok := nf.(*sfntFace); !ok {
		t.Fatalf("expected getNotifFontFace to return *sfntFace, got %T", nf)
	}
}

func TestNotifMentionAllRespondedStrangerHideNameNoPowerShellAndConcurrency(t *testing.T) {
	cleanup := setupMuteAlertFixture(t,
		[]inbox.Row{
			{ID: "10", Name: "Nhóm Kỹ Thuật", Members: 10},
			{ID: "u30", Name: "Khách Đã Trả Lời", Direct: true, Friend: false, Incoming: 1, Received: 2},
		},
		[]string{"Nhóm Kỹ Thuật", "Khách Đã Trả Lời"},
	)
	defer cleanup()

	m := resetDesktopTestState(t)
	now := time.Date(2026, 12, 18, 16, 0, 0, 0, time.Local)
	m.nowFn = func() time.Time { return now }
	winHost := &mockWindowHost{focused: false}
	driver := &mockNotifyDriver{}
	m.window = winHost
	m.init(nil, driver)
	online = &network{hidden: knownHiddenState()}

	// 1. MentionAll formatting + Important urgency prefix.
	n1, ok := m.buildNotificationFromAlert(incomingAlert{
		ThreadID:   "10",
		MsgID:      "m-all",
		SenderUID:  "55",
		SenderName: "Hùng",
		Preview:    "Mọi người review PR trước 5h nhé",
		Urgency:    int(model.UrgencyImportant),
		MentionAll: true,
	}, 1, now)
	if !ok || n1.Title != "Nhóm: Nhóm Kỹ Thuật" || n1.TitlePrefix != "Quan trọng - " || n1.Body != "Hùng nhắc cả nhóm: Mọi người review PR trước 5h nhé" {
		t.Fatalf("unexpected MentionAll group notification: %+v", n1)
	}

	// 2. Responded non-friend DM (Received > Incoming) uses normal 1-1 format, NOT stranger mask.
	n2, ok := m.buildNotificationFromAlert(incomingAlert{
		ThreadID: "u30",
		MsgID:    "m-dm",
		Preview:  "Cảm ơn bạn nhiều!",
		Direct:   true,
	}, 1, now)
	if !ok || n2.Title != "Khách Đã Trả Lời" || n2.Body != "Cảm ơn bạn nhiều!" || n2.PrivacyMasked || n2.AvatarKind == notifAvatarStranger {
		t.Fatalf("responded DM should not be stranger-masked: %+v", n2)
	}

	// 3. HideName masks title/body/avatar to Zalo logo.
	personal().Alerts.HideName = true
	n3, ok := m.buildNotificationFromAlert(incomingAlert{
		ThreadID: "u30",
		MsgID:    "m-priv",
		Preview:  "Nội dung bí mật",
		Urgency:  int(model.UrgencyUrgent),
		Direct:   true,
	}, 2, now)
	personal().Alerts.HideName = false
	if !ok || n3.Title != "Zalo" || n3.Body != "2 tin nhắn mới" || n3.TitlePrefix != "" || n3.AvatarKind != notifAvatarZaloLogo || !n3.PrivacyMasked {
		t.Fatalf("HideName masking failed: %+v", n3)
	}

	// 4. Retired in-app top-right banner draw/click are no-ops.
	a := desktopAlerts{current: "10", slot: 0, count: 1, until: now.Add(time.Minute)}
	a.draw()
	if a.click(W-100, titleH+30) {
		t.Fatal("retired top-right in-app banner must not capture clicks")
	}

	// 5. Production Windows execNotifyDriver without mock runCmd must refuse PowerShell.
	if _, err := (execNotifyDriver{goos: "windows"}).Show(context.Background(), osNotification{ID: "x", Title: "T", Body: "B"}); err == nil {
		t.Fatal("execNotifyDriver{goos: windows} with nil runCmd must never invoke PowerShell")
	}

	// 6. Concurrent CPU card rendering + CPU avatar LRU access is thread-safe.
	cache := &avatarCache{}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				src := image.NewNRGBA(image.Rect(0, 0, 52, 52))
				src.SetNRGBA(26, 26, color.NRGBA{R: uint8(worker*40 + i), G: 120, B: 220, A: 255})
				u := "https://avatar.zadn.vn/concurrent-" + string(rune('a'+(worker*4+i)%16)) + ".jpg"
				cache.storeCPUAvatar(u, src)
				ava := cache.getCPUAvatar(u)
				im := renderNotificationCard(notifRenderSpec{
					Title:       "Người Dùng Tiếng Việt",
					TitlePrefix: "Quan trọng - ",
					Body:        "Tin nhắn kiểm tra đồng thời #" + string(rune('0'+i%10)),
					LabelColor:  0x0068ff,
					Avatar:      ava,
					AvatarKind:  notifAvatarPhoto,
					Dark:        i%2 == 1,
					Scale:       1.0 + 0.25*float64(worker%3),
				})
				if im == nil || im.Bounds().Dx() < notifCanvasW {
					t.Errorf("concurrent render returned invalid image: %v", im)
				}
			}
		}(g)
	}
	wg.Wait()
}
