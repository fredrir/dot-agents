package agentsview

type CacheStats struct {
	Entries int
	Rendered int
	Lines int
}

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
