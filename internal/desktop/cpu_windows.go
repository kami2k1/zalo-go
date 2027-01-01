package desktop

import (
	"syscall"
	"time"
)

func processCPU() time.Duration {
	h, e := syscall.GetCurrentProcess()
	must(e)
	var created, exited, kernel, user syscall.Filetime
	must(syscall.GetProcessTimes(h, &created, &exited, &kernel, &user))
	ticks := func(t syscall.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100 * time.Nanosecond
}
