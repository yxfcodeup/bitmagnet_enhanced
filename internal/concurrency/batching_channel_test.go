package concurrency

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBatchingChannelExitsOnClose is a regression test for the spin-loop bug:
// a `break` inside the select only exited the select, so closing the input
// caused the batch goroutine to spin forever (100% CPU) and close(output)
// was never reached.
func TestBatchingChannelExitsOnClose(t *testing.T) {
	ch := NewBatchingChannel[int](0, 10, 10*time.Millisecond)

	ch.In() <- 1
	ch.In() <- 2
	close(ch.In())

	deadline := time.After(5 * time.Second)
	var got []int
	for {
		select {
		case batch, ok := <-ch.Out():
			if !ok {
				assert.Equal(t, []int{1, 2}, got)
				return
			}
			got = append(got, batch...)
		case <-deadline:
			t.Fatal("timed out waiting for output to close (spin-loop bug?)")
		}
	}
}

// TestBatchingChannelFlushesPendingBatchOnClose verifies the trailing batch is
// flushed when the input closes, with a ticker interval too long to fire.
func TestBatchingChannelFlushesPendingBatchOnClose(t *testing.T) {
	ch := NewBatchingChannel[int](0, 100, time.Hour)

	ch.In() <- 42
	close(ch.In())

	select {
	case batch, ok := <-ch.Out():
		require.True(t, ok)
		require.Equal(t, []int{42}, batch)
	case <-time.After(2 * time.Second):
		t.Fatal("expected pending batch to be flushed on close")
	}
}

// TestBatchingChannelBatching verifies normal size- and time-based batching.
func TestBatchingChannelBatching(t *testing.T) {
	ch := NewBatchingChannel[int](0, 2, 10*time.Millisecond)

	ch.In() <- 1
	ch.In() <- 2

	select {
	case batch := <-ch.Out():
		assert.Equal(t, []int{1, 2}, batch)
	case <-time.After(2 * time.Second):
		t.Fatal("expected a size-based flush")
	}

	ch.In() <- 3

	select {
	case batch := <-ch.Out():
		assert.Equal(t, []int{3}, batch)
	case <-time.After(2 * time.Second):
		t.Fatal("expected a time-based flush")
	}

	close(ch.In())

	select {
	case _, ok := <-ch.Out():
		assert.False(t, ok, "expected output to be closed after input close")
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for output to close (spin-loop bug?)")
	}
}
