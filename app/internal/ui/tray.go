//go:build windows || linux || (darwin && cgo)

// Package ui is the menu bar (macOS) / notification area (Windows) menu.
package ui

import (
	"embed"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"

	"secondshift/internal/brand"
	"secondshift/internal/core"
	"secondshift/internal/engine"
	"secondshift/internal/update"
)

//go:embed icons/*
var iconFS embed.FS

func icon(name string) []byte {
	b, _ := iconFS.ReadFile("icons/" + name)
	return b
}

// Actions are things the menu asks the rest of the app to do.
type Actions struct {
	PhoneEnabled    func() bool
	SetPhone        func(on bool) (page string, err error)
	PhonePage       func() (string, error)
	LocationProblem string // non-empty: the app must be moved first
	Uninstall       func() error
	Setup           func() error
	HooksInstalled  func() bool
	SetHooks        func(on bool) error
	LoginEnabled    func() bool
	SetLogin        func(on bool) error
	Open            func(target string)
	SettingsPath    string
	LogPath         string
	OnQuit          func()
}

// Available reports whether this build has a menu.
const Available = true

// Run shows the menu and blocks until the user quits.
func Run(e *engine.Engine, act Actions) {
	systray.Run(func() { onReady(e, act) }, func() {
		if act.OnQuit != nil {
			act.OnQuit()
		}
	})
}

func setIcon(awake bool) {
	name := "idle"
	if awake {
		name = "awake"
	}
	switch runtime.GOOS {
	case "windows":
		systray.SetIcon(icon("tray-" + name + ".ico"))
	case "darwin":
		systray.SetTemplateIcon(icon("tray-"+name+"-template.png"), icon("tray-"+name+"-color.png"))
	default:
		systray.SetIcon(icon("tray-" + name + "-color.png"))
	}
}

func onReady(e *engine.Engine, act Actions) {
	setIcon(false)
	systray.SetTooltip(brand.Name)

	mStatus := systray.AddMenuItem("Starting…", "")
	mStatus.Disable()
	mDetail := systray.AddMenuItem("", "")
	mDetail.Disable()
	mError := systray.AddMenuItem("", "")
	mError.Disable()
	mError.Hide()
	mSetup := systray.AddMenuItem("Finish setup (asks for your password once)…", "Lets Second Shift switch lid-closed sleep on and off")
	mSetup.Hide()
	mResume := systray.AddMenuItem("Keep going: start a new session", "The time limit stopped keep-awake. Click to allow another session.")
	mResume.Hide()
	mUpdate := systray.AddMenuItem("Update available", "A newer version of Second Shift is out. Click to see how to update.")
	mUpdate.Hide()
	systray.AddSeparator()

	mAuto := systray.AddMenuItemCheckbox("Automatic: awake while agents work", "", true)
	mTimer1 := systray.AddMenuItemCheckbox("Keep awake for 1 hour", "", false)
	mTimer3 := systray.AddMenuItemCheckbox("Keep awake for 3 hours", "", false)
	mOff := systray.AddMenuItemCheckbox("Off: let the computer sleep normally", "", false)
	systray.AddSeparator()

	mHooks := systray.AddMenuItemCheckbox("Claude Code integration", "Adds hooks to ~/.claude/settings.json so Second Shift knows exactly when Claude Code is working", act.HooksInstalled())
	mWait := systray.AddMenuItemCheckbox("Stay awake while Claude waits for me", "When Claude Code asks you something, stay awake so you can answer from your phone (for example with Remote Control). Up to 45 minutes each time; the safety limits still apply.", e.Config().WaitMinutes > 0)
	mPhone := systray.AddMenuItemCheckbox("Phone notifications", "Get a message on your phone when agents finish or Claude Code needs you (free, via ntfy)", act.PhoneEnabled())
	mLogin := systray.AddMenuItemCheckbox("Start at login", "", act.LoginEnabled())
	mMore := systray.AddMenuItem("More", "")
	mSettings := mMore.AddSubMenuItem("Open settings file", "Battery limit, time limit, watched programs")
	mLog := mMore.AddSubMenuItem("Open activity log", "What Second Shift did and why")
	mPhoneSetup := mMore.AddSubMenuItem("Phone notification setup", "Show the topic and QR code again")
	mGuide := mMore.AddSubMenuItem("Guide and help", "")
	mUninstall := mMore.AddSubMenuItem("Uninstall…", "Removes the Claude Code hooks, setup and start at login, then quits")
	mVersion := mMore.AddSubMenuItem(brand.Name+" "+brand.Version, "")
	mVersion.Disable()
	systray.AddSeparator()
	mSupport := systray.AddMenuItem("Support Second Shift…", "Second Shift is free. Tips keep it going.")
	mQuit := systray.AddMenuItem("Quit Second Shift", "Restores normal sleep and quits")

	// Once a day, ask GitHub for the newest version number.
	go func() {
		time.Sleep(time.Minute)
		for {
			if e.Config().CheckUpdates {
				if v, err := update.Latest(brand.Repo); err == nil && update.Newer(v, brand.Version) {
					mUpdate.SetTitle("Update available: version " + v + "…")
					mUpdate.Show()
					e.Log.Printf("version %s is available (this is %s)", v, brand.Version)
				}
			}
			time.Sleep(24 * time.Hour)
		}
	}()

	// One lock for all menu changes: updates come from the engine's tick
	// goroutine and from the click handler.
	var uiMu sync.Mutex
	sticky := act.LocationProblem // an error from a menu action, kept until the next action
	update := func(st engine.Status) {
		uiMu.Lock()
		defer uiMu.Unlock()
		setIcon(st.Awake)
		mStatus.SetTitle(st.Summary)
		mDetail.SetTitle(detailLine(st))
		systray.SetTooltip(brand.Name + ": " + st.Summary)
		switch {
		case sticky != "":
			mError.SetTitle(trim(sticky, 70))
			mError.Show()
		case st.Error != "" && !st.SetupNeeded:
			mError.SetTitle(trim(st.Error, 70))
			mError.Show()
		default:
			mError.Hide()
		}
		if st.SetupNeeded {
			mSetup.Show()
		} else {
			mSetup.Hide()
		}
		if st.SessionLimit {
			mResume.Show()
		} else {
			mResume.Hide()
		}
		check(mAuto, st.Mode == core.ModeAuto)
		check(mOff, st.Mode == core.ModeOff)
		timerOn := st.Mode == core.ModeTimer
		left := time.Until(st.TimerUntil)
		check(mTimer1, timerOn && left <= time.Hour+time.Minute)
		check(mTimer3, timerOn && left > time.Hour+time.Minute)
		if timerOn {
			mins := int(left.Minutes()) + 1
			label := fmt.Sprintf("Keep awake: %d min left", mins)
			if left > time.Hour+time.Minute {
				mTimer3.SetTitle(label)
				mTimer1.SetTitle("Keep awake for 1 hour")
			} else {
				mTimer1.SetTitle(label)
				mTimer3.SetTitle("Keep awake for 3 hours")
			}
		} else {
			mTimer1.SetTitle("Keep awake for 1 hour")
			mTimer3.SetTitle("Keep awake for 3 hours")
		}
	}
	e.OnChange(update)
	update(e.Status())
	setSticky := func(msg string) {
		uiMu.Lock()
		sticky = msg
		uiMu.Unlock()
		update(e.Status())
	}

	go func() {
		for {
			select {
			case <-mAuto.ClickedCh:
				e.SetMode(core.ModeAuto)
			case <-mOff.ClickedCh:
				e.SetMode(core.ModeOff)
			case <-mTimer1.ClickedCh:
				e.StartTimer(time.Hour)
			case <-mTimer3.ClickedCh:
				e.StartTimer(3 * time.Hour)
			case <-mResume.ClickedCh:
				e.ResetSession()
			case <-mSetup.ClickedCh:
				if err := act.Setup(); err != nil {
					e.Log.Printf("setup failed: %v", err)
					setSticky("Setup didn't finish: " + err.Error())
				} else {
					e.Log.Printf("setup finished")
					setSticky(act.LocationProblem)
				}
				e.Tick()
			case <-mHooks.ClickedCh:
				want := !act.HooksInstalled()
				if err := act.SetHooks(want); err != nil {
					e.Log.Printf("Claude Code integration: %v", err)
					setSticky(err.Error())
				} else {
					setSticky(act.LocationProblem)
				}
				uiMu.Lock()
				check(mHooks, act.HooksInstalled())
				uiMu.Unlock()
			case <-mLogin.ClickedCh:
				if err := act.SetLogin(!act.LoginEnabled()); err != nil {
					e.Log.Printf("start at login: %v", err)
					setSticky(err.Error())
				}
				uiMu.Lock()
				check(mLogin, act.LoginEnabled())
				uiMu.Unlock()
			case <-mUninstall.ClickedCh:
				if err := act.Uninstall(); err != nil {
					e.Log.Printf("uninstall: %v", err)
					setSticky("Uninstall didn't finish: " + err.Error())
					continue
				}
				act.Open(brand.GuideURL() + "#uninstall")
				systray.Quit()
				return
			case <-mUpdate.ClickedCh:
				act.Open(brand.UpdateURL())
			case <-mWait.ClickedCh:
				if e.Config().WaitMinutes > 0 {
					e.SetWaitMinutes(0)
				} else {
					e.SetWaitMinutes(engine.DefaultWaitMinutes)
				}
				uiMu.Lock()
				check(mWait, e.Config().WaitMinutes > 0)
				uiMu.Unlock()
			case <-mPhone.ClickedCh:
				want := !act.PhoneEnabled()
				page, err := act.SetPhone(want)
				if err != nil {
					setSticky("Phone notifications: " + err.Error())
				} else if page != "" {
					act.Open(page)
				}
				uiMu.Lock()
				check(mPhone, act.PhoneEnabled())
				uiMu.Unlock()
			case <-mPhoneSetup.ClickedCh:
				if page, err := act.PhonePage(); err != nil {
					setSticky("Tick Phone notifications first")
				} else {
					act.Open(page)
				}
			case <-mSettings.ClickedCh:
				act.Open(act.SettingsPath)
			case <-mLog.ClickedCh:
				act.Open(act.LogPath)
			case <-mGuide.ClickedCh:
				act.Open(brand.GuideURL())
			case <-mSupport.ClickedCh:
				act.Open(brand.SupportURL())
			case <-mQuit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
}

func check(m *systray.MenuItem, on bool) {
	if on && !m.Checked() {
		m.Check()
	} else if !on && m.Checked() {
		m.Uncheck()
	}
}

func trim(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func detailLine(st engine.Status) string {
	var parts []string
	p := st.Power
	if p.HasBattery {
		b := "Battery"
		if p.Percent >= 0 {
			b = fmt.Sprintf("Battery %d%%", p.Percent)
		}
		if p.OnAC {
			b += ", plugged in"
		} else {
			b += ", on battery"
		}
		parts = append(parts, b)
	} else {
		parts = append(parts, "Plugged in")
	}
	if st.Thermal == "hot" || st.Thermal == "very hot" || st.Thermal == "warm" {
		parts = append(parts, "running "+st.Thermal)
	}
	if st.LidKnown && st.LidClosed {
		parts = append(parts, "lid closed")
	}
	if st.Awake && !st.EngagedSince.IsZero() {
		parts = append(parts, "awake for "+shortDuration(time.Since(st.EngagedSince)))
	}
	return strings.Join(parts, " · ")
}

func shortDuration(d time.Duration) string {
	if d < time.Minute {
		return "under a minute"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}
