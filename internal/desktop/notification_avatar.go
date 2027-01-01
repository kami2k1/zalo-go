package desktop

import (
	"context"
	"image"
	"strings"
	"time"

	"github.com/kami2k1/zalo-api/model"
)

// Optional driver operation updates pixels in a still-visible popup. It must
// neither reopen a dismissed notification nor restart its dismissal timer.
type avatarNotifyDriver interface {
	UpdateAvatar(context.Context, string, *image.NRGBA) bool
}

// Desktop Notifications 1.2 image-data has type (iiibiiay). Explicit byte
// typing keeps gdbus from inferring an array of int32. Pixels remain in memory.
// https://specifications.freedesktop.org/notification-spec/latest/hints.html
func notificationLinuxImageHints(n osNotification) string {
	var im *image.NRGBA
	kind := n.AvatarKind
	if n.PrivacyMasked {
		if kind != notifAvatarStranger {
			kind = notifAvatarZaloLogo
		}
	} else if kind == notifAvatarPhoto {
		im = scaleNRGBASquare(n.Avatar, notifAvatarSz)
	}
	if im == nil {
		if kind != notifAvatarStranger {
			kind = notifAvatarZaloLogo
		}
		im = notifBuiltinAvatar(kind, notifAvatarSz)
	}
	if im == nil {
		return "{}"
	}
	var hint strings.Builder
	hint.Grow(notifAvatarSz*notifAvatarSz*24 + 100)
	hint.WriteString("{'image-data': <(52, 52, 208, true, 8, 4, @ay [")
	const hex = "0123456789abcdef"
	first := true
	for y := range notifAvatarSz {
		for _, v := range im.Pix[y*im.Stride : y*im.Stride+notifAvatarSz*4] {
			if !first {
				hint.WriteString(", ")
			}
			first = false
			hint.WriteString("0x")
			hint.WriteByte(hex[v>>4])
			hint.WriteByte(hex[v&15])
		}
	}
	hint.WriteString("])>}")
	return hint.String()
}

type notificationAvatarRefresh struct {
	id, externalID string
	threadID       model.ID
	cache          *avatarCache
	until          time.Time
}

// Called on the SDL thread, like the avatar queue and notification builders.
// Only the newest popup may wait for an avatar, keeping state bounded.
func (m *desktopManager) refreshNotificationAvatar(now time.Time) bool {
	m.mu.Lock()
	p := m.pendingNotifAvatar
	active := false
	if p != nil {
		_, active = m.activeNotifs[p.id]
	}
	driver, supported := m.notifier.(avatarNotifyDriver)
	m.mu.Unlock()
	if p == nil {
		return false
	}
	clearPending := func() {
		m.mu.Lock()
		if m.pendingNotifAvatar == p {
			m.pendingNotifAvatar = nil
		}
		m.mu.Unlock()
	}
	opt, allowed := m.canEmitNotification(p.threadID, now)
	if !active || !supported || !now.Before(p.until) || photos != p.cache || screenLock.open() || !allowed || opt.HideName {
		clearPending()
		return false
	}
	im, kind := notifAvatarForThread(p.threadID)
	if kind != notifAvatarPhoto || im == nil {
		return false
	}
	clearPending()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return driver.UpdateAvatar(ctx, p.externalID, im)
}
