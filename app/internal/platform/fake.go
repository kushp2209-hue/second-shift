package platform

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"secondshift/internal/core"
)

// FakeOS is the pretend operating system state used in tests. Tests edit the
// JSON file to simulate a battery, heat or a closed lid, and read it to see
// what Second Shift did to the "sleep setting".
type FakeOS struct {
	SleepDisabled string `json:"sleepDisabled"` // "0" or "1", like pmset
	HasBattery    bool   `json:"hasBattery"`
	Percent       int    `json:"percent"`
	OnAC          bool   `json:"onAC"`
	Thermal       int    `json:"thermal"`
	LidClosed     bool   `json:"lidClosed"`
	SetupDone     bool   `json:"setupDone"`
	FailEngage    bool   `json:"failEngage"`
	DisplayOffs   int    `json:"displayOffs"`
	Engages       int    `json:"engages"`
	Restores      int    `json:"restores"`
	IdleHeld      bool   `json:"idleHeld"`
	LoginItem     bool   `json:"loginItem"`
}

type fake struct {
	path string
	mu   sync.Mutex
}

func NewFake(path string) Backend { return &fake{path: path} }

func (f *fake) load() FakeOS {
	s := FakeOS{SleepDisabled: "0", Percent: -1, OnAC: true, SetupDone: true}
	b, err := os.ReadFile(f.path)
	if err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func (f *fake) save(s FakeOS) {
	b, _ := json.MarshalIndent(s, "", "  ")
	_ = core.WriteFileAtomic(f.path, b, 0o644)
}

func (f *fake) update(fn func(*FakeOS)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.load()
	fn(&s)
	f.save(s)
}

func (f *fake) Name() string { return "fake" }

func (f *fake) Power() (core.PowerInfo, error) {
	s := f.load()
	return core.PowerInfo{HasBattery: s.HasBattery, Percent: s.Percent, OnAC: s.OnAC}, nil
}

func (f *fake) Thermal() core.Thermal { return core.Thermal(f.load().Thermal) }

func (f *fake) LidClosed() (bool, bool) { return f.load().LidClosed, true }

func (f *fake) ReadCurrent() (map[string]string, error) {
	return map[string]string{"sleepDisabled": f.load().SleepDisabled}, nil
}

func (f *fake) Apply() error {
	var err error
	f.update(func(s *FakeOS) {
		if !s.SetupDone {
			err = ErrSetupNeeded
			return
		}
		if s.FailEngage {
			err = fmt.Errorf("simulated failure")
			return
		}
		s.SleepDisabled = "1"
		s.Engages++
	})
	return err
}

func (f *fake) Verify(map[string]string) error {
	if f.load().SleepDisabled != "1" {
		return ErrDrift
	}
	return nil
}

func (f *fake) Restore(prev map[string]string) error {
	v := prev["sleepDisabled"]
	if v != "1" {
		v = "0"
	}
	f.update(func(s *FakeOS) {
		s.SleepDisabled = v
		s.Restores++
	})
	return nil
}

func (f *fake) HoldIdle(on bool) { f.update(func(s *FakeOS) { s.IdleHeld = on }) }

func (f *fake) DisplayOff() error {
	f.update(func(s *FakeOS) { s.DisplayOffs++ })
	return nil
}

func (f *fake) SetupNeeded() bool { return !f.load().SetupDone }
func (f *fake) Setup() error {
	f.update(func(s *FakeOS) { s.SetupDone = true })
	return nil
}
func (f *fake) Uninstall() error {
	f.update(func(s *FakeOS) { s.SetupDone = false })
	return nil
}

func (f *fake) Processes() ([]core.Proc, error) { return listProcesses() }

func (f *fake) LoginItemEnabled() bool { return f.load().LoginItem }
func (f *fake) SetLoginItem(on bool, exe string) error {
	f.update(func(s *FakeOS) { s.LoginItem = on })
	return nil
}

func (f *fake) Notify(title, body string) {}
func (f *fake) Alert(title, body string)  {}
func (f *fake) Open(target string) error  { return nil }
