//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSys(t *testing.T, root, name string, files map[string]string) {
	dir := filepath.Join(root, name)
	os.MkdirAll(dir, 0o755)
	for k, v := range files {
		os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0o644)
	}
}

func TestLinuxPower(t *testing.T) {
	root := t.TempDir()
	writeSys(t, root, "BAT0", map[string]string{"type": "Battery", "capacity": "57", "status": "Discharging"})
	writeSys(t, root, "AC", map[string]string{"type": "Mains", "online": "0"})
	writeSys(t, root, "hidpp_battery_0", map[string]string{"type": "Battery", "scope": "Device", "capacity": "5"})
	p := linuxPower(root)
	if !p.HasBattery || p.Percent != 57 || p.OnAC {
		t.Fatalf("%+v", p)
	}
	writeSys(t, root, "AC", map[string]string{"online": "1"})
	if p := linuxPower(root); !p.OnAC {
		t.Fatalf("plugged in: %+v", p)
	}
	if p := linuxPower(t.TempDir()); p.HasBattery || !p.OnAC {
		t.Fatalf("desktop: %+v", p)
	}
}

// fakeInhibit puts a stand-in systemd-inhibit first on PATH. It logs its
// arguments and runs the held command like the real one does.
func fakeInhibit(t *testing.T) string {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$@\" >> " + log + "\nwhile [ $# -gt 0 ]; do case \"$1\" in --*) shift;; *) break;; esac; done\n\"$@\"\n"
	os.WriteFile(filepath.Join(dir, "systemd-inhibit"), []byte(script), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return log
}

func inhibitorRunning() bool {
	procs, _ := listProcesses()
	for _, p := range procs {
		if strings.Contains(strings.Join(p.Argv, " "), "--who=Second Shift") {
			return true
		}
	}
	return false
}

func TestLinuxInhibitApplyRestore(t *testing.T) {
	log := fakeInhibit(t)
	b := &linuxBackend{}
	if _, err := b.ReadCurrent(); err != nil {
		t.Fatal(err)
	}
	if err := b.Apply(); err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log)
	if !strings.Contains(string(args), "--what=handle-lid-switch:sleep:idle") || !strings.Contains(string(args), "--mode=block") {
		t.Fatalf("args: %s", args)
	}
	if err := b.Verify(nil); err != nil || !inhibitorRunning() {
		t.Fatal("inhibitor not running")
	}
	b.Restore(nil)
	time.Sleep(300 * time.Millisecond)
	if inhibitorRunning() {
		t.Fatal("inhibitor survived Restore")
	}
	if err := b.Verify(nil); err != ErrDrift {
		t.Fatal("verify should report it gone")
	}
}

func TestLinuxRestoreFromAnotherProcess(t *testing.T) {
	fakeInhibit(t)
	b := &linuxBackend{}
	if err := b.Apply(); err != nil {
		t.Fatal(err)
	}
	other := &linuxBackend{} // like the watchdog: knows nothing
	other.Restore(nil)
	time.Sleep(300 * time.Millisecond)
	if inhibitorRunning() {
		t.Fatal("watchdog-style restore did not end the inhibitor")
	}
}

func TestLinuxInhibitRefused(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "systemd-inhibit"), []byte("#!/bin/sh\necho 'Failed to inhibit: Access denied' >&2\nexit 1\n"), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	b := &linuxBackend{}
	if err := b.Apply(); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("got %v", err)
	}
}
