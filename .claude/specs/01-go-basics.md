# Spec 01: Go Fundamentals for minectl

**Objective**: Establish Go knowledge baseline. This spec is a learning checkpoint, not code to write—validate you're comfortable with Go concepts we'll use heavily.

**Status**: Self-assessment / learning resource

---

## Key Concepts You'll Use

### 1. Goroutines & Concurrency

Goroutines are lightweight threads managed by the Go runtime. They allow concurrent execution without the overhead of OS threads.

**Critical for minectl**: Controllers, kubelet, API server all run multiple reconciliation loops concurrently.

```go
go func() { /* runs concurrently */ }()

// Wait for goroutines to finish
var wg sync.WaitGroup
wg.Add(1)
go func() { wg.Done() }()
wg.Wait()
```

**What you need**:
- [ ] Start a goroutine, wait for it to finish
- [ ] Understand goroutine scheduling is non-deterministic
- [ ] Know that goroutines share memory (data races exist)

---

### 2. Channels

Channels are typed conduits for passing data between goroutines safely.

**Critical for minectl**: Controllers receive change notifications through channels. Resource watches use channels.

```go
// Unbuffered channel (sender blocks until receiver ready)
ch := make(chan int)
go func() { ch <- 42 }()
value := <-ch

// Buffered channel (sender blocks only when buffer full)
ch := make(chan int, 10)

// Close and range
close(ch)
for value := range ch { /* ... */ }

// Select on multiple channels
select {
case x := <-chA:
case y := <-chB:
case <-ctx.Done():
default:
}
```

**What you need**:
- [ ] Create and send/receive on channels
- [ ] Understand buffered vs unbuffered
- [ ] Use `select` to wait on multiple channels
- [ ] Know `close()` and graceful shutdown patterns

---

### 3. Interfaces

Interfaces define method sets. They're Go's way of polymorphism.

**Critical for minectl**: Controllers implement a common interface. Storage backends (KV store, API server) use interfaces.

```go
// Define an interface
type Reader interface {
    Read(p []byte) (n int, err error)
}

// Any type with that method set satisfies it (implicit)
type MyReader struct{}
func (m MyReader) Read(p []byte) (int, error) { /* ... */ }

// Use it
var r Reader = MyReader{}

// Empty interface matches anything
var x interface{} = "anything"
```

**What you need**:
- [ ] Define interfaces, implement them (implicitly)
- [ ] Pass interfaces as function parameters (abstraction)
- [ ] Understand method receivers (value vs pointer)
- [ ] Type assertion: `v := x.(SomeType)`

---

### 4. Pointers & Memory

Go has explicit pointers but no pointer arithmetic.

**Critical for minectl**: Configuration passes by pointer. API server state lives behind pointers. Mutations need careful handling.

```go
// Pointer basics
var x int = 42
var p *int = &x
*p = 100  // dereference, modify

// Pointer receiver on method
type MyType struct{ value int }
func (m *MyType) SetValue(v int) { m.value = v }  // receiver is *MyType

// Stack vs heap
func f() {
    x := 42          // stack
    p := &x          // pointer to stack (safe within f, risky if returned)
    y := make([]int) // heap (slice)
}

// Avoid common mistakes
type Config struct { Port int }
// WRONG: c := Config{}; c.Port = 8080; return &c  (escapes stack, but Go handles it)
// RIGHT: return &Config{Port: 8080}
```

**What you need**:
- [ ] Declare pointers, dereference them
- [ ] Receiver semantics (value vs pointer)
- [ ] Understand stack/heap basics
- [ ] Return pointers safely

---

### 5. Error Handling

Go uses explicit error returns, not exceptions.

**Critical for minectl**: Every API call can fail. Controllers must handle errors gracefully.

```go
// Error is an interface
type error interface {
    Error() string
}

// Explicit error return
func ReadFile(name string) ([]byte, error) {
    /* ... */
    return nil, fmt.Errorf("failed to read %s: %w", name, err)
}

// Check error
data, err := ReadFile("config.yaml")
if err != nil {
    log.Fatalf("fatal: %v", err)
}

// Wrap errors for context
if err != nil {
    return fmt.Errorf("processing failed: %w", err)
}

// Check for specific error types
if errors.Is(err, os.ErrNotExist) { /* ... */ }
if _, ok := err.(*net.OpError); ok { /* ... */ }
```

**What you need**:
- [ ] Return errors as second return value
- [ ] Wrap errors with context (use `%w`)
- [ ] Check for specific error types
- [ ] Know `errors.Is()` and `errors.As()`

---

### 6. Maps & Data Structures

Maps are hash tables. Slices are dynamic arrays. Structs are composite types.

**Critical for minectl**: KV store is a map. Pod list is a slice. Object definitions are structs with struct tags.

```go
// Maps
m := make(map[string]int)
m["key"] = 42
if v, ok := m["key"]; ok { /* exists */ }
delete(m, "key")

// Slices
s := make([]int, 0, 10)  // len=0, cap=10
s = append(s, 1, 2, 3)
for i, v := range s { /* ... */ }

// Structs
type Pod struct {
    Name      string `json:"name"`
    Namespace string `json:"namespace"`
}

// Type embedding
type NamespacedObject struct {
    Namespace string
}
type Pod struct {
    NamespacedObject
    ContainerSpec string
}
```

**What you need**:
- [ ] Create, access, delete from maps
- [ ] Append to slices, understand capacity
- [ ] Define structs with public/private fields
- [ ] Use struct tags (for JSON marshaling)
- [ ] Understand type embedding

---

### 7. JSON Marshaling

Converting between Go structs and JSON.

**Critical for minectl**: API requests/responses are JSON. YAML parsing converts to JSON-like structures.

```go
type Pod struct {
    Name      string `json:"name"`
    Namespace string `json:"namespace,omitempty"`  // omit if empty
    Port      int    `json:"-"`                     // ignore
}

pod := Pod{Name: "nginx", Namespace: "default"}
data, err := json.Marshal(pod)    // struct → JSON bytes
if err != nil { /* ... */ }

var p Pod
err = json.Unmarshal(data, &p)    // JSON bytes → struct
if err != nil { /* ... */ }

// Pretty print
data, _ := json.MarshalIndent(pod, "", "  ")
fmt.Println(string(data))
```

**What you need**:
- [ ] Marshal/unmarshal structs to/from JSON
- [ ] Use struct tags to customize JSON names
- [ ] Handle optional fields (`omitempty`)
- [ ] Know the rules for exported fields (capitalization)

---

### 8. Context for Cancellation

Context propagates cancellation, deadlines, and values across API boundaries.

**Critical for minectl**: Controllers need to shut down gracefully. API server needs to cancel in-flight requests on shutdown.

```go
// Context with timeout
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()

// Use in a function
func DoWork(ctx context.Context) error {
    select {
    case <-ctx.Done():
        return ctx.Err()  // context was canceled or timed out
    case <-time.After(1*time.Second):
        return nil
    }
}

// Pass context through function calls
func Process(ctx context.Context, item Item) error {
    if err := validate(ctx, item); err != nil {
        return err
    }
    return send(ctx, item)
}
```

**What you need**:
- [ ] Create contexts with timeouts/deadlines
- [ ] Cancel contexts, propagate cancellation
- [ ] Use `ctx.Done()` in select loops
- [ ] Pass context as the first parameter to functions

---

### 9. struct Embedding & Composition

Go uses composition over inheritance.

**Critical for minectl**: Controllers share common fields. Pods embed ObjectMetadata.

```go
type ObjectMetadata struct {
    Name      string
    Namespace string
}

type Pod struct {
    ObjectMetadata  // embedded; fields accessible as pod.Name, pod.Namespace
    Status    string
}

type Deployment struct {
    ObjectMetadata  // same embedding
    Replicas  int
}

// This avoids repeating Name/Namespace in every type
```

**What you need**:
- [ ] Understand embedding (not inheritance)
- [ ] Access embedded fields directly on the outer struct
- [ ] Know the method lookup rules (methods on embedded types are promoted)

---

### 10. Interface Satisfaction and Dependency Injection

Go interfaces are satisfied implicitly. This enables loose coupling.

**Critical for minectl**: A storage backend can swap between in-memory and disk without changing controllers.

```go
type Storage interface {
    Get(key string) (interface{}, bool)
    Set(key string, value interface{})
    Watch(key string, ch chan interface{})
}

// Memory backend
type MemoryStorage struct { /* ... */ }
func (m *MemoryStorage) Get(key string) { /* ... */ }
// ... other methods

// File backend
type FileStorage struct { /* ... */ }
func (f *FileStorage) Get(key string) { /* ... */ }
// ... other methods

// Either backend satisfies the interface; pass as parameter
func RunController(storage Storage) {
    v, exists := storage.Get("/pods/default/nginx")
}
```

**What you need**:
- [ ] Define interfaces, implement them (implicitly)
- [ ] Understand duck typing in Go
- [ ] Use interfaces as function parameters to enable swapping implementations

---

## Self-Assessment

Before moving to Phase 2, verify:

- [ ] You can write a program with multiple goroutines
- [ ] You understand channels and can use them to communicate between goroutines
- [ ] You can define interfaces and write types that satisfy them
- [ ] You're comfortable with pointers and can explain the difference between value and pointer receivers
- [ ] You can parse and marshal JSON to/from Go structs
- [ ] You know how to use context for cancellation
- [ ] You've written a small CLI that reads input and handles errors

If you're shaky on any of these, take 1–2 hours to practice before moving forward.

---

## Resources

- **Go Tour**: https://tour.golang.org/ (interactive, ~3 hours)
- **Go Code Review Comments**: https://github.com/golang/go/wiki/CodeReviewComments (idioms and best practices)
- **Effective Go**: https://golang.org/doc/effective_go (official guide)
- **Concurrency in Go**: Read Chapter 3 of "Concurrency in Go" by Katherine Cox-Buday, or online concurrency primitives guide

## Next

Once you're comfortable with the above, move to **02-project-setup.md** to scaffold the minectl project.
