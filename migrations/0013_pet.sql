-- Phase 12f: "Tunas tumbuh", the opt-in watering game (PRD 5.6). XP never goes down.

create table if not exists pet_state (
  id              int primary key default 1 check (id = 1),
  xp              int not null default 0,
  streak          int not null default 0,       -- consecutive working days with >= 1 watering
  best_streak     int not null default 0,
  streak_day      date,                         -- the last working day that counted
  last_watered_at timestamptz,                  -- water = 100 - (active minutes since this) x the decay
  game_on         boolean not null default false,
  total_waterings int not null default 0,
  updated_at      timestamptz not null default now()
);

create table if not exists pet_events (         -- XP trail; the daily caps are counted from here
  id         bigserial primary key,
  day        date not null,                     -- the local date
  kind       text not null check (kind in ('siram','worklog','tugas','fokus','streak')),
  xp         int not null check (xp > 0),
  client_id  uuid unique,
  created_at timestamptz not null default now()
);
create index if not exists pet_events_day_kind_idx on pet_events(day, kind);

-- every watering, also the ones past the daily XP cap (those have no pet_events row); makes a resend a no-op
create table if not exists pet_waterings (
  client_id  uuid primary key,
  watered_at timestamptz not null,
  day        date not null
);
