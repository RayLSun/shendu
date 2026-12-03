package outbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
)

func entry(id string, at time.Time) Entry {
	return Entry{BaseURL: "http://127.0.0.1:1", AgentName: "codex", Event: model.AgentEvent{
		EventID: id, EventType: model.AgentEventCheckpoint, OccurredAt: at,
	}}
}

func TestFlushReplaysOldestFirstAndRemovesDelivered(t *testing.T) {
	box := Open(filepath.Join(t.TempDir(), "outbox"))
	base := time.Now().UTC()
	for _, item := range []struct {
		id string
		ai int
	}{{"c", 3}, {"a", 1}, {"b", 2}} {
		if _, err := box.Add(entry(item.id, base.Add(time.Duration(item.ai)*time.Second))); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	err := box.Flush(func(e Entry) error { got = append(got, e.Event.EventID); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("replay order = %v, want [a b c]", got)
	}
	if box.Count() != 0 {
		t.Fatalf("delivered entries left behind: %d", box.Count())
	}
}

func TestFlushStopsAtFailureAndKeepsRemainder(t *testing.T) {
	box := Open(filepath.Join(t.TempDir(), "outbox"))
	now := time.Now().UTC()
	for _, id := range []string{"a", "b", "c"} {
		if _, err := box.Add(entry(id, now)); err != nil {
			t.Fatal(err)
		}
	}
	boom := errors.New("connection refused")
	err := box.Flush(func(e Entry) error {
		if e.Event.EventID == "b" {
			return boom
		}
		return nil
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Flush error = %v, want boom", err)
	}
	entries, _ := box.Entries()
	if len(entries) != 2 || entries[0].Event.EventID != "b" || entries[1].Event.EventID != "c" {
		t.Fatalf("remaining entries = %+v, want [b c]", entries)
	}
}

func TestFlushKeepAndDrop(t *testing.T) {
	box := Open(filepath.Join(t.TempDir(), "outbox"))
	now := time.Now().UTC()
	for _, id := range []string{"keep", "drop", "ok"} {
		if _, err := box.Add(entry(id, now)); err != nil {
			t.Fatal(err)
		}
	}
	err := box.Flush(func(e Entry) error {
		switch e.Event.EventID {
		case "keep":
			return ErrKeep
		case "drop":
			return ErrDrop
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := box.Entries()
	if len(entries) != 1 || entries[0].Event.EventID != "keep" {
		t.Fatalf("entries after flush = %+v, want [keep]", entries)
	}
}

func TestAddDropsOldestBeyondCap(t *testing.T) {
	box := Open(filepath.Join(t.TempDir(), "outbox"))
	box.maxEntries = 2
	now := time.Now().UTC()
	for _, id := range []string{"a", "b", "c"} {
		if _, err := box.Add(entry(id, now)); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := box.Entries()
	if len(entries) != 2 || entries[0].Event.EventID != "b" || entries[1].Event.EventID != "c" {
		t.Fatalf("entries = %+v, want [b c]", entries)
	}
}

func TestCorruptEntryIsSkippedNotDeleted(t *testing.T) {
	box := Open(filepath.Join(t.TempDir(), "outbox"))
	if _, err := box.Add(entry("good", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(box.Dir(), "00000000000000000000-bad.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := box.Flush(func(Entry) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if box.Count() != 0 {
		t.Fatalf("good entry not delivered")
	}
	if _, err := os.Stat(filepath.Join(box.Dir(), "00000000000000000000-bad.json")); err != nil {
		t.Fatalf("corrupt entry should be left for inspection: %v", err)
	}
}
