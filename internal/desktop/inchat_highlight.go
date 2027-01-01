package desktop

import (
	"strings"
	"unicode/utf8"
)

// A highlighted phrase can cross either edge of a wrapped line. Match byte
// offsets rather than searching the line again. This also keeps substrings
// in earlier words and generated media labels from stealing the highlight.
func (v inChatPreview) fragments(line string, offset int) (string, string, string) {
	n := len(strings.TrimSuffix(line, "…"))
	a, b := max(0, v.start-offset), min(n, v.end-offset)
	if b <= a || a >= n || !utf8.RuneStart(line[a]) || b < len(line) && !utf8.RuneStart(line[b]) {
		return line, "", ""
	}
	return line[:a], line[a:b], line[b:]
}

func (v inChatPreview) drawText(x, y, w, style, rows int, file bool) {
	text := v.line
	if !file {
		text = v.prefix + text
		v.start += len(v.prefix)
		v.end += len(v.prefix)
	}
	if text == "" || w < 1 {
		return
	}
	lines := []string{text}
	if rows > 1 {
		lines = wrapText(text, w, rows)
	}
	offset := 0
	for i, s := range lines {
		line := trim(s, w, 14, style)
		left, hit, right := v.fragments(line, offset)
		px, cy := x, y+i*20
		clipPush(x, cy-11, w, 22)
		if left != "" {
			str(px, cy, 14, left, theme.fg, style)
			if hit != "" {
				px += width(left, 14, style)
			}
		}
		if hit != "" {
			str(px, cy, 14, hit, theme.accent, 1)
			px += width(hit, 14, 1)
		}
		if right != "" {
			str(px, cy, 14, right, theme.fg, style)
		}
		clipPop()
		offset = min(len(text), offset+len(s))
		for offset < len(text) && text[offset] == ' ' {
			offset++
		}
	}
}
