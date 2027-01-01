//go:build windows

package desktop

import (
	"os"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modWinMM       = windows.NewLazySystemDLL("winmm.dll")
	procPlaySoundW = modWinMM.NewProc("PlaySoundW")

	notiAudioBusy atomic.Bool
)

const (
	winSNDAsync     = 0x0001
	winSNDNoDefault = 0x0002
	winSNDMemory    = 0x0004
)

func playNotificationChime() {
	snd, err := loadNotiSound()
	if err != nil || snd == nil || len(snd.wav) < 44 {
		return
	}
	// If the user explicitly selected a custom output device in Sound Settings,
	// route through SDL openPCMChannels so their headset choice is honored.
	if selectedAudio().Speaker != "" {
		playNotiPCMViaSDL(snd.pcm, snd.rate, snd.channels)
		return
	}
	if procPlaySoundW.Find() != nil {
		playNotiPCMViaSDL(snd.pcm, snd.rate, snd.channels)
		return
	}
	// SND_MEMORY | SND_ASYNC | SND_NODEFAULT: <0.1ms, non-blocking, zero SDL contention.
	_, _, _ = procPlaySoundW.Call(
		uintptr(unsafe.Pointer(&snd.wav[0])),
		0,
		winSNDMemory|winSNDAsync|winSNDNoDefault,
	)
	runtime.KeepAlive(snd.wav)
}

func playNotiPCMViaSDL(pcm []byte, rate int, channels uint8) {
	if len(pcm) == 0 || rate <= 0 || channels == 0 {
		return
	}
	if !notiAudioBusy.CompareAndSwap(false, true) {
		return
	}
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
	// first playback lazily decodes and caches PCM/WAV bytes via sync.Once.
	if hasEmbeddedSound(soundPathNoti) {
		alertSound = playNotificationChime
	}
}
