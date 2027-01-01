package search

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTermsPhraseVersusLegacyPrefixes(t *testing.T) {
	var q Terms
	q.Compile("đà na", false)
	if q.Empty() || !q.Matches("Tới Đa\u0300 — nẵng") || q.Matches("Đà hiện nay") || q.Matches("xđà nắng") {
		t.Fatal("wrong phrase prefix or boundary")
	}
	q.Compile("đà na", true)
	if !q.Matches("Nẵng và Đà Lạt") || q.Matches("Nanh đen") {
		t.Fatal("expected independent prefixes")
	}
	q.Compile("---", false)
	if !q.Empty() || q.Matches(" \t") || !q.Matches("đã lọc") {
		t.Fatal("old terms retained")
	}
}

func TestSnippetOffsetsAfterUnicodeNormalizationAndClipping(t *testing.T) {
	text := strings.Repeat("Nội dung cũ ", 10) + "ĐẶT — LỊCH CÔNG TÁC"
	s, a, b := Snippet(text, "dat li", 20, 24)
	if !strings.HasPrefix(s, "…") || !utf8.ValidString(s) || a < 0 || b < a || b > len(s) || s[a:b] != "ĐẶT — LỊ" {
		t.Fatalf("unexpected excerpt %q [%d..%d]", s, a, b)
	}
	_, a, b = Snippet("Tháng sáu", "ang", 20, 24)
	if a != 0 || b != 0 {
		t.Fatal("matched inside a word")
	}
}
