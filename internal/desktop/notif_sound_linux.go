//go:build !windows

package desktop

import (
	"os"
	"runtime"
	"sync/atomic"
	"time"
)

var notiAudioBusy atomic.Bool

func playNotificationChime() {
	snd, err := loadNotiSound()
	if err != nil || snd == nil || len(snd.pcm) == 0 || snd.rate <= 0 || snd.channels == 0 {
		return
	}
	if !notiAudioBusy.CompareAndSwap(false, true) {
		return
	}
	pcm := snd.pcm
	rate := snd.rate
	channels := snd.channels
	go func() {
		defer notiAudioBusy.Store(false)
		dev, err := openPCMChannels(false, rate, channels)
		if err != nil || dev == nil {
			return
		}
		defer dev.close()
		if api.QueueAudio != nil {
			_ = api.QueueAudio(dev.id, &pcm[0], uint32(len(pcm)))
			runtime.KeepAlive(pcm)
		}
		dev.pause(false)
		dur := pcmDurationChannels(int64(len(pcm)), rate, channels)
		if dur < 100*time.Millisecond {
			dur = 100 * time.Millisecond
		}
		time.Sleep(dur + 40*time.Millisecond)
	}()
}

func initAlertSound() {
	if os.Getenv("TEST_GPU") == "1" {
		return
	}
	// Verify embedded noti.mp3 without decoding at startup (0 extra startup RAM);
	// first playback lazily decodes and caches PCM bytes via sync.Once.
	if hasEmbeddedSound(soundPathNoti) {
		alertSound = playNotificationChime
	}
}
