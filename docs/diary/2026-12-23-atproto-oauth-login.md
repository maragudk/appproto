# Diary: Sign in with atproto OAuth

The template has a DID-keyed `users` table and a local test network, but no way to sign in. This diary covers adding login: OAuth against the user's own authorization server, through indigo's OAuth client. Earlier steps are in `/docs/diary/2026-12-20-strip-for-atproto.md`, `/docs/diary/2026-12-21-did-keyed-users.md`, and `/docs/diary/2026-12-22-local-atproto-test-network.md`.

## Step 1: Decide the shape of login

**Author:** main

### Prompt Context

**Verbatim prompt:** Could you just build the login so it works? We can change the details later. Use your best judgment on the details. Make a PR when done, don't merge it.

Decisions Markus made before that, one at a time: "1: yeah, let's make a hook in glue to replace the logout handler, the same way we inject other middleware." (logout), "Try samsin's container with Caddy in front, fall back to the other approach if needed." (testing), and "atproto only" (scopes). On the four defects found in `../audioadastra`'s login he said "Don't know yet", and then handed me the details with the prompt above.

**Interpretation:** Write the requirements for login myself, choosing sensible defaults where Markus has not decided, and hand them to a builder. The result is a pull request for him to review, which I do not merge.

**Inferred intent:** Get a working sign-in into the template without a long round of questions. He would rather react to working code than decide details in the abstract.

### What I did

Wrote the requirements for a builder. The decisions that were mine to make, and what I chose:

- **Port from audioadastra, don't reinvent.** Its login is built on indigo's `atproto/auth/oauth` and was checked against the OAuth profile: PKCE, PAR, DPoP nonces, the `iss` check, and the `sub` check are all met or delegated to indigo. The template takes that design and fixes what was wrong with it.
- **Client type from `BASE_URL`.** A loopback `BASE_URL` gives indigo's localhost development client, which needs no keys and no hosted metadata. Anything else gives a confidential client with a P-256 key from the environment.
- **Token refresh is serialized in-process.** One live `ClientSession` per OAuth session, held in a cache, so indigo's own per-instance lock does the serializing. This assumes one app process, which is what an app on SQLite is. Audioadastra resumed a fresh session per call, so two concurrent requests could both spend the same single-use refresh token.
- **A dead OAuth session ends the browser session.** If the OAuth session row is gone, or a refresh fails for good, the row is deleted and the cookie session destroyed, so the user is signed out instead of looking signed in until the next call fails.
- **Stale rows are swept.** Abandoned sign-in attempts and expired sessions are deleted periodically.
- **Key rotation is left out.** indigo's client config holds one signing key, and a session is bound to the key that started it. Doing rotation properly needs more than publishing two keys. One key, documented as a limitation.
- **No in-process fake network yet.** With `atproto` as the only scope there are no partial grants to simulate, and the remaining failure paths (denied consent, a bad or replayed `state`, a wrong `iss`) can be reached with the real local network and plain HTTP requests.
- **Tests inject the local network; the app has no local-network mode.** Audioadastra switched SSRF protection off whenever a custom PLC URL was set in the environment. Here the app always uses indigo's safe defaults, and only tests pass in the test network's HTTP client and directory.

### Why

Each of the four defects is a way for sign-in to break later without anyone having changed the login code: a lost session under concurrent requests, a user who looks signed in but is not, tables that grow forever, and a key that cannot be replaced. The first three are cheap to fix by design now. The fourth is not, so it is recorded instead of half-solved.

### What worked

Having the earlier steps land first. The requirements for login can point at `sqlite.Database.SaveUser`, `atprototest.NewNetwork`, and glue's `HTTPLogoutInjector` as things that exist, instead of specifying them.

### What didn't work

Nothing has been built yet. One thing I could not resolve by thinking: Markus reaches dev servers on this machine from his MacBook over Tailscale, and the OAuth localhost client only works from a browser on the same machine as the app, because the authorization server redirects to `127.0.0.1`. Sign-in during development will work for agents driving a browser on this machine, and not for him from the MacBook, until the template has a way to run with a public HTTPS address in development. That is a real limitation and I will tell him.

### What I learned

- With `atproto` as the only scope, the template never calls the PDS after sign-in, so nothing in it refreshes a token. The refresh and dead-session handling exist for forks, which will call the PDS as soon as they write a record, and for Spaces.
- Glue's `Authorize` middleware redirects to `/login?redirect=...`. The login step has to honour that parameter and must only accept a local path, or it is an open redirect.

### What was tricky

Deciding how much to fix now. "Use your best judgment" and "we can change the details later" pull in different directions for the four defects. I fixed the three that are cheap by design and would be invisible until they bite, and deferred the one that needs real design work.

### What warrants review

The choices above are mine, not Markus's. He has not seen them. The pull request description must list them plainly so he can overrule any of them.

### Future work

Key rotation. A way to sign in during development from another machine. An in-process fake network once the template requests scopes a user can decline. A worked example record, an indexer, and Spaces are all still undecided.

## Step 2: Storage and the OAuth client

**Author:** builder

### Prompt Context

**Verbatim prompt:** Do not rename the Rex session. You are the builder for a task from your lead. Read the brief at /private/tmp/claude-502/s/015047202690/scratchpad/handoff-login/brief.md and follow it. Write your report to the file it names.
**Interpretation:** Build login as the brief describes it: port audioadastra's design, fix its five defects, and test it in a real browser. This step covers the two tables and the `atproto` package.
**Inferred intent:** A sign-in that works, and that stays working once a fork starts calling the PDS.

### What I did

I bumped glue to `2f0e98a`, and added `/sqlite/migrations/1797976396-oauth.up.sql` with `oauth_requests` and `oauth_sessions`, the types in `/model/oauth.go`, and the queries in `/sqlite/oauth.go`.

Then I wrote `/atproto`, the only non-test package that imports indigo. It differs from audioadastra's in these ways:

- **indigo doesn't write to the database.** Its `ClientAuthStore` is a struct in memory for one step of one flow (`flowStore` in `/atproto/store.go`), and the app stores the result itself.
- **Sessions are shared through weak pointers.** `Client` maps a DID and session ID to a `weak.Pointer` to the live `ClientSession`. Everyone who holds the session gets the same one, and the entry goes away when nobody does.
- **A refresh can only update a row, never create one,** so a refresh that overlaps with signing out can't bring the session back.
- **`invalid_grant` ends a session.** The row is deleted, and the error is `model.ErrorOAuthSessionNotFound`. Any other refresh error leaves the session alone.

`/atprototest` got a `Browser`, with chromedp, and the directory that its own test used to build.

### Why

indigo's store interface doesn't fit an app that checks things before it signs someone in. `StartAuthFlow` ignores the error from saving a request, and doesn't return the `state` that the app has to bind to the browser. `ProcessCallback` saves the session before the app has a `users` row for its foreign key, and before it can refuse a banned user.

indigo also uses `state` as the session ID. The session ID goes on spans and `state` must not, so the client makes its own session ID.

An ordinary cache with a size or an age limit can drop a session that is in use. The next caller then resumes a second one, which is the bug that the cache is there to prevent. A weak pointer can't do that.

### What worked

The test of many concurrent calls and refreshes found a bug that no reading had. See below.

### What didn't work

The concurrency test failed in most runs with this, from calls and not from refreshes:

```
API request failed (HTTP 401): invalid_dpop_proof: DPoP "ath" mismatch
```

indigo's `DoWithAuth` reads the access token, and then `NewHostDPoP` reads it again to sign the proof, under separate locks. If another call refreshes in between, the proof is for another token than the one sent. The session survives, but the call fails. `Session.call` now calls again if that is the error and the token did change. The PDS turns such a call away before processing it, so that is safe.

The browser tests hung on the PDS's consent page in about half the runs, with `authorize: context deadline exceeded`. From the screenshot I guessed that the button had moved under the pointer. A throwaway test that logged events and the button's state for every frame showed something else:

```
441 mousedown DIV AuthorizeDeny access 555,390
442 click DIV AuthorizeDeny access 555,390
445 button 511,370,89,40 disabled=true
459 button 511,370,89,40 disabled=false
```

The button is disabled for its first frame, and a click on it goes nowhere. `ClickButton` waits for one that isn't disabled.

A flow that starts with a server instead of a handle has no login hint, so the PDS shows a welcome page before the sign-in page. My first test didn't know that, and the field there is `identifier`, not `username`.

I also made one edit to a test file with an inline `perl` command, against the brief, which asks for the Edit and Write tools. Nothing broke, and I went back to the tools.

### What I learned

- chromedp has a generic API since v0.20, so audioadastra's helpers (v0.16) don't compile against it. `chromedp.Do` runs actions, and `chromedp.Run[T]` runs one and returns its value.
- The context of the first chromedp call owns the browser, so a timeout goes on each step and not on that.
- A PDS host under `.localhost` isn't a valid handle, since the TLD is reserved. That is the same error path as a host name that isn't a handle, so the fallback from handle to server covers both.

### What was tricky

Keeping what a user typed out of telemetry. indigo puts the identifier in its errors, and people do type passwords in the wrong field. `StartLogin` checks the format first, with an error that doesn't repeat the input.

### What warrants review

- `Client.Session`, `resume`, `forget`, and `dropUnused` in `/atproto/client.go`: is there ever more than one live `ClientSession` for a row?
- `isSessionEnded` in `/atproto/session.go` matches on the text of indigo's error, because indigo has no error value for it. A test against the real PDS covers it, so a change in indigo's wording fails a test.

### Future work

The two reads of the access token are a bug in indigo that is worth reporting there. The workaround can go when it's fixed.

## Step 3: Routes, pages, and the whole thing in a browser

**Author:** builder

### Prompt Context

**Verbatim prompt:** Do not rename the Rex session. You are the builder for a task from your lead. Read the brief at /private/tmp/claude-502/s/015047202690/scratchpad/handoff-login/brief.md and follow it. Write your report to the file it names.
**Interpretation:** The same prompt as in step 2. This step connects the client to the app: operations, routes, header, the sweep, and the tests of the whole app.
**Inferred intent:** Someone can sign in and out, and every way that it can go wrong ends on a page that makes sense.

### What I did

- `/service/oauth.go` has the operations: start a login, complete it, log out, check that an OAuth session exists, and delete stale rows. `CompleteLogin` revokes the new tokens if anything fails after it has them.
- `/http/login.go` has the routes and `localPath`, the open-redirect guard. `/http/auth.go` signs out a user whose OAuth session row is gone. Logout is registered through glue's `HTTPLogoutInjector`, and nowhere else.
- `/html/login.go` has the sign-in page and the page for a login that failed. The header in `/html/common.go` shows the handle and a sign-out button, or a link to sign in.
- `/cmd/app/main.go` makes the client and deletes stale rows at start and every hour. glue's `jobs` has no recurring jobs, so it's a ticker. `startOnNetwork` takes the test network as a Go value, and `start` passes nil.
- `/cmd/app/main_internal_test.go` has the six browser tests.

I planted the six faults from the brief one at a time. The intended tests failed for each. The output is in the report to the lead.

### Why

The browser is recognised by a random value in the cookie session, and not by keeping the `state` itself there, as audioadastra does. With the `state`, starting a login in a second tab overwrites the first, and the first can't complete. With one value for the browser, both can.

A user whose OAuth session is gone is redirected to the page they asked for, instead of getting that page as signed out at once. glue has already put the user ID in the request's context by then, and has no way to take it out.

### What worked

Testing the routes behind the same middleware that glue uses, but in the `http` package and with a sign-in route that only the test has. Most cases run in milliseconds and without the network.

glue's middleware needed nothing. The callback is a GET, which cross-origin protection lets through. The redirect to the authorization server comes after a form post, which a `form-action` directive could block, but the CSP has none, and `default-src` doesn't cover it.

### What didn't work

The first run of the browser tests failed with `no such table: users`. Each of them passed on its own. glue looks for migrations from the working directory, and only once per process. `TestStart` started the app from `/cmd/app` first, so no later test in the process had the app's migrations. All tests that start the app now change to the repository root first.

### What I learned

glue's `OpenTelemetry` middleware puts the raw query on the request's span as `url.query`, which for the callback has the authorization code and the `state`. A middleware in the app overwrites it, and a test looks for both values in all spans of a login. Requests that fail in glue's own middleware, before the app's, still have the query on their span. The code is of no use without the PKCE verifier and the DPoP key, but the right place to fix it is glue.

### What was tricky

`localPath` can't only look for `//`. Browsers read a backslash as a slash and drop tabs and newlines, so `/\evil.example` and `/<tab>/evil.example` go to another site too.

### What warrants review

- `localPath` and `CompleteLogin`, as the two places where a mistake is a security hole.
- Sessions that are never refreshed are deleted after 14 days for a localhost client and 180 days for a confidential one. With only the `atproto` scope nothing refreshes them, so that's also how long a sign-in lasts.

### Future work

- glue's not-found page is outside the app's middleware, so it shows the DID instead of the handle, and doesn't notice that an OAuth session is gone.
- glue could leave `url.query` out for routes that say so.
- Nothing limits how many logins someone can start. Each one makes a few requests and a row that lives for up to two hours.

## Step 4: Self-review with a panel, and what came out of it

**Author:** builder

### Prompt Context

**Verbatim prompt:** Do not rename the Rex session. You are the builder for a task from your lead. Read the brief at /private/tmp/claude-502/s/015047202690/scratchpad/handoff-login/brief.md and follow it. Write your report to the file it names.
**Interpretation:** The same prompt as in steps 2 and 3. This step is the review that the brief asks for before handing back.
**Inferred intent:** Find the mistakes in security-sensitive code before someone else does.

### What I did

Three reviewers read the diff: Claude (fable), OpenAI gpt-6.3-astra through codex, and Gemini through agy. I checked the claims that mattered against the code, the SDK, glue, and the PDS's own source, and then wrote failing tests before most of the fixes.

- Deactivating a user deletes their OAuth sessions, with a trigger in the migration, and `sqlite.Database.CreateOAuthSession` checks that the user is active in the same transaction as the insert. All three found the first part, and OpenAI the second.
- `atproto.Client.Session` always asks the store, also when the session is in memory.
- The state, the code, and the PKCE verifier are redacted from what an authorization server says in an error.
- The cookie session's token is renewed after a login succeeds instead of before. The old order wrote a cookie session for every request to the callback, and broke logins in other tabs for as long as the token exchange took.
- The pages of the callback don't load Fathom, because their URL has the state and the code.
- Smaller things: base URLs and server URLs with a query or fragment are rejected, host names can be in upper case, the write timeout has room for a slow login that also has to revoke, a session that can't be stored makes its span an error, and comments that described callers or the SDK's insides describe the code instead.

### Why

The trigger is there because the template has no operation for deactivating a user. Someone does it with SQL or with an operation that a fork adds, and a trigger covers both. It can't revoke the tokens at the authorization server.

### What worked

Three model families were worth it. Each had a finding of its own that led to a fix: the redaction and Fathom from OpenAI, the other tabs from Gemini, and the write timeout from Claude.

### What didn't work

OpenAI pointed out that the concurrency test proved less than it said, because it refreshed with the session in memory and not with the one in the store. I changed it to use a second client, and it failed with `token refresh failed: auth server request failed (HTTP 400): invalid_grant`. I took that for a real bug in how tokens are stored. It was the test: the second client had another base URL, so it was another OAuth client, and the server was right to refuse. With the same base URL it passed six times in a row with the race detector.

### What I learned

The client ID of a localhost client includes its callback URL, and so the port. If the app's port changes, its sessions from before can't be refreshed anymore.

Claude doubted that replacing the key ends sessions with `invalid_grant`. The PDS's source says that it does: "The session was initiated with a different key than the client assertion currently used".

### What was tricky

After the active check moved to the store, the planted fault for a deactivated user from step 3 was in code that no longer existed. I planted it and the one for serialized refresh again.

### What warrants review

- `users_deactivated_delete_oauth_sessions` in the migration, since a trigger is easy to overlook.
- The order of things in the callback in `/http/login.go`.

### Future work

- glue should keep the query of some routes off its span. All three reviewers raised it, and the app can't do more than it does, because its middleware runs inside glue's.
- If storing refreshed tokens fails and nothing changes them again before the session leaves memory, the user has to sign in again. Two reviewers raised it. It takes a database that can't be written to, so I only made it visible.

## Step 5: Start a browser that has a sandbox in CI

**Author:** ci-fix sub-agent

### Prompt Context

**Verbatim prompt:** (excerpts from a longer brief by the lead) "They pass on this Mac. On the GitHub Actions Ubuntu runner every test that starts a browser fails with: [...] No usable sandbox! [...] First, find out how /Users/maragubot/Developer/audioadastra handles this [...] Prefer doing the same thing here. Expected fix: start Chrome with the sandbox disabled (`chromedp.NoSandbox` / `--no-sandbox`) only where it is needed. [...] follow its condition unless you see a clear reason not to, and say which you chose and why."
**Interpretation:** The first CI run of pull request #5 failed. Make the browser start there, the way audioadastra does, and turn the sandbox off only if that's necessary.
**Inferred intent:** Green CI, without a weaker browser on developers' machines.

### What I did

audioadastra never turns the sandbox off. It starts `/usr/bin/google-chrome` by name, where the tests here left the choice to chromedp. `browserPath` in `/atprototest/browser.go` now prefers `google-chrome` from the PATH, after `CHROME_PATH` and before chromedp's own search. The sandbox stays on everywhere, so there is no condition on `CI` or the operating system.

The error for a browser that doesn't start now has the cause first, and the advice to install Chrome or set `CHROME_PATH` after it. `/AGENTS.md` says that Chrome is preferred.

### Why

chromedp looks for `chromium` before `google-chrome`, and GitHub's runner has both. Its image script installs Chrome from Google's package, but unpacks Chromium from a zip file and links it as `/usr/bin/chromium`. AppArmor blocks the sandbox for programs without a profile, and nothing gives that Chromium one. With Chrome, `--no-sandbox` isn't needed.

### What worked

Comparing the CI logs of the two repositories. audioadastra's last successful run was on the same version of the runner image, 20261214.36, so the difference had to be in the tests.

`make lint`, `go build ./...`, `go vet ./...`, `go test -short -count=1 ./...`, and `make test` pass. The browser tests also pass without `CHROME_PATH`, with a script called `google-chrome` on the PATH that starts Playwright's build, so the new lookup has started a real browser.

### What didn't work

Nothing failed locally. The failure in CI, for every test with a browser, was:

```
FATAL:content/browser/zygote_host/zygote_host_impl_linux.cc:145] No usable sandbox! If you are running on Ubuntu 23.10+ or another Linux distro that has disabled unprivileged user namespaces with AppArmor, see https://chromium.googlesource.com/chromium/src/+/main/docs/security/apparmor-userns-restrictions.md.
```

### What I learned

"No usable sandbox!" on a runner can mean that it's the wrong browser, and not that the machine can't have a sandbox.

### What was tricky

The error doesn't say which binary was started, so the log alone doesn't show that it was Chromium. That comes from chromedp's search order and the image's install script.

### What warrants review

- `browserPath`. This Mac can't reproduce the failure, so only CI can confirm the fix, after a push. I didn't look at the AppArmor profiles on the runner itself.
- I didn't run the tests with `CI=true`, because nothing in the fix depends on it.

### Future work

None if CI passes. If Chrome is blocked there too, the fallback is `chromedp.NoSandbox` when `CI` is `true`.
