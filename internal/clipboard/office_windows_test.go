package clipboard

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func TestClipboardRequiresMatchingText(t *testing.T) {
	s := "Đẹp 🎁\t02\r\nÔ 2"
	var raw []byte
	for _, unit := range utf16.Encode([]rune(s + "\x00")) {
		raw = binary.LittleEndian.AppendUint16(raw, unit)
	}
	if !matchesText(raw, "Đẹp 🎁\t02\nÔ 2") || matchesText(raw, "old") || matchesText(raw[:len(raw)-1], s) || matchesText(raw, "") {
		t.Fatal("accepted changed or partial clipboard")
	}
}
