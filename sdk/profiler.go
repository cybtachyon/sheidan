package sdk

import (
	"sort"
	"sync"
	"time"

	"github.com/grafana/sobek"
)

// Stats is one system's accumulated invocation record. It is safe to
// JSON-encode directly: the debug route in TASK-011 serves
// Snapshot() output as-is.
type Stats struct {
	// Name is the system (JS function) name.
	Name string `json:"name"`
	// Calls is the number of recorded invocations.
	Calls int64 `json:"calls"`
	// Errors is the number of invocations that returned an error.
	Errors int64 `json:"errors"`
	// Total is the cumulative invocation duration.
	Total time.Duration `json:"totalNs"`
	// Max is the longest single invocation.
	Max time.Duration `json:"maxNs"`
	// Last is the most recent invocation duration.
	Last time.Duration `json:"lastNs"`
}

// Avg returns the mean invocation duration, or zero when no calls
// have been recorded.
func (s Stats) Avg() time.Duration {
	if s.Calls == 0 {
		return 0
	}
	return s.Total / time.Duration(s.Calls)
}

// Hot reports whether s exceeds any enabled criterion of t. A zero
// criterion is disabled.
func (s Stats) Hot(t HotThreshold) bool {
	if t.MaxDuration > 0 && s.Max > t.MaxDuration {
		return true
	}
	if t.MaxTotal > 0 && s.Total > t.MaxTotal {
		return true
	}
	if t.MaxCalls > 0 && s.Calls > t.MaxCalls {
		return true
	}
	return false
}

// HotThreshold flags systems worth promoting to Go accelerators. Set
// only the criteria that matter; zero disables a criterion.
type HotThreshold struct {
	// MaxDuration flags systems whose longest call exceeded it.
	MaxDuration time.Duration
	// MaxTotal flags systems whose cumulative duration exceeded it.
	MaxTotal time.Duration
	// MaxCalls flags systems invoked more than this many times.
	MaxCalls int64
}

// Profiler records per-system call counts and durations for
// sobek.Callable invocations. It is safe for concurrent use and is
// the data source for the debug route in TASK-011.
type Profiler struct {
	mu      sync.Mutex
	entries map[string]*Stats
}

// NewProfiler returns an empty Profiler.
func NewProfiler() *Profiler {
	return &Profiler{entries: make(map[string]*Stats)}
}

// Record accumulates one invocation of name. A non-nil err counts as
// an error but still records the duration.
func (p *Profiler) Record(name string, d time.Duration, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.entries[name]
	if !ok {
		s = &Stats{Name: name}
		p.entries[name] = s
	}
	s.Calls++
	if err != nil {
		s.Errors++
	}
	s.Total += d
	s.Last = d
	if d > s.Max {
		s.Max = d
	}
}

// Wrap times fn, records it under name, and returns fn's result.
// Errors from fn are recorded and returned unchanged.
func (p *Profiler) Wrap(name string, fn func() (sobek.Value, error)) (sobek.Value, error) {
	start := time.Now()
	v, err := fn()
	p.Record(name, time.Since(start), err)
	return v, err
}

// Snapshot returns a copy of all recorded stats sorted by name. The
// returned slice is independent of the profiler; mutating it does
// not affect recorded data.
func (p *Profiler) Snapshot() []Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Stats, 0, len(p.entries))
	for _, s := range p.entries {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Stats returns the recorded stats for name, or ok false when name
// has never been recorded.
func (p *Profiler) Stats(name string) (Stats, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.entries[name]
	if !ok {
		return Stats{}, false
	}
	return *s, true
}

// Hot returns the snapshot entries exceeding any enabled criterion of
// t, sorted by cumulative duration descending (then name) so the
// most expensive systems surface first.
func (p *Profiler) Hot(t HotThreshold) []Stats {
	var out []Stats
	for _, s := range p.Snapshot() {
		if s.Hot(t) {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Reset clears all recorded stats.
func (p *Profiler) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = make(map[string]*Stats)
}
