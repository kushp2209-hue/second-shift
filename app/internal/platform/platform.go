// Package platform is the only code that reads or changes the operating
// system's power settings. Each OS has its own file; fake.go is a stand-in
// used by tests on any OS.
package platform

import (
	"errors"
	"os"

	"secondshift/internal/core"
)

// ErrSetupNeeded means the one-time setup (macOS: admin password) is missing.
var ErrSetupNeeded = errors.New("one-time setup needed")

// ErrDrift means the OS setting changed under us and must be re-applied.
var ErrDrift = errors.New("the sleep setting changed outside Second Shift")

// Backend is everything Second Shift needs from the OS.
type Backend interface {
	// Name of the mechanism, for the log ("pmset disablesleep", "lid action").
	Name() string

	// Power returns battery and charger state.
	Power() (core.PowerInfo, error)
	// Thermal returns the thermal state, or ThermalUnknown.
	Thermal() core.Thermal
	// LidClosed reports whether the lid is closed; known is false where the
	// OS doesn't say.
	LidClosed() (closed, known bool)

	// ReadCurrent returns the OS values Apply is about to change. The engine
	// saves them to disk *before* calling Apply, so they can always be put back.
	ReadCurrent() (map[string]string, error)
	// Apply changes the OS so that closing the lid does not sleep the computer.
	Apply() error
	// Verify reports ErrDrift if the change no longer holds (for example the
	// user switched Windows power plans), given the values read before Apply.
	Verify(previous map[string]string) error
	// Restore puts back values from ReadCurrent. It must be safe to call from
	// another process (the watchdog) and more than once. With values missing,
	// macOS restores normal sleep and Windows leaves the lid setting alone.
	Restore(previous map[string]string) error
	// HoldIdle keeps the computer from idle-sleeping while on (Windows power
	// request). Pure macOS needs nothing extra: disablesleep covers idle sleep.
	HoldIdle(on bool)

	// DisplayOff turns the internal display off (used when the lid closes).
	DisplayOff() error

	// SetupNeeded reports whether Setup must run before Engage can work.
	SetupNeeded() bool
	// Setup does the one-time setup. On macOS this shows the system's admin
	// password dialog.
	Setup() error
	// Uninstall removes what Setup installed.
	Uninstall() error

	// Processes lists running processes with their CPU time.
	Processes() ([]core.Proc, error)

	// LoginItem reads or changes "start at login".
	LoginItemEnabled() bool
	SetLoginItem(on bool, exe string) error

	// Notify shows a short system notification, if the OS allows it.
	Notify(title, body string)
	// Alert shows a message the user must see now (used for "already running").
	Alert(title, body string)
	// Open opens a file or URL with the default app.
	Open(target string) error
}

// Get returns the backend for this OS. If SECONDSHIFT_FAKE_OS is set, a fake
// backend that stores its "OS settings" in that file is used instead.
func Get() Backend {
	if f := os.Getenv("SECONDSHIFT_FAKE_OS"); f != "" {
		return NewFake(f)
	}
	return native()
}
