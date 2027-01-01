package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
)

func mediaSaveDialogOwner() uintptr { return 0 }

func chooseMediaSavePath(initial string, _ uintptr) (string, error) {
	var cmd *exec.Cmd
	spec := mediaSaveFilters(strings.TrimPrefix(filepath.Ext(initial), "."))
	if path, err := exec.LookPath("zenity"); err == nil {
		args := []string{"--file-selection", "--save", "--title=Lưu về máy", "--filename=" + initial}
		for i := 0; i+1 < len(spec); i += 2 {
			args = append(args, "--file-filter="+spec[i]+" | "+spec[i+1])
		}
		cmd = exec.Command(path, args...)
	} else if path, err := exec.LookPath("kdialog"); err == nil {
		var filters []string
		for i := 0; i+1 < len(spec); i += 2 {
			filters = append(filters, spec[i+1]+" | "+spec[i])
		}
		cmd = exec.Command(path, "--title", "Lưu về máy", "--getsavefilename", initial, strings.Join(filters, "\n"))
	} else {
		return "", errors.New("missing file dialog")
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
