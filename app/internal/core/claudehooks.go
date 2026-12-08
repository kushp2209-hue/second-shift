package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Claude Code hook events Second Shift listens to, and what each one means.
//
//	start/renew: Claude is working on this session.
//	stop:        Claude finished, failed, or is waiting for the person.
var hookStartEvents = []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "SubagentStart"}
var hookStopEvents = []string{"Stop", "StopFailure", "SessionEnd", "Notification"}

// Notification types that mean "Claude is waiting for the person", so there
// is no point keeping the computer awake. Other notification types (for
// example auth_success) are ignored.
var waitingNotifications = map[string]bool{
	"permission_prompt":      true,
	"idle_prompt":            true,
	"elicitation_dialog":     true,
	"elicitation_url_dialog": true,
	"agent_needs_input":      true,
}

// HookInput is the part of Claude Code's hook JSON that we read.
type HookInput struct {
	SessionID        string `json:"session_id"`
	HookEventName    string `json:"hook_event_name"`
	NotificationType string `json:"notification_type"`
	// Stop only: work still running in the background (a long build, a
	// subagent). Non-empty means Claude is paused, not done.
	BackgroundTasks []json.RawMessage `json:"background_tasks"`
}

// backgroundHoldFactor: while background tasks run no hooks fire, so the
// hold made at Stop lasts this many times the normal hold.
const backgroundHoldFactor = 3

// HookAction is what a hook event does to the hold for its session.
type HookAction int

const (
	HookIgnore HookAction = iota
	HookHold
	HookRelease
)

// ActionFor maps a hook event to an action.
func ActionFor(in HookInput) HookAction {
	for _, e := range hookStartEvents {
		if in.HookEventName == e {
			return HookHold
		}
	}
	switch in.HookEventName {
	case "Stop":
		if len(in.BackgroundTasks) > 0 {
			return HookHold
		}
		return HookRelease
	case "StopFailure", "SessionEnd":
		return HookRelease
	case "Notification":
		if waitingNotifications[in.NotificationType] {
			return HookRelease
		}
	}
	return HookIgnore
}

// HandleHook applies one Claude Code hook event (the JSON Claude Code sends
// on stdin) to the holds. It never returns an error for unknown input: a
// hook must not get in Claude's way.
//
// waitFor > 0 means "stay awake while Claude waits for an answer": a
// waiting notification then holds for waitFor instead of releasing.
func HandleHook(raw []byte, holds Holds, holdFor, waitFor time.Duration, now time.Time) (HookAction, error) {
	var in HookInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return HookIgnore, nil
	}
	id := "claude-" + in.SessionID
	if in.SessionID == "" {
		id = "claude-unknown"
	}
	switch a := ActionFor(in); a {
	case HookHold:
		if in.HookEventName == "Stop" {
			holdFor *= backgroundHoldFactor
		}
		return a, holds.Put(id, "Claude Code", holdFor, now)
	case HookRelease:
		if in.HookEventName == "Notification" && waitFor > 0 {
			return HookHold, holds.Put(id, "Claude Code (waiting for you)", waitFor, now)
		}
		return a, holds.Release(id)
	default:
		return a, nil
	}
}

// ---- Installing the hooks into ~/.claude/settings.json ----

// hookMarker is the first argument of every hook we install. It is how we
// recognise our own entries when updating or removing them.
const hookMarker = "claude-hook"

// ClaudeSettingsPath is the user-level Claude Code settings file.
func ClaudeSettingsPath() (string, error) {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return filepath.Join(d, "settings.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

func ourHook(exe string) map[string]any {
	// Exec form ("command" + "args"): no shell, so paths with spaces work on
	// macOS, Linux and Windows alike.
	return map[string]any{
		"type":    "command",
		"command": exe,
		"args":    []any{hookMarker},
		"timeout": 10,
	}
}

func isOurHook(h any) bool {
	m, ok := h.(map[string]any)
	if !ok {
		return false
	}
	args, ok := m["args"].([]any)
	if !ok || len(args) == 0 {
		return false
	}
	s, _ := args[0].(string)
	return s == hookMarker
}

// stripOurHooks removes our entries from one event's list of matcher groups,
// dropping groups that become empty. Other people's hooks are kept as is.
func stripOurHooks(groups []any) []any {
	var out []any
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok {
			out = append(out, g)
			continue
		}
		hs, ok := gm["hooks"].([]any)
		if !ok {
			out = append(out, g)
			continue
		}
		var kept []any
		for _, h := range hs {
			if !isOurHook(h) {
				kept = append(kept, h)
			}
		}
		if len(kept) == 0 {
			continue
		}
		copyG := map[string]any{}
		for k, v := range gm {
			copyG[k] = v
		}
		copyG["hooks"] = kept
		out = append(out, copyG)
	}
	return out
}

func readSettings(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	settings := map[string]any{}
	if len(b) == 0 {
		return settings, nil
	}
	if err := json.Unmarshal(b, &settings); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON, so it was left untouched: %w", path, err)
	}
	return settings, nil
}

func writeSettings(path string, settings map[string]any) error {
	if b, err := os.ReadFile(path); err == nil {
		// Keep one backup of the file as it was before our first change.
		bak := path + ".before-second-shift"
		if _, err := os.Stat(bak); errors.Is(err, os.ErrNotExist) {
			_ = os.WriteFile(bak, b, 0o600)
		}
	}
	b, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(b, '\n'), 0o600)
}

// InstallClaudeHooks adds (or refreshes) our hooks in the settings file,
// pointing them at exe. Existing hooks and settings are preserved.
func InstallClaudeHooks(path, exe string) error {
	settings, err := readSettings(path)
	if err != nil {
		return err
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		if settings["hooks"] != nil {
			return fmt.Errorf("%s has a \"hooks\" value that is not an object; left untouched", path)
		}
		hooks = map[string]any{}
	}
	for _, ev := range append(append([]string{}, hookStartEvents...), hookStopEvents...) {
		groups, _ := hooks[ev].([]any)
		groups = stripOurHooks(groups)
		// No "matcher": for tool and notification events that means "match
		// everything", and the other events don't use one.
		groups = append(groups, map[string]any{"hooks": []any{ourHook(exe)}})
		hooks[ev] = groups
	}
	settings["hooks"] = hooks
	return writeSettings(path, settings)
}

// RemoveClaudeHooks deletes our hooks and nothing else.
func RemoveClaudeHooks(path string) error {
	settings, err := readSettings(path)
	if err != nil {
		return err
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		return nil
	}
	changed := false
	for ev, v := range hooks {
		groups, ok := v.([]any)
		if !ok {
			continue
		}
		stripped := stripOurHooks(groups)
		if len(stripped) != len(groups) || countOurs(groups) > 0 {
			changed = true
		}
		if len(stripped) == 0 {
			delete(hooks, ev)
		} else {
			hooks[ev] = stripped
		}
	}
	if !changed {
		return nil
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	}
	return writeSettings(path, settings)
}

func countOurs(groups []any) int {
	n := 0
	for _, g := range groups {
		if gm, ok := g.(map[string]any); ok {
			if hs, ok := gm["hooks"].([]any); ok {
				for _, h := range hs {
					if isOurHook(h) {
						n++
					}
				}
			}
		}
	}
	return n
}

// ClaudeHooksInstalled reports whether every event has our hook, and
// whether those hooks point at exe.
func ClaudeHooksInstalled(path, exe string) (installed, current bool) {
	settings, err := readSettings(path)
	if err != nil {
		return false, false
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if hooks == nil {
		return false, false
	}
	installed, current = true, true
	for _, ev := range append(append([]string{}, hookStartEvents...), hookStopEvents...) {
		groups, _ := hooks[ev].([]any)
		found := false
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			hs, _ := gm["hooks"].([]any)
			for _, h := range hs {
				if isOurHook(h) {
					found = true
					if m, _ := h.(map[string]any); m["command"] != exe {
						current = false
					}
				}
			}
		}
		if !found {
			return false, false
		}
	}
	return installed, current
}
