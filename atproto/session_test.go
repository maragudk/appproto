package atproto_test

import (
	"strings"
	"sync"
	"testing"

	"maragu.dev/is"

	"app/atprototest"
	"app/model"
	"app/sqlitetest"
)

func TestSession_Get(t *testing.T) {
	const getSession = "com.atproto.server.getSession"

	t.Run("calls the user's PDS as the user", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		c, s := loginAndSave(t, n, sqlitetest.NewDatabase(t))

		session, err := c.Session(t.Context(), s.UserID, s.ID)
		is.NotError(t, err)
		var out struct{ DID model.UserID }
		is.NotError(t, session.Get(t.Context(), getSession, nil, &out))
		is.Equal(t, s.UserID, out.DID)
	})

	t.Run("survives many concurrent calls and refreshes, each with a session of its own", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		db := sqlitetest.NewDatabase(t)
		c, s := loginAndSave(t, n, db)

		const calls = 10
		errs := make([]error, 2*calls)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() {
				<-start
				session, err := c.Session(t.Context(), s.UserID, s.ID)
				if err != nil {
					errs[i] = err
					return
				}
				if i%2 == 0 {
					errs[i] = session.Refresh(t.Context())
					return
				}
				errs[i] = session.Get(t.Context(), getSession, nil, nil)
			})
		}
		close(start)
		wg.Wait()
		for _, err := range errs {
			is.NotError(t, err)
		}

		// The refresh token that ended up in the store is a good one.
		stored, err := db.GetOAuthSession(t.Context(), s.UserID, s.ID)
		is.NotError(t, err)
		is.True(t, stored.RefreshToken != s.RefreshToken, "never refreshed")
		// The same OAuth client, but with nothing in memory, has only what's in the store.
		callback := toMap(t, c.ClientMetadata())["redirect_uris"].([]any)[0].(string)
		c = newClient(t, n, db, strings.TrimSuffix(callback, "/oauth/callback"))
		session, err := c.Session(t.Context(), s.UserID, s.ID)
		is.NotError(t, err)
		is.NotError(t, session.Refresh(t.Context()))
		is.NotError(t, session.Get(t.Context(), getSession, nil, nil))
	})
}

func TestSession_Refresh(t *testing.T) {
	t.Run("deletes the session from the store when the authorization server has ended it", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		db := sqlitetest.NewDatabase(t)
		c, s := loginAndSave(t, n, db)
		c.Revoke(t.Context(), s)

		session, err := c.Session(t.Context(), s.UserID, s.ID)
		is.NotError(t, err)
		is.Error(t, model.ErrorOAuthSessionNotFound, session.Refresh(t.Context()))

		_, err = db.GetOAuthSession(t.Context(), s.UserID, s.ID)
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
		_, err = c.Session(t.Context(), s.UserID, s.ID)
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
	})

	t.Run("keeps the session when the authorization server can't be reached", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		db := sqlitetest.NewDatabase(t)
		c, s := loginAndSave(t, n, db)
		session, err := c.Session(t.Context(), s.UserID, s.ID)
		is.NotError(t, err)

		transport := n.Client.Transport
		n.Client.Transport = unreachable
		is.Error(t, errUnreachable, session.Refresh(t.Context()))
		n.Client.Transport = transport

		is.NotError(t, session.Refresh(t.Context()))
	})
}
