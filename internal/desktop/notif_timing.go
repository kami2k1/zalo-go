package desktop

import (
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// Read online only on the SDL thread. Platform callbacks receive a value
// snapshot so a profile switch cannot change an existing popup's timer.
func currentPopupSettings() zalo.NotificationTiming {
	if online != nil && online.c != nil {
		return online.c.NotificationTiming()
	}
	return (*zalo.Client)(nil).NotificationTiming()
}

func currentPopupDuration() time.Duration {
	cfg := currentPopupSettings()
	if !cfg.UseOSVersion || !supportsVersionedNotifications() {
		return notifAutoDismissDuration
	}
	// A zero timeout means next turn, whereas zero on D-Bus means sticky.
	return time.Duration(max(1, cfg.CloseAfterMS)) * time.Millisecond
}

func currentPopupSoundInterval() time.Duration {
	cfg := currentPopupSettings()
	if !cfg.UseOSVersion {
		return 0
	}
	return time.Duration(cfg.MinSoundIntervalMS) * time.Millisecond
}

func (n osNotification) lifetime() time.Duration {
	if n.NoAutoClose {
		return 0
	}
	if n.dismissAfter <= 0 {
		return notifAutoDismissDuration
	}
	return n.dismissAfter
}

func (m *desktopManager) expireNotificationsLocked(now time.Time) {
	if m.nextNotifExpiry.IsZero() || now.Before(m.nextNotifExpiry) {
		return
	}
	m.nextNotifExpiry = time.Time{}
	for id, rec := range m.activeNotifs {
		if rec.expiresAt.IsZero() {
			continue
		}
		if now.Before(rec.expiresAt) {
			if m.nextNotifExpiry.IsZero() || rec.expiresAt.Before(m.nextNotifExpiry) {
				m.nextNotifExpiry = rec.expiresAt
			}
			continue
		}
		delete(m.activeNotifs, id)
		if rec.tag != "" && m.tagToNotif[rec.tag] == id {
			delete(m.tagToNotif, rec.tag)
		}
		if p := m.pendingNotifAvatar; p != nil && p.id == id {
			m.pendingNotifAvatar = nil
		}
	}
}
