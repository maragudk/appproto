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

// Nothing listens on port 1.
var closed = ports{http: 1, https: 1}

func TestConnect(t *testing.T) {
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
