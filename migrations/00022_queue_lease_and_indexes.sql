-- +goose Up
-- +goose StatementBegin

alter table queue_jobs add column lease_id text;
alter table queue_jobs add column archive_after timestamp with time zone;

-- archive_after is maintained on finalization. Backfill jobs already archived
-- or awaiting archival so the GC query can use the index from day one.
update queue_jobs
set archive_after = ran_at + archival_duration
where ran_at is not null;

-- Claim order: queue, pending-before-retry (retries are deliberately
-- deprioritized), priority, run_after, then id as the deterministic tie-breaker
-- added by GORM's First.
create index queue_jobs_claim_idx on queue_jobs (
  queue,
  ((status = 'retry'::queue_job_status)),
  priority,
  run_after,
  id
) where status in ('pending', 'retry');

-- The previous id-leading composite index cannot serve the claim order.
drop index if exists queue_jobs_id_queue_status_priority_run_after_idx;

-- GC filters on status and archive_after, rather than computing
-- ran_at + archival_duration for every row.
create index queue_jobs_archival_idx on queue_jobs (archive_after)
where status in ('processed', 'failed') and archive_after is not null;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

drop index if exists queue_jobs_archival_idx;

alter table queue_jobs drop column if exists archive_after;

drop index if exists queue_jobs_claim_idx;

create index on queue_jobs (id, queue, status, priority, run_after);

alter table queue_jobs drop column if exists lease_id;

-- +goose StatementEnd
