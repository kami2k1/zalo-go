//go:build windows

package desktop

import (
	"testing"
	"time"
)

func TestWinPopupAvatarDoesNotReopenOrResetTimer(t *testing.T) {
	h := &winShellHost{activeID: "current", activeSpec: notifRenderSpec{Title: "Tin mới", AvatarKind: notifAvatarZaloLogo}}
	now := time.Unix(1_800_000_000, 0)
	h.timer.Show(now, notifAutoDismissDuration)
	due := h.timer.dismissAt
	photo := testNotificationPhoto()
	if h.applyPopupAvatar(&winPopupAvatarPayload{id: "old", im: photo}) {
		t.Fatal("stale image replaced the current popup avatar")
	}
	if !h.applyPopupAvatar(&winPopupAvatarPayload{id: "current", im: photo}) || h.activeSpec.Avatar != photo || h.activeSpec.AvatarKind != notifAvatarPhoto {
		t.Fatal("current popup did not receive loaded image")
	}
	if h.timer.dismissAt != due || !h.timer.visible || h.activeSpec.Title != "Tin mới" {
		t.Fatal("image refresh changed notification lifetime or content")
	}
	h.timer.Hide()
	if h.applyPopupAvatar(&winPopupAvatarPayload{id: "current", im: photo}) {
		t.Fatal("loaded image reopened an already dismissed popup")
	}
}

func TestWinPopupCloseOldIDPreservesQueuedReplacement(t *testing.T) {
	h := &winShellHost{popupSeq: 7, pendingPopup: &winPopupPayload{seq: 7, id: "new"}}
	d := &winPopupNotifyDriver{host: h}
	if err := d.Close(t.Context(), "previous"); err != nil {
		t.Fatal(err)
	}
	if h.pendingPopup == nil || h.hideSeq >= 7 {
		t.Fatal("delayed close for old notification dismissed its replacement")
	}
	if err := d.Close(t.Context(), "new"); err != nil {
		t.Fatal(err)
	}
	if h.pendingPopup != nil || h.hideSeq < 7 {
		t.Fatal("targeted close did not retire the new notification")
	}
}

func TestWinPopupHideDoesNotOvertakeNextPayload(t *testing.T) {
	h := &winShellHost{dispatchedID: "first", popupSeq: 3, activeSeq: 3}
	d := &winPopupNotifyDriver{host: h}
	if err := d.Close(t.Context(), "first"); err != nil || !h.shouldHidePopup() {
		t.Fatal("visible popup not dismissed")
	}
	h.activeSeq = h.hideSeq + 1
	if h.shouldHidePopup() {
		t.Fatal("stale window message covered a newer notification")
	}
}
