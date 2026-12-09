package service

import "sync"

// keyedMutex serializes work per key (an upload, a file) without one global lock.
// Entries are reference-counted and removed when no one holds or waits for them.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedEntry
}

type keyedEntry struct {
	sync.Mutex
	refs int
}

func (k *keyedMutex) Lock(key string) (unlock func()) {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*keyedEntry{}
	}
	e := k.locks[key]
	if e == nil {
		e = &keyedEntry{}
		k.locks[key] = e
	}
	e.refs++
	k.mu.Unlock()

	e.Lock()
	return func() {
		e.Unlock()
		k.mu.Lock()
		if e.refs--; e.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

// keyedRWMutex is keyedMutex with shared and exclusive holders. Uploads use it so
// chunks of different files are written in parallel (shared) while commit, abort
// and expiry (exclusive) wait for chunks in flight and keep new ones out.
type keyedRWMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedRWEntry
}

type keyedRWEntry struct {
	sync.RWMutex
	refs int
}

func (k *keyedRWMutex) entry(key string) *keyedRWEntry {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.locks == nil {
		k.locks = map[string]*keyedRWEntry{}
	}
	e := k.locks[key]
	if e == nil {
		e = &keyedRWEntry{}
		k.locks[key] = e
	}
	e.refs++
	return e
}

func (k *keyedRWMutex) release(key string, e *keyedRWEntry) {
	k.mu.Lock()
	if e.refs--; e.refs == 0 {
		delete(k.locks, key)
	}
	k.mu.Unlock()
}

func (k *keyedRWMutex) Lock(key string) (unlock func()) {
	e := k.entry(key)
	e.Lock()
	return func() { e.Unlock(); k.release(key, e) }
}

func (k *keyedRWMutex) RLock(key string) (unlock func()) {
	e := k.entry(key)
	e.RLock()
	return func() { e.RUnlock(); k.release(key, e) }
}
