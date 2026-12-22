# Diary: A local atproto test network

OAuth login is the next large step for this template, and it cannot be tested against the real network. This diary covers the test network that login will be tested against: a local PLC directory and PDS in Docker, reachable over HTTPS, with Go helpers for tests. Login itself is a later step with its own diary.

## Step 1: Choose the stack

**Author:** main

### Prompt Context

**Verbatim prompt:** 2: Check what ../samsin did for testing, we have a compose setup

Followed, after the research came back, by: "Spaces is most definitely in Scope. mini5 has Docker installed now, it's fine as a dep here (better than the alternative, to run PDS etc. on the machine directly). Try samsin's container with Caddy in front, fall back to the other approach if needed."

**Interpretation:** Find out how samsin tests against atproto, decide whether that setup can carry OAuth tests for this template, and build on it if it can.

**Inferred intent:** Reuse a setup Markus already trusts instead of inventing a third one, and make sure it can also test Spaces, which are in scope for the template.

### What I did

A sub-agent read `../samsin` and compared it with `../audioadastra`, read-only. Its findings:

- Samsin's `testnet/` is one container that runs a PLC directory and one PDS in a single Node process, using Bluesky's `@atproto/dev-env` 0.10.2 (PDS 0.7.2). The image is pinned by digest and the npm tree by lockfile. It is read-only and disposable, and starts in 2.4 seconds once cached. It serves plain `http://localhost` and is exercised by a bash smoke test with password sessions. It has no OAuth tests, no Go tests, and is not in CI.
- That cannot carry OAuth as it stands: indigo's OAuth client requires an `https` issuer with no port, and its default transport blocks loopback addresses.
- Audioadastra has the working OAuth test setup: Postgres, a PLC built from a pinned commit, a floating `pds:0.4` image, and Caddy with a local CA serving `pds.localhost` and `*.test`. Go helpers trust the CA and dial those names on loopback. Browser tests run headless Chrome through sign-in and consent, and the stack runs in CI through the shared workflow with `compose: true`.

Markus chose samsin's container with Caddy in front, with audioadastra's stack as the fallback. Docker returns as a test dependency; the template removed it on 2026-11-25 (`/docs/diary/2026-11-25-remove-docker-deps.md`), and Markus judged it better than running a PDS directly on the machine. Docker Desktop is installed on mini5 at `~/.docker/bin/docker`, which is not on the default PATH.

### Why

Spaces are in scope for the template, and they need a recent PDS. Samsin's container already runs one and is fully pinned; audioadastra's `pds:0.4` is old and floating. The missing piece is TLS, which is what Caddy adds.

### What worked

Asking for a comparison of both projects rather than a description of one. It showed that the setup Markus pointed at lacked the thing we needed it for, and that the other project had exactly that piece.

### What didn't work

Nothing has been run yet. Whether the PDS in samsin's container will act as an OAuth authorization server at `https://pds.localhost` behind a proxy is a reading of published source, not a test result: `@atproto/dev-env` passes a `hostname` option through to the PDS, and that should make the issuer `https://pds.localhost`. The builder's first job is to find out.

### What I learned

- The shared CI workflow's `compose: true` runs a plain `docker compose up --wait`, so it needs a compose file at the repository root that works with no `--env-file`. Samsin's layout, with the compose file under `testnet/` and ports in `addresses.env`, does not fit that unchanged.
- Neither project gives each checkout its own network: both bind fixed host ports. This machine runs many agent sessions and worktrees at once, which is why the app's own port is derived from the checkout path.
- The PDS rejects `.localhost` handles, so test handles end in `.test`.

### What was tricky

Markus's instruction named samsin, but the OAuth test setup he may have been thinking of lives in audioadastra. The research settled it by showing what each has; his follow-up then chose samsin's container explicitly.

### What warrants review

The builder's evidence that an OAuth flow gets as far as it claims against the new stack, and that nothing binds a fixed host port that would collide with another checkout or with audioadastra's stack.

### Future work

OAuth login, tested against this network. An in-process fake network for failure paths, as in audioadastra's `atprototest/network.go`, belongs with login.

## Step 2: Build the network and show that it carries OAuth

**Author:** builder

### Prompt Context

**Verbatim prompt:** "Do not rename the Rex session. You are the builder for a task from your lead. Read the brief at /private/tmp/claude-502/s/015047202690/scratchpad/handoff-testnet/brief.md and follow it. Write your report to the file it names."

**Interpretation:** Find out first whether the PDS in samsin's container can be an OAuth authorization server behind Caddy. If it can, build the stack, the Makefile targets, and the Go helpers around it, and prove it with tests. If it can't, stop.

**Inferred intent:** Remove the largest unknown before login is built, and leave the login step a network it can trust.

### What I did

The unknown first. In the published source of `@atproto/pds` 0.7.2, any `hostname` other than `localhost` gives `publicUrl` as `https://<hostname>`, and the OAuth issuer is `publicUrl`. `@atproto/dev-env` passes `hostname` through. So the change to samsin's `start.mjs` is one option, `hostname: 'pds.localhost'`. Run behind Caddy, the metadata named `https://pds.localhost` as issuer, on the first try.

The stack is `/compose.yaml` with two services. `testnet` is samsin's container, with fixed ports inside, because only the ports on the host need to differ between checkouts. `caddy` serves the PDS as `https://pds.localhost` and `https://*.test`, and on a second, plain HTTP port it serves the PLC and the root certificate of its own CA. Both are built from `/testnet/Dockerfile`.

The Makefile derives a project name and two host ports from the checkout path. That is the same hash as the app's own port, so `/cmd/app/port.go` became the package `/port`. The new package `/atprototest` finds the network, fetches the root certificate from it, and returns a client that dials `.localhost` and `.test` hosts at the right port.

### Why

Serving the root certificate over HTTP means that Go needs no Docker command, no copied file, and no knowledge of the project name. It also can't go stale: every start makes a new CA, and a certificate left on disk from the previous start would fail in a confusing way.

`atprototest` tries this checkout's ports. In CI, where `CI` is `true`, it then tries the compose file's defaults if the connection is refused. Self-review led to the CI condition, as told below.

### What worked

Reading the source of the dev-env before running anything. It showed that the PDS does not need to reach its own public URL on port 443: the dev-env rewrites that URL to `http://localhost:<port>` for lookups inside the process. That was the one thing that could have made ports per checkout impossible.

Planting the faults. With the wrong upstream port in the Caddyfile, `make testnet-up` fails after 83 seconds with `container app-testnet-352088983-caddy-1 is unhealthy`. Without the healthchecks and Caddy's dependency, it returns early, and the first request failed in 3 of 3 tries: `http://127.0.0.1:21451/_health answered 502 Bad Gateway`.

### What didn't work

- **The sign-in page answered 400 to Go.** `StartAuthFlow` worked at once, but fetching its redirect URL gave an HTML error page with `{"error":"invalid_request","error_description":"Missing sec-fetch-site header"}`. The PDS wants the `Sec-Fetch-*` headers that a browser sends when it navigates. The test sets them.
- **Edits to the Caddyfile were ignored.** After turning HTTP/3 off, responses still had `alt-svc: h3=":443"`. The file was a bind mount, and Compose does not recreate a container when the content of a mounted file changes. A compose `configs` entry with `file:` behaved the same way. The Caddyfile is now copied into an image, so `up --build` sees a change. Without this, switching branches would have left the old proxy running.
- **`identity.NewDirectory` has no option to skip DNS for `.test` handles.** The field `SkipDNSDomainSuffixes` exists on `identity.BaseDirectory`, so the tests use `identity.NewBaseDirectory` and set it.
- **My first check of the CI path tested nothing.** I put `env -i ... docker` in a variable, and zsh does not split variables into words: `no such file or directory: env -i HOME=...`. The tests then failed because nothing was running. A shell function fixed it.
- **`make fmt` failed** with `goimports: command not found`. I ran it with `go run golang.org/x/tools/cmd/goimports@latest` instead.
- **Claude Code's safety check refused a command** that edited the Makefile through a heredoc with many `$$`, although it deleted nothing. I made the edits with the edit tool.

### What I learned

- Caddy advertises HTTP/3 by default. A browser would try UDP on a port that isn't published, so it is off.
- Caddy keeps the CA's private key in the same directory as the root certificate. Only the exact path `/root.crt` is served.
- `StartAuthFlow` needs three things replaced for a local network: `ClientApp.Client`, `ClientApp.Resolver.Client`, and `ClientApp.Dir`. Each has its own HTTP client that refuses loopback addresses.
- A headless Chromium shows the sign-in page with `--host-resolver-rules="MAP *.localhost:443 127.0.0.1:<port>, MAP *.test:443 127.0.0.1:<port>"` and `--ignore-certificate-errors`. I ran it once by hand; it is not a test.

### What was tricky

Which path to hash. The Makefile uses the shell's `$PWD` and Go uses `os.Getwd`, and both keep a symlinked path as it was typed. I checked that they agree through a symlink. A checkout reached by two different paths gets two networks.

### What warrants review

The self-review ran the `fabrik:code-review` panel: Claude (fable), OpenAI gpt-6.3-astra through codex, and a second Claude (fable) in place of Gemini, whose CLI stopped with `RESOURCE_EXHAUSTED (code 429): Individual quota reached`. So the panel had two model families, not three.

Fixed, all found by all three reviewers:

- **A checkout could test against another checkout's network.** The first version tried the default ports everywhere. If this checkout's network was down and another one had been started with a plain `docker compose up`, the tests passed against that one. The default ports are now only tried in CI.
- `NewNetwork` left idle connections open. It now closes them when the test ends.
- A package-level variable in a test was used in one function, and some comments described the Makefile and CI instead of the code beside them.

Not changed:

- **Hashed ports can collide.** All three raised this. Each checkout takes three ports out of 10,000, so with 20 checkouts there is about a 16% chance that some two are the same. The brief asks for this scheme, which is the app's own, and a collision fails with the port in the message: `listen tcp4 127.0.0.1:20409: bind: address already in use`. There is no override yet.
- **Two paths can give the same project name.** codex found a pair, `remove-db-index` and `create-pds-ci`, by searching for one in a 32-bit checksum. I reproduced it, but it won't happen by chance with tens of checkouts.
- **`go test` can report a cached pass with the network down.** I confirmed it: `ok app/atprototest (cached)`. This is how Go treats every external dependency. `make test` and CI use `-shuffle on`, which turns the cache off, and `/AGENTS.md` says to add `-count=1`.

To validate, run `make testnet-up`, `go test -count=1 -v ./atprototest`, and `make testnet-down`. The parts that most deserve a look are `candidates` and `connect` in `/atprototest/network.go`, and Caddy's healthcheck in `/compose.yaml`. The change to `/.github/workflows/ci.yml` has not run on GitHub; I ran the same commands locally with an empty environment.

### Future work

- OAuth login, with browser tests against this network.
- `make testnet-down` keeps the images, and a deleted worktree leaves its network running if nobody stopped it first. Someone could clean those up when worktrees are removed.
- The lockfile brings samsin's one open npm alert, for `zod`, into this repository.

## Step 3: Duplicate the port derivation

**Author:** review-fix sub-agent

### Prompt Context

**Verbatim prompt:** "I don't like that port is a package, too low-level to be its own package. Just duplicate the code." (Markus's review comment on `/cmd/app/main.go` in pull request #4, passed on by the lead with a brief.)

**Interpretation:** Put `/cmd/app` back to what it is on `main`, give `atprototest` its own unexported copy, and delete the `/port` package.

**Inferred intent:** Keep the package list to things that matter on their own. A small function in two places costs less than a package.

### What I did

I restored `/cmd/app` from `main`, so this pull request no longer changes it. `/atprototest/network.go` has its own `hashPort(dir, name)`, which `candidates` uses for `testnet-http` and `testnet-https`. `/port` is gone, and the comment in `/Makefile` that named `port.Hash` now names `hashPort` in `/atprototest/network.go`.

`TestHashPort` in `/atprototest/network_internal_test.go` pins both names for two fixed directories.

### Why

The Makefile, the app, and `atprototest` must agree on the hash, but nothing shares the code now. Pinned values from the shell in both Go tests make a copy that drifts fail its own test.

### What worked

I took the expected ports from `cksum` before running the Go test, and all four matched. The Makefile's own recipe, from `make -n testnet-addresses` with `$PWD` replaced by each fixed directory, printed the same four ports. Lint, build, vet, the short tests, and `make test` against the network passed.

### What didn't work

Nothing failed.

### What I learned

`atprototest` never used `port.Local`. It hashes the repository root that it finds itself, because tests run in their package's directory. So only the hash function is duplicated, not the `os.Getwd` wrapper or its test.

### What was tricky

Nothing in the code. The pinned Go tests don't cover the Makefile itself: if someone changes the formula there, only the tests that connect to the network fail.

### What warrants review

`git diff main -- cmd/app` should be empty, and `hashPort` in `/atprototest/network.go` should have the same body as in `/cmd/app/port.go`. Run `go test -short -count=1 ./atprototest ./cmd/app`.

### Future work

None.
