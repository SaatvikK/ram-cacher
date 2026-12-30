package cli

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/SaatvikK/ram-cacher/internal/cache"
	"github.com/SaatvikK/ram-cacher/internal/proxy"
)

func run(args []string, e *env) int {
	if len(args) != 0 {
		fmt.Fprintln(e.errOut, "usage: ram-cacher run")
		return 2
	}

	// from here on every log line also goes to logs/YYYY-MM-DD.log
	logDir, closeLogs := setupLogs(e.path, true)
	defer closeLogs()
	if logDir == "" {
		logDir = "stderr only"
	}
	log.Printf("[cli] === ram-cacher started (pid %d), services from %s, logging to %s ===", os.Getpid(), e.path, logDir)
	defer log.Printf("[cli] === ram-cacher stopped (pid %d) ===", os.Getpid()) // after the watcher has stopped

	allProxyPs, allRealPs, err := proxy.GetPorts()
	if err != nil {
		log.Printf("[cli] could not read proxy ports: %v", err)
		return 1
	}

	if len(allRealPs) != len(allProxyPs) {
		log.Printf("[cli] got %d proxy ports but %d real ports from services.json", len(allProxyPs), len(allRealPs))
		return 1
	}
	if len(allRealPs) == 0 {
		log.Printf("[cli] no services registered in %s. Add one with ram-cacher add", e.path)
		return 1
	}

	// Ctrl-C or systemctl stop: cancels ctx, which stops the watcher
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	stopWatcher := startWatcher(ctx, e.path)
	defer stopWatcher()

	// a [memory] line every MemoryLogInterval: available RAM and what the services are using
	go cache.MemoryLogger(ctx, cache.MemoryLogInterval)

	proxyChan := make(chan error)

	// wait group
	var mutex sync.Mutex

	// In-Use Group: tracks requests in flight per service, so evict skips busy ones
	inUse := cache.NewInUse()

	for i, _ := range allRealPs {
		realp := allRealPs[i]
		proxyp := allProxyPs[i]

		go proxy.SpinUpProxy(realp, proxyp, proxyChan, &mutex, inUse)
	}

	for range allRealPs {
		select {
		case err := <-proxyChan: // one receive per proxy
			log.Printf("[proxy] stopped: %v", err)
		case <-ctx.Done():
			log.Println("[cli] shutting down: signal received")
			return 0
		}
	}

	log.Println("[cli] every proxy has stopped")
	return 1
}

// startWatcher runs mem-watcher.sh on services.json in the background and returns a function
// that stops it. If the script can't be found, it logs a warning and carries on: mem_r values
// from `add` still keep the budget, they just don't get refined.
func startWatcher(ctx context.Context, servicesPath string) (stop func()) {
	script := findWatcher()
	if script == "" {
		log.Println("[cli] warning: mem-watcher.sh not found next to the binary or in the current directory; RAM use won't be measured")
		return func() {}
	}
	if abs, err := filepath.Abs(servicesPath); err == nil {
		servicesPath = abs
	}

	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, "bash", script, servicesPath)
	// its output goes through the log package: timestamped, "[watcher] " in front, into the day's file
	out := &lineLogger{prefix: "[watcher] ", logf: func(s string) { log.Print(s) }}
	cmd.Stdout = out
	cmd.Stderr = out
	// its own process group, so stopping it also stops the `sleep` it's waiting in
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second

	if err := cmd.Start(); err != nil {
		cancel()
		log.Printf("[cli] warning: could not start %s: %v; RAM use won't be measured", script, err)
		return func() {}
	}
	log.Printf("[cli] memory watcher started (%s, pid %d)", script, cmd.Process.Pid)

	done := make(chan struct{})
	go func() {
		err := cmd.Wait() // also waits until all its output has been copied into out
		out.Flush()
		if ctx.Err() == nil {
			log.Printf("[cli] warning: memory watcher exited on its own (%v); RAM use is no longer being measured", err)
		}
		close(done)
	}()

	return func() {
		cancel()
		<-done
	}
}

// findWatcher looks for mem-watcher.sh next to the binary, then in the working directory,
// the same order cache.ServicesPath uses for services.json.
func findWatcher() string {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "mem-watcher.sh")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if _, err := os.Stat("mem-watcher.sh"); err == nil {
		if abs, err := filepath.Abs("mem-watcher.sh"); err == nil {
			return abs
		}
	}
	return ""
}
