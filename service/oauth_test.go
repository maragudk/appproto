package service_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"maragu.dev/glue/oteltest"
	"maragu.dev/is"

	"app/model"
	"app/service"
	"app/servicetest"
	"app/sqlite"
	"app/sqlitetest"
)

const userID = model.UserID("did:plc:ewvi7nxzyoun6zhxrhs64oiz")

var errOhNo = errors.New("oh no")

func TestFat_StartLogin(t *testing.T) {
	t.Run("remembers the request with the browser and the redirect, and returns where to go", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		f := servicetest.NewFat(t)
		service.StartLogin(f, db, &client{})

		url, err := f.StartLogin(t.Context(), "me.example.com", "browser-1", "/glitter")
		is.NotError(t, err)
		is.Equal(t, "https://auth.example.com/authorize", url)

		r, err := db.TakeOAuthRequest(t.Context(), "state-1", "browser-1")
		is.NotError(t, err)
		is.Equal(t, "/glitter", r.Redirect)
	})

	t.Run("fails when the request can't be remembered", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		f := servicetest.NewFat(t)
		service.StartLogin(f, db, &client{})

		_, err := f.StartLogin(t.Context(), "me.example.com", "", "/glitter")
		is.True(t, err != nil, "must fail")
	})
}

func TestFat_CompleteLogin(t *testing.T) {
	callback := model.OAuthCallback{State: "state-1", Issuer: "https://auth.example.com", Code: "code-1"}

	t.Run("saves the user and the session", func(t *testing.T) {
		db, c := sqlitetest.NewDatabase(t), &client{}
		f := servicetest.NewFat(t)
		service.CompleteLogin(f, db, c)
		createRequest(t, db)

		login, err := f.CompleteLogin(t.Context(), callback, "browser-1")
		is.NotError(t, err)
		is.Equal(t, model.Login{UserID: userID, SessionID: "session-1", Redirect: "/glitter"}, login)

		user, err := db.GetUser(t.Context(), userID)
		is.NotError(t, err)
		is.Equal(t, "me.example.com", *user.Handle)
		exists, err := db.OAuthSessionExists(t.Context(), userID, "session-1")
		is.NotError(t, err)
		is.True(t, exists)
		is.Equal(t, 0, len(c.revoked))
	})

	t.Run("refuses an inactive user, and revokes the session", func(t *testing.T) {
		db, c := sqlitetest.NewDatabase(t), &client{}
		f := servicetest.NewFat(t)
		service.CompleteLogin(f, db, c)
		createRequest(t, db)
		_, err := db.SaveUser(t.Context(), userID, nil)
		is.NotError(t, err)
		is.NotError(t, db.H.Exec(t.Context(), `update users set active = 0`))

		_, err = f.CompleteLogin(t.Context(), callback, "browser-1")
		is.Error(t, model.ErrorUserInactive, err)
		is.EqualSlice(t, []model.OAuthSessionID{"session-1"}, c.revoked)
		exists, err := db.OAuthSessionExists(t.Context(), userID, "session-1")
		is.NotError(t, err)
		is.True(t, !exists, "the session is in the store")
	})

	t.Run("revokes the session when it can't be saved", func(t *testing.T) {
		db, c := sqlitetest.NewDatabase(t), &client{}
		f := servicetest.NewFat(t)
		service.CompleteLogin(f, failingStore{db}, c)
		createRequest(t, db)

		_, err := f.CompleteLogin(t.Context(), callback, "browser-1")
		is.Error(t, errOhNo, err)
		is.EqualSlice(t, []model.OAuthSessionID{"session-1"}, c.revoked)
	})

	t.Run("doesn't contact the authorization server for another browser, or for an unknown state", func(t *testing.T) {
		db, c := sqlitetest.NewDatabase(t), &client{}
		f := servicetest.NewFat(t)
		service.CompleteLogin(f, db, c)
		createRequest(t, db)

		_, err := f.CompleteLogin(t.Context(), callback, "browser-2")
		is.Error(t, model.ErrorOAuthRequestOtherBrowser, err)
		_, err = f.CompleteLogin(t.Context(), model.OAuthCallback{State: "state-2"}, "browser-1")
		is.Error(t, model.ErrorOAuthRequestNotFound, err)
		is.Equal(t, 0, c.completed)
	})

	t.Run("says why it refused on the current span", func(t *testing.T) {
		tests := []struct {
			err    error
			reason string
		}{
			{err: model.ErrorLoginDenied, reason: "denied"},
			{err: model.ErrorIssuerMismatch, reason: "issuer_mismatch"},
			{err: model.ErrorTokenExchange, reason: "token_exchange"},
			{err: model.ErrorScopeNotGranted, reason: "scope"},
			{err: errOhNo, reason: "internal"},
		}
		for _, test := range tests {
			t.Run(test.reason, func(t *testing.T) {
				sr := oteltest.NewSpanRecorder(t)
				db := sqlitetest.NewDatabase(t)
				f := servicetest.NewFat(t)
				service.CompleteLogin(f, db, &client{err: test.err})
				createRequest(t, db)

				ctx, span := otel.Tracer("test").Start(t.Context(), "request")
				_, err := f.CompleteLogin(ctx, callback, "browser-1")
				span.End()
				is.Error(t, test.err, err)

				ended := sr.Ended()
				attributes := ended[len(ended)-1].Attributes()
				is.True(t, oteltest.HasAttribute(attributes, attribute.String("login.outcome", "failed")))
				is.True(t, oteltest.HasAttribute(attributes, attribute.String("login.failure_reason", test.reason)))
			})
		}
	})
}

func TestFat_DeleteStaleOAuth(t *testing.T) {
	t.Run("deletes requests older than an hour, and sessions older than the client's limit", func(t *testing.T) {
		sr := oteltest.NewSpanRecorder(t)
		db := sqlitetest.NewDatabase(t)
		f := servicetest.NewFat(t)
		service.DeleteStaleOAuth(f, db, &client{})
		_, err := db.SaveUser(t.Context(), userID, nil)
		is.NotError(t, err)

		// The margins are wide, so that it doesn't matter how long the test takes.
		for state, age := range map[string]time.Duration{"stale": 61 * time.Minute, "fresh": 30 * time.Minute} {
			is.NotError(t, db.CreateOAuthRequest(t.Context(), model.OAuthRequest{State: state, BrowserID: "browser-1", Redirect: "/"}))
			is.NotError(t, db.H.Exec(t.Context(), `update oauth_requests set created = ? where state = ?`, ago(age), state))
		}
		for id, age := range map[string]time.Duration{"stale": 15 * 24 * time.Hour, "fresh": 13 * 24 * time.Hour} {
			is.NotError(t, db.CreateOAuthSession(t.Context(), model.OAuthSession{UserID: userID, ID: model.OAuthSessionID(id)}))
			is.NotError(t, db.H.Exec(t.Context(), `update oauth_sessions set refreshed = ? where id = ?`, ago(age), id))
		}

		is.NotError(t, f.DeleteStaleOAuth(t.Context()))

		var left []string
		is.NotError(t, db.H.Select(t.Context(), &left, `select state from oauth_requests union all select id from oauth_sessions`))
		is.EqualSlice(t, []string{"fresh", "fresh"}, left)

		spans := sr.Ended()
		i := slices.IndexFunc(spans, func(s sdktrace.ReadOnlySpan) bool { return s.Name() == "oauth.delete_stale" })
		is.True(t, i != -1, "no span")
		is.True(t, oteltest.HasAttribute(spans[i].Attributes(), attribute.Int("oauth.deleted_requests", 1)))
		is.True(t, oteltest.HasAttribute(spans[i].Attributes(), attribute.Int("oauth.deleted_sessions", 1)))
	})
}

func ago(d time.Duration) model.Time {
	return model.Time{T: time.Now().UTC().Add(-d)}
}

func createRequest(t *testing.T, db *sqlite.Database) {
	t.Helper()

	is.NotError(t, db.CreateOAuthRequest(t.Context(), model.OAuthRequest{State: "state-1", BrowserID: "browser-1", Redirect: "/glitter"}))
}

// client stands in for an authorization server that lets the user sign in, or fails with err.
type client struct {
	err       error
	completed int
	revoked   []model.OAuthSessionID
}

func (c *client) StartLogin(context.Context, string) (string, model.OAuthRequest, error) {
	return "https://auth.example.com/authorize", model.OAuthRequest{State: "state-1"}, c.err
}

func (c *client) CompleteLogin(context.Context, model.OAuthCallback, model.OAuthRequest) (model.OAuthSession, *string, error) {
	c.completed++
	if c.err != nil {
		return model.OAuthSession{}, nil, c.err
	}
	return model.OAuthSession{UserID: userID, ID: "session-1"}, new("me.example.com"), nil
}

func (c *client) Revoke(_ context.Context, s model.OAuthSession) {
	c.revoked = append(c.revoked, s.ID)
}

func (c *client) MaxSessionAge() time.Duration {
	return 14 * 24 * time.Hour
}

// failingStore can't create sessions.
type failingStore struct {
	*sqlite.Database
}

func (failingStore) CreateOAuthSession(context.Context, model.OAuthSession) error {
	return errOhNo
}
