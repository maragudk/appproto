package atproto

import (
	"runtime"
	"sync"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"maragu.dev/is"

	"app/model"
	"app/sqlite"
	"app/sqlitetest"
)

func TestCheckScopes(t *testing.T) {
	t.Run("requires atproto, in any order and with anything else", func(t *testing.T) {
		is.NotError(t, checkScopes("atproto"))
		is.NotError(t, checkScopes("blob:*/* atproto"))

		for _, granted := range []string{"", "blob:*/*", "atprototype", "transition:atproto"} {
			is.Error(t, model.ErrorScopeNotGranted, checkScopes(granted))
		}
	})
}

func TestClient_Session_instances(t *testing.T) {
	const userID = model.UserID("did:plc:nobodyhomenobodyhomenobo")

	setup := func(t *testing.T) (*Client, *sqlite.Database) {
		t.Helper()

		db := sqlitetest.NewDatabase(t)
		c, err := NewClient(NewClientOptions{BaseURL: "http://127.0.0.1:8080", Store: db})
		is.NotError(t, err)
		_, err = db.SaveUser(t.Context(), userID, nil)
		is.NotError(t, err)
		key, err := atcrypto.GeneratePrivateKeyP256()
		is.NotError(t, err)
		is.NotError(t, db.CreateOAuthSession(t.Context(), model.OAuthSession{UserID: userID, ID: "session-1", DPoPPrivateKey: key.Multibase()}))
		return c, db
	}

	t.Run("doesn't give out a session that is gone from the store, even if it's in use", func(t *testing.T) {
		c, db := setup(t)
		session, err := c.Session(t.Context(), userID, "session-1")
		is.NotError(t, err)
		is.NotError(t, db.DeleteOAuthSession(t.Context(), userID, "session-1"))

		_, err = c.Session(t.Context(), userID, "session-1")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
		is.Equal(t, 0, c.liveSessions())
		runtime.KeepAlive(session)
	})

	t.Run("has one live session in memory however many ask for it, and none when nobody uses it", func(t *testing.T) {
		c, _ := setup(t)

		func() {
			sessions := make([]*Session, 50)
			errs := make([]error, len(sessions))
			var wg sync.WaitGroup
			for i := range sessions {
				wg.Go(func() {
					sessions[i], errs[i] = c.Session(t.Context(), userID, "session-1")
				})
			}
			wg.Wait()

			instances := map[*oauth.ClientSession]bool{}
			for i, s := range sessions {
				is.NotError(t, errs[i])
				instances[s.session] = true
			}
			is.Equal(t, 1, len(instances))
			is.Equal(t, 1, c.liveSessions())
			runtime.KeepAlive(sessions)
		}()

		// Cleanups run some time after a collection. The test times out if they never do.
		for c.liveSessions() > 0 {
			runtime.GC()
		}
	})
}

func (c *Client) liveSessions() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sessions)
}
