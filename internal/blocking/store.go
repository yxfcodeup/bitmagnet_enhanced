package blocking

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/bloom"
	"github.com/bitmagnet-io/bitmagnet/internal/protocol"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	blockedTorrentsBloomFilterKey = "blocked_torrents"
	blockingHashBytes             = len(protocol.ID{})
	// A checkpoint still rewrites the snapshot, but only after this many delta
	// batches have accumulated. Normal flushes only append the new hashes.
	bloomCheckpointInterval uint64 = 64
)

type bloomCursor struct {
	OID             uint32
	AppliedVersion  uint64
	SnapshotVersion uint64
}

type bloomSyncRequest struct {
	Pending   []protocol.ID
	HasFilter bool
	// Cursor identifies the snapshot and deltas already in the caller's filter.
	Cursor bloomCursor
}

type bloomSyncResponse struct {
	// Filter is set when the caller needs a new snapshot (initial load, or
	// another instance checkpointed while this filter was cached).
	Filter *bloom.StableBloomFilter
	// Applied contains deltas (and pending hashes appended by this call) to add
	// to the caller's existing filter when Filter is nil.
	Applied []protocol.ID
	Cursor  bloomCursor
}

// bloomStore separates the manager's in-memory synchronization from its
// persistence mechanism so that lock behavior can be tested without a database.
type bloomStore interface {
	Sync(ctx context.Context, req bloomSyncRequest) (bloomSyncResponse, error)
}

type postgresBloomStore struct {
	pool *pgxpool.Pool
}

func newPostgresBloomStore(pool *pgxpool.Pool) bloomStore {
	return &postgresBloomStore{pool: pool}
}

type bloomMetadata struct {
	oid             sql.NullInt32
	version         int64
	snapshotVersion int64
}

// Sync commits pending hashes to the filter log. With an up-to-date cursor it
// writes one small delta row and returns only the missing hashes, avoiding both
// reading and rewriting the full snapshot. The advisory lock serializes writers
// and checkpoint/read pairs across instances without holding it on a pool-wide
// local mutex.
func (s *postgresBloomStore) Sync(ctx context.Context, req bloomSyncRequest) (resp bloomSyncResponse, err error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadWrite})
	if err != nil {
		return resp, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()

	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", blockedTorrentsBloomFilterKey); err != nil {
		return resp, fmt.Errorf("failed to lock bloom filter: %w", err)
	}

	meta, found, err := readBloomMetadata(ctx, tx)
	if err != nil {
		return resp, err
	}

	if !found || !meta.oid.Valid {
		working := bloom.NewDefaultStableBloomFilter()
		applyBloomHashes(working, req.Pending)

		if len(req.Pending) == 0 {
			// Nothing has ever been persisted. An empty filter is still useful
			// to callers, but there is no need to create a row until something
			// is actually blocked.
			resp = bloomSyncResponse{Filter: working}
			if err = commitBloomTransaction(ctx, tx); err != nil {
				return bloomSyncResponse{}, err
			}
			return resp, nil
		}

		oid, writeErr := writeNewBloomSnapshot(ctx, tx, working)
		if writeErr != nil {
			return resp, writeErr
		}
		now := time.Now()
		if !found {
			_, err = tx.Exec(ctx,
				`INSERT INTO bloom_filters (key, oid, created_at, updated_at, version, snapshot_version)
				 VALUES ($1, $2, $3, $4, 1, 1)`,
				blockedTorrentsBloomFilterKey, oid, now, now)
			if err != nil {
				return resp, fmt.Errorf("failed to save new bloom filter record: %w", err)
			}
		} else {
			_, err = tx.Exec(ctx,
				`UPDATE bloom_filters
				 SET oid = $1, version = 1, snapshot_version = 1, updated_at = $2
				 WHERE key = $3`,
				oid, now, blockedTorrentsBloomFilterKey)
			if err != nil {
				return resp, fmt.Errorf("failed to save bloom filter snapshot: %w", err)
			}
		}

		resp = bloomSyncResponse{
			Filter: working,
			Cursor: bloomCursor{OID: oid, AppliedVersion: 1, SnapshotVersion: 1},
		}
		if err = commitBloomTransaction(ctx, tx); err != nil {
			return bloomSyncResponse{}, err
		}
		return resp, nil
	}

	oid := uint32(meta.oid.Int32)
	version := uint64(meta.version)
	snapshotVersion := uint64(meta.snapshotVersion)

	needsSnapshot := !req.HasFilter ||
		req.Cursor.OID != oid ||
		req.Cursor.SnapshotVersion != snapshotVersion ||
		req.Cursor.AppliedVersion > version

	if needsSnapshot {
		working, loadErr := readBloomSnapshot(ctx, tx, oid)
		if loadErr != nil {
			return resp, loadErr
		}
		if loadErr = applyBloomDeltas(ctx, tx, working, snapshotVersion, version); loadErr != nil {
			return resp, loadErr
		}
		applyBloomHashes(working, req.Pending)

		if len(req.Pending) == 0 {
			resp = bloomSyncResponse{
				Filter: working,
				Cursor: bloomCursor{OID: oid, AppliedVersion: version, SnapshotVersion: snapshotVersion},
			}
			if err = commitBloomTransaction(ctx, tx); err != nil {
				return bloomSyncResponse{}, err
			}
			return resp, nil
		}

		newVersion := version + 1
		if newVersion-snapshotVersion >= bloomCheckpointInterval {
			newSnapshotVersion, checkpointErr := checkpointBloom(ctx, tx, oid, working, newVersion)
			if checkpointErr != nil {
				return resp, checkpointErr
			}
			resp = bloomSyncResponse{
				Filter: working,
				Cursor: bloomCursor{OID: oid, AppliedVersion: newVersion, SnapshotVersion: newSnapshotVersion},
			}
			if err = commitBloomTransaction(ctx, tx); err != nil {
				return bloomSyncResponse{}, err
			}
			return resp, nil
		}

		if err = appendBloomDelta(ctx, tx, newVersion, req.Pending); err != nil {
			return resp, err
		}
		resp = bloomSyncResponse{
			Filter: working,
			Cursor: bloomCursor{OID: oid, AppliedVersion: newVersion, SnapshotVersion: snapshotVersion},
		}
		if err = commitBloomTransaction(ctx, tx); err != nil {
			return bloomSyncResponse{}, err
		}
		return resp, nil
	}

	if len(req.Pending) > 0 && version+1-snapshotVersion >= bloomCheckpointInterval {
		working, loadErr := readBloomSnapshot(ctx, tx, oid)
		if loadErr != nil {
			return resp, loadErr
		}
		if loadErr = applyBloomDeltas(ctx, tx, working, snapshotVersion, version); loadErr != nil {
			return resp, loadErr
		}
		applyBloomHashes(working, req.Pending)

		newVersion := version + 1
		newSnapshotVersion, checkpointErr := checkpointBloom(ctx, tx, oid, working, newVersion)
		if checkpointErr != nil {
			return resp, checkpointErr
		}
		resp = bloomSyncResponse{
			Filter: working,
			Cursor: bloomCursor{OID: oid, AppliedVersion: newVersion, SnapshotVersion: newSnapshotVersion},
		}
		if err = commitBloomTransaction(ctx, tx); err != nil {
			return bloomSyncResponse{}, err
		}
		return resp, nil
	}

	applied, readErr := readBloomDeltas(ctx, tx, req.Cursor.AppliedVersion, version)
	if readErr != nil {
		return resp, readErr
	}

	if len(req.Pending) == 0 {
		resp = bloomSyncResponse{
			Applied: applied,
			Cursor:  bloomCursor{OID: oid, AppliedVersion: version, SnapshotVersion: snapshotVersion},
		}
		if err = commitBloomTransaction(ctx, tx); err != nil {
			return bloomSyncResponse{}, err
		}
		return resp, nil
	}

	newVersion := version + 1
	if err = appendBloomDelta(ctx, tx, newVersion, req.Pending); err != nil {
		return resp, err
	}
	resp = bloomSyncResponse{
		Applied: append(applied, req.Pending...),
		Cursor:  bloomCursor{OID: oid, AppliedVersion: newVersion, SnapshotVersion: snapshotVersion},
	}
	if err = commitBloomTransaction(ctx, tx); err != nil {
		return bloomSyncResponse{}, err
	}
	return resp, nil
}

func commitBloomTransaction(ctx context.Context, tx pgx.Tx) error {
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit bloom filter transaction: %w", err)
	}
	return nil
}

func readBloomMetadata(ctx context.Context, tx pgx.Tx) (bloomMetadata, bool, error) {
	var meta bloomMetadata
	err := tx.QueryRow(ctx,
		`SELECT oid, version, snapshot_version
		 FROM bloom_filters
		 WHERE key = $1
		 FOR UPDATE`,
		blockedTorrentsBloomFilterKey).Scan(&meta.oid, &meta.version, &meta.snapshotVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return meta, false, nil
	}
	if err != nil {
		return meta, false, fmt.Errorf("failed to get bloom filter metadata: %w", err)
	}
	if meta.version < 0 || meta.snapshotVersion < 0 || meta.snapshotVersion > meta.version {
		return meta, false, fmt.Errorf("invalid bloom filter versions: snapshot=%d current=%d",
			meta.snapshotVersion, meta.version)
	}
	return meta, true, nil
}

// readBloomSnapshot only reads the serialized base. Deltas newer than
// snapshot_version are applied separately by applyBloomDeltas.
func readBloomSnapshot(ctx context.Context, tx pgx.Tx, oid uint32) (*bloom.StableBloomFilter, error) {
	lobs := tx.LargeObjects()
	obj, err := lobs.Open(ctx, oid, pgx.LargeObjectModeRead)
	if err != nil {
		return nil, fmt.Errorf("failed to open bloom filter snapshot for reading: %w", err)
	}
	// The embedded BoomFilters value needs its hash field initialized even
	// though ReadFrom replaces the serialized part.
	filter := bloom.NewDefaultStableBloomFilter()
	_, readErr := filter.ReadFrom(obj)
	closeErr := obj.Close()
	if readErr != nil {
		return nil, fmt.Errorf("failed to read bloom filter snapshot: %w", readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("failed to close bloom filter snapshot: %w", closeErr)
	}
	return filter, nil
}

func writeNewBloomSnapshot(ctx context.Context, tx pgx.Tx, filter *bloom.StableBloomFilter) (uint32, error) {
	lobs := tx.LargeObjects()
	oid, err := lobs.Create(ctx, 0)
	if err != nil {
		return 0, fmt.Errorf("failed to create bloom filter snapshot: %w", err)
	}
	if err = writeBloomSnapshot(ctx, tx, oid, filter); err != nil {
		return 0, err
	}
	return oid, nil
}

func writeBloomSnapshot(ctx context.Context, tx pgx.Tx, oid uint32, filter *bloom.StableBloomFilter) error {
	lobs := tx.LargeObjects()
	obj, err := lobs.Open(ctx, oid, pgx.LargeObjectModeRead|pgx.LargeObjectModeWrite)
	if err != nil {
		return fmt.Errorf("failed to open bloom filter snapshot for writing: %w", err)
	}
	if _, err = obj.Seek(0, io.SeekStart); err != nil {
		_ = obj.Close()
		return fmt.Errorf("failed to seek bloom filter snapshot: %w", err)
	}
	written, writeErr := filter.WriteTo(obj)
	if writeErr == nil {
		writeErr = obj.Truncate(written)
	}
	closeErr := obj.Close()
	if writeErr != nil {
		return fmt.Errorf("failed to write bloom filter snapshot: %w", writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("failed to close bloom filter snapshot: %w", closeErr)
	}
	return nil
}

// checkpointBloom folds all deltas into the base snapshot in place. It uses one
// large object and never changes its oid; readers detect the new snapshot by its
// increased snapshot_version.
func checkpointBloom(
	ctx context.Context,
	tx pgx.Tx,
	oid uint32,
	filter *bloom.StableBloomFilter,
	newVersion uint64,
) (uint64, error) {
	if err := writeBloomSnapshot(ctx, tx, oid, filter); err != nil {
		return 0, err
	}
	_, err := tx.Exec(ctx,
		`UPDATE bloom_filters
		 SET version = $1, snapshot_version = $1, updated_at = $2
		 WHERE key = $3`,
		int64(newVersion), time.Now(), blockedTorrentsBloomFilterKey)
	if err != nil {
		return 0, fmt.Errorf("failed to update bloom filter checkpoint: %w", err)
	}
	_, err = tx.Exec(ctx,
		`DELETE FROM bloom_filter_deltas WHERE key = $1 AND version <= $2`,
		blockedTorrentsBloomFilterKey, int64(newVersion))
	if err != nil {
		return 0, fmt.Errorf("failed to prune bloom filter deltas: %w", err)
	}
	return newVersion, nil
}

// appendBloomDelta records one batch and advances the current version in the
// same transaction. The snapshot itself is left untouched.
func appendBloomDelta(
	ctx context.Context,
	tx pgx.Tx,
	newVersion uint64,
	hashes []protocol.ID,
) error {
	if len(hashes) == 0 {
		return nil
	}
	encoded, err := encodeBloomHashes(hashes)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO bloom_filter_deltas (key, version, hashes) VALUES ($1, $2, $3)`,
		blockedTorrentsBloomFilterKey, int64(newVersion), encoded)
	if err != nil {
		return fmt.Errorf("failed to append bloom filter delta: %w", err)
	}
	_, err = tx.Exec(ctx,
		`UPDATE bloom_filters SET version = $1, updated_at = $2 WHERE key = $3`,
		int64(newVersion), time.Now(), blockedTorrentsBloomFilterKey)
	if err != nil {
		return fmt.Errorf("failed to advance bloom filter version: %w", err)
	}
	return nil
}

func applyBloomDeltas(
	ctx context.Context,
	tx pgx.Tx,
	filter *bloom.StableBloomFilter,
	afterVersion uint64,
	throughVersion uint64,
) error {
	hashes, err := readBloomDeltas(ctx, tx, afterVersion, throughVersion)
	if err != nil {
		return err
	}
	applyBloomHashes(filter, hashes)
	return nil
}

func readBloomDeltas(
	ctx context.Context,
	tx pgx.Tx,
	afterVersion uint64,
	throughVersion uint64,
) ([]protocol.ID, error) {
	hashes := make([]protocol.ID, 0)
	if afterVersion >= throughVersion {
		return hashes, nil
	}
	rows, err := tx.Query(ctx,
		`SELECT hashes
		 FROM bloom_filter_deltas
		 WHERE key = $1 AND version > $2 AND version <= $3
		 ORDER BY version`,
		blockedTorrentsBloomFilterKey, int64(afterVersion), int64(throughVersion))
	if err != nil {
		return nil, fmt.Errorf("failed to read bloom filter deltas: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var encoded []byte
		if err = rows.Scan(&encoded); err != nil {
			return nil, fmt.Errorf("failed to scan bloom filter delta: %w", err)
		}
		batch, decodeErr := decodeBloomHashes(encoded)
		if decodeErr != nil {
			return nil, decodeErr
		}
		hashes = append(hashes, batch...)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate bloom filter deltas: %w", err)
	}
	return hashes, nil
}

func encodeBloomHashes(hashes []protocol.ID) ([]byte, error) {
	encoded := make([]byte, len(hashes)*blockingHashBytes)
	for i := range hashes {
		offset := i * blockingHashBytes
		if copy(encoded[offset:offset+blockingHashBytes], hashes[i][:]) != blockingHashBytes {
			return nil, errors.New("failed to encode blocking hash")
		}
	}
	return encoded, nil
}

func decodeBloomHashes(encoded []byte) ([]protocol.ID, error) {
	if len(encoded)%blockingHashBytes != 0 {
		return nil, fmt.Errorf("invalid encoded blocking hashes length: %d", len(encoded))
	}
	hashes := make([]protocol.ID, len(encoded)/blockingHashBytes)
	for i := range hashes {
		offset := i * blockingHashBytes
		copy(hashes[i][:], encoded[offset:offset+blockingHashBytes])
	}
	return hashes, nil
}

func applyBloomHashes(filter *bloom.StableBloomFilter, hashes []protocol.ID) {
	for _, hash := range hashes {
		filter.Add(hash[:])
	}
}
