//go:build windows

package blocks

import (
	"os"
	"sync"
)

// Cache keeps the blocks used last, decrypted, for all sections of an open
// backup. A block that several goroutines want at once is read once.
type Cache struct {
	mu     sync.Mutex
	max    int
	blocks map[blockKey]*cached
	// recent lists the blocks in blocks, the one used last at the end.
	recent []*cached
	free   [][]byte
	closed bool
}

type blockKey struct {
	section *Section
	n       int64
}

type cached struct {
	key     blockKey
	buf     []byte
	content []byte
	err     error
	ready   chan struct{} // closed once content or err is there
	uses    int
	dropped bool // no longer in the cache: the last user frees buf
}

// NewCache returns a cache for max blocks of 8 MiB. Blocks in use count, but
// are never dropped, so it can hold more for a moment.
func NewCache(max int) *Cache {
	return &Cache{max: max, blocks: map[blockKey]*cached{}}
}

// get returns block n of s, which the caller releases after use.
func (c *Cache) get(s *Section, n int64) (*cached, error) {
	key := blockKey{s, n}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, os.ErrClosed
	}
	if b := c.blocks[key]; b != nil {
		b.uses++
		c.touch(b)
		c.mu.Unlock()
		<-b.ready
		if b.err != nil {
			c.release(b)
			return nil, b.err
		}
		return b, nil
	}
	b := &cached{key: key, ready: make(chan struct{}), uses: 1, buf: c.buffer()}
	c.blocks[key] = b
	c.recent = append(c.recent, b)
	c.evict()
	c.mu.Unlock()

	b.content, b.err = s.load(n, b.buf)
	close(b.ready)
	if b.err != nil {
		// An error isn't kept: the next read tries again.
		c.mu.Lock()
		c.drop(b)
		c.mu.Unlock()
		c.release(b)
		return nil, b.err
	}
	return b, nil
}

func (c *Cache) release(b *cached) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b.uses--
	if b.dropped {
		c.recycle(b)
		return
	}
	c.evict()
}

func (c *Cache) touch(b *cached) {
	for i, r := range c.recent {
		if r == b {
			copy(c.recent[i:], c.recent[i+1:])
			c.recent[len(c.recent)-1] = b
			return
		}
	}
}

// evict drops the blocks used longest ago, but none in use.
func (c *Cache) evict() {
	for i := 0; len(c.recent) > c.max && i < len(c.recent); {
		if b := c.recent[i]; b.uses == 0 {
			c.drop(b)
		} else {
			i++
		}
	}
}

// drop takes b out of the cache.
func (c *Cache) drop(b *cached) {
	if b.dropped {
		return
	}
	b.dropped = true
	delete(c.blocks, b.key)
	for i, r := range c.recent {
		if r == b {
			c.recent = append(c.recent[:i], c.recent[i+1:]...)
			break
		}
	}
	c.recycle(b)
}

// recycle overwrites the content of a dropped block that nobody uses any
// more, and keeps its buffer for the next one.
func (c *Cache) recycle(b *cached) {
	if b.uses > 0 || b.buf == nil {
		return
	}
	clear(b.buf)
	if !c.closed && len(c.free) < 2 {
		c.free = append(c.free, b.buf)
	}
	b.buf, b.content = nil, nil
}

func (c *Cache) buffer() []byte {
	if n := len(c.free); n > 0 {
		buf := c.free[n-1]
		c.free = c.free[:n-1]
		return buf
	}
	return make([]byte, storedSize)
}

// Close overwrites every block. Those in use are overwritten once they are
// released; reads fail from then on.
func (c *Cache) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.free = nil
	for len(c.recent) > 0 {
		c.drop(c.recent[0])
	}
}
