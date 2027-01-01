package desktop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

const (
	maxClipBytes      = 64 << 20 // 64 MiB hard bound for in-memory clip playback & MP4 parsing
	maxMP4Boxes       = 65536
	maxMP4Depth       = 8
	maxMP4DurationSec = 86400 * 7
)

var (
	ErrMP4Empty            = errors.New("empty mp4")
	ErrMP4TooLarge         = errors.New("mp4 exceeds 64 MiB limit")
	ErrMP4InvalidContainer = errors.New("invalid mp4 container")
	ErrMP4Fragmented       = errors.New("fragmented mp4 unsupported")
	ErrMP4Encrypted        = errors.New("encrypted mp4 unsupported")
	ErrMP4UnsupportedCodec = errors.New("unsupported mp4 codec")
	ErrMP4NoVideoTrack     = errors.New("mp4 has no video track")
)

type mp4Error struct {
	Code     string
	Sentinel error
	Codec    string
	Detail   string
}

func (e *mp4Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Detail != "" {
		return fmt.Sprintf("mp4 %s: %s", e.Code, e.Detail)
	}
	if e.Sentinel != nil {
		return e.Sentinel.Error()
	}
	return "mp4 " + e.Code
}

func (e *mp4Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Sentinel
}

func (e *mp4Error) userMessage() string {
	if e == nil {
		return ""
	}
	switch e.Code {
	case "too_large":
		return "Video vượt quá giới hạn 64 MiB."
	case "fragmented":
		return "Không hỗ trợ phát trực tiếp video MP4 phân mảnh."
	case "encrypted":
		return "Video được mã hóa bảo vệ, không thể phát."
	case "unsupported_codec":
		if e.Codec != "" {
			return fmt.Sprintf("Không hỗ trợ codec video (%s).", e.Codec)
		}
		return "Không hỗ trợ codec của tệp video này."
	case "no_video":
		return "Tệp MP4 không có luồng hình ảnh hợp lệ."
	default:
		return "Tệp MP4 không hợp lệ hoặc bị hỏng."
	}
}

// Read only the container headers needed for the upload and for streaming
// ordinary, non-fragmented MP4 files through a pipe. Never modify the upload.
type mediaBox struct {
	kind             string
	start, body, end int
}

func walkMediaBoxes(b []byte, visit func(mediaBox) bool) bool {
	return walkMediaBoxesLimited(b, maxMP4Boxes, visit)
}

func walkMediaBoxesLimited(b []byte, limit int, visit func(mediaBox) bool) bool {
	if limit <= 0 {
		limit = maxMP4Boxes
	}
	boxes := 0
	for pos := 0; pos < len(b); {
		boxes++
		if boxes > limit {
			return false
		}
		if len(b)-pos < 8 {
			return false
		}
		length := uint64(binary.BigEndian.Uint32(b[pos:]))
		header := 8
		switch length {
		case 0:
			length = uint64(len(b) - pos)
		case 1:
			if len(b)-pos < 16 {
				return false
			}
			length = binary.BigEndian.Uint64(b[pos+8:])
			header = 16
		}
		if length < uint64(header) || length > uint64(len(b)-pos) {
			return false
		}
		next := pos + int(length)
		if !visit(mediaBox{string(b[pos+4 : pos+8]), pos, pos + header, next}) {
			return false
		}
		pos = next
	}
	return true
}

func isSupportedMP4VideoCodec(fourCC string) bool {
	switch fourCC {
	case "avc1", "avc3", "mp4v", "hvc1", "hev1", "vp09", "av01", "jpeg", "mjpa":
		return true
	default:
		return false
	}
}

func isEncryptedFourCC(fourCC string) bool {
	switch fourCC {
	case "encv", "enca", "drmi", "drms":
		return true
	default:
		return false
	}
}

func safeDurationMS(dur, rate uint64) int64 {
	if rate == 0 || dur == 0 || dur/rate > maxMP4DurationSec {
		return 0
	}
	return int64((dur/rate)*1000 + (dur%rate)*1000/rate)
}

type movieInfo struct {
	width, height int
	duration      int64
	meta          mediaBox
	dataAt        int
	fragmented    bool
	videoCodec    string
	audioCodec    string
	majorBrand    string
	hasVideo      bool
	hasAudio      bool
	encrypted     bool
	err           *mp4Error
}

func parseMP4(data []byte) (movieInfo, error) {
	info := inspectMovie(data)
	if info.err != nil {
		return info, info.err
	}
	return info, nil
}

func inspectMovie(data []byte) movieInfo {
	if len(data) == 0 {
		return movieInfo{
			dataAt: -1,
			err:    &mp4Error{Code: "empty", Sentinel: ErrMP4Empty, Detail: "empty media payload"},
		}
	}
	if len(data) > maxClipBytes {
		return movieInfo{
			dataAt: -1,
			err:    &mp4Error{Code: "too_large", Sentinel: ErrMP4TooLarge, Detail: fmt.Sprintf("size %d exceeds %d bytes", len(data), maxClipBytes)},
		}
	}
	info := movieInfo{dataAt: -1}
	be := binary.BigEndian
	boxBudget := maxMP4Boxes
	ok := walkMediaBoxesLimited(data, boxBudget, func(b mediaBox) bool {
		switch b.kind {
		case "ftyp":
			if info.majorBrand == "" && b.end-b.body >= 4 {
				info.majorBrand = string(data[b.body : b.body+4])
			}
		case "mdat":
			if info.dataAt < 0 {
				info.dataAt = b.start
			}
		case "moof", "sidx":
			info.fragmented = true
		case "pssh":
			info.encrypted = true
		case "moov":
			if info.meta.end != 0 {
				return false
			}
			info.meta = b
		}
		return true
	})
	if !ok {
		return movieInfo{
			dataAt: -1,
			err:    &mp4Error{Code: "invalid_container", Sentinel: ErrMP4InvalidContainer, Detail: "malformed top-level MP4 boxes"},
		}
	}
	if info.meta.end == 0 {
		if info.fragmented {
			info.err = &mp4Error{Code: "fragmented", Sentinel: ErrMP4Fragmented, Detail: "fragmented MP4 segment without moov"}
			return info
		}
		return movieInfo{
			dataAt: -1,
			err:    &mp4Error{Code: "invalid_container", Sentinel: ErrMP4InvalidContainer, Detail: "missing moov box"},
		}
	}
	body := data[info.meta.body:info.meta.end]
	var fallbackDur int64
	ok = walkMediaBoxesLimited(body, boxBudget, func(v mediaBox) bool {
		p := body[v.body:v.end]
		switch v.kind {
		case "mvex":
			info.fragmented = true
		case "pssh":
			info.encrypted = true
		case "mvhd":
			var rate, dur uint64
			if len(p) >= 32 && p[0] == 1 {
				rate = uint64(be.Uint32(p[20:]))
				dur = be.Uint64(p[24:])
			} else if len(p) >= 20 && p[0] == 0 {
				rate = uint64(be.Uint32(p[12:]))
				dur = uint64(be.Uint32(p[16:]))
			}
			if ms := safeDurationMS(dur, rate); ms > 0 {
				info.duration = ms
			}
		case "trak":
			var w, h int
			var stsdW, stsdH int
			var handler string
			var codec string
			var trackEncrypted bool
			var trackDur int64
			if !walkMediaBoxesLimited(p, boxBudget, func(a mediaBox) bool {
				sub := p[a.body:a.end]
				if a.kind == "tkhd" && len(sub) >= 84 {
					at := 76
					if sub[0] == 1 {
						at = 88
					}
					if len(sub) >= at+8 {
						w = int(be.Uint32(sub[at:]) >> 16)
						h = int(be.Uint32(sub[at+4:]) >> 16)
					}
				}
				if a.kind == "mdia" {
					return walkMediaBoxesLimited(sub, boxBudget, func(q mediaBox) bool {
						qBody := sub[q.body:q.end]
						switch q.kind {
						case "hdlr":
							if len(qBody) >= 12 {
								handler = string(qBody[8:12])
							}
						case "mdhd":
							var rate, dur uint64
							if len(qBody) >= 32 && qBody[0] == 1 {
								rate = uint64(be.Uint32(qBody[20:]))
								dur = be.Uint64(qBody[24:])
							} else if len(qBody) >= 20 && qBody[0] == 0 {
								rate = uint64(be.Uint32(qBody[12:]))
								dur = uint64(be.Uint32(qBody[16:]))
							}
							if ms := safeDurationMS(dur, rate); ms > trackDur {
								trackDur = ms
							}
						case "minf":
							return walkMediaBoxesLimited(qBody, boxBudget, func(mBox mediaBox) bool {
								if mBox.kind != "stbl" {
									return true
								}
								stbl := qBody[mBox.body:mBox.end]
								return walkMediaBoxesLimited(stbl, boxBudget, func(sBox mediaBox) bool {
									if sBox.kind != "stsd" {
										return true
									}
									stsd := stbl[sBox.body:sBox.end]
									if len(stsd) < 8 {
										return false
									}
									entries := stsd[8:]
									entryCount := 0
									return walkMediaBoxesLimited(entries, 64, func(entry mediaBox) bool {
										entryCount++
										if entryCount > 16 {
											return true
										}
										if codec == "" {
											codec = entry.kind
										}
										if isEncryptedFourCC(entry.kind) {
											trackEncrypted = true
										}
										eb := entries[entry.body:entry.end]
										// VisualSampleEntry stores uint16 width/height at body offsets 24..28.
										if len(eb) >= 28 && stsdW == 0 {
											cw := int(be.Uint16(eb[24:26]))
											ch := int(be.Uint16(eb[26:28]))
											if cw > 0 && cw <= 16384 && ch > 0 && ch <= 16384 {
												stsdW, stsdH = cw, ch
											}
										}
										// Detect protection scheme box (sinf) inside sample entry.
										if bytes.Contains(eb, []byte("sinf")) && bytes.Contains(eb, []byte("schm")) {
											trackEncrypted = true
										}
										return true
									})
								})
							})
						}
						return true
					})
				}
				return true
			}) {
				return false
			}
			if trackEncrypted {
				info.encrypted = true
			}
			if trackDur > fallbackDur {
				fallbackDur = trackDur
			}
			switch handler {
			case "vide":
				info.hasVideo = true
				if info.videoCodec == "" && codec != "" {
					info.videoCodec = codec
				}
				if (w <= 0 || h <= 0) && stsdW > 0 && stsdH > 0 {
					w, h = stsdW, stsdH
				}
				if w > 0 && w <= 16384 && h > 0 && h <= 16384 && info.width == 0 {
					info.width, info.height = w, h
				}
			case "soun":
				info.hasAudio = true
				if info.audioCodec == "" && codec != "" {
					info.audioCodec = codec
				}
			}
		}
		return true
	})
	if !ok {
		return movieInfo{
			dataAt: -1,
			err:    &mp4Error{Code: "invalid_container", Sentinel: ErrMP4InvalidContainer, Detail: "malformed moov box hierarchy"},
		}
	}
	if info.duration == 0 && fallbackDur > 0 {
		info.duration = fallbackDur
	}
	switch {
	case info.fragmented:
		info.err = &mp4Error{Code: "fragmented", Sentinel: ErrMP4Fragmented, Codec: info.videoCodec, Detail: "fragmented MP4 (moof/mvex/sidx) is not supported for pipe playback"}
	case info.encrypted:
		info.err = &mp4Error{Code: "encrypted", Sentinel: ErrMP4Encrypted, Codec: info.videoCodec, Detail: "DRM-encrypted MP4 track is not supported"}
	case info.dataAt < 0:
		info.err = &mp4Error{Code: "invalid_container", Sentinel: ErrMP4InvalidContainer, Detail: "missing mdat box"}
	case !info.hasVideo:
		info.err = &mp4Error{Code: "no_video", Sentinel: ErrMP4NoVideoTrack, Detail: "MP4 container has no video track"}
	case info.videoCodec != "" && !isSupportedMP4VideoCodec(info.videoCodec):
		info.err = &mp4Error{Code: "unsupported_codec", Sentinel: ErrMP4UnsupportedCodec, Codec: info.videoCodec, Detail: fmt.Sprintf("unsupported video codec %q", info.videoCodec)}
	case info.width <= 0 || info.height <= 0:
		info.err = &mp4Error{Code: "invalid_container", Sentinel: ErrMP4InvalidContainer, Detail: "video track has invalid dimensions"}
	}
	return info
}

// Place a trailing moov box before the first mdat and move affected chunk
// offsets by exactly that many bytes. Two decoders use independent readers.
func movieReader(data []byte) io.Reader {
	r, _, _ := movieReaderChecked(data)
	return r
}

func movieReaderStrict(data []byte) (io.Reader, movieInfo, error) {
	info, err := parseMP4(data)
	if err != nil {
		return nil, info, err
	}
	r, _, _ := movieReaderWithInfo(data, info)
	return r, info, nil
}

func movieReaderChecked(data []byte) (io.Reader, movieInfo, bool) {
	if len(data) == 0 || len(data) > maxClipBytes {
		return bytes.NewReader(nil), movieInfo{dataAt: -1}, false
	}
	info := inspectMovie(data)
	return movieReaderWithInfo(data, info)
}

func movieReaderWithInfo(data []byte, info movieInfo) (io.Reader, movieInfo, bool) {
	m, start := info.meta, info.dataAt
	if m.end == 0 || start < 0 || m.start <= start || info.fragmented || m.end-m.start > 16<<20 || binary.BigEndian.Uint32(data[m.start:]) == 0 {
		return bytes.NewReader(data), info, false
	}
	meta := bytes.Clone(data[m.start:m.end])
	var update func([]byte, int) bool
	update = func(p []byte, depth int) bool {
		if depth > maxMP4Depth {
			return false
		}
		return walkMediaBoxesLimited(p, maxMP4Boxes, func(b mediaBox) bool {
			sub := p[b.body:b.end]
			switch b.kind {
			case "trak", "mdia", "minf", "stbl":
				return update(sub, depth+1)
			case "cmov", "saio":
				return false
			case "stco", "co64":
				size := 4
				if b.kind == "co64" {
					size = 8
				}
				if len(sub) < 8 {
					return false
				}
				count := int(binary.BigEndian.Uint32(sub[4:]))
				if count < 0 || count > (len(sub)-8)/size {
					return false
				}
				for n := 0; n < count; n++ {
					dst := sub[8+n*size:]
					off := uint64(binary.BigEndian.Uint32(dst))
					if size == 8 {
						off = binary.BigEndian.Uint64(dst)
					}
					if off >= uint64(len(data)) || off >= uint64(m.start) && off < uint64(m.end) {
						return false
					}
					if off >= uint64(start) && off < uint64(m.start) {
						off += uint64(len(meta))
					}
					if size == 8 {
						binary.BigEndian.PutUint64(dst, off)
					} else if off <= math.MaxUint32 {
						binary.BigEndian.PutUint32(dst, uint32(off))
					} else {
						return false
					}
				}
			}
			return true
		})
	}
	if !update(meta[m.body-m.start:], 0) {
		return bytes.NewReader(data), info, false
	}
	return io.MultiReader(bytes.NewReader(data[:start]), bytes.NewReader(meta), bytes.NewReader(data[start:m.start]), bytes.NewReader(data[m.end:])), info, true
}
