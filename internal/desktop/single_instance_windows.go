//go:build windows

package desktop

import (
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

func showProfileStartupError(err error) {
	message := profileStartupMessage(err, false)
	text, _ := windows.UTF16PtrFromString(message)
	title, _ := windows.UTF16PtrFromString("Zalo Go")
	if ok, _ := windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONERROR); ok == 0 {
		_, _ = os.Stderr.WriteString(message + "\n")
	}
}

// EvalSymlinks may leave directory junctions unresolved, or reject a
// directory below one. Ask the kernel which directory we actually opened.
func resolveExistingProfileDir(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n >= uint32(len(buf)) {
			buf = make([]uint16, n+1)
			continue
		}
		resolved := windows.UTF16ToString(buf[:n])
		// Match the DOS/UNC form used by existing single-instance names.
		if tail, ok := strings.CutPrefix(resolved, `\\?\UNC\`); ok {
			return `\\` + tail, nil
		}
		if tail, ok := strings.CutPrefix(resolved, `\\?\`); ok && len(tail) >= 3 && tail[1] == ':' {
			return tail, nil
		}
		return resolved, nil
	}
}

func lockProfileRegistryFile(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

const (
	defaultSingleInstanceMutex = `Local\ZaloGoSingleInstance`
	defaultSingleInstancePipe  = `\\.\pipe\ZaloGoIPC`
	singleInstanceMaxPayload   = 4096
)

type singleInstanceLock struct {
	mutex     windows.Handle
	stopEvent windows.Handle
	done      chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
}

func acquireProfileInstance(suffix, forwardMsg string, onMessage func(string)) (*singleInstanceLock, bool, error) {
	return acquireSingleInstanceNamed(defaultSingleInstanceMutex+suffix, defaultSingleInstancePipe+suffix, forwardMsg, onMessage)
}

func acquireSingleInstanceNamed(mutexName, pipeName, forwardMsg string, onMessage func(string)) (*singleInstanceLock, bool, error) {
	mPtr, err := windows.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, true, err
	}
	h, err := windows.CreateMutex(nil, false, mPtr)
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			if h != 0 {
				_ = windows.CloseHandle(h)
			}
			_ = sendWindowsSingleInstanceIPC(pipeName, forwardMsg)
			return nil, false, nil
		}
		return nil, true, err
	}
	stopEvent, evErr := windows.CreateEvent(nil, 1, 0, nil)
	if evErr != nil {
		_ = windows.CloseHandle(h)
		return nil, true, evErr
	}
	l := &singleInstanceLock{
		mutex:     h,
		stopEvent: stopEvent,
		done:      make(chan struct{}),
	}
	go l.servePipe(pipeName, onMessage)
	return l, true, nil
}

func (l *singleInstanceLock) Close() error {
	if l == nil {
		return nil
	}
	l.closeOnce.Do(func() {
		l.closed.Store(true)
		if l.stopEvent != 0 {
			_ = windows.SetEvent(l.stopEvent)
		}
		if l.done != nil {
			<-l.done
		}
		if l.stopEvent != 0 {
			_ = windows.CloseHandle(l.stopEvent)
			l.stopEvent = 0
		}
		if l.mutex != 0 {
			_ = windows.CloseHandle(l.mutex)
			l.mutex = 0
		}
	})
	return nil
}

func (l *singleInstanceLock) servePipe(pipeName string, onMessage func(string)) {
	defer close(l.done)
	pPtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return
	}
	ioEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return
	}
	defer windows.CloseHandle(ioEvent)

	handles := []windows.Handle{ioEvent, l.stopEvent}
	for !l.closed.Load() {
		pipe, err := windows.CreateNamedPipe(
			pPtr,
			windows.PIPE_ACCESS_INBOUND|windows.FILE_FLAG_OVERLAPPED,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
			windows.PIPE_UNLIMITED_INSTANCES,
			0,
			singleInstanceMaxPayload,
			0,
			nil,
		)
		if err != nil {
			if l.closed.Load() {
				return
			}
			ev, _ := windows.WaitForSingleObject(l.stopEvent, 50)
			if ev == windows.WAIT_OBJECT_0 {
				return
			}
			continue
		}

		_ = windows.ResetEvent(ioEvent)
		var ov windows.Overlapped
		ov.HEvent = ioEvent
		err = windows.ConnectNamedPipe(pipe, &ov)
		connected := false
		switch {
		case err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED):
			connected = true
		case errors.Is(err, windows.ERROR_IO_PENDING):
			ev, wErr := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if wErr != nil || ev != windows.WAIT_OBJECT_0 {
				_ = windows.CancelIoEx(pipe, &ov)
				var dummy uint32
				_ = windows.GetOverlappedResult(pipe, &ov, &dummy, true)
				_ = windows.CloseHandle(pipe)
				return
			}
			var dummy uint32
			if windows.GetOverlappedResult(pipe, &ov, &dummy, false) == nil {
				connected = true
			}
		}

		if connected {
			msg := readPipeMessage(pipe, ioEvent, l.stopEvent)
			if msg != "" && onMessage != nil {
				onMessage(msg)
			}
			_ = windows.DisconnectNamedPipe(pipe)
		}
		_ = windows.CloseHandle(pipe)
	}
}

func readPipeMessage(pipe, ioEvent, stopEvent windows.Handle) string {
	var buf [singleInstanceMaxPayload]byte
	total := 0
	handles := []windows.Handle{ioEvent, stopEvent}
	deadline := time.Now().Add(time.Second)

	for total < len(buf) {
		rem := time.Until(deadline)
		if rem <= 0 {
			break
		}
		_ = windows.ResetEvent(ioEvent)
		var ov windows.Overlapped
		ov.HEvent = ioEvent
		var n uint32
		err := windows.ReadFile(pipe, buf[total:], &n, &ov)
		if err != nil {
			if errors.Is(err, windows.ERROR_IO_PENDING) {
				waitMS := uint32(max(1, rem.Milliseconds()))
				ev, wErr := windows.WaitForMultipleObjects(handles, false, waitMS)
				if wErr != nil || ev != windows.WAIT_OBJECT_0 {
					_ = windows.CancelIoEx(pipe, &ov)
					var dummy uint32
					_ = windows.GetOverlappedResult(pipe, &ov, &dummy, true)
					break
				}
				err = windows.GetOverlappedResult(pipe, &ov, &n, false)
			}
		}
		if n > 0 {
			total += int(n)
			if strings.ContainsRune(string(buf[:total]), '\n') {
				break
			}
		}
		if err != nil {
			break
		}
		if n == 0 {
			break
		}
	}
	msg := strings.TrimSpace(string(buf[:total]))
	if idx := strings.IndexAny(msg, "\r\n"); idx >= 0 {
		msg = strings.TrimSpace(msg[:idx])
	}
	return msg
}

func sendWindowsSingleInstanceIPC(pipeName, msg string) error {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "FOCUS"
	}
	if len(msg) > singleInstanceMaxPayload-2 {
		msg = msg[:singleInstanceMaxPayload-2]
	}
	payload := []byte(msg + "\n")
	pPtr, err := windows.UTF16PtrFromString(pipeName)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < 20; attempt++ {
		h, err := windows.CreateFile(
			pPtr,
			windows.GENERIC_WRITE,
			0,
			nil,
			windows.OPEN_EXISTING,
			0,
			0,
		)
		if err == nil {
			var written uint32
			wErr := windows.WriteFile(h, payload, &written, nil)
			_ = windows.FlushFileBuffers(h)
			_ = windows.CloseHandle(h)
			return wErr
		}
		lastErr = err
		time.Sleep(25 * time.Millisecond)
	}
	return lastErr
}
