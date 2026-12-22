package atproto

import (
	"runtime"
	"sync"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"maragu.dev/is"

	"app/model"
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
	t.Run("has one live session in memory however many ask for it, and none when nobody uses it", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		c, err := NewClient(NewClientOptions{BaseURL: "http://127.0.0.1:8080", Store: db})
		is.NotError(t, err)
		user, err := db.SaveUser(t.Context(), "did:plc:nobodyhomenobodyhomenobo", nil)
		is.NotError(t, err)
		key, err := atcrypto.GeneratePrivateKeyP256()
		is.NotError(t, err)
		is.NotError(t, db.CreateOAuthSession(t.Context(), model.OAuthSession{UserID: user.ID, ID: "session-1", DPoPPrivateKey: key.Multibase()}))

		func() {
			sessions := make([]*Session, 50)
			errs := make([]error, len(sessions))
			var wg sync.WaitGroup
			for i := range sessions {
				wg.Go(func() {
					sessions[i], errs[i] = c.Session(t.Context(), user.ID, "session-1")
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
