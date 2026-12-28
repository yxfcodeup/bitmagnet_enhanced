package server

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/bitmagnet-io/bitmagnet/internal/database/dao"
	"github.com/bitmagnet-io/bitmagnet/internal/model"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newQueueMockQuery(t *testing.T) (*dao.Query, sqlmock.Sqlmock) {
	t.Helper()

	mockDB, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = mockDB.Close() })

	db, err := gorm.Open(postgres.New(postgres.Config{
		Conn:                 mockDB,
		PreferSimpleProtocol: true,
	}), &gorm.Config{
		Logger:                 logger.Default.LogMode(logger.Silent),
		SkipDefaultTransaction: true,
	})
	require.NoError(t, err)

	return dao.Use(db), mock
}

func TestFinalizeJobOnlyOwnerCanPersistOutcome(t *testing.T) {
	query, mock := newQueueMockQuery(t)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	leaseUntil := now.Add(2 * time.Minute)
	job := &model.QueueJob{
		ID:         "job-1",
		Status:     model.QueueJobStatusPending,
		RunAfter:   leaseUntil,
		Error:      model.NewNullString("earlier failure"),
		MaxRetries: 3,
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(finalizeJobSQL)).
		WithArgs(string(model.QueueJobStatusProcessed), int64(0), now, nil, leaseUntil, job.ID, "current-lease").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	processed, err := finalizeJobOnQuery(context.Background(), query, job, nil, "current-lease", now)
	require.NoError(t, err)
	require.True(t, processed)
	require.Equal(t, model.QueueJobStatusProcessed, job.Status)
	require.Equal(t, sql.NullTime{Time: now, Valid: true}, job.RanAt)
	require.False(t, job.Error.Valid, "a successful retry must clear the previous error")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFinalizeJobRejectsSupersededLease(t *testing.T) {
	query, mock := newQueueMockQuery(t)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	job := &model.QueueJob{
		ID:         "job-1",
		Status:     model.QueueJobStatusRetry,
		Retries:    1,
		MaxRetries: 3,
		RunAfter:   now,
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(finalizeJobSQL)).
		WithArgs(string(model.QueueJobStatusProcessed), int64(1), now, nil, job.RunAfter, job.ID, "stale-lease").
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()

	processed, err := finalizeJobOnQuery(context.Background(), query, job, nil, "stale-lease", now)
	require.False(t, processed)
	require.ErrorIs(t, err, ErrJobLeaseLost)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFinalizeJobReturnsUnexpectedAffectedRows(t *testing.T) {
	query, mock := newQueueMockQuery(t)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	job := &model.QueueJob{ID: "job-1", Status: model.QueueJobStatusPending}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(finalizeJobSQL)).
		WithArgs(string(model.QueueJobStatusProcessed), int64(0), now, nil, job.RunAfter, job.ID, "current-lease").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectRollback()

	processed, err := finalizeJobOnQuery(context.Background(), query, job, nil, "current-lease", now)
	require.False(t, processed)
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrJobLeaseLost))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFinalizeJobRecordsFailureForRetry(t *testing.T) {
	query, mock := newQueueMockQuery(t)
	now := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	job := &model.QueueJob{
		ID:         "job-1",
		Status:     model.QueueJobStatusPending,
		MaxRetries: 3,
	}
	jobErr := errors.New("handler failed")

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta(finalizeJobSQL)).
		WithArgs(string(model.QueueJobStatusRetry), int64(0), now, "handler failed", sqlmock.AnyArg(), job.ID, "current-lease").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	processed, err := finalizeJobOnQuery(context.Background(), query, job, jobErr, "current-lease", now)
	require.NoError(t, err)
	require.False(t, processed)
	require.Equal(t, model.QueueJobStatusRetry, job.Status)
	require.Equal(t, "handler failed", job.Error.String)
	require.True(t, job.RunAfter.After(time.Now()))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestNewLeaseIDIsUnique(t *testing.T) {
	first, err := newLeaseID()
	require.NoError(t, err)
	second, err := newLeaseID()
	require.NoError(t, err)
	require.Len(t, first, 32)
	require.Len(t, second, 32)
	require.NotEqual(t, first, second)
}
