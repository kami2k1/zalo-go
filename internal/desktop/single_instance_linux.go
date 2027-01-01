//go:build linux

package desktop

import (
	"bufio"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const singleInstanceMaxPayload = 4096

func showProfileStartupError(err error) {
	_, _ = os.Stderr.WriteString(profileStartupMessage(err, false) + "\n")
}

func resolveExistingProfileDir(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}

func lockProfileRegistryFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
}

func currentOSThreadID() int64 {
	return int64(syscall.Gettid())
}

type singleInstanceLock struct {
	ln        net.Listener
	sockPath  string
	done      chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
}

func defaultLinuxSingleInstanceSocket() string {
	if runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
		return filepath.Join(runtimeDir, "zalo-go", "single-instance.sock")
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && strings.TrimSpace(cacheDir) != "" {
		return filepath.Join(cacheDir, "zalo-go", "single-instance.sock")
	}
	return filepath.Join(os.TempDir(), "zalo-go-single-instance.sock")
}

func acquireProfileInstance(suffix, forwardMsg string, onMessage func(string)) (*singleInstanceLock, bool, error) {
	socket := defaultLinuxSingleInstanceSocket()
	if suffix != "" {
		socket = filepath.Join(filepath.Dir(socket), "zalo-go"+suffix+".sock")
	}
	return acquireSingleInstanceNamed("", socket, forwardMsg, onMessage)
}

func acquireSingleInstanceNamed(_, sockPath, forwardMsg string, onMessage func(string)) (*singleInstanceLock, bool, error) {
	if strings.TrimSpace(sockPath) == "" {
		sockPath = defaultLinuxSingleInstanceSocket()
	}
	if sendLinuxSingleInstanceIPC(sockPath, forwardMsg) == nil {
		return nil, false, nil
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, true, err
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		// Another process may have raced to create the socket; retry forwarding once.
		if sendLinuxSingleInstanceIPC(sockPath, forwardMsg) == nil {
			return nil, false, nil
		}
		return nil, true, err
	}
	_ = os.Chmod(sockPath, 0o600)
	l := &singleInstanceLock{
		ln:       ln,
		sockPath: sockPath,
		done:     make(chan struct{}),
	}
	go l.serve(onMessage)
	return l, true, nil
}

func (l *singleInstanceLock) Close() error {
	if l == nil {
		return nil
	}
	l.closeOnce.Do(func() {
		l.closed.Store(true)
		if l.ln != nil {
			_ = l.ln.Close()
		}
		if l.done != nil {
			<-l.done
		}
		if l.sockPath != "" {
			_ = os.Remove(l.sockPath)
		}
	})
	return nil
}

func (l *singleInstanceLock) serve(onMessage func(string)) {
	defer close(l.done)
	for !l.closed.Load() {
		conn, err := l.ln.Accept()
		if err != nil {
			if l.closed.Load() {
				return
			}
			continue
		}
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		r := bufio.NewReader(io.LimitReader(conn, singleInstanceMaxPayload))
		line, _ := r.ReadString('\n')
		_ = conn.Close()
		msg := strings.TrimSpace(line)
		if msg != "" && onMessage != nil {
			onMessage(msg)
		}
	}
}

func sendLinuxSingleInstanceIPC(sockPath, msg string) error {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "FOCUS"
	}
	if len(msg) > singleInstanceMaxPayload-2 {
		msg = msg[:singleInstanceMaxPayload-2]
	}
	conn, err := net.DialTimeout("unix", sockPath, 500*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err = io.WriteString(conn, msg+"\n")
	return err
}
