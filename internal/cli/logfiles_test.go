package cli

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDailyFileRollsOverAtMidnight(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 30, 23, 59, 58, 0, time.Local)
	d := &dailyFile{dir: dir, now: func() time.Time { return now }}
	defer d.Close()

	fmt.Fprintln(d, "before midnight")
	now = now.Add(3 * time.Second) // 2026-12-31 00:00:01
	fmt.Fprintln(d, "after midnight")
	fmt.Fprintln(d, "still the 31st")

	if got := readFile(t, filepath.Join(dir, "2026-12-30.log")); got != "before midnight\n" {
		t.Errorf("30th: %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "2026-12-31.log")); got != "after midnight\nstill the 31st\n" {
		t.Errorf("31st: %q", got)
	}
}

// a restart on the same day appends to that day's file instead of replacing it
func TestDailyFileAppendsAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	now := func() time.Time { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.Local) }
	for _, line := range []string{"first run", "second run"} {
		d := &dailyFile{dir: dir, now: now}
		fmt.Fprintln(d, line)
		d.Close()
	}
	if got := readFile(t, filepath.Join(dir, "2026-12-30.log")); got != "first run\nsecond run\n" {
		t.Errorf("got %q", got)
	}
}

func TestDailyFileConcurrent(t *testing.T) {
	dir := t.TempDir()
	d := &dailyFile{dir: dir, now: time.Now}
	defer d.Close()

	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() { fmt.Fprintf(d, "line %03d\n", i) })
	}
	wg.Wait()

	got := strings.Split(strings.TrimSpace(readFile(t, filepath.Join(dir, time.Now().Format("2006-01-02")+".log"))), "\n")
	if len(got) != 200 {
		t.Fatalf("want 200 whole lines, got %d", len(got))
	}
	for _, l := range got {
		if len(l) != len("line 000") || !strings.HasPrefix(l, "line ") {
			t.Fatalf("mangled line %q", l)
		}
	}
}

func TestLineLogger(t *testing.T) {
	var got []string
	l := &lineLogger{prefix: "watcher: ", logf: func(s string) { got = append(got, s) }}

	l.Write([]byte("one\ntw"))    // a line, then half of one
	l.Write([]byte("o\n\nthree")) // the rest of it, an empty line, an unfinished line
	if want := []string{"watcher: one", "watcher: two", "watcher: "}; !slices.Equal(got, want) {
		t.Fatalf("before flush: %q, want %q", got, want)
	}
	l.Flush()
	l.Flush() // nothing left: no extra line
	if want := []string{"watcher: one", "watcher: two", "watcher: ", "watcher: three"}; !slices.Equal(got, want) {
		t.Fatalf("after flush: %q, want %q", got, want)
	}
}

// stdout and stderr are copied in by two goroutines at once
func TestLineLoggerConcurrent(t *testing.T) {
	var mu sync.Mutex
	var got []string
	l := &lineLogger{prefix: "w: ", logf: func(s string) { mu.Lock(); got = append(got, s); mu.Unlock() }}

	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() { fmt.Fprintf(l, "msg %03d\n", i) })
	}
	wg.Wait()
	if len(got) != 100 {
		t.Fatalf("want 100 lines, got %d", len(got))
	}
	for _, s := range got {
		if !strings.HasPrefix(s, "w: msg ") || len(s) != len("w: msg 000") {
			t.Fatalf("mangled line %q", s)
		}
	}
}

func TestSetupLogs(t *testing.T) {
	dir := t.TempDir()
	logDir, closeLogs := setupLogs(filepath.Join(dir, "services.json"), true)
	if logDir != filepath.Join(dir, "logs") {
		t.Fatalf("log dir %q", logDir)
	}
	log.Print("hello from setupLogs test")
	closeLogs()

	got := readFile(t, filepath.Join(logDir, time.Now().Format("2006-01-02")+".log"))
	if !strings.Contains(got, "hello from setupLogs test") {
		t.Fatalf("log file: %q", got)
	}

	// the directory can't be made: stderr only, no panic
	blocker := filepath.Join(dir, "file")
	os.WriteFile(blocker, nil, 0o644)
	if logDir, closeLogs := setupLogs(filepath.Join(blocker, "services.json"), true); logDir != "" {
		t.Errorf("want no log dir when it can't be created, got %q", logDir)
	} else {
		closeLogs()
	}
}
