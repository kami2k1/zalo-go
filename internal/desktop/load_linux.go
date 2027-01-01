package desktop

import (
	"fmt"
	"github.com/ebitengine/purego"
	"os"
	"slices"
	"strings"
	"syscall"
)

func library() uintptr {
	h, e := purego.Dlopen("libSDL2-2.0.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if e != nil {
		must(fmt.Errorf("load libSDL2-2.0.so.0 (install libsdl2-2.0-0): %w", e))
	}
	return h
}
func gpuPreference() string { return "opengl" }

// Replacing the process drops the GL driver and all of its resident pages.
func softwareFallback(reason string) {
	if slices.Contains(os.Args, "--low-memory") {
		panic(reason)
	}
	fmt.Fprintln(os.Stderr, reason+" — switching to native SDL software rendering")
	api.Quit()
	exe, e := os.Executable()
	must(e)
	args := append(slices.Clone(os.Args), "--low-memory")
	must(syscall.Exec(exe, args, os.Environ()))
}
func bindDraw(h uintptr) {}

func parseProcMemKiB(raw []byte) map[string]int64 {
	fields := map[string]int64{}
	for _, s := range strings.Split(string(raw), "\n") {
		var k, unit string
		var v int64
		if _, e := fmt.Sscan(s, &k, &v, &unit); e == nil && unit == "kB" {
			fields[k] += v * 1024
		}
	}
	return fields
}

// sample reads Linux /proc memory counters and rusage maxrss without trimming
// or forcing reclamation.
func sample(phase string) {
	var fields map[string]int64
	if raw, e := os.ReadFile("/proc/self/smaps_rollup"); e == nil {
		fields = parseProcMemKiB(raw)
	}
	if fields["Rss:"] == 0 {
		if raw, e := os.ReadFile("/proc/self/smaps"); e == nil {
			fields = parseProcMemKiB(raw)
		}
	}
	rss := fields["Rss:"]
	pss := fields["Pss:"]
	priv := fields["Private_Dirty:"] + fields["Private_Clean:"]
	if rss == 0 {
		raw, e := os.ReadFile("/proc/self/status")
		must(e)
		status := parseProcMemKiB(raw)
		rss = status["VmRSS:"]
		priv = status["RssAnon:"]
	}
	var usage syscall.Rusage
	must(syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
	fmt.Printf("%s,RSS=%d,PSS=%d,private=%d,maxrss=%d\n", phase, rss, pss, priv, usage.Maxrss*1024)
}
