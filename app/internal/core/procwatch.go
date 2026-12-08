package core

import (
	"path"
	"strings"
	"time"
)

// Proc is one process from the OS process list.
type Proc struct {
	PID  int
	CPU  time.Duration // total CPU time used so far
	Argv []string      // argv[0..]; on Windows only the exe name is known
}

// baseName returns the file name without the extensions agent launchers
// commonly carry (.exe, .js, ...).
func baseName(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	b := path.Base(s)
	for _, ext := range []string{".exe", ".EXE", ".js", ".mjs", ".cjs", ".py"} {
		if strings.HasSuffix(b, ext) {
			return strings.TrimSuffix(b, ext)
		}
	}
	return b
}

// interpreters run agents written as scripts: "node /usr/local/bin/codex".
var interpreters = map[string]bool{
	"node": true, "bun": true, "deno": true, "python": true, "python3": true,
}

// MatchLabel returns the label of the watch that matches this process, or "".
// A process matches when its program name is one of the watch's names, or
// when it is an interpreter whose script (first non-flag argument) is.
func MatchLabel(argv []string, watches []Watch) string {
	if len(argv) == 0 {
		return ""
	}
	candidates := []string{baseName(argv[0])}
	// macOS's framework Python shows up as "Python", so compare in lower case.
	interp := strings.ToLower(candidates[0])
	if interpreters[interp] || strings.HasPrefix(interp, "python3.") {
		for _, a := range argv[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			candidates = append(candidates, baseName(a))
			break
		}
	}
	for _, w := range watches {
		for _, n := range w.Names {
			for _, c := range candidates {
				if c == n {
					return w.Label
				}
			}
		}
	}
	return ""
}

// CPUTracker turns CPU-time snapshots into "is this agent busy?" answers.
type CPUTracker struct {
	last   map[int]time.Duration
	lastAt time.Time
}

// Busy takes a fresh process list and returns the labels of watched programs
// whose CPU use since the previous call is at least thresholdPercent of one
// core. The first call only records a baseline and returns nothing.
func (t *CPUTracker) Busy(procs []Proc, watches []Watch, thresholdPercent float64, now time.Time) []string {
	prev, prevAt := t.last, t.lastAt
	t.last = make(map[int]time.Duration, len(procs))
	t.lastAt = now
	wall := now.Sub(prevAt)
	busy := map[string]bool{}
	var out []string
	for _, p := range procs {
		label := MatchLabel(p.Argv, watches)
		if label == "" {
			continue
		}
		t.last[p.PID] = p.CPU
		if prev == nil || wall <= 0 {
			continue
		}
		before, ok := prev[p.PID]
		if !ok || p.CPU < before {
			continue // new process (or pid reused): measure from the next tick
		}
		pct := float64(p.CPU-before) / float64(wall) * 100
		if pct >= thresholdPercent && !busy[label] {
			busy[label] = true
			out = append(out, label)
		}
	}
	return out
}
