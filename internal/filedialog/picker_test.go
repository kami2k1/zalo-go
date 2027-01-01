package filedialog

import (
	"encoding/binary"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func encodeUTF16LE(stringsWithNulls ...string) []byte {
	var units []uint16
	for _, s := range stringsWithNulls {
		units = append(units, utf16.Encode([]rune(s))...)
		units = append(units, 0)
	}
	units = append(units, 0)
	out := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], u)
	}
	return out
}

func TestMediaToolsNativePickerFiltersAndParsing(t *testing.T) {
	// Verify all three filter modes exist and contain expected pairs (including *.gif).
	mediaSpec := pickerFilterSpec(true, true)
	if len(mediaSpec) < 4 || !strings.Contains(mediaSpec[1], ".mp4") || !strings.Contains(mediaSpec[1], ".png") || !strings.Contains(mediaSpec[1], ".gif") {
		t.Fatalf("unexpected photo+multi filter spec: %v", mediaSpec)
	}
	photoSpec := pickerFilterSpec(true, false)
	if len(photoSpec) != 2 || strings.Contains(photoSpec[1], ".mp4") || !strings.Contains(photoSpec[1], ".webp") || !strings.Contains(photoSpec[1], ".gif") {
		t.Fatalf("unexpected photo-only filter spec: %v", photoSpec)
	}
	allSpec := pickerFilterSpec(false, true)
	if len(allSpec) != 2 || !strings.Contains(allSpec[1], "*") {
		t.Fatalf("unexpected all-files filter spec: %v", allSpec)
	}

	if runtime.GOOS == "windows" {
		// Cancel / empty buffer.
		if paths, err := pickerParseOutput([]byte{0, 0}, true, ""); err != nil || len(paths) != 0 {
			t.Fatalf("expected empty cancel result: paths=%v err=%v", paths, err)
		}
		// Single file selected.
		singleRaw := encodeUTF16LE(`C:\Ảnh\Hồ sơ 2026.png`)
		gotSingle, err := pickerParseOutput(singleRaw, false, "")
		if err != nil || !slices.Equal(gotSingle, []string{`C:\Ảnh\Hồ sơ 2026.png`}) {
			t.Fatalf("single win picker parse failed: got=%v err=%v", gotSingle, err)
		}
		// Multi-file selection with deduplication.
		multiRaw := encodeUTF16LE(`C:\Photos`, "a.png", "clip.mp4", "a.png")
		gotMulti, err := pickerParseOutput(multiRaw, true, "")
		wantMulti := []string{filepath.Join(`C:\Photos`, "a.png"), filepath.Join(`C:\Photos`, "clip.mp4")}
		if err != nil || !slices.Equal(gotMulti, wantMulti) {
			t.Fatalf("multi win picker parse failed: got=%v want=%v err=%v", gotMulti, wantMulti, err)
		}
		// Path traversal in multi-file response must be rejected.
		badRaw := encodeUTF16LE(`C:\Photos`, `..\evil.exe`)
		if _, err := pickerParseOutput(badRaw, true, ""); err == nil {
			t.Fatal("expected path traversal rejection in multi-select")
		}
		// Multi-file buffer when multiple=false must be rejected.
		if _, err := pickerParseOutput(multiRaw, false, ""); err == nil {
			t.Fatal("expected rejection of multiple paths when multiple=false")
		}
		// Truncated buffer (no trailing NUL).
		trunc := []byte{'a', 0, 'b', 0}
		if _, err := pickerParseOutput(trunc, true, ""); err == nil {
			t.Fatal("expected truncated selection error")
		}
	} else {
		// Cancel / empty output.
		if paths, err := pickerParseOutput([]byte("\n"), true, "\x1f"); err != nil || len(paths) != 0 {
			t.Fatalf("expected empty cancel result on linux: paths=%v err=%v", paths, err)
		}
		// Single file with spaces.
		gotSingle, err := pickerParseOutput([]byte("/home/user/Ảnh đẹp 2026.png\n"), false, "\n")
		if err != nil || !slices.Equal(gotSingle, []string{"/home/user/Ảnh đẹp 2026.png"}) {
			t.Fatalf("linux single parse failed: got=%v err=%v", gotSingle, err)
		}
		// Zenity multi-file with \x1f separator + dedup.
		gotZenity, err := pickerParseOutput([]byte("/tmp/a.png\x1f/tmp/my video.mp4\x1f/tmp/a.png\n"), true, "\x1f")
		if err != nil || !slices.Equal(gotZenity, []string{"/tmp/a.png", "/tmp/my video.mp4"}) {
			t.Fatalf("zenity multi parse failed: got=%v err=%v", gotZenity, err)
		}
		// KDialog multi-file with newline separator.
		gotKDialog, err := pickerParseOutput([]byte("/tmp/1.jpg\n/tmp/2.webp\n"), true, "\n")
		if err != nil || !slices.Equal(gotKDialog, []string{"/tmp/1.jpg", "/tmp/2.webp"}) {
			t.Fatalf("kdialog multi parse failed: got=%v err=%v", gotKDialog, err)
		}
		// Reject embedded NUL byte.
		if _, err := pickerParseOutput([]byte("/tmp/a\x00b.png\n"), false, "\n"); err == nil {
			t.Fatal("expected NUL byte rejection")
		}
	}
}
