package blocking

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/protocol"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// These tests run against a disposable PostgreSQL database with all goose
// migrations applied. They truncate blocking tables and unlink their large
// objects, so never point BITMAGNET_TEST_DATABASE_URL at a real deployment.
func newBlockingIntegrationPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("BITMAGNET_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("BITMAGNET_TEST_DATABASE_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	pool, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	_, err = pool.Exec(ctx, "SELECT lo_unlink(oid) FROM bloom_filters WHERE oid IS NOT NULL")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "TRUNCATE bloom_filter_deltas, bloom_filters")
	require.NoError(t, err)

	return pool
}

func TestPostgresBloomStoreAppendsDeltasAndSharesUpdates(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pool := newBlockingIntegrationPool(t)
	store := newPostgresBloomStore(pool)
	first := newTestBlockingManager(store)
	firstHash := blockingTestID(101)
	secondHash := blockingTestID(102)
	thirdHash := blockingTestID(103)
	candidate := blockingTestID(104)
	secondCandidate := blockingTestID(105)

	_, err := first.Filter(ctx, nil)
	require.NoError(t, err)
	require.Equal(t, 0, bloomFilterRowCount(t, ctx, pool))

	require.NoError(t, first.Block(ctx, []protocol.ID{firstHash}, true))
	require.Equal(t, 1, bloomFilterRowCount(t, ctx, pool))
	version, snapshotVersion, hasOID := bloomFilterMeta(t, ctx, pool)
	require.Equal(t, int64(1), version)
	require.Equal(t, int64(1), snapshotVersion)
	require.True(t, hasOID)
	require.Equal(t, 0, bloomDeltaCount(t, ctx, pool))
	initialDigest := bloomSnapshotDigest(t, ctx, pool)

	require.NoError(t, first.Block(ctx, []protocol.ID{secondHash}, true))
	version, snapshotVersion, _ = bloomFilterMeta(t, ctx, pool)
	require.Equal(t, int64(2), version)
	require.Equal(t, int64(1), snapshotVersion)
	require.Equal(t, 1, bloomDeltaCount(t, ctx, pool))
	require.Equal(t, initialDigest, bloomSnapshotDigest(t, ctx, pool), "a normal flush must not rewrite the large snapshot")

	second := newTestBlockingManager(store)
	filtered, err := second.Filter(ctx, []protocol.ID{firstHash, secondHash, candidate})
	require.NoError(t, err)
	require.Equal(t, []protocol.ID{candidate}, filtered)

	require.NoError(t, second.Block(ctx, []protocol.ID{thirdHash}, true))
	version, snapshotVersion, _ = bloomFilterMeta(t, ctx, pool)
	require.Equal(t, int64(3), version)
	require.Equal(t, int64(1), snapshotVersion)
	require.Equal(t, 2, bloomDeltaCount(t, ctx, pool))
	require.Equal(t, initialDigest, bloomSnapshotDigest(t, ctx, pool))

	first.mutex.Lock()
	first.lastFlushedAt = time.Now().Add(-2 * time.Hour)
	first.mutex.Unlock()
	filtered, err = first.Filter(ctx, []protocol.ID{thirdHash, secondCandidate})
	require.NoError(t, err)
	require.Equal(t, []protocol.ID{secondCandidate}, filtered, "an existing manager must catch up on another writer's delta")

	first.mutex.Lock()
	require.Equal(t, uint64(3), first.cursor.AppliedVersion)
	require.Equal(t, uint64(1), first.cursor.SnapshotVersion)
	first.mutex.Unlock()
}

func TestPostgresBloomStoreCheckpointsAfterDeltaThreshold(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool := newBlockingIntegrationPool(t)
	store := newPostgresBloomStore(pool)
	m := newTestBlockingManager(store)

	_, err := m.Filter(ctx, nil)
	require.NoError(t, err)

	hashes := []protocol.ID{blockingTestID(120)}
	require.NoError(t, m.Block(ctx, hashes, true))
	initialDigest := bloomSnapshotDigest(t, ctx, pool)

	// Add all but the last batch before a checkpoint. The snapshot must stay
	// byte-for-byte unchanged while these deltas accumulate.
	for i := byte(121); i < 184; i++ {
		hash := blockingTestID(i)
		hashes = append(hashes, hash)
		require.NoError(t, m.Block(ctx, []protocol.ID{hash}, true))
	}
	version, snapshotVersion, _ := bloomFilterMeta(t, ctx, pool)
	require.Equal(t, int64(64), version)
	require.Equal(t, int64(1), snapshotVersion)
	require.Equal(t, 63, bloomDeltaCount(t, ctx, pool))
	require.Equal(t, initialDigest, bloomSnapshotDigest(t, ctx, pool))

	checkpointHash := blockingTestID(184)
	hashes = append(hashes, checkpointHash)
	require.NoError(t, m.Block(ctx, []protocol.ID{checkpointHash}, true))
	version, snapshotVersion, _ = bloomFilterMeta(t, ctx, pool)
	require.Equal(t, int64(65), version)
	require.Equal(t, int64(65), snapshotVersion)
	require.Equal(t, 0, bloomDeltaCount(t, ctx, pool))
	checkpointDigest := bloomSnapshotDigest(t, ctx, pool)
	require.NotEqual(t, initialDigest, checkpointDigest)

	candidate := blockingTestID(185)
	reader := newTestBlockingManager(store)
	filtered, err := reader.Filter(ctx, append(append([]protocol.ID(nil), hashes...), candidate))
	require.NoError(t, err)
	require.Equal(t, []protocol.ID{candidate}, filtered)

	extraHash := blockingTestID(186)
	require.NoError(t, m.Block(ctx, []protocol.ID{extraHash}, true))
	version, snapshotVersion, _ = bloomFilterMeta(t, ctx, pool)
	require.Equal(t, int64(66), version)
	require.Equal(t, int64(65), snapshotVersion)
	require.Equal(t, 1, bloomDeltaCount(t, ctx, pool))
	require.Equal(t, checkpointDigest, bloomSnapshotDigest(t, ctx, pool), "the next delta after a checkpoint must not rewrite the snapshot")
}

func bloomFilterRowCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int {
	t.Helper()
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM bloom_filters").Scan(&count))
	return count
}

func bloomFilterMeta(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (int64, int64, bool) {
	t.Helper()
	var version, snapshotVersion int64
	var hasOID bool
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT version, snapshot_version, oid IS NOT NULL FROM bloom_filters WHERE key = $1",
		blockedTorrentsBloomFilterKey).Scan(&version, &snapshotVersion, &hasOID))
	return version, snapshotVersion, hasOID
}

func bloomDeltaCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int {
	t.Helper()
	var count int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*) FROM bloom_filter_deltas WHERE key = $1",
		blockedTorrentsBloomFilterKey).Scan(&count))
	return count
}

func bloomSnapshotDigest(t *testing.T, ctx context.Context, pool *pgxpool.Pool) string {
	t.Helper()
	var digest string
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT md5(lo_get(oid)) FROM bloom_filters WHERE key = $1",
		blockedTorrentsBloomFilterKey).Scan(&digest))
	return digest
}
