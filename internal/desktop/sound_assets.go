package desktop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	mp3 "github.com/hajimehoshi/go-mp3"
)

const (
	soundPathNoti       = "assets/sounds/noti.mp3"
	soundPathConnecting = "assets/sounds/connecting.mp3"
	soundPathRingback   = "assets/sounds/zalo_ringback.mp3"
	soundPathRingtone   = "assets/sounds/zalo_ringtone.mp3"
	soundPathDisconnect = "assets/sounds/disconnect.mp3"
	soundPathBusy       = "assets/sounds/busy.mp3"
	soundPathEndCall    = "assets/sounds/endcall.mp3"
)

// callToneKind identifies one of the 6 active Real Zalo PC call state tones
// extracted from ZaloCall.exe's Qt QRC resources.
type callToneKind int

const (
	ToneNone callToneKind = iota
	ToneConnecting
	ToneRingback
	ToneRingtone
	ToneDisconnect
	ToneBusy
	ToneEndCall
)

func (k callToneKind) assetPath() string {
	switch k {
	case ToneConnecting:
		return soundPathConnecting
	case ToneRingback:
		return soundPathRingback
	case ToneRingtone:
		return soundPathRingtone
	case ToneDisconnect:
		return soundPathDisconnect
	case ToneBusy:
		return soundPathBusy
	case ToneEndCall:
		return soundPathEndCall
	default:
		return ""
	}
}

// loops reports whether Real Zalo PC plays this tone in QMediaPlaylist::CurrentItemInLoop
// mode (true) or QMediaPlaylist::CurrentItemOnce mode (false).
func (k callToneKind) loops() bool {
	switch k {
	case ToneConnecting, ToneRingback, ToneRingtone, ToneDisconnect:
		return true
	default:
		return false
	}
}

func (k callToneKind) String() string {
	switch k {
	case ToneNone:
		return "none"
	case ToneConnecting:
		return "connecting"
	case ToneRingback:
		return "ringback"
	case ToneRingtone:
		return "ringtone"
	case ToneDisconnect:
		return "disconnect"
	case ToneBusy:
		return "busy"
	case ToneEndCall:
		return "endcall"
	default:
		return fmt.Sprintf("unknown(%d)", int(k))
	}
}

type decodedSound struct {
	path     string
	pcm      []byte        // 16-bit signed little-endian interleaved PCM (s16le)
	rate     int           // sample rate in Hz
	channels uint8         // number of channels (2 for go-mp3)
	wav      []byte        // RIFF/WAVE header + pcm (for Win32 PlaySoundW SND_MEMORY)
	duration time.Duration // exact playback duration
}

type lazySoundSlot struct {
	path string
	once sync.Once
	snd  *decodedSound
	err  error
}

func (s *lazySoundSlot) load() (*decodedSound, error) {
	s.once.Do(func() {
		s.snd, s.err = decodeEmbeddedMP3(s.path)
	})
	return s.snd, s.err
}

var (
	notiSoundSlot = &lazySoundSlot{path: soundPathNoti}
	callToneSlots = map[callToneKind]*lazySoundSlot{
		ToneConnecting: {path: soundPathConnecting},
		ToneRingback:   {path: soundPathRingback},
		ToneRingtone:   {path: soundPathRingtone},
		ToneDisconnect: {path: soundPathDisconnect},
		ToneBusy:       {path: soundPathBusy},
		ToneEndCall:    {path: soundPathEndCall},
	}
)

// hasEmbeddedSound verifies an embedded sound asset exists without decoding it
// so startup RAM overhead stays zero until first playback.
func hasEmbeddedSound(path string) bool {
	f, err := files.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

func loadNotiSound() (*decodedSound, error) {
	return notiSoundSlot.load()
}

func loadCallToneSound(kind callToneKind) (*decodedSound, error) {
	slot := callToneSlots[kind]
	if slot == nil {
		return nil, fmt.Errorf("unknown call tone: %v", kind)
	}
	return slot.load()
}

func decodeEmbeddedMP3(path string) (*decodedSound, error) {
	raw, err := files.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read embedded sound %s: %w", path, err)
	}
	return decodeMP3Bytes(path, raw)
}

// decodeMP3Bytes decodes an embedded MP3 asset using pure-Go go-mp3 (CGO_ENABLED=0)
// into 16-bit signed little-endian stereo PCM plus an in-memory RIFF/WAVE buffer.
func decodeMP3Bytes(path string, raw []byte) (*decodedSound, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("empty mp3 asset %s", path)
	}
	dec, err := mp3.NewDecoder(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("init mp3 decoder for %s: %w", path, err)
	}
	rate := dec.SampleRate()
	if rate <= 0 {
		return nil, fmt.Errorf("invalid sample rate %d for %s", rate, path)
	}
	pcm, err := io.ReadAll(dec)
	if err != nil {
		return nil, fmt.Errorf("decode mp3 %s: %w", path, err)
	}
	// go-mp3 always outputs 16-bit signed LE stereo (4 bytes per sample frame).
	const channels uint8 = 2
	const frameBytes = int(channels) * 2
	pcm = pcm[:len(pcm)-(len(pcm)%frameBytes)]
	if len(pcm) == 0 {
		return nil, fmt.Errorf("decoded empty pcm for %s", path)
	}
	wav := buildWAVFromPCM(pcm, rate, channels)
	dur := pcmDurationChannels(int64(len(pcm)), rate, channels)
	return &decodedSound{
		path:     path,
		pcm:      pcm,
		rate:     rate,
		channels: channels,
		wav:      wav,
		duration: dur,
	}, nil
}

// buildWAVFromPCM wraps raw 16-bit signed little-endian PCM bytes in a standard
// 44-byte RIFF/WAVE PCM header suitable for Win32 PlaySoundW(SND_MEMORY).
func buildWAVFromPCM(pcm []byte, sampleRate int, channels uint8) []byte {
	if sampleRate <= 0 || channels == 0 || len(pcm) == 0 {
		return nil
	}
	const bitsPerSample uint16 = 16
	blockAlign := uint16(channels) * (bitsPerSample / 8)
	byteRate := uint32(sampleRate) * uint32(blockAlign)
	dataLen := uint32(len(pcm))
	out := make([]byte, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataLen)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(out[20:22], 1)  // AudioFormat = 1 (PCM)
	binary.LittleEndian.PutUint16(out[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], byteRate)
	binary.LittleEndian.PutUint16(out[32:34], blockAlign)
	binary.LittleEndian.PutUint16(out[34:36], bitsPerSample)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataLen)
	copy(out[44:], pcm)
	return out
}

// parseWAVPCMChannels parses a standard 16-bit PCM RIFF/WAVE buffer (mono or stereo).
func parseWAVPCMChannels(raw []byte) (pcm []byte, sampleRate int, channels uint8, ok bool) {
	if len(raw) < 44 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, 0, 0, false
	}
	pos := 12
	var audioFmt, ch, bitsPerSample uint16
	for pos+8 <= len(raw) {
		chunkID := string(raw[pos : pos+4])
		chunkSz := int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		pos += 8
		if chunkSz < 0 || pos+chunkSz > len(raw) {
			break
		}
		switch chunkID {
		case "fmt ":
			if chunkSz >= 16 {
				audioFmt = binary.LittleEndian.Uint16(raw[pos : pos+2])
				ch = binary.LittleEndian.Uint16(raw[pos+2 : pos+4])
				sampleRate = int(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
				bitsPerSample = binary.LittleEndian.Uint16(raw[pos+14 : pos+16])
			}
		case "data":
			pcm = raw[pos : pos+chunkSz]
		}
		pos += chunkSz
		if chunkSz%2 == 1 {
			pos++
		}
	}
	if audioFmt != 1 || (ch != 1 && ch != 2) || bitsPerSample != 16 || sampleRate <= 0 || len(pcm) == 0 {
		return nil, 0, 0, false
	}
	return pcm, sampleRate, uint8(ch), true
}

// playNotiSound plays the authentic Real Zalo PC notification chime (noti.mp3).
func playNotiSound() {
	playNotificationChime()
}

var errNoSoundAsset = errors.New("sound asset unavailable")
