package input

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	// completionScanLimit bounds how many directory entries are inspected and
	// stored for one directory. Huge directories never block typing and the
	// cache stays small no matter what happens on disk.
	completionScanLimit = 512
	// completionCacheTTL is how long a directory listing is served from memory
	// before it is read again.
	completionCacheTTL = 2 * time.Second
	// completionCacheDirs bounds how many directory listings are kept.
	completionCacheDirs = 16
)

// cachedEntry is one directory entry in compact form. Symlinks are classified
// lazily: only a link whose name matches the typed prefix is ever stat'ed, and
// its kind is remembered for the life of the cache entry.
type cachedEntry struct {
	name      string
	isDir     bool
	isSymlink bool
	resolved  bool
}

// dir reports whether the entry is a directory. It resolves symlinks once.
func (e *cachedEntry) dir(parent string) bool {
	if e.isDir || !e.isSymlink {
		return e.isDir
	}
	if !e.resolved {
		info, err := os.Stat(filepath.Join(parent, e.name))
		e.resolved = true
		e.isDir = err == nil && info.IsDir()
	}
	return e.isDir
}

// cachedDir is a directory listing, the time it was read and the error of a
// failed read. Errors are cached for one TTL so a permission problem is not
// retried on every keystroke.
type cachedDir struct {
	entries []cachedEntry
	err     error
	fetched time.Time
}

// completionMemo remembers the last completion query. Cursor movement, hint
// rendering and repeated cycling therefore scan nothing at all.
type completionMemo struct {
	valid    bool
	at       time.Time
	cwd      string
	token    string
	matches  []Completion
	pathLike bool
}

// dirCache is the bounded TTL cache behind path completion. It is owned by one
// Model; the composer is single-goroutine, and copies of Model share the same
// cache.
type dirCache struct {
	now   func() time.Time
	ttl   time.Duration
	dirs  map[string]*cachedDir
	order []string
	last  completionMemo
}

func newDirCache() *dirCache {
	return &dirCache{
		now:  time.Now,
		ttl:  completionCacheTTL,
		dirs: make(map[string]*cachedDir, completionCacheDirs),
	}
}

// entries returns the listing for dir, reading it only when the cache is empty
// or the entry has expired. The returned slice is shared with the cache, so
// callers must not append to it; updating cachedEntry in place is fine.
func (c *dirCache) entries(dir string) ([]cachedEntry, error) {
	if cached, ok := c.get(dir); ok {
		return cached.entries, cached.err
	}
	raw, err := readDirLimited(dir, completionScanLimit)
	var entries []cachedEntry
	if len(raw) > 0 {
		entries = make([]cachedEntry, 0, len(raw))
		for _, entry := range raw {
			name := entry.Name()
			if name == ".git" || name == "node_modules" {
				continue
			}
			entries = append(entries, cachedEntry{
				name:      name,
				isDir:     entry.IsDir(),
				isSymlink: entry.Type()&os.ModeSymlink != 0,
			})
		}
	}
	c.put(dir, &cachedDir{entries: entries, err: err, fetched: c.now()})
	return entries, err
}

// memoize returns the memoized result for one token, if it is still fresh.
func (c *dirCache) memoize(cwd, token string) (matches []Completion, pathLike, hit bool) {
	last := &c.last
	if !last.valid || last.cwd != cwd || last.token != token {
		return nil, false, false
	}
	if c.now().Sub(last.at) >= c.ttl {
		return nil, false, false
	}
	return last.matches, last.pathLike, true
}

// remember stores one query result. matches is treated as immutable.
func (c *dirCache) remember(cwd, token string, matches []Completion, pathLike bool) {
	c.last = completionMemo{
		valid:    true,
		at:       c.now(),
		cwd:      cwd,
		token:    token,
		matches:  matches,
		pathLike: pathLike,
	}
}

// clear drops every listing and the memoized query. SetCwd calls it so callers
// can force a refresh by setting the same directory again.
func (c *dirCache) clear() {
	c.dirs = make(map[string]*cachedDir, completionCacheDirs)
	c.order = nil
	c.last = completionMemo{}
}

func (c *dirCache) get(dir string) (*cachedDir, bool) {
	cached, ok := c.dirs[dir]
	if !ok {
		return nil, false
	}
	if c.now().Sub(cached.fetched) >= c.ttl {
		delete(c.dirs, dir)
		c.drop(dir)
		return nil, false
	}
	c.drop(dir)
	c.order = append(c.order, dir)
	return cached, true
}

func (c *dirCache) put(dir string, cached *cachedDir) {
	if c.dirs == nil {
		c.dirs = make(map[string]*cachedDir, completionCacheDirs)
	}
	if _, ok := c.dirs[dir]; !ok {
		for len(c.dirs) >= completionCacheDirs && len(c.order) > 0 {
			oldest := c.order[0]
			c.order = c.order[1:]
			delete(c.dirs, oldest)
		}
		c.order = append(c.order, dir)
	}
	c.dirs[dir] = cached
}

func (c *dirCache) drop(dir string) {
	for i, key := range c.order {
		if key == dir {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}

// readDirLimited reads at most limit entries without materializing all of a
// huge directory.
func readDirLimited(dir string, limit int) ([]os.DirEntry, error) {
	file, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	entries, readErr := file.ReadDir(max(limit, 1))
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return nil, readErr
	}
	return entries, nil
}
