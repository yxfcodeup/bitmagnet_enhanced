package handler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExecPropagatesTimeoutToHandler is a regression test for the bug where
// the handler goroutine was passed the parent context instead of the timeout
// context, so JobTimeout never cancelled a running handler (and the handler
// goroutine leaked, blocking on the unbuffered done channel).
func TestExecPropagatesTimeoutToHandler(t *testing.T) {
	handlerCtxCancelled := make(chan struct{})
	handlerReturned := make(chan struct{})

	h := New("test", func(ctx context.Context, job model.QueueJob) error {
		defer close(handlerReturned)
		select {
		case <-ctx.Done():
			close(handlerCtxCancelled)
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return nil
		}
	}, JobTimeout(50*time.Millisecond))

	start := time.Now()
	err := Exec(context.Background(), h, model.QueueJob{})
	elapsed := time.Since(start)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "timeout")
	assert.Less(t, elapsed, 5*time.Second)

	// the handler must observe context cancellation and exit promptly
	select {
	case <-handlerCtxCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("handler context was not cancelled on timeout (JobTimeout not propagated)")
	}

	select {
	case <-handlerReturned:
	case <-time.After(2 * time.Second):
		t.Fatal("handler goroutine did not return after cancellation (goroutine leak)")
	}
}

func TestExecReturnsHandlerResult(t *testing.T) {
	h := New("test", func(ctx context.Context, job model.QueueJob) error {
		return errors.New("boom")
	}, JobTimeout(time.Second))

	err := Exec(context.Background(), h, model.QueueJob{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "boom")

	ok := New("test", func(ctx context.Context, job model.QueueJob) error {
		return nil
	}, JobTimeout(time.Second))

	require.NoError(t, Exec(context.Background(), ok, model.QueueJob{}))
}

func TestExecRecoversPanic(t *testing.T) {
	h := New("test", func(ctx context.Context, job model.QueueJob) error {
		panic("kaboom")
	}, JobTimeout(time.Second))

	err := Exec(context.Background(), h, model.QueueJob{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "kaboom")
}
