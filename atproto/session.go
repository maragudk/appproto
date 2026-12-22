package atproto

import (
	"context"
	"net/http"
	"strings"

	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"maragu.dev/errors"

	"app/model"
)

// Session of a user in one browser, for calling the user's PDS as that user. It is safe for concurrent use.
//
// Tokens are refreshed when needed. If the authorization server has ended the session, the session is deleted from the
// store, and the error is [model.ErrorOAuthSessionNotFound].
//
// Calls ignore the cancellation of their context, and end by the timeout of the HTTP client instead. A call can refresh
// the tokens, and giving up halfway through would lose the new ones after the old ones are spent.
type Session struct {
	client  *Client
	key     sessionKey
	session *oauth.ClientSession
}

// Get from the endpoint with the given name on the user's PDS, such as "com.atproto.server.getSession", and decode the
// response into out, which must be a pointer.
func (s *Session) Get(ctx context.Context, endpoint string, params map[string]any, out any) error {
	return s.call(ctx, endpoint, func(ctx context.Context, api *atclient.APIClient) error {
		return api.Get(ctx, syntax.NSID(endpoint), params, out)
	})
}

// Refresh the tokens now, instead of when a call needs it.
func (s *Session) Refresh(ctx context.Context) error {
	return s.call(ctx, "oauth.refresh_session", func(ctx context.Context, _ *atclient.APIClient) error {
		_, err := s.session.RefreshTokens(ctx)
		return err
	})
}

// call the user's PDS or authorization server in a span with the given name.
func (s *Session) call(ctx context.Context, name string, cb func(ctx context.Context, api *atclient.APIClient) error) (err error) {
	ctx, span := s.client.tracer.Start(context.WithoutCancel(ctx), name, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("atproto.pds", s.session.Data.HostURL),
			attribute.String("oauth.auth_server", s.session.Data.AuthServerURL),
			attribute.String("oauth.session_id", string(s.key.id)),
			attribute.String("user.did", string(s.key.userID)),
		))
	defer func() { endSpan(span, err) }()

	for {
		before, _ := s.session.GetHostAccessData()
		err = cb(ctx, s.session.APIClient())
		after, _ := s.session.GetHostAccessData()

		// The SDK reads the access token twice for a call, to send it and to sign a proof for it. If another call
		// refreshes it in between, the PDS turns the call away without processing it, so it's safe to call again.
		if !isTokenProofMismatch(err) || before == after {
			break
		}
		span.AddEvent("retrying after concurrent token refresh")
	}
	if !isSessionEnded(err) {
		return err
	}

	span.SetAttributes(attribute.Bool("oauth.session_ended", true))
	if err := s.client.forget(ctx, s.key); err != nil {
		return err
	}
	return errors.Wrap(model.ErrorOAuthSessionNotFound, "%v", err)
}

// isTokenProofMismatch for the error from a PDS when a call's proof isn't for the access token that was sent with it.
func isTokenProofMismatch(err error) bool {
	var apiErr *atclient.APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized && apiErr.Name == "invalid_dpop_proof"
}

// isSessionEnded for the error from a token refresh when the authorization server says that the refresh token is no
// good: it's expired, revoked, or spent, or the app's key has been replaced. Any other error can be temporary.
//
// The SDK has no error value for this. It ends its error message with the OAuth error code.
func isSessionEnded(err error) bool {
	return err != nil && strings.Contains(err.Error(), "token refresh failed") && strings.HasSuffix(err.Error(), ": invalid_grant")
}
