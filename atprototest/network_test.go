package atprototest_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	comatproto "github.com/bluesky-social/indigo/api/atproto"
	"github.com/bluesky-social/indigo/atproto/atclient"
	"github.com/bluesky-social/indigo/atproto/auth/oauth"
	"github.com/bluesky-social/indigo/atproto/identity"
	"github.com/bluesky-social/indigo/atproto/syntax"
	"maragu.dev/is"

	"app/atprototest"
)

func TestNetwork_CreateAccount(t *testing.T) {
	t.Run("should create an account whose handle and DID resolve to each other", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)

		dir := newDirectory(n)

		// Both lookups verify the handle in both directions.
		ident, err := dir.LookupHandle(t.Context(), account.Handle)
		is.NotError(t, err)
		is.Equal(t, account.DID, ident.DID)
		is.Equal(t, account.Handle, ident.Handle)
		is.Equal(t, n.PDSURL, ident.PDSEndpoint())

		ident, err = dir.LookupDID(t.Context(), account.DID)
		is.NotError(t, err)
		is.Equal(t, account.Handle, ident.Handle)
	})

	t.Run("should create a different account every time", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a, b := n.CreateAccount(t), n.CreateAccount(t)

		is.True(t, a.DID != b.DID)
		is.True(t, a.Handle != b.Handle)
	})
}

// TestNewNetwork_OAuth shows that the network can carry an OAuth flow up to the sign-in page.
func TestNewNetwork_OAuth(t *testing.T) {
	t.Run("should have a PDS that names an authorization server with a portless https issuer", func(t *testing.T) {
		n := atprototest.NewNetwork(t)

		var resource struct {
			AuthorizationServers []string `json:"authorization_servers"`
		}
		getJSON(t, n, n.PDSURL+"/.well-known/oauth-protected-resource", &resource)
		is.Equal(t, 1, len(resource.AuthorizationServers))
		server := resource.AuthorizationServers[0]

		var metadata struct {
			Issuer string `json:"issuer"`
		}
		getJSON(t, n, server+"/.well-known/oauth-authorization-server", &metadata)
		is.Equal(t, server, metadata.Issuer)

		issuer, err := url.Parse(metadata.Issuer)
		is.NotError(t, err)
		is.Equal(t, "https", issuer.Scheme)
		is.Equal(t, "", issuer.Port())
		is.Equal(t, "https://"+issuer.Hostname(), metadata.Issuer)
	})

	t.Run("should let a localhost client start an auth flow that leads to the sign-in page", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)

		config := oauth.NewLocalhostConfig("http://127.0.0.1:8080/oauth/callback", []string{"atproto"})
		app := oauth.NewClientApp(&config, oauth.NewMemStore())
		app.Client = n.Client
		app.Resolver.Client = n.Client
		app.Dir = newDirectory(n)

		redirectURL, err := app.StartAuthFlow(t.Context(), account.Handle.String())
		is.NotError(t, err)

		redirect, err := url.Parse(redirectURL)
		is.NotError(t, err)
		is.Equal(t, n.PDSURL+"/oauth/authorize", redirect.Scheme+"://"+redirect.Host+redirect.Path)
		is.Equal(t, config.ClientID, redirect.Query().Get("client_id"))
		is.True(t, strings.HasPrefix(redirect.Query().Get("request_uri"), "urn:ietf:params:oauth:request_uri:"))

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, redirectURL, nil)
		is.NotError(t, err)
		// The PDS only shows the page to a browser that navigates to it, and these are the headers that say so.
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		res, err := n.Client.Do(req)
		is.NotError(t, err)
		defer func() { _ = res.Body.Close() }()

		body, err := io.ReadAll(res.Body)
		is.NotError(t, err)
		is.Equal(t, http.StatusOK, res.StatusCode, string(body))
		is.True(t, strings.HasPrefix(res.Header.Get("Content-Type"), "text/html"))
		// The page is for this sign-in, because it has the account's handle to fill in.
		is.True(t, strings.Contains(string(body), account.Handle.String()), string(body))
	})
}

func TestNewNetwork_Spaces(t *testing.T) {
	t.Run("should have a PDS that can create a Space", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)

		client := atclient.NewAPIClient(n.PDSURL)
		client.Client = n.Client
		session, err := comatproto.ServerCreateSession(t.Context(), client, &comatproto.ServerCreateSession_Input{
			Identifier: account.Handle.String(),
			Password:   account.Password,
		})
		is.NotError(t, err)
		client.Headers.Set("Authorization", "Bearer "+session.AccessJwt)

		out, err := comatproto.SpaceCreateSpace(t.Context(), client, &comatproto.SpaceCreateSpace_Input{
			Policy:    &comatproto.SpaceCreateSpace_Input_Policy{PersonalspacePolicy: &comatproto.PersonalspacePolicy{}},
			SpaceType: "com.example.space.garden",
		})
		is.NotError(t, err)

		space, err := syntax.ParseSpaceURI(out.Space)
		is.NotError(t, err)
		is.True(t, strings.HasPrefix(space.String(), "at:space/"+account.DID.String()+"/com.example.space.garden/"))
	})
}

// newDirectory that resolves identities on the network. It looks up handles over HTTPS only, because no DNS server
// knows them.
func newDirectory(n *atprototest.Network) identity.Directory {
	dir := identity.NewBaseDirectory(
		identity.WithPLCURL(n.PLCURL),
		identity.WithHTTPClient(n.Client),
		identity.WithPLCClient(n.Client),
	)
	dir.SkipDNSDomainSuffixes = []string{".test"}
	return dir
}

func getJSON(t *testing.T, n *atprototest.Network, url string, v any) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	is.NotError(t, err)
	res, err := n.Client.Do(req)
	is.NotError(t, err)
	defer func() { _ = res.Body.Close() }()

	is.Equal(t, http.StatusOK, res.StatusCode)
	is.NotError(t, json.NewDecoder(res.Body).Decode(v))
}
