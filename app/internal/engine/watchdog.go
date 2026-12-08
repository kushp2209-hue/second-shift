package engine

import (
	"os"
	"os/exec"
	"strconv"
	"time"

	"secondshift/internal/core"
	"secondshift/internal/platform"
)

// The watchdog is a second, tiny process started by the app. If the app
// dies (crash, force quit) or hangs, the watchdog puts sleep back. It is the
// answer to "what if Second Shift crashes while my laptop is in a bag?".

const (
	watchdogPoll   = 5 * time.Second
	heartbeatStale = 60 * time.Second
)

// StartWatchdog launches `<exe> watchdog --pid <our pid>` detached from us.
func StartWatchdog(exe string) error {
	cmd := exec.Command(exe, "watchdog", "--pid", strconv.Itoa(os.Getpid()))
	cmd.SysProcAttr = platform.DetachedProcAttr()
	if err := cmd.Start(); err != nil {
		cmd = exec.Command(exe, "watchdog", "--pid", strconv.Itoa(os.Getpid()))
		cmd.SysProcAttr = platform.DetachedProcAttrFallback()
		if err := cmd.Start(); err != nil {
			return err
		}
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// RunWatchdog is the watchdog's main loop. It returns when the app has
// quit cleanly, or after restoring sleep for an app that did not.
func RunWatchdog(dir string, b platform.Backend, appPID int, log *Logger) {
	restore := func(reason string) {
		st, err := core.LoadState(dir)
		if err == nil && !st.Engaged {
			return // nothing to undo
		}
		if err := b.Restore(st.Previous); err != nil {
			log.Printf("watchdog: %s, and restoring sleep failed: %v", reason, err)
			return
		}
		_ = core.SaveState(dir, core.EngageState{})
		log.Printf("watchdog: %s; restored normal sleep", reason)
		b.Notify("Second Shift", "Second Shift stopped unexpectedly, so normal sleep was restored.")
	}
	for {
		time.Sleep(watchdogPoll)
		pid, at, err := core.ReadHeartbeat(dir)
		if err != nil {
			// The app removes its heartbeat on a clean quit.
			if !platform.ProcessAlive(appPID) {
				restore("the app quit without restoring sleep")
				return
			}
			continue
		}
		if pid != appPID {
			return // a newer instance runs its own watchdog
		}
		if !platform.ProcessAlive(appPID) {
			restore("the app stopped unexpectedly")
			return
		}
		if time.Since(at) > heartbeatStale {
			restore("the app stopped responding")
			// Keep watching: if it recovers it will re-engage and needs us.
			continue
		}
	}
}
