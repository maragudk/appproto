package service

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	glueotel "maragu.dev/glue/otel"

	"app/model"
)

// loginTimeout for everything that a step of a login does, which includes several requests to servers that the user
// picks.
const loginTimeout = 20 * time.Second

type oauthRequestCreator interface {
	CreateOAuthRequest(ctx context.Context, r model.OAuthRequest) error
}

type loginStarter interface {
	StartLogin(ctx context.Context, identifier string) (redirectURL string, r model.OAuthRequest, err error)
}

// StartLogin wires [Fat.StartLogin] to the given store and OAuth client.
//
// Panics if the operation is already wired.
func StartLogin(f *Fat, db oauthRequestCreator, client loginStarter) {
	if f.startLogin != nil {
		panic("service: StartLogin already wired")
	}

	f.startLogin = func(ctx context.Context, identifier, browserID, redirect string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, loginTimeout)
		defer cancel()

		redirectURL, r, err := client.StartLogin(ctx, identifier)
		if err != nil {
			return "", err
		}
		trace.SpanFromContext(ctx).SetAttributes(attribute.String("oauth.auth_server", r.AuthServerURL))

		r.BrowserID = browserID
		r.Redirect = redirect
		if err := db.CreateOAuthRequest(ctx, r); err != nil {
			return "", err
		}
		return redirectURL, nil
	}
}

// StartLogin with a handle, a DID, or a server, and return the URL of the authorization server to send the user to.
//
// Only a browser with the same browser ID can complete the login. The redirect is the local path to send the user to
// after that.
//
// Panics unless the operation was wired, by [Setup] or by the function of the same name.
func (f *Fat) StartLogin(ctx context.Context, identifier, browserID, redirect string) (string, error) {
	if f.startLogin == nil {
		panic("service: StartLogin not wired; call service.StartLogin or service.Setup")
	}

	redirectURL, err := f.startLogin(ctx, identifier, browserID, redirect)
	setLoginOutcome(ctx, "started", err)
	return redirectURL, err
}

type loginStore interface {
	TakeOAuthRequest(ctx context.Context, state, browserID string) (model.OAuthRequest, error)
	SaveUser(ctx context.Context, id model.UserID, handle *string) (model.User, error)
	CreateOAuthSession(ctx context.Context, s model.OAuthSession) error
}

type loginCompleter interface {
	CompleteLogin(ctx context.Context, callback model.OAuthCallback, r model.OAuthRequest) (model.OAuthSession, *string, error)
	Revoke(ctx context.Context, s model.OAuthSession)
}

// CompleteLogin wires [Fat.CompleteLogin] to the given store and OAuth client.
//
// Panics if the operation is already wired.
func CompleteLogin(f *Fat, db loginStore, client loginCompleter) {
	if f.completeLogin != nil {
		panic("service: CompleteLogin already wired")
	}

	f.completeLogin = func(ctx context.Context, callback model.OAuthCallback, browserID string) (login model.Login, err error) {
		ctx, cancel := context.WithTimeout(ctx, loginTimeout)
		defer cancel()
		span := trace.SpanFromContext(ctx)

		// This spends the request, so whatever happens after this, the same callback can't be used again.
		r, err := db.TakeOAuthRequest(ctx, callback.State, browserID)
		if err != nil {
			return login, err
		}
		span.SetAttributes(attribute.String("oauth.auth_server", r.AuthServerURL))

		session, handle, err := client.CompleteLogin(ctx, callback, r)
		if err != nil {
			return login, err
		}
		span.SetAttributes(attribute.String("user.did", string(session.UserID)), attribute.String("oauth.session_id", string(session.ID)))

		// From here on there are live tokens, which nobody can revoke later if they aren't stored.
		defer func() {
			if err != nil {
				client.Revoke(ctx, session)
			}
		}()

		user, err := db.SaveUser(ctx, session.UserID, handle)
		if err != nil {
			return login, err
		}
		if !user.Active {
			return login, model.ErrorUserInactive
		}

		if err := db.CreateOAuthSession(ctx, session); err != nil {
			return login, err
		}
		return model.Login{UserID: user.ID, SessionID: session.ID, Redirect: r.Redirect}, nil
	}
}

// CompleteLogin with the callback from the authorization server, in the browser with the given ID. The user is created
// on the first login.
//
// The error is one of [model.ErrorOAuthRequestNotFound], [model.ErrorOAuthRequestOtherBrowser],
// [model.ErrorIssuerMismatch], [model.ErrorLoginDenied], [model.ErrorTokenExchange], [model.ErrorScopeNotGranted], and
// [model.ErrorUserInactive] if the login is refused. No session is left behind then.
//
// Panics unless the operation was wired, by [Setup] or by the function of the same name.
func (f *Fat) CompleteLogin(ctx context.Context, callback model.OAuthCallback, browserID string) (model.Login, error) {
	if f.completeLogin == nil {
		panic("service: CompleteLogin not wired; call service.CompleteLogin or service.Setup")
	}

	login, err := f.completeLogin(ctx, callback, browserID)
	setLoginOutcome(ctx, "completed", err)
	return login, err
}

// setLoginOutcome on the current span, which is the given one if there is no error.
func setLoginOutcome(ctx context.Context, outcome string, err error) {
	span := trace.SpanFromContext(ctx)
	if err == nil {
		span.SetAttributes(attribute.String("login.outcome", outcome))
		return
	}

	reason := "internal"
	for _, r := range []struct {
		err    error
		reason string
	}{
		{model.ErrorAccountNotFound, "account_not_found"},
		{model.ErrorAuthServerUnavailable, "auth_server_unavailable"},
		{model.ErrorIssuerMismatch, "issuer_mismatch"},
		{model.ErrorLoginDenied, "denied"},
		{model.ErrorOAuthRequestNotFound, "unknown_state"},
		{model.ErrorOAuthRequestOtherBrowser, "session_mismatch"},
		{model.ErrorScopeNotGranted, "scope"},
		{model.ErrorTokenExchange, "token_exchange"},
		{model.ErrorUserInactive, "inactive_user"},
	} {
		if errors.Is(err, r.err) {
			reason = r.reason
			break
		}
	}
	span.SetAttributes(attribute.String("login.outcome", "failed"), attribute.String("login.failure_reason", reason))
	// What a user decides or mistypes isn't an error.
	if !errors.Is(err, model.ErrorLoginDenied) && !errors.Is(err, model.ErrorAccountNotFound) {
		span.RecordError(err)
	}
}

type sessionEnder interface {
	EndSession(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error
}

// Logout wires [Fat.Logout] to the given OAuth client.
//
// Panics if the operation is already wired.
func Logout(f *Fat, client sessionEnder) {
	if f.logout != nil {
		panic("service: Logout already wired")
	}

	f.logout = client.EndSession
}

// Logout of the given OAuth session, which revokes and deletes it. The user's other sessions stay. It's not an error
// if there is no such session, or if it can't be revoked.
//
// Panics unless the operation was wired, by [Setup] or by the function of the same name.
func (f *Fat) Logout(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error {
	if f.logout == nil {
		panic("service: Logout not wired; call service.Logout or service.Setup")
	}

	trace.SpanFromContext(ctx).SetAttributes(attribute.String("user.did", string(userID)), attribute.String("oauth.session_id", string(id)))
	return f.logout(ctx, userID, id)
}

type oauthSessionExister interface {
	OAuthSessionExists(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (bool, error)
}

// OAuthSessionExists wires [Fat.OAuthSessionExists] to the given store.
//
// Panics if the operation is already wired.
func OAuthSessionExists(f *Fat, db oauthSessionExister) {
	if f.oauthSessionExists != nil {
		panic("service: OAuthSessionExists already wired")
	}

	f.oauthSessionExists = db.OAuthSessionExists
}

// OAuthSessionExists for the given user. A user whose session is gone is signed out.
//
// Panics unless the operation was wired, by [Setup] or by the function of the same name.
func (f *Fat) OAuthSessionExists(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (bool, error) {
	if f.oauthSessionExists == nil {
		panic("service: OAuthSessionExists not wired; call service.OAuthSessionExists or service.Setup")
	}

	return f.oauthSessionExists(ctx, userID, id)
}

type staleOAuthDeleter interface {
	DeleteStaleOAuth(ctx context.Context, requestsBefore, sessionsBefore model.Time) (requests, sessions int, err error)
}

type sessionAger interface {
	MaxSessionAge() time.Duration
}

// DeleteStaleOAuth wires [Fat.DeleteStaleOAuth] to the given store and OAuth client.
//
// Panics if the operation is already wired.
func DeleteStaleOAuth(f *Fat, db staleOAuthDeleter, client sessionAger) {
	if f.deleteStaleOAuth != nil {
		panic("service: DeleteStaleOAuth already wired")
	}

	f.deleteStaleOAuth = func(ctx context.Context) (err error) {
		ctx, span := f.tracer.Start(ctx, "oauth.delete_stale", trace.WithNewRoot(), trace.WithAttributes(glueotel.MainSpanAttributes()...))
		defer func() {
			if err != nil {
				span.RecordError(err)
				span.SetStatus(codes.Error, "error deleting stale OAuth requests and sessions")
			}
			span.End()
		}()

		now := time.Now().UTC()
		requests, sessions, err := db.DeleteStaleOAuth(ctx,
			model.Time{T: now.Add(-time.Hour)}, model.Time{T: now.Add(-client.MaxSessionAge())})
		span.SetAttributes(attribute.Int("oauth.deleted_requests", requests), attribute.Int("oauth.deleted_sessions", sessions))
		return err
	}
}

// DeleteStaleOAuth requests that nobody completed within an hour, and sessions that have not been refreshed for so long
// that the authorization server doesn't accept them anymore. It has a trace of its own.
//
// Panics unless the operation was wired, by [Setup] or by the function of the same name.
func (f *Fat) DeleteStaleOAuth(ctx context.Context) error {
	if f.deleteStaleOAuth == nil {
		panic("service: DeleteStaleOAuth not wired; call service.DeleteStaleOAuth or service.Setup")
	}

	return f.deleteStaleOAuth(ctx)
}
