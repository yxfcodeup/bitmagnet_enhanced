// the listener connection code has been disabled:
// it would rarely be used anyway since a delay is now added to crawler jobs;
// if re-enabled in the future, some work is needed to gracefully handle disconnection

package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/database/dao"
	"github.com/bitmagnet-io/bitmagnet/internal/model"
	"github.com/bitmagnet-io/bitmagnet/internal/queue/handler"
	"github.com/jackc/pgx/v5/pgconn"
	"go.uber.org/zap"
	"golang.org/x/sync/semaphore"
	"gorm.io/gen"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type server struct {
	stopped chan struct{}
	query   *dao.Query
	// pool       *pgxpool.Pool
	handlers   []handler.Handler
	gcInterval time.Duration
	logger     *zap.SugaredLogger
}

func (s *server) Start(ctx context.Context) (err error) {
	ctx, cancel := context.WithCancel(ctx)

	defer func() {
		if err != nil {
			cancel()
		}
	}()
	// pListenerConn, listenerConnErr := s.newListenerConn(ctx)
	// if listenerConnErr != nil {
	// 	err = listenerConnErr
	// 	return
	// }
	// listenerConn := pListenerConn.Conn()
	handlers := make([]serverHandler, len(s.handlers))
	listenerChans := make(map[string]chan pgconn.Notification)

	for i, h := range s.handlers {
		listenerChan := make(chan pgconn.Notification)
		sh := serverHandler{
			Handler: h,
			sem:     semaphore.NewWeighted(int64(h.Concurrency)),
			query:   s.query,
			// listenerConn: listenerConn,
			listenerChan: listenerChan,
			logger:       s.logger.With("queue", h.Queue),
		}
		handlers[i] = sh
		listenerChans[h.Queue] = listenerChan
		// if _, listenErr := listenerConn.Exec(ctx, fmt.Sprintf(`LISTEN %q`, h.Queue)); listenErr != nil {
		//	err = listenErr
		//	return
		//}
		go sh.start(ctx)
	}

	go func() {
		for {
			select {
			case <-s.stopped:
				cancel()
			case <-ctx.Done():
				// pListenerConn.Release()
				return
			}
		}
	}()
	// go func() {
	// 	for {
	// 		select {
	// 		case <-ctx.Done():
	// 			return
	// 		default:
	// 			notification, waitErr := listenerConn.WaitForNotification(ctx)
	// 			if waitErr != nil {
	// 				if !errors.Is(waitErr, context.Canceled) {
	// 					s.logger.Errorf("Error waiting for notification: %s", waitErr)
	// 				}
	// 				continue
	// 			}
	// 			ch, ok := listenerChans[notification.Channel]
	// 			if !ok {
	// 				s.logger.Errorf("Received notification for unknown channel: %s", notification.Channel)
	// 				continue
	// 			}
	// 			select {
	// 			case <-ctx.Done():
	// 				return
	// 			case ch <- *notification:
	// 				continue
	// 			}
	// 		}
	// 	}
	// }()
	go s.runGarbageCollection(ctx)

	return
}

// func (s *server) newListenerConn(ctx context.Context) (*pgxpool.Conn, error) {
//	conn, err := s.pool.Acquire(ctx)
//	if err != nil {
//		return nil, err
//	}
//	_, err = conn.Exec(ctx, "SET idle_in_transaction_session_timeout = 0")
//	if err != nil {
//		return nil, err
//	}
//	return conn, nil
//}

func (s *server) runGarbageCollection(ctx context.Context) {
	for {
		deleted, err := s.deleteExpiredQueueJobs(ctx)
		if err != nil {
			s.logger.Errorw("error deleting old queue jobs", "error", err)
		} else if deleted > 0 {
			s.logger.Debugw("deleted old queue jobs", "count", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.gcInterval):
			continue
		}
	}
}

func (s *server) deleteExpiredQueueJobs(ctx context.Context) (int64, error) {
	// Keep the status values as literals: the GC index is partial, and a
	// parameterized IN list cannot be matched against its predicate in a generic
	// prepared plan.
	now := time.Now()

	// New rows: hits queue_jobs_archival_idx via the partial predicate.
	first := s.query.QueueJob.WithContext(ctx).UnderlyingDB().
		Where("queue_jobs.status IN ('processed', 'failed')").
		Where(
			"queue_jobs.archive_after < ?::timestamptz",
			now,
		).Delete(&model.QueueJob{})
	if first.Error != nil {
		return 0, first.Error
	}

	// Legacy rows: archive_after IS NULL because an old binary finalized the
	// job (or the job predates the column). Collect them via ran_at +
	// archival_duration; no index serves this shape, it only touches terminal
	// rows with a NULL deadline.
	second := s.query.QueueJob.WithContext(ctx).UnderlyingDB().
		Where("queue_jobs.status IN ('processed', 'failed')").
		Where("queue_jobs.archive_after IS NULL").
		Where("queue_jobs.ran_at IS NOT NULL").
		Where(
			"queue_jobs.ran_at + archival_duration < ?::timestamptz",
			now,
		).Delete(&model.QueueJob{})
	if second.Error != nil {
		return first.RowsAffected, second.Error
	}

	return first.RowsAffected + second.RowsAffected, nil
}

type serverHandler struct {
	handler.Handler
	sem   *semaphore.Weighted
	query *dao.Query
	// listenerConn *pgx.Conn
	listenerChan chan pgconn.Notification
	logger       *zap.SugaredLogger
}

func (h *serverHandler) start(ctx context.Context) {
	checkTicker := time.NewTicker(1)

	for {
		select {
		case <-ctx.Done():
			return
		case notification := <-h.listenerChan:
			if semErr := h.sem.Acquire(ctx, 1); semErr != nil {
				return
			}

			go func() {
				defer h.sem.Release(1)
				_, _, _ = h.handleJob(ctx, h.query.QueueJob.ID.Eq(notification.Payload))
			}()
		case <-checkTicker.C:
			if semErr := h.sem.Acquire(ctx, 1); semErr != nil {
				return
			}

			checkTicker.Reset(h.CheckInterval)

			go func() {
				defer h.sem.Release(1)
				jobID, _, err := h.handleJob(ctx)
				// if a job was found, we should check straight away for another job,
				// otherwise we wait for the check interval
				if err == nil && jobID != "" {
					checkTicker.Reset(1)
				}
			}()
		}
	}
}

func (h *serverHandler) handleJob(
	ctx context.Context,
	conds ...gen.Condition,
) (jobID string, processed bool, err error) {
	// Stage 1 — claim: lock the job row inside a short transaction and mark it with a
	// future run_after (a lease) so no other worker re-claims it while this one runs.
	// The row lock and DB transaction are released as soon as this commits.
	var job *model.QueueJob
	var leaseID string
	err = h.query.Transaction(func(tx *dao.Query) error {
		found := &model.QueueJob{}
		claimQuery := tx.QueueJob.WithContext(ctx).Where(
			append(
				conds,
				h.query.QueueJob.Queue.Eq(h.Queue),
				h.query.QueueJob.RunAfter.Lte(time.Now()),
			)...,
		).Order(
			// False (pending) sorts before true (retry): retried jobs are
			// deliberately deprioritized, matching the partial claim index.
			h.query.QueueJob.Status.Eq(string(model.QueueJobStatusRetry)),
			h.query.QueueJob.Priority,
			h.query.QueueJob.RunAfter,
		).Clauses(clause.Locking{
			Strength: "UPDATE",
			Options:  "SKIP LOCKED",
		})
		// Keep statuses as literals so PostgreSQL can prove the partial index
		// predicate even when the time bound is a prepared parameter.
		findErr := claimQuery.UnderlyingDB().
			Where("queue_jobs.status IN ('pending', 'retry')").
			First(found).Error
		if findErr != nil {
			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				return nil
			}

			return findErr
		}

		job = found
		jobID = job.ID

		var leaseErr error
		leaseID, leaseErr = newLeaseID()
		if leaseErr != nil {
			return leaseErr
		}

		// Set a unique ownership token and a future run_after so concurrent
		// claim attempts skip this job until the lease expires.
		leaseUntil := time.Now().Add(h.jobLeaseDuration())
		result, leaseErr := tx.QueueJob.WithContext(ctx).
			Where(tx.QueueJob.ID.Eq(job.ID)).
			Updates(map[string]any{"run_after": leaseUntil, "lease_id": leaseID})
		if leaseErr != nil {
			return leaseErr
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("failed to claim job %s: updated %d rows", job.ID, result.RowsAffected)
		}
		// Keep the in-memory job consistent with the persisted lease. This is
		// also the fallback run_after for terminal outcomes.
		job.RunAfter = leaseUntil

		return nil
	})
	if err != nil {
		h.logger.Error("error claiming job", "error", err)
		return
	}
	if job == nil {
		// no job was available to claim
		return "", false, nil
	}

	// Stage 2 — execute: run the handler outside of any transaction / row lock, so
	// long-running external calls (content search, TMDB, ...) no longer pin a DB
	// connection and hold the row lock for their entire duration.
	var jobErr error
	if job.Deadline.Valid && job.Deadline.Time.Before(time.Now()) {
		jobErr = ErrJobExceededDeadline

		h.logger.Debugw("job deadline is in the past, skipping", "job_id", job.ID)
	} else {
		// check if the job is being retried and increment retry count accordingly
		if job.Status != model.QueueJobStatusPending {
			job.Retries++
		}
		// execute the queue handler of this job
		jobErr = handler.Exec(ctx, h.Handler, *job)
	}

	// Stage 3 — finalize: persist the outcome in another short transaction,
	// guarded by the lease token so a superseded worker cannot overwrite a newer
	// claim's result.
	if jobErr != nil {
		h.logger.Errorw("job failed", "error", jobErr)
	}
	processed, err = finalizeJobOnQuery(ctx, h.query, job, jobErr, leaseID, time.Now())
	if err != nil {
		if errors.Is(err, ErrJobLeaseLost) {
			h.logger.Warnw("job lease lost; result was not persisted", "job_id", jobID)
		} else {
			h.logger.Error("error handling job", "error", err)
		}
	} else if processed {
		h.logger.Debugw("job processed", "job_id", jobID)
	}

	return
}

// jobLeaseDuration is how far into the future a claimed job's run_after is pushed,
// reserving it for the executing worker. It must exceed the handler's JobTimeout
// (plus a margin) so a running job is not re-claimed mid-flight, while staying
// short enough that a crashed worker's job is retried promptly once the lease lapses.
func (h *serverHandler) jobLeaseDuration() time.Duration {
	return h.Handler.JobTimeout + time.Minute
}

var ErrJobExceededDeadline = errors.New("the job did not complete before its deadline")
