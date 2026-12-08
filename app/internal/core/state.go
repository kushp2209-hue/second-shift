package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// EngageState records that Second Shift changed the OS sleep setting and
// what the setting was before, so it can always be put back: on quit, by
// the watchdog after a crash, or on the next launch after a power cut.
type EngageState struct {
	Engaged bool      `json:"engaged"`
	Since   time.Time `json:"since,omitempty"`
	// Previous OS values, platform specific:
	//   macOS:   "sleepDisabled" -> "0" or "1"
	//   Windows: "lidAC", "lidDC" -> "0".."3"
	Previous map[string]string `json:"previous,omitempty"`
}

func statePath(dir string) string { return filepath.Join(dir, "engaged.json") }

func LoadState(dir string) (EngageState, error) {
	var s EngageState
	b, err := os.ReadFile(statePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(b, &s)
	return s, err
}

func SaveState(dir string, s EngageState) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(statePath(dir), b, 0o644)
}

// Heartbeat: the running app writes "<pid> <unix-seconds>" every tick. The
// watchdog restores sleep when the heartbeat goes stale.
func heartbeatPath(dir string) string { return filepath.Join(dir, "heartbeat") }

func WriteHeartbeat(dir string, pid int, now time.Time) error {
	return WriteFileAtomic(heartbeatPath(dir),
		[]byte(strconv.Itoa(pid)+" "+strconv.FormatInt(now.Unix(), 10)), 0o644)
}

func ReadHeartbeat(dir string) (pid int, at time.Time, err error) {
	b, err := os.ReadFile(heartbeatPath(dir))
	if err != nil {
		return 0, time.Time{}, err
	}
	f := strings.Fields(string(b))
	if len(f) != 2 {
		return 0, time.Time{}, errors.New("bad heartbeat")
	}
	pid, err = strconv.Atoi(f[0])
	if err != nil {
		return 0, time.Time{}, err
	}
	sec, err := strconv.ParseInt(f[1], 10, 64)
	if err != nil {
		return 0, time.Time{}, err
	}
	return pid, time.Unix(sec, 0), nil
}
