-- Phase 10: overtime notes (PRD 5.5). The running overtime ("/lembur mulai")
-- lives in settings (overtime.open), not here.

create table if not exists overtime_entries (
  id          bigserial primary key,
  work_date   date not null,                  -- the date overtime STARTED (local zone)
  start_time  time not null,
  end_time    time not null,                  -- smaller than start_time: ends the next day
  minutes     int  not null check (minutes between 1 and 960),
  note        text not null default '' check (char_length(note) <= 1000),
  source      text not null default 'telegram' check (source in ('telegram','agent')),
  client_id   uuid unique,                    -- made by the laptop; a resend is idempotent
  created_at  timestamptz not null default now(),
  updated_at  timestamptz not null default now(),
  check (start_time <> end_time)
);
create index if not exists overtime_entries_work_date_idx on overtime_entries(work_date);
