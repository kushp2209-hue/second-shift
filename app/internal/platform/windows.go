//go:build windows

package platform

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"secondshift/internal/core"
)

// How it works on Windows
//
// Windows decides what closing the lid does from a power-plan setting
// ("Lid close action": 0 do nothing, 1 sleep, 2 hibernate, 3 shut down),
// with separate values for plugged in (AC) and on battery (DC). Keep-awake
// APIs such as SetThreadExecutionState (what PowerToys Awake uses) do not
// change it. Second Shift sets both values to "do nothing" while agents
// work and puts back the old values afterwards. It also holds a "system
// required" power request so the PC does not idle-sleep with the lid shut.
// No admin rights are needed for the user's own power plan; a Group Policy
// lid setting overrides all of this and is reported as an error.

var (
	subButtons = windows.GUID{Data1: 0x4f971e89, Data2: 0xeebd, Data3: 0x4455, Data4: [8]byte{0xa8, 0xde, 0x9e, 0x59, 0x04, 0x0e, 0x73, 0x47}}
	lidAction  = windows.GUID{Data1: 0x5ca83367, Data2: 0x6e45, Data3: 0x459f, Data4: [8]byte{0xa2, 0x7b, 0x47, 0x6b, 0x1d, 0x01, 0xc9, 0x36}}

	powrprof                   = windows.NewLazySystemDLL("powrprof.dll")
	procPowerGetActiveScheme   = powrprof.NewProc("PowerGetActiveScheme")
	procPowerSetActiveScheme   = powrprof.NewProc("PowerSetActiveScheme")
	procPowerReadACValueIndex  = powrprof.NewProc("PowerReadACValueIndex")
	procPowerReadDCValueIndex  = powrprof.NewProc("PowerReadDCValueIndex")
	procPowerWriteACValueIndex = powrprof.NewProc("PowerWriteACValueIndex")
	procPowerWriteDCValueIndex = powrprof.NewProc("PowerWriteDCValueIndex")

	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemPowerStatus = kernel32.NewProc("GetSystemPowerStatus")
	procPowerCreateRequest   = kernel32.NewProc("PowerCreateRequest")
	procPowerSetRequest      = kernel32.NewProc("PowerSetRequest")
	procPowerClearRequest    = kernel32.NewProc("PowerClearRequest")
)

const lidPolicyKey = `Software\Policies\Microsoft\Power\PowerSettings\5CA83367-6E45-459f-A27B-476B1D01C936`

type winBackend struct {
	mu      sync.Mutex
	request windows.Handle // power request handle while holding idle
}

func native() Backend { return &winBackend{} }

func (*winBackend) Name() string { return "lid close action" }

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func (*winBackend) Power() (core.PowerInfo, error) {
	var s systemPowerStatus
	r, _, err := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 {
		return core.PowerInfo{Percent: -1, OnAC: true}, err
	}
	info := core.PowerInfo{Percent: -1}
	info.HasBattery = s.BatteryFlag&128 == 0 && s.BatteryFlag != 255 // 128: no system battery, 255: unknown
	info.OnAC = s.ACLineStatus == 1 || !info.HasBattery
	if s.BatteryLifePercent <= 100 {
		info.Percent = int(s.BatteryLifePercent)
	}
	return info, nil
}

func (*winBackend) Thermal() core.Thermal   { return core.ThermalUnknown }
func (*winBackend) LidClosed() (bool, bool) { return false, false }

func activeScheme() (windows.GUID, error) {
	var p *windows.GUID
	r, _, _ := procPowerGetActiveScheme.Call(0, uintptr(unsafe.Pointer(&p)))
	if r != 0 || p == nil {
		return windows.GUID{}, fmt.Errorf("PowerGetActiveScheme failed (%d)", r)
	}
	g := *p
	windows.LocalFree(windows.Handle(unsafe.Pointer(p)))
	return g, nil
}

func readLid(scheme windows.GUID) (ac, dc uint32, err error) {
	r, _, _ := procPowerReadACValueIndex.Call(0, uintptr(unsafe.Pointer(&scheme)),
		uintptr(unsafe.Pointer(&subButtons)), uintptr(unsafe.Pointer(&lidAction)), uintptr(unsafe.Pointer(&ac)))
	if r != 0 {
		return 0, 0, fmt.Errorf("reading the lid setting failed (%d)", r)
	}
	r, _, _ = procPowerReadDCValueIndex.Call(0, uintptr(unsafe.Pointer(&scheme)),
		uintptr(unsafe.Pointer(&subButtons)), uintptr(unsafe.Pointer(&lidAction)), uintptr(unsafe.Pointer(&dc)))
	if r != 0 {
		return 0, 0, fmt.Errorf("reading the lid setting failed (%d)", r)
	}
	return ac, dc, nil
}

func writeLid(scheme windows.GUID, ac, dc uint32) error {
	r, _, _ := procPowerWriteACValueIndex.Call(0, uintptr(unsafe.Pointer(&scheme)),
		uintptr(unsafe.Pointer(&subButtons)), uintptr(unsafe.Pointer(&lidAction)), uintptr(ac))
	if r != 0 {
		return fmt.Errorf("changing the lid setting failed (%d)", r)
	}
	r, _, _ = procPowerWriteDCValueIndex.Call(0, uintptr(unsafe.Pointer(&scheme)),
		uintptr(unsafe.Pointer(&subButtons)), uintptr(unsafe.Pointer(&lidAction)), uintptr(dc))
	if r != 0 {
		return fmt.Errorf("changing the lid setting failed (%d)", r)
	}
	// Writing a value doesn't apply it; re-activating the plan does. Only
	// re-activate if it is still the active plan, so we never switch plans
	// behind the user's back.
	if active, err := activeScheme(); err == nil && active == scheme {
		r, _, _ = procPowerSetActiveScheme.Call(0, uintptr(unsafe.Pointer(&scheme)))
		if r != 0 {
			return fmt.Errorf("applying the power plan failed (%d)", r)
		}
	}
	return nil
}

func lidPolicySet() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, lidPolicyKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, errAC := k.GetIntegerValue("ACSettingIndex")
	_, _, errDC := k.GetIntegerValue("DCSettingIndex")
	return errAC == nil || errDC == nil
}

func (*winBackend) ReadCurrent() (map[string]string, error) {
	if lidPolicySet() {
		return nil, fmt.Errorf("the lid setting on this PC is managed by Group Policy, so Second Shift can't change it")
	}
	scheme, err := activeScheme()
	if err != nil {
		return nil, err
	}
	ac, dc, err := readLid(scheme)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"scheme": scheme.String(),
		"lidAC":  strconv.Itoa(int(ac)),
		"lidDC":  strconv.Itoa(int(dc)),
	}, nil
}

// Apply sets "do nothing" on lid close in the active plan. If it fails part
// way, the engine calls Restore with the values saved beforehand.
func (*winBackend) Apply() error {
	scheme, err := activeScheme()
	if err != nil {
		return err
	}
	if err := writeLid(scheme, 0, 0); err != nil {
		return err
	}
	if ac, dc, err := readLid(scheme); err != nil || ac != 0 || dc != 0 {
		return fmt.Errorf("Windows did not accept the lid setting")
	}
	return nil
}

// Verify checks that the active plan is still the one we changed and that
// its lid action is still "do nothing".
func (*winBackend) Verify(prev map[string]string) error {
	want, err := windows.GUIDFromString(prev["scheme"])
	if err != nil {
		return nil
	}
	active, err := activeScheme()
	if err != nil {
		return nil
	}
	if active != want {
		return ErrDrift
	}
	if ac, dc, err := readLid(active); err == nil && (ac != 0 || dc != 0) {
		return ErrDrift
	}
	return nil
}

// Restore writes the saved values back into the saved plan. With no saved
// values it does nothing: guessing would overwrite the user's own choice.
func (*winBackend) Restore(prev map[string]string) error {
	scheme, err := windows.GUIDFromString(prev["scheme"])
	if err != nil {
		return nil
	}
	ac, okAC := parseLidValue(prev["lidAC"])
	dc, okDC := parseLidValue(prev["lidDC"])
	if !okAC || !okDC {
		return nil
	}
	return writeLid(scheme, ac, dc)
}

func parseLidValue(s string) (uint32, bool) {
	v, err := strconv.Atoi(s)
	if err != nil || v < 0 || v > 3 {
		return 0, false
	}
	return uint32(v), true
}

// HoldIdle keeps a PowerRequestSystemRequired request while on. Unlike
// SetThreadExecutionState it is tied to a handle, not a thread, which suits
// Go, and it shows up in `powercfg /requests`.
func (b *winBackend) HoldIdle(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	const powerRequestSystemRequired = 1
	if on && b.request == 0 {
		reason, _ := windows.UTF16PtrFromString("Second Shift: AI agent working")
		ctx := struct {
			Version uint32
			Flags   uint32
			Reason  *uint16
			_       [16]byte // rest of the REASON_CONTEXT union
		}{Version: 0, Flags: 1 /* POWER_REQUEST_CONTEXT_SIMPLE_STRING */, Reason: reason}
		h, _, _ := procPowerCreateRequest.Call(uintptr(unsafe.Pointer(&ctx)))
		if windows.Handle(h) == windows.InvalidHandle || h == 0 {
			return
		}
		if r, _, _ := procPowerSetRequest.Call(h, powerRequestSystemRequired); r == 0 {
			windows.CloseHandle(windows.Handle(h))
			return
		}
		b.request = windows.Handle(h)
	}
	if !on && b.request != 0 {
		procPowerClearRequest.Call(uintptr(b.request), powerRequestSystemRequired)
		windows.CloseHandle(b.request)
		b.request = 0
	}
}

func (*winBackend) DisplayOff() error { return nil } // Windows turns the panel off on lid close

func (*winBackend) SetupNeeded() bool { return false }
func (*winBackend) Setup() error      { return nil }
func (*winBackend) Uninstall() error  { return nil }

func (*winBackend) Processes() ([]core.Proc, error) { return listProcesses() }

func listProcesses() ([]core.Proc, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	var procs []core.Proc
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		name := windows.UTF16ToString(e.ExeFile[:])
		pid := int(e.ProcessID)
		var cpu time.Duration
		if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, e.ProcessID); err == nil {
			var c, x, k, u windows.Filetime
			if windows.GetProcessTimes(h, &c, &x, &k, &u) == nil {
				ticks := (int64(k.HighDateTime)<<32 | int64(k.LowDateTime)) +
					(int64(u.HighDateTime)<<32 | int64(u.LowDateTime))
				cpu = time.Duration(ticks * 100) // 100-ns units
			}
			windows.CloseHandle(h)
		}
		procs = append(procs, core.Proc{PID: pid, CPU: cpu, Argv: []string{name}})
	}
	return procs, nil
}

// ---- start at login ----

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runValue = "Second Shift"

func (*winBackend) LoginItemEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runValue)
	return err == nil
}

func (*winBackend) SetLoginItem(on bool, exe string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		err := k.DeleteValue(runValue)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	return k.SetStringValue(runValue, `"`+exe+`"`)
}

func (*winBackend) Notify(title, body string) {} // the tray tooltip shows status instead

var procMessageBoxW = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")

func (*winBackend) Alert(title, body string) {
	t, _ := windows.UTF16PtrFromString(title)
	b, _ := windows.UTF16PtrFromString(body)
	const mbOK, mbIconInformation, mbTopmost = 0x0, 0x40, 0x40000
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), mbOK|mbIconInformation|mbTopmost)
}

func (*winBackend) Open(target string) error {
	if strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "http://") || strings.HasSuffix(strings.ToLower(target), ".html") {
		// Opens the default browser without a console window.
		return startDetached(exec.Command("rundll32", "url.dll,FileProtocolHandler", target))
	}
	// Settings and log files: Notepad is always there, unlike a .json handler.
	return startDetached(exec.Command("notepad.exe", target))
}
