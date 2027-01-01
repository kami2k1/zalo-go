package filedialog

import (
	"errors"
	"testing"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestPhotoSaveAsWinDialogShorterResult(t *testing.T) {
	initial := "D:\\images\\Ảnh chụp màn hình dài.png"
	want := "E:\\tmp\\mới.png"
	for _, mode := range []string{"renamed", "cancel", "error"} {
		t.Run(mode, func(t *testing.T) {
			got, err := winMediaSavePath(initial, 123, func(d *openFileName) (bool, error) {
				buf := unsafe.Slice(d.name, d.nameSize)
				if d.owner != 123 || windows.UTF16ToString(buf) != initial || windows.UTF16PtrToString(d.defaultExt) != "png" || windows.UTF16PtrToString(d.filter) != "PNG Files" || d.flags&ofnNoChangeDir == 0 || d.flags&ofnAllowMultiSel != 0 {
					t.Fatal("incorrect native dialog configuration")
				}
				if mode == "cancel" {
					return false, nil
				}
				if mode == "error" {
					return false, errors.New("unavailable")
				}
				copy(buf, utf16.Encode([]rune(want+"\x00")))
				return true, nil
			})
			if mode == "renamed" && (err != nil || got != want) || mode == "cancel" && (err != nil || got != "") || mode == "error" && (err == nil || got != "") {
				t.Fatalf("got=%q err=%v", got, err)
			}
		})
	}
}
