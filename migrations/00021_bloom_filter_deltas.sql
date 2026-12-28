-- +goose Up
-- +goose StatementBegin

-- The large object remains the snapshot; incremental changes are appended to
-- bloom_filter_deltas until a checkpoint folds them into the snapshot.
alter table bloom_filters
  add column version bigint not null default 0,
  add column snapshot_version bigint not null default 0,
  add constraint bloom_filters_versions_check check (
    snapshot_version >= 0 and version >= snapshot_version
  );

create table bloom_filter_deltas
(
  key     text   not null references bloom_filters (key) on delete cascade,
  version bigint not null check (version > 0),
  hashes  bytea  not null,
  primary key (key, version)
);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin

-- Rolling back discards deltas appended after the latest snapshot checkpoint.
drop table if exists bloom_filter_deltas;

alter table bloom_filters
  drop constraint if exists bloom_filters_versions_check,
  drop column if exists snapshot_version,
  drop column if exists version;

-- +goose StatementEnd
