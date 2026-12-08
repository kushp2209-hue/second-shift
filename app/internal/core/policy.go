package core

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Thermal mirrors macOS ProcessInfo.ThermalState. Unknown where the OS has
// no equivalent (Windows).
type Thermal int

const (
	ThermalUnknown Thermal = iota - 1
	ThermalNominal
	ThermalFair
	ThermalSerious
	ThermalCritical
)

func (t Thermal) String() string {
	switch t {
	case ThermalNominal:
		return "normal"
	case ThermalFair:
		return "warm"
	case ThermalSerious:
		return "hot"
	case ThermalCritical:
		return "very hot"
	}
	return "unknown"
}

// PowerInfo is the battery and charger state.
type PowerInfo struct {
	HasBattery bool
	Percent    int // 0-100, or -1 when unknown
	OnAC       bool
}

// Inputs is everything the policy looks at on one tick.
type Inputs struct {
	Now        time.Time
	Config     Config
	Holds      []Hold
	BusyAgents []string // labels of watched programs that are busy
	Power      PowerInfo
	Thermal    Thermal
}

// Decision is the policy's answer for one tick.
type Decision struct {
	Awake   bool
	Reasons []string // why the computer should stay awake (may be set while blocked)
	Blocked string   // set when a safety limit overrides the reasons
	Grace   bool     // awake only because work stopped less than GraceSeconds ago
	// LimitReached is set when the block is the session time limit, the one
	// block that lasts until work stops or the user starts a new session.
	LimitReached bool
}

// Summary is a one-line description for the menu.
func (d Decision) Summary() string {
	switch {
	case d.Awake && d.Grace:
		return "Awake: finishing up"
	case d.Awake:
		return "Awake: " + strings.Join(d.Reasons, ", ")
	case d.Blocked != "":
		return "Sleep allowed: " + d.Blocked
	default:
		return "Sleeping normally"
	}
}

const (
	batteryHysteresis = 5                // percent above the floor before resuming on battery
	hotCooldown       = 10 * time.Minute // stay stopped this long after the last hot reading
)

// Policy decides whether to keep the computer awake. It keeps a little
// memory between ticks (grace period, cooldowns, session length), so use one
// Policy for the life of the app.
type Policy struct {
	lastWorkAt     time.Time
	engagedSince   time.Time
	batteryLow     bool
	hotUntil       time.Time
	sessionExpired bool
}

// ResetSession lets the user start a fresh session after the time limit hit.
func (p *Policy) ResetSession() {
	p.sessionExpired = false
	p.engagedSince = time.Time{}
}

// EngagedSince is when the current keep-awake session started (zero if none).
func (p *Policy) EngagedSince() time.Time { return p.engagedSince }

// Decide runs one tick of the policy.
func (p *Policy) Decide(in Inputs) Decision {
	cfg := in.Config
	now := in.Now
	var d Decision

	// 1. Why would we want to stay awake?
	if cfg.Mode != ModeOff {
		if cfg.Mode == ModeTimer && now.Before(cfg.TimerUntil) {
			d.Reasons = append(d.Reasons, "timer until "+cfg.TimerUntil.Local().Format("3:04 PM"))
		}
		seen := map[string]bool{}
		var labels []string
		for _, h := range in.Holds {
			if !seen[h.Label] {
				seen[h.Label] = true
				labels = append(labels, h.Label)
			}
		}
		for _, a := range in.BusyAgents {
			if !seen[a] {
				seen[a] = true
				labels = append(labels, a)
			}
		}
		sort.Strings(labels)
		for _, l := range labels {
			d.Reasons = append(d.Reasons, l+" working")
		}
	}

	want := len(d.Reasons) > 0
	if want {
		p.lastWorkAt = now
	} else if cfg.Mode != ModeOff && !p.lastWorkAt.IsZero() &&
		now.Sub(p.lastWorkAt) < time.Duration(cfg.GraceSeconds)*time.Second {
		want = true
		d.Grace = true
	}

	if !want {
		// Work is over: the next session starts fresh.
		p.engagedSince = time.Time{}
		p.sessionExpired = false
	}

	// 2. Safety limits. These are evaluated every tick, even when nothing
	// wants to stay awake, so their memory (hysteresis) stays correct.
	pw := in.Power
	onBattery := pw.HasBattery && !pw.OnAC
	if !onBattery {
		p.batteryLow = false
	} else if pw.Percent >= 0 {
		if pw.Percent <= cfg.BatteryFloor {
			p.batteryLow = true
		} else if pw.Percent >= cfg.BatteryFloor+batteryHysteresis {
			p.batteryLow = false
		}
	}
	if cfg.StopWhenHot && in.Thermal >= ThermalSerious {
		p.hotUntil = now.Add(hotCooldown)
	}

	switch {
	case onBattery && !cfg.AllowOnBattery:
		d.Blocked = "on battery (keep-awake on battery is switched off)"
	case onBattery && p.batteryLow:
		d.Blocked = fmt.Sprintf("battery at %d%% (limit %d%%)", pw.Percent, cfg.BatteryFloor)
	case cfg.StopWhenHot && now.Before(p.hotUntil):
		d.Blocked = "the computer is running hot"
	case p.sessionExpired:
		d.Blocked = fmt.Sprintf("reached the %s limit", hoursText(cfg.MaxSessionHours))
		d.LimitReached = true
	}

	if want && d.Blocked == "" && !p.engagedSince.IsZero() &&
		now.Sub(p.engagedSince) >= time.Duration(cfg.MaxSessionHours*float64(time.Hour)) {
		p.sessionExpired = true
		d.Blocked = fmt.Sprintf("reached the %s limit", hoursText(cfg.MaxSessionHours))
		d.LimitReached = true
	}

	if !want {
		d.Blocked = "" // nothing to block; don't show a scary message
		d.LimitReached = false
		return d
	}
	if d.Blocked != "" {
		return d
	}
	if p.engagedSince.IsZero() {
		p.engagedSince = now
	}
	d.Awake = true
	return d
}

func hoursText(h float64) string {
	if h == float64(int(h)) {
		if h == 1 {
			return "1-hour"
		}
		return fmt.Sprintf("%d-hour", int(h))
	}
	return fmt.Sprintf("%.1f-hour", h)
}
