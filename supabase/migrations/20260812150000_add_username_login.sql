-- Usernames are private login aliases. Supabase Auth remains responsible for
-- email/password verification and session issuance.
create schema if not exists private;

revoke all on schema private from public, anon, authenticated;

create table private.user_login_identifiers (
    user_id uuid primary key
        references auth.users (id) on delete cascade,
    username text not null,
    email text not null unique,
    created_at timestamptz not null default now(),
    constraint user_login_username_format check (
        username = btrim(username)
        and username ~ '^[A-Za-z0-9_]{3,30}$'
    )
);

create unique index user_login_username_lower_unique
    on private.user_login_identifiers (lower(username));

revoke all on table private.user_login_identifiers
from public, anon, authenticated;

-- Each uploaded scoreboard image has an import job before a node war exists.
-- node_war_id is therefore populated only after parsing and persistence succeed.
create table public.node_war_import_jobs (
    id uuid primary key default gen_random_uuid(),
    user_id uuid not null
        references auth.users (id) on delete cascade,
    node_war_id uuid
        references public.node_wars (id) on delete set null,
    original_filename text not null,
    status text not null default 'queued',
    error_code text,
    error_message text,
    submitted_at timestamptz not null default now(),
    started_at timestamptz,
    finished_at timestamptz,
    updated_at timestamptz not null default now(),
    constraint node_war_import_jobs_status_check
        check (status in ('queued', 'processing', 'completed', 'failed')),
    constraint node_war_import_jobs_filename_check
        check (btrim(original_filename) <> ''),
    constraint node_war_import_jobs_result_check
        check (status <> 'completed' or node_war_id is not null),
    constraint node_war_import_jobs_error_check
        check (
            (status = 'failed' and error_code is not null)
            or
            (status <> 'failed' and error_code is null and error_message is null)
        )
);

create index node_war_import_jobs_user_submitted_idx
    on public.node_war_import_jobs (user_id, submitted_at desc);

create index node_war_import_jobs_active_idx
    on public.node_war_import_jobs (status, submitted_at)
    where status in ('queued', 'processing');

alter table public.node_war_import_jobs enable row level security;

revoke all on table public.node_war_import_jobs from anon;
grant select on table public.node_war_import_jobs to authenticated;
grant all on table public.node_war_import_jobs to service_role;

create policy "Users can read their own node war import jobs"
on public.node_war_import_jobs
for select
to authenticated
using ((select auth.uid()) = user_id);
