package sqlite_test

import (
	"testing"
	"time"

	"maragu.dev/is"

	"app/model"
	"app/sqlite"
	"app/sqlitetest"
)

func TestDatabase_TakeOAuthRequest(t *testing.T) {
	t.Run("returns the request as it was created, once", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		expected := newOAuthRequest("state-1")

		is.NotError(t, db.CreateOAuthRequest(t.Context(), expected))

		actual, err := db.TakeOAuthRequest(t.Context(), "state-1", "browser-1")
		is.NotError(t, err)
		is.True(t, !actual.Created.T.IsZero(), "created is set")
		is.NotNil(t, actual.AccountDID)
		is.Equal(t, *expected.AccountDID, *actual.AccountDID)
		actual.Created, actual.Updated, actual.AccountDID = model.Time{}, model.Time{}, expected.AccountDID
		is.Equal(t, expected, actual)

		_, err = db.TakeOAuthRequest(t.Context(), "state-1", "browser-1")
		is.Error(t, model.ErrorOAuthRequestNotFound, err)
	})

	t.Run("keeps an absent account absent", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		r := newOAuthRequest("state-1")
		r.AccountDID = nil
		is.NotError(t, db.CreateOAuthRequest(t.Context(), r))

		actual, err := db.TakeOAuthRequest(t.Context(), "state-1", "browser-1")
		is.NotError(t, err)
		is.Nil(t, actual.AccountDID)
	})

	t.Run("returns ErrorOAuthRequestNotFound for an unknown state", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		_, err := db.TakeOAuthRequest(t.Context(), "state-1", "browser-1")
		is.Error(t, model.ErrorOAuthRequestNotFound, err)
	})

	t.Run("refuses another browser, and leaves the request for the right one", func(t *testing.T) {
		for _, browserID := range []string{"browser-2", ""} {
			db := sqlitetest.NewDatabase(t)
			is.NotError(t, db.CreateOAuthRequest(t.Context(), newOAuthRequest("state-1")))

			_, err := db.TakeOAuthRequest(t.Context(), "state-1", browserID)
			is.Error(t, model.ErrorOAuthRequestOtherBrowser, err)

			_, err = db.TakeOAuthRequest(t.Context(), "state-1", "browser-1")
			is.NotError(t, err)
		}
	})
}

func TestDatabase_CreateOAuthRequest(t *testing.T) {
	t.Run("rejects a state that is already in use", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		is.NotError(t, db.CreateOAuthRequest(t.Context(), newOAuthRequest("state-1")))

		is.True(t, db.CreateOAuthRequest(t.Context(), newOAuthRequest("state-1")) != nil, "must fail")
	})

	t.Run("rejects a request without a browser, or with a redirect that isn't a path", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		r := newOAuthRequest("state-1")
		r.BrowserID = ""
		is.True(t, isCheckConstraintError(db.CreateOAuthRequest(t.Context(), r)))

		r = newOAuthRequest("state-1")
		r.Redirect = "https://evil.example"
		is.True(t, isCheckConstraintError(db.CreateOAuthRequest(t.Context(), r)))
	})
}

func TestDatabase_CreateOAuthSession(t *testing.T) {
	t.Run("creates a session that can be read back", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		expected := newOAuthSession("session-1")

		is.NotError(t, db.CreateOAuthSession(t.Context(), expected))

		actual, err := db.GetOAuthSession(t.Context(), adminID, "session-1")
		is.NotError(t, err)
		is.True(t, !actual.Created.T.IsZero(), "created is set")
		is.True(t, !actual.Refreshed.T.IsZero(), "refreshed is set")
		is.Equal(t, expected, withoutTimes(actual))
	})

	t.Run("lets a user have more than one session", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))

		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-2")))
		is.Equal(t, 2, count(t, db, "oauth_sessions"))
	})

	t.Run("rejects a session for a user that doesn't exist", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)

		is.Error(t, model.ErrorUserNotFound, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))
	})

	t.Run("returns ErrorUserInactive for a user who is not active", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		is.NotError(t, db.H.Exec(t.Context(), `update users set active = 0 where id = ?`, adminID))

		is.Error(t, model.ErrorUserInactive, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))
		is.Equal(t, 0, count(t, db, "oauth_sessions"))
	})

	t.Run("creates sessions that are deleted when their user is deactivated, and only then", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		other := newOAuthSession("session-2")
		other.UserID = "did:plc:nobodyhomenobodyhomenobo"
		_, err := db.SaveUser(t.Context(), other.UserID, nil)
		is.NotError(t, err)
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))
		is.NotError(t, db.CreateOAuthSession(t.Context(), other))

		is.NotError(t, db.H.Exec(t.Context(), `update users set active = 1, handle = 'me.example.com' where id = ?`, adminID))
		is.Equal(t, 2, count(t, db, "oauth_sessions"))

		is.NotError(t, db.H.Exec(t.Context(), `update users set active = 0 where id = ?`, adminID))
		is.Equal(t, 1, count(t, db, "oauth_sessions"))
		_, err = db.GetOAuthSession(t.Context(), other.UserID, other.ID)
		is.NotError(t, err)
	})

	t.Run("creates sessions that are deleted with their user", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))

		is.NotError(t, db.H.Exec(t.Context(), `delete from users where id = ?`, adminID))
		is.Equal(t, 0, count(t, db, "oauth_sessions"))
	})
}

func TestDatabase_GetOAuthSession(t *testing.T) {
	t.Run("returns ErrorOAuthSessionNotFound for an unknown session, or another user's", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))

		_, err := db.GetOAuthSession(t.Context(), adminID, "session-2")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)

		_, err = db.GetOAuthSession(t.Context(), "did:plc:nobodyhomenobodyhomenobo", "session-1")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
	})
}

func TestDatabase_OAuthSessionExists(t *testing.T) {
	t.Run("returns whether the user has the session", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))

		tests := []struct {
			name     string
			userID   model.UserID
			id       model.OAuthSessionID
			expected bool
		}{
			{name: "the session", userID: adminID, id: "session-1", expected: true},
			{name: "an unknown session", userID: adminID, id: "session-2"},
			{name: "no session ID", userID: adminID},
			{name: "another user's session", userID: "did:plc:nobodyhomenobodyhomenobo", id: "session-1"},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				exists, err := db.OAuthSessionExists(t.Context(), test.userID, test.id)
				is.NotError(t, err)
				is.Equal(t, test.expected, exists)
			})
		}
	})
}

func TestDatabase_UpdateOAuthSession(t *testing.T) {
	const old = "2000-01-01T00:00:00.000Z"

	t.Run("updates tokens, nonces, and scopes, and the refreshed time with the tokens", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		s := newOAuthSession("session-1")
		is.NotError(t, db.CreateOAuthSession(t.Context(), s))
		is.NotError(t, db.H.Exec(t.Context(), `update oauth_sessions set refreshed = ?`, old))

		s.AccessToken, s.RefreshToken = "access-2", "refresh-2"
		s.AuthServerDPoPNonce, s.PDSDPoPNonce = "auth-nonce-2", "pds-nonce-2"
		s.Scopes = "atproto blob:*/*"
		is.NotError(t, db.UpdateOAuthSession(t.Context(), s))

		actual, err := db.GetOAuthSession(t.Context(), adminID, "session-1")
		is.NotError(t, err)
		is.Equal(t, s, withoutTimes(actual))
		is.True(t, actual.Refreshed.String() != old, "refreshed is bumped")
	})

	t.Run("leaves the refreshed time alone when only a nonce changes", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		s := newOAuthSession("session-1")
		is.NotError(t, db.CreateOAuthSession(t.Context(), s))
		is.NotError(t, db.H.Exec(t.Context(), `update oauth_sessions set refreshed = ?`, old))

		s.PDSDPoPNonce = "pds-nonce-2"
		is.NotError(t, db.UpdateOAuthSession(t.Context(), s))

		actual, err := db.GetOAuthSession(t.Context(), adminID, "session-1")
		is.NotError(t, err)
		is.Equal(t, "pds-nonce-2", actual.PDSDPoPNonce)
		is.Equal(t, old, actual.Refreshed.String())
	})

	t.Run("doesn't bring back a session that has been deleted", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		s := newOAuthSession("session-1")
		is.NotError(t, db.CreateOAuthSession(t.Context(), s))
		is.NotError(t, db.DeleteOAuthSession(t.Context(), adminID, "session-1"))

		is.Error(t, model.ErrorOAuthSessionNotFound, db.UpdateOAuthSession(t.Context(), s))
		is.Equal(t, 0, count(t, db, "oauth_sessions"))
	})
}

func TestDatabase_DeleteOAuthSession(t *testing.T) {
	t.Run("deletes only the given session, and accepts one that doesn't exist", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-1")))
		is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession("session-2")))

		is.NotError(t, db.DeleteOAuthSession(t.Context(), adminID, "session-1"))
		is.NotError(t, db.DeleteOAuthSession(t.Context(), adminID, "session-1"))

		_, err := db.GetOAuthSession(t.Context(), adminID, "session-1")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
		_, err = db.GetOAuthSession(t.Context(), adminID, "session-2")
		is.NotError(t, err)
	})
}

func TestDatabase_DeleteStaleOAuth(t *testing.T) {
	t.Run("deletes requests and sessions from before their limits, and leaves the rest", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t, sqlitetest.WithFixtures("admin"))
		for _, name := range []string{"stale", "fresh"} {
			is.NotError(t, db.CreateOAuthRequest(t.Context(), newOAuthRequest(name)))
			is.NotError(t, db.CreateOAuthSession(t.Context(), newOAuthSession(model.OAuthSessionID(name))))
		}
		limit := time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)
		before, at := model.Time{T: limit.Add(-time.Millisecond)}, model.Time{T: limit}
		is.NotError(t, db.H.Exec(t.Context(), `update oauth_requests set created = iif(state = 'stale', ?, ?)`, before, at))
		is.NotError(t, db.H.Exec(t.Context(), `update oauth_sessions set refreshed = iif(id = 'stale', ?, ?)`, before, at))

		requests, sessions, err := db.DeleteStaleOAuth(t.Context(), at, at)
		is.NotError(t, err)
		is.Equal(t, 1, requests)
		is.Equal(t, 1, sessions)

		_, err = db.TakeOAuthRequest(t.Context(), "stale", "browser-1")
		is.Error(t, model.ErrorOAuthRequestNotFound, err)
		_, err = db.TakeOAuthRequest(t.Context(), "fresh", "browser-1")
		is.NotError(t, err)
		_, err = db.GetOAuthSession(t.Context(), adminID, "stale")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
		_, err = db.GetOAuthSession(t.Context(), adminID, "fresh")
		is.NotError(t, err)
	})
}

func newOAuthRequest(state string) model.OAuthRequest {
	return model.OAuthRequest{
		State:               state,
		BrowserID:           "browser-1",
		Redirect:            "/glitter?colour=all",
		AccountDID:          new(adminID),
		AuthServerURL:       "https://auth.example.com",
		TokenEndpoint:       "https://auth.example.com/token",
		RevocationEndpoint:  "https://auth.example.com/revoke",
		RequestURI:          "urn:ietf:params:oauth:request_uri:1",
		Scopes:              "atproto",
		PKCEVerifier:        "verifier",
		AuthServerDPoPNonce: "auth-nonce",
		DPoPPrivateKey:      "key",
	}
}

func newOAuthSession(id model.OAuthSessionID) model.OAuthSession {
	return model.OAuthSession{
		UserID:              adminID,
		ID:                  id,
		PDSURL:              "https://pds.example.com",
		AuthServerURL:       "https://auth.example.com",
		TokenEndpoint:       "https://auth.example.com/token",
		RevocationEndpoint:  "https://auth.example.com/revoke",
		Scopes:              "atproto",
		AccessToken:         "access",
		RefreshToken:        "refresh",
		AuthServerDPoPNonce: "auth-nonce",
		PDSDPoPNonce:        "pds-nonce",
		DPoPPrivateKey:      "key",
	}
}

func withoutTimes(s model.OAuthSession) model.OAuthSession {
	s.Created, s.Updated, s.Refreshed = model.Time{}, model.Time{}, model.Time{}
	return s
}

func count(t *testing.T, db *sqlite.Database, table string) int {
	t.Helper()

	var count int
	is.NotError(t, db.H.Get(t.Context(), &count, `select count(*) from `+table))
	return count
}
