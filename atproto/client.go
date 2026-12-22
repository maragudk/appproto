// Package atproto signs users in with their AT Protocol accounts, and calls their PDSes on their behalf.
//
// The underlying SDK stays inside this package. Everything else gets and gives the app's own types and errors.
package atproto

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"maragu.dev/errors"

	"app/model"
)

// scopes that every sign-in asks the user for. This is the place to add what an app needs, such as
// "repo:com.example.post" to write records of that type.
//
// A user can decline scopes, so every scope here must also be handled in [checkScopes].
var scopes = []string{"atproto"}

// checkScopes that a user granted, separated by spaces, against what the app can't do without.
//
// Compare what the scopes allow and not the strings, because an authorization server can grant the same access in
// other words than it was asked for. That doesn't apply to "atproto", which has only one form.
func checkScopes(granted string) error {
	if !slices.Contains(strings.Fields(granted), "atproto") {
		return model.ErrorScopeNotGranted
	}
	return nil
}

type sessionStore interface {
	GetOAuthSession(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (model.OAuthSession, error)
	UpdateOAuthSession(ctx context.Context, s model.OAuthSession) error
	DeleteOAuthSession(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error
}

// Client is the app's OAuth client, which signs users in and gives out their [Session]. It is safe for concurrent use.
//
// Only one process can use a session store at a time. Refresh tokens are single-use, and what keeps two requests from
// spending the same one is that the Client has at most one live session in memory for each session in the store.
type Client struct {
	app     *oauth.ClientApp
	baseURL string
	name    string
	store   sessionStore
	tracer  trace.Tracer

	mu sync.Mutex
	// sessions in use. The pointers are weak, so that an entry lives for exactly as long as something uses the session.
	// Dropping entries by age or number instead could drop one in use, and then there would be two of it.
	sessions map[sessionKey]weak.Pointer[oauth.ClientSession]
}

type sessionKey struct {
	userID model.UserID
	id     model.OAuthSessionID
}

// Network to use instead of the public one, for tests.
type Network struct {
	Directory  identity.Directory
	HTTPClient *http.Client
}

type NewClientOptions struct {
	// AppName to show to users at their authorization server.
	AppName string
	// BaseURL of the app. If it's on localhost or 127.0.0.1, the client is a localhost development client. Otherwise,
	// it's a confidential client, and the URL must be a public HTTPS origin.
	BaseURL string
	// KeyID is any name for the private key. Required for a confidential client.
	KeyID string
	// Network is nil for the public network, with the protections against server-side request forgery on.
	Network *Network
	// PrivateKey is a P-256 key in multibase encoding, which the app authenticates with to authorization servers.
	// Required for a confidential client.
	//
	// There is only one key, and no way to rotate it. An authorization server ties a session to the key it was started
	// with, so replacing the key ends every session the next time its tokens are refreshed, which signs every user out.
	PrivateKey string
	Store      sessionStore
}

// NewClient with the given options. The error says what to do about missing or invalid ones.
func NewClient(opts NewClientOptions) (*Client, error) {
	config, err := newConfig(opts)
	if err != nil {
		return nil, err
	}

	app := oauth.NewClientApp(&config, nil)
	// A sign-in needs a recent answer to who has a handle, so keep the cache time below the 10 minutes that the OAuth
	// specification allows.
	app.Dir = identity.NewDirectory(identity.WithTryAuthoritativeDNS(true), identity.WithCacheHitTTL(5*time.Minute))
	if opts.Network != nil {
		app.Client = opts.Network.HTTPClient
		app.Dir = opts.Network.Directory
		app.Resolver.Client = opts.Network.HTTPClient
	}

	return &Client{
		app:      app,
		baseURL:  strings.TrimSuffix(opts.BaseURL, "/"),
		name:     opts.AppName,
		store:    opts.Store,
		tracer:   otel.Tracer("app/atproto"),
		sessions: map[sessionKey]weak.Pointer[oauth.ClientSession]{},
	}, nil
}

func newConfig(opts NewClientOptions) (oauth.ClientConfig, error) {
	u, err := url.Parse(opts.BaseURL)
	if err != nil || u.Host == "" {
		return oauth.ClientConfig{}, errors.Newf("base URL %q must be an absolute URL", opts.BaseURL)
	}

	if u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" {
		// The OAuth specification only allows redirects to the loopback address, and not to the name localhost.
		callback := url.URL{Scheme: "http", Host: "127.0.0.1", Path: "/oauth/callback"}
		if u.Port() != "" {
			callback.Host += ":" + u.Port()
		}
		return oauth.NewLocalhostConfig(callback.String(), scopes), nil
	}

	if opts.PrivateKey == "" || opts.KeyID == "" {
		return oauth.ClientConfig{}, errors.Newf("signing in at base URL %q needs a private key in OAUTH_PRIVATE_KEY and "+
			"a name for it in OAUTH_KEY_ID, generate a key with: goat key generate -t P-256", opts.BaseURL)
	}
	if u.Scheme != "https" || u.Port() != "" || strings.TrimSuffix(u.Path, "/") != "" || u.RawQuery != "" || u.User != nil {
		return oauth.ClientConfig{}, errors.Newf("base URL %q must be https, and have only a host name, for signing in to work", opts.BaseURL)
	}

	key, err := atcrypto.ParsePrivateMultibase(opts.PrivateKey)
	if err != nil {
		return oauth.ClientConfig{}, errors.Wrap(err, "error parsing the private key in OAUTH_PRIVATE_KEY")
	}

	// Authorization servers show just the host name to users when the metadata has this path.
	origin := "https://" + u.Host
	config := oauth.NewPublicConfig(origin+"/oauth-client-metadata.json", origin+"/oauth/callback", scopes)
	if err := config.SetClientSecret(key, opts.KeyID); err != nil {
		return oauth.ClientConfig{}, errors.Wrap(err, "error using the private key in OAUTH_PRIVATE_KEY")
	}
	return config, nil
}

// Confidential is false for a localhost development client.
func (c *Client) Confidential() bool {
	return c.app.Config.IsConfidential()
}

// MaxSessionAge is how long a session lasts without a token refresh, from the OAuth specification for AT Protocol.
// Authorization servers can end sessions sooner.
func (c *Client) MaxSessionAge() time.Duration {
	if c.Confidential() {
		return 180 * 24 * time.Hour
	}
	return 14 * 24 * time.Hour
}

// ClientMetadata is the JSON document to serve at /oauth-client-metadata.json for a confidential client.
func (c *Client) ClientMetadata() any {
	m := c.app.Config.ClientMetadata()
	m.ClientName = &c.name
	m.ClientURI = &c.baseURL
	m.JWKSURI = new(c.baseURL + "/oauth/jwks.json")
	return m
}

// JWKS is the JSON document to serve at /oauth/jwks.json for a confidential client. It has only the public key.
func (c *Client) JWKS() any {
	return c.app.Config.PublicJWKS()
}

// StartLogin for the given handle, DID, or server, which is a host name or an https:// URL. It returns the URL of the
// authorization server to send the user to, and the request to remember until the user comes back. The browser ID and
// redirect of the request aren't set.
//
// The error is [model.ErrorAccountNotFound] if there is no such account or server, and
// [model.ErrorAuthServerUnavailable] if that can't be found out, or the authorization server doesn't take the request.
func (c *Client) StartLogin(ctx context.Context, identifier string) (redirectURL string, r model.OAuthRequest, err error) {
	ctx, span := c.tracer.Start(ctx, "oauth.start_login", trace.WithSpanKind(trace.SpanKindClient))
	defer func() { endSpan(span, err) }()

	// The SDK's own errors have the identifier in them, which can be anything a user types by mistake, so nothing
	// malformed gets that far.
	isServer := strings.HasPrefix(identifier, "https://")
	if isServer {
		u, err := url.Parse(identifier)
		if err != nil || u.Hostname() == "" || u.Port() != "" || u.User != nil || strings.Trim(u.Path, "/") != "" {
			return "", r, errors.Wrap(model.ErrorAccountNotFound, "not a server URL")
		}
		identifier = "https://" + strings.ToLower(u.Hostname())
	} else if _, err := syntax.ParseAtIdentifier(identifier); err != nil {
		return "", r, errors.Wrap(model.ErrorAccountNotFound, "not a handle, DID, or server")
	}

	redirectURL, r, err = c.startLogin(ctx, identifier)
	if !isServer && isUnresolvedHandle(err) {
		// The host name of a server looks just like a handle.
		if redirectURL, r, serverErr := c.startLogin(ctx, "https://"+identifier); serverErr == nil {
			span.SetAttributes(attribute.String("oauth.auth_server", r.AuthServerURL))
			return redirectURL, r, nil
		}
	}
	if err != nil {
		if isNotFound(err) {
			return "", r, errors.Wrap(model.ErrorAccountNotFound, "%v", err)
		}
		return "", r, errors.Wrap(model.ErrorAuthServerUnavailable, "%v", err)
	}

	span.SetAttributes(attribute.String("oauth.auth_server", r.AuthServerURL))
	return redirectURL, r, nil
}

func (c *Client) startLogin(ctx context.Context, identifier string) (string, model.OAuthRequest, error) {
	app, store := c.withFlowStore(flowStore{})
	redirectURL, err := app.StartAuthFlow(ctx, identifier)
	if err != nil {
		return "", model.OAuthRequest{}, err
	}
	return redirectURL, toRequest(store.request), nil
}

// isUnresolvedHandle for errors that say that a name isn't a handle.
func isUnresolvedHandle(err error) bool {
	return errors.Is(err, identity.ErrHandleNotFound) ||
		errors.Is(err, identity.ErrHandleResolutionFailed) ||
		errors.Is(err, identity.ErrHandleReservedTLD)
}

// isNotFound for errors that say that an identifier has no valid account, and not that looking it up failed.
func isNotFound(err error) bool {
	return errors.Is(err, identity.ErrHandleNotFound) ||
		errors.Is(err, identity.ErrHandleReservedTLD) ||
		errors.Is(err, identity.ErrHandleMismatch) ||
		errors.Is(err, identity.ErrHandleNotDeclared) ||
		errors.Is(err, identity.ErrInvalidHandle) ||
		errors.Is(err, identity.ErrDIDNotFound)
}

// CompleteLogin with the callback from the authorization server, and the request that was made for it. It returns a new
// session, which is not in the store yet, and the user's handle, which is nil if the user has no handle that verifies
// in both directions.
//
// The error is one of:
//
//   - [model.ErrorIssuerMismatch] if the callback isn't from the authorization server that the user was sent to.
//   - [model.ErrorLoginDenied] if the user declined.
//   - [model.ErrorTokenExchange] if the authorization server had another error, or didn't give tokens for the account
//     that the request is for.
//   - [model.ErrorScopeNotGranted] if the user didn't grant what the app can't do without.
func (c *Client) CompleteLogin(ctx context.Context, callback model.OAuthCallback, r model.OAuthRequest) (s model.OAuthSession, handle *string, err error) {
	ctx, span := c.tracer.Start(ctx, "oauth.complete_login", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("oauth.auth_server", r.AuthServerURL)))
	defer func() { endSpan(span, err) }()

	// The issuer is optional in an error response, and must be right if it's there.
	if callback.Issuer != r.AuthServerURL && (callback.Error == "" || callback.Issuer != "") {
		return s, nil, model.ErrorIssuerMismatch
	}
	switch {
	case callback.Error == "access_denied":
		return s, nil, model.ErrorLoginDenied
	case callback.Error != "":
		return s, nil, errors.Wrap(model.ErrorTokenExchange, "authorization server answered with error %q", callback.Error)
	}

	// The SDK checks that the tokens are for the account the sign-in was started for, or, if it was started with a
	// server, that the server is the authorization server of the account that the tokens are for.
	app, store := c.withFlowStore(flowStore{request: fromRequest(r)})
	if _, err := app.ProcessCallback(ctx, url.Values{"state": {r.State}, "iss": {callback.Issuer}, "code": {callback.Code}}); err != nil {
		return s, nil, errors.Wrap(model.ErrorTokenExchange, "%v", err)
	}

	s = toSession(store.session)
	// The SDK uses the state as the session ID. The state is secret and the session ID isn't, so they can't be the same.
	s.ID = model.OAuthSessionID(rand.Text())
	span.SetAttributes(attribute.String("user.did", string(s.UserID)), attribute.String("oauth.scopes", s.Scopes))

	if err := checkScopes(s.Scopes); err != nil {
		c.Revoke(ctx, s)
		return model.OAuthSession{}, nil, err
	}

	ident, err := app.Dir.LookupDID(ctx, syntax.DID(s.UserID))
	if err != nil {
		// The SDK has just looked up the same DID, so this is very unlikely, and no reason to turn the user away.
		span.RecordError(errors.Wrap(err, "error looking up handle"))
		return s, nil, nil
	}
	if !ident.Handle.IsInvalidHandle() {
		handle = new(ident.Handle.Normalize().String())
	}
	return s, handle, nil
}

// Revoke the tokens of a session that isn't in the store. Use [Client.EndSession] for one that is.
//
// This is best effort. A failure is recorded on a span, and the session then ends when its tokens expire.
func (c *Client) Revoke(ctx context.Context, s model.OAuthSession) {
	session, err := c.resume(ctx, s)
	if err != nil {
		trace.SpanFromContext(ctx).RecordError(err)
		return
	}
	c.revoke(ctx, session)
}

// revoke the session's tokens, even if the context is cancelled, so that a user who closes the browser is signed out.
func (c *Client) revoke(ctx context.Context, session *oauth.ClientSession) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	ctx, span := c.tracer.Start(ctx, "oauth.revoke", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("oauth.auth_server", session.Data.AuthServerURL)))

	if session.Data.AuthServerRevocationEndpoint == "" {
		span.SetAttributes(attribute.Bool("oauth.revocation_supported", false))
		span.End()
		return
	}
	endSpan(span, session.RevokeSession(ctx))
}

// EndSession by revoking its tokens at the authorization server and deleting it from the store. It's not an error if
// there is no such session.
//
// Revoking is best effort, as in [Client.Revoke]. The error is for when the session couldn't be deleted.
func (c *Client) EndSession(ctx context.Context, userID model.UserID, id model.OAuthSessionID) error {
	session, err := c.Session(ctx, userID, id)
	if err != nil {
		if errors.Is(err, model.ErrorOAuthSessionNotFound) {
			return nil
		}
		trace.SpanFromContext(ctx).RecordError(err)
	} else {
		c.revoke(ctx, session.session)
	}
	return c.forget(ctx, sessionKey{userID: userID, id: id})
}

// Session of the given user from the store. Use it for one request or job, and don't keep it for longer.
//
// The error is [model.ErrorOAuthSessionNotFound] if there is no such session, or if it can't be used anymore, and then
// it's gone from the store as well.
func (c *Client) Session(ctx context.Context, userID model.UserID, id model.OAuthSessionID) (s *Session, err error) {
	ctx, span := c.tracer.Start(ctx, "oauth.resume_session", trace.WithAttributes(
		attribute.String("user.did", string(userID)), attribute.String("oauth.session_id", string(id))))
	defer func() { endSpan(span, err) }()

	key := sessionKey{userID: userID, id: id}

	// Holding the lock while reading from the store makes sure that nobody else resumes or forgets the same session at
	// the same time.
	c.mu.Lock()
	defer c.mu.Unlock()

	if session := c.sessions[key].Value(); session != nil {
		span.SetAttributes(attribute.Bool("oauth.session_in_use", true))
		return &Session{client: c, key: key, session: session}, nil
	}

	stored, err := c.store.GetOAuthSession(ctx, userID, id)
	if err != nil {
		return nil, errors.Wrap(err, "error getting OAuth session")
	}

	session, err := c.resume(ctx, stored)
	if err != nil {
		// What's stored will never work, so there is no use in keeping it.
		if err := c.store.DeleteOAuthSession(ctx, userID, id); err != nil {
			return nil, errors.Wrap(err, "error deleting unusable OAuth session")
		}
		return nil, errors.Wrap(model.ErrorOAuthSessionNotFound, "%v", err)
	}

	c.sessions[key] = weak.Make(session)
	runtime.AddCleanup(session, c.dropUnused, key)
	return &Session{client: c, key: key, session: session}, nil
}

// resume a session, which doesn't use the network or the store. Changes to its tokens and nonces go to the store.
func (c *Client) resume(ctx context.Context, s model.OAuthSession) (*oauth.ClientSession, error) {
	app, _ := c.withFlowStore(flowStore{session: fromSession(s)})
	session, err := app.ResumeSession(ctx, syntax.DID(s.UserID), string(s.ID))
	if err != nil {
		return nil, errors.Wrap(err, "error resuming OAuth session")
	}

	accessToken := s.AccessToken
	// The SDK holds the session's lock when it calls this, so the calls never overlap.
	session.PersistSessionCallback = func(ctx context.Context, data *oauth.ClientSessionData) {
		span := trace.SpanFromContext(ctx)
		if data.AccessToken != accessToken {
			accessToken = data.AccessToken
			span.SetAttributes(attribute.Bool("oauth.session_refreshed", true))
		}

		// The old refresh token is spent, so the new one must be stored, even if the caller has gone away.
		err := c.store.UpdateOAuthSession(context.WithoutCancel(ctx), toSession(data))
		if err != nil && !errors.Is(err, model.ErrorOAuthSessionNotFound) {
			span.RecordError(errors.Wrap(err, "error storing refreshed OAuth session"))
		}
	}
	return session, nil
}

// forget a session, both in the store and in memory, even if the context is cancelled.
func (c *Client) forget(ctx context.Context, key sessionKey) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.store.DeleteOAuthSession(context.WithoutCancel(ctx), key.userID, key.id); err != nil {
		return errors.Wrap(err, "error deleting OAuth session")
	}
	delete(c.sessions, key)
	return nil
}

// dropUnused session from memory, unless it has been resumed again since.
func (c *Client) dropUnused(key sessionKey) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if session, ok := c.sessions[key]; ok && session.Value() == nil {
		delete(c.sessions, key)
	}
}

// endSpan after recording the error on it, if there is one. What a user decides or mistypes isn't an error.
func endSpan(span trace.Span, err error) {
	if err != nil && !errors.Is(err, model.ErrorLoginDenied) && !errors.Is(err, model.ErrorAccountNotFound) {
		span.RecordError(err)
		span.SetStatus(codes.Error, fmt.Sprint(err))
	}
	span.End()
}
