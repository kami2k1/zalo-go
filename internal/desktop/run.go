package desktop

import (
	"fmt"
	zalo "github.com/kami2k1/zalo-api"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
	"time"
)

var theme = day
var selected = 3
var infoOpen = true
var hovering = -1
var focus, query, draft string
var gallery = -1
var reacted, unread, filter, settings bool
var offset int
var sent = map[int]string{}

const redrawInterval = 100 * time.Millisecond

var live bool
var remember bool
var sessionPath string

type launchOptions struct {
	version     bool
	preview     bool
	bench       bool
	load        bool
	sampleMode  bool
	sampleSnap  bool
	demo        bool
	fixture     bool
	live        bool
	remember    bool
	hidden      bool
	protocolURI string
	profile     string
	dataDir     string
}

func launchFlagValue(args []string, name string) (string, error) {
	for i, arg := range args {
		if arg == name {
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "--") {
				return "", fmt.Errorf("%s cần một giá trị", name)
			}
			return args[i+1], nil
		}
		if strings.HasPrefix(arg, name+"=") {
			v := strings.TrimSpace(strings.TrimPrefix(arg, name+"="))
			if v == "" {
				return "", fmt.Errorf("%s cần một giá trị", name)
			}
			return v, nil
		}
	}
	return "", nil
}

func parseLaunchArgs(args []string) (launchOptions, error) {
	var o launchOptions
	if versionRequested(args) {
		o.version = true
		return o, nil
	}
	o.protocolURI = extractProtocolURI(args)
	var err error
	o.profile, err = launchFlagValue(args, "--profile")
	if err != nil {
		return o, err
	}
	o.profile, err = cleanProfileName(o.profile)
	if err != nil {
		return o, err
	}
	o.dataDir, err = launchFlagValue(args, "--data-dir")
	if err != nil {
		return o, err
	}
	first := ""
	if len(args) > 0 {
		first = args[0]
	}
	switch {
	case first == "" || first == "login" || strings.HasPrefix(first, "--") || strings.HasPrefix(strings.ToLower(first), "zalo://"):
		o.live = true
	case first == "sample":
		o.sampleMode = true
	case first == "sample-preview":
		o.sampleMode = true
		o.sampleSnap = true
	case first == "preview":
		o.preview = true
	case first == "bench":
		o.bench = true
	case first == "load":
		o.load = true
	case first == "demo":
		o.demo = true
	case first == "fixture":
		o.fixture = true
	default:
		return o, fmt.Errorf("unknown mode: %s", first)
	}
	o.remember = o.live && !slices.Contains(args, "--private")
	o.hidden = (o.preview || o.bench || o.load || o.sampleSnap) && !slices.Contains(args, "--show")
	return o, nil
}

func shouldUseSingleInstance(o launchOptions) bool {
	if !o.live || o.hidden || o.version || o.preview || o.bench || o.load || o.demo || o.fixture || o.sampleSnap {
		return false
	}
	if testing.Testing() || os.Getenv("TEST_GPU") == "1" || os.Getenv("ZALO_ALLOW_MULTI_INSTANCE") == "1" {
		return false
	}
	return true
}

func handleSingleInstanceIPC(msg string) {
	msg = strings.TrimSpace(msg)
	if strings.HasPrefix(strings.ToLower(msg), "zalo://") {
		_ = desktopOS.enqueueProtocolURI(msg)
	}
	runOnSDLThread(func() {
		desktopOS.showFromTray()
	})
	wakeUI()
}

// Run starts the desktop event loop on the calling thread.
func Run(version, revision string) {
	buildID, buildCommit = version, revision
	opts, err := parseLaunchArgs(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "Usage: zalo-go [login|sample|demo|load|fixture|bench|preview] [--profile NAME] [--data-dir PATH]")
		os.Exit(2)
	}
	if opts.version {
		printVersion()
		return
	}
	runtime.LockOSThread()
	// A fixed 32 MiB ceiling can sit below the live heap after login.
	// Let the collector scale with retained data and honor operator overrides.
	if _, set := os.LookupEnv("GOGC"); !set {
		debug.SetGCPercent(60)
	}
	preview, bench, load, sampleMode, demo := opts.preview, opts.bench, opts.load, opts.sampleMode, opts.demo
	live = opts.live
	remember = opts.remember
	launchProfile = opts.profile
	launchDataDir = opts.dataDir
	profileMigrationAllowed = true
	if shouldUseSingleInstance(opts) {
		fwd := strings.TrimSpace(opts.protocolURI)
		if fwd == "" {
			fwd = "FOCUS"
		}
		lock, isPrimary, lockErr := acquireSingleInstance(fwd, handleSingleInstanceIPC)
		if lockErr != nil {
			showProfileStartupError(lockErr)
			return
		}
		if !isPrimary {
			return
		}
		if lock != nil {
			defer lock.Close()
		}
	}
	if live {
		startPhoneDiagnostics()
	}
	if opts.protocolURI != "" {
		_ = desktopOS.enqueueProtocolURI(opts.protocolURI)
	}
	cfg, e := clientConfig(remember)
	profileMigrationAllowed = false
	if e != nil {
		showProfileStartupError(e)
		return
	}
	sessionPath = cfg.SessionFile
	client, e := zalo.NewClient(cfg)
	if e != nil && remember {
		initSDL(true)
		defer shutdown()
		api.ShowSimpleMessageBox(0x10, "Zalo Go", "Không mở được phiên đã lưu. Dữ liệu cũ vẫn được giữ nguyên. Có thể dùng chế độ --private để đăng nhập tạm thời.", win)
		return
	}
	must(e)
	defer client.Close()
	if bench {
		sample("core")
	}
	initSDL(opts.hidden)
	defer shutdown()
	if profileMigrationWarning != nil {
		api.ShowSimpleMessageBox(0x30, "Zalo Go", profileStartupMessage(profileMigrationWarning, true), win)
	}
	if live || (sampleMode && !opts.sampleSnap) {
		desktopOS.startRuntime()
		defer desktopOS.shutdown()
	}
	if live {
		runLive(client)
	} else if sampleMode {
		runSample(opts.sampleSnap)
	} else if load || demo {
		runLoad(client, demo)
	} else if preview {
		for _, name := range []string{"light", "dark", "compact"} {
			if name == "dark" {
				theme = night
			}
			if name == "compact" {
				infoOpen = false
				theme = day
			}
			scene()
			snap("gpu-" + name + ".png")
			api.RenderPresent(renderer)
		}
	} else if bench {
		api.StartTextInput()
		defer api.StopTextInput()
		sample("renderer")
		scene()
		api.RenderPresent(renderer)
		time.Sleep(time.Millisecond * 250)
		sample("first")
		start := time.Now()
		for i := 0; i < 60; i++ {
			hovering = i % 9
			scene()
			api.RenderPresent(renderer)
		}
		fmt.Printf("submission_ms=%.2f\n", float64(time.Since(start).Microseconds())/60000)
		time.Sleep(time.Millisecond * 400)
		sample("warm")
		theme = night
		scene()
		api.RenderPresent(renderer)
		time.Sleep(200 * time.Millisecond)
		sample("dark")
		if slices.Contains(os.Args, "--exercise") {
			for j := 0; j < 3; j++ {
				for i := range people {
					choose(i)
					scene()
					api.RenderPresent(renderer)
				}
				for i := 0; i < 8; i++ {
					gallery = i
					scene()
					api.RenderPresent(renderer)
				}
				gallery = -1
				choose(3)
				scene()
				api.RenderPresent(renderer)
			}
			time.Sleep(time.Millisecond * 500)
			sample("after_gallery")
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		fmt.Printf("cache=%d heap=%d sys=%d unused=%d\n", len(textures), m.HeapAlloc, m.Sys, m.HeapIdle-m.HeapReleased)
	} else {
		loop(nil, true)
	}
	runtime.KeepAlive(client)
}
