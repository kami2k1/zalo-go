package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"
)

type iconPos [2]int

type emojiPackMetadata struct {
	Order       []string            `json:"order"`
	Sections    []int               `json:"sections"`
	ZaloAliases []string            `json:"zaloAliases"`
	SG          map[string][]string `json:"sg"`
}

var emojiIndex map[string]iconPos
var iconData io.ReaderAt
var startData int64
var longestEmoji map[rune]int
var zaloEmoticonIndex map[string]iconPos
var longestZaloEmoticon map[byte]int
var emojiPackOrder []string
var emojiPackSections []int
var emojiSectionByKey map[string]int
var emojiOrderRank map[string]int
var emojiSGIndex map[string][]string
var emojiKeywordsByKey map[string]string

func initIcons() {
	file, e := files.Open("assets/emoji.pack")
	if e != nil {
		emojiIndex = make(map[string]iconPos)
		return
	}
	iconData = file.(io.ReaderAt)
	var h [4]byte
	_, e = iconData.ReadAt(h[:], 0)
	must(e)
	n := binary.LittleEndian.Uint32(h[:])
	startData = int64(n) + 4
	b := make([]byte, n)
	_, e = iconData.ReadAt(b, 4)
	must(e)
	emojiIndex = nil
	must(json.Unmarshal(b, &emojiIndex))
	longestEmoji = make(map[rune]int)
	zaloEmoticonIndex = make(map[string]iconPos)
	longestZaloEmoticon = make(map[byte]int)
	for text, pos := range emojiIndex {
		r, _ := utf8.DecodeRuneInString(text)
		longestEmoji[r] = max(longestEmoji[r], len(text))
		if len(text) >= 2 && isASCIIString(text) && !strings.HasPrefix(text, "/") {
			zaloEmoticonIndex[text] = pos
			longestZaloEmoticon[text[0]] = max(longestZaloEmoticon[text[0]], len(text))
		}
	}
	// Read optional trailing ZEM1 gzipped catalog metadata (canonical emoji-pos.json order + sg_emo.json).
	emojiPackOrder = nil
	emojiPackSections = nil
	emojiSectionByKey = make(map[string]int)
	emojiOrderRank = make(map[string]int)
	emojiSGIndex = nil
	emojiKeywordsByKey = nil
	if st, statErr := file.Stat(); statErr == nil && st.Size() >= startData+8 {
		var tail [8]byte
		if _, rErr := iconData.ReadAt(tail[:], st.Size()-8); rErr == nil && string(tail[4:8]) == "ZEM1" {
			metaLen := int64(binary.LittleEndian.Uint32(tail[0:4]))
			metaOff := st.Size() - 8 - metaLen
			if metaLen > 0 && metaOff >= startData {
				gzBuf := make([]byte, metaLen)
				if _, rErr := iconData.ReadAt(gzBuf, metaOff); rErr == nil {
					if zr, zErr := gzip.NewReader(bytes.NewReader(gzBuf)); zErr == nil {
						rawMeta, readErr := io.ReadAll(zr)
						_ = zr.Close()
						var meta emojiPackMetadata
						if readErr == nil && json.Unmarshal(rawMeta, &meta) == nil && len(meta.Order) > 0 {
							emojiPackOrder = meta.Order
							emojiPackSections = meta.Sections
							emojiSGIndex = meta.SG
							for idx, key := range meta.Order {
								emojiOrderRank[key] = idx
								secTab := 2
								for sIdx, start := range meta.Sections {
									if idx >= start {
										secTab = 2 + sIdx
									}
								}
								emojiSectionByKey[key] = secTab
							}
							for _, alias := range meta.ZaloAliases {
								emojiSectionByKey[alias] = 2
							}
						}
					}
				}
			}
		}
	}
}

func isEmoticonBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// zaloEmoticonAt matches Zalo native emoticons at index i in s:
//   - "/-*" shortcodes via shortcodeAt (anywhere outside a trailing ASCII word)
//   - classic ASCII Zalo emoticons (":)", ":))", ":d", ":-*", "8-)", "_()_", etc.)
//     strictly on whitespace/string boundaries so timestamps ("14:30") and URLs are never corrupted.
func zaloEmoticonAt(s string, i int) (iconPos, int) {
	if i < 0 || i >= len(s) {
		return iconPos{}, 0
	}
	if s[i] == '/' {
		return shortcodeAt(s[i:])
	}
	if s[i] >= 0x80 {
		return iconPos{}, 0
	}
	ensureIcons()
	maxLen := longestZaloEmoticon[s[i]]
	if maxLen < 2 {
		return iconPos{}, 0
	}
	if i > 0 && !isEmoticonBoundary(s[i-1]) {
		return iconPos{}, 0
	}
	rem := len(s) - i
	for n := min(rem, maxLen); n >= 2; n-- {
		end := i + n
		if end < len(s) && !isEmoticonBoundary(s[end]) {
			continue
		}
		if pos, ok := zaloEmoticonIndex[s[i:end]]; ok {
			return pos, n
		}
	}
	return iconPos{}, 0
}

func ensureIcons() {
	if emojiIndex == nil {
		initIcons()
	}
}

func isSkinTone(r rune) bool {
	return r >= 0x1f3fb && r <= 0x1f3ff
}

func shortcodeAt(s string) (iconPos, int) {
	if len(s) < 3 || s[0] != '/' {
		return iconPos{}, 0
	}
	ensureIcons()
	for n := min(len(s), longestEmoji['/']); n >= 2; n-- {
		if pos, ok := emojiIndex[s[:n]]; ok {
			if n < len(s) && ((s[n] >= 'a' && s[n] <= 'z') || (s[n] >= 'A' && s[n] <= 'Z')) {
				continue
			}
			return pos, n
		}
	}
	return iconPos{}, 0
}

func stripEmojiModifiers(s string, stripTone, stripVS bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if stripVS && (r == 0xfe0f || r == 0xfe0e) {
			continue
		}
		if stripTone && isSkinTone(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func lookupEmojiUnit(u string) (iconPos, bool) {
	if u == "" {
		return iconPos{}, false
	}
	if pos, ok := emojiIndex[u]; ok {
		return pos, true
	}
	noVS := stripEmojiModifiers(u, false, true)
	if noVS != u {
		if pos, ok := emojiIndex[noVS]; ok {
			return pos, true
		}
	}
	noTone := stripEmojiModifiers(u, true, false)
	if noTone != u {
		if pos, ok := emojiIndex[noTone]; ok {
			return pos, true
		}
	}
	noBoth := stripEmojiModifiers(u, true, true)
	if noBoth != u && noBoth != noVS && noBoth != noTone {
		if pos, ok := emojiIndex[noBoth]; ok {
			return pos, true
		}
	}
	// Keycap without VS16 (e.g., "1\u20e3" -> "1\ufe0f\u20e3").
	if strings.ContainsRune(u, 0x20e3) && !strings.ContainsRune(u, 0xfe0f) {
		r, sz := utf8.DecodeRuneInString(u)
		if sz > 0 {
			withVS := string(r) + "\ufe0f" + u[sz:]
			if pos, ok := emojiIndex[withVS]; ok {
				return pos, true
			}
		}
	}
	// Map gender-neutral person (U+1F9D1) to bundled person silhouette when inside ZWJ.
	if noBoth == "\U0001f9d1" {
		if pos, ok := emojiIndex["\U0001f468"]; ok {
			return pos, true
		}
	}
	return iconPos{}, false
}

func matchEmojiCluster(cl string) (mainPos, badgePos iconPos, tone rune, ok bool) {
	if cl == "" {
		return iconPos{}, iconPos{}, 0, false
	}
	r, _ := utf8.DecodeRuneInString(cl)
	if r < 128 && !strings.ContainsRune(cl, 0x20e3) {
		return iconPos{}, iconPos{}, 0, false
	}
	ensureIcons()
	for _, rr := range cl {
		if isSkinTone(rr) && tone == 0 {
			tone = rr
		}
	}
	if pos, hit := lookupEmojiUnit(cl); hit {
		return pos, iconPos{}, tone, true
	}
	// Compound ZWJ emoji cluster not prebaked as a single PNG in emoji.pack
	// (e.g., 👨‍💻, 👩🏽‍💻, 🏳️‍🌈, 🧑‍🚀): keep as ONE atomic inline unit using the
	// primary emoji + optional secondary badge icon.
	if strings.ContainsRune(cl, 0x200d) {
		parts := strings.Split(cl, "\u200d")
		for _, part := range parts {
			if part == "" {
				continue
			}
			pos, hit := lookupEmojiUnit(part)
			if !hit {
				continue
			}
			if mainPos[1] == 0 {
				mainPos = pos
			} else if badgePos[1] == 0 && pos != mainPos {
				badgePos = pos
			}
		}
		if mainPos[1] != 0 {
			return mainPos, badgePos, tone, true
		}
	}
	return iconPos{}, iconPos{}, 0, false
}

func emojiAt(s string) (iconPos, int) {
	if s == "" {
		return iconPos{}, 0
	}
	if s[0] < 128 {
		if pos, count := zaloEmoticonAt(s, 0); count != 0 {
			return pos, count
		}
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r < 128 && !(r >= '0' && r <= '9') && r != '#' && r != '*' {
		return iconPos{}, 0
	}
	cl, _, _, _ := uniseg.FirstGraphemeClusterInString(s, -1)
	if pos, _, _, ok := matchEmojiCluster(cl); ok {
		return pos, len(cl)
	}
	ensureIcons()
	_, size := utf8.DecodeRuneInString(s)
	for n := min(len(s), longestEmoji[r]); n >= size; n-- {
		if pos, ok := emojiIndex[s[:n]]; ok {
			return pos, n
		}
	}
	return iconPos{}, 0
}

func emojiImage(pos iconPos) *image.NRGBA {
	ensureIcons()
	d := make([]byte, pos[1])
	_, e := iconData.ReadAt(d, startData+int64(pos[0]))
	must(e)
	src, e := png.Decode(bytes.NewReader(d))
	must(e)
	dst := image.NewNRGBA(src.Bounds())
	draw.Draw(dst, dst.Bounds(), src, image.Point{}, draw.Src)
	return dst
}

func skinToneRGB(tone rune) (uint8, uint8, uint8, bool) {
	switch tone {
	case 0x1f3fb: // Light
		return 0xfa, 0xdc, 0xbc, true
	case 0x1f3fc: // Medium-Light
		return 0xe0, 0xbb, 0x95, true
	case 0x1f3fd: // Medium
		return 0xbf, 0x8f, 0x68, true
	case 0x1f3fe: // Medium-Dark
		return 0x9b, 0x64, 0x3d, true
	case 0x1f3ff: // Dark
		return 0x59, 0x45, 0x39, true
	default:
		return 0, 0, 0, false
	}
}

func applySkinTone(im *image.NRGBA, tone rune) {
	tr, tg, tb, ok := skinToneRGB(tone)
	if !ok || im == nil {
		return
	}
	for i := 0; i < len(im.Pix); i += 4 {
		a := im.Pix[i+3]
		if a < 16 {
			continue
		}
		r, g, b := int(im.Pix[i]), int(im.Pix[i+1]), int(im.Pix[i+2])
		// Target classic emoji yellow skin pixels (high R & G, clearly lower B)
		// without recoloring blue/red/dark outlines or accessories.
		if r >= 150 && g >= 110 && r >= g-15 && r-b >= 55 && g-b >= 30 {
			lum := (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 215.0
			lum = clamp01(lum*0.85 + 0.2)
			im.Pix[i] = uint8(min(255, int(math.Round(float64(tr)*lum))))
			im.Pix[i+1] = uint8(min(255, int(math.Round(float64(tg)*lum))))
			im.Pix[i+2] = uint8(min(255, int(math.Round(float64(tb)*lum))))
		}
	}
}

// compositeEmojiImage builds a crisp 32x32 HiDPI bitmap for skin-tone or
// compound ZWJ emoji sequences not prebaked as a single PNG in emoji.pack.
func compositeEmojiImage(mainPos, badgePos iconPos, tone rune) *image.NRGBA {
	const dim = 32
	baseSrc := emojiImage(mainPos)
	dst := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	if baseSrc.Bounds().Dx() == dim && baseSrc.Bounds().Dy() == dim {
		draw.Draw(dst, dst.Bounds(), baseSrc, baseSrc.Bounds().Min, draw.Src)
	} else {
		xdraw.CatmullRom.Scale(dst, dst.Bounds(), baseSrc, baseSrc.Bounds(), draw.Src, nil)
	}
	if tone != 0 {
		applySkinTone(dst, tone)
	}
	if badgePos[1] != 0 {
		badgeSrc := emojiImage(badgePos)
		const bsz = 18
		bx, by := dim-bsz, dim-bsz
		// Subtle circular halo so the ZWJ profession/object badge stays legible.
		for j := 0; j < bsz; j++ {
			for i := 0; i < bsz; i++ {
				al := circleAlphaAt(i, j, bsz)
				if al == 0 {
					continue
				}
				idx := (by+j)*dst.Stride + (bx+i)*4
				blend := uint32(al) * 195 / 255
				inv := 255 - blend
				dst.Pix[idx] = uint8((uint32(dst.Pix[idx])*inv + 255*blend) / 255)
				dst.Pix[idx+1] = uint8((uint32(dst.Pix[idx+1])*inv + 255*blend) / 255)
				dst.Pix[idx+2] = uint8((uint32(dst.Pix[idx+2])*inv + 255*blend) / 255)
				if uint8(blend) > dst.Pix[idx+3] {
					dst.Pix[idx+3] = uint8(blend)
				}
			}
		}
		scaledBadge := image.NewNRGBA(image.Rect(0, 0, bsz-2, bsz-2))
		xdraw.CatmullRom.Scale(scaledBadge, scaledBadge.Bounds(), badgeSrc, badgeSrc.Bounds(), draw.Src, nil)
		draw.Draw(dst, image.Rect(bx+1, by+1, bx+bsz-1, by+bsz-1), scaledBadge, image.Point{}, draw.Over)
	}
	return dst
}

func drawEmoji(pos iconPos, x, cy, size int) {
	k := key{4, pos[0], 0, ""}
	t := textures[k]
	if t == nil {
		im := emojiImage(pos)
		t = uploadScaled(k, im, im.Rect.Dx(), im.Rect.Dy(), true)
	}
	t.frame = frame
	targetRect = rr(x, cy-size/2, size, size)
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	if api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
	check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
}

func drawEmojiPiece(p piece, x, cy, size int) {
	if p.badge[1] == 0 && p.tone == 0 {
		drawEmoji(p.icon, x, cy, size)
		return
	}
	h := fnv.New32a()
	var buf [12]byte
	binary.LittleEndian.PutUint32(buf[0:4], uint32(p.icon[0]))
	binary.LittleEndian.PutUint32(buf[4:8], uint32(p.badge[0]))
	binary.LittleEndian.PutUint32(buf[8:12], uint32(p.tone))
	_, _ = h.Write(buf[:])
	k := key{4, int(h.Sum32() & 0x7fffffff), 1, fmt.Sprintf("%d:%d:%x", p.icon[0], p.badge[0], p.tone)}
	t := textures[k]
	if t == nil {
		t = uploadScaled(k, compositeEmojiImage(p.icon, p.badge, p.tone), 32, 32, true)
	}
	t.frame = frame
	targetRect = rr(x, cy-size/2, size, size)
	check(api.SetTextureColorMod(t.id, 255, 255, 255))
	if api.SetTextureAlphaMod != nil {
		check(api.SetTextureAlphaMod(t.id, 255))
	}
	check(api.RenderCopy(renderer, t.id, &t.src, &targetRect))
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func isStylizedCompatRune(r rune) bool {
	if r >= 0x1d400 && r <= 0x1d7ff {
		return true
	}
	if r >= 0x1f130 && r <= 0x1f189 {
		return true
	}
	// Normalize mathematical letterlikes (U+2100..U+214F) while preserving
	// emoji-capable codepoints like ™ (U+2122) and ℹ (U+2139).
	if r >= 0x2100 && r <= 0x214f && r != 0x2122 && r != 0x2139 {
		return true
	}
	return false
}

func isVietnameseToneMark(r rune) bool {
	switch r {
	case 0x0300, 0x0301, 0x0303, 0x0309, 0x0323:
		return true
	}
	return false
}

func isVietnameseVowelModifier(r rune) bool {
	return r == 0x0302 || r == 0x0306 || r == 0x031b
}

// canonicalizeVietnameseMarks reorders non-canonical Vietnamese combining mark
// pairs (e.g. a + acute(0301) + circumflex(0302), both ccc=230, or precomposed
// á + 0302) so standard NFC composition produces the exact precomposed glyph (ấ).
func canonicalizeVietnameseMarks(s string) string {
	needsReorder := false
	var prev rune
	for _, r := range s {
		if isVietnameseVowelModifier(r) && (isVietnameseToneMark(prev) || prev > 0x7f) {
			needsReorder = true
			break
		}
		prev = r
	}
	if !needsReorder {
		if !norm.NFC.IsNormalString(s) {
			return norm.NFC.String(s)
		}
		return s
	}
	nfd := norm.NFD.String(s)
	rs := []rune(nfd)
	for i := 0; i < len(rs); i++ {
		if !isVietnameseVowelModifier(rs[i]) {
			continue
		}
		j := i
		for j > 0 && isVietnameseToneMark(rs[j-1]) {
			rs[j], rs[j-1] = rs[j-1], rs[j]
			j--
		}
	}
	return norm.NFC.String(string(rs))
}

// Display substitutions never change the source text used by copy or sync.
func displayText(s string) string {
	if isASCIIString(s) {
		return s
	}
	hasCompat := false
	for _, r := range s {
		if isStylizedCompatRune(r) {
			hasCompat = true
			break
		}
	}
	if hasCompat {
		var b strings.Builder
		b.Grow(len(s))
		for _, r := range s {
			if isStylizedCompatRune(r) {
				b.WriteString(norm.NFKC.String(string(r)))
			} else {
				b.WriteRune(r)
			}
		}
		s = b.String()
	}
	return canonicalizeVietnameseMarks(s)
}

type piece struct {
	text  string
	icon  iconPos
	badge iconPos
	tone  rune
}

var piecesCache = map[string][]piece{}

func pieces(s string) []piece {
	if s == "" {
		return nil
	}
	if a, ok := piecesCache[s]; ok {
		return a
	}
	original := s
	s = displayText(s)
	var a []piece
	var textBuf strings.Builder
	flushText := func() {
		if textBuf.Len() > 0 {
			a = append(a, piece{text: textBuf.String()})
			textBuf.Reset()
		}
	}
	for i := 0; i < len(s); {
		if s[i] < 128 {
			if pos, count := zaloEmoticonAt(s, i); count != 0 {
				flushText()
				a = append(a, piece{icon: pos})
				i += count
				continue
			}
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		if r < 128 && !(r >= '0' && r <= '9') && r != '#' && r != '*' {
			if unicode.IsControl(r) {
				if unicode.IsSpace(r) {
					textBuf.WriteByte(' ')
				}
			} else {
				textBuf.WriteByte(s[i])
			}
			i += n
			continue
		}
		cl, _, _, _ := uniseg.FirstGraphemeClusterInString(s[i:], -1)
		if cl == "" {
			i += n
			continue
		}
		if mainPos, badgePos, tone, ok := matchEmojiCluster(cl); ok {
			flushText()
			a = append(a, piece{icon: mainPos, badge: badgePos, tone: tone})
			i += len(cl)
			continue
		}
		if len(cl) == n {
			skip := r == 0xfe0f || r == 0xfe0e || r == 0x200d || r == 0x200b || r == 0x2060 || isSkinTone(r) || unicode.IsControl(r)
			if skip {
				if unicode.IsSpace(r) {
					textBuf.WriteByte(' ')
				}
				i += n
				continue
			}
			textBuf.WriteString(cl)
			i += n
			continue
		}
		// Multi-rune non-pack cluster (e.g., uncomposed mark or newer Unicode emoji):
		// strip invisible format joiners only when not part of a visible base, keep readable runes.
		cleaned := stripEmojiModifiers(cl, false, true)
		if cleaned != "" {
			textBuf.WriteString(cleaned)
		}
		i += len(cl)
	}
	flushText()
	if len(piecesCache) > 512 {
		clear(piecesCache)
	}
	if len(original) < 1024 {
		piecesCache[original] = a
	}
	return a
}

func width(s string, sz, style int) int {
	if s == "" {
		return 0
	}
	n := 0
	for _, p := range pieces(s) {
		if p.text != "" {
			n += plainWidth(p.text, sz, style)
		} else {
			n += sz + 3
		}
	}
	return n
}

func str(x, cy, sz int, s string, c uint32, style int) {
	if s == "" {
		return
	}
	for _, p := range pieces(s) {
		if p.text != "" {
			plainStr(x, cy, sz, p.text, c, style)
			x += plainWidth(p.text, sz, style)
		} else {
			drawEmojiPiece(p, x, cy, sz+2)
			x += sz + 3
		}
	}
}

// Rich typography styles & metrics (matching Zalo PC CSS line-height & RTF styles).
type textStyle uint8

const (
	textRegular   textStyle = 0
	textBold      textStyle = 1 << iota // Bold 700
	textItalic                          // Italic slant
	textUnderline                       // Baseline underline
	textStrike                          // Strikethrough
	textSemibold                        // Semibold 500/600 (Zalo UI labels)
	textLight                           // Light 200
	textSemilight                       // Semilight 300
)

type textMetrics struct {
	width      int
	height     int
	ascent     int
	descent    int
	lineHeight int
	underlineY int
	strikeY    int
	strokeH    int
}

func styleCode(st textStyle) int {
	italic := st&textItalic != 0
	if st&textBold != 0 {
		if italic {
			return 8
		}
		return 7
	}
	if st&textSemibold != 0 {
		if italic {
			return 6
		}
		return 1
	}
	if italic {
		return 5
	}
	if st&textLight != 0 {
		return 9
	}
	if st&textSemilight != 0 {
		return 10
	}
	return 0
}

func measureText(s string, sz int, st textStyle) textMetrics {
	code := styleCode(st)
	f := getFace(code, sz)
	m := f.Metrics()
	asc := m.Ascent.Ceil()
	desc := m.Descent.Ceil()
	h := m.Height.Ceil()
	lh := max(h+2, int(math.Round(float64(sz)*1.5)))
	stroke := max(1, sz/14)
	// Relative to vertical center cy used by str()/plainStr():
	// baseline sits at cy + (asc - desc)/2.
	baselineOff := (asc - desc) / 2
	underlineY := baselineOff + max(1, desc/3)
	strikeY := baselineOff - max(2, asc*35/100)
	return textMetrics{
		width:      width(s, sz, code),
		height:     h,
		ascent:     asc,
		descent:    desc,
		lineHeight: lh,
		underlineY: underlineY,
		strikeY:    strikeY,
		strokeH:    stroke,
	}
}

func drawStyledText(x, cy, sz int, s string, c uint32, st textStyle) int {
	if s == "" {
		return 0
	}
	m := measureText(s, sz, st)
	str(x, cy, sz, s, c, styleCode(st))
	if st&textUnderline != 0 && m.width > 0 {
		fill(x, cy+m.underlineY, m.width, m.strokeH, c)
	}
	if st&textStrike != 0 && m.width > 0 {
		fill(x, cy+m.strikeY, m.width, m.strokeH, c)
	}
	return m.width
}

// displayClusters splits a single line into atomic visual units (Zalo shortcodes
// + UAX #29 grapheme clusters) so wrapping and truncation never split Vietnamese
// combining diacritics, flags, skin-tone modifiers, or ZWJ emoji.
func displayClusters(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	for i := 0; i < len(s); {
		if s[i] < 128 {
			if _, count := zaloEmoticonAt(s, i); count != 0 {
				out = append(out, s[i:i+count])
				i += count
				continue
			}
		}
		cl, _, _, _ := uniseg.FirstGraphemeClusterInString(s[i:], -1)
		if cl == "" {
			_, n := utf8.DecodeRuneInString(s[i:])
			out = append(out, s[i:i+n])
			i += n
			continue
		}
		out = append(out, cl)
		i += len(cl)
	}
	return out
}

// truncateText truncates s to fit within maxW pixels using an ellipsis ("…")
// without ever splitting a Unicode grapheme cluster, Vietnamese combining mark,
// Zalo shortcode, or ZWJ/skin-tone emoji.
func truncateText(s string, maxW, sz, style int) string {
	s = displayText(s)
	if s == "" || maxW <= 0 {
		return ""
	}
	if width(s, sz, style) <= maxW {
		return s
	}
	const ell = "…"
	if width(ell, sz, style) > maxW {
		return ""
	}
	clusters := displayClusters(s)
	lo, hi := 0, len(clusters)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimRight(strings.Join(clusters[:mid], ""), " \t") + ell
		if width(cand, sz, style) <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return strings.TrimRight(strings.Join(clusters[:lo], ""), " \t") + ell
}

// wrapLines performs accurate grapheme-cluster-safe multi-line wrapping with
// word-boundary preference, clean hard-break fallback for unbroken long tokens,
// and truncation ellipsis when maxLines > 0 is exceeded.
func wrapLines(s string, maxW, sz, style, maxLines int) []string {
	if maxW <= 0 {
		return nil
	}
	s = displayText(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
	if s == "" {
		return []string{""}
	}
	paragraphs := strings.Split(s, "\n")
	lines := make([]string, 0, len(paragraphs))
	overflow := false
	for pi, para := range paragraphs {
		if maxLines > 0 && len(lines) >= maxLines {
			overflow = true
			break
		}
		if para == "" {
			lines = append(lines, "")
			continue
		}
		clusters := displayClusters(para)
		idx := 0
		for idx < len(clusters) {
			if maxLines > 0 && len(lines) >= maxLines {
				overflow = true
				break
			}
			// Skip leading spaces on wrapped continuation lines.
			if idx > 0 {
				for idx < len(clusters) && (clusters[idx] == " " || clusters[idx] == "\t") {
					idx++
				}
				if idx >= len(clusters) {
					break
				}
			}
			rem := clusters[idx:]
			// Binary search max cluster count fitting in maxW.
			lo, hi := 1, len(rem)
			for lo < hi {
				mid := (lo + hi + 1) / 2
				if width(strings.Join(rem[:mid], ""), sz, style) <= maxW {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			take := lo
			// Prefer word-boundary break when not taking the entire remainder.
			if take < len(rem) {
				breakAt := -1
				for j := take; j > 0; j-- {
					c := rem[j-1]
					if c == " " || c == "\t" {
						breakAt = j - 1
						break
					}
					if c == "-" && j > 1 {
						breakAt = j
						break
					}
				}
				if breakAt > 0 {
					take = breakAt
				}
			}
			line := strings.TrimRight(strings.Join(rem[:take], ""), " \t")
			lines = append(lines, line)
			idx += take
			// Advance past the whitespace separator we broke on.
			for idx < len(clusters) && (clusters[idx] == " " || clusters[idx] == "\t") {
				idx++
			}
		}
		if overflow {
			break
		}
		if maxLines > 0 && len(lines) == maxLines && pi+1 < len(paragraphs) {
			overflow = true
			break
		}
	}
	if overflow && maxLines > 0 && len(lines) == maxLines {
		last := strings.TrimRight(lines[maxLines-1], " \t")
		if width(last+"…", sz, style) <= maxW {
			lines[maxLines-1] = last + "…"
		} else {
			lines[maxLines-1] = truncateText(last, maxW, sz, style)
		}
	}
	return lines
}

func drawWrappedText(x, topY, maxW, sz int, s string, c uint32, st textStyle, maxLines int) int {
	lines := wrapLines(s, maxW, sz, styleCode(st), maxLines)
	if len(lines) == 0 {
		return 0
	}
	m := measureText("Ag", sz, st)
	for i, line := range lines {
		cy := topY + i*m.lineHeight + m.lineHeight/2
		drawStyledText(x, cy, sz, line, c, st)
	}
	return len(lines) * m.lineHeight
}

// Read font tables on demand. A missing glyph in the small bundled fonts
// must not turn all text in the line into empty squares.
type fallbackFace struct {
	font.Face
	size          int
	dpi           float64
	letterSpacing fixed.Int26_6
	choices       map[rune]font.Face
}

var extras = map[string]*opentype.Font{}
var extraFaces = map[string]font.Face{}
var extraRasterFaces = map[string]font.Face{}

func systemFace(path string, sz int) font.Face {
	return systemFaceDPI(path, sz, 72)
}

func systemFaceDPI(path string, sz int, dpi float64) font.Face {
	if dpi <= 0 {
		dpi = 72
	}
	cache := extraFaces
	key := fmt.Sprint(path, "/", sz)
	if math.Abs(dpi-72) > 0.1 {
		cache = extraRasterFaces
		key = fmt.Sprintf("%s/%d@%.1f", path, sz, dpi)
	}
	if f, ok := cache[key]; ok {
		return f
	}
	ft, ok := extras[path]
	if !ok {
		f, err := os.Open(path)
		if err == nil {
			if strings.HasSuffix(path, ".ttc") {
				col, err := opentype.ParseCollectionReaderAt(f)
				if err == nil {
					ft, _ = col.Font(0)
				}
			} else {
				ft, _ = opentype.ParseReaderAt(f)
			}
			if ft == nil {
				f.Close()
			}
		}
		extras[path] = ft
	}
	if ft == nil {
		cache[key] = nil
		return nil
	}
	face := newSFNTFace(ft, sz, dpi, font.HintingNone, uiLetterSpacingPx)
	cache[key] = face
	return face
}

func (f *fallbackFace) pick(r rune) font.Face {
	if r < 128 {
		return f.Face
	}
	if hit, ok := f.choices[r]; ok {
		return hit
	}
	chosen := f.Face
	if _, ok := chosen.GlyphAdvance(r); !ok {
		names := []string{"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf", "/usr/share/fonts/truetype/noto/NotoSansSymbols2-Regular.ttf", "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc", "/usr/share/fonts/truetype/noto/NotoEmoji-Regular.ttf"}
		if runtime.GOOS == "windows" {
			dir := filepath.Join(os.Getenv("SystemRoot"), "Fonts")
			names = []string{"segoeui.ttf", "seguisym.ttf", "seguiemj.ttf", "msyh.ttc", "malgun.ttf", "simsun.ttc"}
			for i := range names {
				names[i] = filepath.Join(dir, names[i])
			}
		}
		dpi := f.dpi
		if dpi <= 0 {
			dpi = 72
		}
		for _, path := range names {
			if alt := systemFaceDPI(path, f.size, dpi); alt != nil {
				if _, ok := alt.GlyphAdvance(r); ok {
					chosen = alt
					break
				}
			}
		}
	}
	if len(f.choices) >= 2048 {
		clear(f.choices)
	}
	f.choices[r] = chosen
	return chosen
}

func (f *fallbackFace) Glyph(dot fixed.Point26_6, r rune) (image.Rectangle, image.Image, image.Point, fixed.Int26_6, bool) {
	return f.pick(r).Glyph(dot, r)
}
func (f *fallbackFace) GlyphAdvance(r rune) (fixed.Int26_6, bool) { return f.pick(r).GlyphAdvance(r) }
func (f *fallbackFace) GlyphBounds(r rune) (fixed.Rectangle26_6, fixed.Int26_6, bool) {
	return f.pick(r).GlyphBounds(r)
}
func (f *fallbackFace) Kern(a, b rune) fixed.Int26_6 {
	fa := f.pick(a)
	if fa == f.pick(b) {
		return fa.Kern(a, b)
	}
	return f.letterSpacing
}
