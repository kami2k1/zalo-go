package desktop

import (
	"context"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"zalo-go/internal/inbox"
)

type avatarRefreshTestDriver struct {
	mockNotifyDriver
	updates []string
	avatar  *image.NRGBA
}

func (d *avatarRefreshTestDriver) UpdateAvatar(_ context.Context, id string, im *image.NRGBA) bool {
	d.updates = append(d.updates, id)
	d.avatar = im
	return true
}

func notificationAvatarFixture(t *testing.T) (*avatarCache, string) {
	t.Helper()
	const link = "https://avatar.zadn.vn/notification-fixture.jpg"
	t.Cleanup(setupMuteAlertFixture(t, []inbox.Row{{ID: "u101", Direct: true, Friend: true, Avatar: link}}, []string{"Bạn thử"}))
	online = nil
	oldPhotos, oldTextures := photos, textures
	t.Cleanup(func() { photos, textures = oldPhotos, oldTextures })
	photos = &avatarCache{want: make(chan avatarRequest, 4)}
	textures = map[key]*tex{}
	return photos, link
}

func testNotificationPhoto() *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, 52, 52))
	for y := range 52 {
		for x := range 52 {
			im.SetNRGBA(x, y, color.NRGBA{R: 22, G: 180, B: 52, A: 255})
		}
	}
	return im
}

func TestNotificationLinuxImageHintsCarryPixelsAndMaskPrivatePhoto(t *testing.T) {
	photo := osNotification{Avatar: testNotificationPhoto(), AvatarKind: notifAvatarPhoto}
	hints := notificationLinuxImageHints(photo)
	if !strings.HasPrefix(hints, "{'image-data': <(52, 52, 208, true, 8, 4, @ay [0x16, 0xb4, 0x34, 0xff") || !strings.HasSuffix(hints, "])>}") {
		t.Fatalf("invalid RGBA GVariant header or pixels: %q", hints[:min(120, len(hints))])
	}
	if strings.Count(hints, "0x") != 52*52*4 || len(hints) > 65536 {
		t.Fatalf("notification payload must have 52x52 bounded RGBA data, bytes=%d size=%d", strings.Count(hints, "0x"), len(hints))
	}
	logo := notificationLinuxImageHints(osNotification{})
	if logo == "{}" || logo == hints {
		t.Fatal("notification without avatar did not carry the embedded logo")
	}
	photo.PrivacyMasked = true
	if notificationLinuxImageHints(photo) != logo {
		t.Fatal("private notification carried account avatar instead of logo")
	}
	stranger := notificationLinuxImageHints(osNotification{AvatarKind: notifAvatarStranger, PrivacyMasked: true})
	if stranger == "{}" || stranger == logo || stranger == hints {
		t.Fatal("stranger notification must keep its generic stranger icon")
	}
}

func TestNotificationAvatarColdCacheAndLogoFallback(t *testing.T) {
	cache, link := notificationAvatarFixture(t)
	im, kind := notifAvatarForThread("u101")
	if im != nil || kind != notifAvatarZaloLogo || len(cache.want) != 1 {
		t.Fatalf("cold popup must use logo and request offscreen avatar: image=%v kind=%v requests=%d", im != nil, kind, len(cache.want))
	}
	notifAvatarForThread("u101")
	if len(cache.want) != 1 {
		t.Fatal("duplicate popup queued a duplicate avatar fetch")
	}
	if logo := notifBuiltinAvatar(kind, 52); logo == nil {
		t.Fatal("fallback Zalo logo did not decode")
	}
	cache.storeCPUAvatar(link, testNotificationPhoto())
	im, kind = notifAvatarForThread("u101")
	if im == nil || kind != notifAvatarPhoto || im.NRGBAAt(26, 26).G != 180 {
		t.Fatal("downloaded avatar did not reach notification image payload")
	}

	// CPU eviction must reuse texture source pixels without network traffic.
	cache.clearCPUAvatars()
	cache.pending = nil
	<-cache.want
	textures[cache.key(link)] = &tex{srcNRGBA: testNotificationPhoto()}
	if im, kind = notifAvatarForThread("u101"); im == nil || kind != notifAvatarPhoto || len(cache.want) != 0 {
		t.Fatal("decoded texture pixels were not reused for the popup avatar")
	}

	// A newly hydrated direct-chat URL can precede the row snapshot.
	delete(textures, cache.key(link))
	cache.clearCPUAvatars()
	groups.rows[0].Avatar = ""
	groups.senderPhotos = map[string]string{"101": link}
	notifAvatarForThread("u101")
	if len(cache.want) != 1 {
		t.Fatal("direct-chat sender photo was not requested before row hydration")
	}
}

func TestNotificationAvatarRefreshIsBoundedAndPrivate(t *testing.T) {
	for _, mode := range []string{"ready", "expired", "account-changed", "hide-name", "dismissed", "superseded"} {
		t.Run(mode, func(t *testing.T) {
			cache, link := notificationAvatarFixture(t)
			m := newDesktopManager()
			driver := &avatarRefreshTestDriver{}
			m.notifier = driver
			now := time.Unix(1_800_000_000, 0)
			n, ok := m.buildNotification("u101", 1, now)
			if !ok || n.AvatarKind != notifAvatarZaloLogo {
				t.Fatal("expected initial logo popup")
			}
			id, ok := m.dispatchNotification(n, "u101", "message-1", now)
			if !ok || m.pendingNotifAvatar == nil {
				t.Fatal("initial popup was not tracked for image refresh")
			}
			cache.storeCPUAvatar(link, testNotificationPhoto())
			switch mode {
			case "expired":
				now = now.Add(notifAutoDismissDuration)
			case "account-changed":
				photos = &avatarCache{}
			case "hide-name":
				groups.personal.Alerts.HideName = true
			case "dismissed":
				delete(m.activeNotifs, id)
			case "superseded":
				_, _ = m.dispatchNotification(osNotification{Title: "Zalo", PrivacyMasked: true}, "u101", "message-2", now)
			}
			updated := m.refreshNotificationAvatar(now)
			if updated != (mode == "ready") || len(driver.updates) != boolInt(mode == "ready") {
				t.Fatalf("unexpected avatar refresh for %s: updated=%v calls=%d", mode, updated, len(driver.updates))
			}
			if m.pendingNotifAvatar != nil {
				t.Fatal("finished or invalid avatar refresh was retained")
			}
			if mode == "ready" && (driver.updates[0] != "ext-"+id || driver.avatar == nil || len(driver.shown) != 1) {
				t.Fatal("refresh must target original external ID without showing a second popup")
			}
		})
	}
}
