package input

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// completionScanLimit bounds how many directory entries are cached for one
	// directory. Larger directories are streamed on demand by match, so the
	// cap only bounds memory and first-read work: it never hides a match late
	// in a huge directory.
	completionScanLimit = 512
	// completionReadBatch is how many entries one ReadDir call pulls. Filtering
	// happens batch by batch, so a huge directory is never materialized at
	// once.
	completionReadBatch = 128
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

// matches reports whether the entry is offered for base. Hidden entries are
// only offered when the basename itself starts with a dot.
func (e *cachedEntry) matches(base string, showHidden bool) bool {
	if !showHidden && strings.HasPrefix(e.name, ".") {
		return false
	}
	return strings.HasPrefix(e.name, base)
}

// cachedDir is a cached directory prefix, the number of raw entries consumed
// to build it and the error of a failed read. Errors are cached for one TTL so
// a permission problem is not retried on every keystroke.
type cachedDir struct {
	entries []cachedEntry
	// scanned is the number of raw directory entries consumed while building
	// entries. It is where an on-demand tail scan resumes.
	scanned int
	// complete reports that entries covers the whole directory, so no tail
	// scan is needed.
	complete bool
	err      error
	fetched  time.Time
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

// match returns up to limit entries in dir whose names start with base. Hidden
// names are included when showHidden. Entries are read in batches and filtered
// while scanning: the cached prefix answers most queries, and a directory
// larger than completionScanLimit is streamed on demand so a match late in it
// is still found. The scan stops once limit matches were collected.
func (c *dirCache) match(dir, base string, showHidden bool, limit int) ([]*cachedEntry, error) {
	cached, ok := c.get(dir)
	if !ok {
		cached = c.load(dir)
		c.put(dir, cached)
	}
	if cached.err != nil {
		return nil, cached.err
	}
	matched := make([]*cachedEntry, 0, min(limit, completionLimit))
	for i := range cached.entries {
		entry := &cached.entries[i]
		if !entry.matches(base, showHidden) {
			continue
		}
		matched = append(matched, entry)
		if len(matched) >= limit {
			return matched, nil
		}
	}
	if cached.complete {
		return matched, nil
	}

	file, err := os.Open(dir)
	if err != nil {
		if len(matched) == 0 {
			return nil, err
		}
		return matched, nil
	}
	defer func() { _ = file.Close() }()
	matched, err = scanDirTail(file, cached.scanned, base, showHidden, matched, limit)
	if err != nil && len(matched) == 0 {
		return nil, err
	}
	return matched, nil
}

// load reads the cached prefix of dir and records where a tail scan resumes.
func (c *dirCache) load(dir string) *cachedDir {
	cached := &cachedDir{fetched: c.now()}
	file, err := os.Open(dir)
	if err != nil {
		cached.err, cached.complete = err, true
		return cached
	}
	defer func() { _ = file.Close() }()
	for len(cached.entries) < completionScanLimit {
		batch, readErr := file.ReadDir(completionReadBatch)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			cached.err, cached.complete = readErr, true
			break
		}
		for _, entry := range batch {
			cached.scanned++
			name := entry.Name()
			if name == ".git" || name == "node_modules" {
				continue
			}
			if len(cached.entries) >= completionScanLimit {
				break
			}
			cached.entries = append(cached.entries, newCachedEntry(entry))
		}
		if readErr != nil {
			cached.complete = true
			break
		}
	}
	return cached
}

// scanDirTail filters the part of a directory after skip, appending matches
// until limit is reached. It is the uncached tail of a directory larger than
// completionScanLimit.
func scanDirTail(file *os.File, skip int, base string, showHidden bool, matched []*cachedEntry, limit int) ([]*cachedEntry, error) {
	for len(matched) < limit {
		batch, readErr := file.ReadDir(completionReadBatch)
		if skip > 0 {
			if skip >= len(batch) {
				skip -= len(batch)
				batch = nil
			} else {
				batch = batch[skip:]
				skip = 0
			}
		}
		for _, entry := range batch {
			name := entry.Name()
			if name == ".git" || name == "node_modules" {
				continue
			}
			if !showHidden && strings.HasPrefix(name, ".") {
				continue
			}
			if !strings.HasPrefix(name, base) {
				continue
			}
			next := newCachedEntry(entry)
			matched = append(matched, &next)
			if len(matched) >= limit {
				break
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return matched, nil
			}
			return matched, readErr
		}
	}
	return matched, nil
}

func newCachedEntry(entry os.DirEntry) cachedEntry {
	return cachedEntry{
		name:      entry.Name(),
		isDir:     entry.IsDir(),
		isSymlink: entry.Type()&os.ModeSymlink != 0,
	}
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
