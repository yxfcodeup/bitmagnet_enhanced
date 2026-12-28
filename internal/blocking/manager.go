package blocking

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/bloom"
	"github.com/bitmagnet-io/bitmagnet/internal/protocol"
)

type Manager interface {
	Filter(ctx context.Context, hashes []protocol.ID) ([]protocol.ID, error)
	Block(ctx context.Context, hashes []protocol.ID, flush bool) error
	Flush(ctx context.Context) error
}

type manager struct {
	// mutex guards only in-memory state. It must never be held while doing database IO.
	mutex sync.Mutex
	// flushMutex serializes persistence. Ordinary Block and Filter calls use TryLock
	// so that an in-flight flush cannot stall them.
	flushMutex    sync.Mutex
	store         bloomStore
	buffer        map[protocol.ID]struct{}
	filter        *bloom.StableBloomFilter
	cursor        bloomCursor
	maxBufferSize int
	lastFlushedAt time.Time
	maxFlushWait  time.Duration
}

func (m *manager) Filter(ctx context.Context, hashes []protocol.ID) ([]protocol.ID, error) {
	for {
		m.mutex.Lock()
		if m.filter != nil {
			if m.shouldFlush() {
				m.mutex.Unlock()
				if _, err := m.flush(ctx, false); err != nil {
					return nil, err
				}
				m.mutex.Lock()
			}
			filtered := m.filterHashesLocked(hashes)
			m.mutex.Unlock()
			return filtered, nil
		}
		m.mutex.Unlock()

		// There is no filter to test yet, so the first load necessarily waits for
		// persistence state. The state mutex is not held during that wait.
		if _, err := m.flush(ctx, true); err != nil {
			return nil, err
		}
	}
}

func (m *manager) filterHashesLocked(hashes []protocol.ID) []protocol.ID {
	filtered := make([]protocol.ID, 0, len(hashes))

	for _, hash := range hashes {
		if _, ok := m.buffer[hash]; ok {
			continue
		}
		if m.filter.Test(hash[:]) {
			continue
		}
		filtered = append(filtered, hash)
	}

	return filtered
}

func (m *manager) Block(ctx context.Context, hashes []protocol.ID, flush bool) error {
	m.mutex.Lock()
	if m.buffer == nil {
		m.buffer = make(map[protocol.ID]struct{}, len(hashes))
	}
	for _, hash := range hashes {
		m.buffer[hash] = struct{}{}
	}
	shouldFlush := flush || m.shouldFlush()
	m.mutex.Unlock()

	if !shouldFlush {
		return nil
	}

	// An explicit flush waits until its hashes are durable. Automatic flushes
	// leave persistence to the goroutine already performing it.
	if _, err := m.flush(ctx, flush); err != nil {
		return err
	}

	return nil
}

func (m *manager) Flush(ctx context.Context) error {
	m.mutex.Lock()
	empty := len(m.buffer) == 0
	m.mutex.Unlock()
	if empty {
		return nil
	}

	if _, err := m.flush(ctx, true); err != nil {
		return err
	}

	return nil
}

// flush persists a snapshot of the pending buffer and publishes the result.
// DB IO happens without the state mutex; the snapshot stays in the buffer (and
// therefore visible to Filter) until persistence succeeds.
func (m *manager) flush(ctx context.Context, wait bool) (bool, error) {
	if wait {
		m.flushMutex.Lock()
	} else if !m.flushMutex.TryLock() {
		return false, nil
	}
	defer m.flushMutex.Unlock()

	m.mutex.Lock()
	pending := slices.Collect(maps.Keys(m.buffer))
	req := bloomSyncRequest{
		Pending:   pending,
		HasFilter: m.filter != nil,
		Cursor:    m.cursor,
	}
	m.mutex.Unlock()

	resp, err := m.store.Sync(ctx, req)
	if err != nil {
		return true, err
	}

	m.mutex.Lock()
	defer m.mutex.Unlock()

	if resp.Filter != nil {
		m.filter = resp.Filter
	} else {
		if m.filter == nil {
			return true, errors.New("blocking filter store returned no filter while initializing")
		}
		// The stored snapshot still matches our filter. Catch up with deltas
		// appended by other instances and with the hashes just persisted.
		for _, hash := range resp.Applied {
			m.filter.Add(hash[:])
		}
	}

	m.cursor = resp.Cursor
	for _, hash := range pending {
		delete(m.buffer, hash)
	}
	m.lastFlushedAt = time.Now()

	return true, nil
}

func (m *manager) shouldFlush() bool {
	return len(m.buffer) >= m.maxBufferSize || time.Since(m.lastFlushedAt) >= m.maxFlushWait
}
