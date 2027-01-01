//go:build linux

package desktop

import (
	"context"
	"errors"
)

func runSystemAudio(context.Context, *shareAudioStream, func()) error {
	return errors.New("system audio sharing unavailable")
}
