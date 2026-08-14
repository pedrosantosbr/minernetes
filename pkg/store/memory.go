package store

import (
	"context"
	"strings"
	"sync"
)

// MemoryStore is a thread-safe in-memory Store implementation.
type MemoryStore struct {
	mu       sync.RWMutex
	data     map[string]any
	watchers map[string][]chan Event // key -> subscriber channels
}

// compile-time proof that MemoryStore satisfies Store
var _ Store = (*MemoryStore)(nil)

// NewMemoryStore creates an empty in-memory store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		data:     make(map[string]any),
		watchers: make(map[string][]chan Event),
	}
}

// Get retrieves a value by key. RLock allows many concurrent readers.
func (s *MemoryStore) Get(key string) (any, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	value, exists := s.data[key]
	return value, exists
}

// Set stores a value and notifies watchers of the key.
func (s *MemoryStore) Set(key string, value any) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data[key] = value
	s.notifyLocked(key, Event{Key: key, Value: value, Action: ActionSet})
}

// Delete removes a key and notifies watchers of the key.
func (s *MemoryStore) Delete(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	delete(s.data, key)
	s.notifyLocked(key, Event{Key: key, Value: nil, Action: ActionDelete})
}

// notifyLocked sends ev to each watcher of key. Caller must hold mu.
//
// Sends are non-blocking (select/default): a watcher that isn't
// draining its buffered channel misses events rather than stalling
// every writer. Controllers built on watches must therefore treat them
// as hints and periodically re-List — the same level-triggered design
// real Kubernetes uses.
//
// Because sends can't block, doing them under mu is deadlock-free, and
// it serializes sends against Watch's cleanup (which closes channels
// under the same lock) — otherwise a Set racing a canceled watch could
// send on a closed channel and panic.
func (s *MemoryStore) notifyLocked(key string, ev Event) {
	for _, ch := range s.watchers[key] {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Watch subscribes to changes of a single key until ctx is canceled.
// The watcher is registered before Watch returns, so events from any
// later Set/Delete are guaranteed to be delivered (no startup race).
func (s *MemoryStore) Watch(ctx context.Context, key string) <-chan Event {
	ch := make(chan Event, 16) // buffered so slow readers don't stall writers

	s.mu.Lock()
	s.watchers[key] = append(s.watchers[key], ch)
	s.mu.Unlock()

	// Cleanup goroutine: on cancel, unregister and close the channel.
	go func() {
		<-ctx.Done()

		s.mu.Lock()
		defer s.mu.Unlock()

		watchers := s.watchers[key]
		for i, w := range watchers {
			if w == ch {
				s.watchers[key] = append(watchers[:i], watchers[i+1:]...)
				break
			}
		}
		if len(s.watchers[key]) == 0 {
			delete(s.watchers, key)
		}
		// Safe: no notifyLocked can run concurrently (we hold mu),
		// and after removal none will ever see ch again.
		close(ch)
	}()

	return ch
}

// List returns all key-value pairs under a path prefix.
// Matching is on path-segment boundaries: "/pods/default" matches
// "/pods/default/nginx" but NOT "/pods/default-other/app".
func (s *MemoryStore) List(prefix string) map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}

	result := make(map[string]any)
	for k, v := range s.data {
		if strings.HasPrefix(k, prefix) {
			result[k] = v
		}
	}
	return result
}
