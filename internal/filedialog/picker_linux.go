package filedialog

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
)

func pickerFilterSpec(photo, multiple bool) []string {
	if photo && multiple {
		return []string{
			"Ảnh và video", "*.png *.PNG *.jpg *.JPG *.jpeg *.JPEG *.gif *.GIF *.webp *.WEBP *.mp4 *.MP4",
			"Tất cả tệp", "*",
		}
	}
	if photo {
		return []string{
			"Hình ảnh", "*.png *.PNG *.jpg *.JPG *.jpeg *.JPEG *.gif *.GIF *.webp *.WEBP",
		}
	}
	return []string{
		"Tất cả tệp", "*",
	}
}

func buildLinuxPickerArgs(tool, startDir string, photo, multiple bool) (args []string, separator string, err error) {
	spec := pickerFilterSpec(photo, multiple)
	switch tool {
	case "zenity":
		separator = "\n"
		args = []string{"--file-selection", "--title=Chọn tệp"}
		if multiple {
			separator = "\x1f"
			args = append(args, "--multiple", "--separator="+separator)
		}
		for i := 0; i+1 < len(spec); i += 2 {
			args = append(args, "--file-filter="+spec[i]+" | "+spec[i+1])
		}
		return args, separator, nil
	case "kdialog":
		separator = "\n"
		args = []string{"--title", "Chọn tệp", "--getopenfilename"}
		if multiple {
			args = append(args, "--multiple", "--separate-output")
		}
		if strings.TrimSpace(startDir) == "" {
			startDir = "."
		}
		args = append(args, startDir)
		var filterLines []string
		for i := 0; i+1 < len(spec); i += 2 {
			filterLines = append(filterLines, spec[i+1]+" | "+spec[i])
		}
		if len(filterLines) > 0 {
			args = append(args, strings.Join(filterLines, "\n"))
		}
		return args, separator, nil
	default:
		return nil, "", errors.New("missing file dialog")
	}
}

func pickerParseOutput(raw []byte, multiple bool, separator string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, errors.New("unexpected null byte in file path")
	}
	trimmed := strings.TrimRight(string(raw), "\r\n")
	if trimmed == "" {
		return nil, nil
	}
	if !multiple {
		return []string{trimmed}, nil
	}
	if separator == "" {
		separator = "\n"
	}
	parts := strings.Split(trimmed, separator)
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		p := strings.TrimRight(part, "\r")
		if p == "" {
			continue
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

func isLinuxPickerCancelled(err error) bool {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := exit.ExitCode()
		return code == 1 || code == 5
	}
	return false
}

func ChooseFolder() (string, error) { return ChooseFolderAt("", 0) }

func ChooseFolderAt(initial string, _ uintptr) (string, error) {
	if initial != "" {
		if st, err := os.Stat(initial); err != nil || !st.IsDir() {
			initial = ""
		}
	}
	var cmd *exec.Cmd
	if path, err := exec.LookPath("zenity"); err == nil {
		args := []string{"--file-selection", "--directory", "--title=Chọn thư mục"}
		if initial != "" {
			args = append(args, "--filename="+strings.TrimRight(initial, "/")+"/")
		}
		cmd = exec.Command(path, args...)
	} else if path, err := exec.LookPath("kdialog"); err == nil {
		if initial == "" {
			initial, _ = os.UserHomeDir()
		}
		cmd = exec.Command(path, "--title", "Chọn thư mục", "--getexistingdirectory", initial)
	} else {
		return "", errors.New("missing folder dialog")
	}
	out, err := cmd.Output()
	if isLinuxPickerCancelled(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	paths, err := pickerParseOutput(out, false, "")
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func ChooseFiles(photo, multiple bool) ([]string, error) {
	var tool, binPath string
	if path, e := exec.LookPath("zenity"); e == nil {
		tool, binPath = "zenity", path
	} else if path, e := exec.LookPath("kdialog"); e == nil {
		tool, binPath = "kdialog", path
	} else {
		return nil, errors.New("missing file dialog")
	}
	startDir, _ := os.UserHomeDir()
	args, separator, err := buildLinuxPickerArgs(tool, startDir, photo, multiple)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(binPath, args...)
	out, e := cmd.Output()
	if isLinuxPickerCancelled(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return pickerParseOutput(out, multiple, separator)
}
