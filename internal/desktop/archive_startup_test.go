package desktop

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestArchiveStartupSDLRemainsResponsive(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	oldHidden, oldMin, oldFocus := windowHidden, windowMinimized, windowFocused
	defer func() { windowHidden, windowMinimized, windowFocused = oldHidden, oldMin, oldFocus }()
	initSDL(true)
	defer shutdown()
	windowHidden, windowMinimized = false, false
	before, mainThread := frame, currentOSThreadID()
	var painted, onMain bool
	ready := make(chan struct{})
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a, err := awaitLoginArchive(ctx, func(ctx context.Context) (*archive, error) {
		if currentOSThreadID() == mainThread {
			return nil, errors.New("SQLite ran on the SDL thread")
		}
		runOnSDLThread(func() {
			painted = frame > before
			onMain = currentOSThreadID() == mainThread
			close(ready)
		})
		select {
		case <-ready:
			return openArchiveContext(ctx, root, "109")
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	if a != nil {
		defer a.close()
	}
	if err != nil || a == nil || !painted || !onMain {
		t.Fatalf("open err=%v painted=%t onMain=%t", err, painted, onMain)
	}
}

func TestArchiveStartupQuitClosesLateResult(t *testing.T) {
	if os.Getenv("TEST_GPU") != "1" {
		t.Skip("requires local SDL2")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	initSDL(true)
	defer shutdown()
	root := t.TempDir()
	var opened *archive
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	a, err := awaitLoginArchive(ctx, func(ctx context.Context) (*archive, error) {
		var e error
		opened, e = openArchiveContext(ctx, root, "122")
		if e != nil {
			return nil, e
		}
		var quit [64]byte
		binary.LittleEndian.PutUint32(quit[:], 0x300)
		binary.LittleEndian.PutUint32(quit[20:], 'q')
		quit[24] = 0x40
		api.PushEvent(&quit)
		<-ctx.Done()
		return opened, nil
	})
	if a != nil || !errors.Is(err, context.Canceled) || ctx.Err() != nil || opened == nil || !opened.closedDB.Load() {
		t.Fatalf("quit failed: result=%t err=%v timedOut=%t", a != nil, err, ctx.Err() != nil)
	}
	b, err := openArchive(root, "122")
	if err != nil {
		t.Fatalf("cannot reopen after quit: %v", err)
	}
	b.close()
}

func TestArchiveStartupCancelledBeforeOpening(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	root := t.TempDir()
	if _, err := openArchiveContext(ctx, root, "144"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) > 0 {
		t.Fatalf("cancel created profile data: %v", err)
	}
}
