# Minimal Username Login Plan

Status: implemented on 2026-08-12.

## Goal

Let users register with an email, username, and password, then log in with their
username and password.

Supabase continues to verify the real email and password. The Go backend only
translates the username to its private email mapping:

```text
username + password
        -> Go looks up email
        -> Supabase email/password login
        -> Supabase session
```

The existing bearer-token verification, Node War ownership, and RLS policies
remain unchanged.

This version does not implement email changes, username changes, password
reset, public profiles, or social login.

## Step 1: Use simple username rules

Use these rules initially:

```text
Length:             3-30 characters
Allowed characters: A-Z, a-z, 0-9, underscore
Uniqueness:         case-insensitive
Whitespace:         not allowed
```

Preserve the selected casing for display. Compare usernames case-insensitively
with PostgreSQL's `lower()` function:

```text
PlayerOne -> playerone
PLAYERONE -> playerone
```

## Step 2: Add a private mapping table

Create:

```text
supabase/migrations/<timestamp>_add_username_login.sql
```

Use this structure without a database trigger:

```sql
create schema if not exists private;

revoke all on schema private from public, anon, authenticated;

create table private.user_login_identifiers (
    user_id uuid primary key
        references auth.users(id) on delete cascade,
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
```

Only the Go backend, through `DATABASE_URL`, should read this table. Do not
create a public username-to-email lookup endpoint or Supabase RPC.

## Step 3: Add the server-only Supabase secret

The Go backend needs to delete a newly created Auth user when mapping creation
fails.

Add:

```text
SUPABASE_SECRET_KEY=sb_secret_...
```

Update:

```text
.env.example
internal/config/config.go
README.md
```

Use the existing publishable key for signup, login, and token verification.
Use the secret key only for the compensating admin deletion. Never expose or
log the secret key.

## Step 4: Add the username repository

Add:

```text
internal/adapters/outbound/postgres/username_repository.go
internal/adapters/outbound/postgres/username_repository_test.go
```

Required operations:

```go
Create(ctx, userID, username, email) error
EmailByUsername(ctx, username) (string, error)
```

Queries:

```sql
insert into private.user_login_identifiers (user_id, username, email)
values ($1, $2, $3);

select email
from private.user_login_identifiers
where lower(username) = lower($1);
```

The functional unique index makes the lookup efficient and prevents usernames
such as `PlayerOne` and `playerone` from belonging to different accounts. It
does this without storing a second normalized copy of the username.

Convert a `user_login_username_lower_unique` violation into a specific internal
`username unavailable` error.

## Step 5: Add the Supabase Auth client

Keep the existing access-token verifier unchanged. Add:

```text
internal/adapters/outbound/supabaseauth/client.go
internal/adapters/outbound/supabaseauth/client_test.go
```

Required operations:

```go
SignUp(ctx, email, password) (userID, session, confirmationRequired, error)
SignIn(ctx, email, password) (session, error)
DeleteUser(ctx, userID) error
```

Supabase calls:

```text
POST   /auth/v1/signup
POST   /auth/v1/token?grant_type=password
DELETE /auth/v1/admin/users/:user_id
```

Use ordinary signup so the existing Supabase email-confirmation setting still
applies. Use the secret key only for `DeleteUser`.

The client must use a timeout, limit response sizes, validate returned UUIDs,
and never include passwords or tokens in error messages.

## Step 6: Implement registration in Go

Add the auth domain types, ports, and service:

```text
internal/core/domain/auth.go
internal/core/helper/auth_validation.go
internal/core/helper/auth_validation_test.go
internal/core/ports/auth.go
internal/core/services/auth.go
internal/core/services/auth_test.go
```

Registration sequence:

```text
1. Validate email, username, and password length.
2. Call Supabase signup.
3. Save the exact new Supabase user ID.
4. Insert user ID, username, and email into the private table.
5. Return success if the mapping insert succeeds.
6. If it fails, delete that exact new Auth user through the admin API.
7. Return registration failure.
```

The database unique constraint handles simultaneous requests for the same
username.

Never locate a cleanup target by email. Delete only the user ID created by the
current request.

If both the mapping insert and deletion fail, log a high-severity error with
only the request ID and user ID, return `503`, and clean up the user manually in
Supabase. A retry worker can be added later if this becomes a real operational
problem.

## Step 7: Implement username login

Login sequence:

```text
1. Validate and trim the username.
2. Find its email in the private mapping table.
3. Call Supabase email/password login.
4. Return the Supabase session.
```

Unknown username and incorrect password must produce the same public response:

```text
invalid username or password
```

This prevents the endpoint from directly revealing which usernames exist.

## Step 8: Add two HTTP endpoints

Add:

```text
internal/adapters/inbound/httpapi/auth.go
internal/adapters/inbound/httpapi/auth_test.go
internal/adapters/inbound/httpapi/helper/json.go
internal/adapters/inbound/httpapi/helper/json_test.go
```

### Register

```http
POST /v1/auth/register
Content-Type: application/json

{
  "email": "player@example.com",
  "username": "PlayerOne",
  "password": "user-password"
}
```

Return `202 Accepted` when email confirmation is required. Return `201 Created`
with the Supabase session when confirmation is disabled.

Use `409 Conflict` for an unavailable username.

### Login

```http
POST /v1/auth/login
Content-Type: application/json

{
  "username": "PlayerOne",
  "password": "user-password"
}
```

Successful response:

```http
HTTP/1.1 200 OK
Cache-Control: no-store

{
  "access_token": "...",
  "refresh_token": "...",
  "token_type": "bearer",
  "expires_in": 3600
}
```

Use `401 Unauthorized` with `invalid username or password` for both unknown
usernames and incorrect passwords.

For both routes:

- Require JSON and reject unknown fields.
- Use a small request-body limit.
- Validate field lengths.
- Never log passwords, emails, usernames, or tokens.
- Add basic per-IP and per-username rate limiting to login.

## Step 9: Wire the feature

Modify `cmd/main.go` to create and connect:

```text
username repository
Supabase Auth client
auth service
auth HTTP handlers
```

Pass the auth service into the HTTP application without changing the existing
token verifier.

## Step 10: Update the frontend

Registration form:

```text
email
username
password
```

Login form:

```text
username
password
```

Store the returned Supabase session using the existing frontend session
mechanism. Continue calling protected endpoints with:

```http
Authorization: Bearer <access-token>
```

## Step 11: Handle existing users

Existing Supabase users need a mapping before username login works. Add one per
existing account through a one-time administrator script or manual migration:

```sql
insert into private.user_login_identifiers (user_id, username, email)
values ('user-uuid', 'ChosenUsername', 'existing@example.com');
```

Keep email login available until required existing users have been mapped.

## Step 12: Test before release

At minimum, test:

- Valid registration creates both the Auth user and mapping.
- Duplicate usernames differing only by case are rejected.
- Mapping failure deletes only the newly created Auth user.
- Username login resolves and authenticates the correct email.
- Username lookup is case-insensitive.
- Unknown username and wrong password return the same error.
- Browser `anon` and `authenticated` roles cannot read the private table.
- Login is rate-limited.
- Tokens, passwords, usernames, and emails do not appear in logs.
- Existing bearer-authenticated Node War endpoints still work.
- Anonymous OCR parsing is unchanged.

## Implementation order

1. Add and test the private table migration.
2. Add secret-key configuration.
3. Implement the username repository.
4. Implement the Supabase signup/login/delete client.
5. Implement registration and compensating deletion.
6. Implement username login.
7. Add the register and login handlers.
8. Add basic rate limiting.
9. Wire the dependencies in `cmd/main.go`.
10. Update README and API documentation.
11. Map existing users.
12. Update the frontend and run all tests.

## Definition of done

- New users can register with email, username, and password.
- The mapping is created by Go code without a database trigger.
- Mapping failure deletes the newly created Auth user.
- Users can log in with username and password.
- Returned Supabase tokens work with existing protected endpoints.
- Usernames are case-insensitively unique.
- The mapping is inaccessible to browser clients.
- Invalid login does not reveal whether a username exists.
- Existing OCR and Node War behavior remains unchanged.
