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
- Some of the tests drive a browser, which you get with `NewBrowser(t)` on the network. They use Chrome or Chromium from where it's usually installed, preferably Chrome, or the binary in the `CHROME_PATH` environment variable. Playwright's builds, under `~/Library/Caches/ms-playwright` on a Mac, work.

### Signing in

Users sign in with OAuth, with any account on the AT Protocol network. All use of the OAuth SDK is in the `atproto` package. What kind of OAuth client the app is depends on `BASE_URL`.

- **On `localhost` or `127.0.0.1`**, which is the default, it's a localhost development client, which needs no configuration. The authorization server sends the browser back to `127.0.0.1`, so browse the app there. `/login` redirects from `localhost`, which has other cookies. Signing in only works in a browser on the same machine as the app.
- **Anywhere else**, it's a confidential client. `BASE_URL` must be a public HTTPS origin, because authorization servers fetch `/oauth-client-metadata.json` and `/oauth/jwks.json` from it. `OAUTH_PRIVATE_KEY` must have a key from `goat key generate -t P-256`, and `OAUTH_KEY_ID` any name for it. The app doesn't start without them.

There is one key, and no way to rotate it: **replacing the key signs every user out**, each of them the next time the app refreshes their tokens.

The app only asks for the `atproto` scope, which tells it who the user is. To read or write anything on a user's PDS, add scopes to `scopes` in `atproto/client.go`, and handle a user who declines them in `checkScopes` there. Then call the PDS with a session from `atproto.Client.Session`.

The running app always talks to the public network. Only tests can use the local one.

## Memory

Agent memory for this project. Use the `memory` skill before adding, changing, or removing entries.

### This repository is a template, not a deployed app

`maragudk/app` is an app template and isn't deployed anywhere, so changes need no deployment steps, secrets, or migration notes (Markus, 2026-12-21). An app created from the template inherits this file: there, delete this entry.

### The Go module is always `app`

Never rename the Go module, here or in an app created from the template: it is always `app` (Markus, 2026-12-21). The home page text and the Fathom site ID are likewise left as they are in the template.
