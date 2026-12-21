# Diary: Strip the template down for atproto

This repository is a fresh fork of `maragudk/app`, meant to become a template for apps built on the AT Protocol. Before anything atproto-specific goes in, the parts of the generic template that atproto makes redundant come out: email identity, S3, and the tenant layer. This diary covers that stripping. OAuth login, Lexicons, and indexing are later work with their own diaries.

## Step 1: Decide what to strip

**Author:** main

### Prompt Context

**Verbatim prompt:** This is a new fork of ../app. I'd like it to be a new app template for apps based on ATproto. What should we add/remove/change? Use your ATproto skill, make sure it has the spaces content update first.

Followed by: "Let's start with one thing at a time. What should we strip out?", then one decision per message: "Strip it, make sure to pull upstream/main first" (email), "Yes" (S3), "Yes. Also check whether there are tables from maragu.dev/glue we should drop" (accounts), and "That sounds like something atproto apps could reasonably use?" (roles and permissions, which stay).

**Interpretation:** Work out, item by item, which parts of the generic template have no place in an atproto app, and agree each with Markus before anything is removed.

**Inferred intent:** Start the atproto work from a template that carries nothing misleading, so that the identity model added next is the only one in the codebase.

### What I did

I confirmed the atproto skill carries its Spaces reference (docs snapshot of 2026-12-17) and read its app-building, OAuth, and Spaces references. Three sub-agents did the reading: one surveyed this template, one researched the earlier atproto app in `../audioadastra`, and one traced every table in `/sqlite/migrations` to its readers and writers, in this repository and in glue's source (`maragu.dev/glue v0.0.0-20261218092906-4d568339ab36`).

`main` was already level with `upstream/main` at `95e29a8` (the switch from Postmark to Lettermint), so there was nothing to pull.

The agreed strip list:

- **Email identity.** The Lettermint sender and its environment variables, the `send-email` job and its types, the `tokens` table, `users.email` and `users.confirmed`, and the email and token error constants. The job queue stays.
- **S3.** The bucket wiring, the `AWS_*` and `S3_*` environment variables, `/versitygw.sh` and its process in `/redo.yaml`, the `test-up` and `test-down` Makefile targets, and `s3: true` in CI.
- **The tenant layer.** The `accounts` table, `users.account_id`, the `Account` model, and the `AccountID` alias.

Kept: `sessions`, `goqite`, `users` with its `active` column, and the four roles and permissions tables.

### Why

On atproto, login is OAuth against the user's PDS, so the app never sends a magic link and holds no email address unless it asks for the `account:email` scope, which users may decline. Blobs live on the PDS. A user is a DID, and "account" already means the hosted identity on a PDS, so a local `accounts` table is both unused and confusingly named.

### What worked

Tracing tables to their readers and writers before deciding. It showed that `tokens` and `accounts` have no reader or writer at all, that `users.account_id`, `email`, and `confirmed` are read only through `select *`, and that glue needs just `users.active` (through `IsUserActive`) plus the `sessions`, `goqite`, `migrations`, and `glue` tables.

### What didn't work

Nothing failed. My first recommendation on roles and permissions was to drop them, because nothing gates on them today and `GetPermissions` always returns an empty list. Markus disagreed, and he is right: an operator or moderator role is something most atproto apps need, and the protocol has no notion of app-level roles, so it has to live locally.

### What I learned

- Glue's `AccountID` type is used by nothing in glue. `UserID` is independent of it, and no middleware or helper takes an account ID.
- Glue's permissions getter is optional; `IsUserActive` is not.
- Glue registers `POST /logout` unconditionally, with no hook, and the handler only destroys the cookie session. Revoking an OAuth session on logout will need a hook in glue or a different path.
- The template has no login handler today. Nothing writes a user ID to the session, so the OAuth work adds login to the template and does not replace one.
- `../audioadastra` already removed S3 and has only a `users` table, both for the same reasons.

### What was tricky

Transactional email was the one item with a real case for staying, since notifications are a common app feature. It went because the address is not available by default, the scope for it cannot go in a permission set and is the one users most often decline, and a fork that wants it adds a job, a scope, and a nullable column.

### What warrants review

The strip list above is the agreement with Markus. Anything a builder removes beyond it, or leaves behind from it, is a deviation.

### Future work

The atproto work proper, still to be decided with Markus: OAuth login on indigo, a DID-keyed `users` table, a worked example record, an indexer, and whether Spaces are in the first cut. Glue may want a logout hook, and still carries magic-link email templates this template no longer uses.

## Step 2: Strip email, S3, and the tenant layer

**Author:** builder

### Prompt Context

**Verbatim prompt:** Do not rename the Rex session. You are the builder for a task from your lead. Read the brief at /private/tmp/claude-502/s/015047202690/scratchpad/handoff-strip/brief.md and follow it. Write your report to the file it names.

**Interpretation:** The brief asks for the Step 1 strip list and nothing else: email identity, S3 and versitygw, and the tenant layer. Migrations are edited in place, the job queue and its `jobs.Register` stay with no jobs, and seven verification checks are listed. It also says to stop and ask before removing anything not on the list.

**Inferred intent:** Leave a template that builds, tests, lints, and runs, with no trace of the old identity, storage, or tenant model, so the OAuth work starts from a clean `users` table.

### What I did

Four commits on `worktree-strip-template`, one per group plus a tidy:

- `c3ef3ad` removes S3. The bucket and the `AWS_ENDPOINT_URL_LOCAL` block go from `/cmd/app/main.go`, and the bucket parameter goes from `service.Setup`. The versitygw process goes from `/redo.yaml`, and `test-up`, `test-down`, and the `clean-all` dependency on `test-down` go from `/Makefile`, so `make test` is a plain `go test`. The `.gitignore` entries for `/.versitygw/`, `/.versitygw-test/`, and `/bin/` go too; `/bin/` arrived with versitygw in `fd672c3`. So do `s3: true` in `/.github/workflows/ci.yml` and the `AWS_*` and `S3_*` lines in `/.env.example`. The `hashPort` comment in `/cmd/app/port.go` now gives the equivalent shell pipeline instead of pointing at `versitygw.sh`. `/cmd/app/port_internal_test.go` pins `app`, `web`, and `worker` ports, which I recomputed with `printf '%s' "$dir/$name" | cksum | awk '{ print 20000 + $1 % 10000 }'`; the `app` values matched the old pinned ones.
- `3f63d71` removes email identity: the Lettermint sender, `/jobs/email.go` and its test, `model.JobNameSendEmail` and `model.SendEmailJobData`, the sender parameter of `service.Setup`, the `tokens` table, `users.email`, `users.confirmed`, and the matching `model.User` fields. It also drops the `ErrorEmailConflict`, `ErrorTokenExpired`, and `ErrorTokenNotFound` aliases, the `EmailAddress` and `Keywords` aliases in `/model/glue.go`, and the email variables in `/.env.example`. `/.env.test.example` held only `APP_NAME` once the email variables went, and nothing in this app loads `.env.test`, so I deleted the file. `APP_NAME` stays in `/.env.example`, because glue's `app.Start` and the Makefile's Docker tag read it.
- `5775aec` removes the tenant layer: the `accounts` table, `users.account_id`, `model.Account`, `model.AccountID`, and the account row in `/sqlite/testdata/fixtures/admin.sql`.
- `a9283f8` is `go mod tidy`, which dropped the 19 `aws-sdk-go-v2` and `smithy-go` requirements.

Before touching the schema I rewrote `/sqlite/auth_test.go` with tests for all three of `GetUser`, `IsUserActive` (active, deactivated, and missing user), and `GetPermissions`. I also added schema tests to `/sqlitetest/database_test.go`: the exact table list, the exact `users` columns, and a `MigrateDown` check. The two schema-shape tests failed first ("Expected slice of length 9, but got 11" and "Expected slice of length 5, but got 8"), went to 10 and 6 after the email commit, and passed after the tenant commit.

### Why

Step 1 records the reasons for each removal. The order (S3, then email, then tenant) kept each commit building: S3 touched no schema, and the `users` table changes split cleanly between the email and tenant commits.

`Keywords` was the one removal that the brief didn't name. Glue defines it in `model/email.go` as the keyword map for email templates, and the `send-email` job data was its only user, so it belongs to the email group. `model.JobName` and its `String` method stay, as the type a fork's first job is named with.

### What worked

- All seven checks from the brief, after the review fixes in Step 3. `make lint` reported `0 issues.`. `make test` passed in all five test packages, with no external process started. `go build ./...` and `go vet ./...` were clean. `make watch` started only `[redo] Starting app` and `[redo] Starting tailwind`. `app.log` showed `msg="Starting server" component=http.Server address=http://localhost:23234` and `Starting job runner component=jobs.Runner jobs=[]`, and `curl` got `GET / -> 200`.
- `sqlite3 app.db` with `pragma foreign_keys = 1;` then `.tables` listed exactly `glue goqite migrations permissions roles roles_permissions sessions users users_roles`. `.schema users` shows `id`, `created`, `updated`, `name`, and `active`, plus the `users_updated_timestamp` trigger.
- The leftover grep from the brief now hits only `/versitygw.sh` (see below).

### What didn't work

My first S3 attempt ran everything in one shell command: `git rm -q versitygw.sh` plus a Python heredoc whose replacement strings contained the Makefile's `rm -rf .versitygw` line. Claude Code's built-in safety check refused all of it: "This command could not be checked for dangerous rm operations: the shell may read it differently than it was parsed." Its instructions say not to send that removal again without a person's approval, so I made the text edits with the Edit tool. **`/versitygw.sh` is still in the tree, waiting for someone to approve deleting it.** Later plain `git rm` calls for `/jobs/email.go`, `/jobs/email_test.go`, and `/.env.test.example` went through without trouble.

The email commit first went in without the new `/sqlite/auth_test.go`, so the committed tree still had the old test referencing `user.Email` and `model.AccountID`. I caught it in `git status` and amended before going on.

My first `MigrateDown` expectation was `[]string{"glue", "migrations"}`, which failed with "Expected slice of length 2, but got 1". Glue's own `1747220180-migrations` down migration drops the `glue` table, so only `migrations` is left.

Docker isn't installed on mini5 (`command not found: docker`), so `make build-docker` couldn't run. The `/Dockerfile` copies `tailwind.css`, `go.mod`, `go.sum`, `html`, `.`, `public`, and `sqlite/migrations`. All of them still exist, and it names nothing that was removed.

### What I learned

- Every foreign key in `/sqlite/migrations/1755714454-auth.up.sql` is `on delete cascade`. So `DROP TABLE` with `foreign_keys = 1` never fails on drop order, because the implicit `DELETE` cascades. A down migration in the wrong order passes even with data in the tables. I confirmed this in `sqlite3 :memory:`: with `on delete cascade` the drop succeeded, and without it, it failed with "FOREIGN KEY constraint failed".
- Glue's `sql.Helper.MigrateUp` picks up glue's own embedded migrations as well as `/sqlite/migrations`, which is where `glue` and `migrations` come from.
- The shared `maragudk/workflows` test workflow runs only `go test` and never reads `.env.test.example`, so deleting the file can't break CI.

### What was tricky

Deciding what counts as "its types" in the email group. I removed `Keywords` and `EmailAddress`, which only email used, and kept `JobName`, which is generic.

### What warrants review

- `/versitygw.sh` still needs deleting, by someone who can approve it.
- The deletion of `/.env.test.example`. I kept `/.env.test` in `/.gitignore`, because glue's Postgres and S3 test helpers load `../.env.test`, and a fork that adds them would otherwise risk committing secrets.
- Any `.env` copied from the old example still sets `AWS_*`, `S3_*`, `LETTERMINT_KEY`, and the email address variables. Nothing reads them any more, so they're harmless, but they're stale.

### Future work

None from this step beyond the `/versitygw.sh` deletion.

## Step 3: Self-review

**Author:** builder

### Prompt Context

**Verbatim prompt:** (from the brief) When the work is done and committed, self-review it with the `fabrik:code-review` skill, fix what it finds, and commit the fixes.

**Interpretation:** Run the cross-model panel over `main..HEAD`, fix the issues it surfaces, and commit the fixes.

**Inferred intent:** Catch what I can't see in my own diff before the lead reviews it.

### What I did

The panel was Claude (fable, sub-agent), OpenAI gpt-6.3-astra at xhigh effort (codex), and Gemini (agy, configured model). None of them found anything serious. These consensus findings went into `17223e7`:

- The `GetPermissions` test couldn't tell the user's permissions from anyone else's (codex and Gemini). Every role in it belonged to the tested user, so a query without the user filter would still pass. The test now gives moderator a permission admin lacks, and a `cat_sitter` role held by another user grants `feed_cat`. I checked it by changing the query to `where ur.user_id = ? or 1`, which made it fail with "Expected slice of length 3, but got 4", and then reverted.
- The table-list and `users`-column snapshot tests pinned glue's own tables and the template's exact schema (Claude and Gemini). Any glue upgrade, or a fork's first migration, would break them, so I deleted both. Schema shape is now checked by the manual `.tables` check, and by `GetUser`'s `select *` into a strict `model.User`, which fails on any extra column.
- The `service.Setup` comment still described waiting capabilities that no longer exist (Claude and Gemini). It now states the rule for the next capability.
- `jobs.Register` did nothing and didn't say why (Claude and Gemini). Its doc now says there are no jobs yet and how to add one. I kept the `opts.Log` default so the first job finds it ready.
- `/.env.test` in `/.gitignore` (Claude and Gemini): kept, for the reason given in Step 2.

I also took one single-reviewer nitpick because it was trivially right (codex): `not like 'sqlite_%'` treats `_` as a wildcard, so the down test now uses `not glob 'sqlite_*'`.

### Why

These fixes make the tests check what their names claim, and keep the template's tests from breaking on changes that have nothing to do with the app.

### What worked

Running each test fix against a deliberately broken query or migration showed which ones actually protect anything.

### What didn't work

Gemini also suggested loading fixtures in the `MigrateDown` test, so that a wrong drop order would fail. I added that and swapped the down migration to drop `permissions` before `roles_permissions`, and the test still passed. The cascade behavior described in Step 2 explains why, so I reverted to the simpler test.

### What I learned

A test fix that hasn't been seen to fail against a broken implementation may not test anything.

### What was tricky

The brief's check 6 asks for exactly these tables. A snapshot test enforces that, but in a template it turns into a trap for every fork, so it stays a manual check instead of a test.

### What warrants review

The new `TestDatabase_GetPermissions` in `/sqlite/auth_test.go`, and the `jobs.Register` doc comment in `/jobs/register.go`.

### Future work

None.

## Step 4: Delete `/versitygw.sh`

**Author:** builder

### Prompt Context

**Verbatim prompt:** Lead here. Markus approved removing versitygw.sh explicitly when he agreed to strip S3 (the list I put to him named the script, and he said yes). Go with your option 2: run a plain `git rm versitygw.sh` as its own command, with nothing else in it, commit it, add the line to the diary, re-run brief check 7, and update the report to STATUS: done.

**Interpretation:** Markus's approval of the S3 strip list, recorded in Step 1, covers deleting the script, so delete it with a plain, standalone command.

**Inferred intent:** Close the last gap in the strip, so check 7 comes back empty.

### What I did

I ran `git -C <worktree> rm -q versitygw.sh` on its own, and the safety check let it through. Brief check 7's grep now returns nothing (exit code 1).

### Why

Step 1 names `/versitygw.sh` in the S3 list that Markus agreed to. Nothing referenced the script after Step 2.

### What worked

A plain, single-purpose removal went through where the bundled command in Step 2 hadn't.

### What didn't work

Nothing failed in this step.

### What I learned

The safety check judges how parseable a command is, not just what it removes. Keeping a deletion in its own plain command, apart from heredocs that contain `rm` text, avoids the refusal.

### What was tricky

Nothing.

### What warrants review

Nothing beyond Step 2. This deletion completes it.

### Future work

None.
