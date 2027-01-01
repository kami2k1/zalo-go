package desktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	zalo "github.com/kami2k1/zalo-api"
	"zalo-go/internal/inbox"
)

func mp4Box(kind string, payload []byte) []byte {
	out := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)))
	copy(out[4:8], kind)
	copy(out[8:], payload)
	return out
}

func mp4FullBox(kind string, version byte, flags [3]byte, payload []byte) []byte {
	body := make([]byte, 4+len(payload))
	body[0] = version
	copy(body[1:4], flags[:])
	copy(body[4:], payload)
	return mp4Box(kind, body)
}

func buildSyntheticMVHD(version byte, timescale uint32, duration uint64) []byte {
	if version == 1 {
		body := make([]byte, 28)
		binary.BigEndian.PutUint32(body[16:20], timescale)
		binary.BigEndian.PutUint64(body[20:28], duration)
		return mp4FullBox("mvhd", 1, [3]byte{}, body)
	}
	body := make([]byte, 16)
	binary.BigEndian.PutUint32(body[8:12], timescale)
	binary.BigEndian.PutUint32(body[12:16], uint32(duration))
	return mp4FullBox("mvhd", 0, [3]byte{}, body)
}

func buildSyntheticTKHD(version byte, w, h uint16) []byte {
	if version == 1 {
		body := make([]byte, 92)
		binary.BigEndian.PutUint32(body[84:88], uint32(w)<<16)
		binary.BigEndian.PutUint32(body[88:92], uint32(h)<<16)
		return mp4FullBox("tkhd", 1, [3]byte{}, body)
	}
	body := make([]byte, 80)
	binary.BigEndian.PutUint32(body[72:76], uint32(w)<<16)
	binary.BigEndian.PutUint32(body[76:80], uint32(h)<<16)
	return mp4FullBox("tkhd", 0, [3]byte{}, body)
}

func buildSyntheticHDLR(handler string) []byte {
	body := make([]byte, 20)
	copy(body[4:8], handler)
	return mp4FullBox("hdlr", 0, [3]byte{}, body)
}

func buildSyntheticSTSD(codec string, w, h uint16, extra []byte) []byte {
	entryBody := make([]byte, 28+len(extra))
	binary.BigEndian.PutUint16(entryBody[24:26], w)
	binary.BigEndian.PutUint16(entryBody[26:28], h)
	copy(entryBody[28:], extra)
	entry := mp4Box(codec, entryBody)
	body := make([]byte, 4+len(entry))
	binary.BigEndian.PutUint32(body[0:4], 1)
	copy(body[4:], entry)
	return mp4FullBox("stsd", 0, [3]byte{}, body)
}

func buildSyntheticSTCO(offsets []uint32) []byte {
	body := make([]byte, 4+4*len(offsets))
	binary.BigEndian.PutUint32(body[0:4], uint32(len(offsets)))
	for i, off := range offsets {
		binary.BigEndian.PutUint32(body[4+i*4:8+i*4], off)
	}
	return mp4FullBox("stco", 0, [3]byte{}, body)
}

func buildSyntheticCO64(offsets []uint64) []byte {
	body := make([]byte, 4+8*len(offsets))
	binary.BigEndian.PutUint32(body[0:4], uint32(len(offsets)))
	for i, off := range offsets {
		binary.BigEndian.PutUint64(body[4+i*8:12+i*8], off)
	}
	return mp4FullBox("co64", 0, [3]byte{}, body)
}

func buildSyntheticMP4(videoCodec string, w, h uint16, durMS uint64, withAudio bool, trailingMoov bool, useCO64 bool) []byte {
	ftyp := mp4Box("ftyp", []byte("isom\x00\x00\x02\x00isommp41"))
	mdatPayload := bytes.Repeat([]byte{0x5A}, 64)
	mdat := mp4Box("mdat", mdatPayload)

	// Chunk offset points at mdatPayload start.
	chunkOff := uint64(len(ftyp) + 8)
	var chunkBox []byte
	if useCO64 {
		chunkBox = buildSyntheticCO64([]uint64{chunkOff, chunkOff + 16})
	} else {
		chunkBox = buildSyntheticSTCO([]uint32{uint32(chunkOff), uint32(chunkOff + 16)})
	}

	var stblPayload []byte
	if videoCodec != "" {
		stblPayload = append(stblPayload, buildSyntheticSTSD(videoCodec, w, h, nil)...)
	}
	stblPayload = append(stblPayload, chunkBox...)
	stbl := mp4Box("stbl", stblPayload)
	minf := mp4Box("minf", stbl)
	mdia := mp4Box("mdia", append(buildSyntheticHDLR("vide"), minf...))
	vTrak := mp4Box("trak", append(buildSyntheticTKHD(0, w, h), mdia...))

	var moovPayload []byte
	moovPayload = append(moovPayload, buildSyntheticMVHD(0, 1000, durMS)...)
	if videoCodec != "" || (w > 0 && h > 0) {
		moovPayload = append(moovPayload, vTrak...)
	}
	if withAudio {
		aStbl := mp4Box("stbl", buildSyntheticSTSD("mp4a", 0, 0, nil))
		aMinf := mp4Box("minf", aStbl)
		aMdia := mp4Box("mdia", append(buildSyntheticHDLR("soun"), aMinf...))
		aTrak := mp4Box("trak", append(buildSyntheticTKHD(0, 0, 0), aMdia...))
		moovPayload = append(moovPayload, aTrak...)
	}
	moov := mp4Box("moov", moovPayload)

	var out []byte
	out = append(out, ftyp...)
	if trailingMoov {
		out = append(out, mdat...)
		out = append(out, moov...)
	} else {
		out = append(out, moov...)
		out = append(out, mdat...)
	}
	return out
}

func makeSyntheticPCM(sampleRate int, dur time.Duration, freq float64, amp float64) []byte {
	samples := int(int64(sampleRate) * int64(dur) / int64(time.Second))
	out := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := math.Sin(2*math.Pi*freq*float64(i)/float64(sampleRate)) * amp * 32767
		binary.LittleEndian.PutUint16(out[i*2:], uint16(int16(v)))
	}
	return out
}

func makeSyntheticWAV(sampleRate int, pcm []byte) []byte {
	var buf bytes.Buffer
	byteRate := uint32(sampleRate * 2)
	riffSize := uint32(36 + len(pcm))
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, riffSize)
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, byteRate)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pcm)))
	buf.Write(pcm)
	return buf.Bytes()
}

func generateSyntheticFFmpegMP4(t *testing.T, exe string, durSec string, faststart bool, fragmented bool, withAudio bool) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	args := []string{
		"-hide_banner", "-nostdin", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=" + durSec,
	}
	if withAudio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=660:sample_rate=48000:duration="+durSec)
	}
	args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast", "-g", "24")
	if withAudio {
		args = append(args, "-c:a", "aac", "-b:a", "64k")
	} else {
		args = append(args, "-an")
	}
	tmp := t.TempDir() + "/clip.mp4"
	switch {
	case fragmented:
		args = append(args, "-movflags", "frag_keyframe+empty_moov")
	case faststart:
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, "-y", tmp)
	cmd := mediaCommand(ctx, exe, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg generate mp4 failed: %v (%s)", err, string(out))
	}
	data, err := os.ReadFile(tmp)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMP4ParserBoundsAndErrors(t *testing.T) {
	// 1. Empty payload -> ErrMP4Empty
	if _, err := parseMP4(nil); !errors.Is(err, ErrMP4Empty) {
		t.Fatalf("expected ErrMP4Empty, got %v", err)
	}

	// 2. 64 MiB safe bound -> ErrMP4TooLarge immediately without hanging
	oversized := make([]byte, maxClipBytes+1)
	if _, err := parseMP4(oversized); !errors.Is(err, ErrMP4TooLarge) {
		t.Fatalf("expected ErrMP4TooLarge, got %v", err)
	}
	if info := inspectMovie(oversized); info.duration != 0 || info.width != 0 || info.err == nil {
		t.Fatalf("inspectMovie should reject >64 MiB: %+v", info)
	}

	// 3. Corrupt / truncated / excessive box count never crashes or hangs
	malformed := [][]byte{
		{0, 0, 0},
		{0, 0, 0, 4, 'f', 't', 'y', 'p'}, // length < 8
		{0, 0, 0, 1, 'f', 't', 'y', 'p', 0, 0, 0, 0},                                     // extended header truncated
		{0, 0, 0, 1, 'f', 't', 'y', 'p', 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, // huge uint64 size
		[]byte("not an mp4 file at all"),
		bytes.Repeat([]byte{0, 0, 0, 8, 'f', 'r', 'e', 'e'}, maxMP4Boxes+10), // box count DoS guard
	}
	for i, bad := range malformed {
		if _, err := parseMP4(bad); !errors.Is(err, ErrMP4InvalidContainer) {
			t.Fatalf("case %d: expected ErrMP4InvalidContainer, got %v", i, err)
		}
	}

	// 4. Fragmented MP4 via moof, sidx, and mvex -> ErrMP4Fragmented
	valid := buildSyntheticMP4("avc1", 640, 360, 2500, true, false, false)
	withMoof := append(bytes.Clone(valid), mp4Box("moof", make([]byte, 16))...)
	if info, err := parseMP4(withMoof); !errors.Is(err, ErrMP4Fragmented) || !info.fragmented {
		t.Fatalf("expected ErrMP4Fragmented for moof, got info=%+v err=%v", info, err)
	}
	withSidx := append(bytes.Clone(valid), mp4Box("sidx", make([]byte, 16))...)
	if _, err := parseMP4(withSidx); !errors.Is(err, ErrMP4Fragmented) {
		t.Fatalf("expected ErrMP4Fragmented for sidx, got %v", err)
	}
	// Fragmented init segment with mvex inside moov and no mdat
	fragMoov := mp4Box("moov", append(buildSyntheticMVHD(0, 1000, 1000), mp4Box("mvex", make([]byte, 8))...))
	if _, err := parseMP4(append(mp4Box("ftyp", []byte("iso5\x00\x00\x00\x01")), fragMoov...)); !errors.Is(err, ErrMP4Fragmented) {
		t.Fatalf("expected ErrMP4Fragmented for mvex, got %v", err)
	}

	// 5. Encrypted MP4 -> ErrMP4Encrypted
	enc := buildSyntheticMP4("encv", 640, 360, 2000, false, false, false)
	if _, err := parseMP4(enc); !errors.Is(err, ErrMP4Encrypted) {
		t.Fatalf("expected ErrMP4Encrypted for encv, got %v", err)
	}

	// 6. Unsupported video codec -> ErrMP4UnsupportedCodec with exact codec tag
	badCodec := buildSyntheticMP4("xxxx", 640, 360, 2000, false, false, false)
	_, err := parseMP4(badCodec)
	if !errors.Is(err, ErrMP4UnsupportedCodec) {
		t.Fatalf("expected ErrMP4UnsupportedCodec, got %v", err)
	}
	var mp4Err *mp4Error
	if !errors.As(err, &mp4Err) || mp4Err.Codec != "xxxx" || !strings.Contains(mp4Err.userMessage(), "xxxx") {
		t.Fatalf("expected structured mp4Error with codec xxxx, got %#v", mp4Err)
	}

	// 7. Audio-only M4A -> ErrMP4NoVideoTrack, but inspectMovie still reads duration + hasAudio
	audioOnly := buildSyntheticMP4("", 0, 0, 4200, true, false, false)
	info, err := parseMP4(audioOnly)
	if !errors.Is(err, ErrMP4NoVideoTrack) || info.duration != 4200 || !info.hasAudio || info.audioCodec != "mp4a" {
		t.Fatalf("unexpected audio-only parse: info=%+v err=%v", info, err)
	}

	// 8. Valid v1 64-bit mvhd/tkhd + stsd dimension fallback + safeDurationMS overflow safety
	if got := safeDurationMS(math.MaxUint64, 1000); got != 0 {
		t.Fatalf("expected overflow duration to clamp to 0, got %d", got)
	}
	if got := safeDurationMS(90000*5+45000, 90000); got != 5500 {
		t.Fatalf("expected 5500ms, got %d", got)
	}
	v1Stbl := mp4Box("stbl", buildSyntheticSTSD("avc1", 1280, 720, nil))
	v1Trak := mp4Box("trak", append(buildSyntheticTKHD(1, 0, 0), mp4Box("mdia", append(buildSyntheticHDLR("vide"), mp4Box("minf", v1Stbl)...))...))
	v1Moov := mp4Box("moov", append(buildSyntheticMVHD(1, 90000, 90000*3), v1Trak...))
	v1MP4 := append(mp4Box("ftyp", []byte("mp42\x00\x00\x00\x00")), append(v1Moov, mp4Box("mdat", []byte{1, 2, 3, 4})...)...)
	info, err = parseMP4(v1MP4)
	if err != nil || info.width != 1280 || info.height != 720 || info.duration != 3000 || info.videoCodec != "avc1" {
		t.Fatalf("v1 stsd fallback failed: info=%+v err=%v", info, err)
	}

	// 9. Trailing moov rewriting (both 32-bit stco and 64-bit co64) moves moov before mdat & shifts offsets without mutating input
	for _, useCO64 := range []bool{false, true} {
		raw := buildSyntheticMP4("avc1", 640, 360, 1500, false, true, useCO64)
		origCopy := bytes.Clone(raw)
		origInfo := inspectMovie(raw)
		if origInfo.meta.start <= origInfo.dataAt {
			t.Fatalf("expected trailing moov (useCO64=%v)", useCO64)
		}
		r, _, err := movieReaderStrict(raw)
		if err != nil {
			t.Fatalf("movieReaderStrict(useCO64=%v): %v", useCO64, err)
		}
		rewritten, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw, origCopy) {
			t.Fatalf("movieReader mutated source buffer (useCO64=%v)", useCO64)
		}
		newInfo, err := parseMP4(rewritten)
		if err != nil {
			t.Fatalf("rewritten MP4 invalid (useCO64=%v): %v", useCO64, err)
		}
		if newInfo.meta.start >= newInfo.dataAt {
			t.Fatalf("expected rewritten moov before mdat (useCO64=%v): moov=%d mdat=%d", useCO64, newInfo.meta.start, newInfo.dataAt)
		}
		moovSize := uint64(origInfo.meta.end - origInfo.meta.start)
		wantFirstOff := uint64(origInfo.dataAt+8) + moovSize
		if !bytes.Contains(rewritten, func() []byte {
			if useCO64 {
				b := make([]byte, 8)
				binary.BigEndian.PutUint64(b, wantFirstOff)
				return b
			}
			b := make([]byte, 4)
			binary.BigEndian.PutUint32(b, uint32(wantFirstOff))
			return b
		}()) {
			t.Fatalf("chunk offset not shifted by %d (useCO64=%v)", moovSize, useCO64)
		}
	}
}

func TestMP4RealFFmpegSyntheticAndPoster(t *testing.T) {
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}

	fastMP4 := generateSyntheticFFmpegMP4(t, exe, "1.0", true, false, true)
	tailMP4 := generateSyntheticFFmpegMP4(t, exe, "1.0", false, false, true)
	fragMP4 := generateSyntheticFFmpegMP4(t, exe, "1.0", false, true, true)

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"faststart", fastMP4},
		{"trailing-moov", tailMP4},
	} {
		info, err := parseMP4(tc.data)
		if err != nil {
			t.Fatalf("%s parseMP4: %v", tc.name, err)
		}
		if info.width != 320 || info.height != 180 || info.duration < 900 || info.duration > 1300 || info.videoCodec != "avc1" || !info.hasAudio {
			t.Fatalf("%s unexpected info: %+v", tc.name, info)
		}
		pf, err := extractPosterFrame(t.Context(), tc.data)
		if err != nil {
			t.Fatalf("%s extractPosterFrame: %v", tc.name, err)
		}
		if pf.Width != videoWidth || pf.Height != videoHeight || len(pf.RGBA) != videoBytes {
			t.Fatalf("%s unexpected poster dimensions: %dx%d len=%d", tc.name, pf.Width, pf.Height, len(pf.RGBA))
		}
		nonZero := false
		for i := 0; i < len(pf.RGBA); i += 4 {
			if pf.RGBA[i] != 0 || pf.RGBA[i+1] != 0 || pf.RGBA[i+2] != 0 {
				nonZero = true
				break
			}
		}
		if !nonZero {
			t.Fatalf("%s poster frame is completely black", tc.name)
		}
		jpg, err := extractPosterJPEG(t.Context(), tc.data)
		if err != nil || len(jpg) < 512 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
			t.Fatalf("%s extractPosterJPEG invalid: len=%d err=%v", tc.name, len(jpg), err)
		}
	}

	// Real FFmpeg fragmented MP4 must return structured ErrMP4Fragmented cleanly without hanging
	if _, err := parseMP4(fragMP4); !errors.Is(err, ErrMP4Fragmented) {
		t.Fatalf("expected ErrMP4Fragmented on ffmpeg fragmented mp4, got %v", err)
	}
	if _, err := extractPosterFrame(t.Context(), fragMP4); !errors.Is(err, ErrMP4Fragmented) {
		t.Fatalf("expected poster extraction to reject fragmented mp4 cleanly, got %v", err)
	}

	// Missing FFmpeg fallback on poster extraction
	origLook := lookPathFFmpeg
	lookPathFFmpeg = func() (string, error) { return "", exec.ErrNotFound }
	defer func() { lookPathFFmpeg = origLook }()
	if _, err := extractPosterFrame(t.Context(), fastMP4); !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("expected ErrFFmpegUnavailable, got %v", err)
	}
	lookPathFFmpeg = origLook

	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after poster tests: %d", n)
	}
}

func TestAudioVoiceRecorder60sWaveformPreviewDiscard(t *testing.T) {
	// 1. Waveform computation & peak detection
	quiet := makeSyntheticPCM(voiceSampleRate, 200*time.Millisecond, 440, 0.0)
	mid := makeSyntheticPCM(voiceSampleRate, 200*time.Millisecond, 440, 0.4)
	loud := makeSyntheticPCM(voiceSampleRate, 200*time.Millisecond, 440, 0.95)
	if peakPCM(quiet) != 0 || peakPCM(mid) < 35 || peakPCM(mid) > 45 || peakPCM(loud) < 90 {
		t.Fatalf("unexpected peakPCM quiet=%d mid=%d loud=%d", peakPCM(quiet), peakPCM(mid), peakPCM(loud))
	}
	mixed := append(append(bytes.Clone(quiet), mid...), loud...)
	wf := computeWaveform(mixed, 12)
	if len(wf) != 12 || wf[0] != 0 || wf[5] < 30 || wf[11] < 85 {
		t.Fatalf("unexpected waveform bars: %v", wf)
	}

	// 2. Max 60s enforcement in newVoiceRecorder & pcmMaxBytes
	r60 := newVoiceRecorder(120 * time.Second)
	if r60.maxDuration != 60*time.Second {
		t.Fatalf("expected 60s clamp, got %v", r60.maxDuration)
	}
	if b := pcmMaxBytes(60*time.Second, 32000); b != 3840000 {
		t.Fatalf("expected 3840000 bytes for 60s@32kHz, got %d", b)
	}

	// 3. Fallback when FFmpeg is absent
	origLook := lookPathFFmpeg
	lookPathFFmpeg = func() (string, error) { return "", exec.ErrNotFound }
	if _, err := newVoiceRecorder(60*time.Second).RecordFromPCM(t.Context(), bytes.NewReader(loud), voiceSampleRate, nil); !errors.Is(err, ErrFFmpegUnavailable) {
		lookPathFFmpeg = origLook
		t.Fatalf("expected ErrFFmpegUnavailable, got %v", err)
	}
	lookPathFFmpeg = origLook

	// 4. Fallback when microphone is absent
	origOpen := openPCMFn
	openPCMFn = func(input bool, rate int) (*pcmDevice, error) {
		if input {
			return nil, ErrMicUnavailable
		}
		return origOpen(input, rate)
	}
	if _, err := encodeMicrophone(t.Context(), nil, nil); !errors.Is(err, ErrMicUnavailable) {
		openPCMFn = origOpen
		t.Fatalf("expected ErrMicUnavailable, got %v", err)
	}
	openPCMFn = origOpen

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable for ADTS encode subtests")
	}

	// 5. Too-short recording rejected
	shortPCM := makeSyntheticPCM(voiceSampleRate, 80*time.Millisecond, 500, 0.5)
	if _, err := newVoiceRecorder(60*time.Second).RecordFromPCM(t.Context(), bytes.NewReader(shortPCM), voiceSampleRate, nil); !errors.Is(err, ErrRecordingTooShort) {
		t.Fatalf("expected ErrRecordingTooShort, got %v", err)
	}

	// 6. Full 60s cap enforcement with 62s synthetic PCM input (never touches real mic!)
	oneSec := makeSyntheticPCM(voiceSampleRate, time.Second, 520, 0.5)
	var sixtyTwoSec bytes.Buffer
	sixtyTwoSec.Grow(len(oneSec) * 62)
	for range 62 {
		sixtyTwoSec.Write(oneSec)
	}
	rec := newVoiceRecorder(60 * time.Second)
	v, err := rec.RecordFromPCM(t.Context(), bytes.NewReader(sixtyTwoSec.Bytes()), voiceSampleRate, nil)
	if err != nil {
		t.Fatalf("60s synthetic record failed: %v", err)
	}
	if rec.State() != voiceStatePreview || !v.Valid() {
		t.Fatalf("expected preview state, got state=%v valid=%v", rec.State(), v.Valid())
	}
	if v.Duration < 59*time.Second || v.Duration > 60*time.Second {
		t.Fatalf("expected 60s capped duration, got %v", v.Duration)
	}
	if len(v.Waveform) != defaultWaveformBars || len(rec.Peaks()) == 0 {
		t.Fatalf("expected populated waveform & peaks: wf=%d peaks=%d", len(v.Waveform), len(rec.Peaks()))
	}

	// 7. Preview -> Discard clears bytes and blocks TakeForSend
	rawDataRef := v.Data
	rec.Discard()
	if rec.State() != voiceStateDiscarded || rec.Preview() != nil {
		t.Fatalf("expected discarded state, got state=%v preview=%v", rec.State(), rec.Preview())
	}
	allZero := true
	for _, b := range rawDataRef {
		if b != 0 {
			allZero = false
			break
		}
	}
	if !allZero {
		t.Fatal("discarded voice recording buffer was not cleared")
	}
	if _, _, _, err := rec.TakeForSend(); err == nil {
		t.Fatal("TakeForSend must fail after Discard")
	}

	// 8. Record -> Preview -> TakeForSend succeeds and zeroes internal copy
	rec2 := newVoiceRecorder(2 * time.Second)
	v2, err := rec2.RecordFromPCM(t.Context(), bytes.NewReader(mixed), voiceSampleRate, nil)
	if err != nil || !v2.Valid() {
		t.Fatalf("record2 failed: %v", err)
	}
	payload, dur, barsOut, err := rec2.TakeForSend()
	if err != nil || len(payload) < 128 || dur < 500*time.Millisecond || len(barsOut) != defaultWaveformBars {
		t.Fatalf("TakeForSend unexpected: len=%d dur=%v bars=%d err=%v", len(payload), dur, len(barsOut), err)
	}
	if rec2.Preview() != nil {
		t.Fatal("preview should be cleared after TakeForSend")
	}
	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after voice recorder tests: %d", n)
	}
}

func TestAudioDurationProbingAndTransport(t *testing.T) {
	// 1. WAV duration probing
	wavPCM := makeSyntheticPCM(16000, 2500*time.Millisecond, 440, 0.5)
	wav := makeSyntheticWAV(16000, wavPCM)
	if got := probeAudioDuration(wav); got != 2500*time.Millisecond {
		t.Fatalf("WAV probe expected 2500ms, got %v", got)
	}

	// 2. Ogg Opus duration probing (50 x 20ms frames = 1000ms)
	var oggBuf bytes.Buffer
	ow := oggWriter{w: &oggBuf}
	if err := ow.headers(); err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if err := ow.audio([]byte{0x48, 0x0b, 0xe4, 0xfa}); err != nil {
			t.Fatal(err)
		}
	}
	if got := probeAudioDuration(oggBuf.Bytes()); got != time.Second {
		t.Fatalf("Ogg Opus probe expected 1s, got %v", got)
	}

	// 3. M4A/MP4 duration probing
	m4a := buildSyntheticMP4("", 0, 0, 3450, true, false, false)
	if got := probeAudioDuration(m4a); got != 3450*time.Millisecond {
		t.Fatalf("M4A probe expected 3450ms, got %v", got)
	}

	// 4. Corrupt/empty returns 0 safely
	if got := probeAudioDuration([]byte("garbage")); got != 0 {
		t.Fatalf("expected 0 for garbage audio, got %v", got)
	}

	// 5. Transport A/V sync clock: pause/resume/mute/seek/audio-handoff
	tr := &transport{}
	tr.setDuration(10 * time.Second)
	if err := tr.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	tr.attachAudio()
	tr.updateAudioClock(2500 * time.Millisecond)
	if got := tr.elapsed(); got != 2500*time.Millisecond {
		t.Fatalf("expected audio-driven 2500ms, got %v", got)
	}
	if p := tr.progress(); math.Abs(p-0.25) > 0.01 {
		t.Fatalf("expected progress 0.25, got %v", p)
	}
	// Seamless monotonic handoff from audio clock to wall clock
	tr.detachAudio()
	afterDetach := tr.elapsed()
	if afterDetach < 2450*time.Millisecond || afterDetach > 2800*time.Millisecond {
		t.Fatalf("audio->wall handoff jumped: %v", afterDetach)
	}
	// Pause freezes elapsed
	tr.toggle()
	if !tr.paused.Load() {
		t.Fatal("expected paused")
	}
	frozen := tr.elapsed()
	time.Sleep(40 * time.Millisecond)
	if tr.elapsed() != frozen {
		t.Fatalf("clock moved while paused: %v -> %v", frozen, tr.elapsed())
	}
	// Mute toggle
	if !tr.toggleMute() || !tr.muted.Load() {
		t.Fatal("expected muted")
	}
	if tr.toggleMute() || tr.muted.Load() {
		t.Fatal("expected unmuted")
	}
	// Seek reset clamps to [0, duration]
	tr.reset(7*time.Second, true)
	if tr.elapsed() != 7*time.Second {
		t.Fatalf("expected 7s after reset, got %v", tr.elapsed())
	}
	tr.reset(99*time.Second, true)
	if tr.elapsed() != 10*time.Second {
		t.Fatalf("expected clamp to 10s, got %v", tr.elapsed())
	}
}

func TestAudioPlayerControlsSeekMuteFallback(t *testing.T) {
	t.Setenv("SDL_AUDIODRIVER", "dummy")
	t.Setenv("SDL_VIDEODRIVER", "dummy")

	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}

	// Encode a 1.5s synthetic ADTS AAC clip
	pcm := makeSyntheticPCM(voiceSampleRate, 1500*time.Millisecond, 600, 0.6)
	adts, err := encodePCMToADTS(t.Context(), pcm, voiceSampleRate)
	if err != nil {
		t.Fatalf("encodePCMToADTS: %v", err)
	}
	probed := probeAudioDuration(adts)
	if probed < 1300*time.Millisecond || probed > 1700*time.Millisecond {
		t.Fatalf("unexpected ADTS duration: %v", probed)
	}

	// 1. Voice player playback, Space pause/resume, M mute, seek, Esc stop
	msg := inbox.Message{Text: "[Tin nhắn thoại]", Sender: "Bot"}
	p := newClipPlayer(t.Context(), msg, adts, nil)
	go p.start(exe, "", adts)
	<-p.loadDone

	if p.totalDuration() < 1300*time.Millisecond {
		p.close()
		p.wait()
		t.Fatalf("expected accurate duration on voice player, got %v", p.totalDuration())
	}
	// Space pauses playback
	p.key(nil, 32)
	if !p.paused() {
		p.close()
		p.wait()
		t.Fatal("Space did not pause")
	}
	// M toggles mute
	p.key(nil, 'm')
	if !p.muted() {
		p.close()
		p.wait()
		t.Fatal("M did not mute")
	}
	p.key(nil, 'M')
	if p.muted() {
		p.close()
		p.wait()
		t.Fatal("M did not unmute")
	}
	// Seek forward to 900ms while paused, verify position
	if err := p.seek(900 * time.Millisecond); err != nil {
		p.close()
		p.wait()
		t.Fatalf("seek failed: %v", err)
	}
	if pos := p.position(); pos < 850*time.Millisecond || pos > 1100*time.Millisecond {
		p.close()
		p.wait()
		t.Fatalf("unexpected position after seek: %v", pos)
	}
	// Home seeks to 0
	p.key(nil, keyHome)
	if pos := p.position(); pos > 100*time.Millisecond {
		p.close()
		p.wait()
		t.Fatalf("Home did not seek to 0: %v", pos)
	}
	// Esc closes cleanly and reaps all FFmpeg processes
	p.key(nil, 27)
	p.wait()
	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after Esc close: %d", n)
	}

	// 2. Speaker absent fallback -> structured ErrSpeakerUnavailable, zero FFmpeg spawned
	origOpen := openPCMFn
	openPCMFn = func(input bool, rate int) (*pcmDevice, error) {
		return nil, ErrSpeakerUnavailable
	}
	pNoSpk := newClipPlayer(t.Context(), msg, adts, nil)
	pNoSpk.start(exe, "", adts)
	pNoSpk.wait()
	openPCMFn = origOpen

	if !errors.Is(pNoSpk.err(), ErrSpeakerUnavailable) {
		t.Fatalf("expected ErrSpeakerUnavailable, got %v", pNoSpk.err())
	}
	if pNoSpk.state == "" {
		t.Fatal("expected user-facing missing speaker message")
	}
	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes on missing speaker: %d", n)
	}

	// 3. FFmpeg absent fallback on playNote
	origLook := lookPathFFmpeg
	lookPathFFmpeg = func() (string, error) { return "", exec.ErrNotFound }
	err = playNote(t.Context(), bytes.NewReader(adts), false)
	lookPathFFmpeg = origLook
	if !errors.Is(err, ErrFFmpegUnavailable) {
		t.Fatalf("expected ErrFFmpegUnavailable, got %v", err)
	}
}

func TestVideoPlayerSyncPosterSeekAndErrors(t *testing.T) {
	t.Setenv("SDL_AUDIODRIVER", "dummy")
	t.Setenv("SDL_VIDEODRIVER", "dummy")

	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}

	tailMP4 := generateSyntheticFFmpegMP4(t, exe, "1.2", false, false, true)
	fragMP4 := generateSyntheticFFmpegMP4(t, exe, "0.6", false, true, true)
	videoMsg := inbox.Message{Text: "[Video]", Sender: "Bot"}

	// 1. Native video playback on trailing-moov MP4: poster frame, A/V sync, Space/M/Seek/Esc
	p := newClipPlayer(t.Context(), videoMsg, tailMP4, nil)
	go p.start(exe, "", tailMP4)
	<-p.loadDone

	if p.err() != nil {
		p.close()
		p.wait()
		t.Fatalf("video player failed to start: %v", p.err())
	}
	if p.totalDuration() < 1000*time.Millisecond || p.totalDuration() > 1500*time.Millisecond {
		p.close()
		p.wait()
		t.Fatalf("unexpected video duration: %v", p.totalDuration())
	}
	// Wait briefly for poster/first decoded frames to land on videoSurface
	deadline := time.Now().Add(3 * time.Second)
	for p.video.frames.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if p.video.frames.Load() == 0 {
		p.close()
		p.wait()
		t.Fatal("expected poster/video frames to decode")
	}

	// Pause with Space, mute with M, seek via scrub-bar click geometry, close with Esc
	p.key(nil, 32)
	if !p.paused() {
		p.close()
		p.wait()
		t.Fatal("Space did not pause video")
	}
	p.key(nil, 'm')
	if !p.muted() {
		p.close()
		p.wait()
		t.Fatal("M did not mute video")
	}
	sx, sy, sw, sh := p.scrubRect()
	d := &deskSheet{player: p, cancel: p.close}
	p.click(d, sx+sw/2, sy+sh/2)
	if pos := p.position(); pos < 450*time.Millisecond || pos > 850*time.Millisecond {
		p.close()
		p.wait()
		t.Fatalf("scrub bar click seek inaccurate: pos=%v dur=%v", pos, p.totalDuration())
	}
	// Seek to end cleanly finishes without error
	p.key(nil, keyEnd)
	if p.err() != nil {
		p.close()
		p.wait()
		t.Fatalf("seek to end produced error: %v", p.err())
	}
	p.key(nil, 27)
	p.wait()
	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after video seek/close: %d", n)
	}

	// 2. Video plays cleanly even when speaker is unavailable (silent fallback!)
	origOpen := openPCMFn
	openPCMFn = func(input bool, rate int) (*pcmDevice, error) {
		return nil, ErrSpeakerUnavailable
	}
	pSilent := newClipPlayer(t.Context(), videoMsg, tailMP4, nil)
	go pSilent.start(exe, "", tailMP4)
	pSilent.wait()
	openPCMFn = origOpen

	if pSilent.err() != nil {
		t.Fatalf("video should play silently without speaker, got err=%v", pSilent.err())
	}
	if pSilent.video.frames.Load() < 5 {
		t.Fatalf("expected decoded video frames in silent fallback, got %d", pSilent.video.frames.Load())
	}
	if !pSilent.noSpeaker {
		t.Fatal("expected noSpeaker flag when speaker unavailable")
	}

	// 3. Structured errors in clipPlayer: fragmented, unsupported codec, oversized >64 MiB
	cases := []struct {
		name string
		data []byte
		want error
	}{
		{"fragmented", fragMP4, ErrMP4Fragmented},
		{"unsupported-codec", buildSyntheticMP4("xxxx", 320, 180, 1000, false, false, false), ErrMP4UnsupportedCodec},
		{"oversized-64MiB", make([]byte, maxClipBytes+1), ErrMP4TooLarge},
	}
	for _, tc := range cases {
		cp := newClipPlayer(t.Context(), videoMsg, tc.data, nil)
		cp.start(exe, "", tc.data)
		cp.wait()
		if !errors.Is(cp.err(), tc.want) {
			t.Fatalf("%s: expected %v, got %v", tc.name, tc.want, cp.err())
		}
		if cp.state == "" {
			t.Fatalf("%s: expected descriptive Vietnamese error state", tc.name)
		}
	}

	if n := activeMediaProcs.Load(); n != 0 {
		t.Fatalf("leaked ffmpeg processes after video error tests: %d", n)
	}
}

func TestCameraEnumerationSelectionAndZeroLeak(t *testing.T) {
	// 1. Windows DirectShow modern format parsing
	dshowModern := []byte(`
[dshow @ 000001] "Integrated Webcam" (video)
[dshow @ 000001]   Alternative name "@device_pnp_\\?\usb#vid_01"
[dshow @ 000001] "OBS Virtual Camera" (video)
[dshow @ 000001] "Integrated Webcam" (video)
[dshow @ 000001] "Microphone Array (Realtek)" (audio)
[dshow @ 000001]   Alternative name "@device_cm_{33d9}"
`)
	gotModern := parseDirectShowVideoDevices(dshowModern)
	wantModern := []string{"Integrated Webcam", "OBS Virtual Camera"}
	if !slices.Equal(gotModern, wantModern) {
		t.Fatalf("dshow modern got %v want %v", gotModern, wantModern)
	}

	// 2. Windows DirectShow legacy section format parsing
	dshowLegacy := []byte(`
[dshow @ 000001] DirectShow video devices (some may be both video and audio devices)
[dshow @ 000001]  "HD Pro Webcam C920"
[dshow @ 000001]     Alternative name "@device_pnp_\\?\usb#vid_046d"
[dshow @ 000001]  "USB Capture Card"
[dshow @ 000001] DirectShow audio devices
[dshow @ 000001]  "Headset Microphone"
`)
	gotLegacy := parseDirectShowVideoDevices(dshowLegacy)
	wantLegacy := []string{"HD Pro Webcam C920", "USB Capture Card"}
	if !slices.Equal(gotLegacy, wantLegacy) {
		t.Fatalf("dshow legacy got %v want %v", gotLegacy, wantLegacy)
	}

	// Audio-only output -> empty
	if got := parseDirectShowVideoDevices([]byte(`[dshow @ 1] "Mic" (audio)`)); len(got) != 0 {
		t.Fatalf("expected empty for audio-only dshow, got %v", got)
	}

	// 3. Linux V4L2 device filtering & numeric sorting
	v4l2 := parseV4L2Devices([]string{
		"/dev/video10",
		"/dev/video2",
		"/dev/video0",
		"/dev/video1",
		"/dev/video0",
		"/dev/video_meta",
		"/dev/video1a",
		"",
	})
	wantV4L2 := []string{"/dev/video0", "/dev/video1", "/dev/video2", "/dev/video10"}
	if !slices.Equal(v4l2, wantV4L2) {
		t.Fatalf("v4l2 got %v want %v", v4l2, wantV4L2)
	}

	// 4. Camera selection logic (mocked enumeration, never touches real webcam!)
	origEnum := enumerateCamerasFn
	origAudio := selectedAudio()
	defer func() {
		enumerateCamerasFn = origEnum
		applyAudio(origAudio)
	}()

	enumerateCamerasFn = func(context.Context, string) ([]string, error) {
		return []string{"Cam A", "Cam B"}, nil
	}
	applyAudio(audioChoices{Camera: ""})
	args, err := cameraSource(t.Context(), "ffmpeg")
	if err != nil || !slices.Equal(args, cameraArgs("Cam A")) {
		t.Fatalf("default camera selection failed: args=%v err=%v", args, err)
	}
	applyAudio(audioChoices{Camera: "Cam B"})
	args, err = cameraSource(t.Context(), "ffmpeg")
	if err != nil || !slices.Equal(args, cameraArgs("Cam B")) {
		t.Fatalf("explicit camera selection failed: args=%v err=%v", args, err)
	}
	applyAudio(audioChoices{Camera: "Unplugged Cam"})
	if _, err := cameraSource(t.Context(), "ffmpeg"); !errors.Is(err, ErrSelectedCameraUnavailable) {
		t.Fatalf("expected ErrSelectedCameraUnavailable, got %v", err)
	}
	enumerateCamerasFn = func(context.Context, string) ([]string, error) {
		return nil, ErrCameraUnavailable
	}
	if _, err := cameraSource(t.Context(), "ffmpeg"); !errors.Is(err, ErrCameraUnavailable) {
		t.Fatalf("expected ErrCameraUnavailable, got %v", err)
	}

	// 5. Real FFmpeg cameraStream toggle OFF/ON & call-end kill verification using synthetic lavfi (zero real webcam!)
	exe, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg unavailable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	bridge := &mediaBridge{
		ctx:           ctx,
		stop:          cancel,
		failed:        make(chan struct{}, 1),
		cameraChanged: make(chan struct{}, 1),
	}
	bridge.connected.Store(true)
	frames, err := bridge.cameraStream(exe, []string{"-re", "-f", "lavfi", "-i", "testsrc2=size=160x120:rate=24"})
	if err != nil {
		bridge.close()
		t.Fatalf("cameraStream start failed: %v", err)
	}
	// Receive at least one H.264 access unit
	select {
	case pkt := <-frames:
		if len(pkt) == 0 {
			bridge.close()
			t.Fatal("received empty video packet")
		}
	case <-time.After(5 * time.Second):
		bridge.close()
		t.Fatal("timed out waiting for synthetic camera frame")
	}
	if !bridge.cameraActive() || activeMediaProcs.Load() < 1 {
		bridge.close()
		t.Fatalf("expected active camera process: active=%v procs=%d", bridge.cameraActive(), activeMediaProcs.Load())
	}

	// Toggle camera OFF -> subprocess MUST be killed immediately with zero failure signal!
	bridge.toggleCamera()
	deadline := time.Now().Add(3 * time.Second)
	for (bridge.cameraActive() || activeMediaProcs.Load() != 0) && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if bridge.cameraActive() || activeMediaProcs.Load() != 0 {
		bridge.close()
		t.Fatalf("camera subprocess did not exit on toggle OFF: active=%v procs=%d", bridge.cameraActive(), activeMediaProcs.Load())
	}
	select {
	case <-bridge.failed:
		bridge.close()
		t.Fatal("toggling camera OFF must not trigger bridge failure")
	default:
	}

	// Toggle camera ON -> capture restarts cleanly and streams fresh frames
	bridge.toggleCamera()
	select {
	case pkt := <-frames:
		if len(pkt) == 0 {
			bridge.close()
			t.Fatal("received empty video packet after resume")
		}
	case <-time.After(5 * time.Second):
		bridge.close()
		t.Fatal("camera did not resume after toggle ON")
	}

	// Rapid toggle stress + immediate call end (bridge.close()) -> zero leaked ffmpeg processes!
	bridge.toggleCamera()
	bridge.toggleCamera()
	bridge.close()
	if activeMediaProcs.Load() != 0 {
		t.Fatalf("leaked ffmpeg processes after bridge.close(): %d", activeMediaProcs.Load())
	}
}

func TestAVBridgePrepareFailuresAndCleanup(t *testing.T) {
	t.Setenv("SDL_AUDIODRIVER", "dummy")
	t.Setenv("SDL_VIDEODRIVER", "dummy")

	// 1. offerPacket never blocks and evicts oldest packet under backpressure
	ch := make(chan []byte, 2)
	offerPacket(ch, []byte{1})
	offerPacket(ch, []byte{2})
	offerPacket(ch, []byte{3})
	p1 := <-ch
	p2 := <-ch
	if p1[0] != 2 || p2[0] != 3 {
		t.Fatalf("expected [2, 3], got [%d, %d]", p1[0], p2[0])
	}

	// 2. oggWriter rejects oversized Opus packet (>1275 bytes)
	var b bytes.Buffer
	ow := oggWriter{w: &b}
	if err := ow.page(0, make([]byte, 1276)); err == nil {
		t.Fatal("expected error for oversized Opus packet")
	}

	// 3. openPCM falls back cleanly from missing saved device name to dummy default device
	origChoices := selectedAudio()
	defer applyAudio(origChoices)
	applyAudio(audioChoices{Speaker: "Nonexistent-USB-Headset-XYZ"})
	dev, err := openPCM(false, 48000)
	if err != nil {
		t.Fatalf("expected fallback to dummy default speaker, got %v", err)
	}
	dev.close()

	// 4. mediaBridge.prepare error paths clean up immediately with zero leaked processes
	origLook := lookPathFFmpeg
	origEnum := enumerateCamerasFn
	origOpen := openPCMFn
	defer func() {
		lookPathFFmpeg = origLook
		enumerateCamerasFn = origEnum
		openPCMFn = origOpen
	}()

	// 4a. Missing FFmpeg
	lookPathFFmpeg = func() (string, error) { return "", exec.ErrNotFound }
	ctx, cancel := context.WithCancel(t.Context())
	br := &mediaBridge{ctx: ctx, stop: cancel, failed: make(chan struct{}, 1)}
	if err := br.prepare(&zalo.MediaCallConfig{IsVideo: false}); !errors.Is(err, ErrFFmpegUnavailable) {
		br.close()
		t.Fatalf("expected ErrFFmpegUnavailable, got %v", err)
	}
	br.close()
	lookPathFFmpeg = origLook

	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg unavailable for partial prepare cleanup test")
	}

	// 4b. Video call with no camera available
	enumerateCamerasFn = func(context.Context, string) ([]string, error) {
		return nil, ErrCameraUnavailable
	}
	ctx2, cancel2 := context.WithCancel(t.Context())
	br2 := &mediaBridge{ctx: ctx2, stop: cancel2, failed: make(chan struct{}, 1)}
	if err := br2.prepare(&zalo.MediaCallConfig{IsVideo: true}); !errors.Is(err, ErrCameraUnavailable) {
		br2.close()
		t.Fatalf("expected ErrCameraUnavailable, got %v", err)
	}
	br2.close()
	enumerateCamerasFn = origEnum

	// 4c. Microphone unavailable
	openPCMFn = func(input bool, rate int) (*pcmDevice, error) {
		if input {
			return nil, ErrMicUnavailable
		}
		return origOpen(input, rate)
	}
	ctx3, cancel3 := context.WithCancel(t.Context())
	br3 := &mediaBridge{ctx: ctx3, stop: cancel3, failed: make(chan struct{}, 1)}
	if err := br3.prepare(&zalo.MediaCallConfig{IsVideo: false}); !errors.Is(err, ErrMicUnavailable) {
		br3.close()
		t.Fatalf("expected ErrMicUnavailable, got %v", err)
	}
	br3.close()
	openPCMFn = origOpen

	// 4d. Partial prepare failure: mic opens & starts FFmpeg, then speaker fails -> capture FFmpeg MUST be killed cleanly!
	var micCalls atomic.Int32
	openPCMFn = func(input bool, rate int) (*pcmDevice, error) {
		if input {
			micCalls.Add(1)
			return origOpen(true, rate)
		}
		return nil, ErrSpeakerUnavailable
	}
	ctx4, cancel4 := context.WithCancel(t.Context())
	br4 := &mediaBridge{ctx: ctx4, stop: cancel4, failed: make(chan struct{}, 1)}
	err4 := br4.prepare(&zalo.MediaCallConfig{IsVideo: false})
	br4.close()
	openPCMFn = origOpen
	t.Logf("subtest 4d prepare err=%v micCalls=%d", err4, micCalls.Load())
	if !errors.Is(err4, ErrSpeakerUnavailable) && !errors.Is(err4, ErrMicUnavailable) {
		t.Fatalf("expected ErrSpeakerUnavailable or ErrMicUnavailable, got %v", err4)
	}
	if activeMediaProcs.Load() != 0 {
		t.Fatalf("leaked ffmpeg processes after partial prepare failure: %d (micCalls=%d)", activeMediaProcs.Load(), micCalls.Load())
	}

	// 5. Concurrent mediaBridge.close() is safe and idempotent
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			br4.close()
		}()
	}
	wg.Wait()
}
