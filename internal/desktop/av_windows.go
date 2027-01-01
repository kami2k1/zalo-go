package desktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func mediaCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, path, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.WaitDelay = 2 * time.Second
	c.Cancel = func() error { return killMediaCmd(c) }
	return c
}

func killMediaCmd(c *exec.Cmd) error {
	if c == nil || c.Process == nil {
		return nil
	}
	err := c.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}

func cameraNames(ctx context.Context, exe string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if exe == "" {
		return nil, ErrFFmpegUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, _ := mediaCommand(ctx, exe, "-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy").CombinedOutput()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	names := parseDirectShowVideoDevices(out)
	if len(names) == 0 {
		return nil, ErrCameraUnavailable
	}
	return names, nil
}

func cameraArgs(name string) []string {
	return []string{"-f", "dshow", "-rtbufsize", "32M", "-i", "video=" + name}
}
