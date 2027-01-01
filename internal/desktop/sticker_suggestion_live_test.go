package desktop

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
)

// Opt-in integration check. Only fixed dictionary phrases are submitted.
// There is no live inbox, socket, send worker, disk cache or receipt queue.
// Compare frames inside SDL without saving images, IDs or response bodies.
func TestLiveStickerSuggestionMotionReadOnly(t *testing.T) {
	if os.Getenv("LIVE_ACCOUNT_READ_PROBE") != "1" || os.Getenv("LIVE_STICKER_MOTION_READ_PROBE") != "1" || os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires explicit sticker and account read consent and SDL")
	}
	cfg, err := readOnlySavedConfig()
	if err != nil {
		t.Fatal("no app configuration")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	defer tr.CloseIdleConnections()
	cfg.HTTPClient = &http.Client{Transport: accountReadTransport{tr}, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c, err := zalo.NewClient(cfg)
	if err != nil || c.SelfID().IsEmpty() {
		t.Fatal("no saved session")
	}
	defer c.Close()
	if c.ChatDisplayConfig().SuggestedStickers <= 0 {
		t.Skip("suggestions disabled for this account")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	setupSuggestionTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	online.c, online.ctx = c, ctx
	oldCache, oldHidden, oldFocus, oldMin := stickerMedia, windowHidden, windowFocused, windowMinimized
	stickerMedia = newStickerMediaCache()
	live = false
	visible := os.Getenv("LIVE_STICKER_VISIBLE") == "1"
	initSDL(!visible)
	live, windowHidden, windowFocused, windowMinimized = true, false, true, false
	api.SetWindowTitle(win, "Zalo Go · Kiểm tra sticker gợi ý (chỉ đọc)")
	defer func() {
		stickerSuggestionHide()
		cancel()
		online.wg.Wait()
		shutdown()
		stickerMedia, windowHidden, windowFocused, windowMinimized = oldCache, oldHidden, oldFocus, oldMin
	}()
	for _, phrase := range []string{"ok", "haha", "xin chào", "hello"} {
		if ctx.Err() != nil {
			break
		}
		draft = phrase
		stickerSuggestionOnDraftChanged()
		deadline := time.Now().Add(10 * time.Second)
		for (stickerSuggestions.pending || stickerSuggestions.ch != nil) && time.Now().Before(deadline) {
			stickerSuggestionPoll()
			time.Sleep(10 * time.Millisecond)
		}
		s := &stickerSuggestions
		if !s.visible {
			continue
		}
		anim, sprite := 0, 0
		for _, m := range s.items {
			if m.isAnimated() {
				anim++
			}
			if m.spriteURL() != "" {
				sprite++
			}
		}
		t.Logf("suggestions=%d motion_candidates=%d sprite_links=%d", len(s.items), anim, sprite)
		if anim == 0 {
			continue
		}
		start := time.Now()
		previous := make(map[int][]byte)
		changed := make(map[int]bool)
		for ctx.Err() == nil && time.Since(start) < 9*time.Second {
			stickerMedia.collect()
			stickerSuggestionPoll()
			scene()
			for i, p := range s.players {
				if p == nil || !p.playing {
					continue
				}
				tile := suggestionTile(stickerSuggestionRect(), i)
				if tile.X < 0 || tile.right() > W || tile.Y < 0 || tile.Y+tile.H > H {
					continue
				}
				px := r4CaptureRect(t, rr(tile.X+4, tile.Y+4, stickerSuggestionThumb, stickerSuggestionThumb)).Pix
				if old := previous[i]; old != nil && !bytes.Equal(old, px) {
					changed[i] = true
				}
				previous[i] = px
			}
			api.RenderPresent(renderer)
			if len(changed) > 0 && time.Since(start) > 900*time.Millisecond {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Logf("visible_players=%d changed_pixels=%d", len(previous), len(changed))
		if len(online.requests) != 0 {
			t.Fatal("unexpected outgoing operation")
		}
		if len(changed) > 0 {
			return
		}
	}
	t.Fatal("no visible animated suggestion changed frames")
}
