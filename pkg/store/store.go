// Package store provides the cluster's source of truth: a key-value
// store with a watch mechanism, playing the role etcd plays in real
// Kubernetes. Keys are hierarchical paths like /pods/default/nginx.
package store

import "context"

// Actions carried by Events.
const (
	ActionSet    = "set"
	ActionDelete = "delete"
)

// Event represents a change in the store.
type Event struct {
	Key    string // the key that changed
	Value  any    // new value (nil if deleted)
	Action string // ActionSet or ActionDelete
}

// Store is the interface the API server programs against. Keeping it
// an interface lets us swap the in-memory implementation for a
// disk-backed one later without touching any callers.
type Store interface {
	// Get returns the value for a key, and whether it exists.
	Get(key string) (any, bool)

	// Set stores a value at a key, notifying watchers of that key.
	Set(key string, value any)

	// Delete removes a key, notifying watchers of that key.
	Delete(key string)

	// Watch returns a channel of events for a key. The watch is
	// removed and the channel closed when ctx is canceled.
	Watch(ctx context.Context, key string) <-chan Event

	// List returns all key-value pairs under a path prefix
	// (matched on path-segment boundaries).
	List(prefix string) map[string]any
}
