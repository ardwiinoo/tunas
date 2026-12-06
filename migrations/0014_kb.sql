-- Fase 17a: knowledge base of errors and their fixes (keyword search in Postgres).
-- pg_trgm is a "trusted" extension (PostgreSQL 13+): the owner of the database can
-- create it. If this role may not, the error below says exactly what to do.
do $$
begin
  create extension if not exists pg_trgm with schema public;
exception when insufficient_privilege then
  raise exception 'pg_trgm belum terpasang dan peran database ini tidak berhak membuatnya. Jalankan SEKALI sebagai superuser: CREATE EXTENSION IF NOT EXISTS pg_trgm; lalu mulai ulang Tunas (lihat docs/DEPLOY.md, Fase 17a).';
end
$$;

-- array_to_string is only STABLE, and a generated column needs IMMUTABLE. For an array
-- of text it does not depend on any setting, so it may be declared immutable here.
create or replace function kb_tags_text(t text[]) returns text
  language sql immutable parallel safe as $f$ select array_to_string(t, ' ') $f$;

create table if not exists kb_entries (
  id            bigserial primary key,
  title         text not null check (char_length(title) between 3 and 120),
  signature     text not null default '' check (char_length(signature) <= 400),
  error_excerpt text not null default '' check (char_length(error_excerpt) <= 1500),
  cause         text not null default '' check (char_length(cause) <= 1000),
  solution      text not null check (char_length(solution) between 1 and 4000),
  tags          text[] not null default '{}',
  project       text not null default '',
  uses          int not null default 0,
  fails         int not null default 0,
  last_used_at  timestamptz,
  archived      boolean not null default false,
  created_at    timestamptz not null default now(),
  updated_at    timestamptz not null default now(),
  tsv tsvector generated always as (
    setweight(to_tsvector('simple', title), 'A') ||
    setweight(to_tsvector('simple', signature), 'A') ||
    setweight(to_tsvector('simple', kb_tags_text(tags)), 'B') ||
    setweight(to_tsvector('simple', solution), 'B') ||
    setweight(to_tsvector('simple', cause), 'C')
  ) stored
);
create index if not exists kb_entries_tsv_idx on kb_entries using gin (tsv);
create index if not exists kb_entries_sig_idx on kb_entries using gin (signature public.gin_trgm_ops);
create index if not exists kb_entries_live_idx on kb_entries (updated_at desc) where not archived;
