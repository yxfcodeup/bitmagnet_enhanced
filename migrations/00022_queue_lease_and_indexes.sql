-- +goose NO TRANSACTION

-- +goose Up

-- Online DDL: index builds/drops run CONCURRENTLY so writes are not blocked,
-- which requires no surrounding transaction (NO TRANSACTION above) and each
-- statement executed individually — wrapping them in one StatementBegin block
-- would make the driver send a multi-statement simple query, and PostgreSQL
-- runs multi-statement simple queries in an implicit transaction, which
-- CONCURRENTLY rejects. archive_after stays nullable: new code writes it on
-- finalization and the GC collects legacy rows whose archive_after IS NULL,
-- so no full-table backfill UPDATE is needed here.

-- Clean up indexes left invalid by a previously failed concurrent build so a
-- retry does not skip them via IF NOT EXISTS.
-- +goose StatementBegin
do $$
declare
  r record;
begin
  for r in
    select c.relname
    from pg_index i
    join pg_class c on c.oid = i.indexrelid
    where not i.indisvalid
      and c.relname in ('queue_jobs_claim_idx', 'queue_jobs_archival_idx')
  loop
    execute format('drop index concurrently if exists %I', r.relname);
  end loop;
end
$$;
-- +goose StatementEnd

alter table queue_jobs add column if not exists lease_id text;

alter table queue_jobs add column if not exists archive_after timestamp with time zone;

-- Claim order: queue, pending-before-retry (retries are deliberately
-- deprioritized), priority, run_after, then id as the deterministic tie-breaker
-- added by GORM's First.
create index concurrently if not exists queue_jobs_claim_idx on queue_jobs (
  queue,
  ((status = 'retry'::queue_job_status)),
  priority,
  run_after,
  id
) where status in ('pending', 'retry');

-- The previous id-leading composite index cannot serve the claim order.
drop index concurrently if exists queue_jobs_id_queue_status_priority_run_after_idx;

-- GC (new rows) filters on status and archive_after, rather than computing
-- ran_at + archival_duration for every row.
create index concurrently if not exists queue_jobs_archival_idx on queue_jobs (archive_after)
where status in ('processed', 'failed') and archive_after is not null;

-- +goose Down

-- Data rollback limitation: dropping the columns irrecoverably loses lease
-- tokens and archive deadlines. Run Down only in environments confirmed to
-- have no data depending on them; rolling back the application should keep
-- the columns and indexes in place. Statements run individually (see the Up
-- section comment on CONCURRENTLY and implicit transactions).
drop index concurrently if exists queue_jobs_archival_idx;

drop index concurrently if exists queue_jobs_claim_idx;

alter table queue_jobs drop column if exists archive_after;

alter table queue_jobs drop column if exists lease_id;

create index concurrently if not exists queue_jobs_id_queue_status_priority_run_after_idx
  on queue_jobs (id, queue, status, priority, run_after);
