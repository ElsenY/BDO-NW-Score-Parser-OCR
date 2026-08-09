-- Supabase Auth stores users in auth.users. Application data references the
-- user's stable UUID instead of duplicating authentication records.
create table public.node_wars (
    id uuid primary key default gen_random_uuid(),
    user_id uuid not null default auth.uid()
        references auth.users (id) on delete cascade,
    war_date date,
    result text,
    source_file text,
    raw_date_text text,
    ocr_metadata jsonb not null default '{}'::jsonb,
    created_at timestamptz not null default now(),
    unique(war_date)
);

create table public.node_war_players (
    id uuid primary key default gen_random_uuid(),
    node_war_id uuid not null
        references public.node_wars (id) on delete cascade,
    family_name text not null,
    class text,
    enemy_kill integer check (enemy_kill >= 0),
    death integer check (death >= 0),
    max_kill_streak integer check (max_kill_streak >= 0),
    damage_dealt bigint check (damage_dealt >= 0),
    damage_taken bigint check (damage_taken >= 0),
    cc_hits integer check (cc_hits >= 0),
    hp_healed bigint check (hp_healed >= 0),
    ally_hp_healed bigint check (ally_hp_healed >= 0),
    total_damage_to_fort bigint check (total_damage_to_fort >= 0),
    cannon_hits integer check (cannon_hits >= 0),
    objects_destroyed_by_cannon integer
        check (objects_destroyed_by_cannon >= 0),
    max_cannon_hit_distance numeric check (max_cannon_hit_distance >= 0),
    traps_triggered integer check (traps_triggered >= 0),
    time_dead_seconds integer check (time_dead_seconds >= 0),
    time_survived_seconds integer check (time_survived_seconds >= 0),
    source_y integer,
    created_at timestamptz not null default now(),
    unique (node_war_id, family_name)
);

create index node_wars_user_date_idx
    on public.node_wars (user_id, war_date desc);
create index node_war_players_family_name_idx
    on public.node_war_players (family_name);

-- The public schema is exposed by Supabase's Data API, so both tables must use
-- RLS. Unauthenticated requests receive no table privileges.
alter table public.node_wars enable row level security;
alter table public.node_war_players enable row level security;

revoke all on table public.node_wars from anon;
revoke all on table public.node_war_players from anon;

grant select, insert, update, delete on table public.node_wars to authenticated;
grant select, insert, update, delete
    on table public.node_war_players to authenticated;
grant all on table public.node_wars to service_role;
grant all on table public.node_war_players to service_role;

create policy "Users can read their own node wars"
on public.node_wars
for select
to authenticated
using ((select auth.uid()) = user_id);

create policy "Users can create their own node wars"
on public.node_wars
for insert
to authenticated
with check ((select auth.uid()) = user_id);

create policy "Users can update their own node wars"
on public.node_wars
for update
to authenticated
using ((select auth.uid()) = user_id)
with check ((select auth.uid()) = user_id);

create policy "Users can delete their own node wars"
on public.node_wars
for delete
to authenticated
using ((select auth.uid()) = user_id);

create policy "Users can read players in their own node wars"
on public.node_war_players
for select
to authenticated
using (
    exists (
        select 1
        from public.node_wars
        where node_wars.id = node_war_players.node_war_id
          and node_wars.user_id = (select auth.uid())
    )
);

create policy "Users can add players to their own node wars"
on public.node_war_players
for insert
to authenticated
with check (
    exists (
        select 1
        from public.node_wars
        where node_wars.id = node_war_players.node_war_id
          and node_wars.user_id = (select auth.uid())
    )
);

create policy "Users can update players in their own node wars"
on public.node_war_players
for update
to authenticated
using (
    exists (
        select 1
        from public.node_wars
        where node_wars.id = node_war_players.node_war_id
          and node_wars.user_id = (select auth.uid())
    )
)
with check (
    exists (
        select 1
        from public.node_wars
        where node_wars.id = node_war_players.node_war_id
          and node_wars.user_id = (select auth.uid())
    )
);

create policy "Users can delete players in their own node wars"
on public.node_war_players
for delete
to authenticated
using (
    exists (
        select 1
        from public.node_wars
        where node_wars.id = node_war_players.node_war_id
          and node_wars.user_id = (select auth.uid())
    )
);
