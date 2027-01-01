package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func mediaCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, path, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.WaitDelay = 2 * time.Second
	c.Cancel = func() error { return killMediaCmd(c) }
	return c
}

func killMediaCmd(c *exec.Cmd) error {
	if c == nil || c.Process == nil {
		return nil
	}
	if c.Process.Pid > 0 {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
	}
	err := c.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func cameraNames(ctx context.Context, _ string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	names, e := filepath.Glob("/dev/video[0-9]*")
	if e != nil {
		return nil, e
	}
	var found []string
	for _, p := range names {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if stat, e := os.Stat(p); e == nil && stat.Mode()&os.ModeCharDevice != 0 {
			found = append(found, p)
		}
	}
	out := parseV4L2Devices(found)
	if len(out) == 0 {
		return nil, ErrCameraUnavailable
	}
	return out, nil
}

func cameraArgs(name string) []string { return []string{"-f", "v4l2", "-i", name} }
