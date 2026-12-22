//go:build windows

package main

import (
	"testing"
	"time"
)

func TestWinPopupAvatarDoesNotReopenOrResetTimer(t *testing.T) {
	h := &winShellHost{activeID: "current", activeSpec: notifRenderSpec{Title: "Tin mới", AvatarKind: notifAvatarZaloLogo}}
	now := time.Unix(1_800_000_000, 0)
	h.timer.Show(now, false)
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
