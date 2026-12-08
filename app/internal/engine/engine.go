// Package engine runs Second Shift's main loop: every few seconds it gathers
// holds, busy agents, battery and heat, asks the policy what to do, and
// switches the OS sleep setting on or off. It also owns the safety nets:
// restore on start, restore on quit, and the watchdog process.
package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"secondshift/internal/core"
	"secondshift/internal/platform"
)

// TickInterval is how often the engine re-checks everything.
// SECONDSHIFT_TICK_MS overrides it (tests only).
var TickInterval = tickInterval()

func tickInterval() time.Duration {
	if ms, err := strconv.Atoi(os.Getenv("SECONDSHIFT_TICK_MS")); err == nil && ms >= 100 {
		return time.Duration(ms) * time.Millisecond
	}
	return 5 * time.Second
}

// Status is a snapshot for the menu and for `secondshift status`.
type Status struct {
	At           time.Time      `json:"at"`
	Summary      string         `json:"summary"`
	Awake        bool           `json:"awake"`
	Engaged      bool           `json:"engaged"` // the OS setting is currently changed
	Reasons      []string       `json:"reasons,omitempty"`
	Blocked      string         `json:"blocked,omitempty"`
	Error        string         `json:"error,omitempty"`
	SetupNeeded  bool           `json:"setupNeeded"`
	SessionLimit bool           `json:"sessionLimitReached"`
	Mode         core.Mode      `json:"mode"`
	TimerUntil   time.Time      `json:"timerUntil,omitempty"`
	Power        core.PowerInfo `json:"power"`
	Thermal      string         `json:"thermal"`
	LidClosed    bool           `json:"lidClosed"`
	LidKnown     bool           `json:"lidKnown"`
	Holds        []core.Hold    `json:"holds,omitempty"`
	BusyAgents   []string       `json:"busyAgents,omitempty"`
	EngagedSince time.Time      `json:"engagedSince,omitempty"`
}

// Engine is safe for use from several goroutines.
type Engine struct {
	Dir     string
	Backend platform.Backend
	Log     *Logger
	Send    Sender // phone notifications; NtfySend by default

	mu        sync.Mutex
	cfg       core.Config
	cfgMod    time.Time
	holds     core.Holds
	events    core.Events
	policy    core.Policy
	cpu       core.CPUTracker
	engaged   bool
	lidClosed bool
	lastPower core.PowerInfo
	engagedAt time.Time
	lastAsked time.Time // last "Claude is waiting" phone message
	sending   sync.WaitGroup
	lastErr   string
	lastSum   string
	status    Status
	onChange  func(Status)
}

// New creates an engine and loads settings.
func New(dir string, b platform.Backend) *Engine {
	e := &Engine{Dir: dir, Backend: b, Log: NewLogger(dir), holds: core.NewHolds(dir), events: core.NewEvents(dir), Send: NtfySend}
	e.reloadConfig(true)
	return e
}

// OnChange registers a callback run after every tick (from the tick goroutine).
func (e *Engine) OnChange(fn func(Status)) {
	e.mu.Lock()
	e.onChange = fn
	e.mu.Unlock()
}

func (e *Engine) reloadConfig(force bool) {
	p := filepath.Join(e.Dir, "settings.json")
	fi, err := os.Stat(p)
	if err == nil && !force && fi.ModTime().Equal(e.cfgMod) {
		return
	}
	cfg, err := core.LoadConfig(e.Dir)
	if err != nil {
		e.Log.Printf("settings.json could not be read (%v); using defaults", err)
	}
	e.cfg = cfg
	if fi != nil {
		e.cfgMod = fi.ModTime()
	} else {
		// First run: write the defaults so people can see and edit them.
		if err := core.SaveConfig(e.Dir, cfg); err == nil {
			if fi, err := os.Stat(p); err == nil {
				e.cfgMod = fi.ModTime()
			}
		}
	}
}

func (e *Engine) saveConfigLocked() {
	if err := core.SaveConfig(e.Dir, e.cfg); err != nil {
		e.Log.Printf("could not save settings: %v", err)
		return
	}
	if fi, err := os.Stat(filepath.Join(e.Dir, "settings.json")); err == nil {
		e.cfgMod = fi.ModTime()
	}
}

// Config returns a copy of the current settings.
func (e *Engine) Config() core.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// DefaultWaitMinutes is what the menu's "stay awake while Claude waits"
// switch uses.
const DefaultWaitMinutes = 45

// SetWaitMinutes sets how long to stay awake when Claude Code waits for an
// answer (0: sleep while it waits).
func (e *Engine) SetWaitMinutes(m int) {
	e.mu.Lock()
	e.cfg.WaitMinutes = m
	e.cfg.Sanitize()
	e.saveConfigLocked()
	e.mu.Unlock()
	e.Log.Printf("stay awake while Claude Code waits: %d min", m)
}

// SetMode switches between automatic and off.
func (e *Engine) SetMode(m core.Mode) {
	e.mu.Lock()
	e.cfg.Mode = m
	e.cfg.TimerUntil = time.Time{}
	e.saveConfigLocked()
	e.mu.Unlock()
	e.Log.Printf("mode set to %s", m)
	e.Tick()
}

// StartTimer keeps the computer awake for d, regardless of agents (safety
// limits still apply).
func (e *Engine) StartTimer(d time.Duration) {
	e.mu.Lock()
	e.cfg.Mode = core.ModeTimer
	e.cfg.TimerUntil = time.Now().Add(d).Truncate(time.Second)
	e.saveConfigLocked()
	e.policy.ResetSession()
	e.mu.Unlock()
	e.Log.Printf("timer started for %s", d)
	e.Tick()
}

// ResetSession clears the "time limit reached" stop.
func (e *Engine) ResetSession() {
	e.mu.Lock()
	e.policy.ResetSession()
	e.mu.Unlock()
	e.Log.Printf("new session started by the user")
	e.Tick()
}

// Status returns the latest snapshot.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

// RecoverStale puts sleep back if an earlier run left it changed (crash,
// power cut, force quit). Call it once at startup, before the first tick.
func (e *Engine) RecoverStale() {
	st, err := core.LoadState(e.Dir)
	if err != nil {
		e.Log.Printf("state file unreadable (%v); restoring sleep defaults to be safe", err)
		st = core.EngageState{Engaged: true}
	}
	if !st.Engaged {
		return
	}
	if err := e.Backend.Restore(st.Previous); err != nil {
		e.Log.Printf("could not restore sleep left on by an earlier run: %v", err)
		return
	}
	_ = core.SaveState(e.Dir, core.EngageState{})
	e.Log.Printf("restored normal sleep that an earlier run had left switched off")
}

// Tick runs one round of the loop.
func (e *Engine) Tick() {
	e.mu.Lock()
	now := time.Now()
	e.reloadConfig(false)

	if e.cfg.Mode == core.ModeTimer && !now.Before(e.cfg.TimerUntil) {
		e.cfg.Mode = core.ModeAuto
		e.cfg.TimerUntil = time.Time{}
		e.saveConfigLocked()
		e.Log.Printf("timer finished; back to automatic")
	}

	// Someone else (the watchdog, or `secondshift restore`) may have put
	// sleep back. Trust the state file over our memory.
	if st, err := core.LoadState(e.Dir); err == nil && e.engaged && !st.Engaged {
		e.engaged = false
		e.Backend.HoldIdle(false)
		e.Log.Printf("sleep was restored outside the app")
	}

	holds := e.holds.Active(now)
	var busy []string
	if e.cfg.WatchProcesses && e.cfg.Mode != core.ModeOff {
		if procs, err := e.Backend.Processes(); err == nil {
			busy = e.cpu.Busy(procs, e.cfg.Watches, e.cfg.CPUThreshold, now)
		}
	}
	power, perr := e.Backend.Power()
	if perr != nil {
		// Keep the last good reading rather than guessing "plugged in".
		power = e.lastPower
		if power == (core.PowerInfo{}) {
			power = core.PowerInfo{Percent: -1, OnAC: true}
		}
	} else {
		e.lastPower = power
	}
	thermal := e.Backend.Thermal()

	d := e.policy.Decide(core.Inputs{
		Now: now, Config: e.cfg, Holds: holds, BusyAgents: busy, Power: power, Thermal: thermal,
	})

	lidClosed, lidKnown := e.Backend.LidClosed()

	// Phone notifications: queued events from hooks, then our own news,
	// sent *before* sleep is restored so the message goes out first.
	for _, ev := range e.events.Drain(now, 10*time.Minute) {
		if ev.Kind == "waiting" {
			e.lastAsked = now
		}
		e.notifyLocked(ev, lidClosed, lidKnown)
	}
	if e.engaged && !d.Awake && e.cfg.Mode != core.ModeOff {
		since := e.engagedAt
		switch {
		case d.Blocked != "":
			e.notifyLocked(core.Event{Kind: "stopped", Title: "Laptop allowed to sleep",
				Body: "Second Shift stopped keeping your laptop awake: " + d.Blocked + ".", At: now}, lidClosed, lidKnown)
		case !since.IsZero() && now.Sub(since) >= 2*time.Minute && !e.askedRecently(now):
			worked := now.Sub(since) - time.Duration(e.cfg.GraceSeconds)*time.Second
			if worked < time.Minute {
				worked = time.Minute
			}
			e.notifyLocked(core.Event{Kind: "done", Title: "Agents finished",
				Body: "Your agents finished after " + humanDuration(worked) + ". The laptop is going back to sleep.", At: now}, lidClosed, lidKnown)
		}
		// Let the message leave before the computer is allowed to sleep.
		e.waitForSends(5 * time.Second)
	}

	errMsg := ""
	setupNeeded := false
	if d.Awake && e.engaged {
		st, _ := core.LoadState(e.Dir)
		if err := e.Backend.Verify(st.Previous); errors.Is(err, platform.ErrDrift) {
			// For example the user switched power plans: put the old plan
			// back as it was and apply to the new one.
			e.Log.Printf("the sleep setting changed outside Second Shift; re-applying")
			if err := e.disengageLocked(); err == nil {
				_ = e.engageLocked(now)
			}
		}
	}
	if d.Awake && !e.engaged {
		if err := e.engageLocked(now); err != nil {
			if errors.Is(err, platform.ErrSetupNeeded) {
				setupNeeded = true
				errMsg = "Finish setup to keep the computer awake with the lid closed"
			} else {
				errMsg = "Couldn't keep awake: " + err.Error()
			}
		}
	} else if !d.Awake && e.engaged {
		if err := e.disengageLocked(); err != nil {
			errMsg = "Couldn't restore sleep: " + err.Error()
		}
	}
	if !setupNeeded {
		setupNeeded = e.Backend.SetupNeeded()
	}

	if e.engaged && e.cfg.DisplayOffWhenShut && lidKnown && lidClosed && !e.lidClosed {
		if err := e.Backend.DisplayOff(); err != nil {
			e.Log.Printf("could not turn the display off: %v", err)
		}
	}
	if lidKnown && lidClosed != e.lidClosed {
		if lidClosed {
			e.Log.Printf("lid closed")
		} else {
			e.Log.Printf("lid opened")
		}
	}
	e.lidClosed = lidKnown && lidClosed

	_ = core.WriteHeartbeat(e.Dir, os.Getpid(), now)

	summary := d.Summary()
	if errMsg != "" {
		summary = errMsg
	}
	if summary != e.lastSum {
		e.Log.Printf("%s", summary)
		e.lastSum = summary
	}
	if errMsg != "" && errMsg != e.lastErr && !setupNeeded {
		e.Backend.Notify("Second Shift", errMsg)
	}
	e.lastErr = errMsg

	e.status = Status{
		At: now, Summary: summary, Awake: d.Awake && e.engaged, Engaged: e.engaged,
		Reasons: d.Reasons, Blocked: d.Blocked, Error: errMsg, SetupNeeded: setupNeeded,
		SessionLimit: d.LimitReached, Mode: e.cfg.Mode, TimerUntil: e.cfg.TimerUntil,
		Power: power, Thermal: thermal.String(), LidClosed: lidClosed, LidKnown: lidKnown,
		Holds: holds, BusyAgents: busy, EngagedSince: e.policy.EngagedSince(),
	}
	st := e.status
	cb := e.onChange
	e.mu.Unlock()

	if b, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = core.WriteFileAtomic(filepath.Join(e.Dir, "status.json"), b, 0o644)
	}
	if cb != nil {
		cb(st)
	}
}

func (e *Engine) engageLocked(now time.Time) error {
	// If an earlier run's change was never undone, its saved "previous"
	// values are the true originals: keep them. Reading the OS now would
	// record our own change as the user's setting.
	st, _ := core.LoadState(e.Dir)
	prev := st.Previous
	if !st.Engaged || prev == nil {
		cur, err := e.Backend.ReadCurrent()
		if err != nil {
			return err
		}
		prev = cur
	}
	// Save how to undo it *before* changing anything.
	if err := core.SaveState(e.Dir, core.EngageState{Engaged: true, Since: now, Previous: prev}); err != nil {
		return fmt.Errorf("can't write the state file, so not changing anything: %w", err)
	}
	if err := e.Backend.Apply(); err != nil {
		// Undo any partial change, then forget.
		if rerr := e.Backend.Restore(prev); rerr != nil {
			e.Log.Printf("could not undo a failed change: %v (will retry)", rerr)
			return err
		}
		_ = core.SaveState(e.Dir, core.EngageState{})
		return err
	}
	e.Backend.HoldIdle(true)
	e.engaged = true
	if e.engagedAt.IsZero() {
		e.engagedAt = now
	}
	e.Log.Printf("lid-closed sleep switched off (%s)", e.Backend.Name())
	return nil
}

func (e *Engine) disengageLocked() error {
	st, _ := core.LoadState(e.Dir)
	e.Backend.HoldIdle(false)
	if err := e.Backend.Restore(st.Previous); err != nil {
		return err
	}
	_ = core.SaveState(e.Dir, core.EngageState{})
	e.engaged = false
	e.engagedAt = time.Time{}
	e.Log.Printf("normal sleep restored")
	return nil
}

// Shutdown restores sleep if needed. Call it on quit.
func (e *Engine) Shutdown() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.engaged {
		if err := e.disengageLocked(); err != nil {
			e.Log.Printf("could not restore sleep on quit: %v (the watchdog will retry)", err)
			return
		}
	}
	os.Remove(filepath.Join(e.Dir, "heartbeat"))
	e.Log.Printf("quit")
}

// Run ticks until stop is closed.
func (e *Engine) Run(stop <-chan struct{}) {
	e.Tick()
	t := time.NewTicker(TickInterval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			e.Tick()
		}
	}
}

// notifyLocked sends one phone notification if they are switched on.
func (e *Engine) notifyLocked(ev core.Event, lidClosed, lidKnown bool) {
	cfg := e.cfg
	if !cfg.PhoneNotify || cfg.NtfyTopic == "" || e.Send == nil {
		return
	}
	if ev.Kind != "test" && cfg.NotifyOnlyLidClosed && lidKnown && !lidClosed {
		return // the person is probably at the computer
	}
	// Send off the lock: a slow network must not freeze the menu or ticks.
	send, log := e.Send, e.Log
	e.sending.Add(1)
	go func() {
		defer e.sending.Done()
		if err := send(cfg.NtfyServer, cfg.NtfyTopic, ev); err != nil {
			log.Printf("phone notification not sent: %v", err)
			return
		}
		log.Printf("phone notification sent: %s", ev.Title)
	}()
}

// askedRecently: Claude asked a question shortly before this session
// ended, so "Agents finished" would be wrong; the person already knows.
func (e *Engine) askedRecently(now time.Time) bool {
	if e.lastAsked.IsZero() {
		return false
	}
	limit := time.Duration(e.cfg.GraceSeconds)*time.Second + time.Duration(e.cfg.WaitMinutes)*time.Minute + 5*time.Minute
	return now.Sub(e.lastAsked) < limit
}

// waitForSends waits, at most max, for phone notifications in flight.
func (e *Engine) waitForSends(max time.Duration) {
	done := make(chan struct{})
	go func() { e.sending.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(max):
	}
}

// FlushNotifications waits for phone notifications in flight (for tests
// and shutdown).
func (e *Engine) FlushNotifications(max time.Duration) { e.waitForSends(max) }

// SetPhoneNotify switches phone notifications on or off. Switching on makes
// a topic if needed, writes the setup page, sends a test message, and
// returns the page's path.
func (e *Engine) SetPhoneNotify(on bool) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg.PhoneNotify = on
	if on && e.cfg.NtfyTopic == "" {
		e.cfg.NtfyTopic = core.NewTopic()
	}
	e.saveConfigLocked()
	if !on {
		e.Log.Printf("phone notifications off")
		return "", nil
	}
	page, err := WritePhoneSetupPage(e.Dir, e.cfg.NtfyServer, e.cfg.NtfyTopic)
	if err != nil {
		return "", err
	}
	e.Log.Printf("phone notifications on")
	e.notifyLocked(core.Event{Kind: "test", Title: "Second Shift is connected",
		Body: "You'll get a message here when your agents finish or need you.", At: time.Now()}, false, false)
	return page, nil
}

// PhoneSetupPage rewrites and returns the setup page for the current topic.
func (e *Engine) PhoneSetupPage() (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg.NtfyTopic == "" {
		return "", fmt.Errorf("phone notifications are not set up")
	}
	return WritePhoneSetupPage(e.Dir, e.cfg.NtfyServer, e.cfg.NtfyTopic)
}

func humanDuration(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}
