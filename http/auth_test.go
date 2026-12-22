package http_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"maragu.dev/is"
)

func TestAddUserToContext(t *testing.T) {
	t.Run("lets a user with an OAuth session through as signed in", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)

		res, body := a.get(t, "/")
		is.Equal(t, http.StatusOK, res.StatusCode)
		is.True(t, strings.Contains(body, "me.example.com"), body)
		is.True(t, strings.Contains(body, "Sign out"), body)
	})

	t.Run("signs a user out when the OAuth session is gone", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)
		is.Equal(t, 1, a.count(t, "sessions"))
		is.NotError(t, a.db.DeleteOAuthSession(t.Context(), userID, "session-1"))

		res, _ := a.get(t, "/?colour=all")
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, "/?colour=all", res.Header.Get("Location"))
		is.Equal(t, 0, a.count(t, "sessions"))

		res, body := a.get(t, "/?colour=all")
		is.Equal(t, http.StatusOK, res.StatusCode)
		is.True(t, strings.Contains(body, "Sign in"), body)
		is.True(t, !strings.Contains(body, "Sign out"), body)
	})

	t.Run("sends a form from a user whose OAuth session is gone to the sign-in page", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)
		is.NotError(t, a.db.DeleteOAuthSession(t.Context(), userID, "session-1"))

		res, _ := a.post(t, "/login", url.Values{"handle": {"me.example.com"}})
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, "/login", res.Header.Get("Location"))
		is.Equal(t, 0, a.count(t, "sessions"))
	})

	t.Run("signs a user out who has no OAuth session ID", func(t *testing.T) {
		a := newApp(t, nil)
		a.signIn(t)
		res, _ := a.post(t, "/test/sign-in", url.Values{"userID": {string(userID)}})
		is.Equal(t, http.StatusOK, res.StatusCode)

		res, _ = a.get(t, "/")
		is.Equal(t, http.StatusSeeOther, res.StatusCode)
		is.Equal(t, 0, a.count(t, "sessions"))
	})
}
