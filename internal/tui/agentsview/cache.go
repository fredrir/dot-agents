package agentsview

// CacheStats reports how many entries or rows have rendered lines cached
// versus how many exist. Render only materializes the visible window, so the
// numbers stay bounded while the feed can grow arbitrarily large. It exists so
// tests can prove the modals stay virtualized; the app should not depend on
// the values.
type CacheStats struct {
	// Entries is the number of entries/rows currently in view.
	Entries int
	// Rendered is the number of cached rendered blocks.
	Rendered int
	// Lines is the number of rendered lines held by the cache.
	Lines int
}

// boundedCache keeps at most limit rendered blocks, evicting the oldest first.
// Rendering one frame touches only the visible window, so a small cache is
// enough to make scrolling cheap without retaining lines for every entry.
// A block is stored under a stable index and only put again after a miss; a
// hit never reorders the cache.
type boundedCache[V any] struct {
	data  map[int]V
	order []int
}

func (c *boundedCache[V]) get(key int) (V, bool) {
	if c.data == nil {
		var zero V
		return zero, false
	}
	value, ok := c.data[key]
	return value, ok
}

func (c *boundedCache[V]) put(key int, value V, limit int) {
	if limit < 1 {
		limit = 1
	}
	if c.data == nil {
		c.data = make(map[int]V, min(limit, 64))
	}
	if _, exists := c.data[key]; exists {
		c.data[key] = value
		return
	}
	c.data[key] = value
	c.order = append(c.order, key)
	// Every live key has exactly one order entry, so this evicts down to the
	// limit and keeps the backing array proportional to the window.
	for len(c.data) > limit {
		old := c.order[0]
		c.order = c.order[1:]
		delete(c.data, old)
	}
}

func (c *boundedCache[V]) reset() {
	c.data = nil
	c.order = nil
}

func (c *boundedCache[V]) len() int {
	if c.data == nil {
		return 0
	}
	return len(c.data)
}
