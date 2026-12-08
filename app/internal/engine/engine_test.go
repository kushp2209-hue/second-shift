package engine

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"secondshift/internal/core"
	"secondshift/internal/platform"
)

type rig struct {
	t   *testing.T
	dir string
	osf string
	e   *Engine
}

func newRig(t *testing.T, initial platform.FakeOS) *rig {
	dir := t.TempDir()
	osf := filepath.Join(dir, "fake-os.json")
	b, _ := json.Marshal(initial)
	os.WriteFile(osf, b, 0o644)
	cfg := core.DefaultConfig()
	cfg.GraceSeconds = 0
	cfg.WatchProcesses = false
	core.SaveConfig(dir, cfg)
	e := New(dir, platform.NewFake(osf))
	return &rig{t: t, dir: dir, osf: osf, e: e}
}

func (r *rig) os() platform.FakeOS {
	var s platform.FakeOS
	b, err := os.ReadFile(r.osf)
	if err != nil {
		r.t.Fatal(err)
	}
	json.Unmarshal(b, &s)
	return s
}

func (r *rig) setOS(fn func(*platform.FakeOS)) {
	s := r.os()
	fn(&s)
	b, _ := json.Marshal(s)
	os.WriteFile(r.osf, b, 0o644)
}

func (r *rig) hold()                   { core.NewHolds(r.dir).Put("claude-s1", "Claude Code", time.Hour, time.Now()) }
func (r *rig) release()                { core.NewHolds(r.dir).Release("claude-s1") }
func (r *rig) state() core.EngageState { s, _ := core.LoadState(r.dir); return s }

func defaultOS() platform.FakeOS {
	return platform.FakeOS{SleepDisabled: "0", HasBattery: true, Percent: 80, OnAC: true, SetupDone: true}
}

func TestEngageAndRestore(t *testing.T) {
	r := newRig(t, defaultOS())
	r.e.Tick()
	if r.os().SleepDisabled != "0" || r.e.Status().Awake {
		t.Fatal("engaged with nothing to do")
	}
	r.hold()
	r.e.Tick()
	if r.os().SleepDisabled != "1" || !r.state().Engaged || !r.e.Status().Awake || !r.os().IdleHeld {
		t.Fatalf("not engaged: %+v %+v", r.os(), r.e.Status())
	}
	r.e.Tick() // stays engaged without re-engaging
	if r.os().Engages != 1 {
		t.Fatalf("engaged %d times", r.os().Engages)
	}
	r.release()
	r.e.Tick()
	if r.os().SleepDisabled != "0" || r.state().Engaged || r.os().IdleHeld {
		t.Fatalf("not restored: %+v", r.os())
	}
}

func TestKeepsUsersOwnSetting(t *testing.T) {
	o := defaultOS()
	o.SleepDisabled = "1" // the user had already disabled sleep themselves
	r := newRig(t, o)
	r.hold()
	r.e.Tick()
	r.release()
	r.e.Tick()
	if r.os().SleepDisabled != "1" {
		t.Fatal("overwrote the user's own setting")
	}
}

func TestRecoverStale(t *testing.T) {
	o := defaultOS()
	o.SleepDisabled = "1"
	r := newRig(t, o)
	core.SaveState(r.dir, core.EngageState{Engaged: true, Previous: map[string]string{"sleepDisabled": "0"}})
	r.e.RecoverStale()
	if r.os().SleepDisabled != "0" || r.state().Engaged {
		t.Fatal("stale engage not recovered")
	}
	// Engaged state with no previous values (crash between the two writes):
	// restore to the normal default.
	r.setOS(func(s *platform.FakeOS) { s.SleepDisabled = "1" })
	core.SaveState(r.dir, core.EngageState{Engaged: true})
	r.e.RecoverStale()
	if r.os().SleepDisabled != "0" {
		t.Fatal("did not restore to default")
	}
}

func TestSetupNeeded(t *testing.T) {
	o := defaultOS()
	o.SetupDone = false
	r := newRig(t, o)
	r.hold()
	r.e.Tick()
	st := r.e.Status()
	if !st.SetupNeeded || st.Awake || r.state().Engaged || r.os().SleepDisabled != "0" {
		t.Fatalf("setup needed: %+v", st)
	}
}

func TestEngageFailureLeavesNoState(t *testing.T) {
	o := defaultOS()
	o.FailEngage = true
	r := newRig(t, o)
	r.hold()
	r.e.Tick()
	if r.state().Engaged || r.e.Status().Error == "" {
		t.Fatalf("failure: %+v", r.e.Status())
	}
}

func TestLowBatteryRestoresSleep(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	r.setOS(func(s *platform.FakeOS) { s.OnAC = false; s.Percent = 20 })
	r.e.Tick()
	if r.os().SleepDisabled != "0" || r.e.Status().Blocked == "" {
		t.Fatalf("low battery: %+v %+v", r.os(), r.e.Status())
	}
}

func TestHeatRestoresSleep(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	r.setOS(func(s *platform.FakeOS) { s.Thermal = int(core.ThermalCritical) })
	r.e.Tick()
	if r.os().SleepDisabled != "0" {
		t.Fatal("still engaged while critical")
	}
}

func TestDisplayOffOncePerLidClose(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	r.e.Tick()
	r.e.Tick()
	if n := r.os().DisplayOffs; n != 1 {
		t.Fatalf("display off %d times", n)
	}
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = false })
	r.e.Tick()
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	r.e.Tick()
	if n := r.os().DisplayOffs; n != 2 {
		t.Fatalf("display off %d times after second close", n)
	}
}

func TestNoticesOutsideRestore(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	// The watchdog (or `secondshift restore`) put sleep back.
	r.setOS(func(s *platform.FakeOS) { s.SleepDisabled = "0" })
	core.SaveState(r.dir, core.EngageState{})
	r.e.Tick() // notices, then re-engages because the hold is still there
	if r.os().SleepDisabled != "1" || !r.state().Engaged || r.os().Engages != 2 {
		t.Fatalf("did not re-engage: %+v", r.os())
	}
}

func TestModeOffAndTimer(t *testing.T) {
	r := newRig(t, defaultOS())
	r.e.StartTimer(time.Hour)
	if r.os().SleepDisabled != "1" {
		t.Fatal("timer did not engage")
	}
	r.e.SetMode(core.ModeOff)
	if r.os().SleepDisabled != "0" {
		t.Fatal("off did not restore")
	}
	// Settings persist.
	cfg, _ := core.LoadConfig(r.dir)
	if cfg.Mode != core.ModeOff {
		t.Fatalf("mode not saved: %s", cfg.Mode)
	}
}

func TestTimerExpiresBackToAuto(t *testing.T) {
	r := newRig(t, defaultOS())
	cfg := r.e.Config()
	cfg.Mode = core.ModeTimer
	cfg.TimerUntil = time.Now().Add(-time.Second)
	core.SaveConfig(r.dir, cfg)
	// Make sure the engine sees a new modification time.
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(r.dir, "settings.json"), future, future)
	r.e.Tick()
	if r.e.Config().Mode != core.ModeAuto {
		t.Fatalf("mode %s", r.e.Config().Mode)
	}
}

func TestShutdownRestores(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	r.e.Shutdown()
	if r.os().SleepDisabled != "0" || r.state().Engaged {
		t.Fatal("shutdown did not restore")
	}
	if _, err := os.Stat(filepath.Join(r.dir, "heartbeat")); err == nil {
		t.Fatal("heartbeat left behind")
	}
}

func TestStatusFileWritten(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	b, err := os.ReadFile(filepath.Join(r.dir, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	json.Unmarshal(b, &st)
	if !st.Awake || len(st.Holds) != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestStaleStateKeepsOriginalPrevious(t *testing.T) {
	// A previous run engaged (original 0) and restoring failed; the OS is
	// still at 1. Re-engaging must keep 0 as the value to restore.
	o := defaultOS()
	o.SleepDisabled = "1"
	r := newRig(t, o)
	core.SaveState(r.dir, core.EngageState{Engaged: true, Previous: map[string]string{"sleepDisabled": "0"}})
	r.hold()
	r.e.Tick()
	if p := r.state().Previous["sleepDisabled"]; p != "0" {
		t.Fatalf("previous became %q", p)
	}
	r.release()
	r.e.Tick()
	if r.os().SleepDisabled != "0" {
		t.Fatal("not restored to the original")
	}
}

func TestDriftIsReapplied(t *testing.T) {
	r := newRig(t, defaultOS())
	r.hold()
	r.e.Tick()
	r.setOS(func(s *platform.FakeOS) { s.SleepDisabled = "0" }) // changed behind our back
	r.e.Tick()
	if r.os().SleepDisabled != "1" || r.os().Engages != 2 {
		t.Fatalf("drift not fixed: %+v", r.os())
	}
	if p := r.state().Previous["sleepDisabled"]; p != "0" {
		t.Fatalf("previous %q", p)
	}
}

type sent struct{ topic, kind, title, body string }

func phoneRig(t *testing.T) (*rig, *[]sent) {
	r := newRig(t, defaultOS())
	var got []sent
	var mu sync.Mutex
	t.Cleanup(func() { r.e.FlushNotifications(2 * time.Second) })
	r.e.Send = func(server, topic string, ev core.Event) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, sent{topic, ev.Kind, ev.Title, ev.Body})
		return nil
	}
	return r, &got
}

func TestPhoneSetupSendsTestAndWritesPage(t *testing.T) {
	r, got := phoneRig(t)
	page, err := r.e.SetPhoneNotify(true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(page)
	topic := r.e.Config().NtfyTopic
	if len(topic) < 30 || !strings.Contains(string(b), topic) || !strings.Contains(string(b), "data:image/png;base64,") {
		t.Fatalf("topic %q / page", topic)
	}
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 1 || (*got)[0].kind != "test" || (*got)[0].topic != topic {
		t.Fatalf("test message: %+v", *got)
	}
	// Saved, and the same topic is reused next time.
	r.e.SetPhoneNotify(false)
	r.e.SetPhoneNotify(true)
	if r.e.Config().NtfyTopic != topic {
		t.Fatal("topic changed")
	}
}

func TestPhoneDoneOnlyWhenLidClosed(t *testing.T) {
	r, got := phoneRig(t)
	r.e.SetPhoneNotify(true)
	r.e.FlushNotifications(2 * time.Second)
	*got = nil
	r.hold()
	r.e.Tick()
	r.e.engagedAt = time.Now().Add(-75 * time.Minute)
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	r.release()
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 1 || (*got)[0].kind != "done" || !strings.Contains((*got)[0].body, "1h 15m") {
		t.Fatalf("done: %+v", *got)
	}
	// Lid open: no message.
	*got = nil
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = false })
	r.hold()
	r.e.Tick()
	r.e.engagedAt = time.Now().Add(-10 * time.Minute)
	r.release()
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 0 {
		t.Fatalf("sent with lid open: %+v", *got)
	}
}

func TestPhoneShortSessionsAreQuiet(t *testing.T) {
	r, got := phoneRig(t)
	r.e.SetPhoneNotify(true)
	r.e.FlushNotifications(2 * time.Second)
	*got = nil
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	r.hold()
	r.e.Tick()
	r.release()
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 0 {
		t.Fatalf("short session notified: %+v", *got)
	}
}

func TestPhoneStoppedForBattery(t *testing.T) {
	r, got := phoneRig(t)
	r.e.SetPhoneNotify(true)
	r.e.FlushNotifications(2 * time.Second)
	*got = nil
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	r.hold()
	r.e.Tick()
	r.setOS(func(s *platform.FakeOS) { s.OnAC = false; s.Percent = 20 })
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 1 || (*got)[0].kind != "stopped" || !strings.Contains((*got)[0].body, "battery at 20%") {
		t.Fatalf("stopped: %+v", *got)
	}
}

func TestPhoneWaitingEventFromQueue(t *testing.T) {
	r, got := phoneRig(t)
	r.e.SetPhoneNotify(true)
	r.e.FlushNotifications(2 * time.Second)
	*got = nil
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	ev, ok := core.WaitingEvent("permission_prompt", 0, time.Now())
	if !ok {
		t.Fatal("no event")
	}
	core.NewEvents(r.dir).Add(ev)
	old, _ := core.WaitingEvent("idle_prompt", 0, time.Now().Add(-time.Hour))
	core.NewEvents(r.dir).Add(old) // stale: dropped
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 1 || !strings.Contains((*got)[0].body, "permission") {
		t.Fatalf("waiting: %+v", *got)
	}
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 1 {
		t.Fatal("event sent twice")
	}
}

func TestPhoneOffSendsNothing(t *testing.T) {
	r, got := phoneRig(t)
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	ev, _ := core.WaitingEvent("permission_prompt", 0, time.Now())
	core.NewEvents(r.dir).Add(ev)
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 0 {
		t.Fatalf("sent while off: %+v", *got)
	}
}

func TestNtfySendWireFormat(t *testing.T) {
	var gotPath, gotTitle, gotBody, gotTags string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		gotPath, gotTitle, gotTags = req.URL.Path, req.Header.Get("Title"), req.Header.Get("Tags")
		b, _ := io.ReadAll(req.Body)
		gotBody = string(b)
	}))
	defer srv.Close()
	err := NtfySend(srv.URL+"/", "secondshift-abc", core.Event{Kind: "done", Title: "Agents finished", Body: "hello"})
	if err != nil || gotPath != "/secondshift-abc" || gotTitle != "Agents finished" || gotBody != "hello" || gotTags != "white_check_mark" {
		t.Fatalf("%v %q %q %q %q", err, gotPath, gotTitle, gotBody, gotTags)
	}
}

func TestPhoneNoFinishedAfterQuestion(t *testing.T) {
	r, got := phoneRig(t)
	r.e.SetPhoneNotify(true)
	r.e.FlushNotifications(2 * time.Second)
	*got = nil
	r.setOS(func(s *platform.FakeOS) { s.LidClosed = true })
	r.hold()
	r.e.Tick()
	r.e.engagedAt = time.Now().Add(-30 * time.Minute)
	ev, _ := core.WaitingEvent("permission_prompt", 0, time.Now())
	core.NewEvents(r.dir).Add(ev)
	r.release()
	r.e.Tick()
	r.e.FlushNotifications(2 * time.Second)
	if len(*got) != 1 || (*got)[0].kind != "waiting" {
		t.Fatalf("want only the question, got %+v", *got)
	}
}
