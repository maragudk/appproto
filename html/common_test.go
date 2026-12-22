package html_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"maragu.dev/is"

	"app/html"
	"app/model"
)

func TestPage(t *testing.T) {
	t.Run("loads the Datastar script as a module", func(t *testing.T) {
		tag := regexp.MustCompile(`<script[^>]*src="/scripts/datastar\.[^"]+\.js"[^>]*>`).FindString(render(t))

		is.True(t, tag != "", "no Datastar script tag")
		is.True(t, strings.Contains(tag, `type="module"`), "Datastar script tag is not a module: "+tag)
	})

	t.Run("renders the Datastar smoke test attribute, with the expression HTML-escaped", func(t *testing.T) {
		want := `data-init="console.log(&#39;Datastar loaded&#39;)"`

		is.True(t, strings.Contains(render(t), want), "no "+want)
	})

	t.Run("loads the Fathom script, except on the OAuth callback, which has secrets in its URL", func(t *testing.T) {
		is.True(t, strings.Contains(render(t), "cdn.usefathom.com"))

		for path, expected := range map[string]bool{"/": true, "/login": true, "/oauth/callback?code=hunter2": false} {
			var b strings.Builder
			props := html.PageProps{R: httptest.NewRequest(http.MethodGet, path, nil)}
			is.NotError(t, html.Page(props).Render(&b))
			is.Equal(t, expected, strings.Contains(b.String(), "cdn.usefathom.com"), path)
		}
	})
}

func TestPage_header(t *testing.T) {
	const did = model.UserID("did:plc:ewvi7nxzyoun6zhxrhs64oiz")
	signedIn := func(handle *string) html.PageProps {
		return html.PageProps{UserID: new(did), Ctx: model.ContextWithUser(t.Context(), model.User{ID: did, Handle: handle})}
	}

	tests := []struct {
		name     string
		props    html.PageProps
		expected []string
		absent   []string
	}{
		{name: "links to the sign-in page when signed out", props: html.PageProps{}, expected: []string{`<a href="/login"`}, absent: []string{"Sign out"}},
		{name: "shows the handle and a sign-out button when signed in", props: signedIn(new("me.example.com")),
			expected: []string{"@me.example.com", `<form action="/logout" method="post"`, "Sign out"}, absent: []string{"/login", string(did)}},
		{name: "shows the DID when there is no handle", props: signedIn(nil), expected: []string{string(did), "Sign out"}},
		{name: "shows the DID when the user isn't in the context", props: html.PageProps{UserID: new(did), Ctx: t.Context()},
			expected: []string{string(did), "Sign out"}},
		{name: "shows nothing about signing in when that's hidden", props: html.PageProps{HideAuth: true}, absent: []string{"/login", "/logout"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var b strings.Builder
			is.NotError(t, html.Page(test.props).Render(&b))
			for _, expected := range test.expected {
				is.True(t, strings.Contains(b.String(), expected), "no "+expected)
			}
			for _, absent := range test.absent {
				is.True(t, !strings.Contains(b.String(), absent), "unexpected "+absent)
			}
		})
	}
}

// TestDatastarVersion guards the two independent pins of the Datastar version against each other:
// the Go helpers emit attributes that only the matching client runtime understands.
func TestDatastarVersion(t *testing.T) {
	t.Run("the vendored bundle is the version the Makefile pins", func(t *testing.T) {
		makefile, err := os.ReadFile("../Makefile")
		is.NotError(t, err)

		match := regexp.MustCompile(`datastar@(\S+)/bundles/datastar\.js`).FindSubmatch(makefile)
		is.True(t, match != nil, "no Datastar bundle URL in the Makefile")

		bundle, err := os.ReadFile("../public/scripts/datastar.js")
		is.NotError(t, err)

		banner, _, _ := strings.Cut(string(bundle), "\n")
		is.Equal(t, "// Datastar v"+string(match[1]), banner)
	})
}

func render(t *testing.T) string {
	t.Helper()

	var b strings.Builder
	err := html.Page(html.PageProps{Title: "Test"}).Render(&b)
	is.NotError(t, err)
	return b.String()
}
