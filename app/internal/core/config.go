// Package core holds the platform-independent logic of Second Shift:
// settings, holds (leases), the keep-awake policy and the state file.
// Nothing in this package touches the operating system's power settings.
package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ntfy topic names: letters, digits, _ and -, up to 64 characters.
var validTopic = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Mode is what the user picked in the menu.
type Mode string

const (
	ModeAuto  Mode = "auto"  // awake only while agents are working
	ModeTimer Mode = "timer" // awake until TimerUntil
	ModeOff   Mode = "off"   // never keep awake
)

// Watch describes one agent program to look for in the process list.
type Watch struct {
	Label string   `json:"label"`
	Names []string `json:"names"` // executable or script base names, case-sensitive, without .exe
}

// Config is the user's settings, stored as settings.json.
type Config struct {
	Mode       Mode      `json:"mode"`
	TimerUntil time.Time `json:"timerUntil,omitempty"`

	// Safety limits.
	AllowOnBattery     bool    `json:"allowOnBattery"`
	BatteryFloor       int     `json:"batteryFloorPercent"` // stop at or below this on battery
	StopWhenHot        bool    `json:"stopWhenHot"`         // macOS thermal state serious or worse
	MaxSessionHours    float64 `json:"maxSessionHours"`     // longest continuous keep-awake
	GraceSeconds       int     `json:"graceSeconds"`        // stay awake this long after work stops
	DisplayOffWhenShut bool    `json:"turnDisplayOffWhenLidClosed"`

	// Agent detection.
	HoldMinutes int `json:"hookHoldMinutes"` // how long one hook event keeps the Mac/PC awake
	// WaitMinutes > 0 keeps the computer awake this long when Claude Code
	// stops to ask you something, so you can answer from your phone (for
	// example with Claude Code Remote Control). 0 = sleep while it waits.
	WaitMinutes    int     `json:"stayAwakeWhileClaudeWaitsMinutes"`
	WatchProcesses bool    `json:"watchProcesses"` // look for busy agent processes
	CPUThreshold   float64 `json:"cpuBusyPercent"` // a watched process above this is "working"
	Watches        []Watch `json:"watchedPrograms"`

	// Phone notifications through ntfy (https://ntfy.sh): free, no account.
	PhoneNotify         bool   `json:"phoneNotifications"`
	NtfyServer          string `json:"phoneNotificationsServer"`
	NtfyTopic           string `json:"phoneNotificationsTopic"`
	NotifyOnlyLidClosed bool   `json:"phoneNotificationsOnlyWhenLidClosed"`
	// CheckUpdates asks GitHub once a day for the newest version number.
	CheckUpdates bool `json:"checkForUpdates"`
}

// DefaultConfig returns the settings a new install starts with.
func DefaultConfig() Config {
	return Config{
		Mode:                ModeAuto,
		AllowOnBattery:      true,
		BatteryFloor:        25,
		StopWhenHot:         true,
		MaxSessionHours:     8,
		GraceSeconds:        120,
		DisplayOffWhenShut:  true,
		HoldMinutes:         20,
		WaitMinutes:         0,
		WatchProcesses:      true,
		CPUThreshold:        3,
		Watches:             DefaultWatches(),
		NtfyServer:          "https://ntfy.sh",
		NotifyOnlyLidClosed: true,
		CheckUpdates:        true,
	}
}

// DefaultWatches lists command-line agents that are found by process name.
// Claude Code is listed too, as a fallback for people who skip the hooks.
// GUI apps (Cursor, Claude desktop) are not listed by default: their CPU use
// says little about whether an agent is working.
func DefaultWatches() []Watch {
	return []Watch{
		{Label: "Claude Code", Names: []string{"claude"}},
		{Label: "Codex", Names: []string{"codex"}},
		{Label: "Cursor Agent", Names: []string{"cursor-agent"}},
		{Label: "Gemini CLI", Names: []string{"gemini"}},
		{Label: "Aider", Names: []string{"aider"}},
		{Label: "OpenCode", Names: []string{"opencode"}},
		{Label: "Goose", Names: []string{"goose"}},
		{Label: "Amp", Names: []string{"amp"}},
	}
}

// Sanitize clamps values to safe ranges so a hand-edited file can't switch
// the safety limits off by accident.
func (c *Config) Sanitize() {
	switch c.Mode {
	case ModeAuto, ModeTimer, ModeOff:
	default:
		c.Mode = ModeAuto
	}
	if c.BatteryFloor < 5 {
		c.BatteryFloor = 5
	}
	if c.BatteryFloor > 95 {
		c.BatteryFloor = 95
	}
	if c.MaxSessionHours <= 0 || c.MaxSessionHours > 24 {
		c.MaxSessionHours = 8
	}
	if c.GraceSeconds < 0 {
		c.GraceSeconds = 0
	}
	if c.GraceSeconds > 1800 {
		c.GraceSeconds = 1800
	}
	if c.HoldMinutes < 1 {
		c.HoldMinutes = 1
	}
	if c.WaitMinutes < 0 {
		c.WaitMinutes = 0
	}
	if c.WaitMinutes > 240 {
		c.WaitMinutes = 240
	}
	if c.HoldMinutes > 120 {
		c.HoldMinutes = 120
	}
	if c.CPUThreshold <= 0 {
		c.CPUThreshold = 3
	}
	c.NtfyServer = strings.TrimRight(strings.TrimSpace(c.NtfyServer), "/")
	if !strings.HasPrefix(c.NtfyServer, "https://") && !strings.HasPrefix(c.NtfyServer, "http://") {
		c.NtfyServer = "https://ntfy.sh"
	}
	if c.NtfyTopic != "" && !validTopic.MatchString(c.NtfyTopic) {
		c.NtfyTopic = ""
		c.PhoneNotify = false
	}
}

// LoadConfig reads settings.json from dir, falling back to defaults for a
// missing file. Fields missing from the file keep their default values.
func LoadConfig(dir string) (Config, error) {
	cfg := DefaultConfig()
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return DefaultConfig(), err
	}
	cfg.Sanitize()
	return cfg, nil
}

// SaveConfig writes settings.json atomically.
func SaveConfig(dir string, cfg Config) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(dir, "settings.json"), append(b, '\n'), 0o644)
}

// WriteFileAtomic writes to a temp file in the same folder, then renames it.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// DataDir is where Second Shift keeps its files. SECONDSHIFT_HOME overrides
// it (used by tests).
func DataDir() (string, error) {
	if d := os.Getenv("SECONDSHIFT_HOME"); d != "" {
		return d, os.MkdirAll(d, 0o755)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(base, "Second Shift")
	return d, os.MkdirAll(d, 0o755)
}
