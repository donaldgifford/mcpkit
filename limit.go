package mcpkit

import (
	"math"
	"net/http"
	"strconv"
	"time"
)

// Limiter is a request budget the host owns. mcpkit ships no
// implementation: the point is to charge MCP requests to the budget the
// host's other APIs already use.
//
// Implementations must be safe for concurrent use.
type Limiter interface {
	// Allow reports whether r may proceed. When it may not, retryAfter is
	// how long the caller should wait before trying again; zero means the
	// limiter cannot say.
	Allow(r *http.Request) (ok bool, retryAfter time.Duration)
}

// LimiterFunc adapts a function to a [Limiter].
type LimiterFunc func(r *http.Request) (ok bool, retryAfter time.Duration)

// Allow calls f.
func (f LimiterFunc) Allow(r *http.Request) (ok bool, retryAfter time.Duration) { return f(r) }

// limit refuses a request the limiter turns away with 429 and, when the
// limiter gave one, the time to wait.
func limit(limiter Limiter, next http.Handler) http.Handler {
	if limiter == nil {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok, retryAfter := limiter.Allow(r)
		if ok {
			next.ServeHTTP(w, r)

			return
		}
		if retryAfter > 0 {
			// Retry-After is whole seconds. Round up so a client that
			// obeys it is not refused again.
			w.Header().Set("Retry-After", strconv.FormatInt(int64(math.Ceil(retryAfter.Seconds())), 10))
		}
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
	})
}
