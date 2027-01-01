package transit

import (
	"container/list"
	"context"
	"sync"
	"time"
)

type cacheEntry struct {
	value     any
	startedAt time.Time
	expires   time.Time
}

type cacheItem struct {
	key   string
	entry cacheEntry
}

type cacheTask struct {
	startedAt time.Time
	done      chan struct{}
	value     any
	err       error
}

// ttlCache is a bounded LRU cache with in-flight request sharing. It mirrors
// the semantics used by the main branch's TTL cache, including the
// minStartedAt check for clients that explicitly request fresher data.
type ttlCache struct {
	mu       sync.Mutex
	max      int
	now      func() time.Time
	entries  map[string]*list.Element
	order    *list.List
	inflight map[string]*cacheTask
}

func newTTLCache(maxEntries int, now func() time.Time) *ttlCache {
	if maxEntries < 1 {
		maxEntries = 1
	}
	if now == nil {
		now = time.Now
	}
	return &ttlCache{
		max: maxEntries, now: now,
		entries: make(map[string]*list.Element), order: list.New(),
		inflight: make(map[string]*cacheTask),
	}
}

func (c *ttlCache) removeLocked(element *list.Element) {
	item := element.Value.(*cacheItem)
	delete(c.entries, item.key)
	c.order.Remove(element)
}

func (c *ttlCache) getLocked(key string, minStartedAt time.Time) (any, bool) {
	element, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	item := element.Value.(*cacheItem)
	if !item.entry.expires.After(c.now()) {
		c.removeLocked(element)
		return nil, false
	}
	if !minStartedAt.IsZero() && item.entry.startedAt.Before(minStartedAt) {
		return nil, false
	}
	c.order.MoveToFront(element)
	return item.entry.value, true
}

func (c *ttlCache) setLocked(key string, entry cacheEntry) {
	if element, ok := c.entries[key]; ok {
		element.Value.(*cacheItem).entry = entry
		c.order.MoveToFront(element)
		return
	}
	for len(c.entries) >= c.max {
		back := c.order.Back()
		if back == nil {
			break
		}
		c.removeLocked(back)
	}
	element := c.order.PushFront(&cacheItem{key: key, entry: entry})
	c.entries[key] = element
}

func (c *ttlCache) wrap(ctx context.Context, key string, ttl time.Duration, loader func(context.Context) (any, error), minStartedAt time.Time) (any, error) {
	c.mu.Lock()
	if value, ok := c.getLocked(key, minStartedAt); ok {
		c.mu.Unlock()
		return value, nil
	}
	if task, ok := c.inflight[key]; ok && (minStartedAt.IsZero() || !task.startedAt.Before(minStartedAt)) {
		c.mu.Unlock()
		return waitForTask(ctx, task)
	}
	startedAt := c.now()
	task := &cacheTask{startedAt: startedAt, done: make(chan struct{})}
	c.inflight[key] = task
	c.mu.Unlock()

	go func() {
		value, err := loader(context.WithoutCancel(ctx))
		c.mu.Lock()
		if err == nil && c.inflight[key] == task {
			c.setLocked(key, cacheEntry{value: value, startedAt: startedAt, expires: startedAt.Add(ttl)})
		}
		task.value, task.err = value, err
		close(task.done)
		if c.inflight[key] == task {
			delete(c.inflight, key)
		}
		c.mu.Unlock()
	}()
	return waitForTask(ctx, task)
}

func waitForTask(ctx context.Context, task *cacheTask) (any, error) {
	select {
	case <-task.done:
		return task.value, task.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
