package atproto

import (
	"context"
	"strings"

	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"maragu.dev/errors"

	"app/model"
)

// flowStore is an [oauth.ClientAuthStore] for one step of one flow. It gives the SDK the request or session that the
// step starts from, and keeps the one that the step results in.
//
// The SDK's own steps don't fit with writing directly to a database. It ignores errors from saving a request, doesn't
// know about browsers and redirects, and saves a session before anyone can check whether the user may sign in.
type flowStore struct {
	request *oauth.AuthRequestData
	session *oauth.ClientSessionData
}

var _ oauth.ClientAuthStore = (*flowStore)(nil)

// withFlowStore is the SDK's client with the given store, which is also returned.
func (c *Client) withFlowStore(store flowStore) (*oauth.ClientApp, *flowStore) {
	app := *c.app
	app.Store = &store
	return &app, &store
}

func (s *flowStore) GetAuthRequestInfo(_ context.Context, state string) (*oauth.AuthRequestData, error) {
	if s.request == nil || s.request.State != state {
		return nil, errors.New("no such request in flow")
	}
	return s.request, nil
}

func (s *flowStore) SaveAuthRequestInfo(_ context.Context, r oauth.AuthRequestData) error {
	s.request = &r
	return nil
}

func (s *flowStore) DeleteAuthRequestInfo(context.Context, string) error {
	s.request = nil
	return nil
}

func (s *flowStore) GetSession(_ context.Context, did syntax.DID, id string) (*oauth.ClientSessionData, error) {
	if s.session == nil || s.session.AccountDID != did || s.session.SessionID != id {
		return nil, errors.New("no such session in flow")
	}
	return s.session, nil
}

func (s *flowStore) SaveSession(_ context.Context, session oauth.ClientSessionData) error {
	s.session = &session
	return nil
}

func (s *flowStore) DeleteSession(context.Context, syntax.DID, string) error {
	s.session = nil
	return nil
}

func toRequest(r *oauth.AuthRequestData) model.OAuthRequest {
	return model.OAuthRequest{
		State:               r.State,
		AccountDID:          (*model.UserID)(r.AccountDID),
		AuthServerURL:       r.AuthServerURL,
		TokenEndpoint:       r.AuthServerTokenEndpoint,
		RevocationEndpoint:  r.AuthServerRevocationEndpoint,
		RequestURI:          r.RequestURI,
		Scopes:              strings.Join(r.Scopes, " "),
		PKCEVerifier:        r.PKCEVerifier,
		AuthServerDPoPNonce: r.DPoPAuthServerNonce,
		DPoPPrivateKey:      r.DPoPPrivateKeyMultibase,
	}
}

func fromRequest(r model.OAuthRequest) *oauth.AuthRequestData {
	return &oauth.AuthRequestData{
		State:                        r.State,
		AccountDID:                   (*syntax.DID)(r.AccountDID),
		AuthServerURL:                r.AuthServerURL,
		AuthServerTokenEndpoint:      r.TokenEndpoint,
		AuthServerRevocationEndpoint: r.RevocationEndpoint,
		RequestURI:                   r.RequestURI,
		Scopes:                       strings.Fields(r.Scopes),
		PKCEVerifier:                 r.PKCEVerifier,
		DPoPAuthServerNonce:          r.AuthServerDPoPNonce,
		DPoPPrivateKeyMultibase:      r.DPoPPrivateKey,
	}
}

func toSession(s *oauth.ClientSessionData) model.OAuthSession {
	return model.OAuthSession{
		UserID:              model.UserID(s.AccountDID),
		ID:                  model.OAuthSessionID(s.SessionID),
		PDSURL:              s.HostURL,
		AuthServerURL:       s.AuthServerURL,
		TokenEndpoint:       s.AuthServerTokenEndpoint,
		RevocationEndpoint:  s.AuthServerRevocationEndpoint,
		Scopes:              strings.Join(s.Scopes, " "),
		AccessToken:         s.AccessToken,
		RefreshToken:        s.RefreshToken,
		AuthServerDPoPNonce: s.DPoPAuthServerNonce,
		PDSDPoPNonce:        s.DPoPHostNonce,
		DPoPPrivateKey:      s.DPoPPrivateKeyMultibase,
	}
}

func fromSession(s model.OAuthSession) *oauth.ClientSessionData {
	return &oauth.ClientSessionData{
		AccountDID:                   syntax.DID(s.UserID),
		SessionID:                    string(s.ID),
		HostURL:                      s.PDSURL,
		AuthServerURL:                s.AuthServerURL,
		AuthServerTokenEndpoint:      s.TokenEndpoint,
		AuthServerRevocationEndpoint: s.RevocationEndpoint,
		Scopes:                       strings.Fields(s.Scopes),
		AccessToken:                  s.AccessToken,
		RefreshToken:                 s.RefreshToken,
		DPoPAuthServerNonce:          s.AuthServerDPoPNonce,
		DPoPHostNonce:                s.PDSDPoPNonce,
		DPoPPrivateKeyMultibase:      s.DPoPPrivateKey,
	}
}
