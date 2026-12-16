package proc

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const DefaultLogCapacity = 1000

type LogEntry struct {
	ID         uint64    `json:"id"`
	Generation int       `json:"generation"`
	Stream     string    `json:"stream"` // stdout, stderr
	Level      string    `json:"level"`  // info, warn, error
	Text       string    `json:"text"`
	Timestamp  time.Time `json:"timestamp"`
}

type LogQueryOptions struct {
	ErrorsOnly   bool
	Stream       string // "", "stdout", "stderr"
	SinceRestart bool
	Generation   int
	Limit        int
	Clear        bool
}

type LogBuffer struct {
	capacity int
	mu       sync.RWMutex
	entries  []LogEntry
	seq      atomic.Uint64
}

func NewLogBuffer(capacity int) *LogBuffer {
	if capacity <= 0 {
		capacity = DefaultLogCapacity
	}
	return &LogBuffer{
		capacity: capacity,
		entries:  make([]LogEntry, 0, capacity),
	}
}

func (b *LogBuffer) Add(generation int, stream, text string) {
	entry := LogEntry{
		ID:         b.seq.Add(1),
		Generation: generation,
		Stream:     stream,
		Level:      ClassifyLogLevel(text),
		Text:       text,
		Timestamp:  time.Now().UTC(),
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = append(b.entries, entry)
	if len(b.entries) > b.capacity {
		b.entries = b.entries[len(b.entries)-b.capacity:]
	}
}

func (b *LogBuffer) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = b.entries[:0]
}

func (b *LogBuffer) Counts() (total int, errors int) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	total = len(b.entries)
	for _, e := range b.entries {
		if e.Level == "error" {
			errors++
		}
	}
	return total, errors
}

func (b *LogBuffer) Query(opts LogQueryOptions) []LogEntry {
	b.mu.RLock()
	src := make([]LogEntry, len(b.entries))
	copy(src, b.entries)
	b.mu.RUnlock()

	streamFilter := strings.ToLower(strings.TrimSpace(opts.Stream))
	filtered := make([]LogEntry, 0, len(src))
	for _, e := range src {
		if opts.SinceRestart && opts.Generation > 0 && e.Generation != opts.Generation {
			continue
		}
		if opts.ErrorsOnly && e.Level != "error" {
			continue
		}
		if streamFilter != "" && e.Stream != streamFilter {
			continue
		}
		filtered = append(filtered, e)
	}

	if opts.Limit > 0 && len(filtered) > opts.Limit {
		filtered = filtered[len(filtered)-opts.Limit:]
	}

	if opts.Clear {
		b.Clear()
	}
	return filtered
}

var errorKeywords = []string{
	"error",
	"panic:",
	"fatal",
	"exception",
	"traceback",
	"syntaxerror",
	"typeerror",
	"referenceerror",
	"eaddrinuse",
	"enoent",
	"failed",
	"status 500",
	"err!",
	"segfault",
	"cannot find",
	"undefined:",
}

var warnKeywords = []string{
	"warn",
	"warning",
	"deprecated",
}

func ClassifyLogLevel(text string) string {
	lower := strings.ToLower(text)
	for _, kw := range errorKeywords {
		if strings.Contains(lower, kw) {
			return "error"
		}
	}
	for _, kw := range warnKeywords {
		if strings.Contains(lower, kw) {
			return "warn"
		}
	}
	return "info"
}
