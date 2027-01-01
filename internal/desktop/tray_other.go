//go:build !windows

package desktop

import "os/exec"

func hideExecWindow(_ *exec.Cmd) {}

func newNativeTray() trayBackend {
	return nil
}
