## Specific instructions for this project

This is a web app for

### Running

Start the app with `make watch`. This watches for file changes and automatically rebuilds/restarts, so it doesn't need to be restarted manually. Logs are written to `app.log`.

### Access

You can access the app in a browser using your "playwright-cli" skill. Each checkout gets its own port, so find the URL in the "Starting server" line in `app.log`.
You can access the SQLite database directly using `sqlite3 app.db`. ALWAYS run `pragma foreign_keys = 1;` as the first statement after connecting.

### Local test network

Tests that talk to the AT Protocol network use a local PLC directory and PDS in Docker. Docker Desktop's command is at `~/.docker/bin/docker`, which isn't always on the PATH, but the Makefile finds it there.

- `make testnet-up` starts it, `make testnet-down` stops it and deletes its data, and `make testnet-addresses` prints where it listens. Each checkout gets its own network and ports.
- `make test` starts it if needed. `go test -short ./...` skips the tests that need it. Go caches test results without looking at the network, so add `-count=1` when you run `go test` yourself.
- In a test, get it with `atprototest.NewNetwork(t)`, and call `CreateAccount(t)` on that for a fresh account.
- The app doesn't need it to start.

## Memory

Agent memory for this project. Use the `memory` skill before adding, changing, or removing entries.

### This repository is a template, not a deployed app

`maragudk/app` is an app template and isn't deployed anywhere, so changes need no deployment steps, secrets, or migration notes (Markus, 2026-12-21). An app created from the template inherits this file: there, delete this entry.

### The Go module is always `app`

Never rename the Go module, here or in an app created from the template: it is always `app` (Markus, 2026-12-21). The home page text and the Fathom site ID are likewise left as they are in the template.
