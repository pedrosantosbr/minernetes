package store

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestGetSet(t *testing.T) {
	s := NewMemoryStore()

	s.Set("/pods/default/nginx", "nginx-pod")

	value, exists := s.Get("/pods/default/nginx")
	if !exists {
		t.Fatal("expected key to exist")
	}
	if value != "nginx-pod" {
		t.Errorf("expected 'nginx-pod', got %v", value)
	}

	if _, exists := s.Get("/pods/default/missing"); exists {
		t.Error("expected key to not exist")
	}
}

func TestDelete(t *testing.T) {
	s := NewMemoryStore()
	s.Set("/pods/default/nginx", "nginx-pod")
	s.Delete("/pods/default/nginx")

	if _, exists := s.Get("/pods/default/nginx"); exists {
		t.Error("expected key to be deleted")
	}
}

func TestWatchReceivesSet(t *testing.T) {
	s := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch := s.Watch(ctx, "/pods/default/nginx")
	s.Set("/pods/default/nginx", "nginx-pod")

	select {
	case ev := <-ch:
		if ev.Key != "/pods/default/nginx" {
			t.Errorf("expected key /pods/default/nginx, got %s", ev.Key)
		}
		if ev.Value != "nginx-pod" {
			t.Errorf("expected value 'nginx-pod', got %v", ev.Value)
		}
		if ev.Action != ActionSet {
			t.Errorf("expected action %q, got %q", ActionSet, ev.Action)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for event")
	}
}

func TestWatchReceivesDelete(t *testing.T) {
	s := NewMemoryStore()
	s.Set("/pods/default/nginx", "nginx-pod")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := s.Watch(ctx, "/pods/default/nginx")

	s.Delete("/pods/default/nginx")

	select {
	case ev := <-ch:
		if ev.Action != ActionDelete {
			t.Errorf("expected action %q, got %q", ActionDelete, ev.Action)
		}
		if ev.Value != nil {
			t.Errorf("expected nil value on delete, got %v", ev.Value)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for event")
	}
}

func TestWatchMultipleSubscribers(t *testing.T) {
	s := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ch1 := s.Watch(ctx, "/pods/default/nginx")
	ch2 := s.Watch(ctx, "/pods/default/nginx")

	s.Set("/pods/default/nginx", "nginx-pod")

	for i, ch := range []<-chan Event{ch1, ch2} {
		select {
		case <-ch:
		case <-time.After(1 * time.Second):
			t.Fatalf("subscriber %d timed out", i+1)
		}
	}
}

func TestWatchCancelClosesChannel(t *testing.T) {
	s := NewMemoryStore()
	ctx, cancel := context.WithCancel(context.Background())

	ch := s.Watch(ctx, "/pods/default/nginx")
	cancel()

	select {
	case _, ok := <-ch:
		if ok {
			t.Error("expected channel to be closed, got an event")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("channel not closed after context cancel")
	}

	// Writes after cancellation must not panic (send-on-closed-channel).
	s.Set("/pods/default/nginx", "nginx-pod")
}

func TestListBoundaries(t *testing.T) {
	s := NewMemoryStore()
	s.Set("/pods/default/nginx", "nginx-pod")
	s.Set("/pods/default/redis", "redis-pod")
	s.Set("/pods/default-other/app", "app-pod") // must NOT match /pods/default
	s.Set("/pods/other/app", "app-pod")

	pods := s.List("/pods/default")
	if len(pods) != 2 {
		t.Fatalf("expected 2 pods, got %d: %v", len(pods), pods)
	}
	if _, ok := pods["/pods/default/nginx"]; !ok {
		t.Error("expected nginx in results")
	}
	if _, ok := pods["/pods/default/redis"]; !ok {
		t.Error("expected redis in results")
	}

	all := s.List("/pods")
	if len(all) != 4 {
		t.Errorf("expected 4 pods under /pods, got %d", len(all))
	}
}

func TestConcurrentAccess(t *testing.T) {
	s := NewMemoryStore()

	// 100 concurrent writers + 100 concurrent readers.
	// Run with `go test -race` — the race detector is what actually
	// proves this safe, not the absence of a panic.
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(2)
		go func(j int) {
			defer wg.Done()
			s.Set(fmt.Sprintf("/test/%d", j), j)
		}(i)
		go func(j int) {
			defer wg.Done()
			_, _ = s.Get(fmt.Sprintf("/test/%d", j))
		}(i)
	}
	wg.Wait()

	if got := len(s.List("/test")); got != 100 {
		t.Errorf("expected 100 keys after concurrent writes, got %d", got)
	}
}

func TestConcurrentWatchAndWrite(t *testing.T) {
	s := NewMemoryStore()

	// Watches starting and canceling while writes are in flight:
	// exercises the send-vs-close serialization under -race.
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithCancel(context.Background())
			ch := s.Watch(ctx, "/contended")
			cancel()
			for range ch { // drain until close
			}
		}()
		go func(j int) {
			defer wg.Done()
			s.Set("/contended", j)
		}(i)
	}
	wg.Wait()
}
