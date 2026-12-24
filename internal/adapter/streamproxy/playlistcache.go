package streamproxy

import (
	"sync"
	"time"
)

// playlistCache stores the last valid rewritten HLS manifest per channel URL
// for a short window so transient upstream glitches do not immediately drop playback.
type playlistCache struct {
	mu  sync.Mutex
	ttl time.Duration
	max int
	now func() time.Time
	m   map[string]playlistEntry
}

type playlistEntry struct {
	body    string
	expires time.Time
}

func newPlaylistCache(ttl time.Duration, max int) *playlistCache {
	return &playlistCache{
		ttl: ttl,
		max: max,
		now: time.Now,
		m:   make(map[string]playlistEntry),
	}
}

func (c *playlistCache) get(origin string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[origin]
	if !ok || !c.now().Before(e.expires) {
		delete(c.m, origin)
		return "", false
	}
	return e.body, true
}

func (c *playlistCache) put(origin, body string) {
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
	c.m[origin] = playlistEntry{body: body, expires: c.now().Add(c.ttl)}
}
