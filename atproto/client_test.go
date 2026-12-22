package atproto_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bluesky-social/indigo/atproto/atcrypto"
	"github.com/chromedp/chromedp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"maragu.dev/glue/oteltest"
	"maragu.dev/is"

	"app/atproto"
	"app/atprototest"
	"app/model"
	"app/sqlite"
	"app/sqlitetest"
)

func TestNewClient(t *testing.T) {
	key := newPrivateKey(t)

	t.Run("is a localhost client on localhost and 127.0.0.1, without a key", func(t *testing.T) {
		for _, baseURL := range []string{"http://localhost:8080", "http://127.0.0.1:8080", "http://127.0.0.1"} {
			c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: baseURL})
			is.NotError(t, err, baseURL)
			is.True(t, !c.Confidential(), baseURL)
		}
	})

	t.Run("is a confidential client on any other base URL", func(t *testing.T) {
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "https://example.com", PrivateKey: key.Multibase(), KeyID: "key-1"})
		is.NotError(t, err)
		is.True(t, c.Confidential())
	})

	t.Run("says how to make a key if there is none for a confidential client", func(t *testing.T) {
		for _, opts := range []atproto.NewClientOptions{
			{BaseURL: "https://example.com"},
			{BaseURL: "https://example.com", KeyID: "key-1"},
			{BaseURL: "https://example.com", PrivateKey: key.Multibase()},
		} {
			_, err := atproto.NewClient(opts)
			is.True(t, err != nil, "must fail")
			for _, expected := range []string{"OAUTH_PRIVATE_KEY", "OAUTH_KEY_ID", "goat key generate -t P-256"} {
				is.True(t, strings.Contains(err.Error(), expected), err.Error())
			}
			is.True(t, !strings.Contains(err.Error(), key.Multibase()), "the key is in the error")
		}
	})

	t.Run("rejects a base URL that authorization servers would reject", func(t *testing.T) {
		for _, baseURL := range []string{"", "example.com", "http://example.com", "https://example.com:8080", "https://example.com/app",
			"https://example.com?", "https://example.com?a=b", "https://example.com#", "https://example.com#a",
			"https://localhost.example.com:80", "http://127.0.0.1.example.com"} {
			_, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: baseURL, PrivateKey: key.Multibase(), KeyID: "key-1"})
			is.True(t, err != nil, baseURL)
		}
	})

	t.Run("rejects a key that can't be used, without repeating it", func(t *testing.T) {
		k256, err := atcrypto.GeneratePrivateKeyK256()
		is.NotError(t, err)

		for _, key := range []string{"notakey", k256.Multibase()} {
			_, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "https://example.com", PrivateKey: key, KeyID: "key-1"})
			is.True(t, err != nil, "must fail")
			is.True(t, strings.Contains(err.Error(), "OAUTH_PRIVATE_KEY"), err.Error())
			is.True(t, !strings.Contains(err.Error(), key), "the key is in the error")
		}
	})
}

func TestClient_ClientMetadata(t *testing.T) {
	t.Run("has what authorization servers need from a confidential client", func(t *testing.T) {
		// A trailing slash on the base URL makes no difference.
		c, err := atproto.NewClient(atproto.NewClientOptions{
			AppName: "Glitter", BaseURL: "https://example.com/", PrivateKey: newPrivateKey(t).Multibase(), KeyID: "key-1"})
		is.NotError(t, err)

		m := toMap(t, c.ClientMetadata())
		for key, expected := range map[string]any{
			"client_id":                       "https://example.com/oauth-client-metadata.json",
			"client_name":                     "Glitter",
			"client_uri":                      "https://example.com",
			"jwks_uri":                        "https://example.com/oauth/jwks.json",
			"scope":                           "atproto",
			"application_type":                "web",
			"token_endpoint_auth_method":      "private_key_jwt",
			"token_endpoint_auth_signing_alg": "ES256",
			"dpop_bound_access_tokens":        true,
		} {
			is.Equal(t, expected, m[key], key)
		}
		redirects, ok := m["redirect_uris"].([]any)
		is.True(t, ok, "no redirect_uris")
		is.EqualSlice(t, []any{"https://example.com/oauth/callback"}, redirects)
	})
}

func TestClient_JWKS(t *testing.T) {
	t.Run("has the public key, and nothing private", func(t *testing.T) {
		key := newPrivateKey(t)
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "https://example.com", PrivateKey: key.Multibase(), KeyID: "key-1"})
		is.NotError(t, err)
		public, err := key.PublicKey()
		is.NotError(t, err)
		jwk, err := public.JWK()
		is.NotError(t, err)

		keys, ok := toMap(t, c.JWKS())["keys"].([]any)
		is.True(t, ok, "no keys")
		is.Equal(t, 1, len(keys))
		actual := keys[0].(map[string]any)
		is.Equal(t, any("key-1"), actual["kid"])
		is.Equal(t, any(jwk.X), actual["x"])
		is.Equal(t, any(jwk.Y), actual["y"])
		_, ok = actual["d"]
		is.True(t, !ok, "the private key is there")
	})
}

func TestClient_StartLogin(t *testing.T) {
	t.Run("starts from a handle, a DID, a server's host name, and a server URL", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		c := newClient(t, n, sqlitetest.NewDatabase(t), "http://127.0.0.1:8080")

		tests := []struct {
			name, identifier string
			isAccount        bool
		}{
			{name: "handle", identifier: account.Handle.String(), isAccount: true},
			{name: "DID", identifier: account.DID.String(), isAccount: true},
			// The PDS's own name has a TLD that is not allowed for a handle, and .test names all lead to the same PDS.
			{name: "host name", identifier: "PDS.localhost"},
			{name: "server URL", identifier: "https://pds.localhost/"},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				redirectURL, r, err := c.StartLogin(t.Context(), test.identifier)
				is.NotError(t, err)
				is.True(t, strings.HasPrefix(redirectURL, n.PDSURL+"/oauth/authorize?"), redirectURL)
				is.True(t, r.State != "", "no state")
				is.True(t, !strings.Contains(redirectURL, r.State), "the state is in the URL")
				is.Equal(t, n.PDSURL, r.AuthServerURL)
				is.Equal(t, "atproto", r.Scopes)
				if test.isAccount {
					is.NotNil(t, r.AccountDID)
					is.Equal(t, model.UserID(account.DID), *r.AccountDID)
				} else {
					is.Nil(t, r.AccountDID)
				}
			})
		}
	})

	t.Run("returns ErrorAccountNotFound for a handle that nobody has", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		c := newClient(t, n, sqlitetest.NewDatabase(t), "http://127.0.0.1:8080")

		_, _, err := c.StartLogin(t.Context(), "nobody-has-this.test")
		is.Error(t, model.ErrorAccountNotFound, err)
	})

	t.Run("returns ErrorAuthServerUnavailable for a server that can't be reached", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		c := newClient(t, n, sqlitetest.NewDatabase(t), "http://127.0.0.1:8080")
		n.Client.Transport = unreachable

		_, _, err := c.StartLogin(t.Context(), "https://pds.localhost")
		is.Error(t, model.ErrorAuthServerUnavailable, err)
	})

	t.Run("returns ErrorAccountNotFound for what can't be an account or server, and keeps it out of telemetry", func(t *testing.T) {
		sr := oteltest.NewSpanRecorder(t)
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "http://127.0.0.1:8080"})
		is.NotError(t, err)

		for _, identifier := range []string{"", "correct horse battery staple", "hunter2", "http://hunter2.example.com",
			"https://", "https://user:hunter2@example.com", "https://example.com/hunter2", "https://example.com:8080",
			"https://example.com?hunter2", "https://example.com#hunter2"} {
			_, _, err := c.StartLogin(t.Context(), identifier)
			is.Error(t, model.ErrorAccountNotFound, err)
			is.True(t, !strings.Contains(err.Error(), "hunter2") && !strings.Contains(err.Error(), "horse"), err.Error())
		}
		is.True(t, len(sr.Ended()) > 0, "no spans")
		for _, span := range sr.Ended() {
			is.True(t, !strings.Contains(spanText(span), "hunter2"), "the identifier is in a span")
		}
	})
}

func TestClient_CompleteLogin(t *testing.T) {
	const server = "https://auth.example.com"
	request := model.OAuthRequest{State: "state-1", AuthServerURL: server}

	tests := []struct {
		name     string
		callback model.OAuthCallback
		expected error
	}{
		{name: "another issuer", callback: model.OAuthCallback{Issuer: "https://evil.example", Code: "code-1"}, expected: model.ErrorIssuerMismatch},
		{name: "no issuer", callback: model.OAuthCallback{Code: "code-1"}, expected: model.ErrorIssuerMismatch},
		{name: "a denial from another issuer", callback: model.OAuthCallback{Issuer: "https://evil.example", Error: "access_denied"}, expected: model.ErrorIssuerMismatch},
		{name: "a denial", callback: model.OAuthCallback{Issuer: server, Error: "access_denied"}, expected: model.ErrorLoginDenied},
		{name: "a denial without an issuer", callback: model.OAuthCallback{Error: "access_denied"}, expected: model.ErrorLoginDenied},
		{name: "any other error", callback: model.OAuthCallback{Issuer: server, Error: "server_error"}, expected: model.ErrorTokenExchange},
		{name: "an error with the state in it", callback: model.OAuthCallback{Issuer: server, Error: "no state-1"}, expected: model.ErrorTokenExchange},
		{name: "no code", callback: model.OAuthCallback{Issuer: server}, expected: model.ErrorTokenExchange},
	}
	for _, test := range tests {
		t.Run("refuses "+test.name, func(t *testing.T) {
			c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "http://127.0.0.1:8080"})
			is.NotError(t, err)

			test.callback.State = request.State
			_, _, err = c.CompleteLogin(t.Context(), test.callback, request)
			is.Error(t, test.expected, err)
			is.True(t, !strings.Contains(err.Error(), request.State), err.Error())
		})
	}

	t.Run("refuses a callback for another request", func(t *testing.T) {
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "http://127.0.0.1:8080"})
		is.NotError(t, err)

		_, _, err = c.CompleteLogin(t.Context(), model.OAuthCallback{State: "state-2", Issuer: server, Code: "code-1"}, request)
		is.Error(t, model.ErrorTokenExchange, err)
		is.True(t, strings.Contains(err.Error(), "no such request"), err.Error())
	})

	t.Run("keeps secrets out of the error when the authorization server repeats them", func(t *testing.T) {
		sr := oteltest.NewSpanRecorder(t)
		c, err := atproto.NewClient(atproto.NewClientOptions{
			BaseURL: "http://127.0.0.1:8080",
			Network: &atproto.Network{HTTPClient: &http.Client{Transport: roundTripper(func(*http.Request) (*http.Response, error) {
				res := httptest.NewRecorder()
				res.WriteHeader(http.StatusBadRequest)
				_, err := res.WriteString(`{"error":"no code-1 for state-1 and verifier-1"}`)
				return res.Result(), err
			})}},
		})
		is.NotError(t, err)
		request := request
		request.PKCEVerifier = "verifier-1"
		request.DPoPPrivateKey = newPrivateKey(t).Multibase()

		_, _, err = c.CompleteLogin(t.Context(), model.OAuthCallback{State: request.State, Issuer: server, Code: "code-1"}, request)
		is.Error(t, model.ErrorTokenExchange, err)
		is.True(t, strings.Contains(err.Error(), "no REDACTED for REDACTED and REDACTED"), err.Error())
		is.True(t, len(sr.Ended()) > 0, "no spans")
		for _, span := range sr.Ended() {
			for _, secret := range []string{"code-1", "state-1", "verifier-1"} {
				is.True(t, !strings.Contains(spanText(span), secret), spanText(span))
			}
		}
	})

	t.Run("refuses a code that the authorization server didn't give", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		c := newClient(t, n, sqlitetest.NewDatabase(t), "http://127.0.0.1:8080")
		_, r, err := c.StartLogin(t.Context(), account.Handle.String())
		is.NotError(t, err)

		_, _, err = c.CompleteLogin(t.Context(), model.OAuthCallback{State: r.State, Issuer: r.AuthServerURL, Code: "cod-hunter2"}, r)
		is.Error(t, model.ErrorTokenExchange, err)
		is.True(t, !strings.Contains(err.Error(), "hunter2"), err.Error())
	})

	t.Run("returns a session and the handle, for a flow that started with a handle or a server", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)

		for _, identifier := range []string{account.Handle.String(), n.PDSURL} {
			sr := oteltest.NewSpanRecorder(t)
			_, s, handle, secrets := login(t, n, sqlitetest.NewDatabase(t), account, identifier)

			is.Equal(t, model.UserID(account.DID), s.UserID)
			is.NotNil(t, handle)
			is.Equal(t, account.Handle.String(), *handle)
			is.Equal(t, "atproto", s.Scopes)
			is.Equal(t, n.PDSURL, s.PDSURL)

			for _, secret := range append(secrets, s.AccessToken, s.RefreshToken, s.DPoPPrivateKey) {
				is.True(t, secret != "", "expected a secret")
				is.True(t, string(s.ID) != secret, "the session ID is a secret")
				for _, span := range sr.Ended() {
					is.True(t, !strings.Contains(spanText(span), secret), "a secret is in span "+span.Name())
				}
			}
		}
	})
}

func TestClient_Session(t *testing.T) {
	t.Run("returns ErrorOAuthSessionNotFound for a session that isn't in the store", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "http://127.0.0.1:8080", Store: db})
		is.NotError(t, err)

		_, err = c.Session(t.Context(), "did:plc:nobodyhomenobodyhomenobo", "session-1")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
	})

	t.Run("deletes a session that can't be used", func(t *testing.T) {
		db := sqlitetest.NewDatabase(t)
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "http://127.0.0.1:8080", Store: db})
		is.NotError(t, err)
		user, err := db.SaveUser(t.Context(), "did:plc:nobodyhomenobodyhomenobo", nil)
		is.NotError(t, err)
		is.NotError(t, db.CreateOAuthSession(t.Context(), model.OAuthSession{UserID: user.ID, ID: "session-1", DPoPPrivateKey: "broken"}))

		_, err = c.Session(t.Context(), user.ID, "session-1")
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
		exists, err := db.OAuthSessionExists(t.Context(), user.ID, "session-1")
		is.NotError(t, err)
		is.True(t, !exists, "still in the store")
	})
}

func TestClient_EndSession(t *testing.T) {
	t.Run("revokes the session at the authorization server, and deletes it", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		db := sqlitetest.NewDatabase(t)
		c, s := loginAndSave(t, n, db)

		is.NotError(t, c.EndSession(t.Context(), s.UserID, s.ID))
		_, err := db.GetOAuthSession(t.Context(), s.UserID, s.ID)
		is.Error(t, model.ErrorOAuthSessionNotFound, err)

		// Put the old tokens back, to see that they are of no use.
		is.NotError(t, db.CreateOAuthSession(t.Context(), s))
		session, err := c.Session(t.Context(), s.UserID, s.ID)
		is.NotError(t, err)
		is.Error(t, model.ErrorOAuthSessionNotFound, session.Refresh(t.Context()))
	})

	t.Run("deletes the session even if the authorization server can't be reached", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		db := sqlitetest.NewDatabase(t)
		c, s := loginAndSave(t, n, db)
		n.Client.Transport = unreachable

		is.NotError(t, c.EndSession(t.Context(), s.UserID, s.ID))
		_, err := db.GetOAuthSession(t.Context(), s.UserID, s.ID)
		is.Error(t, model.ErrorOAuthSessionNotFound, err)
	})

	t.Run("accepts a session that doesn't exist", func(t *testing.T) {
		c, err := atproto.NewClient(atproto.NewClientOptions{BaseURL: "http://127.0.0.1:8080", Store: sqlitetest.NewDatabase(t)})
		is.NotError(t, err)

		is.NotError(t, c.EndSession(t.Context(), "did:plc:nobodyhomenobodyhomenobo", "session-1"))
	})
}

func newPrivateKey(t *testing.T) *atcrypto.PrivateKeyP256 {
	t.Helper()

	key, err := atcrypto.GeneratePrivateKeyP256()
	is.NotError(t, err)
	return key
}

func newClient(t *testing.T, n *atprototest.Network, db *sqlite.Database, baseURL string) *atproto.Client {
	t.Helper()

	c, err := atproto.NewClient(atproto.NewClientOptions{
		AppName: "test",
		BaseURL: baseURL,
		Network: &atproto.Network{Directory: n.NewDirectory(), HTTPClient: n.Client},
		Store:   db,
	})
	is.NotError(t, err)
	return c
}

// login with a browser. It also returns the secrets of the flow.
func login(t *testing.T, n *atprototest.Network, db *sqlite.Database, account atprototest.Account, identifier string) (*atproto.Client, model.OAuthSession, *string, []string) {
	t.Helper()

	callbacks := make(chan url.Values, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/callback", func(w http.ResponseWriter, r *http.Request) {
		callbacks <- r.URL.Query()
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<p id="done">Done</p>`))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	c := newClient(t, n, db, server.URL)
	redirectURL, r, err := c.StartLogin(t.Context(), identifier)
	is.NotError(t, err)

	b := n.NewBrowser(t)
	b.Do(t, "go to the authorization server", chromedp.Navigate(redirectURL))
	if r.AccountDID == nil {
		// Without a login hint, there is a welcome page first, and then the sign-in page asks for the handle too.
		b.Do(t, "enter handle", atprototest.ClickButton("Sign in"),
			atprototest.WaitLoaded(`input[name="identifier"]`), chromedp.SendKeys(`input[name="identifier"]`, account.Handle.String()))
	}
	b.Do(t, "authorize", account.Authorize(), chromedp.WaitVisible(`#done`))

	q := <-callbacks
	s, handle, err := c.CompleteLogin(t.Context(), model.OAuthCallback{State: q.Get("state"), Issuer: q.Get("iss"), Code: q.Get("code"), Error: q.Get("error")}, r)
	is.NotError(t, err)
	return c, s, handle, []string{r.State, r.PKCEVerifier, q.Get("code")}
}

func loginAndSave(t *testing.T, n *atprototest.Network, db *sqlite.Database) (*atproto.Client, model.OAuthSession) {
	t.Helper()

	account := n.CreateAccount(t)
	c, s, handle, _ := login(t, n, db, account, account.Handle.String())
	_, err := db.SaveUser(t.Context(), s.UserID, handle)
	is.NotError(t, err)
	is.NotError(t, db.CreateOAuthSession(t.Context(), s))
	return c, s
}

var errUnreachable = errors.New("unreachable")

// unreachable is a transport for when the network is down.
var unreachable = roundTripper(func(*http.Request) (*http.Response, error) {
	return nil, errUnreachable
})

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

// spanText is everything in a span that could hold a secret.
func spanText(span sdktrace.ReadOnlySpan) string {
	attributes := span.Attributes()
	for _, event := range span.Events() {
		attributes = append(attributes, event.Attributes...)
	}

	text := span.Name() + " " + span.Status().Description
	for _, a := range attributes {
		text += fmt.Sprintf(" %v=%v", a.Key, a.Value.String())
	}
	return text
}

func toMap(t *testing.T, v any) map[string]any {
	t.Helper()

	b, err := json.Marshal(v)
	is.NotError(t, err)
	var m map[string]any
	is.NotError(t, json.Unmarshal(b, &m))
	return m
}
