package streamproxy

import (
	"sync"
	"time"
)

// redirectCache remembers where a provider URL ended up after its redirects.
//
// Panels authenticate on the first hop (user/password in the path) and send
// the player to an edge server. A player that refreshes a live playlist every
// few seconds would re-authenticate every time, and each login can occupy one
// of the account's few connection slots. Reusing the resolved edge URL keeps
// it to a single login per viewing session.
type redirectCache struct {
	mu  sync.Mutex
	ttl time.Duration
	max int
	now func() time.Time
	m   map[string]redirectEntry
}

type redirectEntry struct {
	final   string
	expires time.Time
}

func newRedirectCache(ttl time.Duration, max int) *redirectCache {
	return &redirectCache{ttl: ttl, max: max, now: time.Now, m: make(map[string]redirectEntry)}
}

// get returns the resolved URL for origin, if still fresh.
func (c *redirectCache) get(origin string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[origin]
	if !ok || !c.now().Before(e.expires) {
		delete(c.m, origin)
		return "", false
	}
	return e.final, true
}

// put stores the resolved URL, evicting expired (then arbitrary) entries when full.
func (c *redirectCache) put(origin, final string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= c.max {
		now := c.now()
		for k, e := range c.m {
			if !now.Before(e.expires) {
				delete(c.m, k)
			}
		}
		for k := range c.m {
			if len(c.m) < c.max {
				break
			}
			delete(c.m, k)
		}
	}
	c.m[origin] = redirectEntry{final: final, expires: c.now().Add(c.ttl)}
}

// drop forgets origin, used when its cached destination stopped working.
func (c *redirectCache) drop(origin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, origin)
}
