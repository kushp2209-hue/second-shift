// Command secondshift is Second Shift: it keeps a laptop awake with the lid
// closed while AI agents are working, and lets it sleep again when they stop.
//
// With no arguments it runs the menu bar / tray app. The subcommands are for
// hooks, scripts and troubleshooting; see `secondshift help`.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"secondshift/internal/brand"
	"secondshift/internal/core"
	"secondshift/internal/engine"
	"secondshift/internal/platform"
	"secondshift/internal/ui"
)

const usage = `Second Shift keeps your laptop awake with the lid closed while AI agents
are working, and lets it sleep again when they stop.

Usage:
  secondshift                    start the menu bar app (the normal way to use it)
  secondshift status             show what Second Shift is doing and why
  secondshift run -- CMD [ARGS]  keep awake while CMD runs, e.g. secondshift run -- codex
  secondshift hold [--minutes N] [--label NAME] [--id ID]
                                 keep awake for N minutes (default 20) unless released
  secondshift release [--id ID]  end a hold early
  secondshift hooks install|remove|status
                                 add or remove the Claude Code integration
  secondshift setup              one-time setup (macOS: asks for your admin password)
  secondshift restore            put normal sleep back right now
  secondshift uninstall          remove hooks, setup and start-at-login, restore sleep
  secondshift daemon             run without a menu bar icon (Ctrl-C to stop)
  secondshift version

The app must be running for holds to have any effect.
`

func main() {
	args := os.Args[1:]
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}
	// macOS passes -psn_... when an app is opened from Finder on old systems.
	if strings.HasPrefix(cmd, "-psn_") {
		cmd = ""
	}
	var err error
	switch cmd {
	case "":
		err = runApp(true)
	case "daemon":
		err = runApp(false)
	case "status":
		err = cmdStatus()
	case "run":
		os.Exit(cmdRun(args))
	case "hold":
		err = cmdHold(args)
	case "release":
		err = cmdRelease(args)
	case "claude-hook":
		cmdClaudeHook()
		return
	case "hooks":
		err = cmdHooks(args)
	case "setup":
		err = platform.Get().Setup()
		if err == nil {
			fmt.Println("Setup finished.")
		}
	case "restore":
		err = cmdRestore()
	case "uninstall":
		err = cmdUninstall()
	case "watchdog":
		err = cmdWatchdog(args)
	case "version", "--version", "-v":
		fmt.Println(brand.Name, brand.Version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "secondshift:", err)
		os.Exit(1)
	}
}

func dataDir() string {
	d, err := core.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "secondshift: can't find a folder for settings:", err)
		os.Exit(1)
	}
	return d
}

func selfExe() string {
	exe, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exe
}

// hookExe is the program Claude Code hooks should run. On Windows the menu
// app is a windowless build, so hooks use the console build next to it.
func hookExe() string {
	exe := selfExe()
	if runtime.GOOS == "windows" {
		cli := filepath.Join(filepath.Dir(exe), "secondshift.exe")
		if _, err := os.Stat(cli); err == nil {
			return cli
		}
	}
	return exe
}

// ---- app / daemon ----

func pidFile(dir string) string { return filepath.Join(dir, "app.pid") }

// claimSingleInstance returns an error if another copy is already running.
func claimSingleInstance(dir string) error {
	if b, err := os.ReadFile(pidFile(dir)); err == nil {
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil &&
			pid != os.Getpid() && platform.ProcessAlive(pid) {
			// Make sure it really is us and not a reused pid: the heartbeat
			// must be recent and from that pid.
			if hp, at, err := core.ReadHeartbeat(dir); err == nil && hp == pid && time.Since(at) < time.Minute {
				return fmt.Errorf("Second Shift is already running (pid %d)", pid)
			}
		}
	}
	return core.WriteFileAtomic(pidFile(dir), []byte(strconv.Itoa(os.Getpid())), 0o644)
}

func runApp(withMenu bool) error {
	dir := dataDir()
	b := platform.Get()
	if err := claimSingleInstance(dir); err != nil {
		if withMenu {
			where := "menu bar"
			if runtime.GOOS == "windows" {
				where = "notification area (next to the clock)"
			}
			b.Alert(brand.Name, "Second Shift is already running. Look for the moon icon in the "+where+".")
		}
		return err
	}
	e := engine.New(dir, b)
	e.Log.Printf("%s %s started (%s)", brand.Name, brand.Version, b.Name())
	e.RecoverStale()

	if err := engine.StartWatchdog(selfExe()); err != nil {
		e.Log.Printf("could not start the watchdog: %v", err)
	}
	firstRunDefaults(dir, b, e)

	stop := make(chan struct{})
	var once sync.Once
	shutdown := func() {
		once.Do(func() {
			close(stop)
			e.Shutdown()
			os.Remove(pidFile(dir))
		})
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)

	go e.Run(stop)

	if !withMenu || !ui.Available {
		if withMenu {
			e.Log.Printf("this build has no menu; running without one")
		}
		fmt.Println("Second Shift is running. Press Ctrl-C to stop (normal sleep is restored).")
		<-sigs
		shutdown()
		return nil
	}

	go func() {
		<-sigs
		shutdown()
		os.Exit(0)
	}()

	settingsPath := filepath.Join(dir, "settings.json")
	claudePath, _ := core.ClaudeSettingsPath()
	ui.Run(e, ui.Actions{
		LocationProblem: locationProblem(selfExe()),
		Setup:           b.Setup,
		HooksInstalled: func() bool {
			ok, _ := core.ClaudeHooksInstalled(claudePath, hookExe())
			return ok
		},
		SetHooks: func(on bool) error {
			if on {
				if p := locationProblem(selfExe()); p != "" {
					return errors.New(p)
				}
				return core.InstallClaudeHooks(claudePath, hookExe())
			}
			return core.RemoveClaudeHooks(claudePath)
		},
		LoginEnabled: b.LoginItemEnabled,
		SetLogin: func(on bool) error {
			if p := locationProblem(selfExe()); on && p != "" {
				return errors.New(p)
			}
			return b.SetLoginItem(on, selfExe())
		},
		Uninstall: func() error {
			e.SetMode(core.ModeOff)
			return cmdUninstall()
		},
		Open: func(t string) {
			if err := b.Open(t); err != nil {
				e.Log.Printf("could not open %s: %v", t, err)
			}
		},
		PhoneEnabled: func() bool { return e.Config().PhoneNotify },
		SetPhone:     e.SetPhoneNotify,
		PhonePage:    e.PhoneSetupPage,
		SettingsPath: settingsPath,
		LogPath:      e.Log.Path(),
		// The tray library also calls this when Windows signs out or shuts
		// down. Exit for real afterwards: a cancelled shutdown would
		// otherwise leave an icon whose engine has stopped.
		OnQuit: func() {
			shutdown()
			os.Exit(0)
		},
	})
	shutdown()
	return nil
}

// locationProblem explains why the app shouldn't install hooks or a login
// item from where it is now running (a disk image or macOS's temporary
// "translocated" copy of an app opened from Downloads). Those paths vanish.
func locationProblem(exe string) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	if strings.Contains(exe, "/AppTranslocation/") || strings.HasPrefix(exe, "/Volumes/") {
		return "Move Second Shift to your Applications folder and open it from there first"
	}
	return ""
}

// firstRunDefaults turns on start-at-login the first time the app runs, so
// that a leftover sleep setting is always cleaned up after a restart, and
// keeps the Claude Code hooks pointing at this copy of the app if they are
// installed. Both can be switched off from the menu.
func firstRunDefaults(dir string, b platform.Backend, e *engine.Engine) {
	if p := locationProblem(selfExe()); p != "" {
		e.Log.Printf("%s (running from %s)", p, selfExe())
		b.Notify(brand.Name, p+".")
		return
	}
	marker := filepath.Join(dir, ".first-run-done")
	if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
		if err := b.SetLoginItem(true, selfExe()); err != nil {
			e.Log.Printf("could not turn on start at login: %v", err)
		} else {
			e.Log.Printf("start at login turned on (first run)")
		}
		_ = os.WriteFile(marker, []byte(time.Now().Format(time.RFC3339)), 0o644)
		// Someone who dragged the app in from the disk image should end up
		// where the one-line installer leaves them: Claude Code connected
		// and the one-time setup offered straight away.
		if p, err := core.ClaudeSettingsPath(); err == nil {
			if _, err := os.Stat(filepath.Dir(p)); err == nil {
				if installed, _ := core.ClaudeHooksInstalled(p, hookExe()); !installed {
					if err := core.InstallClaudeHooks(p, hookExe()); err == nil {
						e.Log.Printf("connected to Claude Code (first run)")
						b.Notify(brand.Name, "Connected to Claude Code. Your laptop will stay awake while it works, even with the lid closed.")
					}
				}
			}
		}
		if b.SetupNeeded() {
			go func() {
				time.Sleep(2 * time.Second)
				if err := b.Setup(); err != nil {
					e.Log.Printf("first-run setup skipped: %v (use Finish setup in the menu)", err)
				} else {
					e.Log.Printf("setup finished (first run)")
				}
			}()
		}
	} else if b.LoginItemEnabled() {
		// The app may have moved (for example into /Applications).
		_ = b.SetLoginItem(true, selfExe())
	}
	if p, err := core.ClaudeSettingsPath(); err == nil {
		if installed, current := core.ClaudeHooksInstalled(p, hookExe()); installed && !current {
			if err := core.InstallClaudeHooks(p, hookExe()); err == nil {
				e.Log.Printf("updated Claude Code hooks to point at %s", hookExe())
			}
		}
	}
}

// appRunning reports whether the app's heartbeat is fresh.
func appRunning(dir string) bool {
	pid, at, err := core.ReadHeartbeat(dir)
	return err == nil && time.Since(at) < 30*time.Second && platform.ProcessAlive(pid)
}

// ---- status ----

func cmdStatus() error {
	dir := dataDir()
	if !appRunning(dir) {
		fmt.Println("Second Shift is not running. Start the app to keep your computer awake while agents work.")
		if st, _ := core.LoadState(dir); st.Engaged {
			fmt.Println("Warning: a previous run left lid-closed sleep switched off. Run `secondshift restore`.")
		}
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "status.json"))
	if err != nil {
		return err
	}
	var st engine.Status
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	fmt.Println(st.Summary)
	fmt.Printf("Mode: %s\n", st.Mode)
	if st.Power.HasBattery {
		src := "on battery"
		if st.Power.OnAC {
			src = "plugged in"
		}
		fmt.Printf("Battery: %d%%, %s\n", st.Power.Percent, src)
	}
	if st.Thermal != "unknown" {
		fmt.Printf("Temperature: %s\n", st.Thermal)
	}
	if st.LidKnown {
		fmt.Printf("Lid closed: %v\n", st.LidClosed)
	}
	for _, h := range st.Holds {
		fmt.Printf("Hold: %s (%s), ends %s unless renewed\n", h.Label, h.ID, h.Expires.Local().Format("15:04:05"))
	}
	for _, a := range st.BusyAgents {
		fmt.Printf("Busy program: %s\n", a)
	}
	if st.SetupNeeded {
		fmt.Println("Setup is not finished: run `secondshift setup`.")
	}
	return nil
}

// ---- holds ----

func cmdHold(args []string) error {
	fs := flag.NewFlagSet("hold", flag.ContinueOnError)
	cfg, _ := core.LoadConfig(dataDir())
	minutes := fs.Int("minutes", cfg.HoldMinutes, "how long to stay awake")
	label := fs.String("label", "Manual hold", "name shown in the menu")
	id := fs.String("id", "manual", "hold id, to renew or release it later")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *minutes < 1 || *minutes > 24*60 {
		return errors.New("--minutes must be between 1 and 1440")
	}
	dir := dataDir()
	if err := core.NewHolds(dir).Put(*id, *label, time.Duration(*minutes)*time.Minute, time.Now()); err != nil {
		return err
	}
	if !appRunning(dir) {
		fmt.Fprintln(os.Stderr, "Note: Second Shift is not running, so this hold does nothing until it starts.")
	}
	return nil
}

func cmdRelease(args []string) error {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	id := fs.String("id", "manual", "hold id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return core.NewHolds(dataDir()).Release(*id)
}

// cmdRun keeps a hold while a command runs and returns its exit code.
func cmdRun(args []string) int {
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: secondshift run -- COMMAND [ARGS...]")
		return 2
	}
	dir := dataDir()
	holds := core.NewHolds(dir)
	id := fmt.Sprintf("run-%d", os.Getpid())
	label := filepath.Base(args[0])
	label = strings.TrimSuffix(label, ".exe")
	const ttl = 2 * time.Minute // if this wrapper is killed, the hold lapses quickly
	if err := holds.Put(id, label, ttl, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "secondshift: could not create a hold:", err)
	}
	if !appRunning(dir) {
		fmt.Fprintln(os.Stderr, "secondshift: note: the Second Shift app is not running, so the computer may still sleep.")
	}
	defer holds.Release(id)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_ = holds.Put(id, label, ttl, time.Now())
			}
		}
	}()

	c := exec.Command(args[0], args[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	// Ctrl-C reaches the child directly (same process group); we catch it
	// only so we outlive the child and release the hold afterwards. (Notify,
	// not Ignore: an ignored signal would be inherited by the child.)
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	if err := c.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			if code := ee.ExitCode(); code >= 0 {
				return code
			}
			return 1
		}
		fmt.Fprintln(os.Stderr, "secondshift:", err)
		return 127
	}
	return 0
}

// cmdClaudeHook is run by Claude Code for each hook event. It must be quick,
// silent on stdout, and never fail in a way that bothers Claude.
func cmdClaudeHook() {
	raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	dir, err := core.DataDir()
	if err != nil {
		return
	}
	cfg, _ := core.LoadConfig(dir)
	now := time.Now()
	wait := time.Duration(cfg.WaitMinutes) * time.Minute
	_, _ = core.HandleHook(raw, core.NewHolds(dir), time.Duration(cfg.HoldMinutes)*time.Minute, wait, now)
	if cfg.PhoneNotify {
		var in core.HookInput
		// idle_prompt follows every finished turn; the "finished" message
		// already covers that, so only real questions go to the phone.
		if json.Unmarshal(raw, &in) == nil && in.HookEventName == "Notification" && in.NotificationType != "idle_prompt" {
			if ev, ok := core.WaitingEvent(in.NotificationType, wait, now); ok {
				_ = core.NewEvents(dir).Add(ev)
			}
		}
	}
}

func cmdHooks(args []string) error {
	p, err := core.ClaudeSettingsPath()
	if err != nil {
		return err
	}
	sub := "status"
	if len(args) > 0 {
		sub = args[0]
	}
	switch sub {
	case "install":
		if err := core.InstallClaudeHooks(p, hookExe()); err != nil {
			return err
		}
		fmt.Println("Claude Code integration added to", p)
		fmt.Println("Already-open Claude Code sessions pick it up after a restart.")
	case "remove":
		if err := core.RemoveClaudeHooks(p); err != nil {
			return err
		}
		fmt.Println("Claude Code integration removed from", p)
	case "status":
		installed, current := core.ClaudeHooksInstalled(p, hookExe())
		switch {
		case installed && current:
			fmt.Println("Claude Code integration: on")
		case installed:
			fmt.Println("Claude Code integration: on, but pointing at another copy of Second Shift. Run `secondshift hooks install` to fix.")
		default:
			fmt.Println("Claude Code integration: off. Run `secondshift hooks install` to add it.")
		}
	default:
		return fmt.Errorf("unknown hooks command %q (use install, remove or status)", sub)
	}
	return nil
}

func cmdRestore() error {
	dir := dataDir()
	b := platform.Get()
	st, err := core.LoadState(dir)
	if err == nil && !st.Engaged {
		core.NewHolds(dir).Clear()
		fmt.Println("Nothing to restore: Second Shift has not changed any sleep setting.")
		if runtime.GOOS == "darwin" {
			fmt.Println("If your Mac still won't sleep with the lid closed, check `pmset -g` for SleepDisabled 1;")
			fmt.Println("`sudo pmset -a disablesleep 0` switches it back.")
		}
		return nil
	}
	if err := b.Restore(st.Previous); err != nil {
		return err
	}
	_ = core.SaveState(dir, core.EngageState{})
	core.NewHolds(dir).Clear()
	fmt.Println("Normal sleep restored.")
	if appRunning(dir) {
		fmt.Println("The app is still running and will keep the computer awake again if agents are working. Choose Off in its menu to stop that.")
	}
	return nil
}

func cmdUninstall() error {
	dir := dataDir()
	b := platform.Get()
	_ = cmdRestore()
	if p, err := core.ClaudeSettingsPath(); err == nil {
		if err := core.RemoveClaudeHooks(p); err != nil {
			fmt.Fprintln(os.Stderr, "Could not remove Claude Code hooks:", err)
		}
	}
	if err := b.SetLoginItem(false, ""); err != nil {
		fmt.Fprintln(os.Stderr, "Could not turn off start at login:", err)
	}
	if err := b.Uninstall(); err != nil {
		return err
	}
	fmt.Println("Second Shift's hooks, setup and login item are removed. You can now delete the app.")
	fmt.Println("Settings and the activity log are in:", dir)
	return nil
}

func cmdWatchdog(args []string) error {
	fs := flag.NewFlagSet("watchdog", flag.ContinueOnError)
	pid := fs.Int("pid", 0, "app pid")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *pid <= 0 {
		return errors.New("watchdog needs --pid")
	}
	signal.Ignore(os.Interrupt) // survive Ctrl-C aimed at the app's terminal
	dir := dataDir()
	engine.RunWatchdog(dir, platform.Get(), *pid, engine.NewLogger(dir))
	return nil
}
