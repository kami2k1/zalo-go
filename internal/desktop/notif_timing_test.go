package desktop

import (
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

func TestNotificationCustomLifetimeAndLateAvatar(t *testing.T) {
	notificationAvatarFixture(t)
	m := newDesktopManager()
	m.notifier = &avatarRefreshTestDriver{}
	now := time.Unix(1_800_000_000, 0)
	if _, ok := m.dispatchNotification(osNotification{Tag: "test"}, "u101", "m1", now); !ok {
		t.Fatal("missing popup")
	}
	if p := m.pendingNotifAvatar; p == nil || p.until.Sub(now) != 10*time.Second {
		t.Fatal("the custom desktop notification must stay available for 10 seconds")
	}
}

func TestNotificationUsesAccountTimingAndExpiresInteraction(t *testing.T) {
	notificationAvatarFixture(t)
	m := newDesktopManager()
	m.notifier = &avatarRefreshTestDriver{}
	now := time.Unix(1_800_000_000, 0)
	m.nowFn = func() time.Time { return now }
	online = &network{c: testChatDisplayClient(t, zalo.ChatDisplayConfig{
		NotificationTiming: zalo.NotificationTiming{Configured: true, UseOSVersion: true, CloseAfterMS: 7250},
	}, nil)}
	id, ok := m.dispatchNotification(osNotification{Tag: "test"}, "u101", "m1", now)
	if !ok {
		t.Fatal("missing popup")
	}
	if p := m.pendingNotifAvatar; p == nil || p.until.Sub(now) != 7250*time.Millisecond {
		t.Error("native timing was not applied to late avatar")
	}
	now = now.Add(7250 * time.Millisecond)
	m.dispatchNotification(osNotification{Tag: "different"}, "u102", "m2", now)
	if _, stillActive := m.activeNotifs[id]; stillActive || m.tagToNotif["test"] != "" {
		t.Error("expired popup still retains a click target after the next dispatch")
	}
}

func TestNotificationSoundMatchesRendererMode(t *testing.T) {
	oldOnline, oldSound, oldCall := online, alertSound, activeCall
	defer func() { online, alertSound, activeCall = oldOnline, oldSound, oldCall }()
	var heard int
	activeCall = nil
	alertSound = func() { heard++ }
	now := time.Unix(1_800_000_000, 0)
	a := desktopAlerts{}
	online = nil
	for _, d := range []int{0, 499, 500, 1000} {
		a.playSoundIfReady("u1", now.Add(time.Duration(d)*time.Millisecond))
	}
	if heard != 3 {
		t.Errorf("custom sound uses only the shared 500ms throttle, got %d", heard)
	}
	for _, limit := range []int{0, 750, 6600} {
		a = desktopAlerts{}
		heard = 0
		online = &network{c: testChatDisplayClient(t, zalo.ChatDisplayConfig{
			NotificationTiming: zalo.NotificationTiming{Configured: true, UseOSVersion: true, MinSoundIntervalMS: limit},
		}, nil)}
		a.playSoundIfReady("u1", now)
		a.playSoundIfReady("u1", now.Add(time.Duration(max(500, limit)-1)*time.Millisecond))
		a.playSoundIfReady("u1", now.Add(time.Duration(max(500, limit))*time.Millisecond))
		if heard != 2 {
			t.Errorf("configured per-thread interval %dms got %d sounds", limit, heard)
		}
	}
}

func TestNotificationClearCancelsAvatarAndDeadline(t *testing.T) {
	notificationAvatarFixture(t)
	for _, shutdown := range []bool{false, true} {
		m := newDesktopManager()
		m.notifier = &avatarRefreshTestDriver{}
		if _, ok := m.dispatchNotification(osNotification{Tag: "first"}, "u101", "m1", time.Unix(1_800_000_000, 0)); !ok || m.pendingNotifAvatar == nil || m.nextNotifExpiry.IsZero() {
			t.Fatal("missing avatar/deadline fixture")
		}
		if shutdown {
			m.shutdown()
		} else {
			m.clearActiveNotifications()
		}
		if m.pendingNotifAvatar != nil || !m.nextNotifExpiry.IsZero() || len(m.activeNotifs) > 0 || len(m.tagToNotif) > 0 {
			t.Errorf("shutdown=%v left a pending avatar, action or deadline", shutdown)
		}
	}
}

func TestNotificationEarlyWakeRoundsUpRemainingDuration(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	var state notifPopupTimer
	state.Show(now, 4500*time.Millisecond)
	for delay, want := range map[time.Duration]int64{0: 4500, 3700 * time.Millisecond: 800, 4499*time.Millisecond + 950*time.Microsecond: 1, 4500 * time.Millisecond: 0} {
		if got := state.remainingMS(now.Add(delay)); got != want {
			t.Errorf("after %s got %d ms, want %d", delay, got, want)
		}
	}
	state.Show(now, 0)
	if state.remainingMS(now) != 0 || state.expired(now.Add(time.Hour)) {
		t.Fatal("sticky notification scheduled a timer")
	}
}
