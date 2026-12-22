package atprototest

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"maragu.dev/is"
)

func TestConnect(t *testing.T) {
	// Nothing listens on port 1.
	closed := ports{http: 1, https: 1}

	t.Run("should say how to start the network if nothing listens on any of the ports", func(t *testing.T) {
		_, err := connect(t.Context(), closed, closed)
		is.True(t, err != nil)
		is.Equal(t, "the local test network isn't running, start it with: make testnet-up", err.Error())
	})

	t.Run("should say how to start the network if something else answers", func(t *testing.T) {
		server := httptest.NewServer(http.NotFoundHandler())
		defer server.Close()
		u, err := url.Parse(server.URL)
		is.NotError(t, err)
		p, err := strconv.Atoi(u.Port())
		is.NotError(t, err)

		_, err = connect(t.Context(), ports{http: p, https: p})
		is.True(t, err != nil)
		is.True(t, strings.Contains(err.Error(), "make testnet-up"), err.Error())
		is.True(t, strings.Contains(err.Error(), "404 Not Found"), err.Error())
	})

	t.Run("should use the next ports if nothing listens on the first", func(t *testing.T) {
		n := NewNetwork(t)
		root, err := repositoryRoot()
		is.NotError(t, err)

		next, err := connect(t.Context(), append([]ports{closed}, candidates(root)...)...)
		is.NotError(t, err)
		is.Equal(t, n.PLCURL, next.PLCURL)
	})
}

func TestCandidates(t *testing.T) {
	// The expected ports for the directory come from the shell, with
	// printf '%s' "$dir/testnet-http" | cksum | awk '{ print 20000 + $1 % 10000 }', and the same for testnet-https.

	t.Run("should not have the default ports outside CI, because another checkout's network can be there", func(t *testing.T) {
		t.Setenv("CI", "")

		is.EqualSlice(t, []ports{{http: 20043, https: 26073}}, candidates("/home/me/app"))
	})

	t.Run("should also have the default ports in CI", func(t *testing.T) {
		t.Setenv("CI", "true")

		is.EqualSlice(t, []ports{{http: 20043, https: 26073}, {http: 31080, https: 31443}}, candidates("/home/me/app"))
	})
}

func TestHashPort(t *testing.T) {
	// The expected ports come from the shell, with printf '%s' "$dir/$name" | cksum | awk '{ print 20000 + $1 % 10000 }'.
	tests := []struct {
		dir      string
		name     string
		expected int
	}{
		{dir: "/home/me/app", name: "testnet-http", expected: 20043},
		{dir: "/home/me/app", name: "testnet-https", expected: 26073},
		{dir: "/home/me/app/.claude/worktrees/feature", name: "testnet-http", expected: 22818},
		{dir: "/home/me/app/.claude/worktrees/feature", name: "testnet-https", expected: 25262},
	}

	for _, test := range tests {
		t.Run("should return the same port as cksum in the shell for "+test.dir+"/"+test.name, func(t *testing.T) {
			is.Equal(t, test.expected, hashPort(test.dir, test.name))
		})
	}
}
