package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 6, 22, 0, 0, 0, time.UTC)

func baseInputs() Inputs {
	return Inputs{
		Now:     t0,
		Config:  DefaultConfig(),
		Power:   PowerInfo{HasBattery: true, Percent: 80, OnAC: true},
		Thermal: ThermalNominal,
	}
}

func hold(label string) []Hold { return []Hold{{ID: "x", Label: label, Expires: t0.Add(time.Hour)}} }

func TestPolicyIdleByDefault(t *testing.T) {
	var p Policy
	d := p.Decide(baseInputs())
	if d.Awake || d.Blocked != "" || d.Summary() != "Sleeping normally" {
		t.Fatalf("idle: %+v", d)
	}
}

func TestPolicyAwakeWhileHeldThenGrace(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Holds = hold("Claude Code")
	d := p.Decide(in)
	if !d.Awake || d.Summary() != "Awake: Claude Code working" {
		t.Fatalf("held: %+v %q", d, d.Summary())
	}
	// Work stops: grace keeps it awake for GraceSeconds.
	in.Holds = nil
	in.Now = t0.Add(60 * time.Second)
	d = p.Decide(in)
	if !d.Awake || !d.Grace {
		t.Fatalf("grace: %+v", d)
	}
	in.Now = t0.Add(time.Duration(in.Config.GraceSeconds)*time.Second + time.Second)
	d = p.Decide(in)
	if d.Awake {
		t.Fatalf("after grace: %+v", d)
	}
}

func TestPolicyOffIgnoresEverything(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Config.Mode = ModeOff
	in.Holds = hold("Claude Code")
	in.BusyAgents = []string{"Codex"}
	if d := p.Decide(in); d.Awake || len(d.Reasons) != 0 {
		t.Fatalf("off: %+v", d)
	}
}

func TestPolicyOffSkipsGrace(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Holds = hold("Claude Code")
	p.Decide(in)
	in.Holds = nil
	in.Config.Mode = ModeOff
	in.Now = t0.Add(5 * time.Second)
	if d := p.Decide(in); d.Awake {
		t.Fatalf("off during grace should sleep: %+v", d)
	}
}

func TestPolicyTimer(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Config.Mode = ModeTimer
	in.Config.TimerUntil = t0.Add(time.Hour)
	if d := p.Decide(in); !d.Awake || !strings.HasPrefix(d.Reasons[0], "timer until") {
		t.Fatalf("timer: %+v", d)
	}
	in.Now = t0.Add(2 * time.Hour) // expired, no agents, grace over
	if d := p.Decide(in); d.Awake {
		t.Fatalf("expired timer: %+v", d)
	}
}

func TestPolicyBatteryFloorWithHysteresis(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Holds = hold("Codex")
	in.Power = PowerInfo{HasBattery: true, Percent: 26, OnAC: false}
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("26%% on battery should stay awake: %+v", d)
	}
	in.Power.Percent = 25
	d := p.Decide(in)
	if d.Awake || !strings.Contains(d.Blocked, "battery at 25%") {
		t.Fatalf("25%%: %+v", d)
	}
	// Small rise (battery readings wobble) must not resume.
	in.Power.Percent = 28
	if d := p.Decide(in); d.Awake {
		t.Fatalf("28%% should stay blocked (hysteresis): %+v", d)
	}
	in.Power.Percent = 30
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("30%% should resume: %+v", d)
	}
	// Plugging in clears the block at once.
	in.Power.Percent = 10
	p.Decide(in)
	in.Power.OnAC = true
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("plugged in should resume: %+v", d)
	}
}

func TestPolicyUnknownBatteryPercentDoesNotBlock(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Holds = hold("Codex")
	in.Power = PowerInfo{HasBattery: true, Percent: -1, OnAC: false}
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("unknown percent: %+v", d)
	}
}

func TestPolicyNoBatteryOption(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Config.AllowOnBattery = false
	in.Holds = hold("Codex")
	in.Power = PowerInfo{HasBattery: true, Percent: 90, OnAC: false}
	d := p.Decide(in)
	if d.Awake || !strings.Contains(d.Blocked, "on battery") {
		t.Fatalf("battery not allowed: %+v", d)
	}
	// Desktops have no battery: always fine.
	in.Power = PowerInfo{HasBattery: false, Percent: -1, OnAC: true}
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("desktop: %+v", d)
	}
}

func TestPolicyHeatStopsWithCooldown(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Holds = hold("Codex")
	in.Thermal = ThermalSerious
	d := p.Decide(in)
	if d.Awake || !strings.Contains(d.Blocked, "hot") {
		t.Fatalf("hot: %+v", d)
	}
	in.Thermal = ThermalNominal
	in.Now = t0.Add(5 * time.Minute)
	if d := p.Decide(in); d.Awake {
		t.Fatalf("cooldown not over: %+v", d)
	}
	in.Now = t0.Add(11 * time.Minute)
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("after cooldown: %+v", d)
	}
	// Fair (warm) is fine.
	in.Thermal = ThermalFair
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("fair: %+v", d)
	}
	// Unknown (Windows) is fine.
	in.Thermal = ThermalUnknown
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("unknown thermal: %+v", d)
	}
	// Switched off: heat is ignored.
	var p2 Policy
	in.Config.StopWhenHot = false
	in.Thermal = ThermalCritical
	if d := p2.Decide(in); !d.Awake {
		t.Fatalf("stopWhenHot=false: %+v", d)
	}
}

func TestPolicySessionLimit(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Config.MaxSessionHours = 2
	in.Holds = []Hold{{ID: "x", Label: "Codex", Expires: t0.Add(24 * time.Hour)}}
	if d := p.Decide(in); !d.Awake {
		t.Fatal("start")
	}
	in.Now = t0.Add(119 * time.Minute)
	if d := p.Decide(in); !d.Awake {
		t.Fatal("before limit")
	}
	in.Now = t0.Add(2 * time.Hour)
	d := p.Decide(in)
	if d.Awake || !d.LimitReached || !strings.Contains(d.Blocked, "2-hour limit") {
		t.Fatalf("limit: %+v", d)
	}
	// Still blocked while the agent keeps working.
	in.Now = t0.Add(3 * time.Hour)
	if d := p.Decide(in); d.Awake || !d.LimitReached {
		t.Fatalf("still limited: %+v", d)
	}
	// The user can start a new session.
	p.ResetSession()
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("after reset: %+v", d)
	}
}

func TestPolicySessionLimitClearsWhenWorkStops(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Config.MaxSessionHours = 1
	in.Config.GraceSeconds = 0
	in.Holds = []Hold{{ID: "x", Label: "Codex", Expires: t0.Add(24 * time.Hour)}}
	p.Decide(in)
	in.Now = t0.Add(time.Hour)
	if d := p.Decide(in); !d.LimitReached {
		t.Fatal("expected limit")
	}
	in.Holds = nil
	in.Now = t0.Add(61 * time.Minute)
	if d := p.Decide(in); d.Awake || d.LimitReached || d.Blocked != "" {
		t.Fatalf("idle: %+v", d)
	}
	in.Holds = []Hold{{ID: "y", Label: "Codex", Expires: t0.Add(24 * time.Hour)}}
	in.Now = t0.Add(62 * time.Minute)
	if d := p.Decide(in); !d.Awake {
		t.Fatalf("new work should start a new session: %+v", d)
	}
}

func TestPolicyReasonsDedupedAndSorted(t *testing.T) {
	var p Policy
	in := baseInputs()
	in.Holds = []Hold{{Label: "Claude Code"}, {Label: "Claude Code"}}
	in.BusyAgents = []string{"Codex", "Claude Code"}
	d := p.Decide(in)
	if got := strings.Join(d.Reasons, "|"); got != "Claude Code working|Codex working" {
		t.Fatalf("reasons %q", got)
	}
}

func TestHoldsLifecycle(t *testing.T) {
	h := NewHolds(t.TempDir())
	if err := h.Put("claude-abc", "Claude Code", time.Minute, t0); err != nil {
		t.Fatal(err)
	}
	if got := h.Active(t0.Add(30 * time.Second)); len(got) != 1 || got[0].Label != "Claude Code" {
		t.Fatalf("active %+v", got)
	}
	// Renewing extends it.
	_ = h.Put("claude-abc", "Claude Code", time.Minute, t0.Add(50*time.Second))
	if got := h.Active(t0.Add(100 * time.Second)); len(got) != 1 {
		t.Fatal("renewed hold expired")
	}
	// Expiry removes the file.
	if got := h.Active(t0.Add(time.Hour)); len(got) != 0 {
		t.Fatal("expired hold still active")
	}
	entries, _ := os.ReadDir(h.Dir)
	if len(entries) != 0 {
		t.Fatalf("expired file not cleaned: %v", entries)
	}
	_ = h.Put("a", "A", time.Hour, t0)
	if err := h.Release("a"); err != nil || len(h.Active(t0)) != 0 {
		t.Fatal("release")
	}
	if err := h.Release("missing"); err != nil {
		t.Fatal("release of missing hold should be fine")
	}
	// Junk files are ignored and removed.
	os.WriteFile(filepath.Join(h.Dir, "junk.json"), []byte("{"), 0o644)
	if len(h.Active(t0)) != 0 {
		t.Fatal("junk counted")
	}
}

func TestSafeID(t *testing.T) {
	for in, want := range map[string]string{
		"claude-0a1b":      "claude-0a1b",
		"../../etc/passwd": "_.._etc_passwd",
		"":                 "hold",
		"a b/c":            "a_b_c",
	} {
		if got := SafeID(in); got != want {
			t.Errorf("SafeID(%q) = %q, want %q", in, got, want)
		}
	}
	if strings.Contains(SafeID("../x"), "/") {
		t.Fatal("slash survived")
	}
}

func TestHookActions(t *testing.T) {
	cases := map[string]HookAction{
		`{"hook_event_name":"UserPromptSubmit","session_id":"s"}`:                                     HookHold,
		`{"hook_event_name":"PreToolUse","session_id":"s"}`:                                           HookHold,
		`{"hook_event_name":"PostToolUse","session_id":"s"}`:                                          HookHold,
		`{"hook_event_name":"SubagentStart","session_id":"s"}`:                                        HookHold,
		`{"hook_event_name":"Stop","session_id":"s"}`:                                                 HookRelease,
		`{"hook_event_name":"StopFailure","session_id":"s"}`:                                          HookRelease,
		`{"hook_event_name":"SessionEnd","session_id":"s"}`:                                           HookRelease,
		`{"hook_event_name":"Notification","notification_type":"permission_prompt","session_id":"s"}`: HookRelease,
		`{"hook_event_name":"Notification","notification_type":"idle_prompt","session_id":"s"}`:       HookRelease,
		`{"hook_event_name":"Notification","notification_type":"auth_success","session_id":"s"}`:      HookIgnore,
		`{"hook_event_name":"SubagentStop","session_id":"s"}`:                                         HookIgnore,
		`not json`: HookIgnore,
	}
	for raw, want := range cases {
		h := NewHolds(t.TempDir())
		got, err := HandleHook([]byte(raw), h, 20*time.Minute, 0, t0)
		if err != nil || got != want {
			t.Errorf("%s: got %v (%v), want %v", raw, got, err, want)
		}
	}
}

func TestHookHoldAndReleaseSameSession(t *testing.T) {
	h := NewHolds(t.TempDir())
	HandleHook([]byte(`{"hook_event_name":"UserPromptSubmit","session_id":"abc"}`), h, 20*time.Minute, 0, t0)
	HandleHook([]byte(`{"hook_event_name":"UserPromptSubmit","session_id":"def"}`), h, 20*time.Minute, 0, t0)
	if n := len(h.Active(t0)); n != 2 {
		t.Fatalf("two sessions -> %d holds", n)
	}
	HandleHook([]byte(`{"hook_event_name":"Stop","session_id":"abc"}`), h, 20*time.Minute, 0, t0)
	act := h.Active(t0)
	if len(act) != 1 || act[0].ID != "claude-def" {
		t.Fatalf("after stop: %+v", act)
	}
}

func TestInstallAndRemoveClaudeHooksPreservesOtherSettings(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	orig := `{
  "model": "opus",
  "permissions": {"allow": ["Bash(ls)"]},
  "hooks": {
    "Stop": [{"hooks": [{"type": "command", "command": "afplay /System/Library/Sounds/Glass.aiff"}]}],
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "my-guard.sh"}]}]
  }
}`
	os.WriteFile(p, []byte(orig), 0o600)
	exe := "/Applications/Second Shift.app/Contents/MacOS/secondshift"
	if err := InstallClaudeHooks(p, exe); err != nil {
		t.Fatal(err)
	}
	// Installing twice must not duplicate.
	if err := InstallClaudeHooks(p, exe); err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	b, _ := os.ReadFile(p)
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	if s["model"] != "opus" || s["permissions"] == nil {
		t.Fatal("other settings lost")
	}
	hooks := s["hooks"].(map[string]any)
	for _, ev := range []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "SubagentStart", "Stop", "StopFailure", "SessionEnd", "Notification"} {
		if n := countOurs(hooks[ev].([]any)); n != 1 {
			t.Errorf("%s: %d of our hooks", ev, n)
		}
	}
	if !strings.Contains(string(b), "afplay") || !strings.Contains(string(b), "my-guard.sh") {
		t.Fatal("someone else's hooks were removed")
	}
	if inst, cur := ClaudeHooksInstalled(p, exe); !inst || !cur {
		t.Fatal("not reported installed")
	}
	if inst, cur := ClaudeHooksInstalled(p, "/elsewhere/secondshift"); !inst || cur {
		t.Fatal("should be installed but not current for another path")
	}
	// Exec form, so paths with spaces are fine.
	if !strings.Contains(string(b), `"args": [`) {
		t.Fatal("expected exec form")
	}
	if _, err := os.Stat(p + ".before-second-shift"); err != nil {
		t.Fatal("no backup made")
	}

	if err := RemoveClaudeHooks(p); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	json.Unmarshal(b, &s)
	hooks = s["hooks"].(map[string]any)
	if _, ok := hooks["UserPromptSubmit"]; ok {
		t.Fatal("empty event left behind")
	}
	if !strings.Contains(string(b), "afplay") || !strings.Contains(string(b), "my-guard.sh") {
		t.Fatal("remove deleted someone else's hooks")
	}
	if strings.Contains(string(b), "claude-hook") {
		t.Fatal("our hook survived removal")
	}
}

func TestInstallClaudeHooksNewFileAndBadFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "settings.json")
	if err := InstallClaudeHooks(p, "/x/secondshift"); err != nil {
		t.Fatal(err)
	}
	if inst, _ := ClaudeHooksInstalled(p, "/x/secondshift"); !inst {
		t.Fatal("not installed in new file")
	}
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte("{ this is not json"), 0o600)
	if err := InstallClaudeHooks(bad, "/x"); err == nil {
		t.Fatal("bad JSON should be refused")
	}
	if b, _ := os.ReadFile(bad); string(b) != "{ this is not json" {
		t.Fatal("bad file was modified")
	}
}

func TestMatchLabel(t *testing.T) {
	w := DefaultWatches()
	cases := map[string]string{
		"claude":                                     "Claude Code",
		"/Users/k/.local/bin/claude --resume":        "Claude Code",
		"node /usr/local/bin/codex exec fix tests":   "Codex",
		"node --max-old-space-size=4096 /opt/gemini": "Gemini CLI",
		"/usr/bin/python3 /Users/k/.venv/bin/aider":  "Aider",
		"codex.exe": "Codex",
		"C:\\Users\\k\\AppData\\cursor-agent.exe":        "Cursor Agent",
		"/Applications/Claude.app/Contents/MacOS/Claude": "", // desktop app, capital C
		"node /usr/lib/server.js":                        "",
		"vim claude":                                     "", // only interpreters look at args
		"":                                               "",
	}
	for cmd, want := range cases {
		if got := MatchLabel(strings.Fields(cmd), w); got != want {
			t.Errorf("%q: got %q want %q", cmd, got, want)
		}
	}
}

func TestCPUTracker(t *testing.T) {
	var tr CPUTracker
	w := DefaultWatches()
	procs := func(cpu time.Duration) []Proc {
		return []Proc{
			{PID: 10, CPU: cpu, Argv: []string{"codex"}},
			{PID: 11, CPU: 100 * time.Second, Argv: []string{"bash"}},
		}
	}
	if got := tr.Busy(procs(10*time.Second), w, 3, t0); len(got) != 0 {
		t.Fatal("first call must only set a baseline")
	}
	// 0.1s CPU in 5s = 2%: below 3%.
	if got := tr.Busy(procs(10*time.Second+100*time.Millisecond), w, 3, t0.Add(5*time.Second)); len(got) != 0 {
		t.Fatalf("2%% counted as busy: %v", got)
	}
	// 1s in 5s = 20%: busy.
	if got := tr.Busy(procs(11*time.Second+100*time.Millisecond), w, 3, t0.Add(10*time.Second)); len(got) != 1 || got[0] != "Codex" {
		t.Fatalf("20%%: %v", got)
	}
	// A process that disappears and a new pid: no false positive.
	if got := tr.Busy([]Proc{{PID: 12, CPU: time.Hour, Argv: []string{"codex"}}}, w, 3, t0.Add(15*time.Second)); len(got) != 0 {
		t.Fatalf("new pid counted: %v", got)
	}
}

func TestConfigSanitizeAndLoad(t *testing.T) {
	dir := t.TempDir()
	cfg, err := LoadConfig(dir)
	if err != nil || cfg.BatteryFloor != 25 || cfg.Mode != ModeAuto {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"mode":"banana","batteryFloorPercent":0,"maxSessionHours":100,"hookHoldMinutes":0}`), 0o644)
	cfg, err = LoadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != ModeAuto || cfg.BatteryFloor != 5 || cfg.MaxSessionHours != 8 || cfg.HoldMinutes != 1 {
		t.Fatalf("not sanitized: %+v", cfg)
	}
	// Missing fields keep defaults.
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"batteryFloorPercent":40}`), 0o644)
	cfg, _ = LoadConfig(dir)
	if cfg.BatteryFloor != 40 || !cfg.StopWhenHot || len(cfg.Watches) == 0 {
		t.Fatalf("partial file: %+v", cfg)
	}
	// Broken file: defaults and an error.
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{`), 0o644)
	cfg, err = LoadConfig(dir)
	if err == nil || cfg.BatteryFloor != 25 {
		t.Fatal("broken file should give defaults and an error")
	}
}

func TestStateAndHeartbeat(t *testing.T) {
	dir := t.TempDir()
	st, err := LoadState(dir)
	if err != nil || st.Engaged {
		t.Fatal("empty state")
	}
	SaveState(dir, EngageState{Engaged: true, Previous: map[string]string{"sleepDisabled": "0"}})
	st, _ = LoadState(dir)
	if !st.Engaged || st.Previous["sleepDisabled"] != "0" {
		t.Fatalf("%+v", st)
	}
	WriteHeartbeat(dir, 1234, t0)
	pid, at, err := ReadHeartbeat(dir)
	if err != nil || pid != 1234 || !at.Equal(t0) {
		t.Fatalf("heartbeat %d %v %v", pid, at, err)
	}
}

func TestWaitingCanKeepAwake(t *testing.T) {
	h := NewHolds(t.TempDir())
	t0 := time.Now()
	HandleHook([]byte(`{"hook_event_name":"UserPromptSubmit","session_id":"abc"}`), h, 20*time.Minute, 45*time.Minute, t0)
	a, _ := HandleHook([]byte(`{"hook_event_name":"Notification","session_id":"abc","notification_type":"permission_prompt"}`), h, 20*time.Minute, 45*time.Minute, t0)
	if a != HookHold {
		t.Fatalf("action %v", a)
	}
	if got := h.Active(t0.Add(40 * time.Minute)); len(got) != 1 {
		t.Fatalf("hold should last 45 min: %+v", got)
	}
	if got := h.Active(t0.Add(50 * time.Minute)); len(got) != 0 {
		t.Fatalf("hold should expire: %+v", got)
	}
	ev, _ := WaitingEvent("permission_prompt", 45*time.Minute, t0)
	if !strings.Contains(ev.Body, "45 more minutes") {
		t.Fatal(ev.Body)
	}
}

func TestMatchMacFrameworkPython(t *testing.T) {
	w := []Watch{{Label: "Codex", Names: []string{"codex"}}}
	argv := []string{"/Library/Frameworks/Python.framework/Versions/3.12/Resources/Python.app/Contents/MacOS/Python", "/tmp/x/codex"}
	if got := MatchLabel(argv, w); got != "Codex" {
		t.Fatalf("got %q", got)
	}
}
