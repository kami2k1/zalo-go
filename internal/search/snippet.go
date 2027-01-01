package search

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
func phraseSpan(src, query string) (int, int) {
	var terms Terms
	terms.Compile(query, false)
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

// Snippet returns an excerpt and byte offsets for highlighting the first match.
// Both offsets refer to the returned excerpt, not to the original message.
func Snippet(src, query string, columns, limit int) (string, int, int) {
	src = norm.NFC.String(strings.Join(strings.Fields(src), " "))
	start, end := phraseSpan(src, query)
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
