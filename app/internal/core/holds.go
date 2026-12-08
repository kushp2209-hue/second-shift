package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A Hold is a request to stay awake that expires on its own. Hooks and the
// `run` wrapper create holds; if whoever made one disappears without
// releasing it, it simply runs out.
type Hold struct {
	ID      string    `json:"id"`
	Label   string    `json:"label"` // shown in the menu, e.g. "Claude Code"
	Expires time.Time `json:"expires"`
}

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// SafeID turns any string into something usable as a file name.
func SafeID(id string) string {
	id = unsafeID.ReplaceAllString(id, "_")
	id = strings.Trim(id, ".")
	if id == "" {
		id = "hold"
	}
	if len(id) > 100 {
		id = id[:100]
	}
	return id
}

// Holds manages the hold files in <dataDir>/holds.
type Holds struct{ Dir string }

func NewHolds(dataDir string) Holds { return Holds{Dir: filepath.Join(dataDir, "holds")} }

// Put creates or renews a hold.
func (h Holds) Put(id, label string, ttl time.Duration, now time.Time) error {
	hold := Hold{ID: SafeID(id), Label: label, Expires: now.Add(ttl)}
	b, err := json.Marshal(hold)
	if err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(h.Dir, hold.ID+".json"), b, 0o644)
}

// Release removes a hold. Removing one that does not exist is not an error.
func (h Holds) Release(id string) error {
	err := os.Remove(filepath.Join(h.Dir, SafeID(id)+".json"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// Active returns the unexpired holds, oldest expiry first, and deletes
// expired or unreadable hold files.
func (h Holds) Active(now time.Time) []Hold {
	entries, err := os.ReadDir(h.Dir)
	if err != nil {
		return nil
	}
	var out []Hold
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(h.Dir, e.Name())
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var hold Hold
		if json.Unmarshal(b, &hold) != nil {
			// A half-written file can't happen (writes are atomic), so this is junk.
			os.Remove(p)
			continue
		}
		if !hold.Expires.After(now) {
			os.Remove(p)
			continue
		}
		out = append(out, hold)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Expires.Before(out[j].Expires) })
	return out
}

// Clear removes every hold.
func (h Holds) Clear() {
	entries, _ := os.ReadDir(h.Dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") {
			os.Remove(filepath.Join(h.Dir, e.Name()))
		}
	}
}
