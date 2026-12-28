package blocking

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/bloom"
	"github.com/bitmagnet-io/bitmagnet/internal/protocol"
	"github.com/stretchr/testify/require"
)

// testBloomStore is an in-memory implementation of bloomStore. Its filter is the
// durable state; successful appends create deltas, while a checkpoint replaces
// the snapshot and drops older deltas.
type testBloomStore struct {
	mu         sync.Mutex
	filter     *bloom.StableBloomFilter
	cursor     bloomCursor
	deltas     map[uint64][]protocol.ID
	batches    [][]protocol.ID
	beforeSync func(context.Context)
	failures   int
}

func newTestBloomStore() *testBloomStore {
	return &testBloomStore{
		filter: bloom.NewDefaultStableBloomFilter(),
		cursor: bloomCursor{OID: 1, AppliedVersion: 1, SnapshotVersion: 1},
		deltas: make(map[uint64][]protocol.ID),
	}
}

func (s *testBloomStore) Sync(ctx context.Context, req bloomSyncRequest) (bloomSyncResponse, error) {
	s.mu.Lock()
	beforeSync := s.beforeSync
	s.mu.Unlock()

	if beforeSync != nil {
		beforeSync(ctx)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.failures > 0 {
		s.failures--
		return bloomSyncResponse{}, errors.New("store unavailable")
	}

	needsSnapshot := !req.HasFilter ||
		req.Cursor.OID != s.cursor.OID ||
		req.Cursor.SnapshotVersion != s.cursor.SnapshotVersion ||
		req.Cursor.AppliedVersion > s.cursor.AppliedVersion

	if needsSnapshot {
		if len(req.Pending) > 0 {
			for _, hash := range req.Pending {
				s.filter.Add(hash[:])
			}
			s.batches = append(s.batches, append([]protocol.ID(nil), req.Pending...))
			s.cursor.AppliedVersion++
		}
		return bloomSyncResponse{
			Filter: cloneTestBloom(s.filter),
			Cursor: s.cursor,
		}, nil
	}

	applied := make([]protocol.ID, 0)
	for version := req.Cursor.AppliedVersion + 1; version <= s.cursor.AppliedVersion; version++ {
		applied = append(applied, s.deltas[version]...)
	}

	if len(req.Pending) > 0 {
		for _, hash := range req.Pending {
			s.filter.Add(hash[:])
		}
		s.cursor.AppliedVersion++
		sorted := append([]protocol.ID(nil), req.Pending...)
		s.deltas[s.cursor.AppliedVersion] = sorted
		s.batches = append(s.batches, sorted)
		applied = append(applied, sorted...)
	}

	return bloomSyncResponse{
		Applied: applied,
		Cursor:  s.cursor,
	}, nil
}

func (s *testBloomStore) addExternal(hashes ...protocol.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, hash := range hashes {
		s.filter.Add(hash[:])
		s.cursor.AppliedVersion++
		s.deltas[s.cursor.AppliedVersion] = []protocol.ID{hash}
	}
}

func (s *testBloomStore) checkpoint() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursor.SnapshotVersion = s.cursor.AppliedVersion
	s.deltas = make(map[uint64][]protocol.ID)
}

func (s *testBloomStore) setFailures(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures = n
}

func (s *testBloomStore) setBeforeSync(fn func(context.Context)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.beforeSync = fn
}

func (s *testBloomStore) persistedBatches() [][]protocol.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]protocol.ID(nil), s.batches...)
}

func cloneTestBloom(source *bloom.StableBloomFilter) *bloom.StableBloomFilter {
	data, err := source.GobEncode()
	if err != nil {
		panic(err)
	}
	clone := bloom.NewDefaultStableBloomFilter()
	if err := clone.GobDecode(data); err != nil {
		panic(err)
	}
	return clone
}

func newTestBlockingManager(store bloomStore) *manager {
	return &manager{
		store:         store,
		buffer:        make(map[protocol.ID]struct{}),
		maxBufferSize: 1_000,
		maxFlushWait:  time.Hour,
	}
}

func blockingTestID(n byte) protocol.ID {
	var id protocol.ID
	id[0] = n
	id[len(id)-1] = n ^ 0x5a
	return id
}

func waitForBlockingSignal(t *testing.T, ch <-chan struct{}, description string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", description)
	}
}

func TestBlockingFilterDoesNotWaitForStoreIO(t *testing.T) {
	store := newTestBloomStore()
	m := newTestBlockingManager(store)
	ctx := context.Background()
	persisted := blockingTestID(1)
	flushing := blockingTestID(2)
	duringFlush := blockingTestID(3)
	unblocked := blockingTestID(4)

	filtered, err := m.Filter(ctx, []protocol.ID{persisted})
	require.NoError(t, err)
	require.Equal(t, []protocol.ID{persisted}, filtered)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	store.setBeforeSync(func(context.Context) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	})

	flushDone := make(chan error, 1)
	go func() {
		flushDone <- m.Block(ctx, []protocol.ID{flushing}, true)
	}()
	waitForBlockingSignal(t, entered, "flush to enter the store")

	stateOpsDone := make(chan error, 1)
	go func() {
		if err := m.Block(ctx, []protocol.ID{duringFlush}, false); err != nil {
			stateOpsDone <- err
			return
		}
		filtered, err := m.Filter(ctx, []protocol.ID{flushing, duringFlush, unblocked})
		if err == nil && len(filtered) != 1 || err == nil && filtered[0] != unblocked {
			err = errors.New("filter did not observe pending hashes while the store was busy")
		}
		stateOpsDone <- err
	}()

	select {
	case err := <-stateOpsDone:
		require.NoError(t, err)
	case <-time.After(700 * time.Millisecond):
		close(release)
		t.Fatal("Block/Filter waited for the flush's store IO")
	}

	close(release)
	require.NoError(t, <-flushDone)

	filtered, err = m.Filter(ctx, []protocol.ID{flushing, duringFlush})
	require.NoError(t, err)
	require.Empty(t, filtered)

	require.NoError(t, m.Flush(ctx))
	require.Equal(t, [][]protocol.ID{{flushing}, {duringFlush}}, store.persistedBatches())
}

func TestBlockingBlocksAddedDuringFlushAreNotLost(t *testing.T) {
	store := newTestBloomStore()
	m := newTestBlockingManager(store)
	ctx := context.Background()
	first := blockingTestID(10)
	second := blockingTestID(11)

	_, err := m.Filter(ctx, nil)
	require.NoError(t, err)
	m.maxBufferSize = 1

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	store.setBeforeSync(func(context.Context) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	})

	firstDone := make(chan error, 1)
	go func() {
		firstDone <- m.Block(ctx, []protocol.ID{first}, false)
	}()
	waitForBlockingSignal(t, entered, "first automatic flush")

	secondDone := make(chan error, 1)
	go func() {
		secondDone <- m.Block(ctx, []protocol.ID{second}, false)
	}()
	select {
	case err := <-secondDone:
		require.NoError(t, err)
	case <-time.After(700 * time.Millisecond):
		close(release)
		t.Fatal("automatic Block waited for another flush to finish")
	}

	close(release)
	require.NoError(t, <-firstDone)

	m.mutex.Lock()
	_, secondPending := m.buffer[second]
	_, firstPending := m.buffer[first]
	m.mutex.Unlock()
	require.True(t, secondPending, "hash blocked during flush must remain pending")
	require.False(t, firstPending, "hash included in the committed flush must be released")
	require.Equal(t, [][]protocol.ID{{first}}, store.persistedBatches())

	require.NoError(t, m.Flush(ctx))
	require.Equal(t, [][]protocol.ID{{first}, {second}}, store.persistedBatches())

	filtered, err := m.Filter(ctx, []protocol.ID{first, second})
	require.NoError(t, err)
	require.Empty(t, filtered)
}

func TestBlockingFailedFlushRetainsBufferForRetry(t *testing.T) {
	store := newTestBloomStore()
	m := newTestBlockingManager(store)
	ctx := context.Background()
	hash := blockingTestID(21)

	_, err := m.Filter(ctx, nil)
	require.NoError(t, err)
	store.setFailures(1)

	require.Error(t, m.Block(ctx, []protocol.ID{hash}, true))
	require.Empty(t, store.persistedBatches())

	filtered, err := m.Filter(ctx, []protocol.ID{hash})
	require.NoError(t, err)
	require.Empty(t, filtered, "an uncommitted block must still be filtered from the buffer")

	require.NoError(t, m.Flush(ctx))
	require.Equal(t, [][]protocol.ID{{hash}}, store.persistedBatches())

	m.mutex.Lock()
	require.Empty(t, m.buffer)
	m.mutex.Unlock()
}

func TestBlockingFilterRefreshAppliesAnotherWritersDeltas(t *testing.T) {
	store := newTestBloomStore()
	m := newTestBlockingManager(store)
	ctx := context.Background()
	external := blockingTestID(30)
	candidate := blockingTestID(31)

	_, err := m.Filter(ctx, nil)
	require.NoError(t, err)
	store.addExternal(external)

	m.mutex.Lock()
	m.lastFlushedAt = time.Now().Add(-2 * time.Hour)
	m.mutex.Unlock()

	filtered, err := m.Filter(ctx, []protocol.ID{external, candidate})
	require.NoError(t, err)
	require.Equal(t, []protocol.ID{candidate}, filtered)
	require.Empty(t, store.persistedBatches())

	m.mutex.Lock()
	defer m.mutex.Unlock()
	require.Equal(t, uint64(2), m.cursor.AppliedVersion)
	require.Equal(t, uint64(1), m.cursor.SnapshotVersion)
}

func TestBlockingFilterReloadsAfterAnotherWriterCheckpoint(t *testing.T) {
	store := newTestBloomStore()
	m := newTestBlockingManager(store)
	ctx := context.Background()
	external := blockingTestID(40)

	_, err := m.Filter(ctx, nil)
	require.NoError(t, err)
	store.addExternal(external)
	store.checkpoint()

	m.mutex.Lock()
	m.lastFlushedAt = time.Now().Add(-2 * time.Hour)
	m.mutex.Unlock()

	filtered, err := m.Filter(ctx, []protocol.ID{external})
	require.NoError(t, err)
	require.Empty(t, filtered)

	m.mutex.Lock()
	defer m.mutex.Unlock()
	require.Equal(t, uint64(2), m.cursor.AppliedVersion)
	require.Equal(t, uint64(2), m.cursor.SnapshotVersion)
}
