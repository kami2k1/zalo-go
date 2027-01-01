package main

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Resolve a normalized phrase to the original text. Only the last word may
// be a prefix. Byte offsets in the normalized query are not byte offsets in
// Vietnamese text, and a run of punctuation can represent a single space.
func inChatPhraseSpan(src, query string) (int, int) {
	var terms inChatTerms
	terms.compile(query, false)
	if len(terms.prefixes) == 0 {
		return 0, 0
	}
	q := terms.prefixes[0]
	hay := terms.normalize(src)
	pos := bytes.Index(hay, q)
	if pos < 0 {
		return 0, 0
	}
	first := bytes.Count(hay[:pos], []byte{' '})
	last := first + bytes.Count(q, []byte{' '}) - 1
	remain := utf8.RuneCount(q[bytes.LastIndexByte(q, ' ')+1:])
	start, word := -1, -1
	inWord := false
	for i, r := range src {
		if r >= 0x300 && r <= 0x36f {
			continue
		}
		if !(unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Co, r)) {
			inWord = false
			continue
		}
		if !inWord {
			word++
			inWord = true
			if word == first {
				start = i
			}
		}
		if word == last {
			remain--
			if remain <= 0 && start >= 0 {
				return start, i + utf8.RuneLen(r)
			}
		}
	}
	return 0, 0
}

func inChatSnippet(src, query string, columns, limit int) (string, int, int) {
	src = norm.NFC.String(strings.Join(strings.Fields(src), " "))
	start, end := inChatPhraseSpan(src, query)
	left := 0
	if start > 0 && utf8.RuneCountInString(src) > columns {
		left = start
		before := max(0, min(columns/4, (columns-utf8.RuneCountInString(src[start:end]))/2))
		for ; left > 0 && before > 0; before-- {
			_, size := utf8.DecodeLastRuneInString(src[:left])
			left -= size
		}
	}
	if limit < 1 {
		limit = max(120, columns*2)
	}
	body := src[left:]
	start -= left
	end -= left
	if left != 0 {
		body = "…" + body
		start += len("…")
		end += len("…")
	}
	n := 0
	for i := range body {
		if n >= limit {
			return body[:i] + "…", min(start, i), min(end, i)
		}
		n++
	}
	return body, start, end
}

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
