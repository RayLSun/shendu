// Package outbox keeps Agent Events that could not be delivered because the
// local server was unreachable, and replays them in order once it is back.
// Entries are plain JSON files so a crashed or upgrading server never leaves
// a half-written database behind.
package outbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
)

// DefaultMaxEntries bounds the spool so an unreachable server cannot grow it
// without limit; the oldest entries are dropped first.
const DefaultMaxEntries = 1000

var (
	// ErrKeep leaves an entry in the box and continues with the next one.
	ErrKeep = errors.New("outbox: keep entry")
	// ErrDrop discards an entry that can never succeed and continues.
	ErrDrop = errors.New("outbox: drop entry")
)

// Entry is one undelivered event plus where it must be sent. Credentials are
// not stored; they are resolved again at replay time from the agent config.
type Entry struct {
	BaseURL   string           `json:"base_url"`
	AgentName string           `json:"agent_name"`
	Event     model.AgentEvent `json:"event"`
}

// Box is a directory of spooled entries.
type Box struct {
	dir        string
	maxEntries int
}

// Open returns the box rooted at dir. The directory is created lazily.
func Open(dir string) *Box {
	return &Box{dir: dir, maxEntries: DefaultMaxEntries}
}

// Dir is the spool directory.
func (b *Box) Dir() string { return b.dir }

// Count is the number of readable spooled entries.
func (b *Box) Count() int {
	entries, _ := b.Entries()
	return len(entries)
}

// Entries lists spooled entries oldest first. Unreadable files are skipped
// and left in place so they can be inspected rather than silently deleted.
func (b *Box) Entries() ([]Entry, error) {
	files, err := b.sortedFiles()
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(files))
	for _, path := range files {
		var entry Entry
		if err := readJSON(path, &entry); err != nil {
			continue
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// Add writes entry, dropping the oldest entries beyond the cap.
func (b *Box) Add(entry Entry) (string, error) {
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return "", fmt.Errorf("create outbox directory: %w", err)
	}
	files, err := b.sortedFiles()
	if err != nil {
		return "", err
	}
	for len(files) >= b.maxEntries {
		if err := os.Remove(files[0]); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("trim outbox: %w", err)
		}
		files = files[1:]
	}
	path := filepath.Join(b.dir, fmt.Sprintf("%020d-%s.json", stamp(entry), safeName(entry.Event.EventID)))
	if err := writeJSON(path, entry); err != nil {
		return "", err
	}
	return path, nil
}

// Flush hands entries to send oldest first. send returns nil once an entry
// is delivered (the file is removed), ErrKeep to skip it for now, ErrDrop to
// discard it, or any other error to stop and return it; the remaining entries
// stay spooled for the next attempt.
func (b *Box) Flush(send func(Entry) error) error {
	files, err := b.sortedFiles()
	if err != nil {
		return err
	}
	for _, path := range files {
		var entry Entry
		if err := readJSON(path, &entry); err != nil {
			continue
		}
		switch err := send(entry); {
		case err == nil || errors.Is(err, ErrDrop):
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove delivered entry: %w", err)
			}
		case errors.Is(err, ErrKeep):
			continue
		default:
			return err
		}
	}
	return nil
}

func (b *Box) sortedFiles() ([]string, error) {
	items, err := os.ReadDir(b.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read outbox directory: %w", err)
	}
	files := make([]string, 0, len(items))
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		files = append(files, filepath.Join(b.dir, item.Name()))
	}
	sort.Strings(files)
	return files, nil
}

// stamp orders entries by the time the event happened, not by the time it was
// spooled, so a late-arriving older event is still replayed in order.
func stamp(entry Entry) int64 {
	if !entry.Event.OccurredAt.IsZero() {
		return entry.Event.OccurredAt.UnixNano()
	}
	return time.Now().UTC().UnixNano()
}

func safeName(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		}
		if b.Len() >= 80 {
			break
		}
	}
	if b.Len() == 0 {
		return "event"
	}
	return b.String()
}

func readJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".outbox-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}
