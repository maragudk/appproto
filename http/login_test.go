package http_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"
	"github.com/bluesky-social/indigo/atproto/atcrypto"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	gluehttp "maragu.dev/glue/http"
	"maragu.dev/glue/oteltest"
	"maragu.dev/glue/sqlitestore"
	"maragu.dev/is"

	"app/atproto"
	"app/atprototest"
	apphttp "app/http"
	"app/model"
	"app/service"
	"app/servicetest"
	"app/sqlite"
	"app/sqlitetest"
)

func TestLogin(t *testing.T) {
	t.Run("shows a form for a handle, that remembers a local destination", func(t *testing.T) {
		a := newApp(t, nil)

		res, body := a.get(t, "/login?redirect=/a/b%3Fc=d")
		is.Equal(t, http.StatusOK, res.StatusCode)
		is.True(t, strings.Contains(body, `name="handle"`), body)
		is.True(t, strings.Contains(body, `name="redirect" value="/a/b?c=d"`), body)

		_, body = a.get(t, "/login?redirect=//evil.example")
		is.True(t, !strings.Contains(body, "evil.example"), body)
	})

	t.Run("sends a signed-in user to the destination, if it's local", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)

		tests := []struct{ redirect, expected string }{
			{redirect: "/a/b?c=d", expected: "/a/b?c=d"},
			{redirect: "", expected: "/"},
			{redirect: "//evil.example", expected: "/"},
			{redirect: `/\evil.example`, expected: "/"},
			{redirect: "https://evil.example", expected: "/"},
			{redirect: "javascript:alert(1)", expected: "/"},
		}
		for _, test := range tests {
			t.Run(test.redirect, func(t *testing.T) {
				res, _ := a.get(t, "/login?redirect="+url.QueryEscape(test.redirect))
				is.Equal(t, http.StatusSeeOther, res.StatusCode)
				is.Equal(t, test.expected, res.Header.Get("Location"))

				res, _ = a.post(t, "/login", url.Values{"handle": {"me.example.com"}, "redirect": {test.redirect}})
				is.Equal(t, http.StatusSeeOther, res.StatusCode)
				is.Equal(t, test.expected, res.Header.Get("Location"))
			})
		}
	})

	t.Run("goes from localhost to 127.0.0.1, where the callback comes back to", func(t *testing.T) {
		a := newApp(t, nil)
		_, port, _ := strings.Cut(strings.TrimPrefix(a.url, "http://"), ":")

		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, a.url+"/login?redirect=/glitter", nil)
		is.NotError(t, err)
		req.Host = "localhost:" + port
		res, _ := a.do(t, req)
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, "http://127.0.0.1:"+port+"/login?redirect=/glitter", res.Header.Get("Location"))
		is.Equal(t, "", res.Header.Get("Set-Cookie"))
	})

	t.Run("doesn't redirect other hosts, or any host for a confidential client", func(t *testing.T) {
		a := newApp(t, nil)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, a.url+"/login", nil)
		is.NotError(t, err)
		req.Host = "app.example.com"
		res, _ := a.do(t, req)
		is.Equal(t, http.StatusOK, res.StatusCode)

		a = newApp(t, nil, confidential)
		req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, a.url+"/login", nil)
		is.NotError(t, err)
		req.Host = "localhost"
		res, _ = a.do(t, req)
		is.Equal(t, http.StatusOK, res.StatusCode)
	})

	t.Run("shows the form again with what the user typed when there is no such account", func(t *testing.T) {
		a := newApp(t, nil)

		res, body := a.post(t, "/login", url.Values{"handle": {" <not> a handle"}, "redirect": {"/glitter"}})
		is.Equal(t, http.StatusBadRequest, res.StatusCode)
		is.True(t, strings.Contains(body, `role="alert"`), body)
		is.True(t, strings.Contains(body, `value=" &lt;not&gt; a handle"`), body)
		is.True(t, strings.Contains(body, `name="redirect" value="/glitter"`), body)
		is.Equal(t, 0, a.count(t, "oauth_requests"))
		is.Equal(t, 0, a.count(t, "sessions"))
	})

	t.Run("shows the form again when the server can't be reached", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)
		n.Client.Transport = unreachable{}

		res, body := a.post(t, "/login", url.Values{"handle": {n.PDSURL}})
		is.Equal(t, http.StatusBadGateway, res.StatusCode)
		is.True(t, strings.Contains(body, `role="alert"`), body)
		is.True(t, strings.Contains(body, `value="`+n.PDSURL+`"`), body)
	})

	t.Run("sends the user to the authorization server, and stores only a local destination", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := newApp(t, n)

		// People paste handles with an @, spaces, and the invisible characters that some apps put around them.
		for _, handle := range []string{account.Handle.String(), " @" + account.Handle.String() + "\n", "\u202a@" + account.Handle.String() + "\u202c"} {
			for redirect, expected := range map[string]string{"/glitter?colour=all": "/glitter?colour=all", "//evil.example": "/"} {
				res, body := a.post(t, "/login", url.Values{"handle": {handle}, "redirect": {redirect}})
				is.Equal(t, http.StatusSeeOther, res.StatusCode, body)
				is.True(t, strings.HasPrefix(res.Header.Get("Location"), n.PDSURL+"/oauth/authorize?"), res.Header.Get("Location"))
				var stored string
				is.NotError(t, a.db.H.Get(t.Context(), &stored, `select redirect from oauth_requests where state = ?`, a.state(t)))
				is.Equal(t, expected, stored)
			}
		}
	})
}

func TestLogin_callback(t *testing.T) {
	// start a login in the app's browser, and return the query of a callback for it, without a usable code.
	start := func(t *testing.T, n *atprototest.Network, a *app) url.Values {
		t.Helper()

		res, body := a.post(t, "/login", url.Values{"handle": {n.CreateAccount(t).Handle.String()}})
		is.Equal(t, http.StatusSeeOther, res.StatusCode, body)
		return url.Values{"state": {a.state(t)}, "iss": {n.PDSURL}, "code": {"cod-hunter2"}}
	}

	// refused checks that the callback shows a page with the text, and that nobody is signed in.
	refused := func(t *testing.T, a *app, query url.Values, status int, text string) {
		t.Helper()

		res, body := a.get(t, "/oauth/callback?"+query.Encode())
		is.Equal(t, status, res.StatusCode, body)
		is.True(t, strings.Contains(body, text), body)
		is.True(t, strings.Contains(body, `href="/login"`), body)
		is.True(t, !strings.Contains(body, "hunter2"), body)
		is.True(t, !strings.Contains(body, "usefathom"), "someone else's script can read the state and the code")
		is.Equal(t, 0, a.count(t, "users"))
		is.Equal(t, 0, a.count(t, "oauth_sessions"))

		_, body = a.get(t, "/")
		is.True(t, strings.Contains(body, "Sign in"), body)
		is.True(t, !strings.Contains(body, "Sign out"), body)
	}

	const (
		expired      = "has expired or was already used"
		otherBrowser = "was started in another browser"
		otherServer  = "came from the wrong server"
		failed       = "didn’t complete the sign-in"
		denied       = "You declined"
	)

	t.Run("refuses an unknown state", func(t *testing.T) {
		a := newApp(t, nil)

		refused(t, a, url.Values{"state": {"unknown"}, "iss": {"https://example.com"}, "code": {"code"}}, http.StatusBadRequest, expired)
		refused(t, a, url.Values{}, http.StatusBadRequest, expired)
		is.Equal(t, 0, a.count(t, "sessions"))
	})

	t.Run("leaves a login in another tab alone when one is refused", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)
		first, second := start(t, n, a), start(t, n, a)
		var before, after string
		is.NotError(t, a.db.H.Get(t.Context(), &before, `select token from sessions`))

		refused(t, a, first, http.StatusBadGateway, failed)
		is.NotError(t, a.db.H.Get(t.Context(), &after, `select token from sessions`))
		is.Equal(t, before, after)
		refused(t, a, second, http.StatusBadGateway, failed)
	})

	t.Run("refuses a state that was already used", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)
		query := start(t, n, a)

		refused(t, a, query, http.StatusBadGateway, failed)
		refused(t, a, query, http.StatusBadRequest, expired)
	})

	t.Run("refuses a valid state from another browser, with or without a session of its own", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)
		query := start(t, n, a)

		other := a.otherBrowser(t)
		refused(t, other, query, http.StatusBadRequest, otherBrowser)
		start(t, n, other)
		refused(t, other, query, http.StatusBadRequest, otherBrowser)

		// The browser that it belongs to can still use it, and gets as far as the code.
		refused(t, a, query, http.StatusBadGateway, failed)
	})

	t.Run("refuses a valid state with another issuer, or none", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)

		query := start(t, n, a)
		query.Set("iss", "https://evil.example")
		refused(t, a, query, http.StatusBadRequest, otherServer)

		query = start(t, n, a)
		query.Del("iss")
		refused(t, a, query, http.StatusBadRequest, otherServer)
	})

	t.Run("says so when the user declined", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)

		query := start(t, n, a)
		query.Del("code")
		query.Set("error", "access_denied")
		query.Set("error_description", "hunter2")
		refused(t, a, query, http.StatusForbidden, denied)
	})

	t.Run("sends a signed-in user home, and leaves the request alone", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)

		res, _ := a.get(t, "/oauth/callback?state=unknown")
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, "/", res.Header.Get("Location"))
	})

	t.Run("keeps the state and the code out of telemetry", func(t *testing.T) {
		sr := oteltest.NewSpanRecorder(t)
		n := atprototest.NewNetwork(t)
		a := newApp(t, n)

		query := start(t, n, a)
		refused(t, a.otherBrowser(t), query, http.StatusBadRequest, otherBrowser)
		refused(t, a, query, http.StatusBadGateway, failed)
		a.server.Close()

		var callbacks int
		for _, span := range sr.Ended() {
			text := spanText(span)
			if span.Name() == "GET /oauth/callback" {
				callbacks++
				is.True(t, strings.Contains(text, "login.failure_reason=session_mismatch") || strings.Contains(text, "login.failure_reason=token_exchange"), text)
				is.True(t, strings.Contains(text, "oauth.client_type=localhost"), text)
			}
			is.True(t, !strings.Contains(text, query.Get("state")), "the state is in a span: "+text)
			is.True(t, !strings.Contains(text, query.Get("code")), "the code is in a span: "+text)
		}
		is.Equal(t, 2, callbacks)
	})
}

func TestLogout(t *testing.T) {
	t.Run("deletes the OAuth session, destroys the cookie session, and goes home", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)

		res, _ := a.post(t, "/logout", nil)
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, "/", res.Header.Get("Location"))
		is.Equal(t, 0, a.count(t, "oauth_sessions"))
		is.Equal(t, 0, a.count(t, "sessions"))
	})

	t.Run("goes home when nobody is signed in", func(t *testing.T) {
		a := newApp(t, nil)

		res, _ := a.post(t, "/logout", nil)
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, "/", res.Header.Get("Location"))
	})
}

// app is the routes of the app behind the same middleware as in glue's server, and one browser.
type app struct {
	client *http.Client
	db     *sqlite.Database
	server *httptest.Server
	url    string
}

// confidential is the base URL of an app with a confidential OAuth client.
const confidential = "https://app.example.com"

// newApp on the given network, which is nil if the test doesn't need one. The base URL is the one that the app listens
// on, unless one is given.
func newApp(t *testing.T, n *atprototest.Network, baseURL ...string) *app {
	t.Helper()

	db := sqlitetest.NewDatabase(t)
	server := httptest.NewUnstartedServer(nil)
	appURL := "http://" + server.Listener.Addr().String()

	opts := atproto.NewClientOptions{AppName: "Glitter", BaseURL: appURL, Store: db}
	if len(baseURL) > 0 {
		opts.BaseURL = baseURL[0]
		opts.PrivateKey, opts.KeyID = newPrivateKey(t), "key-1"
	}
	if n != nil {
		opts.Network = &atproto.Network{Directory: n.NewDirectory(), HTTPClient: n.Client}
	}
	client, err := atproto.NewClient(opts)
	is.NotError(t, err)

	svc := servicetest.NewFat(t)
	service.Setup(svc, db, client)
	log := slog.New(slog.DiscardHandler)

	sm := scs.New()
	sm.Store, err = sqlitestore.New(t.Context(), db.H.DB.DB)
	is.NotError(t, err)
	r := gluehttp.NewRouter(gluehttp.NewRouterOpts{SM: sm})
	r.Use(gluehttp.OpenTelemetry, sm.LoadAndSave, gluehttp.Authenticate(log, sm, db))
	r.Group(apphttp.InjectHTTPLogout(svc, client))
	r.Group(apphttp.InjectHTTPRouter(log, svc, client))
	r.Mux.Post("/test/sign-in", func(_ http.ResponseWriter, r *http.Request) {
		sm.Put(r.Context(), gluehttp.SessionUserIDKey, r.FormValue("userID"))
		sm.Put(r.Context(), apphttp.SessionOAuthSessionIDKey, r.FormValue("sessionID"))
	})

	server.Config.Handler = r.Mux
	server.Start()
	t.Cleanup(server.Close)

	a := &app{db: db, server: server, url: appURL}
	return a.otherBrowser(t)
}

// otherBrowser for the same app, without any cookies.
func (a *app) otherBrowser(t *testing.T) *app {
	t.Helper()

	jar, err := cookiejar.New(nil)
	is.NotError(t, err)
	other := *a
	other.client = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Jar:           jar,
	}
	return &other
}

const userID = model.UserID("did:plc:ewvi7nxzyoun6zhxrhs64oiz")

// signIn the browser as a user with an OAuth session, without going through a login.
func (a *app) signIn(t *testing.T) {
	t.Helper()

	_, err := a.db.SaveUser(t.Context(), userID, new("me.example.com"))
	is.NotError(t, err)
	is.NotError(t, a.db.CreateOAuthSession(t.Context(), model.OAuthSession{UserID: userID, ID: "session-1"}))
	res, _ := a.post(t, "/test/sign-in", url.Values{"userID": {string(userID)}, "sessionID": {"session-1"}})
	is.Equal(t, http.StatusOK, res.StatusCode)
}

func (a *app) get(t *testing.T, path string) (*http.Response, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, a.url+path, nil)
	is.NotError(t, err)
	return a.do(t, req)
}

func (a *app) post(t *testing.T, path string, form url.Values) (*http.Response, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, a.url+path, strings.NewReader(form.Encode()))
	is.NotError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return a.do(t, req)
}

func (a *app) do(t *testing.T, req *http.Request) (*http.Response, string) {
	t.Helper()

	res, err := a.client.Do(req)
	is.NotError(t, err)
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	is.NotError(t, err)
	return res, string(body)
}

func (a *app) count(t *testing.T, table string) int {
	t.Helper()

	var count int
	is.NotError(t, a.db.H.Get(t.Context(), &count, `select count(*) from `+table))
	return count
}

// state of the newest login that has been started.
func (a *app) state(t *testing.T) string {
	t.Helper()

	var state string
	is.NotError(t, a.db.H.Get(t.Context(), &state, `select state from oauth_requests order by rowid desc limit 1`))
	return state
}

func newPrivateKey(t *testing.T) string {
	t.Helper()

	key, err := atcrypto.GeneratePrivateKeyP256()
	is.NotError(t, err)
	return key.Multibase()
}

// unreachable is a transport for when the network is down.
type unreachable struct{}

func (unreachable) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unreachable")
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
