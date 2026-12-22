package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"zalo-go/internal/inbox"
)

const (
	maxVoiceDuration     = 60 * time.Second
	minVoiceDuration     = 200 * time.Millisecond
	maxVoiceEncodedBytes = 1 << 20 // 1 MiB max ADTS voice message
	voiceSampleRate      = 32000
	defaultWaveformBars  = 48
)

// Exact SDL_AudioSpec layout. A nil callback selects SDL's queue API.
// Neither an audio device nor a capture thread is needed for the chat UI.
type audioSpec struct {
	rate               int32
	format             uint16
	channels, silence  uint8
	samples, padding   uint16
	size               uint32
	callback, userdata uintptr
}

type audioChoices struct{ Microphone, Speaker, Camera string }

var devices struct {
	sync.Mutex
	audioChoices
}

var openPCMFn = openPCMDevice

func selectedAudio() audioChoices {
	devices.Lock()
	defer devices.Unlock()
	return devices.audioChoices
}
func applyAudio(c audioChoices) {
	devices.Lock()
	devices.audioChoices = c
	devices.Unlock()
}
func prepareAudio() error {
	bindSDL()
	devices.Lock()
	defer devices.Unlock()
	const audio = 0x10
	if api.WasInit(audio) == 0 && api.InitSubSystem(audio) != 0 {
		return errors.New("SDL audio unavailable")
	}
	return nil
}
func audioList(input bool) ([]string, error) {
	if err := prepareAudio(); err != nil {
		return nil, err
	}
	capture := int32(boolInt(input))
	var names []string
	for i, n := int32(0), api.GetNumAudioDevices(capture); i < n; i++ {
		ptr := api.GetAudioDeviceName(i, capture)
		if ptr == nil {
			continue
		}
		var buf []byte
		for j := 0; j < 1024; j++ {
			c := *(*byte)(unsafe.Add(unsafe.Pointer(ptr), j))
			if c == 0 {
				break
			}
			buf = append(buf, c)
		}
		if len(buf) > 0 && len(buf) < 1024 {
			names = append(names, string(buf))
		}
	}
	return names, nil
}
func soundSettings() {
	soundSettingsWithBack(nil)
}

func soundSettingsWithBack(back func()) {
	d := newSheet("Âm thanh và cuộc gọi", back)
	reopen := func() { soundSettingsWithBack(back) }
	recvOn := receiveIncomingCallsEnabled()
	recvDetail := "Đang tắt"
	if recvOn {
		recvDetail = "Đang bật"
	}
	d.rows = append(d.rows, sheetRow{
		icon:    "outline-call",
		title:   "Nhận cuộc gọi đến trên máy tính",
		detail:  recvDetail,
		control: sheetControlToggle,
		checked: recvOn,
		pick: func() {
			next := !receiveIncomingCallsEnabled()
			setReceiveIncomingCalls(next)
			reopen()
			if next {
				notice("Đã bật thông báo cuộc gọi đến")
			} else {
				notice("Đã tắt thông báo cuộc gọi đến")
			}
		},
	})
	if local != nil {
		d.add("icon-outline-voice-msg", "Chế độ dữ liệu mẫu", "Không truy cập thiết bị âm thanh", nil)
		return
	}
	choices := selectedAudio()
	for _, input := range []bool{true, false} {
		isInput := input
		title, icon, name := "Loa và tai nghe", "Speaker_s2_24_Filled", choices.Speaker
		if isInput {
			title, icon, name = "Micrô", "Mic_24_Filled", choices.Microphone
		}
		if name == "" {
			name = "Mặc định của hệ thống"
		}
		d.add(icon, title, name, func() {
			list, e := audioList(isInput)
			if e != nil {
				d.status = "Không đọc được danh sách thiết bị"
				return
			}
			x := newSheet(title, reopen)
			if len(list) == 0 {
				if isInput {
					x.status = "Không tìm thấy micrô. Sử dụng mặc định của hệ thống."
				} else {
					x.status = "Không tìm thấy thiết bị phát. Sử dụng mặc định của hệ thống."
				}
			}
			for _, devName := range append([]string{""}, list...) {
				device := devName
				label := device
				if label == "" {
					label = "Mặc định của hệ thống"
				}
				mark := ""
				if isInput && choices.Microphone == device || !isInput && choices.Speaker == device {
					mark = "Đang chọn"
				}
				x.add(icon, label, mark, func() {
					cur := selectedAudio()
					if isInput {
						cur.Microphone = device
					} else {
						cur.Speaker = device
					}
					applyAudio(cur)
					swapped := false
					if activeCall != nil && activeCall.bridge != nil && !activeCall.sample {
						swapped = activeCall.bridge.hotSwapAudio(isInput)
					}
					reopen()
					if swapped {
						notice("Đã chuyển thiết bị âm thanh trực tiếp")
					} else {
						notice("Áp dụng từ lần ghi hoặc phát tiếp theo")
					}
				})
			}
		})
	}
	d.add("Mic_24_Filled", "Kiểm tra micrô", "Xem mức âm lượng micrô trực tiếp", func() {
		openMicTestSheet(reopen)
	})
	d.add("Speaker_s2_24_Filled", "Kiểm tra âm thanh loa", "Phát âm báo kiểm tra thiết bị phát", func() {
		if err := playSpeakerTestSound(selectedAudio().Speaker); err != nil {
			d.status = friendlyErrorVN(err, "Không thể phát âm thanh kiểm tra")
			return
		}
		d.status = "Đang phát âm thanh kiểm tra…"
		notice("Đang phát âm thanh kiểm tra loa")
	})
	label := choices.Camera
	if label == "" {
		label = "Mặc định của hệ thống"
	}
	d.add("icon-outline-video", "Camera", label, func() {
		cameraSettingsWithBack(reopen)
	})
}

type pcmDevice struct {
	id       uint32
	rate     int
	channels uint8
}

func openPCM(input bool, rate int) (*pcmDevice, error) {
	return openPCMFn(input, rate)
}

func openAudioRaw(name string, input bool, rate int) (uint32, error) {
	return openAudioRawChannels(name, input, rate, 1)
}

func openAudioRawChannels(name string, input bool, rate int, channels uint8) (uint32, error) {
	if channels == 0 {
		channels = 1
	}
	if channels != 1 && channels != 2 {
		return 0, errors.New("unsupported audio channels")
	}
	var raw []byte
	var ptr *byte
	if name != "" && !strings.ContainsRune(name, 0) {
		raw = append([]byte(name), 0)
		ptr = &raw[0]
	}
	samples := uint16(512)
	if channels >= 2 && rate >= 32000 {
		samples = 1024
	}
	desired := audioSpec{rate: int32(rate), format: 0x8010, channels: channels, samples: samples}
	var obtained audioSpec
	id := api.OpenAudioDevice(ptr, int32(boolInt(input)), &desired, &obtained, 0)
	runtime.KeepAlive(raw)
	runtime.KeepAlive(ptr)
	if id == 0 {
		if input {
			return 0, fmt.Errorf("%w: cannot open selected capture device", ErrMicUnavailable)
		}
		return 0, fmt.Errorf("%w: cannot open selected playback device", ErrSpeakerUnavailable)
	}
	if obtained.format != desired.format || obtained.rate != desired.rate || obtained.channels != desired.channels {
		api.CloseAudioDevice(id)
		return 0, errors.New("unsupported audio format")
	}
	return id, nil
}

func openPCMDevice(input bool, rate int) (*pcmDevice, error) {
	return openPCMChannelsForDevice("", input, rate, 1)
}

func openPCMChannels(input bool, rate int, channels uint8) (*pcmDevice, error) {
	return openPCMChannelsForDevice("", input, rate, channels)
}

func openPCMChannelsForDevice(deviceID string, input bool, rate int, channels uint8) (*pcmDevice, error) {
	if channels == 0 {
		channels = 1
	}
	if rate <= 0 {
		return nil, errors.New("invalid audio sample rate")
	}
	if err := prepareAudio(); err != nil {
		if input {
			return nil, fmt.Errorf("%w: %v", ErrMicUnavailable, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrSpeakerUnavailable, err)
	}
	name := deviceID
	if name == "" {
		cfg := selectedAudio()
		name = cfg.Speaker
		if input {
			name = cfg.Microphone
		}
	}
	id, err := openAudioRawChannels(name, input, rate, channels)
	if err != nil && name != "" {
		// Clean fallback to system default device if a previously saved device was unplugged.
		id, err = openAudioRawChannels("", input, rate, channels)
	}
	if err != nil {
		return nil, err
	}
	return &pcmDevice{id: id, rate: rate, channels: channels}, nil
}

func (d *pcmDevice) close() {
	if d == nil || d.id == 0 {
		return
	}
	api.PauseAudioDevice(d.id, 1)
	api.ClearQueuedAudio(d.id)
	api.CloseAudioDevice(d.id)
	d.id = 0
}
func (d *pcmDevice) pause(hold bool) {
	if d == nil || d.id == 0 {
		return
	}
	api.PauseAudioDevice(d.id, int32(boolInt(hold)))
}

func peakPCM(p []byte) int32 {
	peak := 0
	for len(p) >= 2 {
		v := int(int16(binary.LittleEndian.Uint16(p)))
		if v < 0 {
			v = -v
		}
		peak = max(peak, v)
		p = p[2:]
	}
	return int32(min(100, peak*100/32768))
}

func pcmDuration(byteCount int64, sampleRate int) time.Duration {
	return pcmDurationChannels(byteCount, sampleRate, 1)
}

func pcmDurationChannels(byteCount int64, sampleRate int, channels uint8) time.Duration {
	if byteCount <= 0 || sampleRate <= 0 || channels == 0 {
		return 0
	}
	bytesPerSec := int64(sampleRate) * int64(channels) * 2
	secs := byteCount / bytesPerSec
	rem := byteCount % bytesPerSec
	return time.Duration(secs)*time.Second + time.Duration(rem*int64(time.Second)/bytesPerSec)
}

func pcmMaxBytes(limit time.Duration, sampleRate int) int64 {
	if limit <= 0 || sampleRate <= 0 {
		return 0
	}
	bytesPerSec := int64(sampleRate) * 2
	whole := int64(limit/time.Second) * bytesPerSec
	frac := int64(limit%time.Second) * bytesPerSec / int64(time.Second)
	return (whole + frac) &^ 1
}

// computeWaveform downsamples s16le mono PCM into normalized 0..100 peak bars.
func computeWaveform(pcm []byte, buckets int) []uint8 {
	if buckets <= 0 {
		buckets = defaultWaveformBars
	}
	n := len(pcm) &^ 1
	out := make([]uint8, buckets)
	if n == 0 {
		return out
	}
	samples := n / 2
	for i := 0; i < buckets; i++ {
		start := (i * samples / buckets) * 2
		end := ((i + 1) * samples / buckets) * 2
		if end <= start {
			end = min(n, start+2)
		}
		if start >= n {
			break
		}
		out[i] = uint8(peakPCM(pcm[start:end]))
	}
	return out
}

var adtsSampleRates = [...]int{
	96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050,
	16000, 12000, 11025, 8000, 7350,
}

// probeAudioDuration extracts exact media duration in pure Go for ADTS AAC,
// WAV, Ogg Opus, and MP4/M4A payloads without spawning a subprocess.
func probeAudioDuration(data []byte) time.Duration {
	if len(data) < 7 || len(data) > maxClipBytes {
		return 0
	}
	if d := probeWAVDuration(data); d > 0 {
		return d
	}
	if d := probeOggOpusDuration(data); d > 0 {
		return d
	}
	if d := probeADTSDuration(data); d > 0 {
		return d
	}
	if info := inspectMovie(data); info.duration > 0 {
		return time.Duration(info.duration) * time.Millisecond
	}
	return 0
}

func probeWAVDuration(data []byte) time.Duration {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0
	}
	var byteRate uint32
	var dataBytes uint32
	for pos := 12; pos+8 <= len(data); {
		id := string(data[pos : pos+4])
		size := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		bodyStart := pos + 8
		if uint64(bodyStart)+uint64(size) > uint64(len(data)) {
			break
		}
		if id == "fmt " && size >= 16 {
			byteRate = binary.LittleEndian.Uint32(data[bodyStart+8 : bodyStart+12])
		} else if id == "data" {
			dataBytes = size
		}
		next := bodyStart + int(size)
		if size&1 != 0 && next < len(data) {
			next++
		}
		pos = next
	}
	if byteRate == 0 || dataBytes == 0 {
		return 0
	}
	br := uint64(byteRate)
	db := uint64(dataBytes)
	return time.Duration(db/br)*time.Second + time.Duration((db%br)*uint64(time.Second)/br)
}

func probeOggOpusDuration(data []byte) time.Duration {
	if len(data) < 28 || string(data[0:4]) != "OggS" {
		return 0
	}
	var preSkip uint64
	var lastGranule uint64
	foundOpus := false
	pages := 0
	for pos := 0; pos+27 <= len(data) && pages < 65536; pages++ {
		if string(data[pos:pos+4]) != "OggS" {
			break
		}
		granule := binary.LittleEndian.Uint64(data[pos+6 : pos+14])
		segCount := int(data[pos+26])
		if pos+27+segCount > len(data) {
			break
		}
		payloadLen := 0
		for i := 0; i < segCount; i++ {
			payloadLen += int(data[pos+27+i])
		}
		bodyStart := pos + 27 + segCount
		if bodyStart+payloadLen > len(data) {
			break
		}
		if !foundOpus && payloadLen >= 19 && string(data[bodyStart:bodyStart+8]) == "OpusHead" {
			foundOpus = true
			preSkip = uint64(binary.LittleEndian.Uint16(data[bodyStart+10 : bodyStart+12]))
		}
		if granule != ^uint64(0) && granule > lastGranule {
			lastGranule = granule
		}
		pos = bodyStart + payloadLen
	}
	if !foundOpus || lastGranule <= preSkip {
		return 0
	}
	samples := lastGranule - preSkip
	return time.Duration(samples/48000)*time.Second + time.Duration((samples%48000)*uint64(time.Second)/48000)
}

func probeADTSDuration(data []byte) time.Duration {
	if len(data) < 7 || data[0] != 0xFF || data[1]&0xF6 != 0xF0 {
		return 0
	}
	var totalSamples uint64
	sampleRate := 0
	frames := 0
	for pos := 0; pos+7 <= len(data) && frames < 100000; {
		if data[pos] != 0xFF || data[pos+1]&0xF6 != 0xF0 {
			break
		}
		srIdx := int((data[pos+2] >> 2) & 0x0F)
		if srIdx >= len(adtsSampleRates) {
			return 0
		}
		sr := adtsSampleRates[srIdx]
		frameLen := (int(data[pos+3]&0x03) << 11) | (int(data[pos+4]) << 3) | (int(data[pos+5]) >> 5)
		if frameLen < 7 || pos+frameLen > len(data) {
			break
		}
		if sampleRate == 0 {
			sampleRate = sr
		} else if sr != sampleRate {
			break
		}
		blocks := uint64((data[pos+6] & 0x03) + 1)
		totalSamples += blocks * 1024
		frames++
		pos += frameLen
	}
	if frames == 0 || sampleRate == 0 || totalSamples == 0 {
		return 0
	}
	sr := uint64(sampleRate)
	return time.Duration(totalSamples/sr)*time.Second + time.Duration((totalSamples%sr)*uint64(time.Second)/sr)
}

// Read a microphone only after an explicit user action. In a call, keep
// feeding silence to the encoder while ringing or muted. Pausing capture
// and purging queued samples prevents old audio from resurfacing on unmute.
func (d *pcmDevice) capture(ctx context.Context, out io.Writer, stop <-chan struct{}, limit time.Duration, enabled func() bool, level *atomic.Int32) error {
	block := make([]byte, max(2, (d.rate*2/50)&^1))
	defer clear(block)
	maxBytes := pcmMaxBytes(limit, d.rate)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	running := false
	var wrote int64
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-stop:
			return nil
		case <-tick.C:
		}
		active := enabled == nil || enabled()
		if active != running {
			d.pause(true)
			api.ClearQueuedAudio(d.id)
			if active {
				d.pause(false)
			}
			running = active
		}
		if running {
			if api.GetAudioDeviceStatus(d.id) == 0 {
				return errors.New("capture device disconnected")
			}
			// Drain up to 4 ready blocks per tick so OS timer jitter (e.g. 15.6ms on Windows)
			// never causes capture lag or under-recorded duration.
			for range 4 {
				if api.GetQueuedAudioSize(d.id) < uint32(len(block)) {
					break
				}
				n := api.DequeueAudio(d.id, &block[0], uint32(len(block)))
				if n != uint32(len(block)) {
					break
				}
				chunk := block
				if maxBytes > 0 && wrote+int64(len(chunk)) > maxBytes {
					chunk = block[:int(maxBytes-wrote)]
				}
				if len(chunk) > 0 {
					if level != nil {
						level.Store(peakPCM(chunk))
					}
					if _, e := out.Write(chunk); e != nil {
						return e
					}
					wrote += int64(len(chunk))
				}
				if maxBytes > 0 && wrote >= maxBytes {
					return nil
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-stop:
					return nil
				default:
				}
			}
			continue
		}
		clear(block)
		if level != nil {
			level.Store(0)
		}
		chunk := block
		if maxBytes > 0 && wrote+int64(len(chunk)) > maxBytes {
			chunk = block[:int(maxBytes-wrote)]
		}
		if len(chunk) > 0 {
			if _, e := out.Write(chunk); e != nil {
				return e
			}
			wrote += int64(len(chunk))
		}
		if maxBytes > 0 && wrote >= maxBytes {
			return nil
		}
	}
}

// SDL copies each block. Play at the device clock and let a paused player
// block the decoder instead of discarding samples.
func (d *pcmDevice) play(ctx context.Context, r io.Reader, control *transport, liveStream bool) error {
	buf := make([]byte, max(2, (d.rate*2/50)&^1))
	defer clear(buf)
	defer func() {
		if ctx.Err() != nil {
			d.pause(true)
			api.ClearQueuedAudio(d.id)
		}
		if control != nil && !liveStream {
			control.detachAudio()
		}
	}()
	running := false
	var written int64
	syncClock := func() {
		if control == nil || liveStream {
			return
		}
		queued := int64(api.GetQueuedAudioSize(d.id))
		played := max(int64(0), written-queued)
		control.updateAudioClock(pcmDuration(played, d.rate))
	}
	wait := func(drain bool) error {
		for {
			if e := ctx.Err(); e != nil {
				return e
			}
			paused := control != nil && control.paused.Load()
			if paused == running {
				d.pause(paused)
				running = !paused
			}
			if running && api.GetAudioDeviceStatus(d.id) == 0 {
				return errors.New("speaker disconnected")
			}
			queued := api.GetQueuedAudioSize(d.id)
			syncClock()
			if !paused && (drain && queued == 0 || !drain && queued < uint32(d.rate/5)) {
				return nil
			}
			if !paused && liveStream && !drain {
				api.ClearQueuedAudio(d.id)
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(8 * time.Millisecond):
			}
		}
	}
	for {
		n, e := io.ReadFull(r, buf)
		n &^= 1
		if n > 0 {
			if control != nil {
				if err := control.begin(ctx); err != nil {
					return err
				}
				control.level.Store(peakPCM(buf[:n]))
				if control.muted.Load() {
					clear(buf[:n])
				}
			}
			if err := wait(false); err != nil {
				return err
			}
			if api.QueueAudio(d.id, &buf[0], uint32(n)) != 0 {
				return errors.New("audio queue failed")
			}
			written += int64(n)
			if control != nil && !liveStream {
				control.attachAudio()
				syncClock()
			}
		}
		if e == io.EOF || e == io.ErrUnexpectedEOF {
			if liveStream {
				return nil
			}
			err := wait(true)
			syncClock()
			return err
		}
		if e != nil {
			return e
		}
	}
}

type voiceRecorderState int

const (
	voiceStateIdle voiceRecorderState = iota
	voiceStateRecording
	voiceStatePreview
	voiceStateDiscarded
	voiceStateFailed
)

type voiceRecording struct {
	Data       []byte
	Duration   time.Duration
	Waveform   []uint8
	SampleRate int
	discarded  bool
}

func (r *voiceRecording) Valid() bool {
	return r != nil && !r.discarded && len(r.Data) > 0 && r.Duration > 0
}

func (r *voiceRecording) Discard() {
	if r == nil {
		return
	}
	clear(r.Data)
	r.Data = nil
	clear(r.Waveform)
	r.Waveform = nil
	r.Duration = 0
	r.discarded = true
}

type voiceRecorder struct {
	mu          sync.Mutex
	state       voiceRecorderState
	maxDuration time.Duration
	level       atomic.Int32
	peaks       []uint8
	recording   *voiceRecording
	lastErr     error
}

func newVoiceRecorder(maxDur time.Duration) *voiceRecorder {
	if maxDur <= 0 || maxDur > maxVoiceDuration {
		maxDur = maxVoiceDuration
	}
	return &voiceRecorder{maxDuration: maxDur}
}

func (r *voiceRecorder) State() voiceRecorderState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state
}

func (r *voiceRecorder) Level() int32 { return r.level.Load() }

func (r *voiceRecorder) Peaks() []uint8 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]uint8(nil), r.peaks...)
}

func (r *voiceRecorder) Preview() *voiceRecording {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != voiceStatePreview || !r.recording.Valid() {
		return nil
	}
	return r.recording
}

func (r *voiceRecorder) Discard() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.recording != nil {
		r.recording.Discard()
		r.recording = nil
	}
	clear(r.peaks)
	r.peaks = nil
	r.level.Store(0)
	r.state = voiceStateDiscarded
}

func (r *voiceRecorder) TakeForSend() ([]byte, time.Duration, []uint8, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state != voiceStatePreview || !r.recording.Valid() {
		return nil, 0, nil, errors.New("no voice recording ready to send")
	}
	data := bytes.Clone(r.recording.Data)
	dur := r.recording.Duration
	wf := append([]uint8(nil), r.recording.Waveform...)
	r.recording.Discard()
	r.recording = nil
	r.state = voiceStateIdle
	return data, dur, wf, nil
}

func (r *voiceRecorder) appendPeak(p int32) {
	r.mu.Lock()
	if len(r.peaks) < 3000 {
		r.peaks = append(r.peaks, uint8(min(100, max(0, p))))
	}
	r.mu.Unlock()
}

func (r *voiceRecorder) finishPCM(ctx context.Context, pcm []byte, sampleRate int) (*voiceRecording, error) {
	dur := pcmDuration(int64(len(pcm)), sampleRate)
	if dur < minVoiceDuration {
		r.mu.Lock()
		r.state = voiceStateFailed
		r.lastErr = ErrRecordingTooShort
		r.mu.Unlock()
		return nil, ErrRecordingTooShort
	}
	data, err := encodePCMToADTS(ctx, pcm, sampleRate)
	if err != nil {
		r.mu.Lock()
		r.state = voiceStateFailed
		r.lastErr = err
		r.mu.Unlock()
		return nil, err
	}
	if probed := probeAudioDuration(data); probed > 0 {
		// Use accurate encoded ADTS duration if available, clamped to maxDuration.
		dur = min(probed, r.maxDuration)
	}
	rec := &voiceRecording{
		Data:       data,
		Duration:   dur,
		Waveform:   computeWaveform(pcm, defaultWaveformBars),
		SampleRate: sampleRate,
	}
	r.mu.Lock()
	if r.recording != nil {
		r.recording.Discard()
	}
	r.recording = rec
	r.state = voiceStatePreview
	r.lastErr = nil
	r.mu.Unlock()
	return rec, nil
}

// RecordFromPCM ingests synthetic or external s16le mono PCM, enforces the 60s
// cap, tracks live waveform peaks, and produces a previewable voiceRecording.
func (r *voiceRecorder) RecordFromPCM(ctx context.Context, src io.Reader, sampleRate int, stop <-chan struct{}) (*voiceRecording, error) {
	if sampleRate <= 0 {
		sampleRate = voiceSampleRate
	}
	r.mu.Lock()
	if r.recording != nil {
		r.recording.Discard()
		r.recording = nil
	}
	r.peaks = nil
	r.lastErr = nil
	r.state = voiceStateRecording
	maxDur := r.maxDuration
	r.mu.Unlock()

	if _, err := findFFmpeg(); err != nil {
		r.mu.Lock()
		r.state = voiceStateFailed
		r.lastErr = err
		r.mu.Unlock()
		return nil, err
	}

	maxBytes := pcmMaxBytes(maxDur, sampleRate)
	blockSize := max(2, (sampleRate*2/50)&^1)
	buf := make([]byte, blockSize)
	defer clear(buf)
	var pcm bytes.Buffer
	defer func() { clear(pcm.Bytes()) }()

	for int64(pcm.Len()) < maxBytes {
		select {
		case <-ctx.Done():
			r.mu.Lock()
			r.state = voiceStateDiscarded
			r.lastErr = ctx.Err()
			r.mu.Unlock()
			return nil, ctx.Err()
		case <-stop:
			return r.finishPCM(ctx, pcm.Bytes(), sampleRate)
		default:
		}
		want := blockSize
		if rem := maxBytes - int64(pcm.Len()); int64(want) > rem {
			want = int(rem)
		}
		n, err := io.ReadFull(src, buf[:want])
		n &^= 1
		if n > 0 {
			pk := peakPCM(buf[:n])
			r.level.Store(pk)
			r.appendPeak(pk)
			_, _ = pcm.Write(buf[:n])
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			r.mu.Lock()
			r.state = voiceStateFailed
			r.lastErr = err
			r.mu.Unlock()
			return nil, err
		}
	}
	return r.finishPCM(ctx, pcm.Bytes(), sampleRate)
}

func (r *voiceRecorder) RecordLive(ctx context.Context, stop <-chan struct{}, externalLevel *atomic.Int32) (*voiceRecording, error) {
	r.mu.Lock()
	if r.recording != nil {
		r.recording.Discard()
		r.recording = nil
	}
	r.peaks = nil
	r.lastErr = nil
	r.state = voiceStateRecording
	maxDur := r.maxDuration
	r.mu.Unlock()

	if _, err := findFFmpeg(); err != nil {
		r.mu.Lock()
		r.state = voiceStateFailed
		r.lastErr = err
		r.mu.Unlock()
		return nil, err
	}
	mic, err := openPCM(true, voiceSampleRate)
	if err != nil {
		r.mu.Lock()
		r.state = voiceStateFailed
		r.lastErr = err
		r.mu.Unlock()
		return nil, err
	}
	defer mic.close()

	var pcm bytes.Buffer
	defer func() { clear(pcm.Bytes()) }()

	lvl := externalLevel
	if lvl == nil {
		lvl = &r.level
	}
	if err = mic.capture(ctx, &pcm, stop, maxDur, nil, lvl); err != nil {
		r.mu.Lock()
		if errors.Is(err, context.Canceled) {
			r.state = voiceStateDiscarded
		} else {
			r.state = voiceStateFailed
		}
		r.lastErr = err
		r.mu.Unlock()
		return nil, err
	}
	return r.finishPCM(ctx, pcm.Bytes(), voiceSampleRate)
}

func encodePCMToADTS(ctx context.Context, pcm []byte, sampleRate int) ([]byte, error) {
	exe, err := findFFmpeg()
	if err != nil {
		return nil, err
	}
	if sampleRate <= 0 {
		sampleRate = voiceSampleRate
	}
	if pcmDuration(int64(len(pcm)), sampleRate) < minVoiceDuration {
		return nil, ErrRecordingTooShort
	}
	encCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := mediaCommand(encCtx, exe,
		"-nostdin", "-hide_banner", "-loglevel", "error",
		"-f", "s16le", "-ar", strconv.Itoa(sampleRate), "-ac", "1",
		"-i", "pipe:0",
		"-c:a", "aac", "-b:a", "48k", "-f", "adts", "pipe:1",
	)
	cmd.Stdin = bytes.NewReader(pcm)
	out := &limitedBuffer{limit: maxVoiceEncodedBytes + 1}
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stdout = out
	cmd.Stderr = stderr
	if err = startManagedCmd(cmd); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEncodeFailed, err)
	}
	waitErr := finishManagedCmd(cmd)
	data := out.Bytes()
	if waitErr != nil || len(data) < 128 || len(data) > maxVoiceEncodedBytes {
		clear(data)
		if msg := stderr.String(); msg != "" {
			return nil, fmt.Errorf("%w: %s", ErrEncodeFailed, msg)
		}
		if waitErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrEncodeFailed, waitErr)
		}
		return nil, ErrEncodeFailed
	}
	return data, nil
}

func encodeMicrophone(ctx context.Context, stop <-chan struct{}, level *atomic.Int32) ([]byte, error) {
	rec := newVoiceRecorder(maxVoiceDuration)
	v, err := rec.RecordLive(ctx, stop, level)
	if err != nil {
		return nil, err
	}
	data := bytes.Clone(v.Data)
	v.Discard()
	return data, nil
}

// --- Inline Timeline Voice Playback, Real Waveform Decode & Speed Control (P6A-10) ---

type inlineVoiceState uint8

const (
	inlineVoiceIdle inlineVoiceState = iota
	inlineVoiceLoading
	inlineVoicePlaying
	inlineVoicePaused
	inlineVoiceEnded
	inlineVoiceError
)

const (
	inlineVoiceWaveBuckets    = 23
	inlineVoiceCacheMaxBytes  = 4 << 20 // 4 MiB bounded LRU cache of recent voice payloads
	inlineVoiceCacheMaxItems  = 8
	inlineVoicePosCacheLimit  = 256
	inlineVoiceWaveCacheLimit = 128
	inlineVoicePlayRate       = 48000
	inlineVoiceWaveDecodeRate = 8000
)

type inlineVoiceSnapshot struct {
	msgID    string
	state    inlineVoiceState
	progress float64
	position time.Duration
	duration time.Duration
	speed    float64
	errMsg   string
}

type inlineVoiceController struct {
	mu           sync.Mutex
	msgID        string
	url          string
	state        inlineVoiceState
	speed        float64
	basePos      time.Duration
	position     time.Duration
	duration     time.Duration
	simStarted   time.Time
	simActive    bool
	errMsg       string
	gen          uint64
	cancel       context.CancelFunc
	tr           *transport
	positions    map[string]time.Duration
	waveforms    map[string][]int
	wavePending  map[string]bool
	audioCache   map[string][]byte
	audioOrder   []string
	audioBytes   int64
	scrubbing    bool
	scrubMoved   bool
	scrubMsg     inbox.Message
	scrubCard    inbox.Card
	scrubRect    rect
	scrubFrac    float64
	legacyDirty  bool
	fetchAudioFn func(ctx context.Context, link string) ([]byte, error)
}

var inlineVoice = newInlineVoiceController()

func newInlineVoiceController() *inlineVoiceController {
	return &inlineVoiceController{
		speed:       1.0,
		positions:   map[string]time.Duration{},
		waveforms:   map[string][]int{},
		wavePending: map[string]bool{},
		audioCache:  map[string][]byte{},
	}
}

func normalizeVoiceSpeed(s float64) float64 {
	switch {
	case s >= 1.85:
		return 2.0
	case s >= 1.25:
		return 1.5
	default:
		return 1.0
	}
}

func voiceSpeedLabel(speed float64) string {
	switch normalizeVoiceSpeed(speed) {
	case 1.5:
		return "1.5x"
	case 2.0:
		return "2x"
	default:
		return "1x"
	}
}

func nextVoiceSpeed(speed float64) float64 {
	switch normalizeVoiceSpeed(speed) {
	case 1.0:
		return 1.5
	case 1.5:
		return 2.0
	default:
		return 1.0
	}
}

// extractWAVMonoS16 decodes standard RIFF/WAVE PCM (8-bit or 16-bit, mono or
// stereo) into mono s16le samples and sample rate purely in Go.
func extractWAVMonoS16(data []byte) ([]byte, int, bool) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, 0, false
	}
	var audioFmt, channels, bitsPerSample uint16
	var sampleRate uint32
	var pcm []byte
	for pos := 12; pos+8 <= len(data); {
		id := string(data[pos : pos+4])
		size := binary.LittleEndian.Uint32(data[pos+4 : pos+8])
		bodyStart := pos + 8
		if uint64(bodyStart)+uint64(size) > uint64(len(data)) {
			break
		}
		if id == "fmt " && size >= 16 {
			audioFmt = binary.LittleEndian.Uint16(data[bodyStart : bodyStart+2])
			channels = binary.LittleEndian.Uint16(data[bodyStart+2 : bodyStart+4])
			sampleRate = binary.LittleEndian.Uint32(data[bodyStart+4 : bodyStart+8])
			bitsPerSample = binary.LittleEndian.Uint16(data[bodyStart+14 : bodyStart+16])
		} else if id == "data" {
			pcm = data[bodyStart : bodyStart+int(size)]
		}
		next := bodyStart + int(size)
		if size&1 != 0 && next < len(data) {
			next++
		}
		pos = next
	}
	if audioFmt != 1 || sampleRate == 0 || (channels != 1 && channels != 2) || len(pcm) == 0 {
		return nil, 0, false
	}
	switch bitsPerSample {
	case 16:
		if channels == 1 {
			n := len(pcm) &^ 1
			out := make([]byte, n)
			copy(out, pcm[:n])
			return out, int(sampleRate), true
		}
		frames := len(pcm) / 4
		out := make([]byte, frames*2)
		for i := 0; i < frames; i++ {
			l := int(int16(binary.LittleEndian.Uint16(pcm[i*4 : i*4+2])))
			r := int(int16(binary.LittleEndian.Uint16(pcm[i*4+2 : i*4+4])))
			avg := int16((l + r) / 2)
			binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(avg))
		}
		return out, int(sampleRate), true
	case 8:
		frames := len(pcm) / int(channels)
		out := make([]byte, frames*2)
		for i := 0; i < frames; i++ {
			var v int
			if channels == 1 {
				v = (int(pcm[i]) - 128) * 256
			} else {
				v = ((int(pcm[i*2]) - 128) + (int(pcm[i*2+1]) - 128)) * 128
			}
			binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(clampInt(v, -32768, 32767))))
		}
		return out, int(sampleRate), true
	default:
		return nil, 0, false
	}
}

// resamplePCMForSpeed resamples mono s16le PCM to target playback speed (e.g.
// 1.0, 1.5, 2.0) and optional rate conversion using linear interpolation.
func resamplePCMForSpeed(pcm []byte, inRate, outRate int, speed float64) []byte {
	n := len(pcm) &^ 1
	if n < 2 || inRate <= 0 || outRate <= 0 {
		return nil
	}
	speed = normalizeVoiceSpeed(speed)
	inSamples := n / 2
	step := (float64(inRate) / float64(outRate)) * speed
	if step <= 0 {
		step = 1.0
	}
	outSamples := max(1, int(math.Floor(float64(inSamples)/step)))
	out := make([]byte, outSamples*2)
	for i := 0; i < outSamples; i++ {
		srcPos := float64(i) * step
		idx := int(srcPos)
		if idx >= inSamples {
			idx = inSamples - 1
		}
		frac := srcPos - float64(idx)
		s0 := float64(int16(binary.LittleEndian.Uint16(pcm[idx*2 : idx*2+2])))
		s1 := s0
		if idx+1 < inSamples {
			s1 = float64(int16(binary.LittleEndian.Uint16(pcm[(idx+1)*2 : (idx+1)*2+2])))
		}
		val := int(math.Round(s0 + (s1-s0)*frac))
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(clampInt(val, -32768, 32767))))
	}
	return out
}

// decodeVoiceWaveformPeaks extracts normalized 0..100 audio amplitude peaks
// into `buckets` (default 23) using pure-Go WAV decode or FFmpeg 8kHz mono PCM.
func decodeVoiceWaveformPeaks(ctx context.Context, data []byte, buckets int) []int {
	if len(data) == 0 {
		return nil
	}
	if buckets <= 0 {
		buckets = inlineVoiceWaveBuckets
	}
	var pcm []byte
	if wavPCM, _, ok := extractWAVMonoS16(data); ok && len(wavPCM) > 0 {
		pcm = wavPCM
	} else if exe, err := findFFmpeg(); err == nil {
		decCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		cmd := mediaCommand(decCtx, exe,
			"-nostdin", "-hide_banner", "-loglevel", "error",
			"-protocol_whitelist", "pipe", "-i", "pipe:0",
			"-map", "0:a:0", "-vn", "-ac", "1", "-ar", strconv.Itoa(inlineVoiceWaveDecodeRate),
			"-f", "s16le", "pipe:1",
		)
		cmd.Stdin = bytes.NewReader(data)
		out := &limitedBuffer{limit: 4 << 20}
		cmd.Stdout = out
		if startManagedCmd(cmd) == nil {
			if finishManagedCmd(cmd) == nil {
				if b := out.Bytes(); len(b) > 0 {
					pcm = b
				}
			}
		}
	}
	if len(pcm) < 2 {
		return nil
	}
	raw := computeWaveform(pcm, buckets)
	peaks := make([]int, len(raw))
	for i, v := range raw {
		peaks[i] = int(v)
	}
	return peaks
}

// decodeAudioWithSpeed decodes audio bytes to 48kHz mono s16le via FFmpeg with
// optional seek (-ss) and tempo (-af atempo=<speed>), streaming into speaker.
func decodeAudioWithSpeed(ctx context.Context, data []byte, startAt time.Duration, speed float64, tr *transport) error {
	speed = normalizeVoiceSpeed(speed)
	speaker, err := openPCM(false, inlineVoicePlayRate)
	if err != nil {
		return err
	}
	defer speaker.close()

	// Fast pure-Go path for WAV payloads (works even when FFmpeg is absent).
	if wavPCM, sr, ok := extractWAVMonoS16(data); ok && len(wavPCM) > 0 {
		startByte := int(pcmMaxBytes(startAt, sr))
		if startByte < 0 {
			startByte = 0
		}
		if startByte >= len(wavPCM) {
			return nil
		}
		sliced := wavPCM[startByte:]
		resampled := resamplePCMForSpeed(sliced, sr, inlineVoicePlayRate, speed)
		if len(resampled) == 0 {
			return nil
		}
		return speaker.play(ctx, bytes.NewReader(resampled), tr, false)
	}

	exe, err := findFFmpeg()
	if err != nil {
		return err
	}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error", "-protocol_whitelist", "pipe", "-i", "pipe:0"}
	if startAt > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startAt.Seconds()))
	}
	args = append(args, "-map", "0:a:0", "-vn")
	if speed != 1.0 {
		args = append(args, "-af", fmt.Sprintf("atempo=%.2f", speed))
	}
	args = append(args, "-ac", "1", "-ar", strconv.Itoa(inlineVoicePlayRate), "-f", "s16le", "pipe:1")

	cmdCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := mediaCommand(cmdCtx, exe, args...)
	cmd.Stdin = bytes.NewReader(data)
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = startManagedCmd(cmd); err != nil {
		_ = out.Close()
		return err
	}
	playErr := speaker.play(cmdCtx, out, tr, false)
	_ = out.Close()
	if playErr != nil || cmdCtx.Err() != nil {
		stop()
		_ = killMediaCmd(cmd)
	}
	waitErr := finishManagedCmd(cmd)
	if playErr != nil {
		return playErr
	}
	if waitErr != nil && cmdCtx.Err() == nil {
		if msg := stderr.String(); msg != "" {
			return fmt.Errorf("%w: %s", waitErr, msg)
		}
		return waitErr
	}
	return nil
}

func (c *inlineVoiceController) reset() {
	if c == nil {
		return
	}
	c.mu.Lock()
	cancel := c.cancel
	c.cancel = nil
	c.gen++
	c.msgID = ""
	c.url = ""
	c.state = inlineVoiceIdle
	c.speed = 1.0
	c.basePos = 0
	c.position = 0
	c.duration = 0
	c.simStarted = time.Time{}
	c.simActive = false
	c.errMsg = ""
	c.tr = nil
	c.scrubbing = false
	c.scrubMoved = false
	c.legacyDirty = false
	clear(c.positions)
	clear(c.waveforms)
	clear(c.wavePending)
	clear(c.audioCache)
	c.audioOrder = nil
	c.audioBytes = 0
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	voicePlayback = voiceCardPlayback{}
}

func (c *inlineVoiceController) registerTestAudio(url string, data []byte) {
	if c == nil || url == "" || len(data) == 0 {
		return
	}
	c.mu.Lock()
	c.putAudioLocked(url, bytes.Clone(data))
	c.mu.Unlock()
}

func (c *inlineVoiceController) putAudioLocked(url string, data []byte) {
	if url == "" || len(data) == 0 || int64(len(data)) > inlineVoiceCacheMaxBytes {
		return
	}
	if prev, ok := c.audioCache[url]; ok {
		c.audioBytes -= int64(len(prev))
		delete(c.audioCache, url)
	}
	for len(c.audioOrder) > 0 && (len(c.audioCache) >= inlineVoiceCacheMaxItems || c.audioBytes+int64(len(data)) > inlineVoiceCacheMaxBytes) {
		oldest := c.audioOrder[0]
		c.audioOrder = c.audioOrder[1:]
		if b, ok := c.audioCache[oldest]; ok {
			c.audioBytes -= int64(len(b))
			delete(c.audioCache, oldest)
		}
	}
	c.audioCache[url] = data
	c.audioOrder = append(c.audioOrder, url)
	c.audioBytes += int64(len(data))
}

func (c *inlineVoiceController) putPositionLocked(mid string, pos time.Duration) {
	if mid == "" {
		return
	}
	if len(c.positions) >= inlineVoicePosCacheLimit {
		clear(c.positions)
	}
	c.positions[mid] = pos
}

func (c *inlineVoiceController) putWaveformLocked(key string, peaks []int) {
	if key == "" || len(peaks) == 0 {
		return
	}
	if len(c.waveforms) >= inlineVoiceWaveCacheLimit {
		clear(c.waveforms)
	}
	c.waveforms[key] = peaks
}

func (c *inlineVoiceController) waveformFor(mid, link string) []int {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if mid != "" {
		if wf := c.waveforms[mid]; len(wf) > 0 {
			return wf
		}
	}
	if link != "" {
		if wf := c.waveforms[link]; len(wf) > 0 {
			return wf
		}
	}
	return nil
}

func (c *inlineVoiceController) requestWaveformAsync(mid, link string) {
	if c == nil || link == "" || !mediaURL(link) {
		return
	}
	c.mu.Lock()
	if len(c.waveforms[mid]) > 0 || len(c.waveforms[link]) > 0 || c.wavePending[link] {
		c.mu.Unlock()
		return
	}
	cached := c.audioCache[link]
	fetchFn := c.fetchAudioFn
	// Avoid spawning network fetches in offline tests without online worker or custom fetchFn.
	if cached == nil && fetchFn == nil && (online == nil || online.ctx == nil) {
		c.mu.Unlock()
		return
	}
	c.wavePending[link] = true
	c.mu.Unlock()

	parent := context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.wavePending, link)
			c.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(parent, 12*time.Second)
		defer cancel()
		raw := cached
		if raw == nil {
			var err error
			if fetchFn != nil {
				raw, err = fetchFn(ctx, link)
			} else {
				raw, err = fetchVoiceBytes(ctx, link)
			}
			if err != nil || len(raw) == 0 {
				return
			}
			c.mu.Lock()
			c.putAudioLocked(link, raw)
			c.mu.Unlock()
		}
		peaks := decodeVoiceWaveformPeaks(ctx, raw, inlineVoiceWaveBuckets)
		if len(peaks) > 0 {
			c.mu.Lock()
			if mid != "" {
				c.putWaveformLocked(mid, peaks)
			}
			c.putWaveformLocked(link, peaks)
			c.mu.Unlock()
			wakeUI()
		}
	}()
}

func fetchVoiceBytes(ctx context.Context, link string) ([]byte, error) {
	body, _, err := openSafeMediaStream(ctx, http.DefaultClient, link, maxVoiceEncodedBytes*4)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, maxVoiceEncodedBytes*4+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || int64(len(raw)) > maxVoiceEncodedBytes*4 {
		return nil, errors.New("invalid voice payload size")
	}
	return raw, nil
}

func voiceDurationFromCard(card inbox.Card) time.Duration {
	ms := card.DurationMS
	if ms <= 0 && card.Voice != nil {
		ms = card.Voice.DurationMS
	}
	if ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

func voiceURLFromCard(card inbox.Card) string {
	if card.URL != "" {
		return card.URL
	}
	if card.Voice != nil {
		return card.Voice.URL
	}
	return ""
}

func (c *inlineVoiceController) computeLivePosLocked(now time.Time) time.Duration {
	pos := c.position
	if c.state == inlineVoicePlaying {
		if c.tr != nil && c.tr.audioActive.Load() {
			played := time.Duration(c.tr.audioPlayedNS.Load())
			pos = c.basePos + time.Duration(float64(played)*c.speed)
		} else if c.simActive && !c.simStarted.IsZero() {
			elapsed := now.Sub(c.simStarted)
			if elapsed > 0 {
				pos = c.basePos + time.Duration(float64(elapsed)*c.speed)
			}
		}
		if c.duration > 0 && pos > c.duration {
			pos = c.duration
		}
	}
	return pos
}

// syncLegacyLocked mirrors inlineVoice state into the legacy voicePlayback
// global. MUST only be called on the SDL main thread (never from background
// goroutines) to keep voicePlayback race-free.
func (c *inlineVoiceController) syncLegacyLocked(now time.Time) {
	pos := c.computeLivePosLocked(now)
	frac := 0.0
	if c.duration > 0 {
		frac = math.Max(0, math.Min(1, float64(pos)/float64(c.duration)))
	}
	c.legacyDirty = false
	voicePlayback = voiceCardPlayback{
		msgID:    c.msgID,
		playing:  c.state == inlineVoicePlaying || c.state == inlineVoiceLoading,
		progress: frac,
		started:  now,
	}
}

func (c *inlineVoiceController) snapshot(mid string, fallbackDur time.Duration, now time.Time) inlineVoiceSnapshot {
	if c == nil {
		return inlineVoiceSnapshot{speed: 1.0, duration: fallbackDur}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.msgID == mid && mid != "" {
		dur := c.duration
		if dur <= 0 {
			dur = fallbackDur
		}
		pos := c.computeLivePosLocked(now)
		if c.scrubbing && c.scrubMsg.ID != "" && messageStateKey(c.scrubMsg) == mid && dur > 0 {
			pos = time.Duration(c.scrubFrac * float64(dur))
		}
		frac := 0.0
		if dur > 0 {
			frac = math.Max(0, math.Min(1, float64(pos)/float64(dur)))
		}
		return inlineVoiceSnapshot{
			msgID:    mid,
			state:    c.state,
			progress: frac,
			position: pos,
			duration: dur,
			speed:    normalizeVoiceSpeed(c.speed),
			errMsg:   c.errMsg,
		}
	}
	savedPos := c.positions[mid]
	frac := 0.0
	if fallbackDur > 0 && savedPos > 0 {
		frac = math.Max(0, math.Min(1, float64(savedPos)/float64(fallbackDur)))
	}
	st := inlineVoiceIdle
	if savedPos > 0 {
		st = inlineVoicePaused
	}
	return inlineVoiceSnapshot{
		msgID:    mid,
		state:    st,
		progress: frac,
		position: savedPos,
		duration: fallbackDur,
		speed:    normalizeVoiceSpeed(c.speed),
	}
}

func (c *inlineVoiceController) startPlaybackLocked(mid, link string, startPos, dur time.Duration, now time.Time) {
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	c.gen++
	gen := c.gen
	c.msgID = mid
	c.url = link
	c.duration = dur
	if startPos < 0 {
		startPos = 0
	}
	if dur > 0 && startPos >= dur {
		startPos = 0
	}
	c.basePos = startPos
	c.position = startPos
	c.errMsg = ""
	speed := normalizeVoiceSpeed(c.speed)
	c.speed = speed

	cached := c.audioCache[link]
	fetchFn := c.fetchAudioFn
	canRealAudio := renderer != 0 && (cached != nil || fetchFn != nil || (online != nil && online.ctx != nil))
	if !canRealAudio {
		// Headless / offline test mode: run smooth wall-clock timer scaled by playback speed.
		c.state = inlineVoicePlaying
		c.simActive = true
		c.simStarted = now
		c.tr = nil
		c.syncLegacyLocked(now)
		return
	}

	parent := context.Background()
	if online != nil && online.ctx != nil {
		parent = online.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel
	tr := &transport{}
	tr.setDuration(dur)
	c.tr = tr
	c.simActive = false
	if cached != nil {
		c.state = inlineVoicePlaying
	} else {
		c.state = inlineVoiceLoading
	}
	c.syncLegacyLocked(now)

	go func() {
		raw := cached
		if raw == nil {
			var err error
			if fetchFn != nil {
				raw, err = fetchFn(ctx, link)
			} else {
				raw, err = fetchVoiceBytes(ctx, link)
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				c.mu.Lock()
				if c.gen == gen {
					// If offline/unreachable during playback, fall back to visual timer if duration > 0.
					if c.duration > 0 {
						c.state = inlineVoicePlaying
						c.simActive = true
						c.simStarted = time.Now()
						c.tr = nil
						c.legacyDirty = true
					} else {
						c.state = inlineVoiceError
						c.errMsg = "Không tải được âm thanh"
						c.legacyDirty = true
					}
				}
				c.mu.Unlock()
				wakeUI()
				return
			}
			c.mu.Lock()
			c.putAudioLocked(link, raw)
			if probed := probeAudioDuration(raw); probed > 0 && c.gen == gen {
				c.duration = probed
				tr.setDuration(probed)
			}
			c.mu.Unlock()
		}

		// Extract real waveform peaks once per message/URL if not yet decoded.
		if c.waveformFor(mid, link) == nil {
			if peaks := decodeVoiceWaveformPeaks(ctx, raw, inlineVoiceWaveBuckets); len(peaks) > 0 {
				c.mu.Lock()
				c.putWaveformLocked(mid, peaks)
				c.putWaveformLocked(link, peaks)
				c.mu.Unlock()
				wakeUI()
			}
		}

		c.mu.Lock()
		if c.gen != gen {
			c.mu.Unlock()
			return
		}
		c.state = inlineVoicePlaying
		c.simActive = false
		c.legacyDirty = true
		c.mu.Unlock()
		wakeUI()

		err := decodeAudioWithSpeed(ctx, raw, startPos, speed, tr)
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		if c.gen == gen {
			if err != nil {
				// Graceful fallback when speaker/FFmpeg isn't available on host.
				if c.duration > 0 {
					c.basePos = c.computeLivePosLocked(time.Now())
					c.position = c.basePos
					c.state = inlineVoicePlaying
					c.simActive = true
					c.simStarted = time.Now()
					c.tr = nil
				} else {
					c.state = inlineVoiceError
					c.errMsg = clipErrorMessage(err)
				}
			} else {
				c.state = inlineVoiceEnded
				c.position = c.duration
				c.basePos = c.duration
				c.putPositionLocked(mid, 0)
				c.simActive = false
			}
			c.legacyDirty = true
		}
		c.mu.Unlock()
		wakeUI()
	}()
}

func (c *inlineVoiceController) toggle(m inbox.Message, card inbox.Card) bool {
	link := voiceURLFromCard(card)
	if !mediaURL(link) {
		notice("Tin nhắn thoại chưa khả dụng")
		return false
	}
	mid := messageStateKey(m)
	dur := voiceDurationFromCard(card)
	now := time.Now()

	c.mu.Lock()
	// Sync if test code cleared legacy voicePlayback directly.
	if voicePlayback.msgID == "" && !voicePlayback.playing && c.msgID != "" && c.state != inlineVoiceIdle {
		if c.cancel != nil {
			c.cancel()
			c.cancel = nil
		}
		c.gen++
		c.msgID = ""
		c.state = inlineVoiceIdle
		c.simActive = false
		c.tr = nil
	}
	if c.msgID == mid {
		switch c.state {
		case inlineVoicePlaying, inlineVoiceLoading:
			pos := c.computeLivePosLocked(now)
			c.position = pos
			c.basePos = pos
			c.putPositionLocked(mid, pos)
			c.state = inlineVoicePaused
			c.simActive = false
			if c.tr != nil {
				c.tr.setPaused(true)
			}
			c.syncLegacyLocked(now)
			c.mu.Unlock()
			wakeUI()
			return true
		case inlineVoicePaused:
			if c.tr != nil && c.cancel != nil {
				c.tr.setPaused(false)
				c.state = inlineVoicePlaying
				c.syncLegacyLocked(now)
			} else {
				c.startPlaybackLocked(mid, link, c.position, dur, now)
			}
			c.mu.Unlock()
			wakeUI()
			return true
		case inlineVoiceEnded:
			c.putPositionLocked(mid, 0)
			c.startPlaybackLocked(mid, link, 0, dur, now)
			c.mu.Unlock()
			wakeUI()
			return true
		}
	}
	// Switching to a different voice card: save previous card's paused position (single-active!).
	if c.msgID != "" && c.msgID != mid {
		prevPos := c.computeLivePosLocked(now)
		if c.state == inlineVoiceEnded {
			prevPos = 0
		}
		c.putPositionLocked(c.msgID, prevPos)
	}
	startPos := c.positions[mid]
	c.startPlaybackLocked(mid, link, startPos, dur, now)
	c.mu.Unlock()
	wakeUI()
	return true
}

func (c *inlineVoiceController) seekFraction(m inbox.Message, card inbox.Card, frac float64) bool {
	link := voiceURLFromCard(card)
	mid := messageStateKey(m)
	if mid == "" {
		return false
	}
	frac = math.Max(0, math.Min(1, frac))
	dur := voiceDurationFromCard(card)
	now := time.Now()

	c.mu.Lock()
	if c.msgID == mid && c.duration > 0 {
		dur = c.duration
	}
	pos := time.Duration(frac * float64(dur))
	c.putPositionLocked(mid, pos)
	if c.msgID == mid && c.state == inlineVoicePlaying && mediaURL(link) {
		c.startPlaybackLocked(mid, link, pos, dur, now)
	} else {
		if c.msgID != mid {
			// Save previous active card if any, pause it, and bind seek target cleanly.
			if c.msgID != "" {
				c.putPositionLocked(c.msgID, c.computeLivePosLocked(now))
			}
			if c.cancel != nil {
				c.cancel()
				c.cancel = nil
			}
			c.gen++
			c.msgID = mid
			c.url = link
			c.duration = dur
			c.state = inlineVoicePaused
			c.simActive = false
			c.tr = nil
		} else if c.state == inlineVoiceEnded {
			c.state = inlineVoicePaused
		}
		c.basePos = pos
		c.position = pos
		c.duration = dur
		c.syncLegacyLocked(now)
		voicePlayback.progress = frac
	}
	c.mu.Unlock()
	wakeUI()
	return true
}

func (c *inlineVoiceController) cycleSpeed(m inbox.Message, card inbox.Card) float64 {
	mid := messageStateKey(m)
	link := voiceURLFromCard(card)
	dur := voiceDurationFromCard(card)
	now := time.Now()

	c.mu.Lock()
	next := nextVoiceSpeed(c.speed)
	c.speed = next
	if c.msgID == mid && c.state == inlineVoicePlaying && mediaURL(link) {
		curPos := c.computeLivePosLocked(now)
		if c.duration > 0 {
			dur = c.duration
		}
		c.startPlaybackLocked(mid, link, curPos, dur, now)
	}
	c.mu.Unlock()
	wakeUI()
	return next
}

func (c *inlineVoiceController) startScrub(m inbox.Message, card inbox.Card, waveRect rect, mx int) bool {
	frac := 0.0
	if waveRect.W > 0 {
		frac = math.Max(0, math.Min(1, float64(mx-int(waveRect.X))/float64(waveRect.W)))
	}
	c.mu.Lock()
	c.scrubbing = true
	c.scrubMoved = false
	c.scrubMsg = m
	c.scrubCard = card
	c.scrubRect = waveRect
	c.scrubFrac = frac
	c.mu.Unlock()
	return c.seekFraction(m, card, frac)
}

func (c *inlineVoiceController) scrubMotion(mx, my int) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	if !c.scrubbing || c.scrubRect.W <= 0 {
		c.mu.Unlock()
		return false
	}
	frac := math.Max(0, math.Min(1, float64(mx-int(c.scrubRect.X))/float64(c.scrubRect.W)))
	c.scrubFrac = frac
	c.scrubMoved = true
	mid := messageStateKey(c.scrubMsg)
	if c.msgID == mid && c.duration > 0 {
		pos := time.Duration(frac * float64(c.duration))
		c.position = pos
		c.basePos = pos
		c.putPositionLocked(mid, pos)
	}
	voicePlayback.msgID = mid
	voicePlayback.progress = frac
	c.mu.Unlock()
	return true
}

func (c *inlineVoiceController) scrubEnd() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	if !c.scrubbing {
		c.mu.Unlock()
		return false
	}
	moved := c.scrubMoved
	m := c.scrubMsg
	card := c.scrubCard
	frac := c.scrubFrac
	c.scrubbing = false
	c.scrubMoved = false
	c.mu.Unlock()
	if moved {
		c.seekFraction(m, card, frac)
	}
	return true
}

func (c *inlineVoiceController) isAnimating() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state == inlineVoicePlaying || c.state == inlineVoiceLoading
}

// tickInlineVoice advances live inline voice playback state and updates the
// playhead clock; returns true only while actively playing/loading or when a
// background playback state transition needs a final legacy sync + repaint.
func tickInlineVoice(now time.Time) bool {
	if inlineVoice == nil {
		return false
	}
	inlineVoice.mu.Lock()
	defer inlineVoice.mu.Unlock()
	if inlineVoice.state != inlineVoicePlaying && inlineVoice.state != inlineVoiceLoading {
		if inlineVoice.legacyDirty {
			inlineVoice.syncLegacyLocked(now)
			return true
		}
		return false
	}
	pos := inlineVoice.computeLivePosLocked(now)
	inlineVoice.position = pos
	if inlineVoice.state == inlineVoicePlaying && inlineVoice.duration > 0 && pos >= inlineVoice.duration && inlineVoice.simActive {
		inlineVoice.state = inlineVoiceEnded
		inlineVoice.position = inlineVoice.duration
		inlineVoice.basePos = inlineVoice.duration
		inlineVoice.simActive = false
		inlineVoice.putPositionLocked(inlineVoice.msgID, 0)
		inlineVoice.syncLegacyLocked(now)
		return true
	}
	inlineVoice.syncLegacyLocked(now)
	return true
}

func voiceScrubMotion(x, y int) bool {
	return inlineVoice.scrubMotion(x, y)
}

func voiceScrubEnd() bool {
	return inlineVoice.scrubEnd()
}

func cycleInlineVoiceSpeed(m inbox.Message, card inbox.Card) float64 {
	return inlineVoice.cycleSpeed(m, card)
}

// --- Real Zalo PC Call Tone Engine, Incoming Ringtone, Speaker Test & Live Mic Meter ---

var callToneState struct {
	transitionMu sync.Mutex
	mu           sync.Mutex
	cancel       context.CancelFunc
	done         chan struct{}
	active       atomic.Bool
	kind         atomic.Int32
	lastTone     atomic.Int32
	gen          atomic.Uint64
	starts       atomic.Int64
	stops        atomic.Int64
	testHook     func(kind callToneKind, active bool)
}

var incomingRingtone struct {
	mu       sync.Mutex
	active   atomic.Bool
	callID   atomic.Int64
	starts   atomic.Int64
	stops    atomic.Int64
	testHook func(callID int, active bool)
}

var speakerTestState struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	gen    atomic.Uint64
}

var (
	speakerTestBusy  atomic.Bool
	speakerTestCount atomic.Int64
	speakerTestHook  func() error
)

var micTestState struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	active  atomic.Bool
	level   atomic.Int32
	lastErr string
}

func isHeadlessAudioEnv() bool {
	if os.Getenv("TEST_GPU") == "1" {
		return true
	}
	if strings.EqualFold(os.Getenv("SDL_AUDIODRIVER"), "dummy") || strings.EqualFold(os.Getenv("SDL_VIDEODRIVER"), "dummy") {
		return true
	}
	return false
}

// playDecodedSoundOnDevice plays a decoded stereo/mono s16le sound on an opened SDL device,
// seamlessly looping with low-water refill when loop=true, or playing once cleanly when loop=false.
func playDecodedSoundOnDevice(ctx context.Context, dev *pcmDevice, snd *decodedSound, loop bool) {
	if dev == nil || snd == nil || len(snd.pcm) == 0 || snd.rate <= 0 || snd.channels == 0 {
		return
	}
	pcm := snd.pcm
	if api.QueueAudio != nil {
		_ = api.QueueAudio(dev.id, &pcm[0], uint32(len(pcm)))
		runtime.KeepAlive(pcm)
	}
	dev.pause(false)

	dur := snd.duration
	if dur < 100*time.Millisecond {
		dur = 100 * time.Millisecond
	}

	if loop {
		if api.GetQueuedAudioSize != nil && api.QueueAudio != nil {
			bytesPerSec := uint32(snd.rate) * uint32(snd.channels) * 2
			lowWater := uint32(len(pcm)) / 2
			if halfSec := bytesPerSec / 2; halfSec > 0 && lowWater > halfSec {
				lowWater = halfSec
			}
			ticker := time.NewTicker(40 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if api.GetQueuedAudioSize(dev.id) <= lowWater {
						_ = api.QueueAudio(dev.id, &pcm[0], uint32(len(pcm)))
						runtime.KeepAlive(pcm)
					}
				}
			}
		}
		for {
			timer := time.NewTimer(dur)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				if api.QueueAudio != nil {
					_ = api.QueueAudio(dev.id, &pcm[0], uint32(len(pcm)))
					runtime.KeepAlive(pcm)
				}
			}
		}
	}

	timer := time.NewTimer(dur + 40*time.Millisecond)
	select {
	case <-ctx.Done():
		timer.Stop()
		return
	case <-timer.C:
	}
	if api.GetQueuedAudioSize != nil {
		drainDeadline := time.Now().Add(200 * time.Millisecond)
		for api.GetQueuedAudioSize(dev.id) > 0 && time.Now().Before(drainDeadline) {
			t := time.NewTimer(20 * time.Millisecond)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}
}

func stopCallToneLocked() {
	callToneState.mu.Lock()
	wasActive := callToneState.active.Swap(false)
	prevKind := callToneKind(callToneState.kind.Swap(int32(ToneNone)))
	callToneState.gen.Add(1)
	cancel := callToneState.cancel
	done := callToneState.done
	callToneState.cancel = nil
	callToneState.done = nil
	hook := callToneState.testHook
	if wasActive {
		callToneState.stops.Add(1)
	}
	callToneState.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(200 * time.Millisecond):
		}
	}
	if wasActive && hook != nil {
		hook(prevKind, false)
	}
}

func clearIncomingRingtoneFlag() {
	incomingRingtone.mu.Lock()
	wasActive := incomingRingtone.active.Swap(false)
	cid := int(incomingRingtone.callID.Swap(0))
	hook := incomingRingtone.testHook
	if wasActive {
		incomingRingtone.stops.Add(1)
	}
	incomingRingtone.mu.Unlock()
	if wasActive && hook != nil {
		hook(cid, false)
	}
}

// startCallTone plays one of the 6 authentic Real Zalo PC call state tones:
// ToneConnecting, ToneRingback, ToneRingtone, ToneDisconnect loop seamlessly;
// ToneBusy and ToneEndCall play once. Any previous call tone is stopped cleanly first.
func startCallTone(kind callToneKind) {
	if kind == ToneNone || kind.assetPath() == "" {
		stopCallTone()
		return
	}
	callToneState.transitionMu.Lock()
	defer callToneState.transitionMu.Unlock()

	// Idempotent deduplication for looping tones (matches ZaloCall.exe).
	if kind.loops() && callToneState.active.Load() && callToneKind(callToneState.kind.Load()) == kind {
		return
	}

	stopCallToneLocked()
	if kind != ToneRingtone {
		clearIncomingRingtoneFlag()
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	gen := callToneState.gen.Add(1)

	callToneState.mu.Lock()
	callToneState.cancel = cancel
	callToneState.done = done
	callToneState.kind.Store(int32(kind))
	callToneState.lastTone.Store(int32(kind))
	callToneState.active.Store(true)
	callToneState.starts.Add(1)
	hook := callToneState.testHook
	callToneState.mu.Unlock()

	if hook != nil {
		hook(kind, true)
		if !kind.loops() {
			if callToneState.gen.Load() == gen {
				callToneState.active.Store(false)
				callToneState.kind.Store(int32(ToneNone))
			}
		}
		close(done)
		return
	}
	// Never open physical OS speakers or spin audio threads during dummy/headless test runs.
	if isHeadlessAudioEnv() {
		_, _ = loadCallToneSound(kind)
		if !kind.loops() {
			if callToneState.gen.Load() == gen {
				callToneState.active.Store(false)
				callToneState.kind.Store(int32(ToneNone))
			}
		}
		close(done)
		return
	}

	go func() {
		defer close(done)
		defer func() {
			if callToneState.gen.Load() == gen {
				callToneState.active.Store(false)
				callToneState.kind.Store(int32(ToneNone))
			}
		}()
		snd, err := loadCallToneSound(kind)
		if err != nil || snd == nil || len(snd.pcm) == 0 {
			return
		}
		if ctx.Err() != nil {
			return
		}
		dev, err := openPCMChannels(false, snd.rate, snd.channels)
		if err != nil || dev == nil {
			return
		}
		defer dev.close()
		playDecodedSoundOnDevice(ctx, dev, snd, kind.loops())
	}()
}

// stopCallTone immediately stops any active call tone (including incoming ringtone).
func stopCallTone() {
	callToneState.transitionMu.Lock()
	stopCallToneLocked()
	callToneState.transitionMu.Unlock()
	clearIncomingRingtoneFlag()
}

// activeCallTone reports the currently active call tone (or ToneNone if silent).
func activeCallTone() callToneKind {
	if !callToneState.active.Load() {
		return ToneNone
	}
	return callToneKind(callToneState.kind.Load())
}

func startIncomingRingtone(callID int) {
	incomingRingtone.mu.Lock()
	if incomingRingtone.active.Load() && int(incomingRingtone.callID.Load()) == callID {
		incomingRingtone.mu.Unlock()
		return
	}
	incomingRingtone.callID.Store(int64(callID))
	incomingRingtone.active.Store(true)
	incomingRingtone.starts.Add(1)
	hook := incomingRingtone.testHook
	incomingRingtone.mu.Unlock()

	if hook != nil {
		hook(callID, true)
		return
	}
	startCallTone(ToneRingtone)
}

func stopIncomingRingtone() {
	clearIncomingRingtoneFlag()
	callToneState.transitionMu.Lock()
	if activeCallTone() == ToneRingtone {
		stopCallToneLocked()
	}
	callToneState.transitionMu.Unlock()
}

func incomingRingtoneActive() bool {
	return incomingRingtone.active.Load() || activeCallTone() == ToneRingtone
}

func stopSpeakerTestSound() {
	speakerTestState.mu.Lock()
	cancel := speakerTestState.cancel
	done := speakerTestState.done
	speakerTestState.cancel = nil
	speakerTestState.done = nil
	speakerTestState.gen.Add(1)
	speakerTestBusy.Store(false)
	speakerTestState.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// playSpeakerTestSound plays one shot of the authentic Real Zalo PC ringtone
// (zalo_ringtone.mp3) on deviceID (or selectedAudio().Speaker when deviceID is empty),
// matching ZaloCall.exe ZSpeakerSetting::testSpeakerAudioClick.
func playSpeakerTestSound(deviceID string) error {
	speakerTestCount.Add(1)
	if speakerTestHook != nil {
		return speakerTestHook()
	}
	if isHeadlessAudioEnv() {
		_, err := loadCallToneSound(ToneRingtone)
		return err
	}

	stopSpeakerTestSound()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	gen := speakerTestState.gen.Add(1)

	speakerTestState.mu.Lock()
	speakerTestState.cancel = cancel
	speakerTestState.done = done
	speakerTestBusy.Store(true)
	speakerTestState.mu.Unlock()

	go func() {
		defer close(done)
		defer func() {
			if speakerTestState.gen.Load() == gen {
				speakerTestBusy.Store(false)
			}
		}()
		snd, err := loadCallToneSound(ToneRingtone)
		if err != nil || snd == nil || len(snd.pcm) == 0 {
			return
		}
		if ctx.Err() != nil {
			return
		}
		dev, err := openPCMChannelsForDevice(deviceID, false, snd.rate, snd.channels)
		if err != nil || dev == nil {
			return
		}
		defer dev.close()
		playDecodedSoundOnDevice(ctx, dev, snd, false)
	}()
	return nil
}

func playSpeakerTestTone() error {
	return playSpeakerTestSound("")
}

func startMicTest() error {
	stopMicTest()
	micTestState.mu.Lock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	micTestState.cancel = cancel
	micTestState.done = done
	micTestState.lastErr = ""
	micTestState.level.Store(0)
	micTestState.active.Store(true)
	micTestState.mu.Unlock()

	if isHeadlessAudioEnv() {
		close(done)
		return nil
	}

	go func() {
		defer close(done)
		defer micTestState.active.Store(false)
		dev, err := openPCM(true, 16000)
		if err != nil {
			micTestState.mu.Lock()
			micTestState.lastErr = classifyCallDeviceError(err, false)
			micTestState.mu.Unlock()
			wakeUI()
			return
		}
		defer dev.close()
		_ = dev.capture(ctx, io.Discard, nil, 0, nil, &micTestState.level)
	}()
	return nil
}

func stopMicTest() {
	micTestState.mu.Lock()
	cancel := micTestState.cancel
	done := micTestState.done
	micTestState.cancel = nil
	micTestState.done = nil
	micTestState.active.Store(false)
	micTestState.level.Store(0)
	micTestState.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func micTestActive() bool {
	return micTestState.active.Load()
}

func micTestLevel() int32 {
	return micTestState.level.Load()
}

type micTestPanel struct {
	lastLevel int32
	back      func()
}

func openMicTestSheet(back func()) {
	d := newSheet("Kiểm tra micrô", back)
	_ = startMicTest()
	d.panel = &micTestPanel{back: back}
}

func (m *micTestPanel) bounds() (int, int, int, int) {
	w := min(420, max(300, W-32))
	h := 248
	return (W - w) / 2, (H - h) / 2, w, h
}

func (m *micTestPanel) draw(d *deskSheet) {
	p := theme
	x, y, w, h := m.bounds()
	tint(0, 0, W, H, p.scrim.rgb, p.scrim.a)
	box(x-1, y-1, w+2, h+2, sheetModalR+1, p.border)
	box(x, y, w, h, sheetModalR, p.bg)
	fill(x, y+sheetHeaderH, w, 1, p.lightLine)
	if d.goBack != nil {
		ico("Chevron_Left_24_Line", x+22, y+sheetHeaderH/2, 18, p.iconPrimary)
	}
	str(x+44, y+sheetHeaderH/2, 16, d.title, p.fg, 1)
	ico("Close_24_Line", x+w-22, y+sheetHeaderH/2, 18, p.iconPrimary)

	devName := selectedAudio().Microphone
	if devName == "" {
		devName = "Mặc định của hệ thống"
	}
	str(x+20, y+sheetHeaderH+24, 13, "Thiết bị: "+trim(devName, w-108, 13, 1), p.fg, 1)

	lvl := int(micTestLevel())
	if lvl < 0 {
		lvl = 0
	}
	if lvl > 100 {
		lvl = 100
	}
	barX, barY, barW, barH := x+20, y+sheetHeaderH+54, w-40, 18
	box(barX, barY, barW, barH, 9, p.tile)
	fillW := barW * lvl / 100
	if fillW > 0 {
		col := uint32(callWinGreen)
		if lvl > 85 {
			col = callWinAmber
		}
		box(barX, barY, max(8, fillW), barH, 9, col)
	}
	micTestState.mu.Lock()
	errText := micTestState.lastErr
	micTestState.mu.Unlock()
	if errText != "" {
		str(x+20, barY+36, 12, trim(errText, w-40, 12, 0), p.err, 0)
	} else {
		str(x+20, barY+36, 12, fmt.Sprintf("Hãy nói vào micrô để kiểm tra mức âm lượng (%d%%)", lvl), p.sub, 0)
	}

	// Speaker test button + Close button.
	btnY := y + h - 52
	box(x+20, btnY, 172, 34, 6, p.btnTonal)
	center(x+20+86, btnY+17, 13, "Kiểm tra âm thanh loa", p.btnTonalFG, 1)
	box(x+w-108, btnY, 88, 34, 6, p.btnPrimary)
	center(x+w-64, btnY+17, 13, "Xong", p.btnPrimaryFG, 1)
}

func (m *micTestPanel) click(d *deskSheet, mx, my int, right bool) {
	if right {
		return
	}
	x, y, w, h := m.bounds()
	if mx < x || mx >= x+w || my < y || my >= y+h {
		d.close(false)
		return
	}
	if my < y+sheetHeaderH {
		if mx < x+44 && d.goBack != nil {
			d.close(true)
			return
		}
		if mx >= x+w-44 {
			d.close(false)
			return
		}
		return
	}
	btnY := y + h - 52
	if my >= btnY && my <= btnY+34 {
		if mx >= x+20 && mx <= x+192 {
			_ = playSpeakerTestTone()
			notice("Đang phát âm thanh kiểm tra loa")
			return
		}
		if mx >= x+w-108 && mx <= x+w-20 {
			d.close(true)
			return
		}
	}
}

func (m *micTestPanel) scroll(*deskSheet, int) {}
func (m *micTestPanel) key(d *deskSheet, code int, _ bool) bool {
	if code == 27 {
		d.close(true)
		return true
	}
	return false
}
func (m *micTestPanel) onInput(*deskSheet) {}
func (m *micTestPanel) poll(*deskSheet) bool {
	cur := micTestLevel()
	if cur != m.lastLevel {
		m.lastLevel = cur
		return true
	}
	return false
}
func (m *micTestPanel) close() {
	stopMicTest()
}
