package desktop

import (
	"strings"
	"testing"
	"unicode/utf8"

	"zalo-go/internal/search"
)

func TestInChatHighlightMatchesWordPrefixAndOriginalBoundaries(t *testing.T) {
	for _, tc := range []struct{ src, q, hit string }{
		{"Chủ đề: Đề - cương tháng 3", "de cuo", "Đề - cươ"},
		{"Dự án ABC, mã BB-1234.pdf", "bb 123", "BB-123"},
		{"minhhoa; Hoa hồng và hoa giấy", "hoa ho", "Hoa hồ"},
		{"Xin chào… 🎬 video đề cương", "video de", "video đề"},
		{"Tìm,   ĐẶT LỊCH", "dat li", "ĐẶT LỊ"},
		{"abc-tặng", "bc", ""},
		{"Văn phòng _HCM", "---", ""},
	} {
		s, a, b := search.Snippet(tc.src, tc.q, 200, 200)
		if a < 0 || b > len(s) || b < a || s[a:b] != tc.hit {
			t.Fatalf("%q + %q => %q [%d:%d], want %q", tc.src, tc.q, s, a, b, tc.hit)
		}
	}
}

func TestInChatHighlightClipAndWrap(t *testing.T) {
	src := strings.Repeat("Tệp nhỏ đã gửi ", 100) + "Kế hoạch—tuyển dụng công ty"
	s, a, b := search.Snippet(src, "hoach tu", 23, 35)
	if !strings.HasPrefix(s, "…") || s[a:b] != "hoạch—tu" || !utf8.ValidString(s) {
		t.Fatalf("bad clipped match %q [%d:%d]", s, a, b)
	}
	s, a, b = search.Snippet("Xin chào ngày mới", "chao ng", 64, 100)
	v := inChatPreview{line: s, start: a, end: b}
	if left, hit, tail := v.fragments("Xin chào", 0); left != "Xin " || hit != "chào" || tail != "" {
		t.Fatalf("first line %q %q %q", left, hit, tail)
	}
	if left, hit, tail := v.fragments("ngày mới", len("Xin chào ")); left != "" || hit != "ng" || tail != "ày mới" {
		t.Fatalf("second line %q %q %q", left, hit, tail)
	}
	if left, hit, tail := v.fragments("Xin ch…", 0); left != "Xin " || hit != "ch" || tail != "…" {
		t.Fatalf("clip %q %q %q", left, hit, tail)
	}
}
