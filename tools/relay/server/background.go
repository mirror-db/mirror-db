package server

import (
	"log"
	"runtime/debug"
	"sync"

	"github.com/mirror-db/mirror-db/tools/relay/activecache"
)

// bgTasks tracks detached post-delivery work: the ordinary chain's store tee and
// the active segment's publication waiter. A handler must return as soon as the
// client has every byte, so the work that outlives it may not be a bare
// fire-and-forget goroutine: Close stops new registrations and waits for the
// running ones before the hash store is closed, so nothing writes to the index
// or the bucket after that point.
type bgTasks struct {
	mu      sync.Mutex
	closed  bool
	pending int
	// idle is closed when pending drops to zero. It is replaced, not reused,
	// each time work starts again.
	idle chan struct{}
	// closing is closed when Close begins. A task that is waiting for its
	// handler (the ordinary tee) selects on it instead of blocking on a slow
	// client, so shutdown is bounded by the work and not by the network.
	closing chan struct{}
}

func newBgTasks() *bgTasks {
	b := &bgTasks{idle: make(chan struct{}), closing: make(chan struct{})}
	close(b.idle)
	return b
}

// start registers one task and runs it on its own goroutine. It returns false
// when the server is already closing; the caller then does nothing, because the
// response it just delivered is complete. Registration and the closed check are
// one critical section, so Close can never wait for a task it did not see.
func (b *bgTasks) start(fn func()) bool {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return false
	}
	if b.pending == 0 {
		b.idle = make(chan struct{})
	}
	b.pending++
	b.mu.Unlock()
	go func() {
		// A detached task has no caller to return an error to. A panic in
		// variant building, metadata cleanup or a publication hook must not
		// take down a relay that has already answered the client, so it is
		// logged with its stack and the task is settled normally.
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("relay background task panic: %v\n%s", recovered, debug.Stack())
			}
			b.done()
		}()
		fn()
	}()
	return true
}

func (b *bgTasks) done() {
	b.mu.Lock()
	b.pending--
	if b.pending == 0 {
		close(b.idle)
	}
	b.mu.Unlock()
}

// drain waits until no task is registered. A task that starts after an
// observation of zero is the next caller's work, not part of this batch.
func (b *bgTasks) drain() {
	for {
		b.mu.Lock()
		if b.pending == 0 {
			b.mu.Unlock()
			return
		}
		idle := b.idle
		b.mu.Unlock()
		<-idle
	}
}

// close refuses new tasks, tells the running ones to stop waiting for their
// handler, and waits for them to finish.
func (b *bgTasks) close() {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		close(b.closing)
	}
	b.mu.Unlock()
	b.drain()
}

// stopping returns the channel closed when Close begins. It is stable for the
// lifetime of the set, so a task can capture it once and select on it.
func (b *bgTasks) stopping() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closing
}

// background returns the server's task set, creating it on first use. A Server
// built directly in a test may leave the field nil.
func (s *Server) background() *bgTasks {
	s.bgOnce.Do(func() {
		if s.bg == nil {
			s.bg = newBgTasks()
		}
	})
	return s.bg
}

// activeCommit is one entry's in-flight publication and URL variant commit: the
// ownership claim and the shared conclusion are the same record. A waiter can
// therefore never observe an ownership without its conclusion, and the owner can
// never publish a conclusion the registry has already forgotten.
type activeCommit struct {
	done chan struct{}
	once sync.Once

	mu  sync.Mutex
	err error
}

func newActiveCommit() *activeCommit { return &activeCommit{done: make(chan struct{})} }

// finish publishes the conclusion exactly once. A non-nil error means the
// publication or the URL variant commit did not succeed.
func (c *activeCommit) finish(err error) {
	if c == nil {
		return
	}
	c.once.Do(func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
	})
}

// concluded returns the conclusion. It is only meaningful after done is closed.
func (c *activeCommit) concluded() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// activeCommitSet deduplicates one publication waiter and URL variant commit per
// active entry, and carries that commit's conclusion to every waiter. A complete
// delivery from every reader of the same assembly would otherwise schedule its
// own wait and its own variant commit; one entry only ever needs one, and a
// request that did not own it must settle from the owner's answer. The entry
// pointer is safe as a key: the manager keeps it alive until it settles, and the
// waiter observes the conclusion rather than cache state.
type activeCommitSet struct {
	mu   sync.Mutex
	seen map[*activecache.Entry]*activeCommit
}

// begin returns entry's commit, claiming ownership for the first caller. Claim
// and conclusion are created in the same critical section, so there is no window
// in which an entry is registered without a result for its waiters. A new stage
// (the entry was released and claimed again) always gets a fresh conclusion; it
// can never read the previous one.
func (c *activeCommitSet) begin(entry *activecache.Entry) (*activeCommit, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		c.seen = make(map[*activecache.Entry]*activeCommit)
	}
	if current, ok := c.seen[entry]; ok {
		return current, false
	}
	current := newActiveCommit()
	c.seen[entry] = current
	return current, true
}

// release drops entry's registration once the owner published its conclusion. A
// stale caller (one whose record was already replaced) cannot remove the current
// owner's registration.
func (c *activeCommitSet) release(entry *activecache.Entry, commit *activeCommit) {
	c.mu.Lock()
	if current, ok := c.seen[entry]; ok && current == commit {
		delete(c.seen, entry)
	}
	c.mu.Unlock()
}

// size reports the entries currently registered. It is a test observation.
func (c *activeCommitSet) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.seen)
}
