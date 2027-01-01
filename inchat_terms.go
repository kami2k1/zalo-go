package main

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// The shared worker asks SQLite for a phrase whose final token is a
// prefix (act 22), or ANDs individual prefixes for older accounts (act 1).
// Mirror those semantics over the existing archive without creating an
// unprotected second copy of the conversation text in an FTS database.
type inChatTerms struct {
	prefixes   [][]byte
	storage    []byte
	decomposed []byte
}

func (m *inChatTerms) compile(raw string, separate bool) {
	*m = inChatTerms{}
	q := m.normalize(raw)
	if len(q) <= 1 {
		return
	}
	if !separate {
		m.prefixes = [][]byte{bytes.Clone(q)}
		return
	}
	for _, word := range bytes.Fields(q) {
		m.prefixes = append(m.prefixes, append([]byte{' '}, word...))
	}
}

// Mark every word start with a space, including the first one. FTS5's
// unicode61 treats punctuation as separators. Reuse two private slices for
// the entire scan (including non-ASCII messages).
func (m *inChatTerms) normalize(s string) []byte {
	buf := append(m.storage[:0], ' ')
	if len(s) > 0 && !isInChatASCII(s) {
		m.decomposed = norm.NFD.AppendString(m.decomposed[:0], s)
		for src := m.decomposed; len(src) > 0; {
			ch, n := utf8.DecodeRune(src)
			src = src[n:]
			if ch < utf8.RuneSelf {
				buf = appendInChatASCII(buf, byte(ch))
				continue
			}
			switch {
			case ch == 'đ' || ch == 'Đ':
				buf = append(buf, 'd')
			case ch >= 0x300 && ch <= 0x36f:
				// Decomposed accents are not word boundaries.
			case unicode.IsLetter(ch) || unicode.IsNumber(ch) || unicode.Is(unicode.Co, ch):
				buf = utf8.AppendRune(buf, unicode.ToLower(ch))
			case buf[len(buf)-1] != ' ':
				buf = append(buf, ' ')
			}
		}
	} else {
		for i := 0; i < len(s); i++ {
			buf = appendInChatASCII(buf, s[i])
		}
	}
	if buf[len(buf)-1] == ' ' {
		buf = buf[:len(buf)-1]
	}
	m.storage = buf
	return buf
}

func isInChatASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func appendInChatASCII(buf []byte, c byte) []byte {
	switch {
	case c >= 'A' && c <= 'Z':
		return append(buf, c+'a'-'A')
	case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
		return append(buf, c)
	case buf[len(buf)-1] != ' ':
		return append(buf, ' ')
	}
	return buf
}

func (m *inChatTerms) matches(s string) bool {
	if len(m.prefixes) == 0 {
		return strings.TrimSpace(s) != ""
	}
	text := m.normalize(s)
	for _, q := range m.prefixes {
		if !bytes.Contains(text, q) {
			return false
		}
	}
	return true
}
