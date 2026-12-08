package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Logger appends timestamped lines to activity.log, keeping the file small.
// The log answers "why did my laptop sleep (or not)?".
type Logger struct {
	path string
	mu   sync.Mutex
}

const maxLogBytes = 256 * 1024

func NewLogger(dir string) *Logger { return &Logger{path: filepath.Join(dir, "activity.log")} }

func (l *Logger) Path() string { return l.path }

func (l *Logger) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if fi, err := os.Stat(l.path); err == nil && fi.Size() > maxLogBytes {
		_ = os.Rename(l.path, l.path+".old")
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}
