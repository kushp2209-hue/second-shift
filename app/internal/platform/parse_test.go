package platform

import (
	"testing"
	"time"
)

func TestParsePmsetBatt(t *testing.T) {
	cases := []struct {
		name, out string
		hasBatt   bool
		pct       int
		onAC      bool
	}{
		{"battery", "Now drawing from 'Battery Power'\n -InternalBattery-0 (id=4653155)\t87%; discharging; 6:21 remaining present: true\n", true, 87, false},
		{"charging", "Now drawing from 'AC Power'\n -InternalBattery-0 (id=4653155)\t42%; charging; 1:10 remaining present: true\n", true, 42, true},
		{"full", "Now drawing from 'AC Power'\n -InternalBattery-0 (id=1)\t100%; charged; 0:00 remaining present: true\n", true, 100, true},
		{"desktop", "Now drawing from 'AC Power'\n", false, -1, true},
		{"garbage", "", false, -1, true},
	}
	for _, c := range cases {
		got := ParsePmsetBatt(c.out)
		if got.HasBattery != c.hasBatt || got.Percent != c.pct || got.OnAC != c.onAC {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestParseSleepDisabled(t *testing.T) {
	out := "System-wide power settings:\n SleepDisabled\t\t1\nCurrently in use:\n standby              1\n sleep                1\n"
	if v, ok := ParseSleepDisabled(out); !ok || v != "1" {
		t.Fatalf("got %q %v", v, ok)
	}
	if v, ok := ParseSleepDisabled(" SleepDisabled  0\n"); !ok || v != "0" {
		t.Fatalf("got %q %v", v, ok)
	}
	if _, ok := ParseSleepDisabled("Currently in use:\n sleep 1\n"); ok {
		t.Fatal("found a value that isn't there")
	}
}

func TestParseCPUTime(t *testing.T) {
	cases := map[string]time.Duration{
		"0:00.03":    30 * time.Millisecond,
		"1:23.45":    83*time.Second + 450*time.Millisecond,
		"125:30.12":  125*time.Minute + 30*time.Second + 120*time.Millisecond,
		"01:02:03":   time.Hour + 2*time.Minute + 3*time.Second,
		"2-01:00:00": 49 * time.Hour,
	}
	for in, want := range cases {
		got, ok := ParseCPUTime(in)
		if !ok || (got-want).Abs() > time.Millisecond {
			t.Errorf("%q: %v %v want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "abc", "1:2:3:4", "x-1:00"} {
		if _, ok := ParseCPUTime(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestParsePs(t *testing.T) {
	out := "    1   0:12.34 /sbin/launchd\n 4242   1:02.50 node /usr/local/bin/codex exec \"fix it\"\nbad line\n"
	p := ParsePs(out)
	if len(p) != 2 || p[1].PID != 4242 || p[1].Argv[1] != "/usr/local/bin/codex" || p[1].CPU != 62500*time.Millisecond {
		t.Fatalf("%+v", p)
	}
}
