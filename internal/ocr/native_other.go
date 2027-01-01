//go:build !windows

package ocr

import (
	"context"
	"image"
	"os/exec"
)

func hideWindow(*exec.Cmd)                                       {}
func nativeAvailable() bool                                      { return false }
func recognizeNative(context.Context, *image.Gray) (Scan, error) { return Scan{}, ErrUnavailable }
