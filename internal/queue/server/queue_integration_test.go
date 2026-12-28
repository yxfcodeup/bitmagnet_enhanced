package server

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/database/dao"
	"github.com/bitmagnet-io/bitmagnet/internal/model"
	"github.com/bitmagnet-io/bitmagnet/internal/queue/handler"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// These tests expect a disposable database with all goose migrations applied
// and truncate queue_jobs. Never point BITMAGNET_TEST_DATABASE_URL at a real
// deployment.
type queueIntegrationEnv struct {
	pool  *pgxpool.Pool
	query *dao.Query
}

func newQueueIntegrationEnv(t *testing.T, ctx context.Context) queueIntegrationEnv {
	t.Helper()
	url := os.Getenv("BITMAGNET_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("BITMAGNET_TEST_DATABASE_URL is not set")
	}

	pool, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	_, err = pool.Exec(ctx, "TRUNCATE queue_jobs")
	require.NoError(t, err)

	db, err := gorm.Open(postgres.Open(url), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	return queueIntegrationEnv{pool: pool, query: dao.Use(db)}
}

func insertQueueIntegrationJob(
	t *testing.T,
	ctx context.Context,
	env queueIntegrationEnv,
	id string,
	queueName string,
	status string,
	priority int,
	runAfter time.Time,
	maxRetries int,
) {
	t.Helper()
	_, err := env.pool.Exec(ctx,
		`INSERT INTO queue_jobs
		   (id, fingerprint, queue, status, payload, retries, max_retries,
		    run_after, archival_duration, created_at, priority)
		 VALUES ($1, $2, $3, $4::queue_job_status, '{}'::jsonb, 0, $5,
		         $6, interval '7 days', now(), $7)`,
		id, id, queueName, status, maxRetries, runAfter, priority)
	require.NoError(t, err)
}

func TestQueueFinalizeCannotOverwriteNewLeaseOwner(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newQueueIntegrationEnv(t, ctx)
	queueName := "lease_race_queue"
	jobID := "lease-race-job"
	insertQueueIntegrationJob(t, ctx, env, jobID, queueName, "pending", 0, time.Now().Add(-time.Second), 3)

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseFirst) }) }
	t.Cleanup(release)

	first := &serverHandler{
		Handler: handler.Handler{
			Queue:      queueName,
			JobTimeout: 20 * time.Second,
			Handle: func(ctx context.Context, _ model.QueueJob) error {
				close(firstEntered)
				select {
				case <-releaseFirst:
					return errors.New("stale attempt failed")
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		},
		query:  env.query,
		logger: zap.NewNop().Sugar(),
	}

	type handleResult struct {
		jobID     string
		processed bool
		err       error
	}
	firstResult := make(chan handleResult, 1)
	go func() {
		id, processed, err := first.handleJob(ctx)
		firstResult <- handleResult{jobID: id, processed: processed, err: err}
	}()

	select {
	case <-firstEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("first worker did not start executing the job")
	}

	var leaseID string
	var firstRunAfter time.Time
	require.NoError(t, env.pool.QueryRow(ctx,
		"SELECT lease_id, run_after FROM queue_jobs WHERE id = $1", jobID).Scan(&leaseID, &firstRunAfter))
	require.NotEmpty(t, leaseID)
	require.True(t, firstRunAfter.After(time.Now()), "claim must reserve the job with a future lease")

	// Simulate the lease expiring while the first handler is still running.
	_, err := env.pool.Exec(ctx,
		"UPDATE queue_jobs SET run_after = now() - interval '1 second' WHERE id = $1", jobID)
	require.NoError(t, err)

	secondCalls := 0
	second := &serverHandler{
		Handler: handler.Handler{
			Queue:      queueName,
			JobTimeout: 20 * time.Second,
			Handle: func(context.Context, model.QueueJob) error {
				secondCalls++
				return nil
			},
		},
		query:  env.query,
		logger: zap.NewNop().Sugar(),
	}
	claimedID, processed, err := second.handleJob(ctx)
	require.NoError(t, err)
	require.Equal(t, jobID, claimedID)
	require.True(t, processed)
	require.Equal(t, 1, secondCalls)

	var statusAfterSecond string
	var retries int
	var errorAfterSecond sql.NullString
	var ranAtBefore sql.NullTime
	var archiveBefore sql.NullTime
	var leaseAfterSecond sql.NullString
	var runAfterSecond time.Time
	require.NoError(t, env.pool.QueryRow(ctx,
		`SELECT status::text, retries, error, ran_at, archive_after, lease_id, run_after
		 FROM queue_jobs WHERE id = $1`, jobID).
		Scan(&statusAfterSecond, &retries, &errorAfterSecond, &ranAtBefore, &archiveBefore, &leaseAfterSecond, &runAfterSecond))
	require.Equal(t, "processed", statusAfterSecond)
	require.Equal(t, 0, retries)
	require.False(t, errorAfterSecond.Valid)
	require.True(t, ranAtBefore.Valid)
	require.True(t, archiveBefore.Valid)
	require.Equal(t, 7*24*time.Hour, archiveBefore.Time.Sub(ranAtBefore.Time))
	require.False(t, leaseAfterSecond.Valid, "finalization must release the lease token")

	// Let the stale worker finish. Its failure would previously have reset the
	// processed job to retry with an error and a backoff.
	release()
	select {
	case result := <-firstResult:
		require.Equal(t, jobID, result.jobID)
		require.False(t, result.processed)
		require.ErrorIs(t, result.err, ErrJobLeaseLost)
	case <-time.After(3 * time.Second):
		t.Fatal("stale worker did not finish finalization")
	}

	var statusAfterStale string
	var retriesAfterStale int
	var errorAfterStale sql.NullString
	var ranAtAfter sql.NullTime
	var archiveAfter sql.NullTime
	var leaseAfterStale sql.NullString
	var runAfterStale time.Time
	require.NoError(t, env.pool.QueryRow(ctx,
		`SELECT status::text, retries, error, ran_at, archive_after, lease_id, run_after
		 FROM queue_jobs WHERE id = $1`, jobID).
		Scan(&statusAfterStale, &retriesAfterStale, &errorAfterStale, &ranAtAfter, &archiveAfter, &leaseAfterStale, &runAfterStale))
	require.Equal(t, "processed", statusAfterStale)
	require.Equal(t, 0, retriesAfterStale)
	require.False(t, errorAfterStale.Valid)
	require.True(t, ranAtAfter.Time.Equal(ranAtBefore.Time))
	require.True(t, archiveAfter.Time.Equal(archiveBefore.Time))
	require.False(t, leaseAfterStale.Valid)
	require.True(t, runAfterStale.Equal(runAfterSecond))
}

func TestQueueClaimDeprioritizesRetriesAndHonorsPriority(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newQueueIntegrationEnv(t, ctx)
	queueName := "claim_order_queue"
	now := time.Now()
	insertQueueIntegrationJob(t, ctx, env, "retry-high", queueName, "retry", -100, now.Add(-4*time.Second), 3)
	insertQueueIntegrationJob(t, ctx, env, "pending-low", queueName, "pending", 20, now.Add(-3*time.Second), 3)
	insertQueueIntegrationJob(t, ctx, env, "pending-high", queueName, "pending", 5, now.Add(-2*time.Second), 3)

	h := &serverHandler{
		Handler: handler.Handler{
			Queue:      queueName,
			JobTimeout: 5 * time.Second,
			Handle:     func(context.Context, model.QueueJob) error { return nil },
		},
		query:  env.query,
		logger: zap.NewNop().Sugar(),
	}
	order := make([]string, 0, 3)
	for range 3 {
		jobID, processed, err := h.handleJob(ctx)
		require.NoError(t, err)
		require.True(t, processed)
		order = append(order, jobID)
	}
	require.Equal(t, []string{"pending-high", "pending-low", "retry-high"}, order)
}

func TestQueueGarbageCollectionUsesFinalizedArchiveDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newQueueIntegrationEnv(t, ctx)
	queueName := "gc_queue"
	now := time.Now()

	insert := func(id, status string, ranAt time.Time, archiveAfter time.Time) {
		_, err := env.pool.Exec(ctx,
			`INSERT INTO queue_jobs
			   (id, fingerprint, queue, status, payload, retries, max_retries,
			    run_after, ran_at, archival_duration, archive_after, created_at, priority)
			 VALUES ($1, $2, $3, $4::queue_job_status, '{}'::jsonb, 0, 0,
			         $5, $6, interval '7 days', $7, now(), 0)`,
			id, id, queueName, status, ranAt, ranAt, archiveAfter)
		require.NoError(t, err)
	}
	// insertLegacy mimics rows written by an old binary (or before the
	// archive_after backfill): terminal status, ran_at set, archive_after NULL.
	insertLegacy := func(id, status string, ranAt *time.Time) {
		_, err := env.pool.Exec(ctx,
			`INSERT INTO queue_jobs
			   (id, fingerprint, queue, status, payload, retries, max_retries,
			    run_after, ran_at, archival_duration, archive_after, created_at, priority)
			 VALUES ($1, $2, $3, $4::queue_job_status, '{}'::jsonb, 0, 0,
			         now(), $5, interval '7 days', NULL, now(), 0)`,
			id, id, queueName, status, ranAt)
		require.NoError(t, err)
	}
	insert("expired-processed", "processed", now.Add(-8*24*time.Hour), now.Add(-time.Hour))
	insert("expired-failed", "failed", now.Add(-8*24*time.Hour), now.Add(-2*time.Hour))
	insert("fresh-processed", "processed", now.Add(-time.Hour), now.Add(7*24*time.Hour))
	insert("stale-pending", "pending", now.Add(-8*24*time.Hour), now.Add(-time.Hour))
	legacyExpired := now.Add(-8 * 24 * time.Hour)
	insertLegacy("legacy-expired", "processed", &legacyExpired)
	insertLegacy("legacy-fresh", "processed", nil)
	insertLegacy("corrupt-pending", "pending", nil)

	s := server{query: env.query, logger: zap.NewNop().Sugar()}
	deleted, err := s.deleteExpiredQueueJobs(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(3), deleted, "expired rows with and without archive_after are both collected")

	rows, err := env.pool.Query(ctx, "SELECT id FROM queue_jobs ORDER BY id")
	require.NoError(t, err)
	remaining := make([]string, 0, 2)
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		remaining = append(remaining, id)
	}
	require.NoError(t, rows.Err())
	rows.Close()
	require.Equal(t, []string{"corrupt-pending", "fresh-processed", "legacy-fresh", "stale-pending"}, remaining)
}

func TestQueueClaimAndGCQueriesHaveMatchingIndexes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := newQueueIntegrationEnv(t, ctx)

	tx, err := env.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SET LOCAL enable_seqscan = off")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, "SET LOCAL plan_cache_mode = force_generic_plan")
	require.NoError(t, err)

	// These are the parameterized shapes emitted by GORM. The generic plan
	// matters because parameterized IN lists cannot prove a partial predicate.
	_, err = tx.Exec(ctx, `
		PREPARE blocking_claim_plan(text, timestamptz, bigint) AS
		SELECT * FROM queue_jobs
		WHERE queue_jobs.queue = $1
		  AND queue_jobs.run_after <= $2
		  AND queue_jobs.status IN ('pending', 'retry')
		ORDER BY queue_jobs.status = 'retry', queue_jobs.priority, queue_jobs.run_after, queue_jobs.id
		LIMIT $3
		FOR UPDATE SKIP LOCKED`)
	require.NoError(t, err)
	claimPlan := explainJSON(t, ctx, tx,
		"EXPLAIN (FORMAT JSON) EXECUTE blocking_claim_plan('plan_queue', now(), 1)")
	require.Contains(t, claimPlan, "queue_jobs_claim_idx")

	_, err = tx.Exec(ctx, `
		PREPARE blocking_gc_plan(timestamptz) AS
		DELETE FROM queue_jobs
		WHERE queue_jobs.status IN ('processed', 'failed')
		  AND queue_jobs.archive_after < $1::timestamptz`)
	require.NoError(t, err)
	gcPlan := explainJSON(t, ctx, tx,
		"EXPLAIN (FORMAT JSON) EXECUTE blocking_gc_plan(now())")
	require.Contains(t, gcPlan, "queue_jobs_archival_idx")
}

func explainJSON(t *testing.T, ctx context.Context, tx pgx.Tx, sql string) string {
	t.Helper()
	var plan []byte
	require.NoError(t, tx.QueryRow(ctx, sql).Scan(&plan))
	return string(plan)
}
