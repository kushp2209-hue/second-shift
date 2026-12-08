package core

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// An Event is something worth telling the person about on their phone.
// Hooks (short-lived processes) queue events as files; the app sends them.
type Event struct {
	Kind  string    `json:"kind"` // "waiting", "done", "stopped", "test"
	Title string    `json:"title"`
	Body  string    `json:"body"`
	At    time.Time `json:"at"`
}

// Events is the queue folder <dataDir>/events.
type Events struct{ Dir string }

func NewEvents(dataDir string) Events { return Events{Dir: filepath.Join(dataDir, "events")} }

// Add queues an event.
func (q Events) Add(ev Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%020d-%s.json", ev.At.UnixNano(), randomString(6))
	return WriteFileAtomic(filepath.Join(q.Dir, name), b, 0o644)
}

// Drain returns queued events, oldest first, and removes them. Events older
// than maxAge are dropped: a stale "Claude needs you" helps nobody.
func (q Events) Drain(now time.Time, maxAge time.Duration) []Event {
	entries, err := os.ReadDir(q.Dir)
	if err != nil {
		return nil
	}
	var out []Event
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(q.Dir, e.Name())
		b, err := os.ReadFile(p)
		os.Remove(p)
		if err != nil {
			continue
		}
		var ev Event
		if json.Unmarshal(b, &ev) != nil || now.Sub(ev.At) > maxAge {
			continue
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

const topicAlphabet = "abcdefghijkmnpqrstuvwxyz23456789" // no look-alikes

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = topicAlphabet[int(b[i])%len(topicAlphabet)]
	}
	return string(b)
}

// NewTopic makes an ntfy topic name nobody can guess (about 120 bits).
// ntfy topics are not listed anywhere, but anyone who knows the name can
// read its messages, so it must be long and random.
func NewTopic() string { return "secondshift-" + randomString(24) }

// WaitingEvent is the phone message for a Claude Code notification that
// means "Claude is waiting for you", or ok=false for other types.
// stayAwake is how long the computer stays awake for an answer (0: it may
// sleep once nothing else is running).
func WaitingEvent(notificationType string, stayAwake time.Duration, now time.Time) (Event, bool) {
	var body string
	switch notificationType {
	case "permission_prompt":
		body = "Claude Code needs your permission to continue."
	case "idle_prompt":
		body = "Claude Code is waiting for your reply."
	case "elicitation_dialog", "elicitation_url_dialog":
		body = "Claude Code has a question for you."
	case "agent_needs_input":
		body = "Claude Code needs your input."
	default:
		return Event{}, false
	}
	if stayAwake > 0 {
		body += fmt.Sprintf(" Your laptop stays awake for %d more minutes so you can answer.", int(stayAwake.Minutes()))
	} else {
		body += " If nothing else is running, your laptop will go to sleep soon."
	}
	return Event{Kind: "waiting", Title: "Claude Code is waiting", Body: body, At: now}, true
}
