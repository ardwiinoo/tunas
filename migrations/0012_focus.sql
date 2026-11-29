-- Phase 12d: focus timer sessions (PRD 5.6). The pet tables of 12f follow in a later migration.

create table if not exists focus_sessions (
  id              bigserial primary key,
  started_at      timestamptz not null,
  planned_minutes int not null check (planned_minutes between 5 and 120),
  ended_at        timestamptz,                    -- null while it runs
  completed       boolean not null default false, -- true when it ran to its full time
  client_id       uuid unique                     -- made by whoever started it; a resend is a no-op
);
create index if not exists focus_sessions_started_at_idx on focus_sessions(started_at);
