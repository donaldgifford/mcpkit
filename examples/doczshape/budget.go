package doczshape

import (
	"sync"
	"time"
)

// Budget is the host's per-caller request budget: so many requests in each
// one-minute window, counted in process. One budget serves every surface
// that draws on it, so a caller's /mcp and REST requests share it. It is
// safe for concurrent use.
//
// Docz uses a third-party limiter. This is a stand-in with the behavior
// the comparison needs: a fixed window, a refusal and the time until the
// window ends.
type Budget struct {
	perMinute int
	now       func() time.Time

	mu      sync.Mutex
	windows map[string]*window
}

type window struct {
	start time.Time
	used  int
}

// NewBudget returns a budget of perMinute requests per caller. now is the
// clock; nil means time.Now.
func NewBudget(perMinute int, now func() time.Time) *Budget {
	if now == nil {
		now = time.Now
	}

	return &Budget{perMinute: perMinute, now: now, windows: make(map[string]*window)}
}

// Allow spends one request of key's budget. When none is left it reports
// how long until the window ends.
func (b *Budget) Allow(key string) (ok bool, retryAfter time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()
	w := b.windows[key]
	if w == nil || now.Sub(w.start) >= time.Minute {
		w = &window{start: now}
		b.windows[key] = w
	}
	if w.used >= b.perMinute {
		return false, w.start.Add(time.Minute).Sub(now)
	}
	w.used++

	return true, 0
}
