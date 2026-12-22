# Diary: Key users by DID

The template is becoming one for apps on the AT Protocol, where a user is identified by a DID. This diary covers the identity model: the shape of the `users` table and the database methods around it. OAuth login, which is what will actually create users, is a separate and larger step with its own diary. The stripping that came before is in `/docs/diary/2026-12-20-strip-for-atproto.md`.

## Step 1: Decide the identity model

**Author:** main

### Prompt Context

**Verbatim prompt:** Now the identity model

Followed by one decision per message: "Why is handle nullable? Isn't there always a handle?", "Nullable", "Yes" (DID as the primary key), "Yes. Also, the DID should just be called "id" maybe? That it's a did is an implementation detail.", "Yes, and don't assume there's an admin in every app. The scaffolding is just available for it.", "No, keep the admin then.", "Let's tackle login as a separate step, that's a bigger one to get right.", "Don't rename the Go module (it's always "app", never renamed, also in apps using the template), don't change home page text nor Fathom", and "Yes" (start a builder on the schema as its own pull request).

**Interpretation:** Agree what a user is in this template once identity comes from atproto, then land the schema on its own, ahead of login.

**Inferred intent:** Make the login step smaller and easier to get right by settling and testing the data model first.

### What I did

Proposed a model and went through its open points with Markus one at a time. The outcome:

- `users.id` holds the DID and is the primary key. The column keeps the name `id`, matching every other table and glue's `UserID`. A check constraint and a doc comment on `model.User.ID` make the reliance on it being a DID explicit.
- `handle` is a nullable cached display value. Null means "no verified handle right now".
- `name` is dropped. The UI will show the handle, then the DID.
- `active` stays, as the app's own ban flag. It says nothing about the account's status at its PDS.
- A row means "this person has signed in to this app", created by upsert on first successful login.
- Roles and permissions stay exactly as they are, including the seeded `admin` role and `model.RoleAdmin`.
- PDS account status is not stored in `users`. If an indexer is added, it gets its own table of network identities.

I also recorded in the Memory section of `/AGENTS.md` that the Go module is always `app`.

### Why

A DID is permanent: it survives handle changes and migration to another PDS, so it is the only safe key. A handle is a claim that must verify in both directions, and it can stop verifying while the account stays valid (a lapsed domain, a DID document that names no handle, a resolver that is down). The protocol's own placeholder for that case is `handle.invalid`; a null is the same fact without a magic string in every query.

### What worked

Taking one decision per message. Each answer changed the next question: the nullable handle settled before the key, the key before the column name, and the column name before the admin question.

### What didn't work

Three of my proposals were wrong and Markus corrected them:

- I proposed removing the seeded `admin` role, `model.RoleAdmin`, and the admin fixture, reading "don't assume there's an admin in every app" as an instruction to remove them. He meant the opposite: the scaffolding stays available, and a fork that has no admin never grants the role.
- I proposed renaming the Go module from `app` to `appproto`. The module is always `app`, in the template and in every app made from it.
- I proposed replacing the home page text and the Fathom site ID as placeholders. They are the template's conventions and stay.

I had also said the schema should not land without login, because nothing can create a user row before login exists. With login now a separate large step, that was the wrong call: the schema is testable at the database level, and landing it first shrinks the login step.

### What I learned

- "Implementation detail" is not quite right for the DID, even though `id` is the right column name. The value leaves the database: it is the repository the app writes to on the PDS, it appears in every AT URI the user authors, and indexed records carry it as their author. Hence the check constraint.
- Tables that describe the network at large, such as indexed records, will still call their column `did`, because an author there need not be a user of this app. A join reads `users.id = records.did`.

### What was tricky

Separating the two meanings of "active". Glue's `Authenticate` reads `users.active` on every request, and that is the app's decision. Whether the account is deactivated or taken down at its PDS is a different fact with a different owner, learned only from the network's account events.

### What warrants review

That the builder's schema matches the outcome above and nothing more: no seeded role removed, no module rename, no atproto dependency.

### Future work

OAuth login, which calls the upsert this step adds. Glue's `POST /logout` has no hook for revoking the OAuth session; that decision is deferred to the login step.

## Step 2: Build the DID-keyed `users` table and `UpsertUser`

**Author:** builder

### Prompt Context

**Verbatim prompt:** Do not rename the Rex session. You are the builder for a task from your lead. Read the brief at /private/tmp/claude-502/s/015047202690/scratchpad/handoff-did/brief.md and follow it. Write your report to the file it names.

**Interpretation:** Implement the identity model from Step 1: edit the auth migration in place so `users.id` holds a DID and `name` becomes a nullable `handle`, update `model.User`, add one upsert method for the login step to call, move the admin fixture to a DID, and prove the important tests by planting faults.

**Inferred intent:** Land a tested, self-contained schema ahead of OAuth login, so the login step only has to call `UpsertUser`.

### What I did

I wrote the tests in `/sqlite/auth_test.go` first: a new `TestUsersTable` for the check constraints and shared handles, a new `TestDatabase_UpsertUser`, and the existing `GetUser`, `IsUserActive`, and `GetPermissions` tests moved onto DID-keyed rows. They failed to compile (`db.UpsertUser undefined`), as expected.

Then the implementation:

- `/sqlite/migrations/1755714454-auth.up.sql`: `id text primary key check ( id glob 'did:[a-z]*:?*' )` with no default; `handle text check ( handle != '' and lower(handle) != 'handle.invalid' )` in place of `name`. Everything else is untouched.
- `/model/auth.go`: `model.User.Name` became `Handle *string`, with doc comments on `ID` (the DID, the permanent identity, never key on the handle), `Handle`, and `Active`.
- `/sqlite/auth.go`: `UpsertUser(ctx context.Context, id model.UserID, handle *string) (model.User, error)`. Inside `d.H.InTx`, it runs one `insert into users (id, handle) values (?, ?) on conflict (id) do update set handle = excluded.handle where users.handle is not excluded.handle`, then reads the row back with `select *`.
- `/sqlite/testdata/fixtures/admin.sql`: the admin is `did:plc:qwertyuiopasdfghjklzxcvb` with handle `admin.example.com`, and keeps the `admin` role.
- `/service/fat_test.go`: it used the admin fixture's old ID and `user.Name`, so it moved to the DID and the handle. It is a test, so within the brief's list, though the brief didn't name it.

I planted three faults and watched the tests fail: removing the `id` check (every "rejects an id" subtest failed with `insert must fail`), removing the `handle` check (the three "rejects a handle" subtests failed), and adding `active = excluded.active` to the conflict update (`never reactivates a user who has been deactivated` failed with `returned user is still inactive`). I restored each file from a scratchpad copy afterwards.

The self-review panel was Claude fable as a sub-agent, OpenAI gpt-6.3-astra at xhigh through `codex`, and Gemini through `agy`. None found a serious issue. Four findings had consensus, and I fixed each, writing the failing test first:

- The conflict update ran even when the handle was unchanged, so the `users_updated_timestamp` trigger bumped `updated` on every login (Claude, Gemini). I added `where users.handle is not excluded.handle`, plus a test that an unchanged handle, including null to null, leaves `updated` at its old value.
- `glob 'did:*'` accepted `did:`, `did:plc:`, `did::x`, and `did:PLC:x` (Claude, Gemini). It is now `glob 'did:[a-z]*:?*'`: a lowercase first letter of the method, a colon, and at least one character after it. That is still a guard, not DID syntax validation.
- The "has no default id" test accepted any error (Claude, OpenAI). It now requires `NOT NULL constraint failed: users.id`.
- The `Handle` comment said several users could "briefly" share a handle, but nothing refreshes a stale handle except that user's next login (Claude, OpenAI). The comment now says handles are not unique.

I also renamed the test case "an old local ID" to "a local ID", which the comments check flagged, and added an assertion that an active user stays active after an upsert, a gap OpenAI raised on its own. I dropped the other single-reviewer findings: trimming whitespace in the handle check, a concurrency test, returning an empty `model.User` on commit failure, and the `errString` helper. After the fixes I planted the `id` and `active` faults again, and the tests still caught both.

### Why

`model.User` has to match the columns because `GetUser` scans with `select *`. The read-back inside a transaction gives the caller the row as stored, trigger included, without a second round trip of its own.

### What worked

Planting faults. It showed that the "never reactivates" test is the only thing standing between a careless edit and unbanning every banned user on their next login.

Inserting rows with explicit `created` and `updated` values of `2000-01-01T00:00:00.000Z` made the "bumps updated" and "leaves updated alone" tests independent of the clock, since timestamps have millisecond resolution and two calls can land in the same millisecond.

### What didn't work

My first full `make test` failed because `/service/fat_test.go` still read the removed field:

```
vet: service/fat_test.go:25:29: user.Name undefined (type "app/model".User has no field or method Name)
```

`make lint` reported it as `* typecheck: 1`.

`returning *` was my first idea for returning the user, and I rejected it after checking in `sqlite3`: RETURNING reports the row as the statement wrote it, before AFTER triggers run, so `updated` comes back stale. I planted that version too, and the "bumps updated" test failed with `updated is bumped`.

### What I learned

- In SQLite, `like 'did:%'` is case-insensitive, so it would accept `DID:PLC:...`. `glob` is case-sensitive, and there is a test case for the upper-case form.
- In a glob, `[a-z]*` means one letter followed by anything, not a run of letters. The new check is therefore looser than it looks, which is fine for a guard.
- A `strict` table still rejects a null primary key, even though `null glob ...` passes the check: the error is `NOT NULL constraint failed: users.id`.
- `make watch` serves on `:8080` unless `.env` sets `SERVER_ADDRESS_LOCAL=true`. This worktree has no `.env`, so the per-checkout port in `/AGENTS.md` didn't apply.

### What was tricky

`*string` fields make `model.User` compare by pointer, so `is.Equal(user, stored)` would always fail. The tests use a small `requireSameUser` helper that compares handles by value.

The brief asks for a single upsert statement and for the method to return the user. Reading the row back is a second statement, inside the same immediate-locked transaction (glue opens SQLite with `_txlock=immediate`). The write itself is the single `insert ... on conflict`.

### What warrants review

- The tightened `id` glob and the `lower(handle)` in the handle check. Both go a little past the brief's floor, which was "starts with `did:`" and "rejects `handle.invalid`".
- The `where users.handle is not excluded.handle` clause: `updated` now means "last change", not "last login".
- `UpsertUser` in `/sqlite/auth.go`, and the `/service/fat_test.go` change.

### Future work

The login step calls `UpsertUser` with a DID and handle the atproto SDK has already validated, and should pass the handle normalised to lower case. Nothing records a last-login time; if the app needs one, it gets its own column.

## Step 3: Rename `UpsertUser` to `SaveUser`

**Author:** review-fix sub-agent

### Prompt Context

**Verbatim prompt:** I usually call it `SaveUser`

**Interpretation:** A review comment from Markus on `/sqlite/auth.go`: rename the method `UpsertUser` to `SaveUser`, without changing what it does.

**Inferred intent:** Keep the method name consistent with the naming Markus uses in his other projects.

### What I did

I renamed `(*sqlite.Database).UpsertUser` to `SaveUser` in `/sqlite/auth.go`, including the first word of its doc comment, and renamed `TestDatabase_UpsertUser` to `TestDatabase_SaveUser` with its call sites in `/sqlite/auth_test.go`. The signature, SQL, and the rest of the comment are unchanged. Steps 1 and 2 keep the old name, as a record of what was written then.

### Why

The reviewer asked for it, and nothing outside the tests calls the method yet, so the rename is cheap now.

### What worked

A search for "upsert" across the repository found the name only in those two files and this diary. `go build ./...`, `go vet ./...`, `make lint`, and `make test` all pass after the rename.

### What didn't work

Nothing failed in this step.

### What I learned

Markus's name for a create-or-update method on a user is `SaveUser`.

### What was tricky

Nothing; it is a mechanical rename.

### What warrants review

That the diff of `/sqlite/auth.go` touches only the method name and the first word of its comment. `grep -rn -i "upsert" --exclude-dir=.git --exclude-dir=diary .` should print nothing.

### Future work

The login step should call `SaveUser` where Step 2 says `UpsertUser`.
