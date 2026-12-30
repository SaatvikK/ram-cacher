package cli

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// setupLogs makes the logs directory next to services.json and sends everything written with
// the log package (every package's log.Printf) to both stderr and that day's file,
// logs/YYYY-MM-DD.log. The returned function closes the file.
//
// If the directory can't be made, it warns and logs go to stderr only: a logging problem
// shouldn't stop the cacher.
func setupLogs(servicesPath string) (dir string, closeLogs func()) {
	dir = filepath.Join(filepath.Dir(servicesPath), "logs")
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("Warning: could not create log directory %s: %v; logging to stderr only.", dir, err)
		return "", func() {}
	}

	daily := &dailyFile{dir: dir, now: time.Now}
	log.SetOutput(io.MultiWriter(os.Stderr, daily))
	return dir, func() {
		log.SetOutput(os.Stderr)
		daily.Close()
	}
}

// dailyFile is an io.Writer that appends to dir/YYYY-MM-DD.log, moving on to the next day's
// file at midnight (local time, the same clock the log timestamps use). Safe for concurrent use.
type dailyFile struct {
	dir string
	now func() time.Time // time.Now; swapped in tests

	mu   sync.Mutex
	day  string // date of the open file
	file *os.File
}

func (d *dailyFile) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	today := d.now().Format("2006-01-02")
	if d.file == nil || today != d.day {
		if d.file != nil {
			d.file.Close()
			d.file = nil
		}
		f, err := os.OpenFile(filepath.Join(d.dir, today+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			// this line is lost from the file (it still went to stderr); the next write tries again
			return 0, fmt.Errorf("opening log file: %w", err)
		}
		d.file, d.day = f, today
	}
	return d.file.Write(p)
}

func (d *dailyFile) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.file == nil {
		return nil
	}
	err := d.file.Close()
	d.file = nil
	return err
}

// lineLogger is an io.Writer that turns whatever is written to it into log lines, one per
// line of text, each with prefix. Used for the watcher's stdout and stderr, so its output gets
// timestamps and lands in the day's log file. Safe for concurrent use (stdout and stderr are
// copied in by separate goroutines).
type lineLogger struct {
	prefix string
	logf   func(string) // log.Print; swapped in tests

	mu  sync.Mutex
	buf []byte // a line that hasn't ended yet
}

func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		l.logf(l.prefix + string(l.buf[:i]))
		l.buf = l.buf[i+1:]
	}
	return len(p), nil
}

// Flush logs anything left over that didn't end in a newline.
func (l *lineLogger) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.buf) > 0 {
		l.logf(l.prefix + string(l.buf))
		l.buf = nil
	}
}
