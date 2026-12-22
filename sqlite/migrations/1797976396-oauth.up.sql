-- Everything secret in these tables is stored in plaintext: tokens, DPoP private keys, and PKCE verifiers.
-- Whoever can read the database can act as the signed-in users, within the scopes they granted.

-- Pending sign-ins, from when the user is sent to their authorization server until they come back.
create table oauth_requests (
  state text primary key,
  created text not null default (strftime('%Y-%m-%dT%H:%M:%fZ')),
  updated text not null default (strftime('%Y-%m-%dT%H:%M:%fZ')),
  -- A random value that only the browser that started the sign-in can present.
  browser_id text not null check ( browser_id != '' ),
  -- The local path to send the user to afterwards.
  redirect text not null check ( redirect glob '/*' ),
  -- The DID the sign-in was started for, which is null if it was started with a server.
  account_did text,
  auth_server_url text not null,
  token_endpoint text not null,
  revocation_endpoint text not null,
  request_uri text not null,
  scopes text not null,
  pkce_verifier text not null,
  auth_server_dpop_nonce text not null,
  dpop_private_key text not null
) strict;

create trigger oauth_requests_updated_timestamp after update on oauth_requests begin
  update oauth_requests set updated = strftime('%Y-%m-%dT%H:%M:%fZ') where state = old.state;
end;

create index oauth_requests_created_idx on oauth_requests (created);

-- One row per browser a user is signed in with.
create table oauth_sessions (
  user_id text not null references users (id) on delete cascade,
  id text not null,
  created text not null default (strftime('%Y-%m-%dT%H:%M:%fZ')),
  updated text not null default (strftime('%Y-%m-%dT%H:%M:%fZ')),
  -- When the current tokens were issued. The authorization server counts the refresh token's lifetime from then.
  refreshed text not null default (strftime('%Y-%m-%dT%H:%M:%fZ')),
  pds_url text not null,
  auth_server_url text not null,
  token_endpoint text not null,
  revocation_endpoint text not null,
  scopes text not null,
  access_token text not null,
  refresh_token text not null,
  auth_server_dpop_nonce text not null,
  pds_dpop_nonce text not null,
  dpop_private_key text not null,
  primary key (user_id, id)
) strict;

create trigger oauth_sessions_updated_timestamp after update on oauth_sessions begin
  update oauth_sessions set updated = strftime('%Y-%m-%dT%H:%M:%fZ') where user_id = old.user_id and id = old.id;
end;

create index oauth_sessions_refreshed_idx on oauth_sessions (refreshed);

-- A user who isn't active has no sessions, however they were deactivated. This throws the tokens away, but it can't
-- revoke them at the authorization server.
create trigger users_deactivated_delete_oauth_sessions after update of active on users when new.active = 0 begin
  delete from oauth_sessions where user_id = new.id;
end;
