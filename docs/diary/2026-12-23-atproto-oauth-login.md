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
