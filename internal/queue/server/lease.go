package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/bitmagnet-io/bitmagnet/internal/database/dao"
	"github.com/bitmagnet-io/bitmagnet/internal/model"
	"github.com/bitmagnet-io/bitmagnet/internal/queue"
)

var ErrJobLeaseLost = errors.New("the job lease is no longer owned by this worker")

func newLeaseID() (string, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return "", fmt.Errorf("failed to generate job lease: %w", err)
	}
	return hex.EncodeToString(token[:]), nil
}

const finalizeJobSQL = `
UPDATE queue_jobs
SET status = $1::queue_job_status,
    retries = $2,
    ran_at = $3,
    error = $4,
    run_after = $5,
    archive_after = CASE
      WHEN $1::queue_job_status IN ('processed'::queue_job_status, 'failed'::queue_job_status)
      THEN $3::timestamptz + archival_duration
      ELSE NULL
    END,
    lease_id = NULL
WHERE id = $6 AND lease_id = $7`

// finalizeJobOnQuery writes only execution outcome columns. The lease_id guard
// makes the write a compare-and-set: after expiry and re-claim, the old worker's
// token no longer matches and it cannot overwrite the new owner's state.
func finalizeJobOnQuery(
	ctx context.Context,
	query *dao.Query,
	job *model.QueueJob,
	jobErr error,
	leaseID string,
	now time.Time,
) (bool, error) {
	job.RanAt = sql.NullTime{Time: now, Valid: true}

	if jobErr != nil {
		if job.Retries < job.MaxRetries {
			job.Status = model.QueueJobStatusRetry
			job.RunAfter = queue.CalculateBackoff(job.Retries)
		} else {
			job.Status = model.QueueJobStatusFailed
		}
		job.Error = model.NewNullString(jobErr.Error())
	} else {
		job.Status = model.QueueJobStatusProcessed
		// Clear an error left by an earlier failed attempt.
		job.Error = model.NullString{}
	}

	processed := jobErr == nil

	err := query.Transaction(func(tx *dao.Query) error {
		result := tx.QueueJob.WithContext(ctx).UnderlyingDB().Exec(
			finalizeJobSQL,
			string(job.Status),
			int64(job.Retries),
			now,
			job.Error,
			job.RunAfter,
			job.ID,
			leaseID,
		)
		if result.Error != nil {
			return fmt.Errorf("failed to write job result: %w", result.Error)
		}
		if result.RowsAffected == 0 {
			return ErrJobLeaseLost
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("unexpected number of updated jobs: %d", result.RowsAffected)
		}
		return nil
	})
	if err != nil {
		return false, err
	}

	return processed, nil
}
