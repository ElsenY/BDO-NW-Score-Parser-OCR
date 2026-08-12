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
