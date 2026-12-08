//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"secondshift/internal/core"
)

// How it works on Linux (beta)
//
// systemd-logind decides what closing the lid does, and lets any program
// running in the user's active session hold an "inhibitor lock" that blocks
// it. Second Shift runs
//
//	systemd-inhibit --what=handle-lid-switch:sleep:idle --mode=block sh -c '<wait for our pid>'
//
// while agents work and stops it afterwards. The lock lives only as long as
// that child process. The child also ends by itself within 5 seconds of
// Second Shift dying, so nothing can be left behind: there is no setting to
// restore. No root is needed on desktops whose polkit rules allow
// inhibitors for the active session (the systemd default).

type linuxBackend struct {
	mu  sync.Mutex
	cmd *exec.Cmd
}

func native() Backend { return &linuxBackend{} }

func (*linuxBackend) Name() string { return "systemd-inhibit" }

// ---- power, heat, lid ----

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (*linuxBackend) Power() (core.PowerInfo, error) {
	return linuxPower("/sys/class/power_supply"), nil
}

// linuxPower reads /sys/class/power_supply: "Battery" type supplies give the
// charge, "Mains" (or USB-C) supplies say whether a charger is connected.
func linuxPower(root string) core.PowerInfo {
	info := core.PowerInfo{Percent: -1}
	entries, _ := os.ReadDir(root)
	sawMains := false
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		switch readTrim(filepath.Join(dir, "type")) {
		case "Battery":
			if readTrim(filepath.Join(dir, "scope")) == "Device" {
				continue // a mouse or headset battery
			}
			info.HasBattery = true
			if p, err := strconv.Atoi(readTrim(filepath.Join(dir, "capacity"))); err == nil && p >= 0 && p <= 100 {
				info.Percent = p
			}
			if st := readTrim(filepath.Join(dir, "status")); st == "Charging" || st == "Full" {
				info.OnAC = true
			}
		case "Mains", "USB", "USB_C", "USB_PD":
			sawMains = true
			if readTrim(filepath.Join(dir, "online")) == "1" {
				info.OnAC = true
			}
		}
	}
	if !info.HasBattery {
		info.OnAC = true
	} else if !sawMains && !info.OnAC {
		// No charger reported at all; trust the battery's own status.
		info.OnAC = false
	}
	return info
}

func (*linuxBackend) Thermal() core.Thermal { return core.ThermalUnknown }

func (*linuxBackend) LidClosed() (bool, bool) {
	matches, _ := filepath.Glob("/proc/acpi/button/lid/*/state")
	for _, m := range matches {
		s := readTrim(m) // "state:      open"
		if strings.Contains(s, "closed") {
			return true, true
		}
		if strings.Contains(s, "open") {
			return false, true
		}
	}
	return false, false
}

// ---- the inhibitor ----

func (*linuxBackend) ReadCurrent() (map[string]string, error) {
	if _, err := exec.LookPath("systemd-inhibit"); err != nil {
		return nil, errors.New("systemd-inhibit was not found; Second Shift needs a systemd-based Linux")
	}
	return map[string]string{}, nil
}

func (b *linuxBackend) Apply() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd != nil { // the waiter goroutine sets it to nil when the process ends
		return nil
	}
	// The held command waits for our process to go away, so the lock can't
	// outlive us even if we are killed with SIGKILL.
	wait := fmt.Sprintf("while kill -0 %d 2>/dev/null; do sleep 5; done", os.Getpid())
	cmd := exec.Command("systemd-inhibit",
		"--what=handle-lid-switch:sleep:idle",
		"--who="+inhibitWho,
		"--why=AI agent working",
		"--mode=block",
		"/bin/sh", "-c", wait)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	// If polkit refuses, systemd-inhibit exits at once.
	select {
	case err := <-exited:
		return fmt.Errorf("systemd-inhibit refused: %v %s", err, strings.TrimSpace(stderr.String()))
	case <-time.After(700 * time.Millisecond):
	}
	b.cmd = cmd
	go func() {
		<-exited
		b.mu.Lock()
		if b.cmd == cmd {
			b.cmd = nil
		}
		b.mu.Unlock()
	}()
	return nil
}

func (b *linuxBackend) Verify(map[string]string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd == nil {
		return ErrDrift
	}
	return nil
}

const inhibitWho = "Second Shift"

// Restore ends the inhibitor (its whole process group). Called from another
// process (the watchdog), it finds any of our inhibitors in /proc instead.
func (b *linuxBackend) Restore(map[string]string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd != nil && b.cmd.Process != nil {
		_ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGTERM)
		b.cmd = nil
		return nil
	}
	procs, _ := listProcesses()
	for _, p := range procs {
		isInhibit := len(p.Argv) > 1 && (filepath.Base(p.Argv[0]) == "systemd-inhibit" ||
			filepath.Base(p.Argv[1]) == "systemd-inhibit") // [1]: run through a shell
		if isInhibit {
			for _, a := range p.Argv {
				if a == "--who="+inhibitWho {
					_ = syscall.Kill(-p.PID, syscall.SIGTERM)
					_ = syscall.Kill(p.PID, syscall.SIGTERM)
				}
			}
		}
	}
	return nil
}

func (*linuxBackend) HoldIdle(bool)     {}
func (*linuxBackend) DisplayOff() error { return nil } // logind turns the panel off with the lid
func (*linuxBackend) SetupNeeded() bool { return false }
func (*linuxBackend) Setup() error      { return nil }
func (*linuxBackend) Uninstall() error  { return nil }

func (*linuxBackend) Processes() ([]core.Proc, error) { return listProcesses() }

// ---- start at login (XDG autostart) ----

func autostartPath() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", "second-shift.desktop")
}

func (*linuxBackend) LoginItemEnabled() bool {
	_, err := os.Stat(autostartPath())
	return err == nil
}

func (*linuxBackend) SetLoginItem(on bool, exe string) error {
	p := autostartPath()
	if !on {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	entry := "[Desktop Entry]\nType=Application\nName=Second Shift\n" +
		"Comment=Keeps the laptop awake with the lid closed while AI agents work\n" +
		"Exec=\"" + strings.ReplaceAll(exe, `"`, `\"`) + "\"\nX-GNOME-Autostart-enabled=true\nTerminal=false\n"
	return core.WriteFileAtomic(p, []byte(entry), 0o644)
}

func (*linuxBackend) Notify(title, body string) {
	_ = startDetached(exec.Command("notify-send", "--app-name=Second Shift", title, body))
}

func (b *linuxBackend) Alert(title, body string) { b.Notify(title, body) }

func (*linuxBackend) Open(t string) error { return startDetached(exec.Command("xdg-open", t)) }

// listProcesses reads /proc. CPU time is utime+stime in clock ticks; Linux
// uses 100 ticks per second on every mainstream configuration.
func listProcesses() ([]core.Proc, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var procs []core.Proc
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue
		}
		s := string(stat)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 13 {
			continue
		}
		ut, _ := strconv.ParseInt(f[11], 10, 64)
		st, _ := strconv.ParseInt(f[12], 10, 64)
		cmdline, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		argv := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
		if len(argv) == 1 && argv[0] == "" {
			continue // kernel thread
		}
		procs = append(procs, core.Proc{
			PID:  pid,
			CPU:  time.Duration(ut+st) * (time.Second / 100),
			Argv: argv,
		})
	}
	return procs, nil
}
