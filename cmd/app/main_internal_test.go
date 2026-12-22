package main

import (
	"context"
	"log/slog"
	"net"
	nethttp "net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"golang.org/x/sync/errgroup"
	"maragu.dev/glue/sql"
	"maragu.dev/is"

	"app/atproto"
	"app/atprototest"
	"app/model"
	"app/sqlite"
)

func TestStart(t *testing.T) {
	t.Run("refuses to start on a public base URL without a key, and says how to make one", func(t *testing.T) {
		setup(t, "127.0.0.1:0", "https://app.example.com")

		err := start(t.Context(), slog.New(slog.DiscardHandler), &errgroup.Group{})
		is.True(t, err != nil, "must fail")
		is.True(t, strings.Contains(err.Error(), "goat key generate -t P-256"), err.Error())
	})
}

// TestLogin in a real browser, against the local test network.
func TestLogin(t *testing.T) {
	t.Run("signs in from the front page, and shows who is signed in", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := startApp(t, n)
		b := n.NewBrowser(t)

		// It works from localhost too, although the login itself is on 127.0.0.1.
		b.Do(t, "open the front page", chromedp.Navigate(strings.Replace(a.url, "127.0.0.1", "localhost", 1)+"/"))
		b.Do(t, "follow the link", chromedp.Click(`a[href="/login"]`), atprototest.WaitLoaded(`#handle`))
		b.Do(t, "start signing in", enterHandle(account), account.SignIn())
		var before, after string
		is.NotError(t, a.db.H.Get(t.Context(), &before, `select token from sessions`))
		b.Do(t, "authorize", atprototest.ClickButton("Authorize"), atprototest.WaitLoaded(signOut))

		// Someone who knew the token of the cookie session from before has nothing now.
		is.NotError(t, a.db.H.Get(t.Context(), &after, `select token from sessions`))
		is.True(t, before != after, "the session token was not renewed")
		is.Equal(t, "/", b.Path(t))
		is.True(t, strings.Contains(b.Text(t, "body"), "@"+account.Handle.String()), b.Text(t, "body"))
		user, err := a.db.GetUser(t.Context(), model.UserID(account.DID))
		is.NotError(t, err)
		is.NotNil(t, user.Handle)
		is.Equal(t, account.Handle.String(), *user.Handle)
		is.Equal(t, 1, a.countSessions(t, account))
		is.Equal(t, 0, a.count(t, "oauth_requests"))
	})

	t.Run("goes on to the destination after signing in", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := startApp(t, n)
		b := n.NewBrowser(t)

		a.signIn(t, b, account, "/login?redirect=/some/path")
		is.Equal(t, "/some/path", b.Path(t))
	})

	t.Run("signs out here and at the authorization server", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := startApp(t, n)
		b := n.NewBrowser(t)
		a.signIn(t, b, account, "/login")
		var session model.OAuthSession
		is.NotError(t, a.db.H.Get(t.Context(), &session, `select * from oauth_sessions`))

		b.Do(t, "sign out", chromedp.Click(signOut), atprototest.WaitLoaded(`a[href="/login"]`))
		is.Equal(t, "/", b.Path(t))
		is.True(t, !strings.Contains(b.Text(t, "body"), "Sign out"))
		is.Equal(t, 0, a.countSessions(t, account))
		is.Equal(t, 0, a.count(t, "sessions"))

		// Put the session back, to see that the authorization server doesn't accept its refresh token anymore.
		is.NotError(t, a.db.CreateOAuthSession(t.Context(), session))
		c, err := atproto.NewClient(atproto.NewClientOptions{
			BaseURL: a.url,
			Network: &atproto.Network{Directory: n.NewDirectory(), HTTPClient: n.Client},
			Store:   a.db,
		})
		is.NotError(t, err)
		s, err := c.Session(t.Context(), session.UserID, session.ID)
		is.NotError(t, err)
		is.Error(t, model.ErrorOAuthSessionNotFound, s.Refresh(t.Context()))
	})

	t.Run("says so when the user declines, and leaves nothing behind", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := startApp(t, n)
		b := n.NewBrowser(t)

		b.Do(t, "decline", chromedp.Navigate(a.url+"/login"), enterHandle(account), account.Deny(), atprototest.WaitLoaded(`[role="alert"]`))
		is.True(t, strings.Contains(b.Text(t, `[role="alert"]`), "You declined"), b.Text(t, "body"))
		is.Equal(t, 0, a.count(t, "users"))
		is.Equal(t, 0, a.count(t, "oauth_sessions"))
		is.Equal(t, 0, a.count(t, "oauth_requests"))

		b.Do(t, "go home", chromedp.Navigate(a.url), chromedp.WaitVisible(`a[href="/login"]`))
	})

	t.Run("refuses a user who has been deactivated", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := startApp(t, n)
		b := n.NewBrowser(t)
		_, err := a.db.SaveUser(t.Context(), model.UserID(account.DID), nil)
		is.NotError(t, err)
		is.NotError(t, a.db.H.Exec(t.Context(), `update users set active = 0`))

		b.Do(t, "sign in", chromedp.Navigate(a.url+"/login"), enterHandle(account), account.Authorize(), atprototest.WaitLoaded(`[role="alert"]`))
		is.True(t, strings.Contains(b.Text(t, `[role="alert"]`), "deactivated"), b.Text(t, "body"))
		is.Equal(t, 0, a.count(t, "oauth_sessions"))

		b.Do(t, "go home", chromedp.Navigate(a.url), chromedp.WaitVisible(`a[href="/login"]`))
	})

	t.Run("keeps a user signed in in one browser after signing out in another", func(t *testing.T) {
		n := atprototest.NewNetwork(t)
		account := n.CreateAccount(t)
		a := startApp(t, n)
		b1, b2 := n.NewBrowser(t), n.NewBrowser(t)

		a.signIn(t, b1, account, "/login")
		a.signIn(t, b2, account, "/login")
		is.Equal(t, 1, a.count(t, "users"))
		is.Equal(t, 2, a.countSessions(t, account))

		b1.Do(t, "sign out", chromedp.Click(signOut), chromedp.WaitVisible(`a[href="/login"]`))
		is.Equal(t, 1, a.countSessions(t, account))
		b2.Do(t, "load the front page again", chromedp.Navigate(a.url), chromedp.WaitVisible(signOut))
	})
}

const signOut = `form[action="/logout"] button`

// testApp is the app on a free port, with a database of its own.
type testApp struct {
	db  *sqlite.Database
	url string
}

func startApp(t *testing.T, n *atprototest.Network) *testApp {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	is.NotError(t, err)
	address := listener.Addr().String()
	is.NotError(t, listener.Close())
	url := "http://" + address
	databasePath := setup(t, address, url)

	ctx, cancel := context.WithCancel(t.Context())
	eg, ctx := errgroup.WithContext(ctx)
	t.Cleanup(func() {
		cancel()
		is.NotError(t, eg.Wait())
	})
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	is.NotError(t, startOnNetwork(ctx, log, eg, &atproto.Network{Directory: n.NewDirectory(), HTTPClient: n.Client}))

	// Wait for the server to listen, for as long as it hasn't failed.
	for {
		res, err := nethttp.Get(url + "/login")
		if err == nil {
			is.NotError(t, res.Body.Close())
			break
		}
		if ctx.Err() != nil {
			t.Fatal("app stopped: ", eg.Wait())
		}
		time.Sleep(10 * time.Millisecond)
	}

	h := sql.NewHelper(sql.NewHelperOptions{SQLite: sql.SQLiteOptions{Path: databasePath}})
	is.NotError(t, h.Connect(t.Context()))
	return &testApp{db: sqlite.NewDatabase(sqlite.NewDatabaseOptions{H: h}), url: url}
}

// setup the environment for an app with a database of its own, whose path is returned.
func setup(t *testing.T, address, baseURL string) string {
	t.Helper()

	// The app looks for its migrations from the repository root. It only looks once per process, so every test that
	// starts the app needs this.
	t.Chdir("../..")

	databasePath := filepath.Join(t.TempDir(), "app.db")
	for key, value := range map[string]string{
		"APP_NAME":                "test",
		"BASE_URL":                baseURL,
		"CSP_ALLOW_UNSAFE_EVAL":   "false",
		"CSP_ALLOW_UNSAFE_INLINE": "true",
		"DATABASE_PATH":           databasePath,
		"JOB_QUEUE_TIMEOUT":       "10s",
		"OAUTH_KEY_ID":            "",
		"OAUTH_PRIVATE_KEY":       "",
		"SECURE_COOKIE":           "false",
		"SERVER_ADDRESS":          address,
	} {
		t.Setenv(key, value)
	}
	return databasePath
}

// signIn from the given path of the sign-in page, and wait until the browser is back.
func (a *testApp) signIn(t *testing.T, b *atprototest.Browser, account atprototest.Account, path string) {
	t.Helper()

	b.Do(t, "sign in", chromedp.Navigate(a.url+path), enterHandle(account), account.Authorize(), atprototest.WaitLoaded(signOut))
}

func enterHandle(account atprototest.Account) atprototest.BrowserAction {
	return chromedp.Steps(
		chromedp.SendKeys(`#handle`, account.Handle.String()),
		chromedp.Click(`form[action="/login"] button`),
	)
}

func (a *testApp) count(t *testing.T, table string) int {
	t.Helper()

	var count int
	is.NotError(t, a.db.H.Get(t.Context(), &count, `select count(*) from `+table))
	return count
}

func (a *testApp) countSessions(t *testing.T, account atprototest.Account) int {
	t.Helper()

	var count int
	is.NotError(t, a.db.H.Get(t.Context(), &count, `select count(*) from oauth_sessions where user_id = ?`, account.DID))
	return count
}
