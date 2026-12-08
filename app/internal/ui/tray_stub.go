//go:build !windows && !linux && !(darwin && cgo)

package ui

import (
	"fmt"
	"os"

	"secondshift/internal/engine"
)

// Actions mirrors the real menu's hooks so main compiles everywhere.
type Actions struct {
	PhoneEnabled    func() bool
	SetPhone        func(on bool) (page string, err error)
	PhonePage       func() (string, error)
	LocationProblem string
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

// Available reports whether this build has a menu. Builds without cgo on
// macOS have none; use `secondshift daemon` there.
const Available = false

func Run(e *engine.Engine, act Actions) {
	fmt.Fprintln(os.Stderr, "this build has no menu bar icon; run `secondshift daemon` instead")
	os.Exit(2)
}
