package filedialog

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	ofnHideReadOnly    = 0x00000004
	ofnNoChangeDir     = 0x00000008
	ofnAllowMultiSel   = 0x00000200
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
	ofnExplorer        = 0x00080000
	ofnDontAddToRecent = 0x02000000

	fnErrBufferTooSmall = 0x3003
	winPickerBufLen     = 65536
)

// OPENFILENAMEW is passed synchronously to the system common dialog.
type openFileName struct {
	size                           uint32
	owner, instance                uintptr
	filter, custom                 *uint16
	customSize, filterIndex        uint32
	name                           *uint16
	nameSize                       uint32
	title                          *uint16
	titleSize                      uint32
	initialDir, caption            *uint16
	flags                          uint32
	fileOffset, extension          uint16
	defaultExt                     *uint16
	data, hook, template, reserved uintptr
	reservedSize, flagsEx          uint32
}

func pickerFilterSpec(photo, multiple bool) []string {
	if photo && multiple {
		return []string{
			"Ảnh và video", "*.png;*.jpg;*.jpeg;*.gif;*.webp;*.mp4",
			"Tất cả tệp", "*.*",
		}
	}
	if photo {
		return []string{
			"Hình ảnh", "*.png;*.jpg;*.jpeg;*.gif;*.webp",
		}
	}
	return []string{
		"Tất cả tệp", "*.*",
	}
}

func winFilterUTF16(photo, multiple bool) []uint16 {
	spec := pickerFilterSpec(photo, multiple)
	raw := strings.Join(spec, "\x00") + "\x00\x00"
	return utf16.Encode([]rune(raw))
}

func winCommDlgError(code uintptr) error {
	switch code {
	case 0:
		return nil
	case fnErrBufferTooSmall:
		return errors.New("too many files selected")
	default:
		return errors.New("file picker failed")
	}
}

func parseWinOpenFileBuffer(buf []uint16, multiple bool) ([]string, error) {
	if len(buf) == 0 || buf[0] == 0 {
		return nil, nil
	}
	var parts []string
	for start := 0; start < len(buf) && buf[start] != 0; {
		end := start
		for end < len(buf) && buf[end] != 0 {
			end++
		}
		if end == len(buf) {
			return nil, errors.New("truncated selection")
		}
		parts = append(parts, windows.UTF16ToString(buf[start:end]))
		start = end + 1
	}
	if len(parts) == 0 {
		return nil, nil
	}
	if len(parts) == 1 {
		return parts, nil
	}
	if !multiple {
		return nil, errors.New("unexpected multiple selection")
	}
	dir := parts[0]
	out := make([]string, 0, len(parts)-1)
	seen := make(map[string]bool, len(parts)-1)
	for i := 1; i < len(parts); i++ {
		name := parts[i]
		if name == "" || strings.ContainsAny(name, `/\`) || filepath.Base(name) != name || !filepath.IsLocal(name) {
			return nil, errors.New("unexpected file name")
		}
		full := filepath.Join(dir, name)
		if !seen[full] {
			seen[full] = true
			out = append(out, full)
		}
	}
	return out, nil
}

func pickerParseOutput(raw []byte, multiple bool, _ string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw)%2 != 0 {
		return nil, errors.New("truncated selection")
	}
	buf := make([]uint16, len(raw)/2)
	for i := range buf {
		buf[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
	}
	return parseWinOpenFileBuffer(buf, multiple)
}

func ChooseFiles(photo, multiple bool) ([]string, error) {
	utf := winFilterUTF16(photo, multiple)
	title := utf16.Encode([]rune("Chọn tệp\x00"))
	buf := make([]uint16, winPickerBufLen)
	var owner uintptr
	proc := windows.NewLazySystemDLL("user32.dll").NewProc("GetActiveWindow")
	owner, _, _ = proc.Call()
	flags := uint32(ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir | ofnHideReadOnly | ofnDontAddToRecent)
	if multiple {
		flags |= ofnAllowMultiSel
	}
	dlg := openFileName{
		owner:       owner,
		filter:      &utf[0],
		filterIndex: 1,
		name:        &buf[0],
		nameSize:    uint32(len(buf)),
		caption:     &title[0],
		flags:       flags,
	}
	dlg.size = uint32(unsafe.Sizeof(dlg))
	pick := windows.NewLazySystemDLL("comdlg32.dll").NewProc("GetOpenFileNameW")
	ok, _, _ := pick.Call(uintptr(unsafe.Pointer(&dlg)))
	runtime.KeepAlive(utf)
	runtime.KeepAlive(title)
	runtime.KeepAlive(buf)
	runtime.KeepAlive(&dlg)
	if ok == 0 {
		n, _, _ := windows.NewLazySystemDLL("comdlg32.dll").NewProc("CommDlgExtendedError").Call()
		return nil, winCommDlgError(n)
	}
	return parseWinOpenFileBuffer(buf, multiple)
}
