//go:build !windows

package desktop

import (
	"bufio"
	"context"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The renderer only excludes Windows releases older than Windows 10.
func supportsVersionedNotifications() bool { return true }

type linuxNotifOpKind uint8

const (
	linuxNotifOpShow linuxNotifOpKind = iota
	linuxNotifOpClose
)

type linuxNotifOp struct {
	kind    linuxNotifOpKind
	notif   osNotification
	localID string
}

// linuxAsyncNotifyDriver runs org.freedesktop.Notifications calls on a single
// serialized background worker goroutine so the SDL main thread never blocks
// on gdbus/notify-send subprocesses, plus an optional gdbus monitor listener
// for ActionInvoked clicks.
type linuxAsyncNotifyDriver struct {
	mu           sync.Mutex
	started      bool
	closed       bool
	ops          chan linuxNotifOp
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	runCmd       osCommandRunner
	localToExt   map[string]string
	extToLocal   map[string]string
	disableMon   bool
	onClickLocal func(localID string)
	logoDir      string
}

func newNativePopupDriver() osNotifyDriver {
	if runtime.GOOS != "linux" {
		return nil
	}
	return &linuxAsyncNotifyDriver{
		runCmd: defaultRunCommand,
	}
}

func (d *linuxAsyncNotifyDriver) ensureStarted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	if d.started {
		return true
	}
	if d.runCmd == nil {
		d.runCmd = defaultRunCommand
	}
	if d.localToExt == nil {
		d.localToExt = make(map[string]string)
	}
	if d.extToLocal == nil {
		d.extToLocal = make(map[string]string)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.ops = make(chan linuxNotifOp, 32)
	d.started = true
	d.wg.Add(1)
	go d.worker(ctx)
	if !d.disableMon && runtime.GOOS == "linux" {
		d.wg.Add(1)
		go d.monitorClicks(ctx)
	}
	return true
}

func (d *linuxAsyncNotifyDriver) Show(_ context.Context, n osNotification) (string, error) {
	if !d.ensureStarted() {
		return "", nil
	}
	select {
	case d.ops <- linuxNotifOp{kind: linuxNotifOpShow, notif: n, localID: n.ID}:
	default:
	}
	return n.ID, nil
}

func (d *linuxAsyncNotifyDriver) Close(_ context.Context, id string) error {
	d.mu.Lock()
	started := d.started && !d.closed
	ops := d.ops
	d.mu.Unlock()
	if !started || id == "" {
		return nil
	}
	select {
	case ops <- linuxNotifOp{kind: linuxNotifOpClose, localID: id}:
	default:
	}
	return nil
}

func (d *linuxAsyncNotifyDriver) shutdown() {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	cancel := d.cancel
	ops := d.ops
	d.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if ops != nil {
		close(ops)
	}
	d.wg.Wait()
	d.mu.Lock()
	logoDir := d.logoDir
	d.logoDir = ""
	d.mu.Unlock()
	if logoDir != "" {
		_ = os.Remove(filepath.Join(logoDir, "zalo.png"))
		_ = os.Remove(logoDir)
	}
}

// notify-send cannot accept the structured image-data hint. Extract only the
// public app logo, never an account avatar, into a private temporary directory.
func (d *linuxAsyncNotifyDriver) fallbackLogo() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.logoDir != "" {
		return filepath.Join(d.logoDir, "zalo.png")
	}
	logo := notifBuiltinAvatar(notifAvatarZaloLogo, notifAvatarSz)
	if logo == nil {
		return "zalo-go"
	}
	dir, err := os.MkdirTemp("", "zalogo-notif-icon-")
	if err != nil {
		return "zalo-go"
	}
	path := filepath.Join(dir, "zalo.png")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = png.Encode(f, logo)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		_ = os.Remove(path)
		_ = os.Remove(dir)
		return "zalo-go"
	}
	d.logoDir = dir
	return path
}

func (d *linuxAsyncNotifyDriver) worker(ctx context.Context) {
	defer d.wg.Done()
	for op := range d.ops {
		if ctx.Err() != nil {
			return
		}
		opCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		switch op.kind {
		case linuxNotifOpShow:
			d.execShow(opCtx, op.notif)
		case linuxNotifOpClose:
			d.execClose(opCtx, op.localID)
		}
		cancel()
	}
}

func (d *linuxAsyncNotifyDriver) execShow(ctx context.Context, n osNotification) {
	replaceID := uint32(0)
	if n.ReplacesID != "" {
		d.mu.Lock()
		extPrev := d.localToExt[n.ReplacesID]
		d.mu.Unlock()
		if extPrev == "" {
			extPrev = n.ReplacesID
		}
		if v, err := strconv.ParseUint(extPrev, 10, 32); err == nil {
			replaceID = uint32(v)
		}
	}
	title := n.Title
	if n.TitlePrefix != "" {
		title = n.TitlePrefix + title
	}
	timeoutMs := strconv.FormatInt(n.lifetime().Milliseconds(), 10)
	out, err := d.runCmd(ctx, "gdbus", "call", "--session",
		"--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications",
		"--method", "org.freedesktop.Notifications.Notify",
		"Zalo Go", strconv.FormatUint(uint64(replaceID), 10), "zalo-go",
		title, n.Body, `['default', 'Mở']`, notificationLinuxImageHints(n), timeoutMs)
	if err == nil {
		if extID := parseGDBusUint32(string(out)); extID != "" {
			d.mu.Lock()
			if len(d.localToExt) > 64 {
				clear(d.localToExt)
				clear(d.extToLocal)
			}
			d.localToExt[n.ID] = extID
			d.extToLocal[extID] = n.ID
			d.mu.Unlock()
		}
		return
	}
	_, _ = d.runCmd(ctx, "notify-send", "-a", "Zalo Go", "-i", d.fallbackLogo(), "-t", timeoutMs, "--", title, n.Body)
}

func (d *linuxAsyncNotifyDriver) execClose(ctx context.Context, id string) {
	d.mu.Lock()
	extID := d.localToExt[id]
	if extID != "" {
		delete(d.localToExt, id)
		delete(d.extToLocal, extID)
	}
	d.mu.Unlock()
	if extID == "" {
		extID = id
	}
	if v, err := strconv.ParseUint(extID, 10, 32); err == nil && v > 0 {
		_, _ = d.runCmd(ctx, "gdbus", "call", "--session",
			"--dest", "org.freedesktop.Notifications",
			"--object-path", "/org/freedesktop/Notifications",
			"--method", "org.freedesktop.Notifications.CloseNotification",
			strconv.FormatUint(v, 10))
	}
}

func parseGDBusActionInvoked(line string) string {
	if !strings.Contains(line, "ActionInvoked") {
		return ""
	}
	return parseGDBusUint32(line)
}

func (d *linuxAsyncNotifyDriver) monitorClicks(ctx context.Context) {
	defer d.wg.Done()
	if _, err := exec.LookPath("gdbus"); err != nil {
		return
	}
	cmd := exec.CommandContext(ctx, "gdbus", "monitor", "--session",
		"--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		extID := parseGDBusActionInvoked(scanner.Text())
		if extID == "" {
			continue
		}
		d.mu.Lock()
		localID := d.extToLocal[extID]
		cb := d.onClickLocal
		d.mu.Unlock()
		if localID == "" {
			continue
		}
		if cb != nil {
			cb(localID)
		} else {
			desktopOS.queueNotificationClick(localID)
			wakeUI()
		}
	}
	_ = cmd.Wait()
}
