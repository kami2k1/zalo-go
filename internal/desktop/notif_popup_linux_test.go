//go:build !windows

package desktop

import (
	"context"
	"errors"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestLinuxPopupImageArgumentsAndFallbackLogo(t *testing.T) {
	n := osNotification{ID: "fixture", Title: "Bạn thử", Body: "Tin mẫu", Avatar: testNotificationPhoto(), AvatarKind: notifAvatarPhoto}
	d := &linuxAsyncNotifyDriver{localToExt: map[string]string{}, extToLocal: map[string]string{}}
	t.Cleanup(d.shutdown)
	var hints string
	d.runCmd = func(_ context.Context, cmd string, args ...string) ([]byte, error) {
		if cmd != "gdbus" {
			t.Fatalf("unexpected command %s", cmd)
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "{'image-data':") {
				hints = arg
			}
		}
		return []byte("(uint32 4,)"), nil
	}
	d.execShow(context.Background(), n)
	if hints != notificationLinuxImageHints(n) || d.localToExt[n.ID] != "4" {
		t.Fatal("gdbus notification omitted avatar pixels or external ID")
	}
	var icon string
	d.runCmd = func(_ context.Context, cmd string, args ...string) ([]byte, error) {
		if cmd == "gdbus" {
			return nil, errors.New("gdbus absent")
		}
		if cmd != "notify-send" {
			t.Fatalf("unexpected fallback command %s", cmd)
		}
		if i := slices.Index(args, "-i"); i >= 0 && i+1 < len(args) {
			icon = args[i+1]
		}
		return nil, nil
	}
	d.execShow(context.Background(), n)
	f, err := os.Open(icon)
	if err != nil {
		t.Fatalf("fallback did not supply an accessible app icon: %v", err)
	}
	im, err := png.Decode(f)
	f.Close()
	if err != nil || im.Bounds().Dx() != notifAvatarSz || im.Bounds().Dy() != notifAvatarSz {
		t.Fatalf("fallback logo is invalid: %v", err)
	}
	logo := notifBuiltinAvatar(notifAvatarZaloLogo, notifAvatarSz)
	r, g, b, a := im.At(26, 26).RGBA()
	lr, lg, lb, la := logo.At(26, 26).RGBA()
	if r != lr || g != lg || b != lb || a != la {
		t.Fatal("fallback icon contains account image rather than app logo")
	}
	d.shutdown()
	if _, err := os.Stat(icon); !os.IsNotExist(err) {
		t.Fatalf("shutdown retained temporary icon: %v", err)
	}
}
