package main

// End-to-end tests: build the real binary and drive it the way Claude Code,
// a terminal and a crash would, against the fake OS backend.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"secondshift/internal/core"
	"secondshift/internal/platform"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "ss-bin")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "secondshift")
	out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t    *testing.T
	home string
	osf  string
}

func newEnv(t *testing.T, watch bool) *env {
	if runtime.GOOS == "windows" {
		t.Skip("e2e tests use Unix signals")
	}
	home := t.TempDir()
	osf := filepath.Join(home, "fake-os.json")
	b, _ := json.Marshal(platform.FakeOS{SleepDisabled: "0", HasBattery: true, Percent: 80, OnAC: true, SetupDone: true})
	os.WriteFile(osf, b, 0o644)
	cfg := core.DefaultConfig()
	cfg.GraceSeconds = 0
	cfg.WatchProcesses = watch
	core.SaveConfig(home, cfg)
	// First-run marker so the test doesn't touch login items.
	os.WriteFile(filepath.Join(home, ".first-run-done"), []byte("x"), 0o644)
	return &env{t: t, home: home, osf: osf}
}

func (e *env) cmd(args ...string) *exec.Cmd {
	c := exec.Command(bin, args...)
	c.Env = append(os.Environ(),
		"SECONDSHIFT_HOME="+e.home,
		"SECONDSHIFT_FAKE_OS="+e.osf,
		"SECONDSHIFT_TICK_MS=200",
		"CLAUDE_CONFIG_DIR="+filepath.Join(e.home, "claude"),
	)
	return c
}

func (e *env) sleepDisabled() string {
	var s platform.FakeOS
	b, _ := os.ReadFile(e.osf)
	json.Unmarshal(b, &s)
	return s.SleepDisabled
}

func (e *env) waitFor(what string, want string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if e.sleepDisabled() == want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	log, _ := os.ReadFile(filepath.Join(e.home, "activity.log"))
	e.t.Fatalf("%s: sleepDisabled never became %s\nlog:\n%s", what, want, log)
}

func (e *env) hook(event, session string, extra string) {
	c := e.cmd("claude-hook")
	c.Stdin = strings.NewReader(`{"hook_event_name":"` + event + `","session_id":"` + session + `"` + extra + `}`)
	out, err := c.CombinedOutput()
	if err != nil || len(out) != 0 {
		e.t.Fatalf("hook %s: err=%v output=%q (hooks must be silent)", event, err, out)
	}
}

func (e *env) startDaemon() *exec.Cmd {
	d := e.cmd("daemon")
	if err := d.Start(); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		d.Process.Signal(syscall.SIGTERM)
		d.Wait()
	})
	time.Sleep(500 * time.Millisecond)
	return d
}

func TestClaudeHooksDriveSleep(t *testing.T) {
	e := newEnv(t, false)
	e.startDaemon()
	e.hook("UserPromptSubmit", "abc", "")
	e.waitFor("prompt", "1", 5*time.Second)
	e.hook("PostToolUse", "abc", "")
	e.hook("Notification", "abc", `,"notification_type":"permission_prompt"`)
	e.waitFor("waiting for permission", "0", 5*time.Second)
	e.hook("UserPromptSubmit", "abc", "")
	e.waitFor("second prompt", "1", 5*time.Second)
	e.hook("Stop", "abc", "")
	e.waitFor("stop", "0", 5*time.Second)
}

func TestCleanQuitRestores(t *testing.T) {
	e := newEnv(t, false)
	d := e.startDaemon()
	e.hook("UserPromptSubmit", "q", "")
	e.waitFor("prompt", "1", 5*time.Second)
	d.Process.Signal(syscall.SIGTERM)
	d.Wait()
	if e.sleepDisabled() != "0" {
		t.Fatal("SIGTERM did not restore sleep")
	}
}

func TestWatchdogRestoresAfterCrash(t *testing.T) {
	e := newEnv(t, false)
	d := e.startDaemon()
	e.hook("UserPromptSubmit", "crash", "")
	e.waitFor("prompt", "1", 5*time.Second)
	d.Process.Kill() // SIGKILL: no chance to clean up
	d.Wait()
	e.waitFor("watchdog", "0", 15*time.Second)
	log, _ := os.ReadFile(filepath.Join(e.home, "activity.log"))
	if !strings.Contains(string(log), "watchdog") {
		t.Fatalf("log does not mention the watchdog:\n%s", log)
	}
}

func TestRestartRecoversStaleState(t *testing.T) {
	e := newEnv(t, false)
	// Simulate a power cut: engaged state on disk, no app, no watchdog.
	core.SaveState(e.home, core.EngageState{Engaged: true, Previous: map[string]string{"sleepDisabled": "0"}})
	b, _ := os.ReadFile(e.osf)
	os.WriteFile(e.osf, []byte(strings.Replace(string(b), `"sleepDisabled":"0"`, `"sleepDisabled":"1"`, 1)), 0o644)
	if e.sleepDisabled() != "1" {
		t.Fatal("setup")
	}
	e.startDaemon()
	e.waitFor("recover on start", "0", 5*time.Second)
}

func TestRunWrapper(t *testing.T) {
	e := newEnv(t, false)
	e.startDaemon()
	c := e.cmd("run", "--", "sh", "-c", "sleep 2; exit 7")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	e.waitFor("run", "1", 5*time.Second)
	err := c.Wait()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 7 {
		t.Fatalf("exit code not passed through: %v", err)
	}
	e.waitFor("run finished", "0", 5*time.Second)
}

func TestProcessWatch(t *testing.T) {
	e := newEnv(t, true)
	// A fake "codex" that burns CPU, started as `python3 .../codex`.
	dir := t.TempDir()
	script := filepath.Join(dir, "codex")
	os.WriteFile(script, []byte("import time\nend=time.time()+4\nwhile time.time()<end: pass\n"), 0o755)
	e.startDaemon()
	p := exec.Command("python3", script)
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	e.waitFor("busy codex", "1", 5*time.Second)
	p.Wait()
	e.waitFor("codex gone", "0", 5*time.Second)
}

func TestHooksCommandRoundTrip(t *testing.T) {
	e := newEnv(t, false)
	if out, err := e.cmd("hooks", "install").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	out, _ := e.cmd("hooks", "status").CombinedOutput()
	if !strings.Contains(string(out), "on") {
		t.Fatalf("status: %s", out)
	}
	b, _ := os.ReadFile(filepath.Join(e.home, "claude", "settings.json"))
	if !strings.Contains(string(b), bin) || !strings.Contains(string(b), "claude-hook") {
		t.Fatalf("settings: %s", b)
	}
	e.cmd("hooks", "remove").Run()
	out, _ = e.cmd("hooks", "status").CombinedOutput()
	if !strings.Contains(string(out), "off") {
		t.Fatalf("status after remove: %s", out)
	}
}

func TestSingleInstance(t *testing.T) {
	e := newEnv(t, false)
	e.startDaemon()
	time.Sleep(500 * time.Millisecond)
	out, err := e.cmd("daemon").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "already running") {
		t.Fatalf("second copy started: %v %s", err, out)
	}
}

func TestStatusCommand(t *testing.T) {
	e := newEnv(t, false)
	out, _ := e.cmd("status").CombinedOutput()
	if !strings.Contains(string(out), "not running") {
		t.Fatalf("%s", out)
	}
	e.startDaemon()
	e.hook("UserPromptSubmit", "st", "")
	e.waitFor("prompt", "1", 5*time.Second)
	time.Sleep(300 * time.Millisecond)
	out, _ = e.cmd("status").CombinedOutput()
	if !strings.Contains(string(out), "Awake: Claude Code working") {
		t.Fatalf("%s", out)
	}
}

// A Claude Code permission prompt reaches the phone through the daemon.
func TestPhoneNotificationFromHook(t *testing.T) {
	e := newEnv(t, false)
	got := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.Method + " " + r.URL.Path + " | " + r.Header.Get("Title") + " | " + string(body)
	}))
	defer srv.Close()
	cfg, _ := core.LoadConfig(e.home)
	cfg.PhoneNotify = true
	cfg.NtfyServer = srv.URL
	cfg.NtfyTopic = "secondshift-testtopic"
	cfg.NotifyOnlyLidClosed = false
	core.SaveConfig(e.home, cfg)

	e.startDaemon()
	e.hook("UserPromptSubmit", "abc", "")
	e.waitFor("prompt", "1", 5*time.Second)
	e.hook("Notification", "abc", `,"notification_type":"permission_prompt"`)
	select {
	case msg := <-got:
		if !strings.HasPrefix(msg, "POST /secondshift-testtopic | Claude Code is waiting | Claude Code needs your permission") {
			t.Fatalf("unexpected notification: %q", msg)
		}
	case <-time.After(5 * time.Second):
		log, _ := os.ReadFile(filepath.Join(e.home, "activity.log"))
		t.Fatalf("no phone notification arrived\nlog:\n%s", log)
	}
	e.waitFor("waiting", "0", 5*time.Second)
}
