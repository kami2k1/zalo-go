package desktop

import (
	"fmt"
	"syscall"
	"unsafe"
)

// counters matches PROCESS_MEMORY_COUNTERS_EX2. The first fields up to
// PrivateCommit match PROCESS_MEMORY_COUNTERS_EX for older Windows builds.
type counters struct {
	Size, Faults                                         uint32
	PeakWS, WS, PeakPaged, Paged, PeakNonPaged, NonPaged uintptr
	Pagefile, PeakPagefile, PrivateCommit, PrivateWS     uintptr
	SharedCommit                                         uint64
}

var memoryQuery = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

// sample strictly reads OS memory counters and never trims working set
// (EmptyWorkingSet / SetProcessWorkingSetSize are deliberately forbidden).
func sample(phase string) {
	var c counters
	hasEX2 := true
	c.Size = uint32(unsafe.Sizeof(c))
	ok, _, err := memoryQuery.Call(^uintptr(0), uintptr(unsafe.Pointer(&c)), uintptr(c.Size))
	if ok == 0 {
		hasEX2 = false
		c = counters{Size: uint32(unsafe.Offsetof(c.PrivateWS))}
		ok, _, err = memoryQuery.Call(^uintptr(0), uintptr(unsafe.Pointer(&c)), uintptr(c.Size))
		if ok == 0 {
			panic(err)
		}
	}
	if c.WS == 0 || c.PeakWS == 0 {
		panic("invalid working set")
	}
	if hasEX2 && (c.PrivateWS == 0 || c.PrivateWS > c.WS) {
		panic("invalid private working set")
	}
	fmt.Printf("%s,%d,%d,%d,%d,%d\n", phase, c.PrivateWS, c.WS, c.PrivateCommit, c.PeakWS, c.PeakPagefile)
}
