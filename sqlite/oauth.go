package sqlite

import (
	"context"
	"errors"

	"maragu.dev/glue/sql"

	"app/model"
)

// CreateOAuthRequest that hasn't been created before. The timestamps are ignored.
func (d *Database) CreateOAuthRequest(ctx context.Context, r model.OAuthRequest) error {
	query := `
		insert into oauth_requests (
			state, browser_id, redirect, account_did, auth_server_url, token_endpoint, revocation_endpoint,
			request_uri, scopes, pkce_verifier, auth_server_dpop_nonce, dpop_private_key
		) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	return d.H.Exec(ctx, query, r.State, r.BrowserID, r.Redirect, r.AccountDID, r.AuthServerURL, r.TokenEndpoint,
		r.RevocationEndpoint, r.RequestURI, r.Scopes, r.PKCEVerifier, r.AuthServerDPoPNonce, r.DPoPPrivateKey)
}

// TakeOAuthRequest with the given state, which deletes it, so it can only be taken once.
//
// The error is [model.ErrorOAuthRequestNotFound] if there is no such request, and
// [model.ErrorOAuthRequestOtherBrowser] if it belongs to another browser, which leaves it in place.
func (d *Database) TakeOAuthRequest(ctx context.Context, state, browserID string) (model.OAuthRequest, error) {
	var r model.OAuthRequest
	err := d.H.InTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.Get(ctx, &r, `select * from oauth_requests where state = ?`, state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return model.ErrorOAuthRequestNotFound
			}
			return err
		}

		if r.BrowserID != browserID {
			return model.ErrorOAuthRequestOtherBrowser
		}

		return tx.Exec(ctx, `delete from oauth_requests where state = ?`, state)
	})
	if err != nil {
		return model.OAuthRequest{}, err
	}
	return r, nil
}

// CreateOAuthSession for an existing user. The timestamps are ignored.
//
// The error is [model.ErrorUserNotFound] if there is no such user, and [model.ErrorUserInactive] if the user isn't
// active. An existing session is deleted when its user is deactivated.
func (d *Database) CreateOAuthSession(ctx context.Context, s model.OAuthSession) error {
	return d.H.InTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var active bool
		if err := tx.Get(ctx, &active, `select active from users where id = ?`, s.UserID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return model.ErrorUserNotFound
			}
			return err
		}
		if !active {
			return model.ErrorUserInactive
		}

		query := `
			insert into oauth_sessions (
				user_id, id, pds_url, auth_server_url, token_endpoint, revocation_endpoint, scopes, access_token,
				refresh_token, auth_server_dpop_nonce, pds_dpop_nonce, dpop_private_key
			) values (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
		return tx.Exec(ctx, query, s.UserID, s.ID, s.PDSURL, s.AuthServerURL, s.TokenEndpoint, s.RevocationEndpoint,
			s.Scopes, s.AccessToken, s.RefreshToken, s.AuthServerDPoPNonce, s.PDSDPoPNonce, s.DPoPPrivateKey)
	})
}

// GetOAuthSession of the given user. The error is [model.ErrorOAuthSessionNotFound] if there is no such session.
func (d *Database) GetOAuthSession(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (model.OAuthSession, error) {
	var s model.OAuthSession
	if err := d.H.Get(ctx, &s, `select * from oauth_sessions where user_id = ? and id = ?`, userID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return s, model.ErrorOAuthSessionNotFound
		}
		return s, err
	}
	return s, nil
}

// OAuthSessionExists for the given user.
func (d *Database) OAuthSessionExists(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (bool, error) {
	var exists bool
	query := `select exists (select 1 from oauth_sessions where user_id = ? and id = ?)`
	if err := d.H.Get(ctx, &exists, query, userID, id); err != nil {
		return false, err
	}
	return exists, nil
}

// UpdateOAuthSession with the tokens, nonces, and scopes of the given one. The rest of a session never changes.
//
// The error is [model.ErrorOAuthSessionNotFound] if there is no such session. It is never created, so an update that
// overlaps with a delete can't bring the session back.
func (d *Database) UpdateOAuthSession(ctx context.Context, s model.OAuthSession) error {
	query := `
		update oauth_sessions set
			refreshed = iif(access_token = ?1 and refresh_token = ?2, refreshed, strftime('%Y-%m-%dT%H:%M:%fZ')),
			access_token = ?1,
			refresh_token = ?2,
			auth_server_dpop_nonce = ?3,
			pds_dpop_nonce = ?4,
			scopes = ?5
		where user_id = ?6 and id = ?7
		returning id`
	var id model.OAuthSessionID
	err := d.H.Get(ctx, &id, query, s.AccessToken, s.RefreshToken, s.AuthServerDPoPNonce, s.PDSDPoPNonce, s.Scopes, s.UserID, s.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrorOAuthSessionNotFound
	}
	return err
}

// DeleteOAuthSession of the given user. It's not an error if there is no such session.
func (d *Database) DeleteOAuthSession(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error {
	return d.H.Exec(ctx, `delete from oauth_sessions where user_id = ? and id = ?`, userID, id)
}

// DeleteStaleOAuth requests created before the first given time, and sessions whose tokens were issued before the
// second. It returns how many it deleted of each.
func (d *Database) DeleteStaleOAuth(ctx context.Context, requestsBefore, sessionsBefore model.Time) (requests, sessions int, err error) {
	err = d.H.InTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var deleted []int
		if err := tx.Select(ctx, &deleted, `delete from oauth_requests where created < ? returning 1`, requestsBefore); err != nil {
			return err
		}
		requests = len(deleted)

		deleted = nil
		if err := tx.Select(ctx, &deleted, `delete from oauth_sessions where refreshed < ? returning 1`, sessionsBefore); err != nil {
			return err
		}
		sessions = len(deleted)
		return nil
	})
	return requests, sessions, err
}
