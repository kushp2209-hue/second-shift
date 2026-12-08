package platform

import (
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"secondshift/internal/core"
)

// These parsers have no build tags so they are unit-tested on every OS.

var battPercentRe = regexp.MustCompile(`(\d{1,3})%`)

// ParsePmsetBatt reads the output of `pmset -g batt`.
func ParsePmsetBatt(out string) core.PowerInfo {
	info := core.PowerInfo{Percent: -1}
	info.OnAC = strings.Contains(out, "'AC Power'")
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "InternalBattery") {
			info.HasBattery = true
			if m := battPercentRe.FindStringSubmatch(line); m != nil {
				if p, err := strconv.Atoi(m[1]); err == nil && p >= 0 && p <= 100 {
					info.Percent = p
				}
			}
		}
	}
	if !info.HasBattery {
		info.OnAC = true // a desktop Mac, or a reading we don't understand
	}
	return info
}

var sleepDisabledRe = regexp.MustCompile(`(?m)^\s*SleepDisabled\s+(\d+)`)

// ParseSleepDisabled reads SleepDisabled from `pmset -g` output.
func ParseSleepDisabled(out string) (string, bool) {
	m := sleepDisabledRe.FindStringSubmatch(out)
	if m == nil {
		return "", false
	}
	if m[1] == "0" {
		return "0", true
	}
	return "1", true
}

// ParseCPUTime reads ps's cumulative CPU time: "[[dd-]hh:]mm:ss[.ss]".
func ParseCPUTime(s string) (time.Duration, bool) {
	days := 0
	if i := strings.IndexByte(s, '-'); i >= 0 {
		d, err := strconv.Atoi(s[:i])
		if err != nil {
			return 0, false
		}
		days = d
		s = s[i+1:]
	}
	parts := strings.Split(s, ":")
	if len(parts) < 1 || len(parts) > 3 {
		return 0, false
	}
	secs, err := strconv.ParseFloat(parts[len(parts)-1], 64)
	if err != nil {
		return 0, false
	}
	total := secs
	mult := 60.0
	for i := len(parts) - 2; i >= 0; i-- {
		v, err := strconv.Atoi(parts[i])
		if err != nil {
			return 0, false
		}
		total += float64(v) * mult
		mult *= 60
	}
	total += float64(days) * 86400
	return time.Duration(total * float64(time.Second)), true
}

// ParsePs reads `ps -axww -o pid=,time=,args=` output.
func ParsePs(out string) []core.Proc {
	var procs []core.Proc
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		cpu, ok := ParseCPUTime(f[1])
		if !ok {
			continue
		}
		procs = append(procs, core.Proc{PID: pid, CPU: cpu, Argv: f[2:]})
	}
	return procs
}

// startDetached starts a command and reaps it in the background.
func startDetached(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
