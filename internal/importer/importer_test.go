package importer

import (
	"context"
	"sync"
	"testing"
	"time"
)

// newTestActiveImport builds an activeImport wired to a no-op persister so the
// concurrency behaviour can be exercised without a database.
func newTestActiveImport(ctx context.Context, bufferSize uint, maxWaitTime time.Duration) *activeImport {
	ai := &activeImport{
		importer:        importer{bufferSize: bufferSize, maxWaitTime: maxWaitTime},
		wg:              &sync.WaitGroup{},
		mutex:           &sync.RWMutex{},
		info:            Info{ID: "test"},
		itemChan:        make(chan Item),
		itemBuffer:      make([]Item, 0, bufferSize),
		importedSources: make(map[string]struct{}),
		persist:         func(...Item) error { return nil },
	}
	ai.run(ctx)

	return ai
}

// TestActiveImportCancelRace hammers concurrent Import with context cancellation.
//
// Regression guard: before the fix, Import held i.mutex across a blocking send on
// the unbuffered itemChan while the run loop's cancellation path called Close (which
// needs the same mutex). When the client disconnected mid-import the two waited on
// each other forever, hanging the request goroutine and leaking the lock. Import now
// sends without holding the mutex and aborts via ctx, and Close no longer closes the
// channel, so this must not hang, race, or panic.
func TestActiveImportCancelRace(t *testing.T) {
	const iterations = 500

	for iter := 0; iter < iterations; iter++ {
		ctx, cancel := context.WithCancel(context.Background())
		ai := newTestActiveImport(ctx, 512, time.Millisecond)

		// cancel at a staggered point so it lands inside the send loop
		go func(jitter time.Duration) {
			time.Sleep(jitter)
			cancel()
		}(time.Duration(iter%120) * time.Microsecond)

		importDone := make(chan struct{})
		go func() {
			defer close(importDone)
			for k := 0; k < 256; k++ {
				if err := ai.Import(Item{Source: "s"}); err != nil {
					return // ErrImportClosed once cancelled — expected
				}
			}
		}()

		select {
		case <-importDone:
		case <-time.After(10 * time.Second):
			t.Fatalf("iteration %d: Import hung — deadlock regression", iter)
		}

		drainDone := make(chan struct{})
		go func() {
			ai.Drain()
			close(drainDone)
		}()
		select {
		case <-drainDone:
		case <-time.After(10 * time.Second):
			t.Fatalf("iteration %d: Drain hung", iter)
		}

		cancel()
		if err := ai.Close(); err != nil {
			t.Fatalf("iteration %d: Close returned unexpected error: %v", iter, err)
		}
	}
}

// TestActiveImportBuffersAndPersists verifies the persistence seam and that every
// imported item is eventually handed to the persister exactly once.
func TestActiveImportBuffersAndPersists(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	var got int
	ai := &activeImport{
		importer:        importer{bufferSize: 2, maxWaitTime: time.Hour},
		wg:              &sync.WaitGroup{},
		mutex:           &sync.RWMutex{},
		info:            Info{ID: "test"},
		itemChan:        make(chan Item),
		itemBuffer:      make([]Item, 0, 2),
		importedSources: make(map[string]struct{}),
		persist: func(items ...Item) error {
			mu.Lock()
			got += len(items)
			mu.Unlock()
			return nil
		},
	}
	ai.run(ctx)

	for k := 0; k < 5; k++ {
		if err := ai.Import(Item{Source: "s"}); err != nil {
			t.Fatalf("Import: %v", err)
		}
	}
	ai.Drain()
	if err := ai.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if got != 5 {
		t.Fatalf("expected 5 items persisted, got %d", got)
	}
}

// TestActiveImportFlushesAtMaxWaitDeadline verifies that maxWaitTime is measured
// from the first pending item of a batch and is not reset by every subsequent
// arrival. Regression guard: the old run loop rebuilt time.After(maxWaitTime) on
// every select iteration, so a steady stream faster than maxWaitTime kept
// postponing the flush indefinitely. The first batch must land within a bounded
// window of the first item even while items keep arriving.
func TestActiveImportFlushesAtMaxWaitDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	persistCalls := make(chan int, 64)
	ai := &activeImport{
		importer:        importer{bufferSize: 1000, maxWaitTime: 50 * time.Millisecond},
		wg:              &sync.WaitGroup{},
		mutex:           &sync.RWMutex{},
		info:            Info{ID: "test"},
		itemChan:        make(chan Item),
		itemBuffer:      make([]Item, 0, 1000),
		importedSources: make(map[string]struct{}),
		persist: func(items ...Item) error {
			persistCalls <- len(items)
			return nil
		},
	}
	ai.run(ctx)

	start := time.Now()
	go func() {
		// one item every 20ms for 300ms: faster than maxWaitTime, so the old
		// per-iteration timer would never expire while this loop runs.
		for k := 0; k < 15; k++ {
			time.Sleep(20 * time.Millisecond)
			if err := ai.Import(Item{Source: "s"}); err != nil {
				return
			}
		}
	}()

	select {
	case n := <-persistCalls:
		elapsed := time.Since(start)
		if elapsed > 150*time.Millisecond {
			t.Fatalf("first batch persisted after %v; maxWaitTime deadline was reset by incoming items", elapsed)
		}
		if n > 8 {
			t.Fatalf("first batch carried %d items; deadline flush should carry only the items arrived so far", n)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("no batch persisted within the deadline window")
	}

	ai.Drain()
	if err := ai.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
