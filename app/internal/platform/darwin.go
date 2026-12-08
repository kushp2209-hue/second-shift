//go:build darwin

package platform

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"secondshift/internal/core"
)

// How it works on macOS
//
// Closing a MacBook's lid sleeps it even while apps hold "don't sleep"
// assertions (that is all caffeinate does). The one switch that stops it is
// the kernel's SleepDisabled setting, set with `pmset -a disablesleep 1`,
// which needs root. Setup installs a sudoers rule that allows exactly two
// commands without a password:
//
//	/usr/bin/pmset -a disablesleep 1
//	/usr/bin/pmset -a disablesleep 0
//
// Nothing else runs as root.

const (
	pmset         = "/usr/bin/pmset"
	sudo          = "/usr/bin/sudo"
	sudoersFile   = "/etc/sudoers.d/second-shift"
	launchAgentID = "app.secondshift.SecondShift"
)

type darwin struct{}

func native() Backend { return darwin{} }

func (darwin) Name() string { return "pmset disablesleep" }

func run(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", err
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return out.String(), fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
		}
		return out.String(), nil
	case <-time.After(15 * time.Second):
		_ = cmd.Process.Kill()
		return "", fmt.Errorf("%s timed out", name)
	}
}

func (darwin) Power() (core.PowerInfo, error) {
	out, err := run(pmset, "-g", "batt")
	if err != nil {
		return core.PowerInfo{Percent: -1, OnAC: true}, err
	}
	return ParsePmsetBatt(out), nil
}

func (darwin) Thermal() core.Thermal { return thermalState() }

var clamshellRe = regexp.MustCompile(`"AppleClamshellState"\s*=\s*(Yes|No)`)

func (darwin) LidClosed() (bool, bool) {
	out, err := run("/usr/sbin/ioreg", "-r", "-k", "AppleClamshellState", "-d", "1")
	if err != nil {
		return false, false
	}
	m := clamshellRe.FindStringSubmatch(out)
	if m == nil {
		return false, false // desktop Mac: no lid
	}
	return m[1] == "Yes", true
}

// currentSleepDisabled reads SleepDisabled from `pmset -g`. Some macOS
// versions don't print it; then we assume the normal value, 0.
func currentSleepDisabled() string {
	out, err := run(pmset, "-g")
	if err != nil {
		return "0"
	}
	if v, ok := ParseSleepDisabled(out); ok {
		return v
	}
	return "0"
}

func (darwin) ReadCurrent() (map[string]string, error) {
	return map[string]string{"sleepDisabled": currentSleepDisabled()}, nil
}

func (d darwin) Apply() error {
	if _, err := run(sudo, "-n", pmset, "-a", "disablesleep", "1"); err != nil {
		if d.SetupNeeded() {
			return ErrSetupNeeded
		}
		return err
	}
	return nil
}

// Verify can't check reliably: newer macOS versions may not print
// SleepDisabled in `pmset -g`. Only report drift when it is printed and 0.
func (darwin) Verify(map[string]string) error {
	out, err := run(pmset, "-g")
	if err != nil {
		return nil
	}
	if v, ok := ParseSleepDisabled(out); ok && v == "0" {
		return ErrDrift
	}
	return nil
}

func (darwin) Restore(prev map[string]string) error {
	v := prev["sleepDisabled"]
	if v != "1" {
		v = "0"
	}
	_, err := run(sudo, "-n", pmset, "-a", "disablesleep", v)
	return err
}

func (darwin) HoldIdle(bool) {}

func (darwin) DisplayOff() error {
	_, err := run(pmset, "displaysleepnow")
	return err
}

func (darwin) SetupNeeded() bool {
	_, err := os.Stat(sudoersFile)
	return err != nil
}

var safeUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// SudoersRule is the exact rule Setup installs.
func SudoersRule(username string) string {
	return "# Installed by Second Shift. Lets " + username + " switch lid-closed sleep\n" +
		"# on and off without a password, and nothing else. Remove with:\n" +
		"#   sudo rm " + sudoersFile + "\n" +
		username + " ALL = (root) NOPASSWD: " + pmset + " -a disablesleep 1, " + pmset + " -a disablesleep 0\n"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func appleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func runAsAdmin(shellCmd, prompt string) error {
	script := "do shell script " + appleScriptString(shellCmd) +
		" with prompt " + appleScriptString(prompt) + " with administrator privileges"
	_, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return errors.New("the admin password dialog was cancelled or failed")
		}
		return err
	}
	return nil
}

func (darwin) Setup() error {
	u, err := user.Current()
	if err != nil {
		return err
	}
	if !safeUser.MatchString(u.Username) {
		return fmt.Errorf("can't set up for the user name %q automatically; see the guide for the manual steps", u.Username)
	}
	tmp, err := os.CreateTemp("", "second-shift-sudoers-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(SudoersRule(u.Username)); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()
	q := shellQuote(tmp.Name())
	// Copy into the root-owned folder first, then check that copy, then move
	// it into place: the user-writable temp file is never the one checked.
	// sudo ignores names with a dot in sudoers.d, so the staging file is inert.
	staging := sudoersFile + ".new"
	cmd := "/bin/mkdir -p /etc/sudoers.d" +
		" && /usr/bin/install -m 0440 -o root -g wheel " + q + " " + staging +
		" && /usr/sbin/visudo -cf " + staging +
		" && /bin/mv -f " + staging + " " + sudoersFile +
		" || { /bin/rm -f " + staging + "; exit 1; }"
	return runAsAdmin(cmd, "Second Shift needs your password once, to let it switch lid-closed sleep on and off.")
}

func (darwin) Uninstall() error {
	// Put sleep back to normal first, while we still can.
	_, _ = run(sudo, "-n", pmset, "-a", "disablesleep", "0")
	if _, err := os.Stat(sudoersFile); err != nil {
		return nil
	}
	return runAsAdmin("/bin/rm -f "+sudoersFile+" && "+pmset+" -a disablesleep 0",
		"Second Shift needs your password to remove its setup.")
}

func (darwin) Processes() ([]core.Proc, error) { return listProcesses() }

// ---- start at login (LaunchAgent) ----

func launchAgentPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentID+".plist")
}

func (darwin) LoginItemEnabled() bool {
	_, err := os.Stat(launchAgentPath())
	return err == nil
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (darwin) SetLoginItem(on bool, exe string) error {
	p := launchAgentPath()
	if !on {
		err := os.Remove(p)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + launchAgentID + `</string>
  <key>ProgramArguments</key>
  <array><string>` + xmlEscape(exe) + `</string></array>
  <key>RunAtLoad</key><true/>
  <key>ProcessType</key><string>Interactive</string>
</dict>
</plist>
`
	return core.WriteFileAtomic(p, []byte(plist), 0o644)
}

func (darwin) Notify(title, body string) {
	script := "display notification " + appleScriptString(body) + " with title " + appleScriptString(title)
	_ = startDetached(exec.Command("/usr/bin/osascript", "-e", script))
}

func (d darwin) Alert(title, body string) { d.Notify(title, body) }

func (darwin) Open(target string) error { return startDetached(exec.Command("/usr/bin/open", target)) }
